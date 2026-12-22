package vm

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Behavior that changed in Python/ and Parser/ between CPython 3.14 and 3.15.

// TestSysLazyImportsKeywords checks that sys.set_lazy_imports and
// sys.set_lazy_imports_filter take their argument by name too.
func TestSysLazyImportsKeywords(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def t(f, *a, **k):
    try:
        print(f(*a, **k))
    except Exception as e:
        print(type(e).__name__, e)
for f in (sys.set_lazy_imports, sys.set_lazy_imports_filter):
    print(f.__text_signature__)
    t(f); t(f, 1, 2); t(f, x=1); t(f, None, mode=3); t(f, 3)
    t(f, mode="all"); t(f, filter=None); t(f, filter=3)
    print(sys.get_lazy_imports(), sys.get_lazy_imports_filter())
sys.set_lazy_imports(mode="normal")
print(sys.get_lazy_imports())
`)
}

// TestSysFlagsReplaced checks that sys.set_int_max_str_digits replaces
// sys.flags and leaves the old object as it was.
func TestSysFlagsReplaced(t *testing.T) {
	checkSameAsCPython(t, `
import sys
f = sys.flags
old = (tuple(f), f.lazy_imports, f.gil)
sys.set_int_max_str_digits(1000)
g = sys.flags
print(f is g, type(f) is type(g), f.int_max_str_digits, g.int_max_str_digits)
print(old == (tuple(f), f.lazy_imports, f.gil), tuple(f)[:17] == tuple(g)[:17], g.lazy_imports, g.gil)
del sys.flags
try:
    sys.set_int_max_str_digits(2000)
except Exception as e:
    print(type(e).__name__, e)
print(hasattr(sys, 'flags'), sys.get_int_max_str_digits())
`)
}

// TestMonitoringDocs checks the docstrings and signatures of sys.monitoring,
// sys._settraceallthreads and sys._setprofileallthreads.
func TestMonitoringDocs(t *testing.T) {
	checkSameAsCPython(t, `
import sys
m = sys.monitoring
print(m.__doc__)
for n in sorted(dir(m)):
    o = getattr(m, n)
    if callable(o):
        print(n, o.__doc__, o.__text_signature__)
for o in (sys._settraceallthreads, sys._setprofileallthreads):
    print(repr(o.__doc__), o.__text_signature__)
`)
}

// TestExceptStarHandlerNameNotValidated checks that compile() refuses the
// name None of an except handler of a try statement, but not of try-star.
func TestExceptStarHandlerNameNotValidated(t *testing.T) {
	checkSameAsCPython(t, `
import ast
for src in ("try: pass\nexcept E as e: pass", "try: pass\nexcept* E as e: pass"):
    for name in ("None", "True", "False", "__debug__", "x"):
        tree = ast.parse(src)
        tree.body[0].handlers[0].name = name
        try:
            print(compile(tree, "f", "exec").co_names)
        except Exception as e:
            print(type(e).__name__, e)
`)
}

// TestDictCompStarredKey checks the error of a dict comprehension that an
// AST object gives a starred key.
func TestDictCompStarredKey(t *testing.T) {
	checkSameAsCPython(t, `
import ast
for src in ("{**d for d in x}", "{d: 1 for d in x}", "{1: d for d in x}"):
    for f in ("key", "value"):
        tree = ast.parse(src)
        setattr(tree.body[0].value, f, ast.Starred(ast.Name("y", ast.Load()), ast.Load()))
        ast.fix_missing_locations(tree)
        try:
            print(compile(tree, "f", "exec").co_names)
        except Exception as e:
            print(type(e).__name__, e)
`)
}

// TestASTNoneInLists checks that a None in a list of an AST object, through
// which CPython reads a NULL pointer, raises ValueError.
func TestASTNoneInLists(t *testing.T) {
	out, _, _ := runOrochi(`
import ast
for src, path in (
    ("try: pass\nexcept E: pass", "body[0].handlers"),
    ("try: pass\nexcept* E: pass", "body[0].handlers"),
    ("def f[T](): pass", "body[0].type_params"),
    ("class C[T]: pass", "body[0].type_params"),
    ("type X[T] = int", "body[0].type_params"),
    ("match x:\n case [a]: pass", "body[0].cases[0].pattern.patterns"),
    ("match x:\n case a.b | 1: pass", "body[0].cases[0].pattern.patterns"),
    ("match x:\n case {1: a}: pass", "body[0].cases[0].pattern.patterns"),
    ("match x:\n case {1: a}: pass", "body[0].cases[0].pattern.keys"),
    ("match x:\n case C(a): pass", "body[0].cases[0].pattern.patterns"),
    ("match x:\n case C(a=b): pass", "body[0].cases[0].pattern.kwd_patterns"),
):
    tree = ast.parse(src)
    eval("tree." + path)[0] = None
    try:
        compile(tree, "f", "exec")
        print("compiled", path)
    except ValueError as e:
        print(e)
`)
	want := strings.TrimLeft(`
None disallowed in except handler list
None disallowed in except handler list
None disallowed in type parameter list
None disallowed in type parameter list
None disallowed in type parameter list
None disallowed in pattern list
None disallowed in pattern list
None disallowed in pattern list
None disallowed in expression list
None disallowed in pattern list
None disallowed in pattern list
`, "\n")
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

// TestImpArguments checks the errors of the functions of _imp that changed.
func TestImpArguments(t *testing.T) {
	checkSameAsCPython(t, `
import _imp
from types import SimpleNamespace as NS
def t(f, *a):
    try:
        print(f(*a))
    except Exception as e:
        print(type(e).__name__, e)
t(_imp._set_lazy_attributes)
t(_imp._set_lazy_attributes, 1, 2)
t(_imp._set_lazy_attributes, 1, None)
t(_imp._set_lazy_attributes, 1, "x.y")
t(_imp.create_builtin, NS(name=""))
t(_imp.create_builtin, NS(name=3))
t(_imp.create_builtin, NS(name="no_such_module"))
t(_imp.create_builtin, NS(name="a\0b"))
`)
}

// TestHashSeed checks how PYTHONHASHSEED is read (as strtoul reads it), and
// that -E, -I and -R ignore it.
func TestHashSeed(t *testing.T) {
	check := func(seed, src string, args ...string) {
		t.Helper()
		env := []string{"PYTHONHASHSEED=" + seed}
		args = append(args, "-S", "-c", src)
		got, want := runOrochiProcess(t, env, args...), runCPythonProcess(t, env, args...)
		if got != want {
			t.Errorf("PYTHONHASHSEED=%q %q: got %q, want %q", seed, args, got, want)
		}
	}
	const hashes = "import sys; print(sys.flags.hash_randomization, hash('abc'), hash(b'x'), {'a', 'b', 'c', 'd'})"
	for _, seed := range []string{"0", "7", " 7", "+7", "\t07", "4294967295", "7 ", "x", "-1", "4294967296", "99999999999999999999"} {
		check(seed, hashes)
	}
	hash := strings.TrimSpace(runCPythonProcess(t, []string{"PYTHONHASHSEED=7"}, "-S", "-c", "print(hash('abc'))"))
	isSeven := "import sys; print(sys.flags.hash_randomization, hash('abc') == " + hash + ")"
	check("7", isSeven)
	for _, opt := range []string{"-E", "-I", "-R", "-ER"} {
		check("7", isSeven, opt)
		check("x", isSeven, opt)
	}
}

// TestFrozenDictBuiltins runs code whose __builtins__ is a frozendict.
func TestFrozenDictBuiltins(t *testing.T) {
	checkSameAsCPython(t, `
import types, builtins
def t(name, f):
    try:
        r = f()
    except BaseException as e:
        r = type(e).__name__, str(e)
    print(name, ascii(r)[:100])
class FD(frozendict): pass
class FDG(frozendict):
    def __getitem__(self, k): return "item " + k
for name, b in [("one", frozendict(y=2)), ("none", frozendict()), ("sub", FD(y=3)),
                ("getitem", FDG(y=4)), ("all", frozendict(vars(builtins)))]:
    for g in dict, frozendict:
        ns = lambda: g({"__builtins__": b})
        for s in ("y", "len('a')", "__import__('sys').__name__", "[y for i in (1,)]",
                  "(lambda: y)()", "(lambda: len)()", "(lambda: [len('ab') for i in range(3)])()"):
            t((name, g.__name__, s), lambda: eval(s, ns()))
            t((name, g.__name__, s, "locals"), lambda: eval(s, ns(), {}))
        for s in ("import sys", "class A: pass", "lazy import sys", "assert 0",
                  "try: raise 1\nexcept* TypeError: pass"):
            t((name, g.__name__, s), lambda: exec(s, ns(), {}))
        t((name, "type"), lambda: type(eval("lambda: 1", ns()).__builtins__))
t("function", lambda: types.FunctionType(compile("y", "", "eval"), {"__builtins__": frozendict(y=5)})())
def nested():
    ns = {"__builtins__": frozendict(eval=eval, dict=dict, y=6)}
    return eval("eval('y', dict())", ns), type(eval("eval('__builtins__', dict())", ns))
t("nested", nested)
`)
}

// TestInterpretersPickleCached checks that the pickle functions that pass
// objects between interpreters are those of the first use.
func TestInterpretersPickleCached(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, _interpreters, _interpqueues
q = _interpqueues.create(0, 1)
q = q if isinstance(q, int) else q[0]
class A:
    def __init__(self, x): self.x = x
    def __eq__(self, other): return self.x == other.x
def roundtrip(x):
    try:
        _interpqueues.put(q, x)
        return _interpqueues.get(q)[0] == x
    except BaseException as e:
        return type(e).__name__, str(e)
print(roundtrip([1, {2: 3}]))
dumps, loads = pickle.dumps, pickle.loads
def bad(*args): raise ValueError("replaced")
pickle.dumps = pickle.loads = bad
print(roundtrip([1, {2: 3}]))
del pickle.dumps, pickle.loads
print(roundtrip({4: [5]}))
pickle.dumps, pickle.loads = dumps, loads
print(roundtrip((1, [])))
`)
}

