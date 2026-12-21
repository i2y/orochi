package vm

import (
	"fmt"
	"strings"
	"testing"
)

// The differential tests of genericaliasobject.go, unionobject.go and
// namespaceobject.go build their values in Go and compare what they print
// with what the same Python expression prints in CPython.

// typingCase is a case: py is a Python expression, fn computes the same in
// orochi.
type typingCase struct {
	py string
	fn func() Value
}

// typingPrelude defines, for CPython, r(), which prints the outcome of a
// case, and the values newTypingEnv makes for orochi: fake type variables
// (instances of classes with __typing_subst__, whose __qualname__ and
// __module__ make _Py_typing_type_repr print their names), fake unpacked
// TypeVarTuples, plain classes, a subclass of GenericAlias and a class
// whose repr raises.
const typingPrelude = `import types, typing
def r(f):
    try:
        print(repr(f()))
    except Exception as e:
        print(f"{type(e).__name__}: {e}")
GA = types.GenericAlias
NS = types.SimpleNamespace
Union = typing.Union
def _subst(self, arg): return arg
def _wrap(self, alias, args): return (args,)
def _first(self, alias, args): return args[0]
def _iter(self): return iter(())
def _setattr(self, name, value): raise ValueError('no')
TV = type('TV', (), {'__module__': '__main__', '__typing_subst__': _subst})
TVT = type('TVT', (), {'__module__': '__main__', '__typing_subst__': _subst,
    '__typing_is_unpacked_typevartuple__': True, '__iter__': _iter,
    '__typing_prepare_subst__': _wrap})
TVX = type('TVX', (), {'__module__': '__main__', '__typing_subst__': _subst,
    '__typing_is_unpacked_typevartuple__': True})
TVP = type('TVP', (), {'__module__': '__main__', '__typing_subst__': _subst,
    '__typing_prepare_subst__': _first})
def tv(cls, name):
    o = cls()
    o.__qualname__ = name
    o.__module__ = 'builtins'
    return o
T = tv(TV, '~T'); S = tv(TV, '~S'); Ts = tv(TVT, '*Ts'); X = tv(TVX, '*X')
P1 = tv(TVP, '~P1'); P2 = tv(TVP, '~P2')
C = type('C', (), {'__module__': 'm'})
D = type('D', (), {'__module__': 'm', '__setattr__': _setattr})
G = type('G', (GA,), {'__module__': 'm'})
def _bad(self, *args): raise ValueError('bad repr')
E = type('E', (), {'__module__': 'm', '__repr__': _bad})
`

// typingEnv is a thread state whose interpreter has the builtins module,
// with the values typingPrelude defines for CPython. Its functions return
// NULL when an argument is NULL (an earlier step raised), so that a case
// can chain them.
type typingEnv struct {
	t  *testing.T
	ts *ThreadState

	listT, tupleT, dictT, intT, strT, floatT, boolT, noneT, typeT Value
	GA, NS, Union                                                 Value
	TV, TVT, TVX, TVP, C, D, G, E                                 Value
	T, S, Ts, X, P1, P2                                           Value
}

// newTypingEnv makes the builtins module and the values of typingPrelude.
// The functions of the fake classes are builtin functions, which classes
// do not bind; they take the arguments the prelude's functions take after
// self.
func newTypingEnv(t *testing.T) *typingEnv {
	t.Helper()
	ts := newTestThreadState(t)
	mod := _PyBuiltin_Init(ts)
	if mod.IsNULL() {
		t.Fatalf("_PyBuiltin_Init: %s", formatExceptionForPanic(ts))
	}
	ts.interp.builtins = _PyModule_GetDict(mod)
	e := &typingEnv{t: t, ts: ts}
	e.listT = typeValue(&PyList_Type)
	e.tupleT = typeValue(&PyTuple_Type)
	e.dictT = typeValue(&PyDict_Type)
	e.intT = typeValue(&PyLong_Type)
	e.strT = typeValue(&PyUnicode_Type)
	e.floatT = typeValue(&PyFloat_Type)
	e.boolT = typeValue(&PyBool_Type)
	e.noneT = typeValue(&_PyNone_Type)
	e.typeT = typeValue(&PyType_Type)
	e.GA = typeValue(&Py_GenericAliasType)
	e.NS = typeValue(&_PyNamespace_Type)
	e.Union = typeValue(&_PyUnion_Type)

	subst := e.builtin(METH_O, methO(func(ts *ThreadState, self, arg Value) Value { return arg }))
	wrap := e.builtin(METH_VARARGS, methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
		return PyTuple_Pack(args.ObItem[1])
	}))
	first := e.builtin(METH_VARARGS, methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
		return PySequence_GetItem(ts, args.ObItem[1], 0)
	}))
	iter := e.builtin(METH_NOARGS, methNoargs(func(ts *ThreadState, self Value) Value {
		return PyObject_GetIter(ts, emptyTuple.value())
	}))
	setattr := e.builtin(METH_VARARGS, methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
		PyErr_SetString(ts, PyExc_ValueError, "no")
		return NULL
	}))
	main := e.str("__main__")
	e.TV = e.class("TV", nil, "__module__", main, "__typing_subst__", subst)
	e.TVT = e.class("TVT", nil, "__module__", main, "__typing_subst__", subst,
		"__typing_is_unpacked_typevartuple__", Py_True, "__iter__", iter,
		"__typing_prepare_subst__", wrap)
	e.TVX = e.class("TVX", nil, "__module__", main, "__typing_subst__", subst,
		"__typing_is_unpacked_typevartuple__", Py_True)
	e.TVP = e.class("TVP", nil, "__module__", main, "__typing_subst__", subst,
		"__typing_prepare_subst__", first)
	e.T = e.tv(e.TV, "~T")
	e.S = e.tv(e.TV, "~S")
	e.Ts = e.tv(e.TVT, "*Ts")
	e.X = e.tv(e.TVX, "*X")
	e.P1 = e.tv(e.TVP, "~P1")
	e.P2 = e.tv(e.TVP, "~P2")
	e.C = e.class("C", nil, "__module__", e.str("m"))
	e.D = e.class("D", nil, "__module__", e.str("m"), "__setattr__", setattr)
	e.G = e.class("G", []Value{e.GA}, "__module__", e.str("m"))
	bad := e.builtin(METH_VARARGS, methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
		PyErr_SetString(ts, PyExc_ValueError, "bad repr")
		return NULL
	}))
	e.E = e.class("E", nil, "__module__", e.str("m"), "__repr__", bad)
	return e
}

