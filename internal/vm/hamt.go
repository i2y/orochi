// Translates Python/hamt.c of CPython 3.15.3 with
// Include/internal/pycore_hamt.h and the HAMT structs of
// Include/internal/pycore_structs.h: the hash array mapped trie, the
// immutable mapping that a context (context.go) keeps its variables in, its
// iterators, and the hamt type that tests reach through
// _testinternalcapi.hamt() (_PyContext_NewHamtForTests in context.go).
//
// orochi: how this differs from CPython:
//   - A node is a Go struct that embeds Object first, as every object, and
//     C's PyHamtNode * is *PyHamtNode. The arrays of a bitmap and a
//     collision node are slices of Values (a child node in a bitmap node is
//     the Value of its object), and Py_SIZE of such a node is the length of
//     its slice.
//   - Reference counting, the GC slots (tp_traverse, tp_clear), the
//     deallocators (tp_dealloc, tp_free), the memory-error paths and
//     Py_DEBUG's code (the __dump__ method and the hamt_*_dump functions,
//     VALIDATE_ARRAY_NODE and the asserts) are left out. The label fin of
//     hamt_node_bitmap_assoc only released references: a failure there
//     returns NULL at once.
//   - _PyObject_GC_TRACK has no counterpart: gc.is_tracked goes by the type
//     (gcmodule.go), so it is true for the iterators too, which CPython
//     never tracks (hamt_baseiter_new).
//   - The test of identity of a value that is set again (val == val_or_node
//     and its kin) is Is, for which equal ints and floats are the same
//     object (see DESIGN.md), so setting an int equal to the one there
//     returns the same hamt where CPython may make a new one.
//   - The empty hamt is one per interpreter, as in CPython (its weak
//     references are the interpreter's), but a heap object that _empty_hamt
//     makes on the interpreter's first use and keeps in the interpreter's
//     context state (contextInterpState, context.go), where CPython's
//     _PyInterpreterState_INIT sets up interp->static_objects statically.
//     The empty bitmap node, which nothing can refer to weakly, is a
//     variable of the package, as CPython's _Py_SINGLETON is a static
//     object of the runtime.
//   - The functions that can run Python code (hashing and comparing keys)
//     and those that reach the interpreter take the thread state first.

package vm

import "math/bits"

/*
This file provides an implementation of an immutable mapping using the
Hash Array Mapped Trie (or HAMT) datastructure.

This design allows to have:

1. Efficient copy: immutable mappings can be copied by reference,
   making it an O(1) operation.

2. Efficient mutations: due to structural sharing, only a portion of
   the trie needs to be copied when the collection is mutated.  The
   cost of set/delete operations is O(log N).

3. Efficient lookups: O(log N).

(where N is number of key/value items in the immutable mapping.)


HAMT
====

The core idea of HAMT is that the shape of the trie is encoded into the
hashes of keys.

Say we want to store a K/V pair in our mapping.  First, we calculate the
hash of K, let's say it's 19830128, or in binary:

    0b1001011101001010101110000 = 19830128

Now let's partition this bit representation of the hash into blocks of
5 bits each:

    0b00_00000_10010_11101_00101_01011_10000 = 19830128
          (6)   (5)   (4)   (3)   (2)   (1)

Each block of 5 bits represents a number between 0 and 31.  So if we have
a tree that consists of nodes, each of which is an array of 32 pointers,
those 5-bit blocks will encode a position on a single tree level.

For example, storing the key K with hash 19830128, results in the following
tree structure:

                     (array of 32 pointers)
                     +---+ -- +----+----+----+ -- +----+
  root node          | 0 | .. | 15 | 16 | 17 | .. | 31 |   0b10000 = 16 (1)
  (level 1)          +---+ -- +----+----+----+ -- +----+
                                      |
                     +---+ -- +----+----+----+ -- +----+
  a 2nd level node   | 0 | .. | 10 | 11 | 12 | .. | 31 |   0b01011 = 11 (2)
                     +---+ -- +----+----+----+ -- +----+
                                      |
                     +---+ -- +----+----+----+ -- +----+
  a 3rd level node   | 0 | .. | 04 | 05 | 06 | .. | 31 |   0b00101 = 5  (3)
                     +---+ -- +----+----+----+ -- +----+
                                      |
                     +---+ -- +----+----+----+----+
  a 4th level node   | 0 | .. | 04 | 29 | 30 | 31 |        0b11101 = 29 (4)
                     +---+ -- +----+----+----+----+
                                      |
                     +---+ -- +----+----+----+ -- +----+
  a 5th level node   | 0 | .. | 17 | 18 | 19 | .. | 31 |   0b10010 = 18 (5)
                     +---+ -- +----+----+----+ -- +----+
                                      |
                       +--------------+
                       |
                     +---+ -- +----+----+----+ -- +----+
  a 6th level node   | 0 | .. | 15 | 16 | 17 | .. | 31 |   0b00000 = 0  (6)
                     +---+ -- +----+----+----+ -- +----+
                       |
                       V -- our value (or collision)

To rehash: for a K/V pair, the hash of K encodes where in the tree V will
be stored.

To optimize memory footprint and handle hash collisions, our implementation
uses three different types of nodes:

 * A Bitmap node;
 * An Array node;
 * A Collision node.

Because we implement an immutable dictionary, our nodes are also
immutable.  Therefore, when we need to modify a node, we copy it, and
do that modification to the copy.


Array Nodes
-----------

These nodes are very simple.  Essentially they are arrays of 32 pointers
we used to illustrate the high-level idea in the previous section.

We use Array nodes only when we need to store more than 16 pointers
in a single node.

Array nodes do not store key objects or value objects.  They are used
only as an indirection level - their pointers point to other nodes in
the tree.


Bitmap Node
-----------

Allocating a new 32-pointers array for every node of our tree would be
very expensive.  Unless we store millions of keys, most of tree nodes would
be very sparse.

When we have less than 16 elements in a node, we don't want to use the
Array node, that would mean that we waste a lot of memory.  Instead,
we can use bitmap compression and can have just as many pointers
as we need!

Bitmap nodes consist of two fields:

1. An array of pointers.  If a Bitmap node holds N elements, the
   array will be of N pointers.

2. A 32bit integer -- a bitmap field.  If an N-th bit is set in the
   bitmap, it means that the node has an N-th element.

For example, say we need to store a 3 elements sparse array:

   +---+  --  +---+  --  +----+  --  +----+
   | 0 |  ..  | 4 |  ..  | 11 |  ..  | 17 |
   +---+  --  +---+  --  +----+  --  +----+
                |          |           |
                o1         o2          o3

We allocate a three-pointer Bitmap node.  Its bitmap field will be
then set to:

   0b_00100_00010_00000_10000 == (1 << 17) | (1 << 11) | (1 << 4)

To check if our Bitmap node has an I-th element we can do:

   bitmap & (1 << I)


And here's a formula to calculate a position in our pointer array
which would correspond to an I-th element:

   popcount(bitmap & ((1 << I) - 1))


Let's break it down:

 * `popcount` is a function that returns a number of bits set to 1;

 * `((1 << I) - 1)` is a mask to filter the bitmask to contain bits
   set to the *right* of our bit.


So for our 17, 11, and 4 indexes:

 * bitmap & ((1 << 17) - 1) == 0b100000010000 => 2 bits are set => index is 2.

 * bitmap & ((1 << 11) - 1) == 0b10000 => 1 bit is set => index is 1.

 * bitmap & ((1 << 4) - 1) == 0b0 => 0 bits are set => index is 0.


To conclude: Bitmap nodes are just like Array nodes -- they can store
a number of pointers, but use bitmap compression to eliminate unused
pointers.


Bitmap nodes have two pointers for each item:

  +----+----+----+----+  --  +----+----+
  | k1 | v1 | k2 | v2 |  ..  | kN | vN |
  +----+----+----+----+  --  +----+----+

When kI == NULL, vI points to another tree level.

When kI != NULL, the actual key object is stored in kI, and its
value is stored in vI.


Collision Nodes
---------------

Collision nodes are simple arrays of pointers -- two pointers per
key/value.  When there's a hash collision, say for k1/v1 and k2/v2
we have `hash(k1)==hash(k2)`.  Then our collision node will be:

  +----+----+----+----+
  | k1 | v1 | k2 | v2 |
  +----+----+----+----+


Tree Structure
--------------

All nodes are PyObjects.

The `PyHamtObject` object has a pointer to the root node (h_root),
and has a length field (h_count).

High-level functions accept a PyHamtObject object and dispatch to
lower-level functions depending on what kind of node h_root points to.


Operations
==========

There are three fundamental operations on an immutable dictionary:

1. "o.assoc(k, v)" will return a new immutable dictionary, that will be
   a copy of "o", but with the "k/v" item set.

   Functions in this file:

        hamt_node_assoc, hamt_node_bitmap_assoc,
        hamt_node_array_assoc, hamt_node_collision_assoc

   `hamt_node_assoc` function accepts a node object, and calls
   other functions depending on its actual type.

2. "o.find(k)" will lookup key "k" in "o".

   Functions:

        hamt_node_find, hamt_node_bitmap_find,
        hamt_node_array_find, hamt_node_collision_find

3. "o.without(k)" will return a new immutable dictionary, that will be
   a copy of "o", buth without the "k" key.

   Functions:

        hamt_node_without, hamt_node_bitmap_without,
        hamt_node_array_without, hamt_node_collision_without


Further Reading
===============

1. http://blog.higher-order.net/2009/09/08/understanding-clojures-persistenthashmap-deftwice.html

2. http://blog.higher-order.net/2010/08/16/assoc-and-clojures-persistenthashmap-part-ii.html

3. Clojure's PersistentHashMap implementation:
   https://github.com/clojure/clojure/blob/master/src/jvm/clojure/lang/PersistentHashMap.java


Debug
=====

The HAMT datatype is accessible for testing purposes under the
`_testinternalcapi` module:

    >>> from _testinternalcapi import hamt
    >>> h = hamt()
    >>> h2 = h.set('a', 2)
    >>> h3 = h2.set('b', 3)
    >>> list(h3)
    ['a', 'b']

When CPython is built in debug mode, a '__dump__()' method is available
to introspect the tree:

    >>> print(h3.__dump__())
    HAMT(len=2):
        BitmapNode(size=4 count=2 bitmap=0b110 id=0x10eb9d9e8):
            'a': 2
            'b': 3
*/

