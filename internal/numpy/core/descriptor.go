// Translates numpy/_core/src/multiarray/descriptor.c and hashdescr.c of
// NumPy 2.5.5: the type numpy.dtype (PyArrayDescr_TypeFull), the conversion
// of Python objects to descriptors (PyArray_DescrConverter and its
// _convert_from_* helpers), the attributes of descriptors, their comparison
// and hash, and PyArray_DescrNew/PyArray_DescrNewByteorder.
//
// orochi: how this differs from NumPy:
//   - The structured, subarray, commastring, datetime and ctypes paths are
//     not translated yet and raise "not translated yet".
//   - The hash is cached atomically (C uses relaxed atomics too), so the
//     builtin descriptors, which interpreters share, can be hashed from
//     several at once.

package core

import (
	"strconv"
	"sync/atomic"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// PyArrayDescr_TypeFull is numpy.dtype: itself a DType (abstract).
var PyArrayDescr_TypeFull PyArray_DTypeMeta

// descrSize is sizeof(PyArray_Descr) for __basicsize__.
var descrSize = int(unsafe.Sizeof(descrSizeof{}))

func _convert_from_type(ts *vm.ThreadState, obj vm.Value) *PyArray_Descr {
	typ := vm.AsType(obj)
	if vm.PyType_IsSubtype(typ, &PyGenericArrType_Type) {
		return PyArray_DescrFromTypeObject(ts, typ)
	} else if typ == &vm.PyLong_Type {
		return PyArray_DescrFromType(ts, NPY_INTP)
	} else if typ == &vm.PyFloat_Type {
		return PyArray_DescrFromType(ts, NPY_DOUBLE)
	} else if typ == &vm.PyComplex_Type {
		return PyArray_DescrFromType(ts, NPY_CDOUBLE)
	} else if typ == &vm.PyBool_Type {
		return PyArray_DescrFromType(ts, NPY_BOOL)
	} else if typ == &vm.PyBytes_Type {
		return PyArray_DescrFromType(ts, NPY_STRING)
	} else if typ == &vm.PyUnicode_Type {
		return PyArray_DescrFromType(ts, NPY_UNICODE)
	} else if typ == &vm.PyMemoryView_Type {
		return PyArray_DescrFromType(ts, NPY_VOID)
	} else if typ == &vm.PyBaseObject_Type {
		return PyArray_DescrFromType(ts, NPY_OBJECT)
	}
	if DType := PyArray_DiscoverDTypeFromScalarType(typ); DType != nil {
		return PyArray_GetDefaultDescr(ts, DType)
	}
	return notTranslatedDescr(ts, "_convert_from_type (_try_convert_from_dtype_attr, ctypes and object)")
}

func _convert_from_any(ts *vm.ThreadState, obj vm.Value, align bool) *PyArray_Descr {
	/* default */
	if vm.Is(obj, vm.Py_None) {
		return PyArray_DescrFromType(ts, NPY_DEFAULT_TYPE)
	} else if PyArray_DescrCheck(obj) {
		return asDescr(obj)
	} else if vm.PyType_Check(obj) {
		return _convert_from_type(ts, obj)
	} else if vm.PyBytes_Check(obj) {
		/* Allow bytes format strings: convert to unicode */
		obj2 := vm.PyUnicode_FromEncodedObject(ts, obj, vm.CString{}, vm.CString{})
		if obj2.IsNULL() {
			/* Convert the exception into a TypeError */
			if vm.PyErr_ExceptionMatches(ts, vm.PyExc_UnicodeDecodeError) {
				vm.PyErr_SetString(ts, vm.PyExc_TypeError, "data type not understood")
			}
			return nil
		}
		return _convert_from_str(ts, obj2, align)
	} else if vm.PyUnicode_Check(obj) {
		return _convert_from_str(ts, obj, align)
	} else if vm.PyTuple_Check(obj) {
		return notTranslatedDescr(ts, "_convert_from_tuple")
	} else if vm.PyList_Check(obj) {
		return notTranslatedDescr(ts, "_convert_from_array_descr")
	} else if vm.PyDict_Check(obj) {
		return notTranslatedDescr(ts, "_convert_from_dict")
	} else if PyArray_Check(obj) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Cannot construct a dtype from an array")
		return nil
	}
	return notTranslatedDescr(ts, "_try_convert_from_dtype_attr")
}

