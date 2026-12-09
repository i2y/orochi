package vm

// Tests of context.go and contextvarsmodule.go: Python programs that use
// the _contextvars module run with orochi and with CPython 3.14, whose
// outputs must be the same. hamt_test.go tests hamt.go with the runner of
// this file.

import (
	"bytes"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// contextStartupImports reports whether the start-up installs the import
// system, so that a program run by runOrochi imports what the programs of
// these tests import.
var contextStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import _contextvars, _thread, _weakref, gc, sys\n" +
		"assert repr(_contextvars.Token.MISSING) == '<Token.MISSING>'\n")
	return status == 0
})

// checkContextProgram runs src, which imports _contextvars and maybe
// _thread, _weakref, gc and sys, with orochi and with CPython 3.14 and
// fails the test when their standard output or error differ.
//
// orochi: the start-up does not install the import system yet (see the
// top of pylifecycle.go), so an import statement finds only the modules in
// sys.modules. Until it does, the orochi run is runContextProgram's; once
// the start-up imports them, the test is checkSameAsCPython's.
func checkContextProgram(t *testing.T, src string) {
	t.Helper()
	if contextStartupImports() {
		checkSameAsCPython(t, src)
		return
	}
	checkContextProgramInProcess(t, src)
}

// checkContextProgramInProcess is checkContextProgram with the orochi
// run always runContextProgram's, for the programs that import CPython's
// test modules _testcapi and _testinternalcapi, of which the run has the
// functions that the programs use.
func checkContextProgramInProcess(t *testing.T, src string) {
	t.Helper()
	wantOut, wantErr, _ := runCPythonFull(t, src)
	gotOut, gotErr := runContextProgram(t, src)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runContextProgram runs src in the __main__ module of a new interpreter
// whose sys.modules has _contextvars, _thread, _weakref and gc, and
// _testinternalcapi and _testcapi with the functions of CPython's that the
// programs use (contextTestModules), and returns what it wrote to the
// standard output and error. A panic of the interpreter fails the test.
func runContextProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var failure string
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
			return
		}
		testinternalcapi, testcapi := contextTestModules()
		for _, m := range []struct {
			name string
			init func(*ThreadState) Value
		}{
			{"_contextvars", PyInit__contextvars},
			{"_thread", PyInit__thread},
			{"_weakref", PyInit__weakref},
			{"gc", PyInit_gc},
			{"_testinternalcapi", func(ts *ThreadState) Value { return PyModule_FromDef(ts, testinternalcapi) }},
			{"_testcapi", func(ts *ThreadState) Value { return PyModule_FromDef(ts, testcapi) }},
		} {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = fmt.Sprintf("module %s: %s", m.name, formatExceptionForPanic(ts))
				return
			}
		}
		PyRun_SimpleStringFlags(ts, []byte(src), nil)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// contextTestModules returns the definitions of the run's _testinternalcapi
