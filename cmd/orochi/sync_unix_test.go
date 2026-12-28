//go:build darwin || linux

package main

// Tests of python -m orochi.sync (internal/frozen/orochi/sync.py) with
// projects and wheels that the tests make: no network. Most run a script in
// place of uv, which writes down its arguments and gives the test's lock file.
// The last ones run the real uv where there is one, with a home directory and
// a cache of their own.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// fakeUV is the script. FAKE_CPYTHON is what it finds, FAKE_EXPORT the exit
// status of its export.
const fakeUV = `#!/bin/sh
echo "$@" >> "$FAKE_DIR/uv.log"
command=$1
while [ $# -gt 0 ]; do
	case "$1" in
	--output-file) output=$2; shift ;;
	--python) python=$2; shift ;;
	*) last=$1 ;;
	esac
	shift
done
case "$command" in
python) [ -n "$FAKE_CPYTHON" ] && echo "$FAKE_CPYTHON" || exit 2 ;;
venv) "$python" -I -m venv --without-pip "$last" ;;
export) [ -z "$FAKE_EXPORT" ] || { echo "uv says no" >&2; exit "$FAKE_EXPORT"; }
	cp "$FAKE_DIR/pylock.toml" "$output" ;;
esac
`

// syncEnv is a project in a directory of its own, with the environment
// variables of the commands.
type syncEnv struct {
	*installEnv
	project string
	env     []string
}

