package vm

import (
	"runtime/debug"
	"testing"
)

// The tests of the methods that frameless code calls (aot_method.go): when a
// site has an answer for a method whose names it did not know before.

// methodTest is a program whose methods are compiled functions, as far as a
// site and the checks can tell.
type methodTest struct {
	*attrTest
	entry *PyFunctionObject // the function whose calls check the closure k
	k     *AOTClosure
}

func newMethodTest(t *testing.T, src string) *methodTest {
	// A garbage collection starts an epoch.
	percent := debug.SetGCPercent(-1)
	t.Cleanup(func() { debug.SetGCPercent(percent) })
	m := &methodTest{attrTest: newAttrTest(t), k: &AOTClosure{Path: "entry.py"}}
	m.run(src + "\ndef entry(): pass\n")
	m.entry = asFunction(m.eval("entry"))
	AOTRegisterClosure(m.k)
	return m
}

// compiled registers a compiled function of the file path, with the names it
// reads, and binds the code of the function fn to it.
func (m *methodTest) compiled(path string, names []*AOTGlobal, fn string) *AOTFunc {
	m.t.Helper()
	f := &AOTFunc{Path: path, Qualname: "test", Firstlineno: -1, Start: func(*ThreadState, *AOTFrame) int { return 0 }}
	AOTRegister(f)
	if names != nil {
		f.Closure = &AOTClosure{Path: path, Globals: names}
		AOTRegisterClosure(f.Closure)
	}
	asFunction(m.eval(fn)).funcCode.setAOT(f)
	return f
}

// enter checks the closure of the entry.
func (m *methodTest) enter() {
	m.t.Helper()
	if !AOTCheck(m.ts, m.entry, m.k) {
		m.t.Error("the closure of the entry does not hold")
	}
}

// want enters and asks the only member of the site s for the method of obj,
// once for each of answers (-1: none).
func (m *methodTest) want(when string, s *AOTSite, obj string, answers ...int) {
	m.t.Helper()
	for i, want := range answers {
		m.enter()
		got := -1
		if v, _ := m.view(s, m.eval(obj)); v.Which(0) != aotNoIndex {
			got = int(v.Which(0))
		}
		if got != want {
			m.t.Errorf("%s: call %d of the method of %s has the answer %d, want %d", when, i, obj, got, want)
		}
	}
}

func TestAOTMethodReady(t *testing.T) {
	m := newMethodTest(t, `
count = 0
def g(): return 1
def h(): return 2
class A:
    total = 0
    def m(self): return g()
    @staticmethod
    def s(x): return x
    @classmethod
    def c(cls): return cls
class B(A):
    def m(self): return 2
a, b = A(), B()
`)
	g := m.compiled("a.py", nil, "g")
	gg := &AOTGlobal{Kind: AOTGlobalFunc, Path: "a.py", Name: "g", Func: g}
	am := m.compiled("a.py", []*AOTGlobal{gg}, "A.m")
	bm := m.compiled("a.py", nil, "B.m")
	s := attrSite(AOTMember{Kind: AOTMemberMethod, Name: "m", Funcs: []*AOTFunc{am, bm}})
	m.want("at first", s, "a", -1, 0, 0)
	m.want("of another class", s, "b", -1, 1, 1)
	m.want("again", s, "a", 0, 0)
	if v, _ := m.view(s, m.eval("a")); !Is(v.Method(0), m.eval("A.m")) || !Is(AOTMethodValue(m.ts, am), m.eval("A.m")) {
		t.Error("not the function of A.m")
	}

	// Other names and attributes start no epoch.
	epoch := m.ts.aotEnv.epoch
	m.run("count += 1\nA.total += 1\na.x = 1\n")
	if m.ts.aotEnv.epoch != epoch {
		t.Error("a store that concerns no compiled code starts an epoch")
	}
	m.want("after stores", s, "a", 0)

	// What A.m reads changes, and is restored.
	m.run("old = g\ng = h\n")
	m.want("after g = h", s, "a", -1, -1)
	m.want("after g = h", s, "b", 1)
	m.run("g = old\n")
	m.want("after g = old", s, "a", 0)
	m.run("del g\n")
	m.want("after del g", s, "a", -1, -1)
	m.run("g = old\n")
	m.want("after g = old", s, "a", 0)

	// The method is replaced, and restored.
	m.run("old = A.m\nA.m = lambda self: 3\n")
	m.want("after A.m = ...", s, "a", -1, -1)
	m.run("A.m = old\n")
	m.want("after A.m = old", s, "a", 0)
	m.run("def f(self): pass\nold_code = A.m.__code__\nA.m.__code__ = f.__code__\n")
	m.want("after A.m.__code__ = ...", s, "a", -1, -1)
	m.run("A.m.__code__ = old_code\n")
	m.want("after A.m.__code__ = old", s, "a", 0)

	// Another function object of the same code.
	m.run("import types\nA.m = types.FunctionType(old_code, globals())\n")
	m.want("after A.m = FunctionType(...)", s, "a", -1, 0)
	if !Is(AOTMethodValue(m.ts, am), m.eval("A.m")) {
		t.Error("not the new function of A.m")
	}

	// A collection drops what was found, but not which methods there are.
	m.ts.aotEnv.drop()
	m.want("after a collection", s, "a", 0)
	m.want("after a collection", s, "b", 1)

	// Static methods and class methods.
	as := m.compiled("a.py", nil, "A.s")
	ac := m.compiled("a.py", nil, "A.c.__func__")
	ss := attrSite(AOTMember{Kind: AOTMemberStatic, Name: "s", Funcs: []*AOTFunc{as}})
	sc := attrSite(AOTMember{Kind: AOTMemberClass, Name: "c", Funcs: []*AOTFunc{ac}})
	m.want("the static method", ss, "b", -1, 0)
	m.want("the class method", sc, "b", -1, 0)
	m.run("def s2(x): pass\nA.__dict__['c'].__init__(s2)\n")
	m.want("after classmethod.__init__", sc, "b", -1, -1)
	sm := attrSite(AOTMember{Kind: AOTMemberMethod, Name: "s", Funcs: []*AOTFunc{as}})
	m.want("the static method as a method", sm, "b", -1, -1)
}

