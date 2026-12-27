package vm

import (
	"strings"
	"testing"
)

// closureProgram is a program with a name of each kind that a closure can
// have. orig_* keep what the names hold at first.
const closureProgram = `
import builtins, gc, math, types, weakref
def f(x, y=2, *, z=3): return x + y + z
def g(x): return f(x)
def enter(x): return g(x)
class A:
    K = 7
    __name__ = "zz"
    def __init__(self): pass
    def m(self): return 1
    @staticmethod
    def s(x): return x
    @classmethod
    def c(cls): return 1
    @property
    def p(self): return 2
class B(A): pass
class Other:
    K = 7
M = types.ModuleType("M")
M.K = 5
M.h = lambda: 0
N, F, T, S, O, V = 10, 0.0, True, "abc", None, [1]
orig = dict(globals())
code_f, code_g, code_h, code_m, code_s = f.__code__, g.__code__, M.h.__code__, A.m.__code__, A.s.__code__
code_init = A.__init__.__code__
orig_math, orig_len, orig_sqrt = dict(math.__dict__), len, math.sqrt
def is_f(v, code): return type(v) is types.FunctionType and v.__code__ == code and v.__globals__ is globals()
def is_class(v):
    if not isinstance(v, type) or not v.__flags__ >> 9 & 1:
        return False
    return all(getattr(type(v), x) == getattr(type, x) for x in ("__call__", "__getattribute__", "__setattr__", "__delattr__"))
def set_f(v):
    global f
    f = v
def set_N(v):
    global N
    N = v
def set_V(v):
    global V
    V = v
def del_V():
    global V
    del V
def set_K(m, v): m.K = v
def restore():
    b = builtins.__dict__
    b["len"] = orig_len
    f0 = orig["f"]
    f0.__code__, f0.__defaults__, f0.__kwdefaults__ = code_f, (2,), {"z": 3}
    m = orig["M"]
    m.__class__ = types.ModuleType
    m.K, m.h = 5, h0
    a = orig["A"]
    a.K, a.m, a.s, a.__init__ = 7, m0, s0, init0
    orig["B"].__bases__ = (a,)
    for name in "K", "m", "s", "p", "c":
        if name in orig["B"].__dict__:
            delattr(orig["B"], name)
    orig["math"].sqrt = orig_sqrt
    d = globals()
    for name, v in orig.items():
        if name not in d or d[name] is not v:
            d[name] = v
    for name in "len", "sqrt", "extra":
        d.pop(name, None)
h0, m0, s0, init0 = M.h, A.m, A.__dict__["s"], A.__init__
# The caches of the instructions are filled before the first check.
for _ in range(100):
    set_f(f); set_N(10); set_V(V); set_K(M, 5); set_K(A, 7)
`

