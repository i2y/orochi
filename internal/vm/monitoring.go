// Translates Python/instrumentation.c of CPython 3.14.6: sys.monitoring
// (PEP 669). orochi's bytecode is register based and has no RESUME or
// END_FOR/END_SEND instructions, so the instrumentation markers are private
// opcode values outside the marshaled bytecode format rather than CPython's
// one instrumented opcode per instruction. The observable events, callback
// arguments and error behavior are CPython's.

package vm

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

const (
	PY_MONITORING_EVENT_PY_START          = 0
	PY_MONITORING_EVENT_PY_RESUME         = 1
	PY_MONITORING_EVENT_PY_RETURN         = 2
	PY_MONITORING_EVENT_PY_YIELD          = 3
	PY_MONITORING_EVENT_CALL              = 4
	PY_MONITORING_EVENT_LINE              = 5
	PY_MONITORING_EVENT_INSTRUCTION       = 6
	PY_MONITORING_EVENT_JUMP              = 7
	PY_MONITORING_EVENT_BRANCH_LEFT       = 8
	PY_MONITORING_EVENT_BRANCH_RIGHT      = 9
	PY_MONITORING_EVENT_STOP_ITERATION    = 10
	PY_MONITORING_EVENT_RAISE             = 11
	PY_MONITORING_EVENT_EXCEPTION_HANDLED = 12
	PY_MONITORING_EVENT_PY_UNWIND         = 13
	PY_MONITORING_EVENT_PY_THROW          = 14
	PY_MONITORING_EVENT_RERAISE           = 15
	PY_MONITORING_EVENT_C_RETURN          = 16
	PY_MONITORING_EVENT_C_RAISE           = 17
	PY_MONITORING_EVENT_BRANCH            = 18
)

const (
	_PY_MONITORING_LOCAL_EVENTS     = 11
	_PY_MONITORING_UNGROUPED_EVENTS = 16
	_PY_MONITORING_EVENTS           = 19
	PY_MONITORING_TOOL_IDS          = 8

	PY_MONITORING_DEBUGGER_ID    = 0
	PY_MONITORING_COVERAGE_ID    = 1
	PY_MONITORING_PROFILER_ID    = 2
	PY_MONITORING_OPTIMIZER_ID   = 5
	PY_MONITORING_SYS_PROFILE_ID = 6
	PY_MONITORING_SYS_TRACE_ID   = 7
)

var monitoringEventNames = [_PY_MONITORING_EVENTS]string{
	PY_MONITORING_EVENT_PY_START:          "PY_START",
	PY_MONITORING_EVENT_PY_RESUME:         "PY_RESUME",
	PY_MONITORING_EVENT_PY_RETURN:         "PY_RETURN",
	PY_MONITORING_EVENT_PY_YIELD:          "PY_YIELD",
	PY_MONITORING_EVENT_CALL:              "CALL",
	PY_MONITORING_EVENT_LINE:              "LINE",
	PY_MONITORING_EVENT_INSTRUCTION:       "INSTRUCTION",
	PY_MONITORING_EVENT_JUMP:              "JUMP",
	PY_MONITORING_EVENT_BRANCH_LEFT:       "BRANCH_LEFT",
	PY_MONITORING_EVENT_BRANCH_RIGHT:      "BRANCH_RIGHT",
	PY_MONITORING_EVENT_STOP_ITERATION:    "STOP_ITERATION",
	PY_MONITORING_EVENT_RAISE:             "RAISE",
	PY_MONITORING_EVENT_EXCEPTION_HANDLED: "EXCEPTION_HANDLED",
	PY_MONITORING_EVENT_PY_UNWIND:         "PY_UNWIND",
	PY_MONITORING_EVENT_PY_THROW:          "PY_THROW",
	PY_MONITORING_EVENT_RERAISE:           "RERAISE",
	PY_MONITORING_EVENT_C_RETURN:          "C_RETURN",
	PY_MONITORING_EVENT_C_RAISE:           "C_RAISE",
	PY_MONITORING_EVENT_BRANCH:            "BRANCH",
}

// monitoringState is CPython's interpreter-state monitoring data.
type monitoringState struct {
	// tools is the global event-to-tools map. Only the ungrouped events
	// (0 through 15) have independent bits; C_RETURN and C_RAISE share CALL.
	tools [_PY_MONITORING_UNGROUPED_EVENTS]uint8
	// callables is monitoring_callables[tool][event].
	callables [PY_MONITORING_TOOL_IDS][_PY_MONITORING_EVENTS]Value
	toolNames [PY_MONITORING_TOOL_IDS]Value
	// toolVersions invalidates local event bits after clear_tool_id.
	toolVersions [PY_MONITORING_TOOL_IDS]uint32
	// version is orochi's counterpart of the high instrumentation version
	// bits. It is a simple counter: the low eval-breaker bits remain event bits.
	version uint32
	// restartVersion is the version of the last restart_events call.
	restartVersion uint32
	// active is set while any tool has events, global or local. It is
	// mirrored in every thread state (monitoringActive), and the code that
	// frame entries and calls may need to instrument is only looked at then.
	// When the last event goes away every instrumented code object returns to
	// its plain form and a program runs exactly as before the tools were used.
	active bool
	// instrumented lists the code objects that hold wrappers or local events,
	// so that they can be restored when monitoring goes off.
	instrumented []*PyCodeObject
}

const (
	monWrapEvent       = 1 << 0
	monWrapLine        = 1 << 1
	monWrapInstruction = 1 << 2
	// monWrapTrack keeps an otherwise event-free instruction in the driver
	// while LINE is active, so the previous instruction for CPython's
	// same-line suppression is exact.
	monWrapTrack = 1 << 3
	// monWrapAfterCall is on the instruction after a call whose result nothing
	// reads, or that is written to a local variable, while INSTRUCTION is
	// active: CPython has a POP_TOP or STORE_FAST on the line of the call,
	// where a trace function that the call has set sees the first opcode event.
	monWrapAfterCall = 1 << 4
)

// The values of a frame's monPending.
const (
	// monPendingInstruction: a call runs that is before an instruction with
	// monWrapAfterCall.
	monPendingInstruction = 1 << 0
	// monPendingRedirect: a callback has assigned f_lineno, so the frame goes on
	// at its instrPtr, with the registers of that instruction.
	monPendingRedirect = 1 << 1
	// monKeepRegisters: a callback runs while the instrPtr of the frame is not
	// the instruction that the frame goes on from, so the registers that are
	// dead at instrPtr stay (python_clear_dead_frame_registers).
	monKeepRegisters = 1 << 2
)

// opMonitoring is the private opcode of every instrumented instruction. It
// is deliberately outside the operations (bytecode.OpCount is its value):
// evalFast has no case for it and returns it to the driver, while the
// bytecode format, fingerprints and marshaling are unchanged. Its value is the
// one after the last operation so that the driver's switch, a jump table,
// dispatches it without a test of its own.
const opMonitoring = bytecode.Op(bytecode.OpCount)

// pyCodeMonitoring is CPython's _PyCoMonitoringData. orochi keeps the
// original generalized instruction in generic and the per-location DISABLE
// bits sparsely in disabled; keys are pc*32+event.
type pyCodeMonitoring struct {
	// localEvents is the event set each tool asked for locally.
	localEvents   [PY_MONITORING_TOOL_IDS]uint16
	localVersions [PY_MONITORING_TOOL_IDS]uint32
	// active is the union of the valid local and global tools for each
	// instrumented event.
	active [_PY_MONITORING_LOCAL_EVENTS]uint8
	// disabled holds the per-location tools whose callback returned DISABLE.
	disabled map[int]uint8
	// specialized is the uninstrumented runtime instruction array. generic
	// is its generalized form and the operand template of instrumented code.
	specialized []bytecode.Instr
	generic     []bytecode.Instr
	// wrappers is the per-instruction monWrap* mask, parallel to generic.
	wrappers []uint8
	// lineStarts is CPython's initialize_lines decision for each instruction.
	lineStarts []bool
	version    uint32
	inPlace    bool
	// registered is set while the code object is in monitoringState.instrumented.
	registered bool
}

// pendingInstruction returns monPendingInstruction for a call at pc that has
// monWrapAfterCall on the instruction after it, and else 0.
func (md *pyCodeMonitoring) pendingInstruction(pc int) uint8 {
	if pc+1 < len(md.wrappers) && md.wrappers[pc+1]&monWrapAfterCall != 0 {
		return monPendingInstruction
	}
	return 0
}

