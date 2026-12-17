// Package installer is the Go part of orochi.install, the installer of
// pylock.toml files (PEP 751) that the orochi command has: it obtains the
// archives that the lock chose (downloads in parallel, a cache keyed by
// their sha256), checks them, and installs wheels as pip installs them
// (pip/_internal/operations/install/wheel.py of pip 26.1.2): the files,
// the .data directories, the scripts of the entry points, INSTALLER,
// REQUESTED, direct_url.json, RECORD and the compiled pyc files. A version
// that is already installed is uninstalled through its RECORD, as pip
// uninstalls (req_uninstall.py).
//
// The Python front end (internal/frozen/orochi/install.py) reads the lock
// with tomllib, selects the packages with packaging, and passes a Request.
// The package keeps no state between calls: several interpreters may run
// it at once.
package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Request is what the front end asks for.
type Request struct {
	Scheme     Scheme `json:"scheme"`
	Prefix     string `json:"prefix"`     // nothing outside it is uninstalled; "" for no limit
	Executable string `json:"executable"` // sys.executable, for shebangs
	Umask      int    `json:"umask"`

	CacheDir string `json:"cache_dir"` // "" for the default, os.UserCacheDir()/orochi
	NoCache  bool   `json:"no_cache"`
	TmpDir   string `json:"tmp_dir"` // where downloads go without a cache
	Offline  bool   `json:"offline"`
	Jobs     int    `json:"jobs"`

	Compile         bool   `json:"compile"`
	CacheTag        string `json:"cache_tag"`
	OptimizationTag string `json:"optimization_tag"` // "" or "1", "2"
	PycachePrefix   string `json:"pycache_prefix"`
	CheckedHashPycs bool   `json:"checked_hash_pycs"` // SOURCE_DATE_EPOCH is set

	PyMajor             string `json:"py_major"`
	PyMajorMinor        string `json:"py_major_minor"`
	EnsurepipOptions    string `json:"ensurepip_options"`
	EnsurepipOptionsSet bool   `json:"ensurepip_options_set"`

	Packages []*Package `json:"packages"`

	// FailAfter makes the commit of the package FailPackage fail before
	// its file of that index (tests only).
	FailPackage string `json:"fail_package"`
	FailAfter   int    `json:"fail_after"`
}

// Package is a package to install.
type Package struct {
	Name      string         `json:"name"`
	Version   string         `json:"version"`
	Kind      string         `json:"kind"` // "wheel", or "sdist" (fetched for pip)
	Filename  string         `json:"filename"`
	URL       string         `json:"url"`
	Path      string         `json:"path"`
	Size      *int64         `json:"size"`
	SHA256    string         `json:"sha256"`
	Replace   *InstalledDist `json:"replace"`
	DirectURL string         `json:"direct_url"`
	Requested bool           `json:"requested"`
}

// PackageResult is what happened to a package.
type PackageResult struct {
	Name       string   `json:"name"`
	Version    string   `json:"version"`
	Status     string   `json:"status"` // "installed", or "fetched" for an sdist
	File       string   `json:"file"`   // the verified archive
	Cached     bool     `json:"cached"`
	Downloaded int64    `json:"downloaded"`
	Scripts    []string `json:"scripts"`
	Warnings   []string `json:"warnings"`
}

// Result is the outcome of Run.
type Result struct {
	Packages []PackageResult `json:"packages"`
	Error    string          `json:"error,omitempty"`
	// SdistDir holds the sdists fetched without a cache, which the caller
	// removes once pip has built them.
	SdistDir string `json:"sdist_dir,omitempty"`
}

// Compiler compiles sources to the contents of pyc files after the header.
// CompileNoGIL may run in several goroutines at once; Finish runs on the
// goroutine of Run between Acquire and Release.
type Compiler interface {
	CompileNoGIL(source []byte, filename string) (code any, err error)
	Finish(code any, source []byte, filename string) ([]byte, error)
	PycHeader(source []byte, mtime, size int64, checkedHash bool) []byte
}

// GIL releases and takes back the interpreter lock around the work that
// needs no interpreter.
type GIL interface {
	Release()
	Acquire()
}

