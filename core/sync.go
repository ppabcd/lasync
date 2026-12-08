package core

// Two-way folder sync between devices (like Resilio/Syncthing, simplified).
//
// Each folder has an index: one FileEntry per file (hash, version, sequence number).
//   - Local scan every syncEvery: new/changed/missing file -> new entry with
//     Version = ++clock (Lamport clock) and Seq = ++seq.
//   - Pull from peer: GET index?since=<last seq> -> changes only.
//   - The higher version wins. If both sides changed since the last sync
//     (Base), both are kept: the local version is renamed to
//     "name (conflict from X ...).ext".
//   - Files deleted by sync are moved to <folder>/.lasync/trash.
//   - A folder that cannot be found (disk unplugged) is NOT treated as deleted.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const syncEvery = 3 * time.Second

type SyncFolder struct {
	ID        string            `json:"id"`
	Label     string            `json:"label"`
	Path      string            `json:"path"`
	Peers     []string          `json:"peers"`
	PeerNames map[string]string `json:"peer_names"`
	// Key: a random per-folder secret, shared via the invite. Every device-to-device request
	// for this folder must carry it (X-LaSync-Key); a device ID alone can be spoofed.
	Key string `json:"key,omitempty"`
}

type Invite struct {
	FolderID string    `json:"folder_id"`
	Label    string    `json:"label"`
	FromID   string    `json:"from_id"`
	FromName string    `json:"from_name"`
	Key      string    `json:"key,omitempty"`
	At       time.Time `json:"at"`
}

type FolderPeer struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
}

// FolderStatus: for the UI.
type FolderStatus struct {
	ID        string       `json:"id"`
	Label     string       `json:"label"`
	Path      string       `json:"path"`
	Peers     []FolderPeer `json:"peers"`
	State     string       `json:"state"` // idle, syncing, waiting, pending, unpaired, retrying, error, scanning
	Error     string       `json:"error,omitempty"`
	Files     int          `json:"files"`
	Bytes     int64        `json:"bytes"`
	NeedFiles int          `json:"need_files"`
	NeedBytes int64        `json:"need_bytes"`
	DoneBytes int64        `json:"done_bytes"`
	Skipped   int          `json:"skipped"`
	LastSync  time.Time    `json:"last_sync"`
}

type FileEntry struct {
	Path    string `json:"path"` // relative, "/" separator
	Size    int64  `json:"size"`
	ModTime int64  `json:"mtime"` // unix nano (local)
	Hash    string `json:"hash"`  // sha256 hex; "" if deleted
	Deleted bool   `json:"deleted,omitempty"`
	Version int64  `json:"version"` // Lamport clock; higher = newer
	Origin  string `json:"origin"`  // device that created this version (tie-breaker)
	Seq     int64  `json:"seq"`     // change sequence in its owner's index
	Base    string `json:"base,omitempty"`
	// Base (local only): the last hash known to match the peer. Hash != Base
	// means the file was changed here since the last sync.
}

type folder struct {
	mu       sync.Mutex
	cfg      SyncFolder
	index    map[string]*FileEntry
	clock    int64
	seq      int64
	peerSeq  map[string]int64 // last processed seq per peer
	keyTried time.Time        // last key migration attempt
	dirty    bool

	state     string
	err       string
	needFiles int
	needBytes int64
	doneBytes atomic.Int64
	lastSync  time.Time
	skipped   map[string]string
}

type syncMgr struct {
	d       *Daemon
	dir     string
	mu      sync.Mutex
	folders map[string]*folder
	invites map[string]Invite
	kick    chan struct{}

	senders map[string]*sender // per peer, reused across rounds (path & probe are kept)

	root       string   // where accepted sync folders go; empty = DefaultSyncRoot()
	autoAccept []string // IDs/names of devices whose invites are auto-accepted; "*" = all
}

func newSyncMgr(d *Daemon, configDir string) *syncMgr {
	m := &syncMgr{
		d: d, dir: configDir,
		folders: map[string]*folder{}, invites: map[string]Invite{},
		kick: make(chan struct{}, 1),
	}
	m.load()
	return m
}

// folderKey is the folder key a peer sent; X-Oper-Key is the header from before the rename.
func folderKey(r *http.Request) string {
	if k := r.Header.Get("X-LaSync-Key"); k != "" {
		return k
	}
	return r.Header.Get("X-Oper-Key")
}

// DefaultSyncRoot: default location for accepted sync folders (~/LaSync).
func DefaultSyncRoot() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, "LaSync")
}

// ---------- persistence ----------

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
	if err := writeFileAtomic(m.configPath(), b); err != nil {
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
	if err := writeFileAtomic(m.indexPath(id), b); err != nil {
		log.Printf("⚠️  save index: %v", err)
	}
}

func writeFileAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---------- API for the UI ----------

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

// ---------- loop ----------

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

// ---------- pull from peer ----------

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
	hideDir(filepath.Join(root, ".lasync"))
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
			body := watchStall(ctx, cancel, resp.Body) // a pulled cable fails in seconds, then the next path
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
		hideDir(filepath.Join(root, ".lasync"))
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

// ---------- file names ----------

func ignoredName(name string) bool {
	switch name {
	case ".lasync", ".oper", ".DS_Store", "Thumbs.db", "desktop.ini", "$RECYCLE.BIN", "System Volume Information",
		".Trashes", ".Spotlight-V100", ".fseventsd", ".TemporaryItems", "Icon\r":
		return true
	}
	return strings.HasPrefix(name, "._") || strings.HasPrefix(name, "~$") || strings.HasPrefix(name, ".~lock.")
}

func ignoredRel(rel string) bool {
	for _, seg := range strings.Split(rel, "/") {
		if ignoredName(seg) {
			return true
		}
	}
	return false
}

// validRel: a safe relative path that can be created on both Mac and Windows.
func validRel(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." || safeName(seg) != seg || reservedWin(seg) {
			return false
		}
	}
	return true
}

// reservedWin: DOS device names that cannot be file names on Windows,
// even with any extension ("nul.txt", "COM1.log").
func reservedWin(seg string) bool {
	base := strings.ToUpper(seg)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimRight(base, " ")
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) {
		return base[3] >= '1' && base[3] <= '9'
	}
	return false
}