func (co *PyCodeObject) monitoring() *pyCodeMonitoring {
	if co.coMonitoring == nil {
		co.coMonitoring = &pyCodeMonitoring{}
	}
	return co.coMonitoring
}

func monitoringBit(v uint32) uint16 { return uint16(1) << v }

func monitoringPopcount(x int) int {
	n := 0
	for x != 0 {
		x &= x - 1
		n++
	}
	return n
}

func monitoringBitLength(x int) int {
	n := 0
	for x != 0 {
		x >>= 1
		n++
	}
	return n
}

// monitoringEventTools returns the tools of an instrumented event at pc,
// after the per-location DISABLE bits.
func monitoringEventTools(co *PyCodeObject, event, pc int) uint8 {
	md := co.coMonitoring
	if md == nil || event >= _PY_MONITORING_LOCAL_EVENTS {
		return 0
	}
	tools := md.active[event]
	if tools == 0 {
		return 0
	}
	return tools &^ md.disabled[pc*32+event]
}

// monitoringGlobalTools returns the tools of a non-instrumented event.
func monitoringGlobalTools(interp *Interpreter, event int) uint8 {
	if event < _PY_MONITORING_UNGROUPED_EVENTS {
		return interp.monitoring.tools[event]
	}
	if event == PY_MONITORING_EVENT_C_RETURN || event == PY_MONITORING_EVENT_C_RAISE {
		return interp.monitoring.tools[PY_MONITORING_EVENT_CALL]
	}
	return 0
}

// monitoringLine returns the line table entry of pc, or -1.
func monitoringLine(co *PyCodeObject, pc int) int32 {
	positions := co.positions()
	if pc < 0 || pc >= len(positions) {
		return -1
	}
	return positions[pc].Line
}

// initializeMonitoringLines translates initialize_lines for orochi's
// one-position-per-instruction table. The first NOP is orochi's RESUME.
func initializeMonitoringLines(co *PyCodeObject, instrs []bytecode.Instr) []bool {
	starts := make([]bool, len(instrs))
	currentLine := int32(-1)
	for pc, in := range instrs {
		line := monitoringLine(co, pc)
		// RESUME, END_FOR, END_SEND, END_ASYNC_FOR and POP_ITER cannot start
		// line events in CPython. orochi has only RESUME's initial NOP; the
		// others are parts of compound register instructions.
		if pc == 0 && in.Op == bytecode.OpNop {
			continue
		}
		if line >= 0 && line != currentLine {
			starts[pc] = true
		}
		// A no-line instruction breaks a run just as in initialize_lines:
		// cleanup paths often interleave NO_LOCATION instructions with several
		// disjoint occurrences of the same source line.
		currentLine = line
	}
	// Jump targets are line-event starts even when a linear scan did not
	// mark them: a backward edge can return to the head of a loop whose
	// line has not changed since the iterator was made.
	for pc, in := range instrs {
		if in.Op >= bytecode.Op(len(bytecode.OperandKinds)) {
			continue
		}
		for field, kind := range bytecode.OperandKinds[in.Op] {
			if kind != bytecode.OperandJump {
				continue
			}
			var target int32
			switch field {
			case 0:
				target = in.A
			case 1:
				target = in.B
			case 2:
				target = in.C
			}
			if target >= 0 && int(target) < len(instrs) && monitoringLine(co, int(target)) >= 0 {
				starts[target] = true
			}
		}
		_ = pc
	}
	// Exception-handler targets can start a line event for the same reason.
	for _, h := range co.coExceptiontable {
		if h.Target >= 0 && int(h.Target) < len(instrs) && monitoringLine(co, int(h.Target)) >= 0 {
			starts[h.Target] = true
		}
	}
	return starts
}

// monitoringEventForOp is orochi's counterpart of EVENT_FOR_OPCODE. Dynamic
// STOP_ITERATION shares the instruction with FOR_ITER or SEND in orochi, so
// those operations are forced into the driver when either event is active.
func monitoringEventForOp(op bytecode.Op) (int, bool) {
	switch op {
	case bytecode.OpReturn:
		return PY_MONITORING_EVENT_PY_RETURN, true
	case bytecode.OpYield:
		return PY_MONITORING_EVENT_PY_YIELD, true
	case bytecode.OpCall, bytecode.OpCallKw, bytecode.OpCallEx, bytecode.OpLoadSuperAttr:
		return PY_MONITORING_EVENT_CALL, true
	case bytecode.OpJump, bytecode.OpJumpBackward:
		return PY_MONITORING_EVENT_JUMP, true
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		return PY_MONITORING_EVENT_BRANCH_RIGHT, true
	case bytecode.OpForIter:
		return PY_MONITORING_EVENT_BRANCH_LEFT, true
	case bytecode.OpEndAsyncFor:
		return PY_MONITORING_EVENT_BRANCH_RIGHT, true
	}
	return -1, false
}

// updateActiveMonitors recomputes the valid global-or-local tools of co.
func updateActiveMonitors(interp *Interpreter, co *PyCodeObject, md *pyCodeMonitoring) {
	for event := 0; event < _PY_MONITORING_LOCAL_EVENTS; event++ {
		tools := interp.monitoring.tools[event]
		for tool := 0; tool < PY_MONITORING_TOOL_IDS; tool++ {
			if md.localEvents[tool]&uint16(1<<event) != 0 && md.localVersions[tool] == interp.monitoring.toolVersions[tool] {
				tools |= 1 << tool
			}
		}
		md.active[event] = tools
	}
}

// monitoringDropsResult reports whether the instruction at pc is a call whose
// result is not in live, the registers that are read after it. jump is the last
// conditional jump before it that goes to the instruction after it, or -1.
func monitoringDropsResult(co *PyCodeObject, instrs []bytecode.Instr, pc int, live []uint64, jump int) bool {
	in := &instrs[pc]
	switch in.Op {
	case bytecode.OpCall, bytecode.OpCallKw, bytecode.OpCallEx:
	default:
		if !isCallSpecializedOp(in.Op) {
			return false
		}
	}
	if int(in.A) < co.coNlocalsplus {
		return true
	}
	if jumpBitSet(live, int(in.A)) {
		return false
	}
	if jump < 0 {
		return true
	}
	// In a statement like a and f() the jump of the first operand, whose
	// position is that of the whole expression, goes behind the call. The
	// POP_TOP that both ways reach has no line in CPython.
	positions := co.positions()
	call, whole := positions[pc], positions[jump]
	return whole.Line > call.Line || whole.Line == call.Line && whole.Col > call.Col ||
		whole.EndLine < call.EndLine || whole.EndLine == call.EndLine && whole.EndCol < call.EndCol
}

// isCallSpecializedOp reports whether op is one of the forms that the call
// sites take at run time (the loader's rules do not make them).
func isCallSpecializedOp(op bytecode.Op) bool {
	return op == bytecode.OpCallPySimple || op == bytecode.OpCallLen || op == bytecode.OpCallNative
}

// restoreCodeInstructions returns co.code to the form it has with no
// instrumentation: the generic instructions, the call sites in the forms
// that they have taken, and then the loader's pass over them (the fusions that
// instrumentation takes out, so that no instruction runs the one after it).
func restoreCodeInstructions(co *PyCodeObject, md *pyCodeMonitoring) {
	if !md.inPlace {
		return
	}
	for pc := range co.code {
		in := md.generic[pc]
		op := co.code[pc].Op
		if md.wrappers[pc] != 0 {
			op = md.specialized[pc].Op
		}
		if isCallSpecializedOp(op) {
			in.Op = op
		}
		co.code[pc] = in
	}
	bytecode.Specialize(co.code, co.coExceptiontable)
	md.inPlace = false
	md.wrappers = nil
	md.specialized = nil
}

