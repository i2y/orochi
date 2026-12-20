// Translates Modules/unicodedata.c and Modules/clinic/unicodedata.c.h of
// CPython 3.15.3: the unicodedata module (lookup, name, decimal, digit,
// numeric, category, bidirectional, combining, east_asian_width, mirrored,
// decomposition, normalize and is_normalized, which are functions of the
// module and methods of unicodedata.UCD; isxidstart, isxidcontinue, block,
// grapheme_cluster_break, indic_conjunct_break, extended_pictographic and
// iter_graphemes, with its Segment objects and GraphemeBreakIterator,
// which are functions of the module only), ucd_3_2_0 (the database of
// Unicode 3.2.0 that IDNA uses), unidata_version and the _ucnhash_CAPI
// capsule of the name database, with the _PyUnicode_Name_CAPI structure
// and PyUnicodeData_CAPSULE_NAME of Include/internal/pycore_ucnhash.h and
// PyOS_mystrnicmp of Python/pystrcmp.c.
//
// orochi: how this differs from CPython:
//   - The tables that unicodedata.c includes, unicodedata_db.h and
//     unicodename_db.h (with get_change_3_2_0 and normalization_3_2_0),
//     are internal/pyunicode's (database.go), under their C names with the
//     first letter in upper case; the tables packed into strings there are
//     functions of an index (pyunicode.Decomp_data(i) is decomp_data[i]).
//     internal/pyunicode also has its own translation of unicodedata.c over
//     runes and Go strings (unicodedata.go), for the parser, which runs
//     before there are objects.
//   - unicodedata.UCD is a static type (registerStaticType). CPython makes
//     it with PyType_FromSpec, a heap type per module object, which
//     orochi does not have yet. So its __flags__ lack Py_TPFLAGS_HEAPTYPE
//     and have _Py_TPFLAGS_STATIC_BUILTIN, its __dict__ has neither
//     __module__ nor __getattribute__ (add_operators gives a static type
//     no slot wrapper for a slot that object has, here tp_getattro), and
//     the module objects of all interpreters share one UCD type (each has
//     its own ucd_3_2_0 and capsule). ucd_traverse (which 3.15 replaces
//     with _PyObject_VisitType) and ucd_dealloc are left out: there is no
//     reference counting, and Go's collector frees UCD objects.
//   - unicodedata.Segment and unicodedata.GraphemeBreakIterator are
//     static types too, for the same reason. CPython makes them with
//     PyType_FromModuleAndSpec and keeps them in the module state
//     (unicodedatastate, m_size sizeof(unicodedatastate)) without adding
//     them to the module's dict; orochi needs no module state for them
//     (m_size 0), so unicodedata_traverse, unicodedata_clear and
//     unicodedata_free have no counterpart, and GBI_iternext's
//     PyType_GetModule is the static Segment type directly. Being static,
//     their __flags__ and __dict__ differ as UCD's do, except that the
//     slot wrappers of the slots their specs set (__repr__, __str__,
//     __iter__ and __next__) are in their dicts (specSlots). Their
//     dealloc and traverse functions are left out, as UCD's are.
//   - The rearrangement of the PyMem_Resize of the canonical ordering's
//     sortbuf and the cast of _getcode's namelen - prefixlen have no
//     counterpart: orochi has no PyMem, and the lengths are ints already.
//     Clinic's @permit_long_summary annotations change only how long
//     docstrings are checked, and unicodedata_slots' _Py_ABI_SLOT nothing
//     that orochi has.
//   - C's char buffers are []byte, with the length C passes (buflen) passed
//     too and a NUL ending the string in them; the names that C passes as a
//     const char * and a length are Go strings (which may hold NULs) and
//     the length. Where C reads a name past its length (PyOS_strnicmp stops
//     at a difference or a NUL: the NUL after lookup's argument, or the '}'
//     after the name of a \N{...} escape, which no prefix or syllable
//     has), the Go string reads as NUL past its end.
//     Py_UCS4 is rune, and C's unsigned int offsets and counts of the DAWG
//     are ints: they are never negative and never overflow. parse_hex_code's
//     (Py_UCS4)-1 is rune(-1), for which find_prefix_id returns -1 as it does
//     for 0xFFFFFFFF.
//   - nfd_nfkd grows its output buffer with slices.Grow where C reallocates
//     it 10 code points larger each time, which would be quadratic in Go,
//     where every reallocation copies the buffer. Its fixed stack and
//     nfc_nfkc's skipped array keep C's sizes, 20.
//   - nfc_nfkc's goto not_combinable, which jumps into the block of
//     "if (l == -1)", is one condition (Go cannot jump into a block).
//   - The canonical ordering reads the code units of the str that nfd_nfkd
//     made through the []byte of PyUnicode_DATA, which it writes
//     (unicodedata_READ), as C reads and writes one void *data.
//   - The PyMem_ allocations and their failures (PyErr_NoMemory) are gone:
//     a Go allocation does not fail.
//   - PyOS_mystrnicmp of Python/pystrcmp.c (PyOS_strnicmp is a macro for
//     it), which _getcode and find_syllable call, is translated here: it
//     has no other user yet.

package vm

import (
	"fmt"
	"math"
	"slices"
	"unsafe"

	"github.com/i2y/orochi/internal/pyunicode"
)

/* ------------------------------------------------------------------------

   unicodedata -- Provides access to the Unicode database.

   The current version number is reported in the unidata_version constant.

   Written by Marc-Andre Lemburg (mal@lemburg.com).
   Modified for Python 2.0 by Fredrik Lundh (fredrik@pythonware.com)
   Modified by Martin v. Löwis (martin@v.loewis.de)

   Copyright (c) Corporation for National Research Initiatives.

   ------------------------------------------------------------------------ */

/*[clinic input]
module unicodedata
class unicodedata.UCD 'PreviousDBVersion *' '<not used>'
[clinic start generated code]*/

/* character properties */

// _PyUnicode_DatabaseRecord holds the properties of a character (orochi:
// pyunicode's type, whose fields are C's in CamelCase):
//
//	category                  index into _PyUnicode_CategoryNames
//	combining                 combining class value 0 - 255
//	bidirectional             index into _PyUnicode_BidirectionalNames
//	mirrored                  true if mirrored in bidir mode
//	east_asian_width          index into _PyUnicode_EastAsianWidth
//	normalization_quick_check see is_normalized()
type _PyUnicode_DatabaseRecord = pyunicode.DatabaseRecord

// change_record holds the changes of a character in an old version of the
// database (orochi: pyunicode's type). The sequence of fields should be the
// same as in merge_old_version.
type change_record = pyunicode.ChangeRecord

/* data file generated by Tools/unicode/makeunicodedata.py */
// orochi: #include "unicodedata_db.h" is internal/pyunicode (see the header).

// _getrecord_ex returns the record of the properties of code.
func _getrecord_ex(code rune) *_PyUnicode_DatabaseRecord {
	var index int
	if code >= 0x110000 {
		index = 0
	} else {
		index = pyunicode.Index1(int(code >> pyunicode.SHIFT))
		index = pyunicode.Index2((index << pyunicode.SHIFT) + int(code&((1<<pyunicode.SHIFT)-1)))
	}

	return pyunicode.PyUnicode_Database_Records(index)
}

/* ------------- Previous-version API ------------------------------------- */

// PreviousDBVersion is a unicodedata.UCD object: a previous version of the
// database.
type PreviousDBVersion struct {
	Object
	name          string
	getrecord     func(rune) *change_record
	normalization func(rune) rune
}

// PreviousDBVersion_CAST returns the UCD object op refers to.
func PreviousDBVersion_CAST(op Value) *PreviousDBVersion { return cast[PreviousDBVersion](op.O) }

// orochi: #include "clinic/unicodedata.c.h": the parsing of each function's
// arguments comes before its _impl function below.

// get_old_record returns the change record of v in the version of self.
func get_old_record(self Value, v rune) *change_record {
	return PreviousDBVersion_CAST(self).getrecord(v)
}

// DB_members are the members of unicodedata.UCD.
var DB_members = []PyMemberDef{
	{
		Name: "unidata_version",
		// Py_T_STRING: a new str of the C string (None for NULL, which
		// name never is).
		Get: func(ts *ThreadState, obj Value) Value {
			return PyUnicode_FromString(PreviousDBVersion_CAST(obj).name)
		},
		Flags:    Py_READONLY,
		ReadOnly: true,
	},
}

// UCD_Check reports whether self is an unicodedata.UCD instance.
// If self is NULL (when the PyCapsule C API is used), return 0.
// PyModule_Check() is used to avoid having to retrieve the ucd_type.
// See unicodedata_functions comment to the rationale of this macro.
func UCD_Check(self Value) bool { return !self.IsNULL() && !PyModule_Check(self) }

// new_previous_version returns a new UCD object of ucd_type for the
// version name, whose changes getrecord and normalization give.
func new_previous_version(ucd_type *TypeObject,
	name string, getrecord func(rune) *change_record,
	normalization func(rune) rune) Value {
	var self *PreviousDBVersion
	self = &PreviousDBVersion{Object: Object{ObType: ucd_type}} // PyObject_GC_New(PreviousDBVersion, ucd_type)
	self.name = name
	self.getrecord = getrecord
	self.normalization = normalization
	return valueOf(self)
}

/* --- Module API --------------------------------------------------------- */

const unicodedata_UCD_decimal__doc__ = "decimal($self, chr, default=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"Converts a Unicode character into its equivalent decimal value.\n" +
	"\n" +
	"Returns the decimal value assigned to the character chr as integer.\n" +
	"If no such value is defined, default is returned, or, if not given,\n" +
	"ValueError is raised."

// unicodedata_UCD_decimal is the parsing of decimal's arguments that
// Argument Clinic generates.
func unicodedata_UCD_decimal(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var chr int
	default_value := NULL

	if !_PyArg_CheckPositional(ts, "decimal", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "decimal", "argument 1", "a unicode character", args[0])
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(args[0])) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"decimal(): argument 1 must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(args[0])))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(args[0]), 0))
	if nargs < 2 {
		goto skip_optional
	}
	default_value = args[1]
skip_optional:
	return_value = unicodedata_UCD_decimal_impl(ts, self, chr, default_value)

exit:
	return return_value
}

/*[clinic input]
unicodedata.UCD.decimal

    self: self
    chr: int(accept={str})
    default: object=NULL
    /

Converts a Unicode character into its equivalent decimal value.

Returns the decimal value assigned to the character chr as integer.
If no such value is defined, default is returned, or, if not given,
ValueError is raised.
[clinic start generated code]*/

func unicodedata_UCD_decimal_impl(ts *ThreadState, self Value, chr int,
	default_value Value) Value {
	have_old := 0
	var rc int
	c := rune(chr)

	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			/* unassigned */
			have_old = 1
			rc = -1
		} else if old.DecimalChanged != 0xFF {
			have_old = 1
			rc = int(old.DecimalChanged)
		}
	}

	if have_old == 0 {
		rc = Py_UNICODE_TODECIMAL(c)
	}
	if rc < 0 {
		if default_value.IsNULL() {
			PyErr_SetString(ts, PyExc_ValueError,
				"not a decimal")
			return NULL
		} else {
			return default_value
		}
	}
	return PyLong_FromLong(int64(rc))
}

const unicodedata_UCD_digit__doc__ = "digit($self, chr, default=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"Converts a Unicode character into its equivalent digit value.\n" +
	"\n" +
	"Returns the digit value assigned to the character chr as integer.\n" +
	"If no such value is defined, default is returned, or, if not given,\n" +
	"ValueError is raised."

