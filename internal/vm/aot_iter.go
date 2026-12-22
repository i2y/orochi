package vm

import "math"

// The iterators that compiled code makes, and the builtins that go through
// one: list, tuple, set, sorted, sum, enumerate, zip and reversed. As in
// aot_cont.go, nothing here runs Python code, raises or lets another thread
// run, and ok is false where the interpreter would.
//
// An iterable is an exact list, tuple, dict, set, frozenset or str, a view of
// a dict, a range, or an iterator that AOTNext knows. An iterator that a
// function here has begun to take items from is the interpreter's to go on
// with when ok is false: it holds the items that are left, and the
// interpreter then finds the same error that stopped the function.
//
// orochi: none of this is CPython's.

// AOTIterBack takes the last step of the iterator it back: the item that
// AOTDictNext, AOTSetNext or AOTNext returned for an iterator of a dict, a
// set or a list from its end is the next one again. Compiled code finds after
// the step that the item has another type than it expects.
func AOTIterBack(it Value) {
	switch it.O.ObType {
	case &PyDictIterKey_Type, &PyDictIterValue_Type, &PyDictIterItem_Type:
		di := cast[dictiterobject](it.O)
		di.diPos--
		di.len++
	case &PySetIter_Type:
		si := cast[setiterobject](it.O)
		si.siPos--
		si.len++
	case &PyListRevIter_Type:
		cast[listreviterobject](it.O).itIndex++
	}
}

// AOTDictKeys, AOTDictValues and AOTDictItems are d.keys(), d.values() and
// d.items() of the dict d.
func AOTDictKeys(ts *ThreadState, d Value) Value   { return _PyDictView_New(ts, d, &PyDictKeys_Type) }
func AOTDictValues(ts *ThreadState, d Value) Value { return _PyDictView_New(ts, d, &PyDictValues_Type) }
func AOTDictItems(ts *ThreadState, d Value) Value  { return _PyDictView_New(ts, d, &PyDictItems_Type) }

// aotIsIter reports whether it is an iterator that AOTNext knows.
func aotIsIter(it Value) bool {
	switch it.O.ObType {
	case &PyListIter_Type, &PyTupleIter_Type, &PyListRevIter_Type, &PyUnicodeIter_Type, &_PyUnicodeASCIIIter_Type,
		&PyRangeIter_Type, &PySetIter_Type, &PyDictIterKey_Type, &PyDictIterValue_Type, &PyDictIterItem_Type,
		&PyEnum_Type, &PyZip_Type:
		return true
	}
	return false
}

// aotIter is iter(v) of an iterable.
func aotIter(ts *ThreadState, v Value) (Value, bool) {
	if v.O == nil || v.O == smallIntObject || v.O == floatObject {
		return NULL, false
	}
	if aotIsIter(v) {
		return v, true
	}
	if v.O.ObType == &PyRange_Type {
		it := range_iter(ts, v)
		if it.IsNULL() {
			PyErr_Clear(ts)
			return NULL, false
		}
		return it, it.O.ObType == &PyRangeIter_Type
	}
	return AOTIterOf(ts, v)
}

// AOTEnumerate is enumerate(v, start) of an iterable.
func AOTEnumerate(ts *ThreadState, v Value, start int64) (Value, bool) {
	it, ok := aotIter(ts, v)
	if !ok {
		return NULL, false
	}
	en := &enumobject{Object: Object{ObType: &PyEnum_Type}, en_index: int(start)}
	if en.depth, en.en_sit = iterator_depth_over(ts, it); en.depth < 0 {
		return aotDone(ts, NULL)
	}
	return valueOf(en), true
}

// AOTZip is zip(vs...) of iterables.
func AOTZip(ts *ThreadState, vs ...Value) (Value, bool) {
	its := PyTuple_New(len(vs))
	for i, v := range vs {
		it, ok := aotIter(ts, v)
		if !ok {
			return NULL, false
		}
		its.ObItem[i] = it
	}
	lz := &zipobject{Object: Object{ObType: &PyZip_Type}, tuplesize: len(vs), ittuple: its.value()}
	if lz.depth = iterator_depth_over_all(ts, its.ObItem); lz.depth < 0 {
		return aotDone(ts, NULL)
	}
	return valueOf(lz), true
}

