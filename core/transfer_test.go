package core

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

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
	t.Fatal("timed out waiting for job")
	return Job{}
}

func TestSendPicksWorkingPathAndVerifies(t *testing.T) {
	recv, port := startPeer(t)
	send, _ := startPeer(t)
	trustEachOther(send, recv)

	// 20 MB random -> 3 chunks (8+8+4)
	data := make([]byte, 20<<20+123)
	rand.Read(data)
	src := filepath.Join(t.TempDir(), "data.bin")
	os.WriteFile(src, data, 0o644)

	// the first path (127.0.0.2) does not answer, the second one is alive
	peer := Peer{ID: recv.me.ID, Name: "penerima", Port: port, Addrs: []string{"127.0.0.2", "127.0.0.1"}}
	send.peers.add(peer)
	send.jobs.add(Job{ID: "j1"})
	go send.sendFile("j1", peer, src)

	j := waitJob(t, send, "j1")
	if j.Status != "done" {
		t.Fatalf("job failed: %+v", j)
	}
	if j.Via != "127.0.0.1" {
		t.Errorf("path = %q, want 127.0.0.1", j.Via)
	}
	got, err := os.ReadFile(j.Saved)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("file content differs (err=%v, len=%d)", err, len(got))
	}
}

func TestResumeAfterPartialUpload(t *testing.T) {
	recv, port := startPeer(t)
	send, _ := startPeer(t)
	trustEachOther(send, recv)

	data := make([]byte, 10<<20)
	rand.Read(data)
	src := filepath.Join(t.TempDir(), "resume.bin")
	os.WriteFile(src, data, 0o644)
	peer := Peer{ID: recv.me.ID, Name: "penerima", Port: port, Addrs: []string{"127.0.0.1"}}
	send.peers.add(peer)

	// send once to completion to learn the upload id, then simulate a half-finished .part
	send.jobs.add(Job{ID: "a"})
	send.sendFile("a", peer, src)
	first, _ := send.jobs.get("a")
	if first.Status != "done" {
		t.Fatalf("first send failed: %+v", first)
	}

	// resend the same file: new upload; plant a 3 MB .part first -> must resume, not start from 0
	base := peerURL("127.0.0.1", port)
	var r struct {
		ID     string `json:"id"`
		Offset int64  `json:"offset"`
	}
	sum := sha256hex(data)
	body := `{"name":"resume.bin","size":` + strconv.Itoa(len(data)) + `,"sha256":"` + sum + `","from":"` + send.me.Name + `"}`
	if _, err := callJSON(send.pair.client(recv.me.ID), apiCall{method: "POST", url: base + "/v1/upload", body: bytes.NewReader([]byte(body)), timeout: 5 * time.Second}, &r); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(recv.uploads.partPath(r.ID), data[:3<<20], 0o644)

	send.jobs.add(Job{ID: "b"})
	send.sendFile("b", peer, src)
	second, _ := send.jobs.get("b")
	if second.Status != "done" {
		t.Fatalf("resume failed: %+v", second)
	}
	got, _ := os.ReadFile(second.Saved)
	if !bytes.Equal(got, data) {
		t.Fatal("resumed file content differs")
	}
	if second.Saved == first.Saved {
		t.Error("second file overwrote the first")
	}
}

func TestSafeName(t *testing.T) {
	cases := map[string]string{
		"photo.jpg":          "photo.jpg",
		"../../etc/passwd":   "passwd",
		`C:\Users\x\a?b.txt`: "a_b.txt",
		"..":                 "",
		"report:final.docx":  "report_final.docx",
		"name with dot. ":    "name with dot",
	}
	for in, want := range cases {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func sha256hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
