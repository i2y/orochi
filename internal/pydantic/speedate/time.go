package speedate

// This file translates src/time.rs of the crate speedate 0.18.0.

import "cmp"

// Time is a time of the day with an optional time zone offset.
// == also compares the offsets; Compare compares the moments.
type Time struct {
	Hour        uint8  // 0 to 23
	Minute      uint8  // 0 to 59
	Second      uint8  // 0 to 59
	Microsecond uint32 // 0 to 999999
	// TzOffset is more than -24 hours and less than 24 hours.
	TzOffset TzOffset
}

func (t Time) appendTo(buf []byte) []byte {
	b := [15]byte{2: ':', 5: ':', 8: '.'}
	putDigits(b[0:2], uint32(t.Hour))
	putDigits(b[3:5], uint32(t.Minute))
	putDigits(b[6:8], uint32(t.Second))
	if t.Microsecond != 0 {
		putDigits(b[9:15], t.Microsecond)
		buf = append(buf, b[:]...)
	} else {
		buf = append(buf, b[:8]...)
	}
	if !t.TzOffset.Valid {
		return buf
	}
	if t.TzOffset.Seconds == 0 {
		return append(buf, 'Z')
	}
	minutes := t.TzOffset.Seconds / 60
	tz := [6]byte{0: '+', 3: ':'}
	if t.TzOffset.Seconds < 0 {
		tz[0], minutes = '-', -minutes
	}
	putDigits(tz[1:3], uint32(minutes/60))
	putDigits(tz[4:6], uint32(minutes%60))
	return append(buf, tz[:]...)
}

// String returns the time as HH:MM:SS[.ffffff][Z|+HH:MM].
func (t Time) String() string {
	var buf [21]byte
	return string(t.appendTo(buf[:0]))
}

// Compare returns -1, 0 or 1. When both times have an offset it compares the
// moments, otherwise it leaves the offsets out.
func (t Time) Compare(o Time) int {
	a, b := int64(t.TotalSeconds()), int64(o.TotalSeconds())
	if t.TzOffset.Valid && o.TzOffset.Valid {
		a -= int64(t.TzOffset.Seconds)
		b -= int64(o.TzOffset.Seconds)
	}
	return cmp.Or(cmp.Compare(a, b), cmp.Compare(t.Microsecond, o.Microsecond))
}

// ParseTime reads HH:MM[:SS[(.|,)f...]] with an optional offset: Z, z, +HH:MM or +HHMM.
func ParseTime(s string, config TimeConfig) (Time, ParseError) {
	return parseTimeOffset(s, 0, config)
}

// TimeFromTimestamp makes the time of the given seconds and microseconds after midnight.
func TimeFromTimestamp(second, microsecond uint32, config TimeConfig) (Time, ParseError) {
	if microsecond >= 1_000_000 {
		extra := microsecond / 1_000_000
		if second+extra < second {
			return Time{}, TimeTooLarge
		}
		second += extra
		microsecond %= 1_000_000
	}
	if second >= 86_400 {
		return Time{}, TimeTooLarge
	}
	return Time{
		Hour:        uint8(second / 3600),
		Minute:      uint8(second % 3600 / 60),
		Second:      uint8(second % 60),
		Microsecond: microsecond,
		TzOffset:    config.UnixTimestampOffset,
	}, NoError
}

// parseTimeOffset reads the time that starts at s[offset] and ends with s.
func parseTimeOffset(s string, offset int, config TimeConfig) (Time, ParseError) {
	pure, position, e := parsePureTime(s, offset, config)
	if e != NoError {
		return Time{}, e
	}
	if position < len(s) {
		c := s[position]
		position++
		if c == 'Z' || c == 'z' {
			pure.TzOffset = Offset(0)
		} else {
			var sign int32
			switch c {
			case '+':
				sign = 1
			case '-':
				sign = -1
			case 0xe2: // ISO 8601 also allows U+2212, the minus sign
				if len(s) < position+2 || s[position] != 0x88 || s[position+1] != 0x92 {
					return Time{}, InvalidCharTzSign
				}
				position += 2
				sign = -1
			default:
				return Time{}, InvalidCharTzSign
			}
			h1, ok1 := digitAt(s, position)
			h2, ok2 := digitAt(s, position+1)
			if !ok1 || !ok2 {
				return Time{}, InvalidCharTzHour
			}
			position += 2
			if position < len(s) && s[position] == ':' {
				position++
			}
			m1, ok1 := digitAt(s, position)
			m2, ok2 := digitAt(s, position+1)
			if !ok1 || !ok2 {
				return Time{}, InvalidCharTzMinute
			}
			position += 2

			minuteSeconds := int32(m1)*600 + int32(m2)*60
			if minuteSeconds >= 3600 {
				return Time{}, OutOfRangeTzMinute
			}
			seconds := sign * (int32(h1)*36000 + int32(h2)*3600 + minuteSeconds)
			if !tzOffsetInRange(seconds) {
				return Time{}, OutOfRangeTz
			}
			pure.TzOffset = Offset(seconds)
		}
	}
	if len(s) > position {
		return Time{}, ExtraCharacters
	}
	return pure, NoError
}

