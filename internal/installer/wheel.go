package installer

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Scheme holds the directories that a wheel installs into
// (pip's Scheme). Headers is the directory of the package's headers, that
// is include/site/pythonX.Y/<name> in a virtual environment.
type Scheme struct {
	Purelib string `json:"purelib"`
	Platlib string `json:"platlib"`
	Scripts string `json:"scripts"`
	Data    string `json:"data"`
	Headers string `json:"headers"`
}

func (s *Scheme) byKey(key string) (string, bool) {
	switch key {
	case "purelib":
		return s.Purelib, true
	case "platlib":
		return s.Platlib, true
	case "scripts":
		return s.Scripts, true
	case "data":
		return s.Data, true
	case "headers":
		return s.Headers, true
	}
	return "", false
}

// A plannedFile is a file of the installation: its contents are in the
// staging directory until the installation is committed.
type plannedFile struct {
	dest   string // the final path
	staged string // the path in the staging directory
}

// A pycJob is a source file to compile once its wheel is unpacked.
type pycJob struct {
	w        *wheelInstall
	source   string // the staged file
	filename string // the file name of the code: lib_dir joined with the RECORD path, as pip passes it
	cfile    string // the final path of the pyc file
	data     []byte // the pyc's contents, once compiled
}

// wheelInstall is the installation of one wheel, prepared in the staging
// directory: pip's _install_wheel, split in a part that writes nothing
// outside the staging directory and the commit.
type wheelInstall struct {
	req     *Request
	pkg     *Package
	scheme  Scheme
	libDir  string
	infoDir string
	stage   string // this wheel's staging directory
	files   []plannedFile
	byDest  map[string]int
	nstaged int

	// RECORD bookkeeping, as pip's installed, changed and generated.
	installedKeys []string          // archive RECORD paths, in the order of record_installed
	installed     map[string]string // archive RECORD path -> installation RECORD path
	changed       map[string]bool
	generated     []string
	recordRows    [][]string
	console, gui  []entryPoint // in the order of a Python dict built from them
	pycs          []*pycJob
	scripts       []string // the console scripts generated
	warnings      []string
}

// stageFile writes data to the staging directory as the file dest, with
// the mode mode, and returns the staged path. A later file for the same
// destination replaces the earlier one, as a later write would.
func (w *wheelInstall) stageFile(dest string, data []byte, mode os.FileMode) (string, error) {
	w.nstaged++
	staged := filepath.Join(w.stage, strconv.Itoa(w.nstaged))
	if err := writeFileMode(staged, data, mode); err != nil {
		return "", err
	}
	if i, ok := w.byDest[dest]; ok {
		os.Remove(w.files[i].staged)
		w.files[i].staged = staged
	} else {
		w.byDest[dest] = len(w.files)
		w.files = append(w.files, plannedFile{dest: dest, staged: staged})
	}
	return staged, nil
}

// writeFileMode creates the file p with exactly the mode mode (os.WriteFile's
// mode is subject to the umask, which the caller has already applied).
func writeFileMode(p string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(p, mode)
	}
	return err
}

func (w *wheelInstall) recordInstalled(src, dest string, modified bool) {
	newPath := fsToRecordPath(dest, w.libDir)
	if _, ok := w.installed[src]; !ok {
		w.installedKeys = append(w.installedKeys, src)
	}
	w.installed[src] = newPath
	if modified {
		w.changed[newPath] = true
	}
}

// fsToRecordPath is pip's _fs_to_record_path: the path relative to the
// library directory, with forward slashes.
func fsToRecordPath(p, libDir string) string {
	rel, err := filepath.Rel(libDir, p)
	if err != nil {
		rel = p
	}
	return filepath.ToSlash(rel)
}

// isWithinDirectory is pip's is_within_directory.
func isWithinDirectory(dir, target string) bool {
	d, t := filepath.Clean(dir), filepath.Clean(target)
	return t == d || strings.HasPrefix(t, d+string(filepath.Separator))
}

