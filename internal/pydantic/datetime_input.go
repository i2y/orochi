// Translates src/input/datetime.rs without its class TzInfo, and the methods
// validate_date, validate_time, validate_datetime and validate_timedelta of
// src/input/input_python.rs, input_json.rs and input_string.rs.

package pydantic

import (
	"math"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/pydantic/speedate"
	"github.com/i2y/orochi/internal/vm"
)

/* ----- Rust's casts and conversions of numbers */

// satInt64 is f as i64: it saturates, and NaN is 0.
func satInt64(f float64) int64 {
	switch {
	case f != f:
		return 0
	case f >= 1<<63:
		return math.MaxInt64
	case f < -1<<63:
		return math.MinInt64
	}
	return int64(f)
}

// satInt32 is f as i32.
func satInt32(f float64) int32 {
	return int32(min(max(satInt64(f), math.MinInt32), math.MaxInt32))
}

// satUint64 is f as u64.
func satUint64(f float64) uint64 {
	switch {
	case !(f > 0):
		return 0
	case f >= 1<<64:
		return math.MaxUint64
	}
	return uint64(f)
}

// satUint32 is f as u32.
func satUint32(f float64) uint32 { return uint32(min(satUint64(f), math.MaxUint32)) }

// fract is f.fract().
func fract(f float64) float64 { return f - math.Trunc(f) }

// extractInt is the extraction of an integer type that a C long holds, whose
// smallest and largest values are least and most.
func extractInt(ts *TS, v Value, least, most int64) (int64, bool) {
	n, ok := extractI64(ts, v)
	if !ok {
		return 0, false
	}
	switch {
	case n > most:
		setError(ts, vm.PyExc_OverflowError, "number too large to fit in target type")
		return 0, false
	case n < least:
		setError(ts, vm.PyExc_OverflowError, "number too small to fit in target type")
		return 0, false
	}
	return n, true
}

func extractI32(ts *TS, v Value) (int32, bool) {
	n, ok := extractInt(ts, v, math.MinInt32, math.MaxInt32)
	return int32(n), ok
}

// extractF64 is extract::<f64>.
func extractF64(ts *TS, v Value) (float64, bool) {
	f := vm.PyFloat_AsDouble(ts, v)
	if f == -1 && vm.PyErr_Occurred(ts) != nil {
		return 0, false
	}
	return f, true
}

// tryF64 is extractF64 without the exception.
func tryF64(ts *TS, v Value) (float64, bool) {
	f, ok := extractF64(ts, v)
	if !ok {
		vm.PyErr_Clear(ts)
	}
	return f, ok
}

// intAttribute is v.getattr(name)?.extract()? for an integer type.
func intAttribute(ts *TS, v Value, name internedString, least, most int64) (int64, bool) {
	a := vm.PyObject_GetAttr(ts, v, name.value(ts))
	if a.IsNULL() {
		return 0, false
	}
	return extractInt(ts, a, least, most)
}

// callTotalSeconds is delta.call_method0("total_seconds")?.extract::<f64>()?.
func callTotalSeconds(ts *TS, delta Value) (float64, bool) {
	if vm.PyDelta_CheckExact(delta) {
		return exactTotalSeconds(delta), true
	}
	v := vm.PyObject_CallMethodNoArgs(ts, delta, strTotalSeconds.value(ts))
	if v.IsNULL() {
		return 0, false
	}
	return extractF64(ts, v)
}

/* ----- the values */

// eitherDate is EitherDate: a date of speedate, or a datetime.date when py is
// not NULL. The other three types are made in the same way.
type eitherDate struct {
	py  Value
	raw speedate.Date
}

type eitherTime struct {
	py  Value
	raw speedate.Time
}

type eitherDateTime struct {
	py  Value
	raw speedate.DateTime
}

// eitherTimedelta is EitherTimedelta: PyExact and PySubclass differ by the
// class of py.
type eitherTimedelta struct {
	py  Value
	raw speedate.Duration
}

// dateFromPy is pydate_as_date: the date in a datetime.date or
// datetime.datetime. It returns false with an exception set on failure, which
// only a subclass can cause.
func dateFromPy(ts *TS, v Value) (speedate.Date, bool) {
	if vm.PyDate_CheckExact(v) {
		return dateFields(v), true
	}
	return dateAttributes(ts, v)
}

