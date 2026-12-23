// Translates asyncpg/pgproto/codecs/numeric.pyx, network.pyx and geometry.pyx.
//
// orochi: a numeric whose scale is smaller than its digits allow makes the
// original cut off more characters than it has written; that is a ValueError
// here.

package asyncpg

import (
	"bytes"
	"math"
	"strconv"

	"github.com/i2y/orochi/internal/vm"
)

const (
	decDigits = 4
	maxDscale = 0x3FFF

	numericPos  = 0x0000
	numericNeg  = 0x4000
	numericNaN  = 0xC000
	numericPinf = 0xD000
	numericNinf = 0xF000
)

/* ----- numeric.pyx */

func numericEncodeText(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value) bool {
	s := vm.PyObject_Str(ts, obj)
	return !s.IsNULL() && textEncode(ts, st, buf, s)
}

func newDecimal(ts *TS, v Value) Value {
	return vm.PyObject_CallOneArg(ts, stateOf(ts).decimal, v)
}

func numericDecodeText(ts *TS, st *connectionSettings, buf *frBuffer) Value {
	s := textDecode(ts, st, buf)
	if s.IsNULL() {
		return vm.NULL
	}
	return newDecimal(ts, s)
}

// decimalParts returns what obj.as_tuple() has. special is the exponent 'n',
// 'N' or 'F', or 0.
func decimalParts(ts *TS, obj Value) (digits []byte, exponent int64, negative bool, special byte, ok bool) {
	if vm.PyDec_CheckExact(obj) && vm.PyDec_IsFinite(obj) {
		text, exp := vm.PyDec_Digits(obj)
		digits = []byte(text)
		for i := range digits {
			digits[i] -= '0'
		}
		return digits, exp, vm.PyDec_IsSigned(obj), 0, true
	}
	dt := call(ts, obj, strAsTuple)
	if dt.IsNULL() {
		return
	}
	exp := attr(ts, dt, strExponent)
	if exp.IsNULL() {
		return
	}
	sign := attr(ts, dt, strSign)
	if sign.IsNULL() {
		return
	}
	switch vm.PyObject_IsTrue(ts, sign) {
	case -1:
		return
	case 1:
		negative = true
	}
	if vm.PyUnicode_Check(exp) {
		if text := textOf(exp); text == "n" || text == "N" || text == "F" {
			return nil, 0, negative, text[0], true
		}
	}
	if exponent, ok = asInt64(ts, exp); !ok {
		return
	}
	d := attr(ts, dt, strDigits)
	if d.IsNULL() {
		return nil, 0, false, 0, false
	}
	if !vm.PyTuple_CheckExact(d) {
		typeError(ts, "Expected tuple, got %s", typeName(d))
		return nil, 0, false, 0, false
	}
	for _, item := range vm.ObjectOf[vm.TupleObject](d).ObItem {
		n, ok := asInt64(ts, item)
		if !ok {
			return nil, 0, false, 0, false
		}
		digits = append(digits, byte(n))
	}
	return digits, exponent, negative, 0, true
}

