//go:build testcapi

// Translates Python/structmember.c of CPython 3.15.3 with the type codes of
// Include/descrobject.h: the reading and the writing of a member of a C type,
// for the types that the test modules make (typeslots_testcapi.go).
//
// orochi: how this differs from CPython:
//   - The members of the runtime's types are Go functions, PyMemberDef.Get
//     and Set, and PyMember_GetOne and PyMember_SetOne of descrobject.go call
//     them. The functions here are the switch on l->type of the two C
//     functions: PyMember_Def gives them to a member that has a type and an
//     offset into the C struct, and PyMember_Field to a member that is a field
//     of a Go struct.
//   - The field of a C type is the Go type of the same size: int8, uint8,
//     int16, uint16, int32, uint32, int64 (long, long long, Py_ssize_t),
//     uint64, float32, float64. An object (PyObject *) is a Value, a string
//     (char *) a cstring, and a string in place (char[]) an array of bytes with
//     a NUL.
//   - _Py_AFTER_ITEMS is left out: no test module uses it.

package vm

import (
	"math"
	"unsafe"
)

/* Types */

const (
	Py_T_SHORT          = 0
	Py_T_INT            = 1
	Py_T_LONG           = 2
	Py_T_FLOAT          = 3
	Py_T_DOUBLE         = 4
	Py_T_STRING         = 5
	_Py_T_OBJECT        = 6 // Deprecated, use Py_T_OBJECT_EX instead
	Py_T_CHAR           = 7 /* 1-character string */
	Py_T_BYTE           = 8 /* 8-bit signed int */
	Py_T_UBYTE          = 9
	Py_T_USHORT         = 10
	Py_T_UINT           = 11
	Py_T_ULONG          = 12
	Py_T_STRING_INPLACE = 13
	Py_T_BOOL           = 14
	Py_T_OBJECT_EX      = 16
	Py_T_LONGLONG       = 17
	Py_T_ULONGLONG      = 18
	Py_T_PYSSIZET       = 19
	_Py_T_NONE          = 20
)

// memberDefTestcapi are the fields type and offset of C's PyMemberDef.
type memberDefTestcapi struct {
	Type   int
	Offset int
}

// PyMember_Def is the member {name, type_, offset, flags, doc} of C, whose
// offset is one in the memory of an instance (typeslots_testcapi.go).
// type_from_slots_or_spec gives it its Get and Set.
func PyMember_Def(name string, type_, offset, flags int, doc string) PyMemberDef {
	return PyMemberDef{Name: name, Flags: flags, Doc: doc, memberDefTestcapi: memberDefTestcapi{Type: type_, Offset: offset}}
}

// PyMember_Field is the member {name, type_, offsetof(T, field), flags, doc}
// of C for a type whose instances are the Go struct T: field gives the address
// of the field, whose Go type F is the one of type_.
func PyMember_Field[T, F any](name string, type_ int, field func(*T) *F, flags int, doc string) PyMemberDef {
	l := PyMember_Def(name, type_, 0, flags, doc)
	l.Get = func(ts *ThreadState, obj Value) Value {
		return member_get_one(ts, obj, name, type_, unsafe.Pointer(field(cast[T](obj.O))))
	}
	l.Set = func(ts *ThreadState, obj, v Value) int {
		return member_set_one(ts, name, type_, unsafe.Pointer(field(cast[T](obj.O))), v)
	}
	return l
}

