// Translates the parts of CPython 3.15.3 that marshal uses to read and
// write code objects (Python/marshal.c's TYPE_CODE, with _PyCode_Validate
// of Objects/codeobject.c, whose _PyCode_New is codeobject.go's), with
// orochi's encoding of its bytecode and the validation of what it reads.
//
// orochi: the format of code objects.
//
// A code object is TYPE_CODE followed by CPython's fields, in CPython's
// order: argcount, posonlyargcount, kwonlyargcount, stacksize and flags as
// longs; code, consts, names, localsplusnames, localspluskinds, filename,
// name and qualname as objects; firstlineno as a long; linetable and
// exceptiontable as objects. stacksize is the number of temporary
// registers after the localsplus (bytecode.Code.NRegs). code, linetable
// and exceptiontable are bytes objects, as in CPython, which hold
// orochi's register bytecode (internal/bytecode) in an encoding of
// orochi's own:
//
//   - A number is the zigzag encoding of a signed integer as an unsigned
//     LEB128 varint (encoding/binary's AppendVarint): 0 is 00, -1 is 01,
//     1 is 02, 63 is 7e, -64 is 7f, 64 is 80 01.
//   - code: for each instruction (bytecode.Instr), its operation and its
//     flags as one byte each, then the numbers A, B and C.
//   - linetable: for each instruction, its position (bytecode.Position) as
//     four numbers: the line minus the line of the previous instruction
//     (minus firstlineno for the first one), the end line minus the line,
//     the column, and the end column minus the column. A missing value is
//     -1, encoded the same way.
//   - exceptiontable: for each entry (bytecode.Handler), in order, four
//     numbers: the start minus the end of the previous entry (minus 0 for
//     the first one), the end minus the start, the target, and twice the
//     register plus 1 for an entry with Lasti.
//
// The format has no version number of its own. The pyc files that hold it
// start with PYC_MAGIC_NUMBER (import.go), which is orochi's and changes
// whenever this format or the meaning of the instructions does, as
// CPython's magic number changes with its bytecode; marshal.version (6)
// says nothing about code objects in CPython either.
//
// Reading validates a code object completely before it makes one
// (r_code_validate), so that no input can make the interpreter loop
// misbehave: it runs CPython's checks (_PyCode_Validate, and the check of
// intern_strings), decodes the three tables, checks the kinds of the
// localsplus, the structure of the code as bytecode.Validate does (operand
// kinds and ranges, runs of registers, jump targets, the exception table)
// with what the loop reads without checking (the flags and immediate
// operands, the registers that an instruction implies, such as A+1 of
// OpLoadMethod), that every loop passes an OpJumpBackward, which checks
// the eval breaker, or an OpYield, and the size of the code, then verifies
// what the loop assumes of the values in the registers it reads, following
// the control flow (marshalVerifier, below), and last runs
// bytecode.Validate itself (with the definite assignment of the temporary
// registers), whose work the size limits bound. A failure is a ValueError
// "bad marshal data (...)" naming what is wrong. The verifier models
// ceval_loop.go, and what frameobject.go, genobject.go and superobject.go
// do with a frame's registers: a change to the meaning of an instruction
// there must change it too, and change PYC_MAGIC_NUMBER.

package vm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// marshalCodeConstructor holds the fields of a code object that
// r_code_object read: CPython's struct _PyCodeConstructor, with the
// fields marshal sets. orochi: instrs, positions and handlers are what
// r_code_validate decoded of code, linetable and exceptiontable, for
// r_code_new.
type marshalCodeConstructor struct {
	/* metadata */
	filename Value
	name     Value
	qualname Value
	flags    int

	/* the code */
	code        Value
	firstlineno int
	linetable   Value

	/* used by the code */
	consts Value
	names  codeNames // orochi: and localsplusnames

	/* mapping frame offsets to information */
	localspluskinds Value // Bytes object, one byte per variable

	/* args (within varnames) */
	argcount        int
	posonlyargcount int
	kwonlyargcount  int

	/* needed to create the frame */
	stacksize int

	/* used by the eval loop */
	exceptiontable Value

	// orochi: decoded by r_code_validate, but for the positions, which it
	// validates and keeps in linetableEnc, linetable's bytes or a copy of them
	// (PyCodeObject.linetableData()).
	//
	// The instructions are decoded, or, when the code object is to refer to
	// what marshal read, only counted, and checked if they are not trusted:
	// instrsEnc is then their encoding, and instrs the first ones, for
	// init_code.
	instrs       []bytecode.Instr
	instrsEnc    string
	linetableEnc string
	handlers     []bytecode.Handler
}

/* Writing orochi's encoding */

// marshal_code_bytes returns the co_code that marshal writes of co: the
// generic inverse of its load-time specialized instructions, in orochi's
// encoding.
func marshal_code_bytes(co *PyCodeObject) Value {
	if co.instrsData() != "" && marshal_shortest(co.instrsData()) {
		return PyBytes_FromString(co.instrsData())
	}
	instrs := genericInstructions(co)
	return PyBytes_FromString(string(marshal_encode_code(make([]byte, 0, 5*len(instrs)), instrs)))
}

// marshal_encode_code appends the encoding of the generic instructions instrs
// to buf.
func marshal_encode_code(buf []byte, instrs []bytecode.Instr) []byte {
	for i := range instrs {
		in := &instrs[i]
		if a, b, c := zigzag(int64(in.A)), zigzag(int64(in.B)), zigzag(int64(in.C)); a|b|c < 0x80 {
			buf = append(buf, byte(in.Op), in.Flags, byte(a), byte(b), byte(c))
			continue
		}
		buf = append(buf, byte(in.Op), in.Flags)
		buf = binary.AppendVarint(buf, int64(in.A))
		buf = binary.AppendVarint(buf, int64(in.B))
		buf = binary.AppendVarint(buf, int64(in.C))
	}
	return buf
}

// zigzag returns the unsigned number that a varint holds for x.
func zigzag(x int64) uint64 { return uint64(x<<1) ^ uint64(x>>63) }

// marshal_shortest reports whether each number of data, which marshal has
// read or the compiler encoded, takes as few bytes as it can, so that encoding
// it again gives data: a longer one ends in a byte of 0. It can be false for an
// operation or flags of 128 and more before a 0.
func marshal_shortest(data string) bool {
	for i := 1; i < len(data); i++ {
		if data[i] == 0 && data[i-1] >= 0x80 {
			return false
		}
	}
	return true
}

// marshal_linetable returns the linetable that marshal writes of co:
// the positions of its instructions in orochi's encoding. orochi: the
// positions of a code object that marshal read may not be decoded yet
// (PyCodeObject.linetableData()); their encoding is then written again number
// by number, which gives the bytes that encoding the decoded positions
// would, without decoding them. A line table of another code object's
// (PyCodeObject.coRawLinetable) is written as the positions it gives, as a
// file holds a position for each instruction.
func marshal_linetable(co *PyCodeObject) Value {
	p := co.decodedPositions()
	if p == nil && marshal_shortest(co.linetableData()) {
		return PyBytes_FromString(co.linetableData())
	}
	if p == nil {
		r := marshalCodeReader{data: co.linetableData()}
		buf := make([]byte, 0, len(co.linetableData()))
		for r.more() {
			// The encoding was validated when marshal read it.
			v, _ := r.number()
			buf = binary.AppendVarint(buf, v)
		}
		return PyBytes_FromString(string(buf))
	}
	return marshal_positions(*p, int(co.coFirstlineno))
}

// marshal_positions returns positions in orochi's encoding, relative to
// firstlineno.
func marshal_positions(positions []bytecode.Position, firstlineno int) Value {
	return PyBytes_FromString(string(marshal_encode_positions(make([]byte, 0, 4*len(positions)), positions, firstlineno)))
}

// marshal_encode_positions appends the encoding of positions, relative to
// firstlineno, to buf.
func marshal_encode_positions(buf []byte, positions []bytecode.Position, firstlineno int) []byte {
	prev := int64(firstlineno)
	for i := range positions {
		p := &positions[i]
		line, end := int64(p.Line)-prev, int64(p.EndLine)-int64(p.Line)
		col, width := int64(p.Col), int64(p.EndCol)-int64(p.Col)
		prev = int64(p.Line)
		if a, b, c, d := zigzag(line), zigzag(end), zigzag(col), zigzag(width); a|b|c|d < 0x80 {
			buf = append(buf, byte(a), byte(b), byte(c), byte(d))
			continue
		}
		buf = binary.AppendVarint(buf, line)
		buf = binary.AppendVarint(buf, end)
		buf = binary.AppendVarint(buf, col)
		buf = binary.AppendVarint(buf, width)
	}
	return buf
}

// marshal_exceptiontable returns the exceptiontable that marshal writes of
// co: its exception table in orochi's encoding.
func marshal_exceptiontable(co *PyCodeObject) Value {
	return marshal_handlers(co.coExceptiontable)
}

// marshal_handlers returns handlers in orochi's encoding.
func marshal_handlers(handlers []bytecode.Handler) Value {
	buf := make([]byte, 0, 4*len(handlers))
	prevEnd := int64(0)
	for _, h := range handlers {
		lasti := int64(0)
		if h.Lasti {
			lasti = 1
		}
		buf = binary.AppendVarint(buf, int64(h.Start)-prevEnd)
		buf = binary.AppendVarint(buf, int64(h.End)-int64(h.Start))
		buf = binary.AppendVarint(buf, int64(h.Target))
		buf = binary.AppendVarint(buf, 2*int64(h.Reg)+lasti)
		prevEnd = int64(h.End)
	}
	return PyBytes_FromString(string(buf))
}

/* Reading orochi's encoding */

// marshalCodeReader reads the numbers of orochi's encoding from data.
type marshalCodeReader struct {
	data string
	pos  int
}

// more reports whether data has more bytes.
func (r *marshalCodeReader) more() bool { return r.pos < len(r.data) }

// byte reads a byte.
func (r *marshalCodeReader) byte() (byte, bool) {
	if r.pos >= len(r.data) {
		return 0, false
	}
	b := r.data[r.pos]
	r.pos++
	return b, true
}

// number reads a number as binary.Varint does, reporting false for a
// truncated one or one that does not fit in 64 bits.
func (r *marshalCodeReader) number() (int64, bool) {
	var x uint64
	var s uint
	for i := 0; i < binary.MaxVarintLen64; i++ {
		b, ok := r.byte()
		if !ok {
			return 0, false
		}
		if b < 0x80 {
			if i == binary.MaxVarintLen64-1 && b > 1 {
				return 0, false
			}
			x |= uint64(b) << s
			v := int64(x >> 1)
			if x&1 != 0 {
				v = ^v
			}
			return v, true
		}
		x |= uint64(b&0x7f) << s
		s += 7
	}
	return 0, false
}

// number32 reads a number that must fit in an int32.
func (r *marshalCodeReader) number32() (int32, bool) {
	v, ok := r.number()
	if !ok || v != int64(int32(v)) {
		return 0, false
	}
	return int32(v), true
}

// zigzag7 returns the number whose encoding is the one byte b, below 0x80.
func zigzag7(b byte) int32 { return int32(b>>1) ^ -int32(b&1) }

// marshal_read_code decodes the instructions of co_code.
func marshal_read_code(data string) ([]bytecode.Instr, error) {
	// An instruction takes 5 bytes at least.
	return marshal_append_code(make([]bytecode.Instr, 0, len(data)/5), data, math.MaxInt)
}

// marshal_append_code appends the first n instructions of data to instrs.
func marshal_append_code(instrs []bytecode.Instr, data string, n int) ([]bytecode.Instr, error) {
	r := marshalCodeReader{data: data}
	for r.more() && len(instrs) < n {
		// The operands of most instructions are numbers of one byte.
		if d := r.data[r.pos:]; len(d) >= 5 && (d[2]|d[3]|d[4]) < 0x80 {
			instrs = append(instrs, bytecode.Instr{Op: bytecode.Op(d[0]), Flags: d[1], A: zigzag7(d[2]), B: zigzag7(d[3]), C: zigzag7(d[4])})
			r.pos += 5
			continue
		}
		var in bytecode.Instr
		op, _ := r.byte()
		flags, ok1 := r.byte()
		a, ok2 := r.number32()
		b, ok3 := r.number32()
		c, ok4 := r.number32()
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return nil, fmt.Errorf("code: instruction %d is truncated or has an operand out of range", len(instrs))
		}
		in.Op, in.Flags, in.A, in.B, in.C = bytecode.Op(op), flags, a, b, c
		instrs = append(instrs, in)
	}
	return instrs, nil
}

// marshal_decode_code decodes the instructions of a code object that refers
// to their encoding (PyCodeObject.instrsData()), which marshal_read_code accepted.
func marshal_decode_code(data string) []bytecode.Instr {
	instrs, err := marshal_read_code(data)
	if err != nil {
		panic("orochi: the instructions of a code object do not decode: " + err.Error())
	}
	return slices.Clip(instrs)
}