/////////////////////////////////// Include/internal/pycore_hamt.h

/*
HAMT tree is shaped by hashes of keys. Every group of 5 bits of a hash denotes
the exact position of the key in one level of the tree. Since we're using
32 bit hashes, we can have at most 7 such levels. Although if there are
two distinct keys with equal hashes, they will have to occupy the same
cell in the 7th level of the tree -- so we'd put them in a "collision" node.
Which brings the total possible tree depth to 8. Read more about the actual
layout of the HAMT tree in `hamt.c`.

This constant is used to define a datastucture for storing iteration state.
*/
const _Py_HAMT_MAX_TREE_DEPTH = 8

// The types of the hamt, its nodes and its iterators.
var (
	_PyHamt_Type               TypeObject
	_PyHamt_ArrayNode_Type     TypeObject
	_PyHamt_BitmapNode_Type    TypeObject
	_PyHamt_CollisionNode_Type TypeObject
	_PyHamtKeys_Type           TypeObject
	_PyHamtValues_Type         TypeObject
	_PyHamtItems_Type          TypeObject
)

/* other API */

// PyHamt_Check reports whether o is a hamt.
func PyHamt_Check(o Value) bool { return Py_IS_TYPE(o, &_PyHamt_Type) }

// PyHamtIteratorState is a struct to hold the state of depth-first
// traverse of the tree.
//
// HAMT is an immutable collection.  Iterators will hold a strong reference
// to it, and every node in the HAMT has strong references to its children.
//
// So for iterators, we can implement zero allocations and zero reference
// inc/dec depth-first iteration.
//
//   - i_nodes: an array of seven pointers to tree nodes
//   - i_level: the current node in i_nodes
//   - i_pos: an array of positions within nodes in i_nodes.
type PyHamtIteratorState struct {
	iNodes [_Py_HAMT_MAX_TREE_DEPTH]*PyHamtNode
	iPos   [_Py_HAMT_MAX_TREE_DEPTH]int
	iLevel int8
}

// PyHamtIterator is the base iterator object.
//
// Contains the iteration state, a pointer to the HAMT tree,
// and a pointer to the 'yield function'.  The latter is a simple
// function that returns a key/value tuple for the 'Items' iterator,
// just a key for the 'Keys' iterator, and a value for the 'Values'
// iterator.
type PyHamtIterator struct {
	Object
	hiObj   *PyHamtObject
	hiIter  PyHamtIteratorState
	hiYield binaryfunc
}

/////////////////////////////////// Include/internal/pycore_structs.h

// PyHamtNode is an abstract tree node.
type PyHamtNode struct {
	Object
}

// PyHamtObject is an HAMT immutable mapping collection.
type PyHamtObject struct {
	Object
	hRoot        *PyHamtNode
	hWeakreflist *weakrefList
	hCount       int
}

// PyHamtNode_Bitmap is a Bitmap node. orochi: Py_SIZE(node) is
// len(bArray).
type PyHamtNode_Bitmap struct {
	Object
	bBitmap uint32
	bArray  []Value
}

// hamtNode converts the node x, whose struct starts with Object, to a
// PyHamtNode * (C's cast).
func hamtNode[T any](x *T) *PyHamtNode { return cast[PyHamtNode](header(x)) }

// value returns the PyObject * of node (C's cast).
func (node *PyHamtNode) value() Value { return objectValue(&node.Object) }

/////////////////////////////////// Python/hamt.c

func IS_ARRAY_NODE(node *PyHamtNode) bool {
	return node.ObType == &_PyHamt_ArrayNode_Type
}

func IS_BITMAP_NODE(node *PyHamtNode) bool {
	return node.ObType == &_PyHamt_BitmapNode_Type
}

func IS_COLLISION_NODE(node *PyHamtNode) bool {
	return node.ObType == &_PyHamt_CollisionNode_Type
}

// hamt_find_t is the return type for 'find' (lookup a key) functions.
//
//   - F_ERROR - an error occurred;
//   - F_NOT_FOUND - the key was not found;
//   - F_FOUND - the key was found.
type hamt_find_t int

const (
	F_ERROR hamt_find_t = iota
	F_NOT_FOUND
	F_FOUND
)

// hamt_without_t is the return type for 'without' (delete a key)
// functions.
//
//   - W_ERROR - an error occurred;
//   - W_NOT_FOUND - the key was not found: there's nothing to delete;
//   - W_EMPTY - the key was found: the node/tree would be empty
//     if the key is deleted;
//   - W_NEWNODE - the key was found: a new node/tree is returned
//     without that key.
type hamt_without_t int

const (
	W_ERROR hamt_without_t = iota
	W_NOT_FOUND
	W_EMPTY
	W_NEWNODE
)

// hamt_iter_t is the low-level iterator protocol type.
//
//   - I_ITEM - a new item has been yielded;
//   - I_END - the whole tree was visited (similar to StopIteration).
type hamt_iter_t int

const (
	I_ITEM hamt_iter_t = iota
	I_END
)

const HAMT_ARRAY_NODE_SIZE = 32

// PyHamtNode_Array is an Array node.
type PyHamtNode_Array struct {
	Object
	aArray [HAMT_ARRAY_NODE_SIZE]*PyHamtNode
	aCount int
}

func _PyHamtNode_Array_CAST(op *PyHamtNode) *PyHamtNode_Array {
	return cast[PyHamtNode_Array](&op.Object)
}

// PyHamtNode_Collision is a Collision node. orochi: Py_SIZE(node) is
// len(cArray).
type PyHamtNode_Collision struct {
	Object
	cHash  int32
	cArray []Value
}

func _PyHamtNode_Collision_CAST(op *PyHamtNode) *PyHamtNode_Collision {
	return cast[PyHamtNode_Collision](&op.Object)
}

