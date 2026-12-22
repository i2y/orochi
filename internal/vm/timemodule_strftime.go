//go:build darwin || linux

// The strftime of the C library that Modules/timemodule.c of CPython
// 3.14.6 calls, through wcsftime, on darwin and linux: strftime.c as
// Apple's Libc has it (stdtime/FreeBSD/strftime.c, tzcode's strftime with
// FreeBSD's padding flags) in the LC_TIME locale of the run
// (libc_locale.go), inside Apple's wcsftime.c (locale/FreeBSD).
//
// orochi:
//   - On linux, CPython's C library is glibc, whose strftime
//     (time/strftime_l.c) differs: it takes the flags _ - 0 ^ # and a width
//     before any conversion, prints an unknown conversion with its %, and
//     has conversions of its own (%P, %Ok ...). This translation stands in
//     for it there, with tm_gmtoff for %z as glibc takes it (TM_GMTOFF).
//   - The warning of YEAR_2000_NAME goes to C's stderr, the run's standard
//     error (see pylifecycle.go), not to sys.stderr.

// The notice of strftime.c (stdtime/FreeBSD of Apple's Libc):
/*
 * Copyright (c) 1989 The Regents of the University of California.
 * All rights reserved.
 *
 * Redistribution and use in source and binary forms are permitted
 * provided that the above copyright notice and this paragraph are
 * duplicated in all such forms and that any documentation,
 * advertising materials, and other materials related to such
 * distribution and use acknowledge that the software was developed
 * by the University of California, Berkeley. The name of the
 * University may not be used to endorse or promote products derived
 * from this software without specific prior written permission.
 * THIS SOFTWARE IS PROVIDED ``AS IS'' AND WITHOUT ANY EXPRESS OR
 * IMPLIED WARRANTIES, INCLUDING, WITHOUT LIMITATION, THE IMPLIED
 * WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE.
 */

package vm

import (
	"fmt"
	"math"
	"os"
)

// lc_time_T is an LC_TIME locale (FreeBSD's struct lc_time_T).
type lc_time_T struct {
	mon       [MONSPERYEAR]string
	month     [MONSPERYEAR]string
	wday      [DAYSPERWEEK]string
	weekday   [DAYSPERWEEK]string
	X_fmt     string
	x_fmt     string
	c_fmt     string
	am        string
	pm        string
	date_fmt  string
	alt_month [MONSPERYEAR]string
	md_order  string
	ampm_fmt  string
}

// The notice of timelocal.c (stdtime/FreeBSD of Apple's Libc):
/*
 * Copyright (c) 2001 Alexey Zelkin <phantom@FreeBSD.org>
 * Copyright (c) 1997 FreeBSD Inc.
 * All rights reserved.
 *
 * Redistribution and use in source and binary forms, with or without
 * modification, are permitted provided that the following conditions
 * are met:
 * 1. Redistributions of source code must retain the above copyright
 *    notice, this list of conditions and the following disclaimer.
 * 2. Redistributions in binary form must reproduce the above copyright
 *    notice, this list of conditions and the following disclaimer in the
 *    documentation and/or other materials provided with the distribution.
 *
 * THIS SOFTWARE IS PROVIDED BY THE AUTHOR AND CONTRIBUTORS ``AS IS'' AND
 * ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
 * IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
 * ARE DISCLAIMED.  IN NO EVENT SHALL THE AUTHOR OR CONTRIBUTORS BE LIABLE
 * FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
 * DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS
 * OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION)
 * HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT
 * LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY
 * OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF
 * SUCH DAMAGE.
 */