// PyArray_DescrConverter converts obj to a descriptor in *at.
func PyArray_DescrConverter(ts *vm.ThreadState, obj vm.Value, at **PyArray_Descr) int {
	*at = _convert_from_any(ts, obj, false)
	if *at != nil {
		return NPY_SUCCEED
	}
	return NPY_FAIL
}

// PyArray_DescrConverter2 is PyArray_DescrConverter that gives nil for
// None.
func PyArray_DescrConverter2(ts *vm.ThreadState, obj vm.Value, at **PyArray_Descr) int {
	if vm.Is(obj, vm.Py_None) {
		*at = nil
		return NPY_SUCCEED
	}
	return PyArray_DescrConverter(ts, obj, at)
}

// _check_for_commastring reports whether the type string has commas or
// starts with a digit (or with an endian character and a digit, or "(").
func _check_for_commastring(typ string) bool {
	/* Check for ints at start of string */
	if typ[0] >= '0' && typ[0] <= '9' || (len(typ) > 1 && typ[0] == '(' && typ[1] >= '0' && typ[1] <= '9') {
		return true
	}
	/* Check for empty tuple */
	if len(typ) > 1 && typ[0] == '(' && typ[1] == ')' {
		return true
	}
	/* Check for presence of commas */
	for i := 1; i < len(typ); i++ {
		if typ[i] == ',' {
			return true
		}
	}
	return false
}

func _convert_from_str(ts *vm.ThreadState, obj vm.Value, align bool) *PyArray_Descr {
	/* Check for a string typecode. */
	typ := vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](obj))
	var check_num, elsize int
	var ret *PyArray_Descr
	var endian byte

	/* Empty string is invalid */
	if len(typ) == 0 {
		goto fail
	}

	/* check for commas present or first (or second) element a digit */
	if _check_for_commastring(typ) {
		return notTranslatedDescr(ts, "_convert_from_commastring")
	}

	/* Process the endian character. '|' is replaced by '='*/
	endian = '='
	switch typ[0] {
	case '>', '<', '=':
		endian = typ[0]
		typ = typ[1:]
	case '|':
		endian = '='
		typ = typ[1:]
	}

	/* Just an endian character is invalid */
	if len(typ) == 0 {
		goto fail
	}

	/* Check for datetime format */
	if is_datetime_typestr(typ) {
		return notTranslatedDescr(ts, "parse_dtype_from_datetime_typestr")
	}

	check_num = NPY_NOTYPE + 10
	elsize = 0
	/* A typecode like 'd' */
	if len(typ) == 1 {
		/* Python byte string characters are unsigned */
		check_num = int(typ[0])
	} else {
		/* Possibly a kind + size like 'f8' but also could be 'bool' */
		/* Attempt to parse the integer, make sure it's the rest of the string */
		end := 1
		for end < len(typ) && ((typ[end] >= '0' && typ[end] <= '9') || (end == 1 && (typ[end] == '+' || typ[end] == '-'))) {
			end++
		}
		some_parsing_happened := end > 1 && !(end == 2 && (typ[1] == '+' || typ[1] == '-'))
		entire_string_consumed := end == len(typ)
		result, err := strconv.ParseInt(typ[1:end], 10, 64)
		parsing_succeeded := err == nil && some_parsing_happened && entire_string_consumed
		if !some_parsing_happened {
			result = 0
		}
		// make sure it doesn't overflow or go negative
		if (err != nil && some_parsing_happened) || result > 1<<31-1 || result < 0 {
			goto fail
		}
		elsize = int(result)

		if parsing_succeeded {
			kind := int(typ[0])
			switch kind {
			case NPY_STRINGLTR:
				check_num = NPY_STRING
			case NPY_UNICODELTR:
				/*
				 * When specifying length of UNICODE
				 * the number of characters is given to match
				 * the STRING interface.  Each character can be
				 * more than one byte and itemsize must be
				 * the number of bytes.
				 */
				check_num = NPY_UNICODE
				if elsize > (1<<31-1)/4 {
					goto fail
				}
				elsize *= 4
			case NPY_VOIDLTR:
				check_num = NPY_VOID
			default:
				if elsize == 0 {
					check_num = NPY_NOTYPE + 10
				} else {
					/* Support for generic processing c8, i4, f8, etc...*/
					check_num = PyArray_TypestrConvert(elsize, kind)
					if check_num == NPY_NOTYPE {
						check_num += 10
					}
					elsize = 0
				}
			}
		}
	}

	if vm.PyErr_Occurred(ts) != nil {
		goto fail
	}

	if check_num != NPY_NOTYPE+10 {
		ret = PyArray_DescrFromType(ts, check_num)
	}
	if check_num == NPY_NOTYPE+10 || ret == nil {
		if vm.PyErr_ExceptionMatches(ts, vm.PyExc_NotImplementedError) {
			return nil
		}
		vm.PyErr_Clear(ts)
		/* Now check to see if the object is registered in typeDict */
		st := npy_state(ts)
		if st.typeDict.IsNULL() {
			switch typ {
			case "int0", "uint0", "void0", "object0", "str0", "bytes0", "bool8":
				// orochi: C reaches this check only once numpy has set
				// typeDict, which happens at `import numpy`.
				vm.PyErr_Format(ts, vm.PyExc_TypeError,
					"Alias %R was removed in NumPy 2.0. Use a name without a digit at the end.", obj)
				return nil
			}
			goto fail
		}
		var item vm.Value
		if vm.PyDict_GetItemRef(ts, st.typeDict, obj, &item) < 0 {
			return nil
		}
		if item.IsNULL() {
			switch typ {
			case "int0", "uint0", "void0", "object0", "str0", "bytes0", "bool8":
				vm.PyErr_Format(ts, vm.PyExc_TypeError,
					"Alias %R was removed in NumPy 2.0. Use a name without a digit at the end.", obj)
				return nil
			}
			goto fail
		}
		/*
		 * Probably only ever dispatches to `_convert_from_type`, but who
		 * knows what users are injecting into `np.typeDict`.
		 */
		return _convert_from_any(ts, item, align)
	}

	if PyDataType_ISUNSIZED(ret) && ret.Elsize != elsize {
		return notTranslatedDescr(ts, "_convert_from_str (sized flexible types)")
	}
	if endian != '=' && PyArray_ISNBO(endian) {
		endian = '='
	}
	if endian != '=' && ret.Byteorder != '|' && ret.Byteorder != endian {
		ret = PyArray_DescrNew(ts, ret)
		if ret == nil {
			return nil
		}
		ret.Byteorder = endian
	}
	return ret

