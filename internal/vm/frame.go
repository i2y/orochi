// Translates Include/internal/pycore_interpframe_structs.h,
// Include/internal/pycore_interpframe.h, Include/internal/pycore_frame.h
// and Python/frame.c of CPython 3.15.3: the frames of running Python code
// (_PyInterpreterFrame), the frame object's struct, and the handing over of
// a frame's data to its frame object when the frame ends.
//
// orochi: the thread's frames and their localsplus (_PyThreadState_PushFrame
// and _PyThreadState_PopFrame, Python/pystate.c) are here too. Left out are
// _PyFrame_Traverse (Go's collector traces frames), the stack pointer of
// CPython's frames (orochi's bytecode addresses registers, whose liveness
// replaces the stack pointer), and PyUnstable_ExecutableKinds and the
// last_profiled_frame anchor of _PyThreadState_UpdateLastProfiledFrame (for
// debuggers and profilers that read CPython's frames from another process).
// PyUnstable_InterpreterFrame_GetLine of Python/frame.c is in genobject.go,
// which uses it.

package vm

import (
	"unsafe"
	"weak"
)

// The owners of a frame.
const (
	FRAME_OWNED_BY_THREAD       = 0
	FRAME_OWNED_BY_GENERATOR    = 1
	FRAME_OWNED_BY_FRAME_OBJECT = 2
	FRAME_OWNED_BY_INTERPRETER  = 3
)

// _PyInterpreterFrame is the state of a running Python function: its code,
// namespaces, instruction pointer and registers (CPython's localsplus and
// value stack; orochi's bytecode addresses registers).
//
// orochi: C's stackpointer is gone. CPython's frame holds its locals,
// cells and free variables, then a value stack whose top the stack pointer
// marks; orochi's localsplus holds the locals, cells and free variables,
// then the temporary registers. Temporaries are written before they are
// read; dead ones may be stale until the frame sweep, and clearing a frame
// (_PyFrame_ClearLocals) sets every register to NULL.
type _PyInterpreterFrame struct {
	fExecutable *Object // code object or None
	previous    *_PyInterpreterFrame
	fFuncobj    *Object     // Only valid if not on C stack
	fGlobals    *DictObject // Only valid if not on C stack
	fBuiltins   *DictObject // Only valid if not on C stack; see builtinsValue
	fLocals     *Object     // may be nil. Only valid if not on C stack
	// The frame object, may be NULL. Only valid if not on C stack
	frameObj *PyFrameObject
	instrPtr int // Instruction currently executing (or about to begin)
	owner    int8

	// special holds the bits below. It is 0 in
	// the frame of an ordinary call, whose return then has nothing else to
	// test.
	special uint8

	// genSize is 1 and the index of the size of a generator's frame
	// (genSizeOf), and 0 for one with an array of its own for the registers. In a
	// frame with frameRule it is the rule. It is 0 in all other frames.
	genSize uint8

	// monPending is the event that the next instruction fires for the one that
	// runs now (monPendingJump, monPendingInstruction in monitoring.go).
	monPending uint8

	// monNext is how the frame comes to its next instruction, for the LINE event
	// there, or 0 where the instruction itself tells it (lineArrival in
	// monitoring_lines.go). It is bookkeeping of monitoring
	// (monitoring.go) and sits in the padding of owner and special, which
	// keeps the frame at its size. A frame is pushed without clearing it
	// (frames are reused as they are, and the pushes of evalFast must stay as
	// short as they are): the entry of a frame that monitoring sees resets it
	// (monitoringFrameEntry).
	monNext int32

	// gen is the generator that owns the frame, when owner is
	// FRAME_OWNED_BY_GENERATOR, while it runs; it is nil while the generator
	// is suspended (genframe.go). orochi: CPython finds the generator from the
	// frame's address.
	gen *PyGenObject

	// initObj is the object a constructor frame initializes. RETURN_VALUE
	// replaces its None by this object, as CPython's CALL_ALLOC_AND_ENTER_INIT;
	// it is nil in every other frame.
	initObj *Object

	// localsplus holds the fast locals, the cells and free variables, and
	// the temporary registers.
	localsplus []Value
}

// frameAtStore is the value of PyFrameObject.fKeptAt while its frame is at a store.
const frameAtStore = -1

