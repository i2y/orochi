package vm

import (
	"bytes"
	"fmt"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
)

// codecsInterp is an interpreter for the tests of the codecs and its
// standard streams.
type codecsInterp struct {
	ts             *ThreadState
	stdout, stderr bytes.Buffer
}

// newCodecsTestInterp starts an interpreter with the isolated
// configuration (-I) and -B, whose standard streams write to the buffers of
// the codecsInterp, with the codec search function of
// registerCodecsTestSearch.
func newCodecsTestInterp(t *testing.T) *codecsInterp {
	t.Helper()
	ci := new(codecsInterp)
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &ci.stdout
	config.Stderr = &ci.stderr
	config.WriteBytecode = 0
	var ts *ThreadState
	var status PyStatus
	if p := codecsCatchPanic(func() { ts, status = Py_InitializeFromConfig(&config) }); p != "" {
		t.Fatalf("start-up: %s\n%s", p, ci.stderr.String())
	}
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, ci.stderr.String())
	}
	ci.ts = ts
	registerCodecsTestSearch(t, ts)
	return ci
}

// codecsTestSearch is the codec search function of
// registerCodecsTestSearch: it finds no codec.
var codecsTestSearch = PyMethodDef{
	MlName: "codecs_test_search",
	MlMeth: func(ts *ThreadState, self, encoding Value) Value {
		return Py_None
	},
	MlFlags: METH_O,
}

// registerCodecsTestSearch registers a codec search function that finds no
// codec, the answer of the search function of the encodings package
// (Lib/encodings/__init__.py) for a name of no codec it has: orochi's
// start-up does not import encodings yet (_PyUnicode_InitEncodings, see
// pylifecycle.go), and with no search function _PyCodec_Lookup raises
// "no codec search functions registered: can't find encoding" where
// CPython raises "unknown encoding: ...". The programs that run with it
// use only names of no codec of the encodings package outside the fast
// paths of PyUnicode_Decode and PyUnicode_AsEncodedString, or register a
// search function of their own.
func registerCodecsTestSearch(t *testing.T, ts *ThreadState) {
	t.Helper()
	search := PyCFunction_NewEx(&codecsTestSearch, NULL, NULL)
	if search.IsNULL() || PyCodec_Register(ts, search) < 0 {
		t.Fatalf("PyCodec_Register: %s", formatExceptionForPanic(ts))
	}
}

// codecsCatchPanic runs f and returns "" or, when f panics, the panic and
// the stack of the goroutine, so that a fault of the interpreter fails one
// test instead of ending the test binary.
func codecsCatchPanic(f func()) (p string) {
	defer func() {
		if r := recover(); r != nil {
			lines := strings.Split(string(debug.Stack()), "\n")
			if len(lines) > 60 {
				lines = lines[:60]
			}
			p = fmt.Sprint("panic: ", r, "\n", strings.Join(lines, "\n"))
		}
	}()
	f()
	return ""
}

// run runs src in __main__ as PyRun_SimpleStringFlags runs it and returns
// what it wrote to the standard output and error, and the exit status
// that python -c src would have (1 for an exception).
func (ci *codecsInterp) run(t *testing.T, src string) (string, string, int) {
	t.Helper()
	ci.stdout.Reset()
	ci.stderr.Reset()
	var ret int
	if p := codecsCatchPanic(func() { ret = PyRun_SimpleStringFlags(ci.ts, []byte(src), nil) }); p != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", p, ci.stdout.String(), ci.stderr.String())
	}
	PyErr_Clear(ci.ts)
	PyRun_SimpleStringFlags(ci.ts, []byte("import sys\nsys.stdout.flush()\nsys.stderr.flush()\n"), nil)
	status := 0
	if ret != 0 {
		status = 1
	}
	return ci.stdout.String(), ci.stderr.String(), status
}

// checkCodecsProgramIn runs src in ci and with CPython, and reports the
// differences of their output and exit status.
func checkCodecsProgramIn(t *testing.T, ci *codecsInterp, src string) {
	t.Helper()
	checkCodecsProgramInAs(t, ci, src, runCPythonFull)
}

// checkCodecsProgramIn315 is checkCodecsProgramIn with the CPython 3.15
// reference, for the behavior that Unicode 17 changed.
func checkCodecsProgramIn315(t *testing.T, ci *codecsInterp, src string) {
	t.Helper()
	checkCodecsProgramInAs(t, ci, src, runCPython315Full)
}