fail:
	vm.PyErr_Format(ts, vm.PyExc_TypeError, "data type %R not understood", obj)
	return nil
}

// is_datetime_typestr reports whether typ names a datetime type
// (datetime.c).
func is_datetime_typestr(typ string) bool {
	n := len(typ)
	if n < 1 {
		return false
	}
	/* Check for "M8" or "m8" */
	if (typ[0] == 'M' || typ[0] == 'm') && (n == 1 || typ[1] == '8' || typ[1] == '[') {
		if n == 1 || typ[1] == '[' || n == 2 || typ[2] == '[' {
			return true
		}
	}
	for _, p := range []string{"datetime64", "timedelta64"} {
		if len(typ) >= len(p) && typ[:len(p)] == p && (len(typ) == len(p) || typ[len(p)] == '[') {
			return true
		}
	}
	return false
}

// PyArray_TypestrConvert maps a kind and size ('f', 8) to a type number,
// or NPY_NOTYPE (conversion_utils.c).
func PyArray_TypestrConvert(itemsize, gentype int) int {
	newtype := NPY_NOTYPE
	switch gentype {
	case NPY_GENBOOLLTR:
		if itemsize == 1 {
			newtype = NPY_BOOL
		}
	case NPY_SIGNEDLTR:
		switch itemsize {
		case 1:
			newtype = NPY_INT8
		case 2:
			newtype = NPY_INT16
		case 4:
			newtype = NPY_INT32
		case 8:
			newtype = NPY_INT64
		}
	case NPY_UNSIGNEDLTR:
		switch itemsize {
		case 1:
			newtype = NPY_UINT8
		case 2:
			newtype = NPY_UINT16
		case 4:
			newtype = NPY_UINT32
		case 8:
			newtype = NPY_UINT64
		}
	case NPY_FLOATINGLTR:
		switch itemsize {
		case 2:
			newtype = NPY_HALF
		case 4:
			newtype = NPY_FLOAT32
		case 8:
			newtype = NPY_FLOAT64
		case 16:
			// orochi: longdouble is float64 (DESIGN.md), so there is no
			// 16-byte float, as on the reference platform.
		}
	case NPY_COMPLEXLTR:
		switch itemsize {
		case 8:
			newtype = NPY_COMPLEX64
		case 16:
			newtype = NPY_COMPLEX128
		}
	case NPY_OBJECTLTR:
		/*
		 * For 'O4' and 'O8', let it pass, but raise a
		 * deprecation warning. For all other cases, raise
		 * an exception and pretend that we did not recognize
		 * the type string.
		 */
		if itemsize == 8 {
			newtype = NPY_OBJECT
		}
	case NPY_STRINGLTR:
		newtype = NPY_STRING
	case NPY_UNICODELTR:
		newtype = NPY_UNICODE
	case NPY_VOIDLTR:
		newtype = NPY_VOID
	case 'M':
		if itemsize == 8 {
			newtype = NPY_DATETIME
		}
	case 'm':
		if itemsize == 8 {
			newtype = NPY_TIMEDELTA
		}
	}
	return newtype
}

