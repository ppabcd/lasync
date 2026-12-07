//go:build !darwin

package core

import "syscall"

// bindToIface: di Windows/Linux cukup bind ke IP lokal interface (LocalAddr),
// jadi tidak perlu opsi socket tambahan.
func bindToIface(index int) func(network, address string, c syscall.RawConn) error { return nil }
