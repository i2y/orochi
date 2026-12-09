// Translates Modules/_heapqmodule.c of CPython 3.14.6 with
// Modules/clinic/_heapqmodule.c.h: the built-in module _heapq, the C
// implementation of the heap functions of the heapq module, with the
// max-heap functions that 3.14 made public (heappush_max, heappop_max,
// heapreplace_max, heapify_max and heappushpop_max).
//
// orochi: how this differs from CPython:
//   - _PyList_ITEMS(heap) is the slice of the list's items: as C reloads
//     the pointer to the items after each comparison (which may run code
//     that changes the list), the code reloads the slice, so that its
//     stores go to the list's current items.
//   - FT_ATOMIC_STORE_PTR_RELAXED, the free-threaded build's atomic store,
//     is a plain store, and the critical sections that the parsing of the
//     arguments enters (@critical_section heap) are gone (orochi runs one
//     thread at a time), as is reference counting. The PyErr_BadInternalCall
//     of a NULL item, which the parsing of the arguments never gives, stays
//     as C has it.
//   - The statics module_doc and __about__ are heapq_module_doc and
//     heapq___about__: the package is one namespace.
//   - The module's slots Py_mod_multiple_interpreters and Py_mod_gil have
//     no counterpart in orochi's PyModuleDef.

/* Drop in replacement for heapq.py

C implementation derived directly from heapq.py in Py2.3
which was written by Kevin O'Connor, augmented by Tim Peters,
annotated by François Pinard, and converted to C by Raymond Hettinger.

*/

package vm

/*[clinic input]
module _heapq
[clinic start generated code]*/

func siftdown(ts *ThreadState, heap *ListObject, startpos, pos int) int {
	var newitem, parent Value
	var arr []Value
	var parentpos, size int
	var cmp int

	size = PyList_GET_SIZE(heap)
	if pos >= size {
		PyErr_SetString(ts, PyExc_IndexError, "index out of range")
		return -1
	}

	/* Follow the path to the root, moving parents down until finding
	   a place newitem fits. */
	arr = _PyList_ITEMS(heap)
	newitem = arr[pos]
	for pos > startpos {
		parentpos = (pos - 1) >> 1
		parent = arr[parentpos]
		cmp = PyObject_RichCompareBool(ts, newitem, parent, Py_LT)
		if cmp < 0 {
			return -1
		}
		if size != PyList_GET_SIZE(heap) {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"list changed size during iteration")
			return -1
		}
		if cmp == 0 {
			break
		}
		arr = _PyList_ITEMS(heap)
		parent = arr[parentpos]
		newitem = arr[pos]
		arr[parentpos] = newitem // FT_ATOMIC_STORE_PTR_RELAXED
		arr[pos] = parent        // FT_ATOMIC_STORE_PTR_RELAXED
		pos = parentpos
	}
	return 0
}

func siftup(ts *ThreadState, heap *ListObject, pos int) int {
	var startpos, endpos, childpos, limit int
	var tmp1, tmp2 Value
	var arr []Value
	var cmp int

	endpos = PyList_GET_SIZE(heap)
	startpos = pos
	if pos >= endpos {
		PyErr_SetString(ts, PyExc_IndexError, "index out of range")
		return -1
	}

	/* Bubble up the smaller child until hitting a leaf. */
	arr = _PyList_ITEMS(heap)
	limit = endpos >> 1 /* smallest pos that has no child */
	for pos < limit {
		/* Set childpos to index of smaller child.   */
		childpos = 2*pos + 1 /* leftmost child position  */
		if childpos+1 < endpos {
			a := arr[childpos]
			b := arr[childpos+1]
			cmp = PyObject_RichCompareBool(ts, a, b, Py_LT)
			if cmp < 0 {
				return -1
			}
			childpos += int(uint(cmp) ^ 1) /* increment when cmp==0 */
			arr = _PyList_ITEMS(heap)      /* arr may have changed */
			if endpos != PyList_GET_SIZE(heap) {
				PyErr_SetString(ts, PyExc_RuntimeError,
					"list changed size during iteration")
				return -1
			}
		}
		/* Move the smaller child up. */
		tmp1 = arr[childpos]
		tmp2 = arr[pos]
		arr[childpos] = tmp2 // FT_ATOMIC_STORE_PTR_RELAXED
		arr[pos] = tmp1      // FT_ATOMIC_STORE_PTR_RELAXED
		pos = childpos
	}
	/* Bubble it up to its final resting place (by sifting its parents down). */
	return siftdown(ts, heap, startpos, pos)
}

