// The LINE events of sys.monitoring (initialize_lines and
// _Py_call_instrumentation_line of Python/instrumentation.c, CPython 3.15.3).
//
// A start of a line has an event unless the instruction that ran before it is on
// the same line. C finds that instruction in the frame's instr_ptr, which every
// instruction writes. evalFast writes frame.instrPtr only where something can
// read it, so the ways to a start are looked at once for each code object: the
// instruction before it and the jumps to it. Mostly all of them are on another
// line, or none is, and nothing has to be known when the code runs. Where they
// differ, one kind of them is the usual one (lineHidden), and the instructions
// that lead to the start in the other way are instrumented too (lineEdge): they
// say so in frame.monNext. For
//
//	for x in xs:
//	    f(x)
//
// this is the GET_ITER, which runs once, and not the jump at the end of the body.
//
// The other ways to a start, which no instruction takes, set frame.monNext
// themselves: the beginning of a frame, the resumption of a generator, a
// handler, an assignment to f_lineno and a tool that comes on.

package vm

import "github.com/i2y/orochi/internal/bytecode"

// What is known of an instruction for the LINE events (pyCodeMonitoring.lines).
const (
	// lineStart: C has INSTRUMENTED_LINE here.
	lineStart = 1 << iota
	// lineHidden: the usual way here comes from the same line.
	lineHidden
	// lineNever: every way here comes from the same line.
	lineNever
	// lineEdge: this instruction leads to a start in the way that is not the
	// usual one there.
	lineEdge
)

// The values of a frame's monNext: how the frame comes to its next instruction,
// where that is not known from the instruction, or 0. It is an index of an
// instruction and one of these in the lowest bits (lineArrival).
const (
	// arriveFires: that instruction comes next, from another line.
	arriveFires = 1 + iota
	// arriveHidden: it comes next, from the same line.
	arriveHidden
	// arriveFrom: it is the one that runs.
	arriveFrom
)

// lineArrival returns a value of monNext for the instruction pc, or for -1, which
// a frame that has not begun can have.
func lineArrival(pc int, how int32) int32 { return int32(pc+2)<<2 | how }

// waysOut returns the instructions that can come after the instruction pc: the
// one behind it and the target of its jump, or -1 for none. An instruction
// after a yield is none: the resumption of the generator leads there.
func waysOut(instrs []bytecode.Instr, pc int) (next, target int) {
	next, target = pc+1, -1
	in := &instrs[pc]
	switch in.Op {
	case bytecode.OpCheckFast:
		if isCheckedMove(instrs, next) {
			next++
		}
	case bytecode.OpJump, bytecode.OpJumpBackward:
		return -1, int(in.A)
	case bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise, bytecode.OpYield:
		return -1, -1
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		target = int(in.B)
	case bytecode.OpForIter, bytecode.OpSend:
		target = int(in.C)
	}
	return next, target
}

// isLineResume reports whether the instruction pc of instrs is the RESUME at the
// start of co: the NOP there has no events of its own.
func isLineResume(co *PyCodeObject, instrs []bytecode.Instr, pc int) bool {
	return pc == int(co.coFirsttraceable) && pc < len(instrs) && instrs[pc].Op == bytecode.OpNop
}

// isCheckedMove reports whether the instruction pc is the move of a
// LOAD_FAST_CHECK, which the CheckFast before it does itself: it has no events.
func isCheckedMove(instrs []bytecode.Instr, pc int) bool {
	return pc > 0 && pc < len(instrs) && instrs[pc].Op == bytecode.OpMove &&
		instrs[pc-1].Op == bytecode.OpCheckFast && instrs[pc-1].A == instrs[pc].B
}

