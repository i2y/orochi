package vm

import "github.com/i2y/orochi/internal/bytecode"

// Calls with * and ** (CALL_FUNCTION_EX) of Python functions: CPython's
// CALL_EX_PY, whose _PyEvalFramePushAndInit_Ex makes one array of the positional
// arguments and the values of the dict, with a tuple of its keys, and binds that
// as the arguments of a CALL_KW. Here the parameters take them from the tuple and
// the dict. The number of arguments may be another one at each call, so there is
// no cache: what the binding needs is in the code of the callee.

// maxStarKeywords is how many keyword arguments of a call with ** callStar binds
// to parameters.
const maxStarKeywords = 8

// callStar makes the CALL_FUNCTION_EX at pc of frame, of callable with
// callargs and kwargs, which is NULL or an exact dict that only this call has. It
// pushes the callee's frame, makes it the current one and returns it. It returns
// nil, with nothing changed, for a call that raises, that does not run in the
// interpreter with fast locals, or that needs the generic instruction (pending
// work, the recursion limit). The caller leaves out all but functions that make no
// generator and method objects, which is what super().__init__ is.
//
//go:noinline
func callStar(ts *ThreadState, frame *_PyInterpreterFrame, pc int, callable, callargs, kwargs Value) *_PyInterpreterFrame {
	if !PyTuple_CheckExact(callargs) || ts.pyRecursionRemaining <= 0 {
		return nil
	}
	args := asTuple(callargs).ObItem
	if Py_IS_TYPE(callable, &PyMethod_Type) {
		var room [maxStarKeywords]Value
		callable, args = methodCall(asMethod(callable), args, room[:0])
	}
	if !Py_IS_TYPE(callable, &PyFunction_Type) {
		return nil
	}
	fn := asFunction(callable)
	if !ordinaryCode(fn.funcCode) {
		return nil
	}
	counted := ts.entryBreaker()
	if counted && !ts.mayEnter(fn.funcCode) {
		return nil
	}
	var next *_PyInterpreterFrame
	if kwargs.IsNULL() || asDict(kwargs).maUsed == 0 {
		next = pushPositional(ts, fn, args, nil, frame)
	} else {
		next = pushStarKeywords(ts, fn, args, asDict(kwargs), true, frame)
	}
	if next == nil {
		ts.uncountEntry(counted)
		return nil
	}
	enterPushed(ts, frame, next, pc)
	return next
}

// methodCall returns what a call of m with args calls, and with which arguments;
// they are in room if there is enough. orochi: C calls it through
// method_vectorcall, in another run of the loop; the frames, the count of the
// recursion and the events are the same.
func methodCall(m *PyMethodObject, args, room []Value) (Value, []Value) {
	return m.imFunc, append(append(room, m.imSelf), args...)
}

// callStarStar makes the call f(..., **name) from the BUILD_MAP in at pc, which has
// InstrFlagStarStarCall and whose callable is as callStar's: the load of the
// variable, the DICT_MERGE and the CALL_FUNCTION_EX after it. The merged dict is a
// copy that is made for the **kwargs of the callee, or for a C function: a call
// that binds the keywords to parameters, or that has none, does without. It
// returns the callee's frame as callStar does, or nil, with nothing changed, when
// the four instructions have to run one after the other: whenever one of them
// would raise, or do more than read an exact dict of strs, or has an event of
// sys.monitoring.
//
//go:noinline
func callStarStar(ts *ThreadState, frame *_PyInterpreterFrame, pc int, in *bytecode.Instr, regs []Value) *_PyInterpreterFrame {
	base := in.A - 3
	callable, callargs, kwargs := regs[base], regs[base+2], regs[instrAfter(in, 1).B]
	if !PyTuple_CheckExact(callargs) || kwargs.IsNULL() || !PyDict_CheckExact(kwargs) ||
		ts.pyRecursionRemaining <= 0 {
		return nil
	}
	args := asTuple(callargs).ObItem
	if Py_IS_TYPE(callable, &PyMethod_Type) {
		var room [maxStarKeywords]Value
		callable, args = methodCall(asMethod(callable), args, room[:0])
	}
	if !Py_IS_TYPE(callable, &PyFunction_Type) {
		return nil
	}
	fn := asFunction(callable)
	if !ordinaryCode(fn.funcCode) {
		return nil
	}
	counted := ts.entryBreaker()
	if counted && (monitoringWatches(cast[PyCodeObject](frame.fExecutable), pc+1, pc+4) || !ts.mayEnter(fn.funcCode)) {
		return nil
	}
	var next *_PyInterpreterFrame
	if asDict(kwargs).maUsed == 0 {
		next = pushPositional(ts, fn, args, nil, frame)
	} else {
		next = pushStarKeywords(ts, fn, args, asDict(kwargs), false, frame)
	}
	if next == nil {
		ts.uncountEntry(counted)
		return nil
	}
	// The registers that the four instructions write. Nothing that the compiler
	// makes reads them after the call, but code from marshal may.
	regs[in.A], regs[instrAfter(in, 1).A] = kwargs, kwargs
	enterPushed(ts, frame, next, pc+3)
	return next
}

