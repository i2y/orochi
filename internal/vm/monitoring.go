// Translates Python/instrumentation.c of CPython 3.15.3: sys.monitoring
// (PEP 669). orochi's bytecode is register based and has no RESUME or
// END_FOR/END_SEND instructions, so the instrumentation markers are private
// opcode values outside the marshaled bytecode format rather than CPython's
// one instrumented opcode per instruction. The observable events, callback
// arguments and error behavior are CPython's.

package vm

import (
	"math/bits"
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
	// monWrapEdge is on an instruction with lineEdge while the start of a line
	// that it leads to has a LINE event.
	monWrapEdge = 1 << 3
	// monWrapJump is on the instruction after a comparison with
	// bytecode.InstrFlagJumpAfter while JUMP is active.
	monWrapJump = 1 << 4
	// monWrapNotTaken is on the instruction after the SEND of an async for
	// loop while BRANCH_LEFT is active: CPython's NOT_TAKEN after END_SEND.
	monWrapNotTaken = 1 << 5
	// monWrapAfterCall is on the instruction after a call whose result nothing
	// reads, and after an instruction that writes its result to a variable,
	// while INSTRUCTION is active: CPython has a POP_TOP or STORE_FAST there,
	// where a trace function that a call has set sees the first opcode event.
	monWrapAfterCall = 1 << 6
	// monWrapStale is on an instruction that may need fewer of these since a tool
	// has disabled an event (rewrap).
	monWrapStale = 1 << 7
	// monWrapWarmup is on an instruction that has disabled an event of its operation:
	// it runs once more in its general form (monPendingWarmup).
	monWrapWarmup = 1 << 8
	// monWrapOpcodesEnd is on the instructions of executing code that has the opcode
	// events of sys.settrace while nothing traces: the first one that runs ends them
	// (endOpcodeEvents).
	monWrapOpcodesEnd = 1 << 9
)

// The values of a frame's monPending.
const (
	// monPendingJump: a comparison with bytecode.InstrFlagJumpAfter runs, and
	// the JUMP event comes after it.
	monPendingJump = 1 << 0
	// monPendingInstruction: the instruction runs that is before one with
	// monWrapAfterCall. The frame object has its index, and when it writes a
	// variable, the value that the variable had (PyFrameObject.fKeptAt).
	monPendingInstruction = 1 << 1
	// monPendingRedirect: a callback has assigned f_lineno, so the frame goes on
	// at its instrPtr, with the registers of that instruction.
	monPendingRedirect = 1 << 2
	// monKeepRegisters: a callback runs while the instrPtr of the frame is not
	// the instruction that the frame goes on from, so the registers that are
	// dead at instrPtr stay (python_clear_dead_frame_registers).
	monKeepRegisters = 1 << 3
	// monPendingArrive: a callback runs before the frame comes to the instruction
	// that its monNext is about, so a tool that begins there leaves monNext alone.
	monPendingArrive = 1 << 4
	// monPendingThrown: throw() or close() has resumed the frame at a RESUME that
	// hides no line event.
	monPendingThrown = 1 << 5
	// monPendingWarmup: the instruction that runs is one that C is about to
	// specialize again, since an event was disabled there: a LINE or INSTRUCTION
	// event of this time, or one of its operation the last time.
	monPendingWarmup = 1 << 6
	// monPendingGeneral: the FOR_ITER that runs a generator's frame is one that C has
	// not specialized (monitoringForIterEnters).
	monPendingGeneral = 1 << 7
)

// opMonitoring is the private opcode of every instrumented instruction. It
// is deliberately outside the operations (bytecode.OpCount is its value):
// evalFast has no case for it and returns it to the driver, while the
// bytecode format, fingerprints and marshaling are unchanged. Its value is the
// one after the last operation so that the driver's switch, a jump table,
// dispatches it without a test of its own.
const opMonitoring = bytecode.Op(bytecode.OpCount)

// pyCodeMonitoring is CPython's _PyCoMonitoringData. orochi keeps the
// original generalized instruction in generic.
type pyCodeMonitoring struct {
	// localEvents is the event set each tool asked for locally.
	localEvents   [PY_MONITORING_TOOL_IDS]uint16
	localVersions [PY_MONITORING_TOOL_IDS]uint32
	// active is the union of the valid local and global tools for each
	// instrumented event.
	active [_PY_MONITORING_LOCAL_EVENTS]uint8
	// made is active as it was when the instructions were instrumented. It
	// stays when all tools are off if the code is that of a function that waits
	// in a greenlet (updateWaitingCode).
	made [_PY_MONITORING_LOCAL_EVENTS]uint8
	// localChanged reports that a tool's local events have changed since then:
	// CPython instruments the code at once, also that of a waiting function.
	localChanged bool
	// disabled holds the tools whose callback returned DISABLE: for each event
	// for which one did so, a row with a byte for each instruction and store.
	// disabledRows has the numbers of the rows, from 1.
	disabled     []uint8
	disabledRows [_PY_MONITORING_LOCAL_EVENTS]uint8
	// raises is whether a tool has RAISE events, which are global.
	raises bool
	// unentered is set when a tool has events before the first frame runs the code:
	// C has specialized none of its FOR_ITERs then (instrumentCode).
	unentered bool
	// idle is set when no tool has events and the wrappers are only those of the
	// FOR_ITERs that have not run since, and monWrapOpcodesEnd
	// (monitoringDeinstrumentAll).
	idle bool
	// specialized is the uninstrumented runtime instruction array. generic
	// is its generalized form and the operand template of instrumented code.
	specialized []bytecode.Instr
	generic     []bytecode.Instr
	// wrappers is the per-instruction monWrap* mask, parallel to generic.
	wrappers []uint16
	// stores has the index of the store that each instruction does itself
	// (bytecode.StoreIndex), while INSTRUCTION is active.
	stores []int32
	// places is the number of the instructions and of the stores that they do
	// themselves: each has bits of its own in disabled.
	places int
	// lines is CPython's initialize_lines decision for each instruction, and how
	// it is reached (lineStart and the others in monitoring_lines.go).
	lines []uint8
	// resumed has the yields after which a frame has run on while no tool had
	// PY_RESUME there (CPython's RESUME has become RESUME_CHECK).
	resumed []bool
	version uint32
	// quietEntry is the version of the interpreter's monitoring for which a frame
	// that starts the code has no event and nothing to find out: the code is
	// instrumented for it, no tool has PY_START, and the first line has no event.
	// monitoringFrameEntry finds it, and each new instrumentation forgets it.
	quietEntry uint32
	inPlace    bool
	// registered is set while the code object is in monitoringState.instrumented.
	registered bool
}

func (co *PyCodeObject) monitoring() *pyCodeMonitoring {
	if co.coMonitoring == nil {
		co.coMonitoring = &pyCodeMonitoring{}
	}
	return co.coMonitoring
}

// setResumed notes in resumed that a frame has run on after the yield at pc.
func (md *pyCodeMonitoring) setResumed(pc int) {
	if pc >= len(md.resumed) {
		md.resumed = append(md.resumed, make([]bool, pc+1-len(md.resumed))...)
	}
	md.resumed[pc] = true
}

// pendingInstruction returns monPendingInstruction for an instruction at pc that
// has monWrapAfterCall on the one after it, and else 0.
func (md *pyCodeMonitoring) pendingInstruction(pc int) uint8 {
	if pc+1 < len(md.wrappers) && md.wrappers[pc+1]&monWrapAfterCall != 0 {
		return monPendingInstruction
	}
	return 0
}

// storeTools returns the tools of the INSTRUCTION event of the store that the
// instruction pc does itself.
func (md *pyCodeMonitoring) storeTools(pc int) uint8 {
	if pc >= len(md.stores) {
		return 0
	}
	return md.eventTools(PY_MONITORING_EVENT_INSTRUCTION, int(md.stores[pc]))
}

// sendTo returns the index of the SEND that ends at pc.
func (md *pyCodeMonitoring) sendTo(pc int) int {
	return slices.IndexFunc(md.generic, func(in bytecode.Instr) bool { return in.Op == bytecode.OpSend && int(in.C) == pc })
}

// monitoringPopcount is _Py_popcount32.
func monitoringPopcount(x int) int { return bits.OnesCount32(uint32(x)) }

// monitoringBitLength is _Py_bit_length, whose parameter is an unsigned long.
func monitoringBitLength(x int) int { return bits.Len64(uint64(x)) }

// monitoringEventTools returns the tools of an instrumented event at pc,
// after the per-location DISABLE bits.
func monitoringEventTools(co *PyCodeObject, event, pc int) uint8 {
	md := co.coMonitoring
	if md == nil || event >= _PY_MONITORING_LOCAL_EVENTS {
		return 0
	}
	return md.eventTools(event, pc)
}

// eventTools is monitoringEventTools for an event below
// _PY_MONITORING_LOCAL_EVENTS.
func (md *pyCodeMonitoring) eventTools(event, pc int) uint8 {
	tools := md.active[event]
	if row := int(md.disabledRows[event]); row != 0 && tools != 0 && uint(pc) < uint(md.places) {
		tools &^= md.disabled[(row-1)*md.places+pc]
	}
	return tools
}

