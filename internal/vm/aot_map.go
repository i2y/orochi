package vm

import "math"

// The operations of compiled code on exact dicts and sets, and the steps of
// the iterators of loops. As those of aot_cont.go, they run no Python code
// and raise nothing, and report ok false with nothing done where the
// interpreter would do one of the two.
//
// A lookup compares the key with the keys of the table that have its hash.
// All keys of a table of strs are exact strs. In another table a key can be
// an object with an __eq__ of its own, whatever compiled code looks up, so
// that the lookups here compare with AOTSame and give up at such a key.
//
// orochi: none of this is CPython's.

// aotNotSafe is what aotDictLookup returns when a comparison can run Python
// code.
const aotNotSafe = DKIX_ERROR

// aotDictLookup returns the index of the entry of key, whose hash aotHash
// found, in the table of mp, DKIX_EMPTY when there is none, or aotNotSafe.
func aotDictLookup(ts *ThreadState, mp *DictObject, key Value, hash Py_hash_t) int {
	dk := mp.maKeys
	if key.O == smallIntObject || key.O.ObType == &PyUnicode_Type {
		if ix := dictProbe(dk, key, hash); ix != dictProbeSlow {
			return ix
		}
	} else if dk.dkKind != DICT_KEYS_GENERAL {
		// No other value that has a hash here is equal to a str.
		return DKIX_EMPTY
	}
	if ix := dictProbeObject(dk, key, hash); ix != dictProbeSlow {
		return ix
	}
	// The other comparisons count in the recursion.
	if !AOTCompareRoom(ts) {
		return aotNotSafe
	}
	mask := DK_MASK(dk)
	perturb := uint(hash)
	i := uint(hash) & mask
	for {
		ix := dictkeys_get_index(dk, i)
		if ix >= 0 {
			if ep := generalEntryAt(dk.dkEntries, ix); ep.tableKey().hashIs(hash) {
				eq, ok := AOTSame(ts, ep.key(), key)
				if !ok {
					return aotNotSafe
				}
				if eq {
					return ix
				}
			}
		} else if ix == DKIX_EMPTY {
			return DKIX_EMPTY
		}
		perturb >>= PERTURB_SHIFT
		i = mask & (i*5 + perturb + 1)
	}
}

// AOTDictFind looks key up in the dict d: its value, and whether d has it.
func AOTDictFind(ts *ThreadState, d, key Value) (v Value, found, ok bool) {
	mp := asDict(d)
	var hash Py_hash_t
	if key.O == smallIntObject {
		hash = longHashSmall(int64(key.N))
	} else if hash, ok = aotHash(ts, key); !ok {
		return NULL, false, false
	}
	ix := aotDictLookup(ts, mp, key, hash)
	if ix < 0 {
		return NULL, false, ix == DKIX_EMPTY
	}
	return mp.maKeys.slot(ix).meValue, true, true
}

// AOTDictLen is len(d) of the dict d.
func AOTDictLen(d Value) int64 { return int64(asDict(d).maUsed) }

// AOTDictStore is d[key] = v of the dict d.
func AOTDictStore(ts *ThreadState, d, key, v Value) bool {
	mp := asDict(d)
	return dictSetFast(mp, key, v) || aotDictStore(ts, mp, key, v)
}

// aotDictStore is AOTDictStore where the table grows, or the key is not a
// small int or a str. The dict of a type is the interpreter's: a change of it
// has more to do.
func aotDictStore(ts *ThreadState, mp *DictObject, key, v Value) bool {
	if mp.maOwner != nil {
		return false
	}
	hash, ok := aotHash(ts, key)
	if !ok {
		return false
	}
	if mp.maKeys == Py_EMPTY_KEYS {
		return insert_to_emptydict(mp, key, hash, v) == 0
	}
	ix := aotDictLookup(ts, mp, key, hash)
	if ix == aotNotSafe {
		return false
	}
	if dk := mp.maKeys; ix >= 0 && dk.dkKind == DICT_KEYS_GENERAL && mp.maVersion&dictLazyWatch == 0 {
		generalEntryAt(dk.dkEntries, ix).meValue = v
		return true
	}
	// insertdict makes the comparisons of the lookup again. It raises when
	// there is no memory for a larger table, before it changes anything.
	return aotDid(ts, insertdict(ts, mp, key, hash, v))
}

