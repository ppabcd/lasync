package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Upload bisa dilanjutkan: id ditentukan dari (hash, nama, pengirim),
// offset = ukuran file .part yang sudah ada.
type uploadMeta struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	From   string `json:"from"`

	mu sync.Mutex
}

type UploadStore struct {
	dir  string
	mu   sync.Mutex
	m    map[string]*uploadMeta
	done map[string]string // id -> path tersimpan (kalau "done" diulang)
	in   map[string]*Incoming
	hist []Received
}

// Incoming: file yang sedang diterima (untuk progres di UI penerima).
type Incoming struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	From     string    `json:"from"`
	Size     int64     `json:"size"`
	Received int64     `json:"received"`
	Started  time.Time `json:"started"`
	Updated  time.Time `json:"updated"`
}

// Received: file yang sudah selesai diterima.
type Received struct {
	Name string    `json:"name"`
	From string    `json:"from"`
	Path string    `json:"path"`
	Size int64     `json:"size"`
	At   time.Time `json:"at"`
}

func newUploadStore(dir string) (*UploadStore, error) {
	if err := os.MkdirAll(filepath.Join(dir, ".partial"), 0o755); err != nil {
		return nil, err
	}
	return &UploadStore{dir: dir, m: map[string]*uploadMeta{}, done: map[string]string{}, in: map[string]*Incoming{}}, nil
}

func (u *UploadStore) progress(m *uploadMeta, received int64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	in, ok := u.in[m.ID]
	if !ok {
		in = &Incoming{ID: m.ID, Name: m.Name, From: m.From, Size: m.Size, Started: time.Now()}
		u.in[m.ID] = in
	}
	in.Received, in.Updated = received, time.Now()
}

// incoming: yang masih aktif (ada data dalam 10 menit terakhir), terbaru dulu.
func (u *UploadStore) incoming() []Incoming {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := []Incoming{}
	for id, in := range u.in {
		if time.Since(in.Updated) > 10*time.Minute {
			delete(u.in, id)
			continue
		}
		out = append(out, *in)
	}
	slices.SortFunc(out, func(a, b Incoming) int { return b.Started.Compare(a.Started) })
	return out
}

func (u *UploadStore) received() []Received {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := append([]Received{}, u.hist...)
	slices.Reverse(out)
	return out
}

func (u *UploadStore) partPath(id string) string { return filepath.Join(u.dir, ".partial", id+".part") }
func (u *UploadStore) metaPath(id string) string { return filepath.Join(u.dir, ".partial", id+".json") }

func validID(id string) bool {
	return len(id) == 24 && strings.Trim(id, "0123456789abcdef") == ""
}

func (u *UploadStore) lookup(id string) *uploadMeta {
	if !validID(id) {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if m, ok := u.m[id]; ok {
		return m
	}
	b, err := os.ReadFile(u.metaPath(id)) // sisa upload sebelum daemon restart
	if err != nil {
		return nil
	}
	m := &uploadMeta{}
	if json.Unmarshal(b, m) != nil || m.ID != id {
		return nil
	}
	u.m[id] = m
	return m
}

func (d *Daemon) peerHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"id": d.me.ID, "name": d.me.Name})
	})
	mux.HandleFunc("GET /v1/speedtest", d.handleSpeedDown)
	mux.HandleFunc("POST /v1/speedtest", d.handleSpeedUp)
	mux.HandleFunc("POST /v1/upload", d.handleStart)
	mux.HandleFunc("PUT /v1/upload/{id}", d.handleChunk)
	mux.HandleFunc("POST /v1/upload/{id}/done", d.handleDone)
	mux.HandleFunc("POST /v1/folders/invite", d.sync.handleInvite)
	mux.HandleFunc("GET /v1/folders/{id}/index", d.sync.handleIndex)
	mux.HandleFunc("GET /v1/folders/{id}/file", d.sync.handleFile)
	return mux
}

