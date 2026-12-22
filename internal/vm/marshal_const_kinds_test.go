package vm

import "testing"

// TestMarshalConstKinds checks that the verifier of code objects looks at
// the items of a constant tuple only. It went on into nested tuples, which
// Python code can make millions deep with code.replace, until Go ended the
// process with a stack overflow.
func TestMarshalConstKinds(t *testing.T) {
	v := newMarshalVerifier()
	inner := tupleFromSlice([]Value{tupleFromSlice([]Value{Py_None}).value()}).value()
	a := v.constKinds(tupleFromSlice([]Value{inner, Py_None, PyUnicode_FromString("x"), Py_True}).value())
	want := aval{k: mkTuple, tlen: 4, elems: mkTuple | mkNone | mkStr | mkOther, pos: [3]uint16{mkTuple, mkNone, mkStr}}
	if a != want {
		t.Errorf("constKinds = %+v, want %+v", a, want)
	}
	if n := len(v.constTuples); n != 1 {
		t.Errorf("constKinds looked at %d tuples, want 1", n)
	}
}