// atStore reports whether frame is at the store that the instruction at its
// instrPtr does itself (PyFrameObject.fKeptAt).
func (frame *_PyInterpreterFrame) atStore() bool {
	return frame.frameObj != nil && frame.frameObj.fKeptAt == frameAtStore
}

// keeps reports whether the extras have the value of the variable in the register r.
func (f *PyFrameObject) keeps(r int) bool {
	if f.fKeptAt <= 0 {
		return false
	}
	co := cast[PyCodeObject](f.fFrame.fExecutable)
	in := &monitoringBaseInstructions(co)[f.fKeptAt-1]
	return int(in.A) == r && in.StoresVariable(co.coNlocalsplus)
}

// registerSlice is the layout of localsplus, for a store of the slice that
// needs no check of its bounds.
type registerSlice struct {
	data     unsafe.Pointer
	len, cap int
}

// registerAt returns the register i of those that begin at regs, unchecked.
func registerAt(regs unsafe.Pointer, i uintptr) *Value {
	return (*Value)(unsafe.Add(regs, i*unsafe.Sizeof(Value{})))
}

// registerOf returns the register i of regs, unchecked, as regLoad and regStore
// have it.
func registerOf(regs []Value, i int32) *Value {
	return registerAt(unsafe.Pointer(unsafe.SliceData(regs)), uintptr(i))
}

// The bits of _PyInterpreterFrame.special.
const (
	// frameEntry is set on a frame that the interpreter loop was entered with
	// (from Go): the loop returns when it leaves the frame. orochi:
	// CPython marks the entry with a frame of its own before it, owned by
	// FRAME_OWNED_BY_INTERPRETER (the entry frame of _PyEval_EvalFrameDefault).
	frameEntry = 1 << iota

	// frameFirst is set on the first frame of a further chunk of the thread's
	// data stack or frame stack, whose pop goes back to the chunk before it.
	frameFirst

	// frameRare is set with the first write of one of the rare fields: owner,
	// fLocals, frameObj, gen and initObj. A frame without it has the
	// zero value in all of them. The frames above the top of a chunk are such
	// frames, for the pop of a special frame clears it (popFrameStruct): a push
	// writes no rare field, and a frame that gets one keeps the bit until its
	// end. A generator's frame, which is in no chunk, always has it.
	frameRare

	// frameShown is set on the frame of a running generator that gets a frame
	// object, until the generator stops and the frame object gets a weak
	// pointer to it (PyGenObject.stopped).
	frameShown

	// frameSelf is set on the frame of a generator that may have itself in a
	// register (PyGenObject.hideSelf).
	frameSelf

	// frameAsyncGen is set on the frame of an async generator, for its end.
	frameAsyncGen

	// frameCallbacks is set on the outermost frame of a package for whose end
	// callbacks of weak references wait (weakrefwait.go).
	frameCallbacks

	// frameRule is set on the frame of a special method that an instruction has
	// entered, for what the instruction makes of the value (specials.go).
	frameRule

	// frameSlowYield are the bits of a generator's frame whose next yield is
	// not for evalFast.
	frameSlowYield = frameEntry | frameShown | frameSelf
)

// isEntry reports whether the interpreter loop was entered with frame.
func (frame *_PyInterpreterFrame) isEntry() bool { return frame.special&frameEntry != 0 }

// setLocals sets the locals mapping of frame.
func (frame *_PyInterpreterFrame) setLocals(locals Value) {
	frame.special |= frameRare
	frame.fLocals = locals.O
}

// setInitObj makes frame, that of an __init__, return obj.
func (frame *_PyInterpreterFrame) setInitObj(obj Value) {
	frame.special |= frameRare
	frame.initObj = obj.O
}

// clearSpecial makes frame, which is popped, one without rare fields.
func (frame *_PyInterpreterFrame) clearSpecial() {
	frame.fLocals = nil
	frame.frameObj = nil
	frame.gen = nil
	frame.initObj = nil
	frame.owner = FRAME_OWNED_BY_THREAD
	frame.special, frame.genSize = 0, 0
}

// _PyInterpreterFrame_LASTI returns the index of the instruction that
// frame runs. orochi: an index into orochi's instructions (CPython's is
// one into its code units).
func _PyInterpreterFrame_LASTI(frame *_PyInterpreterFrame) int { return frame.instrPtr }

