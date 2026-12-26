// Translates Modules/_sre/sre.c of CPython 3.15.3 with Modules/_sre/sre.h,
// Modules/_sre/sre_constants.h and Modules/_sre/clinic/sre.c.h: the
// built-in module _sre, the regular expression engine that the re module
// builds on. The matching engine that sre.c includes three times,
// Modules/_sre/sre_lib.h (with sre_targets.h), is sre_lib.go; the C
// library's character classes that the locale predicates read are
// sre_ctype.go (darwin and linux) and sre_ctype_other.go.
//
// orochi: how this differs from CPython:
//   - The types of the module (re.Pattern, re.Match, _sre.SRE_Scanner and
//     _sre.SRE_Template) are static types, shared by all interpreters
//     (registerStaticType), with CPython's names, slots, flags, sizes and
//     docstrings. CPython 3.15 makes them heap types per module object with
//     PyType_FromModuleAndSpec. They stand for those heap types (see
//     specSlots of TypeObject): Python code sees the __flags__ and the
//     __module__ of heap types, but every _sre module object of every
//     interpreter has the same types. The member __weaklistoffset__ of
//     re.Pattern, which PyType_FromMetaclass takes as tp_weaklistoffset and
//     removes from the type's dict, is that field of the static type (C's
//     offset; the layout has Go's).
//   - The module state (_sremodulestate) is one per interpreter, made when
//     it is first needed (by sre_exec, or by a method, whose static type
//     cannot lead to the module that C's PyType_GetModule finds:
//     get_sre_module_state_by_class). So the _sre module objects of an
//     interpreter (after del sys.modules['_sre']) share the cached
//     re._compile_template, where CPython keeps one per module object.
//   - The string that a state matches is a []byte (state.beginning), which
//     the engine views as code units of the state's size, and the pointers
//     into it are indices of code units, with -1 for NULL (see
//     sre_lib.go); STATE_OFFSET returns the index. getstring returns the
//     data as a slice, which is nil for an empty str or buffer, so it
//     returns whether it succeeded too, and a Py_buffer holds an exported
//     buffer when its Obj is set (C tests buf, which an empty slice cannot
//     tell). getstring's check that the data of a buffer is not NULL
//     (ValueError "Buffer is NULL") is gone: no buffer of orochi has a
//     length without memory.
//   - The C library's LC_CTYPE locale, which sre_isalnum, sre_tolower and
//     sre_toupper read, is the run's in orochi (libc_current_ctype in
//     fileutils.go): sre_match and sre_search put it in the state
//     (state.ctype), so those three functions, the macros SRE_LOC_IS_ALNUM
//     and SRE_LOC_IS_WORD and the functions sre_lower_locale,
//     sre_upper_locale, sre_category and char_loc_ignore, which call them,
//     take the state. sre_ctype.go says which locales are modelled.
//   - The data stack is two Go slices and a first context embedded in the
//     state (see SRE_STATE), which append grows;
//     data_stack_grow counts its size in C's bytes and fails with
//     SRE_ERROR_MEMORY where the size passes allocTooLarge's bound, as C's
//     realloc fails. The marks of a state and of a match are Go slices
//     that state_init and pattern_new_match make, raising MemoryError past
//     that bound as C's allocations do when they fail.
//   - The SRE_REPEAT structures are Go values that the collector frees:
//     repeat_pool_clear only clears the pool (Go allocations do not fail),
//     and the SRE_ERROR_MEMORY of a repeat that cannot be allocated is
//     gone.
//   - Nothing frees an object in orochi (DESIGN.md, Finalization), so
//     scanner_dealloc, which calls state_fini for the state of a scanner
//     in C, has no counterpart. CPython releases the buffer of the string
//     of a scanner there, so at once for the scanner of a finditer() that
//     is exhausted and dropped; orochi releases it when the scanner is
//     exhausted, where its match and search set state->start to NULL,
//     after which they return None without reading the string
//     (PyBuffer_Release clears the view, so a later state_fini does not
//     release it again). So a scanner that is exhausted but still
//     referenced holds the export in CPython and not in orochi. The buffer
//     of a scanner dropped before it is exhausted (a finditer() loop left
//     with break) is released once Go's collector finds the scanner, or
//     when the exporter needs it back (memoryview_exports.go).
//   - Reference counting, GC traversal and clearing (pattern_traverse,
//     pattern_clear, match_traverse, match_clear, scanner_traverse,
//     scanner_clear, template_traverse, template_clear), the deallocators,
//     the module's traverse, clear and free functions, critical sections
//     and the free-threaded build's atomics disappear. So do the tracing of
//     VERBOSE (TRACE, INIT_TRACE) and VVERBOSE (VTRACE), which CPython
//     builds without, and the Py_DEBUG code (_fail_after, and the fields
//     fail_after_count and fail_after_exc of the pattern and the state).
//   - The static names copyright and _functions are sre_copyright and
//     _sre_functions: package vm holds every module.

package vm

import (
	"bytes"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unsafe"
)

/*
 * Secret Labs' Regular Expression Engine
 *
 * regular expression matching engine
 *
 * partial history:
 * 1999-10-24 fl   created (based on existing template matcher code)
 * 2000-03-06 fl   first alpha, sort of
 * 2000-08-01 fl   fixes for 1.6b1
 * 2000-08-07 fl   use PyOS_CheckStack() if available
 * 2000-09-20 fl   added expand method
 * 2001-03-20 fl   lots of fixes for 2.1b2
 * 2001-04-15 fl   export copyright as Python attribute, not global
 * 2001-04-28 fl   added __copy__ methods (work in progress)
 * 2001-05-14 fl   fixes for 1.5.2 compatibility
 * 2001-07-01 fl   added BIGCHARSET support (from Martin von Loewis)
 * 2001-10-18 fl   fixed group reset issue (from Matthew Mueller)
 * 2001-10-20 fl   added split primitive; re-enable unicode for 1.6/2.0/2.1
 * 2001-10-21 fl   added sub/subn primitive
 * 2001-10-24 fl   added finditer primitive (for 2.2 only)
 * 2001-12-07 fl   fixed memory leak in sub/subn (Guido van Rossum)
 * 2002-11-09 fl   fixed empty sub/subn return type
 * 2003-04-18 mvl  fully support 4-byte codes
 * 2003-10-17 gn   implemented non recursive scheme
 * 2013-02-04 mrab added fullmatch primitive
 *
 * Copyright (c) 1997-2001 by Secret Labs AB.  All rights reserved.
 *
 * This version of the SRE library can be redistributed under CNRI's
 * Python 1.6 license.  For any other use, please contact Secret Labs
 * AB (info@pythonware.com).
 *
 * Portions of this engine have been developed in cooperation with
 * CNRI.  Hewlett-Packard provided funding for 1.6 integration and
 * other compatibility work.
 */

const sre_copyright = " SRE 2.2.2 Copyright (c) 1997-2002 by Secret Labs AB "

/* sre_constants.h: auto-generated by Tools/build/generate_sre_constants.py
   from Lib/re/_constants.py. */

const SRE_MAGIC = 20230612

const (
	SRE_OP_FAILURE                = 0
	SRE_OP_SUCCESS                = 1
	SRE_OP_ANY                    = 2
	SRE_OP_ANY_ALL                = 3
	SRE_OP_ASSERT                 = 4
	SRE_OP_ASSERT_NOT             = 5
	SRE_OP_AT                     = 6
	SRE_OP_BRANCH                 = 7
	SRE_OP_CATEGORY               = 8
	SRE_OP_CHARSET                = 9
	SRE_OP_BIGCHARSET             = 10
	SRE_OP_GROUPREF               = 11
	SRE_OP_GROUPREF_EXISTS        = 12
	SRE_OP_IN                     = 13
	SRE_OP_INFO                   = 14
	SRE_OP_JUMP                   = 15
	SRE_OP_LITERAL                = 16
	SRE_OP_MARK                   = 17
	SRE_OP_MAX_UNTIL              = 18
	SRE_OP_MIN_UNTIL              = 19
	SRE_OP_NOT_LITERAL            = 20
	SRE_OP_NEGATE                 = 21
	SRE_OP_RANGE                  = 22
	SRE_OP_REPEAT                 = 23
	SRE_OP_REPEAT_ONE             = 24
	SRE_OP_SUBPATTERN             = 25
	SRE_OP_MIN_REPEAT_ONE         = 26
	SRE_OP_ATOMIC_GROUP           = 27
	SRE_OP_POSSESSIVE_REPEAT      = 28
	SRE_OP_POSSESSIVE_REPEAT_ONE  = 29
	SRE_OP_GROUPREF_IGNORE        = 30
	SRE_OP_IN_IGNORE              = 31
	SRE_OP_LITERAL_IGNORE         = 32
	SRE_OP_NOT_LITERAL_IGNORE     = 33
	SRE_OP_GROUPREF_LOC_IGNORE    = 34
	SRE_OP_IN_LOC_IGNORE          = 35
	SRE_OP_LITERAL_LOC_IGNORE     = 36
	SRE_OP_NOT_LITERAL_LOC_IGNORE = 37
	SRE_OP_GROUPREF_UNI_IGNORE    = 38
	SRE_OP_IN_UNI_IGNORE          = 39
	SRE_OP_LITERAL_UNI_IGNORE     = 40
	SRE_OP_NOT_LITERAL_UNI_IGNORE = 41
	SRE_OP_RANGE_UNI_IGNORE       = 42
)

const (
	SRE_AT_BEGINNING        = 0
	SRE_AT_BEGINNING_LINE   = 1
	SRE_AT_BEGINNING_STRING = 2
	SRE_AT_BOUNDARY         = 3
	SRE_AT_NON_BOUNDARY     = 4
	SRE_AT_END              = 5
	SRE_AT_END_LINE         = 6
	SRE_AT_END_STRING       = 7
	SRE_AT_LOC_BOUNDARY     = 8
	SRE_AT_LOC_NON_BOUNDARY = 9
	SRE_AT_UNI_BOUNDARY     = 10
	SRE_AT_UNI_NON_BOUNDARY = 11
)

const (
	SRE_CATEGORY_DIGIT             = 0
	SRE_CATEGORY_NOT_DIGIT         = 1
	SRE_CATEGORY_SPACE             = 2
	SRE_CATEGORY_NOT_SPACE         = 3
	SRE_CATEGORY_WORD              = 4
	SRE_CATEGORY_NOT_WORD          = 5
	SRE_CATEGORY_LINEBREAK         = 6
	SRE_CATEGORY_NOT_LINEBREAK     = 7
	SRE_CATEGORY_LOC_WORD          = 8
	SRE_CATEGORY_LOC_NOT_WORD      = 9
	SRE_CATEGORY_UNI_DIGIT         = 10
	SRE_CATEGORY_UNI_NOT_DIGIT     = 11
	SRE_CATEGORY_UNI_SPACE         = 12
	SRE_CATEGORY_UNI_NOT_SPACE     = 13
	SRE_CATEGORY_UNI_WORD          = 14
	SRE_CATEGORY_UNI_NOT_WORD      = 15
	SRE_CATEGORY_UNI_LINEBREAK     = 16
	SRE_CATEGORY_UNI_NOT_LINEBREAK = 17
)

const (
	SRE_FLAG_IGNORECASE = 2
	SRE_FLAG_LOCALE     = 4
	SRE_FLAG_MULTILINE  = 8
	SRE_FLAG_DOTALL     = 16
	SRE_FLAG_UNICODE    = 32
	SRE_FLAG_VERBOSE    = 64
	SRE_FLAG_DEBUG      = 128
	SRE_FLAG_ASCII      = 256
)

const (
	SRE_INFO_PREFIX  = 1
	SRE_INFO_LITERAL = 2
	SRE_INFO_CHARSET = 4
)

/* sre.h */

// size of a code word (must be unsigned short or larger, and
// large enough to hold a UCS4 character)
type SRE_CODE = uint32

// sre_size_t_is_32 is 1 where size_t has 4 bytes, 0 where it has 8
// (SIZEOF_SIZE_T > 4).
const sre_size_t_is_32 = (64 - strconv.IntSize) / 32

// SRE_MAXREPEAT is ~(SRE_CODE)0, and (SRE_CODE)PY_SSIZE_T_MAX where size_t
// has 4 bytes; SRE_MAXGROUPS is (SRE_CODE)INT32_MAX / 2, and
// (SRE_CODE)PY_SSIZE_T_MAX / SIZEOF_VOID_P / 2 where size_t has 4 bytes.
const (
	SRE_MAXREPEAT = SRE_CODE(math.MaxUint32 >> sre_size_t_is_32)
	SRE_MAXGROUPS = SRE_CODE(math.MaxInt32 / 2 >> (2 * sre_size_t_is_32))
)

// SIZEOF_SRE_CODE is sizeof(SRE_CODE).
const SIZEOF_SRE_CODE = 4

// PatternObject is a compiled pattern: re.Pattern.
type PatternObject struct {
	Object
	groups     int   /* must be first! */
	groupindex Value /* dict */
	indexgroup Value /* tuple */
	/* compatibility */
	pattern     Value        /* pattern source (or None) */
	flags       int          /* flags used when compiling pattern source */
	weakreflist *weakrefList /* List of weak references */
	isbytes     int          /* pattern type (1 - bytes, 0 - string, -1 - None) */
	/* pattern code */
	codesize int
	code     []SRE_CODE
	// run is the code that the engine runs, and sets are the sets of its
	// SRE_OP_SET operations (see sre_charset.go).
	run  []SRE_CODE
	sets []sre_set
}

// PatternObject_GetCode returns the code of the pattern o for the engine.
func PatternObject_GetCode(o *PatternObject) []SRE_CODE { return o.run }

// MatchObject is the result of a match: re.Match.
type MatchObject struct {
	Object
	string_     Value          /* link to the target string (must be first) */
	regs        Value          /* cached list of matching spans */
	pattern     *PatternObject /* link to the regex (pattern) object */
	pos, endpos int            /* current target slice */
	lastindex   int            /* last index marker seen by the engine (-1 if none) */
	groups      int            /* number of groups (start/end marks) */
	mark        []int
	// inlineMark backs the marks of a match with no capture group, as the
	// variable part of C's allocation does, and is the start of those of a
	// match with a few (see matchWith).
	inlineMark [2]int
}

// matchWith is a match with room for the marks of capture groups after those
// of the match itself: inlineMark and more are one array, as the last field of
// MatchObject and more have the same alignment.
type matchWith[A any] struct {
	MatchObject
	more A
}

func newMatchWith[A any]() *MatchObject { return &(&matchWith[A]{}).MatchObject }

// maxInlineMatchGroups is the number of capture groups for whose marks
// newMatchObject makes room in the object.
const maxInlineMatchGroups = 9

// newMatchObject returns a match with room for the marks of groups capture
// groups, in one allocation unless there are many. The sizes of the arrays are
// those that fill the allocator's size classes.
func newMatchObject(groups int) *MatchObject {
	var match *MatchObject
	switch {
	case groups == 0:
		match = new(MatchObject)
	case groups == 1:
		match = newMatchWith[[2]int]()
	case groups == 2:
		match = newMatchWith[[4]int]()
	case groups == 3:
		match = newMatchWith[[6]int]()
	case groups == 4:
		match = newMatchWith[[8]int]()
	case groups <= 6:
		match = newMatchWith[[12]int]()
	case groups <= maxInlineMatchGroups:
		match = newMatchWith[[18]int]()
	default:
		match = new(MatchObject)
		match.mark = make([]int, 2*(groups+1))
		return match
	}
	match.mark = unsafe.Slice(&match.inlineMark[0], 2*(groups+1))
	return match
}

// TemplateObject is a compiled replacement template: _sre.SRE_Template.
type TemplateObject struct {
	Object
	chunks int /* the number of group references and non-NULL literals
	 * self->chunks <= 2*Py_SIZE(self) + 1 */
	literal Value
	items   []struct {
		index   int
		literal Value /* NULL if empty */
	}
}

// SRE_REPEAT is a repeat context: SRE_REPEAT_T. orochi: the fields
// pool_prev and pool_next of the pool are gone (see the header).
type SRE_REPEAT struct {
	count int
	// pattern is the index of the REPEAT operator's arguments in the code of
	// the SRE(match) that made the repeat context (see sre_ucs_match).
	pattern  int         /* points to REPEAT operator arguments */
	last_ptr int         /* helper to check for infinite loops */
	prev     *SRE_REPEAT /* points to previous repeat context */

	// pool_prev and pool_next link the pools of a state (see
	// repeat_pool_malloc).
	pool_prev *SRE_REPEAT
	pool_next *SRE_REPEAT
}

// SRE_STATE is the state of a match. orochi: the data stack (C's
// data_stack, a block of data_stack_size bytes whose first
// data_stack_base bytes are in use) keeps the contexts of SRE(match) in
// data_stack_ctx (the first) and data_stack_ctxs (the others, by depth) and
// the marks and last_ptr values that SRE(match) saves in data_stack_words,
// in the order in which C's stack keeps them all; data_stack_len is the
// number of contexts in use, and data_stack_size counts C's bytes
// (sizeof_sre_match_context for a context, sre_sizeof_ptr for a mark or a
// last_ptr; see data_stack_reserve). ctype is the C library's LC_CTYPE locale (see the
// header).
type SRE_STATE struct {
	/* string pointers */
	ptr       int    /* current position (also end of current slice) */
	beginning []byte /* start of original string */
	start     int    /* start of current slice */
	end       int    /* end of original string */
	/* attributes for the match object */
	string_ Value
	// buffer is the exported buffer of a bytes-like string, nil for a str.
	// It is separate from the state so that taking its address for the
	// buffer protocol does not put every match's state on the heap.
	buffer       *Py_buffer
	pos, endpos  int
	isbytes      int
	charsize     int /* character size */
	match_all    int
	must_advance int
	debug        int
	// sets are those of the pattern.
	sets []sre_set
	/* marks */
	lastmark  int
	lastindex int
	mark      []int
	/* dynamically allocated stuff */
	data_stack_ctxs  []*sre_ucs_match_context
	data_stack_words []int
	data_stack_size  int
	data_stack_len   int
	// data_stack_ctx is the first context of the data stack: the one every
	// SRE(match) allocates. The contexts a DO_JUMP adds are data_stack_ctxs.
	data_stack_ctx sre_ucs_match_context
	/* current repeat context */
	repeat *SRE_REPEAT
	/* memory pool of repeat contexts */
	repeat_pool_used   *SRE_REPEAT
	repeat_pool_unused *SRE_REPEAT
	sigcount           uint32
	ctype              sre_ctype
}