// checkMemberName refuses the name of a member of a wheel that is an
// absolute path or that has a ".." component: no file of the wheel may be
// written outside its directory, whatever the directories are.
func checkMemberName(wheel, name string) error {
	bad := strings.HasPrefix(name, "/") || strings.ContainsRune(name, 0)
	if filepath.Separator == '\\' {
		bad = bad || strings.ContainsAny(name, "\\:")
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			bad = true
		}
	}
	if bad {
		return fmt.Errorf("the wheel %s has a file %q trying to install outside the target directory", filepath.Base(wheel), name)
	}
	return nil
}

// recordHash returns the hash of RECORD's form "sha256=<urlsafe base64>" of
// data.
func recordHash(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256=" + base64.RawURLEncoding.EncodeToString(sum[:])
}

func newRecordHasher(algo string) hash.Hash {
	switch algo {
	case "sha224":
		return sha256.New224()
	case "sha256":
		return sha256.New()
	case "sha384":
		return sha512.New384()
	case "sha512":
		return sha512.New()
	case "sha3_224":
		return sha3.New224()
	case "sha3_256":
		return sha3.New256()
	case "sha3_384":
		return sha3.New384()
	case "sha3_512":
		return sha3.New512()
	}
	return nil
}

// checkRecordEntry checks data, the contents of the member name, against
// its row of the wheel's RECORD.
func checkRecordEntry(wheel, name string, data []byte, row []string) error {
	if len(row) > 1 && row[1] != "" {
		algo, digest, ok := strings.Cut(row[1], "=")
		h := newRecordHasher(algo)
		if !ok || h == nil {
			return fmt.Errorf("the wheel %s lists %s in RECORD with the hash %q, whose algorithm is not supported", filepath.Base(wheel), name, row[1])
		}
		h.Write(data)
		if base64.RawURLEncoding.EncodeToString(h.Sum(nil)) != strings.TrimRight(digest, "=") {
			return fmt.Errorf("the wheel %s has a file %s whose hash differs from the one in its RECORD", filepath.Base(wheel), name)
		}
	}
	if len(row) > 2 && row[2] != "" {
		if n, err := strconv.ParseInt(row[2], 10, 64); err != nil || n != int64(len(data)) {
			return fmt.Errorf("the wheel %s has a file %s whose size differs from the one in its RECORD", filepath.Base(wheel), name)
		}
	}
	return nil
}

