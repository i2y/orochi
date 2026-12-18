// Translates numpy/_core/src/multiarray/arraytypes.c.src of NumPy 2.5.5 for
// the types bool, long (int64) and double (float64): the builtin
// descriptors (_builtin_descrs, PyArray_DescrFromType), their item
// functions (getitem, setitem, copyswap, copyswapn, nonzero) and
// set_typeinfo's wrapping of the descriptors in DType classes.
//
// orochi: how this differs from NumPy:
//   - The .c.src template's repeat blocks are written out for the three
//     types the translation reaches so far; the other types raise "not
//     translated yet" (PyArray_DescrFromType) until the template becomes a
//     .go.src expanded by internal/numpy/tools (see DESIGN.md).
//   - The descriptors and their DType classes are made once per process
//     (see dtypemeta.go).
//   - MyPyLong_AsLongWithWrap leaves wraparound unset in C (the signed
//     conversions never wrap: PyLong_AsLong raises); here it is 0.
//   - Data is read and written through dataptr.raw(); unaligned or swapped
//     data goes through copyswap's byte copies.

package core

import (
	"math"
	"math/bits"
	"strconv"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// The builtin descriptors (C's @from@_Descr).
var (
	BOOL_Descr   _PyArray_LegacyDescr
	LONG_Descr   _PyArray_LegacyDescr
	DOUBLE_Descr _PyArray_LegacyDescr
)

// _builtin_descrs are the builtin descriptors by type number (nil for the
// types not made yet).
var _builtin_descrs [NPY_NTYPES_LEGACY]*_PyArray_LegacyDescr

// PyArray_DescrFromType returns the builtin descriptor of type.
func PyArray_DescrFromType(ts *vm.ThreadState, typ int) *PyArray_Descr {
	var ret *PyArray_Descr
	if typ < NPY_NTYPES_LEGACY {
		if d := _builtin_descrs[typ]; d != nil {
			ret = &d.PyArray_Descr
		} else {
			return notTranslatedDescr(ts, "PyArray_DescrFromType for type number "+itoa(typ))
		}
	} else if typ == NPY_NOTYPE {
		/*
		 * This needs to not raise an error so
		 * that PyArray_DescrFromType(NPY_NOTYPE)
		 * works for backwards-compatible C-API
		 */
		return nil
	} else if typ == NPY_CHAR || typ == NPY_CHARLTR {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "NPY_CHAR is deprecated and no longer supported")
		return nil
	} else if PyTypeNum_ISUSERDEF(typ) {
		return notTranslatedDescr(ts, "PyArray_DescrFromType (user types)")
	} else {
		num := _letter_to_num(typ)
		if num < 0 || num >= NPY_NTYPES_LEGACY {
			ret = nil
		} else if d := _builtin_descrs[num]; d != nil {
			ret = &d.PyArray_Descr
		} else {
			return notTranslatedDescr(ts, "PyArray_DescrFromType for type number "+itoa(num))
		}
	}
	if ret == nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Invalid data-type for array")
	}
	return ret
}

// _letter_to_num maps the type characters to type numbers (C's
// _letter_to_num table, filled in by _init_type_letters).
func _letter_to_num(c int) int {
	switch c {
	case NPY_BOOLLTR:
		return NPY_BOOL
	case NPY_BYTELTR:
		return NPY_BYTE
	case NPY_UBYTELTR:
		return NPY_UBYTE
	case NPY_SHORTLTR:
		return NPY_SHORT
	case NPY_USHORTLTR:
		return NPY_USHORT
	case NPY_INTLTR:
		return NPY_INT
	case NPY_UINTLTR:
		return NPY_UINT
	case NPY_LONGLTR:
		return NPY_LONG
	case NPY_ULONGLTR:
		return NPY_ULONG
	case NPY_LONGLONGLTR:
		return NPY_LONGLONG
	case NPY_ULONGLONGLTR:
		return NPY_ULONGLONG
	case NPY_HALFLTR:
		return NPY_HALF
	case NPY_FLOATLTR:
		return NPY_FLOAT
	case NPY_DOUBLELTR:
		return NPY_DOUBLE
	case NPY_LONGDOUBLELTR:
		return NPY_LONGDOUBLE
	case NPY_CFLOATLTR:
		return NPY_CFLOAT
	case NPY_CDOUBLELTR:
		return NPY_CDOUBLE
	case NPY_CLONGDOUBLELTR:
		return NPY_CLONGDOUBLE
	case NPY_OBJECTLTR:
		return NPY_OBJECT
	case NPY_STRINGLTR:
		return NPY_STRING
	case NPY_UNICODELTR:
		return NPY_UNICODE
	case NPY_VOIDLTR:
		return NPY_VOID
	case NPY_DATETIMELTR:
		return NPY_DATETIME
	case NPY_TIMEDELTALTR:
		return NPY_TIMEDELTA
	}
	return -1
}

