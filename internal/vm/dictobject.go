// Translates Objects/dictobject.c and Objects/clinic/dictobject.c.h of
// CPython 3.15.3, with the dict parts of Include/dictobject.h,
// Include/cpython/dictobject.h and Include/internal/pycore_dict.h: dict,
// its compact table, its iterators and its views.
//
// orochi: left out are
//   - split tables (keys shared by the instances of a class, PyDictValues,
//     inline values and managed dicts): instances keep their __dict__ in an
//     ordinary dict (_PyObject_GetDictPtr in object.go), so ma_values is
//     always NULL and every _PyDict_HasSplitTable branch disappears, as do
//     _PyDict_NewKeysForClass, _PyObject_InitInlineValues,
//     _PyObject_MaterializeManagedDict, _PyObject_StoreInstanceAttribute,
//     _PyObject_SetManagedDict,
//     PyObject_ClearManagedDict, _PyDict_DetachFromObject,
//     _PyObject_ManagedDictValidityCheck and _PyDictKeys_StringLookupSplit;
//   - the free-threaded build (Py_GIL_DISABLED): the _threadsafe lookups are
//     _Py_dict_lookup, and critical sections, atomics, QSBR and
//     _PyDict_EnablePerThreadRefcounting disappear;
//   - dict watchers (PyDict_Watch, PyDict_AddWatcher, _PyDict_NotifyEvent,
//     ...) and key versions live on DictObject as maVersion
//     for the per-instruction caches (DESIGN.md); dict watchers
//     (PyDict_Watch, PyDict_AddWatcher, _PyDict_NotifyEvent, ...) serve C
//     extensions, which orochi does not have;
//   - reference counts, freelists, GC traversal and deallocation, the debug
//     checks (_PyDict_CheckConsistency, _PyDict_DebugMallocStats), the
//     _Py_Identifier variants (_PyDict_GetItemIdWithError, _PyDict_SetItemId,
//     _PyDict_DelItemId, _PyDict_ContainsId) and the _PyStackRef ones
//     (_PyDict_LoadGlobalStackRef, _PyDict_GetMethodStackRef);
//   - _PyDict_LoadBuiltinsFromGlobals (funcobject.go), PyObject_GenericGetDict
//     and _PyObjectDict_SetItem (object.go), which other files translate.
//
// Functions of the C file that take the PyInterpreterState (for freelists
// and watchers) take the thread state instead when they can raise, and
// nothing when they cannot.

package vm

import (
	"math"
	"math/bits"
	"unicode/utf8"
	"unsafe"
	"weak"
)

/* The distribution includes a separate file, Objects/dictnotes.txt,
   describing explorations into dictionary design and optimization.
   It covers typical dictionary use patterns, the parameters for
   tuning dictionaries, and several ideas for possible optimizations.
*/

/* PyDictKeysObject

This implements the dictionary's hashtable.

As of Python 3.6, this is compact and ordered. Basic idea is described here:
* https://mail.python.org/pipermail/python-dev/2012-December/123028.html
* https://morepypy.blogspot.com/2015/01/faster-more-memory-efficient-and-more.html

layout:

+---------------------+
| dk_refcnt           |
| dk_log2_size        |
| dk_log2_index_bytes |
| dk_kind             |
| dk_version          |
| dk_usable           |
| dk_nentries         |
+---------------------+
| dk_indices[]        |
|                     |
+---------------------+
| dk_entries[]        |
|                     |
+---------------------+

dk_indices is actual hashtable.  It holds index in entries, or DKIX_EMPTY(-1)
or DKIX_DUMMY(-2).
Size of indices is dk_size.  Type of each index in indices varies with dk_size:

* int8  for          dk_size <= 128
* int16 for 256   <= dk_size <= 2**15
* int32 for 2**16 <= dk_size <= 2**31
* int64 for 2**32 <= dk_size

dk_entries is array of PyDictKeyEntry when dk_kind == DICT_KEYS_GENERAL or
PyDictUnicodeEntry otherwise. Its length is USABLE_FRACTION(dk_size).

NOTE: Since negative value is used for DKIX_EMPTY and DKIX_DUMMY, type of
dk_indices entry is signed integer and int16 is used for table which
dk_size == 256.
*/

/*
The DictObject can be in one of two forms.

Either:
  A combined table:
    ma_values == NULL, dk_refcnt == 1.
    Values are stored in the me_value field of the PyDictKeyEntry.
Or:
  A split table:
    ma_values != NULL, dk_refcnt >= 1
    Values are stored in the ma_values array.
    Only string (unicode) keys are allowed.

(orochi: only combined tables.)

There are four kinds of slots in the table (slot is index, and
DK_ENTRIES(keys)[index] if index >= 0):

1. Unused.  index == DKIX_EMPTY
   Does not hold an active (key, value) pair now and never did.  Unused can
   transition to Active upon key insertion.  This is each slot's initial state.

2. Active.  index >= 0, me_key != NULL and me_value != NULL
   Holds an active (key, value) pair.  Active can transition to Dummy or
   Pending upon key deletion (for combined and split tables respectively).
   This is the only case in which me_value != NULL.

3. Dummy.  index == DKIX_DUMMY  (combined only)
   Previously held an active (key, value) pair, but that was deleted and an
   active pair has not yet overwritten the slot.  Dummy can transition to
   Active upon key insertion.  Dummy slots cannot be made Unused again
   else the probe sequence in case of collision would have no way to know
   they were once active.
   In free-threaded builds dummy slots are not re-used to allow lock-free
   lookups to proceed safely.

4. Pending. index >= 0, key != NULL, and value == NULL  (split only)
   Not yet inserted in split-table.
*/

/*
Preserving insertion order

It's simple for combined table.  Since dk_entries is mostly append only, we can
get insertion order by just iterating dk_entries.

One exception is .popitem().  It removes last item in dk_entries and decrement
dk_nentries to achieve amortized O(1).  Since there are DKIX_DUMMY remains in
dk_indices, we can't increment dk_usable even though dk_nentries is
decremented.
*/

/* PyDict_MINSIZE is the starting size for any new dict.
 * 8 allows dicts with no more than 5 active entries; experiments suggested
 * this suffices for the majority of dicts (consisting mostly of usually-small
 * dicts created to pass keyword arguments).
 * Making this 8, rather than 4 reduces the number of resizes for most
 * dictionaries, without any significant extra memory use.
 */
const (
	PyDict_LOG_MINSIZE = 3
	PyDict_MINSIZE     = 8
)

// DictObject is PyDictObject. orochi: no _ma_watcher_tag (its one watch is
// a bit of maVersion, dictLazyWatch) and no ma_values (no split tables).
// maVersion is the key-set version that the per-instruction global and
// builtin caches validate (DESIGN.md's counterpart of CPython's
// dk_version). Replacing the value of a key already present does not
// change it: such a replacement cannot make a previously absent global
// name visible. maOwner is orochi's: it is set on the dict of a type
// (typeDictOwner).
type DictObject struct {
	Object
	/* Number of items in the dictionary */
	maUsed    int
	maVersion uint64
	maKeys    *PyDictKeysObject
	maOwner   *typeDictOwner
}

// dictLazyWatch is the bit of maVersion that is orochi's counterpart of the
// dict watch of CPython's module_dict_watcher (track_module's PyDict_Watch):
// an instruction cache holds or may hold an entry of this dict (it is a
// module dict, or a cache was filled against it as frame globals or
// builtins). A lazy import object written over an existing entry of a
// watched dict moves the dict to a copy of its keys table
// (dictLazyStoreInvalidate), which no cache's guard survives: a cached load
// never returns the placeholder. C keeps its watcher bits in the low bits
// of _ma_watcher_tag, below the mutation counter; so the bit is the low bit
// of maVersion, and the key-set version counts above it
// (dictVersionIncrement). The watch changes the version: a cache that
// recorded it before misses once.
const (
	dictLazyWatch        uint64 = 1 << 0
	dictVersionIncrement uint64 = 1 << 1
)

// dictWatchLazy watches mp for lazy import objects (dictLazyWatch).
func dictWatchLazy(mp *DictObject) { mp.maVersion |= dictLazyWatch }

// typeDictOwner is what the dict of a type knows of the type. orochi: the
// attribute caches borrow what they find in the dicts of types while the
// type's version holds (inlineCache), so a change of such a dict by any
// path (a dict reached through gc.get_referents or a __classdict__ cell,
// _abc_init's pop, Go code) first ends the version that vouches for what
// the change drops or shadows (typeDictWrite). CPython calls
// PyType_Modified only where it changes the dict through the type, and its
// caches keep stale borrowed values otherwise.
type typeDictOwner struct {
	// heap is the heap type of the dict: its version and those of its
	// subclasses end before the change.
	heap weak.Pointer[TypeObject]
	// kept is set for an interpreter's dict of a static type
	// (staticDictOf), whose version all the interpreters share: no
	// interpreter may change it while others read it, so the version
	// holds, and the dict instead keeps every value it held before a
	// change. The caches then see the old values, as CPython's do after
	// such a change, but never freed memory. Only this interpreter changes
	// the dict, under its lock.
	kept map[*Object]struct{}
	// watch is set for a dict with names that compiled code depends on
	// (aot_closure.go), which need not be the dict of a type: a module's,
	// or that of the builtins.
	watch *aotDictWatch
}

// setHeapTypeDict makes mp the dict of the heap type t for typeDictWrite.
func setHeapTypeDict(t *TypeObject, mp *DictObject) {
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
		mp.maOwner = &typeDictOwner{heap: weak.Make(t)}
	}
}

// typeDictWrite is called before every change of mp that adds, replaces
// or removes a value, with no Python code between it and the change.
func typeDictWrite(mp *DictObject) {
	if mp.maOwner != nil {
		typeDictChanged(mp)
	}
}

// typeDictWriteKey is typeDictWrite for a change of the value of key alone,
// from old (NULL: mp does not have key) to value (NULL: it is deleted).
func typeDictWriteKey(mp *DictObject, key, old, value Value) {
	if mp.maOwner != nil {
		typeDictKeyChanged(mp, key, old, value)
	}
}

// typeDictKeyChanged is typeDictWriteKey for a dict with an owner.
func typeDictKeyChanged(mp *DictObject, key, old, value Value) {
	if w := mp.maOwner.watch; w != nil && w.concerns(key, old, value) {
		w.env.changed()
	}
	typeDictModified(mp.maOwner, mp)
}

// typeDictMoved is called after the entries of mp moved to another table:
// compiled code that reads a variable holds its entry.
func typeDictMoved(mp *DictObject) {
	if o := mp.maOwner; o != nil && o.watch != nil {
		o.watch.env.changed()
	}
}

// typeDictChanged is typeDictWrite for a dict with an owner, any of whose
// values may change.
func typeDictChanged(mp *DictObject) {
	if w := mp.maOwner.watch; w != nil {
		w.env.changed()
	}
	typeDictModified(mp.maOwner, mp)
}

// typeDictModified is typeDictWrite for the dict mp of a type, whose owner is
// o: what type_modified_unlocked does for a heap type, before the change; for
// an interpreter's dict of a static type, it keeps the values.
func typeDictModified(o *typeDictOwner, mp *DictObject) {
	if o.kept != nil {
		dk := mp.maKeys
		for i := 0; i < int(dk.dkNentries); i++ {
			if v := dk.slot(i).meValue; v.O != nil {
				o.kept[v.O] = struct{}{}
			}
		}
		return
	}
	if t := o.heap.Value(); t != nil {
		heapTypeModified(t)
	}
}

// heapTypeModified is type_modified_unlocked for a heap type, which needs
// no thread state: the subclasses of a heap type are heap types.
func heapTypeModified(t *TypeObject) {
	if t.TpVersionTag == 0 {
		return
	}
	if len(t.tpSubclasses) == 0 {
		t.invalidate()
		return
	}
	for todo := []*TypeObject{t}; len(todo) != 0; {
		t := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if t.TpVersionTag == 0 {
			continue
		}
		for _, r := range t.tpSubclasses {
			if s := r.Value(); s != nil {
				todo = append(todo, s)
			}
		}
		t.invalidate()
	}
}

// FrozenDictObject is PyFrozenDictObject: the frozendict object, a dict
// object plus the hash cached by frozendict_hash. The embedded DictObject
// comes first, as in C, so that every operation on the dict storage casts
// the object the same way for both types.
type FrozenDictObject struct {
	DictObject
	maHash Py_hash_t
}

// asFrozenDict is _PyFrozenDict_CAST.
func asFrozenDict(v Value) *FrozenDictObject { return cast[FrozenDictObject](v.O) }

// noteDictMutation records a key-set mutation of mp for the inline caches.
// Every successful insertion, deletion and clear passes through one of the
// calls below (bulk copies note their mutation at the copy), and so does
// every replacement of the keys object of a dict that has one: dictresize,
// insert_to_emptydict, clear and dict_merge's clone. The caches of a
// builtin name hold a pointer into the entries of the keys object and
// validate only the versions, so no keys object may be replaced without a
// bump. (new_dict and dict_new give a new dict its first keys object: no
// cache can hold an entry of it.)
func noteDictMutation(mp *DictObject) { mp.maVersion += dictVersionIncrement }

// PyDictUnicodeEntry is an entry of a table of str keys. orochi: an exact str
// refers to its object and has its hash in it, so that the address is all there
// is to a key.
//
// It is also the part of a PyDictKeyEntry that follows the hash. Code that has
// the address of one, whatever the table, reads the value in the same way, and
// the object of the key.
type PyDictUnicodeEntry struct {
	meKey   *Object
	meValue Value /* This field is only meaningful for combined tables */
}

// PyDictKeyEntry is an entry of a general table.
type PyDictKeyEntry struct {
	/* Cached hash code of me_key. */
	meHash uint64 // orochi: the N of the tableKey, which is not always the hash
	PyDictUnicodeEntry
}

// key returns the key of an entry of a table of str keys, or NULL when the entry
// was deleted.
func (e *PyDictUnicodeEntry) key() Value { return Value{O: e.meKey} }

// str returns the key, which must be a str.
func (e *PyDictUnicodeEntry) str() *StrObject { return (*StrObject)(unsafe.Pointer(e.meKey)) }

// tableKey returns the key with its hash.
func (e *PyDictKeyEntry) tableKey() tableKey { return tableKey{N: e.meHash, O: e.meKey} }

// setKey makes k the key of e.
func (e *PyDictKeyEntry) setKey(k tableKey) { e.meHash, e.meKey = k.N, k.O }

// key returns the key of an entry of a general table, or NULL when the entry was
// deleted.
func (e *PyDictKeyEntry) key() Value { return e.tableKey().value() }

// DictKeysKind is the kind of the keys of a table.
type DictKeysKind uint8

const (
	DICT_KEYS_GENERAL DictKeysKind = 0
	DICT_KEYS_UNICODE DictKeysKind = 1
	DICT_KEYS_SPLIT   DictKeysKind = 2
)

// PyDictKeysObject is struct _dictkeysobject. orochi: no dk_refcnt (the
// only keys object a dict does not own alone is Py_EMPTY_KEYS, which is
// compared by address), no dk_mutex and no dk_version; C's dk_indices, a
// char array read as int8, int16, int32 or int64 by dk_log2_size, and
// dk_entries, which follows it in C, are addresses. The counts have 32 bits,
// which is enough for 2**dictMaxLog2Size slots.
type PyDictKeysObject struct {
	/* Size of the hash table (dk_indices). It must be a power of 2. */
	dkLog2Size uint8

	/* Size of the hash table (dk_indices) by bytes. */
	dkLog2IndexBytes uint8

	/* Kind of keys */
	dkKind DictKeysKind

	/* Number of usable entries in dk_entries. */
	dkUsable uint32

	/* Number of used entries in dk_entries. */
	dkNentries uint32

	// dkRoom is the number of entries at dkEntries: USABLE_FRACTION(dk_size), or
	// less for a table that new_keys_room made. dkNentries is never more.
	dkRoom uint32

	/* Actual hash table of dk_size entries. It holds indices in dk_entries,
	   or DKIX_EMPTY(-1) or DKIX_DUMMY(-2).

	   Indices must be: 0 <= indice < USABLE_FRACTION(dk_size).

	   The size in bytes of an indice depends on dk_size:

	   - 1 byte if dk_size <= 0xff (char*)
	   - 2 bytes if dk_size <= 0xffff (int16_t*)
	   - 4 bytes if dk_size <= 0xffffffff (int32_t*)
	   - 8 bytes otherwise (int64_t*)

	   Dynamically sized, SIZEOF_VOID_P is minimum. */
	// orochi: the address of the first index. The indices are 1<<dkLog2Size, of the
	// width that dkLog2Size gives (indicesOf), and hold no pointers.
	dkIndices unsafe.Pointer

	/* "PyDictKeyEntry or PyDictUnicodeEntry dk_entries[USABLE_FRACTION(DK_SIZE(dk))];" */
	// orochi: the address of the first entry, never nil (DK_ENTRIES,
	// DK_UNICODE_ENTRIES).
	dkEntries unsafe.Pointer
}

// dictMaxLog2Size is the log2 of the size of the largest hash table: dkRoom
// could not count the entries of one of twice the size.
const dictMaxLog2Size = 32

// dictMaxEntries is more than the entries of any table.
const dictMaxEntries = 1 << 32

// indicesOf returns the indices of dk as a slice. T is int8 for a dkLog2Size of
// less than 8, int16 for one of less than 16, int64 for one of 32 or more, and
// int32 for the others.
func indicesOf[T int8 | int16 | int32 | int64](dk *PyDictKeysObject) []T {
	return unsafe.Slice((*T)(dk.dkIndices), 1<<dk.dkLog2Size)
}

// indexAt returns the address of index i of the indices at the address indices. i
// has gone through the mask of the table (DK_MASK): nothing checks it here.
func indexAt[T int8 | int16 | int32 | int64](indices unsafe.Pointer, i uint) *T {
	return (*T)(unsafe.Add(indices, uintptr(i)*unsafe.Sizeof(T(0))))
}

// makeIndices returns the address of n indices, all of them DKIX_EMPTY.
func makeIndices[T int8 | int16 | int32 | int64](n int) unsafe.Pointer {
	indices := make([]T, n)
	for i := range indices {
		indices[i] = DKIX_EMPTY
	}
	return unsafe.Pointer(&indices[0])
}

// cloneIndices returns the address of a copy of the indices of dk.
func cloneIndices[T int8 | int16 | int32 | int64](dk *PyDictKeysObject) unsafe.Pointer {
	indices := append([]T(nil), indicesOf[T](dk)...)
	return unsafe.Pointer(&indices[0])
}

// The sizes of CPython's structures on a 64-bit build, which __sizeof__
// counts.
const (
	sizeofPyDictObject       = 48
	sizeofPyFrozenDictObject = 56
	sizeofPyDictKeysObject   = 32
	sizeofPyDictKeyEntry     = 24
	sizeofPyDictUnicodeEntry = 16
	sizeofDictiterobject     = 56
	sizeofPyDictViewObject   = 24
)

const (
	DKIX_EMPTY       = -1
	DKIX_DUMMY       = -2 /* Used internally */
	DKIX_ERROR       = -3
	DKIX_KEY_CHANGED = -4 /* Used internally */
	DKIX_ROOM_MADE   = -5 // orochi: dictMakeRoom gave the dict another table
)

// DK_LOG_SIZE is the log2 of the size of dk's hash table.
func DK_LOG_SIZE(dk *PyDictKeysObject) uint8 { return dk.dkLog2Size }

// DK_SIZE is the size of dk's hash table.
func DK_SIZE(dk *PyDictKeysObject) int { return 1 << DK_LOG_SIZE(dk) }

// DK_ENTRIES returns the entries of the general table dk.
func DK_ENTRIES(dk *PyDictKeysObject) []PyDictKeyEntry {
	return (*[dictMaxEntries]PyDictKeyEntry)(dk.dkEntries)[:dk.dkRoom:dk.dkRoom]
}

// DK_UNICODE_ENTRIES returns the entries of the table of str keys dk.
func DK_UNICODE_ENTRIES(dk *PyDictKeysObject) []PyDictUnicodeEntry {
	return (*[dictMaxEntries]PyDictUnicodeEntry)(dk.dkEntries)[:dk.dkRoom:dk.dkRoom]
}

// generalEntryAt returns the address of entry ix of the general table whose
// entries are at the address entries. ix comes from the indices of that table, or
// is less than its dkNentries: nothing checks it here.
func generalEntryAt(entries unsafe.Pointer, ix int) *PyDictKeyEntry {
	return (*PyDictKeyEntry)(unsafe.Add(entries, uintptr(ix)*unsafe.Sizeof(PyDictKeyEntry{})))
}

// unicodeEntryAt is generalEntryAt for a table of str keys.
func unicodeEntryAt(entries unsafe.Pointer, ix int) *PyDictUnicodeEntry {
	return (*PyDictUnicodeEntry)(unsafe.Add(entries, uintptr(ix)*unsafe.Sizeof(PyDictUnicodeEntry{})))
}

// dictKeysSlots returns the address of what the entries of dk have, whatever its
// kind (slot), and the distance from one to the next, for loops over them.
func dictKeysSlots(dk *PyDictKeysObject) (slots unsafe.Pointer, size uintptr) {
	if dk.dkKind != DICT_KEYS_GENERAL {
		return dk.dkEntries, unsafe.Sizeof(PyDictUnicodeEntry{})
	}
	return unsafe.Add(dk.dkEntries, unsafe.Offsetof(PyDictKeyEntry{}.PyDictUnicodeEntry)), unsafe.Sizeof(PyDictKeyEntry{})
}

// slotHash returns the meHash of the PyDictKeyEntry that slot is a part of: only
// a general table has a key that is an int or a float held in a value.
func slotHash(slot *PyDictUnicodeEntry) uint64 {
	return *(*uint64)(unsafe.Add(unsafe.Pointer(slot), -int(unsafe.Offsetof(PyDictKeyEntry{}.PyDictUnicodeEntry))))
}

