package core

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type syncPair struct {
	a, b       *Daemon
	dirA, dirB string
	fa, fb     *folder
}

// newSyncPair: dua daemon di 127.0.0.1 yang saling kenal, satu folder sync A<->B.
func newSyncPair(t *testing.T) *syncPair {
	t.Helper()
	mk := func() (*Daemon, int) {
		d, err := NewAt(t.TempDir(), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		d.me.Name = "dev-" + d.me.ID[:4]
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: d.peerHandler()}
		go srv.Serve(ln)
		t.Cleanup(func() { srv.Close() })
		return d, ln.Addr().(*net.TCPAddr).Port
	}
	a, pa := mk()
	b, pb := mk()
	a.peers.add(Peer{ID: b.me.ID, Name: b.me.Name, Port: pb, Addrs: []string{"127.0.0.1"}})
	b.peers.add(Peer{ID: a.me.ID, Name: a.me.Name, Port: pa, Addrs: []string{"127.0.0.1"}})

	p := &syncPair{a: a, b: b, dirA: t.TempDir(), dirB: filepath.Join(t.TempDir(), "tujuan")}
	st, err := a.AddFolder(p.dirA, b.me.ID)
	if err != nil {
		t.Fatal(err)
	}
	if inv := b.Invites(); len(inv) != 1 || inv[0].FolderID != st.ID {
		t.Fatalf("undangan tidak sampai: %+v", inv)
	}
	if _, err := b.AcceptInvite(st.ID, p.dirB); err != nil {
		t.Fatal(err)
	}
	p.fa, p.fb = a.sync.folder(st.ID), b.sync.folder(st.ID)
	return p
}

// round: dua putaran bolak-balik supaya perubahan dari kedua sisi tersebar.
func (p *syncPair) round() {
	for range 2 {
		p.a.sync.syncFolder(p.fa)
		p.b.sync.syncFolder(p.fb)
	}
}

func write(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, rel string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	return string(b), err == nil
}

// bump: pastikan mtime berubah walau sistem file kasar resolusinya.
func bump(t *testing.T, dir, rel string) {
	p := filepath.Join(dir, filepath.FromSlash(rel))
	future := time.Now().Add(time.Duration(time.Now().UnixNano()%1000+1) * time.Millisecond)
	os.Chtimes(p, future, future)
}

func TestSyncNewEditDelete(t *testing.T) {
	p := newSyncPair(t)

	write(t, p.dirA, "catatan.txt", "halo dari A")
	write(t, p.dirA, "sub/dalam/foto.bin", strings.Repeat("x", 3<<20))
	p.round()
	if got, ok := read(t, p.dirB, "catatan.txt"); !ok || got != "halo dari A" {
		t.Fatalf("B belum dapat catatan.txt: %q %v", got, ok)
	}
	if got, _ := read(t, p.dirB, "sub/dalam/foto.bin"); len(got) != 3<<20 {
		t.Fatalf("foto.bin di B: %d byte", len(got))
	}

	// ubah di B -> sampai ke A
	write(t, p.dirB, "catatan.txt", "diubah di B")
	bump(t, p.dirB, "catatan.txt")
	p.round()
	if got, _ := read(t, p.dirA, "catatan.txt"); got != "diubah di B" {
		t.Fatalf("A belum dapat perubahan B: %q", got)
	}

	// hapus di A -> hilang di B (pindah ke .oper/trash)
	os.Remove(filepath.Join(p.dirA, "catatan.txt"))
	p.round()
	if _, ok := read(t, p.dirB, "catatan.txt"); ok {
		t.Fatal("catatan.txt masih ada di B")
	}
	trash, _ := filepath.Glob(filepath.Join(p.dirB, ".oper", "trash", "*", "catatan.txt"))
	if len(trash) != 1 {
		t.Fatalf("catatan.txt tidak masuk trash B: %v", trash)
	}
	// dan tidak hidup lagi di A
	if _, ok := read(t, p.dirA, "catatan.txt"); ok {
		t.Fatal("catatan.txt muncul lagi di A")
	}

	st := p.b.Folders()[0]
	if st.Files != 1 || st.State != "idle" {
		t.Fatalf("status B: %+v", st)
	}
}

