// The iterators of for loops. orochi: this has no counterpart in CPython.
//
// The iterator that GET_ITER makes for the FOR_ITER after it is in one register,
// which nothing but this FOR_ITER reads. C frees it at the end of the loop; here
// the loop gives it back (ThreadState.loopIters) when it is exhausted, and the
// next loop over an object of the same kind takes it. A loop that ends in another
// way leaves its iterator to the collector. The flag loop of an iterator says that
// it is one of these: an iterator that Python code can have is never given back.
//
// An iterator that was given back refers to nothing.

package vm

import "github.com/i2y/orochi/internal/bytecode"

// loopIters has at most one exhausted loop iterator of each kind.
type loopIters struct {
	list  *_PyListIterObject
	tuple *_PyTupleIterObject
	rng   *_PyRangeIterObject
	dict  *dictiterobject
	set   *setiterobject
}

// loopIter is PyObject_GetIter for the FOR_ITER that follows.
func loopIter(ts *ThreadState, seq Value) Value {
	spare := &ts.loopIters
	var dict *DictObject
	var itertype *TypeObject
	switch Py_TYPE(seq) {
	case &PyList_Type:
		it := spare.list
		if it == nil {
			it = &_PyListIterObject{Object: Object{ObType: &PyListIter_Type}, loop: true}
		} else {
			spare.list = nil
		}
		it.itIndex = 0
		it.itSeq = asList(seq)
		return valueOf(it)
	case &PyTuple_Type:
		it := spare.tuple
		if it == nil {
			it = &_PyTupleIterObject{Object: Object{ObType: &PyTupleIter_Type}, loop: true}
		} else {
			spare.tuple = nil
		}
		it.itIndex = 0
		it.itSeq = asTuple(seq)
		return valueOf(it)
	case &PyRange_Type:
		start, step, length, ok := range_iter_fields(ts, seq)
		if !ok {
			return range_iter(ts, seq)
		}
		return loopRangeIter(ts, start, step, length)
	case &PyRangeIter_Type:
		return seq
	case &PySet_Type, &PyFrozenSet_Type:
		it := spare.set
		if it == nil {
			it = &setiterobject{Object: Object{ObType: &PySetIter_Type}, loop: true}
		} else {
			spare.set = nil
		}
		it.siSet = asSet(seq)
		it.siUsed = it.siSet.used
		it.siPos = 0
		it.len = it.siUsed
		return valueOf(it)
	case &PyDict_Type:
		dict, itertype = asDict(seq), &PyDictIterKey_Type
	case &PyDictKeys_Type:
		dict, itertype = cast[_PyDictViewObject](seq.O).dvDict, &PyDictIterKey_Type
	case &PyDictValues_Type:
		dict, itertype = cast[_PyDictViewObject](seq.O).dvDict, &PyDictIterValue_Type
	case &PyDictItems_Type:
		dict, itertype = cast[_PyDictViewObject](seq.O).dvDict, &PyDictIterItem_Type
	}
	if dict == nil {
		return PyObject_GetIter(ts, seq)
	}
	it := spare.dict
	if it == nil {
		it = &dictiterobject{loop: true}
	} else {
		spare.dict = nil
	}
	it.Object.ObType = itertype
	it.diDict = dict
	it.diUsed = dict.maUsed
	it.diPos = 0
	it.len = dict.maUsed
	return valueOf(it)
}

func loopRangeIter(ts *ThreadState, start, step, length int64) Value {
	it := ts.loopIters.rng
	if it == nil {
		it = &_PyRangeIterObject{Object: Object{ObType: &PyRangeIter_Type}, loop: true}
	} else {
		ts.loopIters.rng = nil
	}
	it.start, it.step, it.len = start, step, length
	return valueOf(it)
}

