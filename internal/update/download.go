package update

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// Download fetches this platform's installer into dir and returns its path, after checking
// the release signature and the file's hash. progress gets the bytes read so far.
func Download(ctx context.Context, r Release, dir string, progress func(done, total int64)) (string, error) {
	sums, err := fetchSmall(ctx, r.sums.URL)
	if err != nil {
		return "", err
	}
	sig, err := fetchSmall(ctx, r.sig.URL)
	if err != nil {
		return "", err
	}
	want, err := verifySums(sums, sig, r.asset.Name)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, filepath.Base(r.asset.Name))
	if err := fetchFile(ctx, r.asset, path, progress); err != nil {
		return "", err
	}
	if err := checkFile(path, want); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

func open(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "LaSync-updater")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("download %s: %s", filepath.Base(url), resp.Status)
	}
	return resp, nil
}

func fetchSmall(ctx context.Context, url string) ([]byte, error) {
	resp, err := open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

func fetchFile(ctx context.Context, a asset, path string, progress func(done, total int64)) error {
	resp, err := open(ctx, a.URL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, &counter{r: resp.Body, total: a.Size, progress: progress})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

type counter struct {
	r        io.Reader
	done     int64
	total    int64
	progress func(done, total int64)
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.done += int64(n)
	if c.progress != nil {
		c.progress(c.done, c.total)
	}
	return n, err
}
