package vm

import (
	"time"

	"github.com/i2y/orochi/internal/bytecode"
)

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

// aotMaxRoom bounds the depth of the calls of frameless code inside one
// another, whose Go frames are on the goroutine's stack (aotMaxStack). Where
// a deeper recursion uses it up, the chain of calls stops, its frames go to
// the interpreter, and the next call has the whole room again. It is less
// than 1<<20, which AOTMayCall needs.
const aotMaxRoom = 10_000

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
	of    *PyFunctionObject // the function object, where the record says it (Of)
	pc    int
	mode  int
	first int   // its first register in AOTRec.regs
	init  Value // the new object, when the callee is its __init__; else NULL
	// op, a and b are the operator and its operands when the callee is the
	// method that does it (aot_operator.go); else 0, which is OpNop.
	op   bytecode.Op
	a, b Value
}

// aotRecReg is a register of a record.
type aotRecReg struct {
	reg  int
	v    Value
	cell bool // v is the cell of the variable, not its value
}

// AOTRec is the deopt buffer of a thread, whose methods write the registers
// of the last record.
type AOTRec struct {
	recs []aotRecord
	regs []aotRecReg
	// stopped is when the first of the records was appended, or 0 when nothing is
	// timed (aot_use.go).
	stopped time.Duration
	// operatorDone is the operand whose method the slot functions need not call
	// while they finish an operator of compiled code; see aotOperatorDone.
	operatorDone Value
}

