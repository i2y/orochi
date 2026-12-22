// Translates Modules/_sre/sre_lib.h of CPython 3.15.3, the matching engine
// of the _sre module, with the table of computed-goto targets of
// Modules/_sre/sre_targets.h.
//
// orochi: how this differs from C:
//   - sre.c includes this file three times, with SRE_CHAR Py_UCS1, Py_UCS2
//     and Py_UCS4, so that SRE(F) names the functions sre_ucs1_F,
//     sre_ucs2_F and sre_ucs4_F. Here each function of the file is one Go
//     function named sre_ucs_F: a generic over the code unit type T when
//     it reads characters (sre_ucs_at, sre_ucs_count, sre_ucs_match,
//     sre_ucs_search), a plain function when it does not (sre_ucs_charset,
//     sre_ucs_charset_loc_ignore, and the context type
//     sre_ucs_match_context, whose pointer into the string is an index).
//     sre.c's sre_match and sre_search choose the instantiation by the
//     size of the characters, as in C.
//   - Pointers into the string (SRE_STATE's ptr, start and end, the marks,
//     the ptr of a context, the last_ptr of a repeat) are indices of code
//     units from its beginning, and NULL is -1. Pointers into the code are
//     slices of the code that start where they point.
//   - SRE(match) dispatches with a switch whose cases jump to the TARGET_
//     labels of the handlers, as the computed gotos of sre_targets.h do.
//     Go cannot jump into a block, so the handlers, and the jump_ labels
//     where a handler resumes when the context that its DO_JUMP pushed
//     returns, are labelled statements of the function's body: the loops
//     of BRANCH, REPEAT_ONE, MIN_REPEAT_ONE and POSSESSIVE_REPEAT that hold
//     a DO_JUMP are written with gotos (their labels name the loop), and
//     the variables that C declares in the blocks of the handlers are
//     declared at the top. RETURN_FAILURE and RETURN_SUCCESS are labels
//     that set ret and go to exit; the other macros are functions, and
//     those that return from SRE(match) in C when the data stack cannot
//     grow return the error, which the caller returns. As in C, SRE(match)
//     never calls itself: a DO_JUMP pushes a context on the data stack, so
//     the depth of a match is bounded by memory only, and only SRE(count)
//     calls SRE(match), for the single-character item of a repeat.
//   - The data stack keeps the contexts, and the saved marks and last_ptr
//     values, on two stacks in the same order as C's single one (see
//     SRE_STATE in sre.go); its sizes count C's bytes, so it fails where
//     C's would.
//   - The SRE_REPEAT structures are Go values: repeat_pool_clear frees
//     nothing, and the allocation failure of repeat_pool_malloc is gone
//     (see SRE_REPEAT).
//   - The locale predicates of sre.c that this file calls (SRE_LOC_IS_WORD,
//     sre_category, char_loc_ignore, sre_lower_locale and
//     sre_upper_locale) take the state, which holds the C library's
//     LC_CTYPE locale (see sre.go).
//   - VERBOSE is 0, so TRACE and MARK_TRACE are gone; so is the Py_DEBUG
//     code of MAYBE_CHECK_SIGNALS (_fail_after).

// The notice of Modules/_sre/sre_lib.h:
/*
 * Secret Labs' Regular Expression Engine
 *
 * regular expression matching engine
 *
 * Copyright (c) 1997-2001 by Secret Labs AB.  All rights reserved.
 *
 * See the sre.c file for information on usage and redistribution.
 */

package vm

import (
	"bytes"
	"unsafe"
)

/* String matching engine */

/* This file is included three times, with different character settings */

// sre_chars returns the code units of the string that state matches: C's
// casts of state->beginning and the other pointers to SRE_CHAR *.
func sre_chars[T ucs](state *SRE_STATE) []T {
	b := state.beginning
	if len(b) == 0 {
		return nil
	}
	var t T
	return unsafe.Slice((*T)(unsafe.Pointer(unsafe.SliceData(b))), len(b)/int(unsafe.Sizeof(t)))
}

// sre_char_at returns ptr[0], where ptr may be the length of data: C then
// reads the NUL that ends the data of a str or bytes object. SRE(at) reads
// it for AT_END_LINE when a match starts past the end of its slice (pos >
// endpos).
func sre_char_at[T ucs](data []T, ptr int) uint32 {
	if ptr == len(data) {
		return 0
	}
	return uint32(data[ptr])
}

// sre_ucs_at reports whether ptr, an index into data (the string's code
// units), is at the position at (SRE(at): sre_ucs1_at, sre_ucs2_at and
// sre_ucs4_at).
func sre_ucs_at[T ucs](state *SRE_STATE, data []T, ptr int, at SRE_CODE) bool {
	/* check if pointer is at given position */

	var thisp, thatp bool

	switch at {

	case SRE_AT_BEGINNING, SRE_AT_BEGINNING_STRING:
		return ptr == 0 // (void*) ptr == state->beginning

	case SRE_AT_BEGINNING_LINE:
		return ptr == 0 ||
			SRE_IS_LINEBREAK(uint32(data[ptr-1]))

	case SRE_AT_END:
		return (state.end-ptr == 1 &&
			SRE_IS_LINEBREAK(uint32(data[ptr]))) ||
			ptr == state.end

	case SRE_AT_END_LINE:
		return ptr == state.end ||
			SRE_IS_LINEBREAK(sre_char_at(data, ptr))

	case SRE_AT_END_STRING:
		return ptr == state.end

	case SRE_AT_BOUNDARY:
		thatp = ptr > 0 && SRE_IS_WORD(uint32(data[ptr-1]))
		thisp = ptr < state.end && SRE_IS_WORD(uint32(data[ptr]))
		return thisp != thatp

	case SRE_AT_NON_BOUNDARY:
		thatp = ptr > 0 && SRE_IS_WORD(uint32(data[ptr-1]))
		thisp = ptr < state.end && SRE_IS_WORD(uint32(data[ptr]))
		return thisp == thatp

	case SRE_AT_LOC_BOUNDARY:
		thatp = ptr > 0 && SRE_LOC_IS_WORD(state, uint32(data[ptr-1]))
		thisp = ptr < state.end && SRE_LOC_IS_WORD(state, uint32(data[ptr]))
		return thisp != thatp

	case SRE_AT_LOC_NON_BOUNDARY:
		thatp = ptr > 0 && SRE_LOC_IS_WORD(state, uint32(data[ptr-1]))
		thisp = ptr < state.end && SRE_LOC_IS_WORD(state, uint32(data[ptr]))
		return thisp == thatp

	case SRE_AT_UNI_BOUNDARY:
		thatp = ptr > 0 && SRE_UNI_IS_WORD(uint32(data[ptr-1]))
		thisp = ptr < state.end && SRE_UNI_IS_WORD(uint32(data[ptr]))
		return thisp != thatp

	case SRE_AT_UNI_NON_BOUNDARY:
		thatp = ptr > 0 && SRE_UNI_IS_WORD(uint32(data[ptr-1]))
		thisp = ptr < state.end && SRE_UNI_IS_WORD(uint32(data[ptr]))
		return thisp == thatp

	}

	return false
}

// sre_code_byte returns byte i of the code words that code starts with, in
// the machine's byte order, as C reads them through an unsigned char *
// (the block indices of BIGCHARSET).
func sre_code_byte(code []SRE_CODE, i int) byte {
	_ = code[i/SIZEOF_SRE_CODE]
	return *(*byte)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(code)), i))
}

// sre_ucs_charset reports whether ch is a member of the set set (SRE(charset):
// sre_ucs1_charset, sre_ucs2_charset and sre_ucs4_charset, which do not
// read characters).
func sre_ucs_charset(state *SRE_STATE, set []SRE_CODE, ch SRE_CODE) bool {
	/* check if character is a member of the given set */

	ok := true

	// orochi: s is C's set as an index into the code that set starts with:
	// moving an index, instead of slicing set again for every operand,
	// keeps set's three words in place.
	s := 0
	for {
		op := set[s]
		s++
		switch op {

		case SRE_OP_FAILURE:
			return !ok

		case SRE_OP_LITERAL:
			/* <LITERAL> <code> */
			if ch == set[s] {
				return ok
			}
			s++

		case SRE_OP_CATEGORY:
			/* <CATEGORY> <code> */
			if sre_category(state, set[s], ch) {
				return ok
			}
			s++

		case SRE_OP_CHARSET:
			/* <CHARSET> <bitmap> */
			if ch < 256 &&
				(set[s+int(ch/SRE_CODE_BITS)]&(1<<(ch&(SRE_CODE_BITS-1)))) != 0 {
				return ok
			}
			s += 256 / SRE_CODE_BITS

		case SRE_OP_RANGE:
			/* <RANGE> <lower> <upper> */
			if set[s] <= ch && ch <= set[s+1] {
				return ok
			}
			s += 2

		case SRE_OP_RANGE_UNI_IGNORE:
			/* <RANGE_UNI_IGNORE> <lower> <upper> */
			{
				var uch SRE_CODE
				/* ch is already lower cased */
				if set[s] <= ch && ch <= set[s+1] {
					return ok
				}
				uch = sre_upper_unicode(ch)
				if set[s] <= uch && uch <= set[s+1] {
					return ok
				}
				s += 2
			}

		case SRE_OP_NEGATE:
			ok = !ok

		case SRE_OP_BIGCHARSET:
			/* <BIGCHARSET> <blockcount> <256 blockindices> <blocks> */
			{
				var count, block int
				count = int(set[s])
				s++

				if ch < 0x10000 {
					block = int(sre_code_byte(set, s*SIZEOF_SRE_CODE+int(ch>>8)))
				} else {
					block = -1
				}
				s += 256 / SIZEOF_SRE_CODE
				if block >= 0 &&
					(set[s+(block*256+int(ch&255))/SRE_CODE_BITS]&
						(1<<(ch&(SRE_CODE_BITS-1)))) != 0 {
					return ok
				}
				s += count * (256 / SRE_CODE_BITS)
			}

		default:
			/* internal error -- there's not much we can do about it
			   here, so let's just pretend it didn't match... */
			return false
		}
	}
}

// sre_ucs_charset_find returns the index of the first character of
// data[ptr:end] that is a member of the set set (SRE(charset)), or end: the
// loop of SRE(search), while (ptr < end && !SRE(charset)(...)) ptr++.
func sre_ucs_charset_find[T ucs](state *SRE_STATE, set []SRE_CODE, data []T, ptr, end int) int {
	if set[0] != SRE_OP_SET {
		for ptr < end && !sre_ucs_charset(state, set, SRE_CODE(data[ptr])) {
			ptr++
		}
		return ptr
	}
	latin1 := &state.sets[set[1]].latin1
	for data = data[:end]; ptr < len(data); ptr++ {
		if ch := SRE_CODE(data[ptr]); ch < 256 {
			if latin1.has(uint8(ch)) {
				break
			}
		} else if sre_in_code(state, set, ch) {
			break
		}
	}
	return ptr
}