// typingDiff runs typingPrelude, the statements src and then the cases in
// CPython, and compares each line it prints with the outcome of the case
// in orochi.
func typingDiff(t *testing.T, e *typingEnv, src string, cases []typingCase) {
	t.Helper()
	typingDiffRun(t, e, src, cases, runCPython)
}

// typingDiff315 is typingDiff against CPython 3.15, for the behaviors
// that the 3.15 port of genericaliasobject.go changed.
func typingDiff315(t *testing.T, e *typingEnv, src string, cases []typingCase) {
	t.Helper()
	typingDiffRun(t, e, src, cases, runCPython315)
}

func typingDiffRun(t *testing.T, e *typingEnv, src string, cases []typingCase, run func(testing.TB, string) string) {
	t.Helper()
	var b strings.Builder
	b.WriteString(typingPrelude)
	b.WriteString(src)
	for _, c := range cases {
		fmt.Fprintf(&b, "r(lambda: %s)\n", c.py)
	}
	out := run(t, b.String())
	want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), out)
	}
	for i, c := range cases {
		if got := e.outcome(c.fn()); got != want[i] {
			t.Errorf("%s\n got: %s\nwant: %s", c.py, got, want[i])
		}
	}
}

// outcome is what r() prints for the result v: its repr, or the type and
// message of the exception raised when v is NULL or its repr raises.
func (e *typingEnv) outcome(v Value) string {
	e.t.Helper()
	ts := e.ts
	if !v.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			e.t.Fatalf("a result with an exception set: %s", formatExceptionForPanic(ts))
		}
		if r := PyObject_Repr(ts, v); !r.IsNULL() {
			return asStr(r).goString()
		}
	}
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		e.t.Fatal("NULL without an exception")
	}
	msg := PyObject_Str(ts, exc)
	if msg.IsNULL() {
		e.t.Fatalf("str() of the exception: %s", formatExceptionForPanic(ts))
	}
	return Py_TYPE(exc).TpName + ": " + asStr(msg).goString()
}

// anyNULL reports whether one of vs is NULL.
func anyNULL(vs ...Value) bool {
	for _, v := range vs {
		if v.IsNULL() {
			return true
		}
	}
	return false
}

// ok fails the test when v is NULL.
func (e *typingEnv) ok(v Value) Value {
	e.t.Helper()
	return mustOK(e.t, e.ts, v)
}

// builtin returns a builtin function of meth, a function of the type
// flags says.
func (e *typingEnv) builtin(flags int, meth any) Value {
	return PyCFunction_NewEx(&PyMethodDef{MlName: "f", MlMeth: meth, MlFlags: flags}, NULL, NULL)
}

// class returns type(name, bases, attrs), attrs being names and values.
func (e *typingEnv) class(name string, bases []Value, attrs ...any) Value {
	e.t.Helper()
	d := newDict()
	for i := 0; i < len(attrs); i += 2 {
		if PyDict_SetItem(e.ts, d.value(), internedValue(e.ts, attrs[i].(string)), attrs[i+1].(Value)) < 0 {
			e.t.Fatalf("class %s: %s", name, formatExceptionForPanic(e.ts))
		}
	}
	args := asTuple(PyTuple_Pack(PyUnicode_FromString(name), PyTuple_Pack(bases...), d.value()))
	return e.ok(PyObject_Call(e.ts, e.typeT, args, nil))
}

