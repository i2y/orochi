//go:build testcapi

// Translates Modules/_testlimitedcapi/abstract.c of CPython 3.15.3.
//
// orochi: a name that is a C string becomes a Go string with testcapi_name.
// A Go string cannot be NULL: the functions with such a name that raise
// SystemError for NULL are called with a string, and null_error raises it here.
// PyObject_HasAttr, PyObject_HasAttrString, PyMapping_HasKey and
// PyMapping_HasKeyString, which report errors as unraisable, have no caller
// in orochi: they are here.

package vm

func init() {
	testlimitedcapi_module.add(testlimitedcapi_abstract_methods, nil)
}

// testlimitedcapi_PyObject_HasAttr is PyObject_HasAttr of Objects/object.c.
func testlimitedcapi_PyObject_HasAttr(ts *ThreadState, obj, name Value) int64 {
	rc := PyObject_HasAttrWithError(ts, obj, name)
	if rc < 0 {
		PyErr_FormatUnraisable(ts,
			"Exception ignored in PyObject_HasAttr(); consider using "+
				"PyObject_HasAttrWithError(), "+
				"PyObject_GetOptionalAttr() or PyObject_GetAttr()")
		return 0
	}
	return int64(rc)
}

// testlimitedcapi_PyObject_HasAttrString is PyObject_HasAttrString of
// Objects/object.c.
func testlimitedcapi_PyObject_HasAttrString(ts *ThreadState, obj Value, name cstring) int64 {
	rc := -1
	if s, ok := testcapi_name(ts, name); ok {
		var res Value
		// PyObject_HasAttrStringWithError
		rc = PyObject_GetOptionalAttrString(ts, obj, s, &res)
	}
	if rc < 0 {
		PyErr_FormatUnraisable(ts,
			"Exception ignored in PyObject_HasAttrString(); consider using "+
				"PyObject_HasAttrStringWithError(), "+
				"PyObject_GetOptionalAttrString() or PyObject_GetAttrString()")
		return 0
	}
	return int64(rc)
}

// testlimitedcapi_PyMapping_HasKeyString is PyMapping_HasKeyString of
// Objects/abstract.c.
func testlimitedcapi_PyMapping_HasKeyString(ts *ThreadState, obj Value, key cstring) int64 {
	var value Value
	rc := -1
	if obj.IsNULL() {
		// For backward compatibility.
		// PyMapping_GetOptionalItemString() crashes if obj is NULL.
		null_error(ts)
	} else if key.isNULL() {
		// PyMapping_GetOptionalItemString
		null_error(ts)
	} else if s, ok := testcapi_name(ts, key); ok {
		rc = PyMapping_GetOptionalItemString(ts, obj, s, &value)
	}
	if rc < 0 {
		PyErr_FormatUnraisable(ts,
			"Exception ignored in PyMapping_HasKeyString(); consider using "+
				"PyMapping_HasKeyStringWithError(), "+
				"PyMapping_GetOptionalItemString() or PyMapping_GetItemString()")
		return 0
	}
	return int64(rc)
}

// testlimitedcapi_PyMapping_HasKey is PyMapping_HasKey of
// Objects/abstract.c.
func testlimitedcapi_PyMapping_HasKey(ts *ThreadState, obj, key Value) int64 {
	var value Value
	var rc int
	if obj.IsNULL() || key.IsNULL() {
		// For backward compatibility.
		// PyMapping_GetOptionalItem() crashes if any of them is NULL.
		null_error(ts)
		rc = -1
	} else {
		rc = PyMapping_GetOptionalItem(ts, obj, key, &value)
	}
	if rc < 0 {
		PyErr_FormatUnraisable(ts,
			"Exception ignored in PyMapping_HasKey(); consider using "+
				"PyMapping_HasKeyWithError(), "+
				"PyMapping_GetOptionalItem() or PyObject_GetItem()")
		return 0
	}
	return int64(rc)
}

func testlimitedcapi_object_repr(ts *ThreadState, self Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyObject_Repr(ts, arg)
}

func testlimitedcapi_object_ascii(ts *ThreadState, self Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyObject_ASCII(ts, arg)
}

func testlimitedcapi_object_str(ts *ThreadState, self Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyObject_Str(ts, arg)
}

func testlimitedcapi_object_bytes(ts *ThreadState, self Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyObject_Bytes(ts, arg)
}