// updateCodeInstrumentation makes or deinstruments co's executable array for
// the interpreter's current monitoring state. Like CPython, it mutates the
// instruction words in place, so frames that already cached the slice see the
// change. Instr contains no pointers, so these writes have no write-barrier
// or GC-shape implications. An instrumented code object holds no fused or
// constant-operand forms, which would skip the instruction that carries an
// event; its call sites keep the forms they have taken.
func updateCodeInstrumentation(interp *Interpreter, co *PyCodeObject) {
	if co.coFlags&CO_NO_MONITORING_EVENTS != 0 {
		return
	}
	// The instrumentation is made over the specialized instructions.
	codeReady(co)
	md := co.monitoring()
	updateActiveMonitors(interp, co, md)
	if interp.monitoring.restartVersion >= md.version && md.disabled != nil {
		clear(md.disabled)
	}

	restoreCodeInstructions(co, md)
	md.generic = bytecode.Generalize(co.code)
	if len(md.lineStarts) != len(md.generic) {
		md.lineStarts = initializeMonitoringLines(co, md.generic)
	}

	wrap := make([]uint8, len(md.generic))
	lineActive := md.active[PY_MONITORING_EVENT_LINE] != 0
	instructionActive := md.active[PY_MONITORING_EVENT_INSTRUCTION] != 0
	any := false
	var liveIn [][]uint64
	var jumpTo []int // the last conditional jump to an instruction, plus one
	if instructionActive {
		liveIn = jumpLiveInRegisters(co, true)
		jumpTo = make([]int, len(md.generic)+1)
	}
	for pc, in := range md.generic {
		if pc == 0 && in.Op == bytecode.OpNop {
			continue
		}
		if lineActive {
			wrap[pc] |= monWrapTrack
			if md.lineStarts[pc] {
				wrap[pc] |= monWrapLine
			}
		}
		if instructionActive {
			wrap[pc] |= monWrapInstruction
			if pc != 0 && monitoringDropsResult(co, md.generic, pc-1, liveIn[pc], jumpTo[pc]-1) {
				wrap[pc] |= monWrapAfterCall
			}
			switch in.Op {
			case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
				if to := int(in.B); to >= 0 && to < len(jumpTo) {
					jumpTo[to] = pc + 1
				}
			}
		}
		if event, ok := monitoringEventForOp(in.Op); ok && md.active[event] != 0 {
			// A backward OpJump is JUMP_BACKWARD_NO_INTERRUPT (the yield from
			// and await loops), which has no JUMP event in CPython.
			if !(in.Op == bytecode.OpJump && int(in.A) <= pc) {
				wrap[pc] |= monWrapEvent
			}
		}
		// A conditional branch needs the driver for both directions: the
		// taken edge is BRANCH_RIGHT and CPython's NOT_TAKEN fall-through is
		// BRANCH_LEFT. Iteration likewise has a successful BRANCH_LEFT edge
		// and the loop-exit BRANCH_RIGHT edge that CPython gives POP_ITER.
		switch in.Op {
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			if md.active[PY_MONITORING_EVENT_BRANCH_LEFT] != 0 {
				wrap[pc] |= monWrapEvent
			}
		case bytecode.OpForIter:
			if md.active[PY_MONITORING_EVENT_BRANCH_RIGHT] != 0 || md.active[PY_MONITORING_EVENT_STOP_ITERATION] != 0 {
				wrap[pc] |= monWrapEvent
			}
		case bytecode.OpSend:
			if md.active[PY_MONITORING_EVENT_STOP_ITERATION] != 0 {
				wrap[pc] |= monWrapEvent
			}
		}
		if wrap[pc] != 0 {
			any = true
		}
	}

	if any {
		md.specialized = slices.Clone(co.code)
		for pc := range co.code {
			in := md.generic[pc]
			if wrap[pc] != 0 {
				in.Op = opMonitoring
			} else if isCallSpecializedOp(co.code[pc].Op) {
				in.Op = co.code[pc].Op
			}
			co.code[pc] = in
		}
		md.inPlace = true
		md.wrappers = wrap
	}
	monitoringRegisterCode(interp, co, md)
	md.version = interp.monitoring.version
}

// monitoringRegisterCode records co as holding instrumentation or local events.
func monitoringRegisterCode(interp *Interpreter, co *PyCodeObject, md *pyCodeMonitoring) {
	if md.registered || (!md.inPlace && !monitoringHasLocalEvents(interp, md)) {
		return
	}
	md.registered = true
	interp.monitoring.instrumented = append(interp.monitoring.instrumented, co)
}

// monitoringHasLocalEvents reports whether md holds local events that the
// tools still own.
func monitoringHasLocalEvents(interp *Interpreter, md *pyCodeMonitoring) bool {
	for tool := range md.localEvents {
		if md.localEvents[tool] != 0 && md.localVersions[tool] == interp.monitoring.toolVersions[tool] {
			return true
		}
	}
	return false
}

// ensureCodeInstrumentation lazily instruments non-running code at a frame
// entry. Executing code is updated eagerly when an event set changes.
func ensureCodeInstrumentation(interp *Interpreter, co *PyCodeObject) {
	md := co.coMonitoring
	if md == nil || md.version != interp.monitoring.version {
		updateCodeInstrumentation(interp, co)
	}
}

// instrumentExecutingCode updates every code object on every thread's frame
// chain. Python's GIL already stops the other threads while this runs. When
// monitoring has just come on, the states that earlier frames left in the
// frames that run now are dropped.
func instrumentExecutingCode(interp *Interpreter, fresh bool) {
	HEAD_LOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		for frame := t.currentFrame; frame != nil; frame = frame.previous {
			if Py_IS_TYPE(frame.fExecutable, &PyCode_Type) {
				co := asCode(frame.fExecutable)
				if md := co.coMonitoring; fresh || md == nil || !md.inPlace {
					frame.monPending &= monPendingRedirect | monKeepRegisters // the rest is of an earlier use of the frame
				}
				updateCodeInstrumentation(interp, co)
				// The event after a call is only for a call that runs now: one
				// that has ended while the tool was off has none left, and the
				// frame may come to the instruction after it on another way.
				frame.monPending &^= monPendingInstruction
				if md := co.coMonitoring; md != nil {
					frame.monPending |= md.pendingInstruction(frame.instrPtr)
				}
				if fresh {
					// The instruction that runs now (the call that turned the
					// tool on) is the previous instruction of the next one.
					frame.monLine = monitoringLine(co, frame.instrPtr)
				}
			}
		}
	}
	HEAD_UNLOCK(interp)
}

// monitoringAnyEvents reports whether a tool has global events, or local
// events on a code object that has not been deleted.
func monitoringAnyEvents(interp *Interpreter) bool {
	for _, tools := range interp.monitoring.tools {
		if tools != 0 {
			return true
		}
	}
	for _, co := range interp.monitoring.instrumented {
		if monitoringHasLocalEvents(interp, co.coMonitoring) {
			return true
		}
	}
	return false
}

// monitoringDeinstrumentAll restores every instrumented code object, once no
// tool has events.
func monitoringDeinstrumentAll(interp *Interpreter) {
	for _, co := range interp.monitoring.instrumented {
		md := co.coMonitoring
		restoreCodeInstructions(co, md)
		md.active = [_PY_MONITORING_LOCAL_EVENTS]uint8{}
		md.disabled = nil
		md.version = 0
		md.registered = false
	}
	clear(interp.monitoring.instrumented)
	interp.monitoring.instrumented = interp.monitoring.instrumented[:0]
}

// monitoringSetActive publishes whether monitoring is on to every thread.
func monitoringSetActive(interp *Interpreter, on bool) {
	interp.monitoring.active = on
	HEAD_LOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		t.setMonitoringActive(on)
		if !on {
			t.monLinesFired = nil
		}
	}
	HEAD_UNLOCK(interp)
}

// monitoringVersionChanged publishes a new instrumentation version after an
// event set or a tool changed. While some tool has events, frame entries and
// Python calls leave evalFast until their code object has been updated (the
// thread flag, which CPython's version in eval_breaker stands for); when none
// has, the instrumented code is restored and the flag cleared, so that a
// program runs as it did before any tool was used.
func monitoringVersionChanged(ts *ThreadState) {
	interp := ts.interp
	interp.monitoring.version++
	if interp.monitoring.version == 0 {
		interp.monitoring.version++
	}
	was := interp.monitoring.active
	now := monitoringAnyEvents(interp)
	if !now {
		if was {
			monitoringDeinstrumentAll(interp)
			monitoringSetActive(interp, false)
		}
		return
	}
	fresh := !was
	if fresh {
		monitoringSetActive(interp, true)
	}
	instrumentExecutingCode(interp, fresh)
}

// monitoringToolsForLocation is the tool mask before callbacks of event at
// pc. Exception and other non-instrumented events are global.
func monitoringToolsForLocation(ts *ThreadState, co *PyCodeObject, event, pc int) uint8 {
	if event < _PY_MONITORING_LOCAL_EVENTS {
		return monitoringEventTools(co, event, pc)
	}
	if event == PY_MONITORING_EVENT_C_RETURN || event == PY_MONITORING_EVENT_C_RAISE {
		return monitoringEventTools(co, PY_MONITORING_EVENT_CALL, pc)
	}
	return monitoringGlobalTools(ts.interp, event)
}

func monitoringOffset(pc int) Value { return MakeInt(int64(pc * 2)) }

