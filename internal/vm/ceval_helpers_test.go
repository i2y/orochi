package vm

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The differential tests of ceval_helpers.go and intrinsics.go run Python
// code in CPython 3.14 (runCPython) that reaches each helper through the
// statement or call that uses it, and call the helper itself in orochi on
// the same values, comparing the lines both print.

// cevalCase is one line of a differential test: py is a Python expression
// whose str r() prints in CPython (or the type and message of the exception
// it raises), and fn computes the same line in orochi.
type cevalCase struct {
	py string
	fn func() string
}

// cevalPrelude defines r(), which prints the outcome of a case.
const cevalPrelude = `def r(f):
    try:
        print(f())
    except BaseException as e:
        print(f"{type(e).__name__}: {e}")
`

// cevalDiff runs the statements src and then the cases in CPython, and
// compares each line it prints with the outcome of the case in orochi.
func cevalDiff(t *testing.T, src string, cases []cevalCase) {
	t.Helper()
	var b strings.Builder
	b.WriteString(cevalPrelude)
	b.WriteString(src)
	for _, c := range cases {
		fmt.Fprintf(&b, "r(lambda: %s)\n", c.py)
	}
	out := runCPython(t, b.String())
	want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), out)
	}
	for i, c := range cases {
		if got := c.fn(); got != want[i] {
			t.Errorf("%s\n got: %s\nwant: %s", c.py, got, want[i])
		}
	}
}

// cevalDiff315 is cevalDiff whose cases run in CPython 3.15: the error
// messages of unpacking calls in it, which 3.15 changed deliberately.
func cevalDiff315(t *testing.T, src string, cases []cevalCase) {
	t.Helper()
	var b strings.Builder
	b.WriteString(cevalPrelude)
	b.WriteString(src)
	for _, c := range cases {
		fmt.Fprintf(&b, "r(lambda: %s)\n", c.py)
	}
	out := runCPython315(t, b.String())
	want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), out)
	}
	for i, c := range cases {
		if got := c.fn(); got != want[i] {
			t.Errorf("%s\n got: %s\nwant: %s", c.py, got, want[i])
		}
	}
}

// raisedOutcome is what r() prints for the exception being raised: the
// name of its type and its message.
func raisedOutcome(t *testing.T, ts *ThreadState) string {
	t.Helper()
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		t.Fatal("no exception set")
	}
	name := mustOK(t, ts, PyObject_GetAttrString(ts, typeValue(Py_TYPE(exc)), "__name__"))
	msg := mustOK(t, ts, PyObject_Str(ts, exc))
	return asStr(name).goString() + ": " + asStr(msg).goString()
}

// valueOutcome is the repr of v, or the exception when v is NULL.
func valueOutcome(t *testing.T, ts *ThreadState, v Value) string {
	t.Helper()
	if v.IsNULL() {
		return raisedOutcome(t, ts)
	}
	if PyErr_Occurred(ts) != nil {
		t.Fatalf("a result with an exception set: %s", formatExceptionForPanic(ts))
	}
	return reprOf(t, ts, v)
}

// matchOutcome is what the match cases print: "no match" for NULL without
// an exception (and for None, MATCH_KEYS's no match), the exception, or
// the repr of v.
func matchOutcome(t *testing.T, ts *ThreadState, v Value) string {
	t.Helper()
	if (v.IsNULL() && PyErr_Occurred(ts) == nil) || Is(v, Py_None) {
		return "no match"
	}
	return valueOutcome(t, ts, v)
}

// testInts returns the ints xs.
func testInts(xs ...int64) []Value {
	vs := make([]Value, len(xs))
	for i, x := range xs {
		vs[i] = MakeInt(x)
	}
	return vs
}

// testStrs returns the tuple of the interned strs names.
func testStrs(ts *ThreadState, names ...string) Value {
	vs := make([]Value, len(names))
	for i, n := range names {
		vs[i] = internedValue(ts, n)
	}
	return _PyTuple_FromArray(vs).value()
}

// testFunc returns a function name whose code has the parameters of
// def name(posonly..., /, params..., *varargs, kwonly..., **varkw) (an
// empty varargs or varkw: none), with the defaults and keyword-only
// defaults given, as a def makes them.
func testFunc(ts *ThreadState, name string, posonly, params, kwonly []string, varargs, varkw string,
	defaults []Value, kwdefaults map[string]Value) *PyFunctionObject {
	var names []Value
	for _, group := range [][]string{posonly, params, kwonly} {
		for _, n := range group {
			names = append(names, internedValue(ts, n))
		}
	}
	flags := CO_OPTIMIZED | CO_NEWLOCALS
	if varargs != "" {
		names = append(names, internedValue(ts, varargs))
		flags |= CO_VARARGS
	}
	if varkw != "" {
		names = append(names, internedValue(ts, varkw))
		flags |= CO_VARKEYWORDS
	}
	co := &PyCodeObject{
		Object:            Object{ObType: &PyCode_Type},
		coFlags:           flags,
		coArgcount:        len(posonly) + len(params),
		coPosonlyargcount: len(posonly),
		coKwonlyargcount:  len(kwonly),
		coNlocalsplus:     len(names),
		coNlocals:         len(names),
		coLocalsplusnames: _PyTuple_FromArray(names),
		coLocalspluskinds: make([]byte, len(names)),
		coName:            internedStr(ts, name),
		coQualname:        internedStr(ts, name),
	}
	fn := &PyFunctionObject{Object: Object{ObType: &PyFunction_Type}, funcCode: co,
		funcName: internedValue(ts, name), funcQualname: internedValue(ts, name)}
	if defaults != nil {
		fn.funcDefaults = _PyTuple_FromArray(defaults)
	}
	if kwdefaults != nil {
		d := newDict()
		for k, v := range kwdefaults {
			PyDict_SetItem(ts, d.value(), internedValue(ts, k), v)
		}
		fn.funcKwdefaults = d
	}
	return fn
}

// bindOutcome binds args (the positional arguments, then the values of the
// keyword arguments kwnames) to the parameters of fn with
// initialize_locals, and returns the repr of the tuple of its localsplus,
// or the exception.
func bindOutcome(t *testing.T, ts *ThreadState, fn *PyFunctionObject, args []Value, kwnames ...string) string {
	t.Helper()
	localsplus := make([]Value, fn.funcCode.coNlocalsplus)
	var kw *TupleObject
	if len(kwnames) > 0 {
		kw = asTuple(testStrs(ts, kwnames...))
	}
	if initialize_locals(ts, fn, localsplus, args, len(args)-len(kwnames), kw) != 0 {
		return raisedOutcome(t, ts)
	}
	if PyErr_Occurred(ts) != nil {
		t.Fatalf("bound with an exception set: %s", formatExceptionForPanic(ts))
	}
	return reprOf(t, ts, _PyTuple_FromArray(localsplus).value())
}

