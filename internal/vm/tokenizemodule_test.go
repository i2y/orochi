package vm

import (
	"strings"
	"testing"
)

// tokenizeTestPrelude defines the functions of the programs of
// TestTokenizeModule: tokens(readline, **kw) prints the items of
// _tokenize.TokenizerIter(readline, **kw) and the exceptions that making it
// and calling next() on it raise (until it raised StopIteration twice or
// another exception three times), run(src, **kw) runs tokens over the lines
// of the str src, and both(src) runs run without and with extra_tokens. An
// exception prints as its type, args and location attributes. Warnings go
// to sys.stdout, where they print in order with the rest.
const tokenizeTestPrelude = `import sys
sys.stderr = sys.stdout
import _tokenize

def show(e):
    print("  ", type(e).__name__, e.args, getattr(e, "filename", "-"),
          getattr(e, "lineno", "-"), getattr(e, "offset", "-"),
          getattr(e, "end_lineno", "-"), getattr(e, "end_offset", "-"),
          repr(getattr(e, "text", "-")), getattr(e, "msg", "-"))

def tokens(readline, limit=500, **kw):
    try:
        it = _tokenize.TokenizerIter(readline, **kw)
    except BaseException as e:
        show(e)
        return
    errors = 0
    stops = 0
    for _ in range(limit):
        try:
            tok = next(it)
        except StopIteration as e:
            print("   StopIteration", e.args)
            stops += 1
            if stops == 2:
                return
            continue
        except BaseException as e:
            show(e)
            errors += 1
            if errors == 3:
                return
            continue
        print("  ", tok)
    print("   (limit)")

def run(src, **kw):
    print(repr(src), sorted(kw.items()))
    tokens(iter(src.splitlines(keepends=True)).__next__, **kw)

def both(src):
    run(src, extra_tokens=False)
    run(src, extra_tokens=True)
`

// tokenizeTestSources tokenizes sources without and with extra_tokens:
// every kind of token, positions in lines with non-ASCII characters,
// continuation lines, multi-line strings, and the tokenizer's errors
// (with what next() gives after them).
const tokenizeTestSources = `
for src in [
    "",
    "\n",
    "x = 1\n",
    "x = 1",
    "x\r\ny\r\n",
    "x = 1\r",
    "if x:\n    y = '\xe9'  # comment\n",
    "\xe9 = '\xfc' + \"\xdf\"  # \xf1\n",
    "s = '''a\nb'''\n",
    "s = '''a\n\xe9\nb''' + '\xe9'\n",
    "f'{x!r:>{w}}'\n",
    "f'a{b}c' f\"{d=}\" rf'\\d{e}' F'{f:{g}.{h}}'\n",
    "f'''a{\nx\n}b'''\n",
    "t'{x}' tr'{y!s}'\n",
    "rb'\\x' + Rb'y' + u'z' + b'w'\n",
    "(1,\n 2\n",
    "[1,\n",
    "x = (\n# c\n1)\n",
    "x = 1 + \\\n    2\n",
    "\\\n",
    "if x:\n    y\n  z\n",
    "if x:\n\ty\n        z\n",
    "\tx\n",
    "  x\n",
    "x = $\n",
    "x = ?\n",
    "x = !\n",
    "'abc\n",
    "'abc\nx\n",
    "x = 1 \\ 2\n",
    '"""abc\n',
    "f'{x\n",
    "def f():\n    pass\n",
    "def f():\n    if x:\n        pass\n\n\n# c\n",
    "def f():\n    return 1\nx",
    "# only a comment",
    "# comment\n\n   \n",
    "x = 0b2\n",
    "1_000 0x_1 0o17 1e5 1.5j 0b_1 .5 5. 1e-3J\n",
    "1__0\n",
    "0o8\n",
    "1if x else 2\n",
    "0x1for\n",
    "a ~= b ... -> := **= //= >>= <<= @= != <> == <= >= ** // ^= |= &= %= -= +=\n",
    "async def f():\n    await x\n",
    "class A(B, metaclass=M):\n    @dec\n    def m(self, *a, **k) -> int:\n        return f'{self!r}' + f\"{a=}\"\n",
    "x = 1 if y else z;  del a\n",
    "\x00\n",
    "x\x00y\n",
    "\u20ac\n",
    "a\x0cb\n",
]:
    both(src)

run("".join(" " * i + "if 1:\n" for i in range(101)) + " " * 101 + "x\n", extra_tokens=False)
run("\u20ac = '\U0001f600' + x\n", extra_tokens=True)
`