// slot returns what an entry of either kind of table has, the object of the key
// and the value, of entry i of dk.
func (dk *PyDictKeysObject) slot(i int) *PyDictUnicodeEntry {
	if DK_IS_UNICODE(dk) {
		return &DK_UNICODE_ENTRIES(dk)[i]
	}
	return &DK_ENTRIES(dk)[i].PyDictUnicodeEntry
}

// key returns the key of entry i of dk, or NULL when the entry was deleted.
func (dk *PyDictKeysObject) key(i int) Value {
	if DK_IS_UNICODE(dk) {
		return DK_UNICODE_ENTRIES(dk)[i].key()
	}
	return DK_ENTRIES(dk)[i].key()
}

// DK_IS_UNICODE reports whether the keys of dk are all exact strs.
func DK_IS_UNICODE(dk *PyDictKeysObject) bool { return dk.dkKind != DICT_KEYS_GENERAL }

// PyDict_Type is dict.
var PyDict_Type TypeObject

// PyDict_Check reports whether op is a dict.
func PyDict_Check(op Value) bool {
	return PyType_FastSubclass(Py_TYPE(op), Py_TPFLAGS_DICT_SUBCLASS)
}

// PyDict_CheckExact reports whether op is an exact dict.
func PyDict_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyDict_Type) }

// PyFrozenDict_Type is the frozendict type, initialized in init below.
var PyFrozenDict_Type TypeObject

// PyFrozenDict_Check reports whether op is a frozendict or an instance of
// a subclass of it.
func PyFrozenDict_Check(op Value) bool {
	return PyObject_TypeCheck(op, &PyFrozenDict_Type)
}

// PyFrozenDict_CheckExact reports whether op is a frozendict.
func PyFrozenDict_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyFrozenDict_Type) }

// PyAnyDict_Check reports whether op is a dict or a frozendict, or an
// instance of a subclass of either.
func PyAnyDict_Check(op Value) bool {
	return Py_TYPE(op).TpFlags&Py_TPFLAGS_DICT_SUBCLASS != 0 || frozenDictCheckCall(op)
}

// frozenDictCheckCall is PyFrozenDict_Check as a call, which with the test
// of PyDict_Check written out keeps PyAnyDict_Check small enough to inline:
// the check of a dict makes no call.
//
//go:noinline
func frozenDictCheckCall(op Value) bool { return PyFrozenDict_Check(op) }

// PyAnyDict_CheckExact reports whether op is exactly a dict or a frozendict.
func PyAnyDict_CheckExact(op Value) bool {
	return PyDict_CheckExact(op) || PyFrozenDict_CheckExact(op)
}

// asDict returns the dict v refers to, which must be a dict.
func asDict(v Value) *DictObject { return cast[DictObject](v.O) }

// value returns the Value that refers to d.
func (d *DictObject) value() Value { return Value{O: &d.Object} }

// PyDict_GET_SIZE returns the number of items of the dict mp.
// orochi: it takes the *DictObject, as its callers have one.
func PyDict_GET_SIZE(mp *DictObject) int {
	return mp.maUsed
}

const PERTURB_SHIFT = 5

/*
Major subtleties ahead:  Most hash schemes depend on having a "good" hash
function, in the sense of simulating randomness.  Python doesn't:  its most
important hash functions (for ints) are very regular in common
cases:

  >>>[hash(i) for i in range(4)]
  [0, 1, 2, 3]

This isn't necessarily bad!  To the contrary, in a table of size 2**i, taking
the low-order i bits as the initial table index is extremely fast, and there
are no collisions at all for dicts indexed by a contiguous range of ints. So
this gives better-than-random behavior in common cases, and that's very
desirable.

OTOH, when collisions occur, the tendency to fill contiguous slices of the
hash table makes a good collision resolution strategy crucial.  Taking only
the last i bits of the hash code is also vulnerable:  for example, consider
the list [i << 16 for i in range(20000)] as a set of keys.  Since ints are
their own hash codes, and this fits in a dict of size 2**15, the last 15 bits
 of every hash code are all 0:  they *all* map to the same table index.

But catering to unusual cases should not slow the usual ones, so we just take
the last i bits anyway.  It's up to collision resolution to do the rest.  If
we *usually* find the key we're looking for on the first try (and, it turns
out, we usually do -- the table load factor is kept under 2/3, so the odds
are solidly in our favor), then it makes best sense to keep the initial index
computation dirt cheap.

The first half of collision resolution is to visit table indices via this
recurrence:

    j = ((5*j) + 1) mod 2**i

For any initial j in range(2**i), repeating that 2**i times generates each
int in range(2**i) exactly once (see any text on random-number generation for
proof).  By itself, this doesn't help much:  like linear probing (setting
j += 1, or j -= 1, on each loop trip), it scans the table entries in a fixed
order.  This would be bad, except that's not the only thing we do, and it's
actually *good* in the common cases where hash keys are consecutive.  In an
example that's really too small to make this entirely clear, for a table of
size 2**3 the order of indices is:

    0 -> 1 -> 6 -> 7 -> 4 -> 5 -> 2 -> 3 -> 0 [and here it's repeating]

If two things come in at index 5, the first place we look after is index 2,
not 6, so if another comes in at index 6 the collision at 5 didn't hurt it.
Linear probing is deadly in this case because there the fixed probe order
is the *same* as the order consecutive keys are likely to arrive.  But it's
extremely unlikely hash codes will follow a 5*j+1 recurrence by accident,
and certain that consecutive hash codes do not.

The other half of the strategy is to get the other bits of the hash code
into play.  This is done by initializing a (unsigned) vrbl "perturb" to the
full hash code, and changing the recurrence to:

    perturb >>= PERTURB_SHIFT;
    j = (5*j) + 1 + perturb;
    use j % 2**i as the next table index;

Now the probe sequence depends (eventually) on every bit in the hash code,
and the pseudo-scrambling property of recurring on 5*j+1 is more valuable,
because it quickly magnifies small differences in the bits that didn't affect
the initial index.  Note that because perturb is unsigned, if the recurrence
is executed often enough perturb eventually becomes and remains 0.  At that
point (very rarely reached) the recurrence is on (just) 5*j+1 again, and
that's certain to find an empty slot eventually (since it generates every int
in range(2**i), and we make sure there's always at least one empty slot).

Selecting a good value for PERTURB_SHIFT is a balancing act.  You want it
small so that the high bits of the hash code continue to affect the probe
sequence across iterations; but you want it large so that in really bad cases
the high-order hash bits have an effect on early iterations.  5 was "the
best" in minimizing total collisions across experiments Tim Peters ran (on
both normal and pathological cases), but 4 and 6 weren't significantly worse.

Historical: Reimer Behrends contributed the idea of using a polynomial-based
approach, using repeated multiplication by x in GF(2**n) where an irreducible
polynomial for each table size was chosen such that x was a primitive root.
Christian Tismer later extended that to use division by x instead, as an
efficient way to get the high bits of the hash code into play.  This scheme
also gave excellent collision statistics, but was more expensive:  two
if-tests were required inside the loop; computing "the next" index took about
the same number of operations but without as much potential parallelism
(e.g., computing 5*j can go on at the same time as computing 1+perturb in the
above, and then shifting perturb can be done while the table index is being
masked); and the PyDictObject struct required a member to hold the table's
polynomial.  In Tim's experiments the current scheme ran faster, produced
equally good collision statistics, needed less code & used less memory.

*/

// unicode_get_hash returns the cached hash of the exact str o.
func unicode_get_hash(o Value) Py_hash_t {
	return asStr(o).hash
}

// DK_MASK is the mask of the slots of dk's hash table.
func DK_MASK(dk *PyDictKeysObject) uint { return uint(DK_SIZE(dk) - 1) }

/* lookup indices.  returns DKIX_EMPTY, DKIX_DUMMY, or ix >=0 */
// orochi: i has gone through DK_MASK, nothing checks it here and in
// dictkeys_set_index. The accesses are written out, so that Go puts both
// functions in place.
func dictkeys_get_index(keys *PyDictKeysObject, i uint) int {
	log2size := DK_LOG_SIZE(keys)
	var ix int

	if log2size < 8 {
		ix = int(*(*int8)(unsafe.Add(keys.dkIndices, i)))
	} else if log2size < 16 {
		ix = int(*(*int16)(unsafe.Add(keys.dkIndices, i*2)))
	} else if log2size >= 32 {
		ix = int(*(*int64)(unsafe.Add(keys.dkIndices, i*8)))
	} else {
		ix = int(*(*int32)(unsafe.Add(keys.dkIndices, i*4)))
	}
	return ix
}

/* write to indices. */
func dictkeys_set_index(keys *PyDictKeysObject, i uint, ix int) {
	log2size := DK_LOG_SIZE(keys)

	if log2size < 8 {
		*(*int8)(unsafe.Add(keys.dkIndices, i)) = int8(ix)
	} else if log2size < 16 {
		*(*int16)(unsafe.Add(keys.dkIndices, i*2)) = int16(ix)
	} else if log2size >= 32 {
		*(*int64)(unsafe.Add(keys.dkIndices, i*8)) = int64(ix)
	} else {
		*(*int32)(unsafe.Add(keys.dkIndices, i*4)) = int32(ix)
	}
}

/* USABLE_FRACTION is the maximum dictionary load.
 * Increasing this ratio makes dictionaries more dense resulting in more
 * collisions.  Decreasing it improves sparseness at the expense of spreading
 * indices over more cache lines and at the cost of total memory consumed.
 *
 * USABLE_FRACTION must obey the following:
 *     (0 < USABLE_FRACTION(n) < n) for all n >= 2
 *
 * USABLE_FRACTION should be quick to calculate.
 * Fractions around 1/2 to 2/3 seem to work well in practice.
 */
func USABLE_FRACTION(n int) int { return (n << 1) / 3 }

/* Find the smallest dk_size >= minsize. */
func calculate_log2_keysize(minsize int) uint8 {
	minsize = max(minsize, PyDict_MINSIZE)
	return uint8(bits.Len(uint(minsize - 1)))
}

/* estimate_keysize is reverse function of USABLE_FRACTION.
 *
 * This can be used to reserve enough size to insert n entries without
 * resizing.
 */
func estimate_log2_keysize(n int) uint8 {
	return calculate_log2_keysize((n*3 + 1) / 2)
}

/* GROWTH_RATE. Growth rate upon hitting maximum load.
 * Currently set to used*3.
 * This means that dicts double in size when growing without deletions,
 * but have more head room when the number of deletions is on a par with the
 * number of insertions.  See also bpo-17563 and bpo-33205.
 *
 * GROWTH_RATE was set to used*4 up to version 3.2.
 * GROWTH_RATE was set to used*2 in version 3.3.0
 * GROWTH_RATE was set to used*2 + capacity/2 in 3.4.0-3.6.0.
 */
func GROWTH_RATE(d *DictObject) int { return d.maUsed * 3 }

/* This immutable, empty PyDictKeysObject is used for PyDict_Clear()
 * (which cannot fail and thus can do no allocation).
 *
 * See https://github.com/python/cpython/pull/127568#discussion_r1868070614
 * for the rationale of using dk_log2_index_bytes=3 instead of 0.
 */
var empty_keys_struct = PyDictKeysObject{
	dkLog2Size:       0,                 /* dk_log2_size */
	dkLog2IndexBytes: 3,                 /* dk_log2_index_bytes */
	dkKind:           DICT_KEYS_UNICODE, /* dk_kind */
	dkUsable:         0,                 /* dk_usable (immutable) */
	dkNentries:       0,                 /* dk_nentries */
	dkIndices: unsafe.Pointer(&[8]int8{DKIX_EMPTY, DKIX_EMPTY, DKIX_EMPTY, DKIX_EMPTY,
		DKIX_EMPTY, DKIX_EMPTY, DKIX_EMPTY, DKIX_EMPTY}), /* dk_indices */
	dkEntries: unsafe.Pointer(new([1]PyDictKeyEntry)), // room for none
}

// Py_EMPTY_KEYS is the keys of every empty dict that never had a key, or
// was cleared. Nothing writes to it, so the interpreters of all goroutines
// share it, as CPython's share the immortal empty_keys_struct.
var Py_EMPTY_KEYS = &empty_keys_struct

// emptyIndices8, 16 and 32 are the indices of small tables without entries:
// every slot is DKIX_EMPTY.
var (
	emptyIndices8  = [8]int8{-1, -1, -1, -1, -1, -1, -1, -1}
	emptyIndices16 = [16]int8{-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1}
	emptyIndices32 = [32]int8{
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1}
)

// new_keys_object returns a new table of 2**log2_size slots, for str keys
// only when unicode. orochi: Go's allocation does not fail, so there is no
// MemoryError, and no freelist.
func new_keys_object(log2_size uint8, unicode bool) *PyDictKeysObject {
	var usable int
	var log2_bytes uint8

	usable = USABLE_FRACTION(1 << log2_size)
	if log2_size < 8 {
		log2_bytes = log2_size
	} else if log2_size < 16 {
		log2_bytes = log2_size + 1
	} else if log2_size >= 32 {
		log2_bytes = log2_size + 3
	} else {
		log2_bytes = log2_size + 2
	}

	// orochi: the tables of 8, 16 and 32 slots are one allocation with their
	// indices and entries, as C's dk_indices and dk_entries follow the
	// header; larger ones are three.
	var dk *PyDictKeysObject
	switch {
	case log2_size == 3 && unicode:
		dk = keysWith(&dictKeysWith[[8]int8, [5]PyDictUnicodeEntry]{indices: emptyIndices8})
	case log2_size == 3:
		dk = keysWith(&dictKeysWith[[8]int8, [5]PyDictKeyEntry]{indices: emptyIndices8})
	case log2_size == 4 && unicode:
		dk = keysWith(&dictKeysWith[[16]int8, [10]PyDictUnicodeEntry]{indices: emptyIndices16})
	case log2_size == 4:
		dk = keysWith(&dictKeysWith[[16]int8, [10]PyDictKeyEntry]{indices: emptyIndices16})
	case log2_size == 5 && unicode:
		dk = keysWith(&dictKeysWith[[32]int8, [21]PyDictUnicodeEntry]{indices: emptyIndices32})
	case log2_size == 5:
		dk = keysWith(&dictKeysWith[[32]int8, [21]PyDictKeyEntry]{indices: emptyIndices32})
	default:
		dk = &PyDictKeysObject{}
	}
	dk.dkLog2Size = log2_size
	dk.dkLog2IndexBytes = log2_bytes
	if unicode {
		dk.dkKind = DICT_KEYS_UNICODE
	} else {
		dk.dkKind = DICT_KEYS_GENERAL
	}
	dk.dkNentries = 0
	dk.dkUsable = uint32(usable)
	dk.dkRoom = uint32(usable)
	// memset(&dk->dk_indices[0], 0xff, ((size_t)1 << log2_bytes));
	size := 1 << log2_size
	if dk.dkIndices != nil {
		// The table was made with emptyIndices.
	} else if log2_size < 8 {
		dk.dkIndices = makeIndices[int8](size)
	} else if log2_size < 16 {
		dk.dkIndices = makeIndices[int16](size)
	} else if log2_size >= 32 {
		dk.dkIndices = makeIndices[int64](size)
	} else {
		dk.dkIndices = makeIndices[int32](size)
	}
	// memset(&dk->dk_indices[(size_t)1 << log2_bytes], 0, entry_size * usable);
	if dk.dkEntries == nil {
		if unicode {
			dk.dkEntries = unsafe.Pointer(&make([]PyDictUnicodeEntry, usable)[0])
		} else {
			dk.dkEntries = unsafe.Pointer(&make([]PyDictKeyEntry, usable)[0])
		}
	}
	return dk
}

// new_keys_room is new_keys_object for a table of 8 slots of a dict that is
// made with n entries. orochi: it has room for these alone when they are at
// most dictSmallRoom, as most small dicts never get another (keyword arguments,
// displays, copies). dk_usable is that of C's table, so that the dict
// grows when C's does; the room for the other entries is made when the first of
// them comes (dictMakeRoom).
func new_keys_room(n int, unicode bool) *PyDictKeysObject {
	if n < 1 || n > dictSmallRoom {
		return new_keys_object(PyDict_LOG_MINSIZE, unicode)
	}
	var dk *PyDictKeysObject
	if unicode {
		switch n {
		case 1:
			dk = keysWith(&dictKeysWith[[8]int8, [1]PyDictUnicodeEntry]{indices: emptyIndices8})
		case 2:
			dk = keysWith(&dictKeysWith[[8]int8, [2]PyDictUnicodeEntry]{indices: emptyIndices8})
		default:
			dk = keysWith(&dictKeysWith[[8]int8, [3]PyDictUnicodeEntry]{indices: emptyIndices8})
		}
		dk.dkKind = DICT_KEYS_UNICODE
	} else {
		switch n {
		case 1:
			dk = keysWith(&dictKeysWith[[8]int8, [1]PyDictKeyEntry]{indices: emptyIndices8})
		case 2:
			dk = keysWith(&dictKeysWith[[8]int8, [2]PyDictKeyEntry]{indices: emptyIndices8})
		default:
			dk = keysWith(&dictKeysWith[[8]int8, [3]PyDictKeyEntry]{indices: emptyIndices8})
		}
	}
	dk.dkLog2Size, dk.dkLog2IndexBytes = PyDict_LOG_MINSIZE, PyDict_LOG_MINSIZE
	dk.dkUsable = uint32(USABLE_FRACTION(PyDict_MINSIZE))
	dk.dkRoom = uint32(n)
	return dk
}

// dictSmallRoom is the largest number of entries that new_keys_room makes a
// table of less than USABLE_FRACTION(8) entries for.
const dictSmallRoom = 3

// dictHasSmallRoom reports whether the table dk has less room than C's of its
// size.
func dictHasSmallRoom(dk *PyDictKeysObject) bool {
	return dk.dkLog2Size == PyDict_LOG_MINSIZE && dk.dkRoom <= dictSmallRoom
}

// dictMakeRoom moves mp, whose table was made by new_keys_room, to a table with
// all the room of 8 slots. The indices and the entries stay as they are.
func dictMakeRoom(mp *DictObject) {
	oldkeys := mp.maKeys
	mp.maKeys = cloneSmallKeys(oldkeys, USABLE_FRACTION(PyDict_MINSIZE))
	// As in dictresize: a cache that holds an entry of the old table must not
	// outlive it, and the old table keeps nothing alive.
	noteDictMutation(mp)
	typeDictMoved(mp)
	dictkeys_release(oldkeys)
}

// cloneSmallKeys returns a copy of the table okeys of 8 slots with room for
// room entries, or for all of 8 slots when that is more than dictSmallRoom.
func cloneSmallKeys(okeys *PyDictKeysObject, room int) *PyDictKeysObject {
	var keys *PyDictKeysObject
	indices := (*[8]int8)(okeys.dkIndices)
	switch {
	case room <= 2:
		room = 2
	case room > dictSmallRoom:
		room = USABLE_FRACTION(PyDict_MINSIZE)
	}
	if DK_IS_UNICODE(okeys) {
		switch room {
		case 2:
			keys = keysWith(&dictKeysWith[[8]int8, [2]PyDictUnicodeEntry]{indices: *indices})
		case 3:
			keys = keysWith(&dictKeysWith[[8]int8, [3]PyDictUnicodeEntry]{indices: *indices})
		default:
			keys = keysWith(&dictKeysWith[[8]int8, [5]PyDictUnicodeEntry]{indices: *indices})
		}
		keys.dkRoom = uint32(room)
		entries := DK_UNICODE_ENTRIES(keys)
		for i := range DK_UNICODE_ENTRIES(okeys)[:okeys.dkNentries] {
			entries[i] = *unicodeEntryAt(okeys.dkEntries, i)
		}
	} else {
		switch room {
		case 2:
			keys = keysWith(&dictKeysWith[[8]int8, [2]PyDictKeyEntry]{indices: *indices})
		case 3:
			keys = keysWith(&dictKeysWith[[8]int8, [3]PyDictKeyEntry]{indices: *indices})
		default:
			keys = keysWith(&dictKeysWith[[8]int8, [5]PyDictKeyEntry]{indices: *indices})
		}
		keys.dkRoom = uint32(room)
		entries := DK_ENTRIES(keys)
		for i := range DK_ENTRIES(okeys)[:okeys.dkNentries] {
			entries[i] = *generalEntryAt(okeys.dkEntries, i)
		}
	}
	keys.dkLog2Size, keys.dkLog2IndexBytes, keys.dkKind = okeys.dkLog2Size, okeys.dkLog2IndexBytes, okeys.dkKind
	keys.dkUsable, keys.dkNentries = okeys.dkUsable, okeys.dkNentries
	return keys
}

// dictKeysBytes is the size of the indices and the entries of the table
// that new_keys_object makes for 2**log2_size slots.
func dictKeysBytes(log2_size uint8, unicode bool) int {
	entryBytes := int(unsafe.Sizeof(PyDictKeyEntry{}))
	if unicode {
		entryBytes = int(unsafe.Sizeof(PyDictUnicodeEntry{}))
	}
	var indexBytes int
	switch {
	case log2_size < 8:
		indexBytes = 1
	case log2_size < 16:
		indexBytes = 2
	case log2_size >= 32:
		indexBytes = 8
	default:
		indexBytes = 4
	}
	size := 1 << log2_size
	return size*indexBytes + USABLE_FRACTION(size)*entryBytes
}

// dictKeysWith is a table with its indices and entries in the same allocation.
type dictKeysWith[I, E any] struct {
	PyDictKeysObject
	indices I
	entries E
}

// keysWith returns the table of w with the addresses of its indices and entries.
func keysWith[I, E any](w *dictKeysWith[I, E]) *PyDictKeysObject {
	w.dkIndices, w.dkEntries = unsafe.Pointer(&w.indices), unsafe.Pointer(&w.entries)
	return &w.PyDictKeysObject
}

/* Consumes a reference to the keys object */
// new_dict returns a new dict of the table keys holding used items.
// orochi: no values (split tables) and no freelist.
func new_dict(keys *PyDictKeysObject, used int) Value {
	mp := &DictObject{Object: Object{ObType: &PyDict_Type}}
	mp.maKeys = keys
	mp.maUsed = used
	return mp.value()
}

