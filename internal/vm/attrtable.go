// The second level of the attribute caches: what a load or a store of an
// attribute found for a type for which the instruction's own cache has no room,
// at a site with more types than that has entries (inlineCache, attrPolyCache),
// or at one that waits before it plans again (attrCacheMayFill). orochi: CPython
// runs the full protocol there.

package vm

import "unsafe"

// attrTable is the table of an interpreter. An entry is an inlineCache, with the
// same guards: the version of the type, which is never used again, and the shape
// of the instance. It borrows the type and the value as that does (publishBorrowed),
// and holds the name, so that the address of the name stays its own, and the shape.
// What decides most misses is apart in tags, which are small: a program with more
// types and attributes than entries then waits for no memory because of the table.
type attrTable struct {
	tags    []attrTableTags // as many as entries, a power of two
	entries [][attrTableWays]attrTableEntry
	fills   int // since the table has its size
}

// attrTableTags are what a set of entries is for: a key has its entry in one place
// of its set.
type attrTableTags struct {
	keys         [attrTableWays]uint32 // the hashes (attrTableSlot)
	next         uint8                 // the entry that the next fill replaces
	backoff      uint8                 // misses before the next fill, as in an inlineCache
	backoffShift uint8
}

type attrTableEntry struct {
	name  *StrObject
	cache inlineCache
}

const (
	attrTableMinSets    = 1 << 6 // 13 KiB
	attrTableMaxSets    = 1 << 10
	attrTableWays       = 2
	attrTableMaxBackoff = 4 // of backoffShift
)

// attrTableMisses is how many uses find no room in the caches of their instructions
// before an interpreter gets a table: one that has started and imported a few
// modules has none.
const attrTableMisses = 1000

// attrTableReady reports whether ts's interpreter has its table.
func attrTableReady(ts *ThreadState) bool {
	in := ts.interp
	if in.attrTable != nil {
		return true
	}
	if in.attrTableMisses++; in.attrTableMisses < attrTableMisses {
		return false
	}
	in.attrTable = &attrTable{}
	in.attrTable.resize(attrTableMinSets)
	return true
}

// resize makes t empty, with room for sets.
func (t *attrTable) resize(sets int) {
	*t = attrTable{tags: make([]attrTableTags, sets), entries: make([][attrTableWays]attrTableEntry, sets)}
}

// set is the index of the entries for key.
func (t *attrTable) set(key uint32) int { return int(key) & (len(t.tags) - 1) }

// What an entry is for: a load, a load for a call, which can have another result,
// or a store.
const (
	attrTableLoad = iota
	attrTableMethod
	attrTableStore
)

// attrTableSlot is where the table has what a use finds for a name: for the
// version of the type of an object, or of itself for a class, and its shape.
type attrTableSlot struct {
	table *attrTable
	key   uint32
}

// attrTableAt is the slot in the table of ts's interpreter, which has one.
func attrTableAt(ts *ThreadState, obj Value, name *StrObject, use uintptr) attrTableSlot {
	h := uintptr(unsafe.Pointer(name))>>4 ^ use<<7
	tp := Py_TYPE(obj)
	if tp.TpFlags&Py_TPFLAGS_TYPE_SUBCLASS != 0 {
		tp = asType(obj)
	} else if l := tp.layout; layoutHasManagedExtDict(l) {
		h ^= uintptr(unsafe.Pointer(instExtOf(obj, l).shape)) >> 5
	}
	h ^= uintptr(tp.TpVersionTag) * 0x9E3779B1
	return attrTableSlot{ts.interp.attrTable, uint32(h ^ h>>16)}
}

// entry returns the entry of s if there is one for name, or nil. Its guards decide
// whether it is the one: two uses can have one key.
func (s attrTableSlot) entry(name *StrObject) *attrTableEntry {
	i := s.table.set(s.key)
	for way, key := range &s.table.tags[i].keys {
		if key == s.key {
			if e := &s.table.entries[i][way]; e.name == name {
				return e
			}
		}
	}
	return nil
}

