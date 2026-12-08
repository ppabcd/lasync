package core

import (
	"log"
	"slices"
	"strings"
	"time"
)

const (
	reprobeEvery = 5 * time.Second  // re-probe paths during a send (e.g. a cable just plugged in)
	giveUpAfter  = 60 * time.Second // give up if there is no progress for this long
	chunkTimeout = 20 * time.Second // 8 MiB must finish within this even over the slowest path
)

// doneTimeout: the receiver re-reads the whole file to check the hash (assume >= 100 MB/s).
func doneTimeout(size int64) time.Duration {
	return 30*time.Second + time.Duration(size/(100<<20))*time.Second
}

// sender picks and switches paths during one send.
type sender struct {
	d        *Daemon
	peer     Peer
	via      string
	lastVia  string // last path used (for logging)
	probedAt time.Time
}

func (s *sender) base() (string, error) {
	if s.via != "" && time.Since(s.probedAt) < reprobeEvery {
		return s.url(), nil
	}
	if p, ok := s.d.peers.get(s.peer.ID); ok {
		s.peer = p // latest addresses from discovery
	}
	res := s.d.probe(s.peer)
	s.probedAt = time.Now()
	if len(res) == 0 {
		s.via = ""
		return "", errNoPath
	}

	next, why := nextPath(s.via, res)
	switch {
	case why == pathLost:
		log.Printf("🔀 path %s lost, switching to %s (%v)", s.via, next.IP, next.RTT.Round(time.Microsecond))
	case why == pathFirst && next.IP != s.lastVia: // do not log again when returning to the same path
		log.Printf("➡️  using path %s to %s (%v)", next.IP, s.peer.Name, next.RTT.Round(time.Microsecond))
	case why == pathUpgrade:
		log.Printf("🔀 cable available, switching %s → %s", s.via, next.IP)
	}
	s.via = next.IP
	if why != pathKept {
		s.lastVia = next.IP
	}
	return s.url(), nil
}

type pathChange int

const (
	pathKept    pathChange = iota // the current path still answers
	pathFirst                     // no path was chosen yet
	pathLost                      // the current path stopped answering
	pathUpgrade                   // a direct cable path appeared
)

// nextPath picks the path for the next request from probe results (best first). While the
// current path answers it is kept, unless a direct cable appears: its ping is no guide while
// our own transfer fills it (a busy cable can ping slower than idle WiFi).
func nextPath(via string, res []pathRTT) (pathRTT, pathChange) {
	best := res[0]
	cur := slices.IndexFunc(res, func(r pathRTT) bool { return r.IP == via })
	switch {
	case via == "":
		return best, pathFirst
	case cur < 0:
		return best, pathLost
	case pathRank(best.IP) < pathRank(via):
		return best, pathUpgrade
	}
	return res[cur], pathKept
}

// pathRank: 0 for a direct cable (link-local 169.254.x.x), 1 for anything else.
func pathRank(ip string) int {
	if strings.HasPrefix(ip, "169.254.") {
		return 0
	}
	return 1
}

func (s *sender) url() string {
	return peerURL(s.via, s.peer.Port)
}

func (s *sender) dropPath() {
	if s.via != "" {
		s.lastVia = s.via
	}
	s.via = ""
}

// call sends a JSON request over the device's pinned client. A short timeout matters: when
// the cable is pulled mid-request we want to move to WiFi quickly, not wait.
func (s *sender) call(rq apiCall, out any) (int, error) {
	if rq.timeout == 0 {
		rq.timeout = chunkTimeout
	}
	return callJSON(s.d.pair.client(s.peer.ID), rq, out)
}
