package vm

// Tests of warnings.go: the warnings C API and the _warnings module,
// compared with CPython 3.15.
//
// CPython shows a warning with the warnings module of the standard library
// (warnings._showwarnmsg), and with show_warning, in C, when that cannot be
// imported. These tests are of show_warning: their thread states have no
// importlib, the CPython side runs with sys.modules['warnings'] = None, and
// both call _warnings, the module in C, directly. The calls of CPython run
// in Python frames, while the orochi side calls from Go, where no Python
// code runs: so the CPython side passes stack levels that go past all of its
// frames (100), and on both sides a warning raised that way is attributed to
// "<sys>" line 0, in the module sys, with the registry
// sys.__warningregistry__ (setup_context).

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// warnTest is an interpreter set up for the warnings machinery: its
// warnings state (CPython's pycore_interp_init makes it with
// _PyWarnings_InitState), the parts of sys that the machinery reads
// (sys.modules; sys.stderr, which collects what is written to it; and
// sys.__dict__, the globals of a warning raised where no Python code runs)
// and the _warnings module.
type warnTest struct {
	t       *testing.T
	ts      *ThreadState
	mod     Value           // the _warnings module
	stderr  strings.Builder // what was written to sys.stderr
	seen    []Value         // the arguments record was called with
	regs    [4]Value        // registries the steps pass (R on CPython's side)
	argsFn  Value           // a function that returns its arguments (lambda *a: a)
	record  Value           // a function that appends its argument to seen
	matcher Value           // an object whose match(s) is s.startswith('mat')
}

func newWarnTest(t *testing.T) *warnTest {
	t.Helper()
	w := &warnTest{t: t, ts: newTestThreadState(t)}
	ts := w.ts
	interp := ts.interp
	if _PyWarnings_InitState(ts) < 0 {
		t.Fatalf("_PyWarnings_InitState: %s", formatExceptionForPanic(ts))
	}

	interp.modules = newDict()
	sysmod := mustOK(t, ts, PyModule_New(ts, "sys"))
	interp.sysdict = asDict(PyModule_GetDict(ts, sysmod))
	sysdict := interp.sysdict.value()
	stderr := mustOK(t, ts, PyModule_New(ts, "stderr"))
	w.addFunction(stderr, "write", METH_O, methO(func(ts *ThreadState, self, arg Value) Value {
		w.stderr.WriteString(asStr(arg).goString())
		return Py_None
	}))
	if PyDict_SetItemString(ts, sysdict, "modules", interp.modules.value()) < 0 ||
		PyDict_SetItemString(ts, sysdict, "stderr", stderr) < 0 ||
		PyDict_SetItemString(ts, interp.modules.value(), "sys", sysmod) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}

	w.mod = mustOK(t, ts, _PyWarnings_Init(ts))
	if PyDict_SetItemString(ts, interp.modules.value(), "_warnings", w.mod) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}

	for i := range w.regs {
		w.regs[i] = PyDict_New()
	}
	helpers := mustOK(t, ts, PyModule_New(ts, "helpers"))
	w.argsFn = w.addFunction(helpers, "args", METH_VARARGS, methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
		return args.value()
	}))
	w.record = w.addFunction(helpers, "record", METH_O, methO(func(ts *ThreadState, self, arg Value) Value {
		w.seen = append(w.seen, arg)
		return Py_None
	}))
	w.matcher = mustOK(t, ts, PyModule_New(ts, "matcher"))
	w.addFunction(w.matcher, "match", METH_O, methO(func(ts *ThreadState, self, arg Value) Value {
		return PyBool_FromLong(strings.HasPrefix(asStr(arg).goString(), "mat"))
	}))
	return w
}

// addFunction adds the function fn, of the kind flags says, to the module
// m as name and returns it.
func (w *warnTest) addFunction(m Value, name string, flags int, fn any) Value {
	w.t.Helper()
	f := mustOK(w.t, w.ts, PyCFunction_NewEx(&PyMethodDef{MlName: name, MlMeth: fn, MlFlags: flags}, NULL, NULL))
	if PyModule_AddObjectRef(w.ts, m, name, f) < 0 {
		w.t.Fatal(formatExceptionForPanic(w.ts))
	}
	return f
}

// exception returns the exception raised, as CPython's side of the tests
// formats it: its type's name, ": " and str() of it.
func (w *warnTest) exception() string {
	exc := PyErr_GetRaisedException(w.ts)
	if exc.IsNULL() {
		return "<error without an exception>"
	}
	name := PyObject_GetAttrString(w.ts, typeValue(Py_TYPE(exc)), "__name__")
	s := PyObject_Str(w.ts, exc)
	if name.IsNULL() || s.IsNULL() {
		PyErr_Clear(w.ts)
		return "<exception that cannot be formatted>"
	}
	return asStr(name).goString() + ": " + asStr(s).goString()
}

// status formats rc, the result of a function of the C API: "ok" for 0,
// else the exception raised.
func (w *warnTest) status(rc int) string {
	if rc < 0 {
		return w.exception()
	}
	return "ok"
}

// result formats v: the exception raised when it is NULL, "ok" for None,
// else repr(v).
func (w *warnTest) result(v Value) string {
	if v.IsNULL() {
		return w.exception()
	}
	if Is(v, Py_None) {
		return "ok"
	}
	r := PyObject_Repr(w.ts, v)
	if r.IsNULL() {
		return "repr failed: " + w.exception()
	}
	return asStr(r).goString()
}

// warnKwarg is a keyword argument of call.
type warnKwarg struct {
	name  string
	value Value
}

// call calls the function name of the _warnings module with the
// positional arguments args and the keyword arguments kws.
func (w *warnTest) call(name string, args []Value, kws ...warnKwarg) Value {
	fn := PyObject_GetAttrString(w.ts, w.mod, name)
	if fn.IsNULL() {
		return NULL
	}
	all := append([]Value(nil), args...)
	var kwnames *TupleObject
	if len(kws) > 0 {
		names := make([]Value, len(kws))
		for i, kw := range kws {
			names[i] = PyUnicode_FromString(kw.name)
			all = append(all, kw.value)
		}
		kwnames = tupleFromSlice(names)
	}
	return PyObject_Vectorcall(w.ts, fn, all, kwnames)
}

// warn is _warnings.warn(message, category, stacklevel).
func (w *warnTest) warn(message string, category *TypeObject, stacklevel int) Value {
	return w.call("warn", []Value{warnStr(message), typeValue(category), MakeInt(int64(stacklevel))})
}

// warnExplicit is _warnings.warn_explicit(message, category, filename,
// lineno, **kws).
func (w *warnTest) warnExplicit(message string, category *TypeObject, filename string, lineno int, kws ...warnKwarg) Value {
	return w.call("warn_explicit", []Value{warnStr(message), typeValue(category), warnStr(filename), MakeInt(int64(lineno))}, kws...)
}

// attr returns the attribute name of the _warnings module.
func (w *warnTest) attr(name string) Value {
	return PyObject_GetAttrString(w.ts, w.mod, name)
}

// insertFilter is _warnings.filters.insert(0, filter).
func (w *warnTest) insertFilter(filter Value) string {
	filters := w.attr("filters")
	if filters.IsNULL() {
		return w.exception()
	}
	return w.status(PyList_Insert(w.ts, filters, 0, filter))
}

// setFilter is _warnings.filters[0] = filter.
func (w *warnTest) setFilter(filter Value) string {
	filters := w.attr("filters")
	if filters.IsNULL() {
		return w.exception()
	}
	return w.status(PyList_SetItem(w.ts, filters, 0, filter))
}

// sysRegistry is sys.__dict__['__warningregistry__'].
func (w *warnTest) sysRegistry() Value {
	return PyObject_GetItem(w.ts, w.ts.interp.sysdict.value(), warnStr("__warningregistry__"))
}

// fakeWarnings is fake_warnings(**attrs) of warnPrelude: it puts a module
// named warnings, with the attributes attrs, in sys.modules.
func (w *warnTest) fakeWarnings(attrs ...warnKwarg) string {
	m := PyModule_New(w.ts, "warnings")
	if m.IsNULL() {
		return w.exception()
	}
	for _, a := range attrs {
		if PyObject_SetAttrString(w.ts, m, a.name, a.value) < 0 {
			return w.exception()
		}
	}
	return w.status(PyDict_SetItemString(w.ts, w.ts.interp.modules.value(), "warnings", m))
}

// popSeen is seen.pop().
func (w *warnTest) popSeen() string {
	if len(w.seen) == 0 {
		return "IndexError: pop from empty list"
	}
	v := w.seen[len(w.seen)-1]
	w.seen = w.seen[:len(w.seen)-1]
	return w.result(v)
}

func warnStr(s string) Value { return PyUnicode_FromString(s) }

// warnFilter returns the filter (action, msg, category, module, lineno);
// category nil stands for the int 5 (a category that is not a class).
func warnFilter(action string, msg Value, category *TypeObject, module Value, lineno int) Value {
	cat := MakeInt(5)
	if category != nil {
		cat = typeValue(category)
	}
	return PyTuple_Pack(warnStr(action), msg, cat, module, MakeInt(int64(lineno)))
}

// warnStep is a step of a test: py, a Python expression that CPython
// evaluates after warnPrelude, and do, which does the same with orochi and
// returns the result as step() of warnPrelude prints it.
type warnStep struct {
	py string
	do func(w *warnTest) string
}

