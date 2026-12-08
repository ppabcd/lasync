package core

import (
	"fmt"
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

// newSyncPair: two daemons on 127.0.0.1 that know each other, one sync folder A<->B.
func newSyncPair(t *testing.T) *syncPair {
	t.Helper()
	a, pa := startPeer(t)
	b, pb := startPeer(t)
	meet(a, b, pb)
	meet(b, a, pa)
	trustEachOther(a, b)

	p := &syncPair{a: a, b: b, dirA: t.TempDir(), dirB: filepath.Join(t.TempDir(), "target")}
	st, err := a.AddFolder(p.dirA, b.me.ID)
	if err != nil {
		t.Fatal(err)
	}
	if inv := b.Invites(); len(inv) != 1 || inv[0].FolderID != st.ID {
		t.Fatalf("invite did not arrive: %+v", inv)
	}
	if _, err := b.AcceptInvite(st.ID, p.dirB); err != nil {
		t.Fatal(err)
	}
	p.fa, p.fb = a.sync.folder(st.ID), b.sync.folder(st.ID)
	return p
}

// round: two back-and-forth rounds so changes from both sides propagate.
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

// bump: make sure mtime changes even on file systems with coarse resolution.
func bump(t *testing.T, dir, rel string) {
	p := filepath.Join(dir, filepath.FromSlash(rel))
	future := time.Now().Add(time.Duration(time.Now().UnixNano()%1000+1) * time.Millisecond)
	os.Chtimes(p, future, future)
}

func TestSyncNewEditDelete(t *testing.T) {
	p := newSyncPair(t)

	write(t, p.dirA, "notes.txt", "hello from A")
	write(t, p.dirA, "sub/inner/photo.bin", strings.Repeat("x", 3<<20))
	p.round()
	if got, ok := read(t, p.dirB, "notes.txt"); !ok || got != "hello from A" {
		t.Fatalf("B has not received notes.txt: %q %v", got, ok)
	}
	if got, _ := read(t, p.dirB, "sub/inner/photo.bin"); len(got) != 3<<20 {
		t.Fatalf("photo.bin on B: %d bytes", len(got))
	}

	// change on B -> reaches A
	write(t, p.dirB, "notes.txt", "changed on B")
	bump(t, p.dirB, "notes.txt")
	p.round()
	if got, _ := read(t, p.dirA, "notes.txt"); got != "changed on B" {
		t.Fatalf("A has not received B's change: %q", got)
	}

	// delete on A -> gone on B (moved to .lasync/trash)
	os.Remove(filepath.Join(p.dirA, "notes.txt"))
	p.round()
	if _, ok := read(t, p.dirB, "notes.txt"); ok {
		t.Fatal("notes.txt still exists on B")
	}
	trash, _ := filepath.Glob(filepath.Join(p.dirB, ".lasync", "trash", "*", "notes.txt"))
	if len(trash) != 1 {
		t.Fatalf("notes.txt did not go to B's trash: %v", trash)
	}
	// and does not come back on A
	if _, ok := read(t, p.dirA, "notes.txt"); ok {
		t.Fatal("notes.txt reappeared on A")
	}

	st := p.b.Folders()[0]
	if st.Files != 1 || st.State != "idle" {
		t.Fatalf("status B: %+v", st)
	}
}

func TestSyncConflictKeepsBoth(t *testing.T) {
	p := newSyncPair(t)
	write(t, p.dirA, "report.txt", "first")
	p.round()

	// both sides change before they get to sync
	write(t, p.dirA, "report.txt", "version A")
	bump(t, p.dirA, "report.txt")
	write(t, p.dirB, "report.txt", "version B, which is longer")
	bump(t, p.dirB, "report.txt")
	p.a.sync.scan(p.fa)
	p.b.sync.scan(p.fb)
	p.round()
	p.round()

	for _, dir := range []string{p.dirA, p.dirB} {
		main, _ := read(t, dir, "report.txt")
		matches, _ := filepath.Glob(filepath.Join(dir, "report (conflict from *).txt"))
		if len(matches) != 1 {
			t.Fatalf("%s: expected 1 conflict file, got %v", dir, matches)
		}
		other, _ := os.ReadFile(matches[0])
		got := map[string]bool{main: true, string(other): true}
		if !got["version A"] || !got["version B, which is longer"] {
			t.Fatalf("%s: content lost; main=%q conflict=%q", dir, main, other)
		}
	}
	a, _ := read(t, p.dirA, "report.txt")
	b, _ := read(t, p.dirB, "report.txt")
	if a != b {
		t.Fatalf("main file differs: A=%q B=%q", a, b)
	}
}

func TestSyncMissingFolderDoesNotDelete(t *testing.T) {
	p := newSyncPair(t)
	write(t, p.dirA, "penting.txt", "jangan hilang")
	p.round()

	// folder A disappears (e.g. external disk unplugged)
	moved := p.dirA + "-pindah"
	if err := os.Rename(p.dirA, moved); err != nil {
		t.Fatal(err)
	}
	p.round()
	if _, ok := read(t, p.dirB, "penting.txt"); !ok {
		t.Fatal("file on B was deleted even though folder A was merely missing")
	}
	if st := p.a.Folders()[0]; st.State != "error" {
		t.Fatalf("status A must be error, got %+v", st)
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
		{"new on remote", nil, FileEntry{Hash: "h2", Version: 1}, actDownload},
		{"new tombstone", nil, FileEntry{Deleted: true, Version: 1}, actAdopt},
		{"same content", &base, FileEntry{Hash: "h1", Version: 9}, actAdopt},
		{"remote newer", &base, FileEntry{Hash: "h2", Version: 6}, actDownload},
		{"remote older", &base, FileEntry{Hash: "h2", Version: 4}, actNone},
		{"remote deleted", &base, FileEntry{Deleted: true, Version: 6}, actDelete},
		{"both sides changed", &FileEntry{Hash: "h3", Base: "h1", Version: 5, Origin: "a"}, FileEntry{Hash: "h2", Version: 6}, actConflictDownload},
		{"local changed, remote deleted", &FileEntry{Hash: "h3", Base: "h1", Version: 5}, FileEntry{Deleted: true, Version: 6}, actKeepLocal},
		{"local deleted, remote changed", &FileEntry{Deleted: true, Base: "h1", Version: 5}, FileEntry{Hash: "h2", Version: 6}, actDownload},
		{"tie, higher origin wins", &FileEntry{Hash: "h1", Base: "h1", Version: 5, Origin: "a"}, FileEntry{Hash: "h2", Version: 5, Origin: "b"}, actDownload},
	}
	for _, c := range cases {
		if got := decide(c.l, c.r); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestValidRel(t *testing.T) {
	ok := []string{"a.txt", "folder/b c.txt", "x/y/z", "console.txt", "com10.txt", "nullah", "COM.txt"}
	bad := []string{"", "/abs", "../luar", "a/../b", "a\\b", "titik./x", "a:b.txt", "x/tanya?.txt",
		"nul", "NUL.txt", "x/com1.log", "Lpt9", "con .txt", "aux"}
	for _, s := range ok {
		if !validRel(s) {
			t.Errorf("%q must be valid", s)
		}
	}
	for _, s := range bad {
		if validRel(s) {
			t.Errorf("%q must be invalid", s)
		}
	}
}

func TestSyncKeyRequired(t *testing.T) {
	p := newSyncPair(t)
	write(t, p.dirA, "secret.txt", "content")
	p.round()
	if _, ok := read(t, p.dirB, "secret.txt"); !ok {
		t.Fatal("sync with the correct key must work")
	}
	// B forges the key -> A refuses
	p.fb.mu.Lock()
	p.fb.cfg.Key = "salah"
	p.fb.mu.Unlock()
	write(t, p.dirA, "new.txt", "x")
	p.a.sync.syncFolder(p.fa)
	p.b.sync.syncFolder(p.fb)
	if _, ok := read(t, p.dirB, "new.txt"); ok {
		t.Fatal("wrong key but the file was still sent")
	}
	if st := p.b.Folders()[0]; st.State != "error" {
		t.Fatalf("status B must be error, got %+v", st)
	}
}

func TestSyncPendingUntilAccepted(t *testing.T) {
	p := newSyncPair(t)
	// A has a new folder that B has not accepted yet
	dir := t.TempDir()
	st, err := p.a.AddFolder(dir, p.b.me.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := p.a.sync.folder(st.ID)
	p.a.sync.syncFolder(f)
	got := p.a.sync.status(st.ID)
	if got.State != "pending" || !strings.Contains(got.Error, "accept the invite") {
		t.Fatalf("must be pending, got %+v", got)
	}
}

func TestSyncCaseCollisionSkipped(t *testing.T) {
	p := newSyncPair(t)
	write(t, p.dirB, "Report.txt", "from B")
	p.b.sync.scan(p.fb)
	write(t, p.dirA, "report.txt", "from A")
	p.round()
	b, _ := read(t, p.dirB, "Report.txt")
	if b != "from B" {
		t.Fatalf("B's file was overwritten: %q", b)
	}
	if st := p.b.Folders()[0]; st.Skipped == 0 {
		t.Fatalf("something must be skipped: %+v", st)
	}
}

func TestInsideRootRejectsSymlinkEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "tautan")); err != nil {
		t.Skip("symlinks not supported:", err)
	}
	if err := insideRoot(root, filepath.Join(root, "tautan", "x.txt")); err == nil {
		t.Fatal("a path escaping root via a symlink must be rejected")
	}
	if err := insideRoot(root, filepath.Join(root, "sub", "new", "x.txt")); err != nil {
		t.Fatalf("regular path rejected: %v", err)
	}
}

func TestSyncLegacyKeyMigration(t *testing.T) {
	p := newSyncPair(t)
	for _, f := range []*folder{p.fa, p.fb} { // as if created by an older version
		f.mu.Lock()
		f.cfg.Key = ""
		f.mu.Unlock()
	}
	write(t, p.dirA, "old.txt", "x")
	p.round()
	ka, kb := p.fa.cfg.Key, p.fb.cfg.Key
	if ka == "" || ka != kb {
		t.Fatalf("keys must match and be set: A=%q B=%q", ka, kb)
	}
	if _, ok := read(t, p.dirB, "old.txt"); !ok {
		t.Fatal("sync stopped after key migration")
	}
	// after migration, an invite with a different key is refused (the key cannot be replaced)
	body := fmt.Sprintf(`{"folder_id":%q,"label":"x","from_id":%q,"from_name":"B","key":"%s"}`,
		p.fa.cfg.ID, p.b.me.ID, strings.Repeat("f", 32))
	peerA, _ := p.b.peers.get(p.a.me.ID)
	code, _ := callJSON(p.b.pair.client(p.a.me.ID), apiCall{method: "POST", url: peerURL("127.0.0.1", peerA.Port) + "/v1/folders/invite",
		body: strings.NewReader(body), timeout: 5 * time.Second}, nil)
	if code != 403 || p.fa.cfg.Key != ka {
		t.Fatalf("replacing the key must be refused: %d, key %q", code, p.fa.cfg.Key)
	}
}