func TestInitializeLocals(t *testing.T) {
	ts := newTestThreadState(t)
	i := testInts
	f := testFunc(ts, "f", nil, []string{"a", "b"}, []string{"c", "d"}, "args", "kw",
		i(2), map[string]Value{"d": MakeInt(4)})
	g := testFunc(ts, "g", nil, []string{"a", "b"}, []string{"c", "d"}, "", "",
		i(1), map[string]Value{"d": MakeInt(2)})
	h := testFunc(ts, "h", []string{"a", "b"}, []string{"c"}, nil, "", "", nil, nil)
	m := testFunc(ts, "m", nil, []string{"a", "b", "c", "d"}, nil, "", "", nil, nil)
	n := testFunc(ts, "n", nil, []string{"x"}, nil, "", "", nil, nil)
	p := testFunc(ts, "p", nil, nil, nil, "", "", nil, nil)
	k := testFunc(ts, "k", nil, nil, nil, "args", "kw", nil, nil)
	q := testFunc(ts, "q", []string{"a"}, []string{"b"}, nil, "", "kw", nil, nil)
	src := `def f(a, b=2, *args, c, d=4, **kw): return (a, b, c, d, args, kw)
def g(a, b=1, *, c, d=2): return (a, b, c, d)
def h(a, b, /, c): return (a, b, c)
def m(a, b, c, d): return (a, b, c, d)
def n(x): return (x,)
def p(): return ()
def k(*args, **kw): return (args, kw)
def q(a, /, b, **kw): return (a, b, kw)
`
	b := func(fn *PyFunctionObject, args []Value, kwnames ...string) func() string {
		return func() string { return bindOutcome(t, ts, fn, args, kwnames...) }
	}
	cevalDiff(t, src, []cevalCase{
		{"repr(f(1, c=3))", b(f, i(1, 3), "c")},
		{"repr(f(1, 2, 3, 4, c=5, e=6))", b(f, i(1, 2, 3, 4, 5, 6), "c", "e")},
		{"repr(f(1))", b(f, i(1))},
		{"repr(f(c=1))", b(f, i(1), "c")},
		{"repr(f(1, a=2, c=3))", b(f, i(1, 2, 3), "a", "c")},
		{"repr(g(1, c=3))", b(g, i(1, 3), "c")},
		{"repr(g(1))", b(g, i(1))},
		{"repr(g())", b(g, nil)},
		{"repr(g(1, 2, 3))", b(g, i(1, 2, 3))},
		{"repr(g(1, 2, 3, c=4))", b(g, i(1, 2, 3, 4), "c")},
		{"repr(g(1, cc=3))", b(g, i(1, 3), "cc")},
		{"repr(g(1, zzzz=3))", b(g, i(1, 3), "zzzz")},
		{"repr(g(1, c=3, d=4, b=5))", b(g, i(1, 3, 4, 5), "c", "d", "b")},
		{"repr(h(1, 2, 3))", b(h, i(1, 2, 3))},
		{"repr(h(a=1, b=2, c=3))", b(h, i(1, 2, 3), "a", "b", "c")},
		{"repr(h(1, 2, c=3))", b(h, i(1, 2, 3), "c")},
		{"repr(h(1, b=2, c=3))", b(h, i(1, 2, 3), "b", "c")},
		{"repr(m())", b(m, nil)},
		{"repr(m(1, 2))", b(m, i(1, 2))},
		{"repr(m(1, 2, 3))", b(m, i(1, 2, 3))},
		{"repr(m(1, d=4))", b(m, i(1, 4), "d")},
		{"repr(n(1, 2))", b(n, i(1, 2))},
		{"repr(n(x=1))", b(n, i(1), "x")},
		{"repr(p(1))", b(p, i(1))},
		{"repr(p(a=1))", b(p, i(1), "a")},
		{"repr(k(1, 2, x=3))", b(k, i(1, 2, 3), "x")},
		{"repr(k())", b(k, nil)},
		{"repr(q(1, a=2, b=3))", b(q, i(1, 2, 3), "a", "b")},
	})
}

// newTestClass returns type(name, (), attrs).
func newTestClass(t *testing.T, ts *ThreadState, name string, attrs map[string]Value) Value {
	t.Helper()
	d := newDict()
	for k, v := range attrs {
		PyDict_SetItem(ts, d.value(), internedValue(ts, k), v)
	}
	args := asTuple(PyTuple_Pack(PyUnicode_FromString(name), PyTuple_New(0).value(), d.value()))
	return mustOK(t, ts, PyObject_Call(ts, typeValue(&PyType_Type), args, nil))
}

// newTestInstance returns cls() with the attributes attrs.
func newTestInstance(t *testing.T, ts *ThreadState, cls Value, attrs map[string]Value) Value {
	t.Helper()
	obj := mustOK(t, ts, _PyObject_CallNoArgs(ts, cls))
	for k, v := range attrs {
		if PyObject_SetAttrString(ts, obj, k, v) < 0 {
			t.Fatalf("setattr: %s", formatExceptionForPanic(ts))
		}
	}
	return obj
}