// The sized type numbers (npy_common.h) on the reference platform.
const (
	NPY_INT8       = NPY_BYTE
	NPY_UINT8      = NPY_UBYTE
	NPY_INT16      = NPY_SHORT
	NPY_UINT16     = NPY_USHORT
	NPY_INT32      = NPY_INT
	NPY_UINT32     = NPY_UINT
	NPY_INT64      = NPY_LONG
	NPY_UINT64     = NPY_ULONG
	NPY_FLOAT32    = NPY_FLOAT
	NPY_FLOAT64    = NPY_DOUBLE
	NPY_COMPLEX64  = NPY_CFLOAT
	NPY_COMPLEX128 = NPY_CDOUBLE
)

// PyArray_DescrNew returns a new copy of the legacy descriptor base.
func PyArray_DescrNew(ts *vm.ThreadState, base_descr *PyArray_Descr) *PyArray_Descr {
	if !PyDataType_ISLEGACY(base_descr) {
		/*
		 * The main use of this function is mutating strings, so probably
		 * disallowing this is fine in practice.
		 */
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "cannot use `PyArray_DescrNew` on new style DTypes.")
		return nil
	}
	base := legacyDescr(base_descr)
	newdescr := new(_PyArray_LegacyDescr)
	/* Don't copy PyObject_HEAD part */
	*newdescr = *base
	newdescr.Hash = -1
	if base.Subarray != nil {
		sub := *base.Subarray
		newdescr.Subarray = &sub
	}
	if newdescr.CMetadata != nil {
		newdescr.CMetadata = newdescr.CMetadata.Clone()
	}
	if vm.Is(newdescr.Fields, vm.Py_None) {
		newdescr.Fields = vm.NULL
	}
	return &newdescr.PyArray_Descr
}

// PyArray_DescrNewByteorder returns a copy of oself with the byte order
// newendian (descriptor.c).
func PyArray_DescrNewByteorder(ts *vm.ThreadState, oself *PyArray_Descr, newendian byte) *PyArray_Descr {
	if !PyDataType_ISLEGACY(oself) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Cannot use DescrNewByteOrder for this new style DTypes.")
		return nil
	}
	newd := PyArray_DescrNew(ts, oself)
	if newd == nil {
		return nil
	}
	endian := newd.Byteorder
	if endian != NPY_IGNORE {
		if newendian == NPY_SWAP {
			/* swap byteorder */
			if PyArray_ISNBO(endian) {
				endian = NPY_OPPBYTE
			} else {
				endian = NPY_NATBYTE
			}
			newd.Byteorder = endian
		} else if newendian != NPY_IGNORE {
			newd.Byteorder = newendian
		}
	}
	if PyDataType_HASFIELDS(newd) || PyDataType_HASSUBARRAY(newd) {
		return notTranslatedDescr(ts, "PyArray_DescrNewByteorder (fields and subarrays)")
	}
	return newd
}

