// Ordered Dictionary object implementation: CPython 3.15's
// Objects/odictobject.c, with the argument parsing of
// Objects/clinic/odictobject.c.h.
//
// The ordered dict is a dict (it embeds the dict as its first field) with a
// doubly-linked list of its keys in insertion order. od_fast_nodes mirrors
// the dict's table of entries: the node of a key is at the index of the
// key's entry, so finding the node of a key is a dict lookup.
//
// orochi:
//   - Go's collector frees the nodes and the fast-nodes table, so
//     odict_dealloc, odict_traverse and odict_tp_clear are left out (TypeObject
//     has no tp_dealloc, tp_traverse or tp_clear); the node of a key keeps the
//     key alive as C's reference does.
//   - od_fast_nodes is a slice, and od_fast_nodes_size its length.
//   - There is no di_result: CPython reuses the result tuple of an items
//     iterator when nothing else refers to it, which is never known without
//     reference counts, so each item is a new tuple (as for dict).
//   - The critical sections of the free-threaded build are left out, as
//     elsewhere.
//   - A lookup whose __eq__ resizes the dict can return the index of an
//     entry of the new, larger table, past od_fast_nodes: C reads or writes
//     past the end of the array then. _odict_get_index and _odict_resize
//     raise RuntimeError instead.

package vm

import "unsafe"

// PyODictObject is an OrderedDict.
type PyODictObject struct {
	odDict  DictObject // the underlying dict
	odFirst *odictNode // first node in the linked list, if any
	odLast  *odictNode // last node in the linked list, if any
	// odFastNodes and odResizeSentinel are managed by _odict_resize().
	// Note that we rely on implementation details of dict for both.
	odFastNodes      []*odictNode      // hash table that mirrors the dict table
	odResizeSentinel *PyDictKeysObject // changes if odict should be resized

	odState       uint         // incremented whenever the LL changes
	odInstDict    *DictObject  // OrderedDict().__dict__
	odWeakreflist *weakrefList // holds weakrefs to the odict
}

// The C sizes and offsets of an OrderedDict on a 64-bit build.
const (
	sizeofPyODictObject   = sizeofPyDictObject + 64 // sizeof(PyODictObject)
	odictInstDictOffset   = sizeofPyDictObject + 48 // offsetof(PyODictObject, od_inst_dict)
	odictWeaklistOffset   = sizeofPyDictObject + 56 // offsetof(PyODictObject, od_weakreflist)
	sizeofODictNode       = 32                      // sizeof(_ODictNode)
	sizeofODictNodePtr    = 8                       // sizeof(_ODictNode *)
	sizeofOdictiterobject = 64                      // sizeof(odictiterobject)
)

var (
	PyODict_Type       TypeObject
	PyODictIter_Type   TypeObject
	PyODictKeys_Type   TypeObject
	PyODictItems_Type  TypeObject
	PyODictValues_Type TypeObject
)

// _PyODictObject_CAST returns the OrderedDict that op refers to.
func _PyODictObject_CAST(op Value) *PyODictObject { return cast[PyODictObject](op.O) }

// PyODict_Check reports whether op is an OrderedDict.
func PyODict_Check(op Value) bool { return PyObject_TypeCheck(op, &PyODict_Type) }

// PyODict_CheckExact reports whether op is an exact OrderedDict.
func PyODict_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyODict_Type) }

// PyODict_SIZE is the number of items of od.
func PyODict_SIZE(od *PyODictObject) int { return od.odDict.maUsed }

func (od *PyODictObject) value() Value { return valueOf(od) }

/* ----------------------------------------------
 * odict keys (a simple doubly-linked list)
 */

type odictNode struct {
	key  Value
	hash Py_hash_t
	next *odictNode
	prev *odictNode
}

// _odictnode_VALUE is the value of node's key in od (borrowed).
func _odictnode_VALUE(ts *ThreadState, node *odictNode, od *PyODictObject) Value {
	return PyDict_GetItemWithError(ts, od.value(), node.key)
}

func _odict_EMPTY(od *PyODictObject) bool { return od.odFirst == nil }

// _odict_get_index_raw returns the index into the hash table, regardless of
// a valid node.
func _odict_get_index_raw(ts *ThreadState, od *PyODictObject, key Value, hash Py_hash_t) int {
	var value Value
	keys := od.odDict.maKeys
	ix := _Py_dict_lookup(ts, &od.odDict, key, hash, &value)
	if ix == DKIX_EMPTY {
		return int(keys.dkNentries) // index of new entry
	}
	if ix < 0 {
		return -1
	}
	// We use pointer arithmetic to get the entry's index into the table.
	return ix
}

// odictIndexPastTable reports the index of a lookup that a resize of the
// dict during the lookup put past od_fast_nodes (see the header).
func odictIndexPastTable(ts *ThreadState, i, size int) bool {
	if i < size {
		return false
	}
	PyErr_SetString(ts, PyExc_RuntimeError, "OrderedDict mutated during iteration")
	return true
}

// _odict_resize replaces od.odFastNodes with a new table matching the size
// of dict's.
func _odict_resize(ts *ThreadState, od *PyODictObject) int {
	// Initialize a new "fast nodes" table.
	size := 1 << od.odDict.maKeys.dkLog2Size
	fastNodes := make([]*odictNode, size)

	// Copy the current nodes into the table.
	for node := od.odFirst; node != nil; node = node.next {
		i := _odict_get_index_raw(ts, od, node.key, node.hash)
		if i < 0 || odictIndexPastTable(ts, i, size) {
			return -1
		}
		fastNodes[i] = node
	}

	// Replace the old fast nodes table.
	od.odFastNodes = fastNodes
	od.odResizeSentinel = od.odDict.maKeys
	return 0
}

