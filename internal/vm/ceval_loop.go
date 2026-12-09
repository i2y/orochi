// Translates the interpreter loop of Python/ceval.c and the instructions
// of Python/bytecodes.c of CPython 3.14.6 to orochi's register bytecode
// (internal/bytecode). Each case names the CPython instruction it stands
// for; its behavior and error messages are that instruction's.
//
// orochi: no specialization, inline caches, instrumentation (sys.monitoring,
// sys.settrace) or tier 2 yet.

package vm

import (
	"github.com/i2y/orochi/internal/bytecode"
)

// The error messages of Python/ceval_macros.h.
const (
	NAME_ERROR_MSG         = "name '%.200s' is not defined"
	UNBOUNDLOCAL_ERROR_MSG = "cannot access local variable '%s' where it is not associated with a value"
	UNBOUNDFREE_ERROR_MSG  = "cannot access free variable '%s' where it is not associated with a value in enclosing scope"
)

// _Py_EnterRecursivePy counts a Python frame, raising RecursionError when
// there are too many.
func _Py_EnterRecursivePy(ts *ThreadState) bool {
	ts.pyRecursionRemaining--
	return ts.pyRecursionRemaining < 0 && _Py_CheckRecursiveCallPy(ts) != 0
}

// _Py_LeaveRecursiveCallPy ends a frame that _Py_EnterRecursivePy counted.
func _Py_LeaveRecursiveCallPy(ts *ThreadState) { ts.pyRecursionRemaining++ }

// binaryOps are the binary operations of OpAdd to OpInplaceMatrixMultiply,
// in order (CPython's _PyEval_BinaryOps).
var binaryOps = [...]func(ts *ThreadState, v, w Value) Value{
	PyNumber_Add,
	PyNumber_Subtract,
	PyNumber_Multiply,
	PyNumber_TrueDivide,
	PyNumber_FloorDivide,
	PyNumber_Remainder,
	func(ts *ThreadState, v, w Value) Value { return PyNumber_Power(ts, v, w, Py_None) },
	PyNumber_Lshift,
	PyNumber_Rshift,
	PyNumber_And,
	PyNumber_Or,
	PyNumber_Xor,
	PyNumber_MatrixMultiply,
	PyNumber_InPlaceAdd,
	PyNumber_InPlaceSubtract,
	PyNumber_InPlaceMultiply,
	PyNumber_InPlaceTrueDivide,
	PyNumber_InPlaceFloorDivide,
	PyNumber_InPlaceRemainder,
	func(ts *ThreadState, v, w Value) Value { return PyNumber_InPlacePower(ts, v, w, Py_None) },
	PyNumber_InPlaceLshift,
	PyNumber_InPlaceRshift,
	PyNumber_InPlaceAnd,
	PyNumber_InPlaceOr,
	PyNumber_InPlaceXor,
	PyNumber_InPlaceMatrixMultiply,
}

// conversionFuncs are the conversions of OpConvertValue (CPython's
// _PyEval_ConversionFuncs).
var conversionFuncs = [4]func(ts *ThreadState, v Value) Value{
	nil, PyObject_Str, PyObject_Repr, PyObject_ASCII,
}

// _PyEval_EvalFrame runs frame, which the caller pushed, until it returns
// or raises.
func _PyEval_EvalFrame(ts *ThreadState, frame *_PyInterpreterFrame, throwflag bool) Value {
	return _PyEval_EvalFrameDefault(ts, frame, throwflag)
}

// The ways the loop goes on after an instruction fails: CPython's labels.
const (
	loopError      = iota // error: add a traceback entry, then unwind
	loopUnwind            // exception_unwind: find a handler
	loopExitUnwind        // exit_unwind: leave the frame with the exception
)

