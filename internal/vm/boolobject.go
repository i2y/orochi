// Translates Objects/boolobject.c of CPython 3.15.3: bool.

package vm

import "github.com/i2y/orochi/internal/bytecode"

// The two bools, ints of the type bool.
var (
	_Py_FalseStruct LongObject
	_Py_TrueStruct  LongObject

	// Py_False is False.
	Py_False = Value{O: &_Py_FalseStruct.Object}
	// Py_True is True.
	Py_True = Value{O: &_Py_TrueStruct.Object}
)

// PyBool_Type is bool.
var PyBool_Type TypeObject

// PyBool_Check reports whether v is a bool.
func PyBool_Check(v Value) bool { return Py_IS_TYPE(v, &PyBool_Type) }

// PyBool_FromLong returns True or False.
func PyBool_FromLong(ok bool) Value {
	if ok {
		return Py_True
	}
	return Py_False
}

// boolObject returns the object of True or False. The address of each is a
// constant of the program, where Py_True and Py_False are loaded.
func boolObject(ok bool) *Object {
	if ok {
		return &_Py_TrueStruct.Object
	}
	return &_Py_FalseStruct.Object
}

// The order of two numbers, for compareTruth.
const (
	orderLess = iota
	orderEqual
	orderGreater
	orderNone // one is a NaN
)

// comparisonTruths has four bits for each of <, <=, ==, !=, > and >=, in the
// order of the instructions from bytecode.OpLt on: bit n says whether the
// comparison is true of two numbers whose order is n.
const comparisonTruths = 1<<orderLess |
	(1<<orderLess|1<<orderEqual)<<4 |
	(1<<orderEqual)<<8 |
	(1<<orderLess|1<<orderGreater|1<<orderNone)<<12 |
	(1<<orderGreater)<<16 |
	(1<<orderGreater|1<<orderEqual)<<20

// compareTruth reports whether the comparison bytecode.OpLt + comparison is
// true of two numbers of the given order.
func compareTruth(comparison bytecode.Op, order uint) bool {
	return uint32(comparisonTruths)>>((uint(comparison)*4+order)&31)&1 != 0
}

// intOrder returns the order of a and b.
func intOrder(a, b int64) uint {
	if a < b {
		return orderLess
	}
	if a == b {
		return orderEqual
	}
	return orderGreater
}

// bool_repr is repr(bool).
func bool_repr(ts *ThreadState, self Value) Value {
	if Is(self, Py_True) {
		return _Py_ID.True.value()
	}
	return _Py_ID.False.value()
}

// bool_new is bool.__new__.
func bool_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	if !_PyArg_NoKeywords(ts, "bool", kwds) {
		return NULL
	}
	x := Py_False
	if !PyArg_UnpackTuple(ts, args, "bool", 0, 1, &x) {
		return NULL
	}
	ok := PyObject_IsTrue(ts, x)
	if ok < 0 {
		return NULL
	}
	return PyBool_FromLong(ok != 0)
}

// bool_and, bool_or and bool_xor keep bools for bool operands.
func bool_and(ts *ThreadState, a, b Value) Value {
	if !PyBool_Check(a) || !PyBool_Check(b) {
		return long_and(ts, a, b)
	}
	return PyBool_FromLong(Is(a, Py_True) && Is(b, Py_True))
}

func bool_or(ts *ThreadState, a, b Value) Value {
	if !PyBool_Check(a) || !PyBool_Check(b) {
		return long_or(ts, a, b)
	}
	return PyBool_FromLong(Is(a, Py_True) || Is(b, Py_True))
}

func bool_xor(ts *ThreadState, a, b Value) Value {
	if !PyBool_Check(a) || !PyBool_Check(b) {
		return long_xor(ts, a, b)
	}
	return PyBool_FromLong(Is(a, Py_True) != Is(b, Py_True))
}

// bool_invert is ~bool, deprecated.
func bool_invert(ts *ThreadState, v Value) Value {
	if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
		"Bitwise inversion '~' on bool is deprecated and will be removed in Python 3.16. "+
			"This returns the bitwise inversion of the underlying int object and is usually not what you expect from negating a bool. "+
			"Use the 'not' operator for boolean negation or ~int(x) if you really want the bitwise inversion of the underlying int.", 1) < 0 {
		return NULL
	}
	return long_invert(ts, v)
}

// bool_vectorcall is bool(x).
func bool_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if !_PyArg_NoKwnames(ts, "bool", kwnames) {
		return NULL
	}
	if !_PyArg_CheckPositional(ts, "bool", nargs, 0, 1) {
		return NULL
	}
	ok := 0
	if nargs != 0 {
		ok = PyObject_IsTrue(ts, args[0])
		if ok < 0 {
			return NULL
		}
	}
	return PyBool_FromLong(ok != 0)
}

var bool_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbAnd:    bool_and,
		NbXor:    bool_xor,
		NbOr:     bool_or,
		NbInvert: bool_invert,
	},
}

func init() {
	PyBool_Type = TypeObject{
		TpName:  "bool",
		TpRepr:  bool_repr,
		TpFlags: Py_TPFLAGS_DEFAULT,
		TpDoc: "bool(object=False, /)\n--\n\n" +
			"Returns True when the argument is true, False otherwise.\n" +
			"The builtins True and False are the only two instances of the class bool.\n" +
			"The class bool is a subclass of the class int, and cannot be subclassed.",
		TpBase:       &PyLong_Type,
		TpNew:        bool_new,
		TpVectorcall: bool_vectorcall,
		TypeSlots:    &bool_slots,
	}
	_Py_FalseStruct = LongObject{Object: Object{ObType: &PyBool_Type}, small: 0}
	_Py_TrueStruct = LongObject{Object: Object{ObType: &PyBool_Type}, small: 1}
	registerStaticType(&PyBool_Type)
}
