//go:build !darwin && !windows

package update

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Install replaces the running lansync binary with the one in the release tarball. A service
// running it has to be restarted afterwards.
func Install(tarball string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	next := exe + ".new"
	if err := extractBinary(tarball, next); err != nil {
		os.Remove(next)
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		os.Remove(next)
		return fmt.Errorf("replace %s (run with sudo?): %w", exe, err)
	}
	return nil
}

func extractBinary(tarball, dst string) error {
	f, err := os.Open(tarball)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return errors.New("the update has no lansync binary")
		}
		if err != nil {
			return err
		}
		if filepath.Base(h.Name) == "lansync" && h.Typeflag == tar.TypeReg {
			return writeExecutable(dst, tr)
		}
	}
}

func writeExecutable(dst string, r io.Reader) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("write %s (run with sudo?): %w", dst, err)
	}
	if _, err := io.Copy(out, io.LimitReader(r, 512<<20)); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
