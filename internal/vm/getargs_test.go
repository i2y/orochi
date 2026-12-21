package vm

import (
	"fmt"
	"strings"
	"testing"
)

// getargsUnits are the numeric and character format units that
// TestGetargsUnits checks, each of which _testcapi has a getargs_<unit>
// function for that parses one argument with the unit alone.
const getargsUnits = "bBhHiInlkLKfdDcCp"

// getargsArgs are the arguments TestGetargsUnits passes, as Python
// expressions.
var getargsArgs = []string{
	"0", "-1", "1", "127", "128", "255", "256", "-128", "-129", "32767", "32768", "-32768", "-32769",
	"65535", "65536", "2**31-1", "2**31", "-2**31", "-2**31-1", "2**32-1", "2**32", "2**63-1", "2**63",
	"-2**63", "-2**63-1", "2**64-1", "2**64", "2**64+5", "-2**64-1", "2**100", "-2**100", "True",
	"1.5", "-0.0", "1e300", "-1e300", "float('inf')", "float('nan')", "3+4j", "1j", "'a'", "'ab'", "''",
	"'\\u20ac'", "'\\U0001f600'", "b'a'", "b'ab'", "b''", "None", "[]", "[0]", "Idx()", "Flt()",
	"Big()",
}

// getargsPrelude defines the classes getargsArgs use.
const getargsPrelude = `
class Idx:
    def __index__(self): return 7
class Flt:
    def __float__(self): return 2.5
class Big:
    def __index__(self): return 2**70
`

// TestGetargsUnits checks the numeric and character format units of
// PyArg_ParseTuple against CPython's _testcapi.getargs_<unit> functions:
// the value stored, or the exception and its message.
func TestGetargsUnits(t *testing.T) {
	py := getargsPrelude + `
import _testcapi
args = [` + strings.Join(getargsArgs, ", ") + `]
for u in "` + getargsUnits + `":
    f = getattr(_testcapi, "getargs_" + u)
    for i, a in enumerate(args):
        try:
            v = f(a)
        except Exception as e:
            print(u, i, type(e).__name__ + ":", e)
        else:
            print(u, i, repr(v))
`
	want := strings.Split(strings.TrimSuffix(runCPython(t, py), "\n"), "\n")

	ts := newInitializedThreadState(t)
	globals := PyDict_New()
	if PyDict_SetItemString(ts, globals, "__builtins__", PyEval_GetBuiltins(ts).value()) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	mustOK(t, ts, PyRun_StringFlags(ts, []byte(getargsPrelude), Py_file_input, globals, globals, nil))
	args := make([]Value, len(getargsArgs))
	for i, a := range getargsArgs {
		args[i] = mustOK(t, ts, PyRun_StringFlags(ts, []byte(a), Py_eval_input, globals, globals, nil))
	}

	var got []string
	for _, u := range getargsUnits {
		for i, a := range args {
			got = append(got, fmt.Sprintf("%c %d %s", u, i, getargsParse(t, ts, byte(u), a)))
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%d results, CPython printed %d lines", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("unit %s, argument %s:\n got %s\nwant %s", got[i][:1], getargsArgs[i%len(getargsArgs)], got[i], want[i])
		}
	}
}

