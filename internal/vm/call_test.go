package vm

import "testing"

// callAllocsProgram defines the Python code that TestGoCallsOfPythonAllocateNothing
// calls from Go.
const callAllocsProgram = `
def f(a, b):
    return b

class C:
    def m(self, a):
        return a
    def __eq__(self, other):
        return True
    def __len__(self):
        return 3

c = C()
m = c.m
`

// TestGoCallsOfPythonAllocateNothing checks that Go calls of Python
// functions, whose arguments are in []Value literals, allocate nothing: the
// literals stay on the callers' stacks while nothing on the way to the
// callee lets the arguments escape. A call through a func value does, which
// is why vectorcallStack and aotVectorcall copy the arguments for their
// indirect calls.
func TestGoCallsOfPythonAllocateNothing(t *testing.T) {
	if regcheckBuild {
		t.Skip("the checker allocates")
	}
	ts := newInitializedThreadState(t)
	globals := PyDict_New()
	if PyDict_SetItemString(ts, globals, "__builtins__", PyEval_GetBuiltins(ts)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	mustOK(t, ts, PyRun_StringFlags(ts, []byte(callAllocsProgram), Py_file_input, globals, globals, nil))
	get := func(name string) Value {
		var v Value
		if PyDict_GetItemStringRef(ts, globals, name, &v) <= 0 {
			t.Fatalf("the program defines no %s", name)
		}
		return v
	}
	f, c, m := get("f"), get("c"), get("m")
	one, two := PyLong_FromLong(1), PyLong_FromLong(2)
	for _, tc := range []struct {
		name string
		call func() bool
	}{
		{"_PyFunction_Vectorcall of a function", func() bool {
			return !_PyFunction_Vectorcall(ts, f, []Value{one, two}, nil).IsNULL()
		}},
		{"PyObject_CallOneArg of a bound method", func() bool {
			return !PyObject_CallOneArg(ts, m, one).IsNULL()
		}},
		{"PyObject_RichCompare of a class with __eq__", func() bool {
			return !PyObject_RichCompare(ts, c, one, Py_EQ).IsNULL()
		}},
		{"PyObject_Size of a class with __len__", func() bool {
			return PyObject_Size(ts, c) == 3
		}},
	} {
		// AllocsPerRun's average is a whole number: the allocations of the
		// first calls, which specialize the code, round down to none.
		allocs := testing.AllocsPerRun(100, func() {
			if !tc.call() {
				t.Fatalf("%s failed: %s", tc.name, formatExceptionForPanic(ts))
			}
		})
		if allocs != 0 {
			t.Errorf("%s: %v allocations a call, want none", tc.name, allocs)
		}
	}
}
