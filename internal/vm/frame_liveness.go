// orochi's approximation of reference-count finalization for dead
// temporaries, used when an exporter must decide whether memoryview exports
// remain (memoryview_settle_exports, memoryview_exports.go).

package vm

import "github.com/i2y/orochi/internal/bytecode"

// python_clear_dead_registers drops the temporary registers of the active
// frames that their bytecode does not read again. orochi: CPython's
// reference counts release a temporary as soon as the evaluation stack
// drops it; orochi's registers would otherwise keep it reachable for the
// rest of the frame. Only temporary registers are touched: fast locals are
// observable through locals() and frame introspection. A temporary is dead
// when no path from the current instruction reads it before it is written.
// A path into an exception handler counts (the handler may read the old
// value), but a write by an instruction of a try body still ends the old
// value's life on the path that leaves it normally, so that a loop around a
// try statement does not keep the last iteration's temporaries.
func python_clear_dead_registers(ts *ThreadState) {
	// Builtin methods run without a frame of their own, so the temporary
	// may be in the current Python frame or in any caller suspended behind
	// it (shared_memory.close is the example that needs the caller chain).
	for frame := ts.currentFrame; frame != nil; frame = frame.previous {
		if frame.fExecutable.IsNULL() {
			continue
		}
		code := _PyFrame_GetCode(frame)
		pc := frame.instrPtr
		liveIn := code.liveInRegisters()
		if pc < 0 || pc >= len(liveIn) {
			continue
		}
		live := liveIn[pc]
		for r := code.coNlocalsplus; r < len(frame.localsplus); r++ {
			word := uint(r) / 64
			if int(word) >= len(live) || live[word]&(uint64(1)<<(uint(r)%64)) == 0 {
				frame.localsplus[r] = NULL
			}
		}
	}
}

// liveInRegisters is the per-instruction liveness of the code object's
// temporary registers, computed once. It is the same dataflow analysis the
// register compactor ran when the code was made; the export conflict scan
// and python_clear_dead_registers read it, so it must not be recomputed on
// every conflict (its cost would grow with the code object), and the scan
// of one thread can race another thread's first use of the same code
// object, so sync.Once publishes it.
func (code *PyCodeObject) liveInRegisters() [][]uint64 {
	code.coLiveInOnce.Do(func() {
		code.coLiveIn = bytecode.LiveInRegisters(&bytecode.Code{
			Instrs:   code.code,
			Handlers: code.coExceptiontable,
			NRegs:    code.coStacksize,
		}, code.coNlocalsplus)
	})
	return code.coLiveIn
}
