// The tracebacks of exceptions that nobody looks at. orochi: this has no
// counterpart in CPython.
//
// An exception that the interpreter raises gets a traceback entry for the frame
// it is raised in, which refers to the frame object. For
//
//	try:
//	    return cache[key]
//	except KeyError:
//	    ...
//
// both are garbage at once, and C frees them, with the exception, at the end of
// the handler. Here the frame object would stay: its frame would copy its
// variables to it when it ends, and they would live until the next collection.
//
// So the entry is held back when the exception was made by the interpreter
// itself a moment ago, so that nothing else refers to it (ThreadState.excFresh),
// and its handler only compares its class (handlerIsQuiet). The exception is then
// the handled one of ts.excInfo, which everything that shows it asks
// _PyErr_GetTopmostException for: that makes the entry (settleHeldTraceback), as
// does a RERAISE. The end of the handler (POP_EXCEPT) forgets it.
//
// A handler that can suspend its generator does without it: another handler can
// run, or another thread go on with the generator, before this one ends. So do all
// other handlers of generators and coroutines: what these handle is in the generator,
// where gc.get_referents finds it.

package vm

import (
	"slices"
	"sync/atomic"

	"github.com/i2y/orochi/internal/bytecode"
)

// forgetHeldTraceback ends what holdTraceback began. All three go together: the
// item can be in the frame of a generator, which nothing here may keep.
func (ts *ThreadState) forgetHeldTraceback() {
	ts.heldFrame, ts.heldItem, ts.heldPc = nil, nil, 0
}

// settleHeldTraceback gives the handled exception of ts the traceback entry that
// was held back. ts.heldFrame is not nil.
//
//go:noinline
func settleHeldTraceback(ts *ThreadState) {
	frame, pc := ts.heldFrame, ts.heldPc
	exc := objectValue(ts.heldItem.excValue)
	ts.forgetHeldTraceback()
	if exc.IsNULL() || !PyExceptionInstance_Check(exc) {
		return
	}
	f := _PyFrame_GetFrameObject(frame)
	if f == nil {
		return
	}
	var next *PyTracebackObject
	if tb := PyException_GetTraceback(exc); !tb.IsNULL() {
		next = asTraceback(tb)
	}
	PyException_SetTraceback(ts, exc, tb_create_raw(ts, next, f, tbInstruction+pc, -1))
}

// holdTraceback starts the handler of the exception that the instruction at pc
// of frame, which runs code, has raised, and holds its traceback entry back. It
// returns the instruction after the PUSH_EXC_INFO of the handler, whose work it
// does, or -1 when it did nothing.
func holdTraceback(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject, regs []Value, pc int) int {
	if ts.monitoringActive || _PyFrame_IsIncomplete(frame) {
		return -1
	}
	if frame.atStore() {
		// The traceback has the store and not the instruction at pc: a callback has
		// raised there after another one turned the last events off.
		return -1
	}
	h := get_exception_handler(code, pc)
	if h == nil || !handlerIsQuiet(code, h) {
		return -1
	}
	if ts.heldFrame != nil {
		settleHeldTraceback(ts)
	}
	exc := PyErr_GetRaisedException(ts)
	if !PyException_GetTraceback(exc).IsNULL() {
		PyErr_SetRaisedException(ts, exc)
		return -1
	}
	regs[h.Reg] = exc
	saved := &regs[code.code[h.Target].A]
	item := ts.excInfo
	if *saved = objectValue(item.excValue); saved.IsNULL() {
		*saved = Py_None
	}
	item.excValue = exc.O
	ts.heldFrame, ts.heldItem, ts.heldPc = frame, item, pc
	frame.instrPtr = int(h.Target) + 1
	frame.monPending = 0
	return frame.instrPtr
}

// The states of a handler in codeLazy.quietHandlers.
const (
	handlerUnknown = iota
	handlerShown
	handlerQuiet
)

