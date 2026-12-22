package vm

// PyList_FromSlice returns a new list whose items are items, which the caller
// does not use afterwards (listFromSlice).
func PyList_FromSlice(items []Value) Value { return listFromSlice(items).value() }

// PyTuple_FromSlice returns a new tuple whose items are items, which the
// caller does not use afterwards (_PyTuple_FromArraySteal).
func PyTuple_FromSlice(items []Value) Value { return _PyTuple_FromArraySteal(items) }
