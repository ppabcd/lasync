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

// Speed test: ukur tiap jalur ke satu perangkat (kabel, WiFi) satu per satu:
// latensi (median 7 ping), download dan upload selama beberapa detik.
// Jalur diuji bergantian, bukan bersamaan, supaya tidak saling berebut.

const (
	speedDefault = 3 * time.Second
	speedMax     = 10 * time.Second
)

type SpeedResult struct {
	Addr     string  `json:"addr"`
	Iface    string  `json:"iface"`
	Kind     string  `json:"kind"`      // "kabel" | "wifi" | "lan"
	LinkMbps int64   `json:"link_mbps"` // kecepatan link interface lokal (0 = tidak tahu)
	PingMs   float64 `json:"ping_ms"`
	DownMBs  float64 `json:"down_mbs"`
	UpMBs    float64 `json:"up_mbs"`
	Error    string  `json:"error,omitempty"`
}

type SpeedReport struct {
	PeerID   string        `json:"peer_id"`
	Peer     string        `json:"peer"`
	Running  bool          `json:"running"`
	Phase    string        `json:"phase,omitempty"` // mis. "Kabel: download…"
	Results  []SpeedResult `json:"results"`
	Error    string        `json:"error,omitempty"`
	Started  time.Time     `json:"started"`
	Finished time.Time     `json:"finished"`
}

type speedTable struct {
	mu sync.Mutex
	m  map[string]*SpeedReport // per peer ID: hasil terakhir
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

// SpeedTests: hasil terakhir per perangkat (untuk UI).
func (d *Daemon) SpeedTests() []SpeedReport { return d.speed.list() }

// StartSpeedTest: mulai tes di belakang layar; hasil muncul di SpeedTests / State.
func (d *Daemon) StartSpeedTest(peerQuery string, dur time.Duration) (SpeedReport, error) {
	p, ok := d.peers.find(peerQuery)
	if !ok {
		return SpeedReport{}, fmt.Errorf("device %q tidak ditemukan / offline", peerQuery)
	}
	if dur <= 0 {
		dur = speedDefault
	}
	dur = min(dur, speedMax)

	d.speed.mu.Lock()
	if r := d.speed.m[p.ID]; r != nil && r.Running {
		d.speed.mu.Unlock()
		return SpeedReport{}, errors.New("speed test ke perangkat ini sedang berjalan")
	}
	r := &SpeedReport{PeerID: p.ID, Peer: p.Name, Running: true, Phase: "Menyiapkan…", Results: []SpeedResult{}, Started: time.Now()}
	d.speed.m[p.ID] = r
	snap := *r
	d.speed.mu.Unlock()

	go d.runSpeedTest(p, dur)
	return snap, nil
}

// SpeedTest: versi sinkron (CLI menunggu lewat polling API, test memakai ini).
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

// speedPaths: alamat peer yang punya interface lokal di subnet yang sama
// (alamat lain, mis. adapter Hyper-V di Windows, memang tidak terjangkau).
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
				sp.kind = "kabel"
			} else {
				sp.kind = "wifi"
			}
		} else if ip.IsLinkLocalUnicast() {
			sp.kind = "kabel"
		}
		out = append(out, sp)
	}
	// kabel dulu, lalu yang lain
	slices.SortStableFunc(out, func(a, b speedPath) int {
		return boolInt(a.kind != "kabel") - boolInt(b.kind != "kabel")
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
	case "kabel":
		return "Kabel"
	case "wifi":
		return "WiFi"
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
		d.speed.update(id, func(r *SpeedReport) { r.Error = "tidak ada jalur ke perangkat ini" })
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
		base := "http://" + net.JoinHostPort(sp.addr, strconv.Itoa(p.Port))

		phase("ping…")
		ping, err := d.speedPing(base, p.ID)
		if err != nil {
			set(func(x *SpeedResult) { x.Error = "tidak terjangkau" })
			continue
		}
		set(func(x *SpeedResult) { x.PingMs = ping })

		phase("download…")
		down, err := d.speedDown(base, dur)
		if err != nil {
			set(func(x *SpeedResult) { x.Error = err.Error() })
			continue
		}
		set(func(x *SpeedResult) { x.DownMBs = down })

		phase("upload…")
		up, err := d.speedUp(base, dur)
		if err != nil {
			set(func(x *SpeedResult) { x.Error = err.Error() })
			continue
		}
		set(func(x *SpeedResult) { x.UpMBs = up })
		log.Printf("⏱  %s via %s (%s): ping %.1f ms, download %.1f MB/s, upload %.1f MB/s",
			p.Name, sp.addr, sp.local.Iface, ping, down, up)
	}
}