/* Returns -1 on error */
func hamt_hash(ts *ThreadState, o Value) int32 {
	hash := PyObject_Hash(ts, o)

	// orochi: Py_hash_t has 64 bits (SIZEOF_PY_HASH_T is 8).
	if hash == -1 {
		/* exception */
		return -1
	}

	/* While it's somewhat suboptimal to reduce Python's 64 bit hash to
	   32 bits via XOR, it seems that the resulting hash function
	   is good enough (this is also how Long type is hashed in Java.)
	   Storing 10, 100, 1000 Python strings results in a relatively
	   shallow and uniform tree structure.

	   Also it's worth noting that it would be possible to adapt the tree
	   structure to 64 bit hashes, but that would increase memory pressure
	   and provide little to no performance benefits for collections with
	   fewer than billions of key/value pairs.

	   Important: do not change this hash reducing function. There are many
	   tests that need an exact tree shape to cover all code paths and
	   we do that by specifying concrete values for test data's `__hash__`.
	   If this function is changed most of the regression tests would
	   become useless.
	*/
	xored := int32(hash&0xffffffff) ^ int32(hash>>32)
	if xored == -1 {
		return -2
	}
	return xored
}

func hamt_mask(hash int32, shift uint32) uint32 {
	return (uint32(hash) >> shift) & 0x01f
}

func hamt_bitpos(hash int32, shift uint32) uint32 {
	return uint32(1) << hamt_mask(hash, shift)
}

func hamt_bitindex(bitmap uint32, bit uint32) uint32 {
	return uint32(bits.OnesCount32(bitmap & (bit - 1))) // _Py_popcount32
}

/////////////////////////////////// Bitmap Node

func _PyHamtNode_Bitmap_CAST(op *PyHamtNode) *PyHamtNode_Bitmap {
	return cast[PyHamtNode_Bitmap](&op.Object)
}

// hamt_bitmap_node_empty is _Py_SINGLETON(hamt_bitmap_node_empty): the
// empty bitmap node.
var hamt_bitmap_node_empty = PyHamtNode_Bitmap{Object: Object{ObType: &_PyHamt_BitmapNode_Type}}

func hamt_node_bitmap_new(size int) *PyHamtNode {
	/* Create a new bitmap node of size 'size' */

	if size == 0 {
		/* Since bitmap nodes are immutable, we can cache the instance
		   for size=0 and reuse it whenever we need an empty bitmap node.
		*/
		return hamtNode(&hamt_bitmap_node_empty)
	}

	/* No freelist; allocate a new bitmap node */
	node := &PyHamtNode_Bitmap{Object: Object{ObType: &_PyHamt_BitmapNode_Type}}

	// Py_SET_SIZE(node, size), with the items NULL.
	node.bArray = make([]Value, size)

	node.bBitmap = 0

	return hamtNode(node)
}

func hamt_node_bitmap_count(node *PyHamtNode_Bitmap) int {
	return len(node.bArray) / 2
}

func hamt_node_bitmap_clone(node *PyHamtNode_Bitmap) *PyHamtNode_Bitmap {
	/* Clone a bitmap node; return a new one with the same child notes. */

	clone := _PyHamtNode_Bitmap_CAST(hamt_node_bitmap_new(len(node.bArray)))

	for i := 0; i < len(node.bArray); i++ {
		clone.bArray[i] = node.bArray[i]
	}

	clone.bBitmap = node.bBitmap
	return clone
}

func hamt_node_bitmap_clone_without(o *PyHamtNode_Bitmap, bit uint32) *PyHamtNode_Bitmap {
	new := _PyHamtNode_Bitmap_CAST(hamt_node_bitmap_new(len(o.bArray) - 2))

	idx := hamt_bitindex(o.bBitmap, bit)
	key_idx := 2 * idx
	val_idx := key_idx + 1
	var i uint32

	for i = 0; i < key_idx; i++ {
		new.bArray[i] = o.bArray[i]
	}

	for i = val_idx + 1; i < uint32(len(o.bArray)); i++ {
		new.bArray[i-2] = o.bArray[i]
	}

	new.bBitmap = o.bBitmap &^ bit
	return new
}

func hamt_node_new_bitmap_or_collision(ts *ThreadState, shift uint32,
	key1, val1 Value,
	key2_hash int32,
	key2, val2 Value) *PyHamtNode {
	/* Helper method.  Creates a new node for key1/val and key2/val2
	   pairs.

	   If key1 hash is equal to the hash of key2, a Collision node
	   will be created.  If they are not equal, a Bitmap node is
	   created.
	*/

	key1_hash := hamt_hash(ts, key1)
	if key1_hash == -1 {
		return nil
	}

	if key1_hash == key2_hash {
		n := _PyHamtNode_Collision_CAST(hamt_node_collision_new(key1_hash, 4))

		n.cArray[0] = key1
		n.cArray[1] = val1

		n.cArray[2] = key2
		n.cArray[3] = val2

		return hamtNode(n)
	} else {
		added_leaf := 0
		n := hamt_node_bitmap_new(0)

		n2 := hamt_node_assoc(ts,
			n, shift, key1_hash, key1, val1, &added_leaf)
		if n2 == nil {
			return nil
		}

		n = hamt_node_assoc(ts, n2, shift, key2_hash, key2, val2, &added_leaf)
		if n == nil {
			return nil
		}

		return n
	}
}

func hamt_node_bitmap_assoc(ts *ThreadState, self *PyHamtNode_Bitmap,
	shift uint32, hash int32,
	key, val Value, added_leaf *int) *PyHamtNode {
	/* assoc operation for bitmap nodes.

	   Return: a new node, or self if key/val already is in the
	   collection.

	   'added_leaf' is later used in '_PyHamt_Assoc' to determine if
	   `hamt.set(key, val)` increased the size of the collection.
	*/

	bit := hamt_bitpos(hash, shift)
	idx := hamt_bitindex(self.bBitmap, bit)

	/* Bitmap node layout:

	+------+------+------+------+  ---  +------+------+
	| key1 | val1 | key2 | val2 |  ...  | keyN | valN |
	+------+------+------+------+  ---  +------+------+
	where `N < Py_SIZE(node)`.

	The `node->b_bitmap` field is a bitmap.  For a given
	`(shift, hash)` pair we can determine:

	 - If this node has the corresponding key/val slots.
	 - The index of key/val slots.
	*/

	if self.bBitmap&bit != 0 {
		/* The key is set in this node */

		key_idx := 2 * idx
		val_idx := key_idx + 1

		key_or_null := self.bArray[key_idx]
		val_or_node := self.bArray[val_idx]

		if key_or_null.IsNULL() {
			/* key is NULL.  This means that we have a few keys
			   that have the same (hash, shift) pair. */

			sub_node := hamt_node_assoc(ts,
				cast[PyHamtNode](val_or_node.O),
				shift+5, hash, key, val, added_leaf)
			if sub_node == nil {
				return nil
			}

			if Is(val_or_node, sub_node.value()) {
				return hamtNode(self)
			}

			ret := hamt_node_bitmap_clone(self)
			ret.bArray[val_idx] = sub_node.value()
			return hamtNode(ret)
		}

		/* key is not NULL.  This means that we have only one other
		   key in this collection that matches our hash for this shift. */

		comp_err := PyObject_RichCompareBool(ts, key, key_or_null, Py_EQ)
		if comp_err < 0 { /* exception in __eq__ */
			return nil
		}
		if comp_err == 1 { /* key == key_or_null */
			if Is(val, val_or_node) {
				/* we already have the same key/val pair; return self. */
				return hamtNode(self)
			}

			/* We're setting a new value for the key we had before.
			   Make a new bitmap node with a replaced value, and return it. */
			ret := hamt_node_bitmap_clone(self)
			ret.bArray[val_idx] = val
			return hamtNode(ret)
		}

		/* It's a new key, and it has the same index as *one* another key.
		   We have a collision.  We need to create a new node which will
		   combine the existing key and the key we're adding.

		   `hamt_node_new_bitmap_or_collision` will either create a new
		   Collision node if the keys have identical hashes, or
		   a new Bitmap node.
		*/
		sub_node := hamt_node_new_bitmap_or_collision(ts,
			shift+5,
			key_or_null, val_or_node, /* existing key/val */
			hash,
			key, val, /* new key/val */
		)
		if sub_node == nil {
			return nil
		}

		ret := hamt_node_bitmap_clone(self)
		ret.bArray[key_idx] = NULL
		ret.bArray[val_idx] = sub_node.value()

		*added_leaf = 1
		return hamtNode(ret)
	} else {
		/* There was no key before with the same (shift,hash). */

		n := uint32(bits.OnesCount32(self.bBitmap)) // _Py_popcount32

		if n >= 16 {
			/* When we have a situation where we want to store more
			   than 16 nodes at one level of the tree, we no longer
			   want to use the Bitmap node with bitmap encoding.

			   Instead we start using an Array node, which has
			   simpler (faster) implementation at the expense of
			   having preallocated 32 pointers for its keys/values
			   pairs.

			   Small hamt objects (<30 keys) usually don't have any
			   Array nodes at all.  Between ~30 and ~400 keys hamt
			   objects usually have one Array node, and usually it's
			   a root node.
			*/

			jdx := hamt_mask(hash, shift)
			/* 'jdx' is the index of where the new key should be added
			   in the new Array node we're about to create. */

			/* Create a new Array node. */
			new_node := _PyHamtNode_Array_CAST(hamt_node_array_new(int(n) + 1))

			/* Create an empty bitmap node for the next
			   hamt_node_assoc call. */
			empty := hamt_node_bitmap_new(0)

			/* Make a new bitmap node for the key/val we're adding.
			   Set that bitmap node to new-array-node[jdx]. */
			new_node.aArray[jdx] = hamt_node_assoc(ts,
				empty, shift+5, hash, key, val, added_leaf)
			if new_node.aArray[jdx] == nil {
				return nil // goto fin
			}

			/* Copy existing key/value pairs from the current Bitmap
			   node to the new Array node we've just created. */
			var i, j int
			for i, j = 0, 0; i < HAMT_ARRAY_NODE_SIZE; i++ {
				if (self.bBitmap>>i)&1 != 0 {
					/* Ensure we don't accidentally override `jdx` element
					   we set few lines above.
					*/

					if self.bArray[j].IsNULL() {
						new_node.aArray[i] = cast[PyHamtNode](self.bArray[j+1].O)
					} else {
						rehash := hamt_hash(ts, self.bArray[j])
						if rehash == -1 {
							return nil // goto fin
						}

						new_node.aArray[i] = hamt_node_assoc(ts,
							empty, shift+5,
							rehash,
							self.bArray[j],
							self.bArray[j+1],
							added_leaf)

						if new_node.aArray[i] == nil {
							return nil // goto fin
						}
					}
					j += 2
				}
			}

			/* That's it! */
			return hamtNode(new_node) // res = new_node; fin:
		} else {
			/* We have less than 16 keys at this level; let's just
			   create a new bitmap node out of this node with the
			   new key/val pair added. */

			key_idx := 2 * idx
			val_idx := key_idx + 1
			var i uint32

			*added_leaf = 1

			/* Allocate new Bitmap node which can have one more key/val
			   pair in addition to what we have already. */
			new_node := _PyHamtNode_Bitmap_CAST(hamt_node_bitmap_new(int(2 * (n + 1))))

			/* Copy all keys/values that will be before the new key/value
			   we are adding. */
			for i = 0; i < key_idx; i++ {
				new_node.bArray[i] = self.bArray[i]
			}

			/* Set the new key/value to the new Bitmap node. */
			new_node.bArray[key_idx] = key
			new_node.bArray[val_idx] = val

			/* Copy all keys/values that will be after the new key/value
			   we are adding. */
			for i = key_idx; i < uint32(len(self.bArray)); i++ {
				new_node.bArray[i+2] = self.bArray[i]
			}

			new_node.bBitmap = self.bBitmap | bit
			return hamtNode(new_node)
		}
	}
}

