// Package core: discovery, path selection, file transfer, and link diagnostics.
// Used by the CLI (cmd/lansync), the Windows app (app/windows) and, through the local
// API, the Mac app (app/mac).
package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"lansync/internal/appdir"
	"lansync/internal/fsutil"
	"lansync/internal/identity"
	"lansync/internal/netlink"
)

const (
	AppTag        = "lansync/3"       // 3: TLS and pairing; older builds do not see each other
	DiscoveryPort = 47100             // UDP broadcast
	TransferPort  = 47101             // HTTP between devices
	ControlAddr   = "127.0.0.1:47102" // local API for CLI / UI
	chunkSize     = 8 << 20           // 8 MiB per request
)

type Daemon struct {
	me      Announce
	peers   *PeerTable
	uploads *UploadStore
	jobs    *JobTable
	sync    *syncMgr
	speed   *speedTable
	id      *identity.Identity
	pair    *pairMgr
	upd     *updater
}

// Ports are the ports this app listens on, for the firewall rules.
func Ports() netlink.Ports { return appPorts }

var appPorts = netlink.Ports{UDP: DiscoveryPort, TCP: TransferPort}

// deviceID: a stable per-computer ID, so sync folder pairs are still recognized after a restart.
func deviceID(configDir string) string {
	p := filepath.Join(configDir, "device-id")
	if b, err := os.ReadFile(p); err == nil {
		if id := strings.TrimSpace(string(b)); len(id) == 16 && strings.Trim(id, "0123456789abcdef") == "" {
			return id
		}
	}
	id := randomID()
	if err := fsutil.WriteAtomic(p, []byte(id+"\n")); err != nil {
		log.Printf("⚠️  save device-id: %v", err)
	}
	return id
}

// DefaultRecvDir: ~/Downloads/lansync
func DefaultRecvDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, "Downloads", "lansync")
}

func New(recvDir string) (*Daemon, error) { return NewAt(recvDir, appdir.Config()) }

// NewAt: like New, with its own config folder (used by tests).
func NewAt(recvDir, configDir string) (*Daemon, error) {
	host, _ := os.Hostname()
	uploads, err := newUploadStore(recvDir)
	if err != nil {
		return nil, err
	}
	d := &Daemon{
		me: Announce{
			App:  AppTag,
			ID:   deviceID(configDir),
			Name: strings.TrimSuffix(host, ".local"),
			OS:   runtime.GOOS,
			Port: TransferPort,
		},
		peers:   newPeerTable(),
		uploads: uploads,
		jobs:    newJobTable(),
		speed:   newSpeedTable(),
	}
	d.sync = newSyncMgr(d, configDir)
	if d.id, err = identity.Load(configDir, d.me.ID); err != nil {
		return nil, fmt.Errorf("TLS identity: %w", err)
	}
	d.pair = newPairMgr(d, configDir)
	d.upd = newUpdater(d)
	return d, nil
}

// SetName: the device name other devices see (default: hostname).
func (d *Daemon) SetName(name string) {
	if name = strings.TrimSpace(name); name != "" {
		d.me.Name = name
	}
}

// SetSyncRoot: where accepted sync folders go (default ~/LaSync).
func (d *Daemon) SetSyncRoot(dir string) { d.sync.root = dir }

// SetAutoAccept: sync invites from this device (ID or name; "*" = all) are accepted
// straight into SyncRoot. For headless servers. Careful: devices on the LAN can
// spoof names, so use an ID if the network is not fully trusted.
func (d *Daemon) SetAutoAccept(devices []string) { d.sync.autoAccept = devices }

// ErrAlreadyRunning: the lansync port is already in use (another daemon is running).
var ErrAlreadyRunning = errors.New("another lansync is already running on this computer")

// Run runs discovery, the file receiver, and the local API until ctx is done.
func (d *Daemon) Run(ctx context.Context) error {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{Port: DiscoveryPort})
	if err != nil {
		return fmt.Errorf("%w (UDP %d: %v)", ErrAlreadyRunning, DiscoveryPort, err)
	}
	peerLn, err := net.Listen("tcp4", fmt.Sprintf(":%d", TransferPort))
	if err != nil {
		udp.Close()
		return fmt.Errorf("%w (TCP %d: %v)", ErrAlreadyRunning, TransferPort, err)
	}
	ctlLn, err := net.Listen("tcp4", ControlAddr)
	if err != nil {
		udp.Close()
		peerLn.Close()
		return fmt.Errorf("%w (API %s: %v)", ErrAlreadyRunning, ControlAddr, err)
	}

	log.Printf("🔎 %s (%s) ready, LaSync %s. Incoming files are saved to %s", d.me.Name, d.me.OS, Version, d.uploads.dir)
	for _, l := range localAddrs() {
		log.Printf("   local path: %-8s %s", l.Iface, l.IP)
	}

	peerSrv := d.newPeerServer()
	ctlSrv := &http.Server{Handler: d.ControlHandler()}
	go d.announceLoop(ctx)
	go d.sync.run(ctx)
	go d.pair.watchConnections(ctx.Done())
	go d.upd.checkDaily(ctx)
	go d.listenLoop(udp)
	go ctlSrv.Serve(ctlLn)
	go peerSrv.ServeTLS(peerLn, "", "")

	<-ctx.Done()
	udp.Close()
	sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ctlSrv.Shutdown(sctx)
	peerSrv.Shutdown(sctx)
	return nil
}