// _heapq_heappush__doc__ is the doc of heappush.
const _heapq_heappush__doc__ = "heappush($module, heap, item, /)\n" +
	"--\n" +
	"\n" +
	"Push item onto heap, maintaining the heap invariant."

// _heapq_heappush is the parsing of heappush's arguments that Argument
// Clinic generates.
func _heapq_heappush(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var heap, item Value

	if !_PyArg_CheckPositional(ts, "heappush", nargs, 2, 2) {
		goto exit
	}
	if !PyList_Check(args[0]) {
		_PyArg_BadArgument(ts, "heappush", "argument 1", "list", args[0])
		goto exit
	}
	heap = args[0]
	item = args[1]
	return_value = _heapq_heappush_impl(ts, module, heap, item)

exit:
	return return_value
}

/*[clinic input]
@critical_section heap
_heapq.heappush

    heap: object(subclass_of='&PyList_Type')
    item: object
    /

Push item onto heap, maintaining the heap invariant.
[clinic start generated code]*/

func _heapq_heappush_impl(ts *ThreadState, module, heap, item Value) Value {
	if item.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	// In a free-threaded build, the heap is locked at this point.
	// Therefore, calling _PyList_AppendTakeRef() is safe and no overhead.
	if _PyList_AppendTakeRef(ts, asList(heap), item) != 0 {
		return NULL
	}

	if siftdown(ts, asList(heap), 0, PyList_GET_SIZE(asList(heap))-1) != 0 {
		return NULL
	}
	return Py_None
}

func heappop_internal(ts *ThreadState, heap Value, siftup_func func(ts *ThreadState, heap *ListObject, pos int) int) Value {
	var lastelt, returnitem Value
	var n int

	/* raises IndexError if the heap is empty */
	n = PyList_GET_SIZE(asList(heap))
	if n == 0 {
		PyErr_SetString(ts, PyExc_IndexError, "index out of range")
		return NULL
	}

	lastelt = PyList_GET_ITEM(asList(heap), n-1)
	if PyList_SetSlice(ts, heap, n-1, n, NULL) != 0 {
		return NULL
	}
	n--

	if n == 0 {
		return lastelt
	}
	returnitem = PyList_GET_ITEM(asList(heap), 0)
	list := asList(heap)     // _PyList_CAST(heap)
	list.ObItem[0] = lastelt // FT_ATOMIC_STORE_PTR_RELAXED
	if siftup_func(ts, list, 0) != 0 {
		return NULL
	}
	return returnitem
}

// _heapq_heappop__doc__ is the doc of heappop.
const _heapq_heappop__doc__ = "heappop($module, heap, /)\n" +
	"--\n" +
	"\n" +
	"Pop the smallest item off the heap, maintaining the heap invariant."

// _heapq_heappop is the parsing of heappop's argument that Argument Clinic
// generates.
func _heapq_heappop(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var heap Value

	if !PyList_Check(arg) {
		_PyArg_BadArgument(ts, "heappop", "argument", "list", arg)
		goto exit
	}
	heap = arg
	return_value = _heapq_heappop_impl(ts, module, heap)

exit:
	return return_value
}

/*[clinic input]
@critical_section heap
_heapq.heappop

    heap: object(subclass_of='&PyList_Type')
    /

Pop the smallest item off the heap, maintaining the heap invariant.
[clinic start generated code]*/

func _heapq_heappop_impl(ts *ThreadState, module, heap Value) Value {
	return heappop_internal(ts, heap, siftup)
}

func heapreplace_internal(ts *ThreadState, heap, item Value, siftup_func func(ts *ThreadState, heap *ListObject, pos int) int) Value {
	var returnitem Value

	if PyList_GET_SIZE(asList(heap)) == 0 {
		PyErr_SetString(ts, PyExc_IndexError, "index out of range")
		return NULL
	}

	returnitem = PyList_GET_ITEM(asList(heap), 0)
	list := asList(heap)  // _PyList_CAST(heap)
	list.ObItem[0] = item // FT_ATOMIC_STORE_PTR_RELAXED
	if siftup_func(ts, list, 0) != 0 {
		return NULL
	}
	return returnitem
}

// _heapq_heapreplace__doc__ is the doc of heapreplace.
const _heapq_heapreplace__doc__ = "heapreplace($module, heap, item, /)\n" +
	"--\n" +
	"\n" +
	"Pop and return the current smallest value, and add the new item.\n" +
	"\n" +
	"This is more efficient than heappop() followed by heappush(), and can be\n" +
	"more appropriate when using a fixed-size heap.  Note that the value\n" +
	"returned may be larger than item!  That constrains reasonable uses of\n" +
	"this routine unless written as part of a conditional replacement:\n" +
	"\n" +
	"    if item > heap[0]:\n" +
	"        item = heapreplace(heap, item)"

