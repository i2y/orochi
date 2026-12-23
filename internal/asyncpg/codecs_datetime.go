// Translates asyncpg/pgproto/codecs/datetime.pyx.
//
// orochi: values of the exact classes of datetime are read and made without
// Python calls when they are in range. All others take the way of the original,
// which gives the errors.

package asyncpg

import (
	"math"

	"github.com/i2y/orochi/internal/vm"
)

const (
	pgTime64Infinity         = math.MaxInt64
	pgTime64NegativeInfinity = math.MinInt64
	pgDateInfinity           = math.MaxInt32
	pgDateNegativeInfinity   = math.MinInt32

	// The ordinals of 2000-01-01, and of the first and the last date.
	pgEpochOrdinal            = 730120
	infinityDateOrdinal       = 3652059
	negativeInfinityDateOrd   = 1
	infinityDatetimeTS        = 252455615999999999
	negativeInfinityDatetimTS = -63082281600000000

	secondsPerDay = 86400
)

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

// ordinalOf returns the proleptic Gregorian ordinal of a date, of which
// 0001-01-01 has 1.
func ordinalOf(year, month, day int) int64 {
	y := int64(year)
	m := int64(month)
	if m <= 2 {
		y--
		m += 12
	}
	return 365*y + y/4 - y/100 + y/400 + (153*(m-3)+2)/5 + int64(day) - 306
}

// dateOf is the inverse of ordinalOf for an ordinal that a date can have.
func dateOf(ordinal int64) (year, month, day int) {
	z := ordinal + 305 // days since 0000-03-01
	era := z / 146097
	doe := z % 146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	y := yoe + era*400
	m := mp + 3
	if m > 12 {
		m -= 12
		y++
	}
	return int(y), int(m), int(doy - (153*mp+2)/5 + 1)
}

// attrLong is PyLong_AsLong(o.name).
func attrLong(ts *TS, o Value, name internedString) (int64, bool) {
	v := attr(ts, o, name)
	if v.IsNULL() {
		return 0, false
	}
	n := vm.PyLong_AsLong(ts, v)
	return n, n != -1 || vm.PyErr_Occurred(ts) == nil
}

// encodeTime is _encode_time.
func encodeTime(buf *writeBuffer, seconds int64, microseconds int32) {
	ts := seconds*1000000 + int64(microseconds)
	switch ts {
	case infinityDatetimeTS:
		ts = pgTime64Infinity
	case negativeInfinityDatetimTS:
		ts = pgTime64NegativeInfinity
	}
	buf.int64(ts)
}

// decodeTime is _decode_time: inf is 1 or -1 for an infinity.
func decodeTime(ts *TS, buf *frBuffer) (seconds int64, microseconds, inf int, ok bool) {
	t, ok := buf.int64(ts)
	switch {
	case !ok:
	case t == pgTime64Infinity:
		inf = 1
	case t == pgTime64NegativeInfinity:
		inf = -1
	default:
		seconds = floorDiv(t, 1000000)
		microseconds = int(t - seconds*1000000)
	}
	return
}

/* ----- date */

func dateEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	var ordinal int32
	if vm.PyDate_CheckExact(obj) || vm.PyDateTime_CheckExact(obj) {
		ordinal = int32(ordinalOf(vm.GET_YEAR(obj), vm.GET_MONTH(obj), vm.GET_DAY(obj)))
	} else {
		v := call(ts, obj, strToordinal)
		if v.IsNULL() {
			return false
		}
		n := vm.PyLong_AsLong(ts, v)
		if n == -1 && vm.PyErr_Occurred(ts) != nil {
			return false
		}
		ordinal = int32(n)
	}
	switch ordinal {
	case infinityDateOrdinal:
		ordinal = pgDateInfinity
	case negativeInfinityDateOrd:
		ordinal = pgDateNegativeInfinity
	default:
		ordinal -= pgEpochOrdinal
	}
	buf.int32(4)
	buf.int32(ordinal)
	return true
}

func dateDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int32(ts)
	switch {
	case !ok:
		return vm.NULL
	case n == pgDateInfinity:
		return stateOf(ts).infinityDate
	case n == pgDateNegativeInfinity:
		return stateOf(ts).negativeInfinityDate
	}
	n += pgEpochOrdinal
	if n >= negativeInfinityDateOrd && n <= infinityDateOrdinal {
		y, m, d := dateOf(int64(n))
		return vm.PyDate_FromDate(ts, y, m, d)
	}
	return vm.PyObject_CallOneArg(ts, stateOf(ts).dateFromOrdinal, vm.MakeInt(int64(n)))
}

/* ----- timestamp */

