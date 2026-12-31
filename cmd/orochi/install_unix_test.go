//go:build darwin || linux

package main

// Tests of python -m orochi.install (internal/frozen/orochi/install.py and
// internal/installer) through the command, with wheels and sdists that the
// tests make, served by httptest or read from local paths: no network.

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

// wheelFile is a member of a test wheel.
type wheelFile struct {
	name string
	data string
	mode os.FileMode // 0 for 0o644
}

// testWheel describes a wheel to make.
type testWheel struct {
	name, version, tag string
	files              []wheelFile
	entryPoints        string
	metadata           string // more lines of METADATA
	rootIsPurelib      string // "" for "true"
	// badRecord makes the RECORD's hash of the first file wrong.
	badRecord bool
	// raw members, written without RECORD rows (for escaping paths)
	raw []wheelFile
}

func (w testWheel) filename() string {
	return fmt.Sprintf("%s-%s-%s.whl", strings.ReplaceAll(w.name, "-", "_"), w.version, w.tag)
}

func (w testWheel) infoDir() string {
	return fmt.Sprintf("%s-%s.dist-info", strings.ReplaceAll(w.name, "-", "_"), w.version)
}

func recordHashOf(data string) string {
	sum := sha256.Sum256([]byte(data))
	return "sha256=" + base64.RawURLEncoding.EncodeToString(sum[:])
}

// bytes returns the wheel's zip archive, with a RECORD of its files.
func (w testWheel) bytes(t *testing.T) []byte {
	t.Helper()
	info := w.infoDir()
	files := append([]wheelFile(nil), w.files...)
	purelib := w.rootIsPurelib
	if purelib == "" {
		purelib = "true"
	}
	files = append(files,
		wheelFile{name: info + "/METADATA", data: fmt.Sprintf("Metadata-Version: 2.1\nName: %s\nVersion: %s\n%s\n", w.name, w.version, w.metadata)},
		wheelFile{name: info + "/WHEEL", data: fmt.Sprintf("Wheel-Version: 1.0\nGenerator: test\nRoot-Is-Purelib: %s\nTag: %s\n\n", purelib, w.tag)},
	)
	if w.entryPoints != "" {
		files = append(files, wheelFile{name: info + "/entry_points.txt", data: w.entryPoints})
	}
	var record strings.Builder
	for i, f := range files {
		h := recordHashOf(f.data)
		if w.badRecord && i == 0 {
			h = recordHashOf(f.data + "x")
		}
		fmt.Fprintf(&record, "%s,%s,%d\n", f.name, h, len(f.data))
	}
	fmt.Fprintf(&record, "%s/RECORD,,\n", info)
	files = append(files, wheelFile{name: info + "/RECORD", data: record.String()})
	files = append(files, w.raw...)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		mode := f.mode
		if mode == 0 {
			mode = 0o644
		}
		hdr := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		hdr.SetMode(mode)
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write([]byte(f.data))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// installEnv is a directory of archives served over HTTP, the lock files
// that name them, and a cache.
type installEnv struct {
	t        *testing.T
	dir      string
	srv      *httptest.Server
	files    map[string][]byte
	requests atomic.Int64
	cache    string
	// slowStarted receives when a download of a file below slow/ has
	// started; the server never finishes it.
	slowStarted chan struct{}
}

func newInstallEnv(t *testing.T) *installEnv {
	e := &installEnv{t: t, dir: t.TempDir(), files: map[string][]byte{}, slowStarted: make(chan struct{}, 16)}
	e.cache = filepath.Join(e.dir, "cache")
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.requests.Add(1)
		name := strings.TrimPrefix(r.URL.Path, "/")
		data, ok := e.files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(name, "slow/") {
			// Half of the file, then nothing until the client goes.
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			w.Write(data[:len(data)/2])
			w.(http.Flusher).Flush()
			e.slowStarted <- struct{}{}
			<-r.Context().Done()
			return
		}
		w.Write(data)
	}))
	t.Cleanup(e.srv.Close)
	return e
}

// add serves data as name and returns the TOML of a file entry with its
// URL, size and sha256.
func (e *installEnv) add(name string, data []byte) string {
	e.files[name] = data
	return fmt.Sprintf(`{ url = "%s/%s", size = %d, hashes = { sha256 = "%s" } }`, e.srv.URL, name, len(data), sha256Hex(data))
}