// TestYieldFromSequenceObject checks what a generator shows of the list, tuple, str
// or bytes that it delegates to.
func TestYieldFromSequenceObject(t *testing.T) {
	checkSameAsCPython(t, `
import gc
class L(list): pass
class Seq:
    def __getitem__(self, i): return "ab"[i]
def delegate(x):
    r = yield from x
    yield "result", r
def name(o): return type(o).__name__
for x in ([1, 2, 3], (1, 2), "ab", "a\xe9", "\u65e5\u672c", b"ab", bytearray(b"ab"), range(2), L([1, 2]),
          Seq(), iter([1, 2]), [], (), "", b""):
    g = delegate(x)
    print(ascii(next(g)), name(g.gi_yieldfrom), g.gi_yieldfrom is x, any(o is x for o in gc.get_referents(g)))
    for call in (lambda: g.send(5), lambda: next(g)):
        try:
            print(ascii(call()))
        except BaseException as e:
            print(type(e).__name__, e)
    g = delegate(x)
    next(g)
    try:
        g.throw(KeyError("k"))
    except KeyError as e:
        print("thrown", e, g.gi_yieldfrom)
    g = delegate(x)
    next(g)
    print(g.close(), g.gi_yieldfrom)
    print(ascii(list(delegate(x))))
def grow():
    x = [1]
    for v in delegate(x):
        print(v)
        if v == 1 and len(x) < 3:
            x.append(len(x))
    g = delegate(x)
    next(g)
    x.clear()
    print(list(g))
grow()
`)
}

