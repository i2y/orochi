// The frames of generators.
//
// orochi: in CPython the frame of a generator, coroutine or async generator is
// the end of the generator's own memory, which its last reference frees, and
// the next call gets. Here Go's collector would have to find it: a frame has
// 200 to 1300 bytes, and a server's request awaits dozens of coroutines. So the
// frame is an allocation of its own, which leaves the generator when that
// finishes and serves the next call. The generator itself, a small object, is
// never used again: whoever holds it has a finished generator for ever.
//
// The interpreter's own pointers to a frame end before the frame does, as those
// to a frame of the thread's stack, whose memory each call uses again. What
// can outlive it is a frame object (of a traceback, sys._getframe(), gi_frame, a
// trace function). A frame that has one is not used again: it stays the frame of
// the frame object (gen_clear_frame).
//
// A frame refers to its generator while that runs, and no longer. The generator
// can have a Go finalizer (finalize_asyncio.go), which Go never runs for an
// object in a cycle. A frame object has a weak pointer in place of it: ordinary
// code makes a cycle of a generator that is dropped at a yield in an except
// block, which has the exception, its traceback, the frame object and through it
// the frame.

package vm

import (
	"unsafe"
	"weak"
)

// genFrame is the frame of a generator with what else it needs until it
// finishes.
type genFrame struct {
	_PyInterpreterFrame
	excState errStackItem // CPython's gi_exc_state
}

// asGenFrame returns the genFrame of frame, that of a generator.
func asGenFrame(frame *_PyInterpreterFrame) *genFrame {
	return (*genFrame)(unsafe.Pointer(frame))
}

// genFreeMax is the number of frames of each size that a thread keeps for the
// next generators: the depth of the awaits of a large application, or a few
// requests. All of them together have 86 KB.
const genFreeMax = 16

// genSizes is the number of the sizes of frames that are one allocation with
// their registers.
const genSizes = 11

// genFreeList are the frames of one size that wait for a generator. They hold
// no reference: all is zero but the slice of the registers and the size.
type genFreeList struct {
	n      int
	frames [genFreeMax]*genFrame
}

// The frames with the room for registers that exactly fills one of Go's small
// size classes.
type (
	genFrameSlots4 struct {
		genFrame
		slots [4]Value
	}
	genFrameSlots6 struct {
		genFrame
		slots [6]Value
	}
	genFrameSlots8 struct {
		genFrame
		slots [8]Value
	}
	genFrameSlots10 struct {
		genFrame
		slots [10]Value
	}
	genFrameSlots12 struct {
		genFrame
		slots [12]Value
	}
	genFrameSlots16 struct {
		genFrame
		slots [16]Value
	}
	genFrameSlots20 struct {
		genFrame
		slots [20]Value
	}
	genFrameSlots24 struct {
		genFrame
		slots [24]Value
	}
	genFrameSlots35 struct {
		genFrame
		slots [35]Value
	}
	genFrameSlots47 struct {
		genFrame
		slots [47]Value
	}
	genFrameSlots71 struct {
		genFrame
		slots [71]Value
	}
)

// genSizeOf has the index of the size of a frame with n registers. One with
// more has an array of its own.
var genSizeOf = [...]uint8{
	0, 0, 0, 0, 0,
	1, 1,
	2, 2,
	3, 3,
	4, 4,
	5, 5, 5, 5,
	6, 6, 6, 6,
	7, 7, 7, 7,
	8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8,
	9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9,
	10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10,
}

// newGenFrame returns a frame with n registers for a generator, all of it zero
// but localsplus and genSize.
func newGenFrame(ts *ThreadState, n int) *genFrame {
	if n < len(genSizeOf) {
		free := &ts.genFree[genSizeOf[n]]
		if i := free.n - 1; i >= 0 {
			f := free.frames[i]
			if framestressBuild && ts.heldFrame == &f._PyInterpreterFrame {
				// A handler that returns is not a quiet one (findQuietHandler).
				panic("framestress: the frame of a held traceback is used again")
			}
			free.frames[i] = nil
			free.n = i
			f.localsplus = f.localsplus[:n]
			return f
		}
	}
	return allocGenFrame(n)
}

// allocGenFrame is newGenFrame when no frame waits.
func allocGenFrame(n int) *genFrame {
	var f *genFrame
	var slots []Value
	switch {
	case n <= 4:
		x := &genFrameSlots4{}
		f, slots = &x.genFrame, x.slots[:]
	case n <= 6:
		x := &genFrameSlots6{}
		f, slots = &x.genFrame, x.slots[:]
	case n <= 8:
		x := &genFrameSlots8{}
		f, slots = &x.genFrame, x.slots[:]
	case n <= 10:
		x := &genFrameSlots10{}
		f, slots = &x.genFrame, x.slots[:]
	case n <= 12:
		x := &genFrameSlots12{}
		f, slots = &x.genFrame, x.slots[:]
	case n <= 16:
		x := &genFrameSlots16{}
		f, slots = &x.genFrame, x.slots[:]
	case n <= 20:
		x := &genFrameSlots20{}
		f, slots = &x.genFrame, x.slots[:]
	case n <= 24:
		x := &genFrameSlots24{}
		f, slots = &x.genFrame, x.slots[:]
	case n <= 35:
		x := &genFrameSlots35{}
		f, slots = &x.genFrame, x.slots[:]
	case n <= 47:
		x := &genFrameSlots47{}
		f, slots = &x.genFrame, x.slots[:]
	case n < len(genSizeOf):
		x := &genFrameSlots71{}
		f, slots = &x.genFrame, x.slots[:]
	default:
		return &genFrame{_PyInterpreterFrame: _PyInterpreterFrame{localsplus: make([]Value, n)}}
	}
	f.localsplus = slots[:n]
	f.genSize = genSizeOf[n] + 1
	return f
}

