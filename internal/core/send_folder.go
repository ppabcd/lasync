package core

import (
	"fmt"
	"io/fs"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Sending: one file or a whole folder as a job.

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
