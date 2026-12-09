package vm

import "testing"

// namespaceSrc defines, for CPython, the values TestSimpleNamespace makes.
const namespaceSrc = `def rec():
    ns = NS()
    ns.self = ns
    return ns
Sub = type('Sub', (NS,), {'__module__': 'm'})
def _new1(cls, *args, **kwargs): return 1
Bad = type('Bad', (NS,), {'__module__': 'm', '__new__': _new1})
def setdel(ns):
    ns.b = 2
    del ns.a
    return ns
`

func TestSimpleNamespace(t *testing.T) {
	e := newTypingEnv(t)
	NS := e.NS
	one, two := MakeInt(1), MakeInt(2)
	a, b := e.str("a"), e.str("b")
	ns := func(args []Value, kw ...any) Value { return e.callKw(NS, args, kw...) }
	Sub := e.class("Sub", []Value{NS}, "__module__", e.str("m"))
	new1 := e.builtin(METH_VARARGS|METH_KEYWORDS, methVarargsKw(
		func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value { return MakeInt(1) }))
	Bad := e.class("Bad", []Value{NS}, "__module__", e.str("m"), "__new__", new1)
	cases := []typingCase{
		// namespace_new, namespace_init and namespace_repr
		{"NS()", func() Value { return ns(nil) }},
		{"NS(a=1, b='x')", func() Value { return ns(nil, "a", one, "b", e.str("x")) }},
		{"NS(b=1, a=2)", func() Value { return ns(nil, "b", one, "a", two) }},
		{"NS({'a': 1}, b=2)", func() Value { return ns([]Value{e.dict(a, one)}, "b", two) }},
		{"NS([('a', 1), ('b', 2)])", func() Value { return ns([]Value{e.lst(e.tup(a, one), e.tup(b, two))}) }},
		{"NS({'a': 1}, a=2)", func() Value { return ns([]Value{e.dict(a, one)}, "a", two) }},
		{"NS({1: 2})", func() Value { return ns([]Value{e.dict(one, two)}) }},
		{"NS(1, 2)", func() Value { return ns([]Value{one, two}) }},
		{"NS(3)", func() Value { return ns([]Value{MakeInt(3)}) }},
		{"NS([(1, 2)])", func() Value { return ns([]Value{e.lst(e.tup(one, two))}) }},
		{"(lambda ns: (NS.__init__(ns, b=2), ns)[1])(NS(a=1))", func() Value {
			o := ns(nil, "a", one)
			if e.callKw(e.attr(NS, "__init__"), []Value{o}, "b", two).IsNULL() {
				return NULL
			}
			return o
		}},
		{"NS(a=E())", func() Value { return ns(nil, "a", e.call(e.E)) }},
		{"NS(**{'': 1, 'a b': 2, 'c': 3})", func() Value { return ns(nil, "", one, "a b", two, "c", MakeInt(3)) }},
		{"NS(a=NS(b=1))", func() Value { return ns(nil, "a", ns(nil, "b", one)) }},
		{"rec()", func() Value {
			o := ns(nil)
			if o.IsNULL() || PyObject_SetAttrString(e.ts, o, "self", o) < 0 {
				return NULL
			}
			return o
		}},
		// namespace_richcompare
		{"NS(a=1) == NS(a=1)", func() Value { return e.cmp(ns(nil, "a", one), ns(nil, "a", one), Py_EQ) }},
		{"NS(a=1) == NS(a=2)", func() Value { return e.cmp(ns(nil, "a", one), ns(nil, "a", two), Py_EQ) }},
		{"NS(a=1) != NS(a=1)", func() Value { return e.cmp(ns(nil, "a", one), ns(nil, "a", one), Py_NE) }},
		{"NS(a=1) == {'a': 1}", func() Value { return e.cmp(ns(nil, "a", one), e.dict(a, one), Py_EQ) }},
		{"NS(a=[1]) == NS(a=[1])", func() Value {
			return e.cmp(ns(nil, "a", e.lst(one)), ns(nil, "a", e.lst(one)), Py_EQ)
		}},
		{"NS() < NS()", func() Value { return e.cmp(ns(nil), ns(nil), Py_LT) }},
		{"hash(NS())", func() Value { return e.hash(ns(nil)) }},
		// methods and members
		{"NS(a=1).__reduce__()", func() Value { return e.method(ns(nil, "a", one), "__reduce__") }},
		{"NS(a=1).__replace__(b=2)", func() Value {
			return e.callKw(e.attr(ns(nil, "a", one), "__replace__"), nil, "b", two)
		}},
		{"NS(a=1).__replace__(a=3)", func() Value {
			return e.callKw(e.attr(ns(nil, "a", one), "__replace__"), nil, "a", MakeInt(3))
		}},
		{"NS(a=1).__replace__(1)", func() Value { return e.method(ns(nil, "a", one), "__replace__", one) }},
		{"NS(a=1).__replace__()", func() Value { return e.method(ns(nil, "a", one), "__replace__") }},
		{"NS(a=1).__dict__", func() Value { return e.attr(ns(nil, "a", one), "__dict__") }},
		{"vars(NS(a=1))", func() Value { return e.call(e.b("vars"), ns(nil, "a", one)) }},
		{"NS(a=1).a", func() Value { return e.attr(ns(nil, "a", one), "a") }},
		{"NS().a", func() Value { return e.attr(ns(nil), "a") }},
		{"setattr(NS(), '__dict__', {})", func() Value { return e.call(e.b("setattr"), ns(nil), e.str("__dict__"), e.dict()) }},
		{"setdel(NS(a=1))", func() Value {
			o := ns(nil, "a", one)
			if o.IsNULL() || PyObject_SetAttrString(e.ts, o, "b", two) < 0 || PyObject_DelAttr(e.ts, o, a) < 0 {
				return NULL
			}
			return o
		}},
		// subclasses
		{"Sub(a=1)", func() Value { return e.callKw(Sub, nil, "a", one) }},
		{"Sub(a=1) == NS(a=1)", func() Value { return e.cmp(e.callKw(Sub, nil, "a", one), ns(nil, "a", one), Py_EQ) }},
		{"Sub(1, 2)", func() Value { return e.call(Sub, one, two) }},
		{"Sub(a=1).__replace__(b=2)", func() Value {
			return e.callKw(e.attr(e.callKw(Sub, nil, "a", one), "__replace__"), nil, "b", two)
		}},
		{"Sub(a=1).__reduce__()", func() Value { return e.method(e.callKw(Sub, nil, "a", one), "__reduce__") }},
		{"NS.__new__(Bad).__replace__()", func() Value { return e.method(e.method(NS, "__new__", Bad), "__replace__") }},
		// _PyNamespace_New
		{"NS(name='orochi', cache_tag=None)", func() Value {
			return _PyNamespace_New(e.ts, e.dict(e.str("name"), e.str("orochi"), e.str("cache_tag"), Py_None))
		}},
		{"NS()", func() Value { return _PyNamespace_New(e.ts, NULL) }},
		// the type
		{"NS.__doc__", func() Value { return e.attr(NS, "__doc__") }},
		{"NS.__text_signature__", func() Value { return e.attr(NS, "__text_signature__") }},
		{"NS.__module__", func() Value { return e.attr(NS, "__module__") }},
		{"NS.__name__", func() Value { return e.attr(NS, "__name__") }},
		{"NS.__basicsize__", func() Value { return e.attr(NS, "__basicsize__") }},
		{"NS.__dictoffset__", func() Value { return e.attr(NS, "__dictoffset__") }},
		{"NS.__weakrefoffset__", func() Value { return e.attr(NS, "__weakrefoffset__") }},
		{"NS.__replace__.__doc__", func() Value { return e.attr(e.attr(NS, "__replace__"), "__doc__") }},
		{"NS.__replace__.__text_signature__", func() Value {
			return e.attr(e.attr(NS, "__replace__"), "__text_signature__")
		}},
		{"NS.__reduce__.__doc__", func() Value { return e.attr(e.attr(NS, "__reduce__"), "__doc__") }},
		{"NS.__dict__['__dict__']", func() Value { return e.getitem(e.attr(NS, "__dict__"), e.str("__dict__")) }},
	}
	typingDiff(t, e, namespaceSrc, cases)
}
