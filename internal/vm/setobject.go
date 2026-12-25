// Translates Objects/setobject.c of CPython 3.15.3, with the argument
// handling of Objects/clinic/setobject.c.h and the set API of
// Include/setobject.h, Include/cpython/setobject.h and
// Include/internal/pycore_setobject.h: set, frozenset, their iterator and
// the set C API. The hash table is CPython's (its probe sequence, resizing
// and dummies), so that a set iterates in the same order as in CPython
// under the same hash secret.
//
// orochi: Deallocation, GC traversal and critical sections
// disappear. The fixed version tags of set and frozenset
// (_Py_TYPE_VERSION_SET, _Py_TYPE_VERSION_FROZEN_SET) are left out: they
// get theirs as the other static types do.

package vm

import (
	"math"
	"unsafe"
)

// PySet_MINSIZE is the size of the table a set holds itself.
const PySet_MINSIZE = 8

// setentry is an entry of the table of a set.
//
// There are three kinds of entries in the table:
//
//  1. Unused:  key == NULL and hash == 0
//  2. Dummy:   key == dummy and hash == -1
//  3. Active:  key != NULL and key != dummy and hash != -1
//
// The hash field of Unused slots is always zero.
//
// The hash field of Dummy slots are set to -1 meaning that dummy entries
// can be detected by either entry->key==dummy or by entry->hash==-1.
//
// orochi: the cached hash code of the key is in the key (tableKey), so an entry
// has the 16 bytes that it has in C.
type setentry struct {
	key tableKey
}

// sizeofSetentry is sizeof(setentry) in CPython, which __sizeof__ counts.
const sizeofSetentry = 16

// PySetObject is a set or a frozenset: the SetObject data structure is
// shared by set and frozenset objects.
//
// Invariant for sets:
//   - hash is -1
//
// Invariants for frozensets:
//   - data is immutable.
//   - hash is the hash of the frozenset or -1 if not computed yet.
type PySetObject struct {
	Object

	fill int // Number active and dummy entries
	used int // Number active entries

	// The table contains mask + 1 slots, and that's a power of 2.
	// We store the mask instead of the size because the mask is more
	// frequently needed.
	mask int

	// The table points to a fixed-size smalltable for small tables
	// or to additional malloc'ed memory for bigger tables.
	// The table pointer is never NULL which saves us from repeated
	// runtime null-tests.
	table  []setentry
	hash   Py_hash_t // Only used by frozenset objects
	finger int       // Search finger for pop()

	// orochi: while table is not smalltable, smalltable is all unused
	// entries (set_table_resize clears it), so that it keeps no keys alive.
	smalltable  [PySet_MINSIZE]setentry
	weakreflist *weakrefList // List of weak references

	// orochi: gcTracking says whether the collector tracks an exact
	// frozenset; there are no lists of tracked objects (see
	// _PyObject_GC_IS_TRACKED).
	gcTracking setTracking
}

// setTracking is the answer to gc.is_tracked for a set.
type setTracking uint8

const (
	setIsTracked   setTracking = iota // every set but the frozensets below
	setIsUntracked                    // _PyObject_GC_UNTRACK
	// setMaybeUntracked: _PyFrozenSet_MaybeUntrack left the answer to the
	// elements, which do not change (frozensetIsTracked).
	setMaybeUntracked
)

// PySet_Type is set.
var PySet_Type TypeObject

// PyFrozenSet_Type is frozenset.
var PyFrozenSet_Type TypeObject

// PySetIter_Type is the type of the iterators of sets and frozensets.
var PySetIter_Type TypeObject

// PyFrozenSet_CheckExact reports whether ob is an exact frozenset.
func PyFrozenSet_CheckExact(ob Value) bool { return Py_IS_TYPE(ob, &PyFrozenSet_Type) }

// PyFrozenSet_Check reports whether ob is a frozenset.
func PyFrozenSet_Check(ob Value) bool {
	return Py_IS_TYPE(ob, &PyFrozenSet_Type) || PyType_IsSubtype(Py_TYPE(ob), &PyFrozenSet_Type)
}

// PyAnySet_CheckExact reports whether ob is an exact set or frozenset.
func PyAnySet_CheckExact(ob Value) bool {
	return Py_IS_TYPE(ob, &PySet_Type) || Py_IS_TYPE(ob, &PyFrozenSet_Type)
}

// PyAnySet_Check reports whether ob is a set or a frozenset.
func PyAnySet_Check(ob Value) bool {
	return Py_IS_TYPE(ob, &PySet_Type) || Py_IS_TYPE(ob, &PyFrozenSet_Type) ||
		PyType_IsSubtype(Py_TYPE(ob), &PySet_Type) ||
		PyType_IsSubtype(Py_TYPE(ob), &PyFrozenSet_Type)
}

// PySet_CheckExact reports whether op is an exact set.
func PySet_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PySet_Type) }

// PySet_Check reports whether ob is a set.
func PySet_Check(ob Value) bool {
	return Py_IS_TYPE(ob, &PySet_Type) || PyType_IsSubtype(Py_TYPE(ob), &PySet_Type)
}

// asSet returns the set or frozenset so refers to (C's _PySet_CAST).
func asSet(so Value) *PySetObject { return cast[PySetObject](so.O) }

// value returns the Value that refers to so.
func (so *PySetObject) value() Value { return Value{O: &so.Object} }

// PySet_GET_SIZE returns the number of elements of the set so.
func PySet_GET_SIZE(so Value) int { return asSet(so).used }

// sameTable reports whether a and b are the same table: C's comparison of
// table pointers.
func sameTable(a, b []setentry) bool { return unsafe.SliceData(a) == unsafe.SliceData(b) }

// setHashFast is _PyObject_HashFast (Include/internal/pycore_object.h),
// with which the set and the dict hash keys: the cached hash of an exact
// str, else PyObject_Hash. orochi: named for this file, its first user. As
// C's static inline function, it returns the cached hash here, where Go
// inlines it; setHashSlow does the rest. The casts are written out: asStr,
// a generic cast, costs Go's inliner more than this function may.
func setHashFast(ts *ThreadState, op Value) Py_hash_t {
	if op.O.ObType == &PyUnicode_Type && (*StrObject)(unsafe.Pointer(op.O)).hash != -1 {
		return (*StrObject)(unsafe.Pointer(op.O)).hash
	}
	return setHashSlow(ts, op)
}

// setHashSlow is setHashFast past an exact str whose hash is cached: an
// int held in a value, an exact str hashed the first time, or any other
// object.
func setHashSlow(ts *ThreadState, op Value) Py_hash_t {
	if op.O == smallIntObject {
		return longHashSmall(int64(op.N))
	}
	if PyUnicode_CheckExact(op) {
		return unicodeHashCompute(asStr(op)) // setHashFast found no cached hash
	}
	return PyObject_Hash(ts, op)
}

// Object used as dummy key to fill deleted entries
var _dummy_struct Object

// dummy is the dummy key, with its hash -1.
var dummy = tableKey{N: math.MaxUint64, O: &_dummy_struct}

// ========================================================================
// ======= Begin logic for probing the hash table =========================

// Set this to zero to turn-off linear probing
const LINEAR_PROBES = 9

// PERTURB_SHIFT (which must be >= 1) is dictobject.go's: 5 in both C files.

// set_lookkey returns the entry of key, whose hash is hash: an active
// entry when key is in the set, else the unused entry where the search
// ended. Unlike the dictionary implementation, the lookkey function can
// return NULL (nil) if the rich comparison returns an error.
func set_lookkey(ts *ThreadState, so *PySetObject, key Value, hash Py_hash_t) *setentry {
	var table []setentry
	var entry *setentry
	var probes int
	var cmp int

	frozenset := PyFrozenSet_CheckExact(so.value())

restart:
	perturb := uint64(hash)
	mask := uint64(so.mask)
	i := uint64(hash) & mask // Unsigned for defined overflow behavior

	for {
		// orochi: entry is &tbl[j], so that entry++ is j++.
		tbl := so.table
		j := i
		entry = &tbl[j]
		probes = 0
		if i+LINEAR_PROBES <= mask {
			probes = LINEAR_PROBES
		}
		for {
			if entry.key.IsNULL() {
				return entry
			}
			if entry.key.hashIs(hash) {
				startentry := entry.key
				startkey := startentry.value()
				if Is(startkey, key) {
					return entry
				}
				if PyUnicode_CheckExact(startkey) &&
					PyUnicode_CheckExact(key) &&
					unicode_eq(asStr(startkey), asStr(key)) {
					return entry
				}
				table = so.table
				if frozenset {
					cmp = PyObject_RichCompareBool(ts, startkey, key, Py_EQ)
					if cmp < 0 {
						return nil
					}
				} else {
					// incref startkey because it can be removed from the
					// set by the compare
					cmp = PyObject_RichCompareBool(ts, startkey, key, Py_EQ)
					if cmp < 0 {
						return nil
					}
					if !sameTable(table, so.table) || !entry.key.same(startentry) {
						// orochi: C calls set_lookkey again, which its
						// compiler makes a jump. In Go the calls would
						// add up on the stack while each __eq__ changes
						// the set.
						if _PyIter_CheckBounds(ts, 1) != 0 {
							return nil
						}
						goto restart
					}
				}
				if cmp > 0 {
					return entry
				}
				mask = uint64(so.mask)
			}
			// entry++ while (probes--)
			if probes == 0 {
				break
			}
			probes--
			j++
			entry = &tbl[j]
		}
		perturb >>= PERTURB_SHIFT
		i = (i*5 + 1 + perturb) & mask
	}
}

// set_add_entry_takeref adds key, whose hash is hash, to so. It returns -1
// when a comparison raised.
func set_add_entry_takeref(ts *ThreadState, so *PySetObject, key Value, hash Py_hash_t) int {
	var table []setentry
	var freeslot *setentry
	var entry *setentry
	var perturb uint64
	var mask uint64
	var i uint64 // Unsigned for defined overflow behavior
	var probes int
	var cmp int
	var tbl []setentry
	var j uint64
	var startkey Value
	var startentry tableKey

restart:

	mask = uint64(so.mask)
	i = uint64(hash) & mask
	freeslot = nil
	perturb = uint64(hash)

	for {
		// orochi: entry is &tbl[j], so that entry++ is j++.
		tbl = so.table
		j = i
		entry = &tbl[j]
		probes = 0
		if i+LINEAR_PROBES <= mask {
			probes = LINEAR_PROBES
		}
		for {
			if entry.key.IsNULL() {
				goto found_unused_or_dummy
			}
			if entry.key.hashIs(hash) {
				startentry = entry.key
				startkey = startentry.value()
				if Is(startkey, key) {
					goto found_active
				}
				cmp = quietEqual(startkey, key, quietKeyBudget)
				if cmp > 0 {
					goto found_active
				}
				if cmp == 0 {
					goto next
				}
				table = so.table
				cmp = richCompareTruth(ts, startkey, key, Py_EQ)
				if cmp > 0 {
					goto found_active
				}
				if cmp < 0 {
					goto comparison_error
				}
				if !sameTable(table, so.table) || !entry.key.same(startentry) {
					// orochi: an __eq__ that is a builtin function can change
					// the set each time, a loop with no other check.
					if _PyIter_CheckBounds(ts, 1) != 0 {
						goto comparison_error
					}
					goto restart
				}
				mask = uint64(so.mask)
			} else if entry.key.O == &_dummy_struct {
				freeslot = entry
			}
		next:
			// entry++ while (probes--)
			if probes == 0 {
				break
			}
			probes--
			j++
			entry = &tbl[j]
		}
		perturb >>= PERTURB_SHIFT
		i = (i*5 + 1 + perturb) & mask
	}

found_unused_or_dummy:
	if freeslot == nil {
		goto found_unused
	}
	if freeslot.key.O != &_dummy_struct {
		if _PyIter_CheckBounds(ts, 1) != 0 {
			goto comparison_error
		}
		goto restart
	}
	so.used++
	freeslot.key = newTableKey(key, hash)
	return 0

found_unused:
	so.fill++
	so.used++
	entry.key = newTableKey(key, hash)
	if uint64(so.fill)*5 < mask*3 {
		return 0
	}
	if so.used > 50000 {
		return set_table_resize(ts, so, so.used*2)
	}
	return set_table_resize(ts, so, so.used*4)

found_active:
	return 0

comparison_error:
	return -1
}