// member_get_one is the switch of PyMember_GetOne: the member name, of type
// type_, of obj, at addr.
func member_get_one(ts *ThreadState, obj Value, name string, type_ int, addr unsafe.Pointer) Value {
	switch type_ {
	case Py_T_BOOL:
		return PyBool_FromLong(*(*int8)(addr) != 0)
	case Py_T_BYTE:
		if testcapimodule_CHAR_MIN == 0 { // C's char is unsigned
			return PyLong_FromLong(int64(*(*uint8)(addr)))
		}
		return PyLong_FromLong(int64(*(*int8)(addr)))
	case Py_T_UBYTE:
		return PyLong_FromUnsignedLong(uint64(*(*uint8)(addr)))
	case Py_T_SHORT:
		return PyLong_FromLong(int64(*(*int16)(addr)))
	case Py_T_USHORT:
		return PyLong_FromUnsignedLong(uint64(*(*uint16)(addr)))
	case Py_T_INT:
		return PyLong_FromLong(int64(*(*int32)(addr)))
	case Py_T_UINT:
		return PyLong_FromUnsignedLong(uint64(*(*uint32)(addr)))
	case Py_T_LONG, Py_T_LONGLONG, Py_T_PYSSIZET:
		return PyLong_FromLong(*(*int64)(addr))
	case Py_T_ULONG, Py_T_ULONGLONG:
		return PyLong_FromUnsignedLong(*(*uint64)(addr))
	case Py_T_FLOAT:
		return PyFloat_FromDouble(float64(*(*float32)(addr)))
	case Py_T_DOUBLE:
		return PyFloat_FromDouble(*(*float64)(addr))
	case Py_T_STRING:
		s := *(*cstring)(addr)
		if s.isNULL() {
			return Py_None
		}
		return PyUnicode_DecodeUTF8(ts, s.s, cstring{})
	case Py_T_STRING_INPLACE:
		n := 0
		for *(*byte)(unsafe.Add(addr, n)) != 0 {
			n++
		}
		return PyUnicode_DecodeUTF8(ts, string(unsafe.Slice((*byte)(addr), n)), cstring{})
	case Py_T_CHAR:
		return PyUnicode_DecodeUTF8(ts, string(unsafe.Slice((*byte)(addr), 1)), cstring{})
	case _Py_T_OBJECT:
		v := *(*Value)(addr)
		if v.IsNULL() {
			v = Py_None
		}
		return v
	case Py_T_OBJECT_EX:
		// member_get_object
		v := *(*Value)(addr)
		if v.IsNULL() {
			PyErr_Format(ts, PyExc_AttributeError,
				"'%T' object has no attribute '%s'",
				obj, name)
		}
		return v
	case _Py_T_NONE:
		return Py_None
	default:
		PyErr_SetString(ts, PyExc_SystemError, "bad memberdescr type")
		return NULL
	}
}

