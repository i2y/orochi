// orochi's approximation of reference-count finalization for dead
// temporaries and popped frames, used before garbage collections and when
// an exporter must decide whether memoryview exports remain
// (memoryview_settle_exports, memoryview_exports.go).

package vm

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// python_clear_dead_frame_registers drops the temporary registers of an
// active frame that its bytecode does not read again. orochi: CPython's
// reference counts release a temporary as soon as the evaluation stack
// drops it; orochi's registers would otherwise keep it reachable for the
// rest of the frame. Only temporary registers are touched: fast locals are
// observable through locals() and frame introspection. A temporary is dead
// when no path from the current instruction reads it before it is written.
// A path into an exception handler counts (the handler may read the old
// value), but a write by an instruction of a try body still ends the old
// value's life on the path that leaves it normally, so that a loop around a
// try statement does not keep the last iteration's temporaries.
func python_clear_dead_frame_registers(frame *_PyInterpreterFrame) {
	if frame.monPending&monKeepRegisters != 0 {
		return
	}
	python_clear_dead_frame_registers_at(frame, frame.instrPtr, -1)
}

// python_clear_dead_frame_registers_at clears the temporaries dead at pc,
// except preserve. A suspended Yield uses the next instruction's pc: its
// inputs have already been consumed and its output is written when the
// generator resumes, so neither is live while it is suspended.
func python_clear_dead_frame_registers_at(frame *_PyInterpreterFrame, pc int, preserve int32) {
	dead := framestressDeadValue()
	if frame.fExecutable == nil {
		return
	}
	code := _PyFrame_GetCode(frame)
	liveIn := code.liveInRegisters()
	if pc < 0 || pc >= len(liveIn) {
		return
	}
	live := liveIn[pc]
	for r := code.coNlocalsplus; r < len(frame.localsplus); r++ {
		if int32(r) == preserve {
			continue
		}
		word := uint(r) / 64
		if int(word) >= len(live) || live[word]&(uint64(1)<<(uint(r)%64)) == 0 {
			if frame.localsplus[r].O != dead.O {
				frame.localsplus[r].O = dead.O
			}
		}
	}
}

// python_compute_suspended_yield_live_registers returns the temporaries live
// in a frame suspended at the Yield at yieldPC. Normal resumption continues at
// yieldPC+1 after writing the sent value to the Yield's output, so that
// output is not live while the generator is suspended. close() and throw()
// instead raise at the Yield itself, so the registers live into a handler
// covering the Yield stay live too, the output among them. preserve is the yield-from iterator
// register, which close() and throw() can use even when ordinary dataflow
// no longer reads it. liveIn is bytecode.LiveInRegisters of the code: no Go
// code holds a slice of the registers of a suspended frame, so the outputs
// of the instruction that runs next (liveInRegisters) are not live in it.
func python_compute_suspended_yield_live_registers(code *PyCodeObject, liveIn [][]uint64, yieldPC int, preserve int32) []uint64 {
	pc := yieldPC + 1
	if pc < 0 || pc >= len(liveIn) {
		return nil
	}
	normal := liveIn[pc]
	live := append([]uint64(nil), normal...)
	if base := monitoringBaseInstructions(code); yieldPC >= 0 && yieldPC < len(base) {
		out := base[yieldPC].A
		if out >= 0 && out != preserve && int(out) < code.coFramesize {
			live[uint(out)/64] &^= uint64(1) << (uint(out) % 64)
		}
	}
	for _, h := range code.coExceptiontable {
		if int(h.Start) <= yieldPC && yieldPC < int(h.End) && int(h.Target) < len(liveIn) {
			// The edge into the handler writes the exception (and lasti)
			// into its entry registers before the handler reads them, so
			// what the suspended frame holds there is not live on that
			// path: the register compactor gives them to temporaries of the
			// body, such as the value that the Yield yields.
			handlerLive := append([]uint64(nil), liveIn[int(h.Target)]...)
			for _, r := range []int32{h.Reg, h.Reg + 1} {
				if r == h.Reg+1 && !h.Lasti {
					break
				}
				if r >= 0 && int(uint(r)/64) < len(handlerLive) {
					handlerLive[uint(r)/64] &^= uint64(1) << (uint(r) % 64)
				}
			}
			for i, x := range handlerLive {
				live[i] |= x
			}
			break
		}
	}
	if preserve >= 0 && int(preserve) < code.coFramesize {
		live[uint(preserve)/64] |= uint64(1) << (uint(preserve) % 64)
	}
	return live
}