// sre_ucs_charset_span returns the index of the first character of
// data[ptr:end] that is not a member of the set set, or end: the loop of
// SRE(count).
func sre_ucs_charset_span[T ucs](state *SRE_STATE, set []SRE_CODE, data []T, ptr, end int) int {
	if set[0] != SRE_OP_SET {
		for ptr < end && sre_ucs_charset(state, set, SRE_CODE(data[ptr])) {
			ptr++
		}
		return ptr
	}
	latin1 := &state.sets[set[1]].latin1
	for data = data[:end]; ptr < len(data); ptr++ {
		if ch := SRE_CODE(data[ptr]); ch < 256 {
			if !latin1.has(uint8(ch)) {
				break
			}
		} else if !sre_in_code(state, set, ch) {
			break
		}
	}
	return ptr
}

// sre_ucs_charset_loc_ignore reports whether ch, in either case of the
// locale, is a member of the set set (SRE(charset_loc_ignore)). Like
// sre_ucs_charset, but it matches both locale cases of ch against every
// set member: testing the whole set once per case would complement it
// before closing it under case instead of after, so that [^bc] matched
// b'B'. BIGCHARSET and RANGE_UNI_IGNORE are not handled: they never occur
// in a set of a bytes pattern.
func sre_ucs_charset_loc_ignore(state *SRE_STATE, set []SRE_CODE, ch SRE_CODE) bool {
	var lo, up SRE_CODE
	ok := true

	lo = sre_lower_locale(state, ch)
	up = sre_upper_locale(state, ch)
	if up == lo {
		return sre_ucs_charset(state, set, lo)
	}

	// orochi: s is C's set as an index into the code that set starts with,
	// as in sre_ucs_charset.
	s := 0
	for {
		op := set[s]
		s++
		switch op {

		case SRE_OP_FAILURE:
			return !ok

		case SRE_OP_LITERAL:
			/* <LITERAL> <code> */
			if lo == set[s] || up == set[s] {
				return ok
			}
			s++

		case SRE_OP_CATEGORY:
			/* <CATEGORY> <code> */
			if sre_category(state, set[s], lo) ||
				sre_category(state, set[s], up) {
				return ok
			}
			s++

		case SRE_OP_CHARSET:
			/* <CHARSET> <bitmap> */
			if (lo < 256 &&
				(set[s+int(lo/SRE_CODE_BITS)]&(1<<(lo&(SRE_CODE_BITS-1)))) != 0) ||
				(up < 256 &&
					(set[s+int(up/SRE_CODE_BITS)]&(1<<(up&(SRE_CODE_BITS-1)))) != 0) {
				return ok
			}
			s += 256 / SRE_CODE_BITS

		case SRE_OP_RANGE:
			/* <RANGE> <lower> <upper> */
			if (set[s] <= lo && lo <= set[s+1]) ||
				(set[s] <= up && up <= set[s+1]) {
				return ok
			}
			s += 2

		case SRE_OP_NEGATE:
			ok = !ok

		default:
			/* internal error -- there's not much we can do about it
			   here, so let's just pretend it didn't match... */
			return false
		}
	}
}

// sre_ucs_count returns how many times in a row, at most maxcount, the
// single-character item pattern matches at state->ptr, or an error code
// (SRE(count): sre_ucs1_count, sre_ucs2_count and sre_ucs4_count).
func sre_ucs_count[T ucs](ts *ThreadState, state *SRE_STATE, pattern []SRE_CODE, maxcount int) int {
	var chr SRE_CODE
	var c T
	data := sre_chars[T](state)
	ptr := state.ptr
	end := state.end
	var i int

	/* adjust end */
	if maxcount < end-ptr && maxcount != int(SRE_MAXREPEAT) {
		end = ptr + maxcount
	}

	switch pattern[0] {

	case SRE_OP_IN:
		/* repeated set */
		ptr = sre_ucs_charset_span(state, pattern[2:], data, ptr, end)

	case SRE_OP_ANY:
		/* repeated dot wildcard. */
		if ptr < end {
			ptr += sre_index(data[ptr:end], '\n')
		}

	case SRE_OP_ANY_ALL:
		/* repeated dot wildcard.  skip to the end of the target
		   string, and backtrack from there */
		ptr = end

	case SRE_OP_LITERAL:
		/* repeated literal */
		chr = pattern[1]
		c = T(chr)
		// #if SIZEOF_SRE_CHAR < 4 (orochi: the test is always false for
		// Py_UCS4, where C leaves it out)
		if SRE_CODE(c) != chr {
			/* literal can't match: doesn't fit in char width */
		} else {
			for ptr < end && data[ptr] == c {
				ptr++
			}
		}

	case SRE_OP_LITERAL_IGNORE:
		/* repeated literal */
		chr = pattern[1]
		for ptr < end && sre_lower_ascii(uint32(data[ptr])) == chr {
			ptr++
		}

	case SRE_OP_LITERAL_UNI_IGNORE:
		/* repeated literal */
		chr = pattern[1]
		for ptr < end && sre_lower_unicode(uint32(data[ptr])) == chr {
			ptr++
		}

	case SRE_OP_LITERAL_LOC_IGNORE:
		/* repeated literal */
		chr = pattern[1]
		for ptr < end && char_loc_ignore(state, chr, SRE_CODE(data[ptr])) {
			ptr++
		}

	case SRE_OP_NOT_LITERAL:
		/* repeated non-literal */
		chr = pattern[1]
		c = T(chr)
		// #if SIZEOF_SRE_CHAR < 4 (see LITERAL)
		if SRE_CODE(c) != chr {
			ptr = end /* literal can't match: doesn't fit in char width */
		} else {
			if ptr < end {
				ptr += sre_index(data[ptr:end], c)
			}
		}

	case SRE_OP_NOT_LITERAL_IGNORE:
		/* repeated non-literal */
		chr = pattern[1]
		for ptr < end && sre_lower_ascii(uint32(data[ptr])) != chr {
			ptr++
		}

	case SRE_OP_NOT_LITERAL_UNI_IGNORE:
		/* repeated non-literal */
		chr = pattern[1]
		for ptr < end && sre_lower_unicode(uint32(data[ptr])) != chr {
			ptr++
		}

	case SRE_OP_NOT_LITERAL_LOC_IGNORE:
		/* repeated non-literal */
		chr = pattern[1]
		for ptr < end && !char_loc_ignore(state, chr, SRE_CODE(data[ptr])) {
			ptr++
		}

	default:
		/* repeated single character pattern */
		for state.ptr < end {
			i = sre_ucs_match[T](ts, state, pattern, 0)
			if i < 0 {
				return i
			}
			if i == 0 {
				break
			}
		}
		return state.ptr - ptr
	}

	// orochi: a pattern that begins with a repeat counts from each position of
	// the text. The matches look at the signals once for 4096 operations, but
	// here one operation takes as long as the text.
	if ptr-state.ptr >= 0x1000 && PyErr_CheckSignals(ts) != 0 {
		return SRE_ERROR_INTERRUPTED
	}
	return ptr - state.ptr
}

// sre_index returns the index of the first c in win, or len(win): the loops
// while (*ptr != c) ptr++ of C. A character that is near is found by a plain
// loop, as a call costs more than a few steps of it.
func sre_index[T ucs](win []T, c T) int {
	const near = 16
	for i := range win[:min(len(win), near)] {
		if win[i] == c {
			return i
		}
	}
	if len(win) <= near {
		return len(win)
	}
	if unsafe.Sizeof(c) == 1 {
		i := bytes.IndexByte(unsafe.Slice((*byte)(unsafe.Pointer(&win[near])), len(win)-near), byte(c))
		if i < 0 {
			return len(win)
		}
		return near + i
	}
	i := near
	for i < len(win) && win[i] != c {
		i++
	}
	return i
}

// sre_ucs_tail_back returns how many of the last characters that a repeat
// matched, which end at data[ptr], it has to give back before tail, a LITERAL
// or an IN with a prepared set, can match: at most n+1, when it cannot match
// at any of the n+1 positions. Marks may come before tail in the pattern, as
// they do not decide whether it can match.
func sre_ucs_tail_back[T ucs](state *SRE_STATE, tail []SRE_CODE, data []T, ptr, end, n int) int {
	i := 0
	if ptr >= end {
		i = 1 // the tail needs a character
	}
	if tail[0] == SRE_OP_LITERAL {
		chr := tail[1]
		for i <= n && SRE_CODE(data[ptr-i]) != chr {
			i++
		}
		return i
	}
	set := tail[2:]
	latin1 := &state.sets[set[1]].latin1
	for ; i <= n; i++ {
		if ch := SRE_CODE(data[ptr-i]); ch < 256 {
			if latin1.has(uint8(ch)) {
				break
			}
		} else if sre_in_code(state, set, ch) {
			break
		}
	}
	return i
}

// sre_ucs_tail_forward returns how many characters from data[ptr] on, at most
// n, a lazy repeat of item matches before tail, a LITERAL or an IN with a
// prepared set, can match. It stops where item does not match, and returns 0
// for an item that it does not know.
func sre_ucs_tail_forward[T ucs](state *SRE_STATE, tail, item []SRE_CODE, data []T, ptr, n int) int {
	if n <= 0 {
		return 0
	}
	win := data[ptr : ptr+n]
	op := item[0]
	var items *sre_bitmap
	switch {
	case op == SRE_OP_ANY || op == SRE_OP_ANY_ALL:
	case op == SRE_OP_IN && item[2] == SRE_OP_SET:
		items = &state.sets[item[3]].latin1
	default:
		return 0
	}
	var tails *sre_bitmap
	chr := tail[1]
	if tail[0] == SRE_OP_IN {
		tails = &state.sets[tail[3]].latin1
	}
	for i, c := range win {
		ch := SRE_CODE(c)
		if tails == nil {
			if ch == chr {
				return i
			}
		} else if ch >= 256 || tails.has(uint8(ch)) {
			return i
		}
		if items == nil {
			if op == SRE_OP_ANY && SRE_IS_LINEBREAK(ch) {
				return i
			}
		} else if ch >= 256 || !items.has(uint8(ch)) {
			return i
		}
	}
	return len(win)
}

