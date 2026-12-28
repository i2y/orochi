// Translates Modules/_collectionsmodule.c of CPython 3.15.3 with
// Modules/clinic/_collectionsmodule.c.h: the built-in module _collections,
// which the collections module builds on: deque and its iterators,
// defaultdict, _count_elements (for Counter) and _tuplegetter (for
// namedtuple).
//
// orochi: how this differs from CPython:
//   - The types of the module are static types, shared by all interpreters
//     (registerStaticType), with CPython's names, slots, flags, sizes and
//     docstrings. CPython makes them heap types per module object with
//     PyType_FromMetaclass. They stand for those heap types (see specSlots of
//     TypeObject): Python code sees the __flags__ and the __module__ of heap
//     types, but every _collections module object of every interpreter has
//     the same types. The Go names of the types are those that CPython gave
//     its static types before they became heap types (deque_type,
//     defdict_type, dequeiter_type, dequereviter_type, tuplegetter_type).
//   - The module state (collections_state) holds those static types. Each
//     module object has one (PyModule_SetState in collections_exec, where C
//     allocates m_size bytes with the module); get_module_state_by_cls and
//     find_module_state_by_def, which cannot find the module of a static
//     type, return collections_static_state, which holds the same types.
//   - The C statics get_module_state, get_module_state_by_cls and
//     find_module_state_by_def are collections_get_module_state,
//     collections_get_module_state_by_cls and
//     collections_find_module_state_by_def: other modules of CPython have
//     statics of the same names, and the package is one namespace.
//     valid_index (the same function in Objects/listobject.c) is
//     listobject.go's, and reduce_doc and length_hint_doc (the same names
//     and texts in several C files) are setobject.go's.
//   - defaultdict's Py_tp_token, which defdict_or looks for with
//     PyType_GetBaseByToken, is the static type itself: defdict_or asks
//     PyType_IsSubtype.
//   - The free list of blocks (MAXFREEBLOCKS, numfreeblocks, freeblocks) is
//     left out: newblock allocates a block, which cannot fail (Go's
//     allocator does not return NULL), so the memory-error paths after
//     newblock() disappear, with deque_clear's alternate method that only
//     runs when no new block can be allocated; freeblock leaves the block
//     to the collector. MARK_END sets the link to nil, as in C's debug
//     builds (so that a dropped block is not reachable from the deque);
//     CHECK_END and CHECK_NOT_END are assertions and disappear.
//   - Where C stops owning an item that a block still points to (a pop, a
//     move of rotate, the decrefs of deque_clear), the Go code clears the
//     slot, so that the collector does not keep the item alive through a
//     block that the deque or one of its iterators still holds.
//   - Deallocation, GC traversal and clearing (deque_dealloc,
//     deque_traverse, dequeiter_traverse, dequeiter_clear,
//     dequeiter_dealloc, defdict_dealloc, defdict_traverse,
//     defdict_tp_clear, tuplegetter_traverse, tuplegetter_clear,
//     tuplegetter_dealloc, collections_traverse, collections_clear,
//     collections_free) and critical sections disappear. deque_clear,
//     deque's tp_clear in C, stays for the methods that call it.

package vm

/*[clinic input]
module _collections
class _tuplegetter "_tuplegetterobject *" "clinic_state()->tuplegetter_type"
class _collections.deque "dequeobject *" "clinic_state()->deque_type"
[clinic start generated code]*/

// collections_state is the state of the _collections module (orochi: see
// the header).
type collections_state struct {
	dequeType        *TypeObject
	defdictType      *TypeObject
	dequeiterType    *TypeObject
	dequereviterType *TypeObject
	tuplegetterType  *TypeObject
}

// collections_static_state is the state that
// collections_get_module_state_by_cls and
// collections_find_module_state_by_def return (orochi: see the header).
var collections_static_state = collections_state{
	dequeType:        &deque_type,
	defdictType:      &defdict_type,
	dequeiterType:    &dequeiter_type,
	dequereviterType: &dequereviter_type,
	tuplegetterType:  &tuplegetter_type,
}

// collections_get_module_state returns the state of the module mod (C's
// get_module_state; orochi: see the header).
func collections_get_module_state(mod Value) *collections_state {
	state := asModule(mod).mdState // _PyModule_GetState(mod)
	return state.(*collections_state)
}

// collections_get_module_state_by_cls returns the state of the module of
// the type cls (C's get_module_state_by_cls; orochi: see the header).
func collections_get_module_state_by_cls(cls *TypeObject) *collections_state {
	return &collections_static_state
}

// collections_find_module_state_by_def returns the state of the
// _collections module that defines type or one of its bases (C's
// find_module_state_by_def; orochi: see the header).
func collections_find_module_state_by_def(typ *TypeObject) *collections_state {
	return &collections_static_state
}

/* collections module implementation of a deque() datatype
   Written and maintained by Raymond D. Hettinger <python@rcn.com>
*/

/* The block length may be set to any number over 1.  Larger numbers
 * reduce the number of calls to the memory allocator, give faster
 * indexing and rotation, and reduce the link to data overhead ratio.
 * Making the block length a power of two speeds-up the modulo
 * and division calculations in deque_item() and deque_ass_item().
 */

const (
	BLOCKLEN = 64
	CENTER   = (BLOCKLEN - 1) / 2
)

/* Data for deque objects is stored in a doubly-linked list of fixed
 * length blocks.  This assures that appends or pops never move any
 * other data elements besides the one being appended or popped.
 *
 * Another advantage is that it completely avoids use of realloc(),
 * resulting in more predictable performance.
 *
 * Textbook implementations of doubly-linked lists store one datum
 * per link, but that gives them a 200% memory overhead (a prev and
 * next link for each datum) and it costs one malloc() call per data
 * element.  By using fixed-length blocks, the link to data ratio is
 * significantly improved and there are proportionally fewer calls
 * to malloc() and free().  The data blocks of consecutive pointers
 * also improve cache locality.
 *
 * The list of blocks is never empty, so d.leftblock and d.rightblock
 * are never equal to NULL.  The list is not circular.
 *
 * A deque d's first element is at d.leftblock[leftindex]
 * and its last element is at d.rightblock[rightindex].
 *
 * Unlike Python slice indices, these indices are inclusive on both
 * ends.  This makes the algorithms for left and right operations
 * more symmetrical and it simplifies the design.
 *
 * The indices, d.leftindex and d.rightindex are always in the range:
 *     0 <= index < BLOCKLEN
 *
 * And their exact relationship is:
 *     (d.leftindex + d.len - 1) % BLOCKLEN == d.rightindex
 *
 * Whenever d.leftblock == d.rightblock, then:
 *     d.leftindex + d.len - 1 == d.rightindex
 *
 * However, when d.leftblock != d.rightblock, the d.leftindex and
 * d.rightindex become indices into distinct blocks and either may
 * be larger than the other.
 *
 * Empty deques have:
 *     d.len == 0
 *     d.leftblock == d.rightblock
 *     d.leftindex == CENTER + 1
 *     d.rightindex == CENTER
 *
 * Checking for d.len == 0 is the intended way to see whether d is empty.
 */

// block is a block of a deque: struct BLOCK.
type block struct {
	leftlink  *block
	data      [BLOCKLEN]Value
	rightlink *block
}

// sizeofBlock is CPython's sizeof(block) on 64-bit platforms, which
// deque.__sizeof__() counts.
const sizeofBlock = 8 + BLOCKLEN*8 + 8

// dequeobject is a deque. orochi: obSize is the ob_size of C's
// PyObject_VAR_HEAD, which C reads with Py_SIZE and writes with
// Py_SET_SIZE; the free list (numfreeblocks, freeblocks) is left out (see
// the header).
type dequeobject struct {
	Object
	obSize      int
	leftblock   *block
	rightblock  *block
	leftindex   int  /* 0 <= leftindex < BLOCKLEN */
	rightindex  int  /* 0 <= rightindex < BLOCKLEN */
	state       uint /* incremented whenever the indices move */
	maxlen      int  /* maxlen is -1 for unbounded deques */
	weakreflist *weakrefList
	spare       *block // orochi: an empty block that newblock takes, or nil
}

// dequeobject_CAST returns the deque that op refers to.
func dequeobject_CAST(op Value) *dequeobject { return cast[dequeobject](op.O) }

// value returns the Value that refers to deque.
func (deque *dequeobject) value() Value { return valueOf(deque) }

/* For debug builds, add error checking to track the endpoints
 * in the chain of links.  The goal is to make sure that link
 * assignments only take place at endpoints so that links already
 * in use do not get overwritten.
 *
 * CHECK_END should happen before each assignment to a block's link field.
 * MARK_END should happen whenever a link field becomes a new endpoint.
 * This happens when new blocks are added or whenever an existing
 * block is freed leaving another existing block as the new endpoint.
 */

// orochi: MARK_END(link) is written as link = nil, and CHECK_END and
// CHECK_NOT_END disappear (see the header).

/* A simple freelisting scheme is used to minimize calls to the memory
   allocator.  It accommodates common use cases where new blocks are being
   added at about the same rate as old blocks are being freed.
*/

// newblock returns a new block for deque. orochi: the last one that pop or
// popleft emptied stands for the free list (see the header).
func newblock(deque *dequeobject) *block {
	if b := deque.spare; b != nil {
		deque.spare = nil
		return b
	}
	return new(block)
}

// firstBlock gives deque, which is empty, its first block. orochi: C makes it
// with the deque, from the free list. Many deques stay empty, such as the
// callbacks of a contextlib.AsyncExitStack, and a block is 1 KB, so leftblock
// and rightblock are nil until the first item comes. Everything else looks at
// the blocks of a deque with items only.
func (deque *dequeobject) firstBlock() {
	b := newblock(deque)
	deque.leftblock = b
	deque.rightblock = b
}

// freeblock releases the block b of deque. orochi: without the free list,
// the collector frees it (see the header).
func freeblock(deque *dequeobject, b *block) {}

// deque_new is deque.__new__: an empty deque.
func deque_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var deque *dequeobject

	/* create dequeobject structure */
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if op.IsNULL() {
		return NULL
	}
	deque = dequeobject_CAST(op)

	deque.obSize = 0 // Py_SET_SIZE(deque, 0)
	deque.leftblock = nil
	deque.rightblock = nil
	deque.leftindex = CENTER + 1
	deque.rightindex = CENTER
	deque.state = 0
	deque.maxlen = -1
	deque.weakreflist = nil

	return op
}

/*[clinic input]
@critical_section
_collections.deque.pop as deque_pop

    deque: dequeobject

Remove and return the rightmost element.
[clinic start generated code]*/

func deque_pop_impl(ts *ThreadState, deque *dequeobject) Value {
	var item Value
	var prevblock *block

	if deque.obSize == 0 {
		PyErr_SetString(ts, PyExc_IndexError, "pop from an empty deque")
		return NULL
	}
	item = deque.rightblock.data[deque.rightindex]
	deque.rightblock.data[deque.rightindex] = NULL // orochi: see the header
	deque.rightindex--
	deque.obSize-- // Py_SET_SIZE(deque, Py_SIZE(deque) - 1)
	deque.state++

	if deque.rightindex < 0 {
		if deque.obSize != 0 {
			prevblock = deque.rightblock.leftlink
			deque.spare = deque.rightblock // freeblock(deque, deque->rightblock)
			deque.spare.leftlink = nil
			prevblock.rightlink = nil // MARK_END(prevblock->rightlink)
			deque.rightblock = prevblock
			deque.rightindex = BLOCKLEN - 1
		} else {
			/* re-center instead of freeing a block */
			deque.leftindex = CENTER + 1
			deque.rightindex = CENTER
		}
	}
	return item
}

/*[clinic input]
@critical_section
_collections.deque.popleft as deque_popleft

     deque: dequeobject

Remove and return the leftmost element.
[clinic start generated code]*/

