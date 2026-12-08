package core

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"lansync/internal/netlink"
)

// Speed test: measure each path to one device (cable, WiFi) one at a time:
// latency (median of 7 pings), download and upload for a few seconds.
// Paths are tested in turn, not concurrently, so they do not compete.

const (
	speedDefault = 3 * time.Second
	speedMax     = 10 * time.Second
)

type SpeedResult struct {
	Addr     string  `json:"addr"`
	Iface    string  `json:"iface"`
	Kind     string  `json:"kind"`      // "cable" | "wifi" | "lan"
	LinkMbps int64   `json:"link_mbps"` // local interface link speed (0 = unknown)
	PingMs   float64 `json:"ping_ms"`
	DownMBs  float64 `json:"down_mbs"`
	UpMBs    float64 `json:"up_mbs"`
	Error    string  `json:"error,omitempty"`
}

type SpeedReport struct {
	PeerID   string        `json:"peer_id"`
	Peer     string        `json:"peer"`
	Running  bool          `json:"running"`
	Phase    string        `json:"phase,omitempty"` // e.g. "Cable: download…"
	Results  []SpeedResult `json:"results"`
	Error    string        `json:"error,omitempty"`
	Started  time.Time     `json:"started"`
	Finished time.Time     `json:"finished"`
}

type speedTable struct {
	mu sync.Mutex
	m  map[string]*SpeedReport // per peer ID: latest result
}

func newSpeedTable() *speedTable { return &speedTable{m: map[string]*SpeedReport{}} }

func (t *speedTable) list() []SpeedReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := []SpeedReport{}
	for _, r := range t.m {
		c := *r
		c.Results = slices.Clone(r.Results)
		if c.Results == nil {
			c.Results = []SpeedResult{}
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b SpeedReport) int { return b.Started.Compare(a.Started) })
	return out
}

func (t *speedTable) update(id string, f func(r *SpeedReport)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if r := t.m[id]; r != nil {
		f(r)
	}
}

// SpeedTests: latest result per device (for the UI).
func (d *Daemon) SpeedTests() []SpeedReport { return d.speed.list() }

// StartSpeedTest: start a test in the background; results show up in SpeedTests / State.
func (d *Daemon) StartSpeedTest(peerQuery string, dur time.Duration) (SpeedReport, error) {
	p, ok := d.peers.find(peerQuery)
	if !ok {
		return SpeedReport{}, fmt.Errorf("device %q not found or offline", peerQuery)
	}
	if err := d.pair.ready(p.ID); err != nil {
		return SpeedReport{}, fmt.Errorf("%s: %w", p.Name, err)
	}
	if dur <= 0 {
		dur = speedDefault
	}
	dur = min(dur, speedMax)

	d.speed.mu.Lock()
	if r := d.speed.m[p.ID]; r != nil && r.Running {
		d.speed.mu.Unlock()
		return SpeedReport{}, errors.New("a speed test to this device is already running")
	}
	r := &SpeedReport{PeerID: p.ID, Peer: p.Name, Running: true, Phase: "Preparing…", Results: []SpeedResult{}, Started: time.Now()}
	d.speed.m[p.ID] = r
	snap := *r
	d.speed.mu.Unlock()

	go d.runSpeedTest(p, dur)
	return snap, nil
}

// SpeedTest: synchronous version (the CLI waits by polling the API; tests use this).
func (d *Daemon) SpeedTest(peerQuery string, dur time.Duration) (SpeedReport, error) {
	r, err := d.StartSpeedTest(peerQuery, dur)
	if err != nil {
		return r, err
	}
	for {
		time.Sleep(100 * time.Millisecond)
		for _, x := range d.SpeedTests() {
			if x.PeerID == r.PeerID && !x.Running {
				return x, nil
			}
		}
	}
}

type speedPath struct {
	addr  string
	local localAddr
	kind  string
	mbps  int64
}

// speedPaths: peer addresses that have a local interface on the same subnet
// (other addresses, e.g. Hyper-V adapters on Windows, are simply unreachable).
func speedPaths(p Peer) []speedPath {
	wired := map[string]netlink.LinkInfo{}
	if links, err := netlink.Links(); err == nil {
		for _, l := range links {
			wired[l.Iface] = l
		}
	}
	var out []speedPath
	for _, a := range p.Addrs {
		ip := net.ParseIP(a)
		if ip == nil {
			continue
		}
		la, ok := ifaceFor(ip)
		if !ok {
			continue
		}
		sp := speedPath{addr: a, local: la, kind: "lan"}
		if l, ok := wired[la.Iface]; ok {
			sp.mbps = l.SpeedMbps
			if l.Wired {
				sp.kind = "cable"
			} else {
				sp.kind = "wifi"
			}
		} else if ip.IsLinkLocalUnicast() {
			sp.kind = "cable"
		}
		out = append(out, sp)
	}
	// cable first, then the rest
	slices.SortStableFunc(out, func(a, b speedPath) int {
		return boolInt(a.kind != "cable") - boolInt(b.kind != "cable")
	})
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func kindLabel(k string) string {
	switch k {
	case "cable":
		return "Cable"
	case "wifi":
		return "Wi-Fi"
	}
	return "LAN"
}