// pythonYieldLiveness is the suspended-Yield liveness table of a code
// object: live is a bit set per instruction for gc.get_referents, and dead
// the same information as the registers OpYield clears. Both are immutable
// after publication.
type pythonYieldLiveness struct {
	live [][]uint64
	dead [][]int32
}

// python_compute_yield_liveness_slow computes and publishes the table of
// code. The fast path is yieldLiveness at OpYield.
func python_compute_yield_liveness_slow(code *PyCodeObject) *pythonYieldLiveness {
	mu := &code.lazy().yieldLiveMu
	mu.Lock()
	defer mu.Unlock()
	if y := code.yieldLiveness(); y != nil {
		return y
	}
	y := &pythonYieldLiveness{
		live: make([][]uint64, len(code.code)),
		dead: make([][]int32, len(code.code)),
	}
	base := monitoringBaseInstructions(code)
	if code.livenessTooLarge() {
		for pc, all := range everyRegisterLive(code) {
			if base[pc].Op == bytecode.OpYield {
				y.live[pc] = all
			}
		}
		code.coLazy.Load().yieldLive.Store(y)
		return y
	}
	liveIn := bytecode.LiveInRegisters(&bytecode.Code{
		Instrs:          base,
		Handlers:        code.coExceptiontable,
		NRegs:           code.stacksize(),
		LocalsPlusKinds: code.kinds(),
	}, code.coNlocalsplus)
	for pc, in := range base {
		if in.Op != bytecode.OpYield {
			continue
		}
		preserve := int32(-1)
		if in.Flags&1 != 0 {
			preserve = in.C
		}
		y.live[pc] = python_compute_suspended_yield_live_registers(code, liveIn, pc, preserve)
		for r := code.coNlocalsplus; r < code.coFramesize; r++ {
			word := uint(r) / 64
			if int(word) >= len(y.live[pc]) || y.live[pc][word]&(uint64(1)<<(uint(r)%64)) == 0 {
				y.dead[pc] = append(y.dead[pc], int32(r))
			}
		}
	}
	code.coLazy.Load().yieldLive.Store(y)
	return y
}

// yieldLiveness returns the table of code, or nil when it has none yet.
func (co *PyCodeObject) yieldLiveness() *pythonYieldLiveness {
	if l := co.coLazy.Load(); l != nil {
		return l.yieldLive.Load()
	}
	return nil
}

// python_yield_liveness returns the table of code, computing it on first use.
func python_yield_liveness(code *PyCodeObject) *pythonYieldLiveness {
	if y := code.yieldLiveness(); y != nil {
		return y
	}
	return python_compute_yield_liveness_slow(code)
}

// python_suspended_yield_live_registers is the suspended-Yield liveness of
// code at yieldPC. The bit set must not be changed.
func python_suspended_yield_live_registers(code *PyCodeObject, yieldPC int) []uint64 {
	y := python_yield_liveness(code)
	if yieldPC < 0 || yieldPC >= len(y.live) {
		return nil
	}
	return y.live[yieldPC]
}

