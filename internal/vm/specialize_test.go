package vm

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

func walkTestCodeObjects(co *PyCodeObject, yield func(*PyCodeObject)) {
	yield(co)
	for _, c := range co.coConsts.ObItem {
		if PyCode_Check(c) {
			walkTestCodeObjects(asCode(c), yield)
		}
	}
}

// TestSpecializationGenericViews checks that a code object ready to run
// (codeReady) holds the specialized instructions while marshal's encoded
// view is the exact generic instruction sequence restored by the rules'
// inverses.
func TestSpecializationGenericViews(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := marshalTestCompile(t, ts, `
a = b = 0
def f(n):
    if n < 2:
        return n
    x = n + 1
    y = n - 1
    s = 'x'.upper()
    for k, v in {}.items():
        y += k
    for i, (k, v) in enumerate(zip(s, s)):
        y += i
    return fib(x) + y + len(s)
`, "<specialize>")
	objects := 0
	specialized := 0
	walkTestCodeObjects(module, func(co *PyCodeObject) {
		codeReady(nil, co)
		objects++
		generic := bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
		for i := range generic {
			if generic[i] != co.code[i] {
				specialized++
				break
			}
		}
		bc := &bytecode.Code{
			Name: co.coName.goString(), QualName: co.coQualname.goString(), Filename: co.coFilename.goString(),
			Flags: int(co.coFlags), ArgCount: co.coArgcount, PosOnlyArgCount: int(co.coPosonlyargcount),
			KwOnlyArgCount: int(co.coKwonlyargcount), FirstLineNo: int(co.coFirstlineno),
			LocalsPlusNames: make([]string, co.coNlocalsplus), LocalsPlusKinds: co.kinds(),
			NRegs: co.stacksize(), Consts: make([]bytecode.Const, len(co.coConsts.ObItem)),
			Names: make([]string, co.coNnames), Instrs: slices.Clone(co.code),
			Positions: co.positions(), Handlers: co.coExceptiontable,
		}
		if err := bytecode.ValidateSpecialized(bc, codeConstantPool(co)); err != nil {
			t.Errorf("%s: specialized code does not validate: %v", co.coQualname.goString(), err)
		}
		encoded, err := marshal_read_code(PyBytes_AS_STRING(marshal_code_bytes(co)))
		if err != nil {
			t.Errorf("%s: marshal code view does not decode: %v", co.coQualname.goString(), err)
			return
		}
		for i := range generic {
			generic[i].Cache = 0 // marshal does not write the index of the inline cache
		}
		if !slices.Equal(encoded, generic) {
			t.Errorf("%s: marshal code view is not the generalized code", co.coQualname.goString())
		}
		bc.Instrs = slices.Clone(encoded)
		if err := bytecode.Validate(bc); err != nil {
			t.Errorf("%s: marshal code view is not valid generic code: %v", co.coQualname.goString(), err)
		}
	})
	if objects < 2 {
		t.Fatalf("compiled %d code objects, want the module and its function", objects)
	}
	if specialized == 0 {
		t.Errorf("no code object was specialized")
	}
}

// TestForIterUnpackFusion checks that a for loop that unpacks each item
// into names gets InstrFlagForIterUnpack, and that a loop that keeps the
// item, or unpacks it with a starred name, does not.
func TestForIterUnpackFusion(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := marshalTestCompile(t, ts, `
def f(d):
    for k, v in d.items():
        pass
    for x in d.items():
        a, b = x
    for a, *b in d.items():
        pass
`, "<forunpack>")
	var fused, plain int
	walkTestCodeObjects(module, func(co *PyCodeObject) {
		codeReady(nil, co)
		for _, in := range co.code {
			if in.Op == bytecode.OpForIter {
				if in.Flags&bytecode.InstrFlagForIterUnpack != 0 {
					fused++
				} else {
					plain++
				}
			}
		}
	})
	if fused != 1 || plain != 2 {
		t.Errorf("for loops with the unpacking fusion: %d, without: %d; want 1 and 2", fused, plain)
	}
}

