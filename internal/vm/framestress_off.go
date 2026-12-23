//go:build !framestress

package vm

import "github.com/i2y/orochi/internal/bytecode"

// framestressBuild reports whether this binary has the framestress hooks.
const framestressBuild = false

// codeStress is empty in a normal build, so that code objects carry no
// framestress state.
type codeStress struct{}

// maxSites is the number of instructions of a code object that can have an
// inline cache of their own (Instr.Cache). The others share a further one, which
// nothing fills (cacheNever).
const maxSites = 1<<16 - 1

// The framestress build's hooks compile to nothing in a normal build.
func framestressCheckSite(code *PyCodeObject, in *bytecode.Instr, op bytecode.Op) {}

func framestressPoisonFrame(frame *_PyInterpreterFrame) {}

func framestressCheckFree(frame *_PyInterpreterFrame) {}

func framestressCheckReads(ts *ThreadState, code *PyCodeObject, instrs []bytecode.Instr, regs []Value, pc int) bool {
	return false
}

func framestressBeforeCall(ts *ThreadState) {}

func framestressDeadValue() Value { return NULL }

func framestressCheckPart(s *StrObject) {}
