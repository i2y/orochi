package vm

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// callSitesWorkload calls, from one site and in two threads, f, whose compiled
// code refuses negative arguments and so goes out of use, functions that have
// none, and others that need more than their arguments. pass_time lets the time
// go by after which a sweep puts the compiled code into use again.
const callSitesWorkload = `
import gc, sys, threading
def f(x):
    return x + 1
def pass_time():
    return None
def g(x):
    return x + 2
def h(x, y=3):
    return x + y
class C:
    def m(self, x):
        return x + 4
def site(fs, x):
    return [f(x) for f in fs]
def work():
    fs = [f, g, C().m, f, h, g]
    for turn in range(4):
        for x in range(-300, 0):
            assert site(fs, x) == [x + 1, x + 2, x + 4, x + 1, x + 3, x + 2]
        for x in range(50):
            assert f(x) == x + 1
        pass_time()
        gc.collect()
        for x in range(300):
            assert site(fs, x) == [x + 1, x + 2, x + 4, x + 1, x + 3, x + 2]
            assert site([g, f], x) == [x + 2, x + 1]
sys.setswitchinterval(1e-5)
threads = [threading.Thread(target=work) for _ in range(2)]
for t in threads: t.start()
for t in threads: t.join()
work()
`

// TestCallSitesWithCompiledEntries checks that a call of the form for exact
// Python functions enters compiled code while that is in use, and the
// interpreter when it is not, as it goes out of use and comes back, in one
// interpreter and in several at the same time. Under -race it finds what they
// share and write.
func TestCallSitesWithCompiledEntries(t *testing.T) {
	var now, entered, wrong atomic.Int64
	stop := AOTUseClock(func() time.Duration { return time.Duration(now.Add(1)) }, 8)
	keep, code := AOTKeep(false), aotTestCode
	aotRegistry.n.Add(1) // so that _PyCode_New looks for compiled code
	defer func() {
		stop()
		AOTKeep(keep)
		aotTestCode = code
		aotRegistry.n.Add(-1)
	}()
	f := &AOTFunc{Args: []AOTArg{AOTArgAny}, Entry: func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
		if fn.funcCode.coExactArgs != -1 {
			wrong.Add(1)
		}
		if args[0].smallInt() < 0 {
			return AOTRefused
		}
		entered.Add(1)
		return MakeInt(args[0].smallInt() + 1)
	}}
	passTime := &AOTFunc{Entry: func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
		now.Add(int64(100 * time.Second))
		return Py_None
	}}
	aotTestCode = func(co *PyCodeObject) *AOTFunc {
		switch co.coQualname.goString() {
		case "f":
			return f
		case "pass_time":
			return passTime
		}
		return nil
	}
	for _, n := range []int{1, 4} {
		entered.Store(0)
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Go(func() { errs[i] = runIsolatedProgram(callSitesWorkload) })
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("interpreter %d of %d: %v", i, n, err)
			}
		}
		// Each of the three runs of work calls f 4 * (50 + 2 * 300 + 300) times
		// with an argument that its compiled code takes.
		if got, calls := entered.Load(), int64(n*3*4*950); got == 0 || got == calls {
			t.Errorf("%d interpreters: %d of %d calls entered compiled code, want some and not all", n, got, calls)
		}
		if w := wrong.Load(); w != 0 {
			t.Errorf("%d interpreters: %d entries of code that the interpreter's calls take as well", n, w)
		}
	}
}

// TestExactArgs checks the number that the call of an exact Python function
// asks of a code, for each thing that keeps a call from being one, and that it
// follows the compiled function.
func TestExactArgs(t *testing.T) {
	ts := newInitializedThreadState(t)
	evalSpecializeTestModule(t, ts, `
def f0(): pass
def f3(a, b, c): pass
def posonly(a, /, b): pass
def default(a, b=1): pass
def free():
    x = 1
    def f(a): return x
    return f
free = free()
def cell(a):
    return lambda: a
def star(a, *b): pass
def dstar(a, **b): pass
def kwonly(a, *, b): pass
def gen(a): yield
async def coro(a): pass
async def agen(a): yield
`)
	main := PyImport_AddModule(ts, "__main__")
	code := func(name string) *PyCodeObject {
		return asFunction(PyObject_GetAttrString(ts, main, name)).funcCode
	}
	for name, want := range map[string]int32{
		"f0": 0, "f3": 3, "posonly": 2, "default": 2,
		"free": -1, "cell": -1, "star": -1, "dstar": -1, "kwonly": -1, "gen": -1, "coro": -1, "agen": -1,
	} {
		co := code(name)
		if co.coExactArgs != want {
			t.Errorf("%s: %d, want %d", name, co.coExactArgs, want)
		}
		co.setAOT(&AOTFunc{})
		if co.coExactArgs != want {
			t.Errorf("%s with compiled loops only: %d, want %d", name, co.coExactArgs, want)
		}
		co.setAOT(&AOTFunc{Entry: func(*ThreadState, *PyFunctionObject, []Value) Value { return AOTRefused }})
		for _, entry := range []uint8{aotEntryOn, aotEntryTimed, aotEntryOff, aotEntryTimed, aotEntryOn} {
			co.setAOTEntry(entry)
			w := int32(-1)
			if entry == aotEntryOff {
				w = want
			}
			if co.coExactArgs != w {
				t.Errorf("%s with the entry %d: %d, want %d", name, entry, co.coExactArgs, w)
			}
		}
		co.setAOT(nil)
		if co.coExactArgs != want {
			t.Errorf("%s without compiled code: %d, want %d", name, co.coExactArgs, want)
		}
	}
	// A module's code, whose locals are its globals.
	v := Py_CompileStringExFlags(ts, []byte("pass"), "m", Py_file_input, nil, 0)
	if v.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if n := asCode(v).coExactArgs; n != -1 {
		t.Errorf("a module: %d, want -1", n)
	}
}

// TestCallsAtTheEndOfTheRegisters makes calls whose window is at the end of the
// registers of the caller, in generators whose registers end where their
// allocation does. Under -race (checkptr) a pointer past that end, which a call
// without arguments needs for nothing, ends the program.
func TestCallsAtTheEndOfTheRegisters(t *testing.T) {
	checkSameAsCPython(t, `
def f():
    return 1
def one(a):
    return a
def other():
    return 2
class C:
    def m(self):
        return 3
    def __call__(self):
        return 4
o = C()
out = []
for n in range(40):
    params = ", ".join(f"a{i}=0" for i in range(n))
    for body in "yield f()", "yield one(5)", "for g in fs: yield g()", "yield o.m()", "yield o()", "yield C.m(o)", "yield f(*())", "yield one(a=6)":
        ns = {"f": f, "one": one, "fs": (f, other, o.m), "o": o, "C": C}
        exec(f"def gen({params}):\n    while 1:\n        {body}\ndef plain({params}):\n    return [x for _, x in zip(range(5), gen())]", ns)
        g = ns["gen"]()
        out.append(([next(g) for _ in range(5)], ns["plain"]()))
print(out)
`)
}
