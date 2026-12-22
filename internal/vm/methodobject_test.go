package vm

import "testing"

// A static method of a built-in type gets no self (METH_STATIC), however it
// is called.
func TestStaticMethodGetsNoSelf(t *testing.T) {
	ts := newInitializedThreadState(t)
	calls, withSelf := 0, 0
	check := func(self Value) Value {
		calls++
		if !self.IsNULL() {
			withSelf++
		}
		return Py_None
	}
	d := PyDict_New()
	for _, ml := range []*PyMethodDef{
		{MlName: "noargs", MlFlags: METH_NOARGS | METH_STATIC,
			MlMeth: methNoargs(func(ts *ThreadState, self Value) Value { return check(self) })},
		{MlName: "o", MlFlags: METH_O | METH_STATIC,
			MlMeth: methO(func(ts *ThreadState, self, arg Value) Value { return check(self) })},
		{MlName: "fastcall", MlFlags: METH_FASTCALL | METH_STATIC,
			MlMeth: methFastcall(func(ts *ThreadState, self Value, args []Value) Value { return check(self) })},
		{MlName: "fastcall_keywords", MlFlags: METH_FASTCALL | METH_KEYWORDS | METH_STATIC,
			MlMeth: methFastcallKw(func(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value { return check(self) })},
		{MlName: "varargs", MlFlags: METH_VARARGS | METH_STATIC,
			MlMeth: methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value { return check(self) })},
		{MlName: "varargs_keywords", MlFlags: METH_VARARGS | METH_KEYWORDS | METH_STATIC,
			MlMeth: methVarargsKw(func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value { return check(self) })},
	} {
		if PyDict_SetItemString(ts, d, ml.MlName, PyCFunction_NewEx(ml, typeValue(&PyBaseObject_Type), NULL)) < 0 {
			t.Fatal("PyDict_SetItemString failed")
		}
	}
	// The loop makes the calls run through the specialized instructions.
	code := Py_CompileStringExFlags(ts, []byte(`
def f():
    for i in range(1000):
        noargs()
        o(1)
        fastcall(1, 2)
        fastcall_keywords(1, 2)
        varargs(1, 2)
        noargs(*())
        o(*(1,))
        fastcall_keywords(1, a=2)
        varargs_keywords(1, a=2)
        varargs_keywords(*(1,), **{'a': 2})
f()
`), "<test>", Py_file_input, nil, -1)
	if code.IsNULL() || PyEval_EvalCode(ts, code, asDict(d), d).IsNULL() {
		PyErr_Print(ts)
		t.Fatal("the calls failed")
	}
	if calls != 10000 || withSelf != 0 {
		t.Errorf("%d calls, %d of them with a self; want 10000 and 0", calls, withSelf)
	}
}