func TestSyncConflictKeepsBoth(t *testing.T) {
	p := newSyncPair(t)
	write(t, p.dirA, "laporan.txt", "awal")
	p.round()

	// dua sisi mengubah sebelum sempat sinkron
	write(t, p.dirA, "laporan.txt", "versi A")
	bump(t, p.dirA, "laporan.txt")
	write(t, p.dirB, "laporan.txt", "versi B yang lebih panjang")
	bump(t, p.dirB, "laporan.txt")
	p.a.sync.scan(p.fa)
	p.b.sync.scan(p.fb)
	p.round()
	p.round()

	for _, dir := range []string{p.dirA, p.dirB} {
		main, _ := read(t, dir, "laporan.txt")
		matches, _ := filepath.Glob(filepath.Join(dir, "laporan (konflik dari *).txt"))
		if len(matches) != 1 {
			t.Fatalf("%s: harus ada 1 file konflik, ada %v", dir, matches)
		}
		other, _ := os.ReadFile(matches[0])
		got := map[string]bool{main: true, string(other): true}
		if !got["versi A"] || !got["versi B yang lebih panjang"] {
			t.Fatalf("%s: isi hilang; utama=%q konflik=%q", dir, main, other)
		}
	}
	a, _ := read(t, p.dirA, "laporan.txt")
	b, _ := read(t, p.dirB, "laporan.txt")
	if a != b {
		t.Fatalf("file utama beda: A=%q B=%q", a, b)
	}
}

func TestSyncMissingFolderDoesNotDelete(t *testing.T) {
	p := newSyncPair(t)
	write(t, p.dirA, "penting.txt", "jangan hilang")
	p.round()

	// folder A hilang (mis. disk eksternal dicabut)
	moved := p.dirA + "-pindah"
	if err := os.Rename(p.dirA, moved); err != nil {
		t.Fatal(err)
	}
	p.round()
	if _, ok := read(t, p.dirB, "penting.txt"); !ok {
		t.Fatal("file di B terhapus padahal folder A cuma hilang")
	}
	if st := p.a.Folders()[0]; st.State != "error" {
		t.Fatalf("status A harus error, dapat %+v", st)
	}
}

func TestDecide(t *testing.T) {
	base := FileEntry{Path: "x", Hash: "h1", Base: "h1", Version: 5, Origin: "a"}
	cases := []struct {
		name string
		l    *FileEntry
		r    FileEntry
		want action
	}{
		{"baru di remote", nil, FileEntry{Hash: "h2", Version: 1}, actDownload},
		{"tombstone baru", nil, FileEntry{Deleted: true, Version: 1}, actAdopt},
		{"isi sama", &base, FileEntry{Hash: "h1", Version: 9}, actAdopt},
		{"remote lebih baru", &base, FileEntry{Hash: "h2", Version: 6}, actDownload},
		{"remote lebih lama", &base, FileEntry{Hash: "h2", Version: 4}, actNone},
		{"remote hapus", &base, FileEntry{Deleted: true, Version: 6}, actDelete},
		{"dua sisi ubah", &FileEntry{Hash: "h3", Base: "h1", Version: 5, Origin: "a"}, FileEntry{Hash: "h2", Version: 6}, actConflictDownload},
		{"lokal ubah, remote hapus", &FileEntry{Hash: "h3", Base: "h1", Version: 5}, FileEntry{Deleted: true, Version: 6}, actKeepLocal},
		{"lokal hapus, remote ubah", &FileEntry{Deleted: true, Base: "h1", Version: 5}, FileEntry{Hash: "h2", Version: 6}, actDownload},
		{"seri, origin lebih besar menang", &FileEntry{Hash: "h1", Base: "h1", Version: 5, Origin: "a"}, FileEntry{Hash: "h2", Version: 5, Origin: "b"}, actDownload},
	}
	for _, c := range cases {
		if got := decide(c.l, c.r); got != c.want {
			t.Errorf("%s: dapat %v, mau %v", c.name, got, c.want)
		}
	}
}