// dateFields is pydateaccess_as_date.
func dateFields(v Value) speedate.Date {
	return speedate.Date{Year: uint16(vm.GET_YEAR(v)), Month: uint8(vm.GET_MONTH(v)), Day: uint8(vm.GET_DAY(v))}
}

// dateAttributes is py_any_date_as_date.
func dateAttributes(ts *TS, v Value) (d speedate.Date, ok bool) {
	year, ok := intAttribute(ts, v, strYear, 0, math.MaxUint16)
	if !ok {
		return d, false
	}
	month, ok := intAttribute(ts, v, strMonth, 0, math.MaxUint8)
	if !ok {
		return d, false
	}
	day, ok := intAttribute(ts, v, strDay, 0, math.MaxUint8)
	if !ok {
		return d, false
	}
	return speedate.Date{Year: uint16(year), Month: uint8(month), Day: uint8(day)}, true
}

// asRaw is as_raw.
func (d eitherDate) asRaw(ts *TS) (speedate.Date, bool) {
	if d.py.IsNULL() {
		return d.raw, true
	}
	return dateFromPy(ts, d.py)
}

const yearZero = "year 0 is out of range"

// tryIntoPy is try_into_py.
func (d eitherDate) tryIntoPy(ts *TS, in input) (Value, *valError) {
	if !d.py.IsNULL() {
		return d.py, nil
	}
	if d.raw.Year == 0 {
		return vm.NULL, newValError(errDateParsing(yearZero), in)
	}
	return orInternal(vm.PyDate_FromDate(ts, int(d.raw.Year), int(d.raw.Month), int(d.raw.Day)))
}

// orInternal is the result of a call that returns NULL with an exception set.
func orInternal(v Value) (Value, *valError) {
	if v.IsNULL() {
		return vm.NULL, errInternal
	}
	return v, nil
}

// timeFromPy is pytime_as_time: the time in a datetime.time.
func timeFromPy(ts *TS, v Value) (speedate.Time, bool) {
	if !vm.PyTime_CheckExact(v) {
		return timeAttributes(ts, v, vm.Py_None)
	}
	t := speedate.Time{
		Hour:        uint8(vm.TIME_GET_HOUR(v)),
		Minute:      uint8(vm.TIME_GET_MINUTE(v)),
		Second:      uint8(vm.TIME_GET_SECOND(v)),
		Microsecond: uint32(vm.TIME_GET_MICROSECOND(v)),
	}
	var ok bool
	t.TzOffset, ok = tzOffsetFromTzinfo(ts, vm.GET_TIME_TZINFO(v), vm.Py_None)
	return t, ok
}

// timeAttributes is py_any_time_as_time. dt is what utcoffset() gets.
func timeAttributes(ts *TS, v, dt Value) (t speedate.Time, ok bool) {
	tzinfo := vm.PyObject_GetAttr(ts, v, strTzinfo.value(ts))
	if tzinfo.IsNULL() {
		return t, false
	}
	offset, ok := tzOffsetFromTzinfo(ts, tzinfo, dt)
	if !ok {
		return t, false
	}
	hour, ok := intAttribute(ts, v, strHour, 0, math.MaxUint8)
	if !ok {
		return t, false
	}
	minute, ok := intAttribute(ts, v, strMinute, 0, math.MaxUint8)
	if !ok {
		return t, false
	}
	second, ok := intAttribute(ts, v, strSecond, 0, math.MaxUint8)
	if !ok {
		return t, false
	}
	microsecond, ok := intAttribute(ts, v, strMicrosecond, 0, math.MaxUint32)
	if !ok {
		return t, false
	}
	return speedate.Time{Hour: uint8(hour), Minute: uint8(minute), Second: uint8(second),
		Microsecond: uint32(microsecond), TzOffset: offset}, true
}

// tzOffsetFromTzinfo is tz_offset_from_tzinfo; None has no offset either.
func tzOffsetFromTzinfo(ts *TS, tzinfo, dt Value) (offset speedate.TzOffset, ok bool) {
	if vm.Is(tzinfo, vm.Py_None) {
		return offset, true
	}
	delta := vm.PyObject_CallMethodOneArg(ts, tzinfo, strUtcoffset.value(ts), dt)
	if delta.IsNULL() {
		return offset, false
	}
	// utcoffset() can return None.
	if vm.Is(delta, vm.Py_None) {
		return offset, true
	}
	seconds, ok := callTotalSeconds(ts, delta)
	if !ok {
		return offset, false
	}
	return speedate.Offset(satInt32(math.Round(seconds))), true
}

