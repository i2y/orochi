//go:build interactive_pending

package vm

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/tokenizer"
)

// Tests of the interactive loop (pythonrun_interactive.go). TestInteractive
// runs command lines that reach the loop, with their input as standard
// input, in-process with py_BytesMain and with CPython 3.14 as a process
// (runPymainCases): standard input is not a terminal for either, so both
// run the basic REPL, which reads with PyOS_StdioReadline in CPython.
// TestInteractiveAPI calls PyRun_InteractiveOneFlags,
// PyRun_InteractiveOneObject and PyRun_InteractiveLoopFlags, from Go and
// from CPython with ctypes.
//
// Each statement the loop runs registers its source with
// linecache._register_code, and orochi cannot import linecache yet (there
// is no import system): interactiveTestSetup, run first (as the
// PYTHONSTARTUP file, or before the command of -c), puts a linecache of its
// own in sys.modules, which prints what it is given, and an excepthook,
// which prints the exception and its traceback without the traceback
// module (which CPython's display uses and orochi cannot import either).

// interactiveTestSetup is the start of the runs of the interactive loop.
const interactiveTestSetup = `import sys
m = type(sys)("linecache")
def _register_code(code, string, name):
    print("register", code.co_filename, repr(string), name, file=sys.stderr)
m._register_code = _register_code
sys.modules["linecache"] = m
def excepthook(t, v, tb):
    print("excepthook:", t.__name__, repr(v.args), file=sys.stderr)
    if isinstance(v, SyntaxError):
        print("  ", repr(v.msg), v.filename, v.lineno, v.offset, repr(v.text), v.end_lineno, v.end_offset, file=sys.stderr)
    while tb is not None:
        print("  tb", tb.tb_frame.f_code.co_filename, tb.tb_lineno, file=sys.stderr)
        tb = tb.tb_next
sys.excepthook = excepthook
`