// TestItemOfHeapTypeWithoutSequence sets and deletes items of objects that
// have none: an instance of a class has C's sequence suite, though empty, so
// the index is converted first and the message is PySequence_DelItem's.
func TestItemOfHeapTypeWithoutSequence(t *testing.T) {
	checkSameAsCPython(t, `
class P: pass
class Int(int): pass
class Index:
    def __index__(self): return 3
class Bad:
    def __index__(self): raise KeyError("index")
def get(o, k): return o[k]
def set_(o, k): o[k] = 1
def delete(o, k): del o[k]
def times(o, k): o *= k; return o
for o in (P(), P, 5, Int(5), object(), (1,), "a", None, [1], {1}):
    for k in (0, "a", 2**70, -2**63-1, Index(), Bad(), None, slice(1), [2]):
        for f in (get, set_, delete, times):
            if f is times and isinstance(k, int) and abs(k) > 9:
                continue
            try:
                r = f(o, k)
                print(f.__name__, type(o).__name__, type(k).__name__, type(r).__name__)
            except Exception as e:
                print(f.__name__, type(o).__name__, type(k).__name__, type(e).__name__, e)
`)
}

// TestDiscoverEmbeddedModules checks that the finder of the embedded standard
// library discovers its modules as FileFinder does, which gives traceback the
// names for "Did you mean".
func TestDiscoverEmbeddedModules(t *testing.T) {
	src := `import sys, traceback
from importlib.machinery import PathFinder
from importlib.util import find_spec
for name in 'json', 'email.mime', 'xml', 'asyncio':
    specs = list(PathFinder.discover(find_spec(name)))
    print(sorted((s.name, bool(s.submodule_search_locations)) for s in specs))
top = {s.name for s in PathFinder.discover()}
print(top >= {'json', 'os', 'xml'}, '__pycache__' in top)
try:
    list(PathFinder.discover(find_spec('os')))
except ValueError as e:
    print('ValueError', str(e).endswith('is not a package module'))
for name in 'jsn', 'json.foo', 'json.decodr', 'email.mime.txt', 'zzzzzzzzzz', 'os.x':
    try:
        __import__(name)
    except ImportError as e:
        print(*traceback.format_exception_only(e))
`
	script := filepath.Join(t.TempDir(), "discover.py")
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	want, wantErr, wantStatus := runCPythonScript(t, script)
	if wantErr != "" || wantStatus != 0 {
		t.Fatalf("CPython: %d %s", wantStatus, wantErr)
	}

	oldPrefix, oldExecPrefix := PREFIX, EXEC_PREFIX
	PREFIX = filepath.Join(t.TempDir(), "missing")
	EXEC_PREFIX = PREFIX
	defer func() { PREFIX, EXEC_PREFIX = oldPrefix, oldExecPrefix }()
	config := embeddedTestConfig(t, filepath.Join(t.TempDir(), "install"))
	config.SiteImport = 1 // or the messages say that it is off
	got, gotErr, gotStatus := runConfigProgram(t, config, src)
	if got != want || gotErr != "" || gotStatus != 0 {
		t.Errorf("got %d\n%s%s\nwant\n%s", gotStatus, got, gotErr, want)
	}
}

