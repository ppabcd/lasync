package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	reprobeEvery = 5 * time.Second  // cek ulang jalur selama kirim (mis. kabel baru dicolok)
	giveUpAfter  = 60 * time.Second // berhenti kalau tidak ada kemajuan selama ini
	switchFactor = 3                // pindah jalur hanya kalau jalur lain >3x lebih cepat (anti bolak-balik)
	chunkTimeout = 20 * time.Second // 8 MiB lewat jalur paling lambat pun harus selesai dalam ini
)

// doneTimeout: penerima membaca ulang seluruh file untuk cek hash (anggap >= 100 MB/s).
func doneTimeout(size int64) time.Duration {
	return 30*time.Second + time.Duration(size/(100<<20))*time.Second
}

type pathRTT struct {
	IP  string
	RTT time.Duration
}

// dialIface: sambungkan TCP lewat interface yang satu subnet dengan tujuan,
// supaya 169.254.x.x pasti lewat kabel.
func dialIface(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		if ip := net.ParseIP(host); ip != nil {
			if la, ok := ifaceFor(ip); ok {
				d.LocalAddr = &net.TCPAddr{IP: la.IP}
				d.Control = bindToIface(la.Index)
			}
		}
	}
	return d.DialContext(ctx, network, addr)
}

var transport = &http.Transport{
	DialContext:         dialIface,
	MaxIdleConnsPerHost: 2,
	IdleConnTimeout:     30 * time.Second,
}

var httpc = &http.Client{Transport: transport} // batas waktu per request lewat context (callT)

// probe: ping semua alamat peer sekaligus, urutkan dari yang tercepat.
// Jawaban harus membawa ID yang sama, supaya tidak salah kirim ke device lain dengan IP sama.
func probe(p Peer) []pathRTT {
	var (
		mu  sync.Mutex
		out []pathRTT
		wg  sync.WaitGroup
	)
	c := &http.Client{Timeout: 800 * time.Millisecond, Transport: transport}
	for _, ip := range p.Addrs {
		wg.Go(func() {
			t0 := time.Now()
			resp, err := c.Get("http://" + net.JoinHostPort(ip, strconv.Itoa(p.Port)) + "/v1/ping")
			if err != nil {
				return
			}
			defer resp.Body.Close()
			var r struct {
				ID string `json:"id"`
			}
			if json.NewDecoder(resp.Body).Decode(&r) != nil || r.ID != p.ID {
				return
			}
			mu.Lock()
			out = append(out, pathRTT{ip, time.Since(t0)})
			mu.Unlock()
		})
	}
	wg.Wait()
	slices.SortFunc(out, func(a, b pathRTT) int { return int(a.RTT - b.RTT) })
	return out
}

// sender memilih dan mengganti jalur selama satu pengiriman.
type sender struct {
	d        *Daemon
	peer     Peer
	via      string
	lastVia  string // jalur terakhir yang pernah dipakai (untuk log)
	probedAt time.Time
}

func (s *sender) base() (string, error) {
	if s.via != "" && time.Since(s.probedAt) < reprobeEvery {
		return s.url(), nil
	}
	if p, ok := s.d.peers.get(s.peer.ID); ok {
		s.peer = p // alamat terbaru dari discovery
	}
	res := probe(s.peer)
	s.probedAt = time.Now()
	if len(res) == 0 {
		s.via = ""
		return "", errors.New("tidak ada jalur yang menjawab")
	}

	best := res[0]
	cur := slices.IndexFunc(res, func(r pathRTT) bool { return r.IP == s.via })
	switch {
	case cur < 0:
		if s.via != "" {
			log.Printf("🔀 jalur %s hilang, pindah ke %s (%v)", s.via, best.IP, best.RTT.Round(time.Microsecond))
		} else if best.IP != s.lastVia { // jangan ulangi log kalau kembali ke jalur yang sama
			log.Printf("➡️  pakai jalur %s ke %s (%v)", best.IP, s.peer.Name, best.RTT.Round(time.Microsecond))
		}
		s.via, s.lastVia = best.IP, best.IP
	case best.IP != s.via && best.RTT*switchFactor < res[cur].RTT:
		log.Printf("🔀 pindah jalur %s → %s (%v vs %v)", s.via, best.IP,
			res[cur].RTT.Round(time.Microsecond), best.RTT.Round(time.Microsecond))
		s.via = best.IP
	}
	return s.url(), nil
}

