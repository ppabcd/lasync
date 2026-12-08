// Package stall gives up on HTTP bodies that stop moving, so a pulled cable fails in seconds.
package stall

import (
	"context"
	"io"
	"sync/atomic"
	"time"
)

// After: a request body that makes no progress this long is given up, so a pulled
// cable is noticed in seconds instead of after the whole chunk timeout. WiFi at even
// 100 KB/s drains the socket buffer far more often than this.
const After = 4 * time.Second

// watcher counts the time since the request body was last read (or finished).
type watcher struct {
	r    io.Reader
	last atomic.Int64 // unix nanoseconds of the last progress
}

func (s *watcher) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 || err != nil {
		s.last.Store(time.Now().UnixNano())
	}
	return n, err
}

func (s *watcher) idle() time.Duration {
	return time.Since(time.Unix(0, s.last.Load()))
}

// Watch wraps the body and cancels the request when it stops moving for After,
// including a reply that does not come within After of the body's end.
func Watch(ctx context.Context, cancel context.CancelFunc, body io.Reader) io.Reader {
	w := &watcher{r: body}
	w.last.Store(time.Now().UnixNano())
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if w.idle() > After {
				cancel()
				return
			}
		}
	}()
	return w
}
