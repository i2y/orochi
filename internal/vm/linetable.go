// Translates the line table and the exception table of code objects of
// CPython 3.15.3: the writers of Python/assemble.c and
// Include/internal/pycore_code.h, and the readers of Objects/codeobject.c
// (source location tracking) with co_lines() and co_positions().
//
// orochi: a code object holds a position for each of its instructions
// (bytecode.Position) and decoded handlers (bytecode.Handler), and marshal
// writes them in an encoding of its own (marshal_code.go). co_linetable and
// co_exceptiontable are CPython's formats, of the code units that codeunits.go
// makes of the instructions.
//
// CPython takes any bytes for the linetable of code() and code.replace(),
// and so does orochi: a code object whose table is not the one that its
// instructions' positions would give keeps it as it is
// (PyCodeObject.coRawLinetable), for co_linetable, co_lines(),
// co_positions(), == and hash(), and has the positions that it gives to the
// instructions, for tracebacks and events. C reads past the end of a table
// whose last entry is cut short; here zeros follow the end.

package vm

import (
	"hash/crc32"
	"math"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// The kinds of the entries of a line table (_PyCodeLocationInfoKind).
const (
	/* short forms are 0 to 9 */
	PY_CODE_LOCATION_INFO_SHORT0 = 0
	/* one lineforms are 10 to 12 */
	PY_CODE_LOCATION_INFO_ONE_LINE0 = 10
	PY_CODE_LOCATION_INFO_ONE_LINE1 = 11
	PY_CODE_LOCATION_INFO_ONE_LINE2 = 12

	PY_CODE_LOCATION_INFO_NO_COLUMNS = 13
	PY_CODE_LOCATION_INFO_LONG       = 14
	PY_CODE_LOCATION_INFO_NONE       = 15
)

/* Writing (pycore_code.h, assemble.c) */

func write_varint(ptr []byte, val uint32) []byte {
	for val >= 64 {
		ptr = append(ptr, byte(64|(val&63)))
		val >>= 6
	}
	return append(ptr, byte(val))
}

func write_signed_varint(ptr []byte, val int32) []byte {
	var uval uint32
	if val < 0 {
		// (unsigned int)(-val) has an undefined behavior for INT_MIN
		uval = ((0 - uint32(val)) << 1) | 1
	} else {
		uval = uint32(val) << 1
	}
	return write_varint(ptr, uval)
}

func write_location_entry_start(ptr []byte, code, length int) []byte {
	return append(ptr, byte(128|(code<<3)|(length-1)))
}

// write_location_info_entry writes the entry of isize code units at loc,
// where *a_lineno is the line of the previous entry.
func write_location_info_entry(ptr []byte, a_lineno *int32, loc bytecode.Position, isize int) []byte {
	if loc.Line < 0 { // NO_LOCATION
		return write_location_entry_start(ptr, PY_CODE_LOCATION_INFO_NONE, isize)
	}
	line_delta := loc.Line - *a_lineno
	column := loc.Col
	end_column := loc.EndCol
	if column < 0 || end_column < 0 {
		if loc.EndLine == loc.Line || loc.EndLine < 0 {
			// write_location_info_no_column
			ptr = write_location_entry_start(ptr, PY_CODE_LOCATION_INFO_NO_COLUMNS, isize)
			*a_lineno = loc.Line
			return write_signed_varint(ptr, line_delta)
		}
	} else if loc.EndLine == loc.Line {
		if line_delta == 0 && column < 80 && end_column-column < 16 && end_column >= column {
			// write_location_info_short_form
			ptr = write_location_entry_start(ptr, PY_CODE_LOCATION_INFO_SHORT0+int(column>>3), isize)
			return append(ptr, byte((column&7)<<4|(end_column-column)))
		}
		if line_delta >= 0 && line_delta < 3 && column < 128 && end_column < 128 {
			// write_location_info_oneline_form
			ptr = write_location_entry_start(ptr, PY_CODE_LOCATION_INFO_ONE_LINE0+int(line_delta), isize)
			*a_lineno = loc.Line
			return append(ptr, byte(column), byte(end_column))
		}
	}
	// write_location_info_long_form
	ptr = write_location_entry_start(ptr, PY_CODE_LOCATION_INFO_LONG, isize)
	ptr = write_signed_varint(ptr, line_delta)
	ptr = write_varint(ptr, uint32(loc.EndLine-loc.Line))
	ptr = write_varint(ptr, uint32(column+1))
	ptr = write_varint(ptr, uint32(end_column+1))
	*a_lineno = loc.Line
	return ptr
}

// assemble_location_info returns the line table of the instructions at
// positions.
func assemble_location_info(positions []bytecode.Position, firstlineno int) string {
	ptr := make([]byte, 0, len(positions)*2)
	a_lineno := int32(firstlineno)
	for start := 0; start < len(positions); {
		loc := positions[start]
		size := 1
		for start+size < len(positions) && positions[start+size] == loc {
			size++
		}
		start += size
		// assemble_emit_location
		for size > 8 {
			ptr = write_location_info_entry(ptr, &a_lineno, loc, 8)
			size -= 8
		}
		ptr = write_location_info_entry(ptr, &a_lineno, loc, size)
	}
	return string(ptr)
}

// code_linetable is co.co_linetable, as a string.
func code_linetable(co *PyCodeObject) string {
	if co.coRawLinetable {
		return co.linetableData()
	}
	return co.units().linetable
}

/* Reading (codeobject.c) */

// PyCodeAddressRange is a range of code units with the same location. Its
// first fields are those of C's struct _opaque, where lo_next is an offset
// into linetable, whose length is C's limit.
type PyCodeAddressRange struct {
	computed_line int32
	lo_next       int
	linetable     string

	ar_start int
	ar_end   int
	ar_line  int32
}

func _PyLineTable_InitAddressRange(linetable string, firstlineno int, range_ *PyCodeAddressRange) {
	range_.lo_next = 0
	range_.linetable = linetable
	range_.ar_start = -1
	range_.ar_end = 0
	range_.computed_line = int32(firstlineno)
	range_.ar_line = -1
}

// linetableByte is the byte at offset i of a line table, 0 past its end.
func linetableByte(linetable string, i int) byte {
	if i < len(linetable) {
		return linetable[i]
	}
	return 0
}

func (bounds *PyCodeAddressRange) read_byte() byte {
	b := linetableByte(bounds.linetable, bounds.lo_next)
	bounds.lo_next++
	return b
}

func (bounds *PyCodeAddressRange) read_varint() int32 {
	read := uint32(bounds.read_byte())
	val := read & 63
	shift := 0
	for read&64 != 0 {
		read = uint32(bounds.read_byte())
		shift += 6
		val |= (read & 63) << shift
	}
	return int32(val)
}

func (bounds *PyCodeAddressRange) read_signed_varint() int32 {
	uval := uint32(bounds.read_varint())
	if uval&1 != 0 {
		return -int32(uval >> 1)
	}
	return int32(uval >> 1)
}

func (bounds *PyCodeAddressRange) at_end() bool {
	return bounds.lo_next >= len(bounds.linetable)
}

func get_line_delta(linetable string, ptr int) int32 {
	code := (linetable[ptr] >> 3) & 15
	switch code {
	case PY_CODE_LOCATION_INFO_NONE:
		return 0
	case PY_CODE_LOCATION_INFO_NO_COLUMNS, PY_CODE_LOCATION_INFO_LONG:
		r := PyCodeAddressRange{linetable: linetable, lo_next: ptr + 1} // scan_signed_varint
		return r.read_signed_varint()
	case PY_CODE_LOCATION_INFO_ONE_LINE0:
		return 0
	case PY_CODE_LOCATION_INFO_ONE_LINE1:
		return 1
	case PY_CODE_LOCATION_INFO_ONE_LINE2:
		return 2
	default:
		/* Same line */
		return 0
	}
}

func is_no_line_marker(b byte) bool { return b>>3 == 0x1f }

func (bounds *PyCodeAddressRange) advance() {
	first := bounds.linetable[bounds.lo_next]
	bounds.computed_line += get_line_delta(bounds.linetable, bounds.lo_next)
	if is_no_line_marker(first) {
		bounds.ar_line = -1
	} else {
		bounds.ar_line = bounds.computed_line
	}
	bounds.ar_start = bounds.ar_end
	bounds.ar_end += (int(first&7) + 1) * 2 // next_code_delta
	for {
		bounds.lo_next++
		if bounds.at_end() || bounds.linetable[bounds.lo_next]&128 != 0 {
			break
		}
	}
}

func (bounds *PyCodeAddressRange) advance_with_locations(endline, column, endcolumn *int32) {
	first_byte := bounds.read_byte()
	code := (first_byte >> 3) & 15
	bounds.ar_start = bounds.ar_end
	bounds.ar_end = bounds.ar_start + (int(first_byte&7)+1)*2
	switch code {
	case PY_CODE_LOCATION_INFO_NONE:
		bounds.ar_line, *endline = -1, -1
		*column, *endcolumn = -1, -1
	case PY_CODE_LOCATION_INFO_LONG:
		bounds.computed_line += bounds.read_signed_varint()
		bounds.ar_line = bounds.computed_line
		*endline = bounds.ar_line + bounds.read_varint()
		*column = bounds.read_varint() - 1
		*endcolumn = bounds.read_varint() - 1
	case PY_CODE_LOCATION_INFO_NO_COLUMNS:
		/* No column */
		bounds.computed_line += bounds.read_signed_varint()
		bounds.ar_line = bounds.computed_line
		*endline = bounds.ar_line
		*column, *endcolumn = -1, -1
	case PY_CODE_LOCATION_INFO_ONE_LINE0, PY_CODE_LOCATION_INFO_ONE_LINE1, PY_CODE_LOCATION_INFO_ONE_LINE2:
		/* one line form */
		line_delta := int32(code) - 10
		bounds.computed_line += line_delta
		bounds.ar_line = bounds.computed_line
		*endline = bounds.ar_line
		*column = int32(bounds.read_byte())
		*endcolumn = int32(bounds.read_byte())
	default:
		/* Short forms */
		second_byte := bounds.read_byte()
		bounds.ar_line = bounds.computed_line
		*endline = bounds.ar_line
		*column = int32(code)<<3 | int32(second_byte>>4)
		*endcolumn = *column + int32(second_byte&15)
	}
}

func _PyLineTable_NextAddressRange(range_ *PyCodeAddressRange) bool {
	if range_.at_end() {
		return false
	}
	range_.advance()
	return true
}

// linetable_positions returns the positions that linetable gives to n
// instructions, as PyCode_Addr2Location does for each: none for those past
// its end. A line that is negative, which C would report, becomes none.
func linetable_positions(linetable string, firstlineno, n int) []bytecode.Position {
	positions := make([]bytecode.Position, 0, n)
	var bounds PyCodeAddressRange
	_PyLineTable_InitAddressRange(linetable, firstlineno, &bounds)
	for len(positions) < n && !bounds.at_end() {
		entry := bounds
		p := bytecode.Position{}
		entry.advance_with_locations(&p.EndLine, &p.Col, &p.EndCol)
		p.Line = entry.ar_line
		if p.Line < 0 {
			p = noPosition
		}
		p.EndLine, p.Col, p.EndCol = max(p.EndLine, -1), max(p.Col, -1), max(p.EndCol, -1)
		bounds.advance()
		for range min((bounds.ar_end-bounds.ar_start)/2, n-len(positions)) {
			positions = append(positions, p)
		}
	}
	for len(positions) < n {
		positions = append(positions, noPosition)
	}
	return positions
}

var noPosition = bytecode.Position{Line: -1, EndLine: -1, Col: -1, EndCol: -1}

// remove_column_info_table returns the line table locations without its
// columns (C's remove_column_info; the one of this package takes the
// positions).
func remove_column_info_table(locations string) string {
	output := make([]byte, 0, 32)
	for offset := 0; offset < len(locations); {
		blength := int(locations[offset]&7) + 1
		if (locations[offset]>>3)&15 == PY_CODE_LOCATION_INFO_NONE {
			output = append(output, locations[offset])
		} else {
			output = write_location_entry_start(output, PY_CODE_LOCATION_INFO_NO_COLUMNS, blength)
			output = write_signed_varint(output, get_line_delta(locations, offset))
		}
		offset++
		for offset < len(locations) && locations[offset]&128 == 0 {
			offset++
		}
	}
	return string(output)
}

// codeFromTables returns the code object of con, whose co_code, linetable and
// exceptiontable are in CPython's formats, or NULL with an exception set. from
// is nil, or the code object that code.replace() copies: those of the three
// that it was not given are NULL. orochi: marshal's checks (r_code_validate)
// take the instructions and the tables in marshal's encoding.
func codeFromTables(ts *ThreadState, con *marshalCodeConstructor, nlocals int, varnames Value, from *PyCodeObject) Value {
	var u *codeUnits
	copied := from != nil && con.code.IsNULL() && con.linetable.IsNULL() && con.exceptiontable.IsNULL() && !from.hasGivenUnits()
	if copied {
		con.linetable = marshal_linetable_at(from, con.firstlineno)
	}
	if !con.linetable.IsNULL() && copied {
		con.code = marshal_code_bytes(from)
		con.exceptiontable = marshal_exceptiontable(from)
	} else {
		if !con.code.IsNULL() && PyBytes_GET_SIZE(con.code)%2 != 0 {
			PyErr_SetString(ts, PyExc_ValueError, "code: co_code is malformed")
			return NULL
		}
		var source *codeSource
		var err error
		source, u, err = readSource(con, from)
		if err != nil {
			PyErr_SetString(ts, PyExc_ValueError, "code: "+err.Error())
			return NULL
		}
		if con.linetable.IsNULL() {
			u.linetable = code_linetable(from)
		} else {
			u.linetable = strings.Clone(PyBytes_AS_STRING(con.linetable))
		}
		u.given = true
		// A table that code() or replace() was given is read again, as the
		// positions do not have the lines of it that wrapped around.
		own := from != nil && source.from == from && !from.coRawLinetable && u.linetable == code_linetable(from)
		known := !own && source.from == nil && crc32.ChecksumIEEE([]byte(u.linetable)) == source.crcLinetable
		if _Py_GetConfig(ts).CodeDebugRanges == 0 {
			u.linetable = remove_column_info_table(u.linetable)
		}
		con.linetable = NULL
		if own {
			con.linetable = marshal_linetable_at(from, con.firstlineno)
		}
		if con.linetable.IsNULL() {
			positions := linetable_positions_at(u.linetable, con.firstlineno, u.main)
			if known {
				for i, p := range source.moved {
					if p.Line, p.EndLine = p.Line+int32(con.firstlineno), p.EndLine+int32(con.firstlineno); p.Line < 0 {
						p = noPosition
					}
					positions[i] = p
				}
			}
			con.linetable = marshal_positions(positions, con.firstlineno)
		}
		con.code = PyBytes_FromString(source.instrs)
		con.exceptiontable = PyBytes_FromString(source.handlers)
	}

	if r_code_validate(ts, con, false) < 0 {
		return NULL
	}
	if nlocals != PyTuple_GET_SIZE(asTuple(varnames)) {
		PyErr_SetString(ts, PyExc_ValueError, "code: co_nlocals != len(co_varnames)")
		return NULL
	}
	res := r_code_new(ts, con)
	if res.IsNULL() || u == nil {
		return res
	}
	// The code object is not published yet. It keeps co_code and the tables
	// that it was given when its instructions and their positions would not
	// give the same ones.
	co := asCode(res)
	made := co.units()
	if made.code == u.code && made.linetable == u.linetable && made.exceptiontable == u.exceptiontable {
		return res
	}
	if made.linetable != u.linetable {
		// The positions are decoded now (units), and linetableData is free.
		co.setLinetableData(u.linetable)
		co.coRawLinetable = true
	}
	co.lazy().units.Store(u)
	return res
}

// marshal_linetable_at returns the linetable that marshal writes of a copy of
// co whose first line is firstlineno, or NULL when a line of it is not in the
// range of a C int (linetable_positions has them as CPython's line table does).
func marshal_linetable_at(co *PyCodeObject, firstlineno int) Value {
	if firstlineno == int(co.coFirstlineno) {
		return marshal_linetable(co)
	}
	delta := firstlineno - int(co.coFirstlineno)
	positions := slices.Clone(co.positions())
	for i := range positions {
		if p := &positions[i]; p.Line >= 0 {
			line, endLine := int(p.Line)+delta, int(p.EndLine)+delta
			if min(line, endLine) < math.MinInt32 || max(line, endLine) > math.MaxInt32 {
				return NULL
			}
			if p.Line, p.EndLine = int32(line), int32(endLine); p.Line < 0 {
				*p = noPosition
			}
		}
	}
	return marshal_positions(positions, firstlineno)
}

/* co_lines iterator object. */

type lineiterator struct {
	Object
	li_code *PyCodeObject
	li_line PyCodeAddressRange
}

func _source_offset_converter(value int32) Value {
	if value == -1 {
		return Py_None
	}
	return MakeInt(int64(value))
}

func lineiter_next(ts *ThreadState, self Value) Value {
	li := cast[lineiterator](self.O)
	bounds := &li.li_line
	if !_PyLineTable_NextAddressRange(bounds) {
		return NULL
	}
	start, line := bounds.ar_start, bounds.ar_line
	// Merge overlapping entries:
	for !bounds.at_end() {
		// orochi: C goes back to the previous entry when the next one has
		// another line; here bounds stays before it.
		next := *bounds
		next.advance()
		if next.ar_line != line {
			break
		}
		*bounds = next
	}
	end := bounds.ar_end
	return PyTuple_Pack(MakeInt(int64(start)), MakeInt(int64(end)), _source_offset_converter(line))
}

// code_lines is code.co_lines(): an iterator of (start, end, line) for the
// runs of instructions on one line, in bytes, two for a code unit.
func code_lines(ts *ThreadState, self Value) Value {
	co := asCode(self)
	li := cast[lineiterator](PyType_GenericAlloc(ts, &_PyLineIterator, 0).O)
	li.li_code = co
	_PyLineTable_InitAddressRange(code_linetable(co), int(co.coFirstlineno), &li.li_line)
	return valueOf(li)
}

/* co_positions iterator object. */

type positionsiterator struct {
	Object
	pi_code      *PyCodeObject
	pi_range     PyCodeAddressRange
	pi_offset    int
	pi_endline   int32
	pi_column    int32
	pi_endcolumn int32
	// orochi: pi_tuple is the tuple of the range, which the code units of an
	// instruction share.
	pi_tuple Value
}

func positionsiter_next(ts *ThreadState, self Value) Value {
	pi := cast[positionsiterator](self.O)
	if pi.pi_offset >= pi.pi_range.ar_end {
		if pi.pi_range.at_end() {
			return NULL
		}
		pi.pi_range.advance_with_locations(&pi.pi_endline, &pi.pi_column, &pi.pi_endcolumn)
		pi.pi_tuple = PyTuple_Pack(_source_offset_converter(pi.pi_range.ar_line), _source_offset_converter(pi.pi_endline),
			_source_offset_converter(pi.pi_column), _source_offset_converter(pi.pi_endcolumn))
	}
	pi.pi_offset += 2
	return pi.pi_tuple
}

// code_positions is code.co_positions(): an iterator of the (line,
// end_line, column, end_column) of each code unit, with None where it has
// none.
func code_positions(ts *ThreadState, self Value) Value {
	co := asCode(self)
	pi := cast[positionsiterator](PyType_GenericAlloc(ts, &_PyPositionsIterator, 0).O)
	pi.pi_code = co
	_PyLineTable_InitAddressRange(code_linetable(co), int(co.coFirstlineno), &pi.pi_range)
	return valueOf(pi)
}

// _PyLineIterator and _PyPositionsIterator are the types of the iterators
// of co_lines() and co_positions().
var _PyLineIterator, _PyPositionsIterator TypeObject

func init() {
	_PyLineIterator = TypeObject{
		TpName:      "line_iterator",
		TpBasicsize: 64, // sizeof(lineiterator)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpIter:      PyObject_SelfIter,
		TpIternext:  lineiter_next,
		layout:      layoutOf[lineiterator](0),
	}
	registerStaticType(&_PyLineIterator)
	_PyPositionsIterator = TypeObject{
		TpName:      "positions_iterator",
		TpBasicsize: 80, // sizeof(positionsiterator)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpIter:      PyObject_SelfIter,
		TpIternext:  positionsiter_next,
		layout:      layoutOf[positionsiterator](0),
	}
	registerStaticType(&_PyPositionsIterator)
}

/* The exception table (assemble.c; see InternalDocs/exception_handling.md) */

func assemble_emit_exception_table_item(ptr []byte, value, msb int) []byte {
	const continuation_bit = 64
	for _, shift := range []int{24, 18, 12, 6} {
		if value >= 1<<shift {
			ptr = append(ptr, byte((value>>shift)&0x3f|continuation_bit|msb))
			msb = 0
		}
	}
	return append(ptr, byte(value&0x3f|msb))
}

// code_exceptiontable is co.co_exceptiontable: the exception table in
// CPython's format, and after it the instructions (codeunits.go).
func code_exceptiontable(co *PyCodeObject) Value {
	return PyBytes_FromString(co.units().exceptiontable + unitsPayload(co))
}