func (t eitherTime) asRaw(ts *TS) (speedate.Time, bool) {
	if t.py.IsNULL() {
		return t.raw, true
	}
	return timeFromPy(ts, t.py)
}

// intoPy is into_pyobject: NULL with an exception set on failure.
func (t eitherTime) intoPy(ts *TS) Value {
	if !t.py.IsNULL() {
		return t.py
	}
	tzinfo := timeAsTzinfo(ts, t.raw)
	if tzinfo.IsNULL() {
		return vm.NULL
	}
	return vm.PyTime_FromTime(ts, int(t.raw.Hour), int(t.raw.Minute), int(t.raw.Second), int(t.raw.Microsecond), tzinfo)
}

// timeAsTzinfo is time_as_tzinfo: a TzInfo, or None for a naive time.
func timeAsTzinfo(ts *TS, t speedate.Time) Value {
	if !t.TzOffset.Valid {
		return vm.Py_None
	}
	return newTzInfo(ts, t.TzOffset.Seconds)
}

// dateTimeFromPy is pydatetime_as_datetime: the value of a datetime.datetime.
func dateTimeFromPy(ts *TS, v Value) (dt speedate.DateTime, ok bool) {
	if !vm.PyDateTime_CheckExact(v) {
		if dt.Date, ok = dateAttributes(ts, v); !ok {
			return dt, false
		}
		dt.Time, ok = timeAttributes(ts, v, v)
		return dt, ok
	}
	dt.Date = dateFields(v)
	dt.Time = speedate.Time{
		Hour:        uint8(vm.DATE_GET_HOUR(v)),
		Minute:      uint8(vm.DATE_GET_MINUTE(v)),
		Second:      uint8(vm.DATE_GET_SECOND(v)),
		Microsecond: uint32(vm.DATE_GET_MICROSECOND(v)),
	}
	dt.Time.TzOffset, ok = tzOffsetFromTzinfo(ts, vm.GET_DT_TZINFO(v), v)
	return dt, ok
}

func (d *eitherDateTime) asRaw(ts *TS) (speedate.DateTime, bool) {
	if d.py.IsNULL() {
		return d.raw, true
	}
	return dateTimeFromPy(ts, d.py)
}

func (d *eitherDateTime) tryIntoPy(ts *TS, in input) (Value, *valError) {
	if !d.py.IsNULL() {
		return d.py, nil
	}
	date, t := d.raw.Date, d.raw.Time
	if date.Year == 0 {
		return vm.NULL, newValError(errDatetimeParsing(yearZero), in)
	}
	tzinfo := timeAsTzinfo(ts, t)
	if tzinfo.IsNULL() {
		return vm.NULL, errInternal
	}
	return orInternal(vm.PyDateTime_FromDateAndTime(ts, int(date.Year), int(date.Month), int(date.Day),
		int(t.Hour), int(t.Minute), int(t.Second), int(t.Microsecond), tzinfo))
}

// timedeltaFromPy is EitherTimedelta::try_from: false when v is not a
// datetime.timedelta.
func timedeltaFromPy(v Value) (eitherTimedelta, bool) {
	return eitherTimedelta{py: v}, vm.PyDelta_Check(v)
}

// intoPy is into_pyobject: NULL with an exception set on failure.
func (d eitherTimedelta) intoPy(ts *TS) Value {
	if !d.py.IsNULL() {
		return d.py
	}
	return durationAsPyTimedelta(ts, d.raw)
}

// toDuration is to_duration.
func (d eitherTimedelta) toDuration(ts *TS) (speedate.Duration, bool) {
	switch {
	case d.py.IsNULL():
		return d.raw, true
	case vm.PyDelta_CheckExact(d.py):
		return exactDuration(d.py), true
	}
	return subclassDuration(ts, d.py)
}

// signedParts returns the seconds and the microseconds of a Raw or PyExact
// timedelta, both with the sign.
func (d eitherTimedelta) signedParts() (seconds, microseconds int64) {
	if d.py.IsNULL() {
		seconds = 86_400*int64(d.raw.Day) + int64(d.raw.Second)
		microseconds = int64(d.raw.Microsecond)
		if !d.raw.Positive {
			seconds, microseconds = -seconds, -microseconds
		}
		return seconds, microseconds
	}
	return exactParts(d.py)
}