// insideRoot: dst (after following symlinks/junctions in its parent folders) must stay
// inside root. Prevents entries like "tautan/x" from writing outside the sync folder.
func insideRoot(root, dst string) error {
	rr, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	// nearest existing parent folder
	dir := filepath.Dir(dst)
	rest := ""
	for {
		if _, err := os.Lstat(dir); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
	rd, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	full := filepath.Join(rd, rest)
	rel, err := filepath.Rel(rr, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %s escapes the sync folder", dst)
	}
	// the target file itself must not be a symlink
	if st, err := os.Lstat(dst); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink, skipped", dst)
	}
	return nil
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// ---------- HTTP between devices ----------

func (m *syncMgr) authorized(w http.ResponseWriter, r *http.Request) *folder {
	f := m.folder(r.PathValue("id"))
	if f == nil {
		writeErr(w, 404, "unknown folder")
		return nil
	}
	dev := authed(r)
	f.mu.Lock()
	ok := slices.Contains(f.cfg.Peers, dev) &&
		(f.cfg.Key == "" || subtle.ConstantTimeCompare([]byte(folderKey(r)), []byte(f.cfg.Key)) == 1)
	f.mu.Unlock()
	if !ok {
		writeErr(w, 403, "device not allowed for this folder")
		return nil
	}
	return f
}

func (m *syncMgr) handleIndex(w http.ResponseWriter, r *http.Request) {
	f := m.authorized(w, r)
	if f == nil {
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	f.mu.Lock()
	out := []FileEntry{}
	for _, e := range f.index {
		if e.Seq > since {
			c := *e
			c.Base = ""
			out = append(out, c)
		}
	}
	seq := f.seq
	f.mu.Unlock()
	writeJSON(w, 200, map[string]any{"seq": seq, "entries": out})
}

func (m *syncMgr) handleFile(w http.ResponseWriter, r *http.Request) {
	f := m.authorized(w, r)
	if f == nil {
		return
	}
	rel, hash := r.URL.Query().Get("path"), r.URL.Query().Get("hash")
	if !validRel(rel) && !validRelLocal(rel) {
		writeErr(w, 400, "invalid path")
		return
	}
	f.mu.Lock()
	e, root := f.index[rel], f.cfg.Path
	var size, mtime int64
	ok := e != nil && !e.Deleted && e.Hash == hash
	if ok {
		size, mtime = e.Size, e.ModTime
	}
	f.mu.Unlock()
	if !ok {
		writeErr(w, 409, "file has changed")
		return
	}
	src := filepath.Join(root, filepath.FromSlash(rel))
	if insideRoot(root, src) != nil {
		writeErr(w, 403, "path outside the folder")
		return
	}
	if lst, err := os.Lstat(src); err != nil || !lst.Mode().IsRegular() {
		writeErr(w, 409, "not a regular file")
		return
	}
	fh, err := os.Open(src)
	if err != nil {
		writeErr(w, 409, "file cannot be opened")
		return
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || st.Size() != size || st.ModTime().UnixNano() != mtime {
		writeErr(w, 409, "file is changing")
		return
	}
	http.ServeContent(w, r, "", st.ModTime(), fh)
}

// validRelLocal: a path valid on this OS even if invalid on Windows (e.g. "a:b" on Mac),
// so other Mac peers can still fetch it.
func validRelLocal(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func (m *syncMgr) handleInvite(w http.ResponseWriter, r *http.Request) {
	var inv Invite
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&inv); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if len(inv.FolderID) != 32 || strings.Trim(inv.FolderID, "0123456789abcdef") != "" || inv.FromID == "" ||
		len(inv.Key) > 128 {
		writeErr(w, 400, "invalid invite")
		return
	}
	if inv.FromID != authed(r) {
		writeErr(w, 403, "the invite does not come from the connected device")
		return
	}
	inv.At = time.Now()
	if f := m.folder(inv.FolderID); f != nil {
		f.mu.Lock()
		keyOK := f.cfg.Key != "" && subtle.ConstantTimeCompare([]byte(inv.Key), []byte(f.cfg.Key)) == 1
		// Migration of old folders without a key: an already registered peer may provide the key
		// (once only; after that the key is required).
		if f.cfg.Key == "" && len(inv.Key) >= 32 && slices.Contains(f.cfg.Peers, inv.FromID) {
			f.cfg.Key, keyOK = inv.Key, true
			log.Printf("🔑 folder %q now uses the key from %s", f.cfg.Label, inv.FromName)
		}
		if !keyOK {
			f.mu.Unlock()
			writeErr(w, 403, "folder already exists; key mismatch")
			return
		}
		if !slices.Contains(f.cfg.Peers, inv.FromID) {
			f.cfg.Peers = append(f.cfg.Peers, inv.FromID)
			f.cfg.PeerNames[inv.FromID] = inv.FromName
		}
		f.mu.Unlock()
		m.saveConfig()
		writeJSON(w, 200, map[string]string{"status": "exists"})
		return
	}
	m.mu.Lock()
	m.invites[inv.FolderID] = inv
	m.mu.Unlock()
	m.saveConfig()
	log.Printf("📨 sync folder invite %q from %s", inv.Label, inv.FromName)
	if m.shouldAutoAccept(inv) {
		go func() {
			if _, err := m.accept(inv.FolderID, ""); err != nil {
				log.Printf("⚠️  auto-accept %q: %v", inv.Label, err)
			}
		}()
	}
	writeJSON(w, 200, map[string]string{"status": "menunggu"})
}

func (m *syncMgr) sendInvite(p Peer, cfg SyncFolder) error {
	s := &sender{d: m.d, peer: p}
	base, err := s.base()
	if err != nil {
		return err
	}
	body, _ := json.Marshal(Invite{FolderID: cfg.ID, Label: cfg.Label, FromID: m.d.me.ID, FromName: m.d.me.Name, Key: cfg.Key})
	_, err = s.call(apiCall{method: "POST", url: base + "/v1/folders/invite", body: bytes.NewReader(body)}, nil)
	return err
}

func (m *syncMgr) shouldAutoAccept(inv Invite) bool {
	for _, a := range m.autoAccept {
		if a == "*" || a == inv.FromID || strings.EqualFold(a, inv.FromName) {
			return true
		}
	}
	return false
}

// uniqueDir: "Foto" -> "Foto 2", "Foto 3", ... whichever does not exist yet.
func uniqueDir(p string) string {
	for i := 2; ; i++ {
		c := fmt.Sprintf("%s %d", p, i)
		if _, err := os.Stat(c); os.IsNotExist(err) {
			return c
		}
	}
}

// migrateKey: folders from older versions have no key yet. The device with the smallest ID
// creates a key and sends it to peers via an invite (they adopt it because
// the sender is already registered). If a peer is still on an old version, retry later.
func (m *syncMgr) migrateKey(f *folder) {
	f.mu.Lock()
	cfg := f.cfg
	tried := f.keyTried
	f.mu.Unlock()
	if cfg.Key != "" || len(cfg.Peers) == 0 || time.Since(tried) < time.Minute {
		return
	}
	for _, id := range cfg.Peers {
		if id < m.d.me.ID {
			return // that peer is responsible for creating the key
		}
	}
	f.mu.Lock()
	f.keyTried = time.Now()
	f.mu.Unlock()
	cfg.Key = randomID() + randomID()
	for _, id := range cfg.Peers {
		p, ok := m.d.peers.get(id)
		if !ok || !p.Online {
			return // all peers must receive the same key
		}
		if err := m.sendInvite(p, cfg); err != nil {
			log.Printf("⚠️  send folder key %q to %s: %v", cfg.Label, p.Name, err)
			return
		}
	}
	f.mu.Lock()
	f.cfg.Key = cfg.Key
	f.mu.Unlock()
	m.saveConfig()
	log.Printf("🔑 folder %q now uses a key", cfg.Label)
}
