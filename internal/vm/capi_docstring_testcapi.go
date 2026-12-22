//go:build testcapi

// Translates Modules/_testcapi/docstring.c of CPython 3.15.3: functions
// and types whose docstrings have a signature, an invalid one or none.
//
// orochi: test_with_docstring is testcapi_doc_varargs, testcapi_doc_noargs
// and testcapi_doc_o, by the calling convention. The two types are readied
// before PyModule_AddType, which does it in C.

package vm

const (
	testcapi_docstring_empty = ""

	testcapi_docstring_no_signature = "This docstring has no signature."

	testcapi_docstring_with_invalid_signature = "docstring_with_invalid_signature($module, /, boo)\n" +
		"\n" +
		"This docstring has an invalid signature."

	testcapi_docstring_with_invalid_signature2 = "docstring_with_invalid_signature2($module, /, boo)\n" +
		"\n" +
		"--\n" +
		"\n" +
		"This docstring also has an invalid signature."

	testcapi_docstring_with_signature = "docstring_with_signature($module, /, sig)\n" +
		"--\n" +
		"\n" +
		"This docstring has a valid signature."

	testcapi_docstring_with_signature_but_no_doc = "docstring_with_signature_but_no_doc($module, /, sig)\n" +
		"--\n" +
		"\n"

	testcapi_docstring_with_signature_and_extra_newlines = "docstring_with_signature_and_extra_newlines($module, /, parameter)\n" +
		"--\n" +
		"\n" +
		"\n" +
		"This docstring has a valid signature and some extra newlines."

	testcapi_docstring_with_signature_with_defaults = "docstring_with_signature_with_defaults(module, s='avocado',\n" +
		"        b=b'bytes', d=3.14, i=35, n=None, t=True, f=False,\n" +
		"        local=the_number_three, sys=sys.maxsize,\n" +
		"        exp=sys.maxsize - 1)\n" +
		"--\n" +
		"\n" +
		"\n" +
		"\n" +
		"This docstring has a valid signature with parameters,\n" +
		"and the parameters take defaults of varying types."
)

/* This is here to provide a docstring for test_descr. */

func testcapi_doc_varargs(ts *ThreadState, self Value, args *TupleObject) Value { return Py_None }
func testcapi_doc_noargs(ts *ThreadState, self Value) Value                     { return Py_None }
func testcapi_doc_o(ts *ThreadState, self, arg Value) Value                     { return Py_None }

// testcapi_doc returns the method name with the docstring doc.
func testcapi_doc(name string, flags int, doc string) PyMethodDef {
	ml := PyMethodDef{MlName: name, MlFlags: flags, MlDoc: doc}
	switch {
	case flags&METH_NOARGS != 0:
		ml.MlMeth = methNoargs(testcapi_doc_noargs)
	case flags&METH_O != 0:
		ml.MlMeth = methO(testcapi_doc_o)
	default:
		ml.MlMeth = methVarargs(testcapi_doc_varargs)
	}
	return ml
}

var testcapi_docstring_methods = []PyMethodDef{
	testcapi_doc("docstring_empty", METH_VARARGS, testcapi_docstring_empty),
	testcapi_doc("docstring_no_signature", METH_VARARGS, testcapi_docstring_no_signature),
	testcapi_doc("docstring_no_signature_noargs", METH_NOARGS, testcapi_docstring_no_signature),
	testcapi_doc("docstring_no_signature_o", METH_O, testcapi_docstring_no_signature),
	testcapi_doc("docstring_with_invalid_signature", METH_VARARGS, testcapi_docstring_with_invalid_signature),
	testcapi_doc("docstring_with_invalid_signature2", METH_VARARGS, testcapi_docstring_with_invalid_signature2),
	testcapi_doc("docstring_with_signature", METH_VARARGS, testcapi_docstring_with_signature),
	testcapi_doc("docstring_with_signature_and_extra_newlines", METH_VARARGS, testcapi_docstring_with_signature_and_extra_newlines),
	testcapi_doc("docstring_with_signature_but_no_doc", METH_VARARGS, testcapi_docstring_with_signature_but_no_doc),
	testcapi_doc("docstring_with_signature_with_defaults", METH_VARARGS, testcapi_docstring_with_signature_with_defaults),
	testcapi_doc("no_docstring", METH_VARARGS, ""),
	testcapi_doc("test_with_docstring", METH_VARARGS, "This is a pretty normal docstring."),
	testcapi_doc("func_with_unrepresentable_signature", METH_VARARGS,
		"func_with_unrepresentable_signature($module, /, a, b=<x>)\n"+
			"--\n\n"+
			"This docstring has a signature with unrepresentable default."),
}

var DocStringNoSignatureTest = TypeObject{
	TpName:      "_testcapi.DocStringNoSignatureTest",
	TpBasicsize: 16,
	TpFlags:     Py_TPFLAGS_DEFAULT,
	TpMethods: []PyMethodDef{
		testcapi_doc("meth_noargs", METH_NOARGS, testcapi_docstring_no_signature),
		testcapi_doc("meth_o", METH_O, testcapi_docstring_no_signature),
		testcapi_doc("meth_noargs_class", METH_NOARGS|METH_CLASS, testcapi_docstring_no_signature),
		testcapi_doc("meth_o_class", METH_O|METH_CLASS, testcapi_docstring_no_signature),
		testcapi_doc("meth_noargs_static", METH_NOARGS|METH_STATIC, testcapi_docstring_no_signature),
		testcapi_doc("meth_o_static", METH_O|METH_STATIC, testcapi_docstring_no_signature),
		testcapi_doc("meth_noargs_coexist", METH_NOARGS|METH_COEXIST, testcapi_docstring_no_signature),
		testcapi_doc("meth_o_coexist", METH_O|METH_COEXIST, testcapi_docstring_no_signature),
	},
	TpNew: PyType_GenericNew,
}

var DocStringUnrepresentableSignatureTest = TypeObject{
	TpName:      "_testcapi.DocStringUnrepresentableSignatureTest",
	TpBasicsize: 16,
	TpFlags:     Py_TPFLAGS_DEFAULT,
	TpMethods: []PyMethodDef{
		testcapi_doc("meth", METH_VARARGS,
			"meth($self, /, a, b=<x>)\n"+
				"--\n\n"+
				"This docstring has a signature with unrepresentable default."),
		testcapi_doc("classmeth", METH_VARARGS|METH_CLASS,
			"classmeth($type, /, a, b=<x>)\n"+
				"--\n\n"+
				"This docstring has a signature with unrepresentable default."),
		testcapi_doc("staticmeth", METH_VARARGS|METH_STATIC,
			"staticmeth(a, b=<x>)\n"+
				"--\n\n"+
				"This docstring has a signature with unrepresentable default."),
		testcapi_doc("with_default", METH_VARARGS,
			"with_default($self, /, x=ONE)\n"+
				"--\n\n"+
				"This instance method has a default parameter value from the module scope."),
	},
	TpNew: PyType_GenericNew,
}

func testcapi_init_docstring(ts *ThreadState, mod Value) int {
	for _, t := range []*TypeObject{&DocStringNoSignatureTest, &DocStringUnrepresentableSignatureTest} {
		if testcapimodule_PyType_Ready(ts, t) < 0 || PyModule_AddType(ts, mod, t) < 0 {
			return -1
		}
	}
	return PyModule_AddObjectRef(ts, mod, "ONE", PyLong_FromLong(1))
}

func init() {
	testcapi_module.add(testcapi_docstring_methods, testcapi_init_docstring)
}
