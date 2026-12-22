package vm

import "github.com/i2y/orochi/internal/bytecode"

// Operators of instances in compiled code. In a + b, -a or a == b the
// interpreter calls the special method that the class of a has (or that of b,
// when a is an int or another object whose own operation does not know b).
// Where that is a compiled function, compiled code calls it directly.
//
// Three things are not those of another call. The class of the right operand
// goes first when it is a subclass of the left one's: then the interpreter does
// the operation (AOTPlainRight). A method that returns NotImplemented leaves the
// operation to the other operand (AOTOperatorResult). And the interpreter runs
// the method in a call of its loop from C code, which counts the C recursion:
// compiled code with a frame counts it too, and frameless code does it only
// where the count is far from its end (AOTMayOperate).

// aotLevels is how often the interpreter counts the C recursion between the
// operator op and the code of the method: for the frame of the method, and in a
// comparison for PyObject_RichCompare too.
func aotLevels(op bytecode.Op) int {
	if _, ok := aotRichOp(op); ok {
		return 2
	}
	return 1
}

// aotRichOp returns the comparison op as PyObject_RichCompare takes it.
func aotRichOp(op bytecode.Op) (int, bool) {
	switch op {
	case bytecode.OpLt:
		return Py_LT, true
	case bytecode.OpLe:
		return Py_LE, true
	case bytecode.OpEq:
		return Py_EQ, true
	case bytecode.OpNe:
		return Py_NE, true
	case bytecode.OpGt:
		return Py_GT, true
	case bytecode.OpGe:
		return Py_GE, true
	}
	return 0, false
}

// AOTPlainRight reports whether the interpreter asks the class of a, the left
// operand, first; see aotrt.PlainRight.
func AOTPlainRight(a, b Value) bool {
	left, right := Py_TYPE(a), Py_TYPE(b)
	return left == right || !PyType_IsSubtype(right, left)
}

// AOTMayOperate reports whether code whose room is room can call the method of
// an operator; see aotrt.MayOperate. Each frameless call that is running can be
// one of an operator, for which the interpreter would have counted up to two.
func AOTMayOperate(ts *ThreadState, room int) bool {
	return ts.cRecursionRemaining > 2*(AOTRoom(ts)-room)+32
}

// AOTEnterOperator counts the C recursion of the operator op, whose method runs
// next; see aotrt.EnterOperator.
func AOTEnterOperator(ts *ThreadState, op bytecode.Op) { ts.cRecursionRemaining -= aotLevels(op) }

// AOTOperatorResult ends AOTEnterOperator: r is what the method returned. It is
// the result of the operator op of a and b, unless it is NotImplemented; see
// aotrt.OperatorResult.
//
// A method that changes the class of an operand and then returns NotImplemented
// is the one case that is not exact: the rest of the operation goes by the new
// class.
func AOTOperatorResult(ts *ThreadState, op bytecode.Op, a, b, r Value) Value {
	ts.cRecursionRemaining += aotLevels(op)
	if !Is(r, Py_NotImplemented) || op == bytecode.OpNegative || op == bytecode.OpInvert {
		return r
	}
	// The interpreter's own operation, in which the slot function that comes to
	// the call of the method takes the answer for given (aotOperatorDone).
	if ts.aotRec == nil {
		ts.aotRec = new(AOTRec)
	}
	ts.aotRec.operatorDone = a
	if Py_TYPE(a).TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		ts.aotRec.operatorDone = b // it was the reflected method
	}
	ts.cRecursionRemaining--
	if rich, ok := aotRichOp(op); ok {
		r = PyObject_RichCompare(ts, a, b, rich)
	} else {
		r = binaryOps[op-bytecode.OpAdd](ts, a, b)
	}
	ts.cRecursionRemaining++
	ts.aotRec.operatorDone = NULL
	return r
}

// AOTIsNotImplemented reports whether v is NotImplemented.
func AOTIsNotImplemented(v Value) bool { return Is(v, Py_NotImplemented) }

// aotOperatorDone reports whether the method of obj that a slot function is
// about to call has returned NotImplemented to compiled code already. It is so
// for the first method of the operation at most.
func aotOperatorDone(ts *ThreadState, obj Value) bool {
	if ts.aotRec == nil || ts.aotRec.operatorDone.IsNULL() {
		return false
	}
	done := ts.aotRec.operatorDone
	ts.aotRec.operatorDone = NULL
	return Is(done, obj)
}

// Operator says that the callee of the call is the method of the operator op of
// a and b.
func (r *AOTRec) Operator(op bytecode.Op, a, b Value) {
	rec := &r.recs[len(r.recs)-1]
	rec.op, rec.a, rec.b = op, a, b
}

// enter counts what the interpreter counts before the callee of the call runs.
func (rec *aotRecord) enter(ts *ThreadState) {
	if rec.op != 0 {
		AOTEnterOperator(ts, rec.op)
	}
}

// result returns the result of the call, of which res is what the callee
// returned, or NULL with an exception set.
func (rec *aotRecord) result(ts *ThreadState, res Value) Value {
	if rec.op != 0 {
		return AOTOperatorResult(ts, rec.op, rec.a, rec.b, res)
	}
	return aotInitResult(ts, rec.init, res)
}
