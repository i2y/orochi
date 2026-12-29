// Translates Objects/listobject.c of CPython 3.15.3, with the argument
// handling of Objects/clinic/listobject.c.h and the list API of
// Include/cpython/listobject.h and Include/internal/pycore_list.h: list,
// its iterator and reverse iterator, list.sort (the timsort of
// Objects/listsort.txt with its comparison specializations) and the list C
// API.
//
// orochi: the items of a list are a Go slice, ObItem, whose length is C's
// ob_size; C's ob_item == NULL is ObItem == nil. allocated is kept as C
// keeps it (the slice's capacity is never smaller), so that list_resize
// grows and shrinks the array as C does, __sizeof__ reports C's sizes and
// list.sort sees mutation as C does (allocated is -1 while it sorts). Items
// a list drops are cleared from its array, so that it does not keep them
// alive. Deallocation, reference counts, the freelists of lists and list
// iterators, GC traversal and clearing (list_traverse, list_clear_slot,
// listiter_traverse, listreviter_traverse), critical sections, the code of
// the free-threaded build (list_allocate_array, list_capacity,
// _PyList_GetItemRefNoLock, ...) and _PyList_DebugMallocStats disappear.
// The fixed version tag of list (_Py_TYPE_VERSION_LIST) is left out: list
// gets its tag as the other static types do. Where C checks that the size
// in bytes of an array of PyObject pointers does not overflow, the check
// is made with the size of orochi's items (sizeofValue), so that the
// arrays Go cannot make raise MemoryError, as C's failed allocations do;
// an array that fits but is more than the machine has ends the process (Go
// has no failing allocation).

package vm

import (
	"bytes"
	"unsafe"
)

// ListObject is a list: CPython's PyListObject.
type ListObject struct {
	Object
	// ObItem holds the items: C's ob_item[0:ob_size]. list.sort() and
	// list.pop() rely on its length being ob_size.
	ObItem []Value
	// allocated is how many items the array of ObItem has room for, as C's
	// allocated and as sys.getsizeof shows it. The capacity of ObItem is at
	// least that, and more when list_resize gave the array more (listRoom);
	// the array belongs to the list alone.
	//
	//     0 <= ob_size <= allocated
	//     len(list) == ob_size
	//     ob_item == NULL implies ob_size == allocated == 0
	//     list.sort() temporarily sets allocated to -1 to detect mutations.
	allocated int
}

// orochi: sizeofPyObjectPtr, C's sizeof(PyObject *) for the sizes Python
// code sees (__sizeof__), is structseq.go's.

// sizeofValue is the size of an item of the array of a list or a tuple: a
// Value (C's items are 8-byte pointers).
const sizeofValue = int(unsafe.Sizeof(Value{}))

// PyList_Type is list.
var PyList_Type TypeObject

// PyList_Check reports whether v is a list.
func PyList_Check(v Value) bool {
	return PyType_FastSubclass(Py_TYPE(v), Py_TPFLAGS_LIST_SUBCLASS)
}

// PyList_CheckExact reports whether v is an exact list.
func PyList_CheckExact(v Value) bool { return Py_IS_TYPE(v, &PyList_Type) }

// asList returns the list v refers to, which must be a list.
func asList(v Value) *ListObject { return cast[ListObject](v.O) }

// value returns the Value that refers to l.
func (l *ListObject) value() Value { return Value{O: &l.Object} }

// PyList_GET_SIZE returns the length of l.
func PyList_GET_SIZE(l *ListObject) int { return len(l.ObItem) }

// PyList_GET_ITEM returns item i of l, which must be in range.
func PyList_GET_ITEM(l *ListObject, i int) Value { return l.ObItem[i] }

// PyList_SET_ITEM sets item i of l, which must be in range, to v.
func PyList_SET_ITEM(l *ListObject, i int, v Value) { l.ObItem[i] = v }

// _PyList_ITEMS returns the items of l.
func _PyList_ITEMS(l *ListObject) []Value { return l.ObItem }

// list_err is the message of the IndexError of reading past the end.
const list_err = "list index out of range"

// growthCheckSize is the size from which on container_check_growth checks.
const growthCheckSize = 2048

// container_check_growth is the check of the bounds of the Run, without
// steps, for a method that makes a container of size items longer, which
// calls it before it reads the container: another thread can run in it.
// orochi: any(map(l.append, l)) and l.extend(map(abs, l)) are loops of Go
// code without end and without another check. The methods that are called most
// check only where the container needs room.
func container_check_growth(ts *ThreadState, size int) int {
	if size < growthCheckSize {
		return 0
	}
	return _PyIter_CheckBounds(ts, 0)
}

/* Ensure ob_item has room for at least newsize elements, and set
 * ob_size to newsize.  If newsize > ob_size on entry, the content
 * of the new slots at exit is undefined heap trash; it's the caller's
 * responsibility to overwrite them with sane values.
 * The number of allocated elements may grow, shrink, or stay the same.
 * Failure is impossible if newsize <= self.allocated on entry, although
 * that partly relies on an assumption that the system realloc() never
 * fails when passed a number of bytes <= the number of bytes last
 * allocated (the C standard doesn't guarantee this, but it's hard to
 * imagine a realloc implementation where it wouldn't be true).
 * Note that self->ob_item may change, and even if newsize is less
 * than ob_size on entry.
 */
// orochi: the slots a shrinking list drops are cleared, so that the list
// does not keep the items the caller moved or dropped alive.
func list_resize(ts *ThreadState, self *ListObject, newsize int) int {
	var new_allocated uint
	allocated := self.allocated

	/* Bypass realloc() when a previous overallocation is large enough
	   to accommodate the newsize.  If the newsize falls lower than half
	   the allocated size, then proceed with the realloc() to shrink the list.
	   gh-158592: do not shrink a small list, the realloc() cost is bigger
	   than the memory we get back.
	*/
	if allocated >= newsize && (newsize >= (allocated>>1) || allocated <= LIST_SMALL_ALLOCATED) {
		// Py_SET_SIZE(self, newsize)
		// orochi: the slots past the new size are cleared, as the list must
		// not keep what it dropped alive; one slot, which a pop or a
		// del of the last item leaves, is a store (clear is a call).
		if n := len(self.ObItem); newsize < n {
			if newsize == n-1 {
				self.ObItem[newsize] = NULL
			} else {
				clear(self.ObItem[newsize:])
			}
		}
		self.ObItem = self.ObItem[:newsize]
		return 0
	}

	/* This over-allocates proportional to the list size, making room
	 * for additional growth.  The over-allocation is mild, but is
	 * enough to give linear-time amortized behavior over a long
	 * sequence of appends() in the presence of a poorly-performing
	 * system realloc().
	 * Add padding to make the allocated size multiple of 4.
	 * The growth pattern is:  0, 4, 8, 16, 24, 32, 40, 52, 64, 76, ...
	 * Note: new_allocated won't overflow because the largest possible value
	 *       is PY_SSIZE_T_MAX * (9 / 8) + 6 which always fits in a size_t.
	 */
	new_allocated = (uint(newsize) + uint(newsize>>3) + 6) &^ 3
	/* Do not overallocate if the new size is closer to overallocated size
	 * than to the old size.
	 */
	if newsize-len(self.ObItem) > int(new_allocated-uint(newsize)) {
		new_allocated = (uint(newsize) + 3) &^ 3
	}

	if newsize == 0 {
		new_allocated = 0
	}

	// orochi: C's realloc mostly grows the array where it is; Go has none, so
	// the array of a list that is not short may have more room than allocated
	// says (listRoom).
	grows := new_allocated > listRoomMin && newsize > allocated
	if n := len(self.ObItem); grows && new_allocated <= uint(cap(self.ObItem)) {
		self.ObItem = self.ObItem[:newsize]
		clear(self.ObItem[n:])
		self.allocated = int(new_allocated)
		return 0
	}

	var items []Value
	// orochi: an allocation past allocTooLarge's bound is C's failed
	// realloc.
	if new_allocated <= uint(maxSsize)/uint(sizeofValue) && !allocTooLarge(int(new_allocated)*sizeofValue) {
		// PyMem_Realloc(self->ob_item, target_bytes)
		room := int(new_allocated)
		if grows {
			room = listRoom(room)
		}
		items = make([]Value, newsize, room)
		copy(items, self.ObItem)
	} else {
		// integer overflow
		items = nil
	}
	if items == nil {
		PyErr_NoMemory(ts)
		return -1
	}
	self.ObItem = items
	self.allocated = int(new_allocated)
	return 0
}

// listRoomMin is the allocated size up to which the array of a list has no
// more room than that.
const listRoomMin = 32

// listRoom returns the number of items that the array of a growing list gets
// room for when C's allocated becomes allocated, over listRoomMin. C grows a
// list by an eighth and relies on realloc, which mostly has nothing to copy.
// An array of Go is allocated and copied at each step, which made an append
// to a long list cost nearly three times what it costs in CPython. So the
// array gets a third more, over 64 Ki items a ninth more, and what Go's
// allocator rounds that up to. Short lists, which are many, get no more than
// C's, nor does a large array when the memory has a limit, which counts such
// arrays.
func listRoom(allocated int) int {
	n := allocated + allocated/3
	if allocated > 64<<10 {
		n = allocated + allocated/9
	}
	size := n * sizeofValue
	if size >= memLargeAlloc && memLimit.Load() != noMemoryLimit {
		return allocated
	}
	// Go keeps a header of 8 bytes in a small block of more than 512 bytes
	// that holds pointers.
	if size <= memLargeAlloc-8 {
		return (byteAllocCapacity(size+8) - 8) / sizeofValue
	}
	return byteAllocCapacity(size) / sizeofValue
}

// list_preallocate_exact gives the list self, whose ob_item is NULL, room
// for size items (rounded up to an even number); its size stays 0.
func list_preallocate_exact(ts *ThreadState, self *ListObject, size int) int {
	/* Since the Python memory allocator has granularity of 16 bytes on 64-bit
	 * platforms (8 on 32-bit), there is no benefit of allocating space for
	 * the odd number of items, and there is no drawback of rounding the
	 * allocated size up to the nearest even number.
	 */
	size = (size + 1) &^ 1
	// PyMem_New(PyObject*, size); orochi: past allocTooLarge's bound it
	// fails as C's malloc does.
	if uint(size) > uint(maxSsize)/uint(sizeofValue) || allocTooLarge(size*sizeofValue) {
		PyErr_NoMemory(ts)
		return -1
	}
	items := make([]Value, 0, size)
	self.ObItem = items
	self.allocated = size
	return 0
}

// PyList_New returns a new list of size NULL items. orochi: C raises
// SystemError (PyErr_BadInternalCall) for a negative size; this function
// takes no thread state, so a negative size panics.
func PyList_New(size int) *ListObject {
	if size < 0 {
		panic("orochi: PyList_New: bad argument to internal function")
	}

	op := &ListObject{Object: Object{ObType: &PyList_Type}}
	if size <= 0 {
		op.ObItem = nil
	} else {
		op.ObItem = make([]Value, size)
	}
	op.allocated = size
	return op
}

// listFromSlice returns a new list whose items are items, which the caller
// does not use afterwards: the counterpart of
// _PyList_FromStackRefStealOnSuccess, which makes the list of the items the
// eval loop's stack holds.
func listFromSlice(items []Value) *ListObject {
	if len(items) == 0 {
		return PyList_New(0)
	}
	// The room behind items may belong to another slice of its array, and a
	// list grows into the room that it has.
	return &ListObject{Object: Object{ObType: &PyList_Type}, ObItem: items[:len(items):len(items)], allocated: len(items)}
}

// list_new_prealloc returns a new empty list with room for size items
// (size > 0).
func list_new_prealloc(ts *ThreadState, size int) *ListObject {
	op := PyList_New(0)
	// PyMem_New(PyObject *, size); orochi: past allocTooLarge's bound it
	// fails as C's malloc does.
	if uint(size) > uint(maxSsize)/uint(sizeofValue) || allocTooLarge(size*sizeofValue) {
		PyErr_NoMemory(ts)
		return nil
	}
	op.ObItem = make([]Value, 0, size)
	op.allocated = size
	return op
}

// PyList_Size returns the length of the list op.
func PyList_Size(ts *ThreadState, op Value) int {
	if !PyList_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	} else {
		return PyList_GET_SIZE(asList(op))
	}
}

// valid_index reports whether 0 <= i < limit.
func valid_index(i, limit int) bool {
	/* The cast to size_t lets us use just a single comparison
	   to check whether i is in the range: 0 <= i < limit.

	   See:  Section 14.2 "Bounds Checking" in the Agner Fog
	   optimization manual found at:
	   https://www.agner.org/optimize/optimizing_cpp.pdf
	*/
	return uint(i) < uint(limit)
}

// list_get_item_ref returns item i of op, or NULL (without an exception)
// when i is out of range.
func list_get_item_ref(op *ListObject, i int) Value {
	if !valid_index(i, len(op.ObItem)) {
		return NULL
	}
	return PyList_GET_ITEM(op, i)
}

// PyList_GetItem returns item i of the list op.
func PyList_GetItem(ts *ThreadState, op Value, i int) Value {
	if !PyList_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if !valid_index(i, len(asList(op).ObItem)) {
		PyErr_SetString(ts, PyExc_IndexError, list_err)
		return NULL
	}
	return asList(op).ObItem[i]
}

// PyList_GetItemRef returns item i of the list op.
func PyList_GetItemRef(ts *ThreadState, op Value, i int) Value {
	if !PyList_Check(op) {
		PyErr_SetString(ts, PyExc_TypeError, "expected a list")
		return NULL
	}
	item := list_get_item_ref(asList(op), i)
	if item.IsNULL() {
		PyErr_SetString(ts, PyExc_IndexError, list_err)
		return NULL
	}
	return item
}

// _PyList_GetItemRef returns item i of list, or NULL without an exception.
func _PyList_GetItemRef(list *ListObject, i int) Value {
	return list_get_item_ref(list, i)
}

// PyList_SetItem sets item i of the list op to newitem.
func PyList_SetItem(ts *ThreadState, op Value, i int, newitem Value) int {
	if !PyList_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	var ret int
	self := asList(op)
	if !valid_index(i, len(self.ObItem)) {
		PyErr_SetString(ts, PyExc_IndexError,
			"list assignment index out of range")
		ret = -1
		goto end
	}
	self.ObItem[i] = newitem
	ret = 0
end:
	return ret
}

// ins1 inserts v before index where of self.
func ins1(ts *ThreadState, self *ListObject, where int, v Value) int {
	n := len(self.ObItem)
	if v.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1
	}

	if list_resize(ts, self, n+1) < 0 {
		return -1
	}

	if where < 0 {
		where += n
		if where < 0 {
			where = 0
		}
	}
	if where > n {
		where = n
	}
	items := self.ObItem
	for i := n - 1; i >= where; i-- {
		items[i+1] = items[i]
	}
	items[where] = v
	return 0
}

// PyList_Insert inserts newitem before index where of the list op.
func PyList_Insert(ts *ThreadState, op Value, where int, newitem Value) int {
	if !PyList_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	self := asList(op)
	return ins1(ts, self, where, newitem)
}

/* internal, used by _PyList_AppendTakeRef */
func _PyList_AppendTakeRefListResize(ts *ThreadState, self *ListObject, newitem Value) int {
	length := len(self.ObItem)
	if list_resize(ts, self, length+1) < 0 {
		return -1
	}
	self.ObItem[length] = newitem
	return 0
}

// _PyList_AppendTakeRef appends newitem to self.
func _PyList_AppendTakeRef(ts *ThreadState, self *ListObject, newitem Value) int {
	length := len(self.ObItem)
	allocated := self.allocated
	if allocated > length {
		// PyList_SET_ITEM(self, len, newitem); Py_SET_SIZE(self, len + 1)
		self.ObItem = self.ObItem[:length+1]
		self.ObItem[length] = newitem
		return 0
	}
	return _PyList_AppendTakeRefListResize(ts, self, newitem)
}

