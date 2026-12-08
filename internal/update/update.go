// Package update finds, verifies and installs new LaSync releases from GitHub.
//
// Every release carries SHA256SUMS (the hash of each installer) and SHA256SUMS.sig, an Ed25519
// signature over SHA256SUMS made in CI with a private key kept as a GitHub secret. The public key
// is built into the app, so an update is installed only when the signature and the hash both
// match: a tampered release file, or a release made without the key, is refused.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Repo is where releases are published.
const Repo = "ppabcd/lasync"

var apiBase = "https://api.github.com/repos/" + Repo

// Release is the newest published release and the installer for this platform.
type Release struct {
	Version string `json:"version"` // without the "v"
	Notes   string `json:"notes"`
	URL     string `json:"url"` // release page
	asset   asset
	sums    asset
	sig     asset
}

type asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

type ghRelease struct {
	Tag     string  `json:"tag_name"`
	Body    string  `json:"body"`
	HTMLURL string  `json:"html_url"`
	Draft   bool    `json:"draft"`
	Pre     bool    `json:"prerelease"`
	Assets  []asset `json:"assets"`
}

var client = &http.Client{Timeout: 30 * time.Second}

// Latest asks GitHub for the newest release. current is sent in the User-Agent only.
func Latest(ctx context.Context, current string) (Release, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", apiBase+"/releases/latest", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "LaSync/"+current)
	resp, err := client.Do(req)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Release{}, fmt.Errorf("checking for updates: GitHub answered %s", resp.Status)
	}
	var gr ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&gr); err != nil {
		return Release{}, err
	}
	return fromGitHub(gr, runtime.GOOS, runtime.GOARCH)
}

func fromGitHub(gr ghRelease, goos, goarch string) (Release, error) {
	r := Release{Version: strings.TrimPrefix(gr.Tag, "v"), Notes: gr.Body, URL: gr.HTMLURL}
	want := assetSuffix(goos, goarch)
	for _, a := range gr.Assets {
		switch {
		case a.Name == "SHA256SUMS":
			r.sums = a
		case a.Name == "SHA256SUMS.sig":
			r.sig = a
		case want != "" && strings.HasSuffix(a.Name, want):
			r.asset = a
		}
	}
	if r.asset.Name == "" {
		return r, fmt.Errorf("release %s has no installer for %s/%s", gr.Tag, goos, goarch)
	}
	if r.sums.Name == "" || r.sig.Name == "" {
		return r, errors.New("release " + gr.Tag + " is not signed; not installing it")
	}
	return r, nil
}

// assetSuffix names this platform's installer, as release.yml publishes it.
func assetSuffix(goos, goarch string) string {
	switch goos {
	case "darwin":
		return "-mac.dmg"
	case "windows":
		if goarch == "amd64" {
			return "-windows-setup.exe"
		}
	case "linux":
		return "-linux-" + goarch + ".tar.gz"
	}
	return ""
}

// Newer reports whether version a is newer than b ("1.2.0" vs "1.10.0"). A "dev" build is
// older than every release, so it can be updated to one.
func Newer(a, b string) bool {
	pa, pb := parse(a), parse(b)
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parse(v string) [3]int {
	var out [3]int
	v, _, _ = strings.Cut(strings.TrimPrefix(v, "v"), "-")
	for i, part := range strings.SplitN(v, ".", 3) {
		n, err := strconv.Atoi(part)
		if err != nil {
			return [3]int{}
		}
		out[i] = n
	}
	return out
}
