// Differential tests of the changes of CPython 3.15 in sys.monitoring,
// argument parsing, builtins, codecs and number parsing. Every program runs
// with orochi and with CPython 3.15; standard output, standard error and
// exit status must match.

package vm

import (
	"fmt"
	"strings"
	"testing"
)

// TestPy315MonitoringLocalEventSets checks the event sets that
// set_local_events accepts: the exception events can be local in 3.15, and
// its checks come in the order of C (C_RETURN and C_RAISE, BRANCH, then the
// range).
func TestPy315MonitoringLocalEventSets(t *testing.T) {
	checkSameAsCPython(t, `
import sys
M = sys.monitoring
E = M.events
M.use_tool_id(3, "t")
def f():
    pass
for ev in [1 << 20, -1, 1 << 16, 1 << 17, (1 << 16) | (1 << 17), (1 << 16) | (1 << 17) | E.CALL,
           E.BRANCH, E.RAISE, E.EXCEPTION_HANDLED, E.PY_UNWIND, E.PY_THROW, E.RERAISE,
           E.STOP_ITERATION, E.RAISE | E.PY_START, 1 << 19, 1 << 16 | E.RAISE]:
    try:
        M.set_local_events(3, f.__code__, ev)
        print(hex(ev), "ok", M.get_local_events(3, f.__code__))
    except Exception as e:
        print(hex(ev), type(e).__name__, e)
    M.set_local_events(3, f.__code__, 0)
for ev in [1 << 20, -1, 1 << 17, E.BRANCH, 1 << 19]:
    try:
        M.set_events(3, ev)
        print(hex(ev), "global ok", M.get_events(3))
    except Exception as e:
        print(hex(ev), type(e).__name__, e)
    M.set_events(3, 0)
`)
}

// TestPy315MonitoringDisableOtherEvents checks what a callback of an
// event that is not tied to an instruction does when it returns DISABLE: in
// 3.15 the event is disabled for the code object (a local event goes away),
// where 3.14 raised ValueError. C_RETURN still raises it.
func TestPy315MonitoringDisableOtherEvents(t *testing.T) {
	checkSameAsCPython(t, `
import sys
M = sys.monitoring
E = M.events
M.use_tool_id(3, "t")
srcs = {
 "RAISE": "def body():\n    raise KeyError\n",
 "PY_UNWIND": "def body():\n    raise KeyError\n",
 "EXCEPTION_HANDLED": "def body():\n    try:\n        raise KeyError\n    except KeyError:\n        pass\n",
 "PY_THROW": "def gen():\n    yield 1\n    yield 2\ndef body():\n    g = gen()\n    next(g)\n    try:\n        g.throw(ValueError)\n    except ValueError:\n        pass\n",
}
def run(evname, mode):
    ns = {}
    exec(srcs[evname], ns)
    body = ns["body"]
    ev = getattr(E, evname)
    log = []
    def cb(*a):
        log.append(evname)
        return M.DISABLE
    M.register_callback(3, ev, cb)
    try:
        if mode == "g":
            M.set_events(3, ev)
        else:
            M.set_local_events(3, body.__code__, ev)
        for i in range(3):
            try:
                body()
            except BaseException as e:
                log.append(type(e).__name__)
    except Exception as e:
        log.append(("ERR", type(e).__name__, str(e)))
    finally:
        M.set_events(3, 0)
        M.set_local_events(3, body.__code__, 0)
    M.register_callback(3, ev, None)
    print(evname, mode, log, M.get_local_events(3, body.__code__))
for name in srcs:
    for mode in "gl":
        run(name, mode)
# a local event is disabled for its code object only
ns = {}
exec(srcs["RAISE"], ns)
ns2 = {}
exec(srcs["RAISE"], ns2)
log = []
def cb(code, off, exc):
    log.append(code.co_name)
    return M.DISABLE
M.register_callback(3, E.RAISE, cb)
M.set_local_events(3, ns["body"].__code__, E.RAISE)
M.set_local_events(3, ns2["body"].__code__, E.RAISE)
for i in range(2):
    for b in (ns["body"], ns2["body"]):
        try: b()
        except KeyError: pass
print(log, M.get_local_events(3, ns["body"].__code__), M.get_local_events(3, ns2["body"].__code__))
M.set_local_events(3, ns["body"].__code__, 0)
M.set_local_events(3, ns2["body"].__code__, 0)
M.register_callback(3, E.RAISE, None)
log = []
def ccb(*a):
    log.append("c")
    return M.DISABLE
M.register_callback(3, E.C_RETURN, ccb)
M.register_callback(3, E.CALL, lambda *a: None)
M.set_events(3, E.CALL | E.C_RETURN | E.C_RAISE)
try:
    len([])
except Exception as e:
    print(type(e).__name__, e)
M.set_events(3, 0)
print(log)
`)
}