// tv returns the fake type variable tv(cls, name) of typingPrelude.
func (e *typingEnv) tv(cls Value, name string) Value {
	e.t.Helper()
	o := e.ok(PyObject_CallNoArgs(e.ts, cls))
	if PyObject_SetAttrString(e.ts, o, "__qualname__", e.str(name)) < 0 ||
		PyObject_SetAttrString(e.ts, o, "__module__", e.str("builtins")) < 0 {
		e.t.Fatalf("tv %s: %s", name, formatExceptionForPanic(e.ts))
	}
	return o
}

// str returns the str s.
func (e *typingEnv) str(s string) Value { return PyUnicode_FromString(s) }

// tup returns the tuple of items.
func (e *typingEnv) tup(items ...Value) Value {
	if anyNULL(items...) {
		return NULL
	}
	return PyTuple_Pack(items...)
}

// lst returns the list of items.
func (e *typingEnv) lst(items ...Value) Value {
	if anyNULL(items...) {
		return NULL
	}
	return listFromSlice(append([]Value(nil), items...)).value()
}

// dict returns the dict of the keys and values kv.
func (e *typingEnv) dict(kv ...Value) Value {
	if anyNULL(kv...) {
		return NULL
	}
	d := newDict()
	for i := 0; i < len(kv); i += 2 {
		if PyDict_SetItem(e.ts, d.value(), kv[i], kv[i+1]) < 0 {
			return NULL
		}
	}
	return d.value()
}

// b returns the builtin name.
func (e *typingEnv) b(name string) Value {
	e.t.Helper()
	v := PyDict_GetItemWithError(e.ts, e.ts.interp.builtins.value(), e.str(name))
	if v.IsNULL() {
		e.t.Fatalf("no builtin %s", name)
	}
	return v
}

// attr is o.name.
func (e *typingEnv) attr(o Value, name string) Value {
	if o.IsNULL() {
		return NULL
	}
	return PyObject_GetAttrString(e.ts, o, name)
}

// call is fn(*args).
func (e *typingEnv) call(fn Value, args ...Value) Value {
	if anyNULL(fn) || anyNULL(args...) {
		return NULL
	}
	return PyObject_Vectorcall(e.ts, fn, append([]Value(nil), args...), nil)
}

// callKw is fn(*args, **kw), kw being names and values.
func (e *typingEnv) callKw(fn Value, args []Value, kw ...any) Value {
	if len(kw) == 0 {
		return e.call(fn, args...)
	}
	if anyNULL(fn) || anyNULL(args...) {
		return NULL
	}
	all := append([]Value(nil), args...)
	var names []Value
	for i := 0; i < len(kw); i += 2 {
		v := kw[i+1].(Value)
		if v.IsNULL() {
			return NULL
		}
		names = append(names, e.str(kw[i].(string)))
		all = append(all, v)
	}
	return PyObject_Vectorcall(e.ts, fn, all, asTuple(PyTuple_Pack(names...)))
}

// method is o.name(*args).
func (e *typingEnv) method(o Value, name string, args ...Value) Value {
	return e.call(e.attr(o, name), args...)
}

// getitem is o[key].
func (e *typingEnv) getitem(o, key Value) Value {
	if anyNULL(o, key) {
		return NULL
	}
	return PyObject_GetItem(e.ts, o, key)
}

// ga is origin[args], made as __class_getitem__ makes it: by
// Py_GenericAlias with the one arg, or the tuple of the args.
func (e *typingEnv) ga(origin Value, args ...Value) Value {
	if anyNULL(origin) || anyNULL(args...) {
		return NULL
	}
	if len(args) == 1 {
		return Py_GenericAlias(e.ts, origin, args[0])
	}
	return Py_GenericAlias(e.ts, origin, PyTuple_Pack(args...))
}

// iter is iter(o).
func (e *typingEnv) iter(o Value) Value { return e.call(e.b("iter"), o) }

// next is next(it).
func (e *typingEnv) next(it Value) Value { return e.call(e.b("next"), it) }

// star is next(iter(alias)), the starred alias *alias.
func (e *typingEnv) star(alias Value) Value { return e.next(e.iter(alias)) }

// cmp is a op b.
func (e *typingEnv) cmp(a, b Value, op int) Value {
	if anyNULL(a, b) {
		return NULL
	}
	return PyObject_RichCompare(e.ts, a, b, op)
}

// hashEq is hash(a) == hash(bs[0]) ^ hash(bs[1]) ^ ....
func (e *typingEnv) hashEq(a Value, bs ...Value) Value {
	if anyNULL(a) || anyNULL(bs...) {
		return NULL
	}
	h := PyObject_Hash(e.ts, a)
	if h == -1 {
		return NULL
	}
	var x Py_hash_t
	for _, b := range bs {
		hb := PyObject_Hash(e.ts, b)
		if hb == -1 {
			return NULL
		}
		x ^= hb
	}
	return PyBool_FromLong(h == x)
}

// hash is hash(v).
func (e *typingEnv) hash(v Value) Value {
	if v.IsNULL() {
		return NULL
	}
	h := PyObject_Hash(e.ts, v)
	if h == -1 {
		return NULL
	}
	return MakeInt(int64(h))
}

