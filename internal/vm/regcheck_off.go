//go:build !framestress || !regcheck

package vm

import "github.com/i2y/orochi/internal/bytecode"

// regcheckBuild reports whether this binary checks the registers (regcheck_on.go).
const regcheckBuild = false

type regcheckState struct{}

type regcheckCode struct{}

// The hooks of the regcheck build compile to nothing in the others.
func regcheckDispatch(ts *ThreadState, code *PyCodeObject, instrs []bytecode.Instr, regs []Value, pc int) {
}

func regcheckNewFrame(frame *_PyInterpreterFrame) {}

func regcheckStored(r *Value) {}