// tokenizeTestReadline covers the readline functions of TokenizerIter: one
// that raises StopIteration at once or another exception later, one that
// returns objects of the wrong type, an empty line, a str that UTF-8 cannot
// encode, and bytes in an encoding.
const tokenizeTestReadline = `
def stopper():
    raise StopIteration
tokens(stopper, extra_tokens=True)
tokens(stopper, extra_tokens=False)

n = [0]
def bad():
    n[0] += 1
    if n[0] == 2:
        raise ValueError("boom")
    return "x = 1\n"
tokens(bad, extra_tokens=False)

def kbint():
    raise KeyboardInterrupt
tokens(kbint, extra_tokens=True)

def notstr():
    return 42
tokens(notstr, extra_tokens=True)
tokens(iter([b"x = 1\n"]).__next__, extra_tokens=True)
tokens(iter(["x = 1\n"]).__next__, extra_tokens=True, encoding="utf-8")
tokens(42, extra_tokens=True)
tokens(iter(["x = '\udcff'\n"]).__next__, extra_tokens=True)
tokens(iter(["x = 1\n", "", "y\n"]).__next__, extra_tokens=False)
tokens(iter(["x = (1,\n", "", "2)\n"]).__next__, extra_tokens=False)
tokens(iter(["x = 1\n", "\n", "y\n"]).__next__, extra_tokens=False)
tokens(iter(["x = 'a", "b'\n"]).__next__, extra_tokens=True)
tokens(iter(["x = 1\ny = 2\n", "z\n"]).__next__, extra_tokens=True)

class S(str):
    pass
tokens(iter([S("x = 1\n")]).__next__, extra_tokens=True)

for enc in ["latin-1", "utf-8", "UTF8", "utf_8", "Latin-1", "us-ascii", "ascii", "iso-8859-1"]:
    print(repr(enc))
    tokens(iter([b"x = '\xe9\xff'\n", b"y = 1\n"]).__next__, extra_tokens=True, encoding=enc)
tokens(iter([b"\xef\xbb\xbfx = 1\n"]).__next__, extra_tokens=True, encoding="utf-8")
`

// tokenizeTestType covers the arguments of TokenizerIter and its type.
const tokenizeTestType = `
for i, (args, kw) in enumerate([
    ((), {}),
    ((1, 2), {}),
    ((1,), {}),
    ((1, True), {}),
    ((), {"readline": 1, "extra_tokens": True}),
    ((1,), {"extra_tokens": True, "encoding": 5}),
    ((1,), {"extra_tokens": True, "encoding": None}),
    ((1,), {"extra_tokens": True, "encoding": "a\0b"}),
    ((1,), {"extra_tokens": True, "encoding": "\udcff"}),
    ((1,), {"extra_tokens": True, "foo": 1}),
    ((1,), {"extra_tokens": True, "encodin": "x"}),
    ((1,), {"extra_tokens": True, "encoding": "nope"}),
]):
    try:
        _tokenize.TokenizerIter(*args, **kw)
        print(i, "ok")
    except BaseException as e:
        print(i, type(e).__name__, e)

class Bad:
    def __bool__(self):
        raise RuntimeError("no bool")
try:
    _tokenize.TokenizerIter(1, extra_tokens=Bad())
except BaseException as e:
    print(type(e).__name__, e)
for v in [[], [0], 0, 2, "", "x", None]:
    print(repr(v), list(_tokenize.TokenizerIter(iter(["a\n"]).__next__, extra_tokens=v)))

it = _tokenize.TokenizerIter(iter(["a = b\n", "c\n"]).__next__, extra_tokens=True)
T = type(it)
print(T, T.__name__, T.__qualname__, T.__module__, iter(it) is it, T.__basicsize__)
print(T.__doc__, _tokenize.__doc__, T.__flags__ & (1 << 8), T.__flags__ & (1 << 10))
print(_tokenize.TokenizerIter is T, [n for n in dir(_tokenize) if not n.startswith("__")])
print("_tokenize" in sys.builtin_module_names)
try:
    class X(T):
        pass
except TypeError as e:
    print("TypeError", e)
toks = list(it)
print(toks[0][4] is toks[1][4], toks[0][4] is toks[3][4], toks[3][4] is toks[4][4], toks)
print(list(it), next(it, "default"))
`

// tokenizeRun runs src as the __main__ code of a new interpreter,
// initialized as newInitializedThreadState initializes one, whose
// sys.modules has the _tokenize module, and returns what it writes to its
// standard output and error.
//
// The module is put in sys.modules because the import system cannot import
// a built-in module until importlib is set up (_PyImport_InitCore).
func tokenizeRun(t *testing.T, src string) string {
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
	module := mustOK(t, ts, PyInit__tokenize(ts))
	if PyDict_SetItemString(ts, PyImport_GetModuleDict(ts).value(), "_tokenize", module) < 0 {
		t.Fatalf("sys.modules['_tokenize']: %s", formatExceptionForPanic(ts))
	}
	PyRun_SimpleStringFlags(ts, []byte(src), nil)
	if Py_FinalizeEx(ts) < 0 {
		t.Errorf("Py_FinalizeEx failed")
	}
	return out.String()
}