// new_frozendict is new_dict for a frozendict: the hash starts unset.
func new_frozendict(keys *PyDictKeysObject, used int) Value {
	mp := &FrozenDictObject{maHash: -1}
	mp.Object.ObType = &PyFrozenDict_Type
	mp.maKeys = keys
	mp.maUsed = used
	return mp.value()
}

// newDict returns a new empty dict. orochi: PyDict_New for callers that
// want the *DictObject.
func newDict() *DictObject {
	return asDict(PyDict_New())
}

// clone_combined_dict_keys returns a copy of the table of orig.
//
// orochi: the tables of 8, 16 and 32 slots, which new_keys_object makes in one
// allocation with their indices and entries, are copied into one allocation
// as C's memcpy does into its one malloc, instead of one allocation for the
// header and one for each of the indices and the entries.
func clone_combined_dict_keys(orig *DictObject) *PyDictKeysObject {
	okeys := orig.maKeys
	if okeys == Py_EMPTY_KEYS {
		return okeys
	}
	if okeys.dkLog2Size == PyDict_LOG_MINSIZE && okeys.dkNentries < dictSmallRoom {
		// Room for one more: a copy often gets another item.
		return cloneSmallKeys(okeys, int(okeys.dkNentries)+1)
	}
	if dictHasSmallRoom(okeys) {
		return cloneSmallKeys(okeys, USABLE_FRACTION(PyDict_MINSIZE))
	}
	var keys *PyDictKeysObject
	unicode := DK_IS_UNICODE(okeys)
	switch log2 := okeys.dkLog2Size; {
	case log2 == 3 && unicode:
		keys = keysWith(&dictKeysWith[[8]int8, [5]PyDictUnicodeEntry]{indices: *(*[8]int8)(okeys.dkIndices), entries: [5]PyDictUnicodeEntry(DK_UNICODE_ENTRIES(okeys))})
	case log2 == 3:
		keys = keysWith(&dictKeysWith[[8]int8, [5]PyDictKeyEntry]{indices: *(*[8]int8)(okeys.dkIndices), entries: [5]PyDictKeyEntry(DK_ENTRIES(okeys))})
	case log2 == 4 && unicode:
		keys = keysWith(&dictKeysWith[[16]int8, [10]PyDictUnicodeEntry]{indices: *(*[16]int8)(okeys.dkIndices), entries: [10]PyDictUnicodeEntry(DK_UNICODE_ENTRIES(okeys))})
	case log2 == 4:
		keys = keysWith(&dictKeysWith[[16]int8, [10]PyDictKeyEntry]{indices: *(*[16]int8)(okeys.dkIndices), entries: [10]PyDictKeyEntry(DK_ENTRIES(okeys))})
	case log2 == 5 && unicode:
		keys = keysWith(&dictKeysWith[[32]int8, [21]PyDictUnicodeEntry]{indices: *(*[32]int8)(okeys.dkIndices), entries: [21]PyDictUnicodeEntry(DK_UNICODE_ENTRIES(okeys))})
	case log2 == 5:
		keys = keysWith(&dictKeysWith[[32]int8, [21]PyDictKeyEntry]{indices: *(*[32]int8)(okeys.dkIndices), entries: [21]PyDictKeyEntry(DK_ENTRIES(okeys))})
	}
	if keys != nil {
		keys.dkLog2Size = okeys.dkLog2Size
		keys.dkLog2IndexBytes = okeys.dkLog2IndexBytes
		keys.dkKind = okeys.dkKind
		keys.dkUsable = okeys.dkUsable
		keys.dkNentries = okeys.dkNentries
		keys.dkRoom = okeys.dkRoom
		return keys
	}
	// memcpy(keys, orig->ma_keys, keys_size);
	keys = new(PyDictKeysObject)
	*keys = *orig.maKeys
	switch log2 := okeys.dkLog2Size; {
	case log2 < 8:
		keys.dkIndices = cloneIndices[int8](okeys)
	case log2 < 16:
		keys.dkIndices = cloneIndices[int16](okeys)
	case log2 >= 32:
		keys.dkIndices = cloneIndices[int64](okeys)
	default:
		keys.dkIndices = cloneIndices[int32](okeys)
	}
	if unicode {
		keys.dkEntries = cloneEntries(DK_UNICODE_ENTRIES(okeys))
	} else {
		keys.dkEntries = cloneEntries(DK_ENTRIES(okeys))
	}
	return keys
}

// cloneEntries returns the address of a copy of entries, of which there is at
// least one.
func cloneEntries[E PyDictKeyEntry | PyDictUnicodeEntry](entries []E) unsafe.Pointer {
	return unsafe.Pointer(&append([]E(nil), entries...)[0])
}

// PyDict_New returns a new empty dict.
func PyDict_New() Value {
	/* We don't incref Py_EMPTY_KEYS here because it is immortal. */
	return new_dict(Py_EMPTY_KEYS, 0)
}

/* Search index of hash table from offset of entry table */
func lookdict_index(k *PyDictKeysObject, hash Py_hash_t, index int) int {
	mask := DK_MASK(k)
	perturb := uint(hash)
	i := uint(hash) & mask

	for {
		ix := dictkeys_get_index(k, i)
		if ix == index {
			return int(i)
		}
		if ix == DKIX_EMPTY {
			// orochi: both callers write to the slot (C asserts that there is
			// one), and dictkeys_set_index checks nothing.
			panic("lookdict_index: the entry has no slot")
		}
		perturb >>= PERTURB_SHIFT
		i = mask & (i*5 + perturb + 1)
	}
}

// dictCheckLookup is the type of the comparisons do_lookup makes at the
// entry ix: 1 when its key is key, 0 when not, or DKIX_ERROR,
// DKIX_KEY_CHANGED or DKIX_ROOM_MADE.
type dictCheckLookup func(ts *ThreadState, mp *DictObject, dk *PyDictKeysObject, ix int, key Value, hash Py_hash_t) int

// do_lookup probes dk for key. orochi: CPython unrolls the loop once by
// hand; here it runs as written.
func do_lookup(ts *ThreadState, mp *DictObject, dk *PyDictKeysObject, key Value, hash Py_hash_t,
	check_lookup dictCheckLookup) int {
	mask := DK_MASK(dk)
	perturb := uint(hash)
	i := uint(hash) & mask
	var ix int
	for {
		ix = dictkeys_get_index(dk, i)
		if ix >= 0 {
			cmp := check_lookup(ts, mp, dk, ix, key, hash)
			if cmp < 0 {
				return cmp
			} else if cmp != 0 {
				return ix
			}
		} else if ix == DKIX_EMPTY {
			return DKIX_EMPTY
		}
		perturb >>= PERTURB_SHIFT
		i = mask & (i*5 + perturb + 1)
	}
}

func compare_unicode_generic(ts *ThreadState, mp *DictObject, dk *PyDictKeysObject,
	ix int, key Value, hash Py_hash_t) int {
	ep := unicodeEntryAt(dk.dkEntries, ix)

	if ep.str().hash == hash {
		if dictHasSmallRoom(dk) {
			dictMakeRoom(mp) // see compare_generic
			return DKIX_ROOM_MADE
		}
		startkey := ep.meKey
		cmp := PyObject_RichCompareBool(ts, Value{O: startkey}, key, Py_EQ)
		if cmp < 0 {
			return DKIX_ERROR
		}
		if dk == mp.maKeys && ep.meKey == startkey {
			return cmp
		} else {
			/* The dict was mutated, restart */
			return DKIX_KEY_CHANGED
		}
	}
	return 0
}

// Search non-Unicode key from Unicode table
func unicodekeys_lookup_generic(ts *ThreadState, mp *DictObject, dk *PyDictKeysObject, key Value, hash Py_hash_t) int {
	return do_lookup(ts, mp, dk, key, hash, compare_unicode_generic)
}

func compare_unicode_unicode(ts *ThreadState, mp *DictObject, dk *PyDictKeysObject,
	ix int, key Value, hash Py_hash_t) int {
	ep := unicodeEntryAt(dk.dkEntries, ix)
	if ep.meKey == key.O ||
		(ep.str().hash == hash && unicode_eq(ep.str(), asStr(key))) {
		return 1
	}
	return 0
}

func unicodekeys_lookup_unicode(dk *PyDictKeysObject, key Value, hash Py_hash_t) int {
	// do_lookup with compare_unicode_unicode inlined: module, global and
	// instance tables are string-keyed, and the indirect comparison call was
	// the center of their lookup. Unicode comparison cannot mutate the table
	// or raise, so the probe loop is exactly do_lookup's.
	ep0 := dk.dkEntries
	mask := DK_MASK(dk)
	perturb := uint(hash)
	i := uint(hash) & mask
	for {
		ix := dictkeys_get_index(dk, i)
		if ix >= 0 {
			ep := unicodeEntryAt(ep0, ix)
			if ep.meKey == key.O ||
				(ep.str().hash == hash && unicode_eq(ep.str(), asStr(key))) {
				return ix
			}
		} else if ix == DKIX_EMPTY {
			return DKIX_EMPTY
		}
		perturb >>= PERTURB_SHIFT
		i = mask & (i*5 + perturb + 1)
	}
}

// unicodekeys_lookup_unicode_from is the probe of unicodekeys_lookup_unicode
// for _Py_dict_lookup from slot i on, perturb being the probe's state there
// and ix the entry of the slot, whose hash is key's and whose key is
// another str: it compares that str with key and probes on. It sets
// *value_addr, the value of the entry found or NULL.
func unicodekeys_lookup_unicode_from(dk *PyDictKeysObject, key Value, hash Py_hash_t, i, perturb uint, ix int, value_addr *Value) int {
	ep0 := dk.dkEntries
	mask := DK_MASK(dk)
	for {
		if ix >= 0 {
			ep := unicodeEntryAt(ep0, ix)
			if ep.meKey == key.O ||
				(ep.str().hash == hash && unicode_eq(ep.str(), asStr(key))) {
				*value_addr = ep.meValue
				return ix
			}
		} else if ix == DKIX_EMPTY {
			*value_addr = NULL
			return DKIX_EMPTY
		}
		perturb >>= PERTURB_SHIFT
		i = mask & (i*5 + perturb + 1)
		ix = dictkeys_get_index(dk, i)
	}
}

func compare_generic(ts *ThreadState, mp *DictObject, dk *PyDictKeysObject,
	ix int, key Value, hash Py_hash_t) int {
	ep := generalEntryAt(dk.dkEntries, ix)
	if ep.tableKey().is(key) {
		return 1
	}
	if ep.tableKey().hashIs(hash) {
		// orochi: an __eq__ that adds an item leaves the dict its table in C
		// when that has room, and the lookup goes on. So the table gets all
		// its room before the comparison. The lookup starts again for it
		// without a step of a budget (_PyIter_CheckBounds), as no Python code
		// has changed the dict.
		if dictHasSmallRoom(dk) {
			dictMakeRoom(mp)
			return DKIX_ROOM_MADE
		}
		startkey := ep.tableKey()
		cmp := PyObject_RichCompareBool(ts, startkey.value(), key, Py_EQ)
		if cmp < 0 {
			return DKIX_ERROR
		}
		if dk == mp.maKeys && ep.tableKey().same(startkey) {
			return cmp
		} else {
			/* The dict was mutated, restart */
			return DKIX_KEY_CHANGED
		}
	}
	return 0
}

func dictkeys_generic_lookup(ts *ThreadState, mp *DictObject, dk *PyDictKeysObject, key Value, hash Py_hash_t) int {
	return do_lookup(ts, mp, dk, key, hash, compare_generic)
}

func check_keys_unicode(dk *PyDictKeysObject, key Value) bool {
	return PyUnicode_CheckExact(key) && (dk.dkKind != DICT_KEYS_GENERAL)
}

func hash_unicode_key(key Value) Py_hash_t {
	hash := unicode_get_hash(key)
	if hash == -1 {
		hash = unicodeHash(asStr(key)) // PyUnicode_Type.tp_hash(key)
	}
	return hash
}

/* Lookup a string in a (all unicode) dict keys.
 * Returns DKIX_ERROR if key is not a string,
 * or if the dict keys is not all strings.
 * If the keys is present then return the index of key.
 * If the key is not present then return DKIX_EMPTY.
 */
func _PyDictKeys_StringLookup(dk *PyDictKeysObject, key Value) int {
	if !check_keys_unicode(dk, key) {
		return DKIX_ERROR
	}
	hash := hash_unicode_key(key)
	return unicodekeys_lookup_unicode(dk, key, hash)
}

/*
The basic lookup function used by all operations.
This is based on Algorithm D from Knuth Vol. 3, Sec. 6.4.
Open addressing is preferred over chaining since the link overhead for
chaining would be substantial (100% with typical malloc overhead).

The initial probe index is computed as hash mod the table size. Subsequent
probe indices are computed as explained earlier.

All arithmetic on hash should ignore overflow.

_Py_dict_lookup() is general-purpose, and may return DKIX_ERROR if (and only if) a
comparison raises an exception.
When the key isn't found a DKIX_EMPTY is returned.
*/
// orochi: the keys that run no Python code are looked up here first. An
// exact str in a table of str keys, the lookup of module, global and
// instance dicts, is probed with the loop of unicodekeys_lookup_unicode
// written out: the loop takes the key itself, as an interned name is, or
// an empty slot, and at an entry of the same hash that is another str,
// unicodekeys_lookup_unicode_from compares the two and probes on. So the
// loop calls nothing, and Go spills none of the arguments for it. An int
// held in a value, or a str in a table of mixed keys, is probed by
// dictProbe. _Py_dict_lookup_rest does the rest.
func _Py_dict_lookup(ts *ThreadState, mp *DictObject, key Value, hash Py_hash_t, value_addr *Value) int {
	dk := mp.maKeys
	if dk.dkKind != DICT_KEYS_GENERAL && key.O.ObType == &PyUnicode_Type {
		ep0 := dk.dkEntries
		mask := DK_MASK(dk)
		perturb := uint(hash)
		i := uint(hash) & mask
		for {
			ix := dictkeys_get_index(dk, i)
			if ix >= 0 {
				ep := unicodeEntryAt(ep0, ix)
				if ep.meKey == key.O {
					*value_addr = ep.meValue
					return ix
				}
				if ep.str().hash == hash {
					return unicodekeys_lookup_unicode_from(dk, key, hash, i, perturb, ix, value_addr)
				}
			} else if ix == DKIX_EMPTY {
				*value_addr = NULL
				return DKIX_EMPTY
			}
			perturb >>= PERTURB_SHIFT
			i = mask & (i*5 + perturb + 1)
		}
	}
	if key.O == smallIntObject || (dk.dkKind == DICT_KEYS_GENERAL && key.O.ObType == &PyUnicode_Type) {
		if ix := dictProbe(dk, key, hash); ix != dictProbeSlow {
			if ix >= 0 {
				*value_addr = dk.slot(ix).meValue
			} else {
				*value_addr = NULL
			}
			return ix
		}
	}
	return _Py_dict_lookup_rest(ts, mp, key, hash, value_addr)
}

// _Py_dict_lookup_rest is _Py_dict_lookup past the probes there: a key of
// another type, or an entry of the same hash whose key only a rich
// comparison can compare with key. A restart after a comparison changed
// the table takes the full lookup, which finds what the probes would.
func _Py_dict_lookup_rest(ts *ThreadState, mp *DictObject, key Value, hash Py_hash_t, value_addr *Value) int {
	var dk *PyDictKeysObject
	var kind DictKeysKind
	var ix int

start:
	dk = mp.maKeys
	kind = dk.dkKind

	if kind != DICT_KEYS_GENERAL {
		if PyUnicode_CheckExact(key) {
			ix = unicodekeys_lookup_unicode(dk, key, hash)
		} else {
			ix = unicodekeys_lookup_generic(ts, mp, dk, key, hash)
			if ix == DKIX_KEY_CHANGED {
				goto changed
			} else if ix == DKIX_ROOM_MADE {
				goto start
			}
		}

		if ix >= 0 {
			*value_addr = unicodeEntryAt(dk.dkEntries, ix).meValue
		} else {
			*value_addr = NULL
		}
	} else {
		ix = dictProbeSlow
		if !slotIs(&Py_TYPE(key).TpRichcompare, slot_tp_richcompare) {
			ix = dictProbeObject(dk, key, hash)
		}
		if ix == dictProbeSlow {
			ix = dictkeys_generic_lookup(ts, mp, dk, key, hash)
			if ix == DKIX_KEY_CHANGED {
				goto changed
			} else if ix == DKIX_ROOM_MADE {
				goto start
			}
		}
		if ix >= 0 {
			*value_addr = generalEntryAt(dk.dkEntries, ix).meValue
		} else {
			*value_addr = NULL
		}
	}

	return ix

changed:
	// orochi: an __eq__ that is a builtin function can change the dict each
	// time, a loop with no other check.
	if _PyIter_CheckBounds(ts, 1) != 0 {
		*value_addr = NULL
		return DKIX_ERROR
	}
	goto start
}

// _Py_dict_lookup_threadsafe is _Py_dict_lookup: the build without the GIL
// has a lock-free version.
func _Py_dict_lookup_threadsafe(ts *ThreadState, mp *DictObject, key Value, hash Py_hash_t, value_addr *Value) int {
	return _Py_dict_lookup(ts, mp, key, hash, value_addr)
}

// _PyDict_HasOnlyStringKeys reports whether every key of dict is a str.
// orochi: it takes the *DictObject, as its callers have one.
func _PyDict_HasOnlyStringKeys(dict *DictObject) bool {
	pos := 0
	var key, value Value
	/* Shortcut */
	if dict.maKeys.dkKind != DICT_KEYS_GENERAL {
		return true
	}
	for PyDict_Next(dict.value(), &pos, &key, &value) {
		if !PyUnicode_Check(key) {
			return false
		}
	}
	return true
}

func is_unusable_slot(ix int) bool {
	return ix >= 0
}

/*
Internal function to find slot for an item from its hash

	when it is known that the key is not present in the dict.
*/
func find_empty_slot(keys *PyDictKeysObject, hash Py_hash_t) uint {
	mask := DK_MASK(keys)
	i := uint(hash) & mask
	ix := dictkeys_get_index(keys, i)
	for perturb := uint(hash); is_unusable_slot(ix); {
		perturb >>= PERTURB_SHIFT
		i = (i*5 + perturb + 1) & mask
		ix = dictkeys_get_index(keys, i)
	}
	return i
}

func insertion_resize(ts *ThreadState, mp *DictObject, unicode bool) int {
	return dictresize(ts, mp, calculate_log2_keysize(GROWTH_RATE(mp)), unicode)
}

func insert_combined_dict(ts *ThreadState, mp *DictObject, hash Py_hash_t, key, value Value) int {
	// gh-140551: If dict was cleared in _Py_dict_lookup,
	// we have to resize one more time to force general key kind.
	if DK_IS_UNICODE(mp.maKeys) && !PyUnicode_CheckExact(key) {
		if insertion_resize(ts, mp, false) < 0 {
			return -1
		}
	}

	if mp.maKeys.dkUsable == 0 {
		/* Need to resize. */
		if insertion_resize(ts, mp, true) < 0 {
			return -1
		}
	} else if mp.maKeys.dkNentries == mp.maKeys.dkRoom {
		dictMakeRoom(mp)
	}

	hashpos := find_empty_slot(mp.maKeys, hash)
	dictkeys_set_index(mp.maKeys, hashpos, int(mp.maKeys.dkNentries))

	if DK_IS_UNICODE(mp.maKeys) {
		ep := &DK_UNICODE_ENTRIES(mp.maKeys)[mp.maKeys.dkNentries]
		ep.meKey = key.O
		ep.meValue = value
	} else {
		ep := &DK_ENTRIES(mp.maKeys)[mp.maKeys.dkNentries]
		ep.setKey(newTableKey(key, hash))
		ep.meValue = value
	}
	mp.maKeys.dkUsable--
	mp.maKeys.dkNentries++
	return 0
}

/*
Internal routine to insert a new item into the table.
Used both by the internal resize routine and by the public insert routine.
Returns -1 if an error occurred, or 0 on success.
Consumes key and value references.
*/
func insertdict(ts *ThreadState, mp *DictObject, key Value, hash Py_hash_t, value Value) int {
	var old_value Value
	var ix int

	ix = _Py_dict_lookup(ts, mp, key, hash, &old_value)
	if ix == DKIX_ERROR {
		goto Fail
	}
	typeDictWriteKey(mp, key, old_value, value)

	if old_value.IsNULL() {
		// insert_combined_dict() will convert from non DICT_KEYS_GENERAL table
		// into DICT_KEYS_GENERAL table if key is not Unicode.
		// We don't convert it before _Py_dict_lookup because non-Unicode key
		// may change generic table into Unicode table.
		if insert_combined_dict(ts, mp, hash, key, value) < 0 {
			goto Fail
		}
		mp.maUsed++
		noteDictMutation(mp)
		return 0
	}

	if !Is(old_value, value) {
		// A lazy import object over an existing entry invalidates the
		// caches of a watched dict: the copy keeps ix valid.
		if dictLazyStoreMustInvalidate(mp, value) {
			dictLazyStoreInvalidate(mp)
		}
		if DK_IS_UNICODE(mp.maKeys) {
			ep := &DK_UNICODE_ENTRIES(mp.maKeys)[ix]
			ep.meValue = value
		} else {
			ep := &DK_ENTRIES(mp.maKeys)[ix]
			ep.meValue = value
		}
	}
	return 0

Fail:
	return -1
}

// Same as insertdict but specialized for ma_keys == Py_EMPTY_KEYS.
// Consumes key and value references.
func insert_to_emptydict(mp *DictObject, key Value, hash Py_hash_t, value Value) int {
	return insert_first_of(mp, key, hash, value, USABLE_FRACTION(PyDict_MINSIZE))
}