func TestInteractive(t *testing.T) {
	python, progname := pymainCPython(t)
	setup := filepath.Join(t.TempDir(), "setup.py")
	if err := os.WriteFile(setup, []byte(interactiveTestSetup), 0o644); err != nil {
		t.Fatal(err)
	}
	startup := []string{"PYTHONSTARTUP=" + setup}
	qi := []string{"-q", "-i"}
	memoryErrors := strings.Repeat("raise MemoryError\n", 16)
	stdinClass := func(encoding string) string {
		return "import sys\nclass S:\n  encoding = " + encoding + "\n\nsys.stdin = S()\nx = '\xc3\xa9'\nx\nlen(x)\n"
	}

	cases := []pymainCase{
		// The ways into the loop.
		{name: "empty input", args: qi},
		{name: "banner", args: []string{"-i", "-S"}, env: []string{"PYTHONSTARTUP=" + setup},
			stdin: "1\n",
			structure: func(t *testing.T, got, want pymainResult) {
				// The banner's first line names the build.
				_, gotRest, _ := strings.Cut(got.stderr, "\n")
				_, wantRest, _ := strings.Cut(want.stderr, "\n")
				if got.stdout != want.stdout || gotRest != wantRest || got.status != want.status {
					t.Errorf("got %+v, want %+v", got, want)
				}
			}},
		{name: "-i -", args: []string{"-q", "-i", "-"}, env: startup, stdin: "x = 1\nx\n"},
		{name: "PYTHON_BASIC_REPL", args: qi, env: append([]string{"PYTHON_BASIC_REPL=1"}, startup...), stdin: "x = 1\nx\n"},
		{name: "-c then the loop", args: []string{"-q", "-i", "-c", interactiveTestSetup + "x = 5"}, stdin: "x\n"},
		// PYTHONINSPECT sets inspect but not interactive, which a REPL
		// on a stdin that is not a terminal needs.
		{name: "PYTHONINSPECT without a terminal", args: []string{"-q", "-c", interactiveTestSetup + "x = 5"},
			env: []string{"PYTHONINSPECT=1"}, stdin: "x + 1\n"},

		// Statements.
		{name: "statements", args: qi, env: startup,
			stdin: "x = 1\nx\nif x:\n    print('yes')\n\nprint(x +\n 2)\n1/0\nx\n"},
		{name: "last line without a newline", args: qi, env: startup, stdin: "x = 1\nprint(x)"},
		{name: "compound statement at the end", args: qi, env: startup, stdin: "if 1:\n  print(5)"},
		{name: "blank lines and comments", args: qi, env: startup, stdin: "# comment\n\n  \n1\n\n\n2  # two\n"},
		{name: "output without a newline", args: qi, env: startup, stdin: "print('a', end='')\n1\n"},
		{name: "SystemExit", args: qi, env: startup, stdin: "raise SystemExit(3)\nprint('not reached')\n"},
		{name: "sys.exit message", args: qi, env: startup, stdin: "import sys\nsys.exit('msg')\n"},
		{name: "KeyboardInterrupt", args: qi, env: startup, stdin: "raise KeyboardInterrupt\n1\n"},
		{name: "MemoryError 17 times", args: qi, env: startup, stdin: memoryErrors + "raise MemoryError\n1\n"},
		{name: "MemoryError 16 times", args: qi, env: startup, stdin: memoryErrors + "1\nraise MemoryError\n2\n"},
		{name: "displayhook", args: qi, env: startup,
			stdin: "import sys\nsys.displayhook = lambda v: print('hook', v)\n5\nNone\n"},
		{name: "failing excepthook", args: qi, env: startup,
			stdin: "import sys\nsys.excepthook = lambda *a: 1/0\n1/0\n"},
		{name: "input at the end", args: qi, env: startup, stdin: "x = input()\nhello\n"},
		{name: "sys.stdin.readline", args: qi, env: startup, stdin: "import sys\nsys.stdin.readline()\n"},
		{name: "CRLF", args: qi, env: startup, stdin: "x = 1\r\nif x:\r\n  x\r\n\r\n"},
		{name: "CR inside a line", args: qi, env: startup, stdin: "x = 1\ry = 2\nx\n"},
		{name: "long line", args: qi, env: startup,
			stdin: "x = '" + strings.Repeat("a", 20000) + "'\nlen(x)\n"},
		{name: "non-ASCII", args: qi, env: startup, stdin: "\xc3\xa9 = '\xe2\x82\xac'\n\xc3\xa9\n"},

		// Syntax errors: of the parser, with the source the loop read as
		// their text, and of the compiler, whose text the loop sets.
		{name: "invalid syntax", args: qi, env: startup, stdin: "1 +\nprint(2)\n"},
		{name: "error in a compound statement", args: qi, env: startup,
			stdin: "if 1:\n  x = (\n  1 +)\n\nx = 2\n"},
		{name: "unclosed at the end", args: qi, env: startup, stdin: "print((1,\n2"},
		{name: "unindent", args: qi, env: startup, stdin: "if 1:\n  2\n 3\n4\n"},
		{name: "unexpected indent", args: qi, env: startup, stdin: "  1\n2\n"},
		{name: "tabs", args: qi, env: startup, stdin: "if 1:\n\tif 1:\n        pass\n\n"},
		{name: "unterminated string", args: qi, env: startup, stdin: "x = '''\nabc\n"},
		{name: "f-string", args: qi, env: startup, stdin: "f'{1 +}'\n"},
		{name: "invalid escape", args: qi, env: startup, stdin: "'\\N{nope}'\n1\n"},
		{name: "two statements", args: qi, env: startup, stdin: "1;2\n"},
		{name: "return outside function", args: qi, env: startup, stdin: "return 5\n"},
		{name: "nonlocal", args: qi, env: startup, stdin: "def f():\n  x = 1\n  nonlocal q\n\nf\n"},
		{name: "return in else", args: qi, env: startup,
			stdin: "for x in []:\n  pass\nelse:\n  return 3\n\n"},
		{name: "await and yield", args: qi, env: startup, stdin: "await 1\nyield 1\n"},
		{name: "invalid UTF-8", args: qi, env: startup, stdin: "x = '\xff'\nx\n"},

		// The prompts: sys.ps1 and sys.ps2 as str() makes them, "" when
		// they are missing or str() fails.
		{name: "prompts", args: qi, env: startup,
			stdin: "import sys\nsys.ps1 = 'A> '\nsys.ps2 = 42\nif 1:\n  2\n\n"},
		{name: "empty prompts", args: qi, env: startup,
			stdin: "import sys\nsys.ps1 = sys.ps2 = ''\nif 1:\n  2\n\n3\n"},
		{name: "no prompts", args: qi, env: startup,
			stdin: "import sys\ndel sys.ps1, sys.ps2\nif 1:\n  print(5)\n\n6\n"},
		{name: "failing prompt", args: qi, env: startup,
			stdin: "class P:\n  def __str__(self): raise ValueError\n\nimport sys\nsys.ps1 = P()\n5\n"},
		{name: "non-ASCII prompt", args: qi, env: startup, stdin: "import sys\nsys.ps1 = '\\u20ac> '\n1\n"},
		{name: "prompt with NUL", args: qi, env: startup, stdin: "import sys\nsys.ps1 = 'a\\x00b'\n1\n"},
		{name: "prompt with a surrogate", args: qi, env: startup, stdin: "import sys\nsys.ps1 = '\\ud800'\n1\n"},

		// The encoding: sys.stdin.encoding when it is a str.
		{name: "Latin-1 stdin", args: qi, env: startup, stdin: stdinClass("'latin-1'")},
		{name: "ASCII stdin", args: qi, env: startup, stdin: stdinClass("'ascii'")},
		{name: "encoding not a str", args: qi, env: startup, stdin: stdinClass("42")},
		{name: "encoding with NUL", args: qi, env: startup, stdin: stdinClass("'utf-8\\x00junk'")},
		{name: "failing encoding", args: qi, env: startup,
			stdin: "import sys\nclass S:\n  @property\n  def encoding(self): raise ValueError\n\nsys.stdin = S()\nx = '\xc3\xa9'\nx\n"},
		{name: "stdin None", args: qi, env: startup,
			stdin: "import sys\nsys.stdin = None\nx = '\xc3\xa9'\nx\n"},

		// What differs, for reasons outside the loop.
		{name: "invalid UTF-8 without an encoding", args: qi, env: startup,
			stdin:   "import sys\nsys.stdin = None\nx = \"\xe9\"\n",
			differs: "the parser (string_parser.go) takes the invalid UTF-8 of a string literal that the input has when the tokenizer is given no encoding, where CPython's decode_unicode_with_escapes raises SyntaxError; the loop then cannot make a str of the source",
			want: pymainResult{"", ">>> register <stdin-0> 'import sys\\n' <stdin>\n" +
				">>> register <stdin-1> 'sys.stdin = None\\n' <stdin>\n" +
				">>> excepthook: UnicodeDecodeError ('utf-8', b'x = \"\\xe9\"\\n', 5, 6, 'invalid continuation byte')\n" +
				">>> \n", 0}},
		{name: "from __future__ import braces", args: qi, env: startup,
			stdin:   "from __future__ import braces\n",
			differs: "the parser (_PyPegen_checked_future_import in action_helpers.go) raises the SyntaxError of an unknown future feature, with the file name of the input and no text, where CPython's compiler raises it (future.c), with the file name of the statement's code and the text that the loop sets",
			want: pymainResult{"", ">>> excepthook: SyntaxError ('not a chance',)\n" +
				"   'not a chance' <stdin> 1 24 None 1 30\n" +
				">>> \n", 0}},
	}
	runPymainCases(t, python, progname, cases)
}

