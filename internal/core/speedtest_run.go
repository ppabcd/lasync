package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Speed test: measuring every path to a device.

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
