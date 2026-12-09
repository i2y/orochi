package vm

import "testing"

func TestUnion(t *testing.T) {
	e := newTypingEnv(t)
	list, tuple, dict, intT, strT, floatT := e.listT, e.tupleT, e.dictT, e.intT, e.strT, e.floatT
	T, S := e.T, e.S
	is := func() Value { return e.or_(intT, strT) }                 // int | str
	unh := func() Value { return e.or_(intT, e.ga(list, e.lst())) } // int | list[[]]
	cases := []typingCase{
		// _Py_union_type_or, union_nb_or and repr
		{"int | str", is},
		{"int | None", func() Value { return e.or_(intT, Py_None) }},
		{"None | int", func() Value { return e.or_(Py_None, intT) }},
		{"int | int", func() Value { return e.or_(intT, intT) }},
		{"int | str | int", func() Value { return e.or_(is(), intT) }},
		{"int | (str | float)", func() Value { return e.or_(intT, e.or_(strT, floatT)) }},
		{"int | list[int]", func() Value { return e.or_(intT, e.ga(list, intT)) }},
		{"list[int] | int", func() Value { return e.or_(e.ga(list, intT), intT) }},
		{"int | str | None", func() Value { return e.or_(is(), Py_None) }},
		{"int | type(None)", func() Value { return e.or_(intT, e.noneT) }},
		{"int | T", func() Value { return e.or_(intT, T) }},
		// members, getsets and getattro
		{"(int | str).__args__", func() Value { return e.attr(is(), "__args__") }},
		{"(int | None).__args__", func() Value { return e.attr(e.or_(intT, Py_None), "__args__") }},
		{"(int | str).__origin__", func() Value { return e.attr(is(), "__origin__") }},
		{"(int | str).__name__", func() Value { return e.attr(is(), "__name__") }},
		{"(int | str).__qualname__", func() Value { return e.attr(is(), "__qualname__") }},
		{"(int | str).__module__", func() Value { return e.attr(is(), "__module__") }},
		{"(int | str).__parameters__", func() Value { return e.attr(is(), "__parameters__") }},
		{"(int | str).__class__", func() Value { return e.attr(is(), "__class__") }},
		{"(int | str).__bases__", func() Value { return e.attr(is(), "__bases__") }},
		{"GA(tuple, (list[T] | dict[S, T]).__parameters__)", func() Value {
			return e.ga(tuple, e.attr(e.or_(e.ga(list, T), e.ga(dict, S, T)), "__parameters__"))
		}},
		// union_getitem
		{"(list[T] | int)[str]", func() Value { return e.getitem(e.or_(e.ga(list, T), intT), strT) }},
		{"(list[T] | dict[T, S])[int, str]", func() Value {
			return e.getitem(e.or_(e.ga(list, T), e.ga(dict, T, S)), e.tup(intT, strT))
		}},
		{"(list[T] | list[S])[int, int]", func() Value {
			return e.getitem(e.or_(e.ga(list, T), e.ga(list, S)), e.tup(intT, intT))
		}},
		{"(int | str)[int]", func() Value { return e.getitem(is(), intT) }},
		{"(list[T] | int)[int, str]", func() Value {
			return e.getitem(e.or_(e.ga(list, T), intT), e.tup(intT, strT))
		}},
		// richcompare and hash
		{"(int | str) == (str | int)", func() Value { return e.cmp(is(), e.or_(strT, intT), Py_EQ) }},
		{"(int | str) == (int | float)", func() Value { return e.cmp(is(), e.or_(intT, floatT), Py_EQ) }},
		{"(int | str) != (str | int)", func() Value { return e.cmp(is(), e.or_(strT, intT), Py_NE) }},
		{"(int | str) == int", func() Value { return e.cmp(is(), intT, Py_EQ) }},
		{"(int | str) < (int | str)", func() Value { return e.cmp(is(), is(), Py_LT) }},
		{"hash(int | str) == hash(str | int)", func() Value { return e.hashEq(is(), e.or_(strT, intT)) }},
		{"hash(int | str) == hash(frozenset({int, str}))", func() Value {
			return e.hashEq(is(), PyFrozenSet_New(e.ts, e.tup(intT, strT)))
		}},
		{"hash(int | list[int]) == hash(frozenset({int, list[int]}))", func() Value {
			return e.hashEq(e.or_(intT, e.ga(list, intT)), PyFrozenSet_New(e.ts, e.tup(intT, e.ga(list, intT))))
		}},
		{"int | list[[]]", unh},
		{"hash(int | list[[]])", func() Value { return e.hash(unh()) }},
		{"(int | list[[]]) == (list[[]] | int)", func() Value {
			return e.cmp(unh(), e.or_(e.ga(list, e.lst()), intT), Py_EQ)
		}},
		{"(int | list[[]]) == (int | list[[1]])", func() Value {
			return e.cmp(unh(), e.or_(intT, e.ga(list, e.lst(MakeInt(1)))), Py_EQ)
		}},
		{"(int | str | list[[]]) == (int | str)", func() Value {
			return e.cmp(e.or_(is(), e.ga(list, e.lst())), is(), Py_EQ)
		}},
		{"list[[]] | list[[]]", func() Value { return e.or_(e.ga(list, e.lst()), e.ga(list, e.lst())) }},
		// methods
		{"(int | str).__mro_entries__(())", func() Value { return e.method(is(), "__mro_entries__", e.tup()) }},
		{"Union[int, str]", func() Value { return e.getitem(e.Union, e.tup(intT, strT)) }},
		{"Union[int]", func() Value { return e.getitem(e.Union, intT) }},
		{"Union[()]", func() Value { return e.getitem(e.Union, e.tup()) }},
		{"Union[int, None]", func() Value { return e.getitem(e.Union, e.tup(intT, Py_None)) }},
		{"Union[None]", func() Value { return e.getitem(e.Union, Py_None) }},
		{"Union[int, int]", func() Value { return e.getitem(e.Union, e.tup(intT, intT)) }},
		{"Union[int | str, float]", func() Value { return e.getitem(e.Union, e.tup(is(), floatT)) }},
		{"Union[list[[]], list[[]]]", func() Value {
			return e.getitem(e.Union, e.tup(e.ga(list, e.lst()), e.ga(list, e.lst())))
		}},
		{"Union()", func() Value { return e.call(e.Union) }},
		// the type
		{"Union.__doc__", func() Value { return e.attr(e.Union, "__doc__") }},
		{"Union.__module__", func() Value { return e.attr(e.Union, "__module__") }},
		{"Union.__name__", func() Value { return e.attr(e.Union, "__name__") }},
		{"Union.__qualname__", func() Value { return e.attr(e.Union, "__qualname__") }},
		{"Union.__basicsize__", func() Value { return e.attr(e.Union, "__basicsize__") }},
		{"Union.__weakrefoffset__", func() Value { return e.attr(e.Union, "__weakrefoffset__") }},
		{"Union.__class_getitem__.__doc__", func() Value {
			return e.attr(e.attr(e.Union, "__class_getitem__"), "__doc__")
		}},
		{"Union.__parameters__.__doc__", func() Value { return e.attr(e.attr(e.Union, "__parameters__"), "__doc__") }},
		{"Union.__origin__", func() Value { return e.attr(e.Union, "__origin__") }},
		{"Union.__args__", func() Value { return e.attr(e.Union, "__args__") }},
	}
	typingDiff(t, e, "", cases)
}