// TestAOTMethodConflicts: the records of the calls of a compiled function are
// for one function object, the one that the closure names, or that a site met
// last.
func TestAOTMethodConflicts(t *testing.T) {
	m := newMethodTest(t, `
def make():
    class A:
        def m(self): return 1
    return A
A, B = make(), make()
a, b, f = A(), B(), B.m
`)
	am := m.compiled("a.py", nil, "A.m")
	if m.eval("B.m").O == m.eval("A.m").O || asFunction(m.eval("B.m")).funcCode.coAOT != am {
		t.Fatal("not two functions of one code object")
	}
	s := attrSite(AOTMember{Kind: AOTMemberMethod, Name: "m", Funcs: []*AOTFunc{am}})
	m.want("at first", s, "a", -1, 0)
	m.want("the other one", s, "b", -1, 0)
	m.want("the first again", s, "a", -1, 0)
	// A closure names the function of B.
	m.k = &AOTClosure{Path: "a.py", Globals: []*AOTGlobal{{Kind: AOTGlobalFunc, Path: "a.py", Name: "f", Func: am}}}
	AOTRegisterClosure(m.k)
	m.want("with a closure that names B.m", s, "a", -1, -1)
	if !Is(AOTMethodValue(m.ts, am), m.eval("f")) {
		t.Error("the method replaced the function that the closure names")
	}
	m.want("with a closure that names B.m", s, "b", -1, 0)
	// It does not go on for ever.
	epoch := m.ts.aotEnv.epoch
	for range 100 {
		for _, obj := range []string{"a", "b"} {
			m.enter()
			m.view(s, m.eval(obj))
		}
	}
	if n := m.ts.aotEnv.epoch - epoch; n > 2*aotMethodChanges {
		t.Errorf("%d epochs for two function objects", n)
	}
}

// TestAOTReady: code with a frame makes a method ready at the call.
func TestAOTReady(t *testing.T) {
	m := newMethodTest(t, `
def g(): return 1
class A:
    def m(self): return g()
f, other = A.m, lambda self: 0
`)
	g := m.compiled("a.py", nil, "g")
	am := m.compiled("a.py", []*AOTGlobal{{Kind: AOTGlobalFunc, Path: "a.py", Name: "g", Func: g}}, "A.m")
	frame := &AOTFrame{fGlobals: m.entry.funcGlobals, fBuiltins: m.entry.funcBuiltins, fExecutable: valueOf(m.entry.funcCode).O}
	ready := func(fn string) bool { return AOTMakeReady(m.ts, frame, m.k, m.eval(fn), am) }
	m.enter()
	if f := m.eval("f"); AOTReady(m.ts, f, am) || !ready("f") || !AOTReady(m.ts, f, am) {
		t.Error("A.m is not made ready")
	}
	if ready("other") || ready("3") || ready("A") {
		t.Error("another object is ready")
	}
	m.run("old = g\ng = other\n")
	if ready("f") {
		t.Error("ready with another g")
	}
	m.run("g = old\n")
	if !ready("f") {
		t.Error("not ready with g again")
	}
}
