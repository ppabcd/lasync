package core

import (
	"net"
	"testing"
	"time"
)

// startPeer runs a daemon's TLS peer server on 127.0.0.1:<random port>.
func startPeer(t *testing.T) (*Daemon, int) {
	t.Helper()
	d, err := NewAt(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.me.Name = "dev-" + d.me.ID[:4]
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := d.newPeerServer()
	go srv.ServeTLS(ln, "", "")
	t.Cleanup(func() { srv.Close() })
	return d, ln.Addr().(*net.TCPAddr).Port
}

// meet makes a know b as if discovery had found it on 127.0.0.1.
func meet(a, b *Daemon, portB int) Peer {
	p := Peer{ID: b.me.ID, Name: b.me.Name, Port: portB, Addrs: []string{"127.0.0.1"}}
	a.peers.add(p)
	return p
}

// trust makes a accept b, as if a's user had confirmed the code, and b had accepted a.
func trust(a, b *Daemon) {
	a.pair.mu.Lock()
	defer a.pair.mu.Unlock()
	a.pair.trusted[b.me.ID] = Trust{ID: b.me.ID, Name: b.me.Name, Fp: b.id.FP, Since: time.Now()}
	a.pair.remoteOK[b.me.ID] = true
}

func trustEachOther(a, b *Daemon) {
	trust(a, b)
	trust(b, a)
}
