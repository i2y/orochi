// Package speedate reads and writes dates, times, datetimes and durations as
// the Rust crate speedate 0.18.0 does (https://github.com/pydantic/speedate,
// MIT license, Copyright (c) 2022 Samuel Colvin): ISO 8601 and RFC 3339 with
// the crate's extensions, and unix timestamps in seconds or milliseconds.
// pydantic-core validates the inputs of its date and time types with it.
//
// This file translates src/lib.rs, src/config.rs and src/util.rs.
//
// The functions take the text as a string. They return a ParseError by value,
// whose zero value NoError is success, so that a failure allocates nothing.
package speedate

import "strings"

// ParseError says why a text or a number is not a date, time or duration.
type ParseError uint8

const (
	NoError ParseError = iota
	TooShort
	ExtraCharacters
	InvalidCharDateTimeSep
	InvalidCharDateSep
	DateNotExact
	InvalidCharYear
	InvalidCharMonth
	InvalidCharDay
	InvalidCharTimeSep
	InvalidCharHour
	InvalidCharMinute
	InvalidCharSecond
	InvalidCharSecondFraction
	InvalidCharTzSign
	InvalidCharTzHour
	InvalidCharTzMinute
	OutOfRangeTzMinute
	OutOfRangeTz
	TzRequired
	SystemTimeError
	OutOfRangeMonth
	OutOfRangeDay
	OutOfRangeHour
	OutOfRangeMinute
	OutOfRangeSecond
	SecondFractionTooLong
	SecondFractionMissing
	MillisecondFractionTooLong
	DurationInvalidNumber
	DurationTRepeated
	DurationInvalidFraction
	DurationInvalidTimeUnit
	DurationInvalidDateUnit
	DurationInvalidDays
	DurationValueTooLarge
	DurationHourValueTooLarge
	DurationDaysTooLarge
	DateTooSmall
	DateTooLarge
	TimeTooLarge
)

// parseErrorTexts holds the name (Rust's Display) and the documentation
// (strum's get_documentation) of every ParseError.
var parseErrorTexts = [...][2]string{
	NoError:                    {"", ""},
	TooShort:                   {"too_short", "input is too short"},
	ExtraCharacters:            {"extra_characters", "unexpected extra characters at the end of the input"},
	InvalidCharDateTimeSep:     {"invalid_char_date_time_sep", "invalid datetime separator, expected `T`, `t`, `_` or space"},
	InvalidCharDateSep:         {"invalid_char_date_sep", "invalid date separator, expected `-`"},
	DateNotExact:               {"date_not_exact", "Timestamp is not an exact date"},
	InvalidCharYear:            {"invalid_char_year", "invalid character in year"},
	InvalidCharMonth:           {"invalid_char_month", "invalid character in month"},
	InvalidCharDay:             {"invalid_char_day", "invalid character in day"},
	InvalidCharTimeSep:         {"invalid_char_time_sep", "invalid time separator, expected `:`"},
	InvalidCharHour:            {"invalid_char_hour", "invalid character in hour"},
	InvalidCharMinute:          {"invalid_char_minute", "invalid character in minute"},
	InvalidCharSecond:          {"invalid_char_second", "invalid character in second"},
	InvalidCharSecondFraction:  {"invalid_char_second_fraction", "invalid character in second fraction"},
	InvalidCharTzSign:          {"invalid_char_tz_sign", "invalid timezone sign"},
	InvalidCharTzHour:          {"invalid_char_tz_hour", "invalid timezone hour"},
	InvalidCharTzMinute:        {"invalid_char_tz_minute", "invalid timezone minute"},
	OutOfRangeTzMinute:         {"out_of_range_tz_minute", "timezone minute value is outside expected range of 0-59"},
	OutOfRangeTz:               {"out_of_range_tz", "timezone offset must be less than 24 hours"},
	TzRequired:                 {"tz_required", "timezone is required to adjust to a new timezone"},
	SystemTimeError:            {"system_time_error", "Error getting system time"},
	OutOfRangeMonth:            {"out_of_range_month", "month value is outside expected range of 1-12"},
	OutOfRangeDay:              {"out_of_range_day", "day value is outside expected range"},
	OutOfRangeHour:             {"out_of_range_hour", "hour value is outside expected range of 0-23"},
	OutOfRangeMinute:           {"out_of_range_minute", "minute value is outside expected range of 0-59"},
	OutOfRangeSecond:           {"out_of_range_second", "second value is outside expected range of 0-59"},
	SecondFractionTooLong:      {"second_fraction_too_long", "second fraction value is more than 6 digits long"},
	SecondFractionMissing:      {"second_fraction_missing", "second fraction digits missing after `.`"},
	MillisecondFractionTooLong: {"millisecond_fraction_too_long", "millisecond fraction value is more than 3 digits long"},
	DurationInvalidNumber:      {"duration_invalid_number", "invalid digit in duration"},
	DurationTRepeated:          {"duration_t_repeated", "`t` character repeated in duration"},
	DurationInvalidFraction:    {"duration_invalid_fraction", "quantity fraction invalid in duration"},
	DurationInvalidTimeUnit:    {"duration_invalid_time_unit", "quantity invalid in time part of duration"},
	DurationInvalidDateUnit:    {"duration_invalid_date_unit", "quantity invalid in date part of duration"},
	DurationInvalidDays:        {"duration_invalid_days", "\"day\" identifier in duration not correctly formatted"},
	DurationValueTooLarge:      {"duration_value_too_large", "a numeric value in the duration is too large"},
	DurationHourValueTooLarge:  {"duration_hour_value_too_large", "durations may not exceed 999,999,999 hours"},
	DurationDaysTooLarge:       {"duration_days_too_large", "durations may not exceed 999,999,999 days"},
	DateTooSmall:               {"date_too_small", "dates before 0000 are not supported as unix timestamps"},
	DateTooLarge:               {"date_too_large", "dates after 9999 are not supported as unix timestamps"},
	TimeTooLarge:               {"time_too_large", "numeric times may not exceed 86,399 seconds"},
}