func (s *sender) url() string {
	return "http://" + net.JoinHostPort(s.via, strconv.Itoa(s.peer.Port))
}

func (s *sender) dropPath() {
	if s.via != "" {
		s.lastVia = s.via
	}
	s.via = ""
}

// call: kirim request, decode JSON. 409 dianggap jawaban sah (berisi offset sebenarnya).
func call(method, url string, body io.Reader, out any) (int, error) {
	return callT(chunkTimeout, method, url, body, out)
}

// callT: seperti call, dengan batas waktu sendiri. Batas pendek penting: kalau kabel
// putus di tengah request, kita mau cepat pindah ke WiFi, bukan menunggu lama.
func callT(timeout time.Duration, method, url string, body io.Reader, out any) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if out != nil {
		json.Unmarshal(raw, out)
	}
	if resp.StatusCode != 200 && resp.StatusCode != http.StatusConflict {
		var e struct {
			Error string `json:"error"`
		}
		json.Unmarshal(raw, &e)
		return resp.StatusCode, fmt.Errorf("%s: %s", resp.Status, e.Error)
	}
	return resp.StatusCode, nil
}

// sendFile: kirim satu file sebagai satu job.
func (d *Daemon) sendFile(jobID string, peer Peer, path string) {
	s := &sender{d: d, peer: peer}
	res, err := d.upload(s, &uploadJob{jobID: jobID, start: time.Now()}, path, uploadOpts{})
	if err != nil {
		d.jobs.update(jobID, func(j *Job) { j.Status, j.Error = "failed", err.Error() })
		log.Printf("❌ kirim %s ke %s gagal: %v", filepath.Base(path), peer.Name, err)
		return
	}
	d.jobs.update(jobID, func(j *Job) { j.Status, j.Saved = "done", res.Saved })
	log.Printf("✅ terkirim %s ke %s", filepath.Base(path), peer.Name)
}

type folderFile struct {
	rel  string // relatif terhadap folder, pakai "/"
	size int64
}

// listFolder: semua file biasa di dalam folder (symlink & file sistem dilewati).
func listFolder(root string) ([]folderFile, int64, error) {
	files, _, total, err := listFolderDirs(root)
	return files, total, err
}

// listFolderDirs: seperti listFolder, plus subfolder yang tidak berisi file sama sekali
// (supaya struktur folder kosong ikut dibuat di penerima).
func listFolderDirs(root string) ([]folderFile, []string, int64, error) {
	var out []folderFile
	var dirs []string
	var total int64
	err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil // folder yang tidak bisa dibaca dilewati
		}
		if p != root && ignoredName(de.Name()) {
			if de.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if de.IsDir() {
			if p != root {
				rel, _ := filepath.Rel(root, p)
				dirs = append(dirs, filepath.ToSlash(rel))
			}
			return nil
		}
		if !de.Type().IsRegular() {
			return nil
		}
		info, err := de.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, folderFile{filepath.ToSlash(rel), info.Size()})
		total += info.Size()
		return nil
	})
	var empty []string
	for _, d := range dirs {
		used := slices.ContainsFunc(out, func(f folderFile) bool { return strings.HasPrefix(f.rel, d+"/") }) ||
			slices.ContainsFunc(dirs, func(o string) bool { return strings.HasPrefix(o, d+"/") })
		if !used {
			empty = append(empty, d)
		}
	}
	if len(empty) > maxEmptyDirs {
		empty = empty[:maxEmptyDirs]
	}
	return out, empty, total, err
}

const maxEmptyDirs = 2000

