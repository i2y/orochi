package vm

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// The loops and starts of compiled code: the interpreter enters the Go code
// of a loop where a JUMP_BACKWARD goes back to the loop's header, and that of
// a start where a frame begins, in the frame that runs the code, whatever kind
// of code it is: a function, a generator, a module.
//
// Where compiled code can take a frame, the instruction in the code object's
// memory is a private one: code objects that are not compiled have none, so
// that the interpreter tests nothing for them.
//
// orochi: none of this is CPython's.

// AOTLoop is a compiled loop of a code object; see aotrt.Loop.
type AOTLoop struct {
	Header int
	Back   []int
	Enter  func(ts *ThreadState, frame *AOTFrame) int
}

// The results of AOTLoop.Enter and AOTFunc.Start that are not an instruction.
const (
	// AOTLoopRefused: the code did nothing.
	AOTLoopRefused = -1
	// AOTLoopRaised: the instruction at instrPtr raised.
	AOTLoopRaised = -2
)

// The private operations, after the one of instrumentation (opMonitoring).
// They stand in the instructions of a code object with compiled code while
// it is not instrumented. Every reader of its instructions sees those that
// they stand for (monitoringBaseInstructions).
const (
	// opJumpBackwardAOT is a JumpBackward to the header of a compiled loop: A
	// is its target, and B the index of the loop (aotCodeState.loops).
	opJumpBackwardAOT = bytecode.Op(bytecode.OpCount + 1 + iota)
	// opStartAOT is the Nop at the start of code with a compiled start.
	opStartAOT
)

// aotCodeState is what a code object with compiled code knows of it.
type aotCodeState struct {
	start aotLoopState
	loops []aotLoopState // in the order of AOTFunc.Loops
	// entry is the use of the calls by the interpreter, and direct that of the
	// calls by compiled code that has a frame.
	entry, direct aotUse
}

// aotLoopState is a compiled loop, or a compiled start, of a code object.
type aotLoopState struct {
	// enter is nil when there is no code.
	enter func(ts *ThreadState, frame *AOTFrame) int
	back  []int
	use   aotUse
	// trial compares the loop with the interpreter (aot_trial.go); nil when
	// none runs.
	trial *aotTrial
}

// uninstall puts the instructions back for which those of l stand in instrs.
func (l *aotLoopState) uninstall(instrs []bytecode.Instr) {
	for _, pc := range l.back {
		if instrs[pc].Op == opJumpBackwardAOT {
			instrs[pc].Op, instrs[pc].B = bytecode.OpJumpBackward, 0
		}
	}
}

// newAOTCodeState returns the state of the compiled code of co. A loop whose
// back edges are not those of the code is left out: the hash of the code says
// that there is none.
func newAOTCodeState(co *PyCodeObject) *aotCodeState {
	f := co.coAOT
	// No frame may have run the code yet, when its entry refuses the first call.
	instrs := co.instructions()
	st := &aotCodeState{loops: make([]aotLoopState, len(f.Loops))}
	st.entry.limit, st.direct.limit, st.start.use.limit = aotUseCount, aotUseCount, aotUseCount
	if co.coEntry == 1 {
		st.start.enter = f.Start
	}
	for i := range f.Loops {
		l := &f.Loops[i]
		back := slices.DeleteFunc(slices.Clone(l.Back), func(pc int) bool {
			return pc < 0 || pc >= len(instrs) || instrs[pc] != bytecode.Instr{Op: bytecode.OpJumpBackward, A: int32(l.Header)}
		})
		if len(back) != 0 {
			st.loops[i] = aotLoopState{enter: l.Enter, back: back, use: aotUse{limit: aotUseCount}}
		}
	}
	return st
}

// AOTIsModuleFrame reports whether the locals of frame are its globals.
func AOTIsModuleFrame(frame *AOTFrame) bool {
	return frame.fGlobals != nil && frame.fLocals == &frame.fGlobals.Object
}

// aotInstall puts the private operations for the compiled code of co into
// its instructions, which are the specialized ones, not instrumented.
func aotInstall(co *PyCodeObject) {
	if f := co.coAOT; f.Start == nil && len(f.Loops) == 0 {
		return
	}
	st := aotCodeStateOf(co)
	if st.start.enter != nil && !st.start.use.off {
		co.code[0].Op = opStartAOT
		co.coEntry = 0
	}
	for i := range st.loops {
		if l := &st.loops[i]; l.enter != nil && !l.use.off {
			for _, pc := range l.back {
				co.code[pc].Op, co.code[pc].B = opJumpBackwardAOT, int32(i)
			}
		}
	}
}

