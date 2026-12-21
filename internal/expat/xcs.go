// Go translation of CPython 3.15.3 Modules/expat/xcs.c: string helpers on
// the XML_Char type (a byte in this translation, as XML_UNICODE is not set).
// xcslen, xcscmp and xcsncmp are what Go's len, bytes.Compare and slicing
// give directly, so only xcsnstr has a function. See COPYING.

// The notice of Modules/expat/xcs.c, entities.h and hash_table.h:
//                             __  __            _
//                          ___\ \/ /_ __   __ _| |_
//                         / _ \\  /| '_ \ / _` | __|
//                        |  __//  \| |_) | (_| | |_
//                         \___/_/\_\ .__/ \__,_|\__|
//                                  |_| XML parser
//
//    Copyright (c) 2022-2026 Sebastian Pipping <sebastian@pipping.org>
//    Licensed under the MIT license: see COPYING.
//    SPDX-License-Identifier: MIT

package expat

// xcsnstr is xcsnstr, a port of strnstr(3bsd) to XML_Char: it returns the
// index of the first occurrence of needle in the first maxLen characters of
// haystack, or -1. The search also stops at a NUL character of haystack, as C
// strings do. An empty needle always matches at 0.
func xcsnstr(haystack, needle []byte, maxLen int) int {
	// NOTE: C does not call xcsnlen(haystack, maxLen) because haystack could be
	// long and xcsnlen could be used in a loop and that would be quadratic.
	if len(needle) == 0 {
		return 0
	}
	needleLen := len(needle)
	if needleLen > maxLen {
		return -1
	}
	maxTries := (maxLen - needleLen) + 1
	for i := 0; i < maxTries && i < len(haystack) && haystack[i] != 0; i++ {
		if haystack[i] == needle[0] && i+needleLen <= len(haystack) &&
			string(haystack[i:i+needleLen]) == string(needle) {
			return i
		}
	}
	return -1
}
