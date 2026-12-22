// Translates src/validators/date.rs, time.rs and datetime.rs, and
// TemporalUnitMode of src/validators/config.rs, which is speedate's
// TimestampUnit here.

package pydantic

import (
	"math"

	"github.com/i2y/orochi/internal/pydantic/speedate"
	"github.com/i2y/orochi/internal/vm"
)

func init() {
	registerValidator("date", buildDateValidator)
	registerValidator("time", buildTimeValidator)
	registerValidator("datetime", buildDateTimeValidator)
}

/* ----- options */

// strictFromSchema is is_strict.
func strictFromSchema(ts *TS, schema, config Value) (strict, ok bool) {
	v, ok := schemaOrConfig(ts, schema, config, strStrict, strStrict)
	if !ok || v.IsNULL() {
		return false, ok
	}
	return extractBool(ts, v)
}

// temporalUnitFromConfig is TemporalUnitMode::from_config.
func temporalUnitFromConfig(ts *TS, config Value) (speedate.TimestampUnit, bool) {
	v, ok := schemaGet(ts, config, strValTemporalUnit)
	if !ok || v.IsNULL() {
		return speedate.Infer, ok
	}
	mode, ok := extractStr(ts, v)
	if !ok {
		return speedate.Infer, false
	}
	switch mode {
	case "seconds":
		return speedate.Second, true
	case "milliseconds":
		return speedate.Millisecond, true
	case "infer":
		return speedate.Infer, true
	}
	return speedate.Infer, raiseSchemaError(ts,
		"Invalid temporal_unit_mode serialization mode: `%s`, expected seconds, milliseconds or infer", mode)
}

// microsecondsPrecision is extract_microseconds_precision.
//
// orochi: the crate panics for a str with a lone surrogate; here that is a
// SchemaError as every other wrong str.
func microsecondsPrecision(ts *TS, schema, config Value) (speedate.MicrosecondsPrecisionOverflowBehavior, bool) {
	v, ok := schemaOrConfig(ts, schema, config, strMicrosecondsPrecision, strMicrosecondsPrecision)
	if !ok || v.IsNULL() {
		return speedate.Truncate, ok
	}
	if !vm.PyUnicode_Check(v) {
		notInstance(ts, v, "str")
		return speedate.Truncate, false
	}
	s, ok := strUTF8(ts, v)
	if !ok {
		vm.PyErr_Clear(ts)
	} else if behavior, ok := speedate.ParseMicrosecondsPrecisionOverflowBehavior(s); ok {
		return behavior, true
	}
	return speedate.Truncate, raiseSchemaError(ts, "%s", "Invalid `microseconds_precision`, must be one of \"truncate\" or \"error\"")
}

// nowConstraint is Option<NowConstraint>.
type nowConstraint struct {
	op        nowOp
	hasOffset bool
	offset    int32
}

type nowOp uint8

const (
	noNowOp nowOp = iota
	nowPast
	nowFuture
)

// allows is NowOp::compare: whether a value that compares to now as c does is
// right.
func (op nowOp) allows(c int) bool { return c < 0 && op == nowPast || c > 0 && op == nowFuture }

func nowConstraintFromSchema(ts *TS, schema Value) (c nowConstraint, ok bool) {
	v, ok := schemaGet(ts, schema, strNowOp)
	if !ok || v.IsNULL() {
		return c, ok
	}
	s, ok := extractStr(ts, v)
	if !ok {
		return c, false
	}
	switch s {
	case "past":
		c.op = nowPast
	case "future":
		c.op = nowFuture
	default:
		return c, raiseSchemaError(ts, "Invalid now_op %s", rustDebugString(s))
	}
	if v, ok = schemaGet(ts, schema, strNowUtcOffset); !ok || v.IsNULL() {
		return c, ok
	}
	c.hasOffset = true
	c.offset, ok = extractI32(ts, v)
	return c, ok
}

// utcOffset is utc_offset: the offset of the schema, or the one that
// time.localtime() has now.
func (c *nowConstraint) utcOffset(ts *TS) (int32, bool) {
	if c.hasOffset {
		return c.offset, true
	}
	st := tzStateOf(ts)
	if st.localtime.IsNULL() {
		module := vm.PyImport_ImportModule(ts, "time")
		if module.IsNULL() {
			return 0, false
		}
		localtime := vm.PyObject_GetAttrString(ts, module, "localtime")
		if localtime.IsNULL() {
			return 0, false
		}
		st.localtime = localtime
	}
	now := vm.PyObject_CallNoArgs(ts, st.localtime)
	if now.IsNULL() {
		return 0, false
	}
	n, ok := intAttribute(ts, now, strTmGmtoff, math.MinInt32, math.MaxInt32)
	return int32(n), ok
}

