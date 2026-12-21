package vm

import (
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Differential tests of the printing of exceptions (pythonrun_display.go):
// the C fallback that prints an exception when the traceback module
// cannot, which CPython uses too when sys.modules['traceback'] is None,
// the printing of tracebacks with their source lines, SystemExit, and
// sys.unraisablehook.

// cpythonDisplaySetup makes CPython print exceptions with the C fallback,
// to sys.stdout.
const cpythonDisplaySetup = `import sys
sys.modules['traceback'] = None
sys.stderr = sys.stdout
`

// newDisplayTestState returns a sysTestState whose sys.stderr is its
// sys.stdout, as cpythonDisplaySetup makes CPython's, and whose import of
// traceback fails.
func newDisplayTestState(t *testing.T) *sysTestState {
	t.Helper()
	st := newSysTestState(t)
	ts := st.ts
	if PyObject_SetItem(ts, sysAttr(t, ts, "modules"), ustr("traceback"), Py_None) < 0 ||
		PySys_SetObject(ts, "stderr", sysAttr(t, ts, "stdout")) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	return st
}

// writeOut writes s to sys.stdout.
func (st *sysTestState) writeOut(t *testing.T, s string) {
	t.Helper()
	if PyFile_WriteString(st.ts, s, sysAttr(t, st.ts, "stdout")) < 0 {
		t.Fatal(formatExceptionForPanic(st.ts))
	}
}

// compareSegments compares got and want, outputs of a sequence of cases
// each ended by "--\n", case by case.
func compareSegments(t *testing.T, names []string, got, want string) {
	t.Helper()
	g := strings.SplitAfter(got, "--\n")
	w := strings.SplitAfter(want, "--\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gs, ws, name string
		if i < len(g) {
			gs = g[i]
		}
		if i < len(w) {
			ws = w[i]
		}
		if i < len(names) {
			name = names[i]
		}
		if gs != ws {
			t.Errorf("case %d %s:\n--- got\n%s--- want\n%s", i, name, gs, ws)
		}
	}
}

// TestExceptHookFallback compares sys.__excepthook__, which prints with
// the C fallback when the traceback module cannot be imported, with
// CPython's, on exceptions without tracebacks.
func TestExceptHookFallback(t *testing.T) {
	st := newDisplayTestState(t)
	ts := st.ts
	exc := func(typ Value, args ...Value) Value { return st.call(t, typ, args...) }
	b := func(name string) Value { return st.builtin(t, name) }
	setattr := func(o Value, name string, v Value) {
		if PyObject_SetAttrString(ts, o, name, v) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
	}
	cause := func(e, c Value) Value { setattr(e, "__cause__", c); return e }
	context := func(e, c Value, suppress bool) Value {
		setattr(e, "__context__", c)
		setattr(e, "__suppress_context__", PyBool_FromLong(suppress))
		return e
	}
	newType := func(name string, base Value, attrs map[string]Value) Value {
		d := PyDict_New()
		for k, v := range attrs {
			if PyDict_SetItemString(ts, d, k, v) < 0 {
				t.Fatal(formatExceptionForPanic(ts))
			}
		}
		return st.call(t, typeValue(&PyType_Type), ustr(name), PyTuple_Pack(base), d)
	}
	list := func(items ...Value) Value {
		l := PyList_New(0).value()
		for _, it := range items {
			PyList_Append(ts, l, it)
		}
		return l
	}
	M := newType("MyErr", b("Exception"), map[string]Value{"__module__": ustr("mod")})
	Q := newType("E", b("Exception"), map[string]Value{"__qualname__": ustr("Outer.E"), "__module__": ustr("__main__")})
	// type() takes __module__ from the globals of its caller: the
	// CPython script's are __main__'s.
	E2 := newType("E2", b("Exception"), map[string]Value{"__str__": b("int"), "__module__": ustr("__main__")})
	E3 := newType("E3", b("Exception"), map[string]Value{"__module__": MakeInt(5)})
	cases := []struct {
		py string
		v  func() Value
	}{
		{"ValueError('x')", func() Value { return exc(b("ValueError"), ustr("x")) }},
		{"ValueError()", func() Value { return exc(b("ValueError")) }},
		{"ValueError('')", func() Value { return exc(b("ValueError"), ustr("")) }},
		{"KeyError('k')", func() Value { return exc(b("KeyError"), ustr("k")) }},
		{"cause(ValueError('outer'), KeyError('inner'))", func() Value {
			return cause(exc(b("ValueError"), ustr("outer")), exc(b("KeyError"), ustr("inner")))
		}},
		{"context(ValueError('outer'), TypeError('ctx'))", func() Value {
			return context(exc(b("ValueError"), ustr("outer")), exc(b("TypeError"), ustr("ctx")), false)
		}},
		{"context(ValueError('outer'), TypeError('ctx'), True)", func() Value {
			return context(exc(b("ValueError"), ustr("outer")), exc(b("TypeError"), ustr("ctx")), true)
		}},
		{"cycle()", func() Value {
			a, c := exc(b("ValueError"), ustr("a")), exc(b("TypeError"), ustr("b"))
			setattr(a, "__context__", c)
			setattr(c, "__context__", a)
			return a
		}},
		{"cause(context(ValueError('a'), KeyError('ctx')), TypeError('cause'))", func() Value {
			return cause(context(exc(b("ValueError"), ustr("a")), exc(b("KeyError"), ustr("ctx")), false), exc(b("TypeError"), ustr("cause")))
		}},
		{"context(ValueError('top'), cause(KeyError('mid'), TypeError('bottom')))", func() Value {
			return context(exc(b("ValueError"), ustr("top")), cause(exc(b("KeyError"), ustr("mid")), exc(b("TypeError"), ustr("bottom"))), false)
		}},
		{"noted(ValueError('noted'), 'a note')", func() Value {
			e := exc(b("ValueError"), ustr("noted"))
			mustOK(t, ts, callMethod(ts, e, "add_note", []Value{ustr("a note")}))
			return e
		}},
		{"ExceptionGroup('eg', [ValueError(1), TypeError(2)])", func() Value {
			return exc(b("ExceptionGroup"), ustr("eg"), list(exc(b("ValueError"), MakeInt(1)), exc(b("TypeError"), MakeInt(2))))
		}},
		{"BaseExceptionGroup('beg', [KeyboardInterrupt()])", func() Value {
			return exc(b("BaseExceptionGroup"), ustr("beg"), list(exc(b("KeyboardInterrupt"))))
		}},
		{"SyntaxError('bad', ('f.py', 3, 4, 'x = (', 3, 5))", func() Value {
			return exc(b("SyntaxError"), ustr("bad"), PyTuple_Pack(ustr("f.py"), MakeInt(3), MakeInt(4), ustr("x = ("), MakeInt(3), MakeInt(5)))
		}},
		{"SyntaxError('bad')", func() Value { return exc(b("SyntaxError"), ustr("bad")) }},
		{"SyntaxError('bad', (None, 1, 1, 'x', 1, 2))", func() Value {
			return exc(b("SyntaxError"), ustr("bad"), PyTuple_Pack(Py_None, MakeInt(1), MakeInt(1), ustr("x"), MakeInt(1), MakeInt(2)))
		}},
		{"IndentationError('ind', ('g.py', 2, 1, ' x', 2, 2))", func() Value {
			return exc(b("IndentationError"), ustr("ind"), PyTuple_Pack(ustr("g.py"), MakeInt(2), MakeInt(1), ustr(" x"), MakeInt(2), MakeInt(2)))
		}},
		{"M('m')", func() Value { return exc(M, ustr("m")) }},
		{"M('')", func() Value { return exc(M, ustr("")) }},
		{"Q('q')", func() Value { return exc(Q, ustr("q")) }},
		{"E2('e2')", func() Value { return exc(E2, ustr("e2")) }},
		{"E3('m')", func() Value { return exc(E3, ustr("m")) }},
		{"(int, 5, None)", nil},
		{"SystemExit(3)", func() Value { return exc(b("SystemExit"), MakeInt(3)) }},
		{"UnicodeEncodeError('utf-8', 'a\\udc80', 1, 2, 'surrogates not allowed')", func() Value {
			s := mustOK(t, ts, PyNumber_Add(ts, ustr("a"), st.call(t, b("chr"), MakeInt(0xdc80))))
			return exc(b("UnicodeEncodeError"), ustr("utf-8"), s, MakeInt(1), MakeInt(2), ustr("surrogates not allowed"))
		}},
		{"OSError(2, 'nope', 'f.txt')", func() Value { return exc(b("OSError"), MakeInt(2), ustr("nope"), ustr("f.txt")) }},
		{"KeyboardInterrupt()", func() Value { return exc(b("KeyboardInterrupt")) }},
		{"StopIteration(1, 2)", func() Value { return exc(b("StopIteration"), MakeInt(1), MakeInt(2)) }},
	}

	var src strings.Builder
	src.WriteString(cpythonDisplaySetup + `def show(v):
    if isinstance(v, tuple):
        sys.__excepthook__(*v)
    else:
        sys.__excepthook__(type(v), v, None)
    print('--')
def cause(e, c):
    e.__cause__ = c
    return e
def context(e, c, suppress=False):
    e.__context__ = c
    e.__suppress_context__ = suppress
    return e
def noted(e, *notes):
    for n in notes:
        e.add_note(n)
    return e
def cycle():
    a = ValueError('a'); b = TypeError('b')
    a.__context__ = b; b.__context__ = a
    return a
M = type('MyErr', (Exception,), {'__module__': 'mod'})
Q = type('E', (Exception,), {'__qualname__': 'Outer.E', '__module__': '__main__'})
E2 = type('E2', (Exception,), {'__str__': int})
E3 = type('E3', (Exception,), {'__module__': 5})
`)
	names := make([]string, len(cases))
	for i, c := range cases {
		names[i] = c.py
		src.WriteString("show(" + c.py + ")\n")
	}
	want := runCPython(t, src.String())

	for _, c := range cases {
		var args []Value
		if c.v == nil {
			args = []Value{typeValue(&PyLong_Type), MakeInt(5), Py_None}
		} else {
			v := c.v()
			args = []Value{typeValue(Py_TYPE(v)), v, Py_None}
		}
		mustOK(t, ts, sysCall(ts, "__excepthook__", args))
		st.writeOut(t, "--\n")
	}
	st.flush(t)
	compareSegments(t, names, st.stdout.String(), want)
}

// testFrame returns a frame object of a code object of the function name
// of the file filename, for tracebacks.
func testFrame(ts *ThreadState, filename, name string) *PyFrameObject {
	co := &PyCodeObject{Object: Object{ObType: &PyCode_Type},
		coFilename: internedStr(ts, filename), coName: internedStr(ts, name), coQualname: internedStr(ts, name)}
	f := &_PyInterpreterFrame{fExecutable: valueOf(co)}
	frame := &PyFrameObject{Object: Object{ObType: &PyFrame_Type}, fFrame: f}
	f.frameObj = frame
	return frame
}

// tbEntry is an entry of a traceback: a frame and its line.
type tbEntry struct {
	frame  *PyFrameObject
	lineno int
}

// testTraceback returns a traceback of entries, the outermost first.
func testTraceback(t *testing.T, ts *ThreadState, entries ...tbEntry) Value {
	t.Helper()
	var tb *PyTracebackObject
	for i := len(entries) - 1; i >= 0; i-- {
		tb = asTraceback(mustOK(t, ts, tb_create_raw(ts, tb, entries[i].frame, 0, entries[i].lineno)))
	}
	return valueOf(tb)
}

// displayTracebackModule is the module whose functions raise in
// TestDisplayTraceback: Latin-1, with CRLF line ends, a line indented with
// a tab and trailing spaces, and one with a form feed.
const displayTracebackModule = "# -*- coding: latin-1 -*-\r\n" +
	"def inner():\r\n" +
	"    raise ValueError(\"caf\xe9\")\r\n" +
	"def chain():\r\n" +
	"    try:\r\n" +
	"        inner()\r\n" +
	"    except ValueError as e:\r\n" +
	"        raise KeyError(\"k\") from e\r\n" +
	"def tab():\r\n" +
	"\traise KeyError(\"tab\")  \r\n" +
	"def ff():\r\n" +
	"\f    raise TypeError(\"ff\")\r\n" +
	"def rec(n=6):\r\n" +
	"    if n:\r\n" +
	"        rec(n - 1)\r\n" +
	"    raise RuntimeError(\"bottom\")\r\n"

// TestDisplayTraceback compares the printing of tracebacks, with the
// lines of their source files, with CPython's: the source file found by
// its path and through sys.path, its coding cookie, recursion,
// sys.tracebacklimit, and lines that are not in the file.
func TestDisplayTraceback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mod.py")
	if err := os.WriteFile(path, []byte(displayTracebackModule), 0o644); err != nil {
		t.Fatal(err)
	}
	want := runCPython(t, cpythonDisplaySetup+fmt.Sprintf(`import types
d = %q
path = d + '/mod.py'
sys.path.insert(0, d)
def show(e):
    sys.__excepthook__(type(e), e, e.__traceback__)
    print('--')
def run(f):
    try:
        f()
    except BaseException as e:
        e.__traceback__ = e.__traceback__.tb_next
        return e
for fn in (path, 'mod.py'):
    ns = {}
    exec(compile(open(path, 'rb').read(), fn, 'exec'), ns)
    for name in ('chain', 'tab', 'ff', 'rec'):
        show(run(ns[name]))
    e = run(ns['rec'])
    for limit in (2, 0, -5, 'x'):
        sys.tracebacklimit = limit
        show(e)
    del sys.tracebacklimit
    frame = run(ns['tab']).__traceback__.tb_frame
    for lineno in (999, 0):
        x = OSError(2, 'nope')
        sys.__excepthook__(OSError, x, types.TracebackType(None, frame, 0, lineno))
        print('--')
`, dir))

	st := newDisplayTestState(t)
	ts := st.ts
	b := func(name string) Value { return st.builtin(t, name) }
	exc := func(typ string, args ...Value) Value { return st.call(t, b(typ), args...) }
	show := func(e Value) {
		mustOK(t, ts, sysCall(ts, "__excepthook__", []Value{typeValue(Py_TYPE(e)), e, PyException_GetTraceback(e)}))
		st.writeOut(t, "--\n")
	}
	withTB := func(e Value, entries ...tbEntry) Value {
		if PyException_SetTraceback(ts, e, testTraceback(t, ts, entries...)) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		return e
	}
	syspath := PyList_New(0).value()
	PyList_Append(ts, syspath, ustr(dir))
	if PySys_SetObject(ts, "path", syspath) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	var names []string
	for _, fn := range []string{path, "mod.py"} {
		frame := func(name string) *PyFrameObject { return testFrame(ts, fn, name) }
		chainF, innerF, tabF, ffF, recF := frame("chain"), frame("inner"), frame("tab"), frame("ff"), frame("rec")

		v := withTB(exc("ValueError", ustr("café")), tbEntry{chainF, 6}, tbEntry{innerF, 3})
		k := withTB(exc("KeyError", ustr("k")), tbEntry{chainF, 8})
		if PyObject_SetAttrString(ts, k, "__context__", v) < 0 || PyObject_SetAttrString(ts, k, "__cause__", v) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		show(k)
		show(withTB(exc("KeyError", ustr("tab")), tbEntry{tabF, 10}))
		show(withTB(exc("TypeError", ustr("ff")), tbEntry{ffF, 12}))
		recTB := []tbEntry{{recF, 15}, {recF, 15}, {recF, 15}, {recF, 15}, {recF, 15}, {recF, 15}, {recF, 16}}
		e := withTB(exc("RuntimeError", ustr("bottom")), recTB...)
		show(e)
		names = append(names, fn+" chain", fn+" tab", fn+" ff", fn+" rec")
		for _, limit := range []Value{MakeInt(2), MakeInt(0), MakeInt(-5), ustr("x")} {
			if PySys_SetObject(ts, "tracebacklimit", limit) < 0 {
				t.Fatal(formatExceptionForPanic(ts))
			}
			show(e)
			names = append(names, fn+" tracebacklimit="+reprOf(t, ts, limit))
		}
		if PySys_SetObject(ts, "tracebacklimit", NULL) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		for _, lineno := range []int{999, 0} {
			x := exc("OSError", MakeInt(2), ustr("nope"))
			tb := testTraceback(t, ts, tbEntry{tabF, lineno})
			mustOK(t, ts, sysCall(ts, "__excepthook__", []Value{b("OSError"), x, tb}))
			st.writeOut(t, "--\n")
			names = append(names, fmt.Sprintf("%s line %d", fn, lineno))
		}
	}
	st.flush(t)
	compareSegments(t, names, st.stdout.String(), want)
}