// checkCodecsProgramInAs runs src in ci and with the CPython of run, and
// reports the differences of their output and exit status.
func checkCodecsProgramInAs(t *testing.T, ci *codecsInterp, src string, run func(testing.TB, string) (string, string, int)) {
	t.Helper()
	wantOut, wantErr, wantStatus := run(t, src)
	gotOut, gotErr, gotStatus := ci.run(t, src)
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

// unicodeCodecsShow is the show function of the Python programs of these
// tests: it prints what a call returns or the exception it raises, with
// the attributes of a UnicodeError.
const unicodeCodecsShow = `def show(f, *a, **k):
    try:
        r = f(*a, **k)
    except Exception as e:
        print('  ', type(e).__name__, ascii(str(e)))
        if isinstance(e, UnicodeError):
            print('    ', e.encoding, ascii(e.object), e.start, e.end, ascii(e.reason))
    else:
        print('  ', ascii(r))
`

// TestUnicodeCodecsNullVersusEmpty compares the encoding and errors
// arguments that are given but empty, which C passes as empty strings
// where a missing argument is NULL: an empty encoding is no codec's name,
// and an empty error handler name is no error handler's.
func TestUnicodeCodecsNullVersusEmpty(t *testing.T) {
	checkCodecsProgramIn(t, newCodecsTestInterp(t), unicodeCodecsShow+`
show(str, b'abc', '')
show(str.encode, 'abc', '')
show(str.encode, '\xe9', 'ascii', '')
show(str, b'\xff', 'utf-8', '')
show(str, b'\xff', 'ascii', '')
show(str, b'\xff', 'latin-1', '')
show(str, b'\xff\xfe\x00', 'utf-16', '')
show(str.encode, 'abc', 'ascii', '')
show(str.encode, '\ud800', 'utf-8', '')
show(str.encode, '\ud800', 'utf-16', '')
show(str.encode, '\u20ac', 'latin-1', '')
show(str, b'abc', 'utf-8', '')
show(str, b'abc', encoding='utf-8')
show(str, b'abc', errors='strict')
show(str, b'\xff', errors='replace')
show(str, b'\xff', errors='')
show(str, b'\xff')
show(str, 'abc', 'utf-8')
show(str, 5, 'utf-8')
show(str, b'', '')
show(str, b'', 'nonexistent')
show(str, b'', 'utf-8', 'nonexistent')
show(str.encode, '', 'nonexistent')
show(str.encode, '', 'utf-8', 'nonexistent')
show(str.encode, 'abc', 'utf-8', 'nonexistent')
show(str.encode, '\xe9', 'utf-8', 'nonexistent')
show(str.encode, 'abc', errors='')
show(str.encode, 'abc', encoding='')
show(str.encode, 'abc', None)
show(str.encode, 'abc', 'utf-8', None)
show(str.encode, 'a\x00bc', 'utf-8\x00')
show(str, b'abc', 'utf-8\x00')
show(str, b'abc', 'utf-8', 'stri\x00ct')
show(str, b'abc', None)
show(str, b'abc', 'utf-8', None)
show(bytes, 'abc', 'ascii', '')
show(bytes, '\xe9', 'ascii', '')
show(bytes, '\xe9', 'ascii')
show(bytes, 'abc', '')
`)
}

// TestUnicodeCodecsFastPaths compares the codecs that PyUnicode_Decode and
// PyUnicode_AsEncodedString run without the codec registry, under the
// spellings that _Py_normalize_encoding takes to them, with every
// built-in error handler.
func TestUnicodeCodecsFastPaths(t *testing.T) {
	checkCodecsProgramIn(t, newCodecsTestInterp(t), unicodeCodecsShow+`
NAMES = ['utf-8', 'utf8', 'UTF-8', 'utf_8', 'Utf 8', ' utf-8 ', 'utf--8', 'utf-16', 'utf16', 'UTF_16',
         'utf-32', 'utf32', 'ascii', 'us-ascii', 'US_ASCII', 'latin-1', 'latin1', 'iso-8859-1', 'iso8859-1',
         'ISO_8859-1', 'Latin_1', 'utf-17', 'utf8x', 'iso_8859_1_x']
HANDLERS = ['strict', 'ignore', 'replace', 'backslashreplace', 'xmlcharrefreplace', 'namereplace',
            'surrogateescape', 'surrogatepass']
STRS = ['', 'abc', 'a\xe9\xff', 'a\u20ac', 'a\U0001f600', 'a\ud800b', '\udc80\udcff', '\ud83d\ude00']
DATAS = [b'', b'abc', b'a\xe9\xff', b'\xff\xfe', b'\xff\xfea\x00', b'\xfe\xff\x00a\xd8\x00\xdc\x00',
         b'\xff\xfe\x00\x00a\x00\x00\x00', b'\x00\x00\xfe\xffa', b'\xed\xa0\x80', b'\xe2\x82', b'a\x00\x00\xd8b\x00']
for name in NAMES:
    for h in HANDLERS:
        for s in STRS:
            print('encode', ascii(name), h, ascii(s))
            show(str.encode, s, name, h)
        for d in DATAS:
            print('decode', ascii(name), h, ascii(d))
            show(str, d, name, h)
`)
}

// unicodeCodecsCase is a call of the C API from Go and the Python
// expression that CPython evaluates to the same result.
type unicodeCodecsCase struct {
	py   string
	call func(ts *ThreadState) Value
}

// TestUnicodeCodecsCAPI compares the C API of the codecs, called from Go
// with NULL (cstring{}) and empty (cstr("")) names, with CPython's
// results for Python calls that run the same C functions.
func TestUnicodeCodecsCAPI(t *testing.T) {
	s := func(v string) Value { return PyUnicode_FromString(v) }
	b := func(v string) Value { return PyBytes_FromString(v) }
	tuple3 := func(ts *ThreadState, v Value, n, bo int) Value {
		if v.IsNULL() {
			return NULL
		}
		return PyTuple_Pack(v, MakeInt(int64(n)), MakeInt(int64(bo)))
	}
	var cases []unicodeCodecsCase
	add := func(py string, call func(ts *ThreadState) Value) {
		cases = append(cases, unicodeCodecsCase{py, call})
	}
	add(`'a\xe9'.encode()`, func(ts *ThreadState) Value {
		return PyUnicode_AsEncodedString(ts, s("a\u00e9"), cstring{}, cstring{})
	})
	add(`'a\xe9'.encode('')`, func(ts *ThreadState) Value {
		return PyUnicode_AsEncodedString(ts, s("a\u00e9"), cstr(""), cstring{})
	})
	add(`'a\xe9'.encode('ascii', '')`, func(ts *ThreadState) Value {
		return PyUnicode_AsEncodedString(ts, s("a\u00e9"), cstr("ascii"), cstr(""))
	})
	add(`'a\xe9'.encode('ascii')`, func(ts *ThreadState) Value {
		return PyUnicode_AsEncodedString(ts, s("a\u00e9"), cstr("ascii"), cstring{})
	})
	add(`'a\xe9'.encode('utf-16', 'strict')`, func(ts *ThreadState) Value {
		return PyUnicode_AsEncodedString(ts, s("a\u00e9"), cstr("utf-16"), cstr("strict"))
	})
	add(`'a\xe9'.encode('UTF_32')`, func(ts *ThreadState) Value {
		return PyUnicode_AsEncodedString(ts, s("a\u00e9"), cstr("UTF_32"), cstring{})
	})
	add(`b'a\xff'.decode()`, func(ts *ThreadState) Value {
		return PyUnicode_Decode(ts, "a\xff", cstring{}, cstring{})
	})
	add(`b'a\xff'.decode(errors='replace')`, func(ts *ThreadState) Value {
		return PyUnicode_Decode(ts, "a\xff", cstring{}, cstr("replace"))
	})
	add(`b'a\xff'.decode('')`, func(ts *ThreadState) Value {
		return PyUnicode_Decode(ts, "a\xff", cstr(""), cstring{})
	})
	add(`b'a\xff'.decode('utf-8', '')`, func(ts *ThreadState) Value {
		return PyUnicode_Decode(ts, "a\xff", cstr("utf-8"), cstr(""))
	})
	add(`b''.decode('nonexistent')`, func(ts *ThreadState) Value {
		return PyUnicode_Decode(ts, "", cstr("nonexistent"), cstring{})
	})
	add(`b'\xff\xfea\x00'.decode('utf16')`, func(ts *ThreadState) Value {
		return PyUnicode_Decode(ts, "\xff\xfea\x00", cstr("utf16"), cstring{})
	})
	add(`b'abc'.decode()`, func(ts *ThreadState) Value {
		return PyUnicode_FromEncodedObject(ts, b("abc"), cstring{}, cstring{})
	})
	add(`str('abc', 'utf-8')`, func(ts *ThreadState) Value {
		return PyUnicode_FromEncodedObject(ts, s("abc"), cstr("utf-8"), cstring{})
	})
	add(`str(5, 'utf-8')`, func(ts *ThreadState) Value {
		return PyUnicode_FromEncodedObject(ts, MakeInt(5), cstr("utf-8"), cstring{})
	})
	add(`str(b'', 'nonexistent')`, func(ts *ThreadState) Value {
		return PyUnicode_FromEncodedObject(ts, b(""), cstr("nonexistent"), cstring{})
	})
	add(`'a\xe9\U0001f600'.encode('utf-16')`, func(ts *ThreadState) Value {
		return PyUnicode_AsUTF16String(ts, s("a\u00e9\U0001f600"))
	})
	add(`'a\xe9\U0001f600'.encode('utf-32')`, func(ts *ThreadState) Value {
		return PyUnicode_AsUTF32String(ts, s("a\u00e9\U0001f600"))
	})
	add(`'a\xe9'.encode('latin-1')`, func(ts *ThreadState) Value { return PyUnicode_AsLatin1String(ts, s("a\u00e9")) })
	add(`'a\u20ac'.encode('latin-1')`, func(ts *ThreadState) Value { return PyUnicode_AsLatin1String(ts, s("a\u20ac")) })
	add(`'a\xe9'.encode('ascii')`, func(ts *ThreadState) Value { return PyUnicode_AsASCIIString(ts, s("a\u00e9")) })
	add(`'a\xe9'.encode('utf-8')`, func(ts *ThreadState) Value { return PyUnicode_AsUTF8String(ts, s("a\u00e9")) })
	add(`'a\xe9\u20ac\U0001f600\n'.encode('unicode_escape')`, func(ts *ThreadState) Value {
		return PyUnicode_AsUnicodeEscapeString(ts, s("a\u00e9\u20ac\U0001f600\n"))
	})
	add(`'a\xe9\u20ac\U0001f600\n'.encode('raw_unicode_escape')`, func(ts *ThreadState) Value {
		return PyUnicode_AsRawUnicodeEscapeString(ts, s("a\u00e9\u20ac\U0001f600\n"))
	})
	add(`b'\\x41\\u20ac\\N{DIGIT ONE}'.decode('unicode_escape')`, func(ts *ThreadState) Value {
		return PyUnicode_DecodeUnicodeEscape(ts, `\x41\u20ac\N{DIGIT ONE}`, cstring{})
	})
	add(`b'\\x4'.decode('unicode_escape')`, func(ts *ThreadState) Value {
		return PyUnicode_DecodeUnicodeEscape(ts, `\x4`, cstring{})
	})
	add(`b'\\u20ac\\x41'.decode('raw_unicode_escape')`, func(ts *ThreadState) Value {
		return PyUnicode_DecodeRawUnicodeEscape(ts, `\u20ac\x41`, cstring{})
	})
	add(`b'+AGE-+2D3eAA-'.decode('utf-7')`, func(ts *ThreadState) Value {
		return PyUnicode_DecodeUTF7(ts, "+AGE-+2D3eAA-", cstring{})
	})
	add(`b'+AGE'.decode('utf-7', 'replace')`, func(ts *ThreadState) Value {
		return PyUnicode_DecodeUTF7(ts, "+AGE", cstr("replace"))
	})
	add(`_codecs.charmap_decode(b'\x80\xff')[0]`, func(ts *ThreadState) Value {
		return PyUnicode_DecodeCharmap(ts, "\x80\xff", NULL, cstring{})
	})
	add(`_codecs.charmap_encode('a\xe9', None, {97: 65, 233: b'E'})[0]`, func(ts *ThreadState) Value {
		mapping := PyDict_New()
		PyDict_SetItem(ts, mapping, MakeInt(97), MakeInt(65))
		PyDict_SetItem(ts, mapping, MakeInt(233), b("E"))
		return PyUnicode_AsCharmapString(ts, s("a\u00e9"), mapping)
	})
	add(`_codecs.charmap_build(''.join(map(chr, range(256)))).size()`, func(ts *ThreadState) Value {
		var tbl strings.Builder
		for i := 0; i < 256; i++ {
			tbl.WriteRune(rune(i))
		}
		m := PyUnicode_BuildEncodingMap(ts, s(tbl.String()))
		if m.IsNULL() {
			return NULL
		}
		return PyObject_CallMethodNoArgs(ts, m, PyUnicode_FromString("size"))
	})
	for _, d := range []string{"\xff\xfea\x00", "\xfe\xff\x00a", "a\x00b\x00", "\x00a\x00b", "a\x00\x00\xd8", "\xff\xfe"} {
		for _, bo := range []int{0, -1, 1} {
			d, bo := d, bo
			add(`_codecs.utf_16_ex_decode(`+pyBytesLiteral(d)+`, None, `+strconv.Itoa(bo)+`, True)`, func(ts *ThreadState) Value {
				byteorder := bo
				v := PyUnicode_DecodeUTF16(ts, d, cstring{}, &byteorder)
				return tuple3(ts, v, len(d), byteorder)
			})
		}
	}
	for _, d := range []string{"\xff\xfe\x00\x00a\x00\x00\x00", "\x00\x00\xfe\xff\x00\x00\x00a", "a\x00\x00\x00", "\x00\x00\x11\x00"} {
		for _, bo := range []int{0, -1, 1} {
			d, bo := d, bo
			add(`_codecs.utf_32_ex_decode(`+pyBytesLiteral(d)+`, None, `+strconv.Itoa(bo)+`, True)`, func(ts *ThreadState) Value {
				byteorder := bo
				v := PyUnicode_DecodeUTF32(ts, d, cstring{}, &byteorder)
				return tuple3(ts, v, len(d), byteorder)
			})
		}
	}

	var py strings.Builder
	py.WriteString("import _codecs\n" + unicodeCodecsShow)
	for _, c := range cases {
		py.WriteString("show(lambda: " + c.py + ")\n")
	}
	want := strings.Split(runCPython(t, py.String()), "\n")

	ts := newInitializedThreadState(t)
	registerCodecsTestSearch(t, ts)
	var got []string
	for _, c := range cases {
		got = append(got, unicodeCodecsShowGo(t, ts, c.call(ts))...)
	}
	gotText := strings.Join(got, "\n") + "\n"
	wantText := strings.Join(want, "\n")
	if gotText != wantText {
		t.Errorf("results differ:\n%s", lineDiff(gotText, wantText))
	}
}

// unicodeCodecsShowGo returns the lines that the show function of
// unicodeCodecsShow prints for the result v of a call (NULL with the
// exception set for an exception).
func unicodeCodecsShowGo(t *testing.T, ts *ThreadState, v Value) []string {
	t.Helper()
	if !v.IsNULL() {
		return []string{"   " + asStr(mustOK(t, ts, PyObject_ASCII(ts, v))).goString()}
	}
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		t.Fatalf("NULL without an exception")
	}
	msg := mustOK(t, ts, PyObject_ASCII(ts, mustOK(t, ts, PyObject_Str(ts, exc))))
	lines := []string{"   " + Py_TYPE(exc).TpName + " " + asStr(msg).goString()}
	if PyObject_TypeCheck(exc, PyExc_UnicodeError) {
		attr := func(name string, ascii bool) string {
			a := mustOK(t, ts, PyObject_GetAttrString(ts, exc, name))
			if ascii {
				return asStr(mustOK(t, ts, PyObject_ASCII(ts, a))).goString()
			}
			return asStr(mustOK(t, ts, PyObject_Str(ts, a))).goString()
		}
		lines = append(lines, "     "+attr("encoding", false)+" "+attr("object", true)+" "+
			attr("start", false)+" "+attr("end", false)+" "+attr("reason", true))
	}
	return lines
}

// pyBytesLiteral returns a Python bytes literal of s.
func pyBytesLiteral(s string) string {
	var b strings.Builder
	b.WriteString("b'")
	for i := 0; i < len(s); i++ {
		b.WriteString("\\x")
		b.WriteByte("0123456789abcdef"[s[i]>>4])
		b.WriteByte("0123456789abcdef"[s[i]&15])
	}
	b.WriteString("'")
	return b.String()
}