// _heapq_heapreplace is the parsing of heapreplace's arguments that
// Argument Clinic generates.
func _heapq_heapreplace(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var heap, item Value

	if !_PyArg_CheckPositional(ts, "heapreplace", nargs, 2, 2) {
		goto exit
	}
	if !PyList_Check(args[0]) {
		_PyArg_BadArgument(ts, "heapreplace", "argument 1", "list", args[0])
		goto exit
	}
	heap = args[0]
	item = args[1]
	return_value = _heapq_heapreplace_impl(ts, module, heap, item)

exit:
	return return_value
}

/*[clinic input]
@critical_section heap
_heapq.heapreplace

    heap: object(subclass_of='&PyList_Type')
    item: object
    /

Pop and return the current smallest value, and add the new item.

This is more efficient than heappop() followed by heappush(), and can be
more appropriate when using a fixed-size heap.  Note that the value
returned may be larger than item!  That constrains reasonable uses of
this routine unless written as part of a conditional replacement:

    if item > heap[0]:
        item = heapreplace(heap, item)
[clinic start generated code]*/

func _heapq_heapreplace_impl(ts *ThreadState, module, heap, item Value) Value {
	return heapreplace_internal(ts, heap, item, siftup)
}

// _heapq_heappushpop__doc__ is the doc of heappushpop.
const _heapq_heappushpop__doc__ = "heappushpop($module, heap, item, /)\n" +
	"--\n" +
	"\n" +
	"Push item on the heap, then pop and return the smallest item from the heap.\n" +
	"\n" +
	"The combined action runs more efficiently than heappush() followed by\n" +
	"a separate call to heappop()."

// _heapq_heappushpop is the parsing of heappushpop's arguments that
// Argument Clinic generates.
func _heapq_heappushpop(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var heap, item Value

	if !_PyArg_CheckPositional(ts, "heappushpop", nargs, 2, 2) {
		goto exit
	}
	if !PyList_Check(args[0]) {
		_PyArg_BadArgument(ts, "heappushpop", "argument 1", "list", args[0])
		goto exit
	}
	heap = args[0]
	item = args[1]
	return_value = _heapq_heappushpop_impl(ts, module, heap, item)

exit:
	return return_value
}

/*[clinic input]
@critical_section heap
_heapq.heappushpop

    heap: object(subclass_of='&PyList_Type')
    item: object
    /

Push item on the heap, then pop and return the smallest item from the heap.

The combined action runs more efficiently than heappush() followed by
a separate call to heappop().
[clinic start generated code]*/

func _heapq_heappushpop_impl(ts *ThreadState, module, heap, item Value) Value {
	var returnitem Value
	var cmp int

	if PyList_GET_SIZE(asList(heap)) == 0 {
		return item
	}

	top := PyList_GET_ITEM(asList(heap), 0)
	cmp = PyObject_RichCompareBool(ts, top, item, Py_LT)
	if cmp < 0 {
		return NULL
	}
	if cmp == 0 {
		return item
	}

	if PyList_GET_SIZE(asList(heap)) == 0 {
		PyErr_SetString(ts, PyExc_IndexError, "index out of range")
		return NULL
	}

	returnitem = PyList_GET_ITEM(asList(heap), 0)
	list := asList(heap)  // _PyList_CAST(heap)
	list.ObItem[0] = item // FT_ATOMIC_STORE_PTR_RELAXED
	if siftup(ts, list, 0) != 0 {
		return NULL
	}
	return returnitem
}

func keep_top_bit(n int) int {
	i := 0

	for n > 1 {
		n >>= 1
		i++
	}
	return n << i
}

/* Cache friendly version of heapify()
   -----------------------------------

   Build-up a heap in O(n) time by performing siftup() operations
   on nodes whose children are already heaps.

   The simplest way is to sift the nodes in reverse order from
   n//2-1 to 0 inclusive.  The downside is that children may be
   out of cache by the time their parent is reached.

   A better way is to not wait for the children to go out of cache.
   Once a sibling pair of child nodes have been sifted, immediately
   sift their parent node (while the children are still in cache).

   Both ways build child heaps before their parents, so both ways
   do the exact same number of comparisons and produce exactly
   the same heap.  The only difference is that the traversal
   order is optimized for cache efficiency.
*/