// unpackPlacements has a loop whose unpacking writes over the register of the
// item, and one behind a call with **, whose registers the compiler releases
// early (joinRuns of internal/bytecode), so that it places the item beside
// those that the unpacking writes. loop_sites.py compares both with CPython.
const unpackPlacements = `
def over(it):
    seen = 0
    for a, b in it:
        seen = 1
    return seen

def beside(it):
    dict(**dict(a=None, b=None))
    seen = 0
    for a, b in it:
        seen = 1
    return seen
`

// unpackLoop returns the index of the FOR_ITER of the one loop of co, and
// whether its unpacking writes over the register of the item.
func unpackLoop(t *testing.T, co *PyCodeObject) (pc int, over bool) {
	t.Helper()
	for pc := 0; pc+1 < len(co.code); pc++ {
		in, next := co.code[pc], co.code[pc+1]
		if in.Op.Base() == bytecode.OpForIter && next.Op == bytecode.OpUnpackSequence && next.B == in.A {
			return pc, next.A <= in.A && in.A < next.A+next.C
		}
	}
	t.Fatalf("%s has no loop that unpacks", co.coQualname.goString())
	return 0, false
}

// TestForIterUnpackPlacements checks that the compiler still places the item
// in both ways, and that the loop takes the step without the tuple in both.
func TestForIterUnpackPlacements(t *testing.T) {
	ts := newInitializedThreadState(t)
	walkTestCodeObjects(marshalTestCompile(t, ts, unpackPlacements, "<placements>"), func(co *PyCodeObject) {
		name := co.coQualname.goString()
		if name == "<module>" {
			return
		}
		codeReady(nil, co)
		pc, over := unpackLoop(t, co)
		if over != (name == "over") {
			t.Errorf("%s: the unpacking writes over the item: %v", name, over)
		}
		if co.code[pc].Flags&bytecode.InstrFlagForIterUnpack == 0 {
			t.Errorf("%s: the loop makes a tuple for each item", name)
		}
	})
}

// TestForIterUnpackItemFromMarshal runs code that the compiler does not make,
// as marshal can bring it: the body of the loop reads the register of the item
// after the unpacking. It must find a value there: None after a step that has
// made no tuple, and the item after another one.
func TestForIterUnpackItemFromMarshal(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := marshalTestCompile(t, ts, unpackPlacements, "<item>")
	walkTestCodeObjects(module, func(co *PyCodeObject) {
		if co.coQualname.goString() != "beside" {
			return
		}
		co.code = bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
		pc, over := unpackLoop(t, co)
		if over {
			t.Fatal("the item is in a register that the unpacking writes")
		}
		for i := pc + 2; i < len(co.code); i++ {
			if in := &co.code[i]; in.Op == bytecode.OpLoadInt && in.B == 1 {
				*in = bytecode.Instr{Op: bytecode.OpMove, A: in.A, B: co.code[pc].A}
				return
			}
		}
		t.Fatal("the body has no load of 1")
	})
	data := marshalTestDump(t, ts, module.value(), Py_MARSHAL_VERSION)
	globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
	for _, c := range []struct{ iter, want string }{
		{"[(1, 2), (3, 4)]", "(3, 4)"},
		{"((1, 2), (3, 4))", "(3, 4)"},
		{"{1: 2, 3: 4}.items()", "None"},
		{"enumerate([5, 6])", "None"},
		{"enumerate('ab')", "None"},
		{"zip([1, 2], (3, 4))", "None"},
		{"zip([1, 2], (3, 4), strict=True)", "None"},
		{"zip('ab', [1, 2])", "None"},
	} {
		// The code is loaded again for each kind, so its loop meets only this
		// one. The driver takes the first step and evalFast, for the kinds that
		// it knows, the others.
		loaded, msg := marshalTestLoad(ts, data)
		if loaded.IsNULL() {
			t.Fatalf("the changed code does not load: %s", msg)
		}
		if PyEval_EvalCode(ts, loaded, asDict(globals), globals).IsNULL() {
			t.Fatalf("module: %s", formatExceptionForPanic(ts))
		}
		src := "r = None\nfor _ in range(4):\n    r = repr(beside(" + c.iter + "))\n"
		if PyEval_EvalCode(ts, marshalTestCompile(t, ts, src, "<run>").value(), asDict(globals), globals).IsNULL() {
			t.Fatalf("%s: %s", c.iter, formatExceptionForPanic(ts))
		}
		if got := asStr(PyDict_GetItemString(ts, globals, "r")).goString(); got != c.want {
			t.Errorf("%s: the register of the item has %s, want %s", c.iter, got, c.want)
		}
	}
}