// tzConstraint is Option<TZConstraint>.
type tzConstraint struct {
	kind tzConstraintKind
	// offset is what an aware value must have, if it is valid.
	offset speedate.TzOffset
}

type tzConstraintKind uint8

const (
	noTzConstraint tzConstraintKind = iota
	tzNaive
	tzAware
)

func tzConstraintFromSchema(ts *TS, schema Value) (c tzConstraint, ok bool) {
	v, ok := schemaGet(ts, schema, strTzConstraint)
	if !ok || v.IsNULL() {
		return c, ok
	}
	if !vm.PyUnicode_Check(v) {
		c.kind = tzAware
		c.offset.Valid = true
		c.offset.Seconds, ok = extractI32(ts, v)
		return c, ok
	}
	s, ok := strUTF8(ts, v)
	if !ok {
		return c, false
	}
	switch s {
	case "naive":
		c.kind = tzNaive
	case "aware":
		c.kind = tzAware
	default:
		return c, raiseSchemaError(ts, "Invalid tz_constraint %s", rustDebugString(s))
	}
	return c, true
}

// check is tz_check.
func (c *tzConstraint) check(offset speedate.TzOffset, in input) *valError {
	switch {
	case c.kind == tzAware && !offset.Valid:
		return newValError(errTimezoneAware(), in)
	case c.kind == tzAware && c.offset.Valid && c.offset.Seconds != offset.Seconds:
		return newValError(errTimezoneOffset(int(c.offset.Seconds), int(offset.Seconds)), in)
	case c.kind == tzNaive && offset.Valid:
		return newValError(errTimezoneNaive(), in)
	}
	return nil
}

/* ----- bounds */

// temporal is a type of speedate.
type temporal[T any] interface {
	Compare(T) int
	String() string
}

// temporalBounds are le, lt, ge and gt of a schema; nil is None.
type temporalBounds[T temporal[T]] struct{ le, lt, ge, gt *T }

func (b *temporalBounds[T]) any() bool {
	return b.le != nil || b.lt != nil || b.ge != nil || b.gt != nil
}

// build reads the bounds. read returns the value of a bound: an error of its
// input is false without an exception, any other false with one. what names the
// type in the message.
func (b *temporalBounds[T]) build(ts *TS, schema Value, what string, read readBound[T]) bool {
	var ok bool
	if b.le, ok = boundFromSchema(ts, schema, strLe, what, read); !ok {
		return false
	}
	if b.lt, ok = boundFromSchema(ts, schema, strLt, what, read); !ok {
		return false
	}
	if b.ge, ok = boundFromSchema(ts, schema, strGe, what, read); !ok {
		return false
	}
	b.gt, ok = boundFromSchema(ts, schema, strGt, what, read)
	return ok
}

// readBound reads a bound from the input in. A failure is that of the input.
// Without one, false means that an exception is set.
type readBound[T any] func(ts *TS, in input) (T, temporalFailure, bool)

func boundFromSchema[T any](ts *TS, schema Value, key internedString, what string, read readBound[T]) (*T, bool) {
	v, ok := schemaGet(ts, schema, key)
	if !ok || v.IsNULL() {
		return nil, ok
	}
	bound, f, ok := read(ts, pythonInput(v))
	if f.kind != noFailure {
		if f.kind == failedInternal {
			vm.PyErr_Clear(ts)
		}
		setError(ts, vm.PyExc_ValueError, "'"+key.String()+"' must be coercible to a "+what+" instance")
		return nil, false
	}
	return &bound, ok
}

// check is what the macro check_constraint! does for each bound in turn. text
// writes a bound for the error.
func (b *temporalBounds[T]) check(v T, text func(T) (string, bool), in inputValue) *valError {
	var broken *T
	var typ func(number) errorType
	switch {
	case b.le != nil && v.Compare(*b.le) > 0:
		broken, typ = b.le, errLessThanEqual
	case b.lt != nil && v.Compare(*b.lt) >= 0:
		broken, typ = b.lt, errLessThan
	case b.ge != nil && v.Compare(*b.ge) < 0:
		broken, typ = b.ge, errGreaterThanEqual
	case b.gt != nil && v.Compare(*b.gt) <= 0:
		broken, typ = b.gt, errGreaterThan
	default:
		return nil
	}
	s, ok := text(*broken)
	if !ok {
		return errInternal
	}
	return newValErrorValue(typ(textNumber(s)), in)
}

// textNumber is a bound that is a text in an error.
func textNumber(s string) number { return number{kind: numberString, text: s} }

// boundString writes a bound as speedate does.
func boundString[T temporal[T]](bound T) (string, bool) {
	return bound.String(), true
}

