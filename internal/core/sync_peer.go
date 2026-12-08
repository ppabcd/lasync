package core

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Folder sync: the endpoints other devices call (index, file, invite).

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