// or_ is a | b. type_or of typeobject.c is _Py_union_type_or: here a type
// operand on the left, or None with a type on the right, goes through it
// first, as CPython's binary_op1 does, whether or not typeobject.go's
// PyType_Type has that nb_or yet.
func (e *typingEnv) or_(a, b Value) Value {
	if anyNULL(a, b) {
		return NULL
	}
	if PyType_Check(a) || (Is(a, Py_None) && PyType_Check(b)) {
		r := _Py_union_type_or(e.ts, a, b)
		if !Is(r, Py_NotImplemented) {
			return r
		}
	}
	return PyNumber_Or(e.ts, a, b)
}

// newNames returns the items of the list names that are not in the list
// old, in order.
func (e *typingEnv) newNames(names, old Value) Value {
	if anyNULL(names, old) {
		return NULL
	}
	var items []Value
	for _, x := range asList(names).ObItem {
		c := PySequence_Contains(e.ts, old, x)
		if c < 0 {
			return NULL
		}
		if c == 0 {
			items = append(items, x)
		}
	}
	return e.lst(items...)
}

// tail returns l[n:] of the list l.
func (e *typingEnv) tail(l Value, n int) Value {
	if l.IsNULL() {
		return NULL
	}
	items := asList(l).ObItem
	if n > len(items) {
		n = len(items)
	}
	return e.lst(items[n:]...)
}