// lock writes a lock file of the packages (TOML [[packages]] tables) and
// returns its path.
func (e *installEnv) lock(name, header string, packages ...string) string {
	var b strings.Builder
	b.WriteString("lock-version = \"1.0\"\ncreated-by = \"test\"\n")
	b.WriteString(header)
	for _, p := range packages {
		b.WriteString("\n[[packages]]\n")
		b.WriteString(p)
		b.WriteString("\n")
	}
	p := filepath.Join(e.dir, name)
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// wheelPackage returns the TOML of a package with the given wheels.
func (e *installEnv) wheelPackage(name, version, marker string, wheels ...testWheel) string {
	var entries []string
	for _, w := range wheels {
		entries = append(entries, e.add(w.filename(), w.bytes(e.t)))
	}
	s := fmt.Sprintf("name = %q\nversion = %q\n", name, version)
	if marker != "" {
		s += fmt.Sprintf("marker = %q\n", marker)
	}
	return s + "wheels = [" + strings.Join(entries, ", ") + "]"
}

// run runs python -m orochi.install with args and returns the output and
// whether it succeeded.
func (e *installEnv) run(args ...string) (string, bool) {
	return e.runWith(nil, args...)
}

func (e *installEnv) runWith(env []string, args ...string) (string, bool) {
	e.t.Helper()
	return runPython(e.t, os.Args[0], env, append([]string{"-m", "orochi.install", "--cache-dir", e.cache}, args...)...)
}

func runPython(t *testing.T, exe string, env []string, args ...string) (string, bool) {
	t.Helper()
	cmd := cpytest.Child(t, exe, args...)
	cmd.Env = append(append(os.Environ(), "OROCHI_TEST_MAIN=1", "PYTHONDONTWRITEBYTECODE=1"), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// listTree returns the files below dir, relative to it.
func listTree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// platformTag returns the best platform tag of the interpreter, as
// packaging computes it under orochi.
func platformTag(t *testing.T) string {
	out, ok := runPython(t, os.Args[0], nil, "-I", "-c",
		"from orochi._packaging.tags import sys_tags\nprint(next(t.platform for t in sys_tags() if t.platform != 'any'))")
	if !ok {
		t.Fatalf("sys_tags: %s", out)
	}
	return strings.TrimSpace(out)
}

func TestInstallChoosesWheelByTagOrder(t *testing.T) {
	e := newInstallEnv(t)
	plat := platformTag(t)
	mk := func(tag, marker string) testWheel {
		return testWheel{name: "pick", version: "1.0", tag: tag, files: []wheelFile{{name: "pick.py", data: "TAG = " + fmt.Sprintf("%q", marker) + "\n"}}}
	}
	lock := e.lock("pylock.toml", "", e.wheelPackage("pick", "1.0", "",
		mk("cp314-cp314-"+plat, "cpython"),
		mk("py3-none-any", "any"),
		mk("py3-none-"+plat, "platform"),
		mk("py2-none-any", "py2"),
	))
	target := filepath.Join(e.dir, "target")
	if out, ok := e.run("--target", target, lock); !ok {
		t.Fatalf("install failed: %s", out)
	}
	if got := readFile(t, filepath.Join(target, "pick.py")); got != "TAG = \"platform\"\n" {
		t.Errorf("installed %q, want the py3-none-%s wheel", got, plat)
	}
	// Without a usable wheel nor an sdist, the selection fails.
	lock2 := e.lock("pylock.none.toml", "", e.wheelPackage("pick", "1.0", "", mk("cp314-cp314-"+plat, "cpython")))
	out, ok := e.run("--target", filepath.Join(e.dir, "t2"), lock2)
	if ok || !strings.Contains(out, "No wheel found matching the provided tags") {
		t.Errorf("a lock without a usable wheel: ok=%v, output %q", ok, out)
	}
}

func TestInstallMarkersExtrasAndGroups(t *testing.T) {
	e := newInstallEnv(t)
	pkg := func(name, marker string) string {
		w := testWheel{name: name, version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: name + ".py", data: "\n"}}}
		return e.wheelPackage(name, "1.0", marker, w)
	}
	header := "extras = [\"cli\"]\ndependency-groups = [\"dev\"]\ndefault-groups = [\"default\"]\n"
	lock := e.lock("pylock.toml", header,
		pkg("always", ""),
		pkg("orochi-only", "implementation_name == 'orochi' and platform_python_implementation == 'CPython'"),
		pkg("never", "sys_platform == 'nonexistent'"),
		pkg("cli", "'cli' in extras"),
		pkg("dev", "'dev' in dependency_groups"),
		pkg("default", "'default' in dependency_groups"),
	)
	for _, c := range []struct {
		args []string
		want []string
	}{
		{nil, []string{"always", "default", "orochi-only"}},
		{[]string{"--extras", "CLI"}, []string{"always", "cli", "default", "orochi-only"}},
		{[]string{"--group", "dev"}, []string{"always", "default", "dev", "orochi-only"}},
		{[]string{"--only-group", "dev"}, []string{"always", "dev", "orochi-only"}},
	} {
		target := filepath.Join(e.dir, "t-"+strings.Join(c.args, "_"))
		args := append(append([]string{"--target", target}, c.args...), lock)
		if out, ok := e.run(args...); !ok {
			t.Fatalf("%v: install failed: %s", c.args, out)
		}
		var got []string
		for _, f := range listTree(t, target) {
			if strings.HasSuffix(f, ".py") && !strings.Contains(f, "/") {
				got = append(got, strings.TrimSuffix(f, ".py"))
			}
		}
		if strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("%v: installed %v, want %v", c.args, got, c.want)
		}
	}
	for _, args := range [][]string{{"--extras", "nope"}, {"--group", "nope"}} {
		out, ok := e.run(append(append([]string{"--target", filepath.Join(e.dir, "bad")}, args...), lock)...)
		if ok || !strings.Contains(out, "the lock file has no") {
			t.Errorf("%v: ok=%v, output %q", args, ok, out)
		}
	}
	// The lock's environments must match.
	lock3 := e.lock("pylock.env.toml", "environments = [\"sys_platform == 'nonexistent'\"]\n", pkg("always", ""))
	if out, ok := e.run("--target", filepath.Join(e.dir, "t3"), lock3); ok || !strings.Contains(out, "environments") {
		t.Errorf("a lock for other environments: ok=%v, output %q", ok, out)
	}
}