// set_add_entry adds key, whose hash is hash, to so.
func set_add_entry(ts *ThreadState, so *PySetObject, key Value, hash Py_hash_t) int {
	return set_add_entry_takeref(ts, so, key, hash)
}

// set_unhashable_type replaces the TypeError of hashing the unhashable key
// by one that says key cannot be an element of a set.
func set_unhashable_type(ts *ThreadState, key Value) {
	exc := PyErr_GetRaisedException(ts)
	if !Py_IS_TYPE(exc, PyExc_TypeError) {
		PyErr_SetRaisedException(ts, exc)
		return
	}

	PyErr_Format(ts, PyExc_TypeError, "cannot use '%T' as a set element (%S)", key, exc)
}

// _PySet_AddTakeRef adds key to so.
func _PySet_AddTakeRef(ts *ThreadState, so *PySetObject, key Value) int {
	if setAddFast(so, key) {
		return 0
	}
	hash := setHashFast(ts, key)
	if hash == -1 {
		set_unhashable_type(ts, key)
		return -1
	}
	// We don't pre-increment here, the caller holds a strong
	// reference to the object which we are stealing.
	return set_add_entry_takeref(ts, so, key, hash)
}

// set_insert_clean is the internal routine used by set_table_resize() to
// insert an item which is known to be absent from the set. Besides the
// performance benefit, there is also safety benefit since using
// set_add_entry() risks making a callback in the middle of a
// set_table_resize(), see issue 1456209. The caller is responsible for
// updating the key's reference count and the setobject's fill and used
// fields.
func set_insert_clean(table []setentry, mask uint64, key tableKey) {
	var entry *setentry
	hash := key.hash()
	perturb := uint64(hash)
	i := uint64(hash) & mask
	var j uint64

	for {
		entry = &table[i]
		if entry.key.IsNULL() {
			goto found_null
		}
		if i+LINEAR_PROBES <= mask {
			for j = 0; j < LINEAR_PROBES; j++ {
				entry = &table[i+j+1] // entry++
				if entry.key.IsNULL() {
					goto found_null
				}
			}
		}
		perturb >>= PERTURB_SHIFT
		i = (i*5 + 1 + perturb) & mask
	}
found_null:
	entry.key = key
}

// ======== End logic for probing the hash table ==========================
// ========================================================================

// set_table_resize restructures the table by allocating a new table and
// reinserting all keys again. When entries have been deleted, the new
// table may actually be smaller than the old one.
func set_table_resize(ts *ThreadState, so *PySetObject, minused int) int {
	var oldtable, newtable []setentry
	oldmask := so.mask
	var newmask uint64
	var isOldtableMalloced bool
	var smallCopy [PySet_MINSIZE]setentry

	// Find the smallest table size > minused.
	// XXX speed-up with intrinsics
	newsize := uint64(PySet_MINSIZE)
	for newsize <= uint64(minused) {
		newsize <<= 1 // The largest possible value is PY_SSIZE_T_MAX + 1.
	}

	// Get space for a new table.
	oldtable = so.table
	isOldtableMalloced = !sameTable(oldtable, so.smalltable[:])

	if newsize == PySet_MINSIZE {
		// A large table is shrinking, or we can't get any smaller.
		newtable = so.smalltable[:]
		if sameTable(newtable, oldtable) {
			if so.fill == so.used {
				// No dummies, so no point doing anything.
				return 0
			}
			// We're not going to resize it, but rebuild the
			// table anyway to purge old dummy entries.
			// Subtle:  This is *necessary* if fill==size,
			// as set_lookkey needs at least one virgin slot to
			// terminate failing searches.  If fill < size, it's
			// merely desirable, as dummies slow searches.
			smallCopy = so.smalltable
			oldtable = smallCopy[:]
		}
	} else {
		// orochi: PyMem_NEW's check that the size in bytes fits in a
		// Py_ssize_t, and its failure past allocTooLarge's bound.
		if newsize > math.MaxInt/uint64(unsafe.Sizeof(setentry{})) ||
			allocTooLarge(int(newsize)*int(unsafe.Sizeof(setentry{}))) {
			PyErr_NoMemory(ts)
			return -1
		}
		newtable = make([]setentry, newsize)
	}

	// Make the set empty, using the new table. orochi: make returns a zeroed
	// table, so only the small table, which holds the old entries, needs it.
	if sameTable(newtable, so.smalltable[:]) {
		clear(newtable)
	}
	so.mask = int(newsize - 1)
	so.table = newtable

	// Copy the data over; this is refcount-neutral for active entries;
	// dummy entries aren't copied over, of course
	newmask = uint64(so.mask)
	if so.fill == so.used {
		for k := 0; k <= oldmask; k++ {
			entry := &oldtable[k]
			if !entry.key.IsNULL() {
				set_insert_clean(newtable, newmask, entry.key)
			}
		}
	} else {
		so.fill = so.used
		for k := 0; k <= oldmask; k++ {
			entry := &oldtable[k]
			if !entry.key.IsNULL() && entry.key.O != &_dummy_struct {
				set_insert_clean(newtable, newmask, entry.key)
			}
		}
	}

	if !isOldtableMalloced && !sameTable(newtable, so.smalltable[:]) {
		// orochi: in place of the PyMem_Free of a malloc'ed old table:
		// the keys left in the small table hold no references in C (they
		// moved to the new table), so clear them so that they keep nothing
		// alive.
		clear(so.smalltable[:])
	}
	return 0
}

// The results of setFind that are not an index.
const (
	setAbsent  = -1
	setUnknown = -2
)

// setFind is set_lookkey as far as no comparison can call Python code: it
// returns the index of the entry of key, setAbsent, or setUnknown when an entry
// has the same hash and is neither the same object nor an equal exact str.
// orochi: the callers then call set_lookkey, which begins again.
func setFind(so *PySetObject, key Value, hash Py_hash_t) int {
	table, mask := so.table, uint64(so.mask)
	small, float := smallIntObject, floatObject
	perturb := uint64(hash)
	i := perturb & mask
	for {
		last := i
		if i+LINEAR_PROBES <= mask {
			last += LINEAR_PROBES
		}
		for j := i; j <= last; j++ {
			k := &table[j].key
			if k.IsNULL() {
				return setAbsent
			}
			if k.number(small, float) {
				if tableNumberHash(*k) != hash {
					continue
				}
			} else if k.N != uint64(hash) {
				continue
			}
			v := Value{O: k.O}
			if k.O == small || k.O == float {
				v.N = k.N
			}
			if Is(v, key) {
				return int(j)
			}
			if eq := quietEqual(v, key, quietKeyBudget); eq > 0 {
				return int(j)
			} else if eq < 0 {
				return setUnknown
			}
		}
		perturb >>= PERTURB_SHIFT
		i = (i*5 + 1 + perturb) & mask
	}
}

// set_contains_entry reports whether key, whose hash is hash, is in so: 1,
// 0, or -1 when a comparison raised.
func set_contains_entry(ts *ThreadState, so *PySetObject, key Value, hash Py_hash_t) int {
	switch i := setFind(so, key, hash); {
	case i >= 0:
		return 1
	case i == setAbsent:
		return 0
	}
	entry := set_lookkey(ts, so, key, hash)
	if entry != nil {
		return b2i(!entry.key.IsNULL())
	}
	return -1
}

// setHasWeakrefTo reports whether so has a weak reference to obj, whose hash
// is hash and which is equal to no other object. It is set_lookkey without a
// comparison that can call Python code.
func setHasWeakrefTo(so *PySetObject, obj Value, hash Py_hash_t) bool {
	table, mask := so.table, uint64(so.mask)
	perturb := uint64(hash)
	i := uint64(hash) & mask
	for {
		probes := uint64(0)
		if i+LINEAR_PROBES <= mask {
			probes = LINEAR_PROBES
		}
		for j := i; j <= i+probes; j++ {
			entry := &table[j]
			if entry.key.IsNULL() {
				return false
			}
			if entry.key.hashIs(hash) && Py_IS_TYPE(entry.key.value(), &_PyWeakref_RefType) &&
				_PyWeakref_CAST(entry.key.value()).wrObject.Value() == obj.O {
				return true
			}
		}
		perturb >>= PERTURB_SHIFT
		i = (i*5 + 1 + perturb) & mask
	}
}

// The results of set_discard_entry and set_discard_key.
const (
	DISCARD_NOTFOUND = 0
	DISCARD_FOUND    = 1
)

// set_discard_entry removes key, whose hash is hash, from so:
// DISCARD_FOUND, DISCARD_NOTFOUND, or -1 when a comparison raised.
func set_discard_entry(ts *ThreadState, so *PySetObject, key Value, hash Py_hash_t) int {
	var entry *setentry
	switch i := setFind(so, key, hash); {
	case i >= 0:
		entry = &so.table[i]
	case i == setAbsent:
		return DISCARD_NOTFOUND
	default:
		entry = set_lookkey(ts, so, key, hash)
		if entry == nil {
			return -1
		}
		if entry.key.IsNULL() {
			return DISCARD_NOTFOUND
		}
	}
	entry.key = dummy
	so.used--
	return DISCARD_FOUND
}

// set_add_key adds key to so.
func set_add_key(ts *ThreadState, so *PySetObject, key Value) int {
	if setAddFast(so, key) {
		return 0
	}
	hash := setHashFast(ts, key)
	if hash == -1 {
		set_unhashable_type(ts, key)
		return -1
	}
	return set_add_entry(ts, so, key, hash)
}

// set_contains_key reports whether key is in so: 1, 0, or -1 on error.
func set_contains_key(ts *ThreadState, so *PySetObject, key Value) int {
	hash := setHashFast(ts, key)
	if hash == -1 {
		set_unhashable_type(ts, key)
		return -1
	}
	return set_contains_entry(ts, so, key, hash)
}

// set_discard_key removes key from so: DISCARD_FOUND, DISCARD_NOTFOUND, or
// -1 on error.
func set_discard_key(ts *ThreadState, so *PySetObject, key Value) int {
	hash := setHashFast(ts, key)
	if hash == -1 {
		set_unhashable_type(ts, key)
		return -1
	}
	return set_discard_entry(ts, so, key, hash)
}

// set_empty_to_minsize makes so an empty set with its small table.
func set_empty_to_minsize(so *PySetObject) {
	clear(so.smalltable[:])
	so.fill = 0
	so.used = 0
	so.mask = PySet_MINSIZE - 1
	so.table = so.smalltable[:]
	so.hash = -1
}

