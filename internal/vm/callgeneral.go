package vm

import "unsafe"

// General positional Python-call caches and frame binding. This is orochi's
// form of CPython's CALL_PY_GENERAL: no keyword arguments, *args or **kw,
// with defaults and keyword-only defaults already resolved enough that a
// hit only copies values and makes the frame's cells. The auxiliary entry
// is outside the inline cache's fixed layout; the frame sweep drops it with
// the rest of the call cache so it does not keep objects alive across
// gc.collect().
type pythonCallGeneralCache struct {
	defaults          *TupleObject
	kwdefaults        *DictObject
	kwdefaultsVersion uint64
	closure           *TupleObject
	kwentries         []*PyDictKeyEntry
}

// makePythonCallGeneralCache builds the auxiliary guard of one positional
// call shape. It returns nil when that shape cannot bind successfully
// without the full binder (too many or missing arguments, a missing
// keyword-only default, a variadic or generator function, or a keyword
// defaults table whose general keys could make even probing it run Python
// code). Keyword-only lookups use the all-Unicode table directly, so making
// the cache cannot execute a comparison.
func makePythonCallGeneralCache(fn *PyFunctionObject, positional int) *pythonCallGeneralCache {
	code := fn.funcCode
	if positional > code.coArgcount || code.coFlags&(CO_VARARGS|CO_VARKEYWORDS|CO_OPTIMIZED) != CO_OPTIMIZED ||
		code.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 {
		return nil
	}
	defcount := 0
	if fn.funcDefaults != nil {
		defcount = len(fn.funcDefaults.ObItem)
	}
	if positional < code.coArgcount-defcount {
		return nil
	}
	if n := code.coNfreevars; n != 0 && (fn.funcClosure == nil || len(fn.funcClosure.ObItem) != n) {
		return nil
	}

	aux := &pythonCallGeneralCache{
		defaults: fn.funcDefaults,
		closure:  fn.funcClosure,
	}
	if kd := fn.funcKwdefaults; kd != nil {
		aux.kwdefaults = kd
		aux.kwdefaultsVersion = kd.maVersion
	}
	if code.coKwonlyargcount != 0 {
		kd := fn.funcKwdefaults
		if kd == nil || kd.maKeys.dkKind == DICT_KEYS_GENERAL {
			return nil
		}
		aux.kwentries = make([]*PyDictKeyEntry, code.coKwonlyargcount)
		for i := range aux.kwentries {
			name := code.coLocalsplusnames.ObItem[code.coArgcount+i]
			ix := _PyDictKeys_StringLookup(kd.maKeys, name)
			if ix < 0 {
				return nil
			}
			aux.kwentries[i] = &DK_UNICODE_ENTRIES(kd.maKeys)[ix]
		}
	}
	return aux
}

// pythonCallGeneralStateCurrent repeats the mutable part of the guard: the
// same code object is checked by the caller, while __defaults__,
// __kwdefaults__ and the closure can change or the defaults dict can be
// mutated. Value replacement in that dict needs no version check because
// each hit reads the value through the cached entry, as the global caches
// do.
func pythonCallGeneralStateCurrent(fn *PyFunctionObject, aux *pythonCallGeneralCache) bool {
	if fn.funcDefaults != aux.defaults || fn.funcKwdefaults != aux.kwdefaults || fn.funcClosure != aux.closure {
		return false
	}
	return aux.kwdefaults == nil || aux.kwdefaults.maVersion == aux.kwdefaultsVersion
}