// warnPrelude starts the CPython side of a test: it makes the warnings
// machinery take the fallback in C (see the top of the file), sends
// sys.stderr to a StringIO, and defines step(f), which prints the result of
// f() ("ok" for None, else its repr, or the exception it raised) and what
// was written to sys.stderr, each as the hexadecimal digits of its UTF-8
// encoding; and the helpers that the steps use, which warnTest has too
// (ctx, ctx_set and ctx_reset, for the context variable
// _warnings._warnings_context: TestWarningsContext's).
const warnPrelude = `import sys, io, types
sys.modules['warnings'] = None
import _warnings
_err = io.StringIO()
sys.stderr = _err
seen = []
def record(m):
    seen.append(m)
R = [{} for _ in range(4)]
class Prefix:
    def __init__(self, prefix):
        self.prefix = prefix
    def match(self, s):
        return s.startswith(self.prefix)
def fake_warnings(**attrs):
    m = types.ModuleType('warnings')
    for k, v in attrs.items():
        setattr(m, k, v)
    sys.modules['warnings'] = m
def ctx(filters):
    m = types.ModuleType('ctx')
    m._filters = filters
    return m
_tokens = []
def ctx_set(v):
    _tokens.append(_warnings._warnings_context.set(v))
def ctx_reset():
    _warnings._warnings_context.reset(_tokens.pop())
def _hex(s):
    return s.encode('utf-8', 'surrogatepass').hex()
def step(f):
    try:
        r = f()
        res = 'ok' if r is None else repr(r)
    except BaseException as e:
        res = type(e).__name__ + ': ' + str(e)
    out = _err.getvalue()
    _err.seek(0)
    _err.truncate()
    print(_hex(res), _hex(out))
`

// runWarnSteps runs the steps with CPython and with orochi, and fails the
// test where their results or what they wrote to sys.stderr differ.
func runWarnSteps(t *testing.T, steps []warnStep) {
	t.Helper()
	runWarnStepsAs(t, steps, runCPython)
}

// runWarnStepsAs is runWarnSteps with the oracle of run, for the steps
// whose behavior 3.15 changed.
func runWarnStepsAs(t *testing.T, steps []warnStep, run func(testing.TB, string) string) {
	t.Helper()
	var src strings.Builder
	src.WriteString(warnPrelude)
	for _, s := range steps {
		src.WriteString("step(lambda: (" + s.py + "))\n")
	}
	out := run(t, src.String())
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != len(steps) {
		t.Fatalf("CPython printed %d lines for %d steps:\n%s", len(lines), len(steps), out)
	}
	decode := func(line string) (string, string, bool) {
		fields := strings.Split(line, " ")
		if len(fields) != 2 {
			return "", "", false
		}
		r, err1 := hex.DecodeString(fields[0])
		e, err2 := hex.DecodeString(fields[1])
		if err1 != nil || err2 != nil {
			return "", "", false
		}
		return string(r), string(e), true
	}

	w := newWarnTest(t)
	for i, s := range steps {
		wantRes, wantErr, ok := decode(lines[i])
		if !ok {
			t.Fatalf("step %d: bad line from CPython: %q", i, lines[i])
		}

		w.stderr.Reset()
		got := s.do(w)
		if PyErr_Occurred(w.ts) != nil {
			got += " (and an exception is set: " + w.exception() + ")"
		}
		if got != wantRes || w.stderr.String() != wantErr {
			t.Errorf("step %d, %s:\n got:  %q, stderr %q\n want: %q, stderr %q",
				i, s.py, got, w.stderr.String(), wantRes, wantErr)
		}
	}
}

// warnCategories are the categories of warnings, by name.
var warnCategories = []struct {
	name string
	typ  **TypeObject
}{
	{"Warning", &PyExc_Warning},
	{"UserWarning", &PyExc_UserWarning},
	{"DeprecationWarning", &PyExc_DeprecationWarning},
	{"PendingDeprecationWarning", &PyExc_PendingDeprecationWarning},
	{"SyntaxWarning", &PyExc_SyntaxWarning},
	{"RuntimeWarning", &PyExc_RuntimeWarning},
	{"FutureWarning", &PyExc_FutureWarning},
	{"ImportWarning", &PyExc_ImportWarning},
	{"UnicodeWarning", &PyExc_UnicodeWarning},
	{"BytesWarning", &PyExc_BytesWarning},
	{"ResourceWarning", &PyExc_ResourceWarning},
	{"EncodingWarning", &PyExc_EncodingWarning},
}

// TestWarningsCategories issues a warning of each category with
// PyErr_WarnEx under the default filters (shown, or ignored as
// DeprecationWarning, PendingDeprecationWarning, ImportWarning and
// ResourceWarning are), then each again: the registry of sys has the ones
// shown.
func TestWarningsCategories(t *testing.T) {
	var steps []warnStep
	for round := 0; round < 2; round++ {
		for _, c := range warnCategories {
			text := "a " + c.name
			steps = append(steps, warnStep{
				fmt.Sprintf("_warnings.warn(%q, %s, 100)", text, c.name),
				func(w *warnTest) string { return w.status(PyErr_WarnEx(w.ts, *c.typ, text, 100)) },
			})
		}
	}
	steps = append(steps,
		// No category: RuntimeWarning.
		warnStep{"_warnings.warn('no category', RuntimeWarning, 100)",
			func(w *warnTest) string { return w.status(PyErr_WarnEx(w.ts, nil, "no category", 100)) }},
		warnStep{"sys.__dict__['__warningregistry__']",
			func(w *warnTest) string { return w.result(w.sysRegistry()) }},
	)
	runWarnSteps(t, steps)
}

