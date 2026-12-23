// Translates Modules/_csv.c of CPython 3.15.3 with Modules/clinic/_csv.c.h
// (where _csv.c includes it): the built-in module _csv, the parser and
// writer under Lib/csv.py: reader, writer, the dialect registry
// (register_dialect, unregister_dialect, get_dialect, list_dialects and
// _dialects), field_size_limit, the types Dialect, Reader and Writer, the
// QUOTE_* constants and _csv.Error.
//
// orochi: how this differs from CPython:
//   - The types Dialect, Reader and Writer (_csv.Dialect, _csv.reader and
//     _csv.writer) are static types, shared by all interpreters
//     (registerStaticType), with CPython's names, slots, flags, sizes and
//     docstrings. CPython makes them heap types per module object with
//     PyType_FromModuleAndSpec. They stand for those heap types (see
//     specSlots of TypeObject): Python code sees the __flags__ and the
//     __module__ of heap types, but every _csv module object of every
//     interpreter has the same types. They are immutable in CPython too
//     (Py_TPFLAGS_IMMUTABLETYPE).
//   - The module state (_csvstate) is one per interpreter, made when it is
//     first needed (_csv_get_state, by csv_exec, which makes it in C, or
//     by a slot of a type, whose static type cannot lead to the module
//     that C's PyType_GetModuleByDef finds), as zlib's is. So a second _csv
//     module object of an interpreter (after del sys.modules['_csv']) has
//     the dialect registry, the field limit and the Error of the first,
//     where CPython makes new ones; and _csv_state_from_type cannot fail.
//   - Py_UCS4 is rune, the type of PyUnicode_READ: NOT_SET and EOL, which
//     are (Py_UCS4)-1 and (Py_UCS4)-2 in C, are -1 and -2, and compare
//     with the characters of strs as C's do. The buffers of Py_UCS4 (the
//     field of a reader and the record of a writer) are []uint32, the data
//     that PyUnicode_FromKindAndData takes for PyUnicode_4BYTE_KIND, whose
//     allocated sizes are field_size and rec_size, as in C. PyMem_Resize
//     makes a new slice with the old contents, and fails (MemoryError) for
//     more than PY_SSIZE_T_MAX / sizeof(Py_UCS4) items, as the macro does.
//     PyUnicode_DATA is the Go string of the code units of a str; the
//     field_data of join_append for a NULL field is the empty string (its
//     field_len is 0, so join_append_data reads none of it, as in C).
//   - The macros of C are functions: DIASET is a call of each setter,
//     DIALECT_GETATTR a closure, and INCLEN and ADDCH of join_append_data
//     closures that report false where C jumps to overflow.
//   - No critical section (Py_BEGIN_CRITICAL_SECTION), which is for the
//     free-threaded build, whose atomics FT_ATOMIC_LOAD_SSIZE_RELAXED and
//     FT_ATOMIC_STORE_SSIZE_RELAXED are plain loads and stores in the
//     default build, as here.
//   - Left out: reference counting, the deallocators (Dialect_dealloc,
//     Reader_dealloc and Writer_dealloc: Go's collector frees the objects
//     and their buffers), the GC traversal and clearing (Dialect_traverse,
//     Dialect_clear, Reader_traverse, Reader_clear, Writer_traverse,
//     Writer_clear, _csv_traverse, _csv_clear and _csv_free), the asserts
//     and the sentinels of the tables (Go's slices have their lengths).
//     _csv is a built-in module here, so it has no __file__ (CPython
//     builds it as a shared library).

package vm

import (
	"math"
)

/* csv module */

/*

This module provides the low-level underpinnings of a CSV reading/writing
module.  Users should not use this module directly, but import the csv.py
module instead.

*/

const (
	NOT_SET rune = -1 // (Py_UCS4)-1
	EOL     rune = -2 // (Py_UCS4)-2
)

// error_spec is the spec of _csv.Error.
var error_spec = PyType_Spec{
	name:  "_csv.Error",
	flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
}

// _csvstate is the state of the _csv module (orochi: one per
// interpreter, see the header).
type _csvstate struct {
	error_obj    Value /* CSV exception */
	dialects     Value /* Dialect registry */
	dialect_type *TypeObject
	reader_type  *TypeObject
	writer_type  *TypeObject
	field_limit  int /* max parsed field size */
	str_write    Value
}

// _csvStates holds the state of each interpreter's _csv module
// (orochi: see the header).
var _csvStates = NewInterpSlot[_csvstate]()

// _csv_get_state returns the state of the _csv module of the interpreter
// of ts, making it the first time with what csv_exec makes in C: the
// types, the field limit, the dialect registry, _csv.Error and the
// interned "write". orochi: this stands for C's PyType_GetModuleByDef
// and PyModule_GetState (see the header).
func _csv_get_state(ts *ThreadState) *_csvstate {
	if module_state := _csvStates.Get(ts); module_state != nil {
		return module_state
	}
	module_state := &_csvstate{
		dialect_type: &Dialect_Type,
		reader_type:  &Reader_Type,
		writer_type:  &Writer_Type,
	}

	/* Set the field limit */
	module_state.field_limit = 128 * 1024

	/* Add _dialects dictionary */
	module_state.dialects = PyDict_New()

	/* Add the CSV exception object to the module. */
	// orochi: with no module: the state is the interpreter's.
	error_obj := PyType_FromModuleAndSpec(ts, NULL, &error_spec, PyExc_Exception)
	if error_obj == nil {
		// orochi: C makes the state when the module is imported; here a method
		// of a static type can be the first to need it. The caller fails with
		// the exception that making the class raised, and the next one tries
		// again.
		return nil
	}
	module_state.error_obj = typeValue(error_obj)

	module_state.str_write = PyUnicode_InternFromString(ts, "write").value()

	if prev := _csvStates.Get(ts); prev != nil {
		// Another thread made the state first.
		return prev
	}
	_csvStates.Set(ts, module_state)
	return module_state
}

// get_csv_state returns the state of the module object module (C's
// PyModule_GetState).
func get_csv_state(module Value) *_csvstate {
	state := asModule(module).mdState
	// assert(state != NULL);
	return state.(*_csvstate)
}

// _csv_clear, _csv_traverse and _csv_free: orochi: left out (see the
// header).

// ParserState is the state of the parser of a reader.
type ParserState int

const (
	START_RECORD ParserState = iota
	START_FIELD
	ESCAPED_CHAR
	IN_FIELD
	IN_QUOTED_FIELD
	ESCAPE_IN_QUOTED_FIELD
	QUOTE_IN_QUOTED_FIELD
	EAT_CRNL
	AFTER_ESCAPED_CRNL
)

// QuoteStyle is a quoting style; its constants are untyped, as C's enum
// constants are ints.
type QuoteStyle int

const (
	QUOTE_MINIMAL = iota
	QUOTE_ALL
	QUOTE_NONNUMERIC
	QUOTE_NONE
	QUOTE_STRINGS
	QUOTE_NOTNULL
)

// StyleDesc names a quoting style.
type StyleDesc struct {
	style QuoteStyle
	name  string
}

var quote_styles = []StyleDesc{
	{QUOTE_MINIMAL, "QUOTE_MINIMAL"},
	{QUOTE_ALL, "QUOTE_ALL"},
	{QUOTE_NONNUMERIC, "QUOTE_NONNUMERIC"},
	{QUOTE_NONE, "QUOTE_NONE"},
	{QUOTE_STRINGS, "QUOTE_STRINGS"},
	{QUOTE_NOTNULL, "QUOTE_NOTNULL"},
}

// DialectObj is a dialect (_csv.Dialect).
type DialectObj struct {
	Object

	doublequote      int8  // char: is " represented by ""?
	skipinitialspace int8  // char: ignore spaces following delimiter?
	strict           int8  // char: raise exception on bad CSV
	quoting          int   /* style of quoting to write */
	delimiter        rune  // Py_UCS4: field separator
	quotechar        rune  // Py_UCS4: quote character
	escapechar       rune  // Py_UCS4: escape character
	lineterminator   Value /* string to write between records */
}

