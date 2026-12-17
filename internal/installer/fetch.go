package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// An archive is a file of the lock (a wheel or an sdist) to obtain: from
// the cache, from a local path, or from a URL.
type archive struct {
	name   string // the package's name, for messages
	file   string // the file name
	url    string // the URL, "" when path is set
	path   string // the local path (absolute), "" when url is set
	size   int64  // -1 when the lock has no size
	sha256 string // lower-case hex
	// local is the path of the verified file once fetched; cached says
	// whether it came from the cache without a download.
	local      string
	cached     bool
	downloaded int64
}

// fetcher obtains archives: the cache is keyed by the sha256 of the
// archive (<cache>/archives/sha256/<2 hex digits>/<64 hex digits>), so a
// file whose hash the lock gives is never downloaded twice, whatever its URL.
type fetcher struct {
	cacheDir string // "" with --no-cache: downloads go to tmpDir
	tmpDir   string // a directory of this run, removed at the end
	offline  bool
	client   *http.Client
	ctx      context.Context
}

func newFetcher(ctx context.Context, cacheDir, tmpDir string, offline bool) *fetcher {
	// net/http honors HTTPS_PROXY, HTTP_PROXY and NO_PROXY
	// (http.ProxyFromEnvironment), as pip does through requests.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 16
	return &fetcher{
		cacheDir: cacheDir,
		tmpDir:   tmpDir,
		offline:  offline,
		client:   &http.Client{Transport: transport},
		ctx:      ctx,
	}
}

func (f *fetcher) cachePath(sha string) string {
	return filepath.Join(f.cacheDir, "archives", "sha256", sha[:2], sha)
}

// fetchAll obtains the archives with up to jobs downloads at a time. It
// returns the first error, after the other downloads stopped.
func (f *fetcher) fetchAll(archives []*archive, jobs int) error {
	if jobs < 1 {
		jobs = 1
	}
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	sub := *f
	sub.ctx = ctx
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	work := make(chan *archive)
	for range min(jobs, len(archives)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for a := range work {
				if err := sub.fetch(a); err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
						cancel()
					}
					mu.Unlock()
				}
			}
		}()
	}
	for _, a := range archives {
		if ctx.Err() != nil {
			break
		}
		work <- a
	}
	close(work)
	wg.Wait()
	return firstErr
}

// fetch obtains a and verifies its hash and size.
func (f *fetcher) fetch(a *archive) error {
	if a.path != "" {
		if err := verifyFile(a, a.path); err != nil {
			return err
		}
		a.local = a.path
		return nil
	}
	if f.cacheDir != "" {
		p := f.cachePath(a.sha256)
		if _, err := os.Stat(p); err == nil {
			// The cache is checked again: a damaged file is replaced.
			if err := verifyFile(a, p); err == nil {
				a.local, a.cached = p, true
				return nil
			}
			os.Remove(p)
		}
	}
	if f.offline {
		return fmt.Errorf("%s: %s is not in the cache, and --offline forbids downloading it", a.name, a.file)
	}
	u, err := url.Parse(a.url)
	if err != nil {
		return fmt.Errorf("%s: invalid URL %q: %v", a.name, a.url, err)
	}
	if u.Scheme == "file" {
		p := u.Path
		if err := verifyFile(a, p); err != nil {
			return err
		}
		a.local = p
		return nil
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("%s: unsupported URL scheme in %s", a.name, redact(a.url))
	}
	dir := f.tmpDir
	if f.cacheDir != "" {
		dir = filepath.Dir(f.cachePath(a.sha256))
		if err := os.MkdirAll(dir, 0o777); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			os.Remove(tmpName)
		}
	}()
	n, sum, err := f.download(a, tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := check(a, n, sum); err != nil {
		return err
	}
	final := filepath.Join(f.tmpDir, a.sha256)
	if f.cacheDir != "" {
		final = f.cachePath(a.sha256)
	}
	if err := os.Rename(tmpName, final); err != nil {
		return err
	}
	tmpName = ""
	a.local, a.downloaded = final, n
	return nil
}

// download writes the response to a.url into w, with a few retries of
// failures that a retry may cure, as pip retries.
func (f *fetcher) download(a *archive, w *os.File) (int64, string, error) {
	var lastErr error
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-f.ctx.Done():
				return 0, "", f.ctx.Err()
			case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
			}
			if _, err := w.Seek(0, io.SeekStart); err != nil {
				return 0, "", err
			}
			if err := w.Truncate(0); err != nil {
				return 0, "", err
			}
		}
		n, sum, retry, err := f.get(a, w)
		if err == nil {
			return n, sum, nil
		}
		lastErr = err
		if !retry || f.ctx.Err() != nil {
			break
		}
	}
	return 0, "", lastErr
}

func (f *fetcher) get(a *archive, w io.Writer) (n int64, sum string, retry bool, err error) {
	req, err := http.NewRequestWithContext(f.ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return 0, "", false, fmt.Errorf("%s: %v", a.name, err)
	}
	req.Header.Set("User-Agent", "orochi.install")
	resp, err := f.client.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return 0, "", true, fmt.Errorf("%s: downloading %s: %v", a.name, redact(a.url), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, "", resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests,
			fmt.Errorf("%s: downloading %s: HTTP %s", a.name, redact(a.url), resp.Status)
	}
	h := sha256.New()
	n, err = io.Copy(io.MultiWriter(w, h), resp.Body)
	if err != nil {
		return 0, "", true, fmt.Errorf("%s: downloading %s: %v", a.name, redact(a.url), err)
	}
	return n, hex.EncodeToString(h.Sum(nil)), false, nil
}

// verifyFile checks the hash and the size of the file p of a.
func verifyFile(a *archive, p string) error {
	fh, err := os.Open(p)
	if err != nil {
		return fmt.Errorf("%s: %v", a.name, err)
	}
	defer fh.Close()
	h := sha256.New()
	n, err := io.Copy(h, fh)
	if err != nil {
		return fmt.Errorf("%s: reading %s: %v", a.name, p, err)
	}
	return check(a, n, hex.EncodeToString(h.Sum(nil)))
}

func check(a *archive, n int64, sum string) error {
	if sum != a.sha256 {
		return fmt.Errorf("%s: the sha256 of %s is %s, but the lock file says %s", a.name, a.file, sum, a.sha256)
	}
	if a.size >= 0 && n != a.size {
		return fmt.Errorf("%s: %s has %d bytes, but the lock file says %d", a.name, a.file, n, a.size)
	}
	return nil
}

// redact hides the password of a URL in messages, as pip's redact_auth_from_url.
func redact(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return s
	}
	if _, ok := u.User.Password(); ok {
		u.User = url.UserPassword(u.User.Username(), "****")
	} else {
		u.User = url.User("****")
	}
	return strings.Replace(u.String(), "%2A%2A%2A%2A", "****", 1)
}
