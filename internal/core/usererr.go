package core

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"syscall"
)

// Error kinds the apps translate into their own words; Error keeps the technical detail.
const (
	errKindOffline     = "offline"      // the connection dropped or no path answers
	errKindFirewall    = "firewall"     // visible, but its port cannot be reached
	errKindNotPaired   = "not_paired"   // the devices are not connected (paired)
	errKindCertChanged = "cert_changed" // the device's certificate changed
)

var (
	errNoPath     = errors.New("no path is responding")
	errNoProgress = errors.New("no progress")
	errFirewalled = errors.New("visible but not reachable")
)

// errKind classifies an error for the apps; "" when they should show the message as is.
func errKind(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errFpMismatch):
		return errKindCertChanged
	case errors.Is(err, errNotPaired):
		return errKindNotPaired
	case errors.Is(err, errFirewalled):
		return errKindFirewall
	case isNetErr(err):
		return errKindOffline
	}
	return ""
}

// isNetErr: the error comes from the network (cable pulled, WiFi gone, timeout), not from
// what was sent; trying again on another path or later may work.
func isNetErr(err error) bool {
	var ne net.Error
	var ue *url.Error
	return errors.Is(err, errNoPath) || errors.Is(err, errNoProgress) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) ||
		errors.As(err, &ne) || errors.As(err, &ue)
}
