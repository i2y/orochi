//go:build testcapi

// Translates Modules/_testcapi/gc.c of CPython 3.15.3: the tests of the C
// API of the garbage collector.
//
// orochi: how this differs from CPython:
//   - Go's collector finds the garbage, and orochi has no list of the objects:
//     test_gc_visit_objects_basic, test_gc_visit_objects_frozen and
//     test_gc_visit_objects_exit_early (PyUnstable_GC_VisitObjects) are left
//     out.
//   - Nothing calls a tp_del: with_tp_del is left out.
//   - without_gc clears Py_TPFLAGS_HAVE_GC, tp_traverse and tp_clear, and Go's
//     collector still finds the garbage of the type.
//   - The extra data of an ObjExtraData, which C allocates after the instance
//     (PyUnstable_Object_GC_NewWithExtraData), is a field of the Go struct.

package vm

func testcapi_test_gc_control(ts *ThreadState, self Value) Value {
	orig_enabled := PyGC_IsEnabled(ts)
	msg := "ok"
	var old_state int

	old_state = PyGC_Enable(ts)
	msg = "Enable(1)"
	if old_state != orig_enabled {
		goto failed
	}
	msg = "IsEnabled(1)"
	if PyGC_IsEnabled(ts) == 0 {
		goto failed
	}

	old_state = PyGC_Disable(ts)
	msg = "disable(2)"
	if old_state == 0 {
		goto failed
	}
	msg = "IsEnabled(2)"
	if PyGC_IsEnabled(ts) != 0 {
		goto failed
	}

	old_state = PyGC_Enable(ts)
	msg = "enable(3)"
	if old_state != 0 {
		goto failed
	}
	msg = "IsEnabled(3)"
	if PyGC_IsEnabled(ts) == 0 {
		goto failed
	}

	if orig_enabled == 0 {
		old_state = PyGC_Disable(ts)
		msg = "disable(4)"
		if old_state != 0 {
			goto failed
		}
		msg = "IsEnabled(4)"
		if PyGC_IsEnabled(ts) != 0 {
			goto failed
		}
	}

	return Py_None

failed:
	/* Try to clean up if we can. */
	if orig_enabled != 0 {
		PyGC_Enable(ts)
	} else {
		PyGC_Disable(ts)
	}
	PyErr_Format(ts, PyExc_ValueError, "GC control failed in %s", msg)
	return NULL
}

func testcapi_without_gc(ts *ThreadState, self Value, obj Value) Value {
	if !PyType_Check(obj) || !PyType_HasFeature(asType(obj), Py_TPFLAGS_HEAPTYPE) {
		return PyErr_Format(ts, PyExc_TypeError, "heap type expected, got %R", obj)
	}
	tp := asType(obj)
	if PyType_HasFeature(tp, Py_TPFLAGS_HAVE_GC) {
		// Don't try this at home, kids:
		tp.TpFlags -= Py_TPFLAGS_HAVE_GC
		delete(tp.tpSlots, Py_tp_free)
		delete(tp.tpSlots, Py_tp_traverse)
		delete(tp.tpSlots, Py_tp_clear)
	}
	return obj
}

type testcapi_ObjExtraData struct {
	Object
	extra Value
}

func testcapi_obj_extra_data_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	return PyType_GenericAlloc(ts, typ, 0)
}

func testcapi_obj_extra_data_get(ts *ThreadState, self Value, closure any) Value {
	value := cast[testcapi_ObjExtraData](self.O).extra
	if value.IsNULL() {
		return Py_None
	}
	return value
}

func testcapi_obj_extra_data_set(ts *ThreadState, self, newval Value, closure any) int {
	cast[testcapi_ObjExtraData](self.O).extra = newval
	return 0
}

var testcapi_ObjExtraData_TypeSpec = PyType_SlotSpec{
	Name:      "_testcapi.ObjExtraData",
	Basicsize: sizeofPyObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
	Slots: []PyType_Slot{
		{Py_tp_getset, []PyGetSetDef{
			{Name: "extra", Get: testcapi_obj_extra_data_get, Set: testcapi_obj_extra_data_set},
		}},
		{Py_tp_traverse, func(self Value, visit func(Value) int) int {
			if value := cast[testcapi_ObjExtraData](self.O).extra; !value.IsNULL() {
				return visit(value)
			}
			return 0
		}},
		{Py_tp_clear, func(self Value) int {
			cast[testcapi_ObjExtraData](self.O).extra = NULL
			return 0
		}},
		{Py_tp_new, testcapi_obj_extra_data_new},
		{0, nil},
	},
	Layout: layoutOf[testcapi_ObjExtraData](0),
}

func testcapi_init_gc(ts *ThreadState, mod Value) int {
	ObjExtraData_Type := PyType_FromModuleAndSlotSpec(ts,
		mod, &testcapi_ObjExtraData_TypeSpec, NULL)
	if ObjExtraData_Type.IsNULL() {
		return -1
	}
	return PyModule_AddType(ts, mod, asType(ObjExtraData_Type))
}

func init() {
	testcapi_module.add([]PyMethodDef{
		{MlName: "test_gc_control", MlMeth: methNoargs(testcapi_test_gc_control), MlFlags: METH_NOARGS},
		{MlName: "without_gc", MlMeth: methO(testcapi_without_gc), MlFlags: METH_O},
	}, testcapi_init_gc)
}