// handlerIsQuiet reports whether the handler h of code only compares the class
// of the exception that it handles, or raises it again, before its POP_EXCEPT,
// and does not suspend its generator meanwhile.
func handlerIsQuiet(code *PyCodeObject, h *bytecode.Handler) bool {
	quiet := &code.lazy().quietHandlers
	known := quiet.Load()
	if known == nil {
		states := make([]atomic.Uint32, len(code.coExceptiontable))
		quiet.CompareAndSwap(nil, &states)
		known = quiet.Load()
	}
	for i := range *known {
		if &code.coExceptiontable[i] != h {
			continue
		}
		state := (*known)[i].Load()
		if state == handlerUnknown {
			state = handlerShown
			if findQuietHandler(code, h) {
				state = handlerQuiet
			}
			(*known)[i].Store(state)
		}
		return state == handlerQuiet
	}
	return false
}

// quietHandlerMax bounds the steps of findQuietHandler, and quietHandlerDepth
// the handlers inside the handler that it follows.
const (
	quietHandlerMax   = 4000
	quietHandlerDepth = 3
)

// quietStep is an instruction that findQuietHandler gets to: whether the
// register still has the exception there, and how many handlers have started
// inside the handler.
type quietStep struct {
	pc, depth int
	holds     bool
}

// findQuietHandler finds the answer of handlerIsQuiet: it follows the
// instructions from the start of the handler to its POP_EXCEPT and looks for
// one that reads the register of the exception.
func findQuietHandler(code *PyCodeObject, h *bytecode.Handler) bool {
	if code.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 {
		return false
	}
	n := len(code.code)
	start := int(h.Target)
	if h.Lasti || int(h.Reg) < code.coNlocalsplus || start < 0 || start+1 >= n {
		return false
	}
	if in := &code.code[start]; in.Op != bytecode.OpPushExcInfo || in.B != h.Reg || in.A == h.Reg {
		return false
	}
	seen := map[quietStep]bool{}
	todo := []quietStep{{pc: start + 1, holds: true}}
	var read, write []int32
	for len(todo) != 0 {
		at := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[at] {
			continue
		}
		if at.pc < 0 || at.pc >= n || at.depth > quietHandlerDepth || len(seen) == quietHandlerMax {
			return false
		}
		seen[at] = true
		in := code.code[at.pc]
		op := in.Op.Base()
		if int(op) >= bytecode.OpCount {
			return false
		}
		read, write = bytecode.AppendRegEffects(read[:0], write[:0], in)
		if at.holds && op != bytecode.OpCheckExcMatch && op != bytecode.OpReraise && slices.Contains(read, h.Reg) {
			return false
		}
		depth := at.depth
		if op == bytecode.OpPopExcept {
			// It raises only the interrupt that its handler has swallowed, once the
			// handler has ended. What a trace function raises before it ends the
			// hold as well: at the next PUSH_EXC_INFO or POP_EXCEPT, or with the frame.
			if depth == 0 {
				continue
			}
			depth--
		}
		if inner := get_exception_handler(code, at.pc); inner != nil {
			holds := at.holds && inner.Reg != h.Reg && !(inner.Lasti && inner.Reg+1 == h.Reg)
			todo = append(todo, quietStep{int(inner.Target), depth, holds})
		} else {
			// An exception here would end the frame without a POP_EXCEPT. Only
			// a RERAISE may, which makes the entry first.
			switch op {
			case bytecode.OpMove, bytecode.OpNop, bytecode.OpJump, bytecode.OpPushExcInfo, bytecode.OpPopExcept, bytecode.OpReraise:
			default:
				return false
			}
		}
		next := quietStep{at.pc + 1, depth, at.holds && !slices.Contains(write, h.Reg)}
		to := func(pc int32) { todo = append(todo, quietStep{int(pc), next.depth, next.holds}) }
		switch op {
		case bytecode.OpReturn, bytecode.OpYield:
			return false
		case bytecode.OpPushExcInfo:
			next.depth++
		case bytecode.OpJump, bytecode.OpJumpBackward:
			to(in.A)
			continue
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			to(in.B)
		case bytecode.OpForIter, bytecode.OpSend:
			to(in.C)
		case bytecode.OpReraise, bytecode.OpRaise:
			continue
		}
		todo = append(todo, next)
	}
	return true
}