// TestWarningsFilters changes _warnings.filters, which the machinery
// reads, and checks what each kind of filter does to warnings.
func TestWarningsFilters(t *testing.T) {
	warnEx := func(category **TypeObject, text string) func(w *warnTest) string {
		return func(w *warnTest) string { return w.status(PyErr_WarnEx(w.ts, *category, text, 100)) }
	}
	set := func(f func() Value) func(w *warnTest) string {
		return func(w *warnTest) string { return w.setFilter(f()) }
	}
	steps := []warnStep{
		{"_warnings.filters.insert(0, ('error', None, UserWarning, None, 0))",
			func(w *warnTest) string {
				return w.insertFilter(warnFilter("error", Py_None, PyExc_UserWarning, Py_None, 0))
			}},
		{"_warnings.warn('u', UserWarning, 100)", warnEx(&PyExc_UserWarning, "u")},
		{"_warnings.warn('r', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "r")},
		// A filter of a class matches its subclasses.
		{"_warnings.filters.insert(0, ('ignore', None, Warning, None, 0))",
			func(w *warnTest) string {
				return w.insertFilter(warnFilter("ignore", Py_None, PyExc_Warning, Py_None, 0))
			}},
		{"_warnings.warn('b', BytesWarning, 100)", warnEx(&PyExc_BytesWarning, "b")},
		{"_warnings.warn('u2', UserWarning, 100)", warnEx(&PyExc_UserWarning, "u2")},
		// "always" and "all" show a warning each time.
		{"_warnings.filters.__setitem__(0, ('always', None, Warning, None, 0))",
			set(func() Value { return warnFilter("always", Py_None, PyExc_Warning, Py_None, 0) })},
		{"_warnings.warn('al', UserWarning, 100)", warnEx(&PyExc_UserWarning, "al")},
		{"_warnings.warn('al', UserWarning, 100)", warnEx(&PyExc_UserWarning, "al")},
		{"_warnings.filters.__setitem__(0, ('all', None, Warning, None, 0))",
			set(func() Value { return warnFilter("all", Py_None, PyExc_Warning, Py_None, 0) })},
		{"_warnings.warn('al', UserWarning, 100)", warnEx(&PyExc_UserWarning, "al")},
		{"_warnings.warn('al', UserWarning, 100)", warnEx(&PyExc_UserWarning, "al")},
		{"sys.__dict__['__warningregistry__']",
			func(w *warnTest) string { return w.result(w.sysRegistry()) }},
		// The module of a warning raised where no Python code runs is sys.
		{"_warnings.filters.__setitem__(0, ('error', None, Warning, 'sys', 0))",
			set(func() Value { return warnFilter("error", Py_None, PyExc_Warning, warnStr("sys"), 0) })},
		{"_warnings.warn('m', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "m")},
		{"_warnings.filters.__setitem__(0, ('error', None, Warning, 'other', 0))",
			set(func() Value { return warnFilter("error", Py_None, PyExc_Warning, warnStr("other"), 0) })},
		{"_warnings.warn('m2', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "m2")},
		// A line number.
		{"_warnings.filters.__setitem__(0, ('error', None, Warning, None, 5))",
			set(func() Value { return warnFilter("error", Py_None, PyExc_Warning, Py_None, 5) })},
		{"_warnings.warn_explicit('l5', RuntimeWarning, 'f.py', 5)",
			func(w *warnTest) string { return w.result(w.warnExplicit("l5", PyExc_RuntimeWarning, "f.py", 5)) }},
		{"_warnings.warn_explicit('l6', RuntimeWarning, 'f.py', 6)",
			func(w *warnTest) string { return w.result(w.warnExplicit("l6", PyExc_RuntimeWarning, "f.py", 6)) }},
		// A message: a str matches exactly; anything else by its match().
		{"_warnings.filters.__setitem__(0, ('error', 'exact', Warning, None, 0))",
			set(func() Value { return warnFilter("error", warnStr("exact"), PyExc_Warning, Py_None, 0) })},
		{"_warnings.warn('exact', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "exact")},
		{"_warnings.warn('exactly', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "exactly")},
		{"_warnings.filters.__setitem__(0, ('error', Prefix('mat'), Warning, None, 0))",
			func(w *warnTest) string {
				return w.setFilter(warnFilter("error", w.matcher, PyExc_Warning, Py_None, 0))
			}},
		{"_warnings.warn('match me', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "match me")},
		{"_warnings.warn('no match', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "no match")},
		// Bad filters.
		{"_warnings.filters.__setitem__(0, ('bogus', None, Warning, None, 0))",
			set(func() Value { return warnFilter("bogus", Py_None, PyExc_Warning, Py_None, 0) })},
		{"_warnings.warn('x1', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "x1")},
		{"_warnings.filters.__setitem__(0, 'not a tuple')",
			set(func() Value { return warnStr("not a tuple") })},
		{"_warnings.warn('x2', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "x2")},
		{"_warnings.filters.__setitem__(0, (1, None, Warning, None, 0))",
			set(func() Value { return PyTuple_Pack(MakeInt(1), Py_None, typeValue(PyExc_Warning), Py_None, MakeInt(0)) })},
		{"_warnings.warn('x3', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "x3")},
		{"_warnings.filters.__setitem__(0, ('error', None, Warning, None, 'x'))",
			set(func() Value {
				return PyTuple_Pack(warnStr("error"), Py_None, typeValue(PyExc_Warning), Py_None, warnStr("x"))
			})},
		{"_warnings.warn('x4', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "x4")},
		{"_warnings.filters.__setitem__(0, ('error', 5, Warning, None, 0))",
			set(func() Value { return warnFilter("error", MakeInt(5), PyExc_Warning, Py_None, 0) })},
		{"_warnings.warn('x5', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "x5")},
		{"_warnings.filters.__setitem__(0, ('error', None, 5, None, 0))",
			set(func() Value { return warnFilter("error", Py_None, nil, Py_None, 0) })},
		{"_warnings.warn('x6', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "x6")},
		{"_warnings.filters.__setitem__(0, ('ignore', None, UnicodeWarning, None, 0))",
			set(func() Value { return warnFilter("ignore", Py_None, PyExc_UnicodeWarning, Py_None, 0) })},
		{"_warnings.filters.insert(1, (1, 2))",
			func(w *warnTest) string {
				return w.status(PyList_Insert(w.ts, w.attr("filters"), 1, PyTuple_Pack(MakeInt(1), MakeInt(2))))
			}},
		{"_warnings.warn('x7', RuntimeWarning, 100)", warnEx(&PyExc_RuntimeWarning, "x7")},
		{"_warnings.warn('x8', UnicodeWarning, 100)", warnEx(&PyExc_UnicodeWarning, "x8")},
	}
	runWarnSteps(t, steps)
}

// TestWarningsRegistries checks the registries of the warnings already
// shown: of the action "default" (each place once), "module" (each
// registry once) and "once" (once), and the clearing of a registry when
// the filters change.
func TestWarningsRegistries(t *testing.T) {
	explicit := func(text, filename string, lineno int, kws ...func(w *warnTest) warnKwarg) func(w *warnTest) string {
		return func(w *warnTest) string {
			var args []warnKwarg
			for _, kw := range kws {
				args = append(args, kw(w))
			}
			return w.result(w.warnExplicit(text, PyExc_UserWarning, filename, lineno, args...))
		}
	}
	reg := func(i int) func(w *warnTest) warnKwarg {
		return func(w *warnTest) warnKwarg { return warnKwarg{"registry", w.regs[i]} }
	}
	showReg := func(i int) func(w *warnTest) string {
		return func(w *warnTest) string { return w.result(w.regs[i]) }
	}
	callNoArgs := func(name string) func(w *warnTest) string {
		return func(w *warnTest) string { return w.result(w.call(name, nil)) }
	}
	d := func(w *warnTest) string { return w.status(PyErr_WarnEx(w.ts, PyExc_UserWarning, "d", 100)) }
	steps := []warnStep{
		// "default": once for each place (text, category, line number).
		{"_warnings.warn('d', UserWarning, 100)", d},
		{"_warnings.warn('d', UserWarning, 100)", d},
		{"sys.__dict__['__warningregistry__']",
			func(w *warnTest) string { return w.result(w.sysRegistry()) }},
		{"_warnings.warn_explicit('e', UserWarning, 'f.py', 1, registry=R[0])", explicit("e", "f.py", 1, reg(0))},
		{"_warnings.warn_explicit('e', UserWarning, 'f.py', 1, registry=R[0])", explicit("e", "f.py", 1, reg(0))},
		{"_warnings.warn_explicit('e', UserWarning, 'g.py', 2, registry=R[0])", explicit("e", "g.py", 2, reg(0))},
		{"R[0]", showReg(0)},
		// Without a registry, a warning is shown each time.
		{"_warnings.warn_explicit('e', UserWarning, 'f.py', 1)", explicit("e", "f.py", 1)},
		{"_warnings.warn_explicit('e', UserWarning, 'f.py', 1)", explicit("e", "f.py", 1)},
		// A change of the filters clears the registries.
		{"_warnings._acquire_lock()", callNoArgs("_acquire_lock")},
		{"_warnings._filters_mutated_lock_held()", callNoArgs("_filters_mutated_lock_held")},
		{"_warnings._release_lock()", callNoArgs("_release_lock")},
		{"_warnings.warn_explicit('e', UserWarning, 'f.py', 1, registry=R[0])", explicit("e", "f.py", 1, reg(0))},
		{"R[0]", showReg(0)},
		{"_warnings.warn('d', UserWarning, 100)", d},
		{"sys.__dict__['__warningregistry__']",
			func(w *warnTest) string { return w.result(w.sysRegistry()) }},
		// "module": once for each registry.
		{"_warnings.filters.insert(0, ('module', None, UserWarning, None, 0))",
			func(w *warnTest) string {
				return w.insertFilter(warnFilter("module", Py_None, PyExc_UserWarning, Py_None, 0))
			}},
		{"_warnings.warn_explicit('m', UserWarning, 'f.py', 1, registry=R[1])", explicit("m", "f.py", 1, reg(1))},
		{"_warnings.warn_explicit('m', UserWarning, 'f.py', 2, registry=R[1])", explicit("m", "f.py", 2, reg(1))},
		{"R[1]", showReg(1)},
		{"_warnings.warn_explicit('m', UserWarning, 'f.py', 3)", explicit("m", "f.py", 3)},
		{"_warnings.warn_explicit('m', UserWarning, 'f.py', 3)", explicit("m", "f.py", 3)},
		// "once": once, in _onceregistry where there is no registry, else
		// in the registry (as CPython does).
		{"_warnings.filters.__setitem__(0, ('once', None, UserWarning, None, 0))",
			func(w *warnTest) string {
				return w.setFilter(warnFilter("once", Py_None, PyExc_UserWarning, Py_None, 0))
			}},
		{"_warnings.warn_explicit('o', UserWarning, 'f.py', 1)", explicit("o", "f.py", 1)},
		{"_warnings.warn_explicit('o', UserWarning, 'g.py', 2)", explicit("o", "g.py", 2)},
		{"_warnings._onceregistry", func(w *warnTest) string { return w.result(w.attr("_onceregistry")) }},
		{"_warnings.warn_explicit('o', UserWarning, 'f.py', 1, registry=R[2])", explicit("o", "f.py", 1, reg(2))},
		{"_warnings.warn_explicit('o', UserWarning, 'h.py', 3, registry=R[2])", explicit("o", "h.py", 3, reg(2))},
		{"R[2]", showReg(2)},
		{"_warnings.warn('o', UserWarning, 100)",
			func(w *warnTest) string { return w.status(PyErr_WarnEx(w.ts, PyExc_UserWarning, "o", 100)) }},
		{"_warnings.warn('o', UserWarning, 100)",
			func(w *warnTest) string { return w.status(PyErr_WarnEx(w.ts, PyExc_UserWarning, "o", 100)) }},
		{"_warnings._onceregistry", func(w *warnTest) string { return w.result(w.attr("_onceregistry")) }},
	}
	runWarnSteps(t, steps)
}

// TestWarningsModule checks the _warnings module: its arguments, their
// errors, the lock, and its attributes.
func TestWarningsModule(t *testing.T) {
	type arg = func(w *warnTest) Value
	call := func(name string, args []arg, kws ...warnKwarg) func(w *warnTest) string {
		return func(w *warnTest) string {
			vals := make([]Value, len(args))
			for i, a := range args {
				vals[i] = a(w)
			}
			return w.result(w.call(name, vals, kws...))
		}
	}
	s := func(text string) arg { return func(*warnTest) Value { return warnStr(text) } }
	i := func(n int64) arg { return func(*warnTest) Value { return MakeInt(n) } }
	c := func(typ **TypeObject) arg { return func(*warnTest) Value { return typeValue(*typ) } }
	intType := func(*warnTest) Value { return typeValue(&PyLong_Type) }
	instance := func(typ **TypeObject, text string) arg {
		return func(w *warnTest) Value { return PyObject_CallOneArg(w.ts, typeValue(*typ), warnStr(text)) }
	}
	none := func(*warnTest) Value { return Py_None }
	emptyTuple := func(*warnTest) Value { return PyTuple_Pack() }
	attrOf := func(fn, name string) func(w *warnTest) string {
		return func(w *warnTest) string {
			f := w.attr(fn)
			if f.IsNULL() {
				return w.exception()
			}
			return w.result(PyObject_GetAttrString(w.ts, f, name))
		}
	}
	attr := func(name string) func(w *warnTest) string {
		return func(w *warnTest) string { return w.result(w.attr(name)) }
	}
	steps := []warnStep{
		{"_warnings.filters", attr("filters")},
		{"_warnings._defaultaction", attr("_defaultaction")},
		{"_warnings._onceregistry", attr("_onceregistry")},
		{"(type(_warnings._warnings_context).__name__, _warnings._warnings_context.name)",
			func(w *warnTest) string {
				v := w.attr("_warnings_context")
				if v.IsNULL() {
					return w.exception()
				}
				typeName := PyObject_GetAttrString(w.ts, typeValue(Py_TYPE(v)), "__name__")
				name := PyObject_GetAttrString(w.ts, v, "name")
				if typeName.IsNULL() || name.IsNULL() {
					return w.exception()
				}
				return w.result(PyTuple_Pack(typeName, name))
			}},
		{"sorted(k for k in _warnings.__dict__ if not k.startswith('__'))",
			func(w *warnTest) string {
				var names []string
				d := PyModule_GetDict(w.ts, w.mod)
				for _, k := range asList(PyDict_Keys(w.ts, d)).ObItem {
					if name := asStr(k).goString(); !strings.HasPrefix(name, "__") {
						names = append(names, name)
					}
				}
				sort.Strings(names)
				return "['" + strings.Join(names, "', '") + "']"
			}},
		{"_warnings.__doc__", attr("__doc__")},
		{"_warnings.warn.__doc__", attrOf("warn", "__doc__")},
		{"_warnings.warn.__text_signature__", attrOf("warn", "__text_signature__")},
		{"_warnings.warn.__module__", attrOf("warn", "__module__")},
		{"_warnings.warn_explicit.__doc__", attrOf("warn_explicit", "__doc__")},
		{"_warnings.warn_explicit.__text_signature__", attrOf("warn_explicit", "__text_signature__")},
		{"_warnings._acquire_lock.__doc__", attrOf("_acquire_lock", "__doc__")},
		{"_warnings._acquire_lock.__text_signature__", attrOf("_acquire_lock", "__text_signature__")},
		{"_warnings._release_lock.__text_signature__", attrOf("_release_lock", "__text_signature__")},
		{"_warnings._filters_mutated_lock_held.__text_signature__", attrOf("_filters_mutated_lock_held", "__text_signature__")},

		// warn
		{"_warnings.warn()", call("warn", nil)},
		{"_warnings.warn('x', 5)", call("warn", []arg{s("x"), i(5)})},
		{"_warnings.warn('x', int)", call("warn", []arg{s("x"), intType})},
		{"_warnings.warn('x', UserWarning, 'a')", call("warn", []arg{s("x"), c(&PyExc_UserWarning), s("a")})},
		{"_warnings.warn('x', UserWarning, 1, None, ())",
			call("warn", []arg{s("x"), c(&PyExc_UserWarning), i(1), none, emptyTuple})},
		{"_warnings.warn('x', skip_file_prefixes=[1])",
			func(w *warnTest) string {
				return w.result(w.call("warn", []Value{warnStr("x")}, warnKwarg{"skip_file_prefixes", listFromSlice([]Value{MakeInt(1)}).value()}))
			}},
		{"_warnings.warn('x', skip_file_prefixes=(1,))",
			func(w *warnTest) string {
				return w.result(w.call("warn", []Value{warnStr("x")}, warnKwarg{"skip_file_prefixes", PyTuple_Pack(MakeInt(1))}))
			}},
		{"_warnings.warn('x', bogus=1)",
			func(w *warnTest) string {
				return w.result(w.call("warn", []Value{warnStr("x")}, warnKwarg{"bogus", MakeInt(1)}))
			}},
		{"_warnings.warn(UserWarning('inst'), stacklevel=100)",
			func(w *warnTest) string {
				return w.result(w.call("warn", []Value{instance(&PyExc_UserWarning, "inst")(w)}, warnKwarg{"stacklevel", MakeInt(100)}))
			}},
		{"_warnings.warn(DeprecationWarning('dep'), UserWarning, 100)",
			call("warn", []arg{instance(&PyExc_DeprecationWarning, "dep"), c(&PyExc_UserWarning), i(100)})},
		{"_warnings.warn('sk', UserWarning, 100, skip_file_prefixes=('/no',))",
			func(w *warnTest) string {
				return w.result(w.call("warn", []Value{warnStr("sk"), typeValue(PyExc_UserWarning), MakeInt(100)},
					warnKwarg{"skip_file_prefixes", PyTuple_Pack(warnStr("/no"))}))
			}},
		{"_warnings.warn('src', UserWarning, 100, 'the source')",
			call("warn", []arg{s("src"), c(&PyExc_UserWarning), i(100), s("the source")})},

		// warn_explicit
		{"_warnings.warn_explicit()", call("warn_explicit", nil)},
		{"_warnings.warn_explicit('m', UserWarning, 1, 2)",
			call("warn_explicit", []arg{s("m"), c(&PyExc_UserWarning), i(1), i(2)})},
		{"_warnings.warn_explicit('m', UserWarning, 'f.py', 'x')",
			call("warn_explicit", []arg{s("m"), c(&PyExc_UserWarning), s("f.py"), s("x")})},
		{"_warnings.warn_explicit('m', UserWarning, 'f.py', 2**31)",
			call("warn_explicit", []arg{s("m"), c(&PyExc_UserWarning), s("f.py"), i(1 << 31)})},
		{"_warnings.warn_explicit('m', UserWarning, 'f.py', 1, registry=5)",
			call("warn_explicit", []arg{s("m"), c(&PyExc_UserWarning), s("f.py"), i(1)}, warnKwarg{"registry", MakeInt(5)})},
		{"_warnings.warn_explicit('m', UserWarning, 'f.py', 1, None)",
			call("warn_explicit", []arg{s("m"), c(&PyExc_UserWarning), s("f.py"), i(1), none})},
		{"_warnings.warn_explicit('dep', DeprecationWarning, 'f.py', 1, '__main__')",
			call("warn_explicit", []arg{s("dep"), c(&PyExc_DeprecationWarning), s("f.py"), i(1), s("__main__")})},
		{"_warnings.warn_explicit('m', UserWarning, 'orochi_no_such_file.py', 3)",
			call("warn_explicit", []arg{s("m"), c(&PyExc_UserWarning), s("orochi_no_such_file.py"), i(3)})},
		{"_warnings.warn_explicit('m', 5, 'f.py', 1)",
			call("warn_explicit", []arg{s("m"), i(5), s("f.py"), i(1)})},
		{"_warnings.warn_explicit(UserWarning('w'), None, 'f.py', 1)",
			call("warn_explicit", []arg{instance(&PyExc_UserWarning, "w"), none, s("f.py"), i(1)})},
		{"_warnings.warn_explicit('m', UserWarning, 'f.py', -1)",
			call("warn_explicit", []arg{s("m"), c(&PyExc_UserWarning), s("f.py"), i(-1)})},
		{"_warnings.warn_explicit('m', UserWarning, '', 1)",
			call("warn_explicit", []arg{s("m"), c(&PyExc_UserWarning), s(""), i(1)})},

		// The lock.
		{"_warnings._release_lock()", call("_release_lock", nil)},
		{"_warnings._filters_mutated_lock_held()", call("_filters_mutated_lock_held", nil)},
		{"_warnings._acquire_lock()", call("_acquire_lock", nil)},
		{"_warnings._acquire_lock()", call("_acquire_lock", nil)},
		{"_warnings._release_lock()", call("_release_lock", nil)},
		{"_warnings._filters_mutated_lock_held()", call("_filters_mutated_lock_held", nil)},
		{"_warnings.warn('locked', UserWarning, 100)", call("warn", []arg{s("locked"), c(&PyExc_UserWarning), i(100)})},
		{"_warnings._release_lock()", call("_release_lock", nil)},
		{"_warnings._release_lock()", call("_release_lock", nil)},
		{"_warnings._acquire_lock(1)", call("_acquire_lock", []arg{i(1)})},
	}
	runWarnSteps(t, steps)

	// The module_globals validation of 3.15: the type error names "a dict
	// or a frozendict".
	steps315 := []warnStep{
		{"_warnings.warn_explicit('m', UserWarning, 'f.py', 1, module_globals=5)",
			call("warn_explicit", []arg{s("m"), c(&PyExc_UserWarning), s("f.py"), i(1)}, warnKwarg{"module_globals", MakeInt(5)})},
	}
	runWarnStepsAs(t, steps315, runCPython)
}

// TestWarningsShowwarnmsg puts a module named warnings in sys.modules, as
// the warnings module of the standard library would be: the machinery then
// shows warnings with its _showwarnmsg and reads its filters,
// defaultaction and onceregistry.
func TestWarningsShowwarnmsg(t *testing.T) {
	fake := func(attrs ...func(w *warnTest) warnKwarg) func(w *warnTest) string {
		return func(w *warnTest) string {
			var kws []warnKwarg
			for _, a := range attrs {
				kws = append(kws, a(w))
			}
			return w.fakeWarnings(kws...)
		}
	}
	warningMessage := func(w *warnTest) warnKwarg { return warnKwarg{"WarningMessage", w.argsFn} }
	showwarnmsg := func(w *warnTest) warnKwarg { return warnKwarg{"_showwarnmsg", w.record} }
	attr := func(name string, v func(w *warnTest) Value) func(w *warnTest) warnKwarg {
		return func(w *warnTest) warnKwarg { return warnKwarg{name, v(w)} }
	}
	five := func(w *warnTest) Value { return MakeInt(5) }
	filters := func(fs ...func() Value) func(w *warnTest) Value {
		return func(w *warnTest) Value {
			items := make([]Value, len(fs))
			for i, f := range fs {
				items[i] = f()
			}
			return listFromSlice(items).value()
		}
	}
	errorAll := func() Value { return warnFilter("error", Py_None, PyExc_Warning, Py_None, 0) }
	onceAll := func() Value { return warnFilter("once", Py_None, PyExc_Warning, Py_None, 0) }
	warn := func(text string) func(w *warnTest) string {
		return func(w *warnTest) string { return w.result(w.warn(text, PyExc_UserWarning, 100)) }
	}
	popSeen := func(w *warnTest) string { return w.popSeen() }
	steps := []warnStep{
		{"fake_warnings(WarningMessage=lambda *a: a, _showwarnmsg=record)", fake(warningMessage, showwarnmsg)},
		{"_warnings.warn('x', UserWarning, 100)", warn("x")},
		{"seen.pop()", popSeen},
		{"_warnings.warn('y', UserWarning, 100, 'src')",
			func(w *warnTest) string {
				return w.result(w.call("warn", []Value{warnStr("y"), typeValue(PyExc_UserWarning), MakeInt(100), warnStr("src")}))
			}},
		{"seen.pop()", popSeen},
		{"_warnings.warn_explicit('z', RuntimeWarning, 'f.py', 7, registry=None)",
			func(w *warnTest) string {
				return w.result(w.warnExplicit("z", PyExc_RuntimeWarning, "f.py", 7, warnKwarg{"registry", Py_None}))
			}},
		{"seen.pop()", popSeen},
		{"fake_warnings(WarningMessage=lambda *a: a, _showwarnmsg=5)", fake(warningMessage, attr("_showwarnmsg", five))},
		{"_warnings.warn('a', UserWarning, 100)", warn("a")},
		{"fake_warnings(_showwarnmsg=record)", fake(showwarnmsg)},
		{"_warnings.warn('b', UserWarning, 100)", warn("b")},
		{"fake_warnings(WarningMessage=lambda *a: a, _showwarnmsg=record, filters=5)",
			fake(warningMessage, showwarnmsg, attr("filters", five))},
		{"_warnings.warn('c', UserWarning, 100)", warn("c")},
		{"fake_warnings(WarningMessage=lambda *a: a, _showwarnmsg=record, filters=[('error', None, Warning, None, 0)])",
			fake(warningMessage, showwarnmsg, attr("filters", filters(errorAll)))},
		{"_warnings.warn('d', UserWarning, 100)", warn("d")},
		{"fake_warnings(WarningMessage=lambda *a: a, _showwarnmsg=record, filters=[], defaultaction=5)",
			fake(warningMessage, showwarnmsg, attr("filters", filters()), attr("defaultaction", five))},
		{"_warnings.warn('e', UserWarning, 100)", warn("e")},
		{"fake_warnings(WarningMessage=lambda *a: a, _showwarnmsg=record, filters=[], defaultaction='error')",
			fake(warningMessage, showwarnmsg, attr("filters", filters()), attr("defaultaction", func(w *warnTest) Value { return warnStr("error") }))},
		{"_warnings.warn('f', UserWarning, 100)", warn("f")},
		{"fake_warnings(WarningMessage=lambda *a: a, _showwarnmsg=record, filters=[('once', None, Warning, None, 0)], onceregistry=5)",
			fake(warningMessage, showwarnmsg, attr("filters", filters(onceAll)), attr("onceregistry", five))},
		{"_warnings.warn_explicit('g', UserWarning, 'f.py', 1)",
			func(w *warnTest) string { return w.result(w.warnExplicit("g", PyExc_UserWarning, "f.py", 1)) }},
		{"fake_warnings(WarningMessage=lambda *a: a, _showwarnmsg=record, filters=[('once', None, Warning, None, 0)], onceregistry=R[3])",
			fake(warningMessage, showwarnmsg, attr("filters", filters(onceAll)), attr("onceregistry", func(w *warnTest) Value { return w.regs[3] }))},
		{"_warnings.warn_explicit('h', UserWarning, 'f.py', 1)",
			func(w *warnTest) string { return w.result(w.warnExplicit("h", PyExc_UserWarning, "f.py", 1)) }},
		{"_warnings.warn_explicit('h', UserWarning, 'g.py', 2)",
			func(w *warnTest) string { return w.result(w.warnExplicit("h", PyExc_UserWarning, "g.py", 2)) }},
		{"seen.pop()", popSeen},
		{"len(seen)", func(w *warnTest) string { return fmt.Sprint(len(w.seen)) }},
		{"R[3]", func(w *warnTest) string { return w.result(w.regs[3]) }},
		{"_warnings._onceregistry", func(w *warnTest) string { return w.result(w.attr("_onceregistry")) }},
		// Without the module, the machinery keeps the filters it read last.
		{"sys.modules.__setitem__('warnings', None)",
			func(w *warnTest) string {
				return w.status(PyDict_SetItemString(w.ts, w.ts.interp.modules.value(), "warnings", Py_None))
			}},
		{"_warnings.warn('i', UserWarning, 100)", warn("i")},
		{"_warnings.warn('i', UserWarning, 100)", warn("i")},
	}
	runWarnSteps(t, steps)
}

// TestWarningsCAPI compares the functions of the C API that the other
// tests do not call with their equivalents in _warnings.
func TestWarningsCAPI(t *testing.T) {
	mainName := "__main__"
	steps := []warnStep{
		{"_warnings.warn(\"n=42 ('r')\", UserWarning, 100)",
			func(w *warnTest) string {
				return w.status(PyErr_WarnFormat(w.ts, PyExc_UserWarning, 100, "%s=%d (%R)", "n", 42, warnStr("r")))
			}},
		{"_warnings.warn('plain', RuntimeWarning, 100)",
			func(w *warnTest) string { return w.status(PyErr_WarnFormat(w.ts, nil, 100, "plain")) }},
		{"_warnings.warn('with source', UserWarning, 100, 'source')",
			func(w *warnTest) string {
				return w.status(_PyErr_WarnFormat(w.ts, warnStr("source"), PyExc_UserWarning, 100, "with %s", "source"))
			}},
		{"_warnings.filters.insert(0, ('default', None, ResourceWarning, None, 0))",
			func(w *warnTest) string {
				return w.insertFilter(warnFilter("default", Py_None, PyExc_ResourceWarning, Py_None, 0))
			}},
		{"_warnings.warn('unclosed file', ResourceWarning, 100, 'obj')",
			func(w *warnTest) string {
				return w.status(PyErr_ResourceWarning(w.ts, warnStr("obj"), 100, "unclosed %s", "file"))
			}},
		{"_warnings.warn('fw', FutureWarning, 100)",
			func(w *warnTest) string { return w.status(PyErr_Warn(w.ts, PyExc_FutureWarning, "fw")) }},
		{"_warnings.warn_explicit('m', UserWarning, 'spam.py', 3)",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicit(w.ts, PyExc_UserWarning, "m", "spam.py", 3, nil, NULL))
			}},
		{"_warnings.warn_explicit('d', DeprecationWarning, 'spam.py', 4, '__main__')",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicit(w.ts, PyExc_DeprecationWarning, "d", "spam.py", 4, &mainName, NULL))
			}},
		{"_warnings.warn_explicit('d', DeprecationWarning, '__main__.py', 4)",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicit(w.ts, PyExc_DeprecationWarning, "d", "__main__.py", 4, nil, NULL))
			}},
		{"_warnings.warn_explicit('d', DeprecationWarning, 'abc.py', 4)",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicit(w.ts, PyExc_DeprecationWarning, "d", "abc.py", 4, nil, NULL))
			}},
		{"_warnings.warn_explicit('o', RuntimeWarning, 'f.py', 7)",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicitObject(w.ts, nil, warnStr("o"), warnStr("f.py"), 7, NULL, NULL))
			}},
		{"_warnings.warn_explicit('o', UserWarning, 'f.py', 7, None)",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicitObject(w.ts, PyExc_UserWarning, warnStr("o"), warnStr("f.py"), 7, Py_None, NULL))
			}},
		{"_warnings.warn_explicit('o', UserWarning, 'f.py', 8, registry=R[0])",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicitObject(w.ts, PyExc_UserWarning, warnStr("o"), warnStr("f.py"), 8, NULL, w.regs[0]))
			}},
		{"_warnings.warn_explicit('o', UserWarning, 'f.py', 8, registry=R[0])",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicit(w.ts, PyExc_UserWarning, "o", "f.py", 8, nil, w.regs[0]))
			}},
		{"R[0]", func(w *warnTest) string { return w.result(w.regs[0]) }},
		{"_warnings.warn_explicit('n=5', UserWarning, 'fmt.py', 2)",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicitFormat(w.ts, PyExc_UserWarning, "fmt.py", 2, nil, NULL, "n=%d", 5))
			}},
		// The module of a file name: the name without ".py"; "<unknown>"
		// for the empty name.
		{"_warnings.filters.insert(0, ('error', None, Warning, '<unknown>', 0))",
			func(w *warnTest) string {
				return w.insertFilter(warnFilter("error", Py_None, PyExc_Warning, warnStr("<unknown>"), 0))
			}},
		{"_warnings.warn_explicit('u', UserWarning, '', 1)",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicit(w.ts, PyExc_UserWarning, "u", "", 1, nil, NULL))
			}},
		{"_warnings.filters.insert(0, ('error', None, Warning, '', 0))",
			func(w *warnTest) string {
				return w.insertFilter(warnFilter("error", Py_None, PyExc_Warning, warnStr(""), 0))
			}},
		{"_warnings.warn_explicit('p', UserWarning, '.py', 1)",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicit(w.ts, PyExc_UserWarning, "p", ".py", 1, nil, NULL))
			}},
		{"_warnings.warn_explicit('p', UserWarning, 'x.pyc', 1)",
			func(w *warnTest) string {
				return w.status(PyErr_WarnExplicit(w.ts, PyExc_UserWarning, "p", "x.pyc", 1, nil, NULL))
			}},
		// "error" raises the warning: the message's class when the message
		// is a Warning.
		{"_warnings.filters.insert(0, ('error', None, UserWarning, None, 0))",
			func(w *warnTest) string {
				return w.insertFilter(warnFilter("error", Py_None, PyExc_UserWarning, Py_None, 0))
			}},
		{"_warnings.warn('e', UserWarning, 100)",
			func(w *warnTest) string { return w.status(PyErr_WarnEx(w.ts, PyExc_UserWarning, "e", 100)) }},
		{"_warnings.warn_explicit(UserWarning('inst'), RuntimeWarning, 'f.py', 9)",
			func(w *warnTest) string {
				msg := PyObject_CallOneArg(w.ts, typeValue(PyExc_UserWarning), warnStr("inst"))
				return w.status(PyErr_WarnExplicitObject(w.ts, PyExc_RuntimeWarning, msg, warnStr("f.py"), 9, NULL, NULL))
			}},
		{"_warnings.warn_explicit('e', UserWarning, 'f.py', 9, 'mod')",
			func(w *warnTest) string {
				mod := "mod"
				return w.status(PyErr_WarnExplicitFormat(w.ts, PyExc_UserWarning, "f.py", 9, &mod, NULL, "%s", "e"))
			}},
	}
	runWarnSteps(t, steps)
}