func exactParts(v Value) (seconds, microseconds int64) {
	return 86_400*int64(vm.GET_TD_DAYS(v)) + int64(vm.GET_TD_SECONDS(v)), int64(vm.GET_TD_MICROSECONDS(v))
}

// microsFit reports whether seconds*1_000_000 fits in an int64 (checked_mul).
func microsFit(seconds int64) bool {
	const most = math.MaxInt64 / 1_000_000
	return -most <= seconds && seconds <= most
}

func exactTotalSeconds(v Value) float64 {
	seconds, microseconds := exactParts(v)
	return partsTotalSeconds(seconds, microseconds)
}

func partsTotalSeconds(seconds, microseconds int64) float64 {
	if microsFit(seconds) {
		return float64(seconds*1_000_000+microseconds) / 1_000_000
	}
	return float64(seconds) + float64(float64(microseconds)/1_000_000)
}

// totalSeconds is total_seconds.
func (d eitherTimedelta) totalSeconds(ts *TS) (float64, bool) {
	if !d.py.IsNULL() && !vm.PyDelta_CheckExact(d.py) {
		return callTotalSeconds(ts, d.py)
	}
	return partsTotalSeconds(d.signedParts()), true
}

// totalMilliseconds is total_milliseconds. The crate divides the seconds of a
// subclass by 1000 where it should multiply, and forgets the factor for a Raw
// one of more than 292,000 years.
func (d eitherTimedelta) totalMilliseconds(ts *TS) (float64, bool) {
	if !d.py.IsNULL() && !vm.PyDelta_CheckExact(d.py) {
		seconds, ok := callTotalSeconds(ts, d.py)
		return seconds / 1000, ok
	}
	seconds, microseconds := d.signedParts()
	switch {
	case microsFit(seconds):
		return float64(seconds*1_000_000+microseconds) / 1_000, true
	case d.py.IsNULL():
		return float64(seconds) + float64(float64(microseconds)/1_000), true
	}
	return float64(float64(seconds)*1_000) + float64(float64(microseconds)/1_000), true
}

// exactDuration is pytimedelta_exact_as_duration.
func exactDuration(v Value) speedate.Duration {
	// The days can be negative; the seconds and microseconds never are.
	days, seconds, microseconds := vm.GET_TD_DAYS(v), vm.GET_TD_SECONDS(v), vm.GET_TD_MICROSECONDS(v)
	positive := days >= 0
	if !positive {
		if microseconds != 0 {
			seconds++
			microseconds = 1_000_000 - microseconds
		}
		if seconds != 0 {
			days++
			seconds = 86_400 - seconds
		}
		days = -days
	}
	// The values are in range: there is no error.
	d, _ := speedate.NewDuration(positive, uint32(days), uint32(seconds), uint32(microseconds))
	return d
}

const nanNotPermitted = "NaN values not permitted"

// subclassDuration is pytimedelta_subclass_as_duration.
func subclassDuration(ts *TS, v Value) (speedate.Duration, bool) {
	seconds, ok := callTotalSeconds(ts, v)
	if !ok {
		return speedate.Duration{}, false
	}
	if seconds != seconds {
		setError(ts, vm.PyExc_ValueError, nanNotPermitted)
		return speedate.Duration{}, false
	}
	d, e := durationFromSeconds(seconds)
	if e != speedate.NoError {
		setError(ts, vm.PyExc_ValueError, e.String())
		return speedate.Duration{}, false
	}
	return d, true
}

// durationFromSeconds is what pytimedelta_subclass_as_duration and
// float_as_duration do with a number that is not NaN.
func durationFromSeconds(seconds float64) (speedate.Duration, speedate.ParseError) {
	positive := seconds >= 0
	seconds = math.Abs(seconds)
	return speedate.NewDuration(positive, satUint32(seconds/86_400), uint32(satUint64(seconds)%86_400),
		satUint32(math.Round(fract(seconds)*1_000_000)))
}

