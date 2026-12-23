// Translates asyncpg/pgproto/codecs/text.pyx, bytea.pyx, bits.pyx, int.pyx,
// float.pyx, json.pyx, jsonpath.pyx, misc.pyx, tid.pyx, pg_snapshot.pyx,
// hstore.pyx and uuid.pyx.
//
// orochi: a value with a length in front is written behind a mark
// (writeBuffer.lengthMark), where the original writes it to a buffer of its own
// and copies it. After an error, buf holds a part of the value; the callers
// drop it then, as they do in the original. ConnectionSettings never asks for
// JSON objects (is_encoding_json), so jsonb has text only.

package asyncpg

import (
	"math"

	"github.com/i2y/orochi/internal/vm"
)

// encodeFunc writes obj and its length to buf, or returns false with an
// exception set. decodeFunc returns the value in buf, or NULL.
type (
	encodeFunc func(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool
	decodeFunc func(ts *TS, st *connectionSettings, buf *frBuffer) Value
)

/* ----- text.pyx */

// pgString is as_pg_string_and_size.
func pgString(ts *TS, st *connectionSettings, obj Value) (string, bool) {
	if !vm.PyUnicode_Check(obj) {
		typeError(ts, "expected str, got %s", typeName(obj))
		return "", false
	}
	var s string
	var ok bool
	if st.isUTF8 {
		s, ok = vm.PyUnicode_AsUTF8AndCheck(ts, vm.ObjectOf[vm.StrObject](obj))
	} else {
		s, ok = codecEncode(ts, st.codec, obj)
	}
	if ok && len(s) > maxInt32 {
		valueError(ts, "string too long")
		return "", false
	}
	return s, ok
}

// codecEncode is codec.encode(obj)[0].
func codecEncode(ts *TS, codec, obj Value) (string, bool) {
	r := call(ts, codec, strEncode, obj)
	if r.IsNULL() {
		return "", false
	}
	if r = vm.PyObject_GetItem(ts, r, vm.MakeInt(0)); r.IsNULL() {
		return "", false
	}
	return vm.PyBytes_AsString(ts, r)
}

func textEncode(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool {
	s, ok := pgString(ts, st, obj)
	if !ok {
		return false
	}
	buf.int32(int32(len(s)))
	return buf.write(ts, s)
}

// decodeString is decode_pg_string.
func decodeString(ts *TS, st *connectionSettings, data []byte) Value {
	if st.isUTF8 {
		// decode UTF-8 in strict mode
		return vm.PyUnicode_DecodeUTF8Bytes(ts, data, vm.CString{})
	}
	r := call(ts, st.codec, strDecode, vm.PyBytes_FromStringAndSize(string(data)))
	if r.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_GetItem(ts, r, vm.MakeInt(0))
}

func textDecode(ts *TS, st *connectionSettings, buf *frBuffer) Value {
	return decodeString(ts, st, buf.readAll())
}

/* ----- bytea.pyx */

// bytesLike returns the bytes of obj, which has the buffer protocol. They are a
// copy unless obj is a bytes object.
func bytesLike(ts *TS, obj Value) (string, bool) {
	if vm.PyBytes_CheckExact(obj) {
		return vm.PyBytes_AS_STRING(obj), true
	}
	var view vm.Py_buffer
	if vm.PyObject_GetBuffer(ts, obj, &view, vm.PyBUF_SIMPLE) < 0 {
		return "", false
	}
	defer vm.PyBuffer_Release(ts, &view)
	if !vm.X_PyMem_Fits(view.Len) {
		vm.PyErr_NoMemory(ts)
		return "", false
	}
	return string(view.Buf[:view.Len]), true
}

func byteaEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	data, ok := bytesLike(ts, obj)
	if !ok {
		return false
	}
	if len(data) > maxInt32 {
		// The original writes the length without its upper bits.
		valueError(ts, "bytes value too long")
		return false
	}
	buf.int32(int32(len(data)))
	return buf.write(ts, data)
}

func byteaDecode(_ *TS, _ *connectionSettings, buf *frBuffer) Value {
	return vm.PyBytes_FromStringAndSize(string(buf.readAll()))
}

/* ----- bits.pyx */

func bitsEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	is := 0
	if !vm.PyBytes_CheckExact(obj) {
		if is = vm.PyObject_IsInstance(ts, obj, stateOf(ts).bitString); is < 0 {
			return false
		}
	}
	var data string
	var ok bool
	bits := 0
	if is > 0 {
		b := attr(ts, obj, strBytes)
		if b.IsNULL() {
			return false
		}
		if data, ok = vm.PyBytes_AsString(ts, b); !ok {
			return false
		}
		n := call(ts, obj, strDunderLen)
		if n.IsNULL() {
			return false
		}
		if bits, ok = asSsize(ts, n); !ok {
			return false
		}
	} else {
		if data, ok = bytesLike(ts, obj); !ok {
			return false
		}
		bits = len(data) * 8
	}
	if bits > maxInt32 {
		valueError(ts, "bit value too long")
		return false
	}
	buf.int32(int32(4 + len(data)))
	buf.int32(int32(bits))
	return buf.write(ts, data)
}

func bitsDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	bits, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	return call(ts, stateOf(ts).bitString, strFrombytes,
		vm.PyBytes_FromStringAndSize(string(buf.readAll())), vm.MakeInt(int64(bits)))
}

/* ----- the conversions of Python objects to C integers that Cython makes */

// cInteger is __Pyx_PyNumber_IntOrLong: v as an int.
func cInteger(ts *TS, v Value) Value {
	if vm.PyLong_Check(v) {
		return v
	}
	if vm.Py_TYPE(v).NbInt == nil {
		typeError(ts, "an integer is required")
		return vm.NULL
	}
	return vm.PyNumber_Long(ts, v)
}

// asSigned is the conversion to the signed integer type ctype of so many bits.
func asSigned(ts *TS, v Value, bits int, ctype string) (int64, bool) {
	if v = cInteger(ts, v); v.IsNULL() {
		return 0, false
	}
	n, overflow := vm.PyLong_AsLongLongAndOverflow(ts, v)
	if overflow == 0 && n>>(bits-1) == n>>63 {
		return n, true
	}
	if overflow != 0 && bits == 64 {
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "Python int too large to convert to C long")
	} else if overflow != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "Python int too large to convert to C long")
	} else {
		vm.PyErr_Format(ts, vm.PyExc_OverflowError, "value too large to convert to %s", ctype)
	}
	return 0, false
}

func asInt32(ts *TS, v Value) (int32, bool) {
	n, ok := asSigned(ts, v, 32, "int32_t")
	return int32(n), ok
}

func asInt64(ts *TS, v Value) (int64, bool) { return asSigned(ts, v, 64, "int64_t") }

func asSsize(ts *TS, v Value) (int, bool) {
	n := vm.PyNumber_Index(ts, v)
	if n.IsNULL() {
		return 0, false
	}
	i := vm.PyLong_AsSsize_t(ts, n)
	return i, i != -1 || vm.PyErr_Occurred(ts) == nil
}

func asUint64(ts *TS, v Value) (uint64, bool) {
	if v = cInteger(ts, v); v.IsNULL() {
		return 0, false
	}
	if n, overflow := vm.PyLong_AsLongLongAndOverflow(ts, v); overflow < 0 || overflow == 0 && n < 0 {
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "can't convert negative value to uint64_t")
		return 0, false
	}
	n := vm.PyLong_AsUnsignedLongLong(ts, v)
	if n == math.MaxUint64 && vm.PyErr_Occurred(ts) != nil {
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "Python int too large to convert to C unsigned long")
		return 0, false
	}
	return n, true
}