// module, with hamt() of Modules/_testinternalcapi.c, and _testcapi module,
// with the functions of the context watchers of
// Modules/_testcapi/watchers.c, whose state is the run's.
func contextTestModules() (*PyModuleDef, *PyModuleDef) {
	new_hamt := func(ts *ThreadState, self Value) Value {
		return _PyContext_NewHamtForTests(ts)
	}
	testinternalcapi := &PyModuleDef{
		MName: "_testinternalcapi",
		MMethods: []PyMethodDef{
			{MlName: "hamt", MlMeth: methNoargs(new_hamt), MlFlags: METH_NOARGS},
		},
	}

	// Test contexct object watchers
	const NUM_CONTEXT_WATCHERS = 2
	context_watcher_ids := [NUM_CONTEXT_WATCHERS]int{-1, -1}
	var context_switches [NUM_CONTEXT_WATCHERS]Value

	handle_context_watcher_event := func(ts *ThreadState, which_watcher int, event PyContextEvent, ctx Value) int {
		if event == Py_CONTEXT_SWITCHED {
			PyList_Append(ts, context_switches[which_watcher], ctx)
		} else {
			return -1
		}
		return 0
	}
	first_context_watcher_callback := func(ts *ThreadState, event PyContextEvent, ctx Value) int {
		return handle_context_watcher_event(ts, 0, event, ctx)
	}
	second_context_watcher_callback := func(ts *ThreadState, event PyContextEvent, ctx Value) int {
		return handle_context_watcher_event(ts, 1, event, ctx)
	}
	noop_context_event_handler := func(ts *ThreadState, event PyContextEvent, ctx Value) int {
		return 0
	}
	error_context_event_handler := func(ts *ThreadState, event PyContextEvent, ctx Value) int {
		PyErr_SetString(ts, PyExc_RuntimeError, "boom!")
		return -1
	}

	add_context_watcher := func(ts *ThreadState, self, which_watcher Value) Value {
		callbacks := []PyContext_WatchCallback{
			first_context_watcher_callback,
			second_context_watcher_callback,
			error_context_event_handler,
		}
		which_l := PyLong_AsLong(ts, which_watcher)
		if which_l < 0 || which_l >= int64(len(callbacks)) {
			PyErr_Format(ts, PyExc_ValueError, "invalid watcher %d", int(which_l))
			return NULL
		}
		watcher_id := PyContext_AddWatcher(ts, callbacks[which_l])
		if watcher_id < 0 {
			return NULL
		}
		if which_l >= 0 && which_l < NUM_CONTEXT_WATCHERS {
			context_watcher_ids[which_l] = watcher_id
			context_switches[which_l] = valueOf(PyList_New(0))
		}
		return PyLong_FromLong(int64(watcher_id))
	}

	clear_context_watcher := func(ts *ThreadState, self, watcher_id Value) Value {
		watcher_id_l := PyLong_AsLong(ts, watcher_id)
		if PyContext_ClearWatcher(ts, int(watcher_id_l)) < 0 {
			return NULL
		}
		// reset static events counters
		if watcher_id_l >= 0 {
			for i := 0; i < NUM_CONTEXT_WATCHERS; i++ {
				if int(watcher_id_l) == context_watcher_ids[i] {
					context_watcher_ids[i] = -1
					context_switches[i] = NULL
				}
			}
		}
		return Py_None
	}

	clear_context_stack := func(ts *ThreadState, self Value) Value {
		cts := contextThreadState(ts)
		if cts.context.IsNULL() {
			return Py_None
		}
		if cast[PyContext](cts.context.O).ctxPrev != nil {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"must first exit all non-base contexts")
			return NULL
		}
		cts.context = NULL
		return Py_None
	}

	get_context_switches := func(ts *ThreadState, self, watcher_id Value) Value {
		watcher_id_l := PyLong_AsLong(ts, watcher_id)
		if watcher_id_l < 0 || watcher_id_l >= NUM_CONTEXT_WATCHERS {
			PyErr_Format(ts, PyExc_ValueError, "invalid watcher %d", int(watcher_id_l))
			return NULL
		}
		if context_switches[watcher_id_l].IsNULL() {
			return valueOf(PyList_New(0))
		}
		return context_switches[watcher_id_l]
	}

	allocate_too_many_context_watchers := func(ts *ThreadState, self Value) Value {
		var watcher_ids [CONTEXT_MAX_WATCHERS + 1]int
		num_watchers := 0
		for i := 0; i < len(watcher_ids); i++ {
			watcher_id := PyContext_AddWatcher(ts, noop_context_event_handler)
			if watcher_id == -1 {
				break
			}
			watcher_ids[i] = watcher_id
			num_watchers++
		}
		exc := PyErr_GetRaisedException(ts)
		for i := 0; i < num_watchers; i++ {
			if PyContext_ClearWatcher(ts, watcher_ids[i]) < 0 {
				PyErr_FormatUnraisable(ts, "Exception ignored while "+
					"clearing context watcher")
				break
			}
		}
		if !exc.IsNULL() {
			PyErr_SetRaisedException(ts, exc)
			return NULL
		} else if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return Py_None
	}

	testcapi := &PyModuleDef{
		MName: "_testcapi",
		MMethods: []PyMethodDef{
			{MlName: "add_context_watcher", MlMeth: methO(add_context_watcher), MlFlags: METH_O},
			{MlName: "clear_context_watcher", MlMeth: methO(clear_context_watcher), MlFlags: METH_O},
			{MlName: "clear_context_stack", MlMeth: methNoargs(clear_context_stack), MlFlags: METH_NOARGS},
			{MlName: "get_context_switches", MlMeth: methO(get_context_switches), MlFlags: METH_O},
			{MlName: "allocate_too_many_context_watchers", MlMeth: methNoargs(allocate_too_many_context_watchers), MlFlags: METH_NOARGS},
		},
	}
	return testinternalcapi, testcapi
}

// contextPrelude imports the module and defines show(label, f), which
// prints repr(f()), or the type and message of the exception f raises,
// with the addresses in reprs masked (" at 0x?"), and names(it), the
// sorted names of the variables of it.
const contextPrelude = `import _contextvars
from _contextvars import Context, ContextVar, Token, copy_context

def mask(s):
    out = []
    i = 0
    while True:
        j = s.find(' at 0x', i)
        if j < 0:
            out.append(s[i:])
            return ''.join(out)
        k = j + 6
        while k < len(s) and s[k] in '0123456789abcdef':
            k += 1
        out.append(s[i:j] + ' at 0x?')
        i = k

def show(label, f):
    try:
        r = mask(repr(f()))
    except BaseException as e:
        print(label, '->', type(e).__name__ + ':', mask(str(e)))
    else:
        print(label, '->', r)

def names(it):
    return sorted(v.name for v in it)
`