// durationAsPyTimedelta is duration_as_pytimedelta.
func durationAsPyTimedelta(ts *TS, d speedate.Duration) Value {
	sign := 1
	if !d.Positive {
		sign = -1
	}
	return vm.PyDelta_FromDSU(ts, sign*int(int32(d.Day)), sign*int(int32(d.Second)), sign*int(int32(d.Microsecond)))
}

/* ----- the inputs */

// temporalFailure says why an input is no date, time, datetime or timedelta.
// It is the ValError of the crate without the input and without the type that
// it is about, which is all that the validators look at: they try a date as a
// datetime and the reverse, and most often drop the first error.
type temporalFailure struct {
	kind temporalFailureKind
	text string // why it does not parse
}

type temporalFailureKind uint8

const (
	noFailure      temporalFailureKind = iota
	failedType                         // the wrong type: DateType, TimeType, ...
	failedParsing                      // DateParsing, TimeParsing, ...: text says why
	failedUnicode                      // a str with a lone surrogate: StringUnicode
	failedInternal                     // a Python exception is set
)

func parsingFailure(e speedate.ParseError) temporalFailure {
	if e == speedate.NoError {
		return temporalFailure{}
	}
	return temporalFailure{failedParsing, e.Documentation()}
}

// valError makes the error, for the variants of ErrorType that the wanted type
// has.
func (f temporalFailure) valError(in input, wrongType func() errorType, parsing func(string) errorType) *valError {
	switch f.kind {
	case failedType:
		return newValError(wrongType(), in)
	case failedParsing:
		return newValError(parsing(f.text), in)
	case failedUnicode:
		return newValError(errStringUnicode(), in)
	}
	return errInternal
}

// temporalText returns the text of an input that is one: any str or bytes for
// a Python input, a Str for JSON, and a str for the mode of strings. isText is
// false for the others.
func (in input) temporalText(ts *TS) (text string, isText bool, f temporalFailure) {
	switch in.kind {
	case inputJSON:
		if in.js.Kind() == jiter.Str {
			return in.js.Str(), true, f
		}
		return "", false, f
	case inputPython:
		if vm.PyBytes_Check(in.py) {
			return vm.PyBytes_AS_STRING(in.py), true, f
		}
	}
	if !vm.PyUnicode_Check(in.py) {
		return "", false, f
	}
	text, ok := strUTF8(ts, in.py)
	if !ok {
		vm.PyErr_Clear(ts)
		return "", true, temporalFailure{kind: failedUnicode}
	}
	return text, true, f
}

// textExactness is the exactness of a value that was read from a text.
func (in input) textExactness() exactness {
	if in.kind == inputPython {
		return exactnessLax
	}
	return exactnessStrict
}

// temporalNumber is a number in an input for a time, a datetime or a
// timedelta.
type temporalNumber struct {
	kind    numberInputKind
	integer int64
	float   float64
}

type numberInputKind uint8

const (
	noNumber numberInputKind = iota
	intNumber
	floatNumber
	bigNumber // an integer in JSON that an int64 does not hold
)

// temporalNumber returns the number of an input in lax mode.
func (in input) temporalNumber(ts *TS) temporalNumber {
	switch in.kind {
	case inputJSON:
		switch in.js.Kind() {
		case jiter.Int:
			return temporalNumber{kind: intNumber, integer: in.js.Int()}
		case jiter.Float:
			return temporalNumber{kind: floatNumber, float: in.js.Float()}
		case jiter.BigInt:
			return temporalNumber{kind: bigNumber}
		}
	case inputPython:
		if n, ok := tryI64(ts, in.py); ok {
			return temporalNumber{kind: intNumber, integer: n}
		}
		if f, ok := tryF64(ts, in.py); ok {
			return temporalNumber{kind: floatNumber, float: f}
		}
	}
	return temporalNumber{}
}

// isBool reports whether a Python input is a bool, which is no number for a
// time or a datetime.
func (in input) isBool() bool { return in.kind == inputPython && vm.PyBool_Check(in.py) }

// utcTimes is the TimeConfig of the crate for texts and numbers.
func utcTimes(behavior speedate.MicrosecondsPrecisionOverflowBehavior) speedate.TimeConfig {
	return speedate.TimeConfig{MicrosecondsPrecisionOverflowBehavior: behavior, UnixTimestampOffset: speedate.Offset(0)}
}