// Run installs the packages of req. It is called with the GIL, which it
// releases while it downloads, unpacks and moves files.
func Run(ctx context.Context, req *Request, comp Compiler, gil GIL) (res Result) {
	gil.Release()
	released := true
	defer func() {
		if !released {
			return
		}
		gil.Acquire()
	}()
	jobs := req.Jobs
	if jobs <= 0 {
		jobs = min(8, max(2, runtime.NumCPU()))
	}

	tmpDir := req.TmpDir
	if tmpDir == "" {
		tmpDir = os.TempDir()
	}
	runTmp, err := os.MkdirTemp(tmpDir, "orochi-install-")
	if err != nil {
		return Result{Error: err.Error()}
	}
	defer os.RemoveAll(runTmp)

	// Fetch every archive, wheels and sdists.
	archives := make([]*archive, len(req.Packages))
	for i, p := range req.Packages {
		size := int64(-1)
		if p.Size != nil {
			size = *p.Size
		}
		archives[i] = &archive{name: p.Name, file: p.Filename, url: p.URL, path: p.Path, size: size, sha256: strings.ToLower(p.SHA256)}
		if len(archives[i].sha256) != 64 {
			return Result{Error: fmt.Sprintf("%s: the lock file gives no sha256 for %s", p.Name, p.Filename)}
		}
	}
	cacheDir := req.CacheDir
	if req.NoCache {
		cacheDir = ""
	} else if cacheDir == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return Result{Error: fmt.Sprintf("no cache directory: %v (--cache-dir names one)", err)}
		}
		cacheDir = filepath.Join(dir, "orochi")
	}
	f := newFetcher(ctx, cacheDir, runTmp, req.Offline)
	if err := f.fetchAll(archives, jobs); err != nil {
		return Result{Error: err.Error()}
	}
	var keepSdists string // sdists for pip outlive this call without a cache
	results := make([]PackageResult, len(req.Packages))
	var wheels []*wheelInstall
	for i, p := range req.Packages {
		a := archives[i]
		results[i] = PackageResult{Name: p.Name, Version: p.Version, File: a.local, Cached: a.cached, Downloaded: a.downloaded}
		if p.Kind != "wheel" {
			results[i].Status = "fetched"
			if cacheDir == "" && a.path == "" && !strings.HasPrefix(a.url, "file:") {
				if keepSdists == "" {
					keepSdists, err = os.MkdirTemp(tmpDir, "orochi-sdists-")
					if err != nil {
						return Result{Error: err.Error()}
					}
				}
				dst := filepath.Join(keepSdists, a.sha256)
				if err := os.Rename(a.local, dst); err != nil {
					return Result{Error: err.Error()}
				}
				results[i].File = dst
			}
			continue
		}
		scheme := req.Scheme
		scheme.Headers = filepath.Join(req.Scheme.Headers, p.Name)
		wheels = append(wheels, &wheelInstall{
			req: req, pkg: p, scheme: scheme,
			byDest: map[string]int{}, installed: map[string]string{}, changed: map[string]bool{},
		})
	}
	wheelIndex := map[*wheelInstall]int{}
	for i, p := range req.Packages {
		for _, w := range wheels {
			if w.pkg == p {
				wheelIndex[w] = i
			}
		}
	}

	if len(wheels) > 0 {
		// The staging directory is in the library directory, so that the
		// files move into place by renaming.
		stageParent := req.Scheme.Purelib
		if err := os.MkdirAll(stageParent, 0o777); err != nil {
			return Result{Error: err.Error()}
		}
		stageRoot, err := os.MkdirTemp(stageParent, ".orochi-install-")
		if err != nil {
			return Result{Error: err.Error()}
		}
		defer os.RemoveAll(stageRoot)
		for i, w := range wheels {
			w.stage = filepath.Join(stageRoot, fmt.Sprint(i))
			if err := os.Mkdir(w.stage, 0o700); err != nil {
				return Result{Error: err.Error()}
			}
		}
		if err := parallel(len(wheels), jobs, func(i int) error {
			w := wheels[i]
			return w.prepareWheel(archives[wheelIndex[w]].local)
		}); err != nil {
			return Result{Error: err.Error()}
		}

		var pycs []*pycJob
		for _, w := range wheels {
			pycs = append(pycs, w.pycs...)
		}
		if len(pycs) > 0 {
			gil.Acquire()
			released = false
			err := compileAll(pycs, comp, req.CheckedHashPycs, jobs)
			gil.Release()
			released = true
			if err != nil {
				return Result{Error: err.Error()}
			}
		}
		if err := parallel(len(wheels), jobs, func(i int) error {
			return wheels[i].finishWheel()
		}); err != nil {
			return Result{Error: err.Error()}
		}

		// The commits, one package after the other: a failure leaves the
		// packages before it installed and nothing of its own.
		for _, w := range wheels {
			failAfter := -1
			if req.FailPackage != "" && req.FailPackage == w.pkg.Name {
				failAfter = req.FailAfter
			}
			i := wheelIndex[w]
			if err := req.commitWheel(w, failAfter); err != nil {
				res := Result{Error: err.Error()}
				for j := range i {
					if req.Packages[j].Kind == "wheel" {
						res.Packages = append(res.Packages, results[j])
					}
				}
				return res
			}
			results[i].Status = "installed"
			results[i].Scripts = w.scripts
			results[i].Warnings = w.warnings
		}
	}
	return Result{Packages: results, SdistDir: keepSdists}
}

// parallel runs fn(0..n-1) with up to jobs at a time and returns the
// error of the lowest index that failed.
func parallel(n, jobs int, fn func(int) error) error {
	errs := make([]error, n)
	sem := make(chan struct{}, max(1, jobs))
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			errs[i] = fn(i)
		}()
	}
	wg.Wait()
	return errors.Join(firstNonNil(errs))
}

func firstNonNil(errs []error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// compileAll compiles the sources of jobs: the parsing and compiling run
// in parallel without the GIL, the code objects are made and marshaled on
// this goroutine, which holds the GIL. A source that does not compile is
// skipped, as compileall reports it and pip ignores it.
func compileAll(jobs []*pycJob, comp Compiler, checkedHash bool, workers int) error {
	type compiled struct {
		job    *pycJob
		source []byte
		code   any
		err    error
		mtime  int64
		size   int64
	}
	work := make(chan *pycJob)
	out := make(chan compiled, workers)
	var wg sync.WaitGroup
	for range max(1, workers) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range work {
				c := compiled{job: job}
				st, err := os.Stat(job.source)
				if err == nil {
					c.mtime, c.size = st.ModTime().Unix(), st.Size()
					c.source, err = os.ReadFile(job.source)
				}
				if err != nil {
					c.err = err
				} else {
					c.code, _ = comp.CompileNoGIL(c.source, job.filename)
				}
				out <- c
			}
		}()
	}
	go func() {
		for _, j := range jobs {
			work <- j
		}
		close(work)
		wg.Wait()
		close(out)
	}()
	var first error
	for c := range out {
		if c.err != nil {
			if first == nil {
				first = c.err
			}
			continue
		}
		data, err := comp.Finish(c.code, c.source, c.job.filename)
		if err != nil {
			continue // compileall failed for this file: pip records nothing
		}
		c.job.data = append(comp.PycHeader(c.source, c.mtime, c.size, checkedHash), data...)
	}
	return first
}
