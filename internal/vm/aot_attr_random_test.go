package vm

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

const aotAttrWorld = `
import gc
class Desc:
    def __init__(self, tag, data): self.tag = tag
class NData:
    def __get__(self, o, c): return ("nd", o is None)
class DData(NData):
    def __set__(self, o, v): log.append(("set", v))
    def __delete__(self, o): log.append("del")
def m1(self): return ("m1", type(self).__name__)
def m2(self): return ("m2", type(self).__name__)
def m3(self): return ("m3", type(self).__name__)
class P:
    a = 5
    m = m1
class Q(P):
    def __init__(self): self.a = 1; self.b = 2
class R:
    m = m2
    b = "rb"
class S:
    __slots__ = ("a", "b", "__weakref__")
    m = m1
class T(S):
    c = 7
class U(Q, R): pass
class I(int):
    a = 3
class X(Exception): pass
classes = [P, Q, R, S, T, U, I, X]
objs = []
def new(k):
    objs.append(classes[k]())
for k in range(8): new(k); new(k)
def dump():
    out = []
    for o in objs:
        r = []
        for n in ("a", "b", "c", "d", "m"):
            try: r.append((n, fix(getattr(o, n))))
            except AttributeError as e: r.append((n, "E"))
        out.append(r)
    return repr(out)
def fix(v):
    f = getattr(v, "__func__", None)
    return ("bound", f.__name__) if f is not None else v.__name__ if isinstance(v, type) or hasattr(v, "__name__") else type(v).__name__ if isinstance(v, (Desc, NData)) else v
def dicts():
    return repr([list((k, fix(v)) for k, v in vars(o).items()) if hasattr(o, "__dict__") else None for o in objs])
`

