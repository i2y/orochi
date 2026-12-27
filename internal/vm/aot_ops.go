package vm

import (
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// The generic operations of framed compiled code: what the interpreter does
// for an instruction whose operands compiled code knows nothing about, or
// that it has no code of its own for. See aotrt, ops.go, for what the caller
// has written before a call and may read after it. Each of them does what the
// case of its instruction in _PyEval_EvalFrameDefault does (ceval_loop.go),
// with the inline cache of the instruction, and without the events of
// monitoring, which keep compiled code out.
//
// The count of the C recursion is one more in compiled code than in the
// interpreter at the same point (aot.go). An operation that calls what counts
// C calls or runs Python code has the interpreter's count while it does
// (cRecursionRemaining--). A function that the interpreter would run in its
// own loop (a call, a property, __getitem__, a generator) runs in an
// evaluation of its own here, which counts one itself: there the counts are
// equal without that.
//
// orochi: none of this is CPython's.

// AOTGoOn reports whether framed code may go on after an operation that can
// have run Python code; see aotrt.GoOn.
func AOTGoOn(ts *ThreadState, frame *AOTFrame) bool {
	return !AOTNoEntry(ts) && !aotLocalsWritten(frame)
}

// aotEval runs newFrame, which a push has made the current frame, with its
// recursion counted, and returns its result.
func aotEval(ts *ThreadState, newFrame *_PyInterpreterFrame) Value {
	// _PyEval_EvalFrame links the frame and counts its recursion again.
	ts.currentFrame = newFrame.previous
	_Py_LeaveRecursiveCallPy(ts)
	return _PyEval_EvalFrame(ts, newFrame, false)
}

// AOTBinaryOp is A = B op C with the operands a and b.
func AOTBinaryOp(ts *ThreadState, frame *AOTFrame, pc int, op bytecode.Op, a, b Value) Value {
	if a.O == floatObject && b.O == floatObject && a.inlineFloat() != a.inlineFloat() && b.inlineFloat() != b.inlineFloat() {
		if res := aotNaNs(ts, op, a, b); !res.IsNULL() {
			return res
		}
	}
	ts.cRecursionRemaining--
	res, handled := quietBinaryOp(ts, op, a, b)
	if !handled {
		res = binaryOps[op-bytecode.OpAdd](ts, a, b)
	}
	ts.cRecursionRemaining++
	return res
}

// aotNaNs is a op b for two NaNs. Which of them the result is depends on the
// order in which the machine code has them, so the interpreter's own loop
// does the operation, in a code of its own. It returns NULL when that leaves
// the operation to the driver.
func aotNaNs(ts *ThreadState, op bytecode.Op, a, b Value) Value {
	code := &PyCodeObject{codeRare: &noCodeRare, coFramesize: 2, code: []bytecode.Instr{{Op: op, A: 0, B: 0, C: 1}, {Op: opStartAOT}}}
	regs := []Value{a, b}
	if _, pc, _ := evalFast(ts, &_PyInterpreterFrame{fExecutable: code.value().O}, 0, regs); pc != 2 {
		return NULL
	}
	return regs[0]
}

// AOTUnaryOp is A = op B with the operand v.
func AOTUnaryOp(ts *ThreadState, frame *AOTFrame, pc int, op bytecode.Op, v Value) Value {
	ts.cRecursionRemaining--
	var res Value
	switch op {
	case bytecode.OpNegative:
		res = PyNumber_Negative(ts, v)
	case bytecode.OpPositive:
		res = PyNumber_Positive(ts, v)
	default:
		res = PyNumber_Invert(ts, v)
	}
	ts.cRecursionRemaining++
	return res
}

// AOTCompare is the comparison op (Py_LT, ...) of a and b.
func AOTCompare(ts *ThreadState, frame *AOTFrame, pc, op int, a, b Value) Value {
	ts.cRecursionRemaining--
	res := richCompareSlow(ts, a, b, op)
	ts.cRecursionRemaining++
	return res
}

// AOTContains is item in container: 1, 0, or -1 with an exception set.
func AOTContains(ts *ThreadState, frame *AOTFrame, pc int, item, container Value) int {
	ts.cRecursionRemaining--
	res, handled := quietContains(ts, item, container)
	if !handled {
		res = PySequence_Contains(ts, container, item)
	}
	ts.cRecursionRemaining++
	return res
}

// AOTTruth is bool(v): 1, 0, or -1 with an exception set.
func AOTTruth(ts *ThreadState, frame *AOTFrame, pc int, v Value) int {
	if truth, ok := AOTQuickTruth(v); ok {
		if truth {
			return 1
		}
		return 0
	}
	ts.cRecursionRemaining--
	res := PyObject_IsTrue(ts, v)
	ts.cRecursionRemaining++
	return res
}

// AOTGetItem is obj[key].
func AOTGetItem(ts *ThreadState, frame *AOTFrame, pc int, obj, key Value) Value {
	tp := Py_TYPE(obj)
	if key.isSmallInt() && tp == &PyList_Type {
		items := asList(obj).ObItem
		i := int(key.smallInt())
		if i < 0 {
			i += len(items)
		}
		if uint(i) < uint(len(items)) {
			return items[i]
		}
	}
	if tp.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
		code := cast[PyCodeObject](frame.fExecutable)
		c := cacheAt(code, pc)
		if c.kind == cacheGetItemPy && attrCacheTypeValid(c, tp) {
			// BINARY_OP_SUBSCR_GETITEM
			fn := asFunction(c.value.get())
			if c.entry.is(unsafe.Pointer(fn.funcCode)) && pushPythonInlineFrame(ts, frame, fn, obj, key) {
				return aotEval(ts, ts.currentFrame)
			}
		}
		fillGetItemCache(ts, c, obj, code, pc)
	}
	ts.cRecursionRemaining--
	res, handled := quietGetItem(ts, obj, key)
	if !handled {
		res = PyObject_GetItem(ts, obj, key)
	}
	ts.cRecursionRemaining++
	return res
}