/* The macros below should be used to protect recursive SRE(match)()
 * calls that *failed* and do *not* return immediately (IOW, those
 * that will backtrack). Explaining:
 *
 * - Recursive SRE(match)() returned true: that's usually a success
 *   (besides atypical cases like ASSERT_NOT), therefore there's no
 *   reason to restore lastmark;
 *
 * - Recursive SRE(match)() returned false but the current SRE(match)()
 *   is returning to the caller: If the current SRE(match)() is the
 *   top function of the recursion, returning false will be a matching
 *   failure, and it doesn't matter where lastmark is pointing to.
 *   If it's *not* the top function, it will be a recursive SRE(match)()
 *   failure by itself, and the calling SRE(match)() will have to deal
 *   with the failure by the same rules explained here (it will restore
 *   lastmark by itself if necessary);
 *
 * - Recursive SRE(match)() returned false, and will continue the
 *   outside 'for' loop: must be protected when breaking, since the next
 *   OP could potentially depend on lastmark;
 *
 * - Recursive SRE(match)() returned false, and will be called again
 *   inside a local for/while loop: must be protected between each
 *   loop iteration, since the recursive SRE(match)() could do anything,
 *   and could potentially depend on lastmark.
 *
 * For more information, check the discussion at SF patch #712900.
 */

// LASTMARK_SAVE saves the state's lastmark and lastindex in ctx.
func LASTMARK_SAVE(state *SRE_STATE, ctx *sre_ucs_match_context) {
	ctx.lastmark = state.lastmark
	ctx.lastindex = state.lastindex
}

// LASTMARK_RESTORE restores the state's lastmark and lastindex from ctx.
func LASTMARK_RESTORE(state *SRE_STATE, ctx *sre_ucs_match_context) {
	state.lastmark = ctx.lastmark
	state.lastindex = ctx.lastindex
}

// LAST_PTR_PUSH pushes ctx->u.rep->last_ptr on the data stack. It returns
// 0, or the error that C's macro returns from SRE(match).
func LAST_PTR_PUSH(state *SRE_STATE, ctx *sre_ucs_match_context) int {
	return DATA_STACK_PUSH(state, unsafe.Slice(&ctx.rep.last_ptr, 1))
}

// LAST_PTR_POP pops ctx->u.rep->last_ptr from the data stack.
func LAST_PTR_POP(state *SRE_STATE, ctx *sre_ucs_match_context) {
	DATA_STACK_POP(state, unsafe.Slice(&ctx.rep.last_ptr, 1), true)
}

// DATA_STACK_ALLOC puts a context on the data stack and returns it and its
// position (C's alloc_pos), or nil, 0 and the error that C's macro returns
// from SRE(match) (DATA_STACK_ALLOC(state, SRE(match_context), ptr), which
// SRE(match) uses for contexts only). orochi: a popped context stays in
// the stack's memory, as in C, and is used again by the next allocation at
// its position; C looks the current context up again after the stack
// moves, and contexts do not move here.
func DATA_STACK_ALLOC(state *SRE_STATE) (*sre_ucs_match_context, int, int) {
	alloc_pos := state.data_stack_len
	if sizeof_sre_match_context > state.data_stack_size-state.data_stack_base {
		j := data_stack_grow(state, sizeof_sre_match_context)
		if j < 0 {
			return nil, 0, j
		}
	}
	state.data_stack_len++
	if alloc_pos == 0 {
		state.data_stack_base += sizeof_sre_match_context
		return &state.data_stack_ctx, alloc_pos, 0
	}
	// orochi: data_stack_ctxs keeps every context ever used in this match
	// at its index: a pop drops the depth only, so that the pushes and
	// pops of backtracking neither write nor scan slice headers. len of
	// the slice is the high-water depth, and every entry below it is
	// non-nil.
	i := alloc_pos - 1
	if i < len(state.data_stack_ctxs) {
		state.data_stack_base += sizeof_sre_match_context
		return state.data_stack_ctxs[i], alloc_pos, 0
	}
	ptr := new(sre_ucs_match_context)
	state.data_stack_ctxs = append(state.data_stack_ctxs, ptr)
	state.data_stack_base += sizeof_sre_match_context
	return ptr, alloc_pos, 0
}

// DATA_STACK_LOOKUP_AT returns the context at position pos of the data
// stack.
func DATA_STACK_LOOKUP_AT(state *SRE_STATE, pos int) *sre_ucs_match_context {
	if pos == 0 {
		return &state.data_stack_ctx
	}
	return state.data_stack_ctxs[pos-1]
}

// DATA_STACK_POP_DISCARD_CONTEXT removes the context at the top of the
// data stack (DATA_POP_DISCARD(ctx)).
func DATA_STACK_POP_DISCARD_CONTEXT(state *SRE_STATE) {
	state.data_stack_len--
	state.data_stack_base -= sizeof_sre_match_context
}

// DATA_STACK_PUSH copies data, marks or a last_ptr, to the top of the data
// stack. It returns 0, or the error that C's macro returns from
// SRE(match).
func DATA_STACK_PUSH(state *SRE_STATE, data []int) int {
	size := len(data) * sre_sizeof_ptr
	if size > state.data_stack_size-state.data_stack_base {
		j := data_stack_grow(state, size)
		if j < 0 {
			return j
		}
	}
	state.data_stack_words = append(state.data_stack_words, data...)
	state.data_stack_base += size
	return 0
}

/* We add an explicit cast to memcpy here because MSVC has a bug when
   compiling C code where it believes that `const void**` cannot be
   safely casted to `void*`, see bpo-39943 for details. */

// DATA_STACK_POP copies the top of the data stack to data and, if discard
// is set, removes it.
func DATA_STACK_POP(state *SRE_STATE, data []int, discard bool) {
	top := len(state.data_stack_words) - len(data)
	copy(data, state.data_stack_words[top:])
	if discard {
		state.data_stack_words = state.data_stack_words[:top]
		state.data_stack_base -= len(data) * sre_sizeof_ptr
	}
}

// DATA_STACK_POP_DISCARD removes n marks or last_ptr values from the top
// of the data stack.
func DATA_STACK_POP_DISCARD(state *SRE_STATE, n int) {
	state.data_stack_words = state.data_stack_words[:len(state.data_stack_words)-n]
	state.data_stack_base -= n * sre_sizeof_ptr
}

// MARK_PUSH pushes the marks up to lastmark on the data stack. It returns
// 0, or the error that C's macro returns from SRE(match).
func MARK_PUSH(state *SRE_STATE, lastmark int) int {
	if lastmark >= 0 {
		return DATA_STACK_PUSH(state, state.mark[:lastmark+1])
	}
	return 0
}

// MARK_POP pops the marks up to lastmark from the data stack.
func MARK_POP(state *SRE_STATE, lastmark int) {
	if lastmark >= 0 {
		DATA_STACK_POP(state, state.mark[:lastmark+1], true)
	}
}

// MARK_POP_KEEP restores the marks up to lastmark from the data stack and
// leaves them there.
func MARK_POP_KEEP(state *SRE_STATE, lastmark int) {
	if lastmark >= 0 {
		DATA_STACK_POP(state, state.mark[:lastmark+1], false)
	}
}

// MARK_POP_DISCARD removes the marks up to lastmark from the data stack.
func MARK_POP_DISCARD(state *SRE_STATE, lastmark int) {
	if lastmark >= 0 {
		DATA_STACK_POP_DISCARD(state, lastmark+1)
	}
}

// The jumps of SRE(match): where a context resumes when the context that
// its DO_JUMP pushed returns.
const (
	JUMP_NONE           = 0
	JUMP_MAX_UNTIL_1    = 1
	JUMP_MAX_UNTIL_2    = 2
	JUMP_MAX_UNTIL_3    = 3
	JUMP_MIN_UNTIL_1    = 4
	JUMP_MIN_UNTIL_2    = 5
	JUMP_MIN_UNTIL_3    = 6
	JUMP_REPEAT         = 7
	JUMP_REPEAT_ONE_1   = 8
	JUMP_REPEAT_ONE_2   = 9
	JUMP_MIN_REPEAT_ONE = 10
	JUMP_BRANCH         = 11
	JUMP_ASSERT         = 12
	JUMP_ASSERT_NOT     = 13
	JUMP_POSS_REPEAT_1  = 14
	JUMP_POSS_REPEAT_2  = 15
	JUMP_ATOMIC_GROUP   = 16
)

// sre_ucs_match_context is SRE(match_context): sre_ucs1_match_context,
// sre_ucs2_match_context and sre_ucs4_match_context. orochi: the union u
// of chr and rep is two fields; pattern is an index into the code of the
// SRE(match) that the context belongs to, ptr an index into the string,
// last_ctx_pos a position on the stack of contexts.
type sre_ucs_match_context struct {
	count int
	// u
	chr          SRE_CODE
	rep          *SRE_REPEAT
	lastmark     int
	lastindex    int
	pattern      int
	ptr          int
	toplevel     int
	jump         int
	last_ctx_pos int
}

/* check if string matches the given pattern.  returns <0 for
   error, 0 for failure, and 1 for success */