func cache_friendly_heapify(ts *ThreadState, heap Value, siftup_func func(ts *ThreadState, heap *ListObject, pos int) int) Value {
	var i, j, m, mhalf, leftmost int

	m = PyList_GET_SIZE(asList(heap)) >> 1 /* index of first childless node */
	leftmost = keep_top_bit(m+1) - 1       /* leftmost node in row of m */
	mhalf = m >> 1                         /* parent of first childless node */

	for i = leftmost - 1; i >= mhalf; i-- {
		j = i
		for {
			if siftup_func(ts, asList(heap), j) != 0 {
				return NULL
			}
			if j&1 == 0 {
				break
			}
			j >>= 1
		}
	}

	for i = m - 1; i >= leftmost; i-- {
		j = i
		for {
			if siftup_func(ts, asList(heap), j) != 0 {
				return NULL
			}
			if j&1 == 0 {
				break
			}
			j >>= 1
		}
	}
	return Py_None
}

func heapify_internal(ts *ThreadState, heap Value, siftup_func func(ts *ThreadState, heap *ListObject, pos int) int) Value {
	var i, n int

	/* For heaps likely to be bigger than L1 cache, we use the cache
	   friendly heapify function.  For smaller heaps that fit entirely
	   in cache, we prefer the simpler algorithm with less branching.
	*/
	n = PyList_GET_SIZE(asList(heap))
	if n > 2500 {
		return cache_friendly_heapify(ts, heap, siftup_func)
	}

	/* Transform bottom-up.  The largest index there's any point to
	   looking at is the largest with a child index in-range, so must
	   have 2*i + 1 < n, or i < (n-1)/2.  If n is even = 2*j, this is
	   (2*j-1)/2 = j-1/2 so j-1 is the largest, which is n//2 - 1.  If
	   n is odd = 2*j+1, this is (2*j+1-1)/2 = j so j-1 is the largest,
	   and that's again n//2-1.
	*/
	for i = (n >> 1) - 1; i >= 0; i-- {
		if siftup_func(ts, asList(heap), i) != 0 {
			return NULL
		}
	}
	return Py_None
}

// _heapq_heapify__doc__ is the doc of heapify.
const _heapq_heapify__doc__ = "heapify($module, heap, /)\n" +
	"--\n" +
	"\n" +
	"Transform list into a heap, in-place, in O(len(heap)) time."

// _heapq_heapify is the parsing of heapify's argument that Argument Clinic
// generates.
func _heapq_heapify(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var heap Value

	if !PyList_Check(arg) {
		_PyArg_BadArgument(ts, "heapify", "argument", "list", arg)
		goto exit
	}
	heap = arg
	return_value = _heapq_heapify_impl(ts, module, heap)

exit:
	return return_value
}

/*[clinic input]
@critical_section heap
_heapq.heapify

    heap: object(subclass_of='&PyList_Type')
    /

Transform list into a heap, in-place, in O(len(heap)) time.
[clinic start generated code]*/

func _heapq_heapify_impl(ts *ThreadState, module, heap Value) Value {
	return heapify_internal(ts, heap, siftup)
}

func siftdown_max(ts *ThreadState, heap *ListObject, startpos, pos int) int {
	var newitem, parent Value
	var arr []Value
	var parentpos, size int
	var cmp int

	size = PyList_GET_SIZE(heap)
	if pos >= size {
		PyErr_SetString(ts, PyExc_IndexError, "index out of range")
		return -1
	}

	/* Follow the path to the root, moving parents down until finding
	   a place newitem fits. */
	arr = _PyList_ITEMS(heap)
	newitem = arr[pos]
	for pos > startpos {
		parentpos = (pos - 1) >> 1
		parent = arr[parentpos]
		cmp = PyObject_RichCompareBool(ts, parent, newitem, Py_LT)
		if cmp < 0 {
			return -1
		}
		if size != PyList_GET_SIZE(heap) {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"list changed size during iteration")
			return -1
		}
		if cmp == 0 {
			break
		}
		arr = _PyList_ITEMS(heap)
		parent = arr[parentpos]
		newitem = arr[pos]
		arr[parentpos] = newitem // FT_ATOMIC_STORE_PTR_RELAXED
		arr[pos] = parent        // FT_ATOMIC_STORE_PTR_RELAXED
		pos = parentpos
	}
	return 0
}

