package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lansync/internal/fsutil"
	"lansync/internal/stall"
)

// Folder sync: downloading a file, deleting to the trash, conflict copies.

func (m *syncMgr) download(f *folder, s *sender, r FileEntry, conflict bool) error {
	f.mu.Lock()
	root, id, key := f.cfg.Path, f.cfg.ID, f.cfg.Key
	f.mu.Unlock()
	dst := filepath.Join(root, filepath.FromSlash(r.Path))
	if err := insideRoot(root, dst); err != nil {
		return err
	}
	tmpDir := filepath.Join(root, ".lasync", "tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return err
	}
	fsutil.Hide(filepath.Join(root, ".lasync"))
	tmp := filepath.Join(tmpDir, r.Hash+".part")

	var off int64
	if st, err := os.Stat(tmp); err == nil {
		off = st.Size()
		if off > r.Size {
			os.Remove(tmp)
			off = 0
		}
	}
	if off < r.Size || r.Size == 0 {
		base, err := s.base()
		if err != nil {
			return err
		}
		u := base + "/v1/folders/" + id + "/file?path=" + url.QueryEscape(r.Path) + "&hash=" + r.Hash
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute+time.Duration(r.Size/(1<<20))*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
		req.Header.Set("X-LaSync-Key", key)
		if off > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", off))
		}
		resp, err := m.d.pair.client(s.peer.ID).Do(req)
		if err != nil {
			s.dropPath()
			return err
		}
		defer resp.Body.Close()
		flags := os.O_CREATE | os.O_WRONLY
		switch resp.StatusCode {
		case http.StatusPartialContent:
			flags |= os.O_APPEND
		case http.StatusOK:
			flags |= os.O_TRUNC
			off = 0
		case http.StatusRequestedRangeNotSatisfiable:
		default:
			return fmt.Errorf("download: %s", resp.Status) // e.g. 409: the file changed again on the peer
		}
		if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
			out, err := os.OpenFile(tmp, flags, 0o644)
			if err != nil {
				return err
			}
			f.doneBytes.Add(off)
			body := stall.Watch(ctx, cancel, resp.Body) // a pulled cable fails in seconds, then the next path
			_, err = io.Copy(out, io.TeeReader(body, progressFunc(func(n int) { f.doneBytes.Add(int64(n)) })))
			out.Close()
			if err != nil {
				s.dropPath()
				return err
			}
		}
	}
	if h, err := hashFile(tmp); err != nil || h != r.Hash {
		os.Remove(tmp)
		return errors.New("hash mismatch, will download again")
	}

	if !f.localUnchanged(r.Path, dst) {
		return errLocalChanged
	}
	if conflict {
		if _, err := os.Stat(dst); err == nil {
			cp := conflictPath(dst, m.d.me.Name)
			if err := os.Rename(dst, cp); err != nil {
				return err
			}
			log.Printf("⚠️  conflict %s: local version saved as %s", r.Path, filepath.Base(cp))
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := insideRoot(root, dst); err != nil { // check again after MkdirAll
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	mt := time.Unix(0, r.ModTime)
	os.Chtimes(dst, mt, mt)
	st, err := os.Stat(dst)
	if err != nil {
		return err
	}

	f.mu.Lock()
	e := r
	e.Base, e.Size, e.ModTime = r.Hash, st.Size(), st.ModTime().UnixNano()
	f.seq++
	e.Seq = f.seq
	f.clock = max(f.clock, r.Version)
	f.index[r.Path] = &e
	f.dirty = true
	if f.needFiles > 0 {
		f.needFiles--
	}
	f.mu.Unlock()
	return nil
}

type progressFunc func(int)

func (p progressFunc) Write(b []byte) (int, error) { p(len(b)); return len(b), nil }

func (m *syncMgr) deleteLocal(f *folder, r FileEntry) error {
	f.mu.Lock()
	root := f.cfg.Path
	f.mu.Unlock()
	dst := filepath.Join(root, filepath.FromSlash(r.Path))
	if err := insideRoot(root, dst); err != nil {
		return err
	}
	if !f.localUnchanged(r.Path, dst) {
		return errLocalChanged
	}
	if _, err := os.Lstat(dst); err == nil {
		trash := filepath.Join(root, ".lasync", "trash", time.Now().Format("2006-01-02 150405"), filepath.FromSlash(r.Path))
		if err := os.MkdirAll(filepath.Dir(trash), 0o755); err != nil {
			return err
		}
		fsutil.Hide(filepath.Join(root, ".lasync"))
		if err := os.Rename(dst, trash); err != nil {
			return err
		}
		removeEmptyParents(filepath.Dir(dst), root)
	}
	f.mu.Lock()
	e := r
	e.Base = ""
	f.seq++
	e.Seq = f.seq
	f.clock = max(f.clock, r.Version)
	f.index[r.Path] = &e
	f.dirty = true
	f.mu.Unlock()
	return nil
}

func removeEmptyParents(dir, root string) {
	for dir != root && strings.HasPrefix(dir, root) {
		if os.Remove(dir) != nil { // fails if not empty
			return
		}
		dir = filepath.Dir(dir)
	}
}

func conflictPath(p, who string) string {
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(filepath.Base(p), ext)
	who = safeName(who)
	name := fmt.Sprintf("%s (conflict from %s %s)%s", base, who, time.Now().Format("2006-01-02 150405"), ext)
	return uniquePath(filepath.Dir(p), name)
}