// TestSystemExitStatus compares the exit status and the output of a
// SystemExit with CPython's (_Py_HandleSystemExitAndKeyboardInterrupt).
func TestSystemExitStatus(t *testing.T) {
	st := newSysTestState(t)
	ts := st.ts
	exit := func(args ...Value) func() Value {
		return func() Value { return st.call(t, st.builtin(t, "SystemExit"), args...) }
	}
	cases := []struct {
		py  string
		exc func() Value
	}{
		{"SystemExit(3)", exit(MakeInt(3))},
		{"SystemExit()", exit()},
		{"SystemExit(None)", exit(Py_None)},
		{"SystemExit('bye')", exit(ustr("bye"))},
		{"SystemExit(1, 2)", exit(MakeInt(1), MakeInt(2))},
		{"SystemExit(2**40)", exit(PyLong_FromBig(new(big.Int).Lsh(big.NewInt(1), 40)))},
		{"SystemExit(2**64)", exit(PyLong_FromBig(new(big.Int).Lsh(big.NewInt(1), 64)))},
		{"SystemExit(-1)", exit(MakeInt(-1))},
		{"SystemExit(256)", exit(MakeInt(256))},
		{"SystemExit(True)", exit(Py_True)},
		{"SystemExit(3.5)", exit(MakeFloat(3.5))},
		{"SystemExit('caf\\xe9')", exit(ustr("café"))},
	}
	for _, c := range cases {
		_, wantErr, wantStatus := runCPythonFull(t, "raise "+c.py)
		st.stderr.Reset()
		PyErr_SetRaisedException(ts, c.exc())
		var code int
		if r := _Py_HandleSystemExitAndKeyboardInterrupt(ts, &code); r != 1 {
			t.Errorf("%s: _Py_HandleSystemExitAndKeyboardInterrupt returned %d", c.py, r)
		}
		if PyErr_Occurred(ts) != nil {
			t.Errorf("%s: exception left set: %s", c.py, formatExceptionForPanic(ts))
			PyErr_Clear(ts)
		}
		st.flush(t)
		if code&0xff != wantStatus {
			t.Errorf("%s: exit code %d (status %d), want status %d", c.py, code, code&0xff, wantStatus)
		}
		if got := st.stderr.String(); got != wantErr {
			t.Errorf("%s: stderr %q, want %q", c.py, got, wantErr)
		}
	}

	// A KeyboardInterrupt is left for the caller and recorded in the run.
	PyErr_SetRaisedException(ts, st.call(t, st.builtin(t, "KeyboardInterrupt")))
	var code int
	if r := _Py_HandleSystemExitAndKeyboardInterrupt(ts, &code); r != 0 {
		t.Errorf("KeyboardInterrupt: returned %d, want 0", r)
	}
	if !PyErr_ExceptionMatches(ts, PyExc_KeyboardInterrupt) {
		t.Errorf("KeyboardInterrupt: the exception is not left set")
	}
	PyErr_Clear(ts)
	if ts.interp.config.runtime.unhandledKeyboardInterrupt.Load() != 1 {
		t.Errorf("KeyboardInterrupt: unhandledKeyboardInterrupt not set")
	}

	// With -i, a SystemExit does not end the run.
	_Py_GetConfig(ts).Inspect = 1
	PyErr_SetRaisedException(ts, exit(MakeInt(3))())
	if r := _Py_HandleSystemExitAndKeyboardInterrupt(ts, &code); r != 0 {
		t.Errorf("SystemExit with -i: returned %d, want 0", r)
	}
	if !PyErr_ExceptionMatches(ts, PyExc_SystemExit) {
		t.Errorf("SystemExit with -i: the exception is not left set")
	}
	PyErr_Clear(ts)
	_Py_GetConfig(ts).Inspect = 0
}

