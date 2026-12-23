package vm

// This file translates PyModule.cpp and greenlet.cpp of greenlet 3.5.6 (see
// greenletobject.go): the module greenlet._greenlet. A program has it when it
// imports the package internal/greenlet.
//
// orochi: _C_API is a capsule with nothing in it, as there is no C code that
// could use it. get_tstate_trash_delete_nesting is left out, as it is in C since
// CPython 3.13.

// greenletModuleState is the module's state in one interpreter: C's
// GreenletGlobals.
type greenletModuleState struct {
	greenletType  *TypeObject
	greenletError *TypeObject
	greenletExit  *TypeObject
	// mainGreenlets is the number of threads that have used greenlets
	// (G_TOTAL_MAIN_GREENLETS).
	mainGreenlets int
	// noCleanup is what enable_optional_cleanup(False) sets. There is nothing to
	// clean up: a thread ends its greenlets when it ends.
	noCleanup bool
	// attributes are those that the module began with.
	attributes *DictObject
}

var greenletModuleSlot = NewInterpSlot[greenletModuleState]()

func greenletModuleStateOf(ts *ThreadState) *greenletModuleState { return greenletModuleSlot.Get(ts) }

func mod_getcurrent(ts *ThreadState, module Value) Value {
	if _Py_IsInterpreterFinalizing(ts.interp) {
		PyErr_SetString(ts, PyExc_RuntimeError, "greenlet is being finalized")
		return NULL
	}
	return valueOf(greenletCurrent(ts).current)
}

func mod_settrace(ts *ThreadState, module Value, args *TupleObject) Value {
	var tracefunc Value
	if !PyArg_ParseTuple(ts, args, "O", &tracefunc) {
		return NULL
	}
	th := greenletsOf(ts)
	previous := th.tracefunc
	if previous.IsNULL() {
		previous = Py_None
	}
	if Is(tracefunc, Py_None) {
		tracefunc = NULL
	}
	th.tracefunc = tracefunc
	return previous
}

func mod_gettrace(ts *ThreadState, module Value) Value {
	if tracefunc := greenletsOf(ts).tracefunc; !tracefunc.IsNULL() {
		return tracefunc
	}
	return Py_None
}

func mod_set_thread_local(ts *ThreadState, module Value, args *TupleObject) Value {
	var key, value Value
	if !PyArg_UnpackTuple(ts, args, "set_thread_local", 2, 2, &key, &value) {
		return NULL
	}
	if PyDict_SetItem(ts, PyThreadState_GetDict(ts), key, value) != 0 {
		return NULL
	}
	return Py_None
}

func mod_get_pending_cleanup_count(ts *ThreadState, module Value) Value { return MakeInt(0) }

func mod_get_total_main_greenlets(ts *ThreadState, module Value) Value {
	return MakeInt(int64(greenletModuleStateOf(ts).mainGreenlets))
}

func mod_get_clocks_used_doing_optional_cleanup(ts *ThreadState, module Value) Value {
	if greenletModuleStateOf(ts).noCleanup {
		return Py_None
	}
	return MakeInt(0)
}

func mod_enable_optional_cleanup(ts *ThreadState, module, flag Value) Value {
	is_true := PyObject_IsTrue(ts, flag)
	if is_true == -1 {
		return NULL
	}
	greenletModuleStateOf(ts).noCleanup = is_true == 0
	return Py_None
}

