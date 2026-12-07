package core

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestSpeedHandlers(t *testing.T) {
	a, _ := NewAt(t.TempDir(), t.TempDir())
	b, _ := NewAt(t.TempDir(), t.TempDir())
	srv := httptest.NewServer(b.peerHandler())
	defer srv.Close()

	// perangkat tak dikenal ditolak
	if _, err := a.speedDown(srv.URL, 300*time.Millisecond); err == nil {
		t.Fatal("harus ditolak: A belum dikenal B")
	}
	b.peers.add(Peer{ID: a.me.ID, Name: "A", Addrs: []string{"127.0.0.1"}})

	ping, err := a.speedPing(srv.URL, b.me.ID)
	if err != nil || ping <= 0 {
		t.Fatalf("ping %v %v", ping, err)
	}
	down, err := a.speedDown(srv.URL, 600*time.Millisecond)
	if err != nil || down < 50 {
		t.Fatalf("download %.1f MB/s %v", down, err)
	}
	up, err := a.speedUp(srv.URL, 600*time.Millisecond)
	if err != nil || up < 50 {
		t.Fatalf("upload %.1f MB/s %v", up, err)
	}
	t.Logf("loopback: ping %.2f ms, down %.0f MB/s, up %.0f MB/s", ping, down, up)
}
