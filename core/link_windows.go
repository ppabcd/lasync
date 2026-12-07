package core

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
)

// psLinks: adapter fisik yang Up + kecepatan + opsi hemat daya (pakai RegistryKeyword,
// jadi tidak bergantung bahasa Windows / merek driver).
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

// listOf: ConvertTo-Json di PowerShell 5 kadang menulis 1 elemen sebagai objek, bukan array.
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

// Links (Windows): adapter fisik yang Up, kecepatan, dan opsi hemat daya.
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

func backupPath() string { return filepath.Join(DefaultConfigDir(), "powersave-backup.json") }

// legacyBackupPath: lokasi sebelum disatukan ke folder Oper (%AppData%\lansync).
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

// fixPowerSaving: matikan EEE/Green/Power Saving di adapter kabel. Nilai asli disimpan
// dulu (tidak menimpa backup lama, supaya restore selalu ke kondisi awal).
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
			fmt.Fprintf(w, "matikan %-28s di %s\n", p.Name, l.Iface)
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
		fmt.Fprintln(w, "tidak ada fitur hemat daya yang aktif di adapter kabel (atau kabel tidak tersambung)")
		return nil
	}

	os.MkdirAll(filepath.Dir(backupPath()), 0o755)
	raw, _ := json.MarshalIndent(backup, "", "  ")
	if err := os.WriteFile(backupPath(), raw, 0o644); err != nil {
		return fmt.Errorf("simpan backup: %w", err)
	}
	for _, a := range adapters {
		fmt.Fprintf(&script, "Restart-NetAdapter -Name %s\n", psQuote(a))
	}

	fmt.Fprintln(w, "minta izin Administrator (dialog UAC)... adapter akan reset ~5 detik")
	if err := runElevated(script.String()); err != nil {
		return err
	}
	time.Sleep(8 * time.Second)
	fmt.Fprintln(w, "kondisi sekarang:")
	if links, err := Links(); err == nil {
		PrintLinks(w, links)
	}
	fmt.Fprintln(w, "backup nilai asli:", backupPath(), "(kembalikan dengan: lansync restore-eee)")
	return nil
}

// RestorePowerSaving: nyalakan lagi fitur hemat daya di adapter kabel.
// Pakai nilai asli dari backup kalau ada; kalau tidak (mis. dulu dimatikan di luar
// Oper), pakai 1 = nilai bawaan driver Realtek/Intel untuk *EEE, Green, PowerSaving.
func RestorePowerSaving(w io.Writer) error {
	backup := loadBackup()
	links, err := Links()
	if err != nil {
		return err
	}
	var script strings.Builder
	var adapters []string
	add := func(adapter, keyword, raw string) {
		fmt.Fprintf(w, "nyalakan %s di %s → %s\n", keyword, adapter, raw)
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
		fmt.Fprintln(w, "fitur hemat daya di adapter kabel sudah menyala (atau tidak ada adapter kabel)")
		return nil
	}
	for _, a := range adapters {
		fmt.Fprintf(&script, "Restart-NetAdapter -Name %s\n", psQuote(a))
	}
	fmt.Fprintln(w, "minta izin Administrator (dialog UAC)... adapter akan reset ~5 detik")
	if err := runElevated(script.String()); err != nil {
		return err
	}
	os.Remove(backupPath())
	os.Remove(legacyBackupPath())
	time.Sleep(8 * time.Second)
	fmt.Fprintln(w, "selesai, hemat daya kabel menyala lagi")
	return nil
}

func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// encodePS: -EncodedCommand butuh UTF-16LE base64; menghindari masalah tanda kutip.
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

// runElevated: jalankan script sebagai Administrator lewat UAC (-Verb RunAs).
func runElevated(script string) error {
	outer := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$p = Start-Process powershell -Verb RunAs -Wait -PassThru -WindowStyle Hidden -ArgumentList '-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-EncodedCommand','%s'
exit $p.ExitCode`, encodePS("$ErrorActionPreference = 'Stop'\n"+script))
	if _, err := runPS(outer); err != nil {
		return fmt.Errorf("gagal / izin Administrator ditolak: %v", err)
	}
	return nil
}
