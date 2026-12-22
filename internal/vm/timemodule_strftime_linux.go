// The wcsftime of the C library of linux, which Modules/timemodule.c of
// CPython 3.15.3 calls. It is written from POSIX (strftime() in the System
// Interfaces), the manual page strftime(3), and the results of
// time.strftime in CPython 3.15.3 on Ubuntu 24.04 for each combination of
// flags, width, modifier and conversion.
//
// A conversion is a "%", flags, a width, a modifier (E or O) and a
// character:
//   - The flags _ (pad with spaces), 0 (pad with zeros) and - (do not pad)
//     replace each other. ^ makes the letters capitals, and # does so for
//     the names of days and months and makes those of %p small.
//   - A result shorter than the width is padded on the left, with the
//     zeros of a number after its sign. The flag - with a width pads with
//     spaces.
//   - What is no conversion, or one that does not take the modifier, stays
//     as it is written, and is padded as a text.
//
// orochi: the LC_TIME locale of linux is always C's (libc_locale_linux.go),
// so the modifiers change nothing.

package vm

import "strconv"

// strftime_writer writes the result of wcsftime.
type strftime_writer struct {
	ts   *ThreadState
	tm   *tm
	out  []rune // its capacity is the size of the buffer
	full bool   // the result does not fit in the buffer
}

// strftime_spec are the flags and the width of a conversion.
type strftime_spec struct {
	pad   byte // '_', '0', '-', or 0 for the conversion's own
	upper bool // ^
	swap  bool // #
	width int
}

// wcsftime formats timeptr as the wide characters of format say into wcs.
// It returns the number of wide characters before the terminating null, or
// 0 when they do not fit.
func wcsftime(ts *ThreadState, wcs []rune, format []rune, timeptr *tm) int {
	tzset(ts)
	w := strftime_writer{ts: ts, tm: timeptr, out: wcs[:0:len(wcs)]}
	w.format(format, false)
	if w.full || len(w.out) == len(wcs) {
		return 0
	}
	wcs[len(w.out)] = 0
	return len(w.out)
}

// reserve makes room for a field of n characters that is padded with fill
// to width, and writes the padding. It returns false if there is no room.
func (w *strftime_writer) reserve(n, width int, fill rune) bool {
	if w.full || max(n, width) > cap(w.out)-len(w.out) {
		w.full = true
		return false
	}
	for ; width > n; width-- {
		w.out = append(w.out, fill)
	}
	return true
}

// text writes s, padded to the width of spec.
func (w *strftime_writer) text(s string, spec strftime_spec) {
	fill := ' '
	if spec.pad == '0' {
		fill = '0'
	}
	if w.reserve(len(s), spec.width, fill) {
		for i := 0; i < len(s); i++ {
			w.out = append(w.out, strftime_case(rune(s[i]), spec.upper))
		}
	}
}

// zone writes the name of a time zone, which a struct_time can give in the
// encoding of the LC_CTYPE locale, padded to the width of spec.
func (w *strftime_writer) zone(s string, spec strftime_spec) {
	if is_all_ascii(s) {
		w.text(s, spec)
		return
	}
	name := make([]rune, len(s))
	n := mbstowcs(w.ts, name, s, len(name))
	if n < 0 {
		w.full = true // no result
		return
	}
	fill := ' '
	if spec.pad == '0' {
		fill = '0'
	}
	if w.reserve(n, spec.width, fill) {
		w.out = append(w.out, name[:n]...)
	}
}

// number writes n with at least digits characters, padded with fill unless
// spec says otherwise.
func (w *strftime_writer) number(n int64, digits int, fill byte, spec strftime_spec) {
	width := max(digits, spec.width)
	switch spec.pad {
	case '_':
		fill = ' '
	case '0':
		fill = '0'
	case '-':
		fill = ' '
		width = spec.width
	}
	var buf [20]byte
	s := strconv.AppendInt(buf[:0], n, 10)
	if s[0] == '-' && fill == '0' {
		if !w.reserve(1, 0, 0) {
			return
		}
		w.out = append(w.out, '-')
		s = s[1:]
		width--
	}
	if w.reserve(len(s), width, rune(fill)) {
		for _, c := range s {
			w.out = append(w.out, rune(c))
		}
	}
}

