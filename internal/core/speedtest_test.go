package core

import (
	"testing"
	"time"
)

func TestSpeedHandlers(t *testing.T) {
	a, pa := startPeer(t)
	b, pb := startPeer(t)
	meet(b, a, pa)
	sc := speedConn{base: peerURL("127.0.0.1", pb), c: a.pair.freshClient(b.me.ID)}

	// A does not trust B yet: the pinned client refuses the handshake
	if _, err := sc.down(300 * time.Millisecond); err == nil {
		t.Fatal("must fail: A has not accepted B")
	}
	trust(a, b)
	// B has not accepted A: B refuses
	if _, err := sc.down(300 * time.Millisecond); err == nil {
		t.Fatal("must fail: B has not accepted A")
	}
	trust(b, a)

	ping, err := sc.ping(b.me.ID)
	if err != nil || ping < 0 {
		t.Fatalf("ping %v %v", ping, err)
	}
	down, err := sc.down(600 * time.Millisecond)
	if err != nil || down < 50 {
		t.Fatalf("download %.1f MB/s %v", down, err)
	}
	up, err := sc.up(600 * time.Millisecond)
	if err != nil || up < 50 {
		t.Fatalf("upload %.1f MB/s %v", up, err)
	}
	t.Logf("loopback: ping %.2f ms, down %.0f MB/s, up %.0f MB/s", ping, down, up)
}