// ScannerObject is the iterator of finditer() and scanner(): _sre.SRE_Scanner.
type ScannerObject struct {
	Object
	pattern   *PatternObject
	state     SRE_STATE
	executing int
	// orochi: exportState tracks the buffer of the scanner's string, which
	// the scanner keeps past the call that acquired it
	// (memoryview_exports.go); a dropped scanner gives it back through the
	// state's Go cleanup, as scanner_dealloc does in C.
	exportState *memoryview_export_state
}

// The sizes in C's bytes that the data stack counts: sizeof(void *) and
// sizeof(SRE(match_context)), whose count, u, pattern, ptr and
// last_ctx_pos have the size of a pointer and lastmark, lastindex,
// toplevel and jump that of an int.
const (
	sre_sizeof_ptr           = strconv.IntSize / 8
	sizeof_sre_match_context = 5*sre_sizeof_ptr + 4*4
)

// SRE_CODE_BITS is the number of bits of a code word.
const SRE_CODE_BITS = 8 * SIZEOF_SRE_CODE

// USE_CTYPE_WINT_T is defined on macOS: use the wide character ctype API
// using btowc().
const USE_CTYPE_WINT_T = runtime.GOOS == "darwin"

func sre_isalnum(state *SRE_STATE, ch uint32) bool {
	if USE_CTYPE_WINT_T {
		return sre_libc_iswalnum(state.ctype, sre_libc_btowc(state.ctype, int(ch)))
	}
	return sre_libc_isalnum(state.ctype, int(ch))
}

func sre_tolower(state *SRE_STATE, ch uint32) uint32 {
	if USE_CTYPE_WINT_T {
		return uint32(sre_libc_towlower(state.ctype, sre_libc_btowc(state.ctype, int(ch))))
	}
	return uint32(sre_libc_tolower(state.ctype, int(ch)))
}

func sre_toupper(state *SRE_STATE, ch uint32) uint32 {
	if USE_CTYPE_WINT_T {
		return uint32(sre_libc_towupper(state.ctype, sre_libc_btowc(state.ctype, int(ch))))
	}
	return uint32(sre_libc_toupper(state.ctype, int(ch)))
}

/* Defining this one controls tracing:
 * 0 -- disabled
 * 1 -- only if the DEBUG flag set
 * 2 -- always
 */
// orochi: VERBOSE is 0 (see the header).

/* -------------------------------------------------------------------- */

/* error codes */
const (
	SRE_ERROR_ILLEGAL         = -1  /* illegal opcode */
	SRE_ERROR_STATE           = -2  /* illegal state */
	SRE_ERROR_RECURSION_LIMIT = -3  /* runaway recursion */
	SRE_ERROR_MEMORY          = -9  /* out of memory */
	SRE_ERROR_INTERRUPTED     = -10 /* signal handler raised exception */
)

/* -------------------------------------------------------------------- */
/* search engine state */

func SRE_IS_DIGIT(ch uint32) bool {
	return ch <= '9' && Py_ISDIGIT(byte(ch))
}

func SRE_IS_SPACE(ch uint32) bool {
	return ch <= ' ' && Py_ISSPACE(byte(ch))
}

func SRE_IS_LINEBREAK(ch uint32) bool {
	return ch == '\n'
}

func SRE_IS_WORD(ch uint32) bool {
	return ch <= 'z' && (Py_ISALNUM(byte(ch)) || ch == '_')
}

func sre_lower_ascii(ch uint32) uint32 {
	if ch < 128 {
		return uint32(Py_TOLOWER(byte(ch)))
	}
	return ch
}

/* locale-specific character predicates */
/* !(c & ~N) == (c < N+1) for any unsigned c, this avoids
 * warnings when c's type supports only numbers < N+1 */
func SRE_LOC_IS_ALNUM(state *SRE_STATE, ch uint32) bool {
	return (ch&^255) == 0 && sre_isalnum(state, ch)
}

func SRE_LOC_IS_WORD(state *SRE_STATE, ch uint32) bool {
	return SRE_LOC_IS_ALNUM(state, ch) || ch == '_'
}

func sre_lower_locale(state *SRE_STATE, ch uint32) uint32 {
	if ch < 256 {
		return sre_tolower(state, ch)
	}
	return ch
}

func sre_upper_locale(state *SRE_STATE, ch uint32) uint32 {
	if ch < 256 {
		return sre_toupper(state, ch)
	}
	return ch
}

/* unicode-specific character predicates */

func SRE_UNI_IS_DIGIT(ch uint32) bool     { return Py_UNICODE_ISDECIMAL(rune(ch)) }
func SRE_UNI_IS_SPACE(ch uint32) bool     { return Py_UNICODE_ISSPACE(rune(ch)) }
func SRE_UNI_IS_LINEBREAK(ch uint32) bool { return Py_UNICODE_ISLINEBREAK(rune(ch)) }
func SRE_UNI_IS_ALNUM(ch uint32) bool     { return Py_UNICODE_ISALNUM(rune(ch)) }

// SRE_UNI_IS_WORD reports whether ch is alphanumeric or an underscore.
func SRE_UNI_IS_WORD(ch uint32) bool {
	if ch < 256 {
		return sre_latin1_categories[SRE_CATEGORY_UNI_WORD].has(uint8(ch))
	}
	return SRE_UNI_IS_ALNUM(ch)
}

func sre_lower_unicode(ch uint32) uint32 {
	if ch < 128 {
		if ch-'A' < 26 {
			ch += 'a' - 'A'
		}
		return ch
	}
	return uint32(Py_UNICODE_TOLOWER(rune(ch)))
}

func sre_upper_unicode(ch uint32) uint32 {
	return uint32(Py_UNICODE_TOUPPER(rune(ch)))
}

func sre_category(state *SRE_STATE, category SRE_CODE, ch uint32) bool {
	switch category {

	case SRE_CATEGORY_DIGIT:
		return SRE_IS_DIGIT(ch)
	case SRE_CATEGORY_NOT_DIGIT:
		return !SRE_IS_DIGIT(ch)
	case SRE_CATEGORY_SPACE:
		return SRE_IS_SPACE(ch)
	case SRE_CATEGORY_NOT_SPACE:
		return !SRE_IS_SPACE(ch)
	case SRE_CATEGORY_WORD:
		return SRE_IS_WORD(ch)
	case SRE_CATEGORY_NOT_WORD:
		return !SRE_IS_WORD(ch)
	case SRE_CATEGORY_LINEBREAK:
		return SRE_IS_LINEBREAK(ch)
	case SRE_CATEGORY_NOT_LINEBREAK:
		return !SRE_IS_LINEBREAK(ch)

	case SRE_CATEGORY_LOC_WORD:
		return SRE_LOC_IS_WORD(state, ch)
	case SRE_CATEGORY_LOC_NOT_WORD:
		return !SRE_LOC_IS_WORD(state, ch)

	case SRE_CATEGORY_UNI_DIGIT:
		return SRE_UNI_IS_DIGIT(ch)
	case SRE_CATEGORY_UNI_NOT_DIGIT:
		return !SRE_UNI_IS_DIGIT(ch)
	case SRE_CATEGORY_UNI_SPACE:
		return SRE_UNI_IS_SPACE(ch)
	case SRE_CATEGORY_UNI_NOT_SPACE:
		return !SRE_UNI_IS_SPACE(ch)
	case SRE_CATEGORY_UNI_WORD:
		return SRE_UNI_IS_WORD(ch)
	case SRE_CATEGORY_UNI_NOT_WORD:
		return !SRE_UNI_IS_WORD(ch)
	case SRE_CATEGORY_UNI_LINEBREAK:
		return SRE_UNI_IS_LINEBREAK(ch)
	case SRE_CATEGORY_UNI_NOT_LINEBREAK:
		return !SRE_UNI_IS_LINEBREAK(ch)
	}
	return false
}

func char_loc_ignore(state *SRE_STATE, pattern SRE_CODE, ch SRE_CODE) bool {
	return ch == pattern ||
		sre_lower_locale(state, ch) == pattern ||
		sre_upper_locale(state, ch) == pattern
}

/* helpers */

func data_stack_dealloc(state *SRE_STATE) {
	// PyMem_Free(state->data_stack). orochi: the contexts and the memory of
	// the words stay with the state, for the allocations after the data
	// stack grows again from nothing (state_reset frees it between the
	// matches of findall(), split() and sub()), as C's allocator gives back
	// memory it was given; state_give_memory passes them on to the thread.
	state.data_stack_words = state.data_stack_words[:0]
	// orochi: the depth counts the embedded first context too. An SRE(match)
	// that returns an error leaves its contexts on the stack (C's RETURN_ERROR
	// does not pop them), and with only the first one there is no slice to
	// tell that the stack is not empty.
	state.data_stack_len = 0
	state.data_stack_size = 0
}

// sreKeepCtxs and sreKeepWords bound the memory of a data stack that a
// thread keeps for its next state (see state_give_memory): a few kilobytes,
// which a deep match goes past.
const (
	sreKeepCtxs  = 256
	sreKeepWords = 4096
)

// data_stack_reserve makes the data stack large enough for size more of C's
// bytes: DATA_STACK_ALLOC and DATA_STACK_PUSH call it before they take new
// memory. It returns 0 or SRE_ERROR_MEMORY.
func data_stack_reserve(state *SRE_STATE, size int) int {
	base := state.data_stack_len*sizeof_sre_match_context + len(state.data_stack_words)*sre_sizeof_ptr
	if size > state.data_stack_size-base {
		return data_stack_grow(state, base+size)
	}
	return 0
}

func data_stack_grow(state *SRE_STATE, minsize int) int {
	var cursize int
	cursize = state.data_stack_size
	if cursize < minsize {
		cursize = minsize + minsize/4 + 1024
		// PyMem_Realloc(state->data_stack, cursize): orochi: the slices
		// grow as they are appended to; a size that C's realloc would not
		// get fails here (see the header).
		if allocTooLarge(cursize) {
			data_stack_dealloc(state)
			return SRE_ERROR_MEMORY
		}
		state.data_stack_size = cursize
	}
	return 0
}

/* memory pool functions for SRE_REPEAT, this can avoid memory
   leak when SRE(match) function terminates abruptly.
   state->repeat_pool_used is a doubly-linked list, so that we
   can remove a SRE_REPEAT node from it.
   state->repeat_pool_unused is a singly-linked list, we put/get
   node at the head. */

// repeat_pool_malloc returns a repeat context of state's pool. orochi:
// Go allocations do not fail, so C's NULL and SRE_ERROR_MEMORY are gone.
func repeat_pool_malloc(state *SRE_STATE) *SRE_REPEAT {
	var repeat *SRE_REPEAT

	if state.repeat_pool_unused != nil {
		/* remove from unused pool (singly-linked list) */
		repeat = state.repeat_pool_unused
		state.repeat_pool_unused = repeat.pool_next
	} else {
		repeat = new(SRE_REPEAT)
	}

	/* add to used pool (doubly-linked list) */
	temp := state.repeat_pool_used
	if temp != nil {
		temp.pool_prev = repeat
	}
	repeat.pool_prev = nil
	repeat.pool_next = temp
	state.repeat_pool_used = repeat

	return repeat
}

// repeat_pool_free returns repeat to state's unused pool.
func repeat_pool_free(state *SRE_STATE, repeat *SRE_REPEAT) {
	prev := repeat.pool_prev
	next := repeat.pool_next

	/* remove from used pool (doubly-linked list) */
	if prev != nil {
		prev.pool_next = next
	} else {
		state.repeat_pool_used = next
	}
	if next != nil {
		next.pool_prev = prev
	}

	/* add to unused pool (singly-linked list) */
	repeat.pool_next = state.repeat_pool_unused
	state.repeat_pool_unused = repeat
}

// repeat_pool_clear empties state's pools. orochi: the collector frees
// the contexts, so clearing the references is all there is to do.
func repeat_pool_clear(state *SRE_STATE) {
	state.repeat_pool_used = nil
	state.repeat_pool_unused = nil
}

/* generate 8-bit version */
/* generate 16-bit unicode version */
/* generate 32-bit unicode version */
// orochi: sre_lib.go (see its header).

/* -------------------------------------------------------------------- */
/* factories and destructors */

/* module state */
type _sremodulestate struct {
	Pattern_Type     *TypeObject
	Match_Type       *TypeObject
	Scanner_Type     *TypeObject
	Template_Type    *TypeObject
	compile_template Value // reference to re._compile_template
}

// _sre_GetState returns the state of the _sre module of the interpreter of
// ts, making it the first time with the types that sre_exec puts in it in
// C. orochi: see the header.
func _sre_GetState(ts *ThreadState) *_sremodulestate {
	if state := ts.interp.sreState; state != nil {
		return state
	}
	state := &_sremodulestate{
		Pattern_Type:  &Pattern_Type,
		Match_Type:    &Match_Type,
		Scanner_Type:  &Scanner_Type,
		Template_Type: &Template_Type,
	}
	ts.interp.sreState = state
	return state
}

func get_sre_module_state(ts *ThreadState, m Value) *_sremodulestate {
	state, _ := PyModule_GetState(ts, m).(*_sremodulestate)
	return state
}

// get_sre_module_state_by_class is C's macro
// get_sre_module_state(PyType_GetModule(cls)). orochi: the state of the
// interpreter (see the header).
func get_sre_module_state_by_class(ts *ThreadState, cls *TypeObject) *_sremodulestate {
	return _sre_GetState(ts)
}

/* see sre.h for object declarations */

func _PatternObject_CAST(op Value) *PatternObject   { return cast[PatternObject](op.O) }
func _MatchObject_CAST(op Value) *MatchObject       { return cast[MatchObject](op.O) }
func _TemplateObject_CAST(op Value) *TemplateObject { return cast[TemplateObject](op.O) }
func _ScannerObject_CAST(op Value) *ScannerObject   { return cast[ScannerObject](op.O) }

/*[clinic input]
module _sre
class _sre.SRE_Pattern "PatternObject *" "get_sre_module_state_by_class(tp)->Pattern_Type"
class _sre.SRE_Match "MatchObject *" "get_sre_module_state_by_class(tp)->Match_Type"
class _sre.SRE_Scanner "ScannerObject *" "get_sre_module_state_by_class(tp)->Scanner_Type"
[clinic start generated code]*/

/*[clinic input]
_sre.getcodesize -> int
[clinic start generated code]*/

const _sre_getcodesize__doc__ = "getcodesize($module, /)\n" +
	"--\n" +
	"\n"

func _sre_getcodesize(ts *ThreadState, module Value) Value {
	var _return_value int

	_return_value = _sre_getcodesize_impl(ts, module)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(_return_value))
}

func _sre_getcodesize_impl(ts *ThreadState, module Value) int {
	return SIZEOF_SRE_CODE
}

/*[clinic input]
_sre.ascii_iscased -> bool

    character: int
    /

[clinic start generated code]*/

const _sre_ascii_iscased__doc__ = "ascii_iscased($module, character, /)\n" +
	"--\n" +
	"\n"

func _sre_ascii_iscased(ts *ThreadState, module, arg Value) Value {
	var character int
	var _return_value int

	character = PyLong_AsInt(ts, arg)
	if character == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	_return_value = _sre_ascii_iscased_impl(ts, module, character)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyBool_FromLong(_return_value != 0)
}

func _sre_ascii_iscased_impl(ts *ThreadState, module Value, character int) int {
	ch := uint32(character)
	return b2i(ch < 128 && Py_ISALPHA(byte(ch)))
}

/*[clinic input]
_sre.unicode_iscased -> bool

    character: int
    /

[clinic start generated code]*/

const _sre_unicode_iscased__doc__ = "unicode_iscased($module, character, /)\n" +
	"--\n" +
	"\n"

func _sre_unicode_iscased(ts *ThreadState, module, arg Value) Value {
	var character int
	var _return_value int

	character = PyLong_AsInt(ts, arg)
	if character == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	_return_value = _sre_unicode_iscased_impl(ts, module, character)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyBool_FromLong(_return_value != 0)
}

func _sre_unicode_iscased_impl(ts *ThreadState, module Value, character int) int {
	ch := uint32(character)
	return b2i(ch != sre_lower_unicode(ch) || ch != sre_upper_unicode(ch))
}

/*[clinic input]
_sre.ascii_tolower -> int

    character: int
    /

[clinic start generated code]*/

const _sre_ascii_tolower__doc__ = "ascii_tolower($module, character, /)\n" +
	"--\n" +
	"\n"

func _sre_ascii_tolower(ts *ThreadState, module, arg Value) Value {
	var character int
	var _return_value int

	character = PyLong_AsInt(ts, arg)
	if character == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	_return_value = _sre_ascii_tolower_impl(ts, module, character)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(_return_value))
}

// _sre_ascii_tolower_impl returns sre_lower_ascii(character) as an int (C
// converts the unsigned int that it returns).
func _sre_ascii_tolower_impl(ts *ThreadState, module Value, character int) int {
	return int(int32(sre_lower_ascii(uint32(character))))
}

/*[clinic input]
_sre.unicode_tolower -> int

    character: int
    /

[clinic start generated code]*/

const _sre_unicode_tolower__doc__ = "unicode_tolower($module, character, /)\n" +
	"--\n" +
	"\n"

func _sre_unicode_tolower(ts *ThreadState, module, arg Value) Value {
	var character int
	var _return_value int

	character = PyLong_AsInt(ts, arg)
	if character == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	_return_value = _sre_unicode_tolower_impl(ts, module, character)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(_return_value))
}

// _sre_unicode_tolower_impl returns sre_lower_unicode(character) as an int
// (C converts the unsigned int that it returns).
func _sre_unicode_tolower_impl(ts *ThreadState, module Value, character int) int {
	return int(int32(sre_lower_unicode(uint32(character))))
}

func state_reset(state *SRE_STATE) {
	/* state->mark will be set to 0 in SRE_OP_MARK dynamically. */
	/*memset(state->mark, 0, sizeof(*state->mark) * SRE_MARK_SIZE);*/

	state.lastmark = -1
	state.lastindex = -1

	state.repeat = nil

	data_stack_dealloc(state)
}

