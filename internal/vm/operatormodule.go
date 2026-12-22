// Translates Modules/_operator.c of CPython 3.14.6 with
// Modules/clinic/_operator.c.h: the built-in module _operator, which the
// operator module builds on: the functions of Python's operators, call,
// length_hint, _compare_digest, and the types itemgetter, attrgetter and
// methodcaller.
//
// orochi: how this differs from CPython:
//   - The types of the module are static types, shared by all interpreters
//     (registerStaticType), with CPython's names, slots, flags (without
//     Py_TPFLAGS_HEAPTYPE), sizes and docstrings. CPython 3.14 makes them
//     heap types per module object with PyType_FromModuleAndSpec, which
//     orochi does not have yet. So their __flags__ lack Py_TPFLAGS_HEAPTYPE
//     (and have the flags that PyType_Ready gives static types), their
//     __dict__ has neither __module__ nor the __getattribute__ wrapper of
//     their Py_tp_getattro slot (add_operators skips the slots of a static
//     built-in type that equal its base's, as PyObject_GenericGetAttr
//     equals object's), and every _operator module object of every
//     interpreter has the same types. The Go names of the types are those of
//     the fields of the module state that hold them (itemgetter_type,
//     attrgetter_type, methodcaller_type).
//   - The module state (_operator_state) holds the types, which are the
//     same for every module object, so there is one state, the package's
//     (_operator_static_state): every module object holds it
//     (PyModule_SetState), and the state that C finds from a type with
//     _PyType_GetModuleState is that one.
//   - The member __vectorcalloffset__ of the types reads the vectorcall
//     field of the instance as Py_T_PYSSIZET reads the function pointer
//     there (vectorcalloffsetMember, functoolsmodule.go).
//   - Every callable's tp_call is a vectorcall here (call.go). The TpCall
//     of each type calls the vectorcall of the instance when it is set and
//     else the type's tp_call with a tuple and a dict (callTupleDict, C's
//     _PyObject_MakeTpCall), as CPython's call functions do for a type of
//     Py_TPFLAGS_HAVE_VECTORCALL (itemgetter_tp_call, attrgetter_tp_call,
//     methodcaller_tp_call).
//   - PY_VECTORCALL_ARGUMENTS_OFFSET, with which _operator_call and
//     methodcaller_vectorcall let the callee use the slot before the
//     arguments, has no counterpart: the arguments are a slice.
//   - The C static reduce_doc is operator_reduce_doc: setobject.go has a
//     reduce_doc of another text, and the package is one namespace.
//   - Py_BuildValue's tuples are built with PyTuple_Pack.
//   - _tscmp has no volatile variables, which Go does not have: Go's
//     compiler does not fold the comparison loop, which reads every byte.
//   - Reference counting, GC traversal and clearing (itemgetter_clear,
//     itemgetter_traverse, attrgetter_clear, attrgetter_traverse,
//     methodcaller_clear, methodcaller_traverse), the deallocators and the
//     module's traverse, clear and free functions disappear.

package vm

// _operator_state is the state of the _operator module: its types.
type _operator_state struct {
	itemgetter_type   Value
	attrgetter_type   Value
	methodcaller_type Value
}

// _operator_static_state is the state of every _operator module object
// (orochi: see the file's comment). It is not changed after the
// package's initialization, so the interpreters share it.
var _operator_static_state = _operator_state{
	itemgetter_type:   typeValue(&itemgetter_type),
	attrgetter_type:   typeValue(&attrgetter_type),
	methodcaller_type: typeValue(&methodcaller_type),
}

// get_operator_state returns the state of the module.
func get_operator_state(ts *ThreadState, module Value) *_operator_state {
	state, _ := PyModule_GetState(ts, module).(*_operator_state)
	return state
}

/*[clinic input]
module _operator
[clinic start generated code]*/

const operator_doc = "Operator interface.\n" +
	"\n" +
	"This module exports a set of functions implemented in C corresponding\n" +
	"to the intrinsic operators of Python.  For example, operator.add(x, y)\n" +
	"is equivalent to the expression x+y.  The function names are those\n" +
	"used for special methods; variants without leading and trailing\n" +
	"'__' are also provided for convenience."

/*[clinic input]
_operator.truth -> bool

    a: object
    /

Return True if a is true, False otherwise.
[clinic start generated code]*/

func _operator_truth_impl(ts *ThreadState, module, a Value) int {
	return PyObject_IsTrue(ts, a)
}

const _operator_truth__doc__ = "truth($module, a, /)\n" +
	"--\n" +
	"\n" +
	"Return True if a is true, False otherwise."

func _operator_truth(ts *ThreadState, module, a Value) Value {
	_return_value := _operator_truth_impl(ts, module, a)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyBool_FromLong(_return_value != 0)
}

/*[clinic input]
_operator.add

    a: object
    b: object
    /

Same as a + b.
[clinic start generated code]*/

func _operator_add_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_Add(ts, a, b)
}

const _operator_add__doc__ = "add($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a + b."

func _operator_add(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "add", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_add_impl(ts, module, a, b)
}

/*[clinic input]
_operator.sub = _operator.add

Same as a - b.
[clinic start generated code]*/

func _operator_sub_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_Subtract(ts, a, b)
}

const _operator_sub__doc__ = "sub($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a - b."

func _operator_sub(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "sub", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_sub_impl(ts, module, a, b)
}

/*[clinic input]
_operator.mul = _operator.add

Same as a * b.
[clinic start generated code]*/

func _operator_mul_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_Multiply(ts, a, b)
}

const _operator_mul__doc__ = "mul($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a * b."

func _operator_mul(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "mul", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_mul_impl(ts, module, a, b)
}

/*[clinic input]
_operator.matmul = _operator.add

Same as a @ b.
[clinic start generated code]*/

func _operator_matmul_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_MatrixMultiply(ts, a, b)
}

const _operator_matmul__doc__ = "matmul($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a @ b."

func _operator_matmul(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "matmul", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_matmul_impl(ts, module, a, b)
}

/*[clinic input]
_operator.floordiv = _operator.add

Same as a // b.
[clinic start generated code]*/

func _operator_floordiv_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_FloorDivide(ts, a, b)
}

const _operator_floordiv__doc__ = "floordiv($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a // b."

func _operator_floordiv(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "floordiv", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_floordiv_impl(ts, module, a, b)
}

/*[clinic input]
_operator.truediv = _operator.add

Same as a / b.
[clinic start generated code]*/

func _operator_truediv_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_TrueDivide(ts, a, b)
}

const _operator_truediv__doc__ = "truediv($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a / b."

func _operator_truediv(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "truediv", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_truediv_impl(ts, module, a, b)
}

/*[clinic input]
_operator.mod = _operator.add

Same as a % b.
[clinic start generated code]*/

func _operator_mod_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_Remainder(ts, a, b)
}

const _operator_mod__doc__ = "mod($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a % b."

func _operator_mod(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "mod", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_mod_impl(ts, module, a, b)
}

/*[clinic input]
_operator.neg

    a: object
    /

Same as -a.
[clinic start generated code]*/

func _operator_neg(ts *ThreadState, module, a Value) Value {
	return PyNumber_Negative(ts, a)
}

const _operator_neg__doc__ = "neg($module, a, /)\n" +
	"--\n" +
	"\n" +
	"Same as -a."

/*[clinic input]
_operator.pos = _operator.neg

Same as +a.
[clinic start generated code]*/

func _operator_pos(ts *ThreadState, module, a Value) Value {
	return PyNumber_Positive(ts, a)
}

const _operator_pos__doc__ = "pos($module, a, /)\n" +
	"--\n" +
	"\n" +
	"Same as +a."

/*[clinic input]
_operator.abs = _operator.neg

Same as abs(a).
[clinic start generated code]*/

func _operator_abs(ts *ThreadState, module, a Value) Value {
	return PyNumber_Absolute(ts, a)
}

const _operator_abs__doc__ = "abs($module, a, /)\n" +
	"--\n" +
	"\n" +
	"Same as abs(a)."

/*[clinic input]
_operator.inv = _operator.neg

Same as ~a.
[clinic start generated code]*/

func _operator_inv(ts *ThreadState, module, a Value) Value {
	return PyNumber_Invert(ts, a)
}

const _operator_inv__doc__ = "inv($module, a, /)\n" +
	"--\n" +
	"\n" +
	"Same as ~a."

/*[clinic input]
_operator.invert = _operator.neg

Same as ~a.
[clinic start generated code]*/

func _operator_invert(ts *ThreadState, module, a Value) Value {
	return PyNumber_Invert(ts, a)
}

const _operator_invert__doc__ = "invert($module, a, /)\n" +
	"--\n" +
	"\n" +
	"Same as ~a."

/*[clinic input]
_operator.lshift = _operator.add

Same as a << b.
[clinic start generated code]*/

func _operator_lshift_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_Lshift(ts, a, b)
}

const _operator_lshift__doc__ = "lshift($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a << b."

func _operator_lshift(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "lshift", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_lshift_impl(ts, module, a, b)
}

/*[clinic input]
_operator.rshift = _operator.add

Same as a >> b.
[clinic start generated code]*/

func _operator_rshift_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_Rshift(ts, a, b)
}

const _operator_rshift__doc__ = "rshift($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a >> b."

func _operator_rshift(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "rshift", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_rshift_impl(ts, module, a, b)
}

/*[clinic input]
_operator.not_ = _operator.truth

Same as not a.
[clinic start generated code]*/

func _operator_not__impl(ts *ThreadState, module, a Value) int {
	return PyObject_Not(ts, a)
}

const _operator_not___doc__ = "not_($module, a, /)\n" +
	"--\n" +
	"\n" +
	"Same as not a."