func deque_popleft_impl(ts *ThreadState, deque *dequeobject) Value {
	var item Value
	var prevblock *block

	if deque.obSize == 0 {
		PyErr_SetString(ts, PyExc_IndexError, "pop from an empty deque")
		return NULL
	}
	item = deque.leftblock.data[deque.leftindex]
	deque.leftblock.data[deque.leftindex] = NULL // orochi: see the header
	deque.leftindex++
	deque.obSize-- // Py_SET_SIZE(deque, Py_SIZE(deque) - 1)
	deque.state++

	if deque.leftindex == BLOCKLEN {
		if deque.obSize != 0 {
			prevblock = deque.leftblock.rightlink
			deque.spare = deque.leftblock // freeblock(deque, deque->leftblock)
			deque.spare.rightlink = nil
			prevblock.leftlink = nil // MARK_END(prevblock->leftlink)
			deque.leftblock = prevblock
			deque.leftindex = 0
		} else {
			/* re-center instead of freeing a block */
			deque.leftindex = CENTER + 1
			deque.rightindex = CENTER
		}
	}
	return item
}

/* The deque's size limit is d.maxlen.  The limit can be zero or positive.
 * If there is no limit, then d.maxlen == -1.
 *
 * After an item is added to a deque, we check to see if the size has
 * grown past the limit. If it has, we get the size back down to the limit
 * by popping an item off of the opposite end.  The methods that can
 * trigger this are append(), appendleft(), extend(), and extendleft().
 *
 * The macro to check whether a deque needs to be trimmed uses a single
 * unsigned test that returns true whenever 0 <= maxlen < Py_SIZE(deque).
 */

// NEEDS_TRIM reports whether deque has grown past maxlen.
func NEEDS_TRIM(deque *dequeobject, maxlen int) bool {
	return uint(maxlen) < uint(deque.obSize)
}

// roomRight gives deque a block at its right end where it has none, or a full
// one. orochi: the first half of C's deque_append_lock_held.
func (deque *dequeobject) roomRight() {
	if deque.rightblock == nil {
		deque.firstBlock()
	}
	if deque.rightindex == BLOCKLEN-1 {
		b := newblock(deque)
		b.leftlink = deque.rightblock
		deque.rightblock.rightlink = b
		deque.rightblock = b
		b.rightlink = nil // MARK_END(b->rightlink)
		deque.rightindex = -1
	}
}

// deque_append_lock_held appends item to deque, trimming it to maxlen.
func deque_append_lock_held(ts *ThreadState, deque *dequeobject, item Value, maxlen int) int {
	if deque.rightblock == nil || deque.rightindex == BLOCKLEN-1 {
		deque.roomRight()
	}
	deque.obSize++ // Py_SET_SIZE(deque, Py_SIZE(deque) + 1)
	deque.rightindex++
	deque.rightblock.data[deque.rightindex] = item
	if NEEDS_TRIM(deque, maxlen) {
		deque_popleft_impl(ts, deque)
	} else {
		deque.state++
	}
	return 0
}

/*[clinic input]
@critical_section
_collections.deque.append as deque_append

    deque: dequeobject
    item: object
    /

Add an element to the right side of the deque.
[clinic start generated code]*/

func deque_append_impl(ts *ThreadState, deque *dequeobject, item Value) Value {
	if deque_append_lock_held(ts, deque, item, deque.maxlen) < 0 {
		return NULL
	}
	return Py_None
}

// deque_appendleft_lock_held prepends item to deque, trimming it to maxlen.
func deque_appendleft_lock_held(ts *ThreadState, deque *dequeobject, item Value,
	maxlen int) int {
	if deque.leftblock == nil {
		deque.firstBlock()
	}
	if deque.leftindex == 0 {
		b := newblock(deque)
		b.rightlink = deque.leftblock
		deque.leftblock.leftlink = b
		deque.leftblock = b
		b.leftlink = nil // MARK_END(b->leftlink)
		deque.leftindex = BLOCKLEN
	}
	deque.obSize++ // Py_SET_SIZE(deque, Py_SIZE(deque) + 1)
	deque.leftindex--
	deque.leftblock.data[deque.leftindex] = item
	if NEEDS_TRIM(deque, maxlen) {
		deque_pop_impl(ts, deque)
	} else {
		deque.state++
	}
	return 0
}

/*[clinic input]
@critical_section
_collections.deque.appendleft as deque_appendleft

    deque: dequeobject
    item: object
    /

Add an element to the left side of the deque.
[clinic start generated code]*/

func deque_appendleft_impl(ts *ThreadState, deque *dequeobject, item Value) Value {
	if deque_appendleft_lock_held(ts, deque, item, deque.maxlen) < 0 {
		return NULL
	}
	return Py_None
}

// finalize_iterator ends a run of the iterator it: None, or NULL when it
// raised an exception other than StopIteration.
func finalize_iterator(ts *ThreadState, it Value) Value {
	if PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
			PyErr_Clear(ts)
		} else {
			return NULL
		}
	}
	return Py_None
}

/* Run an iterator to exhaustion.  Shortcut for
   the extend/extendleft methods when maxlen == 0. */

// consume_iterator runs the iterator it to exhaustion.
func consume_iterator(ts *ThreadState, it Value) Value {
	var item Value

	iternext := Py_TYPE(it).TpIternext
	for item = iternext(ts, it); !item.IsNULL(); item = iternext(ts, it) {
	}
	return finalize_iterator(ts, it)
}

/*[clinic input]
@critical_section
_collections.deque.extend as deque_extend

    deque: dequeobject
    iterable: object
    /

Extend the right side of the deque with elements from the iterable.
[clinic start generated code]*/

func deque_extend_impl(ts *ThreadState, deque *dequeobject, iterable Value) Value {
	var it, item Value
	var iternext iternextfunc
	maxlen := deque.maxlen

	/* Handle case where id(deque) == id(iterable) */
	if Is(deque.value(), iterable) {
		var result Value
		s := PySequence_List(ts, iterable)
		if s.IsNULL() {
			return NULL
		}
		result = deque_extend(ts, deque.value(), s)
		return result
	}

	// orochi: see collections_blocks.go.
	if deque.itemsRefused(ts, iterable) {
		return PyErr_NoMemory(ts)
	}
	if deque.appendAll(ts, iterable) {
		return Py_None
	}

	it = PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}

	if maxlen == 0 {
		return consume_iterator(ts, it)
	}

	/* Space saving heuristic.  Start filling from the left */
	if deque.obSize == 0 {
		deque.leftindex = 1
		deque.rightindex = 0
	}

	iternext = Py_TYPE(it).TpIternext
	for item = iternext(ts, it); !item.IsNULL(); item = iternext(ts, it) {
		if deque_append_lock_held(ts, deque, item, maxlen) == -1 {
			return NULL
		}
		if deque.rightindex == 0 && _PyMem_HandleBit(ts) != 0 { // once for each block
			return NULL
		}
	}
	return finalize_iterator(ts, it)
}

/*[clinic input]
@critical_section
_collections.deque.extendleft as deque_extendleft

    deque: dequeobject
    iterable: object
    /

Extend the left side of the deque with elements from the iterable.
[clinic start generated code]*/

func deque_extendleft_impl(ts *ThreadState, deque *dequeobject, iterable Value) Value {
	var it, item Value
	var iternext iternextfunc
	maxlen := deque.maxlen

	/* Handle case where id(deque) == id(iterable) */
	if Is(deque.value(), iterable) {
		var result Value
		s := PySequence_List(ts, iterable)
		if s.IsNULL() {
			return NULL
		}
		result = deque_extendleft_impl(ts, deque, s)
		return result
	}

	if deque.itemsRefused(ts, iterable) {
		return PyErr_NoMemory(ts)
	}

	it = PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}

	if maxlen == 0 {
		return consume_iterator(ts, it)
	}

	/* Space saving heuristic.  Start filling from the right */
	if deque.obSize == 0 {
		deque.leftindex = BLOCKLEN - 1
		deque.rightindex = BLOCKLEN - 2
	}

	iternext = Py_TYPE(it).TpIternext
	for item = iternext(ts, it); !item.IsNULL(); item = iternext(ts, it) {
		if deque_appendleft_lock_held(ts, deque, item, maxlen) == -1 {
			return NULL
		}
		if deque.leftindex == 0 && _PyMem_HandleBit(ts) != 0 { // once for each block
			return NULL
		}
	}
	return finalize_iterator(ts, it)
}

// deque_inplace_concat is deque += other.
func deque_inplace_concat(ts *ThreadState, self, other Value) Value {
	deque := dequeobject_CAST(self)
	var result Value

	// deque_extend is thread-safe
	result = deque_extend(ts, deque.value(), other)
	if result.IsNULL() {
		return result
	}
	return deque.value()
}

/*[clinic input]
@critical_section
_collections.deque.copy as deque_copy

    deque: dequeobject

Return a shallow copy of a deque.
[clinic start generated code]*/

func deque_copy_impl(ts *ThreadState, deque *dequeobject) Value {
	var result Value
	old_deque := deque
	state := collections_find_module_state_by_def(Py_TYPE(deque.value()))
	if Py_IS_TYPE(deque.value(), state.dequeType) {
		var new_deque *dequeobject

		op := deque_new(ts, state.dequeType, nil, nil)
		if op.IsNULL() {
			return NULL
		}
		new_deque = dequeobject_CAST(op)
		if new_deque.itemsRefused(ts, deque.value()) {
			return PyErr_NoMemory(ts)
		}
		new_deque.maxlen = old_deque.maxlen

		/* Copy elements directly by walking the block structure.
		 * This is safe because the caller holds the deque lock and
		 * the new deque is not yet visible to other threads.
		 */
		if old_deque.obSize > 0 {
			/* Space saving heuristic.  Start filling from the left */
			new_deque.leftindex = 1
			new_deque.rightindex = 0
			new_deque.appendDeque(old_deque) // orochi: block by block
		}
		return new_deque.value()
	}
	if old_deque.maxlen < 0 {
		result = PyObject_CallOneArg(ts, typeValue(Py_TYPE(deque.value())),
			deque.value())
	} else {
		// orochi: PyObject_CallFunction(type, "On", deque, maxlen).
		result = PyObject_CallFunctionObjArgs(ts, typeValue(Py_TYPE(deque.value())),
			deque.value(), MakeInt(int64(old_deque.maxlen)))
	}
	if !result.IsNULL() && !PyObject_TypeCheck(result, state.dequeType) {
		PyErr_Format(ts, PyExc_TypeError,
			"%.200s() must return a deque, not %.200s",
			Py_TYPE(deque.value()).TpName, Py_TYPE(result).TpName)
		return NULL
	}
	return result
}

/*[clinic input]
@critical_section
_collections.deque.__copy__ as deque___copy__ = _collections.deque.copy

Return a shallow copy of a deque.
[clinic start generated code]*/

func deque___copy___impl(ts *ThreadState, deque *dequeobject) Value {
	return deque_copy_impl(ts, deque)
}

// deque_concat_lock_held returns deque + other, a copy of deque extended
// with the deque other.
func deque_concat_lock_held(ts *ThreadState, deque *dequeobject, other Value) Value {
	var new_deque, result Value
	var rv int

	state := collections_find_module_state_by_def(Py_TYPE(deque.value()))
	rv = PyObject_IsInstance(ts, other, typeValue(state.dequeType))
	if rv <= 0 {
		if rv == 0 {
			PyErr_Format(ts, PyExc_TypeError,
				"can only concatenate deque (not \"%.200s\") to deque",
				Py_TYPE(other).TpName)
		}
		return NULL
	}

	new_deque = deque_copy_impl(ts, deque)
	if new_deque.IsNULL() {
		return NULL
	}

	// It's safe to not acquire the per-object lock for new_deque; it's
	// invisible to other threads.
	result = deque_extend_impl(ts, dequeobject_CAST(new_deque), other)
	if result.IsNULL() {
		return NULL
	}
	return new_deque
}