// ReaderObj is a reader (_csv.reader).
type ReaderObj struct {
	Object

	input_iter Value /* iterate over this for input lines */

	dialect *DialectObj /* parsing dialect */

	fields         Value       /* field list for current record */
	state          ParserState /* current CSV parse state */
	field          []uint32    // Py_UCS4 *: temporary buffer
	field_size     int         /* size of allocated buffer */
	field_len      int         /* length of current field */
	unquoted_field bool        /* true if no quotes around the current field */
	line_num       uint64      // unsigned long: Source-file line number
	checks         bool        // input_iter runs over iterators, see iternest.go
}

// WriterObj is a writer (_csv.writer).
type WriterObj struct {
	Object

	write Value /* write output lines to this file */

	dialect *DialectObj /* parsing dialect */

	rec        []uint32 // Py_UCS4 *: buffer for parser.join
	rec_size   int      /* size of allocated record */
	rec_len    int      /* length of record */
	num_fields int      /* number of fields in record */

	error_obj Value /* cached error object */
}

func _DialectObj_CAST(op Value) *DialectObj { return cast[DialectObj](op.O) }
func _ReaderObj_CAST(op Value) *ReaderObj   { return cast[ReaderObj](op.O) }
func _WriterObj_CAST(op Value) *WriterObj   { return cast[WriterObj](op.O) }

/*
 * DIALECT class
 */

func get_dialect_from_registry(ts *ThreadState, name_obj Value, module_state *_csvstate) Value {
	var dialect_obj Value
	if PyDict_GetItemRef(ts, module_state.dialects, name_obj, &dialect_obj) == 0 {
		PyErr_SetString(ts, asType(module_state.error_obj), "unknown dialect")
	}
	return dialect_obj
}

func get_char_or_None(ts *ThreadState, c rune) Value {
	if c == NOT_SET {
		return Py_None
	} else {
		return PyUnicode_FromOrdinal(ts, c)
	}
}

func Dialect_get_lineterminator(ts *ThreadState, op Value, _ any) Value {
	self := _DialectObj_CAST(op)
	return self.lineterminator // Py_XNewRef
}

func Dialect_get_delimiter(ts *ThreadState, op Value, _ any) Value {
	self := _DialectObj_CAST(op)
	return get_char_or_None(ts, self.delimiter)
}

func Dialect_get_escapechar(ts *ThreadState, op Value, _ any) Value {
	self := _DialectObj_CAST(op)
	return get_char_or_None(ts, self.escapechar)
}

func Dialect_get_quotechar(ts *ThreadState, op Value, _ any) Value {
	self := _DialectObj_CAST(op)
	return get_char_or_None(ts, self.quotechar)
}

func Dialect_get_quoting(ts *ThreadState, op Value, _ any) Value {
	self := _DialectObj_CAST(op)
	return PyLong_FromLong(int64(self.quoting))
}

func _set_bool(ts *ThreadState, name string, target *int8, src Value, dflt bool) int {
	if src.IsNULL() {
		// *target = dflt
		if dflt {
			*target = 1
		} else {
			*target = 0
		}
	} else {
		b := PyObject_IsTrue(ts, src)
		if b < 0 {
			return -1
		}
		*target = int8(b) // (char)b
	}
	return 0
}

func _set_int(ts *ThreadState, name string, target *int, src Value, dflt int) int {
	if src.IsNULL() {
		*target = dflt
	} else {
		var value int
		if !PyLong_CheckExact(src) {
			PyErr_Format(ts, PyExc_TypeError,
				"\"%s\" must be an integer, not %T", name, src)
			return -1
		}
		value = PyLong_AsInt(ts, src)
		if value == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		*target = value
	}
	return 0
}

func _set_char_or_none(ts *ThreadState, name string, target *rune, src Value, dflt rune) int {
	if src.IsNULL() {
		*target = dflt
	} else if Is(src, Py_None) {
		*target = NOT_SET
	} else {
		// similar to PyArg_Parse("C?")
		if !PyUnicode_Check(src) {
			PyErr_Format(ts, PyExc_TypeError,
				"\"%s\" must be a unicode character or None, not %T",
				name, src)
			return -1
		}
		// orochi: PyUnicode_GetLength of a str, which cannot fail (C's
		// check of len < 0 is left out).
		len := PyUnicode_GET_LENGTH(asStr(src))
		if len != 1 {
			PyErr_Format(ts, PyExc_TypeError,
				"\"%s\" must be a unicode character or None, "+
					"not a string of length %zd",
				name, len)
			return -1
		}
		*target = PyUnicode_READ_CHAR(asStr(src), 0)
	}
	return 0
}

func _set_char(ts *ThreadState, name string, target *rune, src Value, dflt rune) int {
	if src.IsNULL() {
		*target = dflt
	} else {
		// similar to PyArg_Parse("C")
		if !PyUnicode_Check(src) {
			PyErr_Format(ts, PyExc_TypeError,
				"\"%s\" must be a unicode character, not %T",
				name, src)
			return -1
		}
		// orochi: PyUnicode_GetLength of a str, which cannot fail (C's
		// check of len < 0 is left out).
		len := PyUnicode_GET_LENGTH(asStr(src))
		if len != 1 {
			PyErr_Format(ts, PyExc_TypeError,
				"\"%s\" must be a unicode character, "+
					"not a string of length %zd",
				name, len)
			return -1
		}
		*target = PyUnicode_READ_CHAR(asStr(src), 0)
	}
	return 0
}

func _set_str(ts *ThreadState, name string, target *Value, src Value, dflt string) int {
	if src.IsNULL() {
		*target = PyUnicode_DecodeASCII(ts, dflt, cstring{})
		if target.IsNULL() {
			return -1
		}
	} else {
		if !PyUnicode_Check(src) {
			PyErr_Format(ts, PyExc_TypeError,
				"\"%s\" must be a string, not %T", name, src)
			return -1
		}
		*target = src // Py_XSETREF(*target, Py_NewRef(src))
	}
	return 0
}

func dialect_check_quoting(ts *ThreadState, quoting int) int {
	for _, qs := range quote_styles {
		if int(qs.style) == quoting {
			return 0
		}
	}
	PyErr_Format(ts, PyExc_TypeError, "bad \"quoting\" value")
	return -1
}

func dialect_check_char(ts *ThreadState, name string, c rune, dialect *DialectObj, allowspace bool) int {
	if c == '\r' || c == '\n' || (c == ' ' && !allowspace) {
		PyErr_Format(ts, PyExc_ValueError, "bad %s value", name)
		return -1
	}
	if PyUnicode_FindChar(
		asStr(dialect.lineterminator), c, 0,
		PyUnicode_GET_LENGTH(asStr(dialect.lineterminator)), 1) >= 0 {
		PyErr_Format(ts, PyExc_ValueError, "bad %s or lineterminator value", name)
		return -1
	}
	return 0
}

func dialect_check_chars(ts *ThreadState, name1, name2 string, c1, c2 rune) int {
	if c1 == c2 && c1 != NOT_SET {
		PyErr_Format(ts, PyExc_ValueError, "bad %s or %s value", name1, name2)
		return -1
	}
	return 0
}

var Dialect_memberlist = []PyMemberDef{
	dialectBoolMember("skipinitialspace", func(d *DialectObj) *int8 { return &d.skipinitialspace }),
	dialectBoolMember("doublequote", func(d *DialectObj) *int8 { return &d.doublequote }),
	dialectBoolMember("strict", func(d *DialectObj) *int8 { return &d.strict }),
}