func _operator_not_(ts *ThreadState, module, a Value) Value {
	_return_value := _operator_not__impl(ts, module, a)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyBool_FromLong(_return_value != 0)
}

/*[clinic input]
_operator.and_ = _operator.add

Same as a & b.
[clinic start generated code]*/

func _operator_and__impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_And(ts, a, b)
}

const _operator_and___doc__ = "and_($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a & b."

func _operator_and_(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "and_", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_and__impl(ts, module, a, b)
}

/*[clinic input]
_operator.xor = _operator.add

Same as a ^ b.
[clinic start generated code]*/

func _operator_xor_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_Xor(ts, a, b)
}

const _operator_xor__doc__ = "xor($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a ^ b."

func _operator_xor(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "xor", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_xor_impl(ts, module, a, b)
}

/*[clinic input]
_operator.or_ = _operator.add

Same as a | b.
[clinic start generated code]*/

func _operator_or__impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_Or(ts, a, b)
}

const _operator_or___doc__ = "or_($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a | b."

func _operator_or_(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "or_", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_or__impl(ts, module, a, b)
}

/*[clinic input]
_operator.iadd = _operator.add

Same as a += b.
[clinic start generated code]*/

func _operator_iadd_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceAdd(ts, a, b)
}

const _operator_iadd__doc__ = "iadd($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a += b."

func _operator_iadd(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "iadd", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_iadd_impl(ts, module, a, b)
}

/*[clinic input]
_operator.isub = _operator.add

Same as a -= b.
[clinic start generated code]*/

func _operator_isub_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceSubtract(ts, a, b)
}

const _operator_isub__doc__ = "isub($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a -= b."

func _operator_isub(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "isub", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_isub_impl(ts, module, a, b)
}

/*[clinic input]
_operator.imul = _operator.add

Same as a *= b.
[clinic start generated code]*/

func _operator_imul_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceMultiply(ts, a, b)
}

const _operator_imul__doc__ = "imul($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a *= b."

func _operator_imul(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "imul", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_imul_impl(ts, module, a, b)
}

/*[clinic input]
_operator.imatmul = _operator.add

Same as a @= b.
[clinic start generated code]*/

func _operator_imatmul_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceMatrixMultiply(ts, a, b)
}

const _operator_imatmul__doc__ = "imatmul($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a @= b."

func _operator_imatmul(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "imatmul", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_imatmul_impl(ts, module, a, b)
}

/*[clinic input]
_operator.ifloordiv = _operator.add

Same as a //= b.
[clinic start generated code]*/

func _operator_ifloordiv_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceFloorDivide(ts, a, b)
}

const _operator_ifloordiv__doc__ = "ifloordiv($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a //= b."

func _operator_ifloordiv(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "ifloordiv", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_ifloordiv_impl(ts, module, a, b)
}

/*[clinic input]
_operator.itruediv = _operator.add

Same as a /= b.
[clinic start generated code]*/

func _operator_itruediv_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceTrueDivide(ts, a, b)
}

const _operator_itruediv__doc__ = "itruediv($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a /= b."

func _operator_itruediv(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "itruediv", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_itruediv_impl(ts, module, a, b)
}

/*[clinic input]
_operator.imod = _operator.add

Same as a %= b.
[clinic start generated code]*/

func _operator_imod_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceRemainder(ts, a, b)
}

const _operator_imod__doc__ = "imod($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a %= b."

func _operator_imod(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "imod", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_imod_impl(ts, module, a, b)
}

/*[clinic input]
_operator.ilshift = _operator.add

Same as a <<= b.
[clinic start generated code]*/

func _operator_ilshift_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceLshift(ts, a, b)
}

const _operator_ilshift__doc__ = "ilshift($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a <<= b."

func _operator_ilshift(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "ilshift", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_ilshift_impl(ts, module, a, b)
}

/*[clinic input]
_operator.irshift = _operator.add

Same as a >>= b.
[clinic start generated code]*/

func _operator_irshift_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceRshift(ts, a, b)
}

const _operator_irshift__doc__ = "irshift($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a >>= b."

func _operator_irshift(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "irshift", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_irshift_impl(ts, module, a, b)
}

/*[clinic input]
_operator.iand = _operator.add

Same as a &= b.
[clinic start generated code]*/

func _operator_iand_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceAnd(ts, a, b)
}

const _operator_iand__doc__ = "iand($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a &= b."

func _operator_iand(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "iand", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_iand_impl(ts, module, a, b)
}

/*[clinic input]
_operator.ixor = _operator.add

Same as a ^= b.
[clinic start generated code]*/

func _operator_ixor_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceXor(ts, a, b)
}

const _operator_ixor__doc__ = "ixor($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a ^= b."

func _operator_ixor(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "ixor", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_ixor_impl(ts, module, a, b)
}

/*[clinic input]
_operator.ior = _operator.add

Same as a |= b.
[clinic start generated code]*/

func _operator_ior_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlaceOr(ts, a, b)
}

const _operator_ior__doc__ = "ior($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a |= b."

func _operator_ior(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "ior", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_ior_impl(ts, module, a, b)
}

/*[clinic input]
_operator.concat = _operator.add

Same as a + b, for a and b sequences.
[clinic start generated code]*/

func _operator_concat_impl(ts *ThreadState, module, a, b Value) Value {
	return PySequence_Concat(ts, a, b)
}

const _operator_concat__doc__ = "concat($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a + b, for a and b sequences."

func _operator_concat(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "concat", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_concat_impl(ts, module, a, b)
}

/*[clinic input]
_operator.iconcat = _operator.add

Same as a += b, for a and b sequences.
[clinic start generated code]*/

func _operator_iconcat_impl(ts *ThreadState, module, a, b Value) Value {
	return PySequence_InPlaceConcat(ts, a, b)
}

const _operator_iconcat__doc__ = "iconcat($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a += b, for a and b sequences."

func _operator_iconcat(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "iconcat", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_iconcat_impl(ts, module, a, b)
}

/*[clinic input]
_operator.contains -> bool

    a: object
    b: object
    /

Same as b in a (note reversed operands).
[clinic start generated code]*/

func _operator_contains_impl(ts *ThreadState, module, a, b Value) int {
	return PySequence_Contains(ts, a, b)
}

const _operator_contains__doc__ = "contains($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as b in a (note reversed operands)."

func _operator_contains(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "contains", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	_return_value := _operator_contains_impl(ts, module, a, b)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyBool_FromLong(_return_value != 0)
}

/*[clinic input]
_operator.indexOf -> Py_ssize_t

    a: object
    b: object
    /

Return the first index of b in a.
[clinic start generated code]*/

func _operator_indexOf_impl(ts *ThreadState, module, a, b Value) int {
	return PySequence_Index(ts, a, b)
}

const _operator_indexOf__doc__ = "indexOf($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Return the first index of b in a."

func _operator_indexOf(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "indexOf", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	_return_value := _operator_indexOf_impl(ts, module, a, b)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(_return_value)
}

/*[clinic input]
_operator.countOf = _operator.indexOf

Return the number of items in a which are, or which equal, b.
[clinic start generated code]*/

func _operator_countOf_impl(ts *ThreadState, module, a, b Value) int {
	return PySequence_Count(ts, a, b)
}

const _operator_countOf__doc__ = "countOf($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Return the number of items in a which are, or which equal, b."

func _operator_countOf(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "countOf", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	_return_value := _operator_countOf_impl(ts, module, a, b)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(_return_value)
}

/*[clinic input]
_operator.getitem

    a: object
    b: object
    /

Same as a[b].
[clinic start generated code]*/

func _operator_getitem_impl(ts *ThreadState, module, a, b Value) Value {
	return PyObject_GetItem(ts, a, b)
}

const _operator_getitem__doc__ = "getitem($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a[b]."

func _operator_getitem(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "getitem", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_getitem_impl(ts, module, a, b)
}

/*[clinic input]
_operator.setitem

    a: object
    b: object
    c: object
    /

Same as a[b] = c.
[clinic start generated code]*/

func _operator_setitem_impl(ts *ThreadState, module, a, b, c Value) Value {
	if -1 == PyObject_SetItem(ts, a, b, c) {
		return NULL
	}
	return Py_None
}

const _operator_setitem__doc__ = "setitem($module, a, b, c, /)\n" +
	"--\n" +
	"\n" +
	"Same as a[b] = c."

func _operator_setitem(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "setitem", nargs, 3, 3) {
		return NULL
	}
	a := args[0]
	b := args[1]
	c := args[2]
	return _operator_setitem_impl(ts, module, a, b, c)
}

/*[clinic input]
_operator.delitem = _operator.getitem

Same as del a[b].
[clinic start generated code]*/

func _operator_delitem_impl(ts *ThreadState, module, a, b Value) Value {
	if -1 == PyObject_DelItem(ts, a, b) {
		return NULL
	}
	return Py_None
}

const _operator_delitem__doc__ = "delitem($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as del a[b]."

func _operator_delitem(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "delitem", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_delitem_impl(ts, module, a, b)
}

/*[clinic input]
_operator.eq

    a: object
    b: object
    /

Same as a == b.
[clinic start generated code]*/

func _operator_eq_impl(ts *ThreadState, module, a, b Value) Value {
	return PyObject_RichCompare(ts, a, b, Py_EQ)
}

const _operator_eq__doc__ = "eq($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a == b."

func _operator_eq(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "eq", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_eq_impl(ts, module, a, b)
}

/*[clinic input]
_operator.ne = _operator.eq

Same as a != b.
[clinic start generated code]*/

func _operator_ne_impl(ts *ThreadState, module, a, b Value) Value {
	return PyObject_RichCompare(ts, a, b, Py_NE)
}

