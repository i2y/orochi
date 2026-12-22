package gentest_test

// The first run of the calls of builtin functions in compiled code (the
// module cold of the corpus). The interpreter's first run of a CALL whose
// cache is empty fills the cache and then makes the call on its generic
// path; compiled code fills the cache with the same code and goes on as at
// the cache hit (aotrt.MathFill, FillO, FillFastKw), except where the
// generic call would raise RecursionError, where it stops before the fill
// (StopCRecursion, aotrt.FillRoom).

import (
	"fmt"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/vm"
)

// coldCalls returns, for each function of the module cold, the instructions
// that call a builtin function whose cache hit compiled code computes: a
// math function, abs, min, max or len.
func coldCalls(t *testing.T) map[string][]int {
	t.Helper()
	mods, reports := pickCorpus(t)
	calls := map[string][]int{}
	for i, m := range mods {
		if m.Name != "cold" {
			continue
		}
		for _, fn := range reports[i].Accepted() {
			for pc, in := range fn.Instrs {
				if c := in.Call; in.Reachable && c != nil &&
					(c.Kind == aot.CallMath || c.Kind == aot.CallBuiltin && (c.Name == "abs" || c.Name == "min" || c.Name == "max" || c.Name == "len")) {
					calls[fn.QualName] = append(calls[fn.QualName], pc)
				}
			}
		}
	}
	if len(calls) == 0 {
		t.Fatal("the module cold calls no builtin function")
	}
	return calls
}

// pyCalls is the Python dict of the calls of the functions names: the
// name of each and the list of its instructions.
func pyCalls(t *testing.T, calls map[string][]int, names []string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("{")
	for _, name := range names {
		pcs := calls[name]
		if len(pcs) == 0 {
			t.Fatalf("cold.%s calls no builtin function", name)
		}
		fmt.Fprintf(&b, "%q: [", name)
		for i, pc := range pcs {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprint(&b, pc)
		}
		b.WriteString("], ")
	}
	b.WriteString("}")
	return b.String()
}

