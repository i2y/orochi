package installer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// An archive is a file of the lock (a wheel or an sdist) to obtain: from
// the cache, from a local path, or from the file that the front end
// downloaded from its URL.
//
// The front end (orochi.install) downloads with urllib.request, so that
// the downloads use Python's SSL context and proxies and the binary does
// not link net/http. This package stays the one place that checks the size
// and the sha256 of an archive and puts it into the cache: PlanDownloads
// says which archives the cache lacks and where their downloads go, and
// Run checks each downloaded file and renames it into the cache.
type archive struct {
	name   string // the package's name, for messages
	file   string // the file name
	url    string // the URL, "" when path is set
	path   string // the local path (absolute), "" when url is set
	size   int64  // -1 when the lock has no size
	sha256 string // lower-case hex
	// download is the file that the front end downloaded from url, or "".
	download string
	// local is the path of the verified file once fetched; cached says
	// whether it came from the cache without a download.
	local      string
	cached     bool
	downloaded int64
}

// newArchive returns the archive of p, or an error when the lock gives no
// sha256 for it.
func newArchive(p *Package) (*archive, error) {
	size := int64(-1)
	if p.Size != nil {
		size = *p.Size
	}
	a := &archive{name: p.Name, file: p.Filename, url: p.URL, path: p.Path, size: size,
		sha256: strings.ToLower(p.SHA256), download: p.Download}
	if len(a.sha256) != 64 || strings.Trim(a.sha256, "0123456789abcdef") != "" {
		return nil, fmt.Errorf("%s: the lock file gives no sha256 for %s", p.Name, p.Filename)
	}
	return a, nil
}

// cacheDirOf returns the cache directory of req: "" with --no-cache.
func cacheDirOf(req *Request) (string, error) {
	if req.NoCache {
		return "", nil
	}
	if req.CacheDir != "" {
		return req.CacheDir, nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("no cache directory: %v (--cache-dir names one)", err)
	}
	return filepath.Join(dir, "orochi"), nil
}

// fetcher obtains archives: the cache is keyed by the sha256 of the
// archive (<cache>/archives/sha256/<2 hex digits>/<64 hex digits>), so a
// file whose hash the lock gives is never downloaded twice, whatever its URL.
type fetcher struct {
	cacheDir string // "" with --no-cache
	offline  bool
}

func (f *fetcher) cachePath(sha string) string {
	return filepath.Join(f.cacheDir, "archives", "sha256", sha[:2], sha)
}

// localFile returns the local file of a, when it names one: its path, or
// the path of a file: URL.
func localFile(a *archive) (string, bool, error) {
	if a.path != "" {
		return a.path, true, nil
	}
	u, err := url.Parse(a.url)
	if err != nil {
		return "", false, fmt.Errorf("%s: invalid URL %q: %v", a.name, redact(a.url), err)
	}
	switch u.Scheme {
	case "file":
		return u.Path, true, nil
	case "http", "https":
		return "", false, nil
	}
	return "", false, fmt.Errorf("%s: unsupported URL scheme in %s", a.name, redact(a.url))
}

// fromCache sets a.local to the file of the cache when the cache has a
// good one, and removes a damaged one.
func (f *fetcher) fromCache(a *archive) bool {
	if f.cacheDir == "" {
		return false
	}
	p := f.cachePath(a.sha256)
	if _, err := os.Stat(p); err != nil {
		return false
	}
	if err := verifyFile(a, p); err != nil {
		os.Remove(p)
		return false
	}
	a.local, a.cached = p, true
	return true
}

// DownloadPlan says, for each package of a request, whether the front end
// must download its archive, and to which directory.
type DownloadPlan struct {
	// Dirs[i] is the directory in which the front end makes the temporary
	// file of the download of package i, "" when it needs no download:
	// the directory of the archive in the cache, or without a cache the
	// front end's own temporary directory.
	Dirs  []string `json:"dirs"`
	Error string   `json:"error,omitempty"`
}

// PlanDownloads checks the cache for the archives of req (removing damaged
// files) and returns what the front end must download; without a cache,
// downloads go to tmpDownloads. It needs no GIL.
func PlanDownloads(req *Request, tmpDownloads string) DownloadPlan {
	cacheDir, err := cacheDirOf(req)
	if err != nil {
		return DownloadPlan{Error: err.Error()}
	}
	f := &fetcher{cacheDir: cacheDir, offline: req.Offline}
	archives := make([]*archive, len(req.Packages))
	for i, p := range req.Packages {
		if archives[i], err = newArchive(p); err != nil {
			return DownloadPlan{Error: err.Error()}
		}
	}
	dirs := make([]string, len(archives))
	err = parallel(len(archives), jobsOf(req), func(i int) error {
		a := archives[i]
		if _, ok, err := localFile(a); ok || err != nil {
			return err
		}
		if f.fromCache(a) {
			return nil
		}
		if f.offline {
			return fmt.Errorf("%s: %s is not in the cache, and --offline forbids downloading it", a.name, a.file)
		}
		if cacheDir == "" {
			dirs[i] = tmpDownloads
			return nil
		}
		dirs[i] = filepath.Dir(f.cachePath(a.sha256))
		return os.MkdirAll(dirs[i], 0o777)
	})
	if err != nil {
		return DownloadPlan{Error: err.Error()}
	}
	return DownloadPlan{Dirs: dirs}
}

// fetchAll obtains the archives, checking their files in parallel.
func (f *fetcher) fetchAll(archives []*archive, jobs int) error {
	return parallel(len(archives), jobs, func(i int) error { return f.fetch(archives[i]) })
}

// fetch obtains a and verifies its hash and size: a local file, a file of
// the cache, or the file that the front end downloaded, which goes into
// the cache.
func (f *fetcher) fetch(a *archive) error {
	p, ok, err := localFile(a)
	if err != nil {
		return err
	}
	if ok {
		if err := verifyFile(a, p); err != nil {
			return err
		}
		a.local = p
		return nil
	}
	if f.fromCache(a) {
		if a.download != "" {
			os.Remove(a.download)
		}
		return nil
	}
	if a.download == "" {
		if f.offline {
			return fmt.Errorf("%s: %s is not in the cache, and --offline forbids downloading it", a.name, a.file)
		}
		return fmt.Errorf("%s: %s was not downloaded", a.name, a.file)
	}
	n, err := verifyFileSize(a, a.download)
	if err != nil {
		os.Remove(a.download)
		return err
	}
	a.local, a.downloaded = a.download, n
	if f.cacheDir != "" {
		final := f.cachePath(a.sha256)
		if err := os.Rename(a.download, final); err != nil {
			os.Remove(a.download)
			return err
		}
		a.local = final
	}
	return nil
}

// verifyFile checks the hash and the size of the file p of a.
func verifyFile(a *archive, p string) error {
	_, err := verifyFileSize(a, p)
	return err
}

func verifyFileSize(a *archive, p string) (int64, error) {
	fh, err := os.Open(p)
	if err != nil {
		return 0, fmt.Errorf("%s: %v", a.name, err)
	}
	defer fh.Close()
	h := sha256.New()
	n, err := io.Copy(h, fh)
	if err != nil {
		return 0, fmt.Errorf("%s: reading %s: %v", a.name, p, err)
	}
	return n, check(a, n, hex.EncodeToString(h.Sum(nil)))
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