// arraydescr_new is np.dtype's tp_new.
func arraydescr_new(ts *vm.ThreadState, subtype *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	if subtype != &PyArrayDescr_TypeFull.TypeObject {
		dt := (*PyArray_DTypeMeta)(unsafe.Pointer(subtype))
		if subtype.ObType == &PyArrayDTypeMeta_Type && dt.DtSlots != nil && !NPY_DT_is_legacy(dt) &&
			!vm.SameFunc(subtype.TpNew, PyArrayDescr_TypeFull.TpNew) {
			return notTranslatedValue(ts, "arraydescr_new (user DTypes)")
		}
		/* The DTypeMeta class should prevent this from happening. */
		return vm.PyErr_Format(ts, vm.PyExc_SystemError,
			"'%S' must not inherit np.dtype.__new__(). User DTypes should currently call `PyArrayDescr_Type.tp_new` from their new.",
			vm.TypeValue(subtype))
	}

	var odescr, oalign, ocopy, metadata vm.Value
	var conv *PyArray_Descr
	align := false
	copyFlag := false

	if !vm.PyArg_ParseTupleAndKeywords(ts, args, kwds, "O|OOO!:dtype",
		[]string{"dtype", "align", "copy", "metadata"}, &odescr, &oalign, &ocopy, &vm.PyDict_Type, &metadata) {
		return vm.NULL
	}
	if !ocopy.IsNULL() && PyArray_BoolConverter(ts, ocopy, &copyFlag) == NPY_FAIL {
		return vm.NULL
	}
	if !oalign.IsNULL() {
		if !vm.PyBool_Check(oalign) && !PyArray_IsScalar(oalign, &PyBoolArrType_Type) {
			return notTranslatedValue(ts, "arraydescr_new (the align deprecation)")
		}
		if PyArray_BoolConverter(ts, oalign, &align) == NPY_FAIL {
			return vm.NULL
		}
	}

	conv = _convert_from_any(ts, odescr, align)
	if conv == nil {
		return vm.NULL
	}

	if copyFlag && PyDataType_FIELDS(conv).IsNULL() == false && vm.Is(PyDataType_FIELDS(conv), vm.Py_None) {
		conv = PyArray_DescrNew(ts, conv)
		if conv == nil {
			return vm.NULL
		}
	}

	if !metadata.IsNULL() {
		return notTranslatedValue(ts, "arraydescr_new (metadata)")
	}
	return descrValue(conv)
}

// PyDataType_FIELDS returns the fields of a legacy descriptor, or NULL.
func PyDataType_FIELDS(descr *PyArray_Descr) vm.Value {
	if !PyDataType_ISLEGACY(descr) {
		return vm.NULL
	}
	return legacyDescr(descr).Fields
}

// PyArray_BoolConverter converts object to a bool (conversion_utils.c).
func PyArray_BoolConverter(ts *vm.ThreadState, object vm.Value, val *bool) int {
	r := vm.PyObject_IsTrue(ts, object)
	if r == -1 {
		return NPY_FAIL
	}
	*val = r != 0
	return NPY_SUCCEED
}

func arraydescr_repr(ts *vm.ThreadState, dtype vm.Value) vm.Value {
	_numpy_dtype := vm.PyImport_ImportModule(ts, "numpy._core._dtype")
	if _numpy_dtype.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_CallMethodOneArg(ts, _numpy_dtype, vm.ValueOf(vm.PyUnicode_InternFromString(ts, "__repr__")), dtype)
}

func arraydescr_str(ts *vm.ThreadState, dtype vm.Value) vm.Value {
	_numpy_dtype := vm.PyImport_ImportModule(ts, "numpy._core._dtype")
	if _numpy_dtype.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_CallMethodOneArg(ts, _numpy_dtype, vm.ValueOf(vm.PyUnicode_InternFromString(ts, "__str__")), dtype)
}

func arraydescr_richcompare(ts *vm.ThreadState, selfv, other vm.Value, cmp_op int) vm.Value {
	self := asDescr(selfv)
	newd := _convert_from_any(ts, other, false)
	if newd == nil {
		/* Cannot convert `other` to dtype */
		if vm.PyErr_ExceptionMatches(ts, vm.PyExc_NotImplementedError) {
			return vm.NULL
		}
		vm.PyErr_Clear(ts)
		return vm.Py_NotImplemented
	}
	var ret bool
	switch cmp_op {
	case vm.Py_EQ, vm.Py_NE:
		eq := PyArray_EquivTypes(ts, self, newd)
		if eq < 0 {
			return vm.NULL
		}
		ret = eq == 1
		if cmp_op == vm.Py_NE {
			ret = !ret
		}
		return vm.PyBool_FromLong(ret)
	case vm.Py_LT, vm.Py_LE, vm.Py_GT, vm.Py_GE:
		return notTranslatedValue(ts, "arraydescr_richcompare (PyArray_CanCastTo)")
	}
	return vm.Py_NotImplemented
}

func descr_nonzero(ts *vm.ThreadState, self vm.Value) int {
	/* `bool(np.dtype(...)) == True` for all dtypes. Needed to override default
	 * nonzero implementation, which checks if `len(object) > 0`. */
	return 1
}

