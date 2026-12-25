package vm

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"weak"
)

// TestCodeNames compares what a program sees of the names of code objects, which
// are in one array (codenames.go), with CPython: the four tuples of names, their
// identity, code.replace() and code() with other names, and marshal.
func TestCodeNames(t *testing.T) {
	checkSameAsCPython(t, `import marshal, sys, types
def f(self, x, *args, key=1, **kw):
    a = x.a; b = x.b
    def g(self, x): return a, key, self.a, x.b
    return g, [i for i in args if i in kw]
def g(self, x): return self.a, x.b
def e(): pass
c = f.__code__
for code in (c, g.__code__, e.__code__, *(k for k in c.co_consts if isinstance(k, types.CodeType))):
    print(code.co_names, code.co_varnames, code.co_cellvars, code.co_freevars, code.co_nlocals)
print(c.co_names is c.co_names, type(c.co_names), e.__code__.co_names is (), e.__code__.co_varnames is ())

r = c.replace(co_firstlineno=7)
print(r.co_names is c.co_names, r.co_varnames == c.co_varnames, r.co_cellvars, r == c)
print(c.replace() == c, c.replace().co_names is c.co_names)
given = c.co_names + tuple('n%d' % i for i in range(5))
r = c.replace(co_names=given)
print(r.co_names, r.co_varnames, r.co_names is given, r.replace(co_flags=r.co_flags).co_names is given, r == c)
class T(tuple): pass
class S(str): pass
for t in (T(given), T(())):
    r = e.__code__.replace(co_names=t)
    print(type(r.co_names), r.co_names is t)
def tried(**k):
    try:
        r = c.replace(**k)
        print(sorted(k), r.co_names, r.co_varnames, r.co_cellvars, r.co_freevars)
    except Exception as x: print(sorted(k), type(x).__name__, x)
tried(co_names=(1,) + given)
tried(co_names=c.co_names + (S('q'),))
tried(co_names=[])
tried(co_varnames=c.co_varnames[:-1] + (1,))
tried(co_varnames=())
renamed = tuple('v' + x for x in c.co_varnames)
tried(co_varnames=renamed, co_cellvars=tuple('v' + x for x in c.co_cellvars))
tried(co_names=given, co_varnames=renamed, co_cellvars=tuple('v' + x for x in c.co_cellvars))

def new(names, varnames):
    try:
        r = types.CodeType(c.co_argcount, c.co_posonlyargcount, c.co_kwonlyargcount, c.co_nlocals, c.co_stacksize, c.co_flags,
            c.co_code, c.co_consts, names, varnames, c.co_filename, c.co_name, c.co_qualname, c.co_firstlineno, c.co_linetable,
            c.co_exceptiontable, c.co_freevars, c.co_cellvars)
        print(r == c, hash(r) == hash(c), r.co_names, r.co_varnames, r.co_names is r.co_names, r.co_names is names)
    except Exception as x: print(type(x).__name__, x)
new(c.co_names, c.co_varnames)
new(c.co_names + (S('q'),), c.co_varnames)
new(c.co_names + (1,), c.co_varnames)

b = marshal.loads(marshal.dumps(c))
print(b == c, hash(b) == hash(c), b.co_names, b.co_varnames, b.co_cellvars)
many = 'def many(' + ', '.join('p%d' % i for i in range(300)) + '):\n    ' + '; '.join('q%d' % i for i in range(300)) + '\n    return locals()\n'
ns = {'q%d' % i: i for i in range(300)}
exec(many, ns)
m = ns['many'].__code__
b = marshal.loads(marshal.dumps(m))
print(len(m.co_names), len(m.co_varnames), m.co_names[299], m.co_varnames[299], b == m, b.co_names == m.co_names, b.co_varnames == m.co_varnames)
print(ns['many'](**{'p%d' % i: i for i in range(300)}) == {'p%d' % i: i for i in range(300)})

# A constant that is equal to the names of a variable, one of which is interned
# already and one of which only as a name.
keep = compile('def z(éa): return éa', 'keep', 'exec')
h, k = (x for x in compile("def h(): return ('éa', 'èa')\ndef k(éa, èa): return éa", 'm', 'exec').co_consts if isinstance(x, types.CodeType))
print([(x, [sys._is_interned(i) for i in x], [a is b for a, b in zip(x, k.co_varnames)]) for x in h.co_consts if type(x) is tuple])

def show(fn, *a, **k):
    try: print(fn(*a, **k))
    except Exception as x: print(type(x).__name__, x)
def kw(a, b, /, c, d=4, *, e, h=6): del d; return d
show(kw, 1, 2, 3, e=5); show(kw, 1, b=2, c=3, e=1); show(kw, 1); show(kw, 1, 2, 3); show(kw, 1, 2, 3, z=1, e=2); show(kw, 1, 2, 3, c=1, e=2)
def unbound():
    if 0: local = 1
    return local
def cells():
    def inner(): return nonlocal_
    show(inner)
    nonlocal_ = 1
    fr = sys._getframe()
    print(sorted(fr.f_locals), 'nonlocal_' in fr.f_locals, list(fr.f_locals.keys()) == [k for k, v in fr.f_locals.items()])
    fr.f_locals['nonlocal_'] = 2
    print(nonlocal_)
show(unbound); show(cells); show(lambda: undefined_name); show(lambda: (1).undefined_attribute)
`)
}

