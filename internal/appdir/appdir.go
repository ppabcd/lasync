// Package appdir locates the app's config folder.
package appdir

import (
	"log"
	"os"
	"path/filepath"
)

// Config is the app's config folder: ~/Library/Application Support/LaSync (Mac), %AppData%\LaSync (Windows).
func Config() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return movedConfigDir(filepath.Join(dir, "Oper"), filepath.Join(dir, "LaSync"))
}

// movedConfigDir moves the config folder of the app's old name (Oper) to the new one, so the
// device ID, identity key, trusted devices and sync folders survive the rename.
func movedConfigDir(old, cur string) string {
	if _, err := os.Stat(cur); err == nil {
		return cur
	}
	if _, err := os.Stat(old); err != nil {
		return cur
	}
	if err := os.Rename(old, cur); err != nil {
		log.Printf("⚠️  could not move %s to %s: %v", old, cur, err)
		return old
	}
	log.Printf("moved config %s → %s", old, cur)
	return cur
}
