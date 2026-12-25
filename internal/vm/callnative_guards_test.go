package vm

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// The guards of the five kinds of OpCallNative that run most often
// (CALL_BUILTIN_O, CALL_BUILTIN_FAST, CALL_METHOD_DESCRIPTOR_O, _NOARGS and
// _FAST) are written twice: callNativeRun (evalFast's call) checks them and
// makes the call, and callNativeGuard (the dry run of fillNativeCallCache)
// checks them without it. A cache that fillNativeCallCache fills is
// valid only if the second says what the first does, so a guard that is
// changed in one copy alone must fail a test.
//
// TestNativeCallGuardsAgree takes every builtin function and bound builtin
// method of the interpreter's builtin modules, every method descriptor of the
// builtin types, a set of callables of other kinds (Python functions, classes,
// slot wrappers, classmethod descriptors, ...), and stubs with every flag
// combination that has a vectorcall, and applies each of them, as the
// callable of the call instruction of each of the five kinds, to many shapes
// of the registers: no, one, two, three arguments, the self of a method call
// in the self register or as the first argument, exact instances of the
// descriptor's type, instances of a subclass of it, of another type, and a
// recursion limit that is used up. For each it requires that
//
//   - callNativeGuard, the dry run of callNativeFast and a table written from
//     CPython's guards (nativeGuardKinds) give the same answer, and
//   - callNativeRun makes the call exactly when that answer is a hit, and
//     changes nothing when it is a miss.
//
// The stubs count their calls, which proves that a call was made without
// reading the result; the real functions are compared by what callNativeRun
// reports. The arguments are small and the builtin modules are those whose
// functions are pure, except for a few that the denylist names: they are
// compared by the guards alone.
//
// Keyword arguments cannot reach these guards: OpCallNative is made only for
// calls without keywords, and a call with keywords is another instruction.
// TestNativeCallKeywordsSameAsCPython runs them against CPython.

// nativeGuardKinds describes the five kinds as CPython's bytecodes.c states
// them: the callable's exact type, the exact flags of its PyMethodDef, the
// accepted number of arguments (a method descriptor's self counts), whether the
// instruction checks the C recursion limit, and for a method descriptor that
// the type of the first argument is exactly its type.
var nativeGuardKinds = []struct {
	name      string
	kind      uint8
	method    bool
	flags     int
	nargs     func(total int32) bool
	recursion bool
}{
	{"BuiltinO", cacheCallNativeBuiltinO, false, METH_O, func(n int32) bool { return n == 1 }, true},
	{"BuiltinFast", cacheCallNativeBuiltinFast, false, METH_FASTCALL, func(n int32) bool { return true }, false},
	{"MethodO", cacheCallNativeMethodO, true, METH_O, func(n int32) bool { return n == 2 }, true},
	{"MethodNoargs", cacheCallNativeMethodNoargs, true, METH_NOARGS, func(n int32) bool { return n == 1 }, true},
	{"MethodFast", cacheCallNativeMethodFast, true, METH_FASTCALL, func(n int32) bool { return n != 0 }, false},
}

// nativeGuardDenylist names the callables that are not called: they read
// input, wait or end the process.
var nativeGuardDenylist = []string{"builtins.input", "builtins.breakpoint", "builtins.exit", "builtins.quit", ".sleep"}

