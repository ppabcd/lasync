package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lansync/internal/core"
	"lansync/internal/netlink"
)

// api calls the daemon's local control API.
func api(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://"+core.ControlAddr+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Lansync", "1")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("is the daemon running? start `lansync run` (or its service) first (%v)", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(resp.Body).Decode(&e)
		return fmt.Errorf("%s", e.Error)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func cmdSend(peer string, files []string) error {
	for _, f := range files {
		if err := sendOne(peer, f); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
	}
	return nil
}

func sendOne(peer, file string) error {
	abs, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	var j core.Job
	if err := api("POST", "/api/send", map[string]string{"peer": peer, "file": abs}, &j); err != nil {
		return err
	}
	if j.Folder {
		fmt.Printf("sending folder %s (%d files, %s) → %s\n", filepath.Base(abs), j.Files, human(j.Size), j.Peer)
	} else {
		fmt.Printf("sending %s → %s\n", filepath.Base(abs), j.Peer)
	}
	tty := isTTY()
	for {
		time.Sleep(300 * time.Millisecond)
		if err := api("GET", "/api/jobs/"+j.ID, nil, &j); err != nil {
			return err
		}
		pct := 100.0
		if j.Size > 0 {
			pct = float64(j.Sent) * 100 / float64(j.Size)
		}
		if tty {
			files := ""
			if j.Folder {
				files = fmt.Sprintf("  %d/%d files", j.FilesDone, j.Files)
			}
			fmt.Printf("\r\033[K%-9s %5.1f%%  %s / %s  %6.1f MB/s  via %-15s%s", j.Status, pct,
				human(j.Sent), human(j.Size), j.SpeedMBs, j.Via, files)
		}
		switch j.Status {
		case "done":
			if tty {
				fmt.Println()
			}
			if j.Folder {
				fmt.Printf("✅ folder saved on %s: %s (%d files, %s, %.0f MB/s)\n", j.Peer, j.Saved, j.Files, human(j.Size), j.SpeedMBs)
			} else {
				fmt.Printf("✅ saved on %s: %s (%s, %.0f MB/s)\n", j.Peer, j.Saved, human(j.Size), j.SpeedMBs)
			}
			return nil
		case "failed":
			if tty {
				fmt.Println()
			}
			return fmt.Errorf("%s", j.Error)
		}
	}
}

// isTTY: progress bars only in a terminal, not in logs or cron.
func isTTY() bool {
	fi, err := os.Stdout.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func cmdStatus() error {
	var s core.State
	if err := api("GET", "/api/state", nil, &s); err != nil {
		return err
	}
	fmt.Printf("device   %s (%s, id %s)\n", s.Me.Name, s.Me.OS, s.Me.ID)
	fmt.Printf("address  %s\n", strings.Join(s.Me.Addrs, ", "))
	fmt.Printf("received %s\n\n", s.RecvDir)
	printPeers(s.Peers)
	fmt.Println()
	printPairing(s.Pairing)
	fmt.Println()
	printFolders(s.Folders)
	if len(s.Invites) > 0 {
		fmt.Println()
		printInvites(s.Invites)
	}
	return nil
}

func printPeers(peers []core.Peer) {
	if len(peers) == 0 {
		fmt.Println("devices: none found yet")
		return
	}
	fmt.Println("DEVICES")
	for _, p := range peers {
		state := "online"
		if !p.Online {
			state = "offline"
		}
		fmt.Printf("  %-20s %-8s %-8s %-18s %s\n", p.Name, p.OS, state, pairLabel(p.Pair), strings.Join(p.Addrs, ", "))
	}
}

func printFolders(fs []core.FolderStatus) {
	if len(fs) == 0 {
		fmt.Println("synced folders: none yet (lansync sync <dir> <device>)")
		return
	}
	fmt.Println("SYNCED FOLDERS")
	for _, f := range fs {
		var names []string
		for _, p := range f.Peers {
			n := p.Name
			if !p.Online {
				n += " (offline)"
			}
			names = append(names, n)
		}
		state := f.State
		switch f.State {
		case "syncing":
			state = fmt.Sprintf("syncing %d files, %s/%s", f.NeedFiles, human(f.DoneBytes), human(f.NeedBytes))
		case "error":
			state = "error: " + f.Error
		case "pending":
			state = f.Error
		}
		fmt.Printf("  %-16s %s\n", f.Label, f.Path)
		fmt.Printf("  %-16s id %s · %d files, %s · with %s · %s\n", "", f.ID[:8], f.Files, human(f.Bytes),
			strings.Join(names, ", "), state)
		if f.Skipped > 0 {
			fmt.Printf("  %-16s %d files skipped (name not valid on the other system)\n", "", f.Skipped)
		}
	}
}

func printInvites(inv []core.Invite) {
	fmt.Println("SYNC INVITES (lansync accept <folder> [dir])")
	for _, i := range inv {
		fmt.Printf("  %-16s from %s · id %s\n", i.Label, i.FromName, i.FolderID[:8])
	}
}

func cmdPeers() error {
	var peers []core.Peer
	if err := api("GET", "/api/peers", nil, &peers); err != nil {
		return err
	}
	printPeers(peers)
	return nil
}

func cmdFolders() error {
	var fs []core.FolderStatus
	if err := api("GET", "/api/folders", nil, &fs); err != nil {
		return err
	}
	printFolders(fs)
	return nil
}

func cmdSync(dir, peer string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	var st core.FolderStatus
	if err := api("POST", "/api/folders", map[string]string{"path": abs, "peer": peer}, &st); err != nil {
		return err
	}
	fmt.Printf("📁 %s is ready to sync. Invite sent to %s; syncing starts once it is accepted there.\n", abs, peer)
	return nil
}

func cmdInvites() error {
	var s core.State
	if err := api("GET", "/api/state", nil, &s); err != nil {
		return err
	}
	if len(s.Invites) == 0 {
		fmt.Println("no invites")
		return nil
	}
	printInvites(s.Invites)
	return nil
}

// findID matches a name or an ID (prefix).
func findID(q string, items map[string]string) (string, error) {
	var hits []string
	for id, label := range items {
		if id == q {
			return id, nil
		}
		if strings.EqualFold(label, q) || (len(q) >= 4 && strings.HasPrefix(id, q)) {
			hits = append(hits, id)
		}
	}
	switch len(hits) {
	case 0:
		return "", fmt.Errorf("%q not found", q)
	case 1:
		return hits[0], nil
	}
	return "", fmt.Errorf("%q matches %d folders; use the ID", q, len(hits))
}

func inviteID(q string) (string, error) {
	var s core.State
	if err := api("GET", "/api/state", nil, &s); err != nil {
		return "", err
	}
	m := map[string]string{}
	for _, i := range s.Invites {
		m[i.FolderID] = i.Label
	}
	return findID(q, m)
}

func cmdAccept(q, dir string) error {
	id, err := inviteID(q)
	if err != nil {
		return err
	}
	if dir != "" {
		if dir, err = filepath.Abs(dir); err != nil {
			return err
		}
	}
	var st core.FolderStatus
	if err := api("POST", "/api/invites/"+id+"/accept", map[string]string{"path": dir}, &st); err != nil {
		return err
	}
	fmt.Printf("📁 %q syncs to %s\n", st.Label, st.Path)
	return nil
}

func cmdDecline(q string) error {
	id, err := inviteID(q)
	if err != nil {
		return err
	}
	return api("POST", "/api/invites/"+id+"/decline", nil, nil)
}

func cmdUnsync(q string) error {
	var fs []core.FolderStatus
	if err := api("GET", "/api/folders", nil, &fs); err != nil {
		return err
	}
	m := map[string]string{}
	for _, f := range fs {
		m[f.ID] = f.Label
	}
	id, err := findID(q, m)
	if err != nil {
		return err
	}
	if err := api("POST", "/api/folders/"+id+"/remove", nil, nil); err != nil {
		return err
	}
	fmt.Println("stopped syncing; files on this computer are kept")
	return nil
}

func cmdLinks() error {
	var links []netlink.LinkInfo
	if err := api("GET", "/api/links", nil, &links); err != nil {
		// daemon not running: diagnose directly
		if links, err = netlink.Links(); err != nil {
			return err
		}
	}
	netlink.PrintLinks(os.Stdout, links)
	return nil
}

func human(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func cmdSpeedTest(args []string) error {
	fs := flag.NewFlagSet("speedtest", flag.ExitOnError)
	secs := fs.Float64("t", 3, "seconds per direction, per path (max 10)")
	// flags may come before or after the device name
	var pos []string
	for len(args) > 0 {
		fs.Parse(args)
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	if len(pos) != 1 {
		return fmt.Errorf("usage: lansync speedtest <device> [-t SECONDS]")
	}
	var rep core.SpeedReport
	if err := api("POST", "/api/speedtest", map[string]any{"peer": pos[0], "seconds": *secs}, &rep); err != nil {
		return err
	}
	fmt.Printf("speed test to %s (%.0f seconds per direction)\n", rep.Peer, *secs)
	tty := isTTY()
	last := ""
	for rep.Running {
		time.Sleep(200 * time.Millisecond)
		var all []core.SpeedReport
		if err := api("GET", "/api/speedtest", nil, &all); err != nil {
			return err
		}
		for _, r := range all {
			if r.PeerID == rep.PeerID {
				rep = r
			}
		}
		if tty && rep.Phase != last {
			fmt.Printf("\r\033[K  %s", rep.Phase)
			last = rep.Phase
		}
	}
	if tty {
		fmt.Print("\r\033[K")
	}
	if rep.Error != "" {
		return fmt.Errorf("%s", rep.Error)
	}
	fmt.Printf("\n  %-7s %-16s %-7s %9s %12s %12s\n", "PATH", "ADDRESS", "IFACE", "PING", "DOWNLOAD", "UPLOAD")
	for _, r := range rep.Results {
		kind := map[string]string{"cable": "Cable", "wifi": "WiFi"}[r.Kind]
		if kind == "" {
			kind = "LAN"
		}
		if r.Error != "" {
			fmt.Printf("  %-7s %-16s %-7s  %s\n", kind, r.Addr, r.Iface, r.Error)
			continue
		}
		fmt.Printf("  %-7s %-16s %-7s %6.1f ms %7.1f MB/s %7.1f MB/s   (%s / %s)\n", kind, r.Addr, r.Iface,
			r.PingMs, r.DownMBs, r.UpMBs, mbit(r.DownMBs), mbit(r.UpMBs))
	}
	return nil
}

func mbit(mbs float64) string { return fmt.Sprintf("%.0f Mbps", mbs*8*1.048576) }