func TestMatchClass(t *testing.T) {
	ts := newTestThreadState(t)
	C := newTestClass(t, ts, "C", map[string]Value{"__match_args__": testStrs(ts, "x", "y")})
	c := newTestInstance(t, ts, C, map[string]Value{"x": MakeInt(1), "y": MakeInt(2)})
	D := newTestClass(t, ts, "D", map[string]Value{"__match_args__": listFromSlice([]Value{latin1['x'].value()}).value()})
	E := newTestClass(t, ts, "E", map[string]Value{"__match_args__": PyTuple_Pack(MakeInt(1))})
	intType := typeValue(&PyLong_Type)
	src := `class C:
    __match_args__ = ('x', 'y')
c = C(); c.x = 1; c.y = 2
D = type('D', (), {'__match_args__': ['x']})
E = type('E', (), {'__match_args__': (1,)})
X = 5
def mc1():
    match c:
        case C(a, b): return repr((a, b))
    return "no match"
def mc2():
    match c:
        case C(a, b, z): return repr((a, b, z))
    return "no match"
def mc3():
    match c:
        case C(a, x=b): return repr((a, b))
    return "no match"
def mc4():
    match c:
        case C(z=a): return repr((a,))
    return "no match"
def mc5():
    match c:
        case C(y=a, x=b): return repr((a, b))
    return "no match"
def mc6():
    match 5:
        case int(a): return repr((a,))
    return "no match"
def mc7():
    match 5:
        case int(a, b): return repr((a, b))
    return "no match"
def mc8():
    match 5:
        case X(): return repr(())
    return "no match"
def mc9():
    match D():
        case D(a): return repr((a,))
    return "no match"
def mc10():
    match E():
        case E(a): return repr((a,))
    return "no match"
def mc11():
    match 5:
        case C(): return repr(())
    return "no match"
def mc12():
    match c:
        case C(): return repr(())
    return "no match"
`
	mc := func(subject, typ Value, nargs int, kwargs ...string) func() string {
		return func() string {
			return matchOutcome(t, ts, _PyEval_MatchClass(ts, subject, typ, nargs, testStrs(ts, kwargs...)))
		}
	}
	cevalDiff(t, src, []cevalCase{
		{"mc1()", mc(c, C, 2)},
		{"mc2()", mc(c, C, 3)},
		{"mc3()", mc(c, C, 1, "x")},
		{"mc4()", mc(c, C, 0, "z")},
		{"mc5()", mc(c, C, 0, "y", "x")},
		{"mc6()", mc(MakeInt(5), intType, 1)},
		{"mc7()", mc(MakeInt(5), intType, 2)},
		{"mc8()", mc(MakeInt(5), MakeInt(5), 0)},
		{"mc9()", mc(newTestInstance(t, ts, D, nil), D, 1)},
		{"mc10()", mc(newTestInstance(t, ts, E, nil), E, 1)},
		{"mc11()", mc(MakeInt(5), C, 0)},
		{"mc12()", mc(c, C, 0)},
	})
}

func TestMatchKeys(t *testing.T) {
	ts := newTestThreadState(t)
	d := newDict().value()
	PyDict_SetItem(ts, d, latin1['a'].value(), MakeInt(1))
	PyDict_SetItem(ts, d, latin1['b'].value(), MakeInt(2))
	src := `d = {'a': 1, 'b': 2}
class K:
    A = 'a'
    B = 'a'
    L = []
def mk1():
    match d:
        case {'a': x, 'b': y}: return repr((x, y))
    return "no match"
def mk2():
    match d:
        case {'a': x, 'c': y}: return repr((x, y))
    return "no match"
def mk3():
    match d:
        case {K.A: x, K.B: y}: return repr((x, y))
    return "no match"
def mk4():
    match d:
        case {K.L: x, 'b': y}: return repr((x, y))
    return "no match"
def mk5():
    match d:
        case {'b': y}: return repr((y,))
    return "no match"
`
	mk := func(keys ...Value) func() string {
		return func() string {
			return matchOutcome(t, ts, _PyEval_MatchKeys(ts, d, _PyTuple_FromArray(keys).value()))
		}
	}
	a, b, c := latin1['a'].value(), latin1['b'].value(), latin1['c'].value()
	cevalDiff(t, src, []cevalCase{
		{"mk1()", mk(a, b)},
		{"mk2()", mk(a, c)},
		{"mk3()", mk(a, a)},
		{"mk4()", mk(PyList_New(0).value(), b)},
		{"mk5()", mk(b)},
	})
	if got := reprOf(t, ts, _PyEval_MatchKeys(ts, d, PyTuple_New(0).value())); got != "()" {
		t.Errorf("_PyEval_MatchKeys with no keys: got %s, want ()", got)
	}
}

func TestUnpackIterable(t *testing.T) {
	ts := newTestThreadState(t)
	src := `def u1():
    a, b = [1, 2, 3]
    return repr([a, b])
def u2():
    a, b = (1,)
    return repr([a, b])
def u3():
    a, b = {'x': 1, 'y': 2, 'z': 3}
    return repr([a, b])
def u4():
    a, b = 'abc'
    return repr([a, b])
def u5():
    a, b = 5
    return repr([a, b])
def u6():
    a, *b, c, d = [1, 2, 3, 4, 5]
    return repr([a, b, c, d])
def u7():
    a, *b, c, d = [1]
    return repr([a, b, c, d])
def u8():
    a, b, *c, d = [1, 2]
    return repr([a, b, c, d])
def u9():
    a, b = 'ab'
    return repr([a, b])
def u10():
    *a, = (1, 2)
    return repr([a])
def u11():
    a, b = {'x': 1, 'y': 2}
    return repr([a, b])
def u12():
    a, b, c = iter([1, 2])
    return repr([a, b, c])
`
	list := func(items ...Value) Value { return listFromSlice(items).value() }
	dict := func(keys ...string) Value {
		d := newDict().value()
		for i, k := range keys {
			PyDict_SetItem(ts, d, internedValue(ts, k), MakeInt(int64(i+1)))
		}
		return d
	}
	u := func(v Value, before, after int) func() string {
		return func() string {
			n := before
			if after >= 0 {
				n += 1 + after
			}
			out := make([]Value, n)
			if _PyEval_UnpackIterable(ts, v, before, after, out) == 0 {
				if slices.ContainsFunc(out, func(v Value) bool { return !v.IsNULL() }) {
					t.Errorf("unpacking %s failed leaving items in out", reprOf(t, ts, v))
				}
				return raisedOutcome(t, ts)
			}
			return valueOutcome(t, ts, listFromSlice(out).value())
		}
	}
	cevalDiff(t, src, []cevalCase{
		{"u1()", u(list(testInts(1, 2, 3)...), 2, -1)},
		{"u2()", u(PyTuple_Pack(MakeInt(1)), 2, -1)},
		{"u3()", u(dict("x", "y", "z"), 2, -1)},
		{"u4()", u(PyUnicode_FromString("abc"), 2, -1)},
		{"u5()", u(MakeInt(5), 2, -1)},
		{"u6()", u(list(testInts(1, 2, 3, 4, 5)...), 1, 2)},
		{"u7()", u(list(testInts(1)...), 1, 2)},
		{"u8()", u(list(testInts(1, 2)...), 2, 1)},
		{"u9()", u(PyUnicode_FromString("ab"), 2, -1)},
		{"u10()", u(PyTuple_Pack(testInts(1, 2)...), 0, 0)},
		{"u11()", u(dict("x", "y"), 2, -1)},
		{"u12()", u(mustOK(t, ts, PyObject_GetIter(ts, list(testInts(1, 2)...))), 3, -1)},
	})
}

