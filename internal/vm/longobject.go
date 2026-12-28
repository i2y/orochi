// Translates Objects/longobject.c and Objects/clinic/longobject.c.h of
// CPython 3.15.3: int. The conversions between ints and strings
// (long_to_decimal_string_internal, long_format_binary, PyLong_FromString
// and their callers) are in longobject_format.go.
//
// orochi: an exact int whose value fits in an int64 is held in a Value
// (smallIntObject); other ints are LongObjects, whose value is a math/big
// integer, as are the instances of int's subclasses (bool's two included).
// CPython's 30-bit digit vectors and the algorithms on them (x_add, x_sub,
// x_mul, k_mul, x_divrem, divrem1, v_lshift, v_rshift, v_complement,
// long_bitwise, the binary and k-ary exponentiation of long_pow) are
// math/big's arithmetic, which computes the same values. Where a result
// depends on CPython's digits (int.__sizeof__, the checks of the digit
// limit, the compact path of PyLong_AsNativeBytes, the sizes past which
// long_alloc fails), the digit count is computed from the bit length. The
// algorithms of the _pylong module for huge ints (WITH_PYLONG_MODULE),
// which only make CPython faster, are math/big's too.
//
// orochi: elsewhere are int.__format__ (formatter_unicode.go), sys.int_info
// (PyLong_GetInfo, in sysmodule.go) and what only extension modules call:
// PyLong_Export, PyLong_FreeExport, PyLong_GetNativeLayout and the
// PyLongWriter functions (C's access to the digits: capi_long_testcapi.go),
// PyLong_FromVoidPtr and PyLong_AsVoidPtr (typeslots_testcapi.go). Left out
// are PyUnstable_Long_IsCompact and PyUnstable_Long_CompactValue, the small
// int cache, the freelist and long_dealloc. PyLong_FromDouble is in
// floatobject.go.

package vm

import (
	"encoding/binary"
	"math"
	"math/big"
	"math/bits"
)

// LongObject is an int that is not held in a Value: an exact int outside
// the int64 range, or an instance of a subclass of int (CPython's
// PyLongObject).
type LongObject struct {
	Object
	// small is the value when big is nil.
	small int64
	big   *big.Int
}

// PyLong_Type is int.
var PyLong_Type TypeObject

// The representation of CPython's ints (Include/cpython/longintrepr.h).
// orochi: ints are not held in digits here; the results that depend on
// CPython's digits follow these.
const (
	PyLong_SHIFT = 30
	PyLong_BASE  = 1 << PyLong_SHIFT
	PyLong_MASK  = PyLong_BASE - 1

	// _PY_LONG_MAX_STR_DIGITS_THRESHOLD is the smallest positive limit
	// of sys.set_int_max_str_digits(): conversions of at most this many
	// digits are never limited (Include/internal/pycore_long.h).
	_PY_LONG_MAX_STR_DIGITS_THRESHOLD = 640

	// MAX_LONG_DIGITS guarantees that the number of bits fits in int64_t.
	// This is more than an exbibyte, that is more than many of modern
	// architectures support in principle.
	// -1 is added to avoid overflow in _PyLong_Frexp().
	MAX_LONG_DIGITS = (math.MaxInt64 - 1) / PyLong_SHIFT

	// HUGE_EXP_CUTOFF is the number of exponent bits past which long_pow
	// uses the k-ary method.
	HUGE_EXP_CUTOFF = 60
)

const (
	_MAX_STR_DIGITS_ERROR_FMT_TO_INT = "Exceeds the limit (%d digits) for integer string conversion: value has %zd digits; use sys.set_int_max_str_digits() to increase the limit"
	_MAX_STR_DIGITS_ERROR_FMT_TO_STR = "Exceeds the limit (%d digits) for integer string conversion; use sys.set_int_max_str_digits() to increase the limit"
)

// maxLongBits bounds the ints that orochi makes. orochi: CPython raises
// MemoryError when it cannot allocate the digits of an int (or the bytes of
// int.to_bytes's result); Go has no such failure, it ends the process when
// it runs out of memory. So the operations that can make a huge result from
// small operands (the multiplication, << and ** of ints, int.to_bytes)
// raise MemoryError, as CPython's failed allocation does, instead of making
// a result of more than maxLongBits bits (8 GiB).
const maxLongBits = 1 << 36

// bigOne is 1, which no caller changes.
var bigOne = big.NewInt(1)

// PyLong_Check reports whether v is an int.
func PyLong_Check(v Value) bool {
	return v.O == smallIntObject || PyType_FastSubclass(Py_TYPE(v), Py_TPFLAGS_LONG_SUBCLASS)
}

// PyLong_CheckExact reports whether v is an exact int.
func PyLong_CheckExact(v Value) bool {
	return v.O == smallIntObject || Py_IS_TYPE(v, &PyLong_Type)
}

// asLong returns the LongObject v refers to: an int not held in a Value.
func asLong(v Value) *LongObject { return cast[LongObject](v.O) }

// PyLong_FromBig returns the int x, which the caller does not change
// afterwards.
func PyLong_FromBig(x *big.Int) Value {
	if x.IsInt64() {
		return MakeInt(x.Int64())
	}
	return Value{O: &(&LongObject{Object: Object{ObType: &PyLong_Type}, big: x}).Object}
}

// longValue returns the value of the int v: (small, nil) when it fits in an
// int64, else (0, big).
func longValue(v Value) (int64, *big.Int) {
	if v.O == smallIntObject {
		return int64(v.N), nil
	}
	l := asLong(v)
	return l.small, l.big
}

// longBig returns the value of the int v as a big.Int, which the caller
// does not change.
func longBig(v Value) *big.Int {
	small, b := longValue(v)
	if b != nil {
		return b
	}
	return big.NewInt(small)
}

// absUint64 returns |x|.
func absUint64(x int64) uint64 {
	if x < 0 {
		return uint64(-(x + 1)) + 1
	}
	return uint64(x)
}

// The inline functions of Include/internal/pycore_long.h on the value of
// an int.

// Long value tag bits:
//   - 0-1: Sign bits value = (1-sign), ie. negative=2, positive=0, zero=1.
//   - 2: Set to 1 for the small ints
//   - 3+ Unsigned digit count
//
// orochi: orochi's ints hold no tag; lv_tag makes the one CPython's int
// of the same value holds.
const (
	SIGN_MASK            = 3
	SIGN_ZERO            = 1
	SIGN_NEGATIVE        = 2
	NON_SIZE_BITS        = 3
	IMMORTALITY_BIT_MASK = 1 << 2
)

// _PyLong_IsCompact reports whether the int v has at most one of CPython's
// digits: |v| < 2**30.
func _PyLong_IsCompact(v Value) bool {
	small, b := longValue(v)
	return b == nil && -PyLong_MASK <= small && small <= PyLong_MASK
}

// _PyLong_IsNonNegativeCompact reports whether the int v is compact and
// not negative.
func _PyLong_IsNonNegativeCompact(v Value) bool {
	small, b := longValue(v)
	return b == nil && 0 <= small && small <= PyLong_MASK
}

// _PyLong_IsZero reports whether the int v is zero.
func _PyLong_IsZero(v Value) bool {
	small, b := longValue(v)
	return b == nil && small == 0 || b != nil && b.Sign() == 0
}

// _PyLong_IsNegative reports whether the int v is negative.
func _PyLong_IsNegative(v Value) bool {
	small, b := longValue(v)
	if b != nil {
		return b.Sign() < 0
	}
	return small < 0
}

// _PyLong_IsPositive reports whether the int v is positive.
func _PyLong_IsPositive(v Value) bool {
	small, b := longValue(v)
	if b != nil {
		return b.Sign() > 0
	}
	return small > 0
}

// _PyLong_IsSmallInt reports whether the int v is a small int: one of the
// exact ints from -_PY_NSMALLNEGINTS to _PY_NSMALLPOSINTS - 1, which
// CPython keeps in its cache of small ints and marks with
// IMMORTALITY_BIT_MASK. orochi: C reads that bit of the tag; CPython
// makes every exact int in that range the cached one.
func _PyLong_IsSmallInt(v Value) bool {
	if !PyLong_CheckExact(v) {
		return false
	}
	small, b := longValue(v)
	return b == nil && -_PY_NSMALLNEGINTS <= small && small < _PY_NSMALLPOSINTS
}

// _PyLong_DigitCount returns the number of CPython's 30-bit digits of the
// int v (0 for zero).
func _PyLong_DigitCount(v Value) int64 {
	return (_PyLong_NumBits(v) + PyLong_SHIFT - 1) / PyLong_SHIFT
}

// TAG_FROM_SIGN_AND_SIZE returns the tag of an int whose sign is sign (-1,
// 0 or 1) and which has size digits.
func TAG_FROM_SIGN_AND_SIZE(sign int, size int64) uintptr {
	return uintptr(1-sign) | uintptr(size)<<NON_SIZE_BITS
}

// lv_tag returns the tag (long_value.lv_tag) of CPython's int of the value
// of the int v: its sign and digit count, as _PyLong_SetSignAndDigitCount
// sets them (and _PyLong_FALSE_TAG and _PyLong_TRUE_TAG for False and
// True), with IMMORTALITY_BIT_MASK for a small int (_PyLong_DIGIT_INIT).
// orochi: orochi's ints hold no tag; object___sizeof__ reads it in
// place of ob_size, as C does (see Py_SIZE).
func lv_tag(v Value) uintptr {
	tag := TAG_FROM_SIGN_AND_SIZE(_PyLong_Sign(v), _PyLong_DigitCount(v))
	if _PyLong_IsSmallInt(v) {
		tag |= IMMORTALITY_BIT_MASK
	}
	return tag
}

// _PyLong_GetZero returns 0.
func _PyLong_GetZero() Value { return MakeInt(0) }

// _PyLong_GetOne returns 1.
func _PyLong_GetOne() Value { return MakeInt(1) }

// long_alloc_size checks that an int of size digits can be made, raising
// what CPython's long_alloc raises when it cannot: OverflowError past
// MAX_LONG_DIGITS, and (orochi: see maxLongBits and allocTooLarge)
// MemoryError past maxLongBits or the memory limit.
func long_alloc_size(ts *ThreadState, size int64) bool {
	if size > MAX_LONG_DIGITS {
		PyErr_SetString(ts, PyExc_OverflowError, "too many digits in integer")
		return false
	}
	if size > maxLongBits/PyLong_SHIFT || allocTooLarge(int(size*PyLong_SHIFT/8)) {
		PyErr_NoMemory(ts)
		return false
	}
	return true
}

// _PyLong_Copy returns an exact int with the value of the int v.
func _PyLong_Copy(v Value) Value {
	small, b := longValue(v)
	if b == nil {
		return MakeInt(small)
	}
	return PyLong_FromBig(b)
}

// Create a new int object from a C long int

// PyLong_FromLong returns the int i.
func PyLong_FromLong(i int64) Value { return MakeInt(i) }

// Create a new int object from a C unsigned long int

// PyLong_FromUnsignedLong returns the int ival.
func PyLong_FromUnsignedLong(ival uint64) Value {
	if ival <= math.MaxInt64 {
		return MakeInt(int64(ival))
	}
	return PyLong_FromBig(new(big.Int).SetUint64(ival))
}

// Create a new int object from a C unsigned long long int.

// PyLong_FromUnsignedLongLong returns the int ival.
func PyLong_FromUnsignedLongLong(ival uint64) Value { return PyLong_FromUnsignedLong(ival) }

// Create a new int object from a C size_t.

// PyLong_FromSize_t returns the int ival.
func PyLong_FromSize_t(ival uint) Value { return PyLong_FromUnsignedLong(uint64(ival)) }

// PyLong_AsLongAndOverflow returns the value of the int v and 0; on
// overflow, it returns -1 and 1 or -1 depending on the sign of the result.
// orochi: v must be an int (CPython's also takes any object with an
// __index__ method, which its callers here do not pass); the callers that
// take such objects convert them first.
func PyLong_AsLongAndOverflow(v Value) (int64, int) {
	small, b := longValue(v)
	if b == nil {
		return small, 0
	}
	if b.IsInt64() {
		return b.Int64(), 0
	}
	return -1, b.Sign()
}

// Get a C long int from an int object or any object that has an __index__
// method.  Return -1 and set an error if overflow occurs.

// PyLong_AsLong returns the value of the int-like v (through __index__), or
// -1 with an exception.
func PyLong_AsLong(ts *ThreadState, v Value) int64 {
	if v.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1
	}
	if !PyLong_Check(v) {
		w := _PyNumber_Index(ts, v)
		if w.IsNULL() {
			return -1
		}
		v = w
	}
	result, overflow := PyLong_AsLongAndOverflow(v)
	if overflow != 0 {
		// XXX: could be cute and give a different
		// message for overflow == -1
		PyErr_SetString(ts, PyExc_OverflowError, "Python int too large to convert to C long")
	}
	return result
}

// Get a C int from an int object or any object that has an __index__
// method.  Return -1 and set an error if overflow occurs.