// getargsParse parses arg with the format unit u as _testcapi's
// getargs_<u> does and returns the repr of the result it returns, or the
// exception's type and message.
func getargsParse(t *testing.T, ts *ThreadState, u byte, arg Value) string {
	t.Helper()
	tuple := tupleFromSlice([]Value{arg})
	var ok bool
	var result Value
	switch u {
	case 'b', 'B', 'c':
		var v uint8
		if ok = PyArg_ParseTuple(ts, tuple, string(u), &v); ok {
			result = MakeInt(int64(v))
		}
	case 'h':
		var v int16
		if ok = PyArg_ParseTuple(ts, tuple, "h", &v); ok {
			result = MakeInt(int64(v))
		}
	case 'H':
		var v uint16
		if ok = PyArg_ParseTuple(ts, tuple, "H", &v); ok {
			result = MakeInt(int64(v))
		}
	case 'i', 'n', 'C', 'p':
		var v int
		if ok = PyArg_ParseTuple(ts, tuple, string(u), &v); ok {
			result = MakeInt(int64(v))
		}
	case 'I':
		var v uint32
		if ok = PyArg_ParseTuple(ts, tuple, "I", &v); ok {
			result = MakeInt(int64(v))
		}
	case 'l', 'L':
		var v int64
		if ok = PyArg_ParseTuple(ts, tuple, string(u), &v); ok {
			result = MakeInt(v)
		}
	case 'k', 'K':
		var v uint64
		if ok = PyArg_ParseTuple(ts, tuple, string(u), &v); ok {
			result = PyLong_FromUnsignedLongLong(v)
		}
	case 'f':
		var v float32
		if ok = PyArg_ParseTuple(ts, tuple, "f", &v); ok {
			result = PyFloat_FromDouble(float64(v))
		}
	case 'd':
		var v float64
		if ok = PyArg_ParseTuple(ts, tuple, "d", &v); ok {
			result = PyFloat_FromDouble(v)
		}
	case 'D':
		var v Py_complex
		if ok = PyArg_ParseTuple(ts, tuple, "D", &v); ok {
			result = PyComplex_FromCComplex(v)
		}
	default:
		t.Fatalf("unit %c", u)
	}
	if !ok {
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			t.Fatalf("unit %c: PyArg_ParseTuple failed without an exception", u)
		}
		return Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString()
	}
	return reprOf(t, ts, result)
}

// getargsStringUnits are the functions of _testcapi that parse one
// argument with a string or buffer format unit, which
// TestGetargsStringUnits checks: the unit, whether the parse is of the
// one argument in a tuple (all are), and how the result is shown.
var getargsStringUnits = []struct {
	name   string // the _testcapi function
	format string // the format it parses the argument with
}{
	{"getargs_s", "s"},
	{"getargs_s_hash", "s#"},
	{"getargs_s_star", "s*"},
	{"getargs_z", "z"},
	{"getargs_z_hash", "z#"},
	{"getargs_z_star", "z*"},
	{"getargs_y", "y"},
	{"getargs_y_hash", "y#"},
	{"getargs_y_star", "y*"},
	{"getargs_w_star", "w*:getargs_w_star"},
	{"getargs_S", "S"},
	{"getargs_Y", "Y"},
	{"getargs_U", "U"},
	{"getargs_es", "es"},
	{"getargs_et", "et"},
	{"getargs_es_hash", "es#"},
	{"getargs_et_hash", "et#"},
}

// getargsStringArgs are the arguments TestGetargsStringUnits passes, as
// Python expressions.
var getargsStringArgs = []string{
	"'abc'", "''", "'a\\x00b'", "'\\u20ac'", "'\\U0001f600'",
	"b'abc'", "b''", "b'a\\x00b'", "bytearray(b'abc')", "bytearray(b'')",
	"memoryview(b'abc')", "memoryview(bytearray(b'abc'))",
	"None", "42", "3.5", "[]", "()", "{}", "object()",
}

// TestGetargsStringUnits checks the string and buffer format units of
// PyArg_ParseTuple against CPython's _testcapi functions: the value
// stored (as the _testcapi function shows it), or the exception and its
// message.
func TestGetargsStringUnits(t *testing.T) {
	py := `
import _testcapi
args = [` + strings.Join(getargsStringArgs, ", ") + `]
for u in [
    "getargs_s", "getargs_s_hash", "getargs_s_star",
    "getargs_z", "getargs_z_hash", "getargs_z_star",
    "getargs_y", "getargs_y_hash", "getargs_y_star",
    "getargs_w_star", "getargs_S", "getargs_Y", "getargs_U",
    "getargs_es", "getargs_et", "getargs_es_hash", "getargs_et_hash",
]:
    f = getattr(_testcapi, u)
    for i, a in enumerate(args):
        try:
            v = f(a)
        except Exception as e:
            print(u, i, type(e).__name__ + ":", e)
        else:
            print(u, i, repr(v))
`
	want := strings.Split(strings.TrimSuffix(runCPython(t, py), "\n"), "\n")

	ts := newInitializedThreadState(t)
	globals := PyDict_New()
	if PyDict_SetItemString(ts, globals, "__builtins__", PyEval_GetBuiltins(ts).value()) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	args := make([]Value, len(getargsStringArgs))
	for i, a := range getargsStringArgs {
		args[i] = mustOK(t, ts, PyRun_StringFlags(ts, []byte(a), Py_eval_input, globals, globals, nil))
	}

	var got []string
	for _, u := range getargsStringUnits {
		for i, a := range args {
			got = append(got, u.name+" "+itoa(i)+" "+getargsParseString(t, ts, u.format, u.name, a))
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%d results, CPython printed %d lines", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("%s:\n got %s\nwant %s", strings.Fields(got[i])[0]+" argument "+getargsStringArgs[i%len(getargsStringArgs)], got[i], want[i])
		}
	}
}

