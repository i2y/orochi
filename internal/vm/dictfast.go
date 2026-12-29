// orochi: the lookups of exact str keys and of ints held in a value, which
// run no Python code. CPython's do_lookup is a static inline function that
// the compiler specializes for each comparison (unicodekeys_lookup_unicode,
// dictkeys_generic_lookup, ...); Go cannot inline the comparison function
// that do_lookup takes, nor the width of the indices in the loop, so these
// loops are written out for each kind of table and each index width.

package vm

// dictProbeSlow is what dictProbe returns when an entry whose hash is the
// key's holds a key that only a rich comparison can compare with it.
const dictProbeSlow = DKIX_ERROR

// dictProbe looks key up in dk. key is an int held in a value or an exact
// str and hash is its hash. The result is the index of
// the entry of key, DKIX_EMPTY when dk has none, or dictProbeSlow when the
// full lookup (do_lookup) must decide because some entry of the same hash
// holds a key that is neither identical to key nor a str or an int.
func dictProbe(dk *PyDictKeysObject, key Value, hash Py_hash_t) int {
	switch log2 := dk.dkLog2Size; {
	case log2 < 8:
		return dictProbeIndices[int8](dk, key, hash)
	case log2 < 16:
		return dictProbeIndices[int16](dk, key, hash)
	case log2 >= 32:
		return dictProbeIndices[int64](dk, key, hash)
	}
	return dictProbeIndices[int32](dk, key, hash)
}