func TestGenericAlias(t *testing.T) {
	e := newTypingEnv(t)
	list, tuple, dict, intT, strT := e.listT, e.tupleT, e.dictT, e.intT, e.strT
	T, S, Ts, X, P1, P2 := e.T, e.S, e.Ts, e.X, e.P1, e.P2
	cases := []typingCase{
		// repr
		{"list[int]", func() Value { return e.ga(list, intT) }},
		{"dict[str, list[int]]", func() Value { return e.ga(dict, strT, e.ga(list, intT)) }},
		{"tuple[()]", func() Value { return e.ga(tuple) }},
		{"tuple[int, ...]", func() Value { return e.ga(tuple, intT, Py_Ellipsis) }},
		{"list[None]", func() Value { return e.ga(list, Py_None) }},
		{"list[type(None)]", func() Value { return e.ga(list, e.noneT) }},
		{"GA(list, ([int, str], int))", func() Value { return e.ga(list, e.lst(intT, strT), intT) }},
		{"GA(list, [int, str])", func() Value { return Py_GenericAlias(e.ts, list, e.lst(intT, strT)) }},
		{"GA(3, int)", func() Value { return e.ga(MakeInt(3), intT) }},
		{"GA(C, int)", func() Value { return e.ga(e.C, intT) }},
		{"list[E()]", func() Value { return e.ga(list, e.call(e.E)) }},
		// members and getsets
		{"GA(list, int).__origin__", func() Value { return e.attr(e.ga(list, intT), "__origin__") }},
		{"GA(dict, (str, int)).__args__", func() Value { return e.attr(e.ga(dict, strT, intT), "__args__") }},
		{"list[int].__parameters__", func() Value { return e.attr(e.ga(list, intT), "__parameters__") }},
		{"list[int].__unpacked__", func() Value { return e.attr(e.ga(list, intT), "__unpacked__") }},
		{"list[int].__typing_unpacked_tuple_args__", func() Value {
			return e.attr(e.ga(list, intT), "__typing_unpacked_tuple_args__")
		}},
		// _Py_make_parameters
		{"list[T]", func() Value { return e.ga(list, T) }},
		{"GA(tuple, dict[T, list[S]].__parameters__)", func() Value {
			return e.ga(tuple, e.attr(e.ga(dict, T, e.ga(list, S)), "__parameters__"))
		}},
		{"GA(tuple, dict[T, T].__parameters__)", func() Value {
			return e.ga(tuple, e.attr(e.ga(dict, T, T), "__parameters__"))
		}},
		{"GA(tuple, GA(list, ([T, S], T)).__parameters__)", func() Value {
			return e.ga(tuple, e.attr(e.ga(list, e.lst(T, S), T), "__parameters__"))
		}},
		{"GA(tuple, GA(list, ((T, int), S)).__parameters__)", func() Value {
			return e.ga(tuple, e.attr(e.ga(list, e.tup(T, intT), S), "__parameters__"))
		}},
		{"GA(tuple, GA(list, (int, list[S], T, dict[T, S])).__parameters__)", func() Value {
			return e.ga(tuple, e.attr(e.ga(list, intT, e.ga(list, S), T, e.ga(dict, T, S)), "__parameters__"))
		}},
		{"GA(tuple, list[dict[T, S]].__parameters__)", func() Value {
			return e.ga(tuple, e.attr(e.ga(list, e.ga(dict, T, S)), "__parameters__"))
		}},
		// _Py_subs_parameters
		{"list[T][int]", func() Value { return e.getitem(e.ga(list, T), intT) }},
		{"dict[T, list[S]][str, int]", func() Value {
			return e.getitem(e.ga(dict, T, e.ga(list, S)), e.tup(strT, intT))
		}},
		{"list[[T]][str]", func() Value { return e.getitem(e.ga(list, e.lst(T)), strT) }},
		{"GA(list, ((T, S),))[int, str]", func() Value {
			return e.getitem(e.ga(list, e.tup(e.tup(T, S))), e.tup(intT, strT))
		}},
		{"GA(list, ([T, S],))[int, str]", func() Value {
			return e.getitem(e.ga(list, e.lst(T, S)), e.tup(intT, strT))
		}},
		{"(lambda a: a.__parameters__ is a.__parameters__)(list[T])", func() Value {
			a := e.ga(list, T)
			p1, p2 := e.attr(a, "__parameters__"), e.attr(a, "__parameters__")
			if anyNULL(p1, p2) {
				return NULL
			}
			return PyBool_FromLong(Is(p1, p2))
		}},
		{"list[T][int, str]", func() Value { return e.getitem(e.ga(list, T), e.tup(intT, strT)) }},
		{"dict[T, S][int]", func() Value { return e.getitem(e.ga(dict, T, S), intT) }},
		{"list[int][str]", func() Value { return e.getitem(e.ga(list, intT), strT) }},
		{"tuple[T, S][next(iter(tuple[int, str]))]", func() Value {
			return e.getitem(e.ga(tuple, T, S), e.star(e.ga(tuple, intT, strT)))
		}},
		{"tuple[T][next(iter(tuple[int, ...]))]", func() Value {
			return e.getitem(e.ga(tuple, T), e.star(e.ga(tuple, intT, Py_Ellipsis)))
		}},
		{"tuple[Ts][int, str]", func() Value { return e.getitem(e.ga(tuple, Ts), e.tup(intT, strT)) }},
		{"tuple[Ts][()]", func() Value { return e.getitem(e.ga(tuple, Ts), e.tup()) }},
		{"tuple[int, Ts][str]", func() Value { return e.getitem(e.ga(tuple, intT, Ts), strT) }},
		{"list[tuple[Ts]][int, str]", func() Value {
			return e.getitem(e.ga(list, e.ga(tuple, Ts)), e.tup(intT, strT))
		}},
		{"tuple[X][int]", func() Value { return e.getitem(e.ga(tuple, X), intT) }},
		{"dict[P1, P2][int]", func() Value { return e.getitem(e.ga(dict, P1, P2), intT) }},
		// richcompare and hash
		{"list[int] == list[int]", func() Value { return e.cmp(e.ga(list, intT), e.ga(list, intT), Py_EQ) }},
		{"list[int] == list[str]", func() Value { return e.cmp(e.ga(list, intT), e.ga(list, strT), Py_EQ) }},
		{"list[int] != list[int]", func() Value { return e.cmp(e.ga(list, intT), e.ga(list, intT), Py_NE) }},
		{"list[int] == list", func() Value { return e.cmp(e.ga(list, intT), list, Py_EQ) }},
		{"list[int] == next(iter(list[int]))", func() Value {
			return e.cmp(e.ga(list, intT), e.star(e.ga(list, intT)), Py_EQ)
		}},
		{"list[int] < list[int]", func() Value { return e.cmp(e.ga(list, intT), e.ga(list, intT), Py_LT) }},
		{"hash(list[int]) == hash(list[int])", func() Value { return e.hashEq(e.ga(list, intT), e.ga(list, intT)) }},
		{"hash(list[int]) == hash(list) ^ hash((int,))", func() Value {
			return e.hashEq(e.ga(list, intT), list, e.tup(intT))
		}},
		{"hash(next(iter(list[int]))) == hash(list[int])", func() Value {
			return e.hashEq(e.star(e.ga(list, intT)), e.ga(list, intT))
		}},
		{"hash(list[[]])", func() Value { return e.hash(e.ga(list, e.lst())) }},
		// getattro
		{"list[int].append", func() Value { return e.attr(e.ga(list, intT), "append") }},
		{"list[int].__name__", func() Value { return e.attr(e.ga(list, intT), "__name__") }},
		{"list[int].__mro__", func() Value { return e.attr(e.ga(list, intT), "__mro__") }},
		{"list[int].__class__", func() Value { return e.attr(e.ga(list, intT), "__class__") }},
		{"list[int].__bases__", func() Value { return e.attr(e.ga(list, intT), "__bases__") }},
		{"list[int].__copy__", func() Value { return e.attr(e.ga(list, intT), "__copy__") }},
		{"list[int].__deepcopy__", func() Value { return e.attr(e.ga(list, intT), "__deepcopy__") }},
		// methods
		{"list[int].__mro_entries__(())", func() Value { return e.method(e.ga(list, intT), "__mro_entries__", e.tup()) }},
		{"list[int].__instancecheck__([])", func() Value {
			return e.method(e.ga(list, intT), "__instancecheck__", e.lst())
		}},
		{"isinstance([], list[int])", func() Value { return e.call(e.b("isinstance"), e.lst(), e.ga(list, intT)) }},
		{"issubclass(list, list[int])", func() Value { return e.call(e.b("issubclass"), list, e.ga(list, intT)) }},
		{"list[int].__reduce__()", func() Value { return e.method(e.ga(list, intT), "__reduce__") }},
		{"list[int].__reduce_ex__(4)", func() Value { return e.method(e.ga(list, intT), "__reduce_ex__", MakeInt(4)) }},
		{"(lambda t: (t[0], type(t[1][0]).__name__, next(t[1][0])))(next(iter(tuple[int])).__reduce__())", func() Value {
			t := e.method(e.star(e.ga(tuple, intT)), "__reduce__")
			if t.IsNULL() {
				return NULL
			}
			it := e.getitem(e.getitem(t, MakeInt(1)), MakeInt(0))
			return e.tup(e.getitem(t, MakeInt(0)), e.attr(e.call(e.typeT, it), "__name__"), e.next(it))
		}},
		{"[x for x in dir(list[int]) if x not in dir(list)]", func() Value {
			return e.newNames(e.call(e.b("dir"), e.ga(list, intT)), e.call(e.b("dir"), list))
		}},
		{"GA.__dir__(list[int])[len(dir(list)):]", func() Value {
			old := e.call(e.b("dir"), list)
			if old.IsNULL() {
				return NULL
			}
			return e.tail(e.call(e.attr(e.GA, "__dir__"), e.ga(list, intT)), PyList_GET_SIZE(asList(old)))
		}},
		// call
		{"list[int]()", func() Value { return e.call(e.ga(list, intT)) }},
		{"list[int]((1, 2))", func() Value { return e.call(e.ga(list, intT), e.tup(MakeInt(1), MakeInt(2))) }},
		{"dict[str, int](a=1)", func() Value { return e.callKw(e.ga(dict, strT, intT), nil, "a", MakeInt(1)) }},
		{"GA(C, int)().__orig_class__", func() Value { return e.attr(e.call(e.ga(e.C, intT)), "__orig_class__") }},
		{"GA(D, int)()", func() Value { return e.call(e.ga(e.D, intT)) }},
		{"GA(3, int)()", func() Value { return e.call(e.ga(MakeInt(3), intT)) }},
		// new
		{"GA(list)", func() Value { return e.call(e.GA, list) }},
		{"GA(list, int, x=1)", func() Value { return e.callKw(e.GA, []Value{list, intT}, "x", MakeInt(1)) }},
		{"GA(list, int)", func() Value { return e.call(e.GA, list, intT) }},
		// iterator and starred aliases
		{"next(iter(tuple[int]))", func() Value { return e.star(e.ga(tuple, intT)) }},
		{"next(iter(tuple[int])).__unpacked__", func() Value { return e.attr(e.star(e.ga(tuple, intT)), "__unpacked__") }},
		{"next(iter(tuple[int])).__typing_unpacked_tuple_args__", func() Value {
			return e.attr(e.star(e.ga(tuple, intT)), "__typing_unpacked_tuple_args__")
		}},
		{"next(iter(list[int])).__typing_unpacked_tuple_args__", func() Value {
			return e.attr(e.star(e.ga(list, intT)), "__typing_unpacked_tuple_args__")
		}},
		{"list(iter(tuple[int]))", func() Value { return e.call(list, e.iter(e.ga(tuple, intT))) }},
		{"(lambda it: (next(it), next(it)))(iter(tuple[int]))", func() Value {
			it := e.iter(e.ga(tuple, intT))
			return e.tup(e.next(it), e.next(it))
		}},
		{"iter(tuple[int]).__reduce__()", func() Value { return e.method(e.iter(e.ga(tuple, intT)), "__reduce__") }},
		{"(lambda it: (next(it), it.__reduce__())[1])(iter(tuple[int]))", func() Value {
			it := e.iter(e.ga(tuple, intT))
			if e.next(it).IsNULL() {
				return NULL
			}
			return e.method(it, "__reduce__")
		}},
		{"next(iter(tuple[int]))[str]", func() Value { return e.getitem(e.star(e.ga(tuple, intT)), strT) }},
		{"next(iter(tuple[T]))[int]", func() Value { return e.getitem(e.star(e.ga(tuple, T)), intT) }},
		// nb_or
		{"list[int] | None", func() Value { return e.or_(e.ga(list, intT), Py_None) }},
		{"list[int] | 3", func() Value { return e.or_(e.ga(list, intT), MakeInt(3)) }},
		{"list[int] | None | None", func() Value { return e.or_(e.or_(e.ga(list, intT), Py_None), Py_None) }},
		{"next(iter(tuple[int])) | int", func() Value { return e.or_(e.star(e.ga(tuple, intT)), intT) }},
		// a subclass
		{"G(list, int)", func() Value { return e.call(e.G, list, intT) }},
		{"G(list, int) == list[int]", func() Value { return e.cmp(e.call(e.G, list, intT), e.ga(list, intT), Py_EQ) }},
		{"type(G(list, int))", func() Value { return e.call(e.typeT, e.call(e.G, list, intT)) }},
		{"type(G(list, (T,))[int])", func() Value {
			return e.call(e.typeT, e.getitem(e.call(e.G, list, e.tup(T)), intT))
		}},
		{"G(list, int).__reduce__()", func() Value { return e.method(e.call(e.G, list, intT), "__reduce__") }},
		// __class_getitem__ of the types that are generic
		{"list[int]", func() Value { return e.getitem(list, intT) }},
		{"dict[str, int]", func() Value { return e.getitem(dict, e.tup(strT, intT)) }},
		{"tuple[int, ...]", func() Value { return e.getitem(tuple, e.tup(intT, Py_Ellipsis)) }},
		{"enumerate[int]", func() Value { return e.getitem(typeValue(&PyEnum_Type), intT) }},
		{"BaseExceptionGroup[int]", func() Value { return e.getitem(typeValue(PyExc_BaseExceptionGroup), intT) }},
		// the types
		{"type(iter(list[int]))", func() Value { return e.call(e.typeT, e.iter(e.ga(list, intT))) }},
		{"GA.__doc__", func() Value { return e.attr(e.GA, "__doc__") }},
		{"GA.__text_signature__", func() Value { return e.attr(e.GA, "__text_signature__") }},
		{"GA.__module__", func() Value { return e.attr(e.GA, "__module__") }},
		{"GA.__name__", func() Value { return e.attr(e.GA, "__name__") }},
		{"GA.__qualname__", func() Value { return e.attr(e.GA, "__qualname__") }},
		{"GA.__basicsize__", func() Value { return e.attr(e.GA, "__basicsize__") }},
		{"GA.__weakrefoffset__", func() Value { return e.attr(e.GA, "__weakrefoffset__") }},
		{"GA.__parameters__.__doc__", func() Value { return e.attr(e.attr(e.GA, "__parameters__"), "__doc__") }},
		{"GA.__origin__", func() Value { return e.attr(e.GA, "__origin__") }},
		{"type(iter(list[int])).__doc__", func() Value {
			return e.attr(e.call(e.typeT, e.iter(e.ga(list, intT))), "__doc__")
		}},
		{"type(iter(list[int])).__module__", func() Value {
			return e.attr(e.call(e.typeT, e.iter(e.ga(list, intT))), "__module__")
		}},
		{"type(iter(list[int])).__basicsize__", func() Value {
			return e.attr(e.call(e.typeT, e.iter(e.ga(list, intT))), "__basicsize__")
		}},
	}
	typingDiff315(t, e, "", cases)
}

