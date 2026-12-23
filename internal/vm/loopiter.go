// The iterators of for loops. orochi: this has no counterpart in CPython.
//
// The iterator that GET_ITER makes for the FOR_ITER after it is in one register,
// which nothing but this FOR_ITER reads in what the compiler makes, and code that
// comes from elsewhere is looked through for that (findLoopKind). C frees the
// iterator at the end of the loop; here the loop gives it back
// (ThreadState.loopIters) when it is exhausted, and the next loop over an object
// of the same kind takes it. A loop that ends in another way leaves its iterator
// to the collector. The flag loop of an iterator says that it is one of these: an
// iterator that Python code can have is never given back. gc.get_referents, which
// shows the temporaries of frames and generators, takes the flag from it
// (loopIterShown), and so does a jump by f_lineno.
//
// An iterator that was given back refers to nothing.

package vm

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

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

// loopKind returns what is known of the GET_ITER at pc: cacheIterPlain or
// cacheIterFillsList for one whose iterator only its FOR_ITER reads,
// cacheIterShared for another one, and cacheEmpty the first times, as code that
// runs once is not worth a look.
func loopKind(code *PyCodeObject, pc int) uint8 {
	c := &code.coCaches[pc]
	if c.kind != cacheEmpty {
		return c.kind
	}
	if c.backoff < loopKindAfter {
		c.backoff++
		return cacheEmpty
	}
	c.kind = findLoopKind(code, pc)
	return c.kind
}

const loopKindAfter = 8

// findLoopKind finds the answer of loopKind. It follows the instructions from
// the FOR_ITER, and from the handlers of the instructions before it, until something else is in the register of the iterator, also
// after the loop, where the register is empty when the iterator was given back.
// So it goes two ways that do not end at the instructions of each other: with
// the iterator in the register, where only this FOR_ITER may read it, and with
// an empty register, which this FOR_ITER must not meet either.
func findLoopKind(code *PyCodeObject, pc int) uint8 {
	at := func(pc int) bytecode.Instr {
		in := code.code[pc]
		in.Op = monitoringBaseOp(code, pc)
		return in
	}
	n, start := len(code.code), pc+1
	if start >= n {
		return cacheIterShared
	}
	get, step := at(pc), at(start)
	r := get.A
	if get.Op != bytecode.OpGetIter || step.Op != bytecode.OpForIter || step.B != r || step.A == r || int(r) < code.coNlocalsplus {
		return cacheIterShared
	}
	// An instruction is in both twice: 2*pc with the iterator, 2*pc+1 without.
	seen := make([]uint64, (2*n+63)/64)
	var todo []int
	to := func(pc, empty int) {
		if i := 2*pc + empty; seen[i/64]&(1<<(i%64)) == 0 {
			seen[i/64] |= 1 << (i % 64)
			todo = append(todo, i)
		}
	}
	handler := func(pc, empty int) {
		if h := get_exception_handler(code, pc); h != nil && h.Reg != r && !(h.Lasti && h.Reg+1 == r) {
			to(int(h.Target), empty)
		}
	}
	to(start, 0)
	// A signal handler or a callback can raise when the iterator is in the
	// register already: loopTakes has let the call before the GET_ITER put it
	// there.
	handler(pc, 0)
	if pc > 0 && at(pc-1).Op == bytecode.OpCall {
		handler(pc-1, 0)
	}
	var read, write []int32
	for steps := 0; len(todo) != 0; steps++ {
		pc, empty := todo[len(todo)-1]/2, todo[len(todo)-1]&1
		todo = todo[:len(todo)-1]
		in := at(pc)
		if in.Op == opJumpBackwardAOT {
			in.Op = bytecode.OpJumpBackward
		}
		if steps == loopKindSteps || int(in.Op) >= bytecode.OpCount {
			return cacheIterShared
		}
		read, write = bytecode.AppendRegEffects(read[:0], write[:0], in)
		if (pc != start || empty != 0) && slices.Contains(read, r) {
			return cacheIterShared
		}
		handler(pc, empty)
		if pc == start {
			// A callback of sys.monitoring can raise at the end of the loop.
			handler(pc, 1)
		}
		if slices.Contains(write, r) {
			continue
		}
		target, fall := bytecode.ControlFlow(&in)
		if target >= 0 {
			if pc == start {
				to(target, 1)
			} else {
				to(target, empty)
			}
		}
		if fall && pc+1 < n {
			to(pc+1, empty)
		}
	}
	if loopFillsList(code, pc, at) {
		return cacheIterFillsList
	}
	return cacheIterPlain
}

// loopKindSteps bounds the instructions that findLoopKind looks at.
const loopKindSteps = 20000

// loopTakes reports whether the result of the call at pc, which goes to the
// register dst, is the iterable of a for loop that nothing else sees.
func loopTakes(code *PyCodeObject, pc int, dst int32) bool {
	if pc+2 >= len(code.code) {
		return false
	}
	get := &code.code[pc+1]
	if get.Op != bytecode.OpGetIter || get.A != dst || get.B != dst {
		return false
	}
	kind := loopKind(code, pc+1)
	return kind == cacheIterPlain || kind == cacheIterFillsList
}

// loopRange returns the iterator of range(*args) for a for loop, which needs no
// range, or NULL for other args than one or two ints of an ordinary size.
func loopRange(ts *ThreadState, args []Value) Value {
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
	return loopRangeIter(ts, start, 1, max(0, stop-start))
}

// loopIterShown makes v, if it is the iterator of a loop, one that is not given
// back: Python code gets it from gc.get_referents, or can get it after a jump.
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