// PyLong_AsInt returns the value of the int-like obj (through __index__) as
// a C int, or -1 with an exception.
func PyLong_AsInt(ts *ThreadState, obj Value) int {
	if obj.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1
	}
	if !PyLong_Check(obj) {
		w := _PyNumber_Index(ts, obj)
		if w.IsNULL() {
			return -1
		}
		obj = w
	}
	result, overflow := PyLong_AsLongAndOverflow(obj)
	if overflow != 0 || result > math.MaxInt32 || result < math.MinInt32 {
		// XXX: could be cute and give a different
		// message for overflow == -1
		PyErr_SetString(ts, PyExc_OverflowError, "Python int too large to convert to C int")
		return -1
	}
	return int(result)
}

// Get a Py_ssize_t from an int object.
// Returns -1 and sets an error condition if overflow occurs.

// PyLong_AsSsize_t returns the value of the int v, or -1 with OverflowError
// when it does not fit.
func PyLong_AsSsize_t(ts *ThreadState, v Value) int {
	if v.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1
	}
	if !PyLong_Check(v) {
		PyErr_SetString(ts, PyExc_TypeError, "an integer is required")
		return -1
	}
	x, overflow := PyLong_AsLongAndOverflow(v)
	if overflow != 0 || x > math.MaxInt || x < math.MinInt {
		PyErr_SetString(ts, PyExc_OverflowError, "Python int too large to convert to C ssize_t")
		return -1
	}
	return int(x)
}

// Get a C unsigned long int from an int object.
// Returns -1 and sets an error condition if overflow occurs.

// PyLong_AsUnsignedLong returns the value of the int vv, or
// (unsigned long)-1 with an exception.
func PyLong_AsUnsignedLong(ts *ThreadState, vv Value) uint64 {
	if vv.IsNULL() {
		PyErr_BadInternalCall(ts)
		return math.MaxUint64
	}
	if !PyLong_Check(vv) {
		PyErr_SetString(ts, PyExc_TypeError, "an integer is required")
		return math.MaxUint64
	}
	if _PyLong_IsNegative(vv) {
		PyErr_SetString(ts, PyExc_OverflowError, "can't convert negative value to unsigned int")
		return math.MaxUint64
	}
	small, b := longValue(vv)
	if b == nil {
		return uint64(small)
	}
	if !b.IsUint64() {
		PyErr_SetString(ts, PyExc_OverflowError, "Python int too large to convert to C unsigned long")
		return math.MaxUint64
	}
	return b.Uint64()
}

// Get a C size_t from an int object. Returns (size_t)-1 and sets
// an error condition if overflow occurs.

// PyLong_AsSize_t returns the value of the int vv, or (size_t)-1 with an
// exception.
func PyLong_AsSize_t(ts *ThreadState, vv Value) uint {
	if vv.IsNULL() {
		PyErr_BadInternalCall(ts)
		return math.MaxUint
	}
	if !PyLong_Check(vv) {
		PyErr_SetString(ts, PyExc_TypeError, "an integer is required")
		return math.MaxUint
	}
	if _PyLong_IsNegative(vv) {
		PyErr_SetString(ts, PyExc_OverflowError, "can't convert negative value to size_t")
		return math.MaxUint
	}
	small, b := longValue(vv)
	if b == nil {
		return uint(small)
	}
	if !b.IsUint64() || b.Uint64() > math.MaxUint {
		PyErr_SetString(ts, PyExc_OverflowError, "Python int too large to convert to C size_t")
		return math.MaxUint
	}
	return uint(b.Uint64())
}

// Get a C unsigned long int from an int object, ignoring the high bits.
// Returns -1 and sets an error condition if an error occurs.

// _PyLong_AsUnsignedLongMask returns the int vv modulo 2**64.
func _PyLong_AsUnsignedLongMask(ts *ThreadState, vv Value) uint64 {
	if vv.IsNULL() || !PyLong_Check(vv) {
		PyErr_BadInternalCall(ts)
		return math.MaxUint64
	}
	small, b := longValue(vv)
	if b == nil {
		return uint64(small)
	}
	// The low 64 bits of |vv| times its sign, as C's unsigned arithmetic.
	words := b.Bits()
	var x uint64
	if len(words) > 0 {
		x = uint64(words[0])
	}
	if bits.UintSize == 32 && len(words) > 1 {
		x |= uint64(words[1]) << 32
	}
	if b.Sign() < 0 {
		x = -x
	}
	return x
}

// PyLong_AsUnsignedLongMask returns the int-like op (through __index__)
// modulo 2**64.
func PyLong_AsUnsignedLongMask(ts *ThreadState, op Value) uint64 {
	if op.IsNULL() {
		PyErr_BadInternalCall(ts)
		return math.MaxUint64
	}
	if PyLong_Check(op) {
		return _PyLong_AsUnsignedLongMask(ts, op)
	}
	lo := _PyNumber_Index(ts, op)
	if lo.IsNULL() {
		return math.MaxUint64
	}
	return _PyLong_AsUnsignedLongMask(ts, lo)
}

// PyLong_IsPositive reports whether obj, which must be an int, is positive:
// 1 or 0, or -1 with TypeError.
func PyLong_IsPositive(ts *ThreadState, obj Value) int {
	if !PyLong_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "expected int, got %T", obj)
		return -1
	}
	return boolInt(_PyLong_IsPositive(obj))
}

// PyLong_IsNegative reports whether obj, which must be an int, is negative.
func PyLong_IsNegative(ts *ThreadState, obj Value) int {
	if !PyLong_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "expected int, got %T", obj)
		return -1
	}
	return boolInt(_PyLong_IsNegative(obj))
}

// PyLong_IsZero reports whether obj, which must be an int, is zero.
func PyLong_IsZero(ts *ThreadState, obj Value) int {
	if !PyLong_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "expected int, got %T", obj)
		return -1
	}
	return boolInt(_PyLong_IsZero(obj))
}

// boolInt is C's conversion of a condition to 1 or 0.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// long_sign returns the sign of the int vv: -1, 0 or 1.
func long_sign(vv Value) int {
	small, b := longValue(vv)
	if b != nil {
		return b.Sign()
	}
	switch {
	case small < 0:
		return -1
	case small > 0:
		return 1
	}
	return 0
}

// _PyLong_Sign returns the sign of the int vv: -1, 0 or 1.
func _PyLong_Sign(vv Value) int { return long_sign(vv) }

// PyLong_GetSign stores the sign of the int vv in *sign, or raises
// TypeError when vv is not an int.
func PyLong_GetSign(ts *ThreadState, vv Value, sign *int) int {
	if !PyLong_Check(vv) {
		PyErr_Format(ts, PyExc_TypeError, "expect int, got %T", vv)
		return -1
	}
	*sign = long_sign(vv)
	return 0
}

// _PyLong_NumBits returns the number of bits of |vv|.
func _PyLong_NumBits(vv Value) int64 {
	small, b := longValue(vv)
	if b != nil {
		return int64(b.BitLen())
	}
	return int64(bits.Len64(absUint64(small)))
}

// _PyLong_FromByteArray returns the int whose bytes, in two's complement
// when is_signed, are bytes, least significant first when little_endian.
// orochi: CPython accumulates the bytes into its digits; the bytes go
// into an int64 when they fit, else into math/big.
func _PyLong_FromByteArray(ts *ThreadState, bytes []byte, little_endian, is_signed bool) Value {
	n := len(bytes)
	if n == 0 {
		return PyLong_FromLong(0)
	}
	// The most significant byte.
	pendbyte := bytes[0]
	if little_endian {
		pendbyte = bytes[n-1]
	}
	if is_signed {
		is_signed = pendbyte >= 0x80
	}
	if n <= 8 {
		var x uint64
		for i := 0; i < n; i++ {
			p := i
			if little_endian {
				p = n - 1 - i
			}
			x = x<<8 | uint64(bytes[p])
		}
		if !is_signed {
			return PyLong_FromUnsignedLongLong(x)
		}
		if n < 8 {
			x |= math.MaxUint64 << (8 * n)
		}
		return MakeInt(int64(x))
	}
	words := make([]big.Word, (n+longWordBytes-1)/longWordBytes)
	for k := range words {
		words[k] = longGetWord(bytes, k, little_endian)
	}
	if is_signed {
		// The absolute value is the two's complement of the bytes.
		carry := big.Word(1)
		for k, w := range words {
			w = ^w + carry
			if w != 0 {
				carry = 0
			}
			words[k] = w
		}
		if r := n % longWordBytes; r != 0 {
			words[len(words)-1] &= 1<<(8*r) - 1
		}
	}
	z := new(big.Int).SetBits(words)
	if is_signed {
		z.Neg(z)
	}
	return PyLong_FromBig(z)
}

// longWordBytes is the size of a word of math/big.
const longWordBytes = bits.UintSize / 8

// longGetWord returns word k, counted from the least significant one, of the
// number that bytes holds. The last word can have fewer bytes than the others.
func longGetWord(bytes []byte, k int, little_endian bool) big.Word {
	var w big.Word
	if little_endian {
		bytes = bytes[k*longWordBytes:]
		if len(bytes) >= longWordBytes {
			if longWordBytes == 8 {
				return big.Word(binary.LittleEndian.Uint64(bytes))
			}
			return big.Word(binary.LittleEndian.Uint32(bytes))
		}
		for i, c := range bytes {
			w |= big.Word(c) << (8 * i)
		}
		return w
	}
	bytes = bytes[:len(bytes)-k*longWordBytes]
	if len(bytes) >= longWordBytes {
		bytes = bytes[len(bytes)-longWordBytes:]
		if longWordBytes == 8 {
			return big.Word(binary.BigEndian.Uint64(bytes))
		}
		return big.Word(binary.BigEndian.Uint32(bytes))
	}
	for _, c := range bytes {
		w = w<<8 | big.Word(c)
	}
	return w
}

// longPutWord stores w as word k of the number that bytes holds, as longGetWord
// reads it. The bytes of w for which there is no room are left out.
func longPutWord(bytes []byte, k int, little_endian bool, w big.Word) {
	if little_endian {
		bytes = bytes[k*longWordBytes:]
		if len(bytes) >= longWordBytes {
			if longWordBytes == 8 {
				binary.LittleEndian.PutUint64(bytes, uint64(w))
			} else {
				binary.LittleEndian.PutUint32(bytes, uint32(w))
			}
			return
		}
		for i := range bytes {
			bytes[i] = byte(w >> (8 * i))
		}
		return
	}
	bytes = bytes[:len(bytes)-k*longWordBytes]
	if len(bytes) >= longWordBytes {
		bytes = bytes[len(bytes)-longWordBytes:]
		if longWordBytes == 8 {
			binary.BigEndian.PutUint64(bytes, uint64(w))
		} else {
			binary.BigEndian.PutUint32(bytes, uint32(w))
		}
		return
	}
	for i := range bytes {
		bytes[len(bytes)-1-i] = byte(w >> (8 * i))
	}
}

// _PyLong_AsByteArray stores the int v in bytes, in two's complement when
// is_signed, least significant byte first when little_endian. It returns 0,
// or -1 when v is negative and not is_signed, or does not fit, raising
// OverflowError when with_exceptions. orochi: CPython takes the bytes from
// its digits as it stores them; here they come from v's int64 or math/big
// value. Either way bytes ends up holding the low len(bytes) bytes of v's
// two's complement also when v does not fit, which PyLong_AsNativeBytes
// relies on.
func _PyLong_AsByteArray(ts *ThreadState, v Value, bytes []byte, little_endian, is_signed, with_exceptions bool) int {
	n := len(bytes)
	do_twos_comp := false // store 2's-comp?  is_signed and v < 0
	if _PyLong_IsNegative(v) {
		if !is_signed {
			if with_exceptions {
				PyErr_SetString(ts, PyExc_OverflowError, "can't convert negative int to unsigned")
			}
			return -1
		}
		do_twos_comp = true
	}

	// nbits is the number of bits of v, or of -v-1 (whose complement
	// v's two's complement is) when v is negative.
	var nbits int64
	small, b := longValue(v)
	if b == nil {
		x := uint64(small)
		if do_twos_comp {
			nbits = int64(bits.Len64(^x))
		} else {
			nbits = int64(bits.Len64(x))
		}
		for j := 0; j < n; j++ {
			// The bytes past the eighth are those of the sign.
			c := byte(small >> min(8*j, 63))
			if little_endian {
				bytes[j] = c
			} else {
				bytes[n-1-j] = c
			}
		}
	} else {
		nbits = int64(b.BitLen())
		words, carry := b.Bits(), big.Word(1)
		if do_twos_comp && int64(b.TrailingZeroBits()) == nbits-1 {
			nbits-- // -v is a power of 2
		}
		for k := 0; k*longWordBytes < n; k++ {
			var w big.Word
			if k < len(words) {
				w = words[k]
			}
			if do_twos_comp {
				w = ^w + carry
				if w != 0 {
					carry = 0
				}
			}
			longPutWord(bytes, k, little_endian, w)
		}
	}

	// v fits when its bits, and a sign bit if is_signed, fit in the bytes
	// (zero fits in no bytes).
	limit := 8 * int64(n)
	if is_signed {
		limit--
	}
	if nbits > limit && !(nbits == 0 && !do_twos_comp) {
		if with_exceptions {
			PyErr_SetString(ts, PyExc_OverflowError, "int too big to convert")
		}
		return -1
	}
	return 0
}

// _fits_in_n_bits reports whether v fits in n bits of two's complement.
// Refactored out for readability, not reuse
func _fits_in_n_bits(v, n int64) bool {
	if n >= 64 {
		return true
	}
	// If all bits above n are the same, we fit.
	// (Use n-1 if we require the sign bit to be consistent.)
	v_extended := v >> (n - 1)
	return v_extended == 0 || v_extended == -1
}

