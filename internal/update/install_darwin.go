package update

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Install replaces the running LaSync.app with the one in the disk image. The app relaunches
// itself afterwards (the Mac app quits and opens the same path).
func Install(dmg string) error {
	bundle, err := runningBundle()
	if err != nil {
		return err
	}
	mount, err := os.MkdirTemp("", "lasync-update-")
	if err != nil {
		return err
	}
	defer os.Remove(mount)
	if out, err := exec.Command("hdiutil", "attach", "-nobrowse", "-readonly", "-noautoopen", "-mountpoint", mount, dmg).CombinedOutput(); err != nil {
		return fmt.Errorf("open the update: %v: %s", err, out)
	}
	defer exec.Command("hdiutil", "detach", "-force", mount).Run()
	return swapBundle(filepath.Join(mount, "LaSync.app"), bundle)
}

// runningBundle is the .app this core runs from (…/LaSync.app/Contents/Resources/lansync).
func runningBundle() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if !strings.HasSuffix(bundle, ".app") {
		return "", errors.New("LaSync is not running from an app; update it by downloading the new version")
	}
	return bundle, nil
}

// swapBundle copies the new app next to the old one, then swaps them, so a failure never
// leaves a half-copied app behind.
func swapBundle(src, bundle string) error {
	next := filepath.Join(filepath.Dir(bundle), ".LaSync-update.app")
	old := filepath.Join(filepath.Dir(bundle), ".LaSync-old.app")
	os.RemoveAll(next)
	os.RemoveAll(old)
	if out, err := exec.Command("ditto", src, next).CombinedOutput(); err != nil {
		return fmt.Errorf("copy the update to %s (is it writable?): %v: %s", filepath.Dir(bundle), err, out)
	}
	if err := os.Rename(bundle, old); err != nil {
		os.RemoveAll(next)
		return fmt.Errorf("replace %s: %w", bundle, err)
	}
	if err := os.Rename(next, bundle); err != nil {
		os.Rename(old, bundle)
		return fmt.Errorf("replace %s: %w", bundle, err)
	}
	os.RemoveAll(old)
	return nil
}