// TestUnionTypeOr compares the | of types, type_or of typeobject.c, which
// is _Py_union_type_or.
func TestUnionTypeOr(t *testing.T) {
	e := newTypingEnv(t)
	if v := PyNumber_Or(e.ts, e.intT, e.strT); v.IsNULL() {
		if msg := e.outcome(NULL); msg == "TypeError: unsupported operand type(s) for |: 'type' and 'type'" {
			t.Skipf("typeobject.go's PyType_Type has no nb_or (type_or) yet: %s", msg)
		}
	}
	or := func(a, b Value) Value {
		if anyNULL(a, b) {
			return NULL
		}
		return PyNumber_Or(e.ts, a, b)
	}
	cases := []typingCase{
		{"int | str", func() Value { return or(e.intT, e.strT) }},
		{"None | int", func() Value { return or(Py_None, e.intT) }},
		{"int | None", func() Value { return or(e.intT, Py_None) }},
		{"int | 3", func() Value { return or(e.intT, MakeInt(3)) }},
		{"int | list[int]", func() Value { return or(e.intT, e.ga(e.listT, e.intT)) }},
		{"int | (str | float)", func() Value { return or(e.intT, or(e.strT, e.floatT)) }},
	}
	typingDiff(t, e, "", cases)
}

// TestUnionInstanceCheck compares isinstance() and issubclass() with
// unions, which object_recursive_isinstance and object_issubclass of
// abstract.c take apart with _PyUnion_Check and _Py_union_args.
func TestUnionInstanceCheck(t *testing.T) {
	e := newTypingEnv(t)
	is := func() Value { return e.or_(e.intT, e.strT) } // int | str
	if PyObject_IsInstance(e.ts, MakeInt(1), is()) < 0 {
		if msg := e.outcome(NULL); msg == "TypeError: isinstance() arg 2 must be a type, a tuple of types, or a union" {
			t.Skipf("abstract.go's isinstance() does not take unions apart (_PyUnion_Check, _Py_union_args) yet: %s", msg)
		}
	}
	isinstance := func(o, cls Value) Value { return e.call(e.b("isinstance"), o, cls) }
	issubclass := func(c, cls Value) Value { return e.call(e.b("issubclass"), c, cls) }
	il := func() Value { return e.or_(e.intT, e.ga(e.listT, e.intT)) } // int | list[int]
	cases := []typingCase{
		{"isinstance(1, int | str)", func() Value { return isinstance(MakeInt(1), is()) }},
		{"isinstance(1.5, int | str)", func() Value { return isinstance(MakeFloat(1.5), is()) }},
		{"isinstance(None, int | None)", func() Value { return isinstance(Py_None, e.or_(e.intT, Py_None)) }},
		{"isinstance(1, int | list[int])", func() Value { return isinstance(MakeInt(1), il()) }},
		{"isinstance([], int | list[int])", func() Value { return isinstance(e.lst(), il()) }},
		{"isinstance(1, (float, int | str))", func() Value { return isinstance(MakeInt(1), e.tup(e.floatT, is())) }},
		{"issubclass(bool, int | str)", func() Value { return issubclass(e.boolT, is()) }},
		{"issubclass(float, int | str)", func() Value { return issubclass(e.floatT, is()) }},
		{"issubclass(1, int | str)", func() Value { return issubclass(MakeInt(1), is()) }},
		{"issubclass(list, int | list[int])", func() Value { return issubclass(e.listT, il()) }},
		{"issubclass(bool, int | list[int])", func() Value { return issubclass(e.boolT, il()) }},
	}
	typingDiff(t, e, "", cases)
}