// ofGenerator reports whether frame is that of a generator that has not
// finished.
func (frame *_PyInterpreterFrame) ofGenerator() bool {
	return frame.owner == FRAME_OWNED_BY_GENERATOR
}

// _PyFrame_GetCode returns the code object that frame runs.
func _PyFrame_GetCode(frame *_PyInterpreterFrame) *PyCodeObject {
	return cast[PyCodeObject](frame.fExecutable)
}

// _PyFrame_NumSlotsForCodeObject returns the number of Values of the
// localsplus of a frame that runs code. orochi: CPython's co_framesize
// also counts the words of the frame's struct (FRAME_SPECIALS_SIZE), which
// this subtracts; orochi's counts the localsplus only.
func _PyFrame_NumSlotsForCodeObject(code *PyCodeObject) int {
	/* This function needs to remain in sync with the calculation of
	 * co_framesize in Tools/build/deepfreeze.py */
	return code.coFramesize
}

// _PyFrame_Copy copies the frame src into dest, which takes over its
// contents. orochi: dest has a localsplus of its own, which gets a copy of the
// fast locals, cells and free variables of src (C copies the values below the
// stack pointer).
func _PyFrame_Copy(src, dest *_PyInterpreterFrame) {
	dest.fExecutable = src.fExecutable
	// Don't leave a dangling pointer to the old frame when creating generators
	// and coroutines:
	dest.previous = nil
	dest.special = frameRare
	dest.fFuncobj = src.fFuncobj
	dest.fGlobals = src.fGlobals
	dest.fBuiltins = src.fBuiltins
	dest.fLocals = src.fLocals
	dest.frameObj = src.frameObj
	dest.instrPtr = src.instrPtr
	// orochi: not initObj, the object that an __init__ has initialized. C has it
	// in the frame that called __init__, so no frame object holds it.
	dest.monNext = src.monNext
	// A frame object exposes only fast locals, cells and free variables;
	// execution never resumes in the copy, so its temporaries are dead.
	copy(dest.localsplus, src.localsplus)
}

// _PyFrame_Initialize sets up frame to run code as the function fn with
// the locals mapping locals (or NULL). Its caller initializes the fast
// locals that argument binding does not write; temporaries need no
// initialization because validated bytecode writes them before reading them.
// frame is a new or a popped one, whose rare fields are zero (frameRare).
func _PyFrame_Initialize(ts *ThreadState, frame *_PyInterpreterFrame, fn *PyFunctionObject, locals Value, code *PyCodeObject, previous *_PyInterpreterFrame) {
	frame.previous = previous
	frame.fFuncobj = valueOf(fn).O
	codeReady(ts, code)
	frame.fExecutable = code.value().O
	frame.fBuiltins = fn.funcBuiltins
	frame.fGlobals = fn.funcGlobals
	frame.instrPtr = 0
	if !locals.IsNULL() {
		frame.setLocals(locals)
	}
}

// pushCallFrame pushes the frame of a call of fn from the frame previous and
// initializes all of it but its registers: the caller writes the fast locals,
// of which it makes those without a value NULL. evalFast has this written out
// at its calls.
func pushCallFrame(ts *ThreadState, fn *PyFunctionObject, previous *_PyInterpreterFrame) *_PyInterpreterFrame {
	code := fn.funcCode
	codeReady(ts, code)
	frame, fastFrame := _PyThreadState_PushFrameFast(ts, code.coFramesize)
	if !fastFrame {
		frame = _PyThreadState_PushFrame(ts, code.coFramesize)
	}
	framestressCheckFree(frame)
	globals, builtins := fn.funcGlobals, fn.funcBuiltins
	frame.instrPtr = 0
	frame.fExecutable = code.value().O
	frame.previous = previous
	frame.fFuncobj = valueOf(fn).O
	frame.fGlobals = globals
	frame.fBuiltins = builtins
	return frame
}

// _PyFrame_GetLocalsArray returns the locals array of frame.
func _PyFrame_GetLocalsArray(frame *_PyInterpreterFrame) []Value {
	return frame.localsplus
}