// interactiveAPIProgram calls the functions of TestInteractiveAPI from
// CPython with ctypes, on C streams over pipes that hold the input.
const interactiveAPIProgram = `import ctypes, os
libc = ctypes.CDLL(None)
libc.fdopen.restype = ctypes.c_void_p
libc.fdopen.argtypes = [ctypes.c_int, ctypes.c_char_p]
libc.fclose.argtypes = [ctypes.c_void_p]
def fopen(data):
    r, w = os.pipe()
    os.write(w, data)
    os.close(w)
    return libc.fdopen(r, b"r")
one = ctypes.pythonapi.PyRun_InteractiveOneFlags
one.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.c_void_p]
oneobj = ctypes.pythonapi.PyRun_InteractiveOneObject
oneobj.argtypes = [ctypes.c_void_p, ctypes.py_object, ctypes.c_void_p]
loop = ctypes.pythonapi.PyRun_InteractiveLoopFlags
loop.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.c_void_p]
fp = fopen(b"x = 6 * 7\nx\n")
for i in range(3):
    print("one", one(fp, b"<test>", None))
libc.fclose(fp)
fp = fopen(b"1/0\nif 1:\n  2\n\n")
for i in range(3):
    print("oneobj", oneobj(fp, "<obj>", None))
libc.fclose(fp)
print("ps", hasattr(sys, "ps1"), hasattr(sys, "ps2"))
fp = fopen(b"y = 1\ny\n1 +\n")
print("loop", loop(fp, b"<loop>", None))
libc.fclose(fp)
print("ps", repr(sys.ps1), repr(sys.ps2))
`