const _operator_ne__doc__ = "ne($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a != b."

func _operator_ne(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "ne", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_ne_impl(ts, module, a, b)
}

/*[clinic input]
_operator.lt = _operator.eq

Same as a < b.
[clinic start generated code]*/

func _operator_lt_impl(ts *ThreadState, module, a, b Value) Value {
	return PyObject_RichCompare(ts, a, b, Py_LT)
}

const _operator_lt__doc__ = "lt($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a < b."

func _operator_lt(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "lt", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_lt_impl(ts, module, a, b)
}

/*[clinic input]
_operator.le = _operator.eq

Same as a <= b.
[clinic start generated code]*/

func _operator_le_impl(ts *ThreadState, module, a, b Value) Value {
	return PyObject_RichCompare(ts, a, b, Py_LE)
}

const _operator_le__doc__ = "le($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a <= b."

func _operator_le(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "le", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_le_impl(ts, module, a, b)
}

/*[clinic input]
_operator.gt = _operator.eq

Same as a > b.
[clinic start generated code]*/

func _operator_gt_impl(ts *ThreadState, module, a, b Value) Value {
	return PyObject_RichCompare(ts, a, b, Py_GT)
}

const _operator_gt__doc__ = "gt($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a > b."

func _operator_gt(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "gt", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_gt_impl(ts, module, a, b)
}

/*[clinic input]
_operator.ge = _operator.eq

Same as a >= b.
[clinic start generated code]*/

func _operator_ge_impl(ts *ThreadState, module, a, b Value) Value {
	return PyObject_RichCompare(ts, a, b, Py_GE)
}

const _operator_ge__doc__ = "ge($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a >= b."

func _operator_ge(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "ge", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_ge_impl(ts, module, a, b)
}

/*[clinic input]
_operator.pow = _operator.add

Same as a ** b.
[clinic start generated code]*/

func _operator_pow_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_Power(ts, a, b, Py_None)
}

const _operator_pow__doc__ = "pow($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a ** b."

func _operator_pow(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "pow", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_pow_impl(ts, module, a, b)
}

/*[clinic input]
_operator.ipow = _operator.add

Same as a **= b.
[clinic start generated code]*/

func _operator_ipow_impl(ts *ThreadState, module, a, b Value) Value {
	return PyNumber_InPlacePower(ts, a, b, Py_None)
}

const _operator_ipow__doc__ = "ipow($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a **= b."

func _operator_ipow(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "ipow", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_ipow_impl(ts, module, a, b)
}

/*[clinic input]
_operator.index

    a: object
    /

Same as a.__index__()
[clinic start generated code]*/

func _operator_index(ts *ThreadState, module, a Value) Value {
	return PyNumber_Index(ts, a)
}

const _operator_index__doc__ = "index($module, a, /)\n" +
	"--\n" +
	"\n" +
	"Same as a.__index__()"

/*[clinic input]
_operator.is_ = _operator.add

Same as a is b.
[clinic start generated code]*/

func _operator_is__impl(ts *ThreadState, module, a, b Value) Value {
	result := Py_False
	if Is(a, b) { // Py_Is(a, b)
		result = Py_True
	}
	return result
}

const _operator_is___doc__ = "is_($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a is b."

func _operator_is_(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "is_", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_is__impl(ts, module, a, b)
}

/*[clinic input]
_operator.is_not = _operator.add

Same as a is not b.
[clinic start generated code]*/

func _operator_is_not_impl(ts *ThreadState, module, a, b Value) Value {
	var result Value
	result = Py_False
	if !Is(a, b) { // a != b
		result = Py_True
	}
	return result
}

const _operator_is_not__doc__ = "is_not($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Same as a is not b."

func _operator_is_not(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "is_not", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator_is_not_impl(ts, module, a, b)
}

/*[clinic input]
_operator.is_none = _operator.neg

Same as a is None.
[clinic start generated code]*/

func _operator_is_none(ts *ThreadState, module, a Value) Value {
	result := Py_False
	if Is(a, Py_None) { // Py_IsNone(a)
		result = Py_True
	}
	return result
}

const _operator_is_none__doc__ = "is_none($module, a, /)\n" +
	"--\n" +
	"\n" +
	"Same as a is None."

/*[clinic input]
_operator.is_not_none = _operator.neg

Same as a is not None.
[clinic start generated code]*/

func _operator_is_not_none(ts *ThreadState, module, a Value) Value {
	result := Py_True
	if Is(a, Py_None) { // Py_IsNone(a)
		result = Py_False
	}
	return result
}

const _operator_is_not_none__doc__ = "is_not_none($module, a, /)\n" +
	"--\n" +
	"\n" +
	"Same as a is not None."

/* compare_digest **********************************************************/

/*
 * timing safe compare
 *
 * Returns 1 if the strings are equal.
 * In case of len(a) != len(b) the function tries to keep the timing
 * dependent on the length of b. CPU cache locality may still alter timing
 * a bit.
 */
func _tscmp(a, b []byte, len_a, len_b int) int {
	/* The volatile type declarations make sure that the compiler has no
	 * chance to optimize and fold the code in any way that may change
	 * the timing.
	 */
	// orochi: see the file's comment about volatile.
	var length int
	var left []byte
	var right []byte
	var i int
	var result byte

	/* loop count depends on length of b */
	length = len_b
	left = nil
	right = b

	/* don't use else here to keep the amount of CPU instructions constant,
	 * volatile forces re-evaluation
	 *  */
	if len_a == length {
		left = a
		result = 0
	}
	if len_a != length {
		left = b
		result = 1
	}

	for i = 0; i < length; i++ {
		result |= left[i] ^ right[i]
	}

	return b2i(result == 0)
}

/*[clinic input]
_operator.length_hint -> Py_ssize_t

    obj: object
    default: Py_ssize_t = 0
    /

Return an estimate of the number of items in obj.

This is useful for presizing containers when building from an iterable.

If the object supports len(), the result will be exact.
Otherwise, it may over- or under-estimate by an arbitrary amount.
The result will be an integer >= 0.
[clinic start generated code]*/

func _operator_length_hint_impl(ts *ThreadState, module, obj Value, default_value int) int {
	return PyObject_LengthHint(ts, obj, default_value)
}

const _operator_length_hint__doc__ = "length_hint($module, obj, default=0, /)\n" +
	"--\n" +
	"\n" +
	"Return an estimate of the number of items in obj.\n" +
	"\n" +
	"This is useful for presizing containers when building from an iterable.\n" +
	"\n" +
	"If the object supports len(), the result will be exact.\n" +
	"Otherwise, it may over- or under-estimate by an arbitrary amount.\n" +
	"The result will be an integer >= 0."

func _operator_length_hint(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var obj Value
	default_value := 0

	if !_PyArg_CheckPositional(ts, "length_hint", nargs, 1, 2) {
		return NULL
	}
	obj = args[0]
	if nargs >= 2 {
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		default_value = ival
	}
	_return_value := _operator_length_hint_impl(ts, module, obj, default_value)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(_return_value)
}

/* NOTE: Keep in sync with _hashopenssl.c implementation. */

/*[clinic input]
_operator._compare_digest = _operator.eq

Return 'a == b'.

This function uses an approach designed to prevent
timing analysis, making it appropriate for cryptography.

a and b must both be of the same type: either str (ASCII only),
or any bytes-like object.

Note: If a and b are of different lengths, or if an error occurs,
a timing attack could theoretically reveal information about the
types and lengths of a and b--but not their values.
[clinic start generated code]*/

func _operator__compare_digest_impl(ts *ThreadState, module, a, b Value) Value {
	var rc int

	/* ASCII unicode string */
	if PyUnicode_Check(a) && PyUnicode_Check(b) {
		if !PyUnicode_IS_ASCII(asStr(a)) || !PyUnicode_IS_ASCII(asStr(b)) {
			PyErr_SetString(ts, PyExc_TypeError,
				"comparing strings with non-ASCII characters is "+
					"not supported")
			return NULL
		}

		rc = _tscmp(PyUnicode_DATA(asStr(a)),
			PyUnicode_DATA(asStr(b)),
			PyUnicode_GET_LENGTH(asStr(a)),
			PyUnicode_GET_LENGTH(asStr(b)))
	} else {
		/* fallback to buffer interface for bytes, bytearray and other */
		var view_a Py_buffer
		var view_b Py_buffer

		if !PyObject_CheckBuffer(a) && !PyObject_CheckBuffer(b) {
			PyErr_Format(ts, PyExc_TypeError,
				"unsupported operand types(s) or combination of types: "+
					"'%.100s' and '%.100s'",
				Py_TYPE(a).TpName, Py_TYPE(b).TpName)
			return NULL
		}

		if PyObject_GetBuffer(ts, a, &view_a, PyBUF_SIMPLE) == -1 {
			return NULL
		}
		if view_a.Ndim > 1 {
			PyErr_SetString(ts, PyExc_BufferError,
				"Buffer must be single dimension")
			PyBuffer_Release(ts, &view_a)
			return NULL
		}

		if PyObject_GetBuffer(ts, b, &view_b, PyBUF_SIMPLE) == -1 {
			PyBuffer_Release(ts, &view_a)
			return NULL
		}
		if view_b.Ndim > 1 {
			PyErr_SetString(ts, PyExc_BufferError,
				"Buffer must be single dimension")
			PyBuffer_Release(ts, &view_a)
			PyBuffer_Release(ts, &view_b)
			return NULL
		}

		rc = _tscmp(view_a.Buf,
			view_b.Buf,
			view_a.Len,
			view_b.Len)

		PyBuffer_Release(ts, &view_a)
		PyBuffer_Release(ts, &view_b)
	}

	return PyBool_FromLong(rc != 0)
}

