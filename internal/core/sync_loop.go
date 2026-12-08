package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Folder sync: the loop, the local scan and the per-file decision.

func (m *syncMgr) run(ctx context.Context) {
	t := time.NewTicker(syncEvery)
	defer t.Stop()
	for {
		for _, f := range m.list() {
			if ctx.Err() != nil {
				return
			}
			m.syncFolder(f)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.kick:
		}
	}
}

// syncFolder: one round: local scan, then pull changes from each online peer.
func (m *syncMgr) syncFolder(f *folder) {
	defer m.saveIndex(f)
	if err := m.scan(f); err != nil {
		f.setState("error", err.Error())
		return
	}
	m.migrateKey(f)
	f.mu.Lock()
	peers := slices.Clone(f.cfg.Peers)
	f.mu.Unlock()

	online := 0
	var lastErr error
	var pending, unpaired, lost []string
	for _, id := range peers {
		p, ok := m.d.peers.get(id)
		if !ok || !p.Online {
			continue
		}
		online++
		if m.d.pair.ready(id) != nil {
			unpaired = append(unpaired, p.Name)
		} else if err := m.pull(f, p); errors.Is(err, errNotAccepted) {
			pending = append(pending, p.Name)
		} else if isNetErr(err) {
			lost = append(lost, p.Name)
		} else if err != nil {
			lastErr = err
		}
	}
	switch {
	case lastErr != nil:
		f.setState("error", lastErr.Error())
	case len(lost) > 0:
		// a dropped connection is not an error: the next round tries again (or another path)
		f.setState("retrying", "connection to "+strings.Join(lost, ", ")+" dropped; retrying")
	case len(unpaired) > 0:
		f.setState("unpaired", "connect to "+strings.Join(unpaired, ", ")+" first")
	case len(pending) > 0:
		f.setState("pending", "waiting for "+strings.Join(pending, ", ")+" to accept the invite")
	case online == 0:
		f.setState("waiting", "")
	default:
		f.mu.Lock()
		f.state, f.err, f.lastSync = "idle", "", time.Now()
		f.needFiles, f.needBytes = 0, 0
		f.mu.Unlock()
	}
}

func (f *folder) setState(state, err string) {
	f.mu.Lock()
	f.state, f.err = state, err
	f.mu.Unlock()
}

// ---------- local scan ----------

func (m *syncMgr) scan(f *folder) error {
	f.mu.Lock()
	root := f.cfg.Path
	f.mu.Unlock()
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return fmt.Errorf("folder %s not found", root)
	}

	type found struct {
		rel, abs    string
		size, mtime int64
	}
	var files []found
	var badDirs []string
	err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			if de == nil || de.IsDir() {
				if r, e := filepath.Rel(root, p); e == nil {
					badDirs = append(badDirs, filepath.ToSlash(r)+"/")
				}
				return fs.SkipDir
			}
			return nil
		}
		if p == root {
			return nil
		}
		if ignoredName(de.Name()) {
			if de.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if de.IsDir() || !de.Type().IsRegular() {
			return nil // symlinks & special files are not synced
		}
		info, err := de.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		files = append(files, found{filepath.ToSlash(rel), p, info.Size(), info.ModTime().UnixNano()})
		return nil
	})
	if err != nil {
		return fmt.Errorf("scan %s: %w", root, err)
	}

	// hash only files whose size/mtime differ from the index
	type upd struct {
		rel         string
		size, mtime int64
		hash        string
	}
	f.mu.Lock()
	known := make(map[string]FileEntry, len(f.index))
	for k, e := range f.index {
		known[k] = *e
	}
	f.mu.Unlock()
	var updates []upd
	seen := make(map[string]bool, len(files))
	for _, x := range files {
		seen[x.rel] = true
		if old, ok := known[x.rel]; ok && !old.Deleted && old.Size == x.size && old.ModTime == x.mtime {
			continue
		}
		h, err := hashFile(x.abs)
		if err != nil {
			continue // may still be written; retry next round
		}
		updates = append(updates, upd{x.rel, x.size, x.mtime, h})
	}

	me := m.d.me.ID
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range updates {
		old := f.index[u.rel]
		if old != nil && !old.Deleted && old.Hash == u.hash {
			old.Size, old.ModTime = u.size, u.mtime // only the time changed
			f.dirty = true
			continue
		}
		f.clock++
		f.seq++
		e := &FileEntry{Path: u.rel, Size: u.size, ModTime: u.mtime, Hash: u.hash,
			Version: f.clock, Origin: me, Seq: f.seq}
		if old != nil {
			e.Base = old.Base
		}
		f.index[u.rel] = e
		f.dirty = true
	}
	for rel, e := range f.index {
		if e.Deleted || seen[rel] || underAny(rel, badDirs) {
			continue
		}
		f.clock++
		f.seq++
		f.index[rel] = &FileEntry{Path: rel, Deleted: true, Version: f.clock, Origin: me, Seq: f.seq, Base: e.Base}
		f.dirty = true
	}
	return nil
}

func underAny(rel string, dirs []string) bool {
	for _, d := range dirs {
		if strings.HasPrefix(rel, d) {
			return true
		}
	}
	return false
}

func hashFile(p string) (string, error) {
	fh, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer fh.Close()
	h := sha256.New()
	if _, err := io.Copy(h, fh); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---------- per-file decision ----------

type action int

const (
	actNone             action = iota
	actAdopt                   // same content / new tombstone: just record metadata
	actKeepLocal               // local wins over remote deletion: bump the local version
	actDownload                // fetch the remote version
	actConflictDownload        // keep the local version as a conflict file, then fetch remote
	actDelete                  // delete locally (to .lasync/trash)
)

func decide(l *FileEntry, r FileEntry) action {
	if l == nil {
		if r.Deleted {
			return actAdopt
		}
		return actDownload
	}
	if l.Deleted == r.Deleted && l.Hash == r.Hash {
		return actAdopt
	}
	remoteNewer := r.Version > l.Version || (r.Version == l.Version && r.Origin > l.Origin)
	if !remoteNewer {
		return actNone // the peer will fetch our version
	}
	if l.Hash == l.Base { // not changed here since the last sync
		if r.Deleted {
			return actDelete
		}
		return actDownload
	}
	switch { // both sides changed
	case l.Deleted:
		return actDownload // a change wins over a deletion
	case r.Deleted:
		return actKeepLocal
	default:
		return actConflictDownload
	}
}