func asUint32(ts *TS, v Value) (uint32, bool) {
	if v = cInteger(ts, v); v.IsNULL() {
		return 0, false
	}
	n, overflow := vm.PyLong_AsLongLongAndOverflow(ts, v)
	switch {
	case overflow < 0 || overflow == 0 && n < 0:
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "can't convert negative value to uint32_t")
	case overflow > 0:
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "Python int too large to convert to C unsigned long")
	case n > math.MaxUint32:
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "value too large to convert to uint32_t")
	default:
		return uint32(n), true
	}
	return 0, false
}

func asDouble(ts *TS, v Value) (float64, bool) {
	f := vm.PyFloat_AsDouble(ts, v)
	return f, f != -1 || vm.PyErr_Occurred(ts) == nil
}

/* ----- int.pyx */

func boolEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	if !vm.PyBool_Check(obj) {
		typeError(ts, "a boolean is required (got type %s)", typeName(obj))
		return false
	}
	buf.int32(1)
	if vm.Is(obj, vm.Py_True) {
		buf.byte(1)
	} else {
		buf.byte(0)
	}
	return true
}

func boolDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	b, ok := buf.byte(ts)
	if !ok {
		return vm.NULL
	}
	return vm.PyBool_FromLong(b == 1)
}

// asIntegerArg converts obj for an integer type of the given range.
func asIntegerArg(ts *TS, obj Value, lo, hi int64, ctype string) (int64, bool) {
	var n int64
	var overflow int
	ok := toInt(ts, &obj)
	if ok {
		if !vm.PyLong_Check(obj) {
			obj = vm.PyNumber_Index(ts, obj)
			ok = !obj.IsNULL()
		}
		if ok {
			n, overflow = vm.PyLong_AsLongLongAndOverflow(ts, obj)
		}
	}
	if !ok {
		if _, caught := catch(ts, vm.PyExc_OverflowError); !caught {
			return 0, false
		}
		overflow = 1
	}
	if overflow != 0 || n < lo || n > hi {
		vm.PyErr_Format(ts, vm.PyExc_OverflowError, "value out of %s range", ctype)
		return 0, false
	}
	return n, true
}

// toInt is what the encoders do with an object that is not an int: int(obj),
// when its type has __int__.
func toInt(ts *TS, obj *Value) bool {
	if vm.PyLong_CheckExact(*obj) {
		return true
	}
	var method Value
	switch vm.PyObject_GetOptionalAttr(ts, vm.TypeValue(vm.Py_TYPE(*obj)), strDunderInt.value(ts), &method) {
	case -1:
		return false
	case 0:
		return true
	}
	*obj = vm.PyNumber_Long(ts, *obj)
	return !obj.IsNULL()
}

// asUnsignedArg is asIntegerArg for the unsigned types.
func asUnsignedArg(ts *TS, obj Value, hi uint64, ctype string) (uint64, bool) {
	ok := toInt(ts, &obj)
	var n uint64
	if ok {
		n = vm.PyLong_AsUnsignedLongLong(ts, obj)
		ok = n != math.MaxUint64 || vm.PyErr_Occurred(ts) == nil
	}
	if !ok {
		if _, caught := catch(ts, vm.PyExc_OverflowError); !caught {
			return 0, false
		}
	}
	if !ok || n > hi {
		vm.PyErr_Format(ts, vm.PyExc_OverflowError, "value out of %s range", ctype)
		return 0, false
	}
	return n, true
}

func int2Encode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	n, ok := asIntegerArg(ts, obj, math.MinInt16, math.MaxInt16, "int16")
	if ok {
		buf.int32(2)
		buf.int16(int16(n))
	}
	return ok
}

func int2Decode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int16(ts)
	return intOrNull(int64(n), ok)
}

func intOrNull(n int64, ok bool) Value {
	if !ok {
		return vm.NULL
	}
	return vm.MakeInt(n)
}

func int4Encode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	n, ok := asIntegerArg(ts, obj, math.MinInt32, math.MaxInt32, "int32")
	if ok {
		buf.int32(4)
		buf.int32(int32(n))
	}
	return ok
}

