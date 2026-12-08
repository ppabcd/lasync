package netlink

import "syscall"

// BindToIface (macOS): IP_BOUND_IF forces packets out through a specific interface.
func BindToIface(index int) func(network, address string, c syscall.RawConn) error {
	if index <= 0 {
		return nil
	}
	return func(network, address string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			serr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_BOUND_IF, index)
		})
		if err != nil {
			return err
		}
		return serr
	}
}
