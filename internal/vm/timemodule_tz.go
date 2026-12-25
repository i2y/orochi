//go:build darwin || linux

// The local time of the C library that Modules/timemodule.c and
// Python/pytime.c of CPython 3.15.3 call on darwin and linux: localtime_r,
// mktime, tzset and the globals tzname, timezone, altzone and daylight. It
// is a translation of localtime.c as Apple's Libc has it
// (stdtime/FreeBSD/localtime.c: the tz code of 2009 of FreeBSD's
// contrib/tzcode/stdtime, with Apple's changes), and tzfile.h and private.h
// for the constants it uses.
//
// orochi: the departures:
//   - The C library keeps one state per process, which tzset reads from the
//     process's environment. orochi keeps one per interpreter
//     (libc_time_states), whose TZ is the interpreter's environment
//     (PyConfig.Environ, which os.environ and os.putenv change), so that
//     interpreters in one process do not share a time zone.
//   - Where Apple's changes to tzcode are not public, the translation does
//     what CPython shows on macOS 26: settzname walks the transitions from
//     the last one back (Apple's PR-3765457) and, at the first transition,
//     sets the offset that no transition of the walk set; abbreviations are
//     scrubbed but cut only past 255 bytes (TZ_ABBR_MAX_LEN); timesub keeps
//     the year in 64 bits and fails with EOVERFLOW when tm_year cannot hold
//     it; time1 tries the other offsets for tm_isdst -1 as tzcode's PCTS
//     code does; time2sub takes a positive tm_isdst for 0 in a zone of one
//     type (Apple's unix03 rule).
//   - After TZ="", whose fast path leaves goback and goahead as the zone
//     before set them, C's localsub reads ats[-1], the memory before the
//     transitions: tzstate.ats_at gives what it reads on darwin.
//   - NOTIFY_TZ (Apple's notify(3) message that the system's time zone
//     changed, which makes the C library read /etc/localtime again when TZ
//     is unset) is not received: /etc/localtime is read once, as tzcode
//     without NOTIFY_TZ reads it.
//   - tm_zone and tzname point into the state's abbreviations in C, so that
//     loading another zone changes the text of earlier results; tm_zone is
//     a copy here, and tzname holds indexes into the abbreviations
//     (tzname_ptr).
//   - On linux, CPython's C library is glibc, whose time zone code
//     (time/tzset.c, time/tzfile.c, time/mktime.c) is not tzcode: this
//     translation stands in for it there, with glibc's TZDIR. The results
//     agree for the times that the zone files describe; they differ in what
//     glibc does with times in a gap or an overlap given to mktime, with
//     tm_isdst values other than -1, 0 and 1, and in tzname, timezone and
//     daylight, which glibc takes from the zone's last rule.
//   - gmtsub, gmtime_r, timegm, timelocal, time2posix and posix2time, which
//     CPython does not call, are left out (_PyTime_gmtime is Go's UTC), and
//     so is the funcp argument of time2sub, time2 and time1, which is
//     always localsub here.

// The notice of localtime.c, private.h and tzfile.h (stdtime/FreeBSD of Apple's Libc):
// This file is in the public domain, so clarified as of 1996-06-05 by Arthur David Olson.

package vm

