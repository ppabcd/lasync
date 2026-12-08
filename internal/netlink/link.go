// Package netlink reports and fixes the network links: cable speed and power saving,
// Windows Firewall permission, and binding a socket to one interface.
package netlink

import (
	"fmt"
	"io"
	"strings"
)

// Ports are the ports LaSync listens on, for the firewall rules.
type Ports struct{ UDP, TCP int }

// LinkInfo: state of one network interface, for diagnosing "why is the cable slow".
type LinkInfo struct {
	Iface     string         `json:"iface"`
	Desc      string         `json:"desc,omitempty"`
	IPv4      []string       `json:"ipv4"`
	Wired     bool           `json:"wired"`
	SpeedMbps int64          `json:"speed_mbps"` // 0 = unknown
	PowerSave []PowerSetting `json:"power_save,omitempty"`
	Hint      string         `json:"hint,omitempty"`
}

// PowerSetting: one adapter power-saving option (Windows), e.g. *EEE.
type PowerSetting struct {
	Keyword string `json:"keyword"` // RegistryKeyword, same in every Windows language
	Name    string `json:"name"`
	Value   string `json:"value"`
	Raw     string `json:"raw"` // RegistryValue, for restore
	Enabled bool   `json:"enabled"`
}

// powerKeywords: power-saving options known to make wired links slow/drop.
var powerKeywords = []string{"*EEE", "EnableGreenEthernet", "PowerSavingMode"}

func addHint(l *LinkInfo) {
	if !l.Wired || l.SpeedMbps <= 0 || l.SpeedMbps >= 1000 {
		return
	}
	for _, p := range l.PowerSave {
		if p.Enabled {
			l.Hint = fmt.Sprintf("cable only at %d Mbps and power saving is on → run `lansync fix-eee` (needs Administrator)", l.SpeedMbps)
			return
		}
	}
	l.Hint = fmt.Sprintf("cable only at %d Mbps → check the plug/cable, or the adapter on the other side", l.SpeedMbps)
}

// PrintLinks: text output for the CLI.
func PrintLinks(w io.Writer, links []LinkInfo) {
	for _, l := range links {
		kind := "wifi/other"
		if l.Wired {
			kind = "wired"
		}
		speed := "?"
		if l.SpeedMbps > 0 {
			speed = fmt.Sprintf("%d Mbps", l.SpeedMbps)
		}
		fmt.Fprintf(w, "%-10s %-9s %-10s %s\n", l.Iface, kind, speed, strings.Join(l.IPv4, ", "))
		for _, p := range l.PowerSave {
			fmt.Fprintf(w, "           %-28s %s\n", p.Name, p.Value)
		}
		if l.Hint != "" {
			fmt.Fprintf(w, "           ⚠️  %s\n", l.Hint)
		}
	}
}

// FirewallInfo: Windows Firewall status for lansync.exe (Supported=false on other OSes).
type FirewallInfo struct {
	Supported bool   `json:"supported"`
	Blocked   bool   `json:"blocked"`
	Allowed   bool   `json:"allowed"`
	Program   string `json:"program,omitempty"`
}