// unicodedata_UCD_digit is the parsing of digit's arguments that Argument
// Clinic generates.
func unicodedata_UCD_digit(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var chr int
	default_value := NULL

	if !_PyArg_CheckPositional(ts, "digit", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "digit", "argument 1", "a unicode character", args[0])
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(args[0])) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"digit(): argument 1 must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(args[0])))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(args[0]), 0))
	if nargs < 2 {
		goto skip_optional
	}
	default_value = args[1]
skip_optional:
	return_value = unicodedata_UCD_digit_impl(ts, self, chr, default_value)

exit:
	return return_value
}

/*[clinic input]
unicodedata.UCD.digit

    self: self
    chr: int(accept={str})
    default: object=NULL
    /

Converts a Unicode character into its equivalent digit value.

Returns the digit value assigned to the character chr as integer.
If no such value is defined, default is returned, or, if not given,
ValueError is raised.
[clinic start generated code]*/

func unicodedata_UCD_digit_impl(ts *ThreadState, self Value, chr int, default_value Value) Value {
	var rc int
	c := rune(chr)
	rc = Py_UNICODE_TODIGIT(c)
	if rc < 0 {
		if default_value.IsNULL() {
			PyErr_SetString(ts, PyExc_ValueError, "not a digit")
			return NULL
		} else {
			return default_value
		}
	}
	return PyLong_FromLong(int64(rc))
}

const unicodedata_UCD_numeric__doc__ = "numeric($self, chr, default=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"Converts a Unicode character into its equivalent numeric value.\n" +
	"\n" +
	"Returns the numeric value assigned to the character chr as float.\n" +
	"If no such value is defined, default is returned, or, if not given,\n" +
	"ValueError is raised."

// unicodedata_UCD_numeric is the parsing of numeric's arguments that
// Argument Clinic generates.
func unicodedata_UCD_numeric(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var chr int
	default_value := NULL

	if !_PyArg_CheckPositional(ts, "numeric", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "numeric", "argument 1", "a unicode character", args[0])
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(args[0])) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"numeric(): argument 1 must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(args[0])))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(args[0]), 0))
	if nargs < 2 {
		goto skip_optional
	}
	default_value = args[1]
skip_optional:
	return_value = unicodedata_UCD_numeric_impl(ts, self, chr, default_value)

exit:
	return return_value
}

/*[clinic input]
unicodedata.UCD.numeric

    self: self
    chr: int(accept={str})
    default: object=NULL
    /

Converts a Unicode character into its equivalent numeric value.

Returns the numeric value assigned to the character chr as float.
If no such value is defined, default is returned, or, if not given,
ValueError is raised.
[clinic start generated code]*/

func unicodedata_UCD_numeric_impl(ts *ThreadState, self Value, chr int,
	default_value Value) Value {
	have_old := 0
	var rc float64
	c := rune(chr)

	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			/* unassigned */
			have_old = 1
			rc = -1.0
		} else if old.NumericChanged != 0.0 {
			have_old = 1
			rc = old.NumericChanged
		}
	}

	if have_old == 0 {
		rc = Py_UNICODE_TONUMERIC(c)
	}
	if rc == -1.0 {
		if default_value.IsNULL() {
			PyErr_SetString(ts, PyExc_ValueError, "not a numeric character")
			return NULL
		} else {
			return default_value
		}
	}
	return PyFloat_FromDouble(rc)
}

const unicodedata_UCD_category__doc__ = "category($self, chr, /)\n" +
	"--\n" +
	"\n" +
	"Returns the general category assigned to the character chr as string."

// unicodedata_UCD_category is the parsing of category's argument that
// Argument Clinic generates.
func unicodedata_UCD_category(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var chr int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "category", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"category(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	return_value = unicodedata_UCD_category_impl(ts, self, chr)

exit:
	return return_value
}

/*[clinic input]
@permit_long_summary
unicodedata.UCD.category

    self: self
    chr: int(accept={str})
    /

Returns the general category assigned to the character chr as string.
[clinic start generated code]*/

func unicodedata_UCD_category_impl(ts *ThreadState, self Value, chr int) Value {
	var index int
	c := rune(chr)
	index = int(_getrecord_ex(c).Category)
	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged != 0xFF {
			index = int(old.CategoryChanged)
		}
	}
	return PyUnicode_FromString(pyunicode.PyUnicode_CategoryNames[index])
}

const unicodedata_UCD_bidirectional__doc__ = "bidirectional($self, chr, /)\n" +
	"--\n" +
	"\n" +
	"Returns the bidirectional class assigned to the character chr as string.\n" +
	"\n" +
	"If no such value is defined, an empty string is returned."

// unicodedata_UCD_bidirectional is the parsing of bidirectional's argument
// that Argument Clinic generates.
func unicodedata_UCD_bidirectional(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var chr int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "bidirectional", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"bidirectional(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	return_value = unicodedata_UCD_bidirectional_impl(ts, self, chr)

exit:
	return return_value
}

/*[clinic input]
@permit_long_summary
unicodedata.UCD.bidirectional

    self: self
    chr: int(accept={str})
    /

Returns the bidirectional class assigned to the character chr as string.

If no such value is defined, an empty string is returned.
[clinic start generated code]*/

func unicodedata_UCD_bidirectional_impl(ts *ThreadState, self Value, chr int) Value {
	var index int
	c := rune(chr)
	index = int(_getrecord_ex(c).Bidirectional)
	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			index = 0 /* unassigned */
		} else if old.BidirChanged != 0xFF {
			index = int(old.BidirChanged)
		}
	}
	return PyUnicode_FromString(pyunicode.PyUnicode_BidirectionalNames[index])
}

const unicodedata_UCD_combining__doc__ = "combining($self, chr, /)\n" +
	"--\n" +
	"\n" +
	"Returns the canonical combining class assigned to the character chr as integer.\n" +
	"\n" +
	"Returns 0 if no combining class is defined."

// unicodedata_UCD_combining is the parsing of combining's argument that
// Argument Clinic generates.
func unicodedata_UCD_combining(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var chr int
	var _return_value int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "combining", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"combining(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	_return_value = unicodedata_UCD_combining_impl(ts, self, chr)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

/*[clinic input]
@permit_long_summary
unicodedata.UCD.combining -> int

    self: self
    chr: int(accept={str})
    /

Returns the canonical combining class assigned to the character chr as integer.

Returns 0 if no combining class is defined.
[clinic start generated code]*/

func unicodedata_UCD_combining_impl(ts *ThreadState, self Value, chr int) int {
	var index int
	c := rune(chr)
	index = int(_getrecord_ex(c).Combining)
	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			index = 0 /* unassigned */
		}
	}
	return index
}

const unicodedata_UCD_mirrored__doc__ = "mirrored($self, chr, /)\n" +
	"--\n" +
	"\n" +
	"Returns the mirrored property assigned to the character chr as integer.\n" +
	"\n" +
	"Returns 1 if the character has been identified as a \"mirrored\"\n" +
	"character in bidirectional text, 0 otherwise."

// unicodedata_UCD_mirrored is the parsing of mirrored's argument that
// Argument Clinic generates.
func unicodedata_UCD_mirrored(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var chr int
	var _return_value int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "mirrored", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"mirrored(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	_return_value = unicodedata_UCD_mirrored_impl(ts, self, chr)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

/*[clinic input]
@permit_long_summary
unicodedata.UCD.mirrored -> int

    self: self
    chr: int(accept={str})
    /

Returns the mirrored property assigned to the character chr as integer.

Returns 1 if the character has been identified as a "mirrored"
character in bidirectional text, 0 otherwise.
[clinic start generated code]*/

func unicodedata_UCD_mirrored_impl(ts *ThreadState, self Value, chr int) int {
	var index int
	c := rune(chr)
	index = int(_getrecord_ex(c).Mirrored)
	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			index = 0 /* unassigned */
		} else if old.MirroredChanged != 0xFF {
			index = int(old.MirroredChanged)
		}
	}
	return index
}

const unicodedata_UCD_east_asian_width__doc__ = "east_asian_width($self, chr, /)\n" +
	"--\n" +
	"\n" +
	"Returns the east asian width assigned to the character chr as string."

// unicodedata_UCD_east_asian_width is the parsing of east_asian_width's
// argument that Argument Clinic generates.
func unicodedata_UCD_east_asian_width(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var chr int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "east_asian_width", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"east_asian_width(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	return_value = unicodedata_UCD_east_asian_width_impl(ts, self, chr)

exit:
	return return_value
}

/*[clinic input]
@permit_long_summary
unicodedata.UCD.east_asian_width

    self: self
    chr: int(accept={str})
    /

Returns the east asian width assigned to the character chr as string.
[clinic start generated code]*/

func unicodedata_UCD_east_asian_width_impl(ts *ThreadState, self Value, chr int) Value {
	var index int
	c := rune(chr)
	index = int(_getrecord_ex(c).EastAsianWidth)
	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			index = 0 /* unassigned */
		} else if old.EastAsianWidthChanged != 0xFF {
			index = int(old.EastAsianWidthChanged)
		}
	}
	return PyUnicode_FromString(pyunicode.PyUnicode_EastAsianWidthNames[index])
}

// For Hangul decomposition
const (
	SBase  = 0xAC00
	LBase  = 0x1100
	VBase  = 0x1161
	TBase  = 0x11A7
	LCount = 19
	VCount = 21
	TCount = 28
	NCount = (VCount * TCount)
	SCount = (LCount * NCount)
)

const unicodedata_UCD_decomposition__doc__ = "decomposition($self, chr, /)\n" +
	"--\n" +
	"\n" +
	"Returns the character decomposition mapping assigned to the character chr as string.\n" +
	"\n" +
	"An empty string is returned in case no such mapping is defined."

// unicodedata_UCD_decomposition is the parsing of decomposition's argument
// that Argument Clinic generates.
func unicodedata_UCD_decomposition(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var chr int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "decomposition", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"decomposition(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	return_value = unicodedata_UCD_decomposition_impl(ts, self, chr)

exit:
	return return_value
}

/*[clinic input]
@permit_long_summary
unicodedata.UCD.decomposition

    self: self
    chr: int(accept={str})
    /

Returns the character decomposition mapping assigned to the character chr as string.

An empty string is returned in case no such mapping is defined.
[clinic start generated code]*/

func unicodedata_UCD_decomposition_impl(ts *ThreadState, self Value, chr int) Value {
	var decomp [256]byte
	var code, index, count int
	var i int
	var prefix_index int
	c := rune(chr)

	code = int(c)

	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			return unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR) /* unassigned */
		}
	}

	// Hangul Decomposition.
	// See section 3.12.2, "Hangul Syllable Decomposition"
	// https://www.unicode.org/versions/latest/core-spec/chapter-3/#G56669
	if SBase <= code && code < (SBase+SCount) {
		SIndex := code - SBase
		L := LBase + SIndex/NCount
		V := VBase + (SIndex%NCount)/TCount
		T := TBase + SIndex%TCount
		// orochi: PyOS_snprintf into decomp and PyUnicode_FromString of
		// decomp is PyUnicode_FromString of fmt.Sprintf's string.
		if T != TBase {
			return PyUnicode_FromString(fmt.Sprintf("%04X %04X %04X", L, V, T))
		} else {
			return PyUnicode_FromString(fmt.Sprintf("%04X %04X", L, V))
		}
	}

	if code < 0 || code >= 0x110000 {
		index = 0
	} else {
		index = pyunicode.Decomp_index1(code >> pyunicode.DECOMP_SHIFT)
		index = pyunicode.Decomp_index2((index << pyunicode.DECOMP_SHIFT) +
			(code & ((1 << pyunicode.DECOMP_SHIFT) - 1)))
	}

	/* high byte is number of hex bytes (usually one or two), low byte
	   is prefix code (from*/
	count = int(pyunicode.Decomp_data(index) >> 8)

	/* XXX: could allocate the PyString up front instead
	   (strlen(prefix) + 5 * count + 1 bytes) */

	/* Based on how index is calculated above and decomp_data is generated
	   from Tools/unicode/makeunicodedata.py, it should not be possible
	   to overflow decomp_prefix. */
	prefix_index = int(pyunicode.Decomp_data(index) & 255)

	/* copy prefix */
	i = copy(decomp[:], pyunicode.Decomp_prefix[prefix_index])

	for count > 0 {
		count--
		if i != 0 {
			decomp[i] = ' '
			i++
		}
		index++
		i += copy(decomp[i:], fmt.Sprintf("%04X", pyunicode.Decomp_data(index))) // PyOS_snprintf
	}
	return PyUnicode_FromString(string(decomp[:i])) // PyUnicode_FromStringAndSize(decomp, i)
}