// TestTokenizeModule runs programs that call _tokenize.TokenizerIter with
// orochi and with CPython and compares their output.
func TestTokenizeModule(t *testing.T) {
	for _, c := range []struct{ name, src string }{
		{"sources", tokenizeTestSources},
		{"readline", tokenizeTestReadline},
		{"type", tokenizeTestType},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := tokenizeTestPrelude + c.src
			want := runCPython(t, src)
			got := tokenizeRun(t, src)
			if got != want {
				t.Errorf("output differs:\n%s", lineDiff(got, want))
			}
		})
	}
}

// TestTokenizeModuleDifferences runs the programs whose output differs from
// CPython's for a reason outside this module, and checks that it still
// differs, with the output that the reason explains, so that the test fails
// when the outputs come to match and the case can join TestTokenizeModule.
func TestTokenizeModuleDifferences(t *testing.T) {
	// noCodecSearchFunction is why the encodings that PyUnicode_Decode
	// does not decode itself (UTF-8, Latin-1, ASCII) fail.
	const noCodecSearchFunction = "the codec registry (codecs.go) has no search function until the encodings module, " +
		"which registers it, can be imported (it needs importlib), so _PyCodec_Lookup fails for every other encoding"

	for _, c := range []struct{ name, src, want, reason string }{
		{
			name: "empty encoding",
			src:  `tokens(iter([b"x\n"]).__next__, extra_tokens=True, encoding="")`,
			want: "   LookupError (\"no codec search functions registered: can't find encoding\",) - - - - - '-' -\n" +
				"   MemoryError () - - - - - '-' -\n" +
				"   MemoryError () - - - - - '-' -\n",
			reason: noCodecSearchFunction,
		},
		{
			name: "unknown encoding",
			src:  `tokens(iter([b"x = '\xe9\xff'\n", b"y = 1\n"]).__next__, extra_tokens=True, encoding="nope")`,
			want: "   LookupError (\"no codec search functions registered: can't find encoding\",) - - - - - '-' -\n" +
				"   MemoryError () - - - - - '-' -\n" +
				"   MemoryError () - - - - - '-' -\n",
			reason: noCodecSearchFunction,
		},
		{
			name: "cp1252",
			src:  `tokens(iter([b"x = '\x80'\n"]).__next__, extra_tokens=True, encoding="cp1252")`,
			want: "   LookupError (\"no codec search functions registered: can't find encoding\",) - - - - - '-' -\n" +
				"   MemoryError () - - - - - '-' -\n" +
				"   MemoryError () - - - - - '-' -\n",
			reason: noCodecSearchFunction,
		},
		{
			// After the error at the invalid character, the lexer reads the
			// last three bytes of the emoji as a name, and the decoding
			// that verify_identifier does raises UnicodeDecodeError.
			name: "invalid identifier bytes",
			src:  `run("\u20ac = '\U0001f600' + x\n", extra_tokens=False)`,
			want: "\"€ = '😀' + x\\n\" [('extra_tokens', False)]\n" +
				"   SyntaxError (\"invalid character '€' (U+20AC)\", ('<string>', 1, 1, \"€ = '😀' + x\", 1, 1)) <string> 1 1 1 1 \"€ = '😀' + x\" invalid character '€' (U+20AC)\n" +
				"   (22, '=', (1, 2), (1, 3), \"€ = '😀' + x\\n\")\n" +
				"   SyntaxError ('unknown tokenization error', ('<string>', 1, 12, \"€ = '😀' + x\", None, None)) <string> 1 12 None None \"€ = '😀' + x\" unknown tokenization error\n" +
				"   TypeError ('function takes exactly 5 arguments (1 given)',) - - - - - '-' -\n",
			reason: "the Go lexer's UnicodeDecodeError is a pyerr.Exception, which holds only its message, so the frontEnd (pythonrun.go) calls UnicodeDecodeError with one argument, where C's lexer raises the exception of PyUnicode_DecodeUTF8",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := tokenizeTestPrelude + c.src + "\n"
			cpython := runCPython(t, src)
			got := tokenizeRun(t, src)
			if got == cpython {
				t.Fatalf("the output is now CPython's; move the case to TestTokenizeModule (%s)", c.reason)
			}
			if got != c.want {
				t.Errorf("output differs from the expected difference (%s):\n%s", c.reason, lineDiff(got, c.want))
			}
		})
	}
}