import (
	"math"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

/* tzfile.h */

/*
** In the current implementation, "tzset()" refuses to deal with files that
** exceed any of the limits below.
 */

const (
	/*
	** The TZ_MAX_TIMES value below is enough to handle a bit more than a
	** year's worth of solar time (corrected daily to the nearest second) or
	** 138 years of Pacific Presidential Election time
	** (where there are three time zone transitions every fourth year).
	 */
	TZ_MAX_TIMES = 1200

	TZ_MAX_TYPES = 256 /* Limited by what (unsigned char)'s can hold */

	TZ_MAX_CHARS = 50 /* Maximum number of abbreviation characters */
	/* (limited by what unsigned chars can hold) */

	TZ_MAX_LEAPS = 50 /* Maximum number of leap second corrections */
)

const (
	SECSPERMIN   = 60
	MINSPERHOUR  = 60
	HOURSPERDAY  = 24
	DAYSPERWEEK  = 7
	DAYSPERNYEAR = 365
	DAYSPERLYEAR = 366
	SECSPERHOUR  = SECSPERMIN * MINSPERHOUR
	SECSPERDAY   = SECSPERHOUR * HOURSPERDAY
	MONSPERYEAR  = 12

	TM_THURSDAY = 4

	TM_YEAR_BASE = 1900

	EPOCH_YEAR = 1970
	EPOCH_WDAY = TM_THURSDAY
)

// isleap is tzfile.h's isleap(y), 1 for a leap year and 0 for another.
func isleap(y int64) int {
	if y%4 == 0 && (y%100 != 0 || y%400 == 0) {
		return 1
	}
	return 0
}

/* private.h */

const (
	/*
	** The Gregorian year averages 365.2425 days, which is 31556952 seconds.
	 */
	AVGSECSPERYEAR     = 31556952
	YEARSPERREPEAT     = 400 /* years before a Gregorian repeat */
	SECSPERREPEAT      = YEARSPERREPEAT * AVGSECSPERYEAR
	SECSPERREPEAT_BITS = 34 /* ceil(log2(SECSPERREPEAT)) */
)

/* localtime.c */

/*
** SunOS 4.1.1 headers lack O_BINARY.
 */

const (
	/*
	** Someone might make incorrect use of a time zone abbreviation:
	**	1.	They might reference tzname[0] before calling tzset (explicitly
	**		or implicitly).
	**	2.	They might reference tzname[1] before calling tzset (explicitly
	**		or implicitly).
	**	3.	They might reference tzname[1] after setting to a time zone
	**		in which Daylight Saving Time is never observed.
	**	4.	They might reference tzname[0] after setting to a time zone
	**		in which Standard Time is never observed.
	**	5.	They might reference tm.TM_ZONE after calling offtime.
	** What's best to do in the above cases is open to debate;
	** for now, we just set things up so that in any of the five cases
	** WILDABBR is used. Another possibility: initialize tzname[0] to the
	** string "tzname[0] used before set", and similarly for the other cases.
	** And another: initialize tzname[0] to "ERA", with an explanation in the
	** manual page of what this "time zone abbreviation" means (doing this so
	** that tzname[0] has the "normal" length of three characters).
	 */
	WILDABBR = "   "

	TZ_ABBR_MAX_LEN = 255 // orochi: what macOS cuts abbreviations at.

	TZ_ABBR_CHAR_SET = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 :+-._"

	TZ_ABBR_ERR_CHAR = '_'

	GRANDPARENTED = "Local time zone must be set--see zic manual page"

	gmt = "UTC" // orochi: Apple's ("GMT" in tzcode).

	TZDEFAULT = "/etc/localtime"

	TZDEFRULES = "posixrules"

	/*
	** The DST rules to use if TZ has no rules and we can't load TZDEFRULES.
	** We default to US rules as of 1999-08-17.
	** POSIX 1003.1 section 8.1.1 says that the default DST rules are
	** implementation dependent; for historical reasons, US rules are a
	** common default.
	 */
	TZDEFRULESTRING = ",M4.1.0,M10.5.0"

	TZ_STRLEN_MAX = 255

	MY_TZNAME_MAX = 255 // TZNAME_MAX is not defined on macOS.
)

// tzstate_chars_size is the size of a state's chars: BIGGEST(BIGGEST(
// TZ_MAX_CHARS + 1, sizeof gmt), (2 * (MY_TZNAME_MAX + 1))).
const tzstate_chars_size = 2 * (MY_TZNAME_MAX + 1)

// ttinfo is a time type.
type ttinfo struct {
	tt_gmtoff  int64 /* UTC offset in seconds */
	tt_isdst   int   /* used to set tm_isdst */
	tt_abbrind int   /* abbreviation list index */
	tt_ttisstd int   /* TRUE if transition is std time */
	tt_ttisgmt int   /* TRUE if transition is UTC */
}

// lsinfo is a leap second information.
type lsinfo struct {
	ls_trans time_t /* transition time */
	ls_corr  int64  /* correction to apply */
}

// tzstate is localtime.c's struct state, a time zone (orochi: renamed,
// state being too common a name for the package).
type tzstate struct {
	leapcnt int
	timecnt int
	typecnt int
	charcnt int
	goback  bool
	goahead bool
	ats     [TZ_MAX_TIMES]time_t
	types   [TZ_MAX_TIMES]uint8
	ttis    [TZ_MAX_TYPES]ttinfo
	chars   [tzstate_chars_size]byte
	lsis    [TZ_MAX_LEAPS]lsinfo
}

// tzrule is localtime.c's struct rule, a rule of a POSIX TZ string
// (orochi: renamed, see tzstate).
type tzrule struct {
	r_type int   /* type of rule--see below */
	r_day  int   /* day number of rule */
	r_week int   /* week number of rule */
	r_mon  int   /* month number of rule */
	r_time int64 /* transition time of rule */
}

const (
	JULIAN_DAY            = 0 /* Jn - Julian day */
	DAY_OF_YEAR           = 1 /* n - day of year */
	MONTH_NTH_DAY_OF_WEEK = 2 /* Mm.n.d - month, week, day of week */
)

// tzname_ptr is a pointer of tzname: an index into the chars of the local
// state, or tzname_wildabbr for WILDABBR.
type tzname_ptr int

const tzname_wildabbr tzname_ptr = -1

// libc_time is the state of the C library's local time: the statics of
// localtime.c (lclmem, lcl_TZname, lcl_is_set, lcl_rwlock) and the globals
// tzname, timezone, altzone and daylight. orochi: one per interpreter (see
// the header).
type libc_time struct {
	lcl_rwlock sync.Mutex
	lcl_TZname string
	lcl_is_set int
	lclmem     *tzstate // orochi: nil before the first tzset
	lcl_shared bool     // lclmem is the state of tzwall_last, never written

	tzname   [2]tzname_ptr
	timezone int64
	altzone  int64
	daylight int
}

// libc_time_states holds the libc_time of each interpreter.
var libc_time_states = NewInterpSlot[libc_time]()

// get_libc_time returns the C library's local time state of the
// interpreter of ts, making it the first time: tzname is WILDABBR then,
// as C's static initialization makes it.
func get_libc_time(ts *ThreadState) *libc_time {
	if lt := libc_time_states.Get(ts); lt != nil {
		return lt
	}
	lt := &libc_time{tzname: [2]tzname_ptr{tzname_wildabbr, tzname_wildabbr}}
	libc_time_states.Set(ts, lt)
	return lt
}

// get_tzname returns tzname[i].
func (lt *libc_time) get_tzname(i int) string {
	if lt.tzname[i] == tzname_wildabbr {
		return WILDABBR
	}
	return tz_cstring(lt.lclmem.chars[:], int(lt.tzname[i]))
}

var mon_lengths = [2][MONSPERYEAR]int{
	{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31},
	{31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31},
}

var year_lengths = [2]int{
	DAYSPERNYEAR, DAYSPERLYEAR,
}

// detzcode decodes the big-endian 32-bit signed integer at codep.
func detzcode(codep []byte) int64 {
	var result int64
	if codep[0]&0x80 != 0 {
		result = ^int64(0)
	}
	for i := 0; i < 4; i++ {
		result = (result << 8) | int64(codep[i]&0xff)
	}
	return result
}

// detzcode64 decodes the big-endian 64-bit signed integer at codep.
func detzcode64(codep []byte) time_t {
	var result time_t
	if codep[0]&0x80 != 0 {
		result = ^time_t(0)
	}
	for i := 0; i < 8; i++ {
		result = result*256 + time_t(codep[i]&0xff)
	}
	return result
}

// settzname sets tzname, timezone, altzone and daylight from the local
// state, and scrubs its abbreviations.
//
// orochi: Apple's version (see the header).
func settzname(lt *libc_time) {
	sp := lt.lclmem
	var i, need int
	var types []uint8
	const (
		NEED_STD      = 1
		NEED_DST      = 2
		NEED_DAYLIGHT = 4
		NEED_ALL      = NEED_STD | NEED_DST | NEED_DAYLIGHT
	)

	lt.tzname[0] = tzname_wildabbr
	lt.tzname[1] = tzname_wildabbr
	lt.daylight = 0
	lt.timezone = 0
	lt.altzone = 0
	/*
	 * PR-3765457: The original settzname went sequentially through the ttis
	 * array, rather than correctly indexing via the types array, to get
	 * the real order of the timezone changes.  In addition, as a speed up,
	 * we start at the end of the changes, and work back, so that most of
	 * the time, we don't have to look through the entire array.
	 */
	if sp.timecnt == 0 && sp.typecnt == 1 {
		/*
		 * Unfortunately, there is an edge case when typecnt == 1 and
		 * timecnt == 0, which would cause the loop to never run.  So
		 * in that case, we fudge things up so that it is as if
		 * timecnt == 1.
		 */
		i = 0
		types = []uint8{0} /* we use the null as index */
	} else {
		/* the usual case */
		i = sp.timecnt - 1
		types = sp.types[:]
	}
	need = NEED_ALL
	for ; i >= 0 && need != 0; i-- {
		ttisp := &sp.ttis[types[i]]

		if ttisp.tt_isdst != 0 && need&NEED_DAYLIGHT != 0 {
			need &^= NEED_DAYLIGHT
			lt.daylight = 1
		}
		if ttisp.tt_isdst != 0 {
			if need&NEED_DST != 0 {
				need &^= NEED_DST
				lt.tzname[1] = tzname_ptr(ttisp.tt_abbrind)
				lt.altzone = -ttisp.tt_gmtoff
			}
		} else if need&NEED_STD != 0 {
			need &^= NEED_STD
			lt.tzname[0] = tzname_ptr(ttisp.tt_abbrind)
			lt.timezone = -ttisp.tt_gmtoff
		}
		if i == 0 {
			if need&NEED_STD != 0 {
				lt.timezone = -ttisp.tt_gmtoff
			}
			if need&NEED_DST != 0 {
				lt.altzone = -ttisp.tt_gmtoff
			}
		}
	}
	/*
	** Finally, scrub the abbreviations.
	** First, replace bogus characters.
	 */
	for i = 0; i < sp.charcnt; i++ {
		if sp.chars[i] != 0 && !containsByte(TZ_ABBR_CHAR_SET, sp.chars[i]) {
			sp.chars[i] = TZ_ABBR_ERR_CHAR
		}
	}
	/*
	** Second, truncate long abbreviations.
	 */
	for i = 0; i < sp.typecnt; i++ {
		ttisp := &sp.ttis[i]
		cp := ttisp.tt_abbrind

		if s := tz_cstring(sp.chars[:], cp); len(s) > TZ_ABBR_MAX_LEN && s != GRANDPARENTED {
			sp.chars[cp+TZ_ABBR_MAX_LEN] = 0
		}
	}
}

// containsByte reports whether s holds c (strchr(s, c) != NULL for a c
// that is not NUL).
func containsByte(s string, c byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return true
		}
	}
	return false
}

// differ_by_repeat reports whether t1 is one Gregorian repeat after t0.
func differ_by_repeat(t1, t0 time_t) bool {
	return t1-t0 == SECSPERREPEAT
}

// tzhead is the size of the header of a TZif file (struct tzhead): its
// fields tzh_ttisgmtcnt, tzh_ttisstdcnt, tzh_leapcnt, tzh_timecnt,
// tzh_typecnt and tzh_charcnt are at these offsets.
const (
	tzh_version    = 4
	tzh_ttisgmtcnt = 20
	tzh_ttisstdcnt = 24
	tzh_leapcnt    = 28
	tzh_timecnt    = 32
	tzh_typecnt    = 36
	tzh_charcnt    = 40
	sizeof_tzhead  = 44
)

// ats_at is C's sp->ats[i]. orochi: localsub reads ats[-1] when timecnt
// is 0 and goback or goahead are left over (see tzset_basic's fast path for
// TZ=""); in darwin's 64-bit struct state the 8 bytes before ats are the
// ints goback and goahead, little-endian, which is what C then reads.
func (sp *tzstate) ats_at(i int) time_t {
	if i < 0 {
		return time_t(btoi(sp.goback)) | time_t(btoi(sp.goahead))<<32
	}
	return sp.ats[i]
}

// tzload_bufsize is the size of tzload's buffer: 2 * sizeof(struct
// tzhead) + 2 * sizeof *sp + 4 * TZ_MAX_TIMES, with the sizes of 64-bit
// darwin's struct state.
const tzload_bufsize = 2*sizeof_tzhead + 2*(24+8*TZ_MAX_TIMES+TZ_MAX_TIMES+24*TZ_MAX_TYPES+
	tzstate_chars_size+16*TZ_MAX_LEAPS) + 4*TZ_MAX_TIMES