// sre_ucs_match is SRE(match): sre_ucs1_match, sre_ucs2_match and
// sre_ucs4_match.
func sre_ucs_match[T ucs](ts *ThreadState, state *SRE_STATE, code []SRE_CODE, toplevel int) int {
	data := sre_chars[T](state)
	end := state.end
	var alloc_pos int
	ctx_pos := -1
	ret := 0
	var jump int
	sigcount := state.sigcount

	var ctx *sre_ucs_match_context

	var ptr int
	// orochi: pattern is C's pattern as an index into code, the code that
	// this SRE(match) is given, as ptr is an index into the string; the
	// contexts and repeat contexts keep it so.
	pattern := 0
	var op SRE_CODE
	// orochi: the variables that C declares in the handlers' blocks.
	var j, groupref, p, e int
	var repeat_of_tail *SRE_REPEAT
	// orochi: the arguments of DO_JUMPX (see do_jump), and its nextctx.
	var jumpvalue, nextpattern, toplevel_ int
	var nextctx *sre_ucs_match_context

	// DATA_ALLOC(SRE(match_context), ctx). orochi: the first context of the
	// stack, which an SRE(match) at the top allocates, is the one in the
	// state; the rest is DATA_STACK_ALLOC's.
	if state.data_stack_len == 0 && sizeof_sre_match_context <= state.data_stack_size-state.data_stack_base {
		state.data_stack_len = 1
		state.data_stack_base += sizeof_sre_match_context
		ctx, alloc_pos = &state.data_stack_ctx, 0
	} else {
		ctx, alloc_pos, j = DATA_STACK_ALLOC(state)
		if j < 0 {
			return j
		}
	}
	ctx.last_ctx_pos = -1
	ctx.jump = JUMP_NONE
	ctx.toplevel = toplevel
	ctx_pos = alloc_pos
	goto entrance

	// DO_JUMPX(jumpvalue, jumplabel, nextpattern, toplevel_), up to its goto
	// entrance. orochi: C's macro puts this code at every jump; here every
	// jump sets jumpvalue, nextpattern and toplevel_ (DO_JUMP passes
	// ctx->toplevel, DO_JUMP0 0) and comes here, and the parent, back at
	// its label through the switch at exit, takes pattern and ptr back from
	// its context.
do_jump:
	ctx.pattern = pattern
	ctx.ptr = ptr
	// DATA_ALLOC(SRE(match_context), nextctx). The hot path reuses the
	// context at alloc_pos, which an earlier jump at the same depth left in
	// the backing array when it was popped; the rest is DATA_STACK_ALLOC's.
	alloc_pos = state.data_stack_len
	if sizeof_sre_match_context <= state.data_stack_size-state.data_stack_base &&
		alloc_pos > 0 && alloc_pos-1 < len(state.data_stack_ctxs) {
		nextctx = state.data_stack_ctxs[alloc_pos-1]
		state.data_stack_len++
		state.data_stack_base += sizeof_sre_match_context
	} else {
		nextctx, alloc_pos, j = DATA_STACK_ALLOC(state)
		if j < 0 {
			return j
		}
	}
	nextctx.pattern = nextpattern
	nextctx.toplevel = toplevel_
	nextctx.jump = jumpvalue
	nextctx.last_ctx_pos = ctx_pos
	pattern = nextpattern
	ctx_pos = alloc_pos
	ctx = nextctx

entrance:

	ptr = state.ptr

	if code[pattern] == SRE_OP_INFO {
		/* optimization info block */
		/* <INFO> <1=skip> <2=flags> <3=min> ... */
		if code[pattern+3] != 0 && uint(end-ptr) < uint(code[pattern+3]) {
			goto RETURN_FAILURE
		}
		pattern += int(code[pattern+1]) + 1
	}

dispatch:
	// DISPATCH: MAYBE_CHECK_SIGNALS, then goto *sre_targets[*pattern++].
	sigcount++
	if (0 == (sigcount & 0xfff)) && PyErr_CheckSignals(ts) != 0 {
		return SRE_ERROR_INTERRUPTED // RETURN_ERROR
	}
	op = code[pattern]
	pattern++
	// sre_targets
	switch op {
	case SRE_OP_FAILURE:
		goto TARGET_SRE_OP_FAILURE
	case SRE_OP_SUCCESS:
		goto TARGET_SRE_OP_SUCCESS
	case SRE_OP_ANY:
		goto TARGET_SRE_OP_ANY
	case SRE_OP_ANY_ALL:
		goto TARGET_SRE_OP_ANY_ALL
	case SRE_OP_ASSERT:
		goto TARGET_SRE_OP_ASSERT
	case SRE_OP_ASSERT_NOT:
		goto TARGET_SRE_OP_ASSERT_NOT
	case SRE_OP_AT:
		goto TARGET_SRE_OP_AT
	case SRE_OP_BRANCH:
		goto TARGET_SRE_OP_BRANCH
	case SRE_OP_CATEGORY:
		goto TARGET_SRE_OP_CATEGORY
	case SRE_OP_CHARSET:
		goto TARGET_SRE_OP_CHARSET
	case SRE_OP_BIGCHARSET:
		goto TARGET_SRE_OP_BIGCHARSET
	case SRE_OP_GROUPREF:
		goto TARGET_SRE_OP_GROUPREF
	case SRE_OP_GROUPREF_EXISTS:
		goto TARGET_SRE_OP_GROUPREF_EXISTS
	case SRE_OP_IN:
		goto TARGET_SRE_OP_IN
	case SRE_OP_INFO:
		goto TARGET_SRE_OP_INFO
	case SRE_OP_JUMP:
		goto TARGET_SRE_OP_JUMP
	case SRE_OP_LITERAL:
		goto TARGET_SRE_OP_LITERAL
	case SRE_OP_MARK:
		goto TARGET_SRE_OP_MARK
	case SRE_OP_MAX_UNTIL:
		goto TARGET_SRE_OP_MAX_UNTIL
	case SRE_OP_MIN_UNTIL:
		goto TARGET_SRE_OP_MIN_UNTIL
	case SRE_OP_NOT_LITERAL:
		goto TARGET_SRE_OP_NOT_LITERAL
	case SRE_OP_NEGATE:
		goto TARGET_SRE_OP_NEGATE
	case SRE_OP_RANGE:
		goto TARGET_SRE_OP_RANGE
	case SRE_OP_REPEAT:
		goto TARGET_SRE_OP_REPEAT
	case SRE_OP_REPEAT_ONE:
		goto TARGET_SRE_OP_REPEAT_ONE
	case SRE_OP_SUBPATTERN:
		goto TARGET_SRE_OP_SUBPATTERN
	case SRE_OP_MIN_REPEAT_ONE:
		goto TARGET_SRE_OP_MIN_REPEAT_ONE
	case SRE_OP_ATOMIC_GROUP:
		goto TARGET_SRE_OP_ATOMIC_GROUP
	case SRE_OP_POSSESSIVE_REPEAT:
		goto TARGET_SRE_OP_POSSESSIVE_REPEAT
	case SRE_OP_POSSESSIVE_REPEAT_ONE:
		goto TARGET_SRE_OP_POSSESSIVE_REPEAT_ONE
	case SRE_OP_GROUPREF_IGNORE:
		goto TARGET_SRE_OP_GROUPREF_IGNORE
	case SRE_OP_IN_IGNORE:
		goto TARGET_SRE_OP_IN_IGNORE
	case SRE_OP_LITERAL_IGNORE:
		goto TARGET_SRE_OP_LITERAL_IGNORE
	case SRE_OP_NOT_LITERAL_IGNORE:
		goto TARGET_SRE_OP_NOT_LITERAL_IGNORE
	case SRE_OP_GROUPREF_LOC_IGNORE:
		goto TARGET_SRE_OP_GROUPREF_LOC_IGNORE
	case SRE_OP_IN_LOC_IGNORE:
		goto TARGET_SRE_OP_IN_LOC_IGNORE
	case SRE_OP_LITERAL_LOC_IGNORE:
		goto TARGET_SRE_OP_LITERAL_LOC_IGNORE
	case SRE_OP_NOT_LITERAL_LOC_IGNORE:
		goto TARGET_SRE_OP_NOT_LITERAL_LOC_IGNORE
	case SRE_OP_GROUPREF_UNI_IGNORE:
		goto TARGET_SRE_OP_GROUPREF_UNI_IGNORE
	case SRE_OP_IN_UNI_IGNORE:
		goto TARGET_SRE_OP_IN_UNI_IGNORE
	case SRE_OP_LITERAL_UNI_IGNORE:
		goto TARGET_SRE_OP_LITERAL_UNI_IGNORE
	case SRE_OP_NOT_LITERAL_UNI_IGNORE:
		goto TARGET_SRE_OP_NOT_LITERAL_UNI_IGNORE
	case SRE_OP_RANGE_UNI_IGNORE:
		goto TARGET_SRE_OP_RANGE_UNI_IGNORE
	default:
		// orochi: the default of the switch that C uses without
		// computed gotos (the validator rejects other opcodes).
		goto TARGET_SRE_OP_CHARSET
	}

TARGET_SRE_OP_MARK:
	/* set mark */
	/* <MARK> <gid> */
	{
		i := int(code[pattern])
		if i&1 != 0 {
			state.lastindex = i/2 + 1
		}
		if i > state.lastmark {
			/* state->lastmark is the highest valid index in the
			   state->mark array.  If it is increased by more than 1,
			   the intervening marks must be set to NULL to signal
			   that these marks have not been encountered. */
			j := state.lastmark + 1
			for j < i {
				state.mark[j] = -1
				j++
			}
			state.lastmark = i
		}
		state.mark[i] = ptr
	}
	pattern++
	goto dispatch

TARGET_SRE_OP_LITERAL:
	/* match literal string */
	/* <LITERAL> <code> */
	if ptr >= end || SRE_CODE(data[ptr]) != code[pattern] {
		goto RETURN_FAILURE
	}
	pattern++
	ptr++
	goto dispatch

TARGET_SRE_OP_NOT_LITERAL:
	/* match anything that is not literal character */
	/* <NOT_LITERAL> <code> */
	if ptr >= end || SRE_CODE(data[ptr]) == code[pattern] {
		goto RETURN_FAILURE
	}
	pattern++
	ptr++
	goto dispatch

TARGET_SRE_OP_SUCCESS:
	/* end of pattern */
	if ctx.toplevel != 0 &&
		((state.match_all != 0 && ptr != state.end) ||
			(state.must_advance != 0 && ptr == state.start)) {
		goto RETURN_FAILURE
	}
	state.ptr = ptr
	goto RETURN_SUCCESS

TARGET_SRE_OP_AT:
	/* match at given position */
	/* <AT> <code> */
	if !sre_ucs_at(state, data, ptr, code[pattern]) {
		goto RETURN_FAILURE
	}
	pattern++
	goto dispatch

TARGET_SRE_OP_CATEGORY:
	/* match at given category */
	/* <CATEGORY> <code> */
	if ptr >= end || !sre_category(state, code[pattern], uint32(data[ptr])) {
		goto RETURN_FAILURE
	}
	pattern++
	ptr++
	goto dispatch

TARGET_SRE_OP_ANY:
	/* match anything (except a newline) */
	/* <ANY> */
	if ptr >= end || SRE_IS_LINEBREAK(uint32(data[ptr])) {
		goto RETURN_FAILURE
	}
	ptr++
	goto dispatch

TARGET_SRE_OP_ANY_ALL:
	/* match anything */
	/* <ANY_ALL> */
	if ptr >= end {
		goto RETURN_FAILURE
	}
	ptr++
	goto dispatch

TARGET_SRE_OP_IN:
	/* match set member (or non_member) */
	/* <IN> <skip> <set> */
	if ptr >= end {
		goto RETURN_FAILURE
	}
	// orochi: sre_in, written out as Go does not inline it.
	if ch := SRE_CODE(data[ptr]); ch < 256 && code[pattern+1] == SRE_OP_SET {
		if !state.sets[code[pattern+2]].latin1.has(uint8(ch)) {
			goto RETURN_FAILURE
		}
	} else if !sre_in_code(state, code[pattern+1:], ch) {
		goto RETURN_FAILURE
	}
	pattern += int(code[pattern])
	ptr++
	goto dispatch

TARGET_SRE_OP_LITERAL_IGNORE:
	if ptr >= end ||
		sre_lower_ascii(uint32(data[ptr])) != code[pattern] {
		goto RETURN_FAILURE
	}
	pattern++
	ptr++
	goto dispatch

TARGET_SRE_OP_LITERAL_UNI_IGNORE:
	if ptr >= end ||
		sre_lower_unicode(uint32(data[ptr])) != code[pattern] {
		goto RETURN_FAILURE
	}
	pattern++
	ptr++
	goto dispatch

TARGET_SRE_OP_LITERAL_LOC_IGNORE:
	if ptr >= end ||
		!char_loc_ignore(state, code[pattern], SRE_CODE(data[ptr])) {
		goto RETURN_FAILURE
	}
	pattern++
	ptr++
	goto dispatch

TARGET_SRE_OP_NOT_LITERAL_IGNORE:
	if ptr >= end ||
		sre_lower_ascii(uint32(data[ptr])) == code[pattern] {
		goto RETURN_FAILURE
	}
	pattern++
	ptr++
	goto dispatch

TARGET_SRE_OP_NOT_LITERAL_UNI_IGNORE:
	if ptr >= end ||
		sre_lower_unicode(uint32(data[ptr])) == code[pattern] {
		goto RETURN_FAILURE
	}
	pattern++
	ptr++
	goto dispatch

TARGET_SRE_OP_NOT_LITERAL_LOC_IGNORE:
	if ptr >= end ||
		char_loc_ignore(state, code[pattern], SRE_CODE(data[ptr])) {
		goto RETURN_FAILURE
	}
	pattern++
	ptr++
	goto dispatch

TARGET_SRE_OP_IN_IGNORE:
	if ptr >= end ||
		!sre_in(state, code, pattern+1,
			sre_lower_ascii(uint32(data[ptr]))) {
		goto RETURN_FAILURE
	}
	pattern += int(code[pattern])
	ptr++
	goto dispatch

TARGET_SRE_OP_IN_UNI_IGNORE:
	if ptr >= end ||
		!sre_in(state, code, pattern+1,
			sre_lower_unicode(uint32(data[ptr]))) {
		goto RETURN_FAILURE
	}
	pattern += int(code[pattern])
	ptr++
	goto dispatch

TARGET_SRE_OP_IN_LOC_IGNORE:
	if ptr >= end ||
		!sre_ucs_charset_loc_ignore(state, code[pattern+1:], SRE_CODE(data[ptr])) {
		goto RETURN_FAILURE
	}
	pattern += int(code[pattern])
	ptr++
	goto dispatch

TARGET_SRE_OP_JUMP:
TARGET_SRE_OP_INFO:
	/* jump forward */
	/* <JUMP> <offset> */
	pattern += int(code[pattern])
	goto dispatch

TARGET_SRE_OP_BRANCH:
	/* alternation */
	/* <BRANCH> <0=skip> code <JUMP> ... <NULL> */
	LASTMARK_SAVE(state, ctx)
	if state.repeat != nil {
		if j = MARK_PUSH(state, ctx.lastmark); j < 0 {
			return j
		}
	}
	// for (; pattern[0]; pattern += pattern[0])
	goto branch_cond
branch_next:
	pattern += int(code[pattern])
branch_cond:
	if code[pattern] == 0 {
		goto branch_end
	}
	if code[pattern+1] == SRE_OP_LITERAL &&
		(ptr >= end ||
			SRE_CODE(data[ptr]) != code[pattern+2]) {
		goto branch_next // continue
	}
	if code[pattern+1] == SRE_OP_IN &&
		(ptr >= end ||
			!sre_in(state, code, pattern+3, SRE_CODE(data[ptr]))) {
		goto branch_next // continue
	}
	state.ptr = ptr
	// DO_JUMP(JUMP_BRANCH, jump_branch, pattern+1)
	jumpvalue, nextpattern, toplevel_ = JUMP_BRANCH, pattern+1, ctx.toplevel
	goto do_jump
jump_branch:
	pattern = ctx.pattern
	ptr = ctx.ptr
	if ret != 0 {
		if state.repeat != nil {
			MARK_POP_DISCARD(state, ctx.lastmark)
		}
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_SUCCESS
	}
	if state.repeat != nil {
		MARK_POP_KEEP(state, ctx.lastmark)
	}
	LASTMARK_RESTORE(state, ctx)
	goto branch_next
branch_end:
	if state.repeat != nil {
		MARK_POP_DISCARD(state, ctx.lastmark)
	}
	goto RETURN_FAILURE

TARGET_SRE_OP_REPEAT_ONE:
	/* match repeated sequence (maximizing regexp) */

	/* this operator only works if the repeated item is
	   exactly one character wide, and we're not already
	   collecting backtracking points.  for other cases,
	   use the MAX_REPEAT operator */

	/* <REPEAT_ONE> <skip> <1=min> <2=max> item <SUCCESS> tail */

	if int(code[pattern+1]) > end-ptr {
		goto RETURN_FAILURE /* cannot match */
	}

	state.ptr = ptr

	ret = sre_ucs_count[T](ts, state, code[pattern+3:], int(code[pattern+2]))
	if ret < 0 { // RETURN_ON_ERROR(ret)
		return ret
	}
	ctx = DATA_STACK_LOOKUP_AT(state, ctx_pos)
	ctx.count = ret
	ptr += ctx.count

	/* when we arrive here, count contains the number of
	   matches, and ptr points to the tail of the target
	   string.  check if the rest of the pattern matches,
	   and backtrack if not. */

	if ctx.count < int(code[pattern+1]) {
		goto RETURN_FAILURE
	}

	if code[pattern+int(code[pattern])] == SRE_OP_SUCCESS &&
		ptr == state.end &&
		!(ctx.toplevel != 0 && state.must_advance != 0 && ptr == state.start) {
		/* tail is empty.  we're finished */
		state.ptr = ptr
		goto RETURN_SUCCESS
	}

	LASTMARK_SAVE(state, ctx)
	if state.repeat != nil {
		if j = MARK_PUSH(state, ctx.lastmark); j < 0 {
			return j
		}
	}

	if code[pattern+int(code[pattern])] == SRE_OP_LITERAL {
		/* tail starts with a literal. skip positions where
		   the rest of the pattern cannot possibly match */
		ctx.chr = code[pattern+int(code[pattern])+1]
		goto repeat_one_literal_for
	}
	/* general case */
	goto repeat_one_general_while

repeat_one_literal_for:
	for ctx.count >= int(code[pattern+1]) &&
		(ptr >= end || SRE_CODE(data[ptr]) != ctx.chr) {
		ptr--
		ctx.count--
	}
	if ctx.count < int(code[pattern+1]) {
		goto repeat_one_literal_break
	}
	state.ptr = ptr
	// DO_JUMP(JUMP_REPEAT_ONE_1, jump_repeat_one_1, pattern+pattern[0])
	jumpvalue, nextpattern, toplevel_ = JUMP_REPEAT_ONE_1, pattern+int(code[pattern]), ctx.toplevel
	goto do_jump
jump_repeat_one_1:
	pattern = ctx.pattern
	ptr = ctx.ptr
	if ret != 0 {
		if state.repeat != nil {
			MARK_POP_DISCARD(state, ctx.lastmark)
		}
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_SUCCESS
	}
	if state.repeat != nil {
		MARK_POP_KEEP(state, ctx.lastmark)
	}
	LASTMARK_RESTORE(state, ctx)

	ptr--
	ctx.count--
	goto repeat_one_literal_for
repeat_one_literal_break:
	if state.repeat != nil {
		MARK_POP_DISCARD(state, ctx.lastmark)
	}
	goto RETURN_FAILURE

repeat_one_general_while:
	if ctx.count < int(code[pattern+1]) {
		goto repeat_one_general_end
	}
	// orochi: C tries the tail at every position. A set or a literal character
	// at its start, which may come after marks, tells where it cannot match.
	p = pattern + int(code[pattern])
	for code[p] == SRE_OP_MARK {
		p += 2
	}
	if op = code[p]; op == SRE_OP_LITERAL {
		if ptr < end && SRE_CODE(data[ptr]) == code[p+1] {
			goto repeat_one_general_jump
		}
	} else if op == SRE_OP_IN && code[p+2] == SRE_OP_SET {
		if ptr < end && SRE_CODE(data[ptr]) < 256 && state.sets[code[p+3]].latin1.has(uint8(data[ptr])) {
			goto repeat_one_general_jump
		}
	} else {
		goto repeat_one_general_jump
	}
	{
		j = sre_ucs_tail_back(state, code[p:], data, ptr, end, ctx.count-int(code[pattern+1]))
		ptr -= j
		ctx.count -= j
	}
	if ctx.count < int(code[pattern+1]) {
		goto repeat_one_general_end
	}
repeat_one_general_jump:
	state.ptr = ptr
	// DO_JUMP(JUMP_REPEAT_ONE_2, jump_repeat_one_2, pattern+pattern[0])
	jumpvalue, nextpattern, toplevel_ = JUMP_REPEAT_ONE_2, pattern+int(code[pattern]), ctx.toplevel
	goto do_jump
jump_repeat_one_2:
	pattern = ctx.pattern
	ptr = ctx.ptr
	if ret != 0 {
		if state.repeat != nil {
			MARK_POP_DISCARD(state, ctx.lastmark)
		}
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_SUCCESS
	}
	if state.repeat != nil {
		MARK_POP_KEEP(state, ctx.lastmark)
	}
	LASTMARK_RESTORE(state, ctx)

	ptr--
	ctx.count--
	goto repeat_one_general_while
repeat_one_general_end:
	if state.repeat != nil {
		MARK_POP_DISCARD(state, ctx.lastmark)
	}
	goto RETURN_FAILURE

TARGET_SRE_OP_MIN_REPEAT_ONE:
	/* match repeated sequence (minimizing regexp) */

	/* this operator only works if the repeated item is
	   exactly one character wide, and we're not already
	   collecting backtracking points.  for other cases,
	   use the MIN_REPEAT operator */

	/* <MIN_REPEAT_ONE> <skip> <1=min> <2=max> item <SUCCESS> tail */

	if int(code[pattern+1]) > end-ptr {
		goto RETURN_FAILURE /* cannot match */
	}

	state.ptr = ptr

	if code[pattern+1] == 0 {
		ctx.count = 0
	} else {
		/* count using pattern min as the maximum */
		ret = sre_ucs_count[T](ts, state, code[pattern+3:], int(code[pattern+1]))
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		ctx = DATA_STACK_LOOKUP_AT(state, ctx_pos)
		if ret < int(code[pattern+1]) {
			/* didn't match minimum number of times */
			goto RETURN_FAILURE
		}
		/* advance past minimum matches of repeat */
		ctx.count = ret
		ptr += ctx.count
	}

	if code[pattern+int(code[pattern])] == SRE_OP_SUCCESS &&
		!(ctx.toplevel != 0 &&
			((state.match_all != 0 && ptr != state.end) ||
				(state.must_advance != 0 && ptr == state.start))) {
		/* tail is empty.  we're finished */
		state.ptr = ptr
		goto RETURN_SUCCESS

	}
	/* general case */
	LASTMARK_SAVE(state, ctx)
	if state.repeat != nil {
		if j = MARK_PUSH(state, ctx.lastmark); j < 0 {
			return j
		}
	}

min_repeat_one_while:
	if !(int(code[pattern+2]) == int(SRE_MAXREPEAT) ||
		ctx.count <= int(code[pattern+2])) {
		goto min_repeat_one_end
	}
	// orochi: as in REPEAT_ONE, positions where the tail cannot match are
	// skipped, as long as the item matches there.
	p = pattern + int(code[pattern])
	for code[p] == SRE_OP_MARK {
		p += 2
	}
	if op = code[p]; op == SRE_OP_LITERAL || op == SRE_OP_IN && code[p+2] == SRE_OP_SET {
		e = end - ptr
		if int(code[pattern+2]) != int(SRE_MAXREPEAT) {
			e = min(e, int(code[pattern+2])-ctx.count)
		}
		j = sre_ucs_tail_forward(state, code[p:], code[pattern+3:], data, ptr, e)
		ptr += j
		ctx.count += j
		if j >= 0x1000 && PyErr_CheckSignals(ts) != 0 {
			return SRE_ERROR_INTERRUPTED
		}
	}
	state.ptr = ptr
	// DO_JUMP(JUMP_MIN_REPEAT_ONE, jump_min_repeat_one, pattern+pattern[0])
	jumpvalue, nextpattern, toplevel_ = JUMP_MIN_REPEAT_ONE, pattern+int(code[pattern]), ctx.toplevel
	goto do_jump
jump_min_repeat_one:
	pattern = ctx.pattern
	ptr = ctx.ptr
	if ret != 0 {
		if state.repeat != nil {
			MARK_POP_DISCARD(state, ctx.lastmark)
		}
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_SUCCESS
	}
	if state.repeat != nil {
		MARK_POP_KEEP(state, ctx.lastmark)
	}
	LASTMARK_RESTORE(state, ctx)

	state.ptr = ptr
	ret = sre_ucs_count[T](ts, state, code[pattern+3:], 1)
	if ret < 0 { // RETURN_ON_ERROR(ret)
		return ret
	}
	ctx = DATA_STACK_LOOKUP_AT(state, ctx_pos)
	if ret == 0 {
		goto min_repeat_one_end // break
	}
	// assert(ret == 1);
	ptr++
	ctx.count++
	goto min_repeat_one_while
min_repeat_one_end:
	if state.repeat != nil {
		MARK_POP_DISCARD(state, ctx.lastmark)
	}
	goto RETURN_FAILURE

TARGET_SRE_OP_POSSESSIVE_REPEAT_ONE:
	/* match repeated sequence (maximizing regexp) without
	   backtracking */

	/* this operator only works if the repeated item is
	   exactly one character wide, and we're not already
	   collecting backtracking points.  for other cases,
	   use the MAX_REPEAT operator */

	/* <POSSESSIVE_REPEAT_ONE> <skip> <1=min> <2=max> item <SUCCESS>
	   tail */

	if ptr+int(code[pattern+1]) > end {
		goto RETURN_FAILURE /* cannot match */
	}

	state.ptr = ptr

	ret = sre_ucs_count[T](ts, state, code[pattern+3:], int(code[pattern+2]))
	if ret < 0 { // RETURN_ON_ERROR(ret)
		return ret
	}
	ctx = DATA_STACK_LOOKUP_AT(state, ctx_pos)
	ctx.count = ret
	ptr += ctx.count

	/* when we arrive here, count contains the number of
	   matches, and ptr points to the tail of the target
	   string.  check if the rest of the pattern matches,
	   and fail if not. */

	/* Test for not enough repetitions in match */
	if ctx.count < int(code[pattern+1]) {
		goto RETURN_FAILURE
	}

	/* Update the pattern to point to the next op code */
	pattern += int(code[pattern])

	/* Let the tail be evaluated separately and consider this
	   match successful. */
	if code[pattern] == SRE_OP_SUCCESS &&
		ptr == state.end &&
		!(ctx.toplevel != 0 && state.must_advance != 0 && ptr == state.start) {
		/* tail is empty.  we're finished */
		state.ptr = ptr
		goto RETURN_SUCCESS
	}

	/* Attempt to match the rest of the string */
	goto dispatch

TARGET_SRE_OP_REPEAT:
	/* create repeat context.  all the hard work is done
	   by the UNTIL operator (MAX_UNTIL, MIN_UNTIL) */
	/* <REPEAT> <skip> <1=min> <2=max>
	   <3=repeat_index> item <UNTIL> tail */

	/* install new repeat context */
	ctx.rep = repeat_pool_malloc(state)
	ctx.rep.count = -1
	ctx.rep.pattern = pattern
	ctx.rep.prev = state.repeat
	ctx.rep.last_ptr = -1
	state.repeat = ctx.rep

	state.ptr = ptr
	// DO_JUMP(JUMP_REPEAT, jump_repeat, pattern+pattern[0])
	jumpvalue, nextpattern, toplevel_ = JUMP_REPEAT, pattern+int(code[pattern]), ctx.toplevel
	goto do_jump
jump_repeat:
	pattern = ctx.pattern
	ptr = ctx.ptr
	state.repeat = ctx.rep.prev
	repeat_pool_free(state, ctx.rep)

	if ret != 0 {
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_SUCCESS
	}
	goto RETURN_FAILURE

TARGET_SRE_OP_MAX_UNTIL:
	/* maximizing repeat */
	/* <REPEAT> <skip> <1=min> <2=max> item <MAX_UNTIL> tail */

	/* FIXME: we probably need to deal with zero-width
	   matches in here... */

	ctx.rep = state.repeat
	if ctx.rep == nil {
		return SRE_ERROR_STATE // RETURN_ERROR
	}

	state.ptr = ptr

	ctx.count = ctx.rep.count + 1

	if ctx.count < int(code[ctx.rep.pattern+1]) {
		/* not enough matches */
		ctx.rep.count = ctx.count
		// DO_JUMP(JUMP_MAX_UNTIL_1, jump_max_until_1, ctx->u.rep->pattern+3)
		jumpvalue, nextpattern, toplevel_ = JUMP_MAX_UNTIL_1, ctx.rep.pattern+3, ctx.toplevel
		goto do_jump
	}

	if (ctx.count < int(code[ctx.rep.pattern+2]) ||
		code[ctx.rep.pattern+2] == SRE_MAXREPEAT) &&
		state.ptr != ctx.rep.last_ptr {
		/* we may have enough matches, but if we can
		   match another item, do so */
		ctx.rep.count = ctx.count
		LASTMARK_SAVE(state, ctx)
		if j = MARK_PUSH(state, ctx.lastmark); j < 0 {
			return j
		}
		/* zero-width match protection */
		if j = LAST_PTR_PUSH(state, ctx); j < 0 {
			return j
		}
		ctx.rep.last_ptr = state.ptr
		// DO_JUMP(JUMP_MAX_UNTIL_2, jump_max_until_2, ctx->u.rep->pattern+3)
		jumpvalue, nextpattern, toplevel_ = JUMP_MAX_UNTIL_2, ctx.rep.pattern+3, ctx.toplevel
		goto do_jump
	}
	goto max_until_tail
jump_max_until_1:
	pattern = ctx.pattern
	ptr = ctx.ptr
	if ret != 0 {
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_SUCCESS
	}
	ctx.rep.count = ctx.count - 1
	state.ptr = ptr
	goto RETURN_FAILURE
jump_max_until_2:
	pattern = ctx.pattern
	ptr = ctx.ptr
	LAST_PTR_POP(state, ctx)
	if ret != 0 {
		MARK_POP_DISCARD(state, ctx.lastmark)
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_SUCCESS
	}
	MARK_POP(state, ctx.lastmark)
	LASTMARK_RESTORE(state, ctx)
	ctx.rep.count = ctx.count - 1
	state.ptr = ptr

max_until_tail:
	/* cannot match more repeated items here.  make sure the
	   tail matches */
	state.repeat = ctx.rep.prev
	// DO_JUMP(JUMP_MAX_UNTIL_3, jump_max_until_3, pattern)
	jumpvalue, nextpattern, toplevel_ = JUMP_MAX_UNTIL_3, pattern, ctx.toplevel
	goto do_jump
jump_max_until_3:
	pattern = ctx.pattern
	ptr = ctx.ptr
	state.repeat = ctx.rep // restore repeat before return

	// RETURN_ON_SUCCESS(ret)
	if ret < 0 {
		return ret
	}
	if ret > 0 {
		goto RETURN_SUCCESS
	}
	state.ptr = ptr
	goto RETURN_FAILURE

TARGET_SRE_OP_MIN_UNTIL:
	/* minimizing repeat */
	/* <REPEAT> <skip> <1=min> <2=max> item <MIN_UNTIL> tail */

	ctx.rep = state.repeat
	if ctx.rep == nil {
		return SRE_ERROR_STATE // RETURN_ERROR
	}

	state.ptr = ptr

	ctx.count = ctx.rep.count + 1

	if ctx.count < int(code[ctx.rep.pattern+1]) {
		/* not enough matches */
		ctx.rep.count = ctx.count
		// DO_JUMP(JUMP_MIN_UNTIL_1, jump_min_until_1, ctx->u.rep->pattern+3)
		jumpvalue, nextpattern, toplevel_ = JUMP_MIN_UNTIL_1, ctx.rep.pattern+3, ctx.toplevel
		goto do_jump
	}

	/* see if the tail matches */
	state.repeat = ctx.rep.prev

	LASTMARK_SAVE(state, ctx)
	if state.repeat != nil {
		if j = MARK_PUSH(state, ctx.lastmark); j < 0 {
			return j
		}
	}

	// DO_JUMP(JUMP_MIN_UNTIL_2, jump_min_until_2, pattern)
	jumpvalue, nextpattern, toplevel_ = JUMP_MIN_UNTIL_2, pattern, ctx.toplevel
	goto do_jump
jump_min_until_1:
	pattern = ctx.pattern
	ptr = ctx.ptr
	if ret != 0 {
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_SUCCESS
	}
	ctx.rep.count = ctx.count - 1
	state.ptr = ptr
	goto RETURN_FAILURE
jump_min_until_2:
	pattern = ctx.pattern
	ptr = ctx.ptr
	repeat_of_tail = state.repeat
	state.repeat = ctx.rep // restore repeat before return

	if ret != 0 {
		if repeat_of_tail != nil {
			MARK_POP_DISCARD(state, ctx.lastmark)
		}
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_SUCCESS
	}
	if repeat_of_tail != nil {
		MARK_POP(state, ctx.lastmark)
	}
	LASTMARK_RESTORE(state, ctx)

	state.ptr = ptr

	if (ctx.count >= int(code[ctx.rep.pattern+2]) &&
		code[ctx.rep.pattern+2] != SRE_MAXREPEAT) ||
		state.ptr == ctx.rep.last_ptr {
		goto RETURN_FAILURE
	}

	ctx.rep.count = ctx.count
	/* zero-width match protection */
	if j = LAST_PTR_PUSH(state, ctx); j < 0 {
		return j
	}
	ctx.rep.last_ptr = state.ptr
	// DO_JUMP(JUMP_MIN_UNTIL_3, jump_min_until_3, ctx->u.rep->pattern+3)
	jumpvalue, nextpattern, toplevel_ = JUMP_MIN_UNTIL_3, ctx.rep.pattern+3, ctx.toplevel
	goto do_jump
jump_min_until_3:
	pattern = ctx.pattern
	ptr = ctx.ptr
	LAST_PTR_POP(state, ctx)
	if ret != 0 {
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_SUCCESS
	}
	ctx.rep.count = ctx.count - 1
	state.ptr = ptr
	goto RETURN_FAILURE

TARGET_SRE_OP_POSSESSIVE_REPEAT:
	/* create possessive repeat contexts. */
	/* <POSSESSIVE_REPEAT> <skip> <1=min> <2=max> pattern
	   <SUCCESS> tail */

	/* Set the global Input pointer to this context's Input
	   pointer */
	state.ptr = ptr

	/* Set state->repeat to non-NULL */
	ctx.rep = repeat_pool_malloc(state)
	ctx.rep.count = -1
	ctx.rep.pattern = -1
	ctx.rep.prev = state.repeat
	ctx.rep.last_ptr = -1
	state.repeat = ctx.rep

	/* Initialize Count to 0 */
	ctx.count = 0

	/* Check for minimum required matches. */
poss_repeat_min_while:
	if ctx.count >= int(code[pattern+1]) {
		goto poss_repeat_min_end
	}
	/* not enough matches */
	// DO_JUMP0(JUMP_POSS_REPEAT_1, jump_poss_repeat_1, &pattern[3])
	jumpvalue, nextpattern, toplevel_ = JUMP_POSS_REPEAT_1, pattern+3, 0
	goto do_jump
jump_poss_repeat_1:
	pattern = ctx.pattern
	ptr = ctx.ptr
	if ret != 0 {
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		ctx.count++
	} else {
		state.ptr = ptr
		/* Restore state->repeat */
		state.repeat = ctx.rep.prev
		repeat_pool_free(state, ctx.rep)
		goto RETURN_FAILURE
	}
	goto poss_repeat_min_while
poss_repeat_min_end:

	/* Clear the context's Input stream pointer so that it
	   doesn't match the global state so that the while loop can
	   be entered. */
	ptr = -1

	/* Keep trying to parse the <pattern> sub-pattern until the
	   end is reached, creating a new context each time. */
poss_repeat_while:
	if !((ctx.count < int(code[pattern+2]) ||
		int(code[pattern+2]) == int(SRE_MAXREPEAT)) &&
		state.ptr != ptr) {
		goto poss_repeat_end
	}
	/* Save the Capture Group Marker state into the current
	   Context and back up the current highest number
	   Capture Group marker. */
	LASTMARK_SAVE(state, ctx)
	if j = MARK_PUSH(state, ctx.lastmark); j < 0 {
		return j
	}

	/* zero-width match protection */
	/* Set the context's Input Stream pointer to be the
	   current Input Stream pointer from the global
	   state.  When the loop reaches the next iteration,
	   the context will then store the last known good
	   position with the global state holding the Input
	   Input Stream position that has been updated with
	   the most recent match.  Thus, if state's Input
	   stream remains the same as the one stored in the
	   current Context, we know we have successfully
	   matched an empty string and that all subsequent
	   matches will also be the empty string until the
	   maximum number of matches are counted, and because
	   of this, we could immediately stop at that point and
	   consider this match successful. */
	ptr = state.ptr

	/* We have not reached the maximin matches, so try to
	   match once more. */
	// DO_JUMP0(JUMP_POSS_REPEAT_2, jump_poss_repeat_2, &pattern[3])
	jumpvalue, nextpattern, toplevel_ = JUMP_POSS_REPEAT_2, pattern+3, 0
	goto do_jump
jump_poss_repeat_2:
	pattern = ctx.pattern
	ptr = ctx.ptr

	/* Check to see if the last attempted match
	   succeeded. */
	if ret != 0 {
		/* Drop the saved highest number Capture Group
		   marker saved above and use the newly updated
		   value. */
		MARK_POP_DISCARD(state, ctx.lastmark)
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}

		/* Success, increment the count. */
		ctx.count++
	} else {
		/* Last attempted match failed. */
		/* Restore the previously saved highest number
		   Capture Group marker since the last iteration
		   did not match, then restore that to the global
		   state. */
		MARK_POP(state, ctx.lastmark)
		LASTMARK_RESTORE(state, ctx)

		/* Restore the global Input Stream pointer
		   since it can change after jumps. */
		state.ptr = ptr

		/* We have sufficient matches, so exit loop. */
		goto poss_repeat_end // break
	}
	goto poss_repeat_while