// itoa returns the decimal string of i.
func itoa(i int) string {
	return fmt.Sprintf("%d", i)
}

// getargsParseString parses arg with format as the _testcapi function
// name does and returns what it returns: bytes objects for the string
// units (the buffer for w*, mutated as getargs_w_star mutates it), the
// object for S, Y and U, None for a z unit of None.
func getargsParseString(t *testing.T, ts *ThreadState, format, name string, arg Value) string {
	t.Helper()
	tuple := tupleFromSlice([]Value{arg})
	var result Value
	ok := false
	switch {
	case format == "s" || format == "y":
		var str string
		if ok = PyArg_ParseTuple(ts, tuple, format, &str); ok {
			result = PyBytes_FromString(str)
		}
	case format == "s#" || format == "y#":
		var str string
		var size int
		if ok = PyArg_ParseTuple(ts, tuple, format, &str, &size); ok {
			result = PyBytes_FromStringAndSize(str[:size])
		}
	case format == "s*" || format == "y*" || format == "w*:getargs_w_star" || format == "z*":
		var buf Py_buffer
		if ok = PyArg_ParseTuple(ts, tuple, format, &buf); ok {
			if format == "w*:getargs_w_star" && 2 <= buf.Len {
				buf.Buf[0] = '['
				buf.Buf[buf.Len-1] = ']'
			}
			if format == "z*" && buf.Obj.IsNULL() {
				result = Py_None
			} else {
				result = PyBytes_FromStringAndSize(string(buf.Buf[:buf.Len]))
			}
			PyBuffer_Release(ts, &buf)
		}
	case format == "z":
		var str cstring
		if ok = PyArg_ParseTuple(ts, tuple, format, &str); ok {
			if !str.isNULL() {
				result = PyBytes_FromString(str.s)
			} else {
				result = Py_None
			}
		}
	case format == "z#":
		var str cstring
		var size int
		if ok = PyArg_ParseTuple(ts, tuple, format, &str, &size); ok {
			if !str.isNULL() {
				result = PyBytes_FromStringAndSize(str.s[:size])
			} else {
				result = Py_None
			}
		}
	case format == "S" || format == "Y" || format == "U":
		var obj Value
		if ok = PyArg_ParseTuple(ts, tuple, format, &obj); ok {
			result = obj
		}
	case format == "es" || format == "et":
		var str string
		if ok = PyArg_Parse(ts, arg, format, cstring{}, &str); ok {
			result = PyBytes_FromString(str)
		}
	case format == "es#" || format == "et#":
		var str string
		var size int
		if ok = PyArg_Parse(ts, arg, format, cstring{}, &str, &size); ok {
			result = PyBytes_FromStringAndSize(str[:size])
		}
	default:
		t.Fatalf("format %q", format)
	}
	if !ok {
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			t.Fatalf("%s: the parse failed without an exception", name)
		}
		return Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString()
	}
	return reprOf(t, ts, result)
}

// TestNoneArgumentErrors checks argument errors that say "not None" for
// None, as _PyArg_BadArgument and the converters of getargs.c do, where
// other types are named by their type.
func TestNoneArgumentErrors(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3
def t(label, f):
    try:
        f()
    except TypeError as e:
        print(label, e)
for v in [None, 1]:
    t('type.__new__ 1', lambda: type.__new__(type, v, (), {}))
    t('type.__new__ 2', lambda: type.__new__(type, 'X', v, {}))
    t('add_note', lambda: Exception().add_note(v))
    t('object.__format__', lambda: object().__format__(v))
    t('Cursor', lambda: sqlite3.Cursor(v))
    t('Row 1', lambda: sqlite3.Row(v, ()))
    c = sqlite3.connect(':memory:')
    t('Row 2', lambda: sqlite3.Row(c.cursor(), v))
    c.close()
`)
}