func (d *Daemon) Me() Announce    { return d.me }
func (d *Daemon) RecvDir() string { return d.uploads.dir }

// Peers are the discovered devices with their connection state.
func (d *Daemon) Peers() []Peer {
	ps := d.peers.list()
	for i := range ps {
		ps[i].Pair, ps[i].Code, ps[i].Always = d.pair.state(ps[i].ID)
	}
	return ps
}

// Pairing lists connect requests waiting for confirmation here.
func (d *Daemon) Pairing() []Pending { return d.pair.list() }

// Connect starts a secure connection to a device and returns the code to compare.
func (d *Daemon) Connect(peerQuery string) (Pending, error) {
	p, ok := d.peers.find(peerQuery)
	if !ok {
		return Pending{}, fmt.Errorf("device %q not found or offline", peerQuery)
	}
	return d.pair.start(p)
}

// ConfirmConnect: the user compared the code; always=false trusts for this session only.
func (d *Daemon) ConfirmConnect(peerQuery string, always bool) error {
	id := d.resolveID(peerQuery)
	return d.pair.confirm(id, always)
}

func (d *Daemon) CancelConnect(peerQuery string) { d.pair.cancel(d.resolveID(peerQuery)) }
func (d *Daemon) Disconnect(peerQuery string)    { d.pair.disconnect(d.resolveID(peerQuery)) }

// resolveID finds a device ID by name or prefix, also for offline or pending-only devices.
func (d *Daemon) resolveID(q string) string {
	if p, ok := d.peers.find(q); ok {
		return p.ID
	}
	for _, p := range d.pair.list() {
		if p.ID == q || strings.EqualFold(p.Name, q) {
			return p.ID
		}
	}
	for _, p := range d.peers.list() {
		if p.ID == q || strings.EqualFold(p.Name, q) {
			return p.ID
		}
	}
	return q
}

func (d *Daemon) newPeerServer() *http.Server {
	return &http.Server{Handler: d.peerHandler(), TLSConfig: d.serverTLS(), ReadHeaderTimeout: 10 * time.Second}
}
func (d *Daemon) Received() []Received { return d.uploads.received() }
func (d *Daemon) Incoming() []Incoming { return d.uploads.incoming() }

// Send starts sending a file to a peer (ID, name, or name prefix) in the background.
func (d *Daemon) Send(peerQuery, file string) (Job, error) {
	peer, ok := d.peers.find(peerQuery)
	if !ok {
		return Job{}, fmt.Errorf("device '%s' not found / offline", peerQuery)
	}
	if !filepath.IsAbs(file) {
		return Job{}, errors.New("file path must be absolute")
	}
	if err := d.pair.ready(peer.ID); err != nil {
		return Job{}, fmt.Errorf("%s: %w", peer.Name, err)
	}
	file = filepath.Clean(file)
	st, err := os.Stat(file)
	if err != nil {
		return Job{}, err
	}
	j := Job{ID: randomID(), File: file, Name: filepath.Base(file), Peer: peer.Name, PeerID: peer.ID,
		Size: st.Size(), Status: "queued", Started: time.Now()}
	if st.IsDir() {
		files, total, err := listFolder(file)
		if err != nil {
			return Job{}, err
		}
		if len(files) == 0 {
			return Job{}, errors.New("folder is empty")
		}
		j.Folder, j.Files, j.Size = true, len(files), total
		d.jobs.add(j)
		go d.sendFolder(j.ID, peer, file, files)
		return j, nil
	}
	d.jobs.add(j)
	go d.sendFile(j.ID, peer, file)
	return j, nil
}

func (d *Daemon) Job(id string) (Job, bool) { return d.jobs.get(id) }

// Jobs: all sends, newest first.
func (d *Daemon) Jobs() []Job {
	js := d.jobs.list()
	slices.SortFunc(js, func(a, b Job) int { return b.Started.Compare(a.Started) })
	return js
}

func randomID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- folder sync ----

func (d *Daemon) Folders() []FolderStatus { return d.sync.statuses() }
func (d *Daemon) Invites() []Invite       { return d.sync.inviteList() }

// AddFolder: sync a local folder with a device (ID/name); that device receives an invite.
func (d *Daemon) AddFolder(path, peer string) (FolderStatus, error) { return d.sync.create(path, peer) }

// AcceptInvite: empty path = ~/LaSync/<folder name>.
func (d *Daemon) AcceptInvite(folderID, path string) (FolderStatus, error) {
	return d.sync.accept(folderID, path)
}
func (d *Daemon) DeclineInvite(folderID string)      { d.sync.decline(folderID) }
func (d *Daemon) RemoveFolder(folderID string) error { return d.sync.remove(folderID) }
