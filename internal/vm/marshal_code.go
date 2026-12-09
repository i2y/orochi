// Translates the parts of CPython 3.14.6 that marshal uses to read and
// write code objects (Python/marshal.c's TYPE_CODE, with _PyCode_Validate,
// _PyCode_New and what they call of Objects/codeobject.c: intern_strings,
// intern_constants, remove_column_info, intern_code_constants and
// init_code), with orochi's encoding of its bytecode and the validation
// of what it reads.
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
// CPython's magic number changes with its bytecode; marshal.version (5)
// says nothing about code objects in CPython either.
//
// Reading validates a code object completely before it makes one
// (r_code_validate), so that no input can make the interpreter loop
// misbehave: it runs CPython's checks (_PyCode_Validate, and the check of
// intern_strings), decodes the three tables, checks the kinds of the
// localsplus, the operands that the loop reads without checking (the
// immediate operands, the registers that an instruction implies, such as
// A+1 of OpLoadMethod) and the size of the code, runs
// bytecode.Validate (operand kinds and ranges, jump targets, the exception
// table, definite assignment of the temporary registers), and then
// verifies what the loop assumes of the values in the registers it reads
// (marshalVerifier, below). A failure is a ValueError "bad marshal data
// (...)" naming what is wrong. The verifier models ceval_loop.go and
// genobject.go: a change to the meaning of an instruction there must
// change it too, and change PYC_MAGIC_NUMBER.

package vm

import (
	"encoding/binary"
	"fmt"
	"math/bits"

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
	names  Value

	/* mapping frame offsets to information */
	localsplusnames Value // Tuple of strings
	localspluskinds Value // Bytes object, one byte per variable

	/* args (within varnames) */
	argcount        int
	posonlyargcount int
	kwonlyargcount  int

	/* needed to create the frame */
	stacksize int

	/* used by the eval loop */
	exceptiontable Value

	// orochi: decoded by r_code_validate.
	instrs    []bytecode.Instr
	positions []bytecode.Position
	handlers  []bytecode.Handler
}

/* Writing orochi's encoding */

// marshal_code_bytes returns the co_code that marshal writes of co: its
// instructions in orochi's encoding.
func marshal_code_bytes(co *PyCodeObject) Value {
	buf := make([]byte, 0, 5*len(co.code))
	for _, in := range co.code {
		buf = append(buf, byte(in.Op), in.Flags)
		buf = binary.AppendVarint(buf, int64(in.A))
		buf = binary.AppendVarint(buf, int64(in.B))
		buf = binary.AppendVarint(buf, int64(in.C))
	}
	return PyBytes_FromString(string(buf))
}

// marshal_linetable returns the co_linetable that marshal writes of co:
// the positions of its instructions in orochi's encoding.
func marshal_linetable(co *PyCodeObject) Value {
	buf := make([]byte, 0, 4*len(co.coPositions))
	prev := int64(co.coFirstlineno)
	for _, p := range co.coPositions {
		buf = binary.AppendVarint(buf, int64(p.Line)-prev)
		buf = binary.AppendVarint(buf, int64(p.EndLine)-int64(p.Line))
		buf = binary.AppendVarint(buf, int64(p.Col))
		buf = binary.AppendVarint(buf, int64(p.EndCol)-int64(p.Col))
		prev = int64(p.Line)
	}
	return PyBytes_FromString(string(buf))
}

