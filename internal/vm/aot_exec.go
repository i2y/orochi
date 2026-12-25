package vm

import "github.com/i2y/orochi/internal/bytecode"

// AOTExec runs the straight-line instruction at pc of frame on the registers
// of the frame; see aotrt.Exec. It does what the case of the instruction in
// _PyEval_EvalFrameDefault does (ceval_loop.go), for the instruction alone: a
// form that stands for several, or that a flag joins to the next one, runs as
// the instruction that it is made from.
//
// orochi: none of this is CPython's.
func AOTExec(ts *ThreadState, frame *AOTFrame, pc int) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	in := &code.code[pc]
	// Read once: the operation in the code changes when the Python code that
	// the instruction calls turns tracing or monitoring on or off. The
	// registers stay.
	op := in.Op.Base()
	regs := frame.localsplus
	var res Value // for register A; NULL when the instruction raised
	switch op {
	case bytecode.OpNop:
		return true

	case bytecode.OpMove:
		regs[in.A] = regs[in.B]
		return true

	case bytecode.OpLoadConst:
		res = code.consts[in.B]

	case bytecode.OpAddConst, bytecode.OpSubtractConst, bytecode.OpMultiplyConst, bytecode.OpGetItemConst,
		bytecode.OpLtConst, bytecode.OpLeConst, bytecode.OpEqConst, bytecode.OpNeConst, bytecode.OpGtConst, bytecode.OpGeConst:
		// The LoadConst before the operation.
		regs[in.C>>16] = code.consts[in.C&0xffff]
		return true

	case bytecode.OpLoadInt:
		res = MakeInt(int64(in.B))

	case bytecode.OpLoadNone:
		res = Py_None

	case bytecode.OpLoadNull:
		regs[in.A] = NULL
		return true

	case bytecode.OpLoadCommonConstant:
		res = ts.interp.commonConsts[in.B]

	case bytecode.OpCheckFast, bytecode.OpDeleteFast:
		if regs[in.A].IsNULL() {
			_PyEval_FormatExcCheckArg(ts, PyExc_UnboundLocalError, UNBOUNDLOCAL_ERROR_MSG, code.coLocalsplusnames.ObItem[in.A])
			return false
		}
		if op == bytecode.OpDeleteFast {
			regs[in.A] = NULL
		}
		return true

	case bytecode.OpLoadDeref:
		if res = PyCell_GetRef(asCell(regs[in.B])); res.IsNULL() {
			_PyEval_FormatExcUnbound(ts, code, int(in.B))
		}

	case bytecode.OpStoreDeref:
		PyCell_SET(asCell(regs[in.B]), regs[in.A])
		return true

	case bytecode.OpDeleteDeref:
		cell := asCell(regs[in.A])
		if PyCell_GET(cell).IsNULL() {
			_PyEval_FormatExcUnbound(ts, code, int(in.A))
			return false
		}
		PyCell_SET(cell, NULL)
		return true

	case bytecode.OpMakeCell:
		res = PyCell_New(regs[in.A])

	case bytecode.OpLoadName:
		res = AOTLoadName(ts, frame, pc)

	case bytecode.OpStoreName:
		return AOTStoreName(ts, frame, pc, regs[in.A])

	case bytecode.OpLoadGlobal:
		res = AOTGetGlobal(ts, frame, pc)

	case bytecode.OpStoreGlobal:
		return AOTStoreGlobal(ts, frame, pc, regs[in.A])

	case bytecode.OpLoadAttr:
		res = AOTLoadAttr(ts, frame, pc, regs[in.B])

	case bytecode.OpLoadMethod:
		meth, self := AOTLoadMethod(ts, frame, pc, regs[in.B])
		if meth.IsNULL() {
			return false
		}
		regs[in.A], regs[in.A+1] = meth, self
		return true

	case bytecode.OpStoreAttr:
		return AOTStoreAttr(ts, frame, pc, regs[in.A], regs[in.C])

	case bytecode.OpDeleteAttr:
		return AOTDeleteAttr(ts, frame, pc, regs[in.A])

	case bytecode.OpGetItem:
		res = AOTGetItem(ts, frame, pc, regs[in.B], regs[in.C])

	case bytecode.OpStoreItem:
		return AOTStoreItem(ts, frame, pc, regs[in.A], regs[in.B], regs[in.C])

	case bytecode.OpDeleteItem:
		return AOTDeleteItem(ts, frame, pc, regs[in.A], regs[in.B])

	case bytecode.OpBinarySlice:
		res = AOTGetSlice(ts, frame, pc, regs[in.B], regs[in.C], regs[in.C+1])

	case bytecode.OpStoreSlice:
		return AOTStoreSlice(ts, frame, pc, regs[in.A], regs[in.B], regs[in.B+1], regs[in.C])

	case bytecode.OpNegative, bytecode.OpPositive, bytecode.OpInvert:
		res = AOTUnaryOp(ts, frame, pc, op, regs[in.B])

	case bytecode.OpNot, bytecode.OpToBool:
		truth := AOTTruth(ts, frame, pc, regs[in.B])
		if truth < 0 {
			return false
		}
		res = PyBool_FromLong((truth != 0) == (op == bytecode.OpToBool))

	case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpTrueDivide, bytecode.OpFloorDivide,
		bytecode.OpRemainder, bytecode.OpPower, bytecode.OpLshift, bytecode.OpRshift,
		bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor, bytecode.OpMatrixMultiply,
		bytecode.OpInplaceAdd, bytecode.OpInplaceSubtract, bytecode.OpInplaceMultiply,
		bytecode.OpInplaceTrueDivide, bytecode.OpInplaceFloorDivide,
		bytecode.OpInplaceRemainder, bytecode.OpInplacePower, bytecode.OpInplaceLshift,
		bytecode.OpInplaceRshift, bytecode.OpInplaceAnd, bytecode.OpInplaceOr,
		bytecode.OpInplaceXor, bytecode.OpInplaceMatrixMultiply:
		var ok bool
		if res, ok = AOTQuickBinary(op, regs[in.B], regs[in.C]); !ok {
			res = AOTBinaryOp(ts, frame, pc, op, regs[in.B], regs[in.C])
		}

	case bytecode.OpLt:
		res = AOTCompare(ts, frame, pc, Py_LT, regs[in.B], regs[in.C])
	case bytecode.OpLe:
		res = AOTCompare(ts, frame, pc, Py_LE, regs[in.B], regs[in.C])
	case bytecode.OpEq:
		res = AOTCompare(ts, frame, pc, Py_EQ, regs[in.B], regs[in.C])
	case bytecode.OpNe:
		res = AOTCompare(ts, frame, pc, Py_NE, regs[in.B], regs[in.C])
	case bytecode.OpGt:
		res = AOTCompare(ts, frame, pc, Py_GT, regs[in.B], regs[in.C])
	case bytecode.OpGe:
		res = AOTCompare(ts, frame, pc, Py_GE, regs[in.B], regs[in.C])

	case bytecode.OpIs, bytecode.OpIsNot:
		res = PyBool_FromLong(Is(regs[in.B], regs[in.C]) == (op == bytecode.OpIs))

	case bytecode.OpIn, bytecode.OpNotIn:
		found := AOTContains(ts, frame, pc, regs[in.B], regs[in.C])
		if found < 0 {
			return false
		}
		res = PyBool_FromLong((found != 0) == (op == bytecode.OpIn))

	case bytecode.OpGetIter:
		res = AOTGetIter(ts, frame, pc, regs[in.B])

	case bytecode.OpCall:
		return !AOTCall(ts, frame, pc).IsNULL()

	case bytecode.OpCallKw:
		return !AOTCallKw(ts, frame, pc).IsNULL()

	case bytecode.OpCallEx:
		return !AOTCallEx(ts, frame, pc).IsNULL()

	case bytecode.OpBuildTuple:
		res = tupleFromRegs(regs[in.B : in.B+in.C]).value()

	case bytecode.OpBuildList:
		res = listFromRegs(regs[in.B : in.B+in.C]).value()

	case bytecode.OpBuildSet:
		res = AOTBuildSet(ts, frame, pc, regs[in.B:in.B+in.C]...)

	case bytecode.OpBuildMap:
		res = AOTBuildMap(ts, frame, pc, regs[in.B:in.B+2*in.C]...)

	case bytecode.OpBuildString:
		res = AOTBuildString(ts, frame, pc, regs[in.B:in.B+in.C]...)

	case bytecode.OpBuildSlice:
		step := NULL
		if in.C == 3 {
			step = regs[in.B+2]
		}
		res = PySlice_New(regs[in.B], regs[in.B+1], step)

	case bytecode.OpListAppend:
		return PyList_Append(ts, regs[in.A], regs[in.B]) == 0

	case bytecode.OpSetAdd:
		return AOTSetAdd(ts, frame, pc, regs[in.A], regs[in.B])

	case bytecode.OpMapAdd:
		return AOTMapAdd(ts, frame, pc, regs[in.A], regs[in.B], regs[in.C])

	case bytecode.OpFormatSimple:
		res = AOTFormatSimple(ts, frame, pc, regs[in.B])

	case bytecode.OpFormatWithSpec:
		res = AOTFormatWithSpec(ts, frame, pc, regs[in.B], regs[in.C])

	case bytecode.OpUnpackSequence:
		return AOTUnpack(ts, frame, pc, regs[in.B])

	default:
		ts.cRecursionRemaining--
		ok := aotExecRare(ts, frame, code, pc, in, regs)
		ts.cRecursionRemaining++
		return ok
	}
	if res.IsNULL() {
		return false
	}
	regs[in.A] = res
	return true
}

