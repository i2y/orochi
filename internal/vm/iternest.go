// The nesting of iterators over iterators: orochi's own, with no counterpart
// in CPython.
//
// The next item of a map, a zip, an enumerate or an iterator of itertools
// comes from the iterators it runs over, whose next items can come from
// others: map(f, map(f, map(f, ...))) takes a call of map_next for each
// level, and nothing counts these calls as recursive ones. CPython runs out
// of its C stack at some 100000 levels, which ends the process; Go does at
// some millions (a goroutine's stack has a limit too, and no recover stops
// what happens at it).
//
// So each of these iterators knows its depth: 1 more than the depth of the
// iterators it was made over, 0 for all others. The making of one deeper
// than maxIteratorDepth raises RecursionError. The items cost nothing more.
// The iterators over which one runs are set when it is made, with one
// exception: chain takes them from its source as it runs, and it can come to
// one that runs over the chain itself. chain_next checks the stack before it
// calls an iterator that has a depth.
//
// One nest takes little of the stack, but the function or the generator that
// takes its items can be called for the item of another nest, and so on, with
// a look at the stack at every 32nd of these calls only. So the nests look at
// the stack themselves: every 1000 levels an iterator runs over a guard
// (iterator_guard) and not over the iterator that it was made over. The
// iterators of fewer levels pay nothing for it.
//
// Iterators that run Python code or call an object for their items (the
// instances of classes with a __next__ method, generators, iter(f, x)) have
// no depth: these calls are counted, and check the stack.
//
// The calls of list, tuple, set, frozenset, dict, frozendict, bytes and
// bytearray are not counted, and they run over their argument, which can be an
// iterator that makes such a call again: x = map(list, [x]). So an iterator
// that calls one of these types for its items checks the stack before each
// call (call_iterates). A starmap does also before it makes a tuple of an item,
// and a reader of csv before it takes a line of an iterator over others.

package vm

// maxIteratorDepth is the depth of the deepest iterator over iterators. The
// calls for its next item take less than 128 MB of stack.
const maxIteratorDepth = 200000

// iteratorGuardStep is the number of levels between two guards.
const iteratorGuardStep = 1000

func init() {
	registerStaticTypeInit(func(ts *ThreadState) int {
		for _, t := range []*TypeObject{
			&PyMap_Type, &PyFilter_Type, &PyZip_Type, &PyEnum_Type,
			&accumulate_type, &batched_type, &chain_type, &compress_type,
			&cycle_type, &dropwhile_type, &filterfalse_type, &groupby_type,
			&_grouper_type, &islice_type, &pairwise_type, &starmap_type,
			&takewhile_type, &tee_type, &ziplongest_type,
			&_PyWeakref_ProxyType, &_PyWeakref_CallableProxyType,
		} {
			t.iterNests = true
		}
		return 0
	})
}

// iterator_nests reports whether the iterator it can have a depth: a look at
// its type, which is all that most iterators cost here. An instance of a
// class can be one of a subclass of map.
func iterator_nests(it Value) bool {
	tp := Py_TYPE(it)
	return tp.iterNests || tp.TpFlags&Py_TPFLAGS_HEAPTYPE != 0
}

// iterator_depth returns the depth of the iterator it.
func iterator_depth(it Value) int32 {
	if !iterator_nests(it) {
		return 0
	}
	switch gcSolidBase(Py_TYPE(it)) {
	case &PyMap_Type:
		return _mapobject_CAST(it).depth
	case &PyFilter_Type:
		return _filterobject_CAST(it).depth
	case &PyZip_Type:
		return _zipobject_CAST(it).depth
	case &PyEnum_Type:
		return _enumobject_CAST(it).depth
	case &accumulate_type:
		return accumulateobject_CAST(it).depth
	case &batched_type:
		return batchedobject_CAST(it).depth
	case &chain_type:
		return chainobject_CAST(it).depth
	case &compress_type:
		return compressobject_CAST(it).depth
	case &cycle_type:
		return cycleobject_CAST(it).depth
	case &dropwhile_type:
		return dropwhileobject_CAST(it).depth
	case &filterfalse_type:
		return filterfalseobject_CAST(it).depth
	case &groupby_type:
		return groupbyobject_CAST(it).depth
	case &_grouper_type:
		return groupbyobject_CAST(_grouperobject_CAST(it).parent).depth + 1
	case &islice_type:
		return isliceobject_CAST(it).depth
	case &pairwise_type:
		return pairwiseobject_CAST(it).depth
	case &starmap_type:
		return starmapobject_CAST(it).depth
	case &takewhile_type:
		return takewhileobject_CAST(it).depth
	case &tee_type:
		return iterator_depth(teeobject_CAST(it).dataobj.it) + 1
	case &ziplongest_type:
		return ziplongestobject_CAST(it).depth
	case &_PyWeakref_ProxyType, &_PyWeakref_CallableProxyType:
		// A proxy takes its items from its referent, which is no proxy.
		if obj := _PyWeakref_GET_REF(it); !obj.IsNULL() {
			return iterator_depth(obj) + 1
		}
	}
	return 0
}

