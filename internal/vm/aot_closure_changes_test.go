package vm

import (
	"strings"
	"testing"
)

const aotChangesProgram = `
import sys, types, builtins, math, gc, _thread, weakref
mod = types.ModuleType('mod')
exec('''
N = 7
W = 1
def h(x): return x + N
def setN(v):
    global N
    N = v
class E:
    J = 4
''', mod.__dict__)
def f(a, b=5, *, k=6): return a + b + k
def f2(a, b=5, *, k=6): return 0
class A:
    Z = 1
    def b(self): return 1
class B(A):
    def q(self): return 2
class C(B):
    K = 3
    def m(self): return 4
class O: pass
I = 11
S = "str"
F = 1.5
T = True
NN = None
V = "v0"
UNUSED = 0
def setI(v):
    global I
    I = v
def setV(v):
    global V
    V = v
def setT(v):
    global T
    T = v
def setf(v):
    global f
    f = v
def delI():
    global I
    del I
def setK(o, v): o.K = v
def setW(m, v): m.N = v
def warm():
    for i in range(40):
        setI(I); setV(V); setT(T); setf(f); setK(C, C.K); setW(mod, mod.N); mod.setN(mod.N)
warm()
`

// ownMRO has a class X whose metaclass has an mro() of its own: a class with such a
// base can have no version.
const ownMRO = `class Meta(type):
    def mro(cls): return super().mro()
class X(metaclass=Meta):
    def b(self): return 9
`

