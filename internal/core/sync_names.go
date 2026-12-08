package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Folder sync: which paths are synced and where they may be written.

func ignoredName(name string) bool {
	switch name {
	case ".lasync", ".oper", ".DS_Store", "Thumbs.db", "desktop.ini", "$RECYCLE.BIN", "System Volume Information",
		".Trashes", ".Spotlight-V100", ".fseventsd", ".TemporaryItems", "Icon\r":
		return true
	}
	return strings.HasPrefix(name, "._") || strings.HasPrefix(name, "~$") || strings.HasPrefix(name, ".~lock.")
}

func ignoredRel(rel string) bool {
	for _, seg := range strings.Split(rel, "/") {
		if ignoredName(seg) {
			return true
		}
	}
	return false
}

// validRel: a safe relative path that can be created on both Mac and Windows.
func validRel(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." || safeName(seg) != seg || reservedWin(seg) {
			return false
		}
	}
	return true
}

// reservedWin: DOS device names that cannot be file names on Windows,
// even with any extension ("nul.txt", "COM1.log").
func reservedWin(seg string) bool {
	base := strings.ToUpper(seg)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimRight(base, " ")
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) {
		return base[3] >= '1' && base[3] <= '9'
	}
	return false
}

// insideRoot: dst (after following symlinks/junctions in its parent folders) must stay
// inside root. Prevents entries like "tautan/x" from writing outside the sync folder.
func insideRoot(root, dst string) error {
	rr, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	// nearest existing parent folder
	dir := filepath.Dir(dst)
	rest := ""
	for {
		if _, err := os.Lstat(dir); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
	rd, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	full := filepath.Join(rd, rest)
	rel, err := filepath.Rel(rr, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %s escapes the sync folder", dst)
	}
	// the target file itself must not be a symlink
	if st, err := os.Lstat(dst); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink, skipped", dst)
	}
	return nil
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