// PyArray_ISBEHAVED_RO reports whether ap's data is aligned and in native
// byte order.
func PyArray_ISBEHAVED_RO(ap *PyArrayObject) bool {
	return PyArray_FLAGS(ap)&NPY_ARRAY_ALIGNED != 0 && PyArray_ISNOTSWAPPED(ap)
}

// PyArray_ISBYTESWAPPED reports whether ap's data is byte-swapped.
func PyArray_ISBYTESWAPPED(ap *PyArrayObject) bool { return !PyArray_ISNOTSWAPPED(ap) }

// PyDataType_ISBYTESWAPPED reports whether descr's data is byte-swapped.
func PyDataType_ISBYTESWAPPED(descr *PyArray_Descr) bool { return !PyArray_ISNBO(descr.Byteorder) }

// PySequence_NoString_Check reports whether op is a sequence other than
// bytes, str and a 0-d array.
func PySequence_NoString_Check(op vm.Value) bool {
	return vm.PySequence_Check(op) && !vm.PyBytes_Check(op) && !vm.PyUnicode_Check(op) && !PyArray_IsZeroDim(op)
}

// MyPyFloat_AsDouble converts obj to a double (None is NaN).
func MyPyFloat_AsDouble(ts *vm.ThreadState, obj vm.Value) float64 {
	if vm.Is(obj, vm.Py_None) {
		return math.NaN()
	}
	num := vm.PyNumber_Float(ts, obj)
	if num.IsNULL() {
		return -1
	}
	return vm.PyFloat_AS_DOUBLE(num)
}

// MyPyLong_AsLong converts obj to a long through PyNumber_Long.
func MyPyLong_AsLong(ts *vm.ThreadState, obj vm.Value) int64 {
	num := vm.PyNumber_Long(ts, obj)
	if num.IsNULL() {
		return -1
	}
	return vm.PyLong_AsLong(ts, num)
}

// MyPyLong_AsLongWithWrap is MyPyLong_AsLong (see the header).
func MyPyLong_AsLongWithWrap(ts *vm.ThreadState, obj vm.Value, wraparound *int) int64 {
	*wraparound = 0
	return MyPyLong_AsLong(ts, obj)
}

// _basic_copyn copies n items of elsize bytes from src (stride sstride)
// to dst (stride dstride).
func _basic_copyn(dst dataptr, dstride npy_intp, src dataptr, sstride, n npy_intp, elsize int) {
	if src.isNULL() {
		return
	}
	if sstride == npy_intp(elsize) && dstride == npy_intp(elsize) {
		copy(dst.bytes(int(n)*elsize), src.bytes(int(n)*elsize))
		return
	}
	// _unaligned_strided_byte_copy
	for i := npy_intp(0); i < n; i++ {
		copy(dst.add(i*dstride).bytes(elsize), src.add(i*sstride).bytes(elsize))
	}
}

// _strided_byte_swap swaps the bytes of n items of size at p (stride).
func _strided_byte_swap(p dataptr, stride, n npy_intp, size int) {
	for i := npy_intp(0); i < n; i++ {
		byte_swap_vector(p.add(i*stride).bytes(size), size)
	}
}

// byte_swap_vector reverses the bytes of the item p of elsize bytes.
func byte_swap_vector(p []byte, elsize int) {
	for a, b := 0, elsize-1; a < b; a, b = a+1, b-1 {
		p[a], p[b] = p[b], p[a]
	}
}

// localBuf returns a dataptr to a fresh 8-byte item (C's local temporaries,
// such as @type@ temp, whose address is passed on).
func localBuf() dataptr { return dataptr{npy_alloc_buffer(8, false), 0} }

/* BOOL */

func BOOL_getitem(ts *vm.ThreadState, ip dataptr, ap *PyArrayObject) vm.Value {
	t1 := *(*npy_bool)(ip.raw())
	return vm.PyBool_FromLong(t1 != 0)
}