poss_repeat_end:

	/* Restore state->repeat */
	state.repeat = ctx.rep.prev
	repeat_pool_free(state, ctx.rep)

	/* Evaluate Tail */
	/* Jump to end of pattern indicated by skip, and then skip
	   the SUCCESS op code that follows it. */
	pattern += int(code[pattern]) + 1
	ptr = state.ptr
	goto dispatch

TARGET_SRE_OP_ATOMIC_GROUP:
	/* Atomic Group Sub Pattern */
	/* <ATOMIC_GROUP> <skip> pattern <SUCCESS> tail */

	/* Set the global Input pointer to this context's Input
	   pointer */
	state.ptr = ptr

	/* Evaluate the Atomic Group in a new context, terminating
	   when the end of the group, represented by a SUCCESS op
	   code, is reached. */
	/* Group Pattern begins at an offset of 1 code. */
	// DO_JUMP0(JUMP_ATOMIC_GROUP, jump_atomic_group, &pattern[1])
	jumpvalue, nextpattern, toplevel_ = JUMP_ATOMIC_GROUP, pattern+1, 0
	goto do_jump
jump_atomic_group:
	pattern = ctx.pattern
	ptr = ctx.ptr

	/* Test Exit Condition */
	if ret < 0 { // RETURN_ON_ERROR(ret)
		return ret
	}

	if ret == 0 {
		/* Atomic Group failed to Match. */
		state.ptr = ptr
		goto RETURN_FAILURE
	}

	/* Evaluate Tail */
	/* Jump to end of pattern indicated by skip, and then skip
	   the SUCCESS op code that follows it. */
	pattern += int(code[pattern])
	ptr = state.ptr
	goto dispatch