const nativeGuardPrelude = `
import builtins, math
mods = [builtins, math]
for name in ('_operator', 'binascii', 'unicodedata', '_struct', '_string', 'zlib', '_json', '_functools', 'itertools', 'array', '_collections', '_heapq', '_bisect'):
    try:
        mods.append(__import__(name))
    except ImportError:
        pass
try:
    from collections import deque, OrderedDict, defaultdict
except ImportError:
    deque = OrderedDict = defaultdict = None

BF = type(len)
MD = type(str.upper)
WD = type(int.__add__)
CD = type(dict.__dict__['fromkeys'])
MW = type((1).__add__)

class C0: pass
def pyfunc(x): return x
class WithCall:
    def __call__(self, *a): return 1
    def meth(self, x): return x

makers = {
    object: (object, ()), int: (int, (5,)), float: (float, (1.5,)), complex: (complex, (1 + 2j,)),
    str: (str, ('abc',)), bytes: (bytes, (b'abc',)), bytearray: (bytearray, (b'abc',)),
    list: (list, ([3, 1, 2],)), tuple: (tuple, ((1, 2, 3),)), dict: (dict, ({'a': 1, 'b': 2},)),
    set: (set, ({1, 2, 3},)), frozenset: (frozenset, ((1, 2),)), range: (range, (4,)),
    slice: (slice, (1, 2)), memoryview: (memoryview, (b'abc',)), BaseException: (BaseException, ('x',)),
    type: (lambda: C0, ()), property: (property, ()), staticmethod: (staticmethod, (len,)),
}
for t in (deque, OrderedDict, defaultdict):
    if t is not None:
        makers[t] = (t, ())
subs = {}
for t in makers:
    if t in (range, slice, memoryview, type):
        continue
    try:
        subs[t] = type('Sub' + t.__name__, (t,), {})
    except TypeError:
        pass

def fresh(t):
    f, args = makers[t]
    return f(*args)

def fresh_sub(t):
    s = subs.get(t)
    if s is None:
        return None
    return s(*makers[t][1])

def pool():
    return (5, 'abc', [3, 1, 2], None, 1.5)

def corpus():
    out = []
    seen = set()
    for m in mods:
        for name in dir(m):
            v = getattr(m, name, None)
            if type(v) is BF and id(v) not in seen:
                seen.add(id(v))
                out.append((m.__name__ + '.' + name, v))
    for t in makers:
        for name, v in vars(t).items():
            if type(v) is MD:
                out.append(('descr ' + t.__name__ + '.' + name, v))
                try:
                    b = getattr(fresh(t), name)
                except Exception:
                    continue
                if type(b) is BF:
                    out.append(('bound ' + t.__name__ + '.' + name, b))
    return tuple(out)

def negatives():
    out = [
        ('python function', pyfunc), ('lambda', lambda x: x), ('class', C0), ('int', int), ('str', str),
        ('python method', WithCall().meth), ('callable instance', WithCall()), ('None', None), ('int 5', 5),
        ('slot wrapper', int.__add__), ('method-wrapper', (1).__add__), ('classmethod descriptor', dict.__dict__['fromkeys']),
        ('object()', object()), ('static builtin', str.maketrans), ('type', type), ('module', math),
        ('property', property(len)), ('staticmethod', staticmethod(len)),
    ]
    import functools
    out.append(('partial', functools.partial(len, [1])))
    return tuple(out)
`

// nativeGuardStubCalls counts the calls of the stubs.
var nativeGuardStubCalls int

// nativeGuardStubs returns method definitions, one for each combination of
// flags that has a vectorcall, whose functions count their calls.
func nativeGuardStubs() []*PyMethodDef {
	count := func() Value { nativeGuardStubCalls++; return Py_None }
	var out []*PyMethodDef
	add := func(flags int, meth any) {
		out = append(out, &PyMethodDef{MlName: fmt.Sprintf("stub%#x", flags), MlFlags: flags, MlMeth: meth})
	}
	o := methO(func(ts *ThreadState, self, arg Value) Value { return count() })
	noargs := methNoargs(func(ts *ThreadState, self Value) Value { return count() })
	fast := methFastcall(func(ts *ThreadState, self Value, args []Value) Value { return count() })
	for _, coexist := range []int{0, METH_COEXIST} {
		add(METH_O|coexist, o)
		add(METH_NOARGS|coexist, noargs)
		add(METH_FASTCALL|coexist, fast)
	}
	add(METH_FASTCALL|METH_KEYWORDS, methFastcallKw(func(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value { return count() }))
	add(METH_VARARGS, methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value { return count() }))
	add(METH_VARARGS|METH_KEYWORDS, methVarargsKw(func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value { return count() }))
	add(METH_METHOD|METH_FASTCALL|METH_KEYWORDS, methMethod(func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
		return count()
	}))
	return out
}

type nativeGuardTest struct {
	t  *testing.T
	ts *ThreadState
	// code is what the frames of the calls run: a frame that ends with an
	// exception makes the frame object of its caller, which needs the code.
	code     *PyCodeObject
	cases    int
	hits     [5]int
	misses   [5]int
	failures int
	// exhausted makes check run with the C recursion limit used up.
	exhausted bool
	// corpus counts the callables of the corpus by type and flags.
	corpus map[string]int
}

