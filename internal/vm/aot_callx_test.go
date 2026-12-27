package vm

import (
	"fmt"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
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
				return fmt.Sprintf("%s%s with %s", fn.funcQualname.goString(), aotReprForTest(ts, PyObject_GetAttrString(ts, f, "__code__")), aotReprForTest(ts, call))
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
				if i < co.coArgcount+int(co.coKwonlyargcount) {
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

// TestAOTNameRef checks that a loop can read a variable on whose value other
// compiled code depends and cannot write it, whatever ran the instructions
// before.
func TestAOTNameRef(t *testing.T) {
	limit := &AOTGlobal{Kind: AOTGlobalInt, Path: "m.py", Name: "LIMIT", Int: 7}
	k := &AOTClosure{Path: "m.py", Globals: []*AOTGlobal{limit}}
	AOTRegisterClosure(k)
	for _, runs := range []int{0, 1, 100} {
		ts := newInitializedThreadState(t)
		globals := PyModule_GetDict(ts, PyImport_AddModuleRef(ts, "__main__"))
		run := func(src string) {
			t.Helper()
			if PyRun_StringFlags(ts, []byte(src), Py_file_input, globals, globals, nil).IsNULL() {
				t.Fatal(formatExceptionForPanic(ts))
			}
		}
		run(fmt.Sprintf(`
LIMIT = 7
other = 1
def load():
    return LIMIT
def store(n):
    global LIMIT
    LIMIT = n
def load_other():
    return other
def store_other(n):
    global other
    other = n
def missing():
    return len
for i in range(%d):
    load(), load_other(), missing(), store(7), store_other(1)
`, runs))
		function := func(name string) *PyFunctionObject {
			t.Helper()
			var v Value
			if PyDict_GetItemStringRef(ts, globals, name, &v) <= 0 {
				t.Fatal(name)
			}
			return asFunction(v)
		}
		// check looks for the place of the variable that the function name uses,
		// which has to hold want, or be none where that is NULL.
		check := func(when, name string, want Value) *Value {
			t.Helper()
			co := function(name).funcCode
			codeReady(ts, co)
			for pc, in := range genericInstructions(co) {
				if in.Op != bytecode.OpLoadGlobal && in.Op != bytecode.OpStoreGlobal {
					continue
				}
				got := AOTNameRef(ts, &AOTFrame{fExecutable: co.value().O, fGlobals: asDict(globals)}, pc)
				if (got == nil) != want.IsNULL() || got != nil && !Is(*got, want) {
					t.Fatalf("%d runs, %s: %s has %v, want %s", runs, when, name, got, aotReprForTest(ts, want))
				}
				return got
			}
			t.Fatalf("%s uses no global", name)
			return nil
		}
		check("first", "load", MakeInt(7))
		check("first", "store", MakeInt(7))
		if !AOTCheck(ts, function("load"), k) {
			t.Fatal("the closure does not hold")
		}
		for _, when := range []string{"depended on", "again"} {
			check(when, "load", MakeInt(7))
			check(when, "store", NULL)
			check(when, "load_other", MakeInt(1))
			*check(when, "store_other", MakeInt(1)) = MakeInt(1)
			check(when, "missing", NULL)
		}
		run("store(8)")
		if AOTCheck(ts, function("load"), k) {
			t.Fatal("the closure holds after the store")
		}
		check("stored", "load", MakeInt(8))
		check("stored", "store", NULL)
		run("del LIMIT")
		check("deleted", "load", NULL)
		check("deleted", "store", NULL)
	}
}

// TestAOTStoreKeepsEpoch checks that the writes of a variable that closures
// list as such, by compiled code and by the interpreter, start no new epoch: a
// function that counts in a global must not make the other compiled code of
// the module check its closures again. The write of a constant starts one.
func TestAOTStoreKeepsEpoch(t *testing.T) {
	if framestressBuild {
		t.Skip("the sweeps before calls start epochs")
	}
	limit := &AOTGlobal{Kind: AOTGlobalInt, Path: "m.py", Name: "LIMIT", Int: 7}
	counter := &AOTGlobal{Kind: AOTGlobalVar, Path: "m.py", Name: "counter"}
	k := &AOTClosure{Path: "m.py", Globals: []*AOTGlobal{limit, counter}}
	AOTRegisterClosure(k)
	ts := newInitializedThreadState(t)
	main := PyImport_AddModuleRef(ts, "__main__")
	globals := PyModule_GetDict(ts, main)
	run := func(src string) {
		t.Helper()
		if PyRun_StringFlags(ts, []byte(src), Py_file_input, globals, globals, nil).IsNULL() {
			t.Fatal(formatExceptionForPanic(ts))
		}
	}
	run(`
LIMIT = 7
counter = i = 0
def f():
    global counter
    counter = 1
def g():
    global LIMIT
    LIMIT = 8
`)
	get := func(name string) Value {
		var v Value
		if PyDict_GetItemStringRef(ts, globals, name, &v) <= 0 {
			t.Fatal(name)
		}
		return v
	}
	f := asFunction(get("f"))
	check := func(want bool) uint64 {
		t.Helper()
		if AOTCheck(ts, f, k) != want {
			t.Fatalf("the check gives %t", !want)
		}
		return ts.aotEnv.epoch
	}
	// store does the STORE_GLOBAL of the function name as compiled code does.
	store := func(name string, v Value) {
		t.Helper()
		co := asFunction(get(name)).funcCode
		codeReady(ts, co)
		for pc, in := range genericInstructions(co) {
			if in.Op != bytecode.OpStoreGlobal {
				continue
			}
			frame := &AOTFrame{fExecutable: co.value().O, fGlobals: asDict(globals)}
			if !AOTSetGlobal(ts, frame, pc, int(in.B), v) {
				t.Fatalf("AOTSetGlobal of %s does nothing", name)
			}
			return
		}
		t.Fatalf("%s stores no global", name)
	}
	epoch := check(true)
	for i := range int64(100) {
		store("f", MakeInt(i))
		if got := AOTGlobalValue(ts, counter); !Is(got, MakeInt(i)) {
			t.Fatalf("the closure reads %s after the store of %d", aotReprForTest(ts, got), i)
		}
		if check(true) != epoch {
			t.Fatalf("the store %d of compiled code started an epoch", i)
		}
	}
	run("for i in range(50):\n    f(); counter += 1\n")
	if check(true) != epoch {
		t.Fatal("the stores of the interpreter started an epoch")
	}
	// New names move the entries of the dict to a larger table: an epoch each
	// time, after which the closure reads the variable where it is then.
	run("for i in range(300):\n    globals()['new%d' % i] = i; counter = -i\n")
	if moved := check(true) - epoch; moved == 0 || moved > 10 {
		t.Fatalf("300 new names started %d epochs", moved)
	}
	if got := AOTGlobalValue(ts, counter); !Is(got, MakeInt(-299)) {
		t.Fatalf("the closure reads %s after the dict grew", aotReprForTest(ts, got))
	}
	epoch = check(true)
	store("g", MakeInt(7))
	if check(true) != epoch {
		t.Fatal("the store of the same constant started an epoch")
	}
	store("g", MakeInt(8))
	if check(false) == epoch {
		t.Fatal("the store of another constant started no epoch")
	}
	store("g", MakeInt(7))
	check(true)
}