TARGET_SRE_OP_GROUPREF:
	/* match backreference */
	groupref = int(code[pattern]) * 2
	if groupref >= state.lastmark {
		goto RETURN_FAILURE
	} else {
		p = state.mark[groupref]
		e = state.mark[groupref+1]
		if p == -1 || e == -1 || e < p {
			goto RETURN_FAILURE
		}
		for p < e {
			if ptr >= end || data[ptr] != data[p] {
				goto RETURN_FAILURE
			}
			p++
			ptr++
		}
	}
	pattern++
	goto dispatch

TARGET_SRE_OP_GROUPREF_IGNORE:
	/* match backreference */
	groupref = int(code[pattern]) * 2
	if groupref >= state.lastmark {
		goto RETURN_FAILURE
	} else {
		p = state.mark[groupref]
		e = state.mark[groupref+1]
		if p == -1 || e == -1 || e < p {
			goto RETURN_FAILURE
		}
		for p < e {
			if ptr >= end ||
				sre_lower_ascii(uint32(data[ptr])) != sre_lower_ascii(uint32(data[p])) {
				goto RETURN_FAILURE
			}
			p++
			ptr++
		}
	}
	pattern++
	goto dispatch

TARGET_SRE_OP_GROUPREF_UNI_IGNORE:
	/* match backreference */
	groupref = int(code[pattern]) * 2
	if groupref >= state.lastmark {
		goto RETURN_FAILURE
	} else {
		p = state.mark[groupref]
		e = state.mark[groupref+1]
		if p == -1 || e == -1 || e < p {
			goto RETURN_FAILURE
		}
		for p < e {
			if ptr >= end ||
				sre_lower_unicode(uint32(data[ptr])) != sre_lower_unicode(uint32(data[p])) {
				goto RETURN_FAILURE
			}
			p++
			ptr++
		}
	}
	pattern++
	goto dispatch

