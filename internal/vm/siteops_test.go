package vm

import (
	"slices"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// checkSiteOps checks the rule of siteops.go in co and in the code objects
// among its constants: the operation of every site is the one that its cache
// entry calls for. It returns the number of instructions in a run-time form
// that siteOp gives, by form.
func checkSiteOps(t *testing.T, when string, co *PyCodeObject, forms map[bytecode.Op]int) {
	t.Helper()
	for pc, in := range co.code {
		if in.Op == opMonitoring {
			in = co.coMonitoring.specialized[pc]
			if g := co.coMonitoring.generic[pc].Op; g != g.Base() {
				t.Errorf("%s: %s, instruction %d: the generic form is %s", when, PyUnicode_AsUTF8(co.coQualname), pc, g)
			}
		}
		base := in.Op.Base()
		if !hasSiteOp(base) {
			continue
		}
		want := base
		if base == bytecode.OpForIter {
			want = forIterOp(iterKind(&co.code[pc]))
		} else if co.coInline != nil {
			c := cacheAt(co, pc)
			if c.polymorphic {
				again := *c.poly()
				again.sync(c)
				if again.kind != c.poly().kind || again.kind != cacheEmpty && again.sites != c.poly().sites {
					t.Errorf("%s: %s, instruction %d: the sites of the cache are not those of its entries", when, PyUnicode_AsUTF8(co.coQualname), pc)
				}
			}
			want = siteOp(base, c)
		}
		if in.Op != want {
			t.Errorf("%s: %s, instruction %d is %s, but its cache calls for %s", when, PyUnicode_AsUTF8(co.coQualname), pc, in.Op, want)
		}
		if in.Op != base {
			forms[in.Op]++
		}
	}
	for _, c := range co.coConsts.ObItem {
		if PyCode_Check(c) {
			checkSiteOps(t, when, asCode(c), forms)
		}
	}
}

// siteOpsSource has one function for each run-time form that siteOp gives,
// named after it, which has met nothing but what the form is for.
const siteOpsSource = `
import gc, io, sys

class C:
    k = "class"

    def __init__(self):
        self.x = 1
        self.y = 2

    def m(self):
        return self

class Other(C):
    pass

def LoadAttrInstance(o):
    return o.x

def LoadMethodWithValues(o):
    return o.m()

def LoadMethodNoDict(o):
    return "a".upper()

def LoadMethodModule(o):
    return sys.getrecursionlimit()

def LoadGlobalModule(o):
    return other

def LoadGlobalBuiltin(o):
    return len

def ForIterRange(o):
    for i in range(3):
        pass

def ForIterList(o):
    for i in list("abc"):
        pass

def ForIterTuple(o):
    for i in (o, o):
        pass

def ForIterEnumerate(o):
    for i, x in enumerate([o, o]):
        pass

def ForIterZip(o):
    for x, y, z in zip([1, 2], (o, o), range(5)):
        pass

class S:
    __slots__ = "x"

    def __init__(self):
        self.x = 1

def LoadAttrSlot(o):
    return s.x

def LoadAttrNondescriptor(o):
    return o.k

def LoadAttrClass(o):
    return C.k

def LoadAttrModule(o):
    return sys.maxsize

class P:
    @property
    def p(self):
        return self

def LoadAttrProperty(o):
    return prop.p

def LoadAttrInstances(o):
    return o.x

def LoadMethods(o):
    return o.m()

def LoadMethodLazyDict(o):
    return l.tell()

s, l, prop = S(), io.BytesIO(), P()

def StoreAttrInstance(o):
    o.x = 1

def StoreAttrAdd(o):
    n = object.__new__(C)
    n.first = n.second = n.third = o

def StoreAttrSlot(o):
    s.x = 3

def two_types(o):
    return o.x

def two_kinds(o):
    return o.x

def never(o):
    return o.x

o, other = C(), Other()

def warm():
    for _ in range(4):
        LoadAttrInstance(o)
        LoadMethodWithValues(o)
        LoadMethodNoDict(o)
        LoadMethodModule(o)
        LoadGlobalModule(o)
        LoadGlobalBuiltin(o)
        ForIterRange(o)
        ForIterList(o)
        ForIterTuple(o)
        ForIterEnumerate(o)
        ForIterZip(o)
        LoadAttrSlot(o)
        LoadAttrNondescriptor(o)
        LoadAttrClass(o)
        LoadAttrModule(o)
        LoadAttrProperty(o)
        LoadAttrInstances(o)
        LoadMethods(o)
        LoadMethodLazyDict(o)
        LoadAttrInstances(other)
        LoadMethods(other)
        StoreAttrInstance(o)
        StoreAttrAdd(o)
        StoreAttrSlot(o)
        two_types(o)
        two_types(other)
        two_kinds(o)
        two_kinds(s)

warm()
`

// TestSiteOpFollowsCache runs sites of every form and checks the rule of
// siteops.go while the caches are filled, dropped by the frame sweep and by
// makeCaches, and while the code is instrumented and after that.
func TestSiteOpFollowsCache(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestCompile(t, ts, siteOpsSource, "<siteops>")
	main := PyImport_AddModule(ts, "__main__")
	globals := PyModule_GetDict(ts, main)
	run := func(co *PyCodeObject) {
		t.Helper()
		if PyEval_EvalCode(ts, co.value(), asDict(globals), globals).IsNULL() {
			t.Fatalf("run: %s", formatExceptionForPanic(ts))
		}
	}
	exec := func(src string) { t.Helper(); run(marshalTestCompile(t, ts, src, "<siteops>")) }
	function := func(name string) *PyCodeObject {
		t.Helper()
		f := PyObject_GetAttrString(ts, main, name)
		if f.IsNULL() {
			t.Fatalf("no %s: %s", name, formatExceptionForPanic(ts))
		}
		return asFunction(f).funcCode
	}
	forms := map[bytecode.Op]int{}
	check := func(when string, filled bool) {
		t.Helper()
		clear(forms)
		checkSiteOps(t, when, co, forms)
		for op := bytecode.Op(255); op.IsRuntimeForm(); op-- {
			if !hasSiteOp(op.Base()) {
				continue
			}
			own := map[bytecode.Op]int{}
			checkSiteOps(t, when, function(op.String()), own)
			// The stress build runs the frame sweep, which drops the caches of
			// modules, at every call.
			if filled && own[op] == 0 && !framestressBuild {
				t.Errorf("%s: %s has no such instruction: %v", when, op, own)
			}
		}
		for _, name := range []string{"two_kinds", "never"} {
			own := map[bytecode.Op]int{}
			checkSiteOps(t, when, function(name), own)
			if len(own) != 0 {
				t.Errorf("%s: %s has the run-time forms %v", when, name, own)
			}
		}
	}

	run(co)
	check("warm", true)

	exec("gc.collect()\n")
	check("after a collection", false)
	exec("warm()\n")
	check("warm again", true)

	// flags returns the flags of the instructions, which say what the loader has
	// combined.
	flags := func() (all []uint8) {
		for op := bytecode.Op(255); op.IsRuntimeForm(); op-- {
			if hasSiteOp(op.Base()) {
				for _, in := range function(op.String()).code {
					all = append(all, in.Flags)
				}
			}
		}
		return all
	}
	before := flags()

	const tool = "m = sys.monitoring\nm.use_tool_id(3, 'site')\nm.register_callback(3, m.events.INSTRUCTION, lambda code, at: None)\n" +
		"m.set_events(3, m.events.INSTRUCTION)\n"
	exec(tool + "warm()\n")
	check("instrumented", true)
	exec("two_types(o)\ntwo_kinds(o)\nLoadAttrInstance(other)\ngc.collect()\n")
	check("instrumented, after a second type", false)
	exec("m.set_events(3, 0)\nm.free_tool_id(3)\nwarm()\n")
	check("after the instrumentation", false)
	if after := flags(); !slices.Equal(after, before) {
		t.Errorf("the instructions have the flags %v after the instrumentation, not %v", after, before)
	}

	if framestressBuild {
		return // it has dropped them as often as it may
	}
	for range maxCacheDrops {
		dropYoungCaches(ts.interp)
		if function("LoadAttrInstance").coInline != nil {
			t.Fatal("dropYoungCaches has kept the caches of a function that no frame runs")
		}
		check("without caches", false)
		exec("warm()\n")
		check("with new caches", true)
	}
}

// TestTwoShapesOfOneType checks that a site which meets instances of one class
// that have their attributes in two orders keeps an entry for each.
func TestTwoShapesOfOneType(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestCompile(t, ts, `
class C:
    def m(self):
        return self.x

def make(*names):
    o = C()
    for n in names:
        setattr(o, n, n)
    return o

def load(o):
    return o.x

def method(o):
    return o.m()

def store(o):
    o.x = 1

a, b = make("x", "y"), make("y", "x")
for i in range(9):
    for o in a, b, make():
        store(o), load(o), method(o)
`, "<shapes>")
	globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
	if PyEval_EvalCode(ts, co.value(), asDict(globals), globals).IsNULL() {
		t.Fatalf("run: %s", formatExceptionForPanic(ts))
	}
	for name, base := range map[string]bytecode.Op{"load": bytecode.OpLoadAttr, "method": bytecode.OpLoadMethod, "store": bytecode.OpStoreAttr} {
		f := asFunction(PyDict_GetItemString(ts, globals, name)).funcCode
		for pc, in := range f.code {
			if in.Op.Base() != base {
				continue
			}
			c := cacheAt(f, pc)
			if !c.polymorphic {
				t.Errorf("%s has one entry", name)
				continue
			}
			type entry struct {
				kind  uint8
				shape *instanceShape
			}
			met := map[entry]bool{{c.kind, cacheShape(c)}: true}
			for i := range c.poly().entries {
				if e := &c.poly().entries[i]; e.kind != cacheEmpty {
					if k := (entry{e.kind, cacheShape(e)}); met[k] {
						t.Errorf("%s has two entries of the kind %d for one shape", name, e.kind)
					} else {
						met[k] = true
					}
				}
			}
			// The shapes of a, of b, and of an instance that has only x; the
			// store makes that one of an instance without attributes.
			if len(met) != 3 {
				t.Errorf("%s has %d entries, not 3", name, len(met))
			}
		}
	}
}

// TestUnpackFormsThatStep loops over enumerate and zip objects of several kinds:
// only those whose steps evalFast takes may give FOR_ITER a form, since each step
// of another would pay for the attempt.
func TestUnpackFormsThatStep(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, c := range []struct {
		iter string
		want bytecode.Op
	}{
		{"enumerate([1, 2])", bytecode.OpForIterEnumerate},
		{"enumerate(range(3), 5)", bytecode.OpForIterEnumerate},
		{"enumerate('ab')", bytecode.OpForIter},
		{"enumerate({1: 2}.items())", bytecode.OpForIter},
		{"enumerate(i for i in range(3))", bytecode.OpForIter},
		{"zip([1, 2], (3, 4))", bytecode.OpForIterZip},
		{"zip([1, 2], 'ab')", bytecode.OpForIter},
		{"zip([1, 2], (3, 4), strict=True)", bytecode.OpForIterZip},
		{"zip(*[iter([1, 2, 3, 4])] * 2)", bytecode.OpForIterZip},
		{"zip(*[iter([1, 2, 3, 4])] * 2, strict=True)", bytecode.OpForIter},
		{"zip((x for x in 'ab'), [1, 2], strict=True)", bytecode.OpForIter},
	} {
		co := marshalTestCompile(t, ts, "def f():\n    for a, b in "+c.iter+":\n        pass\nfor _ in range(3):\n    f()\n", "<unpack>")
		globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
		if PyEval_EvalCode(ts, co.value(), asDict(globals), globals).IsNULL() {
			t.Fatalf("%s: %s", c.iter, formatExceptionForPanic(ts))
		}
		found := false
		for _, in := range asFunction(PyDict_GetItemString(ts, globals, "f")).funcCode.code {
			if in.Op.Base() == bytecode.OpForIter {
				found = true
				if in.Op != c.want {
					t.Errorf("%s: the loop has %s, want %s", c.iter, in.Op, c.want)
				}
			}
		}
		if !found {
			t.Errorf("%s: no loop", c.iter)
		}
	}
}

// TestSiteOpGenericViews checks that dis, marshal and code comparison do not
// see the run-time forms.
func TestSiteOpGenericViews(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestCompile(t, ts, siteOpsSource, "<siteops>")
	cold := marshalTestCompile(t, ts, siteOpsSource, "<siteops>")
	before := marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION)
	globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
	if PyEval_EvalCode(ts, co.value(), asDict(globals), globals).IsNULL() {
		t.Fatalf("run: %s", formatExceptionForPanic(ts))
	}
	if string(marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION)) != string(before) {
		t.Error("marshal sees that the code has run")
	}
	if eq := PyObject_RichCompare(ts, co.value(), cold.value(), Py_EQ); !Is(eq, Py_True) {
		t.Error("code that has run differs from the same code that has not")
	}
	for op := bytecode.Op(255); op.IsRuntimeForm(); op-- {
		if !hasSiteOp(op.Base()) {
			continue
		}
		name := op.String()
		f := asFunction(PyDict_GetItemString(ts, globals, name)).funcCode
		for pc, in := range genericInstructions(f) {
			if in.Op != in.Op.Base() {
				t.Errorf("%s: the generic instruction %d is %s", name, pc, in.Op)
			}
		}
		// The sweep of the frames clears what this says is dead.
		live := func(instrs []bytecode.Instr) ([][]uint64, []int32) {
			return bytecode.LiveInOrWrittenRegisters(&bytecode.Code{Instrs: instrs, Handlers: f.coExceptiontable, NRegs: f.coStacksize}, f.coNlocalsplus)
		}
		based := slices.Clone(f.code)
		for pc := range based {
			based[pc].Op = based[pc].Op.Base()
		}
		in, stale := live(f.code)
		wantIn, wantStale := live(based)
		if !slices.EqualFunc(in, wantIn, slices.Equal[[]uint64]) || !slices.Equal(stale, wantStale) {
			t.Errorf("%s: the live registers are %v, not %v", name, in, wantIn)
		}
	}
}