// kindsOf shows the stop kinds that function i counted.
func kindsOf(c counts, i int) string {
	var parts []string
	for k, n := range c.kinds[i] {
		if n != 0 {
			parts = append(parts, fmt.Sprintf("%s: %d", aot.StopKind(k), n))
		}
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// coldPrelude prints the instruction and the cache of each call of CALLS
// (state).
const coldPrelude = `
import traceback
import _aotcold, cold

def states():
    for name, pcs in CALLS.items():
        for pc in pcs:
            print(name, pc, _aotcold.state(getattr(cold, name), pc))
`

// TestColdCalls checks the first run of the calls of builtin functions in
// a loop of a function that runs once: math.sin (METH_O), math.atan2 and
// math.copysign (METH_FASTCALL), abs of an int and of a float, min, max,
// floor of an int (whose generic call counts the C recursion twice), ceil
// of a float, alone and together in one loop, and len of a list and of a
// tuple (CALL_LEN). The compiled code of
// each fills the caches as the interpreter's run does and runs to its end:
// one entry, no stop. Then the instruction and the cache of each call are
// what the interpreter's run leaves there (the op, the cache's kind and
// every field that the fill sets).
func TestColdCalls(t *testing.T) {
	// The cache of len_loop's call is a CALL_LEN, which the frame sweep
	// after a collection drops (withoutCollections).
	withoutCollections(t)
	calls := coldCalls(t)
	loops := []string{"sin_loop", "atan2_loop", "copysign_loop", "abs_loop", "absf_loop", "min_loop", "max_loop", "floor_loop", "mixed_loop", "len_loop"}
	var prog strings.Builder
	fmt.Fprintf(&prog, "CALLS = %s\n%s\n", pyCalls(t, calls, loops), coldPrelude)
	for _, name := range loops {
		fmt.Fprintf(&prog, "print(%q, repr(cold.%s(1000)))\n", name, name)
	}
	prog.WriteString("states()\n")
	out, c := kernelCompare(t, prog.String())
	for _, name := range loops {
		i := funcIndex("cold." + name)
		if c.entries[i] != 1 || c.stops[i] != 0 || c.unwinds[i] != 0 {
			t.Errorf("cold.%s: %d entries, %d stops %s, %d unwinds; want 1 entry and no stop", name, c.entries[i], c.stops[i], kindsOf(c, i), c.unwinds[i])
		}
		// The interpreted run filled each cache: compiled code did too.
		op, kind := "CallNative", "cache kind=CALL_BUILTIN_"
		if name == "len_loop" {
			op, kind = "CallLen", "cache kind=CALL_LEN "
		}
		for _, pc := range calls[name] {
			prefix := fmt.Sprintf("\n%s %d %s ", name, pc, op)
			at := strings.Index(out, prefix)
			if at < 0 {
				t.Errorf("no state of the call at %d of cold.%s, %s:\n%s", pc, name, op, out)
				continue
			}
			line, _, _ := strings.Cut(out[at+1:], "\n")
			if !strings.Contains(line, kind) {
				t.Errorf("the cache of the call at %d of cold.%s is not a builtin's: %s", pc, name, line)
			}
		}
	}
}

// TestColdErrors checks a first call whose cache hit raises, or whose
// result compiled code does not compute: math.sqrt(-1.0) (METH_O) and
// math.log(0.0) (METH_FASTCALL), which raise ValueError, math.floor of a
// NaN, which raises ValueError, and abs(-2**63), whose result is past
// int64. The compiled code fills the cache and stops at the computation,
// not at the cache (StopMathError, StopIntConversion, StopIntOverflow);
// the interpreter makes the call as its hit, with the interpreter's
// result, exception and traceback, and the cache is the interpreter's.
func TestColdErrors(t *testing.T) {
	calls := coldCalls(t)
	cases := []struct {
		label, name, args string
		kind              aot.StopKind
	}{
		{"sqrt(-1.0)", "sqrt_first", "-1.0", aot.StopMathError},
		{"log(0.0)", "log_first", "0.0", aot.StopMathError},
		{"floor(nan)", "floor_first", "float('nan')", aot.StopIntConversion},
		{"abs(-2**63)", "abs_first", "-2**63", aot.StopIntOverflow},
	}
	var names []string
	for _, tc := range cases {
		names = append(names, tc.name)
	}
	var prog strings.Builder
	fmt.Fprintf(&prog, "CALLS = %s\n%s\n", pyCalls(t, calls, names), coldPrelude)
	prog.WriteString(`
results = []
def run(label, f):
    try:
        results.append((label, f(), None))
    except Exception as e:
        results.append((label, None, e))
def show(label, r, e):
    if e is not None:
        print(label, 'raises', type(e).__name__, e)
        print(''.join(traceback.format_exception(e)), end='')
    else:
        print(label, type(r).__name__, repr(r))
`)
	for _, tc := range cases {
		fmt.Fprintf(&prog, "run(%q, lambda: cold.%s(%s))\n", tc.label, tc.name, tc.args)
	}
	// The states come first: the functions of traceback are so many that the
	// interpreter drops the caches of interpreted functions, which compiled
	// ones keep (internal/vm/codecaches.go).
	prog.WriteString("states()\nfor result in results: show(*result)\n")
	out, c := kernelCompare(t, prog.String())
	aotCheckOutput(t, out, "sqrt(-1.0) raises ValueError ", "log(0.0) raises ValueError ",
		"floor(nan) raises ValueError cannot convert float NaN to integer\n", "abs(-2**63) int 9223372036854775808\n",
		`File "<dir>/cold.py", line 75, in sqrt_first`, `File "<dir>/cold.py", line 79, in log_first`)
	for _, tc := range cases {
		i := funcIndex("cold." + tc.name)
		pc := calls[tc.name][0]
		if c.entries[i] != 1 || c.stops[i] != 1 || c.kinds[i][tc.kind] != 1 || c.stopsAt[i][pc] != 1 {
			t.Errorf("cold.%s: %d entries, %d stops %s, %d at the call at %d; want 1 entry and 1 stop %s at the call",
				tc.name, c.entries[i], c.stops[i], kindsOf(c, i), c.stopsAt[i][pc], pc, tc.kind)
		}
	}
}

// coldMarks are the counts of the compiled run of kernelCompare at each
// _aotcold.mark(label).
var coldMarks = map[string]counts{}

// coldDelta returns what function i counted from the mark a to the mark b:
// entries, stops, stops with StopCRecursion and stops before instruction
// pc.
func coldDelta(t *testing.T, a, b string, i, pc int) (entries, stops, crec, at int64) {
	t.Helper()
	ca, oka := coldMarks[a]
	cb, okb := coldMarks[b]
	if !oka || !okb {
		t.Fatalf("no marks %q and %q", a, b)
	}
	return cb.entries[i] - ca.entries[i], cb.stops[i] - ca.stops[i],
		cb.kinds[i][aot.StopCRecursion] - ca.kinds[i][aot.StopCRecursion], cb.stopsAt[i][pc] - ca.stopsAt[i][pc]
}

// TestColdRecursion checks the first call of a builtin function at the
// depth of calls from Go where the interpreter's first run of the call,
// whose generic call counts the C recursion, raises RecursionError: each
// probe of the search for the limit (TestRecursionLimits's) calls a new code
// object of the function, whose cache is empty. The generic call counts
// once for abs, math.sqrt, math.floor of a float, math.atan2 and len, and
// twice for math.floor of an int (int.__floor__) and min and max (the
// comparison). At the deepest probe that returns, the compiled code fills
// the cache and runs to its end; at the next, where the interpreter's
// generic call raises, the compiled code stops before the fill, and the
// interpreter fills the cache and raises, with the interpreter's limits,
// exception and cache.
func TestColdRecursion(t *testing.T) {
	coldRecursion(t, []coldRecursionCase{
		{"abs", "abs_first", "(-5,)", "while calling a Python object"},
		{"sqrt", "sqrt_first", "(2.0,)", "while calling a Python object"},
		{"floor of a float", "floor_first", "(7.5,)", "while calling a Python object"},
		{"floor of an int", "floori_first", "(7,)", "while calling a Python object"},
		{"atan2", "atan2_first", "(1.0, 2.0)", "while calling a Python object"},
		{"min", "min_first", "(3, 4)", "in comparison"},
		{"max", "max_first", "(3.0, 4.0)", "in comparison"},
	})
}

// TestColdRecursionLen is TestColdRecursion of len, whose cache is a
// CALL_LEN, which the frame sweep after a collection drops: the probes
// allocate enough for a collection to come between the fill of the cache
// and the reading of its state in one run and not in the other, so the test
// runs with the collector off (withoutCollections), and alone, as the other
// functions' probes would allocate about a gigabyte more.
func TestColdRecursionLen(t *testing.T) {
	withoutCollections(t)
	coldRecursion(t, []coldRecursionCase{
		{"len", "len_first", "([1, 2],)", "while calling a Python object"},
	})
}

// coldRecursionCase is a function of TestColdRecursion: its label, its name
// in cold.py, its arguments, and the end of the message of the
// RecursionError that the interpreter's generic call raises.
type coldRecursionCase struct {
	label, name, args string
	err               string
}

// coldRecursion runs the probes of TestColdRecursion for cases.
func coldRecursion(t *testing.T, cases []coldRecursionCase) {
	t.Helper()
	calls := coldCalls(t)
	var names []string
	for _, tc := range cases {
		names = append(names, tc.name)
	}
	var prog strings.Builder
	fmt.Fprintf(&prog, "CALLS = %s\n%s\n", pyCalls(t, calls, names), coldPrelude)
	prog.WriteString(`
import sys, types

sys.setrecursionlimit(10**6)

def fresh(f):
    # A function of a new code object of f, which binds to f's compiled
    # code: its calls have not run.
    return types.FunctionType(f.__code__.replace(), f.__globals__, f.__name__)

def limit(label, f, args):
    pc = CALLS[f.__name__][0]
    box = [None]
    def g(n):
        if n > 0:
            return next(map(g, [n - 1]))
        if len(args) == 1:
            return next(map(box[0], [args[0]]))
        return next(map(box[0], [args[0]], [args[1]]))
    def probe(n):
        box[0] = fresh(f)
        return g(n)
    lo, hi = 0, 1
    while True:
        try:
            probe(hi)
        except RecursionError:
            break
        lo, hi = hi, hi * 2
    while hi - lo > 1:
        mid = (lo + hi) // 2
        try:
            probe(mid)
            lo = mid
        except RecursionError:
            hi = mid
    _aotcold.mark(label + ' lo')
    r = probe(lo)
    _aotcold.mark(label + ' lo done')
    print(label, 'lo', lo, repr(r), _aotcold.state(box[0], pc))
    try:
        probe(hi)
    except RecursionError as e:
        print(label, 'hi', hi, type(e).__name__, e, _aotcold.state(box[0], pc))
    _aotcold.mark(label + ' hi done')
`)
	for _, tc := range cases {
		fmt.Fprintf(&prog, "limit(%q, cold.%s, %s)\n", tc.label, tc.name, tc.args)
	}
	coldMarks = map[string]counts{}
	out, c := kernelCompare(t, prog.String())
	for _, tc := range cases {
		op := "CallNative"
		if tc.name == "len_first" {
			op = "CallLen"
		}
		aotCheckOutput(t, out, fmt.Sprintf(" RecursionError maximum recursion depth exceeded %s %s ", tc.err, op))
		i := funcIndex("cold." + tc.name)
		pc := calls[tc.name][0]
		if e, s, _, _ := coldDelta(t, tc.label+" lo", tc.label+" lo done", i, pc); e != 1 || s != 0 {
			t.Errorf("%s: at the deepest probe that returns, cold.%s had %d entries and %d stops; want 1 entry and no stop: %s",
				tc.label, tc.name, e, s, kindsOf(c, i))
		}
		if e, s, crec, at := coldDelta(t, tc.label+" lo done", tc.label+" hi done", i, pc); e != 1 || s != 1 || crec != 1 || at != 1 {
			t.Errorf("%s: at the probe that raises, cold.%s had %d entries, %d stops, %d with %s, %d at the call at %d; want 1 entry and 1 stop %s at the call: %s",
				tc.label, tc.name, e, s, crec, aot.StopCRecursion, at, pc, aot.StopCRecursion, kindsOf(c, i))
		}
		if n := c.kinds[i][aot.StopCallCache]; n != 0 {
			t.Errorf("cold.%s stopped %d times with %s: %s", tc.name, n, aot.StopCallCache, kindsOf(c, i))
		}
	}
}

// coldState is _aotcold.state(f, pc), vm.AOTInstrState: the instruction pc
// of the code of the function f and its cache.
func coldState(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	if len(args) != 2 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "state(f, pc)")
		return vm.NULL
	}
	pc := vm.PyLong_AsLong(ts, args[1])
	if vm.PyErr_Occurred(ts) != nil {
		return vm.NULL
	}
	s, ok := vm.AOTInstrState(args[0], int(pc))
	if !ok {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "state(f, pc): no instruction pc of a function f")
		return vm.NULL
	}
	if framestress {
		s = sweptLen(s)
	}
	return vm.PyUnicode_FromString(s)
}

