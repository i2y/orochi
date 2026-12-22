//go:build testcapi

// Translates Modules/_testlimitedcapi/capsule.c of CPython 3.15.3.
//
// orochi: how this differs from CPython:
//   - The pointer of a capsule is a Go pointer to the name (C: the copy of the
//     name itself), and there is no capsule_destructor: Go's collector frees
//     the copy.
//   - A name that is not UTF-8 is refused before anything is imported, as
//     orochi's function takes a Go string of valid UTF-8.

package vm

import (
	"strings"
	"unicode/utf8"
)

func testlimitedcapi_capsule_new(ts *ThreadState, module, arg Value) Value {
	var name cstring
	var size int
	if !PyArg_Parse(ts, arg, "z#", &name, &size) {
		return NULL
	}
	pointer := new(string)
	if !name.isNULL() {
		*pointer = testcapi_cstr(name) // strdup(name)
		name = cstr(*pointer)
	}

	return PyCapsule_New(ts, pointer, name, nil)
}

// testlimitedcapi_PyCapsule_Import is PyCapsule_Import, which raises for a name
// that is not UTF-8: ImportError when the module's name is not, and
// UnicodeDecodeError when the name of an attribute is not.
func testlimitedcapi_PyCapsule_Import(ts *ThreadState, cname cstring, no_block int) any {
	name, ok := testcapi_utf8(ts, cname)
	if ok {
		return PyCapsule_Import(ts, name, no_block)
	}
	trace, _, _ := strings.Cut(testcapi_cstr(cname), ".")
	if !utf8.ValidString(trace) {
		PyErr_Format(ts, PyExc_ImportError, "PyCapsule_Import could not import module \"%s\"", trace)
	}
	return nil
}

func testlimitedcapi_pycapsule_import(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	no_block := 0
	if !PyArg_ParseTuple(ts, args, "z#|i", &cname, &size, &no_block) {
		return NULL
	}
	pointer := testlimitedcapi_PyCapsule_Import(ts, cname, no_block)
	if pointer == nil {
		return NULL
	}
	/* Capsules created by capsule_new() store a copy of their name as the
	   pointer, so a successful import round-trips the name.  Only use this
	   function with such capsules. */
	return testcapi_PyUnicode_FromString(ts, cstr(*pointer.(*string)))
}

var testlimitedcapi_capsule_methods = []PyMethodDef{
	{MlName: "capsule_new", MlMeth: methO(testlimitedcapi_capsule_new), MlFlags: METH_O},
	{MlName: "PyCapsule_Import", MlMeth: methVarargs(testlimitedcapi_pycapsule_import), MlFlags: METH_VARARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_capsule_methods, nil) }