// TestInstallArchivePath checks the URL that direct_url.json has for an
// archive that the lock file names by a path relative to itself.
func TestInstallArchivePath(t *testing.T) {
	e := newInstallEnv(t)
	dir, err := filepath.EvalSymlinks(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	w := testWheel{name: "local", version: "1.0", tag: "py3-none-any"}
	for _, name := range []string{w.filename(), "sub"} {
		p := filepath.Join(dir, name)
		if name == "sub" {
			err = os.Mkdir(p, 0o755)
		} else {
			err = os.WriteFile(p, w.bytes(t), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range []struct{ lock, path string }{{"pylock.toml", w.filename()}, {"sub/pylock.toml", "../" + w.filename()}} {
		e.lock(c.lock, "", fmt.Sprintf("name = \"local\"\narchive = { path = %q, hashes = { sha256 = %q } }", c.path, sha256Hex(w.bytes(t))))
		target := filepath.Join(dir, fmt.Sprint("target", i))
		if out, ok := e.run("--target", target, filepath.Join(dir, c.lock)); !ok {
			t.Fatalf("%s: %s", c.lock, out)
		}
		if got, want := readFile(t, filepath.Join(target, "local-1.0.dist-info/direct_url.json")), "\"url\": \"file://"+dir+"/"+w.filename()+"\""; !strings.Contains(got, want) {
			t.Errorf("%s: %s, want %s", c.lock, got, want)
		}
	}
}

func TestInstallFilesScriptsAndRecord(t *testing.T) {
	e := newInstallEnv(t)
	w := testWheel{
		name: "demo", version: "2.0", tag: "py3-none-any",
		files: []wheelFile{
			{name: "demo/__init__.py", data: "VALUE = 1\n"},
			{name: "demo/cli.py", data: "def main():\n    print('main')\n    return 0\ndef gui():\n    return 0\n"},
			{name: "demo/tool.sh", data: "#!/bin/sh\n", mode: 0o755},
			{name: "demo/bad_syntax.py", data: "def (:\n"},
			{name: "demo/null_byte.py", data: "X = 1\n\x00\n"},
			{name: "demo-2.0.data/purelib/demo_extra.py", data: "X = 2\n"},
			{name: "demo-2.0.data/data/share/demo/readme.txt", data: "hello\n"},
			{name: "demo-2.0.data/headers/demo.h", data: "/* h */\n"},
			{name: "demo-2.0.data/scripts/demo-run", data: "#!python -u\nprint('run')\n", mode: 0o755},
			{name: "demo-2.0.data/scripts/plain.sh", data: "#!/bin/sh\necho plain\n", mode: 0o755},
			// A wrapper that setuptools made for the entry point demo: left out.
			{name: "demo-2.0.data/scripts/demo", data: "#!python\nold wrapper\n", mode: 0o755},
		},
		entryPoints: "[console_scripts]\ndemo = demo.cli:main\n\n[gui_scripts]\ndemo-gui = demo.cli:gui\n\n[other]\nx = y:z\n",
	}
	lock := e.lock("pylock.toml", "", e.wheelPackage("demo", "2.0", "", w))
	// A target and an interpreter whose paths have a space: the scripts
	// start with pip's /bin/sh launcher.
	spaced := filepath.Join(e.dir, "with space")
	if err := os.MkdirAll(spaced, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(spaced, "python")
	if err := os.Symlink(os.Args[0], exe); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(spaced, "target")
	out, ok := runPython(t, exe, nil, "-m", "orochi.install", "--cache-dir", e.cache, "-v", "--target", target, lock)
	if !ok {
		t.Fatalf("install failed: %s", out)
	}
	if !strings.Contains(out, "+ demo 2.0") {
		t.Errorf("verbose output %q lacks the package's line", out)
	}
	files := listTree(t, target)
	want := []string{
		"bin/demo", "bin/demo-gui", "bin/demo-run", "bin/plain.sh",
		"demo-2.0.dist-info/INSTALLER", "demo-2.0.dist-info/METADATA", "demo-2.0.dist-info/RECORD",
		"demo-2.0.dist-info/REQUESTED", "demo-2.0.dist-info/WHEEL", "demo-2.0.dist-info/entry_points.txt",
		"demo/__init__.py", "demo/__pycache__/__init__.orochi-315.pyc", "demo/__pycache__/cli.orochi-315.pyc",
		"demo/bad_syntax.py", "demo/cli.py", "demo/null_byte.py", "demo/tool.sh",
		"demo_extra.py",
		"include/python/demo/demo.h",
		"share/demo/readme.txt",
		"__pycache__/demo_extra.orochi-315.pyc",
	}
	sort.Strings(want)
	if strings.Join(files, "\n") != strings.Join(want, "\n") {
		t.Errorf("installed files:\n%s\nwant:\n%s", strings.Join(files, "\n"), strings.Join(want, "\n"))
	}
	launcher := "#!/bin/sh\n'''exec' \"" + exe + "\" \"$0\" \"$@\"\n' '''\n"
	wantScript := launcher + "import sys\nfrom demo.cli import main\nif __name__ == '__main__':\n" +
		"    sys.argv[0] = sys.argv[0].removesuffix('.exe')\n    sys.exit(main())\n"
	if got := readFile(t, filepath.Join(target, "bin/demo")); got != wantScript {
		t.Errorf("bin/demo:\n%s\nwant:\n%s", got, wantScript)
	}
	if got := readFile(t, filepath.Join(target, "bin/demo-run")); got != "#!"+exe+"\nprint('run')\n" {
		t.Errorf("bin/demo-run: %q", got)
	}
	if got := readFile(t, filepath.Join(target, "bin/plain.sh")); got != "#!/bin/sh\necho plain\n" {
		t.Errorf("bin/plain.sh: %q", got)
	}
	umask := currentUmask()
	for f, mode := range map[string]os.FileMode{
		"bin/demo":                     (0o666&^umask | 0o555) & 0o7777,
		"bin/demo-run":                 0o777&^umask | 0o111,
		"demo/tool.sh":                 0o777&^umask | 0o111,
		"demo/cli.py":                  0o666 &^ umask,
		"demo-2.0.dist-info/RECORD":    0o666 &^ umask,
		"demo-2.0.dist-info/INSTALLER": 0o666 &^ umask,
	} {
		st, err := os.Stat(filepath.Join(target, f))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != mode {
			t.Errorf("%s: mode %o, want %o", f, st.Mode().Perm(), mode)
		}
	}
	if got := readFile(t, filepath.Join(target, "demo-2.0.dist-info/INSTALLER")); got != "orochi\n" {
		t.Errorf("INSTALLER: %q", got)
	}
	// The script of the entry point runs through its launcher. (That of
	// .data/scripts has pip's plain shebang, which a path with a space
	// breaks, as with pip.)
	cmd := cpytest.Child(t, filepath.Join(target, "bin/demo"))
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1", "PYTHONPATH="+target)
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "main\n" {
		t.Errorf("bin/demo: %q, %v", out, err)
	}

	// RECORD: the wheel's rows with the installed paths, the scripts and
	// the files written, the pyc files without hashes; sorted, CRLF.
	record := readFile(t, filepath.Join(target, "demo-2.0.dist-info/RECORD"))
	if !strings.HasSuffix(record, "\r\n") || strings.Count(record, "\n") != strings.Count(record, "\r\n") {
		t.Errorf("RECORD does not end its lines with CRLF: %q", record)
	}
	lines := strings.Split(strings.TrimSuffix(record, "\r\n"), "\r\n")
	if !sort.StringsAreSorted(lines) {
		t.Errorf("RECORD is not sorted:\n%s", record)
	}
	rows := map[string]string{}
	for _, l := range lines {
		path, rest, _ := strings.Cut(l, ",")
		rows[path] = rest
	}
	for _, f := range files {
		row, ok := rows[f]
		if !ok {
			t.Errorf("RECORD lacks %s", f)
			continue
		}
		data := readFile(t, filepath.Join(target, f))
		switch {
		case strings.HasSuffix(f, ".pyc"), f == "demo-2.0.dist-info/RECORD":
			if row != "," {
				t.Errorf("RECORD row of %s: %q, want no hash", f, row)
			}
		default:
			if want := fmt.Sprintf("%s,%d", recordHashOf(data), len(data)); row != want {
				t.Errorf("RECORD row of %s: %q, want %q", f, row, want)
			}
		}
	}
	// pip keeps the row of the wrapper it left out.
	if _, ok := rows["demo-2.0.data/scripts/demo"]; !ok {
		t.Errorf("RECORD lacks the row of the wheel's demo-2.0.data/scripts/demo")
	}
	if len(rows) != len(files)+1 {
		t.Errorf("RECORD has %d rows for %d files:\n%s", len(rows), len(files), record)
	}
	// The pyc file is what py_compile writes for the installed source.
	check, ok := runPython(t, os.Args[0], nil, "-I", "-c", `
import importlib.util, marshal, sys
src = sys.argv[1]
pyc = importlib.util.cache_from_source(src)
data = open(pyc, "rb").read()
assert data[:4] == importlib.util.MAGIC_NUMBER, data[:4]
code = marshal.loads(data[16:])
assert code.co_filename == src, code.co_filename
want = compile(open(src, "rb").read(), src, "exec", dont_inherit=True)
assert marshal.dumps(code) == marshal.dumps(want)
print("ok")
`, filepath.Join(target, "demo", "cli.py"))
	if !ok || strings.TrimSpace(check) != "ok" {
		t.Errorf("pyc check: %s", check)
	}

	// --no-compile writes no pyc files.
	target2 := filepath.Join(e.dir, "nocompile")
	if out, ok := e.run("--no-compile", "-q", "--target", target2, lock); !ok || out != "" {
		t.Fatalf("--no-compile -q: ok=%v output %q", ok, out)
	}
	for _, f := range listTree(t, target2) {
		if strings.HasSuffix(f, ".pyc") {
			t.Errorf("--no-compile wrote %s", f)
		}
	}
}

func TestInstallRefusesBadArchives(t *testing.T) {
	e := newInstallEnv(t)
	good := testWheel{name: "good", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "good.py", data: "\n"}}}
	goodPkg := e.wheelPackage("good", "1.0", "", good)
	cases := []struct {
		name, pkg, want string
	}{
		{"hash mismatch", func() string {
			w := testWheel{name: "bad", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "bad.py", data: "\n"}}}
			data := w.bytes(t)
			e.files[w.filename()] = data
			return fmt.Sprintf("name = \"bad\"\nversion = \"1.0\"\nwheels = [{ url = \"%s/%s\", hashes = { sha256 = \"%s\" } }]",
				e.srv.URL, w.filename(), strings.Repeat("0", 64))
		}(), "the sha256 of"},
		{"size mismatch", func() string {
			w := testWheel{name: "bad", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "bad.py", data: "\n"}}}
			data := w.bytes(t)
			e.files[w.filename()] = data
			return fmt.Sprintf("name = \"bad\"\nversion = \"1.0\"\nwheels = [{ url = \"%s/%s\", size = 3, hashes = { sha256 = \"%s\" } }]",
				e.srv.URL, w.filename(), sha256Hex(data))
		}(), "bytes, but the lock file says 3"},
		{"missing sha256", func() string {
			w := testWheel{name: "bad", version: "1.1", tag: "py3-none-any", files: []wheelFile{{name: "bad.py", data: "\n"}}}
			data := w.bytes(t)
			e.files[w.filename()] = data
			return fmt.Sprintf("name = \"bad\"\nversion = \"1.1\"\nwheels = [{ url = \"%s/%s\", hashes = { md5 = \"0\" } }]",
				e.srv.URL, w.filename())
		}(), "gives no sha256"},
		{"escaping member", e.wheelPackage("bad", "1.2", "", testWheel{name: "bad", version: "1.2", tag: "py3-none-any",
			files: []wheelFile{{name: "bad.py", data: "\n"}}, raw: []wheelFile{{name: "../escape.py", data: "x\n"}}}), "outside the target directory"},
		{"absolute member", e.wheelPackage("bad", "1.3", "", testWheel{name: "bad", version: "1.3", tag: "py3-none-any",
			files: []wheelFile{{name: "bad.py", data: "\n"}}, raw: []wheelFile{{name: "/tmp/escape.py", data: "x\n"}}}), "outside the target directory"},
		{"data escape", e.wheelPackage("bad", "1.4", "", testWheel{name: "bad", version: "1.4", tag: "py3-none-any",
			files: []wheelFile{{name: "bad-1.4.data/data/../../x.py", data: "\n"}}}), "outside the target directory"},
		{"RECORD hash", e.wheelPackage("bad", "1.5", "", testWheel{name: "bad", version: "1.5", tag: "py3-none-any", badRecord: true,
			files: []wheelFile{{name: "bad.py", data: "\n"}}}), "differs from the one in its RECORD"},
		{"not found", fmt.Sprintf("name = \"bad\"\nversion = \"1.7\"\nwheels = [{ url = \"%s/bad-1.7-py3-none-any.whl\", hashes = { sha256 = \"%s\" } }]",
			e.srv.URL, strings.Repeat("1", 64)), "HTTP 404"},
		{"sdist only", func() string {
			e.files["bad-1.6.tar.gz"] = []byte("not really")
			return fmt.Sprintf("name = \"bad\"\nversion = \"1.6\"\nsdist = { url = \"%s/bad-1.6.tar.gz\", hashes = { sha256 = \"%s\" } }",
				e.srv.URL, sha256Hex([]byte("not really")))
		}(), "--allow-sdist"},
	}
	for _, c := range cases {
		lock := e.lock("pylock."+strings.ReplaceAll(c.name, " ", "-")+".toml", "", goodPkg, c.pkg)
		target := filepath.Join(e.dir, "t-"+strings.ReplaceAll(c.name, " ", "-"))
		out, ok := e.run("--target", target, lock)
		if ok || !strings.Contains(out, c.want) {
			t.Errorf("%s: ok=%v, output %q, want an error with %q", c.name, ok, out, c.want)
		}
		// Nothing is installed, not even the good package before it.
		if files := listTree(t, target); len(files) != 0 {
			t.Errorf("%s: files were installed: %v", c.name, files)
		}
	}
	// No download stays in the cache but the good ones.
	assertNoPartialDownloads(t, e.cache)
	// --allow-sdist hands the sdist to pip, which this environment lacks.
	lock := e.lock("pylock.sdist.toml", "", goodPkg, cases[len(cases)-1].pkg)
	out, ok := e.run("--allow-sdist", "--target", filepath.Join(e.dir, "sdist"), lock)
	if ok || !strings.Contains(out, "needs pip") {
		t.Errorf("--allow-sdist without pip: ok=%v, output %q", ok, out)
	}
}