// sendFolder: kirim isi folder satu per satu dalam satu job; struktur subfolder ikut.
func (d *Daemon) sendFolder(jobID string, peer Peer, root string, files []folderFile) {
	s := &sender{d: d, peer: peer}
	name := filepath.Base(root)
	batch := randomID()
	var total int64
	for _, f := range files {
		total += f.size
	}
	uj := &uploadJob{jobID: jobID, start: time.Now()}
	_, emptyDirs, _, _ := listFolderDirs(root)
	var saved string
	for i, f := range files {
		dir := name
		if k := strings.LastIndex(f.rel, "/"); k >= 0 {
			dir += "/" + f.rel[:k]
		}
		d.jobs.update(jobID, func(j *Job) { j.Current, j.FilesDone = f.rel, i })
		opt := uploadOpts{
			Dir: dir, Batch: batch, BatchName: name, BatchTotal: len(files), BatchIndex: i, BatchSize: total,
		}
		if i == len(files)-1 {
			opt.EmptyDirs = emptyDirs
		}
		res, err := d.upload(s, uj, filepath.Join(root, filepath.FromSlash(f.rel)), opt)
		if err != nil {
			d.jobs.update(jobID, func(j *Job) {
				j.Status, j.Error = "failed", fmt.Sprintf("%s: %v (%d dari %d file sudah terkirim)", f.rel, err, i, len(files))
			})
			log.Printf("❌ kirim folder %s ke %s gagal di %s: %v", name, peer.Name, f.rel, err)
			return
		}
		uj.doneBefore += f.size
		if res.Folder != "" {
			saved = res.Folder // penerima memberi tahu folder akhirnya di file terakhir
		}
	}
	d.jobs.update(jobID, func(j *Job) {
		j.Status, j.FilesDone, j.Current, j.Saved, j.Sent = "done", len(files), "", saved, total
	})
	log.Printf("✅ terkirim folder %s (%d file, %s) ke %s", name, len(files), human(total), peer.Name)
}

// uploadJob: progres satu job yang bisa terdiri dari beberapa file.
type uploadJob struct {
	jobID      string
	start      time.Time
	doneBefore int64 // byte file-file sebelumnya yang sudah selesai
	resumed    int64 // byte yang sudah ada di penerima sebelum mulai (tidak dihitung kecepatan)
}

// uploadOpts: info tambahan saat file bagian dari kiriman folder.
type uploadOpts struct {
	Dir        string   `json:"dir,omitempty"`
	Batch      string   `json:"batch,omitempty"`
	BatchName  string   `json:"batch_name,omitempty"`
	BatchTotal int      `json:"batch_total,omitempty"`
	BatchIndex int      `json:"batch_index,omitempty"`
	BatchSize  int64    `json:"batch_size,omitempty"`
	EmptyDirs  []string `json:"empty_dirs,omitempty"` // hanya di file terakhir
}

// doneResult: jawaban penerima setelah file terverifikasi.
type doneResult struct {
	Saved  string `json:"saved"`
	Folder string `json:"folder,omitempty"` // hanya di file terakhir kiriman folder
}