// TestPureScriptBuiltins checks that a script that may use no globals but
// builtins is refused when the builtins are not a dict.
func TestPureScriptBuiltins(t *testing.T) {
	ts := newTestThreadState(t)
	code := Py_CompileStringExFlags(ts, []byte("print(1)"), "test", Py_file_input, nil, 0)
	if code.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	for _, builtins := range []Value{PyDictProxy_New(ts, PyDict_New()), PyLong_FromLong(5), PyUnicode_FromString("print")} {
		saved := ts.interp.builtins
		ts.interp.builtins = builtinsField(builtins)
		r := verify_script(ts, asCode(code), false, true)
		ts.interp.builtins = saved
		if r == 0 {
			t.Errorf("%s: no error", Py_TYPE(builtins).TpName)
			continue
		}
		if got := formatExceptionForPanic(ts); !strings.Contains(got, "TypeError: unsupported builtins ") {
			t.Errorf("%s: %s", Py_TYPE(builtins).TpName, got)
		}
		PyErr_Clear(ts)
	}
}

// TestLivenessOfWideCode checks that the registers of a code object with very
// many registers and instructions all count as live, instead of taking
// gigabytes of bit sets, and that its frame ends as usual.
func TestLivenessOfWideCode(t *testing.T) {
	ts := newTestThreadState(t)
	src := "y = 1\nx = t'" + strings.Repeat("a{y}", 20000) + "'"
	code := Py_CompileStringExFlags(ts, []byte(src), "test", Py_file_input, nil, 0)
	if code.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	co := asCode(code)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	live := co.liveInRegisters()
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 100<<20 {
		t.Errorf("took %d MB", got>>20)
	}
	if len(live) != len(co.code) || !slices.Equal(live[0], live[len(live)-1]) || live[0][0] != ^uint64(0) {
		t.Errorf("not every register is live")
	}
	out, stderr, _ := runOrochi("import gc, weakref\nclass A: pass\ndef f():\n    global r\n    y = A(); r = weakref.ref(y)\n    x = t'" +
		strings.Repeat("a{y}", 20000) + "'\n    return len(x.interpolations)\nprint(f(), type(gc.collect()).__name__, r())")
	if out != "20000 int None\n" || stderr != "" {
		t.Errorf("got %q, %.2000q", out, stderr)
	}
}

// TestLivenessOfWideGenerator checks the same for the registers that a yield
// clears, for a jump of a trace function, which is refused as in CPython, and
// for the events of single instructions; and that a function with many
// parameters is compiled without a bit for each of them at each instruction.
func TestLivenessOfWideGenerator(t *testing.T) {
	src := `
import gc, sys
y = 1
class A: pass
exec("def g():\n    yield A()\n    x = t'" + "a{y}" * 20000 + "'\n    z = 1\n    yield len(x.interpolations)\n")
it = g()
print(type(next(it)).__name__, type(gc.get_referents(it.gi_frame)).__name__, next(it), next(it, 'end'))
def trace(frame, event, arg):
    if event == 'line' and frame.f_lineno == 4:
        try:
            frame.f_lineno = 2
            print('jumped')
        except ValueError as e:
            print(e)
    return trace
it = g()
sys.settrace(trace)
next(it), next(it)
sys.settrace(None)
m = sys.monitoring
m.use_tool_id(3, 'x')
n = 0
def count(*args):
    global n
    n += 1
m.register_callback(3, m.events.INSTRUCTION, count)
m.set_local_events(3, g.__code__, m.events.INSTRUCTION)
it = g()
next(it), next(it)
m.set_local_events(3, g.__code__, 0)
m.free_tool_id(3)
print(n > 20000)
args = ', '.join(f'a{i}' for i in range(20000))
f = eval(f'lambda {args}: ({args})')
print(f.__code__.co_argcount, len(f(*range(20000))))
`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out, stderr, _ := runOrochi(src)
	runtime.ReadMemStats(&after)
	if want := "A list 20000 end\nstack to deep to analyze\nTrue\n20000 20000\n"; out != want || stderr != "" {
		t.Errorf("got %q, %.2000q, want %q", out, stderr, want)
	}
	got := (after.TotalAlloc - before.TotalAlloc) >> 20
	if t.Logf("%d MB", got); got > 1000 {
		t.Errorf("took %d MB", got)
	}
}