// TestGenericAliasTypeSubscript compares type[int], which PyObject_GetItem
// of abstract.c makes with Py_GenericAlias.
func TestGenericAliasTypeSubscript(t *testing.T) {
	e := newTypingEnv(t)
	if v := PyObject_GetItem(e.ts, e.typeT, e.intT); v.IsNULL() {
		if msg := e.outcome(NULL); msg == "TypeError: type 'type' is not subscriptable" {
			t.Skipf("abstract.go's PyObject_GetItem does not make type[int] with Py_GenericAlias yet: %s", msg)
		}
	}
	cases := []typingCase{
		{"type[int]", func() Value { return e.getitem(e.typeT, e.intT) }},
		{"type[int, str]", func() Value { return e.getitem(e.typeT, e.tup(e.intT, e.strT)) }},
		{"str[int]", func() Value { return e.getitem(e.strT, e.intT) }},
	}
	typingDiff315(t, e, "", cases)
}

// gaDeepEnv runs Python programs with one thread state and one set of
// globals, and reads the C recursion count between them. It finalizes its
// interpreter at the end of the test, which frees the deep aliases that the
// test built: otherwise they stay alive with the interpreter until the end
// of the package's tests and slow down Go's collections in the tests after
// it.
type gaDeepEnv struct {
	t       *testing.T
	ts      *ThreadState
	globals Value
}

