//go:build io_pending

// orochi: this file of the _io module builds only with -tags io_pending
// until the names it needs from other files exist (see the module's
// report), so that the package builds without it.

package vm

// The helpers of the _io tests, and the tests of iomodule.go (the module,
// open(), text_encoding(), open_code()).
//
// The tests are differential: a Python program runs with orochi and with
// CPython 3.14, which must print the same (ioCheckProgram). Its prelude
// (ioPrelude) imports _io and defines show(label, f), which prints the
// repr of f() or the type and message of the exception it raises, with
// the addresses masked.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// ioPrelude starts every test program. orochi: its builtins do not have
// bytearray yet, so the prelude takes the type from _RawIOBase.read, which
// reads into a bytearray (in CPython, the builtin itself).
const ioPrelude = `import _io

def mask(s):
    out = []
    i = 0
    while True:
        j = s.find(' at 0x', i)
        if j < 0:
            out.append(s[i:])
            return ''.join(out)
        k = j + 6
        while k < len(s) and s[k] in '0123456789abcdef':
            k += 1
        out.append(s[i:j] + ' at 0x?')
        i = k

def show(label, f):
    try:
        r = mask(repr(f()))
    except Exception as e:
        r = type(e).__name__ + ': ' + mask(str(e))
    print(label, '->', r)

class _Grab(_io._RawIOBase):
    def readinto(self, b):
        global bytearray
        bytearray = type(b)
        return 0
_Grab().read(1)
del _Grab
`

// ioStartupImports reports whether the start-up installs the import
// system, so that a program that runOrochi runs imports _io.
var ioStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import _io\n")
	return status == 0
})

// ioCheckProgram runs ioPrelude followed by src with orochi and with
// CPython 3.14 and fails the test when their standard output, standard
// error or exit status differ.
func ioCheckProgram(t *testing.T, src string) {
	t.Helper()
	ioCheckPrograms(t, ioPrelude+src, ioPrelude+src, nil)
}

// ioCheckProgramDir is ioCheckProgram for a program that works in a
// directory: src(dir) is the program for the directory dir. orochi and
// CPython each run it in a new temporary directory of their own, which
// their output names as DIR.
func ioCheckProgramDir(t *testing.T, src func(dir string) string) {
	t.Helper()
	gotDir, wantDir := t.TempDir(), t.TempDir()
	ioCheckPrograms(t, ioPrelude+src(gotDir), ioPrelude+src(wantDir),
		func(got, want string) (string, string) {
			return strings.ReplaceAll(got, gotDir, "DIR"), strings.ReplaceAll(want, wantDir, "DIR")
		})
}

// ioCheckPrograms runs got with orochi and want with CPython and compares
// what they print, after mask. With OROCHI_IO_SHOW set in the
// environment, the test logs what orochi printed.
func ioCheckPrograms(t *testing.T, got, want string, mask func(got, want string) (string, string)) {
	t.Helper()
	wantOut, wantErr, wantStatus := runCPythonFull(t, want)
	var gotOut, gotErr string
	var gotStatus int
	if ioStartupImports() {
		gotOut, gotErr, gotStatus = runOrochi(got)
	} else {
		gotOut, gotErr, gotStatus = ioRunProgram(t, got)
	}
	if mask != nil {
		gotOut, wantOut = mask(gotOut, wantOut)
		gotErr, wantErr = mask(gotErr, wantErr)
	}
	if os.Getenv("OROCHI_IO_SHOW") != "" {
		t.Logf("orochi (exit %d):\n%s%s", gotStatus, gotOut, gotErr)
	}
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// ioRunProgram runs src in the __main__ module of a new interpreter whose
// sys.modules has a new _io module, and returns what it wrote to the
// standard output and error and its exit status: 1 when src raised an
// exception, 120 when the finalization failed. A panic of the interpreter
// fails the test.
//
// orochi: the start-up does not install the import system yet (see the
// top of pylifecycle.go), so an import statement finds only the modules in
// sys.modules; until it does, this puts _io there itself and runs src as
// the -c command does. Once the start-up imports _io, ioCheckPrograms
// runs the programs with runOrochi instead.
func ioRunProgram(t *testing.T, src string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var failure string
	exitcode := 0
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s", status.Func, status.ErrMsg)
			return
		}
		mod := PyInit__io(ts)
		if mod.IsNULL() || _PyImport_SetModuleString(ts, "_io", mod) < 0 {
			failure = "module _io: " + formatExceptionForPanic(ts)
			return
		}
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			exitcode = 1
		}
		if Py_FinalizeEx(ts) < 0 {
			exitcode = 120
		}
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String(), exitcode
}

// ioTempPath returns the path of a file named name in a new temporary
// directory, as a Go string and a str.
func ioTempPath(t testing.TB, name string) (string, Value) {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	return p, PyUnicode_FromString(p)
}