func int4Decode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int32(ts)
	return intOrNull(int64(n), ok)
}

func uint4Encode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	n, ok := asUnsignedArg(ts, obj, math.MaxUint32, "uint32")
	if ok {
		buf.int32(4)
		buf.int32(int32(uint32(n)))
	}
	return ok
}

func uint4Decode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int32(ts)
	return intOrNull(int64(uint32(n)), ok)
}

func int8Encode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	n, ok := asIntegerArg(ts, obj, math.MinInt64, math.MaxInt64, "int64")
	if ok {
		buf.int32(8)
		buf.int64(n)
	}
	return ok
}

func int8Decode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int64(ts)
	return intOrNull(n, ok)
}

func uint8Encode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	n, ok := asUnsignedArg(ts, obj, math.MaxUint64, "uint64")
	if ok {
		buf.int32(8)
		buf.int64(int64(n))
	}
	return ok
}

func uint8Decode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int64(ts)
	if !ok {
		return vm.NULL
	}
	return vm.PyLong_FromUnsignedLongLong(uint64(n))
}

/* ----- float.pyx */

func float4Encode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	d, ok := asDouble(ts, obj)
	if !ok {
		return false
	}
	f := float32(d)
	if math.IsInf(float64(f), 0) && !math.IsInf(d, 0) {
		valueError(ts, "value out of float32 range")
		return false
	}
	buf.int32(4)
	buf.int32(int32(math.Float32bits(f)))
	return true
}

func float4Decode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	return vm.MakeFloat(float64(math.Float32frombits(uint32(n))))
}

func float8Encode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	d, ok := asDouble(ts, obj)
	if ok {
		buf.int32(8)
		buf.double(d)
	}
	return ok
}

func float8Decode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	d, ok := buf.double(ts)
	if !ok {
		return vm.NULL
	}
	return vm.MakeFloat(d)
}

/* ----- json.pyx, jsonpath.pyx */

func versionedTextEncode(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool {
	s, ok := pgString(ts, st, obj)
	if !ok {
		return false
	}
	if len(s) > maxInt32-1 {
		valueError(ts, "string too long")
		return false
	}
	buf.int32(int32(len(s) + 1))
	buf.byte(1) // format version
	return buf.write(ts, s)
}

func versionedTextDecode(kind string) decodeFunc {
	return func(ts *TS, st *connectionSettings, buf *frBuffer) Value {
		format, ok := buf.byte(ts)
		if !ok {
			return vm.NULL
		}
		if format != 1 {
			valueError(ts, "unexpected %s format: %d", kind, int(format))
			return vm.NULL
		}
		return textDecode(ts, st, buf)
	}
}

/* ----- misc.pyx */

func voidEncode(_ *TS, _ *connectionSettings, buf *writeBuffer, _ Value) bool {
	// Void is zero bytes
	buf.int32(0)
	return true
}

func voidDecode(_ *TS, _ *connectionSettings, _ *frBuffer) Value { return vm.Py_None }

/* ----- tid.pyx */

func tidEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	if !vm.PyTuple_Check(obj) && !vm.PyList_Check(obj) {
		typeError(ts, "list or tuple expected (got type %R)", vm.TypeValue(vm.Py_TYPE(obj)))
		return false
	}
	switch vm.PyObject_Size(ts, obj) {
	case 2:
	case -1:
		return false
	default:
		valueError(ts, "invalid number of elements in tid tuple, expecting 2")
		return false
	}
	part := func(i int64, hi uint64, message string) (uint64, bool) {
		v := vm.PyObject_GetItem(ts, obj, vm.MakeInt(i))
		var n uint64
		ok := !v.IsNULL()
		if ok {
			n = vm.PyLong_AsUnsignedLongLong(ts, v)
			ok = n != math.MaxUint64 || vm.PyErr_Occurred(ts) == nil
		}
		if !ok {
			if _, caught := catch(ts, vm.PyExc_OverflowError); !caught {
				return 0, false
			}
		}
		if !ok || n > hi {
			vm.PyErr_SetString(ts, vm.PyExc_OverflowError, message)
			return 0, false
		}
		return n, true
	}
	block, ok := part(0, math.MaxUint32, "tuple id block value out of uint32 range")
	if !ok {
		return false
	}
	offset, ok := part(1, math.MaxUint16, "tuple id offset value out of uint16 range")
	if !ok {
		return false
	}
	buf.int32(6)
	buf.int32(int32(uint32(block)))
	buf.int16(int16(uint16(offset)))
	return true
}

func tidDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	block, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	offset, ok := buf.int16(ts)
	if !ok {
		return vm.NULL
	}
	return vm.PyTuple_Pack(vm.MakeInt(int64(uint32(block))), vm.MakeInt(int64(uint16(offset))))
}

/* ----- pg_snapshot.pyx */

func snapshotEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	if !vm.PyTuple_Check(obj) && !vm.PyList_Check(obj) {
		typeError(ts, "list or tuple expected (got type %R)", vm.TypeValue(vm.Py_TYPE(obj)))
		return false
	}
	switch vm.PyObject_Size(ts, obj) {
	case 3:
	case -1:
		return false
	default:
		valueError(ts, "invalid number of elements in txid_snapshot tuple, expecting 4")
		return false
	}
	item := func(i int64) Value { return vm.PyObject_GetItem(ts, obj, vm.MakeInt(i)) }
	xip := item(2)
	if xip.IsNULL() {
		return false
	}
	n := vm.PyObject_Size(ts, xip)
	if n < 0 {
		return false
	}
	if n > maxInt32 {
		valueError(ts, "txid_snapshot value is too long")
		return false
	}
	var ends [2]uint64
	for i := range ends {
		v := item(int64(i))
		if v.IsNULL() {
			return false
		}
		var ok bool
		if ends[i], ok = asUint64(ts, v); !ok {
			return false
		}
	}
	mark := buf.lengthMark()
	buf.int32(int32(n))
	buf.int64(int64(ends[0]))
	buf.int64(int64(ends[1]))
	for i := range n {
		if vm.X_Py_CheckVisit(ts) {
			return false
		}
		if xip = item(2); xip.IsNULL() {
			return false
		}
		v := vm.PyObject_GetItem(ts, xip, vm.MakeInt(int64(i)))
		if v.IsNULL() {
			return false
		}
		x := vm.PyLong_AsUnsignedLongLong(ts, v)
		if x == math.MaxUint64 && vm.PyErr_Occurred(ts) != nil {
			return false
		}
		buf.int64(int64(x))
	}
	return buf.setLength(ts, mark)
}

func snapshotDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	xmin, ok := buf.int64(ts)
	if !ok {
		return vm.NULL
	}
	xmax, ok := buf.int64(ts)
	if !ok {
		return vm.NULL
	}
	if n < 0 {
		vm.PyErr_BadInternalCall(ts) // PyTuple_New's error
		return vm.NULL
	}
	if !buf.holds(ts, int64(n), 8) {
		return vm.NULL
	}
	xip := make([]Value, 0, n)
	for range n {
		x, ok := buf.int64(ts)
		if !ok || vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		xip = append(xip, vm.PyLong_FromUnsignedLongLong(uint64(x)))
	}
	return vm.PyTuple_Pack(vm.PyLong_FromUnsignedLongLong(uint64(xmin)), vm.PyLong_FromUnsignedLongLong(uint64(xmax)), vm.PyTuple_FromSlice(xip))
}

/* ----- hstore.pyx */