// pushGeneralCall is the hit of a CALL_PY_GENERAL cache (cacheCallPyGeneral)
// for the call at pc whose callee and positional arguments are callable and
// regs[args0:args0+positional]. It pushes the callee's frame, binding the
// arguments, the defaults, the keyword-only defaults, the cells and the free
// variables, makes it the current frame and returns it. It returns nil, with
// nothing changed, when the guard fails or when the call needs the slow
// instruction: pending work, the recursion limit, or a data or frame stack
// chunk that is full.
//
//go:noinline
func pushGeneralCall(ts *ThreadState, frame *_PyInterpreterFrame, c *inlineCache, pc int, regs []Value, callable Value, args0, positional int) *_PyInterpreterFrame {
	if !Py_IS_TYPE(callable, &PyFunction_Type) || !Is(c.value, callable) {
		return nil
	}
	fn := asFunction(callable)
	callcode := fn.funcCode
	aux := (*pythonCallGeneralCache)(c.owner)
	if unsafe.Pointer(callcode) != c.entry || positional != int(c.index) ||
		fn.funcDefaults != aux.defaults || fn.funcKwdefaults != aux.kwdefaults || fn.funcClosure != aux.closure ||
		(aux.kwdefaults != nil && aux.kwdefaults.maVersion != aux.kwdefaultsVersion) {
		return nil
	}
	if framestressBuild {
		frame.instrPtr = pc
	}
	framestressBeforeCall(ts)
	if ts.pyRecursionRemaining <= 0 || ts.evalBreaker() {
		return nil
	}
	var newFrame *_PyInterpreterFrame
	if chunk := ts.datastack; chunk != nil && chunk.top+callcode.coFramesize <= len(chunk.data) {
		if fchunk := ts.framestack; fchunk != nil {
			if fchunk.top == frameChunkLen && fchunk.next != nil {
				fchunk = fchunk.next
				ts.framestack = fchunk
			}
			if fchunk.top < frameChunkLen {
				newFrame = &fchunk.frames[fchunk.top]
				fchunk.top++
				if fchunk.top > fchunk.dirty {
					fchunk.dirty = fchunk.top
				}
				newFrame.localsplus = chunk.data[chunk.top : chunk.top+callcode.coFramesize : chunk.top+callcode.coFramesize]
				chunk.top += callcode.coFramesize
				if chunk.top > chunk.dirty {
					chunk.dirty = chunk.top
				}
			}
		}
	}
	if newFrame == nil {
		return nil
	}
	newFrame.fExecutable = callcode.value()
	newFrame.previous = frame
	newFrame.fFuncobj = valueOf(fn)
	newFrame.fGlobals = fn.funcGlobals
	newFrame.fBuiltins = fn.funcBuiltins
	newFrame.fLocals = NULL
	newFrame.frameObj = nil
	newFrame.instrPtr = 0
	newFrame.owner = FRAME_OWNED_BY_THREAD
	newFrame.isEntry = false
	newFrame.gen = nil
	newFrame.initObj = NULL
	localsplus := newFrame.localsplus
	firstUnbound := callcode.coArgcount + callcode.coKwonlyargcount
	endUnbound := callcode.coNlocalsplus - callcode.coNfreevars
	for i := firstUnbound; i < endUnbound; i++ {
		localsplus[i].O = nil
	}
	copy(localsplus[:positional], regs[args0:args0+positional])
	if positional < callcode.coArgcount {
		defcount := len(aux.defaults.ObItem)
		firstDefault := callcode.coArgcount - defcount
		for i := positional; i < callcode.coArgcount; i++ {
			localsplus[i] = aux.defaults.ObItem[i-firstDefault]
		}
	}
	for i, entry := range aux.kwentries {
		localsplus[callcode.coArgcount+i] = entry.meValue
	}
	if callcode.coNcellvars != 0 {
		for i, kind := range callcode.coLocalspluskinds {
			if kind&CO_FAST_CELL != 0 {
				localsplus[i] = PyCell_New(localsplus[i])
			}
		}
	}
	if n := callcode.coNfreevars; n != 0 {
		offset := callcode.coNlocalsplus - n
		copy(localsplus[offset:offset+n], fn.funcClosure.ObItem)
	}
	framestressPoisonFrame(newFrame)
	frame.instrPtr = pc
	ts.currentFrame = newFrame
	ts.pyRecursionRemaining--
	return newFrame
}
