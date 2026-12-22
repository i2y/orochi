//go:build testcapi

// Translates Modules/xxsubtype.c of CPython 3.15.3: spamlist and spamdict, a
// subtype of list and one of dict, for test.test_descr.
//
// orochi: how this differs from CPython:
//   - In CPython the module is built in; here it is a library, as the other
//     test modules.
//   - The two types are static types of the runtime (registerStaticType), so
//     they are ready before the module is executed, and have
//     _Py_TPFLAGS_STATIC_BUILTIN.
//   - A static method of orochi gets its type as self where C passes NULL
//     (PyCFunction_GET_SELF); no other METH_VARARGS function is static, so
//     staticmeth has a function of its own, spamlist_staticmeth.
//   - classmeth(*(), **{}) gets no keyword dict, where C passes the empty one.

package vm

const xxsubtype__doc__ = "xxsubtype is an example module showing how to subtype builtin types from C.\n" +
	"test_descr.py in the standard test suite requires it in order to complete.\n" +
	"If you don't care about the examples, and don't intend to run the Python\n" +
	"test suite, you can recompile Python without Modules/xxsubtype.c."

/* spamlist -- a list subtype */

type spamlistobject struct {
	list  ListObject
	state int32
}

func _spamlistobject_CAST(op Value) *spamlistobject { return cast[spamlistobject](op.O) }

func spamlist_getstate(ts *ThreadState, op Value, args *TupleObject) Value {
	if !PyArg_ParseTuple(ts, args, ":getstate") {
		return NULL
	}
	self := _spamlistobject_CAST(op)
	return PyLong_FromLong(int64(self.state))
}

func spamlist_setstate(ts *ThreadState, op Value, args *TupleObject) Value {
	var state int
	if !PyArg_ParseTuple(ts, args, "i:setstate", &state) {
		return NULL
	}
	self := _spamlistobject_CAST(op)
	self.state = int32(state)
	return Py_None
}

func spamlist_specialmeth(ts *ThreadState, self Value, args *TupleObject, kw *DictObject) Value {
	if self.IsNULL() {
		self = Py_None
	}
	kwv := Py_None
	if kw != nil {
		kwv = kw.value()
	}
	return PyTuple_Pack(self, args.value(), kwv)
}

// spamlist_staticmeth is spamlist_specialmeth as a static method, whose self
// is NULL.
func spamlist_staticmeth(ts *ThreadState, self Value, args *TupleObject, kw *DictObject) Value {
	return spamlist_specialmeth(ts, NULL, args, kw)
}

var spamlist_methods = []PyMethodDef{
	{MlName: "getstate", MlMeth: methVarargs(spamlist_getstate), MlFlags: METH_VARARGS,
		MlDoc: "getstate() -> state"},
	{MlName: "setstate", MlMeth: methVarargs(spamlist_setstate), MlFlags: METH_VARARGS,
		MlDoc: "setstate(state)"},
	/* These entries differ only in the flags; they are used by the tests
	   in test.test_descr. */
	{MlName: "classmeth", MlMeth: methVarargsKw(spamlist_specialmeth),
		MlFlags: METH_VARARGS | METH_KEYWORDS | METH_CLASS,
		MlDoc:   "classmeth(*args, **kw)"},
	{MlName: "staticmeth", MlMeth: methVarargsKw(spamlist_staticmeth),
		MlFlags: METH_VARARGS | METH_KEYWORDS | METH_STATIC,
		MlDoc:   "staticmeth(*args, **kw)"},
}

func spamlist_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	if PyList_Type.TpInit(ts, op, args, kwds) < 0 {
		return -1
	}
	self := _spamlistobject_CAST(op)
	self.state = 0
	return 0
}

func spamlist_state_get(ts *ThreadState, op Value, closure any) Value {
	self := _spamlistobject_CAST(op)
	return PyLong_FromLong(int64(self.state))
}

var spamlist_type TypeObject

/* spamdict -- a dict subtype */

type spamdictobject struct {
	dict  DictObject
	state int32
}