// AOTDictDelete is del d[key] of the dict d; ok is false when d does not have
// the key.
func AOTDictDelete(ts *ThreadState, d, key Value) bool {
	mp := asDict(d)
	hash, ok := aotHash(ts, key)
	if !ok || mp.maOwner != nil {
		return false
	}
	ix := aotDictLookup(ts, mp, key, hash)
	if ix < 0 {
		return false
	}
	delitem_common(mp, hash, ix, mp.maKeys.slot(ix).meValue)
	return true
}

// AOTDictUpdate is d.update(e) of two dicts.
func AOTDictUpdate(ts *ThreadState, d, e Value) bool {
	mp, other := asDict(d), asDict(e)
	if mp == other || other.maUsed == 0 {
		return true
	}
	if mp.maOwner != nil || !aotKeysSafe(ts, mp) || !aotKeysSafe(ts, other) {
		return false
	}
	// When there is no memory for a larger table, some of the keys are in it.
	// Nobody sees that they are stored again.
	return aotDid(ts, dict_merge(ts, d, e, 1, nil))
}

// aotKeySafe is aotKeysSafe for one key. Ints held in values and exact strs are
// compared without a count in the recursion (quietEqual).
func aotKeySafe(ts *ThreadState, key Value) bool {
	switch aotClassOf(key) {
	case aotStr:
		return true
	case aotNumber, aotNone:
		return key.O == smallIntObject || AOTCompareRoom(ts)
	case aotOther:
		return aotClassOfRest(key) == aotPlain && AOTCompareRoom(ts)
	}
	return false
}

// aotKeysSafe reports whether the comparisons of the keys of mp with one
// another, and with the keys of another such dict, run no Python code and find
// room in the recursion where they count in it.
func aotKeysSafe(ts *ThreadState, mp *DictObject) bool {
	dk := mp.maKeys
	if dk.dkKind != DICT_KEYS_GENERAL {
		return true
	}
	for i := range DK_ENTRIES(dk)[:dk.dkNentries] {
		if key := DK_ENTRIES(dk)[i].key(); !key.IsNULL() && !aotKeySafe(ts, key) {
			return false
		}
	}
	return true
}

// AOTDictClear is d.clear() of the dict d.
func AOTDictClear(d Value) bool {
	if asDict(d).maOwner != nil {
		return false
	}
	clear_lock_held(d)
	return true
}

// AOTDictFrom is dict(d) of the dict d, whose table is another one than that
// of d.copy() where keys of d were deleted.
func AOTDictFrom(ts *ThreadState, d Value) (Value, bool) {
	e := PyDict_New()
	if !AOTDictUpdate(ts, e, d) {
		return NULL, false
	}
	return e, true
}

// AOTDictCopy is d.copy() of the dict d.
func AOTDictCopy(ts *ThreadState, d Value) (Value, bool) {
	mp := asDict(d)
	if mp.maUsed < (int(mp.maKeys.dkNentries)*2)/3 && !aotKeysSafe(ts, mp) {
		// The copy inserts the keys one by one.
		return NULL, false
	}
	return aotDone(ts, copy_lock_held(ts, d, false))
}

// AOTDictOf is BuildMap: the dict of items, a key, its value, the next key and
// so on, with room for all of them from the start, as dictFromPairs makes it.
func AOTDictOf(ts *ThreadState, items ...Value) (Value, bool) {
	unicode := true
	for i := 0; i < len(items) && unicode; i += 2 {
		unicode = items[i].O.ObType == &PyUnicode_Type
	}
	if unicode {
		return dictFromPairs(ts, items), true // strs need no Python code
	}
	d := dict_new_presized(len(items)/2, false)
	for i := 0; i < len(items); i += 2 {
		if !AOTDictStore(ts, d, items[i], items[i+1]) {
			return NULL, false
		}
	}
	return d, true
}

// aotDictSeq returns the dict of a dict, or of a view of a dict that is no
// subclass's, and which of its iterators runs over it.
func aotDictSeq(v Value) (*DictObject, *TypeObject) {
	switch v.O.ObType {
	case &PyDict_Type:
		return asDict(v), &PyDictIterKey_Type
	case &PyDictKeys_Type:
		return cast[_PyDictViewObject](v.O).dvDict, &PyDictIterKey_Type
	case &PyDictValues_Type:
		return cast[_PyDictViewObject](v.O).dvDict, &PyDictIterValue_Type
	case &PyDictItems_Type:
		return cast[_PyDictViewObject](v.O).dvDict, &PyDictIterItem_Type
	}
	return nil, nil
}

// Sets.