// TestPy315MonitoringLineDisableWithInstruction disables the LINE events
// from their callback while INSTRUCTION events stay on, for global and for
// local events, and when the line events go away while the instruction
// events stay.
func TestPy315MonitoringLineDisableWithInstruction(t *testing.T) {
	checkSameAsCPython(t, `
import sys
M = sys.monitoring
E = M.events
M.use_tool_id(3, "t")
src = "def body():\n    a = 1\n    b = 2\n    c = a + b\n    return c\n"
def run(mode, lret, two):
    ns = {}
    exec(src, ns)
    body = ns["body"]
    cnt = {"L": 0, "I": 0}
    def lcb(code, line):
        cnt["L"] += 1
        return M.DISABLE if lret else None
    def icb(code, off):
        cnt["I"] += 1
    M.register_callback(3, E.LINE, lcb)
    M.register_callback(3, E.INSTRUCTION, icb)
    if mode == "g":
        M.set_events(3, E.LINE | E.INSTRUCTION)
    else:
        M.set_local_events(3, body.__code__, E.LINE | E.INSTRUCTION)
    res = []
    for i in range(3):
        cnt["L"] = cnt["I"] = 0
        body()
        res.append((cnt["L"], cnt["I"] > 0))
        if two and i == 0:
            M.set_events(3, 0)
            M.set_local_events(3, body.__code__, E.INSTRUCTION)
    M.set_events(3, 0)
    M.set_local_events(3, body.__code__, 0)
    M.register_callback(3, E.LINE, None)
    M.register_callback(3, E.INSTRUCTION, None)
    print(mode, lret, two, res)
for mode in "gl":
    for lret in (True, False):
        for two in (False, True):
            run(mode, lret, two)
`)
}

