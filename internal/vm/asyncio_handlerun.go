// The Handle._run of asyncio's event loop.
//
// orochi: the loop runs each of its callbacks, the steps of the tasks among
// them, in handle._run(), a method in Python that calls
// self._context.run(self._callback, *self._args) and hands what that raises to
// the exception handler of the loop. callHandle makes the call as evalFast does,
// with a frame, which programs see: the tracebacks, the warnings and the stack
// of a callback have it. But it runs the instructions of the frame up to the end
// of the call itself, and returns from the frame when nothing is left to do that
// a program could see. Otherwise the interpreter goes on in the frame, behind
// the call or with the exception of the callback, as if it had made the call.
//
// It does so for asyncio's own function, by the hash of its code (AOTCodeHash),
// and a handle whose attributes are the slots of asyncio.events.Handle. Any
// other function that the site calls, such as the _run of a subclass, gets its
// frame, and the interpreter runs it from the start.

package vm

import (
	"encoding/hex"

	"github.com/i2y/orochi/internal/bytecode"
)

// handleRunHash is the hash of the code of Handle._run, which a test compares
// with the standard library.
const handleRunHash = "faff5208df10fa2b470c0a07d2e57a57c660ae38e3c548bd64ed038e95fa6b3c"

// handleRunCache is what callHandle knows about Handle._run and the classes of
// the handles, which are Handle and TimerHandle.
type handleRunCache struct {
	// code is the code of Handle._run, and call the index of its call of
	// Context.run, which has its operands in the registers from base and puts
	// its result into the register result.
	code         *PyCodeObject
	call         int
	base, result int32

	// types are classes by their version tags, with the indexes of the slots.
	types [2]struct {
		tag                     uint32
		callback, args, context int
	}
	// fills counts the searches, which callSoonFills bounds.
	fills int
}

// handleRunSite reports whether a call of a function of code with one argument
// makes its site one of callHandle.
func handleRunSite(ts *ThreadState, code *PyCodeObject) bool {
	if code.coExactArgs != 1 || code.coAOT != nil {
		return false
	}
	h := ts.interp.handleRun
	switch code.coQualname.goString() {
	case "_ThreadSafeHandle._run":
		// The handles of call_soon_threadsafe, which come to the site of the
		// others.
		return true
	case "Handle._run":
		if h != nil && h.code == code {
			return true
		}
	default:
		return false
	}
	if h == nil {
		h = new(handleRunCache)
		ts.interp.handleRun = h
	}
	if h.fills >= callSoonFills {
		return false
	}
	h.fills++
	sum, ok := AOTCodeHash(code)
	if !ok || hex.EncodeToString(sum[:]) != handleRunHash {
		return false
	}
	codeReady(ts, code) // code that has not run has no instructions yet
	for pc := range code.code {
		if in := &code.code[pc]; in.Op.Base() == bytecode.OpCallEx {
			h.code, h.call, h.base, h.result = code, pc, in.B, in.A
			return true
		}
	}
	return false
}

// fill looks for the slots of the class tp and returns the entry with them, or
// nil when an attribute is another one.
func (h *handleRunCache) fill(ts *ThreadState, tp *TypeObject) int {
	if h.fills >= callSoonFills {
		return -1
	}
	h.fills++
	if !assign_version_tag(ts, tp) || !isFunc(tp.TpGetattro, PyObject_GenericGetAttr) || tp.layout == nil || tp.layout.extOffset == 0 {
		return -1
	}
	tag := tp.TpVersionTag
	// The __eq__ of a key that a lookup runs can call _run for another class, which
	// fills the entries too.
	e := h.types[0]
	for _, a := range [...]struct {
		name  *StrObject
		index *int
	}{{_Py_ID._callback, &e.callback}, {_Py_ID._args, &e.args}, {_Py_ID._context, &e.context}} {
		if *a.index = objectSlotIndex(ts, tp, a.name); *a.index < 0 {
			return -1
		}
	}
	if tp.TpVersionTag != tag {
		return -1 // the __eq__ of a key has modified tp during a lookup
	}
	e.tag = tag
	h.types[1], h.types[0] = h.types[0], e
	return 0
}

