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
	"path"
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

	// Bagian dari kiriman folder: Dir = folder tujuan relatif (sudah termasuk nama
	// folder akar yang sudah dibuat unik), Last = file terakhir dari kiriman itu.
	Dir        string   `json:"dir,omitempty"`
	Batch      string   `json:"batch,omitempty"`
	Last       bool     `json:"last,omitempty"`
	BatchFiles int      `json:"batch_files,omitempty"`
	BatchSize  int64    `json:"batch_size,omitempty"`
	EmptyDirs  []string `json:"empty_dirs,omitempty"` // relatif ke u.dir, sudah dibersihkan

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
	Name   string    `json:"name"`
	From   string    `json:"from"`
	Path   string    `json:"path"`
	Size   int64     `json:"size"`
	At     time.Time `json:"at"`
	Folder bool      `json:"folder,omitempty"` // kiriman folder: Path = folder, Files = jumlah file
	Files  int       `json:"files,omitempty"`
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

// validHex: string hex kecil dengan panjang min..max.
func validHex(s string, min, max int) bool {
	return len(s) >= min && len(s) <= max && strings.Trim(s, "0123456789abcdef") == ""
}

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

		Dir        string   `json:"dir"`
		Batch      string   `json:"batch"`
		BatchName  string   `json:"batch_name"`
		BatchTotal int      `json:"batch_total"`
		BatchIndex int      `json:"batch_index"`
		BatchSize  int64    `json:"batch_size"`
		EmptyDirs  []string `json:"empty_dirs"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "json tidak valid")
		return
	}
	name := safeName(req.Name)
	if name == "" || req.Size < 0 || len(req.SHA256) != 64 {
		writeErr(w, 400, "nama/ukuran/hash tidak valid")
		return
	}
	u := d.uploads
	var dir string
	var emptyDirs []string
	if req.Batch != "" {
		if !validHex(req.Batch, 16, 64) || req.BatchTotal <= 0 || req.BatchIndex < 0 || req.BatchIndex >= req.BatchTotal {
			writeErr(w, 400, "kiriman folder tidak valid")
			return
		}
		rel, ok := cleanRelDir(req.Dir)
		if !ok {
			writeErr(w, 400, "nama folder tidak valid")
			return
		}
		root, err := u.batchRoot(req.From, req.Batch, rel)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		dir = root
		if i := strings.Index(rel, "/"); i >= 0 {
			dir += rel[i:]
		}
		for _, e := range req.EmptyDirs[:min(len(req.EmptyDirs), 2000)] {
			if c, ok := cleanRelDir(e); ok {
				emptyDirs = append(emptyDirs, root+"/"+c)
			}
		}
	}
	h := sha256.Sum256([]byte(req.SHA256 + "|" + name + "|" + req.From + "|" + req.Batch + "|" + dir))
	id := hex.EncodeToString(h[:])[:24]

	m := u.lookup(id)
	if m == nil {
		m = &uploadMeta{ID: id, Name: name, Size: req.Size, SHA256: strings.ToLower(req.SHA256), From: req.From,
			Dir: dir, Batch: req.Batch, Last: req.Batch != "" && req.BatchIndex == req.BatchTotal-1,
			BatchFiles: req.BatchTotal, BatchSize: req.BatchSize, EmptyDirs: emptyDirs}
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
	resp := map[string]any{"id": id, "offset": offset}
	if m.Batch != "" {
		resp["dir"] = m.Dir // tanda penerima mengerti kiriman folder
	}
	writeJSON(w, 200, resp)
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

	dstDir := u.dir
	if m.Dir != "" {
		dstDir = filepath.Join(u.dir, filepath.FromSlash(m.Dir))
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if err := insideRoot(u.dir, filepath.Join(dstDir, m.Name)); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	final := uniquePath(dstDir, m.Name)
	if err := os.Rename(part, final); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	os.Remove(u.metaPath(id))
	resp := map[string]string{"saved": final}
	u.mu.Lock()
	delete(u.m, id)
	delete(u.in, id)
	u.done[id] = final
	switch {
	case m.Batch == "":
		u.addHist(Received{Name: filepath.Base(final), From: m.From, Path: final, Size: m.Size, At: time.Now()})
	case m.Last:
		for _, e := range m.EmptyDirs {
			p := filepath.Join(u.dir, filepath.FromSlash(e))
			if insideRoot(u.dir, filepath.Join(p, "x")) == nil {
				os.MkdirAll(p, 0o755)
			}
		}
		// satu entri (dan satu notifikasi) untuk seluruh folder
		root := strings.SplitN(m.Dir, "/", 2)[0]
		rootPath := filepath.Join(u.dir, root)
		u.addHist(Received{Name: root, From: m.From, Path: rootPath, Size: m.BatchSize, At: time.Now(),
			Folder: true, Files: m.BatchFiles})
		resp["folder"] = rootPath
	}
	u.mu.Unlock()
	if m.Last {
		u.forgetBatch(m.From, m.Batch)
		log.Printf("✅ diterima folder: %s (%d file, %s) dari %s", resp["folder"], m.BatchFiles, human(m.BatchSize), m.From)
	} else if m.Batch == "" {
		log.Printf("✅ diterima: %s (%s) dari %s", final, human(m.Size), m.From)
	}
	writeJSON(w, 200, resp)
}

// safeName: ambil nama file saja dan buang karakter yang dilarang Windows.
func safeName(name string) string {
	// path.Base, bukan filepath.Base: di Windows "a:b" dianggap drive "a:" + "b".
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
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

// addHist: u.mu dipegang.
func (u *UploadStore) addHist(x Received) {
	u.hist = append(u.hist, x)
	if len(u.hist) > 100 {
		u.hist = u.hist[len(u.hist)-100:]
	}
}

// cleanRelDir: folder relatif dari pengirim, tiap bagian dibersihkan seperti nama file
// (karakter terlarang Windows diganti "_"). ".." / kosong / nama perangkat DOS ditolak.
func cleanRelDir(dir string) (string, bool) {
	dir = strings.ReplaceAll(dir, "\\", "/")
	if dir == "" || strings.HasPrefix(dir, "/") {
		return "", false
	}
	segs := strings.Split(dir, "/")
	if len(segs) > 64 {
		return "", false
	}
	for i, s := range segs {
		c := safeName(s)
		if c == "" || reservedWin(c) { // safeName("..") == ""
			return "", false
		}
		segs[i] = c
	}
	return strings.Join(segs, "/"), true
}

// batchRoot: nama folder akar untuk satu kiriman folder. Dipilih sekali (dibuat unik
// kalau "Foto" sudah ada -> "Foto (1)") dan diingat di disk supaya file berikutnya,
// juga setelah restart, masuk ke folder yang sama.
func (u *UploadStore) batchRoot(from, batch, rel string) (string, error) {
	name := strings.SplitN(rel, "/", 2)[0]
	h := sha256.Sum256([]byte(from + "|" + batch))
	p := filepath.Join(u.dir, ".partial", "batch-"+hex.EncodeToString(h[:])[:24])
	u.mu.Lock()
	defer u.mu.Unlock()
	if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
		return string(b), nil
	}
	root := filepath.Base(uniquePath(u.dir, name))
	if err := os.MkdirAll(filepath.Join(u.dir, root), 0o755); err != nil {
		return "", err
	}
	return root, os.WriteFile(p, []byte(root), 0o644)
}

func (u *UploadStore) forgetBatch(from, batch string) {
	h := sha256.Sum256([]byte(from + "|" + batch))
	os.Remove(filepath.Join(u.dir, ".partial", "batch-"+hex.EncodeToString(h[:])[:24]))
}