// insert_first_of is insert_to_emptydict for the first of n items that are known
// to come: the table has room for these (new_keys_room).
func insert_first_of(mp *DictObject, key Value, hash Py_hash_t, value Value, n int) int {
	typeDictWriteKey(mp, key, NULL, value)
	unicode := PyUnicode_CheckExact(key)
	newkeys := new_keys_room(n, unicode)

	/* We don't decref Py_EMPTY_KEYS here because it is immortal. */

	hashpos := uint(hash) & (PyDict_MINSIZE - 1)
	dictkeys_set_index(newkeys, hashpos, 0)
	if unicode {
		ep := &DK_UNICODE_ENTRIES(newkeys)[0]
		ep.meKey = key.O
		ep.meValue = value
	} else {
		ep := &DK_ENTRIES(newkeys)[0]
		ep.setKey(newTableKey(key, hash))
		ep.meValue = value
	}
	mp.maUsed++
	newkeys.dkUsable--
	newkeys.dkNentries++
	mp.maKeys = newkeys
	noteDictMutation(mp)
	return 0
}

/*
Internal routine used by dictresize() to build a hashtable of entries.
*/
func build_indices_generic(keys *PyDictKeysObject, ep []PyDictKeyEntry, n int) {
	mask := DK_MASK(keys)
	for ix := 0; ix != n; ix++ {
		hash := ep[ix].tableKey().hash()
		i := uint(hash) & mask
		for perturb := uint(hash); dictkeys_get_index(keys, i) != DKIX_EMPTY; {
			perturb >>= PERTURB_SHIFT
			i = mask & (i*5 + perturb + 1)
		}
		dictkeys_set_index(keys, i, ix)
	}
}

func build_indices_unicode(keys *PyDictKeysObject, ep []PyDictUnicodeEntry, n int) {
	mask := DK_MASK(keys)
	for ix := 0; ix != n; ix++ {
		hash := ep[ix].str().hash
		i := uint(hash) & mask
		for perturb := uint(hash); dictkeys_get_index(keys, i) != DKIX_EMPTY; {
			perturb >>= PERTURB_SHIFT
			i = mask & (i*5 + perturb + 1)
		}
		dictkeys_set_index(keys, i, ix)
	}
}

/*
Restructure the table by allocating a new table and reinserting all
items again.  When entries have been deleted, the new table may
actually be smaller than the old one.
After resizing, a table is always combined.

This function supports:
  - Unicode combined -> Unicode combined or Generic
  - Generic -> Generic
*/
func dictresize(ts *ThreadState, mp *DictObject, log2_newsize uint8, unicode bool) int {
	var oldkeys, newkeys *PyDictKeysObject

	if int(log2_newsize) >= bits.UintSize { // SIZEOF_SIZE_T*8
		PyErr_NoMemory(ts)
		return -1
	}

	oldkeys = mp.maKeys

	if !DK_IS_UNICODE(oldkeys) {
		unicode = false
	}

	/* NOTE: Current odict checks mp->ma_keys to detect resize happen.
	 * So we can't reuse oldkeys even if oldkeys->dk_size == newsize.
	 * TODO: Try reusing oldkeys when reimplement odict.
	 */

	/* Allocate a new table. */
	// orochi: new_keys_object's PyMem_Malloc fails past allocTooLarge's
	// bound, or where the table would have more entries than it can count.
	if log2_newsize > dictMaxLog2Size || allocTooLarge(dictKeysBytes(log2_newsize, unicode)) {
		PyErr_NoMemory(ts)
		return -1
	}
	newkeys = new_keys_object(log2_newsize, unicode)

	numentries := mp.maUsed

	// orochi: no split tables (oldvalues != NULL), so oldkeys is combined.
	if oldkeys.dkKind == DICT_KEYS_GENERAL {
		// generic -> generic
		oldentries := DK_ENTRIES(oldkeys)
		newentries := DK_ENTRIES(newkeys)
		if int(oldkeys.dkNentries) == numentries {
			copy(newentries, oldentries[:numentries])
		} else {
			ep := 0
			for i := 0; i < numentries; i++ {
				for oldentries[ep].meValue.IsNULL() {
					ep++
				}
				newentries[i] = oldentries[ep]
				ep++
			}
		}
		build_indices_generic(newkeys, newentries, numentries)
	} else { // oldkeys is combined unicode
		oldentries := DK_UNICODE_ENTRIES(oldkeys)
		if unicode { // combined unicode -> combined unicode
			newentries := DK_UNICODE_ENTRIES(newkeys)
			if int(oldkeys.dkNentries) == numentries && mp.maKeys.dkKind == DICT_KEYS_UNICODE {
				copy(newentries, oldentries[:numentries])
			} else {
				ep := 0
				for i := 0; i < numentries; i++ {
					for oldentries[ep].meValue.IsNULL() {
						ep++
					}
					newentries[i] = oldentries[ep]
					ep++
				}
			}
			build_indices_unicode(newkeys, newentries, numentries)
		} else { // combined unicode -> generic
			newentries := DK_ENTRIES(newkeys)
			ep := 0
			for i := 0; i < numentries; i++ {
				for oldentries[ep].meValue.IsNULL() {
					ep++
				}
				newentries[i].meHash = uint64(oldentries[ep].str().hash)
				newentries[i].PyDictUnicodeEntry = oldentries[ep]
				ep++
			}
			build_indices_generic(newkeys, newentries, numentries)
		}
	}

	mp.maKeys = newkeys
	// The entries moved to a new table: a cache that holds an entry of the
	// old one (cacheBuiltin) must not outlive it, whatever the caller does
	// next.
	noteDictMutation(mp)
	typeDictMoved(mp)
	dictkeys_release(oldkeys)

	mp.maKeys.dkUsable -= uint32(numentries)
	mp.maKeys.dkNentries = uint32(numentries)
	return 0
}

// dictkeys_release empties keys, a table its dict has left, where CPython
// frees it (dictkeys_decref, free_keys_object). orochi: an inline cache
// filled before the dict left the table (cacheGlobal, cacheBuiltin,
// cacheModuleAttr) still points into it, and would keep the keys and values
// it held alive; every reader of a cached entry checks the table or the
// dict's version first, and takes an empty entry for a miss.
// Py_EMPTY_KEYS is shared and holds nothing.
func dictkeys_release(keys *PyDictKeysObject) {
	if keys == Py_EMPTY_KEYS {
		return
	}
	if DK_IS_UNICODE(keys) {
		clear(DK_UNICODE_ENTRIES(keys)[:keys.dkNentries])
	} else {
		clear(DK_ENTRIES(keys)[:keys.dkNentries])
	}
}

// dictLazyStoreInvalidate moves mp to a copy of its keys table before a
// lazy import object replaces the value of an existing entry, so that no
// inline cache filled against the table can hand the placeholder to a
// cached load: the guards compare the identity of the keys object or the
// dict's version, the entries of the old table read empty, and the copy
// keeps every index of the entries array, so the position ix of the entry
// stays valid in mp. CPython clears the keys version of the dict instead
// (module_dict_watcher on PyDict_EVENT_MODIFIED with a lazy new value).
//
// orochi: iterators and views are undisturbed because they read the dict
// through maKeys at each step rather than holding the table: the copy is
// verbatim, same indices in the same order, so iteration continues over
// the same entries in the same order.
func dictLazyStoreInvalidate(mp *DictObject) {
	if mp.maKeys == Py_EMPTY_KEYS {
		return
	}
	oldkeys := mp.maKeys
	mp.maKeys = clone_combined_dict_keys(mp)
	// The entries moved to a new table: a cache that holds an entry of the
	// old one must not outlive it, whatever the caller does next.
	noteDictMutation(mp)
	typeDictMoved(mp)
	dictkeys_release(oldkeys)
}

// dictLazyStoreMustInvalidate reports whether storing value over an
// existing entry of mp must invalidate the caches of mp, which the store
// paths that write an entry directly leave to insertdict: mp is watched
// (dictLazyWatch) and value is a lazy import object.
func dictLazyStoreMustInvalidate(mp *DictObject, value Value) bool {
	return mp.maVersion&dictLazyWatch != 0 && PyLazyImport_CheckExact(value)
}

func dict_new_presized(minused int, unicode bool) Value {
	const log2_max_presize = 17
	const max_presize = 1 << log2_max_presize
	var log2_newsize uint8
	var new_keys *PyDictKeysObject

	if minused <= USABLE_FRACTION(PyDict_MINSIZE) {
		return PyDict_New()
	}
	/* There are no strict guarantee that returned dict can contain minused
	 * items without resize.  So we create medium size dict instead of very
	 * large dict or MemoryError.
	 */
	if minused > USABLE_FRACTION(max_presize) {
		log2_newsize = log2_max_presize
	} else {
		log2_newsize = estimate_log2_keysize(minused)
	}

	new_keys = new_keys_object(log2_newsize, unicode)
	return new_dict(new_keys, 0)
}

// _PyDict_NewPresized returns a new empty dict with room for minused
// items.
func _PyDict_NewPresized(minused int) Value {
	return dict_new_presized(minused, false)
}

// _PyDict_FromItems returns a new dict of length items: the keys at
// keys[i*keys_offset] and the values at values[i*values_offset].
func _PyDict_FromItems(ts *ThreadState, keys []Value, keys_offset int,
	values []Value, values_offset int, length int) Value {
	unicode := true

	for i := 0; i < length; i++ {
		if !PyUnicode_CheckExact(keys[i*keys_offset]) {
			unicode = false
			break
		}
	}

	var dict Value
	if length > 0 && length <= dictSmallRoom && (unicode || !PyUnicode_CheckExact(keys[0])) {
		// Not when a str comes first and another key later: as in C, the table
		// is one of str keys until a key comes that is not in it.
		dict = new_dict(new_keys_room(length, unicode), 0)
	} else {
		dict = dict_new_presized(length, unicode)
	}

	for i := 0; i < length; i++ {
		key := keys[i*keys_offset]
		value := values[i*values_offset]
		if setitem_lock_held(ts, asDict(dict), key, value) < 0 {
			return NULL
		}
	}

	return dict
}

/* Note that, for historical reasons, PyDict_GetItem() suppresses all errors
 * that may occur (originally dicts supported only string keys, and exceptions
 * weren't possible).  So, while the original intent was that a NULL return
 * meant the key wasn't present, in reality it can mean that, or that an error
 * (suppressed) occurred while computing the key's hash, or that some error
 * (suppressed) occurred when comparing keys in the dict's internal probe
 * sequence.  A nasty example of the latter is when a Python-coded comparison
 * function hits a stack-depth error, which can cause this to return NULL
 * even if the key is present.
 */
func dict_getitem(ts *ThreadState, op, key Value, warnmsg string) Value {
	if !PyAnyDict_Check(op) {
		return NULL
	}
	mp := asDict(op)

	hash := setHashFast(ts, key)
	if hash == -1 {
		PyErr_FormatUnraisable(ts, warnmsg)
		return NULL
	}

	/* Preserve the existing exception */
	var value Value

	exc := PyErr_GetRaisedException(ts)
	_Py_dict_lookup(ts, mp, key, hash, &value)

	/* Ignore any exception raised by the lookup */
	exc2 := PyErr_Occurred(ts)
	if exc2 != nil && !PyErr_GivenExceptionMatches(ts, typeValue(exc2), typeValue(PyExc_KeyError)) {
		PyErr_FormatUnraisable(ts, warnmsg)
	}
	PyErr_SetRaisedException(ts, exc)

	return value // borrowed reference
}

// PyDict_GetItem returns the value of key in op, or NULL, suppressing every
// error. orochi: it takes the thread state, as every function that runs
// Python code does here.
func PyDict_GetItem(ts *ThreadState, op, key Value) Value {
	return dict_getitem(ts, op, key,
		"Exception ignored in PyDict_GetItem(); consider using "+
			"PyDict_GetItemRef() or PyDict_GetItemWithError()")
}

func dict_unhashable_type(ts *ThreadState, op, key Value) {
	exc := PyErr_GetRaisedException(ts)
	if !Py_IS_TYPE(exc, PyExc_TypeError) {
		PyErr_SetRaisedException(ts, exc)
		return
	}

	if PyFrozenDict_Check(op) {
		PyErr_Format(ts, PyExc_TypeError,
			"cannot use '%T' as a frozendict key (%S)",
			key, exc)
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"cannot use '%T' as a dict key (%S)",
			key, exc)
	}
}

// _PyDict_LookupIndex returns the index of the entry of the str key in mp,
// DKIX_EMPTY, or -1 with an exception set.
func _PyDict_LookupIndex(ts *ThreadState, mp *DictObject, key Value) int {
	var value Value

	hash := setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, mp.value(), key)
		return -1
	}

	return _Py_dict_lookup(ts, mp, key, hash, &value)
}

/*
Same as PyDict_GetItemWithError() but with hash supplied by caller.

	This returns NULL *with* an exception set if an exception occurred.
	It returns NULL *without* an exception set if the key wasn't present.
*/
func _PyDict_GetItem_KnownHash(ts *ThreadState, op, key Value, hash Py_hash_t) Value {
	var value Value

	if !PyAnyDict_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	mp := asDict(op)

	_Py_dict_lookup(ts, mp, key, hash, &value)
	return value // borrowed reference
}

/* Gets an item and provides a new reference if the value is present.
 * Returns 1 if the key is present, 0 if the key is missing, and -1 if an
 * exception occurred.
 */
func _PyDict_GetItemRef_KnownHash_LockHeld(ts *ThreadState, op *DictObject, key Value,
	hash Py_hash_t, result *Value) int {
	var value Value
	ix := _Py_dict_lookup(ts, op, key, hash, &value)
	if ix == DKIX_ERROR {
		*result = NULL
		return -1
	}
	if value.IsNULL() {
		*result = NULL
		return 0 // missing key
	}
	*result = value
	return 1 // key is present
}

/* Gets an item and provides a new reference if the value is present.
 * Returns 1 if the key is present, 0 if the key is missing, and -1 if an
 * exception occurred.
 */
// orochi: the lookup sets *result itself, which keeps this function small
// enough for Go to inline: the value, or NULL when the key is missing or
// the lookup failed (C asserts ix >= 0 || value == NULL).
func _PyDict_GetItemRef_KnownHash(ts *ThreadState, op *DictObject, key Value, hash Py_hash_t, result *Value) int {
	if _Py_dict_lookup(ts, op, key, hash, result) == DKIX_ERROR {
		return -1
	}
	if result.O == nil {
		return 0 // missing key
	}
	return 1 // key is present
}

// PyDict_GetItemRef sets *result to the value of key in op: it returns 1
// when the key is present, 0 (and NULL) when it is missing, and -1 with an
// exception set.
func PyDict_GetItemRef(ts *ThreadState, op, key Value, result *Value) int {
	if !PyAnyDict_Check(op) {
		PyErr_BadInternalCall(ts)
		*result = NULL
		return -1
	}

	hash := setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, op, key)
		*result = NULL
		return -1
	}

	return _PyDict_GetItemRef_KnownHash(ts, asDict(op), key, hash, result)
}

func _PyDict_GetItemRef_Unicode_LockHeld(ts *ThreadState, op *DictObject, key Value, result *Value) int {
	hash := setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, op.value(), key)
		*result = NULL
		return -1
	}

	var value Value
	ix := _Py_dict_lookup(ts, op, key, hash, &value)
	if ix == DKIX_ERROR {
		*result = NULL
		return -1
	}
	if value.IsNULL() {
		*result = NULL
		return 0 // missing key
	}
	*result = value
	return 1 // key is present
}

/*
Variant of PyDict_GetItem() that doesn't suppress exceptions.

	This returns NULL *with* an exception set if an exception occurred.
	It returns NULL *without* an exception set if the key wasn't present.
*/
func PyDict_GetItemWithError(ts *ThreadState, op, key Value) Value {
	var hash Py_hash_t
	var value Value

	if !PyAnyDict_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	mp := asDict(op)
	hash = setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, op, key)
		return NULL
	}

	_Py_dict_lookup(ts, mp, key, hash, &value)
	return value // borrowed reference
}

// _PyDict_GetItemWithError is PyDict_GetItemWithError for the exact str
// kv.
func _PyDict_GetItemWithError(ts *ThreadState, dp, kv Value) Value {
	hash := Py_TYPE(kv).TpHash(ts, kv)
	if hash == -1 {
		return NULL
	}
	return _PyDict_GetItem_KnownHash(ts, dp, kv, hash) // borrowed reference
}

// _PyDict_GetItemStringWithError is PyDict_GetItemWithError for a key
// given as a Go string.
func _PyDict_GetItemStringWithError(ts *ThreadState, v Value, key string) Value {
	var kv, rv Value
	kv = PyUnicode_FromString(key)
	if kv.IsNULL() {
		return NULL
	}
	rv = PyDict_GetItemWithError(ts, v, kv)
	return rv
}

/* Fast version of global value lookup (LOAD_GLOBAL).
 * Lookup in globals, then builtins.
 *
 *
 *
 *
 * Raise an exception and return NULL if an error occurred (ex: computing the
 * key hash failed, key comparison failed, ...). Return NULL if the key doesn't
 * exist. Return the value if the key exists.
 *
 * Returns a new reference.
 */
func _PyDict_LoadGlobal(ts *ThreadState, globals, builtins *DictObject, key Value) (Value, *DictObject) {
	var ix int
	var hash Py_hash_t
	var value Value

	hash = setHashFast(ts, key)
	if hash == -1 {
		return NULL, nil
	}

	/* namespace 1: globals */
	ix = _Py_dict_lookup_threadsafe(ts, globals, key, hash, &value)
	if ix == DKIX_ERROR {
		return NULL, nil
	}
	if ix != DKIX_EMPTY && !value.IsNULL() {
		return value, globals
	}

	/* namespace 2: builtins */
	ix = _Py_dict_lookup_threadsafe(ts, builtins, key, hash, &value)
	if ix != DKIX_EMPTY && !value.IsNULL() {
		return value, builtins
	}
	return value, nil
}

// dictGetStr returns the value of the exact str key in mp, or NULL when it
// is missing or when comparing it with a key of another type raised (with
// the exception set): _PyDict_GetItemRef_KnownHash with the str's hash.
// orochi: the lookup of typeobject.go's find_name_in_mro.
func dictGetStr(ts *ThreadState, mp *DictObject, key *StrObject) Value {
	var value Value
	_Py_dict_lookup(ts, mp, key.value(), unicodeHash(key), &value)
	return value
}

/* Consumes references to key and value */
// frozendict_does_not_support raises the TypeError of a mutation of a
// frozendict attempted through the C API ("assignment" or "deletion").
// Python code cannot produce it: the type has no mutation methods and no
// mp_ass_subscript, so its attempts fail in abstract.c's generic message.
func frozendict_does_not_support(ts *ThreadState, what string) {
	PyErr_SetString(ts, PyExc_TypeError,
		"frozendict object does not support item "+what)
}

func setitem_take2_lock_held(ts *ThreadState, mp *DictObject, key, value Value) int {
	if dictSetFast(mp, key, value) {
		return 0
	}
	hash := setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, mp.value(), key)
		return -1
	}

	if mp.maKeys == Py_EMPTY_KEYS {
		return insert_to_emptydict(mp, key, hash, value)
	}
	/* insertdict() handles any resizing that might be necessary */
	return insertdict(ts, mp, key, hash, value)
}

func _PyDict_SetItem_Take2(ts *ThreadState, mp *DictObject, key, value Value) int {
	return setitem_take2_lock_held(ts, mp, key, value)
}

/* CAUTION: PyDict_SetItem() must guarantee that it won't resize the
 * dictionary if it's merely replacing the value for an existing key.
 * This means that it's safe to loop over a dictionary with PyDict_Next()
 * and occasionally replace a value -- but you can't insert new keys or
 * remove them.
 */
func PyDict_SetItem(ts *ThreadState, op, key, value Value) int {
	if !PyDict_Check(op) {
		if PyFrozenDict_Check(op) {
			frozendict_does_not_support(ts, "assignment")
		} else {
			PyErr_BadInternalCall(ts)
		}
		return -1
	}
	return _PyDict_SetItem_Take2(ts, asDict(op), key, value)
}

func setitem_lock_held(ts *ThreadState, mp *DictObject, key, value Value) int {
	return setitem_take2_lock_held(ts, mp, key, value)
}

func _PyDict_SetItem_KnownHash_LockHeld(ts *ThreadState, mp *DictObject, key, value Value,
	hash Py_hash_t) int {
	if mp.maKeys == Py_EMPTY_KEYS {
		return insert_to_emptydict(mp, key, hash, value)
	}
	/* insertdict() handles any resizing that might be necessary */
	return insertdict(ts, mp, key, hash, value)
}

// _PyDict_SetItem_KnownHash is PyDict_SetItem with the hash of key.
func _PyDict_SetItem_KnownHash(ts *ThreadState, op, key, value Value, hash Py_hash_t) int {
	if !PyDict_Check(op) {
		if PyFrozenDict_Check(op) {
			frozendict_does_not_support(ts, "assignment")
		} else {
			PyErr_BadInternalCall(ts)
		}
		return -1
	}
	return _PyDict_SetItem_KnownHash_LockHeld(ts, asDict(op), key, value, hash)
}

func delitem_common(mp *DictObject, hash Py_hash_t, ix int, old_value Value) {
	if mp.maOwner != nil {
		typeDictKeyChanged(mp, mp.maKeys.key(ix), old_value, NULL)
	}
	hashpos := lookdict_index(mp.maKeys, hash, ix)

	mp.maUsed--
	noteDictMutation(mp)
	dictkeys_set_index(mp.maKeys, uint(hashpos), DKIX_DUMMY)
	if DK_IS_UNICODE(mp.maKeys) {
		ep := &DK_UNICODE_ENTRIES(mp.maKeys)[ix]
		ep.meKey = nil
		ep.meValue = NULL
	} else {
		ep := &DK_ENTRIES(mp.maKeys)[ix]
		ep.setKey(tableKey{}) // and its hash
		ep.meValue = NULL
	}
}

// PyDict_DelItem removes key from op, raising KeyError when it is missing.
func PyDict_DelItem(ts *ThreadState, op, key Value) int {
	hash := setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, op, key)
		return -1
	}

	return _PyDict_DelItem_KnownHash(ts, op, key, hash)
}

