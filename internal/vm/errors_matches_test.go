package vm

import "testing"

// PyErr_GivenExceptionMatches stops at the recursion limit in nested tuples:
// it ignores the RecursionError and does not match.
func TestGivenExceptionMatchesNestedTuples(t *testing.T) {
	ts := newInitializedThreadState(t)
	exc := typeValue(PyExc_ValueError)
	remaining := ts.cRecursionRemaining
	for depth, tup := 1, PyTuple_Pack(exc); depth <= 200000; depth, tup = depth+1, PyTuple_Pack(tup) {
		if depth != 1 && depth != 100 && depth != 200000 {
			continue
		}
		want := depth <= 100
		if got := PyErr_GivenExceptionMatches(ts, exc, tup); got != want {
			t.Errorf("%d nested tuples: %v, want %v", depth, got, want)
		}
		if PyErr_Occurred(ts) != nil {
			t.Errorf("%d nested tuples: an exception is set", depth)
			PyErr_Clear(ts)
		}
		if ts.cRecursionRemaining != remaining {
			t.Errorf("%d nested tuples: the count of the recursion is %d, want %d", depth, ts.cRecursionRemaining, remaining)
		}
	}
}

// TestSetKeyErrorReplacesException checks that _PyErr_SetKeyError overrides
// an exception that is set.
func TestSetKeyErrorReplacesException(t *testing.T) {
	ts := newInitializedThreadState(t)
	key := PyUnicode_FromString("key")
	PyErr_NoMemory(ts)
	_PyErr_SetKeyError(ts, key)
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() || Py_TYPE(exc) != PyExc_KeyError {
		t.Fatalf("got %v, want a KeyError", exc)
	}
	if args := asBaseException(exc).args.ObItem; len(args) != 1 || !Is(args[0], key) {
		t.Errorf("args are %v, want the key", args)
	}
}