func numericEncodeBinary(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	switch vm.PyObject_IsInstance(ts, obj, stateOf(ts).decimal) {
	case -1:
		return false
	case 0:
		if obj = newDecimal(ts, obj); obj.IsNULL() {
			return false
		}
	}
	digits, exponent, negative, special, ok := decimalParts(ts, obj)
	if !ok {
		return false
	}
	var sign uint16
	var count, weight, padding, dscale int64
	switch {
	case special == 'F' && negative:
		sign = numericNinf
	case special == 'F':
		sign = numericPinf
	case special != 0:
		sign = numericNaN
	default:
		tooSmall := func() bool {
			valueError(ts, "cannot encode Decimal value into numeric: exponent is too small")
			return false
		}
		if exponent < -maxDscale {
			return tooSmall()
		}
		if negative {
			sign = numericNeg
		}
		// The exponent of a Decimal is far from the limits of int64, and
		// so are these numbers.
		dweight := int64(len(digits)) + exponent - 1
		if exponent > math.MaxInt64/2 {
			dweight = math.MaxInt64 / 2
		}
		if dweight >= 0 {
			weight = (dweight+decDigits)/decDigits - 1
		} else {
			weight = -((-dweight-1)/decDigits + 1)
		}
		if weight > math.MaxUint16 {
			valueError(ts, "cannot encode Decimal value into numeric: exponent is too large")
			return false
		}
		padding = (weight+1)*decDigits - (dweight + 1)
		count = (int64(len(digits)) + padding + decDigits - 1) / decDigits
		if count > math.MaxUint16 {
			valueError(ts, "cannot encode Decimal value into numeric: number of digits is too large")
			return false
		}
		if exponent < 0 {
			dscale = -exponent
		}
	}
	buf.int32(int32(2 + 2 + 2 + 2 + 2*count))
	buf.int16(int16(count))
	buf.int16(int16(weight))
	buf.int16(int16(sign))
	buf.int16(int16(dscale))
	at := func(i int64) int { // the digits have zeros on both sides
		if i < 0 || i >= int64(len(digits)) {
			return 0
		}
		return int(digits[i])
	}
	for i := range count {
		j := i*decDigits - padding
		buf.int16(int16(at(j)*1000 + at(j+1)*100 + at(j+2)*10 + at(j+3)))
	}
	return true
}

func numericDecodeBinary(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	h := buf.read(ts, 2)
	if h == nil {
		return vm.NULL
	}
	count := int(uint16(int16At(h)))
	var fields [3]int16 // weight, sign, dscale
	for i := range fields {
		var ok bool
		if fields[i], ok = buf.int16(ts); !ok {
			return vm.NULL
		}
	}
	weight, sign, dscale := int(fields[0]), uint16(fields[1]), int(uint16(fields[2]))
	switch sign {
	case numericNaN:
		return newDecimal(ts, str("NaN"))
	case numericPinf:
		return newDecimal(ts, str("Infinity"))
	case numericNinf:
		return newDecimal(ts, str("-Infinity"))
	}
	if count == 0 {
		return newDecimal(ts, str("0e-"+strconv.Itoa(dscale)))
	}
	digit, ok := buf.int16(ts)
	if !ok {
		return vm.NULL
	}
	frontPadding := 0
	if weight >= 0 {
		switch {
		case digit < 10:
			frontPadding = 3
		case digit < 100:
			frontPadding = 2
		case digit < 1000:
			frontPadding = 1
		}
	}
	// The trailing zero adjustment necessary to obtain exactly dscale number
	// of fractional digits in output. May be negative, which indicates that
	// trailing zeros in the last input digit should be discarded.
	zeros := dscale - (count-weight-1)*decDigits
	exponent := (weight+1)*decDigits - frontPadding

	out := make([]byte, 0, 16+min(count*decDigits, 2*len(buf.b))+max(zeros, 0))
	if sign == numericNeg {
		out = append(out, '-')
	}
	out = append(out, '0', '.')
	start := len(out)
	if weight >= 0 {
		out = unpackDigitStrippingZeros(out, int64(digit))
	} else {
		out = unpackDigit(out, int64(digit))
	}
	for range count - 1 {
		if digit, ok = buf.int16(ts); !ok {
			return vm.NULL
		}
		out = unpackDigit(out, int64(digit))
	}
	if dscale != 0 {
		if zeros > 0 {
			out = append(out, bytes.Repeat([]byte{'0'}, zeros)...)
		} else if len(out)+zeros < start {
			valueError(ts, "invalid numeric value")
			return vm.NULL
		} else {
			out = out[:len(out)+zeros]
		}
	}
	if exponent != 0 {
		out = append(out, 'E')
		if exponent > 0 {
			out = append(out, '+')
		}
		out = strconv.AppendInt(out, int64(exponent), 10)
	}
	// A digit out of range can be any character; NUL ends C's string.
	if i := bytes.IndexByte(out, 0); i >= 0 {
		out = out[:i]
	}
	s := vm.PyUnicode_DecodeUTF8Bytes(ts, out, vm.CString{})
	if s.IsNULL() {
		return vm.NULL
	}
	return newDecimal(ts, s)
}