// _PyFrame_IsIncomplete reports whether frame is incomplete: part way
// through creating cell objects or a generator or coroutine. orochi: a
// frame of the interpreter's own; CPython's frames on the frame stack are
// also incomplete until their first RESUME instruction, but orochi's code
// has no prologue (the cells and free variables are made when the frame is
// pushed, _PyFrame_MakeCellsAndFreeVars), so they are complete from the
// start.
func _PyFrame_IsIncomplete(frame *_PyInterpreterFrame) bool {
	return frame.owner >= FRAME_OWNED_BY_INTERPRETER
}

// _PyFrame_GetFirstComplete returns the first complete frame from frame
// down, or nil.
func _PyFrame_GetFirstComplete(frame *_PyInterpreterFrame) *_PyInterpreterFrame {
	for frame != nil && _PyFrame_IsIncomplete(frame) {
		frame = frame.previous
	}
	return frame
}

// _PyThreadState_GetFrame returns the running frame of ts, or nil.
func _PyThreadState_GetFrame(ts *ThreadState) *_PyInterpreterFrame {
	return _PyFrame_GetFirstComplete(ts.currentFrame)
}

// _PyFrame_GetFrameObject returns the frame object of frame, lazily
// creating it if necessary.
func _PyFrame_GetFrameObject(frame *_PyInterpreterFrame) *PyFrameObject {
	res := frame.frameObj
	if res != nil {
		return res
	}
	return _PyFrame_MakeAndSetFrameObject(frame)
}

// _PyFrame_MakeCellsAndFreeVars wraps the cell variables of frame in new
// cells and copies the free variables from the closure of its function:
// what CPython's MAKE_CELL and COPY_FREE_VARS do at the start of the code.
func _PyFrame_MakeCellsAndFreeVars(frame *_PyInterpreterFrame, code *PyCodeObject, fn *PyFunctionObject) {
	if code.coNcellvars > 0 {
		for i, kind := range code.kinds() {
			if kind&CO_FAST_CELL != 0 {
				frame.localsplus[i] = PyCell_New(frame.localsplus[i])
			}
		}
	}
	if n := int(code.coNfreevars); n > 0 {
		offset := code.coNlocalsplus - n
		copy(frame.localsplus[offset:offset+n], fn.funcClosure.ObItem)
	}
}

// datastackChunkValues is the number of Values in a chunk of a thread's
// data stack: 2048, as CPython's chunk of _PY_DATA_STACK_CHUNK_SIZE (16
// KiB) holds 2048 pointers. A frame bigger than that gets a chunk of its
// own size (_PyThreadState_PushFrame), where CPython's push_chunk doubles
// the size until the frame fits.
const datastackChunkValues = 2048

// datastackChunk is a chunk of the stack of localsplus of a thread's frames:
// CPython's _PyStackChunk.
type datastackChunk struct {
	previous *datastackChunk
	data     []Value
	top      int
	// dirty is the high-water mark of slots written since the last sweep.
	// Slots at and above dirty have never held a live reference since they
	// were last cleared, so the sweep need not scan them.
	dirty int
}

// frameChunkLen is the number of frame structs in a chunk of a thread's
// frame stack.
const frameChunkLen = 64

// frameChunk is a chunk of frame structs. The chunks never move or resize,
// so a frame object can point at a frame for as long as the frame runs.
type frameChunk struct {
	previous *frameChunk
	next     *frameChunk
	frames   [frameChunkLen]_PyInterpreterFrame
	top      int
	// The frames at and above top that were in use since the last sweep are
	// the ones from top up to the first without fExecutable, which every frame
	// in use has: frames are pushed and popped in order.
}

// usedAbove returns the end of the frames above the top of chunk that were in
// use since the last sweep.
func (chunk *frameChunk) usedAbove() int {
	end := chunk.top
	for end < frameChunkLen && chunk.frames[end].fExecutable != nil {
		end++
	}
	return end
}

// pushFrameStruct takes the next frame struct of the thread.
func pushFrameStruct(ts *ThreadState) *_PyInterpreterFrame {
	chunk := ts.framestack
	if chunk == nil {
		chunk = threadChunks.frameChunk(nil)
		ts.frameChunks = chunk
		ts.framestack = chunk
	} else if chunk.top == frameChunkLen {
		next := chunk.next
		if next == nil {
			next = threadChunks.frameChunk(chunk)
			chunk.next = next
		}
		chunk = next
		ts.framestack = chunk
	}
	frame := &chunk.frames[chunk.top]
	if chunk.top == 0 && chunk.previous != nil {
		frame.special = frameFirst
	}
	chunk.top++
	return frame
}

