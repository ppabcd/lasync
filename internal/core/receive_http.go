package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Receiving: the endpoints a sending device calls (start, chunk, done).

func (d *Daemon) peerHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"id": d.me.ID, "name": d.me.Name})
	})
	mux.HandleFunc("POST /v1/pair", d.receivePairCommit)
	mux.HandleFunc("POST /v1/pair/reveal", d.receivePairReveal)

	// Everything below is only for devices accepted on this side.
	data := http.NewServeMux()
	data.HandleFunc("GET /v1/hello", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"id": d.me.ID})
	})
	data.HandleFunc("POST /v1/unpair", d.forgetUnpairedPeer)
	data.HandleFunc("GET /v1/speedtest", d.handleSpeedDown)
	data.HandleFunc("POST /v1/speedtest", d.handleSpeedUp)
	data.HandleFunc("POST /v1/upload", d.handleStart)
	data.HandleFunc("PUT /v1/upload/{id}", d.handleChunk)
	data.HandleFunc("POST /v1/upload/{id}/done", d.handleDone)
	data.HandleFunc("POST /v1/folders/invite", d.sync.handleInvite)
	data.HandleFunc("GET /v1/folders/{id}/index", d.sync.handleIndex)
	data.HandleFunc("GET /v1/folders/{id}/file", d.sync.handleFile)
	mux.Handle("/v1/", d.requirePaired(data))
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
		writeErr(w, 400, "invalid json")
		return
	}
	name := safeName(req.Name)
	if name == "" || req.Size < 0 || len(req.SHA256) != 64 {
		writeErr(w, 400, "invalid name/size/hash")
		return
	}
	u := d.uploads
	var dir string
	var emptyDirs []string
	if req.Batch != "" {
		if !validHex(req.Batch, 16, 64) || req.BatchTotal <= 0 || req.BatchIndex < 0 || req.BatchIndex >= req.BatchTotal {
			writeErr(w, 400, "invalid folder send")
			return
		}
		rel, ok := cleanRelDir(req.Dir)
		if !ok {
			writeErr(w, 400, "invalid folder name")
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
		delete(u.done, id) // same file sent again -> new upload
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
		log.Printf("📥 resuming %s from %s at %s", m.Name, m.From, human(offset))
	} else {
		log.Printf("📥 receiving %s (%s) from %s", m.Name, human(m.Size), m.From)
	}
	resp := map[string]any{"id": id, "offset": offset}
	if m.Batch != "" {
		resp["dir"] = m.Dir // signals that the receiver understands folder sends
	}
	writeJSON(w, 200, resp)
}

func (d *Daemon) handleChunk(w http.ResponseWriter, r *http.Request) {
	m := d.uploads.lookup(r.PathValue("id"))
	if m == nil {
		writeErr(w, 404, "unknown upload")
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid offset")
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
		// sender is out of sync (e.g. the previous chunk broke midway): tell it the actual position
		writeJSON(w, http.StatusConflict, map[string]any{"offset": cur, "error": "offset mismatch"})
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
		writeErr(w, 404, "unknown upload")
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	part := u.partPath(id)
	f, err := os.Open(part)
	if err != nil {
		if m.Size == 0 { // empty file: there was never a chunk
			os.WriteFile(part, nil, 0o644)
			f, err = os.Open(part)
		}
		if err != nil {
			writeErr(w, 409, "no data yet")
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
		writeJSON(w, http.StatusConflict, map[string]any{"offset": n, "error": "file is incomplete"})
		return
	}
	if hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		os.Remove(part)
		writeErr(w, 422, "hash mismatch, file discarded; send again")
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
		// one entry (and one notification) for the whole folder
		root := strings.SplitN(m.Dir, "/", 2)[0]
		rootPath := filepath.Join(u.dir, root)
		u.addHist(Received{Name: root, From: m.From, Path: rootPath, Size: m.BatchSize, At: time.Now(),
			Folder: true, Files: m.BatchFiles})
		resp["folder"] = rootPath
	}
	u.mu.Unlock()
	if m.Last {
		u.forgetBatch(m.From, m.Batch)
		log.Printf("✅ received folder: %s (%d files, %s) from %s", resp["folder"], m.BatchFiles, human(m.BatchSize), m.From)
	} else if m.Batch == "" {
		log.Printf("✅ received: %s (%s) from %s", final, human(m.Size), m.From)
	}
	writeJSON(w, 200, resp)
}
