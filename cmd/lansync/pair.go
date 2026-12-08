package main

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"lansync/internal/core"
)

type connectOpts struct {
	device  string
	code    string // non-interactive: confirm only when the device shows this code
	session bool   // trust for this session only
}

func parseConnect(args []string) (connectOpts, error) {
	var o connectOpts
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--session":
			o.session = true
		case a == "--code" && i+1 < len(args):
			i++
			o.code = args[i]
		case o.device == "" && !strings.HasPrefix(a, "-"):
			o.device = a
		default:
			return o, fmt.Errorf("unknown argument %q", a)
		}
	}
	if o.device == "" {
		return o, errors.New("usage: lansync connect <device> [--session] [--code 123456]")
	}
	return o, nil
}

// cmdConnect starts (or answers) a connect request, lets the user compare the code,
// confirms it and waits until the other device accepted too.
func cmdConnect(args []string) error {
	o, err := parseConnect(args)
	if err != nil {
		return err
	}
	pd, err := pendingFor(o.device)
	if err != nil {
		return err
	}
	if err := confirmCode(pd, o.code); err != nil {
		api("POST", "/api/pair/"+url.PathEscape(pd.ID)+"/cancel", nil, nil)
		return err
	}
	if err := api("POST", "/api/pair/"+url.PathEscape(pd.ID)+"/confirm", map[string]bool{"always": !o.session}, nil); err != nil {
		return err
	}
	return waitPaired(pd)
}

// pendingFor returns the request from the device when it asked first, otherwise starts one.
func pendingFor(device string) (core.Pending, error) {
	var s core.State
	if err := api("GET", "/api/state", nil, &s); err != nil {
		return core.Pending{}, err
	}
	for _, p := range s.Pairing {
		if p.ID == device || strings.EqualFold(p.Name, device) {
			return p, nil
		}
	}
	var pd core.Pending
	err := api("POST", "/api/pair", map[string]string{"peer": device}, &pd)
	return pd, err
}

func confirmCode(pd core.Pending, given string) error {
	fmt.Printf("🔐 code for %s: %s %s\n", pd.Name, pd.Code[:3], pd.Code[3:])
	if given != "" {
		if strings.ReplaceAll(given, " ", "") != pd.Code {
			return errors.New("the codes differ: connection refused (someone may be in between)")
		}
		return nil
	}
	if !isTTY() {
		return errors.New("no terminal to confirm on: pass --code with the code the other device shows")
	}
	fmt.Printf("Does %s show the same code? [y/N] ", pd.Name)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if !strings.EqualFold(strings.TrimSpace(line), "y") {
		return errors.New("not confirmed: connection cancelled")
	}
	return nil
}

func waitPaired(pd core.Pending) error {
	fmt.Printf("Waiting for %s to accept…\n", pd.Name)
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		if st := peerPairState(pd.ID); st == "paired" {
			fmt.Printf("✅ connected to %s\n", pd.Name)
			return nil
		} else if st == "mismatch" || st == "" {
			return fmt.Errorf("connection to %s failed (%s)", pd.Name, pairLabel(st))
		}
		time.Sleep(time.Second)
	}
	return errors.New("timed out; it stays accepted here, accept on the other device to finish")
}

func peerPairState(id string) string {
	var peers []core.Peer
	if api("GET", "/api/peers", nil, &peers) != nil {
		return "waiting"
	}
	for _, p := range peers {
		if p.ID == id {
			return p.Pair
		}
	}
	return "waiting"
}

func cmdDisconnect(device string) error {
	if err := api("POST", "/api/pair/"+url.PathEscape(device)+"/forget", nil, nil); err != nil {
		return err
	}
	fmt.Printf("🔌 disconnected from %s; connect again to send\n", device)
	return nil
}

func pairLabel(state string) string {
	switch state {
	case "paired":
		return "connected"
	case "waiting":
		return "waiting for them"
	case "pending":
		return "compare code"
	case "mismatch":
		return "CERTIFICATE CHANGED"
	}
	return "not connected"
}

func printPairing(list []core.Pending) {
	if len(list) == 0 {
		return
	}
	fmt.Println("\nCONNECT REQUESTS (lansync connect <device>)")
	for _, p := range list {
		fmt.Printf("  %-20s code %s %s\n", p.Name, p.Code[:3], p.Code[3:])
	}
}