func readMember(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// prepareWheel unpacks the wheel of w.pkg into the staging directory, with
// the scripts and the metadata files that pip writes, and lists the
// sources to compile. It writes nothing outside the staging directory.
func (w *wheelInstall) prepareWheel(wheelPath string) error {
	zr, err := zip.OpenReader(wheelPath)
	if err != nil {
		return fmt.Errorf("%s: %s is not a valid wheel: %v", w.pkg.Name, filepath.Base(wheelPath), err)
	}
	defer zr.Close()
	wheelName := w.pkg.Filename
	members := map[string]*zip.File{}
	var names []string
	for _, f := range zr.File {
		if _, dup := members[f.Name]; !dup {
			names = append(names, f.Name)
		}
		members[f.Name] = f
	}

	// parse_wheel: the .dist-info directory and WHEEL.
	subdirs := map[string]bool{}
	var infoDirs []string
	for _, n := range names {
		top, _, _ := strings.Cut(n, "/")
		if !subdirs[top] {
			subdirs[top] = true
			if strings.HasSuffix(top, ".dist-info") {
				infoDirs = append(infoDirs, top)
			}
		}
	}
	if len(infoDirs) == 0 {
		return fmt.Errorf("%s has an invalid wheel, .dist-info directory not found", w.pkg.Name)
	}
	if len(infoDirs) > 1 {
		sort.Strings(infoDirs)
		return fmt.Errorf("%s has an invalid wheel, multiple .dist-info directories found: %s", w.pkg.Name, strings.Join(infoDirs, ", "))
	}
	w.infoDir = infoDirs[0]
	if !strings.HasPrefix(canonicalizeName(w.infoDir), canonicalizeName(w.pkg.Name)) {
		return fmt.Errorf("%s has an invalid wheel, .dist-info directory %q does not start with %q", w.pkg.Name, w.infoDir, canonicalizeName(w.pkg.Name))
	}
	wf := members[w.infoDir+"/WHEEL"]
	if wf == nil {
		return fmt.Errorf("%s has an invalid wheel, could not read %s/WHEEL file", w.pkg.Name, w.infoDir)
	}
	wheelData, err := readMember(wf)
	if err != nil {
		return fmt.Errorf("%s has an invalid wheel, could not read %s/WHEEL file: %v", w.pkg.Name, w.infoDir, err)
	}
	meta := parseHeaders(string(wheelData))
	versionText, ok := meta["wheel-version"]
	if !ok {
		return fmt.Errorf("%s has an invalid wheel, WHEEL is missing Wheel-Version", w.pkg.Name)
	}
	var version []int
	for _, part := range strings.Split(strings.TrimSpace(versionText), ".") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return fmt.Errorf("%s has an invalid wheel, invalid Wheel-Version: %q", w.pkg.Name, strings.TrimSpace(versionText))
		}
		version = append(version, n)
	}
	if version[0] > 1 {
		return fmt.Errorf("%s's Wheel-Version (%s) is not compatible with this installer", w.pkg.Name, strings.TrimSpace(versionText))
	}
	if version[0] == 1 && len(version) > 1 && (version[1] > 0 || len(version) > 2) {
		w.warnings = append(w.warnings, fmt.Sprintf("Installing from a newer Wheel-Version (%s)", strings.TrimSpace(versionText)))
	}
	if strings.ToLower(meta["root-is-purelib"]) == "true" {
		w.libDir = w.scheme.Purelib
	} else {
		w.libDir = w.scheme.Platlib
	}

	// The wheel's RECORD, whose hashes are checked for the files it lists.
	rf := members[w.infoDir+"/RECORD"]
	if rf == nil {
		return fmt.Errorf("%s has an invalid wheel, it has no %s/RECORD", w.pkg.Name, w.infoDir)
	}
	recordData, err := readMember(rf)
	if err != nil {
		return err
	}
	w.recordRows, err = readCSV(string(recordData))
	if err != nil {
		return fmt.Errorf("%s has an invalid wheel, its RECORD does not parse: %v", w.pkg.Name, err)
	}
	recordOf := map[string][]string{}
	for _, row := range w.recordRows {
		if len(row) > 0 {
			recordOf[row[0]] = row
		}
	}

	// The entry points, as pip reads them from the wheel.
	consoleIdx, guiIdx := map[string]int{}, map[string]int{}
	if ef := members[w.infoDir+"/entry_points.txt"]; ef != nil {
		data, err := readMember(ef)
		if err != nil {
			return err
		}
		if row, ok := recordOf[ef.Name]; ok {
			if err := checkRecordEntry(wheelName, ef.Name, data, row); err != nil {
				return err
			}
		}
		for _, ep := range parseEntryPoints(string(data)) {
			switch ep.group {
			case "console_scripts":
				if i, ok := consoleIdx[ep.name]; ok {
					w.console[i] = ep
				} else {
					consoleIdx[ep.name] = len(w.console)
					w.console = append(w.console, ep)
				}
			case "gui_scripts":
				if i, ok := guiIdx[ep.name]; ok {
					w.gui[i] = ep
				} else {
					guiIdx[ep.name] = len(w.gui)
					w.gui = append(w.gui, ep)
				}
			}
		}
	}

	umask := os.FileMode(w.req.Umask)
	fileMode := 0o666 &^ umask
	execMode := 0o777&^umask | 0o111

	// The files: those of the root scheme, then those of the other .data
	// directories, then the scripts of .data/scripts, as pip writes them.
	var rootFiles, dataFiles, scriptFiles []string
	for _, n := range names {
		if strings.HasSuffix(n, "/") {
			continue
		}
		if err := checkMemberName(wheelName, n); err != nil {
			return err
		}
		first, rest, _ := strings.Cut(n, "/")
		if !strings.HasSuffix(first, ".data") {
			rootFiles = append(rootFiles, n)
			continue
		}
		key, _, more := strings.Cut(rest, "/")
		if key == "scripts" && more {
			scriptFiles = append(scriptFiles, n)
		} else {
			dataFiles = append(dataFiles, n)
		}
	}
	type member struct {
		name   string
		dest   string
		script bool
	}
	var plan []member
	for _, n := range rootFiles {
		dest := filepath.Join(w.libDir, filepath.FromSlash(path.Clean(n)))
		if !isWithinDirectory(w.libDir, dest) {
			return fmt.Errorf("the wheel %s has a file %q trying to install outside the target directory %q", wheelName, dest, w.libDir)
		}
		plan = append(plan, member{n, dest, false})
	}
	dataDest := func(n string) (string, error) {
		parts := strings.SplitN(path.Clean(n), "/", 3)
		if len(parts) < 3 {
			return "", fmt.Errorf("unexpected file in %s: %q. .data directory contents should be named like: '<scheme key>/<path>'", wheelName, n)
		}
		dir, ok := w.scheme.byKey(parts[1])
		if !ok {
			return "", fmt.Errorf("unknown scheme key used in %s: %s (for file %q). .data directory contents should be in subdirectories named with a valid scheme key (data, headers, platlib, purelib, scripts)", wheelName, parts[1], n)
		}
		dest := filepath.Join(dir, filepath.FromSlash(parts[2]))
		if !isWithinDirectory(dir, dest) {
			return "", fmt.Errorf("the wheel %s has a file %q trying to install outside the target directory %q", wheelName, dest, dir)
		}
		return dest, nil
	}
	for _, n := range dataFiles {
		dest, err := dataDest(n)
		if err != nil {
			return err
		}
		plan = append(plan, member{n, dest, false})
	}
	for _, n := range scriptFiles {
		dest, err := dataDest(n)
		if err != nil {
			return err
		}
		// Scripts that setuptools generated for an entry point EP (EP,
		// EP.exe, EP-script.py, EP.pya) are left out.
		base := filepath.Base(dest)
		lower := strings.ToLower(base)
		match := base
		switch {
		case strings.HasSuffix(lower, ".exe"):
			match = base[:len(base)-4]
		case strings.HasSuffix(lower, "-script.py"):
			match = base[:len(base)-10]
		case strings.HasSuffix(lower, ".pya"):
			match = base[:len(base)-4]
		}
		if _, ok := consoleIdx[match]; ok {
			continue
		}
		if _, ok := guiIdx[match]; ok {
			continue
		}
		plan = append(plan, member{n, dest, true})
	}
	for _, m := range plan {
		f := members[m.name]
		data, err := readMember(f)
		if err != nil {
			return fmt.Errorf("%s: reading %s from %s: %v", w.pkg.Name, m.name, wheelName, err)
		}
		if row, ok := recordOf[m.name]; ok {
			if err := checkRecordEntry(wheelName, m.name, data, row); err != nil {
				return err
			}
		}
		changed := false
		if m.script && bytes.HasPrefix(data, []byte("#!python")) {
			// fix_script: the first line becomes #!<sys.executable>.
			rest := data[len(data):]
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				rest = data[i+1:]
			}
			data = append([]byte("#!"+w.req.Executable+"\n"), rest...)
			changed = true
		}
		mode := fileMode
		if xm := os.FileMode(f.ExternalAttrs >> 16); xm != 0 && xm&0o170000 == 0o100000 && xm&0o111 != 0 {
			mode = execMode
		}
		if _, err := w.stageFile(m.dest, data, mode); err != nil {
			return err
		}
		w.recordInstalled(m.name, m.dest, changed)
	}

	// The sources to compile: the installed files that end with .py, in
	// the order of their RECORD paths.
	if w.req.Compile {
		seen := map[string]bool{}
		var rels []string
		for _, k := range w.installedKeys {
			if r := w.installed[k]; !seen[r] {
				seen[r] = true
				rels = append(rels, r)
			}
		}
		sort.Strings(rels)
		for _, rel := range rels {
			full := w.libDir + string(filepath.Separator) + filepath.FromSlash(rel)
			if !strings.HasSuffix(full, ".py") {
				continue
			}
			i, ok := w.byDest[filepath.Clean(full)]
			if !ok {
				continue
			}
			w.pycs = append(w.pycs, &pycJob{
				w:        w,
				source:   w.files[i].staged,
				filename: full,
				cfile:    w.req.cacheFromSource(full),
			})
		}
	}
	return nil
}

