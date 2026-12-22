package speedate

// This file translates src/date.rs of the crate speedate 0.18.0.

import "cmp"

// Date is a day of the proleptic Gregorian calendar in the years 0 to 9999.
type Date struct {
	Year  uint16
	Month uint8 // 1 to 12
	Day   uint8 // 1 to 31
}

const (
	// A number greater than this is in milliseconds, one less or equal in seconds:
	// in seconds this is 11th October 2603, in milliseconds 20th August 1970.
	msWatershed = 20_000_000_000
	// 9999-12-31T23:59:59 as a unix timestamp, the largest value allowed.
	unix9999 = 253_402_300_799
	// 0000-01-01T00:00:00+00:00 as a unix timestamp, the smallest value allowed.
	unix0000 = -62_167_219_200
)

func (d Date) appendTo(buf []byte) []byte {
	b := [10]byte{4: '-', 7: '-'}
	putDigits(b[0:4], uint32(d.Year))
	putDigits(b[5:7], uint32(d.Month))
	putDigits(b[8:10], uint32(d.Day))
	return append(buf, b[:]...)
}

// String returns the date as YYYY-MM-DD.
func (d Date) String() string {
	var buf [10]byte
	return string(d.appendTo(buf[:0]))
}

// Compare returns -1, 0 or 1.
func (d Date) Compare(o Date) int { return cmp.Compare(d.number(), o.number()) }

// number is a number that orders the dates.
func (d Date) number() uint32 { return uint32(d.Year)<<16 | uint32(d.Month)<<8 | uint32(d.Day) }

// ParseDateRFC3339 reads YYYY-MM-DD.
func ParseDateRFC3339(s string) (Date, ParseError) {
	d, e := parseDatePartial(s)
	if e != NoError {
		return Date{}, e
	}
	if len(s) > 10 {
		return Date{}, ExtraCharacters
	}
	return d, NoError
}

// ParseDate reads YYYY-MM-DD or a unix timestamp that is exactly at midnight.
func ParseDate(s string, config DateConfig) (Date, ParseError) {
	d, e := ParseDateRFC3339(s)
	if e == NoError {
		return d, NoError
	}
	if v, ok := ParseInt(s); ok {
		return DateFromTimestamp(v, true, config)
	}
	return Date{}, e
}

// DateFromTimestamp makes the date of a unix timestamp in seconds or milliseconds.
// With requireExact it must be exactly at midnight, otherwise it is rounded down.
func DateFromTimestamp(timestamp int64, requireExact bool, config DateConfig) (Date, ParseError) {
	seconds, microseconds, e := timestampToSecondsMicros(timestamp, config.TimestampUnit)
	if e != NoError {
		return Date{}, e
	}
	d, remaining, e := dateFromTimestampCalc(seconds)
	if e != NoError {
		return Date{}, e
	}
	if requireExact && (remaining != 0 || microseconds != 0) {
		return Date{}, DateNotExact
	}
	return d, NoError
}

// Timestamp returns the seconds between 1970-01-01 and d.
func (d Date) Timestamp() int64 {
	days := int64(d.Year)*365 + int64(d.OrdinalDay()-1) + interveningLeapYears(int64(d.Year))
	return days*86400 + unix0000
}

// TimestampMs returns the milliseconds between 1970-01-01 and d.
func (d Date) TimestampMs() int64 { return d.Timestamp() * 1000 }

// Today returns the current date in the time zone of the given offset in seconds.
func Today(tzOffset int32) (Date, ParseError) {
	now, e := Now(tzOffset)
	return now.Date, e
}

// OrdinalDay returns the day of the year, starting from 1.
func (d Date) OrdinalDay() uint16 {
	day := uint16(d.Day)
	if d.Month > 2 && isLeapYear(d.Year) {
		day++
	}
	switch d.Month {
	case 1:
		return day
	case 2:
		return day + 31
	case 3:
		return day + 59
	case 4:
		return day + 90
	case 5:
		return day + 120
	case 6:
		return day + 151
	case 7:
		return day + 181
	case 8:
		return day + 212
	case 9:
		return day + 243
	case 10:
		return day + 273
	case 11:
		return day + 304
	}
	return day + 334
}

// dateFromTimestampCalc returns the date of a timestamp in seconds and the seconds after midnight.
func dateFromTimestampCalc(timestamp int64) (Date, uint32, ParseError) {
	if timestamp < unix0000 {
		return Date{}, 0, DateTooSmall
	}
	if timestamp > unix9999 {
		return Date{}, 0, DateTooLarge
	}
	diff := timestamp - unix0000
	deltaDays := diff / 86_400
	year := deltaDays / 365

	// the day of the year, starting from 1
	ordinalDay := deltaDays%365 - interveningLeapYears(year) + 1
	leapYear := isLeapYear(uint16(year))
	for ordinalDay < 1 {
		year--
		leapYear = isLeapYear(uint16(year))
		if leapYear {
			ordinalDay += 366
		} else {
			ordinalDay += 365
		}
	}
	month, day := monthDay(int(ordinalDay), leapYear)
	return Date{uint16(year), month, day}, uint32(diff % 86_400), NoError
}

// parseDatePartial reads a date and does not look at what follows it.
func parseDatePartial(s string) (Date, ParseError) {
	if len(s) < 10 {
		return Date{}, TooShort
	}
	y1, y2, y3, y4 := s[0]-'0', s[1]-'0', s[2]-'0', s[3]-'0'
	if y1 > 9 || y2 > 9 || y3 > 9 || y4 > 9 {
		return Date{}, InvalidCharYear
	}
	if s[4] != '-' {
		return Date{}, InvalidCharDateSep
	}
	m1, m2 := s[5]-'0', s[6]-'0'
	if m1 > 9 || m2 > 9 {
		return Date{}, InvalidCharMonth
	}
	if s[7] != '-' {
		return Date{}, InvalidCharDateSep
	}
	d1, d2 := s[8]-'0', s[9]-'0'
	if d1 > 9 || d2 > 9 {
		return Date{}, InvalidCharDay
	}
	year := uint16(y1)*1000 + uint16(y2)*100 + uint16(y3)*10 + uint16(y4)
	month, day := m1*10+m2, d1*10+d2

	var maxDays uint8
	switch month {
	case 1, 3, 5, 7, 8, 10, 12:
		maxDays = 31
	case 4, 6, 9, 11:
		maxDays = 30
	case 2:
		maxDays = 28
		if isLeapYear(year) {
			maxDays = 29
		}
	default:
		return Date{}, OutOfRangeMonth
	}
	if day < 1 || day > maxDays {
		return Date{}, OutOfRangeDay
	}
	return Date{year, month, day}, NoError
}

func isLeapYear(year uint16) bool {
	if year%100 == 0 {
		return year%400 == 0
	}
	return year%4 == 0
}

// interveningLeapYears returns the number of leap years in the given number of years since 0000.
func interveningLeapYears(years int64) int64 {
	if years == 0 {
		return 0
	}
	return (years-1)/4 - (years-1)/100 + (years-1)/400 + 1
}

// monthEnds holds the last day of each month but December, counted from the start of a common year.
var monthEnds = [...]int{31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334}

func monthDay(ordinalDay int, leapYear bool) (month, day uint8) {
	start := 0
	for i, end := range monthEnds {
		if leapYear && i > 0 {
			end++
		}
		if ordinalDay <= end {
			return uint8(i + 1), uint8(ordinalDay - start)
		}
		start = end
	}
	return 12, uint8(ordinalDay - start)
}
