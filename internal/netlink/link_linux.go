package netlink

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Links (Linux): speed from /sys/class/net/<if>/speed; wireless interfaces have a
// wireless/ subfolder. EEE can be viewed/changed with `ethtool --show-eee/--set-eee`.
func Links() ([]LinkInfo, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []LinkInfo
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagUp == 0 {
			continue
		}
		sys := filepath.Join("/sys/class/net", ifc.Name)
		if _, err := os.Stat(filepath.Join(sys, "device")); err != nil {
			continue // virtual (docker, veth, bridge, tun)
		}
		l := LinkInfo{Iface: ifc.Name}
		if _, err := os.Stat(filepath.Join(sys, "wireless")); err != nil {
			l.Wired = true
		}
		if b, err := os.ReadFile(filepath.Join(sys, "speed")); err == nil {
			if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && n > 0 {
				l.SpeedMbps = n
			}
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				l.IPv4 = append(l.IPv4, ipn.IP.String())
			}
		}
		if l.Wired && l.SpeedMbps > 0 && l.SpeedMbps < 1000 {
			l.Hint = "cable linked below 1 Gbps; check the cable, port, or EEE (ethtool --show-eee " + ifc.Name + ")"
		}
		out = append(out, l)
	}
	return out, nil
}

var errUnsupported = errors.New("Windows only; on Linux use: sudo ethtool --set-eee <iface> eee off")

func FixPowerSaving(io.Writer) error     { return errUnsupported }
func RestorePowerSaving(io.Writer) error { return errUnsupported }