// PyList_Append appends newitem to the list op.
func PyList_Append(ts *ThreadState, op, newitem Value) int {
	if PyList_Check(op) && !newitem.IsNULL() {
		return _PyList_AppendTakeRef(ts, asList(op), newitem)
	}
	PyErr_BadInternalCall(ts)
	return -1
}

/* Methods */

// list_repr_impl is repr() of the non-empty list v.
func list_repr_impl(ts *ThreadState, v *ListObject) Value {
	var prealloc int
	var writer *PyUnicodeWriter
	var item Value

	res := reprEnterItems(ts, v.value(), len(v.ObItem))
	if res != 0 {
		if res > 0 {
			return PyUnicode_FromString("[...]")
		}
		return NULL
	}

	/* "[" + "1" + ", 2" * (len - 1) + "]" */
	prealloc = 1 + 1 + (2+1)*(len(v.ObItem)-1) + 1
	writer = PyUnicodeWriter_Create(ts, prealloc)
	if writer == nil {
		goto error
	}

	if PyUnicodeWriter_WriteChar(ts, writer, '[') < 0 {
		goto error
	}

	/* Do repr() on each element.  Note that this may mutate the list,
	   so must refetch the list size on each iteration. */
	for i := 0; i < len(v.ObItem); i++ {
		/* Hold a strong reference since repr(item) can mutate the list */
		item = v.ObItem[i]

		if i > 0 {
			if PyUnicodeWriter_WriteChar(ts, writer, ',') < 0 {
				goto error
			}
			if PyUnicodeWriter_WriteChar(ts, writer, ' ') < 0 {
				goto error
			}
		}

		if PyUnicodeWriter_WriteRepr(ts, writer, item) < 0 {
			goto error
		}
		item = NULL
	}

	if PyUnicodeWriter_WriteChar(ts, writer, ']') < 0 {
		goto error
	}

	Py_ReprLeave(ts, v.value())
	return PyUnicodeWriter_Finish(ts, writer)

error:
	PyUnicodeWriter_Discard(writer)
	Py_ReprLeave(ts, v.value())
	return NULL
}

// list_repr is repr(list).
func list_repr(ts *ThreadState, self Value) Value {
	if PyList_GET_SIZE(asList(self)) == 0 {
		return PyUnicode_FromString("[]")
	}
	v := asList(self)
	return list_repr_impl(ts, v)
}

// list_length is len(list).
func list_length(ts *ThreadState, a Value) int {
	return PyList_GET_SIZE(asList(a))
}

// list_contains is el in list.
func list_contains(ts *ThreadState, aa, el Value) int {
	for i := 0; ; i++ {
		if a := asList(aa); i < len(a.ObItem) {
			i += skipUnequal(a.ObItem[i:], el)
		}
		item := list_get_item_ref(asList(aa), i)
		if item.IsNULL() {
			// out-of-bounds
			return 0
		}
		cmp := PyObject_RichCompareBool(ts, item, el, Py_EQ)
		if cmp != 0 {
			return cmp
		}
	}
}

// list_item is list's sq_item.
func list_item(ts *ThreadState, aa Value, i int) Value {
	a := asList(aa)
	if !valid_index(i, PyList_GET_SIZE(a)) {
		PyErr_SetString(ts, PyExc_IndexError, list_err)
		return NULL
	}
	return a.ObItem[i]
}

// copyItems copies src to the start of dest. The loop is cheaper than the call
// that copy is, as long as there are few items.
func copyItems(dest, src []Value) {
	if len(src) > 8 {
		copy(dest, src)
		return
	}
	for i, v := range src {
		dest[i] = v
	}
}

// list_slice_lock_held returns a[ilow:ihigh], for 0 <= ilow <= ihigh <=
// len(a) (or ihigh <= ilow).
func list_slice_lock_held(ts *ThreadState, a *ListObject, ilow, ihigh int) Value {
	length := ihigh - ilow
	if length <= 0 {
		return PyList_New(0).value()
	}
	np := list_new_prealloc(ts, length)
	if np == nil {
		return NULL
	}

	src := a.ObItem[ilow:]
	dest := np.ObItem[:length]
	copy(dest, src)
	np.ObItem = np.ObItem[:length] // Py_SET_SIZE(np, len)
	return np.value()
}

// PyList_GetSlice returns a[ilow:ihigh] of the list a.
func PyList_GetSlice(ts *ThreadState, a Value, ilow, ihigh int) Value {
	if !PyList_Check(a) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	size := len(asList(a).ObItem)
	if ilow < 0 {
		ilow = 0
	} else if ilow > size {
		ilow = size
	}
	if ihigh < ilow {
		ihigh = ilow
	} else if ihigh > size {
		ihigh = size
	}
	return list_slice_lock_held(ts, asList(a), ilow, ihigh)
}

// list_concat_lock_held returns a + b.
func list_concat_lock_held(ts *ThreadState, a, b *ListObject) Value {
	size := len(a.ObItem) + len(b.ObItem)
	if size == 0 {
		return PyList_New(0).value()
	}
	np := list_new_prealloc(ts, size)
	if np == nil {
		return NULL
	}
	dest := np.ObItem[:size]
	copyItems(dest, a.ObItem)
	copyItems(dest[len(a.ObItem):], b.ObItem)
	np.ObItem = np.ObItem[:size] // Py_SET_SIZE(np, size)
	return np.value()
}

// list_concat is list + list.
func list_concat(ts *ThreadState, aa, bb Value) Value {
	if !PyList_Check(bb) {
		PyErr_Format(ts, PyExc_TypeError,
			"can only concatenate list (not \"%.200s\") to list",
			Py_TYPE(bb).TpName)
		return NULL
	}
	a := asList(aa)
	b := asList(bb)
	return list_concat_lock_held(ts, a, b)
}

// list_repeat_lock_held returns a * n.
func list_repeat_lock_held(ts *ThreadState, a *ListObject, n int) Value {
	input_size := len(a.ObItem)
	if input_size == 0 || n <= 0 {
		return PyList_New(0).value()
	}

	if input_size > maxSsize/n {
		return PyErr_NoMemory(ts)
	}
	output_size := input_size * n

	np := list_new_prealloc(ts, output_size)
	if np == nil {
		return NULL
	}

	dest := np.ObItem[:output_size]
	if input_size == 1 {
		elem := a.ObItem[0]
		for i := range dest {
			dest[i] = elem
		}
	} else {
		copy(dest, a.ObItem[:input_size])
		_Py_memory_repeat(dest, output_size, input_size)
	}

	np.ObItem = np.ObItem[:output_size] // Py_SET_SIZE(np, output_size)
	return np.value()
}

// list_repeat is list * n.
func list_repeat(ts *ThreadState, aa Value, n int) Value {
	a := asList(aa)
	return list_repeat_lock_held(ts, a, n)
}

// list_clear_impl empties the list a, releasing its array.
func list_clear_impl(a *ListObject, is_resize bool) {
	items := a.ObItem
	if items == nil {
		return
	}

	/* Because XDECREF can recursively invoke operations on
	   this list, we make it empty first. */
	a.ObItem = nil // Py_SET_SIZE(a, 0); a->ob_item = NULL
	a.allocated = 0
	// orochi: the items and the array are released by dropping them.
}

// list_clear empties the list a.
func list_clear(a *ListObject) {
	list_clear_impl(a, true)
}

/* a[ilow:ihigh] = v if v != NULL.
 * del a[ilow:ihigh] if v == NULL.
 *
 * Special speed gimmick:  when v is NULL and ihigh - ilow <= 8, it's
 * guaranteed the call cannot fail.
 */
func list_ass_slice_lock_held(ts *ThreadState, a *ListObject, ilow, ihigh int, v Value) int {
	/* Because [X]DECREF can recursively invoke list operations on
	   this list, we must postpone all [X]DECREF activity until
	   after the list is back in its canonical shape.  Therefore
	   we must allocate an additional array, 'recycle', into which
	   we temporarily copy the items that are deleted from the
	   list. :-( */
	// orochi: without reference counts the items that are deleted need no
	// recycle array: they are dropped.
	var item []Value
	var vitem []Value
	var v_as_SF Value /* PySequence_Fast(v) */
	var n int         /* # of elements in replacement list */
	var norig int     /* # of elements in list getting replaced */
	var d int         /* Change in size */
	var k int
	result := -1 /* guilty until proved innocent */
	if v.IsNULL() {
		n = 0
	} else {
		v_as_SF = PySequence_Fast(ts, v, "can only assign an iterable")
		if v_as_SF.IsNULL() {
			goto Error
		}
		vitem = PySequence_Fast_ITEMS(v_as_SF)
		n = len(vitem)
	}
	if ilow < 0 {
		ilow = 0
	} else if ilow > len(a.ObItem) {
		ilow = len(a.ObItem)
	}

	if ihigh < ilow {
		ihigh = ilow
	} else if ihigh > len(a.ObItem) {
		ihigh = len(a.ObItem)
	}

	norig = ihigh - ilow
	d = n - norig
	if len(a.ObItem)+d == 0 {
		list_clear(a)
		return 0
	}
	item = a.ObItem
	if d == 0 {
		// The common slice reversal/copy replaces exactly as many items as
		// it deletes. It needs neither the resize/restore machinery nor the
		// zeroing of its eight-slot backup array; overwriting the slots is
		// the whole operation.
		for k = 0; k < n; k, ilow = k+1, ilow+1 {
			item[ilow] = vitem[k]
		}
		return 0
	}
	if d < 0 { /* Delete -d items */
		tail := len(a.ObItem) - ihigh
		copy(item[ihigh+d:], item[ihigh:ihigh+tail])
		list_resize(ts, a, len(a.ObItem)+d) // NB: shrinking a list can't fail
		item = a.ObItem
	} else if d > 0 { /* Insert d items */
		k = len(a.ObItem)
		if list_resize(ts, a, k+d) < 0 {
			goto Error
		}
		item = a.ObItem
		copy(item[ihigh+d:], item[ihigh:k])
	}
	for k = 0; k < n; k, ilow = k+1, ilow+1 {
		w := vitem[k]
		item[ilow] = w
	}
	result = 0
Error:
	return result
}

// list_ass_slice is a[ilow:ihigh] = v (del a[ilow:ihigh] if v is NULL).
func list_ass_slice(ts *ThreadState, a *ListObject, ilow, ihigh int, v Value) int {
	var ret int
	if Is(a.value(), v) {
		n := PyList_GET_SIZE(a)
		copy := list_slice_lock_held(ts, a, 0, n)
		if copy.IsNULL() {
			ret = -1
		} else {
			ret = list_ass_slice_lock_held(ts, a, ilow, ihigh, copy)
		}
	} else {
		// orochi: C's two other cases differ only in the critical
		// sections they take.
		ret = list_ass_slice_lock_held(ts, a, ilow, ihigh, v)
	}
	return ret
}

// PyList_SetSlice is a[ilow:ihigh] = v of the list a (del a[ilow:ihigh] if v
// is NULL).
func PyList_SetSlice(ts *ThreadState, a Value, ilow, ihigh int, v Value) int {
	if !PyList_Check(a) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	return list_ass_slice(ts, asList(a), ilow, ihigh, v)
}

// list_inplace_repeat_lock_held is self *= n.
func list_inplace_repeat_lock_held(ts *ThreadState, self *ListObject, n int) int {
	input_size := PyList_GET_SIZE(self)
	if input_size == 0 || n == 1 {
		return 0
	}

	if n < 1 {
		list_clear(self)
		return 0
	}

	if input_size > maxSsize/n {
		PyErr_NoMemory(ts)
		return -1
	}
	output_size := input_size * n

	if list_resize(ts, self, output_size) < 0 {
		return -1
	}

	items := self.ObItem
	_Py_memory_repeat(items, output_size, input_size)
	return 0
}

// list_inplace_repeat is list *= n.
func list_inplace_repeat(ts *ThreadState, _self Value, n int) Value {
	var ret Value
	self := asList(_self)
	if list_inplace_repeat_lock_held(ts, self, n) < 0 {
		ret = NULL
	} else {
		ret = _self
	}
	return ret
}

// list_ass_item_lock_held is a[i] = v (del a[i] if v is NULL).
func list_ass_item_lock_held(ts *ThreadState, a *ListObject, i int, v Value) int {
	if !valid_index(i, len(a.ObItem)) {
		PyErr_SetString(ts, PyExc_IndexError,
			"list assignment index out of range")
		return -1
	}
	if v.IsNULL() {
		size := len(a.ObItem)
		for idx := i; idx < size-1; idx++ {
			a.ObItem[idx] = a.ObItem[idx+1]
		}
		list_resize(ts, a, size-1) // NB: shrinking a list can't fail
	} else {
		a.ObItem[i] = v
	}
	return 0
}

// list_ass_item is list's sq_ass_item (v NULL: del).
func list_ass_item(ts *ThreadState, aa Value, i int, v Value) int {
	a := asList(aa)
	return list_ass_item_lock_held(ts, a, i, v)
}

/*[clinic input]
@critical_section
list.insert

    index: Py_ssize_t
    object: object
    /

Insert object before index.
[clinic start generated code]*/

func list_insert_impl(ts *ThreadState, self *ListObject, index int, object Value) Value {
	if container_check_growth(ts, len(self.ObItem)) != 0 {
		return NULL
	}
	if ins1(ts, self, index, object) == 0 {
		return Py_None
	}
	return NULL
}

/*[clinic input]
@critical_section
list.clear as py_list_clear

Remove all items from list.
[clinic start generated code]*/

func py_list_clear_impl(ts *ThreadState, self *ListObject) Value {
	list_clear(self)
	return Py_None
}

/*[clinic input]
@critical_section
list.copy

Return a shallow copy of the list.
[clinic start generated code]*/

func list_copy_impl(ts *ThreadState, self *ListObject) Value {
	return list_slice_lock_held(ts, self, 0, len(self.ObItem))
}

/*[clinic input]
@critical_section
list.append

     object: object
     /

Append object to the end of the list.
[clinic start generated code]*/

func list_append_impl(ts *ThreadState, self *ListObject, object Value) Value {
	// orochi: _PyList_AppendTakeRef, with a check where the list needs room.
	if length := len(self.ObItem); length < self.allocated {
		self.ObItem = self.ObItem[:length+1]
		self.ObItem[length] = object
		return Py_None
	}
	if container_check_growth(ts, len(self.ObItem)) != 0 {
		return NULL
	}
	if _PyList_AppendTakeRefListResize(ts, self, object) < 0 {
		return NULL
	}
	return Py_None
}

// list_extend_fast appends the items of iterable, a list or a tuple.
func list_extend_fast(ts *ThreadState, self *ListObject, iterable Value) int {
	n := len(PySequence_Fast_ITEMS(iterable)) // PySequence_Fast_GET_SIZE(iterable)
	if n == 0 {
		/* short circuit when iterable is empty */
		return 0
	}

	m := len(self.ObItem)
	if m >= growthCheckSize && m+n > self.allocated {
		// orochi: container_check_growth, where the list needs room. Another
		// thread can change both lists in it.
		if _PyIter_CheckBounds(ts, 0) != 0 {
			return -1
		}
		m, n = len(self.ObItem), len(PySequence_Fast_ITEMS(iterable))
		if n == 0 {
			return 0
		}
	}
	// It should not be possible to allocate a list large enough to cause
	// an overflow on any relevant platform.
	if self.ObItem == nil {
		if list_preallocate_exact(ts, self, n) < 0 {
			return -1
		}
		self.ObItem = self.ObItem[:n] // Py_SET_SIZE(self, n)
	} else if list_resize(ts, self, m+n) < 0 {
		return -1
	}

	// note that we may still have self == iterable here for the
	// situation a.extend(a), but the following code works
	// in that case too.  Just make sure to resize self
	// before calling PySequence_Fast_ITEMS.
	//
	// populate the end of self with iterable's items.
	src := PySequence_Fast_ITEMS(iterable)
	copyItems(self.ObItem[m:], src[:n])
	return 0
}

