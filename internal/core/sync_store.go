package core

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"lansync/internal/fsutil"
)

// Folder sync: saving folder settings and indexes.

type syncConfig struct {
	Folders []SyncFolder `json:"folders"`
	Invites []Invite     `json:"invites"`
}

type indexFile struct {
	Clock   int64        `json:"clock"`
	Seq     int64        `json:"seq"`
	Entries []*FileEntry `json:"entries"`
}

func (m *syncMgr) configPath() string { return filepath.Join(m.dir, "sync.json") }
func (m *syncMgr) indexPath(id string) string {
	return filepath.Join(m.dir, "index", id+".json")
}

func (m *syncMgr) load() {
	var c syncConfig
	if b, err := os.ReadFile(m.configPath()); err == nil {
		if err := json.Unmarshal(b, &c); err != nil {
			log.Printf("⚠️  sync.json is corrupt: %v", err)
		}
	}
	for _, inv := range c.Invites {
		m.invites[inv.FolderID] = inv
	}
	for _, cfg := range c.Folders {
		m.folders[cfg.ID] = m.openFolder(cfg)
	}
}

func (m *syncMgr) openFolder(cfg SyncFolder) *folder {
	if cfg.PeerNames == nil {
		cfg.PeerNames = map[string]string{}
	}
	f := &folder{cfg: cfg, index: map[string]*FileEntry{}, peerSeq: map[string]int64{},
		skipped: map[string]string{}, state: "scanning"}
	var idx indexFile
	if b, err := os.ReadFile(m.indexPath(cfg.ID)); err == nil && json.Unmarshal(b, &idx) == nil {
		f.clock, f.seq = idx.Clock, idx.Seq
		for _, e := range idx.Entries {
			f.index[e.Path] = e
		}
	}
	return f
}

func (m *syncMgr) saveConfig() {
	m.mu.Lock()
	c := syncConfig{Folders: []SyncFolder{}, Invites: []Invite{}}
	for _, f := range m.folders {
		f.mu.Lock()
		c.Folders = append(c.Folders, f.cfg)
		f.mu.Unlock()
	}
	for _, inv := range m.invites {
		c.Invites = append(c.Invites, inv)
	}
	m.mu.Unlock()
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := fsutil.WriteAtomic(m.configPath(), b); err != nil {
		log.Printf("⚠️  save sync.json: %v", err)
	}
}

func (m *syncMgr) saveIndex(f *folder) {
	f.mu.Lock()
	if !f.dirty {
		f.mu.Unlock()
		return
	}
	idx := indexFile{Clock: f.clock, Seq: f.seq}
	for _, e := range f.index {
		idx.Entries = append(idx.Entries, e)
	}
	b, _ := json.Marshal(idx)
	f.dirty = false
	id := f.cfg.ID
	f.mu.Unlock()
	if err := fsutil.WriteAtomic(m.indexPath(id), b); err != nil {
		log.Printf("⚠️  save index: %v", err)
	}
}