// get_decomp_record stores in *index the index in decomp_data of the
// decomposition of code in the version of self (past its header), in
// *prefix the index of its prefix in decomp_prefix and in *count its
// length.
func get_decomp_record(self Value, code rune,
	index, prefix, count *int) {
	if code >= 0x110000 {
		*index = 0
	} else if UCD_Check(self) &&
		get_old_record(self, code).CategoryChanged == 0 {
		/* unassigned in old version */
		*index = 0
	} else {
		*index = pyunicode.Decomp_index1(int(code >> pyunicode.DECOMP_SHIFT))
		*index = pyunicode.Decomp_index2((*index << pyunicode.DECOMP_SHIFT) +
			int(code&((1<<pyunicode.DECOMP_SHIFT)-1)))
	}

	/* high byte is number of hex bytes (usually one or two), low byte
	   is prefix code (from*/
	*count = int(pyunicode.Decomp_data(*index) >> 8)
	*prefix = int(pyunicode.Decomp_data(*index) & 255)

	(*index)++
}

/* Small combining runs are usually cheaper with insertion sort. */
const CANONICAL_ORDERING_COUNTING_SORT_THRESHOLD = 20

// unicodedata_READ is PyUnicode_READ over the []byte of PyUnicode_DATA
// (orochi: see the header).
func unicodedata_READ(kind int, data []byte, index int) rune {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		return rune(data[index])
	case PyUnicode_2BYTE_KIND:
		return rune(*(*uint16)(unsafe.Pointer(&data[2*index])))
	}
	return rune(*(*uint32)(unsafe.Pointer(&data[4*index])))
}

// canonical_ordering_sort_insertion sorts the code points of
// data[start:end] by their combining classes, keeping the order of equal
// ones.
func canonical_ordering_sort_insertion(kind int, data []byte,
	start, end int) {
	for i := start + 1; i < end; i++ {
		code := unicodedata_READ(kind, data, i)
		combining := _getrecord_ex(code).Combining
		j := i

		for j > start {
			previous := unicodedata_READ(kind, data, j-1)
			if _getrecord_ex(previous).Combining <= combining {
				break
			}
			PyUnicode_WRITE(kind, data, j, previous)
			j--
		}
		if j != i {
			PyUnicode_WRITE(kind, data, j, code)
		}
	}
}

// canonical_ordering_sort_counting sorts the code points of
// data[start:end] as canonical_ordering_sort_insertion does, with a
// counting sort through sortbuf, which holds end-start code points.
func canonical_ordering_sort_counting(kind int, data []byte,
	start, end int,
	sortbuf []rune) {
	var counts [256]int
	run_length := end - start
	total := 0

	for i := start; i < end; i++ {
		code := unicodedata_READ(kind, data, i)
		combining := _getrecord_ex(code).Combining
		counts[combining]++
	}

	for i := 0; i < len(counts); i++ {
		count := counts[i]
		counts[i] = total
		total += count
	}

	/* Reuse counts[] as the next output slot for each CCC. */
	for i := start; i < end; i++ {
		code := unicodedata_READ(kind, data, i)
		combining := _getrecord_ex(code).Combining
		sortbuf[counts[combining]] = code
		counts[combining]++
	}
	for i := 0; i < run_length; i++ {
		PyUnicode_WRITE(kind, data, start+i, sortbuf[i])
	}
}

// nfd_nfkd returns the canonical (NFD) or, when k is not 0, the
// compatibility (NFKD) decomposition of the str input in the version of
// self.
func nfd_nfkd(ts *ThreadState, self Value, input Value, k int) Value {
	var result Value
	var output []uint32
	var i, o, osize int
	var input_kind, result_kind int
	var input_data string
	var result_data []byte
	/* Longest decomposition in Unicode 3.2: U+FDFA */
	var stack [20]rune
	var space, isize int
	var index, prefix, count, stackptr int
	var prev, cur uint8
	var sortbuf []rune
	sortbuflen := 0

	stackptr = 0
	isize = PyUnicode_GET_LENGTH(asStr(input))
	space = isize
	/* Overallocate at most 10 characters. */
	if space > 10 {
		if space <= maxSsize-10 {
			space += 10
		}
	} else {
		space *= 2
	}
	osize = space
	output = make([]uint32, space) // PyMem_NEW(Py_UCS4, space)
	i, o = 0, 0
	input_kind = PyUnicode_KIND(asStr(input))
	input_data = asStr(input).data // PyUnicode_DATA(input)

	for i < isize {
		stack[stackptr] = PyUnicode_READ(input_kind, input_data, i)
		stackptr++
		i++
		for stackptr != 0 {
			stackptr--
			code := stack[stackptr]
			/* Hangul Decomposition adds three characters in
			   a single step, so we need at least that much room. */
			if space < 3 {
				osize += 10
				space += 10
				// PyMem_Realloc(output, osize*sizeof(Py_UCS4)) (orochi:
				// see the header)
				output = slices.Grow(output, 10)[:osize]
			}
			// Hangul Decomposition.
			// See section 3.12.2, "Hangul Syllable Decomposition"
			// https://www.unicode.org/versions/latest/core-spec/chapter-3/#G56669
			if SBase <= code && code < (SBase+SCount) {
				SIndex := int(code) - SBase
				L := LBase + SIndex/NCount
				V := VBase + (SIndex%NCount)/TCount
				T := TBase + SIndex%TCount
				output[o] = uint32(L)
				o++
				output[o] = uint32(V)
				o++
				space -= 2
				if T != TBase {
					output[o] = uint32(T)
					o++
					space--
				}
				continue
			}
			/* normalization changes */
			if UCD_Check(self) {
				value := PreviousDBVersion_CAST(self).normalization(code)
				if value != 0 {
					stack[stackptr] = value
					stackptr++
					continue
				}
			}

			/* Other decompositions. */
			get_decomp_record(self, code, &index, &prefix, &count)

			/* Copy character if it is not decomposable, or has a
			   compatibility decomposition, but we do NFD. */
			if count == 0 || (prefix != 0 && k == 0) {
				output[o] = uint32(code)
				o++
				space--
				continue
			}
			/* Copy decomposition onto the stack, in reverse
			   order.  */
			for count != 0 {
				count--
				code = rune(pyunicode.Decomp_data(index + count))
				stack[stackptr] = code
				stackptr++
			}
		}
	}

	result = PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND,
		output[:o])
	if result.IsNULL() {
		return NULL
	}

	result_kind = PyUnicode_KIND(asStr(result))
	result_data = PyUnicode_DATA(asStr(result))

	/* Sort each consecutive combining-character run canonically. */
	i = 0
	for i < o {
		var run_length, run_start int
		needs_sort := 0

		ch := unicodedata_READ(result_kind, result_data, i)
		prev = _getrecord_ex(ch).Combining
		if prev == 0 {
			i++
			continue
		}

		run_start = i
		i++
		for i < o {
			ch := unicodedata_READ(result_kind, result_data, i)
			cur = _getrecord_ex(ch).Combining
			if cur == 0 {
				break
			}
			if prev > cur {
				needs_sort = 1
			}
			prev = cur
			i++
		}
		if needs_sort == 0 {
			continue
		}

		run_length = i - run_start
		if run_length < CANONICAL_ORDERING_COUNTING_SORT_THRESHOLD {
			canonical_ordering_sort_insertion(result_kind, result_data,
				run_start, i)
			continue
		}

		if run_length > sortbuflen {
			sortbuf = make([]rune, run_length) // PyMem_Resize(sortbuf, Py_UCS4, run_length)
			sortbuflen = run_length
		}

		canonical_ordering_sort_counting(result_kind, result_data,
			run_start, i, sortbuf)
	}
	return result
}

// find_nfc_index returns the index of code in the reindexing nfc
// (pyunicode.Nfc_first or pyunicode.Nfc_last), or -1.
func find_nfc_index(nfc []pyunicode.Reindex, code rune) int {
	var index int
	for index = 0; nfc[index].Start != 0; index++ {
		start := nfc[index].Start
		if int(code) < start {
			return -1
		}
		if int(code) <= start+nfc[index].Count {
			delta := int(code) - start
			return nfc[index].Index + delta
		}
	}
	return -1
}

// nfc_nfkc returns the canonical (NFC) or, when k is not 0, the
// compatibility (NFKC) composition of the str input in the version of
// self.
func nfc_nfkc(ts *ThreadState, self Value, input Value, k int) Value {
	var result Value
	var kind int
	var data string
	var output []uint32
	var i, i1, o, len_ int
	var f, l, index, index1, comb int
	var code rune
	var skipped [20]int
	cskipped := 0

	result = nfd_nfkd(ts, self, input, k)
	if result.IsNULL() {
		return NULL
	}

	kind = PyUnicode_KIND(asStr(result))
	data = asStr(result).data // PyUnicode_DATA(result)
	len_ = PyUnicode_GET_LENGTH(asStr(result))

	/* We allocate a buffer for the output.
	   If we find that we made no changes, we still return
	   the NFD result. */
	output = make([]uint32, len_) // PyMem_NEW(Py_UCS4, len)
	i, o = 0, 0

again:
	for i < len_ {
		for index = 0; index < cskipped; index++ {
			if skipped[index] == i {
				/* *i character is skipped.
				   Remove from list. */
				skipped[index] = skipped[cskipped-1]
				cskipped--
				i++
				continue again /* continue while */
			}
		}
		/* Hangul Composition. We don't need to check for <LV,T>
		   pairs, since we always have decomposed data. */
		code = PyUnicode_READ(kind, data, i)
		if LBase <= code && code < (LBase+LCount) &&
			i+1 < len_ &&
			VBase <= PyUnicode_READ(kind, data, i+1) &&
			PyUnicode_READ(kind, data, i+1) < (VBase+VCount) {
			/* check L character is a modern leading consonant (0x1100 ~ 0x1112)
			   and V character is a modern vowel (0x1161 ~ 0x1175). */
			var LIndex, VIndex int
			LIndex = int(code) - LBase
			VIndex = int(PyUnicode_READ(kind, data, i+1)) - VBase
			code = rune(SBase + (LIndex*VCount+VIndex)*TCount)
			i += 2
			if i < len_ &&
				TBase < PyUnicode_READ(kind, data, i) &&
				PyUnicode_READ(kind, data, i) < (TBase+TCount) {
				/* check T character is a modern trailing consonant
				   (0x11A8 ~ 0x11C2). */
				code += PyUnicode_READ(kind, data, i) - TBase
				i++
			}
			output[o] = uint32(code)
			o++
			continue
		}

		/* code is still input[i] here */
		f = find_nfc_index(pyunicode.Nfc_first, code)
		if f == -1 {
			output[o] = uint32(code)
			o++
			i++
			continue
		}
		/* Find next unblocked character. */
		i1 = i + 1
		comb = 0
		/* output base character for now; might be updated later. */
		output[o] = uint32(PyUnicode_READ(kind, data, i))
		for i1 < len_ {
			code1 := PyUnicode_READ(kind, data, i1)
			comb1 := int(_getrecord_ex(code1).Combining)
			if comb != 0 {
				if comb1 == 0 {
					break
				}
				if comb >= comb1 {
					/* Character is blocked. */
					i1++
					continue
				}
			}
			l = find_nfc_index(pyunicode.Nfc_last, code1)
			/* i1 cannot be combined with i. If i1
			   is a starter, we don't need to look further.
			   Otherwise, record the combining class. */
			// orochi: C's "if (l == -1) { not_combinable: ... }", which
			// the goto below jumps into, is the condition l == -1 || code
			// == 0 after the composition is looked up (see the header).
			if l != -1 {
				index = f*pyunicode.TOTAL_LAST + l
				index1 = pyunicode.Comp_index(index >> pyunicode.COMP_SHIFT)
				code = rune(pyunicode.Comp_data((index1 << pyunicode.COMP_SHIFT) +
					(index & ((1 << pyunicode.COMP_SHIFT) - 1))))
			}
			if l == -1 || code == 0 { // goto not_combinable
				// not_combinable:
				if comb1 == 0 {
					break
				}
				comb = comb1
				i1++
				continue
			}

			/* Replace the original character. */
			output[o] = uint32(code)
			/* Mark the second character unused. */
			skipped[cskipped] = i1
			cskipped++
			i1++
			f = find_nfc_index(pyunicode.Nfc_first, rune(output[o]))
			if f == -1 {
				break
			}
		}
		/* Output character was already written.
		   Just advance the indices. */
		o++
		i++
	}
	if o == len_ {
		/* No changes. Return original string. */
		return result
	}
	result = PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND,
		output[:o])
	return result
}

