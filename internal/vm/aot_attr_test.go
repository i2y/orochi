package vm

import (
	"fmt"
	"math/rand"
	"runtime/debug"
	"strings"
	"testing"
	"unsafe"
)

// The tests of the views of objects (aot_attr.go) do what generated code
// does with them, and compare each answer with the interpreter's own
// getattr, setattr and isinstance. An answer has to be right whatever the
// program did before to the object, its class and the bases; no answer is
// always right, so the tests also say where one is expected.

// attrTest is an interpreter with the globals of a test program.
type attrTest struct {
	t       testing.TB
	ts      *ThreadState
	globals Value
}

func newAttrTest(t testing.TB) *attrTest {
	ts := newInitializedThreadState(t)
	g := PyDict_New()
	if PyDict_SetItemString(ts, g, "__builtins__", PyEval_GetBuiltins(ts)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	return &attrTest{t: t, ts: ts, globals: g}
}

// run runs statements.
func (a *attrTest) run(src string) {
	a.t.Helper()
	if PyRun_StringFlags(a.ts, []byte(src), Py_file_input, a.globals, a.globals, nil).IsNULL() {
		a.t.Fatalf("%s\n%s", src, formatExceptionForPanic(a.ts))
	}
}

// eval returns the value of an expression.
func (a *attrTest) eval(src string) Value {
	a.t.Helper()
	v := PyRun_StringFlags(a.ts, []byte(src), Py_eval_input, a.globals, a.globals, nil)
	if v.IsNULL() {
		a.t.Fatalf("%s\n%s", src, formatExceptionForPanic(a.ts))
	}
	return v
}

func attrSite(members ...AOTMember) *AOTSite {
	s := &AOTSite{Members: members}
	AOTRegisterSite(s)
	return s
}

func loadOf(name string) AOTMember  { return AOTMember{Kind: AOTMemberLoad, Name: name} }
func storeOf(name string) AOTMember { return AOTMember{Kind: AOTMemberStore, Name: name} }

// view does what generated code does at a site; hit reports whether the test
// that it has inline held.
func (a *attrTest) view(s *AOTSite, obj Value) (v *AOTView, hit bool) {
	if v := AOTViewHit(a.ts.AOTViews(), s, obj); v != nil {
		return v, true
	}
	return AOTFindView(a.ts, s, obj), false
}

func (a *attrTest) load(s *AOTSite, k uint8, obj Value) (x Value, ok bool) {
	v, _ := a.view(s, obj)
	if x = v.Load(v.Values(obj), k); !x.IsNULL() {
		return x, true
	}
	return AOTLoadMember(a.ts, s, v, k, obj)
}

func (a *attrTest) store(s *AOTSite, k uint8, obj, x Value) bool {
	v, _ := a.view(s, obj)
	return v.Store(v.Values(obj), k, x) || AOTStoreMember(a.ts, s, v, k, obj, x)
}

// TestAOTViewLoad checks which loads views answer, and that the answers are
// the interpreter's.
func TestAOTViewLoad(t *testing.T) {
	a := newAttrTest(t)
	a.run(`
from _collections import _tuplegetter
class Plain:
    k = 5
    f = 2.5
    def __init__(self):
        self.x = 1
        self.y = "s"
    def m(self): pass
    @property
    def p(self): return 7
    @staticmethod
    def s(): pass
class Sub(Plain):
    k = 6
    def __init__(self):
        super().__init__()
        self.z = 3
class Slots:
    __slots__ = ("x", "y", "unset")
    k = 5
    def __init__(self):
        self.x = 1
        self.y = "s"
class SlotsAndDict(Slots):
    def __init__(self):
        super().__init__()
        self.z = 3
class IntSub(int):
    pass
class ListSub(list):
    pass
class Err(Exception):
    pass
class GetAttr:
    def __init__(self): self.x = 1
    def __getattr__(self, name): return 9
class GetAttribute:
    def __init__(self): self.x = 1
    def __getattribute__(self, name): return 9
class MutableDescr:
    pass
class HasMutable:
    x = MutableDescr()
class Named(tuple):
    __slots__ = ()
    x = _tuplegetter(0, None)
    y = _tuplegetter(1, None)
    z = _tuplegetter(2, None)
    unset = _tuplegetter(-1, None)
    k = 5
class NamedAndDict(Named):
    k = _tuplegetter(1, None)
class NamedWithX(Named):
    __slots__ = ()
    x = 7
class NoTuple:
    y = _tuplegetter(0, None)
def with_x(cls, *args):
    o = cls(*args)
    o.x = 1
    return o
def dicted(o):
    o.__dict__
    return o
def many():
    o = Plain()
    for i in range(40): setattr(o, f"a{i}", i)
    return o
class Shadow(Plain): pass
shadow = Shadow()
shadow.m = 4
shadow.k = 8
named = NamedAndDict((1, "s"))
vars(named)["x"] = "in the dict"
named.f = 2.5
`)
	names := []string{"x", "y", "z", "k", "f", "m", "p", "s", "unset", "a0", "a39", "missing", "__class__", "real"}
	var members []AOTMember
	for _, n := range names {
		members = append(members, loadOf(n))
	}
	for _, tt := range []struct{ expr, answers string }{
		{"Plain()", "x y k f"},
		{"Sub()", "x y z k f"},
		{"Slots()", "x y k"},
		{"SlotsAndDict()", "x y z k"},
		{"dicted(Plain())", "x y k f"},
		{"dicted(Sub())", "x y z k f"},
		{"many()", "x y k f a0 a39"},
		{"shadow", "x y k f m"},
		{"with_x(IntSub, 3)", "x"},
		{"with_x(ListSub, [1])", "x"},
		{"with_x(Err)", "x"},
		{"GetAttr()", ""},
		{"GetAttribute()", ""},
		{"HasMutable()", ""},
		// The fields of named tuples are items.
		{"Named((1, 's'))", "x y k"},
		{"Named((1, 's', 2.5, None))", "x y z k"},
		{"Named()", "k"},
		{"named", "x y k f"},
		{"NamedWithX((1, 's'))", "x y k"},
		{"NoTuple()", ""},
		{"3", ""},
		{"2.5", ""},
		{"None", ""},
		{"'s'", ""},
		{"[1]", ""},
		{"Plain", ""},
		{"Plain().m", ""},
	} {
		s := attrSite(members...)
		obj := a.eval(tt.expr)
		got := ""
		for round := range 3 {
			got = ""
			for k, name := range names {
				x, ok := a.load(s, uint8(k), obj)
				if !ok {
					continue
				}
				if got != "" {
					got += " "
				}
				got += name
				want := PyObject_GetAttrString(a.ts, obj, name)
				if want.IsNULL() || !Is(x, want) {
					t.Errorf("%s.%s: %v, want %v", tt.expr, name, x, want)
				}
			}
			if got != tt.answers {
				t.Errorf("%s: round %d: answers %q, want %q", tt.expr, round, got, tt.answers)
			}
		}
		if _, hit := a.view(s, obj); hit != (tt.answers != "") && tt.expr != "3" {
			t.Logf("%s: hit %v", tt.expr, hit)
		}
	}
}

// TestAOTViewRandom makes random classes, objects and changes of them, and
// compares after each change what the views of the same sites answer with
// what the interpreter does.
func TestAOTViewRandom(t *testing.T) {
	names := []string{"a", "b", "c", "d"}
	var members []AOTMember
	for _, n := range names {
		members = append(members, loadOf(n), storeOf(n))
	}
	rounds := 60
	if testing.Short() {
		rounds = 15
	}
	answers, asked := 0, 0
	for seed := range rounds {
		r := rand.New(rand.NewSource(int64(seed)))
		pick := func(xs ...string) string { return xs[r.Intn(len(xs))] }
		name := func() string { return pick(names...) }
		a := newAttrTest(t)
		a.run(`
class Data:
    def __init__(self, n): self.n = n
    def __get__(self, obj, cls): return ("data", self.n)
    def __set__(self, obj, value): obj.__dict__["set"] = value
class NonData:
    def __init__(self, n): self.n = n
    def __get__(self, obj, cls): return ("nondata", self.n)
objs = []
def attempt(f):
    try: f()
    except Exception as e: return type(e).__name__
`)
		classes := []string{}
		value := func() string {
			return pick("1", "2.5", "'v'", "None", "Data(3)", "NonData(4)", "property(lambda self: 5)", "(lambda self: 6)", "[7]")
		}
		newClass := func() {
			c := fmt.Sprintf("C%d", len(classes))
			base := ""
			if len(classes) > 0 && r.Intn(3) > 0 {
				base = classes[r.Intn(len(classes))]
			}
			src := "class " + c + "(" + base + "):\n    pass\n"
			if r.Intn(3) == 0 {
				src += "    __slots__ = " + pick("('a',)", "('b', 'c')", "()", "('a', '__dict__')") + "\n"
			}
			for range r.Intn(3) {
				src += "    " + name() + " = " + value() + "\n"
			}
			a.run("def make():\n    global " + c + "\n" + indent(src) + "attempt(make)\n" + c + " = globals().get('" + c + "') or object\n")
			classes = append(classes, c)
		}
		newClass()
		sites := []*AOTSite{attrSite(members...), attrSite(members...), attrSite(members...)}
		for step := range 60 {
			c := func() string { return classes[r.Intn(len(classes))] }
			obj := func() string { return fmt.Sprintf("objs[%d %% len(objs)]", r.Intn(1000)) }
			a.run("if not objs: objs.append(C0())\n")
			var change string
			switch r.Intn(16) {
			case 0:
				newClass()
				change = "pass"
			case 1, 2, 3:
				change = "objs.append(" + c() + "())"
			case 4, 5, 6, 7:
				change = "setattr(" + obj() + ", '" + name() + "', " + value() + ")"
			case 8:
				change = "delattr(" + obj() + ", '" + name() + "')"
			case 9:
				change = "setattr(" + c() + ", '" + name() + "', " + value() + ")"
			case 10:
				change = "delattr(" + c() + ", '" + name() + "')"
			case 11:
				change = obj() + ".__class__ = " + c()
			case 12:
				change = obj() + ".__dict__"
			case 13:
				change = obj() + ".__dict__['" + name() + "'] = " + value()
			case 14:
				change = c() + ".__bases__ = (" + c() + ",)"
			case 15:
				change = "setattr(" + c() + ", '" + pick("__getattr__", "__getattribute__", "__setattr__") + "', " +
					pick("lambda self, *args: 9", "None", "object.__setattr__", "object.__getattribute__") + ")"
			}
			a.run("def change():\n    " + change + "\nattempt(change)\n")
			objs := asList(a.eval("objs")).ObItem
			for i, o := range objs {
				s := sites[i%len(sites)]
				for k, m := range members {
					asked++
					if m.Kind == AOTMemberLoad {
						x, ok := a.load(s, uint8(k), o)
						if !ok {
							continue
						}
						answers++
						want := PyObject_GetAttrString(a.ts, o, m.Name)
						if want.IsNULL() {
							PyErr_Clear(a.ts)
						}
						if want.IsNULL() || !Is(x, want) {
							t.Fatalf("seed %d, step %d (%s): object %d: load %s: %v, want %v", seed, step, change, i, m.Name, x, want)
						}
						continue
					}
					if r.Intn(8) > 0 {
						continue
					}
					x := MakeInt(int64(step*1000 + i))
					before := a.attrs(o, names)
					if !a.store(s, uint8(k), o, x) {
						if after := a.attrs(o, names); after != before {
							t.Fatalf("seed %d, step %d (%s): object %d: store %s has no answer and did something: %s, before %s", seed, step, change, i, m.Name, after, before)
						}
						continue
					}
					if !isFunc(Py_TYPE(o).TpSetattro, PyObject_GenericSetAttr) {
						t.Fatalf("seed %d, step %d (%s): object %d: store %s past __setattr__", seed, step, change, i, m.Name)
					}
					answers++
					got := PyObject_GetAttrString(a.ts, o, m.Name)
					if got.IsNULL() || !Is(got, x) {
						// A slot or an instance attribute that holds x, unless
						// loads are special.
						if isFunc(Py_TYPE(o).TpGetattro, PyObject_GenericGetAttr) {
							t.Fatalf("seed %d, step %d (%s): object %d: after store %s: %v, want %v", seed, step, change, i, m.Name, got, x)
						}
						PyErr_Clear(a.ts)
					}
				}
			}
		}
	}
	t.Logf("%d of %d questions have answers", answers, asked)
	if answers < asked/10 {
		t.Errorf("only %d of %d questions have answers", answers, asked)
	}
}

// attrs returns what the interpreter says of the attributes of o, without
// asking for its __dict__.
func (a *attrTest) attrs(o Value, names []string) string {
	out := ""
	for _, name := range names {
		if v := PyObject_GetAttrString(a.ts, o, name); !v.IsNULL() {
			out += name + "=" + asStr(PyObject_Repr(a.ts, v)).goString() + " "
			continue
		}
		PyErr_Clear(a.ts)
	}
	return out
}

func indent(src string) string {
	out := ""
	for len(src) > 0 {
		i := 0
		for i < len(src) && src[i] != '\n' {
			i++
		}
		out += "    " + src[:i] + "\n"
		src = src[min(i+1, len(src)):]
	}
	return out
}

// TestAOTViewClassValueBecomesDescriptor: the value of a class attribute can
// become a descriptor without a change of the class that has it.
func TestAOTViewClassValueBecomesDescriptor(t *testing.T) {
	a := newAttrTest(t)
	a.run("class D: pass\nclass C:\n    x = D()\nc = C()\n")
	s := attrSite(loadOf("x"), storeOf("x"))
	c := a.eval("c")
	if x, ok := a.load(s, 0, c); ok {
		t.Errorf("c.x has the answer %v", x)
	}
	a.run("D.__get__ = lambda self, obj, cls: 5\nD.__set__ = lambda self, obj, value: None\n")
	if a.store(s, 1, c, MakeInt(1)) {
		t.Error("c.x = 1 past a __set__")
	}
}

// bind makes fn, a Python function, a compiled function f that the last
// check of a closure found.
func (a *attrTest) bind(f *AOTFunc, fn Value) {
	env := aotEnvOf(a.ts)
	env.funcs = growTo(env.funcs, f.slot+1)
	env.funcs[f.slot] = aotFuncState{epoch: env.epoch, ready: env.epoch, fn: asFunction(fn)}
	asFunction(fn).funcCode.setAOT(f)
}

// class makes g a class that the last check of a closure found.
func (a *attrTest) class(g *AOTGlobal, cls Value) {
	env := aotEnvOf(a.ts)
	env.globals = growTo(env.globals, g.slot+1)
	env.globals[g.slot] = aotGlobalState{epoch: env.epoch, value: cls}
}

func TestAOTViewMethods(t *testing.T) {
	if framestressBuild {
		t.Skip("the frame sweeps before calls drop what this test binds by hand")
	}
	// After a garbage collection the environment forgets what was checked
	// (aotEnv.drop), which can happen between two steps here.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	a := newAttrTest(t)
	a.run(`
import sys
class A:
    def __init__(self): self.x = 1
    def m(self): return 0
    def n(self): return 1
    @property
    def p(self): return 2
class B(A):
    def m(self): return super().m()
class C(B):
    def m(self): return super().m()
    def set_class(self, cls):
        nonlocal __class__
        __class__ = cls
    def set_class_of_frame(self, cls):
        sys._getframe().f_locals['__class__'] = cls
        __class__
class S(A):
    __slots__ = ()
    m = None
class Z:
    __slots__ = ("x",)
    def m(self): return 0
class I(int): pass
a, b, c, s, z, i = A(), B(), C(), S(), Z(), I(3)
shadow = A(); shadow.m = 4; shadow.p2 = 1
dicted = B(); dicted.__dict__
class Meta(type):
    def m(cls): return super().mro()
`)
	// The slots are past those of functions that other tests register.
	am, bm, cm, zm, ap := &AOTFunc{slot: 5001}, &AOTFunc{slot: 5002}, &AOTFunc{slot: 5003}, &AOTFunc{slot: 5004}, &AOTFunc{slot: 5005}
	ga, gb := &AOTGlobal{Kind: AOTGlobalClass, Name: "A", slot: 5001}, &AOTGlobal{Kind: AOTGlobalClass, Name: "B", slot: 5002}
	// recheck does what the check of a closure does after a change.
	recheck := func() {
		t.Helper()
		aotChanged(a.ts)
		aotEnvOf(a.ts).dropViews(false)
		for expr, f := range map[string]*AOTFunc{"A.__dict__['m']": am, "B.__dict__['m']": bm, "C.__dict__['m']": cm, "Z.__dict__['m']": zm, "A.__dict__['p'].fget": ap} {
			if fn := PyRun_StringFlags(a.ts, []byte(expr), Py_eval_input, a.globals, a.globals, nil); fn.IsNULL() {
				PyErr_Clear(a.ts) // the program deleted it
			} else if c := asFunction(fn).funcCode; c.coAOT == nil && !strings.HasSuffix(c.coQualname.goString(), "<lambda>") || c.coAOT == f {
				a.bind(f, fn)
			}
		}
		a.class(ga, a.eval("A"))
		a.class(gb, a.eval("B"))
	}
	members := []AOTMember{
		{Kind: AOTMemberMethod, Name: "m", Funcs: []*AOTFunc{am, bm, zm}},
		{Kind: AOTMemberMethod, Name: "n", Funcs: []*AOTFunc{am}},
		{Kind: AOTMemberGetter, Name: "p", Funcs: []*AOTFunc{ap}},
		{Kind: AOTMemberSuper, Name: "m", Funcs: []*AOTFunc{am, bm}, In: cm},
		{Kind: AOTMemberSuper, Name: "m", Funcs: []*AOTFunc{am, bm}, In: bm},
		{Kind: AOTMemberIsInstance, Class: ga},
		{Kind: AOTMemberIsInstance, Class: gb},
	}
	// The two super() are of two methods, and so in two sites.
	sites := map[string][2]*AOTSite{}
	for _, expr := range []string{"a", "b", "c", "s", "z", "i", "shadow", "dicted", "3", "None", "A", "[]"} {
		sites[expr] = [2]*AOTSite{attrSite(members[:4]...), attrSite(members[4:]...)}
	}
	check := func(when string, want map[string]string) {
		t.Helper()
		for expr, site := range sites {
			w, ok := want[expr]
			if !ok {
				w = "- - - - - 0 0"
			}
			for range 2 {
				got := ""
				for k, m := range members {
					v, _ := a.view(site[k/4], a.eval(expr))
					x := v.Which(uint8(k % 4))
					if m.Kind == AOTMemberSuper {
						x = v.Super(uint8(k % 4))
					}
					if k > 0 {
						got += " "
					}
					if x == aotNoIndex {
						got += "-"
					} else {
						got += fmt.Sprint(x)
					}
				}
				if got != w {
					t.Errorf("%s: %s: %s, want %s", when, expr, got, w)
				}
			}
		}
	}
	// change runs statements, which have to start an epoch.
	change := func(src string) {
		t.Helper()
		epoch := aotEnvOf(a.ts).epoch
		a.run(src)
		if aotEnvOf(a.ts).epoch == epoch {
			t.Errorf("%s: no new epoch", src)
		}
		recheck()
	}
	recheck()
	at := map[string]string{
		"a":      "0 - 0 - - 1 0",
		"b":      "1 - 0 - 0 1 1",
		"c":      "- - 0 1 0 1 1",
		"s":      "- - 0 - - 1 0",
		"z":      "2 - - - - 0 0",
		"shadow": "- - 0 - - 1 0",
		"dicted": "- - 0 - 0 1 1",
		"A":      "- - - - - - -",
	}
	check("at first", at)
	change("A.m.__code__ = (lambda self: 9).__code__\n")
	at["a"], at["b"], at["c"], at["dicted"] = "- - 0 - - 1 0", "1 - 0 - - 1 1", "- - 0 1 - 1 1", "- - 0 - - 1 1"
	check("after A.m.__code__ = ...", at)
	// Any code that has the cell __class__ of C.m can change it. No epoch
	// starts then.
	for _, set := range []string{"C.__dict__['m'].__closure__[0].cell_contents = %s", "c.set_class(%s)", "c.set_class_of_frame(%s)"} {
		a.run(fmt.Sprintf(set, "A") + "\n")
		at["c"] = "- - 0 - - 1 1" // the function past A is none
		check("after the cell __class__ of C.m holds A", at)
		a.run(fmt.Sprintf(set, "C") + "\n")
		at["c"] = "- - 0 1 - 1 1"
		check("after the cell __class__ of C.m holds C again", at)
	}
	// No check looked a name up in the classes: their versions tell.
	a.run("del B.m\n")
	at["b"], at["c"], at["dicted"] = "- - 0 - - 1 1", "- - 0 - - 1 1", "- - 0 - - 1 1"
	check("after del B.m", at)
	a.run("C.__bases__ = (A,)\n")
	at["c"] = "- - 0 - - 1 0"
	check("after C.__bases__ = (A,)", at)
	a.run("A.__dict__['p'].__init__(lambda self: 1)\n")
	noGetter := func() {
		for _, expr := range []string{"a", "b", "c", "s", "shadow", "dicted"} {
			at[expr] = at[expr][:4] + "-" + at[expr][5:]
		}
	}
	noGetter()
	check("after A.p.__init__(...)", at)
	a.run("A.p = property(lambda self: 1)\n")
	noGetter()
	check("after A.p = ...", at)
}

// TestAOTViewIsInstanceOfFakeClass: isinstance asks __class__ too.
func TestAOTViewIsInstanceOfFakeClass(t *testing.T) {
	a := newAttrTest(t)
	a.run("class A: pass\nclass F:\n    @property\n    def __class__(self): return A\nclass G:\n    def __getattribute__(self, name): return A\nf, g = F(), G()\n")
	ga := &AOTGlobal{Kind: AOTGlobalClass, Name: "A", slot: 5001}
	a.class(ga, a.eval("A"))
	site := attrSite(AOTMember{Kind: AOTMemberIsInstance, Class: ga})
	for _, expr := range []string{"f", "g"} {
		if v, _ := a.view(site, a.eval(expr)); v.Which(0) != aotNoIndex {
			t.Errorf("isinstance(%s, A) has the answer %d", expr, v.Which(0))
		}
	}
}

// storeFields does the stores of the members of s as generated code does them
// (AOTFields), and returns how many it did.
func storeFields(ts *ThreadState, s *AOTSite, obj Value, xs ...Value) int {
	return storeFieldsUntil(ts, s, obj, len(xs), xs...)
}

// storeFieldsUntil is storeFields for code that stops before the store n.
func storeFieldsUntil(ts *ThreadState, s *AOTSite, obj Value, n int, xs ...Value) int {
	if at, all := AOTFields(ts, s, obj); all != nil {
		copy(unsafe.Slice((*Value)(at), len(xs)), xs[:n])
		AOTFieldsDone(obj, all, len(xs)-n)
		return n
	}
	for k, x := range xs[:n] {
		if !AOTStoreField(ts, s, uint8(k), obj, x) {
			return k
		}
	}
	if n == len(xs) {
		AOTFieldsLearn(ts, s, obj)
	}
	return n
}

func TestAOTFields(t *testing.T) {
	framestressWithoutSweep(t)
	// A garbage collection between two rounds makes the environment forget the
	// shape that the stores before it made (aotEnv.drop), and the object after
	// it gets the room of one with an unknown shape.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	a := newAttrTest(t)
	a.run(`
class P: pass
class Q:
    __slots__ = ("x", "y", "z")
class R(Q): pass
class Ro:
    @property
    def y(self): return 0
class Sa:
    def __setattr__(self, name, value): pass
`)
	s := attrSite(storeOf("x"), storeOf("y"), storeOf("z"))
	xs := []Value{MakeInt(1), MakeInt(2), MakeInt(3)}
	for _, tt := range []struct {
		expr string
		n    int
	}{{"P()", 3}, {"Q()", 3}, {"R()", 3}, {"Ro()", 1}, {"Sa()", 0}, {"3", 0}} {
		site := s
		if tt.expr == "P()" {
			site = attrSite(s.Members...)
		}
		for round := range 4 {
			obj := a.eval(tt.expr)
			if n := storeFields(a.ts, site, obj, xs...); n != tt.n {
				t.Fatalf("%s: round %d: %d stores, want %d", tt.expr, round, n, tt.n)
			}
			if tt.n < 3 {
				continue
			}
			for i, name := range []string{"x", "y", "z"} {
				if v := PyObject_GetAttrString(a.ts, obj, name); !Is(v, xs[i]) {
					t.Fatalf("%s: round %d: %s = %v", tt.expr, round, name, v)
				}
			}
			if tt.expr == "P()" {
				if ext := instExtOf(obj, Py_TYPE(obj).layout); round > 0 && cap(ext.shapeValues) != 3 {
					t.Errorf("round %d: room for %d attributes, want 3", round, cap(ext.shapeValues))
				}
			}
			// Again: the attributes are there now.
			if n := storeFields(a.ts, site, obj, xs[2], xs[1], xs[0]); n != 3 {
				t.Fatalf("%s: round %d: %d stores the second time", tt.expr, round, n)
			}
			if v := PyObject_GetAttrString(a.ts, obj, "x"); !Is(v, xs[2]) {
				t.Fatalf("%s: round %d: x = %v the second time", tt.expr, round, v)
			}
		}
	}
	// The same names in another order, and a class changed in between.
	a.run("p = P(); p.y = 0\n")
	if n := storeFields(a.ts, s, a.eval("p"), xs...); n != 3 {
		t.Errorf("%d stores", n)
	}
	if got := a.attrs(a.eval("p"), []string{"x", "y", "z"}); got != "x=1 y=2 z=3 " {
		t.Errorf("p: %s", got)
	}
	a.run("P.y = property(lambda self: 7)\n")
	if n := storeFields(a.ts, s, a.eval("P()"), xs...); n != 1 {
		t.Errorf("%d stores past a property, want 1", n)
	}
}

func TestAOTNew(t *testing.T) {
	a := newAttrTest(t)
	a.run(`
import abc
log = []
class A:
    def __init__(self, x): self.x = x
class Slots:
    __slots__ = ("x",)
    def __init__(self, x): self.x = x
class NoInit: pass
class HasNew:
    def __new__(cls, x): return 5
    def __init__(self, x): pass
class Abstract(abc.ABC):
    @abc.abstractmethod
    def f(self): pass
    def __init__(self, x): pass
class IntSub(int):
    def __init__(self, x): pass
class Meta(type):
    def __call__(cls, x): return 6
class HasMeta(metaclass=Meta):
    def __init__(self, x): pass
class Other(A): pass
class Wrapped:
    @staticmethod
    def __init__(x): pass
`)
	init := &AOTFunc{slot: 5001}
	for _, tt := range []struct {
		class string
		init  bool
		made  bool
	}{
		{"A", true, true}, {"Other", true, true}, {"Slots", true, true}, {"NoInit", false, true}, {"NoInit", true, false},
		{"A", false, false}, {"HasNew", true, false}, {"Abstract", true, false}, {"IntSub", true, false}, {"HasMeta", true, false},
		{"Wrapped", true, false}, {"int", false, false},
	} {
		g := &AOTGlobal{Kind: AOTGlobalClass, Name: tt.class, slot: 5001}
		aotChanged(a.ts)
		cls := a.eval(tt.class)
		a.class(g, cls)
		s := &AOTNewSite{Class: g, Values: 1}
		if tt.init {
			s.Init = init
			if tt.class != "NoInit" && tt.class != "Wrapped" {
				a.bind(init, a.eval(tt.class+".__init__"))
			}
		}
		AOTRegisterNew(s)
		for range 2 {
			obj := AOTNew(a.ts, s)
			if obj.IsNULL() == tt.made {
				t.Errorf("%s, init %v: made %v", tt.class, tt.init, !obj.IsNULL())
			}
			if !obj.IsNULL() && !Py_IS_TYPE(obj, asType(cls)) {
				t.Errorf("%s: made a %s", tt.class, Py_TYPE(obj).TpName)
			}
		}
	}
	if PyErr_Occurred(a.ts) != nil {
		t.Error("an exception is set")
	}
}

// TestPropertyInitAgain: a property that is initialized again has its new
// getter everywhere, in the inline caches too.
func TestPropertyInitAgain(t *testing.T) {
	a := newAttrTest(t)
	a.run(`
class A:
    p = property(lambda self: 1, lambda self, v: None)
class B(A): pass
class C: pass
C.q = A.__dict__['p']
class Meta(type):
    p = property(lambda cls: 'one')
class D(metaclass=Meta): pass
def rd(o): return o.p
def rq(o): return o.q
def rm(o): return o.p
def get(f, o):
    try:
        return f(o)
    except AttributeError as e:
        return type(e)
a, b, c = A(), B(), C()
for getter in (lambda self: 2), (lambda self: 3), None, (lambda self: 4):
    for _ in range(50):
        got = get(rd, a), get(rd, b), get(rq, c), get(rm, D)
    A.__dict__['p'].__init__(getter)
    Meta.__dict__['p'].__init__(getter)
    want = getter(0) if getter else AttributeError
    for f, o in ((rd, a), (rd, b), (rq, c), (rm, D)):
        assert get(f, o) == want, (get(f, o), want)
`)
}
