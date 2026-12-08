package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type pairedPair struct {
	a, b   *Daemon
	pa, pb int
}

func newPeers(t *testing.T) *pairedPair {
	a, pa := startPeer(t)
	b, pb := startPeer(t)
	meet(a, b, pb)
	meet(b, a, pa)
	return &pairedPair{a: a, b: b, pa: pa, pb: pb}
}

func TestCodeDependsOnBothNonces(t *testing.T) {
	run := sasRun{fpI: strings.Repeat("a", 64), fpR: strings.Repeat("b", 64), nI: newNonce(), nR: newNonce()}
	if len(run.code()) != 6 {
		t.Fatalf("code %q is not 6 digits", run.code())
	}
	other := run
	other.nR = newNonce()
	if run.code() == other.code() && run.code() == (sasRun{fpI: run.fpI, fpR: run.fpR, nI: newNonce(), nR: run.nR}).code() {
		t.Fatal("the code must change with the nonces")
	}
}

func TestRevealMustMatchCommitment(t *testing.T) {
	p := newPeers(t)
	base := peerURL("127.0.0.1", p.pb)
	hello := map[string]string{"id": p.a.me.ID, "name": "A", "commit": sasCommitment(p.a.id.FP, newNonce())}
	if _, err := p.a.pair.postOpen(base+"/v1/pair", hello, nil); err != nil {
		t.Fatal(err)
	}
	// a man in the middle picking its nonce after seeing the responder's cannot open the commitment
	if _, err := p.a.pair.postOpen(base+"/v1/pair/reveal", map[string]string{"id": p.a.me.ID, "nonce": newNonce()}, nil); err == nil {
		t.Fatal("a reveal that does not match the commitment must be refused")
	}
	if len(p.b.Pairing()) != 0 {
		t.Fatal("no code may be shown after a failed reveal")
	}
}

func TestBothPressingConnectStillShowsOneCode(t *testing.T) {
	p := newPeers(t)
	p.a.Connect(p.b.me.ID)
	p.b.Connect(p.a.me.ID)
	ca, cb := p.a.Pairing(), p.b.Pairing()
	if len(ca) != 1 || len(cb) != 1 || ca[0].Code != cb[0].Code {
		t.Fatalf("both sides must show the same code: %+v vs %+v", ca, cb)
	}
}

func TestForgottenDeviceAsksForCodesOnBothSides(t *testing.T) {
	p := newPeers(t)
	trustEachOther(p.a, p.b)
	p.b.pair.forget(p.a.me.ID) // e.g. B restarted after a session trust
	p.a.pair.checkRemote(p.b.me.ID)
	ca, cb := p.a.Pairing(), p.b.Pairing()
	if len(ca) != 1 || len(cb) != 1 || ca[0].Code != cb[0].Code {
		t.Fatalf("both screens must show the same code again: %+v vs %+v", ca, cb)
	}
	if p.a.pair.fpFor(p.b.me.ID) != "" {
		t.Fatal("A must not keep trusting a device that forgot it")
	}
}

func TestConnectShowsSameCodeAndUnlocksSending(t *testing.T) {
	p := newPeers(t)
	out, err := p.a.Connect(p.b.me.ID)
	if err != nil {
		t.Fatal(err)
	}
	in := p.b.Pairing()
	if len(in) != 1 || !in[0].Incoming || in[0].Code != out.Code {
		t.Fatalf("B should see the same code %s as incoming: %+v", out.Code, in)
	}
	src := filepath.Join(t.TempDir(), "x.txt")
	os.WriteFile(src, []byte("hi"), 0o644)
	if _, err := p.a.Send(p.b.me.ID, src); err == nil {
		t.Fatal("sending before both sides accepted must fail")
	}
	confirmBoth(t, p)
	if st, _, always := p.a.pair.state(p.b.me.ID); st != pairPaired || !always {
		t.Fatalf("A: state %q always %v", st, always)
	}
	if st, _, always := p.b.pair.state(p.a.me.ID); st != pairPaired || always {
		t.Fatalf("B: state %q always %v", st, always)
	}
	job, err := p.a.Send(p.b.me.ID, src)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, p.a, job.ID); j.Status != "done" {
		t.Fatalf("send after pairing failed: %+v", j)
	}
}