// dialectBoolMember is a read-only Py_T_BOOL member of a char field of a
// DialectObj (D_OFF(field)), which PyMember_GetOne reads as
// PyBool_FromLong(*(char*)addr).
func dialectBoolMember(name string, field func(*DialectObj) *int8) PyMemberDef {
	return readonlyMember(PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyBool_FromLong(*field(_DialectObj_CAST(obj)) != 0)
		},
	})
}

var Dialect_getsetlist = []PyGetSetDef{
	{Name: "delimiter", Get: Dialect_get_delimiter},
	{Name: "escapechar", Get: Dialect_get_escapechar},
	{Name: "lineterminator", Get: Dialect_get_lineterminator},
	{Name: "quotechar", Get: Dialect_get_quotechar},
	{Name: "quoting", Get: Dialect_get_quoting},
}

// Dialect_dealloc: orochi: left out (see the header).

var dialect_kws = []string{
	"dialect",
	"delimiter",
	"doublequote",
	"escapechar",
	"lineterminator",
	"quotechar",
	"quoting",
	"skipinitialspace",
	"strict",
}

// _csv_state_from_type returns the state of the _csv module of type_.
// orochi: the state of the interpreter (see the header), so neither the
// TypeError of PyType_GetModuleByDef nor the SystemError "%s: No _csv
// module state found" can happen.
func _csv_state_from_type(ts *ThreadState, type_ *TypeObject, name string) *_csvstate {
	return _csv_get_state(ts)
}

func dialect_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var self *DialectObj
	var selfv Value
	ret := NULL
	dialect := NULL
	delimiter := NULL
	doublequote := NULL
	escapechar := NULL
	lineterminator := NULL
	quotechar := NULL
	quoting := NULL
	skipinitialspace := NULL
	strict := NULL
	var module_state *_csvstate

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"|OOOOOOOOO", dialect_kws,
		&dialect,
		&delimiter,
		&doublequote,
		&escapechar,
		&lineterminator,
		&quotechar,
		&quoting,
		&skipinitialspace,
		&strict) {
		return NULL
	}

	module_state = _csv_state_from_type(ts, type_, "dialect_new")
	if module_state == nil {
		return NULL
	}

	if !dialect.IsNULL() {
		if PyUnicode_Check(dialect) {
			dialect = get_dialect_from_registry(ts, dialect, module_state)
			if dialect.IsNULL() {
				return NULL
			}
		}
		/* Can we reuse this instance? */
		if PyObject_TypeCheck(dialect, module_state.dialect_type) &&
			delimiter.IsNULL() &&
			doublequote.IsNULL() &&
			escapechar.IsNULL() &&
			lineterminator.IsNULL() &&
			quotechar.IsNULL() &&
			quoting.IsNULL() &&
			skipinitialspace.IsNULL() &&
			strict.IsNULL() {
			return dialect
		}
	}

	selfv = PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if selfv.IsNULL() {
		return NULL
	}
	self = _DialectObj_CAST(selfv)
	self.lineterminator = NULL

	if !dialect.IsNULL() {
		// orochi: C's macro does goto err; the closure returns false for
		// that and each use jumps.
		DIALECT_GETATTR := func(v *Value, n string) bool {
			if v.IsNULL() {
				if PyObject_GetOptionalAttrString(ts, dialect, n, v) < 0 {
					return false
				}
			}
			return true
		}
		if !DIALECT_GETATTR(&delimiter, "delimiter") {
			goto err
		}
		if !DIALECT_GETATTR(&doublequote, "doublequote") {
			goto err
		}
		if !DIALECT_GETATTR(&escapechar, "escapechar") {
			goto err
		}
		if !DIALECT_GETATTR(&lineterminator, "lineterminator") {
			goto err
		}
		if !DIALECT_GETATTR(&quotechar, "quotechar") {
			goto err
		}
		if !DIALECT_GETATTR(&quoting, "quoting") {
			goto err
		}
		if !DIALECT_GETATTR(&skipinitialspace, "skipinitialspace") {
			goto err
		}
		if !DIALECT_GETATTR(&strict, "strict") {
			goto err
		}
	}

	/* check types and convert to C values */
	// DIASET(meth, name, target, src, dflt)
	if _set_char(ts, "delimiter", &self.delimiter, delimiter, ',') != 0 {
		goto err
	}
	if _set_bool(ts, "doublequote", &self.doublequote, doublequote, true) != 0 {
		goto err
	}
	if _set_char_or_none(ts, "escapechar", &self.escapechar, escapechar, NOT_SET) != 0 {
		goto err
	}
	if _set_str(ts, "lineterminator", &self.lineterminator, lineterminator, "\r\n") != 0 {
		goto err
	}
	if _set_char_or_none(ts, "quotechar", &self.quotechar, quotechar, '"') != 0 {
		goto err
	}
	if _set_int(ts, "quoting", &self.quoting, quoting, QUOTE_MINIMAL) != 0 {
		goto err
	}
	if _set_bool(ts, "skipinitialspace", &self.skipinitialspace, skipinitialspace, false) != 0 {
		goto err
	}
	if _set_bool(ts, "strict", &self.strict, strict, false) != 0 {
		goto err
	}

	/* validate options */
	if dialect_check_quoting(ts, self.quoting) != 0 {
		goto err
	}
	if Is(quotechar, Py_None) && quoting.IsNULL() {
		self.quoting = QUOTE_NONE
	}
	if self.quoting != QUOTE_NONE && self.quotechar == NOT_SET {
		PyErr_SetString(ts, PyExc_TypeError,
			"quotechar must be set if quoting enabled")
		goto err
	}
	if dialect_check_char(ts, "delimiter", self.delimiter, self, true) != 0 ||
		dialect_check_char(ts, "escapechar", self.escapechar, self,
			self.skipinitialspace == 0) != 0 ||
		dialect_check_char(ts, "quotechar", self.quotechar, self,
			self.skipinitialspace == 0) != 0 ||
		dialect_check_chars(ts, "delimiter", "escapechar",
			self.delimiter, self.escapechar) != 0 ||
		dialect_check_chars(ts, "delimiter", "quotechar",
			self.delimiter, self.quotechar) != 0 ||
		dialect_check_chars(ts, "escapechar", "quotechar",
			self.escapechar, self.quotechar) != 0 {
		goto err
	}

	ret = selfv
err:
	return ret
}

/* Since dialect is now a heap type, it inherits pickling method for
 * protocol 0 and 1 from object, therefore it needs to be overridden */

const dialect_reduce_doc = "raises an exception to avoid pickling"

func Dialect_reduce(ts *ThreadState, self Value, args *TupleObject) Value {
	PyErr_Format(ts, PyExc_TypeError,
		"cannot pickle '%.100s' instances", _PyType_Name(Py_TYPE(self)))
	return NULL
}

var dialect_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methVarargs(Dialect_reduce), MlFlags: METH_VARARGS, MlDoc: dialect_reduce_doc},
	{MlName: "__reduce_ex__", MlMeth: methVarargs(Dialect_reduce), MlFlags: METH_VARARGS, MlDoc: dialect_reduce_doc},
}

const Dialect_Type_doc = "CSV dialect\n" +
	"\n" +
	"The Dialect type records CSV parsing and generation options.\n"

// Dialect_clear and Dialect_traverse: orochi: left out (see the header).

// Dialect_Type is _csv.Dialect (C's Dialect_Type_slots and
// Dialect_Type_spec; orochi: a static type, see the header and init).
var Dialect_Type TypeObject

/*
 * Return an instance of the dialect type, given a Python instance or kwarg
 * description of the dialect
 */
func _call_dialect(ts *ThreadState, module_state *_csvstate, dialect_inst Value, kwargs *DictObject) Value {
	type_ := typeValue(module_state.dialect_type)
	if !dialect_inst.IsNULL() {
		return PyObject_VectorcallDict(ts, type_, []Value{dialect_inst}, kwargs)
	} else {
		return PyObject_VectorcallDict(ts, type_, nil, kwargs)
	}
}