func siftup_max(ts *ThreadState, heap *ListObject, pos int) int {
	var startpos, endpos, childpos, limit int
	var tmp1, tmp2 Value
	var arr []Value
	var cmp int

	endpos = PyList_GET_SIZE(heap)
	startpos = pos
	if pos >= endpos {
		PyErr_SetString(ts, PyExc_IndexError, "index out of range")
		return -1
	}

	/* Bubble up the larger child until hitting a leaf. */
	arr = _PyList_ITEMS(heap)
	limit = endpos >> 1 /* smallest pos that has no child */
	for pos < limit {
		/* Set childpos to index of larger child.   */
		childpos = 2*pos + 1 /* leftmost child position  */
		if childpos+1 < endpos {
			a := arr[childpos+1]
			b := arr[childpos]
			cmp = PyObject_RichCompareBool(ts, a, b, Py_LT)
			if cmp < 0 {
				return -1
			}
			childpos += int(uint(cmp) ^ 1) /* increment when cmp==0 */
			arr = _PyList_ITEMS(heap)      /* arr may have changed */
			if endpos != PyList_GET_SIZE(heap) {
				PyErr_SetString(ts, PyExc_RuntimeError,
					"list changed size during iteration")
				return -1
			}
		}
		/* Move the larger child up. */
		tmp1 = arr[childpos]
		tmp2 = arr[pos]
		arr[childpos] = tmp2 // FT_ATOMIC_STORE_PTR_RELAXED
		arr[pos] = tmp1      // FT_ATOMIC_STORE_PTR_RELAXED
		pos = childpos
	}
	/* Bubble it up to its final resting place (by sifting its parents down). */
	return siftdown_max(ts, heap, startpos, pos)
}

// _heapq_heappush_max__doc__ is the doc of heappush_max.
const _heapq_heappush_max__doc__ = "heappush_max($module, heap, item, /)\n" +
	"--\n" +
	"\n" +
	"Push item onto max heap, maintaining the heap invariant."

// _heapq_heappush_max is the parsing of heappush_max's arguments that
// Argument Clinic generates.
func _heapq_heappush_max(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var heap, item Value

	if !_PyArg_CheckPositional(ts, "heappush_max", nargs, 2, 2) {
		goto exit
	}
	if !PyList_Check(args[0]) {
		_PyArg_BadArgument(ts, "heappush_max", "argument 1", "list", args[0])
		goto exit
	}
	heap = args[0]
	item = args[1]
	return_value = _heapq_heappush_max_impl(ts, module, heap, item)

exit:
	return return_value
}

/*[clinic input]
@critical_section heap
_heapq.heappush_max

    heap: object(subclass_of='&PyList_Type')
    item: object
    /

Push item onto max heap, maintaining the heap invariant.
[clinic start generated code]*/

func _heapq_heappush_max_impl(ts *ThreadState, module, heap, item Value) Value {
	if item.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	// In a free-threaded build, the heap is locked at this point.
	// Therefore, calling _PyList_AppendTakeRef() is safe and no overhead.
	if _PyList_AppendTakeRef(ts, asList(heap), item) != 0 {
		return NULL
	}

	if siftdown_max(ts, asList(heap), 0, PyList_GET_SIZE(asList(heap))-1) != 0 {
		return NULL
	}

	return Py_None
}

// _heapq_heappop_max__doc__ is the doc of heappop_max.
const _heapq_heappop_max__doc__ = "heappop_max($module, heap, /)\n" +
	"--\n" +
	"\n" +
	"Maxheap variant of heappop."

// _heapq_heappop_max is the parsing of heappop_max's argument that
// Argument Clinic generates.
func _heapq_heappop_max(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var heap Value

	if !PyList_Check(arg) {
		_PyArg_BadArgument(ts, "heappop_max", "argument", "list", arg)
		goto exit
	}
	heap = arg
	return_value = _heapq_heappop_max_impl(ts, module, heap)

exit:
	return return_value
}

/*[clinic input]
@critical_section heap
_heapq.heappop_max

    heap: object(subclass_of='&PyList_Type')
    /

Maxheap variant of heappop.
[clinic start generated code]*/

func _heapq_heappop_max_impl(ts *ThreadState, module, heap Value) Value {
	return heappop_internal(ts, heap, siftup_max)
}

// _heapq_heapreplace_max__doc__ is the doc of heapreplace_max.
const _heapq_heapreplace_max__doc__ = "heapreplace_max($module, heap, item, /)\n" +
	"--\n" +
	"\n" +
	"Maxheap variant of heapreplace."

