package vm

import (
	"weak"

	"github.com/i2y/orochi/internal/bytecode"
)

// Adaptive calls of C functions and methods (OpCallNative). They translate
// CPython's CALL_BUILTIN_O, CALL_BUILTIN_FAST, CALL_BUILTIN_FAST_WITH_KEYWORDS,
// CALL_METHOD_DESCRIPTOR_O, _NOARGS, _FAST, _FAST_WITH_KEYWORDS, CALL_TYPE_1,
// CALL_STR_1, CALL_TUPLE_1, CALL_BUILTIN_CLASS, CALL_ISINSTANCE and CALL_LIST_APPEND (Python/
// bytecodes.c) with the guards those instructions have, so that a rebound
// name or an object of another type fails the guard and the instruction goes
// back to the generic call:
//
//   - type, str and tuple are guarded by the identity of the callable and one
//     positional argument; isinstance and list.append by the identity of the
//     function or descriptor the cache holds, and list.append by an exact list;
//   - the builtin function kinds by an exact builtin function object whose
//     flags are the kind's;
//   - the method descriptor kinds by an exact method descriptor with the
//     kind's flags, applied to an object of exactly the descriptor's type
//     (a subclass instance takes the generic call, as CPython's guard does);
//   - the class kind by a class of the metaclass type that has a vectorcall,
//     and the kind of T.__new__ by a builtin function that is tp_new_wrapper.
//
// Only calls without keyword arguments are specialized, as in CPython.

// The results of callNativeFast.
const (
	nativeCallHit     = iota // the call was made and its result stored (or, for a dry run, would be)
	nativeCallMiss           // the guard failed: nothing happened
	nativeCallFail           // the call raised: an exception is set
	nativeCallAwaited        // orochi: as nativeCallHit, and the GET_AWAITABLE that follows is done too (callGenerator)
	nativeCallRefused        // orochi: CALL_PY_AOT's guard held, its entry guards did not: the interpreter makes the call
	nativeCallEntered        // orochi: the frame of the callee is pushed (callInit, callVariadic, callHandle)
	nativeCallInside         // orochi: as nativeCallEntered, and the frame is behind its instrPtr, or raised there (callHandle)
)

// nativeCallArgs returns the register of the first argument of the
// OpCallNative in, and the number of arguments with the self of a method form.
func nativeCallArgs(regs []Value, in *bytecode.Instr) (args0, total int32) {
	args0, total = in.B+2, in.C
	if !regLoad(regs, in.B+1).IsNULL() {
		args0, total = in.B+1, in.C+1
	}
	return
}

