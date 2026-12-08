//go:build !windows

package core

import (
	"errors"
	"io"
)

func FirewallStatus() (FirewallInfo, error) { return FirewallInfo{}, nil }

func FixFirewall(io.Writer) error {
	return errors.New("Windows only; on Linux open ports 47100/udp and 47101/tcp (ufw/firewalld)")
}
