package vm

import (
	"strings"
	"testing"
)

// A name of a keyword that is not valid UTF-8 raises UnicodeDecodeError when
// the parser looks it up, and only then.
func TestParseUndecodableKeyword(t *testing.T) {
	ts := newInitializedThreadState(t)
	const invalid = "a\x80"
	one := MakeInt(1)
	for _, c := range []struct {
		args   []Value
		format string
		kwlist []string
		want   string
	}{
		{nil, "|OO", []string{invalid, "b"}, "UnicodeDecodeError: 'utf-8' codec can't decode"},
		{nil, "|O", []string{invalid}, "UnicodeDecodeError: 'utf-8' codec can't decode"},
		{[]Value{one}, "O|O", []string{invalid, "b"}, ""},
		{nil, "|O", []string{"c"}, "TypeError: this function got an unexpected keyword argument 'b'"},
	} {
		kwargs := PyDict_New()
		PyDict_SetItemString(ts, kwargs, "b", one)
		out := make([]Value, len(c.kwlist))
		ptrs := make([]any, len(out))
		for i := range out {
			ptrs[i] = &out[i]
		}
		got := ""
		if !PyArg_ParseTupleAndKeywords(ts, asTuple(PyTuple_Pack(c.args...)), asDict(kwargs), c.format, c.kwlist, ptrs...) {
			exc := PyErr_GetRaisedException(ts)
			got = Py_TYPE(exc).TpName + ": " + asStr(PyObject_Str(ts, exc)).goString()
		}
		if c.want == "" && got != "" || !strings.HasPrefix(got, c.want) {
			t.Errorf("%q %q: %q, want %q", c.format, c.kwlist, got, c.want)
		}
	}
}