func hamt_node_bitmap_without(ts *ThreadState, self *PyHamtNode_Bitmap,
	shift uint32, hash int32,
	key Value,
	new_node **PyHamtNode) hamt_without_t {
	bit := hamt_bitpos(hash, shift)
	if self.bBitmap&bit == 0 {
		return W_NOT_FOUND
	}

	idx := hamt_bitindex(self.bBitmap, bit)

	key_idx := 2 * idx
	val_idx := key_idx + 1

	key_or_null := self.bArray[key_idx]
	val_or_node := self.bArray[val_idx]

	if key_or_null.IsNULL() {
		/* key == NULL means that 'value' is another tree node. */

		var sub_node *PyHamtNode

		res := hamt_node_without(ts,
			cast[PyHamtNode](val_or_node.O),
			shift+5, hash, key, &sub_node)

		switch res {
		case W_EMPTY:
			/* It's impossible for us to receive a W_EMPTY here:

			    - Array nodes are converted to Bitmap nodes when
			      we delete 16th item from them;

			    - Collision nodes are converted to Bitmap when
			      there is one item in them;

			    - Bitmap node's without() inlines single-item
			      sub-nodes.

			   So in no situation we can have a single-item
			   Bitmap child of another Bitmap node.
			*/
			panic("unreachable") // Py_UNREACHABLE()

		case W_NEWNODE:
			if IS_BITMAP_NODE(sub_node) {
				sub_tree := _PyHamtNode_Bitmap_CAST(sub_node)
				if hamt_node_bitmap_count(sub_tree) == 1 &&
					!sub_tree.bArray[0].IsNULL() {
					/* A bitmap node with one key/value pair.  Just
					   merge it into this node.

					   Note that we don't inline Bitmap nodes that
					   have a NULL key -- those nodes point to another
					   tree level, and we cannot simply move tree levels
					   up or down.
					*/

					clone := hamt_node_bitmap_clone(self)

					key := sub_tree.bArray[0]
					val := sub_tree.bArray[1]

					clone.bArray[key_idx] = key
					clone.bArray[val_idx] = val

					*new_node = hamtNode(clone)
					return W_NEWNODE
				}
			}

			clone := hamt_node_bitmap_clone(self)

			clone.bArray[val_idx] = sub_node.value() /* borrow */

			*new_node = hamtNode(clone)
			return W_NEWNODE

		case W_ERROR, W_NOT_FOUND:
			return res

		default:
			panic("unreachable") // Py_UNREACHABLE()
		}
	} else {
		/* We have a regular key/value pair */

		cmp := PyObject_RichCompareBool(ts, key_or_null, key, Py_EQ)
		if cmp < 0 {
			return W_ERROR
		}
		if cmp == 0 {
			return W_NOT_FOUND
		}

		if hamt_node_bitmap_count(self) == 1 {
			return W_EMPTY
		}

		*new_node = hamtNode(hamt_node_bitmap_clone_without(self, bit))

		return W_NEWNODE
	}
}

func hamt_node_bitmap_find(ts *ThreadState, self *PyHamtNode_Bitmap,
	shift uint32, hash int32,
	key Value, val *Value) hamt_find_t {
	/* Lookup a key in a Bitmap node. */

	bit := hamt_bitpos(hash, shift)
	var idx, key_idx, val_idx uint32
	var key_or_null, val_or_node Value
	var comp_err int

	if self.bBitmap&bit == 0 {
		return F_NOT_FOUND
	}

	idx = hamt_bitindex(self.bBitmap, bit)
	key_idx = idx * 2
	val_idx = key_idx + 1

	key_or_null = self.bArray[key_idx]
	val_or_node = self.bArray[val_idx]

	if key_or_null.IsNULL() {
		/* There are a few keys that have the same hash at the current shift
		   that match our key.  Dispatch the lookup further down the tree. */
		return hamt_node_find(ts, cast[PyHamtNode](val_or_node.O),
			shift+5, hash, key, val)
	}

	/* We have only one key -- a potential match.  Let's compare if the
	   key we are looking at is equal to the key we are looking for. */
	comp_err = PyObject_RichCompareBool(ts, key, key_or_null, Py_EQ)
	if comp_err < 0 { /* exception in __eq__ */
		return F_ERROR
	}
	if comp_err == 1 { /* key == key_or_null */
		*val = val_or_node
		return F_FOUND
	}

	return F_NOT_FOUND
}

/////////////////////////////////// Collision Node

func hamt_node_collision_new(hash int32, size int) *PyHamtNode {
	/* Create a new Collision node. */

	node := &PyHamtNode_Collision{Object: Object{ObType: &_PyHamt_CollisionNode_Type}}

	// The items NULL, and Py_SET_SIZE(node, size).
	node.cArray = make([]Value, size)
	node.cHash = hash

	return hamtNode(node)
}