func TestInstallCacheAndOffline(t *testing.T) {
	e := newInstallEnv(t)
	w := testWheel{name: "cached", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "cached.py", data: "\n"}}}
	lock := e.lock("pylock.toml", "", e.wheelPackage("cached", "1.0", "", w))
	// --offline with an empty cache fails without a request.
	out, ok := e.run("--offline", "--target", filepath.Join(e.dir, "t0"), lock)
	if ok || !strings.Contains(out, "not in the cache") || e.requests.Load() != 0 {
		t.Errorf("--offline with an empty cache: ok=%v, %d requests, output %q", ok, e.requests.Load(), out)
	}
	if out, ok := e.run("-v", "--target", filepath.Join(e.dir, "t1"), lock); !ok || !strings.Contains(out, "downloaded") {
		t.Fatalf("first install: ok=%v output %q", ok, out)
	}
	if n := e.requests.Load(); n != 1 {
		t.Errorf("first install made %d requests, want 1", n)
	}
	e.srv.Close()
	out, ok = e.run("-v", "--offline", "--target", filepath.Join(e.dir, "t2"), lock)
	if !ok || !strings.Contains(out, "from the cache") {
		t.Fatalf("--offline install from the cache: ok=%v output %q", ok, out)
	}
	out, ok = e.run("-v", "--target", filepath.Join(e.dir, "t3"), lock)
	if !ok || !strings.Contains(out, "from the cache") {
		t.Fatalf("install from the cache: ok=%v output %q", ok, out)
	}
	// A damaged file of the cache is not used.
	var cached []string
	filepath.Walk(e.cache, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			cached = append(cached, p)
		}
		return nil
	})
	if len(cached) != 1 || filepath.Base(cached[0]) != sha256Hex(w.bytes(t)) {
		t.Fatalf("the cache holds %v", cached)
	}
	os.WriteFile(cached[0], []byte("damaged"), 0o644)
	out, ok = e.run("--offline", "--target", filepath.Join(e.dir, "t4"), lock)
	if ok || !strings.Contains(out, "not in the cache") {
		t.Errorf("a damaged cache: ok=%v output %q", ok, out)
	}
	// --no-cache neither reads nor fills it.
	os.RemoveAll(e.cache)
	out, ok = e.run("--no-cache", "--offline", lock)
	if ok || !strings.Contains(out, "--offline") {
		t.Errorf("--no-cache --offline: ok=%v output %q", ok, out)
	}
	// A local path, relative to the lock file.
	os.WriteFile(filepath.Join(e.dir, w.filename()), w.bytes(t), 0o644)
	lockPath := e.lock("pylock.path.toml", "", fmt.Sprintf("name = \"cached\"\nversion = \"1.0\"\nwheels = [{ path = %q, hashes = { sha256 = %q } }]",
		w.filename(), sha256Hex(w.bytes(t))))
	if out, ok := e.run("--no-cache", "--target", filepath.Join(e.dir, "t5"), lockPath); !ok {
		t.Errorf("a local path: %s", out)
	}
	if exists(e.cache) {
		t.Errorf("--no-cache made the cache")
	}
	if !exists(filepath.Join(e.dir, "t5", "cached.py")) {
		t.Errorf("the local wheel was not installed")
	}
}