// list_extend_iter_lock_held appends the items of the iterable.
func list_extend_iter_lock_held(ts *ThreadState, self *ListObject, iterable Value) int {
	var n, m int
	var item Value
	it := PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return -1
	}
	iternext := Py_TYPE(it).TpIternext

	/* Guess a result list size. */
	n = PyObject_LengthHint(ts, iterable, 8)
	if n < 0 {
		return -1
	}

	m = len(self.ObItem)
	if m > maxSsize-n {
		/* m + n overflowed; on the chance that n lied, and there really
		 * is enough room, ignore it.  If n was telling the truth, we'll
		 * eventually run out of memory during the loop.
		 */
	} else if self.ObItem == nil {
		if n != 0 && list_preallocate_exact(ts, self, n) < 0 {
			goto error
		}
	} else {
		/* Make room. */
		if list_resize(ts, self, m+n) < 0 {
			goto error
		}

		/* Make the list sane again. */
		self.ObItem = self.ObItem[:m] // Py_SET_SIZE(self, m)
	}

	/* Run iterator to exhaustion. */
	for {
		item = iternext(ts, it)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				if PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
					PyErr_Clear(ts)
				} else {
					goto error
				}
			}
			break
		}

		if len(self.ObItem) < self.allocated {
			length := len(self.ObItem)
			self.ObItem = self.ObItem[:length+1] // Py_SET_SIZE(self, len + 1)
			self.ObItem[length] = item
		} else {
			if container_check_growth(ts, len(self.ObItem)) != 0 {
				goto error
			}
			if _PyList_AppendTakeRef(ts, self, item) < 0 {
				goto error
			}
		}
	}

	/* Cut back result list if initial guess was too large. */
	if len(self.ObItem) < self.allocated {
		if list_resize(ts, self, len(self.ObItem)) < 0 {
			goto error
		}
	}

	return 0

error:
	return -1
}

// list_extend_lock_held appends the items of iterable, a list or a tuple.
func list_extend_lock_held(ts *ThreadState, self *ListObject, iterable Value) int {
	seq := PySequence_Fast(ts, iterable, "argument must be iterable")
	if seq.IsNULL() {
		return -1
	}

	res := list_extend_fast(ts, self, seq)
	return res
}

// list_extend_str appends the characters of s, which is not empty (orochi: as
// list_extend_iter_lock_held does with an iterator of s).
func list_extend_str(ts *ThreadState, self *ListObject, s *StrObject) int {
	m, n := len(self.ObItem), PyUnicode_GET_LENGTH(s)
	if self.ObItem == nil {
		if list_preallocate_exact(ts, self, n) < 0 {
			return -1
		}
		self.ObItem = self.ObItem[:n]
	} else if list_resize(ts, self, m+n) < 0 {
		return -1
	}
	if done := strChars(ts, s, self.ObItem[m:]); done < n {
		self.ObItem = self.ObItem[:m+done]
		return -1
	}
	return 0
}

// list_extend_deque appends the items of deque, which is not empty (orochi: as
// list_extend_iter_lock_held does with an iterator of it, a block at once).
func list_extend_deque(ts *ThreadState, self *ListObject, deque *dequeobject) int {
	m, n := len(self.ObItem), deque.obSize
	if self.ObItem == nil {
		if list_preallocate_exact(ts, self, n) < 0 {
			return -1
		}
		self.ObItem = self.ObItem[:n]
	} else if list_resize(ts, self, m+n) < 0 {
		return -1
	}
	to := self.ObItem[m:]
	for b, i := deque.leftblock, deque.leftindex; len(to) != 0; b, i = b.rightlink, 0 {
		to = to[copy(to, b.data[i:]):]
	}
	return 0
}

// list_extend_set appends the items of the set or frozenset other.
func list_extend_set(ts *ThreadState, self *ListObject, other Value) int {
	m := len(self.ObItem)
	n := PySet_GET_SIZE(other)
	r := m + n
	if r == 0 {
		return 0
	}
	if list_resize(ts, self, r) < 0 {
		return -1
	}

	/* populate the end of self with iterable's items */
	setpos := 0
	var hash Py_hash_t
	var key Value
	dest := self.ObItem[m:]
	for _PySet_NextEntryRef(other, &setpos, &key, &hash) {
		dest[0] = key
		dest = dest[1:]
	}
	self.ObItem = self.ObItem[:r] // Py_SET_SIZE(self, r)
	return 0
}

// list_extend_dict appends the keys (which_item 0) or the values (1) of
// dict.
func list_extend_dict(ts *ThreadState, self *ListObject, dict *DictObject, which_item int) int {
	// which_item: 0 for keys and 1 for values
	m := len(self.ObItem)
	n := PyDict_GET_SIZE(dict)
	r := m + n
	if r == 0 {
		return 0
	}
	if list_resize(ts, self, r) < 0 {
		return -1
	}

	dest := self.ObItem[m:]
	pos := 0
	var keyvalue [2]Value
	for _PyDict_Next(dict.value(), &pos, &keyvalue[0], &keyvalue[1], nil) {
		obj := keyvalue[which_item]
		dest[0] = obj
		dest = dest[1:]
	}

	self.ObItem = self.ObItem[:r] // Py_SET_SIZE(self, r)
	return 0
}

// list_extend_dictitems appends the (key, value) pairs of dict.
func list_extend_dictitems(ts *ThreadState, self *ListObject, dict *DictObject) int {
	m := len(self.ObItem)
	n := PyDict_GET_SIZE(dict)
	r := m + n
	if r == 0 {
		return 0
	}
	if list_resize(ts, self, r) < 0 {
		return -1
	}

	dest := self.ObItem[m:]
	pos := 0
	i := 0
	var key, value Value
	for _PyDict_Next(dict.value(), &pos, &key, &value, nil) {
		item := PyTuple_Pack(key, value)
		if item.IsNULL() {
			self.ObItem = self.ObItem[:m+i] // Py_SET_SIZE(self, m + i)
			return -1
		}
		dest[0] = item
		dest = dest[1:]
		i++
	}

	self.ObItem = self.ObItem[:r] // Py_SET_SIZE(self, r)
	return 0
}

// _list_extend appends the items of iterable to self.
func _list_extend(ts *ThreadState, self *ListObject, iterable Value) int {
	// Special case:
	// lists and tuples which can use PySequence_Fast ops
	res := -1
	if Is(self.value(), iterable) {
		if container_check_growth(ts, len(self.ObItem)) != 0 {
			return -1
		}
		res = list_inplace_repeat_lock_held(ts, self, 2)
	} else if PyList_CheckExact(iterable) {
		res = list_extend_lock_held(ts, self, iterable)
	} else if PyTuple_CheckExact(iterable) {
		res = list_extend_lock_held(ts, self, iterable)
	} else if container_check_growth(ts, len(self.ObItem)) != 0 {
		return -1
	} else if PyUnicode_CheckExact(iterable) && asStr(iterable).data != "" {
		res = list_extend_str(ts, self, asStr(iterable))
	} else if PyAnySet_CheckExact(iterable) {
		res = list_extend_set(ts, self, iterable)
	} else if PyDict_CheckExact(iterable) {
		res = list_extend_dict(ts, self, asDict(iterable), 0 /*keys*/)
	} else if Py_IS_TYPE(iterable, &PyDictKeys_Type) {
		dict := cast[_PyDictViewObject](iterable.O).dvDict
		res = list_extend_dict(ts, self, dict, 0 /*keys*/)
	} else if Py_IS_TYPE(iterable, &PyDictValues_Type) {
		dict := cast[_PyDictViewObject](iterable.O).dvDict
		res = list_extend_dict(ts, self, dict, 1 /*values*/)
	} else if Py_IS_TYPE(iterable, &PyDictItems_Type) {
		dict := cast[_PyDictViewObject](iterable.O).dvDict
		res = list_extend_dictitems(ts, self, dict)
	} else if deque := exactDeque(iterable); deque != nil && deque.obSize != 0 {
		res = list_extend_deque(ts, self, deque)
	} else {
		res = list_extend_iter_lock_held(ts, self, iterable)
	}
	return res
}

/*[clinic input]
list.extend as list_extend

     iterable: object
     /

Extend list by appending elements from the iterable.
[clinic start generated code]*/

func list_extend_impl(ts *ThreadState, self *ListObject, iterable Value) Value {
	if _list_extend(ts, self, iterable) < 0 {
		return NULL
	}
	return Py_None
}

// _PyList_Extend is self.extend(iterable).
func _PyList_Extend(ts *ThreadState, self *ListObject, iterable Value) Value {
	return list_extend(ts, self.value(), iterable)
}

// PyList_Extend extends the list self by the items of iterable.
func PyList_Extend(ts *ThreadState, self, iterable Value) int {
	if !PyList_Check(self) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	return _list_extend(ts, asList(self), iterable)
}

// PyList_Clear empties the list self.
func PyList_Clear(ts *ThreadState, self Value) int {
	if !PyList_Check(self) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	list_clear(asList(self))
	return 0
}

// list_inplace_concat is list += other.
func list_inplace_concat(ts *ThreadState, _self, other Value) Value {
	self := asList(_self)
	if _list_extend(ts, self, other) < 0 {
		return NULL
	}
	return _self
}

/*[clinic input]
@critical_section
list.pop

    index: Py_ssize_t = -1
    /

Remove and return item at index (default last).

Raises IndexError if list is empty or index is out of range.
[clinic start generated code]*/

func list_pop_impl(ts *ThreadState, self *ListObject, index int) Value {
	var v Value

	if len(self.ObItem) == 0 {
		/* Special-case most common failure cause */
		PyErr_SetString(ts, PyExc_IndexError, "pop from empty list")
		return NULL
	}
	if index < 0 {
		index += len(self.ObItem)
	}
	if !valid_index(index, len(self.ObItem)) {
		PyErr_SetString(ts, PyExc_IndexError, "pop index out of range")
		return NULL
	}

	items := self.ObItem
	v = items[index]
	if len(self.ObItem) == 1 {
		list_clear(self)
		return v
	}
	size_after_pop := len(self.ObItem) - 1
	if index < size_after_pop {
		copy(items[index:], items[index+1:size_after_pop+1])
	}
	list_resize(ts, self, size_after_pop) // NB: shrinking a list can't fail
	return v
}

/* Reverse a slice of a list in place, from lo up to (exclusive) hi. */
// orochi: lo and hi are the indexes in items of C's pointers.
func reverse_slice(items []Value, lo, hi int) {
	hi--
	for lo < hi {
		t := items[lo]
		items[lo] = items[hi]
		items[hi] = t
		lo++
		hi--
	}
}

// _Py_memory_repeat repeats dest[:len_src] in place until dest[:len_dest]
// is full (Include/internal/pycore_list.h). orochi: it counts items of
// any type, where C counts bytes.
func _Py_memory_repeat[T any](dest []T, len_dest, len_src int) {
	copied := len_src
	for copied < len_dest {
		bytes_to_copy := min(copied, len_dest-copied)
		copy(dest[copied:copied+bytes_to_copy], dest[:bytes_to_copy])
		copied += bytes_to_copy
	}
}

/* Lots of code for an adaptive, stable, natural mergesort.  There are many
 * pieces to this algorithm; read listsort.txt for overviews and details.
 */

/* A sortslice contains a pointer to an array of keys and a pointer to
 * an array of corresponding values.  In other words, keys[i]
 * corresponds with values[i].  If values == NULL, then the keys are
 * also the values.
 *
 * Several convenience routines are provided here, so that keys and
 * values are always moved in sync.
 */
// orochi: C's two pointers are the arrays they point into and the index
// off of both (C always moves them in step). off may go below 0 where C's
// pointers go before the start of an array without being dereferenced.
type sortslice struct {
	keys   []Value
	values []Value
	off    int
}

func sortslice_copy(s1 *sortslice, i int, s2 *sortslice, j int) {
	s1.keys[s1.off+i] = s2.keys[s2.off+j]
	if s1.values != nil {
		s1.values[s1.off+i] = s2.values[s2.off+j]
	}
}

func sortslice_copy_incr(dst, src *sortslice) {
	dst.keys[dst.off] = src.keys[src.off]
	if dst.values != nil {
		dst.values[dst.off] = src.values[src.off]
	}
	dst.off++
	src.off++
}

func sortslice_copy_decr(dst, src *sortslice) {
	dst.keys[dst.off] = src.keys[src.off]
	if dst.values != nil {
		dst.values[dst.off] = src.values[src.off]
	}
	dst.off--
	src.off--
}

func sortslice_memcpy(s1 *sortslice, i int, s2 *sortslice, j int, n int) {
	copy(s1.keys[s1.off+i:s1.off+i+n], s2.keys[s2.off+j:s2.off+j+n])
	if s1.values != nil {
		copy(s1.values[s1.off+i:s1.off+i+n], s2.values[s2.off+j:s2.off+j+n])
	}
}

func sortslice_memmove(s1 *sortslice, i int, s2 *sortslice, j int, n int) {
	copy(s1.keys[s1.off+i:s1.off+i+n], s2.keys[s2.off+j:s2.off+j+n])
	if s1.values != nil {
		copy(s1.values[s1.off+i:s1.off+i+n], s2.values[s2.off+j:s2.off+j+n])
	}
}

func sortslice_advance(slice *sortslice, n int) {
	slice.off += n
}

/* Comparison function: ms->key_compare, which is set at run-time in
 * listsort_impl to optimize for various special cases.
 * Returns -1 on error, 1 if x < y, 0 if x >= y.
 */
func ISLT(ts *ThreadState, X, Y Value, ms *MergeState) int {
	return ms.key_compare(ts, X, Y, ms)
}

/* Compare X to Y via "<".  Goto "fail" if the comparison raises an
   error.  Else "k" is set to true iff X<Y, and an "if (k)" block is
   started.  It makes more sense in context <wink>.  X and Y are PyObject*s.
*/
// orochi: IFLT(X, Y) is written out as
//
//	if k = ISLT(ts, X, Y, ms); k < 0 {
//		goto fail
//	}
//	if k != 0 {

/* The maximum number of entries in a MergeState's pending-runs stack.
 * For a list with n elements, this needs at most floor(log2(n)) + 1 entries
 * even if we didn't force runs to a minimal length.  So the number of bits
 * in a Py_ssize_t is plenty large enough for all cases.
 */
const MAX_MERGE_PENDING = int(unsafe.Sizeof(uintptr(0))) * 8

/* When we get into galloping mode, we stay there until both runs win less
 * often than MIN_GALLOP consecutive times.  See listsort.txt for more info.
 */
const MIN_GALLOP = 7

// LIST_SMALL_ALLOCATED is the allocated size up to which a list is not
// shrunk (gh-158592).
const LIST_SMALL_ALLOCATED = 32

/* Avoid malloc for small temp arrays. */
const MERGESTATE_TEMP_SIZE = 256

/* The largest value of minrun. This must be a power of 2, and >= 1 */
const MAX_MINRUN = 64

/* One MergeState exists on the stack per invocation of mergesort.  It's just
 * a convenient way to pass state around among the helper functions.
 */
type s_slice struct {
	base  sortslice
	len   int /* length of run */
	power int /* node "level" for powersort merge strategy */
}