// TestMarshalNames: marshal writes the equal names of the code objects of a
// compilation once, and a reference for the others and for a constant that is
// equal to them, as the compiler has one tuple for all; other tuples are written
// each for itself.
func TestMarshalNames(t *testing.T) {
	ts := newInitializedThreadState(t)
	const src = `
def f(self, other): return self.first, other.second
def g(self, other): return other.first, other.second, ('self', 'other')
def h(q): return ('first', 'second'), ('é', 'self'), q
def k(é, self): return é
`
	// The strs of a tuple are written where they come first, and the tuples
	// that are written again begin with the references to them.
	for _, c := range []struct{ item, what string }{
		{"\xa9\x02\xda\x04self\xda\x05other", "('self', 'other')"},
		{"\xa9\x02\xda\x05first\xda\x06second", "('first', 'second')"},
		{"\xa9\x02\xf4\x02\x00\x00\x00é", "('é', 'self')"},
	} {
		co := marshalTestCompile(t, ts, src, "<names>")
		data := marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION)
		if n := strings.Count(data, c.item); n != 1 {
			t.Errorf("%s is %d times in the data with FLAG_REF, want 1: %q", c.what, n, data)
		}
		if again, msg := marshalTestLoad(ts, data); again.IsNULL() {
			t.Fatal(msg)
		} else if n := strings.Count(marshalTestDump(t, ts, again, Py_MARSHAL_VERSION), c.item); n != 1 {
			t.Errorf("%s is written %d times with FLAG_REF for the code object that was read, want 1", c.what, n)
		}
	}

	// Tuples of a program are never joined, only names with a tuple.
	co := asCode(marshalTestFunction(t, ts, "def f(self, other): pass\n"))
	one, two := tupleOfStrs(co.localsplusnames()).value(), tupleOfStrs(co.localsplusnames()).value()
	pair := marshalTestDump(t, ts, PyTuple_Pack(one, two), Py_MARSHAL_VERSION)
	if back, msg := marshalTestLoad(ts, pair); back.IsNULL() || Is(asTuple(back).ObItem[0], asTuple(back).ObItem[1]) {
		t.Errorf("two equal tuples are read back as one (%s)", msg)
	}
	with := marshalTestDump(t, ts, PyTuple_Pack(one, two, co.value()), Py_MARSHAL_VERSION)
	if n := strings.Count(with, "\xa9\x02"); n != 1 {
		t.Errorf("%d of two equal tuples and the names of a code object have FLAG_REF, want the first: %q", n, with)
	}
}

// marshalTestFunction returns the code object of the function that src defines.
func marshalTestFunction(t *testing.T, ts *ThreadState, src string) Value {
	t.Helper()
	for _, c := range marshalTestCompile(t, ts, src, "<names>").coConsts.ObItem {
		if PyCode_Check(c) {
			return c
		}
	}
	t.Fatalf("no function in %q", src)
	return NULL
}

