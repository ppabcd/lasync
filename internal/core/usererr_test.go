package core

import (
	"fmt"
	"net/url"
	"syscall"
	"testing"
)

func TestErrKindTellsAppsWhatWentWrong(t *testing.T) {
	cases := map[string]error{
		errKindOffline:     &url.Error{Op: "Put", URL: "https://169.254.1.1", Err: syscall.EPIPE},
		errKindCertChanged: &url.Error{Op: "Get", URL: "https://x", Err: errFpMismatch},
		errKindNotPaired:   fmt.Errorf("Pi: %w", errNotPaired),
		errKindFirewall:    fmt.Errorf("Pi is %w (port 47101)", errFirewalled),
		"":                 fmt.Errorf("400 Bad Request: invalid name"),
	}
	for want, err := range cases {
		if got := errKind(err); got != want {
			t.Errorf("errKind(%v) = %q, want %q", err, got, want)
		}
	}
	if errKind(fmt.Errorf("%w for 1m0s", errNoProgress)) != errKindOffline {
		t.Error("no progress means the connection is gone")
	}
}
