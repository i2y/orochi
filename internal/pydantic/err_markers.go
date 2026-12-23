// PydanticUndefined, ArgsKwargs and Some. Translates src/argument_markers.rs
// and the class Some of src/validators/mod.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

/* ----- PydanticUndefinedType */

func init() {
	sig := signature{function: "PydanticUndefinedType.__new__"}
	deepcopy := signature{
		function:       "PydanticUndefinedType.__deepcopy__",
		positional:     []string{"_memo"},
		positionalOnly: 1,
		required:       1,
	}
	undefined := func(ts *TS, _ Value) Value { return stateOf(ts).undefined }
	text := func(*TS, Value) Value { return vm.PyUnicode_FromString("PydanticUndefined") }
	registerClass(classPydanticUndefinedType, &classSpec{
		name:          "PydanticUndefinedType",
		textSignature: "()",
		slots: func(t *vm.TypeObject) {
			// moduleExec makes the only instance.
			t.TpNew = func(ts *TS, _ *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
				if sig.parseTuple(ts, args, kwds, nil) {
					setError(ts, vm.PyExc_NotImplementedError, "Creating instances of \"UndefinedType\" is not supported")
				}
				return vm.NULL
			}
			t.TpRepr = text
			newDef := noargs("new", undefined)
			newDef.MlFlags |= vm.METH_STATIC
			newDef.MlDoc = "new()\n--\n\n"
			t.TpMethods = []vm.PyMethodDef{
				newDef,
				noargs("__copy__", undefined),
				{MlName: "__deepcopy__", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
					MlMeth: vm.MethFastcallKw(func(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
						var a [1]Value
						if !deepcopy.parse(ts, args, kwnames, a[:]) {
							return vm.NULL
						}
						return undefined(ts, self)
					}),
					MlDoc: "__deepcopy__($self, _memo, /)\n--\n\n"},
				noargs("__reduce__", text),
			}
		},
	})
}

/* ----- ArgsKwargs */

// argsKwargsObject is ArgsKwargs: the arguments of a call.
type argsKwargsObject struct {
	vm.Object
	args   Value // a tuple
	kwargs Value // a dict that had items, or NULL
}

var argsKwargsNew = signature{
	function:   "ArgsKwargs.__new__",
	positional: []string{"args", "kwargs"},
	required:   1,
}

func init() {
	registerClass(classArgsKwargs, &classSpec{
		name:          "ArgsKwargs",
		basicsize:     32,
		layout:        vm.LayoutOf[argsKwargsObject](0),
		textSignature: "(args, kwargs=None)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = func(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
				var a [2]Value
				if !argsKwargsNew.parseTuple(ts, args, kwds, a[:]) {
					return vm.NULL
				}
				if !vm.PyTuple_Check(a[0]) {
					notInstance(ts, a[0], "tuple")
					argumentError(ts, "args")
					return vm.NULL
				}
				kwargs, ok := argOptDict(ts, a[1], "kwargs")
				if !ok {
					return vm.NULL
				}
				return newArgsKwargs(ts, a[0], kwargs)
			}
			t.TpRepr = func(ts *TS, self Value) Value {
				a := vm.ObjectOf[argsKwargsObject](self)
				text := "ArgsKwargs(" + safeRepr(ts, a.args)
				if !a.kwargs.IsNULL() {
					text += ", " + safeRepr(ts, a.kwargs)
				}
				return vm.PyUnicode_FromString(text + ")")
			}
			t.TpRichcompare = compareArgsKwargs
			t.TpHash = vm.PyObject_HashNotImplemented
			t.TpMembers = []vm.PyMemberDef{{
				Name:     "args",
				Get:      func(_ *TS, self Value) Value { return vm.ObjectOf[argsKwargsObject](self).args },
				ReadOnly: true,
			}}
			t.TpGetset = []vm.PyGetSetDef{
				getter("kwargs", func(a *argsKwargsObject) Value { return orNone(a.kwargs) }),
			}
		},
	})
}