// aotSetLookup returns the entry of key, whose hash aotHash found, in so: the
// entry that holds it, an unused one when so does not have it, or nil when a
// comparison can run Python code. It probes as set_lookkey.
func aotSetLookup(ts *ThreadState, so *PySetObject, key Value, hash Py_hash_t) *setentry {
	table, mask := so.table, uint64(so.mask)
	perturb := uint64(hash)
	i := perturb & mask
	for {
		j, probes := i, 0
		if i+LINEAR_PROBES <= mask {
			probes = LINEAR_PROBES
		}
		for ; probes >= 0; probes-- {
			entry := &table[j]
			if entry.key.IsNULL() {
				return entry
			}
			if entry.key.hashIs(hash) {
				eq := quietEqual(entry.key.value(), key, quietKeyBudget)
				if eq < 0 {
					// This comparison counts in the recursion.
					same, ok := AOTSame(ts, entry.key.value(), key)
					if !ok || !AOTCompareRoom(ts) {
						return nil
					}
					eq = b2i(same)
				}
				if eq > 0 {
					return entry
				}
			}
			j++
		}
		perturb >>= PERTURB_SHIFT
		i = (i*5 + 1 + perturb) & mask
	}
}

// AOTSetHas is key in s of an exact set or frozenset.
func AOTSetHas(ts *ThreadState, s, key Value) (r, ok bool) {
	hash, ok := aotHash(ts, key)
	if !ok {
		return false, false
	}
	entry := aotSetLookup(ts, asSet(s), key, hash)
	if entry == nil {
		return false, false
	}
	return !entry.key.IsNULL(), true
}

// AOTSetPut is s.add(key) of the set s.
func AOTSetPut(ts *ThreadState, s, key Value) bool {
	so := asSet(s)
	if setAddFast(so, key) {
		return true
	}
	hash, ok := aotHash(ts, key)
	if !ok || aotSetLookup(ts, so, key, hash) == nil {
		return false
	}
	// The key is in the set when there is no memory for a larger table, and
	// the next one that is added tries again.
	aotDid(ts, set_add_entry(ts, so, key, hash))
	return true
}

// AOTSetUpdate is s.update(v) of the set s and an exact list, tuple, set or
// frozenset.
func AOTSetUpdate(ts *ThreadState, s, v Value) bool {
	if t := v.O.ObType; t == &PyList_Type || t == &PyTuple_Type {
		// An item that cannot be added stops the work. Those before it are in
		// the set, where the interpreter, which begins again, finds them.
		for _, x := range aotItems(v) {
			if !AOTSetPut(ts, s, x) {
				return false
			}
		}
		return true
	}
	// The interpreter makes the table large enough first, which the order of
	// the items shows.
	so, other := asSet(s), asSet(v)
	if so.fill != 0 && (!aotItemsSafe(ts, so) || !aotItemsSafe(ts, other)) {
		return false
	}
	return aotDid(ts, set_merge_lock_held(ts, so, v))
}

// aotItemsSafe is aotKeysSafe for the items of a set.
func aotItemsSafe(ts *ThreadState, so *PySetObject) bool {
	for i := range so.table[:so.mask+1] {
		if key := so.table[i].key; !key.IsNULL() && key.O != &_dummy_struct && !aotKeySafe(ts, key.value()) {
			return false
		}
	}
	return true
}

// AOTSetLen is len(s) of an exact set or frozenset.
func AOTSetLen(s Value) int64 { return int64(asSet(s).used) }

// AOTSetDiscard is s.discard(key) of the set s. found is whether s had the
// key, where s.remove(key) does not raise.
func AOTSetDiscard(ts *ThreadState, s, key Value) (found, ok bool) {
	so := asSet(s)
	hash, ok := aotHash(ts, key)
	if !ok {
		return false, false
	}
	entry := aotSetLookup(ts, so, key, hash)
	if entry == nil {
		return false, false
	}
	if entry.key.IsNULL() {
		return false, true
	}
	entry.key = dummy
	so.used--
	return true, true
}

// AOTSetClear is s.clear() of the set s.
func AOTSetClear(s Value) { set_clear_internal(s) }

// AOTSetOf is BuildSet: the set of items.
func AOTSetOf(ts *ThreadState, items ...Value) (Value, bool) {
	s := make_new_set(ts, &PySet_Type, NULL)
	for _, v := range items {
		if !AOTSetPut(ts, s, v) {
			return NULL, false
		}
	}
	return s, true
}