// TestWarningsContext checks the filters of the context variable
// _warnings._warnings_context: while it is set, its value's _filters
// list is searched in place of _warnings.filters, and a warning that no
// filter of it matches takes the default action.
func TestWarningsContext(t *testing.T) {
	// ctx is ctx(filters) of warnPrelude: a module whose _filters is
	// filters.
	ctx := func(w *warnTest, filters Value) Value {
		m := PyModule_New(w.ts, "ctx")
		if m.IsNULL() || PyObject_SetAttrString(w.ts, m, "_filters", filters) < 0 {
			return NULL
		}
		return m
	}
	var tokens []Value
	// set is ctx_set(v(w)), reset is ctx_reset().
	set := func(v func(w *warnTest) Value) func(w *warnTest) string {
		return func(w *warnTest) string {
			val := v(w)
			if val.IsNULL() {
				return w.exception()
			}
			tok := PyContextVar_Set(w.ts, w.attr("_warnings_context"), val)
			if tok.IsNULL() {
				return w.exception()
			}
			tokens = append(tokens, tok)
			return "ok"
		}
	}
	reset := func(w *warnTest) string {
		tok := tokens[len(tokens)-1]
		tokens = tokens[:len(tokens)-1]
		return w.status(PyContextVar_Reset(w.ts, w.attr("_warnings_context"), tok))
	}
	list := func(items ...Value) Value { return listFromSlice(items).value() }
	warn := func(text string, category **TypeObject) func(w *warnTest) string {
		return func(w *warnTest) string { return w.status(PyErr_WarnEx(w.ts, *category, text, 100)) }
	}
	runWarnSteps(t, []warnStep{
		{"_warnings._warnings_context.get(None)",
			func(w *warnTest) string {
				var v Value
				if PyContextVar_Get(w.ts, w.attr("_warnings_context"), Py_None, &v) < 0 {
					return w.exception()
				}
				return w.result(v)
			}},
		{"_warnings.filters.insert(0, ('error', None, RuntimeWarning, None, 0))",
			func(w *warnTest) string {
				return w.insertFilter(warnFilter("error", Py_None, PyExc_RuntimeWarning, Py_None, 0))
			}},
		{"ctx_set(ctx([('error', None, UserWarning, None, 0)]))",
			set(func(w *warnTest) Value {
				return ctx(w, list(warnFilter("error", Py_None, PyExc_UserWarning, Py_None, 0)))
			})},
		{"_warnings.warn('c1', UserWarning, 100)", warn("c1", &PyExc_UserWarning)},
		// The global filter for RuntimeWarning does not apply.
		{"_warnings.warn('c2', RuntimeWarning, 100)", warn("c2", &PyExc_RuntimeWarning)},
		{"ctx_reset()", reset},
		{"_warnings.warn('c3', RuntimeWarning, 100)", warn("c3", &PyExc_RuntimeWarning)},
		{"_warnings.warn('c4', UserWarning, 100)", warn("c4", &PyExc_UserWarning)},
		{"ctx_set(ctx([]))", set(func(w *warnTest) Value { return ctx(w, list()) })},
		{"_warnings.warn('c5', RuntimeWarning, 100)", warn("c5", &PyExc_RuntimeWarning)},
		{"ctx_set(ctx([('ignore', None, Warning, None, 0)]))",
			set(func(w *warnTest) Value {
				return ctx(w, list(warnFilter("ignore", Py_None, PyExc_Warning, Py_None, 0)))
			})},
		{"_warnings.warn_explicit('c6', UserWarning, 'f.py', 3)",
			func(w *warnTest) string { return w.result(w.warnExplicit("c6", PyExc_UserWarning, "f.py", 3)) }},
		{"ctx_reset()", reset},
		{"_warnings.warn_explicit('c7', UserWarning, 'f.py', 4)",
			func(w *warnTest) string { return w.result(w.warnExplicit("c7", PyExc_UserWarning, "f.py", 4)) }},
		{"ctx_reset()", reset},
		{"ctx_set(5)", set(func(*warnTest) Value { return MakeInt(5) })},
		{"_warnings.warn('c8', UserWarning, 100)", warn("c8", &PyExc_UserWarning)},
		{"ctx_reset()", reset},
		{"ctx_set(ctx((1, 2)))",
			set(func(w *warnTest) Value { return ctx(w, PyTuple_Pack(MakeInt(1), MakeInt(2))) })},
		{"_warnings.warn('c9', UserWarning, 100)", warn("c9", &PyExc_UserWarning)},
		{"ctx_reset()", reset},
		{"ctx_set(ctx([5]))", set(func(w *warnTest) Value { return ctx(w, list(MakeInt(5))) })},
		{"_warnings.warn('c10', UserWarning, 100)", warn("c10", &PyExc_UserWarning)},
		{"ctx_reset()", reset},
		{"_warnings.warn('c11', RuntimeWarning, 100)", warn("c11", &PyExc_RuntimeWarning)},
		{"_warnings._warnings_context.get(None)",
			func(w *warnTest) string {
				var v Value
				if PyContextVar_Get(w.ts, w.attr("_warnings_context"), Py_None, &v) < 0 {
					return w.exception()
				}
				return w.result(v)
			}},
	})
}