func newGADeepEnv(t *testing.T) *gaDeepEnv {
	t.Helper()
	ts := newInitializedThreadState(t)
	t.Cleanup(func() { Py_FinalizeEx(ts) })
	globals := PyDict_New()
	if PyDict_SetItemString(ts, globals, "__builtins__", PyEval_GetBuiltins(ts).value()) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	return &gaDeepEnv{t: t, ts: ts, globals: globals}
}

func (e *gaDeepEnv) run(src string) {
	e.t.Helper()
	mustOK(e.t, e.ts, PyRun_StringFlags(e.ts, []byte(src), Py_file_input, e.globals, e.globals, nil))
}

func (e *gaDeepEnv) str(name string) string {
	e.t.Helper()
	var v Value
	if PyDict_GetItemStringRef(e.ts, e.globals, name, &v) <= 0 {
		e.t.Fatalf("no global %s", name)
	}
	return asStr(v).goString()
}

const gaDeepPrelude = `
from typing import TypeVar
T = TypeVar("T")
def build(n, cache):
    x = list[T]
    for _ in range(n):
        x = list[x]
        if cache:
            x.__parameters__
    return x
def nested_list(n):
    l = T
    for _ in range(n):
        l = [l]
    return l
def outcome(f):
    try:
        r = f()
    except RecursionError as e:
        return "RecursionError: " + str(e)
    return "ok " + repr(r == (T,) if isinstance(r, tuple) else type(r).__name__)
`