// AOTStoreItem is obj[key] = v.
func AOTStoreItem(ts *ThreadState, frame *AOTFrame, pc int, obj, key, v Value) bool {
	if key.isSmallInt() && Py_TYPE(obj) == &PyList_Type {
		items := asList(obj).ObItem
		i := int(key.smallInt())
		if i < 0 {
			i += len(items)
		}
		if uint(i) < uint(len(items)) {
			items[i] = v
			return true
		}
	}
	ts.cRecursionRemaining--
	err, handled := quietSetItem(ts, obj, key, v)
	if !handled {
		err = PyObject_SetItem(ts, obj, key, v)
	}
	ts.cRecursionRemaining++
	return err == 0
}

// AOTDeleteItem is del obj[key].
func AOTDeleteItem(ts *ThreadState, frame *AOTFrame, pc int, obj, key Value) bool {
	ts.cRecursionRemaining--
	err, handled := quietSetItem(ts, obj, key, NULL)
	if !handled {
		err = PyObject_DelItem(ts, obj, key)
	}
	ts.cRecursionRemaining++
	return err == 0
}

// AOTGetSlice is obj[start:stop].
func AOTGetSlice(ts *ThreadState, frame *AOTFrame, pc int, obj, start, stop Value) Value {
	if Py_TYPE(obj) == &PyList_Type {
		if si, so, ok := smallSliceBounds(start, stop); ok {
			return list_slice_wrap(ts, asList(obj), si, so, 1)
		}
	}
	slice := PySlice_New(start, stop, NULL)
	if slice.IsNULL() {
		return NULL
	}
	ts.cRecursionRemaining--
	res, handled := quietGetItem(ts, obj, slice)
	if !handled {
		res = PyObject_GetItem(ts, obj, slice)
	}
	ts.cRecursionRemaining++
	return res
}

// AOTStoreSlice is obj[start:stop] = v.
func AOTStoreSlice(ts *ThreadState, frame *AOTFrame, pc int, obj, start, stop, v Value) bool {
	if Py_TYPE(obj) == &PyList_Type && (Py_TYPE(v) == &PyList_Type || Py_TYPE(v) == &PyTuple_Type) {
		if si, so, ok := smallSliceBounds(start, stop); ok {
			l := asList(obj)
			PySlice_AdjustIndices(len(l.ObItem), &si, &so, 1)
			return list_ass_slice(ts, l, si, so, v) == 0
		}
	}
	slice := PySlice_New(start, stop, NULL)
	if slice.IsNULL() {
		return false
	}
	return AOTStoreItem(ts, frame, pc, obj, slice, v)
}