/* ----- date.rs */

type dateValidator struct {
	strict      bool
	constrained bool
	bounds      temporalBounds[speedate.Date]
	today       nowConstraint
	unit        speedate.TimestampUnit
}

func (*dateValidator) getName() string { return "date" }

func buildDateValidator(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
	d := &dateValidator{}
	var ok bool
	if d.strict, ok = strictFromSchema(ts, schema, config); !ok {
		return nil, false
	}
	if !d.bounds.build(ts, schema, "date", func(ts *TS, in input) (r speedate.Date, f temporalFailure, ok bool) {
		v, _, f := in.readDate(ts, false, speedate.Infer)
		if f.kind == noFailure {
			r, ok = v.asRaw(ts)
		}
		return r, f, ok
	}) {
		return nil, false
	}
	if d.today, ok = nowConstraintFromSchema(ts, schema); !ok {
		return nil, false
	}
	if d.unit, ok = temporalUnitFromConfig(ts, config); !ok {
		return nil, false
	}
	d.constrained = d.bounds.any() || d.today.op != noNowOp
	return d, true
}

func (d *dateValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	strict := st.strictOr(d.strict)
	date, match, f := in.readDate(ts, strict, d.unit)
	switch {
	case f.kind == noFailure:
		st.floorExactness(match)
	case f.kind != failedInternal && !strict:
		// In lax mode a datetime at midnight is a date.
		st.floorExactness(exactnessLax)
		var err *valError
		if date, err = d.fromDateTime(ts, in, f); err != nil {
			return vm.NULL, err
		}
	default:
		return vm.NULL, f.valError(in, errDateType, errDateParsing)
	}
	if d.constrained {
		raw, ok := date.asRaw(ts)
		if !ok {
			return vm.NULL, errInternal
		}
		if err := d.bounds.check(raw, boundString, in.asErrorValue()); err != nil {
			return vm.NULL, err
		}
		if d.today.op != noNowOp {
			offset, ok := d.today.utcOffset(ts)
			if !ok {
				return vm.NULL, errInternal
			}
			today, e := speedate.Today(offset)
			if e != speedate.NoError {
				raiseSchemaError(ts, "Date::today() error: %s", e.Documentation())
				return vm.NULL, errInternal
			}
			if !d.today.op.allows(raw.Compare(today)) {
				if d.today.op == nowPast {
					return vm.NULL, newValError(errDatePast(), in)
				}
				return vm.NULL, newValError(errDateFuture(), in)
			}
		}
	}
	return date.tryIntoPy(ts, in)
}

// fromDateTime is date_from_datetime: it reads the input as a datetime, whose
// time must be zero. first is the failure as a date, which stays when the
// input is no datetime either.
func (d *dateValidator) fromDateTime(ts *TS, in input, first temporalFailure) (date eitherDate, err *valError) {
	dt, _, f := in.readDateTime(ts, false, speedate.Truncate, d.unit)
	switch f.kind {
	case noFailure:
	case failedParsing:
		return date, newValError(errDateFromDatetimeParsing(f.text), in)
	default:
		if f.kind == failedInternal {
			vm.PyErr_Clear(ts)
		}
		return date, first.valError(in, errDateType, errDateParsing)
	}
	raw, ok := dt.asRaw(ts)
	if !ok {
		return date, errInternal
	}
	if t := raw.Time; t.Hour != 0 || t.Minute != 0 || t.Second != 0 || t.Microsecond != 0 {
		return date, newValError(errDateFromDatetimeInexact(), in)
	}
	date.raw = raw.Date
	return date, nil
}

/* ----- time.rs */

type timeValidator struct {
	strict      bool
	constrained bool
	bounds      temporalBounds[speedate.Time]
	tz          tzConstraint
	precision   speedate.MicrosecondsPrecisionOverflowBehavior
}

func (*timeValidator) getName() string { return "time" }

func buildTimeValidator(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
	t := &timeValidator{}
	var ok bool
	if t.strict, ok = strictFromSchema(ts, schema, config); !ok {
		return nil, false
	}
	if !t.bounds.build(ts, schema, "time", func(ts *TS, in input) (r speedate.Time, f temporalFailure, ok bool) {
		v, _, f := in.readTime(ts, false, speedate.Error)
		if f.kind == noFailure {
			r, ok = v.asRaw(ts)
		}
		return r, f, ok
	}) {
		return nil, false
	}
	if t.tz, ok = tzConstraintFromSchema(ts, schema); !ok {
		return nil, false
	}
	if t.precision, ok = microsecondsPrecision(ts, schema, config); !ok {
		return nil, false
	}
	t.constrained = t.bounds.any() || t.tz.kind != noTzConstraint
	return t, true
}