// AOTSetFrom is set(v) of an iterable (aot_iter.go).
func AOTSetFrom(ts *ThreadState, v Value) (Value, bool) {
	switch v.O.ObType {
	case &PyList_Type, &PyTuple_Type:
		return AOTSetOf(ts, aotItems(v)...)
	case &PySet_Type, &PyFrozenSet_Type:
		// The table of another set is copied without a comparison.
		return aotDone(ts, make_new_set(ts, &PySet_Type, v))
	case &PyDict_Type:
		if !aotKeysSafe(ts, asDict(v)) {
			return NULL, false
		}
		return aotDone(ts, make_new_set(ts, &PySet_Type, v))
	}
	// An item that is no key must not be gone from an iterator.
	return aotTaking(v, func() (Value, bool) {
		l, ok := AOTListOf(ts, v)
		if !ok {
			return NULL, false
		}
		return AOTSetOf(ts, asList(l).ObItem...)
	})
}

// Iterators.
//
// Compiled code holds the iterators of dicts, sets and strs, and enumerate
// and zip, as the objects that the interpreter would have, and makes their
// steps with the functions below.

// The results of a step of an iterator.
const (
	AOTIterItem = iota // there is an item
	AOTIterEnd         // the iterator is exhausted
	AOTIterStop        // the interpreter has to make the step; nothing is done
)

// AOTIterOf is iter(v) of an exact dict, a view of a dict, an exact set,
// frozenset, str, list, tuple or deque.
func AOTIterOf(ts *ThreadState, v Value) (Value, bool) {
	if d, typ := aotDictSeq(v); d != nil {
		return dictiter_new(d, typ), true
	}
	switch v.O.ObType {
	case &PySet_Type, &PyFrozenSet_Type:
		return set_iter(ts, v), true
	case &PyUnicode_Type:
		return unicode_iter(ts, v), true
	case &PyList_Type:
		return AOTListIter(v, 0), true
	case &PyTuple_Type:
		return AOTTupleIter(v, 0), true
	case &deque_type:
		return deque_iter(ts, v), true
	}
	return NULL, false
}

// AOTDictNext is the step of the iterator it of a dict, over its keys,
// values or items: the next key and its value.
func AOTDictNext(it Value) (k, v Value, state int) {
	di := cast[dictiterobject](it.O)
	d := di.diDict
	if d == nil {
		return NULL, NULL, AOTIterEnd
	}
	if di.diUsed != d.maUsed {
		return NULL, NULL, AOTIterStop
	}
	dk := d.maKeys
	i, n := di.diPos, int(dk.dkNentries)
	for i < n && dk.slot(i).meValue.IsNULL() {
		i++
	}
	if i >= n {
		di.diDict = nil
		return NULL, NULL, AOTIterEnd
	}
	if di.len == 0 {
		// The keys changed: a RuntimeError.
		return NULL, NULL, AOTIterStop
	}
	di.diPos = i + 1
	di.len--
	return dk.key(i), dk.slot(i).meValue, AOTIterItem
}

// aotDictChanged reports whether the next step of di raises RuntimeError.
func aotDictChanged(di *dictiterobject) bool {
	d := di.diDict
	if di.diUsed != d.maUsed {
		return true
	}
	if di.len == 0 {
		// The step took as many keys as there were: no other one may come.
		for i := di.diPos; i < int(d.maKeys.dkNentries); i++ {
			if !d.maKeys.slot(i).meValue.IsNULL() {
				return true
			}
		}
	}
	return false
}

// AOTSetNext is the step of the iterator it of a set or a frozenset.
func AOTSetNext(it Value) (v Value, state int) {
	si := cast[setiterobject](it.O)
	so := si.siSet
	if so == nil {
		return NULL, AOTIterEnd
	}
	if si.siUsed != so.used {
		return NULL, AOTIterStop
	}
	i := si.siPos
	for i <= so.mask && (so.table[i].key.IsNULL() || so.table[i].key.O == &_dummy_struct) {
		i++
	}
	si.siPos = i + 1
	if i > so.mask {
		si.siSet = nil
		return NULL, AOTIterEnd
	}
	si.len--
	return so.table[i].key.value(), AOTIterItem
}

// AOTNext is the step of the iterator it of a list, tuple, range, dict, set or
// str, or of an enumerate or a zip of these.
func AOTNext(ts *ThreadState, it Value) (v Value, state int) {
	switch it.O.ObType {
	case &PyEnum_Type, &PyDictIterItem_Type:
		a, b, state := AOTPairNext(ts, it)
		if state != AOTIterItem {
			return NULL, state
		}
		return PyTuple_Pack(a, b), AOTIterItem
	case &PyZip_Type:
		its := aotZipSafe(it)
		if its == nil {
			return NULL, AOTIterStop
		}
		t := PyTuple_New(len(its))
		for i, x := range its {
			if t.ObItem[i], state = aotLeafNext(ts, x); state != AOTIterItem {
				return NULL, state
			}
		}
		return t.value(), AOTIterItem
	}
	return aotLeafNext(ts, it)
}