// TestInteractiveAPI calls PyRun_InteractiveOneFlags,
// PyRun_InteractiveOneObject and PyRun_InteractiveLoopFlags with input
// that is not C's stdin (so with no encoding, and with the prompts "" while
// sys.ps1 and sys.ps2 are not set), and compares what they print and
// return with what CPython's do (interactiveAPIProgram). The Go streams
// are *bufio.Readers of tokenizer.BUFSIZ bytes, which keep what one call
// reads ahead for the next, as the FILE of C's does.
func TestInteractiveAPI(t *testing.T) {
	python := cpython(t)
	cmd := exec.Command(python, "-c", interactiveTestSetup+interactiveAPIProgram)
	cmd.Env = cpytest.Env()
	var wantOut, wantErr bytes.Buffer
	cmd.Stdout = &wantOut
	cmd.Stderr = &wantErr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python3: %v\n%s", err, wantErr.String())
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
	run := func(src string) {
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			t.Errorf("%q failed", src)
		}
	}
	fopen := func(data string) io.Reader {
		return bufio.NewReaderSize(strings.NewReader(data), tokenizer.BUFSIZ)
	}
	run(interactiveTestSetup)
	fp := fopen("x = 6 * 7\nx\n")
	for range 3 {
		run(fmt.Sprintf("print('one', %d)", PyRun_InteractiveOneFlags(ts, fp, "<test>", nil)))
	}
	fp = fopen("1/0\nif 1:\n  2\n\n")
	for range 3 {
		run(fmt.Sprintf("print('oneobj', %d)", PyRun_InteractiveOneObject(ts, fp, PyUnicode_FromString("<obj>"), nil)))
	}
	run(`print("ps", hasattr(sys, "ps1"), hasattr(sys, "ps2"))`)
	fp = fopen("y = 1\ny\n1 +\n")
	run(fmt.Sprintf("print('loop', %d)", PyRun_InteractiveLoopFlags(ts, fp, "<loop>", nil)))
	run(`print("ps", repr(sys.ps1), repr(sys.ps2))`)
	if Py_FinalizeEx(ts) < 0 {
		t.Errorf("Py_FinalizeEx failed")
	}

	if got, want := stdout.String(), wantOut.String(); got != want {
		t.Errorf("stdout differs:\n%s", lineDiff(got, want))
	}
	if got, want := stderr.String(), wantErr.String(); got != want {
		t.Errorf("stderr differs:\n%s", lineDiff(got, want))
	}
}