func TestInstallReplacesAndRollsBack(t *testing.T) {
	e := newInstallEnv(t)
	v1 := testWheel{name: "rep", version: "1.0", tag: "py3-none-any",
		files: []wheelFile{
			{name: "rep/__init__.py", data: "V = 1\n"},
			{name: "rep/old_only.py", data: "\n"},
		},
		entryPoints: "[console_scripts]\nrep-old = rep:main\n"}
	v2 := testWheel{name: "rep", version: "2.0", tag: "py3-none-any",
		files: []wheelFile{
			{name: "rep/__init__.py", data: "V = 2\n"},
			{name: "rep/new_only.py", data: "\n"},
		},
		entryPoints: "[console_scripts]\nrep-new = rep:main\n"}
	other := testWheel{name: "other", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "other.py", data: "\n"}}}
	lock1 := e.lock("pylock.v1.toml", "", e.wheelPackage("rep", "1.0", "", v1))
	lock2 := e.lock("pylock.v2.toml", "", e.wheelPackage("other", "1.0", "", other), e.wheelPackage("rep", "2.0", "", v2))
	target := filepath.Join(e.dir, "target")
	if out, ok := e.run("--target", target, lock1); !ok {
		t.Fatalf("install of 1.0: %s", out)
	}
	before := listTree(t, target)
	// A file that RECORD does not list stays, with its directory.
	os.WriteFile(filepath.Join(target, "rep", "mine.txt"), []byte("mine"), 0o644)

	// A failure while the second package moves into place leaves the
	// first package installed, and 1.0 of the second as it was.
	out, ok := e.runWith([]string{"_OROCHI_INSTALL_FAIL_PACKAGE=rep", "_OROCHI_INSTALL_FAIL_AFTER=2"}, "--target", target, lock2)
	if ok || !strings.Contains(out, "injected failure") || !strings.Contains(out, "installed before the error: other 1.0") {
		t.Fatalf("injected failure: ok=%v output %q", ok, out)
	}
	after := listTree(t, target)
	var withoutOther []string
	for _, f := range after {
		if !strings.HasPrefix(f, "other") && f != "rep/mine.txt" && f != "__pycache__/other.orochi-315.pyc" {
			withoutOther = append(withoutOther, f)
		}
	}
	if strings.Join(withoutOther, "\n") != strings.Join(before, "\n") {
		t.Errorf("after the failure:\n%s\nwant:\n%s", strings.Join(withoutOther, "\n"), strings.Join(before, "\n"))
	}
	if got := readFile(t, filepath.Join(target, "rep", "__init__.py")); got != "V = 1\n" {
		t.Errorf("rep/__init__.py is %q after the failure", got)
	}
	for _, f := range after {
		if strings.Contains(f, ".~orochi-") || strings.Contains(f, ".orochi-install-") {
			t.Errorf("a leftover of the failed install: %s", f)
		}
	}

	out, ok = e.run("-v", "--target", target, lock2)
	if !ok || !strings.Contains(out, "~ rep 1.0 -> 2.0") || !strings.Contains(out, "= other 1.0 (already installed)") {
		t.Fatalf("replacing 1.0: ok=%v output %q", ok, out)
	}
	files := strings.Join(listTree(t, target), "\n")
	for _, gone := range []string{"rep/old_only.py", "rep/__pycache__/old_only.orochi-315.pyc", "bin/rep-old", "rep-1.0.dist-info/RECORD"} {
		if strings.Contains(files, gone) {
			t.Errorf("%s of 1.0 is still installed", gone)
		}
	}
	for _, kept := range []string{"rep/new_only.py", "bin/rep-new", "rep-2.0.dist-info/RECORD", "rep/mine.txt"} {
		if !strings.Contains(files, kept) {
			t.Errorf("%s is missing", kept)
		}
	}
	// The same version is left alone.
	out, ok = e.run("--target", target, lock2)
	if !ok || !strings.Contains(out, "Nothing to install: 2 packages are already installed") {
		t.Errorf("the same versions again: ok=%v output %q", ok, out)
	}
	// --dry-run changes nothing.
	out, ok = e.run("--dry-run", "--target", target, lock1)
	if !ok || !strings.Contains(out, "~ rep 2.0 -> 1.0") || !exists(filepath.Join(target, "rep-2.0.dist-info")) {
		t.Errorf("--dry-run: ok=%v output %q", ok, out)
	}
}