// TestContextvarsModule compares the module, its types and their
// attributes, docstrings and text signatures.
func TestContextvarsModule(t *testing.T) {
	checkContextProgram(t, contextPrelude+`
print(_contextvars.__name__, repr(_contextvars.__doc__))
print(sorted(dir(_contextvars)))
f = _contextvars.copy_context
print(type(f).__name__, repr(f.__doc__), repr(f.__text_signature__), f.__self__ is _contextvars)
MISSING_TYPE = type(Token.MISSING)
for tp in (Context, ContextVar, Token, MISSING_TYPE):
    print(tp, tp.__name__, tp.__qualname__, tp.__module__, tp.__mro__)
    print(repr(tp.__doc__), repr(getattr(tp, '__text_signature__', '?')))
    print(tp.__basicsize__, tp.__itemsize__, tp.__weakrefoffset__, tp.__dictoffset__)
    print(tp.__flags__ & ((1 << 7) | (1 << 8) | (1 << 9) | (1 << 10) | (1 << 14)))
    print(sorted(tp.__dict__))
    for name in sorted(tp.__dict__):
        m = tp.__dict__[name]
        print(' ', name, type(m).__name__, repr(getattr(m, '__doc__', '?')), repr(getattr(m, '__text_signature__', '?')))
print(Context.__hash__, Token.__hash__, ContextVar.__hash__ is not None)
print(ContextVar[int], Token[str], ContextVar[int].__origin__ is ContextVar)
print(Token.MISSING, repr(Token.MISSING), Token.MISSING is Token.MISSING, Token.__dict__['MISSING'] is Token.MISSING)
show('Token.MISSING.x', lambda: Token.MISSING.x)
show('type(Token.MISSING)()', lambda: MISSING_TYPE())
show('hash(Token.MISSING)', lambda: type(hash(Token.MISSING)).__name__)
show('Token.MISSING == Token.MISSING', lambda: Token.MISSING == Token.MISSING)
for tp in (Context, ContextVar, Token, MISSING_TYPE):
    show('subclass ' + tp.__name__, lambda: type('X', (tp,), {}))
    show(tp.__name__ + '.x = 1', lambda: setattr(tp, 'x', 1))
show('Context.run.x', lambda: Context.run.x)
`)
}

// TestContextVarNew compares the creation of context variables and
// contexts, their names, hashes and reprs, and the errors of their
// arguments.
func TestContextVarNew(t *testing.T) {
	checkContextProgram(t, contextPrelude+`
show('ContextVar()', lambda: ContextVar())
show('ContextVar(1)', lambda: ContextVar(1))
show('ContextVar(None)', lambda: ContextVar(None))
show('ContextVar(b"a")', lambda: ContextVar(b'a'))
show("ContextVar('a', 1)", lambda: ContextVar('a', 1))
show("ContextVar('a', default=1, x=2)", lambda: ContextVar('a', default=1, x=2))
show("ContextVar(name='a')", lambda: ContextVar(name='a'))
show("ContextVar('a', default=1)", lambda: ContextVar('a', default=1))
show("ContextVar('a', default=None)", lambda: ContextVar('a', default=None))
show("ContextVar('', default='')", lambda: ContextVar('', default=''))
show("ContextVar('é\U0001f600', default='€')", lambda: ContextVar('é\U0001f600', default='€'))
c = ContextVar('aaa')
print(c.name, hash(c) != hash('aaa'), type(hash(c)).__name__, hash(c) == hash(c), c == c, c != ContextVar('aaa'))
show("c.name = 'bbb'", lambda: setattr(c, 'name', 'bbb'))
show('del c.name', lambda: delattr(c, 'name'))
show('c.x = 1', lambda: setattr(c, 'x', 1))
show('c.__dict__', lambda: c.__dict__)
show('c < c', lambda: c < c)
class weird_str(str):
    def __eq__(self, other):
        pass
show('ContextVar(weird_str())', lambda: ContextVar(weird_str()))
class bad_hash(str):
    def __hash__(self):
        raise ZeroDivisionError('no hash')
show('ContextVar(bad_hash())', lambda: ContextVar(bad_hash('x')))
class minus_one(str):
    def __hash__(self):
        return -1
show('ContextVar(minus_one())', lambda: type(hash(ContextVar(minus_one('x')))).__name__)
class sub(str):
    pass
c2 = ContextVar(sub('sub'))
print(type(c2.name).__name__, c2.name, mask(repr(c2)))
class bad_repr:
    def __repr__(self):
        raise ValueError('bad repr')
show('repr(bad default)', lambda: ContextVar('a', default=bad_repr()))
class bad_name_repr(str):
    def __repr__(self):
        raise ValueError('bad name repr')
show('repr(bad name)', lambda: ContextVar(bad_name_repr('a')))
lst = []
c3 = ContextVar('a', default=lst)
lst.append(c3)
print(mask(repr(c3)), mask(repr(lst)))
show('Context(1)', lambda: Context(1))
show('Context(1, a=1)', lambda: Context(1, a=1))
show('Context(a=1)', lambda: Context(a=1))
show('Context(**{})', lambda: len(Context(**{})))
show('Context()', lambda: Context())
show('Token()', lambda: Token())
show('Token(1, a=2)', lambda: Token(1, a=2))
show('hash(Context())', lambda: hash(Context()))
tok = c.set(1)
show('hash(tok)', lambda: hash(tok))
show('tok', lambda: tok)
c.reset(tok)
show('used tok', lambda: tok)
t2 = c3.set(2)
show('tok of a recursive default', lambda: t2)
print(Context() is not Context(), copy_context() is not copy_context())
import _weakref
ctx = Context()
r = _weakref.ref(ctx)
print(r() is ctx, _weakref.getweakrefcount(ctx))
show('_weakref.ref(c)', lambda: _weakref.ref(c))
show('_weakref.ref(tok)', lambda: _weakref.ref(tok))
show('_weakref.ref(Token.MISSING)', lambda: _weakref.ref(Token.MISSING))
`)
}

