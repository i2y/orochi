package vm

import (
	"fmt"
	"testing"
)

// aotBindingProgram makes the functions funcs and the calls (a tuple of the
// arguments and one of the names of the last of them) that TestAOTBindArgs
// binds. S is a str whose comparison is Python code.
const aotBindingProgram = `
import itertools

class S(str):
    def __eq__(self, other):
        compared.append(other)
        return str(self) == other
    def __hash__(self):
        return hash(str(self))

compared = []
sigs = ['', 'a', 'a, b=1', 'a, b=1, /', 'a, /, b, c=2', 'a=0, /, b=1, *, c', 'a, *, b=1, c=2', '*, a, b=1', '*args', 'a, *args',
        'a=0, b=1, *args, c, d=3', '**kw', 'a, **kw', 'a, /, **kw', 'a=0, /, b=1, *args, c=2, **kw', '*args, **kw', '*args, a=0, **kw']
funcs = []
for sig in sigs:
    ns = {}
    exec(f'def f({sig}):\n    x = 1\n    y = 2\n    return x + y', ns)
    funcs.append(ns['f'])
    # Defaults that code has replaced.
    for defaults in ((), (7,), (7, 8), (7, 8, 9, 10, 11)):
        for kwdefaults in (None, {}, {'b': 5}, {'c': 5, 'd': 6, 'a': 4}, {1: 2, 'b': 5}, {S('b'): 5}):
            exec(f'def f({sig}):\n    x = 1\n    y = 2\n    return x + y', ns)
            f = ns['f']
            f.__defaults__, f.__kwdefaults__ = defaults, kwdefaults
            funcs.append(f)
calls = []

for n in range(5):
    for k in range(3):
        for ks in itertools.permutations(['a', 'b', 'c', 'z', S('b'), 'args', ''.join(chr(c) for c in b'\x62')], k):
            calls.append((tuple(range(100, 100 + n + k)), ks))
`

// TestAOTBindArgs compares aotBindArgs with the interpreter's binding: what
// it binds, initialize_locals binds to the same objects (the tuple of *args
// and the dict of **kwargs are equal), and what it leaves to the interpreter
// raises there or could run Python code.
func TestAOTBindArgs(t *testing.T) {
	ts := newInitializedThreadState(t)
	main := PyImport_AddModuleRef(ts, "__main__")
	globals := PyModule_GetDict(ts, main)
	if PyRun_StringFlags(ts, []byte(aotBindingProgram), Py_file_input, globals, globals, nil).IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	get := func(name string) []Value {
		var v Value
		if PyDict_GetItemStringRef(ts, globals, name, &v) <= 0 {
			t.Fatal(name)
		}
		return asList(v).ObItem
	}
	bound, raised, python := 0, 0, 0
	for _, f := range get("funcs") {
		fn := asFunction(f)
		co := fn.funcCode
		n := aotNumParams(co)
		for _, call := range get("calls") {
			args := asTuple(asTuple(call).ObItem[0]).ObItem
			kwnames := asTuple(asTuple(call).ObItem[1])
			if len(kwnames.ObItem) == 0 {
				kwnames = nil
			}
			what := func() string {
				return fmt.Sprintf("%s%s with %s", asStr(fn.funcQualname).goString(), aotReprForTest(ts, PyObject_GetAttrString(ts, f, "__code__")), aotReprForTest(ts, call))
			}
			compared := len(get("compared"))
			got := make([]Value, n)
			ok := aotBindArgs(ts, fn, args, kwnames, got)
			if PyErr_Occurred(ts) != nil {
				t.Fatalf("%s: aotBindArgs left an exception", what())
			}
			if len(get("compared")) != compared {
				t.Fatalf("%s: aotBindArgs ran Python code", what())
			}
			npos := len(args)
			if kwnames != nil {
				npos -= len(kwnames.ObItem)
			}
			want := make([]Value, co.coFramesize)
			failed := initialize_locals(ts, fn, want, args, npos, kwnames, nil) != 0
			if failed {
				PyErr_Clear(ts)
				raised++
			}
			if !ok {
				if !failed {
					// Only a name or a dict of defaults that is not of
					// strs alone may be left to the interpreter.
					special := fn.funcKwdefaults != nil && !DK_IS_UNICODE(fn.funcKwdefaults.maKeys)
					if kwnames != nil {
						for _, name := range kwnames.ObItem {
							special = special || !PyUnicode_CheckExact(name)
						}
					}
					if !special {
						t.Errorf("%s: aotBindArgs does not bind it", what())
					}
					python++
				}
				continue
			}
			if failed {
				t.Errorf("%s: aotBindArgs binds a call that raises", what())
				continue
			}
			bound++
			for i := range got {
				if i < co.coArgcount+co.coKwonlyargcount {
					if !Is(got[i], want[i]) {
						t.Errorf("%s: the parameter %d differs", what(), i)
					}
				} else if Py_TYPE(got[i]) != Py_TYPE(want[i]) || PyObject_RichCompareBool(ts, got[i], want[i], Py_EQ) != 1 {
					t.Errorf("%s: the parameter %d is %s, not %s", what(), i, aotReprForTest(ts, got[i]), aotReprForTest(ts, want[i]))
				}
			}
		}
	}
	if bound < 1000 || raised < 1000 || python < 100 {
		t.Errorf("%d calls bound, %d raise, %d left to the interpreter", bound, raised, python)
	}
	t.Logf("%d calls bound, %d raise, %d left to the interpreter", bound, raised, python)
}

func aotReprForTest(ts *ThreadState, v Value) string {
	if v.IsNULL() {
		PyErr_Clear(ts)
		return "NULL"
	}
	s := PyObject_Repr(ts, v)
	if s.IsNULL() {
		PyErr_Clear(ts)
		return "?"
	}
	return asStr(s).goString()
}