// The flags of PyLong_AsNativeBytes and PyLong_FromNativeBytes
// (Include/cpython/longobject.h).
const (
	Py_ASNATIVEBYTES_DEFAULTS        = -1
	Py_ASNATIVEBYTES_BIG_ENDIAN      = 0
	Py_ASNATIVEBYTES_LITTLE_ENDIAN   = 1
	Py_ASNATIVEBYTES_NATIVE_ENDIAN   = 3
	Py_ASNATIVEBYTES_UNSIGNED_BUFFER = 4
	Py_ASNATIVEBYTES_REJECT_NEGATIVE = 8
	Py_ASNATIVEBYTES_ALLOW_INDEX     = 16
)

// PY_LITTLE_ENDIAN is 1 on a little-endian machine, else 0 (pyport.h).
var PY_LITTLE_ENDIAN = func() int {
	if binary.NativeEndian.Uint16([]byte{1, 0}) == 1 {
		return 1
	}
	return 0
}()

func _resolve_endianness(endianness *int) int {
	if *endianness == -1 || *endianness&2 != 0 {
		*endianness = PY_LITTLE_ENDIAN
	} else {
		*endianness &= 1
	}
	return 0
}

// PyLong_AsNativeBytes copies the int vv into buffer as a C integer of
// len(buffer) bytes and returns the number of bytes needed to hold its
// value, or -1 with an exception.
func PyLong_AsNativeBytes(ts *ThreadState, vv Value, buffer []byte, flags int) int {
	n := len(buffer)
	if vv.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1
	}

	little_endian := flags
	if _resolve_endianness(&little_endian) < 0 {
		return -1
	}

	var v Value
	if PyLong_Check(vv) {
		v = vv
	} else if flags != -1 && flags&Py_ASNATIVEBYTES_ALLOW_INDEX != 0 {
		v = _PyNumber_Index(ts, vv)
		if v.IsNULL() {
			return -1
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError, "expect int, got %T", vv)
		return -1
	}

	if flags != -1 && flags&Py_ASNATIVEBYTES_REJECT_NEGATIVE != 0 && _PyLong_IsNegative(v) {
		PyErr_SetString(ts, PyExc_ValueError, "Cannot convert negative int")
		return -1
	}

	res := 0
	if _PyLong_IsCompact(v) {
		// cv is the compact value as a Py_ssize_t, cvb its bytes in the
		// machine's order.
		cv, _ := longValue(v)
		var cvb [8]byte
		binary.NativeEndian.PutUint64(cvb[:], uint64(cv))
		// Most paths result in res = sizeof(compact value). Only the case
		// where 0 < n < sizeof(compact value) do we need to check and adjust
		// our return value.
		res = len(cvb)
		if n <= 0 {
			// nothing to do!
		} else if n <= len(cvb) {
			if PY_LITTLE_ENDIAN != 0 {
				if little_endian != 0 {
					copy(buffer, cvb[:n])
				} else {
					for i := 0; i < n; i++ {
						buffer[n-i-1] = cvb[i]
					}
				}
			} else {
				if little_endian != 0 {
					for i := 0; i < n; i++ {
						buffer[i] = cvb[len(cvb)-i-1]
					}
				} else {
					copy(buffer, cvb[len(cvb)-n:])
				}
			}

			// If we fit, return the requested number of bytes
			if _fits_in_n_bits(cv, int64(n)*8) {
				res = n
			} else if cv > 0 && _fits_in_n_bits(cv, int64(n)*8+1) {
				// Positive values with the MSB set do not require an
				// additional bit when the caller's intent is to treat them
				// as unsigned.
				if flags == -1 || flags&Py_ASNATIVEBYTES_UNSIGNED_BUFFER != 0 {
					res = n
				} else {
					res = n + 1
				}
			}
		} else {
			fill := byte(0x00)
			if cv < 0 {
				fill = 0xFF
			}
			if PY_LITTLE_ENDIAN != 0 {
				if little_endian != 0 {
					copy(buffer, cvb[:])
					for i := len(cvb); i < n; i++ {
						buffer[i] = fill
					}
				} else {
					b := 0
					for i := 0; i < n-len(cvb); i++ {
						buffer[b] = fill
						b++
					}
					for i := len(cvb); i > 0; i-- {
						buffer[b] = cvb[i-1]
						b++
					}
				}
			} else {
				if little_endian != 0 {
					b := 0
					for i := len(cvb); i > 0; i-- {
						buffer[b] = cvb[i-1]
						b++
					}
					for i := 0; i < n-len(cvb); i++ {
						buffer[b] = fill
						b++
					}
				} else {
					for i := 0; i < n-len(cvb); i++ {
						buffer[i] = fill
					}
					copy(buffer[n-len(cvb):], cvb[:])
				}
			}
		}
	} else {
		if n > 0 {
			_PyLong_AsByteArray(ts, v, buffer, little_endian != 0, true, false)
		}

		// Calculates the number of bits required for the *absolute* value
		// of v. This does not take sign into account, only magnitude.
		nb := _PyLong_NumBits(v)
		// Normally this would be ((nb - 1) / 8) + 1 to avoid rounding up
		// multiples of 8 to the next byte, but we add an implied bit for
		// the sign and it cancels out.
		res = int(nb/8) + 1

		// Two edge cases exist that are best handled after extracting the
		// bits. These may result in us reporting overflow when the value
		// actually fits.
		if n > 0 && res == n+1 && nb%8 == 0 {
			if _PyLong_IsNegative(v) {
				// Values of 0x80...00 from negative values that use every
				// available bit in the buffer do not require an additional
				// bit to store the sign.
				is_edge_case := true
				for i := 0; i < n && is_edge_case; i++ {
					b := buffer[i]
					if i == 0 {
						if little_endian != 0 {
							is_edge_case = b == 0
						} else {
							is_edge_case = b == 0x80
						}
					} else if i < n-1 {
						is_edge_case = b == 0
					} else {
						if little_endian != 0 {
							is_edge_case = b == 0x80
						} else {
							is_edge_case = b == 0
						}
					}
				}
				if is_edge_case {
					res = n
				}
			} else {
				// Positive values with the MSB set do not require an
				// additional bit when the caller's intent is to treat them
				// as unsigned.
				msb := buffer[0]
				if little_endian != 0 {
					msb = buffer[n-1]
				}
				if msb&0x80 != 0 {
					if flags == -1 || flags&Py_ASNATIVEBYTES_UNSIGNED_BUFFER != 0 {
						res = n
					} else {
						res = n + 1
					}
				}
			}
		}
	}
	return res
}

// pyLong_AsNativeBytesUnsigned converts obj to the unsigned C integer of
// len(buf) bytes as PyLong_AsNativeBytes with Py_ASNATIVEBYTES_UNSIGNED_BUFFER
// does, warning as CPython 3.15's converters do when its value does not fit.
func pyLong_AsNativeBytesUnsigned(ts *ThreadState, obj Value, buf []byte) bool {
	bytes_ := PyLong_AsNativeBytes(ts, obj, buf,
		Py_ASNATIVEBYTES_NATIVE_ENDIAN|Py_ASNATIVEBYTES_ALLOW_INDEX|Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
	if bytes_ < 0 {
		return false
	}
	if bytes_ > len(buf) {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"integer value out of range", 1) < 0 {
			return false
		}
	}
	return true
}

// PyLong_FromNativeBytes returns the int that buffer holds as a C integer,
// signed unless flags say the buffer is unsigned.
func PyLong_FromNativeBytes(ts *ThreadState, buffer []byte, flags int) Value {
	little_endian := flags
	if _resolve_endianness(&little_endian) < 0 {
		return NULL
	}
	return _PyLong_FromByteArray(ts, buffer, little_endian != 0,
		flags == -1 || flags&Py_ASNATIVEBYTES_UNSIGNED_BUFFER == 0)
}

// PyLong_FromUnsignedNativeBytes returns the int that buffer holds as a C
// unsigned integer.
func PyLong_FromUnsignedNativeBytes(ts *ThreadState, buffer []byte, flags int) Value {
	little_endian := flags
	if _resolve_endianness(&little_endian) < 0 {
		return NULL
	}
	return _PyLong_FromByteArray(ts, buffer, little_endian != 0, false)
}

// Create a new int object from a C long long int.

// PyLong_FromLongLong returns the int ival.
func PyLong_FromLongLong(ival int64) Value { return MakeInt(ival) }

// Create a new int object from a C Py_ssize_t.

// PyLong_FromSsize_t returns the int ival.
func PyLong_FromSsize_t(ival int) Value { return MakeInt(int64(ival)) }

// Get a C long long int from an int object or any object that has an
// __index__ method.  Return -1 and set an error if overflow occurs.

// PyLong_AsLongLong returns the value of the int-like vv (through
// __index__), or -1 with an exception.
func PyLong_AsLongLong(ts *ThreadState, vv Value) int64 {
	if vv.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1
	}
	v := vv
	if !PyLong_Check(vv) {
		v = _PyNumber_Index(ts, vv)
		if v.IsNULL() {
			return -1
		}
	}
	var res int
	var bytes int64
	if _PyLong_IsCompact(v) {
		res = 0
		bytes, _ = longValue(v)
	} else {
		var buf [8]byte
		res = _PyLong_AsByteArray(ts, v, buf[:], PY_LITTLE_ENDIAN != 0, true, true)
		bytes = int64(binary.NativeEndian.Uint64(buf[:]))
	}
	if res < 0 {
		return -1
	}
	return bytes
}

// Get a C unsigned long long int from an int object.
// Return -1 and set an error if overflow occurs.

// PyLong_AsUnsignedLongLong returns the value of the int vv, or
// (unsigned long long)-1 with an exception.
func PyLong_AsUnsignedLongLong(ts *ThreadState, vv Value) uint64 {
	if vv.IsNULL() {
		PyErr_BadInternalCall(ts)
		return math.MaxUint64
	}
	if !PyLong_Check(vv) {
		PyErr_SetString(ts, PyExc_TypeError, "an integer is required")
		return math.MaxUint64
	}
	var res int
	var bytes uint64
	if _PyLong_IsNonNegativeCompact(vv) {
		res = 0
		small, _ := longValue(vv)
		bytes = uint64(small)
	} else {
		var buf [8]byte
		res = _PyLong_AsByteArray(ts, vv, buf[:], PY_LITTLE_ENDIAN != 0, false, true)
		bytes = binary.NativeEndian.Uint64(buf[:])
	}
	if res < 0 {
		return math.MaxUint64
	}
	return bytes
}

// Get a C unsigned long int from an int object, ignoring the high bits.
// Returns -1 and sets an error condition if an error occurs.

// _PyLong_AsUnsignedLongLongMask returns the int vv modulo 2**64.
func _PyLong_AsUnsignedLongLongMask(ts *ThreadState, vv Value) uint64 {
	return _PyLong_AsUnsignedLongMask(ts, vv)
}

// PyLong_AsUnsignedLongLongMask returns the int-like op (through
// __index__) modulo 2**64.
func PyLong_AsUnsignedLongLongMask(ts *ThreadState, op Value) uint64 {
	if op.IsNULL() {
		PyErr_BadInternalCall(ts)
		return math.MaxUint64
	}
	if PyLong_Check(op) {
		return _PyLong_AsUnsignedLongLongMask(ts, op)
	}
	lo := _PyNumber_Index(ts, op)
	if lo.IsNULL() {
		return math.MaxUint64
	}
	return _PyLong_AsUnsignedLongLongMask(ts, lo)
}

// Get a C long long int from an int object or any object that has an
// __index__ method.
//
// On overflow, return -1 and set *overflow to 1 or -1 depending on the sign of
// the result.  Otherwise *overflow is 0.
//
// For other errors (e.g., TypeError), return -1 and set an error condition.
// In this case *overflow will be 0.

// PyLong_AsLongLongAndOverflow returns the value of the int-like vv
// (through __index__) and the overflow as described above. orochi: the
// overflow is the second result.
func PyLong_AsLongLongAndOverflow(ts *ThreadState, vv Value) (int64, int) {
	if vv.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1, 0
	}
	v := vv
	if !PyLong_Check(vv) {
		v = _PyNumber_Index(ts, vv)
		if v.IsNULL() {
			return -1, 0
		}
	}
	return PyLong_AsLongAndOverflow(v)
}