// _C_time_locale is the LC_TIME of the C locale (FreeBSD's timelocal.c).
var _C_time_locale = lc_time_T{
	mon: [MONSPERYEAR]string{
		"Jan", "Feb", "Mar", "Apr", "May", "Jun",
		"Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
	},
	month: [MONSPERYEAR]string{
		"January", "February", "March", "April", "May", "June",
		"July", "August", "September", "October", "November", "December",
	},
	wday: [DAYSPERWEEK]string{
		"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat",
	},
	weekday: [DAYSPERWEEK]string{
		"Sunday", "Monday", "Tuesday", "Wednesday",
		"Thursday", "Friday", "Saturday",
	},

	/* X_fmt */
	X_fmt: "%H:%M:%S",

	/*
	 * x_fmt
	 * Since the C language standard calls for
	 * "date, using locale's date format," anything goes.
	 * Using just numbers (as here) makes Quakers happier;
	 * it's also compatible with SVR4.
	 */
	x_fmt: "%m/%d/%y",

	/*
	 * c_fmt
	 */
	c_fmt: "%a %b %e %H:%M:%S %Y",

	/* am */
	am: "AM",

	/* pm */
	pm: "PM",

	/* date_fmt */
	date_fmt: "%a %b %e %H:%M:%S %Z %Y",

	/* alt_month
	 * Standalone months forms for %OB
	 */
	alt_month: [MONSPERYEAR]string{
		"January", "February", "March", "April", "May", "June",
		"July", "August", "September", "October", "November", "December",
	},

	/* md_order
	 * Month / day order in dates
	 */
	md_order: "md",

	/* ampm_fmt
	 * To determine 12-hour clock format time (empty, if N/A)
	 */
	ampm_fmt: "%I:%M:%S %p",
}

const (
	IN_NONE = 0
	IN_SOME = 1
	IN_THIS = 2
	IN_ALL  = 3
)

const (
	PAD_DEFAULT = 0
	PAD_LESS    = 1
	PAD_SPACE   = 2
	PAD_ZERO    = 3
)

const (
	PAD_FMT_MONTHDAY    = 0
	PAD_FMT_HMS         = 0
	PAD_FMT_CENTURY     = 0
	PAD_FMT_SHORTYEAR   = 0
	PAD_FMT_MONTH       = 0
	PAD_FMT_WEEKOFYEAR  = 0
	PAD_FMT_DAYOFMONTH  = 0
	PAD_FMT_SDAYOFMONTH = 1
	PAD_FMT_SHMS        = 1
	PAD_FMT_DAYOFYEAR   = 2
	PAD_FMT_YEAR        = 3
)

var fmt_padding = [4][4]string{
	/* DEFAULT,	LESS,	SPACE,	ZERO */
	{"%02d", "%d", "%2d", "%02d"},
	{"%2d", "%d", "%2d", "%02d"},
	{"%03d", "%d", "%3d", "%03d"},
	{"%04d", "%d", "%4d", "%04d"},
}

// YEAR_2000_NAME is the environment variable that asks strftime to warn
// about formats that print years with two digits.
const YEAR_2000_NAME = "CHECK_STRFTIME_FORMATS_FOR_TWO_DIGIT_YEARS"

// strftime_l formats t as format says into s, whose length is maxsize
// (strftime_l of the current locale). It returns the number of bytes before the
// terminating null it writes, or 0 when they do not fit.
func strftime_l(ts *ThreadState, s []byte, format string, t *tm) int {
	var p int
	var warn int

	tzset(ts)
	warn = IN_NONE
	p = _fmt(ts, format, t, s, 0, len(s), &warn)
	if _, ok := getenv(ts.interp.config.Environ, YEAR_2000_NAME); warn != IN_NONE && ok {
		msg := "\n"
		msg += fmt.Sprintf("strftime format \"%s\" ", format)
		msg += "yields only two digits of years in "
		if warn == IN_SOME {
			msg += "some locales"
		} else if warn == IN_THIS {
			msg += "the current locale"
		} else {
			msg += "all locales"
		}
		msg += "\n"
		// orochi: C's stderr is the run's (see pylifecycle.go).
		if rt := ts.interp.config.runtime; rt != nil {
			putsNoraise(rt.stderr, msg)
		} else {
			os.Stderr.WriteString(msg)
		}
	}
	if p == len(s) {
		return 0
	}
	s[p] = 0
	return p
}