// check applies callable to the registers of one shape for each of the five
// kinds. selfSlot is the register after the callable (NULL for a call
// that is not a method call), args the positional arguments after it.
func (g *nativeGuardTest) check(label string, callable, selfSlot Value, args []Value, stub, call bool) {
	const base, dst = 3, 1
	ts := g.ts
	if g.exhausted {
		defer func(saved int) { ts.cRecursionRemaining = saved }(ts.cRecursionRemaining)
		ts.cRecursionRemaining = 0
	}
	for ki, k := range nativeGuardKinds {
		regs := make([]Value, base+2+len(args)+1)
		sentinel := MakeInt(-12345)
		regs[dst] = sentinel
		regs[base] = callable
		regs[base+1] = selfSlot
		copy(regs[base+2:], args)
		in := &bytecode.Instr{Op: bytecode.OpCallNative, A: dst, B: base, C: int32(len(args))}
		frame := &_PyInterpreterFrame{fExecutable: g.code.value().O, localsplus: regs}
		c := &inlineCache{kind: k.kind}
		args0, total := nativeCallArgs(regs, in)

		guard := callNativeGuard(ts, k.kind, in, regs, args0, total)
		dry := callNativeFast(ts, frame, in, c, 0, regs, args0, total, false)
		want := nativeGuardWant(ts, ki, callable, regs, args0, total)
		describe := func() string {
			var b strings.Builder
			fmt.Fprintf(&b, "%s as %s, total %d, self register %v:", label, k.name, total, !selfSlot.IsNULL())
			for i := int32(0); i < total; i++ {
				fmt.Fprintf(&b, " %s", Py_TYPE(regLoad(regs, args0+i)).TpName)
			}
			return b.String()
		}
		fail := func(format string, a ...any) {
			g.failures++
			if g.failures <= 30 {
				g.t.Errorf("%s\n\t%s", describe(), fmt.Sprintf(format, a...))
			}
		}
		g.cases++
		if guard != dry {
			fail("callNativeGuard says %d, the dry run of callNativeFast %d", guard, dry)
		}
		if guard != want {
			fail("callNativeGuard says %d, CPython's guard %d", guard, want)
		}
		if guard == nativeCallHit && !call {
			g.hits[ki]++
			continue
		}
		before := nativeGuardStubCalls
		r := nativeGuardRun(ts, frame, in, c)
		if r < 0 {
			fail("callNativeRun panicked where callNativeGuard says %d", guard)
			PyErr_Clear(ts)
			continue
		}
		if PyErr_Occurred(ts) != nil {
			if r != nativeCallFail {
				fail("callNativeRun returned %d with an exception set", r)
			}
			PyErr_Clear(ts)
		}
		if (guard == nativeCallHit) != (r != nativeCallMiss) {
			fail("callNativeGuard says %d, callNativeRun returned %d", guard, r)
		}
		if r == nativeCallMiss {
			g.misses[ki]++
			if !Is(regLoad(regs, dst), sentinel) {
				fail("callNativeRun missed and changed the destination register")
			}
		} else {
			g.hits[ki]++
		}
		if stub {
			made := nativeGuardStubCalls - before
			if (r != nativeCallMiss) != (made == 1) || made > 1 {
				fail("callNativeRun returned %d and the stub was called %d times", r, made)
			}
		}
	}
}

// nativeGuardRun is callNativeRun, with a panic (a call that the guards
// should not have let through) reported as -1.
func nativeGuardRun(ts *ThreadState, frame *_PyInterpreterFrame, in *bytecode.Instr, c *inlineCache) (r int) {
	defer func() {
		if recover() != nil {
			r = -1
		}
	}()
	current := ts.currentFrame
	ts.currentFrame = frame
	defer func() { ts.currentFrame = current }()
	r, _ = callNativeRun(ts, frame, 0, in, c)
	return r
}