// ioPyStr returns the Python literal of the Go string s.
func ioPyStr(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' || c == '\'':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < ' ' || c >= 0x7f:
			b.WriteString("\\x")
			b.WriteByte(Py_hexdigits[c>>4])
			b.WriteByte(Py_hexdigits[c&0xf])
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// TestIOModule compares the module: its names, DEFAULT_BUFFER_SIZE,
// UnsupportedOperation and BlockingIOError, the types' names, bases,
// sizes, flags and docstrings. orochi: the flags leave out
// Py_TPFLAGS_HEAPTYPE (1 << 9), which CPython's types have and orochi's
// static types lack, and _Py_TPFLAGS_STATIC_BUILTIN (1 << 1), which
// orochi's have (see iomodule.go's header).
func TestIOModule(t *testing.T) {
	ioCheckProgram(t, `
print(sorted(n for n in dir(_io) if n not in ('__loader__', '__spec__')))
print(_io.__name__, repr(_io.__doc__[:60]))
print(_io.DEFAULT_BUFFER_SIZE)
U = _io.UnsupportedOperation
print(U, U.__mro__, U.__module__, U.__qualname__)
print(issubclass(U, OSError), issubclass(U, ValueError))
print(_io.BlockingIOError is BlockingIOError)
for name in ['_IOBase', '_RawIOBase', '_BufferedIOBase', '_TextIOBase', 'FileIO',
             'BytesIO', '_BytesIOBuffer', 'BufferedReader', 'BufferedWriter',
             'BufferedRWPair', 'BufferedRandom', 'TextIOWrapper', 'StringIO',
             'IncrementalNewlineDecoder']:
    tp = getattr(_io, name)
    print(name, tp.__module__, tp.__qualname__, [b.__name__ for b in tp.__mro__],
          tp.__flags__ & ~((1 << 9) | (1 << 1)), tp.__basicsize__, tp.__dictoffset__, tp.__weakrefoffset__)
for name in ['_IOBase', '_RawIOBase', 'FileIO', 'BytesIO']:
    tp = getattr(_io, name)
    print(name, repr(tp.__doc__))
    for k in sorted(tp.__dict__):
        if k not in ('__module__', '__new__'):
            print('   ', k, repr(getattr(tp.__dict__[k], '__doc__', None)))
show('BytesIOBuffer()', lambda: _io._BytesIOBuffer())
show('open.__doc__', lambda: _io.open.__doc__[:40])
print(_io.open.__text_signature__, _io.open_code.__text_signature__, _io.text_encoding.__text_signature__)
`)
}

// TestIOOpenArguments compares open()'s checks of its arguments, which
// come before it opens anything, open(..., buffering=0), which returns the
// FileIO itself, and the buffered objects of the binary modes. orochi:
// text files are left out, as TextIOWrapper looks its encoding up in the
// codec registry, which is empty until the import system can import the
// encodings package.
func TestIOOpenArguments(t *testing.T) {
	ioCheckProgramDir(t, func(dir string) string {
		return `
d = ` + ioPyStr(dir) + `
p = d + '/f'
show('rw', lambda: _io.open(p, 'rw'))
show('wa', lambda: _io.open(p, 'wa'))
show('rr', lambda: _io.open(p, 'rr'))
show('z', lambda: _io.open(p, 'z'))
show('U', lambda: _io.open(p, 'U'))
show('rU', lambda: _io.open(p, 'rU'))
show('tb', lambda: _io.open(p, 'tb'))
show('empty', lambda: _io.open(p, ''))
show('+', lambda: _io.open(p, '+'))
show('b', lambda: _io.open(p, 'b'))
show('t', lambda: _io.open(p, 't'))
show('rb encoding', lambda: _io.open(p, 'rb', encoding='utf-8'))
show('rb errors', lambda: _io.open(p, 'rb', errors='strict'))
show('rb newline', lambda: _io.open(p, 'rb', newline=''))
show('newline x', lambda: _io.open(p, 'w', newline='x'))
show('newline \\r\\r', lambda: _io.open(p, 'w', newline='\r\r'))
show('newline int', lambda: _io.open(p, 'w', newline=1))
show('unbuffered text', lambda: _io.open(p, 'w', buffering=0))
show('mode int', lambda: _io.open(p, 1))
show('mode none', lambda: _io.open(p, None))
show('buffering str', lambda: _io.open(p, 'rb', buffering='1'))
show('buffering float', lambda: _io.open(p, 'rb', buffering=1.0))
show('encoding int', lambda: _io.open(p, 'r', encoding=1))
show('errors int', lambda: _io.open(p, 'r', errors=1))
show('closefd str', lambda: _io.open(p, 'r', closefd=[]))
show('file float', lambda: _io.open(1.5))
show('file none', lambda: _io.open(None))
show('file list', lambda: _io.open([]))
show('closefd name', lambda: _io.open(p, 'w', closefd=False))
show('no args', lambda: _io.open())
show('too many', lambda: _io.open(p, 'r', -1, None, None, None, True, None, 1))
show('bad kw', lambda: _io.open(p, foo=1))
show('default mode is text', lambda: _io.open(p, buffering=0))
show('missing rb0', lambda: _io.open(p, 'rb', buffering=0))
show('dir', lambda: _io.open(d, 'rb', buffering=0))
f = _io.open(p, 'wb', buffering=0)
show('wb0', lambda: (type(f).__name__, f.mode, f.name == p, f.closefd))
show('write', lambda: f.write(b'abc'))
f.close()
for mode in ['rb', 'r+b', 'ab', 'a+b', 'wb', 'w+b', 'xb', 'rbx', 'brx']:
    def o():
        g = _io.open(p, mode, buffering=0)
        r = (type(g).__name__, g.mode, g.readable(), g.writable(), g.seekable(), g.tell())
        g.close()
        return r
    show(mode, o)
def buffered(mode, **kw):
    g = _io.open(p, mode, **kw)
    r = (type(g).__name__, mask(repr(g)).replace(p, 'P'), g.mode, type(g.raw).__name__,
         g.raw.mode, g.readable(), g.writable())
    g.close()
    return r
for mode in ['rb', 'wb', 'ab', 'r+b', 'w+b', 'a+b']:
    show('buffered ' + mode, lambda: buffered(mode))
show('buffering 1 binary', lambda: buffered('rb', buffering=1))
show('buffering 5', lambda: buffered('rb', buffering=5))
show('buffering -1', lambda: buffered('rb', buffering=-1))
show('buffering -5', lambda: buffered('rb', buffering=-5))
show('buffering 0 x', lambda: buffered('rb', buffering=2**70))
fd = _io.open(p, 'rb', buffering=0)
show('fd', lambda: _io.open(fd.fileno(), 'rb', buffering=0, closefd=False).read())
show('fd bool', lambda: _io.open(True, 'rb', buffering=0, closefd=False))
show('fd negative', lambda: _io.open(-1, 'rb', buffering=0))
fd.close()
`
	})
}

// TestIOOpenCode compares open_code() and the audit event "open" that
// FileIO raises before it opens a file.
func TestIOOpenCode(t *testing.T) {
	ioCheckProgramDir(t, func(dir string) string {
		return `
import sys
d = ` + ioPyStr(dir) + `
p = d + '/code.py'
w = _io.open(p, 'wb')
w.write(b'print(1)\n')
w.close()
f = _io.open_code(p)
show('open_code', lambda: (type(f).__name__, f.read(), f.mode, f.name == p))
f.close()
show('open_code int', lambda: _io.open_code(1))
show('open_code bytes', lambda: _io.open_code(p.encode()))
show('open_code missing', lambda: _io.open_code(d + '/missing.py'))
show('open_code kw', lambda: _io.open_code(path=p).close())
show('open_code no args', lambda: _io.open_code())
show('open_code two args', lambda: _io.open_code(p, p))
events = []
def hook(event, args):
    if event == 'open':
        events.append((event, args[0] == p or type(args[0]).__name__, args[1], type(args[2]).__name__))
sys.addaudithook(hook)
_io.FileIO(p).close()
_io.open(p, 'rb').close()
_io.open_code(p).close()
show('bad mode', lambda: _io.FileIO(p, 'q'))
fd = _io.FileIO(p)
_io.FileIO(fd.fileno(), closefd=False).close()
fd.close()
show('events', lambda: events)
def deny(event, args):
    if event == 'open' and args[1] == 'w':
        raise PermissionError('denied by the hook')
sys.addaudithook(deny)
show('denied', lambda: _io.FileIO(d + '/new', 'w'))
show('denied open', lambda: _io.open(d + '/new', 'wb'))
show('allowed', lambda: _io.FileIO(p).close())
show('not created', lambda: _io.FileIO(d + '/new'))
`
	})
}

// TestIOOpenCodeHook checks PyFile_SetOpenCodeHook and open_code() with a
// hook, in a child process of the test binary (ioOpenCodeHookChild), as
// the hook is process-wide and can be set only once. The C API has no
// Python face to compare with CPython, so the results are CPython's as
// fileobject.c gives them.
func TestIOOpenCodeHook(t *testing.T) {
	if os.Getenv("OROCHI_IO_HOOK_CHILD") != "" {
		ioOpenCodeHookChild(t)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestIOOpenCodeHook$", "-test.v")
	cmd.Env = append(os.Environ(), "OROCHI_IO_HOOK_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestIOOpenCodeHook") {
		t.Fatalf("child: %v\n%s", err, out)
	}
}

// ioOpenCodeHookChild sets the open_code hook before any interpreter
// runs, then runs open_code() with it, and tries to change it afterwards.
func ioOpenCodeHookChild(t *testing.T) {
	var calls []string
	hook := func(ts *ThreadState, path Value, userData any) Value {
		p := PyUnicode_AsUTF8(asStr(path))
		calls = append(calls, p+" "+userData.(string))
		if strings.HasSuffix(p, "fail") {
			PyErr_SetString(ts, PyExc_OSError, "the hook failed")
			return NULL
		}
		return PyUnicode_FromString("opened by the hook")
	}
	if r := PyFile_SetOpenCodeHook(nil, hook, "data"); r != 0 {
		t.Fatalf("PyFile_SetOpenCodeHook = %d, want 0", r)
	}
	if r := PyFile_SetOpenCodeHook(nil, hook, "other"); r != -1 {
		t.Fatalf("second PyFile_SetOpenCodeHook = %d, want -1", r)
	}

	var stdout, stderr bytes.Buffer
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &stdout
	config.Stderr = &stderr
	config.WriteBytecode = 0
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s", status.Func, status.ErrMsg)
	}
	mod := PyInit__io(ts)
	if mod.IsNULL() || _PyImport_SetModuleString(ts, "_io", mod) < 0 {
		t.Fatalf("module _io: %s", formatExceptionForPanic(ts))
	}
	src := ioPrelude + `
import sys
show('open_code', lambda: _io.open_code('/some/path.py'))
show('open_code fail', lambda: _io.open_code('/x/fail'))
show('open_code bytes', lambda: _io.open_code(b'/x'))
events = []
sys.addaudithook(lambda event, args: events.append((event, args)) if event == 'setopencodehook' else None)
`
	if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
		t.Fatalf("program failed:\n%s%s", stdout.String(), stderr.String())
	}
	if r := PyFile_SetOpenCodeHook(ts, hook, "late"); r != -1 {
		t.Errorf("PyFile_SetOpenCodeHook after start-up = %d, want -1", r)
	}
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() || !Py_IS_TYPE(exc, PyExc_SystemError) {
		t.Errorf("PyFile_SetOpenCodeHook after start-up raised %v, want SystemError", exc)
	} else if msg := PyObject_Str(ts, exc); msg.IsNULL() || PyUnicode_AsUTF8(asStr(msg)) != "failed to change existing open_code hook" {
		t.Errorf("SystemError message %v", msg)
	}
	if PyRun_SimpleStringFlags(ts, []byte("show('events', lambda: events)\n"), nil) != 0 {
		t.Fatalf("program failed:\n%s%s", stdout.String(), stderr.String())
	}
	if r := PyFile_OpenCodeObject(ts, PyBytes_FromString("/x")); !r.IsNULL() {
		t.Errorf("PyFile_OpenCodeObject(bytes) did not fail")
	} else if exc := PyErr_GetRaisedException(ts); PyUnicode_AsUTF8(asStr(PyObject_Str(ts, exc))) != "'path' must be 'str', not 'bytes'" {
		t.Errorf("PyFile_OpenCodeObject(bytes) message %v", PyObject_Str(ts, exc))
	}
	if r := PyFile_OpenCode(ts, "/via/utf8"); r.IsNULL() || PyUnicode_AsUTF8(asStr(r)) != "opened by the hook" {
		t.Errorf("PyFile_OpenCode = %v", r)
	}
	Py_FinalizeEx(ts)

	wantOut := "open_code -> 'opened by the hook'\n" +
		"open_code fail -> OSError: the hook failed\n" +
		"open_code bytes -> TypeError: open_code() argument 'path' must be str, not bytes\n" +
		"events -> [('setopencodehook', ())]\n"
	if stdout.String() != wantOut || stderr.String() != "" {
		t.Errorf("stdout:\n%s\nstderr:\n%s\nwant stdout:\n%s", stdout.String(), stderr.String(), wantOut)
	}
	wantCalls := "/some/path.py data|/x/fail data|/via/utf8 data"
	if got := strings.Join(calls, "|"); got != wantCalls {
		t.Errorf("hook calls %q, want %q", got, wantCalls)
	}
}

// TestIOTextEncoding compares text_encoding().
func TestIOTextEncoding(t *testing.T) {
	ioCheckProgram(t, `
show('None', lambda: _io.text_encoding(None))
show('locale', lambda: _io.text_encoding('locale'))
show('utf-8', lambda: _io.text_encoding('utf-8'))
show('stacklevel', lambda: _io.text_encoding(None, 3))
show('int', lambda: _io.text_encoding(1))
show('no args', lambda: _io.text_encoding())
show('stacklevel str', lambda: _io.text_encoding(None, 'x'))
show('too many', lambda: _io.text_encoding(None, 1, 2))
`)
}