// PyArray_DescrHash returns the hash of the descriptor (hashdescr.c).
func PyArray_DescrHash(ts *vm.ThreadState, odescr vm.Value) npy_hash_t {
	if !PyArray_DescrCheck(odescr) {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "PyArray_DescrHash argument must be a type descriptor")
		return -1
	}
	descr := asDescr(odescr)
	hash := atomic.LoadInt64((*int64)(&descr.Hash))
	if hash == -1 {
		hash = _PyArray_DescrHashImp(ts, descr)
		if hash == -1 {
			return -1
		}
		atomic.StoreInt64((*int64)(&descr.Hash), hash)
	}
	return hash
}

// _PyArray_DescrHashImp computes the hash of descr: of the tuple of its
// kind, byte order, flags, size and alignment for a builtin descriptor.
func _PyArray_DescrHashImp(ts *vm.ThreadState, descr *PyArray_Descr) npy_hash_t {
	if !PyDataType_ISLEGACY(descr) || PyDataType_HASFIELDS(descr) || PyDataType_HASSUBARRAY(descr) ||
		PyDataType_ISDATETIME(descr) || !legacyDescr(descr).Metadata.IsNULL() {
		notTranslated(ts, "_array_descr_walk (fields, subarrays, metadata, datetimes)")
		return -1
	}
	// _array_descr_builtin
	nbyteorder := descr.Byteorder
	if nbyteorder == '=' {
		nbyteorder = '<' // orochi: little-endian platforms
	}
	t := vm.PyTuple_Pack(
		vm.PyUnicode_FromString(string([]byte{descr.Kind})),
		vm.PyUnicode_FromString(string([]byte{nbyteorder})),
		vm.PyLong_FromUnsignedLongLong(descr.Flags),
		vm.PyLong_FromSsize_t(descr.Elsize),
		vm.PyLong_FromSsize_t(descr.Alignment))
	// _PyArray_DescrHashImp: the list l becomes a tuple, which is hashed.
	return vm.PyObject_Hash(ts, t)
}

// PyDataType_ISDATETIME reports whether descr is datetime64 or
// timedelta64.
func PyDataType_ISDATETIME(descr *PyArray_Descr) bool { return PyTypeNum_ISDATETIME(descr.TypeNum) }

func arraydescr_hash(ts *vm.ThreadState, self vm.Value) vm.Py_hash_t {
	return PyArray_DescrHash(ts, self)
}

/* The getters of the attributes of descriptors. */

func arraydescr_typeobj_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.TypeValue(asDescr(self).Typeobj)
}

func arraydescr_kind_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyUnicode_FromString(string([]byte{asDescr(self).Kind}))
}

func arraydescr_char_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyUnicode_FromString(string([]byte{asDescr(self).Type}))
}

func arraydescr_num_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyLong_FromLong(int64(asDescr(self).TypeNum))
}

func arraydescr_byteorder_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyUnicode_FromString(string([]byte{asDescr(self).Byteorder}))
}

func arraydescr_itemsize_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyLong_FromSsize_t(asDescr(self).Elsize)
}

func arraydescr_alignment_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyLong_FromSsize_t(asDescr(self).Alignment)
}

func arraydescr_flags_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyLong_FromUnsignedLongLong(asDescr(self).Flags)
}

func arraydescr_protocol_typestr_get(ts *vm.ThreadState, selfv vm.Value, _ any) vm.Value {
	self := asDescr(selfv)
	if !PyDataType_ISLEGACY(self) {
		return vm.PyObject_Str(ts, selfv)
	}
	basic_ := self.Kind
	endian := self.Byteorder
	size := self.Elsize
	if endian == '=' {
		endian = '<' // orochi: little-endian platforms (PyArray_IsNativeByteOrder)
	}
	if self.TypeNum == NPY_UNICODE {
		size >>= 2
	}
	var ret vm.Value
	if self.TypeNum == NPY_OBJECT {
		ret = vm.PyUnicode_FromString(string([]byte{endian, basic_}))
	} else {
		ret = vm.PyUnicode_FromString(string([]byte{endian, basic_}) + strconv.Itoa(size))
	}
	if PyDataType_ISDATETIME(self) {
		return notTranslatedValue(ts, "metastr_to_unicode")
	}
	return ret
}