// String returns the name of the error, such as "too_short".
func (e ParseError) String() string {
	if int(e) >= len(parseErrorTexts) {
		return ""
	}
	return parseErrorTexts[e][0]
}

// Documentation returns the sentence that describes the error.
func (e ParseError) Documentation() string {
	if int(e) >= len(parseErrorTexts) {
		return ""
	}
	return parseErrorTexts[e][1]
}

// TimestampUnit says how a number is read as a timestamp.
type TimestampUnit uint8

const (
	// Infer reads a number of more than 2e10 as milliseconds, others as seconds.
	Infer TimestampUnit = iota
	Second
	Millisecond
)

// ParseTimestampUnit reads "s", "ms" or "infer" in any case.
func ParseTimestampUnit(value string) (TimestampUnit, bool) {
	switch {
	case equalFoldASCII(value, "s"):
		return Second, true
	case equalFoldASCII(value, "ms"):
		return Millisecond, true
	case equalFoldASCII(value, "infer"):
		return Infer, true
	}
	return Infer, false
}

// MicrosecondsPrecisionOverflowBehavior says what happens to the digits of a
// second's fraction after the sixth.
type MicrosecondsPrecisionOverflowBehavior uint8

const (
	// Error refuses the text.
	Error MicrosecondsPrecisionOverflowBehavior = iota
	// Truncate leaves the digits out.
	Truncate
)

// ParseMicrosecondsPrecisionOverflowBehavior reads "truncate" or "error" in any case.
func ParseMicrosecondsPrecisionOverflowBehavior(value string) (MicrosecondsPrecisionOverflowBehavior, bool) {
	switch {
	case equalFoldASCII(value, "truncate"):
		return Truncate, true
	case equalFoldASCII(value, "error"):
		return Error, true
	}
	return Error, false
}

// equalFoldASCII is Rust's eq_ignore_ascii_case for a lower-case want.
// strings.EqualFold would also take the long s and the Kelvin sign.
func equalFoldASCII(s, want string) bool {
	if len(s) != len(want) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return strings.EqualFold(s, want)
}