// sweptLen is the state s of a CALL_LEN in the framestress build, where the
// frame sweep that runs before every eighth call drops the cache that
// fillLenCallCache registers for it. The count of calls differs between the
// interpreted run and the compiled one, whose compiled calls do not count,
// so a sweep may come before the state is read in one run and not in the
// other: the cache, filled or swept, is shown as one state.
func sweptLen(s string) string {
	op, cache, ok := strings.Cut(s, "; cache kind=")
	if !ok || !strings.Contains(op, " CallLen ") && !strings.HasPrefix(op, "CallLen ") {
		return s
	}
	if strings.HasPrefix(cache, "CALL_LEN ") || strings.HasPrefix(cache, "empty ") {
		return op + "; cache kind=CALL_LEN (or swept by the framestress build)"
	}
	return s
}

// coldMark is _aotcold.mark(label): in the compiled run of kernelCompare it
// records the counts as coldMarks[label]; in the interpreted run it does
// nothing.
func coldMark(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	if len(args) != 1 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "mark(label)")
		return vm.NULL
	}
	if compiledRun.Load() {
		label, _ := vm.PyUnicode_AsGoString(args[0])
		coldMarks[label] = snapshot()
	}
	return vm.Py_None
}

func init() {
	def := &vm.PyModuleDef{
		MName: "_aotcold",
		MMethods: []vm.PyMethodDef{
			{MlName: "state", MlMeth: coldState, MlFlags: vm.METH_FASTCALL},
			{MlName: "mark", MlMeth: coldMark, MlFlags: vm.METH_FASTCALL},
		},
	}
	vm.PyImport_AppendInittab("_aotcold", func(ts *vm.ThreadState) vm.Value {
		return vm.PyModule_FromDef(ts, def)
	})
}