func TestDoRaise(t *testing.T) {
	ts := newTestThreadState(t)
	exc := func(typ *TypeObject, args ...Value) Value {
		return mustOK(t, ts, PyObject_Call(ts, typeValue(typ), _PyTuple_FromArray(args), nil))
	}
	attr := func(v Value, name string) string {
		return reprOf(t, ts, mustOK(t, ts, PyObject_GetAttrString(ts, v, name)))
	}
	src := `def dr1():
    raise 5
def dr2():
    raise ValueError(1) from 5
def dr3():
    raise
def dr4():
    try:
        raise ValueError from KeyError
    except ValueError as e:
        return f"{e!r} {e.__cause__!r} {e.__suppress_context__}"
def dr5():
    try:
        raise ValueError(1) from None
    except ValueError as e:
        return f"{e!r} {e.__cause__!r} {e.__suppress_context__}"
def dr6():
    try:
        raise KeyError(3)
    except KeyError:
        try:
            raise
        except KeyError as e:
            return repr(e)
def dr7():
    raise ValueError from (KeyError,)
def dr8():
    try:
        raise KeyError(4)
    except KeyError as e:
        return f"{e!r} {e.__cause__!r} {e.__suppress_context__}"
`
	raise := func(e, cause Value) func() string {
		return func() string {
			if do_raise(ts, e, cause) != 0 {
				t.Error("do_raise of an exception returned 1")
			}
			if PyErr_Occurred(ts) == nil {
				t.Fatal("do_raise set no exception")
			}
			if !PyErr_ExceptionMatches(ts, PyExc_TypeError) && !PyErr_ExceptionMatches(ts, PyExc_RuntimeError) {
				raised := PyErr_GetRaisedException(ts)
				return reprOf(t, ts, raised) + " " + attr(raised, "__cause__") + " " + attr(raised, "__suppress_context__")
			}
			return raisedOutcome(t, ts)
		}
	}
	reraise := func() string {
		ts.excInfo.excValue = exc(PyExc_KeyError, MakeInt(3))
		defer func() { ts.excInfo.excValue = NULL }()
		if do_raise(ts, NULL, NULL) != 1 {
			t.Error("do_raise of the handled exception did not return 1")
		}
		return reprOf(t, ts, PyErr_GetRaisedException(ts))
	}
	cevalDiff(t, src, []cevalCase{
		{"dr1()", raise(MakeInt(5), NULL)},
		{"dr2()", raise(exc(PyExc_ValueError, MakeInt(1)), MakeInt(5))},
		{"dr3()", raise(NULL, NULL)},
		{"dr4()", raise(typeValue(PyExc_ValueError), typeValue(PyExc_KeyError))},
		{"dr5()", raise(exc(PyExc_ValueError, MakeInt(1)), Py_None)},
		{"dr6()", reraise},
		{"dr7()", raise(typeValue(PyExc_ValueError), PyTuple_Pack(typeValue(PyExc_KeyError)))},
		{"dr8()", raise(exc(PyExc_KeyError, MakeInt(4)), NULL)},
	})
}

func TestCheckExceptTypeValid(t *testing.T) {
	// ExceptionGroup is a class of each interpreter, made with the
	// builtins module (_PyBuiltins_AddExceptions).
	ts := newInitializedThreadState(t)
	src := `def ce1():
    try:
        raise ValueError
    except 5:
        pass
def ce2():
    try:
        raise ValueError
    except (ValueError, 5):
        pass
def ce3():
    try:
        raise ValueError
    except* ExceptionGroup:
        pass
def ce4():
    try:
        raise ValueError
    except* (KeyError, BaseExceptionGroup):
        pass
def ce5():
    try:
        raise ValueError
    except* 5:
        pass
def ce6():
    try:
        raise ValueError
    except (KeyError, ValueError):
        return "ok"
def ce7():
    res = "no match"
    try:
        raise ValueError
    except* (KeyError, ValueError):
        res = "ok"
    return res
`
	check := func(f func(*ThreadState, Value) int, right Value) func() string {
		return func() string {
			if f(ts, right) < 0 {
				return raisedOutcome(t, ts)
			}
			return "ok"
		}
	}
	eg := typeValue(ts.interp.excState.PyExc_ExceptionGroup)
	valid, star := _PyEval_CheckExceptTypeValid, _PyEval_CheckExceptStarTypeValid
	cevalDiff(t, src, []cevalCase{
		{"ce1()", check(valid, MakeInt(5))},
		{"ce2()", check(valid, PyTuple_Pack(typeValue(PyExc_ValueError), MakeInt(5)))},
		{"ce3()", check(star, eg)},
		{"ce4()", check(star, PyTuple_Pack(typeValue(PyExc_KeyError), typeValue(PyExc_BaseExceptionGroup)))},
		{"ce5()", check(star, MakeInt(5))},
		{"ce6()", check(valid, PyTuple_Pack(typeValue(PyExc_KeyError), typeValue(PyExc_ValueError)))},
		{"ce7()", check(star, PyTuple_Pack(typeValue(PyExc_KeyError), typeValue(PyExc_ValueError)))},
	})
}