func _PyDict_DelItem_KnownHash_LockHeld(ts *ThreadState, op, key Value, hash Py_hash_t) int {
	var ix int
	var mp *DictObject
	var old_value Value

	if !PyDict_Check(op) {
		if PyFrozenDict_Check(op) {
			frozendict_does_not_support(ts, "deletion")
		} else {
			PyErr_BadInternalCall(ts)
		}
		return -1
	}

	mp = asDict(op)
	ix = _Py_dict_lookup(ts, mp, key, hash, &old_value)
	if ix == DKIX_ERROR {
		return -1
	}
	if ix == DKIX_EMPTY || old_value.IsNULL() {
		_PyErr_SetKeyError(ts, key)
		return -1
	}

	delitem_common(mp, hash, ix, old_value)
	return 0
}

// _PyDict_DelItem_KnownHash is PyDict_DelItem with the hash of key.
func _PyDict_DelItem_KnownHash(ts *ThreadState, op, key Value, hash Py_hash_t) int {
	return _PyDict_DelItem_KnownHash_LockHeld(ts, op, key, hash)
}

func delitemif_lock_held(ts *ThreadState, op, key Value,
	predicate func(ts *ThreadState, value Value, arg any) int, arg any) int {
	var ix int
	var mp *DictObject
	var hash Py_hash_t
	var old_value Value
	var res int

	hash = PyObject_Hash(ts, key)
	if hash == -1 {
		return -1
	}
	mp = asDict(op)
	ix = _Py_dict_lookup(ts, mp, key, hash, &old_value)
	if ix == DKIX_ERROR {
		return -1
	}
	if ix == DKIX_EMPTY || old_value.IsNULL() {
		return 0
	}

	res = predicate(ts, old_value, arg)
	if res == -1 {
		return -1
	}

	if res > 0 {
		delitem_common(mp, hash, ix, old_value)
		return 1
	} else {
		return 0
	}
}

/* This function promises that the predicate -> deletion sequence is atomic
 * (i.e. protected by the GIL or the per-dict mutex in free threaded builds),
 * assuming the predicate itself doesn't release the GIL (or cause re-entrancy
 * which would release the per-dict mutex)
 */
func _PyDict_DelItemIf(ts *ThreadState, op, key Value,
	predicate func(ts *ThreadState, value Value, arg any) int, arg any) int {
	return delitemif_lock_held(ts, op, key, predicate, arg)
}

// _PyDict_ReplaceItemIf replaces key's value with replacement only when
// it still is expected, without looking the key up a second time: identity
// is the test, so equality cannot run Python code. It returns 1 when it
// replaced, 0 when the key is missing or has another value, and -1 on error.
func _PyDict_ReplaceItemIf(ts *ThreadState, op, key, expected, replacement Value) int {
	hash := PyObject_Hash(ts, key)
	if hash == -1 {
		return -1
	}
	mp := asDict(op)
	var current Value
	ix := _Py_dict_lookup(ts, mp, key, hash, &current)
	if ix == DKIX_ERROR {
		return -1
	}
	if !Is(current, expected) {
		return 0
	}
	typeDictWriteKey(mp, key, current, replacement)
	if DK_IS_UNICODE(mp.maKeys) {
		DK_UNICODE_ENTRIES(mp.maKeys)[ix].meValue = replacement
	} else {
		DK_ENTRIES(mp.maKeys)[ix].meValue = replacement
	}
	return 1
}

func clear_lock_held(op Value) {
	var mp *DictObject
	var oldkeys *PyDictKeysObject

	if !PyDict_Check(op) {
		return
	}
	mp = asDict(op)
	oldkeys = mp.maKeys
	if oldkeys == Py_EMPTY_KEYS {
		return
	}
	typeDictWrite(mp)
	/* Empty the dict... */
	// We don't inc ref empty keys because they're immortal
	mp.maUsed = 0
	mp.maKeys = Py_EMPTY_KEYS
	noteDictMutation(mp)
	dictkeys_release(oldkeys)
}

func _PyDict_Clear_LockHeld(op Value) {
	clear_lock_held(op)
}

// PyDict_Clear removes every item of op.
func PyDict_Clear(op Value) {
	clear_lock_held(op)
}

/* Internal version of PyDict_Next that returns a hash value in addition
 * to the key and value.
 * Return 1 on success, return 0 when the reached the end of the dictionary
 * (or if op is not a dictionary)
 */
func _PyDict_Next(op Value, ppos *int, pkey, pvalue *Value, phash *Py_hash_t) bool {
	var i int
	var mp *DictObject
	var key, value Value
	var hash Py_hash_t

	if !PyAnyDict_Check(op) {
		return false
	}

	mp = asDict(op)
	i = *ppos
	n := int(mp.maKeys.dkNentries)
	if i < 0 || i >= n {
		return false
	}
	if DK_IS_UNICODE(mp.maKeys) {
		entries := DK_UNICODE_ENTRIES(mp.maKeys)
		for i < n && entries[i].meValue.IsNULL() {
			i++
		}
		if i >= n {
			return false
		}
		key = entries[i].key()
		hash = unicode_get_hash(key)
		value = entries[i].meValue
	} else {
		entries := DK_ENTRIES(mp.maKeys)
		for i < n && entries[i].meValue.IsNULL() {
			i++
		}
		if i >= n {
			return false
		}
		key = entries[i].key()
		hash = entries[i].tableKey().hash()
		value = entries[i].meValue
	}
	*ppos = i + 1
	if pkey != nil {
		*pkey = key
	}
	if pvalue != nil {
		*pvalue = value
	}
	if phash != nil {
		*phash = hash
	}
	return true
}

/*
 * Iterate over a dict.  Use like so:
 *
 *     Py_ssize_t i;
 *     PyObject *key, *value;
 *     i = 0;   # important!  i should not otherwise be changed by you
 *     while (PyDict_Next(yourdict, &i, &key, &value)) {
 *         Refer to borrowed references in key and value.
 *     }
 *
 * Return 1 on success, return 0 when the reached the end of the dictionary
 * (or if op is not a dictionary)
 *
 * CAUTION:  In general, it isn't safe to use PyDict_Next in a loop that
 * mutates the dict.  One exception:  it is safe if the loop merely changes
 * the values associated with the keys (but doesn't insert new keys or
 * delete keys), via PyDict_SetItem().
 */
func PyDict_Next(op Value, ppos *int, pkey, pvalue *Value) bool {
	return _PyDict_Next(op, ppos, pkey, pvalue, nil)
}

/* Internal version of dict.pop(). */
func _PyDict_Pop_KnownHash(ts *ThreadState, mp *DictObject, key Value, hash Py_hash_t,
	result *Value) int {
	if mp.maUsed == 0 {
		if result != nil {
			*result = NULL
		}
		return 0
	}

	var old_value Value
	ix := _Py_dict_lookup(ts, mp, key, hash, &old_value)
	if ix == DKIX_ERROR {
		if result != nil {
			*result = NULL
		}
		return -1
	}

	if ix == DKIX_EMPTY || old_value.IsNULL() {
		if result != nil {
			*result = NULL
		}
		return 0
	}

	delitem_common(mp, hash, ix, old_value)

	if result != nil {
		*result = old_value
	}
	return 1
}

func pop_lock_held(ts *ThreadState, op, key Value, result *Value) int {
	if !PyDict_Check(op) {
		if result != nil {
			*result = NULL
		}
		if PyFrozenDict_Check(op) {
			frozendict_does_not_support(ts, "deletion")
		} else {
			PyErr_BadInternalCall(ts)
		}
		return -1
	}
	dict := asDict(op)

	if dict.maUsed == 0 {
		if result != nil {
			*result = NULL
		}
		return 0
	}

	hash := setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, op, key)
		if result != nil {
			*result = NULL
		}
		return -1
	}
	return _PyDict_Pop_KnownHash(ts, dict, key, hash, result)
}

// PyDict_Pop removes key from op: it returns 1 when the key was present
// (and sets *result, when result is not nil, to its value), 0 when it was
// missing (and sets *result to NULL) without raising, and -1 with an
// exception set.
func PyDict_Pop(ts *ThreadState, op, key Value, result *Value) int {
	return pop_lock_held(ts, op, key, result)
}

// PyDict_PopString is PyDict_Pop for a key given as a Go string.
func PyDict_PopString(ts *ThreadState, op Value, key string, result *Value) int {
	key_obj := PyUnicode_FromString(key)
	if key_obj.IsNULL() {
		if result != nil {
			*result = NULL
		}
		return -1
	}

	res := PyDict_Pop(ts, op, key_obj, result)
	return res
}

func dict_pop_default(ts *ThreadState, dict, key, default_value Value) Value {
	var result Value
	if PyDict_Pop(ts, dict, key, &result) == 0 {
		if !default_value.IsNULL() {
			return default_value
		}
		_PyErr_SetKeyError(ts, key)
		return NULL
	}
	return result
}

// _PyDict_Pop is dict.pop(key, default_value); default_value NULL raises
// KeyError for a missing key.
func _PyDict_Pop(ts *ThreadState, dict, key, default_value Value) Value {
	return dict_pop_default(ts, dict, key, default_value)
}

func dict_dict_fromkeys(ts *ThreadState, mp *DictObject, iterable, value Value) *DictObject {
	var oldvalue Value
	pos := 0
	var key Value
	var hash Py_hash_t
	unicode := DK_IS_UNICODE(asDict(iterable).maKeys)
	new_size := max(
		estimate_log2_keysize(PyDict_GET_SIZE(asDict(iterable))),
		DK_LOG_SIZE(mp.maKeys))
	if dictresize(ts, mp, new_size, unicode) != 0 {
		return nil
	}

	for _PyDict_Next(iterable, &pos, &key, &oldvalue, &hash) {
		if insertdict(ts, mp, key, hash, value) != 0 {
			return nil
		}
	}
	return mp
}

func dict_set_fromkeys(ts *ThreadState, mp *DictObject, iterable, value Value) *DictObject {
	pos := 0
	var key Value
	var hash Py_hash_t
	new_size := max(
		estimate_log2_keysize(PySet_GET_SIZE(iterable)),
		DK_LOG_SIZE(mp.maKeys))
	if dictresize(ts, mp, new_size, false) != 0 {
		return nil
	}

	for _PySet_NextEntryRef(iterable, &pos, &key, &hash) {
		if insertdict(ts, mp, key, hash, value) != 0 {
			return nil
		}
	}
	return mp
}

/* Internal version of dict.from_keys().  It is subclass-friendly. */
func _PyDict_FromKeys(ts *ThreadState, cls, iterable, value Value) Value {
	var it Value /* iter(iterable) */
	var d Value
	needCopy := false

	if asType(cls) == &PyFrozenDict_Type {
		// gh-151722: the frozendict is filled before it can be shared.
		d = new_frozendict(Py_EMPTY_KEYS, 0)
	} else {
		// Dict subclass, or frozendict subclass which overrides
		// the constructor.
		d = _PyObject_CallNoArgs(ts, cls)
	}
	if d.IsNULL() {
		return NULL
	}

	// gh-151722: when the constructor of cls returned a frozendict, the
	// keys go into a copy of it, and the result is cls(that copy).
	// orochi: there is no GC tracking to distinguish the exact-type case
	// with; what matters is only whether cls itself produced d.
	if !PyDict_CheckExact(d) && PyFrozenDict_Check(d) && asType(cls) != &PyFrozenDict_Type {
		needCopy = true

		copy := new_frozendict(Py_EMPTY_KEYS, 0)
		if dict_merge(ts, copy, d, 1, nil) < 0 {
			return NULL
		}
		d = copy
	}

	done := false
	if PyDict_CheckExact(d) || PyFrozenDict_CheckExact(d) {
		mp := asDict(d)
		if PyAnyDict_CheckExact(iterable) {
			if dict_dict_fromkeys(ts, mp, iterable, value) == nil {
				return NULL
			}
			done = true
		} else if PyAnySet_CheckExact(iterable) {
			if dict_set_fromkeys(ts, mp, iterable, value) == nil {
				return NULL
			}
			done = true
		}
	}

	if !done {
		it = PyObject_GetIter(ts, iterable)
		if it.IsNULL() {
			return NULL
		}

		// A dict or frozendict is filled in place: it is exact, or the
		// frozendict copy made above, neither of which can be shared yet.
		if PyDict_CheckExact(d) || PyFrozenDict_Check(d) {
			for {
				var key Value
				status := PyIter_NextItem(ts, it, &key)
				if status < 0 {
					return NULL
				}
				if status == 0 {
					break
				}
				if setitem_lock_held(ts, asDict(d), key, value) < 0 {
					return NULL
				}
			}
		} else {
			for {
				var key Value
				status := PyIter_NextItem(ts, it, &key)
				if status < 0 {
					return NULL
				}
				if status == 0 {
					break
				}
				if PyObject_SetItem(ts, d, key, value) < 0 {
					return NULL
				}
			}
		}
	}

	if needCopy {
		return PyObject_CallOneArg(ts, cls, d)
	}
	return d
}

/* Methods */

func dict_repr_lock_held(ts *ThreadState, self Value) Value {
	mp := asDict(self)
	var key, value Value
	var writer *PyUnicodeWriter
	var prealloc int
	var i int
	var first bool

	res := reprEnterItems(ts, self, 2*mp.maUsed)
	if res != 0 {
		if res > 0 {
			return PyUnicode_FromString("{...}")
		}
		return NULL
	}

	if mp.maUsed == 0 {
		Py_ReprLeave(ts, self)
		return PyUnicode_FromString("{}")
	}

	// "{" + "1: 2" + ", 3: 4" * (len - 1) + "}"
	prealloc = 1 + 4 + 6*(mp.maUsed-1) + 1
	writer = PyUnicodeWriter_Create(ts, prealloc)
	if writer == nil {
		goto error
	}

	if PyUnicodeWriter_WriteChar(ts, writer, '{') < 0 {
		goto error
	}

	/* Do repr() on each key+value pair, and insert ": " between them.
	   Note that repr may mutate the dict. */
	i = 0
	first = true
	for _PyDict_Next(self, &i, &key, &value, nil) {
		if !first {
			// Write ", "
			if PyUnicodeWriter_WriteChar(ts, writer, ',') < 0 {
				goto error
			}
			if PyUnicodeWriter_WriteChar(ts, writer, ' ') < 0 {
				goto error
			}
		}
		first = false

		// Write repr(key)
		if PyUnicodeWriter_WriteRepr(ts, writer, key) < 0 {
			goto error
		}

		// Write ": "
		if PyUnicodeWriter_WriteChar(ts, writer, ':') < 0 {
			goto error
		}
		if PyUnicodeWriter_WriteChar(ts, writer, ' ') < 0 {
			goto error
		}

		// Write repr(value)
		if PyUnicodeWriter_WriteRepr(ts, writer, value) < 0 {
			goto error
		}
	}

	if PyUnicodeWriter_WriteChar(ts, writer, '}') < 0 {
		goto error
	}

	Py_ReprLeave(ts, self)

	return PyUnicodeWriter_Finish(ts, writer)

error:
	Py_ReprLeave(ts, self)
	PyUnicodeWriter_Discard(writer)
	return NULL
}

func dict_repr(ts *ThreadState, self Value) Value {
	return dict_repr_lock_held(ts, self)
}

func dict_length(ts *ThreadState, self Value) int {
	return asDict(self).maUsed
}

func dict_subscript(ts *ThreadState, self, key Value) Value {
	mp := asDict(self)
	var ix int
	var hash Py_hash_t
	var value Value

	hash = setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, self, key)
		return NULL
	}
	ix = _Py_dict_lookup_threadsafe(ts, mp, key, hash, &value)
	if ix == DKIX_ERROR {
		return NULL
	}
	if ix == DKIX_EMPTY || value.IsNULL() {
		if !PyAnyDict_CheckExact(self) {
			/* Look up __missing__ method if we're a subclass. */
			var missing, res Value
			missing = _PyObject_LookupSpecial(ts, self, _Py_ID.__missing__)
			if !missing.IsNULL() {
				res = PyObject_CallOneArg(ts, missing, key)
				return res
			} else if PyErr_Occurred(ts) != nil {
				return NULL
			}
		}
		_PyErr_SetKeyError(ts, key)
		return NULL
	}
	return value
}

func dict_ass_sub(ts *ThreadState, mp, v, w Value) int {
	if w.IsNULL() {
		return PyDict_DelItem(ts, mp, v)
	} else {
		return PyDict_SetItem(ts, mp, v, w)
	}
}

// keys_lock_held returns the list of the keys of dict.
func keys_lock_held(ts *ThreadState, dict Value) Value {
	if dict.IsNULL() || !PyAnyDict_Check(dict) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	mp := asDict(dict)
	var v *ListObject
	var n int

	n = mp.maUsed
	v = PyList_New(n)
	// orochi: CPython starts over when allocating the list resized the
	// dict (a garbage collection ran code); Go's allocation runs none.

	/* Nothing we do below makes any function calls. */
	j, pos := 0, 0
	var key Value
	for _PyDict_Next(dict, &pos, &key, nil, nil) {
		v.ObItem[j] = key
		j++
	}
	return v.value()
}

// PyDict_Keys returns the list of the keys of dict.
func PyDict_Keys(ts *ThreadState, dict Value) Value {
	return keys_lock_held(ts, dict)
}

// values_lock_held returns the list of the values of dict. orochi: see
// keys_lock_held.
func values_lock_held(ts *ThreadState, dict Value) Value {
	if dict.IsNULL() || !PyAnyDict_Check(dict) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	mp := asDict(dict)
	var v *ListObject
	var n int

	n = mp.maUsed
	v = PyList_New(n)

	/* Nothing we do below makes any function calls. */
	j, pos := 0, 0
	var value Value
	for _PyDict_Next(dict, &pos, nil, &value, nil) {
		v.ObItem[j] = value
		j++
	}
	return v.value()
}

// PyDict_Values returns the list of the values of dict. orochi: see
// PyDict_Keys.
func PyDict_Values(ts *ThreadState, dict Value) Value {
	return values_lock_held(ts, dict)
}

// items_lock_held returns the list of the (key, value) tuples of dict.
// orochi: see keys_lock_held.
func items_lock_held(ts *ThreadState, dict Value) Value {
	if dict.IsNULL() || !PyAnyDict_Check(dict) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	mp := asDict(dict)
	var v *ListObject
	var n int

	/* Preallocate the list of tuples, to avoid allocations during
	 * the loop over the items, which could trigger GC, which
	 * could resize the dict. :-(
	 */
	n = mp.maUsed
	v = PyList_New(n)

	/* Nothing we do below makes any function calls. */
	j, pos := 0, 0
	var key, value Value
	for _PyDict_Next(dict, &pos, &key, &value, nil) {
		v.ObItem[j] = PyTuple_Pack(key, value)
		j++
	}
	return v.value()
}

// PyDict_Items returns the list of the (key, value) tuples of dict.
func PyDict_Items(ts *ThreadState, dict Value) Value {
	return items_lock_held(ts, dict)
}

const dict_fromkeys__doc__ = "fromkeys($type, iterable, value=None, /)\n" +
	"--\n" +
	"\n" +
	"Create a new dictionary with keys from iterable and values set to value."

// dict_fromkeys is the clinic wrapper of dict.fromkeys (a class method).
func dict_fromkeys(ts *ThreadState, type_ Value, args []Value) Value {
	var return_value Value
	var iterable Value
	value := Py_None
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "fromkeys", nargs, 1, 2) {
		goto exit
	}
	iterable = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	value = args[1]
skip_optional:
	return_value = dict_fromkeys_impl(ts, asType(type_), iterable, value)
exit:
	return return_value
}

/*[clinic input]
@classmethod
dict.fromkeys
    iterable: object
    value: object=None
    /

Create a new dictionary with keys from iterable and values set to value.
[clinic start generated code]*/

func dict_fromkeys_impl(ts *ThreadState, type_ *TypeObject, iterable, value Value) Value {
	return _PyDict_FromKeys(ts, typeValue(type_), iterable, value)
}

/* Single-arg dict update; used by dict_update_common and operators. */
func dict_update_arg(ts *ThreadState, self, arg Value) int {
	if PyAnyDict_CheckExact(arg) {
		return dict_merge(ts, self, arg, 1, nil)
	}
	has_keys := PyObject_HasAttrWithError(ts, arg, _Py_ID.keys.value())
	if has_keys < 0 {
		return -1
	}
	if has_keys != 0 {
		return dict_merge(ts, self, arg, 1, nil)
	}
	return dict_merge_from_seq2(ts, self, arg, 1)
}

func dict_update_common(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject,
	methname string) int {
	var arg Value
	result := 0

	if !PyArg_UnpackTuple(ts, args, methname, 0, 1, &arg) {
		result = -1
	} else if !arg.IsNULL() {
		result = dict_update_arg(ts, self, arg)
	}

	if result == 0 && kwds != nil {
		if PyArg_ValidateKeywordArguments(ts, kwds.value()) {
			result = dict_merge(ts, self, kwds.value(), 1, nil)
		} else {
			result = -1
		}
	}
	return result
}

/*
Note: dict.update() uses the METH_VARARGS|METH_KEYWORDS calling convention.

	Using METH_FASTCALL|METH_KEYWORDS would make dict.update(**dict2) calls
	slower, see the issue #29312.
*/
func dict_update(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	if dict_update_common(ts, self, args, kwds, "update") != -1 {
		return Py_None
	}
	return NULL
}

/* Update unconditionally replaces existing items.
   Merge has a 3rd argument 'override'; if set, it acts like Update,
   otherwise it leaves existing items unchanged.

   PyDict_{Update,Merge} update/merge from a mapping object.

   PyDict_MergeFromSeq2 updates/merges from any iterable object
   producing iterable objects of length 2.
*/