// checkDatetime makes a datetime of a date. ok is false when obj is neither.
func checkDatetime(ts *TS, obj Value, local bool) (Value, bool) {
	if vm.PyDateTime_Check(obj) {
		return obj, true
	}
	if !vm.PyDate_Check(obj) {
		typeError(ts, "expected a datetime.date or datetime.datetime instance, got %R", str(typeName(obj)))
		return vm.NULL, false
	}
	var args [3]Value
	for i, name := range [...]internedString{strYear, strMonth, strDay} {
		if args[i] = attr(ts, obj, name); args[i].IsNULL() {
			return vm.NULL, false
		}
	}
	class := vm.TypeValue(&vm.PyDateTime_DateTimeType)
	if !local {
		obj = vm.PyObject_Vectorcall(ts, class, args[:], nil)
		return obj, !obj.IsNULL()
	}
	zone := localTimezone(ts)
	if zone.IsNULL() {
		return vm.NULL, false
	}
	obj = callKw(ts, class, args[:], keyword{strTzinfo, zone})
	return obj, !obj.IsNULL()
}

// localTimezone is _local_timezone.
func localTimezone(ts *TS) Value {
	d := call(ts, vm.TypeValue(&vm.PyDateTime_DateTimeType), strNow, vm.CONST_UTC())
	if d.IsNULL() {
		return vm.NULL
	}
	if d = call(ts, d, strAstimezone); d.IsNULL() {
		return vm.NULL
	}
	if d = call(ts, d, strUtcoffset); d.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_CallOneArg(ts, vm.TypeValue(&vm.PyDateTime_TimeZoneType), d)
}

// datetimeSeconds returns the seconds of an exact datetime since 2000-01-01 on
// its own clock.
func datetimeSeconds(obj Value) int64 {
	return (ordinalOf(vm.GET_YEAR(obj), vm.GET_MONTH(obj), vm.GET_DAY(obj))-pgEpochOrdinal)*secondsPerDay +
		int64(vm.DATE_GET_HOUR(obj))*3600 + int64(vm.DATE_GET_MINUTE(obj))*60 + int64(vm.DATE_GET_SECOND(obj))
}

// encodeDelta writes the time obj - epoch.
func encodeDelta(ts *TS, buf *writeBuffer, obj, epoch Value) bool {
	delta := vm.PyNumber_Subtract(ts, obj, epoch)
	if delta.IsNULL() {
		return false
	}
	days, ok := attrLong(ts, delta, strDays)
	if !ok {
		return false
	}
	seconds, ok := attrLong(ts, delta, strSeconds)
	if !ok {
		return false
	}
	microseconds, ok := attrLong(ts, delta, strMicroseconds)
	if !ok {
		return false
	}
	encodeTime(buf, days*secondsPerDay+seconds, int32(microseconds))
	return true
}

func timestampEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	obj, ok := checkDatetime(ts, obj, false)
	if !ok {
		return false
	}
	buf.int32(8)
	if vm.PyDateTime_CheckExact(obj) && !vm.HASTZINFO(obj) {
		encodeTime(buf, datetimeSeconds(obj), int32(vm.DATE_GET_MICROSECOND(obj)))
		return true
	}
	return encodeDelta(ts, buf, obj, stateOf(ts).epoch)
}

func timestamptzEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	obj, ok := checkDatetime(ts, obj, true)
	if !ok {
		return false
	}
	st := stateOf(ts)
	buf.int32(8)
	utc := vm.CONST_UTC()
	if vm.PyDateTime_CheckExact(obj) && vm.HASTZINFO(obj) && vm.Is(vm.GET_DT_TZINFO(obj), utc) {
		// It is not equal to the infinities, which are naive.
		encodeTime(buf, datetimeSeconds(obj), int32(vm.DATE_GET_MICROSECOND(obj)))
		return true
	}
	for _, inf := range [...]struct {
		datetime Value
		time     int64
	}{{st.infinityDatetime, pgTime64Infinity}, {st.negativeInfinityDatetime, pgTime64NegativeInfinity}} {
		switch vm.PyObject_RichCompareBool(ts, obj, inf.datetime, vm.Py_EQ) {
		case -1:
			return false
		case 1:
			buf.int64(inf.time)
			return true
		}
	}
	if obj = call(ts, obj, strAstimezone, utc); obj.IsNULL() {
		return false
	}
	return encodeDelta(ts, buf, obj, st.epochUTC)
}

