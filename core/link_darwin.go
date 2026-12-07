package core

import (
	"errors"
	"io"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var mediaSpeed = regexp.MustCompile(`\((\d+)[Bb]ase`)

// Links (macOS): baca "media:" dari ifconfig, mis. "autoselect (1000baseT <full-duplex>)".
func Links() ([]LinkInfo, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []LinkInfo
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		ips := ipv4sOf(ifc)
		if len(ips) == 0 {
			continue
		}
		b, err := exec.Command("ifconfig", ifc.Name).Output()
		if err != nil {
			continue
		}
		l := LinkInfo{Iface: ifc.Name, IPv4: ips}
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "media:") {
				continue
			}
			l.Desc = strings.TrimSpace(strings.TrimPrefix(line, "media:"))
			if m := mediaSpeed.FindStringSubmatch(line); m != nil {
				l.SpeedMbps, _ = strconv.ParseInt(m[1], 10, 64)
				l.Wired = true
			}
		}
		addHint(&l)
		out = append(out, l)
	}
	return out, nil
}

func ipv4sOf(ifc net.Interface) []string {
	var ips []string
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil {
			ips = append(ips, ipnet.IP.String())
		}
	}
	return ips
}

var errMacNoEEE = errors.New("hanya untuk Windows; di Mac adapter USB pakai driver Apple dan EEE tidak bisa diatur")

// FixPowerSaving / RestorePowerSaving hanya berlaku di Windows.
func FixPowerSaving(io.Writer) error     { return errMacNoEEE }
func RestorePowerSaving(io.Writer) error { return errMacNoEEE }