func merge_from_seq2_lock_held(ts *ThreadState, d, seq2 Value, override int) int {
	var it Value   /* iter(seq2) */
	var i int      /* index into seq2 of current element */
	var item Value /* seq2[i] */
	var fast Value /* item as a 2-tuple or 2-list */

	it = PyObject_GetIter(ts, seq2)
	if it.IsNULL() {
		return -1
	}

	for i = 0; ; i++ {
		var key, value Value
		var n int

		fast = NULL
		item = PyIter_Next(ts, it)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				goto Fail
			}
			break
		}

		/* Convert item to sequence, and verify length 2. */
		fast = PySequence_Fast(ts, item, "object is not iterable")
		if fast.IsNULL() {
			if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				_PyErr_FormatNote(ts,
					"Cannot convert dictionary update "+
						"sequence element #%zd to a sequence",
					i)
			}
			goto Fail
		}
		n = len(PySequence_Fast_ITEMS(fast)) // PySequence_Fast_GET_SIZE
		if n != 2 {
			PyErr_Format(ts, PyExc_ValueError,
				"dictionary update sequence element #%zd "+
					"has length %zd; 2 is required",
				i, n)
			goto Fail
		}

		/* Update/merge with this (key, value) pair. */
		key = PySequence_Fast_ITEMS(fast)[0]
		value = PySequence_Fast_ITEMS(fast)[1]
		if override != 0 {
			if setitem_lock_held(ts, asDict(d), key, value) < 0 {
				goto Fail
			}
		} else {
			if dict_setdefault_ref_lock_held(ts, d, key, value, nil) < 0 {
				goto Fail
			}
		}
	}

	i = 0
	goto Return
Fail:
	i = -1
Return:
	return i
}

// dict_merge_from_seq2 is PyDict_MergeFromSeq2 without the check of the
// target: the constructor of a frozendict fills it through here.
func dict_merge_from_seq2(ts *ThreadState, d, seq2 Value, override int) int {
	return merge_from_seq2_lock_held(ts, d, seq2, override)
}

// PyDict_MergeFromSeq2 merges into d the (key, value) pairs of the
// iterable seq2; with override 0 it keeps the values of keys d has.
func PyDict_MergeFromSeq2(ts *ThreadState, d, seq2 Value, override int) int {
	if !PyDict_Check(d) {
		if PyFrozenDict_Check(d) {
			frozendict_does_not_support(ts, "assignment")
		} else {
			PyErr_BadInternalCall(ts)
		}
		return -1
	}
	return dict_merge_from_seq2(ts, d, seq2, override)
}

// dict_dict_merge returns 0 on success, -1 with an exception on error,
// and -2 without one when dupkey is not nil and other has a key mp has;
// the key is in dupkey then.
func dict_dict_merge(ts *ThreadState, mp, other *DictObject, override int, dupkey *Value) int {
	if other == mp || other.maUsed == 0 {
		/* a.update(a) or a.update({}); nothing to do */
		return 0
	}
	if mp.maUsed == 0 {
		/* Since the target dict is empty, PyDict_GetItem()
		 * always returns NULL.  Setting override to 1
		 * skips the unnecessary test.
		 */
		override = 1
		okeys := other.maKeys

		// If other is clean, combined, and just allocated, just clone it.
		if other.maUsed == int(okeys.dkNentries) &&
			(DK_LOG_SIZE(okeys) == PyDict_LOG_MINSIZE ||
				USABLE_FRACTION(DK_SIZE(okeys)/2) < other.maUsed) {
			// orochi: the PyMem_Malloc of clone_combined_dict_keys fails
			// past allocTooLarge's bound.
			if allocTooLarge(dictKeysBytes(DK_LOG_SIZE(okeys), DK_IS_UNICODE(okeys))) {
				PyErr_NoMemory(ts)
				return -1
			}
			keys := clone_combined_dict_keys(other)

			typeDictWrite(mp)
			oldkeys := mp.maKeys
			mp.maKeys = keys
			mp.maUsed = other.maUsed
			noteDictMutation(mp)
			dictkeys_release(oldkeys)
			return 0
		}
	}
	/* Do one big resize at the start, rather than
	 * incrementally resizing as we insert new items.  Expect
	 * that there will be no (or few) overlapping keys.
	 */
	if USABLE_FRACTION(DK_SIZE(mp.maKeys)) < other.maUsed {
		unicode := DK_IS_UNICODE(other.maKeys)
		if dictresize(ts, mp,
			estimate_log2_keysize(mp.maUsed+other.maUsed),
			unicode) != 0 {
			return -1
		}
	}

	orig_size := other.maUsed
	pos := 0
	var hash Py_hash_t
	var key, value Value

	for _PyDict_Next(other.value(), &pos, &key, &value, &hash) {
		err := 0
		if override == 1 {
			err = insertdict(ts, mp, key, hash, value)
		} else {
			err = _PyDict_Contains_KnownHash(ts, mp.value(), key, hash)
			if err == 0 {
				err = insertdict(ts, mp, key, hash, value)
			} else if err > 0 {
				if dupkey != nil {
					*dupkey = key
					return -2
				}
				err = 0
			}
		}
		if err != 0 {
			return -1
		}

		if orig_size != other.maUsed {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"dict mutated during update")
			return -1
		}
	}
	return 0
}

func dict_merge(ts *ThreadState, a, b Value, override int, dupkey *Value) int {
	var mp, other *DictObject

	/* We accept for the argument either a concrete dictionary object,
	 * or an abstract "mapping" object.  For the former, we can do
	 * things quite efficiently.  For the latter, we only require that
	 * PyMapping_Keys() and PyObject_GetItem() be supported.
	 */
	mp = asDict(a)
	res := 0
	if PyAnyDict_Check(b) && isFunc(Py_TYPE(b).TpIter, getiterfunc(dict_iter)) {
		other = asDict(b)
		return dict_dict_merge(ts, mp, other, override, dupkey)
	} else {
		/* Do it the generic, slower way */
		var keys, iter, key, value Value
		var status int

		keys = PyMapping_Keys(ts, b)
		if keys.IsNULL() {
			/* Docstring says this is equivalent to E.keys() so
			 * if E doesn't have a .keys() method we want
			 * AttributeError to percolate up.  Might as well
			 * do the same for any other error.
			 */
			res = -1
			goto slow_exit
		}

		iter = PyObject_GetIter(ts, keys)
		if iter.IsNULL() {
			res = -1
			goto slow_exit
		}

		for key = PyIter_Next(ts, iter); !key.IsNULL(); key = PyIter_Next(ts, iter) {
			if override != 1 {
				status = PyDict_Contains(ts, a, key)
				if status != 0 {
					if status > 0 {
						if dupkey == nil {
							continue
						}
						*dupkey = key
						res = -2
					} else {
						res = -1
					}
					goto slow_exit
				}
			}
			value = PyObject_GetItem(ts, b, key)
			if value.IsNULL() {
				res = -1
				goto slow_exit
			}
			status = setitem_lock_held(ts, mp, key, value)
			if status < 0 {
				res = -1
				goto slow_exit
			}
		}
		if PyErr_Occurred(ts) != nil {
			/* Iterator completed, via error */
			res = -1
			goto slow_exit
		}

	slow_exit:
		return res
	}
}

// dict_merge_api validates the target of the public merge operations:
// a must be a dict, and a frozendict refused with its TypeError, before
// dict_merge, which its internal callers enter directly.
func dict_merge_api(ts *ThreadState, a, b Value, override int, dupkey *Value) int {
	if a.IsNULL() || !PyDict_Check(a) || b.IsNULL() {
		if !a.IsNULL() && PyFrozenDict_Check(a) {
			frozendict_does_not_support(ts, "assignment")
		} else {
			PyErr_BadInternalCall(ts)
		}
		return -1
	}
	return dict_merge(ts, a, b, override, dupkey)
}

// PyDict_Update updates a with the items of the mapping b.
func PyDict_Update(ts *ThreadState, a, b Value) int {
	return dict_merge_api(ts, a, b, 1, nil)
}

// PyDict_Merge merges the items of the mapping b into a; with override 0
// it keeps the values of keys a has.
func PyDict_Merge(ts *ThreadState, a, b Value, override int) int {
	/* XXX Deprecate override not in (0, 1). */
	o := 0
	if override != 0 {
		o = 1
	}
	return dict_merge_api(ts, a, b, o, nil)
}

// _PyDict_MergeUniq merges the items of the mapping b into a; it returns
// -2 without an exception, the key in dupkey, when a already has a key of
// b.
func _PyDict_MergeUniq(ts *ThreadState, a, b Value, dupkey *Value) int {
	return dict_merge_api(ts, a, b, 2, dupkey)
}

const dict_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a shallow copy of the dict."

func dict_copy(ts *ThreadState, self Value) Value {
	return dict_copy_impl(ts, asDict(self))
}

/*[clinic input]
dict.copy

Return a shallow copy of the dict.
[clinic start generated code]*/

func dict_copy_impl(ts *ThreadState, self *DictObject) Value {
	return PyDict_Copy(ts, self.value())
}

// copy_lock_held copies o, a dict or a frozendict; the copy is an exact
// frozendict when asFrozendict, an exact dict otherwise. orochi: no
// untracked copies (no cyclic GC), no split tables.
func copy_lock_held(ts *ThreadState, o Value, asFrozendict bool) Value {
	var copy Value
	var mp *DictObject

	mp = asDict(o)
	if mp.maUsed == 0 {
		/* The dict is empty; just return a new dict. */
		if asFrozendict {
			return new_frozendict(Py_EMPTY_KEYS, 0)
		}
		return PyDict_New()
	}

	if isFunc(Py_TYPE(o).TpIter, getiterfunc(dict_iter)) &&
		mp.maUsed >= (int(mp.maKeys.dkNentries)*2)/3 {
		/* Use fast-copy if:

		   (1) type(mp) doesn't override tp_iter; and

		   (2) 'mp' is not a split-dict; and

		   (3) if 'mp' is non-compact ('del' operation does not resize dicts),
		       do fast-copy only if it has at most 1/3 non-used keys.

		   The last condition (3) is important to guard against a pathological
		   case when a large dict is almost emptied with multiple del/pop
		   operations and copied after that.  In cases like this, we defer to
		   PyDict_Merge, which produces a compacted copy.
		*/
		// orochi: the PyMem_Malloc of clone_combined_dict_keys fails past
		// allocTooLarge's bound.
		if allocTooLarge(dictKeysBytes(DK_LOG_SIZE(mp.maKeys), DK_IS_UNICODE(mp.maKeys))) {
			return PyErr_NoMemory(ts)
		}
		keys := clone_combined_dict_keys(mp)
		var new Value
		if asFrozendict {
			new = new_frozendict(keys, 0)
		} else {
			new = new_dict(keys, 0)
		}

		asDict(new).maUsed = mp.maUsed
		return new
	}

	if asFrozendict {
		copy = new_frozendict(Py_EMPTY_KEYS, 0)
	} else {
		copy = PyDict_New()
	}
	if dict_merge(ts, copy, o, 1, nil) == 0 {
		return copy
	}
	return NULL
}

// anydict_copy copies o as PyDict_Copy does, but as a frozendict when o
// is one.
func anydict_copy(ts *ThreadState, o Value) Value {
	// orochi: o is a dict or a frozendict, and only the check of the first
	// is one test.
	return copy_lock_held(ts, o, !PyDict_Check(o))
}

// _PyDict_CopyAsDict copies o, a dict or a frozendict, into a new dict.
func _PyDict_CopyAsDict(ts *ThreadState, o Value) Value {
	return copy_lock_held(ts, o, false)
}

// PyDict_Copy returns a new dict with the items of o.
func PyDict_Copy(ts *ThreadState, o Value) Value {
	if o.IsNULL() || !PyDict_Check(o) {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	return copy_lock_held(ts, o, false)
}

// PyDict_Size returns the number of items of mp.
func PyDict_Size(ts *ThreadState, mp Value) int {
	if mp.IsNULL() || !PyAnyDict_Check(mp) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	return asDict(mp).maUsed
}

/* Return 1 if dicts equal, 0 if not, -1 if error.
 * Gets out as soon as any difference is detected.
 * Uses only Py_EQ comparison.
 */
func dict_equal_lock_held(ts *ThreadState, a, b *DictObject) int {
	var i int

	if a.maUsed != b.maUsed {
		/* can't be equal if # of entries differ */
		return 0
	}
	/* Same # of entries -- check all of 'em.  Exit early on any diff. */
	for i = 0; i < int(a.maKeys.dkNentries); i++ {
		var key, aval Value
		var hash Py_hash_t
		if DK_IS_UNICODE(a.maKeys) {
			ep := &DK_UNICODE_ENTRIES(a.maKeys)[i]
			key = ep.key()
			if key.IsNULL() {
				continue
			}
			hash = unicode_get_hash(key)
			aval = ep.meValue
		} else {
			ep := &DK_ENTRIES(a.maKeys)[i]
			key = ep.key()
			aval = ep.meValue
			hash = ep.tableKey().hash()
		}
		if !aval.IsNULL() {
			var cmp int
			var bval Value
			/* reuse the known hash value */
			_Py_dict_lookup(ts, b, key, hash, &bval)
			if bval.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return -1
				}
				return 0
			}
			cmp = PyObject_RichCompareBool(ts, aval, bval, Py_EQ)
			if cmp <= 0 { /* error or not equal */
				return cmp
			}
		}
	}
	return 1
}

func dict_equal(ts *ThreadState, a, b *DictObject) int {
	return dict_equal_lock_held(ts, a, b)
}

func dict_richcompare(ts *ThreadState, v, w Value, op int) Value {
	if _Py_CheckVisit(ts) {
		return NULL
	}
	var cmp int
	var res Value

	if !PyAnyDict_Check(v) || !PyAnyDict_Check(w) {
		res = Py_NotImplemented
	} else if op == Py_EQ || op == Py_NE {
		cmp = dict_equal(ts, asDict(v), asDict(w))
		if cmp < 0 {
			return NULL
		}
		if (cmp != 0) == (op == Py_EQ) {
			res = Py_True
		} else {
			res = Py_False
		}
	} else {
		res = Py_NotImplemented
	}
	return res
}

const dict___contains____doc__ = "__contains__($self, key, /)\n" +
	"--\n" +
	"\n" +
	"True if the dictionary has the specified key, else False."

func dict___contains__(ts *ThreadState, self, key Value) Value {
	var return_value Value

	return_value = dict___contains___impl(ts, asDict(self), key)

	return return_value
}

/*[clinic input]

@coexist
dict.__contains__

  key: object
  /

True if the dictionary has the specified key, else False.
[clinic start generated code]*/

func dict___contains___impl(ts *ThreadState, self *DictObject, key Value) Value {
	contains := PyDict_Contains(ts, self.value(), key)
	if contains < 0 {
		return NULL
	}
	if contains != 0 {
		return Py_True
	}
	return Py_False
}

const dict_get__doc__ = "get($self, key, default=None, /)\n" +
	"--\n" +
	"\n" +
	"Return the value for key if key is in the dictionary, else default."

func dict_get(ts *ThreadState, self Value, args []Value) Value {
	var return_value Value
	var key Value
	default_value := Py_None
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "get", nargs, 1, 2) {
		goto exit
	}
	key = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	default_value = args[1]
skip_optional:
	return_value = dict_get_impl(ts, asDict(self), key, default_value)
exit:
	return return_value
}

/*[clinic input]
dict.get

    key: object
    default: object = None
    /

Return the value for key if key is in the dictionary, else default.
[clinic start generated code]*/

func dict_get_impl(ts *ThreadState, self *DictObject, key, default_value Value) Value {
	var val Value
	var hash Py_hash_t
	var ix int

	hash = setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, self.value(), key)
		return NULL
	}
	ix = _Py_dict_lookup_threadsafe(ts, self, key, hash, &val)
	if ix == DKIX_ERROR {
		return NULL
	}
	if ix == DKIX_EMPTY || val.IsNULL() {
		val = default_value
	}
	return val
}

// dict_setdefault_ref_lock_held inserts key with default_value unless d
// has it: 0 when it inserted, 1 when the key was present, -1 on error; it
// sets *result (when result is not nil) to the value of key.
// orochi: no incref_result (reference counts).
func dict_setdefault_ref_lock_held(ts *ThreadState, d, key, default_value Value,
	result *Value) int {
	var value Value
	var hash Py_hash_t
	var ix int

	if !PyDict_Check(d) {
		if PyFrozenDict_Check(d) {
			frozendict_does_not_support(ts, "assignment")
		} else {
			PyErr_BadInternalCall(ts)
		}
		if result != nil {
			*result = NULL
		}
		return -1
	}
	mp := asDict(d)

	hash = setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, d, key)
		if result != nil {
			*result = NULL
		}
		return -1
	}

	if mp.maKeys == Py_EMPTY_KEYS {
		if insert_to_emptydict(mp, key, hash, default_value) < 0 {
			if result != nil {
				*result = NULL
			}
			return -1
		}
		if result != nil {
			*result = default_value
		}
		return 0
	}

	ix = _Py_dict_lookup(ts, mp, key, hash, &value)
	if ix == DKIX_ERROR {
		if result != nil {
			*result = NULL
		}
		return -1
	}

	if ix == DKIX_EMPTY {
		value = default_value

		typeDictWriteKey(mp, key, NULL, value)
		// See comment to this function in insertdict.
		if insert_combined_dict(ts, mp, hash, key, value) < 0 {
			if result != nil {
				*result = NULL
			}
			return -1
		}

		mp.maUsed++
		noteDictMutation(mp)
		if result != nil {
			*result = value
		}
		return 0
	}

	if result != nil {
		*result = value
	}
	return 1
}

// PyDict_SetDefaultRef inserts key with default_value unless d has it:
// 0 when it inserted, 1 when the key was present, -1 on error; it sets
// *result (when result is not nil) to the value of key.
func PyDict_SetDefaultRef(ts *ThreadState, d, key, default_value Value, result *Value) int {
	return dict_setdefault_ref_lock_held(ts, d, key, default_value, result)
}

// PyDict_SetDefault is d.setdefault(key, defaultobj).
func PyDict_SetDefault(ts *ThreadState, d, key, defaultobj Value) Value {
	var result Value
	dict_setdefault_ref_lock_held(ts, d, key, defaultobj, &result)
	return result
}

const dict_setdefault__doc__ = "setdefault($self, key, default=None, /)\n" +
	"--\n" +
	"\n" +
	"Insert key with a value of default if key is not in the dictionary.\n" +
	"\n" +
	"Return the value for key if key is in the dictionary, else default."

func dict_setdefault(ts *ThreadState, self Value, args []Value) Value {
	var return_value Value
	var key Value
	default_value := Py_None
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "setdefault", nargs, 1, 2) {
		goto exit
	}
	key = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	default_value = args[1]
skip_optional:
	return_value = dict_setdefault_impl(ts, asDict(self), key, default_value)
exit:
	return return_value
}

/*[clinic input]
@critical_section
dict.setdefault

    key: object
    default: object = None
    /

Insert key with a value of default if key is not in the dictionary.

Return the value for key if key is in the dictionary, else default.
[clinic start generated code]*/

func dict_setdefault_impl(ts *ThreadState, self *DictObject, key, default_value Value) Value {
	var val Value
	dict_setdefault_ref_lock_held(ts, self.value(), key, default_value, &val)
	return val
}

const dict_clear__doc__ = "clear($self, /)\n" +
	"--\n" +
	"\n" +
	"Remove all items from the dict."

func dict_clear(ts *ThreadState, self Value) Value {
	return dict_clear_impl(ts, asDict(self))
}

/*[clinic input]
dict.clear

Remove all items from the dict.
[clinic start generated code]*/

func dict_clear_impl(ts *ThreadState, self *DictObject) Value {
	PyDict_Clear(self.value())
	return Py_None
}

const dict_pop__doc__ = "pop($self, key, default=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"D.pop(k[,d]) -> v, remove specified key and return the corresponding value.\n" +
	"\n" +
	"If the key is not found, return the default if given; otherwise,\n" +
	"raise a KeyError."

func dict_pop(ts *ThreadState, self Value, args []Value) Value {
	var return_value Value
	var key Value
	var default_value Value
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "pop", nargs, 1, 2) {
		goto exit
	}
	key = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	default_value = args[1]
skip_optional:
	return_value = dict_pop_impl(ts, asDict(self), key, default_value)
exit:
	return return_value
}

/*[clinic input]
dict.pop

    key: object
    default: object = NULL
    /

D.pop(k[,d]) -> v, remove specified key and return the corresponding value.

If the key is not found, return the default if given; otherwise,
raise a KeyError.
[clinic start generated code]*/

func dict_pop_impl(ts *ThreadState, self *DictObject, key, default_value Value) Value {
	return dict_pop_default(ts, self.value(), key, default_value)
}

const dict_popitem__doc__ = "popitem($self, /)\n" +
	"--\n" +
	"\n" +
	"Remove and return a (key, value) pair as a 2-tuple.\n" +
	"\n" +
	"Pairs are returned in LIFO (last-in, first-out) order.\n" +
	"Raises KeyError if the dict is empty."

func dict_popitem(ts *ThreadState, self Value) Value {
	var return_value Value

	return_value = dict_popitem_impl(ts, asDict(self))

	return return_value
}

/*[clinic input]
@critical_section
dict.popitem

Remove and return a (key, value) pair as a 2-tuple.

Pairs are returned in LIFO (last-in, first-out) order.
Raises KeyError if the dict is empty.
[clinic start generated code]*/

func dict_popitem_impl(ts *ThreadState, self *DictObject) Value {
	var i, j int
	var res *TupleObject

	/* Allocate the result tuple before checking the size.  Believe it
	 * or not, this allocation could trigger a garbage collection which
	 * could empty the dict, so if we checked the size first and that
	 * happened, the result would be an infinite loop (searching for an
	 * entry that no longer exists).  Note that the usual popitem()
	 * idiom is "while d: k, v = d.popitem()". so needing to throw the
	 * tuple away if the dict *is* empty isn't a significant
	 * inefficiency -- possible, but unlikely in practice.
	 */
	res = PyTuple_New(2)
	if self.maUsed == 0 {
		PyErr_SetString(ts, PyExc_KeyError, "popitem(): dictionary is empty")
		return NULL
	}

	/* Pop last item */
	var key, value Value
	var hash Py_hash_t
	typeDictWrite(self)
	if DK_IS_UNICODE(self.maKeys) {
		ep0 := DK_UNICODE_ENTRIES(self.maKeys)
		i = int(self.maKeys.dkNentries) - 1
		for i >= 0 && ep0[i].meValue.IsNULL() {
			i--
		}

		key = ep0[i].key()
		hash = unicode_get_hash(key)
		value = ep0[i].meValue
		ep0[i].meKey = nil
		ep0[i].meValue = NULL
	} else {
		ep0 := DK_ENTRIES(self.maKeys)
		i = int(self.maKeys.dkNentries) - 1
		for i >= 0 && ep0[i].meValue.IsNULL() {
			i--
		}

		key = ep0[i].key()
		hash = ep0[i].tableKey().hash()
		value = ep0[i].meValue
		ep0[i].setKey(tableKey{N: math.MaxUint64}) // me_hash = -1
		ep0[i].meValue = NULL
	}

	j = lookdict_index(self.maKeys, hash, i)
	dictkeys_set_index(self.maKeys, uint(j), DKIX_DUMMY)

	res.ObItem[0] = key
	res.ObItem[1] = value
	/* We can't dk_usable++ since there is DKIX_DUMMY in indices */
	self.maKeys.dkNentries = uint32(i)
	self.maUsed--
	noteDictMutation(self)
	return res.value()
}