// decodeTimestamp is timestamp_decode and timestamptz_decode.
func decodeTimestamp(ts *TS, buf *frBuffer, zone Value) Value {
	seconds, microseconds, inf, ok := decodeTime(ts, buf)
	switch {
	case !ok:
		return vm.NULL
	case inf > 0:
		return stateOf(ts).infinityDatetime
	case inf < 0:
		return stateOf(ts).negativeInfinityDatetime
	}
	days := floorDiv(seconds, secondsPerDay)
	if n := days + pgEpochOrdinal; n >= negativeInfinityDateOrd && n <= infinityDateOrdinal {
		s := int(seconds - days*secondsPerDay)
		y, m, d := dateOf(n)
		return vm.PyDateTime_FromDateAndTime(ts, y, m, d, s/3600, s/60%60, s%60, microseconds, zone)
	}
	vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "date value out of range")
	return vm.NULL
}

func timestampDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	return decodeTimestamp(ts, buf, vm.Py_None)
}

func timestamptzDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	return decodeTimestamp(ts, buf, vm.CONST_UTC())
}

/* ----- time */

// clockOf returns the time of day of obj, a time or a datetime.
func clockOf(ts *TS, obj Value) (seconds int64, microseconds int32, ok bool) {
	if vm.PyTime_CheckExact(obj) {
		return int64(vm.TIME_GET_HOUR(obj))*3600 + int64(vm.TIME_GET_MINUTE(obj))*60 + int64(vm.TIME_GET_SECOND(obj)),
			int32(vm.TIME_GET_MICROSECOND(obj)), true
	}
	var parts [4]int64
	for i, name := range [...]internedString{strHour, strMinute, strSecond, strMicrosecond} {
		if parts[i], ok = attrLong(ts, obj, name); !ok {
			return 0, 0, false
		}
	}
	return parts[0]*3600 + parts[1]*60 + parts[2], int32(parts[3]), true
}

func timeEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	seconds, microseconds, ok := clockOf(ts, obj)
	if ok {
		buf.int32(8)
		encodeTime(buf, seconds, microseconds)
	}
	return ok
}

func timeDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	seconds, microseconds, _, ok := decodeTime(ts, buf)
	if !ok {
		return vm.NULL
	}
	if seconds >= 0 && seconds < secondsPerDay {
		s := int(seconds)
		return vm.PyTime_FromTime(ts, s/3600, s/60%60, s%60, microseconds, vm.Py_None)
	}
	// The divisions are of floating point numbers.
	minutes := int64(float64(seconds) / 60)
	hours := int64(float64(minutes) / 60)
	return vm.PyObject_Vectorcall(ts, vm.TypeValue(&vm.PyDateTime_TimeType), []Value{vm.MakeInt(hours),
		vm.MakeInt(minutes - floorDiv(minutes, 60)*60), vm.MakeInt(seconds - floorDiv(seconds, 60)*60), vm.MakeInt(int64(microseconds))}, nil)
}

func timetzEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	zone := attr(ts, obj, strTzinfo)
	if zone.IsNULL() {
		return false
	}
	offset := call(ts, zone, strUtcoffset, vm.Py_None)
	if offset.IsNULL() {
		return false
	}
	days, ok := attrLong(ts, offset, strDays)
	if !ok {
		return false
	}
	offsetSeconds, ok := attrLong(ts, offset, strSeconds)
	if !ok {
		return false
	}
	seconds, microseconds, ok := clockOf(ts, obj)
	if !ok {
		return false
	}
	buf.int32(12)
	encodeTime(buf, seconds, microseconds)
	// In Python utcoffset() is the difference between the local time and the
	// UTC, whereas in PostgreSQL it's the opposite.
	buf.int32(-(int32(days)*secondsPerDay + int32(offsetSeconds)))
	return true
}

func timetzDecode(ts *TS, st *connectionSettings, buf *frBuffer) Value {
	t := timeDecode(ts, st, buf)
	if t.IsNULL() {
		return vm.NULL
	}
	n, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	delta := vm.PyDelta_FromDSU(ts, 0, -int(n/60)*60, 0)
	if delta.IsNULL() {
		return vm.NULL
	}
	zone := vm.PyObject_CallOneArg(ts, vm.TypeValue(&vm.PyDateTime_TimeZoneType), delta)
	if zone.IsNULL() {
		return vm.NULL
	}
	return vm.PyTime_FromTime(ts, vm.TIME_GET_HOUR(t), vm.TIME_GET_MINUTE(t), vm.TIME_GET_SECOND(t), vm.TIME_GET_MICROSECOND(t), zone)
}

/* ----- interval */

func intervalEncode(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	days, ok := attrLong(ts, obj, strDays)
	if !ok {
		return false
	}
	seconds, ok := attrLong(ts, obj, strSeconds)
	if !ok {
		return false
	}
	microseconds, ok := attrLong(ts, obj, strMicroseconds)
	if !ok {
		return false
	}
	buf.int32(16)
	encodeTime(buf, seconds, int32(microseconds))
	buf.int32(int32(days))
	buf.int32(0) // months
	return true
}

func intervalDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	seconds, microseconds, _, ok := decodeTime(ts, buf)
	if !ok {
		return vm.NULL
	}
	days, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	months, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	// Both years and months have the sign of months.
	years, rest := months/12, months%12
	if months == math.MinInt32 {
		years, rest = 178956971, -4 // What C makes of -months, which is negative.
	}
	// The sum is an int32 in the original, too.
	n := int64(days + rest*30 + years*365)
	if n > -999999999 && n < 999999999-math.MaxInt64/1000000/secondsPerDay {
		s := floorDiv(seconds, secondsPerDay)
		return vm.PyDelta_FromDSU(ts, int(n+s), int(seconds-s*secondsPerDay), microseconds)
	}
	return vm.PyObject_Vectorcall(ts, vm.TypeValue(&vm.PyDateTime_DeltaType),
		[]Value{vm.MakeInt(n), vm.MakeInt(seconds), vm.MakeInt(int64(microseconds))}, nil)
}

/* ----- the exchange format 'tuple' */

// tupleItems returns the items of obj when there are n of them.
func tupleItems(ts *TS, obj Value, n int, format string) ([]Value, bool) {
	size := vm.PyObject_Size(ts, obj)
	if size < 0 {
		return nil, false
	}
	if size != n {
		valueError(ts, format, size)
		return nil, false
	}
	items := make([]Value, n)
	for i := range items {
		if items[i] = vm.PyObject_GetItem(ts, obj, vm.MakeInt(int64(i))); items[i].IsNULL() {
			return nil, false
		}
	}
	return items, true
}

func dateEncodeTuple(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	a, ok := tupleItems(ts, obj, 1, "date tuple encoder: expecting 1 element in tuple, got %d")
	if !ok {
		return false
	}
	n, ok := asInt32(ts, a[0])
	if ok {
		buf.int32(4)
		buf.int32(n)
	}
	return ok
}

func dateDecodeTuple(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	return vm.PyTuple_Pack(vm.MakeInt(int64(n)))
}

// int64TupleEncode is timestamp_encode_tuple and time_encode_tuple.
func int64TupleEncode(kind string) encodeFunc {
	format := kind + " tuple encoder: expecting 1 element in tuple, got %d"
	return func(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
		a, ok := tupleItems(ts, obj, 1, format)
		if !ok {
			return false
		}
		n, ok := asInt64(ts, a[0])
		if ok {
			buf.int32(8)
			buf.int64(n)
		}
		return ok
	}
}

func int64TupleDecode(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	n, ok := buf.int64(ts)
	if !ok {
		return vm.NULL
	}
	return vm.PyTuple_Pack(vm.MakeInt(n))
}

func timetzEncodeTuple(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	a, ok := tupleItems(ts, obj, 2, "time tuple encoder: expecting 2 elements2 in tuple, got %d")
	if !ok {
		return false
	}
	microseconds, ok := asInt64(ts, a[0])
	if !ok {
		return false
	}
	offset, ok := asInt32(ts, a[1])
	if ok {
		buf.int32(12)
		buf.int64(microseconds)
		buf.int32(offset)
	}
	return ok
}

func timetzDecodeTuple(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	microseconds, ok := buf.int64(ts)
	if !ok {
		return vm.NULL
	}
	offset, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	return vm.PyTuple_Pack(vm.MakeInt(microseconds), vm.MakeInt(int64(offset)))
}

func intervalEncodeTuple(ts *TS, _ *connectionSettings, buf *writeBuffer, obj Value) bool {
	if !vm.PyTuple_Check(obj) {
		// The original reads any object as if it were a tuple.
		typeError(ts, "Expected tuple, got %s", typeName(obj))
		return false
	}
	a, ok := tupleItems(ts, obj, 3, "interval tuple encoder: expecting 3 elements in tuple, got %d")
	if !ok {
		return false
	}
	months, ok := asInt32(ts, a[0])
	if !ok {
		return false
	}
	days, ok := asInt32(ts, a[1])
	if !ok {
		return false
	}
	microseconds, ok := asInt64(ts, a[2])
	if ok {
		buf.int32(16)
		buf.int64(microseconds)
		buf.int32(days)
		buf.int32(months)
	}
	return ok
}

func intervalDecodeTuple(ts *TS, _ *connectionSettings, buf *frBuffer) Value {
	microseconds, ok := buf.int64(ts)
	if !ok {
		return vm.NULL
	}
	days, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	months, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	return vm.PyTuple_Pack(vm.MakeInt(int64(months)), vm.MakeInt(int64(days)), vm.MakeInt(microseconds))
}
