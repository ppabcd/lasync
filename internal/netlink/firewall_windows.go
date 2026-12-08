package netlink

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const firewallRule = "LaSync"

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

// FirewallStatus: whether Windows Firewall blocks this lansync.exe.
// When a new exe first runs, Windows asks; if the dialog is denied/closed,
// Windows creates a BLOCK rule for that path and discovery silently fails.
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
		return FirewallInfo{}, fmt.Errorf("read firewall status: %v", err)
	}
	// Block rules win over Allow in Windows Firewall.
	return FirewallInfo{Supported: true, Blocked: r.Block > 0, Allowed: r.Allow > 0 && r.Block == 0, Program: exe}, nil
}

// FixFirewall: remove Block rules for this exe, then allow the lansync ports only from
// the local subnet (including direct cable 169.254.x). Asks for Administrator (UAC).
func FixFirewall(w io.Writer, ports Ports) error {
	exe, err := exePath()
	if err != nil {
		return err
	}
	p := psQuote(exe)
	script := fmt.Sprintf(`$p = %s
Get-NetFirewallApplicationFilter | Where-Object { $_.Program -ieq $p } | Get-NetFirewallRule | Where-Object { $_.Action -eq 'Block' } | Remove-NetFirewallRule
Get-NetFirewallRule -DisplayName %s -ErrorAction SilentlyContinue | Remove-NetFirewallRule
Get-NetFirewallRule -DisplayName 'Oper (lansync)' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName %s -Direction Inbound -Action Allow -Program $p -Protocol UDP -LocalPort %d -RemoteAddress LocalSubnet -Profile Any | Out-Null
New-NetFirewallRule -DisplayName %s -Direction Inbound -Action Allow -Program $p -Protocol TCP -LocalPort %d -RemoteAddress LocalSubnet -Profile Any | Out-Null`,
		p, psQuote(firewallRule), psQuote(firewallRule), ports.UDP, psQuote(firewallRule), ports.TCP)
	fmt.Fprintf(w, "Allowing %s in Windows Firewall (local network only, ports %d/udp and %d/tcp)…\n",
		exe, ports.UDP, ports.TCP)
	if err := runElevated(script); err != nil {
		return err
	}
	fmt.Fprintln(w, "✅ Firewall allowed.")
	return nil
}