// nativeGuardWant is the answer of CPython's guard for kind index ki.
func nativeGuardWant(ts *ThreadState, ki int, callable Value, regs []Value, args0, total int32) int {
	k := nativeGuardKinds[ki]
	if !k.nargs(total) {
		return nativeCallMiss
	}
	if k.method {
		if !Py_IS_TYPE(callable, &PyMethodDescr_Type) {
			return nativeCallMiss
		}
		md := cast[PyMethodDescrObject](callable.O)
		if md.dMethod.MlFlags != k.flags || Py_TYPE(regLoad(regs, args0)) != md.dType {
			return nativeCallMiss
		}
	} else {
		if !Py_IS_TYPE(callable, &PyCFunction_Type) || cast[PyCFunctionObject](callable.O).mMl.MlFlags != k.flags {
			return nativeCallMiss
		}
	}
	if k.recursion && ts.cRecursionRemaining <= 0 {
		return nativeCallMiss
	}
	return nativeCallHit
}

// shapes checks the callable in the shapes of a builtin function's call and
// of a method call, with the self values selfs (fresh ones are made by
// mkSelfs for each shape: calls may change them).
func (g *nativeGuardTest) shapes(label string, callable Value, mkPool func() []Value, mkSelfs func() []Value, stub, call bool) {
	if mkSelfs != nil {
		nself := len(mkSelfs())
		for si := 0; si < nself; si++ {
			self := func() Value { return mkSelfs()[si] }
			for _, nx := range [][]int{{}, {0}, {1}, {0, 1}, {2, 0, 1}} {
				extra := func() []Value {
					p := mkPool()
					out := make([]Value, len(nx))
					for i, j := range nx {
						out[i] = p[j]
					}
					return out
				}
				// A method call: the self in the register after the callable.
				g.check(label, callable, self(), extra(), stub, call)
				// A call of the descriptor with the self as the first argument.
				g.check(label, callable, NULL, append([]Value{self()}, extra()...), stub, call)
			}
		}
		g.check(label, callable, NULL, nil, stub, call)
		return
	}
	p := mkPool
	for _, nx := range [][]int{{}, {0}, {1}, {2}, {3}, {4}, {0, 1}, {1, 1}, {2, 0}, {1, 0, 0}, {0, 1, 2, 3}} {
		args := make([]Value, len(nx))
		pp := p()
		for i, j := range nx {
			args[i] = pp[j]
		}
		g.check(label, callable, NULL, args, stub, call)
	}
	// A call with a value in the self register (a method call of a function
	// that is not a descriptor).
	g.check(label, callable, p()[0], nil, stub, call)
	g.check(label, callable, p()[2], []Value{p()[0]}, stub, call)
}