// closureChanges are statements that replace, delete or put back what the
// names of closureProgram hold, or that change something close to them.
var closureChanges = []string{
	"set_f(1)", "set_f(g)", "set_f(f)", "set_f(lambda x: x)", "del f", "globals()['f'] = 1", "globals().update(f=1)",
	"globals().pop('f')", "f1 = f; del f; globals().setdefault('f', f1)", "globals().setdefault('f', 1)",
	"def f(x, y=2, *, z=3): return x + y + z", "def f(x, y=2, *, z=3): return x - y - z",
	"f.__code__ = g.__code__", "f.__code__ = f.__code__.replace()", "f.__code__ = f.__code__.replace(co_consts=(1, 2, 3))",
	"f.__defaults__ = (5,)", "f.__defaults__ = None", "f.__defaults__ = ()", "f.__defaults__ = (4, 5)", "del f.__defaults__",
	"f.__kwdefaults__ = {'z': 9}", "f.__kwdefaults__ = None", "f.__kwdefaults__['z'] = 9", "del f.__kwdefaults__['z']",
	"f.__kwdefaults__.clear()", "f.__kwdefaults__.update(z=[])", "f.__kwdefaults__.pop('z')", "f.__kwdefaults__.popitem()",
	"f.__kwdefaults__[3] = 4", "f.__kwdefaults__.update((str(i), i) for i in range(99))",
	"f.extra = 1", "f.__name__ = 'q'", "f.__dict__['K'] = 1",
	"g = f", "g = types.FunctionType(g.__code__, globals())", "g = types.FunctionType(g.__code__, dict(globals()))",
	"len = 1", "len = len", "builtins.len = 1", "del builtins.len", "builtins.__dict__['len'] = max", "builtins.extra = 1; del builtins.extra",
	"extra = 1", "extra = 1; del extra", "globals()['len'] = orig_len",
	"math.sqrt = 1", "del math.sqrt", "math.sqrt = math.sin", "math.sqrt = math.sqrt", "math = 1", "math = M", "math = types.ModuleType('math')",
	"math.__dict__.clear(); math.__dict__.update(orig_math)", "math.pi = 3.14; math.pi = orig_math['pi']",
	"M.K = 6", "set_K(M, 6)", "set_K(M, 5)", "del M.K", "M.K = 5.0", "M.K = True", "M.__dict__['K'] = 6", "M.__dict__.update(K=6)", "M.extra = 1",
	"M.h = f", "M.h = lambda: 0", "M.h = h0", "del M.h", "del M", "M = 3", "M2 = types.ModuleType('M'); M2.K = 5; M2.h = M.h; M = M2",
	"M2 = types.ModuleType('M'); M2.K = 6; M2.h = M.h; M = M2",
	"class Mod(types.ModuleType):\n    K = property(lambda self: 8)\nM.__class__ = Mod",
	"class Mod(types.ModuleType):\n    def __getattribute__(self, name): return 8\nM.__class__ = Mod",
	"for i in range(500): setattr(M, 'a%d' % i, i)", "M.__dict__[3] = 4", "M.__getattr__ = lambda name: 8", "M.__dict__.clear()",
	"A.K = 8", "set_K(A, 8)", "set_K(A, 7)", "B.K = 8", "set_K(B, 8)", "del A.K", "type.__setattr__(A, 'K', 8)", "A.K = 7.0", "A.K = property(lambda self: 7)",
	"class D:\n    def __get__(self, obj, typ): return 7\nA.K = D()", "class D: pass\nA.K = d = D(); D.__get__ = lambda *a: 7",
	"A.m = 1", "A.m = m0", "A.m = lambda self: 1", "A.m = staticmethod(m0)", "A.m = classmethod(m0)", "del A.m", "B.m = 4", "B.m = m0",
	"A.s = 1", "A.s = staticmethod(m0)", "A.s = staticmethod(A.s)", "A.s = A.s", "A.s = classmethod(A.s)", "A.__dict__['s'].__init__(m0)", "del A.s",
	"A.__init__ = m0", "del A.__init__", "A.__init__ = f",
	"A.p = 1", "A.__name__ = 'Q'", "A.__doc__ = 'd'", "A = B", "A = 5", "del A", "del B", "B = A",
	"B.__bases__ = (Other,)", "B.__bases__ = (Other, A)", "B.__bases__ = (A, Other)", "Other.K = 9",
	"class Meta(type):\n    K = property(lambda cls: 9)\nclass A(metaclass=Meta):\n    K = 7",
	"class A:\n    K = 7\n    def m(self): return 1",
	"class Meta(type):\n    K = property(lambda cls: 9)\nclass A(metaclass=type('M0', (type,), {})):\n    K = 7\n    m, s, __init__ = m0, s0, init0\nB = A\nset_K(A, 7)\nA.__class__ = Meta",
	"import abc\nclass A(abc.ABC):\n    K = 7\n    m, s, __init__ = m0, s0, init0",
	"class Meta(type):\n    K = 9\nclass A(metaclass=Meta):\n    K = 7\n    m, s, __init__ = m0, s0, init0\nMeta.K = property(lambda cls: 9)",
	"class Meta(type): pass\nclass A(metaclass=Meta):\n    K = 7\n    m, s, __init__ = m0, s0, init0\nMeta.__call__ = lambda cls: 1",
	"class Meta(type): pass\nclass A(metaclass=Meta):\n    K = 7\n    m, s, __init__ = m0, s0, init0\nMeta.__getattribute__ = lambda cls, n: 1",
	"set_N(11)", "set_N(10)", "set_N(10.0)", "N = True", "N = 10", "del N", "N = 1 << 70", "class I(int): pass\nN = I(10)",
	"F = -0.0", "F = 0.0", "F = 0", "F = float('nan')", "T = 1", "T = False", "T = True", "S = 'abd'", "S = ''.join(['a', 'bc'])", "S = b'abc'",
	"class U(str): pass\nS = U('abc')", "S = 'abc\\0'", "O = 0", "O = None", "del O",
	"set_V(1)", "set_V([2])", "V = 2.5", "V = None", "V = f", "del_V()", "del V", "del_V(); set_V(3)", "del V\nglobals()['V'] = 4",
	"for i in range(500): globals()['a%d' % i] = i", "for i in range(500): globals().pop('a%d' % i, None)",
	"exec('N = 11', globals())", "exec('global N\\nN = 11', globals(), {})", "exec('N = 11', globals(), {})", "exec('def f(): pass', {})",
	"import math", "import math as M", "from math import sqrt as f", "for N in range(12): pass", "for N in range(11): pass",
	"with __import__('contextlib').nullcontext(3) as V: pass", "[N := i for i in range(3)]", "try: 1/0\nexcept Exception as S: pass",
	"gc.collect()", "gc.collect(); set_V(8); gc.collect()", "globals().__init__(N=11)", "globals().__ior__({'N': 11})", "d = globals(); d |= {'S': 'x'}; del d",
	"globals()[3] = 4", "globals().pop(3, None)", "while globals(): globals().popitem()",
}