// currentUmask returns the umask, which the child processes inherit.
func currentUmask() os.FileMode {
	m := syscall.Umask(0)
	syscall.Umask(m)
	return os.FileMode(m)
}

// assertNoPartialDownloads fails when the cache holds a temporary file of
// a download.
func assertNoPartialDownloads(t *testing.T, cache string) {
	t.Helper()
	filepath.Walk(cache, func(p string, info os.FileInfo, err error) error {
		if err == nil && strings.HasPrefix(info.Name(), ".download-") {
			t.Errorf("a partial download stays in the cache: %s", p)
		}
		return nil
	})
}

// Ctrl-C while the downloads run stops orochi.install at once: the
// downloads stop, their files are removed and nothing is installed.
func TestInstallInterrupted(t *testing.T) {
	e := newInstallEnv(t)
	fast := testWheel{name: "fast", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "fast.py", data: "\n"}}}
	slow := testWheel{name: "slow", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "slow.py", data: strings.Repeat("# padding\n", 20000)}}}
	data := slow.bytes(t)
	slowPkg := "name = \"slow\"\nversion = \"1.0\"\nwheels = [" + e.add("slow/"+slow.filename(), data) + "]"
	lock := e.lock("pylock.toml", "", e.wheelPackage("fast", "1.0", "", fast), slowPkg)
	target := filepath.Join(e.dir, "target")
	cmd := cpytest.Child(t, os.Args[0], "-m", "orochi.install", "--cache-dir", e.cache, "--target", target, lock)
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1", "PYTHONDONTWRITEBYTECODE=1")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-e.slowStarted:
	case err := <-done:
		t.Fatalf("orochi.install ended before the download: %v, %s", err, out.String())
	}
	cmd.Process.Signal(os.Interrupt)
	var err error
	select {
	case err = <-done:
	case <-time.After(time.Minute):
		cmd.Process.Kill()
		<-done
		t.Fatalf("orochi.install went on after SIGINT: %s", out.String())
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 130 || !strings.Contains(out.String(), "interrupted") {
		t.Errorf("after SIGINT: %v, output %q", err, out.String())
	}
	assertNoPartialDownloads(t, e.cache)
	if files := listTree(t, target); len(files) != 0 {
		t.Errorf("files were installed: %v", files)
	}
}