const _operator__compare_digest__doc__ = "_compare_digest($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Return 'a == b'.\n" +
	"\n" +
	"This function uses an approach designed to prevent\n" +
	"timing analysis, making it appropriate for cryptography.\n" +
	"\n" +
	"a and b must both be of the same type: either str (ASCII only),\n" +
	"or any bytes-like object.\n" +
	"\n" +
	"Note: If a and b are of different lengths, or if an error occurs,\n" +
	"a timing attack could theoretically reveal information about the\n" +
	"types and lengths of a and b--but not their values."

func _operator__compare_digest(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "_compare_digest", nargs, 2, 2) {
		return NULL
	}
	a := args[0]
	b := args[1]
	return _operator__compare_digest_impl(ts, module, a, b)
}

const _operator_call__doc__ = "call($module, obj, /, *args, **kwargs)\n" +
	"--\n" +
	"\n" +
	"Same as obj(*args, **kwargs)."

// _operator_call is call(obj, /, *args, **kwargs): obj(*args, **kwargs).
func _operator_call(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if !_PyArg_CheckPositional(ts, "call", nargs, 1, maxSsize) {
		return NULL
	}
	// orochi: no PY_VECTORCALL_ARGUMENTS_OFFSET (see the file's
	// comment).
	return PyObject_Vectorcall(ts, args[0], args[1:], kwnames)
}

var (
	_OPERATOR_TRUTH_METHODDEF           = PyMethodDef{MlName: "truth", MlMeth: methO(_operator_truth), MlFlags: METH_O, MlDoc: _operator_truth__doc__}
	_OPERATOR_ADD_METHODDEF             = PyMethodDef{MlName: "add", MlMeth: methFastcall(_operator_add), MlFlags: METH_FASTCALL, MlDoc: _operator_add__doc__}
	_OPERATOR_SUB_METHODDEF             = PyMethodDef{MlName: "sub", MlMeth: methFastcall(_operator_sub), MlFlags: METH_FASTCALL, MlDoc: _operator_sub__doc__}
	_OPERATOR_MUL_METHODDEF             = PyMethodDef{MlName: "mul", MlMeth: methFastcall(_operator_mul), MlFlags: METH_FASTCALL, MlDoc: _operator_mul__doc__}
	_OPERATOR_MATMUL_METHODDEF          = PyMethodDef{MlName: "matmul", MlMeth: methFastcall(_operator_matmul), MlFlags: METH_FASTCALL, MlDoc: _operator_matmul__doc__}
	_OPERATOR_FLOORDIV_METHODDEF        = PyMethodDef{MlName: "floordiv", MlMeth: methFastcall(_operator_floordiv), MlFlags: METH_FASTCALL, MlDoc: _operator_floordiv__doc__}
	_OPERATOR_TRUEDIV_METHODDEF         = PyMethodDef{MlName: "truediv", MlMeth: methFastcall(_operator_truediv), MlFlags: METH_FASTCALL, MlDoc: _operator_truediv__doc__}
	_OPERATOR_MOD_METHODDEF             = PyMethodDef{MlName: "mod", MlMeth: methFastcall(_operator_mod), MlFlags: METH_FASTCALL, MlDoc: _operator_mod__doc__}
	_OPERATOR_NEG_METHODDEF             = PyMethodDef{MlName: "neg", MlMeth: methO(_operator_neg), MlFlags: METH_O, MlDoc: _operator_neg__doc__}
	_OPERATOR_POS_METHODDEF             = PyMethodDef{MlName: "pos", MlMeth: methO(_operator_pos), MlFlags: METH_O, MlDoc: _operator_pos__doc__}
	_OPERATOR_ABS_METHODDEF             = PyMethodDef{MlName: "abs", MlMeth: methO(_operator_abs), MlFlags: METH_O, MlDoc: _operator_abs__doc__}
	_OPERATOR_INV_METHODDEF             = PyMethodDef{MlName: "inv", MlMeth: methO(_operator_inv), MlFlags: METH_O, MlDoc: _operator_inv__doc__}
	_OPERATOR_INVERT_METHODDEF          = PyMethodDef{MlName: "invert", MlMeth: methO(_operator_invert), MlFlags: METH_O, MlDoc: _operator_invert__doc__}
	_OPERATOR_LSHIFT_METHODDEF          = PyMethodDef{MlName: "lshift", MlMeth: methFastcall(_operator_lshift), MlFlags: METH_FASTCALL, MlDoc: _operator_lshift__doc__}
	_OPERATOR_RSHIFT_METHODDEF          = PyMethodDef{MlName: "rshift", MlMeth: methFastcall(_operator_rshift), MlFlags: METH_FASTCALL, MlDoc: _operator_rshift__doc__}
	_OPERATOR_NOT__METHODDEF            = PyMethodDef{MlName: "not_", MlMeth: methO(_operator_not_), MlFlags: METH_O, MlDoc: _operator_not___doc__}
	_OPERATOR_AND__METHODDEF            = PyMethodDef{MlName: "and_", MlMeth: methFastcall(_operator_and_), MlFlags: METH_FASTCALL, MlDoc: _operator_and___doc__}
	_OPERATOR_XOR_METHODDEF             = PyMethodDef{MlName: "xor", MlMeth: methFastcall(_operator_xor), MlFlags: METH_FASTCALL, MlDoc: _operator_xor__doc__}
	_OPERATOR_OR__METHODDEF             = PyMethodDef{MlName: "or_", MlMeth: methFastcall(_operator_or_), MlFlags: METH_FASTCALL, MlDoc: _operator_or___doc__}
	_OPERATOR_IADD_METHODDEF            = PyMethodDef{MlName: "iadd", MlMeth: methFastcall(_operator_iadd), MlFlags: METH_FASTCALL, MlDoc: _operator_iadd__doc__}
	_OPERATOR_ISUB_METHODDEF            = PyMethodDef{MlName: "isub", MlMeth: methFastcall(_operator_isub), MlFlags: METH_FASTCALL, MlDoc: _operator_isub__doc__}
	_OPERATOR_IMUL_METHODDEF            = PyMethodDef{MlName: "imul", MlMeth: methFastcall(_operator_imul), MlFlags: METH_FASTCALL, MlDoc: _operator_imul__doc__}
	_OPERATOR_IMATMUL_METHODDEF         = PyMethodDef{MlName: "imatmul", MlMeth: methFastcall(_operator_imatmul), MlFlags: METH_FASTCALL, MlDoc: _operator_imatmul__doc__}
	_OPERATOR_IFLOORDIV_METHODDEF       = PyMethodDef{MlName: "ifloordiv", MlMeth: methFastcall(_operator_ifloordiv), MlFlags: METH_FASTCALL, MlDoc: _operator_ifloordiv__doc__}
	_OPERATOR_ITRUEDIV_METHODDEF        = PyMethodDef{MlName: "itruediv", MlMeth: methFastcall(_operator_itruediv), MlFlags: METH_FASTCALL, MlDoc: _operator_itruediv__doc__}
	_OPERATOR_IMOD_METHODDEF            = PyMethodDef{MlName: "imod", MlMeth: methFastcall(_operator_imod), MlFlags: METH_FASTCALL, MlDoc: _operator_imod__doc__}
	_OPERATOR_ILSHIFT_METHODDEF         = PyMethodDef{MlName: "ilshift", MlMeth: methFastcall(_operator_ilshift), MlFlags: METH_FASTCALL, MlDoc: _operator_ilshift__doc__}
	_OPERATOR_IRSHIFT_METHODDEF         = PyMethodDef{MlName: "irshift", MlMeth: methFastcall(_operator_irshift), MlFlags: METH_FASTCALL, MlDoc: _operator_irshift__doc__}
	_OPERATOR_IAND_METHODDEF            = PyMethodDef{MlName: "iand", MlMeth: methFastcall(_operator_iand), MlFlags: METH_FASTCALL, MlDoc: _operator_iand__doc__}
	_OPERATOR_IXOR_METHODDEF            = PyMethodDef{MlName: "ixor", MlMeth: methFastcall(_operator_ixor), MlFlags: METH_FASTCALL, MlDoc: _operator_ixor__doc__}
	_OPERATOR_IOR_METHODDEF             = PyMethodDef{MlName: "ior", MlMeth: methFastcall(_operator_ior), MlFlags: METH_FASTCALL, MlDoc: _operator_ior__doc__}
	_OPERATOR_CONCAT_METHODDEF          = PyMethodDef{MlName: "concat", MlMeth: methFastcall(_operator_concat), MlFlags: METH_FASTCALL, MlDoc: _operator_concat__doc__}
	_OPERATOR_ICONCAT_METHODDEF         = PyMethodDef{MlName: "iconcat", MlMeth: methFastcall(_operator_iconcat), MlFlags: METH_FASTCALL, MlDoc: _operator_iconcat__doc__}
	_OPERATOR_CONTAINS_METHODDEF        = PyMethodDef{MlName: "contains", MlMeth: methFastcall(_operator_contains), MlFlags: METH_FASTCALL, MlDoc: _operator_contains__doc__}
	_OPERATOR_INDEXOF_METHODDEF         = PyMethodDef{MlName: "indexOf", MlMeth: methFastcall(_operator_indexOf), MlFlags: METH_FASTCALL, MlDoc: _operator_indexOf__doc__}
	_OPERATOR_COUNTOF_METHODDEF         = PyMethodDef{MlName: "countOf", MlMeth: methFastcall(_operator_countOf), MlFlags: METH_FASTCALL, MlDoc: _operator_countOf__doc__}
	_OPERATOR_GETITEM_METHODDEF         = PyMethodDef{MlName: "getitem", MlMeth: methFastcall(_operator_getitem), MlFlags: METH_FASTCALL, MlDoc: _operator_getitem__doc__}
	_OPERATOR_SETITEM_METHODDEF         = PyMethodDef{MlName: "setitem", MlMeth: methFastcall(_operator_setitem), MlFlags: METH_FASTCALL, MlDoc: _operator_setitem__doc__}
	_OPERATOR_DELITEM_METHODDEF         = PyMethodDef{MlName: "delitem", MlMeth: methFastcall(_operator_delitem), MlFlags: METH_FASTCALL, MlDoc: _operator_delitem__doc__}
	_OPERATOR_EQ_METHODDEF              = PyMethodDef{MlName: "eq", MlMeth: methFastcall(_operator_eq), MlFlags: METH_FASTCALL, MlDoc: _operator_eq__doc__}
	_OPERATOR_NE_METHODDEF              = PyMethodDef{MlName: "ne", MlMeth: methFastcall(_operator_ne), MlFlags: METH_FASTCALL, MlDoc: _operator_ne__doc__}
	_OPERATOR_LT_METHODDEF              = PyMethodDef{MlName: "lt", MlMeth: methFastcall(_operator_lt), MlFlags: METH_FASTCALL, MlDoc: _operator_lt__doc__}
	_OPERATOR_LE_METHODDEF              = PyMethodDef{MlName: "le", MlMeth: methFastcall(_operator_le), MlFlags: METH_FASTCALL, MlDoc: _operator_le__doc__}
	_OPERATOR_GT_METHODDEF              = PyMethodDef{MlName: "gt", MlMeth: methFastcall(_operator_gt), MlFlags: METH_FASTCALL, MlDoc: _operator_gt__doc__}
	_OPERATOR_GE_METHODDEF              = PyMethodDef{MlName: "ge", MlMeth: methFastcall(_operator_ge), MlFlags: METH_FASTCALL, MlDoc: _operator_ge__doc__}
	_OPERATOR_POW_METHODDEF             = PyMethodDef{MlName: "pow", MlMeth: methFastcall(_operator_pow), MlFlags: METH_FASTCALL, MlDoc: _operator_pow__doc__}
	_OPERATOR_IPOW_METHODDEF            = PyMethodDef{MlName: "ipow", MlMeth: methFastcall(_operator_ipow), MlFlags: METH_FASTCALL, MlDoc: _operator_ipow__doc__}
	_OPERATOR_INDEX_METHODDEF           = PyMethodDef{MlName: "index", MlMeth: methO(_operator_index), MlFlags: METH_O, MlDoc: _operator_index__doc__}
	_OPERATOR_IS__METHODDEF             = PyMethodDef{MlName: "is_", MlMeth: methFastcall(_operator_is_), MlFlags: METH_FASTCALL, MlDoc: _operator_is___doc__}
	_OPERATOR_IS_NOT_METHODDEF          = PyMethodDef{MlName: "is_not", MlMeth: methFastcall(_operator_is_not), MlFlags: METH_FASTCALL, MlDoc: _operator_is_not__doc__}
	_OPERATOR_IS_NONE_METHODDEF         = PyMethodDef{MlName: "is_none", MlMeth: methO(_operator_is_none), MlFlags: METH_O, MlDoc: _operator_is_none__doc__}
	_OPERATOR_IS_NOT_NONE_METHODDEF     = PyMethodDef{MlName: "is_not_none", MlMeth: methO(_operator_is_not_none), MlFlags: METH_O, MlDoc: _operator_is_not_none__doc__}
	_OPERATOR_LENGTH_HINT_METHODDEF     = PyMethodDef{MlName: "length_hint", MlMeth: methFastcall(_operator_length_hint), MlFlags: METH_FASTCALL, MlDoc: _operator_length_hint__doc__}
	_OPERATOR__COMPARE_DIGEST_METHODDEF = PyMethodDef{MlName: "_compare_digest", MlMeth: methFastcall(_operator__compare_digest), MlFlags: METH_FASTCALL, MlDoc: _operator__compare_digest__doc__}
	_OPERATOR_CALL_METHODDEF            = PyMethodDef{MlName: "call", MlMeth: methFastcallKw(_operator_call), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _operator_call__doc__}
)

