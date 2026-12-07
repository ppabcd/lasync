package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

type Job struct {
	ID       string    `json:"id"`
	File     string    `json:"file"`
	Name     string    `json:"name"`
	Peer     string    `json:"peer"`
	PeerID   string    `json:"peer_id"`
	Size     int64     `json:"size"`
	Sent     int64     `json:"sent"`
	Via      string    `json:"via"`
	Status   string    `json:"status"` // queued, hashing, waiting, sending, verifying, done, failed
	Error    string    `json:"error,omitempty"`
	SpeedMBs float64   `json:"speed_mbs"`
	Saved    string    `json:"saved,omitempty"` // path di device penerima
	Started  time.Time `json:"started"`

	// Kirim folder: satu job untuk seluruh isi.
	Folder    bool   `json:"folder,omitempty"`
	Files     int    `json:"files,omitempty"`
	FilesDone int    `json:"files_done,omitempty"`
	Current   string `json:"current,omitempty"` // file yang sedang dikirim (relatif)
}

type JobTable struct {
	mu sync.Mutex
	m  map[string]*Job
}

func newJobTable() *JobTable { return &JobTable{m: map[string]*Job{}} }

func (t *JobTable) add(j Job) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.m[j.ID] = &j
}

func (t *JobTable) update(id string, f func(*Job)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if j, ok := t.m[id]; ok {
		f(j)
	}
}

func (t *JobTable) get(id string) (Job, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	j, ok := t.m[id]
	if !ok {
		return Job{}, false
	}
	return *j, true
}

func (t *JobTable) list() []Job {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Job, 0, len(t.m))
	for _, j := range t.m {
		out = append(out, *j)
	}
	return out
}

// State: semua yang dibutuhkan UI dalam satu panggilan (dipoll tiap ~0,5 detik).
type State struct {
	Me       Announce       `json:"me"`
	RecvDir  string         `json:"recv_dir"`
	Peers    []Peer         `json:"peers"`
	Jobs     []Job          `json:"jobs"`
	Incoming []Incoming     `json:"incoming"`
	Received []Received     `json:"received"`
	Folders  []FolderStatus `json:"folders"`
	Invites  []Invite       `json:"invites"`
	Speed    []SpeedReport  `json:"speed"`
}

func (d *Daemon) State() State {
	me := d.me
	for _, a := range localAddrs() {
		me.Addrs = append(me.Addrs, a.IP.String())
	}
	if me.Addrs == nil {
		me.Addrs = []string{}
	}
	return State{
		Me: me, RecvDir: d.RecvDir(), Peers: d.Peers(), Jobs: d.Jobs(),
		Incoming: d.Incoming(), Received: d.Received(),
		Folders: d.Folders(), Invites: d.Invites(), Speed: d.SpeedTests(),
	}
}

// ControlHandler: API lokal untuk CLI dan UI (127.0.0.1 saja).
// Request dari browser ditolak (header Origin), wajib ada X-Lansync, dan Host
// harus alamat lokal kita (menangkal DNS rebinding), supaya halaman web tidak
// bisa menyuruh daemon mengirim file lokal.
func (d *Daemon) ControlHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, d.State())
	})
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"me": d.me, "recv_dir": d.RecvDir()})
	})
	mux.HandleFunc("GET /api/peers", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, d.Peers())
	})
	mux.HandleFunc("GET /api/links", func(w http.ResponseWriter, r *http.Request) {
		links, err := Links()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, links)
	})
	mux.HandleFunc("POST /api/send", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Peer string `json:"peer"`
			File string `json:"file"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			writeErr(w, 400, "json tidak valid")
			return
		}
		j, err := d.Send(req.Peer, req.File)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, j)
	})
	mux.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, d.Jobs())
	})
	mux.HandleFunc("GET /api/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		j, ok := d.Job(r.PathValue("id"))
		if !ok {
			writeErr(w, 404, "job tidak ada")
			return
		}
		writeJSON(w, 200, j)
	})
	mux.HandleFunc("GET /api/folders", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, d.Folders())
	})
	mux.HandleFunc("POST /api/folders", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
			Peer string `json:"peer"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			writeErr(w, 400, "json tidak valid")
			return
		}
		st, err := d.AddFolder(req.Path, req.Peer)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, st)
	})
	mux.HandleFunc("POST /api/folders/{id}/remove", func(w http.ResponseWriter, r *http.Request) {
		if err := d.RemoveFolder(r.PathValue("id")); err != nil {
			writeErr(w, 404, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/invites/{id}/accept", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
		}
		json.NewDecoder(r.Body).Decode(&req) // body boleh kosong
		st, err := d.AcceptInvite(r.PathValue("id"), req.Path)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, st)
	})
	mux.HandleFunc("POST /api/invites/{id}/decline", func(w http.ResponseWriter, r *http.Request) {
		d.DeclineInvite(r.PathValue("id"))
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/speedtest", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, d.SpeedTests())
	})
	mux.HandleFunc("POST /api/speedtest", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Peer    string  `json:"peer"`
			Seconds float64 `json:"seconds"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			writeErr(w, 400, "json tidak valid")
			return
		}
		rep, err := d.StartSpeedTest(req.Peer, time.Duration(req.Seconds*float64(time.Second)))
		if err != nil {
			writeErr(w, 409, err.Error())
			return
		}
		writeJSON(w, 200, rep)
	})
	mux.HandleFunc("GET /api/firewall", func(w http.ResponseWriter, r *http.Request) {
		st, err := FirewallStatus()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, st)
	})
	mux.HandleFunc("POST /api/fix-firewall", func(w http.ResponseWriter, r *http.Request) {
		var out bytes.Buffer
		if err := FixFirewall(&out); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]string{"output": out.String()})
	})
	// Saklar hemat daya kabel (EEE / Green Ethernet / Power Saving) di Windows.
	mux.HandleFunc("POST /api/power-saving", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			writeErr(w, 400, "json tidak valid")
			return
		}
		var out bytes.Buffer
		var err error
		if req.Enabled {
			err = RestorePowerSaving(&out)
		} else {
			err = FixPowerSaving(&out)
		}
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]string{"output": out.String()})
	})
	mux.HandleFunc("POST /api/fix-eee", func(w http.ResponseWriter, r *http.Request) {
		var out bytes.Buffer
		err := FixPowerSaving(&out)
		res := map[string]string{"output": out.String()}
		if err != nil {
			res["error"] = err.Error()
			writeJSON(w, 500, res)
			return
		}
		writeJSON(w, 200, res)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" || r.Header.Get("X-Lansync") != "1" || r.Host != ControlAddr {
			writeErr(w, 403, "forbidden")
			return
		}
		mux.ServeHTTP(w, r)
	})
}