// TestToolBeginsInsideCall turns the events of a tool, or a trace function, on
// and off in a function that a site has learned to call: the frames that run
// then report what they do from there on.
func TestToolBeginsInsideCall(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys
# The callbacks of importlib's module locks run now, not in the middle of the events.
gc.collect()

def result(f, *args):
    return repr(f(*args))

def fresh(source):
    ns = {}
    exec(source, ns)
    return ns["site"]

ONE = "def site(f, a):\n    return f(a)\n"

def leaf(a):
    return a

MON = sys.monitoring


def events(on, seen):
    if on:
        MON.use_tool_id(3, "calls")
        MON.register_callback(3, MON.events.PY_START, lambda code, at: seen.append(code.co_name))
        MON.register_callback(3, MON.events.PY_RETURN, lambda code, at, v: seen.append(v))
        MON.set_events(3, MON.events.PY_START | MON.events.PY_RETURN)
    else:
        MON.set_events(3, 0)
        MON.free_tool_id(3)


def switches(a):
    on, seen = a
    events(on, seen)
    return leaf("switched")


site = fresh(ONE)
seen = []
for _ in range(3):
    print([result(site, leaf, 1), result(site, switches, (True, seen)), result(site, leaf, 2), result(site, switches, (False, seen)), result(site, leaf, 3)])
print([x for x in seen if x != seen])


def tracer(frame, event, arg):
    lines.append((frame.f_code.co_name, event))
    return tracer


def traces(a):
    sys.settrace(tracer if a else None)
    return leaf(a)


lines = []
site = fresh(ONE)
print([result(site, f, a) for f, a in [(leaf, 1), (leaf, 2), (traces, 1), (leaf, 3), (traces, 0), (leaf, 4)] * 2])
print(lines)
`)
}