// UNSIGNED_INT_CONVERTER is the body of the Argument Clinic converters
// below: it stores the int-like obj (through __index__) in buf, the native
// bytes of a C unsigned integer type named type_name, and returns 1, or 0
// with an exception.
func UNSIGNED_INT_CONVERTER(ts *ThreadState, obj Value, buf []byte, type_name string) int {
	bytes := PyLong_AsNativeBytes(ts, obj, buf,
		Py_ASNATIVEBYTES_NATIVE_ENDIAN|
			Py_ASNATIVEBYTES_ALLOW_INDEX|
			Py_ASNATIVEBYTES_REJECT_NEGATIVE|
			Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
	if bytes < 0 {
		return 0
	}
	if bytes > len(buf) {
		PyErr_SetString(ts, PyExc_OverflowError, "Python int too large for C "+type_name)
		return 0
	}
	return 1
}

// nativeUint returns the native bytes buf as an unsigned integer.
func nativeUint(buf []byte) uint64 {
	switch len(buf) {
	case 1:
		return uint64(buf[0])
	case 2:
		return uint64(binary.NativeEndian.Uint16(buf))
	case 4:
		return uint64(binary.NativeEndian.Uint32(buf))
	}
	return binary.NativeEndian.Uint64(buf)
}

// _PyLong_UnsignedShort_Converter is the unsigned_short converter.
func _PyLong_UnsignedShort_Converter(ts *ThreadState, obj Value, ptr *uint16) int {
	var buf [2]byte
	if UNSIGNED_INT_CONVERTER(ts, obj, buf[:], "unsigned short") == 0 {
		return 0
	}
	*ptr = uint16(nativeUint(buf[:]))
	return 1
}

// _PyLong_UnsignedInt_Converter is the unsigned_int converter.
func _PyLong_UnsignedInt_Converter(ts *ThreadState, obj Value, ptr *uint32) int {
	var buf [4]byte
	if UNSIGNED_INT_CONVERTER(ts, obj, buf[:], "unsigned int") == 0 {
		return 0
	}
	*ptr = uint32(nativeUint(buf[:]))
	return 1
}

// _PyLong_UnsignedLong_Converter is the unsigned_long converter.
func _PyLong_UnsignedLong_Converter(ts *ThreadState, obj Value, ptr *uint64) int {
	var buf [8]byte
	if UNSIGNED_INT_CONVERTER(ts, obj, buf[:], "unsigned long") == 0 {
		return 0
	}
	*ptr = nativeUint(buf[:])
	return 1
}

// _PyLong_UnsignedLongLong_Converter is the unsigned_long_long converter.
func _PyLong_UnsignedLongLong_Converter(ts *ThreadState, obj Value, ptr *uint64) int {
	var buf [8]byte
	if UNSIGNED_INT_CONVERTER(ts, obj, buf[:], "unsigned long long") == 0 {
		return 0
	}
	*ptr = nativeUint(buf[:])
	return 1
}

// _PyLong_Size_t_Converter is the size_t converter.
func _PyLong_Size_t_Converter(ts *ThreadState, obj Value, ptr *uint) int {
	var buf [bits.UintSize / 8]byte
	if UNSIGNED_INT_CONVERTER(ts, obj, buf[:], "size_t") == 0 {
		return 0
	}
	*ptr = uint(nativeUint(buf[:]))
	return 1
}

// _PyLong_UInt8_Converter is the uint8 converter.
func _PyLong_UInt8_Converter(ts *ThreadState, obj Value, ptr *uint8) int {
	var buf [1]byte
	if UNSIGNED_INT_CONVERTER(ts, obj, buf[:], "uint8_t") == 0 {
		return 0
	}
	*ptr = buf[0]
	return 1
}

// _PyLong_UInt16_Converter is the uint16 converter.
func _PyLong_UInt16_Converter(ts *ThreadState, obj Value, ptr *uint16) int {
	var buf [2]byte
	if UNSIGNED_INT_CONVERTER(ts, obj, buf[:], "uint16_t") == 0 {
		return 0
	}
	*ptr = uint16(nativeUint(buf[:]))
	return 1
}

// _PyLong_UInt32_Converter is the uint32 converter.
func _PyLong_UInt32_Converter(ts *ThreadState, obj Value, ptr *uint32) int {
	var buf [4]byte
	if UNSIGNED_INT_CONVERTER(ts, obj, buf[:], "uint32_t") == 0 {
		return 0
	}
	*ptr = uint32(nativeUint(buf[:]))
	return 1
}

// _PyLong_UInt64_Converter is the uint64 converter.
func _PyLong_UInt64_Converter(ts *ThreadState, obj Value, ptr *uint64) int {
	var buf [8]byte
	if UNSIGNED_INT_CONVERTER(ts, obj, buf[:], "uint64_t") == 0 {
		return 0
	}
	*ptr = nativeUint(buf[:])
	return 1
}

// Int division with remainder, top-level routine

// long_divrem returns the quotient and the remainder of a / b truncated
// towards zero: the quotient has the sign of a*b, the remainder the sign of
// a, so that a = b*div + rem. It raises ZeroDivisionError when b is zero.
// orochi: the division is math/big's (CPython's divrem1 and x_divrem),
// which a signal can interrupt (longWork).
func long_divrem(ts *ThreadState, a, b Value) (pdiv, prem *big.Int, ok bool) {
	if _PyLong_IsZero(b) {
		PyErr_SetString(ts, PyExc_ZeroDivisionError, "division by zero")
		return nil, nil, false
	}
	w := longWork{ts: ts}
	pdiv, prem = w.quoRem(longBig(a), longBig(b))
	return pdiv, prem, !w.failed
}

// Get a C double from an int object.  Rounds to the nearest double,
// using the round-half-to-even rule in the case of a tie.

// _PyLong_Frexp returns x in [0.5, 1.0) and stores e in *e such that
// |a| = x * 2**e rounded to a double, or 0.0 and 0 for a zero; the result
// has the sign of a. orochi: x is taken from the first DBL_MANT_DIG + 2
// bits of a as CPython takes them from its digits.
func _PyLong_Frexp(a Value, e *int64) float64 {
	const DBL_MANT_DIG = 53
	// Correction term for round-half-to-even rounding.  For a digit x,
	// "x + half_even_correction[x & 7]" gives x rounded to the nearest
	// multiple of 4, rounding ties to a multiple of 8.
	half_even_correction := [8]int64{0, -1, -2, 1, 0, -1, 2, 1}

	a_bits := _PyLong_NumBits(a)
	if a_bits == 0 {
		// Special case for 0: significand 0.0, exponent 0.
		*e = 0
		return 0.0
	}

	// Shift the first DBL_MANT_DIG + 2 bits of a into x (shifting left if
	// a_bits <= DBL_MANT_DIG + 2). For correct rounding below, we need the
	// least significant bit of x to be 'sticky' for a right shift: if any
	// of the bits shifted out was nonzero, we set the least significant bit
	// of x.
	var x uint64
	small, b := longValue(a)
	if b == nil {
		u := absUint64(small)
		if a_bits <= DBL_MANT_DIG+2 {
			x = u << (DBL_MANT_DIG + 2 - a_bits)
		} else {
			shift := a_bits - DBL_MANT_DIG - 2
			x = u >> shift
			if u&(1<<shift-1) != 0 {
				x |= 1
			}
		}
	} else {
		m := new(big.Int).Abs(b)
		if a_bits <= DBL_MANT_DIG+2 {
			x = m.Uint64() << (DBL_MANT_DIG + 2 - a_bits)
		} else {
			shift := uint(a_bits - DBL_MANT_DIG - 2)
			x = new(big.Int).Rsh(m, shift).Uint64()
			if m.TrailingZeroBits() < shift {
				x |= 1
			}
		}
	}

	// Round, and convert to double.
	x = uint64(int64(x) + half_even_correction[x&7])
	dx := float64(x)

	// Rescale;  make correction if result is 1.0.
	dx /= 4.0 * (1 << DBL_MANT_DIG)
	if dx == 1.0 {
		dx = 0.5
		a_bits += 1
	}

	*e = a_bits
	if _PyLong_IsNegative(a) {
		return -dx
	}
	return dx
}

// PyLong_AsDouble returns the int v as a float, or -1 with OverflowError.
func PyLong_AsDouble(ts *ThreadState, v Value) float64 {
	const DBL_MAX_EXP = 1024
	if v.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1.0
	}
	if !PyLong_Check(v) {
		PyErr_SetString(ts, PyExc_TypeError, "an integer is required")
		return -1.0
	}
	if small, b := longValue(v); b == nil {
		// Fast path. orochi: Go converts an int64 rounding half to
		// even, as _PyLong_Frexp does; CPython's fast path is for the
		// compact ints, which convert exactly.
		return float64(small)
	}
	var exponent int64
	x := _PyLong_Frexp(v, &exponent)
	if exponent > DBL_MAX_EXP {
		PyErr_SetString(ts, PyExc_OverflowError, "int too large to convert to float")
		return -1.0
	}
	return math.Ldexp(x, int(exponent))
}

// Methods

// long_compare compares the ints a and b: -1, 0 or 1.
func long_compare(a, b Value) int {
	x, xb := longValue(a)
	y, yb := longValue(b)
	if xb == nil && yb == nil {
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	// An int past int64 is beyond every other one: its sign tells.
	if xb == nil && !yb.IsInt64() {
		return -yb.Sign()
	}
	if yb == nil && !xb.IsInt64() {
		return xb.Sign()
	}
	return longBig(a).Cmp(longBig(b))
}

// long_richcompare is int's tp_richcompare.
func long_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if !PyLong_Check(self) || !PyLong_Check(other) {
		return Py_NotImplemented
	}
	var result int
	if Is(self, other) {
		result = 0
	} else {
		result = long_compare(self, other)
	}
	return Py_RETURN_RICHCOMPARE(result, 0, op)
}

// long_hash is hash(int): |v| modulo _PyHASH_MODULUS, with the sign of v,
// and -2 for -1. orochi: CPython reduces the digits one at a time.
func long_hash(ts *ThreadState, v Value) Py_hash_t {
	x, xb := longValue(v)
	if xb == nil {
		return longHashSmall(x)
	}
	h := Py_hash_t(longHashWords(xb.Bits()))
	if xb.Sign() < 0 {
		h = -h
	}
	if h == -1 {
		h = -2
	}
	return h
}

// longHashSmall is long_hash for the int x. An int whose absolute value is
// below the modulus is its own hash (-2 for -1), as long_hash returns a
// compact int without the reduction.
func longHashSmall(x int64) Py_hash_t {
	if -_PyHASH_MODULUS < x && x < _PyHASH_MODULUS {
		if x == -1 {
			return -2
		}
		return Py_hash_t(x)
	}
	h := Py_hash_t(absUint64(x) % _PyHASH_MODULUS)
	if x < 0 {
		h = -h
	}
	if h == -1 {
		h = -2
	}
	return h
}

// _PyLong_Add returns a + b for the ints a and b. orochi: CPython's
// long_add, which takes two ints; long_add below is the slot, which
// CPython names long_add_method.
func _PyLong_Add(ts *ThreadState, a, b Value) Value {
	x, xb := longValue(a)
	y, yb := longValue(b)
	if xb == nil && yb == nil {
		z := x + y
		if (z > x) == (y > 0) {
			return MakeInt(z)
		}
	}
	return longSum(a, b, false)
}

// long_add is int + int.
func long_add(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	return _PyLong_Add(ts, a, b)
}

// _PyLong_Subtract returns a - b for the ints a and b (CPython's long_sub).
func _PyLong_Subtract(ts *ThreadState, a, b Value) Value {
	x, xb := longValue(a)
	y, yb := longValue(b)
	if xb == nil && yb == nil {
		z := x - y
		if (z < x) == (y > 0) {
			return MakeInt(z)
		}
	}
	return longSum(a, b, true)
}

// long_sub is int - int (CPython's long_sub_method).
func long_sub(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	return _PyLong_Subtract(ts, a, b)
}

// _PyLong_Multiply returns a * b for the ints a and b (CPython's
// long_mul).
func _PyLong_Multiply(ts *ThreadState, a, b Value) Value {
	x, xb := longValue(a)
	y, yb := longValue(b)
	if xb == nil && yb == nil {
		// fast path for multiplication that fits in an int64
		hi, lo := bits.Mul64(absUint64(x), absUint64(y))
		negative := (x < 0) != (y < 0)
		if hi == 0 {
			if lo <= math.MaxInt64 {
				z := int64(lo)
				if negative {
					z = -z
				}
				return MakeInt(z)
			}
			if negative && lo == 1<<63 {
				return MakeInt(math.MinInt64)
			}
		}
	}
	if z, ok := longProduct(a, b); ok {
		return z
	}
	// k_mul allocates the digits of both operands.
	if !long_alloc_size(ts, _PyLong_DigitCount(a)+_PyLong_DigitCount(b)) {
		return NULL
	}
	w := longWork{ts: ts}
	z := w.mul(longBig(a), longBig(b))
	if w.failed {
		return NULL
	}
	return PyLong_FromBig(z)
}

// long_mul is int * int (CPython's long_mul_method).
func long_mul(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	return _PyLong_Multiply(ts, a, b)
}

// The / and % operators are now defined in terms of divmod().
// The expression a mod b has the value a - b*floor(a/b).
// The long_divrem function gives the remainder after division of
// |a| by |b|, with the sign of a.  This is also expressed
// as a - b*trunc(a/b), if trunc truncates towards zero.
// Some examples:
//
//	 a           b      a rem b         a mod b
//	 13          10      3               3
//	-13          10     -3               7
//	 13         -10      3              -7
//	-13         -10     -3              -3
//
// So, to get from rem to mod, we have to add b if a and b
// have different signs.  We then subtract one from the 'div'
// part of the outcome to keep the invariant intact.