// upload: kirim satu file (resume, ganti jalur, verifikasi).
func (d *Daemon) upload(s *sender, uj *uploadJob, path string, opt uploadOpts) (doneResult, error) {
	var zero doneResult
	peer := s.peer
	jobID := uj.jobID
	f, err := os.Open(path)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return zero, err
	}
	if st.IsDir() {
		return zero, errors.New("bukan file")
	}
	size := st.Size()

	d.jobs.update(jobID, func(j *Job) {
		j.Status = "hashing"
		if !j.Folder {
			j.Size = size
		}
	})
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return zero, err
	}
	sum := hex.EncodeToString(h.Sum(nil))

	var (
		uploadID     string
		offset       int64 = -1 // -1: tanya posisi ke penerima dulu
		lastProgress       = time.Now()
		buf                = make([]byte, chunkSize)
	)
	progress := func(off int64) {
		sent := uj.doneBefore + off
		el := time.Since(uj.start).Seconds()
		speed := 0.0
		if el > 0 {
			speed = float64(sent-uj.resumed) / el / (1 << 20)
		}
		d.jobs.update(jobID, func(j *Job) { j.Sent, j.SpeedMBs = sent, max(0, speed) })
	}

	for {
		if time.Since(lastProgress) > giveUpAfter {
			if uploadID == "" {
				if p, ok := d.peers.get(peer.ID); ok && p.Online {
					// Pengumumannya sampai (UDP keluar dari sana jalan) tapi TCP masuk ke sana tidak:
					// hampir selalu firewall di penerima.
					return zero, fmt.Errorf("%s terlihat tapi tidak bisa dihubungi (port %d). Biasanya firewall di %s: "+
						"di Windows tekan \"Izinkan\" di Oper atau jalankan `lansync allow-firewall`", peer.Name, TransferPort, peer.Name)
				}
			}
			return zero, fmt.Errorf("tidak ada kemajuan selama %v", giveUpAfter)
		}
		base, err := s.base()
		if err != nil {
			d.jobs.update(jobID, func(j *Job) { j.Status, j.Via = "waiting", "" })
			time.Sleep(time.Second)
			continue
		}
		d.jobs.update(jobID, func(j *Job) { j.Via = s.via })

		if offset < 0 {
			var r struct {
				ID     string `json:"id"`
				Offset int64  `json:"offset"`
				Dir    string `json:"dir"`
			}
			req := map[string]any{"name": filepath.Base(path), "size": size, "sha256": sum, "from": d.me.Name}
			if opt.Batch != "" {
				req["dir"], req["batch"], req["batch_name"] = opt.Dir, opt.Batch, opt.BatchName
				req["batch_total"], req["batch_index"], req["batch_size"] = opt.BatchTotal, opt.BatchIndex, opt.BatchSize
				if len(opt.EmptyDirs) > 0 {
					req["empty_dirs"] = opt.EmptyDirs
				}
			}
			body, _ := json.Marshal(req)
			if code, err := call("POST", base+"/v1/upload", bytes.NewReader(body), &r); err != nil || !validID(r.ID) {
				if code == 400 {
					return zero, err // ditolak (mis. nama tidak valid / penerima versi lama tanpa folder)
				}
				log.Printf("⚠️  mulai upload via %s gagal: %v", s.via, err)
				s.dropPath()
				time.Sleep(500 * time.Millisecond)
				continue
			}
			if opt.Batch != "" && r.Dir == "" {
				return zero, fmt.Errorf("%s belum mendukung kirim folder; perbarui Oper di sana", peer.Name)
			}
			if uploadID == "" {
				uj.resumed += r.Offset
			}
			uploadID, offset = r.ID, r.Offset
			d.jobs.update(jobID, func(j *Job) { j.Status = "sending" })
			progress(offset)
		}

		if offset >= size {
			break
		}
		n, err := f.ReadAt(buf, offset)
		if err != nil && err != io.EOF {
			return zero, err
		}
		var r struct {
			Offset int64 `json:"offset"`
		}
		url := fmt.Sprintf("%s/v1/upload/%s?offset=%d", base, uploadID, offset)
		if _, err := call("PUT", url, bytes.NewReader(buf[:n]), &r); err != nil {
			log.Printf("⚠️  kirim via %s putus: %v", s.via, err)
			s.dropPath()
			offset = -1 // posisi sebenarnya ditanya ulang ke penerima
			continue
		}
		if r.Offset > offset {
			lastProgress = time.Now()
		}
		offset = r.Offset
		progress(offset)
	}

	d.jobs.update(jobID, func(j *Job) { j.Status = "verifying" })
	// "done" aman diulang (penerima ingat hasilnya), jadi kalau jalur putus coba lagi lewat jalur lain.
	verifyDeadline := time.Now().Add(max(2*time.Minute, 3*doneTimeout(size)))
	for {
		if base, err := s.base(); err == nil {
			var r doneResult
			code, err := callT(doneTimeout(size), "POST", base+"/v1/upload/"+uploadID+"/done", nil, &r)
			switch {
			case err == nil && code == 200:
				return r, nil
			case err != nil && code != 0:
				return zero, err // mis. hash tidak cocok
			}
			if err != nil {
				log.Printf("⚠️  verifikasi via %s belum berhasil: %v — coba lagi", s.via, err)
			}
			s.dropPath()
		}
		if time.Now().After(verifyDeadline) {
			return zero, errors.New("penerima tidak bisa dihubungi untuk verifikasi")
		}
		time.Sleep(time.Second)
	}
}
