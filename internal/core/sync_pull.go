package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Folder sync: pulling another device's changes.

// senderFor: one sender per peer, so path selection (and its logging) is not repeated every round.
func (m *syncMgr) senderFor(p Peer) *sender {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.senders == nil {
		m.senders = map[string]*sender{}
	}
	s := m.senders[p.ID]
	if s == nil {
		s = &sender{d: m.d, peer: p}
		m.senders[p.ID] = s
	}
	return s
}

func (m *syncMgr) pull(f *folder, p Peer) error {
	s := m.senderFor(p)
	base, err := s.base()
	if err != nil {
		return err
	}
	f.mu.Lock()
	id, key, since := f.cfg.ID, f.cfg.Key, f.peerSeq[p.ID]
	f.mu.Unlock()

	var idx struct {
		Seq     int64       `json:"seq"`
		Entries []FileEntry `json:"entries"`
	}
	if err := s.folderJSON(base+"/v1/folders/"+id+"/index?since="+strconv.FormatInt(since, 10), key, &idx); err != nil {
		if errors.Is(err, errNotAccepted) {
			return fmt.Errorf("%s %w", p.Name, err)
		}
		s.dropPath()
		return fmt.Errorf("index from %s: %w", p.Name, err)
	}

	type job struct {
		r   FileEntry
		act action
	}
	var jobs []job
	me := m.d.me.ID
	f.mu.Lock()
	// Mac and Windows (by default) are case-insensitive: "A.txt" and "a.txt"
	// are the same file. Remote entries that differ from a local file only by case are skipped.
	fold := make(map[string]string, len(f.index))
	for p, e := range f.index {
		if !e.Deleted {
			fold[strings.ToLower(p)] = p
		}
	}
	for _, r := range idx.Entries {
		r.Seq, r.Base = 0, ""
		if ignoredRel(r.Path) {
			continue
		}
		if !validRel(r.Path) {
			f.skipped[r.Path] = "file name not supported on " + m.d.me.OS
			continue
		}
		if other, ok := fold[strings.ToLower(r.Path)]; ok && other != r.Path && !r.Deleted {
			f.skipped[r.Path] = "differs only in case from " + other
			continue
		}
		l := f.index[r.Path]
		switch act := decide(l, r); act {
		case actNone:
		case actAdopt:
			f.adopt(l, r)
		case actKeepLocal:
			f.clock = max(f.clock, r.Version) + 1
			f.seq++
			l.Version, l.Origin, l.Seq = f.clock, me, f.seq
			f.dirty = true
		default:
			jobs = append(jobs, job{r, act})
		}
	}
	f.needFiles, f.needBytes = 0, 0
	for _, j := range jobs {
		if j.act == actDownload || j.act == actConflictDownload {
			f.needFiles++
			f.needBytes += j.r.Size
		}
	}
	if len(jobs) > 0 {
		f.state = "syncing"
	}
	f.doneBytes.Store(0)
	f.mu.Unlock()

	failed := 0
	for _, j := range jobs {
		var err error
		switch j.act {
		case actDownload:
			err = m.download(f, s, j.r, false)
		case actConflictDownload:
			err = m.download(f, s, j.r, true)
		case actDelete:
			err = m.deleteLocal(f, j.r)
		}
		if err != nil {
			failed++
			log.Printf("⚠️  sync %s: %v", j.r.Path, err)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d files not synced yet, will retry", failed)
	}
	f.mu.Lock()
	f.peerSeq[p.ID] = idx.Seq
	f.mu.Unlock()
	return nil
}

// adopt: record a remote entry whose content already matches (or a new tombstone). f.mu is held.
func (f *folder) adopt(l *FileEntry, r FileEntry) {
	if l != nil && l.Version >= r.Version {
		if l.Base != l.Hash {
			l.Base = l.Hash
			f.dirty = true
		}
		return
	}
	e := r
	e.Base = r.Hash
	if l != nil && !l.Deleted {
		e.Size, e.ModTime = l.Size, l.ModTime // local disk metadata
	}
	f.seq++
	e.Seq = f.seq
	f.clock = max(f.clock, r.Version)
	f.index[r.Path] = &e
	f.dirty = true
}

// errNotAccepted: the peer has not accepted the invite yet (the folder does not exist there yet).
var errNotAccepted = errors.New("invite not accepted yet")

// folderJSON reads a folder endpoint of the peer, authenticated by the folder key.
func (s *sender) folderJSON(u, key string, out any) error {
	c := s.d.pair.client(s.peer.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-LaSync-Key", key)
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
	case 404:
		return errNotAccepted
	default:
		return fmt.Errorf("%s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// localUnchanged: the file on disk still matches the index entry (not changed
// since the last scan). If it changed, do not overwrite; the next round handles it.
func (f *folder) localUnchanged(rel, abs string) bool {
	f.mu.Lock()
	l := f.index[rel]
	f.mu.Unlock()
	st, err := os.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || l == nil || l.Deleted {
		return false
	}
	return st.Size() == l.Size && st.ModTime().UnixNano() == l.ModTime
}

var errLocalChanged = errors.New("local file just changed, postponed")