// _PyEval_EvalFrameDefault is the interpreter loop. It runs frame, and the
// Python frames it calls, until frame returns, yields or raises.
func _PyEval_EvalFrameDefault(ts *ThreadState, frame *_PyInterpreterFrame, throwflag bool) Value {
	if _Py_EnterRecursiveCallTstate(ts, "") != 0 {
		_PyEval_FrameClearAndPop(ts, frame)
		return NULL
	}
	// Push frame
	frame.isEntry = true
	frame.previous = ts.currentFrame
	ts.currentFrame = frame

	var (
		code   *PyCodeObject
		instrs []bytecode.Instr
		regs   []Value
		pc     int
		mode   = -1 // the label to go to before running, as below
	)

	if throwflag {
		// support for generator.throw()
		if _Py_EnterRecursivePy(ts) {
			_Py_LeaveRecursiveCallPy(ts)
			dying := frame
			ts.currentFrame = dying.previous
			_PyEval_FrameClearAndPop(ts, dying)
			_Py_LeaveRecursiveCallTstate(ts)
			return NULL
		}
		code, instrs, regs, pc = loadFrame(frame)
		mode = loopError
	} else {
		// start_frame:
		code, instrs, regs, pc = loadFrame(frame)
		if _Py_EnterRecursivePy(ts) {
			mode = loopExitUnwind
		} else if at, ok := resumeChecksPeriodic(instrs, pc); ok && ts.evalBreaker() {
			// RESUME: _CHECK_PERIODIC_IF_NOT_YIELD_FROM
			frame.instrPtr = at
			if _Py_HandlePending(ts) != 0 {
				pc = at
				mode = loopError
			}
		}
	}

	for {
		if mode >= 0 {
			goto handle
		}
		for {
			in := &instrs[pc]
			frame.instrPtr = pc
			switch in.Op {
			case bytecode.OpNop:

			case bytecode.OpMove:
				regs[in.A] = regs[in.B]

			case bytecode.OpLoadConst:
				regs[in.A] = code.coConsts.ObItem[in.B]

			case bytecode.OpLoadInt:
				regs[in.A] = MakeInt(int64(in.B))

			case bytecode.OpLoadNone:
				regs[in.A] = Py_None

			case bytecode.OpLoadNull:
				regs[in.A] = NULL

			case bytecode.OpLoadCommonConstant: // LOAD_COMMON_CONSTANT
				regs[in.A] = ts.interp.commonConsts[in.B]

			case bytecode.OpCheckFast: // LOAD_FAST_CHECK
				if regs[in.A].IsNULL() {
					_PyEval_FormatExcCheckArg(ts, PyExc_UnboundLocalError, UNBOUNDLOCAL_ERROR_MSG,
						code.coLocalsplusnames.ObItem[in.A])
					goto fail
				}

			case bytecode.OpDeleteFast: // DELETE_FAST
				if regs[in.A].IsNULL() {
					_PyEval_FormatExcCheckArg(ts, PyExc_UnboundLocalError, UNBOUNDLOCAL_ERROR_MSG,
						code.coLocalsplusnames.ObItem[in.A])
					goto fail
				}
				regs[in.A] = NULL

			case bytecode.OpLoadDeref: // LOAD_DEREF
				value := PyCell_GetRef(asCell(regs[in.B]))
				if value.IsNULL() {
					_PyEval_FormatExcUnbound(ts, code, int(in.B))
					goto fail
				}
				regs[in.A] = value

			case bytecode.OpStoreDeref: // STORE_DEREF
				PyCell_SET(asCell(regs[in.B]), regs[in.A])

			case bytecode.OpDeleteDeref: // DELETE_DEREF
				cell := asCell(regs[in.A])
				if PyCell_GET(cell).IsNULL() {
					_PyEval_FormatExcUnbound(ts, code, int(in.A))
					goto fail
				}
				PyCell_SET(cell, NULL)

			case bytecode.OpLoadFromDictOrDeref: // LOAD_FROM_DICT_OR_DEREF
				name := code.coLocalsplusnames.ObItem[in.C]
				var value Value
				if PyMapping_GetOptionalItem(ts, regs[in.B], name, &value) < 0 {
					goto fail
				}
				if value.IsNULL() {
					value = PyCell_GetRef(asCell(regs[in.C]))
					if value.IsNULL() {
						_PyEval_FormatExcUnbound(ts, code, int(in.C))
						goto fail
					}
				}
				regs[in.A] = value

			case bytecode.OpMakeCell: // MAKE_CELL
				// "initial" is probably NULL but not if it's an arg (or set
				// via the f_locals proxy before MAKE_CELL has run).
				initial := regs[in.A]
				regs[in.A] = PyCell_New(initial)

			case bytecode.OpLoadName: // LOAD_NAME
				v := _PyEval_LoadName(ts, frame, asStr(code.coNames.ObItem[in.B]))
				if v.IsNULL() {
					goto fail
				}
				regs[in.A] = v

			case bytecode.OpStoreName: // STORE_NAME
				name := code.coNames.ObItem[in.B]
				ns := frame.fLocals
				if ns.IsNULL() {
					PyErr_Format(ts, PyExc_SystemError, "no locals found when storing %R", name)
					goto fail
				}
				var err int
				if PyDict_CheckExact(ns) {
					err = PyDict_SetItem(ts, ns, name, regs[in.A])
				} else {
					err = PyObject_SetItem(ts, ns, name, regs[in.A])
				}
				if err != 0 {
					goto fail
				}

			case bytecode.OpDeleteName: // DELETE_NAME
				name := code.coNames.ObItem[in.B]
				ns := frame.fLocals
				if ns.IsNULL() {
					PyErr_Format(ts, PyExc_SystemError, "no locals when deleting %R", name)
					goto fail
				}
				if PyObject_DelItem(ts, ns, name) != 0 {
					_PyEval_FormatExcCheckArg(ts, PyExc_NameError, NAME_ERROR_MSG, name)
					goto fail
				}

			case bytecode.OpLoadGlobal: // LOAD_GLOBAL
				v := _PyEval_LoadGlobal(ts, frame.fGlobals, frame.fBuiltins, code.coNames.ObItem[in.B])
				if v.IsNULL() {
					goto fail
				}
				regs[in.A] = v

			case bytecode.OpStoreGlobal: // STORE_GLOBAL
				if PyDict_SetItem(ts, frame.fGlobals.value(), code.coNames.ObItem[in.B], regs[in.A]) != 0 {
					goto fail
				}

			case bytecode.OpDeleteGlobal: // DELETE_GLOBAL
				name := code.coNames.ObItem[in.B]
				err := PyDict_Pop(ts, frame.fGlobals.value(), name, nil)
				if err < 0 {
					goto fail
				}
				if err == 0 {
					_PyEval_FormatExcCheckArg(ts, PyExc_NameError, NAME_ERROR_MSG, name)
					goto fail
				}

			case bytecode.OpLoadFromDictOrGlobals: // LOAD_FROM_DICT_OR_GLOBALS
				name := code.coNames.ObItem[in.C]
				var v Value
				if PyMapping_GetOptionalItem(ts, regs[in.B], name, &v) < 0 {
					goto fail
				}
				if v.IsNULL() {
					v = _PyEval_LoadGlobal(ts, frame.fGlobals, frame.fBuiltins, name)
					if v.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = v

			case bytecode.OpLoadLocals: // LOAD_LOCALS
				l := frame.fLocals
				if l.IsNULL() {
					PyErr_SetString(ts, PyExc_SystemError, "no locals found")
					goto fail
				}
				regs[in.A] = l

			case bytecode.OpSetupAnnotations: // SETUP_ANNOTATIONS
				locals := frame.fLocals
				if locals.IsNULL() {
					PyErr_Format(ts, PyExc_SystemError, "no locals found when setting up annotations")
					goto fail
				}
				// check if __annotations__ in locals()...
				var annDict Value
				if PyMapping_GetOptionalItem(ts, locals, internedValue(ts, "__annotations__"), &annDict) < 0 {
					goto fail
				}
				if annDict.IsNULL() {
					if PyObject_SetItem(ts, locals, internedValue(ts, "__annotations__"), PyDict_New()) != 0 {
						goto fail
					}
				}

			case bytecode.OpLoadAttr: // LOAD_ATTR
				attr := PyObject_GetAttr(ts, regs[in.B], code.coNames.ObItem[in.C])
				if attr.IsNULL() {
					goto fail
				}
				regs[in.A] = attr

			case bytecode.OpLoadMethod: // LOAD_ATTR with the method flag
				owner := regs[in.B]
				var meth Value
				isMeth := _PyObject_GetMethod(ts, owner, asStr(code.coNames.ObItem[in.C]), &meth)
				if meth.IsNULL() {
					goto fail
				}
				regs[in.A] = meth
				if isMeth != 0 {
					// We can bypass temporary bound method object.
					regs[in.A+1] = owner
				} else {
					regs[in.A+1] = NULL
				}

			case bytecode.OpStoreAttr: // STORE_ATTR
				if PyObject_SetAttr(ts, regs[in.A], code.coNames.ObItem[in.B], regs[in.C]) != 0 {
					goto fail
				}

			case bytecode.OpDeleteAttr: // DELETE_ATTR
				if PyObject_DelAttr(ts, regs[in.A], code.coNames.ObItem[in.B]) != 0 {
					goto fail
				}

			case bytecode.OpLoadSuperAttr: // LOAD_SUPER_ATTR
				globalSuper := regs[in.B]
				nargs := 0
				if in.Flags&2 != 0 {
					nargs = 2
				}
				super := PyObject_Vectorcall(ts, globalSuper, regs[in.B+1:int(in.B)+1+nargs], nil)
				if super.IsNULL() {
					goto fail
				}
				name := code.coNames.ObItem[in.C]
				if in.Flags&1 != 0 {
					// _LOAD_SUPER_ATTR_METHOD's effect without its
					// specialization: a method of the super object
					var meth Value
					isMeth := _PyObject_GetMethod(ts, super, asStr(name), &meth)
					if meth.IsNULL() {
						goto fail
					}
					regs[in.A] = meth
					if isMeth != 0 {
						regs[in.A+1] = super
					} else {
						regs[in.A+1] = NULL
					}
				} else {
					attr := PyObject_GetAttr(ts, super, name)
					if attr.IsNULL() {
						goto fail
					}
					regs[in.A] = attr
				}

			case bytecode.OpLoadSpecial: // LOAD_SPECIAL
				owner := regs[in.B]
				special := &_Py_SpecialMethods[in.C]
				var meth, self Value
				err := _PyObject_LookupSpecialMethod(ts, special.name(ts), owner, &meth, &self)
				if err <= 0 {
					if err == 0 {
						errfmt := special.error
						if _PyEval_SpecialMethodCanSuggest(ts, owner, int(in.C)) {
							errfmt = special.errorSuggestion
						}
						PyErr_Format(ts, PyExc_TypeError, errfmt, owner)
					}
					goto fail
				}
				regs[in.A] = meth
				regs[in.A+1] = self

			case bytecode.OpGetItem: // BINARY_OP NB_SUBSCR
				res := PyObject_GetItem(ts, regs[in.B], regs[in.C])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpStoreItem: // STORE_SUBSCR
				if PyObject_SetItem(ts, regs[in.A], regs[in.B], regs[in.C]) != 0 {
					goto fail
				}

			case bytecode.OpDeleteItem: // DELETE_SUBSCR
				if PyObject_DelItem(ts, regs[in.A], regs[in.B]) != 0 {
					goto fail
				}

			case bytecode.OpNegative: // UNARY_NEGATIVE
				res := PyNumber_Negative(ts, regs[in.B])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpPositive: // INTRINSIC_UNARY_POSITIVE
				res := PyNumber_Positive(ts, regs[in.B])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpInvert: // UNARY_INVERT
				res := PyNumber_Invert(ts, regs[in.B])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpNot: // TO_BOOL, UNARY_NOT
				err := PyObject_IsTrue(ts, regs[in.B])
				if err < 0 {
					goto fail
				}
				regs[in.A] = PyBool_FromLong(err == 0)

			case bytecode.OpToBool: // TO_BOOL
				err := PyObject_IsTrue(ts, regs[in.B])
				if err < 0 {
					goto fail
				}
				regs[in.A] = PyBool_FromLong(err != 0)

			case bytecode.OpAdd:
				lhs, rhs := regs[in.B], regs[in.C]
				if lhs.isSmallInt() && rhs.isSmallInt() {
					// BINARY_OP_ADD_INT
					a, b := lhs.smallInt(), rhs.smallInt()
					if s := a + b; (s > a) == (b > 0) {
						regs[in.A] = MakeInt(s)
						break
					}
				}
				res := PyNumber_Add(ts, lhs, rhs)
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpSubtract:
				lhs, rhs := regs[in.B], regs[in.C]
				if lhs.isSmallInt() && rhs.isSmallInt() {
					// BINARY_OP_SUBTRACT_INT
					a, b := lhs.smallInt(), rhs.smallInt()
					if s := a - b; (s < a) == (b > 0) {
						regs[in.A] = MakeInt(s)
						break
					}
				}
				res := PyNumber_Subtract(ts, lhs, rhs)
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpMultiply, bytecode.OpTrueDivide, bytecode.OpFloorDivide,
				bytecode.OpRemainder, bytecode.OpPower, bytecode.OpLshift, bytecode.OpRshift,
				bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor, bytecode.OpMatrixMultiply,
				bytecode.OpInplaceAdd, bytecode.OpInplaceSubtract, bytecode.OpInplaceMultiply,
				bytecode.OpInplaceTrueDivide, bytecode.OpInplaceFloorDivide,
				bytecode.OpInplaceRemainder, bytecode.OpInplacePower, bytecode.OpInplaceLshift,
				bytecode.OpInplaceRshift, bytecode.OpInplaceAnd, bytecode.OpInplaceOr,
				bytecode.OpInplaceXor, bytecode.OpInplaceMatrixMultiply: // BINARY_OP
				res := binaryOps[in.Op-bytecode.OpAdd](ts, regs[in.B], regs[in.C])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpLt, bytecode.OpLe, bytecode.OpEq, bytecode.OpNe, bytecode.OpGt, bytecode.OpGe: // COMPARE_OP
				lhs, rhs := regs[in.B], regs[in.C]
				op := int(in.Op - bytecode.OpLt)
				if lhs.isSmallInt() && rhs.isSmallInt() {
					// COMPARE_OP_INT
					regs[in.A] = PyBool_FromLong(compareInt64(lhs.smallInt(), rhs.smallInt(), op))
					break
				}
				res := PyObject_RichCompare(ts, lhs, rhs, op)
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpIs: // IS_OP
				regs[in.A] = PyBool_FromLong(Is(regs[in.B], regs[in.C]))

			case bytecode.OpIsNot: // IS_OP 1
				regs[in.A] = PyBool_FromLong(!Is(regs[in.B], regs[in.C]))

			case bytecode.OpIn, bytecode.OpNotIn: // CONTAINS_OP
				res := PySequence_Contains(ts, regs[in.C], regs[in.B])
				if res < 0 {
					goto fail
				}
				regs[in.A] = PyBool_FromLong((res != 0) != (in.Op == bytecode.OpNotIn))

			case bytecode.OpJump:
				pc = int(in.A)
				continue

			case bytecode.OpJumpBackward: // JUMP_BACKWARD
				if ts.evalBreaker() {
					if _Py_HandlePending(ts) != 0 {
						goto fail
					}
				}
				pc = int(in.A)
				continue

			case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse: // TO_BOOL, POP_JUMP_IF_TRUE/FALSE
				cond := regs[in.A]
				var truth bool
				switch {
				case Is(cond, Py_True):
					truth = true
				case Is(cond, Py_False), Is(cond, Py_None):
					truth = false
				default:
					err := PyObject_IsTrue(ts, cond)
					if err < 0 {
						goto fail
					}
					truth = err != 0
				}
				if truth == (in.Op == bytecode.OpJumpIfTrue) {
					pc = int(in.B)
					continue
				}

			case bytecode.OpJumpIfNone: // POP_JUMP_IF_NONE
				if Is(regs[in.A], Py_None) {
					pc = int(in.B)
					continue
				}

			case bytecode.OpJumpIfNotNone: // POP_JUMP_IF_NOT_NONE
				if !Is(regs[in.A], Py_None) {
					pc = int(in.B)
					continue
				}

			case bytecode.OpGetIter: // GET_ITER
				iter := PyObject_GetIter(ts, regs[in.B])
				if iter.IsNULL() {
					goto fail
				}
				regs[in.A] = iter

			case bytecode.OpForIter: // FOR_ITER
				iter := regs[in.B]
				fn := Py_TYPE(iter).TpIternext
				if fn == nil {
					PyErr_Format(ts, PyExc_TypeError, "'%.100s' object is not an iterator", Py_TYPE(iter).TpName)
					goto fail
				}
				next := fn(ts, iter)
				if next.IsNULL() {
					if PyErr_Occurred(ts) != nil {
						if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
							goto fail
						}
						PyErr_Clear(ts)
					}
					// iterator ended normally
					pc = int(in.C)
					continue
				}
				regs[in.A] = next

			case bytecode.OpGetYieldFromIter: // GET_YIELD_FROM_ITER
				iterable := regs[in.B]
				if PyCoro_CheckExact(iterable) {
					// `iterable` is a coroutine
					if code.coFlags&(CO_COROUTINE|CO_ITERABLE_COROUTINE) == 0 {
						// and it is used in a 'yield from' expression of a
						// regular generator.
						PyErr_SetString(ts, PyExc_TypeError,
							"cannot 'yield from' a coroutine object in a non-coroutine generator")
						goto fail
					}
					regs[in.A] = iterable
				} else if PyGen_CheckExact(iterable) {
					regs[in.A] = iterable
				} else {
					// `iterable` is not a generator.
					iter := PyObject_GetIter(ts, iterable)
					if iter.IsNULL() {
						goto fail
					}
					regs[in.A] = iter
				}

			case bytecode.OpGetAIter: // GET_AITER
				obj := regs[in.B]
				t := Py_TYPE(obj)
				getter := t.AmAiter
				if getter == nil {
					PyErr_Format(ts, PyExc_TypeError,
						"'async for' requires an object with __aiter__ method, got %.100s", t.TpName)
					goto fail
				}
				iter := getter(ts, obj)
				if iter.IsNULL() {
					goto fail
				}
				if Py_TYPE(iter).AmAnext == nil {
					PyErr_Format(ts, PyExc_TypeError,
						"'async for' received an object from __aiter__ that does not implement __anext__: %.100s",
						Py_TYPE(iter).TpName)
					goto fail
				}
				regs[in.A] = iter

			case bytecode.OpGetANext: // GET_ANEXT
				awaitable := _PyEval_GetANext(ts, regs[in.B])
				if awaitable.IsNULL() {
					goto fail
				}
				regs[in.A] = awaitable

			case bytecode.OpGetAwaitable: // GET_AWAITABLE
				iter := _PyEval_GetAwaitable(ts, regs[in.B], int(in.C))
				if iter.IsNULL() {
					goto fail
				}
				regs[in.A] = iter

			case bytecode.OpEndAsyncFor: // END_ASYNC_FOR
				exc := regs[in.A]
				if !PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_StopAsyncIteration)) {
					PyErr_SetRaisedException(ts, exc)
					mode = loopUnwind
					goto handle
				}

			case bytecode.OpCall, bytecode.OpCallKw: // CALL, CALL_KW
				base := int(in.B)
				callable := regs[base]
				nargs := int(in.C)
				var kwnames *TupleObject
				if in.Op == bytecode.OpCallKw {
					kwnames = asTuple(regs[base+2+nargs])
				}
				// _MAYBE_EXPAND_METHOD
				if Py_IS_TYPE(callable, &PyMethod_Type) && regs[base+1].IsNULL() {
					m := asMethod(callable)
					regs[base+1] = m.imSelf
					callable = m.imFunc
					regs[base] = callable
				}
				args := regs[base+2 : base+2+nargs]
				if !regs[base+1].IsNULL() {
					args = regs[base+1 : base+2+nargs]
				}
				positional := len(args)
				if kwnames != nil {
					positional -= len(kwnames.ObItem)
				}
				// Check if the call can be inlined or not
				if Py_IS_TYPE(callable, &PyFunction_Type) {
					fn := asFunction(callable)
					if isFunc(fn.vectorcall, _PyFunction_Vectorcall) &&
						fn.funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == 0 {
						var locals Value
						if fn.funcCode.coFlags&CO_OPTIMIZED == 0 {
							locals = fn.funcGlobals.value()
						}
						newFrame := _PyEvalFramePushAndInit(ts, fn, locals, args, positional, kwnames, frame)
						if newFrame == nil {
							goto fail
						}
						frame = newFrame
						ts.currentFrame = frame
						// start_frame
						code, instrs, regs, pc = loadFrame(frame)
						if _Py_EnterRecursivePy(ts) {
							mode = loopExitUnwind
							goto handle
						}
						// The RESUME of the new frame (RESUME_AT_FUNC_START):
						// _CHECK_PERIODIC_IF_NOT_YIELD_FROM.
						if ts.evalBreaker() {
							frame.instrPtr = pc
							if _Py_HandlePending(ts) != 0 {
								goto fail
							}
						}
						continue
					}
				}
				// Callable is not a normal Python function
				res := PyObject_Vectorcall(ts, callable, args, kwnames)
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res
				// _CHECK_PERIODIC, the end of CALL, which a call C inlines
				// leaves out: C inlines the call of any Python function
				// (that of a generator function returns its generator
				// through RETURN_GENERATOR), so orochi's call of a
				// generator function does not reach it either. CALL_KW
				// has none (of its specializations, CALL_KW_NON_PY has).
				if in.Op == bytecode.OpCall && ts.evalBreaker() &&
					!(Py_IS_TYPE(callable, &PyFunction_Type) &&
						isFunc(asFunction(callable).vectorcall, _PyFunction_Vectorcall)) {
					if _Py_HandlePending(ts) != 0 {
						goto fail
					}
				}

			case bytecode.OpCallEx: // CALL_FUNCTION_EX
				base := int(in.B)
				fn := regs[base]
				callargs := regs[base+2]
				kwargs := regs[base+3]
				// _MAKE_CALLARGS_A_TUPLE
				if !PyTuple_CheckExact(callargs) {
					if _Py_Check_ArgsIterable(ts, fn, callargs) < 0 {
						goto fail
					}
					t := PySequence_Tuple(ts, callargs)
					if t.IsNULL() {
						goto fail
					}
					callargs = t
				}
				var kwdict *DictObject
				if !kwargs.IsNULL() {
					kwdict = asDict(kwargs)
				}
				res := PyObject_Call(ts, fn, asTuple(callargs), kwdict)
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res
				// _CHECK_PERIODIC
				if ts.evalBreaker() {
					if _Py_HandlePending(ts) != 0 {
						goto fail
					}
				}

			case bytecode.OpLoadBuildClass: // LOAD_BUILD_CLASS
				var bc Value
				if PyMapping_GetOptionalItem(ts, frame.fBuiltins.value(), internedValue(ts, "__build_class__"), &bc) < 0 {
					goto fail
				}
				if bc.IsNULL() {
					PyErr_SetString(ts, PyExc_NameError, "__build_class__ not found")
					goto fail
				}
				regs[in.A] = bc

			case bytecode.OpMakeFunction: // MAKE_FUNCTION, SET_FUNCTION_ATTRIBUTE
				fv := PyFunction_New(ts, code.coConsts.ObItem[in.B], frame.fGlobals)
				if fv.IsNULL() {
					goto fail
				}
				fn := asFunction(fv)
				r := int(in.C)
				if in.Flags&0x01 != 0 { // MAKE_FUNCTION_DEFAULTS
					fn.funcDefaults = asTuple(regs[r])
					r++
				}
				if in.Flags&0x02 != 0 { // MAKE_FUNCTION_KWDEFAULTS
					fn.funcKwdefaults = asDict(regs[r])
					r++
				}
				if in.Flags&0x04 != 0 { // MAKE_FUNCTION_ANNOTATIONS
					fn.funcAnnotations = regs[r]
					r++
				}
				if in.Flags&0x08 != 0 { // MAKE_FUNCTION_CLOSURE
					fn.funcClosure = asTuple(regs[r])
					r++
				}
				if in.Flags&0x10 != 0 { // MAKE_FUNCTION_ANNOTATE
					attr := regs[r]
					fn.funcAnnotate = attr
					if PyFunction_Check(attr) {
						// gh-137814: Fix the qualname of __annotate__ functions
						fixed := PyUnicode_FromFormat(ts, "%U.__annotate__", fn.funcQualname)
						if fixed.IsNULL() {
							goto fail
						}
						asFunction(attr).funcQualname = fixed
					}
				}
				regs[in.A] = fv

			case bytecode.OpIntrinsic1: // CALL_INTRINSIC_1
				res := _PyIntrinsics_UnaryFunctions[in.C].fn(ts, regs[in.B])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpIntrinsic2: // CALL_INTRINSIC_2
				res := _PyIntrinsics_BinaryFunctions[in.C].fn(ts, regs[in.B], regs[in.B+1])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpBuildTuple: // BUILD_TUPLE
				regs[in.A] = tupleFromSlice(append([]Value(nil), regs[in.B:in.B+in.C]...)).value()

			case bytecode.OpBuildList: // BUILD_LIST
				regs[in.A] = listFromSlice(append([]Value(nil), regs[in.B:in.B+in.C]...)).value()

			case bytecode.OpBuildSet: // BUILD_SET
				set := PySet_New(ts, NULL)
				if set.IsNULL() {
					goto fail
				}
				for _, item := range regs[in.B : in.B+in.C] {
					if PySet_Add(ts, set, item) != 0 {
						goto fail
					}
				}
				regs[in.A] = set

			case bytecode.OpBuildMap: // BUILD_MAP
				d := PyDict_New()
				for i := int(in.B); i < int(in.B)+2*int(in.C); i += 2 {
					if PyDict_SetItem(ts, d, regs[i], regs[i+1]) != 0 {
						goto fail
					}
				}
				regs[in.A] = d

			case bytecode.OpBuildString: // BUILD_STRING
				s := _PyUnicode_JoinArray(ts, unicode_empty.value(), regs[in.B:in.B+in.C])
				if s.IsNULL() {
					goto fail
				}
				regs[in.A] = s

			case bytecode.OpBuildSlice: // BUILD_SLICE
				step := NULL
				if in.C == 3 {
					step = regs[in.B+2]
				}
				slice := PySlice_New(regs[in.B], regs[in.B+1], step)
				if slice.IsNULL() {
					goto fail
				}
				regs[in.A] = slice

			case bytecode.OpBuildInterpolation: // BUILD_INTERPOLATION
				format := unicode_empty.value()
				if in.Flags&1 != 0 {
					format = regs[in.B+2]
				}
				res := _PyInterpolation_Build(ts, regs[in.B], regs[in.B+1], int(in.Flags>>2), format)
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpBuildTemplate: // BUILD_TEMPLATE
				res := _PyTemplate_Build(ts, regs[in.B], regs[in.C])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpListAppend: // LIST_APPEND
				if PyList_Append(ts, regs[in.A], regs[in.B]) != 0 {
					goto fail
				}

			case bytecode.OpSetAdd: // SET_ADD
				if PySet_Add(ts, regs[in.A], regs[in.B]) != 0 {
					goto fail
				}

			case bytecode.OpMapAdd: // MAP_ADD
				// dict[key] = value
				if PyDict_SetItem(ts, regs[in.A], regs[in.B], regs[in.C]) != 0 {
					goto fail
				}

			case bytecode.OpListExtend: // LIST_EXTEND
				iterable := regs[in.B]
				if list_extend(ts, regs[in.A], iterable).IsNULL() {
					if PyErr_ExceptionMatches(ts, PyExc_TypeError) &&
						Py_TYPE(iterable).TpIter == nil && !PySequence_Check(iterable) {
						PyErr_Clear(ts)
						PyErr_Format(ts, PyExc_TypeError, "Value after * must be an iterable, not %.200s",
							Py_TYPE(iterable).TpName)
					}
					goto fail
				}

			case bytecode.OpSetUpdate: // SET_UPDATE
				if _PySet_Update(ts, regs[in.A], regs[in.B]) < 0 {
					goto fail
				}

			case bytecode.OpDictUpdate: // DICT_UPDATE
				update := regs[in.B]
				if PyDict_Update(ts, regs[in.A], update) < 0 {
					if PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
						PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not a mapping", Py_TYPE(update).TpName)
					}
					goto fail
				}

			case bytecode.OpDictMerge: // DICT_MERGE
				update := regs[in.B]
				if _PyDict_MergeEx(ts, regs[in.A], update, 2) < 0 {
					_PyEval_FormatKwargsError(ts, regs[in.C], update)
					goto fail
				}

			case bytecode.OpConvertValue: // CONVERT_VALUE
				res := conversionFuncs[in.C](ts, regs[in.B])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpFormatSimple: // FORMAT_SIMPLE
				value := regs[in.B]
				// If value is a unicode object, then we know the result of
				// format(value) is value itself.
				if !PyUnicode_CheckExact(value) {
					res := PyObject_Format(ts, value, NULL)
					if res.IsNULL() {
						goto fail
					}
					value = res
				}
				regs[in.A] = value

			case bytecode.OpFormatWithSpec: // FORMAT_WITH_SPEC
				res := PyObject_Format(ts, regs[in.B], regs[in.C])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpUnpackSequence: // UNPACK_SEQUENCE
				seq := regs[in.B]
				n := int(in.C)
				out := regs[in.A : int(in.A)+n]
				if t, ok := tupleOrListItems(seq); ok && len(t) == n {
					// UNPACK_SEQUENCE_TUPLE, UNPACK_SEQUENCE_LIST
					copy(out, t)
					break
				}
				if _PyEval_UnpackIterable(ts, seq, n, -1, out) == 0 {
					goto fail
				}

			case bytecode.OpUnpackEx: // UNPACK_EX
				before, after := int(in.C)&0xff, int(in.C)>>8
				out := regs[in.A : int(in.A)+before+1+after]
				if _PyEval_UnpackIterable(ts, regs[in.B], before, after, out) == 0 {
					goto fail
				}

			case bytecode.OpReturn: // RETURN_VALUE
				retval := regs[in.A]
				_Py_LeaveRecursiveCallPy(ts)
				dying := frame
				frame = dying.previous
				ts.currentFrame = frame
				wasEntry := dying.isEntry
				_PyEval_FrameClearAndPop(ts, dying)
				if wasEntry {
					_Py_LeaveRecursiveCallTstate(ts)
					return retval
				}
				code, instrs, regs, pc = loadFrame(frame)
				regs[instrs[pc].A] = retval
				pc++
				continue

			case bytecode.OpYield: // YIELD_VALUE
				// NOTE: It's important that YIELD_VALUE never raises an
				// exception! The compiler treats any exception raised here
				// as a failed close() or throw() call.
				gen := frame.gen
				gen.giFrameState = FRAME_SUSPENDED + int8(in.Flags&1)
				retval := regs[in.B]
				ts.excInfo = gen.giExcState.previous
				gen.giExcState.previous = nil
				_Py_LeaveRecursiveCallPy(ts)
				genFrame := frame
				ts.currentFrame = genFrame.previous
				genFrame.previous = nil
				// orochi: a generator's frame is always entered from Go
				// (gen_send_ex2), so the loop returns.
				_Py_LeaveRecursiveCallTstate(ts)
				return retval

			case bytecode.OpSend: // SEND, END_SEND
				receiver := regs[in.B]
				v := regs[in.A]
				var retval Value
				if Is(v, Py_None) && PyIter_Check(receiver) {
					retval = Py_TYPE(receiver).TpIternext(ts, receiver)
				} else {
					retval = PyObject_CallMethodOneArg(ts, receiver, internedValue(ts, "send"), v)
				}
				if retval.IsNULL() {
					if _PyGen_FetchStopIterationValue(ts, &retval) == 0 {
						regs[in.A] = retval
						pc = int(in.C)
						continue
					}
					goto fail
				}
				regs[in.A] = retval

			case bytecode.OpCleanupThrow: // CLEANUP_THROW
				excValue := regs[in.B]
				if PyErr_GivenExceptionMatches(ts, excValue, typeValue(PyExc_StopIteration)) {
					regs[in.A] = cast[PyStopIterationObject](excValue.O).value
				} else {
					PyErr_SetRaisedException(ts, excValue)
					mode = loopUnwind
					goto handle
				}

			case bytecode.OpRaise: // RAISE_VARARGS
				var exc, cause Value
				if in.A >= 0 {
					exc = regs[in.A]
				}
				if in.B >= 0 {
					cause = regs[in.B]
				}
				if do_raise(ts, exc, cause) != 0 {
					mode = loopUnwind
					goto handle
				}
				goto fail

			case bytecode.OpReraise: // RERAISE
				exc := regs[in.A]
				if in.B >= 0 {
					lasti, _ := longValue(regs[in.B])
					frame.instrPtr = int(lasti)
				}
				PyErr_SetRaisedException(ts, exc)
				mode = loopUnwind
				goto handle

			case bytecode.OpPushExcInfo: // PUSH_EXC_INFO
				excInfo := ts.excInfo
				if !excInfo.excValue.IsNULL() {
					regs[in.A] = excInfo.excValue
				} else {
					regs[in.A] = Py_None
				}
				excInfo.excValue = regs[in.B]

			case bytecode.OpPopExcept: // POP_EXCEPT
				excValue := regs[in.A]
				if Is(excValue, Py_None) {
					excValue = NULL
				}
				ts.excInfo.excValue = excValue

			case bytecode.OpCheckExcMatch: // CHECK_EXC_MATCH
				right := regs[in.C]
				if _PyEval_CheckExceptTypeValid(ts, right) < 0 {
					goto fail
				}
				regs[in.A] = PyBool_FromLong(PyErr_GivenExceptionMatches(ts, regs[in.B], right))

			case bytecode.OpCheckEgMatch: // CHECK_EG_MATCH
				matchType := regs[in.C]
				if _PyEval_CheckExceptStarTypeValid(ts, matchType) < 0 {
					goto fail
				}
				var match, rest Value
				if _PyEval_ExceptionGroupMatch(ts, frame, regs[in.B], matchType, &match, &rest) < 0 {
					goto fail
				}
				if match.IsNULL() {
					goto fail
				}
				if !Is(match, Py_None) {
					PyErr_SetHandledException(ts, match)
				}
				regs[in.A] = match
				regs[in.A+1] = rest

			case bytecode.OpWithExceptStart: // WITH_EXCEPT_START
				exitFunc := regs[in.B]
				exitSelf := regs[in.B+1]
				val := regs[in.C]
				exc := typeValue(Py_TYPE(val))
				tb := PyException_GetTraceback(val)
				if tb.IsNULL() {
					tb = Py_None
				}
				var res Value
				if exitSelf.IsNULL() {
					res = PyObject_Vectorcall(ts, exitFunc, []Value{exc, val, tb}, nil)
				} else {
					res = PyObject_Vectorcall(ts, exitFunc, []Value{exitSelf, exc, val, tb}, nil)
				}
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpImportName: // IMPORT_NAME
				res := _PyEval_ImportName(ts, frame, code.coNames.ObItem[in.B], regs[in.C+1], regs[in.C])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpImportFrom: // IMPORT_FROM
				res := _PyEval_ImportFrom(ts, regs[in.B], code.coNames.ObItem[in.C])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpMatchClass: // MATCH_CLASS
				attrs := _PyEval_MatchClass(ts, regs[in.B], regs[in.B+1], int(in.C), regs[in.B+2])
				if attrs.IsNULL() {
					if PyErr_Occurred(ts) != nil {
						goto fail // Error!
					}
					attrs = Py_None // Failure!
				}
				regs[in.A] = attrs

			case bytecode.OpMatchMapping: // MATCH_MAPPING
				regs[in.A] = PyBool_FromLong(Py_TYPE(regs[in.B]).TpFlags&Py_TPFLAGS_MAPPING != 0)

			case bytecode.OpMatchSequence: // MATCH_SEQUENCE
				regs[in.A] = PyBool_FromLong(Py_TYPE(regs[in.B]).TpFlags&Py_TPFLAGS_SEQUENCE != 0)

			case bytecode.OpMatchKeys: // MATCH_KEYS
				res := _PyEval_MatchKeys(ts, regs[in.B], regs[in.C])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpGetLen: // GET_LEN
				n := PyObject_Length(ts, regs[in.B])
				if n < 0 {
					goto fail
				}
				regs[in.A] = MakeInt(int64(n))

			default:
				PyErr_Format(ts, PyExc_SystemError, "orochi: unknown operation %s", in.Op.String())
				goto fail
			}
			pc++
		}
	fail:
		mode = loopError
	handle:
		for {
			switch mode {
			case loopError:
				// Double-check exception status.
				if PyErr_Occurred(ts) == nil {
					PyErr_SetString(ts, PyExc_SystemError, "error return without exception set")
				}
				// Log traceback info.
				if !_PyFrame_IsIncomplete(frame) {
					frame.instrPtr = pc
					if f := _PyFrame_GetFrameObject(frame); f != nil {
						PyTraceBack_Here(ts, f)
					}
				}
				mode = loopUnwind

			case loopUnwind:
				// We can't use frame->instr_ptr here, as RERAISE may have
				// set it
				h := get_exception_handler(code, pc)
				if h == nil {
					// No handlers, so exit.
					mode = loopExitUnwind
					continue
				}
				if h.Lasti {
					regs[h.Reg+1] = MakeInt(int64(frame.instrPtr))
				}
				// Make the raw exception data available to the handler, so
				// a program can emulate the Python main loop.
				regs[h.Reg] = PyErr_GetRaisedException(ts)
				pc = int(h.Target)
				// Resume normal execution
				goto resume

			case loopExitUnwind:
				_Py_LeaveRecursiveCallPy(ts)
				// GH-99729: We need to unlink the frame *before* clearing it:
				dying := frame
				frame = dying.previous
				ts.currentFrame = frame
				wasEntry := dying.isEntry
				_PyEval_FrameClearAndPop(ts, dying)
				if wasEntry {
					// Restore previous frame and exit
					_Py_LeaveRecursiveCallTstate(ts)
					return NULL
				}
				code, instrs, regs, pc = loadFrame(frame)
				mode = loopError
			}
		}
	resume:
		mode = -1
	}
}