// l_divmod computes *pdiv, *pmod = divmod(v, w). nil can be passed for pdiv
// or pmod, in which case that part of the result is simply thrown away. It
// returns 0, or -1 with an exception.
func l_divmod(ts *ThreadState, v, w Value, pdiv, pmod *Value) int {
	x, xb := longValue(v)
	y, yb := longValue(w)
	if xb == nil && yb == nil && y != 0 && !(x == math.MinInt64 && y == -1) {
		// Fast path for ints that fit in an int64 (CPython's
		// fast_floor_div and fast_mod, for single-digit ints).
		div, mod := x/y, x%y
		if mod != 0 && (mod < 0) != (y < 0) {
			div--
			mod += y
		}
		if pdiv != nil {
			*pdiv = MakeInt(div)
		}
		if pmod != nil {
			*pmod = MakeInt(mod)
		}
		return 0
	}
	if !_PyLong_IsZero(w) && longDivmod(v, w, pdiv, pmod) {
		return 0
	}
	div, mod, ok := long_divrem(ts, v, w)
	if !ok {
		return -1
	}
	if mod.Sign() < 0 && _PyLong_IsPositive(w) || mod.Sign() > 0 && _PyLong_IsNegative(w) {
		mod.Add(mod, longBig(w))
		div.Sub(div, bigOne)
	}
	if pdiv != nil {
		*pdiv = PyLong_FromBig(div)
	}
	if pmod != nil {
		*pmod = PyLong_FromBig(mod)
	}
	return 0
}

// l_mod computes *pmod = v % w. It returns 0, or -1 with an exception.
func l_mod(ts *ThreadState, v, w Value, pmod *Value) int {
	return l_divmod(ts, v, w, nil, pmod)
}

// long_div is int // int.
func long_div(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	var div Value
	if l_divmod(ts, a, b, &div, nil) < 0 {
		return NULL
	}
	return div
}

// PyLong/PyLong -> float, with correctly rounded result.

// long_true_divide is int / int, correctly rounded.
func long_true_divide(ts *ThreadState, v, w Value) Value {
	const (
		DBL_MANT_DIG = 53
		DBL_MAX_EXP  = 1024
		DBL_MIN_EXP  = -1021
	)
	if !PyLong_Check(v) || !PyLong_Check(w) {
		return Py_NotImplemented
	}
	a, b := v, w

	// Method in a nutshell:
	//
	//   0. reduce to case a, b > 0; filter out obvious underflow/overflow
	//   1. choose a suitable integer 'shift'
	//   2. use integer arithmetic to compute x = floor(2**-shift*a/b)
	//   3. adjust x for correct rounding
	//   4. convert x to a double dx with the same value
	//   5. return ldexp(dx, shift).
	//
	// In more detail:
	//
	// 0. For any a, a/0 raises ZeroDivisionError; for nonzero b, 0/b
	// returns either 0.0 or -0.0, depending on the sign of b.  For a and
	// b both nonzero, ignore signs of a and b, and add the sign back in
	// at the end.  Now write a_bits and b_bits for the bit lengths of a
	// and b respectively (that is, a_bits = 1 + floor(log_2(a)); likewise
	// for b).  Then
	//
	//    2**(a_bits - b_bits - 1) < a/b < 2**(a_bits - b_bits + 1).
	//
	// So if a_bits - b_bits > DBL_MAX_EXP then a/b > 2**DBL_MAX_EXP and
	// so overflows.  Similarly, if a_bits - b_bits < DBL_MIN_EXP -
	// DBL_MANT_DIG - 1 then a/b underflows to 0.  With these cases out of
	// the way, we can assume that
	//
	//    DBL_MIN_EXP - DBL_MANT_DIG - 1 <= a_bits - b_bits <= DBL_MAX_EXP.
	//
	// 1. The integer 'shift' is chosen so that x has the right number of
	// bits for a double, plus two or three extra bits that will be used
	// in the rounding decisions.  Writing a_bits and b_bits for the
	// number of significant bits in a and b respectively, a
	// straightforward formula for shift is:
	//
	//    shift = a_bits - b_bits - DBL_MANT_DIG - 2
	//
	// This is fine in the usual case, but if a/b is smaller than the
	// smallest normal float then it can lead to double rounding on an
	// IEEE 754 platform, giving incorrectly rounded results.  So we
	// adjust the formula slightly.  The actual formula used is:
	//
	//     shift = MAX(a_bits - b_bits, DBL_MIN_EXP) - DBL_MANT_DIG - 2
	//
	// 2. The quantity x is computed by first shifting a (left -shift bits
	// if shift <= 0, right shift bits if shift > 0) and then dividing by
	// b.  For both the shift and the division, we keep track of whether
	// the result is inexact, in a flag 'inexact'; this information is
	// needed at the rounding stage.
	//
	// With the choice of shift above, together with our assumption that
	// a_bits - b_bits >= DBL_MIN_EXP - DBL_MANT_DIG - 1, it follows
	// that x >= 1.
	//
	// 3. Now x * 2**shift <= a/b < (x+1) * 2**shift.  We want to replace
	// this with an exactly representable float of the form
	//
	//    round(x/2**extra_bits) * 2**(extra_bits+shift).
	//
	// For float representability, we need x/2**extra_bits <
	// 2**DBL_MANT_DIG and extra_bits + shift >= DBL_MIN_EXP -
	// DBL_MANT_DIG.  This translates to the condition:
	//
	//    extra_bits >= MAX(x_bits, DBL_MIN_EXP - shift) - DBL_MANT_DIG
	//
	// To round, we just modify the bottom digit of x in-place; this can
	// end up giving a digit with value > PyLONG_MASK, but that's not a
	// problem since digits can hold values up to 2*PyLONG_MASK+1.
	//
	// With the original choices for shift above, extra_bits will always
	// be 2 or 3.  Then rounding under the round-half-to-even rule, we
	// round up iff the most significant of the extra bits is 1, and
	// either: (a) the computation of x in step 2 had an inexact result,
	// or (b) at least one other of the extra bits is 1, or (c) the least
	// significant bit of x (above those to be rounded) is 1.
	//
	// 4. Conversion to a double is straightforward; all floating-point
	// operations involved in the conversion are exact, so there's no
	// danger of rounding errors.
	//
	// 5. Use ldexp(x, shift) to compute x*2**shift, the final result.
	// The result will always be exactly representable as a double, except
	// in the case that it overflows.  To avoid dependence on the exact
	// behaviour of ldexp on overflow, we check for overflow before
	// applying ldexp.  The result of ldexp is adjusted for sign before
	// returning.
	//
	// orochi: x fits in a uint64 (it has at most DBL_MANT_DIG + 3 bits),
	// which stands for CPython's digits of x; the shift and the division
	// are math/big's.

	// Reduce to case where a and b are both positive.
	negate := _PyLong_IsNegative(a) != _PyLong_IsNegative(b)
	signed := func(result float64) Value {
		if negate {
			return PyFloat_FromDouble(-result)
		}
		return PyFloat_FromDouble(result)
	}
	if _PyLong_IsZero(b) {
		PyErr_SetString(ts, PyExc_ZeroDivisionError, "division by zero")
		return NULL
	}
	if _PyLong_IsZero(a) {
		// underflow_or_zero
		return signed(0.0)
	}
	a_bits := _PyLong_NumBits(a)
	b_bits := _PyLong_NumBits(b)

	// Fast path for a and b small (exactly representable in a double).
	// Relies on floating-point division being correctly rounded; results
	// may be subject to double rounding on x86 machines that operate with
	// the x87 FPU set to 64-bit precision.
	a_is_small := a_bits <= DBL_MANT_DIG
	b_is_small := b_bits <= DBL_MANT_DIG
	if a_is_small && b_is_small {
		x, _ := longValue(a)
		y, _ := longValue(b)
		da := float64(absUint64(x))
		db := float64(absUint64(y))
		return signed(da / db)
	}

	// Catch obvious cases of underflow and overflow
	diff := a_bits - b_bits
	// Now diff = a_bits - b_bits.
	if diff > DBL_MAX_EXP {
		goto overflow
	} else if diff < DBL_MIN_EXP-DBL_MANT_DIG-1 {
		// underflow_or_zero
		return signed(0.0)
	}

	{
		// Choose value for shift; see comments for step 1 above.
		shift := max(diff, DBL_MIN_EXP) - DBL_MANT_DIG - 2

		inexact := false

		// x = abs(a * 2**-shift)
		absA := new(big.Int).Abs(longBig(a))
		x := new(big.Int)
		if shift <= 0 {
			x.Lsh(absA, uint(-shift))
		} else {
			x.Rsh(absA, uint(shift))
			// set inexact if any of the bits shifted out is nonzero
			if absA.TrailingZeroBits() < uint(shift) {
				inexact = true
			}
		}

		// x //= b. If the remainder is nonzero, set inexact.
		rem := new(big.Int)
		x.QuoRem(x, new(big.Int).Abs(longBig(b)), rem)
		if rem.Sign() != 0 {
			inexact = true
		}
		x_bits := int64(x.BitLen())

		// The number of extra bits that have to be rounded away.
		extra_bits := max(x_bits, DBL_MIN_EXP-shift) - DBL_MANT_DIG

		// Round by directly modifying the low digit of x.
		mask := uint64(1) << (extra_bits - 1)
		low := x.Uint64()
		if inexact {
			low |= 1
		}
		if low&mask != 0 && low&(3*mask-1) != 0 {
			low += mask
		}
		low &^= 2*mask - 1

		// Convert x to a double dx; the conversion is exact.
		dx := float64(low)

		// Check whether ldexp result will overflow a double.
		if shift+x_bits >= DBL_MAX_EXP &&
			(shift+x_bits > DBL_MAX_EXP || dx == math.Ldexp(1.0, int(x_bits))) {
			goto overflow
		}
		return signed(math.Ldexp(dx, int(shift)))
	}

overflow:
	PyErr_SetString(ts, PyExc_OverflowError, "integer division result too large for a float")
	return NULL
}

// long_mod is int % int.
func long_mod(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	var mod Value
	if l_mod(ts, a, b, &mod) < 0 {
		return NULL
	}
	return mod
}

// long_divmod is divmod(int, int).
func long_divmod(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	var div, mod Value
	if l_divmod(ts, a, b, &div, &mod) < 0 {
		return NULL
	}
	return PyTuple_Pack(div, mod)
}

// Compute an inverse to a modulo n, or raise ValueError if a is not
// invertible modulo n. Assumes n is positive. The inverse returned
// is whatever falls out of the extended Euclidean algorithm: it may
// be either positive or negative, but will be smaller than n in
// absolute value.
//
// Pure Python equivalent for long_invmod:
//
//	def invmod(a, n):
//	    b, c = 1, 0
//	    while n:
//	        q, r = divmod(a, n)
//	        a, b, c, n = n, c, b - q*c, r
//
//	    # at this point a is the gcd of the original inputs
//	    if a == 1:
//	        return b
//	    raise ValueError("Not invertible")
//
// orochi: the inverse is math/big's, in [0, n); long_pow reduces CPython's
// modulo n, which gives the same.
func long_invmod(ts *ThreadState, a, n Value) Value {
	w := longWork{ts: ts}
	inv := w.modInverse(longBig(a), longBig(n))
	if w.failed {
		return NULL
	}
	if inv == nil {
		// a != 1; we don't have an inverse.
		PyErr_SetString(ts, PyExc_ValueError, "base is not invertible for the given modulus")
		return NULL
	}
	// a == 1; b gives an inverse modulo n
	return PyLong_FromBig(inv)
}

// long_pow is pow(v, w, x) for the ints v and w and the int or None x.
func long_pow(ts *ThreadState, v, w, x Value) Value {
	// a, b, c = v, w, x
	if !PyLong_Check(v) || !PyLong_Check(w) {
		return Py_NotImplemented
	}
	a, b := v, w
	var c Value
	if PyLong_Check(x) {
		c = x
	} else if Is(x, Py_None) {
		c = NULL
	} else {
		return Py_NotImplemented
	}
	negativeOutput := false // if x<0 return negative output

	if _PyLong_IsNegative(b) && c.IsNULL() {
		// if exponent is negative and there's no modulus:
		//        return a float.  This works because we know
		//        that this calls float_pow() which converts its
		//        arguments to double.
		// orochi: float_pow is PyFloat_Type's nb_power.
		return float_pow(ts, v, w, x)
	}

	if !c.IsNULL() {
		// if modulus == 0:
		//        raise ValueError()
		if _PyLong_IsZero(c) {
			PyErr_SetString(ts, PyExc_ValueError, "pow() 3rd argument cannot be 0")
			return NULL
		}

		// if modulus < 0:
		//        negativeOutput = True
		//        modulus = -modulus
		if _PyLong_IsNegative(c) {
			negativeOutput = true
			c = long_neg(ts, c)
		}

		// if modulus == 1:
		//        return 0
		if small, cb := longValue(c); cb == nil && small == 1 {
			return PyLong_FromLong(0)
		}

		// if exponent is negative, negate the exponent and
		// replace the base with a modular inverse
		if _PyLong_IsNegative(b) {
			b = long_neg(ts, b)
			temp := long_invmod(ts, a, c)
			if temp.IsNULL() {
				return NULL
			}
			a = temp
		}

		// Reduce base by modulus in some cases:
		// 1. If base < 0.  Forcing the base non-negative makes things easier.
		// 2. If base is obviously larger than the modulus.  The "small
		//    exponent" case later can multiply directly by base repeatedly,
		//    while the "large exponent" case multiplies directly by base 31
		//    times.  It can be unboundedly faster to multiply by
		//    base % modulus instead.
		// We could _always_ do this reduction, but l_mod() isn't cheap,
		// so we only do it when it buys something.
		if _PyLong_IsNegative(a) || _PyLong_DigitCount(a) > _PyLong_DigitCount(c) {
			var temp Value
			if l_mod(ts, a, c, &temp) < 0 {
				return NULL
			}
			a = temp
		}
	}

	// At this point a, b, and c are guaranteed non-negative UNLESS
	// c is NULL, in which case a may be negative.

	// orochi: the exponentiation is math/big's (CPython's is the
	// left-to-right binary exponentiation of HAC Algorithm 14.79, or for
	// exponents past HUGE_EXP_CUTOFF bits the k-ary sliding window
	// exponentiation of HAC Algorithm 14.85), with a fast path for an
	// int64 result. Without a modulus, a result past maxLongBits raises
	// MemoryError, as CPython's allocation of its digits fails.
	work := longWork{ts: ts}
	var z *big.Int
	if !c.IsNULL() {
		z = work.powMod(longBig(a), longBig(b), longBig(c))
	} else {
		nbits := 0.0
		base, bb := longValue(a)
		exp, eb := longValue(b)
		if bb == nil && eb == nil {
			if r, ok := powInt64(base, exp); ok {
				return MakeInt(r)
			}
		}
		if _PyLong_NumBits(a) > 1 {
			// |a| >= 2: the result has about exp * log2(|a|) bits.
			var e int64
			m := _PyLong_Frexp(a, &e)
			if eb != nil {
				return PyErr_NoMemory(ts)
			}
			if nbits = float64(exp) * (float64(e) + math.Log2(math.Abs(m))); nbits > maxLongBits || allocTooLarge(int(nbits/8)) {
				return PyErr_NoMemory(ts)
			}
		}
		z = work.pow(longBig(a), longBig(b), nbits)
	}
	if work.failed {
		return NULL
	}

	if negativeOutput && z.Sign() != 0 {
		z.Sub(z, longBig(c))
	}
	return PyLong_FromBig(z)
}