// QuickcheckResult is the result of is_normalized_quickcheck.
// This needs to match the logic in makeunicodedata.py
// which constructs the quickcheck data.
type QuickcheckResult int

const (
	YES   QuickcheckResult = 0
	MAYBE QuickcheckResult = 1
	NO    QuickcheckResult = 2
)

/* Run the Unicode normalization "quickcheck" algorithm.
 *
 * Return YES or NO if quickcheck determines the input is certainly
 * normalized or certainly not, and MAYBE if quickcheck is unable to
 * tell.
 *
 * If `yes_only` is true, then return MAYBE as soon as we determine
 * the answer is not YES.
 *
 * For background and details on the algorithm, see UAX #15:
 *   https://www.unicode.org/reports/tr15/#Detecting_Normalization_Forms
 */

// is_normalized_quickcheck runs the quickcheck algorithm on the str input
// (see above).
func is_normalized_quickcheck(self Value, input Value, nfc, k bool,
	yes_only bool) QuickcheckResult {
	/* UCD 3.2.0 is requested, quickchecks must be disabled. */
	if UCD_Check(self) {
		return MAYBE
	}

	if PyUnicode_IS_ASCII(asStr(input)) {
		return YES
	}

	var i, len_ int
	var kind int
	var data string
	var prev_combining uint8 = 0

	/* The two quickcheck bits at this shift have type QuickcheckResult. */
	quickcheck_shift := 0
	if nfc {
		quickcheck_shift += 4
	}
	if k {
		quickcheck_shift += 2
	}

	result := YES /* certainly normalized, unless we find something */

	i = 0
	kind = PyUnicode_KIND(asStr(input))
	data = asStr(input).data // PyUnicode_DATA(input)
	len_ = PyUnicode_GET_LENGTH(asStr(input))
	for i < len_ {
		ch := PyUnicode_READ(kind, data, i)
		i++
		record := _getrecord_ex(ch)

		combining := record.Combining
		if combining != 0 && prev_combining > combining {
			return NO /* non-canonical sort order, not normalized */
		}
		prev_combining = combining

		quickcheck_whole := record.NormalizationQuickCheck
		if yes_only {
			if quickcheck_whole&(3<<quickcheck_shift) != 0 {
				return MAYBE
			}
		} else {
			switch QuickcheckResult((quickcheck_whole >> quickcheck_shift) & 3) {
			case NO:
				return NO
			case MAYBE:
				result = MAYBE /* this string might need normalization */
			}
		}
	}
	return result
}

const unicodedata_UCD_is_normalized__doc__ = "is_normalized($self, form, unistr, /)\n" +
	"--\n" +
	"\n" +
	"Return whether the Unicode string unistr is in the normal form 'form'.\n" +
	"\n" +
	"Valid values for form are 'NFC', 'NFKC', 'NFD', and 'NFKD'."

// unicodedata_UCD_is_normalized is the parsing of is_normalized's arguments
// that Argument Clinic generates.
func unicodedata_UCD_is_normalized(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var form Value
	var input Value

	if !_PyArg_CheckPositional(ts, "is_normalized", nargs, 2, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "is_normalized", "argument 1", "str", args[0])
		goto exit
	}
	form = args[0]
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "is_normalized", "argument 2", "str", args[1])
		goto exit
	}
	input = args[1]
	return_value = unicodedata_UCD_is_normalized_impl(ts, self, form, input)

exit:
	return return_value
}

/*[clinic input]
@permit_long_summary
unicodedata.UCD.is_normalized

    self: self
    form: unicode
    unistr as input: unicode
    /

Return whether the Unicode string unistr is in the normal form 'form'.

Valid values for form are 'NFC', 'NFKC', 'NFD', and 'NFKD'.
[clinic start generated code]*/

func unicodedata_UCD_is_normalized_impl(ts *ThreadState, self Value, form Value,
	input Value) Value {
	if PyUnicode_GET_LENGTH(asStr(input)) == 0 {
		/* special case empty input strings. */
		return Py_True
	}

	var result Value
	nfc := false
	k := false
	var m QuickcheckResult

	var cmp Value
	match := 0

	if PyUnicode_CompareWithASCIIString(asStr(form), "NFC") == 0 {
		nfc = true
	} else if PyUnicode_CompareWithASCIIString(asStr(form), "NFKC") == 0 {
		nfc = true
		k = true
	} else if PyUnicode_CompareWithASCIIString(asStr(form), "NFD") == 0 {
		/* matches default values for `nfc` and `k` */
	} else if PyUnicode_CompareWithASCIIString(asStr(form), "NFKD") == 0 {
		k = true
	} else {
		PyErr_SetString(ts, PyExc_ValueError, "invalid normalization form")
		return NULL
	}

	m = is_normalized_quickcheck(self, input, nfc, k, false)

	if m == MAYBE {
		// (nfc ? nfc_nfkc : nfd_nfkd)(self, input, k)
		if nfc {
			cmp = nfc_nfkc(ts, self, input, b2i(k))
		} else {
			cmp = nfd_nfkd(ts, self, input, b2i(k))
		}
		if cmp.IsNULL() {
			return NULL
		}
		match = PyUnicode_Compare(ts, input, cmp)
		if match == 0 {
			result = Py_True
		} else {
			result = Py_False
		}
	} else {
		if m == YES {
			result = Py_True
		} else {
			result = Py_False
		}
	}

	return result
}

const unicodedata_UCD_normalize__doc__ = "normalize($self, form, unistr, /)\n" +
	"--\n" +
	"\n" +
	"Return the normal form 'form' for the Unicode string unistr.\n" +
	"\n" +
	"Valid values for form are 'NFC', 'NFKC', 'NFD', and 'NFKD'."

// unicodedata_UCD_normalize is the parsing of normalize's arguments that
// Argument Clinic generates.
func unicodedata_UCD_normalize(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var form Value
	var input Value

	if !_PyArg_CheckPositional(ts, "normalize", nargs, 2, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "normalize", "argument 1", "str", args[0])
		goto exit
	}
	form = args[0]
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "normalize", "argument 2", "str", args[1])
		goto exit
	}
	input = args[1]
	return_value = unicodedata_UCD_normalize_impl(ts, self, form, input)

exit:
	return return_value
}

/*[clinic input]
unicodedata.UCD.normalize

    self: self
    form: unicode
    unistr as input: unicode
    /

Return the normal form 'form' for the Unicode string unistr.

Valid values for form are 'NFC', 'NFKC', 'NFD', and 'NFKD'.
[clinic start generated code]*/

func unicodedata_UCD_normalize_impl(ts *ThreadState, self Value, form Value,
	input Value) Value {
	if PyUnicode_GET_LENGTH(asStr(input)) == 0 {
		/* Special case empty input strings, since resizing
		   them  later would cause internal errors. */
		return PyUnicode_FromObject(ts, input)
	}

	if PyUnicode_CompareWithASCIIString(asStr(form), "NFC") == 0 {
		if is_normalized_quickcheck(self, input,
			true, false, true) == YES {
			return PyUnicode_FromObject(ts, input)
		}
		return nfc_nfkc(ts, self, input, 0)
	}
	if PyUnicode_CompareWithASCIIString(asStr(form), "NFKC") == 0 {
		if is_normalized_quickcheck(self, input,
			true, true, true) == YES {
			return PyUnicode_FromObject(ts, input)
		}
		return nfc_nfkc(ts, self, input, 1)
	}
	if PyUnicode_CompareWithASCIIString(asStr(form), "NFD") == 0 {
		if is_normalized_quickcheck(self, input,
			false, false, true) == YES {
			return PyUnicode_FromObject(ts, input)
		}
		return nfd_nfkd(ts, self, input, 0)
	}
	if PyUnicode_CompareWithASCIIString(asStr(form), "NFKD") == 0 {
		if is_normalized_quickcheck(self, input,
			false, true, true) == YES {
			return PyUnicode_FromObject(ts, input)
		}
		return nfd_nfkd(ts, self, input, 1)
	}
	PyErr_SetString(ts, PyExc_ValueError, "invalid normalization form")
	return NULL
}

/* -------------------------------------------------------------------- */
/* unicode character name tables */

/* data file generated by Tools/unicode/makeunicodedata.py */
// orochi: #include "unicodename_db.h" is internal/pyunicode (see the header).

/* -------------------------------------------------------------------- */
/* database code (cut and pasted from the unidb package) */

// hangul_syllables are the parts of the names of the Hangul syllables:
// the leading consonants, the vowels and the trailing consonants. orochi:
// C's NULL entries, past LCount and VCount, are empty strings, which
// nothing reads.
var hangul_syllables = [][3]string{
	{"G", "A", ""},
	{"GG", "AE", "G"},
	{"N", "YA", "GG"},
	{"D", "YAE", "GS"},
	{"DD", "EO", "N"},
	{"R", "E", "NJ"},
	{"M", "YEO", "NH"},
	{"B", "YE", "D"},
	{"BB", "O", "L"},
	{"S", "WA", "LG"},
	{"SS", "WAE", "LM"},
	{"", "OE", "LB"},
	{"J", "YO", "LS"},
	{"JJ", "U", "LT"},
	{"C", "WEO", "LP"},
	{"K", "WE", "LH"},
	{"T", "WI", "M"},
	{"P", "YU", "B"},
	{"H", "EU", "BS"},
	{"", "YI", "S"}, // { 0, "YI", "S" }
	{"", "I", "SS"}, // { 0, "I", "SS" }
	{"", "", "NG"},  // { 0, 0, "NG" }
	{"", "", "J"},
	{"", "", "C"},
	{"", "", "K"},
	{"", "", "T"},
	{"", "", "P"},
	{"", "", "H"},
}

