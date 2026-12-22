package vm

import "github.com/i2y/orochi/internal/bytecode"

// The generic operations of framed compiled code: what the interpreter does
// for an instruction whose operands compiled code knows nothing about, or
// that it has no code of its own for. See aotrt, ops.go, for what the caller
// has written before a call and may read after it.
//
// orochi: none of this is CPython's.

// AOTGoOn reports whether framed code may go on after an operation that can
// have run Python code; see aotrt.GoOn.
func AOTGoOn(ts *ThreadState, frame *AOTFrame) bool {
	return !AOTNoEntry(ts) && !aotLocalsWritten(frame)
}

// AOTExec runs the straight-line instruction at pc; see aotrt.Exec.
func AOTExec(ts *ThreadState, frame *AOTFrame, pc int) bool { panic("not yet") }

// AOTBinaryOp is A = B op C with the operands a and b.
func AOTBinaryOp(ts *ThreadState, frame *AOTFrame, pc int, op bytecode.Op, a, b Value) Value {
	panic("not yet")
}

// AOTUnaryOp is A = op B with the operand v.
func AOTUnaryOp(ts *ThreadState, frame *AOTFrame, pc int, op bytecode.Op, v Value) Value {
	panic("not yet")
}

// AOTCompare is the comparison op (Py_LT, ...) of a and b.
func AOTCompare(ts *ThreadState, frame *AOTFrame, pc, op int, a, b Value) Value { panic("not yet") }

// AOTContains is item in container: 1, 0, or -1 with an exception set.
func AOTContains(ts *ThreadState, frame *AOTFrame, pc int, item, container Value) int {
	panic("not yet")
}

// AOTTruth is bool(v): 1, 0, or -1 with an exception set.
func AOTTruth(ts *ThreadState, frame *AOTFrame, pc int, v Value) int { panic("not yet") }

// AOTGetItem is obj[key].
func AOTGetItem(ts *ThreadState, frame *AOTFrame, pc int, obj, key Value) Value { panic("not yet") }

// AOTStoreItem is obj[key] = v.
func AOTStoreItem(ts *ThreadState, frame *AOTFrame, pc int, obj, key, v Value) bool {
	panic("not yet")
}

// AOTDeleteItem is del obj[key].
func AOTDeleteItem(ts *ThreadState, frame *AOTFrame, pc int, obj, key Value) bool {
	panic("not yet")
}

// AOTGetSlice is obj[start:stop].
func AOTGetSlice(ts *ThreadState, frame *AOTFrame, pc int, obj, start, stop Value) Value {
	panic("not yet")
}

// AOTStoreSlice is obj[start:stop] = v.
func AOTStoreSlice(ts *ThreadState, frame *AOTFrame, pc int, obj, start, stop, v Value) bool {
	panic("not yet")
}

// AOTLoadAttr is the LOAD_ATTR at pc of the object obj.
func AOTLoadAttr(ts *ThreadState, frame *AOTFrame, pc int, obj Value) Value { panic("not yet") }

// AOTLoadMethod is the LOAD_ATTR with the method flag at pc of the object
// obj.
func AOTLoadMethod(ts *ThreadState, frame *AOTFrame, pc int, obj Value) (meth, self Value) {
	panic("not yet")
}

// AOTStoreAttr is the STORE_ATTR at pc of the value v on the object obj.
func AOTStoreAttr(ts *ThreadState, frame *AOTFrame, pc int, obj, v Value) bool { panic("not yet") }

// AOTDeleteAttr is the DELETE_ATTR at pc on the object obj.
func AOTDeleteAttr(ts *ThreadState, frame *AOTFrame, pc int, obj Value) bool { panic("not yet") }

// AOTGetGlobal is the LOAD_GLOBAL at pc.
func AOTGetGlobal(ts *ThreadState, frame *AOTFrame, pc int) Value { panic("not yet") }