// unpackEnds is a loop whose registers TestForIterUnpackEndFromMarshal moves: the
// five variables become the registers of the items and of the item before the
// unpacking. The call gives the function the registers.
const unpackEnds = `
def ends(it, v, acc, call=None):
    if v is None:
        call(v, v, v, v, v, v, v, v, v, v, v, v, v, v, v, v)
    r0 = v
    r1 = v
    r2 = v
    r3 = v
    r4 = v
    try:
        for TARGETS in it:
            acc.append(v)
    except ValueError:
        pass
    return r0, r1, r2, r3, r4
`

// TestForIterUnpackEndFromMarshal runs code that the compiler does not make: what
// follows the loop, and the handler of an exception from its iterator, read the
// registers that a step writes. The step that ends the loop or raises must have
// written none of them, as the loader's check of the code says: it takes them for
// what they were before.
func TestForIterUnpackEndFromMarshal(t *testing.T) {
	ts := newInitializedThreadState(t)
	globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
	run := func(src string) {
		t.Helper()
		if PyEval_EvalCode(ts, marshalTestCompile(t, ts, src, "<run>").value(), asDict(globals), globals).IsNULL() {
			t.Fatalf("%s: %s", src, formatExceptionForPanic(ts))
		}
	}
	run(`
def bad(*items):
    yield from items
    raise ValueError
`)
	targets := []string{"a,", "a, b", "a, b, c", "a, b, c, d"}
	for _, c := range []struct {
		n          int
		iter, want string // want: the items that the loop leaves
	}{
		{1, "zip([1, 2])", "2"},
		{1, "zip([])", "-"},
		{2, "zip([1, 2], (3,))", "1 3"},
		{2, "zip([1, 2], [3])", "1 3"},
		{2, "zip((1, 2), range(1))", "1 0"},
		{2, "zip(range(5, 9), (3, 4))", "6 4"},
		{2, "zip([1], ())", "- -"},
		{2, "zip([], (1,))", "- -"},
		{2, "zip(*[iter([1, 2, 3])] * 2)", "1 2"},
		{2, "zip(*[iter([1])] * 2)", "- -"},
		{2, "zip([1, 2], (3, 4), strict=True)", "2 4"},
		{2, "zip([1, 2], (3,), strict=True)", "1 3"},
		{2, "zip([1], (), strict=True)", "- -"},
		{2, "zip([1, 2], bad(3))", "1 3"},
		{2, "zip([1, 2], bad())", "- -"},
		{3, "zip([1, 2], (3, 4), range(1))", "1 3 0"},
		{3, "zip([1, 2], (3,), range(2))", "1 3 0"},
		{3, "zip([1], (3,), ())", "- - -"},
		{3, "zip([1], (3,), [], strict=True)", "- - -"},
		{4, "zip([1, 2], (3, 4), range(2), [5])", "1 3 0 5"},
		{4, "zip([1], (3,), range(2), [])", "- - - -"},
		{2, "enumerate([5, 6])", "1 6"},
		{2, "enumerate((5, 6))", "1 6"},
		{2, "enumerate(range(5, 7))", "1 6"},
		{2, "enumerate([])", "- -"},
		{2, "enumerate(())", "- -"},
		{2, "enumerate(range(0))", "- -"},
		{2, "enumerate(bad(5))", "0 5"},
		{2, "enumerate(bad())", "- -"},
		{2, "{1: 2, 3: 4}.items()", "3 4"},
		{2, "{}.items()", "- -"},
	} {
		// The item before the unpacking is in the register of the first or of the
		// last item, or beside them.
		for _, item := range []int{0, c.n - 1, 4} {
			module := marshalTestCompile(t, ts, strings.Replace(unpackEnds, "TARGETS", targets[c.n-1], 1), "<ends>")
			walkTestCodeObjects(module, func(co *PyCodeObject) {
				if co.coQualname.goString() != "ends" {
					return
				}
				co.code = bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
				top := int32(0)
				for _, in := range co.code {
					if in.Op == bytecode.OpMove {
						top = max(top, in.A)
					}
				}
				const variables = 4 // before r0: the parameters
				base := top - 4
				pc, _ := unpackLoop(t, co)
				old := co.code[pc+1].A
				co.code[pc].A = base + int32(item)
				co.code[pc+1].A, co.code[pc+1].B = base, base+int32(item)
				moved := 0
				for i := range co.code {
					in := &co.code[i]
					if in.Op != bytecode.OpMove {
						continue
					}
					switch {
					case in.A >= variables && in.A < variables+5:
						in.A += base - variables
						moved++
					case in.B >= variables && in.B < variables+5:
						in.B += base - variables
						moved++
					case i > pc && i < pc+2+c.n && in.B >= old && in.B < old+int32(c.n):
						in.B += base - old
						moved++
					}
				}
				if moved != 10+c.n {
					t.Fatalf("%s: moved %d registers, want %d", c.iter, moved, 10+c.n)
				}
			})
			loaded, msg := marshalTestLoad(ts, marshalTestDump(t, ts, module.value(), Py_MARSHAL_VERSION))
			if loaded.IsNULL() {
				t.Fatalf("%s: the changed code does not load: %s", c.iter, msg)
			}
			if PyEval_EvalCode(ts, loaded, asDict(globals), globals).IsNULL() {
				t.Fatalf("module: %s", formatExceptionForPanic(ts))
			}
			// The item of a step that made a tuple is that tuple, of the others None.
			run(fmt.Sprintf(`
n, item, got = %d, %d, set()
for _ in range(5):
    acc = []
    r = ends(%s, "-", acc)
    got.add(" ".join(map(str, r[:n])))
    if item == 4 and (r[4] == "-") != (not acc) or not acc and set(r) != {"-"}:
        got.add("the item is %%r after %%d steps" %% (r[4], len(acc)))
got = "; ".join(sorted(got))
`, c.n, item, c.iter))
			if got := asStr(PyDict_GetItemString(ts, globals, "got")).goString(); got != c.want {
				t.Errorf("%s with the item in register %d: %s, want %s", c.iter, item, got, c.want)
			}
		}
	}
}