func hstoreEncode(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool {
	count := vm.PyObject_Size(ts, obj)
	if count < 0 {
		return false
	}
	if count > maxInt32 {
		valueError(ts, "hstore value is too large")
		return false
	}
	items := obj
	var method Value
	switch vm.PyObject_GetOptionalAttr(ts, obj, strItems.value(ts), &method) {
	case -1:
		return false
	case 1:
		if items = vm.PyObject_CallNoArgs(ts, method); items.IsNULL() {
			return false
		}
	}
	it := vm.PyObject_GetIter(ts, items)
	if it.IsNULL() {
		return false
	}
	mark := buf.lengthMark()
	buf.int32(int32(count))
	for {
		item := vm.PyIter_Next(ts, it)
		if item.IsNULL() {
			return vm.PyErr_Occurred(ts) == nil && buf.setLength(ts, mark)
		}
		if vm.X_Py_CheckVisit(ts) {
			return false
		}
		k, v, ok := unpackPair(ts, item)
		if !ok {
			return false
		}
		if vm.Is(k, vm.Py_None) {
			valueError(ts, "null value not allowed in hstore key")
			return false
		}
		if !textEncode(ts, st, buf, k) {
			return false
		}
		if vm.Is(v, vm.Py_None) {
			buf.int32(-1)
		} else if !textEncode(ts, st, buf, v) {
			return false
		}
	}
}

// unpackPair is "k, v = item".
func unpackPair(ts *TS, item Value) (k, v Value, ok bool) {
	var items []Value
	if vm.PyTuple_CheckExact(item) {
		items = vm.ObjectOf[vm.TupleObject](item).ObItem
	} else {
		it := vm.PyObject_GetIter(ts, item)
		if it.IsNULL() {
			return
		}
		for range 3 {
			x := vm.PyIter_Next(ts, it)
			if x.IsNULL() {
				if vm.PyErr_Occurred(ts) != nil {
					return
				}
				break
			}
			items = append(items, x)
		}
	}
	switch {
	case len(items) > 2:
		valueError(ts, "too many values to unpack (expected 2)")
		return
	case len(items) == 1:
		valueError(ts, "need more than 1 value to unpack")
		return
	case len(items) == 0:
		valueError(ts, "need more than 0 values to unpack")
		return
	}
	return items[0], items[1], true
}

func hstoreDecode(ts *TS, st *connectionSettings, buf *frBuffer) Value {
	result := vm.PyDict_New()
	n, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	for range uint32(n) {
		size, ok := buf.int32(ts)
		if !ok || vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		if size < 0 {
			valueError(ts, "null value not allowed in hstore key")
			return vm.NULL
		}
		k := decodeStringOf(ts, st, buf, size)
		if k.IsNULL() {
			return vm.NULL
		}
		if size, ok = buf.int32(ts); !ok {
			return vm.NULL
		}
		v := vm.Py_None
		if size >= 0 {
			if v = decodeStringOf(ts, st, buf, size); v.IsNULL() {
				return vm.NULL
			}
		}
		if vm.PyDict_SetItem(ts, result, k, v) < 0 {
			return vm.NULL
		}
	}
	return result
}

func decodeStringOf(ts *TS, st *connectionSettings, buf *frBuffer, size int32) Value {
	b := buf.read(ts, int(size))
	if b == nil {
		return vm.NULL
	}
	return decodeString(ts, st, b)
}

/* ----- uuid.pyx */

func uuidEncode(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool {
	if vm.Py_IS_TYPE(obj, stateOf(ts).uuidClass) {
		buf.int32(16)
		return buf.write(ts, string(vm.ObjectOf[uuidObject](obj).data[:]))
	}
	if vm.PyUnicode_Check(obj) {
		if !strOrNone(ts, obj) {
			return false
		}
		data, ok := uuidFromStr(ts, obj)
		if ok {
			buf.int32(16)
			buf.buf = append(buf.buf, data[:]...)
		}
		return ok
	}
	b := attr(ts, obj, strBytes)
	return !b.IsNULL() && byteaEncode(ts, st, buf, b)
}

func uuidDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	if len(buf.b) != 16 {
		typeError(ts, "cannot decode UUID, expected 16 bytes, got %d", len(buf.b))
		return vm.NULL
	}
	return newUUID(ts, [16]byte(buf.readAll()))
}