// marshal_exceptiontable returns the co_exceptiontable that marshal
// writes of co: its exception table in orochi's encoding.
func marshal_exceptiontable(co *PyCodeObject) Value {
	buf := make([]byte, 0, 4*len(co.coExceptiontable))
	prevEnd := int64(0)
	for _, h := range co.coExceptiontable {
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

// marshal_read_code decodes the instructions of co_code.
func marshal_read_code(data string) ([]bytecode.Instr, error) {
	r := marshalCodeReader{data: data}
	// An instruction takes 5 bytes at least.
	instrs := make([]bytecode.Instr, 0, len(data)/5)
	for r.more() {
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

// marshal_read_linetable decodes the positions of the n instructions of
// a code object whose first line is firstlineno.
func marshal_read_linetable(data string, n, firstlineno int) ([]bytecode.Position, error) {
	r := marshalCodeReader{data: data}
	positions := make([]bytecode.Position, 0, min(n, len(data)/4))
	prev := int64(firstlineno)
	for r.more() {
		dline, ok1 := r.number()
		dend, ok2 := r.number()
		col, ok3 := r.number()
		dcol, ok4 := r.number()
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return nil, fmt.Errorf("linetable: position %d is truncated", len(positions))
		}
		line := prev + dline
		p := bytecode.Position{
			Line: int32(line), EndLine: int32(line + dend),
			Col: int32(col), EndCol: int32(col + dcol),
		}
		if int64(p.Line) != line || int64(p.EndLine) != line+dend ||
			int64(p.Col) != col || int64(p.EndCol) != col+dcol ||
			p.Line < -1 || p.EndLine < -1 || p.Col < -1 || p.EndCol < -1 {
			return nil, fmt.Errorf("linetable: position %d is out of range", len(positions))
		}
		if len(positions) == n {
			return nil, fmt.Errorf("linetable: more than %d positions", n)
		}
		positions = append(positions, p)
		prev = line
	}
	if len(positions) != n {
		return nil, fmt.Errorf("linetable: %d positions for %d instructions", len(positions), n)
	}
	return positions, nil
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

// The limits of the size of a code object that marshal reads.
// orochi: bytecode.Validate and marshalVerifier keep a bit per register
// for each instruction (or block): these keep their memory in check on
// hostile data, far above what the compiler makes.
const (
	marshal_MAX_STACKSIZE = 1 << 24 // temporary registers
	marshal_MAX_CODE_BITS = 1 << 30 // instructions times registers
	marshal_MAX_READS     = 1 << 26 // registers read by all the instructions
)

// r_code_validate is _PyCode_Validate for the code object that
// r_code_object read, followed by the check of intern_strings and the
// validation of orochi's bytecode. It returns 0, or -1 with an
// exception set.
func r_code_validate(ts *ThreadState, con *marshalCodeConstructor) int {
	/* Check argument types */
	if con.argcount < con.posonlyargcount || con.posonlyargcount < 0 ||
		con.kwonlyargcount < 0 ||
		con.stacksize < 0 || con.flags < 0 ||
		con.code.IsNULL() || !PyBytes_Check(con.code) ||
		con.consts.IsNULL() || !PyTuple_Check(con.consts) ||
		con.names.IsNULL() || !PyTuple_Check(con.names) ||
		con.localsplusnames.IsNULL() || !PyTuple_Check(con.localsplusnames) ||
		con.localspluskinds.IsNULL() || !PyBytes_Check(con.localspluskinds) ||
		PyTuple_GET_SIZE(asTuple(con.localsplusnames)) != PyBytes_GET_SIZE(con.localspluskinds) ||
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
	for _, t := range []Value{con.names, con.localsplusnames} {
		for _, v := range asTuple(t).ObItem {
			if v.IsNULL() || !PyUnicode_CheckExact(v) {
				PyErr_SetString(ts, PyExc_SystemError, "non-string found in code slot")
				return -1
			}
		}
	}

	if err := marshal_check_code(ts, con, kinds); err != nil {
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

// marshal_check_code decodes the instructions, positions and exception
// table of con into con.instrs, con.positions and con.handlers, and checks
// that the interpreter loop can run them.
func marshal_check_code(ts *ThreadState, con *marshalCodeConstructor, kinds []byte) error {
	instrs, err := marshal_read_code(PyBytes_AS_STRING(con.code))
	if err != nil {
		return err
	}
	positions, err := marshal_read_linetable(PyBytes_AS_STRING(con.linetable), len(instrs), con.firstlineno)
	if err != nil {
		return err
	}
	handlers, err := marshal_read_exceptiontable(PyBytes_AS_STRING(con.exceptiontable))
	if err != nil {
		return err
	}
	v := &marshalVerifier{
		instrs:      instrs,
		handlers:    handlers,
		consts:      asTuple(con.consts).ObItem,
		kinds:       kinds,
		flags:       con.flags,
		nlocalsplus: len(kinds),
		nregs:       len(kinds) + con.stacksize,
		nargs: con.argcount + con.kwonlyargcount +
			boolToInt(con.flags&CO_VARARGS != 0) + boolToInt(con.flags&CO_VARKEYWORDS != 0),
		nnames:  PyTuple_GET_SIZE(asTuple(con.names)),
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
	maxConst, err := v.precheck()
	if err != nil {
		return err
	}
	// bytecode.Validate reads only the numbers of the localsplus, the
	// constants and the names.
	bc := &bytecode.Code{
		Flags:           con.flags,
		ArgCount:        con.argcount,
		PosOnlyArgCount: con.posonlyargcount,
		KwOnlyArgCount:  con.kwonlyargcount,
		FirstLineNo:     con.firstlineno,
		LocalsPlusNames: make([]string, len(kinds)),
		LocalsPlusKinds: kinds,
		NRegs:           con.stacksize,
		Consts:          make([]bytecode.Const, maxConst+1),
		Names:           make([]string, v.nnames),
		Instrs:          instrs,
		Positions:       positions,
		Handlers:        handlers,
	}
	if err := bytecode.Validate(bc); err != nil {
		return err
	}
	if err := v.verify(); err != nil {
		return err
	}
	con.instrs, con.positions, con.handlers = instrs, positions, handlers
	return nil
}

// r_code_new is _PyCode_New for the code object that r_code_validate
// validated: it interns the names and some constants as
// intern_code_constants does, removes the columns of the positions
// without debug ranges, and makes the code object as init_code does.
func r_code_new(ts *ThreadState, con *marshalCodeConstructor) Value {
	if intern_code_constants(ts, con) < 0 {
		return NULL
	}

	// Compact the linetable if we are opted out of debug
	// ranges.
	if _Py_GetConfig(ts).CodeDebugRanges == 0 {
		remove_column_info(con.positions)
	}

	// init_code:
	kinds := []byte(PyBytes_AS_STRING(con.localspluskinds))
	nlocalsplus := len(kinds)
	nlocals, ncellvars, nfreevars := get_localsplus_counts(kinds)
	// orochi: C raises a stacksize of 0 to 1, a slot of the evaluation
	// stack; orochi's stacksize counts the temporary registers, which
	// _PyCode_FromBytecode does not raise either.
	co := &PyCodeObject{
		Object:            Object{ObType: &PyCode_Type},
		coFilename:        PyUnicode_InternMortal(ts, asStr(con.filename)),
		coName:            PyUnicode_InternMortal(ts, asStr(con.name)),
		coQualname:        PyUnicode_InternMortal(ts, asStr(con.qualname)),
		coFlags:           con.flags,
		coFirstlineno:     con.firstlineno,
		coPositions:       con.positions,
		coConsts:          asTuple(con.consts),
		coNames:           asTuple(con.names),
		coLocalsplusnames: asTuple(con.localsplusnames),
		coLocalspluskinds: kinds,
		coArgcount:        con.argcount,
		coPosonlyargcount: con.posonlyargcount,
		coKwonlyargcount:  con.kwonlyargcount,
		coStacksize:       con.stacksize,
		coExceptiontable:  con.handlers,
		/* derived values */
		coNlocalsplus: nlocalsplus,
		coNlocals:     nlocals,
		coFramesize:   nlocalsplus + con.stacksize,
		coNcellvars:   ncellvars,
		coNfreevars:   nfreevars,
		code:          con.instrs,
	}
	co.coVersion = ts.interp.nextCodeVersion()
	return co.value()
}

// intern_code_constants interns the names, the localsplus names and the
// str constants of con as CPython does.
func intern_code_constants(ts *ThreadState, con *marshalCodeConstructor) int {
	if intern_strings(ts, asTuple(con.names)) < 0 {
		return -1
	}
	if intern_constants(ts, asTuple(con.consts), nil) < 0 {
		return -1
	}
	if intern_strings(ts, asTuple(con.localsplusnames)) < 0 {
		return -1
	}
	return 0
}

// intern_strings interns the strs of tuple, raising SystemError for an
// item that is not a str. orochi: C makes them immortal, which orochi
// has no equivalent of.
func intern_strings(ts *ThreadState, tuple *TupleObject) int {
	for i := PyTuple_GET_SIZE(tuple) - 1; i >= 0; i-- {
		v := tuple.ObItem[i]
		if v.IsNULL() || !PyUnicode_CheckExact(v) {
			PyErr_SetString(ts, PyExc_SystemError, "non-string found in code slot")
			return -1
		}
		tuple.ObItem[i] = PyUnicode_InternMortal(ts, asStr(v)).value()
	}
	return 0
}

// intern_constants interns the str constants of tuple, and of the tuples
// and frozensets in it: "Intern constants. In the default build, this
// interns selected string constants. In the free-threaded build, this also
// interns non-string constants."
func intern_constants(ts *ThreadState, tuple *TupleObject, modified *bool) int {
	for i := PyTuple_GET_SIZE(tuple) - 1; i >= 0; i-- {
		v := tuple.ObItem[i]
		if PyUnicode_CheckExact(v) {
			if should_intern_string(asStr(v)) {
				w := v
				v = PyUnicode_InternMortal(ts, asStr(v)).value()
				if !Is(w, v) {
					PyTuple_SET_ITEM(tuple, i, v)
					if modified != nil {
						*modified = true
					}
				}
			}
		} else if PyTuple_CheckExact(v) {
			if intern_constants(ts, asTuple(v), nil) < 0 {
				return -1
			}
		} else if PyFrozenSet_CheckExact(v) {
			tmp := PySequence_Tuple(ts, v)
			if tmp.IsNULL() {
				return -1
			}
			tmpModified := false
			if intern_constants(ts, asTuple(tmp), &tmpModified) < 0 {
				return -1
			}
			if tmpModified {
				v = PyFrozenSet_New(ts, tmp)
				if v.IsNULL() {
					return -1
				}

				PyTuple_SET_ITEM(tuple, i, v)
				if modified != nil {
					*modified = true
				}
			}
		}
	}
	return 0
}

// remove_column_info removes the columns of positions, as C rewrites
// each entry of the line table that has a position as an entry of the
// kind PY_CODE_LOCATION_INFO_NO_COLUMNS: its end line becomes its line.
func remove_column_info(positions []bytecode.Position) {
	for i := range positions {
		p := &positions[i]
		if p.Line < 0 {
			continue
		}
		p.EndLine, p.Col, p.EndCol = p.Line, -1, -1
	}
}

/* The verification of the instructions */

// marshalVerifier checks that the interpreter loop (ceval_loop.go) can run
// a code object: that every register an instruction reads holds what the
// loop takes it to hold. The loop reads registers without checking them
// (it converts them with cast, which is unsafe for a value of another
// type), so a code object that marshal makes must not contain an
// instruction that could read, for example, an int where the loop expects
// a cell, a tuple of the wrong length or NULL.
//
// The verifier knows of each value a set of kinds (mk*), and whether it may
// be NULL:
//
//   - A register of the localsplus holds a cell when its kind has
//     CO_FAST_CELL or CO_FAST_FREE (_PyFrame_MakeCellsAndFreeVars makes
//     them, and the verifier requires that whatever an instruction writes
//     there is a cell), and any object otherwise: frame.f_locals and
//     sys._getframe() let Python code store any object in a local of a
//     frame, a running one included, though never a cell in place of a
//     cell nor NULL.
//   - A temporary register holds what the instructions that write it write:
//     the kinds of a temporary register are the union of the kinds of the
//     values of all the instructions that write it (summaries).
//   - Whether a register may be NULL, and whether a value known to be
//     None or something else is not None, is known at each instruction
//     (flow): an analysis of the control flow, with the edges of the
//     exception table, from the state of a new frame: the arguments bound,
//     the cells made, the other registers NULL.
//
// The lists that OpBuildList makes are followed from the instruction that
// makes them (site): CALL_INTRINSIC_2's INTRINSIC_PREP_RERAISE_STAR reads
// the exceptions of a list, which must hold exceptions or None, so the
// list it reads must come from one OpBuildList whose list is only
// appended to (no other instruction reads it: it does not escape).
//
// What the loop's helpers return is what they are meant to return (for
// example, CHECK_EG_MATCH's match and rest are exceptions or None, as the
// compiler's code assumes, although a split() method of an exception group
// written in Python could return anything: that is the loop's concern, as
// in CPython).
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

	reachable []bool
	sum       []mval // the summaries of the temporary registers, by register
	// The lists of OpBuildList, by the index of the instruction.
	siteElems   map[int32]uint16
	siteEscaped map[int32]bool
	sitePoison  bool // a list that is not known to come from one site was changed

	// The flow analysis: the blocks, and for each block its state on entry
	// (nil until a path reaches it).
	blockOf []int32
	starts  []int32
	in      [][]uint64
	words   int
}

// The kinds of values.
const (
	mkCell   uint16 = 1 << iota // a cell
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

	mkAny = mkCell | mkStr | mkNone | mkExc | mkTuple | mkList | mkDict | mkInterp | mkFunc | mkLasti | mkOther
)

// mval is what the verifier knows of the values that a register can hold
// (NULL aside).
type mval struct {
	k uint16 // the kinds
	// The tuples: their length (-1: unknown or not all the same), the kinds
	// of their items and the kinds of their first three items.
	tlen  int32
	elems uint16
	pos   [3]uint16
	// The lists: the instruction that made them (-1: none yet; -2: several
	// or unknown).
	site int32
}

// mvalAny is any object.
var mvalAny = mval{k: mkAny, tlen: -1, elems: mkAny, pos: [3]uint16{mkAny, mkAny, mkAny}, site: -2}

// mvalOf returns the mval of the kinds k with nothing more known.
func mvalOf(k uint16) mval {
	v := mval{k: k, site: -1}
	if k&mkTuple != 0 {
		v.tlen, v.elems, v.pos = -1, mkAny, [3]uint16{mkAny, mkAny, mkAny}
	}
	if k&mkList != 0 {
		v.site = -2
	}
	return v
}

// join adds the values of w to v, reporting whether v changed.
func (v *mval) join(w mval) bool {
	old := *v
	if w.k&mkTuple != 0 {
		if v.k&mkTuple == 0 {
			v.tlen, v.elems, v.pos = w.tlen, w.elems, w.pos
		} else {
			if v.tlen != w.tlen {
				v.tlen = -1
			}
			v.elems |= w.elems
			for i := range v.pos {
				v.pos[i] |= w.pos[i]
			}
		}
	}
	if w.k&mkList != 0 {
		if v.k&mkList == 0 {
			v.site = w.site
		} else if v.site != w.site {
			v.site = -2
		}
	}
	v.k |= w.k
	if v.k&mkTuple == 0 {
		v.tlen, v.elems, v.pos = 0, 0, [3]uint16{}
	}
	if v.k&mkList == 0 {
		v.site = -1
	}
	return *v != old
}

// constKinds returns the mval of the constant c.
func constKinds(c Value) mval {
	switch {
	case Is(c, Py_None):
		return mvalOf(mkNone)
	case PyUnicode_Check(c):
		return mvalOf(mkStr)
	case PyTuple_Check(c):
		items := asTuple(c).ObItem
		v := mval{k: mkTuple, tlen: int32(len(items)), site: -1}
		for i, item := range items {
			ik := constKinds(item).k
			v.elems |= ik
			if i < len(v.pos) {
				v.pos[i] = ik
			}
		}
		return v
	case PyList_Check(c):
		return mvalOf(mkList)
	case PyDict_Check(c):
		return mvalOf(mkDict)
	}
	return mvalOf(mkOther)
}

// isCellReg reports whether the register r is a register of the
// localsplus that holds a cell.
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

// precheck checks what bytecode.Validate does not and needs: the flags and
// the immediate operands that the loop reads without checking, the
// registers an instruction implies, the registers of cells, and the size
// of the code. It returns the greatest index of a constant that an
// instruction names.
func (v *marshalVerifier) precheck() (int, error) {
	n := len(v.instrs)
	if n == 0 {
		return 0, fmt.Errorf("code: no instructions")
	}
	if int64(n)*int64(v.nregs+1) > marshal_MAX_CODE_BITS {
		return 0, fmt.Errorf("code: %d instructions of %d registers", n, v.nregs)
	}
	nregs := int64(v.nregs)
	reg := func(r int64) bool { return r >= 0 && r < nregs }
	run := func(start, count int64) bool { return count >= 0 && start >= 0 && start+count <= nregs }
	reads := int64(0)
	maxConst := 0
	for pc, in := range v.instrs {
		if in.Op >= bytecode.Op(len(bytecode.OperandKinds)) {
			return 0, fmt.Errorf("bytecode: instruction %d: unknown operation %d", pc, in.Op)
		}
		a, b, c := int64(in.A), int64(in.B), int64(in.C)
		for i, k := range bytecode.OperandKinds[in.Op] {
			if k == bytecode.OperandConst {
				x := []int64{a, b, c}[i]
				if x < 0 || x >= int64(len(v.consts)) {
					return 0, fmt.Errorf("bytecode: instruction %d: constant %d outside [0,%d)", pc, x, len(v.consts))
				}
				maxConst = max(maxConst, int(x))
			}
		}
		maxFlags := uint8(0)
		ok := true
		count := int64(3)
		switch in.Op {
		case bytecode.OpMove:
			// orochi: the compiler marks MAKE_CELL (comprehension.go's
			// orochiMoveMakeCell) with the flag 1, which the loop does
			// not act on: the instruction is a move.
			maxFlags = 1
		case bytecode.OpLoadCommonConstant:
			ok = b >= 0 && b < int64(v.ncommon)
		case bytecode.OpCheckFast, bytecode.OpDeleteFast:
			ok = a < int64(v.nlocalsplus) && !v.isCellReg(in.A)
		case bytecode.OpLoadDeref, bytecode.OpStoreDeref, bytecode.OpDeleteDeref:
			// orochi: the loop's OpDeleteDeref empties the cell B (as
			// ops.go says), so B is checked here.
			ok = v.isCellReg(in.B)
		case bytecode.OpLoadFromDictOrDeref:
			ok = v.isCellReg(in.C)
		case bytecode.OpLoadMethod, bytecode.OpCheckEgMatch:
			ok = reg(a + 1)
		case bytecode.OpLoadSpecial:
			ok = reg(a+1) && c >= 0 && c < int64(len(_Py_SpecialMethods))
		case bytecode.OpLoadSuperAttr:
			maxFlags = 3
			ok = (in.Flags&1 == 0 || reg(a+1)) && (in.Flags&2 == 0 || run(b, 3))
		case bytecode.OpGetAwaitable:
			ok = c >= 0 && c <= 2
		case bytecode.OpCall, bytecode.OpCallKw:
			count = c + 3
			ok = c >= 0 && run(b, c+2) && (in.Op == bytecode.OpCall || reg(b+c+2))
		case bytecode.OpCallEx:
			ok = run(b, 4)
		case bytecode.OpMakeFunction:
			maxFlags = 0x1f
			nf := int64(bits.OnesCount8(in.Flags))
			ok = nf == 0 || run(c, nf)
		case bytecode.OpIntrinsic1:
			ok = c >= 0 && c <= MAX_INTRINSIC_1
		case bytecode.OpIntrinsic2:
			ok = c >= 0 && c <= MAX_INTRINSIC_2 && reg(b+1)
		case bytecode.OpBuildTuple, bytecode.OpBuildList, bytecode.OpBuildSet, bytecode.OpBuildString:
			count = c + 1
			ok = run(b, c)
		case bytecode.OpBuildMap:
			count = 2*c + 1
			ok = c >= 0 && run(b, 2*c)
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
		case bytecode.OpImportName:
			ok = reg(c + 1)
		case bytecode.OpMatchClass:
			ok = c >= 0 && run(b, 3)
		}
		if in.Flags > maxFlags {
			return 0, fmt.Errorf("bytecode: instruction %d (%s): flags 0x%02x", pc, in.Op, in.Flags)
		}
		if !ok {
			return 0, fmt.Errorf("bytecode: instruction %d (%s): bad operands %d, %d, %d", pc, in.Op, in.A, in.B, in.C)
		}
		if reads += count; reads > marshal_MAX_READS {
			return 0, fmt.Errorf("code: too many registers read")
		}
	}
	return maxConst, nil
}

// The roles of a register that an instruction reads, for the sites of
// lists: a list escapes when an instruction reads it in another role than
// these.
const (
	roleUse       = iota // any use: the value escapes
	roleMove             // copied to a temporary register
	roleAppend           // the list of OpListAppend
	roleExtend           // the list of OpListExtend
	roleReadItems        // read without being changed or kept
)

// mread is a register that an instruction reads: the kinds it must have
// (0: any), whether it may be NULL, and its role.
type mread struct {
	r      int32
	need   uint16
	nullOK bool
	role   uint8
}

// mwrite is a register that an instruction writes: its value (the kinds
// of the register src for a move, when src is not -1) and whether it may
// be NULL.
type mwrite struct {
	r    int32
	val  mval
	null bool
	src  int32
}

// reads returns the registers that the instruction at pc reads, as
// ceval_loop.go reads them.
func (v *marshalVerifier) reads(pc int, buf []mread) []mread {
	in := &v.instrs[pc]
	rd := func(r int32, need uint16) { buf = append(buf, mread{r: r, need: need}) }
	runOf := func(start, n int32) {
		for i := int32(0); i < n; i++ {
			rd(start+i, 0)
		}
	}
	switch in.Op {
	case bytecode.OpMove:
		role := uint8(roleUse)
		if int(in.A) >= v.nlocalsplus {
			role = roleMove
		}
		buf = append(buf, mread{r: in.B, nullOK: true, role: role})
	case bytecode.OpCheckFast, bytecode.OpDeleteFast:
		buf = append(buf, mread{r: in.A, nullOK: true, role: roleReadItems})
	case bytecode.OpLoadDeref, bytecode.OpDeleteDeref:
		rd(in.B, mkCell)
	case bytecode.OpStoreDeref:
		rd(in.A, 0)
		rd(in.B, mkCell)
	case bytecode.OpLoadFromDictOrDeref:
		rd(in.B, 0)
		rd(in.C, mkCell)
	case bytecode.OpStoreName, bytecode.OpStoreGlobal, bytecode.OpDeleteAttr, bytecode.OpReturn,
		bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		rd(in.A, 0)
	case bytecode.OpLoadFromDictOrGlobals, bytecode.OpLoadAttr, bytecode.OpLoadMethod, bytecode.OpLoadSpecial,
		bytecode.OpNegative, bytecode.OpPositive, bytecode.OpInvert, bytecode.OpNot, bytecode.OpToBool,
		bytecode.OpGetIter, bytecode.OpForIter, bytecode.OpGetYieldFromIter, bytecode.OpGetAIter,
		bytecode.OpGetANext, bytecode.OpGetAwaitable, bytecode.OpConvertValue, bytecode.OpFormatSimple,
		bytecode.OpUnpackSequence, bytecode.OpUnpackEx, bytecode.OpImportFrom,
		bytecode.OpMatchMapping, bytecode.OpMatchSequence, bytecode.OpGetLen:
		rd(in.B, 0)
	case bytecode.OpStoreAttr:
		rd(in.A, 0)
		rd(in.C, 0)
	case bytecode.OpLoadSuperAttr:
		rd(in.B, 0)
		if in.Flags&2 != 0 {
			rd(in.B+1, 0)
			rd(in.B+2, 0)
		}
	case bytecode.OpGetItem, bytecode.OpFormatWithSpec, bytecode.OpCheckExcMatch, bytecode.OpCheckEgMatch:
		rd(in.B, 0)
		rd(in.C, 0)
	case bytecode.OpStoreItem, bytecode.OpMapAdd, bytecode.OpDictMerge:
		rd(in.A, 0)
		rd(in.B, 0)
		rd(in.C, 0)
	case bytecode.OpDeleteItem, bytecode.OpSetAdd, bytecode.OpSetUpdate, bytecode.OpDictUpdate, bytecode.OpSend:
		rd(in.A, 0)
		rd(in.B, 0)
	case bytecode.OpEndAsyncFor:
		rd(in.A, mkExc)
	case bytecode.OpCall, bytecode.OpCallKw:
		rd(in.B, 0)
		buf = append(buf, mread{r: in.B + 1, nullOK: true})
		runOf(in.B+2, in.C)
		if in.Op == bytecode.OpCallKw {
			rd(in.B+in.C+2, mkTuple)
		}
	case bytecode.OpCallEx:
		rd(in.B, 0)
		rd(in.B+2, 0)
		buf = append(buf, mread{r: in.B + 3, need: mkDict, nullOK: true})
	case bytecode.OpMakeFunction:
		r := in.C
		for _, f := range []struct {
			flag uint8
			need uint16
		}{{0x01, mkTuple}, {0x02, mkDict}, {0x04, mkDict | mkTuple}, {0x08, mkTuple}, {0x10, 0}} {
			if in.Flags&f.flag != 0 {
				rd(r, f.need)
				r++
			}
		}
	case bytecode.OpIntrinsic1:
		switch in.C {
		case INTRINSIC_STOPITERATION_ERROR:
			rd(in.B, mkExc)
		case INTRINSIC_LIST_TO_TUPLE:
			buf = append(buf, mread{r: in.B, need: mkList, role: roleReadItems})
		case INTRINSIC_TYPEVAR, INTRINSIC_PARAMSPEC, INTRINSIC_TYPEVARTUPLE:
			rd(in.B, mkStr)
		case INTRINSIC_SUBSCRIPT_GENERIC, INTRINSIC_TYPEALIAS:
			rd(in.B, mkTuple)
		default:
			rd(in.B, 0)
		}
	case bytecode.OpIntrinsic2:
		switch in.C {
		case INTRINSIC_PREP_RERAISE_STAR:
			rd(in.B, mkExc)
			buf = append(buf, mread{r: in.B + 1, need: mkList, role: roleReadItems})
		case INTRINSIC_TYPEVAR_WITH_BOUND, INTRINSIC_TYPEVAR_WITH_CONSTRAINTS:
			rd(in.B, mkStr)
			rd(in.B+1, 0)
		case INTRINSIC_SET_FUNCTION_TYPE_PARAMS:
			rd(in.B, mkFunc)
			rd(in.B+1, 0)
		default:
			rd(in.B, 0)
			rd(in.B+1, 0)
		}
	case bytecode.OpBuildTuple, bytecode.OpBuildList, bytecode.OpBuildSet, bytecode.OpBuildString, bytecode.OpBuildSlice:
		runOf(in.B, in.C)
	case bytecode.OpBuildMap:
		runOf(in.B, 2*in.C)
	case bytecode.OpBuildInterpolation:
		rd(in.B, 0)
		rd(in.B+1, mkStr)
		if in.Flags&1 != 0 {
			rd(in.B+2, mkStr)
		}
	case bytecode.OpBuildTemplate:
		rd(in.B, mkTuple)
		rd(in.C, mkTuple)
	case bytecode.OpListAppend:
		buf = append(buf, mread{r: in.A, role: roleAppend})
		rd(in.B, 0)
	case bytecode.OpListExtend:
		buf = append(buf, mread{r: in.A, role: roleExtend})
		rd(in.B, 0)
	case bytecode.OpYield:
		rd(in.B, 0)
		if in.Flags&1 != 0 {
			rd(in.C, 0)
		}
	case bytecode.OpCleanupThrow:
		rd(in.B, mkExc)
	case bytecode.OpRaise:
		if in.A >= 0 {
			rd(in.A, 0)
		}
		if in.B >= 0 {
			rd(in.B, 0)
		}
	case bytecode.OpReraise:
		rd(in.A, mkExc)
		if in.B >= 0 {
			rd(in.B, mkLasti)
		}
	case bytecode.OpPushExcInfo:
		rd(in.B, mkExc)
	case bytecode.OpPopExcept:
		rd(in.A, mkExc|mkNone)
	case bytecode.OpWithExceptStart:
		rd(in.B, 0)
		buf = append(buf, mread{r: in.B + 1, nullOK: true})
		rd(in.C, mkExc)
	case bytecode.OpImportName:
		rd(in.C, 0)
		rd(in.C+1, 0)
	case bytecode.OpMatchClass:
		rd(in.B, 0)
		rd(in.B+1, 0)
		rd(in.B+2, mkTuple)
	case bytecode.OpMatchKeys:
		rd(in.B, 0)
		rd(in.C, mkTuple)
	default:
		// The binary operations and the comparisons.
		if in.Op >= bytecode.OpAdd && in.Op <= bytecode.OpNotIn {
			rd(in.B, 0)
			rd(in.C, 0)
		}
	}
	return buf
}

// writes returns the registers that the instruction at pc writes when it
// goes on to the next instruction (or jumps), as ceval_loop.go writes
// them. The partial writes of a failing instruction are partialWrites'.
func (v *marshalVerifier) writes(pc int, buf []mwrite) []mwrite {
	in := &v.instrs[pc]
	wr := func(r int32, val mval) { buf = append(buf, mwrite{r: r, val: val, src: -1}) }
	wrNull := func(r int32, val mval) { buf = append(buf, mwrite{r: r, val: val, null: true, src: -1}) }
	any := mvalAny
	switch in.Op {
	case bytecode.OpMove:
		buf = append(buf, mwrite{r: in.A, src: in.B})
	case bytecode.OpLoadConst:
		wr(in.A, constKinds(v.consts[in.B]))
	case bytecode.OpLoadInt, bytecode.OpLoadCommonConstant, bytecode.OpNot, bytecode.OpToBool,
		bytecode.OpIs, bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn, bytecode.OpBuildSet,
		bytecode.OpBuildSlice, bytecode.OpBuildTemplate, bytecode.OpCheckExcMatch,
		bytecode.OpMatchMapping, bytecode.OpMatchSequence, bytecode.OpGetLen:
		wr(in.A, mvalOf(mkOther))
	case bytecode.OpLoadNone:
		wr(in.A, mvalOf(mkNone))
	case bytecode.OpLoadNull, bytecode.OpDeleteFast:
		wrNull(in.A, mval{site: -1})
	case bytecode.OpLoadDeref, bytecode.OpLoadFromDictOrDeref, bytecode.OpLoadName, bytecode.OpLoadGlobal,
		bytecode.OpLoadFromDictOrGlobals, bytecode.OpLoadLocals, bytecode.OpLoadAttr, bytecode.OpGetItem,
		bytecode.OpNegative, bytecode.OpPositive, bytecode.OpInvert,
		bytecode.OpGetIter, bytecode.OpForIter, bytecode.OpGetYieldFromIter, bytecode.OpGetAIter,
		bytecode.OpGetANext, bytecode.OpGetAwaitable, bytecode.OpCall, bytecode.OpCallKw, bytecode.OpCallEx,
		bytecode.OpLoadBuildClass, bytecode.OpYield, bytecode.OpSend, bytecode.OpCleanupThrow,
		bytecode.OpWithExceptStart, bytecode.OpImportName, bytecode.OpImportFrom:
		if in.Op == bytecode.OpCall || in.Op == bytecode.OpCallKw {
			buf = v.partialWrites(pc, buf)
		}
		wr(in.A, any)
	case bytecode.OpLoadMethod, bytecode.OpLoadSpecial:
		wr(in.A, any)
		wrNull(in.A+1, any)
	case bytecode.OpLoadSuperAttr:
		wr(in.A, any)
		if in.Flags&1 != 0 {
			wrNull(in.A+1, any)
		}
	case bytecode.OpMakeFunction:
		wr(in.A, mvalOf(mkFunc))
	case bytecode.OpIntrinsic1:
		switch in.C {
		case INTRINSIC_STOPITERATION_ERROR:
			wr(in.A, mvalOf(mkExc))
		case INTRINSIC_LIST_TO_TUPLE:
			wr(in.A, mvalOf(mkTuple))
		default:
			wr(in.A, any)
		}
	case bytecode.OpIntrinsic2:
		if in.C == INTRINSIC_PREP_RERAISE_STAR {
			wr(in.A, mvalOf(mkExc|mkNone))
		} else {
			wr(in.A, any)
		}
	case bytecode.OpBuildTuple:
		t := mval{k: mkTuple, tlen: in.C, site: -1}
		for i := int32(0); i < in.C; i++ {
			ik := v.kindsOf(in.B+i, false).k
			t.elems |= ik
			if i < int32(len(t.pos)) {
				t.pos[i] = ik
			}
		}
		wr(in.A, t)
	case bytecode.OpBuildList:
		wr(in.A, mval{k: mkList, site: int32(pc)})
	case bytecode.OpBuildMap:
		wr(in.A, mvalOf(mkDict))
	case bytecode.OpBuildString, bytecode.OpConvertValue, bytecode.OpFormatSimple, bytecode.OpFormatWithSpec:
		wr(in.A, mvalOf(mkStr))
	case bytecode.OpBuildInterpolation:
		wr(in.A, mvalOf(mkInterp))
	case bytecode.OpUnpackSequence:
		for i := int32(0); i < in.C; i++ {
			wr(in.A+i, any)
		}
	case bytecode.OpUnpackEx:
		for i := int32(0); i < in.C&0xff+1+in.C>>8; i++ {
			wr(in.A+i, any)
		}
	case bytecode.OpPushExcInfo:
		wr(in.A, mvalOf(mkExc|mkNone))
	case bytecode.OpCheckEgMatch:
		wr(in.A, mvalOf(mkExc|mkNone))
		wr(in.A+1, mvalOf(mkExc|mkNone))
	case bytecode.OpMatchClass, bytecode.OpMatchKeys:
		wr(in.A, mvalOf(mkTuple|mkNone))
	default:
		// The binary operations and rich comparisons.
		if in.Op >= bytecode.OpAdd && in.Op <= bytecode.OpGe {
			wr(in.A, any)
		}
	}
	return buf
}

// partialWrites returns the registers that the instruction at pc may have
// written when it fails: a call expands a bound method into its function
// and self (_MAYBE_EXPAND_METHOD) before it calls, and an unpacking
// stores the items it got.
func (v *marshalVerifier) partialWrites(pc int, buf []mwrite) []mwrite {
	in := &v.instrs[pc]
	switch in.Op {
	case bytecode.OpCall, bytecode.OpCallKw:
		buf = append(buf, mwrite{r: in.B, val: mvalAny, src: -1}, mwrite{r: in.B + 1, val: mvalAny, null: true, src: -1})
	case bytecode.OpUnpackSequence, bytecode.OpUnpackEx:
		n := in.C
		if in.Op == bytecode.OpUnpackEx {
			n = in.C&0xff + 1 + in.C>>8
		}
		for i := int32(0); i < n; i++ {
			buf = append(buf, mwrite{r: in.A + i, val: mvalAny, null: true, src: -1})
		}
	}
	return buf
}

// kindsOf returns what the verifier knows of the register r: of a
// localsplus, its kind; of a temporary register, its summary, without
// None when notNone says the value is not None.
func (v *marshalVerifier) kindsOf(r int32, notNone bool) mval {
	if int(r) < v.nlocalsplus {
		if v.isCellReg(r) {
			return mvalOf(mkCell)
		}
		return mvalAny
	}
	m := v.sum[r]
	if notNone && m.k&mkNone != 0 {
		m.k &^= mkNone
	}
	return m
}

// successors returns the instructions that the instruction at pc goes on
// to, other than through the exception table, with jump the one it goes
// to when it jumps (-1: none) and fall whether it goes on to pc+1.
func (v *marshalVerifier) successors(pc int) (jump int, fall bool) {
	in := &v.instrs[pc]
	switch in.Op {
	case bytecode.OpJump, bytecode.OpJumpBackward:
		return int(in.A), false
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		return int(in.B), true
	case bytecode.OpForIter, bytecode.OpSend:
		return int(in.C), true
	case bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise:
		return -1, false
	}
	return -1, true
}

// handlerOf returns the entry of the exception table of the instruction
// at pc, or nil (get_exception_handler).
func (v *marshalVerifier) handlerOf(pc int) *bytecode.Handler {
	lo, hi := 0, len(v.handlers)
	for lo < hi {
		mid := (lo + hi) / 2
		if int(v.handlers[mid].End) <= pc {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(v.handlers) && int(v.handlers[lo].Start) <= pc && pc < int(v.handlers[lo].End) {
		return &v.handlers[lo]
	}
	return nil
}

// verify runs the verification.
func (v *marshalVerifier) verify() error {
	n := len(v.instrs)
	// Reachability, through the jumps and the exception table.
	v.reachable = make([]bool, n)
	stack := []int{0}
	v.reachable[0] = true
	visit := func(q int) {
		if q < n && !v.reachable[q] {
			v.reachable[q] = true
			stack = append(stack, q)
		}
	}
	for len(stack) > 0 {
		pc := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		jump, fall := v.successors(pc)
		if fall && pc+1 == n {
			return fmt.Errorf("bytecode: instruction %d (%s): runs off the end of the code", pc, v.instrs[pc].Op)
		}
		if jump >= 0 {
			visit(jump)
		}
		if fall {
			visit(pc + 1)
		}
		if h := v.handlerOf(pc); h != nil {
			visit(int(h.Target))
		}
	}

	v.summarize()
	v.followLists()
	return v.flow()
}

// summarize computes the summaries of the temporary registers: the union
// of what the reachable instructions write to each, until nothing changes.
func (v *marshalVerifier) summarize() {
	v.sum = make([]mval, v.nregs)
	for i := range v.sum {
		v.sum[i].site = -1
	}
	// The instructions whose writes depend on the summary of a register:
	// the moves and OpBuildTuple.
	deps := make(map[int32][]int)
	var queue []int
	var wbuf []mwrite
	apply := func(pc int) {
		wbuf = v.writes(pc, wbuf[:0])
		wbuf = v.partialWrites(pc, wbuf)
		for _, w := range wbuf {
			if int(w.r) < v.nlocalsplus {
				continue
			}
			val := w.val
			if w.src >= 0 {
				val = v.kindsOf(w.src, false)
			}
			if v.sum[w.r].join(val) {
				queue = append(queue, deps[w.r]...)
			}
		}
	}
	for pc, in := range v.instrs {
		if !v.reachable[pc] {
			continue
		}
		switch in.Op {
		case bytecode.OpMove:
			deps[in.B] = append(deps[in.B], pc)
		case bytecode.OpBuildTuple:
			for i := int32(0); i < in.C; i++ {
				deps[in.B+i] = append(deps[in.B+i], pc)
			}
		}
	}
	// What the loop writes when it enters a handler.
	for i := range v.handlers {
		h := &v.handlers[i]
		if int(h.Reg) >= v.nlocalsplus {
			v.sum[h.Reg].join(mvalOf(mkExc))
		}
		if h.Lasti && int(h.Reg+1) >= v.nlocalsplus {
			v.sum[h.Reg+1].join(mvalOf(mkLasti))
		}
	}
	for pc := range v.instrs {
		if v.reachable[pc] {
			apply(pc)
		}
	}
	for len(queue) > 0 {
		pc := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		apply(pc)
	}
}

// followLists finds what the lists of each OpBuildList hold and whether
// they escape.
func (v *marshalVerifier) followLists() {
	v.siteElems = make(map[int32]uint16)
	v.siteEscaped = make(map[int32]bool)
	var rbuf []mread
	for pc, in := range v.instrs {
		if !v.reachable[pc] {
			continue
		}
		if in.Op == bytecode.OpBuildList {
			for i := int32(0); i < in.C; i++ {
				v.siteElems[int32(pc)] |= v.kindsOf(in.B+i, false).k
			}
		}
		rbuf = v.reads(pc, rbuf[:0])
		for _, rd := range rbuf {
			m := v.kindsOf(rd.r, false)
			if m.k&mkList == 0 {
				continue
			}
			switch rd.role {
			case roleMove, roleReadItems:
			case roleAppend, roleExtend:
				added := mkAny
				if rd.role == roleAppend {
					added = v.kindsOf(in.B, false).k
				}
				if m.site < 0 {
					v.sitePoison = true
				} else {
					v.siteElems[m.site] |= added
				}
			default:
				if m.site < 0 {
					v.sitePoison = true
				} else {
					v.siteEscaped[m.site] = true
				}
			}
		}
	}
}

// The flow analysis. A state is two bitsets of the registers: maybeNull
// (the register may be NULL) and then notNone (the value is known not to
// be None).

func (v *marshalVerifier) bit(s []uint64, r int32) bool {
	return s[uint(r)/64]&(1<<(uint(r)%64)) != 0
}

func (v *marshalVerifier) setBit(s []uint64, r int32, on bool) {
	if on {
		s[uint(r)/64] |= 1 << (uint(r) % 64)
	} else {
		s[uint(r)/64] &^= 1 << (uint(r) % 64)
	}
}

func (v *marshalVerifier) maybeNull(s []uint64, r int32) bool { return v.bit(s[:v.words], r) }
func (v *marshalVerifier) notNone(s []uint64, r int32) bool   { return v.bit(s[v.words:], r) }

// setValue records in s that the register r holds a new value: one that
// may be NULL when null is true, and is not None when notNone is true.
func (v *marshalVerifier) setValue(s []uint64, r int32, null, notNone bool) {
	v.setBit(s[:v.words], r, null)
	v.setBit(s[v.words:], r, notNone)
}

// entryState returns the state of a new frame of the code: the arguments
// bound (initialize_locals), the cells and free variables made
// (_PyFrame_MakeCellsAndFreeVars), the other registers NULL.
func (v *marshalVerifier) entryState() []uint64 {
	s := make([]uint64, 2*v.words)
	for r := 0; r < v.nregs; r++ {
		bound := r < v.nargs || v.isCellReg(int32(r))
		v.setValue(s, int32(r), !bound, false)
	}
	return s
}

// join joins the state s into the state of the block b on entry,
// reporting whether it changed.
func (v *marshalVerifier) join(b int32, s []uint64) bool {
	in := v.in[b]
	if in == nil {
		v.in[b] = append([]uint64(nil), s...)
		return true
	}
	changed := false
	for i := 0; i < v.words; i++ {
		if x := in[i] | s[i]; x != in[i] {
			in[i] = x
			changed = true
		}
	}
	for i := v.words; i < 2*v.words; i++ {
		if x := in[i] & s[i]; x != in[i] {
			in[i] = x
			changed = true
		}
	}
	return changed
}

// flow runs the analysis of the control flow, then checks every reachable
// instruction in the state it runs in.
func (v *marshalVerifier) flow() error {
	n := len(v.instrs)
	v.words = (v.nregs + 63) / 64
	// The blocks: an instruction starts one when something jumps to it,
	// when it is the target of a handler, or when the instruction before
	// it jumps or ends.
	leader := make([]bool, n+1)
	leader[0] = true
	for pc := range v.instrs {
		jump, fall := v.successors(pc)
		if jump >= 0 {
			leader[jump] = true
			leader[pc+1] = true
		}
		if !fall {
			leader[pc+1] = true
		}
	}
	for _, h := range v.handlers {
		leader[h.Target] = true
	}
	v.blockOf = make([]int32, n)
	for pc := 0; pc < n; pc++ {
		if leader[pc] {
			v.starts = append(v.starts, int32(pc))
		}
		v.blockOf[pc] = int32(len(v.starts) - 1)
	}
	v.in = make([][]uint64, len(v.starts))
	v.join(0, v.entryState())
	queued := make([]bool, len(v.starts))
	queue := []int32{0}
	queued[0] = true
	enqueue := func(b int32) {
		if !queued[b] {
			queued[b] = true
			queue = append(queue, b)
		}
	}
	for len(queue) > 0 {
		b := queue[0]
		queue = queue[1:]
		queued[b] = false
		if err := v.runBlock(b, false, enqueue); err != nil {
			return err
		}
	}
	for b := range v.starts {
		if v.in[b] != nil {
			if err := v.runBlock(int32(b), true, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// runBlock runs the block b from its state on entry, joining the states
// that it passes on into the blocks they go to (enqueue gets those that
// changed), and, with check, checks each instruction.
func (v *marshalVerifier) runBlock(b int32, check bool, enqueue func(int32)) error {
	n := len(v.instrs)
	s := append([]uint64(nil), v.in[b]...)
	exc := make([]uint64, len(s))
	var rbuf []mread
	var wbuf []mwrite
	pass := func(to int, st []uint64) {
		tb := v.blockOf[to]
		if v.join(tb, st) && enqueue != nil {
			enqueue(tb)
		}
	}
	for pc := int(v.starts[b]); pc < n; pc++ {
		if pc > int(v.starts[b]) && v.blockOf[pc] != b {
			// The next block: the previous instruction falls through.
			pass(pc, s)
			return nil
		}
		in := &v.instrs[pc]
		if check {
			if err := v.checkInstr(pc, s); err != nil {
				return err
			}
		}
		// The exception table: the state before the instruction, with what
		// a failing instruction may have written, and the exception (and
		// lasti) that the loop stores.
		if h := v.handlerOf(pc); h != nil {
			copy(exc, s)
			for _, w := range v.partialWrites(pc, wbuf[:0]) {
				v.setValue(exc, w.r, v.maybeNull(exc, w.r), false)
			}
			v.setValue(exc, h.Reg, false, true)
			if h.Lasti {
				v.setValue(exc, h.Reg+1, false, true)
			}
			pass(int(h.Target), exc)
		}
		jump, fall := v.successors(pc)
		// The state after the instruction, with the refinements of the
		// branches that test None.
		wbuf = v.writes(pc, wbuf[:0])
		var jumpState []uint64
		switch in.Op {
		case bytecode.OpForIter:
			// The exhausted iterator jumps without writing A.
			jumpState = append([]uint64(nil), s...)
		case bytecode.OpJumpIfNotNone:
			jumpState = append([]uint64(nil), s...)
			v.setBit(jumpState[v.words:], in.A, true)
		case bytecode.OpJumpIfNone:
			jumpState = append([]uint64(nil), s...)
			v.setBit(s[v.words:], in.A, true)
		case bytecode.OpCheckFast:
			v.setBit(s[:v.words], in.A, false)
		}
		for _, w := range wbuf {
			if w.src >= 0 {
				v.setValue(s, w.r, v.maybeNull(s, w.src), v.notNone(s, w.src))
			} else {
				v.setValue(s, w.r, w.null, w.val.k&mkNone == 0)
			}
		}
		_ = rbuf
		if jump >= 0 {
			if jumpState == nil {
				jumpState = s
			}
			pass(jump, jumpState)
		}
		if !fall {
			return nil
		}
	}
	return nil
}

// checkInstr checks the instruction at pc in the state s it runs in.
func (v *marshalVerifier) checkInstr(pc int, s []uint64) error {
	in := &v.instrs[pc]
	fail := func(format string, args ...any) error {
		return fmt.Errorf("bytecode: instruction %d (%s): "+format, append([]any{pc, in.Op}, args...)...)
	}
	val := func(r int32) mval { return v.kindsOf(r, v.notNone(s, r)) }
	for _, rd := range v.reads(pc, nil) {
		if !rd.nullOK && v.maybeNull(s, rd.r) {
			return fail("register r%d may be NULL", rd.r)
		}
		if rd.need != 0 {
			if k := val(rd.r).k; k&^rd.need != 0 || k == 0 {
				return fail("register r%d may hold another object than the instruction reads", rd.r)
			}
		}
	}
	// What the instruction writes to a register of a cell must be a cell,
	// as must the exception of a handler.
	for _, w := range v.writes(pc, nil) {
		if v.isCellReg(w.r) {
			k := w.val.k
			if w.src >= 0 {
				k = val(w.src).k
			}
			if k&^mkCell != 0 {
				return fail("writes another object than a cell to the cell r%d", w.r)
			}
		}
	}
	for _, w := range v.partialWrites(pc, nil) {
		if v.isCellReg(w.r) {
			return fail("may write another object than a cell to the cell r%d", w.r)
		}
	}
	if h := v.handlerOf(pc); h != nil && (v.isCellReg(h.Reg) || h.Lasti && v.isCellReg(h.Reg+1)) {
		return fail("its handler stores the exception in a cell")
	}
	// The tuples and lists that the loop reads the items of.
	tupleOf := func(r int32, items uint16, length func(int32) bool) error {
		t := val(r)
		if t.tlen < 0 || t.elems&^items != 0 || !length(t.tlen) {
			return fail("register r%d may hold another tuple than the instruction reads", r)
		}
		return nil
	}
	switch in.Op {
	case bytecode.OpCallKw:
		// The names of the keyword arguments.
		return tupleOf(in.B+in.C+2, mkStr, func(n int32) bool { return n <= in.C })
	case bytecode.OpMakeFunction:
		code := v.consts[in.B]
		if !PyCode_Check(code) {
			return fail("constant %d is not a code object", in.B)
		}
		nfree := asCode(code).coNfreevars
		if (in.Flags&0x08 != 0) != (nfree > 0) {
			return fail("the closure does not match the %d free variables of the code", nfree)
		}
		r := in.C
		for _, flag := range []uint8{0x01, 0x02, 0x04, 0x08} {
			if in.Flags&flag == 0 {
				continue
			}
			switch flag {
			case 0x04:
				// Annotations are a dict or a tuple of pairs
				// (func_get_annotation_dict).
				if a := val(r); a.k&mkTuple != 0 && (a.tlen < 0 || a.tlen%2 != 0) {
					return fail("the annotations are not pairs")
				}
			case 0x08:
				if err := tupleOf(r, mkCell, func(n int32) bool { return int(n) == nfree }); err != nil {
					return err
				}
			}
			r++
		}
	case bytecode.OpIntrinsic1:
		if in.C == INTRINSIC_TYPEALIAS {
			// The name, the type parameters and the function that computes
			// the value (_Py_make_typealias).
			t := val(in.B)
			if t.tlen != 3 || t.pos[0]&^mkStr != 0 || t.pos[1]&^(mkNone|mkTuple) != 0 {
				return fail("register r%d may hold another tuple than the instruction reads", in.B)
			}
		}
	case bytecode.OpIntrinsic2:
		if in.C == INTRINSIC_PREP_RERAISE_STAR {
			// The list of exceptions, which must hold exceptions or None.
			l := val(in.B + 1)
			if v.sitePoison || l.site < 0 || v.siteEscaped[l.site] || v.siteElems[l.site]&^(mkExc|mkNone) != 0 {
				return fail("register r%d may hold another list than one of exceptions", in.B+1)
			}
		}
	case bytecode.OpBuildTemplate:
		// The strings and the interpolations between them
		// (_PyTemplate_Build).
		ns := val(in.B).tlen
		if err := tupleOf(in.B, mkStr, func(n int32) bool { return n >= 1 }); err != nil {
			return err
		}
		return tupleOf(in.C, mkInterp, func(n int32) bool { return n == ns-1 })
	case bytecode.OpMatchClass:
		// The names of the keyword patterns.
		return tupleOf(in.B+2, mkStr, func(int32) bool { return true })
	}
	return nil
}
