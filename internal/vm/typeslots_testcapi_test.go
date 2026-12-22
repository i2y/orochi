//go:build testcapi

package vm

import "testing"

// TestTypeFromSpecMemory checks the memory of the instances of a type made
// from a spec without a Go struct: its members, dict and weak references,
// also in the instances of a class derived from it.
func TestTypeFromSpecMemory(t *testing.T) {
	ts := newInitializedThreadState(t)
	spec := &PyType_SlotSpec{
		Name:      "m.T",
		Basicsize: -32,
		Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		Slots: []PyType_Slot{
			{Py_tp_members, []PyMemberDef{
				PyMember_Def("i", Py_T_INT, 0, Py_RELATIVE_OFFSET, ""),
				PyMember_Def("o", Py_T_OBJECT_EX, 8, Py_RELATIVE_OFFSET, ""),
				PyMember_Def("d", _Py_T_OBJECT, 16, Py_RELATIVE_OFFSET, ""),
				PyMember_Def("__dictoffset__", Py_T_PYSSIZET, 16, Py_READONLY|Py_RELATIVE_OFFSET, ""),
				PyMember_Def("__weaklistoffset__", Py_T_PYSSIZET, 24, Py_READONLY|Py_RELATIVE_OFFSET, ""),
			}},
			{Py_tp_token, nil},
		},
	}
	typ := PyType_FromSpec(ts, spec)
	if typ.IsNULL() {
		t.Fatal(ts.currentException)
	}
	if voidPtr(asType(typ).htToken) != voidPtr(spec) {
		t.Error("the token is not the spec")
	}
	ns := PyDict_New()
	PyDict_SetItemString(ts, ns, "T", typ)
	PyDict_SetItemString(ts, ns, "__builtins__", ts.interp.builtins.value())
	src := `
import weakref
class D(T): pass
class S(T): __slots__ = 's'
assert T.__module__ == 'm' and T.__name__ == 'T'
assert T.__basicsize__ == 48, T.__basicsize__
assert T.__dictoffset__ == 32 and T.__weakrefoffset__ == 40
for c in T, D, S:
    x = c()
    assert x.i == 0
    x.i = -5
    assert x.i == -5
    assert not hasattr(x, 'o')
    x.o = [1]
    assert x.o == [1]
    del x.o
    assert not hasattr(x, 'o')
    assert x.d is None, x.d
    x.attr = 3
    assert x.d == {'attr': 3}
    assert weakref.ref(x)() is x
    try:
        x.i = 'a'
    except TypeError:
        pass
    else:
        assert 0
`
	if PyRun_StringFlags(ts, []byte(src), Py_file_input, ns, ns, nil).IsNULL() {
		PyErr_Print(ts)
		t.Fatal("the source raised an exception")
	}
}