// python_sweep_thread_frames drops references that the datastack and its
// frames still hold after CPython's reference counts would have dropped
// them. Popped frame structs are zeroed, datastack slots above every
// chunk's top become NULL, and live frames lose the temporaries dead at
// their current instruction. The sweeping thread must hold the GIL.
//
// Every store is an ordinary Go pointer store, never an unsafe view or a
// non-write-barrier memory clear: the barrier shades a pointer it removes
// while the collector marks. That matters when Go code still holds the
// same object in a local (a return value is the ordinary case) but the
// datastack copy was its only heap reference.
func python_sweep_thread_frames(ts *ThreadState) {
	// The type cache holds the values it caches, where C borrows them.
	if interp := ts.interp; interp != nil && interp.typeCache.used {
		type_cache_clear(&interp.typeCache)
	}
	// So do the closures of compiled code, whose next check finds them again.
	if interp := ts.interp; interp != nil && interp.aotEnv != nil {
		interp.aotEnv.drop()
	}
	// The entries that got their arguments in this buffer have read them.
	if len(ts.aotArgs) != 0 {
		clear(ts.aotArgs)
	}
	if interp := ts.interp; interp != nil && len(interp.simpleCallCaches) != 0 {
		for key := range interp.simpleCallCaches {
			code := key.code.Value()
			if code == nil {
				delete(interp.simpleCallCaches, key)
				continue
			}
			if key.pc < 0 || code.coInline == nil || int(key.pc) >= len(code.code) {
				delete(interp.simpleCallCaches, key)
				continue
			}
			c := cacheAt(code, int(key.pc))
			if c.kind == cacheCallPySimple || c.kind == cacheCallPyGeneral || c.kind == cacheCallPyGeneralCells || c.kind == cacheCallLen ||
				c.kind == cacheCallPyKw || c.kind == cacheCallPyKwCells || c.kind == cacheCallPyKwVariadic ||
				c.kind == cacheCallNativeListAppend || c.kind == cacheCallNativeIsinstance || c.kind == cacheModuleAttr ||
				c.kind == cacheCallPyAOT || singleEntryCacheKind(c.kind) {
				if singleEntryCacheKind(c.kind) {
					// The backoff of an attribute cache restarts: its next
					// publication is a first one.
					c.backoff = 0
					c.backoffShift = 0
				}
				c.dropObjects()
				c.shapeOrBuiltins = nil
				c.version = 0
				c.auxVersion = 0
				c.index = 0
				c.kind = cacheEmpty
				syncSiteOp(code, int(key.pc))
			}
		}
	}
	// The frames that wait for a generator hold nothing, but they are memory.
	ts.genFree = [genSizes]genFreeList{}
	python_sweep_stack(&greenletRegs{
		currentFrame: ts.currentFrame, datastack: ts.datastack, spareChunk: ts.spareChunk, frameChunks: ts.frameChunks,
	}, ts.checkedFrames)
	for r := range ts.waitingGreenlets {
		python_sweep_stack(r, ts.checkedFrames)
	}
}

// python_sweep_stack is python_sweep_thread_frames for the frames of a thread
// state, or of a greenlet that waits. checked are the checkedFrames of the thread.
func python_sweep_stack(r *greenletRegs, checked []*_PyInterpreterFrame) {
	dead := framestressDeadValue()
	for chunk := r.frameChunks; chunk != nil; chunk = chunk.next {
		for i, end := chunk.top, chunk.usedAbove(); i < end; i++ {
			chunk.frames[i] = _PyInterpreterFrame{}
		}
	}
	clearData := func(chunk *datastackChunk) {
		limit := chunk.dirty
		if chunk.top > limit {
			limit = chunk.top
		}
		// The whole Value: the sweep lowers dirty to top, so recycle
		// clears nothing above top, and a chunk it gives back to the pool
		// would otherwise keep the N of an int in its slots.
		for i := chunk.top; i < limit; i++ {
			if v := chunk.data[i]; v.O != dead.O || v.N != dead.N {
				chunk.data[i] = dead
			}
		}
		chunk.dirty = chunk.top
	}
	for chunk := r.datastack; chunk != nil; chunk = chunk.previous {
		clearData(chunk)
	}
	if spare := r.spareChunk; spare != nil {
		clearData(spare)
	}
	for frame := r.currentFrame; frame != nil; frame = frame.previous {
		python_clear_dead_frame_registers(frame)
		if !slices.Contains(checked, frame) {
			python_clear_output_register(frame)
		}
	}
}

// python_clear_output_register drops what the register for the result of the call
// that frame is in still holds. python_clear_dead_frame_registers leaves it, as a
// register that the instruction writes, but until the call returns it can hold an
// object that an earlier call left in the memory of the frame (frameRegisterHeld),
// such as a file that a function dropped and for whose end the call waits.
//
// A call stores its result last, and what then runs before the next instruction is
// the periodic check at its end: the caller leaves out a frame that is in one. A
// frame whose instructions have events is left out here, as their callbacks run
// after the call too, and one of compiled code.
func python_clear_output_register(frame *_PyInterpreterFrame) {
	if frame.fExecutable == nil || !PyCode_Check(objectValue(frame.fExecutable)) {
		return
	}
	code, pc := _PyFrame_GetCode(frame), frame.instrPtr
	if pc < 0 || pc >= len(code.code) || code.coMonitoring != nil || code.coAOTState != nil {
		return
	}
	switch code.code[pc].Op.Base() {
	case bytecode.OpCall, bytecode.OpCallKw, bytecode.OpCallEx:
		if r := code.liveness().stale[pc]; r >= 0 {
			frame.localsplus[r] = framestressDeadValue()
		}
	}
}