/* operator methods **********************************************************/

var operator_methods = []PyMethodDef{
	_OPERATOR_TRUTH_METHODDEF,
	_OPERATOR_CONTAINS_METHODDEF,
	_OPERATOR_INDEXOF_METHODDEF,
	_OPERATOR_COUNTOF_METHODDEF,
	_OPERATOR_IS__METHODDEF,
	_OPERATOR_IS_NOT_METHODDEF,
	_OPERATOR_IS_NONE_METHODDEF,
	_OPERATOR_IS_NOT_NONE_METHODDEF,
	_OPERATOR_INDEX_METHODDEF,
	_OPERATOR_ADD_METHODDEF,
	_OPERATOR_SUB_METHODDEF,
	_OPERATOR_MUL_METHODDEF,
	_OPERATOR_MATMUL_METHODDEF,
	_OPERATOR_FLOORDIV_METHODDEF,
	_OPERATOR_TRUEDIV_METHODDEF,
	_OPERATOR_MOD_METHODDEF,
	_OPERATOR_NEG_METHODDEF,
	_OPERATOR_POS_METHODDEF,
	_OPERATOR_ABS_METHODDEF,
	_OPERATOR_INV_METHODDEF,
	_OPERATOR_INVERT_METHODDEF,
	_OPERATOR_LSHIFT_METHODDEF,
	_OPERATOR_RSHIFT_METHODDEF,
	_OPERATOR_NOT__METHODDEF,
	_OPERATOR_AND__METHODDEF,
	_OPERATOR_XOR_METHODDEF,
	_OPERATOR_OR__METHODDEF,
	_OPERATOR_IADD_METHODDEF,
	_OPERATOR_ISUB_METHODDEF,
	_OPERATOR_IMUL_METHODDEF,
	_OPERATOR_IMATMUL_METHODDEF,
	_OPERATOR_IFLOORDIV_METHODDEF,
	_OPERATOR_ITRUEDIV_METHODDEF,
	_OPERATOR_IMOD_METHODDEF,
	_OPERATOR_ILSHIFT_METHODDEF,
	_OPERATOR_IRSHIFT_METHODDEF,
	_OPERATOR_IAND_METHODDEF,
	_OPERATOR_IXOR_METHODDEF,
	_OPERATOR_IOR_METHODDEF,
	_OPERATOR_CONCAT_METHODDEF,
	_OPERATOR_ICONCAT_METHODDEF,
	_OPERATOR_GETITEM_METHODDEF,
	_OPERATOR_SETITEM_METHODDEF,
	_OPERATOR_DELITEM_METHODDEF,
	_OPERATOR_POW_METHODDEF,
	_OPERATOR_IPOW_METHODDEF,
	_OPERATOR_EQ_METHODDEF,
	_OPERATOR_NE_METHODDEF,
	_OPERATOR_LT_METHODDEF,
	_OPERATOR_LE_METHODDEF,
	_OPERATOR_GT_METHODDEF,
	_OPERATOR_GE_METHODDEF,
	_OPERATOR__COMPARE_DIGEST_METHODDEF,
	_OPERATOR_LENGTH_HINT_METHODDEF,
	_OPERATOR_CALL_METHODDEF,
}

// text_signature is the __text_signature__ of the types of the module.
func text_signature(ts *ThreadState, self Value, closure any) Value {
	return PyUnicode_FromString("(obj, /)")
}

var common_getset = []PyGetSetDef{
	{Name: "__text_signature__", Get: text_signature},
}

/* itemgetter object **********************************************************/

// itemgetterobject is an instance of operator.itemgetter.
type itemgetterobject struct {
	Object
	nitems     int
	item       Value
	index      int // -1 unless *item* is a single non-negative integer index
	vectorcall vectorcallfunc
}

func itemgetterobject_CAST(op Value) *itemgetterobject { return cast[itemgetterobject](op.O) }

// itemgetter_type is operator.itemgetter (orochi: a static type, see the
// file's comment).
var itemgetter_type TypeObject

/* AC 3.5: treats first argument as an iterable, otherwise uses *args */
func itemgetter_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var ig *itemgetterobject
	var item Value
	var nitems int
	var index int

	if !_PyArg_NoKeywords(ts, "itemgetter", kwds) {
		return NULL
	}

	nitems = PyTuple_GET_SIZE(args)
	if nitems <= 1 {
		if !PyArg_UnpackTuple(ts, args, "itemgetter", 1, 1, &item) {
			return NULL
		}
	} else {
		item = args.value()
	}
	state := &_operator_static_state // _PyType_GetModuleState(type)
	/* create itemgetterobject structure */
	ig = &itemgetterobject{Object: Object{ObType: asType(state.itemgetter_type)}} // PyObject_GC_New

	ig.item = item
	ig.nitems = nitems
	ig.index = -1
	if PyLong_CheckExact(item) {
		index = PyLong_AsSsize_t(ts, item)
		if index < 0 {
			/* If we get here, then either the index conversion failed
			 * due to being out of range, or the index was a negative
			 * integer.  Either way, we clear any possible exception
			 * and fall back to the slow path, where ig->index is -1.
			 */
			PyErr_Clear(ts)
		} else {
			ig.index = index
		}
	}

	ig.vectorcall = itemgetter_vectorcall
	return valueOf(ig)
}