// TestMarshalNamesHostile reads code objects whose names are other objects than
// the tuple of strs that marshal writes.
func TestMarshalNamesHostile(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestFunction(t, ts, "def f(self): return self.first\n")
	data := marshalTestDump(t, ts, co, Py_MARSHAL_VERSION)
	names := "\x29\x01\xda\x05first"
	variables := "\x29\x01\xda\x04self"
	for _, item := range []string{names, variables} {
		if strings.Count(data, item) != 1 {
			t.Fatalf("not once in %q: %q", data, item)
		}
	}
	deep := strings.Repeat("\x29\x01", MAX_MARSHAL_STACK_DEPTH)
	for _, c := range []struct {
		what, old, with, want string
	}{
		{"unchanged", names, names, ""},
		{"with FLAG_REF", names, "\xa9\x01\xda\x05first", ""},
		{"TYPE_TUPLE", names, "(\x01\x00\x00\x00\xda\x05first", ""},
		{"not interned", names, "\x29\x01\xfa\x05first", ""},
		{"a longer tuple", names, "\x29\x02\xda\x05first\xda\x05other", ""},
		{"no names", names, "\x29\x00", "ValueError: bad marshal data"},
		{"a list", names, "[\x01\x00\x00\x00\xda\x05first", "SystemError: "},
		{"NULL", names, "0", "TypeError: NULL object in marshal data for code object"},
		{"an item NULL", names, "\x29\x010", "TypeError: NULL object in marshal data for tuple"},
		{"an int", names, "\x29\x01\xe9\x01\x00\x00\x00", "SystemError: non-string found in code slot"},
		{"a variable that is an int", variables, "\x29\x01\xe9\x01\x00\x00\x00", "SystemError: non-string found in code slot"},
		{"two variables with one kind", variables, "\x29\x02\xda\x04self\xda\x05other", "SystemError: "},
		{"variables that are a str", variables, "\xda\x04self", "SystemError: "},
		{"a reference to nothing", names, "\x29\x01r\xff\x00\x00\x00", "ValueError: bad marshal data (invalid reference)"},
		{"a negative reference", names, "\x29\x01r\xff\xff\xff\xff", "ValueError: bad marshal data (invalid reference)"},
		{"a reference to the code object", names, "\x29\x01r\x00\x00\x00\x00", "ValueError: bad marshal data (invalid reference)"},
		{"too deep", names, deep + "N", "ValueError: recursion limit exceeded"},
		{"a tuple longer than the data", names, "(\xff\xff\xff\x7f\xda\x05first", "Error: "},
	} {
		got, msg := marshalTestLoad(ts, strings.Replace(data, c.old, c.with, 1))
		if c.want == "" && got.IsNULL() || c.want != "" && !strings.Contains(msg, c.want) {
			t.Errorf("%s: %q, want %q", c.what, msg, c.want)
		}
	}
	for cut := range len(data) {
		if got, _ := marshalTestLoad(ts, data[:cut]); !got.IsNULL() {
			t.Errorf("the first %d of %d bytes are read", cut, len(data))
		}
	}

	// A code object among the names has names of its own, which are read
	// between those of the outer one.
	outer := strings.Replace(data, variables, "\x29\x03\xda\x04self"+data+"\xda\x04self", 1)
	if got, msg := marshalTestLoad(ts, outer); !got.IsNULL() {
		t.Errorf("a code object among the names is read (%s)", msg)
	}
}

// TestReplaceSharesNames: a code object and its replace() have one array of
// names, as they have the same names, and the names given to replace() are
// another one.
func TestReplaceSharesNames(t *testing.T) {
	ts := newInitializedThreadState(t)
	f := marshalTestFunction(t, ts, "def f(self): return self.first\n")
	replace := func(name string, v Value) *PyCodeObject {
		r := code_replace(ts, f, []Value{v}, asTuple(PyTuple_Pack(internedValue(ts, name))))
		if r.IsNULL() {
			t.Fatal(marshalTestError(ts))
		}
		return asCode(r)
	}
	co := asCode(f)
	if replace("co_firstlineno", MakeInt(5)).coNamesAt != co.coNamesAt {
		t.Error("replace() copied the names")
	}
	other := replace("co_names", PyTuple_Pack(PyUnicode_FromString("second")))
	if other.coNamesAt == co.coNamesAt || co.names()[0].goString() != "first" || other.names()[0].goString() != "second" || other.varNameAt(0).O != co.varNameAt(0).O {
		t.Errorf("names %v of the new code object, %v of the old one", other.names()[0].goString(), co.names()[0].goString())
	}
}