// tzload_space holds the large local variables of tzload.
type tzload_space struct {
	u  [tzload_bufsize]byte
	ts tzstate
}

// new_tzload_space returns a tzload_space in the heap. orochi: on the stack,
// it would make the goroutine's stack grow to several times the size of the
// space, as tzparse calls tzload again, and the stack keeps its size.
//
//go:noinline
func new_tzload_space() *tzload_space { return new(tzload_space) }

// tzload loads the zone file name (TZDEFAULT for NULL) into *sp, and, when
// doextend is set, the transitions of the POSIX TZ string at its end.
// It returns 0, or -1 on failure. orochi: sb is the sandbox of the
// interpreter whose TZ names the file, or nil (see tzload_open).
func tzload(sb *Sandbox, name cstring, sp *tzstate, doextend bool) int {
	var p int
	var i int
	var stored int
	var nread int
	space := new_tzload_space()
	u := space.u[:] // union { struct tzhead tzhead; char buf[...]; } u

	sp.goback = false
	sp.goahead = false
	if name.isNULL() {
		name = cstr(TZDEFAULT)
	}
	{
		var doaccess bool
		/*
		** Section 4.9.1 of the C standard says that
		** "FILENAME_MAX expands to an integral constant expression
		** that is the size needed for an array of char large enough
		** to hold the longest file name string that the implementation
		** guarantees can be opened."
		 */
		var fullname string
		s := name.s

		if len(s) > 0 && s[0] == ':' {
			s = s[1:]
		}
		doaccess = len(s) > 0 && s[0] == '/'
		if !doaccess {
			p := TZDIR
			if len(p)+len(s)+1 >= FILENAME_MAX+1 {
				return -1
			}
			fullname = p + "/" + s
			/*
			** Set doaccess if '.' (as in "../") shows up in name.
			 */
			if containsByte(s, '.') {
				doaccess = true
			}
			s = fullname
		}
		if sb == nil && doaccess && unix.Access(s, unix.R_OK) != nil {
			return -1
		}
		f, err := tzload_open(sb, s, doaccess)
		if err != nil {
			return -1
		}
		if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
			f.Close()
			return -1
		}
		nread, err = f.Read(u)
		if f.Close() != nil || err != nil || nread <= 0 {
			return -1
		}
	}
	for stored = 4; stored <= 8; stored *= 2 {
		var ttisstdcnt int
		var ttisgmtcnt int

		ttisstdcnt = int(detzcode(u[tzh_ttisstdcnt:]))
		ttisgmtcnt = int(detzcode(u[tzh_ttisgmtcnt:]))
		sp.leapcnt = int(detzcode(u[tzh_leapcnt:]))
		sp.timecnt = int(detzcode(u[tzh_timecnt:]))
		sp.typecnt = int(detzcode(u[tzh_typecnt:]))
		sp.charcnt = int(detzcode(u[tzh_charcnt:]))
		p = sizeof_tzhead
		if sp.leapcnt < 0 || sp.leapcnt > TZ_MAX_LEAPS ||
			sp.typecnt <= 0 || sp.typecnt > TZ_MAX_TYPES ||
			sp.timecnt < 0 || sp.timecnt > TZ_MAX_TIMES ||
			sp.charcnt < 0 || sp.charcnt > TZ_MAX_CHARS ||
			(ttisstdcnt != sp.typecnt && ttisstdcnt != 0) ||
			(ttisgmtcnt != sp.typecnt && ttisgmtcnt != 0) {
			return -1
		}
		if nread-p < sp.timecnt*stored+ /* ats */
			sp.timecnt+ /* types */
			sp.typecnt*6+ /* ttinfos */
			sp.charcnt+ /* chars */
			sp.leapcnt*(stored+4)+ /* lsinfos */
			ttisstdcnt+ /* ttisstds */
			ttisgmtcnt { /* ttisgmts */
			return -1
		}
		for i = 0; i < sp.timecnt; i++ {
			if stored == 4 {
				sp.ats[i] = detzcode(u[p:])
			} else {
				sp.ats[i] = detzcode64(u[p:])
			}
			p += stored
		}
		for i = 0; i < sp.timecnt; i++ {
			sp.types[i] = u[p]
			p++
			if int(sp.types[i]) >= sp.typecnt {
				return -1
			}
		}
		for i = 0; i < sp.typecnt; i++ {
			ttisp := &sp.ttis[i]
			ttisp.tt_gmtoff = detzcode(u[p:])
			p += 4
			ttisp.tt_isdst = int(u[p])
			p++
			if ttisp.tt_isdst != 0 && ttisp.tt_isdst != 1 {
				return -1
			}
			ttisp.tt_abbrind = int(u[p])
			p++
			if ttisp.tt_abbrind < 0 ||
				ttisp.tt_abbrind > sp.charcnt {
				return -1
			}
		}
		for i = 0; i < sp.charcnt; i++ {
			sp.chars[i] = u[p]
			p++
		}
		sp.chars[i] = 0 /* ensure '\0' at end */
		for i = 0; i < sp.leapcnt; i++ {
			lsisp := &sp.lsis[i]
			if stored == 4 {
				lsisp.ls_trans = detzcode(u[p:])
			} else {
				lsisp.ls_trans = detzcode64(u[p:])
			}
			p += stored
			lsisp.ls_corr = detzcode(u[p:])
			p += 4
		}
		for i = 0; i < sp.typecnt; i++ {
			ttisp := &sp.ttis[i]
			if ttisstdcnt == 0 {
				ttisp.tt_ttisstd = 0
			} else {
				ttisp.tt_ttisstd = int(u[p])
				p++
				if ttisp.tt_ttisstd != 1 && ttisp.tt_ttisstd != 0 {
					return -1
				}
			}
		}
		for i = 0; i < sp.typecnt; i++ {
			ttisp := &sp.ttis[i]
			if ttisgmtcnt == 0 {
				ttisp.tt_ttisgmt = 0
			} else {
				ttisp.tt_ttisgmt = int(u[p])
				p++
				if ttisp.tt_ttisgmt != 1 && ttisp.tt_ttisgmt != 0 {
					return -1
				}
			}
		}
		/*
		** Out-of-sort ats should mean we're running on a
		** signed time_t system but using a data file with
		** unsigned values (or vice versa).
		 */
		for i = 0; i < sp.timecnt-2; i++ {
			if sp.ats[i] > sp.ats[i+1] {
				i++
				/*
				** Ignore the end (easy).
				 */
				sp.timecnt = i
				break
			}
		}
		/*
		** If this is an old file, we're done.
		 */
		if u[tzh_version] == 0 {
			break
		}
		nread -= p
		copy(u, u[p:p+nread])
		/*
		** If this is a narrow integer time_t system, we're done.
		 */
		if stored >= 8 {
			break
		}
	}
	if doextend && nread > 2 &&
		u[0] == '\n' && u[nread-1] == '\n' &&
		sp.typecnt+2 <= TZ_MAX_TYPES {
		ts := &space.ts
		var result int

		u[nread-1] = 0
		result = tzparse(tz_cstring(u, 1), ts, false)
		if result == 0 && ts.typecnt == 2 &&
			sp.charcnt+ts.charcnt <= TZ_MAX_CHARS {
			for i = 0; i < 2; i++ {
				ts.ttis[i].tt_abbrind += sp.charcnt
			}
			for i = 0; i < ts.charcnt; i++ {
				sp.chars[sp.charcnt] = ts.chars[i]
				sp.charcnt++
			}
			i = 0
			for i < ts.timecnt &&
				ts.ats[i] <=
					sp.ats_at(sp.timecnt-1) {
				i++
			}
			for i < ts.timecnt &&
				sp.timecnt < TZ_MAX_TIMES {
				sp.ats[sp.timecnt] =
					ts.ats[i]
				sp.types[sp.timecnt] =
					uint8(sp.typecnt +
						int(ts.types[i]))
				sp.timecnt++
				i++
			}
			sp.ttis[sp.typecnt] = ts.ttis[0]
			sp.typecnt++
			sp.ttis[sp.typecnt] = ts.ttis[1]
			sp.typecnt++
		}
	}
	i = 2 * YEARSPERREPEAT
	sp.goahead = sp.timecnt > i
	sp.goback = sp.goahead
	sp.goback = sp.goback &&
		typesequiv(sp, int(sp.types[i]), int(sp.types[0])) &&
		differ_by_repeat(sp.ats[i], sp.ats[0])
	sp.goahead = sp.goahead &&
		typesequiv(sp, int(sp.types[sp.timecnt-1]),
			int(sp.types[sp.timecnt-1-i])) &&
		differ_by_repeat(sp.ats[sp.timecnt-1],
			sp.ats[sp.timecnt-1-i])
	return 0
}