// set_clear_internal removes every element of the set self.
func set_clear_internal(self Value) int {
	so := asSet(self)
	table := so.table
	fill := so.fill
	tableIsMalloced := !sameTable(table, so.smalltable[:])

	// This is delicate.  During the process of clearing the set,
	// decrefs can cause the set to mutate.  To avoid fatal confusion
	// (voice of experience), we have to make the set empty before
	// clearing the slots, and never refer to anything via so->ref while
	// clearing.
	if tableIsMalloced {
		set_empty_to_minsize(so)
	} else if fill > 0 {
		// It's a small table with something that needs to be cleared.
		// orochi: C copies the entries into another small table first,
		// to release their keys afterwards; there are no references to
		// release.
		set_empty_to_minsize(so)
	}
	// else it's a small table that's already empty

	// orochi: the loop that releases the keys disappears with reference
	// counting.
	return 0
}

// setNextEntry is set_next in a form that Go's compiler keeps in registers: it
// returns the first element at or after pos and the position behind it, or nil.
func setNextEntry(so *PySetObject, pos int) (*setentry, int) {
	table := so.table
	for ; pos < len(table); pos++ {
		o := table[pos].key.O
		if o == nil {
			continue
		}
		if o != &_dummy_struct {
			return &table[pos], pos + 1
		}
	}
	return nil, pos
}

// set_next iterates over a set table. Use like so:
//
//	pos := 0 // important!  pos should not otherwise be changed by you
//	var entry *setentry
//	for set_next(yourset, &pos, &entry) {
//		// Refer to borrowed reference in entry.key.
//	}
//
// CAUTION:  In general, it isn't safe to use set_next in a loop that
// mutates the table.
func set_next(so *PySetObject, posPtr *int, entryPtr **setentry) bool {
	i := *posPtr
	mask := so.mask
	// orochi: C's entry is &so->table[i], read only while i <= mask.
	for i <= mask && (so.table[i].key.IsNULL() || so.table[i].key.O == &_dummy_struct) {
		i++
	}
	*posPtr = i + 1
	if i > mask {
		return false
	}
	*entryPtr = &so.table[i]
	return true
}

// set_repr_lock_held is repr(so): {...} for a set, else the type's name
// around it; "set(...)" for a set whose repr is being computed.
func set_repr_lock_held(ts *ThreadState, so *PySetObject) Value {
	var result, listrepr, tmp Value
	var keys *ListObject
	var idx int
	status := Py_ReprEnter(ts, so.value())

	if status != 0 {
		if status < 0 {
			return NULL
		}
		return PyUnicode_FromFormat(ts, "%s(...)", Py_TYPE(so.value()).TpName)
	}

	// shortcut for the empty set
	if so.used == 0 {
		Py_ReprLeave(ts, so.value())
		return PyUnicode_FromFormat(ts, "%s()", Py_TYPE(so.value()).TpName)
	}

	// gh-129967: avoid PySequence_List because it might re-lock the object
	// lock or the GIL and allow something to clear the set from underneath
	// us.
	keys = PyList_New(so.used)

	for entry, pos := setNextEntry(so, 0); entry != nil; entry, pos = setNextEntry(so, pos) {
		keys.ObItem[idx] = entry.key.value()
		idx++
	}

	// repr(keys)[1:-1]
	listrepr = PyObject_Repr(ts, keys.value())
	if listrepr.IsNULL() {
		goto done
	}
	tmp = PyUnicode_Substring(asStr(listrepr), 1, PyUnicode_GET_LENGTH(asStr(listrepr))-1).value()
	listrepr = tmp

	if !PySet_CheckExact(so.value()) {
		result = PyUnicode_FromFormat(ts, "%s({%U})", Py_TYPE(so.value()).TpName, listrepr)
	} else {
		result = PyUnicode_FromFormat(ts, "{%U}", listrepr)
	}
done:
	Py_ReprLeave(ts, so.value())
	return result
}

// set_repr is repr(set) and repr(frozenset).
func set_repr(ts *ThreadState, self Value) Value {
	so := asSet(self)
	return set_repr_lock_held(ts, so)
}

// set_len is len(set).
func set_len(ts *ThreadState, self Value) int {
	so := asSet(self)
	return so.used
}

// set_merge_lock_held adds the elements of the set otherset to so.
func set_merge_lock_held(ts *ThreadState, so *PySetObject, otherset Value) int {
	var other *PySetObject
	var key tableKey
	var i int

	other = asSet(otherset)
	if other == so || other.used == 0 {
		// a.update(a) or a.update(set()); nothing to do
		return 0
	}
	// Do one big resize at the start, rather than
	// incrementally resizing as we insert new keys.  Expect
	// that there will be no (or few) overlapping keys.
	if (so.fill+other.used)*5 >= so.mask*3 {
		if set_table_resize(ts, so, (so.used+other.used)*2) != 0 {
			return -1
		}
	}
	soEntry := so.table
	otherEntry := other.table

	// If our table is empty, and both tables have the same size, and
	// there are no dummies to eliminate, then just copy the pointers.
	if so.fill == 0 && so.mask == other.mask && other.fill == other.used {
		// orochi: the entries without a key are the same in both.
		copy(soEntry, otherEntry)
		so.fill = other.fill
		so.used = other.used
		return 0
	}

	// If our table is empty, we can use set_insert_clean()
	if so.fill == 0 {
		newtable := so.table
		newmask := uint64(so.mask)
		so.fill = other.used
		so.used = other.used
		for i = 0; i <= other.mask; i++ {
			key = otherEntry[i].key
			if !key.IsNULL() && key.O != &_dummy_struct {
				set_insert_clean(newtable, newmask, key)
			}
		}
		return 0
	}

	// We can't assure there are no duplicates, so do normal insertions
	for i = 0; i <= other.mask; i++ {
		otherEntry := &other.table[i]
		key = otherEntry.key
		if !key.IsNULL() && key.O != &_dummy_struct {
			if set_add_entry(ts, so, key.value(), key.hash()) != 0 {
				return -1
			}
		}
	}
	return 0
}

// set_pop is set.pop(), the clinic wrapper of set_pop_impl.
func set_pop(ts *ThreadState, so Value) Value {
	return set_pop_impl(ts, asSet(so))
}

// set_pop_impl removes and returns an arbitrary set element. Raises
// KeyError if the set is empty.
func set_pop_impl(ts *ThreadState, so *PySetObject) Value {
	// Make sure the search finger is in bounds
	// orochi: entry and limit are indices into so.table.
	entry := so.finger & so.mask
	limit := so.mask
	var key Value

	if so.used == 0 {
		PyErr_SetString(ts, PyExc_KeyError, "pop from an empty set")
		return NULL
	}
	for so.table[entry].key.IsNULL() || so.table[entry].key.O == &_dummy_struct {
		entry++
		if entry > limit {
			entry = 0
		}
	}
	key = so.table[entry].key.value()
	so.table[entry].key = dummy
	so.used--
	so.finger = entry + 1 // next place to start
	return key
}

// _shuffle_bits works to increase the bit dispersion for closely spaced
// hash values. This is important because some use cases have many
// combinations of a small number of elements with nearby hashes so that
// many distinct combinations collapse to only a handful of distinct hash
// values.
func _shuffle_bits(h uint64) uint64 {
	return ((h ^ 89869747) ^ (h << 16)) * 3644798167
}

// frozenset_hash_impl is the hash of the frozenset self, or of the
// frozenset equal to the set self.
//
// Most of the constants in this hash algorithm are randomly chosen large
// primes with "interesting bit patterns" and that passed tests for good
// collision statistics on a variety of problematic datasets including
// powersets and graph structures (such as David Eppstein's graph recipes in
// Lib/test/test_set.py).
//
// This hash algorithm can be used on either a frozenset or a set. When it
// is used on a set, it computes the hash value of the equivalent frozenset
// without creating a new frozenset object.
func frozenset_hash_impl(self Value) Py_hash_t {
	so := asSet(self)
	var hash uint64

	// Xor-in shuffled bits from every entry's hash field because xor is
	// commutative and a frozenset hash should be independent of order.
	//
	// For speed, include null entries and dummy entries and then
	// subtract out their effect afterwards so that the final hash
	// depends only on active entries.  This allows the code to be
	// vectorized by the compiler and it saves the unpredictable
	// branches that would arise when trying to exclude null and dummy
	// entries on every iteration.
	for i := range so.table {
		hash ^= _shuffle_bits(uint64(so.table[i].key.hash()))
	}

	// Remove the effect of an odd number of NULL entries
	if (so.mask+1-so.fill)&1 != 0 {
		hash ^= _shuffle_bits(0)
	}

	// Remove the effect of an odd number of dummy entries
	if (so.fill-so.used)&1 != 0 {
		hash ^= _shuffle_bits(math.MaxUint64) // (Py_uhash_t)-1
	}

	// Factor in the number of active entries
	hash ^= (uint64(PySet_GET_SIZE(self)) + 1) * 1927868237

	// Disperse patterns arising in nested frozensets
	hash ^= (hash >> 11) ^ (hash >> 25)
	hash = hash*69069 + 907133923

	// -1 is reserved as an error code
	if hash == math.MaxUint64 {
		hash = 590923713
	}

	return Py_hash_t(hash)
}

// frozenset_hash is hash(frozenset), computed once.
func frozenset_hash(ts *ThreadState, self Value) Py_hash_t {
	so := asSet(self)
	var hash Py_hash_t

	if so.hash != -1 {
		return so.hash
	}

	hash = frozenset_hash_impl(self)
	so.hash = hash
	return hash
}

// ***** Set iterator type ***********************************************

// setiterobject is an iterator of a set or a frozenset.
type setiterobject struct {
	Object
	siSet  *PySetObject // Set to NULL when iterator is exhausted
	siUsed int
	siPos  int
	len    int
}

// setiter_len is the iterator's __length_hint__().
func setiter_len(ts *ThreadState, op Value) Value {
	si := cast[setiterobject](op.O)
	length := 0
	if si.siSet != nil && si.siUsed == si.siSet.used {
		length = si.len
	}
	return MakeInt(int64(length))
}

const length_hint_doc = "Private method returning an estimate of len(list(it))."

// setiter_reduce is the iterator's __reduce__(): iter() of a list of the
// elements left.
func setiter_reduce(ts *ThreadState, op Value) Value {
	si := cast[setiterobject](op.O)

	// copy the iterator state
	tmp := *si

	// iterate the temporary into a list
	list := PySequence_List(ts, valueOf(&tmp))
	if list.IsNULL() {
		return NULL
	}
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	if iter.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(iter, PyTuple_Pack(list))
}

const reduce_doc = "Return state information for pickling."

// setiter_iternext returns the next element, raising RuntimeError when the
// set changed size.
func setiter_iternext(ts *ThreadState, self Value) Value {
	si := cast[setiterobject](self.O)
	var key Value
	var i, mask int
	var entry []setentry
	so := si.siSet

	if so == nil {
		return NULL
	}

	soUsed := so.used
	siUsed := si.siUsed
	if siUsed != soUsed {
		PyErr_SetString(ts, PyExc_RuntimeError, "Set changed size during iteration")
		si.siUsed = -1 // Make this state sticky
		return NULL
	}

	i = si.siPos
	entry = so.table
	mask = so.mask
	for i <= mask && (entry[i].key.IsNULL() || entry[i].key.O == &_dummy_struct) {
		i++
	}
	if i <= mask {
		key = entry[i].key.value()
	}
	si.siPos = i + 1
	if key.IsNULL() {
		si.siSet = nil
		return NULL
	}
	si.len--
	return key
}

// set_iter is iter(set) and iter(frozenset).
func set_iter(ts *ThreadState, so Value) Value {
	size := set_len(ts, so)
	si := &setiterobject{Object: Object{ObType: &PySetIter_Type}}
	si.siSet = asSet(so)
	si.siUsed = size
	si.siPos = 0
	si.len = size
	return valueOf(si)
}