// TestContextMapping compares the mapping methods of contexts, their
// iterators and their errors.
func TestContextMapping(t *testing.T) {
	checkContextProgram(t, contextPrelude+`
ctx = Context()
show('ctx[1]', lambda: ctx[1])
show('1 in ctx', lambda: 1 in ctx)
show('ctx.get(1)', lambda: ctx.get(1))
show('ctx.get("a", 2)', lambda: ctx.get('a', 2))
show('ctx.get()', lambda: ctx.get())
show('ctx.get(1, 2, 3)', lambda: ctx.get(1, 2, 3))
show('ctx.get(key=1)', lambda: ctx.get(key=1))
show('ctx.keys(1)', lambda: ctx.keys(1))
show('ctx.items(1)', lambda: ctx.items(1))
show('ctx.values(a=1)', lambda: ctx.values(a=1))
show('ctx.copy(1)', lambda: ctx.copy(1))
show('ctx[ContextVar("z")]', lambda: ctx[ContextVar('z')])
show('len(ctx)', lambda: len(ctx))
show('list(ctx)', lambda: list(ctx))
show('list(ctx.items())', lambda: list(ctx.items()))
show('ctx.x = 1', lambda: setattr(ctx, 'x', 1))
show('ctx[1] = 2', lambda: ctx.__setitem__(1, 2))
vs = [ContextVar('v%02d' % i) for i in range(40)]
def fill():
    for i, v in enumerate(vs):
        v.set(i * 10)
ctx.run(fill)
print(len(ctx), names(ctx) == names(vs), names(ctx.keys()) == names(vs))
print(sorted((k.name, v) for k, v in ctx.items()))
print(sorted(ctx.values()))
for it in (iter(ctx), ctx.keys(), ctx.values(), ctx.items()):
    print(type(it).__name__, type(it).__module__, len(it), iter(it) is it)
    first = next(it)
    rest = list(it)
    print(len(it), len(rest) + 1)
    show('next(exhausted)', lambda: next(it))
    show('type(it)()', lambda: type(it)())
    show('hash(it)', lambda: type(hash(it)).__name__)
print(vs[0] in ctx, ContextVar('x') in ctx, ctx[vs[3]], ctx.get(vs[3]), ctx.get(vs[3], 'd'))
print(ctx.get(ContextVar('x')), ctx.get(ContextVar('x'), 5))
c2 = ctx.copy()
print(type(c2).__name__, c2 == ctx, c2 != ctx, c2 is ctx, len(c2))
print(ctx == Context(), ctx != Context(), ctx == 1, ctx != 1, Context() == Context())
show('ctx < c2', lambda: ctx < c2)
show('ctx <= 1', lambda: ctx <= 1)
c3 = Context()
def fill_but_one():
    for i, v in enumerate(vs[:-1]):
        v.set(i * 10)
    vs[-1].set('other')
c3.run(fill_but_one)
print(c3 == ctx, c3 != ctx, len(c3) == len(ctx))
# values compare with ==
c4 = Context()
c5 = Context()
c4.run(vs[0].set, 1)
c5.run(vs[0].set, 1.0)
print(c4 == c5)
class E:
    def __eq__(self, other):
        raise ValueError('cannot compare')
c4.run(vs[0].set, E())
show('c4 == c5', lambda: c4 == c5)
show('c4 != c5', lambda: c4 != c5)
cur = copy_context()
print(type(cur).__name__, len(cur))
`)
}

