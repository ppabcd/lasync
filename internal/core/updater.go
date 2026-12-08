package core

// In-app updates: check GitHub once a day, and on request download, verify and install the
// new release (see internal/update). Nothing is installed without the user asking for it.

import (
	"context"
	"errors"
	"log"
	"os"
	"runtime"
	"sync"
	"time"

	"lansync/internal/update"
)

const (
	updateFirstCheck = 30 * time.Second
	updateEvery      = 24 * time.Hour
	updateExitDelay  = 3 * time.Second
)

// UpdateStatus is what the apps show about updates.
type UpdateStatus struct {
	Current    string    `json:"current"`
	Latest     string    `json:"latest,omitempty"`
	Available  bool      `json:"available"`
	Notes      string    `json:"notes,omitempty"`
	URL        string    `json:"url,omitempty"`
	Checking   bool      `json:"checking"`
	Installing bool      `json:"installing"`
	Progress   float64   `json:"progress"`  // 0..1 while downloading
	Installed  bool      `json:"installed"` // done: restart LaSync (the apps do it themselves)
	Error      string    `json:"error,omitempty"`
	CheckedAt  time.Time `json:"checked_at,omitzero"`
}

type updater struct {
	d   *Daemon
	mu  sync.Mutex
	st  UpdateStatus
	rel update.Release
}

func newUpdater(d *Daemon) *updater {
	return &updater{d: d, st: UpdateStatus{Current: Version}}
}

func (u *updater) status() UpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.st
}

func (u *updater) set(f func(st *UpdateStatus)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	f(&u.st)
}

// checkDaily looks for a new release shortly after start and then once a day.
func (u *updater) checkDaily(ctx context.Context) {
	if Version == "dev" {
		return
	}
	t := time.NewTimer(updateFirstCheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		u.check(ctx)
		t.Reset(updateEvery)
	}
}

// check asks GitHub for the newest release.
func (u *updater) check(ctx context.Context) UpdateStatus {
	u.set(func(st *UpdateStatus) { st.Checking, st.Error = true, "" })
	rel, err := update.Latest(ctx, Version)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.st.Checking, u.st.CheckedAt = false, time.Now()
	if err != nil {
		u.st.Error = err.Error()
		return u.st
	}
	u.rel = rel
	u.st.Latest, u.st.Notes, u.st.URL = rel.Version, rel.Notes, rel.URL
	u.st.Available = update.Newer(rel.Version, Version)
	if u.st.Available {
		log.Printf("⬆️  LaSync %s is available (this is %s)", rel.Version, Version)
	}
	return u.st
}

// install downloads, verifies and installs the available release in the background.
func (u *updater) install() (UpdateStatus, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case !u.st.Available:
		return u.st, errors.New("no update available; check for updates first")
	case u.st.Installing:
		return u.st, nil
	case u.d.busyTransferring():
		return u.st, errors.New("a transfer is running; update when it has finished")
	}
	u.st.Installing, u.st.Progress, u.st.Error = true, 0, ""
	go u.downloadAndInstall(u.rel)
	return u.st, nil
}

func (u *updater) downloadAndInstall(rel update.Release) {
	err := u.fetchAndInstall(rel)
	u.set(func(st *UpdateStatus) {
		st.Installing = false
		if err != nil {
			st.Error = err.Error()
			return
		}
		st.Installed, st.Progress = true, 1
	})
	if err != nil {
		log.Printf("⚠️  update to %s failed: %v", rel.Version, err)
		return
	}
	log.Printf("⬆️  installed LaSync %s; restarting", rel.Version)
	// On a Mac this core is the old version now: leave once the app has seen "installed", so
	// the relaunched app starts the new core instead of finding this one. (The Windows
	// installer closes it itself; a Linux service is updated with `lansync update`.)
	if runtime.GOOS == "darwin" {
		time.AfterFunc(updateExitDelay, func() { os.Exit(0) })
	}
}

func (u *updater) fetchAndInstall(rel update.Release) error {
	dir, err := os.MkdirTemp("", "lasync-update-")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	path, err := update.Download(ctx, rel, dir, func(done, total int64) {
		if total > 0 {
			u.set(func(st *UpdateStatus) { st.Progress = float64(done) / float64(total) })
		}
	})
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	return update.Install(path) // the Windows installer still reads it after this returns
}

// busyTransferring: a send is still running.
func (d *Daemon) busyTransferring() bool {
	for _, j := range d.Jobs() {
		if j.Status != "done" && j.Status != "failed" {
			return true
		}
	}
	return false
}
