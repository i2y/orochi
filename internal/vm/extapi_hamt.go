// The immutable mapping of contexts (hamt.go) for the Go packages outside
// internal/vm that need one: internal/rpds.

package vm

// PyHamt_New returns the empty mapping.
func PyHamt_New(ts *ThreadState) *PyHamtObject { return _PyHamt_New(ts) }

// PyHamt_Assoc returns h with val for key, or nil with an exception set. The
// key of an entry that is there stays, equal to key.
func PyHamt_Assoc(ts *ThreadState, h *PyHamtObject, key, val Value) *PyHamtObject {
	return _PyHamt_Assoc(ts, h, key, val)
}

// PyHamt_Without returns h without key, which is h itself when it has no such
// key, or nil with an exception set.
func PyHamt_Without(ts *ThreadState, h *PyHamtObject, key Value) *PyHamtObject {
	return _PyHamt_Without(ts, h, key)
}

// PyHamt_Find returns the value for key, or NULL when h has no such key. ok is
// false with an exception set.
func PyHamt_Find(ts *ThreadState, h *PyHamtObject, key Value) (val Value, ok bool) {
	if h.hCount == 0 { // _PyHamt_Find does not hash the key
		return NULL, PyObject_Hash(ts, key) != -1
	}
	switch _PyHamt_Find(ts, h, key, &val) {
	case 1:
		return val, true
	case 0:
		return NULL, true
	}
	return NULL, false
}

// PyHamt_Len returns the number of entries.
func PyHamt_Len(h *PyHamtObject) int { return h.hCount }

// PyHamtIter goes through the values of a mapping. The zero value has none.
type PyHamtIter struct {
	state PyHamtIteratorState
	begun bool
}

// Init starts at the first entry of h.
func (it *PyHamtIter) Init(h *PyHamtObject) {
	hamt_iterator_init(&it.state, h.hRoot)
	it.begun = true
}

// Next returns the value of the next entry, or NULL at the end.
func (it *PyHamtIter) Next() Value {
	var key, val Value
	if !it.begun || hamt_iterator_next(&it.state, &key, &val) == I_END {
		*it = PyHamtIter{} // which keeps nothing of the mapping
		return NULL
	}
	return val
}