func arraydescr_isbuiltin_get(ts *vm.ThreadState, selfv vm.Value, _ any) vm.Value {
	self := asDescr(selfv)
	val := int64(0)
	if vm.Is(PyDataType_FIELDS(self), vm.Py_None) {
		val = 1
	}
	if PyTypeNum_ISUSERDEF(self.TypeNum) {
		val = 2
	}
	return vm.PyLong_FromLong(val)
}

func _arraydescr_isnative(ts *vm.ThreadState, self *PyArray_Descr) int {
	if !PyDataType_HASFIELDS(self) {
		return boolInt(PyArray_ISNBO(self.Byteorder))
	}
	return notTranslated(ts, "_arraydescr_isnative (fields)")
}

func arraydescr_isnative_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	retval := _arraydescr_isnative(ts, asDescr(self))
	if retval == -1 {
		return vm.NULL
	}
	return vm.PyBool_FromLong(retval != 0)
}

func arraydescr_hasobject_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyBool_FromLong(PyDataType_FLAGCHK(asDescr(self), NPY_ITEM_HASOBJECT))
}

func arraydescr_names_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	if !PyDataType_HASFIELDS(asDescr(self)) {
		return vm.Py_None
	}
	return legacyDescr(asDescr(self)).Names
}

func arraydescr_fields_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	if !PyDataType_HASFIELDS(asDescr(self)) {
		return vm.Py_None
	}
	return notTranslatedValue(ts, "arraydescr_fields_get (PyDictProxy_New)")
}

func arraydescr_metadata_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	m := asDescr(self).Metadata
	if m.IsNULL() {
		return vm.Py_None
	}
	return notTranslatedValue(ts, "arraydescr_metadata_get (PyDictProxy_New)")
}

func arraydescr_shape_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	if !PyDataType_HASSUBARRAY(asDescr(self)) {
		return vm.PyTuple_Pack()
	}
	return legacyDescr(asDescr(self)).Subarray.Shape
}

func arraydescr_ndim_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	if !PyDataType_HASSUBARRAY(asDescr(self)) {
		return vm.PyLong_FromLong(0)
	}
	return notTranslatedValue(ts, "arraydescr_ndim_get (subarrays)")
}

func arraydescr_subdescr_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	if !PyDataType_HASSUBARRAY(asDescr(self)) {
		return vm.Py_None
	}
	return notTranslatedValue(ts, "arraydescr_subdescr_get (subarrays)")
}

func arraydescr_base_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	if !PyDataType_HASSUBARRAY(asDescr(self)) {
		return self
	}
	return descrValue(legacyDescr(asDescr(self)).Subarray.Base)
}

// The getters that call numpy._core._dtype and _internal.
func arraydescr_name_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return callNumpyFunc(ts, "numpy._core._dtype", "_name_get", self)
}

func arraydescr_protocol_descr_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	if !PyDataType_HASFIELDS(asDescr(self)) {
		/* get default */
		dobj := vm.PyTuple_Pack(vm.PyUnicode_FromString(""), arraydescr_protocol_typestr_get(ts, self, nil))
		l := vm.PyList_New(1)
		vm.PyList_SET_ITEM(l, 0, dobj)
		return vm.ValueOf(l)
	}
	return callNumpyFunc(ts, "numpy._core._internal", "_array_descr", self)
}

// callNumpyFunc calls the function name of the Python module mod with arg.
func callNumpyFunc(ts *vm.ThreadState, mod, name string, arg vm.Value) vm.Value {
	m := vm.PyImport_ImportModule(ts, mod)
	if m.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_CallMethodOneArg(ts, m, vm.ValueOf(vm.PyUnicode_InternFromString(ts, name)), arg)
}

func arraydescr_reduce(ts *vm.ThreadState, self vm.Value) vm.Value {
	return notTranslatedValue(ts, "arraydescr_reduce")
}

func arraydescr_newbyteorder(ts *vm.ThreadState, self vm.Value, args *vm.TupleObject) vm.Value {
	endian := byte(NPY_SWAP)
	if len(args.ObItem) > 1 {
		return vm.PyErr_Format(ts, vm.PyExc_TypeError, "newbyteorder() takes at most 1 argument (%d given)", len(args.ObItem))
	}
	if len(args.ObItem) == 1 {
		if PyArray_ByteorderConverter(ts, args.ObItem[0], &endian) == NPY_FAIL {
			return vm.NULL
		}
	}
	d := PyArray_DescrNewByteorder(ts, asDescr(self), endian)
	if d == nil {
		return vm.NULL
	}
	return descrValue(d)
}