func unpackDigitStrippingZeros(out []byte, digit int64) []byte {
	significant := false
	for _, unit := range [...]int64{1000, 100, 10} {
		d := floorDiv(digit, unit)
		if significant = significant || d > 0; significant {
			digit -= d * unit
			out = append(out, byte(d+'0'))
		}
	}
	return append(out, byte(digit+'0'))
}

func unpackDigit(out []byte, digit int64) []byte {
	for _, unit := range [...]int64{1000, 100, 10} {
		d := floorDiv(digit, unit)
		digit -= d * unit
		out = append(out, byte(d+'0'))
	}
	return append(out, byte(digit+'0'))
}

/* ----- network.pyx */

const (
	pgsqlAfInet  = 2 // AF_INET
	pgsqlAfInet6 = 3 // AF_INET + 1
)

// netEncode is _net_encode. bits is the attribute of an ipaddress object, or
// NULL for the whole address.
func netEncode(ts *TS, buf *writeBuffer, ip, bits Value, isCIDR byte, addr func() Value) bool {
	version := attr(ts, ip, strVersion)
	if version.IsNULL() {
		return false
	}
	v, ok := asInt32(ts, version)
	if !ok {
		return false
	}
	family, prefix := byte(pgsqlAfInet), uint32(32)
	if v != 4 {
		family, prefix = pgsqlAfInet6, 128
	}
	if !bits.IsNULL() {
		if bits = attr(ts, bits, strPrefixlen); bits.IsNULL() {
			return false
		}
		if prefix, ok = asUint32(ts, bits); !ok {
			return false
		}
	}
	a := addr()
	if a.IsNULL() {
		return false
	}
	if !vm.PyBytes_CheckExact(a) {
		typeError(ts, "Expected bytes, got %s", typeName(a))
		return false
	}
	b := vm.PyBytes_AS_STRING(a)
	buf.int32(4 + int32(len(b)))
	buf.buf = append(buf.buf, family, byte(prefix), isCIDR, byte(len(b)))
	return buf.write(ts, b)
}

func cidrEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	net := vm.PyObject_CallOneArg(ts, stateOf(ts).ipNetwork, obj)
	return !net.IsNULL() && netEncode(ts, buf, net, net, 1, func() Value {
		a := attr(ts, net, strNetworkAddress)
		if a.IsNULL() {
			return vm.NULL
		}
		return attr(ts, a, strPacked)
	})
}

func inetEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	st := stateOf(ts)
	ip := vm.PyObject_CallOneArg(ts, st.ipAddress, obj)
	if !ip.IsNULL() {
		return netEncode(ts, buf, ip, vm.NULL, 0, func() Value { return attr(ts, ip, strPacked) })
	}
	exc, caught := catch(ts, vm.PyExc_ValueError)
	if !caught {
		return false
	}
	// PostgreSQL accepts *both* CIDR and host values for the host datatype.
	ok := false
	if ip = vm.PyObject_CallOneArg(ts, st.ipInterface, obj); !ip.IsNULL() {
		if net := attr(ts, ip, strNetwork); !net.IsNULL() {
			ok = netEncode(ts, buf, ip, net, 1, func() Value { return attr(ts, ip, strPacked) })
		}
	}
	if !ok {
		raiseWithin(ts, exc, vm.NULL)
	}
	return ok
}