// getstring returns the data of string, its length in characters, whether
// it is bytes and the size of its characters; ok is false, with an
// exception set, when string is neither a str nor a bytes-like object
// (C's NULL; orochi: see the header). The buffer of a bytes-like object
// is exported to view, which the caller releases.
func getstring(ts *ThreadState, string_ Value, p_length *int,
	p_isbytes *int, p_charsize *int,
	view *Py_buffer) (data []byte, ok bool) {
	/* given a python object, return a data pointer, a length (in
	   characters), and a character size.  return NULL if the object
	   is not a string (or not compatible) */

	/* Unicode objects do not support the buffer API. So, get the data
	   directly instead. */
	if PyUnicode_Check(string_) {
		s := asStr(string_)
		*p_length = PyUnicode_GET_LENGTH(s)
		*p_charsize = PyUnicode_KIND(s)
		*p_isbytes = 0
		return PyUnicode_DATA(s), true
	}

	/* get pointer to byte string buffer */
	if PyObject_GetBuffer(ts, string_, view, PyBUF_SIMPLE) != 0 {
		PyErr_Format(ts, PyExc_TypeError, "expected string or bytes-like "+
			"object, got '%.200s'", Py_TYPE(string_).TpName)
		return nil, false
	}

	*p_length = view.Len
	*p_charsize = 1
	*p_isbytes = 1

	// orochi: the ValueError "Buffer is NULL" is gone (see the header).
	return view.Buf, true
}

// state_take_memory gives state the memory of the marks and of the data stack
// that the last state of this thread left, or new marks when it left too few.
// It returns false with an exception set when there are too many marks.
func state_take_memory(ts *ThreadState, state *SRE_STATE, pattern *PatternObject) bool {
	state.data_stack_ctxs, ts.sreCtxs = ts.sreCtxs, nil
	state.data_stack_words, ts.sreWords = ts.sreWords, nil
	n := pattern.groups * 2
	if n == 0 {
		return true
	}
	if n <= cap(ts.sreMarks) {
		// The engine reads no mark that it did not set (see SRE_OP_MARK).
		state.mark, ts.sreMarks = ts.sreMarks[:n], nil
		return true
	}
	// PyMem_New(const void *, pattern->groups * 2). orochi: see the
	// header.
	if allocTooLarge(n * sre_sizeof_ptr) {
		PyErr_NoMemory(ts)
		return false
	}
	state.mark = make([]int, n, max(n, 16))
	return true
}

// state_give_memory leaves the memory of the marks and of the data stack to
// the next state of this thread, unless it grew past what is worth keeping.
func state_give_memory(ts *ThreadState, state *SRE_STATE) {
	if len(state.data_stack_ctxs) <= sreKeepCtxs && cap(state.data_stack_words) <= sreKeepWords {
		ts.sreCtxs, ts.sreWords = state.data_stack_ctxs, state.data_stack_words[:0]
	}
	state.data_stack_ctxs, state.data_stack_words = nil, nil
	if state.mark != nil {
		if cap(state.mark) <= sreKeepWords {
			ts.sreMarks = state.mark
		}
		state.mark = nil
	}
}

func state_init(ts *ThreadState, state *SRE_STATE, pattern *PatternObject, string_ Value,
	start, end int) Value {
	/* prepare state object */

	var length int
	var isbytes, charsize int
	var ptr []byte

	// orochi: C clears the state here; every caller's is new.
	if !state_take_memory(ts, state, pattern) {
		goto err
	}
	state.lastmark = -1
	state.lastindex = -1

	if PyUnicode_Check(string_) {
		str := asStr(string_)
		length = PyUnicode_GET_LENGTH(str)
		charsize = PyUnicode_KIND(str)
		isbytes = 0
		ptr = PyUnicode_DATA(str)
	} else if PyBytes_CheckExact(string_) {
		// orochi: a bytes object needs no export, whose view would be an
		// allocation of its own.
		data := asBytes(string_).obSval
		length = len(data)
		charsize = 1
		isbytes = 1
		ptr = unsafe.Slice(unsafe.StringData(data), len(data))
	} else {
		state.buffer = new(Py_buffer)
		var ok bool
		ptr, ok = getstring(ts, string_, &length, &isbytes, &charsize, state.buffer)
		if !ok {
			goto err
		}
	}

	if isbytes != 0 && pattern.isbytes == 0 {
		PyErr_SetString(ts, PyExc_TypeError,
			"cannot use a string pattern on a bytes-like object")
		goto err
	}
	if isbytes == 0 && pattern.isbytes > 0 {
		PyErr_SetString(ts, PyExc_TypeError,
			"cannot use a bytes pattern on a string-like object")
		goto err
	}

	/* adjust boundaries */
	if start < 0 {
		start = 0
	} else if start > length {
		start = length
	}

	if end < 0 {
		end = 0
	} else if end > length {
		end = length
	}

	state.isbytes = isbytes
	state.charsize = charsize
	state.match_all = 0
	state.must_advance = 0
	state.debug = b2i((pattern.flags & SRE_FLAG_DEBUG) != 0)
	state.sets = pattern.sets

	state.beginning = ptr

	state.start = start
	state.end = end

	state.string_ = string_
	state.pos = start
	state.endpos = end

	return string_
err:
	/* We add an explicit cast here because MSVC has a bug when
	   compiling C code where it believes that `const void**` cannot be
	   safely casted to `void*`, see bpo-39943 for details. */
	state.mark = nil
	if state.buffer != nil && !state.buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, state.buffer)
	}
	return NULL
}

func state_fini(ts *ThreadState, state *SRE_STATE) {
	if state.buffer != nil && !state.buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, state.buffer)
	}
	// Py_XDECREF(state->string)
	data_stack_dealloc(state)
	/* See above PyMem_Free() for why we explicitly cast here. */
	state_give_memory(ts, state)
	/* SRE_REPEAT pool */
	repeat_pool_clear(state)
}

/* calculate offset from start of string */
// orochi: a pointer into the string is its offset (see the header).
func STATE_OFFSET(state *SRE_STATE, member int) int { return member }

func getslice(isbytes int, ptr []byte,
	string_ Value, start, end int) Value {
	if isbytes != 0 {
		if PyBytes_CheckExact(string_) &&
			start == 0 && end == PyBytes_GET_SIZE(string_) {
			return string_
		}
		return PyBytes_FromStringAndSize(string(ptr[start:end]))
	} else {
		return PyUnicode_Substring(asStr(string_), start, end).value()
	}
}

func state_getslice(ts *ThreadState, state *SRE_STATE, index int, string_ Value, empty bool) Value {
	var i, j int

	index = (index - 1) * 2

	if Is(string_, Py_None) || index >= state.lastmark || state.mark[index] == -1 || state.mark[index+1] == -1 {
		if empty {
			/* want empty string */
			i = 0
			j = 0
		} else {
			return Py_None
		}
	} else {
		i = STATE_OFFSET(state, state.mark[index])
		j = STATE_OFFSET(state, state.mark[index+1])

		/* check wrong span */
		if i > j {
			PyErr_SetString(ts, PyExc_SystemError,
				"The span of capturing group is wrong,"+
					" please report a bug for the re module.")
			return NULL
		}
	}

	return getslice(state.isbytes, state.beginning, string_, i, j)
}

func pattern_error(ts *ThreadState, status int) {
	switch status {
	case SRE_ERROR_RECURSION_LIMIT:
		/* This error code seems to be unused. */
		PyErr_SetString(ts,
			PyExc_RecursionError,
			"maximum recursion limit exceeded")
	case SRE_ERROR_MEMORY:
		PyErr_NoMemory(ts)
	case SRE_ERROR_INTERRUPTED:
		/* An exception has already been raised, so let it fly */
	default:
		/* other error codes indicate compiler/engine bugs */
		PyErr_SetString(ts,
			PyExc_RuntimeError,
			"internal error in regular expression engine")
	}
}

// sre_match matches the pattern at state.ptr. orochi: it puts the C
// library's LC_CTYPE locale in the state (see the header).
func sre_match(ts *ThreadState, state *SRE_STATE, pattern []SRE_CODE) int {
	/* No match if pos > endpos. */
	if state.ptr > state.end {
		return 0
	}
	state.ctype = sre_get_ctype(ts)
	if state.charsize == 1 {
		return sre_ucs_match[uint8](ts, state, pattern, 1)
	}
	if state.charsize == 2 {
		return sre_ucs_match[uint16](ts, state, pattern, 1)
	}
	return sre_ucs_match[uint32](ts, state, pattern, 1)
}

// sre_search searches for the pattern from state.start. orochi: it puts
// the C library's LC_CTYPE locale in the state (see the header).
func sre_search(ts *ThreadState, state *SRE_STATE, pattern []SRE_CODE) int {
	state.ctype = sre_get_ctype(ts)
	if state.charsize == 1 {
		return sre_ucs_search[uint8](ts, state, pattern)
	}
	if state.charsize == 2 {
		return sre_ucs_search[uint16](ts, state, pattern)
	}
	return sre_ucs_search[uint32](ts, state, pattern)
}

/*[clinic input]
_sre.SRE_Pattern.prefixmatch

    cls: defining_class
    /
    string: object
    pos: Py_ssize_t = 0
    endpos: Py_ssize_t(c_default="PY_SSIZE_T_MAX") = sys.maxsize

Matches zero or more characters at the beginning of the string.
[clinic start generated code]*/

const _sre_SRE_Pattern_prefixmatch__doc__ = "prefixmatch($self, /, string, pos=0, endpos=sys.maxsize)\n" +
	"--\n" +
	"\n" +
	"Matches zero or more characters at the beginning of the string."

var _sre_SRE_Pattern_prefixmatch_parser = _PyArg_Parser{keywords: []string{"string", "pos", "endpos"}, fname: "prefixmatch"}

func _sre_SRE_Pattern_prefixmatch(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var string_ Value
	pos := 0
	endpos := math.MaxInt // PY_SSIZE_T_MAX

	if kwnames == nil && len(args) == 1 {
		return _sre_SRE_Pattern_prefixmatch_impl(ts, _PatternObject_CAST(self), cls, args[0], 0, math.MaxInt)
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Pattern_prefixmatch_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	string_ = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, args[1])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			pos = ival
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		endpos = ival
	}
skip_optional_pos:
	return _sre_SRE_Pattern_prefixmatch_impl(ts, _PatternObject_CAST(self), cls, string_, pos, endpos)
}

func _sre_SRE_Pattern_prefixmatch_impl(ts *ThreadState, self *PatternObject, cls *TypeObject,
	string_ Value, pos int,
	endpos int) Value {
	module_state := get_sre_module_state_by_class(ts, cls)
	var state SRE_STATE
	var status int
	var match Value

	if state_init(ts, &state, self, string_, pos, endpos).IsNULL() {
		return NULL
	}

	state.ptr = state.start

	status = sre_match(ts, &state, PatternObject_GetCode(self))

	if PyErr_Occurred(ts) != nil {
		state_fini(ts, &state)
		return NULL
	}

	match = pattern_new_match(ts, module_state, self, &state, status)
	state_fini(ts, &state)
	return match
}

/*[clinic input]
_sre.SRE_Pattern.fullmatch

    cls: defining_class
    /
    string: object
    pos: Py_ssize_t = 0
    endpos: Py_ssize_t(c_default="PY_SSIZE_T_MAX") = sys.maxsize

Matches against all of the string.
[clinic start generated code]*/

const _sre_SRE_Pattern_fullmatch__doc__ = "fullmatch($self, /, string, pos=0, endpos=sys.maxsize)\n" +
	"--\n" +
	"\n" +
	"Matches against all of the string."

var _sre_SRE_Pattern_fullmatch_parser = _PyArg_Parser{keywords: []string{"string", "pos", "endpos"}, fname: "fullmatch"}

func _sre_SRE_Pattern_fullmatch(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var string_ Value
	pos := 0
	endpos := math.MaxInt // PY_SSIZE_T_MAX

	if kwnames == nil && len(args) == 1 {
		return _sre_SRE_Pattern_fullmatch_impl(ts, _PatternObject_CAST(self), cls, args[0], 0, math.MaxInt)
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Pattern_fullmatch_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	string_ = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, args[1])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			pos = ival
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		endpos = ival
	}
skip_optional_pos:
	return _sre_SRE_Pattern_fullmatch_impl(ts, _PatternObject_CAST(self), cls, string_, pos, endpos)
}

func _sre_SRE_Pattern_fullmatch_impl(ts *ThreadState, self *PatternObject, cls *TypeObject,
	string_ Value, pos int,
	endpos int) Value {
	module_state := get_sre_module_state_by_class(ts, cls)
	var state SRE_STATE
	var status int
	var match Value

	if state_init(ts, &state, self, string_, pos, endpos).IsNULL() {
		return NULL
	}

	state.ptr = state.start

	state.match_all = 1
	status = sre_match(ts, &state, PatternObject_GetCode(self))

	if PyErr_Occurred(ts) != nil {
		state_fini(ts, &state)
		return NULL
	}

	match = pattern_new_match(ts, module_state, self, &state, status)
	state_fini(ts, &state)
	return match
}

/*[clinic input]
@permit_long_summary
_sre.SRE_Pattern.search

    cls: defining_class
    /
    string: object
    pos: Py_ssize_t = 0
    endpos: Py_ssize_t(c_default="PY_SSIZE_T_MAX") = sys.maxsize

Scan through string looking for a match, and return a corresponding match object instance.

Return None if no position in the string matches.
[clinic start generated code]*/

const _sre_SRE_Pattern_search__doc__ = "search($self, /, string, pos=0, endpos=sys.maxsize)\n" +
	"--\n" +
	"\n" +
	"Scan through string looking for a match, and return a corresponding match object instance.\n" +
	"\n" +
	"Return None if no position in the string matches."

var _sre_SRE_Pattern_search_parser = _PyArg_Parser{keywords: []string{"string", "pos", "endpos"}, fname: "search"}

func _sre_SRE_Pattern_search(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var string_ Value
	pos := 0
	endpos := math.MaxInt // PY_SSIZE_T_MAX

	if kwnames == nil && len(args) == 1 {
		return _sre_SRE_Pattern_search_impl(ts, _PatternObject_CAST(self), cls, args[0], 0, math.MaxInt)
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Pattern_search_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	string_ = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, args[1])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			pos = ival
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		endpos = ival
	}
skip_optional_pos:
	return _sre_SRE_Pattern_search_impl(ts, _PatternObject_CAST(self), cls, string_, pos, endpos)
}

func _sre_SRE_Pattern_search_impl(ts *ThreadState, self *PatternObject, cls *TypeObject,
	string_ Value, pos int,
	endpos int) Value {
	module_state := get_sre_module_state_by_class(ts, cls)
	var state SRE_STATE
	var status int
	var match Value

	if state_init(ts, &state, self, string_, pos, endpos).IsNULL() {
		return NULL
	}

	status = sre_search(ts, &state, PatternObject_GetCode(self))

	if PyErr_Occurred(ts) != nil {
		state_fini(ts, &state)
		return NULL
	}

	match = pattern_new_match(ts, module_state, self, &state, status)
	state_fini(ts, &state)
	return match
}

/*[clinic input]
_sre.SRE_Pattern.findall

    string: object
    pos: Py_ssize_t = 0
    endpos: Py_ssize_t(c_default="PY_SSIZE_T_MAX") = sys.maxsize

Return a list of all non-overlapping matches of pattern in string.
[clinic start generated code]*/

const _sre_SRE_Pattern_findall__doc__ = "findall($self, /, string, pos=0, endpos=sys.maxsize)\n" +
	"--\n" +
	"\n" +
	"Return a list of all non-overlapping matches of pattern in string."

var _sre_SRE_Pattern_findall_parser = _PyArg_Parser{keywords: []string{"string", "pos", "endpos"}, fname: "findall"}

func _sre_SRE_Pattern_findall(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var string_ Value
	pos := 0
	endpos := math.MaxInt // PY_SSIZE_T_MAX

	if kwnames == nil && len(args) == 1 {
		return _sre_SRE_Pattern_findall_impl(ts, _PatternObject_CAST(self), args[0], 0, math.MaxInt)
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Pattern_findall_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	string_ = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, args[1])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			pos = ival
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		endpos = ival
	}
skip_optional_pos:
	return _sre_SRE_Pattern_findall_impl(ts, _PatternObject_CAST(self), string_, pos, endpos)
}

func _sre_SRE_Pattern_findall_impl(ts *ThreadState, self *PatternObject, string_ Value,
	pos int, endpos int) Value {
	var state SRE_STATE
	var list *ListObject
	var status int
	var i, b, e int

	if state_init(ts, &state, self, string_, pos, endpos).IsNULL() {
		return NULL
	}

	list = PyList_New(0)

	for state.start <= state.end {

		var item Value

		state_reset(&state)

		state.ptr = state.start

		status = sre_search(ts, &state, PatternObject_GetCode(self))
		if PyErr_Occurred(ts) != nil {
			goto error
		}

		if status <= 0 {
			if status == 0 {
				break
			}
			pattern_error(ts, status)
			goto error
		}

		/* don't bother to build a match object */
		switch self.groups {
		case 0:
			b = STATE_OFFSET(&state, state.start)
			e = STATE_OFFSET(&state, state.ptr)
			item = getslice(state.isbytes, state.beginning,
				string_, b, e)
			if item.IsNULL() {
				goto error
			}
		case 1:
			item = state_getslice(ts, &state, 1, string_, true)
			if item.IsNULL() {
				goto error
			}
		default:
			tuple := PyTuple_New(self.groups)
			for i = 0; i < self.groups; i++ {
				o := state_getslice(ts, &state, i+1, string_, true)
				if o.IsNULL() {
					goto error
				}
				PyTuple_SET_ITEM(tuple, i, o)
			}
			item = tuple.value()
		}

		status = PyList_Append(ts, list.value(), item)
		if status < 0 {
			goto error
		}

		state.must_advance = b2i(state.ptr == state.start)
		state.start = state.ptr
	}

	state_fini(ts, &state)
	return list.value()

error:
	state_fini(ts, &state)
	return NULL

}

/*[clinic input]
@permit_long_summary
_sre.SRE_Pattern.finditer

    cls: defining_class
    /
    string: object
    pos: Py_ssize_t = 0
    endpos: Py_ssize_t(c_default="PY_SSIZE_T_MAX") = sys.maxsize

Return an iterator over all non-overlapping matches for the RE pattern in string.

For each match, the iterator returns a match object.
[clinic start generated code]*/

const _sre_SRE_Pattern_finditer__doc__ = "finditer($self, /, string, pos=0, endpos=sys.maxsize)\n" +
	"--\n" +
	"\n" +
	"Return an iterator over all non-overlapping matches for the RE pattern in string.\n" +
	"\n" +
	"For each match, the iterator returns a match object."

var _sre_SRE_Pattern_finditer_parser = _PyArg_Parser{keywords: []string{"string", "pos", "endpos"}, fname: "finditer"}

