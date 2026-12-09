// Translates Python/modsupport.c of CPython 3.14.6, as far as orochi
// needs it. orochi: Py_BuildValue and its format strings are not
// translated: callers build their values with explicit calls. The
// PyModule_Add* functions are in moduleobject.go.

package vm

// _Py_convert_optional_to_ssize_t is the converter of an optional index
// argument (None or an object with __index__) to a Py_ssize_t: it leaves
// *result as it is for None. It returns 1, or 0 with an exception set.
func _Py_convert_optional_to_ssize_t(ts *ThreadState, obj Value, result *int) int {
	var limit int
	if Is(obj, Py_None) {
		return 1
	} else if _PyIndex_Check(obj) {
		limit = PyNumber_AsSsize_t(ts, obj, PyExc_OverflowError)
		if limit == -1 && PyErr_Occurred(ts) != nil {
			return 0
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"argument should be integer or None, not '%.200s'",
			Py_TYPE(obj).TpName)
		return 0
	}
	*result = limit
	return 1
}