// AOTListReversed is reversed(v) of the list v.
func AOTListReversed(ts *ThreadState, v Value) Value { return list___reversed___impl(ts, asList(v)) }

// aotMostItems is how many items compiled code takes from an iterator without
// a look at the eval breaker.
const aotMostItems = 1 << 16

// aotFew reports whether the iterator it has at most aotMostItems items left.
func aotFew(it Value) bool {
	switch it.O.ObType {
	case &PyListIter_Type:
		x := cast[_PyListIterObject](it.O)
		return x.itSeq == nil || len(x.itSeq.ObItem) <= aotMostItems
	case &PyTupleIter_Type:
		x := cast[_PyTupleIterObject](it.O)
		return x.itSeq == nil || len(x.itSeq.ObItem) <= aotMostItems
	case &PyListRevIter_Type:
		return cast[listreviterobject](it.O).itIndex < aotMostItems
	case &PyRangeIter_Type:
		return cast[_PyRangeIterObject](it.O).len <= aotMostItems
	case &PySetIter_Type:
		return cast[setiterobject](it.O).len <= aotMostItems
	case &PyDictIterKey_Type, &PyDictIterValue_Type, &PyDictIterItem_Type:
		return cast[dictiterobject](it.O).len <= aotMostItems
	case &PyUnicodeIter_Type, &_PyUnicodeASCIIIter_Type:
		x := cast[unicodeiterobject](it.O)
		return x.it_seq == nil || PyUnicode_GET_LENGTH(x.it_seq) <= aotMostItems
	case &PyEnum_Type:
		return aotFew(cast[enumobject](it.O).en_sit)
	case &PyZip_Type:
		for _, x := range asTuple(cast[zipobject](it.O).ittuple).ObItem {
			if aotFew(x) {
				return true
			}
		}
	}
	return false
}

// aotSteady reports whether AOTNext takes every step of the iterator it up to
// its end, when no other code runs in between, but for one that raises. A
// step that the interpreter does otherwise may not come after others whose
// items are thrown away.
func aotSteady(it Value) bool {
	switch it.O.ObType {
	case &PyDictIterKey_Type, &PyDictIterValue_Type, &PyDictIterItem_Type:
		di := cast[dictiterobject](it.O)
		if di.diDict == nil {
			return true
		}
		// A zip can end at another iterator before it comes to the step that
		// finds more keys than the dict had.
		left := 0
		for i := di.diPos; i < di.diDict.maKeys.dkNentries; i++ {
			if !di.diDict.maKeys.dkEntries[i].meValue.IsNULL() {
				left++
			}
		}
		return di.diUsed == di.diDict.maUsed && left == di.len
	case &PyEnum_Type:
		// The numbers stay in int64 for aotMostItems items.
		en := cast[enumobject](it.O)
		return en.en_index < math.MaxInt-aotMostItems && aotSteady(en.en_sit)
	case &PyZip_Type:
		its := aotZipSafe(it)
		for _, x := range its {
			if !aotSteady(x) {
				return false
			}
		}
		return its != nil
	}
	return true
}

// AOTListOf is list(v) of an iterable. Its list is as large as the
// interpreter's.
func AOTListOf(ts *ThreadState, v Value) (Value, bool) {
	l := PyList_New(0)
	r := 0
	switch v.O.ObType {
	case &PyList_Type, &PyTuple_Type:
		r = list_extend_fast(ts, l, v)
	case &PySet_Type, &PyFrozenSet_Type:
		r = list_extend_set(ts, l, v)
	case &PyDict_Type:
		r = list_extend_dict(ts, l, asDict(v), 0)
	case &PyDictKeys_Type:
		r = list_extend_dict(ts, l, cast[_PyDictViewObject](v.O).dvDict, 0)
	case &PyDictValues_Type:
		r = list_extend_dict(ts, l, cast[_PyDictViewObject](v.O).dvDict, 1)
	case &PyDictItems_Type:
		r = list_extend_dictitems(ts, l, cast[_PyDictViewObject](v.O).dvDict)
	default:
		return aotListOfIter(ts, l, v)
	}
	if !aotDid(ts, r) {
		return NULL, false
	}
	return l.value(), true
}

