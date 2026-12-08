package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"
)

// Sending: uploading one file in resumable chunks.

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