// typesequiv reports whether the time types a and b of sp are the same.
func typesequiv(sp *tzstate, a, b int) bool {
	var result bool

	if sp == nil ||
		a < 0 || a >= sp.typecnt ||
		b < 0 || b >= sp.typecnt {
		result = false
	} else {
		ap := &sp.ttis[a]
		bp := &sp.ttis[b]
		result = ap.tt_gmtoff == bp.tt_gmtoff &&
			ap.tt_isdst == bp.tt_isdst &&
			ap.tt_ttisstd == bp.tt_ttisstd &&
			ap.tt_ttisgmt == bp.tt_ttisgmt &&
			tz_cstring(sp.chars[:], ap.tt_abbrind) == tz_cstring(sp.chars[:], bp.tt_abbrind)
	}
	return result
}

// tz_at returns strp[i], or the NUL that ends the C string strp past its
// end.
func tz_at(strp string, i int) byte {
	if i < len(strp) {
		return strp[i]
	}
	return 0
}

// is_digit reports whether c is an ASCII digit.
func is_digit(c byte) bool { return '0' <= c && c <= '9' }

/*
** Given a pointer into a time zone string, scan until a character that is
** not a valid character in a zone name is found. Return a pointer to that
** character.
**
** orochi: the pointers into the string are indexes.
 */
func getzname(strp string, i int) int {
	var c byte

	for {
		c = tz_at(strp, i)
		if c == 0 || is_digit(c) || c == ',' || c == '-' || c == '+' {
			break
		}
		i++
	}
	return i
}

/*
** Given a pointer into an extended time zone string, scan until the ending
** delimiter of the zone name is located. Return a pointer to the delimiter.
**
** As with getzname above, the legal character set is actually quite
** restricted, with other characters producing undefined results.
** We don't do any checking here; checking is done later in common-case code.
 */
func getqzname(strp string, i int, delim byte) int {
	var c byte

	for {
		c = tz_at(strp, i)
		if c == 0 || c == delim {
			break
		}
		i++
	}
	return i
}

/*
** Given a pointer into a time zone string, extract a number from that string.
** Check that the number is within a specified range; if it is not, return
** NULL.
** Otherwise, return a pointer to the first character not part of the number.
**
** orochi: -1 is NULL.
 */
func getnum(strp string, i int, nump *int, min, max int) int {
	var c byte
	var num int

	if i < 0 {
		return -1
	}
	c = tz_at(strp, i)
	if !is_digit(c) {
		return -1
	}
	num = 0
	for {
		num = num*10 + int(c-'0')
		if num > max {
			return -1 /* illegal value */
		}
		i++
		c = tz_at(strp, i)
		if !is_digit(c) {
			break
		}
	}
	if num < min {
		return -1 /* illegal value */
	}
	*nump = num
	return i
}

/*
** Given a pointer into a time zone string, extract a number of seconds,
** in hh[:mm[:ss]] form, from the string.
** If any error occurs, return NULL.
** Otherwise, return a pointer to the first character not part of the number
** of seconds.
 */
func getsecs(strp string, i int, secsp *int64) int {
	var num int

	/*
	** `HOURSPERDAY * DAYSPERWEEK - 1' allows quasi-Posix rules like
	** "M10.4.6/26", which does not conform to Posix,
	** but which specifies the equivalent of
	** ``02:00 on the first Sunday on or after 23 Oct''.
	 */
	i = getnum(strp, i, &num, 0, HOURSPERDAY*DAYSPERWEEK-1)
	if i < 0 {
		return -1
	}
	*secsp = int64(num) * SECSPERHOUR
	if tz_at(strp, i) == ':' {
		i++
		i = getnum(strp, i, &num, 0, MINSPERHOUR-1)
		if i < 0 {
			return -1
		}
		*secsp += int64(num) * SECSPERMIN
		if tz_at(strp, i) == ':' {
			i++
			/* `SECSPERMIN' allows for leap seconds. */
			i = getnum(strp, i, &num, 0, SECSPERMIN)
			if i < 0 {
				return -1
			}
			*secsp += int64(num)
		}
	}
	return i
}

/*
** Given a pointer into a time zone string, extract an offset, in
** [+-]hh[:mm[:ss]] form, from the string.
** If any error occurs, return NULL.
** Otherwise, return a pointer to the first character not part of the time.
 */
func getoffset(strp string, i int, offsetp *int64) int {
	neg := false

	if tz_at(strp, i) == '-' {
		neg = true
		i++
	} else if tz_at(strp, i) == '+' {
		i++
	}
	i = getsecs(strp, i, offsetp)
	if i < 0 {
		return -1 /* illegal time */
	}
	if neg {
		*offsetp = -*offsetp
	}
	return i
}

/*
** Given a pointer into a time zone string, extract a rule in the form
** date[/time]. See POSIX section 8 for the format of "date" and "time".
** If a valid rule is not found, return NULL.
** Otherwise, return a pointer to the first character not part of the rule.
 */
func getrule(strp string, i int, rulep *tzrule) int {
	if tz_at(strp, i) == 'J' {
		/*
		** Julian day.
		 */
		rulep.r_type = JULIAN_DAY
		i++
		i = getnum(strp, i, &rulep.r_day, 1, DAYSPERNYEAR)
	} else if tz_at(strp, i) == 'M' {
		/*
		** Month, week, day.
		 */
		rulep.r_type = MONTH_NTH_DAY_OF_WEEK
		i++
		i = getnum(strp, i, &rulep.r_mon, 1, MONSPERYEAR)
		if i < 0 {
			return -1
		}
		if tz_at(strp, i) != '.' {
			return -1
		}
		i++
		i = getnum(strp, i, &rulep.r_week, 1, 5)
		if i < 0 {
			return -1
		}
		if tz_at(strp, i) != '.' {
			return -1
		}
		i++
		i = getnum(strp, i, &rulep.r_day, 0, DAYSPERWEEK-1)
	} else if is_digit(tz_at(strp, i)) {
		/*
		** Day of year.
		 */
		rulep.r_type = DAY_OF_YEAR
		i = getnum(strp, i, &rulep.r_day, 0, DAYSPERLYEAR-1)
	} else {
		return -1 /* invalid format */
	}
	if i < 0 {
		return -1
	}
	if tz_at(strp, i) == '/' {
		/*
		** Time specified.
		 */
		i++
		i = getsecs(strp, i, &rulep.r_time)
	} else {
		rulep.r_time = 2 * SECSPERHOUR /* default = 2:00:00 */
	}
	return i
}

/*
** Given the Epoch-relative time of January 1, 00:00:00 UTC, in a year, the
** year, a rule, and the offset from UTC at the time that rule takes effect,
** calculate the Epoch-relative time that rule takes effect.
 */
func transtime(janfirst time_t, year int, rulep *tzrule, offset int64) time_t {
	var leapyear int
	var value time_t
	var i int
	var d, m1, yy0, yy1, yy2, dow int

	leapyear = isleap(int64(year))
	switch rulep.r_type {
	case JULIAN_DAY:
		/*
		** Jn - Julian day, 1 == January 1, 60 == March 1 even in leap
		** years.
		** In non-leap years, or if the day number is 59 or less, just
		** add SECSPERDAY times the day number-1 to the time of
		** January 1, midnight, to get the day.
		 */
		value = janfirst + time_t(rulep.r_day-1)*SECSPERDAY
		if leapyear != 0 && rulep.r_day >= 60 {
			value += SECSPERDAY
		}

	case DAY_OF_YEAR:
		/*
		** n - day of year.
		** Just add SECSPERDAY times the day number to the time of
		** January 1, midnight, to get the day.
		 */
		value = janfirst + time_t(rulep.r_day)*SECSPERDAY

	case MONTH_NTH_DAY_OF_WEEK:
		/*
		** Mm.n.d - nth "dth day" of month m.
		 */
		value = janfirst
		for i = 0; i < rulep.r_mon-1; i++ {
			value += time_t(mon_lengths[leapyear][i]) * SECSPERDAY
		}

		/*
		** Use Zeller's Congruence to get day-of-week of first day of
		** month.
		 */
		m1 = (rulep.r_mon+9)%12 + 1
		if rulep.r_mon <= 2 {
			yy0 = year - 1
		} else {
			yy0 = year
		}
		yy1 = yy0 / 100
		yy2 = yy0 % 100
		dow = ((26*m1-2)/10 +
			1 + yy2 + yy2/4 + yy1/4 - 2*yy1) % 7
		if dow < 0 {
			dow += DAYSPERWEEK
		}

		/*
		** "dow" is the day-of-week of the first day of the month. Get
		** the day-of-month (zero-origin) of the first "dow" day of the
		** month.
		 */
		d = rulep.r_day - dow
		if d < 0 {
			d += DAYSPERWEEK
		}
		for i = 1; i < rulep.r_week; i++ {
			if d+DAYSPERWEEK >=
				mon_lengths[leapyear][rulep.r_mon-1] {
				break
			}
			d += DAYSPERWEEK
		}

		/*
		** "d" is the day-of-month (zero-origin) of the day we want.
		 */
		value += time_t(d) * SECSPERDAY
	}

	/*
	** "value" is the Epoch-relative time of 00:00:00 UTC on the day in
	** question. To get the Epoch-relative time of the specified local
	** time on that day, add the transition time and the current offset
	** from UTC.
	 */
	return value + rulep.r_time + offset
}