// AOTLoadAttr is the LOAD_ATTR at pc of the object obj.
func AOTLoadAttr(ts *ThreadState, frame *AOTFrame, pc int, obj Value) Value {
	code := cast[PyCodeObject](frame.fExecutable)
	c := cacheAt(code, pc)
	tp := Py_TYPE(obj)
	for i := -1; i < 3; i++ {
		ce := c
		if i >= 0 {
			if !c.polymorphic {
				break
			}
			ce = &c.poly().entries[i]
		}
		if ce.kind != cacheAttrInstance && ce.kind != cacheAttrProperty || !attrCacheTypeValid(ce, tp) {
			continue
		}
		ext, ok := attrCacheShape(ce, obj)
		if !ok {
			continue
		}
		if ce.kind == cacheAttrInstance {
			if ext != nil && uint(ce.index) < uint(len(ext.shapeValues)) {
				return ext.shapeValues[ce.index]
			}
			continue
		}
		// LOAD_ATTR_PROPERTY
		fn := asFunction(ce.value.get())
		if ce.entry.is(unsafe.Pointer(fn.funcCode)) && pushPythonInlineFrame(ts, frame, fn, obj, NULL) {
			return aotEval(ts, ts.currentFrame)
		}
	}
	ts.cRecursionRemaining--
	res := loadAttrWithCache(ts, obj, asStr(code.nameAt(int(code.code[pc].C))), c, code, pc)
	ts.cRecursionRemaining++
	return res
}

// AOTLoadMethod is the LOAD_ATTR with the method flag at pc of the object
// obj.
func AOTLoadMethod(ts *ThreadState, frame *AOTFrame, pc int, obj Value) (meth, self Value) {
	code := cast[PyCodeObject](frame.fExecutable)
	c := cacheAt(code, pc)
	if c.kind == cacheAttrMethod && attrCacheTypeValid(c, Py_TYPE(obj)) {
		if _, ok := attrCacheShape(c, obj); ok {
			return c.value.get(), obj
		}
	}
	ts.cRecursionRemaining--
	isMeth := loadMethodWithCache(ts, obj, asStr(code.nameAt(int(code.code[pc].C))), c, &meth, code, pc)
	ts.cRecursionRemaining++
	if isMeth != 0 {
		// We can bypass temporary bound method object.
		return meth, obj
	}
	return meth, NULL
}

// AOTStoreAttr is the STORE_ATTR at pc of the value v on the object obj.
func AOTStoreAttr(ts *ThreadState, frame *AOTFrame, pc int, obj, v Value) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	ts.cRecursionRemaining--
	err := storeAttrWithCache(ts, obj, asStr(code.nameAt(int(code.code[pc].B))), v, code, pc)
	ts.cRecursionRemaining++
	return err == 0
}

// AOTDeleteAttr is the DELETE_ATTR at pc on the object obj.
func AOTDeleteAttr(ts *ThreadState, frame *AOTFrame, pc int, obj Value) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	ts.cRecursionRemaining--
	err := PyObject_DelAttr(ts, obj, code.nameAt(int(code.code[pc].B)))
	ts.cRecursionRemaining++
	return err == 0
}

// AOTGetGlobal is the LOAD_GLOBAL at pc.
func AOTGetGlobal(ts *ThreadState, frame *AOTFrame, pc int) Value {
	code := cast[PyCodeObject](frame.fExecutable)
	ts.cRecursionRemaining--
	res := loadGlobalWithCache(ts, frame.fGlobals, frame.fBuiltins, code.nameAt(int(code.code[pc].B)), cacheAt(code, pc), code, pc)
	ts.cRecursionRemaining++
	return res
}

// AOTStoreGlobal is the STORE_GLOBAL at pc of the value v.
func AOTStoreGlobal(ts *ThreadState, frame *AOTFrame, pc int, v Value) bool {
	code := cast[PyCodeObject](frame.fExecutable)
	ts.cRecursionRemaining--
	err := storeDictWithCache(ts, frame.fGlobals, code.nameAt(int(code.code[pc].B)), v, cacheAt(code, pc))
	ts.cRecursionRemaining++
	return err == 0
}

// aotLocalsAreGlobals reports whether the locals of frame are its globals, in
// an exact dict: the code of a module.
func aotLocalsAreGlobals(frame *AOTFrame) bool {
	return frame.fGlobals != nil && frame.fLocals == &frame.fGlobals.Object && PyDict_CheckExact(objectValue(frame.fLocals))
}

// AOTLoadName is the LOAD_NAME at pc.
func AOTLoadName(ts *ThreadState, frame *AOTFrame, pc int) Value {
	if aotLocalsAreGlobals(frame) {
		return AOTGetGlobal(ts, frame, pc)
	}
	code := cast[PyCodeObject](frame.fExecutable)
	ts.cRecursionRemaining--
	res := _PyEval_LoadName(ts, frame, asStr(code.nameAt(int(code.code[pc].B))))
	ts.cRecursionRemaining++
	return res
}