// itemgetter_call is the tp_call of itemgetter.
func itemgetter_call(ts *ThreadState, op Value, args *TupleObject, kw *DictObject) Value {
	if !_PyArg_NoKeywords(ts, "itemgetter", kw) {
		return NULL
	}
	if !_PyArg_CheckPositional(ts, "itemgetter", PyTuple_GET_SIZE(args), 1, 1) {
		return NULL
	}
	ig := itemgetterobject_CAST(op)
	return itemgetter_call_impl(ts, ig, PyTuple_GET_ITEM(args, 0))
}

// itemgetter_vectorcall is the vectorcall of an itemgetter.
func itemgetter_vectorcall(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	if !_PyArg_NoKwnames(ts, "itemgetter", kwnames) {
		return NULL
	}
	nargs := builtinNargs(args, kwnames) // PyVectorcall_NARGS(nargsf)
	if !_PyArg_CheckPositional(ts, "itemgetter", nargs, 1, 1) {
		return NULL
	}
	ig := itemgetterobject_CAST(op)
	return itemgetter_call_impl(ts, ig, args[0])
}

// itemgetter_tp_call is the TpCall of itemgetter (orochi: see the file's
// comment).
func itemgetter_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if vc := itemgetterobject_CAST(callable).vectorcall; vc != nil {
		return vc(ts, callable, args, kwnames)
	}
	return callTupleDict(ts, itemgetter_call, callable, args, kwnames)
}

// operator_enter_call counts a call of an itemgetter, an attrgetter or a
// methodcaller as a recursive call, as the calls of the builtin functions
// count: it returns -1 with RecursionError set when there are too many.
// _Py_LeaveRecursiveCall ends the call.
//
// orochi: C counts none of them and runs out of its stack when a class has
// the getter as the method that the getter calls (A.a = methodcaller('a', x),
// property(attrgetter('a')), A.__getitem__ = itemgetter(x)). Go would end the
// process.
func operator_enter_call(ts *ThreadState) int {
	return _Py_EnterRecursiveCallTstate(ts, " while calling a Python object")
}

// itemgetter_call_impl returns the item or the tuple of items of obj.
func itemgetter_call_impl(ts *ThreadState, ig *itemgetterobject, obj Value) Value {
	var result Value
	var i int
	nitems := ig.nitems
	if nitems == 1 {
		if ig.index >= 0 &&
			PyTuple_CheckExact(obj) &&
			ig.index < PyTuple_GET_SIZE(asTuple(obj)) {
			result = PyTuple_GET_ITEM(asTuple(obj), ig.index)
			return result
		}
		// orochi: no code that could call ig again runs for an item of a list
		// or a str key of a dict, but the comparisons of keys, which count.
		if tp := Py_TYPE(obj); tp == &PyList_Type && ig.index >= 0 || tp == &PyDict_Type && PyUnicode_CheckExact(ig.item) {
			return PyObject_GetItem(ts, obj, ig.item)
		}
		if operator_enter_call(ts) != 0 {
			return NULL
		}
		result = PyObject_GetItem(ts, obj, ig.item)
		_Py_LeaveRecursiveCall(ts)
		return result
	}

	t := PyTuple_New(nitems)

	if operator_enter_call(ts) != 0 {
		return NULL
	}
	for i = 0; i < nitems; i++ {
		var item, val Value
		item = PyTuple_GET_ITEM(asTuple(ig.item), i)
		val = PyObject_GetItem(ts, obj, item)
		if val.IsNULL() {
			_Py_LeaveRecursiveCall(ts)
			return NULL
		}
		PyTuple_SET_ITEM(t, i, val)
	}
	_Py_LeaveRecursiveCall(ts)
	return t.value()
}

// itemgetter_repr is repr(itemgetter).
func itemgetter_repr(ts *ThreadState, op Value) Value {
	var repr Value
	var reprfmt string
	ig := itemgetterobject_CAST(op)

	status := Py_ReprEnter(ts, op)
	if status != 0 {
		if status < 0 {
			return NULL
		}
		return PyUnicode_FromFormat(ts, "%s(...)", Py_TYPE(op).TpName)
	}

	reprfmt = "%s%R"
	if ig.nitems == 1 {
		reprfmt = "%s(%R)"
	}
	repr = PyUnicode_FromFormat(ts, reprfmt, Py_TYPE(op).TpName, ig.item)
	Py_ReprLeave(ts, op)
	return repr
}

// itemgetter_reduce is itemgetter.__reduce__().
func itemgetter_reduce(ts *ThreadState, op Value) Value {
	ig := itemgetterobject_CAST(op)
	if ig.nitems == 1 {
		return PyTuple_Pack(typeValue(Py_TYPE(op)), PyTuple_Pack(ig.item)) // Py_BuildValue("O(O)", ...)
	}
	return PyTuple_Pack(typeValue(Py_TYPE(op)), ig.item)
}

// operator_reduce_doc is C's reduce_doc (orochi: see the file's
// comment).
const operator_reduce_doc = "Return state information for pickling"

var itemgetter_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(itemgetter_reduce), MlFlags: METH_NOARGS,
		MlDoc: operator_reduce_doc},
}

var itemgetter_members = []PyMemberDef{
	vectorcalloffsetMember(func(ig *itemgetterobject) *vectorcallfunc { return &ig.vectorcall }),
}

const itemgetter_doc = "itemgetter(item, /, *items)\n--\n\n" +
	"Return a callable object that fetches the given item(s) from its operand.\n" +
	"After f = itemgetter(2), the call f(r) returns r[2].\n" +
	"After g = itemgetter(2, 5, 3), the call g(r) returns (r[2], r[5], r[3])"

/* attrgetter object **********************************************************/

// attrgetterobject is an instance of operator.attrgetter.
type attrgetterobject struct {
	Object
	nattrs     int
	attr       Value
	vectorcall vectorcallfunc
}

func attrgetterobject_CAST(op Value) *attrgetterobject { return cast[attrgetterobject](op.O) }

// attrgetter_type is operator.attrgetter (orochi: a static type, see the
// file's comment).
var attrgetter_type TypeObject

/* AC 3.5: treats first argument as an iterable, otherwise uses *args */
func attrgetter_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var ag *attrgetterobject
	var attr Value
	var nattrs, idx, char_idx int

	if !_PyArg_NoKeywords(ts, "attrgetter", kwds) {
		return NULL
	}

	nattrs = PyTuple_GET_SIZE(args)
	if nattrs <= 1 {
		if !PyArg_UnpackTuple(ts, args, "attrgetter", 1, 1, &attr) {
			return NULL
		}
	}

	attr = PyTuple_New(nattrs).value()

	/* prepare attr while checking args */
	for idx = 0; idx < nattrs; idx++ {
		item := PyTuple_GET_ITEM(args, idx)
		var dot_count int

		if !PyUnicode_Check(item) {
			PyErr_SetString(ts, PyExc_TypeError,
				"attribute name must be a string")
			return NULL
		}
		item_len := PyUnicode_GET_LENGTH(asStr(item))
		kind := PyUnicode_KIND(asStr(item))
		data := asStr(item).data

		/* check whether the string is dotted */
		dot_count = 0
		for char_idx = 0; char_idx < item_len; char_idx++ {
			if PyUnicode_READ(kind, data, char_idx) == '.' {
				dot_count++
			}
		}

		if dot_count == 0 {
			item = PyUnicode_InternMortal(ts, asStr(item)).value()
			PyTuple_SET_ITEM(asTuple(attr), idx, item)
		} else { /* make it a tuple of non-dotted attrnames */
			attr_chain := PyTuple_New(dot_count + 1)
			var attr_chain_item *StrObject
			unibuff_from := 0
			unibuff_till := 0
			attr_chain_idx := 0

			// orochi: PyTuple_New and PyUnicode_Substring cannot fail
			// here, where C checks for NULL.
			for ; dot_count > 0; dot_count-- {
				for PyUnicode_READ(kind, data, unibuff_till) != '.' {
					unibuff_till++
				}
				attr_chain_item = PyUnicode_Substring(asStr(item),
					unibuff_from,
					unibuff_till)
				attr_chain_item = PyUnicode_InternMortal(ts, attr_chain_item)
				PyTuple_SET_ITEM(attr_chain, attr_chain_idx, attr_chain_item.value())
				attr_chain_idx++
				unibuff_from = unibuff_till + 1
				unibuff_till = unibuff_from
			}

			/* now add the last dotless name */
			attr_chain_item = PyUnicode_Substring(asStr(item),
				unibuff_from, item_len)
			attr_chain_item = PyUnicode_InternMortal(ts, attr_chain_item)
			PyTuple_SET_ITEM(attr_chain, attr_chain_idx, attr_chain_item.value())

			PyTuple_SET_ITEM(asTuple(attr), idx, attr_chain.value())
		}
	}

	state := &_operator_static_state // _PyType_GetModuleState(type)
	/* create attrgetterobject structure */
	ag = &attrgetterobject{Object: Object{ObType: asType(state.attrgetter_type)}} // PyObject_GC_New

	ag.attr = attr
	ag.nattrs = nattrs
	ag.vectorcall = attrgetter_vectorcall

	return valueOf(ag)
}

// dotted_getattr returns obj's attribute attr, a str, or the attributes
// of the chain attr, a tuple of them.
func dotted_getattr(ts *ThreadState, obj, attr Value) Value {
	var newobj Value

	/* attr is either a tuple or instance of str.
	   Ensured by the setup code of attrgetter_new */
	if PyTuple_CheckExact(attr) { /* chained getattr */
		var name_idx, name_count int
		var attr_name Value

		name_count = PyTuple_GET_SIZE(asTuple(attr))
		for name_idx = 0; name_idx < name_count; name_idx++ {
			attr_name = PyTuple_GET_ITEM(asTuple(attr), name_idx)
			newobj = PyObject_GetAttr(ts, obj, attr_name)
			if newobj.IsNULL() {
				return NULL
			}
			/* here */
			obj = newobj
		}
	} else { /* single getattr */
		newobj = PyObject_GetAttr(ts, obj, attr)
		if newobj.IsNULL() {
			return NULL
		}
		obj = newobj
	}

	return obj
}