// powInt64 returns base**exp for exp >= 0 when it fits in an int64.
func powInt64(base, exp int64) (int64, bool) {
	result := int64(1)
	for {
		if exp&1 != 0 {
			r, ok := mulInt64(result, base)
			if !ok {
				return 0, false
			}
			result = r
		}
		exp >>= 1
		if exp == 0 {
			return result, true
		}
		b, ok := mulInt64(base, base)
		if !ok {
			return 0, false
		}
		base = b
	}
}

// mulInt64 returns x * y when it fits in an int64.
func mulInt64(x, y int64) (int64, bool) {
	hi, lo := bits.Mul64(absUint64(x), absUint64(y))
	negative := (x < 0) != (y < 0)
	if hi != 0 {
		return 0, false
	}
	if lo <= math.MaxInt64 {
		if negative {
			return -int64(lo), true
		}
		return int64(lo), true
	}
	if negative && lo == 1<<63 {
		return math.MinInt64, true
	}
	return 0, false
}

// long_invert is ~int.
func long_invert(ts *ThreadState, v Value) Value {
	// Implement ~x as -(x+1)
	x, xb := longValue(v)
	if xb == nil {
		return MakeInt(^x)
	}
	return PyLong_FromBig(new(big.Int).Not(xb))
}

// long_neg is -int (CPython's long_neg_method).
func long_neg(ts *ThreadState, v Value) Value {
	x, xb := longValue(v)
	if xb == nil && x != math.MinInt64 {
		return MakeInt(-x)
	}
	return PyLong_FromBig(new(big.Int).Neg(longBig(v)))
}

// long_abs is abs(int) (CPython's long_abs_method).
func long_abs(ts *ThreadState, v Value) Value {
	if _PyLong_IsNegative(v) {
		return long_neg(ts, v)
	}
	return long_long(ts, v)
}

// long_bool is bool(int).
func long_bool(ts *ThreadState, v Value) int {
	return boolInt(!_PyLong_IsZero(v))
}

// long_rshift1 returns a >> shiftby, which is nonnegative. orochi:
// CPython shifts its digits by PyLong_SHIFT*wordshift + remshift bits; here
// an int64 shifts arithmetically and math/big's shift rounds towards
// negative infinity, as Python's >> does.
func long_rshift1(ts *ThreadState, a Value, shiftby int64) Value {
	x, xb := longValue(a)
	if xb == nil {
		// Fast path for small a.
		if shiftby >= 64 {
			if x < 0 {
				return MakeInt(-1)
			}
			return MakeInt(0)
		}
		return MakeInt(x >> shiftby)
	}
	if shiftby >= int64(xb.BitLen()) {
		// Shifting all the bits of 'a' out gives either -1 or 0.
		if xb.Sign() < 0 {
			return MakeInt(-1)
		}
		return MakeInt(0)
	}
	if z, ok := longShiftRight(a, shiftby); ok {
		return z
	}
	return PyLong_FromBig(new(big.Int).Rsh(xb, uint(shiftby)))
}

// long_rshift is int >> int.
func long_rshift(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	if _PyLong_IsNegative(b) {
		PyErr_SetString(ts, PyExc_ValueError, "negative shift count")
		return NULL
	}
	if _PyLong_IsZero(a) {
		return PyLong_FromLong(0)
	}
	var shiftby int64
	if PyLong_AsInt64(ts, b, &shiftby) < 0 {
		if !PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return NULL
		}
		PyErr_Clear(ts)
		if _PyLong_IsNegative(a) {
			return PyLong_FromLong(-1)
		}
		return PyLong_FromLong(0)
	}
	return _PyLong_Rshift(ts, a, shiftby)
}

// _PyLong_Rshift returns a >> shiftby.
func _PyLong_Rshift(ts *ThreadState, a Value, shiftby int64) Value {
	if _PyLong_IsZero(a) {
		return PyLong_FromLong(0)
	}
	return long_rshift1(ts, a, shiftby)
}

// long_lshift1 returns a << (PyLong_SHIFT*wordshift + remshift). orochi:
// the shift is an int64's or math/big's; CPython's long_alloc of the
// result's digits raises the errors of long_alloc_size.
func long_lshift1(ts *ThreadState, a Value, wordshift, remshift int64) Value {
	shift := wordshift*PyLong_SHIFT + remshift
	x, xb := longValue(a)
	if xb == nil && shift < 63 {
		z := x << shift
		if z>>shift == x {
			return MakeInt(z)
		}
	}
	if z, ok := longShiftLeft(a, shift); ok {
		return z
	}
	oldsize := _PyLong_DigitCount(a)
	newsize := oldsize + wordshift
	if remshift != 0 {
		newsize++
	}
	if !long_alloc_size(ts, newsize) {
		return NULL
	}
	return PyLong_FromBig(new(big.Int).Lsh(longBig(a), uint(shift)))
}

// long_lshift is int << int (CPython's long_lshift_method).
func long_lshift(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	if _PyLong_IsNegative(b) {
		PyErr_SetString(ts, PyExc_ValueError, "negative shift count")
		return NULL
	}
	if _PyLong_IsZero(a) {
		return PyLong_FromLong(0)
	}
	var shiftby int64
	if PyLong_AsInt64(ts, b, &shiftby) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			PyErr_SetString(ts, PyExc_OverflowError, "too many digits in integer")
		}
		return NULL
	}
	return long_lshift_int64(ts, a, shiftby)
}

// long_lshift_int64 returns a << shiftby.
func long_lshift_int64(ts *ThreadState, a Value, shiftby int64) Value {
	if _PyLong_IsZero(a) {
		return PyLong_FromLong(0)
	}
	wordshift := shiftby / PyLong_SHIFT
	remshift := shiftby % PyLong_SHIFT
	return long_lshift1(ts, a, wordshift, remshift)
}

// _PyLong_Lshift returns a << shiftby.
func _PyLong_Lshift(ts *ThreadState, a Value, shiftby int64) Value {
	return long_lshift_int64(ts, a, shiftby)
}

// Bitwise and/xor/or operations. orochi: CPython's long_bitwise works on
// the two's complement of its digits; math/big's And, Xor and Or work on
// the two's complement of their operands too.

// long_and is int & int.
func long_and(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	x, xb := longValue(a)
	y, yb := longValue(b)
	if xb == nil && yb == nil {
		return MakeInt(x & y)
	}
	if z, ok := longBits('&', a, b); ok {
		return z
	}
	return PyLong_FromBig(new(big.Int).And(longBig(a), longBig(b)))
}

// long_xor is int ^ int.
func long_xor(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	x, xb := longValue(a)
	y, yb := longValue(b)
	if xb == nil && yb == nil {
		return MakeInt(x ^ y)
	}
	if z, ok := longBits('^', a, b); ok {
		return z
	}
	return PyLong_FromBig(new(big.Int).Xor(longBig(a), longBig(b)))
}

// long_or is int | int.
func long_or(ts *ThreadState, a, b Value) Value {
	if !PyLong_Check(a) || !PyLong_Check(b) {
		return Py_NotImplemented
	}
	x, xb := longValue(a)
	y, yb := longValue(b)
	if xb == nil && yb == nil {
		return MakeInt(x | y)
	}
	if z, ok := longBits('|', a, b); ok {
		return z
	}
	return PyLong_FromBig(new(big.Int).Or(longBig(a), longBig(b)))
}

// long_long is +int: the int itself, or an exact int of a subclass's value.
func long_long(ts *ThreadState, v Value) Value {
	if PyLong_CheckExact(v) {
		return v
	}
	return _PyLong_Copy(v)
}

// _PyLong_GCD returns the greatest common divisor of the ints aarg and
// barg, which is not negative. orochi: CPython's Lehmer's algorithm is
// math/big's GCD, or longWork's for large ints, after the Euclidean algorithm
// for ints that fit in an int64.
func _PyLong_GCD(ts *ThreadState, aarg, barg Value) Value {
	x, xb := longValue(aarg)
	y, yb := longValue(barg)
	if xb == nil && yb == nil {
		// usual Euclidean algorithm for longs
		ux, uy := absUint64(x), absUint64(y)
		for uy != 0 {
			ux, uy = uy, ux%uy
		}
		return PyLong_FromUnsignedLongLong(ux)
	}
	a := new(big.Int).Abs(longBig(aarg))
	b := new(big.Int).Abs(longBig(barg))
	w := longWork{ts: ts}
	g, _ := w.gcd(a, b, false)
	if w.failed {
		return NULL
	}
	return PyLong_FromBig(g)
}

// long_float is float(int).
func long_float(ts *ThreadState, v Value) Value {
	result := PyLong_AsDouble(ts, v)
	if result == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyFloat_FromDouble(result)
}

// longNewParser is the parser of int.__new__.
var longNewParser = _PyArg_Parser{keywords: []string{"", "base"}, fname: "int"}

// long_new is int.__new__(type, x=0, /, base=10).
func long_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	nargs := len(args.ObItem)
	var x, obase Value
	if !_PyArg_UnpackKeywordsTo(ts, &longNewParser, args.ObItem, nargs, kwargs, nil,
		0, 2, 0, &x, &obase) {
		return NULL
	}
	return long_new_impl(ts, typ, x, obase)
}

// long_new_impl is int(x, base) for the type typ; x and obase are NULL when
// not given.
func long_new_impl(ts *ThreadState, typ *TypeObject, x, obase Value) Value {
	if typ != &PyLong_Type {
		return long_subtype_new(ts, typ, x, obase) // Wimp out
	}
	if x.IsNULL() {
		if !obase.IsNULL() {
			PyErr_SetString(ts, PyExc_TypeError, "int() missing string argument")
			return NULL
		}
		return PyLong_FromLong(0)
	}
	// default base and limit, forward to standard implementation
	if obase.IsNULL() {
		return PyNumber_Long(ts, x)
	}

	base := PyNumber_AsSsize_t(ts, obase, nil)
	if base == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if (base != 0 && base < 2) || base > 36 {
		PyErr_SetString(ts, PyExc_ValueError, "int() base must be >= 2 and <= 36, or 0")
		return NULL
	}

	if PyUnicode_Check(x) {
		return PyLong_FromUnicodeObject(ts, x, base)
	} else if PyByteArray_Check(x) || PyBytes_Check(x) {
		// orochi: C's string is str here; the bytes of a bytearray are a
		// copy.
		var str string
		if PyByteArray_Check(x) {
			str = string(PyByteArray_AS_STRING(x))
		} else {
			str = PyBytes_AS_STRING(x)
		}
		return _PyLong_FromBytes(ts, str, base)
	}
	PyErr_SetString(ts, PyExc_TypeError, "int() can't convert non-string with explicit base")
	return NULL
}

// Wimpy, slow approach to tp_new calls for subtypes of int:
// first create a regular int from whatever arguments we got,
// then allocate a subtype instance and initialize it from
// the regular int.  The regular int is then thrown away.

// long_subtype_new is int(x, base) for the subclass typ of int.
func long_subtype_new(ts *ThreadState, typ *TypeObject, x, obase Value) Value {
	tmp := long_new_impl(ts, &PyLong_Type, x, obase)
	if tmp.IsNULL() {
		return NULL
	}
	n := _PyLong_DigitCount(tmp)
	// Fast operations for single digit integers (including zero)
	// assume that there is always at least one digit present.
	if n == 0 {
		n = 1
	}
	newobj := PyType_GenericAlloc(ts, typ, int(n)) // type->tp_alloc
	if newobj.IsNULL() {
		return NULL
	}
	o := asLong(newobj)
	o.small, o.big = longValue(tmp)
	return newobj
}

