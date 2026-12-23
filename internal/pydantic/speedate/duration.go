package speedate

// This file translates src/duration.rs of the crate speedate 0.18.0.

import (
	"cmp"
	"math"
	"strconv"
	"strings"
)

// Duration is a length of time with a sign.
//
// The texts that ParseDuration reads:
//   - PnYnMnWnDTnHnMnS (ISO 8601; W may stand beside the others): a year has 365 days, a month 30.
//     The last quantity may have a fraction.
//   - HH:MM[:SS[.ffffff]], with up to ten digits for the hours.
//   - n d[ay[s]][,][ ][HH:MM...]
//
// A sign may stand before each of them.
type Duration struct {
	Positive    bool
	Day         uint32
	Second      uint32 // 0 to 86399
	Microsecond uint32 // 0 to 999999
}

// String returns the duration as [-]PnYnDTnHnMnS.
func (d Duration) String() string { return string(d.AppendTo(nil)) }

// AppendTo appends what String returns to buf.
func (d Duration) AppendTo(buf []byte) []byte {
	unit := func(n uint32, c byte) {
		if n != 0 {
			buf = append(strconv.AppendUint(buf, uint64(n), 10), c)
		}
	}
	if !d.Positive {
		buf = append(buf, '-')
	}
	buf = append(buf, 'P')
	unit(d.Day/365, 'Y')
	unit(d.Day%365, 'D')
	if d.Second != 0 || d.Microsecond != 0 {
		buf = append(buf, 'T')
		unit(d.Second/3600, 'H')
		unit(d.Second%3600/60, 'M')
		sec := d.Second % 60
		if d.Microsecond == 0 {
			unit(sec, 'S')
		} else {
			buf = strconv.AppendUint(buf, uint64(sec), 10)
			b := [7]byte{0: '.'}
			putDigits(b[1:], d.Microsecond)
			n := len(b)
			for b[n-1] == '0' {
				n--
			}
			buf = append(append(buf, b[:n]...), 'S')
		}
	} else if d.Day == 0 {
		buf = append(buf, "T0S"...)
	}
	return buf
}

// Compare returns -1, 0 or 1. The sign counts first: a positive duration is
// greater than every negative one, also when both are zero.
func (d Duration) Compare(o Duration) int {
	if d.Positive != o.Positive {
		if d.Positive {
			return 1
		}
		return -1
	}
	c := cmp.Or(cmp.Compare(d.Day, o.Day), cmp.Compare(d.Second, o.Second), cmp.Compare(d.Microsecond, o.Microsecond))
	if !d.Positive {
		c = -c
	}
	return c
}

// NewDuration makes a duration and brings the seconds and microseconds into their ranges.
func NewDuration(positive bool, day, second, microsecond uint32) (Duration, ParseError) {
	return Duration{positive, day, second, microsecond}.normalize()
}

// ParseDuration reads a duration.
func ParseDuration(s string, config TimeConfig) (Duration, ParseError) {
	positive := true
	if s != "" && (s[0] == '-' || s[0] == '+') {
		positive = s[0] == '+'
		s = s[1:]
	}
	var d Duration
	var e ParseError
	switch {
	case s == "":
		return Duration{}, TooShort
	case s[0] == 'P':
		d, e = parseISODuration(s[1:])
	case strings.IndexByte(s, 'd') >= 0 || strings.IndexByte(s, 'D') >= 0 || len(s) < 5:
		d, e = parseDaysTime(s, config)
	default:
		d, e = parseDurationTime(s, config)
	}
	if e != NoError {
		return Duration{}, e
	}
	d.Positive = positive
	return d.normalize()
}

// SignedTotalSeconds returns the days and seconds as seconds, with the sign.
func (d Duration) SignedTotalSeconds() int64 {
	n := int64(d.Day)*86400 + int64(d.Second)
	if !d.Positive {
		return -n
	}
	return n
}

// SignedTotalMs returns the duration in milliseconds, with the sign.
func (d Duration) SignedTotalMs() int64 {
	return d.SignedTotalSeconds()*1000 + int64(d.SignedMicroseconds())/1000
}