// set_update_dict_lock_held adds the keys of the exact dict or frozendict
// other to so.
func set_update_dict_lock_held(ts *ThreadState, so *PySetObject, other Value) int {
	// Do one big resize at the start, rather than
	// incrementally resizing as we insert new keys.  Expect
	// that there will be no (or few) overlapping keys.
	dictsize := PyDict_GET_SIZE(asDict(other))
	if (so.fill+dictsize)*5 >= so.mask*3 {
		if set_table_resize(ts, so, (so.used+dictsize)*2) != 0 {
			return -1
		}
	}

	pos := 0
	var key Value
	var value Value
	var hash Py_hash_t
	for _PyDict_Next(other, &pos, &key, &value, &hash) {
		if set_add_entry(ts, so, key, hash) != 0 {
			return -1
		}
	}
	return 0
}

// set_update_iterable_lock_held adds the elements of the iterable other to
// so.
func set_update_iterable_lock_held(ts *ThreadState, so *PySetObject, other Value) int {
	it := PyObject_GetIter(ts, other)
	if it.IsNULL() {
		return -1
	}

	var key Value
	for key = PyIter_Next(ts, it); !key.IsNULL(); key = PyIter_Next(ts, it) {
		if set_add_key(ts, so, key) != 0 {
			return -1
		}
	}
	if PyErr_Occurred(ts) != nil {
		return -1
	}
	return 0
}

// set_update_lock_held adds the elements of other to so.
func set_update_lock_held(ts *ThreadState, so *PySetObject, other Value) int {
	if PyAnySet_Check(other) {
		return set_merge_lock_held(ts, so, other)
	} else if PyAnyDict_CheckExact(other) {
		return set_update_dict_lock_held(ts, so, other)
	}
	return set_update_iterable_lock_held(ts, so, other)
}

// set_update_local is set_update for a so that is only visible to the
// current thread.
func set_update_local(ts *ThreadState, so *PySetObject, other Value) int {
	if PyAnySet_Check(other) {
		return set_merge_lock_held(ts, so, other)
	} else if PyAnyDict_CheckExact(other) {
		return set_update_dict_lock_held(ts, so, other)
	}
	return set_update_iterable_lock_held(ts, so, other)
}

// set_update_internal adds the elements of other to so.
func set_update_internal(ts *ThreadState, so *PySetObject, other Value) int {
	if PyAnySet_Check(other) {
		if Is(so.value(), other) {
			return 0
		}
		return set_merge_lock_held(ts, so, other)
	} else if PyAnyDict_CheckExact(other) {
		return set_update_dict_lock_held(ts, so, other)
	} else {
		return set_update_iterable_lock_held(ts, so, other)
	}
}

// set_update is set.update(*others), the clinic wrapper of set_update_impl.
func set_update(ts *ThreadState, so Value, args []Value) Value {
	others := args
	return set_update_impl(ts, asSet(so), others)
}

// set_update_impl updates the set, adding elements from all others.
func set_update_impl(ts *ThreadState, so *PySetObject, others []Value) Value {
	for i := 0; i < len(others); i++ {
		other := others[i]
		if set_update_internal(ts, so, other) != 0 {
			return NULL
		}
	}
	return Py_None
}

// XXX Todo:
// If aligned memory allocations become available, make the
// set object 64 byte aligned so that most of the fields
// can be retrieved or updated in a single cache line.

// make_new_set returns a new set or frozenset of the type t with the
// elements of iterable (none when it is NULL).
func make_new_set(ts *ThreadState, t *TypeObject, iterable Value) Value {
	var so *PySetObject

	// orochi: PyType_GenericAlloc is every type's tp_alloc.
	sov := PyType_GenericAlloc(ts, t, 0)
	if sov.IsNULL() {
		return NULL
	}
	so = asSet(sov)

	so.fill = 0
	so.used = 0
	so.mask = PySet_MINSIZE - 1
	so.table = so.smalltable[:]
	so.hash = -1
	so.finger = 0
	so.weakreflist = nil

	if !iterable.IsNULL() {
		if set_update_local(ts, so, iterable) != 0 {
			return NULL
		}
	}

	return sov
}

// make_new_set_basetype is make_new_set with set or frozenset in place of
// a subclass of them.
func make_new_set_basetype(ts *ThreadState, t *TypeObject, iterable Value) Value {
	if t != &PySet_Type && t != &PyFrozenSet_Type {
		if PyType_IsSubtype(t, &PySet_Type) {
			t = &PySet_Type
		} else {
			t = &PyFrozenSet_Type
		}
	}
	return make_new_set(ts, t, iterable)
}

// _PyFrozenSet_MaybeUntrack untracks op from the collector when none of
// its elements may be tracked (gh-140232).
func _PyFrozenSet_MaybeUntrack(op Value) {
	// subclasses of a frozenset can generate reference cycles, so do not untrack
	if !PyFrozenSet_CheckExact(op) {
		return
	}
	// if no elements of a frozenset are tracked by the GC, we untrack the object
	// orochi: frozensetIsTracked looks at the elements, when it is asked:
	// what C finds here cannot change before that.
	asSet(op).gcTracking = setMaybeUntracked
}

// frozensetIsTracked reports whether the collector tracks the exact
// frozenset so, with the loop of _PyFrozenSet_MaybeUntrack.
func frozensetIsTracked(so *PySetObject) bool {
	if so.gcTracking != setMaybeUntracked {
		return so.gcTracking == setIsTracked
	}
	for entry, pos := setNextEntry(so, 0); entry != nil; entry, pos = setNextEntry(so, pos) {
		if _PyObject_GC_MAY_BE_TRACKED(entry.key.value()) {
			return true
		}
	}
	return false
}

// make_new_frozenset is make_new_set for frozenset or a subclass of it;
// frozenset(f) of an exact frozenset f is f.
func make_new_frozenset(ts *ThreadState, t *TypeObject, iterable Value) Value {
	if t != &PyFrozenSet_Type {
		return make_new_set(ts, t, iterable)
	}

	if !iterable.IsNULL() && PyFrozenSet_CheckExact(iterable) {
		// frozenset(f) is idempotent
		return iterable
	}
	obj := make_new_set(ts, t, iterable)
	if !obj.IsNULL() {
		_PyFrozenSet_MaybeUntrack(obj)
	}
	return obj
}

// frozenset_new is frozenset.__new__.
func frozenset_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var iterable Value

	if (t == &PyFrozenSet_Type ||
		isFunc(t.TpInit, PyFrozenSet_Type.TpInit)) &&
		!_PyArg_NoKeywords(ts, "frozenset", kwds) {
		return NULL
	}

	if !PyArg_UnpackTuple(ts, args, t.TpName, 0, 1, &iterable) {
		return NULL
	}

	return make_new_frozenset(ts, t, iterable)
}

// frozenset_vectorcall is frozenset(iterable=(), /).
func frozenset_vectorcall(ts *ThreadState, t Value, args []Value, kwnames *TupleObject) Value {
	if !_PyArg_NoKwnames(ts, "frozenset", kwnames) {
		return NULL
	}

	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "frozenset", nargs, 0, 1) {
		return NULL
	}

	var iterable Value
	if nargs != 0 {
		iterable = args[0]
	}
	return make_new_frozenset(ts, asType(t), iterable)
}

// set_new is set.__new__: an empty set, which set_init fills.
func set_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	return make_new_set(ts, t, NULL)
}

// set_swap_bodies switches the contents of any two sets by moving their
// internal data pointers and, if needed, copying the internal smalltables.
// Semantically equivalent to:
//
//	t=set(a); a.clear(); a.update(b); b.clear(); b.update(t); del t
//
// The function always succeeds and it leaves both objects in a stable
// state. Useful for operations that update in-place (by allowing an
// intermediate result to be swapped into one of the original inputs).
func set_swap_bodies(a, b *PySetObject) {
	var t int
	var u []setentry
	var tab [PySet_MINSIZE]setentry
	var h Py_hash_t

	t = a.fill
	a.fill = b.fill
	b.fill = t
	t = a.used
	a.used = b.used
	b.used = t
	t = a.mask
	a.mask = b.mask
	b.mask = t

	u = a.table
	if sameTable(a.table, a.smalltable[:]) {
		u = b.smalltable[:]
	}
	a.table = b.table
	if sameTable(b.table, b.smalltable[:]) {
		a.table = a.smalltable[:]
	}
	b.table = u

	if sameTable(a.table, a.smalltable[:]) || sameTable(b.table, b.smalltable[:]) {
		tab = a.smalltable
		a.smalltable = b.smalltable
		b.smalltable = tab
	}

	if PyType_IsSubtype(Py_TYPE(a.value()), &PyFrozenSet_Type) &&
		PyType_IsSubtype(Py_TYPE(b.value()), &PyFrozenSet_Type) {
		h = a.hash
		a.hash = b.hash
		b.hash = h
	} else {
		a.hash = -1
		b.hash = -1
	}
}

// set_copy is set.copy(), the clinic wrapper of set_copy_impl.
func set_copy(ts *ThreadState, so Value) Value {
	return set_copy_impl(ts, asSet(so))
}

// set_copy_impl returns a shallow copy of a set.
func set_copy_impl(ts *ThreadState, so *PySetObject) Value {
	copy := make_new_set_basetype(ts, Py_TYPE(so.value()), NULL)
	if copy.IsNULL() {
		return NULL
	}
	if set_merge_lock_held(ts, asSet(copy), so.value()) < 0 {
		return NULL
	}
	return copy
}

// frozenset_copy is frozenset.copy(), the clinic wrapper of
// frozenset_copy_impl.
func frozenset_copy(ts *ThreadState, so Value) Value {
	return frozenset_copy_impl(ts, asSet(so))
}

// frozenset_copy_impl returns a shallow copy of a set.
func frozenset_copy_impl(ts *ThreadState, so *PySetObject) Value {
	if PyFrozenSet_CheckExact(so.value()) {
		return so.value()
	}
	return set_copy_impl(ts, so)
}

// set_clear is set.clear(), the clinic wrapper of set_clear_impl.
func set_clear(ts *ThreadState, so Value) Value {
	return set_clear_impl(ts, asSet(so))
}

// set_clear_impl removes all elements from this set.
func set_clear_impl(ts *ThreadState, so *PySetObject) Value {
	set_clear_internal(so.value())
	return Py_None
}

// set_union is set.union(*others), the clinic wrapper of set_union_impl.
func set_union(ts *ThreadState, so Value, args []Value) Value {
	others := args
	return set_union_impl(ts, asSet(so), others)
}

// set_union_impl returns a new set with elements from the set and all
// others.
func set_union_impl(ts *ThreadState, so *PySetObject, others []Value) Value {
	var result *PySetObject
	var other Value

	resultv := set_copy(ts, so.value())
	if resultv.IsNULL() {
		return NULL
	}
	result = asSet(resultv)

	for i := 0; i < len(others); i++ {
		other = others[i]
		if Is(so.value(), other) {
			continue
		}
		if set_update_local(ts, result, other) != 0 {
			return NULL
		}
	}
	return resultv
}

// set_or is the | operator of sets.
func set_or(ts *ThreadState, self, other Value) Value {
	var result *PySetObject

	if !PyAnySet_Check(self) || !PyAnySet_Check(other) {
		return Py_NotImplemented
	}

	resultv := set_copy(ts, self)
	if resultv.IsNULL() {
		return NULL
	}
	result = asSet(resultv)
	if Is(self, other) {
		return resultv
	}
	if set_update_local(ts, result, other) != 0 {
		return NULL
	}
	return resultv
}