// iterator_depth_over returns the depth of an iterator that runs over it, or
// -1 with RecursionError set when that is too deep, and the iterator that it
// has to run over: it, or a guard over it.
func iterator_depth_over(ts *ThreadState, it Value) (int32, Value) {
	if !iterator_nests(it) {
		return 1, it
	}
	return iterator_depth_over_nested(ts, it)
}

func iterator_depth_over_nested(ts *ThreadState, it Value) (int32, Value) {
	d := iterator_depth(it)
	if d >= maxIteratorDepth {
		PyErr_SetString(ts, PyExc_RecursionError, "maximum depth of iterators over iterators exceeded")
		return -1, it
	}
	if iterator_needs_guard(d+1, d) {
		it = iterator_guard(ts, it, d)
	}
	return d + 1, it
}

// iterator_depth_over_all is iterator_depth_over for the iterators of its,
// where it puts the guards.
func iterator_depth_over_all(ts *ThreadState, its []Value) int32 {
	for _, it := range its {
		if iterator_nests(it) {
			return iterator_depth_over_all_nested(ts, its)
		}
	}
	return 1
}

func iterator_depth_over_all_nested(ts *ThreadState, its []Value) int32 {
	depth := int32(1)
	for _, it := range its {
		depth = max(depth, iterator_depth(it)+1)
	}
	if depth > maxIteratorDepth {
		PyErr_SetString(ts, PyExc_RecursionError, "maximum depth of iterators over iterators exceeded")
		return -1
	}
	for i, it := range its {
		if d := iterator_depth(it); iterator_needs_guard(depth, d) {
			its[i] = iterator_guard(ts, it, d)
		}
	}
	return depth
}

// iterator_needs_guard reports whether a multiple of iteratorGuardStep lies
// between depth, that of an iterator, and d, that of one that it runs over.
// The iterators of zip(a, b) can have different depths, so a way down through
// a nest need not meet each depth. A group puts no guard over the groupby that
// it takes its items from, whose depth is d-1.
func iterator_needs_guard(depth, d int32) bool {
	return d > 0 && depth/iteratorGuardStep != (d-1)/iteratorGuardStep
}

// iterator_guard returns an iterator with the depth and the items of it, that
// checks the stack before it takes each of them: a chain that never goes on to
// its source. So Python code that comes to it, by gc.get_referents, finds an
// object of a type that it knows.
func iterator_guard(ts *ThreadState, it Value, depth int32) Value {
	op := PyType_GenericAlloc(ts, &chain_type, 0)
	lz := chainobject_CAST(op)
	lz.source = it
	lz.active = it
	lz.depth = depth
	lz.nested = true
	lz.guard = true
	return op
}

// iterator_unguarded returns the iterator that it is a guard over, or it.
func iterator_unguarded(it Value) Value {
	if Py_IS_TYPE(it, &chain_type) && chainobject_CAST(it).guard {
		return chainobject_CAST(it).active
	}
	return it
}

// iterators_unguarded is iterator_unguarded for a tuple of iterators.
func iterators_unguarded(its Value) Value {
	items := asTuple(its).ObItem
	for i, it := range items {
		if !Is(iterator_unguarded(it), it) {
			t := PyTuple_New(len(items))
			copy(t.ObItem, items)
			for ; i < len(items); i++ {
				t.ObItem[i] = iterator_unguarded(items[i])
			}
			return t.value()
		}
	}
	return its
}

// call_iterates reports whether fn is one of the types whose call runs over
// the argument and is not counted as a recursive call, or can pass its call
// on to one of them without a count, as list[int] and a weak proxy do.
func call_iterates(fn Value) bool {
	switch tp := Py_TYPE(fn); tp {
	case &PyFunction_Type, &PyCFunction_Type:
		return false
	case &Py_GenericAliasType, &_PyWeakref_CallableProxyType:
		return true
	}
	if !PyType_Check(fn) {
		return false
	}
	switch asType(fn) {
	case &PyList_Type, &PyTuple_Type, &PySet_Type, &PyFrozenSet_Type,
		&PyDict_Type, &PyFrozenDict_Type, &PyBytes_Type, &PyByteArray_Type:
		return true
	}
	return false
}

// iterator_stack_check raises RecursionError and returns -1 when the stack is
// too large for one more call of a type of call_iterates, or for an iterator
// that a chain has come to.
func iterator_stack_check(ts *ThreadState, where string) int {
	if goroutine_stack_used() < maxNativeStack {
		return 0
	}
	return native_stack_check(ts, where)
}
