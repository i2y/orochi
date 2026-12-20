package vm

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// sourceEncodingCases are sources whose coding cookie names an encoding
// other than UTF-8, latin-1 and ASCII, or names none that exists, with the
// bytes that CPython's tokenizer decodes through the codec machinery
// (PyUnicode_Decode in decode_str, io.open in fp_setreadl).
var sourceEncodingCases = []struct {
	name string
	src  string // a Python bytes literal
}{
	{"unknown", `b"# coding: foo\nx=1\n"`},
	{"unknown line 2", `b"\n# coding: foo\nx=1\n"`},
	{"koi8-r", `"# -*- coding: koi8-r -*-\nx = 'привет'\n".encode("koi8-r")`},
	{"cp1252", `b"# coding: cp1252\nx = '\x80'\n"`},
	{"ascii bad byte", `b"# coding: ascii\nx = '\xff'\n"`},
	{"latin-1 high byte", `b"# coding: latin-1\nx = '\xff'\n"`},
	{"utf-16", `b"# coding: utf-16\nx=1\n"`},
	{"utf-8-sig", `b"# coding: utf-8-sig\nx=1\n"`},
	{"BOM against latin-1", `b"\xef\xbb\xbf# coding: latin-1\nx=1\n"`},
	{"shift_jis", `b"# coding: shift_jis\nx = '\x82\xa0'\n"`},
	{"shift_jis truncated", `b"# coding: shift_jis\nx = '\x82'\n"`},
	{"euc-jp", `b"# coding: euc-jp\nx = '\xa4\xa2'\n"`},
	{"rot13 is not a text encoding", `b"# coding: rot13\nx=1\n"`},
	{"hex is not a text encoding", `b"# coding: hex\nx=1\n"`},
	{"base64 is not a text encoding", `b"# coding: base64\nx=1\n"`},
	{"punycode", `b"# coding: punycode\nx=1\n"`},
	{"idna", `b"# coding: idna\nx=1\n"`},
	{"raw_unicode_escape", `b"# coding: raw_unicode_escape\nx = '\\u00e9'\n"`},
	{"unicode_escape lone surrogate", `b"# coding: unicode_escape\nx = '\\ud800'\n"`},
	{"utf-7", `b"# coding: utf-7\nx = 1\n"`},
	{"mbcs is Windows only", `b"# coding: mbcs\nx=1\n"`},
	{"the cookie of a str is ignored", `"# coding: foo\nx=1\n"`},
	{"cr newlines", `b"# coding: cp437\rx = 1\ry = '\x80'\r"`},
	{"cookie in a string", `b"x = '# coding: foo'\n"`},
	{"two cookies, the first counts", `b"# coding: cp1251\n# coding: foo\nx=1\n"`},
	{"cookie after code", `b"x=1\n# coding: foo\n"`},
	{"non-ASCII cookie", `b"# coding: \xff\nx=1\n"`},
	{"cp037 EBCDIC", `"# coding: cp037\nx = 1\n".encode("cp037")`},
	{"identifier in koi8-r", `"# coding: koi8-r\nпривет = 1\n".encode("koi8-r")`},
	{"syntax error in koi8-r", `"# coding: koi8-r\nx = 'привет' +\n".encode("koi8-r")`},
	{"empty source", `b""`},
}

// TestSourceEncodingCompileSameAsCPython is compile() of bytes in each of
// the encodings of sourceEncodingCases, which decodes them as CPython's
// tokenizer does, through the codec registry, and fails with CPython's
// SyntaxError (the message, line, offset and text) for an encoding that is
// unknown, is not a text encoding, or cannot decode the bytes.
func TestSourceEncodingCompileSameAsCPython(t *testing.T) {
	var b strings.Builder
	b.WriteString(`
def t(label, src):
    try:
        c = compile(src, "<s>", "exec")
        ns = {}
        exec(c, ns)
        print(label, "OK", {k: v for k, v in ns.items() if not k.startswith("__")})
    except BaseException as e:
        if isinstance(e, SyntaxError):
            print(label, "SyntaxError", e.msg, e.lineno, e.offset, repr(e.text), e.filename)
        else:
            print(label, type(e).__name__, e.args)
`)
	for _, c := range sourceEncodingCases {
		b.WriteString("t(" + pyString(c.name) + ", " + c.src + ")\n")
	}
	checkSameAsCPython(t, b.String())
}

