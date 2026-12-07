package core

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const firewallRule = "Oper (lansync)"

func exePath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p, nil
}

// FirewallStatus: apakah Windows Firewall memblokir lansync.exe ini.
// Saat exe baru pertama jalan, Windows bertanya; kalau dialog ditolak/ditutup,
// Windows membuat aturan BLOCK untuk path itu dan discovery diam-diam gagal.
func FirewallStatus() (FirewallInfo, error) {
	exe, err := exePath()
	if err != nil {
		return FirewallInfo{}, err
	}
	script := fmt.Sprintf(`$ErrorActionPreference='SilentlyContinue'
$p = %s
$rules = Get-NetFirewallApplicationFilter -PolicyStore ActiveStore | Where-Object { $_.Program -ieq $p } | Get-NetFirewallRule | Where-Object { $_.Enabled -eq 'True' -and $_.Direction -eq 'Inbound' }
@{ block = @($rules | Where-Object { $_.Action -eq 'Block' }).Count; allow = @($rules | Where-Object { $_.Action -eq 'Allow' }).Count } | ConvertTo-Json -Compress`, psQuote(exe))
	out, err := runPS(script)
	if err != nil {
		return FirewallInfo{}, err
	}
	var r struct{ Block, Allow int }
	if err := json.Unmarshal(out, &r); err != nil {
		return FirewallInfo{}, fmt.Errorf("baca status firewall: %v", err)
	}
	// Aturan Block menang atas Allow di Windows Firewall.
	return FirewallInfo{Supported: true, Blocked: r.Block > 0, Allowed: r.Allow > 0 && r.Block == 0, Program: exe}, nil
}

// FixFirewall: hapus aturan Block untuk exe ini, lalu izinkan port lansync hanya dari
// subnet lokal (termasuk kabel langsung 169.254.x). Minta izin Administrator (UAC).
func FixFirewall(w io.Writer) error {
	exe, err := exePath()
	if err != nil {
		return err
	}
	p := psQuote(exe)
	script := fmt.Sprintf(`$p = %s
Get-NetFirewallApplicationFilter | Where-Object { $_.Program -ieq $p } | Get-NetFirewallRule | Where-Object { $_.Action -eq 'Block' } | Remove-NetFirewallRule
Get-NetFirewallRule -DisplayName %s -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName %s -Direction Inbound -Action Allow -Program $p -Protocol UDP -LocalPort %d -RemoteAddress LocalSubnet -Profile Any | Out-Null
New-NetFirewallRule -DisplayName %s -Direction Inbound -Action Allow -Program $p -Protocol TCP -LocalPort %d -RemoteAddress LocalSubnet -Profile Any | Out-Null`,
		p, psQuote(firewallRule), psQuote(firewallRule), DiscoveryPort, psQuote(firewallRule), TransferPort)
	fmt.Fprintf(w, "Mengizinkan %s di Windows Firewall (hanya dari jaringan lokal, port %d/udp dan %d/tcp)…\n",
		exe, DiscoveryPort, TransferPort)
	if err := runElevated(script); err != nil {
		return err
	}
	fmt.Fprintln(w, "✅ Firewall diizinkan.")
	return nil
}