// running makes gen, which goes into FRAME_EXECUTING, the generator that ts
// runs: its exception state is the top one, and its frame refers to it.
func (gen *PyGenObject) running(ts *ThreadState) {
	f := gen.giFrame
	f.gen = gen
	f.excState.previous = ts.excInfo
	ts.excInfo = &f.excState
}

// stopped ends the reference of the frame of gen to gen, which is suspended
// again: its frame object, if it has one, gets a weak one.
func (gen *PyGenObject) stopped() {
	f := gen.giFrame
	f.gen = nil
	if f.special&(frameShown|frameSelf) != 0 {
		gen.stoppedSlow()
	}
}

func (gen *PyGenObject) stoppedSlow() {
	f := gen.giFrame
	if f.special&frameShown != 0 {
		f.special &^= frameShown
		f.frameObj.setGenerator(gen)
	}
	if f.special&frameSelf != 0 {
		gen.hideSelf()
	}
}

// genSelf stands for a generator in its own registers.
var genSelf = Object{ObType: &PyBaseObject_Type}

// hideSelf puts genSelf into the registers of gen, which is suspended, that
// refer to gen itself, as after `gen.send(gen)`.
//
// orochi: they would make a cycle of gen and its frame, and if gen has a Go
// finalizer, Go would never find that nobody refers to it any more. gen is then
// in a state that evalFast does not know, and whatever runs its frame or shows
// it calls showSelf first. It is done when gen has been sent to itself, and
// when it gets its finalizer. A frame with a frame object stays as it is, for a
// program can look at the registers through that.
func (gen *PyGenObject) hideSelf() {
	state := gen.giFrameState
	if state != FRAME_SUSPENDED && state != FRAME_SUSPENDED_YIELD_FROM {
		return
	}
	f := gen.giFrame
	f.special &^= frameSelf
	if f.frameObj != nil {
		return
	}
	for i := range f.localsplus {
		if f.localsplus[i].O == &gen.Object {
			f.localsplus[i].O = &genSelf
			gen.giFrameState = state + (FRAME_SUSPENDED_SELF - FRAME_SUSPENDED)
		}
	}
}

// showSelf undoes hideSelf, which the next yield does again.
func (gen *PyGenObject) showSelf() {
	if gen.giFrameState >= FRAME_SUSPENDED_SELF {
		gen.showSelfSlow()
	}
}

func (gen *PyGenObject) showSelfSlow() {
	f := gen.giFrame
	for i := range f.localsplus {
		if f.localsplus[i].O == &genSelf {
			f.localsplus[i].O = &gen.Object
		}
	}
	f.special |= frameSelf
	gen.giFrameState -= FRAME_SUSPENDED_SELF - FRAME_SUSPENDED
}

// setGenerator makes f the frame object of the suspended generator gen, whose
// frame it has.
func (f *PyFrameObject) setGenerator(gen *PyGenObject) { f.fGenerator = weak.Make(gen) }

// link makes the frame of gen the current one while gen_throw calls the
// subiterator that gen delegates to: not to run it, but for the traceback.
func (gen *PyGenObject) link(ts *ThreadState) {
	frame := gen.iframe()
	frame.gen = gen
	frame.previous = ts.currentFrame
	ts.currentFrame = frame
}

// unlink is the end of link: prev is the current frame again.
func (gen *PyGenObject) unlink(ts *ThreadState, prev *_PyInterpreterFrame) {
	ts.currentFrame = prev
	gen.iframe().previous = nil
	gen.stopped()
}

// gen_clear_frame takes its frame from gen, whose state is already
// FRAME_CLEARED and which is not the running generator any more: the frame
// object of the frame keeps it, and one that has none waits for the next
// generator. Nothing but gen and the caller, which is about to drop it, refers
// to the frame then.
func gen_clear_frame(ts *ThreadState, gen *PyGenObject) {
	f := gen.giFrame
	if ts.heldFrame == &f._PyInterpreterFrame {
		settleHeldTraceback(ts)
	}
	gen.giFrame = nil
	f.excState = errStackItem{}
	regs, size := f.localsplus, f.genSize
	if obj := f.frameObj; obj != nil {
		// _PyFrame_ClearExceptCode for a frame object. orochi: CPython hands
		// the frame over only when the frame object has other references
		// (!_PyObject_IsUniquelyReferenced); Go cannot tell. The variables are
		// what a frame object shows, and the temporaries are dead.
		obj.fGenerator = weak.Pointer[PyGenObject]{}
		f.frameObj, f.gen, f.previous = nil, nil, nil
		f.owner = FRAME_OWNED_BY_FRAME_OBJECT
		f.special = frameRare
		clear(regs[min(gen.giCode.coNlocalsplus, len(regs)):])
		return
	}
	clear(regs)
	f._PyInterpreterFrame = _PyInterpreterFrame{localsplus: regs, genSize: size}
	if size == 0 {
		return
	}
	if free := &ts.genFree[size-1]; free.n < genFreeMax {
		free.frames[free.n] = f
		free.n++
	}
}