// MergeState is the state of one sort.
type MergeState struct {
	/* This controls when we get *into* galloping mode.  It's initialized
	 * to MIN_GALLOP.  merge_lo and merge_hi tend to nudge it higher for
	 * random data, and lower for highly structured data.
	 */
	min_gallop int

	listlen  int /* len(input_list) - read only */
	basekeys int /* base address of keys array - read only */
	// orochi: basekeys is the index of C's base address in the array of
	// the keys (see sortslice).

	/* 'a' is temp storage to help with merges.  It contains room for
	 * alloced entries.
	 */
	a       sortslice /* may point to temparray below */
	alloced int

	/* A stack of n pending runs yet to be merged.  Run #i starts at
	 * address base[i] and extends for len[i] elements.  It's always
	 * true (so long as the indices are in bounds) that
	 *
	 *     pending[i].base + pending[i].len == pending[i+1].base
	 *
	 * so we could cut the storage for this, but it's a minor amount,
	 * and keeping all the info explicit simplifies the code.
	 */
	n       int
	pending [MAX_MERGE_PENDING]s_slice

	// orochi: what list_sort_impl must clear before it keeps the state for
	// the thread's next sort (see list_sort_impl): runs is the number of
	// runs that pending held, merged whether temparray held merged runs,
	// and keysTop the end of the keys that a key function's sort put in
	// temparray.
	runs    int
	merged  bool
	keysTop int
	// items are those of the list before the sort, when compare functions
	// that can run Python code merge runs: a merge has some of the items only
	// in its temporary storage, and a panic of the host's leaves it.
	items []Value

	/* 'a' points to this when possible, rather than muck with malloc. */
	temparray [MERGESTATE_TEMP_SIZE]Value

	/* This is the function we will use to compare two keys,
	 * even when none of our special cases apply and we have to use
	 * safe_object_compare. */
	key_compare func(ts *ThreadState, v, w Value, ms *MergeState) int

	/* This function is used by unsafe_object_compare to optimize comparisons
	 * when we know our list is type-homogeneous but we can't assume anything else.
	 * In the pre-sort check it is set equal to Py_TYPE(key)->tp_richcompare */
	key_richcompare richcmpfunc

	/* This function is used by unsafe_tuple_compare to compare the first elements
	 * of tuples. It may be set to safe_object_compare, but the idea is that hopefully
	 * we can assume more, and use one of the special-case compares. */
	tuple_elem_compare func(ts *ThreadState, v, w Value, ms *MergeState) int

	/* Variables used for minrun computation. The "ideal" minrun length is
	 * the infinite precision listlen / 2**e. See listsort.txt.
	 */
	mr_current, mr_e, mr_mask int
}

/* binarysort is the best method for sorting small arrays: it does few
   compares, but can do data movement quadratic in the number of elements.
   ss->keys is viewed as an array of n kays, a[:n]. a[:ok] is already sorted.
   Pass ok = 0 (or 1) if you don't know.
   It's sorted in-place, by a stable binary insertion sort. If ss->values
   isn't NULL, it's permuted in lockstap with ss->keys.
   On entry, must have n >= 1, and 0 <= ok <= n <= MAX_MINRUN.
   Return -1 if comparison raises an exception, else 0.
   Even in case of error, the output slice will be some permutation of
   the input (nothing is lost or duplicated).
*/
// orochi: the code C compiles out is left out: the ordinary insertion sort
// (#if 0) and the binary search written for conditional moves (#else of
// #if 1); this is C's binary insertion sort.
func binarysort(ts *ThreadState, ms *MergeState, ss *sortslice, n, ok int) int {
	var k int /* for IFLT macro expansion */
	a := ss.keys[ss.off:]
	var v []Value
	if ss.values != nil {
		v = ss.values[ss.off:]
	}
	has_values := v != nil
	var pivot Value
	var M int
	var L, R int

	/* assert a[:ok] is sorted */
	if ok == 0 {
		ok++
	}
	/* Regular insertion sort has average- and worst-case O(n**2) cost
	   for both # of comparisons and number of bytes moved. But its branches
	   are highly predictable, and it loves sorted input (n-1 compares and no
	   data movement). This is significant in cases like sortperf.py's %sort,
	   where an out-of-order element near the start of a run is moved into
	   place slowly but then the remaining elements up to length minrun are
	   generally at worst one slot away from their correct position (so only
	   need 1 or 2 commpares to resolve). If comparisons are very fast (such
	   as for a list of Python floats), the simple inner loop leaves it
	   very competitive with binary insertion, despite that it does
	   significantly more compares overall on random data.

	   Binary insertion sort has worst, average, and best case O(n log n)
	   cost for # of comparisons, but worst and average case O(n**2) cost
	   for data movement. The more expensive comparisons, the more important
	   the comparison advantage. But its branches are less predictable the
	   more "randomish" the data, and that's so significant its worst case
	   in real life is random input rather than reverse-ordered (which does
	   about twice the data movement than random input does).

	   Note that the number of bytes moved doesn't seem to matter. MAX_MINRUN
	   of 64 is so small that the key and value pointers all fit in a corner
	   of L1 cache, and moving things around in that is very fast. */
	// binary insertion sort
	for ; ok < n; ok++ {
		/* set L to where a[ok] belongs */
		L = 0
		R = ok
		pivot = a[ok]
		/* Slice invariants. vacuously true at the start:
		 * all a[0:L]  <= pivot
		 * all a[L:R]     unknown
		 * all a[R:ok]  > pivot
		 */
		for {
			/* don't do silly ;-) things to prevent overflow when finding
			   the midpoint; L and R are very far from filling a Py_ssize_t */
			M = (L + R) >> 1
			// straightforward, but highly unpredictable branch on random data
			if k = ISLT(ts, pivot, a[M], ms); k < 0 {
				goto fail
			}
			if k != 0 {
				R = M
			} else {
				L = M + 1
			}
			if !(L < R) {
				break
			}
		}
		/* a[:L] holds all elements from a[:ok] <= pivot now, so pivot belongs
		   at index L. Slide a[L:ok] to the right a slot to make room for it.
		   Caution: using memmove is much slower under MSVC 5; we're not
		   usually moving many slots. Years later: under Visual Studio 2022,
		   memmove seems just slightly slower than doing it "by hand". */
		for M = ok; M > L; M-- {
			a[M] = a[M-1]
		}
		a[L] = pivot
		if has_values {
			pivot = v[ok]
			for M = ok; M > L; M-- {
				v[M] = v[M-1]
			}
			v[L] = pivot
		}
	}
	return 0

fail:
	return -1
}

func sortslice_reverse(s *sortslice, n int) {
	reverse_slice(s.keys, s.off, s.off+n)
	if s.values != nil {
		reverse_slice(s.values, s.off, s.off+n)
	}
}

/*
Return the length of the run beginning at slo->keys, spanning no more than
nremaining elements. The run beginning there may be ascending or descending,
but the function permutes it in place, if needed, so that it's always ascending
upon return.

Returns -1 in case of error.
*/
func count_run(ts *ThreadState, ms *MergeState, slo *sortslice, nremaining int) int {
	var k int /* used by IFLT macro expansion */
	var n int
	lo := slo.keys[slo.off:]
	var neq int

	/* In general, as things go on we've established that the slice starts
	   with a monotone run of n elements, starting at lo. */

	/* We're n elements into the slice, and the most recent neq+1 elements are
	 * all equal. This reverses them in-place, and resets neq for reuse.
	 */
	REVERSE_LAST_NEQ := func() {
		if neq != 0 {
			slice := *slo
			neq++
			sortslice_advance(&slice, n-neq)
			sortslice_reverse(&slice, neq)
			neq = 0
		}
	}

	/* Sticking to only __lt__ compares is confusing and error-prone. But in
	 * this routine, almost all uses of IFLT can be captured by tiny macros
	 * giving mnemonic names to the intent. Note that inline functions don't
	 * work for this (IFLT expands to code including `goto fail`).
	 */
	// orochi: IF_NEXT_LARGER is IFLT(lo[n-1], lo[n]) and IF_NEXT_SMALLER
	// IFLT(lo[n], lo[n-1]), written out.

	/* try ascending run first */
	for n = 1; n < nremaining; n++ {
		// IF_NEXT_SMALLER
		if k = ISLT(ts, lo[n], lo[n-1], ms); k < 0 {
			goto fail
		}
		if k != 0 {
			break
		}
	}
	if n == nremaining {
		return n
	}
	/* lo[n] is strictly less */
	/* If n is 1 now, then the first compare established it's a descending
	 * run, so fall through to the descending case. But if n > 1, there are
	 * n elements in an ascending run terminated by the strictly less lo[n].
	 * If the first key < lo[n-1], *somewhere* along the way the sequence
	 * increased, so we're done (there is no descending run).
	 * Else first key >= lo[n-1], which implies that the entire ascending run
	 * consists of equal elements. In that case, this is a descending run,
	 * and we reverse the all-equal prefix in-place.
	 */
	if n > 1 {
		if k = ISLT(ts, lo[0], lo[n-1], ms); k < 0 {
			goto fail
		}
		if k != 0 {
			return n
		}
		sortslice_reverse(slo, n)
	}
	n++ /* in all cases it's been established that lo[n] has been resolved */

	/* Finish descending run. All-squal subruns are reversed in-place on the
	 * fly. Their original order will be restored at the end by the whole-slice
	 * reversal.
	 */
	neq = 0
	for ; n < nremaining; n++ {
		// IF_NEXT_SMALLER
		if k = ISLT(ts, lo[n], lo[n-1], ms); k < 0 {
			goto fail
		}
		if k != 0 {
			/* This ends the most recent run of equal elements, but still in
			 * the "descending" direction.
			 */
			REVERSE_LAST_NEQ()
		} else {
			// IF_NEXT_LARGER
			if k = ISLT(ts, lo[n-1], lo[n], ms); k < 0 {
				goto fail
			}
			if k != 0 { /* descending run is over */
				break
			} else { /* not x < y and not y < x implies x == y */
				neq++
			}
		}
	}
	REVERSE_LAST_NEQ()
	sortslice_reverse(slo, n) /* transform to ascending run */

	/* And after reversing, it's possible this can be extended by a
	 * naturally increasing suffix; e.g., [3, 2, 3, 4, 1] makes an
	 * ascending run from the first 4 elements.
	 */
	for ; n < nremaining; n++ {
		// IF_NEXT_SMALLER
		if k = ISLT(ts, lo[n], lo[n-1], ms); k < 0 {
			goto fail
		}
		if k != 0 {
			break
		}
	}

	return n
fail:
	return -1
}

/*
Locate the proper position of key in a sorted vector; if the vector contains
an element equal to key, return the position immediately to the left of
the leftmost equal element.  [gallop_right() does the same except returns
the position to the right of the rightmost equal element (if any).]

"a" is a sorted vector with n elements, starting at a[0].  n must be > 0.

"hint" is an index at which to begin the search, 0 <= hint < n.  The closer
hint is to the final result, the faster this runs.

The return value is the int k in 0..n such that

    a[k-1] < key <= a[k]

pretending that *(a-1) is minus infinity and a[n] is plus infinity.  IOW,
key belongs at index k; or, IOW, the first k elements of a should precede
key, and the last n-k should follow key.

Returns -1 on error.  See listsort.txt for info on the method.
*/
// orochi: C moves a to &a[hint] and back; here the indexes add hint.
func gallop_left(ts *ThreadState, ms *MergeState, key Value, a []Value, n, hint int) int {
	var ofs int
	var lastofs int
	var k int

	// a += hint
	lastofs = 0
	ofs = 1
	if k = ISLT(ts, a[hint], key, ms); k < 0 {
		goto fail
	}
	if k != 0 {
		/* a[hint] < key -- gallop right, until
		 * a[hint + lastofs] < key <= a[hint + ofs]
		 */
		maxofs := n - hint /* &a[n-1] is highest */
		for ofs < maxofs {
			if k = ISLT(ts, a[hint+ofs], key, ms); k < 0 {
				goto fail
			}
			if k != 0 {
				lastofs = ofs
				ofs = (ofs << 1) + 1
			} else { /* key <= a[hint + ofs] */
				break
			}
		}
		if ofs > maxofs {
			ofs = maxofs
		}
		/* Translate back to offsets relative to &a[0]. */
		lastofs += hint
		ofs += hint
	} else {
		/* key <= a[hint] -- gallop left, until
		 * a[hint - ofs] < key <= a[hint - lastofs]
		 */
		maxofs := hint + 1 /* &a[0] is lowest */
		for ofs < maxofs {
			if k = ISLT(ts, a[hint-ofs], key, ms); k < 0 {
				goto fail
			}
			if k != 0 {
				break
			}
			/* key <= a[hint - ofs] */
			lastofs = ofs
			ofs = (ofs << 1) + 1
		}
		if ofs > maxofs {
			ofs = maxofs
		}
		/* Translate back to positive offsets relative to &a[0]. */
		k = lastofs
		lastofs = hint - ofs
		ofs = hint - k
	}
	// a -= hint

	/* Now a[lastofs] < key <= a[ofs], so key belongs somewhere to the
	 * right of lastofs but no farther right than ofs.  Do a binary
	 * search, with invariant a[lastofs-1] < key <= a[ofs].
	 */
	lastofs++
	for lastofs < ofs {
		m := lastofs + ((ofs - lastofs) >> 1)

		if k = ISLT(ts, a[m], key, ms); k < 0 {
			goto fail
		}
		if k != 0 {
			lastofs = m + 1 /* a[m] < key */
		} else {
			ofs = m /* key <= a[m] */
		}
	}
	/* so a[ofs-1] < key <= a[ofs] */
	return ofs

fail:
	return -1
}

/*
Exactly like gallop_left(), except that if key already exists in a[0:n],
finds the position immediately to the right of the rightmost equal value.

The return value is the int k in 0..n such that

	a[k-1] <= key < a[k]

or -1 if error.

The code duplication is massive, but this is enough different given that
we're sticking to "<" comparisons that it's much harder to follow if
written as one routine with yet another "left or right?" flag.
*/
func gallop_right(ts *ThreadState, ms *MergeState, key Value, a []Value, n, hint int) int {
	var ofs int
	var lastofs int
	var k int

	// a += hint
	lastofs = 0
	ofs = 1
	if k = ISLT(ts, key, a[hint], ms); k < 0 {
		goto fail
	}
	if k != 0 {
		/* key < a[hint] -- gallop left, until
		 * a[hint - ofs] <= key < a[hint - lastofs]
		 */
		maxofs := hint + 1 /* &a[0] is lowest */
		for ofs < maxofs {
			if k = ISLT(ts, key, a[hint-ofs], ms); k < 0 {
				goto fail
			}
			if k != 0 {
				lastofs = ofs
				ofs = (ofs << 1) + 1
			} else { /* a[hint - ofs] <= key */
				break
			}
		}
		if ofs > maxofs {
			ofs = maxofs
		}
		/* Translate back to positive offsets relative to &a[0]. */
		k = lastofs
		lastofs = hint - ofs
		ofs = hint - k
	} else {
		/* a[hint] <= key -- gallop right, until
		 * a[hint + lastofs] <= key < a[hint + ofs]
		 */
		maxofs := n - hint /* &a[n-1] is highest */
		for ofs < maxofs {
			if k = ISLT(ts, key, a[hint+ofs], ms); k < 0 {
				goto fail
			}
			if k != 0 {
				break
			}
			/* a[hint + ofs] <= key */
			lastofs = ofs
			ofs = (ofs << 1) + 1
		}
		if ofs > maxofs {
			ofs = maxofs
		}
		/* Translate back to offsets relative to &a[0]. */
		lastofs += hint
		ofs += hint
	}
	// a -= hint

	/* Now a[lastofs] <= key < a[ofs], so key belongs somewhere to the
	 * right of lastofs but no farther right than ofs.  Do a binary
	 * search, with invariant a[lastofs-1] <= key < a[ofs].
	 */
	lastofs++
	for lastofs < ofs {
		m := lastofs + ((ofs - lastofs) >> 1)

		if k = ISLT(ts, key, a[m], ms); k < 0 {
			goto fail
		}
		if k != 0 {
			ofs = m /* key < a[m] */
		} else {
			lastofs = m + 1 /* a[m] <= key */
		}
	}
	/* so a[ofs-1] <= key < a[ofs] */
	return ofs

fail:
	return -1
}