// popFrameStruct steps the frame stack back over its last frame, frame. It
// clears the rare fields only (frameRare): a push writes the others before
// their use, and the GC sweep drops references held by popped frames.
func popFrameStruct(ts *ThreadState, frame *_PyInterpreterFrame) {
	if frame.special != 0 {
		if frame.special&frameCallbacks != 0 {
			weakrefFrameLeft(ts)
		}
		frame.clearSpecial() // small enough to be inlined
	}
	chunk := ts.framestack
	chunk.top--
	if chunk.top == 0 && chunk.previous != nil {
		ts.framestack = chunk.previous
	}
}

// _PyThreadState_PushFrame returns a frame of the thread with size Values
// of localsplus. orochi: the frames' structs are values in pointer-stable
// chunks, and their localsplus come from chunks that are never moved, so a
// slice of the registers stays valid while the frame lives.
func _PyThreadState_PushFrame(ts *ThreadState, size int) *_PyInterpreterFrame {
	chunk := ts.datastack
	first := false
	if chunk == nil || chunk.top+size > len(chunk.data) {
		n := datastackChunkValues
		if size > n {
			n = size
		}
		if spare := ts.spareChunk; spare != nil && len(spare.data) >= size {
			ts.spareChunk = nil
			spare.previous = chunk
			chunk = spare
		} else if n == datastackChunkValues {
			chunk = threadChunks.dataChunk(chunk)
		} else {
			chunk = &datastackChunk{previous: chunk, data: make([]Value, n)}
		}
		ts.datastack = chunk
		first = chunk.previous != nil
	}
	frame := pushFrameStruct(ts)
	if first {
		frame.special |= frameFirst
	}
	frame.localsplus = chunk.data[chunk.top : chunk.top+size : chunk.top+size]
	chunk.top += size
	if chunk.top > chunk.dirty {
		chunk.dirty = chunk.top
	}
	return frame
}

// _PyThreadState_PushFrameFast is the same-chunk path of
// _PyThreadState_PushFrame. It is deliberately small enough for the Go
// compiler to inline into the call instruction; false is not an error, only
// a request for the full path.
func _PyThreadState_PushFrameFast(ts *ThreadState, size int) (*_PyInterpreterFrame, bool) {
	chunk := ts.datastack
	if chunk == nil || chunk.top+size > len(chunk.data) {
		return nil, false
	}
	fchunk := ts.framestack
	if fchunk == nil || fchunk.top == frameChunkLen {
		return nil, false
	}
	frame := &fchunk.frames[fchunk.top]
	fchunk.top++
	frame.localsplus = chunk.data[chunk.top : chunk.top+size : chunk.top+size]
	chunk.top += size
	if chunk.top > chunk.dirty {
		chunk.dirty = chunk.top
	}
	return frame, true
}

// _PyThreadState_PopFrameFast is the ordinary same-chunk path of
// _PyThreadState_PopFrame. False means the uncommon datastack-chunk
// transition needs the full path.
func _PyThreadState_PopFrameFast(ts *ThreadState, frame *_PyInterpreterFrame) bool {
	chunk := ts.datastack
	if chunk == nil || chunk.previous != nil && chunk.top == len(frame.localsplus) {
		return false
	}
	chunk.top -= len(frame.localsplus)
	popFrameStruct(ts, frame)
	return true
}

// _PyThreadState_PopFrame gives the frame and its localsplus back to the
// thread. The frame must be the last one pushed. Its registers are not cleared
// here, nor the fields that every push writes; the GC sweep drops stale
// references.
func _PyThreadState_PopFrame(ts *ThreadState, frame *_PyInterpreterFrame) {
	chunk := ts.datastack
	n := len(frame.localsplus)
	chunk.top -= n
	if chunk.top == 0 && chunk.previous != nil {
		ts.datastack = chunk.previous
		chunk.previous = nil
		ts.spareChunk = chunk
	}
	popFrameStruct(ts, frame)
}