// _odict_get_index returns the index into the hash table, regardless of a
// valid node.
func _odict_get_index(ts *ThreadState, od *PyODictObject, key Value, hash Py_hash_t) int {
	keys := od.odDict.maKeys

	// Ensure od_fast_nodes and dk_entries are in sync.
	if od.odResizeSentinel != keys || len(od.odFastNodes) != 1<<keys.dkLog2Size {
		if _odict_resize(ts, od) < 0 {
			return -1
		}
	}

	i := _odict_get_index_raw(ts, od, key, hash)
	if i >= 0 && odictIndexPastTable(ts, i, len(od.odFastNodes)) {
		return -1
	}
	return i
}

// _odict_find_node_hash returns nil if there was some error or the key was
// not found.
func _odict_find_node_hash(ts *ThreadState, od *PyODictObject, key Value, hash Py_hash_t) *odictNode {
	if _odict_EMPTY(od) {
		return nil
	}
	index := _odict_get_index(ts, od, key, hash)
	if index < 0 {
		return nil
	}
	return od.odFastNodes[index]
}

func _odict_find_node(ts *ThreadState, od *PyODictObject, key Value) *odictNode {
	if _odict_EMPTY(od) {
		return nil
	}
	hash := PyObject_Hash(ts, key)
	if hash == -1 {
		return nil
	}
	index := _odict_get_index(ts, od, key, hash)
	if index < 0 {
		return nil
	}
	return od.odFastNodes[index]
}

func _odict_add_head(od *PyODictObject, node *odictNode) {
	node.prev = nil
	node.next = od.odFirst
	if od.odFirst == nil {
		od.odLast = node
	} else {
		od.odFirst.prev = node
	}
	od.odFirst = node
	od.odState++
}

func _odict_add_tail(od *PyODictObject, node *odictNode) {
	node.prev = od.odLast
	node.next = nil
	if od.odLast == nil {
		od.odFirst = node
	} else {
		od.odLast.next = node
	}
	od.odLast = node
	od.odState++
}

// _odict_add_new_node adds the node to the end of the list.
func _odict_add_new_node(ts *ThreadState, od *PyODictObject, key Value, hash Py_hash_t) int {
	i := _odict_get_index(ts, od, key, hash)
	if i < 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetObject(ts, PyExc_KeyError, key)
		}
		return -1
	}
	if od.odFastNodes[i] != nil {
		// We already have a node for the key so there's no need to add one.
		return 0
	}

	// must not be added yet
	node := &odictNode{key: key, hash: hash}
	_odict_add_tail(od, node)
	od.odFastNodes[i] = node
	return 0
}

// _odict_remove_node unlinks node. Repeated calls on the same node are
// no-ops.
func _odict_remove_node(od *PyODictObject, node *odictNode) {
	if od.odFirst == node {
		od.odFirst = node.next
	} else if node.prev != nil {
		node.prev.next = node.next
	}

	if od.odLast == node {
		od.odLast = node.prev
	} else if node.next != nil {
		node.next.prev = node.prev
	}

	node.prev = nil
	node.next = nil
	od.odState++
}

// _odict_clear_node clears the node of key from od_fast_nodes and unlinks
// it.
//
// If someone calls PyDict_DelItem() directly on an OrderedDict, we'll get
// all sorts of problems here. In PyODict_DelItem we make sure to call
// _odict_clear_node first.
//
// This matters in the case of colliding keys. Suppose we add 3 keys: [A, B,
// C], where the hash of C collides with A and the next possible index in
// the hash table is occupied by B. If we remove B then for C the dict's
// looknode func will give us the old index of B instead of the index we got
// before deleting B. However, the node for C in od_fast_nodes is still at
// the old dict index of C. Thus to be sure things don't get out of sync, we
// clear the node in od_fast_nodes *before* calling PyDict_DelItem.
//
// The same must be done for any other OrderedDict operations where we
// modify od_fast_nodes.
func _odict_clear_node(ts *ThreadState, od *PyODictObject, node *odictNode, key Value, hash Py_hash_t) int {
	if _odict_EMPTY(od) {
		// Let later code decide if this is a KeyError.
		return 0
	}

	i := _odict_get_index(ts, od, key, hash)
	if i < 0 {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		return 0
	}

	if node == nil {
		node = od.odFastNodes[i]
	}
	if node == nil {
		// Let later code decide if this is a KeyError.
		return 0
	}

	// Now clear the node.
	od.odFastNodes[i] = nil
	_odict_remove_node(od, node)
	return 0
}

func _odict_clear_nodes(od *PyODictObject) {
	od.odFastNodes = nil
	od.odResizeSentinel = nil

	node := od.odFirst
	od.odFirst = nil
	od.odLast = nil
	for node != nil {
		next := node.next
		// orochi: in place of _odictnode_DEALLOC, unlink the node so that
		// an iterator or a caller that still holds it sees it removed.
		node.prev = nil
		node.next = nil
		node = next
	}
	od.odState++
}

func _odict_keys_equal(ts *ThreadState, a, b *PyODictObject) int {
	// keep operands' state to detect undesired mutations
	stateA := a.odState
	stateB := b.odState

	nodeA := a.odFirst
	nodeB := b.odFirst
	for {
		if nodeA == nil && nodeB == nil {
			// success: hit the end of each at the same time
			return 1
		} else if nodeA == nil || nodeB == nil {
			// unequal length
			return 0
		}
		res := PyObject_RichCompareBool(ts, nodeA.key, nodeB.key, Py_EQ)
		if res < 0 {
			return res
		} else if a.odState != stateA || b.odState != stateB {
			PyErr_SetString(ts, PyExc_RuntimeError, "OrderedDict mutated during iteration")
			return -1
		} else if res == 0 {
			// This check comes after the check on the state in order for
			// the exception to be set correctly.
			return 0
		}

		// otherwise it must match, so move on to the next one
		nodeA = nodeA.next
		nodeB = nodeB.next
	}
}

/* ----------------------------------------------
 * OrderedDict mapping methods
 */

