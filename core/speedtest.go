package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"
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
	wired := map[string]LinkInfo{}
	if links, err := Links(); err == nil {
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

func (d *Daemon) runSpeedTest(p Peer, dur time.Duration) {
	id := p.ID
	defer d.speed.update(id, func(r *SpeedReport) {
		r.Running, r.Phase, r.Finished = false, "", time.Now()
	})
	paths := speedPaths(p)
	if len(paths) == 0 {
		d.speed.update(id, func(r *SpeedReport) { r.Error = "no path to this device" })
		return
	}
	for i, sp := range paths {
		res := SpeedResult{Addr: sp.addr, Iface: sp.local.Iface, Kind: sp.kind, LinkMbps: sp.mbps}
		d.speed.update(id, func(r *SpeedReport) { r.Results = append(r.Results, res) })
		set := func(f func(x *SpeedResult)) {
			d.speed.update(id, func(r *SpeedReport) { f(&r.Results[i]); res = r.Results[i] })
		}
		phase := func(s string) {
			d.speed.update(id, func(r *SpeedReport) { r.Phase = kindLabel(sp.kind) + ": " + s })
		}
		sc := speedConn{base: peerURL(sp.addr, p.Port), c: d.pair.freshClient(p.ID)}

		phase("ping…")
		ping, err := sc.ping(p.ID)
		if err != nil {
			set(func(x *SpeedResult) { x.Error = "unreachable" })
			continue
		}
		set(func(x *SpeedResult) { x.PingMs = ping })

		phase("download…")
		down, err := sc.down(dur)
		if err != nil {
			set(func(x *SpeedResult) { x.Error = err.Error() })
			continue
		}
		set(func(x *SpeedResult) { x.DownMBs = down })

		phase("upload…")
		up, err := sc.up(dur)
		if err != nil {
			set(func(x *SpeedResult) { x.Error = err.Error() })
			continue
		}
		set(func(x *SpeedResult) { x.UpMBs = up })
		log.Printf("⏱  %s via %s (%s): ping %.1f ms, download %.1f MB/s, upload %.1f MB/s",
			p.Name, sp.addr, sp.local.Iface, ping, down, up)
	}
}

// speedConn measures one path. Its client is pinned to the device and opens a new
// connection per request, so idle connections of other transfers do not skew the result.
type speedConn struct {
	base string
	c    *http.Client
}

func (sc speedConn) ping(wantID string) (float64, error) {
	var rtts []time.Duration
	for range 7 {
		t0 := time.Now()
		var r struct {
			ID string `json:"id"`
		}
		_, err := callJSON(sc.c, apiCall{method: "GET", url: sc.base + "/v1/ping", timeout: time.Second}, &r)
		if err == nil && r.ID == wantID {
			rtts = append(rtts, time.Since(t0))
		}
	}
	if len(rtts) == 0 {
		return 0, errors.New("unreachable")
	}
	slices.Sort(rtts)
	// Windows' clock is coarse for gaps this small (loopback can read 0); at least 1 µs.
	return float64(max(rtts[len(rtts)/2], time.Microsecond).Microseconds()) / 1000, nil
}

func (sc speedConn) send(ctx context.Context, rq apiCall) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, rq.method, sc.base+rq.url, rq.body)
	if err != nil {
		return nil, err
	}
	resp, err := sc.c.Do(req)
	if err != nil || resp.StatusCode == http.StatusOK {
		return resp, err
	}
	defer resp.Body.Close()
	return nil, speedHTTPError(resp)
}

func speedHTTPError(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusNotFound:
		return errors.New("that device does not support speed tests yet (update LaSync there)")
	case http.StatusTooManyRequests:
		return errors.New("that device is running another speed test")
	}
	var e struct{ Error string }
	json.NewDecoder(resp.Body).Decode(&e)
	return fmt.Errorf("HTTP %d %s", resp.StatusCode, e.Error)
}

func (sc speedConn) down(dur time.Duration) (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dur+10*time.Second)
	defer cancel()
	resp, err := sc.send(ctx, apiCall{method: "GET", url: fmt.Sprintf("/v1/speedtest?ms=%d", dur.Milliseconds())})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	t0 := time.Now()
	n, err := io.Copy(io.Discard, resp.Body)
	el := time.Since(t0)
	if err != nil && n == 0 {
		return 0, err
	}
	return mbps(n, el), nil
}

func (sc speedConn) up(dur time.Duration) (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dur+10*time.Second)
	defer cancel()
	t0 := time.Now()
	resp, err := sc.send(ctx, apiCall{method: "POST", url: "/v1/speedtest", body: &timedReader{until: t0.Add(dur)}})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	// The receiver counts: bytes that actually arrived, over its own clock.
	var r struct {
		Bytes int64 `json:"bytes"`
		Ms    int64 `json:"ms"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || r.Ms <= 0 {
		return 0, errors.New("invalid upload answer")
	}
	return mbps(r.Bytes, time.Duration(r.Ms)*time.Millisecond), nil
}

func mbps(n int64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(n) / (1 << 20) / d.Seconds()
}

// speedBuf: 1 MiB of random data (no network device can compress it).
var speedBuf = func() []byte {
	b := make([]byte, 1<<20)
	for i := range b {
		b[i] = byte(rand.Uint32())
	}
	return b
}()

// timedReader: endless data until time runs out.
type timedReader struct {
	until time.Time
	off   int
}

func (t *timedReader) Read(p []byte) (int, error) {
	if time.Now().After(t.until) {
		return 0, io.EOF
	}
	n := copy(p, speedBuf[t.off:])
	t.off = (t.off + n) % len(speedBuf)
	return n, nil
}

// ---- receiver side (peer server) ----

var speedBusy sync.Mutex // one incoming speed test at a time

// speedAllowed: one incoming test at a time (only connected devices get here at all).
func (d *Daemon) speedAllowed(w http.ResponseWriter, r *http.Request) bool {
	if !speedBusy.TryLock() {
		writeErr(w, 429, "another speed test is running")
		return false
	}
	return true
}

func (d *Daemon) handleSpeedDown(w http.ResponseWriter, r *http.Request) {
	if !d.speedAllowed(w, r) {
		return
	}
	defer speedBusy.Unlock()
	ms, _ := strconv.Atoi(r.URL.Query().Get("ms"))
	dur := min(max(time.Duration(ms)*time.Millisecond, 500*time.Millisecond), speedMax)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(200)
	until := time.Now().Add(dur)
	for time.Now().Before(until) {
		if _, err := w.Write(speedBuf); err != nil {
			return
		}
	}
}

func (d *Daemon) handleSpeedUp(w http.ResponseWriter, r *http.Request) {
	if !d.speedAllowed(w, r) {
		return
	}
	defer speedBusy.Unlock()
	t0 := time.Now()
	// safety limit: a misbehaving sender cannot hold the connection forever
	body := http.MaxBytesReader(w, r.Body, 64<<30)
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(t0.Add(speedMax + 5*time.Second))
	n, _ := io.Copy(io.Discard, body)
	writeJSON(w, 200, map[string]int64{"bytes": n, "ms": max(1, time.Since(t0).Milliseconds())})
}