func TestNativeCallGuardsAgree(t *testing.T) {
	ts := newInitializedThreadState(t)
	globals := PyDict_New()
	if PyDict_SetItemString(ts, globals, "__builtins__", PyEval_GetBuiltins(ts)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	mustOK(t, ts, PyRun_StringFlags(ts, []byte(nativeGuardPrelude), Py_file_input, globals, globals, nil))
	get := func(name string) Value {
		var v Value
		if PyDict_GetItemStringRef(ts, globals, name, &v) <= 0 {
			t.Fatalf("the prelude defines no %s", name)
		}
		return v
	}
	fresh, freshSub, poolFn := get("fresh"), get("fresh_sub"), get("pool")
	call1 := func(f, arg Value) Value { return mustOK(t, ts, PyObject_CallOneArg(ts, f, arg)) }
	mkPool := func() []Value {
		return slices.Clone(asTuple(mustOK(t, ts, PyObject_CallNoArgs(ts, poolFn))).ObItem)
	}
	items := func(fn string) []Value {
		return slices.Clone(asTuple(mustOK(t, ts, PyObject_CallNoArgs(ts, get(fn)))).ObItem)
	}

	g := &nativeGuardTest{t: t, ts: ts, code: PyCode_NewEmpty(ts, "guards", "guards", 1), corpus: map[string]int{}}
	// The checks run inside a call from Python, so that a function that
	// looks at the running frame (vars) finds one.
	run := func() {
		denied := func(label string) bool {
			for _, d := range nativeGuardDenylist {
				if strings.Contains(label, d) {
					return true
				}
			}
			return false
		}
		// selfsOf returns the maker of the self values for a method
		// descriptor of the type dt: an exact instance, an instance of a
		// subclass (when the type has one), of another type, and None.
		selfsOf := func(dt *TypeObject) func() []Value {
			other := &PyUnicode_Type
			if dt == other {
				other = &PyList_Type
			}
			return func() []Value {
				out := []Value{call1(fresh, typeValue(dt))}
				if sub := mustOK(t, ts, PyObject_CallOneArg(ts, freshSub, typeValue(dt))); !Is(sub, Py_None) {
					out = append(out, sub)
				}
				return append(out, call1(fresh, typeValue(other)), Py_None)
			}
		}
		descrs := 0
		for _, item := range items("corpus") {
			label := asStr(asTuple(item).ObItem[0]).goString()
			callable := asTuple(item).ObItem[1]
			var mkSelfs func() []Value
			switch {
			case Py_IS_TYPE(callable, &PyMethodDescr_Type):
				md := cast[PyMethodDescrObject](callable.O)
				mkSelfs = selfsOf(md.dType)
				descrs++
				g.corpus[fmt.Sprintf("method descriptor %#x", md.dMethod.MlFlags)]++
			case Py_IS_TYPE(callable, &PyCFunction_Type):
				g.corpus[fmt.Sprintf("builtin function %#x", cast[PyCFunctionObject](callable.O).mMl.MlFlags)]++
			default:
				g.corpus["other "+Py_TYPE(callable).TpName]++
			}
			g.shapes(label, callable, mkPool, mkSelfs, false, !denied(label))
		}
		if descrs < 200 {
			t.Errorf("only %d method descriptors in the corpus", descrs)
		}
		for _, item := range items("negatives") {
			label := asStr(asTuple(item).ObItem[0]).goString()
			g.shapes("negative "+label, asTuple(item).ObItem[1], mkPool, nil, false, true)
		}
		// The stubs, as builtin functions (with and without a self) and as the
		// descriptors of a few types, with an exhausted recursion limit as well.
		withRecursion := func(f func()) {
			for _, g.exhausted = range []bool{false, true} {
				f()
			}
			g.exhausted = false
		}
		for _, ml := range nativeGuardStubs() {
			var fns []Value
			if ml.MlFlags&METH_METHOD != 0 {
				fns = append(fns, PyCMethod_New(ml, NULL, NULL, &PyList_Type))
			} else {
				fns = append(fns, PyCFunction_NewEx(ml, NULL, NULL), PyCFunction_NewEx(ml, MakeInt(7), NULL))
			}
			for _, fn := range fns {
				withRecursion(func() { g.shapes("stub function "+ml.MlName, fn, mkPool, nil, true, true) })
			}
			if ml.MlFlags&METH_METHOD == 0 {
				// A builtin_method object (PyCMethod_Type) has a builtin
				// function's layout but is another type: its flags are those
				// of the kind, and only the exact type test rejects it.
				fn := valueOf(&PyCFunctionObject{Object: Object{ObType: &PyCMethod_Type}, mMl: ml})
				withRecursion(func() { g.shapes("stub builtin_method "+ml.MlName, fn, mkPool, nil, true, true) })
			}
			for _, dt := range []*TypeObject{&PyList_Type, &PyUnicode_Type, &PyLong_Type, &PyBaseObject_Type, &PyDict_Type} {
				if ml.MlFlags&METH_METHOD == 0 {
					// A classmethod_descriptor has a method descriptor's
					// layout; with the flags of the kind, only the exact type
					// test rejects it.
					cd := mustOK(t, ts, PyDescr_NewClassMethod(ts, dt, ml))
					withRecursion(func() {
						g.shapes(fmt.Sprintf("stub classmethod descriptor %s.%s", dt.TpName, ml.MlName), cd, mkPool, selfsOf(dt), true, true)
					})
				}
				d := mustOK(t, ts, PyDescr_NewMethod(ts, dt, ml))
				withRecursion(func() {
					g.shapes(fmt.Sprintf("stub descriptor %s.%s", dt.TpName, ml.MlName), d, mkPool, selfsOf(dt), true, true)
				})
			}
		}
	}
	runner := &PyMethodDef{MlName: "run", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
		run()
		return Py_None
	})}
	if PyDict_SetItemString(ts, globals, "run", PyCFunction_NewEx(runner, NULL, NULL)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	mustOK(t, ts, PyRun_StringFlags(ts, []byte("run()\n"), Py_file_input, globals, globals, nil))

	for i, k := range nativeGuardKinds {
		if g.hits[i] < 20 || g.misses[i] < 1000 {
			t.Errorf("%s: only %d hits and %d misses in the corpus", k.name, g.hits[i], g.misses[i])
		}
	}
	t.Logf("%d cases, %d disagreements; hits %v, misses %v", g.cases, g.failures, g.hits, g.misses)
	var kinds []string
	for k, n := range g.corpus {
		kinds = append(kinds, fmt.Sprintf("%s: %d", k, n))
	}
	slices.Sort(kinds)
	t.Logf("the corpus: %s", strings.Join(kinds, "; "))
	if g.failures > 30 {
		t.Errorf("%d disagreements, the first 30 shown", g.failures)
	}
}