// odict_mp_ass_sub is mp_ass_subscript: __setitem__() and __delitem__().
func odict_mp_ass_sub(ts *ThreadState, od, v, w Value) int {
	if w.IsNULL() {
		return PyODict_DelItem(ts, od, v)
	}
	return PyODict_SetItem(ts, od, v, w)
}

/* ----------------------------------------------
 * OrderedDict number methods
 */

func odict_or(ts *ThreadState, left, right Value) Value {
	var type_ *TypeObject
	var other Value
	if PyODict_Check(left) {
		type_ = Py_TYPE(left)
		other = right
	} else {
		type_ = Py_TYPE(right)
		other = left
	}
	if !PyAnyDict_Check(other) {
		return Py_NotImplemented
	}
	new := PyObject_CallOneArg(ts, typeValue(type_), left)
	if new.IsNULL() {
		return NULL
	}
	if mutablemapping_update_arg(ts, new, right) < 0 {
		return NULL
	}
	return new
}

func odict_inplace_or(ts *ThreadState, self, other Value) Value {
	if mutablemapping_update_arg(ts, self, other) < 0 {
		return NULL
	}
	return self
}

/* ----------------------------------------------
 * OrderedDict methods
 */

/* fromkeys() */

const OrderedDict_fromkeys__doc__ = "fromkeys($type, /, iterable, value=None)\n" +
	"--\n" +
	"\n" +
	"Create a new ordered dictionary with keys from iterable and values set to value."

var OrderedDict_fromkeys__parser = _PyArg_Parser{keywords: []string{"iterable", "value"}, fname: "fromkeys"}

func OrderedDict_fromkeys(ts *ThreadState, type_ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [2]Value
	noptargs := len(args) - 1
	value := Py_None

	if !_PyArg_UnpackKeywordsTo(ts, &OrderedDict_fromkeys__parser, args, nargs, nil, kwnames,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0, &argsbuf[0], &argsbuf[1]) {
		return NULL
	}
	seq := argsbuf[0]
	if noptargs != 0 {
		value = argsbuf[1]
	}
	return OrderedDict_fromkeys_impl(ts, asType(type_), seq, value)
}

func OrderedDict_fromkeys_impl(ts *ThreadState, type_ *TypeObject, seq, value Value) Value {
	return _PyDict_FromKeys(ts, typeValue(type_), seq, value)
}

/* __sizeof__() */

const OrderedDict___sizeof____doc__ = "__sizeof__($self, /)\n" +
	"--\n" +
	"\n"

func OrderedDict___sizeof__(ts *ThreadState, self Value) Value {
	return PyLong_FromSsize_t(OrderedDict___sizeof___impl(_PyODictObject_CAST(self)))
}

func OrderedDict___sizeof___impl(self *PyODictObject) int {
	res := _PyDict_SizeOf_LockHeld(&self.odDict)
	res += sizeofODictNodePtr * len(self.odFastNodes) // od_fast_nodes
	if !_odict_EMPTY(self) {
		res += sizeofODictNode * PyODict_SIZE(self) // linked-list
	}
	return res
}

/* __reduce__() */

const OrderedDict___reduce____doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return state information for pickling"

func OrderedDict___reduce__(ts *ThreadState, od Value) Value {
	return OrderedDict___reduce___impl(ts, od)
}

func OrderedDict___reduce___impl(ts *ThreadState, od Value) Value {
	// capture any instance state
	state := _PyObject_GetState(ts, od)
	if state.IsNULL() {
		return NULL
	}

	// build the result
	args := PyTuple_New(0)

	items := PyObject_CallMethodNoArgs(ts, od, _Py_ID.items.value())
	if items.IsNULL() {
		return NULL
	}

	itemsIter := PyObject_GetIter(ts, items)
	if itemsIter.IsNULL() {
		return NULL
	}

	return PyTuple_Pack(typeValue(Py_TYPE(od)), args.value(), state, Py_None, itemsIter)
}

/* setdefault(): Skips __missing__() calls. */

const OrderedDict_setdefault__doc__ = "setdefault($self, /, key, default=None)\n" +
	"--\n" +
	"\n" +
	"Insert key with a value of default if key is not in the dictionary.\n" +
	"\n" +
	"Return the value for key if key is in the dictionary, else default."

var OrderedDict_setdefault__parser = _PyArg_Parser{keywords: []string{"key", "default"}, fname: "setdefault"}

func OrderedDict_setdefault(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [2]Value
	noptargs := len(args) - 1
	defaultValue := Py_None

	if !_PyArg_UnpackKeywordsTo(ts, &OrderedDict_setdefault__parser, args, nargs, nil, kwnames,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0, &argsbuf[0], &argsbuf[1]) {
		return NULL
	}
	key := argsbuf[0]
	if noptargs != 0 {
		defaultValue = argsbuf[1]
	}
	return OrderedDict_setdefault_impl(ts, _PyODictObject_CAST(self), key, defaultValue)
}

func OrderedDict_setdefault_impl(ts *ThreadState, self *PyODictObject, key, defaultValue Value) Value {
	var result Value
	selfv := self.value()

	if PyODict_CheckExact(selfv) {
		result = PyDict_GetItemWithError(ts, selfv, key) // borrowed
		if result.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return NULL
			}
			if PyODict_SetItem_LockHeld(ts, selfv, key, defaultValue) >= 0 {
				result = defaultValue
			}
		}
	} else {
		exists := PySequence_Contains(ts, selfv, key)
		if exists < 0 {
			return NULL
		} else if exists != 0 {
			result = PyObject_GetItem(ts, selfv, key)
		} else if PyObject_SetItem(ts, selfv, key, defaultValue) >= 0 {
			result = defaultValue
		}
	}

	return result
}

/* pop() */