TARGET_SRE_OP_GROUPREF_LOC_IGNORE:
	/* match backreference */
	groupref = int(code[pattern]) * 2
	if groupref >= state.lastmark {
		goto RETURN_FAILURE
	} else {
		p = state.mark[groupref]
		e = state.mark[groupref+1]
		if p == -1 || e == -1 || e < p {
			goto RETURN_FAILURE
		}
		for p < e {
			if ptr >= end ||
				sre_lower_locale(state, uint32(data[ptr])) != sre_lower_locale(state, uint32(data[p])) {
				goto RETURN_FAILURE
			}
			p++
			ptr++
		}
	}
	pattern++
	goto dispatch

TARGET_SRE_OP_GROUPREF_EXISTS:
	/* <GROUPREF_EXISTS> <group> <skip> codeyes <JUMP> codeno ... */
	groupref = int(code[pattern]) * 2
	if groupref >= state.lastmark {
		pattern += int(code[pattern+1])
		goto dispatch
	} else {
		p = state.mark[groupref]
		e = state.mark[groupref+1]
		if p == -1 || e == -1 || e < p {
			pattern += int(code[pattern+1])
			goto dispatch
		}
	}
	pattern += 2
	goto dispatch

TARGET_SRE_OP_ASSERT:
	/* assert subpattern */
	/* <ASSERT> <skip> <back> <pattern> */
	if uint(ptr) < uint(code[pattern+1]) { // (uintptr_t)(ptr - state->beginning) < pattern[1]
		goto RETURN_FAILURE
	}
	state.ptr = ptr - int(code[pattern+1])
	// DO_JUMP0(JUMP_ASSERT, jump_assert, pattern+2)
	jumpvalue, nextpattern, toplevel_ = JUMP_ASSERT, pattern+2, 0
	goto do_jump