// loadFrame returns what the loop caches of frame: its code, instructions,
// registers and the index of the instruction to run.
// resumeChecksPeriodic reports whether the RESUME a frame that starts at pc
// runs first checks the eval breaker (_CHECK_PERIODIC_IF_NOT_YIELD_FROM:
// RESUME_AT_FUNC_START and RESUME_AFTER_YIELD do, the RESUME after the
// yield of a yield from or an await does not), and the index of the
// instruction that stands for that RESUME. orochi: RESUME is no operation
// of its own. The code starts with a NOP at the location of C's first
// RESUME (compiler.go), and a generator resumes after its Yield, which has
// the location of the RESUME after it and, as for throw(), stands for it;
// its Flags&1 marks a yield from or an await.
func resumeChecksPeriodic(instrs []bytecode.Instr, pc int) (int, bool) {
	if pc == 0 {
		return 0, true
	}
	prev := &instrs[pc-1]
	return pc - 1, prev.Op == bytecode.OpYield && prev.Flags&1 == 0
}

func loadFrame(frame *_PyInterpreterFrame) (*PyCodeObject, []bytecode.Instr, []Value, int) {
	code := _PyFrame_GetCode(frame)
	return code, code.code, frame.localsplus, frame.instrPtr
}

// get_exception_handler returns the handler of the instruction at index,
// or nil.
func get_exception_handler(code *PyCodeObject, index int) *bytecode.Handler {
	table := code.coExceptiontable
	lo, hi := 0, len(table)
	for lo < hi {
		mid := (lo + hi) / 2
		if int(table[mid].End) <= index {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(table) && int(table[lo].Start) <= index && index < int(table[lo].End) {
		return &table[lo]
	}
	return nil
}

// compareInt64 compares a and b by the rich comparison op.
func compareInt64(a, b int64, op int) bool {
	switch op {
	case Py_LT:
		return a < b
	case Py_LE:
		return a <= b
	case Py_EQ:
		return a == b
	case Py_NE:
		return a != b
	case Py_GT:
		return a > b
	}
	return a >= b
}

// tupleOrListItems returns the items of an exact tuple or list.
func tupleOrListItems(v Value) ([]Value, bool) {
	if v.O == nil || v.O == smallIntObject || v.O == floatObject {
		return nil, false
	}
	switch v.O.ObType {
	case &PyTuple_Type:
		return asTuple(v).ObItem, true
	case &PyList_Type:
		return asList(v).ObItem, true
	}
	return nil, false
}

// _PyEval_LoadGlobal returns the global or builtin name, raising NameError
// when there is none (CPython's _PyEval_LoadGlobalStackRef).
func _PyEval_LoadGlobal(ts *ThreadState, globals, builtins *DictObject, name Value) Value {
	if Py_IS_TYPE(globals.value(), &PyDict_Type) && Py_IS_TYPE(builtins.value(), &PyDict_Type) {
		v := _PyDict_LoadGlobal(ts, globals, builtins, name)
		if v.IsNULL() && PyErr_Occurred(ts) == nil {
			// _PyDict_LoadGlobal() returns NULL without raising an
			// exception if the key doesn't exist
			_PyEval_FormatExcCheckArg(ts, PyExc_NameError, NAME_ERROR_MSG, name)
		}
		return v
	}
	// Slow-path if globals or builtins is not a dict
	// namespace 1: globals
	var res Value
	if PyMapping_GetOptionalItem(ts, globals.value(), name, &res) < 0 {
		return NULL
	}
	if res.IsNULL() {
		// namespace 2: builtins
		if PyMapping_GetOptionalItem(ts, builtins.value(), name, &res) < 0 {
			return NULL
		}
		if res.IsNULL() {
			_PyEval_FormatExcCheckArg(ts, PyExc_NameError, NAME_ERROR_MSG, name)
			return NULL
		}
	}
	return res
}

// _PyEvalFramePushAndInit pushes a frame that calls fn with the arguments
// args (argcount positional ones, then the values of kwnames).
func _PyEvalFramePushAndInit(ts *ThreadState, fn *PyFunctionObject, locals Value, args []Value, argcount int, kwnames *TupleObject, previous *_PyInterpreterFrame) *_PyInterpreterFrame {
	code := fn.funcCode
	frame := _PyThreadState_PushFrame(ts, code.coFramesize)
	_PyFrame_Initialize(ts, frame, fn, locals, code, previous)
	if initialize_locals(ts, fn, frame.localsplus, args, argcount, kwnames) != 0 {
		clear_thread_frame(ts, frame)
		return nil
	}
	_PyFrame_MakeCellsAndFreeVars(frame, code, fn)
	return frame
}

// clear_thread_frame pops frame, a frame of the thread.
func clear_thread_frame(ts *ThreadState, frame *_PyInterpreterFrame) {
	_PyFrame_ClearExceptCode(ts, frame)
	_PyThreadState_PopFrame(ts, frame)
}

// clear_gen_frame clears frame, the frame of a generator that finished.
func clear_gen_frame(ts *ThreadState, frame *_PyInterpreterFrame) {
	gen := frame.gen
	gen.giFrameState = FRAME_CLEARED
	ts.excInfo = gen.giExcState.previous
	gen.giExcState.previous = nil
	frame.previous = nil
	_PyFrame_ClearExceptCode(ts, frame)
	clear(frame.localsplus)
	gen.giExcState.excValue = NULL
}

// _PyEval_FrameClearAndPop clears frame and gives it back.
func _PyEval_FrameClearAndPop(ts *ThreadState, frame *_PyInterpreterFrame) {
	if frame.owner == FRAME_OWNED_BY_THREAD {
		clear_thread_frame(ts, frame)
	} else {
		clear_gen_frame(ts, frame)
	}
}