// A package that the lock gives only as an sdist needs no --allow-sdist
// when its locked version is installed already; another version does.
func TestInstallKeepsInstalledSdistPackage(t *testing.T) {
	e := newInstallEnv(t)
	w := testWheel{name: "sd", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "sd.py", data: "\n"}}}
	target := filepath.Join(e.dir, "target")
	if out, ok := e.run("--target", target, e.lock("pylock.wheel.toml", "", e.wheelPackage("sd", "1.0", "", w))); !ok {
		t.Fatalf("install of the wheel: %s", out)
	}
	sdist := func(version string) string {
		data := []byte("sdist " + version)
		name := "sd-" + version + ".tar.gz"
		e.files[name] = data
		return fmt.Sprintf("name = \"sd\"\nversion = %q\nsdist = { url = \"%s/%s\", hashes = { sha256 = %q } }", version, e.srv.URL, name, sha256Hex(data))
	}
	out, ok := e.run("--target", target, e.lock("pylock.sdist.toml", "", sdist("1.0")))
	if !ok || !strings.Contains(out, "Nothing to install: 1 packages are already installed") {
		t.Errorf("the installed version: ok=%v, output %q", ok, out)
	}
	out, ok = e.run("--target", target, e.lock("pylock.sdist2.toml", "", sdist("2.0")))
	if ok || !strings.Contains(out, "sd 2.0") || !strings.Contains(out, "--allow-sdist") {
		t.Errorf("another version: ok=%v, output %q", ok, out)
	}
}