// Klien khusus speed test: koneksi baru per tes (tanpa idle conn dari transfer lain).
func speedClient() *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: dialIface, DisableKeepAlives: true, DisableCompression: true}}
}

func (d *Daemon) speedPing(base, wantID string) (float64, error) {
	c := &http.Client{Timeout: time.Second, Transport: &http.Transport{DialContext: dialIface}}
	defer c.CloseIdleConnections()
	var rtts []time.Duration
	for range 7 {
		t0 := time.Now()
		resp, err := c.Get(base + "/v1/ping")
		if err != nil {
			continue
		}
		var r struct {
			ID string `json:"id"`
		}
		err = json.NewDecoder(resp.Body).Decode(&r)
		resp.Body.Close()
		if err == nil && r.ID == wantID {
			rtts = append(rtts, time.Since(t0))
		}
	}
	if len(rtts) == 0 {
		return 0, errors.New("tidak terjangkau")
	}
	slices.Sort(rtts)
	// Jam Windows kasar untuk jeda sekecil ini (loopback bisa terbaca 0); minimal 1 µs.
	return float64(max(rtts[len(rtts)/2], time.Microsecond).Microseconds()) / 1000, nil
}

func (d *Daemon) speedReq(ctx context.Context, method, url string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Oper-Device", d.me.ID)
	resp, err := speedClient().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		defer resp.Body.Close()
		switch resp.StatusCode {
		case 404:
			return nil, errors.New("perangkat itu belum mendukung speed test (perbarui Oper di sana)")
		case 429:
			return nil, errors.New("perangkat itu sedang menjalankan speed test lain")
		}
		var e struct{ Error string }
		json.NewDecoder(resp.Body).Decode(&e)
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, e.Error)
	}
	return resp, nil
}

func (d *Daemon) speedDown(base string, dur time.Duration) (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dur+10*time.Second)
	defer cancel()
	resp, err := d.speedReq(ctx, "GET", fmt.Sprintf("%s/v1/speedtest?ms=%d", base, dur.Milliseconds()), nil)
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

func (d *Daemon) speedUp(base string, dur time.Duration) (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dur+10*time.Second)
	defer cancel()
	t0 := time.Now()
	resp, err := d.speedReq(ctx, "POST", base+"/v1/speedtest", &timedReader{until: t0.Add(dur)})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	// Penerima yang menghitung: byte yang benar-benar sampai, dibagi waktunya sendiri.
	var r struct {
		Bytes int64 `json:"bytes"`
		Ms    int64 `json:"ms"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || r.Ms <= 0 {
		return 0, errors.New("jawaban upload tidak valid")
	}
	return mbps(r.Bytes, time.Duration(r.Ms)*time.Millisecond), nil
}

func mbps(n int64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(n) / (1 << 20) / d.Seconds()
}

// speedBuf: 1 MiB data acak (tidak bisa dikompres oleh perangkat jaringan apa pun).
var speedBuf = func() []byte {
	b := make([]byte, 1<<20)
	for i := range b {
		b[i] = byte(rand.Uint32())
	}
	return b
}()

// timedReader: data tanpa akhir sampai waktu habis.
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

// ---- sisi penerima (peer server) ----

var speedBusy sync.Mutex // satu speed test masuk dalam satu waktu

// speedAllowed: hanya perangkat yang sudah ketemu lewat discovery.
func (d *Daemon) speedAllowed(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := d.peers.get(r.Header.Get("X-Oper-Device")); !ok {
		writeErr(w, 403, "perangkat tidak dikenal")
		return false
	}
	if !speedBusy.TryLock() {
		writeErr(w, 429, "speed test lain sedang berjalan")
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
	// batas aman: pengirim yang nakal tidak bisa menahan koneksi selamanya
	body := http.MaxBytesReader(w, r.Body, 64<<30)
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(t0.Add(speedMax + 5*time.Second))
	n, _ := io.Copy(io.Discard, body)
	writeJSON(w, 200, map[string]int64{"bytes": n, "ms": max(1, time.Since(t0).Milliseconds())})
}