// readDate is validate_date. A number is never a date, but the DateValidator
// goes on with it as a datetime.
func (in input) readDate(ts *TS, strict bool, unit speedate.TimestampUnit) (eitherDate, exactness, temporalFailure) {
	if in.kind == inputPython {
		switch {
		case vm.PyDate_CheckExact(in.py):
			return eitherDate{py: in.py}, exactnessExact, temporalFailure{}
		case vm.PyDateTime_Check(in.py):
			// It is a date as well, but not one to return.
			return eitherDate{}, noExactness, temporalFailure{kind: failedType}
		case vm.PyDate_Check(in.py):
			return eitherDate{py: in.py}, exactnessStrict, temporalFailure{}
		case strict:
			return eitherDate{}, noExactness, temporalFailure{kind: failedType}
		}
	}
	text, isText, f := in.temporalText(ts)
	if !isText {
		f.kind = failedType
	}
	if f.kind != noFailure {
		return eitherDate{}, noExactness, f
	}
	d, e := speedate.ParseDate(text, speedate.DateConfig{TimestampUnit: unit})
	return eitherDate{raw: d}, in.textExactness(), parsingFailure(e)
}

// readTime is validate_time.
func (in input) readTime(ts *TS, strict bool, behavior speedate.MicrosecondsPrecisionOverflowBehavior) (eitherTime, exactness, temporalFailure) {
	if in.kind == inputPython {
		switch {
		case vm.PyTime_CheckExact(in.py):
			return eitherTime{py: in.py}, exactnessExact, temporalFailure{}
		case vm.PyTime_Check(in.py):
			return eitherTime{py: in.py}, exactnessStrict, temporalFailure{}
		case strict:
			return eitherTime{}, noExactness, temporalFailure{kind: failedType}
		}
	}
	text, isText, f := in.temporalText(ts)
	if f.kind != noFailure {
		return eitherTime{}, noExactness, f
	}
	if isText {
		t, e := speedate.ParseTime(text, utcTimes(behavior))
		return eitherTime{raw: t}, in.textExactness(), parsingFailure(e)
	}
	var n temporalNumber
	if !strict && !in.isBool() {
		n = in.temporalNumber(ts)
	}
	var t speedate.Time
	switch n.kind {
	case intNumber:
		t, f = timeFromInt(n.integer, 0)
	case floatNumber:
		t, f = timeFromFloat(n.float)
	case bigNumber:
		f = parsingFailure(speedate.TimeTooLarge)
	default:
		f.kind = failedType
	}
	return eitherTime{raw: t}, exactnessLax, f
}

// timeFromInt is int_as_time.
func timeFromInt(timestamp int64, microseconds uint32) (speedate.Time, temporalFailure) {
	if timestamp < 0 {
		return speedate.Time{}, temporalFailure{failedParsing, "time in seconds should be positive"}
	}
	// speedate has the error for more than a day.
	t, e := speedate.TimeFromTimestamp(uint32(min(timestamp, math.MaxUint32)), microseconds, utcTimes(speedate.Error))
	return t, parsingFailure(e)
}

// timeFromFloat is float_as_time.
func timeFromFloat(timestamp float64) (speedate.Time, temporalFailure) {
	if timestamp != timestamp {
		return speedate.Time{}, temporalFailure{failedParsing, nanNotPermitted}
	}
	microseconds := math.Abs(fract(timestamp)) * 1_000_000
	return timeFromInt(satInt64(math.Floor(timestamp)), satUint32(math.Round(microseconds)))
}

