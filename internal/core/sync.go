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
	"net/http"
	"os"
	"path/filepath"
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