/*
** Given a POSIX section 8-style TZ string, fill in the rule tables as
** appropriate.
 */
func tzparse(name string, sp *tzstate, lastditch bool) int {
	var stdname int
	var dstname int
	var stdlen int
	var dstlen int
	var stdoffset int64
	var dstoffset int64
	var load_result int
	i := 0 // orochi: name is name[i:].

	stdname = i
	if lastditch {
		stdlen = len(name) /* length of standard zone name */
		i += stdlen
		if stdlen >= tzstate_chars_size {
			stdlen = tzstate_chars_size - 1
		}
		stdoffset = 0
	} else {
		if tz_at(name, i) == '<' {
			i++
			stdname = i
			i = getqzname(name, i, '>')
			if tz_at(name, i) != '>' {
				return -1
			}
			stdlen = i - stdname
			i++
		} else {
			i = getzname(name, i)
			stdlen = i - stdname
		}
		if tz_at(name, i) == 0 {
			return -1
		}
		i = getoffset(name, i, &stdoffset)
		if i < 0 {
			return -1
		}
	}
	load_result = tzload(nil, cstr(TZDEFRULES), sp, false)
	if load_result != 0 {
		sp.leapcnt = 0 /* so, we're off a little */
	}
	if tz_at(name, i) != 0 {
		if tz_at(name, i) == '<' {
			i++
			dstname = i
			i = getqzname(name, i, '>')
			if tz_at(name, i) != '>' {
				return -1
			}
			dstlen = i - dstname
			i++
		} else {
			dstname = i
			i = getzname(name, i)
			dstlen = i - dstname /* length of DST zone name */
		}
		if c := tz_at(name, i); c != 0 && c != ',' && c != ';' {
			i = getoffset(name, i, &dstoffset)
			if i < 0 {
				return -1
			}
		} else {
			dstoffset = stdoffset - SECSPERHOUR
		}
		rules, ri := name, i // orochi: the rules are rules[ri:].
		if tz_at(name, i) == 0 && load_result != 0 {
			rules, ri = TZDEFRULESTRING, 0
		}
		if c := tz_at(rules, ri); c == ',' || c == ';' {
			var start tzrule
			var end tzrule
			var year int
			var janfirst time_t
			var starttime time_t
			var endtime time_t

			ri++
			if ri = getrule(rules, ri, &start); ri < 0 {
				return -1
			}
			if tz_at(rules, ri) != ',' {
				return -1
			}
			ri++
			if ri = getrule(rules, ri, &end); ri < 0 {
				return -1
			}
			if tz_at(rules, ri) != 0 {
				return -1
			}
			sp.typecnt = 2 /* standard time and DST */
			/*
			** Two transitions per year, from EPOCH_YEAR forward.
			 */
			sp.ttis[0].tt_gmtoff = -dstoffset
			sp.ttis[0].tt_isdst = 1
			sp.ttis[0].tt_abbrind = stdlen + 1
			sp.ttis[1].tt_gmtoff = -stdoffset
			sp.ttis[1].tt_isdst = 0
			sp.ttis[1].tt_abbrind = 0
			atp := 0
			typep := 0
			janfirst = 0
			sp.timecnt = 0
			for year = EPOCH_YEAR; sp.timecnt+2 <= TZ_MAX_TIMES; year++ {
				var newfirst time_t

				starttime = transtime(janfirst, year, &start,
					stdoffset)
				endtime = transtime(janfirst, year, &end,
					dstoffset)
				if starttime > endtime {
					sp.ats[atp] = endtime
					atp++
					sp.types[typep] = 1 /* DST ends */
					typep++
					sp.ats[atp] = starttime
					atp++
					sp.types[typep] = 0 /* DST begins */
					typep++
				} else {
					sp.ats[atp] = starttime
					atp++
					sp.types[typep] = 0 /* DST begins */
					typep++
					sp.ats[atp] = endtime
					atp++
					sp.types[typep] = 1 /* DST ends */
					typep++
				}
				sp.timecnt += 2
				newfirst = janfirst
				newfirst += time_t(year_lengths[isleap(int64(year))]) *
					SECSPERDAY
				if newfirst <= janfirst {
					break
				}
				janfirst = newfirst
			}
		} else {
			var theirstdoffset int64
			var theirdstoffset int64
			var theiroffset int64
			var isdst bool
			var i int
			var j int

			if tz_at(rules, ri) != 0 {
				return -1
			}
			/*
			** Initial values of theirstdoffset and theirdstoffset.
			 */
			theirstdoffset = 0
			for i = 0; i < sp.timecnt; i++ {
				j = int(sp.types[i])
				if sp.ttis[j].tt_isdst == 0 {
					theirstdoffset =
						-sp.ttis[j].tt_gmtoff
					break
				}
			}
			theirdstoffset = 0
			for i = 0; i < sp.timecnt; i++ {
				j = int(sp.types[i])
				if sp.ttis[j].tt_isdst != 0 {
					theirdstoffset =
						-sp.ttis[j].tt_gmtoff
					break
				}
			}
			/*
			** Initially we're assumed to be in standard time.
			 */
			isdst = false
			theiroffset = theirstdoffset
			/*
			** Now juggle transition times and types
			** tracking offsets as you do.
			 */
			for i = 0; i < sp.timecnt; i++ {
				j = int(sp.types[i])
				sp.types[i] = uint8(sp.ttis[j].tt_isdst)
				if sp.ttis[j].tt_ttisgmt != 0 {
					/* No adjustment to transition time */
				} else {
					/*
					** If summer time is in effect, and the
					** transition time was not specified as
					** standard time, add the summer time
					** offset to the transition time;
					** otherwise, add the standard time
					** offset to the transition time.
					 */
					/*
					** Transitions from DST to DDST
					** will effectively disappear since
					** POSIX provides for only one DST
					** offset.
					 */
					if isdst && sp.ttis[j].tt_ttisstd == 0 {
						sp.ats[i] += dstoffset -
							theirdstoffset
					} else {
						sp.ats[i] += stdoffset -
							theirstdoffset
					}
				}
				theiroffset = -sp.ttis[j].tt_gmtoff
				if sp.ttis[j].tt_isdst != 0 {
					theirdstoffset = theiroffset
				} else {
					theirstdoffset = theiroffset
				}
			}
			/*
			** Finally, fill in ttis.
			** ttisstd and ttisgmt need not be handled.
			 */
			sp.ttis[0].tt_gmtoff = -stdoffset
			sp.ttis[0].tt_isdst = 0
			sp.ttis[0].tt_abbrind = 0
			sp.ttis[1].tt_gmtoff = -dstoffset
			sp.ttis[1].tt_isdst = 1
			sp.ttis[1].tt_abbrind = stdlen + 1
			sp.typecnt = 2
		}
	} else {
		dstlen = 0
		sp.typecnt = 1 /* only standard time */
		sp.timecnt = 0
		sp.ttis[0].tt_gmtoff = -stdoffset
		sp.ttis[0].tt_isdst = 0
		sp.ttis[0].tt_abbrind = 0
	}
	sp.charcnt = stdlen + 1
	if dstlen != 0 {
		sp.charcnt += dstlen + 1
	}
	if sp.charcnt > tzstate_chars_size {
		return -1
	}
	cp := 0
	copy(sp.chars[cp:cp+stdlen], name[stdname:stdname+stdlen]) // strncpy(cp, stdname, stdlen)
	cp += stdlen
	sp.chars[cp] = 0
	cp++
	if dstlen != 0 {
		copy(sp.chars[cp:cp+dstlen], name[dstname:dstname+dstlen])
		sp.chars[cp+dstlen] = 0
	}
	return 0
}

