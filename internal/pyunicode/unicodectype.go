// Objects/unicodectype.c of CPython 3.14.6.

package pyunicode

//go:generate python3 -I ../../tools/ucdgen/ucdgen.py

const (
	ALPHA_MASK          = 0x01
	DECIMAL_MASK        = 0x02
	DIGIT_MASK          = 0x04
	LOWER_MASK          = 0x08
	TITLE_MASK          = 0x40
	UPPER_MASK          = 0x80
	XID_START_MASK      = 0x100
	XID_CONTINUE_MASK   = 0x200
	PRINTABLE_MASK      = 0x400
	NUMERIC_MASK        = 0x800
	CASE_IGNORABLE_MASK = 0x1000
	CASED_MASK          = 0x2000
	EXTENDED_CASE_MASK  = 0x4000
)

type _PyUnicode_TypeRecord struct {
	/*
	   These are either deltas to the character or offsets in
	   _PyUnicode_ExtendedCase.
	*/
	Upper   int
	Lower   int
	Title   int
	Decimal uint8
	Digit   uint8
	Flags   uint16
}

func gettyperecord(code rune) int {
	index := 0
	if code >= 0 && code < 0x110000 {
		index = packedU16(unicodetype_index1, 2*(int(code)>>unicodetype_SHIFT))
		index = packedU16(unicodetype_index2, 2*((index<<unicodetype_SHIFT)+int(code&((1<<unicodetype_SHIFT)-1))))
	}
	return index
}

/* Returns the titlecase Unicode characters corresponding to ch or just
   ch if no titlecase mapping is known. */

func _PyUnicode_ToTitlecase(ch rune) rune {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	if ctype.Flags&EXTENDED_CASE_MASK != 0 {
		return _PyUnicode_ExtendedCase[ctype.Title&0xFFFF]
	}
	return ch + rune(ctype.Title)
}

/* Returns 1 for Unicode characters having the category 'Lt', 0
   otherwise. */

func _PyUnicode_IsTitlecase(ch rune) bool {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	return ctype.Flags&TITLE_MASK != 0
}

/* Returns 1 for Unicode characters having the XID_Start property, 0
   otherwise. */

func _PyUnicode_IsXidStart(ch rune) bool {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	return ctype.Flags&XID_START_MASK != 0
}

/* Returns 1 for Unicode characters having the XID_Continue property,
   0 otherwise. */

func _PyUnicode_IsXidContinue(ch rune) bool {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	return ctype.Flags&XID_CONTINUE_MASK != 0
}

/* Returns the integer decimal (0-9) for Unicode characters having
   this property, -1 otherwise. */

func _PyUnicode_ToDecimalDigit(ch rune) int {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	if ctype.Flags&DECIMAL_MASK != 0 {
		return int(ctype.Decimal)
	}
	return -1
}

func _PyUnicode_IsDecimalDigit(ch rune) bool {
	return _PyUnicode_ToDecimalDigit(ch) >= 0
}

/* Returns the integer digit (0-9) for Unicode characters having
   this property, -1 otherwise. */

func _PyUnicode_ToDigit(ch rune) int {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	if ctype.Flags&DIGIT_MASK != 0 {
		return int(ctype.Digit)
	}
	return -1
}

func _PyUnicode_IsDigit(ch rune) bool {
	return _PyUnicode_ToDigit(ch) >= 0
}

/* Returns 1 for Unicode characters having the numeric property,
   0 otherwise. */

func _PyUnicode_IsNumeric(ch rune) bool {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	return ctype.Flags&NUMERIC_MASK != 0
}

/*
Returns 1 for Unicode characters that repr() may use in its output,

	and 0 for characters to be hex-escaped.

	See documentation of `str.isprintable` for details.
*/
func _PyUnicode_IsPrintable(ch rune) bool {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	return ctype.Flags&PRINTABLE_MASK != 0
}

/* Returns 1 for Unicode characters having the category 'Ll', 0
   otherwise. */

func _PyUnicode_IsLowercase(ch rune) bool {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	return ctype.Flags&LOWER_MASK != 0
}

/* Returns 1 for Unicode characters having the category 'Lu', 0
   otherwise. */