// find_prefix_id returns the index in derived_name_prefixes of the prefix
// of the derived name of code, or -1 when code has no derived name.
func find_prefix_id(code rune) int {
	for i := 0; i < len(pyunicode.Derived_name_ranges); i++ {
		if code < pyunicode.Derived_name_ranges[i].First {
			return -1
		}
		if code <= pyunicode.Derived_name_ranges[i].Last {
			return pyunicode.Derived_name_ranges[i].PrefixID
		}
	}
	return -1
}

/* macros used to determine if the given code point is in the PUA range that
 * we are using to store aliases and named sequences */

// IS_ALIAS reports whether cp stands for an alias.
func IS_ALIAS(cp rune) bool {
	return (cp >= pyunicode.Aliases_start) && (cp < pyunicode.Aliases_end)
}

// IS_NAMED_SEQ reports whether cp stands for a named sequence.
func IS_NAMED_SEQ(cp rune) bool {
	return (cp >= pyunicode.Named_sequences_start) &&
		(cp < pyunicode.Named_sequences_end)
}

// DAWG decoding functions

// _dawg_decode_varint_unsigned decodes the varint at index of
// packed_name_dawg into *result and returns the index past it.
func _dawg_decode_varint_unsigned(index int, result *int) int {
	res := 0
	shift := 0
	for {
		byte_ := pyunicode.Packed_name_dawg(index)
		res |= int(byte_&0x7f) << shift
		index++
		shift += 7
		if byte_&0x80 == 0 {
			*result = res
			return index
		}
	}
}

// _dawg_match_edge matches the label of size characters at label_offset
// with name at namepos.
func _dawg_match_edge(name string, namelen int, size int,
	label_offset int, namepos int) int {
	// This returns 1 if the edge matched, 0 if it didn't (but further edges
	// could match) and -1 if the name cannot match at all.
	if size > 1 && namepos+size > namelen {
		return 0
	}
	for i := 0; i < size; i++ {
		if pyunicode.Packed_name_dawg(label_offset+i) != Py_TOUPPER(name[namepos+i]) {
			if i > 0 {
				return -1 // cannot match at all
			}
			return 0
		}
	}
	return 1
}

// reading DAWG node information:
// a node is encoded by a varint. The lowest bit of that int is set if the node
// is a final, accepting state. The higher bits of that int represent the
// number of names that are encoded by the sub-DAWG started by this node. It's
// used to compute the position of a name.
//
// the starting node of the DAWG is at position 0.
//
// the varint representing a node is followed by the node's edges, the encoding
// is described below

// _dawg_decode_node decodes the node at node_offset, storing whether it is
// final in *final, and returns the offset of its edges.
func _dawg_decode_node(node_offset int, final *bool) int {
	var num int
	node_offset = _dawg_decode_varint_unsigned(node_offset, &num)
	*final = num&1 != 0
	return node_offset
}

// _dawg_node_is_final reports whether the node at node_offset is final.
func _dawg_node_is_final(node_offset int) bool {
	var num int
	_dawg_decode_varint_unsigned(node_offset, &num)
	return num&1 != 0
}

// _dawg_node_descendant_count returns the number of names under the node
// at node_offset.
func _dawg_node_descendant_count(node_offset int) int {
	var num int
	_dawg_decode_varint_unsigned(node_offset, &num)
	return num >> 1
}

// reading DAWG edge information:
// a DAWG edge is comprised of the following information:
// (1) the size of the label of the string attached to the edge
// (2) the characters of that edge
// (3) the target node
// (4) whether the edge is the last edge in the list of edges following a node
//
// this information is encoded in a compact form as follows:
//
// +---------+-----------------+--------------+--------------------
// |  varint | size (if != 1)  | label chars  | ... next edge ...
// +---------+-----------------+--------------+--------------------
//
// - first comes a varint
//     - the lowest bit of that varint is whether the edge is final (4)
//     - the second lowest bit of that varint is true if the size of
//       the length of the label is 1 (1)
//     - the rest of the varint is an offset that can be used to compute
//       the offset of the target node of that edge (3)
//  - if the size is not 1, the first varint is followed by a
//    character encoding the number of characters of the label (1)
//    (unicode character names aren't larger than 256 bytes, therefore each
//    edge label can be at most 256 chars, but is usually smaller)
//  - the next size bytes are the characters of the label (2)
//
// the offset of the target node is computed as follows: the number in the
// upper bits of the varint needs to be added to the offset of the target node
// of the previous edge. For the first edge, where there is no previous target
// node, the offset of the first edge is used.
// The intuition here is that edges going out from a node often lead to nodes
// that are close by, leading to small offsets from the current node and thus
// fewer bytes.
//
// There is a special case: if a final node has no outgoing edges, it has to be
// followed by a 0 byte to indicate that there are no edges (because the end of
// the edge list is normally indicated in a bit in the edge encoding). This is
// indicated by _dawg_decode_edge returning -1

// _dawg_decode_edge decodes the edge at edge_offset (see above) and
// returns whether it is the last edge of its node, or -1.
func _dawg_decode_edge(is_first_edge bool, prev_target_node_offset int,
	edge_offset int, size *int,
	label_offset *int, target_node_offset *int) int {
	var num int
	edge_offset = _dawg_decode_varint_unsigned(edge_offset, &num)
	if num == 0 && is_first_edge {
		return -1 // trying to decode past a final node without outgoing edges
	}
	last_edge := num & 1
	num >>= 1
	len_is_one := num&1 != 0
	num >>= 1
	*target_node_offset = prev_target_node_offset + num
	if len_is_one {
		*size = 1
	} else {
		*size = int(pyunicode.Packed_name_dawg(edge_offset))
		edge_offset++
	}
	*label_offset = edge_offset
	return last_edge
}

// _lookup_dawg_packed returns the position of name among the names of the
// DAWG, or -1.
func _lookup_dawg_packed(name string, namelen int) int {
	stringpos := 0
	node_offset := 0
	result := 0 // this is the number of final nodes that we skipped to match name
	for stringpos < namelen {
		var final bool
		edge_offset := _dawg_decode_node(node_offset, &final)
		prev_target_node_offset := edge_offset
		is_first_edge := true
		for {
			var size int
			var label_offset, target_node_offset int
			last_edge := _dawg_decode_edge(
				is_first_edge, prev_target_node_offset, edge_offset,
				&size, &label_offset, &target_node_offset)
			if last_edge == -1 {
				return -1
			}
			is_first_edge = false
			prev_target_node_offset = target_node_offset
			matched := _dawg_match_edge(name, namelen, size, label_offset, stringpos)
			if matched == -1 {
				return -1
			}
			if matched != 0 {
				if final {
					result += 1
				}
				stringpos += size
				node_offset = target_node_offset
				break
			}
			if last_edge != 0 {
				return -1
			}
			result += _dawg_node_descendant_count(target_node_offset)
			edge_offset = label_offset + size
		}
	}
	if _dawg_node_is_final(node_offset) {
		return result
	}
	return -1
}

// _inverse_dawg_lookup stores in buffer, which holds buflen bytes, the
// name at position pos of the DAWG, ended with a NUL. It returns 1, or 0
// when the name does not fit.
func _inverse_dawg_lookup(buffer []byte, buflen int, pos int) int {
	node_offset := 0
	bufpos := 0
	for {
		var final bool
		edge_offset := _dawg_decode_node(node_offset, &final)

		if final {
			if pos == 0 {
				if bufpos+1 == buflen {
					return 0
				}
				buffer[bufpos] = 0
				return 1
			}
			pos--
		}
		prev_target_node_offset := edge_offset
		is_first_edge := true
		for {
			var size int
			var label_offset, target_node_offset int
			last_edge := _dawg_decode_edge(
				is_first_edge, prev_target_node_offset, edge_offset,
				&size, &label_offset, &target_node_offset)
			if last_edge == -1 {
				return 0
			}
			is_first_edge = false
			prev_target_node_offset = target_node_offset

			descendant_count := _dawg_node_descendant_count(target_node_offset)
			if pos < descendant_count {
				if bufpos+size >= buflen {
					return 0 // buffer overflow
				}
				for i := 0; i < size; i++ {
					buffer[bufpos] = pyunicode.Packed_name_dawg(label_offset)
					bufpos++
					label_offset++
				}
				node_offset = target_node_offset
				break
			} else if last_edge == 0 {
				pos -= descendant_count
				edge_offset = label_offset + size
			} else {
				return 0
			}
		}
	}
}

// _getucname stores in buffer, which holds buflen bytes, the name of code
// in the version of self, ended with a NUL. It returns 1, or 0 when code
// has no name or it does not fit.
func _getucname(self Value,
	code rune, buffer []byte, buflen int, with_alias_and_seq int) int {
	/* Find the name associated with the given code point.
	 * If with_alias_and_seq is 1, check for names in the Private Use Area 15
	 * that we are using for aliases and named sequences. */
	var offset int

	if code >= 0x110000 {
		return 0
	}

	/* XXX should we just skip all the code points in the PUAs here? */
	if with_alias_and_seq == 0 && (IS_ALIAS(code) || IS_NAMED_SEQ(code)) {
		return 0
	}

	if UCD_Check(self) {
		/* in 3.2.0 there are no aliases and named sequences */
		var old *change_record
		if IS_ALIAS(code) || IS_NAMED_SEQ(code) {
			return 0
		}
		old = get_old_record(self, code)
		if old.CategoryChanged == 0 {
			/* unassigned */
			return 0
		}
	}

	prefixid := find_prefix_id(code)
	if prefixid == 0 {
		/* Hangul syllable. */
		SIndex := int(code) - SBase
		L := SIndex / NCount
		V := (SIndex % NCount) / TCount
		T := SIndex % TCount

		if buflen < 27 {
			/* Worst case: HANGUL SYLLABLE <10chars>. */
			return 0
		}
		// orochi: strcpy and buffer += strlen are copy and its count.
		p := copy(buffer, "HANGUL SYLLABLE ")
		p += copy(buffer[p:], hangul_syllables[L][0])
		p += copy(buffer[p:], hangul_syllables[V][1])
		p += copy(buffer[p:], hangul_syllables[T][2])
		buffer[p] = 0
		return 1
	}

	if prefixid > 0 {
		prefix := pyunicode.Derived_name_prefixes[prefixid]
		// snprintf(buffer, buflen, "%s%04X", prefix, code) >= buflen
		s := fmt.Sprintf("%s%04X", prefix, code)
		if len(s) >= buflen {
			return 0
		}
		buffer[copy(buffer, s)] = 0
		return 1
	}

	/* get position of codepoint in order of names in the dawg */
	offset = pyunicode.Dawg_codepoint_to_pos_index1(int(code >> pyunicode.DAWG_CODEPOINT_TO_POS_SHIFT))
	offset = pyunicode.Dawg_codepoint_to_pos_index2((offset << pyunicode.DAWG_CODEPOINT_TO_POS_SHIFT) +
		int(code&((1<<pyunicode.DAWG_CODEPOINT_TO_POS_SHIFT)-1)))
	if offset == pyunicode.DAWG_CODEPOINT_TO_POS_NOTFOUND {
		return 0
	}

	return _inverse_dawg_lookup(buffer, buflen, offset)
}

// capi_getucname is the getname of the capsule: _getucname for the current
// version of the database.
func capi_getucname(code rune,
	buffer []byte, buflen int,
	with_alias_and_seq int) int {
	return _getucname(NULL, code, buffer, buflen, with_alias_and_seq)

}

