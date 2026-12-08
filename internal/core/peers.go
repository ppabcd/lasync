package core

import (
	"log"
	"slices"
	"strings"
	"sync"
	"time"
)

const peerTimeout = 7 * time.Second

type Peer struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	OS       string    `json:"os"`
	Port     int       `json:"port"`
	Addrs    []string  `json:"addrs"`
	LastSeen time.Time `json:"last_seen"`
	Online   bool      `json:"online"`

	// Secure connection (see pairing.go): "", "pending", "waiting", "paired", "mismatch".
	Pair   string `json:"pair"`
	Code   string `json:"code,omitempty"`   // 6-digit code while pending
	Always bool   `json:"always,omitempty"` // remembered permanently (not just this session)
}

type PeerTable struct {
	mu sync.Mutex
	m  map[string]*Peer
}

func newPeerTable() *PeerTable { return &PeerTable{m: map[string]*Peer{}} }

func (t *PeerTable) update(a Announce) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p, ok := t.m[a.ID]
	switch {
	case !ok:
		p = &Peer{ID: a.ID}
		t.m[a.ID] = p
		log.Printf("✅ found: %s (%s) paths %v", a.Name, a.OS, a.Addrs)
	case time.Since(p.LastSeen) > peerTimeout:
		log.Printf("✅ %s back online, paths %v", a.Name, a.Addrs)
	case !slices.Equal(p.Addrs, a.Addrs):
		log.Printf("🔁 %s paths changed: %v → %v", a.Name, p.Addrs, a.Addrs)
	}
	p.Name, p.OS, p.Port, p.Addrs, p.LastSeen = a.Name, a.OS, a.Port, a.Addrs, time.Now()
}

// add is used by tests to insert a peer without discovery.
func (t *PeerTable) add(p Peer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p.LastSeen = time.Now()
	t.m[p.ID] = &p
}

func (t *PeerTable) list() []Peer {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Peer, 0, len(t.m))
	for _, p := range t.m {
		c := *p
		c.Addrs = slices.Clone(p.Addrs)
		c.Online = time.Since(p.LastSeen) < peerTimeout
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Peer) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (t *PeerTable) get(id string) (Peer, bool) {
	for _, p := range t.list() {
		if p.ID == id {
			return p, true
		}
	}
	return Peer{}, false
}

// find: match by ID, exact name, or name prefix (case-insensitive).
// Online peers only; if several match, take the most recently seen.
func (t *PeerTable) find(q string) (Peer, bool) {
	q = strings.ToLower(q)
	var best Peer
	found := false
	for _, p := range t.list() {
		name := strings.ToLower(p.Name)
		if !p.Online || (p.ID != q && name != q && !strings.HasPrefix(name, q)) {
			continue
		}
		if !found || p.LastSeen.After(best.LastSeen) {
			best, found = p, true
		}
	}
	return best, found
}