// _fmt formats t as format says into s[pt:ptlim] and returns where it
// stopped. orochi: C's pointers pt and ptlim are indexes into s.
func _fmt(ts *ThreadState, format string, t *tm, s []byte, pt, ptlim int, warnp *int) int {
	var Ealternative, Oalternative, PadIndex int
	tptr := libc_current_locale(ts).time

	for f := 0; tz_at(format, f) != 0; f++ {
		if format[f] == '%' {
			Ealternative = 0
			Oalternative = 0
			PadIndex = PAD_DEFAULT
		label:
			f++
			switch tz_at(format, f) {
			case 0:
				f--
			case 'A':
				if t.tm_wday < 0 || t.tm_wday >= DAYSPERWEEK {
					pt = _add("?", s, pt, ptlim)
				} else {
					pt = _add(tptr.weekday[t.tm_wday], s, pt, ptlim)
				}
				continue
			case 'a':
				if t.tm_wday < 0 || t.tm_wday >= DAYSPERWEEK {
					pt = _add("?", s, pt, ptlim)
				} else {
					pt = _add(tptr.wday[t.tm_wday], s, pt, ptlim)
				}
				continue
			case 'B':
				if t.tm_mon < 0 || t.tm_mon >= MONSPERYEAR {
					pt = _add("?", s, pt, ptlim)
				} else if Oalternative != 0 {
					pt = _add(tptr.alt_month[t.tm_mon], s, pt, ptlim)
				} else {
					pt = _add(tptr.month[t.tm_mon], s, pt, ptlim)
				}
				continue
			case 'b', 'h':
				if t.tm_mon < 0 || t.tm_mon >= MONSPERYEAR {
					pt = _add("?", s, pt, ptlim)
				} else {
					pt = _add(tptr.mon[t.tm_mon], s, pt, ptlim)
				}
				continue
			case 'C':
				/*
				** %C used to do a...
				**	_fmt("%a %b %e %X %Y", t);
				** ...whereas now POSIX 1003.2 calls for
				** something completely different.
				** (ado, 1993-05-24)
				 */
				pt = _yconv(int32(t.tm_year), TM_YEAR_BASE, true, false,
					s, pt, ptlim)
				continue
			case 'c':
				{
					warn2 := IN_SOME

					pt = _fmt(ts, tptr.c_fmt, t, s, pt, ptlim, &warn2)
					if warn2 == IN_ALL {
						warn2 = IN_THIS
					}
					if warn2 > *warnp {
						*warnp = warn2
					}
				}
				continue
			case 'D':
				pt = _fmt(ts, "%m/%d/%y", t, s, pt, ptlim, warnp)
				continue
			case 'd':
				pt = _conv(int32(t.tm_mday),
					fmt_padding[PAD_FMT_DAYOFMONTH][PadIndex],
					s, pt, ptlim)
				continue
			case 'E':
				if Ealternative != 0 || Oalternative != 0 {
					break
				}
				Ealternative++
				goto label
			case 'O':
				/*
				** C99 locale modifiers.
				** The sequences
				**	%Ec %EC %Ex %EX %Ey %EY
				**	%Od %oe %OH %OI %Om %OM
				**	%OS %Ou %OU %OV %Ow %OW %Oy
				** are supposed to provide alternate
				** representations.
				**
				** FreeBSD extension
				**      %OB
				 */
				if Ealternative != 0 || Oalternative != 0 {
					break
				}
				Oalternative++
				goto label
			case 'e':
				pt = _conv(int32(t.tm_mday),
					fmt_padding[PAD_FMT_SDAYOFMONTH][PadIndex],
					s, pt, ptlim)
				continue
			case 'F':
				pt = _fmt(ts, "%Y-%m-%d", t, s, pt, ptlim, warnp)
				continue
			case 'H':
				pt = _conv(int32(t.tm_hour), fmt_padding[PAD_FMT_HMS][PadIndex],
					s, pt, ptlim)
				continue
			case 'I':
				h := int32(t.tm_hour) % 12
				if h == 0 {
					h = 12
				}
				pt = _conv(h,
					fmt_padding[PAD_FMT_HMS][PadIndex],
					s, pt, ptlim)
				continue
			case 'j':
				pt = _conv(int32(t.tm_yday)+1,
					fmt_padding[PAD_FMT_DAYOFYEAR][PadIndex],
					s, pt, ptlim)
				continue
			case 'k':
				/*
				** This used to be...
				**	_conv(t->tm_hour % 12 ?
				**		t->tm_hour % 12 : 12, 2, ' ');
				** ...and has been changed to the below to
				** match SunOS 4.1.1 and Arnold Robbins'
				** strftime version 3.0. That is, "%k" and
				** "%l" have been swapped.
				** (ado, 1993-05-24)
				 */
				pt = _conv(int32(t.tm_hour),
					fmt_padding[PAD_FMT_SHMS][PadIndex],
					s, pt, ptlim)
				continue
			case 'l':
				/*
				** This used to be...
				**	_conv(t->tm_hour, 2, ' ');
				** ...and has been changed to the below to
				** match SunOS 4.1.1 and Arnold Robbin's
				** strftime version 3.0. That is, "%k" and
				** "%l" have been swapped.
				** (ado, 1993-05-24)
				 */
				h := int32(t.tm_hour) % 12
				if h == 0 {
					h = 12
				}
				pt = _conv(h,
					fmt_padding[PAD_FMT_SHMS][PadIndex],
					s, pt, ptlim)
				continue
			case 'M':
				pt = _conv(int32(t.tm_min), fmt_padding[PAD_FMT_HMS][PadIndex],
					s, pt, ptlim)
				continue
			case 'm':
				pt = _conv(int32(t.tm_mon)+1,
					fmt_padding[PAD_FMT_MONTH][PadIndex],
					s, pt, ptlim)
				continue
			case 'n':
				pt = _add("\n", s, pt, ptlim)
				continue
			case 'p':
				if t.tm_hour >= HOURSPERDAY/2 {
					pt = _add(tptr.pm, s, pt, ptlim)
				} else {
					pt = _add(tptr.am, s, pt, ptlim)
				}
				continue
			case 'R':
				pt = _fmt(ts, "%H:%M", t, s, pt, ptlim, warnp)
				continue
			case 'r':
				pt = _fmt(ts, tptr.ampm_fmt, t, s, pt, ptlim,
					warnp)
				continue
			case 'S':
				pt = _conv(int32(t.tm_sec), fmt_padding[PAD_FMT_HMS][PadIndex],
					s, pt, ptlim)
				continue
			case 's':
				{
					var tm tm
					var mkt time_t

					tm = *t
					mkt = mktime(ts, &tm)
					pt = _add(fmt.Sprintf("%d", mkt), s, pt, ptlim)
				}
				continue
			case 'T':
				pt = _fmt(ts, "%H:%M:%S", t, s, pt, ptlim, warnp)
				continue
			case 't':
				pt = _add("\t", s, pt, ptlim)
				continue
			case 'U':
				pt = _conv((int32(t.tm_yday)+DAYSPERWEEK-
					int32(t.tm_wday))/DAYSPERWEEK,
					fmt_padding[PAD_FMT_WEEKOFYEAR][PadIndex],
					s, pt, ptlim)
				continue
			case 'u':
				/*
				** From Arnold Robbins' strftime version 3.0:
				** "ISO 8601: Weekday as a decimal number
				** [1 (Monday) - 7]"
				** (ado, 1993-05-24)
				 */
				wday := int32(t.tm_wday)
				if wday == 0 {
					wday = DAYSPERWEEK
				}
				pt = _conv(wday, "%d", s, pt, ptlim)
				continue
			case 'V', /* ISO 8601 week number */
				'G', /* ISO 8601 year (four digits) */
				'g': /* ISO 8601 year (two digits) */
				/*
				** From Arnold Robbins' strftime version 3.0: "the week number of the
				** year (the first Monday as the first day of week 1) as a decimal number
				** (01-53)."
				** (ado, 1993-05-24)
				**
				** From "http://www.ft.uni-erlangen.de/~mskuhn/iso-time.html" by Markus Kuhn:
				** "Week 01 of a year is per definition the first week which has the
				** Thursday in this year, which is equivalent to the week which contains
				** the fourth day of January. In other words, the first week of a new year
				** is the week which has the majority of its days in the new year. Week 01
				** might also contain days from the previous year and the week before week
				** 01 of a year is the last week (52 or 53) of the previous year even if
				** it contains days from the new year. A week starts with Monday (day 1)
				** and ends with Sunday (day 7). For example, the first week of the year
				** 1997 lasts from 1996-12-30 to 1997-01-05..."
				** (ado, 1996-01-02)
				 */
				{
					var year int32
					var base int32
					var yday int32
					var wday int32
					var w int32

					year = int32(t.tm_year)
					base = TM_YEAR_BASE
					yday = int32(t.tm_yday)
					wday = int32(t.tm_wday)
					for {
						var len int32
						var bot int32
						var top int32

						if isleap_sum(year, base) {
							len = DAYSPERLYEAR
						} else {
							len = DAYSPERNYEAR
						}
						/*
						** What yday (-3 ... 3) does
						** the ISO year begin on?
						 */
						bot = ((yday + 11 - wday) %
							DAYSPERWEEK) - 3
						/*
						** What yday does the NEXT
						** ISO year begin on?
						 */
						top = bot -
							(len % DAYSPERWEEK)
						if top < -3 {
							top += DAYSPERWEEK
						}
						top += len
						if yday >= top {
							base++
							w = 1
							break
						}
						if yday >= bot {
							w = 1 + ((yday - bot) /
								DAYSPERWEEK)
							break
						}
						base--
						if isleap_sum(year, base) {
							yday += DAYSPERLYEAR
						} else {
							yday += DAYSPERNYEAR
						}
					}
					if format[f] == 'V' {
						pt = _conv(w, fmt_padding[PAD_FMT_WEEKOFYEAR][PadIndex],
							s, pt, ptlim)
					} else if format[f] == 'g' {
						*warnp = IN_ALL
						pt = _yconv(year, base, false, true,
							s, pt, ptlim)
					} else {
						pt = _yconv(year, base, true, true,
							s, pt, ptlim)
					}
				}
				continue
			case 'v':
				/*
				** From Arnold Robbins' strftime version 3.0:
				** "date as dd-bbb-YYYY"
				** (ado, 1993-05-24)
				 */
				pt = _fmt(ts, "%e-%b-%Y", t, s, pt, ptlim, warnp)
				continue
			case 'W':
				wday := int32(t.tm_wday)
				if wday != 0 {
					wday--
				} else {
					wday = DAYSPERWEEK - 1
				}
				pt = _conv((int32(t.tm_yday)+DAYSPERWEEK-wday)/DAYSPERWEEK,
					fmt_padding[PAD_FMT_WEEKOFYEAR][PadIndex],
					s, pt, ptlim)
				continue
			case 'w':
				pt = _conv(int32(t.tm_wday), "%d", s, pt, ptlim)
				continue
			case 'X':
				pt = _fmt(ts, tptr.X_fmt, t, s, pt, ptlim, warnp)
				continue
			case 'x':
				{
					warn2 := IN_SOME

					pt = _fmt(ts, tptr.x_fmt, t, s, pt, ptlim, &warn2)
					if warn2 == IN_ALL {
						warn2 = IN_THIS
					}
					if warn2 > *warnp {
						*warnp = warn2
					}
				}
				continue
			case 'y':
				*warnp = IN_ALL
				pt = _yconv(int32(t.tm_year), TM_YEAR_BASE, false, true,
					s, pt, ptlim)
				continue
			case 'Y':
				pt = _yconv(int32(t.tm_year), TM_YEAR_BASE, true, true,
					s, pt, ptlim)
				continue
			case 'Z':
				if t.tm_zone != tm_zone_NULL {
					pt = _add(t.tm_zone, s, pt, ptlim)
				} else if t.tm_isdst >= 0 {
					lt := get_libc_time(ts)
					lt.lcl_rwlock.Lock()
					name := lt.get_tzname(btoi(t.tm_isdst != 0))
					lt.lcl_rwlock.Unlock()
					pt = _add(name, s, pt, ptlim)
				}
				/*
				** C99 says that %Z must be replaced by the
				** empty string if the time zone is not
				** determinable.
				 */
				continue
			case 'z':
				{
					var diff int64
					var sign string

					if t.tm_isdst < 0 {
						continue
					}
					if TM_GMTOFF {
						diff = t.tm_gmtoff
					} else {
						/*
						** C99 says that the UTC offset must
						** be computed by looking only at
						** tm_isdst. This requirement is
						** incorrect, since it means the code
						** must rely on magic (in this case
						** altzone and timezone), and the
						** magic might not have the correct
						** offset. Doing things correctly is
						** tricky and requires disobeying C99;
						** see GNU C strftime for details.
						** For now, punt and conform to the
						** standard, even though it's incorrect.
						**
						** C99 says that %z must be replaced by the
						** empty string if the time zone is not
						** determinable, so output nothing if the
						** appropriate variables are not available.
						 */
						lt := get_libc_time(ts)
						lt.lcl_rwlock.Lock()
						if t.tm_isdst == 0 {
							diff = -lt.timezone
						} else {
							diff = -lt.altzone
						}
						lt.lcl_rwlock.Unlock()
					}
					if diff < 0 {
						sign = "-"
						diff = -diff
					} else {
						sign = "+"
					}
					pt = _add(sign, s, pt, ptlim)
					diff /= SECSPERMIN
					diff = (diff/MINSPERHOUR)*100 +
						(diff % MINSPERHOUR)
					pt = _conv(int32(diff),
						fmt_padding[PAD_FMT_YEAR][PadIndex],
						s, pt, ptlim)
				}
				continue
			case '+':
				pt = _fmt(ts, tptr.date_fmt, t, s, pt, ptlim,
					warnp)
				continue
			case '-':
				if PadIndex != PAD_DEFAULT {
					break
				}
				PadIndex = PAD_LESS
				goto label
			case '_':
				if PadIndex != PAD_DEFAULT {
					break
				}
				PadIndex = PAD_SPACE
				goto label
			case '0':
				if PadIndex != PAD_DEFAULT {
					break
				}
				PadIndex = PAD_ZERO
				goto label
			case '%':
				/*
				** X311J/88-090 (4.12.3.5): if conversion char is
				** undefined, behavior is undefined. Print out the
				** character itself as printf(3) also does.
				 */
			default:
			}
		}
		if pt == ptlim {
			break
		}
		s[pt] = format[f]
		pt++
	}
	return pt
}