// aotUninstall is the inverse of aotInstall.
func aotUninstall(co *PyCodeObject) {
	st := co.coAOTState
	if st == nil {
		return
	}
	aotBaseInstructions(st, co.code)
	if st.start.enter != nil {
		co.coEntry = 1
	}
}

// aotBaseInstructions replaces the private operations in instrs, the
// instructions of a code object with the state st, by those that they stand
// for.
func aotBaseInstructions(st *aotCodeState, instrs []bytecode.Instr) {
	if instrs[0].Op == opStartAOT {
		instrs[0].Op = bytecode.OpNop
	}
	for i := range st.loops {
		st.loops[i].uninstall(instrs)
	}
}

// aotRunFrame runs the private operation at pc of frame, the current frame:
// the work of a JUMP_BACKWARD, and then the compiled code of the loop or of the
// start, if it takes the frame. It returns the instruction where the
// interpreter goes on, or -1 with an exception set, which the instruction at
// frame.instrPtr raised.
//
//go:noinline
func aotRunFrame(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject, pc int) int {
	in := code.code[pc]
	st := code.coAOTState
	l, next, way := &st.start, pc+1, aotWayStart
	if in.Op == opJumpBackwardAOT {
		way = int(in.B)
		l, next = &st.loops[way], int(in.A)
		if ts.evalBreaker() && _Py_HandlePendingStep(ts) != 0 {
			return -1
		}
	}
	// The pending work can have turned monitoring on, or switched the loop
	// off.
	if l.enter == nil || l.use.off || AOTNoEntry(ts) || !aotStackRoom() {
		return next
	}
	if f := frame.frameObj; f != nil {
		f.fLocalsWritten = false
	}
	// The compiled count of the C recursion is one more than the
	// interpreter's (aot.go).
	ts.cRecursionRemaining++
	var at int
	if l.use.count++; l.use.count < l.use.limit {
		at = aotRunLoop(ts, frame, l)
	} else {
		at = aotRunCounted(ts, frame, code, pc, l, way)
	}
	ts.cRecursionRemaining--
	switch at {
	case AOTLoopRefused:
		return next
	case AOTLoopRaised:
		return -1
	}
	return at
}

// AOTIsGlobals reports whether v is the dict of the globals of frame, a view or
// an iterator of it, or a module that has it: the values that compiled code can
// take the variables of the module from.
func AOTIsGlobals(frame *AOTFrame, v Value) bool {
	d := frame.fGlobals
	if d == nil || v.O == nil {
		return false
	}
	switch tp := Py_TYPE(v); tp {
	case &PyDict_Type:
		return v.O == &d.Object
	case &PyLong_Type, &PyFloat_Type, &PyUnicode_Type, &PyList_Type, &PyTuple_Type:
		return false
	case &PyDictKeys_Type, &PyDictValues_Type, &PyDictItems_Type:
		return cast[_PyDictViewObject](v.O).dvDict == d
	case &PyDictIterKey_Type, &PyDictIterValue_Type, &PyDictIterItem_Type, &PyDictRevIterKey_Type, &PyDictRevIterValue_Type, &PyDictRevIterItem_Type:
		return cast[dictiterobject](v.O).diDict == d
	case &PyEnum_Type:
		return AOTIsGlobals(frame, cast[enumobject](v.O).en_sit)
	case &PyZip_Type:
		return slices.ContainsFunc(aotZipSafe(v), func(it Value) bool { return AOTIsGlobals(frame, it) })
	default:
		for ; tp != nil; tp = tp.TpBase {
			if tp == &PyModule_Type {
				return asModule(v).mdDict == d
			}
		}
	}
	return false
}

// The iterators that AOTIterIs tells apart.
const (
	AOTIterAny = iota
	AOTIterKeys
	AOTIterValues
	AOTIterItems
	AOTIterSet
	AOTIterEnumerate
	AOTIterZip
	AOTIterReversed
	AOTIterDeque
)

// AOTIterIs reports whether v is an iterator of the given kind.
func AOTIterIs(v Value, kind int) bool {
	if v.O == nil {
		return false
	}
	tp := Py_TYPE(v)
	switch kind {
	case AOTIterAny:
		return true
	case AOTIterKeys:
		return tp == &PyDictIterKey_Type
	case AOTIterValues:
		return tp == &PyDictIterValue_Type
	case AOTIterItems:
		return tp == &PyDictIterItem_Type
	case AOTIterSet:
		return tp == &PySetIter_Type
	case AOTIterEnumerate:
		return tp == &PyEnum_Type
	case AOTIterZip:
		return tp == &PyZip_Type
	case AOTIterReversed:
		return tp == &PyListRevIter_Type
	case AOTIterDeque:
		return tp == &dequeiter_type
	}
	return false
}
