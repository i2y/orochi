//go:build darwin || linux

// The LC_TIME data of the C locale, which darwin and linux share:
// timelocal.c as Apple's Libc has it (stdtime/FreeBSD).

package vm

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
