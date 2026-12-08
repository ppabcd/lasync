package core

import (
	"errors"
	"log"
	"net/http"
	"time"
)

// start: this device asks a peer to connect; the result holds the code to compare.
func (m *pairMgr) start(p Peer) (Pending, error) {
	if st, _, _ := m.state(p.ID); st == pairPaired {
		return Pending{}, errors.New("already connected")
	}
	pd, err := m.exchange(p)
	if err != nil {
		return Pending{}, err
	}
	pd = m.addPending(pd)
	log.Printf("🔐 asked %s to connect, code %s", p.Name, pd.Code)
	return pd, nil
}

// forgetUnpairedPeer: a connected device disconnected from us, so we forget it too.
func (d *Daemon) forgetUnpairedPeer(w http.ResponseWriter, r *http.Request) {
	id := authed(r)
	d.pair.forget(id)
	log.Printf("🔐 %s disconnected", d.peerName(id))
	writeJSON(w, http.StatusOK, map[string]string{"status": "forgotten"})
}

// disconnect tells the device (best effort) and forgets it here.
func (m *pairMgr) disconnect(id string) {
	if p, ok := m.d.peers.get(id); ok && p.Online && m.fpFor(id) != "" {
		m.callPeer(p, apiCall{method: "POST", url: "/v1/unpair", timeout: 3 * time.Second}, nil)
	}
	m.forget(id)
}

// callPeer sends a call over the pinned client on the fastest path; rq.url is the path only.
func (m *pairMgr) callPeer(p Peer, rq apiCall, out any) (int, error) {
	res := m.d.probe(p)
	if len(res) == 0 {
		return 0, errors.New("the device does not answer")
	}
	rq.url = peerURL(res[0].IP, p.Port) + rq.url
	return callJSON(m.client(p.ID), rq, out)
}

// checkRemote asks an authenticated /v1/hello whether that device accepted us too. When it
// no longer knows us (it restarted after a session trust, or the user there declined), the
// trust here is dropped too and a new exchange starts, so BOTH screens show a code again.
func (m *pairMgr) checkRemote(id string) {
	p, ok := m.d.peers.get(id)
	if !ok || !p.Online || m.fpFor(id) == "" {
		return
	}
	var r struct {
		Code string `json:"code"`
	}
	status, _ := m.callPeer(p, apiCall{method: "GET", url: "/v1/hello", timeout: 3 * time.Second}, &r)
	m.mu.Lock()
	was := m.remoteOK[id]
	m.remoteOK[id] = status == http.StatusOK
	m.mu.Unlock()
	switch {
	case status == http.StatusOK && !was:
		log.Printf("🔐 %s accepted the connection — ready to send", p.Name)
	case status == http.StatusForbidden && r.Code == "not_paired":
		log.Printf("🔐 %s no longer knows this device; connect again", p.Name)
		m.forget(id)
		m.start(p)
	}
}

func (d *Daemon) peerName(id string) string {
	if p, ok := d.peers.get(id); ok {
		return p.Name
	}
	return id
}

// watchConnections keeps both-way status fresh and ends session trusts of devices that went away.
func (m *pairMgr) watchConnections(stop <-chan struct{}) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		for _, id := range m.refreshConnections() {
			m.checkRemote(id)
		}
	}
}

// refreshConnections updates offline bookkeeping and returns the online devices whose acceptance is unknown.
func (m *pairMgr) refreshConnections() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var check []string
	for id, tr := range m.trusted {
		if p, ok := m.d.peers.get(id); !ok || !p.Online {
			m.wentOfflineLocked(tr)
			continue
		}
		delete(m.offline, id)
		if !m.remoteOK[id] {
			check = append(check, id)
		}
	}
	m.expirePendingLocked()
	return check
}

// wentOfflineLocked: a trusted device is not reachable. Caller holds m.mu.
func (m *pairMgr) wentOfflineLocked(tr Trust) {
	m.remoteOK[tr.ID] = false
	if tr.Always {
		return
	}
	since, seen := m.offline[tr.ID]
	if !seen {
		m.offline[tr.ID] = time.Now()
		return
	}
	if time.Since(since) > sessionGrace {
		delete(m.trusted, tr.ID)
		m.resetLocked(tr.ID)
		log.Printf("🔐 session with %s ended (disconnected)", tr.Name)
	}
}

func (m *pairMgr) expirePendingLocked() {
	for id, p := range m.pending {
		if time.Since(p.At) > pendingTTL {
			delete(m.pending, id)
		}
	}
	m.expireCommitsLocked()
	for fp, at := range m.declined {
		if time.Since(at) > declineCoolOff {
			delete(m.declined, fp)
		}
	}
}