/*
 * READER
 */
func parse_save_field(ts *ThreadState, self *ReaderObj) int {
	quoting := self.dialect.quoting
	var field Value

	if self.unquoted_field &&
		self.field_len == 0 &&
		(quoting == QUOTE_NOTNULL || quoting == QUOTE_STRINGS) {
		field = Py_None
	} else {
		field = PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND,
			self.field[:self.field_len])
		if field.IsNULL() {
			return -1
		}
		if self.unquoted_field &&
			self.field_len != 0 &&
			(quoting == QUOTE_NONNUMERIC || quoting == QUOTE_STRINGS) {
			tmp := PyNumber_Float(ts, field)
			if tmp.IsNULL() {
				return -1
			}
			field = tmp
		}
		self.field_len = 0
	}
	if PyList_Append(ts, self.fields, field) < 0 {
		return -1
	}
	return 0
}

func parse_grow_buff(ts *ThreadState, self *ReaderObj) int {
	// assert((size_t)self->field_size <= PY_SSIZE_T_MAX / sizeof(Py_UCS4));

	field_size_new := 4096
	if self.field_size != 0 {
		field_size_new = 2 * self.field_size
	}
	// PyMem_Resize(field_new, Py_UCS4, field_size_new) (orochi: see the
	// header)
	if uint(field_size_new) > math.MaxInt/4 {
		PyErr_NoMemory(ts)
		return 0
	}
	if largeRefused(ts, 4*field_size_new) {
		return 0
	}
	field_new := make([]uint32, field_size_new)
	copy(field_new, self.field)
	self.field = field_new
	self.field_size = field_size_new
	return 1
}

func parse_add_char(ts *ThreadState, self *ReaderObj, module_state *_csvstate, c rune) int {
	field_limit := module_state.field_limit // FT_ATOMIC_LOAD_SSIZE_RELAXED
	if self.field_len >= field_limit {
		PyErr_Format(ts, asType(module_state.error_obj),
			"field larger than field limit (%zd)",
			field_limit)
		return -1
	}
	if self.field_len == self.field_size && parse_grow_buff(ts, self) == 0 {
		return -1
	}
	self.field[self.field_len] = uint32(c)
	self.field_len++
	return 0
}

func parse_process_char(ts *ThreadState, self *ReaderObj, module_state *_csvstate, c rune) int {
	dialect := self.dialect

	switch self.state {
	case START_RECORD:
		/* start of record */
		if c == EOL {
			/* empty line - return [] */
			break
		} else if c == '\n' || c == '\r' {
			self.state = EAT_CRNL
			break
		}
		/* normal character - handle as START_FIELD */
		self.state = START_FIELD
		fallthrough
	case START_FIELD:
		/* expecting field */
		self.unquoted_field = true
		if c == '\n' || c == '\r' || c == EOL {
			/* save empty field - return [fields] */
			if parse_save_field(ts, self) < 0 {
				return -1
			}
			if c == EOL {
				self.state = START_RECORD
			} else {
				self.state = EAT_CRNL
			}
		} else if c == dialect.quotechar &&
			dialect.quoting != QUOTE_NONE {
			/* start quoted field */
			self.unquoted_field = false
			self.state = IN_QUOTED_FIELD
		} else if c == dialect.escapechar {
			/* possible escaped character */
			self.state = ESCAPED_CHAR
		} else if c == ' ' && dialect.skipinitialspace != 0 {
			/* ignore spaces at start of field */
		} else if c == dialect.delimiter {
			/* save empty field */
			if parse_save_field(ts, self) < 0 {
				return -1
			}
		} else {
			/* begin new unquoted field */
			if parse_add_char(ts, self, module_state, c) < 0 {
				return -1
			}
			self.state = IN_FIELD
		}

	case ESCAPED_CHAR:
		if c == '\n' || c == '\r' {
			if parse_add_char(ts, self, module_state, c) < 0 {
				return -1
			}
			self.state = AFTER_ESCAPED_CRNL
			break
		}
		if c == EOL {
			c = '\n'
		}
		if parse_add_char(ts, self, module_state, c) < 0 {
			return -1
		}
		self.state = IN_FIELD

	case AFTER_ESCAPED_CRNL:
		if c == EOL {
			break
		}
		fallthrough

	case IN_FIELD:
		/* in unquoted field */
		if c == '\n' || c == '\r' || c == EOL {
			/* end of line - return [fields] */
			if parse_save_field(ts, self) < 0 {
				return -1
			}
			if c == EOL {
				self.state = START_RECORD
			} else {
				self.state = EAT_CRNL
			}
		} else if c == dialect.escapechar {
			/* possible escaped character */
			self.state = ESCAPED_CHAR
		} else if c == dialect.delimiter {
			/* save field - wait for new field */
			if parse_save_field(ts, self) < 0 {
				return -1
			}
			self.state = START_FIELD
		} else {
			/* normal character - save in field */
			if parse_add_char(ts, self, module_state, c) < 0 {
				return -1
			}
		}

	case IN_QUOTED_FIELD:
		/* in quoted field */
		if c == EOL {
		} else if c == dialect.escapechar {
			/* Possible escape character */
			self.state = ESCAPE_IN_QUOTED_FIELD
		} else if c == dialect.quotechar &&
			dialect.quoting != QUOTE_NONE {
			if dialect.doublequote != 0 {
				/* doublequote; " represented by "" */
				self.state = QUOTE_IN_QUOTED_FIELD
			} else {
				/* end of quote part of field */
				self.state = IN_FIELD
			}
		} else {
			/* normal character - save in field */
			if parse_add_char(ts, self, module_state, c) < 0 {
				return -1
			}
		}

	case ESCAPE_IN_QUOTED_FIELD:
		if c == EOL {
			c = '\n'
		}
		if parse_add_char(ts, self, module_state, c) < 0 {
			return -1
		}
		self.state = IN_QUOTED_FIELD

	case QUOTE_IN_QUOTED_FIELD:
		/* doublequote - seen a quote in a quoted field */
		if dialect.quoting != QUOTE_NONE &&
			c == dialect.quotechar {
			/* save "" as " */
			if parse_add_char(ts, self, module_state, c) < 0 {
				return -1
			}
			self.state = IN_QUOTED_FIELD
		} else if c == dialect.delimiter {
			/* save field - wait for new field */
			if parse_save_field(ts, self) < 0 {
				return -1
			}
			self.state = START_FIELD
		} else if c == '\n' || c == '\r' || c == EOL {
			/* end of line - return [fields] */
			if parse_save_field(ts, self) < 0 {
				return -1
			}
			if c == EOL {
				self.state = START_RECORD
			} else {
				self.state = EAT_CRNL
			}
		} else if dialect.strict == 0 {
			if parse_add_char(ts, self, module_state, c) < 0 {
				return -1
			}
			self.state = IN_FIELD
		} else {
			/* illegal */
			PyErr_Format(ts, asType(module_state.error_obj), "'%c' expected after '%c'",
				dialect.delimiter,
				dialect.quotechar)
			return -1
		}

	case EAT_CRNL:
		if c == '\n' || c == '\r' {
		} else if c == EOL {
			self.state = START_RECORD
		} else {
			PyErr_Format(ts, asType(module_state.error_obj),
				"new-line character seen in unquoted field - "+
					"do you need to open the file with newline=''?")
			return -1
		}

	}
	return 0
}

func parse_reset(self *ReaderObj) int {
	self.fields = PyList_New(0).value() // Py_XSETREF(self->fields, PyList_New(0))
	if self.fields.IsNULL() {
		return -1
	}
	self.field_len = 0
	self.state = START_RECORD
	self.unquoted_field = false
	return 0
}

