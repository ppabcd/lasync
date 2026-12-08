//go:build !darwin

package netlink

import "syscall"

// BindToIface: on Windows/Linux binding to the interface's local IP (LocalAddr) is enough,
// so no extra socket option is needed.
func BindToIface(index int) func(network, address string, c syscall.RawConn) error { return nil }
