// lansync: CLI untuk core Oper. Cocok untuk server tanpa layar (Linux/Mac/Windows).
// Jalankan `lansync help` untuk daftar perintah.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"lansync/core"
)

const usage = `lansync — kirim & sync file antar komputer lewat kabel LAN / WiFi

Daemon:
  lansync run [opsi]              jalankan daemon (bawaan bila tanpa perintah)
      --name NAMA                 nama yang terlihat di perangkat lain (bawaan: hostname)
      --recv DIR                  folder file kiriman (bawaan ~/Downloads/lansync)
      --sync-root DIR             lokasi folder sync yang diterima (bawaan ~/Oper)
      --config DIR                folder konfigurasi (bawaan: konfigurasi user/Oper)
      --accept DEV[,DEV]          terima otomatis undangan sync dari device ini
                                  (nama atau ID; "*" = semua — hanya di LAN tepercaya)

Perintah (daemon harus jalan):
  lansync status                  ringkasan: device ini, perangkat, folder sync
  lansync peers                   daftar perangkat yang ketemu
  lansync send <device> <path>... kirim file atau folder (ditunggu sampai selesai)
  lansync speedtest <device> [-t DETIK]
                                  ukur ping, download, upload tiap jalur (kabel, WiFi)
  lansync folders                 daftar folder sync
  lansync sync <dir> <device>     sync folder ini dengan device (device harus menerima)
  lansync invites                 undangan sync yang menunggu
  lansync accept <folder> [dir]   terima undangan (folder = nama atau ID)
  lansync decline <folder>        tolak undangan
  lansync unsync <folder>         berhenti sync (file tidak dihapus)

Jaringan:
  lansync links                   diagnosa interface (kecepatan kabel, hemat daya)
  lansync power-saving on|off     (Windows) nyalakan/matikan EEE, Green Ethernet, Power Saving
                                  di adapter kabel (minta izin Administrator)
  lansync fix-eee | restore-eee   sama dengan power-saving off | on
  lansync allow-firewall          (Windows) izinkan lansync di firewall (jaringan lokal saja)
`

func main() {
	args := os.Args[1:]
	cmd := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}

	need := func(min, max int, form string) {
		if len(args) < min || (max >= 0 && len(args) > max) {
			fmt.Fprintln(os.Stderr, "pakai: lansync "+form)
			os.Exit(2)
		}
	}

	var err error
	switch cmd {
	case "run":
		err = runDaemon(args)
	case "status":
		err = cmdStatus()
	case "peers":
		err = cmdPeers()
	case "send":
		need(2, -1, "send <device> <file|folder>...")
		err = cmdSend(args[0], args[1:])
	case "speedtest":
		err = cmdSpeedTest(args)
	case "folders":
		err = cmdFolders()
	case "sync":
		need(2, 2, "sync <dir> <device>")
		err = cmdSync(args[0], args[1])
	case "invites":
		err = cmdInvites()
	case "accept":
		need(1, 2, "accept <folder> [dir]")
		dir := ""
		if len(args) == 2 {
			dir = args[1]
		}
		err = cmdAccept(args[0], dir)
	case "decline":
		need(1, 1, "decline <folder>")
		err = cmdDecline(args[0])
	case "unsync":
		need(1, 1, "unsync <folder>")
		err = cmdUnsync(args[0])
	case "links":
		err = cmdLinks()
	case "power-saving":
		need(1, 1, "power-saving on|off")
		switch args[0] {
		case "on":
			err = core.RestorePowerSaving(os.Stdout)
		case "off":
			err = core.FixPowerSaving(os.Stdout)
		default:
			err = fmt.Errorf("pakai: lansync power-saving on|off")
		}
	case "fix-eee":
		err = core.FixPowerSaving(os.Stdout)
	case "restore-eee":
		err = core.RestorePowerSaving(os.Stdout)
	case "allow-firewall":
		err = core.FixFirewall(os.Stdout)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "perintah tidak dikenal: %s\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func runDaemon(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	name := fs.String("name", os.Getenv("LANSYNC_NAME"), "")
	recv := fs.String("recv", core.DefaultRecvDir(), "")
	syncRoot := fs.String("sync-root", "", "")
	config := fs.String("config", core.DefaultConfigDir(), "")
	accept := fs.String("accept", "", "")
	fs.Parse(args)

	d, err := core.NewAt(*recv, *config)
	if err != nil {
		return err
	}
	d.SetName(*name)
	if *syncRoot != "" {
		d.SetSyncRoot(*syncRoot)
	}
	if *accept != "" {
		var list []string
		for _, a := range strings.Split(*accept, ",") {
			if a = strings.TrimSpace(a); a != "" {
				list = append(list, a)
			}
		}
		d.SetAutoAccept(list)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return d.Run(ctx)
}