// compound writes the result of format, padded as a text.
func (w *strftime_writer) compound(format string, spec strftime_spec) {
	var buf [32]rune
	runes := buf[:0]
	for i := 0; i < len(format); i++ {
		runes = append(runes, rune(format[i]))
	}
	start := len(w.out)
	w.format(runes, spec.upper)
	n := len(w.out) - start
	if n >= spec.width {
		return
	}
	fill := ' '
	if spec.pad == '0' {
		fill = '0'
	}
	if w.reserve(0, spec.width-n, fill) {
		copy(w.out[len(w.out)-n:], w.out[start:start+n])
		for i := start; i < len(w.out)-n; i++ {
			w.out[i] = fill
		}
	}
}

// strftime_case is c, as a capital when upper is set.
func strftime_case(c rune, upper bool) rune {
	if upper && 'a' <= c && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// strftime_isoyear returns the year of ISO 8601 that has the week of t, and
// the number of the week. A week starts on Monday and belongs to the year
// that has its Thursday; week 1 has the first Thursday.
func strftime_isoyear(t *tm) (year, week int64) {
	days := func(year int64) int64 {
		if isleap(year) != 0 {
			return DAYSPERLYEAR
		}
		return DAYSPERNYEAR
	}
	year = int64(t.tm_year) + TM_YEAR_BASE
	thursday := int64(t.tm_yday) - (int64(t.tm_wday)+6)%7 + 3
	if thursday < 0 {
		year--
		thursday += days(year)
	} else if n := days(year); thursday >= n {
		year++
		thursday -= n
	}
	return year, thursday/7 + 1
}

// strftime_divmod returns the century of year and the year in it, which is
// never negative.
func strftime_divmod(year int64) (century, rest int64) {
	century, rest = year/100, year%100
	if rest < 0 {
		century--
		rest += 100
	}
	return century, rest
}

// strftime_modifiers are the conversions that take the modifier E, and
// those that take O.
const (
	strftime_E = "%CcnPpRrstTuXxYyZz"
	strftime_O = "%BbCdeGgHhIjklMmnPpRrSsTtUuVWwyZz"
)

// strftime_has reports whether c is one of chars.
func strftime_has(chars string, c rune) bool {
	for i := 0; i < len(chars); i++ {
		if rune(chars[i]) == c {
			return true
		}
	}
	return false
}

// format writes the time as format says, in capitals when upper is set.
func (w *strftime_writer) format(format []rune, upper bool) {
	at := func(i int) rune {
		if i < len(format) {
			return format[i]
		}
		return 0
	}
	for i := 0; at(i) != 0 && !w.full; i++ {
		if format[i] != '%' {
			if w.reserve(1, 0, 0) {
				w.out = append(w.out, format[i])
			}
			continue
		}
		start := i
		i++
		spec := strftime_spec{upper: upper}
	flags:
		for ; ; i++ {
			switch c := at(i); c {
			case '_', '0', '-':
				spec.pad = byte(c)
			case '^':
				spec.upper = true
			case '#':
				spec.swap = true
			default:
				break flags
			}
		}
		for ; '0' <= at(i) && at(i) <= '9'; i++ {
			// A width beyond the buffer is as good as any other.
			spec.width = min(spec.width*10+int(at(i)-'0'), cap(w.out)+1)
		}
		ok := true
		switch at(i) {
		case 'E':
			i++
			ok = strftime_has(strftime_E, at(i))
		case 'O':
			i++
			ok = strftime_has(strftime_O, at(i))
		}
		if ok && w.convert(at(i), spec) {
			continue
		}
		if at(i) == 0 {
			i--
		}
		fill := ' '
		if spec.pad == '0' {
			fill = '0'
		}
		if w.reserve(i+1-start, spec.width, fill) {
			for _, c := range format[start : i+1] {
				w.out = append(w.out, strftime_case(c, spec.upper))
			}
		}
	}
}

// convert writes the conversion c, and returns false when there is none.
func (w *strftime_writer) convert(c rune, spec strftime_spec) bool {
	t := w.tm
	names := &_C_time_locale
	name := func(names []string, i int) {
		spec.upper = spec.upper || spec.swap
		if i < 0 || i >= len(names) {
			w.text("?", spec)
		} else {
			w.text(names[i], spec)
		}
	}
	hour12 := func() int64 {
		return (int64(t.tm_hour)+11)%12 + 1
	}
	switch c {
	case '%':
		w.text("%", spec)
	case 'n':
		w.text("\n", spec)
	case 't':
		w.text("\t", spec)

	// The names.
	case 'A':
		name(names.weekday[:], int(t.tm_wday))
	case 'a':
		name(names.wday[:], int(t.tm_wday))
	case 'B':
		name(names.month[:], int(t.tm_mon))
	case 'b', 'h':
		name(names.mon[:], int(t.tm_mon))
	case 'p', 'P':
		half := names.am
		if t.tm_hour >= 12 {
			half = names.pm
		}
		if c == 'P' || spec.swap {
			spec.upper = false
			if half == names.pm {
				half = "pm"
			} else {
				half = "am"
			}
		}
		w.text(half, spec)

	// The combinations.
	case 'c':
		w.compound(names.c_fmt, spec)
	case 'D', 'x':
		w.compound("%m/%d/%y", spec)
	case 'F':
		w.compound("%Y-%m-%d", spec)
	case 'R':
		w.compound("%H:%M", spec)
	case 'r':
		w.compound(names.ampm_fmt, spec)
	case 'T', 'X':
		w.compound("%H:%M:%S", spec)

	// The numbers.
	case 'C':
		century, _ := strftime_divmod(int64(t.tm_year) + TM_YEAR_BASE)
		w.number(century, 1, '0', spec)
	case 'd':
		w.number(int64(t.tm_mday), 2, '0', spec)
	case 'e':
		w.number(int64(t.tm_mday), 2, ' ', spec)
	case 'G':
		year, _ := strftime_isoyear(t)
		w.number(year, 1, '0', spec)
	case 'g':
		year, _ := strftime_isoyear(t)
		_, year = strftime_divmod(year)
		w.number(year, 2, '0', spec)
	case 'H':
		w.number(int64(t.tm_hour), 2, '0', spec)
	case 'I':
		w.number(hour12(), 2, '0', spec)
	case 'j':
		w.number(int64(t.tm_yday)+1, 3, '0', spec)
	case 'k':
		w.number(int64(t.tm_hour), 2, ' ', spec)
	case 'l':
		w.number(hour12(), 2, ' ', spec)
	case 'M':
		w.number(int64(t.tm_min), 2, '0', spec)
	case 'm':
		w.number(int64(t.tm_mon)+1, 2, '0', spec)
	case 'S':
		w.number(int64(t.tm_sec), 2, '0', spec)
	case 's':
		copied := *t
		w.number(int64(mktime(w.ts, &copied)), 1, ' ', spec)
	case 'U':
		w.number((int64(t.tm_yday)+7-int64(t.tm_wday))/7, 2, '0', spec)
	case 'u':
		w.number((int64(t.tm_wday)+6)%7+1, 1, '0', spec)
	case 'V':
		_, week := strftime_isoyear(t)
		w.number(week, 2, '0', spec)
	case 'W':
		w.number((int64(t.tm_yday)+7-(int64(t.tm_wday)+6)%7)/7, 2, '0', spec)
	case 'w':
		w.number(int64(t.tm_wday), 1, '0', spec)
	case 'Y':
		w.number(int64(t.tm_year)+TM_YEAR_BASE, 1, '0', spec)
	case 'y':
		_, year := strftime_divmod(int64(t.tm_year) + TM_YEAR_BASE)
		w.number(year, 2, '0', spec)

	// The time zone.
	case 'Z':
		zone := ""
		if t.tm_zone != tm_zone_NULL {
			zone = t.tm_zone
		}
		if zone == "" && t.tm_isdst >= 0 {
			lt := get_libc_time(w.ts)
			lt.lcl_rwlock.Lock()
			i := btoi(t.tm_isdst != 0)
			if lt.tzname[i] == tzname_wildabbr {
				i = 1 - i // the zone has one name
			}
			zone = lt.get_tzname(i)
			lt.lcl_rwlock.Unlock()
		}
		// The flags for the letters do not reach the name, and - turns the
		// width off.
		spec.upper = false
		if spec.pad == '-' {
			spec.width = 0
		}
		w.zone(zone, spec)
	case 'z':
		if t.tm_isdst < 0 {
			break
		}
		// The offset is taken as an int, as CPython shows for a struct_time
		// with a large one.
		offset := int64(int32(t.tm_gmtoff))
		sign, minutes := "+", offset/SECSPERMIN
		if offset < 0 {
			sign, minutes = "-", -minutes
		}
		// The width holds for the sign and for the number.
		w.text(sign, spec)
		w.number(minutes/60*100+minutes%60, 4, '0', spec)

	default:
		return false
	}
	return true
}