// gmtload loads UTC into *sp.
func gmtload(sp *tzstate) {
	if tzload(nil, cstr(gmt), sp, true) != 0 {
		tzparse(gmt, sp, true)
	}
}

// tzload_open opens the zone file s for tzload. orochi: in a sandbox (sb
// not nil), a file that TZ names by a path of its own (doaccess: an
// absolute path, or one with a '.', which may climb out of TZDIR) must be
// in a Read entry, and is opened in the sandbox; the system's time zones
// (a name in TZDIR, /etc/localtime) are information the sandbox allows.
func tzload_open(sb *Sandbox, s string, doaccess bool) (*os.File, error) {
	if sb == nil || !doaccess {
		return open_regular(s)
	}
	fd, err := sb.Open(s, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), s), nil
}

// own_state returns lt.lclmem for a change. orochi: a shared state is copied
// first, as a change may leave a part of the last state.
func (lt *libc_time) own_state() *tzstate {
	if lt.lclmem == nil || lt.lcl_shared {
		own := new(tzstate)
		if lt.lclmem != nil {
			*own = *lt.lclmem
		}
		lt.lclmem, lt.lcl_shared = own, false
	}
	return lt.lclmem
}

// tzwall is the state that was loaded from the file /etc/localtime that info
// describes. Nothing changes it.
type tzwall struct {
	state *tzstate
	info  os.FileInfo
}

// tzwall_last is the tzwall that was loaded last. The interpreters share it
// for as long as the file is the same: each has the copy of 25 KB no more, nor
// reads the file.
var tzwall_last atomic.Pointer[tzwall]

// tzwall_state returns the state of /etc/localtime, or of GMT when there is
// no such file, for reading only.
func tzwall_state() *tzstate {
	info, err := os.Stat(TZDEFAULT)
	if last := tzwall_last.Load(); err == nil && last != nil && os.SameFile(info, last.info) &&
		info.Size() == last.info.Size() && info.ModTime().Equal(last.info.ModTime()) {
		return last.state
	}
	// settzname scrubs the abbreviations, before anything shares them.
	lt := &libc_time{lclmem: new(tzstate)}
	if tzload(nil, cstring{}, lt.lclmem, true) != 0 {
		gmtload(lt.lclmem)
	}
	settzname(lt)
	if err == nil {
		tzwall_last.Store(&tzwall{state: lt.lclmem, info: info})
	}
	return lt.lclmem
}

// tzsetwall_basic sets the local state from /etc/localtime, once.
func tzsetwall_basic(lt *libc_time) {
	if lt.lcl_is_set < 0 {
		return
	}
	lt.lcl_is_set = -1

	lt.lclmem, lt.lcl_shared = tzwall_state(), true
	settzname(lt)
}

// tzset_basic sets the local state from TZ, if TZ changed since it last
// did. orochi: TZ is the interpreter's (see the header).
func tzset_basic(ts *ThreadState, lt *libc_time) {
	name, ok := getenv(ts.interp.config.Environ, "TZ")
	if !ok {
		tzsetwall_basic(lt)
		return
	}
	// orochi: an environment value ends at its first NUL, as C's does.
	name = tz_cstring([]byte(name), 0)

	if lt.lcl_is_set > 0 && lt.lcl_TZname == name {
		return
	}
	lt.lcl_is_set = 0
	if len(name) < TZ_STRLEN_MAX+1 {
		lt.lcl_is_set = 1
	}
	if lt.lcl_is_set != 0 {
		lt.lcl_TZname = name
	}

	lclptr := lt.own_state()
	if name == "" {
		/*
		** User wants it fast rather than right.
		 */
		lclptr.leapcnt = 0 /* so, we're off a little */
		lclptr.timecnt = 0
		lclptr.typecnt = 0
		lclptr.ttis[0].tt_isdst = 0
		lclptr.ttis[0].tt_gmtoff = 0
		lclptr.ttis[0].tt_abbrind = 0
		copy(lclptr.chars[:], gmt+"\x00")
	} else if tzload(ts.interp.sandbox, cstr(name), lclptr, true) != 0 {
		if name[0] == ':' || tzparse(name, lclptr, false) != 0 {
			gmtload(lclptr)
		}
	}
	settzname(lt)
}

// tzset sets the local time zone from TZ (time.h's tzset).
func tzset(ts *ThreadState) {
	lt := get_libc_time(ts)
	lt.lcl_rwlock.Lock()
	defer lt.lcl_rwlock.Unlock()
	tzset_basic(ts, lt)
}

/*
** The easy way to behave "as if no library function calls" localtime
** is to not call it--so we drop its guts into "localsub", which can be
** freely called. (And no, the PANS doesn't require the above behavior--
** but it *is* desirable.)
**
** The unused offset argument is for the benefit of mktime variants.
 */
func localsub(ts *ThreadState, lt *libc_time, timep time_t, offset int64, tmp *tm) *tm {
	var sp *tzstate
	var ttisp *ttinfo
	var i int
	var result *tm
	t := timep

	sp = lt.lclmem
	if (sp.goback && t < sp.ats[0]) ||
		(sp.goahead && t > sp.ats_at(sp.timecnt-1)) {
		newt := t
		var seconds time_t
		var tcycles time_t
		var icycles int64

		if t < sp.ats[0] {
			seconds = sp.ats[0] - t
		} else {
			seconds = t - sp.ats_at(sp.timecnt-1)
		}
		seconds--
		tcycles = seconds / YEARSPERREPEAT / AVGSECSPERYEAR
		tcycles++
		icycles = tcycles
		seconds = icycles
		seconds *= YEARSPERREPEAT
		seconds *= AVGSECSPERYEAR
		if t < sp.ats[0] {
			newt += seconds
		} else {
			newt -= seconds
		}
		if newt < sp.ats[0] ||
			newt > sp.ats_at(sp.timecnt-1) {
			return nil /* "cannot happen" */
		}
		result = localsub(ts, lt, newt, offset, tmp)
		if result == tmp {
			var newy time_t

			newy = time_t(tmp.tm_year)
			if t < sp.ats[0] {
				newy -= icycles * YEARSPERREPEAT
			} else {
				newy += icycles * YEARSPERREPEAT
			}
			tmp.tm_year = int(int32(newy))
			if time_t(tmp.tm_year) != newy {
				return nil
			}
		}
		return result
	}
	if sp.timecnt == 0 || t < sp.ats[0] {
		i = 0
		for sp.ttis[i].tt_isdst != 0 {
			if i++; i >= sp.typecnt {
				i = 0
				break
			}
		}
	} else {
		lo := 1
		hi := sp.timecnt

		for lo < hi {
			mid := (lo + hi) >> 1

			if t < sp.ats[mid] {
				hi = mid
			} else {
				lo = mid + 1
			}
		}
		i = int(sp.types[lo-1])
	}
	ttisp = &sp.ttis[i]
	/*
	** To get (wrong) behavior that's compatible with System V Release 2.0
	** you'd replace the statement below with
	**	t += ttisp->tt_gmtoff;
	**	timesub(&t, 0L, sp, tmp);
	 */
	result = timesub(ts, t, ttisp.tt_gmtoff, sp, tmp)
	tmp.tm_isdst = ttisp.tt_isdst
	lt.tzname[tmp.tm_isdst] = tzname_ptr(ttisp.tt_abbrind)
	tmp.tm_zone = tz_cstring(sp.chars[:], ttisp.tt_abbrind)
	return result
}

// localtime_r converts *timep to the local time in *tmp, which it returns,
// or returns nil with ts.errno set (time.h's localtime_r).
func localtime_r(ts *ThreadState, timep *time_t, tmp *tm) *tm {
	lt := get_libc_time(ts)
	lt.lcl_rwlock.Lock()
	defer lt.lcl_rwlock.Unlock()
	tzset_basic(ts, lt)
	tmp = localsub(ts, lt, *timep, 0, tmp)
	return tmp
}