func hamt_node_collision_find_index(ts *ThreadState, self *PyHamtNode_Collision, key Value,
	idx *int) hamt_find_t {
	/* Lookup `key` in the Collision node `self`.  Set the index of the
	   found key to 'idx'. */

	var el Value

	for i := 0; i < len(self.cArray); i += 2 {
		el = self.cArray[i]

		cmp := PyObject_RichCompareBool(ts, key, el, Py_EQ)
		if cmp < 0 {
			return F_ERROR
		}
		if cmp == 1 {
			*idx = i
			return F_FOUND
		}
	}

	return F_NOT_FOUND
}

func hamt_node_collision_assoc(ts *ThreadState, self *PyHamtNode_Collision,
	shift uint32, hash int32,
	key, val Value, added_leaf *int) *PyHamtNode {
	/* Set a new key to this level (currently a Collision node)
	   of the tree. */

	if hash == self.cHash {
		/* The hash of the 'key' we are adding matches the hash of
		   other keys in this Collision node. */

		key_idx := -1
		var found hamt_find_t
		var new_node *PyHamtNode_Collision
		var i int

		/* Let's try to lookup the new 'key', maybe we already have it. */
		found = hamt_node_collision_find_index(ts, self, key, &key_idx)
		switch found {
		case F_ERROR:
			/* Exception. */
			return nil

		case F_NOT_FOUND:
			/* This is a totally new key.  Clone the current node,
			   add a new key/value to the cloned node. */

			new_node = _PyHamtNode_Collision_CAST(hamt_node_collision_new(
				self.cHash, len(self.cArray)+2))

			for i = 0; i < len(self.cArray); i++ {
				new_node.cArray[i] = self.cArray[i]
			}

			new_node.cArray[i] = key
			new_node.cArray[i+1] = val

			*added_leaf = 1
			return hamtNode(new_node)

		case F_FOUND:
			/* There's a key which is equal to the key we are adding. */

			val_idx := key_idx + 1

			if Is(self.cArray[val_idx], val) {
				/* We're setting a key/value pair that's already set. */
				return hamtNode(self)
			}

			/* We need to replace old value for the key
			   with a new value.  Create a new Collision node.*/
			new_node = _PyHamtNode_Collision_CAST(hamt_node_collision_new(
				self.cHash, len(self.cArray)))

			/* Copy all elements of the old node to the new one. */
			for i = 0; i < len(self.cArray); i++ {
				new_node.cArray[i] = self.cArray[i]
			}

			/* Replace the old value with the new value for the our key. */
			new_node.cArray[val_idx] = val

			return hamtNode(new_node)

		default:
			panic("unreachable") // Py_UNREACHABLE()
		}
	} else {
		/* The hash of the new key is different from the hash that
		   all keys of this Collision node have.

		   Create a Bitmap node inplace with two children:
		   key/value pair that we're adding, and the Collision node
		   we're replacing on this tree level.
		*/

		new_node := _PyHamtNode_Bitmap_CAST(hamt_node_bitmap_new(2))
		new_node.bBitmap = hamt_bitpos(self.cHash, shift)
		new_node.bArray[1] = valueOf(self)

		assoc_res := hamt_node_bitmap_assoc(ts,
			new_node, shift, hash, key, val, added_leaf)
		return assoc_res
	}
}

func hamt_node_collision_count(node *PyHamtNode_Collision) int {
	return len(node.cArray) / 2
}