// deque_concat is deque + other.
func deque_concat(ts *ThreadState, self, other Value) Value {
	deque := dequeobject_CAST(self)
	var result Value
	result = deque_concat_lock_held(ts, deque, other)
	return result
}

// deque_clear empties the deque self (C's tp_clear of deque).
func deque_clear(ts *ThreadState, self Value) int {
	var prevblock *block
	var leftblock *block
	var leftindex int
	var n, m int
	var itemptr, limit int // orochi: indices into leftblock.data
	deque := dequeobject_CAST(self)

	if deque.obSize == 0 {
		return 0
	}

	/* During the process of clearing a deque, decrefs can cause the
	   deque to mutate.  To avoid fatal confusion, we have to make the
	   deque empty before clearing the blocks and never refer to
	   anything via deque->ref while clearing.  (This is the same
	   technique used for clearing lists, sets, and dicts.)

	   Making the deque empty requires allocating a new empty block.  In
	   the unlikely event that memory is full, we fall back to an
	   alternate method that doesn't require a new block.  Repeating
	   pops in a while-loop is slower, possibly re-entrant (and a clever
	   adversary could cause it to never terminate).
	*/

	// orochi: newblock cannot fail, so the alternate method is left out
	// (see the header), and the empty deque has no block (firstBlock).

	/* Remember the old size, leftblock, and leftindex */
	n = deque.obSize
	leftblock = deque.leftblock
	leftindex = deque.leftindex

	/* Set the deque to be empty using the newly allocated block */
	deque.obSize = 0 // Py_SET_SIZE(deque, 0)
	deque.leftblock = nil
	deque.rightblock = nil
	deque.leftindex = CENTER + 1
	deque.rightindex = CENTER
	deque.state++

	/* Now the old size, leftblock, and leftindex are disconnected from
	   the empty deque and we can use them to decref the pointers.
	*/
	if BLOCKLEN-leftindex > n {
		m = n
	} else {
		m = BLOCKLEN - leftindex
	}
	itemptr = leftindex
	limit = itemptr + m
	n -= m
	for {
		if itemptr == limit {
			if n == 0 {
				break
			}
			prevblock = leftblock
			leftblock = leftblock.rightlink
			if n > BLOCKLEN {
				m = BLOCKLEN
			} else {
				m = n
			}
			itemptr = 0
			limit = itemptr + m
			n -= m
			freeblock(deque, prevblock)
		}
		// item = *(itemptr++); Py_DECREF(item);
		// orochi: the slot is cleared (see the header).
		leftblock.data[itemptr] = NULL
		itemptr++
	}
	freeblock(deque, leftblock)
	return 0
}

/*[clinic input]
@critical_section
_collections.deque.clear as deque_clearmethod

    deque: dequeobject

Remove all elements from the deque.
[clinic start generated code]*/

func deque_clearmethod_impl(ts *ThreadState, deque *dequeobject) Value {
	deque_clear(ts, deque.value())
	return Py_None
}

// deque_inplace_repeat_lock_held repeats the items of deque n times in
// place.
func deque_inplace_repeat_lock_held(ts *ThreadState, deque *dequeobject, n int) Value {
	var i, m, size int
	var seq Value
	var rv Value

	size = deque.obSize
	if size == 0 || n == 1 {
		return deque.value()
	}

	if n <= 0 {
		deque_clear(ts, deque.value())
		return deque.value()
	}

	if size == 1 {
		/* common case, repeating a single element */
		item := deque.leftblock.data[deque.leftindex]

		if deque.maxlen >= 0 && n > deque.maxlen {
			n = deque.maxlen
		}

		deque.state++
		// orochi: the bounds of the Run are checked once in 1024 items, where
		// another thread can run, so each step leaves the deque in shape and
		// starts from what it finds.
		for i = 0; i < n-1; {
			if i&1023 == 1023 && _PyIter_CheckBounds(ts, 1024) != 0 {
				return NULL
			}
			if deque.rightblock == nil {
				deque.firstBlock()
			}
			if deque.rightindex == BLOCKLEN-1 {
				b := newblock(deque)
				b.leftlink = deque.rightblock
				deque.rightblock.rightlink = b
				deque.rightblock = b
				b.rightlink = nil // MARK_END(b->rightlink)
				deque.rightindex = -1
			}
			m = min(n-1-i, BLOCKLEN-1-deque.rightindex, 1024-(i+1)&1023)
			i += m
			deque.obSize += m  // Py_SET_SIZE(deque, Py_SIZE(deque) + i)
			for ; m > 0; m-- { // while (m--)
				deque.rightindex++
				deque.rightblock.data[deque.rightindex] = item
			}
		}
		return deque.value()
	}

	if uint(size) > uint(maxSsize)/uint(n) {
		return PyErr_NoMemory(ts)
	}

	seq = PySequence_List(ts, deque.value())
	if seq.IsNULL() {
		return seq
	}

	/* Reduce the number of repetitions when maxlen would be exceeded */
	if deque.maxlen >= 0 && n*size > deque.maxlen {
		n = (deque.maxlen + size - 1) / size
	}

	for i, m = 0, 0; i < n-1; i++ {
		// orochi: the bounds of the Run are checked once in 1024 items.
		if m += size; m >= 1024 {
			if _PyIter_CheckBounds(ts, int64(m)) != 0 {
				return NULL
			}
			m = 0
		}
		rv = deque_extend_impl(ts, deque, seq)
		if rv.IsNULL() {
			return NULL
		}
	}
	return deque.value()
}

// deque_inplace_repeat is deque *= n.
func deque_inplace_repeat(ts *ThreadState, self Value, n int) Value {
	deque := dequeobject_CAST(self)
	var result Value
	result = deque_inplace_repeat_lock_held(ts, deque, n)
	return result
}

// deque_repeat is deque * n.
func deque_repeat(ts *ThreadState, self Value, n int) Value {
	deque := dequeobject_CAST(self)
	var new_deque *dequeobject
	var rv Value

	op := deque_copy_impl(ts, deque)
	if op.IsNULL() {
		return NULL
	}
	new_deque = dequeobject_CAST(op)
	// It's safe to not acquire the per-object lock for new_deque; it's
	// invisible to other threads.
	rv = deque_inplace_repeat_lock_held(ts, new_deque, n)
	return rv
}

/* The rotate() method is part of the public API and is used internally
as a primitive for other methods.

Rotation by 1 or -1 is a common case, so any optimizations for high
volume rotations should take care not to penalize the common case.

Conceptually, a rotate by one is equivalent to a pop on one side and an
append on the other.  However, a pop/append pair is unnecessarily slow
because it requires an incref/decref pair for an object located randomly
in memory.  It is better to just move the object pointer from one block
to the next without changing the reference count.

When moving batches of pointers, it is tempting to use memcpy() but that
proved to be slower than a simple loop for a variety of reasons.
Memcpy() cannot know in advance that we're copying pointers instead of
bytes, that the source and destination are pointer aligned and
non-overlapping, that moving just one pointer is a common case, that we
never need to move more than BLOCKLEN pointers, and that at least one
pointer is always moved.

For high volume rotations, newblock() and freeblock() are never called
more than once.  Previously emptied blocks are immediately reused as a
destination block.  If a block is left-over at the end, it is freed.
*/

func _deque_rotate(ts *ThreadState, deque *dequeobject, n int) int {
	var b *block
	leftblock := deque.leftblock
	rightblock := deque.rightblock
	leftindex := deque.leftindex
	rightindex := deque.rightindex
	len := deque.obSize
	halflen := len >> 1
	rv := -1

	if len <= 1 {
		return 0
	}
	if n > halflen || n < -halflen {
		n %= len
		if n > halflen {
			n -= len
		} else if n < -halflen {
			n += len
		}
	}

	deque.state++
	for n > 0 {
		if leftindex == 0 {
			if b == nil {
				b = newblock(deque)
			}
			b.rightlink = leftblock
			leftblock.leftlink = b
			leftblock = b
			b.leftlink = nil // MARK_END(b->leftlink)
			leftindex = BLOCKLEN
			b = nil
		}
		{
			var src, dest int // orochi: indices into the blocks' data
			m := n

			if m > rightindex+1 {
				m = rightindex + 1
			}
			if m > leftindex {
				m = leftindex
			}
			rightindex -= m
			leftindex -= m
			src = rightindex + 1 // &rightblock->data[rightindex + 1]
			dest = leftindex     // &leftblock->data[leftindex]
			n -= m
			for { // do { *(dest++) = *(src++); } while (--m);
				leftblock.data[dest] = rightblock.data[src]
				rightblock.data[src] = NULL // orochi: see the header
				dest++
				src++
				m--
				if m == 0 {
					break
				}
			}
		}
		if rightindex < 0 {
			b = rightblock
			rightblock = rightblock.leftlink
			rightblock.rightlink = nil // MARK_END(rightblock->rightlink)
			rightindex = BLOCKLEN - 1
		}
	}
	for n < 0 {
		if rightindex == BLOCKLEN-1 {
			if b == nil {
				b = newblock(deque)
			}
			b.leftlink = rightblock
			rightblock.rightlink = b
			rightblock = b
			b.rightlink = nil // MARK_END(b->rightlink)
			rightindex = -1
			b = nil
		}
		{
			var src, dest int // orochi: indices into the blocks' data
			m := -n

			if m > BLOCKLEN-leftindex {
				m = BLOCKLEN - leftindex
			}
			if m > BLOCKLEN-1-rightindex {
				m = BLOCKLEN - 1 - rightindex
			}
			src = leftindex       // &leftblock->data[leftindex]
			dest = rightindex + 1 // &rightblock->data[rightindex + 1]
			leftindex += m
			rightindex += m
			n += m
			for { // do { *(dest++) = *(src++); } while (--m);
				rightblock.data[dest] = leftblock.data[src]
				leftblock.data[src] = NULL // orochi: see the header
				dest++
				src++
				m--
				if m == 0 {
					break
				}
			}
		}
		if leftindex == BLOCKLEN {
			b = leftblock
			leftblock = leftblock.rightlink
			leftblock.leftlink = nil // MARK_END(leftblock->leftlink)
			leftindex = 0
		}
	}
	rv = 0
	// done: (orochi: only newblock's failure jumped here)
	if b != nil {
		freeblock(deque, b)
	}
	deque.leftblock = leftblock
	deque.rightblock = rightblock
	deque.leftindex = leftindex
	deque.rightindex = rightindex

	return rv
}

/*[clinic input]
@critical_section
_collections.deque.rotate as deque_rotate

    deque: dequeobject
    n: Py_ssize_t = 1
    /

Rotate the deque n steps to the right.  If n is negative, rotates left.
[clinic start generated code]*/

func deque_rotate_impl(ts *ThreadState, deque *dequeobject, n int) Value {
	if _deque_rotate(ts, deque, n) == 0 {
		return Py_None
	}
	return NULL
}

/*[clinic input]
@critical_section
_collections.deque.reverse as deque_reverse

    deque: dequeobject

Reverse *IN PLACE*.
[clinic start generated code]*/

func deque_reverse_impl(ts *ThreadState, deque *dequeobject) Value {
	leftblock := deque.leftblock
	rightblock := deque.rightblock
	leftindex := deque.leftindex
	rightindex := deque.rightindex
	n := deque.obSize >> 1
	var tmp Value

	for n--; n >= 0; n-- {
		/* Validate that pointers haven't met in the middle */

		/* Swap */
		tmp = leftblock.data[leftindex]
		leftblock.data[leftindex] = rightblock.data[rightindex]
		rightblock.data[rightindex] = tmp

		/* Advance left block/index pair */
		leftindex++
		if leftindex == BLOCKLEN {
			leftblock = leftblock.rightlink
			leftindex = 0
		}

		/* Step backwards with the right block/index pair */
		rightindex--
		if rightindex < 0 {
			rightblock = rightblock.leftlink
			rightindex = BLOCKLEN - 1
		}
	}
	return Py_None
}

/*[clinic input]
@critical_section
_collections.deque.count as deque_count

    deque: dequeobject
    value as v: object
    /

Return number of occurrences of value.
[clinic start generated code]*/