// AOTStoreName is the STORE_NAME at pc of the value v.
func AOTStoreName(ts *ThreadState, frame *AOTFrame, pc int, v Value) bool {
	if aotLocalsAreGlobals(frame) {
		return AOTStoreGlobal(ts, frame, pc, v)
	}
	code := cast[PyCodeObject](frame.fExecutable)
	name := code.nameAt(int(code.code[pc].B))
	if frame.fLocals == nil {
		PyErr_Format(ts, PyExc_SystemError, "no locals found when storing %R", name)
		return false
	}
	ts.cRecursionRemaining--
	err := PyObject_SetItem(ts, objectValue(frame.fLocals), name, v)
	ts.cRecursionRemaining++
	return err == 0
}

// AOTNameRef is the place of the value of the name of the instruction at pc
// in the dict that holds it; see aotrt.NameRef.
func AOTNameRef(ts *ThreadState, frame *AOTFrame, pc int) *Value {
	code := cast[PyCodeObject](frame.fExecutable)
	in := &code.code[pc]
	mp := frame.fGlobals
	if mp == nil || !PyDict_CheckExact(mp.value()) || !DK_IS_UNICODE(mp.maKeys) ||
		(in.Op.Base() == bytecode.OpLoadName || in.Op == bytecode.OpStoreName) && frame.fLocals != &mp.Object {
		return nil
	}
	name := code.nameAt(int(in.B))
	loads := in.Op.Base() == bytecode.OpLoadName || in.Op.Base() == bytecode.OpLoadGlobal
	// The cache of the instruction has the entry. Where this function has
	// filled that of a store, code may also write the entry: a name whose value
	// compiled code comes to depend on moves the table of the dict
	// (aotEnv.watch).
	c := cacheAt(code, pc)
	if c.kind == cacheGlobal && (loads || c.auxVersion == cacheGlobalStores) && cacheGlobalsIs(c, mp) {
		if v, ok := dictEntryCacheHit(mp, c.shapeOrBuiltins, cacheDictEntry(c), name); ok && !Py_IS_TYPE(v, &PyLazyImport_Type) {
			return &cacheDictEntry(c).meValue
		}
	}
	entry, ok := dictEntryForStr(ts, mp, name)
	if !ok || entry.meValue.IsNULL() || PyLazyImport_CheckExact(entry.meValue) || !loads && mp.maOwner != nil && !mp.maOwner.mayCacheStore(name) {
		return nil
	}
	if c.kind == cacheEmpty || c.kind == cacheGlobal {
		dictWatchLazy(mp)
		// With the name, as loadGlobalWithCache has it: the interpreter takes
		// the entry where its key is this one, and that of a deleted variable
		// is NULL.
		c.publishStrong(unsafe.Pointer(mp), unsafe.Pointer(entry), name)
		c.shapeOrBuiltins = unsafe.Pointer(mp.maKeys)
		c.version = 0
		c.auxVersion = 0
		if !loads {
			c.auxVersion = cacheGlobalStores
		}
		c.index = 0
		c.kind = cacheGlobal
	}
	return &entry.meValue
}

// cacheGlobalStores is the auxVersion of a cacheGlobal entry that AOTNameRef
// has filled for a store.
const cacheGlobalStores = 1

// AOTCellValue is the contents of the cell in register reg.
func AOTCellValue(frame *AOTFrame, reg int) Value {
	return PyCell_GetRef(asCell(frame.localsplus[reg]))
}

// AOTSetCell sets the contents of the cell in register reg.
func AOTSetCell(frame *AOTFrame, reg int, v Value) { PyCell_SET(asCell(frame.localsplus[reg]), v) }

// AOTLoadConst is item i of co_consts of the frame's code.
func AOTLoadConst(frame *AOTFrame, i int) Value {
	return cast[PyCodeObject](frame.fExecutable).coConsts.ObItem[i]
}

// AOTGetIter is iter(v).
func AOTGetIter(ts *ThreadState, frame *AOTFrame, pc int, v Value) Value {
	ts.cRecursionRemaining--
	res := PyObject_GetIter(ts, v)
	ts.cRecursionRemaining++
	return res
}