func _sre_SRE_Pattern_finditer(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var string_ Value
	pos := 0
	endpos := math.MaxInt // PY_SSIZE_T_MAX

	if kwnames == nil && len(args) == 1 {
		return _sre_SRE_Pattern_finditer_impl(ts, _PatternObject_CAST(self), cls, args[0], 0, math.MaxInt)
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Pattern_finditer_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	string_ = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, args[1])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			pos = ival
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		endpos = ival
	}
skip_optional_pos:
	return _sre_SRE_Pattern_finditer_impl(ts, _PatternObject_CAST(self), cls, string_, pos, endpos)
}

func _sre_SRE_Pattern_finditer_impl(ts *ThreadState, self *PatternObject, cls *TypeObject,
	string_ Value, pos int,
	endpos int) Value {
	module_state := get_sre_module_state_by_class(ts, cls)
	var scanner Value
	var search Value
	var iterator Value

	scanner = pattern_scanner(ts, module_state, self, string_, pos, endpos)
	if scanner.IsNULL() {
		return NULL
	}

	search = PyObject_GetAttrString(ts, scanner, "search")
	if search.IsNULL() {
		return NULL
	}

	iterator = PyCallIter_New(search, Py_None)
	// orochi: the iterator calls the method without the way through the
	// callable.
	cast[calliterobject](iterator.O).scanner = _ScannerObject_CAST(scanner)

	return iterator
}

/*[clinic input]
_sre.SRE_Pattern.scanner

    cls: defining_class
    /
    string: object
    pos: Py_ssize_t = 0
    endpos: Py_ssize_t(c_default="PY_SSIZE_T_MAX") = sys.maxsize

[clinic start generated code]*/

const _sre_SRE_Pattern_scanner__doc__ = "scanner($self, /, string, pos=0, endpos=sys.maxsize)\n" +
	"--\n" +
	"\n"

var _sre_SRE_Pattern_scanner_parser = _PyArg_Parser{keywords: []string{"string", "pos", "endpos"}, fname: "scanner"}

func _sre_SRE_Pattern_scanner(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var string_ Value
	pos := 0
	endpos := math.MaxInt // PY_SSIZE_T_MAX

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Pattern_scanner_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	string_ = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, args[1])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			pos = ival
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		endpos = ival
	}
skip_optional_pos:
	return _sre_SRE_Pattern_scanner_impl(ts, _PatternObject_CAST(self), cls, string_, pos, endpos)
}

func _sre_SRE_Pattern_scanner_impl(ts *ThreadState, self *PatternObject, cls *TypeObject,
	string_ Value, pos int,
	endpos int) Value {
	module_state := get_sre_module_state_by_class(ts, cls)

	return pattern_scanner(ts, module_state, self, string_, pos, endpos)
}

/*[clinic input]
_sre.SRE_Pattern.split

    string: object
    maxsplit: Py_ssize_t = 0

Split string by the occurrences of pattern.
[clinic start generated code]*/

const _sre_SRE_Pattern_split__doc__ = "split($self, /, string, maxsplit=0)\n" +
	"--\n" +
	"\n" +
	"Split string by the occurrences of pattern."

var _sre_SRE_Pattern_split_parser = _PyArg_Parser{keywords: []string{"string", "maxsplit"}, fname: "split"}

func _sre_SRE_Pattern_split(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var string_ Value
	maxsplit := 0

	if kwnames == nil && len(args) == 1 {
		return _sre_SRE_Pattern_split_impl(ts, _PatternObject_CAST(self), args[0], 0)
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Pattern_split_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	string_ = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		maxsplit = ival
	}
skip_optional_pos:
	return _sre_SRE_Pattern_split_impl(ts, _PatternObject_CAST(self), string_, maxsplit)
}

func _sre_SRE_Pattern_split_impl(ts *ThreadState, self *PatternObject, string_ Value,
	maxsplit int) Value {
	var state SRE_STATE
	var list *ListObject
	var item Value
	var status int
	var n int
	var i int
	var last int

	if state_init(ts, &state, self, string_, 0, math.MaxInt).IsNULL() {
		return NULL
	}

	list = PyList_New(0)

	n = 0
	last = state.start

	for maxsplit == 0 || n < maxsplit {

		state_reset(&state)

		state.ptr = state.start

		status = sre_search(ts, &state, PatternObject_GetCode(self))
		if PyErr_Occurred(ts) != nil {
			goto error
		}

		if status <= 0 {
			if status == 0 {
				break
			}
			pattern_error(ts, status)
			goto error
		}

		/* get segment before this match */
		item = getslice(state.isbytes, state.beginning,
			string_, STATE_OFFSET(&state, last),
			STATE_OFFSET(&state, state.start),
		)
		if item.IsNULL() {
			goto error
		}
		status = PyList_Append(ts, list.value(), item)
		if status < 0 {
			goto error
		}

		/* add groups (if any) */
		for i = 0; i < self.groups; i++ {
			item = state_getslice(ts, &state, i+1, string_, false)
			if item.IsNULL() {
				goto error
			}
			status = PyList_Append(ts, list.value(), item)
			if status < 0 {
				goto error
			}
		}

		n = n + 1
		state.must_advance = b2i(state.ptr == state.start)
		state.start = state.ptr
		last = state.start

	}

	/* get segment following last match (even if empty) */
	item = getslice(state.isbytes, state.beginning,
		string_, STATE_OFFSET(&state, last), state.endpos,
	)
	if item.IsNULL() {
		goto error
	}
	status = PyList_Append(ts, list.value(), item)
	if status < 0 {
		goto error
	}

	state_fini(ts, &state)
	return list.value()

error:
	state_fini(ts, &state)
	return NULL

}

func compile_template(ts *ThreadState, module_state *_sremodulestate,
	pattern *PatternObject, template Value) Value {
	/* delegate to Python code */
	fn := module_state.compile_template
	if fn.IsNULL() {
		fn = PyImport_ImportModuleAttrString(ts, "re", "_compile_template")
		if fn.IsNULL() {
			return NULL
		}
		module_state.compile_template = fn
	}

	args := []Value{valueOf(pattern), template}
	result := PyObject_Vectorcall(ts, fn, args, nil)

	if result.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_TypeError) {
		/* If the replacement string is unhashable (e.g. bytearray),
		 * convert it to the basic type (str or bytes) and repeat. */
		if PyUnicode_Check(template) && !PyUnicode_CheckExact(template) {
			PyErr_Clear(ts)
			template = _PyUnicode_Copy(asStr(template)).value()
		} else if PyObject_CheckBuffer(template) && !PyBytes_CheckExact(template) {
			PyErr_Clear(ts)
			template = PyBytes_FromObject(ts, template)
		} else {
			return NULL
		}
		if template.IsNULL() {
			return NULL
		}
		args[1] = template
		result = PyObject_Vectorcall(ts, fn, args, nil)
	}

	if !result.IsNULL() && Py_TYPE(result) != module_state.Template_Type {
		PyErr_Format(ts, PyExc_RuntimeError,
			"the result of compiling a replacement string is %.200s",
			Py_TYPE(result).TpName)
		return NULL
	}
	return result
}

// template_is_literal reports whether the template of sub() is a string without
// a backslash. orochi: the first lines of pattern_subx, in a function of their
// own so that only a template of another type than str and bytes allocates a
// view.
func template_is_literal(ts *ThreadState, ptemplate Value) bool {
	if PyUnicode_Check(ptemplate) {
		s := asStr(ptemplate)
		return PyUnicode_FindChar(s, '\\', 0, PyUnicode_GET_LENGTH(s), 1) == -1
	}
	if PyBytes_CheckExact(ptemplate) {
		return strings.IndexByte(asBytes(ptemplate).obSval, '\\') == -1
	}
	var view Py_buffer
	if PyObject_GetBuffer(ts, ptemplate, &view, PyBUF_SIMPLE) != 0 {
		PyErr_Clear(ts)
		return false
	}
	literal := bytes.IndexByte(view.Buf[:view.Len], '\\') == -1
	PyBuffer_Release(ts, &view)
	return literal
}

// sub_room returns the number of matches after which pattern_subx looks again, when it
// has replaced n of at most count (0 for all): there it ends, or sub_grow makes room
// for the pieces of the matches up to the next look.
func sub_room(n, count int) int {
	room := max(2*n, 512)
	if count != 0 {
		room = min(room, count)
	}
	return room
}

// sub_grow returns items with room for need more. The text decides how many there
// are, so they ask for their memory first. It returns nil with an exception set.
func sub_grow[T any](ts *ThreadState, items []T, need int) []T {
	var item T
	if _PyIter_CheckBounds(ts, 0) != 0 || largeRefused(ts, (len(items)+need)*int(unsafe.Sizeof(item))) {
		return nil
	}
	return slices.Grow(items, need)
}

// sub_join_bytes joins the pieces of a result with joiner, both of bytes.
func sub_join_bytes(ts *ThreadState, joiner Value, pieces []Value) Value {
	if largeRefused(ts, len(pieces)*sizeofValue) {
		return NULL
	}
	list := PyList_New(0)
	list.ObItem = append(list.ObItem, pieces...)
	return PyBytes_Join(ts, joiner, list.value())
}

func pattern_subx(ts *ThreadState, module_state *_sremodulestate,
	self *PatternObject,
	ptemplate Value,
	string_ Value,
	count int,
	subn int) Value {
	const (
		LITERAL = iota
		TEMPLATE
		CALLABLE
	)
	var state SRE_STATE
	// orochi: the pieces of the result are on the stack while they are few;
	// C has a list for them.
	var buffer [16]Value
	pieces := buffer[:0]
	flat := false
	var joiner Value
	var item Value
	var filter Value
	var match Value
	var status int
	var n int
	var i, b, e, filter_type int
	most := 2 // the most pieces that one match adds

	if PyCallable_Check(ptemplate) {
		/* sub/subn takes either a function or a template */
		filter = ptemplate
		filter_type = CALLABLE
	} else {
		/* if not callable, check if it's a literal string */
		if template_is_literal(ts, ptemplate) {
			filter = ptemplate
			filter_type = LITERAL
		} else {
			/* not a literal; hand it over to the template compiler */
			filter = compile_template(ts, module_state, self, ptemplate)
			if filter.IsNULL() {
				return NULL
			}

			if len(_TemplateObject_CAST(filter).items) == 0 { // Py_SIZE(filter) == 0
				filter = _TemplateObject_CAST(filter).literal
				filter_type = LITERAL
			} else {
				filter_type = TEMPLATE
			}
		}
	}

	if state_init(ts, &state, self, string_, 0, math.MaxInt).IsNULL() {
		return NULL
	}

	if state.isbytes == 0 {
		switch filter_type {
		case LITERAL:
			if PyUnicode_CheckExact(filter) && PyUnicode_IS_ASCII(asStr(filter)) && PyUnicode_IS_ASCII(asStr(string_)) {
				return pattern_subx_ascii(ts, self, &state, asStr(filter), asStr(string_), count, subn)
			}
		case TEMPLATE:
			flat, most = template_is_str(_TemplateObject_CAST(filter)), 1+_TemplateObject_CAST(filter).chunks
		}
	}

	n = 0
	i = 0

	for room := sub_room(0, count); ; {
		if n >= room {
			if room = sub_room(n, count); n >= room {
				break
			}
			if pieces = sub_grow(ts, pieces, (room-n)*most+1); pieces == nil {
				goto error
			}
		}

		state_reset(&state)

		state.ptr = state.start

		status = sre_search(ts, &state, PatternObject_GetCode(self))
		if PyErr_Occurred(ts) != nil {
			goto error
		}

		if status <= 0 {
			if status == 0 {
				break
			}
			pattern_error(ts, status)
			goto error
		}

		b = STATE_OFFSET(&state, state.start)
		e = STATE_OFFSET(&state, state.ptr)

		if i < b {
			/* get segment before this match */
			item = getslice(state.isbytes, state.beginning,
				string_, i, b)
			if item.IsNULL() {
				goto error
			}
			pieces = append(pieces, item)
		}

		if flat {
			// orochi: C makes a match object and one string of the pieces of
			// the template.
			if pieces = template_expand_state(ts, _TemplateObject_CAST(filter), self, &state, string_, pieces); pieces == nil {
				goto error
			}
			item = Py_None
		} else if filter_type != LITERAL {
			/* pass match object through filter */
			match = pattern_new_match(ts, module_state, self, &state, 1)
			if match.IsNULL() {
				goto error
			}
			if filter_type == TEMPLATE {
				item = expand_template(ts, _TemplateObject_CAST(filter),
					_MatchObject_CAST(match))
			} else {
				item = PyObject_CallOneArg(ts, filter, match)
			}
			if item.IsNULL() {
				goto error
			}
		} else {
			/* filter is literal string */
			item = filter
		}

		/* add to list */
		if !Is(item, Py_None) {
			pieces = append(pieces, item)
		}
		i, n = e, n+1
		state.must_advance, state.start = b2i(state.ptr == state.start), state.ptr
	}

	/* get segment following last match */
	if i < state.endpos {
		item = getslice(state.isbytes, state.beginning,
			string_, i, state.endpos)
		if item.IsNULL() {
			goto error
		}
		pieces = append(pieces, item)
	}

	state_fini(ts, &state)

	/* convert list to single string (also removes list) */
	joiner = getslice(state.isbytes, state.beginning, string_, 0, 0)
	if joiner.IsNULL() {
		return NULL
	}
	if len(pieces) == 0 {
		item = joiner
	} else {
		if state.isbytes != 0 {
			// orochi: C has the list already; here it is made of the pieces,
			// which asks for its memory.
			item = sub_join_bytes(ts, joiner, pieces)
		} else {
			item = _PyUnicode_JoinArray(ts, joiner, pieces)
		}
		if item.IsNULL() {
			return NULL
		}
	}

	if subn != 0 {
		return PyTuple_Pack(item, PyLong_FromSsize_t(n)) // Py_BuildValue("Nn", item, n)
	}

	return item

error:
	state_fini(ts, &state)
	return NULL

}

// pattern_subx_ascii is the rest of pattern_subx for an ASCII string and a
// literal ASCII replacement: it makes no object of the pieces.
func pattern_subx_ascii(ts *ThreadState, self *PatternObject, state *SRE_STATE, filter, string_ *StrObject, count, subn int) Value {
	// spans are the start and the end of the text before each match and after
	// the last one.
	var buffer [32]int
	spans := buffer[:0]
	total := 0
	i := 0
	n := 0
	for room := sub_room(0, count); ; {
		if n >= room {
			if room = sub_room(n, count); n >= room {
				break
			}
			if spans = sub_grow(ts, spans, (room-n)*2); spans == nil {
				state_fini(ts, state)
				return NULL
			}
		}
		state_reset(state)
		state.ptr = state.start
		status := sre_search(ts, state, PatternObject_GetCode(self))
		if PyErr_Occurred(ts) != nil {
			state_fini(ts, state)
			return NULL
		}
		if status <= 0 {
			if status == 0 {
				break
			}
			pattern_error(ts, status)
			state_fini(ts, state)
			return NULL
		}
		spans = append(spans, i, state.start)
		total, i, n = total+state.start-i, state.ptr, n+1
		state.must_advance, state.start = b2i(state.ptr == state.start), state.ptr
	}
	state_fini(ts, state)
	total += state.endpos - i
	var item Value
	switch {
	case n == 0:
		item = PyUnicode_Substring(string_, 0, len(string_.data)).value()
	case n == 1 && total == 0:
		item = filter.value()
	default:
		if len(filter.data) != 0 && n > (maxSsize-total)/len(filter.data) {
			PyErr_SetString(ts, PyExc_OverflowError,
				"join() result is too long for a Python string")
			return NULL
		}
		res := PyUnicode_New(ts, total+n*len(filter.data), 127)
		if res == nil {
			return NULL
		}
		data := PyUnicode_1BYTE_DATA(res)
		for j := 0; j < len(spans); j += 2 {
			data = data[copy(data, string_.data[spans[j]:spans[j+1]]):]
			data = data[copy(data, filter.data):]
		}
		copy(data, string_.data[i:])
		item = res.value()
	}
	if subn != 0 {
		return PyTuple_Pack(item, PyLong_FromSsize_t(n)) // Py_BuildValue("Nn", item, n)
	}
	return item
}

// template_is_str reports whether the literals of a template are strs.
func template_is_str(template *TemplateObject) bool {
	if !PyUnicode_Check(template.literal) {
		return false
	}
	for i := range template.items {
		if literal := template.items[i].literal; !literal.IsNULL() && !PyUnicode_Check(literal) {
			return false
		}
	}
	return true
}

// template_expand_state appends the pieces of the template for the match in
// state to pieces, as expand_template joins those of a match object. It returns
// nil with an exception set on error.
func template_expand_state(ts *ThreadState, template *TemplateObject, pattern *PatternObject, state *SRE_STATE, string_ Value, pieces []Value) []Value {
	pieces = append(pieces, template.literal)
	for i := range template.items {
		var item Value
		index := template.items[i].index
		if index > pattern.groups {
			PyErr_SetString(ts, PyExc_IndexError, "no such group")
			return nil
		}
		if index == 0 {
			item = getslice(state.isbytes, state.beginning, string_, state.start, state.ptr)
		} else {
			item = state_getslice(ts, state, index, string_, false)
		}
		if item.IsNULL() {
			return nil
		}
		if !Is(item, Py_None) {
			pieces = append(pieces, item)
		}
		if literal := template.items[i].literal; !literal.IsNULL() {
			pieces = append(pieces, literal)
		}
	}
	return pieces
}

/*[clinic input]
@permit_long_summary
_sre.SRE_Pattern.sub

    cls: defining_class
    /
    repl: object
    string: object
    count: Py_ssize_t = 0

Return the string obtained by replacing the leftmost non-overlapping occurrences of pattern in string by the replacement repl.
[clinic start generated code]*/

const _sre_SRE_Pattern_sub__doc__ = "sub($self, /, repl, string, count=0)\n" +
	"--\n" +
	"\n" +
	"Return the string obtained by replacing the leftmost non-overlapping occurrences of pattern in string by the replacement repl."

var _sre_SRE_Pattern_sub_parser = _PyArg_Parser{keywords: []string{"repl", "string", "count"}, fname: "sub"}

func _sre_SRE_Pattern_sub(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	var repl Value
	var string_ Value
	count := 0

	if kwnames == nil && len(args) == 2 {
		return _sre_SRE_Pattern_sub_impl(ts, _PatternObject_CAST(self), cls, args[0], args[1], 0)
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Pattern_sub_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	repl = args[0]
	string_ = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		count = ival
	}
skip_optional_pos:
	return _sre_SRE_Pattern_sub_impl(ts, _PatternObject_CAST(self), cls, repl, string_, count)
}