// _conv adds the int n, formatted as the printf format says, to s[pt:ptlim].
func _conv(n int32, format string, s []byte, pt, ptlim int) int {
	return _add(fmt.Sprintf(format, n), s, pt, ptlim)
}

// _add adds the C string str to s[pt:ptlim] and returns where it stopped.
func _add(str string, s []byte, pt, ptlim int) int {
	for i := 0; pt < ptlim; i++ {
		s[pt] = tz_at(str, i)
		if s[pt] == 0 {
			break
		}
		pt++
	}
	return pt
}

/*
** POSIX and the C Standard are unclear or inconsistent about
** what %C and %y do if the year is negative or exceeds 9999.
** Use the convention that %C concatenated with %y yields the
** same output as %Y, and that %Y contains at least 4 bytes,
** with more only if necessary.
 */

func _yconv(a, b int32, convert_top, convert_yy bool, s []byte, pt, ptlim int) int {
	var lead int32
	var trail int32

	const DIVISOR = 100
	trail = a%DIVISOR + b%DIVISOR
	lead = a/DIVISOR + b/DIVISOR + trail/DIVISOR
	trail %= DIVISOR
	if trail < 0 && lead > 0 {
		trail += DIVISOR
		lead--
	} else if lead < 0 && trail > 0 {
		trail -= DIVISOR
		lead++
	}
	if convert_top {
		if lead == 0 && trail < 0 {
			pt = _add("-0", s, pt, ptlim)
		} else {
			pt = _conv(lead, "%02d", s, pt, ptlim)
		}
	}
	if convert_yy {
		if trail < 0 {
			trail = -trail
		}
		pt = _conv(trail, "%02d", s, pt, ptlim)
	}
	return pt
}