/*
** Return the number of leap years through the end of the given year
** where, to make the math easy, the answer for year zero is defined as zero.
 */
func leaps_thru_end_of(y int64) int64 {
	if y >= 0 {
		return y/4 - y/100 + y/400
	}
	return -(leaps_thru_end_of(-(y + 1)) + 1)
}

// timesub converts timep, offset seconds east of UTC, to *tmp.
//
// orochi: Apple's version keeps the year in 64 bits (y) and fails with
// EOVERFLOW when tm_year cannot hold it, so that the int overflow checks
// of tzcode's year arithmetic have nothing to check.
func timesub(ts *ThreadState, timep time_t, offset int64, sp *tzstate, tmp *tm) *tm {
	var lp *lsinfo
	var tdays time_t
	var idays int /* unsigned would be so 2003 */
	var rem int64
	var y int64
	var ip *[MONSPERYEAR]int
	var corr int64
	var hit int
	var i int

	corr = 0
	hit = 0
	i = sp.leapcnt
	for i--; i >= 0; i-- {
		lp = &sp.lsis[i]
		if timep >= lp.ls_trans {
			if timep == lp.ls_trans {
				if (i == 0 && lp.ls_corr > 0) ||
					(i > 0 && lp.ls_corr > sp.lsis[i-1].ls_corr) {
					hit = 1
				}
				if hit != 0 {
					for i > 0 &&
						sp.lsis[i].ls_trans ==
							sp.lsis[i-1].ls_trans+1 &&
						sp.lsis[i].ls_corr ==
							sp.lsis[i-1].ls_corr+1 {
						hit++
						i--
					}
				}
			}
			corr = lp.ls_corr
			break
		}
	}
	y = EPOCH_YEAR
	tdays = timep / SECSPERDAY
	rem = timep - tdays*SECSPERDAY
	for tdays < 0 || tdays >= time_t(year_lengths[isleap(y)]) {
		var newy int64
		var tdelta time_t
		var idelta int64
		var leapdays int64

		tdelta = tdays / DAYSPERLYEAR
		idelta = tdelta
		if idelta == 0 {
			if tdays < 0 {
				idelta = -1
			} else {
				idelta = 1
			}
		}
		newy = y + idelta
		leapdays = leaps_thru_end_of(newy-1) -
			leaps_thru_end_of(y-1)
		tdays -= (newy - y) * DAYSPERNYEAR
		tdays -= leapdays
		y = newy
	}
	{
		var seconds int64

		seconds = tdays * SECSPERDAY
		tdays = seconds / SECSPERDAY
		rem += seconds - tdays*SECSPERDAY
	}
	/*
	** Given the range, we can now fearlessly cast...
	 */
	idays = int(tdays)
	rem += offset - corr
	for rem < 0 {
		rem += SECSPERDAY
		idays--
	}
	for rem >= SECSPERDAY {
		rem -= SECSPERDAY
		idays++
	}
	for idays < 0 {
		y--
		idays += year_lengths[isleap(y)]
	}
	for idays >= year_lengths[isleap(y)] {
		idays -= year_lengths[isleap(y)]
		y++
	}
	if y-TM_YEAR_BASE < math.MinInt32 || y-TM_YEAR_BASE > math.MaxInt32 {
		ts.errno = int(unix.EOVERFLOW)
		return nil
	}
	tmp.tm_year = int(y - TM_YEAR_BASE)
	tmp.tm_yday = idays
	/*
	** The "extra" mods below avoid overflow problems.
	 */
	wday := EPOCH_WDAY +
		((y-EPOCH_YEAR)%DAYSPERWEEK)*
			(DAYSPERNYEAR%DAYSPERWEEK) +
		leaps_thru_end_of(y-1) -
		leaps_thru_end_of(EPOCH_YEAR-1) +
		int64(idays)
	wday %= DAYSPERWEEK
	if wday < 0 {
		wday += DAYSPERWEEK
	}
	tmp.tm_wday = int(wday)
	tmp.tm_hour = int(rem / SECSPERHOUR)
	rem %= SECSPERHOUR
	tmp.tm_min = int(rem / SECSPERMIN)
	/*
	** A positive leap second requires a special
	** representation. This uses "... ??:59:60" et seq.
	 */
	tmp.tm_sec = int(rem%SECSPERMIN) + hit
	ip = &mon_lengths[isleap(y)]
	for tmp.tm_mon = 0; idays >= ip[tmp.tm_mon]; tmp.tm_mon++ {
		idays -= ip[tmp.tm_mon]
	}
	tmp.tm_mday = idays + 1
	tmp.tm_isdst = 0
	tmp.tm_gmtoff = offset
	return tmp
}

/*
** Adapted from code provided by Robert Elz, who writes:
**	The "best" way to do mktime I think is based on an idea of Bob
**	Kridle's (so its said...) from a long time ago.
**	It does a binary search of the time_t space. Since time_t's are
**	just 32 bits, its a max of 32 iterations (even at 64 bits it
**	would still be very reasonable).
 */

const WRONG time_t = -1

/*
** Simplified normalize logic courtesy Paul Eggert.
**
** orochi: the fields of struct tm are C ints, whose arithmetic wraps here
** as C's does where the checks look for it.
 */

func increment_overflow(number *int, delta int) bool {
	number0 := int32(*number)
	n := number0 + int32(delta)
	*number = int(n)
	return (n < number0) != (delta < 0)
}

func long_increment_overflow(number *int64, delta int) bool {
	number0 := *number
	*number += int64(delta)
	return (*number < number0) != (delta < 0)
}

func normalize_overflow(tensptr *int, unitsptr *int, base int) bool {
	var tensdelta int32
	units := int32(*unitsptr)

	if units >= 0 {
		tensdelta = units / int32(base)
	} else {
		tensdelta = -1 - (-1-units)/int32(base)
	}
	*unitsptr = int(units - tensdelta*int32(base))
	return increment_overflow(tensptr, int(tensdelta))
}

func long_normalize_overflow(tensptr *int64, unitsptr *int, base int) bool {
	var tensdelta int32
	units := int32(*unitsptr)

	if units >= 0 {
		tensdelta = units / int32(base)
	} else {
		tensdelta = -1 - (-1-units)/int32(base)
	}
	*unitsptr = int(units - tensdelta*int32(base))
	return long_increment_overflow(tensptr, int(tensdelta))
}

func tmcomp(atmp, btmp *tm) int {
	var result int32

	if result = int32(atmp.tm_year) - int32(btmp.tm_year); result == 0 {
		if result = int32(atmp.tm_mon) - int32(btmp.tm_mon); result == 0 {
			if result = int32(atmp.tm_mday) - int32(btmp.tm_mday); result == 0 {
				if result = int32(atmp.tm_hour) - int32(btmp.tm_hour); result == 0 {
					if result = int32(atmp.tm_min) - int32(btmp.tm_min); result == 0 {
						result = int32(atmp.tm_sec) - int32(btmp.tm_sec)
					}
				}
			}
		}
	}
	return int(result)
}

// has_dst reports whether the zone has a type of daylight saving time.
func (sp *tzstate) has_dst() bool {
	for i := range sp.typecnt {
		if sp.ttis[i].tt_isdst != 0 {
			return true
		}
	}
	return false
}