func deque_count_impl(ts *ThreadState, deque *dequeobject, v Value) Value {
	b := deque.leftblock
	index := deque.leftindex
	n := deque.obSize
	count := 0
	start_state := deque.state
	var item Value
	var cmp int

	for n--; n >= 0; n-- {
		item = b.data[index]
		cmp = PyObject_RichCompareBool(ts, item, v, Py_EQ)
		if cmp < 0 {
			return NULL
		}
		count += cmp

		if start_state != deque.state {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"deque mutated during iteration")
			return NULL
		}

		/* Advance left block/index pair */
		index++
		if index == BLOCKLEN {
			b = b.rightlink
			index = 0
		}
	}
	return PyLong_FromSsize_t(count)
}

// deque_contains_lock_held reports whether v is in deque.
func deque_contains_lock_held(ts *ThreadState, deque *dequeobject, v Value) int {
	b := deque.leftblock
	index := deque.leftindex
	n := deque.obSize
	start_state := deque.state
	var item Value
	var cmp int

	for n--; n >= 0; n-- {
		item = b.data[index]
		cmp = PyObject_RichCompareBool(ts, item, v, Py_EQ)
		if cmp != 0 {
			return cmp
		}
		if start_state != deque.state {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"deque mutated during iteration")
			return -1
		}
		index++
		if index == BLOCKLEN {
			b = b.rightlink
			index = 0
		}
	}
	return 0
}

// deque_contains is v in deque.
func deque_contains(ts *ThreadState, self, v Value) int {
	deque := dequeobject_CAST(self)
	var result int
	result = deque_contains_lock_held(ts, deque, v)
	return result
}

// deque_len is len(deque).
func deque_len(ts *ThreadState, self Value) int {
	return dequeobject_CAST(self).obSize
}

/*[clinic input]
@critical_section
@text_signature "($self, value, [start, [stop]])"
_collections.deque.index as deque_index

    deque: dequeobject
    value as v: object
    start: object(converter='_PyEval_SliceIndexNotNone', type='Py_ssize_t', c_default='0') = NULL
    stop: object(converter='_PyEval_SliceIndexNotNone', type='Py_ssize_t', c_default='PY_SSIZE_T_MAX') = NULL
    /

Return first index of value.

Raises ValueError if the value is not present.
[clinic start generated code]*/

func deque_index_impl(ts *ThreadState, deque *dequeobject, v Value, start,
	stop int) Value {
	var i, n int
	var item Value
	b := deque.leftblock
	index := deque.leftindex
	start_state := deque.state
	var cmp int
	size := deque.obSize

	if start < 0 {
		start += size
		if start < 0 {
			start = 0
		}
	}
	if stop < 0 {
		stop += size
		if stop < 0 {
			stop = 0
		}
	}
	if stop > size {
		stop = size
	}
	if start > stop {
		start = stop
	}

	for i = 0; i < start-BLOCKLEN; i += BLOCKLEN {
		b = b.rightlink
	}
	for ; i < start; i++ {
		index++
		if index == BLOCKLEN {
			b = b.rightlink
			index = 0
		}
	}

	n = stop - i
	for n--; n >= 0; n-- {
		item = b.data[index]
		cmp = PyObject_RichCompareBool(ts, item, v, Py_EQ)
		if cmp > 0 {
			return PyLong_FromSsize_t(stop - n - 1)
		}
		if cmp < 0 {
			return NULL
		}
		if start_state != deque.state {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"deque mutated during iteration")
			return NULL
		}
		index++
		if index == BLOCKLEN {
			b = b.rightlink
			index = 0
		}
	}
	PyErr_SetString(ts, PyExc_ValueError, "deque.index(x): x not in deque")
	return NULL
}

/* insert(), remove(), and delitem() are implemented in terms of
   rotate() for simplicity and reasonable performance near the end
   points.  If for some reason these methods become popular, it is not
   hard to re-implement this using direct data movement (similar to
   the code used in list slice assignments) and achieve a performance
   boost (by moving each pointer only once instead of twice).
*/

/*[clinic input]
@critical_section
_collections.deque.insert as deque_insert

    deque: dequeobject
    index: Py_ssize_t
    value: object
    /

Insert value before index.
[clinic start generated code]*/

func deque_insert_impl(ts *ThreadState, deque *dequeobject, index int, value Value) Value {
	n := deque.obSize
	var rv Value

	if deque.maxlen == deque.obSize {
		PyErr_SetString(ts, PyExc_IndexError, "deque already at its maximum size")
		return NULL
	}
	if index >= n {
		return deque_append_impl(ts, deque, value)
	}
	if index <= -n || index == 0 {
		return deque_appendleft_impl(ts, deque, value)
	}
	if _deque_rotate(ts, deque, -index) != 0 {
		return NULL
	}
	if index < 0 {
		rv = deque_append_impl(ts, deque, value)
	} else {
		rv = deque_appendleft_impl(ts, deque, value)
	}
	if rv.IsNULL() {
		return NULL
	}
	if _deque_rotate(ts, deque, index) != 0 {
		return NULL
	}
	return Py_None
}

// valid_index (whether 0 <= i < limit, with a single comparison through
// a cast to size_t) is listobject.go's: the same function.

// deque_item_lock_held returns deque[i].
func deque_item_lock_held(ts *ThreadState, deque *dequeobject, i int) Value {
	var b *block
	var item Value
	var n int
	index := i

	if !valid_index(i, deque.obSize) {
		PyErr_SetString(ts, PyExc_IndexError, "deque index out of range")
		return NULL
	}

	if i == 0 {
		i = deque.leftindex
		b = deque.leftblock
	} else if i == deque.obSize-1 {
		i = deque.rightindex
		b = deque.rightblock
	} else {
		i += deque.leftindex
		n = int(uint(i) / BLOCKLEN)
		i = int(uint(i) % BLOCKLEN)
		if index < (deque.obSize >> 1) {
			b = deque.leftblock
			for n--; n >= 0; n-- {
				b = b.rightlink
			}
		} else {
			n = int(uint(deque.leftindex+deque.obSize-1)/BLOCKLEN - uint(n))
			b = deque.rightblock
			for n--; n >= 0; n-- {
				b = b.leftlink
			}
		}
	}
	item = b.data[i]
	return item
}

// deque_item is deque[i].
func deque_item(ts *ThreadState, self Value, i int) Value {
	deque := dequeobject_CAST(self)
	var result Value
	result = deque_item_lock_held(ts, deque, i)
	return result
}

// deque_del_item deletes deque[i], which exists.
func deque_del_item(ts *ThreadState, deque *dequeobject, i int) int {
	var rv int

	if _deque_rotate(ts, deque, -i) != 0 {
		return -1
	}
	deque_popleft_impl(ts, deque)
	rv = _deque_rotate(ts, deque, i)
	return rv
}

/*[clinic input]
@critical_section
_collections.deque.remove as deque_remove

    deque: dequeobject
    value: object
    /

Remove first occurrence of value.
[clinic start generated code]*/

func deque_remove_impl(ts *ThreadState, deque *dequeobject, value Value) Value {
	var item Value
	b := deque.leftblock
	var i int
	n := deque.obSize
	index := deque.leftindex
	start_state := deque.state
	var cmp, rv int

	for i = 0; i < n; i++ {
		item = b.data[index]
		cmp = PyObject_RichCompareBool(ts, item, value, Py_EQ)
		if cmp < 0 {
			return NULL
		}
		if start_state != deque.state {
			PyErr_SetString(ts, PyExc_IndexError,
				"deque mutated during iteration")
			return NULL
		}
		if cmp > 0 {
			break
		}
		index++
		if index == BLOCKLEN {
			b = b.rightlink
			index = 0
		}
	}
	if i == n {
		PyErr_SetString(ts, PyExc_ValueError, "deque.remove(x): x not in deque")
		return NULL
	}
	rv = deque_del_item(ts, deque, i)
	if rv == -1 {
		return NULL
	}
	return Py_None
}

// deque_ass_item_lock_held sets deque[i] to v, or deletes it when v is
// NULL.
func deque_ass_item_lock_held(ts *ThreadState, deque *dequeobject, i int, v Value) int {
	var b *block
	var n int
	len := deque.obSize
	halflen := (len + 1) >> 1
	index := i

	if !valid_index(i, len) {
		PyErr_SetString(ts, PyExc_IndexError, "deque index out of range")
		return -1
	}
	if v.IsNULL() {
		return deque_del_item(ts, deque, i)
	}

	i += deque.leftindex
	n = int(uint(i) / BLOCKLEN)
	i = int(uint(i) % BLOCKLEN)
	if index <= halflen {
		b = deque.leftblock
		for n--; n >= 0; n-- {
			b = b.rightlink
		}
	} else {
		n = int(uint(deque.leftindex+deque.obSize-1)/BLOCKLEN - uint(n))
		b = deque.rightblock
		for n--; n >= 0; n-- {
			b = b.leftlink
		}
	}
	b.data[i] = v // Py_SETREF(b->data[i], Py_NewRef(v))
	return 0
}

// deque_ass_item is deque[i] = v, or del deque[i] when v is NULL.
func deque_ass_item(ts *ThreadState, self Value, i int, v Value) int {
	deque := dequeobject_CAST(self)
	var result int
	result = deque_ass_item_lock_held(ts, deque, i, v)
	return result
}

/*[clinic input]
_collections.deque.__reduce__ as deque___reduce__

    deque: dequeobject

Return state information for pickling.
[clinic start generated code]*/

func deque___reduce___impl(ts *ThreadState, deque *dequeobject) Value {
	var state, it Value

	state = _PyObject_GetState(ts, deque.value())
	if state.IsNULL() {
		return NULL
	}

	it = PyObject_GetIter(ts, deque.value())
	if it.IsNULL() {
		return NULL
	}

	// It's safe to access deque->maxlen here without holding the per object
	// lock for deque; deque->maxlen is only assigned during construction.
	if deque.maxlen < 0 {
		// Py_BuildValue("O()NN", Py_TYPE(deque), state, it)
		return PyTuple_Pack(typeValue(Py_TYPE(deque.value())), emptyTuple.value(),
			state, it)
	} else {
		// Py_BuildValue("O(()n)NN", Py_TYPE(deque), deque->maxlen, state, it)
		return PyTuple_Pack(typeValue(Py_TYPE(deque.value())),
			PyTuple_Pack(emptyTuple.value(), PyLong_FromSsize_t(deque.maxlen)),
			state, it)
	}
}

// reduce_doc ("Return state information for pickling.") is
// setobject.go's: the same text.

// deque_repr is repr(deque).
func deque_repr(ts *ThreadState, deque Value) Value {
	var aslist, result Value
	var i int

	i = Py_ReprEnter(ts, deque)
	if i != 0 {
		if i < 0 {
			return NULL
		}
		return PyUnicode_FromString("[...]")
	}

	aslist = PySequence_List(ts, deque)
	if aslist.IsNULL() {
		Py_ReprLeave(ts, deque)
		return NULL
	}
	maxlen := dequeobject_CAST(deque).maxlen
	if maxlen >= 0 {
		result = PyUnicode_FromFormat(ts, "%s(%R, maxlen=%zd)",
			_PyType_Name(Py_TYPE(deque)), aslist,
			maxlen)
	} else {
		result = PyUnicode_FromFormat(ts, "%s(%R)",
			_PyType_Name(Py_TYPE(deque)), aslist)
	}
	Py_ReprLeave(ts, deque)
	return result
}