// loopRange returns the iterator of range(*args) when the call at pc of instrs,
// whose result goes to the register dst, is the iterable of a for loop, so that
// nothing sees the range. It returns NULL when it is not, and for other args than
// one or two ints of an ordinary size.
func loopRange(ts *ThreadState, instrs []bytecode.Instr, pc int, dst int32, args []Value) Value {
	if pc+2 >= len(instrs) || len(args) == 0 || len(args) > 2 {
		return NULL
	}
	get, step := &instrs[pc+1], &instrs[pc+2]
	if get.Op != bytecode.OpGetIter || get.A != dst || get.B != dst || step.Op.Base() != bytecode.OpForIter || step.B != dst {
		return NULL
	}
	var start int64
	last := args[len(args)-1]
	if !last.isSmallInt() {
		return NULL
	}
	stop := last.smallInt()
	if len(args) == 2 {
		if !args[0].isSmallInt() {
			return NULL
		}
		start = args[0].smallInt()
	}
	const limit = 1 << 62
	if start < -limit || start > limit || stop < -limit || stop > limit {
		return NULL
	}
	return loopRangeIter(ts, start, 1, max(0, stop-start))
}

// loopIterShown makes v, if it is the iterator of a loop, one that is not given
// back: Python code gets it from gc.get_referents.
func loopIterShown(v Value) {
	switch Py_TYPE(v) {
	case &PyListIter_Type:
		cast[_PyListIterObject](v.O).loop = false
	case &PyTupleIter_Type:
		cast[_PyTupleIterObject](v.O).loop = false
	case &PyRangeIter_Type:
		cast[_PyRangeIterObject](v.O).loop = false
	case &PySetIter_Type:
		cast[setiterobject](v.O).loop = false
	case &PyDictIterKey_Type, &PyDictIterValue_Type, &PyDictIterItem_Type:
		cast[dictiterobject](v.O).loop = false
	}
}

// loopFillsList reports whether the FOR_ITER after the GET_ITER at pc appends an
// item to the list of the BUILD_LIST before it for each item that it takes, as
// [f(x) for x in y] does: there is no jump in its body.
func loopFillsList(code *PyCodeObject, instrs []bytecode.Instr, pc int) bool {
	c := &code.coCaches[pc]
	if c.kind != cacheEmpty {
		return c.kind == cacheIterFillsList
	}
	c.kind = cacheIterPlain
	list, start, end := instrs[pc-1], pc+1, int(instrs[pc+1].C)
	if list.C != 0 || end <= start+1 || end > len(instrs) || end-start > 100 {
		return false
	}
	appends := 0
	for i := start + 1; i < end; i++ {
		switch in := &instrs[i]; in.Op.Base() {
		case bytecode.OpListAppend:
			if in.A != list.A {
				return false
			}
			appends++
		case bytecode.OpJump, bytecode.OpJumpBackward:
			if i != end-1 || int(in.A) != start {
				return false
			}
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone,
			bytecode.OpForIter, bytecode.OpSend, bytecode.OpYield, bytecode.OpReturn, opMonitoring:
			return false
		}
	}
	if appends != 1 {
		return false
	}
	c.kind = cacheIterFillsList
	return true
}

// listMakeRoom gives the empty list an array for as many items as iter has,
// of the size that it would come to by appending them, so that no LIST_APPEND
// has to grow it. sys.getsizeof shows the size that C has, unless the loop
// changes the length of what it goes over.
func listMakeRoom(list, iter Value) {
	if iter.IsNULL() || list.IsNULL() || !PyList_CheckExact(list) {
		return
	}
	l, n := asList(list), 0
	switch Py_TYPE(iter) {
	case &PyListIter_Type:
		n = len(cast[_PyListIterObject](iter.O).itSeq.ObItem)
	case &PyTupleIter_Type:
		n = len(cast[_PyTupleIterObject](iter.O).itSeq.ObItem)
	case &PyRangeIter_Type:
		n = int(min(cast[_PyRangeIterObject](iter.O).len, 1<<20))
	case &PyDictIterKey_Type, &PyDictIterValue_Type, &PyDictIterItem_Type:
		n = cast[dictiterobject](iter.O).len
	case &PySetIter_Type:
		n = cast[setiterobject](iter.O).len
	}
	// A long list is left to the growth that watches the memory.
	if n < 1 || n > 1000 || len(l.ObItem) != 0 || cap(l.ObItem) != 0 {
		return
	}
	room := 4
	for room < n {
		room = (room + 1 + (room+1)>>3 + 6) &^ 3
	}
	l.allocated = room
	l.ObItem = make([]Value, 0, room)
}