func TestLoadNameAndUnbound(t *testing.T) {
	ts := newTestThreadState(t)
	dict := func(kv ...any) *DictObject {
		d := newDict()
		for i := 0; i < len(kv); i += 2 {
			PyDict_SetItem(ts, d.value(), internedValue(ts, kv[i].(string)), MakeInt(int64(kv[i+1].(int))))
		}
		return d
	}
	src := `def ln(src, g, l):
    try:
        return repr(eval(src, g, l))
    except NameError as e:
        return f"{type(e).__name__}: {e} name={e.name!r}"
def ub1():
    def f():
        x
        x = 1
    f()
def ub2():
    def outer():
        def inner():
            return y
        inner()
        y = 1
    outer()
`
	ln := func(name string, globals, builtins, locals *DictObject) func() string {
		return func() string {
			frame := &_PyInterpreterFrame{fLocals: locals.value(), fGlobals: globals, fBuiltins: builtins}
			v := _PyEval_LoadName(ts, frame, internedStr(ts, name))
			if v.IsNULL() {
				exc := PyErr_GetRaisedException(ts)
				name := reprOf(t, ts, mustOK(t, ts, PyObject_GetAttrString(ts, exc, "name")))
				PyErr_SetRaisedException(ts, exc)
				return raisedOutcome(t, ts) + " name=" + name
			}
			return reprOf(t, ts, v)
		}
	}
	co := &PyCodeObject{Object: Object{ObType: &PyCode_Type},
		coLocalsplusnames: asTuple(testStrs(ts, "x", "y")), coNlocalsplus: 2, coNfreevars: 1}
	unbound := func(oparg int) func() string {
		return func() string {
			_PyEval_FormatExcUnbound(ts, co, oparg)
			return raisedOutcome(t, ts)
		}
	}
	cevalDiff(t, src, []cevalCase{
		{`ln("x", {"__builtins__": {}, "x": 1}, {"x": 2})`, ln("x", dict("x", 1), dict(), dict("x", 2))},
		{`ln("x", {"__builtins__": {}, "x": 1}, {})`, ln("x", dict("x", 1), dict(), dict())},
		{`ln("b", {"__builtins__": {"b": 3}}, {})`, ln("b", dict(), dict("b", 3), dict())},
		{`ln("zz", {"__builtins__": {}}, {})`, ln("zz", dict(), dict(), dict())},
		{"ub1()", unbound(0)},
		{"ub2()", unbound(1)},
	})
}

func TestImportFrom(t *testing.T) {
	ts := newTestThreadState(t)
	ts.interp.modules = newDict()
	str := PyUnicode_FromString
	spec := newTestClass(t, ts, "Spec", map[string]Value{"_initializing": Py_True, "has_location": Py_False})
	mod := func(name string, file string, withSpec bool) Value {
		m := mustOK(t, ts, PyModule_New(ts, name))
		if file != "" {
			PyObject_SetAttrString(ts, m, "__file__", str(file))
		}
		if withSpec {
			PyObject_SetAttrString(ts, m, "__spec__", newTestInstance(t, ts, spec, nil))
		}
		PyDict_SetItem(ts, ts.interp.modules.value(), str(name), m)
		return m
	}
	mod1 := mod("mod1", "", false)
	mod2 := mod("mod2", "/tmp/mod2.py", false)
	mod3 := mod("mod3", "/tmp/mod3.py", true)
	mod4 := mod("mod4", "", true)
	mod5 := mod("mod5", "", false)
	mod("mod5.sub", "", false)
	mod6 := mod("mod6", "", false)
	PyObject_SetAttrString(ts, mod6, "__name__", MakeInt(5))
	src := `import sys, types
Spec = type('Spec', (), {'_initializing': True, 'has_location': False})
def mk(name, file=None, spec=None):
    m = types.ModuleType(name)
    if file is not None:
        m.__file__ = file
    if spec is not None:
        m.__spec__ = spec
    sys.modules[name] = m
    return m
mk('mod1')
mk('mod2', '/tmp/mod2.py')
mk('mod3', '/tmp/mod3.py', Spec())
mk('mod4', None, Spec())
mk('mod5')
mk('mod5.sub')
mk('mod6').__name__ = 5
def imf(stmt):
    try:
        ns = {}
        exec(stmt, ns)
        return repr(ns['v'])
    except ImportError as e:
        return f"ImportError: {e} name={e.name!r} path={e.path!r} name_from={e.name_from!r}"
`
	imf := func(m Value, name string) func() string {
		return func() string {
			v := _PyEval_ImportFrom(ts, m, internedValue(ts, name))
			if v.IsNULL() {
				exc := PyErr_GetRaisedException(ts)
				attrs := ""
				for _, a := range []string{"name", "path", "name_from"} {
					attrs += " " + a + "=" + reprOf(t, ts, mustOK(t, ts, PyObject_GetAttrString(ts, exc, a)))
				}
				PyErr_SetRaisedException(ts, exc)
				return raisedOutcome(t, ts) + attrs
			}
			return reprOf(t, ts, v)
		}
	}
	cevalDiff(t, src, []cevalCase{
		{`imf("from mod1 import x as v")`, imf(mod1, "x")},
		{`imf("from mod2 import x as v")`, imf(mod2, "x")},
		{`imf("from mod3 import x as v")`, imf(mod3, "x")},
		{`imf("from mod4 import x as v")`, imf(mod4, "x")},
		{`imf("from mod5 import sub as v")`, imf(mod5, "sub")},
		{`imf("from mod6 import x as v")`, imf(mod6, "x")},
	})
}

func TestImportAllFrom(t *testing.T) {
	ts := newTestThreadState(t)
	str := PyUnicode_FromString
	mod := func(name string, attrs map[string]Value, all Value) Value {
		m := mustOK(t, ts, PyModule_New(ts, name))
		for k, v := range attrs {
			PyObject_SetAttrString(ts, m, k, v)
		}
		if !all.IsNULL() {
			PyObject_SetAttrString(ts, m, "__all__", all)
		}
		return m
	}
	ma := mod("ma", map[string]Value{"a": MakeInt(1), "_b": MakeInt(2)}, NULL)
	PyDict_SetItem(ts, mustOK(t, ts, PyObject_GetAttrString(ts, ma, "__dict__")), str(""), MakeInt(3))
	mb := mod("mb", map[string]Value{"a": MakeInt(1), "_b": MakeInt(2)}, listFromSlice([]Value{str("a"), str("_b")}).value())
	mc := mod("mc", map[string]Value{"a": MakeInt(1)}, listFromSlice([]Value{str("a"), MakeInt(1)}).value())
	md := mod("md", nil, NULL)
	PyDict_SetItem(ts, mustOK(t, ts, PyObject_GetAttrString(ts, md, "__dict__")), MakeInt(1), MakeInt(2))
	me := mod("me", nil, listFromSlice([]Value{str("zz")}).value())
	mf := mod("mf", map[string]Value{"a": MakeInt(5)}, PyTuple_Pack(str("a")))
	src := `import sys, types
def ia(name):
    ns = {}
    try:
        exec(f"from {name} import *", ns)
    except Exception as e:
        return f"{type(e).__name__}: {e}"
    return repr(sorted(k for k in ns if k != '__builtins__'))
ma = types.ModuleType("ma"); ma.a = 1; ma._b = 2; ma.__dict__[''] = 3; sys.modules['ma'] = ma
mb = types.ModuleType("mb"); mb.a = 1; mb._b = 2; mb.__all__ = ['a', '_b']; sys.modules['mb'] = mb
mc = types.ModuleType("mc"); mc.a = 1; mc.__all__ = ['a', 1]; sys.modules['mc'] = mc
md = types.ModuleType("md"); md.__dict__[1] = 2; sys.modules['md'] = md
me = types.ModuleType("me"); me.__all__ = ['zz']; sys.modules['me'] = me
mf = types.ModuleType("mf"); mf.__all__ = ('a',); mf.a = 5; sys.modules['mf'] = mf
`
	ia := func(m Value) func() string {
		return func() string {
			ns := newDict()
			if import_all_from(ts, ns.value(), m) < 0 {
				return raisedOutcome(t, ts)
			}
			var keys []string
			var pos int
			var k, v Value
			for PyDict_Next(ns.value(), &pos, &k, &v) {
				keys = append(keys, asStr(k).goString())
			}
			slices.Sort(keys)
			items := make([]Value, len(keys))
			for i, k := range keys {
				items[i] = str(k)
			}
			return reprOf(t, ts, listFromSlice(items).value())
		}
	}
	cevalDiff(t, src, []cevalCase{
		{`ia("ma")`, ia(ma)},
		{`ia("mb")`, ia(mb)},
		{`ia("mc")`, ia(mc)},
		{`ia("md")`, ia(md)},
		{`ia("me")`, ia(me)},
		{`ia("mf")`, ia(mf)},
	})
}

