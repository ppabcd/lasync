package core

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Folder sync: what the local API (the apps) can ask and change.

func (m *syncMgr) folder(id string) *folder {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.folders[id]
}

func (m *syncMgr) list() []*folder {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*folder, 0, len(m.folders))
	for _, f := range m.folders {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b *folder) int { return strings.Compare(a.cfg.Label, b.cfg.Label) })
	return out
}

func (m *syncMgr) statuses() []FolderStatus {
	out := []FolderStatus{}
	for _, f := range m.list() {
		f.mu.Lock()
		st := FolderStatus{
			ID: f.cfg.ID, Label: f.cfg.Label, Path: f.cfg.Path, Peers: []FolderPeer{},
			State: f.state, Error: f.err, NeedFiles: f.needFiles, NeedBytes: f.needBytes,
			DoneBytes: f.doneBytes.Load(), Skipped: len(f.skipped), LastSync: f.lastSync,
		}
		for _, e := range f.index {
			if !e.Deleted {
				st.Files++
				st.Bytes += e.Size
			}
		}
		peers := slices.Clone(f.cfg.Peers)
		names := f.cfg.PeerNames
		f.mu.Unlock()
		for _, id := range peers {
			fp := FolderPeer{ID: id, Name: names[id]}
			if p, ok := m.d.peers.get(id); ok {
				fp.Name, fp.Online = p.Name, p.Online
			}
			st.Peers = append(st.Peers, fp)
		}
		out = append(out, st)
	}
	return out
}

func (m *syncMgr) inviteList() []Invite {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Invite{}
	for _, inv := range m.invites {
		out = append(out, inv)
	}
	slices.SortFunc(out, func(a, b Invite) int { return a.At.Compare(b.At) })
	return out
}

// create: start syncing a local folder with one device and send it an invite.
func (m *syncMgr) create(path, peerQuery string) (FolderStatus, error) {
	if !filepath.IsAbs(path) {
		return FolderStatus{}, errors.New("folder path must be absolute")
	}
	path = filepath.Clean(path)
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		return FolderStatus{}, fmt.Errorf("%s is not a folder", path)
	}
	peer, ok := m.d.peers.find(peerQuery)
	if !ok {
		return FolderStatus{}, fmt.Errorf("device %q not found or offline", peerQuery)
	}
	if err := m.d.pair.ready(peer.ID); err != nil {
		return FolderStatus{}, fmt.Errorf("%s: %w", peer.Name, err)
	}
	for _, f := range m.list() {
		if samePath(f.cfg.Path, path) {
			return FolderStatus{}, errors.New("this folder is already synced")
		}
	}
	cfg := SyncFolder{
		ID: randomID() + randomID(), Label: filepath.Base(path), Path: path,
		Peers: []string{peer.ID}, PeerNames: map[string]string{peer.ID: peer.Name},
		Key: randomID() + randomID(),
	}
	if err := m.sendInvite(peer, cfg); err != nil {
		return FolderStatus{}, fmt.Errorf("invite to %s failed: %w", peer.Name, err)
	}
	m.mu.Lock()
	m.folders[cfg.ID] = m.openFolder(cfg)
	m.mu.Unlock()
	m.saveConfig()
	m.poke()
	log.Printf("📁 sync folder %s with %s (waiting for acceptance)", path, peer.Name)
	return m.status(cfg.ID), nil
}

func (m *syncMgr) status(id string) FolderStatus {
	for _, s := range m.statuses() {
		if s.ID == id {
			return s
		}
	}
	return FolderStatus{}
}

// accept: accept an invite; empty path = ~/LaSync/<label>.
func (m *syncMgr) accept(id, path string) (FolderStatus, error) {
	m.mu.Lock()
	inv, ok := m.invites[id]
	m.mu.Unlock()
	if !ok {
		return FolderStatus{}, errors.New("invite not found")
	}
	if path == "" {
		name := safeName(inv.Label)
		if name == "" {
			name = "Folder"
		}
		root := m.root
		if root == "" {
			root = DefaultSyncRoot()
		}
		path = filepath.Join(root, name)
		if entries, err := os.ReadDir(path); err == nil && len(entries) > 0 {
			path = uniqueDir(path) // do not mix with another folder that happens to have the same name
		}
	}
	if !filepath.IsAbs(path) {
		return FolderStatus{}, errors.New("folder path must be absolute")
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return FolderStatus{}, err
	}
	cfg := SyncFolder{
		ID: inv.FolderID, Label: inv.Label, Path: filepath.Clean(path),
		Peers: []string{inv.FromID}, PeerNames: map[string]string{inv.FromID: inv.FromName},
		Key: inv.Key,
	}
	m.mu.Lock()
	delete(m.invites, id)
	m.folders[cfg.ID] = m.openFolder(cfg)
	m.mu.Unlock()
	m.saveConfig()
	m.poke()
	log.Printf("📁 accepted sync folder %q from %s → %s", inv.Label, inv.FromName, path)
	return m.status(cfg.ID), nil
}

func (m *syncMgr) decline(id string) {
	m.mu.Lock()
	delete(m.invites, id)
	m.mu.Unlock()
	m.saveConfig()
}

// remove: stop syncing. Files on disk are left untouched.
func (m *syncMgr) remove(id string) error {
	m.mu.Lock()
	_, ok := m.folders[id]
	delete(m.folders, id)
	m.mu.Unlock()
	if !ok {
		return errors.New("folder not found")
	}
	os.Remove(m.indexPath(id))
	m.saveConfig()
	return nil
}

func (m *syncMgr) poke() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}