// TestContextRun compares Context.run: its arguments, nesting, the
// variables that the callable sets and the errors of entering a context
// twice.
func TestContextRun(t *testing.T) {
	checkContextProgram(t, contextPrelude+`
ctx = Context()
show('ctx.run()', lambda: ctx.run())
show('ctx.run(func=print)', lambda: ctx.run(func=print))
def func(*args, **kwargs):
    kwargs['spam'] = 'foo'
    args += ('bar',)
    return args, kwargs
class Callable:
    def __call__(self, *args, **kwargs):
        return func(*args, **kwargs)
for f in (func, Callable()):
    print(ctx.run(f))
    print(ctx.run(f, 1))
    print(ctx.run(f, a=2))
    print(ctx.run(f, 11, a=2))
    a = {}
    print(ctx.run(f, 11, **a), a)
print(ctx.run(len, [1, 2, 3]), ctx.run(sorted, [3, 1, 2], reverse=True))
ctx.run(print, 'x', 'y', sep='-')
show('ctx.run(1)', lambda: ctx.run(1))
def raiser(*args, **kwargs):
    1 / 0
show('ctx.run(raiser)', lambda: ctx.run(raiser))
show('ctx.run(raiser, 1, 2)', lambda: ctx.run(raiser, 1, 2))
show('ctx.run(raiser, 1, 2, a=123)', lambda: ctx.run(raiser, 1, 2, a=123))
print(len(ctx))

ctx1 = Context()
ctx2 = Context()
var = ContextVar('var')
def func2():
    print('func2', var.get(None))
def func1():
    print('func1', var.get(None))
    var.set('spam')
    ctx2.run(func2)
    print('func1', var.get(None))
    cur = copy_context()
    print(len(cur), cur[var])
    return cur
returned_ctx = ctx1.run(func1)
print(ctx1 == returned_ctx, returned_ctx[var], var in returned_ctx, returned_ctx is ctx1)
print(var.get(None), len(ctx2))

ctx = Context()
def func3():
    print(var.get(None))
    var.set('spam')
    1 / 0
show('ctx.run(func3)', lambda: ctx.run(func3))
print(var.get(None), ctx[var])

ctx = Context()
c = ContextVar('a', default=0)
def fun():
    print(c.get(), ctx.get(c))
    c.set(42)
    print(c.get(), ctx.get(c))
ctx.run(fun)

ctx = Context()
def again():
    show('ctx.run(again)', lambda: ctx.run(again))
    show('ctx.run(ctx.run, len)', lambda: ctx.run(ctx.run, len, ()))
ctx.run(again)
show('ctx.run(ctx.run, len)', lambda: ctx.run(ctx.run, len, ()))

# nested contexts and the current context
outer = Context()
inner = Context()
def in_inner():
    c.set('inner')
    return copy_context()
def in_outer():
    c.set('outer')
    got = inner.run(in_inner)
    print(c.get(), got[c], len(got))
    print(outer.run is not None)
    show('outer.run(len, [])', lambda: outer.run(len, []))
    return c.get()
print(outer.run(in_outer), c.get(), outer[c], inner[c])
print(outer.run(c.get), inner.run(c.get), Context().run(c.get))
# deep nesting
ctxs = [Context() for i in range(50)]
def nest(i):
    c.set(i)
    if i + 1 < len(ctxs):
        ctxs[i + 1].run(nest, i + 1)
    return c.get()
print(ctxs[0].run(nest, 0), [x[c] for x in ctxs][:5], [x[c] for x in ctxs][-3:], c.get())
`)
}