func dictProbeIndices[T int8 | int16 | int32 | int64](dk *PyDictKeysObject, key Value, hash Py_hash_t) int {
	indices, ents := dk.dkIndices, dk.dkEntries
	mask := DK_MASK(dk)
	perturb := uint(hash)
	i := uint(hash) & mask
	if dk.dkKind != DICT_KEYS_GENERAL {
		// A table of exact str keys.
		if key.O == smallIntObject {
			return DKIX_EMPTY
		}
		ks := asStr(key)
		for {
			ix := int(*indexAt[T](indices, i))
			if ix >= 0 {
				ep := unicodeEntryAt(ents, ix)
				if ep.meKey == key.O {
					return ix
				}
				if es := ep.str(); es.hash == hash && unicode_eq(es, ks) {
					return ix
				}
			} else if ix == DKIX_EMPTY {
				return DKIX_EMPTY
			}
			perturb >>= PERTURB_SHIFT
			i = mask & (i*5 + perturb + 1)
		}
	}
	if key.O == smallIntObject {
		for {
			ix := int(*indexAt[T](indices, i))
			if ix >= 0 {
				ep := generalEntryAt(ents, ix)
				if ep.meKey == smallIntObject {
					if ep.meHash == key.N {
						return ix
					}
				} else if ep.tableKey().hashIs(hash) {
					return dictProbeSlow
				}
			} else if ix == DKIX_EMPTY {
				return DKIX_EMPTY
			}
			perturb >>= PERTURB_SHIFT
			i = mask & (i*5 + perturb + 1)
		}
	}
	ks := asStr(key)
	for {
		ix := int(*indexAt[T](indices, i))
		if ix >= 0 {
			ep := generalEntryAt(ents, ix)
			if ep.meKey == key.O {
				return ix
			}
			if ep.tableKey().hashIs(hash) {
				if ep.meKey.ObType != &PyUnicode_Type {
					return dictProbeSlow
				}
				if unicode_eq(ep.str(), ks) {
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

// dictGetQuiet returns the value of the key name in d, or NULL when d has none,
// and runs no Python code. sure is false when d has a key of the same hash that is
// no exact str: its __eq__, which can be the program's, would have to decide.
func dictGetQuiet(d *DictObject, name *StrObject) (value Value, sure bool) {
	ix := dictProbe(d.maKeys, name.value(), unicodeHash(name))
	if ix >= 0 {
		return d.maKeys.slot(ix).meValue, true
	}
	return NULL, ix != dictProbeSlow
}

// dictProbeObject is dictProbe for a table of mixed keys and any key: it finds
// what no Python code is needed for, as quietEqual does. dictProbeSlow says that
// do_lookup must decide.
func dictProbeObject(dk *PyDictKeysObject, key Value, hash Py_hash_t) int {
	switch log2 := dk.dkLog2Size; {
	case log2 < 8:
		return dictProbeObjectIndices[int8](dk, key, hash)
	case log2 < 16:
		return dictProbeObjectIndices[int16](dk, key, hash)
	case log2 >= 32:
		return dictProbeObjectIndices[int64](dk, key, hash)
	}
	return dictProbeObjectIndices[int32](dk, key, hash)
}

func dictProbeObjectIndices[T int8 | int16 | int32 | int64](dk *PyDictKeysObject, key Value, hash Py_hash_t) int {
	indices, ents := dk.dkIndices, dk.dkEntries
	small, float := smallIntObject, floatObject
	inValue := key.O == small || key.O == float // so that N is part of the key
	mask := DK_MASK(dk)
	perturb := uint(hash)
	i := uint(hash) & mask
	for {
		ix := int(*indexAt[T](indices, i))
		if ix >= 0 {
			// The key itself is found whatever its hash is now.
			k := generalEntryAt(ents, ix).tableKey()
			if k.O == key.O && (!inValue || k.N == key.N) {
				return ix
			}
			same := k.N == uint64(hash)
			if k.number(small, float) {
				same = tableNumberHash(k) == hash
			}
			if same {
				if k.O.ObType == &PyTuple_Type && key.O.ObType == &PyTuple_Type && identicalItems(asTuple(Value{O: k.O}).ObItem, asTuple(key).ObItem) {
					return ix
				}
				v := Value{O: k.O} // k.value()
				if k.O == small || k.O == float {
					v.N = k.N
				}
				if eq := quietEqual(v, key, quietKeyBudget); eq > 0 {
					return ix
				} else if eq < 0 {
					return dictProbeSlow
				}
			}
		} else if ix == DKIX_EMPTY {
			return DKIX_EMPTY
		}
		perturb >>= PERTURB_SHIFT
		i = mask & (i*5 + perturb + 1)
	}
}

// identicalItems reports whether a and b are the same few objects. Long ones
// are left to the comparison that can be interrupted.
func identicalItems(a, b []Value) bool {
	if len(a) != len(b) || len(a) > 8 {
		return false
	}
	for i := range a {
		if !Is(a[i], b[i]) {
			return false
		}
	}
	return true
}

// dictSetFast does mp[key] = value, as insertdict does, for an int held in
// a value or an exact str key, when no table needs to be made or resized and
// no key needs a rich comparison. It reports whether it did. CPython's
// insertdict is _Py_dict_lookup, then insert_combined_dict with its
// find_empty_slot, which probe the table three times through five calls.
func dictSetFast(mp *DictObject, key, value Value) bool {
	if mp.maOwner != nil {
		// orochi: the dict of a type changes through insertdict
		// (typeDictWrite).
		return false
	}
	dk := mp.maKeys
	var hash Py_hash_t
	if key.O == smallIntObject {
		if dk.dkKind != DICT_KEYS_GENERAL {
			// A table of str keys becomes a general one when an int
			// is inserted (insert_combined_dict).
			return false
		}
		hash = longHashSmall(int64(key.N))
	} else if key.O.ObType == &PyUnicode_Type {
		hash = unicodeHash(asStr(key))
	} else {
		return false
	}
	if dk.dkKind != DICT_KEYS_GENERAL {
		switch log2 := dk.dkLog2Size; {
		case log2 < 8:
			return dictSetStrIndices[int8](mp, dk, key, hash, value)
		case log2 < 16:
			return dictSetStrIndices[int16](mp, dk, key, hash, value)
		case log2 >= 32:
			return dictSetStrIndices[int64](mp, dk, key, hash, value)
		}
		return dictSetStrIndices[int32](mp, dk, key, hash, value)
	}
	switch log2 := dk.dkLog2Size; {
	case log2 < 8:
		return dictSetIndices[int8](mp, dk, key, hash, value)
	case log2 < 16:
		return dictSetIndices[int16](mp, dk, key, hash, value)
	case log2 >= 32:
		return dictSetIndices[int64](mp, dk, key, hash, value)
	}
	return dictSetIndices[int32](mp, dk, key, hash, value)
}

// dictSetIndices is dictSetFast for a general table.
func dictSetIndices[T int8 | int16 | int32 | int64](mp *DictObject, dk *PyDictKeysObject, key Value, hash Py_hash_t, value Value) bool {
	indices, ents := dk.dkIndices, dk.dkEntries
	mask := DK_MASK(dk)
	perturb := uint(hash)
	i := uint(hash) & mask
	slot := -1 // the first slot that is not in use, where a new key goes
	isInt := key.O == smallIntObject
	var ks *StrObject
	if !isInt {
		ks = asStr(key)
	}
	for {
		ix := int(*indexAt[T](indices, i))
		if ix >= 0 {
			ep := generalEntryAt(ents, ix)
			found := false
			if ep.meKey == key.O {
				found = !isInt || ep.meHash == key.N
			} else if isInt {
				// An entry of another type of the same hash needs a rich
				// comparison.
				if ep.meKey != smallIntObject && ep.tableKey().hashIs(hash) {
					return false
				}
			} else if ep.tableKey().hashIs(hash) {
				if ep.meKey.ObType != &PyUnicode_Type {
					return false
				}
				found = unicode_eq(ep.str(), ks)
			}
			if found {
				if !Is(ep.meValue, value) {
					if dictLazyStoreMustInvalidate(mp, value) {
						// insertdict writes it: the replacement of an
						// existing entry by a lazy import object can
						// invalidate the dict's inline caches.
						return false
					}
					ep.meValue = value
				}
				return true
			}
		} else {
			if slot < 0 {
				slot = int(i)
			}
			if ix == DKIX_EMPTY {
				break
			}
		}
		perturb >>= PERTURB_SHIFT
		i = mask & (i*5 + perturb + 1)
	}
	n := dk.dkNentries
	if dk.dkUsable == 0 || n >= dk.dkRoom {
		return false
	}
	*indexAt[T](indices, uint(slot)) = T(n)
	ep := generalEntryAt(ents, int(n))
	ep.setKey(newTableKey(key, hash))
	ep.meValue = value
	dk.dkUsable--
	dk.dkNentries++
	mp.maUsed++
	noteDictMutation(mp)
	return true
}

// dictSetStrIndices is dictSetFast for a table of str keys, which holds nothing
// else, and an exact str.
func dictSetStrIndices[T int8 | int16 | int32 | int64](mp *DictObject, dk *PyDictKeysObject, key Value, hash Py_hash_t, value Value) bool {
	indices, ents := dk.dkIndices, dk.dkEntries
	mask := DK_MASK(dk)
	perturb := uint(hash)
	i := uint(hash) & mask
	slot := -1 // the first slot that is not in use, where a new key goes
	for {
		ix := int(*indexAt[T](indices, i))
		if ix >= 0 {
			ep := unicodeEntryAt(ents, ix)
			if ep.meKey == key.O || ep.str().hash == hash && unicode_eq(ep.str(), asStr(key)) {
				if !Is(ep.meValue, value) {
					if dictLazyStoreMustInvalidate(mp, value) {
						return false // as in dictSetIndices
					}
					ep.meValue = value
				}
				return true
			}
		} else {
			if slot < 0 {
				slot = int(i)
			}
			if ix == DKIX_EMPTY {
				break
			}
		}
		perturb >>= PERTURB_SHIFT
		i = mask & (i*5 + perturb + 1)
	}
	n := dk.dkNentries
	if dk.dkUsable == 0 || n >= dk.dkRoom {
		return false
	}
	*indexAt[T](indices, uint(slot)) = T(n)
	ep := unicodeEntryAt(ents, int(n))
	ep.meKey, ep.meValue = key.O, value
	dk.dkUsable--
	dk.dkNentries++
	mp.maUsed++
	noteDictMutation(mp)
	return true
}

// dictFromPairs is _PyDict_FromItems for the pairs of a dict display, which
// follow each other in items.
func dictFromPairs(ts *ThreadState, items []Value) Value {
	n := len(items) / 2
	if n == 0 {
		return PyDict_New()
	}
	if d := dictFromStrs(items, items[1:], 2, n); d != nil {
		return d.value()
	}
	return _PyDict_FromItems(ts, items, 2, items[1:], 2, n)
}

// dictFromStrs returns a new dict of n items, the keys at keys[i*step] and
// the values at values[i*step], when all keys are exact strs and the table has
// less than 256 slots; else nil. Such keys, of a dict without a table yet,
// need no more than the probe of dictSetIndices.
func dictFromStrs(keys, values []Value, step, n int) *DictObject {
	if n == 0 {
		return nil
	}
	for i := 0; i < n; i++ {
		if keys[i*step].O.ObType != &PyUnicode_Type {
			return nil
		}
	}
	log2 := estimate_log2_keysize(n)
	if log2 >= 8 {
		return nil
	}
	var dk *PyDictKeysObject
	if n <= dictSmallRoom {
		dk = new_keys_room(n, true)
	} else {
		dk = new_keys_object(log2, true)
	}
	indices, ents := indicesOf[int8](dk), dk.dkEntries
	mask := uint(len(indices) - 1)
	used := 0
next:
	for item := 0; item < n; item++ {
		key, value := keys[item*step], values[item*step]
		ks := asStr(key)
		hash := unicodeHash(ks)
		perturb := uint(hash)
		i := uint(hash) & mask
		for indices[i] >= 0 {
			ep := unicodeEntryAt(ents, int(indices[i]))
			if es := ep.str(); es.hash == hash && (es == ks || unicode_eq(es, ks)) {
				ep.meValue = value
				continue next
			}
			perturb >>= PERTURB_SHIFT
			i = mask & (i*5 + perturb + 1)
		}
		indices[i] = int8(used)
		ep := unicodeEntryAt(ents, used) // there is room for n
		ep.meKey, ep.meValue = key.O, value
		used++
	}
	dk.dkUsable -= uint32(used)
	dk.dkNentries = uint32(used)
	return &DictObject{Object: Object{ObType: &PyDict_Type}, maKeys: dk, maUsed: used}
}

// dictFillFromStrs puts the pairs of items, each key followed by its value, into
// mp, a dict that has no table yet, and reports whether it did: when dictFromStrs
// makes a table of them and all keys are different. The table is then the one to
// which mp grows when the pairs are set one after the other, in as many steps as
// its size has doubled.
// More than dictFillMost pairs are too many for dictFromStrs.
func dictFillFromStrs(mp *DictObject, items []Value) bool {
	n := len(items) / 2
	if n == 0 || mp.maKeys != Py_EMPTY_KEYS || mp.maOwner != nil {
		return false
	}
	d := dictFromStrs(items, items[1:], 2, n)
	if d == nil || d.maUsed != n {
		return false
	}
	mp.maKeys, mp.maUsed = d.maKeys, n
	noteDictMutation(mp)
	return true
}

// dictFillMost is how many items a table of 128 slots has room for.
const dictFillMost = 128 * 2 / 3

// setAddFast adds key to so, as set_add_entry_takeref does, for an int held
// in a value or an exact str, when the table needs no resize and no key needs
// a rich comparison. It reports whether it did. orochi: set_add_entry_takeref
// has a restart for a table that a comparison changed, which keeps its state
// in a dozen variables and gotos.
func setAddFast(so *PySetObject, key Value) bool {
	var hash Py_hash_t
	isInt := key.O == smallIntObject
	if isInt {
		hash = longHashSmall(int64(key.N))
	} else if key.O.ObType == &PyUnicode_Type {
		hash = unicodeHash(asStr(key))
	} else {
		return false
	}
	table := so.table
	mask := uint64(so.mask)
	perturb := uint64(hash)
	i := perturb & mask
	var freeslot *setentry
	for {
		j, probes := i, 0
		if i+LINEAR_PROBES <= mask {
			probes = LINEAR_PROBES
		}
		for {
			entry := &table[j]
			if entry.key.IsNULL() {
				if freeslot != nil {
					so.used++
					freeslot.key = newTableKey(key, hash)
					return true
				}
				if uint64(so.fill+1)*5 >= mask*3 {
					return false
				}
				so.fill++
				so.used++
				entry.key = newTableKey(key, hash)
				return true
			}
			if entry.key.O == key.O && (!isInt || entry.key.N == key.N) {
				return true
			}
			if isInt && entry.key.O == smallIntObject {
				// Another int.
			} else if entry.key.hashIs(hash) {
				if isInt {
					return false
				} else if entry.key.O.ObType != &PyUnicode_Type {
					return false
				} else if unicode_eq(entry.key.str(), asStr(key)) {
					return true
				}
			} else if entry.key.O == &_dummy_struct {
				freeslot = entry
			}
			if probes == 0 {
				break
			}
			probes--
			j++
		}
		perturb >>= PERTURB_SHIFT
		i = (i*5 + 1 + perturb) & mask
	}
}

// dictNextItem returns the first item of mp at or after the position pos and
// the position after it, or -1 when there is none: PyDict_Next for the loops of
// the C modules, whose compiler puts it in place. The table is read again at
// each call, as mp may have changed since.
func dictNextItem(mp *DictObject, pos int) (key, value Value, next int) {
	keys := mp.maKeys
	n := int(keys.dkNentries)
	if DK_IS_UNICODE(keys) {
		for entries := DK_UNICODE_ENTRIES(keys); pos < n; pos++ {
			if entry := &entries[pos]; !entry.meValue.IsNULL() {
				return entry.key(), entry.meValue, pos + 1
			}
		}
		return NULL, NULL, -1
	}
	for entries := DK_ENTRIES(keys); pos < n; pos++ {
		if entry := &entries[pos]; !entry.meValue.IsNULL() {
			return entry.key(), entry.meValue, pos + 1
		}
	}
	return NULL, NULL, -1
}