// aotExecRare is AOTExec for the instructions that hot code seldom has. Its
// count of the C recursion is the interpreter's.
func aotExecRare(ts *ThreadState, frame *AOTFrame, code *PyCodeObject, pc int, in *bytecode.Instr, regs []Value) bool {
	var res Value
	switch in.Op {
	case bytecode.OpDeleteName:
		name := code.coNames.ObItem[in.B]
		if frame.fLocals == nil {
			PyErr_Format(ts, PyExc_SystemError, "no locals when deleting %R", name)
			return false
		}
		if PyObject_DelItem(ts, objectValue(frame.fLocals), name) != 0 {
			_PyEval_FormatExcCheckArg(ts, PyExc_NameError, NAME_ERROR_MSG, name)
			return false
		}
		return true

	case bytecode.OpDeleteGlobal:
		name := code.coNames.ObItem[in.B]
		found := PyDict_Pop(ts, frame.fGlobals.value(), name, nil)
		if found == 0 {
			_PyEval_FormatExcCheckArg(ts, PyExc_NameError, NAME_ERROR_MSG, name)
		}
		return found > 0

	case bytecode.OpLoadFromDictOrGlobals, bytecode.OpLoadFromDictOrDeref:
		global := in.Op == bytecode.OpLoadFromDictOrGlobals
		var name Value
		if global {
			name = code.coNames.ObItem[in.C]
		} else {
			name = code.coLocalsplusnames.ObItem[in.C]
		}
		if PyMapping_GetOptionalItem(ts, regs[in.B], name, &res) < 0 {
			return false
		}
		switch {
		case !res.IsNULL():
			if PyLazyImport_CheckExact(res) {
				res = _PyLazyImport_Reify(ts, res, name, regs[in.B])
			}
		case global:
			res = _PyEval_LoadGlobal(ts, frame.fGlobals, frame.fBuiltins, name)
		default:
			if res = PyCell_GetRef(asCell(regs[in.C])); res.IsNULL() {
				_PyEval_FormatExcUnbound(ts, code, int(in.C))
			}
		}

	case bytecode.OpLoadLocals:
		if res = objectValue(frame.fLocals); res.IsNULL() {
			PyErr_SetString(ts, PyExc_SystemError, "no locals found")
		}

	case bytecode.OpSetupAnnotations:
		if frame.fLocals == nil {
			PyErr_Format(ts, PyExc_SystemError, "no locals found when setting up annotations")
			return false
		}
		if PyMapping_GetOptionalItem(ts, objectValue(frame.fLocals), _Py_ID.__annotations__.value(), &res) < 0 {
			return false
		}
		return !res.IsNULL() || PyObject_SetItem(ts, objectValue(frame.fLocals), _Py_ID.__annotations__.value(), PyDict_New()) == 0

	case bytecode.OpLoadSuperAttr:
		return loadSuperAttr(ts, code, regs, in, pc)

	case bytecode.OpLoadSpecial:
		owner := regs[in.B]
		var meth, self Value
		err := _PyObject_LookupSpecialMethod(ts, _Py_SpecialMethodName(int(in.C)), owner, &meth, &self)
		if err <= 0 {
			if err == 0 {
				special := &_Py_SpecialMethods[in.C]
				errfmt := special.error
				if _PyEval_SpecialMethodCanSuggest(ts, owner, int(in.C)) {
					errfmt = special.errorSuggestion
				}
				PyErr_Format(ts, PyExc_TypeError, errfmt, owner)
			}
			return false
		}
		regs[in.A], regs[in.A+1] = meth, self
		return true

	case bytecode.OpGetYieldFromIter:
		iterable := regs[in.B]
		switch {
		case PyCoro_CheckExact(iterable):
			if code.coFlags&(CO_COROUTINE|CO_ITERABLE_COROUTINE) == 0 {
				PyErr_SetString(ts, PyExc_TypeError, "cannot 'yield from' a coroutine object in a non-coroutine generator")
				return false
			}
			res = iterable
		case PyGen_CheckExact(iterable):
			res = iterable
		default:
			if res = PyObject_GetIter(ts, iterable); res.IsNULL() {
				return false
			}
			switch Py_TYPE(iterable) {
			case &PyList_Type, &PyTuple_Type, &PyUnicode_Type, &PyBytes_Type:
				res.N = virtualIterator
			}
		}

	case bytecode.OpGetAIter:
		res = _PyEval_GetAIter(ts, regs[in.B])

	case bytecode.OpGetANext:
		res = _PyEval_GetANext(ts, regs[in.B])

	case bytecode.OpGetAwaitable:
		res = _PyEval_GetAwaitable(ts, regs[in.B], int(in.C))

	case bytecode.OpLoadBuildClass:
		if PyMapping_GetOptionalItem(ts, builtinsValue(frame.fBuiltins), _Py_ID.__build_class__.value(), &res) < 0 {
			return false
		}
		if res.IsNULL() {
			PyErr_SetString(ts, PyExc_NameError, "__build_class__ not found")
		}

	case bytecode.OpMakeFunction:
		res = PyFunction_New(ts, code.consts[in.B], frame.fGlobals)
		if res.IsNULL() || functionSetAttributes(ts, res, regs, in) < 0 {
			return false
		}

	case bytecode.OpIntrinsic1:
		res = _PyIntrinsics_UnaryFunctions[in.C].fn(ts, regs[in.B])

	case bytecode.OpIntrinsic2:
		res = _PyIntrinsics_BinaryFunctions[in.C].fn(ts, regs[in.B], regs[in.B+1])

	case bytecode.OpBuildInterpolation:
		format := unicode_empty.value()
		if in.Flags&1 != 0 {
			format = regs[in.B+2]
		}
		res = _PyInterpolation_Build(ts, regs[in.B], regs[in.B+1], int(in.Flags>>2), format)

	case bytecode.OpBuildTemplate:
		res = _PyTemplate_Build(ts, regs[in.B], regs[in.C])

	case bytecode.OpListExtend:
		iterable := regs[in.B]
		if list_extend(ts, regs[in.A], iterable).IsNULL() {
			if PyErr_ExceptionMatches(ts, PyExc_TypeError) && Py_TYPE(iterable).TpIter == nil && !PySequence_Check(iterable) {
				PyErr_Clear(ts)
				PyErr_Format(ts, PyExc_TypeError, "Value after * must be an iterable, not %.200s", Py_TYPE(iterable).TpName)
			}
			return false
		}
		return true

	case bytecode.OpSetUpdate:
		return _PySet_Update(ts, regs[in.A], regs[in.B]) >= 0

	case bytecode.OpDictUpdate:
		update := regs[in.B]
		if PyDict_Update(ts, regs[in.A], update) < 0 {
			if PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
				exc := PyErr_GetRaisedException(ts)
				if PyObject_HasAttrWithError(ts, update, _Py_ID.keys.value()) == 0 {
					PyErr_Format(ts, PyExc_TypeError, "'%T' object is not a mapping", update)
				} else {
					_PyErr_ChainExceptions1(ts, exc)
				}
			}
			return false
		}
		return true

	case bytecode.OpDictMerge:
		update := regs[in.B]
		var dupkey Value
		if _PyDict_MergeUniq(ts, regs[in.A], update, &dupkey) < 0 {
			_PyEval_FormatKwargsError(ts, regs[in.C], update, dupkey)
			return false
		}
		return true

	case bytecode.OpConvertValue:
		res = conversionFuncs[in.C](ts, regs[in.B])

	case bytecode.OpUnpackEx:
		before, after := int(in.C)&0xff, int(in.C)>>8
		return _PyEval_UnpackIterable(ts, regs[in.B], before, after, regs[in.A:int(in.A)+before+1+after]) != 0

	case bytecode.OpImportName:
		name := code.coNames.ObItem[in.B]
		if in.Flags&0x02 == 0 {
			res = _PyEval_LazyImportName(ts, frame, name, regs[in.C+1], regs[in.C], int(in.Flags&0x01))
		} else {
			res = _PyEval_ImportName(ts, frame, name, regs[in.C+1], regs[in.C])
		}

	case bytecode.OpImportFrom:
		name := code.coNames.ObItem[in.C]
		if PyLazyImport_CheckExact(regs[in.B]) {
			res = _PyEval_LazyImportFrom(ts, frame, regs[in.B], name)
		} else {
			res = _PyEval_ImportFrom(ts, regs[in.B], name)
		}

	case bytecode.OpMatchClass:
		res = _PyEval_MatchClass(ts, regs[in.B], regs[in.B+1], int(in.C), regs[in.B+2])
		if res.IsNULL() && PyErr_Occurred(ts) == nil {
			res = Py_None // Failure!
		}

	case bytecode.OpMatchMapping:
		res = PyBool_FromLong(Py_TYPE(regs[in.B]).TpFlags&Py_TPFLAGS_MAPPING != 0)

	case bytecode.OpMatchSequence:
		res = PyBool_FromLong(Py_TYPE(regs[in.B]).TpFlags&Py_TPFLAGS_SEQUENCE != 0)

	case bytecode.OpMatchKeys:
		res = _PyEval_MatchKeys(ts, regs[in.B], regs[in.C])

	case bytecode.OpGetLen:
		n, ok := quietLength(ts, regs[in.B])
		if !ok {
			if n = PyObject_Length(ts, regs[in.B]); n < 0 {
				return false
			}
		}
		res = MakeInt(int64(n))

	default:
		PyErr_Format(ts, PyExc_SystemError, "orochi: compiled code cannot run the operation %s", in.Op.String())
		return false
	}
	if res.IsNULL() {
		return false
	}
	regs[in.A] = res
	return true
}
