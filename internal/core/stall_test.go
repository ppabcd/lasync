package core

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"lansync/internal/stall"
)

func TestStalledUploadIsGivenUpQuickly(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-block // like a pulled cable: nothing is read any more
	}))
	defer srv.Close()
	defer close(block)

	t0 := time.Now()
	body := bytes.NewReader(make([]byte, 256<<20)) // larger than any socket buffer
	_, err := callJSON(srv.Client(), apiCall{method: "PUT", url: srv.URL, body: body, timeout: chunkTimeout, stall: true}, nil)
	if err == nil {
		t.Fatal("a stalled upload must fail")
	}
	// The stall check (stall.After without progress) must end it well before the request
	// timeout. Not tighter: on Windows the loopback buffers take a few seconds to fill
	// before progress stops at all.
	if took := time.Since(t0); took > chunkTimeout-5*time.Second {
		t.Fatalf("took %v: the stall check (%v) did not end it before the %v timeout", took, stall.After, chunkTimeout)
	}
}