// TestMarshalRejectsSpecificOpcode checks end to end that a marshaled code
// object containing one of the loader's specific operations is invalid:
// pyc files carry generic instructions only.
func TestMarshalRejectsSpecificOpcode(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestCompile(t, ts, "x = a + 1000\n", "<specific>")
	data := []byte(marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION))
	codeBytes := PyBytes_AS_STRING(marshal_code_bytes(co))
	payload := bytes.Index(data, []byte(codeBytes))
	if payload < 0 {
		t.Fatal("the marshaled code bytes do not occur in the data")
	}
	generic := bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
	pc, pos, opAt := 0, 0, -1
	for pc < len(co.code) && pos < len(codeBytes) {
		start := pos
		pos += 2
		for j := 0; j < 3; j++ {
			for {
				if pos >= len(codeBytes) {
					t.Fatal("truncated instruction in the marshaled code bytes")
				}
				b := codeBytes[pos]
				pos++
				if b < 0x80 {
					break
				}
			}
		}
		if generic[pc].Op == bytecode.OpLoadConst {
			opAt = start
			break
		}
		pc++
	}
	if opAt < 0 {
		t.Fatal("no LoadConst in the test code")
	}
	data[payload+opAt] = byte(bytecode.OpAddConst)
	v := PyMarshal_ReadObjectFromString(ts, string(data))
	if !v.IsNULL() {
		t.Fatal("marshal loaded a specific operation")
	}
	msg := marshalTestError(ts)
	if !strings.Contains(msg, "specific operation in generic marshal data") {
		t.Fatalf("%s, want a specific-operation rejection", msg)
	}
}