// _heapq_heapreplace_max is the parsing of heapreplace_max's arguments
// that Argument Clinic generates.
func _heapq_heapreplace_max(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var heap, item Value

	if !_PyArg_CheckPositional(ts, "heapreplace_max", nargs, 2, 2) {
		goto exit
	}
	if !PyList_Check(args[0]) {
		_PyArg_BadArgument(ts, "heapreplace_max", "argument 1", "list", args[0])
		goto exit
	}
	heap = args[0]
	item = args[1]
	return_value = _heapq_heapreplace_max_impl(ts, module, heap, item)

exit:
	return return_value
}

/*[clinic input]
@critical_section heap
_heapq.heapreplace_max

    heap: object(subclass_of='&PyList_Type')
    item: object
    /

Maxheap variant of heapreplace.
[clinic start generated code]*/

func _heapq_heapreplace_max_impl(ts *ThreadState, module, heap, item Value) Value {
	return heapreplace_internal(ts, heap, item, siftup_max)
}

// _heapq_heapify_max__doc__ is the doc of heapify_max.
const _heapq_heapify_max__doc__ = "heapify_max($module, heap, /)\n" +
	"--\n" +
	"\n" +
	"Maxheap variant of heapify."

// _heapq_heapify_max is the parsing of heapify_max's argument that
// Argument Clinic generates.
func _heapq_heapify_max(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var heap Value

	if !PyList_Check(arg) {
		_PyArg_BadArgument(ts, "heapify_max", "argument", "list", arg)
		goto exit
	}
	heap = arg
	return_value = _heapq_heapify_max_impl(ts, module, heap)

exit:
	return return_value
}

/*[clinic input]
@critical_section heap
_heapq.heapify_max

    heap: object(subclass_of='&PyList_Type')
    /

Maxheap variant of heapify.
[clinic start generated code]*/

func _heapq_heapify_max_impl(ts *ThreadState, module, heap Value) Value {
	return heapify_internal(ts, heap, siftup_max)
}

// _heapq_heappushpop_max__doc__ is the doc of heappushpop_max.
const _heapq_heappushpop_max__doc__ = "heappushpop_max($module, heap, item, /)\n" +
	"--\n" +
	"\n" +
	"Maxheap variant of heappushpop.\n" +
	"\n" +
	"The combined action runs more efficiently than heappush_max()\n" +
	"followed by a separate call to heappop_max()."

// _heapq_heappushpop_max is the parsing of heappushpop_max's arguments
// that Argument Clinic generates.
func _heapq_heappushpop_max(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var heap, item Value

	if !_PyArg_CheckPositional(ts, "heappushpop_max", nargs, 2, 2) {
		goto exit
	}
	if !PyList_Check(args[0]) {
		_PyArg_BadArgument(ts, "heappushpop_max", "argument 1", "list", args[0])
		goto exit
	}
	heap = args[0]
	item = args[1]
	return_value = _heapq_heappushpop_max_impl(ts, module, heap, item)

exit:
	return return_value
}

/*[clinic input]
@critical_section heap
_heapq.heappushpop_max

    heap: object(subclass_of='&PyList_Type')
    item: object
    /

Maxheap variant of heappushpop.

The combined action runs more efficiently than heappush_max()
followed by a separate call to heappop_max().
[clinic start generated code]*/

func _heapq_heappushpop_max_impl(ts *ThreadState, module, heap, item Value) Value {
	var returnitem Value
	var cmp int

	if PyList_GET_SIZE(asList(heap)) == 0 {
		return item
	}

	top := PyList_GET_ITEM(asList(heap), 0)
	cmp = PyObject_RichCompareBool(ts, item, top, Py_LT)
	if cmp < 0 {
		return NULL
	}
	if cmp == 0 {
		return item
	}

	if PyList_GET_SIZE(asList(heap)) == 0 {
		PyErr_SetString(ts, PyExc_IndexError, "index out of range")
		return NULL
	}

	returnitem = PyList_GET_ITEM(asList(heap), 0)
	list := asList(heap)  // _PyList_CAST(heap)
	list.ObItem[0] = item // FT_ATOMIC_STORE_PTR_RELAXED
	if siftup_max(ts, list, 0) < 0 {
		return NULL
	}
	return returnitem
}