func _sre_SRE_Pattern_sub_impl(ts *ThreadState, self *PatternObject, cls *TypeObject,
	repl Value, string_ Value, count int) Value {
	module_state := get_sre_module_state_by_class(ts, cls)

	return pattern_subx(ts, module_state, self, repl, string_, count, 0)
}

/*[clinic input]
@permit_long_summary
_sre.SRE_Pattern.subn

    cls: defining_class
    /
    repl: object
    string: object
    count: Py_ssize_t = 0

Return the tuple (new_string, number_of_subs_made) found by replacing the leftmost non-overlapping occurrences of pattern with the replacement repl.
[clinic start generated code]*/

const _sre_SRE_Pattern_subn__doc__ = "subn($self, /, repl, string, count=0)\n" +
	"--\n" +
	"\n" +
	"Return the tuple (new_string, number_of_subs_made) found by replacing the leftmost non-overlapping occurrences of pattern with the replacement repl."

var _sre_SRE_Pattern_subn_parser = _PyArg_Parser{keywords: []string{"repl", "string", "count"}, fname: "subn"}

func _sre_SRE_Pattern_subn(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	var repl Value
	var string_ Value
	count := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Pattern_subn_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	repl = args[0]
	string_ = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		count = ival
	}
skip_optional_pos:
	return _sre_SRE_Pattern_subn_impl(ts, _PatternObject_CAST(self), cls, repl, string_, count)
}

func _sre_SRE_Pattern_subn_impl(ts *ThreadState, self *PatternObject, cls *TypeObject,
	repl Value, string_ Value,
	count int) Value {
	module_state := get_sre_module_state_by_class(ts, cls)

	return pattern_subx(ts, module_state, self, repl, string_, count, 1)
}

/*[clinic input]
_sre.SRE_Pattern.__copy__

[clinic start generated code]*/

const _sre_SRE_Pattern___copy____doc__ = "__copy__($self, /)\n" +
	"--\n" +
	"\n"

func _sre_SRE_Pattern___copy__(ts *ThreadState, self Value) Value {
	return _sre_SRE_Pattern___copy___impl(ts, _PatternObject_CAST(self))
}

func _sre_SRE_Pattern___copy___impl(ts *ThreadState, self *PatternObject) Value {
	return valueOf(self)
}

/*[clinic input]
_sre.SRE_Pattern.__deepcopy__

    memo: object
    /

[clinic start generated code]*/

const _sre_SRE_Pattern___deepcopy____doc__ = "__deepcopy__($self, memo, /)\n" +
	"--\n" +
	"\n"

func _sre_SRE_Pattern___deepcopy__(ts *ThreadState, self, memo Value) Value {
	return _sre_SRE_Pattern___deepcopy___impl(ts, _PatternObject_CAST(self), memo)
}

func _sre_SRE_Pattern___deepcopy___impl(ts *ThreadState, self *PatternObject, memo Value) Value {
	return valueOf(self)
}

// _sre.SRE_Pattern._fail_after: orochi: Py_DEBUG only (see the header).

func pattern_repr(ts *ThreadState, self Value) Value {
	flag_names := [...]struct {
		name  string
		value int
	}{
		{"re.IGNORECASE", SRE_FLAG_IGNORECASE},
		{"re.LOCALE", SRE_FLAG_LOCALE},
		{"re.MULTILINE", SRE_FLAG_MULTILINE},
		{"re.DOTALL", SRE_FLAG_DOTALL},
		{"re.UNICODE", SRE_FLAG_UNICODE},
		{"re.VERBOSE", SRE_FLAG_VERBOSE},
		{"re.DEBUG", SRE_FLAG_DEBUG},
		{"re.ASCII", SRE_FLAG_ASCII},
	}

	obj := _PatternObject_CAST(self)
	var result Value
	var flag_items *ListObject
	var i int
	flags := obj.flags

	/* Omit re.UNICODE for valid string patterns. */
	if obj.isbytes == 0 &&
		(flags&(SRE_FLAG_LOCALE|SRE_FLAG_UNICODE|SRE_FLAG_ASCII)) ==
			SRE_FLAG_UNICODE {
		flags &^= SRE_FLAG_UNICODE
	}

	flag_items = PyList_New(0)

	for i = 0; i < len(flag_names); i++ {
		if flags&flag_names[i].value != 0 {
			item := PyUnicode_FromString(flag_names[i].name)
			if item.IsNULL() {
				return NULL
			}

			if PyList_Append(ts, flag_items.value(), item) < 0 {
				return NULL
			}
			flags &^= flag_names[i].value
		}
	}
	if flags != 0 {
		item := PyUnicode_FromFormat(ts, "0x%x", flags)
		if item.IsNULL() {
			return NULL
		}

		if PyList_Append(ts, flag_items.value(), item) < 0 {
			return NULL
		}
	}

	if PyList_Size(ts, flag_items.value()) > 0 {
		var flags_result Value
		sep := PyUnicode_FromString("|")
		if sep.IsNULL() {
			return NULL
		}
		flags_result = PyUnicode_Join(ts, sep, flag_items.value())
		if flags_result.IsNULL() {
			return NULL
		}
		result = PyUnicode_FromFormat(ts, "re.compile(%.200R, %S)",
			obj.pattern, flags_result)
	} else {
		result = PyUnicode_FromFormat(ts, "re.compile(%.200R)", obj.pattern)
	}

	return result
}

const pattern_doc = "Compiled regular expression object."

/* PatternObject's 'groupindex' method. */
func pattern_groupindex(ts *ThreadState, op Value, closure any) Value {
	self := _PatternObject_CAST(op)
	if self.groupindex.IsNULL() {
		return PyDict_New()
	}
	return PyDictProxy_New(ts, self.groupindex)
}

/*[clinic input]
_sre.compile

    pattern: object
    flags: int
    code: object(subclass_of='&PyList_Type')
    groups: Py_ssize_t
    groupindex: object(subclass_of='&PyDict_Type')
    indexgroup: object(subclass_of='&PyTuple_Type')

[clinic start generated code]*/

const _sre_compile__doc__ = "compile($module, /, pattern, flags, code, groups, groupindex,\n" +
	"        indexgroup)\n" +
	"--\n" +
	"\n"

var _sre_compile_parser = _PyArg_Parser{keywords: []string{"pattern", "flags", "code", "groups", "groupindex", "indexgroup"}, fname: "compile"}

func _sre_compile(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [6]Value
	var pattern Value
	var flags int
	var code Value
	var groups int
	var groupindex Value
	var indexgroup Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_compile_parser,
		/*minpos*/ 6 /*maxpos*/, 6 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	pattern = args[0]
	flags = PyLong_AsInt(ts, args[1])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if !PyList_Check(args[2]) {
		_PyArg_BadArgument(ts, "compile", "argument 'code'", "list", args[2])
		return NULL
	}
	code = args[2]
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[3])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		groups = ival
	}
	if !PyDict_Check(args[4]) {
		_PyArg_BadArgument(ts, "compile", "argument 'groupindex'", "dict", args[4])
		return NULL
	}
	groupindex = args[4]
	if !PyTuple_Check(args[5]) {
		_PyArg_BadArgument(ts, "compile", "argument 'indexgroup'", "tuple", args[5])
		return NULL
	}
	indexgroup = args[5]
	return _sre_compile_impl(ts, module, pattern, flags, code, groups, groupindex, indexgroup)
}

func _sre_compile_impl(ts *ThreadState, module Value, pattern Value, flags int,
	code Value, groups int, groupindex Value,
	indexgroup Value) Value {
	/* "compile" pattern descriptor to pattern object */

	module_state := get_sre_module_state(ts, module)
	var self *PatternObject
	var i, n int

	n = PyList_GET_SIZE(asList(code))
	/* coverity[ampersand_in_size] */
	// PyObject_GC_NewVar(PatternObject, module_state->Pattern_Type, n)
	self = &PatternObject{Object: Object{ObType: module_state.Pattern_Type}, code: make([]SRE_CODE, n)}
	self.weakreflist = nil
	self.pattern = NULL
	self.groupindex = NULL
	self.indexgroup = NULL

	self.codesize = n

	for i = 0; i < n; i++ {
		o := PyList_GET_ITEM(asList(code), i)
		value := PyLong_AsUnsignedLong(ts, o)
		if value == math.MaxUint64 && PyErr_Occurred(ts) != nil { // (unsigned long)-1
			break
		}
		self.code[i] = SRE_CODE(value)
		if uint64(self.code[i]) != value {
			PyErr_SetString(ts, PyExc_OverflowError,
				"regular expression code size limit exceeded")
			break
		}
	}

	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	if Is(pattern, Py_None) {
		self.isbytes = -1
	} else {
		var p_length int
		var charsize int
		var view Py_buffer
		view.Buf = nil
		if _, ok := getstring(ts, pattern, &p_length, &self.isbytes,
			&charsize, &view); !ok {
			return NULL
		}
		if !view.Obj.IsNULL() {
			PyBuffer_Release(ts, &view)
		}
	}

	self.pattern = pattern

	self.flags = flags

	self.groups = groups

	if PyDict_GET_SIZE(asDict(groupindex)) > 0 {
		self.groupindex = groupindex
		if PyTuple_GET_SIZE(asTuple(indexgroup)) > 0 {
			self.indexgroup = indexgroup
		}
	}

	if !_validate(ts, self) {
		return NULL
	}

	return valueOf(self)
}

/*[clinic input]
_sre.template

    pattern: object
    template: object(subclass_of="&PyList_Type")
        A list containing interleaved literal strings (str or bytes) and group
        indices (int), as returned by re._parser.parse_template():
            [literal1, group1, ..., literalN, groupN]
    /

[clinic start generated code]*/

const _sre_template__doc__ = "template($module, pattern, template, /)\n" +
	"--\n" +
	"\n" +
	"\n" +
	"\n" +
	"  template\n" +
	"    A list containing interleaved literal strings (str or bytes) and group\n" +
	"    indices (int), as returned by re._parser.parse_template():\n" +
	"        [literal1, group1, ..., literalN, groupN]"

func _sre_template(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var pattern Value
	var template Value

	if !_PyArg_CheckPositional(ts, "template", nargs, 2, 2) {
		return NULL
	}
	pattern = args[0]
	if !PyList_Check(args[1]) {
		_PyArg_BadArgument(ts, "template", "argument 2", "list", args[1])
		return NULL
	}
	template = args[1]
	return _sre_template_impl(ts, module, pattern, template)
}

func _sre_template_impl(ts *ThreadState, module Value, pattern Value, template Value) Value {
	/* template is a list containing interleaved literal strings (str or bytes)
	 * and group indices (int), as returned by _parser.parse_template:
	 * [literal1, group1, literal2, ..., literalN].
	 */
	module_state := get_sre_module_state(ts, module)
	var self *TemplateObject
	n := PyList_GET_SIZE(asList(template))
	if (n&1) == 0 || n < 1 {
		goto bad_template
	}
	n /= 2
	// PyObject_GC_NewVar(TemplateObject, module_state->Template_Type, n)
	self = &TemplateObject{Object: Object{ObType: module_state.Template_Type}}
	self.items = make([]struct {
		index   int
		literal Value
	}, n)
	self.chunks = 1 + 2*n
	self.literal = PyList_GET_ITEM(asList(template), 0)
	for i := 0; i < n; i++ {
		index := PyLong_AsSsize_t(ts, PyList_GET_ITEM(asList(template), 2*i+1))
		if index == -1 && PyErr_Occurred(ts) != nil {
			// Py_SET_SIZE(self, i)
			return NULL
		}
		if index < 0 {
			// Py_SET_SIZE(self, i)
			goto bad_template
		}
		self.items[i].index = index

		literal := PyList_GET_ITEM(asList(template), 2*i+2)
		// Skip empty literals.
		if (PyUnicode_Check(literal) && PyUnicode_GET_LENGTH(asStr(literal)) == 0) ||
			(PyBytes_Check(literal) && PyBytes_GET_SIZE(literal) == 0) {
			literal = NULL
			self.chunks--
		}
		self.items[i].literal = literal
	}
	return valueOf(self)

bad_template:
	PyErr_SetString(ts, PyExc_TypeError, "invalid template")
	return NULL
}

/* -------------------------------------------------------------------- */
/* Code validation */

/* To learn more about this code, have a look at the _compile() function in
   Lib/sre_compile.py.  The validation functions below checks the code array
   for conformance with the code patterns generated there.

   The nice thing about the generated code is that it is position-independent:
   all jumps are relative jumps forward.  Also, jumps don't cross each other:
   the target of a later jump is always earlier than the target of an earlier
   jump.  IOW, this is okay:

   J---------J-------T--------T
    \         \_____/        /
     \______________________/

   but this is not:

   J---------J-------T--------T
    \_________\_____/        /
               \____________/

   It also helps that SRE_CODE is always an unsigned type.
*/

// orochi: the validation functions take the code array c and indices
// into it for C's pointers code and end. C's pointer arithmetic is kept:
// code+skip-2 adds the unsigned skip and subtracts 2, while code[skip-2]
// and code += skip-2 compute skip-2 as an SRE_CODE first, which wraps for
// a skip below 2. Where crafted code (a skip that points backwards) makes
// C read outside the code array, C reads other memory or crashes, and the
// functions here FAIL: the IN family's check of code[skip-2] for a skip of 0
// or 1 reads 16 GiB past the array, which crashes CPython; the overlap table
// of an INFO prefix whose skip points before it is read past the end of the
// array, where C reads other memory before it fails.

/* Defining this one enables tracing of the validator */
// orochi: VVERBOSE is not defined (see the header).

/* Report failure */
// FAIL is return -1 from the validation function: the macros below return
// false for it, and their callers return -1.

/* Extract opcode, argument, or skip count from code array */
func GET_OP(c []SRE_CODE, code *int, end int, op *SRE_CODE) bool {
	if *code >= end {
		return false
	}
	*op = c[*code]
	*code++
	return true
}

func GET_ARG(c []SRE_CODE, code *int, end int, arg *SRE_CODE) bool {
	if *code >= end {
		return false
	}
	*arg = c[*code]
	*code++
	return true
}

func GET_SKIP_ADJ(c []SRE_CODE, code *int, end int, skip *SRE_CODE, adj int) bool {
	if *code >= end {
		return false
	}
	*skip = c[*code]
	if uint64(*skip-SRE_CODE(adj)) > uint64(end-*code) {
		return false
	}
	*code++
	return true
}

func GET_SKIP(c []SRE_CODE, code *int, end int, skip *SRE_CODE) bool {
	return GET_SKIP_ADJ(c, code, end, skip, 0)
}

func _validate_charset(c []SRE_CODE, code, end int) int {
	/* Some variables are manipulated by the macros above */
	var op SRE_CODE
	var arg SRE_CODE
	var offset SRE_CODE
	var i int

	for code < end {
		if !GET_OP(c, &code, end, &op) {
			return -1
		}
		switch op {

		case SRE_OP_NEGATE:

		case SRE_OP_LITERAL:
			if !GET_ARG(c, &code, end, &arg) {
				return -1
			}

		case SRE_OP_RANGE, SRE_OP_RANGE_UNI_IGNORE:
			if !GET_ARG(c, &code, end, &arg) {
				return -1
			}
			if !GET_ARG(c, &code, end, &arg) {
				return -1
			}

		case SRE_OP_CHARSET:
			offset = 256 / SRE_CODE_BITS /* 256-bit bitmap */
			if uint64(offset) > uint64(end-code) {
				return -1
			}
			code += int(offset)

		case SRE_OP_BIGCHARSET:
			if !GET_ARG(c, &code, end, &arg) { /* Number of blocks */
				return -1
			}
			offset = 256 / SIZEOF_SRE_CODE /* 256-byte table */
			if uint64(offset) > uint64(end-code) {
				return -1
			}
			/* Make sure that each byte points to a valid block */
			for i = 0; i < 256; i++ {
				if SRE_CODE(sre_code_byte(c[code:], i)) >= arg {
					return -1
				}
			}
			code += int(offset)
			// C computes arg * (256/SRE_CODE_BITS) as a size_t and stores
			// it in the SRE_CODE offset, which keeps its low 32 bits.
			offset = SRE_CODE(uint64(arg) * (256 / SRE_CODE_BITS)) /* 256-bit bitmap times arg */
			if uint64(offset) > uint64(end-code) {
				return -1
			}
			code += int(offset)

		case SRE_OP_CATEGORY:
			if !GET_ARG(c, &code, end, &arg) {
				return -1
			}
			switch arg {
			case SRE_CATEGORY_DIGIT,
				SRE_CATEGORY_NOT_DIGIT,
				SRE_CATEGORY_SPACE,
				SRE_CATEGORY_NOT_SPACE,
				SRE_CATEGORY_WORD,
				SRE_CATEGORY_NOT_WORD,
				SRE_CATEGORY_LINEBREAK,
				SRE_CATEGORY_NOT_LINEBREAK,
				SRE_CATEGORY_LOC_WORD,
				SRE_CATEGORY_LOC_NOT_WORD,
				SRE_CATEGORY_UNI_DIGIT,
				SRE_CATEGORY_UNI_NOT_DIGIT,
				SRE_CATEGORY_UNI_SPACE,
				SRE_CATEGORY_UNI_NOT_SPACE,
				SRE_CATEGORY_UNI_WORD,
				SRE_CATEGORY_UNI_NOT_WORD,
				SRE_CATEGORY_UNI_LINEBREAK,
				SRE_CATEGORY_UNI_NOT_LINEBREAK:
			default:
				return -1
			}

		default:
			return -1

		}
	}

	return 0
}

