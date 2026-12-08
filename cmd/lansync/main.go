// lansync is the command line for the LaSync core, also for headless servers (Linux/Mac/Windows).
// Run `lansync help` for the commands.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"lansync/internal/appdir"
	"lansync/internal/core"
	"lansync/internal/netlink"
)

const usage = `lansync — send and sync files between computers over a LAN cable or WiFi

Daemon:
  lansync run [options]           run the daemon (the default without a command)
      --name NAME                 name other devices see (default: hostname)
      --recv DIR                  folder for received files (default ~/Downloads/lansync)
      --sync-root DIR             where accepted sync folders go (default ~/LaSync)
      --config DIR                config folder (default: user config dir/LaSync)
      --accept DEV[,DEV]          auto-accept sync invites from these devices
                                  (name or ID; "*" = all — trusted LANs only)

Connecting (required once per device before anything is sent):
  lansync connect <device> [--session] [--code 123456]
                                  connect securely: both devices show the same 6-digit
                                  code; confirm it on both. --session forgets the device
                                  when it goes away; --code confirms without a prompt
  lansync disconnect <device>     forget the device on both sides

Commands (the daemon must be running):
  lansync status                  summary: this device, devices, connect requests, folders
  lansync peers                   devices found on the network
  lansync send <device> <path>... send files or folders (waits until done)
  lansync speedtest <device> [-t SECONDS]
                                  measure ping, download, upload per path (cable, WiFi)
  lansync folders                 synced folders
  lansync sync <dir> <device>     sync this folder with the device (it has to accept)
  lansync invites                 sync invites waiting here
  lansync accept <folder> [dir]   accept an invite (folder = name or ID)
  lansync decline <folder>        decline an invite
  lansync unsync <folder>         stop syncing (files are kept)

Network:
  lansync links                   interface diagnostics (cable speed, power saving)
  lansync power-saving on|off     (Windows) turn EEE, Green Ethernet, Power Saving on or off
                                  on the cable adapter (asks for Administrator)
  lansync fix-eee | restore-eee   same as power-saving off | on
  lansync allow-firewall          (Windows) allow lansync in the firewall (local network only)

Updates:
  lansync version                 this build's version
  lansync update [--check]        install the newest release from GitHub (verified signature);
                                  --check only reports it. On Linux run it with sudo, then
                                  restart the service
`

func main() {
	args := os.Args[1:]
	cmd := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}

	need := func(min, max int, form string) {
		if len(args) < min || (max >= 0 && len(args) > max) {
			fmt.Fprintln(os.Stderr, "usage: lansync "+form)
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
	case "connect":
		err = cmdConnect(args)
	case "disconnect":
		need(1, 1, "disconnect <device>")
		err = cmdDisconnect(args[0])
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
			err = netlink.RestorePowerSaving(os.Stdout)
		case "off":
			err = netlink.FixPowerSaving(os.Stdout)
		default:
			err = fmt.Errorf("usage: lansync power-saving on|off")
		}
	case "fix-eee":
		err = netlink.FixPowerSaving(os.Stdout)
	case "restore-eee":
		err = netlink.RestorePowerSaving(os.Stdout)
	case "allow-firewall":
		err = netlink.FixFirewall(os.Stdout, core.Ports())
	case "version", "--version":
		fmt.Println("LaSync", core.Version)
	case "update":
		need(0, 1, "update [--check]")
		err = cmdUpdate(len(args) == 1 && args[0] == "--check")
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n%s", cmd, usage)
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
	config := fs.String("config", appdir.Config(), "")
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