// heapq_methods are the functions of the _heapq module.
var heapq_methods = []PyMethodDef{
	{MlName: "heappush", MlMeth: methFastcall(_heapq_heappush), MlFlags: METH_FASTCALL,
		MlDoc: _heapq_heappush__doc__},
	{MlName: "heappushpop", MlMeth: methFastcall(_heapq_heappushpop), MlFlags: METH_FASTCALL,
		MlDoc: _heapq_heappushpop__doc__},
	{MlName: "heappop", MlMeth: methO(_heapq_heappop), MlFlags: METH_O,
		MlDoc: _heapq_heappop__doc__},
	{MlName: "heapreplace", MlMeth: methFastcall(_heapq_heapreplace), MlFlags: METH_FASTCALL,
		MlDoc: _heapq_heapreplace__doc__},
	{MlName: "heapify", MlMeth: methO(_heapq_heapify), MlFlags: METH_O,
		MlDoc: _heapq_heapify__doc__},

	{MlName: "heappush_max", MlMeth: methFastcall(_heapq_heappush_max), MlFlags: METH_FASTCALL,
		MlDoc: _heapq_heappush_max__doc__},
	{MlName: "heappushpop_max", MlMeth: methFastcall(_heapq_heappushpop_max), MlFlags: METH_FASTCALL,
		MlDoc: _heapq_heappushpop_max__doc__},
	{MlName: "heappop_max", MlMeth: methO(_heapq_heappop_max), MlFlags: METH_O,
		MlDoc: _heapq_heappop_max__doc__},
	{MlName: "heapreplace_max", MlMeth: methFastcall(_heapq_heapreplace_max), MlFlags: METH_FASTCALL,
		MlDoc: _heapq_heapreplace_max__doc__},
	{MlName: "heapify_max", MlMeth: methO(_heapq_heapify_max), MlFlags: METH_O,
		MlDoc: _heapq_heapify_max__doc__},
}

// heapq_module_doc is the doc of the module (C's module_doc; orochi: see
// the file's comment).
const heapq_module_doc = "Heap queue algorithm (a.k.a. priority queue).\n" +
	"\n" +
	"Heaps are arrays for which a[k] <= a[2*k+1] and a[k] <= a[2*k+2] for\n" +
	"all k, counting elements from 0.  For the sake of comparison,\n" +
	"non-existing elements are considered to be infinite.  The interesting\n" +
	"property of a heap is that a[0] is always its smallest element.\n" +
	"\n" +
	"Usage:\n" +
	"\n" +
	"heap = []            # creates an empty heap\n" +
	"heappush(heap, item) # pushes a new item on the heap\n" +
	"item = heappop(heap) # pops the smallest item from the heap\n" +
	"item = heap[0]       # smallest item on the heap without popping it\n" +
	"heapify(x)           # transforms list into a heap, in-place, in linear time\n" +
	"item = heapreplace(heap, item) # pops and returns smallest item, and adds\n" +
	"                               # new item; the heap size is unchanged\n" +
	"\n" +
	"Our API differs from textbook heap algorithms as follows:\n" +
	"\n" +
	"- We use 0-based indexing.  This makes the relationship between the\n" +
	"  index for a node and the indexes for its children slightly less\n" +
	"  obvious, but is more suitable since Python uses 0-based indexing.\n" +
	"\n" +
	"- Our heappop() method returns the smallest item, not the largest.\n" +
	"\n" +
	"These two make it possible to view the heap as a regular Python list\n" +
	"without surprises: heap[0] is the smallest item, and heap.sort()\n" +
	"maintains the heap invariant!\n"