// SignedMicroseconds returns the microseconds after the last second, with the sign.
func (d Duration) SignedMicroseconds() int32 {
	if !d.Positive {
		return -int32(d.Microsecond)
	}
	return int32(d.Microsecond)
}

func (d Duration) normalize() (Duration, ParseError) {
	var ok bool
	if d.Microsecond >= 1_000_000 {
		if d.Second, ok = addUint32(d.Second, d.Microsecond/1_000_000); !ok {
			return Duration{}, DurationValueTooLarge
		}
		d.Microsecond %= 1_000_000
	}
	if d.Second >= 86_400 {
		if d.Day, ok = addUint32(d.Day, d.Second/86_400); !ok {
			return Duration{}, DurationValueTooLarge
		}
		d.Second %= 86_400
	}
	if d.Day > 999_999_999 {
		return Duration{}, DurationDaysTooLarge
	}
	return d, NoError
}

func addUint32(a, b uint32) (uint32, bool) { return a + b, a+b >= a }

// mulAddUint32 returns sum + a*b.
func mulAddUint32(sum, a, b uint32) (uint32, bool) {
	r := uint64(a)*uint64(b) + uint64(sum)
	return uint32(r), r <= math.MaxUint32
}

// parseISODuration reads an ISO duration without its P.
func parseISODuration(s string) (Duration, ParseError) {
	var d Duration
	gotT, lastHadFraction := false, false
	position := 0
	for ; position < len(s); position++ {
		if s[position] == 'T' {
			if gotT {
				return Duration{}, DurationTRepeated
			}
			gotT = true
			continue
		}
		value, fraction, hasFraction, n, e := parseNumberFrac(s[position:])
		if e != NoError {
			return Duration{}, e
		}
		if lastHadFraction {
			return Duration{}, DurationInvalidFraction
		}
		lastHadFraction = hasFraction
		position += n
		var unit byte
		if position < len(s) {
			unit = s[position]
		}
		var mult uint32
		ok := true
		if gotT {
			switch unit {
			case 'H':
				mult = 3600
			case 'M':
				mult = 60
			case 'S':
				mult = 1
			default:
				return Duration{}, DurationInvalidTimeUnit
			}
			if d.Second, ok = mulAddUint32(d.Second, mult, value); !ok {
				return Duration{}, DurationValueTooLarge
			}
			if hasFraction {
				if d.Second, ok = d.addFraction(float64(fraction * float64(mult))); !ok {
					return Duration{}, DurationValueTooLarge
				}
			}
			continue
		}
		switch unit {
		case 'Y':
			mult = 365
		case 'M':
			mult = 30
		case 'W':
			mult = 7
		case 'D':
			mult = 1
		default:
			return Duration{}, DurationInvalidDateUnit
		}
		if d.Day, ok = mulAddUint32(d.Day, value, mult); !ok {
			return Duration{}, DurationValueTooLarge
		}
		if hasFraction {
			extraDays := float64(fraction * float64(mult))
			fullDays := math.Trunc(extraDays)
			if d.Day, ok = addUint32(d.Day, float64ToUint32(fullDays)); !ok {
				return Duration{}, DurationValueTooLarge
			}
			if d.Second, ok = d.addFraction(float64(float64(extraDays-fullDays) * 86_400.0)); !ok {
				return Duration{}, DurationValueTooLarge
			}
		}
	}
	// at least one field
	if position < 2 {
		return Duration{}, TooShort
	}
	return d, NoError
}

// addFraction sets the microseconds to those of the given seconds, and returns
// d.Second plus the whole ones. Only one quantity has a fraction, so the
// microseconds are still 0. The conversions here and at the calls keep the
// compiler from fusing two operations, which would round differently.
func (d *Duration) addFraction(seconds float64) (uint32, bool) {
	full := math.Trunc(seconds)
	d.Microsecond = float64ToUint32(math.Round(float64(seconds-full) * 1_000_000.0))
	return addUint32(d.Second, float64ToUint32(full))
}