// TotalSeconds returns the seconds since midnight.
func (t Time) TotalSeconds() uint32 {
	return uint32(t.Hour)*3600 + uint32(t.Minute)*60 + uint32(t.Second)
}

// TotalMs returns the milliseconds since midnight.
func (t Time) TotalMs() uint32 { return t.TotalSeconds()*1000 + t.Microsecond/1000 }

// WithTimezoneOffset returns the same time of the day with another offset or none.
func (t Time) WithTimezoneOffset(tz TzOffset) (Time, ParseError) {
	if tz.Valid && !tzOffsetInRange(tz.Seconds) {
		return Time{}, OutOfRangeTz
	}
	t.TzOffset = tz
	return t, NoError
}

// InTimezone returns the time in another time zone. As in the crate, the
// result's offset is the difference of the two offsets.
func (t Time) InTimezone(tzOffset int32) (Time, ParseError) {
	if !tzOffsetInRange(tzOffset) {
		return Time{}, OutOfRangeTz
	}
	if !t.TzOffset.Valid {
		return Time{}, TzRequired
	}
	offset := tzOffset - t.TzOffset.Seconds
	seconds := max(int64(t.TotalSeconds())+int64(offset), 0)
	r, e := TimeFromTimestamp(uint32(seconds), t.Microsecond, TimeConfig{})
	if e != NoError {
		return Time{}, e
	}
	r.TzOffset = Offset(offset)
	return r, NoError
}

// parsePureTime reads the time without an offset that starts at s[offset], and
// returns the position after it. Durations use it too.
func parsePureTime(s string, offset int, config TimeConfig) (Time, int, ParseError) {
	if len(s)-offset < 5 {
		return Time{}, 0, TooShort
	}
	s = s[offset:]
	h1, h2 := s[0]-'0', s[1]-'0'
	if h1 > 9 || h2 > 9 {
		return Time{}, 0, InvalidCharHour
	}
	if s[2] != ':' {
		return Time{}, 0, InvalidCharTimeSep
	}
	m1, m2 := s[3]-'0', s[4]-'0'
	if m1 > 9 || m2 > 9 {
		return Time{}, 0, InvalidCharMinute
	}
	t := Time{Hour: h1*10 + h2, Minute: m1*10 + m2}
	if t.Hour > 23 {
		return Time{}, 0, OutOfRangeHour
	}
	if t.Minute > 59 {
		return Time{}, 0, OutOfRangeMinute
	}
	if len(s) == 5 || s[5] != ':' {
		return t, offset + 5, NoError
	}

	s1, ok1 := digitAt(s, 6)
	s2, ok2 := digitAt(s, 7)
	if !ok1 || !ok2 {
		return Time{}, 0, InvalidCharSecond
	}
	t.Second = s1*10 + s2
	if t.Second > 59 {
		return Time{}, 0, OutOfRangeSecond
	}
	if len(s) == 8 || s[8] != '.' && s[8] != ',' {
		return t, offset + 8, NoError
	}

	n := 0 // digits of the fraction
	for ; 9+n < len(s) && isDigit(s[9+n]); n++ {
		if n < 6 {
			t.Microsecond = t.Microsecond*10 + uint32(s[9+n]-'0')
		} else if config.MicrosecondsPrecisionOverflowBehavior == Error {
			return Time{}, 0, SecondFractionTooLong
		}
	}
	if n == 0 {
		return Time{}, 0, SecondFractionMissing
	}
	for i := n; i < 6; i++ {
		t.Microsecond *= 10
	}
	return t, offset + 9 + n, NoError
}