// newArgsKwargs returns an ArgsKwargs of a tuple and a dict or NULL, or NULL
// with an exception set.
func newArgsKwargs(ts *TS, args, kwargs Value) Value {
	self := vm.PyType_GenericAlloc(ts, class(ts, classArgsKwargs), 0)
	if self.IsNULL() {
		return vm.NULL
	}
	a := vm.ObjectOf[argsKwargsObject](self)
	a.args = args
	if !kwargs.IsNULL() && vm.PyDict_Size(ts, kwargs) != 0 {
		a.kwargs = kwargs
	}
	return self
}

func compareArgsKwargs(ts *TS, self, other Value, op int) Value {
	var equal int
	switch {
	case op == vm.Py_NE:
		// PyO3 makes a != b of a == b, with what the class of b says.
		if equal = isEqual(ts, self, other); equal >= 0 {
			equal = 1 - equal
		}
	case op != vm.Py_EQ || !isInstanceOf(ts, other, classArgsKwargs):
		return vm.Py_NotImplemented
	default:
		a, b := vm.ObjectOf[argsKwargsObject](self), vm.ObjectOf[argsKwargsObject](other)
		if equal = isEqual(ts, a.args, b.args); equal > 0 {
			switch {
			case !a.kwargs.IsNULL() && !b.kwargs.IsNULL():
				equal = isEqual(ts, a.kwargs, b.kwargs)
			case a.kwargs.IsNULL() != b.kwargs.IsNULL():
				equal = 0
			}
		}
	}
	if equal < 0 {
		return vm.NULL
	}
	return vm.PyBool_FromLong(equal != 0)
}

// isEqual is PyO3's eq: 1 or 0 for the truth of a == b, or -1 with an
// exception set. An object need not be equal to itself.
func isEqual(ts *TS, a, b Value) int {
	r := vm.PyObject_RichCompare(ts, a, b, vm.Py_EQ)
	if r.IsNULL() {
		return -1
	}
	return vm.PyObject_IsTrue(ts, r)
}

/* ----- Some */

// someObject is Some: a default value that is there, which can be None.
type someObject struct {
	vm.Object
	value Value
}

var someNew = signature{
	function:   "Some.__new__",
	positional: []string{"value"},
	required:   1,
}

func init() {
	getitem := signature{
		function:       "Some.__class_getitem__",
		positional:     []string{"_item"},
		positionalOnly: 1,
		required:       1,
	}
	registerClass(classSome, &classSpec{
		name:          "Some",
		basicsize:     32,
		layout:        vm.LayoutOf[someObject](0),
		textSignature: "(value)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = func(ts *TS, _ *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
				var a [1]Value
				if !someNew.parseTuple(ts, args, kwds, a[:]) {
					return vm.NULL
				}
				return newSome(ts, a[0])
			}
			t.TpRepr = func(ts *TS, self Value) Value {
				r := vm.PyObject_Repr(ts, vm.ObjectOf[someObject](self).value)
				if r.IsNULL() {
					return vm.NULL
				}
				return vm.PyUnicode_FromString("Some(" + toStringLossy(r) + ")")
			}
			t.TpMethods = []vm.PyMethodDef{
				{MlName: "__class_getitem__", MlFlags: vm.METH_CLASS | vm.METH_FASTCALL | vm.METH_KEYWORDS,
					MlMeth: vm.MethFastcallKw(func(ts *TS, cls Value, args []Value, kwnames *vm.TupleObject) Value {
						var a [1]Value
						if !getitem.parse(ts, args, kwnames, a[:]) {
							return vm.NULL
						}
						return cls
					}),
					MlDoc: "__class_getitem__($cls, _item, /)\n--\n\n"},
			}
			t.TpGetset = []vm.PyGetSetDef{
				getter("value", func(s *someObject) Value { return s.value }),
			}
		},
		ready: func(ts *TS, t *vm.TypeObject) bool {
			return vm.PyObject_SetAttrString(ts, vm.TypeValue(t), "__match_args__",
				vm.PyTuple_Pack(vm.PyUnicode_FromString("value"))) == 0
		},
	})
}

// newSome returns Some(value), or NULL with an exception set.
func newSome(ts *TS, value Value) Value {
	self := vm.PyType_GenericAlloc(ts, class(ts, classSome), 0)
	if !self.IsNULL() {
		vm.ObjectOf[someObject](self).value = value
	}
	return self
}
