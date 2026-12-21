package vm

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// newInterpreter returns a new interpreter and its thread state, which
// holds the GIL: the main interpreter of a runtime of its own, which no run
// started (its configuration is zero, and config.runtime nil), with its
// types made (pycore_create_interpreter and pycore_init_types) but without
// the modules, which the start-up of a run adds.
func newInterpreter() (*Interpreter, *ThreadState, error) {
	runtime := new(_PyRuntimeState)
	status := _PyRuntimeState_Init(runtime, nil, nil, nil, nil)
	if !_PyStatus_EXCEPTION(status) {
		status = _PyInterpreterState_Enable(runtime)
	}
	var tstate *ThreadState
	if !_PyStatus_EXCEPTION(status) {
		status = pycore_create_interpreter(runtime, &PyConfig{}, &tstate)
	}
	if !_PyStatus_EXCEPTION(status) {
		status = pycore_init_types(tstate)
	}
	if _PyStatus_EXCEPTION(status) {
		msg := status.ErrMsg
		if tstate != nil && PyErr_Occurred(tstate) != nil {
			msg += ": " + formatExceptionForPanic(tstate)
		}
		return nil, nil, errors.New(msg)
	}
	return tstate.interp, tstate, nil
}

// newTestThreadState returns the thread state of a new interpreter.
func newTestThreadState(t testing.TB) *ThreadState {
	t.Helper()
	_, ts, err := newInterpreter()
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

// newInitializedThreadState returns the thread state of a new interpreter
// initialized as Py_InitializeFromConfig initializes one with the isolated
// configuration (-I), as the C API expects it: with builtins, sys and the
// interpreter's exception types (ExceptionGroup). Its standard streams read
// nothing and write to a buffer that the test log shows on failure.
func newInitializedThreadState(t testing.TB) *ThreadState {
	t.Helper()
	var out strings.Builder
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &out
	config.Stderr = &out
	config.WriteBytecode = 0
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, out.String())
	}
	t.Cleanup(func() {
		if t.Failed() && out.Len() > 0 {
			t.Logf("the interpreter's output:\n%s", out.String())
		}
	})
	return ts
}

// testStdlibDir is the absolute path of the Python 3.14 standard
// library's source tree that the start-up tests put on PYTHONPATH:
// stdlib/lib, the sources of the library that orochi embeds.
var testStdlibDir string