// set_ior is the |= operator of sets.
func set_ior(ts *ThreadState, self, other Value) Value {
	if !PyAnySet_Check(other) {
		return Py_NotImplemented
	}
	so := asSet(self)

	if set_update_internal(ts, so, other) != 0 {
		return NULL
	}
	return so.value()
}

// set_intersection returns a new set (of the base type of so) with the
// elements of so that are in other.
func set_intersection(ts *ThreadState, so *PySetObject, other Value) Value {
	var result *PySetObject
	var key, it, tmp Value
	var hash Py_hash_t
	var rv int

	if Is(so.value(), other) {
		return set_copy_impl(ts, so)
	}

	resultv := make_new_set_basetype(ts, Py_TYPE(so.value()), NULL)
	if resultv.IsNULL() {
		return NULL
	}
	result = asSet(resultv)

	if PyAnySet_Check(other) {

		if PySet_GET_SIZE(other) > PySet_GET_SIZE(so.value()) {
			tmp = so.value()
			so = asSet(other)
			other = tmp
		}

		for entry, pos := setNextEntry(asSet(other), 0); entry != nil; entry, pos = setNextEntry(asSet(other), pos) {
			key = entry.key.value()
			hash = entry.key.hash()
			rv = set_contains_entry(ts, so, key, hash)
			if rv < 0 {
				return NULL
			}
			if rv != 0 {
				if set_add_entry(ts, result, key, hash) != 0 {
					return NULL
				}
			}
		}
		return resultv
	}

	it = PyObject_GetIter(ts, other)
	if it.IsNULL() {
		return NULL
	}

	for key = PyIter_Next(ts, it); !key.IsNULL(); key = PyIter_Next(ts, it) {
		hash = PyObject_Hash(ts, key)
		if hash == -1 {
			goto error
		}
		rv = set_contains_entry(ts, so, key, hash)
		if rv < 0 {
			goto error
		}
		if rv != 0 {
			if set_add_entry(ts, result, key, hash) != 0 {
				goto error
			}
			if PySet_GET_SIZE(resultv) >= PySet_GET_SIZE(so.value()) {
				break
			}
		}
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return resultv
error:
	return NULL
}

// set_intersection_multi is set.intersection(*others), the clinic wrapper
// of set_intersection_multi_impl.
func set_intersection_multi(ts *ThreadState, so Value, args []Value) Value {
	others := args
	return set_intersection_multi_impl(ts, asSet(so), others)
}

// set_intersection_multi_impl returns a new set with elements common to
// the set and all others.
func set_intersection_multi_impl(ts *ThreadState, so *PySetObject, others []Value) Value {
	if len(others) == 0 {
		return set_copy(ts, so.value())
	}

	result := so.value()
	for i := 0; i < len(others); i++ {
		other := others[i]
		newresult := set_intersection(ts, asSet(result), other)
		if newresult.IsNULL() {
			return NULL
		}
		result = newresult
	}
	return result
}

// set_intersection_update keeps only the elements of so that are in other.
func set_intersection_update(ts *ThreadState, so *PySetObject, other Value) Value {
	tmp := set_intersection(ts, so, other)
	if tmp.IsNULL() {
		return NULL
	}
	set_swap_bodies(so, asSet(tmp))
	return Py_None
}

// set_intersection_update_multi is set.intersection_update(*others), the
// clinic wrapper of set_intersection_update_multi_impl.
func set_intersection_update_multi(ts *ThreadState, so Value, args []Value) Value {
	others := args
	return set_intersection_update_multi_impl(ts, asSet(so), others)
}

// set_intersection_update_multi_impl updates the set, keeping only
// elements found in it and all others.
func set_intersection_update_multi_impl(ts *ThreadState, so *PySetObject, others []Value) Value {
	tmp := set_intersection_multi_impl(ts, so, others)
	if tmp.IsNULL() {
		return NULL
	}
	set_swap_bodies(so, asSet(tmp))
	return Py_None
}

// set_and is the & operator of sets.
func set_and(ts *ThreadState, self, other Value) Value {
	if !PyAnySet_Check(self) || !PyAnySet_Check(other) {
		return Py_NotImplemented
	}
	so := asSet(self)

	return set_intersection(ts, so, other)
}

// set_iand is the &= operator of sets.
func set_iand(ts *ThreadState, self, other Value) Value {
	var result Value

	if !PyAnySet_Check(other) {
		return Py_NotImplemented
	}
	so := asSet(self)

	result = set_intersection_update(ts, so, other)

	if result.IsNULL() {
		return NULL
	}
	return so.value()
}

// set_isdisjoint is set.isdisjoint(other), the clinic wrapper of
// set_isdisjoint_impl.
func set_isdisjoint(ts *ThreadState, so, other Value) Value {
	return set_isdisjoint_impl(ts, asSet(so), other)
}

// set_isdisjoint_impl returns True if two sets have a null intersection.
func set_isdisjoint_impl(ts *ThreadState, so *PySetObject, other Value) Value {
	var key, it, tmp Value
	var rv int

	if Is(so.value(), other) {
		if PySet_GET_SIZE(so.value()) == 0 {
			return Py_True
		}
		return Py_False
	}

	if PyAnySet_CheckExact(other) {

		if PySet_GET_SIZE(other) > PySet_GET_SIZE(so.value()) {
			tmp = so.value()
			so = asSet(other)
			other = tmp
		}
		for entry, pos := setNextEntry(asSet(other), 0); entry != nil; entry, pos = setNextEntry(asSet(other), pos) {
			key := entry.key.value()
			rv = set_contains_entry(ts, so, key, entry.key.hash())
			if rv < 0 {
				return NULL
			}
			if rv != 0 {
				return Py_False
			}
		}
		return Py_True
	}

	it = PyObject_GetIter(ts, other)
	if it.IsNULL() {
		return NULL
	}

	for key = PyIter_Next(ts, it); !key.IsNULL(); key = PyIter_Next(ts, it) {
		rv = set_contains_key(ts, so, key)
		if rv < 0 {
			return NULL
		}
		if rv != 0 {
			return Py_False
		}
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_True
}

// set_difference_update_internal removes the elements of other from so.
func set_difference_update_internal(ts *ThreadState, so *PySetObject, other Value) int {
	if Is(so.value(), other) {
		return set_clear_internal(so.value())
	}

	if PyAnySet_Check(other) {

		// Optimization:  When the other set is more than 8 times
		// larger than the base set, replace the other set with
		// intersection of the two sets.
		if (PySet_GET_SIZE(other) >> 3) > PySet_GET_SIZE(so.value()) {
			other = set_intersection(ts, so, other)
			if other.IsNULL() {
				return -1
			}
		}

		for entry, pos := setNextEntry(asSet(other), 0); entry != nil; entry, pos = setNextEntry(asSet(other), pos) {
			key := entry.key.value()
			if set_discard_entry(ts, so, key, entry.key.hash()) < 0 {
				return -1
			}
		}
	} else {
		var key, it Value
		it = PyObject_GetIter(ts, other)
		if it.IsNULL() {
			return -1
		}

		for key = PyIter_Next(ts, it); !key.IsNULL(); key = PyIter_Next(ts, it) {
			if set_discard_key(ts, so, key) < 0 {
				return -1
			}
		}
		if PyErr_Occurred(ts) != nil {
			return -1
		}
	}
	// If more than 1/4th are dummies, then resize them away.
	if uint(so.fill-so.used) <= uint(so.mask)/4 {
		return 0
	}
	if so.used > 50000 {
		return set_table_resize(ts, so, so.used*2)
	}
	return set_table_resize(ts, so, so.used*4)
}

// set_difference_update is set.difference_update(*others), the clinic
// wrapper of set_difference_update_impl.
func set_difference_update(ts *ThreadState, so Value, args []Value) Value {
	others := args
	return set_difference_update_impl(ts, asSet(so), others)
}

// set_difference_update_impl updates the set, removing elements found in
// others.
func set_difference_update_impl(ts *ThreadState, so *PySetObject, others []Value) Value {
	for i := 0; i < len(others); i++ {
		other := others[i]
		rv := set_difference_update_internal(ts, so, other)
		if rv != 0 {
			return NULL
		}
	}
	return Py_None
}

// set_copy_and_difference returns a copy of so without the elements of
// other.
func set_copy_and_difference(ts *ThreadState, so *PySetObject, other Value) Value {
	result := set_copy_impl(ts, so)
	if result.IsNULL() {
		return NULL
	}
	if set_difference_update_internal(ts, asSet(result), other) == 0 {
		return result
	}
	return NULL
}

// set_difference returns a new set (of the base type of so) with the
// elements of so that are not in other.
func set_difference(ts *ThreadState, so *PySetObject, other Value) Value {
	var result Value
	var key Value
	var hash Py_hash_t
	var otherSize int
	var rv int

	if PyAnySet_Check(other) {
		otherSize = PySet_GET_SIZE(other)
	} else if PyAnyDict_CheckExact(other) {
		otherSize = PyDict_GET_SIZE(asDict(other))
	} else {
		return set_copy_and_difference(ts, so, other)
	}

	// If len(so) much more than len(other), it's more efficient to simply
	// copy so and then iterate other looking for common elements.
	if (PySet_GET_SIZE(so.value()) >> 2) > otherSize {
		return set_copy_and_difference(ts, so, other)
	}

	result = make_new_set_basetype(ts, Py_TYPE(so.value()), NULL)
	if result.IsNULL() {
		return NULL
	}

	if PyAnyDict_CheckExact(other) {
		for entry, pos := setNextEntry(so, 0); entry != nil; entry, pos = setNextEntry(so, pos) {
			key = entry.key.value()
			hash = entry.key.hash()
			// orochi: _PyDict_Contains_KnownHash is
			// _PyDict_GetItemRef_KnownHash without the value.
			var value Value
			rv = _PyDict_GetItemRef_KnownHash(ts, asDict(other), key, hash, &value)
			if rv < 0 {
				return NULL
			}
			if rv == 0 {
				if set_add_entry(ts, asSet(result), key, hash) != 0 {
					return NULL
				}
			}
		}
		return result
	}

	// Iterate over so, checking for common elements in other.
	for entry, pos := setNextEntry(so, 0); entry != nil; entry, pos = setNextEntry(so, pos) {
		key = entry.key.value()
		hash = entry.key.hash()
		rv = set_contains_entry(ts, asSet(other), key, hash)
		if rv < 0 {
			return NULL
		}
		if rv == 0 {
			if set_add_entry(ts, asSet(result), key, hash) != 0 {
				return NULL
			}
		}
	}
	return result
}

// set_difference_multi is set.difference(*others), the clinic wrapper of
// set_difference_multi_impl.
func set_difference_multi(ts *ThreadState, so Value, args []Value) Value {
	others := args
	return set_difference_multi_impl(ts, asSet(so), others)
}

// set_difference_multi_impl returns a new set with elements in the set
// that are not in the others.
func set_difference_multi_impl(ts *ThreadState, so *PySetObject, others []Value) Value {
	var result, other Value

	if len(others) == 0 {
		return set_copy(ts, so.value())
	}

	other = others[0]
	result = set_difference(ts, so, other)
	if result.IsNULL() {
		return NULL
	}

	for i := 1; i < len(others); i++ {
		other = others[i]
		rv := set_difference_update_internal(ts, asSet(result), other)
		if rv != 0 {
			return NULL
		}
	}
	return result
}

// set_sub is the - operator of sets.
func set_sub(ts *ThreadState, self, other Value) Value {
	if !PyAnySet_Check(self) || !PyAnySet_Check(other) {
		return Py_NotImplemented
	}
	so := asSet(self)

	return set_difference(ts, so, other)
}

// set_isub is the -= operator of sets.
func set_isub(ts *ThreadState, self, other Value) Value {
	if !PyAnySet_Check(other) {
		return Py_NotImplemented
	}
	so := asSet(self)

	rv := set_difference_update_internal(ts, so, other)
	if rv < 0 {
		return NULL
	}
	return so.value()
}

// set_symmetric_difference_update_dict keeps in so the keys of the exact
// dict other that it does not have and removes those it has.
func set_symmetric_difference_update_dict(ts *ThreadState, so *PySetObject, other Value) int {
	pos := 0
	var key, value Value
	var hash Py_hash_t
	for _PyDict_Next(other, &pos, &key, &value, &hash) {
		rv := set_discard_entry(ts, so, key, hash)
		if rv < 0 {
			return -1
		}
		if rv == DISCARD_NOTFOUND {
			if set_add_entry(ts, so, key, hash) != 0 {
				return -1
			}
		}
	}
	return 0
}

// set_symmetric_difference_update_set adds to so the elements of the set
// other that it does not have and removes those it has.
func set_symmetric_difference_update_set(ts *ThreadState, so, other *PySetObject) int {
	for entry, pos := setNextEntry(other, 0); entry != nil; entry, pos = setNextEntry(other, pos) {
		key := entry.key.value()
		hash := entry.key.hash()
		rv := set_discard_entry(ts, so, key, hash)
		if rv < 0 {
			return -1
		}
		if rv == DISCARD_NOTFOUND {
			if set_add_entry(ts, so, key, hash) != 0 {
				return -1
			}
		}
	}
	return 0
}

// set_symmetric_difference_update is
// set.symmetric_difference_update(other), the clinic wrapper of
// set_symmetric_difference_update_impl.
func set_symmetric_difference_update(ts *ThreadState, so, other Value) Value {
	return set_symmetric_difference_update_impl(ts, asSet(so), other)
}

// set_symmetric_difference_update_impl updates the set, keeping only
// elements found in either set, but not in both.
func set_symmetric_difference_update_impl(ts *ThreadState, so *PySetObject, other Value) Value {
	if Is(so.value(), other) {
		return set_clear(ts, so.value())
	}

	var rv int
	if PyAnyDict_CheckExact(other) {
		rv = set_symmetric_difference_update_dict(ts, so, other)
	} else if PyAnySet_Check(other) {
		rv = set_symmetric_difference_update_set(ts, so, asSet(other))
	} else {
		othersetv := make_new_set_basetype(ts, Py_TYPE(so.value()), other)
		if othersetv.IsNULL() {
			return NULL
		}

		rv = set_symmetric_difference_update_set(ts, so, asSet(othersetv))
	}
	if rv < 0 {
		return NULL
	}
	return Py_None
}

// set_symmetric_difference is set.symmetric_difference(other), the clinic
// wrapper of set_symmetric_difference_impl.
func set_symmetric_difference(ts *ThreadState, so, other Value) Value {
	return set_symmetric_difference_impl(ts, asSet(so), other)
}

// set_symmetric_difference_impl returns a new set with elements in either
// the set or other but not both.
func set_symmetric_difference_impl(ts *ThreadState, so *PySetObject, other Value) Value {
	resultv := make_new_set_basetype(ts, Py_TYPE(so.value()), NULL)
	if resultv.IsNULL() {
		return NULL
	}
	result := asSet(resultv)
	if set_update_lock_held(ts, result, other) < 0 {
		return NULL
	}
	if set_symmetric_difference_update_set(ts, result, so) < 0 {
		return NULL
	}
	return resultv
}

// set_xor is the ^ operator of sets.
func set_xor(ts *ThreadState, self, other Value) Value {
	if !PyAnySet_Check(self) || !PyAnySet_Check(other) {
		return Py_NotImplemented
	}
	so := asSet(self)
	return set_symmetric_difference(ts, so.value(), other)
}

// set_ixor is the ^= operator of sets.
func set_ixor(ts *ThreadState, self, other Value) Value {
	var result Value

	if !PyAnySet_Check(other) {
		return Py_NotImplemented
	}
	so := asSet(self)

	result = set_symmetric_difference_update(ts, so.value(), other)
	if result.IsNULL() {
		return NULL
	}
	return so.value()
}

// set_issubset is set.issubset(other), the clinic wrapper of
// set_issubset_impl.
func set_issubset(ts *ThreadState, so, other Value) Value {
	return set_issubset_impl(ts, asSet(so), other)
}

// set_issubset_impl reports whether another set contains this set.
func set_issubset_impl(ts *ThreadState, so *PySetObject, other Value) Value {
	var rv int

	if !PyAnySet_Check(other) {
		tmp := set_intersection(ts, so, other)
		if tmp.IsNULL() {
			return NULL
		}
		result := PySet_GET_SIZE(tmp) == PySet_GET_SIZE(so.value())
		return PyBool_FromLong(result)
	}
	if PySet_GET_SIZE(so.value()) > PySet_GET_SIZE(other) {
		return Py_False
	}

	// orochi: most searches end at the first entry, which this loop looks at
	// itself. As set_compare_frozenset, it takes the same object in a frozenset
	// whatever hash the object had when it was put in, and in a set only with the
	// hash that it has in so. The tables are read again after a comparison that
	// can have run Python code.
	for pos := 0; ; pos++ {
		table, in := so.table, asSet(other)
		inTable, frozen := in.table, in.ObType == &PyFrozenSet_Type
		for ; pos < len(table); pos++ {
			entry := &table[pos]
			o := entry.key.O
			if o == nil {
				continue
			}
			if o == &_dummy_struct {
				continue
			}
			first := &inTable[uint64(entry.key.hash())&uint64(len(inTable)-1)]
			if first.key.O == o && (first.key.N == entry.key.N || frozen && first.key.is(entry.key.value())) {
				continue
			}
			if first.key.O == nil {
				return Py_False
			}
			if i := setFind(in, entry.key.value(), entry.key.hash()); i == setAbsent {
				return Py_False
			} else if i == setUnknown {
				break
			}
		}
		if pos >= len(table) {
			return Py_True
		}
		rv = set_contains_entry(ts, in, table[pos].key.value(), table[pos].key.hash())
		if rv < 0 {
			return NULL
		}
		if rv == 0 {
			return Py_False
		}
	}
}

// set_issuperset is set.issuperset(other), the clinic wrapper of
// set_issuperset_impl.
func set_issuperset(ts *ThreadState, so, other Value) Value {
	return set_issuperset_impl(ts, asSet(so), other)
}

// set_issuperset_impl reports whether this set contains another set.
func set_issuperset_impl(ts *ThreadState, so *PySetObject, other Value) Value {
	if PyAnySet_Check(other) {
		return set_issubset(ts, other, so.value())
	}

	var key Value
	it := PyObject_GetIter(ts, other)
	if it.IsNULL() {
		return NULL
	}
	for key = PyIter_Next(ts, it); !key.IsNULL(); key = PyIter_Next(ts, it) {
		rv := set_contains_key(ts, so, key)
		if rv < 0 {
			return NULL
		}
		if rv == 0 {
			return Py_False
		}
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_True
}

// set_richcompare compares sets and frozensets: == and != by elements,
// the others as subset and superset tests.
func set_richcompare(ts *ThreadState, self, w Value, op int) Value {
	if _Py_CheckVisit(ts) {
		return NULL
	}
	v := asSet(self)
	var r1 Value
	var r2 int

	if !PyAnySet_Check(w) {
		return Py_NotImplemented
	}

	switch op {
	case Py_EQ:
		if PySet_GET_SIZE(v.value()) != PySet_GET_SIZE(w) {
			return Py_False
		}
		vHash := v.hash
		wHash := asSet(w).hash
		if vHash != -1 && wHash != -1 && vHash != wHash {
			return Py_False
		}
		return set_issubset(ts, v.value(), w)
	case Py_NE:
		r1 = set_richcompare(ts, v.value(), w, Py_EQ)
		if r1.IsNULL() {
			return NULL
		}
		r2 = PyObject_IsTrue(ts, r1)
		if r2 < 0 {
			return NULL
		}
		return PyBool_FromLong(r2 == 0)
	case Py_LE:
		return set_issubset(ts, v.value(), w)
	case Py_GE:
		return set_issuperset(ts, v.value(), w)
	case Py_LT:
		if PySet_GET_SIZE(v.value()) >= PySet_GET_SIZE(w) {
			return Py_False
		}
		return set_issubset(ts, v.value(), w)
	case Py_GT:
		if PySet_GET_SIZE(v.value()) <= PySet_GET_SIZE(w) {
			return Py_False
		}
		return set_issuperset(ts, v.value(), w)
	}
	return Py_NotImplemented
}

// set_add is set.add(object), the clinic wrapper of set_add_impl.
func set_add(ts *ThreadState, so, key Value) Value {
	return set_add_impl(ts, asSet(so), key)
}

// set_add_impl adds an element to a set. This has no effect if the element
// is already present.
func set_add_impl(ts *ThreadState, so *PySetObject, key Value) Value {
	if set_add_key(ts, so, key) != 0 {
		return NULL
	}
	return Py_None
}

// _PySet_Contains reports whether key is in the set or frozenset so: 1, 0,
// or -1 on error.
func _PySet_Contains(ts *ThreadState, so *PySetObject, key Value) int {
	hash := setHashFast(ts, key)
	if hash == -1 {
		if !PySet_Check(key) || !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			set_unhashable_type(ts, key)
			return -1
		}
		PyErr_Clear(ts)
		// Note that 'key' could be a set() or frozenset() object.  Unlike most
		// container types, set allows membership testing with a set key, even
		// though it is not hashable.
		hash = frozenset_hash_impl(key)
	}
	return set_contains_entry(ts, so, key, hash)
}

// set_contains is the in operator of sets.
func set_contains(ts *ThreadState, self, key Value) int {
	so := asSet(self)
	return _PySet_Contains(ts, so, key)
}

// set___contains__ is set.__contains__(object), the clinic wrapper of
// set___contains___impl.
func set___contains__(ts *ThreadState, so, key Value) Value {
	return set___contains___impl(ts, asSet(so), key)
}

// set___contains___impl is x.__contains__(y) <==> y in x.
func set___contains___impl(ts *ThreadState, so *PySetObject, key Value) Value {
	var result int

	result = _PySet_Contains(ts, so, key)
	if result < 0 {
		return NULL
	}
	return PyBool_FromLong(result != 0)
}

// frozenset___contains__ is frozenset.__contains__(object), the clinic
// wrapper of frozenset___contains___impl.
func frozenset___contains__(ts *ThreadState, so, key Value) Value {
	return frozenset___contains___impl(ts, asSet(so), key)
}

// frozenset___contains___impl is x.__contains__(y) <==> y in x.
func frozenset___contains___impl(ts *ThreadState, so *PySetObject, key Value) Value {
	var result int

	result = _PySet_Contains(ts, so, key)
	if result < 0 {
		return NULL
	}
	return PyBool_FromLong(result != 0)
}

// set_remove is set.remove(object), the clinic wrapper of set_remove_impl.
func set_remove(ts *ThreadState, so, key Value) Value {
	return set_remove_impl(ts, asSet(so), key)
}

// set_remove_impl removes an element from a set; it must be a member. If
// the element is not a member, raise a KeyError.
func set_remove_impl(ts *ThreadState, so *PySetObject, key Value) Value {
	var rv int

	rv = set_discard_key(ts, so, key)
	if rv < 0 {
		if !PySet_Check(key) || !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			return NULL
		}
		PyErr_Clear(ts)
		hash := frozenset_hash_impl(key)
		rv = set_discard_entry(ts, so, key, hash)
		if rv < 0 {
			return NULL
		}
	}

	if rv == DISCARD_NOTFOUND {
		_PyErr_SetKeyError(ts, key)
		return NULL
	}
	return Py_None
}

// set_discard is set.discard(object), the clinic wrapper of
// set_discard_impl.
func set_discard(ts *ThreadState, so, key Value) Value {
	return set_discard_impl(ts, asSet(so), key)
}

// set_discard_impl removes an element from a set if it is a member.
//
// Unlike set.remove(), the discard() method does not raise an exception
// when an element is missing from the set.
func set_discard_impl(ts *ThreadState, so *PySetObject, key Value) Value {
	var rv int

	rv = set_discard_key(ts, so, key)
	if rv < 0 {
		if !PySet_Check(key) || !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			return NULL
		}
		PyErr_Clear(ts)
		hash := frozenset_hash_impl(key)
		rv = set_discard_entry(ts, so, key, hash)
		if rv < 0 {
			return NULL
		}
	}
	return Py_None
}

