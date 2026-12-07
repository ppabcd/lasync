package core

import (
	"fmt"
	"io"
	"strings"
)

// LinkInfo: kondisi satu interface jaringan, untuk diagnosa "kenapa kabel lambat".
type LinkInfo struct {
	Iface     string         `json:"iface"`
	Desc      string         `json:"desc,omitempty"`
	IPv4      []string       `json:"ipv4"`
	Wired     bool           `json:"wired"`
	SpeedMbps int64          `json:"speed_mbps"` // 0 = tidak diketahui
	PowerSave []PowerSetting `json:"power_save,omitempty"`
	Hint      string         `json:"hint,omitempty"`
}

// PowerSetting: satu opsi hemat daya adapter (Windows), mis. *EEE.
type PowerSetting struct {
	Keyword string `json:"keyword"` // RegistryKeyword, sama di semua bahasa Windows
	Name    string `json:"name"`
	Value   string `json:"value"`
	Raw     string `json:"raw"` // RegistryValue, untuk restore
	Enabled bool   `json:"enabled"`
}

// powerKeywords: opsi hemat daya yang diketahui bikin link kabel lambat/putus.
var powerKeywords = []string{"*EEE", "EnableGreenEthernet", "PowerSavingMode"}

func addHint(l *LinkInfo) {
	if !l.Wired || l.SpeedMbps <= 0 || l.SpeedMbps >= 1000 {
		return
	}
	for _, p := range l.PowerSave {
		if p.Enabled {
			l.Hint = fmt.Sprintf("kabel cuma %d Mbps dan fitur hemat daya aktif → jalankan `lansync fix-eee` (minta izin Administrator)", l.SpeedMbps)
			return
		}
	}
	l.Hint = fmt.Sprintf("kabel cuma %d Mbps → cek colokan/kabel, atau adapter di sisi lain", l.SpeedMbps)
}

// PrintLinks: tampilan teks untuk CLI.
func PrintLinks(w io.Writer, links []LinkInfo) {
	for _, l := range links {
		kind := "wifi/lain"
		if l.Wired {
			kind = "kabel"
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

// FirewallInfo: status Windows Firewall untuk lansync.exe (di OS lain Supported=false).
type FirewallInfo struct {
	Supported bool   `json:"supported"`
	Blocked   bool   `json:"blocked"`
	Allowed   bool   `json:"allowed"`
	Program   string `json:"program,omitempty"`
}