// TestMultiplyConstFormIsApplied pins the constant-index form in compiled
// code and the exact inverse of its packed load.
func TestMultiplyConstFormIsApplied(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := marshalTestCompile(t, ts, `
def f(x):
    return x * 2
`, "<multiply-const>")
	found := 0
	walkTestCodeObjects(module, func(co *PyCodeObject) {
		codeReady(nil, co)
		for pc, in := range co.code {
			if in.Op != bytecode.OpMultiplyConst {
				continue
			}
			found++
			generic := bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
			// The form loads the small int from after the constants.
			want := bytecode.Instr{Op: bytecode.OpLoadInt, A: in.C >> 16, B: 2}
			if generic[pc] != want || !Is(co.consts[in.C&0xffff], MakeInt(2)) {
				t.Errorf("%s instruction %d: inverse is %v, want %v", co.coQualname.goString(), pc, generic[pc], want)
			}
			if pc+1 >= len(co.code) || co.code[pc+1].Op != bytecode.OpMultiply {
				t.Errorf("%s instruction %d: the generic Multiply does not follow the form", co.coQualname.goString(), pc)
			}
		}
	})
	if found == 0 {
		t.Fatal("the test function did not receive MultiplyConst")
	}
}

// TestGetItemConstFormIsApplied pins the constant-index item form and the
// exact inverse of its packed load.
func TestGetItemConstFormIsApplied(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := marshalTestCompile(t, ts, `
def f(xs):
    return xs[0]
`, "<getitem-const>")
	found := 0
	walkTestCodeObjects(module, func(co *PyCodeObject) {
		codeReady(nil, co)
		for pc, in := range co.code {
			if in.Op != bytecode.OpGetItemConst {
				continue
			}
			found++
			generic := bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
			// The form loads the small int from after the constants.
			want := bytecode.Instr{Op: bytecode.OpLoadInt, A: in.C >> 16, B: 0}
			if generic[pc] != want || !Is(co.consts[in.C&0xffff], MakeInt(0)) {
				t.Errorf("%s instruction %d: inverse is %v, want %v", co.coQualname.goString(), pc, generic[pc], want)
			}
			if pc+1 >= len(co.code) || co.code[pc+1].Op != bytecode.OpGetItem {
				t.Errorf("%s instruction %d: the generic GetItem does not follow the form", co.coQualname.goString(), pc)
			}
		}
	})
	if found == 0 {
		t.Fatal("the test function did not receive GetItemConst")
	}
}

// TestCodeQuickenedOnFirstRun checks that a code object is specialized and
// gets its inline caches when a frame first runs it, not when it is made: a
// function that has not been called keeps its generic instructions and has
// no caches, and its first call makes both.
func TestCodeQuickenedOnFirstRun(t *testing.T) {
	ts := newInitializedThreadState(t)
	evalSpecializeTestModule(t, ts, `
def quickened_later(x):
    return x * 2
`)
	globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
	fn := PyDict_GetItemString(ts, globals, "quickened_later")
	if fn.IsNULL() || !PyFunction_Check(fn) {
		t.Fatal("no function quickened_later in __main__")
	}
	co := asFunction(fn).funcCode
	if co.coInline != nil || !slices.Equal(co.code, bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))) {
		t.Fatal("the code of a function that has not run has inline caches or specialized instructions")
	}
	if res := PyObject_Vectorcall(ts, fn, []Value{MakeInt(3)}, nil); res.IsNULL() {
		t.Fatalf("call: %s", formatExceptionForPanic(ts))
	}
	if co.coInline == nil || slices.Equal(co.code, bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))) {
		t.Fatal("the first call did not specialize the code and make its inline caches")
	}
}