// TestAOTAttrRandom runs random changes of classes and instances, loads,
// stores, calls of methods and isinstance in two worlds: through the views of
// compiled code in one, and in the interpreter in the other.
func TestAOTAttrRandom(t *testing.T) {
	names := []string{"a", "b", "c", "d"}
	answers, asked, methods, stores := 0, 0, 0, 0
	for seed := range 16 {
		a := newAttrTest(t)
		// Two worlds: the sites work in the first, the interpreter in the second.
		w := [2]Value{PyDict_New(), PyDict_New()}
		for i := range w {
			PyDict_SetItemString(a.ts, w[i], "__builtins__", PyEval_GetBuiltins(a.ts))
			PyDict_SetItemString(a.ts, w[i], "log", PyList_New(0).value())
			g := a.globals
			a.globals = w[i]
			a.run(aotAttrWorld)
			a.globals = g
		}
		in := func(i int, src string, eval bool) (Value, string) {
			mode := Py_file_input
			if eval {
				mode = Py_eval_input
			}
			v := PyRun_StringFlags(a.ts, []byte(src), mode, w[i], w[i], nil)
			if v.IsNULL() {
				typ := PyErr_Occurred(a.ts).TpName
				PyErr_Clear(a.ts)
				return NULL, "raises " + typ
			}
			return v, asStr(PyObject_Repr(a.ts, v)).goString()
		}
		r := rand.New(rand.NewSource(int64(seed)))
		env := aotEnvOf(a.ts)
		env.funcs = growTo(env.funcs, 5200)
		env.globals = growTo(env.globals, 5300)
		env.closures = growTo(env.closures, 5300)
		var fs []*AOTFunc
		k := &AOTClosure{Path: "m.py", slot: 5201}
		for i := range 3 {
			f := &AOTFunc{Path: "m.py", slot: 5101 + i}
			name := fmt.Sprint("m", i+1)
			v, _ := in(0, name, true)
			asFunction(v).funcCode.setAOT(f)
			fs = append(fs, f)
			k.Globals = append(k.Globals, &AOTGlobal{Kind: AOTGlobalFunc, Path: "m.py", Name: name, Func: f, slot: 5201 + i})
		}
		var cls []*AOTGlobal
		for i, n := range []string{"P", "R"} {
			g := &AOTGlobal{Kind: AOTGlobalClass, Path: "m.py", Name: n, slot: 5210 + i}
			cls = append(cls, g)
			k.Globals = append(k.Globals, g)
		}
		caller, _ := in(0, "dump", true)
		var loads, storess, mixed []*AOTSite
		for range 2 {
			p := r.Perm(4)
			loads = append(loads, attrSite(loadOf(names[p[0]]), loadOf(names[p[1]]), storeOf(names[p[0]]), storeOf(names[p[2]])))
			storess = append(storess, attrSite(storeOf(names[p[1]]), storeOf(names[p[3]]), storeOf(names[p[2]])))
			mixed = append(mixed, attrSite(AOTMember{Kind: AOTMemberMethod, Name: "m", Funcs: fs}, AOTMember{Kind: AOTMemberIsInstance, Class: cls[0]}, AOTMember{Kind: AOTMemberIsInstance, Class: cls[1]}, loadOf("c")))
		}
		var hist []string
		fail := func(f string, args ...any) {
			t.Helper()
			n := len(hist)
			t.Fatalf("seed %d: %s\n%s", seed, fmt.Sprintf(f, args...), strings.Join(hist[max(0, n-25):], "\n"))
		}
		for step := range 250 {
			o := r.Intn(16)
			if r.Intn(3) == 0 {
				// A change of the program in both worlds.
				c, n := []string{"P", "Q", "R", "S", "T", "U", "I", "X"}[r.Intn(8)], names[r.Intn(4)]
				val := []string{"1", "'s'", "NData()", "DData()", "property(m2)", "m1", "m2", "m3", "None", "staticmethod(m1)", "classmethod(m2)", "P", "Desc(1, 2)"}[r.Intn(13)]
				ops := []string{
					fmt.Sprintf("%s.%s = %s", c, n, val), fmt.Sprintf("del %s.%s", c, n),
					fmt.Sprintf("%s.m = %s", c, val), fmt.Sprintf("del %s.m", c),
					fmt.Sprintf("del objs[%d].%s", o, n), fmt.Sprintf("del objs[%d].%s", o, n), fmt.Sprintf("vars(objs[%d])", o), fmt.Sprintf("objs[%d].__dict__ = {'%s': 3}", o, n), fmt.Sprintf("del objs[%d].__dict__", o),
					fmt.Sprintf("objs[%d].__class__ = %s", o, c), fmt.Sprintf("objs[%d].__class__ = %s", o, c), fmt.Sprintf("objs[%d].m = 4", o),
					fmt.Sprintf("objs[%d].%s = 8", o, n), fmt.Sprintf("vars(objs[%d])['%s'] = 9", o, n), fmt.Sprintf("objs[%d] = classes[%d]()", o, r.Intn(8)), fmt.Sprintf("objs[%d] = classes[%d]()", o, r.Intn(8)),
					"U.__bases__ = (R, Q)", "U.__bases__ = (Q, R)", "Q.__bases__ = (R,)", "Q.__bases__ = (P,)", "gc.collect()",
					fmt.Sprintf("%s.__getattr__ = lambda s, n: ('ga', n)", c), fmt.Sprintf("del %s.__getattr__", c), fmt.Sprintf("%s.__setattr__ = lambda s, n, v: log.append((n, v))", c), fmt.Sprintf("del %s.__setattr__", c),
					fmt.Sprintf("%s.__class__ = property(lambda s: P)", c), fmt.Sprintf("del %s.__class__", c),
					"NData.__set__ = lambda s, o, v: log.append('late')", "del NData.__set__", "Desc.__get__ = lambda s, o, c: 'late'", "del Desc.__get__", "Desc.__set__ = lambda s, o, v: log.append('late')", "del Desc.__set__",
					fmt.Sprintf("for i in range(40): setattr(objs[%d], 'z%%d' %% i, i)", o), "m1.__code__ = m1.__code__.replace(co_name='m1')", "",
				}
				op := ops[r.Intn(len(ops)-1)]
				_, r0 := in(0, op, false)
				_, r1 := in(1, op, false)
				hist = append(hist, op+"  # "+r0)
				if r0 != r1 {
					fail("%s: %s and %s", op, r0, r1)
				}
				continue
			}
			ok := AOTCheck(a.ts, asFunction(caller), k)
			obj, _ := in(0, fmt.Sprintf("objs[%d]", o), true)
			vals := []Value{MakeInt(int64(step)), MakeInt(int64(step + 1000)), MakeInt(int64(step + 2000))}
			switch r.Intn(4) {
			case 0: // loads
				s := loads[r.Intn(2)]
				for m := range uint8(2) {
					asked++
					x, ok := a.load(s, m, obj)
					if !ok {
						continue
					}
					answers++
					PyDict_SetItemString(a.ts, w[0], "_x", x)
					_, got := in(0, "fix(_x)", true)
					_, l0 := in(1, "len(log)", true)
					_, want := in(1, fmt.Sprintf("fix(objs[%d].%s)", o, s.Members[m].Name), true)
					_, l1 := in(1, "len(log)", true)
					if got != want || l0 != l1 {
						fail("load objs[%d].%s: %s, want %s", o, s.Members[m].Name, got, want)
					}
				}
			case 1: // one store
				s := loads[r.Intn(2)]
				m := uint8(2 + r.Intn(2))
				hist = append(hist, fmt.Sprintf("store objs[%d].%s = %d", o, s.Members[m].Name, step))
				done := a.store(s, m, obj, vals[0])
				if done {
					stores++
				}
				for i := range 2 {
					if i == 0 && done {
						continue
					}
					_, res := in(i, fmt.Sprintf("objs[%d].%s = %d", o, s.Members[m].Name, step), false)
					if done && strings.HasPrefix(res, "raises") {
						fail("the store %s", res)
					}
				}
			case 2: // several stores
				s := storess[r.Intn(2)]
				until := len(vals)
				if r.Intn(4) == 0 {
					until = r.Intn(len(vals)) // the code stops before a later store
				}
				n := storeFieldsUntil(a.ts, s, obj, until, vals...)
				stores += n
				hist = append(hist, fmt.Sprintf("stores objs[%d] %v: %d", o, s.Members, n))
				for i := range 2 {
					for m := range 3 {
						if i == 0 && m < n {
							continue
						}
						_, res := in(i, fmt.Sprintf("objs[%d].%s = %d", o, s.Members[m].Name, step+1000*m), false)
						if m < n && strings.HasPrefix(res, "raises") {
							fail("store %d %s", m, res)
						}
					}
				}
			case 3:
				if !ok {
					continue
				}
				v, _ := a.view(mixed[r.Intn(2)], obj)
				if x := v.Which(0); x != aotNoIndex {
					methods++
					_, want := in(1, fmt.Sprintf("objs[%d].m()[0], objs[%d].m.__self__ is objs[%d]", o, o, o), true)
					if want != fmt.Sprintf("('m%d', True)", x+1) {
						fail("method of objs[%d]: m%d, want %s", o, x+1, want)
					}
				}
				for i, c := range []string{"P", "R"} {
					if x := v.Which(uint8(1 + i)); x != aotNoIndex {
						_, want := in(1, fmt.Sprintf("int(isinstance(objs[%d], %s))", o, c), true)
						if want != fmt.Sprint(x) {
							fail("isinstance(objs[%d], %s): %d, want %s", o, c, x, want)
						}
					}
				}
			}
			exprs := []string{"dump(), repr(log)"}
			if r.Intn(20) == 0 {
				exprs = append(exprs, "dicts()")
			}
			for _, e := range exprs {
				_, d0 := in(0, e, true)
				_, d1 := in(1, e, true)
				if d0 != d1 {
					fail("%s:\n%s\n%s", e, d0, d1)
				}
			}
		}
		if PyErr_Occurred(a.ts) != nil {
			t.Fatal("an exception is set")
		}
	}
	if answers < asked/5 || methods == 0 || stores == 0 {
		t.Errorf("%d of %d loads, %d methods, %d stores", answers, asked, methods, stores)
	}
}

