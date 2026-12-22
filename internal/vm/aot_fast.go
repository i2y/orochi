package vm

// The runtime of frameless compiled code: Go functions made from Python
// functions whose normal path runs no Python code and raises nothing. They
// push no frame and write no register. Where the interpreter has to go on,
// each function of the chain of calls appends a record of its state to the
// deopt buffer of the thread, and the code that has a frame makes the frames
// of the records and runs them in the interpreter (AOTMaterialize).
//
// orochi: none of this is CPython's. Why no Python code can tell that the
// frames were missing: while frameless code runs, the thread holds the GIL
// and runs nothing else. All that could look at the frames (a signal
// handler, a finalizer, another thread, a trace function, the cancellation)
// comes through the eval breaker, which frameless code tests before each
// call and at each back edge, and where it is set the code stops and the
// frames are made before the interpreter does the work.

// AOTStatus is the second result of a frameless function.
type AOTStatus = uint8

// The statuses of frameless functions.
const (
	// AOTReturned: the function returned; its first result is its value.
	AOTReturned AOTStatus = 0
	// AOTDeopt: the function stopped and appended its record.
	AOTDeopt AOTStatus = 1
)

// aotMaxRoom bounds the depth of the calls of compiled code inside one
// another, whose Go frames are on the goroutine's stack: Go ends the process
// when a stack passes 1 GB. It is less than 1<<20, which AOTMayCall needs.
const aotMaxRoom = 100_000

// AOTRoom is the number of Python calls that code called now from a frame
// may have running inside one another: the count of the recursion
// (pyRecursionRemaining), at most aotMaxRoom and not negative.
func AOTRoom(ts *ThreadState) int {
	return max(min(ts.pyRecursionRemaining, aotMaxRoom), 0)
}

// AOTMayCall reports whether frameless code whose room is room may call
// frameless code: the room is not used up, and the eval breaker is not set.
// room is at most aotMaxRoom and not negative, and each bit of the breaker
// moved up by 20 is more than that: one comparison tests both.
func AOTMayCall(ts *ThreadState, room int) bool {
	return uint64(room) > ts.evalBreakerBits.Load()<<20
}

// The modes of the records of the deopt buffer.
const (
	aotRecBefore = iota // the interpreter goes on at the instruction
	aotRecAtCall        // the callee of the CALL has left
)

// aotRecord is the state of one frameless call that stopped.
type aotRecord struct {
	fn    *AOTFunc
	pc    int
	mode  int
	first int // its first register in AOTRec.regs
}

// aotRecReg is a register of a record.
type aotRecReg struct {
	reg int
	v   Value
}

// AOTRec is the deopt buffer of a thread, whose methods write the registers
// of the last record.
type AOTRec struct {
	recs []aotRecord
	regs []aotRecReg
}

// aotAppendRecord appends a record to the deopt buffer of ts.
func aotAppendRecord(ts *ThreadState, fn *AOTFunc, pc, mode int) *AOTRec {
	r := ts.aotRec
	if r == nil {
		r = &AOTRec{}
		ts.aotRec = r
	}
	r.recs = append(r.recs, aotRecord{fn: fn, pc: pc, mode: mode, first: len(r.regs)})
	return r
}

// AOTBefore appends the record of a call of fn that stopped before the
// instruction pc.
func AOTBefore(ts *ThreadState, fn *AOTFunc, pc int) *AOTRec {
	return aotAppendRecord(ts, fn, pc, aotRecBefore)
}

// AOTAtCall appends the record of a call of fn whose callee, called at the
// CALL at pc, stopped.
func AOTAtCall(ts *ThreadState, fn *AOTFunc, pc int) *AOTRec {
	return aotAppendRecord(ts, fn, pc, aotRecAtCall)
}

// Value writes v to register reg of the record.
func (r *AOTRec) Value(reg int, v Value) {
	r.regs = append(r.regs, aotRecReg{reg, v})
}

// Int writes the int v to register reg of the record.
func (r *AOTRec) Int(reg int, v int64) { r.Value(reg, MakeInt(v)) }

// Float writes the float v to register reg of the record.
func (r *AOTRec) Float(reg int, v float64) { r.Value(reg, MakeFloat(v)) }

// Bool writes the bool v to register reg of the record.
func (r *AOTRec) Bool(reg int, v bool) { r.Value(reg, PyBool_FromLong(v)) }

// None writes None to register reg of the record.
func (r *AOTRec) None(reg int) { r.Value(reg, Py_None) }

// RangeIter writes to register reg of the record a new iterator of ints
// (AOTRangeIter).
func (r *AOTRec) RangeIter(reg int, start, step, length int64) {
	r.Value(reg, AOTRangeIter(start, step, length))
}

// ListIter writes to register reg of the record a new iterator of the list
// seq (AOTListIter).
func (r *AOTRec) ListIter(reg int, seq Value, index int64) { r.Value(reg, AOTListIter(seq, index)) }

// TupleIter writes to register reg of the record a new iterator of the
// tuple seq (AOTTupleIter).
func (r *AOTRec) TupleIter(reg int, seq Value, index int64) { r.Value(reg, AOTTupleIter(seq, index)) }

// AOTMaterialize makes the frames of the records of the deopt buffer and
// runs them in the interpreter; see aotrt.Materialize.
func AOTMaterialize(ts *ThreadState, fn *PyFunctionObject) Value {
	panic("not yet")
}

// aotRefused is the object of AOTRefused, which no Python code sees.
var aotRefused Object

// AOTRefused is what an Entry returns when it did nothing and the
// interpreter has to make the call.
var AOTRefused = Value{O: &aotRefused}

// aotIsRefused reports whether the result of an Entry is AOTRefused.
func aotIsRefused(v Value) bool { return v.O == &aotRefused }

// AOTFreeVar is the contents of free variable i of fn, or NULL when its cell
// is empty.
func AOTFreeVar(fn *PyFunctionObject, i int) Value { panic("not yet") }