// evalSpecializeTestModule runs src in __main__ and returns whether it
// raised. The tests use it to inspect call instructions after execution.
func evalSpecializeTestModule(t *testing.T, ts *ThreadState, src string) {
	t.Helper()
	co := Py_CompileStringExFlags(ts, []byte(src), "<adaptive-call>", Py_file_input, nil, -1)
	if co.IsNULL() {
		t.Fatalf("compile: %s", formatExceptionForPanic(ts))
	}
	globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
	if PyEval_EvalCode(ts, co, asDict(globals), globals).IsNULL() {
		t.Fatalf("run: %s", formatExceptionForPanic(ts))
	}
}

func warmAdaptiveCallCache(t *testing.T, ts *ThreadState, callable Value, args []Value, filled func() bool) {
	t.Helper()
	for range 16 {
		if filled() {
			return
		}
		if res := PyObject_Vectorcall(ts, callable, args, nil); res.IsNULL() {
			t.Fatalf("adaptive cache warm-up: %s", formatExceptionForPanic(ts))
		}
	}
}

// TestAdaptiveSimplePythonCallIsApplied checks that execution rewrites a
// simple positional call site, while the generic and marshal views still
// show CALL.
func TestAdaptiveSimplePythonCallIsApplied(t *testing.T) {
	ts := newInitializedThreadState(t)
	src := `
def leaf(x):
    return x + 1

def caller(x):
    return leaf(x)

for i in range(8):
    caller(i)
`
	evalSpecializeTestModule(t, ts, src)
	main := PyImport_AddModule(ts, "__main__")
	callerValue := PyObject_GetAttrString(ts, main, "caller")
	if callerValue.IsNULL() {
		t.Fatalf("no caller: %s", formatExceptionForPanic(ts))
	}
	// The module's caller global is a function; use its code object directly.
	callerCode := asFunction(callerValue).funcCode
	found := -1
	for pc, in := range callerCode.code {
		if in.Op == bytecode.OpCallPySimple {
			found = pc
		}
	}
	if found < 0 {
		t.Fatal("caller did not specialize its simple positional call")
	}
	generic := bytecode.Generalize(callerCode.code, len(callerCode.coConsts.ObItem), codeConstantPool(callerCode))
	if generic[found].Op != bytecode.OpCall {
		t.Errorf("generic view at %d is %s, want Call", found, generic[found].Op)
	}
	encoded, err := marshal_read_code(PyBytes_AS_STRING(marshal_code_bytes(callerCode)))
	if err != nil {
		t.Fatalf("marshal view does not decode: %v", err)
	}
	if encoded[found].Op != bytecode.OpCall {
		t.Errorf("marshal view at %d is %s, want Call", found, encoded[found].Op)
	}
	cache := cacheAt(callerCode, found)
	warmAdaptiveCallCache(t, ts, callerValue, []Value{PyLong_FromLong(0)}, func() bool { return cache.kind == cacheCallPySimple })
	if cache.kind != cacheCallPySimple || !cache.value.isNULL() || cache.entry != 0 || cache.keep() != nil && *cache.keep() != (cacheKeep{}) {
		t.Errorf("the cache of a simple call has to hold its kind and no function: %+v", cache)
	}
	// So a sweep has nothing to drop there.
	python_sweep_all_frames(ts)
	if cache.kind != cacheCallPySimple || callerCode.code[found].Op != bytecode.OpCallPySimple {
		t.Errorf("after a sweep: %v, %+v", callerCode.code[found].Op, cache)
	}
}

