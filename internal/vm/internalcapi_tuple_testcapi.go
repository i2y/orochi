//go:build testcapi

// Translates Modules/_testinternalcapi/tuple.c of CPython 3.15.3.
//
// orochi: _PyTuple_FromPair and _PyTuple_FromPairSteal are both PyTuple_Pack
// of two objects: there are no references to steal.

package vm

func testinternalcapi_tuple_from_pair(ts *ThreadState, self Value, args *TupleObject) Value {
	var first, second Value
	if !PyArg_ParseTuple(ts, args, "OO", &first, &second) {
		return NULL
	}
	return PyTuple_Pack(first, second)
}

func init() {
	testinternalcapi_module.add([]PyMethodDef{
		{MlName: "tuple_from_pair", MlMeth: methVarargs(testinternalcapi_tuple_from_pair), MlFlags: METH_VARARGS},
		{MlName: "tuple_from_pair_steal", MlMeth: methVarargs(testinternalcapi_tuple_from_pair), MlFlags: METH_VARARGS},
	}, nil)
}
