package netlink

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"lansync/internal/appdir"
)

// psLinks: physical adapters that are Up + speed + power-saving options (uses RegistryKeyword,
// so it does not depend on the Windows language / driver brand).
const psLinks = `
$ErrorActionPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.Encoding]::UTF8
$kw = @('*EEE','EnableGreenEthernet','PowerSavingMode')
$r = @(Get-NetAdapter -Physical | Where-Object Status -eq 'Up' | ForEach-Object {
  $a = $_
  [pscustomobject]@{
    Name  = $a.Name
    Desc  = $a.InterfaceDescription
    Speed = [int64]$a.ReceiveLinkSpeed
    Media = [string]$a.PhysicalMediaType
    IPv4  = @(Get-NetIPAddress -InterfaceIndex $a.ifIndex -AddressFamily IPv4 | ForEach-Object { $_.IPAddress })
    Power = @(Get-NetAdapterAdvancedProperty -Name $a.Name -RegistryKeyword $kw | ForEach-Object {
      [pscustomobject]@{ Keyword = $_.RegistryKeyword; Name = $_.DisplayName; Value = $_.DisplayValue; Raw = [string]($_.RegistryValue -join ',') }
    })
  }
})
ConvertTo-Json -InputObject $r -Depth 5 -Compress
`

type psAdapter struct {
	Name  string
	Desc  string
	Speed int64
	Media string
	IPv4  json.RawMessage
	Power json.RawMessage
}

// listOf: ConvertTo-Json in PowerShell 5 sometimes writes a single element as an object, not an array.
func listOf[T any](raw json.RawMessage) []T {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if raw[0] == '[' {
		var v []T
		json.Unmarshal(raw, &v)
		return v
	}
	var one T
	if json.Unmarshal(raw, &one) == nil {
		return []T{one}
	}
	return nil
}

// Links (Windows): physical adapters that are Up, their speed, and power-saving options.
func Links() ([]LinkInfo, error) {
	out, err := runPS(psLinks)
	if err != nil {
		return nil, fmt.Errorf("powershell: %v", err)
	}
	var links []LinkInfo
	for _, a := range listOf[psAdapter](out) {
		l := LinkInfo{
			Iface:     a.Name,
			Desc:      a.Desc,
			IPv4:      listOf[string](a.IPv4),
			Wired:     strings.Contains(a.Media, "802.3"),
			SpeedMbps: a.Speed / 1_000_000,
		}
		for _, p := range listOf[PowerSetting](a.Power) {
			p.Enabled = p.Raw == "1"
			l.PowerSave = append(l.PowerSave, p)
		}
		addHint(&l)
		links = append(links, l)
	}
	return links, nil
}

type backupEntry struct {
	Adapter string `json:"adapter"`
	Keyword string `json:"keyword"`
	Raw     string `json:"raw"`
}

func backupPath() string { return filepath.Join(appdir.Config(), "powersave-backup.json") }

// legacyBackupPath: the location before it moved into the LaSync folder (%AppData%\lansync).
func legacyBackupPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "lansync", "powersave-backup.json")
}

func loadBackup() []backupEntry {
	var b []backupEntry
	raw, err := os.ReadFile(backupPath())
	if err != nil {
		raw, err = os.ReadFile(legacyBackupPath())
	}
	if err == nil {
		json.Unmarshal(raw, &b)
	}
	return b
}

