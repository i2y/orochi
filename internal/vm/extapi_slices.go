package vm

// PyList_FromSlice returns a new list whose items are items, which the caller
// does not use afterwards (listFromSlice).
func PyList_FromSlice(items []Value) Value { return listFromSlice(items).value() }

// PyTuple_FromSlice returns a new tuple whose items are items, which the
// caller does not use afterwards (_PyTuple_FromArraySteal).
func PyTuple_FromSlice(items []Value) Value { return _PyTuple_FromArraySteal(items) }

// DictItem is an entry of a dict.
type DictItem struct{ Key, Value Value }

// PyDict_AppendItems appends the entries of op, a dict, to items, in one pass
// and without the calls of PyDict_Next.
func PyDict_AppendItems(op Value, items []DictItem) []DictItem {
	keys := asDict(op).maKeys
	if DK_IS_UNICODE(keys) {
		for i := range DK_UNICODE_ENTRIES(keys)[:keys.dkNentries] {
			if e := &DK_UNICODE_ENTRIES(keys)[i]; !e.meValue.IsNULL() {
				items = append(items, DictItem{e.meKey.value(), e.meValue})
			}
		}
		return items
	}
	for i := range DK_ENTRIES(keys)[:keys.dkNentries] {
		if e := &DK_ENTRIES(keys)[i]; !e.meValue.IsNULL() {
			items = append(items, DictItem{e.meKey.value(), e.meValue})
		}
	}
	return items
}

// PyDict_NewPresized returns a new dict with room for n items; unicode says
// that the keys will be strs (dict_new_presized).
func PyDict_NewPresized(n int, unicode bool) Value { return dict_new_presized(n, unicode) }