// int___getnewargs__ is int.__getnewargs__().
func int___getnewargs__(ts *ThreadState, self Value) Value {
	return int___getnewargs___impl(ts, self)
}

func int___getnewargs___impl(ts *ThreadState, self Value) Value {
	return PyTuple_Pack(_PyLong_Copy(self))
}

// long_get0 is the getter of int.imag.
func long_get0(ts *ThreadState, self Value, context any) Value {
	return PyLong_FromLong(0)
}

// long_get1 is the getter of int.denominator.
func long_get1(ts *ThreadState, self Value, ignored any) Value {
	return PyLong_FromLong(1)
}

// orochi: int.__format__ (int___format___impl) is
// _PyLong_FormatAdvancedWriter of Python/formatter_unicode.c, which another
// file translates.

// Return a pair (q, r) such that a = b * q + r, and
// abs(r) <= abs(b)/2, with equality possible only if q is even.
// In other words, q == a / b, rounded to the nearest integer using
// round-half-to-even.

// _PyLong_DivmodNear returns (q, r) as described above for the ints a and b.
func _PyLong_DivmodNear(ts *ThreadState, a, b Value) Value {
	// Equivalent Python code:
	//
	//   def divmod_near(a, b):
	//       q, r = divmod(a, b)
	//       # round up if either r / b > 0.5, or r / b == 0.5 and q is odd.
	//       # The expression r / b > 0.5 is equivalent to 2 * r > b if b is
	//       # positive, 2 * r < b if b negative.
	//       greater_than_half = 2*r > b if b > 0 else 2*r < b
	//       exactly_half = 2*r == b
	//       if greater_than_half or exactly_half and q % 2 == 1:
	//           q += 1
	//           r -= b
	//       return q, r
	if !PyLong_Check(a) || !PyLong_Check(b) {
		PyErr_SetString(ts, PyExc_TypeError, "non-integer arguments in division")
		return NULL
	}

	// Do a and b have different signs?  If so, quotient is negative.
	quo_is_neg := _PyLong_IsNegative(a) != _PyLong_IsNegative(b)

	quo, rem, ok := long_divrem(ts, a, b)
	if !ok {
		return NULL
	}

	// compare twice the remainder with the divisor, to see
	// if we need to adjust the quotient and remainder
	twice_rem := new(big.Int).Lsh(rem, 1)
	if quo_is_neg {
		twice_rem.Neg(twice_rem)
	}
	bb := longBig(b)
	cmp := twice_rem.Cmp(bb)

	quo_is_odd := quo.Bit(0) != 0
	if (_PyLong_IsNegative(b) && cmp < 0 || !_PyLong_IsNegative(b) && cmp > 0) || (cmp == 0 && quo_is_odd) {
		// fix up quotient
		if quo_is_neg {
			quo.Sub(quo, bigOne)
		} else {
			quo.Add(quo, bigOne)
		}
		// and remainder
		if quo_is_neg {
			rem.Add(rem, bb)
		} else {
			rem.Sub(rem, bb)
		}
	}
	return PyTuple_Pack(PyLong_FromBig(quo), PyLong_FromBig(rem))
}

// int___round__ is int.__round__(ndigits=None, /).
func int___round__(ts *ThreadState, self Value, args []Value) Value {
	o_ndigits := Py_None
	if !_PyArg_CheckPositional(ts, "__round__", len(args), 0, 1) {
		return NULL
	}
	if len(args) >= 1 {
		o_ndigits = args[0]
	}
	return int___round___impl(ts, self, o_ndigits)
}

func int___round___impl(ts *ThreadState, self, o_ndigits Value) Value {
	// To round an integer m to the nearest 10**n (n positive), we make use of
	// the divmod_near operation, defined by:
	//
	//   divmod_near(a, b) = (q, r)
	//
	// where q is the nearest integer to the quotient a / b (the
	// nearest even integer in the case of a tie) and r == a - q * b.
	// Hence q * b = a - r is the nearest multiple of b to a,
	// preferring even multiples in the case of a tie.
	//
	// So the nearest multiple of 10**n to m is:
	//
	//   m - divmod_near(m, 10**n)[1].
	if Is(o_ndigits, Py_None) {
		return long_long(ts, self)
	}

	ndigits := _PyNumber_Index(ts, o_ndigits)
	if ndigits.IsNULL() {
		return NULL
	}

	// if ndigits >= 0 then no rounding is necessary; return self unchanged
	if !_PyLong_IsNegative(ndigits) {
		return long_long(ts, self)
	}

	// result = self - divmod_near(self, 10 ** -ndigits)[1]
	ndigits = long_neg(ts, ndigits)

	result := PyLong_FromLong(10)
	result = long_pow(ts, result, ndigits, Py_None)
	if result.IsNULL() {
		return NULL
	}

	result = _PyLong_DivmodNear(ts, self, result)
	if result.IsNULL() {
		return NULL
	}

	return _PyLong_Subtract(ts, self, asTuple(result).ObItem[1])
}

// int___sizeof__ is int.__sizeof__().
func int___sizeof__(ts *ThreadState, self Value) Value {
	_return_value := int___sizeof___impl(ts, self)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(_return_value)
}

func int___sizeof___impl(ts *ThreadState, self Value) int {
	// using Py_MAX(..., 1) because we always allocate space for at least
	// one digit, even though the integer zero has a digit count of 0
	ndigits := max(int(_PyLong_DigitCount(self)), 1)
	return Py_TYPE(self).TpBasicsize + Py_TYPE(self).TpItemsize*ndigits
}

// int_bit_length is int.bit_length().
func int_bit_length(ts *ThreadState, self Value) Value {
	return int_bit_length_impl(ts, self)
}

func int_bit_length_impl(ts *ThreadState, self Value) Value {
	nbits := _PyLong_NumBits(self)
	return PyLong_FromInt64(nbits)
}

// int_bit_count is int.bit_count().
func int_bit_count(ts *ThreadState, self Value) Value {
	return int_bit_count_impl(ts, self)
}

func int_bit_count_impl(ts *ThreadState, self Value) Value {
	small, b := longValue(self)
	var bit_count int64
	if b == nil {
		bit_count = int64(bits.OnesCount64(absUint64(small)))
	} else {
		for _, w := range b.Bits() {
			bit_count += int64(bits.OnesCount(uint(w)))
		}
	}
	return PyLong_FromInt64(bit_count)
}

// int_as_integer_ratio is int.as_integer_ratio().
func int_as_integer_ratio(ts *ThreadState, self Value) Value {
	return int_as_integer_ratio_impl(ts, self)
}

func int_as_integer_ratio_impl(ts *ThreadState, self Value) Value {
	numerator := long_long(ts, self)
	if numerator.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(numerator, _PyLong_GetOne())
}

// intToBytesParser is the parser of int.to_bytes.
var intToBytesParser = _PyArg_Parser{keywords: []string{"length", "byteorder", "signed"}, fname: "to_bytes"}

// int_to_bytes is int.to_bytes(length=1, byteorder='big', *, signed=False).
func int_to_bytes(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args)
	length := 1
	var byteorder Value
	is_signed := 0
	var argsbuf [3]Value
	if !_PyArg_UnpackKeywordsTo(ts, &intToBytesParser, args, nargs, nil, kwnames,
		0, 2, 0, &argsbuf[0], &argsbuf[1], &argsbuf[2]) {
		return NULL
	}
	if noptargs != 0 {
		if !argsbuf[0].IsNULL() {
			ival := -1
			iobj := _PyNumber_Index(ts, argsbuf[0])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			if ival < 0 {
				PyErr_SetString(ts, PyExc_ValueError,
					"length cannot be negative")
				return NULL
			}
			length = ival
			noptargs--
		}
		if noptargs != 0 && !argsbuf[1].IsNULL() {
			if !PyUnicode_Check(argsbuf[1]) {
				_PyArg_BadArgument(ts, "to_bytes", "argument 'byteorder'", "str", argsbuf[1])
				return NULL
			}
			byteorder = argsbuf[1]
			noptargs--
		}
		// skip_optional_pos:
		if noptargs != 0 {
			is_signed = PyObject_IsTrue(ts, argsbuf[2])
			if is_signed < 0 {
				return NULL
			}
		}
	}
	return int_to_bytes_impl(ts, self, length, byteorder, is_signed != 0)
}

func int_to_bytes_impl(ts *ThreadState, self Value, length int, byteorder Value, is_signed bool) Value {
	var little_endian bool
	if byteorder.IsNULL() {
		little_endian = false
	} else if _PyUnicode_Equal(asStr(byteorder), _Py_ID.little) {
		little_endian = true
	} else if _PyUnicode_Equal(asStr(byteorder), _Py_ID.big) {
		little_endian = false
	} else {
		PyErr_SetString(ts, PyExc_ValueError, "byteorder must be either 'little' or 'big'")
		return NULL
	}

	// orochi: PyBytes_FromStringAndSize(NULL, length)'s size check, and
	// MemoryError past maxLongBits (see maxLongBits) where CPython's
	// allocation fails.
	if length > maxSsize-33 { // PY_SSIZE_T_MAX - (offsetof(PyBytesObject, ob_sval) + 1)
		PyErr_SetString(ts, PyExc_OverflowError, "byte string is too large")
		return NULL
	}
	if int64(length) > maxLongBits/8 {
		return PyErr_NoMemory(ts)
	}
	bytes := make([]byte, length)

	if _PyLong_AsByteArray(ts, self, bytes, little_endian, is_signed, true) < 0 {
		return NULL
	}

	return bytesFromSlice(bytes)
}

// intFromBytesParser is the parser of int.from_bytes.
var intFromBytesParser = _PyArg_Parser{keywords: []string{"bytes", "byteorder", "signed"}, fname: "from_bytes"}

// int_from_bytes is the class method int.from_bytes(bytes, byteorder='big',
// *, signed=False).
func int_from_bytes(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 1
	var bytes_obj, byteorder Value
	is_signed := 0
	var argsbuf [3]Value
	if !_PyArg_UnpackKeywordsTo(ts, &intFromBytesParser, args, nargs, nil, kwnames,
		1, 2, 0, &argsbuf[0], &argsbuf[1], &argsbuf[2]) {
		return NULL
	}
	bytes_obj = argsbuf[0]
	if noptargs != 0 && !argsbuf[1].IsNULL() {
		if !PyUnicode_Check(argsbuf[1]) {
			_PyArg_BadArgument(ts, "from_bytes", "argument 'byteorder'", "str", argsbuf[1])
			return NULL
		}
		byteorder = argsbuf[1]
		noptargs--
	}
	// skip_optional_pos:
	if noptargs != 0 {
		is_signed = PyObject_IsTrue(ts, argsbuf[2])
		if is_signed < 0 {
			return NULL
		}
	}
	return int_from_bytes_impl(ts, asType(typ), bytes_obj, byteorder, is_signed != 0)
}

func int_from_bytes_impl(ts *ThreadState, typ *TypeObject, bytes_obj, byteorder Value, is_signed bool) Value {
	var little_endian bool
	if byteorder.IsNULL() {
		little_endian = false
	} else if _PyUnicode_Equal(asStr(byteorder), _Py_ID.little) {
		little_endian = true
	} else if _PyUnicode_Equal(asStr(byteorder), _Py_ID.big) {
		little_endian = false
	} else {
		PyErr_SetString(ts, PyExc_ValueError, "byteorder must be either 'little' or 'big'")
		return NULL
	}

	var long_obj Value
	if PyBytes_CheckExact(bytes_obj) {
		/* Fast-path exact bytes. obSval is immutable, and
		   _PyLong_FromByteArray only reads it. */
		long_obj = _PyLong_FromByteArray(ts, ucsSlice[uint8](asBytes(bytes_obj).obSval), little_endian, is_signed)
	} else if PyObject_CheckBuffer(bytes_obj) {
		/* Use buffer protocol to avoid copies. */
		var view Py_buffer
		if PyObject_GetBuffer(ts, bytes_obj, &view, PyBUF_SIMPLE) != 0 {
			return NULL
		}
		long_obj = _PyLong_FromByteArray(ts, view.Buf[:view.Len], little_endian, is_signed)
		PyBuffer_Release(ts, &view)
	} else {
		/* fallback: Construct a bytes then convert. */
		bytes := PyObject_Bytes(ts, bytes_obj)
		if bytes.IsNULL() {
			return NULL
		}
		long_obj = _PyLong_FromByteArray(ts, ucsSlice[uint8](asBytes(bytes).obSval), little_endian, is_signed)
	}

	if !long_obj.IsNULL() && typ != &PyLong_Type {
		long_obj = PyObject_CallOneArg(ts, typeValue(typ), long_obj)
	}

	return long_obj
}

// long_long_meth is int.conjugate, int.__trunc__, int.__floor__ and
// int.__ceil__.
func long_long_meth(ts *ThreadState, v Value) Value { return long_long(ts, v) }

// long_long_getter is the getter of int.real and int.numerator.
func long_long_getter(ts *ThreadState, self Value, ignored any) Value {
	return long_long(ts, self)
}

// int_is_integer is int.is_integer().
func int_is_integer(ts *ThreadState, self Value) Value {
	return int_is_integer_impl(ts, self)
}