var greenletMethods = []PyMethodDef{
	{MlName: "getcurrent", MlMeth: methNoargs(mod_getcurrent), MlFlags: METH_NOARGS,
		MlDoc: "getcurrent() -> greenlet\n" +
			"\n" +
			"Returns the current greenlet (i.e. the one which called this function).\n"},
	{MlName: "settrace", MlMeth: methVarargs(mod_settrace), MlFlags: METH_VARARGS,
		MlDoc: "settrace(callback) -> object\n" +
			"\n" +
			"Sets a new tracing function and returns the previous one.\n"},
	{MlName: "gettrace", MlMeth: methNoargs(mod_gettrace), MlFlags: METH_NOARGS,
		MlDoc: "gettrace() -> object\n" +
			"\n" +
			"Returns the currently set tracing function, or None.\n"},
	{MlName: "set_thread_local", MlMeth: methVarargs(mod_set_thread_local), MlFlags: METH_VARARGS,
		MlDoc: "set_thread_local(key, value) -> None\n" +
			"\n" +
			"Set a value in the current thread-local dictionary. Debugging only.\n"},
	{MlName: "get_pending_cleanup_count", MlMeth: methNoargs(mod_get_pending_cleanup_count), MlFlags: METH_NOARGS,
		MlDoc: "get_pending_cleanup_count() -> Integer\n" +
			"\n" +
			"Get the number of greenlet cleanup operations pending. Testing only.\n"},
	{MlName: "get_total_main_greenlets", MlMeth: methNoargs(mod_get_total_main_greenlets), MlFlags: METH_NOARGS,
		MlDoc: "get_total_main_greenlets() -> Integer\n" +
			"\n" +
			"Quickly return the number of main greenlets that exist. Testing only.\n"},
	{MlName: "get_clocks_used_doing_optional_cleanup", MlMeth: methNoargs(mod_get_clocks_used_doing_optional_cleanup), MlFlags: METH_NOARGS,
		MlDoc: "get_clocks_used_doing_optional_cleanup() -> Integer\n" +
			"\n" +
			"Get the number of clock ticks the program has used doing optional greenlet cleanup.\n" +
			"Beginning in greenlet 2.0, greenlet tries to find and dispose of greenlets\n" +
			"that leaked after a thread exited. This requires invoking Python's garbage collector,\n" +
			"which may have a performance cost proportional to the number of live objects.\n" +
			"This function returns the amount of processor time\n" +
			"greenlet has used to do this. In programs that run with very large amounts of live\n" +
			"objects, this metric can be used to decide whether the cost of doing this cleanup\n" +
			"is worth the memory leak being corrected. If not, you can disable the cleanup\n" +
			"using ``enable_optional_cleanup(False)``.\n" +
			"The units are arbitrary and can only be compared to themselves (similarly to ``time.clock()``);\n" +
			"for example, to see how it scales with your heap. You can attempt to convert them into seconds\n" +
			"by dividing by the value of CLOCKS_PER_SEC." +
			"If cleanup has been disabled, returns None." +
			"\n" +
			"This is an implementation specific, provisional API. It may be changed or removed\n" +
			"in the future.\n" +
			".. versionadded:: 2.0"},
	{MlName: "enable_optional_cleanup", MlMeth: methO(mod_enable_optional_cleanup), MlFlags: METH_O,
		MlDoc: "mod_enable_optional_cleanup(bool) -> None\n" +
			"\n" +
			"Enable or disable optional cleanup operations.\n" +
			"See ``get_clocks_used_doing_optional_cleanup()`` for details.\n"},
}

// greenletCopiedNames are the attributes of the module that the class has too.
var greenletCopiedNames = []string{"getcurrent", "error", "GreenletExit", "settrace", "gettrace"}

func greenletModuleExec(ts *ThreadState, m Value) int {
	if st := greenletModuleStateOf(ts); st != nil && st.attributes != nil {
		// A program has deleted the module from sys.modules and imports it again.
		// The new one has the same classes and functions, as in C.
		return PyDict_Update(ts, PyModule_GetDict(ts, m), st.attributes.value())
	}
	st := &greenletModuleState{}
	greenletModuleSlot.Set(ts, st)

	st.greenletType = PyType_FromModuleAndSpec(ts, m, &greenletTypeSpec, nil)
	if st.greenletType == nil {
		return -1
	}
	unswitchable := PyType_FromModuleAndSpec(ts, m, &greenletUnswitchableSpec, st.greenletType)
	if unswitchable == nil {
		return -1
	}
	error_ := PyErr_NewException(ts, "greenlet.error", NULL, nil)
	if error_.IsNULL() {
		return -1
	}
	exit := PyErr_NewException(ts, "greenlet.GreenletExit", typeValue(PyExc_BaseException), nil)
	if exit.IsNULL() {
		return -1
	}
	st.greenletError, st.greenletExit = asType(error_), asType(exit)

	attributes := asDict(PyDict_New())
	one := MakeInt(1)
	for _, attr := range []struct {
		name  string
		value Value
	}{
		{"greenlet", typeValue(st.greenletType)},
		{"UnswitchableGreenlet", typeValue(unswitchable)},
		{"error", error_},
		{"GreenletExit", exit},
		{"GREENLET_USE_GC", one},
		{"GREENLET_USE_TRACING", one},
		{"GREENLET_USE_CONTEXT_VARS", one},
		{"GREENLET_USE_STANDARD_THREADING", one},
		{"CLOCKS_PER_SEC", MakeInt(1000000)},
		{"_C_API", PyCapsule_New(ts, new(int), cstr("greenlet._C_API"), nil)},
	} {
		if attr.value.IsNULL() || PyDict_SetItemString(ts, attributes.value(), attr.name, attr.value) < 0 {
			return -1
		}
	}
	dict := PyModule_GetDict(ts, m)
	for _, def := range greenletMethods {
		v := PyDict_GetItemString(ts, dict, def.MlName)
		if v.IsNULL() || PyDict_SetItemString(ts, attributes.value(), def.MlName, v) < 0 {
			return -1
		}
	}
	if PyDict_Update(ts, dict, attributes.value()) < 0 {
		return -1
	}

	/* also publish module-level data as attributes of the greentype. */
	for _, name := range greenletCopiedNames {
		v := PyDict_GetItemString(ts, dict, name)
		if v.IsNULL() || PyDict_SetItemString(ts, lookup_tp_dict(ts, st.greenletType).value(), name, v) < 0 {
			return -1
		}
	}
	PyType_Modified(ts, st.greenletType)
	st.attributes = attributes
	return 0
}

var greenletModuleDef = PyModuleDef{
	MName:    "greenlet._greenlet",
	MMethods: greenletMethods,
	MExec:    greenletModuleExec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__greenlet makes the module greenlet._greenlet.
func PyInit__greenlet(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &greenletModuleDef)
}
