package vm

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/runtimefds"
)

// newInterpreter returns a new interpreter and its thread state, which
// holds the GIL: the main interpreter of a runtime of its own, which no run
// started (its configuration is zero, and config.runtime nil), with its
// types made (pycore_create_interpreter and pycore_init_types) but without
// the modules, which the start-up of a run adds.
func newInterpreter() (*Interpreter, *ThreadState, error) {
	return newGuardedInterpreter(false)
}

// newGuardedInterpreter is newInterpreter for a run that a mistake ends, if guarded is
// set.
func newGuardedInterpreter(guarded bool) (*Interpreter, *ThreadState, error) {
	runtime := new(_PyRuntimeState)
	status := _PyRuntimeState_Init(runtime, nil, nil, nil, nil)
	if guarded { // as _PyRuntime_Initialize does
		runtime.end.ch = make(chan struct{})
		runsEnd.Store(true)
	}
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

// endsOnFault makes a mistake in the run of interp, which no configuration started, end
// the run from now on, as PyConfig.EndOnFault does from its start. A collection of Go's
// can read that meanwhile, so a test that needs no time before it takes its thread state
// from newGuardedThreadState.
func endsOnFault(interp *Interpreter) {
	interp.runtime.end.ch = make(chan struct{})
	runsEnd.Store(true)
}

// newGuardedThreadState is newTestThreadState for a run that a mistake ends.
func newGuardedThreadState(t testing.TB) *ThreadState {
	t.Helper()
	_, ts, err := newGuardedInterpreter(true)
	if err != nil {
		t.Fatal(err)
	}
	return ts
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
	return newConfiguredThreadState(t, false)
}

// newInitializedGuardedThreadState is newInitializedThreadState for a run that a mistake
// ends.
func newInitializedGuardedThreadState(t testing.TB) *ThreadState {
	t.Helper()
	return newConfiguredThreadState(t, true)
}

func newConfiguredThreadState(t testing.TB, guarded bool) *ThreadState {
	t.Helper()
	var out strings.Builder
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.EndOnFault = guarded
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

// testStdlibDir is the absolute path of the Python 3.15 standard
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
// 3.15 tree.
func testLibDir() string {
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

// testPythonhomeVar names the layout of the test process in the environment of
// the processes that the tests start. Many of these end by a signal or in the
// middle, and would leave a layout of their own behind.
const testPythonhomeVar = "OROCHI_TEST_PYTHONHOME"

// setupTestPythonhome makes the layout of an installed Python whose
// standard library is testStdlibDir. It points the getpath build
// constants at the layout, as -ldflags -X would for an installed orochi,
// so that even isolated runs, which ignore PYTHONPATH and PYTHONHOME,
// find the standard library. It returns the layout's root, which the caller
// removes, or "" when the process uses the layout of the one that started it.
func setupTestPythonhome() string {
	lib := testEmbeddedLibDir()
	if lib == "" {
		return ""
	}
	if root, ok := os.LookupEnv(testPythonhomeVar); ok {
		os.Unsetenv(testPythonhomeVar)
		if target, err := os.Readlink(filepath.Join(root, "lib", "python3.15", "os.py")); err == nil && target == filepath.Join(lib, "os.py") {
			testStdlibDir = lib
			PREFIX = root
			EXEC_PREFIX = root
			return ""
		}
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

// cpython returns the path of CPython 3.15 (see package cpytest),
// skipping the test when there is none.
func cpython(t testing.TB) string {
	t.Helper()
	return cpytest.Path(t)
}

// runCPython runs the Python source src with CPython 3.15 and returns its
// standard output.
func runCPython(t testing.TB, src string) string {
	t.Helper()
	src, env := cpythonProgram(t, src)
	// Not -I: isolated mode implies -E, which ignores PYTHONHASHSEED.
	cmd := cpytest.Child(t, cpython(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python3: %v\n%s", err, out)
	}
	return string(out)
}

// cpythonArgMax bounds the program that a -c argument holds: linux limits a
// single argument to MAX_ARG_STRLEN (32 pages, 128 KiB with its NUL), and
// macOS all of them together to ARG_MAX (1 MiB).
const cpythonArgMax = 120 << 10

// cpythonProgram returns the -c argument that runs src, and the environment
// that CPython needs for it. The argument is src itself, or, when src is longer
// than cpythonArgMax bytes, a line that runs it from a file.
func cpythonProgram(t testing.TB, src string) (string, []string) {
	t.Helper()
	env := cpytest.Env()
	if len(src) <= cpythonArgMax {
		return src, env
	}
	path := filepath.Join(t.TempDir(), "program.py")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return "exec(compile(open(__import__('os').environ.pop('OROCHI_TEST_PROGRAM'), encoding='utf-8').read(), '<string>', 'exec'))",
		append(env, "OROCHI_TEST_PROGRAM="+path)
}

// runCPythonChunked runs with CPython 3.15 the programs that program makes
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

// reprOf returns repr(v) as a Go string.
func reprOf(t testing.TB, ts *ThreadState, v Value) string {
	t.Helper()
	return asStr(mustOK(t, ts, PyObject_Repr(ts, v))).goString()
}

// orochiProcessArgs is the environment variable that makes the test binary
// orochi's command line, with the arguments (argv[0] first) that it holds,
// separated by \x1f: for what a process does once, such as setting the hash
// secret.
const orochiProcessArgs = "OROCHI_TEST_PROCESS_ARGS"

// runOrochiProcess runs orochi in a process of its own, with exactly the
// environment env, and returns what it prints to both streams.
func runOrochiProcess(t testing.TB, env []string, args ...string) string {
	t.Helper()
	cmd := cpytest.Child(t, os.Args[0])
	cmd.Env = append(append([]string{}, env...), orochiProcessArgs+"="+strings.Join(append([]string{"orochi"}, args...), "\x1f"))
	out, err := cmd.CombinedOutput()
	if exitErr := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	return string(out)
}

// runCPythonProcess runs the reference as runOrochiProcess runs orochi.
func runCPythonProcess(t testing.TB, env []string, args ...string) string {
	t.Helper()
	cmd := cpytest.Child(t, cpython(t), args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if exitErr := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	return string(out)
}

// TestMain fixes the hash secret as PYTHONHASHSEED=0 does, so that the
// iteration order of sets matches CPython run with PYTHONHASHSEED=0.
func TestMain(m *testing.M) {
	runtimefds.Free() // which the tests of compiled code (package aotrt) link
	if args, ok := os.LookupEnv(orochiProcessArgs); ok {
		os.Unsetenv(orochiProcessArgs)
		pythonhome := setupTestPythonhome()
		status := py_BytesMain(strings.Split(args, "\x1f"), os.Stdin, os.Stdout, os.Stderr, nil)
		if pythonhome != "" {
			os.RemoveAll(pythonhome)
		}
		os.Exit(status)
	}
	nameTestProcess()
	os.Setenv("PYTHONHASHSEED", "0")
	_Py_HashRandomization_Init(&PyConfig{UseHashSeed: 1}) // for the tests with a configuration that ignores it
	pythonhome := setupTestPythonhome()
	if testStdlibDir != "" {
		os.Setenv("PYTHONPATH", testStdlibDir)
	}
	if pythonhome != "" {
		os.Setenv(testPythonhomeVar, pythonhome)
	}
	status := m.Run()
	if pythonhome != "" {
		os.RemoveAll(pythonhome)
	}
	os.Exit(status)
}
