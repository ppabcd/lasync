package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Receiving: file names, history and folder batches.

// safeName: keep only the file name and drop characters Windows forbids.
func safeName(name string) string {
	// path.Base, not filepath.Base: on Windows "a:b" is treated as drive "a:" + "b".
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

// uniquePath: "foto.jpg" -> "foto (1).jpg" if it already exists.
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

// addHist: u.mu is held.
func (u *UploadStore) addHist(x Received) {
	u.hist = append(u.hist, x)
	if len(u.hist) > 100 {
		u.hist = u.hist[len(u.hist)-100:]
	}
}

// cleanRelDir: a relative folder from the sender, each segment sanitized like a file name
// (Windows-forbidden characters become "_"). ".." / empty / DOS device names are rejected.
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

// batchRoot: the root folder name for one folder send. Chosen once (uniquified
// if "Foto" already exists -> "Foto (1)") and remembered on disk so later files,
// even after a restart, land in the same folder.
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