/* Returns 0 on success, -1 on failure, and 1 if the last op is JUMP. */
// orochi: it appends the index of each set of IN, IN_IGNORE, IN_UNI_IGNORE and
// INFO to sets, for sre_prepare.
func _validate_inner(ts *ThreadState, c []SRE_CODE, code, end int, groups int, sets *[]int) int {
	/* Some variables are manipulated by the macros above */
	var op SRE_CODE
	var arg SRE_CODE
	var skip SRE_CODE

	if code > end {
		return -1
	}
	if native_stack_check(ts, " in a regular expression") < 0 {
		return -1 // orochi: a nest of any depth can be given to _sre.compile
	}

	for code < end {
		if !GET_OP(c, &code, end, &op) {
			return -1
		}
		switch op {

		case SRE_OP_MARK:
			/* We don't check whether marks are properly nested; the
			   sre_match() code is robust even if they don't, and the worst
			   you can get is nonsensical match results. */
			if !GET_ARG(c, &code, end, &arg) {
				return -1
			}
			if uint64(arg) >= 2*uint64(groups) {
				return -1
			}

		case SRE_OP_LITERAL,
			SRE_OP_NOT_LITERAL,
			SRE_OP_LITERAL_IGNORE,
			SRE_OP_NOT_LITERAL_IGNORE,
			SRE_OP_LITERAL_UNI_IGNORE,
			SRE_OP_NOT_LITERAL_UNI_IGNORE,
			SRE_OP_LITERAL_LOC_IGNORE,
			SRE_OP_NOT_LITERAL_LOC_IGNORE:
			if !GET_ARG(c, &code, end, &arg) {
				return -1
			}
			/* The arg is just a character, nothing to check */

		case SRE_OP_SUCCESS,
			SRE_OP_FAILURE:
			/* Nothing to check; these normally end the matching process */

		case SRE_OP_AT:
			if !GET_ARG(c, &code, end, &arg) {
				return -1
			}
			switch arg {
			case SRE_AT_BEGINNING,
				SRE_AT_BEGINNING_STRING,
				SRE_AT_BEGINNING_LINE,
				SRE_AT_END,
				SRE_AT_END_LINE,
				SRE_AT_END_STRING,
				SRE_AT_BOUNDARY,
				SRE_AT_NON_BOUNDARY,
				SRE_AT_LOC_BOUNDARY,
				SRE_AT_LOC_NON_BOUNDARY,
				SRE_AT_UNI_BOUNDARY,
				SRE_AT_UNI_NON_BOUNDARY:
			default:
				return -1
			}

		case SRE_OP_ANY,
			SRE_OP_ANY_ALL:
			/* These have no operands */

		case SRE_OP_IN,
			SRE_OP_IN_IGNORE,
			SRE_OP_IN_UNI_IGNORE,
			SRE_OP_IN_LOC_IGNORE:
			if !GET_SKIP(c, &code, end, &skip) {
				return -1
			}
			// orochi: C crashes for a skip of 0 or 1 (see above).
			if skip < 2 {
				return -1
			}
			/* Stop 1 before the end; we check the FAILURE below */
			if _validate_charset(c, code, code+int(skip)-2) != 0 {
				return -1
			}
			if c[code+int(skip-2)] != SRE_OP_FAILURE {
				return -1
			}
			if op != SRE_OP_IN_LOC_IGNORE {
				*sets = append(*sets, code)
			}
			code += int(skip - 1)

		case SRE_OP_INFO:
			{
				/* A minimal info field is
				   <INFO> <1=skip> <2=flags> <3=min> <4=max>;
				   If SRE_INFO_PREFIX or SRE_INFO_CHARSET is in the flags,
				   more follows. */
				var flags, i SRE_CODE
				prefix_skip := 0 // the index of the prefix's skip
				var newcode int
				if !GET_SKIP(c, &code, end, &skip) {
					return -1
				}
				newcode = code + int(skip) - 1
				if !GET_ARG(c, &code, end, &arg) {
					return -1
				}
				flags = arg
				if !GET_ARG(c, &code, end, &arg) {
					return -1
				}
				if !GET_ARG(c, &code, end, &arg) {
					return -1
				}
				/* Check that only valid flags are present */
				if (flags &^ (SRE_INFO_PREFIX |
					SRE_INFO_LITERAL |
					SRE_INFO_CHARSET)) != 0 {
					return -1
				}
				/* PREFIX and CHARSET are mutually exclusive */
				if (flags&SRE_INFO_PREFIX) != 0 &&
					(flags&SRE_INFO_CHARSET) != 0 {
					return -1
				}
				/* LITERAL implies PREFIX */
				if (flags&SRE_INFO_LITERAL) != 0 &&
					(flags&SRE_INFO_PREFIX) == 0 {
					return -1
				}
				/* Validate the prefix */
				if (flags & SRE_INFO_PREFIX) != 0 {
					var prefix_len SRE_CODE
					if !GET_ARG(c, &code, end, &arg) {
						return -1
					}
					prefix_len = arg
					if !GET_ARG(c, &code, end, &arg) {
						return -1
					}
					prefix_skip = code - 1
					/* Here comes the prefix string */
					if uint64(prefix_len) > uint64(newcode-code) {
						return -1
					}
					code += int(prefix_len)
					/* And here comes the overlap table */
					if uint64(prefix_len) > uint64(newcode-code) {
						return -1
					}
					/* Each overlap value should be < prefix_len */
					for i = 0; i < prefix_len; i++ {
						// orochi: the checks above pass for a newcode
						// before code (a negative newcode-code is a large
						// uintptr_t), and C then reads past the code
						// array; it FAILs once code passes newcode
						// anyway, so a read past the array FAILs here.
						if code+int(i) >= len(c) {
							return -1
						}
						if c[code+int(i)] >= prefix_len {
							return -1
						}
					}
					code += int(prefix_len)
				}
				/* Validate the charset */
				if (flags & SRE_INFO_CHARSET) != 0 {
					if _validate_charset(c, code, newcode-1) != 0 {
						return -1
					}
					if c[newcode-1] != SRE_OP_FAILURE {
						return -1
					}
					// orochi: a skip can end before the charset, which is
					// then the code after INFO too and stays as it is.
					if newcode > code {
						*sets = append(*sets, code)
					}
					code = newcode
				} else if code != newcode {
					return -1
				}
				// orochi: a search that has found the prefix goes on
				// behind the first LITERALs after INFO, as many as the
				// prefix's skip says. C doesn't check that they are
				// there, and goes on anywhere, also outside the code.
				// Without them the search goes on right after INFO.
				if prefix_skip != 0 {
					for i = 0; i < c[prefix_skip]; i++ {
						at := code + 2*int(i)
						if at >= end || c[at] != SRE_OP_LITERAL {
							c[prefix_skip] = 0
						}
					}
				}
			}

		case SRE_OP_BRANCH:
			{
				target := -1 // NULL
				for {
					if !GET_SKIP(c, &code, end, &skip) {
						return -1
					}
					if skip == 0 {
						break
					}
					/* Stop 2 before the end; we check the JUMP below */
					if _validate_inner(ts, c, code, code+int(skip)-3, groups, sets) != 0 {
						return -1
					}
					code += int(skip - 3)
					/* Check that it ends with a JUMP, and that each JUMP
					   has the same target */
					if !GET_OP(c, &code, end, &op) {
						return -1
					}
					if op != SRE_OP_JUMP {
						return -1
					}
					if !GET_SKIP(c, &code, end, &skip) {
						return -1
					}
					if target == -1 {
						target = code + int(skip) - 1
					} else if code+int(skip)-1 != target {
						return -1
					}
				}
				if code != target {
					return -1
				}
			}

		case SRE_OP_REPEAT_ONE,
			SRE_OP_MIN_REPEAT_ONE,
			SRE_OP_POSSESSIVE_REPEAT_ONE:
			{
				var min, max SRE_CODE
				if !GET_SKIP(c, &code, end, &skip) {
					return -1
				}
				if !GET_ARG(c, &code, end, &arg) {
					return -1
				}
				min = arg
				if !GET_ARG(c, &code, end, &arg) {
					return -1
				}
				max = arg
				if min > max {
					return -1
				}
				if max > SRE_MAXREPEAT {
					return -1
				}
				if _validate_inner(ts, c, code, code+int(skip)-4, groups, sets) != 0 {
					return -1
				}
				code += int(skip - 4)
				if !GET_OP(c, &code, end, &op) {
					return -1
				}
				if op != SRE_OP_SUCCESS {
					return -1
				}
			}

		case SRE_OP_REPEAT,
			SRE_OP_POSSESSIVE_REPEAT:
			{
				op1 := op
				var min, max SRE_CODE
				if !GET_SKIP(c, &code, end, &skip) {
					return -1
				}
				if !GET_ARG(c, &code, end, &arg) {
					return -1
				}
				min = arg
				if !GET_ARG(c, &code, end, &arg) {
					return -1
				}
				max = arg
				if min > max {
					return -1
				}
				if max > SRE_MAXREPEAT {
					return -1
				}
				if _validate_inner(ts, c, code, code+int(skip)-3, groups, sets) != 0 {
					return -1
				}
				code += int(skip - 3)
				if !GET_OP(c, &code, end, &op) {
					return -1
				}
				if op1 == SRE_OP_POSSESSIVE_REPEAT {
					if op != SRE_OP_SUCCESS {
						return -1
					}
				} else {
					if op != SRE_OP_MAX_UNTIL && op != SRE_OP_MIN_UNTIL {
						return -1
					}
				}
			}

		case SRE_OP_ATOMIC_GROUP:
			{
				if !GET_SKIP(c, &code, end, &skip) {
					return -1
				}
				if _validate_inner(ts, c, code, code+int(skip)-2, groups, sets) != 0 {
					return -1
				}
				code += int(skip - 2)
				if !GET_OP(c, &code, end, &op) {
					return -1
				}
				if op != SRE_OP_SUCCESS {
					return -1
				}
			}

		case SRE_OP_GROUPREF,
			SRE_OP_GROUPREF_IGNORE,
			SRE_OP_GROUPREF_UNI_IGNORE,
			SRE_OP_GROUPREF_LOC_IGNORE:
			if !GET_ARG(c, &code, end, &arg) {
				return -1
			}
			if uint64(arg) >= uint64(groups) {
				return -1
			}

		case SRE_OP_GROUPREF_EXISTS:
			/* The regex syntax for this is: '(?(group)then|else)', where
			   'group' is either an integer group number or a group name,
			   'then' and 'else' are sub-regexes, and 'else' is optional. */
			if !GET_ARG(c, &code, end, &arg) {
				return -1
			}
			if uint64(arg) >= uint64(groups) {
				return -1
			}
			if !GET_SKIP_ADJ(c, &code, end, &skip, 1) {
				return -1
			}
			code-- /* The skip is relative to the first arg! */
			/* There are two possibilities here: if there is both a 'then'
			   part and an 'else' part, the generated code looks like:

			   GROUPREF_EXISTS
			   <group>
			   <skipyes>
			   ...then part...
			   JUMP
			   <skipno>
			   (<skipyes> jumps here)
			   ...else part...
			   (<skipno> jumps here)

			   If there is only a 'then' part, it looks like:

			   GROUPREF_EXISTS
			   <group>
			   <skip>
			   ...then part...
			   (<skip> jumps here)

			   There is no direct way to decide which it is, and we don't want
			   to allow arbitrary jumps anywhere in the code; so we just look
			   for a JUMP opcode preceding our skip target.
			*/
			rc := _validate_inner(ts, c, code+1, code+int(skip)-1, groups, sets)
			if rc == 1 {
				code += int(skip - 2) /* Position after JUMP, at <skipno> */
				if !GET_SKIP(c, &code, end, &skip) {
					return -1
				}
				rc = _validate_inner(ts, c, code, code+int(skip)-1, groups, sets)
			}
			if rc != 0 {
				return -1
			}
			code += int(skip - 1)

		case SRE_OP_ASSERT,
			SRE_OP_ASSERT_NOT:
			if !GET_SKIP(c, &code, end, &skip) {
				return -1
			}
			if !GET_ARG(c, &code, end, &arg) { /* 0 for lookahead, width for lookbehind */
				return -1
			}
			code-- /* Back up over arg to simplify math below */
			/* Stop 1 before the end; we check the SUCCESS below */
			if _validate_inner(ts, c, code+1, code+int(skip)-2, groups, sets) != 0 {
				return -1
			}
			code += int(skip - 2)
			if !GET_OP(c, &code, end, &op) {
				return -1
			}
			if op != SRE_OP_SUCCESS {
				return -1
			}

		case SRE_OP_JUMP:
			if code+1 != end {
				return -1
			}
			return 1

		default:
			return -1

		}
	}

	return 0
}

func _validate_outer(ts *ThreadState, c []SRE_CODE, code, end int, groups int, sets *[]int) int {
	if groups < 0 || uint64(groups) > uint64(SRE_MAXGROUPS) ||
		code >= end || c[end-1] != SRE_OP_SUCCESS {
		return -1
	}
	return _validate_inner(ts, c, code, end-1, groups, sets)
}

func _validate(ts *ThreadState, self *PatternObject) bool {
	var buf [16]int
	sets := buf[:0]
	if _validate_outer(ts, self.code, 0, self.codesize, self.groups, &sets) != 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_RuntimeError, "invalid SRE code")
		}
		return false
	}
	sre_prepare(self, sets)
	return true
}

/* -------------------------------------------------------------------- */
/* match methods */

func match_getslice_by_index(ts *ThreadState, self *MatchObject, index int, def Value) Value {
	index *= 2

	if Is(self.string_, Py_None) || self.mark[index] < 0 {
		/* return default value if the string or group is undefined */
		return def
	}

	// orochi: a str and a bytes object need no view, which would be an
	// allocation of its own (its address goes through a slot).
	if PyUnicode_Check(self.string_) {
		s := asStr(self.string_)
		length := PyUnicode_GET_LENGTH(s)
		return PyUnicode_Substring(s, min(self.mark[index], length), min(self.mark[index+1], length)).value()
	}
	if PyBytes_CheckExact(self.string_) {
		data := asBytes(self.string_).obSval
		i, j := min(self.mark[index], len(data)), min(self.mark[index+1], len(data))
		if i == 0 && j == len(data) {
			return self.string_
		}
		return bytesCopy(data[i:j])
	}
	return match_getslice_buffer(ts, self, index)
}

// match_getslice_buffer is the rest of match_getslice_by_index, for the other
// types that a pattern can match; index is that of the mark.
func match_getslice_buffer(ts *ThreadState, self *MatchObject, index int) Value {
	var length int
	var isbytes, charsize int
	var view Py_buffer
	var result Value
	var ptr []byte
	var ok bool
	var i, j int

	ptr, ok = getstring(ts, self.string_, &length, &isbytes, &charsize, &view)
	if !ok {
		return NULL
	}

	i = self.mark[index]
	j = self.mark[index+1]
	i = min(i, length)
	j = min(j, length)
	result = getslice(isbytes, ptr, self.string_, i, j)
	if isbytes != 0 && !view.Obj.IsNULL() {
		PyBuffer_Release(ts, &view)
	}
	return result
}

func match_getindex(ts *ThreadState, self *MatchObject, index Value) int {
	var i int

	if index.IsNULL() {
		/* Default value */
		return 0
	}

	if PyIndex_Check(index) {
		i = PyNumber_AsSsize_t(ts, index, nil)
	} else {
		i = -1

		if !self.pattern.groupindex.IsNULL() {
			index = PyDict_GetItemWithError(ts, self.pattern.groupindex, index)
			if !index.IsNULL() && PyLong_Check(index) {
				i = PyLong_AsSsize_t(ts, index)
			}
		}
	}
	if i < 0 || i >= self.groups {
		/* raise IndexError if we were given a bad group number */
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_IndexError, "no such group")
		}
		return -1
	}

	// Check that i*2 cannot overflow to make static analyzers happy
	return i
}

func match_getslice(ts *ThreadState, self *MatchObject, index Value, def Value) Value {
	i := match_getindex(ts, self, index)

	if i < 0 {
		return NULL
	}

	return match_getslice_by_index(ts, self, i, def)
}

/*[clinic input]
@permit_long_summary
_sre.SRE_Match.expand

    template: object

Return the string obtained by doing backslash substitution on the string template, as done by the sub() method.
[clinic start generated code]*/

const _sre_SRE_Match_expand__doc__ = "expand($self, /, template)\n" +
	"--\n" +
	"\n" +
	"Return the string obtained by doing backslash substitution on the string template, as done by the sub() method."

var _sre_SRE_Match_expand_parser = _PyArg_Parser{keywords: []string{"template"}, fname: "expand"}

func _sre_SRE_Match_expand(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var template Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Match_expand_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	template = args[0]
	return _sre_SRE_Match_expand_impl(ts, _MatchObject_CAST(self), template)
}

func _sre_SRE_Match_expand_impl(ts *ThreadState, self *MatchObject, template Value) Value {
	module_state := get_sre_module_state_by_class(ts, Py_TYPE(valueOf(self)))
	filter := compile_template(ts, module_state, self.pattern, template)
	if filter.IsNULL() {
		return NULL
	}
	result := expand_template(ts, _TemplateObject_CAST(filter), self)
	return result
}

func match_group(ts *ThreadState, op Value, args *TupleObject) Value {
	self := _MatchObject_CAST(op)
	var result Value
	var i, size int

	size = PyTuple_GET_SIZE(args)

	switch size {
	case 0:
		result = match_getslice(ts, self, _PyLong_GetZero(), Py_None)
	case 1:
		result = match_getslice(ts, self, PyTuple_GET_ITEM(args, 0), Py_None)
	default:
		/* fetch multiple items */
		tuple := PyTuple_New(size)
		for i = 0; i < size; i++ {
			item := match_getslice(ts,
				self, PyTuple_GET_ITEM(args, i), Py_None,
			)
			if item.IsNULL() {
				return NULL
			}
			PyTuple_SET_ITEM(tuple, i, item)
		}
		result = tuple.value()
	}
	return result
}

func match_getitem(ts *ThreadState, op Value, name Value) Value {
	self := _MatchObject_CAST(op)
	return match_getslice(ts, self, name, Py_None)
}

/*[clinic input]
_sre.SRE_Match.groups

    default: object = None
        Is used for groups that did not participate in the match.

Return a tuple containing all the subgroups of the match, from 1.
[clinic start generated code]*/

const _sre_SRE_Match_groups__doc__ = "groups($self, /, default=None)\n" +
	"--\n" +
	"\n" +
	"Return a tuple containing all the subgroups of the match, from 1.\n" +
	"\n" +
	"  default\n" +
	"    Is used for groups that did not participate in the match."

var _sre_SRE_Match_groups_parser = _PyArg_Parser{keywords: []string{"default"}, fname: "groups"}