// set___reduce__ is set.__reduce__(), the clinic wrapper of
// set___reduce___impl.
func set___reduce__(ts *ThreadState, so Value) Value {
	return set___reduce___impl(ts, asSet(so))
}

// set___reduce___impl returns state information for pickling.
func set___reduce___impl(ts *ThreadState, so *PySetObject) Value {
	var keys, args, state Value

	keys = PySequence_List(ts, so.value())
	if keys.IsNULL() {
		return NULL
	}
	args = PyTuple_Pack(keys)
	// orochi: _PyObject_GetState (Objects/typeobject.c) with required=0 is
	// so.__getstate__(): it calls an overriding __getstate__, and
	// object.__getstate__ does what it does for object's own. It is called
	// through the attribute, as typeobject.go does not have it.
	getstate := PyObject_GetAttr(ts, so.value(), _Py_ID.__getstate__.value())
	if getstate.IsNULL() {
		return NULL
	}
	state = _PyObject_CallNoArgs(ts, getstate)
	if state.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(typeValue(Py_TYPE(so.value())), args, state)
}

// set___sizeof__ is set.__sizeof__(), the clinic wrapper of
// set___sizeof___impl.
func set___sizeof__(ts *ThreadState, so Value) Value {
	return set___sizeof___impl(ts, asSet(so))
}