func TestCallArgErrors(t *testing.T) {
	ts := newTestThreadState(t)
	intType := typeValue(&PyLong_Type)
	src := `def ck1():
    return int(*5)
def ck2():
    return int(**5)
def ck3():
    return int(**{'base': 1}, **{'base': 2})
def aw1():
    async def f():
        await 5
    f().send(None)
def aw2():
    class AM:
        def __aenter__(self): return 5
        async def __aexit__(self, *a): pass
    async def f():
        async with AM():
            pass
    f().send(None)
def aw3():
    class AM:
        async def __aenter__(self): pass
        def __aexit__(self, *a): return 5
    async def f():
        async with AM():
            pass
    f().send(None)
def an1():
    AI = type('AI', (), {'__aiter__': lambda self: self, '__anext__': int})
    async def f():
        async for x in AI():
            pass
    f().send(None)
`
	// AI's __anext__ is int: AI().__anext__() is 0, which cannot be
	// awaited.
	ai := newTestClass(t, ts, "AI", map[string]Value{"__anext__": intType})
	cevalDiff315(t, src, []cevalCase{
		{"ck1()", func() string {
			if _Py_Check_ArgsIterable(ts, intType, MakeInt(5)) == 0 {
				return "no error"
			}
			return raisedOutcome(t, ts)
		}},
		{"ck2()", func() string {
			PyErr_SetString(ts, PyExc_AttributeError, "'int' object has no attribute 'keys'")
			_PyEval_FormatKwargsError(ts, intType, MakeInt(5), NULL)
			return raisedOutcome(t, ts)
		}},
		{"ck3()", func() string {
			_PyEval_FormatKwargsError(ts, intType, newDict().value(), _Py_ID.base.value())
			return raisedOutcome(t, ts)
		}},
		{"aw1()", func() string { return valueOutcome(t, ts, _PyEval_GetAwaitable(ts, MakeInt(5), 0)) }},
		{"aw2()", func() string { return valueOutcome(t, ts, _PyEval_GetAwaitable(ts, MakeInt(5), 1)) }},
		{"aw3()", func() string { return valueOutcome(t, ts, _PyEval_GetAwaitable(ts, MakeInt(5), 2)) }},
		{"an1()", func() string {
			return valueOutcome(t, ts, _PyEval_GetANext(ts, newTestInstance(t, ts, ai, nil)))
		}},
	})
}

