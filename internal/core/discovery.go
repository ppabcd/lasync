package core

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"time"

	"lansync/internal/netlink"
)

// Announce is sent via UDP broadcast every 2 seconds.
// Addrs holds ALL our IPv4 addresses (wired, WiFi, ...) because the sender address
// of a broadcast packet cannot be trusted to pick a path.
type Announce struct {
	App   string   `json:"app"`
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	OS    string   `json:"os"`
	Port  int      `json:"port"`
	Addrs []string `json:"addrs"`
}

type localAddr struct {
	Iface     string
	Index     int
	IP        net.IP
	Net       *net.IPNet
	Broadcast net.IP
}

// localAddrs: IPv4 on interfaces that are up AND have link (FlagRunning),
// so unplugged cables do not get broadcasts.
func localAddrs() []localAddr {
	var out []localAddr
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		f := ifc.Flags
		if f&net.FlagUp == 0 || f&net.FlagRunning == 0 ||
			f&net.FlagBroadcast == 0 || f&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipnet.IP.To4()
			if ip4 == nil {
				continue
			}
			mask := ipnet.Mask
			if len(mask) == net.IPv6len {
				mask = mask[12:]
			}
			bc := make(net.IP, 4)
			for i := range 4 {
				bc[i] = ip4[i] | ^mask[i]
			}
			out = append(out, localAddr{
				Iface: ifc.Name, Index: ifc.Index, IP: ip4, Broadcast: bc,
				Net: &net.IPNet{IP: ip4.Mask(mask), Mask: mask},
			})
		}
	}
	return out
}

// ifaceFor: the local interface on the same subnet as ip (e.g. 169.254.x.x -> cable).
func ifaceFor(ip net.IP) (localAddr, bool) {
	for _, a := range localAddrs() {
		if a.Net.Contains(ip) {
			return a, true
		}
	}
	return localAddr{}, false
}

// sendSock: a UDP socket bound to one interface. Without this macOS may
// send the 169.254.255.255 broadcast over WiFi instead of the cable.
func sendSock(a localAddr) (net.PacketConn, error) {
	lc := net.ListenConfig{Control: netlink.BindToIface(a.Index)}
	return lc.ListenPacket(context.Background(), "udp4", net.JoinHostPort(a.IP.String(), "0"))
}

func (d *Daemon) announceLoop(ctx context.Context) {
	failing := map[string]bool{} // so the same error is logged only once
	socks := map[string]net.PacketConn{}
	defer func() {
		for _, c := range socks {
			c.Close()
		}
	}()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		addrs := localAddrs()
		me := d.me
		me.Addrs = make([]string, 0, len(addrs))
		for _, a := range addrs {
			me.Addrs = append(me.Addrs, a.IP.String())
		}
		msg, _ := json.Marshal(me)

		for _, a := range addrs {
			key := a.Iface + " " + a.Broadcast.String()
			sk := a.Iface + " " + a.IP.String()
			conn, err := socks[sk], error(nil)
			if conn == nil {
				if conn, err = sendSock(a); err == nil {
					socks[sk] = conn
				}
			}
			if err == nil {
				if _, err = conn.WriteTo(msg, &net.UDPAddr{IP: a.Broadcast, Port: DiscoveryPort}); err != nil {
					conn.Close() // recreate on the next round (IP may change)
					delete(socks, sk)
				}
			}
			switch {
			case err != nil && !failing[key]:
				log.Printf("⚠️  broadcast %s failed: %v", key, err)
			case err == nil && failing[key]:
				log.Printf("✅ broadcast %s recovered", key)
			}
			failing[key] = err != nil
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (d *Daemon) listenLoop(conn *net.UDPConn) {
	buf := make([]byte, 4096)
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			log.Println("UDP read failed:", err)
			time.Sleep(time.Second)
			continue
		}
		var a Announce
		if json.Unmarshal(buf[:n], &a) != nil || a.App != AppTag || a.ID == d.me.ID {
			continue
		}
		d.peers.update(a)
	}
}