// monitoringDISABLE and monitoringMISSING are CPython's singleton objects
// (_PyInstrumentation_DISABLE and _PyInstrumentation_MISSING, instances of
// object shared by the interpreters).
var (
	monitoringDISABLEObject = Object{ObType: &PyBaseObject_Type}
	monitoringMISSINGObject = Object{ObType: &PyBaseObject_Type}
	monitoringDISABLE       = Value{O: &monitoringDISABLEObject}
	monitoringMISSING       = Value{O: &monitoringMISSINGObject}
)

// callOneMonitoring invokes one callback with CPython's tracing recursion
// guard and what_event. It returns 1 for DISABLE, 0 for another result and
// -1 for an exception.
func callOneMonitoring(ts *ThreadState, tool, event int, args []Value) int {
	oldWhat := ts.whatEvent
	ts.whatEvent = event
	ts.tracing++
	if tool == PY_MONITORING_SYS_PROFILE_ID || tool == PY_MONITORING_SYS_TRACE_ID {
		res := callLegacyMonitoring(ts, tool, event, args)
		ts.tracing--
		ts.whatEvent = oldWhat
		return res
	}
	callable := ts.interp.monitoring.callables[tool][event]
	if callable.IsNULL() {
		ts.tracing--
		ts.whatEvent = oldWhat
		return 0
	}
	res := vectorcallStack(ts, callable, args, nil)
	ts.tracing--
	ts.whatEvent = oldWhat
	if res.IsNULL() {
		return -1
	}
	if Is(res, monitoringDISABLE) {
		return 1
	}
	return 0
}

// monitoringFire calls the callbacks of event. pc is an instruction index;
// the public offsets are two bytes per orochi instruction, like f_lasti and
// co_lines. args are the event-specific objects after code and offset.
func monitoringFire(ts *ThreadState, frame *_PyInterpreterFrame, event, pc int, eventArgs ...Value) int {
	if ts.tracing != 0 {
		return 0
	}
	co := asCode(frame.fExecutable)
	tools := monitoringToolsForLocation(ts, co, event, pc)
	if tools == 0 {
		return 0
	}
	var args []Value
	if event == PY_MONITORING_EVENT_LINE {
		args = make([]Value, 1, 2)
		args[0] = co.value()
		args = append(args, eventArgs...)
	} else {
		args = make([]Value, 2, 2+len(eventArgs))
		args[0] = co.value()
		args[1] = monitoringOffset(pc)
		args = append(args, eventArgs...)
	}
	oldFrame := ts.whatFrame
	ts.whatFrame = frame
	defer func() {
		ts.whatFrame = oldFrame
		if f := frame.frameObj; f != nil && f.fLineno > 0 {
			// A callback has assigned f_lineno. The line holds until the
			// callbacks end, and then the frame has that of its instruction
			// again.
			f.fLineno = 0
		}
	}()
	for tools != 0 {
		tool := 7
		for tools&(1<<tool) == 0 {
			tool--
		}
		tools &^= 1 << tool
		res := callOneMonitoring(ts, tool, event, args)
		if res < 0 {
			return -1
		}
		if res > 0 {
			if event >= _PY_MONITORING_LOCAL_EVENTS {
				PyErr_Format(ts, PyExc_ValueError, "Cannot disable %s events. Callback removed.", monitoringEventNames[event])
				ts.interp.monitoring.callables[tool][event] = NULL
				return -1
			}
			md := co.monitoring()
			if md.disabled == nil {
				md.disabled = make(map[int]uint8)
			}
			md.disabled[pc*32+event] |= 1 << tool
		}
	}
	return 0
}

// monitoringFireProtected fires an event while an exception is being raised
// or handled. If the callbacks do not themselves fail, the original exception
// is restored, as call_instrumentation_vector_protected does.
func monitoringFireProtected(ts *ThreadState, frame *_PyInterpreterFrame, event, pc int, eventArgs ...Value) int {
	exc := PyErr_GetRaisedException(ts)
	err := monitoringFire(ts, frame, event, pc, eventArgs...)
	if err == 0 {
		PyErr_SetRaisedException(ts, exc)
	}
	return err
}

// monitoringJump fires a jump or branch event and returns the destination,
// which a callback may have changed by assigning f_lineno. When a callback
// raised, the result is ^pc, where pc is the instruction that the exception
// comes at: the jump, or the one that the callback has jumped to before it
// raised, as the registers are the ones for it.
func monitoringJump(ts *ThreadState, frame *_PyInterpreterFrame, event, src, dest int) int {
	if ts.tracing != 0 {
		return dest
	}
	co := asCode(frame.fExecutable)
	before := frame.instrPtr
	failed := monitoringFire(ts, frame, event, src, monitoringOffset(dest)) != 0
	redirected := monitoringRedirected(frame)
	if failed {
		at := src
		if redirected {
			at = frame.instrPtr
		}
		monitoringNotRun(co, frame.localsplus, at)
		return ^at
	}
	if !redirected || frame.instrPtr == before && (dest == before || isPlainJump(monitoringBaseOp(co, before))) {
		// Where the callback has jumped to the instruction that jumps, it goes
		// where that one goes. (A conditional jump and the like run again: the
		// registers are what they were before it.)
		return dest
	}
	return frame.instrPtr
}

// isPlainJump reports whether op is a jump that depends on nothing.
func isPlainJump(op bytecode.Op) bool { return op == bytecode.OpJump || op == bytecode.OpJumpBackward }

// monitoringRedirected reports whether a callback has assigned f_lineno in the
// event that has just ended, and forgets it.
func monitoringRedirected(frame *_PyInterpreterFrame) bool {
	redirected := frame.monPending&monPendingRedirect != 0
	frame.monPending &^= monPendingRedirect
	return redirected
}

// monitoringFrameEntry performs orochi's RESUME analogue: updates lazy
// instrumentation and fires PY_START or PY_RESUME. It returns the pc to use
// and whether an exception is pending.
func monitoringFrameEntry(ts *ThreadState, frame *_PyInterpreterFrame, pc int) (int, bool) {
	co := asCode(frame.fExecutable)
	ensureCodeInstrumentation(ts.interp, co)
	at := -1
	if pc == 0 {
		// A new frame (or the first resumption of a generator): whatever
		// state the frame struct held belongs to its previous use.
		// CPython does not fire the line event of the instruction after RESUME
		// when it is on RESUME's own line (an empty module, "def f(): pass")
		// unless RESUME is instrumented, that is, unless a tool has PY_START.
		frame.monLine = -1
		frame.monPending = 0
		if monitoringEventTools(co, PY_MONITORING_EVENT_PY_START, 0) == 0 {
			frame.monLine = monitoringLine(co, 0)
		}
		if ts.monLinesFired != nil {
			delete(ts.monLinesFired, frame)
		}
		at = 0
	} else if pc > 0 && pc <= len(co.code) && monitoringBaseOp(co, pc-1) == bytecode.OpYield {
		at = pc - 1
		frame.monPending = 0
	}
	if at < 0 {
		return pc, false
	}
	event := PY_MONITORING_EVENT_PY_START
	if at != 0 {
		event = PY_MONITORING_EVENT_PY_RESUME
	}
	if monitoringEventTools(co, event, at) == 0 {
		return pc, false
	}
	oldInstr := frame.instrPtr
	// CPython's RESUME after a YIELD_VALUE has the location of the yield, so
	// the frame reports the yield's line (f_lineno) while the event runs. The
	// event's offset is the resumption point, which in orochi's register
	// bytecode is pc.
	frame.instrPtr = at
	firePC := at
	if event == PY_MONITORING_EVENT_PY_RESUME {
		firePC = pc
	}
	failed := monitoringFire(ts, frame, event, firePC) != 0
	redirected := monitoringRedirected(frame)
	if failed {
		monitoringNotRun(co, frame.localsplus, frame.instrPtr)
	}
	if failed || redirected {
		return frame.instrPtr, failed
	}
	frame.instrPtr = oldInstr
	return pc, false
}

/* --- sys.monitoring's module object ------------------------------------- */

func monitoringArgError(ts *ThreadState, name string, want, got int) Value {
	return PyErr_Format(ts, PyExc_TypeError, "%s expected %d arguments, got %d", name, want, got)
}

func monitoringIntArg(ts *ThreadState, v Value) (int, bool) {
	x := PyLong_AsLong(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return 0, false
	}
	return int(x), true
}

func monitoringCheckTool(ts *ThreadState, tool int) bool {
	if tool < 0 || tool >= PY_MONITORING_SYS_PROFILE_ID {
		PyErr_Format(ts, PyExc_ValueError, "invalid tool %d (must be between 0 and 5)", tool)
		return false
	}
	return true
}