// attrgetter_call is the tp_call of attrgetter.
func attrgetter_call(ts *ThreadState, op Value, args *TupleObject, kw *DictObject) Value {
	if !_PyArg_NoKeywords(ts, "attrgetter", kw) {
		return NULL
	}
	if !_PyArg_CheckPositional(ts, "attrgetter", PyTuple_GET_SIZE(args), 1, 1) {
		return NULL
	}
	ag := attrgetterobject_CAST(op)
	return attrgetter_call_impl(ts, ag, PyTuple_GET_ITEM(args, 0))
}

// attrgetter_vectorcall is the vectorcall of an attrgetter.
func attrgetter_vectorcall(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	if !_PyArg_NoKwnames(ts, "attrgetter", kwnames) {
		return NULL
	}
	nargs := builtinNargs(args, kwnames) // PyVectorcall_NARGS(nargsf)
	if !_PyArg_CheckPositional(ts, "attrgetter", nargs, 1, 1) {
		return NULL
	}
	ag := attrgetterobject_CAST(op)
	return attrgetter_call_impl(ts, ag, args[0])
}

// attrgetter_tp_call is the TpCall of attrgetter (orochi: see the file's
// comment).
func attrgetter_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if vc := attrgetterobject_CAST(callable).vectorcall; vc != nil {
		return vc(ts, callable, args, kwnames)
	}
	return callTupleDict(ts, attrgetter_call, callable, args, kwnames)
}

// attrgetter_call_impl returns the attribute or the tuple of attributes
// of obj.
func attrgetter_call_impl(ts *ThreadState, ag *attrgetterobject, obj Value) Value {
	var i int
	nattrs := ag.nattrs

	if operator_enter_call(ts) != 0 {
		return NULL
	}
	if ag.nattrs == 1 {
		/* ag->attr is always a tuple */
		value := dotted_getattr(ts, obj, PyTuple_GET_ITEM(asTuple(ag.attr), 0))
		_Py_LeaveRecursiveCall(ts)
		return value
	}

	result := PyTuple_New(nattrs)

	for i = 0; i < nattrs; i++ {
		var attr, val Value
		attr = PyTuple_GET_ITEM(asTuple(ag.attr), i)
		val = dotted_getattr(ts, obj, attr)
		if val.IsNULL() {
			_Py_LeaveRecursiveCall(ts)
			return NULL
		}
		PyTuple_SET_ITEM(result, i, val)
	}
	_Py_LeaveRecursiveCall(ts)
	return result.value()
}

// dotjoinattr returns the dotted name of attr, a str or a tuple of the
// names of a chain, making *attrsep the first time it needs it.
func dotjoinattr(ts *ThreadState, attr Value, attrsep *Value) Value {
	if PyTuple_CheckExact(attr) {
		if attrsep.IsNULL() {
			*attrsep = PyUnicode_FromString(".")
			if attrsep.IsNULL() {
				return NULL
			}
		}
		return PyUnicode_Join(ts, *attrsep, attr)
	} else {
		return attr
	}
}

// attrgetter_args returns the tuple of the dotted names of ag.
func attrgetter_args(ts *ThreadState, ag *attrgetterobject) Value {
	var i int
	attrsep := NULL
	attrstrings := PyTuple_New(ag.nattrs)

	for i = 0; i < ag.nattrs; i++ {
		attr := PyTuple_GET_ITEM(asTuple(ag.attr), i)
		attrstr := dotjoinattr(ts, attr, &attrsep)
		if attrstr.IsNULL() {
			return NULL
		}
		PyTuple_SET_ITEM(attrstrings, i, attrstr)
	}
	return attrstrings.value()
}

// attrgetter_repr is repr(attrgetter).
func attrgetter_repr(ts *ThreadState, op Value) Value {
	repr := NULL
	ag := attrgetterobject_CAST(op)
	status := Py_ReprEnter(ts, op)
	if status != 0 {
		if status < 0 {
			return NULL
		}
		return PyUnicode_FromFormat(ts, "%s(...)", Py_TYPE(op).TpName)
	}

	if ag.nattrs == 1 {
		attrsep := NULL
		attr := dotjoinattr(ts, PyTuple_GET_ITEM(asTuple(ag.attr), 0), &attrsep)
		if !attr.IsNULL() {
			repr = PyUnicode_FromFormat(ts, "%s(%R)", Py_TYPE(op).TpName, attr)
		}
	} else {
		attrstrings := attrgetter_args(ts, ag)
		if !attrstrings.IsNULL() {
			repr = PyUnicode_FromFormat(ts, "%s%R",
				Py_TYPE(op).TpName, attrstrings)
		}
	}
	Py_ReprLeave(ts, op)
	return repr
}

// attrgetter_reduce is attrgetter.__reduce__().
func attrgetter_reduce(ts *ThreadState, op Value) Value {
	ag := attrgetterobject_CAST(op)
	attrstrings := attrgetter_args(ts, ag)
	if attrstrings.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(typeValue(Py_TYPE(op)), attrstrings) // Py_BuildValue("ON", ...)
}

var attrgetter_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(attrgetter_reduce), MlFlags: METH_NOARGS,
		MlDoc: operator_reduce_doc},
}

var attrgetter_members = []PyMemberDef{
	vectorcalloffsetMember(func(ag *attrgetterobject) *vectorcallfunc { return &ag.vectorcall }),
}

const attrgetter_doc = "attrgetter(attr, /, *attrs)\n--\n\n" +
	"Return a callable object that fetches the given attribute(s) from its operand.\n" +
	"After f = attrgetter('name'), the call f(r) returns r.name.\n" +
	"After g = attrgetter('name', 'date'), the call g(r) returns (r.name, r.date).\n" +
	"After h = attrgetter('name.first', 'name.last'), the call h(r) returns\n" +
	"(r.name.first, r.name.last)."

/* methodcaller object **********************************************************/

// methodcallerobject is an instance of operator.methodcaller.
type methodcallerobject struct {
	Object
	name               Value
	args               Value
	kwds               *DictObject // NULL: nil
	vectorcall_args    Value
	vectorcall_kwnames *TupleObject // NULL: nil
	vectorcall         vectorcallfunc
}

func methodcallerobject_CAST(op Value) *methodcallerobject { return cast[methodcallerobject](op.O) }

// methodcaller_type is operator.methodcaller (orochi: a static type, see
// the file's comment).
var methodcaller_type TypeObject

const _METHODCALLER_MAX_ARGS = 8

// methodcaller_vectorcall is the vectorcall of a methodcaller that has
// fewer than _METHODCALLER_MAX_ARGS arguments.
func methodcaller_vectorcall(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	mc := methodcallerobject_CAST(op)
	if !_PyArg_CheckPositional(ts, "methodcaller", builtinNargs(args, kwnames), 1, 1) ||
		!_PyArg_NoKwnames(ts, "methodcaller", kwnames) {
		return NULL
	}

	var tmp_args [_METHODCALLER_MAX_ARGS]Value
	tmp_args[0] = args[0]
	n := copy(tmp_args[1:], _PyTuple_ITEMS(asTuple(mc.vectorcall_args)))

	// orochi: the positional arguments are the first
	// 1 + PyTuple_GET_SIZE(mc->args) of the slice, the rest are those of
	// vectorcall_kwnames; no PY_VECTORCALL_ARGUMENTS_OFFSET (see the file's
	// comment).
	if operator_enter_call(ts) != 0 {
		return NULL
	}
	result := PyObject_VectorcallMethod(ts, mc.name, tmp_args[:1+n],
		mc.vectorcall_kwnames)
	_Py_LeaveRecursiveCall(ts)
	return result
}

// _methodcaller_initialize_vectorcall sets up the arguments of
// methodcaller_vectorcall and the vectorcall of mc.
func _methodcaller_initialize_vectorcall(ts *ThreadState, mc *methodcallerobject) int {
	args := mc.args
	kwds := mc.kwds

	if kwds != nil && PyDict_Size(ts, kwds.value()) != 0 {
		values := PyDict_Values(kwds.value())
		if values.IsNULL() {
			return -1
		}
		values_tuple := PySequence_Tuple(ts, values)
		if values_tuple.IsNULL() {
			return -1
		}
		if PyTuple_GET_SIZE(asTuple(args)) != 0 {
			mc.vectorcall_args = PySequence_Concat(ts, args, values_tuple)
			if mc.vectorcall_args.IsNULL() {
				return -1
			}
		} else {
			mc.vectorcall_args = values_tuple
		}
		vectorcall_kwnames := PySequence_Tuple(ts, kwds.value())
		if vectorcall_kwnames.IsNULL() {
			return -1
		}
		mc.vectorcall_kwnames = asTuple(vectorcall_kwnames)
	} else {
		mc.vectorcall_args = args
		mc.vectorcall_kwnames = nil
	}

	mc.vectorcall = methodcaller_vectorcall
	return 0
}

