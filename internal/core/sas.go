package core

// Short authentication string (SAS) exchange, as in Bluetooth SSP numeric comparison / ZRTP.
//
// The code may not depend on the certificates alone: someone in the middle could then generate
// keys offline until code(A, M1) == code(M2, B), about a million tries. So each side adds a
// random nonce, and the initiator commits to its nonce before it sees the responder's:
//
//	initiator → responder   POST /v1/pair         {id, name, commit = H(fpI | nI)}
//	responder → initiator                         {id, nonce = nR}
//	initiator → responder   POST /v1/pair/reveal  {id, nonce = nI}   responder checks the commit
//	both:  code = H(fpI | fpR | nI | nR) mod 10^6
//
// Neither side can choose its key or nonce after seeing the other's, so a man in the middle
// gets matching codes with chance 10^-6 per attempt. The initiator learns the code before it
// reveals, so an attacker could silently abandon every attempt that does not match and retry;
// the responder therefore allows one open exchange at a time and sasPerMinute in total, and
// logs abandoned ones. At 5 a minute, a 50% chance takes about 270 days of trying.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"time"

	"lansync/internal/identity"
)

const (
	sasCommitTTL = 10 * time.Second // the reveal follows the commit within milliseconds
	sasPerMinute = 5                // exchanges this device answers per minute, from anyone
)

// sasCommit is the responder's half of an exchange, waiting for the initiator's reveal.
type sasCommit struct {
	name, fp string
	commit   string
	nonce    string // ours (responder)
	at       time.Time
}

func newNonce() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func sasCommitment(fp, nonce string) string {
	h := sha256.Sum256([]byte("oper-commit-v2|" + fp + "|" + nonce))
	return hex.EncodeToString(h[:])
}

// sasRun is one exchange as seen by both sides, in initiator/responder order.
type sasRun struct {
	fpI, fpR string
	nI, nR   string
}

// code is the 6 digits both users compare.
func (s sasRun) code() string {
	h := sha256.Sum256([]byte("oper-pair-v2|" + s.fpI + "|" + s.fpR + "|" + s.nI + "|" + s.nR))
	return fmt.Sprintf("%06d", binary.BigEndian.Uint64(h[:8])%1_000_000)
}

// ---------- initiator ----------

// exchange runs the SAS exchange with the peer and returns its fingerprint and the code.
func (m *pairMgr) exchange(p Peer) (Pending, error) {
	res := m.d.probe(p)
	if len(res) == 0 {
		return Pending{}, errors.New("the device does not answer")
	}
	base := peerURL(res[0].IP, p.Port)
	nI := newNonce()
	var r1 struct {
		ID    string `json:"id"`
		Nonce string `json:"nonce"`
	}
	fpR, err := m.postOpen(base+"/v1/pair", map[string]string{"id": m.d.me.ID, "name": m.d.me.Name,
		"commit": sasCommitment(m.d.id.FP, nI)}, &r1)
	if err != nil {
		return Pending{}, err
	}
	if r1.ID != p.ID || len(r1.Nonce) != 64 {
		return Pending{}, errors.New("the answer came from a different device")
	}
	fp2, err := m.postOpen(base+"/v1/pair/reveal", map[string]string{"id": m.d.me.ID, "nonce": nI}, nil)
	if err != nil || fp2 != fpR {
		return Pending{}, errors.Join(errors.New("the device changed during the exchange"), err)
	}
	run := sasRun{fpI: m.d.id.FP, fpR: fpR, nI: nI, nR: r1.Nonce}
	return Pending{ID: p.ID, Name: p.Name, Fp: fpR, Code: run.code()}, nil
}