/*
** Since everything in isleap is modulo 400 (or a factor of 400), we know that
**	isleap(y) == isleap(y % 400)
** and so
**	isleap(a + b) == isleap((a + b) % 400)
** or
**	isleap(a + b) == isleap(a % 400 + b % 400)
** This is true even if % means modulo rather than Fortran remainder
** (which is allowed by C89 but not C99).
** We use this to avoid addition overflow problems.
 */

func isleap_sum(a, b int32) bool {
	return isleap(int64(a%400+b%400)) != 0
}

// The notice of wcsftime.c (locale/FreeBSD of Apple's Libc):
/*
 * Copyright (c) 2002 Tim J. Robbins
 * All rights reserved.
 *
 * Redistribution and use in source and binary forms, with or without
 * modification, are permitted provided that the following conditions
 * are met:
 * 1. Redistributions of source code must retain the above copyright
 *    notice, this list of conditions and the following disclaimer.
 * 2. Redistributions in binary form must reproduce the above copyright
 *    notice, this list of conditions and the following disclaimer in the
 *    documentation and/or other materials provided with the distribution.
 *
 * THIS SOFTWARE IS PROVIDED BY THE AUTHOR AND CONTRIBUTORS ``AS IS'' AND
 * ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
 * IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
 * ARE DISCLAIMED.  IN NO EVENT SHALL THE AUTHOR OR CONTRIBUTORS BE LIABLE
 * FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
 * DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS
 * OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION)
 * HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT
 * LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY
 * OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF
 * SUCH DAMAGE.
 */

