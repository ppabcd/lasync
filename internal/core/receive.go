package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Uploads can be resumed: the id is derived from (hash, name, sender),
// offset = size of the existing .part file.
type uploadMeta struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	From   string `json:"from"`

	// Part of a folder send: Dir = relative target folder (already including the
	// uniquified root folder name), Last = the last file of that send.
	Dir        string   `json:"dir,omitempty"`
	Batch      string   `json:"batch,omitempty"`
	Last       bool     `json:"last,omitempty"`
	BatchFiles int      `json:"batch_files,omitempty"`
	BatchSize  int64    `json:"batch_size,omitempty"`
	EmptyDirs  []string `json:"empty_dirs,omitempty"` // relative to u.dir, already sanitized

	mu sync.Mutex
}

type UploadStore struct {
	dir  string
	mu   sync.Mutex
	m    map[string]*uploadMeta
	done map[string]string // id -> saved path (in case "done" is repeated)
	in   map[string]*Incoming
	hist []Received
}

// Incoming: a file being received (for progress in the receiver's UI).
type Incoming struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	From     string    `json:"from"`
	Size     int64     `json:"size"`
	Received int64     `json:"received"`
	Started  time.Time `json:"started"`
	Updated  time.Time `json:"updated"`
}

// Received: a file that has been fully received.
type Received struct {
	Name   string    `json:"name"`
	From   string    `json:"from"`
	Path   string    `json:"path"`
	Size   int64     `json:"size"`
	At     time.Time `json:"at"`
	Folder bool      `json:"folder,omitempty"` // folder send: Path = folder, Files = number of files
	Files  int       `json:"files,omitempty"`
}

func newUploadStore(dir string) (*UploadStore, error) {
	if err := os.MkdirAll(filepath.Join(dir, ".partial"), 0o755); err != nil {
		return nil, err
	}
	return &UploadStore{dir: dir, m: map[string]*uploadMeta{}, done: map[string]string{}, in: map[string]*Incoming{}}, nil
}

func (u *UploadStore) progress(m *uploadMeta, received int64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	in, ok := u.in[m.ID]
	if !ok {
		in = &Incoming{ID: m.ID, Name: m.Name, From: m.From, Size: m.Size, Started: time.Now()}
		u.in[m.ID] = in
	}
	in.Received, in.Updated = received, time.Now()
}

// incoming: still-active uploads (data within the last 10 minutes), newest first.
func (u *UploadStore) incoming() []Incoming {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := []Incoming{}
	for id, in := range u.in {
		if time.Since(in.Updated) > 10*time.Minute {
			delete(u.in, id)
			continue
		}
		out = append(out, *in)
	}
	slices.SortFunc(out, func(a, b Incoming) int { return b.Started.Compare(a.Started) })
	return out
}

func (u *UploadStore) received() []Received {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := append([]Received{}, u.hist...)
	slices.Reverse(out)
	return out
}

func (u *UploadStore) partPath(id string) string { return filepath.Join(u.dir, ".partial", id+".part") }
func (u *UploadStore) metaPath(id string) string { return filepath.Join(u.dir, ".partial", id+".json") }

// validHex: a lowercase hex string with length min..max.
func validHex(s string, min, max int) bool {
	return len(s) >= min && len(s) <= max && strings.Trim(s, "0123456789abcdef") == ""
}

func validID(id string) bool {
	return len(id) == 24 && strings.Trim(id, "0123456789abcdef") == ""
}

func (u *UploadStore) lookup(id string) *uploadMeta {
	if !validID(id) {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if m, ok := u.m[id]; ok {
		return m
	}
	b, err := os.ReadFile(u.metaPath(id)) // leftover upload from before a daemon restart
	if err != nil {
		return nil
	}
	m := &uploadMeta{}
	if json.Unmarshal(b, m) != nil || m.ID != id {
		return nil
	}
	u.m[id] = m
	return m
}