func time2sub(ts *ThreadState, lt *libc_time, tmp *tm, offset int64, okayp *bool, do_norm_secs bool) time_t {
	var sp *tzstate
	var dir int
	var i, j int
	var saved_seconds int
	var li int64
	var lo time_t
	var hi time_t
	var y int64
	var newt time_t
	var t time_t
	var yourtm, mytm tm

	*okayp = false
	yourtm = *tmp
	if do_norm_secs {
		if normalize_overflow(&yourtm.tm_min, &yourtm.tm_sec,
			SECSPERMIN) {
			return WRONG
		}
	}
	if normalize_overflow(&yourtm.tm_hour, &yourtm.tm_min, MINSPERHOUR) {
		return WRONG
	}
	if normalize_overflow(&yourtm.tm_mday, &yourtm.tm_hour, HOURSPERDAY) {
		return WRONG
	}
	y = int64(yourtm.tm_year)
	if long_normalize_overflow(&y, &yourtm.tm_mon, MONSPERYEAR) {
		return WRONG
	}
	/*
	** Turn y into an actual year number for now.
	** It is converted back to an offset from TM_YEAR_BASE in tmcomp.
	 */
	if long_increment_overflow(&y, TM_YEAR_BASE) {
		return WRONG
	}
	for int32(yourtm.tm_mday) <= 0 {
		if long_increment_overflow(&y, -1) {
			return WRONG
		}
		li = y
		if 1 < yourtm.tm_mon {
			li++
		}
		yourtm.tm_mday = int(int32(yourtm.tm_mday) + int32(year_lengths[isleap(li)]))
	}
	for int32(yourtm.tm_mday) > DAYSPERLYEAR {
		li = y
		if 1 < yourtm.tm_mon {
			li++
		}
		yourtm.tm_mday -= year_lengths[isleap(li)]
		if long_increment_overflow(&y, 1) {
			return WRONG
		}
	}
	for {
		i = mon_lengths[isleap(y)][yourtm.tm_mon]
		if yourtm.tm_mday <= i {
			break
		}
		yourtm.tm_mday -= i
		if yourtm.tm_mon++; yourtm.tm_mon >= MONSPERYEAR {
			yourtm.tm_mon = 0
			if long_increment_overflow(&y, 1) {
				return WRONG
			}
		}
	}
	if long_increment_overflow(&y, -TM_YEAR_BASE) {
		return WRONG
	}
	yourtm.tm_year = int(int32(y))
	if int64(yourtm.tm_year) != y {
		return WRONG
	}
	/* Don't go below 1900 for POLA */
	// orochi: that is Apple's. mktime(3) of linux has no such limit.
	if runtime.GOOS == "darwin" && yourtm.tm_year < 0 {
		return WRONG
	}
	if yourtm.tm_sec >= 0 && yourtm.tm_sec < SECSPERMIN {
		saved_seconds = 0
	} else if y+TM_YEAR_BASE < EPOCH_YEAR {
		/*
		** We can't set tm_sec to 0, because that might push the
		** time below the minimum representable time.
		** Set tm_sec to 59 instead.
		** This assumes that the minimum representable time is
		** not in the same minute that a leap second was deleted from,
		** which is a safer assumption than using 58 would be.
		 */
		if increment_overflow(&yourtm.tm_sec, 1-SECSPERMIN) {
			return WRONG
		}
		saved_seconds = yourtm.tm_sec
		yourtm.tm_sec = SECSPERMIN - 1
	} else {
		saved_seconds = yourtm.tm_sec
		yourtm.tm_sec = 0
	}
	/*
	** Do a binary search (this works whatever time_t's type is).
	 */
	lo = math.MinInt64
	hi = -(lo + 1)
	for {
		t = lo/2 + hi/2
		if t < lo {
			t = lo
		} else if t > hi {
			t = hi
		}
		if localsub(ts, lt, t, offset, &mytm) == nil {
			/*
			** Assume that t is too extreme to be represented in
			** a struct tm; arrange things so that it is less
			** extreme on the next pass.
			 */
			if t > 0 {
				dir = 1
			} else {
				dir = -1
			}
		} else {
			dir = tmcomp(&mytm, &yourtm)
		}
		if dir != 0 {
			if t == lo {
				t++
				if t <= lo {
					return WRONG
				}
				lo++
			} else if t == hi {
				t--
				if t >= hi {
					return WRONG
				}
				hi--
			}
			if lo > hi {
				return WRONG
			}
			if dir > 0 {
				hi = t
			} else {
				lo = t
			}
			continue
		}
		sp = lt.lclmem
		// orochi: Apple's mktime (unix03, __DARWIN_UNIX03), as CPython on
		// macOS shows: in a zone of one type, a positive tm_isdst asks for
		// no other time.
		if sp.typecnt == 1 && yourtm.tm_isdst > 0 && runtime.GOOS != "linux" {
			yourtm.tm_isdst = 0 /* alternative time does not apply */
		}
		// On linux, as CPython shows, it is an hour ahead in a zone that has
		// no type with it.
		if runtime.GOOS == "linux" && yourtm.tm_isdst > 0 && !sp.has_dst() {
			t -= SECSPERHOUR
			break
		}
		if yourtm.tm_isdst < 0 || mytm.tm_isdst == yourtm.tm_isdst {
			break
		}
		/*
		** Right time, wrong type.
		** Hunt for right time, right type.
		** It's okay to guess wrong since the guess
		** gets checked.
		 */
		for i = sp.typecnt - 1; i >= 0; i-- {
			if sp.ttis[i].tt_isdst != yourtm.tm_isdst {
				continue
			}
			for j = sp.typecnt - 1; j >= 0; j-- {
				if sp.ttis[j].tt_isdst == yourtm.tm_isdst {
					continue
				}
				newt = t + sp.ttis[j].tt_gmtoff -
					sp.ttis[i].tt_gmtoff
				if localsub(ts, lt, newt, offset, &mytm) == nil {
					continue
				}
				if tmcomp(&mytm, &yourtm) != 0 {
					continue
				}
				if mytm.tm_isdst != yourtm.tm_isdst {
					continue
				}
				/*
				** We have a match.
				 */
				t = newt
				goto label
			}
		}
		return WRONG
	}
label:
	newt = t + time_t(saved_seconds)
	if (newt < t) != (saved_seconds < 0) {
		return WRONG
	}
	t = newt
	if localsub(ts, lt, t, offset, tmp) != nil {
		*okayp = true
	}
	return t
}

func time2(ts *ThreadState, lt *libc_time, tmp *tm, offset int64, okayp *bool) time_t {
	var t time_t

	/*
	** First try without normalization of seconds
	** (in case tm_sec contains a value associated with a leap second).
	** If that fails, try with normalization of seconds.
	 */
	t = time2sub(ts, lt, tmp, offset, okayp, false)
	if *okayp {
		return t
	}
	return time2sub(ts, lt, tmp, offset, okayp, true)
}

func time1(ts *ThreadState, lt *libc_time, tmp *tm, offset int64) time_t {
	var t time_t
	var sp *tzstate
	var samei, otheri int
	var sameind, otherind int
	var i int
	var nseen int
	var seen [TZ_MAX_TYPES]bool
	var types [TZ_MAX_TYPES]int
	var okay bool

	if tmp.tm_isdst > 1 {
		tmp.tm_isdst = 1
	}
	t = time2(ts, lt, tmp, offset, &okay)
	/*
	** PCTS code courtesy Grant Sullivan.
	 */
	if okay {
		return t
	}
	if tmp.tm_isdst < 0 {
		tmp.tm_isdst = 0 /* reset to std and try again */
	}
	/*
	** We're supposed to assume that somebody took a time of one type
	** and did some math on it that yielded a "struct tm" that's bad.
	** We try to divine the type they started from and adjust to the
	** type they need.
	 */
	sp = lt.lclmem
	for i = 0; i < sp.typecnt; i++ {
		seen[i] = false
	}
	nseen = 0
	for i = sp.timecnt - 1; i >= 0; i-- {
		if !seen[sp.types[i]] {
			seen[sp.types[i]] = true
			types[nseen] = int(sp.types[i])
			nseen++
		}
	}
	for sameind = 0; sameind < nseen; sameind++ {
		samei = types[sameind]
		if sp.ttis[samei].tt_isdst != tmp.tm_isdst {
			continue
		}
		for otherind = 0; otherind < nseen; otherind++ {
			otheri = types[otherind]
			if sp.ttis[otheri].tt_isdst == tmp.tm_isdst {
				continue
			}
			tmp.tm_sec = int(int32(tmp.tm_sec) + int32(sp.ttis[otheri].tt_gmtoff-
				sp.ttis[samei].tt_gmtoff))
			tmp.tm_isdst = btoi(tmp.tm_isdst == 0)
			t = time2(ts, lt, tmp, offset, &okay)
			if okay {
				return t
			}
			tmp.tm_sec = int(int32(tmp.tm_sec) - int32(sp.ttis[otheri].tt_gmtoff-
				sp.ttis[samei].tt_gmtoff))
			tmp.tm_isdst = btoi(tmp.tm_isdst == 0)
		}
	}
	return WRONG
}

// mktime converts the local time *tmp to a time_t, normalizing *tmp
// (time.h's mktime). It returns -1 on failure.
func mktime(ts *ThreadState, tmp *tm) time_t {
	var mktime_return_value time_t
	lt := get_libc_time(ts)
	lt.lcl_rwlock.Lock()
	defer lt.lcl_rwlock.Unlock()
	tzset_basic(ts, lt)
	mktime_return_value = time1(ts, lt, tmp, 0)
	return mktime_return_value
}