// AOTIterNext is the step of the FOR_ITER at pc of the iterator it.
func AOTIterNext(ts *ThreadState, frame *AOTFrame, pc int, it Value) (v Value, raised bool) {
	tp := Py_TYPE(it)
	switch {
	case tp == &PyListIter_Type:
		li := cast[_PyListIterObject](it.O)
		if li.itIndex < 0 {
			return NULL, false
		}
		if !valid_index(li.itIndex, len(li.itSeq.ObItem)) {
			li.itIndex = -1
			li.itSeq = nil
			return NULL, false
		}
		li.itIndex++
		return li.itSeq.ObItem[li.itIndex-1], false
	case tp == &PyRangeIter_Type:
		r := cast[_PyRangeIterObject](it.O)
		if r.len <= 0 {
			return NULL, false
		}
		start := r.start
		r.start += r.step
		r.len--
		return MakeInt(start), false
	case tp.fastIter == fastIterGen:
		// The interpreter runs the frame of the generator in its loop.
		v = tp.TpIternext(ts, it)
	default:
		ts.cRecursionRemaining--
		var handled bool
		if v, handled = quietIterNext(ts, it); !handled {
			if next := tp.TpIternext; next != nil {
				v = next(ts, it)
			} else {
				PyErr_Format(ts, PyExc_TypeError, "'%.100s' object is not an iterator", tp.TpName)
			}
		}
		ts.cRecursionRemaining++
	}
	if v.IsNULL() && PyErr_Occurred(ts) != nil {
		if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
			return NULL, true
		}
		PyErr_Clear(ts)
	}
	return v, false
}

// AOTBuildSet is the set of items.
func AOTBuildSet(ts *ThreadState, frame *AOTFrame, pc int, items ...Value) Value {
	set := PySet_New(ts, NULL)
	if set.IsNULL() {
		return NULL
	}
	ts.cRecursionRemaining--
	for _, item := range items {
		if set_add_key(ts, asSet(set), item) != 0 {
			set = NULL
			break
		}
	}
	ts.cRecursionRemaining++
	return set
}

// AOTBuildMap is the dict of items: a key, its value, the next key ...
func AOTBuildMap(ts *ThreadState, frame *AOTFrame, pc int, items ...Value) Value {
	d := PyDict_New()
	ts.cRecursionRemaining--
	for i := 0; i < len(items); i += 2 {
		if PyDict_SetItem(ts, d, items[i], items[i+1]) != 0 {
			d = NULL
			break
		}
	}
	ts.cRecursionRemaining++
	return d
}

// AOTBuildString is the concatenation of the strs items.
func AOTBuildString(ts *ThreadState, frame *AOTFrame, pc int, items ...Value) Value {
	return _PyUnicode_JoinArray(ts, unicode_empty.value(), items)
}

// AOTBuildSlice is slice(start, stop, step).
func AOTBuildSlice(start, stop, step Value) Value { return PySlice_New(start, stop, step) }

// AOTListAppend is LIST_APPEND, or false with nothing done.
func AOTListAppend(ts *ThreadState, list, v Value) bool { return AOTListPush(ts, list, v) }

// AOTSetAdd is SET_ADD.
func AOTSetAdd(ts *ThreadState, frame *AOTFrame, pc int, set, v Value) bool {
	// gh-154902: user code can rebind __conditional_annotations__
	if !PySet_CheckExact(set) {
		PyErr_Format(ts, PyExc_TypeError, "'%T' object is not a set", set)
		return false
	}
	ts.cRecursionRemaining--
	err := set_add_key(ts, asSet(set), v)
	ts.cRecursionRemaining++
	return err == 0
}

// AOTMapAdd is MAP_ADD.
func AOTMapAdd(ts *ThreadState, frame *AOTFrame, pc int, dict, key, v Value) bool {
	ts.cRecursionRemaining--
	err := PyDict_SetItem(ts, dict, key, v)
	ts.cRecursionRemaining++
	return err == 0
}

// AOTFormatSimple is FORMAT_SIMPLE.
func AOTFormatSimple(ts *ThreadState, frame *AOTFrame, pc int, v Value) Value {
	if PyUnicode_CheckExact(v) {
		return v
	}
	if PyLong_CheckExact(v) {
		return long_to_decimal_string(ts, v)
	}
	return AOTFormatWithSpec(ts, frame, pc, v, NULL)
}

// AOTFormatWithSpec is FORMAT_WITH_SPEC.
func AOTFormatWithSpec(ts *ThreadState, frame *AOTFrame, pc int, v, spec Value) Value {
	ts.cRecursionRemaining--
	res := PyObject_Format(ts, v, spec)
	ts.cRecursionRemaining++
	return res
}

// AOTUnpack is the UNPACK_SEQUENCE at pc of v.
func AOTUnpack(ts *ThreadState, frame *AOTFrame, pc int, v Value) bool {
	in := &cast[PyCodeObject](frame.fExecutable).code[pc]
	n := int(in.C)
	out := frame.localsplus[in.A : int(in.A)+n]
	if items, ok := tupleOrListItems(v); ok && len(items) == n {
		copy(out, items)
		return true
	}
	ts.cRecursionRemaining--
	ok := _PyEval_UnpackIterable(ts, v, n, -1, out) != 0
	ts.cRecursionRemaining++
	return ok
}