// TestContextVarGetSet compares ContextVar.get, set and reset, tokens and
// their errors.
func TestContextVarGetSet(t *testing.T) {
	checkContextProgram(t, contextPrelude+`
def isolated(f):
    return Context().run(f)

def getset_1():
    c = ContextVar('c')
    show('c.get()', lambda: c.get())
    print(c.get(None))
    t0 = c.set(42)
    print(c.get(), c.get(None), t0.old_value is t0.MISSING, t0.old_value is Token.MISSING, t0.var is c)
    t = c.set('spam')
    print(c.get(), c.get(None), t.old_value)
    print(c.reset(t))
    print(c.get(), c.get(None))
    c.set('spam2')
    show('c.reset(t)', lambda: c.reset(t))
    print(c.get())
    ctx1 = copy_context()
    print(c in ctx1)
    c.reset(t0)
    show('c.reset(t0)', lambda: c.reset(t0))
    print(c.get(None))
    print(c in ctx1, ctx1[c], ctx1.get(c, 'aa'), len(ctx1))
    print(list(ctx1.items()) == [(c, 'spam2')], list(ctx1.values()), list(ctx1.keys()) == [c], list(ctx1) == [c])
    ctx2 = copy_context()
    print(c in ctx2, ctx2.get(c, 'aa'), len(ctx2), list(ctx2))
    show('ctx2[c]', lambda: ctx2[c])
isolated(getset_1)

def getset_2():
    v1 = ContextVar('v1')
    v2 = ContextVar('v2')
    t1 = v1.set(42)
    show('v2.reset(t1)', lambda: v2.reset(t1))
    show('v2.reset(1)', lambda: v2.reset(1))
    show('v2.reset(None)', lambda: v2.reset(None))
    show('v2.reset(Token.MISSING)', lambda: v2.reset(Token.MISSING))
    show('v2.reset()', lambda: v2.reset())
    show('v2.reset(t1, t1)', lambda: v2.reset(t1, t1))
    show('v2.set()', lambda: v2.set())
    show('v2.set(1, 2)', lambda: v2.set(1, 2))
    show('v2.set(value=1)', lambda: v2.set(value=1))
    show('v2.get(1, 2)', lambda: v2.get(1, 2))
    show('v2.get(default=1)', lambda: v2.get(default=1))
    print(v1.get(), v1.reset(t1), v1.get(None))
isolated(getset_2)

def getset_3():
    c = ContextVar('c', default=42)
    ctx = Context()
    def fun():
        print(c.get())
        show('ctx[c]', lambda: ctx[c])
        print(ctx.get(c), ctx.get(c, 'spam'), c in ctx, list(ctx.keys()))
        t = c.set(1)
        print(list(ctx.keys()) == [c], ctx[c])
        c.reset(t)
        print(list(ctx.keys()))
        show('ctx[c]', lambda: ctx[c])
        print(c.get(), c.get(5))
    ctx.run(fun)
isolated(getset_3)

def getset_4():
    c = ContextVar('c', default=42)
    ctx = Context()
    tok = ctx.run(c.set, 1)
    show('c.reset(tok)', lambda: c.reset(tok))
    print(ctx.run(c.reset, tok), ctx.get(c), c.get())
isolated(getset_4)

def getset_5():
    c = ContextVar('c', default=42)
    c.set([])
    def fun():
        c.set([])
        c.get().append(42)
        print(c.get())
    copy_context().run(fun)
    print(c.get())
isolated(getset_5)

def copy_1():
    ctx1 = Context()
    c = ContextVar('c', default=42)
    def ctx1_fun():
        c.set(10)
        ctx2 = ctx1.copy()
        print(ctx2[c])
        c.set(20)
        print(ctx1[c], ctx2[c])
        ctx2.run(ctx2_fun)
        print(ctx1[c], ctx2[c])
    def ctx2_fun():
        print(c.get())
        c.set(30)
        print(c.get())
    ctx1.run(ctx1_fun)
copy_1()

def defaults():
    a = ContextVar('a')
    b = ContextVar('b', default=None)
    d = ContextVar('d', default='dflt')
    show('a.get()', lambda: a.get())
    show('a.get(None)', lambda: a.get(None))
    show('b.get()', lambda: b.get())
    show('d.get()', lambda: d.get())
    show('d.get("x")', lambda: d.get('x'))
    t = d.set('set')
    print(d.get(), d.get('x'), t.old_value)
    t2 = d.set('again')
    print(t2.old_value, d.get())
    d.reset(t2)
    d.reset(t)
    print(d.get(), d in copy_context())
    show('a.get() again', lambda: a.get())
isolated(defaults)

def tokens():
    c = ContextVar('c')
    tok = c.set(1)
    print(tok.var is c, tok.old_value is Token.MISSING, tok.MISSING is Token.MISSING)
    show('tok.var = 1', lambda: setattr(tok, 'var', 1))
    show('tok.old_value = 1', lambda: setattr(tok, 'old_value', 1))
    show('del tok.var', lambda: delattr(tok, 'var'))
    show('tok.x = 1', lambda: setattr(tok, 'x', 1))
    show('tok.__exit__()', lambda: tok.__exit__())
    show('tok.__exit__(1, 2)', lambda: tok.__exit__(1, 2))
    show('tok.__exit__(1, 2, 3, 4)', lambda: tok.__exit__(1, 2, 3, 4))
    show('tok.__exit__(a=1)', lambda: tok.__exit__(a=1))
    show('tok.__enter__(1)', lambda: tok.__enter__(1))
    print(tok.__enter__() is tok)
    show('tok.__exit__(None, None, None)', lambda: tok.__exit__(None, None, None))
    show('c.get()', lambda: c.get())
    show('tok.__exit__(None, None, None)', lambda: tok.__exit__(None, None, None))
    t2 = c.set(2)
    t3 = c.set(3)
    print(t3.old_value, mask(repr(t3)))
isolated(tokens)

def cm_with_default():
    c = ContextVar('c', default=42)
    with c.set(36) as tok:
        print(c.get(), type(tok).__name__)
    print(c.get())
isolated(cm_with_default)

def cm_without_default():
    c = ContextVar('c')
    with c.set(36):
        print(c.get())
    show('c.get()', lambda: c.get())
isolated(cm_without_default)

def cm_on_exception():
    c = ContextVar('c', default=42)
    def fun():
        with c.set(36):
            print(c.get())
            raise ValueError('custom exception')
    show('fun()', fun)
    print(c.get())
isolated(cm_on_exception)

def cm_reentrant():
    c = ContextVar('c', default=42)
    token = c.set(36)
    def fun():
        with token:
            with token:
                print(c.get())
    show('fun()', fun)
    print(c.get())
isolated(cm_reentrant)

def cm_multiple_set():
    c = ContextVar('c', default=42)
    with c.set(36):
        print(c.get())
        c.set(24)
        print(c.get())
        c.set(12)
        print(c.get())
    print(c.get())
isolated(cm_multiple_set)

def cm_explicit_reset_same():
    c = ContextVar('c', default=42)
    def fun():
        with c.set(36) as token:
            print(c.get())
            c.reset(token)
            print(c.get())
    show('fun()', fun)
    print(c.get())
isolated(cm_explicit_reset_same)

def cm_explicit_reset_another():
    c = ContextVar('c', default=42)
    with c.set(36):
        print(c.get())
        token = c.set(24)
        print(c.get())
        c.reset(token)
        print(c.get())
    print(c.get())
isolated(cm_explicit_reset_another)

def cm_other_context():
    c = ContextVar('c', default=42)
    ctx = Context()
    tok = ctx.run(c.set, 1)
    def fun():
        with tok:
            pass
    show('fun()', fun)
    print(ctx[c], tok.var is c)
isolated(cm_other_context)

# the cache of ContextVar.get across contexts
def cache():
    c = ContextVar('c', default='d')
    ctxs = [Context() for i in range(3)]
    for i, x in enumerate(ctxs):
        x.run(c.set, i)
    out = []
    for r in range(3):
        for x in ctxs:
            out.append(x.run(c.get))
        out.append(c.get())
    c.set('here')
    out.append(c.get())
    out.append(ctxs[0].run(c.get))
    out.append(c.get())
    print(out)
isolated(cache)
`)
}