func BOOL_setitem(ts *vm.ThreadState, descr *PyArray_Descr, op vm.Value, ov dataptr) int {
	var temp npy_bool /* ensures alignment */
	if PyArray_IsScalar(op, &PyBoolArrType_Type) {
		temp = PyArrayScalar_VAL_Bool(op)
	} else {
		r := vm.PyObject_IsTrue(ts, op)
		if r == -1 {
			if PySequence_NoString_Check(op) {
				exc := vm.PyErr_GetRaisedException(ts)
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "setting an array element with a sequence.")
				npy_PyErr_ChainExceptionsCause(ts, exc)
			}
			return -1
		}
		temp = npy_bool(r)
	}
	*(*npy_bool)(ov.raw()) = temp
	return 0
}

func BOOL_copyswap(ts *vm.ThreadState, dst, src dataptr, swap int, arr *PyArrayObject) {
	if !src.isNULL() {
		*(*npy_bool)(dst.raw()) = *(*npy_bool)(src.raw())
	}
}

func BOOL_copyswapn(ts *vm.ThreadState, dst dataptr, dstride npy_intp, src dataptr, sstride, n npy_intp, swap int, arr *PyArrayObject) {
	/* copy first if needed */
	_basic_copyn(dst, dstride, src, sstride, n, 1)
	/* ignore swap */
}

func BOOL_nonzero(ts *vm.ThreadState, ip dataptr, ap *PyArrayObject) bool {
	return *(*npy_bool)(ip.raw()) != 0
}

// BOOL_legacy_setitem is the legacy setitem (C's @NAME@_legacy_setitem).
func BOOL_legacy_setitem(ts *vm.ThreadState, value vm.Value, data dataptr, vap *PyArrayObject) int {
	// Most builtins allow descr to be NULL traditionally, so assume it's OK
	var descr *PyArray_Descr
	if vap != nil {
		descr = PyArray_DESCR(vap)
	}
	return BOOL_setitem(ts, descr, value, data)
}

/* LONG */

func LONG_legacy_setitem(ts *vm.ThreadState, value vm.Value, data dataptr, vap *PyArrayObject) int {
	var descr *PyArray_Descr
	if vap != nil {
		descr = PyArray_DESCR(vap)
	}
	return LONG_setitem(ts, descr, value, data)
}

func LONG_getitem(ts *vm.ThreadState, ip dataptr, ap *PyArrayObject) vm.Value {
	var t1 int64
	if ap == nil || PyArray_ISBEHAVED_RO(ap) {
		t1 = *(*int64)(ip.raw())
	} else {
		b := localBuf()
		LONG_copyswap(ts, b, ip, boolInt(PyArray_ISBYTESWAPPED(ap)), ap)
		t1 = *(*int64)(b.raw())
	}
	return vm.PyLong_FromLong(t1)
}

func LONG_safe_pyint_setitem(ts *vm.ThreadState, obj vm.Value, result *int64) int {
	/* Input is guaranteed to be a Python integer */
	var wraparound int
	value := MyPyLong_AsLongWithWrap(ts, obj, &wraparound)
	if value == -1 && vm.PyErr_Occurred(ts) != nil {
		return -1
	}
	*result = value
	if wraparound != 0 {
		descr := PyArray_DescrFromType(ts, NPY_LONG)
		vm.PyErr_Format(ts, vm.PyExc_OverflowError, "Python integer %R out of bounds for %S", obj, descrValue(descr))
		return -1
	}
	return 0
}

func LONG_setitem(ts *vm.ThreadState, descr *PyArray_Descr, op vm.Value, ov dataptr) int {
	var temp int64 /* ensures alignment */
	is_pylong := vm.PyLong_Check(op)
	// array objects do not get checked for overflow after conversion to a
	// pyint because the default fill value for integer masked arrays is
	// array(999999), which overflows for (u)int8 and (u)int16.
	if !(is_pylong || PyArray_Check(op)) {
		ret := vm.PyNumber_Long(ts, op)
		if ret.IsNULL() {
			return -1
		}
		op = ret
		if LONG_safe_pyint_setitem(ts, op, &temp) < 0 {
			return -1
		}
	} else if is_pylong {
		if LONG_safe_pyint_setitem(ts, op, &temp) < 0 {
			return -1
		}
	} else if PyArray_IsScalar(op, &PyLongArrType_Type) {
		temp = PyArrayScalar_VAL_Long(op)
	} else {
		temp = MyPyLong_AsLong(ts, op)
		if temp == -1 && vm.PyErr_Occurred(ts) != nil {
			if PySequence_NoString_Check(op) {
				exc := vm.PyErr_GetRaisedException(ts)
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "setting an array element with a sequence.")
				npy_PyErr_ChainExceptionsCause(ts, exc)
			}
			return -1
		}
	}
	// Support descr == NULL for some scalarmath paths.
	storeInt64(ov, temp, descr != nil && PyDataType_ISBYTESWAPPED(descr))
	return 0
}