func TestIntrinsics(t *testing.T) {
	ts := newTestThreadState(t)
	src := `import _opcode
def si(kind):
    if kind == 1:
        def g():
            raise StopIteration
            yield
        run = lambda: next(g())
    elif kind == 2:
        async def c():
            raise StopIteration
        run = lambda: c().send(None)
    elif kind == 3:
        async def ag():
            raise StopAsyncIteration
            yield
        run = lambda: ag().__anext__().send(None)
    else:
        async def ag():
            raise StopIteration
            yield
        run = lambda: ag().__anext__().send(None)
    try:
        run()
    except RuntimeError as e:
        return f"{e!r} {e.__cause__!r} {e.__context__!r}"
`
	stop := func(flags int, typ *TypeObject) func() string {
		return func() string {
			co := &PyCodeObject{Object: Object{ObType: &PyCode_Type}, coFlags: flags}
			frame := &_PyInterpreterFrame{fExecutable: co.value(), owner: FRAME_OWNED_BY_GENERATOR}
			saved := ts.currentFrame
			ts.currentFrame = frame
			defer func() { ts.currentFrame = saved }()
			exc := mustOK(t, ts, _PyObject_CallNoArgs(ts, typeValue(typ)))
			res := _PyIntrinsics_UnaryFunctions[INTRINSIC_STOPITERATION_ERROR].fn(ts, exc)
			if res.IsNULL() {
				return raisedOutcome(t, ts)
			}
			cause := reprOf(t, ts, mustOK(t, ts, PyObject_GetAttrString(ts, res, "__cause__")))
			context := reprOf(t, ts, mustOK(t, ts, PyObject_GetAttrString(ts, res, "__context__")))
			return reprOf(t, ts, res) + " " + cause + " " + context
		}
	}
	names := func(get func(int) Value, n int) func() string {
		return func() string {
			items := make([]Value, n+1)
			for i := range items {
				items[i] = get(i)
			}
			return reprOf(t, ts, listFromSlice(items).value())
		}
	}
	list := listFromSlice(testInts(1, 2)).value()
	cevalDiff(t, src, []cevalCase{
		{"si(1)", stop(CO_GENERATOR, PyExc_StopIteration)},
		{"si(2)", stop(CO_COROUTINE, PyExc_StopIteration)},
		{"si(3)", stop(CO_ASYNC_GENERATOR, PyExc_StopAsyncIteration)},
		{"si(4)", stop(CO_ASYNC_GENERATOR, PyExc_StopIteration)},
		{"_opcode.get_intrinsic1_descs()", names(_PyCompile_GetUnaryIntrinsicName, MAX_INTRINSIC_1)},
		{"_opcode.get_intrinsic2_descs()", names(_PyCompile_GetBinaryIntrinsicName, MAX_INTRINSIC_2)},
		{"repr(tuple([1, 2]))", func() string {
			return valueOutcome(t, ts, _PyIntrinsics_UnaryFunctions[INTRINSIC_LIST_TO_TUPLE].fn(ts, list))
		}},
		{"repr(+True)", func() string {
			return valueOutcome(t, ts, _PyIntrinsics_UnaryFunctions[INTRINSIC_UNARY_POSITIVE].fn(ts, Py_True))
		}},
	})

	// An exception other than StopIteration comes back as it is.
	exc := mustOK(t, ts, _PyObject_CallNoArgs(ts, typeValue(PyExc_ValueError)))
	ts.currentFrame = &_PyInterpreterFrame{fExecutable: (&PyCodeObject{Object: Object{ObType: &PyCode_Type},
		coFlags: CO_GENERATOR}).value(), owner: FRAME_OWNED_BY_GENERATOR}
	if res := stopiteration_error(ts, exc); !Is(res, exc) {
		t.Errorf("stopiteration_error(ValueError()) = %s, want the exception itself", valueOutcome(t, ts, res))
	}
	ts.currentFrame = nil

	// INTRINSIC_ASYNC_GEN_WRAP wraps the value an async generator yields.
	wrapped := _PyIntrinsics_UnaryFunctions[INTRINSIC_ASYNC_GEN_WRAP].fn(ts, MakeInt(7))
	if wrapped.IsNULL() || Py_TYPE(wrapped) != &_PyAsyncGenWrappedValue_Type ||
		!Is(cast[_PyAsyncGenWrappedValue](wrapped.O).agwVal, MakeInt(7)) {
		t.Errorf("INTRINSIC_ASYNC_GEN_WRAP(7) = %s, want a wrapped 7", valueOutcome(t, ts, wrapped))
	}

	// The intrinsics of typevarobject.c make the typing objects; they need
	// the types _Py_initialize_generic makes for an interpreter.
	// typevarobject_test.go checks them in full.
	its := newInitializedThreadState(t)
	for _, c := range []struct {
		idx  int
		name string
		typ  string
	}{
		{INTRINSIC_TYPEVAR, "T", "TypeVar"},
		{INTRINSIC_PARAMSPEC, "P", "ParamSpec"},
		{INTRINSIC_TYPEVARTUPLE, "Ts", "TypeVarTuple"},
	} {
		res := _PyIntrinsics_UnaryFunctions[c.idx].fn(its, PyUnicode_FromString(c.name))
		if res.IsNULL() || Py_TYPE(res).TpName != "typing."+c.typ {
			t.Errorf("%s(%q) = %s, want a %s", _PyIntrinsics_UnaryFunctions[c.idx].name, c.name, valueOutcome(t, its, res), c.typ)
		}
	}
}

// testExc returns typ(*args).
func testExc(t *testing.T, ts *ThreadState, typ *TypeObject, args ...Value) Value {
	t.Helper()
	return mustOK(t, ts, PyObject_Call(ts, typeValue(typ), _PyTuple_FromArray(args), nil))
}

// testGroup returns BaseExceptionGroup(msg, [excs...]) (an ExceptionGroup
// when the excs are Exceptions).
func testGroup(t *testing.T, ts *ThreadState, msg string, excs ...Value) Value {
	t.Helper()
	return mustOK(t, ts, _PyExc_CreateExceptionGroup(ts, msg, listFromSlice(excs).value()))
}

func TestExceptionGroupSplit(t *testing.T) {
	ts := newInitializedThreadState(t)
	ex := func(typ *TypeObject, i int64) Value { return testExc(t, ts, typ, MakeInt(i)) }
	eg := testGroup(t, ts, "eg", ex(PyExc_ValueError, 1), ex(PyExc_TypeError, 2),
		testGroup(t, ts, "inner", ex(PyExc_ValueError, 3), ex(PyExc_KeyError, 4)))
	eg2 := testGroup(t, ts, "eg2", ex(PyExc_ValueError, 1), ex(PyExc_TypeError, 2))
	notes := listFromSlice([]Value{PyUnicode_FromString("note")}).value()
	PyObject_SetAttrString(ts, eg2, "__notes__", notes)
	PyObject_SetAttrString(ts, eg2, "__cause__", ex(PyExc_KeyError, 9))
	typ := func(types ...*TypeObject) Value {
		if len(types) == 1 {
			return typeValue(types[0])
		}
		vs := make([]Value, len(types))
		for i, t := range types {
			vs[i] = typeValue(t)
		}
		return _PyTuple_FromArray(vs).value()
	}
	split := func(g, matcher Value) func() string {
		return func() string { return valueOutcome(t, ts, BaseExceptionGroup_split(ts, g, matcher)) }
	}
	subgroup := func(g, matcher Value) func() string {
		return func() string { return valueOutcome(t, ts, BaseExceptionGroup_subgroup(ts, g, matcher)) }
	}
	attr := func(v Value, name string) Value { return mustOK(t, ts, PyObject_GetAttrString(ts, v, name)) }
	src := `eg = ExceptionGroup("eg", [ValueError(1), TypeError(2), ExceptionGroup("inner", [ValueError(3), KeyError(4)])])
eg2 = ExceptionGroup("eg2", [ValueError(1), TypeError(2)])
eg2.__notes__ = ['note']
eg2.__cause__ = KeyError(9)
def sp_meta():
    m, rest = eg2.split(ValueError)
    return f"{m.__notes__!r} {m.__notes__ is eg2.__notes__} {m.__cause__!r} {m.__suppress_context__} {rest.__notes__!r} {rest.__context__!r}"
def egm1():
    res = "no match"
    try:
        raise ValueError(1)
    except* ValueError as e:
        res = f"{e!r} {e.__traceback__ is not None}"
    return res
def egm2():
    res = "matched"
    try:
        try:
            raise ValueError(1)
        except* KeyError:
            res = "matched"
    except ValueError as e:
        res = f"None {e!r}"
    return res
`
	co := &PyCodeObject{Object: Object{ObType: &PyCode_Type}}
	frame := &_PyInterpreterFrame{fExecutable: co.value()}
	match := func(exc, matchType Value) func() string {
		return func() string {
			var m, rest Value
			if _PyEval_ExceptionGroupMatch(ts, frame, exc, matchType, &m, &rest) < 0 {
				return raisedOutcome(t, ts)
			}
			if !Is(rest, Py_None) {
				return reprOf(t, ts, m) + " " + reprOf(t, ts, rest)
			}
			tb := "False"
			if !PyException_GetTraceback(m).IsNULL() {
				tb = "True"
			}
			return reprOf(t, ts, m) + " " + tb
		}
	}
	cevalDiff(t, src, []cevalCase{
		{"repr(eg.split(ValueError))", split(eg, typ(PyExc_ValueError))},
		{"repr(eg.split((TypeError, KeyError)))", split(eg, typ(PyExc_TypeError, PyExc_KeyError))},
		{"repr(eg.split(OSError))", split(eg, typ(PyExc_OSError))},
		{"repr(eg.split(Exception))", split(eg, typ(PyExc_Exception))},
		{"repr(eg.subgroup(ValueError))", subgroup(eg, typ(PyExc_ValueError))},
		{"repr(eg.subgroup(OSError))", subgroup(eg, typ(PyExc_OSError))},
		{"repr(eg.split(5))", split(eg, MakeInt(5))},
		{"repr(eg.split(int))", split(eg, typeValue(&PyLong_Type))},
		{"repr(eg.split((ValueError, 5)))", split(eg, PyTuple_Pack(typeValue(PyExc_ValueError), MakeInt(5)))},
		{"sp_meta()", func() string {
			pair := asTuple(mustOK(t, ts, BaseExceptionGroup_split(ts, eg2, typ(PyExc_ValueError))))
			m, rest := pair.ObItem[0], pair.ObItem[1]
			same := "False"
			if Is(attr(m, "__notes__"), attr(eg2, "__notes__")) {
				same = "True"
			}
			return reprOf(t, ts, attr(m, "__notes__")) + " " + same + " " + reprOf(t, ts, attr(m, "__cause__")) + " " +
				reprOf(t, ts, attr(m, "__suppress_context__")) + " " + reprOf(t, ts, attr(rest, "__notes__")) + " " +
				reprOf(t, ts, attr(rest, "__context__"))
		}},
		{"egm1()", match(ex(PyExc_ValueError, 1), typ(PyExc_ValueError))},
		{"egm2()", match(ex(PyExc_ValueError, 1), typ(PyExc_KeyError))},
	})
	var m, rest Value
	if _PyEval_ExceptionGroupMatch(ts, frame, Py_None, typ(PyExc_ValueError), &m, &rest) != 0 ||
		!Is(m, Py_None) || !Is(rest, Py_None) {
		t.Error("_PyEval_ExceptionGroupMatch(None) is not (None, None)")
	}
}