/* Conceptually a MergeState's constructor. */
func merge_init(ms *MergeState, list_size int, has_keyfunc bool, lo *sortslice) {
	if has_keyfunc {
		/* The temporary space for merging will need at most half the list
		 * size rounded up.  Use the minimum possible space so we can use the
		 * rest of temparray for other things.  In particular, if there is
		 * enough extra space, listsort() will use it to store the keys.
		 */
		ms.alloced = (list_size + 1) / 2

		/* ms->alloced describes how many keys will be stored at
		   ms->temparray, but we also need to store the values.  Hence,
		   ms->alloced is capped at half of MERGESTATE_TEMP_SIZE. */
		if MERGESTATE_TEMP_SIZE/2 < ms.alloced {
			ms.alloced = MERGESTATE_TEMP_SIZE / 2
		}
		ms.a.values = ms.temparray[ms.alloced : 2*ms.alloced]
	} else {
		ms.alloced = MERGESTATE_TEMP_SIZE
		ms.a.values = nil
	}
	ms.a.keys = ms.temparray[:ms.alloced]
	ms.a.off = 0
	ms.n = 0
	ms.min_gallop = MIN_GALLOP
	ms.listlen = list_size
	ms.basekeys = lo.off

	/* State for generating minrun values. See listsort.txt. */
	ms.mr_e = 0
	for list_size>>ms.mr_e >= MAX_MINRUN {
		ms.mr_e++
	}
	ms.mr_mask = (1 << ms.mr_e) - 1
	ms.mr_current = 0
}

/* Free all the temp memory owned by the MergeState.  This must be called
 * when you're done with a MergeState, and may be called before then if
 * you want to free the temp memory early.
 */
// orochi: the garbage collector frees what merge_getmem made once it is
// dropped.
func merge_freemem(ms *MergeState) {
	if unsafe.SliceData(ms.a.keys) != &ms.temparray[0] {
		ms.a.keys = nil
	}
}

/* Ensure enough temp memory for 'need' array slots is available.
 * Returns 0 on success and -1 if the memory can't be gotten.
 */
func merge_getmem(ts *ThreadState, ms *MergeState, need int) int {
	var multiplier int

	if need <= ms.alloced {
		return 0
	}

	multiplier = 1
	if ms.a.values != nil {
		multiplier = 2
	}

	/* Don't realloc!  That can cost cycles to copy the old data, but
	 * we don't care what's in the block.
	 */
	merge_freemem(ms)
	if uint(need) > uint(maxSsize)/uint(sizeofValue)/uint(multiplier) {
		PyErr_NoMemory(ts)
		return -1
	}
	block := make([]Value, multiplier*need)
	ms.a.keys = block[:need]
	ms.alloced = need
	if ms.a.values != nil {
		ms.a.values = block[need:]
	}
	return 0
}

func MERGE_GETMEM(ts *ThreadState, ms *MergeState, need int) int {
	if need <= ms.alloced {
		return 0
	}
	return merge_getmem(ts, ms, need)
}

/* Merge the na elements starting at ssa with the nb elements starting at
 * ssb.keys = ssa.keys + na in a stable way, in-place.  na and nb must be > 0.
 * Must also have that ssa.keys[na-1] belongs at the end of the merge, and
 * should have na <= nb.  See listsort.txt for more info.  Return 0 if
 * successful, -1 if error.
 */
func merge_lo(ts *ThreadState, ms *MergeState, ssa sortslice, na int, ssb sortslice, nb int) int {
	var k int
	var dest sortslice
	result := -1 /* guilty until proved innocent */
	var min_gallop int
	var acount int /* # of times A won in a row */
	var bcount int /* # of times B won in a row */

	if MERGE_GETMEM(ts, ms, na) < 0 {
		return -1
	}
	sortslice_memcpy(&ms.a, 0, &ssa, 0, na)
	dest = ssa
	ssa = ms.a

	sortslice_copy_incr(&dest, &ssb)
	nb--
	if nb == 0 {
		goto Succeed
	}
	if na == 1 {
		goto CopyB
	}

	min_gallop = ms.min_gallop
	for {
		acount = 0
		bcount = 0

		/* Do the straightforward thing until (if ever) one run
		 * appears to win consistently.
		 */
		for {
			k = ISLT(ts, ssb.keys[ssb.off], ssa.keys[ssa.off], ms)
			if k != 0 {
				if k < 0 {
					goto Fail
				}
				sortslice_copy_incr(&dest, &ssb)
				bcount++
				acount = 0
				nb--
				if nb == 0 {
					goto Succeed
				}
				if bcount >= min_gallop {
					break
				}
			} else {
				sortslice_copy_incr(&dest, &ssa)
				acount++
				bcount = 0
				na--
				if na == 1 {
					goto CopyB
				}
				if acount >= min_gallop {
					break
				}
			}
		}

		/* One run is winning so consistently that galloping may
		 * be a huge win.  So try that, and continue galloping until
		 * (if ever) neither run appears to be winning consistently
		 * anymore.
		 */
		min_gallop++
		for {
			if min_gallop > 1 {
				min_gallop--
			}
			ms.min_gallop = min_gallop
			k = gallop_right(ts, ms, ssb.keys[ssb.off], ssa.keys[ssa.off:], na, 0)
			acount = k
			if k != 0 {
				if k < 0 {
					goto Fail
				}
				sortslice_memcpy(&dest, 0, &ssa, 0, k)
				sortslice_advance(&dest, k)
				sortslice_advance(&ssa, k)
				na -= k
				if na == 1 {
					goto CopyB
				}
				/* na==0 is impossible now if the comparison
				 * function is consistent, but we can't assume
				 * that it is.
				 */
				if na == 0 {
					goto Succeed
				}
			}
			sortslice_copy_incr(&dest, &ssb)
			nb--
			if nb == 0 {
				goto Succeed
			}

			k = gallop_left(ts, ms, ssa.keys[ssa.off], ssb.keys[ssb.off:], nb, 0)
			bcount = k
			if k != 0 {
				if k < 0 {
					goto Fail
				}
				sortslice_memmove(&dest, 0, &ssb, 0, k)
				sortslice_advance(&dest, k)
				sortslice_advance(&ssb, k)
				nb -= k
				if nb == 0 {
					goto Succeed
				}
			}
			sortslice_copy_incr(&dest, &ssa)
			na--
			if na == 1 {
				goto CopyB
			}
			if !(acount >= MIN_GALLOP || bcount >= MIN_GALLOP) {
				break
			}
		}
		min_gallop++ /* penalize it for leaving galloping mode */
		ms.min_gallop = min_gallop
	}
Succeed:
	result = 0
Fail:
	if na != 0 {
		sortslice_memcpy(&dest, 0, &ssa, 0, na)
	}
	return result
CopyB:
	/* The last element of ssa belongs at the end of the merge. */
	sortslice_memmove(&dest, 0, &ssb, 0, nb)
	sortslice_copy(&dest, nb, &ssa, 0)
	return 0
}

/* Merge the na elements starting at pa with the nb elements starting at
 * ssb.keys = ssa.keys + na in a stable way, in-place.  na and nb must be > 0.
 * Must also have that ssa.keys[na-1] belongs at the end of the merge, and
 * should have na >= nb.  See listsort.txt for more info.  Return 0 if
 * successful, -1 if error.
 */
func merge_hi(ts *ThreadState, ms *MergeState, ssa sortslice, na int, ssb sortslice, nb int) int {
	var k int
	var dest, basea, baseb sortslice
	result := -1 /* guilty until proved innocent */
	var min_gallop int
	var acount int /* # of times A won in a row */
	var bcount int /* # of times B won in a row */

	if MERGE_GETMEM(ts, ms, nb) < 0 {
		return -1
	}
	dest = ssb
	sortslice_advance(&dest, nb-1)
	sortslice_memcpy(&ms.a, 0, &ssb, 0, nb)
	basea = ssa
	baseb = ms.a
	// ssb.keys = ms->a.keys + nb - 1, and ssb.values = ms->a.values + nb - 1
	// if ssb.values != NULL
	ssb.keys = ms.a.keys
	if ssb.values != nil {
		ssb.values = ms.a.values
	}
	ssb.off = nb - 1
	sortslice_advance(&ssa, na-1)

	sortslice_copy_decr(&dest, &ssa)
	na--
	if na == 0 {
		goto Succeed
	}
	if nb == 1 {
		goto CopyA
	}

	min_gallop = ms.min_gallop
	for {
		acount = 0
		bcount = 0

		/* Do the straightforward thing until (if ever) one run
		 * appears to win consistently.
		 */
		for {
			k = ISLT(ts, ssb.keys[ssb.off], ssa.keys[ssa.off], ms)
			if k != 0 {
				if k < 0 {
					goto Fail
				}
				sortslice_copy_decr(&dest, &ssa)
				acount++
				bcount = 0
				na--
				if na == 0 {
					goto Succeed
				}
				if acount >= min_gallop {
					break
				}
			} else {
				sortslice_copy_decr(&dest, &ssb)
				bcount++
				acount = 0
				nb--
				if nb == 1 {
					goto CopyA
				}
				if bcount >= min_gallop {
					break
				}
			}
		}

		/* One run is winning so consistently that galloping may
		 * be a huge win.  So try that, and continue galloping until
		 * (if ever) neither run appears to be winning consistently
		 * anymore.
		 */
		min_gallop++
		for {
			if min_gallop > 1 {
				min_gallop--
			}
			ms.min_gallop = min_gallop
			k = gallop_right(ts, ms, ssb.keys[ssb.off], basea.keys[basea.off:], na, na-1)
			if k < 0 {
				goto Fail
			}
			k = na - k
			acount = k
			if k != 0 {
				sortslice_advance(&dest, -k)
				sortslice_advance(&ssa, -k)
				sortslice_memmove(&dest, 1, &ssa, 1, k)
				na -= k
				if na == 0 {
					goto Succeed
				}
			}
			sortslice_copy_decr(&dest, &ssb)
			nb--
			if nb == 1 {
				goto CopyA
			}

			k = gallop_left(ts, ms, ssa.keys[ssa.off], baseb.keys[baseb.off:], nb, nb-1)
			if k < 0 {
				goto Fail
			}
			k = nb - k
			bcount = k
			if k != 0 {
				sortslice_advance(&dest, -k)
				sortslice_advance(&ssb, -k)
				sortslice_memcpy(&dest, 1, &ssb, 1, k)
				nb -= k
				if nb == 1 {
					goto CopyA
				}
				/* nb==0 is impossible now if the comparison
				 * function is consistent, but we can't assume
				 * that it is.
				 */
				if nb == 0 {
					goto Succeed
				}
			}
			sortslice_copy_decr(&dest, &ssa)
			na--
			if na == 0 {
				goto Succeed
			}
			if !(acount >= MIN_GALLOP || bcount >= MIN_GALLOP) {
				break
			}
		}
		min_gallop++ /* penalize it for leaving galloping mode */
		ms.min_gallop = min_gallop
	}
Succeed:
	result = 0
Fail:
	if nb != 0 {
		sortslice_memcpy(&dest, -(nb - 1), &baseb, 0, nb)
	}
	return result
CopyA:
	/* The first element of ssb belongs at the front of the merge. */
	sortslice_memmove(&dest, 1-na, &ssa, 1-na, na)
	sortslice_advance(&dest, -na)
	sortslice_advance(&ssa, -na)
	sortslice_copy(&dest, 0, &ssb, 0)
	return 0
}

/* Merge the two runs at stack indices i and i+1.
 * Returns 0 on success, -1 on error.
 */
func merge_at(ts *ThreadState, ms *MergeState, i int) int {
	var ssa, ssb sortslice
	var na, nb int
	var k int

	ms.merged = true

	ssa = ms.pending[i].base
	na = ms.pending[i].len
	ssb = ms.pending[i+1].base
	nb = ms.pending[i+1].len

	/* Record the length of the combined runs; if i is the 3rd-last
	 * run now, also slide over the last run (which isn't involved
	 * in this merge).  The current run i+1 goes away in any case.
	 */
	ms.pending[i].len = na + nb
	if i == ms.n-3 {
		ms.pending[i+1] = ms.pending[i+2]
	}
	ms.n--

	/* Where does b start in a?  Elements in a before that can be
	 * ignored (already in place).
	 */
	k = gallop_right(ts, ms, ssb.keys[ssb.off], ssa.keys[ssa.off:], na, 0)
	if k < 0 {
		return -1
	}
	sortslice_advance(&ssa, k)
	na -= k
	if na == 0 {
		return 0
	}

	/* Where does a end in b?  Elements in b after that can be
	 * ignored (already in place).
	 */
	nb = gallop_left(ts, ms, ssa.keys[ssa.off+na-1], ssb.keys[ssb.off:], nb, nb-1)
	if nb <= 0 {
		return nb
	}

	/* Merge what remains of the runs, using a temp array with
	 * min(na, nb) elements.
	 */
	if na <= nb {
		return merge_lo(ts, ms, ssa, na, ssb, nb)
	} else {
		return merge_hi(ts, ms, ssa, na, ssb, nb)
	}
}

/* Two adjacent runs begin at index s1. The first run has length n1, and
 * the second run (starting at index s1+n1) has length n2. The list has total
 * length n.
 * Compute the "power" of the first run. See listsort.txt for details.
 */
func powerloop(s1, n1, n2, n int) int {
	result := 0
	/* midpoints a and b:
	 * a = s1 + n1/2
	 * b = s1 + n1 + n2/2 = a + (n1 + n2)/2
	 *
	 * Those may not be integers, though, because of the "/2". So we work with
	 * 2*a and 2*b instead, which are necessarily integers. It makes no
	 * difference to the outcome, since the bits in the expansion of (2*i)/n
	 * are merely shifted one position from those of i/n.
	 */
	a := 2*s1 + n1   /* 2*a */
	b := a + n1 + n2 /* 2*b */
	/* Emulate a/n and b/n one bit a time, until bits differ. */
	for {
		result++
		if a >= n { /* both quotient bits are 1 */
			a -= n
			b -= n
		} else if b >= n { /* a/n bit is 0, b/n bit is 1 */
			break
		} /* else both quotient bits are 0 */
		a <<= 1
		b <<= 1
	}
	return result
}

/* The next run has been identified, of length n2.
 * If there's already a run on the stack, apply the "powersort" merge strategy:
 * compute the topmost run's "power" (depth in a conceptual binary merge tree)
 * and merge adjacent runs on the stack with greater power. See listsort.txt
 * for more info.
 *
 * It's the caller's responsibility to push the new run on the stack when this
 * returns.
 *
 * Returns 0 on success, -1 on error.
 */
func found_new_run(ts *ThreadState, ms *MergeState, n2 int) int {
	if ms.n != 0 {
		p := &ms.pending
		s1 := p[ms.n-1].base.off - ms.basekeys /* start index */
		n1 := p[ms.n-1].len
		power := powerloop(s1, n1, n2, ms.listlen)
		for ms.n > 1 && p[ms.n-2].power > power {
			if merge_at(ts, ms, ms.n-2) < 0 {
				return -1
			}
		}
		p[ms.n-1].power = power
	}
	return 0
}

/* Regardless of invariants, merge all runs on the stack until only one
 * remains.  This is used at the end of the mergesort.
 *
 * Returns 0 on success, -1 on error.
 */
func merge_force_collapse(ts *ThreadState, ms *MergeState) int {
	p := &ms.pending

	for ms.n > 1 {
		n := ms.n - 2
		if n > 0 && p[n-1].len < p[n+1].len {
			n--
		}
		if merge_at(ts, ms, n) < 0 {
			return -1
		}
	}
	return 0
}

/* Return the next minrun value to use. See listsort.txt. */
func minrun_next(ms *MergeState) int {
	ms.mr_current += ms.listlen
	// assert(ms.mr_current >= 0) /* no overflow */
	result := ms.mr_current >> ms.mr_e
	ms.mr_current &= ms.mr_mask
	return result
}

/* Here we define custom comparison functions to optimize for the cases one commonly
 * encounters in practice: homogeneous lists, often of one of the basic types. */

/* This struct holds the comparison function and helper functions
 * selected in the pre-sort check. */

/* These are the special case compare functions.
 * ms->key_compare will always point to one of these: */

