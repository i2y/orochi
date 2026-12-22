package vm

import (
	"archive/zip"
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/tokenizer"
)

// Tests of the start-up control flow of CPython 3.15 (Modules/main.c and
// Python/pythonrun.c): sys._path0, PYTHONSTARTUP, the interactive hook and
// the run functions. They compare with CPython 3.15 through runPymainCases
// (py_BytesMain against the python command) or runCPythonFull.

// py315PathProbe prints what pymain does with sys._path0, sys.path[0]
// and __main__.__cached__. expected is what 3.15 computes for the run:
// empty for -c and the standard input, the script's directory for a
// script, the directory or archive itself for a directory or zipapp, and
// None with -P or -I.
const py315PathProbe = `import os, sys
argv0 = sys.argv[0]
import_path_entry = os.path.isdir(argv0) or argv0.endswith('.zip')
if argv0 in ('', '-', '-c'):
    expected = ''
elif import_path_entry:
    expected = os.path.abspath(argv0)
else:
    expected = os.path.dirname(os.path.realpath(argv0))
if sys.flags.safe_path and not import_path_entry:
    expected = None
path0 = getattr(sys, '_path0', '<missing>')
print('path0', repr(path0), path0 == expected)
print('argv0', repr(argv0))
print('firstmatch', bool(sys.path) and sys.path[0] == expected)
print('cached', '__cached__' in globals() if globals().get('__spec__') is None else 'import-system')
`

