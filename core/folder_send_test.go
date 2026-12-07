package core

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSendFolderKeepsStructure(t *testing.T) {
	recv, port := startReceiver(t)
	send, err := NewAt(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	send.peers.add(Peer{ID: recv.me.ID, Name: "penerima", Port: port, Addrs: []string{"127.0.0.1"}})

	src := filepath.Join(t.TempDir(), "Foto Liburan")
	files := map[string]string{
		"a.txt":           "satu",
		"sub/b.txt":       "dua",
		"sub/dalam/c.bin": strings.Repeat("x", 9<<20), // > 1 chunk
		"sub/sama.txt":    "isi sama",
		"lain/sama.txt":   "isi sama", // isi & nama sama, folder beda: harus tetap 2 file
		"kosong.txt":      "",
		"nama:aneh?.txt":  "karakter terlarang di Windows",
		".DS_Store":       "abaikan",
		"sub/Thumbs.db":   "abaikan",
	}
	if runtime.GOOS == "windows" {
		// ":" di Windows = alternate data stream; file seperti ini tidak bisa dibuat di sana
		delete(files, "nama:aneh?.txt")
		files["nama aneh.txt"] = "karakter terlarang di Windows"
	}
	for rel, c := range files {
		write(t, src, rel, c)
	}

	os.MkdirAll(filepath.Join(src, "kosong", "lebih dalam"), 0o755)
	os.MkdirAll(filepath.Join(src, "sub", "kosong juga"), 0o755)

	// folder dengan nama sama sudah ada di penerima -> harus jadi "Foto Liburan (1)"
	os.MkdirAll(filepath.Join(recv.RecvDir(), "Foto Liburan"), 0o755)

	for round := 0; round < 2; round++ {
		j, err := send.Send(recv.me.ID, src)
		if err != nil {
			t.Fatal(err)
		}
		if !j.Folder || j.Files != 7 {
			t.Fatalf("job folder: %+v", j)
		}
		j = waitJob(t, send, j.ID)
		if j.Status != "done" || j.FilesDone != 7 || j.Sent != j.Size {
			t.Fatalf("job: %+v", j)
		}
		want := filepath.Join(recv.RecvDir(), "Foto Liburan ("+string(rune('1'+round))+")")
		if j.Saved != want {
			t.Fatalf("saved = %q, mau %q", j.Saved, want)
		}
		for _, d := range []string{"kosong/lebih dalam", "sub/kosong juga"} {
			if st, err := os.Stat(filepath.Join(want, filepath.FromSlash(d))); err != nil || !st.IsDir() {
				t.Errorf("folder kosong %s tidak dibuat", d)
			}
		}
		for rel, c := range files {
			if strings.Contains(rel, ".DS_Store") || strings.Contains(rel, "Thumbs") {
				if _, ok := read(t, want, rel); ok {
					t.Errorf("%s seharusnya tidak dikirim", rel)
				}
				continue
			}
			rel = strings.NewReplacer(":", "_", "?", "_").Replace(rel)
			got, ok := read(t, want, rel)
			if !ok || got != c {
				t.Errorf("%s: ok=%v len=%d", rel, ok, len(got))
			}
		}
	}

	// riwayat: satu entri per folder, bukan per file
	hist := recv.Received()
	if len(hist) != 2 || !hist[0].Folder || hist[0].Files != 7 {
		t.Fatalf("riwayat: %+v", hist)
	}
	if left, _ := filepath.Glob(filepath.Join(recv.RecvDir(), ".partial", "batch-*")); len(left) != 0 {
		t.Errorf("sisa batch: %v", left)
	}
}

func TestCleanRelDir(t *testing.T) {
	for in, want := range map[string]string{
		"Foto":         "Foto",
		"Foto/sub dir": "Foto/sub dir",
		"a:b/c?":       "a_b/c_",
		`win\path`:     "win/path",
	} {
		if got, ok := cleanRelDir(in); !ok || got != want {
			t.Errorf("%q -> %q %v, mau %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "/abs", "../luar", "a/../b", "a//b", "x/NUL", "COM1/y"} {
		if got, ok := cleanRelDir(bad); ok {
			t.Errorf("%q harus ditolak, dapat %q", bad, got)
		}
	}
}
