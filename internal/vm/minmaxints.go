package vm

// minMaxIntsMax is the size of the largest container that minMaxInts goes through: it
// does not look at the eval breaker.
const minMaxIntsMax = 1 << 16

// minMaxInts returns the least item, or with greatest the largest, of a list, a tuple, a
// set or a frozenset that holds only ints of a machine word, or NULL: the iterator and
// the comparisons of min_max take most of its time for them. Which one of equal items
// is returned makes no difference, for they are the same object.
func minMaxInts(container Value, greatest bool) Value {
	var best int64
	switch Py_TYPE(container) {
	case &PyList_Type, &PyTuple_Type:
		var items []Value
		if Py_TYPE(container) == &PyList_Type {
			items = asList(container).ObItem
		} else {
			items = asTuple(container).ObItem
		}
		if len(items) == 0 || len(items) > minMaxIntsMax || !items[0].isSmallInt() {
			return NULL
		}
		best = items[0].smallInt()
		for _, item := range items[1:] {
			if !item.isSmallInt() {
				return NULL
			}
			if x := item.smallInt(); x != best && x > best == greatest {
				best = x
			}
		}
	case &PySet_Type, &PyFrozenSet_Type:
		so := asSet(container)
		if so.used == 0 || len(so.table) > minMaxIntsMax {
			return NULL
		}
		found := false
		for entry, pos := setNextEntry(so, 0); entry != nil; entry, pos = setNextEntry(so, pos) {
			item := entry.key.value()
			if !item.isSmallInt() {
				return NULL
			}
			if x := item.smallInt(); !found || x != best && x > best == greatest {
				best, found = x, true
			}
		}
	default:
		return NULL
	}
	return MakeInt(best)
}