// TestWarningsSourceLine checks the line of the source file that
// show_warning writes under a warning (with _Py_DisplaySourceLine): without
// its indentation, from a file with a coding cookie, and none for lines that
// the file does not have or for a directory. show_warning reads the file with
// the module io, so the program runs in an interpreter with the import system.
func TestWarningsSourceLine(t *testing.T) {
	dir := t.TempDir()
	mod := filepath.Join(dir, "mod.py")
	latin := filepath.Join(dir, "latin.py")
	if err := os.WriteFile(mod, []byte("first\n  \t  second line  \nthird\n\x0c\tfourth\r\nfifth"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(latin, []byte("# -*- coding: latin-1 -*-\nx = \"\xe9t\xe9\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var src strings.Builder
	src.WriteString(warnPrelude)
	add := func(text, filename string, lineno int) {
		fmt.Fprintf(&src, "step(lambda: _warnings.warn_explicit(%q, UserWarning, %q, %d))\n", text, filename, lineno)
	}
	for _, n := range []int{1, 2, 3, 4, 5, 6, 0, -1} {
		add(fmt.Sprintf("m%d", n), mod, n)
	}
	add("lat", latin, 2)
	add("dir", dir, 1)
	checkSameAsCPython(t, src.String())
}

// TestWarningsLoaderSource checks the source lines that warn_explicit
// gets from the loader of module_globals (get_source_line, through
// importlib._bootstrap_external._bless_my_loader), and its errors, against
// CPython's.
func TestWarningsLoaderSource(t *testing.T) {
	checkSameAsCPython(t, `import sys
sys.modules['warnings'] = None
import _warnings
class Loader:
    def get_source(self, name):
        print('get_source', name)
        return 'line one\n \t  line two  \nline three\n'
class NoSource:
    pass
class Spec:
    def __init__(self, loader):
        self.loader = loader
def show(f):
    try:
        r = f()
    except BaseException as e:
        print(type(e).__name__, e)
    else:
        print('->', r)
g = {'__name__': 'fake', '__loader__': Loader(), '__spec__': None}
g['__spec__'] = Spec(g['__loader__'])
show(lambda: _warnings.warn_explicit('with source', UserWarning, 'fake.py', 2, module_globals=g))
show(lambda: _warnings.warn_explicit('last', UserWarning, 'fake.py', 3, module_globals=g))
show(lambda: _warnings.warn_explicit('past the end', UserWarning, 'fake.py', 7, module_globals=g))
show(lambda: _warnings.warn_explicit('empty', UserWarning, 'fake.py', 1, module_globals={}))
show(lambda: _warnings.warn_explicit('no name', UserWarning, 'fake.py', 1,
                                     module_globals={'__loader__': g['__loader__'], '__spec__': g['__spec__']}))
n = NoSource()
show(lambda: _warnings.warn_explicit('no get_source', UserWarning, 'fake.py', 1,
                                     module_globals={'__name__': 'n', '__loader__': n, '__spec__': Spec(n)}))
show(lambda: _warnings.warn_explicit('spec None', UserWarning, 'fake.py', 1,
                                     module_globals={'__name__': 'n', '__spec__': None}))
`)
}

// TestWarningsUnawaitedCoroutine checks that _PyErr_WarnUnawaitedCoroutine
// hands the coroutine to warnings._warn_unawaited_coroutine.
func TestWarningsUnawaitedCoroutine(t *testing.T) {
	w := newWarnTest(t)
	if got := w.fakeWarnings(warnKwarg{"_warn_unawaited_coroutine", w.record}); got != "ok" {
		t.Fatal(got)
	}
	coro := warnStr("the coroutine")
	_PyErr_WarnUnawaitedCoroutine(w.ts, coro)
	if PyErr_Occurred(w.ts) != nil {
		t.Fatalf("exception set: %s", w.exception())
	}
	if len(w.seen) != 1 || !Is(w.seen[0], coro) {
		t.Errorf("_warn_unawaited_coroutine got %d calls, want 1 with the coroutine", len(w.seen))
	}
	if w.stderr.Len() != 0 {
		t.Errorf("stderr: %q", w.stderr.String())
	}
}

// TestWarningsUnawaitedFallback checks the warnings that
// _PyErr_WarnUnawaitedCoroutine and _PyErr_WarnUnawaitedAgenMethod raise
// themselves (when the warnings module cannot be imported) against
// CPython's. CPython calls them when it finalizes an unawaited coroutine or
// awaitable of an async generator, in the frame that drops it; here they
// are called from Go, where no frame runs, so their warnings are
// attributed to <sys> line 0, and the test compares the rest of the line.
func TestWarningsUnawaitedFallback(t *testing.T) {
	src := `import sys
sys.modules['warnings'] = None
async def co(): pass
def outer():
    async def inner(): pass
    return inner()
async def ag():
    yield 1
c = co()
del c
c = outer()
del c
a = ag()
m = a.asend(None)
del m
m = a.athrow(ValueError)
del m
m = a.aclose()
del m
`
	_, stderr, status := runCPythonFull(t, src)
	if status != 0 {
		t.Fatalf("CPython: exit status %d:\n%s", status, stderr)
	}
	var want strings.Builder
	for _, line := range strings.SplitAfter(stderr, "\n") {
		if line == "" {
			continue
		}
		_, msg, ok := strings.Cut(line, ": ")
		if !ok || !strings.HasPrefix(line, "<string>:") {
			t.Fatalf("CPython wrote %q", line)
		}
		want.WriteString("<sys>:0: " + msg)
	}

	w := newWarnTest(t)
	ts := w.ts
	g := newDict().value()
	if PyDict_SetItemString(ts, g, "__builtins__", newDict().value()) < 0 ||
		PyRun_StringFlags(ts, []byte(`async def co(): pass
def outer():
    async def inner(): pass
    return inner()
async def ag():
    yield 1
c1 = co()
c2 = outer()
a = ag()
`), Py_file_input, g, g, nil).IsNULL() {
		t.Fatalf("making the coroutines: %s", w.exception())
	}
	item := func(name string) Value { return PyDict_GetItemString(ts, g, name) }
	_PyErr_WarnUnawaitedCoroutine(ts, item("c1"))
	_PyErr_WarnUnawaitedCoroutine(ts, item("c2"))
	agen := cast[PyAsyncGenObject](item("a").O)
	for _, m := range []string{"asend", "athrow", "aclose"} {
		_PyErr_WarnUnawaitedAgenMethod(ts, agen, warnStr(m))
	}
	if PyErr_Occurred(ts) != nil {
		t.Errorf("exception set: %s", w.exception())
	}
	if got := w.stderr.String(); got != want.String() {
		t.Errorf("stderr:\n got:  %q\n want: %q", got, want.String())
	}
}

// TestWarningsFini checks that _PyWarnings_Fini clears the warnings state
// of the interpreter and that _PyWarnings_InitState makes it again, with
// the default filters, after which warnings work as before.
func TestWarningsFini(t *testing.T) {
	w := newWarnTest(t)
	ts := w.ts
	st := &ts.interp.warnings
	before := w.result(st.filters)
	_PyWarnings_Fini(ts.interp)
	if !st.filters.IsNULL() || !st.onceRegistry.IsNULL() || !st.defaultAction.IsNULL() || !st.context.IsNULL() {
		t.Fatal("_PyWarnings_Fini left the state")
	}
	if _PyWarnings_InitState(ts) < 0 {
		t.Fatalf("_PyWarnings_InitState: %s", w.exception())
	}
	if after := w.result(st.filters); after != before {
		t.Errorf("filters after _PyWarnings_InitState: %s, want %s", after, before)
	}
	if rc := PyErr_WarnEx(ts, PyExc_UserWarning, "again", 1); rc != 0 {
		t.Fatalf("PyErr_WarnEx: %d, %s", rc, w.exception())
	}
	if got, want := w.stderr.String(), "<sys>:0: UserWarning: again\n"; got != want {
		t.Errorf("stderr: %q, want %q", got, want)
	}
}

// TestWarningsFromPython runs a program whose code makes the interpreter
// warn (the compiler, about an invalid escape sequence, and float(), about
// a __float__ that returns a subclass of float), and compares what it
// writes with CPython's. CPython shows these warnings with the warnings
// module, which writes the same lines here: their file is <string>, whose
// lines neither shows.
func TestWarningsFromPython(t *testing.T) {
	checkSameAsCPython(t, `class F(float): pass
class C:
    def __float__(self): return F(1.0)
def f():
    return float(C())
f()
f()
x = '\d'
for i in range(2):
    float(C())
print(sorted(k[2] for k in __warningregistry__ if k != 'version'))
`)
}

// TestCompileWarningHandlerRaises: an exception that the handler of a warning
// of the parser or the compiler raises is what compile() raises, where the
// parser made a SyntaxError of any exception for an invalid escape sequence.
func TestCompileWarningHandlerRaises(t *testing.T) {
	checkSameAsCPython(t, `import warnings
def show(msg):
    raise KeyError(msg.lineno)
warnings._showwarnmsg = show
for action in 'always', 'error':
    warnings.simplefilter(action)
    for src in '"\\d"', 'f"\\d"', 'b"\\d"', '"\\777"', '1 is 1', '0in x', 'def f():\n  try: pass\n  finally: return':
        try:
            compile(src, 'x', 'exec')
        except Exception as e:
            print(action, repr(src), type(e).__name__, e)
`)
}

// TestWarningsFrames runs warnings raised from Python code, whose stack
// levels go through frames (internal frames of importlib, frames skipped by
// skip_file_prefixes, levels past all frames), with registries and modules
// from the globals of frames, and compares what the program writes with
// CPython's.
func TestWarningsFrames(t *testing.T) {
	checkSameAsCPython(t, `import sys
sys.modules['warnings'] = None
import _warnings
def f(level):
    _warnings.warn('level %d' % level, UserWarning, level)
f(0)
f(1)
f(2)
f(3)
f(-5)
_warnings.warn('top')
_warnings.warn('top')
def g():
    _warnings.warn('skipped', UserWarning, 1, skip_file_prefixes=('<str',))
g()
def g2():
    _warnings.warn('not skipped', UserWarning, 1, skip_file_prefixes=('nomatch',))
g2()
exec(compile("f(2)", "<frozen importlib._bootstrap>", "exec"))
def h():
    exec(compile("_warnings.warn('internal', UserWarning, 2)", "<frozen importlib._bootstrap_external>", "exec"))
h()
class M:
    def __init__(self, name):
        self.name = name
    def match(self, s):
        return s == self.name
def error_for(module):
    _warnings._acquire_lock()
    try:
        _warnings.filters.insert(0, ('error', None, UserWarning, M(module), 0))
        _warnings._filters_mutated_lock_held()
    finally:
        _warnings._release_lock()
def show(code, g):
    try:
        exec(code, g)
    except UserWarning as e:
        print('raised', e)
    else:
        print('no error')
    print(list(g.get('__warningregistry__', ())))
error_for('mod2')
show("_warnings.warn('in mod2')", {'__name__': 'mod2', '_warnings': _warnings})
show("_warnings.warn('in mod3')", {'__name__': 'mod3', '_warnings': _warnings})
error_for('<string>')
show("_warnings.warn('no name')", {'_warnings': _warnings})
show(compile("_warnings.warn('other file')", "no_such_file_for_warnings.py", "exec"), {'__name__': 'mod4', '_warnings': _warnings})
f(1)
print(list(__warningregistry__))
print(list(sys.__warningregistry__))
`)
}

// TestLateWarnings: a warning about an object that the program has dropped comes
// when Go's collector has found the object, in whatever code runs then. It adds no
// name to the globals of that code, which may just go through them (CPython warns
// where the object is dropped, before the loop), and is shown once for each line.
func TestLateWarnings(t *testing.T) {
	checkSameAsCPython(t, `import gc, sys, warnings, weakref

shown = []
def show(message, category, filename, lineno, file=None, line=None):
    shown.append(category.__name__ + ' ' + str(message).split(' at 0x')[0])

module = """
import gc, warnings, weakref
def go(names):
    n = 0
    for name in names:
        gc.collect()
        n += 1
    return n
"""

def case(label, source, names=None, **more):
    g = {'__name__': 'm', **more}
    exec(module + source, g)
    g['drop']()
    if names is None:
        names = g
    try:
        print(label, g['go'](names) == len(names), shown)
    except RuntimeError as e:
        print(label, e)
    shown.clear()
    return g

FILE = """
def drop():
    open('/dev/null')
"""
DEL = """
class C:
    def __del__(self):
        warnings.warn('deleted', UserWarning, stacklevel=LEVEL)
def drop():
    C()
"""
CALLBACK = """
class C: pass
def callback(ref):
    warnings.warn('called back', UserWarning, stacklevel=2)
def drop():
    global ref
    c = C()
    ref = weakref.ref(c, callback)
    del c
"""
COROUTINE = """
async def co(): pass
def drop():
    co()
"""
TWICE = """
def drop():
    for i in range(2):
        open('/dev/null')
        gc.collect()
    warnings.simplefilter('default')
    for i in range(2):
        open('/dev/null')
        gc.collect()
"""

def texts(registry):
    return sorted(key[0].split(' at 0x')[0] for key in registry if key != 'version')

case('ignored file', FILE)
with warnings.catch_warnings():
    warnings.simplefilter('default')
    warnings.showwarning = show
    case('file', FILE)
    case('__del__', DEL, LEVEL=2)
    case('no frame', DEL, vars(sys), LEVEL=100)
    case('callback', CALLBACK)
    case('coroutine', COROUTINE)
    case('twice', TWICE)
    # The registry of a module that has one, and that of the finalizer's own code.
    for source in FILE, CALLBACK, COROUTINE:
        g = case('registry', source, __warningregistry__={})
        print(texts(g['__warningregistry__']))
    g = case('own frame', DEL, LEVEL=1, __warningregistry__={})
    print(texts(g['__warningregistry__']))
    # An ordinary warning makes the registry of its module.
    g = {'__name__': 'm', 'warnings': warnings}
    exec("warnings.warn('at once')", g)
    print(texts(g['__warningregistry__']), shown)
    shown.clear()

    # A registry belongs to its globals, not to the file or the code. The objects are
    # dropped and collected on one line.
    class C:
        def __del__(self):
            warnings.warn('deleted', UserWarning, stacklevel=2)
    drop = "x = C(); del x; gc.collect(); gc.collect()"
    code = compile(drop, 'one.py', 'exec')
    names = {'C': C, 'gc': gc, 'warnings': warnings}
    for g in dict(names), dict(names), dict(names):
        exec(compile(drop, 'one.py', 'exec'), g)
        exec(code, g)
        print('globals', shown)
    # A warning that is not late finds what a late one has shown.
    g = dict(names)
    exec(drop + "; warnings.warn('deleted', UserWarning); warnings.warn('other')", g)
    print(shown[3:], texts(g['__warningregistry__']))
`)
}

// TestLateRegistries: the registries of late warnings go with their globals, and all
// of them when too many of these stay alive.
func TestLateRegistries(t *testing.T) {
	st := &WarningsState{}
	for i := range 200 {
		g := asDict(PyDict_New())
		registry := st.lateRegistry(g)
		if !Is(registry, st.lateRegistry(g)) {
			t.Fatal("two registries for the same globals")
		}
		if i%2 == 0 {
			if !Is(registry, st.takeLateRegistry(g)) || Is(registry, st.lateRegistry(g)) {
				t.Fatal("the registry was not taken")
			}
		}
		if i%20 == 19 {
			runtime.GC()
		}
	}
	if n := len(st.lateRegistries); n > 60 {
		t.Errorf("%d registries, most of them of dead globals", n)
	}
	var alive []*DictObject
	most := 0
	for range 5 * maxLateRegistries {
		alive = append(alive, asDict(PyDict_New()))
		st.lateRegistry(alive[len(alive)-1])
		most = max(most, len(st.lateRegistries))
	}
	if most < maxLateRegistries || most > 2*maxLateRegistries+16 {
		t.Errorf("at most %d registries, want about %d", most, maxLateRegistries)
	}
	runtime.KeepAlive(alive)
}

// TestFStringInvalidEscape: a backslash that ends the literal part of an
// f-string before a replacement field (f'\{x}') is a backslash, with the
// SyntaxWarning of the tokenizer for "\{" (orochi raised TypeError), and
// the literal parts of an f-string warn about an invalid escape sequence as
// those of a plain string do (orochi gave no warning).
func TestFStringInvalidEscape(t *testing.T) {
	checkSameAsCPython(t, `import ast, warnings
for src in ["f'\\{3}'", "f'a\\{3}b'", "f'\\z{3}'", "f'\\z'", "f'a\\n{3}\\q'",
            "f'''x\n\\y{1}\n\\q'''", "f'\\{3}' '\\w' f'\\e'", "f'{1:\\{2}}'", "rf'\\z{1}'"]:
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        try:
            r = ast.dump(ast.parse(src))
        except SyntaxError as e:
            r = 'SyntaxError ' + str(e)
    print(repr(src), r)
    for x in w:
        print('  ', x.category.__name__, x.lineno, x.message)
    warnings.simplefilter('error')
    try:
        compile(src, 'x', 'exec')
    except SyntaxError as e:
        print('  error', e)
`)
}

// TestCompileStaticErrors: compile() raises the SyntaxErrors of the code
// generator for a keyword argument that a call or a class statement repeats
// and for a star-unpacking assignment with 256 or more targets before the
// starred one (orochi compiled the first, and made invalid bytecode of the
// second), and the position in the message of a malformed \N{} escape ends
// at the closing brace.
func TestCompileStaticErrors(t *testing.T) {
	checkSameAsCPython(t, `def t(src):
    try:
        compile(src, 'x', 'exec')
        print('ok')
    except SyntaxError as e:
        print(e.msg, e.lineno, e.offset, e.end_lineno, e.end_offset)
t('f(x=1, x=2)')
t('f(a, x=1, y=2, x=3, y=4)')
t('f(x=1, **k, x=2)')
t('f(*a, x=1, x=2)')
t('x.m(y=1,\n    y=2)')
t('class A(x=1, x=2): pass')
t('class A(*b, x=1, x=2): pass')
t('f(x=1, y=2, **k)')
for n in (255, 256, 300):
    t('(' + 'a,' * n + ' *d) = x')
    t('(*d, ' + 'a,' * n + ') = x')
t('for (' + 'a,' * 256 + ' *d) in x: pass')
t('[0 for (' + 'a,' * 256 + ' *d) in x]')
for src in ["'\\N{}'", "'\\N{'", "'\\N'", "'\\N{zz}'", "'\\Nx'", "'ab\\N{}cd'", "u'''\\N{}'''", "'\\N{LATIN SMALL LETTER A}'"]:
    t(src)
`)
}

// TestWarningsLoaderSource315 is the module_globals validation of
// warn_explicit of 3.15 in the loader-source setting: the type error names
// "a dict or a frozendict", and a frozendict is a valid module_globals.
func TestWarningsLoaderSource315(t *testing.T) {
	checkSameAsCPython(t, `import sys
sys.modules['warnings'] = None
import _warnings
class Loader:
    def get_source(self, name):
        print('get_source', name)
        return 'line one\n \t  line two  \nline three\n'
class Spec:
    def __init__(self, loader):
        self.loader = loader
def show(f):
    try:
        r = f()
    except BaseException as e:
        print(type(e).__name__, e)
    else:
        print('->', r)
g = {'__name__': 'fake', '__loader__': Loader(), '__spec__': None}
g['__spec__'] = Spec(g['__loader__'])
show(lambda: _warnings.warn_explicit('not a dict', UserWarning, 'fake.py', 1, module_globals=5))
show(lambda: _warnings.warn_explicit('with source', UserWarning, 'fake.py', 2, module_globals=frozendict(g)))
`)
}