// TestAOTClosureChanges runs programs that change, or do not change, something
// that a closure was checked for. The next check has to say what a check that
// looks at everything again says, and its values are those that the
// interpreter finds.
func TestAOTClosureChanges(t *testing.T) {
	changes := []string{
		"I = 12", "setI(12)", "setI(11)", "delI()", "del I", "globals()['I'] = 12", "globals().update(I=12)", "globals().pop('I')",
		"globals().setdefault('I', 3)", "globals().__ior__({'I': 12})", "exec('I = 12')", "exec('I = 12', globals())",
		"exec('I = 12', globals(), {})", "exec('global I\\nI = 12', globals(), {})", "exec('I = 12', {})",
		"dict.__setitem__(globals(), 'I', 12)", "del globals()['I']; globals()['I'] = 11", "del globals()['I']; globals()['I'] = 12",
		"globals()['I'] = 12; globals()['I'] = 11", "I = 11.0", "I = True", "I = 11", "S = 'str'", "S = 'st' + 'r'[:1]", "S = 'other'",
		"setT(1)", "setT(False)", "F = -1.5", "NN = 0",
		"for i in range(500): globals()['n%d' % i] = i",
		"for i in range(500): globals()['n%d' % i] = i\nsetI(12)",
		"for i in range(500): globals()['n%d' % i] = i\nsetV(12)",
		"setV('v1')", "del V", "del V\nV = 3", "V = 1", "globals()[3] = 4", "globals()[3] = 4\nI = 12",
		"class str2(str): pass\nglobals()[str2('I')] = 12", "class str2(str): pass\nglobals()[str2('newname')] = 12",
		"len = 3", "globals()['len'] = len", "builtins.len = abs", "del builtins.len", "vars(builtins)['len'] = 3", "vars(builtins).pop('len')",
		"builtins.len = len", "__builtins__ = {'repr': repr, 'len': len}", "builtins.f = 3", "builtins.I = 4", "builtins.__dict__.update(len=5)",
		"f.__code__ = f2.__code__", "f.__defaults__ = (6,)", "f.__defaults__ = None", "f.__defaults__ = (1, 2)", "del f.__defaults__", "f.__kwdefaults__ = {'k': 9}", "f.__kwdefaults__ = None",
		"f.__kwdefaults__['k'] = 9", "f.__kwdefaults__.clear()", "f.__kwdefaults__.update(k=9)", "f.__kwdefaults__.pop('k')", "f.__kwdefaults__.popitem()", "f.__kwdefaults__['z'] = 9", "f.__kwdefaults__[3] = 9", "del f.__kwdefaults__['k']",
		"f = f2", "setf(f2)", "setf(types.FunctionType(f.__code__, globals()))", "setf(types.FunctionType(f.__code__, {}))", "def f(a, b=5, *, k=6): return 1",
		"f.x = 1", "f.__name__ = 'g'", "f.__dict__ = {}", "f.__globals__['I'] = 12",
		"mod.N = 8", "setW(mod, 8)", "mod.setN(8)", "vars(mod).update(N=8)", "mod.__dict__['N'] = 8", "del mod.N", "delattr(mod, 'N')", "setattr(mod, 'N', 8)", "object.__setattr__(mod, 'N', 8)", "type(mod).__setattr__(mod, 'N', 8)", "mod.__dict__.clear()",
		"mod.__dict__.pop('h')", "mod.h.__code__ = f2.__code__", "mod.h = f", "mod.h.__globals__['N'] = 8",
		"class M(types.ModuleType): pass\nmod.__class__ = M", "class M(types.ModuleType):\n    N = property(lambda s: 99)\nmod.__class__ = M", "class M(types.ModuleType): pass\nmod.__class__ = M\nmod.__class__ = types.ModuleType",
		"mod.__init__('mod')", "mod.__init__('mod', 'doc')", "mod = types.ModuleType('x')", "mod = 3", "m = mod; del mod; mod = m", "mod.E.J = 5", "mod.E = 5", "mod.__getattr__ = lambda n: 3\ndel mod.N",
		"sys.modules['mod'] = mod\nimport importlib.util, importlib.machinery\nclass L:\n    def create_module(self, s): return None\n    def exec_module(self, m): m.N = 8\nmod.__spec__ = importlib.machinery.ModuleSpec('mod', L())\nclass Fi:\n    def find_spec(self, n, p, t=None): return importlib.machinery.ModuleSpec('mod', L()) if n == 'mod' else None\nsys.meta_path.insert(0, Fi())\nimportlib.reload(mod)",
		"math.sqrt = 3", "math.sqrt = math.sin", "del math.sqrt", "math.other = 1", "math = mod", "math.__dict__['sqrt'] = 0",
		"C.K = 4", "setK(C, 4)", "del C.K", "type.__setattr__(C, 'K', 4)", "C.m = f", "del C.m", "C.m.__code__ = f2.__code__", "C.b = f", "B.b = f", "A.b = f", "del A.b", "A.b.__code__ = f2.__code__", "A.b.__defaults__ = (1,)",
		"C.__bases__ = (O,)", "C.__bases__ = (O, B)", "B.__bases__ = (O,)", "A.__bases__ = (O,)", "B.Z = 2", "A.Z = 2",
		ownMRO + "C.__bases__ = (X,)", ownMRO + "C.__bases__ = (X,)\nC.K = 4", ownMRO + "B.__bases__ = (X,)", ownMRO + "B.__bases__ = (X,)\nB.b = f",
		"class Meta(type): pass\nC.__class__ = Meta", "class Meta(type):\n    K = property(lambda c: 9)\nC.__class__ = Meta", "class Meta(type): pass\nA.__class__ = Meta",
		"C = O", "C = A", "class C(B):\n    K = 3\n    def m(self): return 4", "C.__name__ = 'D'", "C.__abstractmethods__ = {'x'}", "C.new = 1", "C.__doc__ = 'x'", "C.__init__ = f", "C.__new__ = f", "C.__annotations__ = {}", "C.__module__ = 'q'", "C.__qualname__ = 'q'",
		"C.__type_params__ = ()", "C().x = 3", "A.__init_subclass__()", "class Late(C): pass", "class Late(C): pass\nLate.K = 5",
		"gc.collect()", "gc.collect()\nI = 12", "gc.collect()\nsetI(12)", "gc.collect()\nC.K = 4", "gc.collect()\nf.__defaults__ = (6,)", "gc.collect()\nmod.setN(8)",
		"L = _thread.allocate_lock(); L.acquire()\ndef th():\n    setI(12); L.release()\n_thread.start_new_thread(th, ()); L.acquire()",
		"L = _thread.allocate_lock(); L.acquire()\ndef th():\n    mod.setN(8); setV(1); L.release()\n_thread.start_new_thread(th, ()); L.acquire()",
		"for I in (11, 12): pass", "import math as I", "from math import pi as I", "from math import *", "with open('/dev/null') as I: pass", "try: 1/0\nexcept Exception as I: pass", "def I(): pass", "class I: pass", "(I := 12)", "I += 1", "[I := i for i in range(3)]", "[I for I in range(3)]", "match 12:\n    case I: pass", "type I = int", "import sys as mod", "I, S = 12, 'str'",
		"globals()['f'].__code__ = f.__code__.replace(co_name='other')", "f.__code__ = f.__code__.replace()", "f.__code__ = f.__code__",
		"import copy\nglobals().update(copy.copy({'I': 12}))", "locals()['I'] = 12", "vars()['I'] = 12", "sys._getframe().f_locals['I'] = 12", "sys._getframe().f_globals['I'] = 12", "sys._getframe().f_builtins['len'] = 12",
		"f.__builtins__['len'] = 3",
		"weakref.ref(C)\nweakref.finalize(O(), lambda: setI(12))", "class De:\n    def __del__(self): setI(12)\nd = De(); del d; gc.collect()",
	}
	for _, warmAfter := range []bool{false, true} {
		shared := newAttrTest(t)
		for _, change := range changes {
			a := shared
			if strings.Contains(change, "builtins") || strings.Contains(change, "len") || strings.Contains(change, "math") || strings.Contains(change, "sys") {
				a = newAttrTest(t) // it changes more than its globals
			} else {
				g := PyDict_New()
				if PyDict_SetItemString(a.ts, g, "__builtins__", PyEval_GetBuiltins(a.ts)) < 0 {
					t.Fatal(formatExceptionForPanic(a.ts))
				}
				a.globals = g
			}
			aotTestChange(t, a, change, warmAfter)
		}
	}
}