// callNativeFast runs the guard of the cached kind of the OpCallNative at pc
// and, when exec is set and the guard holds, the call itself. args0 and total
// are what nativeCallArgs returns for the instruction. It is a function of
// its own, not part of evalFast, so that the register allocation of evalFast
// stays that of its other instructions; the kinds that run most (the builtin
// functions and method descriptors of METH_O, METH_NOARGS and METH_FASTCALL)
// are callNativeRun's.
//
//go:noinline
func callNativeFast(ts *ThreadState, frame *_PyInterpreterFrame, in *bytecode.Instr, c *inlineCache, pc int, regs []Value, args0, total int32, exec bool) int {
	callable := regLoad(regs, in.B)
	var res Value
	switch c.kind {
	case cacheCallNativeListAppend:
		// CALL_LIST_APPEND: the cached descriptor, called on an exact list.
		if total != 2 || !c.value.is(callable) || !Py_IS_TYPE(regLoad(regs, args0), &PyList_Type) {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		list := asList(regLoad(regs, args0))
		item := regLoad(regs, args0+1)
		n := len(list.ObItem)
		if list.allocated > n {
			list.ObItem = list.ObItem[:n+1]
			list.ObItem[n] = item
		} else if _PyList_AppendTakeRefListResize(ts, list, item) < 0 {
			frame.instrPtr = pc
			return nativeCallFail
		}
		regStore(regs, in.A, Py_None)
		return nativeCallHit

	case cacheCallNativeType1:
		// CALL_TYPE_1
		if total != 1 || !Is(callable, typeValue(&PyType_Type)) {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		regStore(regs, in.A, typeValue(Py_TYPE(regLoad(regs, args0))))
		return nativeCallHit

	case cacheCallNativeIsinstance:
		// CALL_ISINSTANCE
		if total != 2 || !c.value.is(callable) {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		r := PyObject_IsInstance(ts, regLoad(regs, args0), regLoad(regs, args0+1))
		if r < 0 {
			return nativeCallFail
		}
		regStore(regs, in.A, PyBool_FromLong(r != 0))
		return nativeCallHit

	case cacheCallNativeStr1:
		// CALL_STR_1
		if total != 1 || !Is(callable, typeValue(&PyUnicode_Type)) {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		if arg := regLoad(regs, args0); PyLong_CheckExact(arg) {
			// What PyObject_Str ends in for an exact int, without the
			// recursion count and the slot dispatch around it; the
			// unspecialized CALL has the same shortcut.
			res = long_to_decimal_string(ts, arg)
		} else {
			res = PyObject_Str(ts, arg)
		}
		if res.IsNULL() {
			return nativeCallFail
		}

	case cacheCallNativeTuple1:
		// CALL_TUPLE_1
		if total != 1 || !Is(callable, typeValue(&PyTuple_Type)) {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = PySequence_Tuple(ts, regLoad(regs, args0))
		if res.IsNULL() {
			return nativeCallFail
		}

	case cacheCallNativeBuiltinO, cacheCallNativeBuiltinFast, cacheCallNativeMethodO, cacheCallNativeMethodNoargs, cacheCallNativeMethodFast, cacheCallPyGen, cacheCallPyVariadic:
		if !exec {
			return callNativeGuard(ts, c.kind, in, regs, args0, total)
		}
		r, _ := callNativeRun(ts, frame, pc, in, c)
		return r

	case cacheCallNativeBuiltinFastKw:
		// CALL_BUILTIN_FAST_WITH_KEYWORDS
		if !Py_IS_TYPE(callable, &PyCFunction_Type) {
			return nativeCallMiss
		}
		cf := cast[PyCFunctionObject](callable.O)
		ml := cf.mMl
		if ml.MlFlags != METH_FASTCALL|METH_KEYWORDS {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = ml.MlMeth.(methFastcallKw)(ts, cf.mSelf, regs[args0:args0+total:args0+total], nil)

	case cacheCallNativeBuiltinNoargs:
		if total != 0 || !Py_IS_TYPE(callable, &PyCFunction_Type) {
			return nativeCallMiss
		}
		cf := cast[PyCFunctionObject](callable.O)
		ml := cf.mMl
		if ml.MlFlags != METH_NOARGS {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = ml.MlMeth.(methNoargs)(ts, cf.mSelf)

	case cacheCallNativeMethodFastKw:
		// CALL_METHOD_DESCRIPTOR_FAST_WITH_KEYWORDS: total counts the
		// descriptor's self.
		if total == 0 || !Py_IS_TYPE(callable, &PyMethodDescr_Type) {
			return nativeCallMiss
		}
		md := cast[PyMethodDescrObject](callable.O)
		self := regLoad(regs, args0)
		if Py_TYPE(self) != md.dType {
			return nativeCallMiss
		}
		ml := md.dMethod
		if ml.MlFlags != METH_FASTCALL|METH_KEYWORDS {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = ml.MlMeth.(methFastcallKw)(ts, self, regs[args0+1:args0+total:args0+total], nil)

	case cacheCallNativeClass:
		// CALL_BUILTIN_CLASS
		if !Py_IS_TYPE(callable, &PyType_Type) || asType(callable).TpVectorcall == nil {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		args := regs[args0 : args0+total : args0+total]
		if asType(callable) == &PyRange_Type && loopTakes(cast[PyCodeObject](frame.fExecutable), pc, in.A) {
			res = loopRange(args)
		}
		if res.IsNULL() {
			res = asType(callable).TpVectorcall(ts, callable, args, nil)
		}

	case cacheCallNativeNew:
		if !isNewWrapper(callable) || ts.cRecursionRemaining <= 0 {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = callNewWrapper(ts, cast[PyCFunctionObject](callable.O).mSelf, regs[args0:args0+total:args0+total])

	case cacheCallNativeOther:
		if total == 0 && slotIs(&Py_TYPE(callable).TpCall, weakref_vectorcall) {
			if exec {
				obj := _PyWeakref_GET_REF(callable)
				if obj.IsNULL() {
					obj = Py_None
				}
				regStore(regs, in.A, obj)
			}
			return nativeCallHit
		}
		if exec && Py_IS_TYPE(callable, &_PyMethodWrapper_Type) {
			// Its TpCall without the checks of the result, which follow here.
			frame.instrPtr = pc
			framestressBeforeCall(ts)
			wp := cast[wrapperobject](callable.O)
			res = wrapperArgsCall(ts, wp.descr, wp.self, regs[args0:args0+total:args0+total])
			break
		}
		if !nativeOtherCallable(callable) {
			return nativeCallMiss
		}
		if !exec {
			return nativeCallHit
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = Py_TYPE(callable).TpCall(ts, callable, regs[args0:args0+total:args0+total], nil)

	case cacheCallPyAOT:
		// orochi: CALL_PY_AOT, a call of compiled code (aot.go). Its result
		// is a Python function's: it has neither the checks nor the
		// _CHECK_PERIODIC below.
		return aotCallSite(ts, frame, in, c, pc, regs, args0, total, exec)

	default:
		return nativeCallMiss
	}

	// The result of a C function: the checks of _Py_CheckFunctionResult, and
	// the _CHECK_PERIODIC that ends these CALL instructions.
	if res.IsNULL() || !ts.currentException.IsNULL() {
		res = _Py_CheckFunctionResult(ts, callable, res, "")
		if res.IsNULL() {
			return nativeCallFail
		}
	}
	if pendingBreaker(ts) {
		if storeAfterNative(ts, regs, in.A, res) != 0 {
			return nativeCallFail
		}
		return nativeCallHit
	}
	regStore(regs, in.A, res)
	return nativeCallHit
}

// callNativeRun runs the OpCallNative in at pc, whose cache c is of one of
// the kinds that run most often: the builtin functions and the method
// descriptors of METH_O, METH_NOARGS and METH_FASTCALL (the other kinds go
// to callNativeFast). It is the call that evalFast makes, and what it costs
// is paid by each call of a C function, which is why it is not the larger
// callNativeFast.
//
// It has few parameters, takes the registers from the frame and returns ts,
// because the width of a call decides the register allocation of its caller
// (see the call in evalFast). The dry run of fillNativeCallCache does not come
// here: callNativeGuard has the guards.
//
//go:noinline
func callNativeRun(ts *ThreadState, frame *_PyInterpreterFrame, pc int, in *bytecode.Instr, c *inlineCache) (int, *ThreadState) {
	regs := frame.localsplus
	if in.Op == bytecode.OpEnterSpecial {
		// First, for B of a jump is not a register.
		return enterSpecialOf(ts, frame, in, pc, regs), ts
	}
	callable := regLoad(regs, in.B)
	var res Value
	switch c.kind {
	case cacheCallNativeBuiltinO:
		// CALL_BUILTIN_O
		args0, total := nativeCallArgs(regs, in)
		if total != 1 || !Py_IS_TYPE(callable, &PyCFunction_Type) {
			return nativeCallMiss, ts
		}
		cf := cast[PyCFunctionObject](callable.O)
		ml := cf.mMl
		if ml.MlFlags != METH_O || ts.cRecursionRemaining <= 0 {
			return nativeCallMiss, ts
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = ml.MlMeth.(methO)(ts, cf.mSelf, regLoad(regs, args0))
	case cacheCallNativeBuiltinFast:
		// CALL_BUILTIN_FAST
		args0, total := nativeCallArgs(regs, in)
		if !Py_IS_TYPE(callable, &PyCFunction_Type) {
			return nativeCallMiss, ts
		}
		cf := cast[PyCFunctionObject](callable.O)
		ml := cf.mMl
		if ml.MlFlags != METH_FASTCALL {
			return nativeCallMiss, ts
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = ml.MlMeth.(methFastcall)(ts, cf.mSelf, regs[args0:args0+total:args0+total])
	case cacheCallNativeMethodO:
		// CALL_METHOD_DESCRIPTOR_O: total counts the descriptor's self.
		args0, total := nativeCallArgs(regs, in)
		if total != 2 || !Py_IS_TYPE(callable, &PyMethodDescr_Type) {
			return nativeCallMiss, ts
		}
		md := cast[PyMethodDescrObject](callable.O)
		self := regLoad(regs, args0)
		ml := md.dMethod
		if Py_TYPE(self) != md.dType || ml.MlFlags != METH_O || ts.cRecursionRemaining <= 0 {
			return nativeCallMiss, ts
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = ml.MlMeth.(methO)(ts, self, regLoad(regs, args0+1))
	case cacheCallNativeMethodNoargs:
		// CALL_METHOD_DESCRIPTOR_NOARGS
		args0, total := nativeCallArgs(regs, in)
		if total != 1 || !Py_IS_TYPE(callable, &PyMethodDescr_Type) {
			return nativeCallMiss, ts
		}
		md := cast[PyMethodDescrObject](callable.O)
		self := regLoad(regs, args0)
		ml := md.dMethod
		if Py_TYPE(self) != md.dType || ml.MlFlags != METH_NOARGS || ts.cRecursionRemaining <= 0 {
			return nativeCallMiss, ts
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = ml.MlMeth.(methNoargs)(ts, self)
	case cacheCallNativeMethodFast:
		// CALL_METHOD_DESCRIPTOR_FAST
		args0, total := nativeCallArgs(regs, in)
		if total == 0 || !Py_IS_TYPE(callable, &PyMethodDescr_Type) {
			return nativeCallMiss, ts
		}
		md := cast[PyMethodDescrObject](callable.O)
		self := regLoad(regs, args0)
		ml := md.dMethod
		if Py_TYPE(self) != md.dType || ml.MlFlags != METH_FASTCALL {
			return nativeCallMiss, ts
		}
		frame.instrPtr = pc
		framestressBeforeCall(ts)
		res = ml.MlMeth.(methFastcall)(ts, self, regs[args0+1:args0+total:args0+total])
	case cacheCallPyGen:
		args0, total := nativeCallArgs(regs, in)
		if !generatorCallee(callable) {
			return nativeCallMiss, ts
		}
		return callGenerator(ts, frame, in, pc, regs, args0, total), ts
	default:
		if in.Op == bytecode.OpLoadAttrProperty {
			return enterProperty(ts, frame, in, c, pc, regs), ts
		}
		args0, total := nativeCallArgs(regs, in)
		if c.kind == cacheCallInit {
			// Not a case of its own, which would cost those above.
			return callInit(ts, frame, in, pc, regs, args0, total), ts
		}
		if c.kind == cacheCallPyVariadic {
			return callVariadic(ts, frame, in.B, pc, regs, args0, total), ts
		}
		if c.kind == cacheCallHandle {
			return callHandle(ts, frame, in, pc, regs, args0, total), ts
		}
		return callNativeFast(ts, frame, in, c, pc, regs, args0, total, true), ts
	}
	// The result of a C function, as at the end of callNativeFast (a call
	// of a helper for this costs each call a few percent).
	if res.IsNULL() || !ts.currentException.IsNULL() {
		res = _Py_CheckFunctionResult(ts, callable, res, "")
		if res.IsNULL() {
			return nativeCallFail, ts
		}
	}
	if pendingBreaker(ts) {
		if storeAfterNative(ts, regs, in.A, res) != 0 {
			return nativeCallFail, ts
		}
		return nativeCallHit, ts
	}
	regStore(regs, in.A, res)
	return nativeCallHit, ts
}

// callNativeGuard is the guard of the kinds of callNativeRun without the
// call, for the dry run of fillNativeCallCache. It must agree with the guards
// at the head of each case of callNativeRun.
func callNativeGuard(ts *ThreadState, kind uint8, in *bytecode.Instr, regs []Value, args0, total int32) int {
	callable := regLoad(regs, in.B)
	switch kind {
	case cacheCallPyGen:
		if generatorCallee(callable) {
			return nativeCallHit
		}
	case cacheCallPyVariadic:
		if variadicCallee(callable) {
			return nativeCallHit
		}
	case cacheCallNativeBuiltinO:
		if total == 1 && Py_IS_TYPE(callable, &PyCFunction_Type) &&
			cast[PyCFunctionObject](callable.O).mMl.MlFlags == METH_O && ts.cRecursionRemaining > 0 {
			return nativeCallHit
		}
	case cacheCallNativeBuiltinFast:
		if Py_IS_TYPE(callable, &PyCFunction_Type) && cast[PyCFunctionObject](callable.O).mMl.MlFlags == METH_FASTCALL {
			return nativeCallHit
		}
	case cacheCallNativeMethodO:
		if total == 2 && Py_IS_TYPE(callable, &PyMethodDescr_Type) {
			md := cast[PyMethodDescrObject](callable.O)
			if Py_TYPE(regLoad(regs, args0)) == md.dType && md.dMethod.MlFlags == METH_O && ts.cRecursionRemaining > 0 {
				return nativeCallHit
			}
		}
	case cacheCallNativeMethodNoargs:
		if total == 1 && Py_IS_TYPE(callable, &PyMethodDescr_Type) {
			md := cast[PyMethodDescrObject](callable.O)
			if Py_TYPE(regLoad(regs, args0)) == md.dType && md.dMethod.MlFlags == METH_NOARGS && ts.cRecursionRemaining > 0 {
				return nativeCallHit
			}
		}
	case cacheCallNativeMethodFast:
		if total != 0 && Py_IS_TYPE(callable, &PyMethodDescr_Type) {
			md := cast[PyMethodDescrObject](callable.O)
			if Py_TYPE(regLoad(regs, args0)) == md.dType && md.dMethod.MlFlags == METH_FASTCALL {
				return nativeCallHit
			}
		}
	}
	return nativeCallMiss
}

// classifyNativeCall returns the kind of OpCallNative cache that suits a
// call of callable with the total positional arguments (self included) that
// args0 starts at, or cacheEmpty when no kind does. It repeats the choice of
// CPython's specialize_c_call, specialize_method_descriptor and
// specialize_class_call.
func classifyNativeCall(callable Value, args []Value) uint8 {
	total := len(args)
	switch Py_TYPE(callable) {
	case &PyFunction_Type:
		if generatorCallee(callable) {
			return cacheCallPyGen
		}
		if variadicCallee(callable) {
			return cacheCallPyVariadic
		}
	case &PyCFunction_Type:
		cf := cast[PyCFunctionObject](callable.O)
		switch cf.mMl.MlFlags {
		case METH_O:
			if total == 1 {
				return cacheCallNativeBuiltinO
			}
		case METH_FASTCALL:
			if total == 2 && builtinIsinstanceCallable(callable) {
				return cacheCallNativeIsinstance
			}
			return cacheCallNativeBuiltinFast
		case METH_FASTCALL | METH_KEYWORDS:
			return cacheCallNativeBuiltinFastKw
		case METH_NOARGS:
			if total == 0 {
				return cacheCallNativeBuiltinNoargs
			}
		}
		if isNewWrapper(callable) {
			return cacheCallNativeNew
		}
	case &PyMethodDescr_Type:
		if total == 0 {
			return cacheEmpty
		}
		md := cast[PyMethodDescrObject](callable.O)
		if Py_TYPE(args[0]) != md.dType {
			return cacheEmpty
		}
		switch md.dMethod.MlFlags {
		case METH_O:
			if total == 2 {
				if md.dType == &PyList_Type {
					if m, ok := md.dMethod.MlMeth.(methO); ok && isFunc(m, list_append) {
						return cacheCallNativeListAppend
					}
				}
				return cacheCallNativeMethodO
			}
		case METH_NOARGS:
			if total == 1 {
				return cacheCallNativeMethodNoargs
			}
		case METH_FASTCALL:
			return cacheCallNativeMethodFast
		case METH_FASTCALL | METH_KEYWORDS:
			return cacheCallNativeMethodFastKw
		}
	case &PyType_Type:
		if total == 1 {
			switch callable.O {
			case &PyType_Type.Object:
				return cacheCallNativeType1
			case &PyUnicode_Type.Object:
				return cacheCallNativeStr1
			case &PyTuple_Type.Object:
				return cacheCallNativeTuple1
			}
		}
		if asType(callable).TpVectorcall != nil {
			return cacheCallNativeClass
		}
	}
	if nativeOtherCallable(callable) {
		return cacheCallNativeOther
	}
	return cacheEmpty
}

// nativeOtherCallable reports whether callable is of a builtin type that has no
// instruction of its own in CPython, and its call can be made where those of C
// functions are: the functions and methods that take a tuple or their class
// (re.Pattern.match), slot wrappers, weak references and the callables of
// operator and functools.
func nativeOtherCallable(callable Value) bool {
	switch Py_TYPE(callable) {
	case &PyMethodDescr_Type:
		return cast[PyMethodDescrObject](callable.O).dMethod.MlFlags&(METH_METHOD|METH_VARARGS) != 0
	case &PyCFunction_Type:
		return cast[PyCFunctionObject](callable.O).mMl.MlFlags&(METH_METHOD|METH_VARARGS) != 0
	case &_PyMethodWrapper_Type, &PyWrapperDescr_Type, &itemgetter_type, &attrgetter_type, &methodcaller_type, &partial_type, &lru_cache_type:
		return true
	}
	// Weak references, those of weakref.WeakValueDictionary too, which are of
	// a subclass.
	return slotIs(&Py_TYPE(callable).TpCall, weakref_vectorcall)
}

// builtinIsinstanceCallable reports whether callable is the builtin
// isinstance function.
func builtinIsinstanceCallable(callable Value) bool {
	if !Py_IS_TYPE(callable, &PyCFunction_Type) {
		return false
	}
	cf := cast[PyCFunctionObject](callable.O)
	meth, ok := cf.mMl.MlMeth.(methFastcall)
	return ok && isFunc(meth, builtin_isinstance)
}

// fillNativeCallCache makes the OpCallNative cache of the call at pc for
// args, the call's positional arguments with self first, and rewrites the
// instruction. It reports whether it did: the filled guard must hold for
// this very call, which a dry run of callNativeFast proves.
func fillNativeCallCache(ts *ThreadState, frame *_PyInterpreterFrame, ownerCode *PyCodeObject, pc int, regs []Value, callable Value, args []Value) bool {
	kind := classifyNativeCall(callable, args)
	if kind == cacheEmpty {
		// The guard of callInit, which needs no dry run then.
		if fn := initOfCallable(ts, callable); fn == nil || int(fn.funcCode.coExactArgs) != len(args)+1 {
			return false
		}
		kind = cacheCallInit
	}
	c := cacheAt(ownerCode, pc)
	c.dropObjects()
	c.shapeOrBuiltins = nil
	c.version = 0
	c.auxVersion = 0
	c.index = 0
	c.kind = kind
	c.backoffShift = 0
	identity := kind == cacheCallNativeListAppend || kind == cacheCallNativeIsinstance
	if identity {
		c.publishStrong(nil, nil, callable)
	}
	old := ownerCode.code[pc].Op
	ownerCode.code[pc].Op = bytecode.OpCallNative
	args0, total := nativeCallArgs(regs, &ownerCode.code[pc])
	if kind != cacheCallInit && callNativeFast(ts, frame, &ownerCode.code[pc], c, pc, regs, args0, total, false) != nativeCallHit {
		ownerCode.code[pc].Op = old
		c.dropObjects()
		c.kind = cacheEmpty
		return false
	}
	if identity {
		// The cached callable is a strong reference that the frame sweep
		// drops with the other call caches.
		if interp := ts.interp; interp != nil {
			key := pythonCallSimpleCacheKey{code: weak.Make(ownerCode), pc: int32(pc)}
			if interp.simpleCallCaches == nil {
				interp.simpleCallCaches = make(map[pythonCallSimpleCacheKey]struct{})
			}
			interp.simpleCallCaches[key] = struct{}{}
		}
	}
	return true
}

// driveNativeCall runs the OpCallNative at pc for the driver: the guard and
// the call of its cached kind, and on a guard failure, or a cache the frame
// sweep dropped, the filling of the cache for what the site calls now. The
// calls of C functions are made here, not in evalFast. It returns one of the
// callSite results.
//
//go:noinline
func driveNativeCall(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject, in *bytecode.Instr, pc int, regs []Value) int {
	base := int(in.B)
	callable := regs[base]
	c := cacheOf(code, in)
	args0 := base + 2
	positional := int(in.C)
	if !regs[base+1].IsNULL() {
		args0 = base + 1
		positional++
	}
	// A sweep can drop the cache and leave the specialized instruction
	// behind; refilling it is no miss. A guard that fails is, and so is a
	// refill that finds no kind.
	expired := c.kind == cacheEmpty
	if (expired || c.kind == cacheCallPyVariadic) && args0 == base+2 && variadicMethod(callable) {
		// callVariadic takes the method object apart, and so does the driver.
		c.kind = cacheCallPyVariadic
		return callSiteGeneric
	}
	if !expired {
		r := nativeCallMiss
		if c.kind == cacheCallPyVariadic {
			// evalFast makes the calls that need nothing of the driver.
			if variadicCallee(callable) {
				return callSiteGeneric
			}
		} else if c.kind == cacheCallHandle {
			// The driver makes the call of any Python function.
			if Py_IS_TYPE(callable, &PyFunction_Type) && int(asFunction(callable).funcCode.coExactArgs) == positional {
				return callSiteGeneric
			}
		} else if c.kind != cacheCallInit {
			r = callNativeFast(ts, frame, in, c, pc, regs, int32(args0), int32(positional), true)
		} else if initOfCallable(ts, callable) != nil {
			// The driver's own call of a class, for every __init__.
			return callSiteGeneric
		}
		switch r {
		case nativeCallHit, nativeCallAwaited:
			return callSiteDone
		case nativeCallFail:
			return callSiteFail
		case nativeCallRefused:
			// orochi: the interpreter makes a call that compiled code
			// does not take (aot.go), and the cache stays.
			return callSiteGeneric
		}
		noteSimpleCallMiss(code, pc)
	}
	if c.kind == cacheCallPySimpleMegamorphic {
		return callSiteGeneric
	}
	if fillNativeCallCache(ts, frame, code, pc, regs, callable, regs[args0:args0+positional]) {
		return callSiteRetry
	}
	if Py_IS_TYPE(callable, &PyFunction_Type) {
		current := asFunction(callable)
		if simplePythonCallCandidate(current, positional) {
			fillSimpleCallCache(ts, code, pc, callable, current, positional)
			return callSiteRetry
		}
		if aux := makePythonCallGeneralCache(current, positional); aux != nil {
			fillGeneralCallCache(ts, code, pc, callable, current, positional, aux)
			return callSiteRetry
		}
	}
	if expired {
		noteSimpleCallMiss(code, pc)
	}
	return callSiteGeneric
}
