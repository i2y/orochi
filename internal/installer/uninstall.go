package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// InstalledDist is a distribution found in a site directory.
type InstalledDist struct {
	Name     string `json:"name"`     // the canonical name
	Version  string `json:"version"`  // METADATA's Version
	InfoDir  string `json:"info_dir"` // the .dist-info (or .egg-info) directory
	Location string `json:"location"` // the directory that holds it
	Record   bool   `json:"record"`   // whether it has a RECORD
	Legacy   bool   `json:"egg_info"` // an .egg-info, which this installer does not replace
}

// FindInstalled returns the distributions of the directories dirs whose
// canonical names are in names, by canonical name. The first directory
// that has a distribution wins, as on sys.path.
func FindInstalled(dirs []string, names []string) (map[string]InstalledDist, error) {
	want := map[string]bool{}
	for _, n := range names {
		want[canonicalizeName(n)] = true
	}
	return findInstalledIf(dirs, func(name string) bool { return want[name] })
}

// findInstalledIf is FindInstalled for the canonical names that want accepts.
func findInstalledIf(dirs []string, want func(name string) bool) (map[string]InstalledDist, error) {
	found := map[string]InstalledDist{}
	seenDir := map[string]bool{}
	for _, dir := range dirs {
		if seenDir[dir] {
			continue
		}
		seenDir[dir] = true
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			n := e.Name()
			var stem string
			legacy := false
			switch {
			case strings.HasSuffix(n, ".dist-info"):
				stem = strings.TrimSuffix(n, ".dist-info")
			case strings.HasSuffix(n, ".egg-info"):
				stem, legacy = strings.TrimSuffix(n, ".egg-info"), true
			default:
				continue
			}
			name, _, _ := strings.Cut(stem, "-")
			canon := canonicalizeName(name)
			if !want(canon) {
				continue
			}
			if _, ok := found[canon]; ok {
				continue
			}
			infoDir := filepath.Join(dir, n)
			metaFile := "METADATA"
			if legacy {
				metaFile = "PKG-INFO"
				if !e.IsDir() {
					metaFile = ""
				}
			}
			var version string
			if metaFile != "" {
				data, err := os.ReadFile(filepath.Join(infoDir, metaFile))
				if err != nil {
					continue // not a distribution importlib.metadata would read either
				}
				h := parseHeaders(string(data))
				if canonicalizeName(h["name"]) != canon {
					continue
				}
				version = h["version"]
			} else {
				data, err := os.ReadFile(infoDir)
				if err != nil {
					continue
				}
				version = parseHeaders(string(data))["version"]
			}
			_, rerr := os.Stat(filepath.Join(infoDir, "RECORD"))
			found[canon] = InstalledDist{
				Name: canon, Version: version, InfoDir: infoDir, Location: dir,
				Record: rerr == nil && !legacy, Legacy: legacy,
			}
		}
	}
	return found, nil
}

// cacheFromSource is importlib.util.cache_from_source for this
// interpreter: __pycache__/NAME.<cache tag>[.opt-N].pyc, or the same under
// sys.pycache_prefix.
func (r *Request) cacheFromSource(p string) string {
	head, tail := filepath.Split(p)
	head = strings.TrimSuffix(head, string(filepath.Separator))
	if head == "" && strings.HasPrefix(p, string(filepath.Separator)) {
		head = string(filepath.Separator)
	}
	base, rest := tail, ""
	sep := ""
	if i := strings.LastIndexByte(tail, '.'); i >= 0 {
		base, sep, rest = tail[:i], ".", tail[i+1:]
	}
	if base == "" {
		base = rest
	}
	name := base + sep + r.CacheTag
	if r.OptimizationTag != "" {
		name += ".opt-" + r.OptimizationTag
	}
	name += ".pyc"
	if r.PycachePrefix != "" {
		if !filepath.IsAbs(head) {
			if cwd, err := os.Getwd(); err == nil {
				head = filepath.Join(cwd, head)
			}
		}
		head = strings.TrimLeft(head, string(filepath.Separator))
		return filepath.Join(r.PycachePrefix, head, name)
	}
	if head == "" {
		return filepath.Join("__pycache__", name)
	}
	return head + string(filepath.Separator) + "__pycache__" + string(filepath.Separator) + name
}