// TestAOTNewAfterChange checks the calls of a class after a change of it: a
// class whose call the interpreter makes another way is refused.
func TestAOTNewAfterChange(t *testing.T) {
	a := newAttrTest(t)
	for _, tt := range []struct {
		change string
		made   bool
	}{
		{"pass", true}, {"C.__abstractmethods__ = {'x'}", false}, {"C.__new__ = lambda c: 3", false}, {"B.__new__ = lambda c: 3", false},
		{"C.__init__ = lambda s: None", false}, {"del C.__init__", false}, {"C.__init__.__code__ = f.__code__", false},
		{"C.__del__ = lambda s: log.append(1)", true}, {"C.__slots__ = ()", true}, {"C.__call__ = 3", true}, {"C.__bases__ = (E,)", false},
		{"C.__getattribute__ = lambda s, n: 5", true}, {"C = B", false},
	} {
		a.run("log = []\nclass E:\n    def __new__(cls): return 9\nclass B: pass\nclass C(B):\n    def __init__(self): self.x = 1\ndef f(self): self.x = 2\n")
		env := aotEnvOf(a.ts)
		env.funcs = growTo(env.funcs, 5200)
		env.globals = growTo(env.globals, 5300)
		env.closures = growTo(env.closures, 5300)
		f := &AOTFunc{Path: "m.py", slot: 5101}
		asFunction(a.eval("C.__init__")).funcCode.setAOT(f)
		gC := &AOTGlobal{Kind: AOTGlobalClass, Path: "m.py", Name: "C", slot: 5250}
		k := &AOTClosure{Path: "m.py", slot: 5250, Globals: []*AOTGlobal{gC, {Kind: AOTGlobalFunc, Of: gC, Name: "__init__", Func: f, slot: 5251}}}
		s := &AOTNewSite{Class: gC, Init: f, Values: 1}
		AOTRegisterNew(s)
		caller := asFunction(a.eval("f"))
		aotChanged(a.ts)
		// A site that meets a function for the first time leaves the call to the
		// interpreter, and the next check looks its names up.
		made := func() bool {
			for range 3 {
				if AOTCheck(a.ts, caller, k) && !AOTNew(a.ts, s).IsNULL() {
					return true
				}
			}
			return false
		}
		if !made() {
			t.Fatal("not made at first")
		}
		a.run(tt.change + "\n")
		if m := made(); m != tt.made {
			t.Errorf("after %s: made %v", tt.change, m)
		}
	}
	// The finalizer that the class got runs for an object that was made.
	a.run("import gc\ngc.collect()\n")
}
