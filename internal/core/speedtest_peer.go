package core

import (
	"io"
	"net/http"
	"strconv"
	"time"
)

// Speed test: the endpoints the testing device calls.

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