// DateConfig configures how a date is read. The zero value is the crate's default.
type DateConfig struct {
	TimestampUnit TimestampUnit
}

// TimeConfig configures how a time is read. The zero value is the crate's default.
type TimeConfig struct {
	MicrosecondsPrecisionOverflowBehavior MicrosecondsPrecisionOverflowBehavior
	// UnixTimestampOffset is the time zone of times made from numbers.
	UnixTimestampOffset TzOffset
}

// DateTimeConfig configures how a datetime is read. The zero value is the crate's default.
type DateTimeConfig struct {
	TimestampUnit TimestampUnit
	TimeConfig    TimeConfig
}

// TzOffset is an optional time zone offset in seconds (Rust's Option<i32>).
// The zero value is none. Seconds is 0 when Valid is false, so that == works.
type TzOffset struct {
	Valid   bool
	Seconds int32
}

// Offset returns the offset of the given seconds.
func Offset(seconds int32) TzOffset { return TzOffset{true, seconds} }

const maxTzOffset = 24 * 3600

// tzOffsetInRange is abs(seconds) < 24 h. As in a release build of the crate,
// the smallest int32 passes: its abs() is negative.
func tzOffsetInRange(seconds int32) bool { return max(seconds, -seconds) < maxTzOffset }

func isDigit(c byte) bool { return c-'0' <= 9 }

// digitAt returns the digit at s[i]; false when there is none.
func digitAt(s string, i int) (byte, bool) {
	if i >= len(s) {
		return 0, false
	}
	d := s[i] - '0'
	return d, d <= 9
}

// putDigits writes value into buf with leading zeros, the last digits when it is too large.
func putDigits(buf []byte, value uint32) {
	for i := len(buf) - 1; i >= 0; i-- {
		buf[i] = '0' + byte(value%10)
		value /= 10
	}
}

// splitMilliseconds returns the whole seconds before the timestamp and the microseconds after them.
func splitMilliseconds(timestamp int64) (seconds int64, microseconds uint32) {
	seconds = timestamp / 1_000
	micros := int32(timestamp%1_000) * 1000
	if micros < 0 {
		seconds--
		micros += 1_000_000
	}
	return seconds, uint32(micros)
}

func timestampWatershed(timestamp int64) (int64, uint32, ParseError) {
	if timestamp == -1<<63 { // it has no absolute value
		return 0, 0, DateTooSmall
	}
	if -msWatershed <= timestamp && timestamp <= msWatershed {
		return timestamp, 0, NoError
	}
	seconds, microseconds := splitMilliseconds(timestamp)
	return seconds, microseconds, NoError
}

func timestampToSecondsMicros(timestamp int64, unit TimestampUnit) (int64, uint32, ParseError) {
	switch unit {
	case Second:
		return timestamp, 0, NoError
	case Millisecond:
		seconds, microseconds := splitMilliseconds(timestamp)
		return seconds, microseconds, NoError
	}
	return timestampWatershed(timestamp)
}

// resolveFloatTimestampUnit resolves Infer for a float timestamp, so that its
// integer and fractional parts are read with the same unit. It never returns Infer.
func resolveFloatTimestampUnit(timestamp float64, unit TimestampUnit) TimestampUnit {
	if unit != Infer {
		return unit
	}
	if timestamp > msWatershed || timestamp < -msWatershed {
		return Millisecond
	}
	return Second
}

// float64ToInt64 is Rust's `as i64`: the nearest value for one that does not fit, 0 for NaN.
func float64ToInt64(f float64) int64 {
	switch {
	case f != f:
		return 0
	case f >= 1<<63:
		return 1<<63 - 1
	case f < -1<<63:
		return -1 << 63
	}
	return int64(f)
}

// float64ToUint32 is Rust's `as u32`: the nearest value for one that does not fit, 0 for NaN.
func float64ToUint32(f float64) uint32 {
	switch {
	case !(f > 0):
		return 0
	case f >= 1<<32:
		return 1<<32 - 1
	}
	return uint32(f)
}