// member_set_one is PyMember_SetOne after its check of Py_READONLY: it sets
// the member name, of type type_, at addr to v.
func member_set_one(ts *ThreadState, name string, type_ int, addr unsafe.Pointer, v Value) int {
	if v.IsNULL() && type_ != Py_T_OBJECT_EX && type_ != _Py_T_OBJECT {
		PyErr_SetString(ts, PyExc_TypeError,
			"can't delete numeric/char attribute")
		return -1
	}
	// warn is WARN: 0, or -1 when the warning is an error.
	warn := func(msg string) int {
		if PyErr_WarnEx(ts, PyExc_RuntimeWarning, msg, 1) < 0 {
			return -1
		}
		return 0
	}
	switch type_ {
	case Py_T_BOOL:
		if !PyBool_Check(v) {
			PyErr_SetString(ts, PyExc_TypeError,
				"attribute value type must be bool")
			return -1
		}
		if Is(v, Py_True) {
			*(*int8)(addr) = 1
		} else {
			*(*int8)(addr) = 0
		}
	case Py_T_BYTE:
		long_val := PyLong_AsLong(ts, v)
		if (long_val == -1) && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*int8)(addr) = int8(long_val)
		/* XXX: For compatibility, only warn about truncations
		   for now. */
		if (long_val > testcapimodule_CHAR_MAX) || (long_val < testcapimodule_CHAR_MIN) {
			return warn("Truncation of value to char")
		}
	case Py_T_UBYTE:
		long_val := PyLong_AsLong(ts, v)
		if (long_val == -1) && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*uint8)(addr) = uint8(long_val)
		if (long_val > math.MaxUint8) || (long_val < 0) {
			return warn("Truncation of value to unsigned char")
		}
	case Py_T_SHORT:
		long_val := PyLong_AsLong(ts, v)
		if (long_val == -1) && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*int16)(addr) = int16(long_val)
		if (long_val > math.MaxInt16) || (long_val < math.MinInt16) {
			return warn("Truncation of value to short")
		}
	case Py_T_USHORT:
		long_val := PyLong_AsLong(ts, v)
		if (long_val == -1) && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*uint16)(addr) = uint16(long_val)
		if (long_val > math.MaxUint16) || (long_val < 0) {
			return warn("Truncation of value to unsigned short")
		}
	case Py_T_INT:
		long_val := PyLong_AsLong(ts, v)
		if (long_val == -1) && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*int32)(addr) = int32(long_val)
		if (long_val > math.MaxInt32) || (long_val < math.MinInt32) {
			return warn("Truncation of value to int")
		}
	case Py_T_UINT:
		/* XXX: For compatibility, accept negative int values
		   as well. */
		v = _PyNumber_Index(ts, v)
		if v.IsNULL() {
			return -1
		}
		if _PyLong_IsNegative(v) {
			long_val := PyLong_AsLong(ts, v)
			if long_val == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			*(*uint32)(addr) = uint32(long_val)
			return warn("Writing negative value into unsigned field")
		}
		ulong_val := PyLong_AsUnsignedLong(ts, v)
		if ulong_val == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*uint32)(addr) = uint32(ulong_val)
		if ulong_val > math.MaxUint32 {
			return warn("Truncation of value to unsigned int")
		}
	case Py_T_LONG, Py_T_LONGLONG:
		as := PyLong_AsLong
		if type_ == Py_T_LONGLONG {
			as = PyLong_AsLongLong
		}
		long_val := as(ts, v)
		if (long_val == -1) && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*int64)(addr) = long_val
	case Py_T_ULONG, Py_T_ULONGLONG:
		/* XXX: For compatibility, accept negative int values
		   as well. */
		v = _PyNumber_Index(ts, v)
		if v.IsNULL() {
			return -1
		}
		if _PyLong_IsNegative(v) {
			long_val := PyLong_AsLong(ts, v)
			if long_val == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			*(*uint64)(addr) = uint64(long_val)
			return warn("Writing negative value into unsigned field")
		}
		as := PyLong_AsUnsignedLong
		if type_ == Py_T_ULONGLONG {
			as = PyLong_AsUnsignedLongLong
		}
		ulong_val := as(ts, v)
		if ulong_val == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*uint64)(addr) = ulong_val
	case Py_T_PYSSIZET:
		ssize_val := PyLong_AsSsize_t(ts, v)
		if (ssize_val == -1) && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*int64)(addr) = int64(ssize_val)
	case Py_T_FLOAT:
		double_val := PyFloat_AsDouble(ts, v)
		if (double_val == -1) && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*float32)(addr) = float32(double_val)
	case Py_T_DOUBLE:
		double_val := PyFloat_AsDouble(ts, v)
		if (double_val == -1) && PyErr_Occurred(ts) != nil {
			return -1
		}
		*(*float64)(addr) = double_val
	case _Py_T_OBJECT, Py_T_OBJECT_EX:
		oldv := *(*Value)(addr)
		*(*Value)(addr) = v
		if v.IsNULL() && oldv.IsNULL() && type_ == Py_T_OBJECT_EX {
			// Raise an exception when attempting to delete an already deleted
			// attribute.
			// Differently from Py_T_OBJECT_EX, _Py_T_OBJECT does not raise an
			// exception here (PyMember_GetOne will return Py_None instead of
			// NULL).
			PyErr_SetString(ts, PyExc_AttributeError, name)
			return -1
		}
	case Py_T_CHAR:
		if PyUnicode_Check(v) {
			if b := PyUnicode_AsUTF8String(ts, v); !b.IsNULL() {
				if string_ := PyBytes_AS_STRING(b); len(string_) == 1 {
					*(*byte)(addr) = string_[0]
					break
				}
			}
		}
		PyErr_BadArgument(ts)
		return -1
	case Py_T_STRING, Py_T_STRING_INPLACE:
		PyErr_SetString(ts, PyExc_TypeError, "readonly attribute")
		return -1
	default:
		PyErr_Format(ts, PyExc_SystemError,
			"bad memberdescr type for %s", name)
		return -1
	}
	return 0
}
