package vm

import "testing"

// Source text that a caller of Py_CompileStringExFlags says is UTF-8
// (PyCF_IGNORE_COOKIE) is decoded where it is used: a type comment and a
// string literal that are not valid UTF-8 raise an exception. The results are
// those of _testcapi.Py_CompileStringExFlags in CPython 3.15.3.
func TestCompileInvalidUTF8(t *testing.T) {
	ts := newInitializedThreadState(t)
	const (
		ignoreCookie = PyCF_IGNORE_COOKIE
		typeComments = PyCF_IGNORE_COOKIE | PyCF_TYPE_COMMENTS
		badStart     = "'utf-8' codec can't decode byte 0xff in position 0: invalid start byte"
	)
	for _, c := range []struct {
		src   string
		flags int
		want  string
	}{
		{"a=1 # type: \x80", typeComments, "UnicodeDecodeError('utf-8', b'\\x80', 0, 1, 'invalid start byte')"},
		{"a=1 # type: \x80", ignoreCookie, ""},
		{"a=1 # type: \xc3\xa9\n", typeComments, ""},
		{"a=1 # type: ignore\xe9\n", typeComments, "UnicodeDecodeError('utf-8', b'ignore\\xe9', 6, 7, 'unexpected end of data')"},
		{"for a in b: # type: int\xff\n pass", typeComments, "UnicodeDecodeError('utf-8', b'int\\xff', 3, 4, 'invalid start byte')"},
		{"with a as b: # type: \xff\n pass", typeComments, "UnicodeDecodeError('utf-8', b'\\xff', 0, 1, 'invalid start byte')"},
		{"def f(): # type: \xff\n pass", typeComments, "UnicodeDecodeError('utf-8', b'\\xff', 0, 1, 'invalid start byte')"},
		{"def f(a # type: \xff\n ): pass", typeComments, "UnicodeDecodeError('utf-8', b'\\xff', 0, 1, 'invalid start byte')"},
		{"def f(a=8, # type: \x80\n\x80", typeComments, "UnicodeDecodeError('utf-8', b'\\x80', 0, 1, 'invalid start byte')"},
		{"def f(*a, # type: \xff\n **k # type: \xfe\n): pass", typeComments, "UnicodeDecodeError('utf-8', b'\\xff', 0, 1, 'invalid start byte')"},
		{"# \x80\na=1", typeComments, ""},
		{"'\xff'", ignoreCookie, "SyntaxError: (unicode error) " + badStart + " (<test>, line 1)"},
		{"r'\xff'", ignoreCookie, "SyntaxError: (unicode error) " + badStart + " (<test>, line 1)"},
		{"'x\\n\xff'", ignoreCookie, "SyntaxError: (unicode error) " + badStart + " (<test>, line 1)"},
		{"'x\\n\xc3\xa9'", ignoreCookie, ""},
	} {
		cf := _PyCompilerFlags_INIT()
		cf.CfFlags = c.flags
		got := ""
		if Py_CompileStringExFlags(ts, []byte(c.src), "<test>", Py_file_input, &cf, -1).IsNULL() {
			exc := PyErr_GetRaisedException(ts)
			if Py_IS_TYPE(exc, PyExc_SyntaxError) {
				got = "SyntaxError: " + asStr(PyObject_Str(ts, exc)).goString()
			} else {
				got = asStr(PyObject_Repr(ts, exc)).goString()
			}
		}
		if got != c.want {
			t.Errorf("%q with flags %#x: got %q, want %q", c.src, c.flags, got, c.want)
		}
	}
}