// aotListOfIter is list_extend_iter_lock_held for an empty list and an
// iterable that is a str, a range or an iterator.
func aotListOfIter(ts *ThreadState, l *ListObject, v Value) (Value, bool) {
	it, ok := aotIter(ts, v)
	if !ok {
		return NULL, false
	}
	// The items of an iterator are gone when they are taken, so nothing may
	// stop then: a step that is the interpreter's, no memory, or a look at the
	// eval breaker, which the others have each some thousand items.
	fresh := !Is(it, v)
	if !fresh && (!aotFew(it) || !aotSteady(it) || memLimit.Load() != noMemoryLimit) {
		return NULL, false
	}
	// The hint of these types is a C function.
	n := PyObject_LengthHint(ts, v, 8)
	if n < 0 || n != 0 && list_preallocate_exact(ts, l, n) < 0 {
		PyErr_Clear(ts)
		return NULL, false
	}
	for i := 1; ; i++ {
		x, state := AOTNext(ts, it)
		if state == AOTIterEnd {
			break
		}
		if state == AOTIterStop || fresh && i&4095 == 0 && AOTBreaker(ts) || !AOTListPush(ts, l.value(), x) {
			return NULL, false
		}
	}
	if len(l.ObItem) < l.allocated && list_resize(ts, l, len(l.ObItem)) < 0 {
		PyErr_Clear(ts)
		return NULL, false
	}
	return l.value(), true
}

// AOTTupleOf is tuple(v) of an iterable.
func AOTTupleOf(ts *ThreadState, v Value) (Value, bool) {
	if v.O.ObType == &PyTuple_Type {
		return v, true
	}
	if v.O.ObType != &PyList_Type {
		l, ok := AOTListOf(ts, v)
		if !ok {
			return NULL, false
		}
		v = l
	}
	items := asList(v).ObItem
	if len(items) == 0 {
		return tuple_get_empty().value(), true
	}
	t := tuple_alloc(ts, len(items))
	if t == nil {
		return aotDone(ts, NULL)
	}
	copy(t.ObItem, items)
	return t.value(), true
}

// AOTSum is sum(v, start) of a list, a tuple, a set or a view of a dict, whose
// items are ints, floats and bools, where start is an int or a float. ok is
// false for others, and where the sum of the ints is not in int64.
func AOTSum(ts *ThreadState, v, start Value) (Value, bool) {
	if aotIsIter(v) {
		return NULL, false
	}
	if t := v.O.ObType; t != &PyList_Type && t != &PyTuple_Type {
		l, ok := AOTListOf(ts, v)
		if !ok {
			return NULL, false
		}
		v = l
	}
	items := aotItems(v)
	fsum, float := AOTAsFloat(start)
	if !float {
		sum, ok := AOTAsInt(start)
		if !ok {
			return NULL, false
		}
		i := 0
		for ; i < len(items); i++ {
			x, ok := AOTAsInt(items[i])
			if !ok {
				b, isBool := AOTAsBool(items[i])
				if !isBool {
					break
				}
				x = int64(b2i(b))
			}
			if x > 0 && sum > math.MaxInt64-x || x < 0 && sum < math.MinInt64-x {
				return NULL, false
			}
			sum += x
		}
		if i == len(items) {
			return MakeInt(sum), true
		}
		// The first float is added to the int.
		x, ok := AOTAsFloat(items[i])
		if !ok {
			return NULL, false
		}
		fsum, items = float64(sum)+x, items[i+1:]
	}
	total := cs_from_double(fsum)
	for _, v := range items {
		if x, ok := AOTAsFloat(v); ok {
			total = cs_add(total, x)
		} else if n, ok := AOTAsInt(v); ok {
			total = cs_add(total, float64(n))
		} else {
			return NULL, false
		}
	}
	return MakeFloat(cs_to_double(total)), true
}