// deque_richcompare compares the deques v and w item by item.
func deque_richcompare(ts *ThreadState, v, w Value, op int) Value {
	if _Py_CheckVisit(ts) {
		return NULL
	}
	var it1, it2, x, y Value
	var vs, ws int
	var b int
	cmp := -1

	state := collections_find_module_state_by_def(Py_TYPE(v))
	if !PyObject_TypeCheck(v, state.dequeType) ||
		!PyObject_TypeCheck(w, state.dequeType) {
		return Py_NotImplemented
	}

	/* Shortcuts */
	vs = dequeobject_CAST(v).obSize
	ws = dequeobject_CAST(w).obSize
	if op == Py_EQ {
		if Is(v, w) {
			return Py_True
		}
		if vs != ws {
			return Py_False
		}
	}
	if op == Py_NE {
		if Is(v, w) {
			return Py_False
		}
		if vs != ws {
			return Py_True
		}
	}

	// orochi: without the iterators where no code of the items runs.
	if op == Py_EQ || op == Py_NE {
		if v, w := exactDeque(v), exactDeque(w); v != nil && w != nil {
			if same, known := sameItems(v, w); known {
				return PyBool_FromLong(same == (op == Py_EQ))
			}
		}
	}

	/* Search for the first index where items are different */
	it1 = PyObject_GetIter(ts, v)
	if it1.IsNULL() {
		goto done
	}
	it2 = PyObject_GetIter(ts, w)
	if it2.IsNULL() {
		goto done
	}
	for {
		x = PyIter_Next(ts, it1)
		if x.IsNULL() && PyErr_Occurred(ts) != nil {
			goto done
		}
		y = PyIter_Next(ts, it2)
		if x.IsNULL() || y.IsNULL() {
			break
		}
		b = PyObject_RichCompareBool(ts, x, y, Py_EQ)
		if b == 0 {
			cmp = PyObject_RichCompareBool(ts, x, y, op)
			goto done
		}
		if b < 0 {
			goto done
		}
	}
	/* We reached the end of one deque or both */
	if PyErr_Occurred(ts) != nil {
		goto done
	}
	switch op {
	case Py_LT:
		cmp = b2i(!y.IsNULL()) /* if w was longer */
	case Py_LE:
		cmp = b2i(x.IsNULL()) /* if v was not longer */
	case Py_EQ:
		cmp = b2i(Is(x, y)) /* if we reached the end of both */
	case Py_NE:
		cmp = b2i(!Is(x, y)) /* if one deque continues */
	case Py_GT:
		cmp = b2i(!x.IsNULL()) /* if v was longer */
	case Py_GE:
		cmp = b2i(y.IsNULL()) /* if w was not longer */
	}

done:
	if cmp == 1 {
		return Py_True
	}
	if cmp == 0 {
		return Py_False
	}
	return NULL
}

/*[clinic input]
@critical_section
@text_signature "([iterable[, maxlen]])"
_collections.deque.__init__ as deque_init

    deque: dequeobject
    iterable: object = NULL
    maxlen as maxlenobj: object = NULL

A list-like sequence optimized for data accesses near its endpoints.
[clinic start generated code]*/

func deque_init_impl(ts *ThreadState, deque *dequeobject, iterable, maxlenobj Value) int {
	maxlen := -1
	if !maxlenobj.IsNULL() && !Is(maxlenobj, Py_None) {
		maxlen = PyLong_AsSsize_t(ts, maxlenobj)
		if maxlen == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		if maxlen < 0 {
			PyErr_SetString(ts, PyExc_ValueError, "maxlen must be non-negative")
			return -1
		}
	}
	deque.maxlen = maxlen
	if deque.obSize > 0 {
		deque_clear(ts, deque.value())
	}
	if !iterable.IsNULL() {
		rv := deque_extend_impl(ts, deque, iterable)
		if rv.IsNULL() {
			return -1
		}
	}
	return 0
}

/*[clinic input]
@critical_section
_collections.deque.__sizeof__ as deque___sizeof__

    deque: dequeobject

Return the size of the deque in memory, in bytes.
[clinic start generated code]*/

func deque___sizeof___impl(ts *ThreadState, deque *dequeobject) Value {
	res := uint(Py_TYPE(deque.value()).TpBasicsize) // _PyObject_SIZE(Py_TYPE(deque))
	var blocks uint
	blocks = uint(deque.leftindex+deque.obSize+BLOCKLEN-1) / BLOCKLEN
	res += blocks * sizeofBlock
	return PyLong_FromSize_t(res)
}

// deque_get_maxlen is the getter of deque.maxlen.
func deque_get_maxlen(ts *ThreadState, self Value, closure any) Value {
	deque := dequeobject_CAST(self)
	if deque.maxlen < 0 {
		return Py_None
	}
	return PyLong_FromSsize_t(deque.maxlen)
}

/*[clinic input]
_collections.deque.__reversed__ as deque___reversed__

    deque: dequeobject

Return a reverse iterator over the deque.
[clinic start generated code]*/

func deque___reversed___impl(ts *ThreadState, deque *dequeobject) Value {
	return deque_reviter(ts, deque)
}

/* deque object ********************************************************/

// deque_getset are the computed attributes of deques.
var deque_getset = []PyGetSetDef{
	{Name: "maxlen", Get: deque_get_maxlen,
		Doc: "maximum size of a deque or None if unbounded"},
}

// deque_methods are the methods of deques.
var deque_methods = []PyMethodDef{
	DEQUE_APPEND_METHODDEF,
	DEQUE_APPENDLEFT_METHODDEF,
	DEQUE_CLEARMETHOD_METHODDEF,
	DEQUE___COPY___METHODDEF,
	DEQUE_COPY_METHODDEF,
	DEQUE_COUNT_METHODDEF,
	DEQUE_EXTEND_METHODDEF,
	DEQUE_EXTENDLEFT_METHODDEF,
	DEQUE_INDEX_METHODDEF,
	DEQUE_INSERT_METHODDEF,
	DEQUE_POP_METHODDEF,
	DEQUE_POPLEFT_METHODDEF,
	DEQUE___REDUCE___METHODDEF,
	DEQUE_REMOVE_METHODDEF,
	DEQUE___REVERSED___METHODDEF,
	DEQUE_REVERSE_METHODDEF,
	DEQUE_ROTATE_METHODDEF,
	DEQUE___SIZEOF___METHODDEF,
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias),
		MlFlags: METH_O | METH_CLASS, MlDoc: "deques are generic over the type of their contents"},
}

// orochi: deque_members holds only __weaklistoffset__, which becomes
// deque_type's TpWeaklistoffset and the weak reference list of its layout.

// deque_type is collections.deque (CPython's deque_spec and deque_slots;
// orochi: a static type, see the header).
var deque_type TypeObject

/*********************** Deque Iterator **************************/

// dequeiterobject is an iterator over a deque, forward or reverse.
type dequeiterobject struct {
	Object
	b       *block
	index   int
	deque   *dequeobject
	state   uint /* state when the iterator is created */
	counter int  /* number of items remaining for iteration */
}

// dequeiterobject_CAST returns the deque iterator that op refers to.
func dequeiterobject_CAST(op Value) *dequeiterobject { return cast[dequeiterobject](op.O) }

// exactDeque returns the deque v, or nil when v is something else or of a
// subclass of deque.
func exactDeque(v Value) *dequeobject {
	// Of the types that iterate as deque does, deque is the one made from
	// object.
	if tp := Py_TYPE(v); tp.TpBase == &PyBaseObject_Type && isFunc(tp.TpIter, deque_iter) {
		return dequeobject_CAST(v)
	}
	return nil
}

// deque_iter is iter(deque).
func deque_iter(ts *ThreadState, self Value) Value {
	var it *dequeiterobject
	deque := dequeobject_CAST(self)

	state := collections_find_module_state_by_def(Py_TYPE(self))
	it = &dequeiterobject{Object: Object{ObType: state.dequeiterType}} // PyObject_GC_New
	it.b = deque.leftblock
	it.index = deque.leftindex
	it.deque = deque
	it.state = deque.state
	it.counter = deque.obSize
	return valueOf(it)
}

// dequeiter_next_lock_held returns the next item of the iterator it over
// deque.
func dequeiter_next_lock_held(ts *ThreadState, it *dequeiterobject, deque *dequeobject) Value {
	var item Value

	if it.deque.state != it.state {
		it.counter = 0
		PyErr_SetString(ts, PyExc_RuntimeError,
			"deque mutated during iteration")
		return NULL
	}
	if it.counter == 0 {
		return NULL
	}

	item = it.b.data[it.index]
	it.index++
	it.counter--
	if it.index == BLOCKLEN && it.counter > 0 {
		it.b = it.b.rightlink
		it.index = 0
	}
	return item
}

// dequeiter_next is next(it) of a forward iterator.
func dequeiter_next(ts *ThreadState, op Value) Value {
	var result Value
	it := dequeiterobject_CAST(op)
	// It's safe to access it->deque without holding the per-object lock for it
	// here; it->deque is only assigned during construction of it.
	deque := it.deque
	result = dequeiter_next_lock_held(ts, it, deque)

	return result
}

// dequeiter_new is _deque_iterator(deque, index=0): an iterator over deque
// that has consumed index items.
func dequeiter_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var i int
	index := 0
	var deque Value
	var it *dequeiterobject
	state := collections_get_module_state_by_cls(type_)
	if !PyArg_ParseTuple(ts, args, "O!|n", state.dequeType, &deque, &index) {
		return NULL
	}

	op := deque_iter(ts, deque)
	if op.IsNULL() {
		return NULL
	}
	it = dequeiterobject_CAST(op)
	/* consume items from the queue */
	for i = 0; i < index; i++ {
		item := dequeiter_next(ts, op)
		if item.IsNULL() {
			/*
			 * It's safe to read directly from it without acquiring the
			 * per-object lock; the iterator isn't visible to any other threads
			 * yet.
			 */
			if it.counter != 0 {
				return NULL
			} else {
				break
			}
		}
	}
	return op
}

// dequeiter_len is the iterator's __length_hint__().
func dequeiter_len(ts *ThreadState, op Value) Value {
	it := dequeiterobject_CAST(op)
	len := it.counter
	return PyLong_FromSsize_t(len)
}

// length_hint_doc ("Private method returning an estimate of
// len(list(it)).") is setobject.go's: the same text.

// dequeiter_reduce is the iterator's __reduce__().
func dequeiter_reduce(ts *ThreadState, op Value) Value {
	it := dequeiterobject_CAST(op)
	ty := Py_TYPE(op)
	// It's safe to access it->deque without holding the per-object lock for it
	// here; it->deque is only assigned during construction of it.
	deque := it.deque
	var size, counter int
	size = deque.obSize
	counter = it.counter
	// Py_BuildValue("O(On)", ty, deque, size - counter)
	return PyTuple_Pack(typeValue(ty),
		PyTuple_Pack(deque.value(), PyLong_FromSsize_t(size-counter)))
}

// dequeiter_methods are the methods of the deque iterators.
var dequeiter_methods = []PyMethodDef{
	{MlName: "__length_hint__", MlMeth: methNoargs(dequeiter_len), MlFlags: METH_NOARGS,
		MlDoc: length_hint_doc},
	{MlName: "__reduce__", MlMeth: methNoargs(dequeiter_reduce), MlFlags: METH_NOARGS,
		MlDoc: reduce_doc},
}

// dequeiter_type is collections._deque_iterator (CPython's dequeiter_spec;
// orochi: a static type, see the header).
var dequeiter_type TypeObject

/*********************** Deque Reverse Iterator **************************/

// deque_reviter is reversed(deque).
func deque_reviter(ts *ThreadState, deque *dequeobject) Value {
	var it *dequeiterobject
	state := collections_find_module_state_by_def(Py_TYPE(deque.value()))

	it = &dequeiterobject{Object: Object{ObType: state.dequereviterType}} // PyObject_GC_New
	it.b = deque.rightblock
	it.index = deque.rightindex
	it.deque = deque
	it.state = deque.state
	it.counter = deque.obSize
	return valueOf(it)
}