func _odict_popkey_hash(ts *ThreadState, od, key, failobj Value, hash Py_hash_t) Value {
	var value Value
	odp := _PyODictObject_CAST(od)
	node := _odict_find_node_hash(ts, odp, key, hash)
	if node != nil {
		// Pop the node first to avoid a possible dict resize (due to eval
		// loop reentrancy) and complications due to hash collision
		// resolution.
		if _odict_clear_node(ts, odp, node, key, hash) < 0 {
			return NULL
		}
		// Now delete the value from the dict.
		if _PyDict_Pop_KnownHash(ts, &odp.odDict, key, hash, &value) == 0 {
			// orochi: the dict lost the key that the list still had, by
			// dict.clear(od) or in code that an __eq__ ran. C has no check of
			// a failobj of NULL here and crashes.
			if failobj.IsNULL() {
				PyErr_SetObject(ts, PyExc_KeyError, key)
			}
			value = failobj
		}
	} else if value.IsNULL() && PyErr_Occurred(ts) == nil {
		// Apply the fallback value, if necessary.
		if !failobj.IsNULL() {
			value = failobj
		} else {
			PyErr_SetObject(ts, PyExc_KeyError, key)
		}
	}
	return value
}

const OrderedDict_pop__doc__ = "pop($self, /, key, default=<unrepresentable>)\n" +
	"--\n" +
	"\n" +
	"od.pop(key[,default]) -> v, remove specified key and return the corresponding value.\n" +
	"\n" +
	"If the key is not found, return the default if given; otherwise,\n" +
	"raise a KeyError."

var OrderedDict_pop__parser = _PyArg_Parser{keywords: []string{"key", "default"}, fname: "pop"}

// OrderedDict_pop skips __missing__() calls.
func OrderedDict_pop(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [2]Value
	noptargs := len(args) - 1
	var defaultValue Value

	if !_PyArg_UnpackKeywordsTo(ts, &OrderedDict_pop__parser, args, nargs, nil, kwnames,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0, &argsbuf[0], &argsbuf[1]) {
		return NULL
	}
	key := argsbuf[0]
	if noptargs != 0 {
		defaultValue = argsbuf[1]
	}
	return OrderedDict_pop_impl(ts, _PyODictObject_CAST(self), key, defaultValue)
}

func OrderedDict_pop_impl(ts *ThreadState, self *PyODictObject, key, defaultValue Value) Value {
	hash := PyObject_Hash(ts, key)
	if hash == -1 {
		return NULL
	}
	return _odict_popkey_hash(ts, self.value(), key, defaultValue, hash)
}

/* popitem() */

const OrderedDict_popitem__doc__ = "popitem($self, /, last=True)\n" +
	"--\n" +
	"\n" +
	"Remove and return a (key, value) pair from the dictionary.\n" +
	"\n" +
	"Pairs are returned in LIFO order if last is true or FIFO order if\n" +
	"false."

var OrderedDict_popitem__parser = _PyArg_Parser{keywords: []string{"last"}, fname: "popitem"}

func OrderedDict_popitem(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [1]Value
	noptargs := len(args) - 0
	last := 1

	if !_PyArg_UnpackKeywordsTo(ts, &OrderedDict_popitem__parser, args, nargs, nil, kwnames,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0, &argsbuf[0]) {
		return NULL
	}
	if noptargs != 0 {
		last = PyObject_IsTrue(ts, argsbuf[0])
		if last < 0 {
			return NULL
		}
	}
	return OrderedDict_popitem_impl(ts, _PyODictObject_CAST(self), last)
}

func OrderedDict_popitem_impl(ts *ThreadState, self *PyODictObject, last int) Value {
	// pull the item

	if _odict_EMPTY(self) {
		PyErr_SetString(ts, PyExc_KeyError, "dictionary is empty")
		return NULL
	}

	node := self.odFirst
	if last != 0 {
		node = self.odLast
	}
	key := node.key
	value := _odict_popkey_hash(ts, self.value(), key, NULL, node.hash)
	if value.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(key, value)
}

/* keys(), values() and items(): MutableMapping's have no docstring. */

const odict_keys__doc__ = ""
const odict_values__doc__ = ""
const odict_items__doc__ = ""

/* update(): MutableMapping.update() does not have a docstring. */

const odict_update__doc__ = ""

func odict_update(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	return mutablemapping_update(ts, self, args, kwargs)
}

/* clear() */

const OrderedDict_clear__doc__ = "clear($self, /)\n" +
	"--\n" +
	"\n" +
	"Remove all items from ordered dict."

func OrderedDict_clear(ts *ThreadState, self Value) Value {
	return OrderedDict_clear_impl(_PyODictObject_CAST(self))
}

func OrderedDict_clear_impl(self *PyODictObject) Value {
	_PyDict_Clear_LockHeld(self.value())
	_odict_clear_nodes(self)
	return Py_None
}

/* copy() */

const OrderedDict_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"A shallow copy of ordered dict."

func OrderedDict_copy(ts *ThreadState, od Value) Value {
	return OrderedDict_copy_impl(ts, od)
}

func OrderedDict_copy_impl(ts *ThreadState, od Value) Value {
	var odCopy Value
	odp := _PyODictObject_CAST(od)

	if PyODict_CheckExact(od) {
		odCopy = PyODict_New(ts)
	} else {
		odCopy = _PyObject_CallNoArgs(ts, typeValue(Py_TYPE(od)))
	}
	if odCopy.IsNULL() {
		return NULL
	}

	/* The loop body may run arbitrary Python code which could mutate od
	   (gh-148660); detect that the same way __eq__ does. */
	state := odp.odState

	if PyODict_CheckExact(od) {
		for node := odp.odFirst; node != nil; node = node.next {
			key := node.key
			hash := node.hash
			value := _odictnode_VALUE(ts, node, odp)
			if value.IsNULL() {
				if PyErr_Occurred(ts) == nil {
					PyErr_SetObject(ts, PyExc_KeyError, key)
				}
				return NULL
			}
			if _PyODict_SetItem_KnownHash_LockHeld(ts, odCopy, key, value, hash) != 0 {
				return NULL
			}
			if odp.odState != state {
				goto mutated
			}
		}
	} else {
		for node := odp.odFirst; node != nil; node = node.next {
			value := PyObject_GetItem(ts, od, node.key)
			if value.IsNULL() {
				return NULL
			}
			if PyObject_SetItem(ts, odCopy, node.key, value) != 0 {
				return NULL
			}
			if odp.odState != state {
				goto mutated
			}
		}
	}
	return odCopy

mutated:
	PyErr_SetString(ts, PyExc_RuntimeError,
		"OrderedDict mutated during iteration")
	return NULL
}