func testlimitedcapi_object_getattr(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, attr_name Value
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &attr_name) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&attr_name)
	return PyObject_GetAttr(ts, obj, attr_name)
}

func testlimitedcapi_object_getattrstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var attr_name cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &obj, &attr_name, &size) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	name, ok := testcapi_name(ts, attr_name)
	if !ok {
		return NULL
	}
	return PyObject_GetAttrString(ts, obj, name)
}

func testlimitedcapi_object_hasattr(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, attr_name Value
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &attr_name) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&attr_name)
	return PyLong_FromLong(testlimitedcapi_PyObject_HasAttr(ts, obj, attr_name))
}

func testlimitedcapi_object_hasattrstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var attr_name cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &obj, &attr_name, &size) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(testlimitedcapi_PyObject_HasAttrString(ts, obj, attr_name))
}

func testlimitedcapi_object_setattr(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, attr_name, value Value
	if !PyArg_ParseTuple(ts, args, "OOO", &obj, &attr_name, &value) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&attr_name)
	testcapi_NULLABLE(&value)
	return testcapi_RETURN_INT(ts, PyObject_SetAttr(ts, obj, attr_name, value))
}

func testlimitedcapi_object_setattrstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, value Value
	var attr_name cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#O", &obj, &attr_name, &size, &value) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&value)
	name, ok := testcapi_name(ts, attr_name)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PyObject_SetAttrString(ts, obj, name, value))
}

func testlimitedcapi_object_delattr(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, attr_name Value
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &attr_name) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&attr_name)
	return testcapi_RETURN_INT(ts, PyObject_DelAttr(ts, obj, attr_name))
}

func testlimitedcapi_object_delattrstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var attr_name cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &obj, &attr_name, &size) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	name, ok := testcapi_name(ts, attr_name)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PyObject_SetAttrString(ts, obj, name, NULL))
}

func testlimitedcapi_number_check(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyBool_FromLong(PyNumber_Check(obj))
}

func testlimitedcapi_mapping_check(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyMapping_Check(obj))))
}

func testlimitedcapi_mapping_size(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PyMapping_Size(ts, obj))
}

func testlimitedcapi_mapping_length(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PyMapping_Length(ts, obj))
}

func testlimitedcapi_object_getitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &mapping, &key) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	return PyObject_GetItem(ts, mapping, key)
}

func testlimitedcapi_mapping_getitemstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping Value
	var key cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &mapping, &key, &size) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	if key.isNULL() {
		return null_error(ts) // PyMapping_GetItemString
	}
	name, ok := testcapi_name(ts, key)
	if !ok {
		return NULL
	}
	return PyMapping_GetItemString(ts, mapping, name)
}

func testlimitedcapi_mapping_haskey(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &mapping, &key) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	return PyLong_FromLong(testlimitedcapi_PyMapping_HasKey(ts, mapping, key))
}

func testlimitedcapi_mapping_haskeystring(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping Value
	var key cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &mapping, &key, &size) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	return PyLong_FromLong(testlimitedcapi_PyMapping_HasKeyString(ts, mapping, key))
}

func testlimitedcapi_mapping_haskeywitherror(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &mapping, &key) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	return testcapi_RETURN_INT(ts, PyMapping_HasKeyWithError(ts, mapping, key))
}

func testlimitedcapi_mapping_haskeystringwitherror(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping Value
	var key cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &mapping, &key, &size) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	if key.isNULL() {
		return null_error(ts) // PyMapping_HasKeyStringWithError
	}
	name, ok := testcapi_name(ts, key)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PyMapping_HasKeyStringWithError(ts, mapping, name))
}

func testlimitedcapi_object_setitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key, value Value
	if !PyArg_ParseTuple(ts, args, "OOO", &mapping, &key, &value) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	testcapi_NULLABLE(&value)
	return testcapi_RETURN_INT(ts, PyObject_SetItem(ts, mapping, key, value))
}

func testlimitedcapi_mapping_setitemstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, value Value
	var key cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#O", &mapping, &key, &size, &value) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&value)
	if key.isNULL() {
		return null_error(ts) // PyMapping_SetItemString
	}
	name, ok := testcapi_name(ts, key)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PyMapping_SetItemString(ts, mapping, name, value))
}

func testlimitedcapi_object_delitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &mapping, &key) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	return testcapi_RETURN_INT(ts, PyObject_DelItem(ts, mapping, key))
}