// dequereviter_next_lock_held returns the next item of the reverse
// iterator it over deque.
func dequereviter_next_lock_held(ts *ThreadState, it *dequeiterobject, deque *dequeobject) Value {
	var item Value
	if it.counter == 0 {
		return NULL
	}

	if it.deque.state != it.state {
		it.counter = 0
		PyErr_SetString(ts, PyExc_RuntimeError,
			"deque mutated during iteration")
		return NULL
	}

	item = it.b.data[it.index]
	it.index--
	it.counter--
	if it.index < 0 && it.counter > 0 {
		it.b = it.b.leftlink
		it.index = BLOCKLEN - 1
	}
	return item
}

// dequereviter_next is next(it) of a reverse iterator.
func dequereviter_next(ts *ThreadState, self Value) Value {
	var item Value
	it := dequeiterobject_CAST(self)
	// It's safe to access it->deque without holding the per-object lock for it
	// here; it->deque is only assigned during construction of it.
	deque := it.deque
	item = dequereviter_next_lock_held(ts, it, deque)
	return item
}

// dequereviter_new is _deque_reverse_iterator(deque, index=0): a reverse
// iterator over deque that has consumed index items.
func dequereviter_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var i int
	index := 0
	var deque Value
	var it *dequeiterobject
	state := collections_get_module_state_by_cls(type_)
	if !PyArg_ParseTuple(ts, args, "O!|n", state.dequeType, &deque, &index) {
		return NULL
	}

	op := deque_reviter(ts, dequeobject_CAST(deque))
	if op.IsNULL() {
		return NULL
	}
	it = dequeiterobject_CAST(op)
	/* consume items from the queue */
	for i = 0; i < index; i++ {
		item := dequereviter_next(ts, op)
		if item.IsNULL() {
			/*
			 * It's safe to read directly from it without acquiring the
			 * per-object lock; the iterator isn't visible to any other threads
			 * yet.
			 */
			if it.counter != 0 {
				return NULL
			} else {
				break
			}
		}
	}
	return op
}

// dequereviter_type is collections._deque_reverse_iterator (CPython's
// dequereviter_spec; orochi: a static type, see the header).
var dequereviter_type TypeObject

/* defaultdict type *********************************************************/

// defdictobject is a defaultdict: a dict with a default factory.
type defdictobject struct {
	dict           DictObject
	defaultFactory Value
}

// defdictobject_CAST returns the defaultdict that op refers to.
func defdictobject_CAST(op Value) *defdictobject { return cast[defdictobject](op.O) }

const defdict_missing_doc = "__missing__(key) # Called by __getitem__ for missing key; pseudo-code:\n" +
	"  if self.default_factory is None: raise KeyError((key,))\n" +
	"  self[key] = value = self.default_factory()\n" +
	"  return value\n"

// defdict_missing is defaultdict.__missing__(key).
func defdict_missing(ts *ThreadState, op, key Value) Value {
	dd := defdictobject_CAST(op)
	factory := dd.defaultFactory
	var value Value
	if factory.IsNULL() || Is(factory, Py_None) {
		/* XXX Call dict.__missing__(key) */
		var tup Value
		tup = PyTuple_Pack(key)
		PyErr_SetObject(ts, PyExc_KeyError, tup)
		return NULL
	}
	value = _PyObject_CallNoArgs(ts, factory)
	if value.IsNULL() {
		return value
	}
	result := NULL
	PyDict_SetDefaultRef(ts, op, key, value, &result)
	// 'result' is NULL, or a strong reference to 'value' or 'op[key]'
	return result
}

// new_defdict calls the class of the defaultdict op with its default
// factory and arg.
func new_defdict(ts *ThreadState, op, arg Value) Value {
	dd := defdictobject_CAST(op)
	factory := dd.defaultFactory
	if factory.IsNULL() {
		factory = Py_None
	}
	return PyObject_CallFunctionObjArgs(ts, typeValue(Py_TYPE(op)),
		factory, arg)
}

const defdict_copy_doc = "D.copy() -> a shallow copy of D."

// defdict_copy is defaultdict.copy() and defaultdict.__copy__().
func defdict_copy(ts *ThreadState, op Value) Value {
	/* This calls the object's class.  That only works for subclasses
	   whose class constructor has the same signature.  Subclasses that
	   define a different constructor signature must override copy().
	*/
	return new_defdict(ts, op, op)
}

// defdict_reduce is defaultdict.__reduce__().
func defdict_reduce(ts *ThreadState, op Value) Value {
	/* __reduce__ must return a 5-tuple as follows:

	   - factory function
	   - tuple of args for the factory function
	   - additional state (here None)
	   - sequence iterator (here None)
	   - dictionary iterator (yielding successive (key, value) pairs

	   This API is used by pickle.py and copy.py.

	   For this to be useful with pickle.py, the default_factory
	   must be picklable; e.g., None, a built-in, or a global
	   function in a module or package.

	   Both shallow and deep copying are supported, but for deep
	   copying, the default_factory must be deep-copyable; e.g. None,
	   or a built-in (functions are not copyable at this time).

	   This only works for subclasses as long as their constructor
	   signature is compatible; the first argument must be the
	   optional default_factory, defaulting to None.
	*/
	var args Value
	var items Value
	var iter Value
	var result Value
	dd := defdictobject_CAST(op)

	if dd.defaultFactory.IsNULL() || Is(dd.defaultFactory, Py_None) {
		args = PyTuple_New(0).value()
	} else {
		args = PyTuple_Pack(dd.defaultFactory)
	}
	items = PyObject_CallMethodNoArgs(ts, op, _Py_ID.items.value())
	if items.IsNULL() {
		return NULL
	}
	iter = PyObject_GetIter(ts, items)
	if iter.IsNULL() {
		return NULL
	}
	result = PyTuple_Pack(typeValue(Py_TYPE(op)), args,
		Py_None, Py_None, iter)
	return result
}

const defdict_class_getitem_doc = "defaultdicts are generic over two types, signifying (respectively) the types " +
	"of the dictionary's keys and values"

// defdict_methods are the methods of defaultdict.
var defdict_methods = []PyMethodDef{
	{MlName: "__missing__", MlMeth: methO(defdict_missing), MlFlags: METH_O,
		MlDoc: defdict_missing_doc},
	{MlName: "copy", MlMeth: methNoargs(defdict_copy), MlFlags: METH_NOARGS,
		MlDoc: defdict_copy_doc},
	{MlName: "__copy__", MlMeth: methNoargs(defdict_copy), MlFlags: METH_NOARGS,
		MlDoc: defdict_copy_doc},
	{MlName: "__reduce__", MlMeth: methNoargs(defdict_reduce), MlFlags: METH_NOARGS,
		MlDoc: reduce_doc},
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
		MlDoc: defdict_class_getitem_doc},
}

// defdict_members are the members of defaultdict.
var defdict_members = []PyMemberDef{
	objectMember("default_factory", func(dd *defdictobject) *Value { return &dd.defaultFactory },
		"Factory for default value called by __missing__()."),
}

// defdict_repr is repr(defaultdict).
func defdict_repr(ts *ThreadState, op Value) Value {
	dd := defdictobject_CAST(op)
	var baserepr Value
	var defrepr Value
	var result Value
	baserepr = PyDict_Type.TpRepr(ts, op)
	if baserepr.IsNULL() {
		return NULL
	}
	if dd.defaultFactory.IsNULL() {
		defrepr = PyUnicode_FromString("None")
	} else {
		status := Py_ReprEnter(ts, dd.defaultFactory)
		if status != 0 {
			if status < 0 {
				return NULL
			}
			defrepr = PyUnicode_FromString("...")
		} else {
			defrepr = PyObject_Repr(ts, dd.defaultFactory)
			Py_ReprLeave(ts, dd.defaultFactory)
		}
	}
	if defrepr.IsNULL() {
		return NULL
	}
	result = PyUnicode_FromFormat(ts, "%s(%U, %U)",
		_PyType_Name(Py_TYPE(op)),
		defrepr, baserepr)
	return result
}

// defdict_or is defaultdict | other and other | defaultdict.
func defdict_or(ts *ThreadState, left, right Value) Value {
	var self, other Value

	// orochi: PyType_GetBaseByToken(Py_TYPE(left), &defdict_spec, NULL)
	// (see the header).
	ret := b2i(PyType_IsSubtype(Py_TYPE(left), &defdict_type))
	if ret < 0 {
		return NULL
	}
	if ret != 0 {
		self = left
		other = right
	} else {
		self = right
		other = left
	}
	if !PyAnyDict_Check(other) {
		return Py_NotImplemented
	}
	// Like copy(), this calls the object's class.
	// Override __or__/__ror__ for subclasses with different constructors.
	new := new_defdict(ts, self, left)
	if new.IsNULL() {
		return NULL
	}
	if PyDict_Update(ts, new, right) != 0 {
		return NULL
	}
	return new
}

// defdict_init is defaultdict.__init__(default_factory=None, /, ...): the
// other arguments go to dict.__init__.
func defdict_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	dd := defdictobject_CAST(self)
	newdefault := NULL
	var newargs Value
	var result int
	if args == nil || !PyTuple_Check(args.value()) {
		newargs = PyTuple_New(0).value()
	} else {
		n := len(args.ObItem) // PyTuple_GET_SIZE(args)
		if n > 0 {
			newdefault = args.ObItem[0]
			if !PyCallable_Check(newdefault) && !Is(newdefault, Py_None) {
				PyErr_SetString(ts, PyExc_TypeError,
					"first argument must be callable or None")
				return -1
			}
		}
		newargs = PySequence_GetSlice(ts, args.value(), 1, n)
	}
	if newargs.IsNULL() {
		return -1
	}
	dd.defaultFactory = newdefault
	result = PyDict_Type.TpInit(ts, self, asTuple(newargs), kwds)
	return result
}

const defdict_doc = "defaultdict(default_factory=None, /, [...]) --> dict with default factory\n" +
	"\n" +
	"The default factory is called without arguments to produce\n" +
	"a new value when a key is not present, in __getitem__ only.\n" +
	"A defaultdict compares equal to a dict with the same items.\n" +
	"All remaining arguments are treated the same as if they were\n" +
	"passed to the dict constructor, including keyword arguments.\n"

// defdict_type is collections.defaultdict (CPython's defdict_spec and
// defdict_slots; orochi: a static type, see the header).
var defdict_type TypeObject

/* helper function for Counter  *********************************************/

/*[clinic input]
_collections._count_elements

    mapping: object
    iterable: object
    /

Count elements in the iterable, updating the mapping
[clinic start generated code]*/

func _collections__count_elements_impl(ts *ThreadState, module, mapping,
	iterable Value) Value {
	var it, oldval Value
	newval := NULL
	key := NULL
	bound_get := NULL
	var mapping_get Value
	var dict_get Value
	var mapping_setitem Value
	var dict_setitem Value
	one := _PyLong_GetOne() // borrowed reference

	it = PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}

	/* Only take the fast path when get() and __setitem__()
	 * have not been overridden.
	 */
	mapping_get = _PyType_Lookup(ts, Py_TYPE(mapping), _Py_ID.get)
	dict_get = _PyType_Lookup(ts, &PyDict_Type, _Py_ID.get)
	mapping_setitem = _PyType_Lookup(ts, Py_TYPE(mapping), _Py_ID.__setitem__)
	dict_setitem = _PyType_Lookup(ts, &PyDict_Type, _Py_ID.__setitem__)

	if !mapping_get.IsNULL() && Is(mapping_get, dict_get) &&
		!mapping_setitem.IsNULL() && Is(mapping_setitem, dict_setitem) &&
		PyDict_Check(mapping) {
		for {
			/* Fast path advantages:
			   1. Eliminate double hashing
			      (by re-using the same hash for both the get and set)
			   2. Avoid argument overhead of PyObject_CallFunctionObjArgs
			      (argument tuple creation and parsing)
			   3. Avoid indirection through a bound method object
			      (creates another argument tuple)
			   4. Avoid initial increment from zero
			      (reuse an existing one-object instead)
			*/
			var hash Py_hash_t

			key = PyIter_Next(ts, it)
			if key.IsNULL() {
				break
			}

			hash = setHashFast(ts, key) // _PyObject_HashFast(key)
			if hash == -1 {
				goto done
			}

			oldval = _PyDict_GetItem_KnownHash(ts, mapping, key, hash)
			if oldval.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					goto done
				}
				if _PyDict_SetItem_KnownHash(ts, mapping, key, one, hash) < 0 {
					goto done
				}
			} else {
				/* oldval is a borrowed reference.  Keep it alive across
				   PyNumber_Add(), which can execute arbitrary user code and
				   mutate (or even clear) the underlying dict. */
				newval = PyNumber_Add(ts, oldval, one)
				if newval.IsNULL() {
					goto done
				}
				if _PyDict_SetItem_KnownHash(ts, mapping, key, newval, hash) < 0 {
					goto done
				}
				newval = NULL // Py_CLEAR(newval)
			}
		}
	} else {
		bound_get = PyObject_GetAttr(ts, mapping, _Py_ID.get.value())
		if bound_get.IsNULL() {
			goto done
		}

		zero := _PyLong_GetZero() // borrowed reference
		for {
			key = PyIter_Next(ts, it)
			if key.IsNULL() {
				break
			}
			oldval = PyObject_CallFunctionObjArgs(ts, bound_get, key, zero)
			if oldval.IsNULL() {
				break
			}
			if Is(oldval, zero) {
				newval = one
			} else {
				newval = PyNumber_Add(ts, oldval, one)
			}
			if newval.IsNULL() {
				break
			}
			if PyObject_SetItem(ts, mapping, key, newval) < 0 {
				break
			}
			newval = NULL // Py_CLEAR(newval)
		}
	}

