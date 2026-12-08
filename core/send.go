package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	reprobeEvery = 5 * time.Second  // re-probe paths during a send (e.g. a cable just plugged in)
	giveUpAfter  = 60 * time.Second // give up if there is no progress for this long
	chunkTimeout = 20 * time.Second // 8 MiB must finish within this even over the slowest path
)

// doneTimeout: the receiver re-reads the whole file to check the hash (assume >= 100 MB/s).
func doneTimeout(size int64) time.Duration {
	return 30*time.Second + time.Duration(size/(100<<20))*time.Second
}

// sender picks and switches paths during one send.
type sender struct {
	d        *Daemon
	peer     Peer
	via      string
	lastVia  string // last path used (for logging)
	probedAt time.Time
}

func (s *sender) base() (string, error) {
	if s.via != "" && time.Since(s.probedAt) < reprobeEvery {
		return s.url(), nil
	}
	if p, ok := s.d.peers.get(s.peer.ID); ok {
		s.peer = p // latest addresses from discovery
	}
	res := s.d.probe(s.peer)
	s.probedAt = time.Now()
	if len(res) == 0 {
		s.via = ""
		return "", errNoPath
	}

	next, why := nextPath(s.via, res)
	switch {
	case why == pathLost:
		log.Printf("🔀 path %s lost, switching to %s (%v)", s.via, next.IP, next.RTT.Round(time.Microsecond))
	case why == pathFirst && next.IP != s.lastVia: // do not log again when returning to the same path
		log.Printf("➡️  using path %s to %s (%v)", next.IP, s.peer.Name, next.RTT.Round(time.Microsecond))
	case why == pathUpgrade:
		log.Printf("🔀 cable available, switching %s → %s", s.via, next.IP)
	}
	s.via = next.IP
	if why != pathKept {
		s.lastVia = next.IP
	}
	return s.url(), nil
}

type pathChange int

const (
	pathKept    pathChange = iota // the current path still answers
	pathFirst                     // no path was chosen yet
	pathLost                      // the current path stopped answering
	pathUpgrade                   // a direct cable path appeared
)

// nextPath picks the path for the next request from probe results (best first). While the
// current path answers it is kept, unless a direct cable appears: its ping is no guide while
// our own transfer fills it (a busy cable can ping slower than idle WiFi).
func nextPath(via string, res []pathRTT) (pathRTT, pathChange) {
	best := res[0]
	cur := slices.IndexFunc(res, func(r pathRTT) bool { return r.IP == via })
	switch {
	case via == "":
		return best, pathFirst
	case cur < 0:
		return best, pathLost
	case pathRank(best.IP) < pathRank(via):
		return best, pathUpgrade
	}
	return res[cur], pathKept
}

// pathRank: 0 for a direct cable (link-local 169.254.x.x), 1 for anything else.
func pathRank(ip string) int {
	if strings.HasPrefix(ip, "169.254.") {
		return 0
	}
	return 1
}

func (s *sender) url() string {
	return peerURL(s.via, s.peer.Port)
}

func (s *sender) dropPath() {
	if s.via != "" {
		s.lastVia = s.via
	}
	s.via = ""
}

// call sends a JSON request over the device's pinned client. A short timeout matters: when
// the cable is pulled mid-request we want to move to WiFi quickly, not wait.
func (s *sender) call(rq apiCall, out any) (int, error) {
	if rq.timeout == 0 {
		rq.timeout = chunkTimeout
	}
	return callJSON(s.d.pair.client(s.peer.ID), rq, out)
}

// sendFile: send one file as one job.
func (d *Daemon) sendFile(jobID string, peer Peer, path string) {
	s := &sender{d: d, peer: peer}
	res, err := d.upload(s, &uploadJob{jobID: jobID, start: time.Now()}, path, uploadOpts{})
	if err != nil {
		d.jobs.update(jobID, func(j *Job) { j.Status, j.Error, j.ErrorKind = "failed", err.Error(), errKind(err) })
		log.Printf("❌ sending %s to %s failed: %v", filepath.Base(path), peer.Name, err)
		return
	}
	d.jobs.update(jobID, func(j *Job) { j.Status, j.Saved = "done", res.Saved })
	log.Printf("✅ sent %s to %s", filepath.Base(path), peer.Name)
}

type folderFile struct {
	rel  string // relative to the folder, using "/"
	size int64
}

// listFolder: all regular files in the folder (symlinks & system files are skipped).
func listFolder(root string) ([]folderFile, int64, error) {
	files, _, total, err := listFolderDirs(root)
	return files, total, err
}