func hamt_node_collision_without(ts *ThreadState, self *PyHamtNode_Collision,
	shift uint32, hash int32,
	key Value,
	new_node **PyHamtNode) hamt_without_t {
	if hash != self.cHash {
		return W_NOT_FOUND
	}

	key_idx := -1
	found := hamt_node_collision_find_index(ts, self, key, &key_idx)

	switch found {
	case F_ERROR:
		return W_ERROR

	case F_NOT_FOUND:
		return W_NOT_FOUND

	case F_FOUND:
		new_count := hamt_node_collision_count(self) - 1

		if new_count == 0 {
			/* The node has only one key/value pair and it's for the
			   key we're trying to delete.  So a new node will be empty
			   after the removal.
			*/
			return W_EMPTY
		}

		if new_count == 1 {
			/* The node has two keys, and after deletion the
			   new Collision node would have one.  Collision nodes
			   with one key shouldn't exist, so convert it to a
			   Bitmap node.
			*/
			node := _PyHamtNode_Bitmap_CAST(hamt_node_bitmap_new(2))

			if key_idx == 0 {
				node.bArray[0] = self.cArray[2]
				node.bArray[1] = self.cArray[3]
			} else {
				node.bArray[0] = self.cArray[0]
				node.bArray[1] = self.cArray[1]
			}

			node.bBitmap = hamt_bitpos(hash, shift)

			*new_node = hamtNode(node)
			return W_NEWNODE
		}

		/* Allocate a new Collision node with capacity for one
		   less key/value pair */
		new := _PyHamtNode_Collision_CAST(hamt_node_collision_new(
			self.cHash, len(self.cArray)-2))

		/* Copy all other keys from `self` to `new` */
		var i int
		for i = 0; i < key_idx; i++ {
			new.cArray[i] = self.cArray[i]
		}
		for i = key_idx + 2; i < len(self.cArray); i++ {
			new.cArray[i-2] = self.cArray[i]
		}

		*new_node = hamtNode(new)
		return W_NEWNODE

	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

func hamt_node_collision_find(ts *ThreadState, self *PyHamtNode_Collision,
	shift uint32, hash int32,
	key Value, val *Value) hamt_find_t {
	/* Lookup `key` in the Collision node `self`.  Set the value
	   for the found key to 'val'. */

	idx := -1
	var res hamt_find_t

	res = hamt_node_collision_find_index(ts, self, key, &idx)
	if res == F_ERROR || res == F_NOT_FOUND {
		return res
	}

	*val = self.cArray[idx+1]

	return F_FOUND
}

/////////////////////////////////// Array Node

func hamt_node_array_new(count int) *PyHamtNode {
	node := &PyHamtNode_Array{Object: Object{ObType: &_PyHamt_ArrayNode_Type}}

	// The items of a_array are NULL.

	node.aCount = count

	return hamtNode(node)
}

func hamt_node_array_clone(node *PyHamtNode_Array) *PyHamtNode_Array {
	/* Create a new Array node. */
	clone := _PyHamtNode_Array_CAST(hamt_node_array_new(node.aCount))

	/* Copy all elements from the current Array node to the new one. */
	for i := 0; i < HAMT_ARRAY_NODE_SIZE; i++ {
		clone.aArray[i] = node.aArray[i]
	}

	return clone
}

func hamt_node_array_assoc(ts *ThreadState, self *PyHamtNode_Array,
	shift uint32, hash int32,
	key, val Value, added_leaf *int) *PyHamtNode {
	/* Set a new key to this level (currently a Collision node)
	   of the tree.

	   Array nodes don't store values, they can only point to
	   other nodes.  They are simple arrays of 32 BaseNode pointers/
	*/

	idx := hamt_mask(hash, shift)
	node := self.aArray[idx]
	var child_node *PyHamtNode
	var new_node *PyHamtNode_Array

	if node == nil {
		/* There's no child node for the given hash.  Create a new
		   Bitmap node for this key. */

		/* Get an empty Bitmap node to work with. */
		empty := _PyHamtNode_Bitmap_CAST(hamt_node_bitmap_new(0))

		/* Set key/val to the newly created empty Bitmap, thus
		   creating a new Bitmap node with our key/value pair. */
		child_node = hamt_node_bitmap_assoc(ts,
			empty,
			shift+5, hash, key, val, added_leaf)
		if child_node == nil {
			return nil
		}

		/* Create a new Array node. */
		new_node = _PyHamtNode_Array_CAST(hamt_node_array_new(self.aCount + 1))

		/* Copy all elements from the current Array node to the
		   new one. */
		for i := 0; i < HAMT_ARRAY_NODE_SIZE; i++ {
			new_node.aArray[i] = self.aArray[i]
		}

		new_node.aArray[idx] = child_node /* borrow */
	} else {
		/* There's a child node for the given hash.
		   Set the key to it./ */
		child_node = hamt_node_assoc(ts,
			node, shift+5, hash, key, val, added_leaf)
		if child_node == nil {
			return nil
		} else if child_node == hamtNode(self) {
			return hamtNode(self)
		}

		new_node = hamt_node_array_clone(self)

		new_node.aArray[idx] = child_node /* borrow */
	}

	return hamtNode(new_node)
}

func hamt_node_array_without(ts *ThreadState, self *PyHamtNode_Array,
	shift uint32, hash int32,
	key Value,
	new_node **PyHamtNode) hamt_without_t {
	idx := hamt_mask(hash, shift)
	node := self.aArray[idx]

	if node == nil {
		return W_NOT_FOUND
	}

	var sub_node *PyHamtNode
	res := hamt_node_without(ts,
		node,
		shift+5, hash, key, &sub_node)

	switch res {
	case W_NOT_FOUND, W_ERROR:
		return res

	case W_NEWNODE:
		/* We need to replace a node at the `idx` index.
		   Clone this node and replace.
		*/
		clone := hamt_node_array_clone(self)

		clone.aArray[idx] = sub_node /* borrow */
		*new_node = hamtNode(clone)  /* borrow */
		return W_NEWNODE

	case W_EMPTY:
		/* We need to remove a node at the `idx` index.
		   Calculate the size of the replacement Array node.
		*/
		new_count := self.aCount - 1

		if new_count == 0 {
			return W_EMPTY
		}

		if new_count >= 16 {
			/* We convert Bitmap nodes to Array nodes, when a
			   Bitmap node needs to store more than 15 key/value
			   pairs.  So we will create a new Array node if we
			   the number of key/values after deletion is still
			   greater than 15.
			*/

			new := hamt_node_array_clone(self)
			new.aCount = new_count
			new.aArray[idx] = nil // Py_CLEAR

			*new_node = hamtNode(new) /* borrow */
			return W_NEWNODE
		}

		/* New Array node would have less than 16 key/value
		   pairs.  We need to create a replacement Bitmap node. */

		bitmap_size := new_count * 2
		bitmap := uint32(0)

		new := _PyHamtNode_Bitmap_CAST(hamt_node_bitmap_new(bitmap_size))

		new_i := 0
		for i := uint32(0); i < HAMT_ARRAY_NODE_SIZE; i++ {
			if i == idx {
				/* Skip the node we are deleting. */
				continue
			}

			node := self.aArray[i]
			if node == nil {
				/* Skip any missing nodes. */
				continue
			}

			bitmap |= 1 << i

			if IS_BITMAP_NODE(node) {
				child := _PyHamtNode_Bitmap_CAST(node)

				if hamt_node_bitmap_count(child) == 1 &&
					!child.bArray[0].IsNULL() {
					/* node is a Bitmap with one key/value pair, just
					   merge it into the new Bitmap node we're building.

					   Note that we don't inline Bitmap nodes that
					   have a NULL key -- those nodes point to another
					   tree level, and we cannot simply move tree levels
					   up or down.
					*/
					key := child.bArray[0]
					val := child.bArray[1]

					new.bArray[new_i] = key
					new.bArray[new_i+1] = val
				} else {
					new.bArray[new_i] = NULL
					new.bArray[new_i+1] = node.value()
				}
			} else {
				/* Just copy the node into our new Bitmap */
				new.bArray[new_i] = NULL
				new.bArray[new_i+1] = node.value()
			}

			new_i += 2
		}

		new.bBitmap = bitmap
		*new_node = hamtNode(new) /* borrow */
		return W_NEWNODE

	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

func hamt_node_array_find(ts *ThreadState, self *PyHamtNode_Array,
	shift uint32, hash int32,
	key Value, val *Value) hamt_find_t {
	/* Lookup `key` in the Array node `self`.  Set the value
	   for the found key to 'val'. */

	idx := hamt_mask(hash, shift)
	var node *PyHamtNode

	node = self.aArray[idx]
	if node == nil {
		return F_NOT_FOUND
	}

	/* Dispatch to the generic hamt_node_find */
	return hamt_node_find(ts, node, shift+5, hash, key, val)
}

/////////////////////////////////// Node Dispatch

func hamt_node_assoc(ts *ThreadState, node *PyHamtNode,
	shift uint32, hash int32,
	key, val Value, added_leaf *int) *PyHamtNode {
	/* Set key/value to the 'node' starting with the given shift/hash.
	   Return a new node, or the same node if key/value already
	   set.

	   added_leaf will be set to 1 if key/value wasn't in the
	   tree before.

	   This method automatically dispatches to the suitable
	   hamt_node_{nodetype}_assoc method.
	*/

	if IS_BITMAP_NODE(node) {
		return hamt_node_bitmap_assoc(ts,
			_PyHamtNode_Bitmap_CAST(node),
			shift, hash, key, val, added_leaf)
	} else if IS_ARRAY_NODE(node) {
		return hamt_node_array_assoc(ts,
			_PyHamtNode_Array_CAST(node),
			shift, hash, key, val, added_leaf)
	} else {
		return hamt_node_collision_assoc(ts,
			_PyHamtNode_Collision_CAST(node),
			shift, hash, key, val, added_leaf)
	}
}

func hamt_node_without(ts *ThreadState, node *PyHamtNode,
	shift uint32, hash int32,
	key Value,
	new_node **PyHamtNode) hamt_without_t {
	if IS_BITMAP_NODE(node) {
		return hamt_node_bitmap_without(ts,
			_PyHamtNode_Bitmap_CAST(node),
			shift, hash, key,
			new_node)
	} else if IS_ARRAY_NODE(node) {
		return hamt_node_array_without(ts,
			_PyHamtNode_Array_CAST(node),
			shift, hash, key,
			new_node)
	} else {
		return hamt_node_collision_without(ts,
			_PyHamtNode_Collision_CAST(node),
			shift, hash, key,
			new_node)
	}
}

func hamt_node_find(ts *ThreadState, node *PyHamtNode,
	shift uint32, hash int32,
	key Value, val *Value) hamt_find_t {
	/* Find the key in the node starting with the given shift/hash.

	   If a value is found, the result will be set to F_FOUND, and
	   *val will point to the found value object.

	   If a value wasn't found, the result will be set to F_NOT_FOUND.

	   If an exception occurs during the call, the result will be F_ERROR.

	   This method automatically dispatches to the suitable
	   hamt_node_{nodetype}_find method.
	*/

	if IS_BITMAP_NODE(node) {
		return hamt_node_bitmap_find(ts,
			_PyHamtNode_Bitmap_CAST(node),
			shift, hash, key, val)

	} else if IS_ARRAY_NODE(node) {
		return hamt_node_array_find(ts,
			_PyHamtNode_Array_CAST(node),
			shift, hash, key, val)
	} else {
		return hamt_node_collision_find(ts,
			_PyHamtNode_Collision_CAST(node),
			shift, hash, key, val)
	}
}

/////////////////////////////////// Iterators: Machinery

func hamt_iterator_init(iter *PyHamtIteratorState, root *PyHamtNode) {
	for i := 0; i < _Py_HAMT_MAX_TREE_DEPTH; i++ {
		iter.iNodes[i] = nil
		iter.iPos[i] = 0
	}

	iter.iLevel = 0

	/* Note: we don't incref/decref nodes in i_nodes. */
	iter.iNodes[0] = root
}

func hamt_iterator_bitmap_next(iter *PyHamtIteratorState,
	key, val *Value) hamt_iter_t {
	level := iter.iLevel

	node := _PyHamtNode_Bitmap_CAST(iter.iNodes[level])
	pos := iter.iPos[level]

	if pos+1 >= len(node.bArray) {
		iter.iLevel--
		return hamt_iterator_next(iter, key, val)
	}

	if node.bArray[pos].IsNULL() {
		iter.iPos[level] = pos + 2

		next_level := level + 1
		iter.iLevel = next_level
		iter.iPos[next_level] = 0
		iter.iNodes[next_level] = cast[PyHamtNode](node.bArray[pos+1].O)

		return hamt_iterator_next(iter, key, val)
	}

	*key = node.bArray[pos]
	*val = node.bArray[pos+1]
	iter.iPos[level] = pos + 2
	return I_ITEM
}

func hamt_iterator_collision_next(iter *PyHamtIteratorState,
	key, val *Value) hamt_iter_t {
	level := iter.iLevel

	node := _PyHamtNode_Collision_CAST(iter.iNodes[level])
	pos := iter.iPos[level]

	if pos+1 >= len(node.cArray) {
		iter.iLevel--
		return hamt_iterator_next(iter, key, val)
	}

	*key = node.cArray[pos]
	*val = node.cArray[pos+1]
	iter.iPos[level] = pos + 2
	return I_ITEM
}

func hamt_iterator_array_next(iter *PyHamtIteratorState,
	key, val *Value) hamt_iter_t {
	level := iter.iLevel

	node := _PyHamtNode_Array_CAST(iter.iNodes[level])
	pos := iter.iPos[level]

	if pos >= HAMT_ARRAY_NODE_SIZE {
		iter.iLevel--
		return hamt_iterator_next(iter, key, val)
	}

	for i := pos; i < HAMT_ARRAY_NODE_SIZE; i++ {
		if node.aArray[i] != nil {
			iter.iPos[level] = i + 1

			next_level := level + 1
			iter.iPos[next_level] = 0
			iter.iNodes[next_level] = node.aArray[i]
			iter.iLevel = next_level

			return hamt_iterator_next(iter, key, val)
		}
	}

	iter.iLevel--
	return hamt_iterator_next(iter, key, val)
}

func hamt_iterator_next(iter *PyHamtIteratorState, key, val *Value) hamt_iter_t {
	if iter.iLevel < 0 {
		return I_END
	}

	current := iter.iNodes[iter.iLevel]

	if IS_BITMAP_NODE(current) {
		return hamt_iterator_bitmap_next(iter, key, val)
	} else if IS_ARRAY_NODE(current) {
		return hamt_iterator_array_next(iter, key, val)
	} else {
		return hamt_iterator_collision_next(iter, key, val)
	}
}

/////////////////////////////////// HAMT high-level functions

// _PyHamt_Assoc returns a new collection based on "o", but with an
// additional key/val pair.
func _PyHamt_Assoc(ts *ThreadState, o *PyHamtObject, key, val Value) *PyHamtObject {
	var key_hash int32
	added_leaf := 0
	var new_root *PyHamtNode
	var new_o *PyHamtObject

	key_hash = hamt_hash(ts, key)
	if key_hash == -1 {
		return nil
	}

	new_root = hamt_node_assoc(ts,
		o.hRoot,
		0, key_hash, key, val, &added_leaf)
	if new_root == nil {
		return nil
	}

	if new_root == o.hRoot {
		return o
	}

	new_o = hamt_alloc()

	new_o.hRoot = new_root /* borrow */
	if added_leaf != 0 {
		new_o.hCount = o.hCount + 1
	} else {
		new_o.hCount = o.hCount
	}

	return new_o
}

// _PyHamt_Without returns a new collection based on "o", but without
// "key".
func _PyHamt_Without(ts *ThreadState, o *PyHamtObject, key Value) *PyHamtObject {
	key_hash := hamt_hash(ts, key)
	if key_hash == -1 {
		return nil
	}

	var new_root *PyHamtNode

	res := hamt_node_without(ts,
		o.hRoot,
		0, key_hash, key,
		&new_root)

	switch res {
	case W_ERROR:
		return nil
	case W_EMPTY:
		return _PyHamt_New(ts)
	case W_NOT_FOUND:
		return o
	case W_NEWNODE:
		new_o := hamt_alloc()

		new_o.hRoot = new_root /* borrow */
		new_o.hCount = o.hCount - 1
		return new_o
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

func hamt_find(ts *ThreadState, o *PyHamtObject, key Value, val *Value) hamt_find_t {
	if o.hCount == 0 {
		return F_NOT_FOUND
	}

	key_hash := hamt_hash(ts, key)
	if key_hash == -1 {
		return F_ERROR
	}

	return hamt_node_find(ts, o.hRoot, 0, key_hash, key, val)
}

// _PyHamt_Find finds "key" in the "o" collection.
//
// Return:
//   - -1: An error occurred.
//   - 0: "key" wasn't found in "o".
//   - 1: "key" is in "o"; "*val" is set to its value (a borrowed ref).
func _PyHamt_Find(ts *ThreadState, o *PyHamtObject, key Value, val *Value) int {
	res := hamt_find(ts, o, key, val)
	switch res {
	case F_ERROR:
		return -1
	case F_NOT_FOUND:
		return 0
	case F_FOUND:
		return 1
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

// _PyHamt_Eq checks if "v" is equal to "w".
//
// Return:
//   - 0: v != w
//   - 1: v == w
//   - -1: An error occurred.
func _PyHamt_Eq(ts *ThreadState, v, w *PyHamtObject) int {
	if v == w {
		return 1
	}

	if v.hCount != w.hCount {
		return 0
	}

	res := 1
	var iter PyHamtIteratorState
	var iter_res hamt_iter_t
	var find_res hamt_find_t
	var v_key, v_val, w_val Value

	hamt_iterator_init(&iter, v.hRoot)

	for {
		iter_res = hamt_iterator_next(&iter, &v_key, &v_val)
		if iter_res == I_ITEM {
			find_res = hamt_find(ts, w, v_key, &w_val)
			switch find_res {
			case F_ERROR:
				res = -1
				goto done

			case F_NOT_FOUND:
				res = 0
				goto done

			case F_FOUND:
				cmp := PyObject_RichCompareBool(ts, v_val, w_val, Py_EQ)
				if cmp < 0 {
					res = -1
					goto done
				}
				if cmp == 0 {
					res = 0
					goto done
				}
			}
		}
		if iter_res == I_END {
			break
		}
	}

done:
	return res
}

// _PyHamt_Len returns the size of "o"; equivalent of "len(o)".
func _PyHamt_Len(o *PyHamtObject) int {
	return o.hCount
}

func hamt_alloc() *PyHamtObject {
	o := &PyHamtObject{Object: Object{ObType: &_PyHamt_Type}}
	o.hCount = 0
	o.hRoot = nil
	o.hWeakreflist = nil
	return o
}

// _empty_hamt is the empty hamt of the interpreter of ts:
// _Py_INTERP_SINGLETON(_PyInterpreterState_GET(), hamt_empty).
// orochi: made on its first use (see the top of the file).
func _empty_hamt(ts *ThreadState) *PyHamtObject {
	st := contextInterpState(ts.interp)
	if st.hamtEmpty == nil {
		// _PyInterpreterState_INIT of Include/internal/pycore_runtime_init.h.
		st.hamtEmpty = &PyHamtObject{
			Object: Object{ObType: &_PyHamt_Type},
			hRoot:  hamtNode(&hamt_bitmap_node_empty),
		}
	}
	return st.hamtEmpty
}

// _PyHamt_New creates a new HAMT immutable mapping.
func _PyHamt_New(ts *ThreadState) *PyHamtObject {
	/* HAMT is an immutable object so we can easily cache an
	   empty instance. */
	return _empty_hamt(ts)
}

/////////////////////////////////// Iterators: Shared Iterator Implementation

func hamt_baseiter_tp_iternext(ts *ThreadState, op Value) Value {
	it := cast[PyHamtIterator](op.O)
	var key, val Value
	res := hamt_iterator_next(&it.hiIter, &key, &val)

	switch res {
	case I_END:
		PyErr_SetNone(ts, PyExc_StopIteration)
		return NULL

	case I_ITEM:
		return it.hiYield(ts, key, val)

	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

func hamt_baseiter_tp_len(ts *ThreadState, op Value) int {
	it := cast[PyHamtIterator](op.O)
	return it.hiObj.hCount
}

var PyHamtIterator_as_mapping = PyMappingMethods{
	MpLength: hamt_baseiter_tp_len,
}

func hamt_baseiter_new(typ *TypeObject, yield binaryfunc, o *PyHamtObject) Value {
	it := &PyHamtIterator{Object: Object{ObType: typ}}

	it.hiObj = o
	it.hiYield = yield

	hamt_iterator_init(&it.hiIter, o.hRoot)

	return valueOf(it)
}

var hamtIterator_slots = TypeSlots{
	PyMappingMethods: PyHamtIterator_as_mapping,
	shared:           true,
}

// ITERATOR_TYPE_SHARED_SLOTS returns the iterator type name with the
// slots that the three iterator types share.
func ITERATOR_TYPE_SHARED_SLOTS(name string) TypeObject {
	return TypeObject{
		TpName:      name,
		TpBasicsize: 168, // sizeof(PyHamtIterator)
		TpItemsize:  0,
		TypeSlots:   &hamtIterator_slots,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  hamt_baseiter_tp_iternext,
		layout:      layoutOf[PyHamtIterator](0),
	}
}

/////////////////////////////////// _PyHamtItems_Type

func init() {
	_PyHamtItems_Type = ITERATOR_TYPE_SHARED_SLOTS("items")
	registerStaticType(&_PyHamtItems_Type)
}

func hamt_iter_yield_items(ts *ThreadState, key, val Value) Value {
	return PyTuple_Pack(key, val)
}

// _PyHamt_NewIterItems returns a Items iterator over "o".
func _PyHamt_NewIterItems(o *PyHamtObject) Value {
	return hamt_baseiter_new(
		&_PyHamtItems_Type, hamt_iter_yield_items, o)
}

/////////////////////////////////// _PyHamtKeys_Type

func init() {
	_PyHamtKeys_Type = ITERATOR_TYPE_SHARED_SLOTS("keys")
	registerStaticType(&_PyHamtKeys_Type)
}

func hamt_iter_yield_keys(ts *ThreadState, key, val Value) Value {
	return key
}

// _PyHamt_NewIterKeys returns a Keys iterator over "o".
func _PyHamt_NewIterKeys(o *PyHamtObject) Value {
	return hamt_baseiter_new(
		&_PyHamtKeys_Type, hamt_iter_yield_keys, o)
}

/////////////////////////////////// _PyHamtValues_Type

func init() {
	_PyHamtValues_Type = ITERATOR_TYPE_SHARED_SLOTS("values")
	registerStaticType(&_PyHamtValues_Type)
}

func hamt_iter_yield_values(ts *ThreadState, key, val Value) Value {
	return val
}

// _PyHamt_NewIterValues returns a Values iterator over "o".
func _PyHamt_NewIterValues(o *PyHamtObject) Value {
	return hamt_baseiter_new(
		&_PyHamtValues_Type, hamt_iter_yield_values, o)
}

/////////////////////////////////// _PyHamt_Type

func _PyHamtObject_CAST(op Value) *PyHamtObject { return cast[PyHamtObject](op.O) }

func hamt_tp_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	return valueOf(_PyHamt_New(ts))
}

func hamt_tp_richcompare(ts *ThreadState, v, w Value, op int) Value {
	if !PyHamt_Check(v) || !PyHamt_Check(w) || (op != Py_EQ && op != Py_NE) {
		return Py_NotImplemented
	}

	res := _PyHamt_Eq(ts, _PyHamtObject_CAST(v), _PyHamtObject_CAST(w))
	if res < 0 {
		return NULL
	}

	if op == Py_NE {
		res = b2i(res == 0)
	}

	if res != 0 {
		return Py_True
	} else {
		return Py_False
	}
}

func hamt_tp_contains(ts *ThreadState, op, key Value) int {
	var val Value
	self := _PyHamtObject_CAST(op)
	return _PyHamt_Find(ts, self, key, &val)
}

func hamt_tp_subscript(ts *ThreadState, op, key Value) Value {
	var val Value
	self := _PyHamtObject_CAST(op)
	res := hamt_find(ts, self, key, &val)
	switch res {
	case F_ERROR:
		return NULL
	case F_FOUND:
		return val
	case F_NOT_FOUND:
		PyErr_SetObject(ts, PyExc_KeyError, key)
		return NULL
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

func hamt_tp_len(ts *ThreadState, op Value) int {
	self := _PyHamtObject_CAST(op)
	return _PyHamt_Len(self)
}

func hamt_tp_iter(ts *ThreadState, op Value) Value {
	self := _PyHamtObject_CAST(op)
	return _PyHamt_NewIterKeys(self)
}

func hamt_py_set(ts *ThreadState, op Value, args *TupleObject) Value {
	var key, val Value

	if !PyArg_UnpackTuple(ts, args, "set", 2, 2, &key, &val) {
		return NULL
	}

	self := _PyHamtObject_CAST(op)
	return valueOf(_PyHamt_Assoc(ts, self, key, val))
}

func hamt_py_get(ts *ThreadState, op Value, args *TupleObject) Value {
	var key, def Value

	if !PyArg_UnpackTuple(ts, args, "get", 1, 2, &key, &def) {
		return NULL
	}

	var val Value
	self := _PyHamtObject_CAST(op)
	res := hamt_find(ts, self, key, &val)
	switch res {
	case F_ERROR:
		return NULL
	case F_FOUND:
		return val
	case F_NOT_FOUND:
		if def.IsNULL() {
			return Py_None
		}
		return def
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

func hamt_py_delete(ts *ThreadState, op, key Value) Value {
	self := _PyHamtObject_CAST(op)
	return valueOf(_PyHamt_Without(ts, self, key))
}

func hamt_py_items(ts *ThreadState, op Value) Value {
	self := _PyHamtObject_CAST(op)
	return _PyHamt_NewIterItems(self)
}

func hamt_py_values(ts *ThreadState, op Value) Value {
	self := _PyHamtObject_CAST(op)
	return _PyHamt_NewIterValues(self)
}

func hamt_py_keys(ts *ThreadState, op Value) Value {
	self := _PyHamtObject_CAST(op)
	return _PyHamt_NewIterKeys(self)
}

var PyHamt_methods = []PyMethodDef{
	{MlName: "set", MlMeth: methVarargs(hamt_py_set), MlFlags: METH_VARARGS},
	{MlName: "get", MlMeth: methVarargs(hamt_py_get), MlFlags: METH_VARARGS},
	{MlName: "delete", MlMeth: methO(hamt_py_delete), MlFlags: METH_O},
	{MlName: "items", MlMeth: methNoargs(hamt_py_items), MlFlags: METH_NOARGS},
	{MlName: "keys", MlMeth: methNoargs(hamt_py_keys), MlFlags: METH_NOARGS},
	{MlName: "values", MlMeth: methNoargs(hamt_py_values), MlFlags: METH_NOARGS},
}

var PyHamt_as_sequence = PySequenceMethods{
	SqContains: hamt_tp_contains,
}

var PyHamt_as_mapping = PyMappingMethods{
	MpLength:    hamt_tp_len,
	MpSubscript: hamt_tp_subscript,
}

var hamt_slots = TypeSlots{
	PyMappingMethods:  PyHamt_as_mapping,
	PySequenceMethods: PyHamt_as_sequence,
}

func init() {
	_PyHamt_Type = TypeObject{
		TpName:           "hamt",
		TpBasicsize:      40, // sizeof(PyHamtObject)
		TpMethods:        PyHamt_methods,
		TypeSlots:        &hamt_slots,
		TpIter:           hamt_tp_iter,
		TpGetattro:       PyObject_GenericGetAttr,
		TpFlags:          Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpRichcompare:    hamt_tp_richcompare,
		TpNew:            hamt_tp_new,
		TpWeaklistoffset: 24, // offsetof(PyHamtObject, h_weakreflist)
		TpHash:           PyObject_HashNotImplemented,
		layout:           layoutOfWeak(0, func(o *PyHamtObject) **weakrefList { return &o.hWeakreflist }),
	}
	registerStaticType(&_PyHamt_Type)
}

/////////////////////////////////// Tree Node Types

func init() {
	_PyHamt_ArrayNode_Type = TypeObject{
		TpName:      "hamt_array_node",
		TpBasicsize: 280, // sizeof(PyHamtNode_Array)
		TpItemsize:  0,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpHash:      PyObject_HashNotImplemented,
		layout:      layoutOf[PyHamtNode_Array](0),
	}

	_PyHamt_BitmapNode_Type = TypeObject{
		TpName:      "hamt_bitmap_node",
		TpBasicsize: 32, // sizeof(PyHamtNode_Bitmap) - sizeof(PyObject *)
		TpItemsize:  8,  // sizeof(PyObject *)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpHash:      PyObject_HashNotImplemented,
		layout:      layoutOf[PyHamtNode_Bitmap](0),
	}

	_PyHamt_CollisionNode_Type = TypeObject{
		TpName:      "hamt_collision_node",
		TpBasicsize: 32, // sizeof(PyHamtNode_Collision) - sizeof(PyObject *)
		TpItemsize:  8,  // sizeof(PyObject *)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpHash:      PyObject_HashNotImplemented,
		layout:      layoutOf[PyHamtNode_Collision](0),
	}

	registerStaticType(&_PyHamt_ArrayNode_Type)
	registerStaticType(&_PyHamt_BitmapNode_Type)
	registerStaticType(&_PyHamt_CollisionNode_Type)
}