// storeInt64 is @TYPE@_copyswap(ov, &temp, swap, NULL) for an 8-byte
// integer.
func storeInt64(ov dataptr, v int64, swap bool) {
	u := uint64(v)
	if swap {
		u = bits.ReverseBytes64(u)
	}
	if ov.addr()%8 == 0 {
		*(*uint64)(ov.raw()) = u
	} else {
		b := ov.bytes(8)
		*(*[8]byte)(unsafe.Pointer(&b[0])) = *(*[8]byte)(unsafe.Pointer(&u))
	}
}

// loadUint64 reads 8 bytes at ip, aligned or not.
func loadUint64(ip dataptr) uint64 {
	if ip.addr()%8 == 0 {
		return *(*uint64)(ip.raw())
	}
	var u uint64
	*(*[8]byte)(unsafe.Pointer(&u)) = [8]byte(ip.bytes(8))
	return u
}

func LONG_copyswap(ts *vm.ThreadState, dst, src dataptr, swap int, arr *PyArrayObject) {
	if !src.isNULL() {
		copy(dst.bytes(8), src.bytes(8))
	}
	if swap != 0 {
		byte_swap_vector(dst.bytes(8), 8)
	}
}

func LONG_copyswapn(ts *vm.ThreadState, dst dataptr, dstride npy_intp, src dataptr, sstride, n npy_intp, swap int, arr *PyArrayObject) {
	/* copy first if needed */
	_basic_copyn(dst, dstride, src, sstride, n, 8)
	if swap != 0 {
		_strided_byte_swap(dst, dstride, n, 8)
	}
}

func LONG_nonzero(ts *vm.ThreadState, ip dataptr, ap *PyArrayObject) bool {
	if ap == nil || PyArray_ISBEHAVED_RO(ap) {
		return *(*int64)(ip.raw()) != 0
	}
	b := localBuf()
	LONG_copyswap(ts, b, ip, boolInt(PyArray_ISBYTESWAPPED(ap)), ap)
	return *(*int64)(b.raw()) != 0
}

/* DOUBLE */

func DOUBLE_legacy_setitem(ts *vm.ThreadState, value vm.Value, data dataptr, vap *PyArrayObject) int {
	var descr *PyArray_Descr
	if vap != nil {
		descr = PyArray_DESCR(vap)
	}
	return DOUBLE_setitem(ts, descr, value, data)
}

func DOUBLE_getitem(ts *vm.ThreadState, ip dataptr, ap *PyArrayObject) vm.Value {
	var t1 float64
	if ap == nil || PyArray_ISBEHAVED_RO(ap) {
		t1 = *(*float64)(ip.raw())
	} else {
		b := localBuf()
		DOUBLE_copyswap(ts, b, ip, boolInt(PyArray_ISBYTESWAPPED(ap)), ap)
		t1 = *(*float64)(b.raw())
	}
	return vm.PyFloat_FromDouble(t1)
}

func DOUBLE_setitem(ts *vm.ThreadState, descr *PyArray_Descr, op vm.Value, ov dataptr) int {
	var temp float64 /* ensures alignment */
	if PyArray_IsScalar(op, &PyDoubleArrType_Type) {
		temp = vm.PyFloat_AS_DOUBLE(op)
	} else {
		temp = MyPyFloat_AsDouble(ts, op)
		if temp == -1 && vm.PyErr_Occurred(ts) != nil {
			if PySequence_NoString_Check(op) {
				exc := vm.PyErr_GetRaisedException(ts)
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "setting an array element with a sequence.")
				npy_PyErr_ChainExceptionsCause(ts, exc)
			}
			return -1
		}
	}
	// Support descr == NULL for some scalarmath paths.
	storeInt64(ov, int64(math.Float64bits(temp)), descr != nil && PyDataType_ISBYTESWAPPED(descr))
	return 0
}

func DOUBLE_copyswap(ts *vm.ThreadState, dst, src dataptr, swap int, arr *PyArrayObject) {
	LONG_copyswap(ts, dst, src, swap, arr)
}

func DOUBLE_copyswapn(ts *vm.ThreadState, dst dataptr, dstride npy_intp, src dataptr, sstride, n npy_intp, swap int, arr *PyArrayObject) {
	LONG_copyswapn(ts, dst, dstride, src, sstride, n, swap, arr)
}

