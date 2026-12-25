package vm

import (
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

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
	kwentries         []*PyDictUnicodeEntry
	// kwnames is the tuple of keyword names of a CALL_KW site (the
	// instruction's constant), nil for a CALL, and kwslots the parameter
	// that each keyword binds.
	kwnames *TupleObject
	kwslots []int32
}

// boundKeywordOnly stands in the kwentries of a keyword-call cache for a
// keyword-only parameter that the call's keywords bind: its value is
// written first and the keyword's replaces it.
var boundKeywordOnly PyDictUnicodeEntry

// makePythonCallGeneralCache builds the auxiliary guard of one positional
// call shape. It returns nil when that shape cannot bind successfully
// without the full binder (too many or missing arguments, a missing
// keyword-only default, a variadic or generator function, or a keyword
// defaults table whose general keys could make even probing it run Python
// code), or whose function is compiled (aotEnterBound). Keyword-only lookups
// use the all-Unicode table directly, so making the cache cannot execute a
// comparison.
func makePythonCallGeneralCache(fn *PyFunctionObject, positional int) *pythonCallGeneralCache {
	code := fn.funcCode
	if positional > code.coArgcount || code.coFlags&(CO_VARARGS|CO_VARKEYWORDS|CO_OPTIMIZED) != CO_OPTIMIZED ||
		code.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 || aotHasEntry(code) {
		return nil
	}
	defcount := 0
	if fn.funcDefaults != nil {
		defcount = len(fn.funcDefaults.ObItem)
	}
	if positional < code.coArgcount-defcount {
		return nil
	}
	if n := int(code.coNfreevars); n != 0 && (fn.funcClosure == nil || len(fn.funcClosure.ObItem) != n) {
		return nil
	}

	aux := &pythonCallGeneralCache{
		defaults: fn.funcDefaults,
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
		aux.kwentries = make([]*PyDictUnicodeEntry, code.coKwonlyargcount)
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

// makePythonCallKwCache builds the auxiliary guard of a CALL_KW site that
// calls fn with nargs arguments, self included, the last len(kwnames) of them
// the values of the keywords kwnames: CPython's CALL_KW_PY, whose
// _PY_FRAME_KW binds the arguments with initialize_locals on each call. Here
// the binding is worked out once, as initialize_locals would make it, and a
// hit copies the values to their parameters. It returns nil for a call that
// initialize_locals would bind otherwise than by the identity of the names
// (a keyword that is not one of the parameter names it compares by identity
// first, a positional-only parameter named as a keyword), for one that it
// would reject (a duplicate value, a missing argument), and for the shapes
// of makePythonCallGeneralCache.
func makePythonCallKwCache(fn *PyFunctionObject, nargs int, kwnames *TupleObject) *pythonCallGeneralCache {
	code := fn.funcCode
	positional := nargs - len(kwnames.ObItem)
	if positional < 0 || positional > code.coArgcount || code.coFlags&(CO_VARARGS|CO_VARKEYWORDS|CO_OPTIMIZED) != CO_OPTIMIZED ||
		code.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 || aotHasEntry(code) {
		return nil
	}
	if n := int(code.coNfreevars); n != 0 && (fn.funcClosure == nil || len(fn.funcClosure.ObItem) != n) {
		return nil
	}
	totalArgs := code.coArgcount + int(code.coKwonlyargcount)
	names := code.coLocalsplusnames.ObItem
	bound := make([]bool, totalArgs)
	for i := 0; i < positional; i++ {
		bound[i] = true
	}
	kwslots := make([]int32, len(kwnames.ObItem))
	for k, keyword := range kwnames.ObItem {
		slot := -1
		for j := int(code.coPosonlyargcount); j < totalArgs; j++ {
			if Is(names[j], keyword) {
				slot = j
				break
			}
		}
		if slot < 0 || bound[slot] {
			return nil
		}
		bound[slot] = true
		kwslots[k] = int32(slot)
	}
	defcount := 0
	if fn.funcDefaults != nil {
		defcount = len(fn.funcDefaults.ObItem)
	}
	for j := positional; j < code.coArgcount-defcount; j++ {
		if !bound[j] {
			return nil
		}
	}
	aux := &pythonCallGeneralCache{
		defaults: fn.funcDefaults,
		kwnames:  kwnames,
		kwslots:  kwslots,
	}
	if kd := fn.funcKwdefaults; kd != nil {
		aux.kwdefaults = kd
		aux.kwdefaultsVersion = kd.maVersion
	}
	if code.coKwonlyargcount != 0 {
		kd := fn.funcKwdefaults
		aux.kwentries = make([]*PyDictUnicodeEntry, code.coKwonlyargcount)
		for i := range aux.kwentries {
			j := code.coArgcount + i
			if bound[j] {
				aux.kwentries[i] = &boundKeywordOnly
				continue
			}
			if kd == nil || kd.maKeys.dkKind == DICT_KEYS_GENERAL {
				return nil
			}
			ix := _PyDictKeys_StringLookup(kd.maKeys, names[j])
			if ix < 0 {
				return nil
			}
			aux.kwentries[i] = &DK_UNICODE_ENTRIES(kd.maKeys)[ix]
		}
	}
	return aux
}

// pythonCallGeneralStateCurrent repeats the part of the guard that is not a
// property of the code: the caller checks that fn has the same code object,
// while __defaults__ and __kwdefaults__ can change or the defaults dict can be
// mutated. Value replacement in that dict needs no version check because
// each hit reads the value through the cached entry, as the global caches
// do. A hit takes the closure from fn, which may be another function of the
// same code: a nested function is made again by each call of the outer one.
func pythonCallGeneralStateCurrent(fn *PyFunctionObject, aux *pythonCallGeneralCache) bool {
	if fn.funcDefaults != aux.defaults || fn.funcKwdefaults != aux.kwdefaults {
		return false
	}
	if n := int(fn.funcCode.coNfreevars); n != 0 && (fn.funcClosure == nil || len(fn.funcClosure.ObItem) != n) {
		return false
	}
	return aux.kwdefaults == nil || aux.kwdefaults.maVersion == aux.kwdefaultsVersion
}

// generalCallGuard is the guard of a CALL_PY_GENERAL cache
// (cacheCallPyGeneral) or a CALL_KW_PY one (cacheCallPyKw) for a call of
// callable with nargs arguments, self and keyword values included, and the
// keyword names kwnames (nil for a CALL).
func generalCallGuard(c *inlineCache, callable Value, nargs int, kwnames *TupleObject) bool {
	if !Py_IS_TYPE(callable, &PyFunction_Type) {
		return false
	}
	fn := asFunction(callable)
	aux := (*pythonCallGeneralCache)(c.owner.pointer())
	return c.entry.is(unsafe.Pointer(fn.funcCode)) && nargs == int(c.index) && aux.kwnames == kwnames &&
		pythonCallGeneralStateCurrent(fn, aux)
}

// pushGeneralCall is the hit of a CALL_PY_GENERAL cache (cacheCallPyGeneral)
// or a CALL_KW_PY one (cacheCallPyKw) for the call at pc whose callee and
// arguments are callable and regs[args0:args0+nargs], the last len(kwnames)
// of them keyword values (kwnames is nil for a CALL). It pushes the callee's
// frame, binding the arguments, the defaults, the keyword-only defaults, the
// cells and the free variables, makes it the current frame and returns it.
// It returns nil, with nothing changed, when the guard fails or when the call
// needs the slow instruction: pending work, the events of a tool of
// sys.monitoring, the recursion limit, or a data or frame stack chunk that is
// full.
//
//go:noinline
func pushGeneralCall(ts *ThreadState, frame *_PyInterpreterFrame, c *inlineCache, pc int, regs []Value, callable Value, args0, nargs int, kwnames *TupleObject) *_PyInterpreterFrame {
	if !generalCallGuard(c, callable, nargs, kwnames) {
		return nil
	}
	fn := asFunction(callable)
	callcode := fn.funcCode
	aux := (*pythonCallGeneralCache)(c.owner.pointer())
	positional := nargs - len(aux.kwslots)
	if framestressBuild {
		frame.instrPtr = pc
	}
	framestressBeforeCall(ts)
	if ts.pyRecursionRemaining <= 0 || ts.entryBreaker() && !ts.mayEnter(callcode) {
		return nil
	}
	newFrame := pushCallFrame(ts, fn, frame)
	newFrame.monNext, newFrame.monPending = 0, 0
	localsplus := newFrame.localsplus
	firstUnbound := callcode.coArgcount + int(callcode.coKwonlyargcount)
	endUnbound := callcode.coNlocalsplus - int(callcode.coNfreevars)
	for i := firstUnbound; i < endUnbound; i++ {
		localsplus[i].O = nil
	}
	copy(localsplus[:positional], regs[args0:args0+positional])
	if positional < callcode.coArgcount && aux.defaults != nil {
		defaults := aux.defaults.ObItem
		firstDefault := callcode.coArgcount - len(defaults)
		for i := max(positional, firstDefault); i < callcode.coArgcount; i++ {
			localsplus[i] = defaults[i-firstDefault]
		}
	}
	for i, entry := range aux.kwentries {
		localsplus[callcode.coArgcount+i] = entry.meValue
	}
	for k, slot := range aux.kwslots {
		localsplus[slot] = regs[args0+positional+k]
	}
	if callcode.coNcellvars != 0 {
		for i, kind := range callcode.kinds() {
			if kind&CO_FAST_CELL != 0 {
				localsplus[i] = PyCell_New(localsplus[i])
			}
		}
	}
	if n := int(callcode.coNfreevars); n != 0 {
		offset := callcode.coNlocalsplus - n
		copy(localsplus[offset:offset+n], fn.funcClosure.ObItem)
	}
	framestressPoisonFrame(newFrame)
	frame.instrPtr = pc
	ts.currentFrame = newFrame
	ts.pyRecursionRemaining--
	return newFrame
}

// callKwSite is the adaptive part of the CALL_KW in at pc: the hit of its
// cache in the driver (CALL_KW_PY), which also makes the cells of a callee
// that has them, and the filling of the cache, which stays a CALL_KW
// instruction. A bound method is expanded first, as the generic
// instruction's _MAYBE_EXPAND_METHOD does. It returns the callee's frame,
// pushed and made current, or nil when the generic instruction is to run.
//
//go:noinline
func callKwSite(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject, pc int, in *bytecode.Instr, regs []Value) *_PyInterpreterFrame {
	base := int(in.B)
	callable := regs[base]
	nargs := int(in.C)
	kwnames := asTuple(regs[base+2+nargs])
	if Py_IS_TYPE(callable, &PyMethod_Type) && regs[base+1].IsNULL() {
		m := asMethod(callable)
		regs[base+1] = m.imSelf
		callable = m.imFunc
		regs[base] = callable
	}
	args0 := base + 2
	if !regs[base+1].IsNULL() {
		args0, nargs = base+1, nargs+1
	}
	c := cacheAt(code, pc)
	switch c.kind {
	case cacheCallPyKw, cacheCallPyKwCells:
		if generalCallGuard(c, callable, nargs, kwnames) {
			// A refused push (pending work, the recursion limit, a full
			// stack) is no guard failure: the generic call owns it.
			return pushGeneralCall(ts, frame, c, pc, regs, callable, args0, nargs, kwnames)
		}
		if c.backoff < 255 {
			c.backoff++
		}
		if c.backoff >= 3 {
			// As noteSimpleCallMiss, without rewriting the instruction.
			c.dropObjects()
			c.index = 0
			c.kind = cacheCallPySimpleMegamorphic
			return nil
		}
	case cacheCallPyKwVariadic:
		if kwVariadicGuard(c, callable, nargs, kwnames) {
			return pushKwVariadic(ts, frame, c, pc, callable, regs[args0:args0+nargs])
		}
		if c.backoff < 255 {
			c.backoff++
		}
		if c.backoff >= 3 {
			c.dropObjects()
			c.index = 0
			c.kind = cacheCallPySimpleMegamorphic
			return nil
		}
	case cacheEmpty:
	default:
		return nil
	}
	if Py_IS_TYPE(callable, &PyFunction_Type) {
		if fillKwVariadicCache(ts, code, pc, callable, nargs, kwnames) {
			return nil
		}
		fn := asFunction(callable)
		if aux := makePythonCallKwCache(fn, nargs, kwnames); aux != nil {
			fillKwCallCache(ts, code, pc, callable, fn, nargs, aux)
			return nil
		}
	}
	if c.kind == cacheEmpty {
		// As fillEmptyCallSite: a site that keeps calling what cannot be
		// cached is given up.
		if c.backoff < 255 {
			c.backoff++
		}
		if c.backoff >= 3 {
			c.kind = cacheCallPySimpleMegamorphic
		}
	}
	return nil
}

// The results of the slow paths of an adaptive call site, which the driver
// calls and which are functions of their own, so that their locals and
// calls stay out of the driver's frame.
const (
	callSiteGeneric = iota // the generic call is to run
	callSiteDone           // the call was made and its result stored: continue after it
	callSiteRetry          // the cache changed: run the instruction again
	callSiteFail           // the call raised: an exception is set
)

// callPySimpleMiss handles the guard failure, or the swept cache, of the
// OpCallPySimple or OpCallPyGeneral at pc, whose callable is in regs[base] and
// whose positional arguments, self included, are
// regs[args0:args0+positional]. It counts the miss and fills the cache for what
// the site calls now. It reports whether it did, which makes the driver run
// the instruction again.
//
//go:noinline
func callPySimpleMiss(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject, pc int, regs []Value, callable Value, args0, positional int) bool {
	c := cacheAt(code, pc)
	switch c.kind {
	case cacheEmpty:
	case cacheCallPySimple, cacheCallPyGeneral, cacheCallPyGeneralCells:
		noteSimpleCallMiss(code, pc)
		if c.kind == cacheCallPySimpleMegamorphic {
			return false
		}
	default:
		// The site was given up, and has OpCallPySimple for the exact
		// functions among those that it calls.
		return false
	}
	if Py_IS_TYPE(callable, &PyFunction_Type) {
		current := asFunction(callable)
		if simplePythonCallCandidate(current, positional) {
			fillSimpleCallCache(ts, code, pc, callable, current, positional)
			return true
		}
		if aux := makePythonCallGeneralCache(current, positional); aux != nil {
			fillGeneralCallCache(ts, code, pc, callable, current, positional, aux)
			return true
		}
	}
	// The site now calls a C function or method, or a generator function.
	return fillNativeCallCache(ts, frame, code, pc, regs, callable, regs[args0:args0+positional])
}

// fillEmptyCallSite handles the first calls of a CALL whose cache is empty:
// it fills the cache for len, a Python function or a C function or method,
// or counts the call toward giving the site up (args are the positional
// arguments, self included).
//
//go:noinline
func fillEmptyCallSite(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject, pc int, regs []Value, callable Value, args []Value, positional int) {
	c := cacheAt(code, pc)
	filled := false
	if builtinLenCallable(callable) && positional == 1 {
		fillLenCallCache(ts, code, pc, callable, positional)
		filled = true
	} else if Py_IS_TYPE(callable, &PyFunction_Type) {
		fn := asFunction(callable)
		if simplePythonCallCandidate(fn, positional) || aotPlainCall(fn.funcCode, positional) {
			fillSimpleCallCache(ts, code, pc, callable, fn, positional)
			filled = true
		} else if aux := makePythonCallGeneralCache(fn, positional); aux != nil {
			fillGeneralCallCache(ts, code, pc, callable, fn, positional, aux)
			filled = true
		} else {
			filled = fillNativeCallCache(ts, frame, code, pc, regs, callable, args)
		}
	} else if fillNativeCallCache(ts, frame, code, pc, regs, callable, args) {
		filled = true
	}
	if !filled {
		if c.backoff < 255 {
			c.backoff++
		}
		if c.backoff >= 3 {
			c.kind = cacheCallPySimpleMegamorphic
		}
	}
}