// marshal_count_positions returns the number of positions of data, a linetable
// that marshal_scan_linetable accepts.
func marshal_count_positions(data string) int {
	n := 0
	for i := range len(data) {
		n += boolToInt(data[i] < 0x80) // the end of a number
	}
	return n / 4
}

// marshal_count_code returns the number of instructions of data, which
// marshal_read_code accepts.
func marshal_count_code(data string) int {
	n := 0
	for i := 0; i < len(data); n++ {
		i += 2 // the operation and the flags
		for range 3 {
			for i < len(data) && data[i] >= 0x80 {
				i++
			}
			i++
		}
	}
	return n
}

// marshal_read_linetable decodes the n positions of a code object whose first
// line is firstlineno.
func marshal_read_linetable(data string, n, firstlineno int) ([]bytecode.Position, error) {
	return marshal_append_linetable(make([]bytecode.Position, 0, min(n, len(data)/4)), data, n, firstlineno)
}

// marshal_append_linetable is marshal_read_linetable in the memory of
// positions.
func marshal_append_linetable(positions []bytecode.Position, data string, n, firstlineno int) ([]bytecode.Position, error) {
	_, err := marshal_scan_linetable(data, n, firstlineno, &positions)
	if err != nil {
		return nil, err
	}
	return positions, nil
}

// marshal_check_linetable checks the n positions of a code object whose first
// line is firstlineno, as marshal_read_linetable does, without decoding them.
func marshal_check_linetable(data string, n, firstlineno int) error {
	_, err := marshal_scan_linetable(data, n, firstlineno, nil)
	return err
}

// marshal_decode_linetable decodes the positions that marshal_check_linetable
// accepted (a code object's linetableData).
func marshal_decode_linetable(data string, firstlineno int) []bytecode.Position {
	positions, err := marshal_read_linetable(data, marshal_count_positions(data), firstlineno)
	if err != nil {
		panic("orochi: the positions of a code object do not decode: " + err.Error())
	}
	return positions
}

// positions returns the position of each instruction of co, and after them
// those of the stores (bytecode.Code.Positions), which it decodes at their
// first need (linetableData). Any goroutine may call it:
// the decoded positions are published atomically, and two goroutines that
// decode them at once decode the same.
func (co *PyCodeObject) positions() []bytecode.Position {
	if p := co.decodedPositions(); p != nil {
		return *p
	}
	positions := marshal_decode_linetable(co.linetableData(), int(co.coFirstlineno))
	if co.lazy().positions.CompareAndSwap(nil, &positions) {
		return positions
	}
	return *co.decodedPositions()
}

// decodedPositions returns the positions of co if they are decoded, or nil.
func (co *PyCodeObject) decodedPositions() *[]bytecode.Position {
	if l := co.coLazy.Load(); l != nil {
		return l.positions.Load()
	}
	return nil
}

// marshal_scan_linetable reads the n positions of a code object whose first
// line is firstlineno, appending them to *out unless out is nil, and returns
// their number.
func marshal_scan_linetable(data string, n, firstlineno int, out *[]bytecode.Position) (int, error) {
	r := marshalCodeReader{data: data}
	count := 0
	prev := int64(firstlineno)
	for r.more() {
		dline, ok1 := r.number()
		dend, ok2 := r.number()
		col, ok3 := r.number()
		dcol, ok4 := r.number()
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return count, fmt.Errorf("linetable: position %d is truncated", count)
		}
		line := prev + dline
		p := bytecode.Position{
			Line: int32(line), EndLine: int32(line + dend),
			Col: int32(col), EndCol: int32(col + dcol),
		}
		if int64(p.Line) != line || int64(p.EndLine) != line+dend ||
			int64(p.Col) != col || int64(p.EndCol) != col+dcol ||
			p.Line < -1 || p.EndLine < -1 || p.Col < -1 || p.EndCol < -1 {
			return count, fmt.Errorf("linetable: position %d is out of range", count)
		}
		if count == n {
			return count, fmt.Errorf("linetable: more than %d positions", n)
		}
		if out != nil {
			*out = append(*out, p)
		}
		count++
		prev = line
	}
	if count != n {
		return count, fmt.Errorf("linetable: %d positions for %d instructions", count, n)
	}
	return count, nil
}

// marshal_read_exceptiontable decodes the entries of co_exceptiontable.
func marshal_read_exceptiontable(data string) ([]bytecode.Handler, error) {
	r := marshalCodeReader{data: data}
	var handlers []bytecode.Handler
	prevEnd := int64(0)
	for r.more() {
		dstart, ok1 := r.number()
		length, ok2 := r.number()
		target, ok3 := r.number()
		reg, ok4 := r.number()
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return nil, fmt.Errorf("exceptiontable: entry %d is truncated", len(handlers))
		}
		start := prevEnd + dstart
		h := bytecode.Handler{
			Start: int32(start), End: int32(start + length), Target: int32(target),
			Reg: int32(reg >> 1), Lasti: reg&1 != 0,
		}
		if int64(h.Start) != start || int64(h.End) != start+length ||
			int64(h.Target) != target || int64(h.Reg) != reg>>1 {
			return nil, fmt.Errorf("exceptiontable: entry %d is out of range", len(handlers))
		}
		handlers = append(handlers, h)
		prevEnd = start + length
	}
	return handlers, nil
}

/* Validating and making code objects */

// The limits of the size of a code object that marshal reads. orochi:
// bytecode.Validate keeps a bit per register for each block, marshalVerifier a
// few bits per register of its states for each block, and a value for each of
// those that are live there: these keep their memory and time in check on
// hostile data, far above what the compiler makes of any source
// (TestMarshalLargeCode).
const (
	marshal_MAX_STACKSIZE  = 1 << 22 // temporary registers
	marshal_MAX_CODE_BITS  = 1 << 30 // blocks times registers
	marshal_MAX_LIVE_BITS  = 1 << 28 // blocks times the registers of their states
	marshal_MAX_READS      = 1 << 24 // registers that the instructions read
	marshal_MAX_STATES     = 1 << 23 // the live registers of all blocks
	marshal_MAX_CELL_MOVES = 1 << 24 // what bytecode.CellMoves looks at
	marshal_MAX_PASSES     = 64      // the work of the verification, in passes over the code
	marshal_MAX_STEPS      = 1 << 32 // the same in steps
)

// r_code_validate is _PyCode_Validate for the code object that
// r_code_object read, followed by the check of intern_strings and the
// validation of orochi's bytecode. It returns 0, or -1 with an
// exception set. static is RFILE.static.
func r_code_validate(ts *ThreadState, con *marshalCodeConstructor, static bool) int {
	/* Check argument types */
	if con.argcount < con.posonlyargcount || con.posonlyargcount < 0 ||
		con.kwonlyargcount < 0 ||
		con.stacksize < 0 || con.flags < 0 ||
		con.code.IsNULL() || !PyBytes_Check(con.code) ||
		con.consts.IsNULL() || !PyTuple_Check(con.consts) ||
		con.names.noTuple ||
		con.localspluskinds.IsNULL() || !PyBytes_Check(con.localspluskinds) ||
		con.names.nlocalsplus() != PyBytes_GET_SIZE(con.localspluskinds) ||
		con.name.IsNULL() || !PyUnicode_Check(con.name) ||
		con.qualname.IsNULL() || !PyUnicode_Check(con.qualname) ||
		con.filename.IsNULL() || !PyUnicode_Check(con.filename) ||
		con.linetable.IsNULL() || !PyBytes_Check(con.linetable) ||
		con.exceptiontable.IsNULL() || !PyBytes_Check(con.exceptiontable) {
		PyErr_BadInternalCall(ts)
		return -1
	}

	/* Make sure that code is indexable with an int, this is
	   a long running assumption in ceval.c and many parts of
	   the interpreter. */
	if PyBytes_GET_SIZE(con.code) > INT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError, "code: co_code larger than INT_MAX")
		return -1
	}
	// orochi: C checks here that co_code is a whole number of code units
	// ("code: co_code is malformed"); decoding orochi's encoding, below,
	// checks that it is a whole number of instructions.

	/* Ensure that the co_varnames has enough names to cover the arg counts.
	 * Note that totalargs = nlocals - nplainlocals.  We check nplainlocals
	 * here to avoid the possibility of overflow (however remote). */
	kinds := []byte(PyBytes_AS_STRING(con.localspluskinds))
	nlocals, _, _ := get_localsplus_counts(kinds)
	nplainlocals := nlocals -
		con.argcount -
		con.kwonlyargcount -
		boolToInt(con.flags&CO_VARARGS != 0) -
		boolToInt(con.flags&CO_VARKEYWORDS != 0)
	if nplainlocals < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "code: co_varnames is too small")
		return -1
	}

	// orochi: _PyCode_New interns names and localsplusnames first
	// (intern_code_constants), raising SystemError for an item that is not
	// a str; the validation below reads them as strs, so their check comes
	// first. r_code_new interns them.
	if !con.names.allStrs(ts) {
		return -1
	}

	if err := marshal_check_code(ts, con, kinds, static); err == errCodeMemory {
		PyErr_NoMemory(ts)
		return -1
	} else if err != nil {
		PyErr_SetString(ts, PyExc_ValueError, "bad marshal data ("+err.Error()+")")
		return -1
	}
	return 0
}

// boolToInt returns 1 for true and 0 for false, as C converts a
// comparison to int.
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// marshal_decode_trusted_code decodes the bytecode tables of con without
// the hostile-input verification. It is only for code embedded in the
// executable. The type and shape checks of r_code_validate have already
// run. static says that the data is part of the executable.
func marshal_decode_trusted_code(con *marshalCodeConstructor, static bool) error {
	code := PyBytes_AS_STRING(con.code)
	if static {
		// Most of the executable's bytecode never runs: it is decoded when
		// it first does (codeReady).
		first, err := marshal_append_code(make([]bytecode.Instr, 0, codeFirstInstrs), code, codeFirstInstrs)
		if err != nil {
			return err
		}
		handlers, err := marshal_read_exceptiontable(PyBytes_AS_STRING(con.exceptiontable))
		if err != nil {
			return err
		}
		con.instrs, con.instrsEnc, con.linetableEnc, con.handlers = first, code, PyBytes_AS_STRING(con.linetable), handlers
		return nil
	}
	instrs, err := marshal_read_code(code)
	if err != nil {
		return err
	}
	linetable := PyBytes_AS_STRING(con.linetable)
	n := len(instrs) + bytecode.CountStores(instrs, PyBytes_GET_SIZE(con.localspluskinds))
	if err := marshal_check_linetable(linetable, n, con.firstlineno); err != nil {
		return err
	}
	handlers, err := marshal_read_exceptiontable(PyBytes_AS_STRING(con.exceptiontable))
	if err != nil {
		return err
	}
	// A copy, so that the code object does not keep the data that marshal
	// read alive, of which linetable may be a part.
	con.instrs, con.linetableEnc, con.handlers = instrs, strings.Clone(linetable), handlers
	return nil
}

