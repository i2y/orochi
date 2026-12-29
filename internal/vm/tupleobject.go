// Translates Objects/tupleobject.c of CPython 3.15.3, with the argument
// handling of Objects/clinic/tupleobject.c.h and the tuple API of
// Include/cpython/tupleobject.h and Include/internal/pycore_tuple.h: tuple,
// its iterator and the tuple C API.
//
// orochi: the items of a tuple are a Go slice, ObItem, whose length is C's
// ob_size. Deallocation, reference counts, the freelists of tuples and
// tuple iterators (maybe_freelist_push), GC tracking and traversal
// (tuple_traverse, tupleiter_traverse, _PyTuple_MaybeUntrack,
// maybe_tracked, _PyTuple_Recycle), the code of the free-threaded build and
// _PyTuple_DebugMallocStats disappear. PyTuple_SetItem and _PyTuple_Resize
// cannot check that nothing else refers to the tuple
// (_PyObject_IsUniquelyReferenced), which has no counterpart. The fixed
// version tag of tuple (_Py_TYPE_VERSION_TUPLE) is left out: tuple gets its
// tag as the other static types do.

package vm

// TupleObject is a tuple: CPython's PyTupleObject.
type TupleObject struct {
	Object
	// ObItem holds the items: C's ob_item[0:ob_size].
	ObItem []Value
	// obHash caches the hash, or -1 until it is computed: C's ob_hash.
	obHash Py_hash_t
}

// sizeofPyTupleObject is C's sizeof(PyTupleObject), with one item.
const sizeofPyTupleObject = 40

// PyTuple_Type is tuple.
var PyTuple_Type TypeObject

// PyTuple_Check reports whether v is a tuple.
func PyTuple_Check(v Value) bool {
	return PyType_FastSubclass(Py_TYPE(v), Py_TPFLAGS_TUPLE_SUBCLASS)
}

// PyTuple_CheckExact reports whether v is an exact tuple.
func PyTuple_CheckExact(v Value) bool { return Py_IS_TYPE(v, &PyTuple_Type) }

// asTuple returns the tuple v refers to, which must be a tuple: C's
// _PyTuple_CAST.
func asTuple(v Value) *TupleObject { return cast[TupleObject](v.O) }

// value returns the Value that refers to t.
func (t *TupleObject) value() Value { return Value{O: &t.Object} }

// PyTuple_GET_SIZE returns the length of t.
func PyTuple_GET_SIZE(t *TupleObject) int { return len(t.ObItem) }

// PyTuple_GET_ITEM returns item i of t, which must be in range.
func PyTuple_GET_ITEM(t *TupleObject, i int) Value { return t.ObItem[i] }

// PyTuple_SET_ITEM sets item i of t, which must be in range, to v.
func PyTuple_SET_ITEM(t *TupleObject, i int, v Value) { t.ObItem[i] = v }

// _PyTuple_ITEMS returns the items of t.
func _PyTuple_ITEMS(t *TupleObject) []Value { return t.ObItem }

// _PyTuple_RESET_HASH_CACHE forgets the cached hash of op.
func _PyTuple_RESET_HASH_CACHE(op *TupleObject) {
	op.obHash = -1
}