// aotAppendRecord appends a record to the deopt buffer of ts.
func aotAppendRecord(ts *ThreadState, fn *AOTFunc, pc, mode int) *AOTRec {
	r := ts.aotRec
	if r == nil {
		r = &AOTRec{}
		ts.aotRec = r
	}
	if len(r.recs) == 0 {
		r.stopped = 0
		if aotTimed(ts) != nil {
			r.stopped = aotClock()
		}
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

// Init says that the callee of the call is the __init__ of the new object obj,
// which the call returns in place of the callee's None.
func (r *AOTRec) Init(obj Value) { r.recs[len(r.recs)-1].init = obj }

// Of says that the call is one of the function object fn, for code that many of
// them can have: the function of a def or lambda in another function.
func (r *AOTRec) Of(fn *PyFunctionObject) *AOTRec {
	r.recs[len(r.recs)-1].of = fn
	return r
}

// Value writes v to register reg of the record.
func (r *AOTRec) Value(reg int, v Value) {
	r.regs = append(r.regs, aotRecReg{reg: reg, v: v})
}

// Cell says that c is the cell of the variable of register reg.
func (r *AOTRec) Cell(reg int, c *AOTCell) {
	r.regs = append(r.regs, aotRecReg{reg, AOTCellObject(c), true})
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

// Range writes to register reg of the record the range of the ints start, stop
// and step (step not zero), as AOTSetRange.
func (r *AOTRec) Range(ts *ThreadState, reg int, start, stop, step int64) {
	r.Value(reg, valueOf(make_range_object(ts, &PyRange_Type, MakeInt(start), MakeInt(stop), MakeInt(step))))
}

// ListIter writes to register reg of the record a new iterator of the list
// seq (AOTListIter).
func (r *AOTRec) ListIter(reg int, seq Value, index int64) { r.Value(reg, AOTListIter(seq, index)) }

// TupleIter writes to register reg of the record a new iterator of the
// tuple seq (AOTTupleIter).
func (r *AOTRec) TupleIter(reg int, seq Value, index int64) { r.Value(reg, AOTTupleIter(seq, index)) }

// aotRecKeep is the number of registers for which a thread keeps the memory
// of its deopt buffer.
const aotRecKeep = 1024

// clear empties the buffer.
func (r *AOTRec) clear() {
	if cap(r.regs) > aotRecKeep || cap(r.recs) > aotRecKeep {
		*r = AOTRec{}
		return
	}
	clear(r.regs)
	clear(r.recs)
	r.regs, r.recs = r.regs[:0], r.recs[:0]
}

// AOTMaterialize makes the frames of the records of the deopt buffer and
// runs them in the interpreter; see aotrt.Materialize.
//
// The interpreter would have run the calls of the chain in one
// _PyEval_EvalFrameDefault. Here each frame gets one of its own, one after
// the other: the callee's has returned when the caller's starts.
func AOTMaterialize(ts *ThreadState, fn *PyFunctionObject) Value {
	r := ts.aotRec
	if !r.complete(ts, fn != nil) {
		if r != nil {
			r.clear()
		}
		PyErr_SetString(ts, PyExc_SystemError, "compiled code stopped without the records of its calls")
		return NULL
	}
	n := len(r.recs)
	direct := fn == nil
	if at, cost := r.cost(); direct {
		aotStopped(ts, aotRecordFunction(ts, &r.recs[n-1]).funcCode, at, cost)
	} else {
		aotLeft(ts, fn.funcCode, at, cost)
	}
	var calls []aotRecord // set when one is of a class or an operator; the outermost first
	regs := r.regs
	for i := n - 1; i >= 0; i-- {
		rec := &r.recs[i]
		if fn == nil {
			fn = aotRecordFunction(ts, rec)
		}
		aotPushRecord(ts, fn, rec.pc, regs[rec.first:])
		regs, fn = regs[:rec.first], nil
		if calls == nil && (!rec.init.IsNULL() || rec.op != 0) {
			calls = make([]aotRecord, n)
		}
		if calls != nil {
			calls[n-1-i] = *rec
			rec.enter(ts)
		}
	}
	// The code that runs now can use the buffer.
	r.clear()
	frame := ts.currentFrame
	res := aotContinue(ts, frame, frame.instrPtr)
	for i := 1; i < n; i++ {
		frame = ts.currentFrame
		pc := frame.instrPtr
		if calls != nil {
			res = calls[n-1-i].result(ts, res)
		}
		if res.IsNULL() {
			res = AOTContinueError(ts, frame, pc)
			continue
		}
		frame.localsplus[_PyFrame_GetCode(frame).code[pc].A] = res
		res = aotContinue(ts, frame, pc+1)
	}
	if direct {
		aotResumed(ts)
	}
	return res
}

// AOTResume is AOTMaterialize for a chain whose outermost record is for frame,
// the current frame, which the interpreter goes on to run: it returns the
// instruction, or AOTLoopRaised.
func AOTResume(ts *ThreadState, frame *AOTFrame) int {
	r := ts.aotRec
	if !r.complete(ts, true) {
		if r != nil {
			r.clear()
		}
		PyErr_SetString(ts, PyExc_SystemError, "compiled code stopped without the records of its calls")
		return AOTLoopRaised
	}
	last := len(r.recs) - 1
	rec := r.recs[last]
	aotWriteRecord(frame, r.regs[rec.first:])
	frame.instrPtr = rec.pc
	clear(r.regs[rec.first:])
	clear(r.recs[last:])
	r.regs, r.recs = r.regs[:rec.first], r.recs[:last]
	if last == 0 {
		return rec.pc
	}
	rec.enter(ts)
	res := rec.result(ts, AOTMaterialize(ts, nil))
	if res.IsNULL() {
		return AOTLoopRaised
	}
	frame.localsplus[_PyFrame_GetCode(frame).code[rec.pc].A] = res
	return rec.pc + 1
}

// aotWriteRecord writes the registers regs of a record to frame, which has
// its cells. Those that are not among them become NULL.
func aotWriteRecord(frame *_PyInterpreterFrame, regs []aotRecReg) {
	kinds := _PyFrame_GetCode(frame).coLocalspluskinds
	for i, v := range frame.localsplus {
		switch {
		case i >= len(kinds) || kinds[i]&(CO_FAST_CELL|CO_FAST_FREE) == 0:
			frame.localsplus[i].O = nil
		case kinds[i]&CO_FAST_CELL != 0:
			PyCell_SET(asCell(v), NULL)
		}
	}
	for _, r := range regs {
		if !r.cell && r.reg < len(kinds) && kinds[r.reg]&CO_FAST_CELL != 0 {
			PyCell_SET(asCell(frame.localsplus[r.reg]), r.v)
		} else {
			frame.localsplus[r.reg] = r.v
		}
	}
}

// AOTMaterializeInit is AOTMaterialize for a chain whose outermost record is
// that of the __init__ of the new object obj, which it returns in place of
// None.
func AOTMaterializeInit(ts *ThreadState, fn *PyFunctionObject, obj Value) Value {
	return aotInitResult(ts, obj, AOTMaterialize(ts, fn))
}

// aotInitResult is the result of the call of a class for the result res of
// its __init__: the new object obj, or the TypeError of the caller for a
// result other than None (EXIT_INIT_CHECK). It is res when obj is NULL (no
// constructor).
//
// orochi: the frame of an inline call has the object (initObj), and its
// return does this. A frame that _PyEval_EvalFrameDefault runs alone returns
// what the function returns.
func aotInitResult(ts *ThreadState, obj, res Value) Value {
	if obj.IsNULL() || res.IsNULL() {
		return res
	}
	if !Is(res, Py_None) {
		PyErr_Format(ts, PyExc_TypeError, "__init__() should return None, not '%.200s'", Py_TYPE(res).TpName)
		return NULL
	}
	return obj
}

// complete reports whether r has the records of a chain of calls, the
// innermost before an instruction and the others at their calls, whose
// function objects are known; outer says that the outermost's is.
func (r *AOTRec) complete(ts *ThreadState, outer bool) bool {
	if r == nil || len(r.recs) == 0 {
		return false
	}
	last := len(r.recs) - 1
	for i := range r.recs {
		rec := &r.recs[i]
		if (rec.mode == aotRecBefore) != (i == 0) || !(outer && i == last) && aotRecordFunction(ts, rec) == nil {
			return false
		}
	}
	return true
}

// aotRecordFunction returns the function object of the call of rec: the one
// that the record says, or else the one that the check of the closure found. It
// is nil when no closure that was checked names the function.
func aotRecordFunction(ts *ThreadState, rec *aotRecord) *PyFunctionObject {
	if rec.of != nil {
		return rec.of
	}
	f := rec.fn
	if env := ts.aotEnv; env != nil && f.slot < len(env.funcs) {
		return env.funcs[f.slot].fn
	}
	return nil
}

// aotPushRecord pushes the frame of a call of fn at the instruction pc with
// the registers regs, as the interpreter has it there, and makes it the
// current frame. The registers that are not among them are NULL, but for the
// cells of the free variables, which are the function's; the register of a
// variable that is a cell has the contents of the cell, or the cell (Rec.Cell).
func aotPushRecord(ts *ThreadState, fn *PyFunctionObject, pc int, regs []aotRecReg) {
	code := fn.funcCode
	frame, fastFrame := _PyThreadState_PushFrameFast(ts, code.coFramesize)
	if !fastFrame {
		frame = _PyThreadState_PushFrame(ts, code.coFramesize)
	}
	_PyFrame_Initialize(ts, frame, fn, NULL, code, ts.currentFrame)
	for i := range frame.localsplus {
		frame.localsplus[i].O = nil
	}
	for _, r := range regs {
		if !r.cell {
			frame.localsplus[r.reg] = r.v
		}
	}
	_PyFrame_MakeCellsAndFreeVars(frame, code, fn)
	for _, r := range regs {
		if r.cell {
			frame.localsplus[r.reg] = r.v
		}
	}
	frame.instrPtr = pc
	ts.currentFrame = frame
	ts.pyRecursionRemaining--
}

// AOTMakeCells makes the cells of a frame that AOTPush has pushed; see
// aotrt.MakeCells.
func AOTMakeCells(frame *AOTFrame) {
	_PyFrame_MakeCellsAndFreeVars(frame, _PyFrame_GetCode(frame), cast[PyFunctionObject](frame.fFuncobj))
}

// aotRefused is the object of AOTRefused, which no Python code sees.
var aotRefused Object

// AOTRefused is what an Entry returns when it did nothing and the
// interpreter has to make the call.
var AOTRefused = Value{O: &aotRefused}

// aotIsRefused reports whether the result of an Entry is AOTRefused.
func aotIsRefused(v Value) bool { return v.O == &aotRefused }