// marshal_check_code decodes the instructions, positions and exception
// table of con into con.instrs, con.positions and con.handlers, and checks
// that the interpreter loop can run them.
//
// When static is set, the code object is to refer to con.code and
// con.linetable, and the decoded forms are in the verifier's memory.
func marshal_check_code(ts *ThreadState, con *marshalCodeConstructor, kinds []byte, static bool) error {
	v := newMarshalVerifier()
	defer v.release()
	var instrs []bytecode.Instr
	var err error
	code, linetable := PyBytes_AS_STRING(con.code), PyBytes_AS_STRING(con.linetable)
	// An instruction takes 5 bytes at least, a position 4.
	if marshalRefused(v.instrsMem, len(code)/5) || marshalRefused(v.positionsMem, len(linetable)/4) {
		return errCodeMemory
	}
	if static {
		instrs, err = marshal_append_code(v.instrsMem, code, math.MaxInt)
		v.instrsMem = instrs[:0]
	} else {
		instrs, err = marshal_read_code(code)
	}
	if err != nil {
		return err
	}
	// The positions are decoded for bytecode.Validate only: the code
	// object keeps their encoding (PyCodeObject.linetableData()).
	positions, err := marshal_append_linetable(v.positionsMem, linetable, len(instrs)+bytecode.CountStores(instrs, len(kinds)), con.firstlineno)
	if err != nil {
		return err
	}
	v.positionsMem = positions[:0]
	handlers, err := marshal_read_exceptiontable(PyBytes_AS_STRING(con.exceptiontable))
	if err != nil {
		return err
	}
	*v = marshalVerifier{
		marshalVerifierMemory: v.marshalVerifierMemory,
		instrs:                instrs,
		handlers:              handlers,
		consts:                asTuple(con.consts).ObItem,
		kinds:                 kinds,
		flags:                 con.flags,
		nlocalsplus:           len(kinds),
		nregs:                 len(kinds) + con.stacksize,
		nargs: con.argcount + con.kwonlyargcount +
			boolToInt(con.flags&CO_VARARGS != 0) + boolToInt(con.flags&CO_VARKEYWORDS != 0),
		nnames:  con.names.n,
		ncommon: len(ts.interp.commonConsts),
	}
	if con.stacksize > marshal_MAX_STACKSIZE {
		return fmt.Errorf("code: %d temporary registers", con.stacksize)
	}
	if err := v.checkLocalsplus(); err != nil {
		return err
	}
	if con.flags&CO_HAS_DOCSTRING != 0 && len(v.consts) == 0 {
		return fmt.Errorf("code: CO_HAS_DOCSTRING without constants")
	}
	if err := v.precheck(); err != nil {
		return err
	}
	if err := v.checkLoops(); err != nil {
		return err
	}
	if err := v.verify(); err != nil {
		return err
	}
	// bytecode.Validate comes last: its cost is bounded only by the checks
	// above. It reads only the numbers of the localsplus, the constants and
	// the names.
	v.bcStrings = marshalResize(v.bcStrings, max(len(kinds), v.nnames))
	v.bcConsts = marshalResize(v.bcConsts, len(v.consts))
	strs := v.bcStrings
	bc := &bytecode.Code{
		Flags:           con.flags,
		ArgCount:        con.argcount,
		PosOnlyArgCount: con.posonlyargcount,
		KwOnlyArgCount:  con.kwonlyargcount,
		FirstLineNo:     con.firstlineno,
		LocalsPlusNames: strs[:len(kinds)],
		LocalsPlusKinds: kinds,
		NRegs:           con.stacksize,
		Consts:          v.bcConsts,
		Names:           strs[:v.nnames],
		Instrs:          instrs,
		Positions:       positions,
		Handlers:        handlers,
	}
	if err := bytecode.Validate(bc); err != nil {
		return err
	}
	con.handlers = handlers
	if static {
		con.instrs = slices.Clone(instrs[:min(len(instrs), codeFirstInstrs)])
		con.instrsEnc, con.linetableEnc = code, linetable
	} else {
		con.instrs, con.linetableEnc = instrs, strings.Clone(linetable)
	}
	return nil
}

// r_code_new makes the code object that r_code_validate validated with
// _PyCode_New, and returns it, or NULL with an exception set.
func r_code_new(ts *ThreadState, con *marshalCodeConstructor) Value {
	co := _PyCode_New(ts, &_PyCodeConstructor{
		filename:        asStr(con.filename),
		name:            asStr(con.name),
		qualname:        asStr(con.qualname),
		flags:           con.flags,
		code:            con.instrs,
		codeEnc:         con.instrsEnc,
		firstlineno:     con.firstlineno,
		linetableEnc:    con.linetableEnc,
		encoded:         true,
		consts:          asTuple(con.consts),
		names:           con.names,
		localspluskinds: con.localspluskinds,
		argcount:        con.argcount,
		posonlyargcount: con.posonlyargcount,
		kwonlyargcount:  con.kwonlyargcount,
		stacksize:       con.stacksize,
		exceptiontable:  con.handlers,
		ownSlices:       true,
	})
	if co == nil {
		return NULL
	}
	return co.value()
}

/* The verification of the instructions */

// marshalVerifier checks that the interpreter loop (ceval_loop.go) can run
// a code object. The loop reads registers without checking them: it
// converts them with cast, which is unsafe for an object of another type,
// takes the items of tuples it expects of some length, and passes values on
// to functions that do not expect NULL. So the verifier proves, for each
// instruction that can run, what each register it reads may hold.
//
// It knows of a value a set of kinds (mk*: a cell, a str, None, an
// exception, ..., any other object, NULL), and more of tuples (their
// length and the kinds of their items) and of lists (the OpBuildList that
// made them). It follows the control flow (jumps, and the exception
// table's edges, from every instruction: see before) from the state of a
// new frame: the arguments bound, the cells and free variables made
// (_PyFrame_MakeCellsAndFreeVars), the other registers NULL. A register's
// value at an instruction is the union of what reaches it on every path
// (an abstract interpretation; a block's state keeps only the registers
// that some block reads before it writes them, the other registers being
// unknown at its start, and of those it joins only the ones that a path
// from its start reads before writing them, holding NULL in the others:
// liveness).
//
// What else changes a frame's registers is modeled too: frame.f_locals
// writes any object to a variable that is not hidden (CO_FAST_HIDDEN) and
// is not a cell variable holding a cell (it sets the contents of a cell
// then), and never makes one NULL (framelocalsproxy_setitem); generator
// methods resume a frame at its OpYield, write the sent value to its
// register A (gen_send_ex2), raise at it (throw() and close()), and raise at
// the first instruction of a generator that has not started; and a jump that
// a trace function makes with frame.f_lineno puts into the registers only what
// this verification says that they may hold at its target (frame_jump.go). The
// other readers of registers check what they read (framelocalsproxy_getval,
// frame_get_var, super() without arguments), except for _PyGen_yf, which reads
// the register C of an OpYield with Flags&1. A free variable's register always
// holds a cell. That of a cell variable, an argument among them, does not: an
// inlined comprehension has the values of its variable of the same name there.
// No other code reaches the temporary registers.
//
// What the loop's helpers return is what they are meant to return (for
// example, CHECK_EG_MATCH's match and rest are exceptions or None, as the
// compiler's code assumes, although a split() method of an exception group
// written in Python could return anything; and CLEANUP_THROW's value is not
// NULL, although that of a StopIteration that was made without calling its
// __init__ is): those are the loop's concern, as they are in CPython.
//
// orochi: the verifier accepts any object for the defaults and the keyword
// defaults of OpMakeFunction and the type parameters of
// INTRINSIC_SUBSCRIPT_GENERIC, whose types CPython only asserts: the loop
// and the intrinsic check them. In the compiler's own code they are
// variables (the arguments of the function of a generic function's type
// parameters, and the cell .type_params), which other code can change:
// calling the code object with other arguments, or writing frame.f_locals.
type marshalVerifier struct {
	instrs      []bytecode.Instr
	handlers    []bytecode.Handler
	consts      []Value
	kinds       []byte
	flags       int
	nlocalsplus int
	nregs       int
	nargs       int // the registers that hold the arguments
	nnames      int
	ncommon     int // the constants of OpLoadCommonConstant

	// The slices of the verification, whose memory the next one reuses.
	marshalVerifierMemory

	cur uint32 // the stamp of the block being run (work)

	// raiseH is the handler that the block has joined its state into, or nil: the
	// next edge to it joins only what was written since (wrote).
	raiseH   *bytecode.Handler
	raiseCur uint32

	mode  int
	pc    int
	err   error
	steps int64 // the work done, against budget
	limit int64

	// targets are the instructions whose state the caller asks for (stateAt),
	// which start blocks of their own.
	targets []int

	cells     bool       // the code has variables in cells of its own
	cellSteps int64      // the instructions that CellMoves looks at in all
	cellMoves []cellMove // the memory of before

	// from is what the registers of a frame hold that goes on at the
	// instruction fromPC, one of targets: another path into the code than its
	// start (nil: none).
	from   []Value
	fromPC int

	// The lists that OpBuildList makes, by the index of the instruction: the
	// kinds of their items, and whether they escape (anything but the
	// instructions that append to them, copy them to temporary registers or
	// read their items may get them). They are made when first written.
	siteElems   map[int32]uint16
	siteEscaped map[int32]bool

	constTuples map[*Object]aval // the tuples of constKinds, made when first written
	reads       int64            // the registers that the instructions read
	nraise      int64            // the most states that the instructions join into handlers'
}

// marshalVerifierMemory holds the slices of a verification. A verifier
// comes from marshalVerifiers with them empty, and each part of the
// verification sizes the ones it uses (marshalResize, marshalZeroed).
type marshalVerifierMemory struct {
	// What marshal_check_code decodes, when the code object keeps the
	// encoding instead.
	instrsMem    []bytecode.Instr
	positionsMem []bytecode.Position

	// The blocks: the block of each instruction and the first instruction
	// of each block, and the instructions that start one.
	blockOf []int32
	starts  []int32
	leader  []bool

	// The handler of each instruction: its index in handlers, or -1
	// (precheck checked that the ranges do not overlap).
	hidx []int32

	// The registers of the states of the blocks (gRegs), and the state of
	// each block on entry: the values of the registers that are live there
	// (liveRegs, and states, from liveStart[b] on), whether a path has reached
	// it, and whether it changed since it was run.
	gRegs     []int32
	liveRegs  []int32
	liveStart []int32
	states    []aval
	reached   []bool
	dirty     []bool

	// The state at the instruction being run: the registers whose stamp is
	// cur have the value in work, the others are unknown. In the mode
	// vmEffects, the registers whose stamp is cur are those written since the
	// start of the block, and read collects the others that it reads.
	work  []aval
	stamp []uint32
	read  []bool

	// The registers live at the target of raiseH, whose stamp is raiseCur, with
	// the place of each in its state, and those of them that were written since
	// the last edge to it.
	raiseStamp []uint32
	raisePos   []int32
	wrote      []int32

	preps []int32 // the INTRINSIC_PREP_RERAISE_STAR and their lists

	// The liveness of the registers of the blocks' states (liveness): what
	// vmEffects found each block reads before it writes (effUse), writes
	// (effDef) and flows to (effSucc), from effStart[3*b] on, and the
	// registers live at the entry of each block, as bits of the indexes of
	// gRegs (live), with gIndex the index of each register in gRegs (-1:
	// none). useBits and defBits are effUse and effDef as such bits.
	effUse, effDef, effSucc []int32
	effStart                []int32
	gIndex                  []int32
	live, useBits, defBits  []uint64

	// checkLoops' successors, marks, work list and stack.
	loopSuccs []int32
	loopNSucc []uint8
	loopState []uint8
	loopWork  []int32
	loopStack []marshalLoopVisit

	// The names, constants and localsplus names of the bytecode.Code that
	// bytecode.Validate checks, which it reads only the number of.
	bcStrings []string
	bcConsts  []bytecode.Const
}

// marshalLoopVisit is an entry of checkLoops' stack: an instruction and the
// next of its successors to visit.
type marshalLoopVisit struct {
	pc   int32
	next uint8
}

// marshalVerifiers holds the verifiers whose memory the next verifications
// reuse.
var marshalVerifiers = sync.Pool{New: func() any { return new(marshalVerifier) }}

// marshal_MAX_POOLED is the most items of states that a verifier keeps
// for the next verification.
const marshal_MAX_POOLED = 1 << 16

// newMarshalVerifier returns a verifier of marshalVerifiers with its
// slices empty.
func newMarshalVerifier() *marshalVerifier {
	v := marshalVerifiers.Get().(*marshalVerifier)
	m := &v.marshalVerifierMemory
	m.blockOf, m.starts, m.leader, m.hidx = m.blockOf[:0], m.starts[:0], m.leader[:0], m.hidx[:0]
	m.gRegs, m.liveRegs, m.liveStart, m.states = m.gRegs[:0], m.liveRegs[:0], m.liveStart[:0], m.states[:0]
	m.reached, m.dirty = m.reached[:0], m.dirty[:0]
	m.work, m.stamp, m.read, m.preps = m.work[:0], m.stamp[:0], m.read[:0], m.preps[:0]
	m.raiseStamp, m.raisePos, m.wrote = m.raiseStamp[:0], m.raisePos[:0], m.wrote[:0]
	m.effUse, m.effDef, m.effSucc, m.effStart = m.effUse[:0], m.effDef[:0], m.effSucc[:0], m.effStart[:0]
	m.gIndex, m.live, m.useBits, m.defBits = m.gIndex[:0], m.live[:0], m.useBits[:0], m.defBits[:0]
	m.loopSuccs, m.loopNSucc = m.loopSuccs[:0], m.loopNSucc[:0]
	m.loopState, m.loopWork, m.loopStack = m.loopState[:0], m.loopWork[:0], m.loopStack[:0]
	m.bcStrings, m.bcConsts = m.bcStrings[:0], m.bcConsts[:0]
	return v
}

// release puts v back into marshalVerifiers, without what it verified, unless
// its memory is large.
func (v *marshalVerifier) release() {
	if cap(v.states) > marshal_MAX_POOLED || cap(v.instrsMem) > marshal_MAX_POOLED || cap(v.positionsMem) > marshal_MAX_POOLED || cap(v.blockOf) > marshal_MAX_POOLED || cap(v.work) > marshal_MAX_POOLED {
		return
	}
	*v = marshalVerifier{marshalVerifierMemory: v.marshalVerifierMemory}
	marshalVerifiers.Put(v)
}