// _PyDict_SizeOf_LockHeld is the size of mp in CPython's memory.
func _PyDict_SizeOf_LockHeld(mp *DictObject) int {
	res := Py_TYPE(mp.value()).TpBasicsize // _PyObject_SIZE(Py_TYPE(mp))
	/* If the dictionary is split, the keys portion is accounted-for
	   in the type object. */
	// orochi: Py_EMPTY_KEYS, whose dk_refcnt is immortal, is the only keys
	// object whose dk_refcnt is not 1.
	if mp.maKeys != Py_EMPTY_KEYS {
		res += _PyDict_KeysSize(mp.maKeys)
	}
	return res
}

// _PyDict_SizeOf is the size of mp in CPython's memory.
func _PyDict_SizeOf(mp *DictObject) int {
	return _PyDict_SizeOf_LockHeld(mp)
}

// _PyDict_KeysSize is the size of keys in CPython's memory.
func _PyDict_KeysSize(keys *PyDictKeysObject) int {
	es := sizeofPyDictUnicodeEntry
	if keys.dkKind == DICT_KEYS_GENERAL {
		es = sizeofPyDictKeyEntry
	}
	size := sizeofPyDictKeysObject
	size += 1 << keys.dkLog2IndexBytes
	size += USABLE_FRACTION(DK_SIZE(keys)) * es
	return size
}

const dict___sizeof____doc__ = "__sizeof__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the size of the dict in memory, in bytes."

func dict___sizeof__(ts *ThreadState, self Value) Value {
	return dict___sizeof___impl(ts, asDict(self))
}

/*[clinic input]
dict.__sizeof__

Return the size of the dict in memory, in bytes.
[clinic start generated code]*/

func dict___sizeof___impl(ts *ThreadState, self *DictObject) Value {
	return PyLong_FromSsize_t(_PyDict_SizeOf(self))
}

// _PyDict_Or is the nb_or of dict and the shared union of the two types:
// the copy of self, updated with other, exact dict or exact frozendict
// after the type of self.
func _PyDict_Or(ts *ThreadState, self, other Value) Value {
	if !PyAnyDict_Check(self) || !PyAnyDict_Check(other) {
		return Py_NotImplemented
	}
	new := anydict_copy(ts, self)
	if new.IsNULL() {
		return NULL
	}
	if dict_update_arg(ts, new, other) != 0 {
		return NULL
	}
	return new
}

// frozendict_or is the nb_or of frozendict: the unions with an empty
// exact frozendict operand return the other operand itself.
func frozendict_or(ts *ThreadState, self, other Value) Value {
	if PyFrozenDict_CheckExact(self) {
		// frozendict() | frozendict(...) => frozendict(...)
		if asDict(self).maUsed == 0 && PyFrozenDict_CheckExact(other) {
			return other
		}

		// frozendict(...) | frozendict() => frozendict(...)
		if PyAnyDict_CheckExact(other) && asDict(other).maUsed == 0 {
			return self
		}
	}

	return _PyDict_Or(ts, self, other)
}

func dict_ior(ts *ThreadState, self, other Value) Value {
	if dict_update_arg(ts, self, other) != 0 {
		return NULL
	}
	return self
}

const getitem__doc__ = "__getitem__($self, key, /)\n--\n\nReturn self[key]."

const update__doc__ = "D.update([E, ]**F) -> None.  Update D from mapping/iterable E and F.\n" +
	"If E is present and has a .keys() method, then does:  for k in E.keys(): D[k] = E[k]\n" +
	"If E is present and lacks a .keys() method, then does:  for k, v in E: D[k] = v\n" +
	"In either case, this is followed by: for k in F:  D[k] = F[k]"

/* Return 1 if `key` is in dict `op`, 0 if not, and -1 on error. */
func PyDict_Contains(ts *ThreadState, op, key Value) int {
	if !PyAnyDict_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	}

	hash := setHashFast(ts, key)
	if hash == -1 {
		dict_unhashable_type(ts, op, key)
		return -1
	}

	return _PyDict_Contains_KnownHash(ts, op, key, hash)
}

// PyDict_ContainsString is PyDict_Contains for a key given as a Go string.
func PyDict_ContainsString(ts *ThreadState, op Value, key string) int {
	key_obj := PyUnicode_FromString(key)
	if key_obj.IsNULL() {
		return -1
	}
	res := PyDict_Contains(ts, op, key_obj)
	return res
}

/* Internal version of PyDict_Contains used when the hash value is already known */
func _PyDict_Contains_KnownHash(ts *ThreadState, op, key Value, hash Py_hash_t) int {
	mp := asDict(op)
	var value Value
	var ix int

	ix = _Py_dict_lookup(ts, mp, key, hash, &value)
	if ix == DKIX_ERROR {
		return -1
	}
	if ix != DKIX_EMPTY && !value.IsNULL() {
		return 1
	}
	return 0
}

func dict_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	self := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if self.IsNULL() {
		return NULL
	}
	d := asDict(self)

	d.maUsed = 0
	// We don't inc ref empty keys because they're immortal
	d.maKeys = Py_EMPTY_KEYS
	return self
}

func dict_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	return dict_update_common(ts, self, args, kwds, "dict")
}

func dict_vectorcall(ts *ThreadState, type_ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if !_PyArg_CheckPositional(ts, "dict", nargs, 0, 1) {
		return NULL
	}

	self := dict_new(ts, asType(type_), nil, nil)
	if self.IsNULL() {
		return NULL
	}
	if nargs == 1 {
		if dict_update_arg(ts, self, args[0]) < 0 {
			return NULL
		}
		args = args[1:]
	}
	if kwnames != nil {
		for i := 0; i < PyTuple_GET_SIZE(kwnames); i++ {
			if PyDict_SetItem(ts, self, PyTuple_GET_ITEM(kwnames, i), args[i]) < 0 {
				return NULL
			}
		}
	}
	return self
}

func dict_iter(ts *ThreadState, self Value) Value {
	dict := asDict(self)
	return dictiter_new(dict, &PyDictIterKey_Type)
}

const dictionary_doc = "dict() -> new empty dictionary\n" +
	"dict(mapping) -> new dictionary initialized from a mapping object's\n" +
	"    (key, value) pairs\n" +
	"dict(iterable) -> new dictionary initialized as if via:\n" +
	"    d = {}\n" +
	"    for k, v in iterable:\n" +
	"        d[k] = v\n" +
	"dict(**kwargs) -> new dictionary initialized with the name=value pairs\n" +
	"    in the keyword argument list.  For example:  dict(one=1, two=2)"

/* For backward compatibility with old dictionary interface */

// PyDict_GetItemString is PyDict_GetItem for a key given as a Go string.
func PyDict_GetItemString(ts *ThreadState, v Value, key string) Value {
	var kv, rv Value
	kv = PyUnicode_FromString(key)
	if kv.IsNULL() {
		PyErr_FormatUnraisable(ts,
			"Exception ignored in PyDict_GetItemString(); consider using "+
				"PyDict_GetItemStringRef()")
		return NULL
	}
	rv = dict_getitem(ts, v, kv,
		"Exception ignored in PyDict_GetItemString(); consider using "+
			"PyDict_GetItemStringRef()")
	return rv // borrowed reference
}

// PyDict_GetItemStringRef is PyDict_GetItemRef for a key given as a Go
// string.
func PyDict_GetItemStringRef(ts *ThreadState, v Value, key string, result *Value) int {
	var key_obj Value
	if utf8.ValidString(key) {
		key_obj = PyUnicode_FromString(key)
	} else {
		// orochi: PyUnicode_FromString has no error; this raises C's.
		key_obj = PyUnicode_DecodeUTF8(ts, key, cstring{})
	}
	if key_obj.IsNULL() {
		*result = NULL
		return -1
	}
	res := PyDict_GetItemRef(ts, v, key_obj, result)
	return res
}

// PyDict_SetItemString is PyDict_SetItem for a key given as a Go string,
// which it interns.
func PyDict_SetItemString(ts *ThreadState, v Value, key string, item Value) int {
	var kv Value
	var err int
	kv = internedValue(ts, key) // PyUnicode_FromString, _PyUnicode_InternImmortal
	if kv.IsNULL() {
		return -1
	}
	err = PyDict_SetItem(ts, v, kv, item)
	return err
}

// PyDict_DelItemString is PyDict_DelItem for a key given as a Go string.
func PyDict_DelItemString(ts *ThreadState, v Value, key string) int {
	var kv Value
	var err int
	kv = PyUnicode_FromString(key)
	if kv.IsNULL() {
		return -1
	}
	err = PyDict_DelItem(ts, v, kv)
	return err
}

/* Dictionary iterator types */

// dictiterobject is an iterator over the keys, values or items of a dict,
// forward or reversed. orochi: no di_result, the result tuple CPython
// reuses when nothing else refers to it (dictiter_iternextitem).
type dictiterobject struct {
	Object
	diDict *DictObject /* Set to NULL when iterator is exhausted */
	diUsed int
	diPos  int
	len    int
}

var (
	PyDictIterKey_Type      TypeObject
	PyDictIterValue_Type    TypeObject
	PyDictIterItem_Type     TypeObject
	PyDictRevIterKey_Type   TypeObject
	PyDictRevIterItem_Type  TypeObject
	PyDictRevIterValue_Type TypeObject
	PyDictKeys_Type         TypeObject
	PyDictItems_Type        TypeObject
	PyDictValues_Type       TypeObject
)

// load_keys_nentries returns the number of entries of the table of mp.
func load_keys_nentries(mp *DictObject) int {
	return int(mp.maKeys.dkNentries)
}

func dictiter_new(dict *DictObject, itertype *TypeObject) Value {
	var used int
	di := &dictiterobject{Object: Object{ObType: itertype}}
	di.diDict = dict
	used = dict.maUsed
	di.diUsed = used
	di.len = used
	if itertype == &PyDictRevIterKey_Type ||
		itertype == &PyDictRevIterItem_Type ||
		itertype == &PyDictRevIterValue_Type {
		di.diPos = load_keys_nentries(dict) - 1
	} else {
		di.diPos = 0
	}
	return valueOf(di)
}

func dictiter_len(ts *ThreadState, self Value) Value {
	di := cast[dictiterobject](self.O)
	len := 0
	if di.diDict != nil && di.diUsed == di.diDict.maUsed {
		len = di.len
	}
	return PyLong_FromSize_t(uint(len))
}

// length_hint_doc and reduce_doc: setobject.go defines both with the same
// text.

func dictiter_iternextkey_lock_held(ts *ThreadState, d *DictObject, self Value) Value {
	di := cast[dictiterobject](self.O)
	var key Value
	var i int
	var k *PyDictKeysObject

	if di.diUsed != d.maUsed {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"dictionary changed size during iteration")
		di.diUsed = -1 /* Make this state sticky */
		return NULL
	}

	i = di.diPos
	k = d.maKeys
	n := int(k.dkNentries)
	if DK_IS_UNICODE(k) {
		entries := DK_UNICODE_ENTRIES(k)
		for i < n && entries[i].meValue.IsNULL() {
			i++
		}
		if i >= n {
			goto fail
		}
		key = entries[i].key()
	} else {
		entries := DK_ENTRIES(k)
		for i < n && entries[i].meValue.IsNULL() {
			i++
		}
		if i >= n {
			goto fail
		}
		key = entries[i].key()
	}
	// We found an element (key), but did not expect it
	if di.len == 0 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"dictionary keys changed during iteration")
		goto fail
	}
	di.diPos = i + 1
	di.len--
	return key

fail:
	di.diDict = nil
	return NULL
}

func dictiter_iternextkey(ts *ThreadState, self Value) Value {
	di := cast[dictiterobject](self.O)
	d := di.diDict

	if d == nil {
		return NULL
	}

	var value Value
	value = dictiter_iternextkey_lock_held(ts, d, self)

	return value
}

func dictiter_iternextvalue_lock_held(ts *ThreadState, d *DictObject, self Value) Value {
	di := cast[dictiterobject](self.O)
	var value Value
	var i int

	if di.diUsed != d.maUsed {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"dictionary changed size during iteration")
		di.diUsed = -1 /* Make this state sticky */
		return NULL
	}

	i = di.diPos
	n := int(d.maKeys.dkNentries)
	if DK_IS_UNICODE(d.maKeys) {
		entries := DK_UNICODE_ENTRIES(d.maKeys)
		for i < n && entries[i].meValue.IsNULL() {
			i++
		}
		if i >= n {
			goto fail
		}
		value = entries[i].meValue
	} else {
		entries := DK_ENTRIES(d.maKeys)
		for i < n && entries[i].meValue.IsNULL() {
			i++
		}
		if i >= n {
			goto fail
		}
		value = entries[i].meValue
	}
	// We found an element, but did not expect it
	if di.len == 0 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"dictionary keys changed during iteration")
		goto fail
	}
	di.diPos = i + 1
	di.len--
	return value

fail:
	di.diDict = nil
	return NULL
}

func dictiter_iternextvalue(ts *ThreadState, self Value) Value {
	di := cast[dictiterobject](self.O)
	d := di.diDict

	if d == nil {
		return NULL
	}

	var value Value
	value = dictiter_iternextvalue_lock_held(ts, d, self)

	return value
}

func dictiter_iternextitem_lock_held(ts *ThreadState, d *DictObject, self Value,
	out_key, out_value *Value) int {
	di := cast[dictiterobject](self.O)
	var key, value Value
	var i int

	if di.diUsed != d.maUsed {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"dictionary changed size during iteration")
		di.diUsed = -1 /* Make this state sticky */
		return -1
	}

	i = di.diPos

	n := int(d.maKeys.dkNentries)
	if DK_IS_UNICODE(d.maKeys) {
		entries := DK_UNICODE_ENTRIES(d.maKeys)
		for i < n && entries[i].meValue.IsNULL() {
			i++
		}
		if i >= n {
			goto fail
		}
		key = entries[i].key()
		value = entries[i].meValue
	} else {
		entries := DK_ENTRIES(d.maKeys)
		for i < n && entries[i].meValue.IsNULL() {
			i++
		}
		if i >= n {
			goto fail
		}
		key = entries[i].key()
		value = entries[i].meValue
	}
	// We found an element, but did not expect it
	if di.len == 0 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"dictionary keys changed during iteration")
		goto fail
	}
	di.diPos = i + 1
	di.len--
	if out_key != nil {
		*out_key = key
	}
	if out_value != nil {
		*out_value = value
	}
	return 0

fail:
	di.diDict = nil
	return -1
}

func dictiter_iternextitem(ts *ThreadState, self Value) Value {
	di := cast[dictiterobject](self.O)
	d := di.diDict

	if d == nil {
		return NULL
	}

	var key, value Value
	if dictiter_iternextitem_lock_held(ts, d, self, &key, &value) == 0 {
		// orochi: CPython reuses di_result when nothing else refers to it
		// (acquire_iter_result); without reference counts that is never
		// known, so each item is a new tuple.
		return PyTuple_Pack(key, value)
	}
	return NULL
}

/* dictreviter */

func dictreviter_iter_lock_held(ts *ThreadState, d *DictObject, self Value) Value {
	di := cast[dictiterobject](self.O)

	if di.diUsed != d.maUsed {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"dictionary changed size during iteration")
		di.diUsed = -1 /* Make this state sticky */
		return NULL
	}

	i := di.diPos
	k := d.maKeys
	var key, value Value

	if i < 0 {
		goto fail
	}
	if i >= int(k.dkNentries) {
		goto fail
	}
	if DK_IS_UNICODE(k) {
		entries := DK_UNICODE_ENTRIES(k)
		for entries[i].meValue.IsNULL() {
			i--
			if i < 0 {
				goto fail
			}
		}
		key = entries[i].key()
		value = entries[i].meValue
	} else {
		entries := DK_ENTRIES(k)
		for entries[i].meValue.IsNULL() {
			i--
			if i < 0 {
				goto fail
			}
		}
		key = entries[i].key()
		value = entries[i].meValue
	}
	// We found an element, but did not expect it
	if di.len == 0 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"dictionary keys changed during iteration")
		goto fail
	}
	di.diPos = i - 1
	di.len--

	if Py_IS_TYPE(self, &PyDictRevIterKey_Type) {
		return key
	} else if Py_IS_TYPE(self, &PyDictRevIterValue_Type) {
		return value
	} else if Py_IS_TYPE(self, &PyDictRevIterItem_Type) {
		// orochi: a new tuple each time, as in dictiter_iternextitem.
		return PyTuple_Pack(key, value)
	} else {
		panic("unreachable") // Py_UNREACHABLE()
	}

fail:
	di.diDict = nil
	return NULL
}

func dictreviter_iternext(ts *ThreadState, self Value) Value {
	di := cast[dictiterobject](self.O)
	d := di.diDict

	if d == nil {
		return NULL
	}

	var value Value
	value = dictreviter_iter_lock_held(ts, d, self)

	return value
}

const dict___reversed____doc__ = "__reversed__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a reverse iterator over the dict keys."

func dict___reversed__(ts *ThreadState, self Value) Value {
	return dict___reversed___impl(ts, asDict(self))
}

/*[clinic input]
dict.__reversed__

Return a reverse iterator over the dict keys.
[clinic start generated code]*/

func dict___reversed___impl(ts *ThreadState, self *DictObject) Value {
	return dictiter_new(self, &PyDictRevIterKey_Type)
}

func dictiter_reduce(ts *ThreadState, self Value) Value {
	di := cast[dictiterobject](self.O)
	/* copy the iterator state */
	tmp := *di
	list := PySequence_List(ts, valueOf(&tmp))
	if list.IsNULL() {
		return NULL
	}
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	if iter.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(iter, PyTuple_Pack(list)) // Py_BuildValue("N(N)", ...)
}

/***********************************************/
/* View objects for keys(), items(), values(). */
/***********************************************/

/* The instance lay-out is the same for all three; but the type differs. */

// _PyDictViewObject is a view of a dict.
type _PyDictViewObject struct {
	Object
	dvDict *DictObject
}

// PyDictKeys_Check reports whether op is a dict_keys.
func PyDictKeys_Check(op Value) bool { return PyObject_TypeCheck(op, &PyDictKeys_Type) }

// PyDictValues_Check reports whether op is a dict_values.
func PyDictValues_Check(op Value) bool { return PyObject_TypeCheck(op, &PyDictValues_Type) }

// PyDictItems_Check reports whether op is a dict_items.
func PyDictItems_Check(op Value) bool { return PyObject_TypeCheck(op, &PyDictItems_Type) }

/* This excludes Values, since they are not sets. */
func PyDictViewSet_Check(op Value) bool {
	return PyDictKeys_Check(op) || PyDictItems_Check(op)
}

func dictview_len(ts *ThreadState, self Value) int {
	dv := cast[_PyDictViewObject](self.O)
	len := 0
	if dv.dvDict != nil {
		len = dv.dvDict.maUsed
	}
	return len
}

// _PyDictView_New returns a view of type on dict.
func _PyDictView_New(ts *ThreadState, dict Value, type_ *TypeObject) Value {
	if dict.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if !PyAnyDict_Check(dict) {
		/* XXX Get rid of this restriction later */
		PyErr_Format(ts, PyExc_TypeError,
			"%s() requires a dict argument, not '%s'",
			type_.TpName, Py_TYPE(dict).TpName)
		return NULL
	}
	dv := &_PyDictViewObject{Object: Object{ObType: type_}}
	dv.dvDict = asDict(dict)
	return valueOf(dv)
}

func dictview_mapping(ts *ThreadState, view Value, closure any) Value {
	mapping := cast[_PyDictViewObject](view.O).dvDict.value()
	return PyDictProxy_New(ts, mapping)
}

/* TODO(guido): The views objects are not complete:

* support more set operations
* support arbitrary mappings?
  - either these should be static or exported in dictobject.h
  - if public then they should probably be in builtins
*/

/*
Return 1 if self is a subset of other, iterating over self;

	0 if not; -1 if an error occurred.
*/
func all_contained_in(ts *ThreadState, self, other Value) int {
	iter := PyObject_GetIter(ts, self)
	ok := 1

	if iter.IsNULL() {
		return -1
	}
	for {
		next := PyIter_Next(ts, iter)
		if next.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				ok = -1
			}
			break
		}
		ok = PySequence_Contains(ts, other, next)
		if ok <= 0 {
			break
		}
	}
	return ok
}

func dictview_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if _Py_CheckVisit(ts) {
		return NULL
	}
	var len_self, len_other int
	var ok int
	var result Value

	if !PyAnySet_Check(other) && !PyDictViewSet_Check(other) {
		return Py_NotImplemented
	}

	len_self = PyObject_Size(ts, self)
	if len_self < 0 {
		return NULL
	}
	len_other = PyObject_Size(ts, other)
	if len_other < 0 {
		return NULL
	}

	ok = 0
	switch op {

	case Py_NE, Py_EQ:
		if len_self == len_other {
			ok = all_contained_in(ts, self, other)
		}
		if op == Py_NE && ok >= 0 {
			if ok != 0 {
				ok = 0
			} else {
				ok = 1
			}
		}

	case Py_LT:
		if len_self < len_other {
			ok = all_contained_in(ts, self, other)
		}

	case Py_LE:
		if len_self <= len_other {
			ok = all_contained_in(ts, self, other)
		}

	case Py_GT:
		if len_self > len_other {
			ok = all_contained_in(ts, other, self)
		}

	case Py_GE:
		if len_self >= len_other {
			ok = all_contained_in(ts, other, self)
		}

	}
	if ok < 0 {
		return NULL
	}
	if ok != 0 {
		result = Py_True
	} else {
		result = Py_False
	}
	return result
}

