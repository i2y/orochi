// The parts of a deque block by block.
//
// CPython goes over a deque item by item, through an iterator where two are
// compared. Its iterators and its blocks come from free lists. Here each item
// costs a call and each block an allocation, so the functions below take the
// items of a block at once, and a deque keeps the last block that it emptied.
//
// orochi: none of this is CPython's.

package vm

// itemsFrom returns the items of the block b from index on, of a deque with n
// items left there.
func itemsFrom(b *block, index, n int) []Value { return b.data[index:min(index+n, BLOCKLEN)] }

// appendItems appends the items to deque, whose length has no limit.
func (deque *dequeobject) appendItems(items []Value) {
	if len(items) == 0 {
		return // its iterators go on
	}
	for len(items) > 0 {
		deque.roomRight()
		n := copy(deque.rightblock.data[deque.rightindex+1:], items)
		deque.rightindex += n
		deque.obSize += n
		items = items[n:]
	}
	deque.state++
}

// appendRange appends the ints of the range from start on, length of them, to
// deque, whose length has no limit.
func (deque *dequeobject) appendRange(start, step int64, length int) {
	if length <= 0 {
		return
	}
	for length > 0 {
		deque.roomRight()
		items := itemsFrom(deque.rightblock, deque.rightindex+1, length)
		for i := range items {
			items[i] = MakeInt(start)
			start += step
		}
		deque.rightindex += len(items)
		deque.obSize += len(items)
		length -= len(items)
	}
	deque.state++
}

// appendAll appends the items of iterable to deque, and reports whether it is
// one whose items are at hand: an exact list, tuple, deque or short range.
func (deque *dequeobject) appendAll(ts *ThreadState, iterable Value) bool {
	if deque.maxlen >= 0 {
		return false
	}
	if deque.obSize == 0 {
		/* Space saving heuristic.  Start filling from the left */
		deque.leftindex = 1
		deque.rightindex = 0
	}
	switch other := exactDeque(iterable); {
	case PyList_CheckExact(iterable):
		deque.appendItems(asList(iterable).ObItem)
	case PyTuple_CheckExact(iterable):
		deque.appendItems(asTuple(iterable).ObItem)
	case other != nil:
		deque.appendDeque(other)
	case Py_IS_TYPE(iterable, &PyRange_Type):
		it := range_iter(ts, iterable)
		if it.IsNULL() || !Py_IS_TYPE(it, &PyRangeIter_Type) {
			PyErr_Clear(ts)
			return false
		}
		// The iterator of a long range looks at the eval breaker, and so does
		// the loop over one that the memory limit has no room for.
		r := cast[_PyRangeIterObject](it.O)
		if r.len > 1<<16 || allocTooLarge(int(r.len)*sizeofValue) {
			return false
		}
		deque.appendRange(r.start, r.step, int(r.len))
	default:
		return false
	}
	return true
}

// itemsRefused reports whether the memory limit refuses the room that deque
// needs for the items of iterable, for the usual ones that know their length. The
// blocks are small ones, which ask nobody (memlimit.go).
func (deque *dequeobject) itemsRefused(ts *ThreadState, iterable Value) bool {
	if memLimit.Load() == noMemoryLimit {
		return false
	}
	n := 0
	switch Py_TYPE(iterable) {
	case &PyList_Type, &PyTuple_Type, &PyDict_Type, &PySet_Type, &PyFrozenSet_Type, &PyUnicode_Type, &PyBytes_Type, &PyByteArray_Type:
		n = PyObject_Size(ts, iterable)
	default:
		if other := exactDeque(iterable); other != nil {
			n = other.obSize
		}
	}
	if deque.maxlen >= 0 {
		n = min(n, deque.maxlen-deque.obSize)
	}
	return n >= memLargeAlloc/sizeofValue && allocTooLarge(n*sizeofValue)
}

// appendDeque appends the items of other, another deque, to deque, whose length
// has no limit or that of other.
func (deque *dequeobject) appendDeque(other *dequeobject) {
	b, index := other.leftblock, other.leftindex
	for n := other.obSize; n > 0; {
		items := itemsFrom(b, index, n)
		deque.appendItems(items)
		n -= len(items)
		b, index = b.rightlink, 0
	}
}

// sameItems compares the items of v and w, which have as many. known is false
// where a comparison is more than one of two ints, floats, strs or of an object
// with itself.
func sameItems(v, w *dequeobject) (same, known bool) {
	n := v.obSize
	b, i, c, j := v.leftblock, v.leftindex, w.leftblock, w.leftindex
	for n > 0 {
		xs, ys := itemsFrom(b, i, n), itemsFrom(c, j, n)
		k := min(len(xs), len(ys))
		xs, ys = xs[:k], ys[:k]
		for m, x := range xs {
			y := ys[m]
			switch {
			case Is(x, y):
			case x.isSmallInt() && y.isSmallInt():
				return false, true
			case x.isInlineFloat() && y.isInlineFloat():
				if x.inlineFloat() != y.inlineFloat() {
					return false, true
				}
			case PyUnicode_CheckExact(x) && PyUnicode_CheckExact(y):
				if !unicode_eq(asStr(x), asStr(y)) {
					return false, true
				}
			default:
				return false, false
			}
		}
		n -= k
		if i += k; i == BLOCKLEN {
			b, i = b.rightlink, 0
		}
		if j += k; j == BLOCKLEN {
			c, j = c.rightlink, 0
		}
	}
	return true, true
}