// parseDaysTime reads "n days, HH:MM:SS"; the time may be missing.
func parseDaysTime(s string, config TimeConfig) (Duration, ParseError) {
	day, n, e := parseNumber(s)
	if e != NoError {
		return Duration{}, e
	}
	// d or D next, with a space before it or not
	rest := strings.TrimPrefix(s[n:], " ")
	if rest == "" || rest[0] != 'd' && rest[0] != 'D' {
		return Duration{}, DurationInvalidDays
	}
	rest = rest[1:]

	// the rest of the word "day" or "days"
	if rest != "" && (rest[0] == 'a' || rest[0] == 'A') {
		switch {
		case strings.HasPrefix(rest, "ays"), strings.HasPrefix(rest, "AYS"):
			rest = rest[3:]
		case strings.HasPrefix(rest, "ay"), strings.HasPrefix(rest, "AY"):
			rest = rest[2:]
		default:
			return Duration{}, DurationInvalidDays
		}
	}

	rest = strings.TrimPrefix(strings.TrimPrefix(rest, ","), " ")
	if rest == "" {
		return Duration{Day: day}, NoError
	}

	t, e := parseDurationTime(rest, config)
	if e != NoError {
		return Duration{}, e
	}
	if t.Day > 0 { // 1d 24:00:00 is not allowed
		return Duration{}, DurationHourValueTooLarge
	}
	t.Day = day
	return t, NoError
}

// parseDurationTime reads hours of any number of digits up to ten, then :MM[:SS[.ffffff]].
func parseDurationTime(s string, config TimeConfig) (Duration, ParseError) {
	if len(s) < 5 {
		return Duration{}, TooShort
	}
	const hourLimit = 24 * 100_000_000
	hourPart, rest, found := strings.Cut(s, ":")
	if !found {
		return Duration{}, InvalidCharHour
	}
	if len(hourPart) > 10 {
		return Duration{}, DurationHourValueTooLarge
	}
	var hour uint64
	for i := 0; i < len(hourPart); i++ {
		if !isDigit(hourPart[i]) {
			return Duration{}, InvalidCharHour
		}
		hour = hour*10 + uint64(hourPart[i]-'0')
	}
	if hour > hourLimit {
		return Duration{}, DurationHourValueTooLarge
	}

	// the rest is read as a time of the hour 00
	const longest = len("MM:SS.ffffff")
	if len(rest) > longest {
		if config.MicrosecondsPrecisionOverflowBehavior == Error {
			return Duration{}, SecondFractionTooLong
		}
		rest = rest[:longest]
	}
	var buf [3 + longest]byte
	n := copy(buf[:], "00:")
	n += copy(buf[n:], rest)
	t, position, e := parsePureTime(string(buf[:n]), 0, config)
	if e != NoError {
		return Duration{}, e
	}
	if n > position {
		return Duration{}, ExtraCharacters
	}
	return Duration{
		Day:         uint32(hour / 24),
		Second:      t.TotalSeconds() + uint32(hour%24)*3_600,
		Microsecond: t.Microsecond,
	}, NoError
}

// parseNumber reads digits and returns their number too.
func parseNumber(s string) (value uint32, n int, e ParseError) {
	if s == "" || !isDigit(s[0]) {
		return 0, 0, DurationInvalidNumber
	}
	for ; n < len(s) && isDigit(s[n]); n++ {
		var ok bool
		if value, ok = mulAddUint32(uint32(s[n]-'0'), value, 10); !ok {
			return 0, 0, DurationValueTooLarge
		}
	}
	return value, n, NoError
}

// parseNumberFrac reads digits, and a fraction after a point or a comma (which may have no digits).
func parseNumberFrac(s string) (value uint32, fraction float64, hasFraction bool, n int, e ParseError) {
	value, n, e = parseNumber(s)
	if e != NoError || n == len(s) || s[n] != '.' && s[n] != ',' {
		return value, 0, false, n, e
	}
	decimal, denominator := 0.0, 1.0
	for n++; n < len(s) && isDigit(s[n]); n++ {
		// the conversion keeps the compiler from fusing the two operations
		decimal = float64(decimal*10.0) + float64(s[n]-'0')
		denominator *= 10.0
	}
	return value, decimal / denominator, true, n, NoError
}