// parse_add_run adds the characters at the start of data that parse_process_char
// would only add to the field, and returns their number. It stops before the
// buffer has to grow and before the limit of a field, which parse_add_char
// handles. orochi: the reader is in the state IN_FIELD or IN_QUOTED_FIELD.
func parse_add_run(self *ReaderObj, module_state *_csvstate, data string) int {
	dialect := self.dialect
	field := self.field[self.field_len:self.field_size]
	if room := module_state.field_limit - self.field_len; room < len(field) {
		field = field[:max(room, 0)]
	}
	// The characters with a meaning. A character of the dialect that is not
	// set is negative.
	escape, a, b, d := dialect.escapechar, rune('\n'), rune('\r'), dialect.delimiter
	if self.state == IN_QUOTED_FIELD {
		a, b, d = escape, escape, escape
		if dialect.quoting != QUOTE_NONE {
			d = dialect.quotechar
		}
	}
	n := 0
	for n < len(data) && n < len(field) {
		c := rune(data[n])
		if c == escape || c == a || c == b || c == d {
			break
		}
		field[n] = uint32(c)
		n++
	}
	self.field_len += n
	return n
}

func Reader_iternext_lock_held(ts *ThreadState, op Value) Value {
	self := _ReaderObj_CAST(op)

	fields := NULL
	var c rune
	var pos, linelen int
	var kind int
	var data string
	var lineobj Value

	module_state := _csv_state_from_type(ts, Py_TYPE(op),
		"Reader.__next__")
	if module_state == nil {
		return NULL
	}

	if self.checks && iterator_stack_check(ts, " while calling a Python object") < 0 {
		return NULL
	}

	if parse_reset(self) < 0 {
		return NULL
	}
	for {
		lineobj = PyIter_Next(ts, self.input_iter)
		if lineobj.IsNULL() {
			/* End of input OR exception */
			if PyErr_Occurred(ts) == nil && (self.field_len != 0 ||
				self.state == IN_QUOTED_FIELD) {
				if self.dialect.strict != 0 {
					PyErr_SetString(ts, asType(module_state.error_obj),
						"unexpected end of data")
				} else if self.fields.IsNULL() {
					// orochi: the iterator advanced the reader and then
					// ended, where C appends to a NULL list.
					PyErr_SetString(ts, asType(module_state.error_obj),
						"iterator has already advanced the reader")
				} else if parse_save_field(ts, self) >= 0 {
					break
				}
			}
			return NULL
		}
		if !PyUnicode_Check(lineobj) {
			PyErr_Format(ts, asType(module_state.error_obj),
				"iterator should return strings, "+
					"not %.200s "+
					"(the file should be opened in text mode)",
				Py_TYPE(lineobj).TpName)
			return NULL
		}
		if self.fields.IsNULL() {
			PyErr_SetString(ts, asType(module_state.error_obj),
				"iterator has already advanced the reader")
			return NULL
		}
		self.line_num++
		kind = PyUnicode_KIND(asStr(lineobj))
		data = asStr(lineobj).data // PyUnicode_DATA
		pos = 0
		linelen = PyUnicode_GET_LENGTH(asStr(lineobj))
		for linelen != 0 { // while (linelen--)
			if kind == PyUnicode_1BYTE_KIND && (self.state == IN_FIELD || self.state == IN_QUOTED_FIELD) {
				if n := parse_add_run(self, module_state, data[pos:]); n != 0 {
					pos += n
					linelen -= n
					continue
				}
			}
			linelen--
			c = PyUnicode_READ(kind, data, pos)
			if parse_process_char(ts, self, module_state, c) < 0 {
				goto err
			}
			pos++
		}
		if parse_process_char(ts, self, module_state, EOL) < 0 {
			goto err
		}
		if self.state == START_RECORD {
			break
		}
	}

	fields = self.fields
	self.fields = NULL
err:
	return fields
}

func Reader_iternext(ts *ThreadState, op Value) Value {
	// orochi: no Py_BEGIN_CRITICAL_SECTION(op) (see the header).
	return Reader_iternext_lock_held(ts, op)
}

// Reader_dealloc, Reader_traverse and Reader_clear: orochi: left out (see
// the header).

const Reader_Type_doc = "CSV reader\n" +
	"\n" +
	"Reader objects are responsible for reading and parsing tabular data\n" +
	"in CSV format.\n"

var Reader_memberlist = []PyMemberDef{
	readonlyMember(PyMemberDef{
		Name: "dialect", // _Py_T_OBJECT, R_OFF(dialect)
		Get: func(ts *ThreadState, obj Value) Value {
			self := _ReaderObj_CAST(obj)
			if self.dialect == nil {
				return Py_None
			}
			return valueOf(self.dialect)
		},
	}),
	readonlyMember(PyMemberDef{
		Name: "line_num", // Py_T_ULONG, R_OFF(line_num)
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromUnsignedLong(_ReaderObj_CAST(obj).line_num)
		},
	}),
}

// Reader_Type is _csv.reader (C's Reader_Type_slots and Reader_Type_spec;
// orochi: a static type, see the header and init).
var Reader_Type TypeObject

func csv_reader(ts *ThreadState, module Value, args *TupleObject, keyword_args *DictObject) Value {
	var iterator, dialect Value
	module_state := get_csv_state(module)
	self := &ReaderObj{Object: Object{ObType: module_state.reader_type}} // PyObject_GC_New(ReaderObj, module_state->reader_type)

	self.dialect = nil
	self.fields = NULL
	self.input_iter = NULL
	self.field = nil
	self.field_size = 0
	self.line_num = 0

	if parse_reset(self) < 0 {
		return NULL
	}

	if !PyArg_UnpackTuple(ts, args, "reader", 1, 2, &iterator, &dialect) {
		return NULL
	}
	self.input_iter = PyObject_GetIter(ts, iterator)
	if self.input_iter.IsNULL() {
		return NULL
	}
	self.checks = iterator_depth(self.input_iter) != 0 || Py_IS_TYPE(self.input_iter, module_state.reader_type)
	d := _call_dialect(ts, module_state, dialect, keyword_args)
	if d.IsNULL() {
		return NULL
	}
	self.dialect = _DialectObj_CAST(d) // (DialectObj *)

	// PyObject_GC_Track(self)
	return valueOf(self)
}

/*
 * WRITER
 */
/* ---------------------------------------------------------------- */
func join_reset(self *WriterObj) {
	self.rec_len = 0
	self.num_fields = 0
}

const MEM_INCR = 32768

// join_is_plain reports whether join_append_data copies all the characters of
// data as they are and none of them asks for quotes.
func join_is_plain(dialect *DialectObj, data string) bool {
	if t := asStr(dialect.lineterminator).data; t != "\r\n" && t != "\n" {
		return false
	}
	delimiter, escape, quote := dialect.delimiter, dialect.escapechar, dialect.quotechar
	for i := 0; i < len(data); i++ {
		if c := rune(data[i]); c == delimiter || c == escape || c == quote || c == '\n' || c == '\r' {
			return false
		}
	}
	return true
}

// join_append_plain is join_append_data for a field that join_is_plain accepts:
// it returns the new length of the record.
func join_append_plain(self *WriterObj, data string, quoted, copy_phase bool) int {
	n := self.rec_len
	size := n + len(data)
	if self.num_fields > 0 {
		size++
	}
	if quoted {
		size += 2
	}
	if !copy_phase {
		return size
	}
	rec := self.rec[n:size]
	if self.num_fields > 0 {
		rec[0] = uint32(self.dialect.delimiter)
		rec = rec[1:]
	}
	if quoted {
		rec[0] = uint32(self.dialect.quotechar)
		rec[len(rec)-1] = uint32(self.dialect.quotechar)
		rec = rec[1 : len(rec)-1]
	}
	for i := range rec {
		rec[i] = uint32(data[i])
	}
	return size
}

/* Calculate new record length or append field to record.  Return new
 * record length.
 */