func newSyncEnv(t *testing.T, pyproject string) *syncEnv {
	t.Helper()
	e := &syncEnv{installEnv: newInstallEnv(t)}
	dir, err := filepath.EvalSymlinks(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	e.dir, e.project = dir, filepath.Join(dir, "project")
	for _, d := range []string{"home", "tmp", "bin", "project"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.write("bin/uv", fakeUV)
	if err := os.Chmod(filepath.Join(dir, "bin/uv"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.write("project/pyproject.toml", pyproject)
	// Not the variables of the test's own environment.
	e.env = []string{
		"PATH=" + filepath.Join(dir, "bin") + ":/usr/bin:/bin", "HOME=" + filepath.Join(dir, "home"),
		"XDG_CACHE_HOME=" + filepath.Join(dir, "home", ".cache"), "TMPDIR=" + filepath.Join(dir, "tmp"), "OROCHI_TEST_MAIN=1",
		"UV_CACHE_DIR=" + filepath.Join(dir, "uv-cache"), "UV_PYTHON_DOWNLOADS=never",
		"PIP_NO_INDEX=1", "PIP_NO_CACHE_DIR=1", "PIP_CONFIG_FILE=" + os.DevNull,
		"FAKE_DIR=" + dir, "FAKE_CPYTHON=/fake/python3",
	}
	return e
}

func (e *syncEnv) write(name, data string) {
	e.t.Helper()
	p := filepath.Join(e.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	os.Remove(p) // the python of an environment is a link to this program
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// python runs the program exe in the project, with more variables than e.env.
func (e *syncEnv) python(exe string, env []string, args ...string) (string, bool) {
	e.t.Helper()
	cmd := cpytest.Child(e.t, exe, args...)
	cmd.Dir = e.project
	cmd.Env = append(append([]string{}, e.env...), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

func (e *syncEnv) sync(env []string, args ...string) (string, bool) {
	e.t.Helper()
	return e.python(os.Args[0], env, append([]string{"-m", "orochi.sync"}, args...)...)
}

// mustSync syncs, and checks that the output has each of want.
func (e *syncEnv) mustSync(args []string, want ...string) string {
	e.t.Helper()
	out, ok := e.sync(nil, args...)
	if !ok {
		e.t.Fatalf("sync %v failed: %s", args, out)
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			e.t.Errorf("sync %v: no %q in\n%s", args, w, out)
		}
	}
	return out
}

// uvLog returns the commands of uv since the last call.
func (e *syncEnv) uvLog() string {
	e.t.Helper()
	p := filepath.Join(e.dir, "uv.log")
	data, _ := os.ReadFile(p)
	os.Remove(p)
	return string(data)
}

func (e *syncEnv) site() string {
	e.t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(e.project, ".venv/lib/python3.*/site-packages"))
	if len(dirs) != 1 {
		e.t.Fatalf("site-packages: %v", dirs)
	}
	return dirs[0]
}

// installed returns the .dist-info directories of the environment.
func (e *syncEnv) installed() string {
	e.t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(e.site(), "*.dist-info"))
	for i, d := range dirs {
		dirs[i] = strings.TrimSuffix(filepath.Base(d), ".dist-info")
	}
	return strings.Join(dirs, " ")
}

func (e *syncEnv) pure(name, version string, files ...string) string {
	w := testWheel{name: name, version: version, tag: "py3-none-any"}
	for _, f := range append(files, name+".py") {
		w.files = append(w.files, wheelFile{name: f, data: fmt.Sprintf("FROM = %q\n", name+" "+version)})
	}
	return e.wheelPackage(name, version, "", w)
}

const plainProject = "[project]\nname = \"app\"\nversion = \"0.1\"\nrequires-python = \">=3.11, <4\"\n"

func TestSyncArguments(t *testing.T) {
	e := newSyncEnv(t, plainProject)
	e.lock("pylock.toml", "", e.pure("aa", "1.0"))
	project := "--project " + e.project + " --format pylock.toml --no-emit-project --output-file OUT"
	find := "python find cpython>=3.11,<4\n"
	for _, c := range []struct {
		args, want string
		env        []string
	}{
		{"", "venv --no-project --python SELF " + e.project + "/.venv\n" + find + "export " + project + " --python /fake/python3\n", nil},
		{"--locked --extra x --extra y --group g --no-group h --no-dev", find + "export " + project + " --locked --python /fake/python3 --extra x --extra y --group g --no-group h --no-dev\n", nil},
		{"--all-extras --all-groups -q", find + "export -q " + project + " --python /fake/python3 --all-extras --all-groups\n", nil},
		{"--frozen --only-group g --offline", "export --offline " + project + " --frozen --only-group g\n", nil},
		{"--frozen", "export --offline " + project + " --frozen\n", []string{"UV_OFFLINE=1"}},
		{"--dry-run", find + "export " + project + " --locked --python /fake/python3\n", nil},
		{"", find + "export " + project + " --python SELF\n", []string{"FAKE_CPYTHON="}},
	} {
		out, ok := e.sync(c.env, strings.Fields(c.args)...)
		got := strings.ReplaceAll(e.uvLog(), os.Args[0], "SELF")
		for _, word := range strings.Fields(got) {
			if strings.HasSuffix(word, "/pylock.toml") {
				got = strings.ReplaceAll(got, word, "OUT")
			}
		}
		if !ok || got != c.want {
			t.Errorf("%s %v: ok=%v, uv ran with\n%swant\n%soutput %s", c.args, c.env, ok, got, c.want, out)
		}
		if strings.Contains(c.args, "-q") && out != "" {
			t.Errorf("-q: %s", out)
		}
		if noCPython := strings.Contains(out, "uv finds no CPython"); noCPython != (len(c.env) > 0 && c.env[0] == "FAKE_CPYTHON=") {
			t.Errorf("%s %v: output %s", c.args, c.env, out)
		}
	}
	// Without requires-python the CPython is not one above orochi's version.
	e.write("project/pyproject.toml", "[project]\nname = \"app\"\nversion = \"0.1\"\n")
	e.mustSync(nil, "Nothing to do")
	if log := e.uvLog(); !strings.HasPrefix(log, "python find cpython<3.") {
		t.Errorf("uv ran with\n%s", log)
	}
}

func TestSyncErrors(t *testing.T) {
	e := newSyncEnv(t, plainProject)
	e.lock("pylock.toml", "", e.pure("aa", "1.0"))
	check := func(env []string, args []string, want ...string) {
		t.Helper()
		out, ok := e.sync(env, args...)
		for _, w := range append(want, "orochi.sync: error: ") {
			if ok || !strings.Contains(out, w) || strings.Contains(out, "Traceback") {
				t.Errorf("%v %v: ok=%v, no %q in\n%s", env, args, ok, w, out)
			}
		}
	}
	check([]string{"PATH=/nonexistent"}, nil, "uv is not on PATH")
	check([]string{"UV=/no/uv"}, nil, "UV names /no/uv")
	if err := os.Mkdir(filepath.Join(e.dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	check(nil, []string{"--project", "../empty"}, "no pyproject.toml in "+e.dir+"/empty")
	check(nil, []string{"--project", "../none"}, "is not a directory")
	e.write("bad/pyproject.toml", "[project\n")
	check(nil, []string{"--project", "../bad"}, "is not valid TOML")
	e.write("ws/pyproject.toml", "[tool.uv.workspace]\nmembers = [\"m/*\"]\nexclude = [\"m/out\"]\n")
	e.write("ws/m/in/pyproject.toml", plainProject)
	e.write("ws/m/out/pyproject.toml", plainProject)
	check(nil, []string{"--project", "../ws/m/in"}, "is a member of the uv workspace "+e.dir+"/ws")
	if out, ok := e.sync(nil, "--project", "../ws/m/out", "--dry-run"); !ok {
		t.Errorf("a project that the workspace excludes: %s", out)
	}
	check([]string{"FAKE_CPYTHON="}, []string{"--locked"}, "it finds none", "--frozen")

	// Environments that are not orochi's stay as they are, and uv is not run.
	e.uvLog()
	venv := filepath.Join(e.project, ".venv")
	os.RemoveAll(venv)
	for _, c := range []struct{ python, cfg, want string }{
		{"#!/bin/sh\necho cpython 3.14 False\n", "home = /x\n", "is one of cpython 3.14, not of orochi 3."},
		{"#!/bin/sh\necho orochi 3.14 False\n", "home = /x\n", "is one of orochi 3.14, not of orochi 3."},
		{"#!/bin/sh\nexit 1\n", "home = /x\n", "does not run"},
		{"", "", "is not a virtual environment"},
	} {
		e.write("project/.venv/bin/python", c.python)
		os.Chmod(filepath.Join(venv, "bin/python"), 0o755)
		if c.cfg != "" {
			e.write("project/.venv/pyvenv.cfg", c.cfg)
		}
		before := strings.Join(listTree(t, venv), " ")
		check(nil, nil, venv, c.want, "UV_PROJECT_ENVIRONMENT")
		if after := strings.Join(listTree(t, venv), " "); after != before || readFile(t, filepath.Join(venv, "bin/python")) != c.python {
			t.Errorf("%s: the environment changed: %s", c.want, after)
		}
		os.RemoveAll(venv)
	}
	if log := e.uvLog(); log != "" {
		t.Errorf("uv ran: %s", log)
	}

	// Another environment, relative to the project.
	if out, ok := e.sync([]string{"UV_PROJECT_ENVIRONMENT=../other"}); !ok || !exists(filepath.Join(e.dir, "other/pyvenv.cfg")) || exists(venv) {
		t.Errorf("UV_PROJECT_ENVIRONMENT: ok=%v, %s", ok, out)
	}

	// Sources that the installer does not have.
	for _, c := range [][2]string{
		{"name = \"lib\"\ndirectory = { path = \"../lib\", editable = true }\n", "lib: the lock file has it from ../lib (directory)"},
		{"name = \"lib\"\nvcs = { type = \"git\", url = \"https://u:secret@example.com/lib\", commit-id = \"abc\" }\n", "(vcs)"},
	} {
		e.lock("pylock.toml", "", c[0])
		check(nil, nil, c[1], "orochi.sync installs no members")
		if out, _ := e.sync(nil); strings.Contains(out, "secret") {
			t.Errorf("the password of the URL is in the output: %s", out)
		}
	}
}

func TestSyncInstallsAndRemoves(t *testing.T) {
	e := newSyncEnv(t, plainProject)
	aa, bb := e.pure("aa", "1.0"), e.pure("bb", "1.0", "common/__init__.py")
	e.lock("pylock.toml", "", aa, bb)
	venv := filepath.Join(e.project, ".venv")

	out := e.mustSync([]string{"--dry-run"}, "Would make the environment "+venv, "+ aa 1.0", "Would install 2 packages")
	if exists(venv) || strings.Contains(out, "app") {
		t.Errorf("dry run: %s", out)
	}
	e.mustSync(nil, "Installed 2 packages")
	if out := e.mustSync(nil, "Nothing to do: "+venv); strings.Contains(out, "Installed") {
		t.Errorf("again: %s", out)
	}
	if out := e.mustSync([]string{"-q"}); out != "" {
		t.Errorf("-q: %s", out)
	}
	// pip stays, whoever installed it.
	e.write("project/.venv/lib/"+filepath.Base(filepath.Dir(e.site()))+"/site-packages/pip-1.0.dist-info/METADATA", "Name: pip\nVersion: 1.0\n")
	e.write("project/.venv/lib/"+filepath.Base(filepath.Dir(e.site()))+"/site-packages/pip-1.0.dist-info/RECORD", "pip-1.0.dist-info/METADATA,,\n")

	// The installation fails: nothing is removed.
	bad := testWheel{name: "bad", version: "1.0", tag: "py3-none-any"}
	e.lock("pylock.toml", "", aa, strings.Replace(e.wheelPackage("bad", "1.0", "", bad), sha256Hex(bad.bytes(t)), strings.Repeat("0", 64), 1))
	if out, ok := e.sync(nil); ok || strings.Contains(out, "- bb") || e.installed() != "aa-1.0 bb-1.0 pip-1.0" {
		t.Errorf("a wheel with another hash: ok=%v, %s\n%s", ok, out, e.installed())
	}
	// uv fails: the same.
	if out, ok := e.sync([]string{"FAKE_EXPORT=2"}); ok || !strings.Contains(out, "uv says no") || !strings.Contains(out, "uv did not export the lock file") || e.installed() != "aa-1.0 bb-1.0 pip-1.0" {
		t.Errorf("uv fails: ok=%v, %s\n%s", ok, out, e.installed())
	}

	// cc takes the place of bb, with a file of the same name.
	e.lock("pylock.toml", "", aa, e.pure("cc", "2.0", "common/__init__.py"))
	e.mustSync([]string{"--dry-run"}, "+ cc 2.0", "  - bb 1.0", "Would remove 1 package")
	if got := e.installed(); got != "aa-1.0 bb-1.0 pip-1.0" {
		t.Errorf("dry run: %s", got)
	}
	e.mustSync([]string{"--inexact"}, "Installed 1 package")
	if got := e.installed(); got != "aa-1.0 bb-1.0 cc-2.0 pip-1.0" {
		t.Errorf("--inexact: %s", got)
	}
	if out := e.mustSync(nil, "  - bb 1.0", "Removed 1 package"); strings.Contains(out, "Nothing to do") {
		t.Errorf("removal: %s", out)
	}
	if got := e.installed(); got != "aa-1.0 cc-2.0 pip-1.0" || exists(filepath.Join(e.site(), "bb.py")) {
		t.Errorf("after the removal: %s", got)
	}
	if got := readFile(t, filepath.Join(e.site(), "common/__init__.py")); got != "FROM = \"cc 2.0\"\n" {
		t.Errorf("the file that both packages had: %q", got)
	}
	// From the environment's own interpreter, and an empty lock file.
	e.lock("pylock.toml", "packages = []\n")
	if out, ok := e.python(filepath.Join(venv, "bin/python"), nil, "-m", "orochi.sync"); !ok || !strings.Contains(out, "Removed 2 packages") || e.installed() != "pip-1.0" {
		t.Errorf("an empty lock file: ok=%v, %s\n%s", ok, out, e.installed())
	}
}

// syncBackend is a build backend that writes a line for each build.
const syncBackend = `import os, zipfile
def make(directory, files):
    with open("builds.log", "a") as f:
        print(*files, file=f)
    if os.path.exists("fail"):
        raise RuntimeError("the build fails")
    info = "app-0.1.dist-info/"
    files = files | {info + "METADATA": "Metadata-Version: 2.1\nName: app\nVersion: 0.1\n",
        info + "WHEEL": "Wheel-Version: 1.0\nRoot-Is-Purelib: true\nTag: py3-none-any\n"}
    files[info + "RECORD"] = "".join(f"{name},,\n" for name in [*files, info + "RECORD"])
    with zipfile.ZipFile(os.path.join(directory, "app-0.1-py3-none-any.whl"), "w") as z:
        for name, data in files.items():
            z.writestr(name, data)
    return "app-0.1-py3-none-any.whl"
def build_wheel(directory, config_settings=None, metadata_directory=None):
    with open("src/app.py") as f:
        return make(directory, {"app.py": f.read()})
def build_editable(directory, config_settings=None, metadata_directory=None):
    return make(directory, {"app.pth": os.path.abspath("src")})
`

func syncProjectText(requires string) string {
	return plainProject + "[build-system]\nrequires = [" + requires + "]\nbuild-backend = \"backend\"\nbackend-path = [\"tools\"]\n"
}

func TestSyncProject(t *testing.T) {
	e := newSyncEnv(t, syncProjectText(""))
	e.write("project/tools/backend.py", syncBackend)
	e.write("project/src/app.py", "VALUE = 1\n")
	e.lock("pylock.toml", "", e.pure("aa", "1.0"))
	builds := func(want string) {
		t.Helper()
		data, _ := os.ReadFile(filepath.Join(e.project, "builds.log"))
		os.Remove(filepath.Join(e.project, "builds.log"))
		if string(data) != want {
			t.Errorf("builds: %q, want %q", data, want)
		}
	}
	where := func() string {
		out, _ := e.python(filepath.Join(e.project, ".venv/bin/python"), nil, "-I", "-c", "import app; print(app.__file__)")
		return strings.TrimSpace(out)
	}
	e.mustSync([]string{"--dry-run"}, "Would install the project app (editable)")
	builds("")
	// pip builds in an environment of its own, and with --offline in the project's.
	e.mustSync(nil, "Installed 1 package", "Installed the project app (editable)")
	builds("app.pth\n")
	if got := where(); got != filepath.Join(e.project, "src/app.py") {
		t.Errorf("app is %s", got)
	}
	e.mustSync(nil, "Nothing to do")
	builds("")
	e.write("project/pyproject.toml", syncProjectText("")+"# changed\n")
	e.mustSync([]string{"--offline"}, "Installed the project app (editable)")
	builds("app.pth\n")
	e.mustSync([]string{"--no-editable"}, "Installed the project app (a copy)")
	builds("app.py\n")
	if got := where(); got != filepath.Join(e.site(), "app.py") {
		t.Errorf("app is %s", got)
	}
	e.mustSync([]string{"--no-install-project"}, "  - app 0.1")
	builds("")
	if got := e.installed(); got != "aa-1.0" {
		t.Errorf("--no-install-project: %s", got)
	}
	e.write("project/pyproject.toml", syncProjectText("")+"[tool.uv]\npackage = false\n")
	e.mustSync(nil, "Nothing to do")
	builds("")

	// A build that fails, and one that needs what is not there: nothing is removed.
	e.lock("pylock.toml", "", e.pure("bb", "1.0"))
	e.write("project/pyproject.toml", syncProjectText(""))
	e.write("project/fail", "")
	if out, ok := e.sync(nil); ok || !strings.Contains(out, "orochi.sync: error: pip failed to build and install app") || e.installed() != "aa-1.0 bb-1.0" {
		t.Errorf("a build that fails: ok=%v, %s\n%s", ok, out, e.installed())
	}
	builds("app.pth\n")
	os.Remove(filepath.Join(e.project, "fail"))
	e.write("project/pyproject.toml", syncProjectText(`"bb>=1", "bb>=2", "maker[x]>=3; python_version >= '3'", "never; python_version < '3'"`))
	if out, ok := e.sync(nil, "--offline"); ok || !strings.Contains(out, "building app needs bb>=2, maker[x]>=3; python_version >= '3', which the environment does not have") || e.installed() != "aa-1.0 bb-1.0" {
		t.Errorf("a missing requirement: ok=%v, %s\n%s", ok, out, e.installed())
	}
	builds("")
	e.write("project/pyproject.toml", syncProjectText(`"bb>=1"`))
	e.mustSync([]string{"--offline"}, "Installed the project app", "  - aa 1.0")
	builds("app.pth\n")
	// The state file is one of the installed files, so pip removes it.
	if record := readFile(t, filepath.Join(e.site(), "app-0.1.dist-info/RECORD")); !strings.Contains(record, "app-0.1.dist-info/orochi_sync.json,,") {
		t.Errorf("RECORD: %s", record)
	}
}

// TestSyncSdist builds a package of the lock file, with the pip of the
// standard library, as the environment has none.
func TestSyncSdist(t *testing.T) {
	e := newSyncEnv(t, plainProject)
	e.lock("pylock.toml", "", "name = \"sdpkg\"\nversion = \"1.0\"\nsdist = "+e.add("sdpkg-1.0.tar.gz", makeSdist(t)))
	if out, ok := e.sync(nil); ok || !strings.Contains(out, "--allow-sdist") {
		t.Errorf("without --allow-sdist: ok=%v, %s", ok, out)
	}
	e.mustSync([]string{"--allow-sdist"}, "Installed 1 package")
	if got := e.installed(); got != "sdpkg-1.0" {
		t.Errorf("installed: %s", got)
	}
}

// realUV puts the uv of PATH in the place of the script, and wheels into the
// folder links, from which it resolves.
func (e *syncEnv) realUV(wheels ...testWheel) {
	e.t.Helper()
	uv, err := exec.LookPath("uv")
	if err != nil {
		if os.Getenv("CI") == "true" { // GitHub Actions, where tools/fetch-uv.sh fetches it
			e.t.Fatal("there is no uv on PATH")
		}
		e.t.Skip("there is no uv on PATH")
	}
	p := filepath.Join(e.dir, "bin/uv")
	os.Remove(p)
	if err := os.Symlink(uv, p); err != nil {
		e.t.Fatal(err)
	}
	e.env = append(e.env, "UV_OFFLINE=1")
	for _, w := range wheels {
		e.write("links/"+w.filename(), string(w.bytes(e.t)))
	}
}

func (e *syncEnv) uvTable() string {
	return "[tool.uv]\nno-index = true\nfind-links = [\"" + e.dir + "/links\"]\n"
}

// TestSyncSourcesWithUV checks the sources of [tool.uv.sources]: a wheel of
// the project's folder installs, a directory is an error.
func TestSyncSourcesWithUV(t *testing.T) {
	e := newSyncEnv(t, "")
	e.realUV()
	w := testWheel{name: "aa", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "aa.py"}}}
	e.write("project/wheels/"+w.filename(), string(w.bytes(t)))
	e.write("project/pyproject.toml", plainProject+"dependencies = [\"aa\"]\n"+e.uvTable()+"[tool.uv.sources]\naa = { path = \"wheels/"+w.filename()+"\" }\n")
	e.write("links/.keep", "")
	e.mustSync(nil, "Installed 1 package")
	if got, want := readFile(t, filepath.Join(e.site(), "aa-1.0.dist-info/direct_url.json")), "\"url\": \"file://"+e.project+"/wheels/"+w.filename()+"\""; !strings.Contains(got, want) {
		t.Errorf("direct_url.json: %s, want %s", got, want)
	}
	e.write("lib/pyproject.toml", "[project]\nname = \"lib\"\nversion = \"0.1\"\n[build-system]\nrequires = []\nbuild-backend = \"x\"\n")
	e.write("project/pyproject.toml", plainProject+"dependencies = [\"lib\"]\n"+e.uvTable()+"[tool.uv.sources]\nlib = { path = \"../lib\" }\n")
	if out, ok := e.sync(nil); ok || !strings.Contains(out, "orochi.sync installs no members of a workspace, local directories") {
		t.Errorf("a directory: ok=%v, %s", ok, out)
	}
}