// AOTPairNext is AOTNext for an iterator of pairs: an enumerate, a zip of two
// iterators, or the items of a dict. It makes no tuple.
func AOTPairNext(ts *ThreadState, it Value) (a, b Value, state int) {
	switch it.O.ObType {
	case &PyDictIterItem_Type:
		return AOTDictNext(it)
	case &PyEnum_Type:
		en := cast[enumobject](it.O)
		if en.en_index == math.MaxInt {
			return NULL, NULL, AOTIterStop
		}
		if t := en.en_sit.O.ObType; t == &PyEnum_Type || t == &PyZip_Type || t == &PyDictIterItem_Type {
			b, state = AOTNext(ts, en.en_sit)
		} else {
			b, state = aotLeafNext(ts, en.en_sit)
		}
		if state != AOTIterItem {
			return NULL, NULL, state
		}
		a = MakeInt(int64(en.en_index))
		en.en_index++
		return a, b, AOTIterItem
	case &PyZip_Type:
		its := aotZipSafe(it)
		if len(its) != 2 {
			return NULL, NULL, AOTIterStop
		}
		if a, state = aotLeafNext(ts, its[0]); state != AOTIterItem {
			return NULL, NULL, state
		}
		if b, state = aotLeafNext(ts, its[1]); state != AOTIterItem {
			return NULL, NULL, state
		}
		return a, b, AOTIterItem
	}
	return NULL, NULL, AOTIterStop
}

// aotLeafNext is the step of an iterator whose items are not those of other
// iterators.
func aotLeafNext(ts *ThreadState, it Value) (v Value, state int) {
	switch it.O.ObType {
	case &PyListIter_Type:
		v = listiter_next(ts, it)
	case &PyTupleIter_Type, &PyListRevIter_Type, &PyUnicodeIter_Type, &_PyUnicodeASCIIIter_Type:
		v = it.O.ObType.TpIternext(ts, it)
	case &PyRangeIter_Type:
		// rangeiter_next looks at the eval breaker.
		r := cast[_PyRangeIterObject](it.O)
		if r.len > 0 {
			v = MakeInt(r.start)
			r.start += r.step
			r.len--
		}
	case &PySetIter_Type:
		return AOTSetNext(it)
	case &dequeiter_type:
		if x := dequeiterobject_CAST(it); x.state != x.deque.state {
			return NULL, AOTIterStop // it raises
		}
		v = dequeiter_next(ts, it)
	case &PyDictIterKey_Type:
		v, _, state = AOTDictNext(it)
		return v, state
	case &PyDictIterValue_Type:
		_, v, state = AOTDictNext(it)
		return v, state
	default:
		return NULL, AOTIterStop
	}
	if v.IsNULL() {
		return NULL, AOTIterEnd
	}
	return v, AOTIterItem
}

// aotZipSafe returns the iterators of the zip it when none of their next steps
// can stop, as the first ones may be made by then; else nil. So a zip of an
// enumerate or of another zip is the interpreter's.
func aotZipSafe(it Value) []Value {
	lz := cast[zipobject](it.O)
	if lz.strict != 0 {
		return nil
	}
	its := asTuple(lz.ittuple).ObItem
	for i, x := range its {
		switch x.O.ObType {
		case &PyListIter_Type, &PyTupleIter_Type, &PyListRevIter_Type, &PyUnicodeIter_Type, &_PyUnicodeASCIIIter_Type, &PyRangeIter_Type:
			continue
		case &PyDictIterKey_Type, &PyDictIterValue_Type:
			if di := cast[dictiterobject](x.O); di.diDict != nil && aotDictChanged(di) {
				return nil
			}
		case &PySetIter_Type:
			if si := cast[setiterobject](x.O); si.siSet != nil && si.siUsed != si.siSet.used {
				return nil
			}
		case &dequeiter_type:
			if di := dequeiterobject_CAST(x); di.state != di.deque.state {
				return nil
			}
		default:
			return nil
		}
		// One iterator twice takes two steps.
		for _, y := range its[:i] {
			if Is(x, y) {
				return nil
			}
		}
	}
	return its
}
