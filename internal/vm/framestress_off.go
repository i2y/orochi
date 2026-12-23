//go:build !framestress

package vm

import "github.com/i2y/orochi/internal/bytecode"

// framestressBuild reports whether this binary has the framestress hooks.
const framestressBuild = false

// codeStress is empty in a normal build, so that code objects carry no
// framestress state.
type codeStress struct{}

// The framestress build's hooks compile to nothing in a normal build.
func framestressPoisonFrame(frame *_PyInterpreterFrame) {}

func framestressCheckFree(frame *_PyInterpreterFrame) {}

func framestressCheckReads(ts *ThreadState, code *PyCodeObject, instrs []bytecode.Instr, regs []Value, pc int) bool {
	return false
}

func framestressBeforeCall(ts *ThreadState) {}

func framestressDeadValue() Value { return NULL }