// set___sizeof___impl is S.__sizeof__() -> size of S in memory, in bytes
// (CPython's sizes).
func set___sizeof___impl(ts *ThreadState, so *PySetObject) Value {
	res := Py_TYPE(so.value()).TpBasicsize
	if !sameTable(so.table, so.smalltable[:]) {
		res += (so.mask + 1) * sizeofSetentry
	}
	return MakeInt(int64(res))
}

// set_init is set.__init__(iterable=(), /): it empties the set and adds
// the elements of iterable.
func set_init(ts *ThreadState, so Value, args *TupleObject, kwds *DictObject) int {
	self := asSet(so)
	var iterable Value

	if !_PyArg_NoKeywords(ts, "set", kwds) {
		return -1
	}
	if !PyArg_UnpackTuple(ts, args, Py_TYPE(self.value()).TpName, 0, 1, &iterable) {
		return -1
	}

	// orochi: without reference counts there is no
	// _PyObject_IsUniquelyReferenced; the path CPython takes for a set
	// only this thread can see, when fill is 0, does what this one does.
	if self.fill != 0 {
		set_clear_internal(self.value())
	}
	self.hash = -1

	if iterable.IsNULL() {
		return 0
	}
	return set_update_internal(ts, self, iterable)
}

// set_vectorcall is set(iterable=(), /).
func set_vectorcall(ts *ThreadState, t Value, args []Value, kwnames *TupleObject) Value {
	if !_PyArg_NoKwnames(ts, "set", kwnames) {
		return NULL
	}

	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "set", nargs, 0, 1) {
		return NULL
	}

	if nargs != 0 {
		return make_new_set(ts, asType(t), args[0])
	}

	return make_new_set(ts, asType(t), NULL)
}

// The docstrings of the methods (Objects/clinic/setobject.c.h).
const (
	set_pop__doc__ = "pop($self, /)\n--\n\n" +
		"Remove and return an arbitrary set element.\n\n" +
		"Raises KeyError if the set is empty."
	set_update__doc__ = "update($self, /, *others)\n--\n\n" +
		"Update the set, adding elements from all others."
	set_copy__doc__ = "copy($self, /)\n--\n\n" +
		"Return a shallow copy of a set."
	frozenset_copy__doc__ = "copy($self, /)\n--\n\n" +
		"Return a shallow copy of a set."
	set_clear__doc__ = "clear($self, /)\n--\n\n" +
		"Remove all elements from this set."
	set_union__doc__ = "union($self, /, *others)\n--\n\n" +
		"Return a new set with elements from the set and all others."
	set_intersection_multi__doc__ = "intersection($self, /, *others)\n--\n\n" +
		"Return a new set with elements common to the set and all others."
	set_intersection_update_multi__doc__ = "intersection_update($self, /, *others)\n--\n\n" +
		"Update the set, keeping only elements found in it and all others."
	set_isdisjoint__doc__ = "isdisjoint($self, other, /)\n--\n\n" +
		"Return True if two sets have a null intersection."
	set_difference_update__doc__ = "difference_update($self, /, *others)\n--\n\n" +
		"Update the set, removing elements found in others."
	set_difference_multi__doc__ = "difference($self, /, *others)\n--\n\n" +
		"Return a new set with elements in the set that are not in the others."
	set_symmetric_difference_update__doc__ = "symmetric_difference_update($self, other, /)\n--\n\n" +
		"Update the set, keeping only elements found in either set, but not in both."
	set_symmetric_difference__doc__ = "symmetric_difference($self, other, /)\n--\n\n" +
		"Return a new set with elements in either the set or other but not both."
	set_issubset__doc__ = "issubset($self, other, /)\n--\n\n" +
		"Report whether another set contains this set."
	set_issuperset__doc__ = "issuperset($self, other, /)\n--\n\n" +
		"Report whether this set contains another set."
	set_add__doc__ = "add($self, object, /)\n--\n\n" +
		"Add an element to a set.\n\n" +
		"This has no effect if the element is already present."
	set___contains____doc__ = "__contains__($self, object, /)\n--\n\n" +
		"x.__contains__(y) <==> y in x."
	frozenset___contains____doc__ = "__contains__($self, object, /)\n--\n\n" +
		"x.__contains__(y) <==> y in x."
	set_remove__doc__ = "remove($self, object, /)\n--\n\n" +
		"Remove an element from a set; it must be a member.\n\n" +
		"If the element is not a member, raise a KeyError."
	set_discard__doc__ = "discard($self, object, /)\n--\n\n" +
		"Remove an element from a set if it is a member.\n\n" +
		"Unlike set.remove(), the discard() method does not raise\n" +
		"an exception when an element is missing from the set."
	set___reduce____doc__ = "__reduce__($self, /)\n--\n\n" +
		"Return state information for pickling."
	set___sizeof____doc__ = "__sizeof__($self, /)\n--\n\n" +
		"S.__sizeof__() -> size of S in memory, in bytes."
)

// The method definitions shared by set and frozenset (the METHODDEF macros
// of Objects/clinic/setobject.c.h).
var (
	SET_POP_METHODDEF = PyMethodDef{MlName: "pop", MlMeth: methNoargs(set_pop),
		MlFlags: METH_NOARGS, MlDoc: set_pop__doc__}
	SET_UPDATE_METHODDEF = PyMethodDef{MlName: "update", MlMeth: methFastcall(set_update),
		MlFlags: METH_FASTCALL, MlDoc: set_update__doc__}
	SET_COPY_METHODDEF = PyMethodDef{MlName: "copy", MlMeth: methNoargs(set_copy),
		MlFlags: METH_NOARGS, MlDoc: set_copy__doc__}
	FROZENSET_COPY_METHODDEF = PyMethodDef{MlName: "copy", MlMeth: methNoargs(frozenset_copy),
		MlFlags: METH_NOARGS, MlDoc: frozenset_copy__doc__}
	SET_CLEAR_METHODDEF = PyMethodDef{MlName: "clear", MlMeth: methNoargs(set_clear),
		MlFlags: METH_NOARGS, MlDoc: set_clear__doc__}
	SET_UNION_METHODDEF = PyMethodDef{MlName: "union", MlMeth: methFastcall(set_union),
		MlFlags: METH_FASTCALL, MlDoc: set_union__doc__}
	SET_INTERSECTION_MULTI_METHODDEF = PyMethodDef{MlName: "intersection",
		MlMeth: methFastcall(set_intersection_multi), MlFlags: METH_FASTCALL,
		MlDoc: set_intersection_multi__doc__}
	SET_INTERSECTION_UPDATE_MULTI_METHODDEF = PyMethodDef{MlName: "intersection_update",
		MlMeth: methFastcall(set_intersection_update_multi), MlFlags: METH_FASTCALL,
		MlDoc: set_intersection_update_multi__doc__}
	SET_ISDISJOINT_METHODDEF = PyMethodDef{MlName: "isdisjoint", MlMeth: methO(set_isdisjoint),
		MlFlags: METH_O, MlDoc: set_isdisjoint__doc__}
	SET_DIFFERENCE_UPDATE_METHODDEF = PyMethodDef{MlName: "difference_update",
		MlMeth: methFastcall(set_difference_update), MlFlags: METH_FASTCALL,
		MlDoc: set_difference_update__doc__}
	SET_DIFFERENCE_MULTI_METHODDEF = PyMethodDef{MlName: "difference",
		MlMeth: methFastcall(set_difference_multi), MlFlags: METH_FASTCALL,
		MlDoc: set_difference_multi__doc__}
	SET_SYMMETRIC_DIFFERENCE_UPDATE_METHODDEF = PyMethodDef{MlName: "symmetric_difference_update",
		MlMeth: methO(set_symmetric_difference_update), MlFlags: METH_O,
		MlDoc: set_symmetric_difference_update__doc__}
	SET_SYMMETRIC_DIFFERENCE_METHODDEF = PyMethodDef{MlName: "symmetric_difference",
		MlMeth: methO(set_symmetric_difference), MlFlags: METH_O,
		MlDoc: set_symmetric_difference__doc__}
	SET_ISSUBSET_METHODDEF = PyMethodDef{MlName: "issubset", MlMeth: methO(set_issubset),
		MlFlags: METH_O, MlDoc: set_issubset__doc__}
	SET_ISSUPERSET_METHODDEF = PyMethodDef{MlName: "issuperset", MlMeth: methO(set_issuperset),
		MlFlags: METH_O, MlDoc: set_issuperset__doc__}
	SET_ADD_METHODDEF = PyMethodDef{MlName: "add", MlMeth: methO(set_add),
		MlFlags: METH_O, MlDoc: set_add__doc__}
	SET___CONTAINS___METHODDEF = PyMethodDef{MlName: "__contains__", MlMeth: methO(set___contains__),
		MlFlags: METH_O | METH_COEXIST, MlDoc: set___contains____doc__}
	FROZENSET___CONTAINS___METHODDEF = PyMethodDef{MlName: "__contains__",
		MlMeth: methO(frozenset___contains__), MlFlags: METH_O | METH_COEXIST,
		MlDoc: frozenset___contains____doc__}
	SET_REMOVE_METHODDEF = PyMethodDef{MlName: "remove", MlMeth: methO(set_remove),
		MlFlags: METH_O, MlDoc: set_remove__doc__}
	SET_DISCARD_METHODDEF = PyMethodDef{MlName: "discard", MlMeth: methO(set_discard),
		MlFlags: METH_O, MlDoc: set_discard__doc__}
	SET___REDUCE___METHODDEF = PyMethodDef{MlName: "__reduce__", MlMeth: methNoargs(set___reduce__),
		MlFlags: METH_NOARGS, MlDoc: set___reduce____doc__}
	SET___SIZEOF___METHODDEF = PyMethodDef{MlName: "__sizeof__", MlMeth: methNoargs(set___sizeof__),
		MlFlags: METH_NOARGS, MlDoc: set___sizeof____doc__}
)