// TestContextEqReentrant compares comparisons of contexts whose values'
// __eq__ or keys' __hash__ set a variable of one of them.
func TestContextEqReentrant(t *testing.T) {
	checkContextProgram(t, contextPrelude+`
var = ContextVar('v')
ctx1 = Context()
ctx2 = Context()
class ReentrantEq:
    def __eq__(self, other):
        ctx1.run(lambda: var.set(object()))
        return True
ctx1.run(var.set, ReentrantEq())
ctx2.run(var.set, object())
print(ctx1 == ctx2)
print(ctx1 == ctx2)

var = ContextVar('v')
ctx1 = Context()
ctx2 = Context()
class ReentrantHash:
    def __hash__(self):
        ctx1.run(lambda: var.set(object()))
        return 0
    def __eq__(self, other):
        return isinstance(other, ReentrantHash)
ctx1.run(var.set, ReentrantHash())
ctx2.run(var.set, ReentrantHash())
print(ctx1 == ctx2)

# a callable that enters the context it runs in again from __eq__
ctx = Context()
class Enter:
    def __eq__(self, other):
        show('ctx.run in __eq__', lambda: ctx.run(len, ()))
        return True
ctx.run(var.set, Enter())
other = Context()
other.run(var.set, Enter())
print(ctx == other)
ctx.run(lambda: print(ctx == other))
`)
}

// TestContextThreads compares the contexts of threads: a new thread starts
// without a context, and the cache of ContextVar.get is the thread's.
func TestContextThreads(t *testing.T) {
	checkContextProgram(t, contextPrelude+`
import _thread
cv = ContextVar('cv', default='dflt')
cv.set('main')
print(cv.get(), cv.get())
lock = _thread.allocate_lock()
lock.acquire()
out = []
def worker():
    try:
        out.append(cv.get())
        out.append(len(copy_context()))
        tok = cv.set('thread')
        out.append(cv.get())
        out.append(cv.get())
        ctx = copy_context()
        out.append(ctx[cv])
        cv.reset(tok)
        out.append(cv.get())
        out.append(Context().run(cv.get))
    except BaseException as e:
        out.append(repr(e))
    finally:
        lock.release()
_thread.start_new_thread(worker, ())
lock.acquire()
print(out, cv.get(), len(copy_context()))
main_ctx = copy_context()
lock2 = _thread.allocate_lock()
lock2.acquire()
res = []
def run_in():
    try:
        res.append(main_ctx.run(cv.get))
        res.append(cv.get())
    finally:
        lock2.release()
_thread.start_new_thread(run_in, ())
lock2.acquire()
print(res)
lock3 = _thread.allocate_lock()
lock3.acquire()
def enter_entered():
    try:
        main_ctx.run(lambda: res.append(1))
    except RuntimeError as e:
        res.append(mask(str(e)))
    finally:
        lock3.release()
def in_main_ctx():
    _thread.start_new_thread(enter_entered, ())
    lock3.acquire()
main_ctx.run(in_main_ctx)
print(res)
`)
}

// TestContextManyVars compares a context with thousands of variables, set
// and then reset in a shuffled order, which deletes them from the context's
// hamt (contextvar_del), with copies of the context taken on the way that
// must not change.
func TestContextManyVars(t *testing.T) {
	checkContextProgram(t, contextPrelude+`
class Rand:
    # A linear congruential generator, the same with orochi and CPython.
    def __init__(self, seed):
        self.x = seed
    def next(self, n):
        self.x = (self.x * 6364136223846793005 + 1442695040888963407) % (1 << 64)
        return (self.x >> 33) % n
    def shuffle(self, lst):
        for i in range(len(lst) - 1, 0, -1):
            j = self.next(i + 1)
            lst[i], lst[j] = lst[j], lst[i]

N = 3000
rand = Rand(7)
def main():
    vs = [ContextVar('v%04d' % i) for i in range(N)]
    toks = [v.set(i) for i, v in enumerate(vs)]
    ctx = copy_context()
    print(len(ctx), sum(ctx.values()), all(ctx[v] == i for i, v in enumerate(vs)))
    # setting again replaces the values and keeps the length
    toks2 = [v.set(-i) for i, v in enumerate(vs[::2])]
    cur = copy_context()
    print(len(cur), sum(cur.values()), ctx == cur, sum(ctx.values()))
    for v, t in zip(reversed(vs[::2]), reversed(toks2)):
        v.reset(t)
    print(copy_context() == ctx)
    order = list(range(N))
    rand.shuffle(order)
    snapshots = []
    bad = []
    for n, i in enumerate(order):
        vs[i].reset(toks[i])
        try:
            vs[i].get()
        except LookupError:
            pass
        else:
            bad.append(i)
        if n % 500 == 0:
            snap = copy_context()
            snapshots.append((snap, len(snap), sum(snap.values())))
            print(n, len(snap), vs[i] in snap, sorted(snap.values())[:5])
    print(len(copy_context()), bad)
    print([(len(s), l, sum(s.values()) == t) for s, l, t in snapshots])
    print(len(ctx), sum(ctx.values()), all(ctx[v] == i for i, v in enumerate(vs)))
    # variables with defaults, and the same names
    ws = [ContextVar('same', default=i) for i in range(1000)]
    toks = [w.set(i * 2) for i, w in enumerate(ws)]
    print(len(copy_context()), sum(w.get() for w in ws))
    for i in order:
        if i < 1000:
            ws[i].reset(toks[i])
    print(len(copy_context()), sum(w.get() for w in ws), names(copy_context()))
Context().run(main)
`)
}

