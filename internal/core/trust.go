package core

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"lansync/internal/fsutil"
)

const (
	sessionGrace   = 30 * time.Second // "this session" trust ends after the device is gone this long
	pendingTTL     = 10 * time.Minute // unanswered connect requests are dropped after this
	declineCoolOff = 10 * time.Minute // a declined certificate cannot ask again for this long
)

// Pair states shown to the user.
const (
	pairNone     = ""         // not connected
	pairPending  = "pending"  // code shown, waiting for the user here
	pairWaiting  = "waiting"  // accepted here, waiting for the other device
	pairPaired   = "paired"   // both sides accepted
	pairMismatch = "mismatch" // the device's certificate changed: send nothing
)

var (
	errNotPaired  = errors.New("not connected")
	errFpMismatch = errors.New("the device's certificate changed (possible interception, or LaSync was reinstalled there)")
)

// Trust is a device the user accepted here, pinned to its certificate.
type Trust struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Fp     string    `json:"fp"`
	Always bool      `json:"always"`
	Since  time.Time `json:"since"`
}

// Pending is a connection waiting for the user's confirmation on THIS device.
type Pending struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Fp       string    `json:"-"`
	Code     string    `json:"code"`
	Incoming bool      `json:"incoming"` // the other device started it
	At       time.Time `json:"at"`
}

type pairMgr struct {
	d    *Daemon
	path string

	mu          sync.Mutex
	trusted     map[string]Trust      // by device ID
	pending     map[string]*Pending   // by device ID
	remoteOK    map[string]bool       // that device accepted us too
	mismatch    map[string]bool       // a certificate other than the pinned one was seen
	offline     map[string]time.Time  // since when a session-trusted device is gone
	declined    map[string]time.Time  // by fingerprint
	commits     map[string]*sasCommit // responder side: exchanges waiting for the reveal, by device ID
	commitTimes []time.Time           // when recent exchanges started (rate limit)
	abandoned   int                   // exchanges never revealed since start
	clients     map[string]*http.Client
}

func newPairMgr(d *Daemon, configDir string) *pairMgr {
	m := &pairMgr{
		d: d, path: filepath.Join(configDir, "trusted.json"),
		trusted: map[string]Trust{}, pending: map[string]*Pending{}, remoteOK: map[string]bool{},
		mismatch: map[string]bool{}, offline: map[string]time.Time{}, declined: map[string]time.Time{},
		clients: map[string]*http.Client{}, commits: map[string]*sasCommit{},
	}
	m.load()
	return m
}

func (m *pairMgr) load() {
	b, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var list []Trust
	if err := json.Unmarshal(b, &list); err != nil {
		log.Printf("⚠️  ignoring unreadable %s: %v", m.path, err)
		return
	}
	for _, t := range list {
		if t.Always && len(t.Fp) == 64 {
			m.trusted[t.ID] = t
		}
	}
}

// save writes the "always" trusts; session trusts live in memory only.
func (m *pairMgr) save() {
	m.mu.Lock()
	list := []Trust{}
	for _, t := range m.trusted {
		if t.Always {
			list = append(list, t)
		}
	}
	m.mu.Unlock()
	slices.SortFunc(list, func(a, b Trust) int { return a.Since.Compare(b.Since) })
	b, _ := json.MarshalIndent(list, "", "  ")
	if err := fsutil.WriteAtomic(m.path, b); err != nil {
		log.Printf("⚠️  saving trusted devices: %v", err)
	}
}

// fpFor is the pinned fingerprint of a device, "" when it is not trusted.
func (m *pairMgr) fpFor(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.trusted[id].Fp
}

func (m *pairMgr) idForFp(fp string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, t := range m.trusted {
		if t.Fp == fp {
			return id, true
		}
	}
	return "", false
}

// state reports the pair state, the code to compare while pending, and whether the trust is kept.
func (m *pairMgr) state(id string) (state, code string, always bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.trusted[id]
	switch {
	case m.mismatch[id]:
		return pairMismatch, "", t.Always
	case m.pending[id] != nil:
		return pairPending, m.pending[id].Code, false
	case !ok:
		return pairNone, "", false
	case !m.remoteOK[id]:
		return pairWaiting, "", t.Always
	}
	return pairPaired, "", t.Always
}

// ready tells whether data may be sent to the device, and what to do if not.
func (m *pairMgr) ready(id string) error {
	switch st, _, _ := m.state(id); st {
	case pairPaired:
		return nil
	case pairWaiting:
		return errors.New("waiting for that device to accept the connection")
	case pairMismatch:
		return errFpMismatch
	case pairPending:
		return errors.New("compare the code and accept the connection first")
	}
	return errors.New("not connected: connect to the device first")
}

func (m *pairMgr) list() []Pending {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Pending{}
	for _, p := range m.pending {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b Pending) int { return a.At.Compare(b.At) })
	return out
}

// addPending shows a connect request with its code; a newer exchange replaces an older one.
func (m *pairMgr) addPending(p Pending) Pending {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.At = time.Now()
	m.pending[p.ID] = &p
	return p
}

// hasPendingFp: this certificate is in a connect exchange the user here has not answered yet.
func (m *pairMgr) hasPendingFp(fp string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.pending {
		if p.Fp == fp {
			return true
		}
	}
	return false
}

// recentlyDeclined: the user here declined this certificate a moment ago.
func (m *pairMgr) recentlyDeclined(fp string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Since(m.declined[fp]) < declineCoolOff
}

// confirm: the user compared the code on this device and accepted.
func (m *pairMgr) confirm(id string, always bool) error {
	m.mu.Lock()
	p := m.pending[id]
	if p == nil {
		m.mu.Unlock()
		return errors.New("no connect request from that device")
	}
	m.trusted[id] = Trust{ID: id, Name: p.Name, Fp: p.Fp, Always: always, Since: time.Now()}
	m.resetLocked(id)
	m.mu.Unlock()
	m.save()
	log.Printf("🔐 accepted %s (%s), fingerprint %s…", p.Name, trustScope(always), p.Fp[:16])
	go m.checkRemote(id)
	return nil
}

func trustScope(always bool) string {
	if always {
		return "always"
	}
	return "this session"
}

// cancel declines a pending request; the same certificate may not ask again for a while.
func (m *pairMgr) cancel(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.pending[id]; p != nil {
		m.declined[p.Fp] = time.Now()
	}
	delete(m.pending, id)
}

// forget removes the trust; the device has to be connected again.
func (m *pairMgr) forget(id string) {
	m.mu.Lock()
	delete(m.trusted, id)
	m.resetLocked(id)
	m.mu.Unlock()
	m.save()
}

// resetLocked clears everything learned about a device's connection. Caller holds m.mu.
func (m *pairMgr) resetLocked(id string) {
	delete(m.pending, id)
	delete(m.remoteOK, id)
	delete(m.mismatch, id)
	delete(m.offline, id)
	if c := m.clients[id]; c != nil {
		c.CloseIdleConnections()
		delete(m.clients, id)
	}
}