// writePy315File writes a Python fixture of TestPy315Path0AndCached.
func writePy315File(t *testing.T, path, src string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

// makePy315ZipApp makes a zip archive with src as its __main__.py.
func makePy315ZipApp(t *testing.T, path, src string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create("__main__.py")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(src)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestPy315Path0AndCached checks sys._path0 for every way of selecting
// the program, and that running a file or the standard input no longer
// sets __main__.__cached__. The module fixture is
// testdata/py315_runmodule.py, run as testdata.py315_runmodule from the
// package directory.
func TestPy315Path0AndCached(t *testing.T) {
	python, progname := pymainCPython(t)

	dir := t.TempDir()
	script := filepath.Join(dir, "show.py")
	writePy315File(t, script, py315PathProbe)
	pkgdir := filepath.Join(dir, "pkgdir")
	if err := os.Mkdir(pkgdir, 0o755); err != nil {
		t.Fatal(err)
	}
	writePy315File(t, filepath.Join(pkgdir, "__main__.py"), py315PathProbe)
	zipfile := filepath.Join(dir, "app.zip")
	makePy315ZipApp(t, zipfile, py315PathProbe)

	cases := []pymainCase{
		{name: "-c", args: []string{"-c", py315PathProbe}},
		{name: "-c -P", args: []string{"-P", "-c", py315PathProbe}},
		{name: "-c -I", args: []string{"-I", "-c", py315PathProbe}},
		{name: "file", args: []string{script}},
		{name: "file -P", args: []string{"-P", script}},
		{name: "file -I", args: []string{"-I", script}},
		{name: "directory", args: []string{pkgdir}},
		{name: "directory -P", args: []string{"-P", pkgdir}},
		{name: "directory -I", args: []string{"-I", pkgdir}},
		{name: "zip", args: []string{zipfile}},
		{name: "zip -P", args: []string{"-P", zipfile}},
		{name: "zip -I", args: []string{"-I", zipfile}},
		{name: "module", args: []string{"-m", "testdata.py315_runmodule"}},
		{name: "module -P", args: []string{"-P", "-m", "testdata.py315_runmodule"}},
		{name: "stdin", args: []string{"-"}, stdin: py315PathProbe},
		{name: "stdin -P", args: []string{"-P", "-"}, stdin: py315PathProbe},
		{name: "stdin -I", args: []string{"-I", "-"}, stdin: py315PathProbe},
		{name: "bare stdin", stdin: py315PathProbe},
		{name: "bare stdin -P", args: []string{"-P"}, stdin: py315PathProbe},
		{name: "bare stdin -I", args: []string{"-I"}, stdin: py315PathProbe},
	}
	runPymainCases(t, python, progname, cases)
}

// TestPy315ComputeSysPath0EmptyArgv0 checks that an empty argv[0], for
// which realpath("") fails with ENOENT, does not become the current
// directory.
func TestPy315ComputeSysPath0EmptyArgv0(t *testing.T) {
	var path0 Value
	if res := _PyPathConfig_ComputeSysPath0(nil, []string{""}, &path0); res != 1 {
		t.Fatalf("ComputeSysPath0 result %d, want 1", res)
	}
	if got := PyUnicode_AsUTF8(asStr(path0)); got != "" {
		t.Errorf("path0 %q, want empty", got)
	}
}

// py315StartupExcepthook is the deterministic excepthook of the startup
// fixtures: the traceback module's rendering is not what these tests compare.
const py315StartupExcepthook = `import sys
def excepthook(t, v, tb):
    print('excepthook:', t.__name__, repr(v.args), file=sys.stderr)
    while tb is not None:
        print('  tb', tb.tb_frame.f_code.co_filename, tb.tb_lineno, file=sys.stderr)
        tb = tb.tb_next
sys.excepthook = excepthook
`

// TestPy315StartupAndInteractiveHook checks PYTHONSTARTUP's exceptions
// and exit statuses, the direct lookup of sys.__interactivehook__ of
// 3.15, and the sys.flags.inspect update that entering the inspect REPL
// does.
func TestPy315StartupAndInteractiveHook(t *testing.T) {
	python, progname := pymainCPython(t)

	dir := t.TempDir()
	startupError := filepath.Join(dir, "start_error.py")
	writePy315File(t, startupError, py315StartupExcepthook+"print('startup before')\nraise ValueError('bad startup')\n")
	startupGlobals := filepath.Join(dir, "start_globals.py")
	writePy315File(t, startupGlobals, "print('startup ran', __name__, '__file__' in globals(), '__cached__' in globals())\n")
	startupExitMessage := filepath.Join(dir, "start_exit_message.py")
	writePy315File(t, startupExitMessage, "print('startup before')\nraise SystemExit('bye')\n")
	startupExit7 := filepath.Join(dir, "start_exit7.py")
	writePy315File(t, startupExit7, "raise SystemExit(7)\n")
	missingStartup := filepath.Join(dir, "missing-startup.py")

	hook := func(source string) string {
		return interactiveTestSetup + "print('program')\n" + source
	}
	cases := []pymainCase{
		{name: "interactive hook", args: []string{"-q", "-S", "-i", "-c",
			hook("sys.__interactivehook__ = lambda: print('hook ran')")},
			stdin: "print('input')\n"},
		{name: "interactive hook with sys.modules replaced", args: []string{"-q", "-S", "-i", "-c",
			hook("sys.__interactivehook__ = lambda: print('hook ran')\nsys.modules['sys'] = type(sys)('fake')")},
			stdin: "print('input')\n"},
		{name: "interactive hook fails", args: []string{"-q", "-S", "-i", "-c",
			hook("sys.__interactivehook__ = lambda: 1/0")},
			stdin: "print('input')\n"},
		{name: "inspect flag and SystemExit", args: []string{"-q", "-S", "-i", "-c",
			"import sys; print('program', sys.flags.inspect)"},
			stdin: "print('repl', __import__('sys').flags.inspect)\nraise SystemExit\nprint('after')\n"},
		{name: "inspect config audit", args: []string{"-q", "-S", "-i", "-c",
			hook("def audit(e, a):\n    if e == 'cpython.PyConfig_Set': print('configset', a)\nsys.addaudithook(audit)")},
			stdin: "print('input')\n"},
		{name: "inspect config audit fails", args: []string{"-q", "-S", "-i", "-c",
			hook("def audit(e, a):\n    if e == 'cpython.PyConfig_Set': raise RuntimeError('no inspect')\nsys.addaudithook(audit)")},
			stdin: "print('input', __import__('sys').flags.inspect)\nraise SystemExit\nprint('after')\n"},
		{name: "startup missing", args: []string{"-q", "-S", "-i"},
			env:   []string{"PYTHONSTARTUP=" + missingStartup},
			stdin: "print('input')\n"},
		{name: "startup exception", args: []string{"-q", "-S", "-i"},
			env:   []string{"PYTHONSTARTUP=" + startupError},
			stdin: "print('input')\n"},
		{name: "startup globals", args: []string{"-q", "-S", "-i"},
			env:   []string{"PYTHONSTARTUP=" + startupGlobals},
			stdin: "print('input')\n"},
		{name: "startup SystemExit message", args: []string{"-q", "-S", "-i"},
			env:   []string{"PYTHONSTARTUP=" + startupExitMessage},
			stdin: "print('not reached')\n"},
		{name: "startup SystemExit status", args: []string{"-q", "-S", "-i"},
			env:   []string{"PYTHONSTARTUP=" + startupExit7},
			stdin: "print('not reached')\n"},
	}
	runPymainCases(t, python, progname, cases)
}

// py315RunAPIValidationProgram is the CPython oracle of
// TestPy315RunAPIValidation. ctypes catches the exceptions that the
// object-returning C API leaves raised; PyRun_InteractiveOneObject is the
// public wrapper, which prints its own.
const py315RunAPIValidationProgram = `import ctypes, os
libc = ctypes.CDLL(None)
libc.fdopen.restype = ctypes.c_void_p
libc.fdopen.argtypes = [ctypes.c_int, ctypes.c_char_p]
libc.fclose.argtypes = [ctypes.c_void_p]
def fopen(data):
    r, w = os.pipe()
    os.write(w, data)
    os.close(w)
    return libc.fdopen(r, b'r')
fp = fopen(b'1\n')
oneobj = ctypes.pythonapi.PyRun_InteractiveOneObject
oneobj.argtypes = [ctypes.c_void_p, ctypes.py_object, ctypes.c_void_p]
print('oneobj ret', oneobj(fp, None, None))
libc.fclose(fp)
simple = ctypes.pythonapi.PyRun_SimpleFileExFlags
simple.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.c_int, ctypes.c_void_p]
fp = fopen(b"print('simple ran')\n")
print('simple ret', simple(fp, b'<simple>', 0, None))
libc.fclose(fp)
compilef = ctypes.pythonapi.Py_CompileStringObject
compilef.argtypes = [ctypes.c_char_p, ctypes.py_object, ctypes.c_int, ctypes.c_void_p, ctypes.c_int]
compilef.restype = ctypes.c_void_p
for start in (257, 0, 999):
    try:
        r = compilef(b'1', '<x>', start, None, -1)
        print('compile', start, 'ret', bool(r))
    except Exception as e:
        print('compile', start, type(e).__name__ + ':', e)
runstr = ctypes.pythonapi.PyRun_StringFlags
runstr.argtypes = [ctypes.c_char_p, ctypes.c_int, ctypes.py_object, ctypes.py_object, ctypes.c_void_p]
runstr.restype = ctypes.c_void_p
g = {'__name__': '__main__', '__builtins__': __builtins__}
for start in (257, 0, 999):
    try:
        r = runstr(b'1', start, g, g, None)
        print('runstr', start, 'ret', bool(r))
    except Exception as e:
        print('runstr', start, type(e).__name__ + ':', e)
runfile = ctypes.pythonapi.PyRun_FileExFlags
runfile.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.c_int, ctypes.py_object, ctypes.py_object, ctypes.c_int, ctypes.c_void_p]
runfile.restype = ctypes.c_void_p
for start in (257, 0, 999):
    fp = fopen(b'1\n')
    try:
        r = runfile(fp, b'<x>', start, g, g, 0, None)
        print('runfile', start, 'ret', bool(r))
    except Exception as e:
        print('runfile', start, type(e).__name__ + ':', e)
    libc.fclose(fp)
frozen_builtins = frozendict({'__builtins__': __builtins__})
for label, frozen, source, start in [
        ('empty', frozendict(), b'1', 258),
        ('builtins', frozen_builtins, b'1', 258),
        ('write', frozen_builtins, b'x=1', 257)]:
    try:
        r = runstr(source, start, frozen, frozen, None)
        print('runfd', label, 'ret', bool(r))
    except Exception as e:
        print('runfd', label, type(e).__name__ + ':', e)
import warnings
class WM:
    def __init__(self, *args):
        self.message = args[0]
        self.module = args[7] if len(args) > 7 else '<missing>'
warnings.WarningMessage = WM
warnings._showwarnmsg = lambda msg: print('warnmodule', repr(msg.module), str(msg.message))
warng = {'__name__': 'custommod'}
warnsrc = b"def wf():\n    try:\n        pass\n    finally:\n        return 1\n"
try:
    r = runstr(warnsrc, 257, warng, warng, None)
    print('runwarn ret', bool(r))
except Exception as e:
    print('runwarn', type(e).__name__ + ':', e)
`

// py315RaisedLine returns the type and message of the exception being
// raised, clearing it as PyErr_GetRaisedException does.
func py315RaisedLine(ts *ThreadState) string {
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return "<no exception>"
	}
	msg := PyObject_Str(ts, exc)
	if msg.IsNULL() {
		PyErr_Clear(ts)
		return Py_TYPE(exc).TpName
	}
	return Py_TYPE(exc).TpName + ": " + PyUnicode_AsUTF8(asStr(msg))
}

// py315Bool formats a boolean as Python's print does.
func py315Bool(v bool) string {
	if v {
		return "True"
	}
	return "False"
}

// TestPy315RunAPIValidation checks the new start-symbol validation of
// Py_CompileStringObject, PyRun_StringFlags and PyRun_FileExFlags, the
// filename type validation of PyRun_InteractiveOneObject, the result/error
// printing of PyRun_SimpleFileExFlags, and the module name that compiling
// takes from globals for a compiler warning, with the same calls made in
// CPython through ctypes.
func TestPy315RunAPIValidation(t *testing.T) {
	wantOut, wantErr, wantStatus := runCPythonFull(t, py315RunAPIValidationProgram)
	if wantStatus != 0 {
		t.Fatalf("CPython 3.15 ended with %d:\n%s", wantStatus, wantErr)
	}

	var stdout, stderr bytes.Buffer
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &stdout
	config.Stderr = &stderr
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
	}

	fp := bufio.NewReaderSize(strings.NewReader("1\n"), tokenizer.BUFSIZ)
	fmt.Fprintf(&stdout, "oneobj ret %d\n", PyRun_InteractiveOneObject(ts, fp, Py_None, nil))

	fp = bufio.NewReaderSize(strings.NewReader("print('simple ran')\n"), tokenizer.BUFSIZ)
	fmt.Fprintf(&stdout, "simple ret %d\n", PyRun_SimpleFileExFlags(ts, fp, "<simple>", false, nil))

	for _, start := range []int{Py_file_input, 0, 999} {
		r := Py_CompileStringObject(ts, []byte("1"), PyUnicode_FromString("<x>"), start, nil, -1)
		if r.IsNULL() {
			fmt.Fprintf(&stdout, "compile %d %s\n", start, py315RaisedLine(ts))
		} else {
			fmt.Fprintf(&stdout, "compile %d ret %s\n", start, py315Bool(!r.IsNULL()))
		}
	}

	globals := PyDict_New()
	for _, start := range []int{Py_file_input, 0, 999} {
		r := PyRun_StringFlags(ts, []byte("1"), start, globals, globals, nil)
		if r.IsNULL() {
			fmt.Fprintf(&stdout, "runstr %d %s\n", start, py315RaisedLine(ts))
		} else {
			fmt.Fprintf(&stdout, "runstr %d ret %s\n", start, py315Bool(!r.IsNULL()))
		}
	}

	for _, start := range []int{Py_file_input, 0, 999} {
		fp := strings.NewReader("1\n")
		r := PyRun_FileExFlags(ts, fp, "<x>", start, globals, globals, false, nil)
		if r.IsNULL() {
			fmt.Fprintf(&stdout, "runfile %d %s\n", start, py315RaisedLine(ts))
		} else {
			fmt.Fprintf(&stdout, "runfile %d ret %s\n", start, py315Bool(!r.IsNULL()))
		}
	}

	frozenEmpty := PyFrozenDict_New(ts, NULL)
	withBuiltins := PyDict_New()
	if PyDict_SetItemString(ts, withBuiltins, "__builtins__", ts.interp.builtins.value()) < 0 {
		t.Fatal("making the frozendict globals")
	}
	frozenBuiltins := PyFrozenDict_New(ts, withBuiltins)
	for _, c := range []struct {
		label  string
		frozen Value
		source string
		start  int
	}{
		{"empty", frozenEmpty, "1", Py_eval_input},
		{"builtins", frozenBuiltins, "1", Py_eval_input},
		{"write", frozenBuiltins, "x=1", Py_file_input},
	} {
		r := PyRun_StringFlags(ts, []byte(c.source), c.start, c.frozen, c.frozen, nil)
		if r.IsNULL() {
			fmt.Fprintf(&stdout, "runfd %s %s\n", c.label, py315RaisedLine(ts))
		} else {
			fmt.Fprintf(&stdout, "runfd %s ret %s\n", c.label, py315Bool(!r.IsNULL()))
		}
	}

	warningSetup := `import warnings
class WM:
    def __init__(self, *args):
        self.message = args[0]
        self.module = args[7] if len(args) > 7 else '<missing>'
warnings.WarningMessage = WM
warnings._showwarnmsg = lambda msg: print('warnmodule', repr(msg.module), str(msg.message))
`
	if PyRun_SimpleStringFlags(ts, []byte(warningSetup), nil) != 0 {
		t.Fatalf("warnings setup:\n%s", stderr.String())
	}
	warnGlobals := PyDict_New()
	if PyDict_SetItemString(ts, warnGlobals, "__name__", PyUnicode_FromString("custommod")) < 0 {
		t.Fatal("making the warning globals")
	}
	warnSource := "def wf():\n    try:\n        pass\n    finally:\n        return 1\n"
	r := PyRun_StringFlags(ts, []byte(warnSource), Py_file_input, warnGlobals, warnGlobals, nil)
	flush_io(ts) // order the warning the lambda printed before the line below
	if r.IsNULL() {
		fmt.Fprintf(&stdout, "runwarn %s\n", py315RaisedLine(ts))
	} else {
		fmt.Fprintf(&stdout, "runwarn ret %s\n", py315Bool(!r.IsNULL()))
	}

	if Py_FinalizeEx(ts) < 0 {
		t.Errorf("Py_FinalizeEx failed")
	}
	if stdout.String() != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(stdout.String(), wantOut))
	}
	if stderr.String() != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(stderr.String(), wantErr))
	}
}