// marshalResize returns s with the length n, in its memory when it is large
// enough. The items are what they were: the caller writes each before it
// reads it.
func marshalResize[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

// marshalZeroed returns s with the length n and its items zero, in its
// memory when it is large enough.
func marshalZeroed[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	s = s[:n]
	clear(s)
	return s
}

// errCodeMemory is the error of the verification of a code object that needs more
// memory than there is: r_code_validate raises MemoryError for it.
var errCodeMemory = errors.New("code: not enough memory to verify")

// marshalRefused asks for the memory that marshalResize and marshalZeroed take to
// give s the length n, and reports whether there is not enough.
func marshalRefused[T any](s []T, n int) bool {
	var item T
	return cap(s) < n && allocTooLarge(n*int(unsafe.Sizeof(item)))
}

// The modes of marshalVerifier.step.
const (
	vmEffects = iota // find the registers that a block reads before it writes them
	vmFlow           // compute the states of the blocks, checking the instructions
	vmFinal          // follow the lists that the blocks make
)

// The kinds of values.
const (
	mkNull   uint16 = 1 << iota // NULL
	mkCell                      // a cell
	mkStr                       // a str
	mkNone                      // None
	mkExc                       // an exception (an instance of BaseException)
	mkTuple                     // a tuple
	mkList                      // a list
	mkDict                      // a dict
	mkInterp                    // a string.templatelib.Interpolation
	mkFunc                      // a function
	mkLasti                     // an int that is the index of an instruction of the code
	mkOther                     // any other object
	mkAnext                     // what GET_ANEXT gives, which only the SEND and its YIELD read (anextInit)

	mkObj = mkCell | mkStr | mkNone | mkExc | mkTuple | mkList | mkDict | mkInterp | mkFunc | mkLasti | mkOther
)

// aval is what the verifier knows of the values that a register can hold.
type aval struct {
	k uint16 // the kinds
	// The tuples: the kinds of their items and of their first three items,
	// and their length (-1: unknown, or not always the same).
	elems uint16
	pos   [3]uint16
	tlen  int32
	// The lists: the OpBuildList that made them (-2: unknown, or not always
	// the same).
	site int32
}

var (
	avObj       = aval{k: mkObj, elems: mkObj, pos: [3]uint16{mkObj, mkObj, mkObj}, tlen: -1, site: -2}
	avObjOrNull = aval{k: mkObj | mkNull, elems: mkObj, pos: [3]uint16{mkObj, mkObj, mkObj}, tlen: -1, site: -2}
	avTop       = avObjOrNull
	avNull      = aval{k: mkNull}
)

// avOf returns the aval of the kinds k with nothing more known.
func avOf(k uint16) aval {
	a := aval{k: k}
	if k&mkTuple != 0 {
		a.elems, a.pos, a.tlen = mkObj, [3]uint16{mkObj, mkObj, mkObj}, -1
	}
	if k&mkList != 0 {
		a.site = -2
	}
	return a
}

// norm forgets the tuple and list fields of a without tuples and lists.
func (a aval) norm() aval {
	if a.k&mkTuple == 0 {
		a.elems, a.pos, a.tlen = 0, [3]uint16{}, 0
	}
	if a.k&mkList == 0 {
		a.site = 0
	}
	return a
}

// constKind returns the kind of the constant c.
func constKind(c Value) uint16 {
	switch {
	case Is(c, Py_None):
		return mkNone
	case PyUnicode_Check(c):
		return mkStr
	case PyTuple_Check(c):
		return mkTuple
	case PyList_Check(c):
		// The list is the constant's: it is the same list each time.
		return mkList
	case PyDict_Check(c):
		return mkDict
	}
	return mkOther
}

// constKinds returns the aval of the constant c. The tuples' are
// remembered, as marshal data can hold a tuple many times. It looks at the
// items of a tuple, and not at theirs, which code.replace can nest as deep
// as the memory allows.
func (v *marshalVerifier) constKinds(c Value) aval {
	if !PyTuple_Check(c) {
		return avOf(constKind(c))
	}
	if a, ok := v.constTuples[c.O]; ok {
		return a
	}
	items := asTuple(c).ObItem
	a := aval{k: mkTuple, tlen: int32(len(items))}
	if int(a.tlen) != len(items) {
		a.tlen = -1
	}
	for i, item := range items {
		ik := constKind(item)
		a.elems |= ik
		if i < len(a.pos) {
			a.pos[i] = ik
		}
	}
	v.steps += int64(len(items))
	if v.constTuples == nil {
		v.constTuples = make(map[*Object]aval)
	}
	v.constTuples[c.O] = a
	return a
}

// fail records the first error of the verification.
func (v *marshalVerifier) fail(format string, args ...any) {
	if v.mode == vmEffects || v.err != nil {
		return
	}
	in := &v.instrs[v.pc]
	v.err = fmt.Errorf("bytecode: instruction %d (%s): "+format, append([]any{v.pc, in.Op}, args...)...)
}

// addSiteElems adds k to the kinds of the items of the lists that the
// instruction site made.
func (v *marshalVerifier) addSiteElems(site int32, k uint16) {
	if v.siteElems == nil {
		v.siteElems = make(map[int32]uint16)
	}
	v.siteElems[site] |= k
}

// escape records that the lists that the instruction site made escape.
func (v *marshalVerifier) escape(site int32) {
	if site >= 0 {
		if v.siteEscaped == nil {
			v.siteEscaped = make(map[int32]bool)
		}
		v.siteEscaped[site] = true
	}
}

// join adds b to a, reporting whether a changed.
func (v *marshalVerifier) join(a *aval, b aval) bool {
	if *a == b {
		return false
	}
	old := *a
	if b.k&mkTuple != 0 {
		if a.k&mkTuple == 0 {
			a.elems, a.pos, a.tlen = b.elems, b.pos, b.tlen
		} else {
			if a.tlen != b.tlen {
				a.tlen = -1
			}
			a.elems |= b.elems
			for i := range a.pos {
				a.pos[i] |= b.pos[i]
			}
		}
	}
	if b.k&mkList != 0 {
		if a.k&mkList == 0 {
			a.site = b.site
		} else if a.site != b.site {
			v.escape(a.site)
			v.escape(b.site)
			a.site = -2
		}
	}
	a.k |= b.k
	return *a != old
}

// exposed reports whether frame.f_locals can write the register r: a
// variable that is not hidden; a free variable's cell is written instead.
func (v *marshalVerifier) exposed(r int32) bool {
	if int(r) >= v.nlocalsplus {
		return false
	}
	k := v.kinds[r]
	return k&CO_FAST_HIDDEN == 0 && k != CO_FAST_FREE
}

// get returns the value of the register r in the state.
func (v *marshalVerifier) get(r int32) aval {
	if v.stamp[r] != v.cur {
		// Not live at the start of this block, nor written in it: unknown
		// (which never happens, as the instructions read only those).
		return avTop
	}
	return v.work[r]
}

// set sets the value of the register r in the state.
func (v *marshalVerifier) set(r int32, a aval) {
	if v.mode == vmEffects && v.stamp[r] != v.cur {
		v.effDef = append(v.effDef, r)
	}
	v.work[r] = a
	v.stamp[r] = v.cur
	if v.raiseStamp[r] == v.raiseCur {
		v.wrote = append(v.wrote, r)
	}
}

// val returns what the register r may hold when it is read: what the
// instructions wrote to it, and any object that frame.f_locals may have
// written instead.
func (v *marshalVerifier) val(r int32) aval { return v.widen(r, v.get(r)) }

// widen returns a, which is what the instructions have written to the register
// r, with what frame.f_locals may have written instead.
func (v *marshalVerifier) widen(r int32, a aval) aval {
	if v.exposed(r) && (v.kinds[r]&CO_FAST_CELL == 0 || a.k != mkCell) {
		v.join(&a, avObj)
	}
	return a
}

// How an instruction reads a register.
const (
	rdNull  = 1 << iota // it may be NULL
	rdCopy              // its value is copied (a list in it does not escape)
	rdPeek              // the value is only tested (a list in it does not escape)
	rdList              // the list is appended to, extended or its items read
	rdAnext             // it may be the awaitable of an async for
)

// rd reads the register r for the instruction: need are the kinds of value
// that it may hold (0: any object), and NULL only with rdNull. It returns
// what the register may hold.
func (v *marshalVerifier) rd(r int32, need uint16, flags int) aval {
	v.steps++
	if v.mode == vmEffects {
		if v.stamp[r] != v.cur {
			v.read[r] = true
			v.effUse = append(v.effUse, r)
		}
		return avTop
	}
	a := v.val(r)
	if flags&rdNull == 0 && a.k&mkNull != 0 {
		v.fail("register r%d may be NULL", r)
	}
	if flags&rdAnext == 0 && a.k&mkAnext != 0 {
		v.fail("register r%d may hold the awaitable of an async for", r)
	}
	if need != 0 && a.k&^(need|mkNull) != 0 {
		v.fail("register r%d may hold another object than the instruction reads", r)
	}
	if flags&(rdCopy|rdPeek|rdList) == 0 && a.k&mkList != 0 {
		v.escape(a.site)
	}
	return a
}

// rdRun reads the registers start..start+n-1 as rd does, returning the
// kinds they may hold.
func (v *marshalVerifier) rdRun(start, n int32) uint16 {
	k := uint16(0)
	for i := int32(0); i < n; i++ {
		k |= v.rd(start+i, 0, 0).k
	}
	return k
}

// wr writes a to the register r.
func (v *marshalVerifier) wr(r int32, a aval) {
	v.steps++
	if v.mode != vmEffects && int(r) < v.nlocalsplus {
		if v.kinds[r] == CO_FAST_FREE && a.k&^mkCell != 0 {
			v.fail("may write another object than a cell to the free variable r%d", r)
		}
		if a.k&mkAnext != 0 {
			v.fail("writes the awaitable of an async for to the variable r%d", r)
		}
		if a.k&mkList != 0 {
			v.escape(a.site)
		}
	}
	v.set(r, a)
}

// refine replaces the value of the register r in the state by f of it.
func (v *marshalVerifier) refine(r int32, f func(aval) aval) {
	if v.mode != vmEffects {
		v.set(r, f(v.get(r)).norm())
	}
}

// flowTo joins the state into the state of the block that starts with the
// instruction to, with the value of the register r replaced by f of it
// when f is not nil (the refinement of the branch).
func (v *marshalVerifier) flowTo(to int, r int32, f func(aval) aval) {
	if v.mode == vmEffects {
		v.effSucc = append(v.effSucc, v.blockOf[to])
	}
	if v.mode != vmFlow {
		return
	}
	b := v.blockOf[to]
	regs, st := v.blockState(b)
	first := !v.reached[b]
	changed := first
	for i, g := range regs {
		a := v.get(g)
		if g == r && f != nil {
			a = f(a).norm()
		}
		if first {
			st[i] = a
		} else if v.join(&st[i], a) {
			changed = true
		}
	}
	v.steps += int64(len(regs))
	if changed {
		v.reached[b], v.dirty[b] = true, true
	}
}

// blockState returns the registers that are live at the start of the block b, and
// what each may hold there. No path from the block reads another register before it
// writes it: what that holds is nothing to join.
func (v *marshalVerifier) blockState(b int32) ([]int32, []aval) {
	i, j := v.liveStart[b], v.liveStart[b+1]
	return v.liveRegs[i:j], v.states[i:j]
}

// before joins the state before the instruction at pc into the handlers that an
// exception can go to from there.
//
// An exception does not only come out of an instruction that can raise. The
// callback of a tool or a trace function raises before the instruction
// (monitoringBeforeInstruction) and after it: when the call or the iterator
// that it ran has returned, or when it has jumped, where the exception is
// raised at the target. Signal handlers, asynchronous exceptions and
// cancellation raise before a JUMP_BACKWARD and after a call, a RESUME after its
// YIELD, and throw() and close() at the YIELD before it. So every instruction
// has a path to its handler from the state before it (this one) and from the
// state after it (after), and an instruction that fails with a part of its
// writes done has one more (step).
//
// A PUSH_EXC_INFO that does not run has written its register A all the same
// (monitoringNotRun), so it has only the path from the state after it. And in place
// of an instruction that puts cells away for a comprehension, or back, the vm puts
// them back (bytecode.CellMoves).
func (v *marshalVerifier) before(pc int) {
	v.pc = pc
	op := v.instrs[pc].Op
	if op == bytecode.OpPushExcInfo {
		return
	}
	if !v.cells || !bytecode.MovesCells(op) {
		v.raises()
		return
	}
	// The vm puts cells back first, on this path only.
	v.cellMoves = v.cellMoves[:0]
	steps := bytecode.CellMoves(v.instrs, v.kinds, pc, func(to, from int32) {
		a := v.rd(from, 0, rdCopy|rdNull)
		if v.mode == vmEffects {
			return
		}
		v.cellMoves = append(v.cellMoves, cellMove{to, v.get(to)})
		v.wr(to, a)
	})
	v.steps += int64(steps)
	v.raises()
	for i := len(v.cellMoves) - 1; i >= 0; i-- {
		v.set(v.cellMoves[i].reg, v.cellMoves[i].had)
	}
}

// cellMove is a register that before has written, and its value before.
type cellMove struct {
	reg int32
	had aval
}

// after joins the state after the instruction at pc into its handler, but for
// those that nothing can raise after: an exception before the next instruction, or
// before the one that a jump goes to, is that one's.
func (v *marshalVerifier) after(pc int) {
	if op := v.instrs[pc].Op; op != bytecode.OpDeleteFast && !bytecode.MovesCells(op) {
		v.raises()
	}
}

// raises joins the state of the exceptional edge of the instruction into
// its handler, if it has one: the state, and the exception (and lasti) that
// the loop writes (exception_unwind).
func (v *marshalVerifier) raises() { v.raisesKeeping(0, 0) }

// raisesKeeping is raises for an instruction that may have written any
// object to the registers start..start+count-1 when it fails.
func (v *marshalVerifier) raisesKeeping(start, count int32) {
	if v.mode != vmFlow {
		return
	}
	h := v.handlerOf(v.pc)
	if h == nil {
		return
	}
	b := v.blockOf[h.Target]
	regs, st := v.blockState(b)
	first := !v.reached[b]
	changed := first
	edge := func(i, g int32) {
		a := v.get(g)
		if g >= start && g-start < count {
			v.join(&a, avObj)
		}
		if g == h.Reg {
			a = avOf(mkExc)
		} else if h.Lasti && g == h.Reg+1 {
			a = avOf(mkLasti)
		}
		if first {
			st[i] = a
		} else if v.join(&st[i], a) {
			changed = true
		}
	}
	if h == v.raiseH {
		for _, g := range v.wrote {
			edge(v.raisePos[g], g)
		}
		for g := start; g < start+count; g++ {
			if v.raiseStamp[g] == v.raiseCur {
				edge(v.raisePos[g], g)
			}
		}
		v.steps += int64(len(v.wrote)) + int64(count)
	} else {
		v.raiseH = h
		v.raiseCur++
		for i, g := range regs {
			edge(int32(i), g)
			v.raiseStamp[g], v.raisePos[g] = v.raiseCur, int32(i)
		}
		v.steps += int64(len(regs))
	}
	v.wrote = v.wrote[:0]
	if changed {
		v.reached[b], v.dirty[b] = true, true
	}
}

// raisesUnset is raises for the SEND or YIELD_VALUE at pc, whose register A may
// have no value on the way to the handler (bytecode.UnsetForHandler).
func (v *marshalVerifier) raisesUnset(pc int) {
	r := bytecode.UnsetForHandler(v.instrs, pc)
	if r < 0 || v.mode != vmFlow {
		v.raises()
		return
	}
	a := v.get(r)
	unset := a
	v.join(&unset, avNull)
	v.set(r, unset)
	v.raises()
	v.set(r, a)
}

// used is the value of the register of an awaitable after the SEND that ended
// it: nothing may send to that of an async for again, which has no state of its
// own.
func used(a aval) aval {
	if a.k&mkAnext != 0 {
		a.k = a.k&^mkAnext | mkNull
	}
	return a
}

// tuple checks that a, a value that rd returned of the register r, is a
// tuple of known length that ok accepts, whose items are of the kinds
// items.
func (v *marshalVerifier) tuple(r int32, a aval, items uint16, ok func(int32) bool) {
	if v.mode == vmEffects || a.k == 0 {
		return
	}
	if a.tlen < 0 || a.elems&^items != 0 || !ok(a.tlen) {
		v.fail("register r%d may hold another tuple than the instruction reads", r)
	}
}

// step runs the instruction at pc in the state, joining what follows from
// it into the states of the blocks it goes to, and reports whether it goes
// on to the next instruction. What the exceptions before and after the
// instruction leave is not its concern (before).
func (v *marshalVerifier) step(pc int) (fall bool) {
	in := &v.instrs[pc]
	v.steps++
	obj := avObj
	effects := v.mode == vmEffects
	switch in.Op {
	case bytecode.OpNop:

	case bytecode.OpMove:
		v.wr(in.A, v.rd(in.B, 0, rdNull|rdCopy))

	case bytecode.OpLoadConst:
		v.wr(in.A, v.constKinds(v.consts[in.B]))

	case bytecode.OpAddConst, bytecode.OpSubtractConst, bytecode.OpMultiplyConst, bytecode.OpGetItemConst,
		bytecode.OpLtConst, bytecode.OpLeConst, bytecode.OpEqConst, bytecode.OpNeConst, bytecode.OpGtConst, bytecode.OpGeConst:
		// A constant-operand form reads B, stores the constant in its
		// register as LoadConst does, and writes A; the instruction after
		// it, which bytecode.Validate ties to it, does the rest.
		if k := int(in.C & 0xffff); in.C < 0 || k >= len(v.consts) {
			v.err = fmt.Errorf("bytecode: instruction %d: constant operand out of range", pc)
			break
		}
		v.rd(in.B, 0, 0)
		v.wr(in.C>>16, v.constKinds(v.consts[in.C&0xffff]))
		v.wr(in.A, obj)

	case bytecode.OpLoadInt:
		v.wr(in.A, avOf(mkOther))

	case bytecode.OpLoadCommonConstant:
		// What constKinds gives for the value: None and the empty str have
		// kinds of their own; True, False, -1, the exception types and the
		// built-in functions and types are other objects.
		switch in.B {
		case CONSTANT_NONE:
			v.wr(in.A, avOf(mkNone))
		case CONSTANT_EMPTY_STR:
			v.wr(in.A, avOf(mkStr))
		default:
			v.wr(in.A, avOf(mkOther))
		}

	case bytecode.OpLoadNone:
		v.wr(in.A, avOf(mkNone))

	case bytecode.OpLoadNull:
		v.wr(in.A, avNull)

	case bytecode.OpCheckFast:
		v.rd(in.A, 0, rdNull|rdPeek)
		v.refine(in.A, func(a aval) aval { a.k &^= mkNull; return a })

	case bytecode.OpDeleteFast:
		v.rd(in.A, 0, rdNull|rdPeek)
		v.wr(in.A, avNull)

	case bytecode.OpLoadDeref:
		v.rd(in.B, mkCell, 0)
		v.wr(in.A, obj)

	case bytecode.OpStoreDeref:
		v.rd(in.A, 0, 0)
		v.rd(in.B, mkCell, 0)

	case bytecode.OpDeleteDeref:
		v.rd(in.A, mkCell, 0)

	case bytecode.OpLoadFromDictOrDeref:
		v.rd(in.B, 0, 0)
		v.rd(in.C, mkCell, 0)
		v.wr(in.A, obj)

	case bytecode.OpMakeCell:
		v.rd(in.A, 0, rdNull)
		v.wr(in.A, avOf(mkCell))

	case bytecode.OpLoadName, bytecode.OpLoadGlobal, bytecode.OpLoadLocals, bytecode.OpLoadBuildClass:
		v.wr(in.A, obj)

	case bytecode.OpStoreName, bytecode.OpStoreGlobal, bytecode.OpDeleteAttr:
		v.rd(in.A, 0, 0)

	case bytecode.OpDeleteName, bytecode.OpDeleteGlobal, bytecode.OpSetupAnnotations:

	case bytecode.OpLoadFromDictOrGlobals, bytecode.OpLoadAttr, bytecode.OpGetItem,
		bytecode.OpNegative, bytecode.OpPositive, bytecode.OpInvert,
		bytecode.OpGetIter, bytecode.OpGetYieldFromIter, bytecode.OpGetAIter, bytecode.OpGetANext,
		bytecode.OpGetAwaitable, bytecode.OpImportFrom:
		v.rd(in.B, 0, 0)
		if in.Op == bytecode.OpGetItem {
			v.rd(in.C, 0, 0)
		}
		if in.Op == bytecode.OpGetANext {
			obj = avOf(mkAnext)
		}
		v.wr(in.A, obj)

	case bytecode.OpLoadMethod, bytecode.OpLoadSpecial:
		v.rd(in.B, 0, 0)
		v.wr(in.A, obj)
		v.wr(in.A+1, avObjOrNull)

	case bytecode.OpStoreAttr:
		v.rd(in.A, 0, 0)
		v.rd(in.C, 0, 0)

	case bytecode.OpLoadSuperAttr:
		v.rd(in.B, 0, 0)
		// Without flag 2, for a super() without arguments, the loop looks at
		// the class and the object too, and calls super when one is NULL.
		null := rdNull
		if in.Flags&2 != 0 {
			null = 0
		}
		v.rd(in.B+1, 0, null)
		v.rd(in.B+2, 0, null)
		v.wr(in.A, obj)
		if in.Flags&1 != 0 {
			v.wr(in.A+1, avObjOrNull)
		}

	case bytecode.OpStoreItem, bytecode.OpMapAdd:
		v.rd(in.A, 0, 0)
		v.rd(in.B, 0, 0)
		v.rd(in.C, 0, 0)

	case bytecode.OpBinarySlice:
		v.rd(in.B, 0, 0)
		v.rd(in.C, 0, 0)
		v.rd(in.C+1, 0, 0)
		v.wr(in.A, obj)

	case bytecode.OpStoreSlice:
		v.rd(in.A, 0, 0)
		v.rd(in.B, 0, 0)
		v.rd(in.B+1, 0, 0)
		v.rd(in.C, 0, 0)

	case bytecode.OpDeleteItem, bytecode.OpDictUpdate:
		v.rd(in.A, 0, 0)
		v.rd(in.B, 0, 0)

	case bytecode.OpDictMerge:
		v.rd(in.A, 0, 0)
		v.rd(in.B, 0, 0)
		v.rd(in.C, 0, 0)

	case bytecode.OpNot, bytecode.OpToBool, bytecode.OpGetLen:
		v.rd(in.B, 0, 0)
		v.wr(in.A, avOf(mkOther))

	case bytecode.OpIs, bytecode.OpIsNot:
		v.rd(in.B, 0, rdPeek)
		v.rd(in.C, 0, rdPeek)
		v.wr(in.A, avOf(mkOther))

	case bytecode.OpIn, bytecode.OpNotIn, bytecode.OpCheckExcMatch:
		v.rd(in.B, 0, 0)
		v.rd(in.C, 0, 0)
		v.wr(in.A, avOf(mkOther))

	case bytecode.OpJump:
		v.flowTo(int(in.A), -1, nil)
		return false

	case bytecode.OpJumpBackward:
		v.flowTo(int(in.A), -1, nil)
		return false

	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
		v.rd(in.A, 0, 0)
		v.flowTo(int(in.B), -1, nil)

	case bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		v.rd(in.A, 0, rdPeek)
		none := func(a aval) aval { a.k &= mkNone; return a }
		notNone := func(a aval) aval { a.k &^= mkNone; return a }
		if in.Op == bytecode.OpJumpIfNotNone {
			none, notNone = notNone, none
		}
		v.flowTo(int(in.B), in.A, none)
		v.refine(in.A, notNone)

	case bytecode.OpForIter:
		v.rd(in.B, 0, 0)
		// The exhausted iterator jumps without writing A.
		v.flowTo(int(in.C), -1, nil)
		v.wr(in.A, obj)

	case bytecode.OpEndAsyncFor:
		v.rd(in.A, mkExc, 0)
		// The exception is gone after the loop, which often has none.
		v.wr(in.A, avNull)

	case bytecode.OpCall, bytecode.OpCallKw:
		v.rd(in.B, 0, 0)
		self := v.rd(in.B+1, 0, rdNull)
		v.rdRun(in.B+2, in.C)
		if in.Op == bytecode.OpCallKw {
			// The names of the keyword arguments, no more than the arguments.
			r := in.B + in.C + 2
			v.tuple(r, v.rd(r, mkTuple, 0), mkStr, func(n int32) bool { return n <= in.C })
		}
		// _MAYBE_EXPAND_METHOD: a bound method becomes its function and self.
		v.join(&self, obj)
		v.wr(in.B, obj)
		v.wr(in.B+1, self)
		v.raises()
		v.wr(in.A, obj)

	case bytecode.OpCallEx:
		v.rd(in.B, 0, 0)
		// The CALL event makes a tuple of the arguments
		// (monitoringMakeCallArgsTuple).
		callargs := v.rd(in.B+2, 0, 0)
		v.join(&callargs, avOf(mkTuple))
		v.wr(in.B+2, callargs)
		v.rd(in.B+3, mkDict, rdNull)
		v.raises()
		v.wr(in.A, obj)

	case bytecode.OpMakeFunction:
		nfree := 0
		if !effects {
			code := v.consts[in.B]
			if !PyCode_Check(code) {
				v.fail("constant %d is not a code object", in.B)
				return false
			}
			nfree = int(asCode(code).coNfreevars)
			if (in.Flags&0x08 != 0) != (nfree > 0) {
				v.fail("the closure does not match the %d free variables of the code", nfree)
			}
		}
		// The defaults and the keyword defaults may be any object: see
		// the comment of marshalVerifier.
		r := in.C
		if in.Flags&0x01 != 0 { // defaults
			v.rd(r, 0, 0)
			r++
		}
		if in.Flags&0x02 != 0 { // keyword defaults
			v.rd(r, 0, 0)
			r++
		}
		if in.Flags&0x04 != 0 { // annotations: a dict, or a tuple of pairs (func_get_annotation_dict)
			a := v.rd(r, mkDict|mkTuple, 0)
			if a.k&mkTuple != 0 {
				v.tuple(r, a, mkObj, func(n int32) bool { return n%2 == 0 })
			}
			r++
		}
		if in.Flags&0x08 != 0 { // closure
			v.tuple(r, v.rd(r, mkTuple, 0), mkCell, func(n int32) bool { return int(n) == nfree })
			r++
		}
		if in.Flags&0x10 != 0 { // __annotate__
			v.rd(r, 0, 0)
		}
		v.wr(in.A, avOf(mkFunc))

	case bytecode.OpIntrinsic1:
		res := obj
		switch in.C {
		case INTRINSIC_STOPITERATION_ERROR:
			v.rd(in.B, mkExc, 0)
			res = avOf(mkExc)
		case INTRINSIC_LIST_TO_TUPLE:
			v.rd(in.B, mkList, rdList)
			res = avOf(mkTuple)
		case INTRINSIC_TYPEVAR, INTRINSIC_PARAMSPEC, INTRINSIC_TYPEVARTUPLE:
			v.rd(in.B, mkStr, 0)
		case INTRINSIC_SUBSCRIPT_GENERIC:
			// Any object: see the comment of marshalVerifier.
			v.rd(in.B, 0, 0)
		case INTRINSIC_TYPEALIAS:
			// The name, the type parameters (None or a tuple) and the
			// function that computes the value (_Py_make_typealias).
			a := v.rd(in.B, mkTuple, 0)
			if !effects && a.k != 0 && (a.tlen != 3 || a.pos[0]&^mkStr != 0 || a.pos[1]&^(mkNone|mkTuple) != 0 || a.pos[2]&^mkFunc != 0) {
				v.fail("register r%d may hold another tuple than the instruction reads", in.B)
			}
		default:
			v.rd(in.B, 0, 0)
		}
		v.wr(in.A, res)

	case bytecode.OpIntrinsic2:
		res := obj
		switch in.C {
		case INTRINSIC_PREP_RERAISE_STAR:
			// The exception and the list of the exceptions (or None) that
			// the except* clauses raised (_PyExc_PrepReraiseStar).
			v.rd(in.B, mkExc, 0)
			l := v.rd(in.B+1, mkList, rdList)
			if v.mode == vmFinal && l.k != 0 {
				site := int32(-1)
				if l.k == mkList {
					site = l.site
				}
				v.preps = append(v.preps, int32(pc), site)
			}
			res = avOf(mkExc | mkNone)
		case INTRINSIC_TYPEVAR_WITH_BOUND, INTRINSIC_TYPEVAR_WITH_CONSTRAINTS:
			v.rd(in.B, mkStr, 0)
			v.rd(in.B+1, 0, 0)
		case INTRINSIC_SET_FUNCTION_TYPE_PARAMS:
			v.rd(in.B, mkFunc, 0)
			v.rd(in.B+1, 0, 0)
			res = avOf(mkFunc)
		default:
			v.rd(in.B, 0, 0)
			v.rd(in.B+1, 0, 0)
		}
		v.wr(in.A, res)

	case bytecode.OpBuildTuple:
		t := aval{k: mkTuple, tlen: in.C}
		for i := int32(0); i < in.C; i++ {
			ik := v.rd(in.B+i, 0, 0).k
			t.elems |= ik
			if i < int32(len(t.pos)) {
				t.pos[i] = ik
			}
		}
		v.wr(in.A, t)

	case bytecode.OpBuildList:
		k := v.rdRun(in.B, in.C)
		if v.mode == vmFinal {
			v.addSiteElems(int32(pc), k)
		}
		v.wr(in.A, aval{k: mkList, site: int32(pc)})

	case bytecode.OpBuildSet:
		v.rdRun(in.B, in.C)
		v.wr(in.A, avOf(mkOther))

	case bytecode.OpBuildMap:
		v.rdRun(in.B, 2*in.C)
		v.wr(in.A, avOf(mkDict))

	case bytecode.OpBuildString:
		v.rdRun(in.B, in.C)
		v.wr(in.A, avOf(mkStr))

	case bytecode.OpBuildSlice:
		v.rdRun(in.B, in.C)
		v.wr(in.A, avOf(mkOther))

	case bytecode.OpBuildInterpolation:
		v.rd(in.B, 0, 0)
		v.rd(in.B+1, mkStr, 0)
		if in.Flags&1 != 0 {
			v.rd(in.B+2, mkStr, 0)
		}
		v.wr(in.A, avOf(mkInterp))

	case bytecode.OpBuildTemplate:
		// The strs and the interpolations between them (_PyTemplate_Build).
		s := v.rd(in.B, mkTuple, 0)
		v.tuple(in.B, s, mkStr, func(n int32) bool { return n >= 1 })
		v.tuple(in.C, v.rd(in.C, mkTuple, 0), mkInterp, func(n int32) bool { return n == s.tlen-1 })
		v.wr(in.A, avOf(mkOther))

	case bytecode.OpListAppend, bytecode.OpListExtend:
		need := uint16(0)
		if in.Op == bytecode.OpListExtend {
			need = mkList
		}
		l := v.rd(in.A, need, rdList)
		item := v.rd(in.B, 0, 0)
		if v.mode == vmFinal && l.k&mkList != 0 && l.site >= 0 {
			if in.Op == bytecode.OpListExtend {
				item = avObj
			}
			v.addSiteElems(l.site, item.k)
		}

	case bytecode.OpSetAdd, bytecode.OpSetUpdate:
		v.rd(in.A, 0, 0)
		v.rd(in.B, 0, 0)

	case bytecode.OpConvertValue, bytecode.OpFormatSimple, bytecode.OpFormatWithSpec:
		v.rd(in.B, 0, 0)
		if in.Op == bytecode.OpFormatWithSpec {
			v.rd(in.C, 0, 0)
		}
		v.wr(in.A, avOf(mkStr))

	case bytecode.OpUnpackSequence, bytecode.OpUnpackEx:
		v.rd(in.B, 0, 0)
		n := in.C
		if in.Op == bytecode.OpUnpackEx {
			n = in.C&0xff + 1 + in.C>>8
		}
		// A failing unpacking keeps the items it stored.
		v.raisesKeeping(in.A, n)
		for i := int32(0); i < n; i++ {
			v.wr(in.A+i, obj)
		}

	case bytecode.OpReturn:
		v.rd(in.A, 0, 0)
		return false

	case bytecode.OpYield:
		v.rd(in.B, 0, 0)
		if in.Flags&1 != 0 {
			// The subiterator, which _PyGen_yf reads.
			v.rd(in.C, 0, rdAnext)
		}
		// throw() and close() raise at the OpYield.
		v.raisesUnset(pc)
		if bytecode.YieldsWrapped(v.instrs, pc) {
			v.wr(in.B, avObjOrNull)
		}
		// The value sent in on resumption.
		v.wr(in.A, obj)

	case bytecode.OpSend:
		v.rd(in.A, 0, 0)
		v.rd(in.B, 0, rdAnext)
		if v.mode == vmFlow {
			a := v.get(in.B)
			v.set(in.B, used(a))
			v.raisesUnset(pc)
			v.set(in.B, a)
		}
		v.wr(in.A, obj)
		v.flowTo(int(in.C), in.B, used)

	case bytecode.OpCleanupThrow:
		v.rd(in.B, mkExc, 0)
		v.wr(in.A, obj)

	case bytecode.OpRaise:
		if in.A >= 0 {
			v.rd(in.A, 0, 0)
		}
		if in.B >= 0 {
			v.rd(in.B, 0, 0)
		}
		return false

	case bytecode.OpReraise:
		v.rd(in.A, mkExc, 0)
		if in.B >= 0 {
			v.rd(in.B, mkLasti, 0)
		}
		return false

	case bytecode.OpPushExcInfo:
		v.rd(in.B, mkExc, 0)
		v.wr(in.A, avOf(mkExc|mkNone))

	case bytecode.OpPopExcept:
		v.rd(in.A, mkExc|mkNone, 0)

	case bytecode.OpCheckEgMatch:
		// The rest is the exception when nothing matches.
		v.rd(in.B, mkExc|mkNone, 0)
		v.rd(in.C, 0, 0)
		v.wr(in.A, avOf(mkExc|mkNone))
		v.wr(in.A+1, avOf(mkExc|mkNone))

	case bytecode.OpWithExceptStart:
		v.rd(in.B, 0, 0)
		v.rd(in.B+1, 0, rdNull)
		v.rd(in.C, mkExc, 0)
		v.wr(in.A, obj)

	case bytecode.OpImportName:
		v.rd(in.C, 0, 0)
		v.rd(in.C+1, 0, 0)
		v.wr(in.A, obj)

	case bytecode.OpMatchClass:
		v.rd(in.B, 0, 0)
		v.rd(in.B+1, 0, 0)
		// The names of the keyword patterns.
		v.tuple(in.B+2, v.rd(in.B+2, mkTuple, 0), mkStr, func(int32) bool { return true })
		v.wr(in.A, avOf(mkTuple|mkNone))

	case bytecode.OpMatchMapping, bytecode.OpMatchSequence:
		v.rd(in.B, 0, rdPeek)
		v.wr(in.A, avOf(mkOther))

	case bytecode.OpMatchKeys:
		v.rd(in.B, 0, 0)
		v.rd(in.C, mkTuple, 0)
		v.wr(in.A, avOf(mkTuple|mkNone))

	default:
		if in.Op >= bytecode.OpAdd && in.Op <= bytecode.OpGe {
			// The binary operations and the rich comparisons.
			v.rd(in.B, 0, 0)
			v.rd(in.C, 0, 0)
			v.wr(in.A, obj)
			break
		}
		v.err = fmt.Errorf("bytecode: instruction %d: operation %s unknown to marshal", pc, in.Op)
		return false
	}
	return true
}

// isCellReg reports whether the register r is a register of the
// localsplus that holds a cell at the start.
func (v *marshalVerifier) isCellReg(r int32) bool {
	return r >= 0 && int(r) < v.nlocalsplus && v.kinds[r]&(CO_FAST_CELL|CO_FAST_FREE) != 0
}

// checkLocalsplus checks the kinds of the localsplus: CPython's compiler
// makes locals (CO_FAST_LOCAL with the CO_FAST_ARG_* of an argument,
// CO_FAST_HIDDEN and CO_FAST_CELL), cells (CO_FAST_CELL) and free
// variables (CO_FAST_FREE), the arguments first and the free variables
// last, which is where the interpreter binds the arguments and puts the
// cells of the closure.
func (v *marshalVerifier) checkLocalsplus() error {
	nfree := 0
	for i, k := range v.kinds {
		switch {
		case k&CO_FAST_LOCAL != 0 && k&^(CO_FAST_LOCAL|CO_FAST_ARG|CO_FAST_HIDDEN|CO_FAST_CELL) == 0:
		case k == CO_FAST_CELL:
		case k == CO_FAST_FREE:
			nfree++
			continue
		default:
			return fmt.Errorf("code: localsplus %d has the kind 0x%02x", i, k)
		}
		if nfree > 0 {
			return fmt.Errorf("code: localsplus %d follows a free variable", i)
		}
		if i < v.nargs && k&CO_FAST_LOCAL == 0 {
			return fmt.Errorf("code: argument %d is not a local", i)
		}
	}
	if v.nargs > len(v.kinds)-nfree {
		return fmt.Errorf("code: %d arguments in %d localsplus", v.nargs, len(v.kinds))
	}
	return nil
}

// codeYields reports whether the code makes a generator, coroutine or
// asynchronous generator, whose frame OpYield needs.
func (v *marshalVerifier) codeYields() bool {
	return v.flags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0
}

// precheck checks the structure of the code, as bytecode.Validate does
// before its definite assignment pass (operand kinds and ranges, runs of
// registers, jump targets, the exception table), and what the loop reads
// without checking: the flags and the immediate operands, the registers
// an instruction implies, the registers that name variables in error
// messages; and how many registers the instructions read and cells they
// move, which bounds the work of the verification.
func (v *marshalVerifier) precheck() error {
	n := len(v.instrs)
	if n == 0 {
		return fmt.Errorf("code: no instructions")
	}
	nregs := int64(v.nregs)
	reg := func(r int64) bool { return r >= 0 && r < nregs }
	run := func(start, count int64) bool { return count >= 0 && start >= 0 && start+count <= nregs }
	local := func(r int64) bool { return r >= 0 && r < int64(v.nlocalsplus) }
	for pc, in := range v.instrs {
		if _, specific := bytecode.ConstFormBase(in.Op); specific || in.Op.IsRuntimeForm() {
			return fmt.Errorf("bytecode: instruction %d (%s): specific operation in generic marshal data", pc, in.Op)
		}
		if int(in.Op) >= bytecode.OpCount {
			return fmt.Errorf("bytecode: instruction %d: unknown operation %d", pc, in.Op)
		}
		a, b, c := int64(in.A), int64(in.B), int64(in.C)
		for i, k := range bytecode.OperandKinds[in.Op] {
			x := []int64{a, b, c}[i]
			ok := true
			switch k {
			case bytecode.OperandReg:
				ok = reg(x)
			case bytecode.OperandRegOpt:
				ok = x == -1 || reg(x)
			case bytecode.OperandConst:
				ok = x >= 0 && x < int64(len(v.consts))
			case bytecode.OperandName:
				ok = x >= 0 && x < int64(v.nnames)
			case bytecode.OperandJump:
				ok = x >= 0 && x < int64(n)
			}
			if !ok {
				return fmt.Errorf("bytecode: instruction %d (%s): operand %c %d out of range", pc, in.Op, "ABC"[i], x)
			}
		}
		maxFlags := uint8(0)
		ok := true
		count := int64(3)
		switch in.Op {
		case bytecode.OpMove:
			// orochi: the compiler marks the moves of inlined
			// comprehensions with the flag 1, which the loop does not act
			// on. Flag 2 is the loader's move-chain specialization, which
			// generic marshal data must not contain.
			maxFlags = 1
		case bytecode.OpNop:
			if pc == bytecode.FirstTraceable(v.instrs, true)-1 {
				maxFlags, ok = bytecode.InstrFlagReturnGenerator, in.Flags == bytecode.InstrFlagReturnGenerator
			}
		case bytecode.OpEndAsyncFor:
			maxFlags = bytecode.InstrFlagNotTaken
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			maxFlags = bytecode.InstrFlagJumpAfterTaken | bytecode.InstrFlagJumpAfterNotTaken
			ok = in.Flags&1 == 0
		case bytecode.OpEq, bytecode.OpNe, bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe,
			bytecode.OpIs, bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn:
			maxFlags = bytecode.InstrFlagJumpAfter
			ok = in.Flags&^bytecode.InstrFlagJumpAfter == 0
		case bytecode.OpLoadCommonConstant:
			ok = b >= 0 && b < int64(v.ncommon)
		case bytecode.OpCheckFast, bytecode.OpDeleteFast, bytecode.OpDeleteDeref:
			// The error messages name the variable.
			ok = local(a)
		case bytecode.OpLoadDeref:
			ok = local(b)
		case bytecode.OpLoadFromDictOrDeref:
			ok = local(c)
		case bytecode.OpLoadMethod:
			ok = reg(a + 1)
		case bytecode.OpCheckEgMatch:
			ok = reg(a + 1)
		case bytecode.OpLoadSpecial:
			ok = reg(a+1) && c >= 0 && c < int64(len(_Py_SpecialMethods))
		case bytecode.OpLoadSuperAttr:
			maxFlags = 3
			ok = (in.Flags&1 == 0 || reg(a+1)) && run(b, 3)
		case bytecode.OpGetAwaitable:
			ok = c >= 0 && c <= 2
		case bytecode.OpCall, bytecode.OpCallKw:
			count = c + 3
			ok = c >= 0 && run(b, c+2) && (in.Op != bytecode.OpCallKw || reg(b+c+2))
		case bytecode.OpCallEx:
			ok = run(b, 4)
		case bytecode.OpMakeFunction:
			maxFlags = 0x1f
			nf := int64(bits.OnesCount8(in.Flags))
			ok = nf == 0 || run(c, nf)
		case bytecode.OpIntrinsic1:
			ok = c >= 0 && c <= MAX_INTRINSIC_1
			if c == bytecode.IntrinsicAsyncGenWrap {
				// evalFast runs it and the YIELD_VALUE after it as one, and
				// writes no register but that of the SEND outside.
				ok = pc+1 < n && v.instrs[pc+1].Op == bytecode.OpYield && v.instrs[pc+1].Flags == 0 && v.instrs[pc+1].B == in.A
			}
		case bytecode.OpSend:
			// evalFast goes up and down a chain of generators without a write
			// of A in those on the way (bytecode.UnsetForHandler). So B is
			// another register, and a YIELD_VALUE that passes the value on
			// writes the sent one to the same, and has it in no other place.
			ok = a != b
			if pc+1 < n {
				if next := v.instrs[pc+1]; next.Op == bytecode.OpYield && next.B == in.A {
					ok = ok && next.A == in.A && next.C != in.A
				}
			}
		case bytecode.OpIntrinsic2:
			ok = c >= 0 && c <= MAX_INTRINSIC_2 && reg(b+1)
		case bytecode.OpBuildTuple, bytecode.OpBuildList, bytecode.OpBuildSet, bytecode.OpBuildString:
			count = c + 1
			ok = run(b, c)
		case bytecode.OpBuildMap:
			count = 2*c + 1
			ok = run(b, 2*c)
		case bytecode.OpBuildSlice:
			ok = (c == 2 || c == 3) && run(b, c)
		case bytecode.OpBuildInterpolation:
			maxFlags = 0x0f
			ok = run(b, 2+int64(in.Flags&1))
		case bytecode.OpConvertValue:
			ok = c >= 1 && c <= 3
		case bytecode.OpUnpackSequence:
			count = c + 2
			ok = run(a, c)
		case bytecode.OpUnpackEx:
			count = c&0xff + 1 + c>>8 + 2
			ok = c >= 0 && run(a, c&0xff+1+c>>8)
		case bytecode.OpYield:
			maxFlags = 1
			ok = v.codeYields() && (in.Flags&1 == 0 || c >= 0)
		case bytecode.OpWithExceptStart:
			ok = reg(b + 1)
		case bytecode.OpBinarySlice:
			ok = reg(c + 1)
		case bytecode.OpStoreSlice:
			count = 4
			ok = reg(b + 1)
		case bytecode.OpImportName:
			maxFlags = 2
			ok = reg(c+1) && in.Flags <= 2
		case bytecode.OpMatchClass:
			// The interpreter makes a tuple of C attributes, which
			// registers of this frame take then.
			ok = c >= 0 && c <= nregs && run(b, 3)
		}
		if in.Flags > maxFlags {
			return fmt.Errorf("bytecode: instruction %d (%s): flags 0x%02x", pc, in.Op, in.Flags)
		}
		if !ok {
			return fmt.Errorf("bytecode: instruction %d (%s): bad operands %d, %d, %d", pc, in.Op, in.A, in.B, in.C)
		}
		if v.reads += count; v.reads > marshal_MAX_READS {
			return fmt.Errorf("code: too many registers read")
		}
	}
	end := int32(0)
	for i, h := range v.handlers {
		if h.Start < end || h.End <= h.Start || int(h.End) > n || h.Target < 0 || int(h.Target) >= n ||
			!reg(int64(h.Reg)) || h.Lasti && !reg(int64(h.Reg)+1) {
			return fmt.Errorf("bytecode: exception table entry %d is invalid", i)
		}
		// The exception and lasti that the loop writes.
		for _, r := range []int32{h.Reg, h.Reg + 1} {
			if r == h.Reg+1 && !h.Lasti {
				break
			}
			if int(r) < v.nlocalsplus && v.kinds[r] == CO_FAST_FREE {
				return fmt.Errorf("bytecode: exception table entry %d stores the exception in a cell", i)
			}
		}
		end = h.End
	}
	v.hidx = marshalResize(v.hidx, n)
	for pc := range v.hidx {
		v.hidx[pc] = -1
	}
	for i, h := range v.handlers {
		for pc := h.Start; pc < h.End; pc++ {
			v.hidx[pc] = int32(i)
		}
	}
	if v.cells = bytecode.HasCellVars(v.kinds); v.cells {
		// What bytecode.CellMoves looks at: in the compiler's code, the square of
		// the number of variables that a comprehension borrows.
		for pc := range v.instrs {
			v.cellSteps += int64(bytecode.CellMoves(v.instrs, v.kinds, pc, func(_, _ int32) {}))
			if v.cellSteps > marshal_MAX_CELL_MOVES {
				return fmt.Errorf("code: %d instructions that move too many cells", n)
			}
		}
	}
	return nil
}

// checkLoops checks that every loop of the code passes an OpJumpBackward
// or an OpYield. orochi: inside a frame only OpJumpBackward checks the
// eval breaker (signals, asynchronous exceptions, pending calls, another
// thread's request for the GIL), as CPython's JUMP_BACKWARD does, and an
// OpYield leaves the frame. The compiler makes every loop jump back with
// an OpJumpBackward, but the loop of yield from and await, whose
// JUMP_BACKWARD_NO_INTERRUPT (an OpJump) follows its OpYield. So no
// marshal data can make a loop that holds the GIL for ever. The graph is
// that of the instructions that a frame can reach from its start, with
// the edges of the jumps, of the instructions that go on to the next one,
// and of the exception table; without the OpJumpBackward and OpYield
// instructions, it must have no cycle.
func (v *marshalVerifier) checkLoops() error {
	n := len(v.instrs)
	// succ returns the instructions that the instruction at pc can go to.
	succ := func(pc int) (out [3]int, k int) {
		in := &v.instrs[pc]
		switch in.Op {
		case bytecode.OpJump, bytecode.OpJumpBackward:
			out[k], k = int(in.A), k+1
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			out[k], out[k+1], k = int(in.B), pc+1, k+2
		case bytecode.OpForIter, bytecode.OpSend:
			out[k], out[k+1], k = int(in.C), pc+1, k+2
		case bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise:
		default:
			out[k], k = pc+1, k+1
		}
		if h := v.handlerOf(pc); h != nil {
			out[k], k = int(h.Target), k+1
		}
		// Running off the end is the verifier's error.
		j := 0
		for _, to := range out[:k] {
			if to < n {
				out[j], j = to, j+1
			}
		}
		return out, j
	}
	cut := func(pc int) bool {
		op := v.instrs[pc].Op
		return op == bytecode.OpJumpBackward || op == bytecode.OpYield
	}
	// The instructions that a frame can reach: from the start, and through
	// the instructions cut out of the graph (a generator goes on after its
	// OpYield).
	const (
		unseen = iota
		reached
		open
		done
	)
	// The successors of each instruction, found once:
	// succs[3*pc : 3*pc+nsucc[pc]].
	succs := marshalResize(v.loopSuccs, 3*n)
	nsucc := marshalResize(v.loopNSucc, n)
	v.loopSuccs, v.loopNSucc = succs, nsucc
	for pc := range n {
		out, k := succ(pc)
		for i, to := range out[:k] {
			succs[3*pc+i] = int32(to)
		}
		nsucc[pc] = uint8(k)
	}
	state := marshalZeroed(v.loopState, n)
	v.loopState = state
	work := append(v.loopWork[:0], 0)
	stack := v.loopStack[:0]
	defer func() { v.loopWork, v.loopStack = work[:0], stack[:0] }()
	state[0] = reached
	for len(work) > 0 {
		pc := int(work[len(work)-1])
		work = work[:len(work)-1]
		for _, to := range succs[3*pc : 3*pc+int(nsucc[pc])] {
			if state[to] == unseen {
				state[to] = reached
				work = append(work, to)
			}
		}
	}
	// A depth-first search of the graph without the instructions cut out
	// finds a cycle as an edge to an instruction that it has not left. Its
	// stack is as deep as the code is long, so an entry (marshalLoopVisit) is
	// small.
	for root := range v.instrs {
		if state[root] != reached || cut(root) {
			continue
		}
		state[root] = open
		stack = append(stack[:0], marshalLoopVisit{pc: int32(root)})
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if f.next == nsucc[f.pc] {
				state[f.pc] = done
				stack = stack[:len(stack)-1]
				continue
			}
			to := int(succs[3*int(f.pc)+int(f.next)])
			f.next++
			if cut(to) {
				continue
			}
			switch state[to] {
			case open:
				return fmt.Errorf("bytecode: instruction %d (%s): goes back to %d, in a loop without JumpBackward or Yield", f.pc, v.instrs[f.pc].Op, to)
			case reached:
				state[to] = open
				stack = append(stack, marshalLoopVisit{pc: int32(to)})
			}
		}
	}
	return nil
}

