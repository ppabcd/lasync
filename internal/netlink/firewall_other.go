//go:build !windows

package netlink

import (
	"errors"
	"io"
)

func FirewallStatus() (FirewallInfo, error) { return FirewallInfo{}, nil }

func FixFirewall(io.Writer, Ports) error {
	return errors.New("Windows only; on Linux open ports 47100/udp and 47101/tcp (ufw/firewalld)")
}