/* __reversed__() */

const odict_reversed__doc__ = "od.__reversed__() <==> reversed(od)"

const (
	_odict_ITER_REVERSED = 1
	_odict_ITER_KEYS     = 2
	_odict_ITER_VALUES   = 4
	_odict_ITER_ITEMS    = _odict_ITER_KEYS | _odict_ITER_VALUES
)

func odict_reversed(ts *ThreadState, op Value) Value {
	return odictiter_new(_PyODictObject_CAST(op), _odict_ITER_KEYS|_odict_ITER_REVERSED)
}

/* move_to_end() */

const OrderedDict_move_to_end__doc__ = "move_to_end($self, /, key, last=True)\n" +
	"--\n" +
	"\n" +
	"Move an existing element to the end (or beginning if last is false).\n" +
	"\n" +
	"Raise KeyError if the element does not exist."

var OrderedDict_move_to_end__parser = _PyArg_Parser{keywords: []string{"key", "last"}, fname: "move_to_end"}

func OrderedDict_move_to_end(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [2]Value
	noptargs := len(args) - 1
	last := 1

	if !_PyArg_UnpackKeywordsTo(ts, &OrderedDict_move_to_end__parser, args, nargs, nil, kwnames,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0, &argsbuf[0], &argsbuf[1]) {
		return NULL
	}
	key := argsbuf[0]
	if noptargs != 0 {
		last = PyObject_IsTrue(ts, argsbuf[1])
		if last < 0 {
			return NULL
		}
	}
	return OrderedDict_move_to_end_impl(ts, _PyODictObject_CAST(self), key, last)
}

func OrderedDict_move_to_end_impl(ts *ThreadState, self *PyODictObject, key Value, last int) Value {
	if _odict_EMPTY(self) {
		PyErr_SetObject(ts, PyExc_KeyError, key)
		return NULL
	}
	node := self.odFirst
	if last != 0 {
		node = self.odLast
	}
	if !Is(key, node.key) {
		node = _odict_find_node(ts, self, key)
		if node == nil {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetObject(ts, PyExc_KeyError, key)
			}
			return NULL
		}
		if last != 0 {
			// Only move if not already the last one.
			if node != self.odLast {
				_odict_remove_node(self, node)
				_odict_add_tail(self, node)
			}
		} else {
			// Only move if not already the first one.
			if node != self.odFirst {
				_odict_remove_node(self, node)
				_odict_add_head(self, node)
			}
		}
	}
	return Py_None
}

/* ----------------------------------------------
 * OrderedDict type slot methods
 */

/* tp_repr */

func odict_repr(ts *ThreadState, op Value) Value {
	self := _PyODictObject_CAST(op)

	if PyODict_SIZE(self) == 0 {
		return PyUnicode_FromFormat(ts, "%s()", _PyType_Name(Py_TYPE(op)))
	}

	i := Py_ReprEnter(ts, op)
	if i != 0 {
		if i > 0 {
			return PyUnicode_FromString("...")
		}
		return NULL
	}

	var result Value
	dcopy := PyDict_Copy(ts, op)
	if !dcopy.IsNULL() {
		result = PyUnicode_FromFormat(ts, "%s(%R)", _PyType_Name(Py_TYPE(op)), dcopy)
	}

	Py_ReprLeave(ts, op)
	return result
}

/* tp_doc */

const odict_doc = "Dictionary that remembers insertion order"

/* tp_richcompare */

func odict_richcompare(ts *ThreadState, v, w Value, op int) Value {
	if !PyODict_Check(v) || !PyAnyDict_Check(w) {
		return Py_NotImplemented
	}

	if op == Py_EQ || op == Py_NE {
		cmp := PyDict_Type.TpRichcompare(ts, v, w, op)
		if cmp.IsNULL() {
			return NULL
		}
		if !PyODict_Check(w) {
			return cmp
		}
		if op == Py_EQ && Is(cmp, Py_False) {
			return cmp
		}
		if op == Py_NE && Is(cmp, Py_True) {
			return cmp
		}

		// Try comparing odict keys.
		eq := _odict_keys_equal(ts, _PyODictObject_CAST(v), _PyODictObject_CAST(w))
		if eq < 0 {
			return NULL
		}

		if (eq != 0) == (op == Py_EQ) {
			return Py_True
		}
		return Py_False
	}
	return Py_NotImplemented
}

/* tp_iter */

func odict_iter(ts *ThreadState, op Value) Value {
	return odictiter_new(_PyODictObject_CAST(op), _odict_ITER_KEYS)
}

/* tp_init */

func odict_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	len := PyObject_Length(ts, args.value())
	if len == -1 {
		return -1
	}
	if len > 1 {
		PyErr_Format(ts, PyExc_TypeError, "expected at most 1 argument, got %zd", len)
		return -1
	}

	// __init__() triggering update() is just the way things are!
	res := odict_update(ts, self, args, kwds)
	if res.IsNULL() {
		return -1
	}
	return 0
}

/* ----------------------------------------------
 * the public OrderedDict API
 */

// PyODict_New returns a new empty OrderedDict.
func PyODict_New(ts *ThreadState) Value {
	return PyDict_Type.TpNew(ts, &PyODict_Type, nil, nil)
}