// set_doc is the docstring of set.
const set_doc = "set(iterable=(), /)\n--\n\nBuild an unordered collection of unique elements."

// frozenset_doc is the docstring of frozenset.
const frozenset_doc = "frozenset(iterable=(), /)\n--\n\nBuild an immutable unordered collection of unique elements."

// ***** C API functions *************************************************

// PySet_New returns a new set of the elements of iterable (none when it is
// NULL).
func PySet_New(ts *ThreadState, iterable Value) Value {
	return make_new_set(ts, &PySet_Type, iterable)
}

// PyFrozenSet_New returns a new frozenset of the elements of iterable
// (none when it is NULL).
func PyFrozenSet_New(ts *ThreadState, iterable Value) Value {
	result := make_new_set(ts, &PyFrozenSet_Type, iterable)
	if !result.IsNULL() {
		_PyFrozenSet_MaybeUntrack(result)
	}
	return result
}

// PySet_Size returns len(anyset), or -1 with SystemError when anyset is not
// a set or a frozenset.
func PySet_Size(ts *ThreadState, anyset Value) int {
	if !PyAnySet_Check(anyset) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	return set_len(ts, anyset)
}

// PySet_Clear removes every element of the set set.
func PySet_Clear(ts *ThreadState, set Value) int {
	if !PySet_Check(set) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	set_clear(ts, set)
	return 0
}

// _PySet_ClearInternal removes every element of so.
func _PySet_ClearInternal(so *PySetObject) {
	set_clear_internal(so.value())
}

// PySet_Contains reports whether key is in the set or frozenset anyset: 1,
// 0, or -1 on error.
func PySet_Contains(ts *ThreadState, anyset, key Value) int {
	if !PyAnySet_Check(anyset) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	// orochi: C takes the set's critical section unless it is an exact
	// frozenset; both paths are this.
	return set_contains_key(ts, asSet(anyset), key)
}

// PySet_Discard removes key from the set set: 1 when it was there, 0 when
// it was not, or -1 on error.
func PySet_Discard(ts *ThreadState, set, key Value) int {
	if !PySet_Check(set) {
		PyErr_BadInternalCall(ts)
		return -1
	}

	return set_discard_key(ts, asSet(set), key)
}

// PySet_Add adds key to the set anyset, or to a frozenset being filled.
func PySet_Add(ts *ThreadState, anyset, key Value) int {
	// orochi: CPython lets only a frozenset that nothing else refers to
	// be filled (_PyObject_IsUniquelyReferenced); without reference counts
	// that cannot be known, so any frozenset is filled, and the callers
	// fill only the frozensets they have just made.
	if PySet_Check(anyset) {
		return set_add_key(ts, asSet(anyset), key)
	}

	if PyFrozenSet_Check(anyset) {
		// Since another key is added to the set, we must track the
		// frozenset if needed.
		if PyFrozenSet_CheckExact(anyset) {
			if PyObject_GC_IsTracked(anyset) != 0 || PyObject_GC_IsTracked(key) != 0 {
				asSet(anyset).gcTracking = setIsTracked // _PyObject_GC_TRACK(anyset)
			} else {
				asSet(anyset).gcTracking = setIsUntracked
			}
		}
		return set_add_key(ts, asSet(anyset), key)
	}

	PyErr_BadInternalCall(ts)
	return -1
}

// _PySet_NextEntry stores the next element of the set or frozenset set
// from position *pos, and its hash, in *key and *hash; it returns false
// when there are no more. orochi: C returns -1 with SystemError when set
// is not a set or a frozenset; with no thread state to raise it in, that
// bug of the caller panics.
func _PySet_NextEntry(set Value, pos *int, key *Value, hash *Py_hash_t) bool {
	var entry *setentry

	if !PyAnySet_Check(set) {
		panic("orochi: _PySet_NextEntry: bad argument to internal function")
	}
	if !set_next(asSet(set), pos, &entry) {
		return false
	}
	*key = entry.key.value()
	*hash = entry.key.hash()
	return true
}

// _PySet_NextEntryRef is _PySet_NextEntry (orochi: there are no
// references to take).
func _PySet_NextEntryRef(set Value, pos *int, key *Value, hash *Py_hash_t) bool {
	var entry *setentry

	if !PyAnySet_Check(set) {
		panic("orochi: _PySet_NextEntryRef: bad argument to internal function")
	}
	if !set_next(asSet(set), pos, &entry) {
		return false
	}
	*key = entry.key.value()
	*hash = entry.key.hash()
	return true
}

// PySet_Pop removes and returns an arbitrary element of the set set.
func PySet_Pop(ts *ThreadState, set Value) Value {
	if !PySet_Check(set) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return set_pop(ts, set)
}

// _PySet_Update adds the elements of iterable to the set set.
func _PySet_Update(ts *ThreadState, set, iterable Value) int {
	if !PySet_Check(set) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	return set_update_internal(ts, asSet(set), iterable)
}

// _PySet_Dummy is the dummy key, exported for the gdb plugin's benefit.
var _PySet_Dummy = dummy

// ***** Dummy Struct  *************************************************

// dummy_repr is repr(dummy).
func dummy_repr(ts *ThreadState, op Value) Value {
	return PyUnicode_FromString("<dummy key>")
}

// _PySetDummy_Type is the type of the dummy key. As in CPython, it is not
// readied.
var _PySetDummy_Type TypeObject

var set_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbSubtract:        set_sub,
		NbAnd:             set_and,
		NbXor:             set_xor,
		NbOr:              set_or,
		NbInplaceSubtract: set_isub,
		NbInplaceAnd:      set_iand,
		NbInplaceXor:      set_ixor,
		NbInplaceOr:       set_ior,
	},
	PySequenceMethods: PySequenceMethods{
		SqLength:   set_len,
		SqContains: set_contains,
	},
}

var frozenSet_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbSubtract: set_sub,
		NbAnd:      set_and,
		NbXor:      set_xor,
		NbOr:       set_or,
	},
	PySequenceMethods: PySequenceMethods{
		SqLength:   set_len,
		SqContains: set_contains,
	},
}

func init() {
	PySet_Type = TypeObject{
		TpName:      "set",
		TpBasicsize: 200, // sizeof(PySetObject)
		TpRepr:      set_repr,
		TypeSlots:   &set_slots,
		TpHash:      PyObject_HashNotImplemented,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_BASETYPE |
			_Py_TPFLAGS_MATCH_SELF,
		TpDoc:            set_doc,
		TpRichcompare:    set_richcompare,
		TpWeaklistoffset: 192, // offsetof(PySetObject, weakreflist)
		TpIter:           set_iter,
		TpMethods: []PyMethodDef{
			SET_ADD_METHODDEF,
			SET_CLEAR_METHODDEF,
			SET___CONTAINS___METHODDEF,
			SET_COPY_METHODDEF,
			SET_DISCARD_METHODDEF,
			SET_DIFFERENCE_MULTI_METHODDEF,
			SET_DIFFERENCE_UPDATE_METHODDEF,
			SET_INTERSECTION_MULTI_METHODDEF,
			SET_INTERSECTION_UPDATE_MULTI_METHODDEF,
			SET_ISDISJOINT_METHODDEF,
			SET_ISSUBSET_METHODDEF,
			SET_ISSUPERSET_METHODDEF,
			SET_POP_METHODDEF,
			SET___REDUCE___METHODDEF,
			SET_REMOVE_METHODDEF,
			SET___SIZEOF___METHODDEF,
			SET_SYMMETRIC_DIFFERENCE_METHODDEF,
			SET_SYMMETRIC_DIFFERENCE_UPDATE_METHODDEF,
			SET_UNION_METHODDEF,
			SET_UPDATE_METHODDEF,
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "sets are generic over the type of their elements"},
		},
		TpInit:       set_init,
		TpNew:        set_new,
		TpVectorcall: set_vectorcall,
		layout:       layoutOfWeak(0, func(o *PySetObject) **weakrefList { return &o.weakreflist }),
	}

	// frozenset object ********************************************************

	PyFrozenSet_Type = TypeObject{
		TpName:      "frozenset",
		TpBasicsize: 200, // sizeof(PySetObject)
		TpRepr:      set_repr,
		TypeSlots:   &frozenSet_slots,
		TpHash:      frozenset_hash,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_BASETYPE |
			_Py_TPFLAGS_MATCH_SELF,
		TpDoc:            frozenset_doc,
		TpRichcompare:    set_richcompare,
		TpWeaklistoffset: 192, // offsetof(PySetObject, weakreflist)
		TpIter:           set_iter,
		TpMethods: []PyMethodDef{
			FROZENSET___CONTAINS___METHODDEF,
			FROZENSET_COPY_METHODDEF,
			SET_DIFFERENCE_MULTI_METHODDEF,
			SET_INTERSECTION_MULTI_METHODDEF,
			SET_ISDISJOINT_METHODDEF,
			SET_ISSUBSET_METHODDEF,
			SET_ISSUPERSET_METHODDEF,
			SET___REDUCE___METHODDEF,
			SET___SIZEOF___METHODDEF,
			SET_SYMMETRIC_DIFFERENCE_METHODDEF,
			SET_UNION_METHODDEF,
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "frozensets are generic over the type of their elements"},
		},
		TpNew:        frozenset_new,
		TpVectorcall: frozenset_vectorcall,
		layout:       layoutOfWeak(0, func(o *PySetObject) **weakrefList { return &o.weakreflist }),
	}

	PySetIter_Type = TypeObject{
		fastIter:    fastIterSet,
		TpName:      "set_iterator",
		TpBasicsize: 48, // sizeof(setiterobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  setiter_iternext,
		TpMethods: []PyMethodDef{
			{MlName: "__length_hint__", MlMeth: methNoargs(setiter_len), MlFlags: METH_NOARGS,
				MlDoc: length_hint_doc},
			{MlName: "__reduce__", MlMeth: methNoargs(setiter_reduce), MlFlags: METH_NOARGS,
				MlDoc: reduce_doc},
		},
		layout: layoutOf[setiterobject](0),
	}

	_PySetDummy_Type = TypeObject{
		TpName:    "<dummy key> type",
		TpRepr:    dummy_repr,
		TpFlags:   Py_TPFLAGS_DEFAULT,
		TypeSlots: &emptyTypeSlots,
		layout:    layoutOf[Object](0),
	}
	_dummy_struct.ObType = &_PySetDummy_Type

	registerStaticType(&PySet_Type)
	registerStaticType(&PyFrozenSet_Type)
	registerStaticType(&PySetIter_Type)
}