// TestContextWatchers compares the context watchers through the functions
// of CPython's _testcapi: the tests of TestContextObjectWatchers in
// Lib/test/test_capi/test_watchers.py, with what they check printed.
func TestContextWatchers(t *testing.T) {
	checkContextProgramInProcess(t, contextPrelude+`
import _testcapi, sys

class context_watcher:
    def __init__(self, which_watcher):
        self.which_watcher = which_watcher
    def __enter__(self):
        self.wid = _testcapi.add_context_watcher(self.which_watcher)
        try:
            return _testcapi.get_context_switches(self.which_watcher)
        except ValueError:
            return None
    def __exit__(self, *exc):
        _testcapi.clear_context_watcher(self.wid)

def assert_event_counts(want_0, want_1):
    print('counts', len(_testcapi.get_context_switches(0)), len(_testcapi.get_context_switches(1)), want_0, want_1)

# test_context_object_events_dispatched
assert_event_counts(0, 0)
ctx = copy_context()
ctx.run(assert_event_counts, 0, 0)
assert_event_counts(0, 0)
with context_watcher(0):
    assert_event_counts(0, 0)
    ctx.run(assert_event_counts, 1, 0)
    assert_event_counts(2, 0)
    with context_watcher(1):
        assert_event_counts(2, 0)
        ctx.run(assert_event_counts, 3, 1)
        assert_event_counts(4, 2)
ctx.run(assert_event_counts, 0, 0)
assert_event_counts(0, 0)

# test_callback_error
ctx_outer = copy_context()
ctx_inner = copy_context()
unraisables = []
def hook(u):
    unraisables.append(u)
sys.unraisablehook = hook
def _in_outer():
    with context_watcher(2) as switches:
        print('switches', switches)
        ctx_inner.run(lambda: None)
ctx_outer.run(_in_outer)
sys.unraisablehook = sys.__unraisablehook__
print([u.err_msg for u in unraisables] == ["Exception ignored in Py_CONTEXT_SWITCHED watcher callback for %r" % c for c in [ctx_inner, ctx_outer]])
print([(mask(u.err_msg), type(u.exc_value).__name__, str(u.exc_value), u.object) for u in unraisables])
unraisables = None

# test_clear_out_of_range_watcher_id, test_clear_unassigned_watcher_id
show('clear_context_watcher(-1)', lambda: _testcapi.clear_context_watcher(-1))
show('clear_context_watcher(8)', lambda: _testcapi.clear_context_watcher(8))
show('clear_context_watcher(1)', lambda: _testcapi.clear_context_watcher(1))
show('add_context_watcher(3)', lambda: _testcapi.add_context_watcher(3))
show('get_context_switches(2)', lambda: _testcapi.get_context_switches(2))

# test_allocate_too_many_watchers
show('allocate_too_many_context_watchers()', lambda: _testcapi.allocate_too_many_context_watchers())
wids = [_testcapi.add_context_watcher(0) for i in range(3)]
print(wids)
for w in wids:
    _testcapi.clear_context_watcher(w)

# the contexts that the watchers see
a = Context()
b = Context()
with context_watcher(0) as switches:
    def inner():
        b.run(lambda: None)
    a.run(inner)
    copy_context().run(lambda: None)
print(len(switches), [x is a for x in switches], [x is b for x in switches], [type(x).__name__ for x in switches])

# test_exit_base_context
ctx = Context()
show('clear_context_stack in a context', lambda: Context().run(_testcapi.clear_context_stack))
_testcapi.clear_context_stack()
with context_watcher(0) as switches:
    ctx.run(lambda: None)
print(switches == [ctx, None], len(switches))
_testcapi.clear_context_stack()
with context_watcher(1) as switches:
    print(len(copy_context()), len(switches))
    ctx.run(lambda: None)
print(len(switches), switches[0] is ctx, type(switches[1]).__name__)
`)
}
