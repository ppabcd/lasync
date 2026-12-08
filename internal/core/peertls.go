package core

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"lansync/internal/identity"
	"lansync/internal/netlink"
	"lansync/internal/stall"
)

type pathRTT struct {
	IP  string
	RTT time.Duration
}

// dialIface connects through the interface on the destination's subnet,
// so 169.254.x.x always goes over the cable.
func dialIface(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	host, _, _ := net.SplitHostPort(addr)
	if la, ok := ifaceFor(net.ParseIP(host)); ok {
		d.LocalAddr = &net.TCPAddr{IP: la.IP}
		d.Control = netlink.BindToIface(la.Index)
	}
	return d.DialContext(ctx, network, addr)
}

func peerURL(ip string, port int) string {
	return "https://" + net.JoinHostPort(ip, strconv.Itoa(port))
}

// ---------- client side ----------

func (m *pairMgr) tlsConfig(verify func(fp string) error) *tls.Config {
	return &tls.Config{
		Certificates:       []tls.Certificate{m.d.id.Cert},
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // no CA: replaced by the fingerprint check in VerifyConnection
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the device sent no certificate")
			}
			return verify(identity.Fingerprint(cs.PeerCertificates[0].Raw))
		},
	}
}

// pinnedTLS only completes a handshake with the certificate pinned for the device.
func (m *pairMgr) pinnedTLS(id string) *tls.Config {
	return m.tlsConfig(func(fp string) error {
		want := m.fpFor(id)
		if want == "" {
			return errNotPaired
		}
		if fp != want {
			m.noteMismatch(id, want, fp)
			return errFpMismatch
		}
		return nil
	})
}

func (m *pairMgr) noteMismatch(id, want, got string) {
	m.mu.Lock()
	first := !m.mismatch[id]
	m.mismatch[id] = true
	m.mu.Unlock()
	if first {
		log.Printf("🚨 certificate of %s changed: pinned %s…, got %s… — connection refused", id, want[:16], got[:16])
	}
}

// client is the shared, pinned client for a trusted device. Timeouts are set per request.
func (m *pairMgr) client(id string) *http.Client {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.clients[id]; c != nil {
		return c
	}
	c := &http.Client{Transport: &http.Transport{
		DialContext: dialIface, TLSClientConfig: m.pinnedTLS(id),
		MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second,
	}}
	m.clients[id] = c
	return c
}

// freshClient is pinned too, but opens a new connection per request (speed tests).
func (m *pairMgr) freshClient(id string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: dialIface, TLSClientConfig: m.pinnedTLS(id),
		DisableKeepAlives: true, DisableCompression: true,
	}}
}

// openClient accepts any certificate. Only for /v1/ping and /v1/pair, never for data.
func (m *pairMgr) openClient() *http.Client {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.clients[""]; c != nil {
		return c
	}
	c := &http.Client{Transport: &http.Transport{
		DialContext: dialIface, TLSClientConfig: m.tlsConfig(func(string) error { return nil }),
		MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second,
	}}
	m.clients[""] = c
	return c
}

// apiCall is one JSON request to a peer.
type apiCall struct {
	method, url string
	body        io.Reader
	timeout     time.Duration
	stall       bool // give up when the body stops moving (see watchStall)
}

// callJSON sends the call and decodes a JSON answer. 409 is a valid answer (it carries the real offset).
func callJSON(c *http.Client, rq apiCall, out any) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), rq.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, rq.method, rq.url, rq.body)
	if err != nil {
		return 0, err
	}
	if rq.stall && rq.body != nil {
		req.Body = io.NopCloser(stall.Watch(ctx, cancel, rq.body)) // ContentLength stays as set above
		req.GetBody = nil
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if out != nil {
		json.Unmarshal(raw, out)
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusConflict {
		return resp.StatusCode, nil
	}
	var e struct {
		Error string `json:"error"`
	}
	json.Unmarshal(raw, &e)
	return resp.StatusCode, fmt.Errorf("%s: %s", resp.Status, e.Error)
}

// probe pings every address of the peer at once: direct cable first, then fastest first.
// The answer must carry the peer's ID, so nothing goes to another device that happens to
// have the same IP.
func (d *Daemon) probe(p Peer) []pathRTT {
	var (
		mu  sync.Mutex
		out []pathRTT
		wg  sync.WaitGroup
	)
	for _, ip := range p.Addrs {
		wg.Go(func() {
			if rtt, ok := d.ping(peerURL(ip, p.Port), p.ID); ok {
				mu.Lock()
				out = append(out, pathRTT{ip, rtt})
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	slices.SortFunc(out, func(a, b pathRTT) int {
		if r := pathRank(a.IP) - pathRank(b.IP); r != 0 {
			return r // a direct cable first, even when busy
		}
		return int(a.RTT - b.RTT)
	})
	return out
}

func (d *Daemon) ping(base, wantID string) (time.Duration, bool) {
	t0 := time.Now()
	var r struct {
		ID string `json:"id"`
	}
	_, err := callJSON(d.pair.openClient(), apiCall{method: "GET", url: base + "/v1/ping", timeout: 800 * time.Millisecond}, &r)
	return time.Since(t0), err == nil && r.ID == wantID
}

// ---------- server side ----------

func (d *Daemon) serverTLS() *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{d.id.Cert},
		MinVersion:   tls.VersionTLS13,
		ClientAuth:   tls.RequireAnyClientCert, // checked against the trust list per endpoint
	}
}

func clientFP(r *http.Request) string {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return ""
	}
	return identity.Fingerprint(r.TLS.PeerCertificates[0].Raw)
}

type authedKey struct{}

// authed is the device ID proven by the client certificate ("" outside requirePaired).
func authed(r *http.Request) string {
	id, _ := r.Context().Value(authedKey{}).(string)
	return id
}

// requirePaired lets only devices accepted on this side reach the data endpoints.
func (d *Daemon) requirePaired(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fp := clientFP(r)
		id, ok := d.pair.idForFp(fp)
		if !ok {
			writeJSON(w, http.StatusForbidden, notPairedAnswer(d.pair.hasPendingFp(fp)))
			return
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authedKey{}, id)))
	})
}

// notPairedAnswer tells the other device whether the user here is still deciding ("pending")
// or does not know it at all ("not_paired").
func notPairedAnswer(deciding bool) map[string]string {
	if deciding {
		return map[string]string{"error": "the user here has not accepted yet", "code": "pending"}
	}
	return map[string]string{"error": "this device is not connected", "code": "not_paired"}
}

func jsonBody(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(v)
}