jump_assert:
	pattern = ctx.pattern
	ptr = ctx.ptr
	// RETURN_ON_FAILURE(ret)
	if ret < 0 {
		return ret
	}
	if ret == 0 {
		goto RETURN_FAILURE
	}
	pattern += int(code[pattern])
	goto dispatch

TARGET_SRE_OP_ASSERT_NOT:
	/* assert not subpattern */
	/* <ASSERT_NOT> <skip> <back> <pattern> */
	if uint(ptr) >= uint(code[pattern+1]) { // (uintptr_t)(ptr - state->beginning) >= pattern[1]
		state.ptr = ptr - int(code[pattern+1])
		LASTMARK_SAVE(state, ctx)
		if state.repeat != nil {
			if j = MARK_PUSH(state, ctx.lastmark); j < 0 {
				return j
			}
		}

		// DO_JUMP0(JUMP_ASSERT_NOT, jump_assert_not, pattern+2)
		jumpvalue, nextpattern, toplevel_ = JUMP_ASSERT_NOT, pattern+2, 0
		goto do_jump
	}
	goto assert_not_end
jump_assert_not:
	pattern = ctx.pattern
	ptr = ctx.ptr
	if ret != 0 {
		if state.repeat != nil {
			MARK_POP_DISCARD(state, ctx.lastmark)
		}
		if ret < 0 { // RETURN_ON_ERROR(ret)
			return ret
		}
		goto RETURN_FAILURE
	}
	if state.repeat != nil {
		MARK_POP(state, ctx.lastmark)
	}
	LASTMARK_RESTORE(state, ctx)
assert_not_end:
	pattern += int(code[pattern])
	goto dispatch

TARGET_SRE_OP_FAILURE:
	/* immediate failure */
	goto RETURN_FAILURE

	// Also any unused opcodes:
TARGET_SRE_OP_RANGE_UNI_IGNORE:
TARGET_SRE_OP_SUBPATTERN:
TARGET_SRE_OP_RANGE:
TARGET_SRE_OP_NEGATE:
TARGET_SRE_OP_BIGCHARSET:
TARGET_SRE_OP_CHARSET:
	return SRE_ERROR_ILLEGAL // RETURN_ERROR

RETURN_FAILURE:
	ret = 0
	goto exit
RETURN_SUCCESS:
	ret = 1
	goto exit

exit:
	ctx_pos = ctx.last_ctx_pos
	jump = ctx.jump
	DATA_STACK_POP_DISCARD_CONTEXT(state) // DATA_POP_DISCARD(ctx)
	if ctx_pos == -1 {
		state.sigcount = sigcount
		return ret
	}
	ctx = DATA_STACK_LOOKUP_AT(state, ctx_pos)

	switch jump {
	case JUMP_MAX_UNTIL_2:
		goto jump_max_until_2
	case JUMP_MAX_UNTIL_3:
		goto jump_max_until_3
	case JUMP_MIN_UNTIL_2:
		goto jump_min_until_2
	case JUMP_MIN_UNTIL_3:
		goto jump_min_until_3
	case JUMP_BRANCH:
		goto jump_branch
	case JUMP_MAX_UNTIL_1:
		goto jump_max_until_1
	case JUMP_MIN_UNTIL_1:
		goto jump_min_until_1
	case JUMP_POSS_REPEAT_1:
		goto jump_poss_repeat_1
	case JUMP_POSS_REPEAT_2:
		goto jump_poss_repeat_2
	case JUMP_REPEAT:
		goto jump_repeat
	case JUMP_REPEAT_ONE_1:
		goto jump_repeat_one_1
	case JUMP_REPEAT_ONE_2:
		goto jump_repeat_one_2
	case JUMP_MIN_REPEAT_ONE:
		goto jump_min_repeat_one
	case JUMP_ATOMIC_GROUP:
		goto jump_atomic_group
	case JUMP_ASSERT:
		goto jump_assert
	case JUMP_ASSERT_NOT:
		goto jump_assert_not
	case JUMP_NONE:
	}

	return ret /* should never get here */
}

/* need to reset capturing groups between two SRE(match) callings in loops */

// RESET_CAPTURE_GROUP resets the capturing groups of state.
func RESET_CAPTURE_GROUP(state *SRE_STATE) {
	state.lastmark = -1
	state.lastindex = -1
}

// sre_ucs_search searches the string of state for the pattern pattern
// from state->start (SRE(search): sre_ucs1_search, sre_ucs2_search and
// sre_ucs4_search).
func sre_ucs_search[T ucs](ts *ThreadState, state *SRE_STATE, pattern []SRE_CODE) int {
	data := sre_chars[T](state)
	ptr := state.start
	end := state.end
	status := 0
	prefix_len := 0
	prefix_skip := 0
	var prefix, charset, overlap []SRE_CODE
	flags := 0

	if ptr > end {
		return 0
	}

	if pattern[0] == SRE_OP_INFO {
		/* optimization info block */
		/* <INFO> <1=skip> <2=flags> <3=min> <4=max> <5=prefix info>  */

		flags = int(pattern[2])

		if pattern[3] != 0 && uint(end-ptr) < uint(pattern[3]) {
			return 0
		}
		if pattern[3] > 1 {
			/* adjust end point (but make sure we leave at least one
			   character in there, so literal search will work) */
			end -= int(pattern[3]) - 1
			if end <= ptr {
				end = ptr
			}
		}

		if flags&SRE_INFO_PREFIX != 0 {
			/* pattern starts with a known prefix */
			/* <length> <skip> <prefix data> <overlap data> */
			prefix_len = int(pattern[5])
			prefix_skip = int(pattern[6])
			prefix = pattern[7:]
			// orochi: C points overlap before prefix when prefix_len is
			// 0, and never reads it then.
			if prefix_len > 0 {
				overlap = prefix[prefix_len-1:]
			}
		} else if flags&SRE_INFO_CHARSET != 0 {
			/* pattern starts with a character from a known set */
			/* <charset> */
			charset = pattern[5:]
		}

		pattern = pattern[1+pattern[1]:]
	}

	if prefix_len == 1 {
		/* pattern starts with a literal character */
		c := T(prefix[0])
		// #if SIZEOF_SRE_CHAR < 4 (see sre_ucs_count)
		if SRE_CODE(c) != prefix[0] {
			return 0 /* literal can't match: doesn't fit in char width */
		}
		end = state.end
		state.must_advance = 0
		for ptr < end {
			// while (*ptr != c) ptr++
			win := data[ptr:end]
			i := sre_index(win, c)
			if i == len(win) {
				return 0
			}
			ptr += i
			state.start = ptr
			state.ptr = ptr + prefix_skip
			if flags&SRE_INFO_LITERAL != 0 {
				return 1 /* we got all of it */
			}
			status = sre_ucs_match[T](ts, state, pattern[2*prefix_skip:], 0)
			if status != 0 {
				return status
			}
			ptr++
			RESET_CAPTURE_GROUP(state)
		}
		return 0
	}

	if prefix_len > 1 {
		/* pattern starts with a known prefix.  use the overlap
		   table to skip forward as fast as we possibly can */
		i := 0

		end = state.end
		if prefix_len > end-ptr {
			return 0
		}
		// #if SIZEOF_SRE_CHAR < 4 (see sre_ucs_count)
		for i = 0; i < prefix_len; i++ {
			if SRE_CODE(T(prefix[i])) != prefix[i] {
				return 0 /* literal can't match: doesn't fit in char width */
			}
		}
		for ptr < end {
			c := T(prefix[0])
			// while (*ptr++ != c)
			win := data[ptr:end]
			i := sre_index(win, c)
			if i == len(win) {
				return 0
			}
			ptr += i + 1
			if ptr >= end {
				return 0
			}

			i = 1
			state.must_advance = 0
			// do { ... } while (i != 0): a continue evaluates the
			// condition, as C's does.
			for do := true; do; do = i != 0 {
				if data[ptr] == T(prefix[i]) {
					i++
					if i != prefix_len {
						ptr++
						if ptr >= end {
							return 0
						}
						continue
					}
					/* found a potential match */
					state.start = ptr - (prefix_len - 1)
					state.ptr = ptr - (prefix_len - prefix_skip - 1)
					if flags&SRE_INFO_LITERAL != 0 {
						return 1 /* we got all of it */
					}
					status = sre_ucs_match[T](ts, state, pattern[2*prefix_skip:], 0)
					if status != 0 {
						return status
					}
					/* close but no cigar -- try again */
					ptr++
					if ptr >= end {
						return 0
					}
					RESET_CAPTURE_GROUP(state)
				}
				i = int(overlap[i])
			}
		}
		return 0
	}

	if charset != nil {
		/* pattern starts with a character from a known set */
		end = state.end
		state.must_advance = 0
		for {
			ptr = sre_ucs_charset_find(state, charset, data, ptr, end)
			if ptr >= end {
				return 0
			}
			state.start = ptr
			state.ptr = ptr
			status = sre_ucs_match[T](ts, state, pattern, 0)
			if status != 0 {
				break
			}
			ptr++
			RESET_CAPTURE_GROUP(state)
		}
	} else {
		/* general case */
		// assert(ptr <= end);
		state.start = ptr
		state.ptr = ptr
		status = sre_ucs_match[T](ts, state, pattern, 1)
		state.must_advance = 0
		if status == 0 && pattern[0] == SRE_OP_AT &&
			(pattern[1] == SRE_AT_BEGINNING ||
				pattern[1] == SRE_AT_BEGINNING_STRING) {
			ptr = end
			state.start = ptr
			state.ptr = ptr
			return 0
		}
		for status == 0 && ptr < end {
			ptr++
			RESET_CAPTURE_GROUP(state)
			state.start = ptr
			state.ptr = ptr
			status = sre_ucs_match[T](ts, state, pattern, 0)
		}
	}

	return status
}