func testlimitedcapi_mapping_delitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &mapping, &key) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	return testcapi_RETURN_INT(ts, PyObject_DelItem(ts, mapping, key))
}

func testlimitedcapi_mapping_delitemstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping Value
	var key cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &mapping, &key, &size) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	if key.isNULL() {
		return null_error(ts) // PyObject_DelItemString
	}
	name, ok := testcapi_name(ts, key)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PyObject_DelItemString(ts, mapping, name))
}

func testlimitedcapi_mapping_keys(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyMapping_Keys(ts, obj)
}

func testlimitedcapi_mapping_values(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyMapping_Values(ts, obj)
}

func testlimitedcapi_mapping_items(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyMapping_Items(ts, obj)
}

func testlimitedcapi_sequence_check(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PySequence_Check(obj))))
}

func testlimitedcapi_sequence_size(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PySequence_Size(ts, obj))
}

func testlimitedcapi_sequence_length(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PySequence_Length(ts, obj))
}

func testlimitedcapi_sequence_concat(ts *ThreadState, self Value, args *TupleObject) Value {
	var seq1, seq2 Value
	if !PyArg_ParseTuple(ts, args, "OO", &seq1, &seq2) {
		return NULL
	}
	testcapi_NULLABLE(&seq1)
	testcapi_NULLABLE(&seq2)

	return PySequence_Concat(ts, seq1, seq2)
}

func testlimitedcapi_sequence_repeat(ts *ThreadState, self Value, args *TupleObject) Value {
	var seq Value
	var count int
	if !PyArg_ParseTuple(ts, args, "On", &seq, &count) {
		return NULL
	}
	testcapi_NULLABLE(&seq)

	return PySequence_Repeat(ts, seq, count)
}

func testlimitedcapi_sequence_inplaceconcat(ts *ThreadState, self Value, args *TupleObject) Value {
	var seq1, seq2 Value
	if !PyArg_ParseTuple(ts, args, "OO", &seq1, &seq2) {
		return NULL
	}
	testcapi_NULLABLE(&seq1)
	testcapi_NULLABLE(&seq2)

	return PySequence_InPlaceConcat(ts, seq1, seq2)
}

func testlimitedcapi_sequence_inplacerepeat(ts *ThreadState, self Value, args *TupleObject) Value {
	var seq Value
	var count int
	if !PyArg_ParseTuple(ts, args, "On", &seq, &count) {
		return NULL
	}
	testcapi_NULLABLE(&seq)

	return PySequence_InPlaceRepeat(ts, seq, count)
}

func testlimitedcapi_sequence_getitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var seq Value
	var i int
	if !PyArg_ParseTuple(ts, args, "On", &seq, &i) {
		return NULL
	}
	testcapi_NULLABLE(&seq)

	return PySequence_GetItem(ts, seq, i)
}

func testlimitedcapi_sequence_setitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var i int
	var seq, val Value
	if !PyArg_ParseTuple(ts, args, "OnO", &seq, &i, &val) {
		return NULL
	}
	testcapi_NULLABLE(&seq)
	testcapi_NULLABLE(&val)

	return testcapi_RETURN_INT(ts, PySequence_SetItem(ts, seq, i, val))
}

func testlimitedcapi_sequence_delitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var i int
	var seq Value
	if !PyArg_ParseTuple(ts, args, "On", &seq, &i) {
		return NULL
	}
	testcapi_NULLABLE(&seq)

	return testcapi_RETURN_INT(ts, PySequence_DelItem(ts, seq, i))
}

func testlimitedcapi_sequence_setslice(ts *ThreadState, self Value, args *TupleObject) Value {
	var sequence, obj Value
	var i1, i2 int
	if !PyArg_ParseTuple(ts, args, "OnnO", &sequence, &i1, &i2, &obj) {
		return NULL
	}
	testcapi_NULLABLE(&sequence)
	testcapi_NULLABLE(&obj)

	return testcapi_RETURN_INT(ts, PySequence_SetSlice(ts, sequence, i1, i2, obj))
}

func testlimitedcapi_sequence_delslice(ts *ThreadState, self Value, args *TupleObject) Value {
	var sequence Value
	var i1, i2 int
	if !PyArg_ParseTuple(ts, args, "Onn", &sequence, &i1, &i2) {
		return NULL
	}
	testcapi_NULLABLE(&sequence)

	return testcapi_RETURN_INT(ts, PySequence_DelSlice(ts, sequence, i1, i2))
}