func monitoring_use_tool_id(ts *ThreadState, module Value, args []Value) Value {
	if len(args) != 2 {
		return monitoringArgError(ts, "use_tool_id", 2, len(args))
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok {
		return NULL
	}
	if !monitoringCheckTool(ts, tool) {
		return NULL
	}
	name := args[1]
	if !PyUnicode_Check(name) {
		PyErr_SetString(ts, PyExc_ValueError, "tool name must be a str")
		return NULL
	}
	interp := ts.interp
	if !interp.monitoring.toolNames[tool].IsNULL() {
		PyErr_Format(ts, PyExc_ValueError, "tool %d is already in use", tool)
		return NULL
	}
	interp.monitoring.toolNames[tool] = name
	return Py_None
}

// monitoringClearTool is _PyMonitoring_ClearToolId.
func monitoringClearTool(ts *ThreadState, tool int) {
	interp := ts.interp
	for event := 0; event < _PY_MONITORING_EVENTS; event++ {
		_PyMonitoring_RegisterCallback(ts, tool, event, NULL)
	}
	for event := 0; event < _PY_MONITORING_UNGROUPED_EVENTS; event++ {
		interp.monitoring.tools[event] &^= 1 << tool
	}
	interp.monitoring.toolVersions[tool]++
	monitoringVersionChanged(ts)
}

func monitoring_clear_tool_id(ts *ThreadState, module Value, args []Value) Value {
	if len(args) != 1 {
		return monitoringArgError(ts, "clear_tool_id", 1, len(args))
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok || !monitoringCheckTool(ts, tool) {
		return NULL
	}
	if !ts.interp.monitoring.toolNames[tool].IsNULL() {
		monitoringClearTool(ts, tool)
	}
	return Py_None
}

func monitoring_free_tool_id(ts *ThreadState, module Value, args []Value) Value {
	if len(args) != 1 {
		return monitoringArgError(ts, "free_tool_id", 1, len(args))
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok || !monitoringCheckTool(ts, tool) {
		return NULL
	}
	if !ts.interp.monitoring.toolNames[tool].IsNULL() {
		monitoringClearTool(ts, tool)
	}
	ts.interp.monitoring.toolNames[tool] = NULL
	return Py_None
}

func monitoring_get_tool(ts *ThreadState, module Value, args []Value) Value {
	if len(args) != 1 {
		return monitoringArgError(ts, "get_tool", 1, len(args))
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok || !monitoringCheckTool(ts, tool) {
		return NULL
	}
	name := ts.interp.monitoring.toolNames[tool]
	if name.IsNULL() {
		return Py_None
	}
	return name
}

func monitoring_register_callback(ts *ThreadState, module Value, args []Value) Value {
	if len(args) != 3 {
		return monitoringArgError(ts, "register_callback", 3, len(args))
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok || !monitoringCheckTool(ts, tool) {
		return NULL
	}
	event, ok := monitoringIntArg(ts, args[1])
	if !ok {
		return NULL
	}
	if monitoringPopcount(event) != 1 {
		PyErr_SetString(ts, PyExc_ValueError, "The callback can only be set for one event at a time")
		return NULL
	}
	eventID := monitoringBitLength(event) - 1
	if eventID < 0 || eventID >= _PY_MONITORING_EVENTS {
		PyErr_Format(ts, PyExc_ValueError, "invalid event %d", event)
		return NULL
	}
	if PySys_Audit(ts, "sys.monitoring.register_callback", args[2]) < 0 {
		return NULL
	}
	fn := args[2]
	if Is(fn, Py_None) {
		fn = NULL
	}
	fn = _PyMonitoring_RegisterCallback(ts, tool, eventID, fn)
	if fn.IsNULL() {
		return Py_None
	}
	return fn
}

/* Handle legacy BRANCH event */

// _PyLegacyBranchEventHandler wraps the callback of the BRANCH event for one
// of BRANCH_LEFT and BRANCH_RIGHT.
type _PyLegacyBranchEventHandler struct {
	Object
	handler Value
}

var _PyLegacyBranchEventHandler_Type TypeObject

func asLegacyBranchEventHandler(op Value) *_PyLegacyBranchEventHandler {
	return cast[_PyLegacyBranchEventHandler](op.O)
}

func init() {
	_PyLegacyBranchEventHandler_Type = TypeObject{
		TpName:      "sys.monitoring.branch_event_handler",
		TpBasicsize: 48,
		TpCall:      branch_handler_vectorcall,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_HAVE_VECTORCALL | Py_TPFLAGS_DISALLOW_INSTANTIATION,
	}
	registerStaticType(&_PyLegacyBranchEventHandler_Type)
}

// monitoringIsInstrumented is is_instrumented for the branch at pc, whose own
// event is the one that CPython reports from the branch itself: BRANCH_LEFT for
// FOR_ITER (POP_ITER reports the other one) and BRANCH_RIGHT for a conditional
// jump (NOT_TAKEN reports the other one). The line event of a statement is at
// the FOR_ITER, but before a conditional jump, at the load of its operand.
func monitoringIsInstrumented(co *PyCodeObject, pc int) bool {
	md := co.coMonitoring
	if md == nil || !md.inPlace || pc < 0 || pc >= len(md.generic) {
		return false
	}
	if md.generic[pc].Op == bytecode.OpForIter && md.lineStarts[pc] && monitoringEventTools(co, PY_MONITORING_EVENT_LINE, pc) != 0 ||
		monitoringEventTools(co, PY_MONITORING_EVENT_INSTRUCTION, pc) != 0 {
		return true
	}
	event := PY_MONITORING_EVENT_BRANCH_RIGHT
	switch md.generic[pc].Op {
	case bytecode.OpForIter:
		event = PY_MONITORING_EVENT_BRANCH_LEFT
	case bytecode.OpSend:
		// The END_SEND of an async for loop has no event of its own.
		return false
	}
	return monitoringEventTools(co, event, pc) != 0
}

func branch_handler_vectorcall(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	self := asLegacyBranchEventHandler(op)
	code := asCode(args[0])
	offset, _ := longValue(args[1])
	pc := int(offset / 2)
	if !monitoringIsInstrumented(code, pc) {
		/* Already disabled */
		return monitoringDISABLE
	}
	// orochi: C goes on, after a DISABLE, to remove the tool from the other
	// instruction of the branch, but never does so: it compares the opcode, one
	// of the instrumented ones, with FOR_ITER and the plain conditional jumps.
	return PyObject_Vectorcall(ts, self.handler, args, kwnames)
}

func make_branch_handler(handler Value) Value {
	callback := &_PyLegacyBranchEventHandler{handler: handler}
	callback.ObType = &_PyLegacyBranchEventHandler_Type
	return valueOf(callback)
}

// _PyMonitoring_RegisterCallback makes obj (NULL for none) the callback of the
// tool for the event, and returns the one before it, or NULL.
func _PyMonitoring_RegisterCallback(ts *ThreadState, toolID, eventID int, obj Value) Value {
	callables := &ts.interp.monitoring.callables[toolID]
	var res Value
	if eventID == PY_MONITORING_EVENT_BRANCH {
		var left, right Value
		if !obj.IsNULL() {
			right = make_branch_handler(obj)
			left = make_branch_handler(obj)
		}
		callables[PY_MONITORING_EVENT_BRANCH_RIGHT] = right
		res = callables[PY_MONITORING_EVENT_BRANCH_LEFT]
		callables[PY_MONITORING_EVENT_BRANCH_LEFT] = left
	} else {
		res = callables[eventID]
		callables[eventID] = obj
	}
	if !res.IsNULL() && Py_IS_TYPE(res, &_PyLegacyBranchEventHandler_Type) {
		res = asLegacyBranchEventHandler(res).handler
	}
	return res
}

func monitoringGetEvents(interp *Interpreter, tool int) int {
	events := 0
	for event := 0; event < _PY_MONITORING_UNGROUPED_EVENTS; event++ {
		if interp.monitoring.tools[event]&(1<<tool) != 0 {
			events |= 1 << event
		}
	}
	return events
}

func monitoring_get_events(ts *ThreadState, module Value, args []Value) Value {
	if len(args) != 1 {
		return monitoringArgError(ts, "get_events", 1, len(args))
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok || !monitoringCheckTool(ts, tool) {
		return NULL
	}
	return MakeInt(int64(monitoringGetEvents(ts.interp, tool)))
}

func monitoringCheckEventSet(ts *ThreadState, eventSet int, local bool) (int, bool) {
	const cReturnEvents = (1 << PY_MONITORING_EVENT_C_RETURN) | (1 << PY_MONITORING_EVENT_C_RAISE)
	const cCallEvents = (1 << PY_MONITORING_EVENT_CALL) | cReturnEvents
	if !local && (eventSet < 0 || eventSet >= 1<<_PY_MONITORING_EVENTS) {
		PyErr_Format(ts, PyExc_ValueError, "invalid event set 0x%x", uint32(eventSet))
		return 0, false
	}
	if eventSet&cReturnEvents != 0 && eventSet&cCallEvents != cCallEvents {
		PyErr_SetString(ts, PyExc_ValueError, "cannot set C_RETURN or C_RAISE events independently")
		return 0, false
	}
	eventSet &^= cReturnEvents
	if eventSet&(1<<PY_MONITORING_EVENT_BRANCH) != 0 {
		eventSet &^= 1 << PY_MONITORING_EVENT_BRANCH
		eventSet |= (1 << PY_MONITORING_EVENT_BRANCH_RIGHT) | (1 << PY_MONITORING_EVENT_BRANCH_LEFT)
	}
	// The local events are checked after BRANCH, which is none, has become the
	// two events that it stands for.
	if local && (eventSet < 0 || eventSet >= 1<<_PY_MONITORING_LOCAL_EVENTS) {
		PyErr_Format(ts, PyExc_ValueError, "invalid local event set 0x%x", uint32(eventSet))
		return 0, false
	}
	return eventSet, true
}

func monitoringSetEvents(ts *ThreadState, tool, eventSet int) {
	for event := 0; event < _PY_MONITORING_UNGROUPED_EVENTS; event++ {
		if eventSet&(1<<event) != 0 {
			ts.interp.monitoring.tools[event] |= 1 << tool
		} else {
			ts.interp.monitoring.tools[event] &^= 1 << tool
		}
	}
	monitoringVersionChanged(ts)
}

func monitoring_set_events(ts *ThreadState, module Value, args []Value) Value {
	if len(args) != 2 {
		return monitoringArgError(ts, "set_events", 2, len(args))
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok || !monitoringCheckTool(ts, tool) {
		return NULL
	}
	eventSet, ok := monitoringIntArg(ts, args[1])
	if !ok {
		return NULL
	}
	eventSet, ok = monitoringCheckEventSet(ts, eventSet, false)
	if !ok {
		return NULL
	}
	if ts.interp.monitoring.toolNames[tool].IsNULL() {
		PyErr_Format(ts, PyExc_ValueError, "tool %d is not in use", tool)
		return NULL
	}
	monitoringSetEvents(ts, tool, eventSet)
	return Py_None
}

func monitoring_get_local_events(ts *ThreadState, module Value, args []Value) Value {
	if len(args) != 2 {
		return monitoringArgError(ts, "get_local_events", 2, len(args))
	}
	if !PyCode_Check(args[1]) {
		PyErr_SetString(ts, PyExc_TypeError, "code must be a code object")
		return NULL
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok || !monitoringCheckTool(ts, tool) {
		return NULL
	}
	co := asCode(args[1])
	if co.coMonitoring == nil {
		return MakeInt(0)
	}
	return MakeInt(int64(co.coMonitoring.localEvents[tool]))
}

func monitoring_set_local_events(ts *ThreadState, module Value, args []Value) Value {
	if len(args) != 3 {
		return monitoringArgError(ts, "set_local_events", 3, len(args))
	}
	if !PyCode_Check(args[1]) {
		PyErr_SetString(ts, PyExc_TypeError, "code must be a code object")
		return NULL
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok || !monitoringCheckTool(ts, tool) {
		return NULL
	}
	eventSet, ok := monitoringIntArg(ts, args[2])
	if !ok {
		return NULL
	}
	eventSet, ok = monitoringCheckEventSet(ts, eventSet, true)
	if !ok {
		return NULL
	}
	co := asCode(args[1])
	md := co.monitoring()
	if ts.interp.monitoring.toolNames[tool].IsNULL() {
		PyErr_Format(ts, PyExc_ValueError, "tool %d is not in use", tool)
		return NULL
	}
	md.localEvents[tool] = uint16(eventSet)
	md.localVersions[tool] = ts.interp.monitoring.toolVersions[tool]
	// The code object joins the instrumented ones, as CPython instruments
	// it at once (force_instrument_lock_held): local events alone turn
	// monitoring on, and they need no global event of any tool.
	monitoringRegisterCode(ts.interp, co, md)
	monitoringVersionChanged(ts)
	return Py_None
}

func monitoring_restart_events(ts *ThreadState, module Value) Value {
	interp := ts.interp
	interp.monitoring.restartVersion = interp.monitoring.version + 1
	monitoringVersionChanged(ts)
	return Py_None
}

func monitoring__all_events(ts *ThreadState, module Value) Value {
	res := PyDict_New()
	for event := 0; event < _PY_MONITORING_UNGROUPED_EVENTS; event++ {
		tools := ts.interp.monitoring.tools[event]
		if tools == 0 {
			continue
		}
		if PyDict_SetItemString(ts, res, monitoringEventNames[event], MakeInt(int64(tools))) < 0 {
			return NULL
		}
	}
	return res
}

var monitoringMethods = []PyMethodDef{
	{MlName: "use_tool_id", MlMeth: methFastcall(monitoring_use_tool_id), MlFlags: METH_FASTCALL},
	{MlName: "clear_tool_id", MlMeth: methFastcall(monitoring_clear_tool_id), MlFlags: METH_FASTCALL},
	{MlName: "free_tool_id", MlMeth: methFastcall(monitoring_free_tool_id), MlFlags: METH_FASTCALL},
	{MlName: "get_tool", MlMeth: methFastcall(monitoring_get_tool), MlFlags: METH_FASTCALL},
	{MlName: "register_callback", MlMeth: methFastcall(monitoring_register_callback), MlFlags: METH_FASTCALL},
	{MlName: "get_events", MlMeth: methFastcall(monitoring_get_events), MlFlags: METH_FASTCALL},
	{MlName: "set_events", MlMeth: methFastcall(monitoring_set_events), MlFlags: METH_FASTCALL},
	{MlName: "get_local_events", MlMeth: methFastcall(monitoring_get_local_events), MlFlags: METH_FASTCALL},
	{MlName: "set_local_events", MlMeth: methFastcall(monitoring_set_local_events), MlFlags: METH_FASTCALL},
	{MlName: "restart_events", MlMeth: methNoargs(monitoring_restart_events), MlFlags: METH_NOARGS},
	{MlName: "_all_events", MlMeth: methNoargs(monitoring__all_events), MlFlags: METH_NOARGS},
}

func monitoringModuleExec(ts *ThreadState, module Value) int {
	if PyObject_SetAttrString(ts, module, "DISABLE", monitoringDISABLE) != 0 {
		return -1
	}
	if PyObject_SetAttrString(ts, module, "MISSING", monitoringMISSING) != 0 {
		return -1
	}
	events := _PyNamespace_New(ts, NULL)
	if events.IsNULL() {
		return -1
	}
	if PyObject_SetAttrString(ts, module, "events", events) != 0 {
		return -1
	}
	for i := 0; i < _PY_MONITORING_EVENTS; i++ {
		if PyObject_SetAttrString(ts, events, monitoringEventNames[i], MakeInt(int64(1<<i))) != 0 {
			return -1
		}
	}
	if PyObject_SetAttrString(ts, events, "NO_EVENTS", MakeInt(0)) != 0 {
		return -1
	}
	for _, tool := range []struct {
		name string
		id   int
	}{
		{"DEBUGGER_ID", PY_MONITORING_DEBUGGER_ID},
		{"COVERAGE_ID", PY_MONITORING_COVERAGE_ID},
		{"PROFILER_ID", PY_MONITORING_PROFILER_ID},
		{"OPTIMIZER_ID", PY_MONITORING_OPTIMIZER_ID},
	} {
		if PyObject_SetAttrString(ts, module, tool.name, MakeInt(int64(tool.id))) != 0 {
			return -1
		}
	}
	return 0
}

var monitoringModuleDef = PyModuleDef{
	MName:    "sys.monitoring",
	MDoc:     "Monitoring and instrumentation utilities (PEP 669).",
	MMethods: monitoringMethods,
	MExec:    monitoringModuleExec,
}

// _Py_CreateMonitoringObject makes sys.monitoring.
func _Py_CreateMonitoringObject(ts *ThreadState) Value {
	return _PyModule_CreateInitialized(ts, &monitoringModuleDef)
}

// callLegacyMonitoring is filled in with the sys.settrace/sys.setprofile
// bridge. The default reports no callback.
var callLegacyMonitoring = func(ts *ThreadState, tool, event int, args []Value) int {
	return 0
}

/* --- Executing instrumented instructions -------------------------------- */

// monitoringMakeCallArgsTuple is _MAKE_CALLARGS_A_TUPLE for the CALL event of
// CALL_FUNCTION_EX: the event reports the first item of the arguments, so
// they become a tuple (in their register, which the call then finds as one)
// before it. It reports false with the exception set when they cannot.
func monitoringMakeCallArgsTuple(ts *ThreadState, regs []Value, in *bytecode.Instr) bool {
	base := int(in.B)
	callargs := regs[base+2]
	if PyTuple_CheckExact(callargs) {
		return true
	}
	if _Py_Check_ArgsIterable(ts, regs[base], callargs) < 0 {
		return false
	}
	t := PySequence_Tuple(ts, callargs)
	if t.IsNULL() {
		return false
	}
	regs[base+2] = t
	return true
}

// monitoringCallArguments returns the callable and first argument of a CALL
// monitoring event, after CPython's method expansion.
func monitoringCallArguments(ts *ThreadState, regs []Value, in *bytecode.Instr) (Value, Value) {
	base := int(in.B)
	callable := regs[base]
	arg0 := monitoringMISSING
	if in.Op == bytecode.OpLoadSuperAttr {
		if in.Flags&2 != 0 {
			arg0 = regs[base+1]
		}
		return callable, arg0
	}
	if in.Op == bytecode.OpCallEx {
		// CALL_FUNCTION_EX reports the first item of the positional tuple
		// (monitoringMakeCallArgsTuple has made it a tuple).
		if callargs := regs[base+2]; PyTuple_CheckExact(callargs) && PyTuple_GET_SIZE(asTuple(callargs)) != 0 {
			arg0 = asTuple(callargs).ObItem[0]
		}
		return callable, arg0
	}
	nargs := int(in.C)
	if Py_IS_TYPE(callable, &PyMethod_Type) && regs[base+1].IsNULL() {
		m := asMethod(callable)
		return m.imFunc, m.imSelf
	}
	if !regs[base+1].IsNULL() {
		arg0 = regs[base+1]
	} else if nargs != 0 {
		arg0 = regs[base+2]
	}
	return callable, arg0
}

// What monitoringBeforeInstruction asks the driver to do: run the returned
// instruction, continue at the returned pc (a callback assigned f_lineno) or
// fail with the exception that is pending.
const (
	monStepRun = iota
	monStepRedirect
	monStepFailed
)

// monitoringBeforeInstruction runs the events that precede an instrumented
// instruction and returns its uninstrumented generic instruction. The order
// is CPython's nesting order: LINE, INSTRUCTION, then the operation's own
// event. redirect reports that a callback assigned f_lineno; newpc is then
// the instruction to execute next. failed reports a pending exception, raised at
// the returned pc: the one that the callback has jumped to before it raised, if
// it has, as the registers are the ones for it.
func monitoringBeforeInstruction(ts *ThreadState, frame *_PyInterpreterFrame, pc int) (int, int) {
	co := asCode(frame.fExecutable)
	regs := frame.localsplus
	md := co.coMonitoring
	if md == nil || pc >= len(md.wrappers) || pc >= len(md.generic) {
		PyErr_Format(ts, PyExc_SystemError, "orochi: missing monitoring data at %d", pc)
		return pc, monStepFailed
	}
	kinds := md.wrappers[pc]
	if pending := frame.monPending; pending != 0 {
		frame.monPending = 0
		if pending&monPendingInstruction != 0 && kinds&monWrapAfterCall != 0 {
			frame.instrPtr = pc - 1
			failed := monitoringFire(ts, frame, PY_MONITORING_EVENT_INSTRUCTION, pc-1) != 0
			frame.monPending = 0
			if failed {
				return pc - 1, monStepFailed
			}
			if pc < len(md.wrappers) {
				kinds = md.wrappers[pc]
			} else {
				kinds = 0
			}
		}
	}
	frame.instrPtr = pc

	if kinds&monWrapLine != 0 {
		line := monitoringLine(co, pc)
		if line >= 0 {
			fire := frame.monLine != line
			genericOp := bytecode.OpNop
			if pc < len(md.generic) {
				genericOp = md.generic[pc].Op
			}
			if fire && line < frame.monLine && genericOp == bytecode.OpReraise {
				_, reported := ts.monLinesFired[frame][line]
				fire = !reported
			}
			frame.monLine = line
			if fire {
				if ts.monLinesFired == nil {
					ts.monLinesFired = make(map[*_PyInterpreterFrame]map[int32]struct{})
				}
				fired := ts.monLinesFired[frame]
				if fired == nil {
					fired = make(map[int32]struct{})
					ts.monLinesFired[frame] = fired
				}
				fired[line] = struct{}{}
				if monitoringFire(ts, frame, PY_MONITORING_EVENT_LINE, pc, MakeInt(int64(line))) != 0 {
					return frame.instrPtr, monStepFailed
				}
				frame.monPending &^= monPendingRedirect
				if frame.instrPtr != pc {
					// The f_lineno setter has already made the landing line
					// current, so that its line event does not fire a second
					// time for the jump. The registers are the ones for it, so
					// the instruction has no other event.
					return frame.instrPtr, monStepRedirect
				}
			}
		}
	}
	// A LINE callback may arm or disarm opcode events for this code object.
	// CPython applies that local-events change to the instruction it is
	// currently tracing, so refresh the wrapper bits between the two events.
	if pc < len(md.wrappers) {
		kinds = md.wrappers[pc]
	} else {
		kinds = 0
	}
	if kinds&monWrapInstruction != 0 {
		if monitoringFire(ts, frame, PY_MONITORING_EVENT_INSTRUCTION, pc) != 0 {
			return frame.instrPtr, monStepFailed
		}
		frame.monPending |= md.pendingInstruction(pc)
	}

	generic := &md.generic[pc]
	if kinds&monWrapEvent != 0 {
		if event, ok := monitoringEventForOp(generic.Op); ok {
			switch event {
			case PY_MONITORING_EVENT_PY_RETURN:
				if monitoringFire(ts, frame, event, pc, regs[generic.A]) != 0 {
					return frame.instrPtr, monStepFailed
				}
			case PY_MONITORING_EVENT_PY_YIELD:
				if monitoringFire(ts, frame, event, pc, regs[generic.B]) != 0 {
					return frame.instrPtr, monStepFailed
				}
			case PY_MONITORING_EVENT_CALL:
				if generic.Op == bytecode.OpCallEx && !monitoringMakeCallArgsTuple(ts, regs, generic) {
					return frame.instrPtr, monStepFailed
				}
				callable, arg0 := monitoringCallArguments(ts, regs, generic)
				if monitoringFire(ts, frame, event, pc, callable, arg0) != 0 {
					return frame.instrPtr, monStepFailed
				}
			case PY_MONITORING_EVENT_BRANCH_RIGHT:
				if generic.Op == bytecode.OpEndAsyncFor {
					// END_ASYNC_FOR's source is the corresponding END_SEND in
					// CPython. orochi compounds the two; its own branch edge is
					// to the next instruction.
					dest := monitoringJump(ts, frame, event, pc, pc+1)
					if dest < 0 {
						return ^dest, monStepFailed
					}
					if dest != pc+1 {
						return dest, monStepRedirect
					}
				}
			}
		}
	}
	frame.monPending &^= monPendingRedirect
	if frame.instrPtr != pc {
		// The f_lineno setter has already made the landing line current, so
		// that its line event does not fire a second time for the jump.
		return frame.instrPtr, monStepRedirect
	}
	return pc, monStepRun
}

// monitoringNotRun is called when a callback of the events before the
// instruction at pc, of the jump to it or of the handler that starts with it has
// raised, so that the instruction does not run and the frame looks for the handler
// of pc. (Pending work and throw() raise before the first instruction of a frame
// too, where no temporary register is written, so it is none of the ones here.) A
// PUSH_EXC_INFO that does not run saves no exception for the POP_EXCEPT of the
// handler's clean-up, which runs next: that one finds the exception which the
// handler was to handle, as it does on CPython's stack. Where the instruction is
// one of those that put cells away for a comprehension or back, the registers get
// their cells back (bytecode.CellMoves).
func monitoringNotRun(co *PyCodeObject, regs []Value, pc int) {
	switch op := monitoringBaseOp(co, pc); {
	case op == bytecode.OpPushExcInfo:
		in := &monitoringBaseInstructions(co)[pc]
		regs[in.A] = regs[in.B]
	case bytecode.MovesCells(op):
		instrs := monitoringBaseInstructions(co)
		bytecode.CellMoves(instrs, co.coLocalspluskinds, pc, func(to, from int32) { regs[to] = regs[from] })
	}
}

// monitoringResumeAndPending is the frame-entry sequence of CPython's
// RESUME: pending work first, then lazy instrumentation and PY_START or
// PY_RESUME. Instrumentation may swap the code array, so the caller reads
// code.code again.
func monitoringResumeAndPending(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject, pc int) (int, bool) {
	if at, ok := resumeChecksPeriodic(code, code.code, pc); ok && ts.evalBreaker() {
		frame.instrPtr = at
		if _Py_HandlePendingStep(ts) != 0 {
			return at, true
		}
	}
	if !ts.monitoringActive {
		// No tool has events: frame-entry monitoring is observably absent.
		return pc, false
	}
	return monitoringFrameEntry(ts, frame, pc)
}

// monitoringCCallInfo reports whether the call instruction must report the
// ancillary C_RETURN/C_RAISE events for callable. Python functions and
// method objects are excluded exactly as CPython's instrumented CALL does.
func monitoringCCallInfo(ts *ThreadState, frame *_PyInterpreterFrame, pc int, base int) bool {
	callable := frame.localsplus[base]
	if PyFunction_Check(callable) || PyMethod_Check(callable) {
		return false
	}
	return monitoringEventTools(asCode(frame.fExecutable), PY_MONITORING_EVENT_CALL, pc) != 0
}

// monitoringFinishCCall reports C_RETURN or C_RAISE for a completed non-Python
// call. It returns whether execution must fail. C_RAISE is protected so the
// call's own exception remains the visible one when the callback succeeds.
// The callable and the first argument are those of the CALL event: the
// registers of the call window still hold them.
func monitoringFinishCCall(ts *ThreadState, frame *_PyInterpreterFrame, pc int, raised bool) bool {
	in := &asCode(frame.fExecutable).coMonitoring.generic[pc]
	if !monitoringCCallInfo(ts, frame, pc, int(in.B)) {
		return false
	}
	callable, arg0 := monitoringCallArguments(ts, frame.localsplus, in)
	event := PY_MONITORING_EVENT_C_RETURN
	if raised {
		event = PY_MONITORING_EVENT_C_RAISE
		old := frame.instrPtr
		frame.instrPtr = pc
		err := monitoringFireProtected(ts, frame, event, pc, callable, arg0)
		frame.instrPtr = old
		return err != 0
	}
	old := frame.instrPtr
	frame.instrPtr = pc
	err := monitoringFire(ts, frame, event, pc, callable, arg0)
	frame.instrPtr = old
	return err != 0
}

// monitoringFireCurrentException fires an exception event with the raised
// exception both as its argument and as the protected exception state. It is
// small enough to be inlined, so that the exception paths of a program with no
// tool cost one test of the flag.
// monitoringExceptionHandled fires EXCEPTION_HANDLED for the exception that
// the handler entry stored in register reg.
// monitoringExceptionHandled is the EXCEPTION_HANDLED event of an exception
// that unwinding hands to the handler at pc, which keeps it in register reg.
// It leaves the frame at pc (the handler's registers are live there). The
// callbacks see the line of the instruction that raised as f_lineno, as in
// CPython, whose frame is still there, and the handler as the offset.
func monitoringExceptionHandled(ts *ThreadState, frame *_PyInterpreterFrame, pc int, reg int) int {
	raised := frame.instrPtr
	frame.instrPtr = pc
	frame.monPending = 0
	exc := frame.localsplus[reg]
	if exc.IsNULL() {
		return 0
	}
	co := asCode(frame.fExecutable)
	if ts.tracing != 0 || monitoringToolsForLocation(ts, co, PY_MONITORING_EVENT_EXCEPTION_HANDLED, pc) == 0 {
		return 0
	}
	if f := _PyFrame_GetFrameObject(frame); f != nil {
		if line := monitoringLine(co, raised); line > 0 {
			old := f.fLineno
			f.fLineno = int(line)
			defer func() { f.fLineno = old }()
		}
	}
	return monitoringFire(ts, frame, PY_MONITORING_EVENT_EXCEPTION_HANDLED, pc, exc)
}

func monitoringFireCurrentException(ts *ThreadState, frame *_PyInterpreterFrame, event, pc int) int {
	if !ts.monitoringActive {
		return 0
	}
	return monitoringFireCurrentExceptionActive(ts, frame, event, pc)
}

func monitoringFireCurrentExceptionActive(ts *ThreadState, frame *_PyInterpreterFrame, event, pc int) int {
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return 0
	}
	PyErr_SetRaisedException(ts, exc)
	return monitoringFireProtected(ts, frame, event, pc, exc)
}

// instrBaseOp is the operation of in, the instruction at pc of code, without
// the marker of instrumentation.
func instrBaseOp(code *PyCodeObject, in *bytecode.Instr, pc int) bytecode.Op {
	if in.Op == opMonitoring {
		return code.coMonitoring.generic[pc].Op
	}
	return in.Op
}

// monitoringBaseOp returns the uninstrumented operation at pc.
func monitoringBaseOp(co *PyCodeObject, pc int) bytecode.Op {
	if pc < 0 || pc >= len(co.code) {
		return 0
	}
	if md := co.coMonitoring; md != nil && md.inPlace && pc < len(md.wrappers) && md.wrappers[pc] != 0 {
		return md.generic[pc].Op
	}
	return co.code[pc].Op
}

// monitoringHasEventWrapper reports whether pc carries a primary operation
// event wrapper, as opposed to only LINE/INSTRUCTION tracking.
func monitoringHasEventWrapper(co *PyCodeObject, pc int) bool {
	md := co.coMonitoring
	return md != nil && md.inPlace && pc >= 0 && pc < len(md.wrappers) && md.wrappers[pc]&monWrapEvent != 0
}

// monitorStopIteration is monitor_stop_iteration: report a StopIteration
// that optimized generator completion did not actually materialize.
func monitorStopIteration(ts *ThreadState, frame *_PyInterpreterFrame, pc int, reg int) int {
	value := frame.localsplus[reg]
	if monitoringEventTools(asCode(frame.fExecutable), PY_MONITORING_EVENT_STOP_ITERATION, pc) == 0 {
		return 0
	}
	exc := PyObject_CallOneArg(ts, typeValue(PyExc_StopIteration), value)
	if exc.IsNULL() {
		return -1
	}
	PyErr_SetRaisedException(ts, exc)
	err := monitoringFireProtected(ts, frame, PY_MONITORING_EVENT_STOP_ITERATION, pc, exc)
	if err != 0 {
		return err
	}
	PyErr_SetRaisedException(ts, NULL)
	return 0
}

// monitoringBaseInstructions returns the instructions that describe the
// current executable semantics without private instrumentation markers.
func monitoringBaseInstructions(co *PyCodeObject) []bytecode.Instr {
	if md := co.coMonitoring; md != nil && md.inPlace {
		return md.generic
	}
	return co.code
}

// monitoringLoadSuperAttr is INSTRUMENTED_LOAD_SUPER_ATTR: the instruction
// that has call events is the general one, which calls the global super (its
// CALL event has been reported), reports its C_RETURN or C_RAISE, and takes
// the attribute of the super object with getattr, for a method too (the
// bound method and no self). It reports handled false for an instruction
// that has no events.
func monitoringLoadSuperAttr(ts *ThreadState, code *PyCodeObject, regs []Value, in *bytecode.Instr) (handled, ok bool) {
	frame := ts.currentFrame
	pc := frame.instrPtr
	md := code.coMonitoring
	if frame == nil || md == nil || asCode(frame.fExecutable) != code || pc >= len(md.wrappers) ||
		md.wrappers[pc]&monWrapEvent == 0 {
		return false, false
	}
	a, b, flags := in.A, in.B, in.Flags
	nargs := int32(0)
	if flags&2 != 0 {
		nargs = 2
	}
	super := PyObject_Vectorcall(ts, regs[b], regs[b+1:b+1+nargs], nil)
	if super.IsNULL() {
		monitoringFinishCCall(ts, frame, pc, true)
		return true, false
	}
	if monitoringFinishCCall(ts, frame, pc, false) {
		return true, false
	}
	attr := PyObject_GetAttr(ts, super, code.coNames.ObItem[in.C])
	if attr.IsNULL() {
		return true, false
	}
	regs[a] = attr
	if flags&1 != 0 {
		regs[a+1] = NULL
	}
	return true, true
}