func TestValidRel(t *testing.T) {
	ok := []string{"a.txt", "folder/b c.txt", "x/y/z", "console.txt", "com10.txt", "nullah", "COM.txt"}
	bad := []string{"", "/abs", "../luar", "a/../b", "a\\b", "titik./x", "a:b.txt", "x/tanya?.txt",
		"nul", "NUL.txt", "x/com1.log", "Lpt9", "con .txt", "aux"}
	for _, s := range ok {
		if !validRel(s) {
			t.Errorf("%q harus valid", s)
		}
	}
	for _, s := range bad {
		if validRel(s) {
			t.Errorf("%q harus tidak valid", s)
		}
	}
}

func TestSyncKeyRequired(t *testing.T) {
	p := newSyncPair(t)
	write(t, p.dirA, "rahasia.txt", "isi")
	p.round()
	if _, ok := read(t, p.dirB, "rahasia.txt"); !ok {
		t.Fatal("sync dengan kunci benar harus jalan")
	}
	// B memalsukan kunci -> A menolak
	p.fb.mu.Lock()
	p.fb.cfg.Key = "salah"
	p.fb.mu.Unlock()
	write(t, p.dirA, "baru.txt", "x")
	p.a.sync.syncFolder(p.fa)
	p.b.sync.syncFolder(p.fb)
	if _, ok := read(t, p.dirB, "baru.txt"); ok {
		t.Fatal("kunci salah tapi file tetap terkirim")
	}
	if st := p.b.Folders()[0]; st.State != "error" {
		t.Fatalf("status B harus error, dapat %+v", st)
	}
}

func TestSyncPendingUntilAccepted(t *testing.T) {
	p := newSyncPair(t)
	// A punya folder baru yang belum diterima B
	dir := t.TempDir()
	st, err := p.a.AddFolder(dir, p.b.me.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := p.a.sync.folder(st.ID)
	p.a.sync.syncFolder(f)
	got := p.a.sync.status(st.ID)
	if got.State != "pending" || !strings.Contains(got.Error, "menerima undangan") {
		t.Fatalf("harus pending, dapat %+v", got)
	}
}

func TestSyncCaseCollisionSkipped(t *testing.T) {
	p := newSyncPair(t)
	write(t, p.dirB, "Laporan.txt", "punya B")
	p.b.sync.scan(p.fb)
	write(t, p.dirA, "laporan.txt", "punya A")
	p.round()
	b, _ := read(t, p.dirB, "Laporan.txt")
	if b != "punya B" {
		t.Fatalf("file B tertimpa: %q", b)
	}
	if st := p.b.Folders()[0]; st.Skipped == 0 {
		t.Fatalf("harus ada yang dilewati: %+v", st)
	}
}

func TestInsideRootRejectsSymlinkEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "tautan")); err != nil {
		t.Skip("symlink tidak didukung:", err)
	}
	if err := insideRoot(root, filepath.Join(root, "tautan", "x.txt")); err == nil {
		t.Fatal("path lewat symlink ke luar root harus ditolak")
	}
	if err := insideRoot(root, filepath.Join(root, "sub", "baru", "x.txt")); err != nil {
		t.Fatalf("path biasa ditolak: %v", err)
	}
}

func TestSyncLegacyKeyMigration(t *testing.T) {
	p := newSyncPair(t)
	for _, f := range []*folder{p.fa, p.fb} { // seolah dibuat versi lama
		f.mu.Lock()
		f.cfg.Key = ""
		f.mu.Unlock()
	}
	write(t, p.dirA, "lama.txt", "x")
	p.round()
	ka, kb := p.fa.cfg.Key, p.fb.cfg.Key
	if ka == "" || ka != kb {
		t.Fatalf("kunci harus sama dan terisi: A=%q B=%q", ka, kb)
	}
	if _, ok := read(t, p.dirB, "lama.txt"); !ok {
		t.Fatal("sync berhenti setelah migrasi kunci")
	}
	// setelah migrasi, undangan dengan kunci lain ditolak (kunci tidak bisa diganti)
	body := fmt.Sprintf(`{"folder_id":%q,"label":"x","from_id":%q,"from_name":"B","key":"%s"}`,
		p.fa.cfg.ID, p.b.me.ID, strings.Repeat("f", 32))
	rec := httptest.NewRecorder()
	p.a.peerHandler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/folders/invite", strings.NewReader(body)))
	if rec.Code != 403 || p.fa.cfg.Key != ka {
		t.Fatalf("ganti kunci harus ditolak: %d, kunci %q", rec.Code, p.fa.cfg.Key)
	}
}