func netDecode(asCIDR bool) decodeFunc {
	kind := "inet"
	return func(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
		h := make([]byte, 0, 4)
		for range 4 {
			b, ok := buf.byte(ts)
			if !ok {
				return vm.NULL
			}
			h = append(h, b)
		}
		family, bits, cidr, size := h[0], h[1], h[2], h[3]
		kind := kind
		if cidr != 0 {
			kind = "cidr"
		}
		if cidr > 1 || (cidr == 1) != asCIDR {
			valueError(ts, "unexpected CIDR flag set in non-cidr value")
			return vm.NULL
		}
		var prefix, length byte
		switch family {
		case pgsqlAfInet:
			prefix, length = 32, 4
		case pgsqlAfInet6:
			prefix, length = 128, 16
		default:
			valueError(ts, `invalid address family in "%s" value`, kind)
			return vm.NULL
		}
		if bits > prefix {
			valueError(ts, `invalid network prefix length in "%s" value`, kind)
			return vm.NULL
		}
		if size != length {
			valueError(ts, `invalid address length in "%s" value`, kind)
			return vm.NULL
		}
		b := buf.read(ts, int(size))
		if b == nil {
			return vm.NULL
		}
		addr := vm.PyBytes_FromStringAndSize(string(b))
		st := stateOf(ts)
		if !asCIDR && bits == prefix {
			return vm.PyObject_CallOneArg(ts, st.ipAddress, addr)
		}
		make := st.ipInterface
		if asCIDR {
			make = st.ipNetwork
		}
		return vm.PyObject_CallOneArg(ts, make, vm.PyTuple_Pack(addr, vm.MakeInt(int64(bits))))
	}
}

/* ----- geometry.pyx */

func item(ts *TS, o Value, i int64) Value {
	if o.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_GetItem(ts, o, vm.MakeInt(i))
}

// writeDouble writes v, a float; it fails when v is NULL.
func writeDouble(ts *TS, buf *writeBuffer, v Value) bool {
	if v.IsNULL() {
		return false
	}
	d, ok := asDouble(ts, v)
	if ok {
		buf.double(d)
	}
	return ok
}

func encodePoint(ts *TS, buf *writeBuffer, point Value) bool {
	return !point.IsNULL() && writeDouble(ts, buf, item(ts, point, 0)) && writeDouble(ts, buf, item(ts, point, 1))
}

func encodePoints(ts *TS, buf *writeBuffer, points Value) bool {
	it := vm.PyObject_GetIter(ts, points)
	if it.IsNULL() {
		return false
	}
	for {
		p := vm.PyIter_Next(ts, it)
		if p.IsNULL() {
			return vm.PyErr_Occurred(ts) == nil
		}
		if vm.X_Py_CheckVisit(ts) || !encodePoint(ts, buf, p) {
			return false
		}
	}
}

func doubles(ts *TS, buf *frBuffer, out []Value) bool {
	for i := range out {
		d, ok := buf.double(ts)
		if !ok {
			return false
		}
		out[i] = vm.MakeFloat(d)
	}
	return true
}

// makeGeometry is pgproto_types.name(*args).
func makeGeometry(ts *TS, name internedString, args ...Value) Value {
	class := attr(ts, stateOf(ts).types, name)
	if class.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_Vectorcall(ts, class, args, nil)
}

func decodePoints(ts *TS, buf *frBuffer) ([]Value, bool) {
	n, ok := buf.int32(ts)
	if !ok {
		return nil, false
	}
	if n < 0 {
		vm.PyErr_BadInternalCall(ts) // PyTuple_New's error
		return nil, false
	}
	if !buf.holds(ts, int64(n), 16) {
		return nil, false
	}
	points := make([]Value, 0, n)
	for range n {
		var xy [2]Value
		if vm.X_Py_CheckVisit(ts) || !doubles(ts, buf, xy[:]) {
			return nil, false
		}
		p := makeGeometry(ts, strPoint, xy[0], xy[1])
		if p.IsNULL() {
			return nil, false
		}
		points = append(points, p)
	}
	return points, true
}

// twoPointsEncode is box_encode and lseg_encode.
func twoPointsEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	buf.int32(32)
	a, b := item(ts, obj, 0), vm.NULL
	if !a.IsNULL() {
		b = item(ts, obj, 1)
	}
	return !b.IsNULL() && encodePoint(ts, buf, a) && encodePoint(ts, buf, b)
}

func boxDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	var c [4]Value
	if !doubles(ts, buf, c[:]) {
		return vm.NULL
	}
	high := makeGeometry(ts, strPoint, c[0], c[1])
	if high.IsNULL() {
		return vm.NULL
	}
	low := makeGeometry(ts, strPoint, c[2], c[3])
	if low.IsNULL() {
		return vm.NULL
	}
	return makeGeometry(ts, strBox, high, low)
}

func lineEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	buf.int32(24)
	return writeDouble(ts, buf, item(ts, obj, 0)) && writeDouble(ts, buf, item(ts, obj, 1)) && writeDouble(ts, buf, item(ts, obj, 2))
}

func lineDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	var c [3]Value
	if !doubles(ts, buf, c[:]) {
		return vm.NULL
	}
	return makeGeometry(ts, strLine, c[:]...)
}

func lsegDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	var c [4]Value
	if !doubles(ts, buf, c[:]) {
		return vm.NULL
	}
	return makeGeometry(ts, strLineSegment, vm.PyTuple_Pack(c[0], c[1]), vm.PyTuple_Pack(c[2], c[3]))
}

func pointEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	buf.int32(16)
	return encodePoint(ts, buf, obj)
}

func pointDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	var c [2]Value
	if !doubles(ts, buf, c[:]) {
		return vm.NULL
	}
	return makeGeometry(ts, strPoint, c[:]...)
}

func pathEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	closed := int64(0)
	if vm.PyTuple_Check(obj) {
		closed = 1
	} else if !vm.PyList_Check(obj) {
		class := attr(ts, stateOf(ts).types, strPath)
		if class.IsNULL() {
			return false
		}
		switch vm.PyObject_IsInstance(ts, obj, class) {
		case -1:
			return false
		case 1:
			v := attr(ts, obj, strIsClosed)
			if v.IsNULL() {
				return false
			}
			var ok bool
			if closed, ok = asSigned(ts, v, 8, "int8_t"); !ok {
				return false
			}
		}
	}
	n := vm.PyObject_Size(ts, obj)
	if n < 0 {
		return false
	}
	if n > (maxInt32-5)/16 {
		valueError(ts, "path value too long")
		return false
	}
	buf.int32(int32(1 + 4 + 16*n))
	buf.byte(byte(closed))
	buf.int32(int32(n))
	return encodePoints(ts, buf, obj)
}

func pathDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	closed, ok := buf.byte(ts)
	if !ok {
		return vm.NULL
	}
	class := attr(ts, stateOf(ts).types, strPath)
	if class.IsNULL() {
		return vm.NULL
	}
	points, ok := decodePoints(ts, buf)
	if !ok {
		return vm.NULL
	}
	return callKw(ts, class, points, keyword{strIsClosed, vm.PyBool_FromLong(closed == 1)})
}

func polyEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	n := vm.PyObject_Size(ts, obj)
	if n < 0 {
		return false
	}
	if n > (maxInt32-4)/16 {
		valueError(ts, "polygon value too long")
		return false
	}
	buf.int32(int32(4 + 16*n))
	buf.int32(int32(n))
	return encodePoints(ts, buf, obj)
}

func polyDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	points, ok := decodePoints(ts, buf)
	if !ok {
		return vm.NULL
	}
	return makeGeometry(ts, strPolygon, points...)
}

func circleEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	buf.int32(24)
	return writeDouble(ts, buf, item(ts, item(ts, obj, 0), 0)) && writeDouble(ts, buf, item(ts, item(ts, obj, 0), 1)) &&
		writeDouble(ts, buf, item(ts, obj, 1))
}

func circleDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	var c [3]Value
	if !doubles(ts, buf, c[:]) {
		return vm.NULL
	}
	return makeGeometry(ts, strCircle, vm.PyTuple_Pack(c[0], c[1]), c[2])
}