func _PyUnicode_IsUppercase(ch rune) bool {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	return ctype.Flags&UPPER_MASK != 0
}

/* Returns the uppercase Unicode characters corresponding to ch or just
   ch if no uppercase mapping is known. */

func _PyUnicode_ToUppercase(ch rune) rune {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	if ctype.Flags&EXTENDED_CASE_MASK != 0 {
		return _PyUnicode_ExtendedCase[ctype.Upper&0xFFFF]
	}
	return ch + rune(ctype.Upper)
}

/* Returns the lowercase Unicode characters corresponding to ch or just
   ch if no lowercase mapping is known. */

func _PyUnicode_ToLowercase(ch rune) rune {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	if ctype.Flags&EXTENDED_CASE_MASK != 0 {
		return _PyUnicode_ExtendedCase[ctype.Lower&0xFFFF]
	}
	return ch + rune(ctype.Lower)
}

func _PyUnicode_ToLowerFull(ch rune, res []rune) int {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	if ctype.Flags&EXTENDED_CASE_MASK != 0 {
		index := ctype.Lower & 0xFFFF
		n := ctype.Lower >> 24
		for i := 0; i < n; i++ {
			res[i] = _PyUnicode_ExtendedCase[index+i]
		}
		return n
	}
	res[0] = ch + rune(ctype.Lower)
	return 1
}

func _PyUnicode_ToTitleFull(ch rune, res []rune) int {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	if ctype.Flags&EXTENDED_CASE_MASK != 0 {
		index := ctype.Title & 0xFFFF
		n := ctype.Title >> 24
		for i := 0; i < n; i++ {
			res[i] = _PyUnicode_ExtendedCase[index+i]
		}
		return n
	}
	res[0] = ch + rune(ctype.Title)
	return 1
}

func _PyUnicode_ToUpperFull(ch rune, res []rune) int {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	if ctype.Flags&EXTENDED_CASE_MASK != 0 {
		index := ctype.Upper & 0xFFFF
		n := ctype.Upper >> 24
		for i := 0; i < n; i++ {
			res[i] = _PyUnicode_ExtendedCase[index+i]
		}
		return n
	}
	res[0] = ch + rune(ctype.Upper)
	return 1
}

func _PyUnicode_ToFoldedFull(ch rune, res []rune) int {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	if ctype.Flags&EXTENDED_CASE_MASK != 0 && (ctype.Lower>>20)&7 != 0 {
		index := (ctype.Lower & 0xFFFF) + (ctype.Lower >> 24)
		n := (ctype.Lower >> 20) & 7
		for i := 0; i < n; i++ {
			res[i] = _PyUnicode_ExtendedCase[index+i]
		}
		return n
	}
	return _PyUnicode_ToLowerFull(ch, res)
}

func _PyUnicode_IsCased(ch rune) bool {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	return ctype.Flags&CASED_MASK != 0
}

func _PyUnicode_IsCaseIgnorable(ch rune) bool {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	return ctype.Flags&CASE_IGNORABLE_MASK != 0
}

/* Returns 1 for Unicode characters having the category 'Ll', 'Lu', 'Lt',
   'Lo' or 'Lm',  0 otherwise. */

func _PyUnicode_IsAlpha(ch rune) bool {
	ctype := _PyUnicode_TypeRecords[gettyperecord(ch)]

	return ctype.Flags&ALPHA_MASK != 0
}

// packedU8, packedU16, packedU32 and packedU64 read little-endian values at
// byte offsets in the string-backed tables emitted by tools/ucdgen. orochi:
// the C headers use
// byte, uint16 and uint32 arrays; strings keep the generated Go source fast
// to compile while preserving the table bytes exactly.
func packedU8(s string, i int) int {
	return int(s[i])
}

func packedU16(s string, i int) int {
	return int(s[i]) | int(s[i+1])<<8
}

func packedU32(s string, i int) uint32 {
	return uint32(s[i]) | uint32(s[i+1])<<8 | uint32(s[i+2])<<16 | uint32(s[i+3])<<24
}

func packedU64(s string, i int) uint64 {
	return uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
		uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
}