// PyArray_ByteorderConverter converts obj to a byte-order character
// (conversion_utils.c).
func PyArray_ByteorderConverter(ts *vm.ThreadState, obj vm.Value, endian *byte) int {
	if !vm.PyUnicode_Check(obj) {
		vm.PyErr_Format(ts, vm.PyExc_TypeError, "byteorder must be a str, not %.100s", vm.Py_TYPE(obj).TpName)
		return NPY_FAIL
	}
	s := vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](obj))
	if len(s) == 0 {
		vm.PyErr_Format(ts, vm.PyExc_ValueError, "byteorder %R not recognized", obj)
		return NPY_FAIL
	}
	switch s[0] {
	case 'b', 'B', '>':
		*endian = NPY_BIG
	case 'l', 'L', '<':
		*endian = NPY_LITTLE
	case 'n', 'N', '=':
		*endian = NPY_NATIVE
	case 'i', 'I', '|':
		*endian = NPY_IGNORE
	case 's', 'S':
		*endian = NPY_SWAP
	default:
		vm.PyErr_Format(ts, vm.PyExc_ValueError, "byteorder %R not recognized", obj)
		return NPY_FAIL
	}
	return NPY_SUCCEED
}

// initDescrType fills in numpy.dtype (C's PyArrayDescr_TypeFull).
func initDescrType() {
	PyArrayDescr_TypeFull = PyArray_DTypeMeta{
		TypeObject: vm.TypeObject{
			Object:      vm.Object{ObType: &PyArrayDTypeMeta_Type},
			TpName:      "numpy.dtype",
			TpBasicsize: descrSize,
			TpRepr:      arraydescr_repr,
			TypeSlots: &vm.TypeSlots{
				PyNumberMethods: vm.PyNumberMethods{NbBool: descr_nonzero},
			},
			TpStr:         arraydescr_str,
			TpFlags:       vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_BASETYPE,
			TpRichcompare: arraydescr_richcompare,
			TpHash:        arraydescr_hash,
			TpMethods: []vm.PyMethodDef{
				{MlName: "__reduce__", MlMeth: vm.MethNoargs(arraydescr_reduce), MlFlags: vm.METH_NOARGS},
				{MlName: "newbyteorder", MlMeth: vm.MethVarargs(arraydescr_newbyteorder), MlFlags: vm.METH_VARARGS},
			},
			TpGetset: []vm.PyGetSetDef{
				{Name: "type", Get: arraydescr_typeobj_get},
				{Name: "kind", Get: arraydescr_kind_get},
				{Name: "char", Get: arraydescr_char_get},
				{Name: "num", Get: arraydescr_num_get},
				{Name: "byteorder", Get: arraydescr_byteorder_get},
				{Name: "itemsize", Get: arraydescr_itemsize_get},
				{Name: "alignment", Get: arraydescr_alignment_get},
				{Name: "flags", Get: arraydescr_flags_get},
				{Name: "subdtype", Get: arraydescr_subdescr_get},
				{Name: "descr", Get: arraydescr_protocol_descr_get},
				{Name: "str", Get: arraydescr_protocol_typestr_get},
				{Name: "name", Get: arraydescr_name_get},
				{Name: "base", Get: arraydescr_base_get},
				{Name: "shape", Get: arraydescr_shape_get},
				{Name: "ndim", Get: arraydescr_ndim_get},
				{Name: "isbuiltin", Get: arraydescr_isbuiltin_get},
				{Name: "isnative", Get: arraydescr_isnative_get},
				{Name: "isalignedstruct", Get: func(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
					return vm.PyBool_FromLong(PyDataType_FLAGCHK(asDescr(self), NPY_ALIGNED_STRUCT))
				}},
				{Name: "fields", Get: arraydescr_fields_get},
				{Name: "metadata", Get: arraydescr_metadata_get},
				{Name: "names", Get: arraydescr_names_get},
				{Name: "hasobject", Get: arraydescr_hasobject_get},
			},
			TpNew: arraydescr_new,
		},
		TypeNum: -1,
		Flags:   NPY_DT_ABSTRACT,
	}
	vm.SetLayout(&PyArrayDescr_TypeFull.TypeObject, vm.LayoutOf[PyArray_Descr](0))
	vm.RegisterStaticType(&PyArrayDescr_TypeFull.TypeObject)
}