// makeTestPythonhome makes the layout of an installed Python whose
// standard library is lib at root's platlibdir/python3.15: the directory
// has a symlink to each entry of the source tree and a real lib-dynload
// directory (the source tree has none).
func makeTestPythonhome(root, lib, platlibdir string) error {
	stdlib := filepath.Join(root, platlibdir, "python3.15")
	if err := os.MkdirAll(filepath.Join(stdlib, "lib-dynload"), 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(lib)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == "lib-dynload" {
			continue
		}
		if err := os.Symlink(filepath.Join(lib, entry.Name()), filepath.Join(stdlib, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// testLibDir returns CPython's Lib for the tests that read its files,
// such as the data of Lib/test: third_party/cpython-src/Lib, the CPython
// 3.14 tree of a checkout of main. On the branch that moves orochi to
// 3.15, where that tree is 3.15's, $OROCHI_CPYTHON314_LIB gives the Lib
// of a 3.14 tree instead, until the standard library is switched.
func testLibDir() string {
	if lib := os.Getenv("OROCHI_CPYTHON314_LIB"); lib != "" {
		return lib
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	lib, err := filepath.Abs(filepath.Join(wd, "..", "..", "third_party", "cpython-src", "Lib"))
	if err != nil {
		return ""
	}
	return lib
}

// testEmbeddedLibDir returns stdlib/lib, the sources of the standard
// library that orochi embeds, with which the tests start interpreters.
func testEmbeddedLibDir() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	lib, err := filepath.Abs(filepath.Join(wd, "..", "..", "stdlib", "lib"))
	if err != nil {
		return ""
	}
	return lib
}

// setupTestPythonhome makes the layout of an installed Python whose
// standard library is testStdlibDir. It points the getpath build
// constants at the layout, as -ldflags -X would for an installed orochi,
// so that even isolated runs, which ignore PYTHONPATH and PYTHONHOME,
// find the standard library. It returns the layout's root.
func setupTestPythonhome() string {
	lib := testEmbeddedLibDir()
	if lib == "" {
		return ""
	}
	root, err := os.MkdirTemp("", "orochi-pythonhome-")
	if err != nil {
		return ""
	}
	if err := makeTestPythonhome(root, lib, "lib"); err != nil {
		os.RemoveAll(root)
		return ""
	}
	testStdlibDir = lib
	PREFIX = root
	EXEC_PREFIX = root
	return root
}

// testPythonpathEnv returns the PYTHONPATH variable of the start-up
// tests.
func testPythonpathEnv() string {
	return "PYTHONPATH=" + testStdlibDir
}

// cpython returns the path of CPython 3.14 (see package cpytest),
// skipping the test when there is none.
func cpython(t testing.TB) string {
	t.Helper()
	return cpytest.Path(t)
}

// runCPython runs the Python source src with CPython 3.14 and returns its
// standard output.
func runCPython(t testing.TB, src string) string {
	t.Helper()
	// Not -I: isolated mode implies -E, which ignores PYTHONHASHSEED.
	cmd := exec.Command(cpython(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = cpytest.Env()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python3: %v\n%s", err, out)
	}
	return string(out)
}

// runCPython315 is runCPython with the CPython 3.15 interpreter, for the
// behaviors that 3.15 changed deliberately.
func runCPython315(t testing.TB, src string) string {
	t.Helper()
	cmd := exec.Command(cpytest.Path315(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = cpytest.Env()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python3.15: %v\n%s", err, out)
	}
	return string(out)
}

// runCPython315UTF8Off is runCPython315 with PYTHONUTF8=0: 3.15 enables the
// UTF-8 mode by default where orochi does not yet, and a comparison of
// runtime flag values isolates the change it checks by keeping the mode off
// in the oracle.
func runCPython315UTF8Off(t testing.TB, src string) string {
	t.Helper()
	cmd := exec.Command(cpytest.Path315(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = append(cpytest.Env(), "PYTHONUTF8=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python3.15: %v\n%s", err, out)
	}
	return string(out)
}

// runCPython315Chunked is runCPythonChunked with the CPython 3.15
// interpreter, for the behaviors that 3.15 changed deliberately.
func runCPython315Chunked(t testing.TB, n int, program func(lo, hi int) string) []string {
	t.Helper()
	var lines []string
	for lo := 0; lo < n; {
		hi := n
		src := program(lo, hi)
		for len(src) > cpythonArgMax && hi-lo > 1 {
			hi = lo + (hi-lo)/2
			src = program(lo, hi)
		}
		if out := runCPython315(t, src); out != "" {
			lines = append(lines, strings.Split(strings.TrimSuffix(out, "\n"), "\n")...)
		}
		lo = hi
	}
	return lines
}

// cpythonArgMax bounds the program that runCPythonChunked passes in one
// -c argument: linux limits a single argument to MAX_ARG_STRLEN (32 pages,
// 128 KiB with its NUL), and macOS all of them together to ARG_MAX (1 MiB).
const cpythonArgMax = 120 << 10

// runCPythonChunked runs with CPython 3.14 the programs that program makes
// of the cases lo to hi-1, for consecutive runs of the n cases that keep each
// program within cpythonArgMax bytes, and returns the lines of their
// standard outputs in order. The cases must not depend on one another.
func runCPythonChunked(t testing.TB, n int, program func(lo, hi int) string) []string {
	t.Helper()
	var lines []string
	for lo := 0; lo < n; {
		hi := n
		src := program(lo, hi)
		for len(src) > cpythonArgMax && hi-lo > 1 {
			hi = lo + (hi-lo)/2
			src = program(lo, hi)
		}
		if out := runCPython(t, src); out != "" {
			lines = append(lines, strings.Split(strings.TrimSuffix(out, "\n"), "\n")...)
		}
		lo = hi
	}
	return lines
}

// mustOK fails the test when v is NULL, reporting the exception.
func mustOK(t testing.TB, ts *ThreadState, v Value) Value {
	t.Helper()
	if v.IsNULL() {
		t.Fatalf("unexpected exception: %s", formatExceptionForPanic(ts))
	}
	return v
}

// tryCPython315 runs src with the CPython 3.15 reference when it is
// configured, as runCPython runs src with CPython 3.14. It reports whether
// the reference exists.
func tryCPython315(t testing.TB, src string) (string, bool) {
	t.Helper()
	python, ok := cpytest.Lookup315()
	if !ok {
		return "", false
	}
	cmd := exec.Command(python, "-P", "-s", "-B", "-c", src)
	cmd.Env = cpytest.Env()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("CPython 3.15: %v", err)
	}
	return string(out), true
}

// tryCPython315Full runs src as runCPythonFull runs it, but with the
// configured CPython 3.15 reference, and reports whether the reference
// exists.
func tryCPython315Full(t testing.TB, src string) (string, string, int, bool) {
	t.Helper()
	python, ok := cpytest.Lookup315()
	if !ok {
		return "", "", 0, false
	}
	cmd := exec.Command(python, "-P", "-s", "-B", "-c", src)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("CPython 3.15: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status, true
}

// matches315Reference reports whether the outputs of src are exactly those
// of the configured CPython 3.15 reference. During the port, behavior that
// changed intentionally in 3.15 fails a check's comparison with the 3.14
// oracle; the check accepts the output when it matches the reference
// instead, so that the check still fails for output that matches neither.
// Then it logs how the output differs from the reference's as well.
func matches315Reference(t testing.TB, src, gotOut, gotErr string, gotStatus int) bool {
	t.Helper()
	refOut, refErr, refStatus, ok := tryCPython315Full(t, src)
	if !ok {
		return false
	}
	if gotOut == refOut && gotErr == refErr && gotStatus == refStatus {
		return true
	}
	if gotStatus != refStatus {
		t.Logf("against CPython 3.15: exit status %d, want %d", gotStatus, refStatus)
	}
	if gotOut != refOut {
		t.Logf("against CPython 3.15: stdout differs:\n%s", lineDiff(gotOut, refOut))
	}
	if gotErr != refErr {
		t.Logf("against CPython 3.15: stderr differs:\n%s", lineDiff(gotErr, refErr))
	}
	return false
}

// reprOf returns repr(v) as a Go string.
func reprOf(t testing.TB, ts *ThreadState, v Value) string {
	t.Helper()
	return asStr(mustOK(t, ts, PyObject_Repr(ts, v))).goString()
}

// TestMain fixes the hash secret as PYTHONHASHSEED=0 does, so that the
// iteration order of sets matches CPython run with PYTHONHASHSEED=0.
func TestMain(m *testing.M) {
	nameTestProcess()
	os.Setenv("PYTHONHASHSEED", "0")
	pythonhome := setupTestPythonhome()
	if testStdlibDir != "" {
		os.Setenv("PYTHONPATH", testStdlibDir)
	}
	status := m.Run()
	if pythonhome != "" {
		os.RemoveAll(pythonhome)
	}
	os.Exit(status)
}