func (t *timeValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	time, match, f := in.readTime(ts, st.strictOr(t.strict), t.precision)
	if f.kind != noFailure {
		return vm.NULL, f.valError(in, errTimeType, errTimeParsing)
	}
	st.floorExactness(match)
	if t.constrained {
		raw, ok := time.asRaw(ts)
		if !ok {
			return vm.NULL, errInternal
		}
		if err := t.bounds.check(raw, boundString, in.asErrorValue()); err != nil {
			return vm.NULL, err
		}
		if err := t.tz.check(raw.TzOffset, in); err != nil {
			return vm.NULL, err
		}
	}
	return orInternal(time.intoPy(ts))
}

/* ----- datetime.rs */

type dateTimeValidator struct {
	strict      bool
	constrained bool
	bounds      temporalBounds[speedate.DateTime]
	now         nowConstraint
	tz          tzConstraint
	precision   speedate.MicrosecondsPrecisionOverflowBehavior
	unit        speedate.TimestampUnit
}

func (*dateTimeValidator) getName() string { return "datetime" }

func buildDateTimeValidator(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
	d := &dateTimeValidator{}
	var ok bool
	if d.strict, ok = strictFromSchema(ts, schema, config); !ok {
		return nil, false
	}
	if !d.bounds.build(ts, schema, "datetime", func(ts *TS, in input) (r speedate.DateTime, f temporalFailure, ok bool) {
		v, _, f := in.readDateTime(ts, false, speedate.Truncate, speedate.Infer)
		if f.kind == noFailure {
			r, ok = v.asRaw(ts)
		}
		return r, f, ok
	}) {
		return nil, false
	}
	if d.now, ok = nowConstraintFromSchema(ts, schema); !ok {
		return nil, false
	}
	if d.tz, ok = tzConstraintFromSchema(ts, schema); !ok {
		return nil, false
	}
	if d.precision, ok = microsecondsPrecision(ts, schema, config); !ok {
		return nil, false
	}
	if d.unit, ok = temporalUnitFromConfig(ts, config); !ok {
		return nil, false
	}
	d.constrained = d.bounds.any() || d.now.op != noNowOp || d.tz.kind != noTzConstraint
	return d, true
}

func (d *dateTimeValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	strict := st.strictOr(d.strict)
	dt, match, f := in.readDateTime(ts, strict, d.precision, d.unit)
	switch {
	case f.kind == noFailure:
		st.floorExactness(match)
	case f.kind != failedInternal && !strict:
		// In lax mode a date is a datetime at midnight.
		st.floorExactness(exactnessLax)
		var err *valError
		if dt, err = d.fromDate(ts, in, f); err != nil {
			return vm.NULL, err
		}
	default:
		return vm.NULL, f.valError(in, errDatetimeType, errDatetimeParsing)
	}
	if d.constrained {
		raw, ok := dt.asRaw(ts)
		if !ok {
			// Most often the tzinfo of the input is wrong, so this is an error
			// of the input.
			return vm.NULL, newValError(errDatetimeObjectInvalid(pyErrString(ts)), in)
		}
		if err := d.bounds.check(raw, boundString, in.asErrorValue()); err != nil {
			return vm.NULL, err
		}
		if d.now.op != noNowOp {
			offset, ok := d.now.utcOffset(ts)
			if !ok {
				return vm.NULL, errInternal
			}
			now, e := speedate.Now(offset)
			if e != speedate.NoError {
				raiseSchemaError(ts, "DateTime::now() error: %s", e.Documentation())
				return vm.NULL, errInternal
			}
			if !d.now.op.allows(raw.Compare(now)) {
				if d.now.op == nowPast {
					return vm.NULL, newValError(errDatetimePast(), in)
				}
				return vm.NULL, newValError(errDatetimeFuture(), in)
			}
		}
		if err := d.tz.check(raw.Time.TzOffset, in); err != nil {
			return vm.NULL, err
		}
	}
	return dt.tryIntoPy(ts, in)
}

// fromDate is datetime_from_date. first is the failure as a datetime, which
// stays when the input is no date either.
func (d *dateTimeValidator) fromDate(ts *TS, in input, first temporalFailure) (dt eitherDateTime, err *valError) {
	date, _, f := in.readDate(ts, false, speedate.Infer)
	switch f.kind {
	case noFailure:
	case failedParsing:
		return dt, newValError(errDatetimeFromDateParsing(f.text), in)
	default:
		return dt, first.valError(in, errDatetimeType, errDatetimeParsing)
	}
	raw, ok := date.asRaw(ts)
	if !ok {
		return dt, errInternal
	}
	dt.raw.Date = raw
	return dt, nil
}