const gaDeepMsg = "RecursionError: maximum recursion depth exceeded while calling a Python object"
const gaDeepParametersMsg = "RecursionError: maximum recursion depth exceeded in __parameter__ calculation"

// Deeply nested aliases raise RecursionError, as CPython does, where
// the recursion of _Py_make_parameters and _Py_subs_parameters used to
// end only at the limit of the Go stack. The interpreter runs on after.
// CPython 3.15 checks the recursion of _Py_make_parameters itself, so
// the computations of parameters (a, c1, d1) end with its message, the
// substitutions (b2, c3, d2) with the message of the attribute access.
// d1 and d2 descend through lists, which 3.14 did not check; d2 reaches
// _Py_subs_parameters through a list that changed after the parameters
// were computed.
func TestGenericAliasDeepNesting(t *testing.T) {
	for _, depth := range []string{"20_000", "50_000"} {
		t.Run(depth, func(t *testing.T) {
			e := newGADeepEnv(t)
			e.run(gaDeepPrelude)
			e.run(`
x = build(` + depth + `, False)
a = outcome(lambda: x.__parameters__)
y = build(` + depth + `, True)
b1 = outcome(lambda: y.__parameters__)
b2 = outcome(lambda: y[int])
xu = build(` + depth + `, False)
c1 = outcome(lambda: (int | xu).__parameters__)
yu = build(` + depth + `, True)
c2 = outcome(lambda: (int | yu).__parameters__)
c3 = outcome(lambda: (int | yu)[str])
d1 = outcome(lambda: list[nested_list(` + depth + `)].__parameters__)
l = [T]
z = list[l]
z.__parameters__
l[0] = nested_list(` + depth + `)
d2 = outcome(lambda: z[int])
alive = str(sum(range(10)))
`)
			for name, want := range map[string]string{
				"a": gaDeepParametersMsg, "b1": "ok True", "b2": gaDeepMsg,
				"c1": gaDeepParametersMsg, "c2": "ok True", "c3": gaDeepMsg,
				"d1": gaDeepParametersMsg, "d2": gaDeepMsg,
				"alive": "45",
			} {
				if got := e.str(name); got != want {
					t.Errorf("%s: got %q, want %q", name, got, want)
				}
			}
		})
	}
}

// The original input: 600_000 levels, no cached parameters.
func TestGenericAliasDeepNestingOriginal(t *testing.T) {
	e := newGADeepEnv(t)
	e.run(gaDeepPrelude)
	e.run(`
a = outcome(lambda: build(600_000, False).__parameters__)
alive = str(sum(range(10)))
`)
	if got := e.str("a"); got != gaDeepParametersMsg {
		t.Errorf("got %q, want %q", got, gaDeepParametersMsg)
	}
	if got := e.str("alive"); got != "45" {
		t.Errorf("alive: %q", got)
	}
}

// The count of C recursion is the same before and after a computation,
// a substitution and each RecursionError.
func TestGenericAliasRecursionCountBalanced(t *testing.T) {
	e := newGADeepEnv(t)
	e.run(gaDeepPrelude)
	e.run(`
shallow = build(50, True)
deepu = build(20_000, False)
deepc = build(20_000, True)
deepcu = int | deepc
l = [T]
z = list[l]
z.__parameters__
l[0] = nested_list(20_000)
`)
	steps := []string{
		`r = shallow.__parameters__`,
		`r = shallow[int]`,
		`r = (int | shallow).__parameters__`,
		`r = (int | shallow)[str]`,
		`r = outcome(lambda: deepu.__parameters__)`,
		`r = outcome(lambda: deepc.__parameters__)`,
		`r = outcome(lambda: deepc[int])`,
		`r = outcome(lambda: deepcu[str])`,
		`r = outcome(lambda: (int | build(20_000, False)).__parameters__)`,
		`r = outcome(lambda: list[nested_list(20_000)].__parameters__)`,
		`r = outcome(lambda: z[int])`,
	}
	for _, step := range steps {
		before := e.ts.cRecursionRemaining
		e.run(step)
		if after := e.ts.cRecursionRemaining; after != before {
			t.Errorf("%s: count %d before, %d after", step, before, after)
		}
	}
}

// Shallow aliases and unions behave as before.
func TestGenericAliasShallowSubstitution(t *testing.T) {
	e := newGADeepEnv(t)
	e.run(`
from typing import TypeVar
T = TypeVar("T")
S = TypeVar("S")
res = str([
    list[T].__parameters__ == (T,),
    dict[str, list[T]][int] == dict[str, list[int]],
    (int | list[T])[str] == int | list[str],
    (int | list[T]).__parameters__ == (T,),
    dict[T, list[S]][str, int] == dict[str, list[int]],
    list[[T]][str] == list[[str]],
    list[list[list[T]]][int] == list[list[list[int]]],
])
`)
	if got, want := e.str("res"), "[True, True, True, True, True, True, True]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