// normalizePath is pip's normalize_path: the real path (os.path.normcase
// changes nothing on POSIX).
func normalizePath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if real, err := realpath(p); err == nil {
		return real
	}
	return p
}

// realpath is os.path.realpath: the symbolic links of the components that
// exist are resolved, and the rest is kept.
func realpath(p string) (string, error) {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r, nil
	}
	dir, base := filepath.Split(p)
	dir = filepath.Clean(dir)
	if dir == p || dir == "." || dir == "/" {
		return p, nil
	}
	rd, err := realpath(dir)
	if err != nil {
		return p, err
	}
	return filepath.Join(rd, base), nil
}

// uninstallPaths returns the paths that pip removes when it uninstalls
// the distribution d (UninstallPathSet.from_dist for a .dist-info, then
// compress_for_rename and compact): the files of its RECORD with the .pyc
// and .pyo next to each .py and the pyc of this interpreter, and the
// scripts of its entry points. Paths outside prefix are not removed, as
// pip removes nothing outside sys.prefix in a virtual environment.
func (r *Request) uninstallPaths(d InstalledDist, scriptsDir, prefix string) ([]string, error) {
	paths, err := r.recordPaths(d, scriptsDir, prefix)
	if err != nil {
		return nil, fmt.Errorf("cannot replace %v", err)
	}
	return compact(compressForRename(paths, r.schemeDirs())), nil
}

// schemeDirs returns the directories of the scheme and the prefix, which
// stay when a distribution goes that had the last file in them.
func (r *Request) schemeDirs() []string {
	var dirs []string
	for _, d := range []string{r.Prefix, r.Scheme.Purelib, r.Scheme.Platlib, r.Scheme.Scripts, r.Scheme.Data, r.Scheme.Headers} {
		if d != "" {
			dirs = append(dirs, normalizePath(d))
		}
	}
	return dirs
}

// recordPaths returns the files of uninstallPaths one by one.
func (r *Request) recordPaths(d InstalledDist, scriptsDir, prefix string) ([]string, error) {
	if d.Legacy {
		return nil, fmt.Errorf("%s %s: it was installed by setuptools (%s), so it has no RECORD; uninstall it with pip first", d.Name, d.Version, filepath.Base(d.InfoDir))
	}
	data, err := os.ReadFile(filepath.Join(d.InfoDir, "RECORD"))
	if err != nil {
		return nil, fmt.Errorf("%s %s: its RECORD file was not found", d.Name, d.Version)
	}
	rows, err := readCSV(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s %s: its RECORD does not parse: %v", d.Name, d.Version, err)
	}
	set := map[string]bool{}
	normPrefix, normScripts := normalizePath(prefix), normalizePath(scriptsDir)
	headCache := map[string]string{}
	var add func(p string)
	add = func(p string) {
		head, tail := filepath.Split(p)
		nh, ok := headCache[head]
		if !ok {
			nh = normalizePath(head)
			headCache[head] = nh
		}
		p = filepath.Join(nh, tail)
		if _, err := os.Stat(p); err != nil {
			return
		}
		if st, err := os.Lstat(p); err != nil || st.IsDir() {
			return // a RECORD names files
		}
		if prefix == "" || inside(p, normPrefix) && !ofEnvironment(p, normPrefix, normScripts) {
			set[p] = true
		}
		if filepath.Ext(p) == ".py" {
			add(r.cacheFromSource(p))
		}
	}
	for _, row := range rows {
		if len(row) == 0 {
			continue
		}
		entry := pathlibNormalize(row[0])
		p := filepath.Join(d.Location, entry)
		if !filepath.IsAbs(entry) {
			p = d.Location + string(filepath.Separator) + entry
		}
		add(p)
		if strings.HasSuffix(p, ".py") {
			add(p[:len(p)-3] + ".pyc")
			add(p[:len(p)-3] + ".pyo")
		}
	}
	if data, err := os.ReadFile(filepath.Join(d.InfoDir, "entry_points.txt")); err == nil {
		for _, ep := range parseEntryPoints(string(data)) {
			if ep.group == "console_scripts" || ep.group == "gui_scripts" {
				add(filepath.Join(scriptsDir, ep.name))
			}
		}
	}
	paths := make([]string, 0, len(set))
	for p := range set {
		paths = append(paths, p)
	}
	return paths, nil
}