// handlerOf returns the entry of the exception table of the instruction
// at pc, or nil (get_exception_handler).
func (v *marshalVerifier) handlerOf(pc int) *bytecode.Handler {
	if i := v.hidx[pc]; i >= 0 {
		return &v.handlers[i]
	}
	return nil
}

// verify runs the verification.
func (v *marshalVerifier) verify() error {
	n := len(v.instrs)
	// The blocks: an instruction starts one when something jumps to it,
	// when it is the target of a handler, when the instruction before
	// it jumps or ends, or where a handler's range starts or ends.
	leader := marshalZeroed(v.leader, n+1)
	v.leader = leader
	leader[0] = true
	hasPrep, nyields := false, 0
	for pc, in := range v.instrs {
		switch in.Op {
		case bytecode.OpYield:
			if v.hidx[pc] >= 0 {
				nyields++
			}
		case bytecode.OpIntrinsic2:
			hasPrep = hasPrep || in.C == INTRINSIC_PREP_RERAISE_STAR
		case bytecode.OpJump, bytecode.OpJumpBackward:
			leader[in.A] = true
			leader[pc+1] = true
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			leader[in.B] = true
			leader[pc+1] = true
		case bytecode.OpForIter, bytecode.OpSend:
			leader[in.C] = true
			leader[pc+1] = true
		case bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise:
			leader[pc+1] = true
		}
	}
	for _, h := range v.handlers {
		// liveness is exact only when all of a block has the same handler: what a
		// block writes before a handler's range is not live before it.
		leader[h.Target], leader[h.Start], leader[h.End] = true, true, true
	}
	for _, pc := range v.targets {
		leader[pc] = true
	}
	v.blockOf = marshalResize(v.blockOf, n)
	for pc := 0; pc < n; pc++ {
		if leader[pc] {
			v.starts = append(v.starts, int32(pc))
		}
		v.blockOf[pc] = int32(len(v.starts) - 1)
	}
	nblocks := len(v.starts)
	// What bytecode.Validate keeps for its blocks, and joins for each of them and
	// for each YIELD_VALUE that a handler protects (bytecode.UnsetForHandler).
	if int64(nblocks+nyields)*int64(v.nregs+1) > marshal_MAX_CODE_BITS {
		return fmt.Errorf("code: %d blocks of %d registers", nblocks, v.nregs)
	}

	v.work = marshalResize(v.work, v.nregs)
	v.stamp = marshalZeroed(v.stamp, v.nregs)
	v.read = marshalZeroed(v.read, v.nregs)
	v.raiseStamp = marshalZeroed(v.raiseStamp, v.nregs)
	v.raisePos = marshalResize(v.raisePos, v.nregs)

	// The registers of the blocks' states: those that a block reads before
	// it writes them. A block reads the others only after it writes them.
	v.mode = vmEffects
	for b := range v.starts {
		v.runBlock(b)
	}
	for r, read := range v.read {
		if read {
			v.gRegs = append(v.gRegs, int32(r))
		}
	}
	if int64(nblocks)*int64(len(v.gRegs)) > marshal_MAX_LIVE_BITS {
		return fmt.Errorf("code: %d blocks of %d registers", nblocks, len(v.gRegs))
	}
	if err := v.liveness(); err != nil {
		return err
	}
	maxLive, err := v.layOut()
	if err != nil {
		return err
	}

	// The states of the blocks, from the state of a new frame.
	v.mode = vmFlow
	v.reached = marshalZeroed(v.reached, nblocks)
	v.dirty = marshalZeroed(v.dirty, nblocks)
	regs, entry := v.blockState(0)
	for i, r := range regs {
		switch {
		case v.isCellReg(r):
			entry[i] = avOf(mkCell)
		case int(r) < v.nargs:
			entry[i] = avObj
		default:
			entry[i] = avNull
		}
	}
	v.reached[0], v.dirty[0] = true, true
	if v.from != nil {
		b := v.blockOf[v.fromPC]
		regs, st := v.blockState(b)
		for i, r := range regs {
			if a := v.valueAval(v.from[r]); v.reached[b] {
				v.join(&st[i], a)
			} else {
				st[i] = a
			}
		}
		v.reached[b], v.dirty[b] = true, true
	}
	// The work of a pass over the blocks, and the passes that may take. An
	// instruction joins the state into that of its handler three times: before
	// it, when it fails and after it.
	v.nraise = 3 * v.nhandled()
	pass := 3*int64(n) + v.cellSteps + v.reads + (2*int64(nblocks)+v.nraise+1)*int64(maxLive)
	v.limit = v.steps + min(marshal_MAX_PASSES*pass+1<<20, marshal_MAX_STEPS)
	for changed := true; changed; {
		changed = false
		for b := 0; b < nblocks; b++ {
			if !v.dirty[b] {
				continue
			}
			v.dirty[b], changed = false, true
			v.runBlock(b)
			if v.err != nil {
				return v.err
			}
			if v.steps > v.limit {
				return fmt.Errorf("code: too complex to verify")
			}
		}
	}

	// The lists of INTRINSIC_PREP_RERAISE_STAR. The last run of each block
	// above checked the instructions in its final state, so vmFinal only
	// follows the lists, which code without the intrinsic does not need.
	if !hasPrep {
		return v.err
	}
	v.mode = vmFinal
	for b := 0; b < nblocks; b++ {
		if v.reached[b] {
			v.runBlock(b)
		}
	}
	for i := 0; i < len(v.preps); i += 2 {
		pc, site := v.preps[i], v.preps[i+1]
		if site < 0 || v.siteEscaped[site] || v.siteElems[site]&^(mkExc|mkNone) != 0 {
			v.pc = int(pc)
			v.fail("register r%d may hold another list than one of exceptions", v.instrs[pc].B+1)
			return v.err
		}
	}
	return v.err
}