done:
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_None
}

/* Helper function for namedtuple() ************************************/

// _tuplegetterobject is the descriptor of a field of a namedtuple: it
// gets item index of a tuple.
type _tuplegetterobject struct {
	Object
	index int
	doc   Value
}

// tuplegetterobject_CAST returns the _tuplegetter that op refers to.
func tuplegetterobject_CAST(op Value) *_tuplegetterobject {
	return cast[_tuplegetterobject](op.O)
}

/*[clinic input]
@classmethod
_tuplegetter.__new__ as tuplegetter_new

    index: Py_ssize_t
    doc: object
    /
[clinic start generated code]*/

func tuplegetter_new_impl(ts *ThreadState, type_ *TypeObject, index int, doc Value) Value {
	var self *_tuplegetterobject
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if op.IsNULL() {
		return NULL
	}
	self = tuplegetterobject_CAST(op)
	self.index = index
	self.doc = doc
	return op
}

// tuplegetter_descr_get is the _tuplegetter's __get__: obj[index] of the
// tuple obj.
func tuplegetter_descr_get(ts *ThreadState, self, obj, type_ Value) Value {
	index := tuplegetterobject_CAST(self).index
	var result Value

	if obj.IsNULL() {
		return self
	}
	if !PyTuple_Check(obj) {
		if Is(obj, Py_None) {
			return self
		}
		PyErr_Format(ts, PyExc_TypeError,
			"descriptor for index '%zd' for tuple subclasses "+
				"doesn't apply to '%s' object",
			index,
			Py_TYPE(obj).TpName)
		return NULL
	}

	if !valid_index(index, len(asTuple(obj).ObItem)) {
		PyErr_SetString(ts, PyExc_IndexError, "tuple index out of range")
		return NULL
	}

	result = asTuple(obj).ObItem[index] // PyTuple_GET_ITEM(obj, index)
	return result
}

// tuplegetter_descr_set is the _tuplegetter's __set__ and __delete__,
// which fail.
func tuplegetter_descr_set(ts *ThreadState, self, obj, value Value) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "can't delete attribute")
	} else {
		PyErr_SetString(ts, PyExc_AttributeError, "can't set attribute")
	}
	return -1
}

// tuplegetter_reduce is the _tuplegetter's __reduce__().
func tuplegetter_reduce(ts *ThreadState, op Value) Value {
	self := tuplegetterobject_CAST(op)
	// Py_BuildValue("(O(nO))", Py_TYPE(self), self->index, self->doc).
	// orochi: Py_BuildValue fails on the NULL that del of __doc__ leaves.
	if self.doc.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_SystemError,
				"NULL object passed to Py_BuildValue")
		}
		return NULL
	}
	return PyTuple_Pack(typeValue(Py_TYPE(op)),
		PyTuple_Pack(PyLong_FromSsize_t(self.index), self.doc))
}

// tuplegetter_repr is repr(_tuplegetter).
func tuplegetter_repr(ts *ThreadState, op Value) Value {
	self := tuplegetterobject_CAST(op)
	return PyUnicode_FromFormat(ts, "%s(%zd, %R)",
		_PyType_Name(Py_TYPE(op)),
		self.index, self.doc)
}

// tuplegetter_members are the members of _tuplegetter.
var tuplegetter_members = []PyMemberDef{
	objectMember("__doc__", func(self *_tuplegetterobject) *Value { return &self.doc }, ""),
}

// tuplegetter_methods are the methods of _tuplegetter.
var tuplegetter_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(tuplegetter_reduce), MlFlags: METH_NOARGS},
}

// tuplegetter_type is collections._tuplegetter (CPython's
// tuplegetter_spec and tuplegetter_slots; orochi: a static type, see the
// header).
var tuplegetter_type TypeObject

/* module level code ********************************************************/

// orochi: collections_traverse, collections_clear and collections_free
// disappear (see the header).

const collections_doc = "High performance data structures.\n" +
	"- deque:        ordered collection accessible from endpoints only\n" +
	"- defaultdict:  dict subclass with a default value factory\n"

// collections_methods are the functions of the _collections module.
var collections_methods = []PyMethodDef{
	_COLLECTIONS__COUNT_ELEMENTS_METHODDEF,
}

// collections_exec fills in the module. orochi: C's ADD_TYPE(MOD, SPEC,
// TYPE, BASE) makes the heap type TYPE from SPEC and BASE and adds it to
// the module; here the type is static (see the header), made in init with
// its base, and PyModule_AddType readies it and adds it.
func collections_exec(ts *ThreadState, module Value) int {
	// orochi: the state that C allocates with the module (m_size).
	PyModule_SetState(module, &collections_state{})
	state := collections_get_module_state(module)
	state.dequeType = &deque_type
	if PyModule_AddType(ts, module, state.dequeType) < 0 {
		return -1
	}
	state.defdictType = &defdict_type
	if PyModule_AddType(ts, module, state.defdictType) < 0 {
		return -1
	}
	state.dequeiterType = &dequeiter_type
	if PyModule_AddType(ts, module, state.dequeiterType) < 0 {
		return -1
	}
	state.dequereviterType = &dequereviter_type
	if PyModule_AddType(ts, module, state.dequereviterType) < 0 {
		return -1
	}
	state.tuplegetterType = &tuplegetter_type
	if PyModule_AddType(ts, module, state.tuplegetterType) < 0 {
		return -1
	}

	if PyModule_AddType(ts, module, &PyODict_Type) < 0 {
		return -1
	}

	return 0
}

// _collectionsmodule is the definition of the _collections module.
var _collectionsmodule = PyModuleDef{
	MName:    "_collections",
	MDoc:     collections_doc,
	MMethods: collections_methods,
	MExec:    collections_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__collections makes the _collections module.
func PyInit__collections(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_collectionsmodule)
}

/* --- Modules/clinic/_collectionsmodule.c.h ------------------------------ */

const deque_pop__doc__ = "pop($self, /)\n" +
	"--\n" +
	"\n" +
	"Remove and return the rightmost element."

// deque_pop is deque.pop().
func deque_pop(ts *ThreadState, deque Value) Value {
	return_value := NULL

	return_value = deque_pop_impl(ts, dequeobject_CAST(deque))

	return return_value
}

const deque_popleft__doc__ = "popleft($self, /)\n" +
	"--\n" +
	"\n" +
	"Remove and return the leftmost element."

// deque_popleft is deque.popleft().
func deque_popleft(ts *ThreadState, deque Value) Value {
	return_value := NULL

	return_value = deque_popleft_impl(ts, dequeobject_CAST(deque))

	return return_value
}

const deque_append__doc__ = "append($self, item, /)\n" +
	"--\n" +
	"\n" +
	"Add an element to the right side of the deque."

// deque_append is deque.append(item).
func deque_append(ts *ThreadState, deque, item Value) Value {
	return_value := NULL

	return_value = deque_append_impl(ts, dequeobject_CAST(deque), item)

	return return_value
}

const deque_appendleft__doc__ = "appendleft($self, item, /)\n" +
	"--\n" +
	"\n" +
	"Add an element to the left side of the deque."

// deque_appendleft is deque.appendleft(item).
func deque_appendleft(ts *ThreadState, deque, item Value) Value {
	return_value := NULL

	return_value = deque_appendleft_impl(ts, dequeobject_CAST(deque), item)

	return return_value
}

const deque_extend__doc__ = "extend($self, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Extend the right side of the deque with elements from the iterable."

// deque_extend is deque.extend(iterable).
func deque_extend(ts *ThreadState, deque, iterable Value) Value {
	return_value := NULL

	return_value = deque_extend_impl(ts, dequeobject_CAST(deque), iterable)

	return return_value
}

const deque_extendleft__doc__ = "extendleft($self, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Extend the left side of the deque with elements from the iterable."

// deque_extendleft is deque.extendleft(iterable).
func deque_extendleft(ts *ThreadState, deque, iterable Value) Value {
	return_value := NULL

	return_value = deque_extendleft_impl(ts, dequeobject_CAST(deque), iterable)

	return return_value
}

const deque_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a shallow copy of a deque."

// deque_copy is deque.copy().
func deque_copy(ts *ThreadState, deque Value) Value {
	return_value := NULL

	return_value = deque_copy_impl(ts, dequeobject_CAST(deque))

	return return_value
}

const deque___copy____doc__ = "__copy__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a shallow copy of a deque."

// deque___copy__ is deque.__copy__().
func deque___copy__(ts *ThreadState, deque Value) Value {
	return_value := NULL

	return_value = deque___copy___impl(ts, dequeobject_CAST(deque))

	return return_value
}

const deque_clearmethod__doc__ = "clear($self, /)\n" +
	"--\n" +
	"\n" +
	"Remove all elements from the deque."

// deque_clearmethod is deque.clear().
func deque_clearmethod(ts *ThreadState, deque Value) Value {
	return_value := NULL

	return_value = deque_clearmethod_impl(ts, dequeobject_CAST(deque))

	return return_value
}

const deque_rotate__doc__ = "rotate($self, n=1, /)\n" +
	"--\n" +
	"\n" +
	"Rotate the deque n steps to the right.  If n is negative, rotates left."

// deque_rotate is deque.rotate(n=1).
func deque_rotate(ts *ThreadState, deque Value, args []Value) Value {
	return_value := NULL
	n := 1
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "rotate", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		n = ival
	}
skip_optional:
	return_value = deque_rotate_impl(ts, dequeobject_CAST(deque), n)

exit:
	return return_value
}

const deque_reverse__doc__ = "reverse($self, /)\n" +
	"--\n" +
	"\n" +
	"Reverse *IN PLACE*."

// deque_reverse is deque.reverse().
func deque_reverse(ts *ThreadState, deque Value) Value {
	return_value := NULL

	return_value = deque_reverse_impl(ts, dequeobject_CAST(deque))

	return return_value
}

const deque_count__doc__ = "count($self, value, /)\n" +
	"--\n" +
	"\n" +
	"Return number of occurrences of value."

// deque_count is deque.count(value).
func deque_count(ts *ThreadState, deque, v Value) Value {
	return_value := NULL

	return_value = deque_count_impl(ts, dequeobject_CAST(deque), v)

	return return_value
}

const deque_index__doc__ = "index($self, value, [start, [stop]])\n" +
	"--\n" +
	"\n" +
	"Return first index of value.\n" +
	"\n" +
	"Raises ValueError if the value is not present."