// aotTestChange is TestAOTClosureChanges for one program; warmAfter fills the
// inline caches of the stores after the first check as well.
func aotTestChange(t *testing.T, a *attrTest, change string, warmAfter bool) {
	a.run(aotChangesProgram)
	path, path2 := "m.py", "m2.py"
	nf := 0
	fn := func(p, expr string) *AOTFunc {
		nf++
		f := &AOTFunc{Path: p, slot: 5100 + nf}
		asFunction(a.eval(expr)).funcCode.setAOT(f)
		return f
	}
	type gl struct {
		g    *AOTGlobal
		expr string
	}
	g := func(expr string, g AOTGlobal) gl {
		if g.Path == "" {
			g.Path = path
		}
		return gl{&g, expr}
	}
	gf := g("f", AOTGlobal{Kind: AOTGlobalFunc, Name: "f", Func: fn(path, "f")})
	gmod := g("mod", AOTGlobal{Kind: AOTGlobalModule, Name: "mod"})
	gmath := g("math", AOTGlobal{Kind: AOTGlobalModule, Name: "math"})
	gC := g("C", AOTGlobal{Kind: AOTGlobalClass, Name: "C"})
	gE := g("mod.E", AOTGlobal{Kind: AOTGlobalClass, Name: "E", Of: gmod.g})
	mf, bf := fn(path, "C.m"), fn(path, "A.b")
	all := [][]gl{
		{g("I", AOTGlobal{Kind: AOTGlobalInt, Name: "I", Int: 11})},
		{g("S", AOTGlobal{Kind: AOTGlobalStr, Name: "S", Str: "str"}), g("F", AOTGlobal{Kind: AOTGlobalFloat, Name: "F", Float: 1.5}), g("T", AOTGlobal{Kind: AOTGlobalBool, Name: "T", Int: 1}), g("NN", AOTGlobal{Kind: AOTGlobalNone, Name: "NN"})},
		{g("V", AOTGlobal{Kind: AOTGlobalVar, Name: "V"}), g("I", AOTGlobal{Kind: AOTGlobalVar, Name: "I"})},
		{gf, g("f.__defaults__[-1]", AOTGlobal{Kind: AOTGlobalDefault, Of: gf.g, Index: 1}), g("f.__kwdefaults__['k']", AOTGlobal{Kind: AOTGlobalKwDefault, Of: gf.g, Name: "k"})},
		{gmod, g("mod.N", AOTGlobal{Kind: AOTGlobalInt, Of: gmod.g, Name: "N", Int: 7}), g("mod.h", AOTGlobal{Kind: AOTGlobalFunc, Of: gmod.g, Name: "h", Func: fn(path2, "mod.h")}), g("mod.N", AOTGlobal{Kind: AOTGlobalVar, Path: path2, Name: "N"}), gE, g("mod.E.J", AOTGlobal{Kind: AOTGlobalInt, Of: gE.g, Name: "J", Int: 4})},
		{gmath, g("math.sqrt", AOTGlobal{Kind: AOTGlobalMath, Of: gmath.g, Name: "sqrt", Math: AOTMathSqrt})},
		{g("len", AOTGlobal{Kind: AOTGlobalBuiltin, Name: "len", Builtin: AOTBuiltinLen})},
		{gC, g("C.K", AOTGlobal{Kind: AOTGlobalInt, Of: gC.g, Name: "K", Int: 3}), g("C.m", AOTGlobal{Kind: AOTGlobalFunc, Of: gC.g, Name: "m", Func: mf}), g("C.b", AOTGlobal{Kind: AOTGlobalFunc, Of: gC.g, Name: "b", Func: bf}), g("C.Z", AOTGlobal{Kind: AOTGlobalVar, Of: gC.g, Name: "Z"})},
	}
	env := aotEnvOf(a.ts)
	env.funcs = growTo(env.funcs, 5200)
	env.globals = growTo(env.globals, 300)
	env.closures = growTo(env.closures, 300)
	slot := 200
	var ks []*AOTClosure
	seen := map[*AOTGlobal]bool{}
	for i, gs := range all {
		k := &AOTClosure{Path: path, slot: 200 + i}
		for _, x := range gs {
			if !seen[x.g] {
				seen[x.g] = true
				x.g.slot = slot
				slot++
			}
			k.Globals = append(k.Globals, x.g)
		}
		ks = append(ks, k)
	}
	caller := asFunction(a.eval("setI"))
	text := func(expr string) string {
		v := PyRun_StringFlags(a.ts, []byte("repr("+expr+")"), Py_eval_input, a.globals, a.globals, nil)
		if v.IsNULL() {
			PyErr_Clear(a.ts)
			return "error"
		}
		return asStr(v).goString()
	}
	for i, k := range ks {
		if !AOTCheck(a.ts, caller, k) {
			t.Fatalf("closure %d does not hold at first", i)
		}
	}
	if warmAfter {
		a.run("warm()\n")
		for i, k := range ks {
			if !AOTCheck(a.ts, caller, k) {
				t.Fatalf("closure %d does not hold after warm", i)
			}
		}
	}
	if PyRun_StringFlags(a.ts, []byte(change+"\n"), Py_file_input, a.globals, a.globals, nil).IsNULL() {
		t.Logf("%q raises", change)
		PyErr_Clear(a.ts)
	}
	epoch := env.epoch
	res := func() (oks []bool, vals []string) {
		for i, k := range ks {
			ok := AOTCheck(a.ts, caller, k)
			oks = append(oks, ok)
			if !ok {
				vals = append(vals, "-")
				continue
			}
			// All values first: a __repr__ can start a frame sweep, which
			// drops them.
			found := make([]Value, len(all[i]))
			for j, x := range all[i] {
				found[j] = AOTGlobalValue(a.ts, x.g)
			}
			s := ""
			for _, v := range found {
				s += asStr(PyObject_Repr(a.ts, v)).goString() + ";"
			}
			vals = append(vals, s)
		}
		return
	}
	_, v1 := res()
	env.changed()
	_, v2 := res()
	for i := range ks {
		if v1[i] != v2[i] {
			t.Errorf("STALE %q warm %v closure %d: %s, fresh %s (epoch %d)", change, warmAfter, i, v1[i], v2[i], epoch)
		}
		if v1[i] != "-" {
			var w []string
			for _, x := range all[i] {
				w = append(w, text(x.expr))
			}
			if want := strings.Join(w, ";") + ";"; want != v1[i] {
				t.Errorf("WRONG %q warm %v closure %d: %s, interpreter %s", change, warmAfter, i, v1[i], want)
			}
		}
	}
}