// pip builds and installs an sdist from a lock file of that package alone,
// whose sdist is the checked file next to it, so that it does not fetch it
// again and records what it records for the package of the whole lock: no
// direct_url.json, REQUESTED, and a RECORD of the files.
func TestInstallSdistWithPip(t *testing.T) {
	e := newInstallEnv(t)
	sdist := makeSdist(t)
	lock := e.lock("pylock.toml", "", fmt.Sprintf("name = \"sdpkg\"\nversion = \"1.0\"\nsdist = %s", e.add("sdpkg-1.0.tar.gz", sdist)))
	venv := filepath.Join(e.dir, "venv")
	if out, ok := runPython(t, os.Args[0], nil, "-I", "-m", "venv", venv); !ok {
		t.Fatalf("venv: %s", out)
	}
	py := filepath.Join(venv, "bin", "python")
	// pip must not need an index: the backend is in the sdist.
	noIndex := []string{"PIP_INDEX_URL=" + e.srv.URL + "/simple/", "PIP_NO_CACHE_DIR=1"}
	out, ok := runPython(t, py, noIndex, "-m", "orochi.install", "-v", "--cache-dir", e.cache, "--allow-sdist", lock)
	if !ok {
		t.Fatalf("install: %s", out)
	}
	if !strings.Contains(out, "-r ") || !strings.Contains(out, "+ sdpkg 1.0 (built by pip from sdpkg-1.0.tar.gz)") {
		t.Errorf("output: %s", out)
	}
	if strings.Contains(out, "Downloading") {
		t.Errorf("pip downloaded: %s", out)
	}
	site, _ := filepath.Glob(filepath.Join(venv, "lib", "python3.*", "site-packages"))
	if len(site) != 1 {
		t.Fatalf("site-packages: %v", site)
	}
	info := filepath.Join(site[0], "sdpkg-1.0.dist-info")
	if exists(filepath.Join(info, "direct_url.json")) {
		t.Errorf("pip wrote direct_url.json: %s", readFile(t, filepath.Join(info, "direct_url.json")))
	}
	if !exists(filepath.Join(info, "REQUESTED")) {
		t.Errorf("no REQUESTED")
	}
	record := readFile(t, filepath.Join(info, "RECORD"))
	for _, row := range []string{"sdpkg.py,", "sdpkg-1.0.dist-info/METADATA,", "sdpkg-1.0.dist-info/RECORD,,", "sdpkg-1.0.dist-info/REQUESTED,"} {
		if !strings.Contains(record, row) {
			t.Errorf("RECORD lacks %q:\n%s", row, record)
		}
	}
	if strings.Contains(record, "direct_url.json") {
		t.Errorf("RECORD lists direct_url.json:\n%s", record)
	}
	// The lock's sdist package installed again: nothing to do, also
	// without --allow-sdist.
	if out, ok := runPython(t, py, noIndex, "-m", "orochi.install", "--cache-dir", e.cache, lock); !ok || !strings.Contains(out, "Nothing to install") {
		t.Errorf("again: ok=%v, %s", ok, out)
	}
}

// makeSdist returns an sdist of the package sdpkg 1.0 whose build backend
// is in the sdist (backend-path), so that pip builds it without an index.
func makeSdist(t *testing.T) []byte {
	t.Helper()
	backend := `import base64, hashlib, os, zipfile
def _h(b):
    return "sha256=" + base64.urlsafe_b64encode(hashlib.sha256(b).digest()).rstrip(b"=").decode()
META = "Metadata-Version: 2.1\nName: sdpkg\nVersion: 1.0\n"
def get_requires_for_build_wheel(config_settings=None):
    return []
def build_wheel(wheel_directory, config_settings=None, metadata_directory=None):
    name = "sdpkg-1.0-py3-none-any.whl"
    files = {
        "sdpkg.py": b"VALUE = 1\n",
        "sdpkg-1.0.dist-info/METADATA": META.encode(),
        "sdpkg-1.0.dist-info/WHEEL": b"Wheel-Version: 1.0\nGenerator: test\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
    }
    record = "".join(f"{k},{_h(v)},{len(v)}\n" for k, v in files.items()) + "sdpkg-1.0.dist-info/RECORD,,\n"
    files["sdpkg-1.0.dist-info/RECORD"] = record.encode()
    with zipfile.ZipFile(os.path.join(wheel_directory, name), "w") as z:
        for k, v in files.items():
            z.writestr(k, v)
    return name
`
	files := map[string]string{
		"sdpkg-1.0/pyproject.toml": "[build-system]\nrequires = []\nbuild-backend = \"backend\"\nbackend-path = [\".\"]\n",
		"sdpkg-1.0/backend.py":     backend,
		"sdpkg-1.0/PKG-INFO":       "Metadata-Version: 2.1\nName: sdpkg\nVersion: 1.0\n",
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		data := files[name]
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg})
		tw.Write([]byte(data))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// The command that pip runs takes the lock file of the sdist alone, whose
// sdist is the file next to it with the lock's hash.
func TestInstallPipCommandOfSdist(t *testing.T) {
	src := `import argparse, sys, tomllib
from orochi.install import _pip_command, _sdist_lock
from orochi._packaging import pylock
a = argparse.Namespace(target="t", no_compile=True, offline=True, no_cache=True, verbose=False)
cmd = _pip_command("/tmp/x/pylock.toml", a)
assert cmd[:6] == [sys.executable, "-m", "pip", "install", "--no-deps", "--disable-pip-version-check"], cmd
assert cmd[-2:] == ["-r", "/tmp/x/pylock.toml"], cmd
assert "--no-index" in cmd and "--no-cache-dir" in cmd and "--no-compile" in cmd and "-q" in cmd, cmd
text = _sdist_lock({"name": "a-b", "version": "1.0", "filename": "a_b-1.0.tar.gz", "sha256": "0" * 64})
lock = pylock.Pylock.from_dict(tomllib.loads(text))
(pkg, dist), = lock.select()
assert pkg.name == "a-b" and str(pkg.version) == "1.0", pkg
assert isinstance(dist, pylock.PackageSdist) and dist.path == "a_b-1.0.tar.gz" and dist.hashes == {"sha256": "0" * 64}, dist
print("ok")
`
	out, ok := runPython(t, os.Args[0], nil, "-I", "-c", src)
	if !ok || strings.TrimSpace(out) != "ok" {
		t.Errorf("%s", out)
	}
}
