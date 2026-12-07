package core

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// startReceiver: daemon penerima di 127.0.0.1:<port acak>.
func startReceiver(t *testing.T) (*Daemon, int) {
	t.Helper()
	d, err := NewAt(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: d.peerHandler()}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return d, ln.Addr().(*net.TCPAddr).Port
}

func waitJob(t *testing.T, d *Daemon, id string) Job {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		j, _ := d.jobs.get(id)
		if j.Status == "done" || j.Status == "failed" {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timeout menunggu job")
	return Job{}
}

func TestSendPicksWorkingPathAndVerifies(t *testing.T) {
	recv, port := startReceiver(t)
	send, err := NewAt(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// 20 MB acak -> 3 chunk (8+8+4)
	data := make([]byte, 20<<20+123)
	rand.Read(data)
	src := filepath.Join(t.TempDir(), "data.bin")
	os.WriteFile(src, data, 0o644)

	// jalur pertama (127.0.0.2) tidak menjawab, jalur kedua hidup
	peer := Peer{ID: recv.me.ID, Name: "penerima", Port: port, Addrs: []string{"127.0.0.2", "127.0.0.1"}}
	send.peers.add(peer)
	send.jobs.add(Job{ID: "j1"})
	go send.sendFile("j1", peer, src)

	j := waitJob(t, send, "j1")
	if j.Status != "done" {
		t.Fatalf("job gagal: %+v", j)
	}
	if j.Via != "127.0.0.1" {
		t.Errorf("jalur = %q, mau 127.0.0.1", j.Via)
	}
	got, err := os.ReadFile(j.Saved)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("isi file beda (err=%v, len=%d)", err, len(got))
	}
}

func TestResumeAfterPartialUpload(t *testing.T) {
	recv, port := startReceiver(t)
	send, _ := NewAt(t.TempDir(), t.TempDir())

	data := make([]byte, 10<<20)
	rand.Read(data)
	src := filepath.Join(t.TempDir(), "resume.bin")
	os.WriteFile(src, data, 0o644)
	peer := Peer{ID: recv.me.ID, Name: "penerima", Port: port, Addrs: []string{"127.0.0.1"}}
	send.peers.add(peer)

	// kirim sekali sampai selesai untuk tahu id upload, lalu simulasikan .part setengah jadi
	send.jobs.add(Job{ID: "a"})
	send.sendFile("a", peer, src)
	first, _ := send.jobs.get("a")
	if first.Status != "done" {
		t.Fatalf("kirim pertama gagal: %+v", first)
	}

	// kirim ulang file sama: upload baru; tanam .part 3 MB dulu -> harus lanjut, bukan dari 0
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	var r struct {
		ID     string `json:"id"`
		Offset int64  `json:"offset"`
	}
	sum := sha256hex(data)
	body := `{"name":"resume.bin","size":` + strconv.Itoa(len(data)) + `,"sha256":"` + sum + `","from":"` + send.me.Name + `"}`
	if _, err := call("POST", base+"/v1/upload", bytes.NewReader([]byte(body)), &r); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(recv.uploads.partPath(r.ID), data[:3<<20], 0o644)

	send.jobs.add(Job{ID: "b"})
	send.sendFile("b", peer, src)
	second, _ := send.jobs.get("b")
	if second.Status != "done" {
		t.Fatalf("resume gagal: %+v", second)
	}
	got, _ := os.ReadFile(second.Saved)
	if !bytes.Equal(got, data) {
		t.Fatal("isi file hasil resume beda")
	}
	if second.Saved == first.Saved {
		t.Error("file kedua menimpa file pertama")
	}
}

func TestSafeName(t *testing.T) {
	cases := map[string]string{
		"foto.jpg":            "foto.jpg",
		"../../etc/passwd":    "passwd",
		`C:\Users\x\a?b.txt`:  "a_b.txt",
		"..":                  "",
		"laporan:final.docx":  "laporan_final.docx",
		"nama dengan titik. ": "nama dengan titik",
	}
	for in, want := range cases {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, mau %q", in, got, want)
		}
	}
}

func sha256hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