// python_sweep_all_frames sweeps every thread state of ts's interpreter.
func python_sweep_all_frames(ts *ThreadState) {
	interp := ts.interp
	if interp == nil {
		python_sweep_thread_frames(ts)
		return
	}
	swept := false
	with_head_lock(interp, func() {
		for thread := interp.threads.head; thread != nil; thread = thread.next {
			python_sweep_thread_frames(thread)
			if thread == ts {
				swept = true
			}
		}
	})
	if !swept {
		python_sweep_thread_frames(ts)
	}
}

// maxLivenessWords bounds the bit sets of liveness, of which the
// analysis makes several with a bit for each register and instruction: a
// t-string of 40000 parts, which has them all in registers as CPython has them
// on its stack, would take gigabytes when its frame ends. In a larger code
// object every register counts as live at every instruction, which keeps the
// objects of finished expressions until their registers are written again.
const maxLivenessWords = 1 << 21

// livenessLen returns the number of the instructions of code. That of code that
// has not run is counted in its encoding (ninstrs).
func (code *PyCodeObject) livenessLen() int {
	if n := len(code.code); n != 0 {
		return n
	}
	return code.ninstrs()
}

// livenessTooLarge reports whether code is above maxLivenessWords.
func (code *PyCodeObject) livenessTooLarge() bool {
	return code.livenessLen()*((code.coNlocalsplus+code.stacksize()+63)/64) > maxLivenessWords
}

// everyRegisterLive returns the liveness of code when every register counts as
// live at every instruction: the same bit set for all.
func everyRegisterLive(code *PyCodeObject) [][]uint64 {
	all := make([]uint64, (code.coNlocalsplus+code.stacksize()+63)/64)
	for i := range all {
		all[i] = ^uint64(0)
	}
	return slices.Repeat([][]uint64{all}, code.livenessLen())
}

// liveInRegisters is the per-instruction liveness of the code object's
// temporary registers, computed once. The current instruction's outputs
// count as live because its Go code may hold a slice of them. It is the same dataflow analysis the
// register compactor ran when the code was made; the export conflict scan
// and python_clear_dead_frame_registers read it, so it must not be recomputed on
// every conflict (its cost would grow with the code object), and the scan
// of one thread can race another thread's first use of the same code
// object, so retryOnce publishes it.
func (code *PyCodeObject) liveInRegisters() [][]uint64 {
	return code.liveness().regs
}

// frameRegisterHeld reports whether the temporary register r of a frame of
// code at the instruction pc holds a value that CPython's evaluation stack
// would hold: it is live, and not the output that the instruction has yet to
// write, whose memory can still have the value of a call that has returned
// (_PyThreadState_PopFrame clears nothing).
func (l *codeLiveIn) frameRegisterHeld(pc, r int) bool {
	if pc < 0 || pc >= len(l.regs) {
		return false
	}
	live, word := l.regs[pc], uint(r)/64
	return int(word) < len(live) && live[word]&(uint64(1)<<(uint(r)%64)) != 0 && int(l.stale[pc]) != r
}

// liveness returns the liveness of code, which it computes once.
func (code *PyCodeObject) liveness() *codeLiveIn {
	l := &code.lazy().live
	l.once.Do(func() {
		if code.livenessTooLarge() {
			l.regs = everyRegisterLive(code)
			l.stale = slices.Repeat([]int32{-1}, len(l.regs))
			return
		}
		l.regs, l.stale = bytecode.LiveInOrWrittenRegisters(&bytecode.Code{
			Instrs:          monitoringBaseInstructions(code),
			Handlers:        code.coExceptiontable,
			NRegs:           code.stacksize(),
			LocalsPlusKinds: code.kinds(),
		}, code.coNlocalsplus)
	})
	return l
}