// AOTStoreGlobal is the STORE_GLOBAL at pc of the value v.
func AOTStoreGlobal(ts *ThreadState, frame *AOTFrame, pc int, v Value) bool { panic("not yet") }

// AOTLoadName is the LOAD_NAME at pc.
func AOTLoadName(ts *ThreadState, frame *AOTFrame, pc int) Value { panic("not yet") }

// AOTStoreName is the STORE_NAME at pc of the value v.
func AOTStoreName(ts *ThreadState, frame *AOTFrame, pc int, v Value) bool { panic("not yet") }

// AOTNameRef is the place of the value of the name of the instruction at pc
// in the dict that holds it; see aotrt.NameRef.
func AOTNameRef(ts *ThreadState, frame *AOTFrame, pc int) *Value { panic("not yet") }

// AOTCellValue is the contents of the cell in register reg.
func AOTCellValue(frame *AOTFrame, reg int) Value { panic("not yet") }

// AOTSetCell sets the contents of the cell in register reg.
func AOTSetCell(frame *AOTFrame, reg int, v Value) { panic("not yet") }

// AOTCall is the CALL at pc.
func AOTCall(ts *ThreadState, frame *AOTFrame, pc int) Value { panic("not yet") }

// AOTCallKw is the CALL_KW at pc.
func AOTCallKw(ts *ThreadState, frame *AOTFrame, pc int) Value { panic("not yet") }

// AOTCallEx is the CALL_FUNCTION_EX at pc.
func AOTCallEx(ts *ThreadState, frame *AOTFrame, pc int) Value { panic("not yet") }

// AOTGetIter is iter(v).
func AOTGetIter(ts *ThreadState, frame *AOTFrame, pc int, v Value) Value { panic("not yet") }

// AOTIterNext is the step of the FOR_ITER at pc of the iterator it.
func AOTIterNext(ts *ThreadState, frame *AOTFrame, pc int, it Value) (v Value, raised bool) {
	panic("not yet")
}

// AOTBuildSet is the set of items.
func AOTBuildSet(ts *ThreadState, frame *AOTFrame, pc int, items ...Value) Value { panic("not yet") }

// AOTBuildMap is the dict of items: a key, its value, the next key ...
func AOTBuildMap(ts *ThreadState, frame *AOTFrame, pc int, items ...Value) Value { panic("not yet") }

// AOTBuildString is the concatenation of the strs items.
func AOTBuildString(ts *ThreadState, frame *AOTFrame, pc int, items ...Value) Value {
	panic("not yet")
}

// AOTBuildSlice is slice(start, stop, step).
func AOTBuildSlice(start, stop, step Value) Value { panic("not yet") }

// AOTListAppend is LIST_APPEND.
func AOTListAppend(ts *ThreadState, list, v Value) { panic("not yet") }

// AOTSetAdd is SET_ADD.
func AOTSetAdd(ts *ThreadState, frame *AOTFrame, pc int, set, v Value) bool { panic("not yet") }

// AOTMapAdd is MAP_ADD.
func AOTMapAdd(ts *ThreadState, frame *AOTFrame, pc int, dict, key, v Value) bool { panic("not yet") }

// AOTFormatSimple is FORMAT_SIMPLE.
func AOTFormatSimple(ts *ThreadState, frame *AOTFrame, pc int, v Value) Value { panic("not yet") }

// AOTFormatWithSpec is FORMAT_WITH_SPEC.
func AOTFormatWithSpec(ts *ThreadState, frame *AOTFrame, pc int, v, spec Value) Value {
	panic("not yet")
}

// AOTUnpack is the UNPACK_SEQUENCE at pc of v.
func AOTUnpack(ts *ThreadState, frame *AOTFrame, pc int, v Value) bool { panic("not yet") }

// AOTLoadConst is item i of co_consts of the frame's code.
func AOTLoadConst(frame *AOTFrame, i int) Value { return asCode(frame.fExecutable).coConsts.ObItem[i] }