func testlimitedcapi_sequence_count(ts *ThreadState, self Value, args *TupleObject) Value {
	var seq, value Value
	if !PyArg_ParseTuple(ts, args, "OO", &seq, &value) {
		return NULL
	}
	testcapi_NULLABLE(&seq)
	testcapi_NULLABLE(&value)

	return testcapi_RETURN_SIZE(ts, PySequence_Count(ts, seq, value))
}

func testlimitedcapi_sequence_contains(ts *ThreadState, self Value, args *TupleObject) Value {
	var seq, value Value
	if !PyArg_ParseTuple(ts, args, "OO", &seq, &value) {
		return NULL
	}
	testcapi_NULLABLE(&seq)
	testcapi_NULLABLE(&value)

	return testcapi_RETURN_INT(ts, PySequence_Contains(ts, seq, value))
}

func testlimitedcapi_sequence_index(ts *ThreadState, self Value, args *TupleObject) Value {
	var seq, value Value
	if !PyArg_ParseTuple(ts, args, "OO", &seq, &value) {
		return NULL
	}
	testcapi_NULLABLE(&seq)
	testcapi_NULLABLE(&value)

	return testcapi_RETURN_SIZE(ts, PySequence_Index(ts, seq, value))
}

func testlimitedcapi_sequence_list(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PySequence_List(ts, obj)
}

func testlimitedcapi_sequence_tuple(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PySequence_Tuple(ts, obj)
}

func testlimitedcapi_sequence_fast(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var err_msg string
	if !PyArg_ParseTuple(ts, args, "Os", &obj, &err_msg) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PySequence_Fast(ts, obj, err_msg)
}