func _PyODict_SetItem_KnownHash_LockHeld(ts *ThreadState, od, key, value Value, hash Py_hash_t) int {
	odp := _PyODictObject_CAST(od)
	res := _PyDict_SetItem_KnownHash_LockHeld(ts, &odp.odDict, key, value, hash)
	if res == 0 {
		res = _odict_add_new_node(ts, odp, key, hash)
		if res < 0 {
			// Revert setting the value on the dict
			exc := PyErr_GetRaisedException(ts)
			_PyDict_DelItem_KnownHash(ts, od, key, hash)
			_PyErr_ChainExceptions1(ts, exc)
		}
	}
	return res
}

func PyODict_SetItem_LockHeld(ts *ThreadState, od, key, value Value) int {
	hash := PyObject_Hash(ts, key)
	if hash == -1 {
		return -1
	}
	return _PyODict_SetItem_KnownHash_LockHeld(ts, od, key, value, hash)
}

// PyODict_SetItem sets od[key] = value.
func PyODict_SetItem(ts *ThreadState, od, key, value Value) int {
	return PyODict_SetItem_LockHeld(ts, od, key, value)
}

func PyODict_DelItem_LockHeld(ts *ThreadState, od, key Value) int {
	hash := PyObject_Hash(ts, key)
	if hash == -1 {
		return -1
	}
	if _odict_clear_node(ts, _PyODictObject_CAST(od), nil, key, hash) < 0 {
		return -1
	}
	return _PyDict_DelItem_KnownHash_LockHeld(ts, od, key, hash)
}

// PyODict_DelItem deletes od[key].
func PyODict_DelItem(ts *ThreadState, od, key Value) int {
	return PyODict_DelItem_LockHeld(ts, od, key)
}

/* -------------------------------------------
 * The OrderedDict views (keys/values/items)
 */

type odictiterobject struct {
	Object
	kind      int32
	items     uint32 // orochi: how often odictiter_iternext was called
	diOdict   *PyODictObject
	diSize    int
	diState   uint
	diCurrent Value
}

// odictiter_nextkey_lock_held returns the next key. In order to protect
// against modifications during iteration, we track the current key instead
// of the current node.
func odictiter_nextkey_lock_held(ts *ThreadState, di *odictiterobject) Value {
	var key Value
	reversed := di.kind & _odict_ITER_REVERSED

	if di.diCurrent.IsNULL() {
		goto done // We're already done.
	}

	// Check for unsupported changes.
	if di.diOdict.odState != di.diState {
		PyErr_SetString(ts, PyExc_RuntimeError, "OrderedDict mutated during iteration")
		goto done
	}
	if di.diSize != PyODict_SIZE(di.diOdict) {
		PyErr_SetString(ts, PyExc_RuntimeError, "OrderedDict changed size during iteration")
		di.diSize = -1 // Make this state sticky
		return NULL
	}

	// Get the key.
	{
		node := _odict_find_node(ts, di.diOdict, di.diCurrent)
		if node == nil {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetObject(ts, PyExc_KeyError, di.diCurrent)
			}
			// Must have been deleted.
			di.diCurrent = NULL
			return NULL
		}
		key = di.diCurrent

		// Advance to the next key.
		if reversed != 0 {
			node = node.prev
		} else {
			node = node.next
		}
		if node == nil {
			// Reached the end.
			di.diCurrent = NULL
		} else {
			di.diCurrent = node.key
		}
	}

	return key

done:
	di.diOdict = nil
	return key
}

func odictiter_nextkey(ts *ThreadState, di *odictiterobject) Value {
	if di.diOdict == nil {
		return NULL
	}
	return odictiter_nextkey_lock_held(ts, di)
}

func odictiter_iternext(ts *ThreadState, op Value) Value {
	di := cast[odictiterobject](op.O)
	// orochi: keys that dict.clear(od) took out of the dict are all found at
	// one node, and so are keys that have become equal since they were stored.
	// The iterator can go round between such nodes without end, as in C.
	di.items++
	if di.items&1023 == 0 && _PyIter_CheckBounds(ts, 1024) != 0 {
		return NULL
	}
	// orochi: di.diOdict is read before odictiter_nextkey, which can run an
	// __eq__ that uses the iterator up; C reads it afterwards, NULL then, and
	// crashes.
	od := di.diOdict
	key := odictiter_nextkey(ts, di)
	if key.IsNULL() {
		return NULL
	}

	// Handle the keys case.
	if di.kind&_odict_ITER_VALUES == 0 {
		return key
	}

	var value Value
	if PyDict_GetItemRef(ts, od.value(), key, &value) != 1 {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetObject(ts, PyExc_KeyError, key)
		}
		di.diCurrent = NULL
		di.diOdict = nil
		return NULL
	}

	// Handle the values case.
	if di.kind&_odict_ITER_KEYS == 0 {
		return value
	}

	// Handle the items case. orochi: a new tuple each time (see the
	// header).
	return PyTuple_Pack(key, value)
}

/* No need for tp_clear because odictiterobject is not mutable. */

const odictiter_reduce_doc = "Return state information for pickling"

func odictiter_reduce(ts *ThreadState, op Value) Value {
	di := cast[odictiterobject](op.O)

	// copy the iterator state
	tmp := *di

	// iterate the temporary into a list
	list := PySequence_List(ts, valueOf(&tmp))
	if list.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(_PyEval_GetBuiltin(ts, _Py_ID.iter), PyTuple_Pack(list)) // Py_BuildValue("N(N)", ...)
}

func odictiter_new(od *PyODictObject, kind int) Value {
	di := &odictiterobject{Object: Object{ObType: &PyODictIter_Type}}
	reversed := kind & _odict_ITER_REVERSED

	di.kind = int32(kind)
	node := od.odFirst
	if reversed != 0 {
		node = od.odLast
	}
	if node != nil {
		di.diCurrent = node.key
	}
	di.diSize = PyODict_SIZE(od)
	di.diState = od.odState
	di.diOdict = od
	return valueOf(di)
}

/* keys() */