func (d *Daemon) handleStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
		From   string `json:"from"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, 400, "json tidak valid")
		return
	}
	name := safeName(req.Name)
	if name == "" || req.Size < 0 || len(req.SHA256) != 64 {
		writeErr(w, 400, "nama/ukuran/hash tidak valid")
		return
	}
	h := sha256.Sum256([]byte(req.SHA256 + "|" + name + "|" + req.From))
	id := hex.EncodeToString(h[:])[:24]

	u := d.uploads
	m := u.lookup(id)
	if m == nil {
		m = &uploadMeta{ID: id, Name: name, Size: req.Size, SHA256: strings.ToLower(req.SHA256), From: req.From}
		b, _ := json.Marshal(m)
		if err := os.WriteFile(u.metaPath(id), b, 0o644); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		u.mu.Lock()
		u.m[id] = m
		delete(u.done, id) // file yang sama dikirim lagi -> upload baru
		u.mu.Unlock()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	var offset int64
	if st, err := os.Stat(u.partPath(id)); err == nil {
		offset = st.Size()
		if offset > m.Size {
			os.Truncate(u.partPath(id), 0)
			offset = 0
		}
	}
	d.uploads.progress(m, offset)
	if offset > 0 {
		log.Printf("📥 lanjut terima %s dari %s mulai %s", m.Name, m.From, human(offset))
	} else {
		log.Printf("📥 terima %s (%s) dari %s", m.Name, human(m.Size), m.From)
	}
	writeJSON(w, 200, map[string]any{"id": id, "offset": offset})
}

func (d *Daemon) handleChunk(w http.ResponseWriter, r *http.Request) {
	m := d.uploads.lookup(r.PathValue("id"))
	if m == nil {
		writeErr(w, 404, "upload tidak dikenal")
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil {
		writeErr(w, 400, "offset tidak valid")
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	f, err := os.OpenFile(d.uploads.partPath(m.ID), os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer f.Close()
	cur, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if offset != cur {
		// pengirim tidak sinkron (mis. chunk sebelumnya putus di tengah): kasih tahu posisi sebenarnya
		writeJSON(w, http.StatusConflict, map[string]any{"offset": cur, "error": "offset tidak cocok"})
		return
	}
	n, err := io.Copy(f, io.LimitReader(r.Body, m.Size-cur))
	d.uploads.progress(m, cur+n)
	if err != nil {
		writeJSON(w, 500, map[string]any{"offset": cur + n, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"offset": cur + n})
}

func (d *Daemon) handleDone(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	u := d.uploads
	u.mu.Lock()
	saved, already := u.done[id]
	u.mu.Unlock()
	if already {
		writeJSON(w, 200, map[string]string{"saved": saved})
		return
	}
	m := u.lookup(id)
	if m == nil {
		writeErr(w, 404, "upload tidak dikenal")
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	part := u.partPath(id)
	f, err := os.Open(part)
	if err != nil {
		if m.Size == 0 { // file kosong: tidak pernah ada chunk
			os.WriteFile(part, nil, 0o644)
			f, err = os.Open(part)
		}
		if err != nil {
			writeErr(w, 409, "belum ada data")
			return
		}
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	f.Close()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if n != m.Size {
		writeJSON(w, http.StatusConflict, map[string]any{"offset": n, "error": "file belum lengkap"})
		return
	}
	if hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		os.Remove(part)
		writeErr(w, 422, "hash tidak cocok, file dibuang; kirim ulang")
		return
	}

	final := uniquePath(u.dir, m.Name)
	if err := os.Rename(part, final); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	os.Remove(u.metaPath(id))
	u.mu.Lock()
	delete(u.m, id)
	delete(u.in, id)
	u.done[id] = final
	u.hist = append(u.hist, Received{Name: filepath.Base(final), From: m.From, Path: final, Size: m.Size, At: time.Now()})
	if len(u.hist) > 100 {
		u.hist = u.hist[len(u.hist)-100:]
	}
	u.mu.Unlock()
	log.Printf("✅ diterima: %s (%s) dari %s", final, human(m.Size), m.From)
	writeJSON(w, 200, map[string]string{"saved": final})
}

// safeName: ambil nama file saja dan buang karakter yang dilarang Windows.
func safeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".partial") {
		return ""
	}
	return name
}

// uniquePath: "foto.jpg" -> "foto (1).jpg" kalau sudah ada.
func uniquePath(dir, name string) string {
	p := filepath.Join(dir, name)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func human(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