// TestAOTClosureNames changes the names of closures in every way, and
// compares what the checks say with the interpreter's own loads of the names.
func TestAOTClosureNames(t *testing.T) {
	const path = "closure_test.py"
	funcs := map[string]*AOTFunc{}
	hashes := map[string][32]byte{}
	for i, name := range []string{"f", "g", "enter", "<lambda>", "A.m", "A.s", "A.__init__"} {
		funcs[name] = &AOTFunc{Path: path, Qualname: name, Firstlineno: 1_000_000 + i, Hash: [32]byte{1}, Entry: func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value { return AOTRefused }}
		AOTRegister(funcs[name])
	}
	before := aotTestCode
	defer func() { aotTestCode = before }()
	aotTestCode = func(co *PyCodeObject) *AOTFunc {
		f := funcs[co.coQualname.goString()]
		if f == nil || co.coFilename.goString() != "<string>" {
			return nil
		}
		// The first code of a name is that of its function.
		hash, ok := AOTCodeHash(co)
		if first, seen := hashes[f.Qualname]; !ok || seen && first != hash {
			return nil
		} else if !seen {
			hashes[f.Qualname] = hash
		}
		return f
	}
	a := newAttrTest(t)
	// eval is the value of an expression, NULL when it raises.
	eval := func(src string) Value {
		v := PyRun_StringFlags(a.ts, []byte(src), Py_eval_input, a.globals, a.globals, nil)
		PyErr_Clear(a.ts)
		return v
	}
	a.run(closureProgram)
	enter := asFunction(a.eval("enter"))
	helpers := a.eval("dict(is_f=is_f, is_class=is_class, types=types, A0=A, codes=(code_f, code_g, code_h, code_m, code_s, code_init), len0=len, sqrt0=math.sqrt)")
	_ = PyDict_SetItemString(a.ts, helpers, "__builtins__", PyDict_Copy(a.ts, a.eval("builtins.__dict__")))

	// A name of a closure, the expression of its load, and whether v, its
	// value, is what it has to be.
	type name struct {
		g         *AOTGlobal
		expr, has string
	}
	gf := &AOTGlobal{Kind: AOTGlobalFunc, Path: path, Name: "f", Func: funcs["f"]}
	gm := &AOTGlobal{Kind: AOTGlobalModule, Path: path, Name: "M"}
	gmath := &AOTGlobal{Kind: AOTGlobalModule, Path: path, Name: "math"}
	ga := &AOTGlobal{Kind: AOTGlobalClass, Path: path, Name: "A"}
	gb := &AOTGlobal{Kind: AOTGlobalClass, Path: path, Name: "B"}
	isModule, isClass := "type(v) is types.ModuleType", "is_class(v)"
	closures := map[string][]name{
		"functions": {
			{gf, "f", "is_f(v, codes[0])"},
			{&AOTGlobal{Kind: AOTGlobalFunc, Path: path, Name: "g", Func: funcs["g"]}, "g", "is_f(v, codes[1])"},
			{&AOTGlobal{Kind: AOTGlobalConst, Func: funcs["f"], Index: 0}, "f.__code__.co_consts[0]", "True"},
		},
		"defaults": {
			{gf, "f", "is_f(v, codes[0])"},
			{&AOTGlobal{Kind: AOTGlobalDefault, Of: gf, Index: 1}, "f.__defaults__[-1]", "True"},
			{&AOTGlobal{Kind: AOTGlobalKwDefault, Of: gf, Name: "z"}, "f.__kwdefaults__['z']", "True"},
		},
		"builtins": {
			{&AOTGlobal{Kind: AOTGlobalBuiltin, Path: path, Name: "len", Builtin: AOTBuiltinLen}, "len", "v is len0"},
			{gmath, "math", isModule},
			{&AOTGlobal{Kind: AOTGlobalMath, Of: gmath, Name: "sqrt", Math: AOTMathSqrt}, "math.sqrt", "v is sqrt0"},
		},
		"module": {
			{gm, "M", isModule},
			{&AOTGlobal{Kind: AOTGlobalInt, Of: gm, Name: "K", Int: 5}, "M.K", "type(v) is int and v == 5"},
			{&AOTGlobal{Kind: AOTGlobalFunc, Of: gm, Name: "h", Func: funcs["<lambda>"]}, "M.h", "is_f(v, codes[2])"},
		},
		"class": {
			{ga, "A", isClass},
			{&AOTGlobal{Kind: AOTGlobalInt, Of: ga, Name: "K", Int: 7}, "A.K", "type(v) is int and v == 7"},
			{&AOTGlobal{Kind: AOTGlobalFunc, Of: ga, Name: "m", Func: funcs["A.m"]}, "A.m", "is_f(v, codes[3])"},
			{&AOTGlobal{Kind: AOTGlobalFunc, Of: ga, Name: "s", Func: funcs["A.s"]}, "A.s", "is_f(v, codes[4])"},
			// type has an __init__ too, which does not hide the class's.
			{&AOTGlobal{Kind: AOTGlobalFunc, Of: ga, Name: "__init__", Func: funcs["A.__init__"]}, "A.__init__", "is_f(v, codes[5])"},
		},
		"inherited": {
			{gb, "B", isClass},
			{&AOTGlobal{Kind: AOTGlobalInt, Of: gb, Name: "K", Int: 7}, "B.K", "type(v) is int and v == 7"},
			{&AOTGlobal{Kind: AOTGlobalFunc, Of: gb, Name: "m", Func: funcs["A.m"]}, "B.m", "is_f(v, codes[3])"},
		},
		"constants": {
			{&AOTGlobal{Kind: AOTGlobalInt, Path: path, Name: "N", Int: 10}, "N", "type(v) is int and v == 10"},
			{&AOTGlobal{Kind: AOTGlobalFloat, Path: path, Name: "F"}, "F", "type(v) is float and str(v) == '0.0'"},
			{&AOTGlobal{Kind: AOTGlobalBool, Path: path, Name: "T", Int: 1}, "T", "v is True"},
			{&AOTGlobal{Kind: AOTGlobalStr, Path: path, Name: "S", Str: "abc"}, "S", "type(v) is str and v == 'abc'"},
			{&AOTGlobal{Kind: AOTGlobalNone, Path: path, Name: "O"}, "O", "v is None"},
		},
		"variables": {
			{&AOTGlobal{Kind: AOTGlobalVar, Path: path, Name: "V"}, "V", "True"},
			{&AOTGlobal{Kind: AOTGlobalVar, Path: path, Name: "N"}, "N", "True"},
		},
		// A load of these gives something else than the class has.
		"hidden by type": {{ga, "A", isClass}, {&AOTGlobal{Kind: AOTGlobalStr, Of: ga, Name: "__name__", Str: "zz"}, "A.__name__", "v == 'zz'"}},
		"bound":          {{ga, "A", isClass}, {&AOTGlobal{Kind: AOTGlobalVar, Of: ga, Name: "c"}, "A.c", "False"}},
	}
	ks := map[string]*AOTClosure{}
	for what, names := range closures {
		k := &AOTClosure{Path: path}
		for _, n := range names {
			k.Globals = append(k.Globals, n.g)
		}
		AOTRegisterClosure(k)
		ks[what] = k
	}
	held := map[string]int{}
	check := func(when string, all bool) {
		t.Helper()
		for what, names := range closures {
			k := ks[what]
			want := true
			for _, n := range names {
				v := eval(n.expr)
				if v.IsNULL() {
					want = false
					break
				}
				_ = PyDict_SetItemString(a.ts, helpers, "v", v)
				has := PyRun_StringFlags(a.ts, []byte(n.has), Py_eval_input, helpers, helpers, nil)
				if has.IsNULL() {
					t.Fatal(formatExceptionForPanic(a.ts))
				}
				want = want && PyObject_IsTrue(a.ts, has) == 1
			}
			for i := range 2 {
				ok := AOTCheck(a.ts, enter, k)
				if ok != want && (ok || all) {
					t.Errorf("%s: %s: check %d says %v", when, what, i+1, ok)
				}
				if !ok {
					continue
				}
				held[what]++
				var values []Value // before Python code runs again
				for _, n := range names {
					values = append(values, AOTGlobalValue(a.ts, n.g))
				}
				for i, n := range names {
					if v := eval(n.expr); !Is(values[i], v) {
						t.Errorf("%s: %s: the value of %s is another one", when, what, n.expr)
					}
				}
			}
		}
	}
	restore := asFunction(a.eval("restore"))
	put := func() {
		t.Helper()
		if PyObject_CallNoArgs(a.ts, valueOf(restore)).IsNULL() {
			t.Fatal(formatExceptionForPanic(a.ts))
		}
	}
	check("at first", true)
	for _, k := range []string{"hidden by type", "bound"} {
		if held[k] != 0 {
			t.Errorf("a name %s holds", k)
		}
	}
	never := map[string]bool{"hidden by type": true, "bound": true}
	for what := range closures {
		if held[what] == 0 && !never[what] {
			t.Fatalf("%s: does not hold at first", what)
		}
	}
	general := false
	for i, change := range closureChanges {
		if v := PyRun_StringFlags(a.ts, []byte(change), Py_file_input, a.globals, a.globals, nil); v.IsNULL() {
			t.Errorf("%s: %s", change, formatExceptionForPanic(a.ts))
		}
		check(change, false)
		// Twice: the second change of a name comes to an epoch that begins
		// with the first.
		if v := PyRun_StringFlags(a.ts, []byte(change), Py_file_input, a.globals, a.globals, nil); v.IsNULL() {
			PyErr_Clear(a.ts)
		}
		check(change+", twice", false)
		if i == len(closureChanges)-1 {
			break // nothing is left to put back
		}
		put()
		// A dict with a key that is no str stays a general one until it is
		// cleared.
		general = strings.Contains(change, "globals()[3]") || general && !strings.HasPrefix(change, "M.__dict__.clear") || strings.Contains(change, "M.__dict__[3]")
		check(change+", put back", !general)
	}
}