func odictkeys_iter(ts *ThreadState, op Value) Value {
	dv := cast[_PyDictViewObject](op.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return odictiter_new(cast[PyODictObject](&dv.dvDict.Object), _odict_ITER_KEYS)
}

func odictkeys_reversed(ts *ThreadState, op Value) Value {
	dv := cast[_PyDictViewObject](op.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return odictiter_new(cast[PyODictObject](&dv.dvDict.Object), _odict_ITER_KEYS|_odict_ITER_REVERSED)
}

func odictkeys_new(ts *ThreadState, od Value) Value {
	return _PyDictView_New(ts, od, &PyODictKeys_Type)
}

/* items() */

func odictitems_iter(ts *ThreadState, op Value) Value {
	dv := cast[_PyDictViewObject](op.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return odictiter_new(cast[PyODictObject](&dv.dvDict.Object), _odict_ITER_KEYS|_odict_ITER_VALUES)
}

func odictitems_reversed(ts *ThreadState, op Value) Value {
	dv := cast[_PyDictViewObject](op.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return odictiter_new(cast[PyODictObject](&dv.dvDict.Object),
		_odict_ITER_KEYS|_odict_ITER_VALUES|_odict_ITER_REVERSED)
}

func odictitems_new(ts *ThreadState, od Value) Value {
	return _PyDictView_New(ts, od, &PyODictItems_Type)
}

/* values() */

func odictvalues_iter(ts *ThreadState, op Value) Value {
	dv := cast[_PyDictViewObject](op.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return odictiter_new(cast[PyODictObject](&dv.dvDict.Object), _odict_ITER_VALUES)
}

func odictvalues_reversed(ts *ThreadState, op Value) Value {
	dv := cast[_PyDictViewObject](op.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return odictiter_new(cast[PyODictObject](&dv.dvDict.Object), _odict_ITER_VALUES|_odict_ITER_REVERSED)
}

func odictvalues_new(ts *ThreadState, od Value) Value {
	return _PyDictView_New(ts, od, &PyODictValues_Type)
}

/* ----------------------------------------------
   MutableMapping implementations

Mapping:

============ ===========
method       uses
============ ===========
__contains__ __getitem__
__eq__       items
__getitem__  +
__iter__     +
__len__      +
__ne__       __eq__
get          __getitem__
items        ItemsView
keys         KeysView
values       ValuesView
============ ===========

ItemsView uses __len__, __iter__, and __getitem__.
KeysView uses __len__, __iter__, and __contains__.
ValuesView uses __len__, __iter__, and __getitem__.

MutableMapping:

============ ===========
method       uses
============ ===========
__delitem__  +
__setitem__  +
clear        popitem
pop          __getitem__
             __delitem__
popitem      __iter__
             _getitem__
             __delitem__
setdefault   __getitem__
             __setitem__
update       __setitem__
============ ===========
*/

func mutablemapping_add_pairs(ts *ThreadState, self, pairs Value) int {
	res := 0

	iterator := PyObject_GetIter(ts, pairs)
	if iterator.IsNULL() {
		return -1
	}
	PyErr_Clear(ts)

	for {
		pair := PyIter_Next(ts, iterator)
		if pair.IsNULL() {
			break
		}
		// could be more efficient (see UNPACK_SEQUENCE in ceval.c)
		pairIterator := PyObject_GetIter(ts, pair)
		if !pairIterator.IsNULL() {
			key := PyIter_Next(ts, pairIterator)
			if key.IsNULL() {
				if PyErr_Occurred(ts) == nil {
					PyErr_SetString(ts, PyExc_ValueError, "need more than 0 values to unpack")
				}
			} else {
				value := PyIter_Next(ts, pairIterator)
				if value.IsNULL() {
					if PyErr_Occurred(ts) == nil {
						PyErr_SetString(ts, PyExc_ValueError, "need more than 1 value to unpack")
					}
				} else {
					unexpected := PyIter_Next(ts, pairIterator)
					if !unexpected.IsNULL() {
						PyErr_SetString(ts, PyExc_ValueError, "too many values to unpack (expected 2)")
					} else if PyErr_Occurred(ts) == nil {
						res = PyObject_SetItem(ts, self, key, value)
					}
				}
			}
		}
		if PyErr_Occurred(ts) != nil {
			break
		}
	}

	if res < 0 || PyErr_Occurred(ts) != nil {
		return -1
	}
	return 0
}

func mutablemapping_update_arg(ts *ThreadState, self, arg Value) int {
	res := 0
	if PyAnyDict_CheckExact(arg) {
		items := PyDict_Items(ts, arg)
		if items.IsNULL() {
			return -1
		}
		return mutablemapping_add_pairs(ts, self, items)
	}
	var fn Value
	if PyObject_GetOptionalAttr(ts, arg, _Py_ID.keys.value(), &fn) < 0 {
		return -1
	}
	if !fn.IsNULL() {
		keys := _PyObject_CallNoArgs(ts, fn)
		if keys.IsNULL() {
			return -1
		}
		iterator := PyObject_GetIter(ts, keys)
		if iterator.IsNULL() {
			return -1
		}
		for res == 0 {
			key := PyIter_Next(ts, iterator)
			if key.IsNULL() {
				break
			}
			value := PyObject_GetItem(ts, arg, key)
			if !value.IsNULL() {
				res = PyObject_SetItem(ts, self, key, value)
			} else {
				res = -1
			}
		}
		if res != 0 || PyErr_Occurred(ts) != nil {
			return -1
		}
		return 0
	}
	if PyObject_GetOptionalAttr(ts, arg, _Py_ID.items.value(), &fn) < 0 {
		return -1
	}
	if !fn.IsNULL() {
		items := _PyObject_CallNoArgs(ts, fn)
		if items.IsNULL() {
			return -1
		}
		return mutablemapping_add_pairs(ts, self, items)
	}
	return mutablemapping_add_pairs(ts, self, arg)
}

func mutablemapping_update(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	// first handle args, if any
	len := 0
	if args != nil {
		len = PyTuple_GET_SIZE(args)
	}
	if len > 1 {
		PyErr_Format(ts, PyExc_TypeError, "update() takes at most 1 positional argument (%zd given)", len)
		return NULL
	}

	if len != 0 {
		other := args.ObItem[0] // borrowed reference
		if mutablemapping_update_arg(ts, self, other) < 0 {
			return NULL
		}
	}

	// now handle kwargs
	if kwargs != nil && PyDict_GET_SIZE(kwargs) != 0 {
		items := PyDict_Items(ts, kwargs.value())
		if items.IsNULL() {
			return NULL
		}
		if mutablemapping_add_pairs(ts, self, items) == -1 {
			return NULL
		}
	}

	return Py_None
}

var oDict_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbOr:        odict_or,
		NbInplaceOr: odict_inplace_or,
	},
	PyMappingMethods: PyMappingMethods{
		MpAssSubscript: odict_mp_ass_sub,
	},
}

func init() {
	PyODict_Type = TypeObject{
		TpName:        "collections.OrderedDict",
		TpBasicsize:   sizeofPyODictObject,
		TpRepr:        odict_repr,
		TypeSlots:     &oDict_slots,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		TpDoc:         odict_doc,
		TpRichcompare: odict_richcompare,
		TpIter:        odict_iter,
		TpMethods: []PyMethodDef{
			// overridden dict methods
			{MlName: "fromkeys", MlMeth: methFastcallKw(OrderedDict_fromkeys),
				MlFlags: METH_FASTCALL | METH_KEYWORDS | METH_CLASS, MlDoc: OrderedDict_fromkeys__doc__},
			{MlName: "__sizeof__", MlMeth: methNoargs(OrderedDict___sizeof__), MlFlags: METH_NOARGS,
				MlDoc: OrderedDict___sizeof____doc__},
			{MlName: "__reduce__", MlMeth: methNoargs(OrderedDict___reduce__), MlFlags: METH_NOARGS,
				MlDoc: OrderedDict___reduce____doc__},
			{MlName: "setdefault", MlMeth: methFastcallKw(OrderedDict_setdefault),
				MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: OrderedDict_setdefault__doc__},
			{MlName: "pop", MlMeth: methFastcallKw(OrderedDict_pop),
				MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: OrderedDict_pop__doc__},
			{MlName: "popitem", MlMeth: methFastcallKw(OrderedDict_popitem),
				MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: OrderedDict_popitem__doc__},
			{MlName: "keys", MlMeth: methNoargs(odictkeys_new), MlFlags: METH_NOARGS, MlDoc: odict_keys__doc__},
			{MlName: "values", MlMeth: methNoargs(odictvalues_new), MlFlags: METH_NOARGS, MlDoc: odict_values__doc__},
			{MlName: "items", MlMeth: methNoargs(odictitems_new), MlFlags: METH_NOARGS, MlDoc: odict_items__doc__},
			{MlName: "update", MlMeth: methVarargsKw(odict_update), MlFlags: METH_VARARGS | METH_KEYWORDS,
				MlDoc: odict_update__doc__},
			{MlName: "clear", MlMeth: methNoargs(OrderedDict_clear), MlFlags: METH_NOARGS,
				MlDoc: OrderedDict_clear__doc__},
			{MlName: "copy", MlMeth: methNoargs(OrderedDict_copy), MlFlags: METH_NOARGS,
				MlDoc: OrderedDict_copy__doc__},
			// new methods
			{MlName: "__reversed__", MlMeth: methNoargs(odict_reversed), MlFlags: METH_NOARGS,
				MlDoc: odict_reversed__doc__},
			{MlName: "move_to_end", MlMeth: methFastcallKw(OrderedDict_move_to_end),
				MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: OrderedDict_move_to_end__doc__},
		},
		TpGetset: []PyGetSetDef{
			{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
		},
		TpBase:           &PyDict_Type,
		TpDictoffset:     odictInstDictOffset,
		TpWeaklistoffset: odictWeaklistOffset,
		TpInit:           odict_init,
		layout: layoutOfWeak(unsafe.Offsetof(PyODictObject{}.odInstDict),
			func(p *PyODictObject) **weakrefList { return &p.odWeakreflist }),
	}

	PyODictIter_Type = TypeObject{
		TpName:      "odict_iterator",
		TpBasicsize: sizeofOdictiterobject,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  odictiter_iternext,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(odictiter_reduce), MlFlags: METH_NOARGS,
				MlDoc: odictiter_reduce_doc},
		},
		layout: layoutOf[odictiterobject](0),
	}

	PyODictKeys_Type = TypeObject{
		TpName: "odict_keys",
		TpIter: odictkeys_iter,
		TpMethods: []PyMethodDef{
			{MlName: "__reversed__", MlMeth: methNoargs(odictkeys_reversed), MlFlags: METH_NOARGS},
		},
		TpBase: &PyDictKeys_Type,
		layout: layoutOf[_PyDictViewObject](0),
	}

	PyODictItems_Type = TypeObject{
		TpName: "odict_items",
		TpIter: odictitems_iter,
		TpMethods: []PyMethodDef{
			{MlName: "__reversed__", MlMeth: methNoargs(odictitems_reversed), MlFlags: METH_NOARGS},
		},
		TpBase: &PyDictItems_Type,
		layout: layoutOf[_PyDictViewObject](0),
	}

	PyODictValues_Type = TypeObject{
		TpName: "odict_values",
		TpIter: odictvalues_iter,
		TpMethods: []PyMethodDef{
			{MlName: "__reversed__", MlMeth: methNoargs(odictvalues_reversed), MlFlags: METH_NOARGS},
		},
		TpBase: &PyDictValues_Type,
		layout: layoutOf[_PyDictViewObject](0),
	}

	registerStaticType(&PyODict_Type)
	registerStaticType(&PyODictIter_Type)
	registerStaticType(&PyODictKeys_Type)
	registerStaticType(&PyODictItems_Type)
	registerStaticType(&PyODictValues_Type)
}