func TestPrepReraiseStar(t *testing.T) {
	ts := newInitializedThreadState(t)
	if strings.TrimSpace(runCPython(t, "import importlib.util; print(importlib.util.find_spec('_testcapi') is not None)")) != "True" {
		t.Skip("CPython has no _testcapi")
	}
	ex := func(typ *TypeObject, i int64) Value { return testExc(t, ts, typ, MakeInt(i)) }
	pair := func(v Value) (Value, Value) {
		p := asTuple(mustOK(t, ts, BaseExceptionGroup_split(ts, v, typeValue(PyExc_ValueError))))
		return p.ObItem[0], p.ObItem[1]
	}
	orig := testGroup(t, ts, "eg", ex(PyExc_ValueError, 1), ex(PyExc_TypeError, 2))
	m, rest := pair(orig)
	newExc := testExc(t, ts, PyExc_RuntimeError, PyUnicode_FromString("new"))
	PyException_SetContext(newExc, m)
	orig2 := testGroup(t, ts, "outer", ex(PyExc_ValueError, 1),
		testGroup(t, ts, "inner", ex(PyExc_TypeError, 2), ex(PyExc_ValueError, 3)), ex(PyExc_KeyError, 4))
	m2, rest2 := pair(orig2)
	naked := ex(PyExc_ValueError, 5)
	// PyUnstable_Exc_PrepReraiseStar, which _testcapi calls, wants orig to
	// have been raised (to have a traceback); the parts that split copies it
	// to stay reraises, as they do here without one.
	src := `import _testcapi
prep = _testcapi.unstable_exc_prep_reraise_star
def raised(e):
    try:
        raise e
    except BaseException:
        pass
    return e
orig = raised(ExceptionGroup("eg", [ValueError(1), TypeError(2)]))
m, rest = orig.split(ValueError)
new = RuntimeError("new"); new.__context__ = m
orig2 = raised(ExceptionGroup("outer", [ValueError(1), ExceptionGroup("inner", [TypeError(2), ValueError(3)]), KeyError(4)]))
m2, rest2 = orig2.split(ValueError)
naked = raised(ValueError(5))
`
	prep := func(o Value, excs ...Value) func() string {
		return func() string {
			return valueOutcome(t, ts, _PyExc_PrepReraiseStar(ts, o, listFromSlice(excs).value()))
		}
	}
	cevalDiff(t, src, []cevalCase{
		{"repr(prep(orig, [m, rest]))", prep(orig, m, rest)},
		{"repr(prep(orig, [new, rest]))", prep(orig, newExc, rest)},
		{"repr(prep(orig, [None, rest]))", prep(orig, Py_None, rest)},
		{"repr(prep(orig, [new, None]))", prep(orig, newExc, Py_None)},
		{"repr(prep(orig, []))", prep(orig)},
		{"repr(prep(orig2, [rest2]))", prep(orig2, rest2)},
		{"repr(prep(orig2, [m2, rest2]))", prep(orig2, m2, rest2)},
		{"repr(prep(orig2, [None, None]))", prep(orig2, Py_None, Py_None)},
		{"repr(prep(naked, [naked]))", prep(naked, naked)},
	})
}

func TestRecursionLimit(t *testing.T) {
	ts := newTestThreadState(t)
	ts.pyRecursionRemaining = Py_GetRecursionLimit(ts) - 10 // 10 frames deep
	Py_SetRecursionLimit(ts, 50)
	if got := Py_GetRecursionLimit(ts); got != 50 {
		t.Errorf("Py_GetRecursionLimit() = %d after Py_SetRecursionLimit(50)", got)
	}
	if ts.pyRecursionRemaining != 40 {
		t.Errorf("py_recursion_remaining = %d, want 40 (the depth kept)", ts.pyRecursionRemaining)
	}
}