// initializeMonitoringLines translates initialize_lines for orochi's
// one-position-per-instruction table, and finds the ways to each start. The first
// NOP is orochi's RESUME. The instructions before it have no events. END_FOR,
// END_SEND and POP_ITER are parts of orochi's FOR_ITER and SEND.
func initializeMonitoringLines(co *PyCodeObject, instrs []bytecode.Instr) []uint8 {
	lines := make([]uint8, len(instrs))
	currentLine := int32(-1)
	first := int(co.coFirsttraceable)
	for pc := first; pc < len(instrs); pc++ {
		line := monitoringLine(co, pc)
		if isLineResume(co, instrs, pc) || instrs[pc].Op == bytecode.OpEndAsyncFor || isCheckedMove(instrs, pc) {
			continue
		}
		if line >= 0 && line != currentLine {
			lines[pc] = lineStart
		}
		// A no-line instruction breaks a run just as in initialize_lines:
		// cleanup paths often interleave NO_LOCATION instructions with several
		// disjoint occurrences of the same source line.
		currentLine = line
	}
	// Jump targets are line-event starts even when a linear scan did not
	// mark them: a backward edge can return to the head of a loop whose
	// line has not changed since the iterator was made.
	for pc := range instrs {
		if _, target := waysOut(instrs, pc); target >= 0 && target < len(instrs) && monitoringLine(co, target) >= 0 {
			lines[target] = lineStart
		}
	}
	// other marks the starts that a frame can come to in a way that is not one of
	// the instructions'.
	other := make([]bool, len(instrs)+1)
	// Exception-handler targets can start a line event for the same reason.
	// END_ASYNC_FOR is a bit special as it marks the end of an `async for`
	// loop, which should not generate its own line event.
	for _, h := range co.coExceptiontable {
		if h.Target >= 0 && int(h.Target) < len(instrs) && monitoringLine(co, int(h.Target)) >= 0 &&
			instrs[h.Target].Op != bytecode.OpEndAsyncFor {
			lines[h.Target] = lineStart
			other[h.Target] = true
		}
	}

	// The ways are weighed by how often they are taken, so that the instructions
	// with lineEdge are those that run seldom. A FOR_ITER or a SEND never has it:
	// evalFast does its work together with that of a generator's yield or return.
	type ways struct{ fires, hidden int32 }
	in := make([]ways, len(instrs)+1)
	lead := func(pc, to int, weight int32) {
		if to < 0 || to >= len(instrs) || lines[to]&lineStart == 0 {
			return
		}
		if monitoringLine(co, pc) == monitoringLine(co, to) {
			in[to].hidden += weight
		} else {
			in[to].fires += weight
		}
	}
	for pc := first; pc < len(instrs); pc++ {
		if isLineResume(co, instrs, pc) {
			other[pc+1] = true
			continue
		}
		if isCheckedMove(instrs, pc) {
			continue
		}
		next, target := waysOut(instrs, pc)
		switch op := instrs[pc].Op; {
		case op == bytecode.OpForIter || op == bytecode.OpSend:
			lead(pc, next, 1<<16)
			lead(pc, target, 1<<16)
			// f_lineno can lead to END_FOR, behind which orochi goes on.
			other[max(target, 0)] = true
		case op == bytecode.OpYield:
			other[pc+1] = true
		default:
			lead(pc, next, 1)
			switch {
			case target >= 0 && target <= pc:
				lead(pc, target, 16)
			case isPlainJump(op):
				lead(pc, target, 2)
			default:
				lead(pc, target, 4)
			}
		}
	}
	if first < len(instrs) {
		other[first] = true
	}
	for pc := range lines {
		if lines[pc] == 0 {
			continue
		}
		if in[pc].hidden > in[pc].fires {
			lines[pc] |= lineHidden
			if in[pc].fires == 0 && !other[pc] {
				lines[pc] |= lineNever
			}
		}
	}
	edge := func(pc, to int) bool {
		return to >= 0 && to < len(instrs) && lines[to]&(lineStart|lineNever) == lineStart &&
			(monitoringLine(co, pc) == monitoringLine(co, to)) != (lines[to]&lineHidden != 0)
	}
	for pc := first; pc < len(instrs); pc++ {
		if op := instrs[pc].Op; op == bytecode.OpForIter || op == bytecode.OpSend || isLineResume(co, instrs, pc) || isCheckedMove(instrs, pc) {
			continue
		}
		if next, target := waysOut(instrs, pc); edge(pc, next) || edge(pc, target) {
			lines[pc] |= lineEdge
		}
	}
	return lines
}

// isPlainJump reports whether op is a jump that depends on nothing.
func isPlainJump(op bytecode.Op) bool { return op == bytecode.OpJump || op == bytecode.OpJumpBackward }

// lineWatched reports whether the instruction pc is instrumented for a LINE
// event.
func (md *pyCodeMonitoring) lineWatched(pc int) bool {
	return pc >= 0 && pc < len(md.wrappers) && md.wrappers[pc]&monWrapLine != 0
}

// lineInstrumented reports whether C has INSTRUMENTED_LINE at the instruction pc: also
// where no frame gets an event there, but not behind an EXTENDED_ARG, which the jump
// back of a long loop leads to and which is the start of the line then.
func (md *pyCodeMonitoring) lineInstrumented(co *PyCodeObject, pc int) bool {
	return md.eventTools(PY_MONITORING_EVENT_LINE, pc) != 0 && md.lines[pc]&lineStart != 0 && !behindExtendedArg(co, pc)
}

// behindExtendedArg reports whether C has an EXTENDED_ARG before the instruction pc: for
// a FOR_ITER, a jump of 256 units or more. orochi's code units can be some more than C's: near
// that number, and for those of simpleProgram, it is not known, and taken as no.
func behindExtendedArg(co *PyCodeObject, pc int) bool {
	const sure = 0x100 + 8
	u := co.units()
	return !u.simple && pc < len(u.main) && u.oparg(int(u.main[pc])) >= sure
}

// arriveAt returns the monNext of a frame that comes to the instruction pc from
// one on the line from, which is -1 for no line.
func arriveAt(co *PyCodeObject, pc int, from int32) int32 {
	if monitoringLine(co, pc) == from {
		return lineArrival(pc, arriveHidden)
	}
	return lineArrival(pc, arriveFires)
}

// arriveWatched is arriveAt for a frame that goes on at pc at once: 0 where no
// event can come of it.
func (md *pyCodeMonitoring) arriveWatched(co *PyCodeObject, pc int, from int32) int32 {
	if !md.lineWatched(pc) {
		return 0
	}
	return arriveAt(co, pc, from)
}

// lineFires reports whether the start of a line at pc, where frame is now, has an
// event.
func (md *pyCodeMonitoring) lineFires(co *PyCodeObject, frame *_PyInterpreterFrame, pc int) bool {
	if next := frame.monNext; next != 0 {
		frame.monNext = 0
		at := int(next>>2) - 2
		switch next & 3 {
		case arriveFires:
			if at == pc {
				return true
			}
		case arriveHidden:
			if at == pc {
				return false
			}
		case arriveFrom:
			if at >= 0 && at < len(md.generic) {
				if to, target := waysOut(md.generic, at); to == pc || target == pc {
					return monitoringLine(co, at) != monitoringLine(co, pc)
				}
			}
		}
	}
	return md.lines[pc]&lineHidden == 0
}
