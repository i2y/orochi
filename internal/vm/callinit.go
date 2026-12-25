package vm

import "github.com/i2y/orochi/internal/bytecode"

// The calls of classes whose objects are ordinary ones and whose __init__ is a
// Python function (CALL_ALLOC_AND_ENTER_INIT): the call makes the object and
// enters the frame of __init__, which returns the object (setInitObj). The driver
// makes them for every __init__, and evalFast those that bind each argument to a
// parameter (coExactArgs), as cacheCallInit of OpCallNative.
//
// What the call enters is a property of the class (TypeObject.init), not of the
// site: so a site that calls many classes hits as one that calls a single one.

// initOfClass returns the __init__ that a call of t enters after it has made the
// object, or nil when a call of t does something else or t cannot say so.
//
// t keeps the answer until it is modified, as an attribute cache does. orochi:
// CPython's _spec_cache.init. It also requires that tp_alloc is
// PyType_GenericAlloc: here it always is.
func initOfClass(ts *ThreadState, t *TypeObject) *PyFunctionObject {
	if t.init != nil {
		return t.init
	}
	if !isFunc(t.TpNew, object_new) || !isFunc(t.TpInit, slot_tp_init) || t.TpFlags&Py_TPFLAGS_IS_ABSTRACT != 0 {
		return nil
	}
	// Without the __get__ of a descriptor, which the generic call runs, as it
	// makes the object of an __init__ that is no function.
	meth := _PyType_Lookup(ts, t, _Py_ID.__init__)
	if meth.IsNULL() || !Py_IS_TYPE(meth, &PyFunction_Type) {
		return nil
	}
	if t.TpVersionTag != 0 {
		t.init = asFunction(meth)
	}
	return asFunction(meth)
}

// initOfCallable is initOfClass for any callable. The metaclass of a class may
// have a __call__ of its own, which the class does not know.
func initOfCallable(ts *ThreadState, callable Value) *PyFunctionObject {
	if tp := Py_TYPE(callable); tp != &PyType_Type && (!PyType_Check(callable) || !isFunc(tp.TpCall, type_tp_call)) {
		return nil
	}
	return initOfClass(ts, asType(callable))
}

// callInit makes the call of the OpCallNative in at pc, whose kind is
// cacheCallInit and whose arguments are the total registers from args0: it makes
// the object and pushes the frame of __init__, which evalFast goes on with. When
// the guard fails, or the frame needs what OpCallPySimple leaves to the driver
// too, nothing has happened.
func callInit(ts *ThreadState, frame *_PyInterpreterFrame, in *bytecode.Instr, pc int, regs []Value, args0, total int32) int {
	callable := regLoad(regs, in.B)
	if tp := callable.O.ObType; tp != &PyType_Type && (!PyType_Check(callable) || !isFunc(tp.TpCall, type_tp_call)) {
		return nativeCallMiss
	}
	t := asType(callable)
	fn := t.init
	if fn == nil {
		// The class is new at this site or was modified.
		if fn = initOfClass(ts, t); fn == nil {
			return nativeCallMiss
		}
	}
	callcode := fn.funcCode
	chunk, fchunk := ts.datastack, ts.framestack
	if callcode.coExactArgs != total+1 ||
		ts.pyRecursionRemaining <= 0 || callcode.coInline == nil ||
		chunk == nil || chunk.top+callcode.coFramesize >= len(chunk.data) ||
		fchunk == nil {
		return nativeCallRefused
	}
	ftop := uint(fchunk.top)
	if ftop >= frameChunkLen {
		return nativeCallRefused
	}
	if ts.entryBreaker() && !ts.mayEnter(callcode) {
		return nativeCallRefused
	}
	frame.instrPtr = pc
	framestressBeforeCall(ts)
	// It has no way to fail: Go ends the process when there is no memory.
	obj := PyType_GenericAlloc(ts, t, 0)
	// The push of OpCallPySimple, with the object as the first argument.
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
	next.special = frameRare
	next.monNext, next.monPending = 0, 0
	next.fExecutable.O = &callcode.Object
	next.previous = frame
	next.fFuncobj.O = &fn.Object
	next.fGlobals = globals
	next.fBuiltins = builtins
	next.initObj = obj
	next.localsplus = locals
	ts.currentFrame = next
	locals[0] = obj
	n := int32(1)
	for ; n <= total; n++ {
		regStore(locals, n, regLoad(regs, args0+n-1))
	}
	for ; int(n) < callcode.coNlocalsplus; n++ {
		locals[n].O = nil
	}
	framestressPoisonFrame(next)
	ts.pyRecursionRemaining--
	return nativeCallEntered
}