// PyFrameObject is a frame object (CPython's struct _frame): the Python
// view of an _PyInterpreterFrame (sys._getframe(), tracebacks, generators'
// gi_frame).
//
// orochi: C's f_overwritten_fast_locals is left out: it keeps the values
// that f_locals overwrites alive for the borrowed references to them on
// the value stacks of the frames above, which Go's collector does.
type PyFrameObject struct {
	Object
	fBack         *PyFrameObject       // previous frame, or NULL
	fFrame        *_PyInterpreterFrame // points to the frame data
	fTrace        valueRef             // Trace function
	fLineno       int                  // Current line number. Only valid if non-zero
	fTraceLines   bool                 // Emit per-line trace events?
	fTraceOpcodes bool                 // Emit per-opcode trace events?
	// fLocalsWritten is set when f_locals writes a register of the frame
	// (orochi's; aot_loop.go): compiled code that runs the frame has its own
	// copy of the variable.
	fLocalsWritten bool
	// fKeptAt is one more than the index of the instruction that runs while that one
	// has an INSTRUCTION event after it (monitoringPendInstruction), and if it writes
	// a variable, the extras keep the value that the variable had (kept).
	// fKeptAt is frameAtStore while the frame is at the store that the instruction at
	// its instrPtr does itself: in the callbacks of the INSTRUCTION event of the
	// store, and when one has raised, until the frame goes on. Else it is zero, and
	// kept is NULL.
	fKeptAt int32
	// extras are the parts that few frame objects have, or nil.
	extras *frameExtras
	// fGenerator is the generator of the frame while that is suspended.
	// orochi: a frame object does not own the generator whose frame it shows;
	// in C it points into the generator without a reference.
	fGenerator weak.Pointer[PyGenObject]
	// data is the frame that the frame object owns once the frame that it is
	// of has ended (C's _f_frame_data). Its localsplus are the slots that
	// _PyFrame_New_NoTrack allocates with the frame object.
	data _PyInterpreterFrame
}

// frameExtras are the parts of a frame object that few have: a traceback keeps a
// frame object for each frame that an exception has left.
type frameExtras struct {
	// locals is f_extra_locals: the dict for the locals that users set through
	// f_locals, or nil.
	locals *Object
	// localsCache is f_locals_cache: PyEval_GetLocals returns a borrowed reference,
	// so the frame object keeps the dict. It is nil when there is none.
	localsCache *Object
	// operands are those of an instruction that can enter a special method, as they
	// were before f_locals wrote a register of the frame while it ran, or nil
	// (keepOperands in specials.go).
	operands *[2]Value
	// kept is the value that a variable had before its store
	// (PyFrameObject.fKeptAt), or NULL.
	kept Value
}

// extraLocals returns f_extra_locals, a dict or NULL.
func (f *PyFrameObject) extraLocals() Value {
	if f.extras == nil {
		return NULL
	}
	return objectValue(f.extras.locals)
}

// withExtras returns the extras of f to set one.
func (f *PyFrameObject) withExtras() *frameExtras {
	if f.extras == nil {
		f.extras = new(frameExtras)
	}
	return f.extras
}

// PyFrame_Check reports whether op is a frame object.
func PyFrame_Check(op Value) bool { return Py_IS_TYPE(op, &PyFrame_Type) }

// asFrame returns the frame object op refers to.
func asFrame(op Value) *PyFrameObject { return cast[PyFrameObject](op.O) }

// _PyFrame_MakeAndSetFrameObject makes the frame object of frame, which has
// none. orochi: C saves and restores the exception being raised around
// the allocation, which can raise MemoryError; making the frame object
// raises nothing here.
func _PyFrame_MakeAndSetFrameObject(frame *_PyInterpreterFrame) *PyFrameObject {
	f := _PyFrame_New_NoTrack(_PyFrame_GetCode(frame))

	// GH-97002: There was a time when a frame object could be created when we
	// are allocating the new frame object f above, so frame->frame_obj would
	// be assigned already. That path does not exist anymore. We won't call any
	// Python code in this function and garbage collection will not run.
	// Notice that _PyFrame_New_NoTrack() can potentially raise a MemoryError,
	// but it won't allocate a traceback until the frame unwinds, so we are safe
	// here.
	f.fFrame = frame
	frame.special |= frameRare
	frame.frameObj = f
	if frame.gen != nil {
		frame.special |= frameShown
	}
	return f
}

