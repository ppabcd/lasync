//go:build !windows

package core

import (
	"errors"
	"io"
)

func FirewallStatus() (FirewallInfo, error) { return FirewallInfo{}, nil }

func FixFirewall(io.Writer) error {
	return errors.New("hanya untuk Windows; di Linux buka port 47100/udp dan 47101/tcp (ufw/firewalld)")
}