// PyOS_mystrnicmp compares at most size bytes of s1 and s2, ignoring the
// case of ASCII letters and stopping at a NUL (Python/pystrcmp.c; orochi:
// see the header). Past their ends, s1 and s2 read as NUL.
func PyOS_mystrnicmp(s1, s2 string, size int) int {
	var p1, p2 int
	if size == 0 {
		return 0
	}
	p1 = 0
	p2 = 0
	for {
		size--
		if !(size > 0 && cAt(s1, p1) != 0 && cAt(s2, p2) != 0 &&
			Py_TOLOWER(cAt(s1, p1)) == Py_TOLOWER(cAt(s2, p2))) {
			break
		}
		p1++
		p2++
	}
	return int(Py_TOLOWER(cAt(s1, p1))) - int(Py_TOLOWER(cAt(s2, p2)))
}

// find_syllable stores in *pos the index of the longest part of column of
// hangul_syllables (of its first count) that starts str, and its length in
// *len_ (0 when none does, leaving *pos as it is).
func find_syllable(str string, len_ *int, pos *int, count int, column int) {
	var i, len1 int
	*len_ = -1
	for i = 0; i < count; i++ {
		s := hangul_syllables[i][column]
		len1 = len(s) // Py_SAFE_DOWNCAST(strlen(s), size_t, int)
		if len1 <= *len_ {
			continue
		}
		if PyOS_mystrnicmp(str, s, len1) == 0 { // PyOS_strnicmp
			*len_ = len1
			*pos = i
		}
	}
	if *len_ == -1 {
		*len_ = 0
	}
}

// _check_alias_and_seq resolves the alias that *code stands for; it
// returns 0 when *code stands for a named sequence and with_named_seq is 0.
func _check_alias_and_seq(code *rune, with_named_seq int) int {
	/* check if named sequences are allowed */
	if with_named_seq == 0 && IS_NAMED_SEQ(*code) {
		return 0
	}
	/* if the code point is in the PUA range that we use for aliases,
	 * convert it to obtain the right code point */
	if IS_ALIAS(*code) {
		*code = rune(pyunicode.Name_aliases(int(*code - pyunicode.Aliases_start)))
	}
	return 1
}

// parse_hex_code returns the code point that the 4 to 6 hexadecimal
// digits of name (without leading zeros) give, or (Py_UCS4)-1.
func parse_hex_code(name string, namelen int) rune {
	if namelen < 4 || namelen > 6 {
		return -1 // (Py_UCS4)-1
	}
	if name[0] == '0' {
		return -1
	}
	v := 0
	p := 0 // name
	for namelen > 0 {
		namelen--
		v *= 16
		c := Py_TOUPPER(name[p])
		if c >= '0' && c <= '9' {
			v += int(c - '0')
		} else if c >= 'A' && c <= 'F' {
			v += int(c - 'A' + 10)
		} else {
			return -1
		}
		p++
	}
	if v > 0x10ffff {
		return -1
	}
	return rune(v)
}

// _getcode stores in *code the code point of the name (whose first
// namelen bytes are the name) and returns 1, or returns 0.
func _getcode(name string, namelen int, code *rune) int {
	/* Return the code point associated with the given name.
	 * Named aliases are not resolved, they are returned as a code point in the
	 * PUA */

	i := 0
	var prefixlen int
	for ; i < len(pyunicode.Derived_name_prefixes); i++ {
		prefix := pyunicode.Derived_name_prefixes[i]
		prefixlen = len(pyunicode.Derived_name_prefixes[i])
		if PyOS_mystrnicmp(name, prefix, prefixlen) == 0 { // PyOS_strnicmp
			break
		}
	}

	if i == 0 {
		/* Hangul syllables. */
		var len_ int
		L, V, T := -1, -1, -1
		pos := 16 // name + 16
		find_syllable(name[pos:], &len_, &L, LCount, 0)
		pos += len_
		find_syllable(name[pos:], &len_, &V, VCount, 1)
		pos += len_
		find_syllable(name[pos:], &len_, &T, TCount, 2)
		pos += len_
		if L != -1 && V != -1 && T != -1 && pos == namelen {
			*code = rune(SBase + (L*VCount+V)*TCount + T)
			return 1
		}
		/* Otherwise, it's an illegal syllable name. */
		return 0
	}

	if i < len(pyunicode.Derived_name_prefixes) {
		v := parse_hex_code(name[prefixlen:], namelen-prefixlen)
		if find_prefix_id(v) != i {
			return 0
		}
		*code = v
		return 1
	}

	position := _lookup_dawg_packed(name, namelen)
	if position < 0 {
		return 0
	}
	*code = rune(pyunicode.Dawg_pos_to_codepoint(position))
	return 1
}

// capi_getcode is the getcode of the capsule: the code point of the name,
// with its aliases resolved and its named sequences when with_named_seq is
// not 0.
func capi_getcode(name string, namelen int, code *rune,
	with_named_seq int) int {
	if _getcode(name, namelen, code) == 0 {
		return 0
	}
	return _check_alias_and_seq(code, with_named_seq)
}

// PyUnicodeData_CAPSULE_NAME is the name of the capsule of the module
// (Include/internal/pycore_ucnhash.h).
const PyUnicodeData_CAPSULE_NAME = "unicodedata._ucnhash_CAPI"

// _PyUnicode_Name_CAPI is the revised ucnhash CAPI interface (exported
// through a "wrapper"), Include/internal/pycore_ucnhash.h's.
type _PyUnicode_Name_CAPI struct {
	/* Get name for a given character code.
	   Returns non-zero if success, zero if not.
	   Does not set Python exceptions. */
	getname func(code rune, buffer []byte, buflen int,
		with_alias_and_seq int) int

	/* Get character code for a given name.
	   Same error handling as for getname(). */
	getcode func(name string, namelen int, code *rune,
		with_named_seq int) int
}

// unicodedata_capi is the static capi of unicodedata_create_capi.
// Statically allocated so that any cached pointers stay valid after unicodedata
// is removed from sys.modules and the capsule is gc'd (gh-149449).
var unicodedata_capi = _PyUnicode_Name_CAPI{
	getname: capi_getucname,
	getcode: capi_getcode,
}

// unicodedata_create_capi returns the capsule of the name C API.
func unicodedata_create_capi(ts *ThreadState) Value {
	return PyCapsule_New(ts, &unicodedata_capi, cstr(PyUnicodeData_CAPSULE_NAME), nil)
}

/* -------------------------------------------------------------------- */
/* Python bindings */

const unicodedata_UCD_name__doc__ = "name($self, chr, default=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"Returns the name assigned to the character chr as a string.\n" +
	"\n" +
	"If no name is defined, default is returned, or, if not given,\n" +
	"ValueError is raised."

// unicodedata_UCD_name is the parsing of name's arguments that Argument
// Clinic generates.
func unicodedata_UCD_name(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var chr int
	default_value := NULL

	if !_PyArg_CheckPositional(ts, "name", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "name", "argument 1", "a unicode character", args[0])
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(args[0])) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"name(): argument 1 must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(args[0])))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(args[0]), 0))
	if nargs < 2 {
		goto skip_optional
	}
	default_value = args[1]
skip_optional:
	return_value = unicodedata_UCD_name_impl(ts, self, chr, default_value)

exit:
	return return_value
}

/*[clinic input]
unicodedata.UCD.name

    self: self
    chr: int(accept={str})
    default: object=NULL
    /

Returns the name assigned to the character chr as a string.

If no name is defined, default is returned, or, if not given,
ValueError is raised.
[clinic start generated code]*/

func unicodedata_UCD_name_impl(ts *ThreadState, self Value, chr int, default_value Value) Value {
	var name [pyunicode.NAME_MAXLEN + 1]byte
	c := rune(chr)

	if _getucname(self, c, name[:], pyunicode.NAME_MAXLEN, 0) == 0 {
		if default_value.IsNULL() {
			PyErr_SetString(ts, PyExc_ValueError, "no such name")
			return NULL
		} else {
			return default_value
		}
	}

	return PyUnicode_FromString(cString(string(name[:])))
}

const unicodedata_UCD_lookup__doc__ = "lookup($self, name, /)\n" +
	"--\n" +
	"\n" +
	"Look up character by name.\n" +
	"\n" +
	"If a character with the given name is found, return the\n" +
	"corresponding character.  If not found, KeyError is raised."

// unicodedata_UCD_lookup is the parsing of lookup's argument that Argument
// Clinic generates.
const unicodedata_isxidstart__doc__ = "isxidstart($module, chr, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the character has the XID_Start property, else False."

// unicodedata_isxidstart is the parsing of isxidstart's arguments that
// Argument Clinic generates.
func unicodedata_isxidstart(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var chr int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "isxidstart", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"isxidstart(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	return_value = unicodedata_isxidstart_impl(ts, module, chr)

exit:
	return return_value
}

/*[clinic input]
unicodedata.isxidstart

    chr: int(accept={str})
    /

Return True if the character has the XID_Start property, else False.

[clinic start generated code]*/

func unicodedata_isxidstart_impl(ts *ThreadState, module Value, chr int) Value {
	return PyBool_FromLong(_PyUnicode_IsXidStart(rune(chr)))
}

const unicodedata_isxidcontinue__doc__ = "isxidcontinue($module, chr, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the character has the XID_Continue property, else False."

// unicodedata_isxidcontinue is the parsing of isxidcontinue's arguments
// that Argument Clinic generates.
func unicodedata_isxidcontinue(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var chr int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "isxidcontinue", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"isxidcontinue(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	return_value = unicodedata_isxidcontinue_impl(ts, module, chr)

exit:
	return return_value
}

/*[clinic input]
unicodedata.isxidcontinue

    chr: int(accept={str})
    /

Return True if the character has the XID_Continue property, else False.

[clinic start generated code]*/

func unicodedata_isxidcontinue_impl(ts *ThreadState, module Value, chr int) Value {
	return PyBool_FromLong(_PyUnicode_IsXidContinue(rune(chr)))
}

func unicodedata_UCD_lookup(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var name string
	var name_length int

	if !PyArg_Parse(ts, arg, "s#:lookup", &name, &name_length) {
		goto exit
	}
	return_value = unicodedata_UCD_lookup_impl(ts, self, name, name_length)

exit:
	return return_value
}

/*[clinic input]
unicodedata.UCD.lookup

    self: self
    name: str(accept={str, robuffer}, zeroes=True)
    /

Look up character by name.

If a character with the given name is found, return the
corresponding character.  If not found, KeyError is raised.
[clinic start generated code]*/

func unicodedata_UCD_lookup_impl(ts *ThreadState, self Value, name string,
	name_length int) Value {
	var code rune
	var index int
	if name_length > pyunicode.NAME_MAXLEN {
		PyErr_SetString(ts, PyExc_KeyError, "name too long")
		return NULL
	}

	if _getcode(name, name_length, &code) == 0 {
		// %s reads the C string name up to its first NUL.
		PyErr_Format(ts, PyExc_KeyError, "undefined character name '%s'", cString(name))
		return NULL
	}
	if UCD_Check(self) {
		/* in 3.2.0 there are no aliases and named sequences */
		if IS_ALIAS(code) || IS_NAMED_SEQ(code) {
			PyErr_Format(ts, PyExc_KeyError, "undefined character name '%s'", cString(name))
			return NULL // return 0
		}
	}
	/* check if code is in the PUA range that we use for named sequences
	   and convert it */
	if IS_NAMED_SEQ(code) {
		index = int(code - pyunicode.Named_sequences_start)
		return PyUnicode_FromKindAndData(ts, PyUnicode_2BYTE_KIND,
			pyunicode.Named_sequences[index].Seq[:pyunicode.Named_sequences[index].SeqLen])
	}
	if IS_ALIAS(code) {
		code = rune(pyunicode.Name_aliases(int(code - pyunicode.Aliases_start)))
	}
	return PyUnicode_FromOrdinal(ts, code)
}

/* Grapheme Cluster Break algorithm */