func join_append_data(ts *ThreadState, self *WriterObj, field_kind int, field_data string,
	field_len int, quoted *int,
	copy_phase int) int {
	dialect := self.dialect
	var i int
	var rec_len int

	// INCLEN and ADDCH(c) (orochi: closures that report false where C
	// jumps to overflow, see the header).
	INCLEN := func() bool {
		if copy_phase == 0 && rec_len == math.MaxInt { // PY_SSIZE_T_MAX
			return false
		}
		rec_len++
		return true
	}
	ADDCH := func(c rune) bool {
		if copy_phase != 0 {
			self.rec[rec_len] = uint32(c)
		}
		return INCLEN()
	}

	rec_len = self.rec_len
	if field_kind == PyUnicode_1BYTE_KIND && rec_len < math.MaxInt/2 && join_is_plain(dialect, field_data[:field_len]) {
		return join_append_plain(self, field_data[:field_len], *quoted != 0, copy_phase != 0)
	}

	/* If this is not the first field we need a field separator */
	if self.num_fields > 0 {
		if !ADDCH(dialect.delimiter) {
			goto overflow
		}
	}

	/* Handle preceding quote */
	if copy_phase != 0 && *quoted != 0 {
		if !ADDCH(dialect.quotechar) {
			goto overflow
		}
	}

	/* Copy/count field data */
	/* If field is null just pass over */
	for i = 0; i < field_len; i++ { // field_data && (i < field_len)
		c := PyUnicode_READ(field_kind, field_data, i)
		want_escape := 0

		if c == dialect.delimiter ||
			c == dialect.escapechar ||
			c == dialect.quotechar ||
			c == '\n' ||
			c == '\r' ||
			PyUnicode_FindChar(
				asStr(dialect.lineterminator), c, 0,
				PyUnicode_GET_LENGTH(asStr(dialect.lineterminator)), 1) >= 0 {
			if dialect.quoting == QUOTE_NONE {
				want_escape = 1
			} else {
				if c == dialect.quotechar {
					if dialect.doublequote != 0 {
						if !ADDCH(dialect.quotechar) {
							goto overflow
						}
					} else {
						want_escape = 1
					}
				} else if c == dialect.escapechar {
					want_escape = 1
				}
				if want_escape == 0 {
					*quoted = 1
				}
			}
			if want_escape != 0 {
				if dialect.escapechar == NOT_SET {
					PyErr_Format(ts, asType(self.error_obj),
						"need to escape, but no escapechar set")
					return -1
				}
				if !ADDCH(dialect.escapechar) {
					goto overflow
				}
			}
		}
		/* Copy field character into record buffer.
		 */
		if !ADDCH(c) {
			goto overflow
		}
	}

	if *quoted != 0 {
		if copy_phase != 0 {
			if !ADDCH(dialect.quotechar) {
				goto overflow
			}
		} else {
			if !INCLEN() { /* starting quote */
				goto overflow
			}
			if !INCLEN() { /* ending quote */
				goto overflow
			}
		}
	}
	return rec_len

overflow:
	PyErr_NoMemory(ts)
	return -1
}

func join_check_rec_size(ts *ThreadState, self *WriterObj, rec_len int) int {
	// assert(rec_len >= 0);

	if rec_len > self.rec_size {
		rec_size_new := uint(rec_len/MEM_INCR+1) * MEM_INCR // size_t
		// PyMem_Resize(rec_new, Py_UCS4, rec_size_new) (orochi: see the
		// header)
		if rec_size_new > math.MaxInt/4 {
			PyErr_NoMemory(ts)
			return 0
		}
		// orochi: C's realloc rarely copies, so C takes one step at a time;
		// here each step copies the record, which grows by half at least.
		if more := uint(self.rec_size/2*3+MEM_INCR) / MEM_INCR * MEM_INCR; more > rec_size_new && self.rec_size > MEM_INCR && !allocTooLarge(4*int(more)) {
			rec_size_new = more
		} else if largeRefused(ts, 4*int(rec_size_new)) {
			return 0
		}
		rec_new := make([]uint32, rec_size_new)
		copy(rec_new, self.rec)
		self.rec = rec_new
		self.rec_size = int(rec_size_new)
	}
	return 1
}

func join_append(ts *ThreadState, self *WriterObj, field Value, quoted int) int {
	dialect := self.dialect
	field_kind := -1
	field_data := "" // NULL (orochi: see the header)
	field_len := 0
	var rec_len int

	if !field.IsNULL() {
		field_kind = PyUnicode_KIND(asStr(field))
		field_data = asStr(field).data // PyUnicode_DATA
		field_len = PyUnicode_GET_LENGTH(asStr(field))
	}
	if field_len == 0 && dialect.delimiter == ' ' && dialect.skipinitialspace != 0 {
		if dialect.quoting == QUOTE_NONE ||
			(field.IsNULL() &&
				(dialect.quoting == QUOTE_STRINGS ||
					dialect.quoting == QUOTE_NOTNULL)) {
			PyErr_Format(ts, asType(self.error_obj),
				"empty field must be quoted if delimiter is a space "+
					"and skipinitialspace is true")
			return 0
		}
		quoted = 1
	}
	rec_len = join_append_data(ts, self, field_kind, field_data, field_len,
		&quoted, 0)
	if rec_len < 0 {
		return 0
	}

	/* grow record buffer if necessary */
	if join_check_rec_size(ts, self, rec_len) == 0 {
		return 0
	}

	self.rec_len = join_append_data(ts, self, field_kind, field_data, field_len,
		&quoted, 1)
	self.num_fields++

	return 1
}

func join_append_lineterminator(ts *ThreadState, self *WriterObj) int {
	var terminator_len, i int
	var term_kind int
	var term_data string

	terminator_len = PyUnicode_GET_LENGTH(asStr(self.dialect.lineterminator))
	if terminator_len == -1 {
		return 0
	}

	/* grow record buffer if necessary */
	if join_check_rec_size(ts, self, self.rec_len+terminator_len) == 0 {
		return 0
	}

	term_kind = PyUnicode_KIND(asStr(self.dialect.lineterminator))
	term_data = asStr(self.dialect.lineterminator).data // PyUnicode_DATA
	for i = 0; i < terminator_len; i++ {
		self.rec[self.rec_len+i] = uint32(PyUnicode_READ(term_kind, term_data, i))
	}
	self.rec_len += terminator_len

	return 1
}

func csv_writerow_lock_held(ts *ThreadState, op, seq Value) Value {
	self := _WriterObj_CAST(op)
	dialect := self.dialect
	var iter, field, line, result Value
	null_field := false

	iter = PyObject_GetIter(ts, seq)
	if iter.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Format(ts, asType(self.error_obj),
				"iterable expected, not %.200s",
				Py_TYPE(seq).TpName)
		}
		return NULL
	}

	/* Join all fields in internal buffer.
	 */
	join_reset(self)
	for {
		field = PyIter_Next(ts, iter)
		if field.IsNULL() {
			break
		}
		var append_ok int
		var quoted int

		switch dialect.quoting {
		case QUOTE_NONNUMERIC:
			quoted = boolToInt(!PyNumber_Check(field))
		case QUOTE_ALL:
			quoted = 1
		case QUOTE_STRINGS:
			quoted = boolToInt(PyUnicode_Check(field))
		case QUOTE_NOTNULL:
			quoted = boolToInt(!Is(field, Py_None))
		default:
			quoted = 0
		}

		null_field = Is(field, Py_None)
		if PyUnicode_Check(field) {
			append_ok = join_append(ts, self, field, quoted)
		} else if null_field {
			append_ok = join_append(ts, self, NULL, quoted)
		} else {
			var str Value

			str = PyObject_Str(ts, field)
			if str.IsNULL() {
				return NULL
			}
			append_ok = join_append(ts, self, str, quoted)
		}
		if append_ok == 0 {
			return NULL
		}
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	if self.num_fields > 0 && self.rec_len == 0 {
		if dialect.quoting == QUOTE_NONE ||
			(null_field &&
				(dialect.quoting == QUOTE_STRINGS ||
					dialect.quoting == QUOTE_NOTNULL)) {
			PyErr_Format(ts, asType(self.error_obj),
				"single empty field record must be quoted")
			return NULL
		}
		self.num_fields--
		if join_append(ts, self, NULL, 1) == 0 {
			return NULL
		}
	}

	/* Add line terminator.
	 */
	if join_append_lineterminator(ts, self) == 0 {
		return NULL
	}

	line = PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND,
		self.rec[:self.rec_len])
	if line.IsNULL() {
		return NULL
	}
	result = PyObject_CallOneArg(ts, self.write, line)
	return result
}

