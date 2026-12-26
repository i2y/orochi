package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/gobuild"
)

// writeFile writes data to the file of the slash-separated path name in dir,
// and returns its path.
func writeFile(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestArgs checks the command lines that the command refuses.
func TestArgs(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "with -with"},
		{[]string{"-o", "x"}, "with -with"},
		{[]string{"-with", "example.com/x"}, "one of -o and -venv"},
		{[]string{"-with", "example.com/x", "-o", "x", "-venv", "y"}, "one of -o and -venv"},
		{[]string{"-with", "x", "-o", "x"}, "starts with ./"},
		{[]string{"-with", "example.com/x", "-with", "example.com/x@v1.0.0", "-o", "x"}, "given twice"},
		{[]string{"-o", "x", "example.com/x"}, "unexpected argument"},
		{[]string{"-version", "-o", "x"}, "no other flags"},
		{[]string{"-version", "-from-packages"}, "no other flags"},
		{[]string{"-from-packages", "-o", "x"}, "in the environment of -venv"},
		{[]string{"-from-packages"}, "in the environment of -venv"},
		{[]string{"-with", "example.com/x", "-o", "x", "-orochi", t.TempDir()}, "go.mod"},
	} {
		var stdout, stderr bytes.Buffer
		if status := run(c.args, &stdout, &stderr, nil); status == 0 || !strings.Contains(stderr.String(), c.want) || stdout.Len() != 0 {
			t.Errorf("%q: exit status %d, want an error with %q:\n%s%s", c.args, status, c.want, stdout.String(), stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	v, _ := gobuild.Version()
	if status := run([]string{"-version"}, &stdout, &stderr, nil); status != 0 || stdout.String() != "orochi-build "+v+"\n" {
		t.Errorf("-version: exit status %d, stdout %q, want the version %s", status, stdout.String(), v)
	}
	if status := run([]string{"-help"}, io.Discard, &stderr, nil); status != 0 || !strings.Contains(stderr.String(), "-venv dir") {
		t.Errorf("-help: exit status %d\n%s", status, stderr.String())
	}
}

// TestVenvInterpreter checks which file of a virtual environment -venv
// replaces.
func TestVenvInterpreter(t *testing.T) {
	if runtime.GOOS == "windows" {
		if _, err := venvInterpreter(t.TempDir()); err == nil {
			t.Error("-venv is implemented on Windows")
		}
		return
	}
	outside := writeFile(t, t.TempDir(), "python3.15", "")
	for _, c := range []struct {
		name, cfg string
		links     map[string]string // in bin; "" is a file
		want      string            // the name in bin, or the error after "error: "
	}{
		// orochi -m venv, and the venv module of a CPython.
		{"venv", "home = /x\nversion = 3.15.3\n", map[string]string{"python": "orochi", "python3": "orochi", "orochi": outside}, "orochi"},
		// virtualenv and uv.
		{"uv", "home = /x\nversion_info = 3.15.3\n", map[string]string{"python": outside, "python3": "python"}, "python"},
		{"absolute", "version = 3.15\n", map[string]string{"python": "BIN/python3", "python3": outside}, "python3"},
		// After a -venv, or an environment made with --copies.
		{"again", "Version=3.15.3\n", map[string]string{"python": "orochi", "orochi": ""}, "orochi"},
		{"3.14", "version = 3.14.6\n", map[string]string{"python": outside}, "error: Python 3.14.6"},
		{"3.150", "version = 3.150.0\n", map[string]string{"python": outside}, "error: Python 3.150.0"},
		{"no version", "home = /x\n", map[string]string{"python": outside}, "error: has no version"},
		{"loop", "version = 3.15.3\n", map[string]string{"python": "python3", "python3": "python"}, "error: lead nowhere"},
		{"no python", "version = 3.15.3\n", map[string]string{"python": "python3"}, "error: python3"},
		{"no environment", "", nil, "error: not a virtual environment"},
	} {
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		if err := os.Mkdir(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		if c.cfg != "" {
			writeFile(t, dir, "pyvenv.cfg", c.cfg)
		}
		for name, to := range c.links {
			if to == "" {
				writeFile(t, bin, name, "")
			} else if err := os.Symlink(strings.Replace(to, "BIN", bin, 1), filepath.Join(bin, name)); err != nil {
				t.Fatal(err)
			}
		}
		got, err := venvInterpreter(dir)
		if want, isErr := strings.CutPrefix(c.want, "error: "); isErr {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %q, error %v, want one with %q", c.name, got, err, want)
			}
		} else if err != nil || got != filepath.Join(bin, c.want) {
			t.Errorf("%s: %q, %v, want %s", c.name, got, err, c.want)
		}
	}
}

// moduleProxy makes a module proxy of modules, whose keys are module@version
// and whose values are the files, and returns the environment of a go command
// that has these modules alone.
func moduleProxy(t *testing.T, modules map[string]map[string]string) []string {
	t.Helper()
	root := t.TempDir()
	versions := map[string]string{}
	for name, files := range modules {
		module, version, _ := strings.Cut(name, "@")
		at := module + "/@v/" + version
		versions[module] += version + "\n"
		writeFile(t, root, at+".info", `{"Version":"`+version+`","Time":"2026-01-01T00:00:00Z"}`)
		writeFile(t, root, at+".mod", files["go.mod"])
		var data bytes.Buffer
		w := zip.NewWriter(&data)
		for file, text := range files {
			f, err := w.Create(name + "/" + file)
			if err != nil {
				t.Fatal(err)
			}
			io.WriteString(f, text)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		writeFile(t, root, at+".zip", data.String())
	}
	for module, list := range versions {
		writeFile(t, root, module+"/@v/list", list)
	}
	url := "file://" + filepath.ToSlash(root)
	if runtime.GOOS == "windows" {
		url = "file:///" + filepath.ToSlash(root)
	}
	return append(os.Environ(), "GOPROXY="+url, "GOSUMDB=off", "GONOPROXY=", "GOPRIVATE=", "GOTOOLCHAIN=local",
		// The files of the module cache are read-only, which t.TempDir could
		// not remove.
		"GOMODCACHE="+t.TempDir(), "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -modcacherw"))
}

// fakeOrochi is a module of the path of orochi whose command prints its version
// and the names of its modules.
func fakeOrochi(version string) map[string]string {
	return map[string]string{
		"go.mod":    "module github.com/i2y/orochi\n\ngo 1.27\n",
		"orochi.go": "package orochi\n\ntype Module struct{ Name string }\n",
		"command/command.go": `package command

import "github.com/i2y/orochi"

func Main(modules ...*orochi.Module) {
	print("` + version + `")
	for _, m := range modules {
		print(" ", m.Name)
	}
	println()
}
`,
	}
}

// fakeExtension is a module with a package fastgeo in it that requires orochi
// at a version.
func fakeExtension(module, orochi, name string) map[string]string {
	return map[string]string{
		"go.mod":             "module " + module + "\n\ngo 1.27\n\nrequire github.com/i2y/orochi " + orochi + "\n",
		"fastgeo/fastgeo.go": "package fastgeo\n\nimport \"github.com/i2y/orochi\"\n\nvar Module = &orochi.Module{Name: \"" + name + "\"}\n",
		"empty/empty.go":     "package empty\n",
		"other/other.go":     "package other\n\nvar Module = \"other\"\n",
	}
}

// TestVersions builds with a small module in the place of orochi: the versions
// of the packages of -with, and an extension that asks for another version of
// orochi than orochi-build has.
func TestVersions(t *testing.T) {
	if testing.Short() {
		t.Skip("builds Go programs")
	}
	env := moduleProxy(t, map[string]map[string]string{
		"github.com/i2y/orochi@v1.0.0": fakeOrochi("v1.0.0"),
		"github.com/i2y/orochi@v1.1.0": fakeOrochi("v1.1.0"),
		"example.com/geo@v0.1.0":       fakeExtension("example.com/geo", "v1.0.0", "geo-0.1.0"),
		"example.com/geo@v0.2.0":       fakeExtension("example.com/geo", "v1.0.0", "geo-0.2.0"),
		"example.com/new@v0.1.0":       fakeExtension("example.com/new", "v1.1.0", "new"),
	})
	dir := t.TempDir()
	for name, data := range fakeExtension("example.com/local", "v1.0.0", "local") {
		writeFile(t, dir, "local/"+name, data)
	}
	for name, data := range fakeExtension("example.com/ahead", "v1.1.0", "ahead") {
		writeFile(t, dir, "ahead/"+name, data)
	}
	local := filepath.Join(dir, "local", "fastgeo")
	ahead := filepath.Join(dir, "ahead", "fastgeo")
	replacing := filepath.Join(dir, "local", "go.mod")
	for _, c := range []struct {
		name string
		with []string
		want string // the output of the binary, or the error after "error: "
	}{
		{"versions", []string{"example.com/geo/fastgeo@v0.1.0", local}, "v1.0.0 geo-0.1.0 local\n"},
		{"latest", []string{local, "example.com/geo/fastgeo"}, "v1.0.0 local geo-0.2.0\n"},
		{"a later orochi", []string{"example.com/geo/fastgeo", "example.com/new/fastgeo"},
			"error: example.com/new@v0.1.0 requires github.com/i2y/orochi v1.1.0, and this orochi-build builds with v1.0.0"},
		{"a later orochi for a directory", []string{ahead},
			"error: example.com/ahead (-with " + gobuild.ShellQuote(ahead) + ") requires github.com/i2y/orochi v1.1.0, and"},
		{"no such version", []string{"example.com/geo/fastgeo@v0.9.0"}, "error: go get: "},
		{"no Module", []string{"example.com/geo/empty"}, "error: go build: exit status 1: the package example.com/geo/empty must have a variable Module"},
		{"another Module", []string{local, "example.com/geo/other"}, "error: go build: exit status 1: the package example.com/geo/other must have a variable Module"},
	} {
		var stderr bytes.Buffer
		cfg, err := parseArgs(append([]string{"-o", filepath.Join(dir, "out.exe")}, withFlags(c.with)...), &stderr)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		cfg.version, cfg.fetchable, cfg.env = "v1.0.0", true, env
		err = build(cfg)
		if want, isErr := strings.CutPrefix(c.want, "error: "); isErr {
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("%s: error %v, want %q\n%s", c.name, err, want, stderr.String())
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v\n%s", c.name, err, stderr.String())
			continue
		}
		out, err := exec.Command(filepath.Join(dir, "out.exe")).CombinedOutput()
		if err != nil || string(out) != c.want {
			t.Errorf("%s: the binary printed %q, %v, want %q", c.name, out, err, c.want)
		}
	}

	// The replace directives of an extension do not count: orochi-build says so,
	// but for one of orochi.
	data, err := os.ReadFile(replacing)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "local/go.mod", string(data)+"\nreplace example.com/other => ../other\n\nreplace github.com/i2y/orochi => ../orochi\n")
	var stderr bytes.Buffer
	cfg, err := parseArgs([]string{"-o", filepath.Join(dir, "out.exe"), "-with", local}, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	cfg.version, cfg.fetchable, cfg.env = "v1.0.0", true, env
	if err := build(cfg); err != nil {
		t.Errorf("an extension with replace directives: %v\n%s", err, stderr.String())
	}
	if want := "the replace directives of " + replacing + " do not apply to the build: example.com/other\n"; !strings.Contains(stderr.String(), want) {
		t.Errorf("no %q in\n%s", want, stderr.String())
	}
}

// withFlags returns the flags -with of args.
func withFlags(args []string) []string {
	var flags []string
	for _, arg := range args {
		flags = append(flags, "-with", arg)
	}
	return flags
}

// TestBinary builds the orochi command with the extension modules of testdata,
// as a file and as the interpreter of a virtual environment, twice.
func TestBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the orochi command")
	}
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GOPROXY=off")
	builds := func(args ...string) {
		t.Helper()
		var stderr bytes.Buffer
		if status := run(append(args, "-orochi", repo), io.Discard, &stderr, env); status != 0 {
			t.Fatalf("orochi-build %s: exit status %d\n%s", args, status, stderr.String())
		}
	}
	python := func(name, code string) string {
		t.Helper()
		out, err := cpytest.Child(t, name, "-c", code).CombinedOutput()
		if err != nil {
			t.Fatalf("%s -c %q: %v\n%s", name, code, err, out)
		}
		return string(out)
	}
	const imports = `
import sys
for name in 'fastgeo', 'shapes':
    try:
        print(name, __import__(name).__spec__.origin)
    except ImportError as e:
        print(e)
print(sys.prefix != sys.base_prefix)
`
	exe := filepath.Join(t.TempDir(), "orochi.exe")
	builds("-with", "./testdata/fastgeo", "-o", exe)
	if got, want := python(exe, imports), "fastgeo embedded\nNo module named 'shapes'\nFalse\n"; got != want {
		t.Errorf("the binary printed %q, want %q", got, want)
	}
	if got, want := python(exe, "import fastgeo\np = fastgeo.Point(6, 7)\nprint(fastgeo.area(p.x, p.y))"), "42\n"; got != want {
		t.Errorf("fastgeo.area printed %q, want %q", got, want)
	}
	// The paths of the checkout and of the extension are not in the binary.
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(repo)) {
		t.Errorf("the binary has the path %s", repo)
	}
	if runtime.GOOS == "windows" {
		return
	}

	venv := filepath.Join(t.TempDir(), "venv")
	if out, err := cpytest.Child(t, exe, "-m", "venv", "--without-pip", venv).CombinedOutput(); err != nil {
		t.Fatalf("-m venv: %v\n%s", err, out)
	}
	bin := filepath.Join(venv, "bin")
	for _, c := range []struct {
		with []string
		want string
	}{
		{[]string{"./testdata/fastgeo", "./testdata/fastgeo/shapes"}, "fastgeo embedded\nshapes embedded\nTrue\n"},
		{[]string{"./testdata/fastgeo/shapes"}, "No module named 'fastgeo'\nshapes embedded\nTrue\n"},
	} {
		builds(append([]string{"-venv", venv}, withFlags(c.with)...)...)
		for _, name := range []string{"python", "python3"} {
			if got := python(filepath.Join(bin, name), imports); got != c.want {
				t.Errorf("%s: %s printed %q, want %q", c.with, name, got, c.want)
			}
		}
	}
	left, err := filepath.Glob(filepath.Join(bin, ".orochi-build-*"))
	if err != nil || len(left) != 0 {
		t.Errorf("the builds left %s, %v", left, err)
	}
	// The binary that made the environment is as it was.
	if got, want := python(exe, imports), "fastgeo embedded\nNo module named 'shapes'\nFalse\n"; got != want {
		t.Errorf("after -venv, the first binary printed %q, want %q", got, want)
	}
}