// TestPyErrPrint compares PyErr_Print with CPython's printing of an
// exception that ends a program: with the default sys.excepthook, one
// that fails, none, and a sys.stderr of None.
func TestPyErrPrint(t *testing.T) {
	// The exception goes to sys.excepthook, and to sys.last_exc and the
	// legacy sys.last_type, sys.last_value and sys.last_traceback.
	st := newDisplayTestState(t)
	ts := st.ts
	e := st.call(t, st.builtin(t, "ValueError"), ustr("x"))
	PyErr_SetRaisedException(ts, e)
	PyErr_Print(ts)
	if PyErr_Occurred(ts) != nil {
		t.Errorf("PyErr_Print left an exception set: %s", formatExceptionForPanic(ts))
		PyErr_Clear(ts)
	}
	st.flush(t)
	if got, want := st.stdout.String(), "ValueError: x\n"; got != want {
		t.Errorf("PyErr_Print printed %q, want %q", got, want)
	}
	for name, want := range map[string]Value{"last_exc": e, "last_value": e, "last_type": st.builtin(t, "ValueError"), "last_traceback": Py_None} {
		if got := sysAttr(t, ts, name); !Is(got, want) {
			t.Errorf("sys.%s is %s, want %s", name, reprOf(t, ts, got), reprOf(t, ts, want))
		}
	}

	// The program `import sys; sys.modules['traceback'] = None; <setup>;
	// raise ValueError('x')`, whose traceback is one entry of <string>.
	for _, c := range []struct {
		setup string
		apply func(ts *ThreadState) int
	}{
		{"sys.excepthook = int", func(ts *ThreadState) int {
			return PySys_SetObject(ts, "excepthook", typeValue(&PyLong_Type))
		}},
		{"del sys.excepthook", func(ts *ThreadState) int { return PySys_SetObject(ts, "excepthook", NULL) }},
		{"sys.stderr = None", func(ts *ThreadState) int { return PySys_SetObject(ts, "stderr", Py_None) }},
	} {
		_, wantErr, _ := runCPythonFull(t, "import sys; sys.modules['traceback'] = None; "+c.setup+"; raise ValueError('x')")
		st := newSysTestState(t)
		ts := st.ts
		if PyObject_SetItem(ts, sysAttr(t, ts, "modules"), ustr("traceback"), Py_None) < 0 || c.apply(ts) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		e := st.call(t, st.builtin(t, "ValueError"), ustr("x"))
		if PyException_SetTraceback(ts, e, testTraceback(t, ts, tbEntry{testFrame(ts, "<string>", "<module>"), 1})) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		PyErr_SetRaisedException(ts, e)
		PyErr_Print(ts)
		if PyErr_Occurred(ts) != nil {
			t.Errorf("%s: PyErr_Print left an exception set: %s", c.setup, formatExceptionForPanic(ts))
			PyErr_Clear(ts)
		}
		st.flush(t)
		if got := st.stderr.String(); got != wantErr {
			t.Errorf("%s:\n--- got\n%s--- want\n%s", c.setup, got, wantErr)
		}
	}

	// Without sys.stderr, PyErr_Display dumps the exception to C's stderr.
	st = newDisplayTestState(t)
	ts = st.ts
	if PySys_SetObject(ts, "stderr", NULL) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	PyErr_Display(ts, NULL, st.call(t, st.builtin(t, "ValueError"), ustr("x")), NULL)
	if got := st.cStderr.String(); !strings.HasPrefix(got, "object address  : 0x") ||
		!strings.Contains(got, "object type name: ValueError\nobject repr     : ValueError('x')\nlost sys.stderr\n") {
		t.Errorf("PyErr_Display without sys.stderr wrote %q", got)
	}
}

