//go:build testcapi

// Translates Modules/_testinternalcapi/set.c of CPython 3.15.3.

package vm

func testinternalcapi_set_update(ts *ThreadState, self Value, args *TupleObject) Value {
	var set, iterable Value
	if !PyArg_ParseTuple(ts, args, "OO", &set, &iterable) {
		return NULL
	}
	if Is(set, Py_None) { // NULLABLE(set)
		set = NULL
	}
	if Is(iterable, Py_None) { // NULLABLE(iterable)
		iterable = NULL
	}
	rc := _PySet_Update(ts, set, iterable)
	if rc == -1 {
		return NULL
	}
	return PyLong_FromLong(int64(rc))
}

// testinternalcapi_set_next_entry is set_next_entry. orochi:
// _PySet_NextEntryRef has no thread state to raise SystemError in for a
// set of another type; the function raises it.
func testinternalcapi_set_next_entry(ts *ThreadState, self Value, args *TupleObject) Value {
	var pos int
	var hash Py_hash_t
	var set, item Value
	if !PyArg_ParseTuple(ts, args, "On", &set, &pos) {
		return NULL
	}
	if !PyAnySet_Check(set) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if _PySet_NextEntryRef(set, &pos, &item, &hash) {
		return PyTuple_Pack(PyLong_FromLong(1), PyLong_FromSsize_t(pos), PyLong_FromSsize_t(int(hash)), item)
	}
	return Py_None
}

func init() {
	testinternalcapi_module.add([]PyMethodDef{
		{MlName: "set_update", MlMeth: methVarargs(testinternalcapi_set_update), MlFlags: METH_VARARGS},
		{MlName: "set_next_entry", MlMeth: methVarargs(testinternalcapi_set_next_entry), MlFlags: METH_VARARGS},
	}, nil)
}
