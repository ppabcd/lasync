// Package fsutil holds small file helpers shared by the core.
package fsutil

import (
	"os"
	"path/filepath"
)

// WriteAtomic writes b to path through a temporary file, so a crash never leaves half a file.
func WriteAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