func _sre_SRE_Match_groups(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + len(kwnames) - 0
	default_value := Py_None

	if kwnames == nil && len(args) == 0 {
		return _sre_SRE_Match_groups_impl(ts, _MatchObject_CAST(self), Py_None)
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Match_groups_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	default_value = args[0]
skip_optional_pos:
	return _sre_SRE_Match_groups_impl(ts, _MatchObject_CAST(self), default_value)
}

func _sre_SRE_Match_groups_impl(ts *ThreadState, self *MatchObject, default_value Value) Value {
	var result *TupleObject
	var index int

	result = PyTuple_New(self.groups - 1)

	for index = 1; index < self.groups; index++ {
		var item Value
		item = match_getslice_by_index(ts, self, index, default_value)
		if item.IsNULL() {
			return NULL
		}
		PyTuple_SET_ITEM(result, index-1, item)
	}

	return result.value()
}

/*[clinic input]
@permit_long_summary
_sre.SRE_Match.groupdict

    default: object = None
        Is used for groups that did not participate in the match.

Return a dictionary containing all the named subgroups of the match, keyed by the subgroup name.
[clinic start generated code]*/

const _sre_SRE_Match_groupdict__doc__ = "groupdict($self, /, default=None)\n" +
	"--\n" +
	"\n" +
	"Return a dictionary containing all the named subgroups of the match, keyed by the subgroup name.\n" +
	"\n" +
	"  default\n" +
	"    Is used for groups that did not participate in the match."

var _sre_SRE_Match_groupdict_parser = _PyArg_Parser{keywords: []string{"default"}, fname: "groupdict"}

func _sre_SRE_Match_groupdict(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + len(kwnames) - 0
	default_value := Py_None

	if kwnames == nil && len(args) == 0 {
		return _sre_SRE_Match_groupdict_impl(ts, _MatchObject_CAST(self), Py_None)
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sre_SRE_Match_groupdict_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	default_value = args[0]
skip_optional_pos:
	return _sre_SRE_Match_groupdict_impl(ts, _MatchObject_CAST(self), default_value)
}

func _sre_SRE_Match_groupdict_impl(ts *ThreadState, self *MatchObject, default_value Value) Value {
	var result Value
	var key Value
	var value Value
	var pos int
	var hash Py_hash_t

	result = PyDict_New()
	if self.pattern.groupindex.IsNULL() {
		return result
	}

	for _PyDict_Next(self.pattern.groupindex, &pos, &key, &value, &hash) {
		var status int
		// orochi: value is the number of the group, which C looks up again
		// by its name.
		if i := match_getindex(ts, self, value); i >= 0 {
			value = match_getslice_by_index(ts, self, i, default_value)
		} else {
			value = NULL
		}
		if value.IsNULL() {
			return NULL
		}
		status = _PyDict_SetItem_KnownHash(ts, result, key, value, hash)
		if status < 0 {
			return NULL
		}
	}

	return result
}

/*[clinic input]
_sre.SRE_Match.start -> Py_ssize_t

    group: object(c_default="NULL") = 0
    /

Return index of the start of the substring matched by group.
[clinic start generated code]*/

const _sre_SRE_Match_start__doc__ = "start($self, group=0, /)\n" +
	"--\n" +
	"\n" +
	"Return index of the start of the substring matched by group."

func _sre_SRE_Match_start(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	var group Value
	var _return_value int

	if !_PyArg_CheckPositional(ts, "start", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	group = args[0]
skip_optional:
	_return_value = _sre_SRE_Match_start_impl(ts, _MatchObject_CAST(self), group)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(_return_value)
}

func _sre_SRE_Match_start_impl(ts *ThreadState, self *MatchObject, group Value) int {
	index := match_getindex(ts, self, group)

	if index < 0 {
		return -1
	}

	/* mark is -1 if group is undefined */
	return self.mark[index*2]
}

/*[clinic input]
_sre.SRE_Match.end -> Py_ssize_t

    group: object(c_default="NULL") = 0
    /

Return index of the end of the substring matched by group.
[clinic start generated code]*/

const _sre_SRE_Match_end__doc__ = "end($self, group=0, /)\n" +
	"--\n" +
	"\n" +
	"Return index of the end of the substring matched by group."

func _sre_SRE_Match_end(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	var group Value
	var _return_value int

	if !_PyArg_CheckPositional(ts, "end", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	group = args[0]
skip_optional:
	_return_value = _sre_SRE_Match_end_impl(ts, _MatchObject_CAST(self), group)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(_return_value)
}

func _sre_SRE_Match_end_impl(ts *ThreadState, self *MatchObject, group Value) int {
	index := match_getindex(ts, self, group)

	if index < 0 {
		return -1
	}

	/* mark is -1 if group is undefined */
	return self.mark[index*2+1]
}

func _pair(i1, i2 int) Value {
	var pair *TupleObject
	var item Value

	pair = PyTuple_New(2)

	item = PyLong_FromSsize_t(i1)
	PyTuple_SET_ITEM(pair, 0, item)

	item = PyLong_FromSsize_t(i2)
	PyTuple_SET_ITEM(pair, 1, item)

	return pair.value()
}

/*[clinic input]
@permit_long_summary
_sre.SRE_Match.span

    group: object(c_default="NULL") = 0
    /

For match object m, return the 2-tuple (m.start(group), m.end(group)).
[clinic start generated code]*/

const _sre_SRE_Match_span__doc__ = "span($self, group=0, /)\n" +
	"--\n" +
	"\n" +
	"For match object m, return the 2-tuple (m.start(group), m.end(group))."

func _sre_SRE_Match_span(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	var group Value

	if !_PyArg_CheckPositional(ts, "span", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	group = args[0]
skip_optional:
	return _sre_SRE_Match_span_impl(ts, _MatchObject_CAST(self), group)
}

func _sre_SRE_Match_span_impl(ts *ThreadState, self *MatchObject, group Value) Value {
	index := match_getindex(ts, self, group)

	if index < 0 {
		return NULL
	}

	/* marks are -1 if group is undefined */
	return _pair(self.mark[index*2], self.mark[index*2+1])
}

func match_regs(ts *ThreadState, self *MatchObject) Value {
	var regs *TupleObject
	var item Value
	var index int

	regs = PyTuple_New(self.groups)

	for index = 0; index < self.groups; index++ {
		item = _pair(self.mark[index*2], self.mark[index*2+1])
		PyTuple_SET_ITEM(regs, index, item)
	}

	self.regs = regs.value()

	return regs.value()
}

/*[clinic input]
_sre.SRE_Match.__copy__

[clinic start generated code]*/

const _sre_SRE_Match___copy____doc__ = "__copy__($self, /)\n" +
	"--\n" +
	"\n"

func _sre_SRE_Match___copy__(ts *ThreadState, self Value) Value {
	return _sre_SRE_Match___copy___impl(ts, _MatchObject_CAST(self))
}

func _sre_SRE_Match___copy___impl(ts *ThreadState, self *MatchObject) Value {
	return valueOf(self)
}

/*[clinic input]
_sre.SRE_Match.__deepcopy__

    memo: object
    /

[clinic start generated code]*/

const _sre_SRE_Match___deepcopy____doc__ = "__deepcopy__($self, memo, /)\n" +
	"--\n" +
	"\n"

func _sre_SRE_Match___deepcopy__(ts *ThreadState, self, memo Value) Value {
	return _sre_SRE_Match___deepcopy___impl(ts, _MatchObject_CAST(self), memo)
}

func _sre_SRE_Match___deepcopy___impl(ts *ThreadState, self *MatchObject, memo Value) Value {
	return valueOf(self)
}

const match_doc = "The result of re.search(), re.prefixmatch(), and re.fullmatch().\n" +
	"Match objects always have a boolean value of True."

const match_group_doc = "group([group1, ...]) -> str or tuple.\n" +
	"    Return subgroup(s) of the match by indices or names.\n" +
	"    For 0 returns the entire match."

func match_lastindex_get(ts *ThreadState, op Value, closure any) Value {
	self := _MatchObject_CAST(op)
	if self.lastindex >= 0 {
		return PyLong_FromSsize_t(self.lastindex)
	}
	return Py_None
}

func match_lastgroup_get(ts *ThreadState, op Value, closure any) Value {
	self := _MatchObject_CAST(op)
	if !self.pattern.indexgroup.IsNULL() &&
		self.lastindex >= 0 &&
		self.lastindex < PyTuple_GET_SIZE(asTuple(self.pattern.indexgroup)) {
		result := PyTuple_GET_ITEM(asTuple(self.pattern.indexgroup),
			self.lastindex)
		return result
	}
	return Py_None
}

func match_regs_get(ts *ThreadState, op Value, closure any) Value {
	self := _MatchObject_CAST(op)
	if !self.regs.IsNULL() {
		return self.regs
	} else {
		return match_regs(ts, self)
	}
}

func match_repr(ts *ThreadState, op Value) Value {
	self := _MatchObject_CAST(op)
	var result Value
	group0 := match_getslice_by_index(ts, self, 0, Py_None)
	if group0.IsNULL() {
		return NULL
	}
	result = PyUnicode_FromFormat(ts,
		"<%s object; span=(%zd, %zd), match=%.50R>",
		Py_TYPE(op).TpName,
		self.mark[0], self.mark[1], group0)
	return result
}

func pattern_new_match(ts *ThreadState, module_state *_sremodulestate,
	pattern *PatternObject,
	state *SRE_STATE,
	status int) Value {
	/* create match object (from state object) */

	var match *MatchObject
	var i, j int

	if status > 0 {

		/* create match object (with room for extra group marks) */
		/* coverity[ampersand_in_size] */
		// PyObject_GC_NewVar(MatchObject, module_state->Match_Type,
		// 2*(pattern->groups+1)). orochi: see the header.
		if allocTooLarge(2 * (pattern.groups + 1) * sre_sizeof_ptr) {
			return PyErr_NoMemory(ts)
		}
		match = newMatchObject(pattern.groups)
		match.Object.ObType = module_state.Match_Type

		match.pattern = pattern

		match.string_ = state.string_

		match.regs = NULL
		match.groups = pattern.groups + 1

		/* fill in group slices */

		// base = (char*) state->beginning; n = state->charsize: orochi:
		// the pointers are offsets (see the header).

		match.mark[0] = state.start
		match.mark[1] = state.ptr

		for i, j = 0, 0; i < pattern.groups; i, j = i+1, j+2 {
			if j+1 <= state.lastmark && state.mark[j] != -1 && state.mark[j+1] != -1 {
				match.mark[j+2] = state.mark[j]
				match.mark[j+3] = state.mark[j+1]

				/* check wrong span */
				if match.mark[j+2] > match.mark[j+3] {
					PyErr_SetString(ts, PyExc_SystemError,
						"The span of capturing group is wrong,"+
							" please report a bug for the re module.")
					return NULL
				}
			} else {
				match.mark[j+2] = -1 /* undefined */
				match.mark[j+3] = -1
			}
		}

		match.pos = state.pos
		match.endpos = state.endpos

		match.lastindex = state.lastindex

		return valueOf(match)

	} else if status == 0 {

		/* no match */
		return Py_None

	}

	/* internal error */
	pattern_error(ts, status)
	return NULL
}

/* -------------------------------------------------------------------- */
/* scanner methods (experimental) */

func scanner_begin(ts *ThreadState, self *ScannerObject) bool {
	was_executing := self.executing
	self.executing = 1
	if was_executing != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"regular expression scanner already executing")
		return false
	}
	return true
}

func scanner_end(self *ScannerObject) {
	self.executing = 0
}

/*[clinic input]
_sre.SRE_Scanner.prefixmatch

    cls: defining_class
    /

[clinic start generated code]*/

const _sre_SRE_Scanner_prefixmatch__doc__ = "prefixmatch($self, /)\n" +
	"--\n" +
	"\n"

func _sre_SRE_Scanner_prefixmatch(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "prefixmatch() takes no arguments")
		return NULL
	}
	return _sre_SRE_Scanner_prefixmatch_impl(ts, _ScannerObject_CAST(self), cls)
}

func _sre_SRE_Scanner_prefixmatch_impl(ts *ThreadState, self *ScannerObject, cls *TypeObject) Value {
	module_state := get_sre_module_state_by_class(ts, cls)
	state := &self.state
	var match Value
	var status int

	if !scanner_begin(ts, self) {
		return NULL
	}
	if state.start == -1 { // NULL
		scanner_end(self)
		return Py_None
	}

	if !state_take_memory(ts, state, self.pattern) {
		scanner_end(self)
		return NULL
	}
	state_reset(state)

	state.ptr = state.start

	status = sre_match(ts, state, PatternObject_GetCode(self.pattern))
	if PyErr_Occurred(ts) != nil {
		state_give_memory(ts, state)
		scanner_end(self)
		return NULL
	}

	match = pattern_new_match(ts, module_state, self.pattern,
		state, status)
	state_give_memory(ts, state)

	if status == 0 {
		state.start = -1 // NULL
		// orochi: the scanner is exhausted; release the buffer of its
		// string, as scanner_dealloc does (see the header).
		scanner_release_export(ts, self)
	} else {
		state.must_advance = b2i(state.ptr == state.start)
		state.start = state.ptr
	}

	scanner_end(self)
	return match
}

/*[clinic input]
_sre.SRE_Scanner.search

    cls: defining_class
    /

[clinic start generated code]*/

const _sre_SRE_Scanner_search__doc__ = "search($self, /)\n" +
	"--\n" +
	"\n"

func _sre_SRE_Scanner_search(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "search() takes no arguments")
		return NULL
	}
	return _sre_SRE_Scanner_search_impl(ts, _ScannerObject_CAST(self), cls)
}

func _sre_SRE_Scanner_search_impl(ts *ThreadState, self *ScannerObject, cls *TypeObject) Value {
	module_state := get_sre_module_state_by_class(ts, cls)
	state := &self.state
	var match Value
	var status int

	if !scanner_begin(ts, self) {
		return NULL
	}
	if state.start == -1 { // NULL
		scanner_end(self)
		return Py_None
	}

	if !state_take_memory(ts, state, self.pattern) {
		scanner_end(self)
		return NULL
	}
	state_reset(state)

	state.ptr = state.start

	status = sre_search(ts, state, PatternObject_GetCode(self.pattern))
	if PyErr_Occurred(ts) != nil {
		state_give_memory(ts, state)
		scanner_end(self)
		return NULL
	}

	match = pattern_new_match(ts, module_state, self.pattern,
		state, status)
	state_give_memory(ts, state)

	if status == 0 {
		state.start = -1 // NULL
		// orochi: the scanner is exhausted; release the buffer of its
		// string, as scanner_dealloc does (see the header).
		scanner_release_export(ts, self)
	} else {
		state.must_advance = b2i(state.ptr == state.start)
		state.start = state.ptr
	}

	scanner_end(self)
	return match
}

func pattern_scanner(ts *ThreadState, module_state *_sremodulestate,
	self *PatternObject,
	string_ Value,
	pos int,
	endpos int) Value {
	var scanner *ScannerObject

	/* create scanner object */
	scanner = &ScannerObject{Object: Object{ObType: module_state.Scanner_Type}} // PyObject_GC_New(ScannerObject, module_state->Scanner_Type)
	scanner.pattern = nil
	scanner.executing = 0

	/* create search state object */
	if state_init(ts, &scanner.state, self, string_, pos, endpos).IsNULL() {
		return NULL
	}
	// orochi: a scanner has the memory of the marks and of the data stack
	// during a search only.
	state_give_memory(ts, &scanner.state)

	scanner.pattern = self
	memoryview_track_scanner(ts, scanner)

	return valueOf(scanner)
}

// scanner_release_export gives back the buffer of an exhausted scanner,
// exactly once across the explicit release here, the Go cleanup of a
// dropped scanner and a scan release (memoryview_exports.go).
func scanner_release_export(ts *ThreadState, self *ScannerObject) {
	st := self.exportState
	if st == nil {
		if self.state.buffer != nil && !self.state.buffer.Obj.IsNULL() {
			PyBuffer_Release(ts, self.state.buffer)
		}
		return
	}
	if self.state.buffer != nil {
		self.state.buffer.Obj = NULL
	}
	if memoryview_export_withdraw(st) {
		if buf := st.releaseBuffer(); buf != nil {
			PyBuffer_Release(ts, buf)
		}
	}
}

/* -------------------------------------------------------------------- */
/* template methods */

func expand_template(ts *ThreadState, self *TemplateObject, match *MatchObject) Value {
	if len(self.items) == 0 { // Py_SIZE(self) == 0
		return self.literal
	}

	var result Value
	count := 0 // the number of non-empty chunks
	/* For small number of strings use a buffer allocated on the stack,
	 * otherwise use a list object. */
	var buffer [10]Value
	out := buffer[:]
	var list *ListObject
	if self.chunks > len(buffer) ||
		!PyUnicode_Check(self.literal) {
		list = PyList_New(self.chunks)
		out = list.ObItem // &PyList_GET_ITEM(list, 0)
	}

	out[count] = self.literal
	count++
	for i := 0; i < len(self.items); i++ {
		index := self.items[i].index
		if index >= match.groups {
			PyErr_SetString(ts, PyExc_IndexError, "no such group")
			goto cleanup
		}
		item := match_getslice_by_index(ts, match, index, Py_None)
		if item.IsNULL() {
			goto cleanup
		}
		if !Is(item, Py_None) {
			out[count] = item
			count++
		}

		literal := self.items[i].literal
		if !literal.IsNULL() {
			out[count] = literal
			count++
		}
	}

	if PyUnicode_Check(self.literal) {
		result = _PyUnicode_JoinArray(ts, unicode_empty.value(), out[:count])
	} else {
		list.ObItem = list.ObItem[:count] // Py_SET_SIZE(list, count)
		result = PyBytes_Join(ts, valueOf(emptyBytes), list.value())
	}

cleanup:
	return result
}

func pattern_hash(ts *ThreadState, op Value) Py_hash_t {
	self := _PatternObject_CAST(op)

	var hash, hash2 Py_hash_t

	hash = PyObject_Hash(ts, self.pattern)
	if hash == -1 {
		return -1
	}

	hash2 = Py_HashBuffer(&_Py_HashSecret, unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(self.code))),
		SIZEOF_SRE_CODE*self.codesize))
	hash ^= hash2

	hash ^= Py_hash_t(self.flags)
	hash ^= Py_hash_t(self.isbytes)
	hash ^= Py_hash_t(self.codesize)

	if hash == -1 {
		hash = -2
	}
	return hash
}