// mayFill reports whether an entry is filled for s, which has not hit. A set that
// more uses want than it has entries, or for whose uses there is no plan, is left
// alone for longer each time.
func (s attrTableSlot) mayFill() bool {
	t := &s.table.tags[s.table.set(s.key)]
	if t.backoff != 0 {
		t.backoff--
		return false
	}
	if t.backoffShift < attrTableMaxBackoff {
		t.backoffShift++
	}
	t.backoff = 1<<t.backoffShift - 1
	return true
}

// fill gives an entry for s the plan for name of a tp. A property is left to the
// instructions' own caches, which hold its getter (fillAttrCache).
func (s attrTableSlot) fill(tp *TypeObject, name *StrObject, plan attrCachePlan) {
	if plan.kind == cacheEmpty || plan.kind == cacheAttrProperty {
		return
	}
	if s.table.fills++; s.table.fills > 4*attrTableWays*len(s.table.tags) && len(s.table.tags) < attrTableMaxSets {
		// Each entry was filled four times over: the program uses more.
		s.table.resize(4 * len(s.table.tags))
	}
	i := s.table.set(s.key)
	t := &s.table.tags[i]
	way := t.next % attrTableWays
	t.next = way + 1
	e := &s.table.entries[i][way]
	fillAttrCache(&e.cache, tp, plan)
	e.name = name
	t.keys[way] = s.key
}

// loadAttrByTable is PyObject_GetAttr through the table.
func loadAttrByTable(ts *ThreadState, obj Value, name *StrObject) Value {
	if !attrTableReady(ts) {
		return PyObject_GetAttr(ts, obj, name.value())
	}
	slot := attrTableAt(ts, obj, name, attrTableLoad)
	if e := slot.entry(name); e != nil {
		if value, ok := loadAttrCacheHit(ts, obj, &e.cache, name); ok {
			return value
		}
	}
	if !slot.mayFill() {
		return PyObject_GetAttr(ts, obj, name.value())
	}
	tp, plan := Py_TYPE(obj), planAttrCache(ts, obj, name, false)
	value := PyObject_GetAttr(ts, obj, name.value())
	if !value.IsNULL() {
		slot.fill(tp, name, plan)
	}
	return value
}

// loadMethodByTable is _PyObject_GetMethod through the table.
func loadMethodByTable(ts *ThreadState, obj Value, name *StrObject, method *Value) int {
	if !attrTableReady(ts) {
		return _PyObject_GetMethod(ts, obj, name, method)
	}
	slot := attrTableAt(ts, obj, name, attrTableMethod)
	if e := slot.entry(name); e != nil {
		if isMeth, ok := loadMethodCacheHit(ts, obj, name, &e.cache, method); ok {
			return isMeth
		}
	}
	if !slot.mayFill() {
		return _PyObject_GetMethod(ts, obj, name, method)
	}
	tp, plan := Py_TYPE(obj), planAttrCache(ts, obj, name, true)
	isMeth := _PyObject_GetMethod(ts, obj, name, method)
	if !method.IsNULL() {
		slot.fill(tp, name, plan)
	}
	return isMeth
}

// storeAttrByTable is PyObject_SetAttr through the table.
func storeAttrByTable(ts *ThreadState, obj Value, name *StrObject, value Value) int {
	if !attrTableReady(ts) {
		return PyObject_SetAttr(ts, obj, name.value(), value)
	}
	slot := attrTableAt(ts, obj, name, attrTableStore)
	if e := slot.entry(name); e != nil && storeAttrCacheHit(obj, value, &e.cache, name) {
		return 0
	}
	if !slot.mayFill() {
		return PyObject_SetAttr(ts, obj, name.value(), value)
	}
	tp := Py_TYPE(obj)
	plan, res := storeAttrPlanned(ts, obj, name, value)
	if res == 0 {
		slot.fill(tp, name, plan)
	}
	return res
}