var testlimitedcapi_abstract_methods = []PyMethodDef{
	{MlName: "object_repr", MlMeth: methO(testlimitedcapi_object_repr), MlFlags: METH_O},
	{MlName: "object_ascii", MlMeth: methO(testlimitedcapi_object_ascii), MlFlags: METH_O},
	{MlName: "object_str", MlMeth: methO(testlimitedcapi_object_str), MlFlags: METH_O},
	{MlName: "object_bytes", MlMeth: methO(testlimitedcapi_object_bytes), MlFlags: METH_O},
	{MlName: "object_getattr", MlMeth: methVarargs(testlimitedcapi_object_getattr), MlFlags: METH_VARARGS},
	{MlName: "object_getattrstring", MlMeth: methVarargs(testlimitedcapi_object_getattrstring), MlFlags: METH_VARARGS},
	{MlName: "object_hasattr", MlMeth: methVarargs(testlimitedcapi_object_hasattr), MlFlags: METH_VARARGS},
	{MlName: "object_hasattrstring", MlMeth: methVarargs(testlimitedcapi_object_hasattrstring), MlFlags: METH_VARARGS},
	{MlName: "object_setattr", MlMeth: methVarargs(testlimitedcapi_object_setattr), MlFlags: METH_VARARGS},
	{MlName: "object_setattrstring", MlMeth: methVarargs(testlimitedcapi_object_setattrstring), MlFlags: METH_VARARGS},
	{MlName: "object_delattr", MlMeth: methVarargs(testlimitedcapi_object_delattr), MlFlags: METH_VARARGS},
	{MlName: "object_delattrstring", MlMeth: methVarargs(testlimitedcapi_object_delattrstring), MlFlags: METH_VARARGS},
	{MlName: "number_check", MlMeth: methO(testlimitedcapi_number_check), MlFlags: METH_O},
	{MlName: "mapping_check", MlMeth: methO(testlimitedcapi_mapping_check), MlFlags: METH_O},
	{MlName: "mapping_size", MlMeth: methO(testlimitedcapi_mapping_size), MlFlags: METH_O},
	{MlName: "mapping_length", MlMeth: methO(testlimitedcapi_mapping_length), MlFlags: METH_O},
	{MlName: "object_getitem", MlMeth: methVarargs(testlimitedcapi_object_getitem), MlFlags: METH_VARARGS},
	{MlName: "mapping_getitemstring", MlMeth: methVarargs(testlimitedcapi_mapping_getitemstring), MlFlags: METH_VARARGS},
	{MlName: "mapping_haskey", MlMeth: methVarargs(testlimitedcapi_mapping_haskey), MlFlags: METH_VARARGS},
	{MlName: "mapping_haskeystring", MlMeth: methVarargs(testlimitedcapi_mapping_haskeystring), MlFlags: METH_VARARGS},
	{MlName: "mapping_haskeywitherror", MlMeth: methVarargs(testlimitedcapi_mapping_haskeywitherror), MlFlags: METH_VARARGS},
	{MlName: "mapping_haskeystringwitherror", MlMeth: methVarargs(testlimitedcapi_mapping_haskeystringwitherror), MlFlags: METH_VARARGS},
	{MlName: "object_setitem", MlMeth: methVarargs(testlimitedcapi_object_setitem), MlFlags: METH_VARARGS},
	{MlName: "mapping_setitemstring", MlMeth: methVarargs(testlimitedcapi_mapping_setitemstring), MlFlags: METH_VARARGS},
	{MlName: "object_delitem", MlMeth: methVarargs(testlimitedcapi_object_delitem), MlFlags: METH_VARARGS},
	{MlName: "mapping_delitem", MlMeth: methVarargs(testlimitedcapi_mapping_delitem), MlFlags: METH_VARARGS},
	{MlName: "mapping_delitemstring", MlMeth: methVarargs(testlimitedcapi_mapping_delitemstring), MlFlags: METH_VARARGS},
	{MlName: "mapping_keys", MlMeth: methO(testlimitedcapi_mapping_keys), MlFlags: METH_O},
	{MlName: "mapping_values", MlMeth: methO(testlimitedcapi_mapping_values), MlFlags: METH_O},
	{MlName: "mapping_items", MlMeth: methO(testlimitedcapi_mapping_items), MlFlags: METH_O},
	{MlName: "sequence_check", MlMeth: methO(testlimitedcapi_sequence_check), MlFlags: METH_O},
	{MlName: "sequence_size", MlMeth: methO(testlimitedcapi_sequence_size), MlFlags: METH_O},
	{MlName: "sequence_length", MlMeth: methO(testlimitedcapi_sequence_length), MlFlags: METH_O},
	{MlName: "sequence_concat", MlMeth: methVarargs(testlimitedcapi_sequence_concat), MlFlags: METH_VARARGS},
	{MlName: "sequence_repeat", MlMeth: methVarargs(testlimitedcapi_sequence_repeat), MlFlags: METH_VARARGS},
	{MlName: "sequence_inplaceconcat", MlMeth: methVarargs(testlimitedcapi_sequence_inplaceconcat), MlFlags: METH_VARARGS},
	{MlName: "sequence_inplacerepeat", MlMeth: methVarargs(testlimitedcapi_sequence_inplacerepeat), MlFlags: METH_VARARGS},
	{MlName: "sequence_getitem", MlMeth: methVarargs(testlimitedcapi_sequence_getitem), MlFlags: METH_VARARGS},
	{MlName: "sequence_setitem", MlMeth: methVarargs(testlimitedcapi_sequence_setitem), MlFlags: METH_VARARGS},
	{MlName: "sequence_delitem", MlMeth: methVarargs(testlimitedcapi_sequence_delitem), MlFlags: METH_VARARGS},
	{MlName: "sequence_setslice", MlMeth: methVarargs(testlimitedcapi_sequence_setslice), MlFlags: METH_VARARGS},
	{MlName: "sequence_delslice", MlMeth: methVarargs(testlimitedcapi_sequence_delslice), MlFlags: METH_VARARGS},
	{MlName: "sequence_count", MlMeth: methVarargs(testlimitedcapi_sequence_count), MlFlags: METH_VARARGS},
	{MlName: "sequence_contains", MlMeth: methVarargs(testlimitedcapi_sequence_contains), MlFlags: METH_VARARGS},
	{MlName: "sequence_index", MlMeth: methVarargs(testlimitedcapi_sequence_index), MlFlags: METH_VARARGS},
	{MlName: "sequence_list", MlMeth: methO(testlimitedcapi_sequence_list), MlFlags: METH_O},
	{MlName: "sequence_tuple", MlMeth: methO(testlimitedcapi_sequence_tuple), MlFlags: METH_O},
	{MlName: "sequence_fast", MlMeth: methVarargs(testlimitedcapi_sequence_fast), MlFlags: METH_VARARGS},
}