func DOUBLE_nonzero(ts *vm.ThreadState, ip dataptr, ap *PyArrayObject) bool {
	if ap == nil || PyArray_ISBEHAVED_RO(ap) {
		return *(*float64)(ip.raw()) != 0
	}
	b := localBuf()
	DOUBLE_copyswap(ts, b, ip, boolInt(PyArray_ISBYTESWAPPED(ap)), ap)
	return *(*float64)(b.raw()) != 0
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func itoa(i int) string { return strconv.Itoa(i) }

// The legacy functions of the three types (C's _Py@NAME@_ArrFuncs).
var (
	_PyBool_ArrFuncs   = PyArray_ArrFuncs{Getitem: BOOL_getitem, Setitem: BOOL_legacy_setitem, Copyswapn: BOOL_copyswapn, Copyswap: BOOL_copyswap, Nonzero: BOOL_nonzero}
	_PyLong_ArrFuncs   = PyArray_ArrFuncs{Getitem: LONG_getitem, Setitem: LONG_legacy_setitem, Copyswapn: LONG_copyswapn, Copyswap: LONG_copyswap, Nonzero: LONG_nonzero}
	_PyDouble_ArrFuncs = PyArray_ArrFuncs{Getitem: DOUBLE_getitem, Setitem: DOUBLE_legacy_setitem, Copyswapn: DOUBLE_copyswapn, Copyswap: DOUBLE_copyswap, Nonzero: DOUBLE_nonzero}
)

// initBuiltinDescrs fills in the builtin descriptors (C's static
// @from@_Descr definitions) and wraps them in their DType classes
// (set_typeinfo).
func initBuiltinDescrs() {
	mk := func(d *_PyArray_LegacyDescr, typeobj *vm.TypeObject, kind, typ byte, typeNum int, elsize int) {
		*d = _PyArray_LegacyDescr{PyArray_Descr: PyArray_Descr{
			Object:    vm.Object{ObType: &PyArrayDescr_TypeFull.TypeObject},
			Typeobj:   typeobj,
			Kind:      kind,
			Type:      typ,
			Byteorder: '=',
			Flags:     0,
			TypeNum:   typeNum,
			Elsize:    elsize,
			Alignment: elsize, // NPY_ALIGNOF(@fromtype@)
			Hash:      -1,
		}}
		// _set_typeinfo: @name@_Descr.fields = Py_None.
		d.Fields = vm.Py_None
		_builtin_descrs[typeNum] = d
	}
	mk(&BOOL_Descr, &PyBoolArrType_Type, NPY_GENBOOLLTR, NPY_BOOLLTR, NPY_BOOL, 1)
	BOOL_Descr.Byteorder = '|'
	mk(&LONG_Descr, &PyLongArrType_Type, NPY_SIGNEDLTR, NPY_LONGLTR, NPY_LONG, 8)
	mk(&DOUBLE_Descr, &PyDoubleArrType_Type, NPY_FLOATINGLTR, NPY_DOUBLELTR, NPY_DOUBLE, 8)

	// set_typeinfo: the DType classes.
	wrap := func(d *_PyArray_LegacyDescr, f *PyArray_ArrFuncs, scls *vm.TypeObject, name string,
		setitem PyArrayDTypeMeta_SetItem) *PyArray_DTypeMeta {
		dt := dtypemeta_wrap_legacy_descriptor(d, f, scls, "numpy.dtypes."+name+"DType", "")
		d.ObType = &dt.TypeObject
		NPY_DT_SLOTS(dt).Setitem = setitem
		return dt
	}
	_Bool_dtype = wrap(&BOOL_Descr, &_PyBool_ArrFuncs, &PyArrayDescr_TypeFull.TypeObject, "Bool", BOOL_setitem)
	_Long_dtype = wrap(&LONG_Descr, &_PyLong_ArrFuncs, &PyArray_IntAbstractDType.TypeObject, "Int64", LONG_setitem)
	_Double_dtype = wrap(&DOUBLE_Descr, &_PyDouble_ArrFuncs, &PyArray_FloatAbstractDType.TypeObject, "Float64", DOUBLE_setitem)
}

// typenum_to_dtypemeta returns the DType of the builtin type number.
func typenum_to_dtypemeta(typeNum int) *PyArray_DTypeMeta {
	return NPY_DTYPE(&_builtin_descrs[typeNum].PyArray_Descr)
}

// PyArray_DTypeFromTypeNum returns the DType of the type number.
func PyArray_DTypeFromTypeNum(ts *vm.ThreadState, typeNum int) *PyArray_DTypeMeta {
	descr := PyArray_DescrFromType(ts, typeNum)
	if descr == nil {
		return nil
	}
	return NPY_DTYPE(descr)
}