const csv_writerow_doc = "writerow($self, row, /)\n" +
	"--\n\n" +
	"Construct and write a CSV record from an iterable of fields.\n" +
	"\n" +
	"Non-string elements will be converted to string."

func csv_writerow(ts *ThreadState, op, seq Value) Value {
	// orochi: no Py_BEGIN_CRITICAL_SECTION(op) (see the header).
	return csv_writerow_lock_held(ts, op, seq)
}

const csv_writerows_doc = "writerows($self, rows, /)\n" +
	"--\n\n" +
	"Construct and write a series of iterables to a csv file.\n" +
	"\n" +
	"Non-string elements will be converted to string."

func csv_writerows(ts *ThreadState, self, seqseq Value) Value {
	var row_iter, row_obj, result Value

	row_iter = PyObject_GetIter(ts, seqseq)
	if row_iter.IsNULL() {
		return NULL
	}
	for {
		row_obj = PyIter_Next(ts, row_iter)
		if row_obj.IsNULL() {
			break
		}
		result = csv_writerow(ts, self, row_obj)
		if result.IsNULL() {
			return NULL
		}
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_None
}

var Writer_methods = []PyMethodDef{
	{MlName: "writerow", MlMeth: methO(csv_writerow), MlFlags: METH_O, MlDoc: csv_writerow_doc},
	{MlName: "writerows", MlMeth: methO(csv_writerows), MlFlags: METH_O, MlDoc: csv_writerows_doc},
}

var Writer_memberlist = []PyMemberDef{
	readonlyMember(PyMemberDef{
		Name: "dialect", // _Py_T_OBJECT, W_OFF(dialect)
		Get: func(ts *ThreadState, obj Value) Value {
			self := _WriterObj_CAST(obj)
			if self.dialect == nil {
				return Py_None
			}
			return valueOf(self.dialect)
		},
	}),
}

// Writer_traverse, Writer_clear and Writer_dealloc: orochi: left out (see
// the header).

const Writer_Type_doc = "CSV writer\n" +
	"\n" +
	"Writer objects are responsible for generating tabular data\n" +
	"in CSV format from sequence input.\n"

// Writer_Type is _csv.writer (C's Writer_Type_slots and Writer_Type_spec;
// orochi: a static type, see the header and init).
var Writer_Type TypeObject

func csv_writer(ts *ThreadState, module Value, args *TupleObject, keyword_args *DictObject) Value {
	var output_file, dialect Value
	module_state := get_csv_state(module)
	self := &WriterObj{Object: Object{ObType: module_state.writer_type}} // PyObject_GC_New(WriterObj, module_state->writer_type)

	self.dialect = nil
	self.write = NULL

	self.rec = nil
	self.rec_size = 0
	self.rec_len = 0
	self.num_fields = 0

	self.error_obj = module_state.error_obj

	if !PyArg_UnpackTuple(ts, args, "writer", 1, 2, &output_file, &dialect) {
		return NULL
	}
	if PyObject_GetOptionalAttr(ts, output_file,
		module_state.str_write,
		&self.write) < 0 {
		return NULL
	}
	if self.write.IsNULL() || !PyCallable_Check(self.write) {
		PyErr_SetString(ts, PyExc_TypeError,
			"argument 1 must have a \"write\" method")
		return NULL
	}
	d := _call_dialect(ts, module_state, dialect, keyword_args)
	if d.IsNULL() {
		return NULL
	}
	self.dialect = _DialectObj_CAST(d) // (DialectObj *)
	// PyObject_GC_Track(self)
	return valueOf(self)
}

/*
 * DIALECT REGISTRY
 */

/*[clinic input]
_csv.list_dialects

Return a list of all known dialect names.
[clinic start generated code]*/

func _csv_list_dialects_impl(ts *ThreadState, module Value) Value {
	return PyDict_Keys(ts, get_csv_state(module).dialects)
}

func csv_register_dialect(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	var name_obj, dialect_obj Value
	module_state := get_csv_state(module)
	var dialect Value

	if !PyArg_UnpackTuple(ts, args, "register_dialect", 1, 2, &name_obj, &dialect_obj) {
		return NULL
	}
	if !PyUnicode_Check(name_obj) {
		PyErr_SetString(ts, PyExc_TypeError,
			"dialect name must be a string")
		return NULL
	}
	dialect = _call_dialect(ts, module_state, dialect_obj, kwargs)
	if dialect.IsNULL() {
		return NULL
	}
	if PyDict_SetItem(ts, module_state.dialects, name_obj, dialect) < 0 {
		return NULL
	}
	return Py_None
}

/*[clinic input]
_csv.unregister_dialect

    name: object

Delete the name/dialect mapping associated with a string name.
[clinic start generated code]*/

func _csv_unregister_dialect_impl(ts *ThreadState, module, name Value) Value {
	module_state := get_csv_state(module)
	rc := PyDict_Pop(ts, module_state.dialects, name, nil)
	if rc < 0 {
		return NULL
	}
	if rc == 0 {
		PyErr_Format(ts, asType(module_state.error_obj), "unknown dialect")
		return NULL
	}
	return Py_None
}

/*[clinic input]
_csv.get_dialect

    name: object

Return the dialect instance associated with name.
[clinic start generated code]*/

func _csv_get_dialect_impl(ts *ThreadState, module, name Value) Value {
	return get_dialect_from_registry(ts, name, get_csv_state(module))
}

/*[clinic input]
_csv.field_size_limit

    new_limit: object = NULL

Sets an upper limit on parsed fields.

Returns old limit. If limit is not given, no new limit is set and
the old limit is returned
[clinic start generated code]*/

func _csv_field_size_limit_impl(ts *ThreadState, module, new_limit Value) Value {
	module_state := get_csv_state(module)
	old_limit := module_state.field_limit // FT_ATOMIC_LOAD_SSIZE_RELAXED
	if !new_limit.IsNULL() {
		if !PyLong_CheckExact(new_limit) {
			PyErr_Format(ts, PyExc_TypeError,
				"limit must be an integer")
			return NULL
		}
		new_limit_value := PyLong_AsSsize_t(ts, new_limit)
		if new_limit_value == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		module_state.field_limit = new_limit_value // FT_ATOMIC_STORE_SSIZE_RELAXED
	}
	return PyLong_FromSsize_t(old_limit)
}

/*
 * MODULE
 */

const csv_module_doc = "CSV parsing and writing.\n"

const csv_reader_doc = "reader($module, iterable, /, dialect='excel', **fmtparams)\n" +
	"--\n\n" +
	"Return a reader object that will process lines from the given iterable.\n" +
	"\n" +
	"The \"iterable\" argument can be any object that returns a line\n" +
	"of input for each iteration, such as a file object or a list.  The\n" +
	"optional \"dialect\" argument defines a CSV dialect.  The function\n" +
	"also accepts optional keyword arguments which override settings\n" +
	"provided by the dialect.\n" +
	"\n" +
	"The returned object is an iterator.  Each iteration returns a row\n" +
	"of the CSV file (which can span multiple input lines).\n"

const csv_writer_doc = "writer($module, fileobj, /, dialect='excel', **fmtparams)\n" +
	"--\n\n" +
	"Return a writer object that will write user data on the given file object.\n" +
	"\n" +
	"The \"fileobj\" argument can be any object that supports the file API.\n" +
	"The optional \"dialect\" argument defines a CSV dialect.  The function\n" +
	"also accepts optional keyword arguments which override settings\n" +
	"provided by the dialect.\n"

const csv_register_dialect_doc = "register_dialect($module, name, /, dialect='excel', **fmtparams)\n" +
	"--\n\n" +
	"Create a mapping from a string name to a CVS dialect.\n" +
	"\n" +
	"The optional \"dialect\" argument specifies the base dialect instance\n" +
	"or the name of the registered dialect.  The function also accepts\n" +
	"optional keyword arguments which override settings provided by the\n" +
	"dialect.\n"

var csv_methods = []PyMethodDef{
	{MlName: "reader", MlMeth: methVarargsKw(csv_reader),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: csv_reader_doc},
	{MlName: "writer", MlMeth: methVarargsKw(csv_writer),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: csv_writer_doc},
	{MlName: "register_dialect", MlMeth: methVarargsKw(csv_register_dialect),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: csv_register_dialect_doc},
	// _CSV_LIST_DIALECTS_METHODDEF
	{MlName: "list_dialects", MlMeth: methNoargs(_csv_list_dialects), MlFlags: METH_NOARGS, MlDoc: _csv_list_dialects__doc__},
	// _CSV_UNREGISTER_DIALECT_METHODDEF
	{MlName: "unregister_dialect", MlMeth: methFastcallKw(_csv_unregister_dialect), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _csv_unregister_dialect__doc__},
	// _CSV_GET_DIALECT_METHODDEF
	{MlName: "get_dialect", MlMeth: methFastcallKw(_csv_get_dialect), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _csv_get_dialect__doc__},
	// _CSV_FIELD_SIZE_LIMIT_METHODDEF
	{MlName: "field_size_limit", MlMeth: methFastcallKw(_csv_field_size_limit), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _csv_field_size_limit__doc__},
}

func csv_exec(ts *ThreadState, module Value) int {
	var temp Value
	// orochi: the state is the interpreter's, which _csv_get_state makes
	// the first time with the static types (C makes them here with
	// PyType_FromModuleAndSpec), the field limit, the dialect registry,
	// _csv.Error and str_write; see the header.
	module_state := _csv_get_state(ts)
	if module_state == nil {
		return -1
	}
	PyModule_SetState(module, module_state)

	temp = typeValue(module_state.dialect_type)
	if PyModule_AddObjectRef(ts, module, "Dialect", temp) < 0 {
		return -1
	}

	temp = typeValue(module_state.reader_type)
	if PyModule_AddObjectRef(ts, module, "Reader", temp) < 0 {
		return -1
	}

	temp = typeValue(module_state.writer_type)
	if PyModule_AddObjectRef(ts, module, "Writer", temp) < 0 {
		return -1
	}

	/* Add _dialects dictionary */
	if PyModule_AddObjectRef(ts, module, "_dialects", module_state.dialects) < 0 {
		return -1
	}

	/* Add quote styles into dictionary */
	for _, style := range quote_styles {
		if PyModule_AddIntConstant(ts, module, style.name,
			int64(style.style)) == -1 {
			return -1
		}
	}

	/* Add the CSV exception object to the module. */
	if PyModule_AddType(ts, module, asType(module_state.error_obj)) != 0 {
		return -1
	}

	return 0
}

// _csvmodule is the definition of the _csv module (C's csv_slots hold its
// exec function; orochi: see the header for the other two slots and the
// functions of the state).
var _csvmodule = PyModuleDef{
	MName:    "_csv",
	MDoc:     csv_module_doc,
	MMethods: csv_methods,
	MExec:    csv_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__csv makes the _csv module.
func PyInit__csv(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_csvmodule)
}

/* --- Modules/clinic/_csv.c.h ------------------------------------------- */

const _csv_list_dialects__doc__ = "list_dialects($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of all known dialect names."

func _csv_list_dialects(ts *ThreadState, module Value) Value {
	return _csv_list_dialects_impl(ts, module)
}

const _csv_unregister_dialect__doc__ = "unregister_dialect($module, /, name)\n" +
	"--\n" +
	"\n" +
	"Delete the name/dialect mapping associated with a string name."

// _csv_unregister_dialect_parser describes the parameters of
// _csv.unregister_dialect.
var _csv_unregister_dialect_parser = _PyArg_Parser{
	keywords: []string{"name"},
	fname:    "unregister_dialect",
}

func _csv_unregister_dialect(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var name Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_csv_unregister_dialect_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	name = args[0]
	return_value = _csv_unregister_dialect_impl(ts, module, name)

exit:
	return return_value
}

const _csv_get_dialect__doc__ = "get_dialect($module, /, name)\n" +
	"--\n" +
	"\n" +
	"Return the dialect instance associated with name."

// _csv_get_dialect_parser describes the parameters of _csv.get_dialect.
var _csv_get_dialect_parser = _PyArg_Parser{
	keywords: []string{"name"},
	fname:    "get_dialect",
}

func _csv_get_dialect(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var name Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_csv_get_dialect_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	name = args[0]
	return_value = _csv_get_dialect_impl(ts, module, name)

exit:
	return return_value
}

const _csv_field_size_limit__doc__ = "field_size_limit($module, /, new_limit=<unrepresentable>)\n" +
	"--\n" +
	"\n" +
	"Sets an upper limit on parsed fields.\n" +
	"\n" +
	"Returns old limit. If limit is not given, no new limit is set and\n" +
	"the old limit is returned"

// _csv_field_size_limit_parser describes the parameters of
// _csv.field_size_limit.
var _csv_field_size_limit_parser = _PyArg_Parser{
	keywords: []string{"new_limit"},
	fname:    "field_size_limit",
}

func _csv_field_size_limit(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	new_limit := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_csv_field_size_limit_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	new_limit = args[0]
skip_optional_pos:
	return_value = _csv_field_size_limit_impl(ts, module, new_limit)

exit:
	return return_value
}

func init() {
	// Dialect_Type_slots and Dialect_Type_spec.
	Dialect_Type = TypeObject{
		TpName:      "_csv.Dialect",
		specSlots:   true,
		TpBasicsize: 48, // sizeof(DialectObj)
		TpDoc:       Dialect_Type_doc,
		TpMembers:   Dialect_memberlist,
		TpGetset:    Dialect_getsetlist,
		TpNew:       dialect_new,
		TpMethods:   dialect_methods,
		// Py_tp_dealloc, Py_tp_clear and Py_tp_traverse: see the header.
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[DialectObj](0),
	}

	// Reader_Type_slots and Reader_Type_spec.
	Reader_Type = TypeObject{
		TpName:      "_csv.reader",
		specSlots:   true,
		TpBasicsize: 88, // sizeof(ReaderObj)
		TpDoc:       Reader_Type_doc,
		// Py_tp_traverse, Py_tp_clear and Py_tp_dealloc: see the header.
		TpIter:     PyObject_SelfIter,
		TpIternext: Reader_iternext,
		// Reader_methods has no methods.
		TpMembers: Reader_memberlist,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		layout: layoutOf[ReaderObj](0),
	}

	// Writer_Type_slots and Writer_Type_spec.
	Writer_Type = TypeObject{
		TpName:      "_csv.writer",
		specSlots:   true,
		TpBasicsize: 72, // sizeof(WriterObj)
		TpDoc:       Writer_Type_doc,
		// Py_tp_traverse, Py_tp_clear and Py_tp_dealloc: see the header.
		TpMethods: Writer_methods,
		TpMembers: Writer_memberlist,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		layout: layoutOf[WriterObj](0),
	}

	registerStaticType(&Dialect_Type)
	registerStaticType(&Reader_Type)
	registerStaticType(&Writer_Type)

	PyImport_AppendInittab("_csv", PyInit__csv)
}