func _spamdictobject_CAST(op Value) *spamdictobject { return cast[spamdictobject](op.O) }

func spamdict_getstate(ts *ThreadState, op Value, args *TupleObject) Value {
	if !PyArg_ParseTuple(ts, args, ":getstate") {
		return NULL
	}
	self := _spamdictobject_CAST(op)
	return PyLong_FromLong(int64(self.state))
}

func spamdict_setstate(ts *ThreadState, op Value, args *TupleObject) Value {
	var state int
	if !PyArg_ParseTuple(ts, args, "i:setstate", &state) {
		return NULL
	}

	self := _spamdictobject_CAST(op)
	self.state = int32(state)
	return Py_None
}

var spamdict_methods = []PyMethodDef{
	{MlName: "getstate", MlMeth: methVarargs(spamdict_getstate), MlFlags: METH_VARARGS,
		MlDoc: "getstate() -> state"},
	{MlName: "setstate", MlMeth: methVarargs(spamdict_setstate), MlFlags: METH_VARARGS,
		MlDoc: "setstate(state)"},
}

func spamdict_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	if PyDict_Type.TpInit(ts, op, args, kwds) < 0 {
		return -1
	}
	self := _spamdictobject_CAST(op)
	self.state = 0
	return 0
}

var spamdict_type TypeObject

func spam_bench(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, name Value
	n := 1000

	if !PyArg_ParseTuple(ts, args, "OU|i", &obj, &name, &n) {
		return NULL
	}
	t0 := clock()
	for range n {
		res := PyObject_GetAttr(ts, obj, name)
		if res.IsNULL() {
			return NULL
		}
	}
	t1 := clock()
	return PyFloat_FromDouble(float64(t1-t0) / CLOCKS_PER_SEC)
}

func xxsubtype_exec(ts *ThreadState, m Value) int {
	if PyModule_AddObjectRef(ts, m, "spamlist", typeValue(&spamlist_type)) < 0 {
		return -1
	}

	if PyModule_AddObjectRef(ts, m, "spamdict", typeValue(&spamdict_type)) < 0 {
		return -1
	}
	return 0
}

var xxsubtypemodule = PyModuleDef{
	MName: "xxsubtype",
	MDoc:  xxsubtype__doc__,
	moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: []PyModuleDef_SlotAny{
		{Py_mod_abi, PyABIInfo_DEFAULT()},
		{Py_mod_exec, xxsubtype_exec},
		{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
		{Py_mod_gil, Py_MOD_GIL_NOT_USED},
	}},
	MMethods: []PyMethodDef{
		{MlName: "bench", MlMeth: methVarargs(spam_bench), MlFlags: METH_VARARGS},
	},
}

func PyInit_xxsubtype(ts *ThreadState) Value {
	return PyModuleDef_Init(ts, &xxsubtypemodule)
}

func init() {
	spamlist_type = TypeObject{
		TpName:      "xxsubtype.spamlist",
		TpBasicsize: 48, // sizeof(spamlistobject)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpMethods:   spamlist_methods,
		TpGetset: []PyGetSetDef{
			{Name: "state", Get: spamlist_state_get,
				Doc: "an int variable for demonstration purposes"},
		},
		TpBase: &PyList_Type,
		TpInit: spamlist_init,
		layout: layoutOf[spamlistobject](0),
	}
	registerStaticType(&spamlist_type)

	spamdict_type = TypeObject{
		TpName:      "xxsubtype.spamdict",
		TpBasicsize: sizeofPyDictObject + 8, // sizeof(spamdictobject)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpMethods:   spamdict_methods,
		TpMembers: []PyMemberDef{
			PyMember_Field("state", Py_T_INT, func(self *spamdictobject) *int32 { return &self.state }, Py_READONLY,
				"an int variable for demonstration purposes"),
		},
		TpBase: &PyDict_Type,
		TpInit: spamdict_init,
		layout: layoutOf[spamdictobject](0),
	}
	registerStaticType(&spamdict_type)

	testcapiLibrary("xxsubtype", map[string]any{"PyInit_xxsubtype": PyInit_xxsubtype})
}