// TestAOTClosureMetaclass checks that the closures of a class whose metaclass is
// a class of the program see its changes: those of the metaclass, and another one
// in its place.
func TestAOTClosureMetaclass(t *testing.T) {
	for _, tt := range []struct {
		change string
		holds  bool
	}{
		{"Plain.extra = 1", true},
		{"Plain.__call__ = lambda cls: 1", false},
		{"Plain.__getattribute__ = lambda cls, name: 1", false},
		{"Plain.__setattr__ = lambda cls, name, v: None", false},
		{"Plain.K = property(lambda cls: 9)", false},
		{"A.__class__ = Other", false},
		{"A.__class__ = Same", true},
	} {
		t.Run(tt.change, func(t *testing.T) {
			a := newAttrTest(t)
			a.run(`
class Plain(type): pass
class Same(type): pass
class Other(type):
    K = property(lambda cls: 9)
    def __call__(cls): return 1
class A(metaclass=Plain):
    K = 7
def enter(): pass
`)
			path := asFunction(a.eval("enter")).funcCode.coFilename.goString()
			class := &AOTGlobal{Kind: AOTGlobalClass, Path: path, Name: "A"}
			k := &AOTClosure{Path: path, Globals: []*AOTGlobal{class, {Kind: AOTGlobalInt, Of: class, Name: "K", Int: 7}}}
			AOTRegisterClosure(k)
			enter := asFunction(a.eval("enter"))
			if !AOTCheck(a.ts, enter, k) {
				t.Fatal("the closure does not hold at first")
			}
			a.run(tt.change + "\n")
			if ok := AOTCheck(a.ts, enter, k); ok != tt.holds {
				t.Errorf("holds: %v, want %v", ok, tt.holds)
			}
		})
	}
}