// heapq___about__ is the module's __about__ (C's __about__; orochi: see
// the file's comment).
const heapq___about__ = "Heap queues\n" +
	"\n" +
	"[explanation by François Pinard]\n" +
	"\n" +
	"Heaps are arrays for which a[k] <= a[2*k+1] and a[k] <= a[2*k+2] for\n" +
	"all k, counting elements from 0.  For the sake of comparison,\n" +
	"non-existing elements are considered to be infinite.  The interesting\n" +
	"property of a heap is that a[0] is always its smallest element.\n" +
	"\n" +
	"The strange invariant above is meant to be an efficient memory\n" +
	"representation for a tournament.  The numbers below are 'k', not a[k]:\n" +
	"\n" +
	"                                   0\n" +
	"\n" +
	"                  1                                 2\n" +
	"\n" +
	"          3               4                5               6\n" +
	"\n" +
	"      7       8       9       10      11      12      13      14\n" +
	"\n" +
	"    15 16   17 18   19 20   21 22   23 24   25 26   27 28   29 30\n" +
	"\n" +
	"\n" +
	"In the tree above, each cell 'k' is topping '2*k+1' and '2*k+2'.  In\n" +
	"a usual binary tournament we see in sports, each cell is the winner\n" +
	"over the two cells it tops, and we can trace the winner down the tree\n" +
	"to see all opponents s/he had.  However, in many computer applications\n" +
	"of such tournaments, we do not need to trace the history of a winner.\n" +
	"To be more memory efficient, when a winner is promoted, we try to\n" +
	"replace it by something else at a lower level, and the rule becomes\n" +
	"that a cell and the two cells it tops contain three different items,\n" +
	"but the top cell \"wins\" over the two topped cells.\n" +
	"\n" +
	"If this heap invariant is protected at all time, index 0 is clearly\n" +
	"the overall winner.  The simplest algorithmic way to remove it and\n" +
	"find the \"next\" winner is to move some loser (let's say cell 30 in the\n" +
	"diagram above) into the 0 position, and then percolate this new 0 down\n" +
	"the tree, exchanging values, until the invariant is re-established.\n" +
	"This is clearly logarithmic on the total number of items in the tree.\n" +
	"By iterating over all items, you get an O(n ln n) sort.\n" +
	"\n" +
	"A nice feature of this sort is that you can efficiently insert new\n" +
	"items while the sort is going on, provided that the inserted items are\n" +
	"not \"better\" than the last 0'th element you extracted.  This is\n" +
	"especially useful in simulation contexts, where the tree holds all\n" +
	"incoming events, and the \"win\" condition means the smallest scheduled\n" +
	"time.  When an event schedule other events for execution, they are\n" +
	"scheduled into the future, so they can easily go into the heap.  So, a\n" +
	"heap is a good structure for implementing schedulers (this is what I\n" +
	"used for my MIDI sequencer :-).\n" +
	"\n" +
	"Various structures for implementing schedulers have been extensively\n" +
	"studied, and heaps are good for this, as they are reasonably speedy,\n" +
	"the speed is almost constant, and the worst case is not much different\n" +
	"than the average case.  However, there are other representations which\n" +
	"are more efficient overall, yet the worst cases might be terrible.\n" +
	"\n" +
	"Heaps are also very useful in big disk sorts.  You most probably all\n" +
	"know that a big sort implies producing \"runs\" (which are pre-sorted\n" +
	"sequences, which size is usually related to the amount of CPU memory),\n" +
	"followed by a merging passes for these runs, which merging is often\n" +
	"very cleverly organised[1].  It is very important that the initial\n" +
	"sort produces the longest runs possible.  Tournaments are a good way\n" +
	"to that.  If, using all the memory available to hold a tournament, you\n" +
	"replace and percolate items that happen to fit the current run, you'll\n" +
	"produce runs which are twice the size of the memory for random input,\n" +
	"and much better for input fuzzily ordered.\n" +
	"\n" +
	"Moreover, if you output the 0'th item on disk and get an input which\n" +
	"may not fit in the current tournament (because the value \"wins\" over\n" +
	"the last output value), it cannot fit in the heap, so the size of the\n" +
	"heap decreases.  The freed memory could be cleverly reused immediately\n" +
	"for progressively building a second heap, which grows at exactly the\n" +
	"same rate the first heap is melting.  When the first heap completely\n" +
	"vanishes, you switch heaps and start a new run.  Clever and quite\n" +
	"effective!\n" +
	"\n" +
	"In a word, heaps are useful memory structures to know.  I use them in\n" +
	"a few applications, and I think it is good to keep a 'heap' module\n" +
	"around. :-)\n" +
	"\n" +
	"--------------------\n" +
	"[1] The disk balancing algorithms which are current, nowadays, are\n" +
	"more annoying than clever, and this is a consequence of the seeking\n" +
	"capabilities of the disks.  On devices which cannot seek, like big\n" +
	"tape drives, the story was quite different, and one had to be very\n" +
	"clever to ensure (far in advance) that each tape movement will be the\n" +
	"most effective possible (that is, will best participate at\n" +
	"\"progressing\" the merge).  Some tapes were even able to read\n" +
	"backwards, and this was also used to avoid the rewinding time.\n" +
	"Believe me, real good tape sorts were quite spectacular to watch!\n" +
	"From all times, sorting has always been a Great Art! :-)\n"

// heapq_exec fills in the _heapq module.
func heapq_exec(ts *ThreadState, m Value) int {
	if PyModule_Add(ts, m, "__about__", PyUnicode_FromString(heapq___about__)) < 0 {
		return -1
	}
	return 0
}

// _heapqmodule is the definition of the _heapq module.
var _heapqmodule = PyModuleDef{
	MName:    "_heapq",
	MDoc:     heapq_module_doc,
	MMethods: heapq_methods,
	MExec:    heapq_exec,
}

// PyInit__heapq makes the _heapq module.
func PyInit__heapq(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_heapqmodule)
}

func init() {
	PyImport_AppendInittab("_heapq", PyInit__heapq)
}
