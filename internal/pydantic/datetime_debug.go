// The Debug format of the validators and values of dates, times, datetimes and
// timedeltas, as repr() of a SchemaValidator shows it: the derives in
// src/validators/date.rs, time.rs, datetime.rs and timedelta.rs and in the
// crate speedate.

package pydantic

import "github.com/i2y/orochi/internal/pydantic/speedate"

func debugDate(d speedate.Date) any {
	return debugStruct{"Date", []debugField{{"year", d.Year}, {"month", d.Month}, {"day", d.Day}}}
}

func debugTime(t speedate.Time) any {
	return debugStruct{"Time", []debugField{{"hour", t.Hour}, {"minute", t.Minute}, {"second", t.Second},
		{"microsecond", t.Microsecond}, {"tz_offset", debugOffset(t.TzOffset.Seconds, t.TzOffset.Valid)}}}
}

func debugDateTime(dt speedate.DateTime) any {
	return debugStruct{"DateTime", []debugField{{"date", debugDate(dt.Date)}, {"time", debugTime(dt.Time)}}}
}

func debugDuration(d speedate.Duration) any {
	return debugStruct{"Duration", []debugField{{"positive", d.Positive}, {"day", d.Day}, {"second", d.Second},
		{"microsecond", d.Microsecond}}}
}

// debugOffset is an Option<i32>.
func debugOffset(seconds int32, valid bool) any {
	if !valid {
		return debugNone
	}
	return debugSome{seconds}
}

// debugBound is an Option of a value of speedate, which node writes.
func debugBound[T any](bound *T, node func(T) any) any {
	if bound == nil {
		return debugNone
	}
	return debugSome{node(*bound)}
}

// debugConstraints is the Option of the struct name: None when no field has a
// value.
func (b *temporalBounds[T]) debugConstraints(name string, constrained bool, node func(T) any, before, after []debugField) any {
	if !constrained {
		return debugNone
	}
	fields := append(before, debugField{"le", debugBound(b.le, node)}, debugField{"lt", debugBound(b.lt, node)},
		debugField{"ge", debugBound(b.ge, node)}, debugField{"gt", debugBound(b.gt, node)})
	return debugSome{debugStruct{name, append(fields, after...)}}
}

func (c nowConstraint) debugNode() any {
	if c.op == noNowOp {
		return debugNone
	}
	op := debugRaw("Past")
	if c.op == nowFuture {
		op = "Future"
	}
	return debugSome{debugStruct{"NowConstraint", []debugField{{"op", op}, {"utc_offset", debugOffset(c.offset, c.hasOffset)}}}}
}

func (c tzConstraint) debugNode() any {
	switch c.kind {
	case tzNaive:
		return debugSome{debugRaw("Naive")}
	case tzAware:
		return debugSome{debugTuple{"Aware", []any{debugOffset(c.offset.Seconds, c.offset.Valid)}}}
	}
	return debugNone
}

func debugPrecision(p speedate.MicrosecondsPrecisionOverflowBehavior) debugField {
	name := debugRaw("Truncate")
	if p == speedate.Error {
		name = "Error"
	}
	return debugField{"microseconds_precision", name}
}

func debugTemporalUnit(unit speedate.TimestampUnit) debugField {
	name := debugRaw("Infer")
	switch unit {
	case speedate.Second:
		name = "Seconds"
	case speedate.Millisecond:
		name = "Milliseconds"
	}
	return debugField{"val_temporal_unit", name}
}

func (d *dateValidator) debugNode() any {
	return debugVariant("Date", "DateValidator", debugField{"strict", d.strict},
		debugField{"constraints", d.bounds.debugConstraints("DateConstraints", d.constrained, debugDate, nil,
			[]debugField{{"today", d.today}})},
		debugTemporalUnit(d.unit))
}

func (t *timeValidator) debugNode() any {
	return debugVariant("Time", "TimeValidator", debugField{"strict", t.strict},
		debugField{"constraints", t.bounds.debugConstraints("TimeConstraints", t.constrained, debugTime, nil,
			[]debugField{{"tz", t.tz}})},
		debugPrecision(t.precision))
}

func (d *dateTimeValidator) debugNode() any {
	return debugVariant("Datetime", "DateTimeValidator", debugField{"strict", d.strict},
		debugField{"constraints", d.bounds.debugConstraints("DateTimeConstraints", d.constrained, debugDateTime, nil,
			[]debugField{{"now", d.now}, {"tz", d.tz}})},
		debugPrecision(d.precision), debugTemporalUnit(d.unit))
}

func (d *timedeltaValidator) debugNode() any {
	return debugVariant("Timedelta", "TimeDeltaValidator", debugField{"strict", d.strict},
		debugField{"constraints", d.bounds.debugConstraints("TimedeltaConstraints", d.constrained, debugDuration,
			[]debugField{{"multiple_of", debugBound(d.multipleOf, debugDuration)}}, nil)},
		debugPrecision(d.precision))
}