// objectSlotIndex returns the index in instExt.slots of the slot name of the
// instances of tp, or -1 when the attribute is no such slot.
func objectSlotIndex(ts *ThreadState, tp *TypeObject, name *StrObject) int {
	descr := _PyType_Lookup(ts, tp, name)
	if descr.IsNULL() || !Py_IS_TYPE(descr, &PyMemberDescr_Type) {
		return -1
	}
	member := cast[PyMemberDescrObject](descr.O)
	if !member.dMember.ObjectSlot || member.dMember.SlotIndex < 0 || member.dMember.SlotIndex >= int(tp.layout.nslots) || !PyType_IsSubtype(tp, member.dType) {
		return -1
	}
	return member.dMember.SlotIndex
}

// callHandle makes the call of the OpCallNative in at pc, whose kind is
// cacheCallHandle and whose arguments are the total registers from args0. When
// the guard fails, or the frame needs what OpCallPySimple leaves to the driver
// too, nothing has happened.
func callHandle(ts *ThreadState, frame *_PyInterpreterFrame, in *bytecode.Instr, pc int, regs []Value, args0, total int32) int {
	callable := regLoad(regs, in.B)
	if !Py_IS_TYPE(callable, &PyFunction_Type) {
		return nativeCallMiss
	}
	fn := asFunction(callable)
	code := fn.funcCode
	if code.coExactArgs != total {
		return nativeCallMiss
	}
	chunk, fchunk := ts.datastack, ts.framestack
	if ts.pyRecursionRemaining <= 0 || ts.evalBreakerBits.Load() != 0 || code.coInline == nil ||
		chunk == nil || chunk.top+code.coFramesize >= len(chunk.data) ||
		fchunk == nil || uint(fchunk.top) >= frameChunkLen {
		return nativeCallRefused
	}
	frame.instrPtr = pc
	framestressBeforeCall(ts)
	next := pushExactCall(ts, fn, regs[args0:args0+total], frame)
	ts.currentFrame = next
	ts.pyRecursionRemaining--

	h := ts.interp.handleRun
	if h == nil || code != h.code {
		return nativeCallEntered
	}
	self := next.localsplus[0]
	tp := Py_TYPE(self)
	i := 0
	if tag := tp.TpVersionTag; tag == 0 || tag != h.types[0].tag {
		if i = 1; tag == 0 || tag != h.types[1].tag {
			if i = h.fill(ts, tp); i < 0 {
				return nativeCallEntered
			}
		}
	}
	e := &h.types[i]
	slots := instExtOf(self, tp.layout).slots
	if len(slots) < int(tp.layout.nslots) {
		return nativeCallEntered
	}
	callback, args, ctx := slots[e.callback], slots[e.args], slots[e.context]
	if callback.IsNULL() || args.IsNULL() || !PyTuple_CheckExact(args) ||
		ctx.IsNULL() || !PyContext_CheckExact(ctx) {
		return nativeCallEntered
	}

	// context_run. The operands of the call count as live while it runs
	// (frame_liveness.go), so they are not what another frame left there.
	next.instrPtr = h.call
	for i := h.base; i < h.base+4; i++ {
		next.localsplus[i].O = nil
	}
	framestressBeforeCall(ts)
	if _PyContext_Enter(ts, ctx) != 0 {
		return nativeCallInside
	}
	res := PyObject_Vectorcall(ts, callback, asTuple(args).ObItem, nil)
	if _PyContext_Exit(ts, ctx) != 0 || res.IsNULL() || pendingBreaker(ts) && check_periodics_after_native(ts, res) != 0 {
		return nativeCallInside
	}
	if next.special != 0 || ts.evalBreakerBits.Load() != 0 {
		// The callback has a frame object of the frame, or has set a trace or
		// profile function, or work waits.
		regStore(next.localsplus, h.result, res)
		return nativeCallInside
	}

	// The rest is `self = None`, for which the end of the frame does as well,
	// and the return, as in OpReturn.
	chunk, fchunk = ts.datastack, ts.framestack
	chunk.top -= len(next.localsplus)
	fchunk.top--
	ts.pyRecursionRemaining++
	ts.currentFrame = frame
	regStore(regs, in.A, Py_None)
	return nativeCallHit
}
