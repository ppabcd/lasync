package core

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSendFolderKeepsStructure(t *testing.T) {
	recv, port := startPeer(t)
	send, _ := startPeer(t)
	trustEachOther(send, recv)
	send.peers.add(Peer{ID: recv.me.ID, Name: "penerima", Port: port, Addrs: []string{"127.0.0.1"}})

	src := filepath.Join(t.TempDir(), "Foto Liburan")
	files := map[string]string{
		"a.txt":           "satu",
		"sub/b.txt":       "dua",
		"sub/inner/c.bin": strings.Repeat("x", 9<<20), // > 1 chunk
		"sub/same.txt":    "same content",
		"other/same.txt":  "same content", // same content & name, different folder: must stay 2 files
		"empty.txt":       "",
		"odd:name?.txt":   "characters Windows forbids",
		".DS_Store":       "abaikan",
		"sub/Thumbs.db":   "abaikan",
	}
	if runtime.GOOS == "windows" {
		// ":" on Windows = alternate data stream; such files cannot be created there
		delete(files, "odd:name?.txt")
		files["odd name.txt"] = "characters Windows forbids"
	}
	for rel, c := range files {
		write(t, src, rel, c)
	}

	os.MkdirAll(filepath.Join(src, "empty", "deeper"), 0o755)
	os.MkdirAll(filepath.Join(src, "sub", "empty too"), 0o755)

	// a folder with the same name already exists on the receiver -> must become "Foto Liburan (1)"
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
			t.Fatalf("saved = %q, want %q", j.Saved, want)
		}
		for _, d := range []string{"empty/deeper", "sub/empty too"} {
			if st, err := os.Stat(filepath.Join(want, filepath.FromSlash(d))); err != nil || !st.IsDir() {
				t.Errorf("empty folder %s was not created", d)
			}
		}
		for rel, c := range files {
			if strings.Contains(rel, ".DS_Store") || strings.Contains(rel, "Thumbs") {
				if _, ok := read(t, want, rel); ok {
					t.Errorf("%s should not have been sent", rel)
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

	// history: one entry per folder, not per file
	hist := recv.Received()
	if len(hist) != 2 || !hist[0].Folder || hist[0].Files != 7 {
		t.Fatalf("history: %+v", hist)
	}
	if left, _ := filepath.Glob(filepath.Join(recv.RecvDir(), ".partial", "batch-*")); len(left) != 0 {
		t.Errorf("leftover batch: %v", left)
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
			t.Errorf("%q -> %q %v, want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "/abs", "../luar", "a/../b", "a//b", "x/NUL", "COM1/y"} {
		if got, ok := cleanRelDir(bad); ok {
			t.Errorf("%q must be rejected, got %q", bad, got)
		}
	}
}