// postOpen posts JSON over the open client and returns the fingerprint of the certificate that answered.
func (m *pairMgr) postOpen(url string, body, out any) (string, error) {
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.openClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var e struct {
		Error string `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	json.Unmarshal(raw, &e)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("refused: %s", e.Error)
	}
	if out != nil {
		json.Unmarshal(raw, out)
	}
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return "", errors.New("the device sent no certificate")
	}
	return identity.Fingerprint(resp.TLS.PeerCertificates[0].Raw), nil
}

// ---------- responder ----------

type pairHello struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Commit string `json:"commit"`
	Nonce  string `json:"nonce"`
}

// receivePairCommit: another device starts an exchange. Open endpoint; at most it makes a
// code appear here that the user has to confirm.
func (d *Daemon) receivePairCommit(w http.ResponseWriter, r *http.Request) {
	fp := clientFP(r)
	var req pairHello
	if fp == "" || jsonBody(r, &req) != nil || req.ID == "" || req.ID == d.me.ID || len(req.Commit) != 64 {
		writeErr(w, http.StatusBadRequest, "invalid connect request")
		return
	}
	if err := d.pair.mayStartFrom(req.ID, fp); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	nR := newNonce()
	c := &sasCommit{name: d.nameFor(req), fp: fp, commit: req.Commit, nonce: nR, at: time.Now()}
	if err := d.pair.admitCommit(req.ID, c); err != nil {
		writeErr(w, http.StatusTooManyRequests, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": d.me.ID, "nonce": nR})
}

// mayStartFrom refuses declined certificates, and breaks the tie when both users pressed
// Connect at once: the exchange started by the device with the smaller ID wins.
func (m *pairMgr) mayStartFrom(id, fp string) error {
	if m.recentlyDeclined(fp) {
		return errors.New("declined on that device; try again later")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.pending[id]; p != nil && !p.Incoming && m.d.me.ID < id {
		return errors.New("already connecting from the other side; compare the code shown")
	}
	return nil
}

func (d *Daemon) nameFor(req pairHello) string {
	if p, ok := d.peers.get(req.ID); ok {
		return p.Name
	}
	return req.Name
}

// receivePairReveal: the initiator opens its commitment; now both sides can show the code.
func (d *Daemon) receivePairReveal(w http.ResponseWriter, r *http.Request) {
	var req pairHello
	if jsonBody(r, &req) != nil {
		writeErr(w, http.StatusBadRequest, "invalid reveal")
		return
	}
	c := d.pair.takeCommit(req.ID, clientFP(r))
	if c == nil || subtle.ConstantTimeCompare([]byte(sasCommitment(c.fp, req.Nonce)), []byte(c.commit)) != 1 {
		writeErr(w, http.StatusForbidden, "the reveal does not match the commitment")
		return
	}
	run := sasRun{fpI: c.fp, fpR: d.id.FP, nI: req.Nonce, nR: c.nonce}
	pd := d.pair.addPending(Pending{ID: req.ID, Name: c.name, Fp: c.fp, Code: run.code(), Incoming: true})
	log.Printf("🔐 %s asks to connect, code %s", pd.Name, pd.Code)
	writeJSON(w, http.StatusOK, map[string]string{"id": d.me.ID, "status": "pending"})
}

// takeCommit removes and returns the open exchange of that device, if it is fresh and the
// reveal comes from the same certificate.
func (m *pairMgr) takeCommit(id, fp string) *sasCommit {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.commits[id]
	delete(m.commits, id)
	if c == nil || c.fp != fp || time.Since(c.at) > sasCommitTTL {
		return nil
	}
	return c
}

// admitCommit stores a new exchange unless another one is open or the rate limit is used up.
func (m *pairMgr) admitCommit(id string, c *sasCommit) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireCommitsLocked()
	if len(m.commits) > 0 {
		return errors.New("another connect attempt is in progress; try again in a few seconds")
	}
	m.commitTimes = slices.DeleteFunc(m.commitTimes, func(t time.Time) bool { return time.Since(t) > time.Minute })
	if len(m.commitTimes) >= sasPerMinute {
		return errors.New("too many connect attempts; wait a minute")
	}
	m.commitTimes = append(m.commitTimes, c.at)
	m.commits[id] = c
	return nil
}

// expireCommitsLocked drops exchanges that were never revealed. An honest initiator reveals at
// once, so these are logged: they may be someone trying codes. Caller holds m.mu.
func (m *pairMgr) expireCommitsLocked() {
	for id, c := range m.commits {
		if time.Since(c.at) <= sasCommitTTL {
			continue
		}
		delete(m.commits, id)
		m.abandoned++
		log.Printf("⚠️  connect attempt from %q (%s…) was abandoned before showing a code (%d so far)", c.name, c.fp[:16], m.abandoned)
	}
}
