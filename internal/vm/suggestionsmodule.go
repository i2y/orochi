// Translates Modules/_suggestions.c and Modules/clinic/_suggestions.c.h
// of CPython 3.14.6: the built-in module _suggestions, over the edit
// distance of Python/suggestions.c (suggestions.go).
//
// orochi: the module's slots Py_mod_multiple_interpreters and Py_mod_gil
// have no counterpart in PyModuleDef: orochi has one interpreter and no
// GIL.

package vm

/*[clinic input]
module _suggestions
[clinic start generated code]*/
/*[clinic end generated code: output=da39a3ee5e6b4b0d input=e58d81fafad5637b]*/

/*[clinic input]
_suggestions._generate_suggestions
    candidates: object
    item: unicode
    /
Returns the candidate in candidates that's closest to item
[clinic start generated code]*/

// _suggestions__generate_suggestions_impl returns the candidate in
// candidates that is closest to item, or None when none is close enough.
func _suggestions__generate_suggestions_impl(ts *ThreadState, module,
	candidates, item Value) Value {
	// Check if dir is a list
	if !PyList_CheckExact(candidates) {
		PyErr_SetString(ts, PyExc_TypeError, "candidates must be a list")
		return NULL
	}

	// Check if all elements in the list are Unicode
	size := PyList_Size(ts, candidates)
	for i := 0; i < size; i++ {
		elem := PyList_GetItem(ts, candidates, i)
		if !PyUnicode_Check(elem) {
			PyErr_SetString(ts, PyExc_TypeError, "all elements in 'candidates' must be strings")
			return NULL
		}
	}

	result := _Py_CalculateSuggestions(ts, candidates, item)
	if result.IsNULL() && PyErr_Occurred(ts) == nil {
		return Py_None
	}
	return result
}

const _suggestions__generate_suggestions__doc__ = "_generate_suggestions($module, candidates, item, /)\n" +
	"--\n" +
	"\n" +
	"Returns the candidate in candidates that's closest to item"

func _suggestions__generate_suggestions(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var candidates, item Value

	if !_PyArg_CheckPositional(ts, "_generate_suggestions", nargs, 2, 2) {
		goto exit
	}
	candidates = args[0]
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "_generate_suggestions", "argument 2", "str", args[1])
		goto exit
	}
	item = args[1]
	return_value = _suggestions__generate_suggestions_impl(ts, module, candidates, item)

exit:
	return return_value
}

/*[clinic end generated code: output=1d8e963cdae30b13 input=a9049054013a1b77]*/

var suggestions_module_methods = []PyMethodDef{
	{MlName: "_generate_suggestions", MlMeth: methFastcall(_suggestions__generate_suggestions), MlFlags: METH_FASTCALL, MlDoc: _suggestions__generate_suggestions__doc__},
}

// orochi: the slots of module_slots (Py_mod_multiple_interpreters,
// Py_mod_gil) are left out (the header note).
var suggestions_module = PyModuleDef{
	MName:    "_suggestions",
	MMethods: suggestions_module_methods,
}

// PyInit__suggestions makes the _suggestions module.
func PyInit__suggestions(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &suggestions_module)
}

func init() {
	PyImport_AppendInittab("_suggestions", PyInit__suggestions)
}