/* Heterogeneous compare: default, always safe to fall back on. */
func safe_object_compare(ts *ThreadState, v, w Value, ms *MergeState) int {
	/* No assumptions necessary! */
	return PyObject_RichCompareBool(ts, v, w, Py_LT)
}

/* Homogeneous compare: safe for any two comparable objects of the same type.
 * (ms->key_richcompare is set to ob_type->tp_richcompare in the
 *  pre-sort check.)
 */
func unsafe_object_compare(ts *ThreadState, v, w Value, ms *MergeState) int {
	var res_obj Value
	var res int

	/* No assumptions, because we check first: */
	if !isFunc(Py_TYPE(v).TpRichcompare, ms.key_richcompare) {
		return PyObject_RichCompareBool(ts, v, w, Py_LT)
	}

	res_obj = ms.key_richcompare(ts, v, w, Py_LT)

	if Is(res_obj, Py_NotImplemented) {
		return PyObject_RichCompareBool(ts, v, w, Py_LT)
	}
	if res_obj.IsNULL() {
		return -1
	}

	if PyBool_Check(res_obj) {
		res = b2i(Is(res_obj, Py_True))
	} else {
		res = PyObject_IsTrue(ts, res_obj)
	}

	/* Note that we can't assert
	 *     res == PyObject_RichCompareBool(v, w, Py_LT);
	 * because of evil compare functions like this:
	 *     lambda a, b:  int(random.random() * 3) - 1)
	 * (which is actually in test_sort.py) */
	return res
}

/* Latin string compare: safe for any two latin (one byte per char) strings. */
func unsafe_latin_compare(ts *ThreadState, v, w Value, ms *MergeState) int {
	var length int
	var res int

	/* Modified from Objects/unicodeobject.c:unicode_compare, assuming: */
	vs, ws := asStr(v), asStr(w)

	length = min(PyUnicode_GET_LENGTH(vs), PyUnicode_GET_LENGTH(ws))
	res = bytes.Compare(PyUnicode_DATA(vs)[:length], PyUnicode_DATA(ws)[:length])

	if res != 0 {
		res = b2i(res < 0)
	} else {
		res = b2i(PyUnicode_GET_LENGTH(vs) < PyUnicode_GET_LENGTH(ws))
	}

	return res
}

/* Bounded int compare: compare any two longs that fit in a single machine word. */
func unsafe_long_compare(ts *ThreadState, v, w Value, ms *MergeState) int {
	var v0, w0 int64
	var res int

	/* Modified from Objects/longobject.c:long_compare, assuming: */
	v0, _ = longValue(v) // _PyLong_CompactValue(vl)
	w0, _ = longValue(w) // _PyLong_CompactValue(wl)

	res = b2i(v0 < w0)
	return res
}

/* Float compare: compare any two floats. */
func unsafe_float_compare(ts *ThreadState, v, w Value, ms *MergeState) int {
	var res int

	/* Modified from Objects/floatobject.c:float_richcompare, assuming: */
	res = b2i(PyFloat_AS_DOUBLE(v) < PyFloat_AS_DOUBLE(w))
	return res
}

/* Tuple compare: compare *any* two tuples, using
 * ms->tuple_elem_compare to compare the first elements, which is set
 * using the same pre-sort check as we use for ms->key_compare,
 * but run on the list [x[0] for x in L]. This allows us to optimize compares
 * on two levels (as long as [x[0] for x in L] is type-homogeneous.) The idea is
 * that most tuple compares don't involve x[1:]. */
func unsafe_tuple_compare(ts *ThreadState, v, w Value, ms *MergeState) int {
	var vt, wt *TupleObject
	var i, vlen, wlen int
	var k int

	/* Modified from Objects/tupleobject.c:tuplerichcompare, assuming: */
	vt = asTuple(v)
	wt = asTuple(w)

	vlen = len(vt.ObItem)
	wlen = len(wt.ObItem)

	for i = 0; i < vlen && i < wlen; i++ {
		k = PyObject_RichCompareBool(ts, vt.ObItem[i], wt.ObItem[i], Py_EQ)
		if k < 0 {
			return -1
		}
		if k == 0 {
			break
		}
	}

	if i >= vlen || i >= wlen {
		return b2i(vlen < wlen)
	}

	if i == 0 {
		return ms.tuple_elem_compare(ts, vt.ObItem[i], wt.ObItem[i], ms)
	} else {
		return PyObject_RichCompareBool(ts, vt.ObItem[i], wt.ObItem[i], Py_LT)
	}
}

/* An adaptive, stable, natural mergesort.  See listsort.txt.
 * Returns Py_None on success, NULL on error.  Even in case of error, the
 * list will be some permutation of its input state (nothing is lost or
 * duplicated).
 */
/*[clinic input]
@critical_section
list.sort

    *
    key as keyfunc: object = None
    reverse: bool = False

Sort the list in ascending order and return None.

The sort is in-place (i.e. the list itself is modified) and stable
(i.e. the order of two equal elements is maintained).

If a key function is given, apply it once to each list item and sort
them, ascending or descending, according to their function values.

The reverse flag can be set to sort in descending order.
[clinic start generated code]*/

// orochi: C's MergeState lives on the stack, uninitialized (about 4 KiB). A
// Go one is zeroed on each use, and heap allocated because the compare
// functions are called through pointers, so each thread keeps one for its
// next sort. A sort that starts while another runs (a key or compare
// function that sorts) makes its own. The state clears what the sort left
// in it, so that it keeps nothing alive.
func list_sort_impl(ts *ThreadState, self *ListObject, keyfunc Value, reverse int) Value {
	ms := ts.sortState
	if ms != nil {
		ts.sortState = nil
	} else {
		ms = new(MergeState)
	}
	items, allocated, sorted := self.ObItem, self.allocated, false
	defer func() {
		if !sorted { // a panic of the host's, in a key or compare function
			if len(ms.items) != 0 {
				copy(items, ms.items)
			}
			self.ObItem, self.allocated = items, allocated
		}
	}()
	result := list_sort_with(ts, ms, self, keyfunc, reverse)
	sorted = true
	if clear(ms.items); cap(ms.items) > MERGESTATE_TEMP_SIZE {
		ms.items = nil
	} else {
		ms.items = ms.items[:0]
	}
	top := ms.keysTop
	if ms.merged {
		top = len(ms.temparray)
	}
	clear(ms.temparray[:top])
	clear(ms.pending[:min(ms.runs, MAX_MERGE_PENDING)])
	ms.a = sortslice{}
	ms.runs, ms.merged, ms.keysTop = 0, false, 0
	ts.sortState = ms
	return result
}

func list_sort_with(ts *ThreadState, ms *MergeState, self *ListObject, keyfunc Value, reverse int) Value {
	var nremaining int
	var minrun int
	var lo sortslice
	var saved_ob_size, saved_allocated int
	var saved_ob_item []Value
	var final_ob_item []Value
	result := NULL /* guilty until proved innocent */
	var i int
	var keys []Value
	var n int
	comparesWithoutCode := false // orochi: see MergeState.items

	if Is(keyfunc, Py_None) {
		keyfunc = NULL
	}

	/* The list is temporarily made empty, so that mutations performed
	 * by comparison functions can't affect the slice of memory we're
	 * sorting (allowing mutations during sorting is a core-dump
	 * factory, since ob_item may change).
	 */
	saved_ob_size = len(self.ObItem)
	saved_ob_item = self.ObItem
	saved_allocated = self.allocated
	self.ObItem = nil   // Py_SET_SIZE(self, 0); self->ob_item = NULL
	self.allocated = -1 /* any operation will reset it to >= 0 */

	if keyfunc.IsNULL() {
		keys = nil
		lo.keys = saved_ob_item
		lo.values = nil
	} else {
		if saved_ob_size < MERGESTATE_TEMP_SIZE/2 {
			/* Leverage stack space we allocated but won't otherwise use */
			keys = ms.temparray[saved_ob_size+1 : 2*saved_ob_size+1]
			ms.keysTop = 2*saved_ob_size + 1
		} else {
			keys = make([]Value, saved_ob_size)
		}

		for i = 0; i < saved_ob_size; i++ {
			if _Py_CheckVisit(ts) {
				goto keyfunc_fail
			}
			keys[i] = PyObject_CallOneArg(ts, keyfunc, saved_ob_item[i])
			if keys[i].IsNULL() {
				goto keyfunc_fail
			}
		}

		lo.keys = keys
		lo.values = saved_ob_item
	}

	if sortByWords(ts, saved_ob_item, keys, reverse != 0) { // orochi: see listsort_words.go
		reverse = 0
		goto succeed
	}

	/* The pre-sort check: here's where we decide which compare function to use.
	 * How much optimization is safe? We test for homogeneity with respect to
	 * several properties that are expensive to check at compare-time, and
	 * set ms appropriately. */
	if saved_ob_size > 1 {
		/* Assume the first element is representative of the whole list. */
		keys_are_in_tuples := Py_IS_TYPE(lo.keys[0], &PyTuple_Type) &&
			len(asTuple(lo.keys[0]).ObItem) > 0

		var key_type *TypeObject
		if keys_are_in_tuples {
			key_type = Py_TYPE(PyTuple_GET_ITEM(asTuple(lo.keys[0]), 0))
		} else {
			key_type = Py_TYPE(lo.keys[0])
		}

		keys_are_all_same_type := true
		strings_are_latin := true
		ints_are_bounded := true

		/* Prove that assumption by checking every key. */
		for i = 0; i < saved_ob_size; i++ {

			if keys_are_in_tuples &&
				!(Py_IS_TYPE(lo.keys[i], &PyTuple_Type) && len(asTuple(lo.keys[i]).ObItem) != 0) {
				keys_are_in_tuples = false
				keys_are_all_same_type = false
				break
			}

			/* Note: for lists of tuples, key is the first element of the tuple
			 * lo.keys[i], not lo.keys[i] itself! We verify type-homogeneity
			 * for lists of tuples in the if-statement directly above. */
			var key Value
			if keys_are_in_tuples {
				key = PyTuple_GET_ITEM(asTuple(lo.keys[i]), 0)
			} else {
				key = lo.keys[i]
			}

			if !Py_IS_TYPE(key, key_type) {
				keys_are_all_same_type = false
				/* If keys are in tuple we must loop over the whole list to make
				   sure all items are tuples */
				if !keys_are_in_tuples {
					break
				}
			}

			if keys_are_all_same_type {
				if key_type == &PyLong_Type &&
					ints_are_bounded &&
					!_PyLong_IsCompact(key) {

					ints_are_bounded = false
				} else if key_type == &PyUnicode_Type &&
					strings_are_latin &&
					PyUnicode_KIND(asStr(key)) != PyUnicode_1BYTE_KIND {

					strings_are_latin = false
				}
			}
		}

		/* Choose the best compare, given what we now know about the keys. */
		comparesWithoutCode = keys_are_all_same_type && !keys_are_in_tuples &&
			(key_type == &PyUnicode_Type || key_type == &PyLong_Type || key_type == &PyFloat_Type)
		if keys_are_all_same_type {

			if key_type == &PyUnicode_Type && strings_are_latin {
				ms.key_compare = unsafe_latin_compare
			} else if key_type == &PyLong_Type && ints_are_bounded {
				ms.key_compare = unsafe_long_compare
			} else if key_type == &PyFloat_Type {
				ms.key_compare = unsafe_float_compare
			} else if ms.key_richcompare = key_type.TpRichcompare; ms.key_richcompare != nil {
				ms.key_compare = unsafe_object_compare
			} else {
				ms.key_compare = safe_object_compare
			}
		} else {
			ms.key_compare = safe_object_compare
		}

		if keys_are_in_tuples {
			/* Make sure we're not dealing with tuples of tuples
			 * (remember: here, key_type refers list [key[0] for key in keys]) */
			if key_type == &PyTuple_Type {
				ms.tuple_elem_compare = safe_object_compare
			} else {
				ms.tuple_elem_compare = ms.key_compare
			}

			ms.key_compare = unsafe_tuple_compare
		}
	}
	/* End of pre-sort check: ms is now set properly! */
	if saved_ob_size >= MAX_MINRUN && !comparesWithoutCode && ts.interp.runtime.end.ch != nil { // nobody recovers a panic in the orochi command
		ms.items = append(ms.items[:0], saved_ob_item...)
	}

	merge_init(ms, saved_ob_size, keys != nil, &lo)

	nremaining = saved_ob_size
	if nremaining < 2 {
		goto succeed
	}

	/* Reverse sort stability achieved by initially reversing the list,
	applying a stable forward sort, then reversing the final result. */
	if reverse != 0 {
		if keys != nil {
			reverse_slice(keys, 0, saved_ob_size)
		}
		reverse_slice(saved_ob_item, 0, saved_ob_size)
	}

	/* March over the array once, left to right, finding natural runs,
	 * and extending short natural runs to minrun elements.
	 */
	for {
		/* Identify next run. */
		n = count_run(ts, ms, &lo, nremaining)
		if n < 0 {
			goto fail
		}
		/* If short, extend to min(minrun, nremaining). */
		minrun = minrun_next(ms)
		if n < minrun {
			force := minrun
			if nremaining <= minrun {
				force = nremaining
			}
			if binarysort(ts, ms, &lo, force, n) < 0 {
				goto fail
			}
			n = force
		}
		/* Maybe merge pending runs. */
		if found_new_run(ts, ms, n) < 0 {
			goto fail
		}
		/* Push new run on stack. */
		ms.pending[ms.n].base = lo
		ms.pending[ms.n].len = n
		ms.n++
		ms.runs++
		/* Advance to find next run. */
		sortslice_advance(&lo, n)
		nremaining -= n
		if nremaining == 0 {
			break
		}
	}

	if merge_force_collapse(ts, ms) < 0 {
		goto fail
	}
	lo = ms.pending[0].base

succeed:
	result = Py_None
fail:
	// orochi: the keys are released by dropping them.

	if self.allocated != -1 && !result.IsNULL() {
		/* The user mucked with the list during the sort,
		 * and we don't already have another error to report.
		 */
		PyErr_SetString(ts, PyExc_ValueError, "list modified during sort")
		result = NULL
	}

	if reverse != 0 && saved_ob_size > 1 {
		reverse_slice(saved_ob_item, 0, saved_ob_size)
	}

	merge_freemem(ms)

keyfunc_fail:
	final_ob_item = self.ObItem
	i = len(self.ObItem)
	self.ObItem = saved_ob_item // Py_SET_SIZE(self, saved_ob_size); self->ob_item = saved_ob_item
	self.allocated = saved_allocated
	if final_ob_item != nil {
		/* we cannot use list_clear() for this because it does not
		   guarantee that the list is really empty when it returns */
		// orochi: the items the list got during the sort and their
		// array are released by dropping them.
	}
	return result
}

// PyList_Sort sorts the list v in place.
func PyList_Sort(ts *ThreadState, v Value) int {
	if v.IsNULL() || !PyList_Check(v) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	v = list_sort_impl(ts, asList(v), NULL, 0)
	if v.IsNULL() {
		return -1
	}
	return 0
}

/*[clinic input]
@critical_section
list.reverse

Reverse *IN PLACE*.
[clinic start generated code]*/

func list_reverse_impl(ts *ThreadState, self *ListObject) Value {
	if len(self.ObItem) > 1 {
		reverse_slice(self.ObItem, 0, len(self.ObItem))
	}
	return Py_None
}

// PyList_Reverse reverses the list v in place.
func PyList_Reverse(ts *ThreadState, v Value) int {
	if v.IsNULL() || !PyList_Check(v) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	self := asList(v)
	if len(self.ObItem) > 1 {
		reverse_slice(self.ObItem, 0, len(self.ObItem))
	}
	return 0
}

// PyList_AsTuple returns tuple(v) of the list v.
func PyList_AsTuple(ts *ThreadState, v Value) Value {
	if v.IsNULL() || !PyList_Check(v) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	var ret Value
	self := asList(v)
	ret = _PyTuple_FromArray(self.ObItem).value()
	return ret
}