// readDateTime is validate_datetime.
func (in input) readDateTime(ts *TS, strict bool, behavior speedate.MicrosecondsPrecisionOverflowBehavior, unit speedate.TimestampUnit) (eitherDateTime, exactness, temporalFailure) {
	if in.kind == inputPython {
		switch {
		case vm.PyDateTime_CheckExact(in.py):
			return eitherDateTime{py: in.py}, exactnessExact, temporalFailure{}
		case vm.PyDateTime_Check(in.py):
			return eitherDateTime{py: in.py}, exactnessStrict, temporalFailure{}
		case strict:
			return eitherDateTime{}, noExactness, temporalFailure{kind: failedType}
		}
	}
	text, isText, f := in.temporalText(ts)
	if f.kind != noFailure {
		return eitherDateTime{}, noExactness, f
	}
	if isText {
		dt, e := speedate.ParseDateTime(text, speedate.DateTimeConfig{TimestampUnit: unit, TimeConfig: utcTimes(behavior)})
		return eitherDateTime{raw: dt}, in.textExactness(), parsingFailure(e)
	}
	var n temporalNumber
	if !strict && !in.isBool() {
		n = in.temporalNumber(ts)
	}
	config := speedate.DateTimeConfig{TimestampUnit: unit, TimeConfig: utcTimes(speedate.Error)}
	var dt speedate.DateTime
	var e speedate.ParseError
	switch n.kind {
	case intNumber:
		dt, e = speedate.DateTimeFromTimestamp(n.integer, 0, config)
	case floatNumber:
		if n.float != n.float {
			return eitherDateTime{}, noExactness, temporalFailure{failedParsing, nanNotPermitted}
		}
		dt, e = speedate.DateTimeFromFloat(n.float, config)
	default:
		if in.kind != inputPython || !vm.PyDate_Check(in.py) || strict {
			return eitherDateTime{}, noExactness, temporalFailure{kind: failedType}
		}
		v := dateAsDateTime(ts, in.py)
		if v.IsNULL() {
			return eitherDateTime{}, noExactness, temporalFailure{kind: failedInternal}
		}
		return eitherDateTime{py: v}, exactnessLax, temporalFailure{}
	}
	return eitherDateTime{raw: dt}, exactnessLax, parsingFailure(e)
}

// dateAsDateTime is date_as_datetime.
func dateAsDateTime(ts *TS, date Value) Value {
	year, ok := intAttribute(ts, date, strYear, math.MinInt32, math.MaxInt32)
	if !ok {
		return vm.NULL
	}
	month, ok := intAttribute(ts, date, strMonth, 0, math.MaxUint8)
	if !ok {
		return vm.NULL
	}
	day, ok := intAttribute(ts, date, strDay, 0, math.MaxUint8)
	if !ok {
		return vm.NULL
	}
	return vm.PyDateTime_FromDateAndTime(ts, int(year), int(month), int(day), 0, 0, 0, 0, vm.Py_None)
}

// readTimedelta is validate_timedelta. A bool is a number here.
func (in input) readTimedelta(ts *TS, strict bool, behavior speedate.MicrosecondsPrecisionOverflowBehavior) (eitherTimedelta, exactness, temporalFailure) {
	if in.kind == inputPython {
		switch {
		case vm.PyDelta_CheckExact(in.py):
			return eitherTimedelta{py: in.py}, exactnessExact, temporalFailure{}
		case vm.PyDelta_Check(in.py):
			return eitherTimedelta{py: in.py}, exactnessStrict, temporalFailure{}
		case strict:
			return eitherTimedelta{}, noExactness, temporalFailure{kind: failedType}
		}
	}
	text, isText, f := in.temporalText(ts)
	if f.kind != noFailure {
		return eitherTimedelta{}, noExactness, f
	}
	if isText {
		d, e := speedate.ParseDuration(text, utcTimes(behavior))
		return eitherTimedelta{raw: d}, in.textExactness(), parsingFailure(e)
	}
	var n temporalNumber
	if !strict {
		n = in.temporalNumber(ts)
	}
	var d speedate.Duration
	switch n.kind {
	case intNumber:
		d, f = durationFromInt(n.integer)
	case floatNumber:
		d, f = durationFromFloat(n.float)
	default:
		f.kind = failedType
	}
	return eitherTimedelta{raw: d}, exactnessLax, f
}

// durationFromInt is int_as_duration.
func durationFromInt(seconds int64) (speedate.Duration, temporalFailure) {
	positive, total := seconds >= 0, uint64(seconds)
	if !positive {
		total = -total
	}
	days := total / 86_400
	if days > math.MaxUint32 {
		return speedate.Duration{}, parsingFailure(speedate.DurationDaysTooLarge)
	}
	d, e := speedate.NewDuration(positive, uint32(days), uint32(total%86_400), 0)
	return d, parsingFailure(e)
}

// durationFromFloat is float_as_duration.
func durationFromFloat(seconds float64) (speedate.Duration, temporalFailure) {
	if seconds != seconds {
		return speedate.Duration{}, temporalFailure{failedParsing, nanNotPermitted}
	}
	d, e := durationFromSeconds(seconds)
	return d, parsingFailure(e)
}
