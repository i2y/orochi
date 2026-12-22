//go:build testcapi

// Translates Modules/_testlimitedcapi/pyos.c of CPython 3.15.3.
//
// orochi: PyOS_mystricmp, which nothing else here uses, is translated here.

package vm

func PyOS_mystricmp(s1, s2 string) int {
	at := func(s string, i int) byte { // s ends with a NUL
		if i >= len(s) {
			return 0
		}
		return s[i]
	}
	i := 0
	for at(s1, i) != 0 && at(s2, i) != 0 && Py_TOLOWER(at(s1, i)) == Py_TOLOWER(at(s2, i)) {
		i++
	}
	return int(Py_TOLOWER(at(s1, i))) - int(Py_TOLOWER(at(s2, i)))
}

func testlimitedcapi_test_PyOS_mystrnicmp(ts *ThreadState, module Value) Value {
	testcapi_assert(PyOS_mystrnicmp("", "", 0) == 0)
	testcapi_assert(PyOS_mystrnicmp("", "", 1) == 0)

	testcapi_assert(PyOS_mystrnicmp("insert", "ins", 3) == 0)
	testcapi_assert(PyOS_mystrnicmp("ins", "insert", 3) == 0)
	testcapi_assert(PyOS_mystrnicmp("insect", "insert", 3) == 0)

	testcapi_assert(PyOS_mystrnicmp("insert", "insert", 6) == 0)
	testcapi_assert(PyOS_mystrnicmp("Insert", "insert", 6) == 0)
	testcapi_assert(PyOS_mystrnicmp("INSERT", "insert", 6) == 0)
	testcapi_assert(PyOS_mystrnicmp("insert", "insert", 10) == 0)

	testcapi_assert(PyOS_mystrnicmp("invert", "insert", 6) == ('v' - 's'))
	testcapi_assert(PyOS_mystrnicmp("insert", "invert", 6) == ('s' - 'v'))
	testcapi_assert(PyOS_mystrnicmp("insert", "ins\x00rt", 6) == 'e')

	// GH-21845
	testcapi_assert(PyOS_mystrnicmp("insert\x00a", "insert\x00b", 8) == 0)
	return Py_None
}

func testlimitedcapi_test_PyOS_mystricmp(ts *ThreadState, module Value) Value {
	testcapi_assert(PyOS_mystricmp("", "") == 0)
	testcapi_assert(PyOS_mystricmp("insert", "insert") == 0)
	testcapi_assert(PyOS_mystricmp("Insert", "insert") == 0)
	testcapi_assert(PyOS_mystricmp("INSERT", "insert") == 0)
	testcapi_assert(PyOS_mystricmp("insert", "ins") == 'e')
	testcapi_assert(PyOS_mystricmp("ins", "insert") == -'e')

	// GH-21845
	testcapi_assert(PyOS_mystricmp("insert", "ins\x00rt") == 'e')
	testcapi_assert(PyOS_mystricmp("invert", "insert") == ('v' - 's'))
	return Py_None
}

var testlimitedcapi_pyos_methods = []PyMethodDef{
	{MlName: "test_PyOS_mystrnicmp", MlMeth: methNoargs(testlimitedcapi_test_PyOS_mystrnicmp), MlFlags: METH_NOARGS},
	{MlName: "test_PyOS_mystricmp", MlMeth: methNoargs(testlimitedcapi_test_PyOS_mystricmp), MlFlags: METH_NOARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_pyos_methods, nil) }