// TestAdaptiveSimplePythonCallOfSeveral calls functions of several codes, each
// of which binds every argument to a parameter of its own, at one call site,
// which keeps its form. A site that was given up for another kind of callee
// gets the form back for them.
func TestAdaptiveSimplePythonCallOfSeveral(t *testing.T) {
	for _, tt := range []struct {
		name, callees string
		kind          uint8
	}{
		{"simple", "lambda x: x, lambda x: [x], lambda y: y + 1", cacheCallPySimple},
		{"others", "lambda x: x, lambda x, y=2: y, lambda y: y + 1, lambda y, z=1: y, abs", cacheCallPySimpleMegamorphic},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ts := newInitializedThreadState(t)
			evalSpecializeTestModule(t, ts, "def drive(f):\n    return f(10)\nfor i in range(8):\n    for f in "+tt.callees+":\n        drive(f)\n")
			code := asFunction(PyObject_GetAttrString(ts, PyImport_AddModule(ts, "__main__"), "drive")).funcCode
			for pc, in := range code.code {
				if in.Op.Base() == bytecode.OpCall && (in.Op != bytecode.OpCallPySimple || cacheAt(code, pc).kind != tt.kind) {
					t.Errorf("instruction %d is %v with a cache of kind %d, want kind %d", pc, in.Op, cacheAt(code, pc).kind, tt.kind)
				}
			}
		})
	}
}

// TestAdaptiveSimplePythonCallDeoptimizes alternates two functions with
// defaults of their own at one call site. The guard misses must return it to
// the generic CALL.
func TestAdaptiveSimplePythonCallDeoptimizes(t *testing.T) {
	ts := newInitializedThreadState(t)
	src := `
def left(x, y=1):
    return x + y

def right(x, y=2):
    return x + y

def drive(f):
    return f(10)

for i in range(8):
    drive(left if i % 2 == 0 else right)
`
	evalSpecializeTestModule(t, ts, src)
	main := PyImport_AddModule(ts, "__main__")
	drive := PyObject_GetAttrString(ts, main, "drive")
	if drive.IsNULL() {
		t.Fatalf("no drive: %s", formatExceptionForPanic(ts))
	}
	code := asFunction(drive).funcCode
	for pc, in := range code.code {
		if in.Op == bytecode.OpCallPySimple || in.Op == bytecode.OpCallPyGeneral {
			t.Errorf("instruction %d is still specialized", pc)
		}
		if in.Op == bytecode.OpCall && cacheAt(code, pc).kind == cacheCallPySimpleMegamorphic {
			return
		}
	}
	t.Fatal("drive did not record the megamorphic generic call")
}

// TestAdaptiveLenCallIsApplied checks that execution rewrites a stable len
// call site, while the generic and marshal views still show CALL.
func TestAdaptiveLenCallIsApplied(t *testing.T) {
	ts := newInitializedThreadState(t)
	src := `
def measure(xs):
    return len(xs)

for i in range(8):
    measure([1, 2, 3])
`
	evalSpecializeTestModule(t, ts, src)
	main := PyImport_AddModule(ts, "__main__")
	measure := PyObject_GetAttrString(ts, main, "measure")
	if measure.IsNULL() {
		t.Fatalf("no measure: %s", formatExceptionForPanic(ts))
	}
	code := asFunction(measure).funcCode
	found := -1
	for pc, in := range code.code {
		if in.Op == bytecode.OpCallLen {
			found = pc
		}
	}
	if found < 0 {
		t.Fatal("measure did not specialize its len call")
	}
	// A frame sweep may have dropped the cache's strong reference after the
	// last call of the script. Re-enter until the cache is filled: a sweep can
	// also occur during the first re-entrant call itself, so one extra call is
	// not always enough.
	cache := cacheAt(code, found)
	warmAdaptiveCallCache(t, ts, measure, []Value{PyList_New(0).value()}, func() bool {
		return cache.kind == cacheCallLen && !cache.value.isNULL()
	})
	generic := bytecode.Generalize(code.code, len(code.coConsts.ObItem), codeConstantPool(code))
	if generic[found].Op != bytecode.OpCall {
		t.Errorf("generic view at %d is %s, want Call", found, generic[found].Op)
	}
	encoded, err := marshal_read_code(PyBytes_AS_STRING(marshal_code_bytes(code)))
	if err != nil {
		t.Fatalf("marshal view does not decode: %v", err)
	}
	if encoded[found].Op != bytecode.OpCall {
		t.Errorf("marshal view at %d is %s, want Call", found, encoded[found].Op)
	}
	if cache.kind != cacheCallLen || cache.value.isNULL() {
		t.Errorf("len cache is not filled: %+v", cache)
	}
}

