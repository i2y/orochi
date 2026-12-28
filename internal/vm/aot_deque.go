package vm

// The exact deques of compiled code (collectionsmodule.go). As in aot_cont.go,
// nothing here runs Python code or raises, and ok is false where the
// interpreter would.
//
// orochi: none of this is CPython's.

// AOTAsDeque returns v and whether v is an exact deque.
func AOTAsDeque(v Value) (Value, bool) { return v, v.O != nil && v.O.ObType == &deque_type }

// AOTDequeLen is len(d) of the deque d.
func AOTDequeLen(d Value) int64 { return int64(dequeobject_CAST(d).obSize) }

// AOTNewDeque is deque(maxlen=maxlen), or deque() where maxlen is -1.
func AOTNewDeque(maxlen int64) Value {
	return valueOf(&dequeobject{Object: Object{ObType: &deque_type}, leftindex: CENTER + 1, rightindex: CENTER, maxlen: int(maxlen)})
}

// AOTDequeOf is deque(v, maxlen) of an iterable (aot_iter.go), or deque(v)
// where maxlen is -1.
func AOTDequeOf(ts *ThreadState, v Value, maxlen int64) (Value, bool) {
	d := AOTNewDeque(maxlen)
	return d, AOTDequeExtend(ts, d, v)
}

// AOTDequeAppend and AOTDequeAppendLeft are d.append(x) and d.appendleft(x).
func AOTDequeAppend(ts *ThreadState, d, x Value) {
	deque := dequeobject_CAST(d)
	if r, b := deque.rightindex+1, deque.rightblock; uint(r) < BLOCKLEN && deque.maxlen < 0 && b != nil {
		b.data[r] = x
		deque.rightindex = r
		deque.obSize++
		deque.state++
		return
	}
	deque_append_lock_held(ts, deque, x, deque.maxlen)
}

func AOTDequeAppendLeft(ts *ThreadState, d, x Value) {
	deque := dequeobject_CAST(d)
	deque_appendleft_lock_held(ts, deque, x, deque.maxlen)
}

// AOTDequePop and AOTDequePopLeft are d.pop() and d.popleft(). ok is false for
// an empty deque.
func AOTDequePop(ts *ThreadState, d Value) (x Value, ok bool) {
	deque := dequeobject_CAST(d)
	if r := deque.rightindex; r > 0 && r < BLOCKLEN && deque.obSize > 0 {
		at := &deque.rightblock.data[r]
		x = *at
		*at = NULL
		deque.rightindex = r - 1
		deque.obSize--
		deque.state++
		return x, true
	}
	if deque.obSize == 0 {
		return NULL, false
	}
	return deque_pop_impl(ts, deque), true
}

func AOTDequePopLeft(ts *ThreadState, d Value) (x Value, ok bool) {
	deque := dequeobject_CAST(d)
	if l := deque.leftindex; l >= 0 && l < BLOCKLEN-1 && deque.obSize > 0 {
		at := &deque.leftblock.data[l]
		x = *at
		*at = NULL
		deque.leftindex = l + 1
		deque.obSize--
		deque.state++
		return x, true
	}
	if deque.obSize == 0 {
		return NULL, false
	}
	return deque_popleft_impl(ts, deque), true
}

// AOTDequeBack gives d the item x back, which AOTDequePop took off, and
// AOTDequeBackLeft the one of AOTDequePopLeft.
func AOTDequeBack(ts *ThreadState, d, x Value) {
	deque_append_lock_held(ts, dequeobject_CAST(d), x, -1)
}
func AOTDequeBackLeft(ts *ThreadState, d, x Value) {
	deque_appendleft_lock_held(ts, dequeobject_CAST(d), x, -1)
}

// aotDequeAt returns the place of the item i of the deque d, or nil.
func aotDequeAt(d Value, i int64) *Value {
	deque := dequeobject_CAST(d)
	n := int64(deque.obSize)
	if i < 0 {
		i += n
	}
	if i < 0 || i >= n {
		return nil
	}
	// From the end that is nearer.
	if i < n/2 {
		b, at := deque.leftblock, deque.leftindex+int(i)
		for ; at >= BLOCKLEN; at -= BLOCKLEN {
			b = b.rightlink
		}
		return &b.data[at]
	}
	b, at := deque.rightblock, deque.rightindex-int(n-1-i)
	for ; at < 0; at += BLOCKLEN {
		b = b.leftlink
	}
	return &b.data[at]
}

// AOTDequeItem is d[i], and AOTDequeSetItem d[i] = x. ok is false for an index
// out of range.
func AOTDequeItem(d Value, i int64) (x Value, ok bool) {
	if at := aotDequeAt(d, i); at != nil {
		return *at, true
	}
	return NULL, false
}

func AOTDequeSetItem(d Value, i int64, x Value) (ok bool) {
	at := aotDequeAt(d, i)
	if at != nil {
		*at = x
	}
	return at != nil
}

// AOTDequeExtend is d.extend(v) of an iterable (aot_iter.go).
func AOTDequeExtend(ts *ThreadState, d, v Value) bool {
	deque := dequeobject_CAST(d)
	if deque.itemsRefused(ts, v) {
		return false
	}
	if !Is(d, v) && deque.appendAll(ts, v) {
		return true
	}
	return deque.items(ts, v, func(x Value) { deque_append_lock_held(ts, deque, x, deque.maxlen) })
}

// AOTDequeExtendLeft is d.extendleft(v) of an iterable.
func AOTDequeExtendLeft(ts *ThreadState, d, v Value) bool {
	deque := dequeobject_CAST(d)
	if deque.itemsRefused(ts, v) {
		return false
	}
	return deque.items(ts, v, func(x Value) { deque_appendleft_lock_held(ts, deque, x, deque.maxlen) })
}

// items calls add, which adds to deque, with the items of the iterable v. They
// are taken before, as v can be the deque itself.
func (deque *dequeobject) items(ts *ThreadState, v Value, add func(x Value)) bool {
	if v.O.ObType == &dequeiter_type || v.O.ObType == &PyEnum_Type || v.O.ObType == &PyZip_Type {
		return false // an iterator of the deque raises after the first item
	}
	l, ok := AOTListOf(ts, v)
	if !ok {
		return false
	}
	if deque.maxlen != 0 {
		for _, x := range asList(l).ObItem {
			add(x)
		}
	}
	return true
}

// AOTDequeCopy is d.copy().
func AOTDequeCopy(ts *ThreadState, d Value) Value { return deque_copy_impl(ts, dequeobject_CAST(d)) }

// AOTDequeReverse is d.reverse(), AOTDequeClear d.clear() and AOTDequeRotate
// d.rotate(n).
func AOTDequeReverse(ts *ThreadState, d Value) { deque_reverse_impl(ts, dequeobject_CAST(d)) }
func AOTDequeClear(ts *ThreadState, d Value)   { deque_clear(ts, d) }

func AOTDequeRotate(ts *ThreadState, d Value, n int64) {
	_deque_rotate(ts, dequeobject_CAST(d), int(n))
}

// AOTDequeEqual is a == b of two deques. ok is false where a comparison of two
// items is the interpreter's.
func AOTDequeEqual(a, b Value) (r, ok bool) {
	x, y := dequeobject_CAST(a), dequeobject_CAST(b)
	if x == y || x.obSize != y.obSize {
		return x == y, true
	}
	return sameItems(x, y)
}