// fixPowerSaving: turn off EEE/Green/Power Saving on wired adapters. Original values are saved
// first (an older backup is not overwritten, so restore always returns to the original state).
func FixPowerSaving(w io.Writer) error {
	links, err := Links()
	if err != nil {
		return err
	}
	backup := loadBackup()
	var script strings.Builder
	var adapters []string
	for _, l := range links {
		if !l.Wired {
			continue
		}
		for _, p := range l.PowerSave {
			if !p.Enabled {
				continue
			}
			fmt.Fprintf(w, "turning off %-28s on %s\n", p.Name, l.Iface)
			if !slices.ContainsFunc(backup, func(b backupEntry) bool { return b.Adapter == l.Iface && b.Keyword == p.Keyword }) {
				backup = append(backup, backupEntry{Adapter: l.Iface, Keyword: p.Keyword, Raw: p.Raw})
			}
			fmt.Fprintf(&script, "Set-NetAdapterAdvancedProperty -Name %s -RegistryKeyword %s -RegistryValue 0 -NoRestart\n",
				psQuote(l.Iface), psQuote(p.Keyword))
			if !slices.Contains(adapters, l.Iface) {
				adapters = append(adapters, l.Iface)
			}
		}
	}
	if len(adapters) == 0 {
		fmt.Fprintln(w, "no power-saving feature is on for wired adapters (or no cable is connected)")
		return nil
	}

	os.MkdirAll(filepath.Dir(backupPath()), 0o755)
	raw, _ := json.MarshalIndent(backup, "", "  ")
	if err := os.WriteFile(backupPath(), raw, 0o644); err != nil {
		return fmt.Errorf("save backup: %w", err)
	}
	for _, a := range adapters {
		fmt.Fprintf(&script, "Restart-NetAdapter -Name %s\n", psQuote(a))
	}

	fmt.Fprintln(w, "requesting Administrator permission (UAC dialog)... the adapter will reset for ~5 seconds")
	if err := runElevated(script.String()); err != nil {
		return err
	}
	time.Sleep(8 * time.Second)
	fmt.Fprintln(w, "current state:")
	if links, err := Links(); err == nil {
		PrintLinks(w, links)
	}
	fmt.Fprintln(w, "original values backed up to:", backupPath(), "(restore with: lansync restore-eee)")
	return nil
}

// RestorePowerSaving: turn power saving back on for wired adapters.
// Uses the original values from the backup if present; otherwise (e.g. it was turned off outside
// LaSync), uses 1 = the Realtek/Intel driver default for *EEE, Green, PowerSaving.
func RestorePowerSaving(w io.Writer) error {
	backup := loadBackup()
	links, err := Links()
	if err != nil {
		return err
	}
	var script strings.Builder
	var adapters []string
	add := func(adapter, keyword, raw string) {
		fmt.Fprintf(w, "turning on %s on %s → %s\n", keyword, adapter, raw)
		fmt.Fprintf(&script, "Set-NetAdapterAdvancedProperty -Name %s -RegistryKeyword %s -RegistryValue %s -NoRestart\n",
			psQuote(adapter), psQuote(keyword), psQuote(raw))
		if !slices.Contains(adapters, adapter) {
			adapters = append(adapters, adapter)
		}
	}
	for _, l := range links {
		if !l.Wired {
			continue
		}
		for _, p := range l.PowerSave {
			if p.Enabled {
				continue
			}
			raw := "1"
			if i := slices.IndexFunc(backup, func(b backupEntry) bool { return b.Adapter == l.Iface && b.Keyword == p.Keyword }); i >= 0 {
				raw = backup[i].Raw
			}
			add(l.Iface, p.Keyword, raw)
		}
	}
	if len(adapters) == 0 {
		fmt.Fprintln(w, "power saving is already on for wired adapters (or there is no wired adapter)")
		return nil
	}
	for _, a := range adapters {
		fmt.Fprintf(&script, "Restart-NetAdapter -Name %s\n", psQuote(a))
	}
	fmt.Fprintln(w, "requesting Administrator permission (UAC dialog)... the adapter will reset for ~5 seconds")
	if err := runElevated(script.String()); err != nil {
		return err
	}
	os.Remove(backupPath())
	os.Remove(legacyBackupPath())
	time.Sleep(8 * time.Second)
	fmt.Fprintln(w, "done, wired power saving is back on")
	return nil
}

func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// encodePS: -EncodedCommand needs UTF-16LE base64; avoids quoting problems.
func encodePS(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[i*2:], c)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func runPS(script string) ([]byte, error) {
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encodePS(script))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// runElevated: run a script as Administrator via UAC (-Verb RunAs).
func runElevated(script string) error {
	outer := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$p = Start-Process powershell -Verb RunAs -Wait -PassThru -WindowStyle Hidden -ArgumentList '-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-EncodedCommand','%s'
exit $p.ExitCode`, encodePS("$ErrorActionPreference = 'Stop'\n"+script))
	if _, err := runPS(outer); err != nil {
		return fmt.Errorf("failed / Administrator permission denied: %v", err)
	}
	return nil
}