// TestMarshalRejectsAdaptiveCallOpcode checks end to end that a marshaled
// code object containing an adaptive call form is invalid: pyc files carry
// generic instructions only, even though execution rewrites call sites.
func TestMarshalRejectsAdaptiveCallOpcode(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestCompile(t, ts, "def f(x):\n    return x\nf(1)\n", "<specific-call>")
	data := []byte(marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION))
	codeBytes := PyBytes_AS_STRING(marshal_code_bytes(co))
	payload := bytes.Index(data, []byte(codeBytes))
	if payload < 0 {
		t.Fatal("the marshaled code bytes do not occur in the data")
	}
	generic := bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
	pc, pos, opAt := 0, 0, -1
	for pc < len(co.code) && pos < len(codeBytes) {
		start := pos
		pos += 2
		for j := 0; j < 3; j++ {
			for {
				if pos >= len(codeBytes) {
					t.Fatal("truncated instruction in the marshaled code bytes")
				}
				b := codeBytes[pos]
				pos++
				if b < 0x80 {
					break
				}
			}
		}
		if generic[pc].Op == bytecode.OpCall {
			opAt = start
			break
		}
		pc++
	}
	if opAt < 0 {
		t.Fatal("no Call in the test code")
	}
	data[payload+opAt] = byte(bytecode.OpCallPySimple)
	v := PyMarshal_ReadObjectFromString(ts, string(data))
	if !v.IsNULL() {
		t.Fatal("marshal loaded an adaptive call operation")
	}
	msg := marshalTestError(ts)
	if !strings.Contains(msg, "specific operation in generic marshal data") {
		t.Fatalf("%s, want a specific-operation rejection", msg)
	}
}

// TestAdaptiveLenCallDeoptimizes checks that replacing the callable at a
// specialized len site counts guard misses and eventually returns the site
// to the generic CALL permanently.
func TestAdaptiveLenCallDeoptimizes(t *testing.T) {
	ts := newInitializedThreadState(t)
	src := `
def measure(xs):
    return len(xs)

out = []
for i in range(8):
    out.append(measure([1, 2, 3]))

def fake(xs, extra=None):
    return 99
len = fake
for i in range(3):
    out.append(measure([1, 2, 3]))
del len
out.append(measure([1, 2, 3]))
`
	evalSpecializeTestModule(t, ts, src)
	main := PyImport_AddModule(ts, "__main__")
	out := PyObject_GetAttrString(ts, main, "out")
	if out.IsNULL() {
		t.Fatalf("no out: %s", formatExceptionForPanic(ts))
	}
	got := make([]int64, 0, PyList_GET_SIZE(asList(out)))
	for _, item := range asList(out).ObItem {
		got = append(got, PyLong_AsLongLong(ts, item))
	}
	want := []int64{3, 3, 3, 3, 3, 3, 3, 3, 99, 99, 99, 3}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	measure := PyObject_GetAttrString(ts, main, "measure")
	code := asFunction(measure).funcCode
	for pc, in := range code.code {
		if in.Op == bytecode.OpCall && cacheAt(code, pc).kind == cacheCallPySimpleMegamorphic {
			return
		}
	}
	t.Fatal("the polymorphic len call did not deoptimize to megamorphic Call")
}