func int_is_integer_impl(ts *ThreadState, self Value) Value {
	return Py_True
}

// long_vectorcall is int(...).
func long_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	if kwnames != nil {
		// _PyObject_MakeTpCall: int's type is type, whose tp_call is
		// type_call.
		return callTupleDict(ts, type_call, typ, args, kwnames)
	}
	nargs := len(args)
	switch nargs {
	case 0:
		return _PyLong_GetZero()
	case 1:
		return PyNumber_Long(ts, args[0])
	case 2:
		return long_new_impl(ts, asType(typ), args[0], args[1])
	}
	return PyErr_Format(ts, PyExc_TypeError, "int expected at most 2 arguments, got %zd", nargs)
}

// PyLong_FromInt32 returns the int value.
func PyLong_FromInt32(value int32) Value { return MakeInt(int64(value)) }

// PyLong_FromUInt32 returns the int value.
func PyLong_FromUInt32(value uint32) Value { return MakeInt(int64(value)) }

// PyLong_FromInt64 returns the int value.
func PyLong_FromInt64(value int64) Value { return MakeInt(value) }

// PyLong_FromUInt64 returns the int value.
func PyLong_FromUInt64(value uint64) Value { return PyLong_FromUnsignedLong(value) }

// LONG_TO_INT is the body of PyLong_AsInt32 and PyLong_AsInt64: it stores
// the int-like obj (through __index__) in buf, the native bytes of the C
// type named type_name, and returns 0, or -1 with an exception.
func LONG_TO_INT(ts *ThreadState, obj Value, buf []byte, type_name string) int {
	flags := Py_ASNATIVEBYTES_NATIVE_ENDIAN | Py_ASNATIVEBYTES_ALLOW_INDEX
	bytes := PyLong_AsNativeBytes(ts, obj, buf, flags)
	if bytes < 0 {
		return -1
	}
	if bytes > len(buf) {
		PyErr_SetString(ts, PyExc_OverflowError, "Python int too large to convert to "+type_name)
		return -1
	}
	return 0
}

// PyLong_AsInt32 stores the int-like obj in *value, or returns -1 with an
// exception.
func PyLong_AsInt32(ts *ThreadState, obj Value, value *int32) int {
	var buf [4]byte
	if LONG_TO_INT(ts, obj, buf[:], "C int32_t") < 0 {
		return -1
	}
	*value = int32(binary.NativeEndian.Uint32(buf[:]))
	return 0
}

// PyLong_AsInt64 stores the int-like obj in *value, or returns -1 with an
// exception.
func PyLong_AsInt64(ts *ThreadState, obj Value, value *int64) int {
	// orochi: an int that fits converts directly, as PyLong_AsNativeBytes
	// would convert it.
	if !obj.IsNULL() && PyLong_Check(obj) {
		if small, b := longValue(obj); b == nil {
			*value = small
			return 0
		}
	}
	var buf [8]byte
	if LONG_TO_INT(ts, obj, buf[:], "C int64_t") < 0 {
		return -1
	}
	*value = int64(binary.NativeEndian.Uint64(buf[:]))
	return 0
}

// LONG_TO_UINT is the body of PyLong_AsUInt32 and PyLong_AsUInt64, which
// reject negative ints.
func LONG_TO_UINT(ts *ThreadState, obj Value, buf []byte, type_name string) int {
	flags := Py_ASNATIVEBYTES_NATIVE_ENDIAN |
		Py_ASNATIVEBYTES_UNSIGNED_BUFFER |
		Py_ASNATIVEBYTES_REJECT_NEGATIVE |
		Py_ASNATIVEBYTES_ALLOW_INDEX
	bytes := PyLong_AsNativeBytes(ts, obj, buf, flags)
	if bytes < 0 {
		return -1
	}
	if bytes > len(buf) {
		PyErr_SetString(ts, PyExc_OverflowError, "Python int too large to convert to "+type_name)
		return -1
	}
	return 0
}

// PyLong_AsUInt32 stores the int-like obj in *value, or returns -1 with an
// exception.
func PyLong_AsUInt32(ts *ThreadState, obj Value, value *uint32) int {
	var buf [4]byte
	if LONG_TO_UINT(ts, obj, buf[:], "C uint32_t") < 0 {
		return -1
	}
	*value = binary.NativeEndian.Uint32(buf[:])
	return 0
}

// PyLong_AsUInt64 stores the int-like obj in *value, or returns -1 with an
// exception.
func PyLong_AsUInt64(ts *ThreadState, obj Value, value *uint64) int {
	var buf [8]byte
	if LONG_TO_UINT(ts, obj, buf[:], "C uint64_t") < 0 {
		return -1
	}
	*value = binary.NativeEndian.Uint64(buf[:])
	return 0
}

const long_doc = "int([x]) -> integer\n" +
	"int(x, base=10) -> integer\n" +
	"\n" +
	"Convert a number or string to an integer, or return 0 if no arguments\n" +
	"are given.  If x is a number, return x.__int__().  For floating-point\n" +
	"numbers, this truncates towards zero.\n" +
	"\n" +
	"If x is not a number or if base is given, then x must be a string,\n" +
	"bytes, or bytearray instance representing an integer literal in the\n" +
	"given base.  The literal can be preceded by '+' or '-' and be surrounded\n" +
	"by whitespace.  The base defaults to 10.  Valid bases are 0 and 2-36.\n" +
	"Base 0 means to interpret the base from the string as an integer\n" +
	"iteral.\n" +
	">>> int('0b100', base=0)\n" +
	"4"

var long_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbAdd:         long_add,
		NbSubtract:    long_sub,
		NbMultiply:    long_mul,
		NbRemainder:   long_mod,
		NbDivmod:      long_divmod,
		NbPower:       long_pow,
		NbNegative:    long_neg,
		NbPositive:    long_long,
		NbAbsolute:    long_abs,
		NbBool:        long_bool,
		NbInvert:      long_invert,
		NbLshift:      long_lshift,
		NbRshift:      long_rshift,
		NbAnd:         long_and,
		NbXor:         long_xor,
		NbOr:          long_or,
		NbInt:         long_long,
		NbFloat:       long_float,
		NbFloorDivide: long_div,
		NbTrueDivide:  long_true_divide,
		NbIndex:       long_long,
	},
}

func init() {
	PyLong_Type = TypeObject{
		TpName:      "int",
		TpBasicsize: 24, // offsetof(PyLongObject, long_value.ob_digit)
		TpItemsize:  4,  // sizeof(digit)
		TpRepr:      long_to_decimal_string,
		TypeSlots:   &long_slots,
		TpHash:      long_hash,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_LONG_SUBCLASS |
			_Py_TPFLAGS_MATCH_SELF,
		TpDoc:         long_doc,
		TpRichcompare: long_richcompare,
		TpMethods: []PyMethodDef{
			{MlName: "conjugate", MlMeth: methNoargs(long_long_meth), MlFlags: METH_NOARGS,
				MlDoc: "Returns self, the complex conjugate of any int."},
			{MlName: "bit_length", MlMeth: methNoargs(int_bit_length), MlFlags: METH_NOARGS,
				MlDoc: "bit_length($self, /)\n--\n\n" +
					"Number of bits necessary to represent self in binary.\n" +
					"\n" +
					">>> bin(37)\n" +
					"'0b100101'\n" +
					">>> (37).bit_length()\n" +
					"6"},
			{MlName: "bit_count", MlMeth: methNoargs(int_bit_count), MlFlags: METH_NOARGS,
				MlDoc: "bit_count($self, /)\n--\n\n" +
					"Number of ones in the binary representation of the absolute value of self.\n" +
					"\n" +
					"Also known as the population count.\n" +
					"\n" +
					">>> bin(13)\n" +
					"'0b1101'\n" +
					">>> (13).bit_count()\n" +
					"3"},
			{MlName: "to_bytes", MlMeth: methFastcallKw(int_to_bytes), MlFlags: METH_FASTCALL | METH_KEYWORDS,
				MlDoc: "to_bytes($self, /, length=1, byteorder='big', *, signed=False)\n--\n\n" +
					"Return an array of bytes representing an integer.\n" +
					"\n" +
					"  length\n" +
					"    Length of bytes object to use.  An OverflowError is raised if\n" +
					"    the integer is not representable with the given number of bytes.\n" +
					"    Default is length 1.\n" +
					"  byteorder\n" +
					"    The byte order used to represent the integer.  If byteorder is\n" +
					"    'big', the most significant byte is at the beginning of the byte\n" +
					"    array.  If byteorder is 'little', the most significant byte is at\n" +
					"    the end of the byte array.  To request the native byte order of\n" +
					"    the host system, use sys.byteorder as the byte order value.\n" +
					"    Default is to use 'big'.\n" +
					"  signed\n" +
					"    Determines whether two's complement is used to represent the\n" +
					"    integer.  If signed is False and a negative integer is given,\n" +
					"    an OverflowError is raised."},
			{MlName: "from_bytes", MlMeth: methFastcallKw(int_from_bytes), MlFlags: METH_FASTCALL | METH_KEYWORDS | METH_CLASS,
				MlDoc: "from_bytes($type, /, bytes, byteorder='big', *, signed=False)\n--\n\n" +
					"Return the integer represented by the given array of bytes.\n" +
					"\n" +
					"  bytes\n" +
					"    Holds the array of bytes to convert.  The argument must either\n" +
					"    support the buffer protocol or be an iterable object producing\n" +
					"    bytes.  Bytes and bytearray are examples of built-in objects that\n" +
					"    support the buffer protocol.\n" +
					"  byteorder\n" +
					"    The byte order used to represent the integer.  If byteorder is\n" +
					"    'big', the most significant byte is at the beginning of the byte\n" +
					"    array.  If byteorder is 'little', the most significant byte is at\n" +
					"    the end of the byte array.  To request the native byte order of\n" +
					"    the host system, use sys.byteorder as the byte order value.\n" +
					"    Default is to use 'big'.\n" +
					"  signed\n" +
					"    Indicates whether two's complement is used to represent the\n" +
					"    integer."},
			{MlName: "as_integer_ratio", MlMeth: methNoargs(int_as_integer_ratio), MlFlags: METH_NOARGS,
				MlDoc: "as_integer_ratio($self, /)\n--\n\n" +
					"Return a pair of integers, whose ratio is equal to the original int.\n" +
					"\n" +
					"The ratio is in lowest terms and has a positive denominator.\n" +
					"\n" +
					">>> (10).as_integer_ratio()\n" +
					"(10, 1)\n" +
					">>> (-10).as_integer_ratio()\n" +
					"(-10, 1)\n" +
					">>> (0).as_integer_ratio()\n" +
					"(0, 1)"},
			{MlName: "__trunc__", MlMeth: methNoargs(long_long_meth), MlFlags: METH_NOARGS,
				MlDoc: "Truncating an Integral returns itself."},
			{MlName: "__floor__", MlMeth: methNoargs(long_long_meth), MlFlags: METH_NOARGS,
				MlDoc: "Flooring an Integral returns itself."},
			{MlName: "__ceil__", MlMeth: methNoargs(long_long_meth), MlFlags: METH_NOARGS,
				MlDoc: "Ceiling of an Integral returns itself."},
			{MlName: "__round__", MlMeth: methFastcall(int___round__), MlFlags: METH_FASTCALL,
				MlDoc: "__round__($self, ndigits=None, /)\n--\n\n" +
					"Rounding an Integral returns itself.\n" +
					"\n" +
					"Rounding with an ndigits argument also returns an integer."},
			{MlName: "__getnewargs__", MlMeth: methNoargs(int___getnewargs__), MlFlags: METH_NOARGS,
				MlDoc: "__getnewargs__($self, /)\n--\n\n"},
			INT___FORMAT___METHODDEF,
			{MlName: "__sizeof__", MlMeth: methNoargs(int___sizeof__), MlFlags: METH_NOARGS,
				MlDoc: "__sizeof__($self, /)\n--\n\n" +
					"Returns size in memory, in bytes."},
			{MlName: "is_integer", MlMeth: methNoargs(int_is_integer), MlFlags: METH_NOARGS,
				MlDoc: "is_integer($self, /)\n--\n\n" +
					"Returns True. Exists for duck type compatibility with float.is_integer."},
		},
		TpGetset: []PyGetSetDef{
			{Name: "real", Get: long_long_getter,
				Doc: "the real part of a complex number"},
			{Name: "imag", Get: long_get0,
				Doc: "the imaginary part of a complex number"},
			{Name: "numerator", Get: long_long_getter,
				Doc: "the numerator of a rational number in lowest terms"},
			{Name: "denominator", Get: long_get1,
				Doc: "the denominator of a rational number in lowest terms"},
		},
		TpNew:        long_new,
		TpVectorcall: long_vectorcall,
		layout:       layoutOf[LongObject](0),
	}
	smallIntObject.ObType = &PyLong_Type
	registerStaticType(&PyLong_Type)
}

// PyLong_AsBigCopy returns a copy of the value of the int v and whether v
// is an int. It is for embedding APIs outside this package, which cannot
// use longBig; the copy lets the caller change the result.
func PyLong_AsBigCopy(v Value) (*big.Int, bool) {
	if !PyLong_Check(v) {
		return nil, false
	}
	return new(big.Int).Set(longBig(v)), true
}
