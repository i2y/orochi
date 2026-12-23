package vm

// Calls with * and ** (CALL_FUNCTION_EX) of Python functions: CPython's
// CALL_EX_PY, whose _PyEvalFramePushAndInit_Ex makes one array of the positional
// arguments and the values of the dict, with a tuple of its keys, and binds that
// as the arguments of a CALL_KW. Here the parameters take them from the tuple and
// the dict. The number of arguments may be another one at each call, so there is
// no cache: what the binding needs is in the code of the callee.

// maxStarKeywords is how many keyword arguments of a call with ** callStar binds
// to parameters.
const maxStarKeywords = 8

// callStar makes the CALL_FUNCTION_EX at pc of frame, of the function callable with
// callargs and kwargs, which is NULL or an exact dict that only this call has. It
// pushes the callee's frame, makes it the current one and returns it. It returns
// nil, with nothing changed, for a call that raises, that does not run in the
// interpreter with fast locals, or that needs the generic instruction (pending
// work, the recursion limit).
//
//go:noinline
func callStar(ts *ThreadState, frame *_PyInterpreterFrame, pc int, callable, callargs, kwargs Value) *_PyInterpreterFrame {
	if !PyTuple_CheckExact(callargs) || ts.pyRecursionRemaining <= 0 || ts.entryBreaker() {
		return nil
	}
	fn := asFunction(callable)
	if !ordinaryCode(fn.funcCode) {
		return nil
	}
	var next *_PyInterpreterFrame
	if args := asTuple(callargs).ObItem; kwargs.IsNULL() || asDict(kwargs).maUsed == 0 {
		next = pushPositional(ts, fn, args, nil, frame)
	} else {
		next = pushStarKeywords(ts, fn, args, asDict(kwargs), frame)
	}
	if next != nil {
		enterPushed(ts, frame, next, pc)
	}
	return next
}

// pushStarKeywords pushes the frame of a call of fn from the frame previous with
// the positional arguments args and the keyword arguments kwargs. It returns nil,
// with nothing changed, for a call that raises, and for keys that are not exact
// strs or are too many.
func pushStarKeywords(ts *ThreadState, fn *PyFunctionObject, args []Value, kwargs *DictObject, previous *_PyInterpreterFrame) *_PyInterpreterFrame {
	code, keys := fn.funcCode, kwargs.maKeys
	toDict := code.coFlags&CO_VARKEYWORDS != 0
	if keys.dkKind == DICT_KEYS_GENERAL {
		return nil
	}
	if toDict && code.coPosonlyargcount == code.coArgcount+code.coKwonlyargcount && likeNew(kwargs) {
		// No keyword names a parameter, and only this call has the dict.
		return pushPositional(ts, fn, args, kwargs, previous)
	}
	if kwargs.maUsed > maxStarKeywords {
		return nil
	}
	var slots [maxStarKeywords]int32
	var values, restKeys, restValues [maxStarKeywords]Value
	bound, rest := 0, 0
	for i := range keys.dkEntries[:keys.dkNentries] {
		entry := &keys.dkEntries[i]
		if entry.meValue.IsNULL() {
			continue // deleted
		}
		key := entry.meKey.value()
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
		}
		// Else the dict, which only this call has, is the **kwargs.
		setKwargs(frame, code, kwargs)
	}
	finishKeywords(frame, fn, code)
	return frame
}

// likeNew reports whether the table of d is as large as that of a new dict of the
// same items, without room that deleted ones have left.
func likeNew(d *DictObject) bool {
	return d.maKeys.dkNentries == d.maUsed && d.maKeys.dkLog2Size == estimate_log2_keysize(d.maUsed)
}