// TestNativeCallKeywordsSameAsCPython calls the builtin functions and the
// method descriptors of the five kinds with keyword arguments, from sites
// that have been called with positional arguments, through names that are
// rebound, and from classes whose instances are subclasses of the self type.
// A call with keywords is not an OpCallNative, and a call with the wrong
// number of arguments or the wrong self falls back to the generic call; both
// must raise what CPython raises.
func TestNativeCallKeywordsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import math
class SList(list): pass
class SStr(str): pass
class SDict(dict):
    def get(self, k, d=None): return 'overridden'
def rep(f, n=5):
    out = []
    for i in range(n):
        try:
            out.append(f(i))
        except BaseException as e:
            out.append((type(e).__name__, str(e)))
    return out

# CALL_BUILTIN_O (len, abs, ord, math.sqrt), with keywords and extra arguments
print(rep(lambda i: len(obj=[i])), rep(lambda i: abs(x=i)), rep(lambda i: ord(c='a')), rep(lambda i: math.sqrt(x=i)))
print(rep(lambda i: len([i], [i])), rep(lambda i: len()), rep(lambda i: math.sqrt(i, i)))
# CALL_BUILTIN_FAST (hasattr, math.hypot, divmod)
print(rep(lambda i: hasattr(obj=i, name='real')), rep(lambda i: math.hypot(x=i, y=i)), rep(lambda i: divmod(x=i, y=2)))
print(rep(lambda i: hasattr(i)), rep(lambda i: math.hypot(i, i, i)), rep(lambda i: divmod(i, 2)))
# CALL_METHOD_DESCRIPTOR_O (list.append, set.add, str.startswith is FASTCALL), applied to subclasses
def app(l, x): l.append(x)
def add(s, x): s.add(x)
for l in ([], SList()):
    print(rep(lambda i: app(l, i)), l)
print(rep(lambda i: [].append(object=i)), rep(lambda i: [].append()), rep(lambda i: [].append(i, i)), rep(lambda i: set().add(elem=i)))
# CALL_METHOD_DESCRIPTOR_NOARGS (list.copy, str.upper, dict.keys)
def cp(l): return l.copy()
def up(s): return s.upper()
print(rep(lambda i: cp([i])), rep(lambda i: cp(SList([i]))), rep(lambda i: up('a' * i)), rep(lambda i: up(SStr('b' * i))))
print(rep(lambda i: [].copy(x=i)), rep(lambda i: [].copy(i)), rep(lambda i: 'a'.upper(i)), rep(lambda i: {}.keys(i)))
# CALL_METHOD_DESCRIPTOR_FAST (list.insert, str.zfill is O; dict.get, str.count)
def ins(l, i, x): l.insert(i, x)
for l in ([], SList()):
    print(rep(lambda i: ins(l, 0, i)), l)
d = SDict(a=1)
def get(m, k): return m.get(k)
print(rep(lambda i: get({'a': i}, 'a')), rep(lambda i: get(d, 'a')), rep(lambda i: get({}, 'a')))
print(rep(lambda i: [].insert(index=0, object=i)), rep(lambda i: [].insert(0)), rep(lambda i: 'abca'.count(sub='a')), rep(lambda i: {}.get()))
# rebound names at warmed-up sites
def site(x): return len(x)
print([site([1] * i) for i in range(5)])
import builtins
builtins.len, saved = (lambda x: 'rebound'), builtins.len
print([site([1] * i) for i in range(3)])
builtins.len = saved
print([site([1] * i) for i in range(3)])
len = lambda x: 'module-level'
print([site([1] * i) for i in range(3)])
del len
print([site([1] * i) for i in range(3)])
`)
}