// take_ownership hands the contents of frame, which ends, over to its
// frame object f, which outlives it.
func take_ownership(ts *ThreadState, f *PyFrameObject, frame *_PyInterpreterFrame) {
	newFrame := &f.data
	_PyFrame_Copy(frame, newFrame)
	f.fFrame = newFrame
	newFrame.owner = FRAME_OWNED_BY_FRAME_OBJECT
	newFrame.gen = nil // the frame object does not own the generator
	if f.fKeptAt == frameAtStore {
		newFrame.frameObj = f // for its f_lasti (atStore)
	}
	// orochi: C pretends that the first RESUME of an incomplete frame (a
	// newly-created generator or coroutine frame) ran; orochi's frames are
	// complete from their first instruction (_PyFrame_IsIncomplete).
	prev := _PyFrame_GetFirstComplete(frame.previous)
	if prev != nil {
		exc := PyErr_GetRaisedException(ts)
		/* Link PyFrameObjects.f_back and remove link through _PyInterpreterFrame.previous */
		back := _PyFrame_GetFrameObject(prev)
		f.fBack = back
		PyErr_SetRaisedException(ts, exc)
	}
}

// _PyFrame_ClearLocals clears the localsplus and the locals of frame.
func _PyFrame_ClearLocals(frame *_PyInterpreterFrame) {
	// orochi: every register (C clears the values below the stack pointer
	// and moves the stack pointer down to the localsplus).
	clear(frame.localsplus)
	frame.fLocals = nil
}

// _PyFrame_ClearExceptCode clears frame, a frame of the thread, handing its
// contents over to its frame object when it has one. gen_clear_frame does it
// for the frame of a generator.
func _PyFrame_ClearExceptCode(ts *ThreadState, frame *_PyInterpreterFrame) {
	/* It is the responsibility of the owning generator/coroutine
	 * to have cleared the enclosing generator, if any. */
	// GH-99729: Clearing this frame can expose the stack (via finalizers). It's
	// crucial that this frame has been unlinked, and is no longer visible:
	if frame.frameObj != nil {
		f := frame.frameObj
		frame.frameObj = nil
		// orochi: CPython hands the frame over only when the frame object
		// has other references (!_PyObject_IsUniquelyReferenced); Go cannot
		// tell, so it always does. C moves the references of the frame to
		// the frame object; the copy holds them here, and the registers of
		// frame, which the thread reuses, are cleared.
		take_ownership(ts, f, frame)
		clear(frame.localsplus)
		return
	}
	_PyFrame_ClearLocals(frame)
	frame.fFuncobj = nil
}

/* Unstable API functions */

// PyUnstable_InterpreterFrame_GetCode returns the code object of frame.
func PyUnstable_InterpreterFrame_GetCode(frame *_PyInterpreterFrame) Value {
	return objectValue(frame.fExecutable)
}

// PyUnstable_InterpreterFrame_GetLasti returns the offset of the
// instruction that frame runs, in co_code (codeunits.go).
func PyUnstable_InterpreterFrame_GetLasti(ts *ThreadState, frame *_PyInterpreterFrame) int {
	return frameOffset(ts, frame)
}

// codeLine returns the line of the instruction pc of co, or -1. orochi: it is
// PyCode_Addr2Line for the index of an instruction of orochi's.
func codeLine(co *PyCodeObject, pc int) int {
	if pc < 0 {
		return int(co.coFirstlineno)
	}
	positions := co.positions()
	if pc >= len(positions) {
		return -1
	}
	return int(positions[pc].Line)
}

// PyCode_Addr2Line returns the line of the code unit at the byte offset addrq,
// or -1.
func PyCode_Addr2Line(co *PyCodeObject, addrq int) int {
	if addrq < 0 {
		return int(co.coFirstlineno)
	}
	// _PyCode_CheckLineNumber
	var bounds PyCodeAddressRange
	_PyLineTable_InitAddressRange(code_linetable(co), int(co.coFirstlineno), &bounds)
	for bounds.ar_end <= addrq {
		if !_PyLineTable_NextAddressRange(&bounds) {
			return -1
		}
	}
	return int(bounds.ar_line)
}