// _PyList_AsTupleAndClear returns the tuple of the items of self, which it
// leaves empty.
func _PyList_AsTupleAndClear(self *ListObject) Value {
	var ret Value
	if self.ObItem == nil {
		return PyTuple_New(0).value()
	}
	items := self.ObItem
	size := len(self.ObItem)
	self.ObItem = nil // self->ob_item = NULL; Py_SET_SIZE(self, 0)
	// orochi: allocated is reset too. C leaves it as it was, which its
	// only caller (PySequence_Tuple, which drops the list) never sees;
	// list_resize here reslices ob_item within its capacity, which needs
	// allocated <= cap(ob_item), so a list left with allocated > 0 and no
	// items would make the next resize that fits panic.
	self.allocated = 0
	ret = _PyTuple_FromArraySteal(items[:size])
	return ret
}

/*[clinic input]
list.index

    value: object
    start: slice_index(accept={int}) = 0
    stop: slice_index(accept={int}, c_default="PY_SSIZE_T_MAX") = sys.maxsize
    /

Return first index of value.

Raises ValueError if the value is not present.
[clinic start generated code]*/

func list_index_impl(ts *ThreadState, self *ListObject, value Value, start, stop int) Value {
	if start < 0 {
		start += len(self.ObItem)
		if start < 0 {
			start = 0
		}
	}
	if stop < 0 {
		stop += len(self.ObItem)
		if stop < 0 {
			stop = 0
		}
	}
	for i := start; i < stop; i++ {
		if i < len(self.ObItem) {
			if i += skipUnequal(self.ObItem[i:], value); i >= stop {
				break
			}
		}
		obj := list_get_item_ref(self, i)
		if obj.IsNULL() {
			// out-of-bounds
			break
		}
		cmp := PyObject_RichCompareBool(ts, obj, value, Py_EQ)
		if cmp > 0 {
			return PyLong_FromSsize_t(i)
		} else if cmp < 0 {
			return NULL
		}
	}
	PyErr_SetString(ts, PyExc_ValueError, "list.index(x): x not in list")
	return NULL
}

/*[clinic input]
list.count

     value: object
     /

Return number of occurrences of value.
[clinic start generated code]*/

func list_count_impl(ts *ThreadState, self *ListObject, value Value) Value {
	count := 0
	for i := 0; ; i++ {
		if i < len(self.ObItem) {
			i += skipUnequal(self.ObItem[i:], value)
		}
		obj := list_get_item_ref(self, i)
		if obj.IsNULL() {
			// out-of-bounds
			break
		}
		if Is(obj, value) {
			count++
			continue
		}
		cmp := PyObject_RichCompareBool(ts, obj, value, Py_EQ)
		if cmp > 0 {
			count++
		} else if cmp < 0 {
			return NULL
		}
	}
	return PyLong_FromSsize_t(count)
}

/*[clinic input]
@critical_section
list.remove

     value: object
     /

Remove first occurrence of value.

Raises ValueError if the value is not present.
[clinic start generated code]*/

func list_remove_impl(ts *ThreadState, self *ListObject, value Value) Value {
	var i int

	for i = 0; i < len(self.ObItem); i++ {
		if i += skipUnequal(self.ObItem[i:], value); i >= len(self.ObItem) {
			break
		}
		obj := self.ObItem[i]
		cmp := PyObject_RichCompareBool(ts, obj, value, Py_EQ)
		if cmp > 0 {
			if list_ass_slice_lock_held(ts, self, i, i+1, NULL) == 0 {
				return Py_None
			}
			return NULL
		} else if cmp < 0 {
			return NULL
		}
	}
	PyErr_SetString(ts, PyExc_ValueError, "list.remove(x): x not in list")
	return NULL
}

// list_richcompare_impl compares the lists v and w.
func list_richcompare_impl(ts *ThreadState, v, w Value, op int) Value {
	var vl, wl *ListObject
	var i int

	if !PyList_Check(v) || !PyList_Check(w) {
		return Py_NotImplemented
	}

	vl = asList(v)
	wl = asList(w)

	if len(vl.ObItem) != len(wl.ObItem) && (op == Py_EQ || op == Py_NE) {
		/* Shortcut: if the lengths differ, the lists differ */
		if op == Py_EQ {
			return Py_False
		} else {
			return Py_True
		}
	}

	/* Search for the first index where items are different */
	for i = 0; i < len(vl.ObItem) && i < len(wl.ObItem); i++ {
		vitem := vl.ObItem[i]
		witem := wl.ObItem[i]
		if Is(vitem, witem) {
			continue
		}

		k := PyObject_RichCompareBool(ts, vitem, witem, Py_EQ)
		if k < 0 {
			return NULL
		}
		if k == 0 {
			break
		}
	}

	if i >= len(vl.ObItem) || i >= len(wl.ObItem) {
		/* No more items to compare -- compare sizes */
		return Py_RETURN_RICHCOMPARE(len(vl.ObItem), len(wl.ObItem), op)
	}

	/* We have an item that differs -- shortcuts for EQ/NE */
	if op == Py_EQ {
		return Py_False
	}
	if op == Py_NE {
		return Py_True
	}

	/* Compare the final item again using the proper operator */
	vitem := vl.ObItem[i]
	witem := wl.ObItem[i]
	result := PyObject_RichCompare(ts, vitem, witem, op)
	return result
}

// list_richcompare is list's tp_richcompare.
func list_richcompare(ts *ThreadState, v, w Value, op int) Value {
	if _Py_CheckVisit(ts) {
		return NULL
	}
	return list_richcompare_impl(ts, v, w, op)
}

/*[clinic input]
list.__init__

    iterable: object(c_default="NULL") = ()
    /

Built-in mutable sequence.

If no argument is given, the constructor creates a new empty list.
The argument must be an iterable if specified.
[clinic start generated code]*/

func list___init___impl(ts *ThreadState, self *ListObject, iterable Value) int {
	/* Verify list invariants established by PyType_GenericAlloc() */

	/* Empty previous contents */
	if self.ObItem != nil {
		list_clear(self)
	}
	if !iterable.IsNULL() {
		if _list_extend(ts, self, iterable) < 0 {
			return -1
		}
	}
	return 0
}

// list_vectorcall is list(iterable=(), /).
func list_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	if !_PyArg_NoKwnames(ts, "list", kwnames) {
		return NULL
	}
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "list", nargs, 0, 1) {
		return NULL
	}

	list := PyType_GenericAlloc(ts, asType(typ), 0)
	if list.IsNULL() {
		return NULL
	}
	if nargs != 0 {
		if list___init___impl(ts, asList(list), args[0]) != 0 {
			return NULL
		}
	}
	return list
}

/*[clinic input]
list.__sizeof__

Return the size of the list in memory, in bytes.
[clinic start generated code]*/

func list___sizeof___impl(ts *ThreadState, self *ListObject) Value {
	res := uint(Py_TYPE(self.value()).TpBasicsize) // _PyObject_SIZE(Py_TYPE(self))
	res += uint(self.allocated) * sizeofPyObjectPtr
	return PyLong_FromSize_t(res)
}

// list_slice_step_lock_held returns the len items of a from start on,
// step apart.
func list_slice_step_lock_held(ts *ThreadState, a *ListObject, start, step, length int) Value {
	np := list_new_prealloc(ts, length)
	if np == nil {
		return NULL
	}
	var cur uint
	var i int
	src := a.ObItem
	dest := np.ObItem[:length]
	for cur, i = uint(start), 0; i < length; cur, i = cur+uint(step), i+1 {
		v := src[cur]
		dest[i] = v
	}
	np.ObItem = np.ObItem[:length] // Py_SET_SIZE(np, len)
	return np.value()
}

// list_slice_wrap returns aa[start:stop:step].
func list_slice_wrap(ts *ThreadState, aa *ListObject, start, stop, step int) Value {
	var res Value
	length := PySlice_AdjustIndices(len(aa.ObItem), &start, &stop, step)
	if length <= 0 {
		res = PyList_New(0).value()
	} else if step == 1 {
		res = list_slice_lock_held(ts, aa, start, stop)
	} else {
		res = list_slice_step_lock_held(ts, aa, start, step, length)
	}
	return res
}

// list_slice_subscript returns self[item] for the slice item.
func list_slice_subscript(ts *ThreadState, self, item Value) Value {
	var start, stop, step int
	if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
		return NULL
	}
	return list_slice_wrap(ts, asList(self), start, stop, step)
}

// _PyList_SliceSubscript returns _self[item] for the slice item.
func _PyList_SliceSubscript(ts *ThreadState, _self, item Value) Value {
	return list_slice_subscript(ts, _self, item)
}

// list_subscript is list[item].
func list_subscript(ts *ThreadState, _self, item Value) Value {
	self := asList(_self)
	if _PyIndex_Check(item) {
		var i int
		i = PyNumber_AsSsize_t(ts, item, PyExc_IndexError)
		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if i < 0 {
			i += PyList_GET_SIZE(self)
		}
		return list_item(ts, _self, i)
	} else if PySlice_Check(item) {
		return list_slice_subscript(ts, _self, item)
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"list indices must be integers or slices, not %.200s",
			Py_TYPE(item).TpName)
		return NULL
	}
}

// adjust_slice_indexes adjusts the slice indexes to lst and returns the
// slice's length.
func adjust_slice_indexes(lst *ListObject, start, stop *int, step int) int {
	slicelength := PySlice_AdjustIndices(len(lst.ObItem), start, stop,
		step)

	/* Make sure s[5:2] = [..] inserts at the right place:
	   before 5, not before 2. */
	if (step < 0 && *start < *stop) ||
		(step > 0 && *start > *stop) {
		*stop = *start
	}

	return slicelength
}

// list_ass_subscript_lock_held is _self[item] = value (del _self[item] if
// value is NULL).
func list_ass_subscript_lock_held(ts *ThreadState, _self, item, value Value) int {
	self := asList(_self)
	if _PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)
		if i == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		if i < 0 {
			i += PyList_GET_SIZE(self)
		}
		return list_ass_item_lock_held(ts, self, i, value)
	} else if PySlice_Check(item) {
		if container_check_growth(ts, len(self.ObItem)) != 0 {
			return -1
		}
		var start, stop, step int

		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return -1
		}

		if value.IsNULL() {
			/* delete slice */
			var cur uint
			var i int
			var res int

			slicelength := adjust_slice_indexes(self, &start, &stop,
				step)

			if step == 1 {
				return list_ass_slice_lock_held(ts, self, start, stop, value)
			}

			if slicelength <= 0 {
				return 0
			}

			if step < 0 {
				stop = start + 1
				start = stop + step*(slicelength-1) - 1
				step = -step
			}

			// orochi: C keeps the items it removes in garbage, to release
			// them once the list is in shape again; here they are dropped.

			/* drawing pictures might help understand these for
			   loops. Basically, we memmove the parts of the
			   list that are *not* part of the slice: step-1
			   items for each item that is part of the slice,
			   and then tail end of the list that was not
			   covered by the slice */
			for cur, i = uint(start), 0; cur < uint(stop); cur, i = cur+uint(step), i+1 {
				lim := step - 1

				if cur+uint(step) >= uint(len(self.ObItem)) {
					lim = len(self.ObItem) - int(cur) - 1
				}

				copy(self.ObItem[int(cur)-i:], self.ObItem[int(cur)+1:int(cur)+1+lim])
			}
			cur = uint(start) + uint(slicelength)*uint(step)
			if cur < uint(len(self.ObItem)) {
				copy(self.ObItem[int(cur)-slicelength:], self.ObItem[cur:])
			}

			// Py_SET_SIZE(self, Py_SIZE(self) - slicelength), clearing the
			// slots left behind.
			newsize := len(self.ObItem) - slicelength
			clear(self.ObItem[newsize:])
			self.ObItem = self.ObItem[:newsize]
			res = list_resize(ts, self, len(self.ObItem))

			return res
		} else {
			/* assign slice */
			var seq Value
			var cur uint
			var i int

			/* protect against a[::-1] = a */
			if Is(_self, value) {
				seq = list_slice_lock_held(ts, asList(value), 0,
					len(asList(value).ObItem))
			} else {
				seq = PySequence_Fast(ts, value,
					"must assign iterable "+
						"to extended slice")
			}
			if seq.IsNULL() {
				return -1
			}

			slicelength := adjust_slice_indexes(self, &start, &stop,
				step)

			if step == 1 {
				res := list_ass_slice_lock_held(ts, self, start, stop, seq)
				return res
			}

			if len(PySequence_Fast_ITEMS(seq)) != slicelength {
				PyErr_Format(ts, PyExc_ValueError,
					"attempt to assign sequence of "+
						"size %zd to extended slice of "+
						"size %zd",
					len(PySequence_Fast_ITEMS(seq)),
					slicelength)
				return -1
			}

			if slicelength == 0 {
				return 0
			}

			selfitems := self.ObItem
			seqitems := PySequence_Fast_ITEMS(seq)
			for cur, i = uint(start), 0; i < slicelength; cur, i = cur+uint(step), i+1 {
				ins := seqitems[i]
				selfitems[cur] = ins
			}

			return 0
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"list indices must be integers or slices, not %.200s",
			Py_TYPE(item).TpName)
		return -1
	}
}

// list_ass_subscript is list[item] = value (del list[item] if value is NULL).
func list_ass_subscript(ts *ThreadState, self, item, value Value) int {
	return list_ass_subscript_lock_held(ts, self, item, value)
}

/*********************** List Iterator **************************/

// _PyListIterObject is a list_iterator.
type _PyListIterObject struct {
	Object
	itIndex int
	itSeq   *ListObject /* Set to NULL when iterator is exhausted */
}

// PyListIter_Type is list_iterator.
var PyListIter_Type TypeObject

// list_iter is iter(list).
func list_iter(ts *ThreadState, seq Value) Value {
	if !PyList_Check(seq) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	it := &_PyListIterObject{Object: Object{ObType: &PyListIter_Type}}
	it.itIndex = 0
	it.itSeq = asList(seq)
	return valueOf(it)
}

// listiter_next is next() of a list_iterator.
func listiter_next(ts *ThreadState, self Value) Value {
	it := cast[_PyListIterObject](self.O)
	index := it.itIndex
	if index < 0 {
		return NULL
	}

	item := list_get_item_ref(it.itSeq, index)
	if item.IsNULL() {
		// out-of-bounds
		it.itIndex = -1
		it.itSeq = nil
		return NULL
	}
	it.itIndex = index + 1
	return item
}

// listiter_len is the iterator's __length_hint__().
func listiter_len(ts *ThreadState, self Value) Value {
	it := cast[_PyListIterObject](self.O)
	index := it.itIndex
	if index >= 0 {
		length := PyList_GET_SIZE(it.itSeq) - index
		if length >= 0 {
			return PyLong_FromSsize_t(length)
		}
	}
	return PyLong_FromLong(0)
}

// listiter_reduce is the iterator's __reduce__().
func listiter_reduce(ts *ThreadState, it Value) Value {
	return listiter_reduce_general(ts, it, 1)
}