// disable takes tool from those that have event at pc.
func (md *pyCodeMonitoring) disable(event, pc, tool int) {
	n := md.places
	if uint(pc) >= uint(n) {
		return
	}
	row := int(md.disabledRows[event])
	if row == 0 {
		rows := make([]uint8, len(md.disabled)+n)
		copy(rows, md.disabled)
		md.disabled = rows
		row = len(rows) / n
		md.disabledRows[event] = uint8(row)
	}
	md.disabled[(row-1)*n+pc] |= 1 << tool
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

// asyncForSend returns the index of the SEND of the async for loop that the
// END_ASYNC_FOR at pc ends, the first one of the instructions that pc is the
// handler of, or -1. It stands for the END_SEND after it, which CPython finds
// with END_ASYNC_FOR's operand.
func asyncForSend(co *PyCodeObject, instrs []bytecode.Instr, pc int) int {
	for _, h := range co.coExceptiontable {
		if int(h.Target) != pc {
			continue
		}
		for i := int(h.Start); i < int(h.End) && i < len(instrs); i++ {
			if instrs[i].Op == bytecode.OpSend {
				return i
			}
		}
	}
	return -1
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

// monitoringDropsResult reports whether in is a call whose result is not in
// live, the registers that are read after it.
func monitoringDropsResult(in *bytecode.Instr, live []uint64) bool {
	switch in.Op {
	case bytecode.OpCall, bytecode.OpCallKw, bytecode.OpCallEx:
		return !jumpBitSet(live, int(in.A))
	}
	return false
}

// isComparisonOp reports whether op is one of the comparisons, to whose flags
// bytecode.InstrFlagJumpAfter belongs.
func isComparisonOp(op bytecode.Op) bool {
	switch op {
	case bytecode.OpEq, bytecode.OpNe, bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe,
		bytecode.OpIs, bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn:
		return true
	}
	return false
}

// restoreCodeInstructions returns co.code to the form it has with no
// instrumentation: the generic instructions, the loader's pass over them (the
// fusions that instrumentation takes out, so that no instruction runs the one
// after it), and then the run-time forms that they have taken, which that pass
// does not know.
func restoreCodeInstructions(co *PyCodeObject, md *pyCodeMonitoring) {
	if !md.inPlace {
		return
	}
	for pc := range co.code {
		if md.wrappers[pc] == 0 {
			md.specialized[pc].Op = co.code[pc].Op
		}
		learnt := co.code[pc].Cache
		co.code[pc] = md.generic[pc]
		co.code[pc].Cache = learnt
	}
	bytecode.Specialize(co.code, co.coExceptiontable, co.coNlocalsplus, len(co.coConsts.ObItem))
	for pc := range co.code {
		if op := md.specialized[pc].Op; op.IsRuntimeForm() && op.Base() == co.code[pc].Op {
			co.code[pc].Op = op
		}
	}
	md.inPlace = false
	md.wrappers = nil
	md.specialized = nil
	if co.coAOT != nil {
		aotInstall(co)
	}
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
	entered := co.coQuickened
	codeReady(nil, co)
	md := co.monitoring()
	md.quietEntry = 0
	if !entered {
		md.unentered = true
	}
	was := md.active
	updateActiveMonitors(interp, co, md)
	raises := interp.monitoring.tools[PY_MONITORING_EVENT_RAISE] != 0
	if md.version != 0 && was == md.active && md.made == md.active && md.raises == raises && interp.monitoring.restartVersion <= md.version {
		monitoringRegisterCode(interp, co, md)
		md.version = interp.monitoring.version
		return
	}
	md.raises = raises
	now := md.active
	md.active = was
	general := md.generalOnce(co)
	md.active = now
	if len(md.disabled) != 0 {
		if interp.monitoring.restartVersion > md.version {
			clear(md.disabled)
		} else {
			monitoringEnableChangedTools(md, &was)
		}
	}

	if md.active[PY_MONITORING_EVENT_PY_RESUME] != 0 {
		// INSTRUMENTED_RESUME becomes RESUME again.
		md.resumed = nil
	}
	instrumentCode(co, md, general, false)
	monitoringRegisterCode(interp, co, md)
	md.version = interp.monitoring.version
}

// instrumentCode makes co's executable array for the event sets md.active. general
// has the instructions of generalOnce, and opcodesEnd puts monWrapOpcodesEnd on all.
func instrumentCode(co *PyCodeObject, md *pyCodeMonitoring, general []int, opcodesEnd bool) {
	md.made = md.active
	md.localChanged = false
	md.idle = false
	restoreCodeInstructions(co, md)
	aotUninstall(co)
	md.generic = bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
	if md.places == 0 {
		md.places = len(md.generic) + bytecode.CountStores(md.generic, co.coNlocalsplus)
	}
	if md.active[PY_MONITORING_EVENT_LINE] != 0 && len(md.lines) != len(md.generic) {
		md.lines = initializeMonitoringLines(co, md.generic)
	}

	wrap := make([]uint16, len(md.generic))
	any := false
	first := int(co.coFirsttraceable)
	md.stores = nil
	if md.active[PY_MONITORING_EVENT_INSTRUCTION] != 0 {
		md.stores = make([]int32, len(md.generic))
		store := int32(len(md.generic))
		for pc := range md.generic {
			if md.stores[pc] = store; md.generic[pc].StoresVariable(co.coNlocalsplus) {
				store++
			}
		}
		liveIn := jumpLiveInRegisters(co, co.coExceptiontable)
		for pc := max(first, 1); pc < len(wrap); pc++ {
			// A NOP without a line is CPython's POP_TOP itself, where more
			// than one path drops a value (a and f()).
			if md.generic[pc-1].StoresVariable(co.coNlocalsplus) ||
				!(md.generic[pc].Op == bytecode.OpNop && monitoringLine(co, pc) < 0) && monitoringDropsResult(&md.generic[pc-1], liveIn[pc]) {
				wrap[pc] = monWrapAfterCall
			}
		}
	}
	if md.active[PY_MONITORING_EVENT_BRANCH_LEFT] != 0 {
		for pc := range md.generic {
			if in := &md.generic[pc]; in.Op == bytecode.OpEndAsyncFor && in.Flags&bytecode.InstrFlagNotTaken != 0 {
				if send := asyncForSend(co, md.generic, pc); send >= 0 {
					wrap[md.generic[send].C] |= monWrapNotTaken
				}
			}
		}
	}
	for pc := first; pc < len(wrap); pc++ {
		wrap[pc] = md.wrapOf(co, pc, wrap[pc])
		if opcodesEnd && !isLineResume(co, md.generic, pc) && !isCheckedMove(md.generic, pc) {
			wrap[pc] |= monWrapOpcodesEnd
		}
		if wrap[pc] != 0 {
			any = true
		}
	}
	if any || co.coAOT == nil {
		// Compiled code is not given up for these alone.
		for pc := range md.generic {
			if md.unentered && md.generic[pc].Op == bytecode.OpForIter {
				general = append(general, pc)
			}
		}
		for _, pc := range general {
			wrap[pc] |= monWrapStale | monWrapWarmup
			any = true
		}
	}
	md.unentered = false

	if any {
		md.specialized = slices.Clone(co.code)
		md.inPlace = true
		md.wrappers = wrap
		for pc := range co.code {
			if wrap[pc] == 0 {
				md.unwrap(co, pc)
				continue
			}
			in := md.generic[pc]
			in.Op = opMonitoring
			co.code[pc] = in
		}
	} else if co.coAOT != nil {
		aotInstall(co)
	}
}

// updateWaitingCode updates co, the code of a function that waits in a greenlet,
// when an event set has changed. CPython leaves such code as it is until the
// function is entered again: one that waited before a tool was used gives no
// events, and another goes on with those that it was instrumented for. LINE and
// INSTRUCTION are for the tools that have the event now, unless there were
// several tools (line_tools and per_instruction_tools).
func updateWaitingCode(interp *Interpreter, co *PyCodeObject) {
	md := co.coMonitoring
	if md == nil || md.version == interp.monitoring.version {
		return
	}
	if md.localChanged {
		updateCodeInstrumentation(interp, co)
		return
	}
	made := md.made
	several := false
	for _, tools := range made {
		several = several || tools&(tools-1) != 0
	}
	if !md.inPlace || md.idle {
		if made == ([_PY_MONITORING_LOCAL_EVENTS]uint8{}) {
			return
		}
		general := md.generalOnce(co)
		md.active = made
		instrumentCode(co, md, general, false)
		monitoringRegisterCode(interp, co, md)
	}
	updateActiveMonitors(interp, co, md)
	for event, tools := range made {
		if tools == 0 || several || event != PY_MONITORING_EVENT_LINE && event != PY_MONITORING_EVENT_INSTRUCTION {
			md.active[event] = tools
		}
	}
}

// wrapOf returns the wrappers that the instruction pc needs for the tools that
// have events there. some are those of monWrapAfterCall and monWrapNotTaken that
// it can have.
func (md *pyCodeMonitoring) wrapOf(co *PyCodeObject, pc int, some uint16) uint16 {
	if isLineResume(co, md.generic, pc) || isCheckedMove(md.generic, pc) {
		return 0
	}
	var wrap uint16
	in := &md.generic[pc]
	watched := func(pc int) bool {
		return pc >= int(co.coFirsttraceable) && pc < len(md.lines) && md.lines[pc]&(lineStart|lineNever) == lineStart &&
			md.eventTools(PY_MONITORING_EVENT_LINE, pc) != 0
	}
	if md.active[PY_MONITORING_EVENT_LINE] != 0 {
		if watched(pc) {
			wrap |= monWrapLine
		}
		if md.lines[pc]&lineEdge != 0 {
			if next, target := waysOut(md.generic, pc); watched(next) || watched(target) {
				wrap |= monWrapEdge
			}
		}
	}
	if md.eventTools(PY_MONITORING_EVENT_INSTRUCTION, pc) != 0 ||
		in.StoresVariable(co.coNlocalsplus) && md.storeTools(pc) != 0 { // monitoringPendInstruction
		wrap |= monWrapInstruction
	}
	if some&monWrapAfterCall != 0 {
		tools := uint8(0)
		if md.generic[pc-1].StoresVariable(co.coNlocalsplus) {
			tools = md.storeTools(pc - 1)
		} else {
			tools = md.eventTools(PY_MONITORING_EVENT_INSTRUCTION, pc-1)
		}
		if tools != 0 {
			wrap |= monWrapAfterCall
		}
	}
	if some&monWrapNotTaken != 0 && md.eventTools(PY_MONITORING_EVENT_BRANCH_LEFT, md.sendTo(pc)) != 0 {
		wrap |= monWrapNotTaken
	}
	if md.eventsOf(co, in, pc) != 0 {
		wrap |= monWrapEvent
	}
	if pc > 0 && isJumpAfter(&md.generic[pc-1]) && md.eventTools(PY_MONITORING_EVENT_JUMP, pc-1) != 0 {
		wrap |= monWrapJump
	}
	return wrap
}

// eventsOf returns the tools for which the operation of in, the instruction pc, needs
// a wrapper of its own.
func (md *pyCodeMonitoring) eventsOf(co *PyCodeObject, in *bytecode.Instr, pc int) uint8 {
	switch in.Op {
	case bytecode.OpJump:
		// A backward OpJump is JUMP_BACKWARD_NO_INTERRUPT (the yield from
		// and await loops), which has no JUMP event in CPython.
		if int(in.A) <= pc {
			return 0
		}
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		// A conditional branch needs the driver for both directions: the
		// taken edge is BRANCH_RIGHT and CPython's NOT_TAKEN fall-through is
		// BRANCH_LEFT.
		tools := md.eventTools(PY_MONITORING_EVENT_BRANCH_LEFT, pc) | md.eventTools(PY_MONITORING_EVENT_BRANCH_RIGHT, pc)
		if in.Flags != 0 {
			tools |= md.eventTools(PY_MONITORING_EVENT_JUMP, pc)
		}
		return tools
	case bytecode.OpForIter:
		// Iteration likewise has a successful BRANCH_LEFT edge and the
		// loop-exit BRANCH_RIGHT edge that CPython gives POP_ITER.
		if md.raises && md.lineInstrumented(co, pc) {
			// It never becomes a FOR_ITER_GEN then, also where it has no event of a
			// line, and has a RAISE event at the end of a generator with a value.
			return md.active[PY_MONITORING_EVENT_LINE]
		}
		return md.eventTools(PY_MONITORING_EVENT_BRANCH_LEFT, pc) | md.eventTools(PY_MONITORING_EVENT_BRANCH_RIGHT, pc) |
			md.eventTools(PY_MONITORING_EVENT_STOP_ITERATION, pc)
	case bytecode.OpSend:
		return md.eventTools(PY_MONITORING_EVENT_STOP_ITERATION, pc)
	case bytecode.OpEndAsyncFor:
		if md.active[PY_MONITORING_EVENT_BRANCH_RIGHT] == 0 {
			return 0
		}
		return md.eventTools(PY_MONITORING_EVENT_BRANCH_RIGHT, asyncForSend(co, md.generic, pc))
	}
	if event, ok := monitoringEventForOp(in.Op); ok {
		return md.eventTools(event, pc)
	}
	if isJumpAfter(in) && pc+1 < len(md.generic) {
		return md.eventTools(PY_MONITORING_EVENT_JUMP, pc)
	}
	return 0
}

// isJumpAfter reports whether in is a comparison after which CPython has a JUMP.
func isJumpAfter(in *bytecode.Instr) bool {
	return in.Flags&bytecode.InstrFlagJumpAfter != 0 && isComparisonOp(in.Op)
}

// stale marks the instruction pc, for which a tool has disabled an event: rewrap
// looks at it when it runs the next time.
func (md *pyCodeMonitoring) stale(pc int) {
	if uint(pc) < uint(len(md.wrappers)) && md.wrappers[pc] != 0 {
		md.wrappers[pc] |= monWrapStale
	}
}

// rewrap gives the instruction pc of co the wrappers that it still needs after a
// tool has disabled an event, and its own operation back when it needs none, so
// that evalFast runs it again (remove_tools, remove_line_tools).
func (md *pyCodeMonitoring) rewrap(co *PyCodeObject, pc int) {
	if !md.inPlace || uint(pc) >= uint(len(md.wrappers)) || md.wrappers[pc] == 0 {
		return
	}
	wrap := md.wrapOf(co, pc, md.wrappers[pc]) | md.wrappers[pc]&monWrapOpcodesEnd
	md.wrappers[pc] = wrap
	if wrap != 0 {
		return
	}
	for at := bytecode.JoinsAt(pc); at <= pc; at++ {
		if md.wrappers[at] == 0 {
			md.unwrap(co, at)
		}
	}
}

// unwrap gives co the instruction pc, which has no wrapper, in the form that it has
// without events, unless that form runs one of the next instructions too and that one
// has a wrapper.
func (md *pyCodeMonitoring) unwrap(co *PyCodeObject, pc int) {
	now := &co.code[pc]
	in := md.specialized[pc]
	if now.Op != opMonitoring && now.Op.Base() == in.Op.Base() && !in.Op.RunsNext() {
		in.Op = now.Op // learnt since
	}
	if slices.ContainsFunc(md.wrappers[pc+1:min(pc+1+in.Joined(), len(md.wrappers))], func(wrap uint16) bool { return wrap != 0 }) {
		op := in.Op
		in = md.generic[pc]
		if op.IsRuntimeForm() && !op.RunsNext() && op.Base() == in.Op {
			in.Op = op
		}
	}
	in.Cache = now.Cache
	*now = in
}

// endOpcodeEvents ends the opcode events of sys.settrace in co, which has
// monWrapOpcodesEnd: an instruction runs while nothing traces. C calls the callback of
// the event then, sys_trace_instruction_func, which does this. So the next trace
// function has opcode events only where a frame gets frame.f_trace_opcodes, or is
// entered or resumed with it.
func (md *pyCodeMonitoring) endOpcodeEvents(co *PyCodeObject) {
	md.localEvents[PY_MONITORING_SYS_TRACE_ID] &^= 1 << PY_MONITORING_EVENT_INSTRUCTION
	md.made[PY_MONITORING_EVENT_INSTRUCTION] &^= 1 << PY_MONITORING_SYS_TRACE_ID
	some := false
	for pc := range md.wrappers {
		md.wrappers[pc] &^= monWrapOpcodesEnd
		some = some || md.wrappers[pc] != 0
	}
	if !some || co.coAOT != nil {
		// Compiled code is not given up for a FOR_ITER that has not run.
		restoreCodeInstructions(co, md)
		return
	}
	for pc := range md.wrappers {
		if md.wrappers[pc] == 0 {
			md.unwrap(co, pc)
		}
	}
}

// generalOnce returns the instructions that C has not specialized when they run the
// next time: those that have an event for which it instruments them and may lose it
// now, and those that have not run since they lost it. Events show that of a FOR_ITER
// (BRANCH_RIGHT and STOP_ITERATION are those of POP_ITER and END_FOR) and of a
// LOAD_SUPER_ATTR.
func (md *pyCodeMonitoring) generalOnce(co *PyCodeObject) (pcs []int) {
	for pc := range md.generic {
		event := PY_MONITORING_EVENT_BRANCH_LEFT
		switch md.generic[pc].Op {
		case bytecode.OpForIter:
		case bytecode.OpLoadSuperAttr:
			event = PY_MONITORING_EVENT_CALL
		default:
			continue
		}
		if pc < len(md.wrappers) && md.wrappers[pc]&monWrapWarmup != 0 ||
			md.eventTools(event, pc)|md.eventTools(PY_MONITORING_EVENT_INSTRUCTION, pc) != 0 || md.lineInstrumented(co, pc) {
			pcs = append(pcs, pc)
		}
	}
	return pcs
}

// monitoringFirstRun instruments co, whose first frame is made while a tool has
// events.
func monitoringFirstRun(ts *ThreadState, co *PyCodeObject) {
	if co.coFlags&CO_NO_MONITORING_EVENTS == 0 {
		co.monitoring().unentered = true
		updateCodeInstrumentation(ts.interp, co)
	}
}

// monitoringEnableChangedTools takes the tools that an event has lost or gained
// since the event sets were was out of the DISABLE bits of the event, as
// remove_tools and add_tools leave no trace of an earlier DISABLE. The bits of
// the other tools stay until restart_events.
func monitoringEnableChangedTools(md *pyCodeMonitoring, was *[_PY_MONITORING_LOCAL_EVENTS]uint8) {
	if *was == md.active {
		return
	}
	n := md.places
	for event, row := range md.disabledRows {
		if row == 0 {
			continue
		}
		both := was[event] & md.active[event]
		tools := md.disabled[(int(row)-1)*n : int(row)*n]
		for pc := range tools {
			tools[pc] &= both
		}
	}
}

// monitoringRegisterCode records co as holding instrumentation or local events.
func monitoringRegisterCode(interp *Interpreter, co *PyCodeObject, md *pyCodeMonitoring) {
	if md.registered || (!md.inPlace && !monitoringHasLocalEvents(interp, md, true)) {
		return
	}
	md.registered = true
	interp.monitoring.instrumented = append(interp.monitoring.instrumented, co)
}

// monitoringHasLocalEvents reports whether md holds local events that the
// tools still own, those of sys.settrace only with traced.
func monitoringHasLocalEvents(interp *Interpreter, md *pyCodeMonitoring, traced bool) bool {
	for tool := range md.localEvents {
		if tool == PY_MONITORING_SYS_TRACE_ID && !traced {
			continue
		}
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
// chain, and those of the functions that wait in greenlets (updateWaitingCode), or
// the code object only, whose local events have changed. Python's GIL already stops
// the other threads while this runs.
func instrumentExecutingCode(interp *Interpreter, only *PyCodeObject) {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	executingFrames(interp, only, func(frame *_PyInterpreterFrame, co *PyCodeObject, _ bool) {
		if md := co.coMonitoring; md == nil || md.active[PY_MONITORING_EVENT_LINE] == 0 {
			keep := uint8(monPendingRedirect | monKeepRegisters | monPendingArrive)
			if md != nil && md.active != ([_PY_MONITORING_LOCAL_EVENTS]uint8{}) {
				keep |= monPendingGeneral
			}
			frame.monPending &= keep
		}
		if frame.monPending&(monPendingRedirect|monPendingArrive) == 0 {
			// The instruction before the next one is the one that runs now, such
			// as the call that turned the tool on.
			frame.monNext = lineArrival(frame.instrPtr, arriveFrom)
		}
	})
	executingFrames(interp, only, func(frame *_PyInterpreterFrame, co *PyCodeObject, waits bool) {
		if waits && only == nil {
			updateWaitingCode(interp, co)
		} else {
			updateCodeInstrumentation(interp, co)
		}
		// The event after a call is only for a call that runs now: one
		// that has ended while the tool was off has none left, and the
		// frame may come to the instruction after it on another way. Nor does the
		// one at instrPtr run where the frame only goes on there: a callback has
		// jumped to it, or runs before the frame comes to it, or after it has raised.
		if !frame.atStore() {
			monitoringForgetStore(frame)
			if md := co.coMonitoring; md != nil && frame.monPending&(monPendingRedirect|monPendingArrive|monKeepRegisters) == 0 {
				monitoringPendInstruction(frame, co, md, frame.instrPtr)
			}
		}
	})
}

// executingFrames calls f for each frame of the threads, and for those that wait in
// greenlets, which run code, or only for those of the code object only. The caller
// has the lock of the threads.
func executingFrames(interp *Interpreter, only *PyCodeObject, f func(frame *_PyInterpreterFrame, co *PyCodeObject, waits bool)) {
	chain := func(frame *_PyInterpreterFrame, waits bool) {
		for ; frame != nil; frame = frame.previous {
			if Py_IS_TYPE(objectValue(frame.fExecutable), &PyCode_Type) {
				if co := cast[PyCodeObject](frame.fExecutable); only == nil || co == only {
					f(frame, co, waits)
				}
			}
		}
	}
	for t := interp.threads.head; t != nil; t = t.next {
		chain(t.currentFrame, false)
	}
	for t := interp.threads.head; t != nil; t = t.next {
		for r := range t.waitingGreenlets {
			chain(r.currentFrame, true)
		}
	}
}

// monitoringAnyEvents reports whether a tool has global events, or local
// events on a code object that has not been deleted. The opcode events of
// sys.settrace are none while no thread has a trace function: nothing is called for
// them, and those of a function that never runs again would keep monitoring on, and
// the whole program slow. Code that is executing keeps them for the next trace function,
// or until its next instruction (monWrapOpcodesEnd).
func monitoringAnyEvents(interp *Interpreter) bool {
	if monitoringGlobalEvents(interp) {
		return true
	}
	for _, co := range interp.monitoring.instrumented {
		if monitoringHasLocalEvents(interp, co.coMonitoring, interp.sysTracingThreads != 0) {
			return true
		}
	}
	return false
}

// monitoringGlobalEvents reports whether a tool has global events.
func monitoringGlobalEvents(interp *Interpreter) bool {
	return interp.monitoring.tools != [_PY_MONITORING_UNGROUPED_EVENTS]uint8{}
}

// monitoringDeinstrumentAll restores every instrumented code object, once no
// tool has events. Only the FOR_ITERs that have not run since they had one stay
// wrapped until they do, as C keeps that in their counters, and code with the opcode
// events of sys.settrace that is executing, until its next instruction.
func monitoringDeinstrumentAll(interp *Interpreter) {
	waiting := codeOfWaitingGreenlets(interp)
	for _, co := range interp.monitoring.instrumented {
		md := co.coMonitoring
		general := slices.DeleteFunc(md.generalOnce(co), func(pc int) bool { return md.generic[pc].Op != bytecode.OpForIter })
		made, waits := md.made, waiting[co] && !md.localChanged
		opcodes := md.localEvents[PY_MONITORING_SYS_TRACE_ID]&(1<<PY_MONITORING_EVENT_INSTRUCTION) != 0 &&
			md.localVersions[PY_MONITORING_SYS_TRACE_ID] == interp.monitoring.toolVersions[PY_MONITORING_SYS_TRACE_ID] &&
			co.coFlags&CO_NO_MONITORING_EVENTS == 0
		if opcodes && !codeExecutes(interp, co) {
			// A frame that begins or is resumed asks for them again, and no other
			// can run: so code that nobody runs loses them now.
			md.localEvents[PY_MONITORING_SYS_TRACE_ID] &^= 1 << PY_MONITORING_EVENT_INSTRUCTION
			made[PY_MONITORING_EVENT_INSTRUCTION] &^= 1 << PY_MONITORING_SYS_TRACE_ID
			opcodes = false
		}
		changed := opcodes && md.localChanged
		restoreCodeInstructions(co, md)
		md.active = [_PY_MONITORING_LOCAL_EVENTS]uint8{}
		if !waits {
			made = md.active
			md.disabled = nil
			md.disabledRows = [_PY_MONITORING_LOCAL_EVENTS]uint8{}
		}
		if opcodes || len(general) != 0 && co.coAOT == nil {
			instrumentCode(co, md, general, opcodes)
			md.idle = true
		}
		md.made = made
		md.localChanged = changed
		md.version = 0
		md.registered = false
	}
	clear(interp.monitoring.instrumented)
	interp.monitoring.instrumented = interp.monitoring.instrumented[:0]
	// The instructions that run now have no events after them.
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	executingFrames(interp, nil, func(frame *_PyInterpreterFrame, _ *PyCodeObject, _ bool) { monitoringForgetStore(frame) })
}

// codeExecutes reports whether a frame of co is on the stack of a thread or waits in a
// greenlet.
func codeExecutes(interp *Interpreter, co *PyCodeObject) (executes bool) {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	executingFrames(interp, co, func(*_PyInterpreterFrame, *PyCodeObject, bool) { executes = true })
	return executes
}

// codeOfWaitingGreenlets returns the code of the functions that wait in greenlets
// and do not run elsewhere, or nil.
func codeOfWaitingGreenlets(interp *Interpreter) map[*PyCodeObject]bool {
	var waiting map[*PyCodeObject]bool
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		for r := range t.waitingGreenlets {
			for frame := r.currentFrame; frame != nil; frame = frame.previous {
				if Py_IS_TYPE(objectValue(frame.fExecutable), &PyCode_Type) {
					if waiting == nil {
						waiting = map[*PyCodeObject]bool{}
					}
					waiting[cast[PyCodeObject](frame.fExecutable)] = true
				}
			}
		}
	}
	for t := interp.threads.head; t != nil; t = t.next {
		for frame := t.currentFrame; frame != nil; frame = frame.previous {
			if Py_IS_TYPE(objectValue(frame.fExecutable), &PyCode_Type) {
				delete(waiting, cast[PyCodeObject](frame.fExecutable))
			}
		}
	}
	return waiting
}

// monitoringSetActive publishes whether monitoring is on to every thread.
func monitoringSetActive(interp *Interpreter, on bool) {
	interp.monitoring.active = on
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		t.setMonitoringActive(on)
	}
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
		if was || len(interp.monitoring.instrumented) != 0 {
			// Without an event before, a frame that does not run has got
			// f_trace_opcodes.
			monitoringDeinstrumentAll(interp)
		}
		if was {
			monitoringSetActive(interp, false)
		}
		return
	}
	if !was {
		monitoringSetActive(interp, true)
	}
	instrumentExecutingCode(interp, nil)
}

// monitoringSetLocalEvents is _PyMonitoring_SetLocalEvents: only co is
// instrumented again while some tool has events.
func monitoringSetLocalEvents(ts *ThreadState, co *PyCodeObject, tool, events int) {
	interp := ts.interp
	md := co.monitoring()
	had := 0
	if md.localVersions[tool] == interp.monitoring.toolVersions[tool] {
		had = int(md.localEvents[tool])
	}
	md.localEvents[tool] = uint16(events)
	md.localVersions[tool] = interp.monitoring.toolVersions[tool]
	if had == events {
		return
	}
	md.localChanged = true
	// The code object joins the instrumented ones, as CPython instruments
	// it at once (force_instrument_lock_held): local events alone turn
	// monitoring on, and they need no global event of any tool.
	monitoringRegisterCode(interp, co, md)
	if !interp.monitoring.active || events == 0 && !monitoringGlobalEvents(interp) {
		monitoringVersionChanged(ts)
		return
	}
	instrumentExecutingCode(interp, co)
	updateCodeInstrumentation(interp, co)
}

// monitoringToolsForLocation is the tool mask before callbacks of event at
// pc. The other events (the exception events, which are not tied to an
// instruction) take the global tools and the valid local tools of the code
// object, as get_tools_for_instruction does with active_monitors.
func monitoringToolsForLocation(ts *ThreadState, co *PyCodeObject, event, pc int) uint8 {
	if event < _PY_MONITORING_LOCAL_EVENTS {
		return monitoringEventTools(co, event, pc)
	}
	return monitoringOtherTools(ts, co, event, pc)
}

// monitoringOtherTools is monitoringToolsForLocation for the events that are
// not tied to an instruction.
func monitoringOtherTools(ts *ThreadState, co *PyCodeObject, event, pc int) uint8 {
	if event == PY_MONITORING_EVENT_C_RETURN || event == PY_MONITORING_EVENT_C_RAISE {
		return monitoringEventTools(co, PY_MONITORING_EVENT_CALL, pc)
	}
	tools := monitoringGlobalTools(ts.interp, event)
	if md := co.coMonitoring; md != nil {
		tools |= monitoringLocalTools(ts.interp, md, event)
	}
	return tools
}

// monitoringLocalTools returns the tools that asked for event on the code
// object of md and still own their tool id.
func monitoringLocalTools(interp *Interpreter, md *pyCodeMonitoring, event int) uint8 {
	var tools uint8
	for tool := 0; tool < PY_MONITORING_TOOL_IDS; tool++ {
		if md.localEvents[tool]&uint16(1<<event) != 0 && md.localVersions[tool] == interp.monitoring.toolVersions[tool] {
			tools |= 1 << tool
		}
	}
	return tools
}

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
// guard and what_event, for an event at the instruction pc. It returns 1 for
// DISABLE, 0 for another result and -1 for an exception.
func callOneMonitoring(ts *ThreadState, tool, event, pc int, args []Value) int {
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
	res := NULL
	if (event == PY_MONITORING_EVENT_BRANCH_LEFT || event == PY_MONITORING_EVENT_BRANCH_RIGHT) &&
		Py_TYPE(callable) == &_PyLegacyBranchEventHandler_Type {
		res = callLegacyBranchHandler(ts, asLegacyBranchEventHandler(callable), pc, args, nil)
	} else {
		res = PyObject_Vectorcall(ts, callable, args, nil)
	}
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

// monitoringFire calls the callbacks of event at pc, the index of an
// instruction. args are the event-specific objects after code and offset; the
// destination of a jump or a branch is the index of an instruction too
// (monitoringOffsets).
func monitoringFire(ts *ThreadState, frame *_PyInterpreterFrame, event, pc int, eventArgs ...Value) int {
	if ts.tracing != 0 || ts.unwinds {
		return 0
	}
	co := cast[PyCodeObject](frame.fExecutable)
	tools := monitoringToolsForLocation(ts, co, event, pc)
	if tools == 0 {
		return 0
	}
	// The arguments are in an array of the thread: a callee does not keep them
	// (call.go). An event of a callback (under sys.call_tracing) finds the
	// array in use, and makes one of its own.
	buf := ts.monitoringArgs
	ts.monitoringArgs = nil
	if buf == nil {
		buf = new([monitoringMaxArgs]Value)
	}
	buf[0] = co.value()
	n := 1
	if event != PY_MONITORING_EVENT_LINE {
		buf[1] = MakeInt(int64(pc))
		n = 2
	}
	n += copy(buf[n:], eventArgs)
	args := buf[:n:n]
	res := monitoringCallTools(ts, frame, co, event, pc, tools, args)
	clear(args)
	ts.monitoringArgs = buf
	if f := frame.frameObj; f != nil && f.fLineno > 0 {
		// A callback has assigned f_lineno. The line holds until the callbacks
		// end, and then the frame has that of its instruction again.
		f.fLineno = 0
	}
	return res
}

// monitoringMaxArgs is the largest number of arguments of a callback: the
// code object, the offset, the callable and its first argument.
const monitoringMaxArgs = 4

// monitoringOffsets replaces the indices of instructions in the arguments of a
// callback by the offsets that Python code sees (codeunits.go), for any event but
// LINE, which has the line instead.
func monitoringOffsets(co *PyCodeObject, event, pc int, args []Value) {
	switch event {
	case PY_MONITORING_EVENT_INSTRUCTION, PY_MONITORING_EVENT_CALL:
		args[1] = MakeInt(int64(codeOffset(co, pc)))
	case PY_MONITORING_EVENT_JUMP, PY_MONITORING_EVENT_BRANCH_LEFT, PY_MONITORING_EVENT_BRANCH_RIGHT:
		dest64, _ := longValue(args[2])
		src, dest := eventOffset(co, event, pc, int(dest64))
		args[1], args[2] = MakeInt(int64(src)), MakeInt(int64(dest))
	default:
		offset, _ := eventOffset(co, event, pc, 0)
		args[1] = MakeInt(int64(offset))
	}
}

// monitoringCallTools calls the callbacks of the tools, from the highest: the
// ones of sys.settrace and sys.setprofile, which get the indices of
// instructions, are before the others.
func monitoringCallTools(ts *ThreadState, frame *_PyInterpreterFrame, co *PyCodeObject, event, pc int, tools uint8,
	args []Value) int {
	// A third argument of INSTRUCTION, which no callback gets, says that the
	// event is of the instruction after the call at pc (monWrapAfterCall).
	afterCall := event == PY_MONITORING_EVENT_INSTRUCTION && len(args) > 2
	if afterCall {
		args = args[:2]
	}
	oldFrame := ts.whatFrame
	ts.whatFrame = frame
	defer func() { ts.whatFrame = oldFrame }()
	offsets := event == PY_MONITORING_EVENT_LINE
	for tools != 0 {
		tool := 7
		for tools&(1<<tool) == 0 {
			tool--
		}
		tools &^= 1 << tool
		if tool < PY_MONITORING_SYS_PROFILE_ID && !offsets {
			offsets = true
			monitoringOffsets(co, event, pc, args)
			if afterCall {
				args[1] = MakeInt(int64(afterCallOffset(co, pc)))
			}
		}
		res := callOneMonitoring(ts, tool, event, pc, args)
		if res < 0 {
			return -1
		}
		if res > 0 && monitoringDisable(ts, frame, co, tool, event, pc) < 0 {
			return -1
		}
	}
	return 0
}

// monitoringDisable handles a callback that returned DISABLE for event at pc
// (call_instrumentation_vector's DISABLE branch). It returns -1 with an
// exception set for an event that cannot be disabled.
//
//go:noinline
func monitoringDisable(ts *ThreadState, frame *_PyInterpreterFrame, co *PyCodeObject, tool, event, pc int) int {
	if event >= _PY_MONITORING_UNGROUPED_EVENTS {
		PyErr_Format(ts, PyExc_ValueError, "Cannot disable %s events. Callback removed.", monitoringEventNames[event])
		ts.interp.monitoring.callables[tool][event] = NULL
		return -1
	}
	md := co.monitoring()
	if event >= _PY_MONITORING_LOCAL_EVENTS {
		// remove_local_tool: an event that is not tied to an instruction is
		// disabled for this tool on the code object.
		md.localEvents[tool] &^= uint16(1 << event)
		return 0
	}
	md.disable(event, pc, tool)
	if pc >= len(md.generic) {
		// The INSTRUCTION event of the store of the instruction that frame is at.
		md.stale(frame.instrPtr)
		md.stale(frame.instrPtr + 1)
		return 0
	}
	// The instruction that runs now goes on as the one that it was when it began.
	md.stale(pc)
	switch event {
	case PY_MONITORING_EVENT_LINE, PY_MONITORING_EVENT_INSTRUCTION:
		if event == PY_MONITORING_EVENT_INSTRUCTION || md.generic[pc].Op != bytecode.OpForIter || !behindExtendedArg(co, pc) {
			frame.monPending |= monPendingWarmup
		}
	case PY_MONITORING_EVENT_BRANCH_RIGHT, PY_MONITORING_EVENT_STOP_ITERATION:
		// Those of another instruction in C: POP_ITER, END_FOR, a jump.
	default:
		if pc < len(md.wrappers) && md.wrappers[pc] != 0 {
			md.wrappers[pc] |= monWrapWarmup
		}
	}
	if pc+1 < len(md.wrappers) && md.wrappers[pc+1]&(monWrapJump|monWrapAfterCall) != 0 {
		md.stale(pc + 1)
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
// raised, the result is ^dest: as in INSTRUMENTED_JUMP, the traceback has the
// jump, and the RAISE event and the search for a handler have the destination.
func monitoringJump(ts *ThreadState, frame *_PyInterpreterFrame, event, src, dest int) int {
	return monitoringJumpFrom(ts, frame, event, src, dest, src)
}

// monitoringJumpFrom is monitoringJump where the instruction before dest is
// from.
func monitoringJumpFrom(ts *ThreadState, frame *_PyInterpreterFrame, event, src, dest, from int) int {
	if event == PY_MONITORING_EVENT_BRANCH_RIGHT {
		monitoringForgetStore(frame) // the end of a loop, whose variable gets no value
	}
	if ts.tracing != 0 || ts.unwinds {
		return dest
	}
	co := cast[PyCodeObject](frame.fExecutable)
	if co.coMonitoring.eventTools(event, src) == 0 {
		frame.monNext = co.coMonitoring.arriveWatched(co, dest, monitoringLine(co, from))
		return dest
	}
	before := frame.instrPtr
	failed := monitoringFire(ts, frame, event, src, MakeInt(int64(dest))) != 0
	if event == PY_MONITORING_EVENT_BRANCH_RIGHT {
		monitoringForgetStore(frame) // the callback can have turned INSTRUCTION on
	}
	redirected := monitoringRedirected(frame)
	if redirected && !failed && frame.instrPtr == before && (dest == before || isPlainJump(monitoringBaseOp(co, before))) {
		// The callback has jumped to the instruction that jumps: it goes where
		// that one goes. (A conditional jump and the like run again: the
		// registers are what they were before it.)
		frame.monNext = co.coMonitoring.arriveWatched(co, dest, monitoringLine(co, from))
		return dest
	}
	if redirected {
		dest = frame.instrPtr
	}
	if failed {
		if f := _PyFrame_GetFrameObject(frame); f != nil {
			PyTraceBack_Here(ts, f)
		}
		monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_RAISE, dest)
		monitoringNotRun(co, frame.localsplus, dest)
		return ^dest
	}
	if !redirected {
		frame.monNext = co.coMonitoring.arriveWatched(co, dest, monitoringLine(co, from))
		return dest
	}
	dest, failed = monitoringRedirect(ts, frame)
	if failed {
		return ^dest
	}
	return dest
}

// monitoringRedirected reports whether a callback has assigned f_lineno in the
// event that has just ended, and forgets it.
func monitoringRedirected(frame *_PyInterpreterFrame) bool {
	redirected := frame.monPending&monPendingRedirect != 0
	frame.monPending &^= monPendingRedirect
	return redirected
}

// monitoringRedirect returns the pc where a frame goes on after a callback has
// assigned f_lineno, and whether an exception is pending. A jump to the line of
// the def runs RESUME again, with its event.
func monitoringRedirect(ts *ThreadState, frame *_PyInterpreterFrame) (int, bool) {
	pc := frame.instrPtr
	if pc != int(cast[PyCodeObject](frame.fExecutable).coFirsttraceable) {
		return pc, false
	}
	return monitoringFrameEntry(ts, frame, pc)
}

// monitoringBranch fires the event of a conditional jump and, with jumpAfter,
// the one of the JUMP that CPython has where the branch goes to: it ends a
// chain of comparisons (bytecode.InstrFlagJumpAfterTaken).
func monitoringBranch(ts *ThreadState, frame *_PyInterpreterFrame, event, src, dest int, jumpAfter bool) int {
	to := monitoringJump(ts, frame, event, src, dest)
	if jumpAfter && to == dest {
		to = monitoringJump(ts, frame, PY_MONITORING_EVENT_JUMP, src, dest)
	}
	return to
}

// monitoringFrameEntry performs orochi's RESUME analogue: updates lazy
// instrumentation and fires PY_START or PY_RESUME. It returns the pc to use
// and whether an exception is pending.
func monitoringFrameEntry(ts *ThreadState, frame *_PyInterpreterFrame, pc int) (int, bool) {
	co := cast[PyCodeObject](frame.fExecutable)
	ensureCodeInstrumentation(ts.interp, co)
	md := co.coMonitoring
	if md == nil {
		// CO_NO_MONITORING_EVENTS
		return pc, false
	}
	at, next := -1, pc
	event := PY_MONITORING_EVENT_PY_START
	if first := int(co.coFirsttraceable); pc == first {
		// A new frame (or the first resumption of a generator): whatever
		// state the frame struct held belongs to its previous use.
		at = first
		if isLineResume(co, md.generic, first) {
			next = first + 1
		}
	} else if pc > 0 && pc <= len(co.code) && monitoringBaseOp(co, pc-1) == bytecode.OpYield {
		at = pc - 1
		event = PY_MONITORING_EVENT_PY_RESUME
	}
	if at < 0 {
		return pc, false
	}
	frame.monPending = 0
	if md.eventTools(event, at) == 0 {
		// CPython does not fire the line event of the instruction after RESUME
		// when it is on RESUME's own line (an empty module, "def f(): pass")
		// unless RESUME is instrumented, that is, unless a tool has PY_START.
		frame.monNext = md.arriveWatched(co, next, monitoringLine(co, at))
		if event == PY_MONITORING_EVENT_PY_RESUME {
			md.setResumed(at)
		} else if frame.monNext == 0 {
			md.quietEntry = ts.interp.monitoring.version
		}
		return pc, false
	}
	frame.monNext = lineArrival(next, arriveFires)
	frame.monPending = monPendingArrive
	oldInstr := frame.instrPtr
	// CPython's RESUME after a YIELD_VALUE has the location of the yield, so
	// the frame reports the yield's line (f_lineno) while the event runs, and
	// the event's offset is the one of the yield.
	frame.instrPtr = at
	failed := monitoringFire(ts, frame, event, at) != 0
	frame.monPending &^= monPendingArrive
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

func monitoringIntArg(ts *ThreadState, v Value) (int, bool) {
	x := PyLong_AsInt(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return 0, false
	}
	return x, true
}

func monitoringCheckTool(ts *ThreadState, tool int) bool {
	if tool < 0 || tool >= PY_MONITORING_SYS_PROFILE_ID {
		PyErr_Format(ts, PyExc_ValueError, "invalid tool %d (must be between 0 and 5)", tool)
		return false
	}
	return true
}

func monitoring_use_tool_id(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "use_tool_id", len(args), 2, 2) {
		return NULL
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

func monitoring_clear_tool_id(ts *ThreadState, module Value, arg Value) Value {
	tool, ok := monitoringIntArg(ts, arg)
	if !ok || !monitoringCheckTool(ts, tool) {
		return NULL
	}
	if !ts.interp.monitoring.toolNames[tool].IsNULL() {
		monitoringClearTool(ts, tool)
	}
	return Py_None
}

func monitoring_free_tool_id(ts *ThreadState, module Value, arg Value) Value {
	tool, ok := monitoringIntArg(ts, arg)
	if !ok || !monitoringCheckTool(ts, tool) {
		return NULL
	}
	if !ts.interp.monitoring.toolNames[tool].IsNULL() {
		monitoringClearTool(ts, tool)
	}
	ts.interp.monitoring.toolNames[tool] = NULL
	return Py_None
}

func monitoring_get_tool(ts *ThreadState, module Value, arg Value) Value {
	tool, ok := monitoringIntArg(ts, arg)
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
	if !_PyArg_CheckPositional(ts, "register_callback", len(args), 3, 3) {
		return NULL
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok {
		return NULL
	}
	event, ok := monitoringIntArg(ts, args[1])
	if !ok || !monitoringCheckTool(ts, tool) {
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
	if md.generic[pc].Op == bytecode.OpForIter && md.lineInstrumented(co, pc) ||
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
	offset, _ := longValue(args[1])
	return callLegacyBranchHandler(ts, self, branchAtOffset(asCode(args[0]), int(offset)), args, kwnames)
}

// callLegacyBranchHandler calls the callback of the BRANCH event for the branch
// at the instruction pc.
func callLegacyBranchHandler(ts *ThreadState, self *_PyLegacyBranchEventHandler, pc int, args []Value, kwnames *TupleObject) Value {
	code := asCode(args[0])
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

func monitoring_get_events(ts *ThreadState, module Value, arg Value) Value {
	tool, ok := monitoringIntArg(ts, arg)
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
	if local && (eventSet < 0 || eventSet >= 1<<_PY_MONITORING_UNGROUPED_EVENTS) {
		PyErr_Format(ts, PyExc_ValueError, "invalid local event set 0x%x", uint32(eventSet))
		return 0, false
	}
	return eventSet, true
}

// monitoringSetEvents is _PyMonitoring_SetEvents.
func monitoringSetEvents(ts *ThreadState, tool, eventSet int) {
	if monitoringGetEvents(ts.interp, tool) == eventSet {
		return
	}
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
	if !_PyArg_CheckPositional(ts, "set_events", len(args), 2, 2) {
		return NULL
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok {
		return NULL
	}
	eventSet, ok := monitoringIntArg(ts, args[1])
	if !ok || !monitoringCheckTool(ts, tool) {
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
	if !_PyArg_CheckPositional(ts, "get_local_events", len(args), 2, 2) {
		return NULL
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok {
		return NULL
	}
	if !PyCode_Check(args[1]) {
		PyErr_SetString(ts, PyExc_TypeError, "code must be a code object")
		return NULL
	}
	if !monitoringCheckTool(ts, tool) {
		return NULL
	}
	co := asCode(args[1])
	if co.coMonitoring == nil {
		return MakeInt(0)
	}
	return MakeInt(int64(co.coMonitoring.localEvents[tool]))
}

func monitoring_set_local_events(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "set_local_events", len(args), 3, 3) {
		return NULL
	}
	tool, ok := monitoringIntArg(ts, args[0])
	if !ok {
		return NULL
	}
	eventSet, ok := monitoringIntArg(ts, args[2])
	if !ok {
		return NULL
	}
	if !PyCode_Check(args[1]) {
		PyErr_SetString(ts, PyExc_TypeError, "code must be a code object")
		return NULL
	}
	if !monitoringCheckTool(ts, tool) {
		return NULL
	}
	eventSet, ok = monitoringCheckEventSet(ts, eventSet, true)
	if !ok {
		return NULL
	}
	co := asCode(args[1])
	if ts.interp.monitoring.toolNames[tool].IsNULL() {
		PyErr_Format(ts, PyExc_ValueError, "tool %d is not in use", tool)
		return NULL
	}
	monitoringSetLocalEvents(ts, co, tool, eventSet)
	return Py_None
}

func monitoring_restart_events(ts *ThreadState, module Value) Value {
	interp := ts.interp
	/* We want to ensure that:
	 * last restart version > instrumented version for all code objects
	 * last restart version < current version
	 */
	interp.monitoring.version++
	interp.monitoring.restartVersion = interp.monitoring.version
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
	{MlName: "use_tool_id", MlMeth: methFastcall(monitoring_use_tool_id), MlFlags: METH_FASTCALL, MlDoc: "use_tool_id($module, tool_id, name, /)\n--\n\n"},
	{MlName: "clear_tool_id", MlMeth: methO(monitoring_clear_tool_id), MlFlags: METH_O, MlDoc: "clear_tool_id($module, tool_id, /)\n--\n\n"},
	{MlName: "free_tool_id", MlMeth: methO(monitoring_free_tool_id), MlFlags: METH_O, MlDoc: "free_tool_id($module, tool_id, /)\n--\n\n"},
	{MlName: "get_tool", MlMeth: methO(monitoring_get_tool), MlFlags: METH_O, MlDoc: "get_tool($module, tool_id, /)\n--\n\n"},
	{MlName: "register_callback", MlMeth: methFastcall(monitoring_register_callback), MlFlags: METH_FASTCALL, MlDoc: "register_callback($module, tool_id, event, func, /)\n--\n\n"},
	{MlName: "get_events", MlMeth: methO(monitoring_get_events), MlFlags: METH_O, MlDoc: "get_events($module, tool_id, /)\n--\n\n"},
	{MlName: "set_events", MlMeth: methFastcall(monitoring_set_events), MlFlags: METH_FASTCALL, MlDoc: "set_events($module, tool_id, event_set, /)\n--\n\n"},
	{MlName: "get_local_events", MlMeth: methFastcall(monitoring_get_local_events), MlFlags: METH_FASTCALL, MlDoc: "get_local_events($module, tool_id, code, /)\n--\n\n"},
	{MlName: "set_local_events", MlMeth: methFastcall(monitoring_set_local_events), MlFlags: METH_FASTCALL, MlDoc: "set_local_events($module, tool_id, code, event_set, /)\n--\n\n"},
	{MlName: "restart_events", MlMeth: methNoargs(monitoring_restart_events), MlFlags: METH_NOARGS, MlDoc: "restart_events($module, /)\n--\n\n"},
	{MlName: "_all_events", MlMeth: methNoargs(monitoring__all_events), MlFlags: METH_NOARGS, MlDoc: "_all_events($module, /)\n--\n\n"},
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

// monitoringThrown notes that throw() or close() has resumed the frame at the
// yield at pc: its previous instruction is the RESUME after the yield, which
// hides a line event on its line only if it has run before without an event.
func monitoringThrown(frame *_PyInterpreterFrame, pc int) {
	co := cast[PyCodeObject](frame.fExecutable)
	md := co.coMonitoring
	// A generator without an instruction for RETURN_GENERATOR (code of older
	// pyc files) waits at -1 before its start.
	if md == nil || pc < 0 || pc >= len(md.resumed) || !md.resumed[pc] || monitoringEventTools(co, PY_MONITORING_EVENT_PY_RESUME, pc) != 0 {
		frame.monPending |= monPendingThrown
	}
}

// What monitoringBeforeInstruction asks the driver to do: run the returned
// instruction, continue at the returned pc (a callback assigned f_lineno) or
// fail with the exception that is pending.
const (
	monStepRun = iota
	monStepRedirect
	monStepFailed
	// monStepUnwind is the failure of the event of a jump: the returned pc is
	// the one to look for a handler at (monitoringJump).
	monStepUnwind
)

// monitoringBeforeInstruction runs the events that precede an instrumented
// instruction and returns its uninstrumented generic instruction. The order
// is CPython's nesting order: LINE, INSTRUCTION, then the operation's own
// event. redirect reports that a callback assigned f_lineno; newpc is then
// the instruction to execute next. failed reports a pending exception, raised at
// the returned pc: the one that the callback has jumped to before it raised, if
// it has, as the registers are the ones for it.
func monitoringBeforeInstruction(ts *ThreadState, frame *_PyInterpreterFrame, pc int) (int, int) {
	co := cast[PyCodeObject](frame.fExecutable)
	regs := frame.localsplus
	md := co.coMonitoring
	if md == nil || pc >= len(md.wrappers) || pc >= len(md.generic) {
		PyErr_Format(ts, PyExc_SystemError, "orochi: missing monitoring data at %d", pc)
		return pc, monStepFailed
	}
	if !ts.monitoringActive {
		// The first run of a FOR_ITER since it had events: C calls a generator there.
		// Or the first of code that still has opcode events.
		monitoringForgetStore(frame)
		frame.monPending = 0
		if md.wrappers[pc]&monWrapWarmup != 0 {
			frame.monPending = monPendingWarmup
		}
		md.rewrap(co, pc)
		if pc < len(md.wrappers) && md.wrappers[pc]&monWrapOpcodesEnd != 0 && ts.tracing == 0 {
			md.endOpcodeEvents(co)
		}
		frame.instrPtr = pc
		frame.monNext = 0
		return pc, monStepRun
	}
	if ts.tracing != 0 {
		// A callback runs this code: it has no events.
		monitoringForgetStore(frame)
		frame.instrPtr = pc
		return pc, monStepRun
	}
	warmup := uint8(0)
	if md.wrappers[pc]&monWrapStale != 0 {
		if md.wrappers[pc]&monWrapWarmup != 0 {
			warmup = monPendingWarmup
		}
		md.rewrap(co, pc)
	}
	kinds := md.wrappers[pc]
	pending := frame.monPending
	if pending != 0 {
		frame.monPending = 0
		after := pending&monPendingInstruction != 0
		if after && (kinds&monWrapAfterCall == 0 || int(_PyFrame_GetFrameObject(frame).fKeptAt) != pc) {
			monitoringForgetStore(frame) // the frame does not come from the instruction before pc
			after = false
		}
		if after {
			frame.instrPtr = pc - 1
			failed := false
			if md.generic[pc-1].StoresVariable(co.coNlocalsplus) {
				failed = monitoringStore(ts, frame, co, md, pc-1) != 0
			} else {
				monitoringForgetStore(frame)
				failed = monitoringFire(ts, frame, PY_MONITORING_EVENT_INSTRUCTION, pc-1, Py_None) != 0
				monitoringForgetStore(frame) // a callback can have turned INSTRUCTION on
				frame.monPending = 0
			}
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

	if pending&monPendingJump != 0 || kinds&monWrapNotTaken != 0 {
		event, src := PY_MONITORING_EVENT_JUMP, pc-1
		if pending&monPendingJump == 0 {
			event, src = PY_MONITORING_EVENT_BRANCH_LEFT, md.sendTo(pc)
		}
		dest := monitoringJump(ts, frame, event, src, pc)
		if dest < 0 {
			return ^dest, monStepUnwind
		}
		if dest != pc {
			return dest, monStepRedirect
		}
		if md.eventTools(event, src) == 0 {
			md.stale(pc) // the event is one of another instruction
		}
		if pc < len(md.wrappers) {
			kinds = md.wrappers[pc]
		} else {
			kinds = 0
		}
	}
	if kinds&monWrapLine != 0 {
		if md.lineFires(co, frame, pc) {
			if monitoringFire(ts, frame, PY_MONITORING_EVENT_LINE, pc, MakeInt(int64(monitoringLine(co, pc)))) != 0 {
				return frame.instrPtr, monStepFailed
			}
			frame.monPending &^= monPendingRedirect
			if frame.instrPtr != pc {
				// The f_lineno setter has already made the landing line
				// current, so that its line event does not fire a second time
				// for the jump.
				dest, failed := monitoringRedirect(ts, frame)
				if failed {
					return dest, monStepFailed
				}
				return dest, monStepRedirect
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
		monitoringPendInstruction(frame, co, md, pc)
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
					// Pretend jump as we need source offset for monitoring
					send := asyncForSend(co, md.generic, pc)
					dest := monitoringJumpFrom(ts, frame, event, send, pc+1, pc)
					if dest < 0 {
						return ^dest, monStepUnwind
					}
					if dest != pc+1 {
						return dest, monStepRedirect
					}
					if md.eventTools(event, send) == 0 {
						md.stale(pc)
					}
				}
			}
		} else if isJumpAfter(generic) {
			frame.monPending |= monPendingJump
		}
	}
	frame.monPending = frame.monPending&^monPendingRedirect | warmup
	if frame.instrPtr != pc {
		return frame.instrPtr, monStepRedirect
	}
	frame.monNext = 0
	if pc < len(md.wrappers) && md.wrappers[pc]&monWrapEdge != 0 {
		next, target := waysOut(md.generic, pc)
		if !md.lineWatched(next) && !md.lineWatched(target) {
			md.stale(pc)
		} else if next < 0 || target < 0 {
			// A conditional jump says which way it goes when it does
			// (monitoringJump).
			frame.monNext = md.arriveWatched(co, max(next, target), monitoringLine(co, pc))
		}
	}
	return pc, monStepRun
}

// monitoringPendInstruction notes that the instruction at pc of frame, which
// runs co, has an INSTRUCTION event after it. The frame object keeps the index, as
// only the instruction after pc has that event, and only when the frame comes from
// pc. When pc writes a variable, the event shows the variable as it is before the
// store: the frame object keeps the value for it.
func monitoringPendInstruction(frame *_PyInterpreterFrame, co *PyCodeObject, md *pyCodeMonitoring, pc int) {
	pending := md.pendingInstruction(pc)
	if pending == 0 {
		return
	}
	frame.monPending |= pending
	f := _PyFrame_GetFrameObject(frame)
	f.fKeptAt = int32(pc + 1)
	if in := &md.generic[pc]; in.StoresVariable(co.coNlocalsplus) {
		f.withExtras().kept = frame.localsplus[in.A]
	}
}

// monitoringStore fires the INSTRUCTION event of the store that the instruction
// at pc of frame has done itself. CPython's STORE_FAST comes after the event, so
// the variable has its old value meanwhile, and keeps it when a callback raises.
// It returns -1 with an exception set then, and leaves the frame at the store
// (atStore) for the traceback.
func monitoringStore(ts *ThreadState, frame *_PyInterpreterFrame, co *PyCodeObject, md *pyCodeMonitoring, pc int) int {
	a := md.generic[pc].A
	f := _PyFrame_GetFrameObject(frame)
	x := f.withExtras()
	res := frame.localsplus[a]
	frame.localsplus[a] = x.kept
	f.fKeptAt, x.kept = frameAtStore, NULL
	n := ts.holdResult(res)
	frame.monPending = 0
	failed := monitoringFire(ts, frame, PY_MONITORING_EVENT_INSTRUCTION, monitoringStoreIndex(co, pc)) != 0
	ts.dropResults(n)
	if failed {
		return -1
	}
	frame.monPending = 0
	f.fKeptAt = 0
	frame.localsplus[a] = res
	return 0
}

// monitoringStoreIndex returns the index of the store that the instruction at pc
// of co, which has been instrumented, does itself.
func monitoringStoreIndex(co *PyCodeObject, pc int) int {
	if md := co.coMonitoring; pc < len(md.stores) {
		return int(md.stores[pc])
	}
	return bytecode.StoreIndex(monitoringBaseInstructions(co), co.coNlocalsplus, pc)
}

// monitoringLasti returns the index of the instruction that frame is at, or of its
// store, for the RERAISE of a handler, which gives it to monitoringSetLasti.
func monitoringLasti(frame *_PyInterpreterFrame) int {
	if frame.atStore() {
		return monitoringStoreIndex(cast[PyCodeObject](frame.fExecutable), frame.instrPtr)
	}
	return frame.instrPtr
}

// monitoringSetLasti puts frame back at the instruction or the store lasti.
func monitoringSetLasti(frame *_PyInterpreterFrame, lasti int) {
	frame.instrPtr, frame.monPending = lasti, monKeepRegisters
	co := cast[PyCodeObject](frame.fExecutable)
	store := len(co.code)
	if lasti < store {
		return
	}
	instrs := monitoringBaseInstructions(co)
	for pc := range instrs {
		if !instrs[pc].StoresVariable(co.coNlocalsplus) {
			continue
		}
		if store == lasti {
			frame.instrPtr = pc
			_PyFrame_GetFrameObject(frame).fKeptAt = frameAtStore
			return
		}
		store++
	}
}

// monitoringForgetStore is called when the instruction of frame has raised or does
// not run, when a callback of the event of its store has raised, and at the end of a
// loop: no event of a store or a call comes after it, and the frame object does not
// keep the old value of the variable any longer.
func monitoringForgetStore(frame *_PyInterpreterFrame) {
	frame.monPending &^= monPendingInstruction
	if f := frame.frameObj; f != nil && f.fKeptAt > 0 {
		f.fKeptAt = 0
		if f.extras != nil {
			f.extras.kept = NULL
		}
	}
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
	if at, ok := resumeChecksPeriodic(code, pc); ok && ts.evalBreaker() {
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
	return monitoringEventTools(cast[PyCodeObject](frame.fExecutable), PY_MONITORING_EVENT_CALL, pc) != 0
}

// monitoringFinishCCall reports C_RETURN or C_RAISE for a completed non-Python
// call. It returns whether execution must fail. C_RAISE is protected so the
// call's own exception remains the visible one when the callback succeeds.
// The callable and the first argument are those of the CALL event: the
// registers of the call window still hold them.
func monitoringFinishCCall(ts *ThreadState, frame *_PyInterpreterFrame, pc int, raised bool) bool {
	in := &cast[PyCodeObject](frame.fExecutable).coMonitoring.generic[pc]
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

// monitoringExceptionHandled is the EXCEPTION_HANDLED event of an exception
// that unwinding hands to the handler at pc, which keeps it in register reg.
// It leaves the frame at pc (the handler's registers are live there). The
// callbacks see the line of the instruction that raised as f_lineno, as in
// CPython, whose frame is still there, and the handler as the offset.
func monitoringExceptionHandled(ts *ThreadState, frame *_PyInterpreterFrame, pc int, reg int) int {
	co := cast[PyCodeObject](frame.fExecutable)
	raised := frame.instrPtr
	frame.instrPtr = pc
	// The previous instruction of the handler is the one that raised.
	from := monitoringLine(co, raised)
	switch monitoringBaseOp(co, pc) {
	case bytecode.OpPushExcInfo, bytecode.OpCleanupThrow, bytecode.OpEndAsyncFor:
		if frame.monPending&monPendingThrown != 0 {
			from = -1
		}
	default:
		// orochi: CPython's handler begins with operations on the stack that
		// have no line.
		from = -1
	}
	frame.monPending = 0
	frame.monNext = arriveAt(co, pc, from)
	exc := frame.localsplus[reg]
	if exc.IsNULL() {
		return 0
	}
	if ts.tracing != 0 || ts.unwinds || monitoringToolsForLocation(ts, co, PY_MONITORING_EVENT_EXCEPTION_HANDLED, pc) == 0 {
		return 0
	}
	if f := _PyFrame_GetFrameObject(frame); f != nil {
		line := int(monitoringLine(co, raised))
		if line < 0 {
			line = frameNoLine
		}
		old := f.fLineno
		f.fLineno = line
		defer func() { f.fLineno = old }()
	}
	frame.monPending = monPendingArrive
	res := monitoringFire(ts, frame, PY_MONITORING_EVENT_EXCEPTION_HANDLED, pc, exc)
	frame.monPending &^= monPendingArrive
	return res
}

// monitoringFireCurrentException fires an exception event with the raised
// exception both as its argument and as the protected exception state. It is
// small enough to be inlined, so that the exception paths of a program with no
// tool cost one test of the flag.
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
	if frame.atStore() {
		if pc == frame.instrPtr { // not that of a RERAISE
			pc = monitoringStoreIndex(cast[PyCodeObject](frame.fExecutable), pc)
		}
	} else {
		monitoringForgetStore(frame)
	}
	err := monitoringFireProtected(ts, frame, event, pc, exc)
	monitoringForgetStore(frame) // a callback can have turned INSTRUCTION on
	return err
}

// instrBaseOp is the operation of in, the instruction at pc of code, without
// the marker of instrumentation and not in a run-time form.
func instrBaseOp(code *PyCodeObject, in *bytecode.Instr, pc int) bytecode.Op {
	if in.Op == opMonitoring {
		return code.coMonitoring.generic[pc].Op
	}
	return in.Op.Base()
}

// monitoringWatches reports whether one of the instructions from up to, but not
// with, to of co has work of sys.monitoring.
func monitoringWatches(co *PyCodeObject, from, to int) bool {
	md := co.coMonitoring
	return md != nil && md.inPlace && slices.ContainsFunc(md.wrappers[from:to], func(wrap uint16) bool { return wrap != 0 })
}

// monitoringBaseOp returns the uninstrumented operation at pc, not in a
// run-time form.
func monitoringBaseOp(co *PyCodeObject, pc int) bytecode.Op {
	if pc < 0 || pc >= len(co.code) {
		return 0
	}
	if md := co.coMonitoring; md != nil && md.inPlace && pc < len(md.wrappers) && md.wrappers[pc] != 0 {
		return md.generic[pc].Op
	}
	return co.code[pc].Op.Base()
}

// monitoringForIterEvents reports whether a tool has events of FOR_ITER in co,
// disabled ones too.
func monitoringForIterEvents(co *PyCodeObject) bool {
	md := co.coMonitoring
	return md != nil && md.active[PY_MONITORING_EVENT_BRANCH_LEFT]|md.active[PY_MONITORING_EVENT_BRANCH_RIGHT]|
		md.active[PY_MONITORING_EVENT_STOP_ITERATION] != 0
}

// monitoringForIterGen reports whether the FOR_ITER at pc, which has or had events,
// runs the frame of the generator iter as FOR_ITER_GEN: when the generator
// ends, INSTRUMENTED_END_FOR then has a STOP_ITERATION event, and otherwise
// FOR_ITER has a RAISE event for a StopIteration with a value. A FOR_ITER with
// an event of its own (BRANCH_LEFT, LINE, INSTRUCTION) stays what it is, and
// runs once more as that after the event is disabled (adaptive_counter_warmup).
// orochi: specialize() turns a FOR_ITER into FOR_ITER_GEN when it runs for the
// second time; here it is one from the start.
func monitoringForIterGen(frame *_PyInterpreterFrame, code *PyCodeObject, pc int, iter Value) bool {
	md := code.coMonitoring
	return frame.monPending&monPendingWarmup == 0 && PyGen_CheckExact(iter) && _PyGen_CAST(iter).giFrameState < FRAME_EXECUTING &&
		!md.lineInstrumented(code, pc) && md.eventTools(PY_MONITORING_EVENT_INSTRUCTION, pc) == 0 &&
		md.eventTools(PY_MONITORING_EVENT_BRANCH_LEFT, pc) == 0
}

// monitoringForIterEnters notes whether C calls the generator whose frame the
// FOR_ITER at pc enters, since a tool has a LINE or INSTRUCTION event there: a tool
// that begins meanwhile sees that at the end.
func monitoringForIterEnters(frame *_PyInterpreterFrame, code *PyCodeObject, pc int) {
	frame.monPending &^= monPendingGeneral
	if md := code.coMonitoring; md != nil && (md.lineInstrumented(code, pc) || md.eventTools(PY_MONITORING_EVENT_INSTRUCTION, pc) != 0) {
		frame.monPending |= monPendingGeneral
	}
}

// monitoringForIterReturns reports the end of the generator whose frame the
// FOR_ITER at pc has entered: the STOP_ITERATION event of END_FOR, or, if C has
// called the generator, the RAISE event for a StopIteration with a value.
func monitoringForIterReturns(ts *ThreadState, frame *_PyInterpreterFrame, pc int, value Value) int {
	general := frame.monPending&monPendingGeneral != 0
	frame.monPending &^= monPendingGeneral
	if !general {
		return monitorStopIteration(ts, frame, pc, value)
	}
	if Is(value, Py_None) || ts.interp.monitoring.tools[PY_MONITORING_EVENT_RAISE] == 0 {
		return 0
	}
	PyErr_SetObject(ts, PyExc_StopIteration, value)
	if err := monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_RAISE, pc); err != 0 {
		return err
	}
	PyErr_SetRaisedException(ts, NULL)
	return 0
}

// monitoringEndForIterGen is INSTRUMENTED_END_FOR after a generator that the
// FOR_ITER at pc has run (monitoringForIterGen), which ended with a
// StopIteration that has its return value, or with no exception for None.
func monitoringEndForIterGen(ts *ThreadState, frame *_PyInterpreterFrame, pc int) int {
	value := Py_None
	if PyErr_Occurred(ts) != nil && _PyGen_FetchStopIterationValue(ts, &value) != 0 {
		return -1
	}
	return monitorStopIteration(ts, frame, pc, value)
}

// monitorStopIteration is monitor_stop_iteration: report a StopIteration
// that optimized generator completion did not actually materialize.
func monitorStopIteration(ts *ThreadState, frame *_PyInterpreterFrame, pc int, value Value) int {
	if monitoringEventTools(cast[PyCodeObject](frame.fExecutable), PY_MONITORING_EVENT_STOP_ITERATION, pc) == 0 {
		return 0
	}
	PyErr_SetObject(ts, PyExc_StopIteration, value)
	err := monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_STOP_ITERATION, pc)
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
	if st := co.coAOTState; st != nil {
		instrs := slices.Clone(co.instructions())
		aotBaseInstructions(st, instrs)
		return instrs
	}
	return co.instructions()
}

// monitoringLoadSuperAttr is INSTRUMENTED_LOAD_SUPER_ATTR: the instruction
// that has call events is the general one, which calls the global super (its
// CALL event has been reported), reports its C_RETURN or C_RAISE, and takes
// the attribute of the super object with getattr, for a method too (the
// bound method and no self). So does LOAD_SUPER_ATTR while it has another event, and
// once more after its events are disabled (adaptive_counter_warmup). It reports
// handled false for an instruction that has no events.
func monitoringLoadSuperAttr(ts *ThreadState, code *PyCodeObject, regs []Value, in *bytecode.Instr) (handled, ok bool) {
	frame := ts.currentFrame
	pc := frame.instrPtr
	md := code.coMonitoring
	if frame == nil || md == nil || cast[PyCodeObject](frame.fExecutable) != code || pc >= len(md.wrappers) ||
		in != &md.generic[pc] || md.wrappers[pc]&(monWrapEvent|monWrapInstruction) == 0 &&
		frame.monPending&monPendingWarmup == 0 && !md.lineInstrumented(code, pc) {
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