// liveness computes the registers of the blocks' states that are live at
// the entry of each block: those that a path from the block's start reads
// before it writes them. The edge into a handler writes the handler's entry
// registers, and the registers live at a handler are live at the start of
// every block that has an instruction it protects, but for the one that a
// PUSH_EXC_INFO at the start of the block writes, whether it runs or not
// (before). A register that is not
// live at a block's entry is not joined there (flowTo, raisesKeeping): the
// register compactor gives one register to temporaries whose lives do not
// overlap, and the stale value of one path, such as the list of an except*
// clause, would otherwise meet another value where neither is read again,
// and the list would escape.
func (v *marshalVerifier) liveness() error {
	nblocks := len(v.starts)
	g := len(v.gRegs)
	words := (g + 63) / 64
	v.gIndex = marshalResize(v.gIndex, v.nregs)
	for i := range v.gIndex {
		v.gIndex[i] = -1
	}
	for i, r := range v.gRegs {
		v.gIndex[r] = int32(i)
	}
	if n := nblocks * words; marshalRefused(v.live, n) || marshalRefused(v.useBits, n) || marshalRefused(v.defBits, n) {
		return errCodeMemory
	}
	v.live = marshalZeroed(v.live, nblocks*words)
	if words == 0 {
		return nil
	}
	v.effStart = append(v.effStart, int32(len(v.effUse)), int32(len(v.effDef)), int32(len(v.effSucc)))
	bit := func(set []uint64, r int32) {
		if i := v.gIndex[r]; i >= 0 {
			set[i/64] |= 1 << (uint(i) % 64)
		}
	}
	v.useBits = marshalZeroed(v.useBits, nblocks*words)
	v.defBits = marshalZeroed(v.defBits, nblocks*words)
	use, def := v.useBits, v.defBits
	for b := 0; b < nblocks; b++ {
		u, d := use[b*words:(b+1)*words], def[b*words:(b+1)*words]
		for _, r := range v.effUse[v.effStart[3*b]:v.effStart[3*b+3]] {
			bit(u, r)
		}
		for _, r := range v.effDef[v.effStart[3*b+1]:v.effStart[3*b+4]] {
			bit(d, r)
		}
	}
	next := make([]uint64, words)
	entry := make([]uint64, words)
	// A pass costs about the words of the blocks' sets and of their
	// successors' and handlers'; the passes are bounded as the flow's are.
	pass := int64(len(v.instrs)) + int64(nblocks+len(v.effSucc)+int(v.nhandled()))*int64(words+2)
	limit := v.steps + min(marshal_MAX_PASSES*pass+1<<20, marshal_MAX_STEPS)
	for changed := true; changed; {
		if v.steps > limit {
			return fmt.Errorf("code: too complex to verify")
		}
		changed = false
		for b := nblocks - 1; b >= 0; b-- {
			clear(next)
			for _, s := range v.effSucc[v.effStart[3*b+2]:v.effStart[3*b+5]] {
				for w, x := range v.live[int(s)*words : int(s+1)*words] {
					next[w] |= x
				}
			}
			u, d := use[b*words:(b+1)*words], def[b*words:(b+1)*words]
			for w := range next {
				next[w] = u[w] | next[w]&^d[w]
			}
			end := len(v.instrs)
			if b+1 < nblocks {
				end = int(v.starts[b+1])
			}
			if in := &v.instrs[end-1]; in.Op == bytecode.OpForIter && v.gIndex[in.A] >= 0 && v.liveAt(v.blockOf[in.C], int(v.gIndex[in.A])) {
				// The exhausted iterator writes no item: the register has
				// what it had before.
				bit(next, in.A)
			}
			saved := int32(-1)
			if in := &v.instrs[v.starts[b]]; in.Op == bytecode.OpPushExcInfo {
				saved = in.A
			}
			var last *bytecode.Handler
			for pc := int(v.starts[b]); pc < end; pc++ {
				h := v.handlerOf(pc)
				v.steps++
				if h == nil || h == last {
					continue
				}
				last = h
				v.steps += int64(words)
				clear(entry)
				bit(entry, h.Reg)
				if h.Lasti {
					bit(entry, h.Reg+1)
				}
				if saved >= 0 {
					bit(entry, saved)
				}
				hb := int(v.blockOf[h.Target])
				for w, x := range v.live[hb*words : (hb+1)*words] {
					next[w] |= x &^ entry[w]
				}
			}
			v.steps += int64(words+1) * int64(2+len(v.effSucc[v.effStart[3*b+2]:v.effStart[3*b+5]]))
			cur := v.live[b*words : (b+1)*words]
			for w, x := range next {
				if x != cur[w] {
					copy(cur, next)
					changed = true
					break
				}
			}
		}
	}
	return nil
}

