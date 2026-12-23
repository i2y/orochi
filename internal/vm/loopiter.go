// What a for loop does when it starts: the iterator of a range without the range,
// and the room of the list that a comprehension fills. orochi: this has no
// counterpart in CPython.

package vm

import "github.com/i2y/orochi/internal/bytecode"

// iterFillsList reports whether the loop of the GET_ITER at pc fills the list
// that was made just before (loopFillsList). It is false the first times, as
// code that runs once is not worth a look.
func iterFillsList(code *PyCodeObject, pc int) bool {
	in := &code.code[pc]
	if iterKind(in) == cacheEmpty {
		// The first times are counted in the byte after the kind.
		if in.Cache>>8 < iterLookAfter {
			in.Cache += 1 << 8
			return false
		}
		in.Cache = uint16(cacheIterOther)
		at := func(pc int) bytecode.Instr {
			in := code.code[pc]
			in.Op = monitoringBaseOp(code, pc)
			return in
		}
		if pc+1 < len(code.code) && at(pc+1).Op == bytecode.OpForIter && loopFillsList(code, pc, at) {
			in.Cache = uint16(cacheIterFillsList)
		}
	}
	return iterKind(in) == cacheIterFillsList
}

const iterLookAfter = 8

// loopTakes reports whether the result of the call at pc, which goes to the
// register dst, is the iterable of a for loop that nothing else sees.
func loopTakes(code *PyCodeObject, pc int, dst int32) bool {
	if pc+2 >= len(code.code) {
		return false
	}
	get := &code.code[pc+1]
	return get.Op == bytecode.OpGetIter && get.A == dst && get.B == dst && code.code[pc+2].Op.Base() == bytecode.OpForIter
}

// loopRange returns the iterator of range(*args) for a for loop, which needs no
// range, or NULL for other args than one or two ints of an ordinary size.
func loopRange(args []Value) Value {
	if len(args) == 0 || len(args) > 2 {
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
	return valueOf(&_PyRangeIterObject{Object: Object{ObType: &PyRangeIter_Type}, start: start, step: 1, len: max(0, stop-start)})
}

// loopFillsList reports whether the FOR_ITER after the GET_ITER at pc appends an
// item to the list of the BUILD_LIST before it for each item that it takes, as
// [f(x) for x in y] does: there is no jump in its body. at gives the
// instructions.
func loopFillsList(code *PyCodeObject, pc int, at func(int) bytecode.Instr) bool {
	if pc == 0 {
		return false
	}
	list, start, end := at(pc-1), pc+1, int(at(pc+1).C)
	if list.Op != bytecode.OpBuildList || list.C != 0 || end <= start+1 || end > len(code.code) || end-start > 100 {
		return false
	}
	appends := 0
	for i := start + 1; i < end; i++ {
		switch in := at(i); in.Op {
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
	return appends == 1
}

// listMakeRoom gives the empty list an array for as many items as iter has left,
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
		// The program can have made the iterator, and taken items from it.
		if it := cast[_PyListIterObject](iter.O); it.itSeq != nil {
			n = len(it.itSeq.ObItem) - it.itIndex
		}
	case &PyTupleIter_Type:
		if it := cast[_PyTupleIterObject](iter.O); it.itSeq != nil {
			n = len(it.itSeq.ObItem) - it.itIndex
		}
	case &PyRangeIter_Type:
		n = int(min(cast[_PyRangeIterObject](iter.O).len, 1<<20))
	case &PyDictIterKey_Type, &PyDictIterValue_Type, &PyDictIterItem_Type:
		if it := cast[dictiterobject](iter.O); it.diDict != nil {
			n = it.len
		}
	case &PySetIter_Type:
		if it := cast[setiterobject](iter.O); it.siSet != nil {
			n = it.len
		}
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