// TestNamesTuples: code objects with equal names have one tuple co_names while
// one of them or a program has it. The table that finds it keeps it no longer, and
// does not grow with those that are gone.
func TestNamesTuples(t *testing.T) {
	ts := newInitializedThreadState(t)
	table := &ts.interp.namesTuples
	compiled := func(a, b string) *PyCodeObject {
		return asCode(marshalTestFunction(t, ts, fmt.Sprintf("def f(self): return self.%s, self.%s\n", a, b)))
	}
	one, two := compiled("first", "second"), compiled("first", "second")
	if one.namesTuple(ts) != two.namesTuple(ts) {
		t.Error("equal names have two tuples")
	}
	if one.namesTuple(ts) == compiled("second", "first").namesTuple(ts) {
		t.Error("names in another order have the same tuple")
	}

	freed := func() weak.Pointer[TupleObject] {
		tuple := compiled("third", "fourth").namesTuple(ts)
		if table.get([]*StrObject{asStr(tuple.ObItem[0]), asStr(tuple.ObItem[1])}) != tuple {
			t.Error("the tuple is not in the table")
		}
		return weak.Make(tuple)
	}()
	for range 3 {
		runtime.GC()
	}
	if freed.Value() != nil {
		t.Error("a tuple that no code object has is not freed")
	}

	// Two compilations in each round, and the table of 256 entries.
	for round := range 1000 {
		if compiled(fmt.Sprintf("a%d", round), "x").namesTuple(ts) != compiled(fmt.Sprintf("a%d", round), "x").namesTuple(ts) {
			t.Fatalf("round %d: equal names have two tuples", round)
		}
		if round%100 == 99 {
			runtime.GC()
		}
	}
	if n := len(table.tuples); n > 256 {
		t.Errorf("%d entries after 1000 tuples that are gone", n)
	}
	runtime.KeepAlive(two)
	if table.get(one.names()) != one.namesTuple(ts) {
		t.Error("a tuple that is in use is no longer in the table")
	}

	// Two tuples of one hash.
	wrong := compiled("fifth", "sixth").namesTuple(ts)
	table.tuples[tuple_hash_strs(one.names())] = weak.Make(wrong)
	if table.get(one.names()) == wrong {
		t.Error("the tuple of other names with the same hash is taken")
	}
	runtime.KeepAlive(wrong)
}

// TestMarshalNamesOfManyCodeObjects reads small data in which many code objects
// refer to one large tuple of names: those that have the same two tuples have
// one array, and where each needs its own the memory limit ends the load.
func TestMarshalNamesOfManyCodeObjects(t *testing.T) {
	ts := newInitializedThreadState(t)
	const nnames, ncodes = 1000, 700
	long := func(n int) string { return string([]byte{byte(n), byte(n >> 8), byte(n >> 16), byte(n >> 24)}) }
	ref := func(i int) string { return "r" + long(i) }
	co := marshalTestFunction(t, ts, "def f(self): return self.first\n")
	// Version 2 has no FLAG_REF, so that the code object can stand anywhere.
	dump := func(v Value) string { return marshalTestDump(t, ts, v, 2) }
	names, variables := dump(tupleOfStrs(asCode(co).names()).value()), dump(tupleOfStrs(asCode(co).localsplusnames()).value())
	code := dump(co)
	if strings.Count(code, names) != 1 || strings.Count(code, variables) != 1 {
		t.Fatalf("not once in %q: %q, %q", code, names, variables)
	}
	// References 0 to 2: a str, the tuple of names, the tuple of variables.
	data := func(variables string) string {
		c := strings.Replace(strings.Replace(code, names, ref(1), 1), dump(tupleOfStrs(asCode(co).localsplusnames()).value()), variables, 1)
		return "(" + long(3+ncodes) + "\xda\x05first" + "\xa8" + long(nnames) + strings.Repeat(ref(0), nnames) +
			"\xa8" + long(1) + ref(0) + strings.Repeat(c, ncodes)
	}

	v, msg := marshalTestLoad(ts, data(ref(2)))
	if v.IsNULL() {
		t.Fatal(msg)
	}
	codes := asTuple(v).ObItem[3:]
	for i, c := range codes {
		if asCode(c).coNamesAt != asCode(codes[0]).coNamesAt {
			t.Fatalf("code object %d has another array of the same names", i)
		}
	}
	if n := len(asCode(codes[ncodes-1]).names()); n != nnames {
		t.Errorf("%d names, want %d", n, nnames)
	}

	own := data(variables)
	if v, msg = marshalTestLoad(ts, own); v.IsNULL() {
		t.Fatal(msg)
	}
	codes = asTuple(v).ObItem[3:]
	if asCode(codes[0]).coNamesAt == asCode(codes[1]).coNamesAt {
		t.Error("code objects with other tuples of variables have one array")
	}
	v, codes = NULL, nil
	runtime.GC()
	limitMemory(t, 1<<30)
	mem_collect()
	prev := debug.SetGCPercent(-1) // a collection forgets what was asked for
	asked := memSince.Load()
	v, msg = marshalTestLoad(ts, own)
	asked = memSince.Load() - asked
	debug.SetGCPercent(prev)
	if v.IsNULL() {
		t.Fatal(msg)
	}
	if asked < 5*marshalNamesAsk {
		t.Errorf("the load asked for %d KB, its arrays of names have 5.3 MB", asked>>10)
	}
	v = NULL
	limitMemory(t, 2<<20)
	if v, msg = marshalTestLoad(ts, own); !v.IsNULL() || !strings.Contains(msg, "MemoryError") {
		t.Errorf("%d KB of data are read into 5.3 MB of names over the memory limit: %q", len(own)>>10, msg)
	}
}