// TestPy315GetargsBitfieldWarns checks the bitfield units B, H, I, k and K
// of PyArg_ParseTuple against CPython's _testcapi functions with the
// warnings turned into errors: 3.15 warns (DeprecationWarning, "integer
// value out of range") about a value that does not fit the C type, and
// takes a negative value that does.
func TestPy315GetargsBitfieldWarns(t *testing.T) {
	const units = "BHIkK"
	py := getargsPrelude + `
import _testcapi, warnings
warnings.simplefilter("error")
args = [` + strings.Join(getargsArgs, ", ") + `]
for u in "` + units + `":
    f = getattr(_testcapi, "getargs_" + u)
    for i, a in enumerate(args):
        try:
            v = f(a)
        except BaseException as e:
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
	mustOK(t, ts, PyRun_StringFlags(ts, []byte(getargsPrelude+"import warnings\nwarnings.simplefilter('error')\n"), Py_file_input, globals, globals, nil))
	args := make([]Value, len(getargsArgs))
	for i, a := range getargsArgs {
		args[i] = mustOK(t, ts, PyRun_StringFlags(ts, []byte(a), Py_eval_input, globals, globals, nil))
	}
	var got []string
	for _, u := range units {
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

// TestPy315GetargsWarnsToSocket checks the same through a function of the
// socket module that parses its address with the I unit.
func TestPy315GetargsWarnsToSocket(t *testing.T) {
	checkSameAsCPython(t, `
import socket, warnings
def t(label, f):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter("always")
        try:
            r = f()
        except BaseException as e:
            r = (type(e).__name__, str(e))
        print(label, r, [(x.category.__name__, str(x.message)) for x in w])
for v in [0, 5, 1 << 32, (1 << 32) + 5, -1, 1 << 64, -(1 << 40), 2 ** 70, True, 1.5]:
    t(("flowinfo", v), lambda: socket.getnameinfo(("::1", 80, v, 0), 0))
    t(("scope_id", v), lambda: socket.getnameinfo(("::1", 80, 0, v), 0))
`)
}

// TestPy315ParseArrayAndKeywords checks PyArg_ParseArrayAndKeywords, which
// takes the keyword arguments as names and values after the positional ones
// (vectorcall), against PyArg_ParseTupleAndKeywords with the same arguments
// as a tuple and a dict: the values stored and the errors are the same.
func TestPy315ParseArrayAndKeywords(t *testing.T) {
	ts := newInitializedThreadState(t)
	type call struct {
		format string
		kwlist []string
		pos    []int
		names  []string
		vals   []int
	}
	calls := []call{
		{"O|OO:fn", []string{"a", "b", "c"}, []int{1}, nil, nil},
		{"O|OO:fn", []string{"a", "b", "c"}, []int{1, 2, 3}, nil, nil},
		{"O|OO:fn", []string{"a", "b", "c"}, nil, []string{"a", "c"}, []int{1, 3}},
		{"O|OO:fn", []string{"a", "b", "c"}, []int{1}, []string{"c"}, []int{3}},
		{"O|OO:fn", []string{"a", "b", "c"}, nil, []string{"b"}, []int{2}},
		{"O|OO:fn", []string{"a", "b", "c"}, nil, nil, nil},
		{"O|OO:fn", []string{"a", "b", "c"}, []int{1, 2}, []string{"b"}, []int{9}},
		{"O|OO:fn", []string{"a", "b", "c"}, []int{1, 2, 3, 4}, nil, nil},
		{"O|OO:fn", []string{"a", "b", "c"}, []int{1}, []string{"zzz"}, []int{3}},
		{"O|OO:fn", []string{"a", "b", "c"}, nil, []string{"zzz"}, []int{3}},
		{"O|OO:fn", []string{"a", "b", "c"}, nil, []string{"a", "b", "c", "d"}, []int{1, 2, 3, 4}},
		{"O|OO", []string{"a", "b", "c"}, nil, []string{"b"}, []int{2}},
		{"O|OO;custom message", []string{"a", "b", "c"}, nil, []string{"b"}, []int{2}},
		{"O|O:fn", []string{"", "b"}, []int{1}, []string{"b"}, []int{2}},
		{"O|O:fn", []string{"", "b"}, nil, []string{"a", "b"}, []int{1, 2}},
		{"O|O$O:fn", []string{"a", "b", "c"}, []int{1, 2}, nil, nil},
		{"O|O$O:fn", []string{"a", "b", "c"}, []int{1}, []string{"b", "c"}, []int{2, 3}},
		{"O|OO:fn", []string{"a", "b", "c"}, nil, []string{"zzz", "a"}, []int{1, 3}},
	}
	show := func(ok bool, vals []Value) string {
		if !ok {
			exc := PyErr_GetRaisedException(ts)
			if exc.IsNULL() {
				return "failed without an exception"
			}
			return Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString()
		}
		var parts []string
		for _, v := range vals {
			if v.IsNULL() {
				parts = append(parts, "-")
			} else {
				parts = append(parts, reprOf(t, ts, v))
			}
		}
		return strings.Join(parts, " ")
	}
	for _, c := range calls {
		pos := make([]Value, len(c.pos))
		for i, v := range c.pos {
			pos[i] = MakeInt(int64(v))
		}
		names := make([]Value, len(c.names))
		stack := append([]Value(nil), pos...)
		kwargs := PyDict_New()
		for i, n := range c.names {
			names[i] = PyUnicode_FromString(n)
			stack = append(stack, MakeInt(int64(c.vals[i])))
			if PyDict_SetItemString(ts, kwargs, n, MakeInt(int64(c.vals[i]))) < 0 {
				t.Fatal(formatExceptionForPanic(ts))
			}
		}
		var kwnames *TupleObject
		if len(names) != 0 {
			kwnames = tupleFromSlice(names)
		}
		var d, a [3]Value
		dok := PyArg_ParseTupleAndKeywords(ts, tupleFromSlice(pos), asDict(kwargs), c.format, c.kwlist, &d[0], &d[1], &d[2])
		dres := show(dok, d[:])
		aok := PyArg_ParseArrayAndKeywords(ts, stack, len(pos), kwnames, c.format, c.kwlist, &a[0], &a[1], &a[2])
		ares := show(aok, a[:])
		if dres != ares {
			t.Errorf("%q %v pos %v kw %v=%v:\n dict  %s\n array %s", c.format, c.kwlist, c.pos, c.names, c.vals, dres, ares)
		}
	}
	// The loop that looks for the unexpected keyword counts down with the
	// keywords that matched (as C's does), so with a keyword that matched
	// it stops before the one that did not, and the message is the general
	// one.
	for _, names := range [][]string{{"a", "zzz"}, {"zzz", "a"}} {
		kwn := tupleFromSlice([]Value{PyUnicode_FromString(names[0]), PyUnicode_FromString(names[1])})
		var a [3]Value
		ok := PyArg_ParseArrayAndKeywords(ts, []Value{MakeInt(1), MakeInt(3)}, 0, kwn, "O|OO:fn", []string{"a", "b", "c"}, &a[0], &a[1], &a[2])
		want := "TypeError: invalid keyword argument for fn()"
		if names[0] == "zzz" {
			want = "TypeError: fn() got an unexpected keyword argument 'zzz'"
		}
		if got := show(ok, a[:]); got != want {
			t.Errorf("keywords %v: %s, want %s", names, got, want)
		}
	}
	// PyArg_ParseArray is PyArg_ParseTuple on an array.
	var x, y Value
	if !PyArg_ParseArray(ts, []Value{MakeInt(1), MakeInt(2)}, "OO", &x, &y) || reprOf(t, ts, x) != "1" || reprOf(t, ts, y) != "2" {
		t.Errorf("PyArg_ParseArray: %v %v", x, y)
	}
	if PyArg_ParseArray(ts, []Value{MakeInt(1)}, "OO:fn", &x, &y) {
		t.Errorf("PyArg_ParseArray of too few arguments succeeded")
	}
	if got := show(false, nil); got != "TypeError: fn() takes exactly 2 arguments (1 given)" {
		t.Errorf("PyArg_ParseArray error: %s", got)
	}
}

// TestPy315ConvertOptionalToNonNegativeSsizeT checks the converter of an
// optional index that refuses a negative number.
func TestPy315ConvertOptionalToNonNegativeSsizeT(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, tc := range []struct {
		arg  Value
		ok   bool
		want int
		msg  string
	}{
		{MakeInt(5), true, 5, ""},
		{MakeInt(0), true, 0, ""},
		{Py_None, true, 9, ""},
		{MakeInt(-1), false, 0, "ValueError: argument cannot be negative"},
		{PyFloat_FromDouble(1.5), false, 0, "TypeError: argument should be integer or None, not 'float'"},
		{PyUnicode_FromString("a"), false, 0, "TypeError: argument should be integer or None, not 'str'"},
	} {
		r := 9
		ok := _Py_convert_optional_to_non_negative_ssize_t(ts, tc.arg, &r) != 0
		if ok != tc.ok {
			t.Errorf("%s: ok = %v", reprOf(t, ts, tc.arg), ok)
		}
		if ok && r != tc.want {
			t.Errorf("%s: result %d, want %d", reprOf(t, ts, tc.arg), r, tc.want)
		}
		if !ok {
			exc := PyErr_GetRaisedException(ts)
			got := Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString()
			if got != tc.msg {
				t.Errorf("%s: %s, want %s", reprOf(t, ts, tc.arg), got, tc.msg)
			}
		}
	}
}

// TestPy315SumExactNumbers checks that the compensated loops of sum() of
// floats and of complex numbers take only exact ints (and, for complex
// numbers, only exact floats): an instance of a subclass, or a bool, ends the
// loop and is added by its type's own addition.
func TestPy315SumExactNumbers(t *testing.T) {
	checkSameAsCPython(t, `
class I(int):
    def __radd__(s, o): return "radd"
    def __add__(s, o): return "add"
class J(int):
    pass
class F(float):
    pass
class FR(float):
    def __radd__(s, o): return "fradd"
def t(label, f):
    try:
        print(label, repr(f()))
    except BaseException as e:
        print(label, type(e).__name__, e)
t("float I", lambda: sum([0.1, 0.2, 0.3, I(1)], 0.0))
t("float I first", lambda: sum([I(1), 0.1], 0.0))
t("float J cancel", lambda: sum([1e100, J(1), -1e100], 0.0))
t("float int cancel", lambda: sum([1e100, 1, -1e100], 0.0))
t("float bool cancel", lambda: sum([1e100, True, -1e100], 0.0))
t("float F", lambda: sum([0.1, F(0.2), 0.3, 1], 0.0))
t("float FR", lambda: sum([0.1, FR(0.2), 0.3], 0.0))
t("float big", lambda: sum([0.1] * 3 + [2 ** 70] + [0.1] * 5, 0.0))
t("float huge", lambda: sum([0.1, 10 ** 400], 0.0))
t("complex J cancel", lambda: sum([1e100, J(1), -1e100], 0j))
t("complex int cancel", lambda: sum([1e100, 1, -1e100], 0j))
t("complex F cancel", lambda: sum([1e100, F(1.0), -1e100], 0j))
t("complex float cancel", lambda: sum([1e100, 1.0, -1e100], 0j))
t("complex bool cancel", lambda: sum([1e100, True, -1e100], 0j))
t("complex mixed", lambda: sum([1j, I(2), 1.5, 0.1, 0.2], 0j))
t("complex FR", lambda: sum([0.1, FR(0.2), 0.3j], 0j))
t("complex huge", lambda: sum([0.1j, 10 ** 400], 0j))
`)
}

// TestPy315DumpTracebackThreadsLimit checks the limit that
// PyUnstable_DumpTracebackThreads puts on the number of threads it dumps: a
// positive max_threads stops the dump with "..." after that many threads,
// and 0 means 100.
func TestPy315DumpTracebackThreadsLimit(t *testing.T) {
	ts := newTestThreadState(t)
	others := []*ThreadState{PyThreadState_New(ts.interp), PyThreadState_New(ts.interp)}
	defer func() {
		for _, o := range others {
			PyThreadState_Clear(o)
			PyThreadState_Delete(o)
		}
	}()
	count := func(s, sub string) int { return strings.Count(s, sub) }
	for _, tc := range []struct {
		max     int
		threads int
		dots    bool
	}{
		{0, 3, false},
		{1, 1, true},
		{2, 2, true},
		{3, 3, false},
		{4, 3, false},
		{100, 3, false},
	} {
		var out strings.Builder
		if msg := PyUnstable_DumpTracebackThreads(&out, nil, ts, tc.max); msg != "" {
			t.Errorf("max %d: %s", tc.max, msg)
			continue
		}
		s := out.String()
		if n := count(s, "hread 0x"); n != tc.threads {
			t.Errorf("max %d: %d threads dumped, want %d:\n%s", tc.max, n, tc.threads, s)
		}
		if has := strings.HasSuffix(s, "...\n"); has != tc.dots {
			t.Errorf("max %d: ends with ...: %v, want %v:\n%s", tc.max, has, tc.dots, s)
		}
	}
	var out strings.Builder
	if msg := _Py_DumpTracebackThreads(&out, nil, ts); msg != "" || count(out.String(), "hread 0x") != 3 {
		t.Errorf("_Py_DumpTracebackThreads: %q\n%s", msg, out.String())
	}
}

// TestPy315CodecLookupNormalization checks the name that a codec search
// function gets: ASCII letters in lower case and spaces as hyphens, and
// nothing else changed (3.14 turned hyphens into underscores). It also
// checks the encoding names that the surrogatepass fast path reads past
// their end.
func TestPy315CodecLookupNormalization(t *testing.T) {
	checkSameAsCPython(t, `
import codecs
seen = []
def sf(name):
    seen.append(name)
    return None
codecs.register(sf)
for n in ["UTF_8x", "Foo Bar", "FOO-bar_Baz", "Ünï  Code", "a\tb", "X.Y"]:
    try:
        codecs.lookup(n)
    except LookupError as e:
        print("LE", e)
print(seen)
for n in ["utf-16-", "utf-16-e", "utf_32_", "utf-8"]:
    try:
        print(n, b"\xed\xa0\x80".decode(n, "surrogatepass"))
    except Exception as e:
        print(n, type(e).__name__, e)
for n in ["utf-16-", "utf-32-", "utf-16-e"]:
    try:
        print(n, "\ud800".encode(n, "surrogatepass"))
    except Exception as e:
        print(n, type(e).__name__, e)
`)
}