func dictview_repr(ts *ThreadState, self Value) Value {
	var seq Value
	var result Value
	var rc int

	rc = Py_ReprEnter(ts, self)
	if rc != 0 {
		if rc > 0 {
			return PyUnicode_FromString("...")
		}
		return NULL
	}
	seq = PySequence_List(ts, self)
	if seq.IsNULL() {
		goto Done
	}
	result = PyUnicode_FromFormat(ts, "%s(%R)", Py_TYPE(self).TpName, seq)

Done:
	Py_ReprLeave(ts, self)
	return result
}

/*** dict_keys ***/

func dictkeys_iter(ts *ThreadState, self Value) Value {
	dv := cast[_PyDictViewObject](self.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return dictiter_new(dv.dvDict, &PyDictIterKey_Type)
}

func dictkeys_contains(ts *ThreadState, self, obj Value) int {
	dv := cast[_PyDictViewObject](self.O)
	if dv.dvDict == nil {
		return 0
	}
	return PyDict_Contains(ts, dv.dvDict.value(), obj)
}

// Create a set object from dictviews object.
// Returns a new reference.
// This utility function is used by set operations.
func dictviews_to_set(ts *ThreadState, self Value) Value {
	left := self
	if PyDictKeys_Check(self) {
		// PySet_New() has fast path for the dict object.
		dict := cast[_PyDictViewObject](self.O).dvDict.value()
		if PyAnyDict_CheckExact(dict) {
			left = dict
		}
	}
	return PySet_New(ts, left)
}

func dictviews_sub(ts *ThreadState, self, other Value) Value {
	result := dictviews_to_set(ts, self)
	if result.IsNULL() {
		return NULL
	}

	tmp := PyObject_CallMethodOneArg(ts,
		result, _Py_ID.difference_update.value(), other)
	if tmp.IsNULL() {
		return NULL
	}

	return result
}

// _PyDictView_Intersect is the & of dict views.
func _PyDictView_Intersect(ts *ThreadState, self, other Value) Value {
	var result Value
	var it Value
	var key Value
	var len_self int
	var rv int
	var dict_contains objobjproc

	/* Python interpreter swaps parameters when dict view
	   is on right side of & */
	if !PyDictViewSet_Check(self) {
		tmp := other
		other = self
		self = tmp
	}

	len_self = dictview_len(ts, self)

	/* if other is a set and self is smaller than other,
	   reuse set intersection logic */
	if PySet_CheckExact(other) && len_self <= PyObject_Size(ts, other) {
		return PyObject_CallMethodObjArgs(ts,
			other, _Py_ID.intersection.value(), self)
	}

	/* if other is another dict view, and it is bigger than self,
	   swap them */
	if PyDictViewSet_Check(other) {
		len_other := dictview_len(ts, other)
		if len_other > len_self {
			tmp := other
			other = self
			self = tmp
		}
	}

	/* at this point, two things should be true
	   1. self is a dictview
	   2. if other is a dictview then it is smaller than self */
	result = PySet_New(ts, NULL)
	if result.IsNULL() {
		return NULL
	}

	it = PyObject_GetIter(ts, other)
	if it.IsNULL() {
		return NULL
	}

	if PyDictKeys_Check(self) {
		dict_contains = dictkeys_contains
	} else {
		/* else PyDictItems_Check(self) */
		dict_contains = dictitems_contains
	}

	for {
		key = PyIter_Next(ts, it)
		if key.IsNULL() {
			break
		}
		rv = dict_contains(ts, self, key)
		if rv < 0 {
			goto error
		}
		if rv != 0 {
			if PySet_Add(ts, result, key) != 0 {
				goto error
			}
		}
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return result

error:
	return NULL
}

func dictviews_or(ts *ThreadState, self, other Value) Value {
	result := dictviews_to_set(ts, self)
	if result.IsNULL() {
		return NULL
	}

	if _PySet_Update(ts, result, other) < 0 {
		return NULL
	}
	return result
}

func dictitems_xor_lock_held(ts *ThreadState, d1, d2 Value) Value {
	temp_dict := copy_lock_held(ts, d1, false)
	if temp_dict.IsNULL() {
		return NULL
	}
	result_set := PySet_New(ts, NULL)
	if result_set.IsNULL() {
		return NULL
	}

	var key, val1, val2 Value
	pos := 0
	var hash Py_hash_t
	var remaining_pairs Value

	for _PyDict_Next(d2, &pos, &key, &val2, &hash) {
		val1 = _PyDict_GetItem_KnownHash(ts, temp_dict, key, hash)

		var to_delete int
		if val1.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				goto error
			}
			to_delete = 0
		} else {
			to_delete = PyObject_RichCompareBool(ts, val1, val2, Py_EQ)
			if to_delete < 0 {
				goto error
			}
		}

		if to_delete != 0 {
			if _PyDict_DelItem_KnownHash(ts, temp_dict, key, hash) < 0 {
				goto error
			}
		} else {
			pair := PyTuple_Pack(key, val2)
			if PySet_Add(ts, result_set, pair) < 0 {
				goto error
			}
		}
	}

	remaining_pairs = PyObject_CallMethodNoArgs(ts,
		temp_dict, _Py_ID.items.value())
	if remaining_pairs.IsNULL() {
		goto error
	}
	if _PySet_Update(ts, result_set, remaining_pairs) < 0 {
		goto error
	}
	return result_set

error:
	return NULL
}

func dictitems_xor(ts *ThreadState, self, other Value) Value {
	d1 := cast[_PyDictViewObject](self.O).dvDict.value()
	d2 := cast[_PyDictViewObject](other.O).dvDict.value()

	return dictitems_xor_lock_held(ts, d1, d2)
}

func dictviews_xor(ts *ThreadState, self, other Value) Value {
	if PyDictItems_Check(self) && PyDictItems_Check(other) {
		return dictitems_xor(ts, self, other)
	}
	result := dictviews_to_set(ts, self)
	if result.IsNULL() {
		return NULL
	}

	tmp := PyObject_CallMethodOneArg(ts,
		result, _Py_ID.symmetric_difference_update.value(), other)
	if tmp.IsNULL() {
		return NULL
	}

	return result
}

func dictviews_isdisjoint(ts *ThreadState, self, other Value) Value {
	var it Value
	var item Value

	if Is(self, other) {
		if dictview_len(ts, self) == 0 {
			return Py_True
		} else {
			return Py_False
		}
	}

	/* Iterate over the shorter object (only if other is a set,
	 * because PySequence_Contains may be expensive otherwise): */
	if PyAnySet_Check(other) || PyDictViewSet_Check(other) {
		len_self := dictview_len(ts, self)
		len_other := PyObject_Size(ts, other)
		if len_other == -1 {
			return NULL
		}

		if len_other > len_self {
			tmp := other
			other = self
			self = tmp
		}
	}

	it = PyObject_GetIter(ts, other)
	if it.IsNULL() {
		return NULL
	}

	for {
		item = PyIter_Next(ts, it)
		if item.IsNULL() {
			break
		}
		contains := PySequence_Contains(ts, self, item)
		if contains == -1 {
			return NULL
		}

		if contains != 0 {
			return Py_False
		}
	}
	if PyErr_Occurred(ts) != nil {
		return NULL /* PyIter_Next raised an exception. */
	}
	return Py_True
}

const isdisjoint_doc = "Return True if the view and the given iterable have a null intersection."

const reversed_keys_doc = "Return a reverse iterator over the dict keys."

const dict_keys__doc__ = "keys($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a set-like object providing a view on the dict's keys."

func dict_keys(ts *ThreadState, self Value) Value {
	return dict_keys_impl(ts, asDict(self))
}

/*[clinic input]
dict.keys

Return a set-like object providing a view on the dict's keys.
[clinic start generated code]*/

func dict_keys_impl(ts *ThreadState, self *DictObject) Value {
	return _PyDictView_New(ts, self.value(), &PyDictKeys_Type)
}

func dictkeys_reversed(ts *ThreadState, self Value) Value {
	dv := cast[_PyDictViewObject](self.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return dictiter_new(dv.dvDict, &PyDictRevIterKey_Type)
}

/*** dict_items ***/

func dictitems_iter(ts *ThreadState, self Value) Value {
	dv := cast[_PyDictViewObject](self.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return dictiter_new(dv.dvDict, &PyDictIterItem_Type)
}

func dictitems_contains(ts *ThreadState, self, obj Value) int {
	dv := cast[_PyDictViewObject](self.O)
	var result int
	var key, value, found Value
	if dv.dvDict == nil {
		return 0
	}
	if !PyTuple_Check(obj) || PyTuple_GET_SIZE(asTuple(obj)) != 2 {
		return 0
	}
	key = PyTuple_GET_ITEM(asTuple(obj), 0)
	value = PyTuple_GET_ITEM(asTuple(obj), 1)
	result = PyDict_GetItemRef(ts, dv.dvDict.value(), key, &found)
	if result == 1 {
		result = PyObject_RichCompareBool(ts, found, value, Py_EQ)
	}
	return result
}

const reversed_items_doc = "Return a reverse iterator over the dict items."

const dict_items__doc__ = "items($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a set-like object providing a view on the dict's items."

func dict_items(ts *ThreadState, self Value) Value {
	return dict_items_impl(ts, asDict(self))
}

/*[clinic input]
dict.items

Return a set-like object providing a view on the dict's items.
[clinic start generated code]*/

func dict_items_impl(ts *ThreadState, self *DictObject) Value {
	return _PyDictView_New(ts, self.value(), &PyDictItems_Type)
}

func dictitems_reversed(ts *ThreadState, self Value) Value {
	dv := cast[_PyDictViewObject](self.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return dictiter_new(dv.dvDict, &PyDictRevIterItem_Type)
}

/*** dict_values ***/

func dictvalues_iter(ts *ThreadState, self Value) Value {
	dv := cast[_PyDictViewObject](self.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return dictiter_new(dv.dvDict, &PyDictIterValue_Type)
}

const reversed_values_doc = "Return a reverse iterator over the dict values."

const dict_values__doc__ = "values($self, /)\n" +
	"--\n" +
	"\n" +
	"Return an object providing a view on the dict's values."

func dict_values(ts *ThreadState, self Value) Value {
	return dict_values_impl(ts, asDict(self))
}

/*[clinic input]
dict.values

Return an object providing a view on the dict's values.
[clinic start generated code]*/

func dict_values_impl(ts *ThreadState, self *DictObject) Value {
	return _PyDictView_New(ts, self.value(), &PyDictValues_Type)
}

func dictvalues_reversed(ts *ThreadState, self Value) Value {
	dv := cast[_PyDictViewObject](self.O)
	if dv.dvDict == nil {
		return Py_None
	}
	return dictiter_new(dv.dvDict, &PyDictRevIterValue_Type)
}

// _PyDict_SetItem_LockHeld sets name to value in dict, or deletes it when
// value is NULL.
func _PyDict_SetItem_LockHeld(ts *ThreadState, dict *DictObject, name, value Value) int {
	if value.IsNULL() {
		hash := setHashFast(ts, name)
		if hash == -1 {
			dict_unhashable_type(ts, dict.value(), name)
			return -1
		}
		return _PyDict_DelItem_KnownHash_LockHeld(ts, dict.value(), name, hash)
	} else {
		return setitem_lock_held(ts, dict, name, value)
	}
}

// _PyObject_TryGetInstanceAttribute reads the instance attribute name of
// obj without callbacks or dictionary allocation. It returns false when
// obj's attributes are not in shape storage; otherwise attr is the value,
// or NULL when the instance does not have the attribute.
func _PyObject_TryGetInstanceAttribute(obj Value, name *StrObject, attr *Value) bool {
	ext, ok := instanceShapeStorage(obj)
	if !ok {
		return false
	}
	*attr = NULL
	value, found := shapeLookup(ext, name)
	if found {
		*attr = value
	}
	return true
}

// _PyObject_IsInstanceDictEmpty reports whether obj has no instance
// attributes in its __dict__, whether they are in shape storage or in a
// materialized dict.
func _PyObject_IsInstanceDictEmpty(obj Value) bool {
	tp := Py_TYPE(obj)
	if tp.TpDictoffset == 0 {
		return true
	}
	if ext, ok := instanceShapeStorage(obj); ok {
		return ext.shape.count == 0
	}
	var dict *DictObject
	dictptr := _PyObject_GetDictPtr(obj)
	if dictptr != nil {
		dict = *dictptr
	}
	if dict == nil {
		return true
	}
	return dict.maUsed == 0
}

var dict_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbOr:        _PyDict_Or,
		NbInplaceOr: dict_ior,
	},
	PySequenceMethods: PySequenceMethods{
		SqContains: PyDict_Contains,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:       dict_length,
		MpSubscript:    dict_subscript,
		MpAssSubscript: dict_ass_sub,
	},
}

var dictviews_as_number = PyNumberMethods{
	NbSubtract: dictviews_sub,
	NbAnd:      _PyDictView_Intersect,
	NbXor:      dictviews_xor,
	NbOr:       dictviews_or,
}

var dictKeys_slots = TypeSlots{
	PyNumberMethods: dictviews_as_number,
	PySequenceMethods: PySequenceMethods{
		SqLength:   dictview_len,
		SqContains: dictkeys_contains,
	},
}

var dictItems_slots = TypeSlots{
	PyNumberMethods: dictviews_as_number,
	PySequenceMethods: PySequenceMethods{
		SqLength:   dictview_len,
		SqContains: dictitems_contains,
	},
}

var dictValues_slots = TypeSlots{
	PySequenceMethods: PySequenceMethods{
		SqLength: dictview_len,
	},
}

func init() {
	mapp_methods := []PyMethodDef{
		{MlName: "__contains__", MlMeth: methO(dict___contains__), MlFlags: METH_O | METH_COEXIST,
			MlDoc: dict___contains____doc__},
		{MlName: "__getitem__", MlMeth: methO(dict_subscript), MlFlags: METH_O | METH_COEXIST,
			MlDoc: getitem__doc__},
		{MlName: "__sizeof__", MlMeth: methNoargs(dict___sizeof__), MlFlags: METH_NOARGS,
			MlDoc: dict___sizeof____doc__},
		{MlName: "get", MlMeth: methFastcall(dict_get), MlFlags: METH_FASTCALL,
			MlDoc: dict_get__doc__},
		{MlName: "setdefault", MlMeth: methFastcall(dict_setdefault), MlFlags: METH_FASTCALL,
			MlDoc: dict_setdefault__doc__},
		{MlName: "pop", MlMeth: methFastcall(dict_pop), MlFlags: METH_FASTCALL,
			MlDoc: dict_pop__doc__},
		{MlName: "popitem", MlMeth: methNoargs(dict_popitem), MlFlags: METH_NOARGS,
			MlDoc: dict_popitem__doc__},
		{MlName: "keys", MlMeth: methNoargs(dict_keys), MlFlags: METH_NOARGS,
			MlDoc: dict_keys__doc__},
		{MlName: "items", MlMeth: methNoargs(dict_items), MlFlags: METH_NOARGS,
			MlDoc: dict_items__doc__},
		{MlName: "values", MlMeth: methNoargs(dict_values), MlFlags: METH_NOARGS,
			MlDoc: dict_values__doc__},
		{MlName: "update", MlMeth: methVarargsKw(dict_update), MlFlags: METH_VARARGS | METH_KEYWORDS,
			MlDoc: update__doc__},
		{MlName: "fromkeys", MlMeth: methFastcall(dict_fromkeys), MlFlags: METH_FASTCALL | METH_CLASS,
			MlDoc: dict_fromkeys__doc__},
		{MlName: "clear", MlMeth: methNoargs(dict_clear), MlFlags: METH_NOARGS,
			MlDoc: dict_clear__doc__},
		{MlName: "copy", MlMeth: methNoargs(dict_copy), MlFlags: METH_NOARGS,
			MlDoc: dict_copy__doc__},
		{MlName: "__reversed__", MlMeth: methNoargs(dict___reversed__), MlFlags: METH_NOARGS,
			MlDoc: dict___reversed____doc__},
		{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
			MlDoc: "dicts are generic over two types, signifying (respectively) the types of their keys and values"},
	}
	PyDict_Type = TypeObject{
		TpName:      "dict",
		TpBasicsize: sizeofPyDictObject,
		TpRepr:      dict_repr,
		TypeSlots:   &dict_slots,
		/* Hack to implement "key in dict" */
		TpHash:     PyObject_HashNotImplemented,
		TpGetattro: PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_BASETYPE | Py_TPFLAGS_DICT_SUBCLASS |
			_Py_TPFLAGS_MATCH_SELF | Py_TPFLAGS_MAPPING,
		TpDoc:         dictionary_doc,
		TpRichcompare: dict_richcompare,
		TpIter:        dict_iter,
		TpMethods:     mapp_methods,
		TpInit:        dict_init,
		TpNew:         dict_new,
		TpVectorcall:  dict_vectorcall,
		layout:        layoutOf[DictObject](0),
	}

	dictiter_methods := []PyMethodDef{
		{MlName: "__length_hint__", MlMeth: methNoargs(dictiter_len), MlFlags: METH_NOARGS,
			MlDoc: length_hint_doc},
		{MlName: "__reduce__", MlMeth: methNoargs(dictiter_reduce), MlFlags: METH_NOARGS,
			MlDoc: reduce_doc},
	}
	PyDictIterKey_Type = TypeObject{
		fastIter:    fastIterDictKeys,
		TpName:      "dict_keyiterator",
		TpBasicsize: sizeofDictiterobject,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  dictiter_iternextkey,
		TpMethods:   dictiter_methods,
		layout:      layoutOf[dictiterobject](0),
	}
	PyDictIterValue_Type = TypeObject{
		fastIter:    fastIterDictValues,
		TpName:      "dict_valueiterator",
		TpBasicsize: sizeofDictiterobject,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  dictiter_iternextvalue,
		TpMethods:   dictiter_methods,
		layout:      layoutOf[dictiterobject](0),
	}
	PyDictIterItem_Type = TypeObject{
		fastIter:    fastIterDictItems,
		TpName:      "dict_itemiterator",
		TpBasicsize: sizeofDictiterobject,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  dictiter_iternextitem,
		TpMethods:   dictiter_methods,
		layout:      layoutOf[dictiterobject](0),
	}
	PyDictRevIterKey_Type = TypeObject{
		TpName:      "dict_reversekeyiterator",
		TpBasicsize: sizeofDictiterobject,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  dictreviter_iternext,
		TpMethods:   dictiter_methods,
		layout:      layoutOf[dictiterobject](0),
	}
	PyDictRevIterItem_Type = TypeObject{
		TpName:      "dict_reverseitemiterator",
		TpBasicsize: sizeofDictiterobject,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  dictreviter_iternext,
		TpMethods:   dictiter_methods,
		layout:      layoutOf[dictiterobject](0),
	}
	PyDictRevIterValue_Type = TypeObject{
		TpName:      "dict_reversevalueiterator",
		TpBasicsize: sizeofDictiterobject,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  dictreviter_iternext,
		TpMethods:   dictiter_methods,
		layout:      layoutOf[dictiterobject](0),
	}

	dictview_getset := []PyGetSetDef{
		{Name: "mapping", Get: dictview_mapping,
			Doc: "dictionary that this view refers to"},
	}
	PyDictKeys_Type = TypeObject{
		TpName:        "dict_keys",
		TpBasicsize:   sizeofPyDictViewObject,
		TpRepr:        dictview_repr,
		TypeSlots:     &dictKeys_slots,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpRichcompare: dictview_richcompare,
		TpIter:        dictkeys_iter,
		TpMethods: []PyMethodDef{
			{MlName: "isdisjoint", MlMeth: methO(dictviews_isdisjoint), MlFlags: METH_O,
				MlDoc: isdisjoint_doc},
			{MlName: "__reversed__", MlMeth: methNoargs(dictkeys_reversed), MlFlags: METH_NOARGS,
				MlDoc: reversed_keys_doc},
		},
		TpGetset: dictview_getset,
		layout:   layoutOf[_PyDictViewObject](0),
	}
	PyDictItems_Type = TypeObject{
		TpName:        "dict_items",
		TpBasicsize:   sizeofPyDictViewObject,
		TpRepr:        dictview_repr,
		TypeSlots:     &dictItems_slots,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpRichcompare: dictview_richcompare,
		TpIter:        dictitems_iter,
		TpMethods: []PyMethodDef{
			{MlName: "isdisjoint", MlMeth: methO(dictviews_isdisjoint), MlFlags: METH_O,
				MlDoc: isdisjoint_doc},
			{MlName: "__reversed__", MlMeth: methNoargs(dictitems_reversed), MlFlags: METH_NOARGS,
				MlDoc: reversed_items_doc},
		},
		TpGetset: dictview_getset,
		layout:   layoutOf[_PyDictViewObject](0),
	}
	PyDictValues_Type = TypeObject{
		TpName:      "dict_values",
		TpBasicsize: sizeofPyDictViewObject,
		TpRepr:      dictview_repr,
		TypeSlots:   &dictValues_slots,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      dictvalues_iter,
		TpMethods: []PyMethodDef{
			{MlName: "__reversed__", MlMeth: methNoargs(dictvalues_reversed), MlFlags: METH_NOARGS,
				MlDoc: reversed_values_doc},
		},
		TpGetset: dictview_getset,
		layout:   layoutOf[_PyDictViewObject](0),
	}

	registerStaticType(&PyDict_Type)
	registerStaticType(&PyDictIterKey_Type)
	registerStaticType(&PyDictIterValue_Type)
	registerStaticType(&PyDictIterItem_Type)
	registerStaticType(&PyDictRevIterKey_Type)
	registerStaticType(&PyDictRevIterItem_Type)
	registerStaticType(&PyDictRevIterValue_Type)
	registerStaticType(&PyDictKeys_Type)
	registerStaticType(&PyDictItems_Type)
	registerStaticType(&PyDictValues_Type)
}
