package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"

	"lansync/internal/core"
	"lansync/internal/update"
)

// cmdUpdate checks GitHub for a newer release and, unless onlyCheck, installs it into this
// binary (on Linux: run it with sudo, then restart the service).
func cmdUpdate(onlyCheck bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	rel, err := update.Latest(ctx, core.Version)
	if err != nil {
		return err
	}
	if !update.Newer(rel.Version, core.Version) {
		fmt.Printf("LaSync %s is up to date (latest release: %s)\n", core.Version, rel.Version)
		return nil
	}
	fmt.Printf("LaSync %s is available (this is %s): %s\n", rel.Version, core.Version, rel.URL)
	if onlyCheck {
		return nil
	}
	return installRelease(ctx, rel)
}

func installRelease(ctx context.Context, rel update.Release) error {
	dir, err := os.MkdirTemp("", "lasync-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path, err := update.Download(ctx, rel, dir, func(done, total int64) {
		if total > 0 {
			fmt.Printf("\rdownloading… %3d%%", done*100/total)
		}
	})
	fmt.Println()
	if err != nil {
		return err
	}
	if err := update.Install(path); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		time.Sleep(2 * time.Second) // the installer runs on its own; keep its file until it has opened it
	}
	fmt.Printf("✅ updated to %s. Restart lansync (e.g. sudo systemctl restart lansync@<user>).\n", rel.Version)
	return nil
}
