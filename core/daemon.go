// Package core: discovery, pemilihan jalur, transfer file, dan diagnosa link.
// Dipakai oleh CLI (cmd/lansync), aplikasi Windows (app/windows) dan, lewat API
// lokal, aplikasi Mac (app/mac).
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
)

const (
	AppTag        = "lansync/2"
	DiscoveryPort = 47100             // UDP broadcast
	TransferPort  = 47101             // HTTP antar device
	ControlAddr   = "127.0.0.1:47102" // API lokal untuk CLI / UI
	chunkSize     = 8 << 20           // 8 MiB per request
)

type Daemon struct {
	me      Announce
	peers   *PeerTable
	uploads *UploadStore
	jobs    *JobTable
	sync    *syncMgr
	speed   *speedTable
}

// DefaultConfigDir: ~/Library/Application Support/Oper (Mac), %AppData%\Oper (Windows).
func DefaultConfigDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "Oper")
}

// deviceID: ID tetap per komputer, supaya pasangan folder sync tetap dikenali setelah restart.
func deviceID(configDir string) string {
	p := filepath.Join(configDir, "device-id")
	if b, err := os.ReadFile(p); err == nil {
		if id := strings.TrimSpace(string(b)); len(id) == 16 && strings.Trim(id, "0123456789abcdef") == "" {
			return id
		}
	}
	id := randomID()
	if err := writeFileAtomic(p, []byte(id+"\n")); err != nil {
		log.Printf("⚠️  simpan device-id: %v", err)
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

func New(recvDir string) (*Daemon, error) { return NewAt(recvDir, DefaultConfigDir()) }

// NewAt: seperti New, dengan folder konfigurasi sendiri (dipakai test).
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
	return d, nil
}

// SetName: nama device yang terlihat di perangkat lain (bawaan: hostname).
func (d *Daemon) SetName(name string) {
	if name = strings.TrimSpace(name); name != "" {
		d.me.Name = name
	}
}

// SetSyncRoot: lokasi folder sync yang diterima (bawaan ~/Oper).
func (d *Daemon) SetSyncRoot(dir string) { d.sync.root = dir }

// SetAutoAccept: undangan sync dari device ini (ID atau nama; "*" = semua) langsung
// diterima ke SyncRoot. Untuk server tanpa layar. Hati-hati: device di LAN bisa
// memalsukan nama, jadi pakai ID kalau jaringannya tidak sepenuhnya dipercaya.
func (d *Daemon) SetAutoAccept(devices []string) { d.sync.autoAccept = devices }

// ErrAlreadyRunning: port lansync sudah dipakai (daemon lain sedang jalan).
var ErrAlreadyRunning = errors.New("lansync lain sudah jalan di komputer ini")

// Run menjalankan discovery, penerima file, dan API lokal sampai ctx selesai.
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

	log.Printf("🔎 %s (%s) siap. File masuk disimpan di %s", d.me.Name, d.me.OS, d.uploads.dir)
	for _, l := range localAddrs() {
		log.Printf("   jalur lokal: %-8s %s", l.Iface, l.IP)
	}

	peerSrv := &http.Server{Handler: d.peerHandler()}
	ctlSrv := &http.Server{Handler: d.ControlHandler()}
	go d.announceLoop(ctx)
	go d.sync.run(ctx)
	go d.listenLoop(udp)
	go ctlSrv.Serve(ctlLn)
	go peerSrv.Serve(peerLn)

	<-ctx.Done()
	udp.Close()
	sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ctlSrv.Shutdown(sctx)
	peerSrv.Shutdown(sctx)
	return nil
}

func (d *Daemon) Me() Announce         { return d.me }
func (d *Daemon) RecvDir() string      { return d.uploads.dir }
func (d *Daemon) Peers() []Peer        { return d.peers.list() }
func (d *Daemon) Received() []Received { return d.uploads.received() }
func (d *Daemon) Incoming() []Incoming { return d.uploads.incoming() }

// Send mulai mengirim file ke peer (ID, nama, atau awalan nama) di background.
func (d *Daemon) Send(peerQuery, file string) (Job, error) {
	peer, ok := d.peers.find(peerQuery)
	if !ok {
		return Job{}, fmt.Errorf("device '%s' tidak ditemukan / offline", peerQuery)
	}
	if !filepath.IsAbs(file) {
		return Job{}, errors.New("path file harus absolut")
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
			return Job{}, errors.New("folder kosong")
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

// Jobs: semua pengiriman, terbaru dulu.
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

// AddFolder: sync folder lokal dengan device (ID/nama); device itu menerima undangan.
func (d *Daemon) AddFolder(path, peer string) (FolderStatus, error) { return d.sync.create(path, peer) }

// AcceptInvite: path kosong = ~/Oper/<nama folder>.
func (d *Daemon) AcceptInvite(folderID, path string) (FolderStatus, error) {
	return d.sync.accept(folderID, path)
}
func (d *Daemon) DeclineInvite(folderID string)      { d.sync.decline(folderID) }
func (d *Daemon) RemoveFolder(folderID string) error { return d.sync.remove(folderID) }