// enum ExtPictState.
const (
	ExtPictState_Init = iota
	// \p{Extended_Pictographic} Extend*
	ExtPictState_Started
	// ... ZWJ
	ExtPictState_ZWJ
	// ... \p{Extended_Pictographic}
	ExtPictState_Matched
)

// enum InCBState.
const (
	InCBState_Init = iota
	// \p{InCB=Consonant} \p{InCB=Extend}*
	InCBState_Started
	// ... \p{InCB=Linker} [ \p{InCB=Extend} \p{InCB=Linker} ]*
	InCBState_Linker
	// ... \p{InCB=Consonant}
	InCBState_Matched
)

// _PyGraphemeBreak is the state of the iteration over the grapheme
// clusters of a str.
type _PyGraphemeBreak struct {
	str       Value
	start     int
	pos       int
	end       int
	gcb       int
	epState   int
	incbState int
	riFlag    bool
}

func update_ext_pict_state(state int, gcb int, ext_pict bool) int {
	if ext_pict {
		if state == ExtPictState_ZWJ {
			return ExtPictState_Matched
		}
		return ExtPictState_Started
	}
	if state == ExtPictState_Started || state == ExtPictState_Matched {
		if gcb == pyunicode.GCB_Extend {
			return ExtPictState_Started
		}
		if gcb == pyunicode.GCB_ZWJ {
			return ExtPictState_ZWJ
		}
	}
	return ExtPictState_Init
}

func update_incb_state(state int, incb int) int {
	if incb == pyunicode.InCB_Consonant {
		if state == InCBState_Linker {
			return InCBState_Matched
		}
		return InCBState_Started
	}
	if state != InCBState_Init {
		if incb == pyunicode.InCB_Extend {
			if state == InCBState_Linker {
				return InCBState_Linker
			}
			return InCBState_Started
		}
		if incb == pyunicode.InCB_Linker {
			return InCBState_Linker
		}
	}
	return InCBState_Init
}

func update_ri_flag(flag bool, gcb int) bool {
	if gcb == pyunicode.GCB_Regional_Indicator {
		return !flag
	} else {
		return false
	}
}

func grapheme_break(prev_gcb int, curr_gcb int, ep_state int,
	ri_flag bool, incb_state int) bool {
	/* GB3 */
	if prev_gcb == pyunicode.GCB_CR && curr_gcb == pyunicode.GCB_LF {
		return false
	}

	/* GB4 */
	if prev_gcb == pyunicode.GCB_CR ||
		prev_gcb == pyunicode.GCB_LF ||
		prev_gcb == pyunicode.GCB_Control {
		return true
	}

	/* GB5 */
	if curr_gcb == pyunicode.GCB_CR ||
		curr_gcb == pyunicode.GCB_LF ||
		curr_gcb == pyunicode.GCB_Control {
		return true
	}

	/* GB6 */
	if prev_gcb == pyunicode.GCB_L &&
		(curr_gcb == pyunicode.GCB_L ||
			curr_gcb == pyunicode.GCB_V ||
			curr_gcb == pyunicode.GCB_LV ||
			curr_gcb == pyunicode.GCB_LVT) {
		return false
	}

	/* GB7 */
	if (prev_gcb == pyunicode.GCB_LV || prev_gcb == pyunicode.GCB_V) &&
		(curr_gcb == pyunicode.GCB_V || curr_gcb == pyunicode.GCB_T) {
		return false
	}

	/* GB8 */
	if (prev_gcb == pyunicode.GCB_LVT || prev_gcb == pyunicode.GCB_T) &&
		curr_gcb == pyunicode.GCB_T {
		return false
	}

	/* GB9 */
	if curr_gcb == pyunicode.GCB_Extend || curr_gcb == pyunicode.GCB_ZWJ {
		return false
	}

	/* GB9a */
	if curr_gcb == pyunicode.GCB_SpacingMark {
		return false
	}

	/* GB9b */
	if prev_gcb == pyunicode.GCB_Prepend {
		return false
	}

	/* GB9c */
	if incb_state == InCBState_Matched {
		return false
	}

	/* GB11 */
	if ep_state == ExtPictState_Matched {
		return false
	}

	/* GB12 and GB13 */
	if prev_gcb == pyunicode.GCB_Regional_Indicator && curr_gcb == prev_gcb {
		return ri_flag
	}

	/* GB999 */
	return true
}

func _Py_InitGraphemeBreak(iter *_PyGraphemeBreak, str Value, start, end int) {
	iter.str = str
	iter.start = start
	iter.pos = start
	iter.end = end
	iter.gcb = 0
	iter.epState = ExtPictState_Init
	iter.riFlag = false
	iter.incbState = InCBState_Init
}

func _Py_NextGraphemeBreak(iter *_PyGraphemeBreak) int {
	if iter.start >= iter.end {
		return -1
	}

	kind := PyUnicode_KIND(asStr(iter.str))
	pstr := asStr(iter.str).data // PyUnicode_DATA(iter->str)
	for iter.pos < iter.end {
		chr := PyUnicode_READ(kind, pstr, iter.pos)
		record := _getrecord_ex(chr)
		gcb := int(record.GraphemeClusterBreak)
		iter.epState = update_ext_pict_state(iter.epState, gcb, record.ExtPict != 0)
		iter.riFlag = update_ri_flag(iter.riFlag, gcb)
		iter.incbState = update_incb_state(iter.incbState, int(record.Incb))
		prev_gcb := iter.gcb
		iter.gcb = gcb
		if iter.pos != iter.start &&
			grapheme_break(prev_gcb, gcb, iter.epState, iter.riFlag,
				iter.incbState) {
			iter.start = iter.pos
			pos := iter.pos
			iter.pos++
			return pos
		}
		iter.pos++
	}
	iter.start = iter.pos
	return iter.pos
}

/* Text Segment object */

// SegmentObject is a unicodedata.Segment: the segment of a str between
// the code point offsets start and end.
type SegmentObject struct {
	Object
	str   Value
	start int
	end   int
}

// orochi: Segment_dealloc and Segment_traverse have no counterpart (see
// the header).

func Segment_str(ts *ThreadState, self Value) Value {
	s := cast[SegmentObject](self.O)
	return PyUnicode_Substring(asStr(s.str), s.start, s.end).value()
}

func Segment_repr(ts *ThreadState, self Value) Value {
	s := cast[SegmentObject](self.O)
	return PyUnicode_FromFormat(ts, "<Segment %zd:%zd>", s.start, s.end)
}

// Segment_members are the members of unicodedata.Segment.
var Segment_members = []PyMemberDef{
	{
		Name:     "start",
		Get:      func(ts *ThreadState, obj Value) Value { return MakeInt(int64(cast[SegmentObject](obj.O).start)) },
		Flags:    Py_READONLY,
		ReadOnly: true,
		Doc:      "grapheme start",
	},
	{
		Name:     "end",
		Get:      func(ts *ThreadState, obj Value) Value { return MakeInt(int64(cast[SegmentObject](obj.O).end)) },
		Flags:    Py_READONLY,
		ReadOnly: true,
		Doc:      "grapheme end",
	},
}

// unicodedata_SegmentType is unicodedata.Segment: C's Segment_spec with
// Segment_slots, of which PyType_FromModuleAndSpec makes a type per module
// object (orochi: a static type, see the header).
var unicodedata_SegmentType TypeObject

/* Grapheme Cluster iterator */

// GraphemeBreakIterator is a unicodedata.GraphemeBreakIterator: the
// iterator that iter_graphemes returns.
type GraphemeBreakIterator struct {
	Object
	iter _PyGraphemeBreak
}

// orochi: GBI_dealloc and GBI_traverse have no counterpart (see the
// header).

func GBI_iternext(ts *ThreadState, self Value) Value {
	it := cast[GraphemeBreakIterator](self.O)
	start := it.iter.start
	pos := _Py_NextGraphemeBreak(&it.iter)

	if pos < 0 {
		return NULL
	}
	// orochi: PyType_GetModule(Py_TYPE(it)) and the module state's
	// SegmentType are the static type (see the header).
	s := &SegmentObject{Object: Object{ObType: &unicodedata_SegmentType}} // PyObject_GC_New(SegmentObject, SegmentType)
	s.str = it.iter.str
	s.start = start
	s.end = pos
	return valueOf(s)
}

// unicodedata_GraphemeBreakIteratorType is
// unicodedata.GraphemeBreakIterator: C's GraphemeBreakIterator_spec with
// GraphemeBreakIterator_slots (orochi: a static type, see the header).
var unicodedata_GraphemeBreakIteratorType TypeObject

const unicodedata_iter_graphemes__doc__ = "iter_graphemes($module, unistr, start=0, end=sys.maxsize, /)\n" +
	"--\n" +
	"\n" +
	"Returns an iterator to iterate over grapheme clusters.\n" +
	"\n" +
	"It uses extended grapheme cluster rules from TR29."

// unicodedata_iter_graphemes is the parsing of iter_graphemes' arguments
// that Argument Clinic generates.
func unicodedata_iter_graphemes(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var unistr Value
	start := 0
	end := math.MaxInt // PY_SSIZE_T_MAX

	if !_PyArg_CheckPositional(ts, "iter_graphemes", nargs, 1, 3) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "iter_graphemes", "argument 1", "str", args[0])
		goto exit
	}
	unistr = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		start = ival
	}
	if nargs < 3 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		end = ival
	}
skip_optional:
	return_value = unicodedata_iter_graphemes_impl(ts, module, unistr, start, end)

exit:
	return return_value
}

/*[clinic input]
unicodedata.iter_graphemes

    unistr: unicode
    start: Py_ssize_t = 0
    end: Py_ssize_t(c_default="PY_SSIZE_T_MAX") = sys.maxsize
    /

Returns an iterator to iterate over grapheme clusters.

It uses extended grapheme cluster rules from TR29.
[clinic start generated code]*/

func unicodedata_iter_graphemes_impl(ts *ThreadState, module Value, unistr Value,
	start, end int) Value {
	gbi := &GraphemeBreakIterator{Object: Object{ObType: &unicodedata_GraphemeBreakIteratorType}} // PyObject_GC_New

	length := PyUnicode_GET_LENGTH(asStr(unistr))
	// ADJUST_INDICES(start, end, len).
	if end > length {
		end = length
	} else if end < 0 {
		end += length
		if end < 0 {
			end = 0
		}
	}
	if start < 0 {
		start += length
		if start < 0 {
			start = 0
		}
	}
	_Py_InitGraphemeBreak(&gbi.iter, unistr, start, end)
	return valueOf(gbi)
}

const unicodedata_block__doc__ = "block($module, chr, /)\n" +
	"--\n" +
	"\n" +
	"Return block assigned to the character chr."

// unicodedata_block is the parsing of block's arguments that Argument
// Clinic generates.
func unicodedata_block(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var chr int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "block", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"block(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	return_value = unicodedata_block_impl(ts, module, chr)

exit:
	return return_value
}

/*[clinic input]
unicodedata.block

    chr: int(accept={str})
    /

Return block assigned to the character chr.
[clinic start generated code]*/

func unicodedata_block_impl(ts *ThreadState, module Value, chr int) Value {
	c := rune(chr)
	lo, hi := 0, pyunicode.BLOCK_COUNT-1
	for lo <= hi {
		mid := (lo + hi) / 2
		if c < pyunicode.PyUnicode_Blocks[mid].Start {
			hi = mid - 1
		} else if c > pyunicode.PyUnicode_Blocks[mid].End {
			lo = mid + 1
		} else {
			name := pyunicode.PyUnicode_Blocks[mid].Name
			return PyUnicode_FromString(pyunicode.PyUnicode_BlockNames[name])
		}
	}
	// Otherwise, return the default value per
	// https://www.unicode.org/versions/latest/core-spec/chapter-3/#G64189
	return PyUnicode_FromString("No_Block")
}