// pyString is s as a Python string literal.
func pyString(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

// TestSourceEncodingImportSameAsCPython imports modules whose source is in
// another encoding (importlib's source_to_code compiles their bytes), and
// reads their source back with the encoding of the cookie.
func TestSourceEncodingImportSameAsCPython(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("m_koi8.py", []byte("# -*- coding: koi8-r -*-\nx = '\xd0\xd2\xc9\xd7\xc5\xd4'\n"))
	write("m_sjis.py", []byte("# coding: shift_jis\nx = '\x82\xa0'\n"))
	write("m_unknown.py", []byte("# coding: foo\nx = 1\n"))
	write("m_rot13.py", []byte("# coding: rot13\nx = 1\n"))
	checkSameAsCPython(t, `
import sys, linecache, importlib
sys.path.insert(0, `+pyString(filepath.ToSlash(dir))+`)
sys.dont_write_bytecode = True
for name in ("m_koi8", "m_sjis", "m_unknown", "m_rot13"):
    try:
        m = importlib.import_module(name)
        print(name, ascii(m.x), ascii(m.__loader__.get_source(name)))
    except BaseException as e:
        if isinstance(e, SyntaxError):
            print(name, "SyntaxError", e.msg, e.lineno, e.offset, repr(e.text), e.filename.endswith(name + ".py"))
        else:
            print(name, type(e).__name__, e.args)
`)
}

// sourceEncodingFiles are scripts, as `python file.py` runs them: the file
// tokenizer reads them through a stream of the cookie's encoding
// (fp_setreadl), which decodes in chunks, so an error in the first chunk is
// "encoding problem" (the stream's first readline fails) and an error
// further on is a "(unicode error)" at its line.
var sourceEncodingFiles = map[string]string{
	"unknown":         "# coding: foo\nx=1\nprint(x)\n",
	"unknown_line2":   "\n# coding: foo\nx=1\nprint(x)\n",
	"koi8":            "# -*- coding: koi8-r -*-\nx = '\xd0\xd2\xc9\xd7\xc5\xd4'\nprint(x)\n",
	"koi8_line2":      "#!/usr/bin/python\n# -*- coding: koi8-r -*-\nx = '\xd0\xd2\xc9\xd7\xc5\xd4'\nprint(x)\n",
	"koi8_name":       "# coding: koi8-r\n\xd0\xd2\xc9\xd7\xc5\xd4 = 1\nprint(\xd0\xd2\xc9\xd7\xc5\xd4)\n",
	"koi8_error":      "# coding: koi8-r\nx = '\xd0\xd2\xc9\xd7\xc5\xd4'\nprint(1/0)\n",
	"koi8_syntax":     "# coding: koi8-r\nx = '\xd0\xd2\xc9\xd7\xc5\xd4' +\n",
	"cp1252":          "# coding: cp1252\nx = '\x80'\nprint(x)\n",
	"ascii_bad":       "# coding: ascii\nx = '\xff'\nprint(x)\n",
	"latin1":          "# coding: latin-1\nx = '\xe9'\nprint(x)\n",
	"shift_jis":       "# coding: shift_jis\nx = '\x82\xa0'\nprint(x)\n",
	"shift_jis_bad":   "# coding: shift_jis\nx = '\x82'\nprint(x)\n",
	"shift_jis_later": "# coding: shift_jis\n" + strings.Repeat("x = 1  # pad\n", 800) + "y = '\x82'\nprint(x)\n",
	"shift_jis_eof":   "# coding: shift_jis\nx = 1\ny = '\x82",
	"iso2022_jp":      "# coding: iso2022_jp\nx = '\x1b$B$\"\x1b(B'\nprint(x)\n",
	"iso2022_jp_span": "# coding: iso2022_jp\nx = '''\x1b$B$\"\ny=\x1b(B'''\nprint(x)\n",
	"rot13":           "# coding: rot13\nx=1\n",
	"utf7":            "# coding: utf-7\nx=1\nprint(x)\n",
	"bom_latin1":      "\xef\xbb\xbf# coding: latin-1\nx=1\n",
	"cr":              "# coding: cp437\rx = 1\ry = '\x80'\rprint(y)\r",
	"crlf":            "# coding: cp437\r\nx = 1\r\ny = '\x80'\r\nprint(y)\r\n",
	"utf8_syntax":     "# coding: utf-8\nx = 'abc' +\n",
	"plain_syntax":    "y = 2\nx = 1 +\nz = 3\n",
}

// TestSourceEncodingScriptsSameAsCPython runs each of sourceEncodingFiles as
// a script and compares what is printed, the traceback and the exit status
// with CPython's, among them the line of source that a SyntaxError shows
// (which CPython reads from the file again, in the file's encoding).
func TestSourceEncodingScriptsSameAsCPython(t *testing.T) {
	python := cpython(t)
	dir := t.TempDir()
	names := make([]string, 0, len(sourceEncodingFiles))
	for name := range sourceEncodingFiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		file := filepath.Join(dir, name+".py")
		if err := os.WriteFile(file, []byte(sourceEncodingFiles[name]), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Run(name, func(t *testing.T) {
			wantOut, wantErr, wantStatus := runProgramCPython(t, python, file)
			gotOut, gotErr, gotStatus := runProgramOrochi(file)
			if gotOut == wantOut && gotErr == wantErr && gotStatus == wantStatus {
				return
			}
			if ref, ok := cpytest.Lookup315(); ok {
				refOut, refErr, refStatus := runProgramCPython(t, ref, file)
				if gotOut == refOut && gotErr == refErr && gotStatus == refStatus {
					return
				}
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
		})
	}
}

// TestSyntaxErrorTextOfFileInputSameAsCPython is the text of a SyntaxError
// in a Py_file_input parse: CPython reads it from the file that the filename
// names (_PyErr_ProgramDecodedTextObject), whatever the source of the parse
// is, and from the tokenizer's buffer when there is no such line.
func TestSyntaxErrorTextOfFileInputSameAsCPython(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "real.txt")
	if err := os.WriteFile(file, []byte("line one\nline two\n\xd0\xd2\xc9\xd7\xc5\xd4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkSameAsCPython(t, `
def t(src, mode="exec", filename=`+pyString(filepath.ToSlash(file))+`):
    try:
        compile(src, filename, mode)
    except SyntaxError as e:
        print(repr(src), mode, e.msg, e.lineno, e.offset, repr(e.text))
t("x = 1 +")
t("\n\nx = 1 +")
t("\n\n\n\nx = 1 +")
t("x = 1 +", "eval")
t("x = 1 +", "single")
t("x = (", "exec")
t("if 1:\nx = 2")
t(b"# coding: latin-1\nx = 1 +\n")
t("x = 1 +", filename="<string>")
t("x = 1 +", filename="no such file.py")
`)
}