// pushStarKeywords pushes the frame of a call of fn from the frame previous with
// the positional arguments args and the keyword arguments kwargs, a dict that only
// this call has if own. It returns nil, with nothing changed, for a call that raises, and for keys that are not exact
// strs or are too many.
func pushStarKeywords(ts *ThreadState, fn *PyFunctionObject, args []Value, kwargs *DictObject, own bool, previous *_PyInterpreterFrame) *_PyInterpreterFrame {
	code, keys := fn.funcCode, kwargs.maKeys
	toDict := code.coFlags&CO_VARKEYWORDS != 0
	if keys.dkKind == DICT_KEYS_GENERAL {
		return nil
	}
	if toDict && int(code.coPosonlyargcount) == code.coArgcount+int(code.coKwonlyargcount) && likeNew(kwargs) {
		// No keyword names a parameter: the dict is the **kwargs.
		if !own {
			kwargs = copyLikeNew(kwargs)
		}
		return pushPositional(ts, fn, args, kwargs, previous)
	}
	if kwargs.maUsed > maxStarKeywords {
		return nil
	}
	var slots [maxStarKeywords]int32
	var values, restKeys, restValues [maxStarKeywords]Value
	bound, rest := 0, 0
	entries := DK_UNICODE_ENTRIES(keys)[:keys.dkNentries]
	for i := range entries {
		entry := &entries[i]
		if entry.meValue.IsNULL() {
			continue // deleted
		}
		key := entry.key()
		slot := parameterNamed(code, key)
		if slot >= 0 {
			slots[bound], values[bound] = int32(slot), entry.meValue
			bound++
			continue
		}
		if slot == -2 || !toDict {
			return nil
		}
		restKeys[rest], restValues[rest] = key, entry.meValue
		rest++
	}
	frame := pushWithKeywords(ts, fn, args, values[:bound], slots[:bound], previous)
	if frame == nil {
		return nil
	}
	if toDict {
		switch {
		case rest == 0:
			kwargs = newDict()
		case bound != 0 || !likeNew(kwargs):
			kwargs = dictFromStrs(restKeys[:rest], restValues[:rest], 1, rest)
		case !own:
			kwargs = copyLikeNew(kwargs)
		}
		setKwargs(frame, code, kwargs)
	}
	finishKeywords(frame, fn, code)
	return frame
}

// copyLikeNew returns a copy of d, which is likeNew.
func copyLikeNew(d *DictObject) *DictObject {
	return asDict(new_dict(clone_combined_dict_keys(d), d.maUsed))
}

// likeNew reports whether the table of d is as large as that of a new dict of the
// same items, without room that deleted ones have left.
func likeNew(d *DictObject) bool {
	return int(d.maKeys.dkNentries) == d.maUsed && d.maKeys.dkLog2Size == estimate_log2_keysize(d.maUsed)
}