/* Allocate an uninitialized tuple object. Before making it public, following
   steps must be done:

   - Initialize its items.
   - Call _PyObject_GC_TRACK() on it.

   Because the empty tuple is always reused and it's already tracked by GC,
   this function must not be called with size == 0 (unless from PyTuple_New()
   which wraps this function).
*/
// orochi: the items are NULL, and up to 16 are one allocation with the tuple. The overflow check is made with the size of
// orochi's items (see sizeofValue).
func newTupleObject(size int) *TupleObject {
	var result *TupleObject
	switch size {
	case 1:
		w := new(tupleWith[[1]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 2:
		w := new(tupleWith[[2]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 3:
		w := new(tupleWith[[3]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 4:
		w := new(tupleWith[[4]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 5:
		w := new(tupleWith[[5]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 6:
		w := new(tupleWith[[6]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 7:
		w := new(tupleWith[[7]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 8:
		w := new(tupleWith[[8]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 9:
		w := new(tupleWith[[9]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 10:
		w := new(tupleWith[[10]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 11:
		w := new(tupleWith[[11]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 12:
		w := new(tupleWith[[12]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 13:
		w := new(tupleWith[[13]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 14:
		w := new(tupleWith[[14]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 15:
		w := new(tupleWith[[15]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	case 16:
		w := new(tupleWith[[16]Value])
		result, w.ObItem = &w.TupleObject, w.items[:]
	default:
		result = &TupleObject{ObItem: make([]Value, size)}
	}
	result.Object.ObType = &PyTuple_Type
	_PyTuple_RESET_HASH_CACHE(result)
	return result
}

// tupleWith is a tuple that is one allocation with its items, as C's tuple,
// which ends in its items: an array of their own costs the display (a, b, c) a
// second allocation.
type tupleWith[A any] struct {
	TupleObject
	items A
}

func tuple_alloc(ts *ThreadState, size int) *TupleObject {
	if size < 0 {
		PyErr_BadInternalCall(ts)
		return nil
	}
	/* Check for overflow */
	// orochi: past allocTooLarge's bound the allocation fails as C's
	// does.
	if uint(size) > (uint(maxSsize)-(sizeofPyTupleObject-
		sizeofPyObjectPtr))/uint(sizeofValue) || allocTooLarge(size*sizeofValue) {
		PyErr_NoMemory(ts)
		return nil
	}
	result := newTupleObject(size)
	_PyTuple_RESET_HASH_CACHE(result)
	return result
}

// The empty tuple singleton is not tracked by the GC.
// It does not contain any Python object.
// Note that tuple subclasses have their own empty instances.

// emptyTuple is (): C's _Py_SINGLETON(tuple_empty), whose hash is
// precomputed.
var emptyTuple = &TupleObject{Object: Object{ObType: &PyTuple_Type}, obHash: _PyTuple_HASH_EMPTY}

func tuple_get_empty() *TupleObject {
	return emptyTuple
}

// PyTuple_New returns a new tuple of size NULL items. orochi: it takes no
// thread state, so a negative size (C's SystemError) panics; an array too
// large for tuple_alloc's check is a negative size here, as its size in
// bytes cannot be made.
func PyTuple_New(size int) *TupleObject {
	var op *TupleObject
	if size == 0 {
		return tuple_get_empty()
	}
	if size < 0 {
		panic("orochi: PyTuple_New: bad argument to internal function")
	}
	op = newTupleObject(size)
	_PyTuple_RESET_HASH_CACHE(op)
	return op
}

// PyTuple_Size returns the length of the tuple op.
func PyTuple_Size(ts *ThreadState, op Value) int {
	if !PyTuple_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	} else {
		return len(asTuple(op).ObItem)
	}
}

// PyTuple_GetItem returns item i of the tuple op.
func PyTuple_GetItem(ts *ThreadState, op Value, i int) Value {
	if !PyTuple_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if i < 0 || i >= len(asTuple(op).ObItem) {
		PyErr_SetString(ts, PyExc_IndexError, "tuple index out of range")
		return NULL
	}
	return asTuple(op).ObItem[i]
}

// PyTuple_SetItem sets item i of the tuple op, which nothing else may see
// yet, to newitem.
func PyTuple_SetItem(ts *ThreadState, op Value, i int, newitem Value) int {
	if !PyTuple_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	if i < 0 || i >= len(asTuple(op).ObItem) {
		PyErr_SetString(ts, PyExc_IndexError,
			"tuple assignment index out of range")
		return -1
	}
	asTuple(op).ObItem[i] = newitem
	return 0
}

// PyTuple_Pack returns the tuple of items. orochi: C takes their number
// and the items as variadic arguments; this takes the items. It cannot
// fail.
func PyTuple_Pack(items ...Value) Value {
	n := len(items)
	if n == 0 {
		return tuple_get_empty().value()
	}

	result := newTupleObject(n)
	_PyTuple_RESET_HASH_CACHE(result)
	copy(result.ObItem, items)
	return result.value()
}

/* Methods */

// tuple_repr is repr(tuple).
func tuple_repr(ts *ThreadState, self Value) Value {
	v := asTuple(self)
	n := PyTuple_GET_SIZE(v)
	if n == 0 {
		return PyUnicode_FromString("()")
	}

	/* While not mutable, it is still possible to end up with a cycle in a
	   tuple through an object that stores itself within a tuple (and thus
	   infinitely asks for the repr of itself). This should only be
	   possible within a type. */
	res := reprEnterItems(ts, self, n)
	if res != 0 {
		if res > 0 {
			return PyUnicode_FromString("(...)")
		}
		return NULL
	}

	var prealloc int
	if n > 1 {
		// "(" + "1" + ", 2" * (len - 1) + ")"
		prealloc = 1 + 1 + (2+1)*(n-1) + 1
	} else {
		// "(1,)"
		prealloc = 4
	}
	writer := PyUnicodeWriter_Create(ts, prealloc)
	if writer == nil {
		goto error
	}

	if PyUnicodeWriter_WriteChar(ts, writer, '(') < 0 {
		goto error
	}

	/* Do repr() on each element. */
	for i := 0; i < n; i++ {
		if i > 0 {
			if PyUnicodeWriter_WriteChar(ts, writer, ',') < 0 {
				goto error
			}
			if PyUnicodeWriter_WriteChar(ts, writer, ' ') < 0 {
				goto error
			}
		}

		if PyUnicodeWriter_WriteRepr(ts, writer, v.ObItem[i]) < 0 {
			goto error
		}
	}

	if n == 1 {
		if PyUnicodeWriter_WriteChar(ts, writer, ',') < 0 {
			goto error
		}
	}
	if PyUnicodeWriter_WriteChar(ts, writer, ')') < 0 {
		goto error
	}

	Py_ReprLeave(ts, self)
	return PyUnicodeWriter_Finish(ts, writer)

error:
	PyUnicodeWriter_Discard(writer)
	Py_ReprLeave(ts, self)
	return NULL
}

/* Below are the official constants from the xxHash specification. Optimizing
   compilers should emit a single "rotate" instruction for the
   _PyTuple_HASH_XXROTATE() expansion. If that doesn't happen for some important
   platform, the macro could be changed to expand to a platform-specific rotate
   spelling instead.
*/
// orochi: Py_uhash_t is uint64.
const (
	_PyTuple_HASH_XXPRIME_1 = 11400714785074694791
	_PyTuple_HASH_XXPRIME_2 = 14029467366897019727
	_PyTuple_HASH_XXPRIME_5 = 2870177450012600261
)

func _PyTuple_HASH_XXROTATE(x uint64) uint64 {
	return (x << 31) | (x >> 33) /* Rotate left 31 bits */
}

const _PyTuple_HASH_EMPTY = _PyTuple_HASH_XXPRIME_5 + (_PyTuple_HASH_XXPRIME_5 ^ 3527539)

// flatTupleHash is tuple_hash of a tuple of a few items that are ints or exact
// strs, which has a hash or gets one here; for others it returns -1. Nothing
// can fail or run for long there, so it checks nothing.
func flatTupleHash(v *TupleObject) Py_hash_t {
	if v.obHash != -1 {
		return v.obHash
	}
	if len(v.ObItem) > 8 {
		return -1
	}
	acc := uint64(_PyTuple_HASH_XXPRIME_5)
	for _, item := range v.ObItem {
		var h Py_hash_t
		if item.O == smallIntObject {
			h = longHashSmall(int64(item.N))
		} else if item.O == nil || item.O.ObType != &PyUnicode_Type {
			return -1
		} else if h = cast[StrObject](item.O).hash; h == -1 {
			return -1
		}
		acc += uint64(h) * _PyTuple_HASH_XXPRIME_2
		acc = _PyTuple_HASH_XXROTATE(acc)
		acc *= _PyTuple_HASH_XXPRIME_1
	}
	acc += uint64(len(v.ObItem)) ^ (_PyTuple_HASH_XXPRIME_5 ^ 3527539)
	if acc == ^uint64(0) {
		acc = 1546275796
	}
	v.obHash = Py_hash_t(acc)
	return v.obHash
}

/* Hash for tuples. This is a slightly simplified version of the xxHash
   non-cryptographic hash:
   - we do not use any parallelism, there is only 1 accumulator.
   - we drop the final mixing since this is just a permutation of the
     output space: it does not help against collisions.
   - at the end, we mangle the length with a single constant.
   For the xxHash specification, see
   https://github.com/Cyan4973/xxHash/blob/master/doc/xxhash_spec.md

   The constants for the hash function are defined in pycore_tuple.h.
*/

func tuple_hash(ts *ThreadState, op Value) Py_hash_t {
	v := asTuple(op)

	acc := uint64(v.obHash)
	if acc != ^uint64(0) { // (Py_uhash_t)-1
		return Py_hash_t(acc)
	}

	if h := flatTupleHash(v); h != -1 {
		return h
	}

	length := len(v.ObItem)
	item := v.ObItem

	/* Hashing an item recurses back into tuple_hash() when that item is
	   itself a tuple, so guard the descent to raise RecursionError rather
	   than overflow the C stack on a deeply nested tuple. */
	// orochi: the count stands in for the C stack depth (see
	// _Py_EnterRecursiveCallTstate).
	if _Py_CheckVisit(ts) {
		return -1
	}
	if _Py_EnterRecursiveCallTstate(ts, " while hashing a tuple") != 0 {
		return -1
	}

	acc = _PyTuple_HASH_XXPRIME_5
	for i := 0; i < length; i++ {
		h := uint64(setHashFast(ts, item[i]))
		if h == ^uint64(0) {
			_Py_LeaveRecursiveCall(ts)
			return -1
		}
		acc += h * _PyTuple_HASH_XXPRIME_2
		acc = _PyTuple_HASH_XXROTATE(acc)
		acc *= _PyTuple_HASH_XXPRIME_1
	}
	_Py_LeaveRecursiveCall(ts)

	/* Add input length, mangled to keep the historical value of hash(()). */
	acc += uint64(length) ^ (_PyTuple_HASH_XXPRIME_5 ^ 3527539)

	if acc == ^uint64(0) {
		acc = 1546275796
	}

	v.obHash = Py_hash_t(acc)

	return Py_hash_t(acc)
}

// tuple_hash_strs returns the hash of a tuple of strs.
func tuple_hash_strs(strs []*StrObject) Py_hash_t {
	acc := uint64(_PyTuple_HASH_XXPRIME_5)
	for _, s := range strs {
		acc += uint64(unicodeHash(s)) * _PyTuple_HASH_XXPRIME_2
		acc = _PyTuple_HASH_XXROTATE(acc)
		acc *= _PyTuple_HASH_XXPRIME_1
	}
	acc += uint64(len(strs)) ^ (_PyTuple_HASH_XXPRIME_5 ^ 3527539)
	if acc == ^uint64(0) {
		acc = 1546275796
	}
	return Py_hash_t(acc)
}

// tuple_length is len(tuple).
func tuple_length(ts *ThreadState, self Value) int {
	a := asTuple(self)
	return len(a.ObItem)
}

// tuple_contains is el in tuple.
func tuple_contains(ts *ThreadState, self, el Value) int {
	a := asTuple(self)
	cmp := 0
	for i := 0; cmp == 0 && i < len(a.ObItem); i++ {
		if i += skipUnequal(a.ObItem[i:], el); i >= len(a.ObItem) {
			break
		}
		cmp = PyObject_RichCompareBool(ts, PyTuple_GET_ITEM(a, i), el, Py_EQ)
	}
	return cmp
}

// tuple_item is tuple's sq_item.
func tuple_item(ts *ThreadState, op Value, i int) Value {
	a := asTuple(op)
	if i < 0 || i >= len(a.ObItem) {
		PyErr_SetString(ts, PyExc_IndexError, "tuple index out of range")
		return NULL
	}
	return a.ObItem[i]
}

// _PyTuple_FromArray returns a new tuple of the items of src. orochi: it
// returns the tuple, as its callers here want; it cannot fail (an array of
// as many items as src exists).
func _PyTuple_FromArray(src []Value) *TupleObject {
	n := len(src)
	if n == 0 {
		return tuple_get_empty()
	}

	tuple := newTupleObject(n)
	_PyTuple_RESET_HASH_CACHE(tuple)
	dst := tuple.ObItem
	for i := 0; i < n; i++ {
		item := src[i]
		dst[i] = item
	}
	return tuple
}

// tupleFromSlice returns a new tuple whose items are items, which the
// caller does not use afterwards: the counterpart of
// _PyTuple_FromStackRefStealOnSuccess, which makes the tuple of the items
// the eval loop's stack holds.
func tupleFromSlice(items []Value) *TupleObject {
	if len(items) == 0 {
		return tuple_get_empty()
	}
	return &TupleObject{Object: Object{ObType: &PyTuple_Type}, ObItem: items, obHash: -1}
}

// _PyTuple_FromArraySteal returns a new tuple whose items are src, which
// the caller does not use afterwards. orochi: the tuple takes src as its
// array, as C takes the references.
func _PyTuple_FromArraySteal(src []Value) Value {
	n := len(src)
	if n == 0 {
		return tuple_get_empty().value()
	}
	tuple := &TupleObject{Object: Object{ObType: &PyTuple_Type}, ObItem: src[:n:n]}
	_PyTuple_RESET_HASH_CACHE(tuple)
	return tuple.value()
}

// tuple_slice returns a[ilow:ihigh].
func tuple_slice(a *TupleObject, ilow, ihigh int) Value {
	if ilow < 0 {
		ilow = 0
	}
	if ihigh > len(a.ObItem) {
		ihigh = len(a.ObItem)
	}
	if ihigh < ilow {
		ihigh = ilow
	}
	if ilow == 0 && ihigh == len(a.ObItem) && PyTuple_CheckExact(a.value()) {
		return a.value()
	}
	if ihigh == ilow {
		// orochi: ilow may be past the end (C's a->ob_item + ilow with
		// the length 0), where Go cannot slice.
		return _PyTuple_FromArray(nil).value()
	}
	return _PyTuple_FromArray(a.ObItem[ilow:ihigh]).value()
}

// PyTuple_GetSlice returns op[i:j] of the tuple op.
func PyTuple_GetSlice(ts *ThreadState, op Value, i, j int) Value {
	if op.IsNULL() || !PyTuple_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return tuple_slice(asTuple(op), i, j)
}

// tuple_concat is tuple + tuple.
func tuple_concat(ts *ThreadState, aa, bb Value) Value {
	a := asTuple(aa)
	if len(a.ObItem) == 0 && PyTuple_CheckExact(bb) {
		return bb
	}
	if !PyTuple_Check(bb) {
		PyErr_Format(ts, PyExc_TypeError,
			"can only concatenate tuple (not \"%.200s\") to tuple",
			Py_TYPE(bb).TpName)
		return NULL
	}
	b := asTuple(bb)

	if len(b.ObItem) == 0 && PyTuple_CheckExact(aa) {
		return aa
	}
	size := len(a.ObItem) + len(b.ObItem)
	if size == 0 {
		return tuple_get_empty().value()
	}

	np := tuple_alloc(ts, size)
	if np == nil {
		return NULL
	}

	copyItems(np.ObItem, a.ObItem)
	copyItems(np.ObItem[len(a.ObItem):], b.ObItem)

	return np.value()
}

// tuple_repeat is tuple * n.
func tuple_repeat(ts *ThreadState, self Value, n int) Value {
	a := asTuple(self)
	input_size := len(a.ObItem)
	if input_size == 0 || n == 1 {
		if PyTuple_CheckExact(self) {
			/* Since tuples are immutable, we can return a shared
			   copy in this case */
			return self
		}
	}
	if input_size == 0 || n <= 0 {
		return tuple_get_empty().value()
	}

	if input_size > maxSsize/n {
		return PyErr_NoMemory(ts)
	}
	output_size := input_size * n

	np := tuple_alloc(ts, output_size)
	if np == nil {
		return NULL
	}

	dest := np.ObItem
	if input_size == 1 {
		elem := a.ObItem[0]
		for i := range dest {
			dest[i] = elem
		}
	} else {
		copy(dest, a.ObItem)

		_Py_memory_repeat(np.ObItem, output_size, input_size)
	}
	return np.value()
}

/*[clinic input]
tuple.index

    value: object
    start: slice_index(accept={int}) = 0
    stop: slice_index(accept={int}, c_default="PY_SSIZE_T_MAX") = sys.maxsize
    /

Return first index of value.

Raises ValueError if the value is not present.
[clinic start generated code]*/

func tuple_index_impl(ts *ThreadState, self *TupleObject, value Value, start, stop int) Value {
	var i int

	if start < 0 {
		start += len(self.ObItem)
		if start < 0 {
			start = 0
		}
	}
	if stop < 0 {
		stop += len(self.ObItem)
	} else if stop > len(self.ObItem) {
		stop = len(self.ObItem)
	}
	for i = start; i < stop; i++ {
		if i += skipUnequal(self.ObItem[i:stop], value); i >= stop {
			break
		}
		cmp := PyObject_RichCompareBool(ts, self.ObItem[i], value, Py_EQ)
		if cmp > 0 {
			return PyLong_FromSsize_t(i)
		} else if cmp < 0 {
			return NULL
		}
	}
	PyErr_SetString(ts, PyExc_ValueError, "tuple.index(x): x not in tuple")
	return NULL
}

/*[clinic input]
tuple.count

     value: object
     /

Return number of occurrences of value.
[clinic start generated code]*/

func tuple_count_impl(ts *ThreadState, self *TupleObject, value Value) Value {
	count := 0
	var i int

	for i = 0; i < len(self.ObItem); i++ {
		if i += skipUnequal(self.ObItem[i:], value); i >= len(self.ObItem) {
			break
		}
		cmp := PyObject_RichCompareBool(ts, self.ObItem[i], value, Py_EQ)
		if cmp > 0 {
			count++
		} else if cmp < 0 {
			return NULL
		}
	}
	return PyLong_FromSsize_t(count)
}

// tuple_richcompare is tuple's tp_richcompare.
func tuple_richcompare(ts *ThreadState, v, w Value, op int) Value {
	if _Py_CheckVisit(ts) {
		return NULL
	}
	var vt, wt *TupleObject
	var i int
	var vlen, wlen int

	if !PyTuple_Check(v) || !PyTuple_Check(w) {
		return Py_NotImplemented
	}

	vt = asTuple(v)
	wt = asTuple(w)

	vlen = len(vt.ObItem)
	wlen = len(wt.ObItem)

	/* Note:  the corresponding code for lists has an "early out" test
	 * here when op is EQ or NE and the lengths differ.  That pays there,
	 * but Tim was unable to find any real code where EQ/NE tuple
	 * compares don't have the same length, so testing for it here would
	 * have cost without benefit.
	 */

	/* Search for the first index where items are different.
	 * Note that because tuples are immutable, it's safe to reuse
	 * vlen and wlen across the comparison calls.
	 */
	budget := quietKeyBudget
	for i = 0; i < vlen && i < wlen; i++ {
		// orochi: most items need no call of a comparison slot. The budget
		// is for the items of nested tuples, of all of them together.
		if Is(vt.ObItem[i], wt.ObItem[i]) {
			continue
		}
		k := quietEqual(vt.ObItem[i], wt.ObItem[i], budget)
		if k > 0 {
			budget = k
			continue
		}
		if k < 0 {
			k = richCompareTruth(ts, vt.ObItem[i], wt.ObItem[i], Py_EQ)
		}
		if k < 0 {
			return NULL
		}
		if k == 0 {
			break
		}
	}

	if i >= vlen || i >= wlen {
		/* No more items to compare -- compare sizes */
		return Py_RETURN_RICHCOMPARE(vlen, wlen, op)
	}

	/* We have an item that differs -- shortcuts for EQ/NE */
	if op == Py_EQ {
		return Py_False
	}
	if op == Py_NE {
		return Py_True
	}

	/* Compare the final item again using the proper operator */
	return PyObject_RichCompare(ts, vt.ObItem[i], wt.ObItem[i], op)
}

/*[clinic input]
@classmethod
tuple.__new__ as tuple_new
    iterable: object(c_default="NULL") = ()
    /

Built-in immutable sequence.

If no argument is given, the constructor returns an empty tuple.
If iterable is specified the tuple is initialized from iterable's items.

If the argument is a tuple, the return value is the same object.
[clinic start generated code]*/

func tuple_new_impl(ts *ThreadState, typ *TypeObject, iterable Value) Value {
	if typ != &PyTuple_Type {
		return tuple_subtype_new(ts, typ, iterable)
	}

	if iterable.IsNULL() {
		return tuple_get_empty().value()
	} else {
		return PySequence_Tuple(ts, iterable)
	}
}

// tuple_vectorcall is tuple(iterable=(), /).
func tuple_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	if !_PyArg_NoKwnames(ts, "tuple", kwnames) {
		return NULL
	}

	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "tuple", nargs, 0, 1) {
		return NULL
	}

	if nargs != 0 {
		return tuple_new_impl(ts, asType(typ), args[0])
	} else {
		return tuple_get_empty().value()
	}
}

// tuple_subtype_new makes an instance of type, a subclass of tuple, with the
// items of iterable.
// orochi: C allocates with type's tp_alloc, which is PyType_GenericAlloc
// for every type here (orochi has no tp_alloc slot); the items are a new
// array of NULLs, which this fills in.
func tuple_subtype_new(ts *ThreadState, typ *TypeObject, iterable Value) Value {
	var tmp, newobj Value
	var n int

	if typ.structseq != nil {
		// orochi: a __new__ that Python code gave the type hides its own from
		// the check of tp_new_wrapper. C makes an object without the fields.
		return PyErr_Format(ts, PyExc_TypeError, "tuple.__new__(%s) is not safe, use %s.__new__()", typ.TpName, typ.TpName)
	}
	tmp = tuple_new_impl(ts, &PyTuple_Type, iterable)
	if tmp.IsNULL() {
		return NULL
	}
	/* This may allocate an empty tuple that is not the global one. */
	n = PyTuple_GET_SIZE(asTuple(tmp))
	if typ.layout.bare && typ.TpFinalize == nil {
		// orochi: a named tuple and the like: one allocation with its items, as
		// a tuple is.
		t := newTupleObject(n)
		t.Object.ObType = typ
		copy(t.ObItem, asTuple(tmp).ObItem)
		return t.value()
	}
	newobj = PyType_GenericAlloc(ts, typ, n)
	if newobj.IsNULL() {
		return NULL
	}
	asTuple(newobj).ObItem = make([]Value, n)
	copy(asTuple(newobj).ObItem, asTuple(tmp).ObItem)

	_PyTuple_RESET_HASH_CACHE(asTuple(newobj))

	return newobj
}

// tuple_subscript is tuple[item].
func tuple_subscript(ts *ThreadState, op, item Value) Value {
	self := asTuple(op)
	if _PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)
		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if i < 0 {
			i += PyTuple_GET_SIZE(self)
		}
		return tuple_item(ts, op, i)
	} else if PySlice_Check(item) {
		var start, stop, step, slicelength, i int
		var cur uint
		var it Value
		var src, dest []Value

		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return NULL
		}
		slicelength = PySlice_AdjustIndices(PyTuple_GET_SIZE(self), &start,
			&stop, step)

		if slicelength <= 0 {
			return tuple_get_empty().value()
		} else if start == 0 && step == 1 &&
			slicelength == PyTuple_GET_SIZE(self) &&
			PyTuple_CheckExact(op) {
			return op
		} else {
			result := tuple_alloc(ts, slicelength)
			if result == nil {
				return NULL
			}

			src = self.ObItem
			dest = result.ObItem
			for cur, i = uint(start), 0; i < slicelength; cur, i = cur+uint(step), i+1 {
				it = src[cur]
				dest[i] = it
			}

			return result.value()
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"tuple indices must be integers or slices, not %.200s",
			Py_TYPE(item).TpName)
		return NULL
	}
}

/*[clinic input]
tuple.__getnewargs__
[clinic start generated code]*/

func tuple___getnewargs___impl(ts *ThreadState, self *TupleObject) Value {
	// Py_BuildValue("(N)", tuple_slice(self, 0, Py_SIZE(self)))
	return PyTuple_Pack(tuple_slice(self, 0, len(self.ObItem)))
}

const tuple_class_getitem_doc = "Tuples are generic over the types of their contents.\n\n" +
	"For example, use ``tuple[int, str]`` for a pair whose first element\n" +
	"is an int and second element is a string.\n\n" +
	"Tuples also support the form ``tuple[T, ...]`` to indicate\n" +
	"an arbitrary length tuple of elements of type T."

/* The following function breaks the notion that tuples are immutable:
   it changes the size of a tuple.  We get away with this only if there
   is only one module referencing the object.  You can also think of it
   as creating a new tuple object and destroying the old one, only more
   efficiently.  In any case, don't use this if the tuple may already be
   known to some other part of the code. */

// _PyTuple_Resize resizes the tuple *pv to newsize items. orochi: the
// items added are NULL; the tuple keeps its array when it shrinks.
func _PyTuple_Resize(ts *ThreadState, pv *Value, newsize int) int {
	var v *TupleObject
	var oldsize int

	if pv.IsNULL() || !Py_IS_TYPE(*pv, &PyTuple_Type) || newsize < 0 {
		*pv = NULL
		PyErr_BadInternalCall(ts)
		return -1
	}
	v = asTuple(*pv)

	oldsize = len(v.ObItem)
	if oldsize == newsize {
		return 0
	}
	if newsize == 0 {
		*pv = tuple_get_empty().value()
		return 0
	}
	if oldsize == 0 {
		/* The empty tuple is statically allocated so we never
		   resize it in-place. */
		// orochi: PyTuple_New has no errors; tuple_alloc has them.
		op := tuple_alloc(ts, newsize)
		if op == nil {
			*pv = NULL
			return -1
		}
		*pv = op.value()
		return 0
	}

	/* Check for overflow */
	if uint(newsize) > (uint(maxSsize)-(sizeofPyTupleObject-
		sizeofPyObjectPtr))/uint(sizeofValue) {
		*pv = NULL
		PyErr_NoMemory(ts)
		return -1
	}
	/* DECREF items deleted by shrinkage */
	for i := newsize; i < oldsize; i++ {
		v.ObItem[i] = NULL
	}
	// PyObject_GC_Resize(PyTupleObject, v, newsize)
	if newsize <= cap(v.ObItem) {
		/* Zero out items added by growing */
		v.ObItem = v.ObItem[:newsize]
		clear(v.ObItem[min(oldsize, newsize):])
	} else {
		// orochi: past allocTooLarge's bound the resize fails as C's
		// does: *pv = NULL; PyObject_GC_Del(v); return -1 with
		// MemoryError.
		if allocTooLarge(newsize * sizeofValue) {
			*pv = NULL
			PyErr_NoMemory(ts)
			return -1
		}
		items := make([]Value, newsize)
		copy(items, v.ObItem)
		v.ObItem = items
	}
	return 0
}

/*********************** Tuple Iterator **************************/

// _PyTupleIterObject is a tuple_iterator.
type _PyTupleIterObject struct {
	Object
	itIndex int
	itSeq   *TupleObject /* Set to NULL when iterator is exhausted */
}

// PyTupleIter_Type is tuple_iterator.
var PyTupleIter_Type TypeObject

// tupleiter_next is next() of a tuple_iterator.
func tupleiter_next(ts *ThreadState, self Value) Value {
	it := cast[_PyTupleIterObject](self.O)
	var seq *TupleObject
	var item Value

	seq = it.itSeq
	if seq == nil {
		return NULL
	}

	index := it.itIndex
	if index < PyTuple_GET_SIZE(seq) {
		it.itIndex = index + 1
		item = PyTuple_GET_ITEM(seq, index)
		return item
	}

	it.itSeq = nil
	return NULL
}

// tupleiter_len is the iterator's __length_hint__().
func tupleiter_len(ts *ThreadState, self Value) Value {
	it := cast[_PyTupleIterObject](self.O)
	length := 0
	if it.itSeq != nil {
		length = PyTuple_GET_SIZE(it.itSeq) - it.itIndex
	}
	return PyLong_FromSsize_t(length)
}

// tupleiter_reduce is the iterator's __reduce__().
func tupleiter_reduce(ts *ThreadState, self Value) Value {
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	// orochi: Py_BuildValue's "N" returns NULL, keeping the exception,
	// when _PyEval_GetBuiltin failed.
	if iter.IsNULL() {
		return NULL
	}

	/* _PyEval_GetBuiltin can invoke arbitrary code,
	 * call must be before access of iterator pointers.
	 * see issue #101765 */
	it := cast[_PyTupleIterObject](self.O)

	if it.itSeq != nil {
		return PyTuple_Pack(iter, PyTuple_Pack(it.itSeq.value()), PyLong_FromSsize_t(it.itIndex))
	}
	return PyTuple_Pack(iter, PyTuple_Pack(tuple_get_empty().value())) // Py_BuildValue("N(())", iter)
}

// tupleiter_setstate is the iterator's __setstate__().
func tupleiter_setstate(ts *ThreadState, self, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	it := cast[_PyTupleIterObject](self.O)
	index := PyLong_AsSsize_t(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if it.itSeq != nil {
		if index < 0 {
			index = 0
		} else if index > PyTuple_GET_SIZE(it.itSeq) {
			index = PyTuple_GET_SIZE(it.itSeq) /* exhausted iterator */
		}
		it.itIndex = index
	}
	return Py_None
}

// orochi: length_hint_doc and reduce_doc are setobject.go's, setstate_doc
// rangeobject.go's (C defines them in each file).

// tuple_iter is iter(tuple).
func tuple_iter(ts *ThreadState, seq Value) Value {
	if !PyTuple_Check(seq) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	it := &_PyTupleIterObject{Object: Object{ObType: &PyTupleIter_Type}}
	it.itIndex = 0
	it.itSeq = asTuple(seq)
	return valueOf(it)
}

// The argument handling of Objects/clinic/tupleobject.c.h.

func tuple_index(ts *ThreadState, self Value, args []Value) Value {
	var return_value Value
	var value Value
	start := 0
	stop := maxSsize // PY_SSIZE_T_MAX
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "index", nargs, 1, 3) {
		goto exit
	}
	value = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if !_PyEval_SliceIndexNotNone(ts, args[1], &start) {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	if !_PyEval_SliceIndexNotNone(ts, args[2], &stop) {
		goto exit
	}
skip_optional:
	return_value = tuple_index_impl(ts, asTuple(self), value, start, stop)

exit:
	return return_value
}

func tuple_count(ts *ThreadState, self, value Value) Value {
	return tuple_count_impl(ts, asTuple(self), value)
}

func tuple_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var return_value Value
	base_tp := &PyTuple_Type
	var iterable Value

	if (typ == base_tp || isFunc(typ.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "tuple", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "tuple", PyTuple_GET_SIZE(args), 0, 1) {
		goto exit
	}
	if PyTuple_GET_SIZE(args) < 1 {
		goto skip_optional
	}
	iterable = PyTuple_GET_ITEM(args, 0)
skip_optional:
	return_value = tuple_new_impl(ts, typ, iterable)

exit:
	return return_value
}

func tuple___getnewargs__(ts *ThreadState, self Value) Value {
	return tuple___getnewargs___impl(ts, asTuple(self))
}

// The docstrings of Objects/clinic/tupleobject.c.h.
const (
	tuple_index__doc__ = "index($self, value, start=0, stop=sys.maxsize, /)\n--\n\n" +
		"Return first index of value.\n\n" +
		"Raises ValueError if the value is not present."
	tuple_count__doc__ = "count($self, value, /)\n--\n\n" +
		"Return number of occurrences of value."
	tuple_new__doc__ = "tuple(iterable=(), /)\n--\n\n" +
		"Built-in immutable sequence.\n\n" +
		"If no argument is given, the constructor returns an empty tuple.\n" +
		"If iterable is specified the tuple is initialized from iterable's items.\n\n" +
		"If the argument is a tuple, the return value is the same object."
	tuple___getnewargs____doc__ = "__getnewargs__($self, /)\n--\n\n"
)

var (
	TUPLE_INDEX_METHODDEF = PyMethodDef{MlName: "index", MlMeth: methFastcall(tuple_index),
		MlFlags: METH_FASTCALL, MlDoc: tuple_index__doc__}
	TUPLE_COUNT_METHODDEF = PyMethodDef{MlName: "count", MlMeth: methO(tuple_count),
		MlFlags: METH_O, MlDoc: tuple_count__doc__}
	TUPLE___GETNEWARGS___METHODDEF = PyMethodDef{MlName: "__getnewargs__", MlMeth: methNoargs(tuple___getnewargs__),
		MlFlags: METH_NOARGS, MlDoc: tuple___getnewargs____doc__}
)

var tuple_slots = TypeSlots{
	PySequenceMethods: PySequenceMethods{
		SqLength:   tuple_length,
		SqConcat:   tuple_concat,
		SqRepeat:   tuple_repeat,
		SqItem:     tuple_item,
		SqContains: tuple_contains,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:    tuple_length,
		MpSubscript: tuple_subscript,
	},
}

func init() {
	PyTuple_Type = TypeObject{
		TpName:      "tuple",
		TpBasicsize: sizeofPyTupleObject - sizeofPyObjectPtr,
		TpItemsize:  sizeofPyObjectPtr,
		TpRepr:      tuple_repr,
		TypeSlots:   &tuple_slots,
		TpHash:      tuple_hash,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_BASETYPE | Py_TPFLAGS_TUPLE_SUBCLASS |
			_Py_TPFLAGS_MATCH_SELF | Py_TPFLAGS_SEQUENCE,
		TpDoc:         tuple_new__doc__,
		TpRichcompare: tuple_richcompare,
		TpIter:        tuple_iter,
		TpMethods: []PyMethodDef{
			TUPLE___GETNEWARGS___METHODDEF,
			TUPLE_INDEX_METHODDEF,
			TUPLE_COUNT_METHODDEF,
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: tuple_class_getitem_doc},
		},
		TpNew:        tuple_new,
		TpVectorcall: tuple_vectorcall,
		layout:       layoutOf[TupleObject](0),
	}

	PyTupleIter_Type = TypeObject{
		fastIter:    fastIterTuple,
		TpName:      "tuple_iterator",
		TpBasicsize: 32, // sizeof(_PyTupleIterObject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  tupleiter_next,
		TpMethods: []PyMethodDef{
			{MlName: "__length_hint__", MlMeth: methNoargs(tupleiter_len), MlFlags: METH_NOARGS,
				MlDoc: length_hint_doc},
			{MlName: "__reduce__", MlMeth: methNoargs(tupleiter_reduce), MlFlags: METH_NOARGS,
				MlDoc: reduce_doc},
			{MlName: "__setstate__", MlMeth: methO(tupleiter_setstate), MlFlags: METH_O,
				MlDoc: setstate_doc},
		},
		layout: layoutOf[_PyTupleIterObject](0),
	}

	registerStaticType(&PyTuple_Type)
	registerStaticType(&PyTupleIter_Type)
}

// tupleFromRegs is the tuple of the registers of BUILD_TUPLE: new, in one
// allocation with its items, or the empty tuple.
//
//go:noinline
func tupleFromRegs(items []Value) *TupleObject {
	if len(items) == 0 {
		return tuple_get_empty()
	}
	t := newTupleObject(len(items))
	copy(t.ObItem, items)
	return t
}