// listiter_setstate is the iterator's __setstate__().
func listiter_setstate(ts *ThreadState, self, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	it := cast[_PyListIterObject](self.O)
	index := PyLong_AsSsize_t(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if it.itSeq != nil {
		if index < -1 {
			index = -1
		} else if index > PyList_GET_SIZE(it.itSeq) {
			index = PyList_GET_SIZE(it.itSeq) /* iterator exhausted */
		}
		it.itIndex = index
	}
	return Py_None
}

/*********************** List Reverse Iterator **************************/

// listreviterobject is a list_reverseiterator.
type listreviterobject struct {
	Object
	itIndex int
	itSeq   *ListObject /* Set to NULL when iterator is exhausted */
}

// PyListRevIter_Type is list_reverseiterator.
var PyListRevIter_Type TypeObject

/*[clinic input]
list.__reversed__

Return a reverse iterator over the list.
[clinic start generated code]*/

func list___reversed___impl(ts *ThreadState, self *ListObject) Value {
	it := &listreviterobject{Object: Object{ObType: &PyListRevIter_Type}}
	it.itIndex = PyList_GET_SIZE(self) - 1
	it.itSeq = self
	return valueOf(it)
}

// listreviter_next is next() of a list_reverseiterator.
func listreviter_next(ts *ThreadState, self Value) Value {
	it := cast[listreviterobject](self.O)
	index := it.itIndex
	if index < 0 {
		return NULL
	}

	seq := it.itSeq
	item := list_get_item_ref(seq, index)
	if !item.IsNULL() {
		it.itIndex = index - 1
		return item
	}
	it.itIndex = -1
	it.itSeq = nil
	return NULL
}

// listreviter_len is the iterator's __length_hint__().
func listreviter_len(ts *ThreadState, self Value) Value {
	it := cast[listreviterobject](self.O)
	index := it.itIndex
	length := index + 1
	if it.itSeq == nil || PyList_GET_SIZE(it.itSeq) < length {
		length = 0
	}
	return PyLong_FromSsize_t(length)
}

// listreviter_reduce is the iterator's __reduce__().
func listreviter_reduce(ts *ThreadState, it Value) Value {
	return listiter_reduce_general(ts, it, 0)
}

// listreviter_setstate is the iterator's __setstate__().
func listreviter_setstate(ts *ThreadState, self, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	it := cast[listreviterobject](self.O)
	index := PyLong_AsSsize_t(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if it.itSeq != nil {
		if index < -1 {
			index = -1
		} else if index > PyList_GET_SIZE(it.itSeq)-1 {
			index = PyList_GET_SIZE(it.itSeq) - 1
		}
		it.itIndex = index
	}
	return Py_None
}

/* common pickling support */

func listiter_reduce_general(ts *ThreadState, _it Value, forward int) Value {
	var list Value
	var iter Value

	/* _PyEval_GetBuiltin can invoke arbitrary code,
	 * call must be before access of iterator pointers.
	 * see issue #101765 */

	// orochi: Py_BuildValue's "N" returns NULL, keeping the exception,
	// when _PyEval_GetBuiltin failed.
	if forward != 0 {
		iter = _PyEval_GetBuiltin(ts, _Py_ID.iter)
		if iter.IsNULL() {
			return NULL
		}
		it := cast[_PyListIterObject](_it.O)
		idx := it.itIndex
		if idx >= 0 {
			return PyTuple_Pack(iter, PyTuple_Pack(it.itSeq.value()), PyLong_FromSsize_t(idx))
		}
	} else {
		iter = _PyEval_GetBuiltin(ts, _Py_ID.reversed)
		if iter.IsNULL() {
			return NULL
		}
		it := cast[listreviterobject](_it.O)
		idx := it.itIndex
		if idx >= 0 {
			return PyTuple_Pack(iter, PyTuple_Pack(it.itSeq.value()), PyLong_FromSsize_t(idx))
		}
	}
	/* empty iterator, create an empty list */
	list = PyList_New(0).value()
	return PyTuple_Pack(iter, PyTuple_Pack(list))
}

// The argument handling of Objects/clinic/listobject.c.h.

func list_insert(ts *ThreadState, self Value, args []Value) Value {
	var return_value Value
	var index int
	var object Value
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "insert", nargs, 2, 2) {
		goto exit
	}
	{
		ival := -1
		if args[0].isSmallInt() {
			ival = int(args[0].smallInt())
		} else {
			iobj := _PyNumber_Index(ts, args[0])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		index = ival
	}
	object = args[1]
	return_value = list_insert_impl(ts, asList(self), index, object)

exit:
	return return_value
}

func py_list_clear(ts *ThreadState, self Value) Value {
	return py_list_clear_impl(ts, asList(self))
}

func list_copy(ts *ThreadState, self Value) Value {
	return list_copy_impl(ts, asList(self))
}

func list_append(ts *ThreadState, self, object Value) Value {
	return list_append_impl(ts, asList(self), object)
}

func list_extend(ts *ThreadState, self, iterable Value) Value {
	return list_extend_impl(ts, asList(self), iterable)
}

func list_pop(ts *ThreadState, self Value, args []Value) Value {
	var return_value Value
	index := -1
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "pop", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	{
		ival := -1
		if args[0].isSmallInt() {
			ival = int(args[0].smallInt())
		} else {
			iobj := _PyNumber_Index(ts, args[0])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		index = ival
	}
skip_optional:
	return_value = list_pop_impl(ts, asList(self), index)

exit:
	return return_value
}

var list_sort__parser = _PyArg_Parser{keywords: []string{"key", "reverse"}, fname: "sort"}

func list_sort(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [2]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	keyfunc := Py_None
	reverse := 0

	if !_PyArg_UnpackKeywordsTo(ts, &list_sort__parser, args, nargs, nil, kwnames,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0, &argsbuf[0], &argsbuf[1]) {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !argsbuf[0].IsNULL() {
		keyfunc = argsbuf[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	reverse = PyObject_IsTrue(ts, argsbuf[1])
	if reverse < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = list_sort_impl(ts, asList(self), keyfunc, reverse)

exit:
	return return_value
}

func list_reverse(ts *ThreadState, self Value) Value {
	return list_reverse_impl(ts, asList(self))
}

func list_index(ts *ThreadState, self Value, args []Value) Value {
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
	return_value = list_index_impl(ts, asList(self), value, start, stop)

exit:
	return return_value
}

func list_count(ts *ThreadState, self, value Value) Value {
	return list_count_impl(ts, asList(self), value)
}

func list_remove(ts *ThreadState, self, value Value) Value {
	return list_remove_impl(ts, asList(self), value)
}

func list___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	base_tp := &PyList_Type
	var iterable Value

	if (Py_IS_TYPE(self, base_tp) ||
		isFunc(Py_TYPE(self).TpNew, base_tp.TpNew)) &&
		!_PyArg_NoKeywords(ts, "list", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "list", len(args.ObItem), 0, 1) {
		goto exit
	}
	if len(args.ObItem) < 1 {
		goto skip_optional
	}
	iterable = args.ObItem[0]
skip_optional:
	return_value = list___init___impl(ts, asList(self), iterable)

exit:
	return return_value
}

func list___sizeof__(ts *ThreadState, self Value) Value {
	return list___sizeof___impl(ts, asList(self))
}

func list___reversed__(ts *ThreadState, self Value) Value {
	return list___reversed___impl(ts, asList(self))
}

// The docstrings of Objects/clinic/listobject.c.h.
const (
	list_insert__doc__ = "insert($self, index, object, /)\n--\n\n" +
		"Insert object before index."
	py_list_clear__doc__ = "clear($self, /)\n--\n\n" +
		"Remove all items from list."
	list_copy__doc__ = "copy($self, /)\n--\n\n" +
		"Return a shallow copy of the list."
	list_append__doc__ = "append($self, object, /)\n--\n\n" +
		"Append object to the end of the list."
	list_extend__doc__ = "extend($self, iterable, /)\n--\n\n" +
		"Extend list by appending elements from the iterable."
	list_pop__doc__ = "pop($self, index=-1, /)\n--\n\n" +
		"Remove and return item at index (default last).\n\n" +
		"Raises IndexError if list is empty or index is out of range."
	list_sort__doc__ = "sort($self, /, *, key=None, reverse=False)\n--\n\n" +
		"Sort the list in ascending order and return None.\n\n" +
		"The sort is in-place (i.e. the list itself is modified) and stable\n" +
		"(i.e. the order of two equal elements is maintained).\n\n" +
		"If a key function is given, apply it once to each list item and sort\n" +
		"them, ascending or descending, according to their function values.\n\n" +
		"The reverse flag can be set to sort in descending order."
	list_reverse__doc__ = "reverse($self, /)\n--\n\n" +
		"Reverse *IN PLACE*."
	list_index__doc__ = "index($self, value, start=0, stop=sys.maxsize, /)\n--\n\n" +
		"Return first index of value.\n\n" +
		"Raises ValueError if the value is not present."
	list_count__doc__ = "count($self, value, /)\n--\n\n" +
		"Return number of occurrences of value."
	list_remove__doc__ = "remove($self, value, /)\n--\n\n" +
		"Remove first occurrence of value.\n\n" +
		"Raises ValueError if the value is not present."
	list___init____doc__ = "list(iterable=(), /)\n--\n\n" +
		"Built-in mutable sequence.\n\n" +
		"If no argument is given, the constructor creates a new empty list.\n" +
		"The argument must be an iterable if specified."
	list___sizeof____doc__ = "__sizeof__($self, /)\n--\n\n" +
		"Return the size of the list in memory, in bytes."
	list___reversed____doc__ = "__reversed__($self, /)\n--\n\n" +
		"Return a reverse iterator over the list."
)

var (
	LIST_INSERT_METHODDEF = PyMethodDef{MlName: "insert", MlMeth: methFastcall(list_insert),
		MlFlags: METH_FASTCALL, MlDoc: list_insert__doc__}
	PY_LIST_CLEAR_METHODDEF = PyMethodDef{MlName: "clear", MlMeth: methNoargs(py_list_clear),
		MlFlags: METH_NOARGS, MlDoc: py_list_clear__doc__}
	LIST_COPY_METHODDEF = PyMethodDef{MlName: "copy", MlMeth: methNoargs(list_copy),
		MlFlags: METH_NOARGS, MlDoc: list_copy__doc__}
	LIST_APPEND_METHODDEF = PyMethodDef{MlName: "append", MlMeth: methO(list_append),
		MlFlags: METH_O, MlDoc: list_append__doc__}
	LIST_EXTEND_METHODDEF = PyMethodDef{MlName: "extend", MlMeth: methO(list_extend),
		MlFlags: METH_O, MlDoc: list_extend__doc__}
	LIST_POP_METHODDEF = PyMethodDef{MlName: "pop", MlMeth: methFastcall(list_pop),
		MlFlags: METH_FASTCALL, MlDoc: list_pop__doc__}
	LIST_SORT_METHODDEF = PyMethodDef{MlName: "sort", MlMeth: methFastcallKw(list_sort),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: list_sort__doc__}
	LIST_REVERSE_METHODDEF = PyMethodDef{MlName: "reverse", MlMeth: methNoargs(list_reverse),
		MlFlags: METH_NOARGS, MlDoc: list_reverse__doc__}
	LIST_INDEX_METHODDEF = PyMethodDef{MlName: "index", MlMeth: methFastcall(list_index),
		MlFlags: METH_FASTCALL, MlDoc: list_index__doc__}
	LIST_COUNT_METHODDEF = PyMethodDef{MlName: "count", MlMeth: methO(list_count),
		MlFlags: METH_O, MlDoc: list_count__doc__}
	LIST_REMOVE_METHODDEF = PyMethodDef{MlName: "remove", MlMeth: methO(list_remove),
		MlFlags: METH_O, MlDoc: list_remove__doc__}
	LIST___SIZEOF___METHODDEF = PyMethodDef{MlName: "__sizeof__", MlMeth: methNoargs(list___sizeof__),
		MlFlags: METH_NOARGS, MlDoc: list___sizeof____doc__}
	LIST___REVERSED___METHODDEF = PyMethodDef{MlName: "__reversed__", MlMeth: methNoargs(list___reversed__),
		MlFlags: METH_NOARGS, MlDoc: list___reversed____doc__}
)

// orochi: length_hint_doc and reduce_doc are setobject.go's, setstate_doc
// rangeobject.go's (C defines them in each file).

var list_slots = TypeSlots{
	PySequenceMethods: PySequenceMethods{
		SqLength:        list_length,
		SqConcat:        list_concat,
		SqRepeat:        list_repeat,
		SqItem:          list_item,
		SqAssItem:       list_ass_item,
		SqContains:      list_contains,
		SqInplaceConcat: list_inplace_concat,
		SqInplaceRepeat: list_inplace_repeat,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:       list_length,
		MpSubscript:    list_subscript,
		MpAssSubscript: list_ass_subscript,
	},
}

func init() {
	PyList_Type = TypeObject{
		TpName:      "list",
		TpBasicsize: 40, // sizeof(PyListObject)
		TpRepr:      list_repr,
		TypeSlots:   &list_slots,
		TpHash:      PyObject_HashNotImplemented,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_BASETYPE | Py_TPFLAGS_LIST_SUBCLASS |
			_Py_TPFLAGS_MATCH_SELF | Py_TPFLAGS_SEQUENCE,
		TpDoc:         list___init____doc__,
		TpRichcompare: list_richcompare,
		TpIter:        list_iter,
		TpMethods: []PyMethodDef{
			{MlName: "__getitem__", MlMeth: methO(list_subscript), MlFlags: METH_O | METH_COEXIST,
				MlDoc: "__getitem__($self, index, /)\n--\n\nReturn self[index]."},
			LIST___REVERSED___METHODDEF,
			LIST___SIZEOF___METHODDEF,
			PY_LIST_CLEAR_METHODDEF,
			LIST_COPY_METHODDEF,
			LIST_APPEND_METHODDEF,
			LIST_INSERT_METHODDEF,
			LIST_EXTEND_METHODDEF,
			LIST_POP_METHODDEF,
			LIST_REMOVE_METHODDEF,
			LIST_INDEX_METHODDEF,
			LIST_COUNT_METHODDEF,
			LIST_REVERSE_METHODDEF,
			LIST_SORT_METHODDEF,
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "lists are generic over the type of their contents"},
		},
		TpInit:       list___init__,
		TpNew:        PyType_GenericNew,
		TpVectorcall: list_vectorcall,
		layout:       layoutOf[ListObject](0),
	}

	PyListIter_Type = TypeObject{
		fastIter:    fastIterList,
		TpName:      "list_iterator",
		TpBasicsize: 32, // sizeof(_PyListIterObject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  listiter_next,
		TpMethods: []PyMethodDef{
			{MlName: "__length_hint__", MlMeth: methNoargs(listiter_len), MlFlags: METH_NOARGS,
				MlDoc: length_hint_doc},
			{MlName: "__reduce__", MlMeth: methNoargs(listiter_reduce), MlFlags: METH_NOARGS,
				MlDoc: reduce_doc},
			{MlName: "__setstate__", MlMeth: methO(listiter_setstate), MlFlags: METH_O,
				MlDoc: setstate_doc},
		},
		layout: layoutOf[_PyListIterObject](0),
	}

	PyListRevIter_Type = TypeObject{
		fastIter:    fastIterListReversed,
		TpName:      "list_reverseiterator",
		TpBasicsize: 32, // sizeof(listreviterobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  listreviter_next,
		TpMethods: []PyMethodDef{
			{MlName: "__length_hint__", MlMeth: methNoargs(listreviter_len), MlFlags: METH_NOARGS,
				MlDoc: length_hint_doc},
			{MlName: "__reduce__", MlMeth: methNoargs(listreviter_reduce), MlFlags: METH_NOARGS,
				MlDoc: reduce_doc},
			{MlName: "__setstate__", MlMeth: methO(listreviter_setstate), MlFlags: METH_O,
				MlDoc: setstate_doc},
		},
		layout: layoutOf[listreviterobject](0),
	}

	registerStaticType(&PyList_Type)
	registerStaticType(&PyListIter_Type)
	registerStaticType(&PyListRevIter_Type)
}

// PyList_Pack returns a new list whose items are a copy of items. It is
// the list counterpart of PyTuple_Pack, for embedding APIs outside this
// package, which cannot turn a *ListObject into a Value.
func PyList_Pack(items ...Value) Value {
	if len(items) == 0 {
		return PyList_New(0).value()
	}
	copied := append([]Value(nil), items...)
	return listFromSlice(copied).value()
}

// listFromRegs is the list of the registers of BUILD_LIST: a new list of
// copies of them. It is out of the loop of the interpreter, whose frame it
// keeps small.
//
//go:noinline
func listFromRegs(items []Value) *ListObject {
	return listFromSlice(append([]Value(nil), items...))
}
