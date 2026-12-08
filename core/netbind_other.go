//go:build !darwin

package core

import "syscall"

// bindToIface: on Windows/Linux binding to the interface's local IP (LocalAddr) is enough,
// so no extra socket option is needed.
func bindToIface(index int) func(network, address string, c syscall.RawConn) error { return nil }
