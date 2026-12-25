package vm

import (
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// enterProperty runs the OpLoadAttrProperty in at pc, with the cache c
// (LOAD_ATTR_PROPERTY): it pushes the frame of the getter, which evalFast goes on
// with, as the driver does it (pushPythonInlineFrame). The getter returns its value
// to the register A of the instruction, as the function of a call does, so its frame
// needs no mark. When the guard fails, or the frame needs what OpCallPySimple leaves
// to the driver too, nothing has happened.
func enterProperty(ts *ThreadState, frame *_PyInterpreterFrame, in *bytecode.Instr, c *inlineCache, pc int, regs []Value) int {
	self := regLoad(regs, in.B)
	if Py_TYPE(self).TpVersionTag != c.version {
		return nativeCallMiss
	}
	// The version proves the function, but not its code.
	fn := asFunction(c.value.get())
	callcode := fn.funcCode
	chunk, fchunk := ts.datastack, ts.framestack
	if !c.entry.is(unsafe.Pointer(callcode)) ||
		ts.pyRecursionRemaining <= 0 || callcode.coInline == nil ||
		chunk == nil || chunk.top+callcode.coFramesize >= len(chunk.data) ||
		fchunk == nil {
		return nativeCallRefused
	}
	ftop := uint(fchunk.top)
	if ftop >= frameChunkLen {
		return nativeCallRefused
	}
	if ts.entryBreaker() && !ts.countEntry() {
		return nativeCallRefused
	}
	frame.instrPtr = pc
	framestressBeforeCall(ts)
	// The push of OpCallPySimple.
	next := &fchunk.frames[ftop]
	fchunk.top = int(ftop) + 1
	framestressCheckFree(next)
	top := chunk.top + callcode.coFramesize
	locals := chunk.data[chunk.top:top:top]
	chunk.top = top
	if top > chunk.dirty {
		chunk.dirty = top
	}
	globals, builtins := fn.funcGlobals, fn.funcBuiltins
	next.instrPtr = 0
	next.fExecutable.O = &callcode.Object
	next.previous = frame
	next.fFuncobj.O = &fn.Object
	next.fGlobals = globals
	next.fBuiltins = builtins
	next.localsplus = locals
	ts.currentFrame = next
	locals[0] = self
	for n := 1; n < callcode.coNlocalsplus; n++ {
		locals[n].O = nil
	}
	framestressPoisonFrame(next)
	ts.pyRecursionRemaining--
	return nativeCallEntered
}
