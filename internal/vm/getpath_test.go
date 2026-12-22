package vm

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// getpathHelperCall calls a helper of getpath.py with str and None
// arguments.
func getpathHelperCall(t *testing.T, ts *ThreadState, f func(*ThreadState, Value, *TupleObject) Value, args ...Value) Value {
	t.Helper()
	v := f(ts, NULL, asTuple(PyTuple_Pack(args...)))
	if v.IsNULL() {
		t.Fatalf("helper raised: %s", formatExceptionForPanic(ts))
	}
	return v
}

// getpathStr returns a str argument for TestGetpathHelpers.
func getpathStr(s string) Value { return PyUnicode_FromString(s) }

func TestGetpathHelpers(t *testing.T) {
	ts := newTestThreadState(t)

	join := func(args ...Value) string {
		v := getpathHelperCall(t, ts, getpath_joinpath, args...)
		return PyUnicode_AsUTF8(asStr(v))
	}
	sep := string(SEP)
	for _, test := range []struct {
		args []Value
		want string
	}{
		{[]Value{getpathStr("a"), getpathStr("b")}, "ab"},
		{[]Value{getpathStr("aa"), getpathStr("b")}, "aa" + sep + "b"},
		{[]Value{getpathStr("a" + sep), getpathStr("b")}, "a" + sep + "b"},
		{[]Value{getpathStr(sep), getpathStr("b")}, sep + "b"},
		// _Py_add_relfile adds the separator even when the relative
		// part is empty, but not after a one-byte dirname, and
		// _Py_normpath removes a trailing one.
		{[]Value{getpathStr("aa"), getpathStr("")}, "aa"},
		{[]Value{getpathStr("a"), getpathStr("")}, "a"},
		// The result is normalized (_Py_normpath).
		{[]Value{getpathStr("a" + sep + ".." + sep + "x"), getpathStr("y")}, "x" + sep + "y"},
		{[]Value{getpathStr("aa"), getpathStr("." + sep + "b" + sep + sep + "c" + sep)}, "aa" + sep + "b" + sep + "c"},
		{[]Value{getpathStr(sep + "aa" + sep + "b"), getpathStr("..")}, sep + "aa"},
		{[]Value{getpathStr(sep + "aa"), getpathStr(".")}, sep + "aa"},
		{[]Value{Py_None}, ""},
		// The last absolute part discards the ones before it.
		{[]Value{getpathStr("a"), getpathStr(sep + "b"), getpathStr("c"), getpathStr(sep + "d"), getpathStr("e")}, sep + "d" + sep + "e"},
		{[]Value{Py_None, getpathStr("aa"), Py_None, getpathStr("b")}, "aa" + sep + "b"},
	} {
		if got := join(test.args...); got != test.want {
			t.Errorf("joinpath: got %q, want %q", got, test.want)
		}
	}

	dir := t.TempDir()
	lines := filepath.Join(dir, "lines")
	if err := os.WriteFile(lines, []byte("one\r\ntwo\nthree"), 0o644); err != nil {
		t.Fatal(err)
	}
	v := getpathHelperCall(t, ts, getpath_readlines, getpathStr(lines))
	if got := reprOf(t, ts, v); got != "['one', 'two', 'three']" {
		t.Errorf("readlines: got %s", got)
	}

	// fread reads at most 32 KiB in CPython, so a file of exactly that
	// size fills the buffer and is rejected as possibly larger.
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(big, bytes.Repeat([]byte{'a'}, 32*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := getpath_readlines(ts, NULL, asTuple(PyTuple_Pack(getpathStr(big)))); !v.IsNULL() {
		t.Errorf("readlines of 32 KiB succeeded: %v", v)
	} else if !PyErr_ExceptionMatches(ts, PyExc_MemoryError) {
		t.Errorf("readlines of 32 KiB raised %s, want MemoryError", formatExceptionForPanic(ts))
	} else {
		PyErr_Clear(ts)
	}

	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink("target", link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	v = getpathHelperCall(t, ts, getpath_realpath, getpathStr(link))
	if got := PyUnicode_AsUTF8(asStr(v)); got != target {
		t.Errorf("realpath: got %q, want %q", got, target)
	}
}

// TestGetpathPythonhome compares the path configuration of a valid
// PYTHONHOME with CPython's, with the standard library source tree on
// PYTHONPATH as the start-up tests arrange it.
func TestGetpathPythonhome(t *testing.T) {
	python, progname := pymainCPython(t)

	for _, test := range []struct {
		name       string
		platlibdir string
		extraEnv   []string
	}{
		{name: "lib", platlibdir: "lib"},
		{name: "lib64", platlibdir: "lib64", extraEnv: []string{"PYTHONPLATLIBDIR=lib64"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			if err := makeTestPythonhome(home, testStdlibDir, test.platlibdir); err != nil {
				t.Fatal(err)
			}
			custom1 := filepath.Join(t.TempDir(), "one")
			custom2 := filepath.Join(t.TempDir(), "two")
			pythonpath := strings.Join([]string{testStdlibDir, custom1, custom2}, string(os.PathListSeparator))

			const src = `import sys, json
print(json.dumps({
    "prefix": sys.prefix,
    "exec_prefix": sys.exec_prefix,
    "base_prefix": sys.base_prefix,
    "base_exec_prefix": sys.base_exec_prefix,
    "platlibdir": sys.platlibdir,
    "stdlib_dir": sys._stdlib_dir,
    "executable": sys.executable,
    "path": sys.path,
}, sort_keys=True))
`
			args := []string{"-P", "-s", "-B", "-c", src}
			env := append(cpytest.Env(), "PYTHONHOME="+home, "PYTHONPATH="+pythonpath)
			env = append(env, test.extraEnv...)
			want := runPymainCPython(t, python, progname, args, "", env)
			got := runPymainOrochi(args, "", env)
			if !MS_WINDOWS {
				got.status &= 0xff
			}
			if got != want {
				t.Errorf("got %+v, want %+v\nstdout diff:\n%s\nstderr diff:\n%s", got, want,
					lineDiff(got.stdout, want.stdout), lineDiff(got.stderr, want.stderr))
			}
		})
	}
}

// runConfigProgram initializes an interpreter from config, runs src, and
// finalizes it, returning the streams and PyRun's result.
func runConfigProgram(t *testing.T, config *PyConfig, src string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	config.Stdin = strings.NewReader("")
	config.Stdout = &stdout
	config.Stderr = &stderr
	config.WriteBytecode = 0
	ts, status := Py_InitializeFromConfig(config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
	}
	result := PyRun_SimpleStringFlags(ts, []byte(src), nil)
	if result != 0 {
		PyErr_DisplayException(ts, PyErr_GetRaisedException(ts))
	}
	finalStatus := Py_FinalizeEx(ts)
	if result == 0 && finalStatus != 0 {
		result = finalStatus
	}
	return stdout.String(), stderr.String(), result
}

// TestGetpathVenv checks a pyvenv.cfg layout directly: the venv is the
// prefix, while the standard library and the module search path are the
// base installation's.
func TestGetpathVenv(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "base")
	venv := filepath.Join(root, "venv")
	if err := makeTestPythonhome(base, testStdlibDir, "lib"); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{filepath.Join(base, "bin"), filepath.Join(venv, "bin")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, exe := range []string{filepath.Join(base, "bin", "python"), filepath.Join(venv, "bin", "python")} {
		if err := os.WriteFile(exe, []byte("not a real interpreter\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := "home = " + filepath.Join(base, "bin") + "\ninclude-system-site-packages = false\n"
	if err := os.WriteFile(filepath.Join(venv, "pyvenv.cfg"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	executable := filepath.Join(venv, "bin", "python")
	var config PyConfig
	PyConfig_InitPythonConfig(&config)
	config.ProgramName = &executable
	config.Executable = &executable
	config.Environ = []string{}
	config.SiteImport = 0
	const src = `import sys, json
print(json.dumps({
    "prefix": sys.prefix,
    "exec_prefix": sys.exec_prefix,
    "base_prefix": sys.base_prefix,
    "base_exec_prefix": sys.base_exec_prefix,
    "executable": sys.executable,
    "base_executable": sys._base_executable,
    "path": sys.path,
}, sort_keys=True))
`
	stdout, stderr, result := runConfigProgram(t, &config, src)
	if result != 0 {
		t.Fatalf("run failed: %d\nstdout:\n%s\nstderr:\n%s", result, stdout, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	baseExe := filepath.Join(base, "bin", "python")
	wantPath := []any{
		filepath.Join(base, "lib", "python315.zip"),
		filepath.Join(base, "lib", "python3.15"),
		filepath.Join(base, "lib", "python3.15", "lib-dynload"),
	}
	want := map[string]any{
		"prefix":           venv,
		"exec_prefix":      venv,
		"base_prefix":      base,
		"base_exec_prefix": base,
		"executable":       executable,
		"base_executable":  baseExe,
		"path":             wantPath,
	}
	if stderr != "" {
		t.Errorf("stderr %q, want empty", stderr)
	}
	for key, wantValue := range want {
		if !jsonEqual(got[key], wantValue) {
			t.Errorf("%s: got %#v, want %#v\nall: %#v", key, got[key], wantValue, got)
		}
	}
}

// jsonEqual compares simple decoded JSON values.
func jsonEqual(a, b any) bool {
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	return bytes.Equal(aj, bj)
}

// TestGetpathWarnings checks the warnings of a build whose configured
// prefix does not have the standard library's landmarks, and their
// suppression in the isolated configuration.
func TestGetpathWarnings(t *testing.T) {
	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()

	missing := filepath.Join(t.TempDir(), "missing")
	PREFIX = missing
	EXEC_PREFIX = missing
	env := cpytest.Env()
	args := []string{"-P", "-s", "-B", "-c", "pass"}
	got := runPymainOrochi(args, "", env)
	prefixWarning := "Could not find platform independent libraries <prefix>\n"
	execWarning := "Could not find platform dependent libraries <exec_prefix>\n"
	if !strings.HasPrefix(got.stderr, prefixWarning+execWarning) {
		t.Errorf("stderr starts with %q, want the prefix warnings", got.stderr)
	}
	if !strings.Contains(got.stderr, "Fatal Python error: Failed to import encodings module") {
		t.Errorf("stderr %q does not have the encodings failure", got.stderr)
	}

	// PyConfig_InitIsolatedConfig sets pathconfig_warnings to 0.
	var isolated PyConfig
	PyConfig_InitIsolatedConfig(&isolated)
	var stderr bytes.Buffer
	isolated.Stdin = strings.NewReader("")
	isolated.Stdout = &bytes.Buffer{}
	isolated.Stderr = &stderr
	isolated.Environ = []string{}
	_, status := Py_InitializeFromConfig(&isolated)
	if !_PyStatus_EXCEPTION(status) {
		t.Fatal("an isolated interpreter started without the standard library")
	}
	if strings.Contains(stderr.String(), "Could not find platform") {
		t.Errorf("isolated stderr has path warnings: %q", stderr.String())
	}
	if status.ErrMsg != "Failed to import encodings module" {
		t.Errorf("isolated failure %q, want the encodings failure", status.ErrMsg)
	}

	// A valid independent library whose platform-dependent library is
	// absent warns only about the latter.
	incomplete := filepath.Join(t.TempDir(), "incomplete")
	stdlib := filepath.Join(incomplete, "lib", "python3.15")
	if err := os.MkdirAll(stdlib, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stdlib, "os.py"), []byte("# os.py landmark\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	PREFIX = incomplete
	EXEC_PREFIX = incomplete
	got = runPymainOrochi(args[1:], "", env) // without -I
	if !strings.HasPrefix(got.stderr, execWarning) || strings.HasPrefix(got.stderr, prefixWarning) {
		t.Errorf("incomplete prefix stderr starts with %q, want only the exec_prefix warning", got.stderr)
	}
}

// TestGetpathPth compares the sys.path that a ._pth file next to the
// executable gives with CPython's.
func TestGetpathPth(t *testing.T) {
	if MS_WINDOWS {
		t.Skip("the executable of CPython needs its DLL beside it")
	}
	const src = `import sys; print(sys.path, sys.prefix, sys.flags.no_site, sys.flags.isolated, sys.flags.ignore_environment)`
	setup := func(exe []byte, stdlib string) (dir, executable string) {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		executable = filepath.Join(dir, "bin", "python")
		if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(executable, exe, 0o755); err != nil {
			t.Fatal(err)
		}
		lines := "# a comment\n\n" + stdlib + "\n.\n..\n./a//b/\nc/../d\n../../../e\n/x/../y\nf # g\n"
		if err := os.WriteFile(executable+"._pth", []byte(lines), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir, executable
	}
	clean := func(out, dir, stdlib string) string {
		out = strings.ReplaceAll(out, stdlib, "STDLIB")
		// e is above dir, whose parents differ.
		for i, d := 0, dir; i < 3; i, d = i+1, filepath.Dir(d) {
			out = strings.ReplaceAll(out, "'"+d+"/e'", "'PARENT/e'")
		}
		return strings.ReplaceAll(out, dir, "DIR")
	}

	python := cpython(t)
	exe, err := os.ReadFile(python)
	if err != nil {
		t.Fatal(err)
	}
	stdlib := strings.TrimSpace(runCPython(t, "import os; print(os.path.dirname(os.__file__))"))
	dir, executable := setup(exe, stdlib)
	cmd := exec.Command(executable, "-c", src)
	cmd.Env = cpytest.Env()
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("a copy of CPython's executable does not run here: %v", err)
	}
	want := clean(string(out), dir, stdlib)

	dir, executable = setup([]byte("not a real interpreter\n"), testStdlibDir)
	var config PyConfig
	PyConfig_InitPythonConfig(&config)
	config.ProgramName = &executable
	config.Executable = &executable
	config.Environ = []string{}
	stdout, stderr, status := runConfigProgram(t, &config, src)
	if status != 0 || stderr != "" {
		t.Fatalf("exit status %d, stderr:\n%s", status, stderr)
	}
	if got := clean(stdout, dir, testStdlibDir); got != want {
		t.Errorf("got  %swant %s", got, want)
	}
}