const unicodedata_grapheme_cluster_break__doc__ = "grapheme_cluster_break($module, chr, /)\n" +
	"--\n" +
	"\n" +
	"Returns the Grapheme_Cluster_Break property assigned to the character."

// unicodedata_grapheme_cluster_break is the parsing of
// grapheme_cluster_break's arguments that Argument Clinic generates.
func unicodedata_grapheme_cluster_break(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var chr int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "grapheme_cluster_break", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"grapheme_cluster_break(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	return_value = unicodedata_grapheme_cluster_break_impl(ts, module, chr)

exit:
	return return_value
}

/*[clinic input]
unicodedata.grapheme_cluster_break

    chr: int(accept={str})
    /

Returns the Grapheme_Cluster_Break property assigned to the character.
[clinic start generated code]*/

func unicodedata_grapheme_cluster_break_impl(ts *ThreadState, module Value, chr int) Value {
	c := rune(chr)
	index := int(_getrecord_ex(c).GraphemeClusterBreak)
	return PyUnicode_FromString(pyunicode.PyUnicode_GraphemeBreakNames[index])
}

const unicodedata_indic_conjunct_break__doc__ = "indic_conjunct_break($module, chr, /)\n" +
	"--\n" +
	"\n" +
	"Returns the Indic_Conjunct_Break property assigned to the character."

// unicodedata_indic_conjunct_break is the parsing of
// indic_conjunct_break's arguments that Argument Clinic generates.
func unicodedata_indic_conjunct_break(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var chr int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "indic_conjunct_break", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"indic_conjunct_break(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	return_value = unicodedata_indic_conjunct_break_impl(ts, module, chr)

exit:
	return return_value
}

/*[clinic input]
unicodedata.indic_conjunct_break

    chr: int(accept={str})
    /

Returns the Indic_Conjunct_Break property assigned to the character.
[clinic start generated code]*/

func unicodedata_indic_conjunct_break_impl(ts *ThreadState, module Value, chr int) Value {
	c := rune(chr)
	index := int(_getrecord_ex(c).Incb)
	return PyUnicode_FromString(pyunicode.PyUnicode_IndicConjunctBreakNames[index])
}

const unicodedata_extended_pictographic__doc__ = "extended_pictographic($module, chr, /)\n" +
	"--\n" +
	"\n" +
	"Returns the Extended_Pictographic property assigned to the character, as boolean."

// unicodedata_extended_pictographic is the parsing of
// extended_pictographic's arguments that Argument Clinic generates.
func unicodedata_extended_pictographic(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var chr int

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "extended_pictographic", "argument", "a unicode character", arg)
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"extended_pictographic(): argument must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(arg)))
		goto exit
	}
	chr = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	return_value = unicodedata_extended_pictographic_impl(ts, module, chr)

exit:
	return return_value
}

/*[clinic input]
@permit_long_summary
unicodedata.extended_pictographic

    chr: int(accept={str})
    /

Returns the Extended_Pictographic property assigned to the character, as boolean.
[clinic start generated code]*/

func unicodedata_extended_pictographic_impl(ts *ThreadState, module Value, chr int) Value {
	c := rune(chr)
	index := int(_getrecord_ex(c).ExtPict)
	return PyBool_FromLong(index != 0)
}

// unicodedata_functions is the list of functions used to define module
// functions *AND* unicodedata.UCD methods. For module functions, self is
// the module. For UCD methods, self is an UCD instance. The UCD_Check()
// macro is used to check if self is an UCD instance.
var unicodedata_functions = []PyMethodDef{
	// Module only functions.
	{MlName: "block", MlMeth: methO(unicodedata_block), MlFlags: METH_O, MlDoc: unicodedata_block__doc__},
	{MlName: "grapheme_cluster_break", MlMeth: methO(unicodedata_grapheme_cluster_break), MlFlags: METH_O, MlDoc: unicodedata_grapheme_cluster_break__doc__},
	{MlName: "indic_conjunct_break", MlMeth: methO(unicodedata_indic_conjunct_break), MlFlags: METH_O, MlDoc: unicodedata_indic_conjunct_break__doc__},
	{MlName: "extended_pictographic", MlMeth: methO(unicodedata_extended_pictographic), MlFlags: METH_O, MlDoc: unicodedata_extended_pictographic__doc__},
	{MlName: "iter_graphemes", MlMeth: methFastcall(unicodedata_iter_graphemes), MlFlags: METH_FASTCALL, MlDoc: unicodedata_iter_graphemes__doc__},
	{MlName: "isxidstart", MlMeth: methO(unicodedata_isxidstart), MlFlags: METH_O, MlDoc: unicodedata_isxidstart__doc__},
	{MlName: "isxidcontinue", MlMeth: methO(unicodedata_isxidcontinue), MlFlags: METH_O, MlDoc: unicodedata_isxidcontinue__doc__},

	// The following definitions are shared between the module
	// and the UCD class. DB_methods is unicodedata_functions + 7.
	{MlName: "decimal", MlMeth: methFastcall(unicodedata_UCD_decimal), MlFlags: METH_FASTCALL, MlDoc: unicodedata_UCD_decimal__doc__},
	{MlName: "digit", MlMeth: methFastcall(unicodedata_UCD_digit), MlFlags: METH_FASTCALL, MlDoc: unicodedata_UCD_digit__doc__},
	{MlName: "numeric", MlMeth: methFastcall(unicodedata_UCD_numeric), MlFlags: METH_FASTCALL, MlDoc: unicodedata_UCD_numeric__doc__},
	{MlName: "category", MlMeth: methO(unicodedata_UCD_category), MlFlags: METH_O, MlDoc: unicodedata_UCD_category__doc__},
	{MlName: "bidirectional", MlMeth: methO(unicodedata_UCD_bidirectional), MlFlags: METH_O, MlDoc: unicodedata_UCD_bidirectional__doc__},
	{MlName: "combining", MlMeth: methO(unicodedata_UCD_combining), MlFlags: METH_O, MlDoc: unicodedata_UCD_combining__doc__},
	{MlName: "mirrored", MlMeth: methO(unicodedata_UCD_mirrored), MlFlags: METH_O, MlDoc: unicodedata_UCD_mirrored__doc__},
	{MlName: "east_asian_width", MlMeth: methO(unicodedata_UCD_east_asian_width), MlFlags: METH_O, MlDoc: unicodedata_UCD_east_asian_width__doc__},
	{MlName: "decomposition", MlMeth: methO(unicodedata_UCD_decomposition), MlFlags: METH_O, MlDoc: unicodedata_UCD_decomposition__doc__},
	{MlName: "name", MlMeth: methFastcall(unicodedata_UCD_name), MlFlags: METH_FASTCALL, MlDoc: unicodedata_UCD_name__doc__},
	{MlName: "lookup", MlMeth: methO(unicodedata_UCD_lookup), MlFlags: METH_O, MlDoc: unicodedata_UCD_lookup__doc__},
	{MlName: "is_normalized", MlMeth: methFastcall(unicodedata_UCD_is_normalized), MlFlags: METH_FASTCALL, MlDoc: unicodedata_UCD_is_normalized__doc__},
	{MlName: "normalize", MlMeth: methFastcall(unicodedata_UCD_normalize), MlFlags: METH_FASTCALL, MlDoc: unicodedata_UCD_normalize__doc__},
}

// DB_methods is unicodedata_functions + 7: the methods of unicodedata.UCD,
// without the seven module-only functions that start the table.
var DB_methods = unicodedata_functions[7:]

// unicodedata_UCD_Type is unicodedata.UCD: C's ucd_type_spec with
// ucd_type_slots, of which PyType_FromSpec makes a type (orochi: a static
// type, see the header).
var unicodedata_UCD_Type TypeObject

// unicodedata_docstring is the doc of the module.
const unicodedata_docstring = "This module provides access to the Unicode Character Database which\n" +
	"defines character properties for all Unicode characters. The data in\n" +
	"this database is based on the UnicodeData.txt file version\n" +
	pyunicode.UNIDATA_VERSION + " which is publicly available from ftp://ftp.unicode.org/.\n" +
	"\n" +
	"The module uses the same names and symbols as defined by the\n" +
	"UnicodeData File Format " + pyunicode.UNIDATA_VERSION + "."

// unicodedata_exec fills in the module.
func unicodedata_exec(ts *ThreadState, module Value) int {
	if PyModule_AddStringConstant(ts, module, "unidata_version", pyunicode.UNIDATA_VERSION) < 0 {
		return -1
	}

	// orochi: PyType_FromSpec(&ucd_type_spec) is the static type (see
	// the header).
	ucd_type := &unicodedata_UCD_Type

	if PyModule_AddType(ts, module, ucd_type) < 0 {
		return -1
	}

	// Unicode database version 3.2.0 used by the IDNA encoding
	var v Value
	v = new_previous_version(ucd_type, "3.2.0",
		pyunicode.Get_change_3_2_0, pyunicode.Normalization_3_2_0)
	if PyModule_Add(ts, module, "ucd_3_2_0", v) < 0 {
		return -1
	}

	/* Export C API */
	if PyModule_Add(ts, module, "_ucnhash_CAPI", unicodedata_create_capi(ts)) < 0 {
		return -1
	}
	return 0
}

// unicodedata_module is the definition of the unicodedata module
// (orochi: unicodedata_slots's Py_mod_exec is MExec; see the header for
// the others).
var unicodedata_module = PyModuleDef{
	MName:    "unicodedata",
	MDoc:     unicodedata_docstring,
	MMethods: unicodedata_functions,
	MExec:    unicodedata_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_unicodedata makes the unicodedata module.
func PyInit_unicodedata(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &unicodedata_module)
}

func init() {
	// ucd_type_slots and ucd_type_spec.
	unicodedata_UCD_Type = TypeObject{
		TpName:      "unicodedata.UCD",
		TpBasicsize: 40, // sizeof(PreviousDBVersion)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
		TpGetattro: PyObject_GenericGetAttr,
		TpMethods:  DB_methods,
		TpMembers:  DB_members,
		layout:     layoutOf[PreviousDBVersion](0),
	}
	registerStaticType(&unicodedata_UCD_Type)

	// Segment_slots and Segment_spec, and GraphemeBreakIterator_slots and
	// GraphemeBreakIterator_spec (orochi: static types, see the header).
	unicodedata_SegmentType = TypeObject{
		TpName:      "unicodedata.Segment",
		TpBasicsize: 40, // sizeof(SegmentObject)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_IMMUTABLETYPE,
		TpStr:     Segment_str,
		TpRepr:    Segment_repr,
		TpMembers: Segment_members,
		layout:    layoutOf[SegmentObject](0),
		// The spec sets Py_tp_str and Py_tp_repr, so the heap type has
		// the wrappers __str__ and __repr__ in its dict.
		specSlots: true,
	}
	unicodedata_GraphemeBreakIteratorType = TypeObject{
		TpName:      "unicodedata.GraphemeBreakIterator",
		TpBasicsize: 64, // sizeof(GraphemeBreakIterator)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_IMMUTABLETYPE,
		TpIter:     PyObject_SelfIter,
		TpIternext: GBI_iternext,
		layout:     layoutOf[GraphemeBreakIterator](0),
		// The spec sets Py_tp_iter and Py_tp_iternext, so the heap type
		// has the wrappers __iter__ and __next__ in its dict.
		specSlots: true,
	}
	registerStaticType(&unicodedata_SegmentType)
	registerStaticType(&unicodedata_GraphemeBreakIteratorType)

	PyImport_AppendInittab("unicodedata", PyInit_unicodedata)
}