// layOut makes room for the states of the blocks, of what liveness has found, and
// returns the most registers of one.
func (v *marshalVerifier) layOut() (int, error) {
	nblocks, words := len(v.starts), (len(v.gRegs)+63)/64
	total := 0
	for _, x := range v.live {
		total += bits.OnesCount64(x)
	}
	if total > marshal_MAX_STATES {
		return 0, fmt.Errorf("code: %d blocks with %d live registers", nblocks, total)
	}
	if marshalRefused(v.liveRegs, total) || marshalRefused(v.states, total) {
		return 0, errCodeMemory
	}
	v.liveRegs = marshalResize(v.liveRegs, total)
	v.states = marshalResize(v.states, total)
	v.liveStart = marshalResize(v.liveStart, nblocks+1)
	n, most := 0, 0
	for b := range nblocks {
		start := n
		v.liveStart[b] = int32(n)
		for w, x := range v.live[b*words : (b+1)*words] {
			for ; x != 0; x &= x - 1 {
				v.liveRegs[n] = v.gRegs[w*64+bits.TrailingZeros64(x)]
				n++
			}
		}
		most = max(most, n-start)
	}
	v.liveStart[nblocks] = int32(n)
	return most, nil
}

// nhandled returns the number of instructions that a handler protects.
func (v *marshalVerifier) nhandled() int64 {
	n := int64(0)
	for _, i := range v.hidx {
		if i >= 0 {
			n++
		}
	}
	return n
}