// wcsftime formats timeptr as the wide characters of format say into wcs,
// whose length is maxsize, as Apple's wcsftime_l does in the current
// locale: format goes through wcsrtombs to strftime_l, whose output comes
// back through mbsrtowcs. It returns the number of wide characters before
// the terminating null, or 0 on failure.
func wcsftime(ts *ThreadState, wcs []rune, format []rune, timeptr *tm) int {
	ctype := libc_current_ctype(ts)
	maxsize := len(wcs)

	/*
	 * Convert the supplied format string to a multibyte representation
	 * for strftime(), which only handles single-byte characters.
	 */
	var sformat []byte
	for _, wc := range format {
		var ok bool
		if sformat, ok = libc_wcrtomb(ts, ctype, sformat, wc); !ok {
			return 0
		}
	}

	/*
	 * Allocate memory for longest multibyte sequence that will fit
	 * into the caller's buffer and call strftime() to fill it.
	 * Then, copy and convert the result back into wide characters in
	 * the caller's buffer.
	 */
	if math.MaxInt/libc_utf8_max_len <= maxsize {
		/* maxsize is prepostorously large - avoid int. overflow. */
		ts.errno = time_EINVAL
		return 0
	}
	// orochi: the size that time.strftime starts with fits on the stack.
	var dstbuf [1024]byte
	dst := dstbuf[:]
	if maxsize > len(dst) {
		dst = make([]byte, maxsize)
	}
	size := strftime_l(ts, dst[:maxsize], string(sformat), timeptr)
	if size == 0 {
		return 0
	}
	out := string(dst[:size+1]) // with the terminating null
	dstp := 0                   // orochi: -1 is NULL.
	n := 0
	for n < maxsize {
		var wc rune
		r := libc_mbrtowc(ts, ctype, &wc, out[dstp:])
		if r == 0 {
			wcs[n] = 0
			dstp = -1
			break
		}
		if r < 0 {
			return 0
		}
		wcs[n] = wc
		n++
		dstp += r
	}
	if dstp != -1 {
		return 0
	}
	return n
}