// deque_index is deque.index(value, [start, [stop]]).
func deque_index(ts *ThreadState, deque Value, args []Value) Value {
	return_value := NULL
	var v Value
	start := 0
	stop := maxSsize // PY_SSIZE_T_MAX
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "index", nargs, 1, 3) {
		goto exit
	}
	v = args[0]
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
	return_value = deque_index_impl(ts, dequeobject_CAST(deque), v, start, stop)

exit:
	return return_value
}

const deque_insert__doc__ = "insert($self, index, value, /)\n" +
	"--\n" +
	"\n" +
	"Insert value before index."

// deque_insert is deque.insert(index, value).
func deque_insert(ts *ThreadState, deque Value, args []Value) Value {
	return_value := NULL
	var index int
	var value Value
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "insert", nargs, 2, 2) {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		index = ival
	}
	value = args[1]
	return_value = deque_insert_impl(ts, dequeobject_CAST(deque), index, value)

exit:
	return return_value
}

const deque_remove__doc__ = "remove($self, value, /)\n" +
	"--\n" +
	"\n" +
	"Remove first occurrence of value."

// deque_remove is deque.remove(value).
func deque_remove(ts *ThreadState, deque, value Value) Value {
	return_value := NULL

	return_value = deque_remove_impl(ts, dequeobject_CAST(deque), value)

	return return_value
}

const deque___reduce____doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return state information for pickling."

// deque___reduce__ is deque.__reduce__().
func deque___reduce__(ts *ThreadState, deque Value) Value {
	return deque___reduce___impl(ts, dequeobject_CAST(deque))
}

const deque_init__doc__ = "deque([iterable[, maxlen]])\n" +
	"--\n" +
	"\n" +
	"A list-like sequence optimized for data accesses near its endpoints."

var deque_init__parser = _PyArg_Parser{
	keywords: []string{"iterable", "maxlen"},
	fname:    "deque",
}

// deque_init is deque.__init__(iterable=NULL, maxlen=NULL).
func deque_init(ts *ThreadState, deque Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var argsbuf [2]Value
	var fastargs []Value
	nargs := len(args.ObItem) // PyTuple_GET_SIZE(args)
	noptargs := nargs - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	iterable := NULL
	maxlenobj := NULL

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &deque_init__parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		iterable = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	maxlenobj = fastargs[1]
skip_optional_pos:
	return_value = deque_init_impl(ts, dequeobject_CAST(deque), iterable, maxlenobj)

exit:
	return return_value
}

const deque___sizeof____doc__ = "__sizeof__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the size of the deque in memory, in bytes."

// deque___sizeof__ is deque.__sizeof__().
func deque___sizeof__(ts *ThreadState, deque Value) Value {
	return_value := NULL

	return_value = deque___sizeof___impl(ts, dequeobject_CAST(deque))

	return return_value
}

const deque___reversed____doc__ = "__reversed__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a reverse iterator over the deque."

// deque___reversed__ is deque.__reversed__().
func deque___reversed__(ts *ThreadState, deque Value) Value {
	return deque___reversed___impl(ts, dequeobject_CAST(deque))
}

const _collections__count_elements__doc__ = "_count_elements($module, mapping, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Count elements in the iterable, updating the mapping"

// _collections__count_elements is _count_elements(mapping, iterable).
func _collections__count_elements(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var mapping Value
	var iterable Value
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "_count_elements", nargs, 2, 2) {
		goto exit
	}
	mapping = args[0]
	iterable = args[1]
	return_value = _collections__count_elements_impl(ts, module, mapping, iterable)

exit:
	return return_value
}

// tuplegetter_new is _tuplegetter.__new__(index, doc).
func tuplegetter_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := collections_get_module_state_by_cls(type_).tuplegetterType // clinic_state()->tuplegetter_type
	var index int
	var doc Value

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "_tuplegetter", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "_tuplegetter", len(args.ObItem), 2, 2) {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args.ObItem[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		index = ival
	}
	doc = args.ObItem[1]
	return_value = tuplegetter_new_impl(ts, type_, index, doc)

exit:
	return return_value
}

// The method definitions of the deque (the METHODDEF macros of
// Modules/clinic/_collectionsmodule.c.h).
var (
	DEQUE_POP_METHODDEF = PyMethodDef{MlName: "pop", MlMeth: methNoargs(deque_pop),
		MlFlags: METH_NOARGS, MlDoc: deque_pop__doc__}
	DEQUE_POPLEFT_METHODDEF = PyMethodDef{MlName: "popleft", MlMeth: methNoargs(deque_popleft),
		MlFlags: METH_NOARGS, MlDoc: deque_popleft__doc__}
	DEQUE_APPEND_METHODDEF = PyMethodDef{MlName: "append", MlMeth: methO(deque_append),
		MlFlags: METH_O, MlDoc: deque_append__doc__}
	DEQUE_APPENDLEFT_METHODDEF = PyMethodDef{MlName: "appendleft", MlMeth: methO(deque_appendleft),
		MlFlags: METH_O, MlDoc: deque_appendleft__doc__}
	DEQUE_EXTEND_METHODDEF = PyMethodDef{MlName: "extend", MlMeth: methO(deque_extend),
		MlFlags: METH_O, MlDoc: deque_extend__doc__}
	DEQUE_EXTENDLEFT_METHODDEF = PyMethodDef{MlName: "extendleft", MlMeth: methO(deque_extendleft),
		MlFlags: METH_O, MlDoc: deque_extendleft__doc__}
	DEQUE_COPY_METHODDEF = PyMethodDef{MlName: "copy", MlMeth: methNoargs(deque_copy),
		MlFlags: METH_NOARGS, MlDoc: deque_copy__doc__}
	DEQUE___COPY___METHODDEF = PyMethodDef{MlName: "__copy__", MlMeth: methNoargs(deque___copy__),
		MlFlags: METH_NOARGS, MlDoc: deque___copy____doc__}
	DEQUE_CLEARMETHOD_METHODDEF = PyMethodDef{MlName: "clear", MlMeth: methNoargs(deque_clearmethod),
		MlFlags: METH_NOARGS, MlDoc: deque_clearmethod__doc__}
	DEQUE_ROTATE_METHODDEF = PyMethodDef{MlName: "rotate", MlMeth: methFastcall(deque_rotate),
		MlFlags: METH_FASTCALL, MlDoc: deque_rotate__doc__}
	DEQUE_REVERSE_METHODDEF = PyMethodDef{MlName: "reverse", MlMeth: methNoargs(deque_reverse),
		MlFlags: METH_NOARGS, MlDoc: deque_reverse__doc__}
	DEQUE_COUNT_METHODDEF = PyMethodDef{MlName: "count", MlMeth: methO(deque_count),
		MlFlags: METH_O, MlDoc: deque_count__doc__}
	DEQUE_INDEX_METHODDEF = PyMethodDef{MlName: "index", MlMeth: methFastcall(deque_index),
		MlFlags: METH_FASTCALL, MlDoc: deque_index__doc__}
	DEQUE_INSERT_METHODDEF = PyMethodDef{MlName: "insert", MlMeth: methFastcall(deque_insert),
		MlFlags: METH_FASTCALL, MlDoc: deque_insert__doc__}
	DEQUE_REMOVE_METHODDEF = PyMethodDef{MlName: "remove", MlMeth: methO(deque_remove),
		MlFlags: METH_O, MlDoc: deque_remove__doc__}
	DEQUE___REDUCE___METHODDEF = PyMethodDef{MlName: "__reduce__", MlMeth: methNoargs(deque___reduce__),
		MlFlags: METH_NOARGS, MlDoc: deque___reduce____doc__}
	DEQUE___SIZEOF___METHODDEF = PyMethodDef{MlName: "__sizeof__", MlMeth: methNoargs(deque___sizeof__),
		MlFlags: METH_NOARGS, MlDoc: deque___sizeof____doc__}
	DEQUE___REVERSED___METHODDEF = PyMethodDef{MlName: "__reversed__", MlMeth: methNoargs(deque___reversed__),
		MlFlags: METH_NOARGS, MlDoc: deque___reversed____doc__}
	_COLLECTIONS__COUNT_ELEMENTS_METHODDEF = PyMethodDef{MlName: "_count_elements",
		MlMeth: methFastcall(_collections__count_elements), MlFlags: METH_FASTCALL,
		MlDoc: _collections__count_elements__doc__}
)

var deque_slots = TypeSlots{
	// Sequence protocol
	PySequenceMethods: PySequenceMethods{
		SqLength:        deque_len,
		SqConcat:        deque_concat,
		SqRepeat:        deque_repeat,
		SqItem:          deque_item,
		SqAssItem:       deque_ass_item,
		SqContains:      deque_contains,
		SqInplaceConcat: deque_inplace_concat,
		SqInplaceRepeat: deque_inplace_repeat,
	},
}

var defdict_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbOr: defdict_or,
	},
}

func init() {
	// deque_slots and deque_spec.
	deque_type = TypeObject{
		TpName:      "collections.deque",
		specSlots:   true,
		TpBasicsize: 216, // sizeof(dequeobject)
		TpRepr:      deque_repr,
		TpHash:      PyObject_HashNotImplemented,
		TpGetattro:  PyObject_GenericGetAttr,
		TpDoc:       deque_init__doc__,
		// Py_tp_traverse and Py_tp_clear: see the header.
		TpRichcompare:    deque_richcompare,
		TpIter:           deque_iter,
		TpGetset:         deque_getset,
		TpInit:           deque_init,
		TpNew:            deque_new,
		TpMethods:        deque_methods,
		TpWeaklistoffset: 208, // offsetof(dequeobject, weakreflist): deque_members

		TypeSlots: &deque_slots,

		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_SEQUENCE |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOfWeak(0, func(d *dequeobject) **weakrefList { return &d.weakreflist }),
	}

	// dequeiter_slots and dequeiter_spec.
	dequeiter_type = TypeObject{
		TpName:      "collections._deque_iterator",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(dequeiterobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpIter:      PyObject_SelfIter,
		TpIternext:  dequeiter_next,
		TpMethods:   dequeiter_methods,
		TpNew:       dequeiter_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[dequeiterobject](0),
	}

	// dequereviter_slots and dequereviter_spec.
	dequereviter_type = TypeObject{
		TpName:      "collections._deque_reverse_iterator",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(dequeiterobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpIter:      PyObject_SelfIter,
		TpIternext:  dequereviter_next,
		TpMethods:   dequeiter_methods,
		TpNew:       dequereviter_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[dequeiterobject](0),
	}

	// defdict_slots and defdict_spec, with the base of collections_exec's
	// ADD_TYPE. orochi: Py_tp_token has no counterpart (see the header).
	defdict_type = TypeObject{
		TpName:      "collections.defaultdict",
		specSlots:   true,
		TpBasicsize: sizeofPyDictObject + 8, // sizeof(defdictobject)
		TpRepr:      defdict_repr,
		TypeSlots:   &defdict_slots,
		TpGetattro:  PyObject_GenericGetAttr,
		TpDoc:       defdict_doc,
		TpMethods:   defdict_methods,
		TpMembers:   defdict_members,
		TpInit:      defdict_init,
		TpBase:      &PyDict_Type,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[defdictobject](0),
	}

	// tuplegetter_slots and tuplegetter_spec.
	tuplegetter_type = TypeObject{
		TpName:      "collections._tuplegetter",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(_tuplegetterobject)
		TpRepr:      tuplegetter_repr,
		TpMethods:   tuplegetter_methods,
		TpMembers:   tuplegetter_members,
		TpDescrGet:  tuplegetter_descr_get,
		TpDescrSet:  tuplegetter_descr_set,
		TpNew:       tuplegetter_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[_tuplegetterobject](0),
	}

	registerStaticType(&deque_type)
	registerStaticType(&defdict_type)
	registerStaticType(&dequeiter_type)
	registerStaticType(&dequereviter_type)
	registerStaticType(&tuplegetter_type)

	PyImport_AppendInittab("_collections", PyInit__collections)
}