func pattern_richcompare(ts *ThreadState, lefto, righto Value, op int) Value {
	tp := Py_TYPE(lefto)
	module_state := get_sre_module_state_by_class(ts, tp)
	var left, right *PatternObject
	var cmp int

	if op != Py_EQ && op != Py_NE {
		return Py_NotImplemented
	}

	if !Py_IS_TYPE(righto, module_state.Pattern_Type) {
		return Py_NotImplemented
	}

	if Is(lefto, righto) {
		/* a pattern is equal to itself */
		return PyBool_FromLong(op == Py_EQ)
	}

	left = _PatternObject_CAST(lefto)
	right = _PatternObject_CAST(righto)

	cmp = b2i(left.flags == right.flags &&
		left.isbytes == right.isbytes &&
		left.codesize == right.codesize)
	if cmp != 0 {
		/* Compare the code and the pattern because the same pattern can
		   produce different codes depending on the locale used to compile the
		   pattern when the re.LOCALE flag is used. Don't compare groups,
		   indexgroup nor groupindex: they are derivated from the pattern. */
		cmp = b2i(slices.Equal(left.code, right.code)) // memcmp(...) == 0
	}
	if cmp != 0 {
		cmp = PyObject_RichCompareBool(ts, left.pattern, right.pattern,
			Py_EQ)
		if cmp < 0 {
			return NULL
		}
	}
	if op == Py_NE {
		cmp = b2i(cmp == 0)
	}
	return PyBool_FromLong(cmp != 0)
}

// #include "clinic/sre.c.h": orochi: the parsing functions are above,
// each before its _impl.

var (
	_SRE_GETCODESIZE_METHODDEF = PyMethodDef{MlName: "getcodesize",
		MlMeth: methNoargs(_sre_getcodesize), MlFlags: METH_NOARGS,
		MlDoc: _sre_getcodesize__doc__}
	_SRE_ASCII_ISCASED_METHODDEF = PyMethodDef{MlName: "ascii_iscased",
		MlMeth: methO(_sre_ascii_iscased), MlFlags: METH_O,
		MlDoc: _sre_ascii_iscased__doc__}
	_SRE_UNICODE_ISCASED_METHODDEF = PyMethodDef{MlName: "unicode_iscased",
		MlMeth: methO(_sre_unicode_iscased), MlFlags: METH_O,
		MlDoc: _sre_unicode_iscased__doc__}
	_SRE_ASCII_TOLOWER_METHODDEF = PyMethodDef{MlName: "ascii_tolower",
		MlMeth: methO(_sre_ascii_tolower), MlFlags: METH_O,
		MlDoc: _sre_ascii_tolower__doc__}
	_SRE_UNICODE_TOLOWER_METHODDEF = PyMethodDef{MlName: "unicode_tolower",
		MlMeth: methO(_sre_unicode_tolower), MlFlags: METH_O,
		MlDoc: _sre_unicode_tolower__doc__}
	_SRE_SRE_PATTERN_PREFIXMATCH_METHODDEF = PyMethodDef{MlName: "prefixmatch",
		MlMeth: methMethod(_sre_SRE_Pattern_prefixmatch), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Pattern_prefixmatch__doc__}
	_SRE_SRE_PATTERN_FULLMATCH_METHODDEF = PyMethodDef{MlName: "fullmatch",
		MlMeth: methMethod(_sre_SRE_Pattern_fullmatch), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Pattern_fullmatch__doc__}
	_SRE_SRE_PATTERN_SEARCH_METHODDEF = PyMethodDef{MlName: "search",
		MlMeth: methMethod(_sre_SRE_Pattern_search), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Pattern_search__doc__}
	_SRE_SRE_PATTERN_FINDALL_METHODDEF = PyMethodDef{MlName: "findall",
		MlMeth: methFastcallKw(_sre_SRE_Pattern_findall), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Pattern_findall__doc__}
	_SRE_SRE_PATTERN_FINDITER_METHODDEF = PyMethodDef{MlName: "finditer",
		MlMeth: methMethod(_sre_SRE_Pattern_finditer), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Pattern_finditer__doc__}
	_SRE_SRE_PATTERN_SCANNER_METHODDEF = PyMethodDef{MlName: "scanner",
		MlMeth: methMethod(_sre_SRE_Pattern_scanner), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Pattern_scanner__doc__}
	_SRE_SRE_PATTERN_SPLIT_METHODDEF = PyMethodDef{MlName: "split",
		MlMeth: methFastcallKw(_sre_SRE_Pattern_split), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Pattern_split__doc__}
	_SRE_SRE_PATTERN_SUB_METHODDEF = PyMethodDef{MlName: "sub",
		MlMeth: methMethod(_sre_SRE_Pattern_sub), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Pattern_sub__doc__}
	_SRE_SRE_PATTERN_SUBN_METHODDEF = PyMethodDef{MlName: "subn",
		MlMeth: methMethod(_sre_SRE_Pattern_subn), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Pattern_subn__doc__}
	_SRE_SRE_PATTERN___COPY___METHODDEF = PyMethodDef{MlName: "__copy__",
		MlMeth: methNoargs(_sre_SRE_Pattern___copy__), MlFlags: METH_NOARGS,
		MlDoc: _sre_SRE_Pattern___copy____doc__}
	_SRE_SRE_PATTERN___DEEPCOPY___METHODDEF = PyMethodDef{MlName: "__deepcopy__",
		MlMeth: methO(_sre_SRE_Pattern___deepcopy__), MlFlags: METH_O,
		MlDoc: _sre_SRE_Pattern___deepcopy____doc__}
	_SRE_COMPILE_METHODDEF = PyMethodDef{MlName: "compile",
		MlMeth: methFastcallKw(_sre_compile), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_compile__doc__}
	_SRE_TEMPLATE_METHODDEF = PyMethodDef{MlName: "template",
		MlMeth: methFastcall(_sre_template), MlFlags: METH_FASTCALL,
		MlDoc: _sre_template__doc__}
	_SRE_SRE_MATCH_EXPAND_METHODDEF = PyMethodDef{MlName: "expand",
		MlMeth: methFastcallKw(_sre_SRE_Match_expand), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Match_expand__doc__}
	_SRE_SRE_MATCH_GROUPS_METHODDEF = PyMethodDef{MlName: "groups",
		MlMeth: methFastcallKw(_sre_SRE_Match_groups), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Match_groups__doc__}
	_SRE_SRE_MATCH_GROUPDICT_METHODDEF = PyMethodDef{MlName: "groupdict",
		MlMeth: methFastcallKw(_sre_SRE_Match_groupdict), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Match_groupdict__doc__}
	_SRE_SRE_MATCH_START_METHODDEF = PyMethodDef{MlName: "start",
		MlMeth: methFastcall(_sre_SRE_Match_start), MlFlags: METH_FASTCALL,
		MlDoc: _sre_SRE_Match_start__doc__}
	_SRE_SRE_MATCH_END_METHODDEF = PyMethodDef{MlName: "end",
		MlMeth: methFastcall(_sre_SRE_Match_end), MlFlags: METH_FASTCALL,
		MlDoc: _sre_SRE_Match_end__doc__}
	_SRE_SRE_MATCH_SPAN_METHODDEF = PyMethodDef{MlName: "span",
		MlMeth: methFastcall(_sre_SRE_Match_span), MlFlags: METH_FASTCALL,
		MlDoc: _sre_SRE_Match_span__doc__}
	_SRE_SRE_MATCH___COPY___METHODDEF = PyMethodDef{MlName: "__copy__",
		MlMeth: methNoargs(_sre_SRE_Match___copy__), MlFlags: METH_NOARGS,
		MlDoc: _sre_SRE_Match___copy____doc__}
	_SRE_SRE_MATCH___DEEPCOPY___METHODDEF = PyMethodDef{MlName: "__deepcopy__",
		MlMeth: methO(_sre_SRE_Match___deepcopy__), MlFlags: METH_O,
		MlDoc: _sre_SRE_Match___deepcopy____doc__}
	_SRE_SRE_SCANNER_PREFIXMATCH_METHODDEF = PyMethodDef{MlName: "prefixmatch",
		MlMeth: methMethod(_sre_SRE_Scanner_prefixmatch), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Scanner_prefixmatch__doc__}
	_SRE_SRE_SCANNER_SEARCH_METHODDEF = PyMethodDef{MlName: "search",
		MlMeth: methMethod(_sre_SRE_Scanner_search), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Scanner_search__doc__}
)

var pattern_methods = []PyMethodDef{
	_SRE_SRE_PATTERN_PREFIXMATCH_METHODDEF,
	// "match" reuses the prefixmatch Clinic-generated parser and impl to
	// avoid duplicating the argument parsing boilerplate code.
	{MlName: "match",
		MlMeth: methMethod(_sre_SRE_Pattern_prefixmatch), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Pattern_prefixmatch__doc__},
	_SRE_SRE_PATTERN_FULLMATCH_METHODDEF,
	_SRE_SRE_PATTERN_SEARCH_METHODDEF,
	_SRE_SRE_PATTERN_SUB_METHODDEF,
	_SRE_SRE_PATTERN_SUBN_METHODDEF,
	_SRE_SRE_PATTERN_FINDALL_METHODDEF,
	_SRE_SRE_PATTERN_SPLIT_METHODDEF,
	_SRE_SRE_PATTERN_FINDITER_METHODDEF,
	_SRE_SRE_PATTERN_SCANNER_METHODDEF,
	_SRE_SRE_PATTERN___COPY___METHODDEF,
	_SRE_SRE_PATTERN___DEEPCOPY___METHODDEF,
	// _SRE_SRE_PATTERN__FAIL_AFTER_METHODDEF: Py_DEBUG only (see the
	// header).
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
		MlDoc: "Patterns are generic over the type of string they handle (str or bytes)"},
}

var pattern_getset = []PyGetSetDef{
	{Name: "groupindex", Get: pattern_groupindex,
		Doc: "A dictionary mapping group names to group numbers."},
}

// PAT_OFF(x): orochi: each member reads its field (see PyMemberDef).
var pattern_members = []PyMemberDef{
	{Name: "pattern", Get: func(ts *ThreadState, obj Value) Value { // _Py_T_OBJECT
		if v := _PatternObject_CAST(obj).pattern; !v.IsNULL() {
			return v
		}
		return Py_None
	}, Flags: Py_READONLY, ReadOnly: true,
		Doc: "The pattern string from which the RE object was compiled."},
	{Name: "flags", Get: func(ts *ThreadState, obj Value) Value { // Py_T_INT
		return PyLong_FromLong(int64(_PatternObject_CAST(obj).flags))
	}, Flags: Py_READONLY, ReadOnly: true,
		Doc: "The regex matching flags."},
	{Name: "groups", Get: func(ts *ThreadState, obj Value) Value { // Py_T_PYSSIZET
		return PyLong_FromSsize_t(_PatternObject_CAST(obj).groups)
	}, Flags: Py_READONLY, ReadOnly: true,
		Doc: "The number of capturing groups in the pattern."},
	// __weaklistoffset__ is TpWeaklistoffset (see the header).
}

var match_methods = []PyMethodDef{
	{MlName: "group", MlMeth: methVarargs(match_group), MlFlags: METH_VARARGS, MlDoc: match_group_doc},
	_SRE_SRE_MATCH_START_METHODDEF,
	_SRE_SRE_MATCH_END_METHODDEF,
	_SRE_SRE_MATCH_SPAN_METHODDEF,
	_SRE_SRE_MATCH_GROUPS_METHODDEF,
	_SRE_SRE_MATCH_GROUPDICT_METHODDEF,
	_SRE_SRE_MATCH_EXPAND_METHODDEF,
	_SRE_SRE_MATCH___COPY___METHODDEF,
	_SRE_SRE_MATCH___DEEPCOPY___METHODDEF,
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
		MlDoc: "Matches are generic over the type of string which was matched (str or bytes)"},
}

var match_getset = []PyGetSetDef{
	{Name: "lastindex", Get: match_lastindex_get,
		Doc: "The integer index of the last matched capturing group."},
	{Name: "lastgroup", Get: match_lastgroup_get,
		Doc: "The name of the last matched capturing group."},
	{Name: "regs", Get: match_regs_get},
}

// MATCH_OFF(x): orochi: each member reads its field (see PyMemberDef).
var match_members = []PyMemberDef{
	{Name: "string", Get: func(ts *ThreadState, obj Value) Value { // _Py_T_OBJECT
		if v := _MatchObject_CAST(obj).string_; !v.IsNULL() {
			return v
		}
		return Py_None
	}, Flags: Py_READONLY, ReadOnly: true,
		Doc: "The string passed to match() or search()."},
	{Name: "re", Get: func(ts *ThreadState, obj Value) Value { // _Py_T_OBJECT
		if p := _MatchObject_CAST(obj).pattern; p != nil {
			return valueOf(p)
		}
		return Py_None
	}, Flags: Py_READONLY, ReadOnly: true,
		Doc: "The regular expression object."},
	{Name: "pos", Get: func(ts *ThreadState, obj Value) Value { // Py_T_PYSSIZET
		return PyLong_FromSsize_t(_MatchObject_CAST(obj).pos)
	}, Flags: Py_READONLY, ReadOnly: true,
		Doc: "The index into the string at which the RE engine started looking for a match."},
	{Name: "endpos", Get: func(ts *ThreadState, obj Value) Value { // Py_T_PYSSIZET
		return PyLong_FromSsize_t(_MatchObject_CAST(obj).endpos)
	}, Flags: Py_READONLY, ReadOnly: true,
		Doc: "The index into the string beyond which the RE engine will not go."},
}

/* FIXME: implement setattr("string", None) as a special case (to
   detach the associated string, if any */

var scanner_methods = []PyMethodDef{
	_SRE_SRE_SCANNER_PREFIXMATCH_METHODDEF,
	// "match" reuses the prefixmatch Clinic-generated parser and impl to
	// avoid duplicating the argument parsing boilerplate code.
	{MlName: "match",
		MlMeth: methMethod(_sre_SRE_Scanner_prefixmatch), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sre_SRE_Scanner_prefixmatch__doc__},
	_SRE_SRE_SCANNER_SEARCH_METHODDEF,
}

// SCAN_OFF(x): orochi: the member reads its field (see PyMemberDef).
var scanner_members = []PyMemberDef{
	{Name: "pattern", Get: func(ts *ThreadState, obj Value) Value { // _Py_T_OBJECT
		if p := _ScannerObject_CAST(obj).pattern; p != nil {
			return valueOf(p)
		}
		return Py_None
	}, Flags: Py_READONLY, ReadOnly: true},
}

var _sre_functions = []PyMethodDef{
	_SRE_COMPILE_METHODDEF,
	_SRE_TEMPLATE_METHODDEF,
	_SRE_GETCODESIZE_METHODDEF,
	_SRE_ASCII_ISCASED_METHODDEF,
	_SRE_UNICODE_ISCASED_METHODDEF,
	_SRE_ASCII_TOLOWER_METHODDEF,
	_SRE_UNICODE_TOLOWER_METHODDEF,
}

// The types of the module (orochi: static types; see the header).
var (
	Pattern_Type  TypeObject
	Match_Type    TypeObject
	Scanner_Type  TypeObject
	Template_Type TypeObject
)

func sre_exec(ts *ThreadState, m Value) int {
	var state *_sremodulestate

	/* Create heap types */
	// orochi: the types are static and the state is the interpreter's
	// (see the header).
	state = _sre_GetState(ts)
	PyModule_SetState(m, state)

	if PyModule_AddIntConstant(ts, m, "MAGIC", SRE_MAGIC) < 0 {
		return -1
	}

	if PyModule_AddIntConstant(ts, m, "CODESIZE", SIZEOF_SRE_CODE) < 0 {
		return -1
	}

	// ADD_ULONG_CONSTANT(m, "MAXREPEAT", SRE_MAXREPEAT)
	if PyModule_Add(ts, m, "MAXREPEAT", PyLong_FromUnsignedLong(uint64(SRE_MAXREPEAT))) < 0 {
		return -1
	}
	// ADD_ULONG_CONSTANT(m, "MAXGROUPS", SRE_MAXGROUPS)
	if PyModule_Add(ts, m, "MAXGROUPS", PyLong_FromUnsignedLong(uint64(SRE_MAXGROUPS))) < 0 {
		return -1
	}

	if PyModule_AddStringConstant(ts, m, "copyright", sre_copyright) < 0 {
		return -1
	}

	return 0
}

var sremodule = PyModuleDef{
	MName:    "_sre",
	MMethods: _sre_functions,
	MExec:    sre_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__sre makes the _sre module.
func PyInit__sre(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &sremodule)
}

var match_slots = TypeSlots{
	PyMappingMethods: PyMappingMethods{MpSubscript: match_getitem},
}

func init() {
	// pattern_slots and pattern_spec.
	Pattern_Type = TypeObject{
		TpName:           "re.Pattern",
		specSlots:        true,
		TpBasicsize:      96,              // sizeof(PatternObject)
		TpItemsize:       SIZEOF_SRE_CODE, // sizeof(SRE_CODE)
		TpRepr:           pattern_repr,
		TpHash:           pattern_hash,
		TpDoc:            pattern_doc,
		TpRichcompare:    pattern_richcompare,
		TpMethods:        pattern_methods,
		TpMembers:        pattern_members,
		TpGetset:         pattern_getset,
		TpWeaklistoffset: 64, // offsetof(PatternObject, weakreflist): __weaklistoffset__
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_HAVE_GC,
		layout: layoutOfWeak(0, func(p *PatternObject) **weakrefList { return &p.weakreflist }),
	}

	// match_slots and match_spec.
	Match_Type = TypeObject{
		TpName:      "re.Match",
		specSlots:   true,
		TpBasicsize: 88, // sizeof(MatchObject)
		TpItemsize:  8,  // sizeof(Py_ssize_t)
		TpRepr:      match_repr,
		TpDoc:       match_doc,
		TpMethods:   match_methods,
		TpMembers:   match_members,
		TpGetset:    match_getset,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_HAVE_GC,

		/* As mapping.
		 *
		 * Match objects do not support length or assignment, but do support
		 * __getitem__.
		 */
		TypeSlots: &match_slots,
		layout:    layoutOf[MatchObject](0),
	}

	// scanner_slots and scanner_spec.
	Scanner_Type = TypeObject{
		holdsExport: true,
		TpName:      "_sre.SRE_Scanner",
		specSlots:   true,
		TpBasicsize: 264, // sizeof(ScannerObject)
		TpMethods:   scanner_methods,
		TpMembers:   scanner_members,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[ScannerObject](0),
	}

	// template_slots and template_spec.
	Template_Type = TypeObject{
		TpName:      "_sre.SRE_Template",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(TemplateObject)
		TpItemsize:  16, // sizeof(((TemplateObject *)0)->items[0])
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[TemplateObject](0),
	}

	registerStaticType(&Pattern_Type)
	registerStaticType(&Match_Type)
	registerStaticType(&Scanner_Type)
	registerStaticType(&Template_Type)

	PyImport_AppendInittab("_sre", PyInit__sre)
}