/* AC 3.5: variable number of arguments, not currently support by AC */
func methodcaller_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var mc *methodcallerobject
	var name Value

	if PyTuple_GET_SIZE(args) < 1 {
		PyErr_SetString(ts, PyExc_TypeError, "methodcaller needs at least "+
			"one argument, the method name")
		return NULL
	}

	name = PyTuple_GET_ITEM(args, 0)
	if !PyUnicode_Check(name) {
		PyErr_SetString(ts, PyExc_TypeError,
			"method name must be a string")
		return NULL
	}

	state := &_operator_static_state // _PyType_GetModuleState(type)
	/* create methodcallerobject structure */
	mc = &methodcallerobject{Object: Object{ObType: asType(state.methodcaller_type)}} // PyObject_GC_New
	mc.vectorcall = nil
	mc.vectorcall_args = NULL
	mc.vectorcall_kwnames = nil
	mc.kwds = kwds

	name = PyUnicode_InternMortal(ts, asStr(name)).value()
	mc.name = name

	mc.args = PyTuple_GetSlice(ts, args.value(), 1, PyTuple_GET_SIZE(args))
	if mc.args.IsNULL() {
		return NULL
	}

	vectorcall_size := PyTuple_GET_SIZE(args)
	if kwds != nil {
		vectorcall_size += PyDict_Size(ts, kwds.value())
	}
	if vectorcall_size < (_METHODCALLER_MAX_ARGS) {
		if _methodcaller_initialize_vectorcall(ts, mc) < 0 {
			return NULL
		}
	}

	return valueOf(mc)
}

// methodcaller_call is the tp_call of methodcaller.
func methodcaller_call(ts *ThreadState, op Value, args *TupleObject, kw *DictObject) Value {
	var method, obj, result Value
	mc := methodcallerobject_CAST(op)

	if !_PyArg_NoKeywords(ts, "methodcaller", kw) {
		return NULL
	}
	if !_PyArg_CheckPositional(ts, "methodcaller", PyTuple_GET_SIZE(args), 1, 1) {
		return NULL
	}
	obj = PyTuple_GET_ITEM(args, 0)
	method = PyObject_GetAttr(ts, obj, mc.name)
	if method.IsNULL() {
		return NULL
	}

	result = PyObject_Call(ts, method, asTuple(mc.args), mc.kwds)
	return result
}

// methodcaller_tp_call is the TpCall of methodcaller (orochi: see the
// file's comment).
func methodcaller_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if vc := methodcallerobject_CAST(callable).vectorcall; vc != nil {
		return vc(ts, callable, args, kwnames)
	}
	return callTupleDict(ts, methodcaller_call, callable, args, kwnames)
}

// methodcaller_repr is repr(methodcaller).
func methodcaller_repr(ts *ThreadState, op Value) Value {
	mc := methodcallerobject_CAST(op)
	var argreprs *TupleObject
	repr := NULL
	var sep, joinedargreprs Value
	var numtotalargs, numposargs, numkwdargs, i int
	status := Py_ReprEnter(ts, op)
	if status != 0 {
		if status < 0 {
			return NULL
		}
		return PyUnicode_FromFormat(ts, "%s(...)", Py_TYPE(op).TpName)
	}

	if mc.kwds != nil {
		numkwdargs = PyDict_GET_SIZE(mc.kwds)
	}
	numposargs = PyTuple_GET_SIZE(asTuple(mc.args))
	numtotalargs = numposargs + numkwdargs

	if numtotalargs == 0 {
		repr = PyUnicode_FromFormat(ts, "%s(%R)", Py_TYPE(op).TpName, mc.name)
		Py_ReprLeave(ts, op)
		return repr
	}

	argreprs = PyTuple_New(numtotalargs)

	for i = 0; i < numposargs; i++ {
		onerepr := PyObject_Repr(ts, PyTuple_GET_ITEM(asTuple(mc.args), i))
		if onerepr.IsNULL() {
			goto done
		}
		PyTuple_SET_ITEM(argreprs, i, onerepr)
	}

	if numkwdargs != 0 {
		var key, value Value
		pos := 0
		for PyDict_Next(mc.kwds.value(), &pos, &key, &value) {
			onerepr := PyUnicode_FromFormat(ts, "%U=%R", key, value)
			if onerepr.IsNULL() {
				goto done
			}
			if i >= numtotalargs {
				i = -1
				break
			}
			PyTuple_SET_ITEM(argreprs, i, onerepr)
			i++
		}
		if i != numtotalargs {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"keywords dict changed size during iteration")
			goto done
		}
	}

	sep = PyUnicode_FromString(", ")
	if sep.IsNULL() {
		goto done
	}

	joinedargreprs = PyUnicode_Join(ts, sep, argreprs.value())
	if joinedargreprs.IsNULL() {
		goto done
	}

	repr = PyUnicode_FromFormat(ts, "%s(%R, %U)", Py_TYPE(op).TpName,
		mc.name, joinedargreprs)

done:
	Py_ReprLeave(ts, op)
	return repr
}

// methodcaller_reduce is methodcaller.__reduce__().
func methodcaller_reduce(ts *ThreadState, op Value) Value {
	mc := methodcallerobject_CAST(op)
	if mc.kwds == nil || PyDict_GET_SIZE(mc.kwds) == 0 {
		var i int
		callargcount := PyTuple_GET_SIZE(asTuple(mc.args))
		newargs := PyTuple_New(1 + callargcount)
		PyTuple_SET_ITEM(newargs, 0, mc.name)
		for i = 0; i < callargcount; i++ {
			arg := PyTuple_GET_ITEM(asTuple(mc.args), i)
			PyTuple_SET_ITEM(newargs, i+1, arg)
		}
		return PyTuple_Pack(typeValue(Py_TYPE(op)), newargs.value()) // Py_BuildValue("ON", ...)
	} else {
		var partial Value
		var constructor Value
		var newargs [2]Value

		partial = PyImport_ImportModuleAttrString(ts, "functools", "partial")
		if partial.IsNULL() {
			return NULL
		}

		newargs[0] = typeValue(Py_TYPE(op))
		newargs[1] = mc.name
		constructor = PyObject_VectorcallDict(ts, partial, newargs[:], mc.kwds)

		// Py_BuildValue("NO", constructor, mc->args), which fails when
		// constructor is NULL.
		if constructor.IsNULL() {
			return NULL
		}
		return PyTuple_Pack(constructor, mc.args)
	}
}

var methodcaller_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(methodcaller_reduce), MlFlags: METH_NOARGS,
		MlDoc: operator_reduce_doc},
}

var methodcaller_members = []PyMemberDef{
	vectorcalloffsetMember(func(mc *methodcallerobject) *vectorcallfunc { return &mc.vectorcall }),
}

const methodcaller_doc = "methodcaller(name, /, *args, **kwargs)\n--\n\n" +
	"Return a callable object that calls the given method on its operand.\n" +
	"After f = methodcaller('name'), the call f(r) returns r.name().\n" +
	"After g = methodcaller('name', 'date', foo=1), the call g(r) returns\n" +
	"r.name('date', foo=1)."

// operator_exec fills in the _operator module.
func operator_exec(ts *ThreadState, module Value) int {
	// orochi: the state of the module is the package's (see the file's
	// comment), where C allocates m_size bytes of state for each module
	// object and makes the types here with PyType_FromModuleAndSpec.
	PyModule_SetState(module, &_operator_static_state)
	state := get_operator_state(ts, module)
	if PyModule_AddType(ts, module, asType(state.attrgetter_type)) < 0 {
		return -1
	}

	if PyModule_AddType(ts, module, asType(state.itemgetter_type)) < 0 {
		return -1
	}

	if PyModule_AddType(ts, module, asType(state.methodcaller_type)) < 0 {
		return -1
	}

	return 0
}

var operatormodule = PyModuleDef{
	MName:    "_operator",
	MDoc:     operator_doc,
	MMethods: operator_methods,
	MExec:    operator_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__operator makes the _operator module.
func PyInit__operator(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &operatormodule)
}

func init() {
	// itemgetter_type_slots and itemgetter_type_spec.
	itemgetter_type = TypeObject{
		TpName:      "operator.itemgetter",
		TpBasicsize: 48, // sizeof(itemgetterobject)
		TpDoc:       itemgetter_doc,
		TpCall:      itemgetter_tp_call,
		TpMethods:   itemgetter_methods,
		TpMembers:   itemgetter_members,
		TpGetset:    common_getset,
		TpNew:       itemgetter_new,
		TpGetattro:  PyObject_GenericGetAttr,
		TpRepr:      itemgetter_repr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_VECTORCALL,
		layout: layoutOf[itemgetterobject](0),
	}

	// attrgetter_type_slots and attrgetter_type_spec.
	attrgetter_type = TypeObject{
		TpName:      "operator.attrgetter",
		TpBasicsize: 40, // sizeof(attrgetterobject)
		TpDoc:       attrgetter_doc,
		TpCall:      attrgetter_tp_call,
		TpMethods:   attrgetter_methods,
		TpMembers:   attrgetter_members,
		TpGetset:    common_getset,
		TpNew:       attrgetter_new,
		TpGetattro:  PyObject_GenericGetAttr,
		TpRepr:      attrgetter_repr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_VECTORCALL,
		layout: layoutOf[attrgetterobject](0),
	}

	// methodcaller_type_slots and methodcaller_type_spec.
	methodcaller_type = TypeObject{
		TpName:      "operator.methodcaller",
		TpBasicsize: 64, // sizeof(methodcallerobject)
		TpDoc:       methodcaller_doc,
		TpCall:      methodcaller_tp_call,
		TpMethods:   methodcaller_methods,
		TpMembers:   methodcaller_members,
		TpGetset:    common_getset,
		TpNew:       methodcaller_new,
		TpGetattro:  PyObject_GenericGetAttr,
		TpRepr:      methodcaller_repr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_HAVE_VECTORCALL | Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[methodcallerobject](0),
	}

	registerStaticType(&itemgetter_type)
	registerStaticType(&attrgetter_type)
	registerStaticType(&methodcaller_type)

	PyImport_AppendInittab("_operator", PyInit__operator)
}