// liveAt reports whether the register gRegs[i] is live at the entry of the
// block b.
func (v *marshalVerifier) liveAt(b int32, i int) bool {
	words := (len(v.gRegs) + 63) / 64
	return v.live[int(b)*words+i/64]&(1<<(uint(i)%64)) != 0
}

// stateAt calls use with the registers that a path from the instruction at pc,
// one of targets, reads before it writes them, and what each may hold there. It
// reports false when no path comes to the instruction.
func (v *marshalVerifier) stateAt(pc int, use func(r int32, a aval)) bool {
	b := v.blockOf[pc]
	if !v.reached[b] {
		return false
	}
	regs, st := v.blockState(b)
	for i, r := range regs {
		use(r, v.widen(r, st[i]))
	}
	return true
}

// runBlock runs the block b from its state on entry.
func (v *marshalVerifier) runBlock(b int) {
	v.cur++
	v.raiseH, v.wrote = nil, v.wrote[:0]
	v.raiseCur++
	if v.mode == vmEffects {
		v.effStart = append(v.effStart, int32(len(v.effUse)), int32(len(v.effDef)), int32(len(v.effSucc)))
	}
	if v.mode != vmEffects {
		regs, st := v.blockState(int32(b))
		for i, r := range regs {
			v.work[r], v.stamp[r] = st[i], v.cur
		}
		v.steps += int64(len(regs))
	}
	n := len(v.instrs)
	for pc := int(v.starts[b]); ; pc++ {
		v.before(pc)
		if !v.step(pc) || v.err != nil {
			return
		}
		v.after(pc)
		if pc+1 == n {
			v.fail("runs off the end of the code")
			return
		}
		if v.blockOf[pc+1] != int32(b) {
			v.flowTo(pc+1, -1, nil)
			return
		}
	}
}
