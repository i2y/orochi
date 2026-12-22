package speedate

// This file translates src/datetime.rs of the crate speedate 0.18.0.

import (
	"cmp"
	"math"
	"time"
)

// DateTime is a date and a time.
// == also compares the offsets; Compare compares the moments.
type DateTime struct {
	Date Date
	Time Time
}

// String returns the datetime as YYYY-MM-DDTHH:MM:SS[.ffffff][Z|+HH:MM].
func (dt DateTime) String() string {
	var buf [32]byte
	return string(dt.Time.appendTo(append(dt.Date.appendTo(buf[:0]), 'T')))
}

// Compare returns -1, 0 or 1. When both have an offset it compares the
// moments, otherwise it takes the one without for one in the other's time zone.
func (dt DateTime) Compare(o DateTime) int {
	if dt.Time.TzOffset.Valid && o.Time.TzOffset.Valid {
		return cmp.Or(cmp.Compare(dt.TimestampTz(), o.TimestampTz()), cmp.Compare(dt.Time.Microsecond, o.Time.Microsecond))
	}
	if c := dt.Date.Compare(o.Date); c != 0 {
		return c
	}
	return dt.Time.Compare(o.Time)
}

// ParseDateTimeRFC3339 reads a date and a time with T, t, _ or a space between them.
func ParseDateTimeRFC3339(s string, config TimeConfig) (DateTime, ParseError) {
	date, e := parseDatePartial(s)
	if e != NoError {
		return DateTime{}, e
	}
	if len(s) == 10 || s[10] != 'T' && s[10] != 't' && s[10] != ' ' && s[10] != '_' {
		return DateTime{}, InvalidCharDateTimeSep
	}
	t, e := parseTimeOffset(s, 11, config)
	if e != NoError {
		return DateTime{}, e
	}
	return DateTime{date, t}, NoError
}

// ParseDateTime reads what ParseDateTimeRFC3339 reads, or a unix timestamp.
func ParseDateTime(s string, config DateTimeConfig) (DateTime, ParseError) {
	dt, e := ParseDateTimeRFC3339(s, config.TimeConfig)
	if e == NoError {
		return dt, NoError
	}
	kind, i, f := ParseIntFloat(s)
	switch kind {
	case IntNumber:
		return DateTimeFromTimestamp(i, 0, config)
	case FloatNumber:
		unit := resolveFloatTimestampUnit(f, config.TimestampUnit)
		if config.TimeConfig.MicrosecondsPrecisionOverflowBehavior == Error {
			// 3 digits of a millisecond and 6 of a second are both microseconds
			digits := decimalDigits(s)
			if unit == Millisecond && digits > 3 {
				return DateTime{}, MillisecondFractionTooLong
			} else if unit == Second && digits > 6 {
				return DateTime{}, SecondFractionTooLong
			}
		}
		return dateTimeFromFloat(f, unit, config.TimeConfig)
	}
	return DateTime{}, e
}

// DateTimeFromTimestamp makes the datetime of a unix timestamp in seconds or
// milliseconds, plus the given microseconds.
func DateTimeFromTimestamp(timestamp int64, microsecond uint32, config DateTimeConfig) (DateTime, ParseError) {
	second, extra, e := timestampToSecondsMicros(timestamp, config.TimestampUnit)
	if e != NoError {
		return DateTime{}, e
	}
	total := microsecond + extra
	if total < microsecond {
		return DateTime{}, TimeTooLarge
	}
	if total >= 1_000_000 {
		if second > math.MaxInt64-int64(total/1_000_000) {
			return DateTime{}, TimeTooLarge
		}
		second += int64(total / 1_000_000)
		total %= 1_000_000
	}
	date, timeSecond, e := dateFromTimestampCalc(second)
	if e != NoError {
		return DateTime{}, e
	}
	t, e := TimeFromTimestamp(timeSecond, total, config.TimeConfig)
	if e != NoError {
		return DateTime{}, e
	}
	return DateTime{date, t}, NoError
}

// DateTimeFromFloat makes the datetime of a unix timestamp with a fraction.
func DateTimeFromFloat(timestamp float64, config DateTimeConfig) (DateTime, ParseError) {
	return dateTimeFromFloat(timestamp, resolveFloatTimestampUnit(timestamp, config.TimestampUnit), config.TimeConfig)
}

// dateTimeFromFloat takes a unit other than Infer: the integer part alone can
// be on the other side of the watershed.
func dateTimeFromFloat(timestamp float64, unit TimestampUnit, config TimeConfig) (DateTime, ParseError) {
	floor := math.Floor(timestamp)
	scale := 1_000_000.0
	if unit == Millisecond {
		scale = 1_000.0
	}
	// The digits of a large float say nothing about microseconds: round to the nearest.
	// The conversion keeps the compiler from fusing the two operations.
	microseconds := math.Round(float64(timestamp-floor) * scale)
	return DateTimeFromTimestamp(float64ToInt64(floor), float64ToUint32(microseconds), DateTimeConfig{unit, config})
}

// Now returns the current datetime in the time zone of the given offset in seconds.
func Now(tzOffset int32) (DateTime, ParseError) {
	t := time.Now()
	return NowAt(t.Unix(), uint32(t.Nanosecond()/1000), tzOffset)
}

// NowAt is Now for a clock that shows the given seconds and microseconds since 1970.
func NowAt(second int64, microsecond uint32, tzOffset int32) (DateTime, ParseError) {
	if second < 0 {
		return DateTime{}, SystemTimeError
	}
	now, e := DateTimeFromTimestamp(second, microsecond, DateTimeConfig{TimeConfig: TimeConfig{UnixTimestampOffset: Offset(0)}})
	if e != NoError || tzOffset == 0 {
		return now, e
	}
	return now.InTimezone(tzOffset)
}

// WithTimezoneOffset returns the same date and time of the day with another offset or none.
func (dt DateTime) WithTimezoneOffset(tz TzOffset) (DateTime, ParseError) {
	t, e := dt.Time.WithTimezoneOffset(tz)
	if e != NoError {
		return DateTime{}, e
	}
	return DateTime{dt.Date, t}, NoError
}

// InTimezone returns the same moment in another time zone.
func (dt DateTime) InTimezone(tzOffset int32) (DateTime, ParseError) {
	if !tzOffsetInRange(tzOffset) {
		return DateTime{}, OutOfRangeTz
	}
	if !dt.Time.TzOffset.Valid {
		return DateTime{}, TzRequired
	}
	r, e := DateTimeFromTimestamp(dt.Timestamp()+int64(tzOffset-dt.Time.TzOffset.Seconds), dt.Time.Microsecond, DateTimeConfig{})
	if e != NoError {
		return DateTime{}, e
	}
	r.Time.TzOffset = Offset(tzOffset)
	return r, NoError
}

// Timestamp returns the seconds since 1970-01-01T00:00:00 in dt's own time zone.
func (dt DateTime) Timestamp() int64 { return dt.Date.Timestamp() + int64(dt.Time.TotalSeconds()) }

// TimestampMs is Timestamp in milliseconds.
func (dt DateTime) TimestampMs() int64 { return dt.Timestamp()*1000 + int64(dt.Time.Microsecond/1000) }

// TimestampTz returns the seconds since 1970-01-01T00:00:00Z; without an offset it is Timestamp.
func (dt DateTime) TimestampTz() int64 { return dt.Timestamp() - int64(dt.Time.TzOffset.Seconds) }

// TimestampTzMs is TimestampTz in milliseconds.
func (dt DateTime) TimestampTzMs() int64 {
	return dt.TimestampTz()*1000 + int64(dt.Time.Microsecond/1000)
}
