// Tests of pystrhex.go: _Py_strhex and its variants against the functions
// of CPython that call them, bytes.hex (the str results) and
// binascii.hexlify (the bytes results, which allow any byte as the
// separator). TestBytesHex (bytesobject_test.go) checks bytes.hex from
// Python.

package vm

import (
	"fmt"
	"strings"
	"testing"
)

// TestStrhex checks _Py_strhex, _Py_strhex_bytes, _Py_strhex_with_sep and
// _Py_strhex_bytes_with_sep: every grouping of the bytes, from the right
// and from the left, the separators of str and bytes (ASCII or not), and
// the errors of separators.
func TestStrhex(t *testing.T) {
	datas := []string{"", "\x00", "\xb9\x01\xef", "\x01\x02\x03\x04\x05\x06\x07", "\xff\xfe\x00\x10\x80"}
	seps := []string{"None", "':'", "b'-'", "'\\xe9'", "b'\\xff'", "'\\x7f'", "b'\\x00'", "''", "b'::'", "'\\u20ac'", "1", "[b'x']"}
	ns := []int{1, 2, 3, -1, -2, -3, 0, 4, -4, 100, -100, 1<<31 - 1, -1 << 31}

	var py strings.Builder
	py.WriteString(`import binascii
def show(f, *a):
    try:
        r = f(*a)
    except BaseException as e:
        print(type(e).__name__ + ': ' + str(e))
    else:
        print(repr(r))
`)
	for _, d := range datas {
		data := fmt.Sprintf("bytes.fromhex(%q)", fmt.Sprintf("%x", d))
		for _, sep := range seps {
			if sep == "None" {
				fmt.Fprintf(&py, "show(%s.hex)\nshow(binascii.hexlify, %s)\n", data, data)
				continue
			}
			for _, n := range ns {
				fmt.Fprintf(&py, "show(%s.hex, %s, %d)\nshow(binascii.hexlify, %s, %s, %d)\n", data, sep, n, data, sep, n)
			}
		}
	}
	want := runCPython(t, py.String())

	ts := newTestThreadState(t)
	sepValue := func(sep string) Value {
		switch sep {
		case "':'":
			return PyUnicode_FromString(":")
		case "b'-'":
			return PyBytes_FromString("-")
		case "'\\xe9'":
			return PyUnicode_FromString("é")
		case "b'\\xff'":
			return PyBytes_FromString("\xff")
		case "'\\x7f'":
			return PyUnicode_FromString("\x7f")
		case "b'\\x00'":
			return PyBytes_FromString("\x00")
		case "''":
			return PyUnicode_FromString("")
		case "b'::'":
			return PyBytes_FromString("::")
		case "'\\u20ac'":
			return PyUnicode_FromString("€")
		case "1":
			return MakeInt(1)
		case "[b'x']":
			l := PyList_New(1)
			PyList_SET_ITEM(l, 0, PyBytes_FromString("x"))
			return l.value()
		}
		t.Fatalf("separator %s", sep)
		return NULL
	}
	show := func(b *strings.Builder, v Value) {
		if v.IsNULL() {
			exc := PyErr_GetRaisedException(ts)
			b.WriteString(Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString() + "\n")
			return
		}
		b.WriteString(reprOf(t, ts, v) + "\n")
	}
	var got strings.Builder
	for _, d := range datas {
		for _, sep := range seps {
			if sep == "None" {
				show(&got, _Py_strhex(ts, []byte(d)))
				show(&got, _Py_strhex_bytes(ts, []byte(d)))
				continue
			}
			for _, n := range ns {
				show(&got, _Py_strhex_with_sep(ts, []byte(d), sepValue(sep), n))
				show(&got, _Py_strhex_bytes_with_sep(ts, []byte(d), sepValue(sep), n))
			}
		}
	}
	if got.String() != want {
		t.Errorf("_Py_strhex differs from bytes.hex and binascii.hexlify:\n%s", lineDiff(got.String(), want))
	}

	// A NULL separator ignores the group size.
	if v := _Py_strhex_with_sep(ts, []byte("\x01\x02"), NULL, 1); v.IsNULL() || asStr(v).goString() != "0102" {
		t.Errorf("_Py_strhex_with_sep(NULL) = %s", reprOf(t, ts, v))
	}
}
