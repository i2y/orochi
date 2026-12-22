//go:build testcapi

// Translates Modules/_testimportmultiple.c of CPython 3.15.3:
// _testimportmultiple, _testimportmultiple_foo and
// _testimportmultiple_bar.

/*
 * C extensions module to test importing multiple modules from one compiled
 * file (issue16421). This file defines 3 modules (_testimportmodule,
 * foo, bar), only the first one is called the same as the compiled file.
 */

package vm

var _testimportmultiple_shared_slots = []PyModuleDef_SlotAny{
	{Py_mod_multiple_interpreters, Py_MOD_MULTIPLE_INTERPRETERS_NOT_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var _testimportmultiple = PyModuleDef{
	MName:             "_testimportmultiple",
	MDoc:              "_testimportmultiple doc",
	moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: _testimportmultiple_shared_slots},
}

func PyInit__testimportmultiple(ts *ThreadState) Value {
	return PyModuleDef_Init(ts, &_testimportmultiple)
}

var _foomodule = PyModuleDef{
	MName:             "_testimportmultiple_foo",
	MDoc:              "_testimportmultiple_foo doc",
	moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: _testimportmultiple_shared_slots},
}

func PyInit__testimportmultiple_foo(ts *ThreadState) Value {
	return PyModuleDef_Init(ts, &_foomodule)
}

var _barmodule = PyModuleDef{
	MName:             "_testimportmultiple_bar",
	MDoc:              "_testimportmultiple_bar doc",
	moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: _testimportmultiple_shared_slots},
}

func PyInit__testimportmultiple_bar(ts *ThreadState) Value {
	return PyModuleDef_Init(ts, &_barmodule)
}

func init() {
	testcapiLibrary("_testimportmultiple", map[string]any{
		"PyInit__testimportmultiple":     PyInit__testimportmultiple,
		"PyInit__testimportmultiple_foo": PyInit__testimportmultiple_foo,
		"PyInit__testimportmultiple_bar": PyInit__testimportmultiple_bar,
	})
}