// listFolderDirs: like listFolder, plus subfolders that contain no files at all
// (so empty folder structure is recreated on the receiver too).
func listFolderDirs(root string) ([]folderFile, []string, int64, error) {
	var out []folderFile
	var dirs []string
	var total int64
	err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil // unreadable folders are skipped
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

// sendFolder: send a folder's files one by one in a single job; subfolder structure is kept.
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
				j.Status, j.Error = "failed", fmt.Sprintf("%s: %v (%d of %d files already sent)", f.rel, err, i, len(files))
				j.ErrorKind = errKind(err)
			})
			log.Printf("❌ sending folder %s to %s failed at %s: %v", name, peer.Name, f.rel, err)
			return
		}
		uj.doneBefore += f.size
		if res.Folder != "" {
			saved = res.Folder // the receiver reports the final folder on the last file
		}
	}
	d.jobs.update(jobID, func(j *Job) {
		j.Status, j.FilesDone, j.Current, j.Saved, j.Sent = "done", len(files), "", saved, total
	})
	log.Printf("✅ sent folder %s (%d files, %s) to %s", name, len(files), human(total), peer.Name)
}

// uploadJob: progress of one job, which may span several files.
type uploadJob struct {
	jobID      string
	start      time.Time
	doneBefore int64 // bytes of earlier files that already finished
	resumed    int64 // bytes already on the receiver before starting (not counted in speed)
}

// uploadOpts: extra info when the file is part of a folder send.
type uploadOpts struct {
	Dir        string   `json:"dir,omitempty"`
	Batch      string   `json:"batch,omitempty"`
	BatchName  string   `json:"batch_name,omitempty"`
	BatchTotal int      `json:"batch_total,omitempty"`
	BatchIndex int      `json:"batch_index,omitempty"`
	BatchSize  int64    `json:"batch_size,omitempty"`
	EmptyDirs  []string `json:"empty_dirs,omitempty"` // only on the last file
}

// doneResult: the receiver's answer once the file is verified.
type doneResult struct {
	Saved  string `json:"saved"`
	Folder string `json:"folder,omitempty"` // only on the last file of a folder send
}

// upload: send one file (resume, path switching, verification).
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
		return zero, errors.New("not a file")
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
		offset       int64 = -1 // -1: ask the receiver for the position first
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
					// Its announcements arrive (outbound UDP from there works) but inbound TCP to it does not:
					// almost always a firewall on the receiver.
					return zero, fmt.Errorf("%s is %w (port %d). Usually a firewall on %s: "+
						"on Windows press \"Allow\" in LaSync or run `lansync allow-firewall`", peer.Name, errFirewalled, TransferPort, peer.Name)
				}
			}
			return zero, fmt.Errorf("%w for %v", errNoProgress, giveUpAfter)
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
			if code, err := s.call(apiCall{method: "POST", url: base + "/v1/upload", body: bytes.NewReader(body)}, &r); err != nil || !validID(r.ID) {
				if code == 400 {
					return zero, err // rejected (e.g. invalid name / older receiver without folder support)
				}
				log.Printf("⚠️  starting upload via %s failed: %v", s.via, err)
				s.dropPath()
				time.Sleep(500 * time.Millisecond)
				continue
			}
			if opt.Batch != "" && r.Dir == "" {
				return zero, fmt.Errorf("%s does not support folder sends yet; update LaSync there", peer.Name)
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
		if _, err := s.call(apiCall{method: "PUT", url: url, body: bytes.NewReader(buf[:n]), stall: true}, &r); err != nil {
			log.Printf("⚠️  send via %s dropped: %v", s.via, err)
			s.dropPath()
			offset = -1 // ask the receiver again for the actual position
			continue
		}
		if r.Offset > offset {
			lastProgress = time.Now()
		}
		offset = r.Offset
		progress(offset)
	}

	d.jobs.update(jobID, func(j *Job) { j.Status = "verifying" })
	// "done" is safe to repeat (the receiver remembers the result), so if a path drops, retry over another.
	verifyDeadline := time.Now().Add(max(2*time.Minute, 3*doneTimeout(size)))
	for {
		if base, err := s.base(); err == nil {
			var r doneResult
			code, err := s.call(apiCall{method: "POST", url: base + "/v1/upload/" + uploadID + "/done", timeout: doneTimeout(size)}, &r)
			switch {
			case err == nil && code == 200:
				return r, nil
			case err != nil && code != 0:
				return zero, err // e.g. hash mismatch
			}
			if err != nil {
				log.Printf("⚠️  verification via %s not successful yet: %v — retrying", s.via, err)
			}
			s.dropPath()
		}
		if time.Now().After(verifyDeadline) {
			return zero, errors.New("receiver unreachable for verification")
		}
		time.Sleep(time.Second)
	}
}