func confirmBoth(t *testing.T, p *pairedPair) {
	t.Helper()
	if err := p.a.ConfirmConnect(p.b.me.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := p.b.ConfirmConnect(p.a.me.ID, false); err != nil {
		t.Fatal(err)
	}
	p.a.pair.checkRemote(p.b.me.ID)
	p.b.pair.checkRemote(p.a.me.ID)
}

func TestAlwaysTrustSurvivesRestartSessionTrustDoesNot(t *testing.T) {
	p := newPeers(t)
	p.a.Connect(p.b.me.ID)
	confirmBoth(t, p)
	again := newPairMgr(p.a, filepath.Dir(p.a.pair.path))
	if again.fpFor(p.b.me.ID) != p.b.id.FP {
		t.Fatal("an 'always' trust must be kept after a restart")
	}
	again = newPairMgr(p.b, filepath.Dir(p.b.pair.path))
	if again.fpFor(p.a.me.ID) != "" {
		t.Fatal("a session trust must not be kept after a restart")
	}
}

func TestChangedCertificateIsRefused(t *testing.T) {
	p := newPeers(t)
	trustEachOther(p.a, p.b)
	p.a.pair.mu.Lock()
	tr := p.a.pair.trusted[p.b.me.ID]
	tr.Fp = strings.Repeat("0", 64) // as if someone else answered with their own certificate
	p.a.pair.trusted[p.b.me.ID] = tr
	p.a.pair.mu.Unlock()

	p.a.pair.checkRemote(p.b.me.ID)
	if st, _, _ := p.a.pair.state(p.b.me.ID); st != pairMismatch {
		t.Fatalf("state %q, want mismatch", st)
	}
	if err := p.a.pair.ready(p.b.me.ID); err == nil {
		t.Fatal("nothing may be sent to a changed certificate")
	}
}

func TestUntrustedDeviceCannotReachData(t *testing.T) {
	p := newPeers(t)
	trust(p.a, p.b) // A trusts B, but B never accepted A
	code, _ := p.a.pair.callPeer(Peer{ID: p.b.me.ID, Port: p.pb, Addrs: []string{"127.0.0.1"}},
		apiCall{method: "GET", url: "/v1/hello", timeout: 3 * time.Second}, nil)
	if code != 403 {
		t.Fatalf("B answered %d to a device it never accepted", code)
	}
}

func TestSessionTrustEndsAfterGoingOffline(t *testing.T) {
	p := newPeers(t)
	trust(p.a, p.b)
	p.a.peers.mu.Lock()
	p.a.peers.m[p.b.me.ID].LastSeen = time.Now().Add(-time.Hour)
	p.a.peers.mu.Unlock()
	p.a.pair.refreshConnections()
	p.a.pair.mu.Lock()
	p.a.pair.offline[p.b.me.ID] = time.Now().Add(-sessionGrace - time.Second)
	p.a.pair.mu.Unlock()
	p.a.pair.refreshConnections()
	if p.a.pair.fpFor(p.b.me.ID) != "" {
		t.Fatal("session trust should end once the device is gone")
	}
}

func TestDisconnectForgetsOnBothSides(t *testing.T) {
	p := newPeers(t)
	trustEachOther(p.a, p.b)
	p.a.Disconnect(p.b.me.ID)
	if p.a.pair.fpFor(p.b.me.ID) != "" || p.b.pair.fpFor(p.a.me.ID) != "" {
		t.Fatal("both sides should forget each other")
	}
}

func TestDeclinedRequestCannotAskAgainRightAway(t *testing.T) {
	p := newPeers(t)
	p.a.Connect(p.b.me.ID)
	p.b.CancelConnect(p.a.me.ID)
	if _, err := p.a.Connect(p.b.me.ID); err == nil || len(p.b.Pairing()) != 0 {
		t.Fatal("a declined device must not pop up again immediately")
	}
}

func TestResponderLimitsHiddenRetries(t *testing.T) {
	p := newPeers(t)
	base := peerURL("127.0.0.1", p.pb)
	commit := func(id string) error {
		_, err := p.a.pair.postOpen(base+"/v1/pair", map[string]string{"id": id, "name": "x",
			"commit": sasCommitment(p.a.id.FP, newNonce())}, nil)
		return err
	}
	if err := commit("aaaa"); err != nil {
		t.Fatal(err)
	}
	if commit("bbbb") == nil {
		t.Fatal("a second open exchange (another ID) must be refused while one is open")
	}
	for i := range sasPerMinute - 1 {
		ageCommits(p.b) // the previous one was abandoned
		if err := commit(fmt.Sprint("id", i)); err != nil {
			t.Fatalf("attempt %d within the limit: %v", i+2, err)
		}
	}
	ageCommits(p.b)
	if commit("over") == nil {
		t.Fatalf("more than %d exchanges a minute must be refused", sasPerMinute)
	}
	if p.b.pair.abandoned != sasPerMinute {
		t.Fatalf("abandoned = %d, want %d", p.b.pair.abandoned, sasPerMinute)
	}
}

func ageCommits(d *Daemon) {
	d.pair.mu.Lock()
	defer d.pair.mu.Unlock()
	for _, c := range d.pair.commits {
		c.at = time.Now().Add(-sasCommitTTL - time.Second)
	}
}