// TestUnraisableHook compares sys.__unraisablehook__ and
// format_unraisable with CPython's, both printing with the C fallback, as
// CPython 3.15 prints an unraisable exception with the traceback module
// when it can.
func TestUnraisableHook(t *testing.T) {
	want := runCPython(t, cpythonDisplaySetup+`got = []
sys.unraisablehook = got.append
class C:
    def __del__(self): raise ValueError('x')
C()
T = type(got[0])
print(repr(T), T.__name__, T.__module__, T.n_fields, sorted(T.__dict__))
print(repr(T.__doc__))
sys.unraisablehook = sys.__unraisablehook__
for args in [(ValueError, ValueError('v'), None, 'Custom message', 'obj'), (ValueError, ValueError('v'), None, None, 'obj'), (ValueError, ValueError('v'), None, 'Msg', None), (ValueError, None, None, None, None), (KeyError, KeyError('k'), None, None, None)]:
    print(repr(sys.__unraisablehook__(T(args))))
    print('--')
try:
    sys.__unraisablehook__(T((None,)*5))
except BaseException as e:
    print(type(e).__name__, e.args)
sys.unraisablehook = int
C()
print('--')
`)
	st := newDisplayTestState(t)
	ts := st.ts
	T := typeValue(&UnraisableHookArgsType)
	b := func(name string) Value { return st.builtin(t, name) }
	str := func(v Value) string { return asStr(mustOK(t, ts, PyObject_Str(ts, v))).goString() }
	st.writeOut(t, fmt.Sprintf("%s %s %s %s %s\n", reprOf(t, ts, T), str(attrOf(ts, T, "__name__")),
		str(attrOf(ts, T, "__module__")), str(attrOf(ts, T, "n_fields")),
		reprOf(t, ts, st.call(t, b("sorted"), mustOK(t, ts, attrOf(ts, T, "__dict__"))))))
	st.writeOut(t, reprOf(t, ts, attrOf(ts, T, "__doc__"))+"\n")
	ve := func(s string) Value { return st.call(t, b("ValueError"), ustr(s)) }
	for _, args := range [][]Value{
		{b("ValueError"), ve("v"), Py_None, ustr("Custom message"), ustr("obj")},
		{b("ValueError"), ve("v"), Py_None, Py_None, ustr("obj")},
		{b("ValueError"), ve("v"), Py_None, ustr("Msg"), Py_None},
		{b("ValueError"), Py_None, Py_None, Py_None, Py_None},
		{b("KeyError"), st.call(t, b("KeyError"), ustr("k")), Py_None, Py_None, Py_None},
	} {
		hookArgs := st.call(t, T, _PyTuple_FromArray(args).value())
		r := sysCall(ts, "__unraisablehook__", []Value{hookArgs})
		st.writeOut(t, resultLine(t, ts, r)+"\n--\n")
	}
	none := st.call(t, T, PyTuple_Pack(Py_None, Py_None, Py_None, Py_None, Py_None))
	r := sysCall(ts, "__unraisablehook__", []Value{none})
	if r.IsNULL() && PyErr_Occurred(ts) == nil {
		t.Errorf("sys.__unraisablehook__ returned NULL without an exception")
		st.writeOut(t, "<NULL without an exception>\n")
	} else {
		st.writeOut(t, resultLine(t, ts, r)+"\n")
	}
	// A hook that fails is reported with the default hook.
	if PySys_SetObject(ts, "unraisablehook", typeValue(&PyLong_Type)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	PyErr_SetRaisedException(ts, ve("x"))
	format_unraisable(ts, ustr("obj"), "Exception ignored while calling deallocator %R", ustr("obj"))
	if PyErr_Occurred(ts) != nil {
		t.Errorf("format_unraisable left an exception set: %s", formatExceptionForPanic(ts))
		PyErr_Clear(ts)
	}
	st.writeOut(t, "--\n")
	st.flush(t)
	if got := st.stdout.String(); got != want {
		t.Errorf("unraisable output differs:\n%s", lineDiff(got, want))
	}

	// format_unraisable passes the hook the exception, the message and
	// the object.
	var seen Value
	capture := PyCFunction_NewEx(&PyMethodDef{
		MlName: "capture",
		MlMeth: methO(func(ts *ThreadState, self, arg Value) Value {
			seen = arg
			return Py_None
		}),
		MlFlags: METH_O,
	}, NULL, NULL)
	if PySys_SetObject(ts, "unraisablehook", capture) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	x := ve("boom")
	PyErr_SetRaisedException(ts, x)
	format_unraisable(ts, ustr("the object"), "Exception ignored in %s", "a test")
	if seen.IsNULL() || !Py_IS_TYPE(seen, &UnraisableHookArgsType) {
		t.Fatalf("the hook was not called with UnraisableHookArgs")
	}
	if got, want := reprOf(t, ts, seen), "UnraisableHookArgs(exc_type=<class 'ValueError'>, exc_value=ValueError('boom'), exc_traceback=None, err_msg='Exception ignored in a test', object='the object')"; got != want {
		t.Errorf("hook args:\n got  %s\n want %s", got, want)
	}
	if !Is(PyStructSequence_GET_ITEM(seen, 1), x) {
		t.Errorf("exc_value is not the exception raised")
	}

	// Without sys.unraisablehook, the default hook writes to sys.stderr.
	if PySys_SetObject(ts, "unraisablehook", NULL) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	st.stdout.Reset()
	PyErr_SetRaisedException(ts, ve("gone"))
	format_unraisable(ts, ustr("obj"), "")
	st.flush(t)
	if got, want := st.stdout.String(), "Exception ignored in: 'obj'\nValueError: gone\n"; got != want {
		t.Errorf("default unraisable hook wrote %q, want %q", got, want)
	}
}

// TestUncaughtExceptions runs programs whose exceptions nothing catches,
// with orochi and with CPython, which print them with the C fallback (the
// programs set sys.modules['traceback'] to None): PyErr_Print through the
// start-up, and the exit status of SystemExit.
func TestUncaughtExceptions(t *testing.T) {
	for _, c := range []struct{ name, src string }{
		{"value_error", "raise ValueError('x')"},
		{"chained", `
def f():
    raise KeyError('k')
def g():
    try:
        f()
    except KeyError as e:
        raise TypeError('t') from e
try:
    g()
except TypeError:
    raise RuntimeError('during handling')
`},
		{"recursion", `
def f(n):
    if n == 0:
        raise ValueError('bottom')
    f(n - 1)
f(10)
`},
		{"group", "raise ExceptionGroup('eg', [ValueError(1), TypeError(2)])"},
		{"note", "e = ValueError('x')\ne.add_note('a note')\nraise e"},
		{"syntax_error_object", "raise SyntaxError('bad', ('f.py', 3, 4, 'x = (', 3, 5))"},
		{"tracebacklimit", "sys.tracebacklimit = 1\ndef f():\n    raise ValueError('x')\nf()"},
		{"exit_int", "sys.exit(3)"},
		{"exit_str", "sys.exit('bye')"},
		{"exit_none", "sys.exit()"},
		{"exit_overflow", "raise SystemExit(2**64)"},
		{"exit_tuple", "raise SystemExit(1, 2)"},
		{"excepthook_fails", "sys.excepthook = int\nraise ValueError('x')"},
		{"excepthook_missing", "del sys.excepthook\nraise ValueError('x')"},
		{"stderr_none", "sys.stderr = None\nraise ValueError('x')"},
		{"custom_excepthook", "sys.excepthook = lambda t, v, tb: print('hook:', t.__name__, v)\nraise ValueError('x')"},
		{"last_exc", "def hook(t, v, tb):\n    print(sys.last_exc is v, sys.last_type is t, sys.last_traceback is tb)\nsys.excepthook = hook\nraise ValueError('x')"},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := "import sys; sys.modules['traceback'] = None\n" + c.src
			wantOut, wantErr, wantStatus := runCPythonFull(t, src)
			gotOut, gotErr, gotStatus := runOrochi(src)
			// Py_BytesMain returns the status that C's main returns,
			// which exit() truncates to 8 bits: SystemExit(2**64) is -1,
			// the process's status 255.
			if runtime.GOOS != "windows" {
				gotStatus &= 0xff
			}
			if gotStatus != wantStatus {
				t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
			}
			if gotOut != wantOut {
				t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
			}
			if gotErr != wantErr {
				t.Errorf("stderr differs:\n--- got\n%s--- want\n%s", gotErr, wantErr)
			}
		})
	}
}

// TestUncaughtExceptionSourceLines runs a program file whose exception
// nothing catches with orochi and with CPython, which print its
// traceback with the lines of the file.
func TestUncaughtExceptionSourceLines(t *testing.T) {
	file := filepath.Join(t.TempDir(), "prog.py")
	src := "# -*- coding: latin-1 -*-\n" +
		"import sys; sys.modules['traceback'] = None\n" +
		"def inner(n):\n" +
		"\tif n == 0:\n" +
		"\t\traise ValueError(\"caf\xe9\")   \n" +
		"\tinner(n - 1)\n" +
		"def outer():\n" +
		"    try:\n" +
		"        inner(5)\n" +
		"    except ValueError as e:\n" +
		"\f        raise KeyError('k') from e\n" +
		"outer()\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	wantOut, wantErr, wantStatus := runProgramCPython(t, cpython(t), file)
	gotOut, gotErr, gotStatus := runProgramOrochi(file)
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n--- got\n%s--- want\n%s", gotErr, wantErr)
	}
}