// finishWheel stages the pyc files, the scripts of the entry points,
// INSTALLER, REQUESTED, direct_url.json and RECORD, once the sources are
// compiled.
func (w *wheelInstall) finishWheel() error {
	umask := os.FileMode(w.req.Umask)
	fileMode := 0o666 &^ umask
	for _, job := range w.pycs {
		if job.data == nil {
			continue // compileall failed: nothing is written or recorded
		}
		st, err := os.Stat(job.source)
		if err != nil {
			return err
		}
		// _calc_mode: the source's mode with write permission for the
		// owner, of which _write_atomic keeps 0o666.
		mode := (st.Mode().Perm() | 0o200) & 0o666
		if _, err := w.stageFile(filepath.Clean(job.cfile), job.data, mode); err != nil {
			return err
		}
		w.recordInstalled(filepath.ToSlash(job.cfile), job.cfile, false)
	}

	scripts, err := w.makeScripts()
	if err != nil {
		return err
	}
	w.generated = append(w.generated, scripts...)

	destInfo := filepath.Join(w.libDir, w.infoDir)
	installer := filepath.Join(destInfo, "INSTALLER")
	if _, err := w.stageFile(installer, []byte("orochi\n"), fileMode); err != nil {
		return err
	}
	w.generated = append(w.generated, installer)
	if w.pkg.DirectURL != "" {
		p := filepath.Join(destInfo, "direct_url.json")
		if _, err := w.stageFile(p, []byte(w.pkg.DirectURL), fileMode); err != nil {
			return err
		}
		w.generated = append(w.generated, p)
	}
	if w.pkg.Requested {
		p := filepath.Join(destInfo, "REQUESTED")
		if _, err := w.stageFile(p, nil, fileMode); err != nil {
			return err
		}
		w.generated = append(w.generated, p)
	}

	// get_csv_rows_for_installed, then _normalized_outrows.
	installed := map[string]string{}
	for k, v := range w.installed {
		installed[k] = v
	}
	popped := map[string]bool{}
	var rows [][]string
	for _, row := range w.recordRows {
		if len(row) > 3 {
			w.warnings = append(w.warnings, fmt.Sprintf("RECORD line has more than three elements: %s", pyListRepr(row)))
		}
		old := row[0]
		newPath := old
		if v, ok := installed[old]; ok && !popped[old] {
			newPath = v
			popped[old] = true
		}
		var digest, length string
		if w.changed[newPath] {
			digest, length, err = w.rehash(filepath.Join(w.libDir, filepath.FromSlash(newPath)))
			if err != nil {
				return err
			}
		} else {
			if len(row) > 1 {
				digest = row[1]
			}
			if len(row) > 2 {
				length = row[2]
			}
		}
		rows = append(rows, []string{newPath, digest, length})
	}
	for _, f := range w.generated {
		digest, length, err := w.rehash(f)
		if err != nil {
			return err
		}
		rows = append(rows, []string{fsToRecordPath(f, w.libDir), digest, length})
	}
	for _, k := range w.installedKeys {
		if !popped[k] {
			rows = append(rows, []string{installed[k], "", ""})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		for k := range 3 {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return false
	})
	record := filepath.Join(destInfo, "RECORD")
	if _, err := w.stageFile(record, writeCSV(rows), fileMode); err != nil {
		return err
	}
	return nil
}

// rehash returns the RECORD hash and size of the file that will be at
// dest, from its staged copy.
func (w *wheelInstall) rehash(dest string) (string, string, error) {
	i, ok := w.byDest[filepath.Clean(dest)]
	if !ok {
		return "", "", fmt.Errorf("internal error: %s is not staged", dest)
	}
	data, err := os.ReadFile(w.files[i].staged)
	if err != nil {
		return "", "", err
	}
	return recordHash(data), strconv.Itoa(len(data)), nil
}

// pyListRepr returns repr() of a list of str, for messages.
func pyListRepr(row []string) string {
	parts := make([]string, len(row))
	for i, s := range row {
		parts[i] = "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", `\'`) + "'"
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