// ofEnvironment says whether p is a file without which the virtual environment
// prefix is none: pyvenv.cfg, or its interpreter in the directory scripts. No
// distribution has these, whatever its RECORD says.
func ofEnvironment(p, prefix, scripts string) bool {
	dir, name := filepath.Dir(p), strings.ToLower(filepath.Base(p))
	return dir == prefix && name == "pyvenv.cfg" || dir == scripts && interpreterName.MatchString(name)
}

var interpreterName = regexp.MustCompile(`^pythonw?[0-9.]*(\.exe)?$`)

// inside says whether p is below the directory dir.
func inside(p, dir string) bool {
	sep := string(filepath.Separator)
	return strings.HasPrefix(p, strings.TrimSuffix(dir, sep)+sep)
}

// pathlibNormalize is str(pathlib.Path(p)): repeated and trailing slashes
// and "." components go, ".." stays.
func pathlibNormalize(p string) string {
	abs := strings.HasPrefix(p, "/")
	var parts []string
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." {
			continue
		}
		parts = append(parts, part)
	}
	s := strings.Join(parts, "/")
	if abs {
		s = "/" + s
	}
	if s == "" {
		s = "."
	}
	return filepath.FromSlash(s)
}

// compressForRename is pip's compress_for_rename: a directory all of whose
// files are removed is removed as a whole, unless one of the directories
// stay is in it.
func compressForRename(paths, stay []string) []string {
	remaining := map[string]bool{}
	dirSet := map[string]bool{}
	for _, p := range paths {
		remaining[p] = true
		dirSet[filepath.Dir(p)] = true
	}
	unchecked := make([]string, 0, len(dirSet))
	for d := range dirSet {
		unchecked = append(unchecked, d)
	}
	sort.SliceStable(unchecked, func(i, j int) bool {
		if len(unchecked[i]) != len(unchecked[j]) {
			return len(unchecked[i]) < len(unchecked[j])
		}
		return unchecked[i] < unchecked[j]
	})
	var wildcards []string
	for _, root := range unchecked {
		skip := false
		for _, w := range wildcards {
			if strings.HasPrefix(root, w) {
				skip = true
				break
			}
		}
		for _, d := range stay {
			skip = skip || d == root || inside(d, root)
		}
		if skip {
			continue
		}
		var all []string
		covered := true
		filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				covered = false // what is in it is not known
				return nil
			}
			if !e.IsDir() {
				all = append(all, p)
			} else if p != root && e.Type()&fs.ModeSymlink != 0 {
				return fs.SkipDir
			}
			return nil
		})
		for _, f := range all {
			if !remaining[f] {
				covered = false
				break
			}
		}
		if covered {
			for _, f := range all {
				delete(remaining, f)
			}
			wildcards = append(wildcards, root+string(filepath.Separator))
		}
	}
	out := make([]string, 0, len(remaining)+len(wildcards))
	for p := range remaining {
		out = append(out, p)
	}
	return append(out, wildcards...)
}

// compact is pip's compact: a path inside another path of the set goes.
func compact(paths []string) []string {
	sorted := append([]string(nil), paths...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if len(sorted[i]) != len(sorted[j]) {
			return len(sorted[i]) < len(sorted[j])
		}
		return sorted[i] < sorted[j]
	})
	sep := string(filepath.Separator)
	var short []string
	for _, p := range sorted {
		skip := false
		for _, s := range short {
			base := strings.TrimRight(strings.TrimRight(s, "*"), sep)
			if strings.HasPrefix(p, strings.TrimRight(s, "*")) && len(p) > len(base) && p[len(base):len(base)+1] == sep {
				skip = true
				break
			}
		}
		if !skip {
			short = append(short, p)
		}
	}
	sort.Strings(short)
	// The directories of compress_for_rename end with a separator; they
	// are stashed as directories.
	for i, p := range short {
		if len(p) > 1 && strings.HasSuffix(p, sep) {
			short[i] = strings.TrimSuffix(p, sep)
		}
	}
	return short
}
