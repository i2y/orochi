package vm

import (
	"bytes"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// Differential tests of the sys module (sysmodule.go) and of the standard
// streams (stdio.go): the interpreter is set up as the start-up sets up
// `python3 -P -s -B -c ...` with PYTHONHASHSEED=0, which is how runCPython
// runs CPython, and the values and errors are compared with CPython's.
// They call sys from Go: orochi cannot run Python source until the
// compiler is wired in.

// sysTestState is an interpreter with a sys module, and the buffers that
// its sys.stdout, its sys.stderr and the run's standard error (C's
// stderr) write to.
type sysTestState struct {
	ts      *ThreadState
	stdout  *bytes.Buffer
	stderr  *bytes.Buffer
	cStderr *bytes.Buffer
}

// newSysTestState returns an interpreter configured as CPython is when
// runCPython runs it, with sys made by _PySys_Create and
// _PySys_UpdateConfig, the builtins module, and sys.stdout and sys.stderr
// streams of stdio.go over buffers.
func newSysTestState(t *testing.T) *sysTestState {
	t.Helper()
	// The UTF-8 mode and the error handler of the standard streams follow
	// the locale.
	cpy := strings.Fields(runCPython(t, "import sys; print(sys.flags.utf8_mode, sys.stdout.errors)"))
	if len(cpy) != 2 {
		t.Fatalf("CPython printed %q", cpy)
	}
	utf8Mode, err := strconv.Atoi(cpy[0])
	if err != nil {
		t.Fatal(err)
	}
	stdioErrors := cpy[1]

	ts := newTestThreadState(t)
	st := &sysTestState{ts: ts, stdout: new(bytes.Buffer), stderr: new(bytes.Buffer), cStderr: new(bytes.Buffer)}
	config := &ts.interp.config.PyConfig
	PyConfig_InitPythonConfig(config)
	runtime := new(_PyRuntimeState)
	if status := _PyRuntimeState_Init(runtime, strings.NewReader(""), new(bytes.Buffer), st.cStderr, nil); _PyStatus_EXCEPTION(status) {
		t.Fatal(status.ErrMsg)
	}
	runtime.preconfig.Utf8Mode = utf8Mode
	ts.interp.config.runtime = runtime
	// What the configuration of -P -s -B -c with PYTHONHASHSEED=0 is
	// once read.
	config.SafePath = 1          // -P
	config.UserSiteDirectory = 0 // -s
	config.WriteBytecode = 0     // -B
	config.UseHashSeed = 1       // PYTHONHASHSEED=0
	config.HashSeed = 0
	config.DevMode = 0
	config.IntMaxStrDigits = defaultMaxStrDigits
	config.Argv = []string{"-c"}
	platlibdir := "lib"
	config.Platlibdir = &platlibdir

	var sysmod Value
	if status := _PySys_Create(ts, &sysmod); _PyStatus_EXCEPTION(status) {
		t.Fatalf("_PySys_Create: %s %s", status.ErrMsg, formatExceptionForPanic(ts))
	}
	if _PySys_UpdateConfig(ts) < 0 {
		t.Fatalf("_PySys_UpdateConfig: %s", formatExceptionForPanic(ts))
	}
	bimod := mustOK(t, ts, _PyBuiltin_Init(ts))
	if _PyImport_SetModuleString(ts, "builtins", bimod) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	ts.interp.builtins = asDict(mustOK(t, ts, PyModule_GetDict(ts, bimod)))
	if _PyWarnings_InitState(ts) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}

	nl := "\n"
	for _, s := range []struct {
		name   string
		stream Value
	}{
		{"stdout", newStdioTextStream(ts, nil, st.stdout, "<stdout>", "utf-8", stdioErrors, &nl, false, false)},
		{"stderr", newStdioTextStream(ts, nil, st.stderr, "<stderr>", "utf-8", "backslashreplace", &nl, true, false)},
	} {
		mustOK(t, ts, s.stream)
		// create_stdio sets the mode of the stream.
		if PyObject_SetAttrString(ts, s.stream, "mode", ustr("w")) < 0 ||
			PySys_SetObject(ts, s.name, s.stream) < 0 ||
			PySys_SetObject(ts, "__"+s.name+"__", s.stream) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
	}
	return st
}

// flush flushes sys.stdout and sys.stderr.
func (st *sysTestState) flush(t *testing.T) {
	t.Helper()
	for _, name := range []string{"stdout", "stderr"} {
		var f Value
		if _PySys_GetOptionalAttrString(st.ts, name, &f) < 0 {
			t.Fatal(formatExceptionForPanic(st.ts))
		}
		if !f.IsNULL() && !Is(f, Py_None) && _PyFile_Flush(st.ts, f) < 0 {
			t.Fatal(formatExceptionForPanic(st.ts))
		}
	}
}

// builtin returns the builtin name.
func (st *sysTestState) builtin(t *testing.T, name string) Value {
	t.Helper()
	v := PyDict_GetItemString(st.ts, st.ts.interp.builtins.value(), name)
	if v.IsNULL() {
		t.Fatalf("no builtin %s", name)
	}
	return v
}

// call calls callable(*args).
func (st *sysTestState) call(t *testing.T, callable Value, args ...Value) Value {
	t.Helper()
	return mustOK(t, st.ts, PyObject_Vectorcall(st.ts, callable, args, nil))
}

// sysAttr returns sys.name.
func sysAttr(t *testing.T, ts *ThreadState, name string) Value {
	t.Helper()
	return mustOK(t, ts, _PySys_GetRequiredAttrString(ts, name))
}

// sysCall calls sys.name(*args); kwnames names the last arguments.
func sysCall(ts *ThreadState, name string, args []Value, kwnames ...string) Value {
	fn := _PySys_GetRequiredAttrString(ts, name)
	if fn.IsNULL() {
		return NULL
	}
	return callKw(ts, fn, args, kwnames...)
}

// callKw calls fn(*args); kwnames names the last arguments.
func callKw(ts *ThreadState, fn Value, args []Value, kwnames ...string) Value {
	var kw *TupleObject
	if len(kwnames) > 0 {
		items := make([]Value, len(kwnames))
		for i, k := range kwnames {
			items[i] = ustr(k)
		}
		kw = _PyTuple_FromArray(items)
	}
	return PyObject_Vectorcall(ts, fn, args, kw)
}

// callMethod calls self.name(*args); kwnames names the last arguments.
func callMethod(ts *ThreadState, self Value, name string, args []Value, kwnames ...string) Value {
	if self.IsNULL() {
		return NULL
	}
	fn := PyObject_GetAttrString(ts, self, name)
	if fn.IsNULL() {
		return NULL
	}
	return callKw(ts, fn, args, kwnames...)
}

// attrOf returns o.name, or NULL when o is NULL.
func attrOf(ts *ThreadState, o Value, name string) Value {
	if o.IsNULL() {
		return NULL
	}
	return PyObject_GetAttrString(ts, o, name)
}

// resultLine returns what cpythonResultLines prints for a result: repr(v),
// or the name of the type of the exception raised and repr of its args.
func resultLine(t *testing.T, ts *ThreadState, v Value) string {
	t.Helper()
	if v.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			t.Fatal("NULL without an exception")
		}
		args := mustOK(t, ts, PyObject_GetAttrString(ts, exc, "args"))
		return _PyType_Name(Py_TYPE(exc)) + " " + reprOf(t, ts, args)
	}
	if PyErr_Occurred(ts) != nil {
		t.Fatalf("a result with an exception set: %s", formatExceptionForPanic(ts))
	}
	return reprOf(t, ts, v)
}

// cpythonResultLines runs setup and then evaluates the Python expressions
// exprs with CPython, and returns, for each, the line resultLine gives for
// its result.
func cpythonResultLines(t *testing.T, setup string, exprs []string) []string {
	t.Helper()
	return cpythonResultLinesRun(t, setup, exprs, runCPython)
}

// cpythonResultLinesRun is cpythonResultLines with the oracle oracle.
func cpythonResultLinesRun(t *testing.T, setup string, exprs []string, oracle func(testing.TB, string) string) []string {
	t.Helper()
	var src strings.Builder
	src.WriteString("import sys\n" + setup + "\n")
	for _, e := range exprs {
		src.WriteString("try:\n    print(repr(" + e + "))\n" +
			"except BaseException as e:\n    print(type(e).__name__, repr(e.args))\n")
	}
	out := oracle(t, src.String())
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != len(exprs) {
		t.Fatalf("CPython printed %d lines for %d expressions:\n%s", len(lines), len(exprs), out)
	}
	return lines
}

// exprCase is a Python expression and the Go code that evaluates it with
// orochi.
type exprCase struct {
	py   string
	eval func() Value
}

// compareWithCPython evaluates each case with orochi and with CPython
// (after setup) and reports those whose results differ.
func compareWithCPython(t *testing.T, ts *ThreadState, setup string, cases []exprCase) {
	t.Helper()
	compareWithCPythonRun(t, ts, setup, cases, runCPython)
}

// compareWithCPythonRun is compareWithCPython with the oracle oracle.
func compareWithCPythonRun(t *testing.T, ts *ThreadState, setup string, cases []exprCase, oracle func(testing.TB, string) string) {
	t.Helper()
	exprs := make([]string, len(cases))
	for i, c := range cases {
		exprs[i] = c.py
	}
	want := cpythonResultLinesRun(t, setup, exprs, oracle)
	for i, c := range cases {
		if got := resultLine(t, ts, c.eval()); got != want[i] {
			t.Errorf("%s:\n got  %s\n want %s", c.py, got, want[i])
		}
	}
}

// ustr returns the str s.
func ustr(s string) Value { return PyUnicode_FromString(s) }

// TestSysAttributes compares the attributes and functions of sys that do
// not depend on the platform or the installation with CPython's.
func TestSysAttributes(t *testing.T) {
	st := newSysTestState(t)
	ts := st.ts
	attr := func(name string) func() Value {
		return func() Value { return _PySys_GetRequiredAttrString(ts, name) }
	}
	call := func(name string, args ...Value) func() Value {
		return func() Value { return sysCall(ts, name, args) }
	}
	get := func(v func() Value, name string) func() Value {
		return func() Value { return attrOf(ts, v(), name) }
	}
	typeOf := func(v func() Value) func() Value {
		return func() Value {
			o := v()
			if o.IsNULL() {
				return NULL
			}
			return typeValue(Py_TYPE(o))
		}
	}
	same := func(a, b func() Value) func() Value {
		return func() Value {
			x, y := a(), b()
			if x.IsNULL() || y.IsNULL() {
				return NULL
			}
			return PyBool_FromLong(Is(x, y))
		}
	}
	sysmod := func() Value { return PyImport_GetModule(ts, ustr("sys")) }
	item := func(v func() Value, key string) func() Value {
		return func() Value {
			o := v()
			if o.IsNULL() {
				return NULL
			}
			return PyObject_GetItem(ts, o, ustr(key))
		}
	}
	jit := func(name string) func() Value {
		return func() Value { return callMethod(ts, _PySys_GetRequiredAttrString(ts, "_jit"), name, nil) }
	}
	compareWithCPython(t, ts, "", []exprCase{
		{"sys.version_info", attr("version_info")},
		{"sys.hexversion", attr("hexversion")},
		{"sys.api_version", attr("api_version")},
		{"sys.maxsize", attr("maxsize")},
		{"sys.maxunicode", attr("maxunicode")},
		{"sys.byteorder", attr("byteorder")},
		{"sys.float_info", attr("float_info")},
		{"sys.int_info", attr("int_info")},
		{"sys.hash_info", attr("hash_info")},
		{"sys.thread_info", attr("thread_info")},
		{"sys.flags", attr("flags")},
		{"sys.float_repr_style", attr("float_repr_style")},
		{"sys.abiflags", attr("abiflags")},
		{"sys.copyright", attr("copyright")},
		{"sys.platlibdir", attr("platlibdir")},
		{"sys.argv", attr("argv")},
		{"sys.warnoptions", attr("warnoptions")},
		{"sys._xoptions", attr("_xoptions")},
		{"sys.dont_write_bytecode", attr("dont_write_bytecode")},
		{"sys.pycache_prefix", attr("pycache_prefix")},
		{"type(sys.path_hooks)", typeOf(attr("path_hooks"))},
		{"type(sys.path_importer_cache)", typeOf(attr("path_importer_cache"))},
		{"type(sys.meta_path)", typeOf(attr("meta_path"))},
		{"type(sys.modules)", typeOf(attr("modules"))},
		{"sys.implementation.version", get(attr("implementation"), "version")},
		{"sys.implementation.hexversion", get(attr("implementation"), "hexversion")},
		{"sys.implementation.supports_isolated_interpreters", get(attr("implementation"), "supports_isolated_interpreters")},
		{"type(sys.implementation)", typeOf(attr("implementation"))},
		{"sys.getdefaultencoding()", call("getdefaultencoding")},
		{"sys.getfilesystemencoding()", call("getfilesystemencoding")},
		{"sys.getfilesystemencodeerrors()", call("getfilesystemencodeerrors")},
		{"sys.getrecursionlimit()", call("getrecursionlimit")},
		{"sys.get_int_max_str_digits()", call("get_int_max_str_digits")},
		{"sys.getswitchinterval()", call("getswitchinterval")},
		{"sys.get_asyncgen_hooks()", call("get_asyncgen_hooks")},
		{"sys.get_coroutine_origin_tracking_depth()", call("get_coroutine_origin_tracking_depth")},
		{"sys.exception()", call("exception")},
		{"sys.exc_info()", call("exc_info")},
		{"sys.is_finalizing()", call("is_finalizing")},
		{"sys._is_gil_enabled()", call("_is_gil_enabled")},
		{"sys.gettrace()", call("gettrace")},
		{"sys.getprofile()", call("getprofile")},
		{"sys._get_cpu_count_config()", call("_get_cpu_count_config")},
		{"sys.intern('abc')", call("intern", ustr("abc"))},
		{"sys._is_interned(sys.intern('xyzxyz'))", func() Value {
			return sysCall(ts, "_is_interned", []Value{sysCall(ts, "intern", []Value{ustr("xyzxyz")})})
		}},
		{"sys.flags.n_sequence_fields", get(attr("flags"), "n_sequence_fields")},
		{"sys.flags.gil", get(attr("flags"), "gil")},
		{"sys.flags.thread_inherit_context", get(attr("flags"), "thread_inherit_context")},
		{"sys.flags.context_aware_warnings", get(attr("flags"), "context_aware_warnings")},
		{"sys.version_info.n_fields", get(attr("version_info"), "n_fields")},
		{"type(sys.flags).__name__", get(typeOf(attr("flags")), "__name__")},
		{"type(sys.flags).__module__", get(typeOf(attr("flags")), "__module__")},
		{"type(sys.version_info).__qualname__", get(typeOf(attr("version_info")), "__qualname__")},
		{"type(sys.hash_info).__name__", get(typeOf(attr("hash_info")), "__name__")},
		{"type(sys.int_info).__module__", get(typeOf(attr("int_info")), "__module__")},
		{"type(sys.thread_info).__name__", get(typeOf(attr("thread_info")), "__name__")},
		{"type(sys.get_asyncgen_hooks()).__name__", get(typeOf(call("get_asyncgen_hooks")), "__name__")},
		{"type(sys.get_asyncgen_hooks()).__module__", get(typeOf(call("get_asyncgen_hooks")), "__module__")},
		{"sys.float_info.__doc__", get(attr("float_info"), "__doc__")},
		{"sys.flags.__doc__", get(attr("flags"), "__doc__")},
		{"sys.hash_info.__doc__", get(attr("hash_info"), "__doc__")},
		{"sys.exit.__doc__", get(attr("exit"), "__doc__")},
		{"sys.intern.__text_signature__", get(attr("intern"), "__text_signature__")},
		{"sys.getsizeof.__doc__", get(attr("getsizeof"), "__doc__")},
		{"sys.audit.__doc__", get(attr("audit"), "__doc__")},
		{"sys.__doc__", get(sysmod, "__doc__")},
		{"sys.__name__", get(sysmod, "__name__")},
		{"sys.modules['sys'] is sys", same(item(attr("modules"), "sys"), sysmod)},
		{"sys.__displayhook__ is sys.displayhook", same(attr("__displayhook__"), attr("displayhook"))},
		{"sys.__excepthook__ is sys.excepthook", same(attr("__excepthook__"), attr("excepthook"))},
		{"sys.__unraisablehook__ is sys.unraisablehook", same(attr("__unraisablehook__"), attr("unraisablehook"))},
		{"sys.__breakpointhook__ is sys.breakpointhook", same(attr("__breakpointhook__"), attr("breakpointhook"))},
		{"sys._jit.is_available()", jit("is_available")},
		{"sys._jit.is_enabled()", jit("is_enabled")},
		{"sys._jit.is_active()", jit("is_active")},
		{"sys._jit.__name__", get(attr("_jit"), "__name__")},
		{"sys.modules['sys._jit'] is sys._jit", same(item(attr("modules"), "sys._jit"), attr("_jit"))},
	})

	// 3.15 counts lazy_imports in sys.flags.n_fields (PEP 810); the rest
	// of the flags is as above.
	compareWithCPython(t, ts, "", []exprCase{
		{"sys.flags.n_fields", get(attr("flags"), "n_fields")},
	})
}

// TestSysModuleNames checks sys.stdlib_module_names against CPython's and
// sys.builtin_module_names against what list_builtin_module_names
// promises: the names of PyImport_Inittab but for the private modules, with sys and
// builtins, sorted.
func TestSysModuleNames(t *testing.T) {
	st := newSysTestState(t)
	ts := st.ts
	names := sysAttr(t, ts, "stdlib_module_names")
	if !PyFrozenSet_CheckExact(names) {
		t.Fatalf("sys.stdlib_module_names is a %s", Py_TYPE(names).TpName)
	}
	sorted := st.call(t, st.builtin(t, "sorted"), names)
	want := strings.TrimSpace(runCPython(t, "import sys; print(sorted(sys.stdlib_module_names))"))
	if got := reprOf(t, ts, sorted); got != want {
		t.Errorf("sys.stdlib_module_names differs:\n got  %s\n want %s", got, want)
	}

	builtins := sysAttr(t, ts, "builtin_module_names")
	if !PyTuple_CheckExact(builtins) {
		t.Fatalf("sys.builtin_module_names is a %s", Py_TYPE(builtins).TpName)
	}
	var got []string
	have := map[string]bool{}
	for _, item := range asTuple(builtins).ObItem {
		got = append(got, asStr(item).goString())
		have[asStr(item).goString()] = true
	}
	if !sort.StringsAreSorted(got) {
		t.Errorf("sys.builtin_module_names is not sorted: %v", got)
	}
	expected := map[string]bool{"sys": true, "builtins": true}
	for _, inittab := range PyImport_Inittab {
		if !inittab.private {
			expected[inittab.name] = true
		}
	}
	for name := range expected {
		if !have[name] {
			t.Errorf("sys.builtin_module_names lacks %s: %v", name, got)
		}
		delete(have, name)
	}
	if len(have) > 0 {
		t.Errorf("sys.builtin_module_names has names not in PyImport_Inittab: %v", have)
	}
}

// TestSysErrors compares the results and errors of the functions of sys
// with CPython's.
func TestSysErrors(t *testing.T) {
	st := newSysTestState(t)
	ts := st.ts
	call := func(name string, args ...Value) func() Value {
		return func() Value { return sysCall(ts, name, args) }
	}
	callKwArgs := func(name string, args []Value, kwnames ...string) func() Value {
		return func() Value { return sysCall(ts, name, args, kwnames...) }
	}
	// callAttr calls sys.<name>(*args), reading the attribute as Python
	// code does (sysCall's reads a required attribute, which says "lost").
	callAttr := func(name string, args ...Value) Value {
		fn := attrOf(ts, PyImport_ImportModule(ts, "sys"), name)
		if fn.IsNULL() {
			return NULL
		}
		return callKw(ts, fn, args)
	}
	big70 := PyLong_FromBig(new(big.Int).Lsh(big.NewInt(1), 70))
	rangeOf := func(n int64) Value { return st.call(t, typeValue(&PyRange_Type), MakeInt(n)) }
	compareWithCPython(t, ts, "import warnings; warnings.simplefilter('ignore')", []exprCase{
		{"type(sys.flags)()", func() Value { return PyObject_CallNoArgs(ts, typeValue(&FlagsType)) }},
		{"type(sys.version_info)()", func() Value { return PyObject_CallNoArgs(ts, typeValue(&VersionInfoType)) }},
		{"type(sys.hash_info)()", func() Value { return PyObject_CallNoArgs(ts, typeValue(&Hash_InfoType)) }},
		{"type(sys.hash_info)(range(9))", func() Value { return PyObject_CallOneArg(ts, typeValue(&Hash_InfoType), rangeOf(9)) }},
		{"sys.setrecursionlimit(0)", call("setrecursionlimit", MakeInt(0))},
		{"sys.setrecursionlimit(2**70)", call("setrecursionlimit", big70)},
		{"sys.setrecursionlimit(1.5)", call("setrecursionlimit", MakeFloat(1.5))},
		{"sys.setrecursionlimit(500)", call("setrecursionlimit", MakeInt(500))},
		{"sys.getrecursionlimit()", call("getrecursionlimit")},
		{"sys.setrecursionlimit(1000)", call("setrecursionlimit", MakeInt(1000))},
		{"sys.set_int_max_str_digits(1)", call("set_int_max_str_digits", MakeInt(1))},
		{"sys.set_int_max_str_digits(maxdigits=-5)", callKwArgs("set_int_max_str_digits", []Value{MakeInt(-5)}, "maxdigits")},
		{"sys.set_int_max_str_digits(maxdigits=700)", callKwArgs("set_int_max_str_digits", []Value{MakeInt(700)}, "maxdigits")},
		{"(sys.get_int_max_str_digits(), sys.flags.int_max_str_digits)", func() Value {
			return PyTuple_Pack(sysCall(ts, "get_int_max_str_digits", nil), attrOf(ts, _PySys_GetRequiredAttrString(ts, "flags"), "int_max_str_digits"))
		}},
		{"sys.set_int_max_str_digits(0)", call("set_int_max_str_digits", MakeInt(0))},
		{"sys.get_int_max_str_digits()", call("get_int_max_str_digits")},
		{"sys.intern(1)", call("intern", MakeInt(1))},
		{"sys.intern()", call("intern")},
		{"sys.setswitchinterval(0)", call("setswitchinterval", MakeInt(0))},
		{"sys.setswitchinterval('x')", call("setswitchinterval", ustr("x"))},
		{"sys.setswitchinterval(0.25)", call("setswitchinterval", MakeFloat(0.25))},
		{"sys.getswitchinterval()", call("getswitchinterval")},
		{"sys.set_coroutine_origin_tracking_depth(-1)", call("set_coroutine_origin_tracking_depth", MakeInt(-1))},
		{"sys.set_coroutine_origin_tracking_depth(depth=7)", callKwArgs("set_coroutine_origin_tracking_depth", []Value{MakeInt(7)}, "depth")},
		{"sys.get_coroutine_origin_tracking_depth()", call("get_coroutine_origin_tracking_depth")},
		{"sys.set_asyncgen_hooks(1)", call("set_asyncgen_hooks", MakeInt(1))},
		{"sys.set_asyncgen_hooks(None, 2)", call("set_asyncgen_hooks", Py_None, MakeInt(2))},
		{"sys.set_asyncgen_hooks(len, finalizer=repr)", func() Value {
			return sysCall(ts, "set_asyncgen_hooks", []Value{st.builtin(t, "len"), st.builtin(t, "repr")}, "finalizer")
		}},
		{"sys.get_asyncgen_hooks()", call("get_asyncgen_hooks")},
		{"sys.set_asyncgen_hooks(finalizer=None)", callKwArgs("set_asyncgen_hooks", []Value{Py_None}, "finalizer")},
		{"sys.get_asyncgen_hooks()", call("get_asyncgen_hooks")},
		{"sys.set_asyncgen_hooks(None, None)", call("set_asyncgen_hooks", Py_None, Py_None)},
		{"sys.get_asyncgen_hooks()", call("get_asyncgen_hooks")},
		{"sys.exit(3)", call("exit", MakeInt(3))},
		{"sys.exit()", call("exit")},
		{"sys.exit('msg')", call("exit", ustr("msg"))},
		{"sys.exit(1, 2)", call("exit", MakeInt(1), MakeInt(2))},
		{"sys.audit(1)", call("audit", MakeInt(1))},
		{"sys.audit()", call("audit")},
		{"sys.audit('x', 1, 2)", call("audit", ustr("x"), MakeInt(1), MakeInt(2))},
		{"sys.getsizeof()", call("getsizeof")},
		{"sys.getsizeof(1, 2, 3)", call("getsizeof", MakeInt(1), MakeInt(2), MakeInt(3))},
		{"sys.excepthook(1, 2)", call("excepthook", MakeInt(1), MakeInt(2))},
		{"sys.unraisablehook(1)", call("unraisablehook", MakeInt(1))},
		{"sys.displayhook()", call("displayhook")},
		{"sys.displayhook(None)", call("displayhook", Py_None)},
		// 3.15 has no sys._clear_type_descriptors: the attribute access fails.
		{"sys._clear_type_descriptors(int)", func() Value {
			return callAttr("_clear_type_descriptors", typeValue(&PyLong_Type))
		}},
		{"sys._clear_type_descriptors(1)", func() Value {
			return callAttr("_clear_type_descriptors", MakeInt(1))
		}},
		{"sys._getframemodulename(depth='x')", callKwArgs("_getframemodulename", []Value{ustr("x")}, "depth")},
		{"sys._getframemodulename(1, 2)", call("_getframemodulename", MakeInt(1), MakeInt(2))},
		{"sys.exc_info(1)", call("exc_info", MakeInt(1))},
		{"sys.call_tracing(len, [1])", func() Value {
			return sysCall(ts, "call_tracing", []Value{st.builtin(t, "len"), PyList_New(0).value()})
		}},
		{"sys.call_tracing(len, ('ab',))", func() Value {
			return sysCall(ts, "call_tracing", []Value{st.builtin(t, "len"), PyTuple_Pack(ustr("ab"))})
		}},
		{"sys._getframe('x')", call("_getframe", ustr("x"))},
		{"sys.settrace(None)", call("settrace", Py_None)},
		{"sys.setprofile(None)", call("setprofile", Py_None)},
		{"sys.settrace(len)", func() Value { return sysCall(ts, "settrace", []Value{st.builtin(t, "len")}) }},
		{"sys.gettrace()", call("gettrace")},
		{"sys.settrace(None)", call("settrace", Py_None)},
		{"sys.getrefcount(None)", call("getrefcount", Py_None)},
		{"sys.getrefcount(256)", call("getrefcount", MakeInt(256))},
		{"sys.getrefcount(-5)", call("getrefcount", MakeInt(-5))},
		{"sys.getrefcount(())", call("getrefcount", emptyTuple.value())},
		{"sys.getrefcount(int)", call("getrefcount", typeValue(&PyLong_Type))},
		{"sys.getrefcount()", call("getrefcount")},
		{"sys._clear_type_cache()", call("_clear_type_cache")},
		{"sys._clear_internal_caches()", call("_clear_internal_caches")},
		{"sys.getdefaultencoding(1)", call("getdefaultencoding", MakeInt(1))},
	})

	// The size of an int is longobject.go's int.__sizeof__; this only
	// checks that the default is not returned for an object that has
	// a size.
	if got := resultLine(t, ts, sysCall(ts, "getsizeof", []Value{MakeInt(1), ustr("dflt")})); got == "'dflt'" {
		t.Errorf("sys.getsizeof(1, 'dflt') = %s", got)
	}
}

// TestSysAudit checks sys.addaudithook and sys.audit: the hooks see the
// events with their arguments in tuples, adding a hook is itself
// audited, and a hook that raises stops the event.
func TestSysAudit(t *testing.T) {
	st := newSysTestState(t)
	ts := st.ts
	events := PyList_New(0).value()
	keep := map[string]bool{"my.event": true, "other": true, "sys.addaudithook": true}
	collect := PyCFunction_NewEx(&PyMethodDef{
		MlName: "collect",
		MlMeth: methFastcall(func(ts *ThreadState, self Value, args []Value) Value {
			if len(args) > 0 && PyUnicode_Check(args[0]) && keep[asStr(args[0]).goString()] {
				if PyList_Append(ts, self, _PyTuple_FromArray(args).value()) < 0 {
					return NULL
				}
			}
			return Py_None
		}),
		MlFlags: METH_FASTCALL,
	}, events, NULL)
	mustOK(t, ts, collect)
	mustOK(t, ts, sysCall(ts, "addaudithook", []Value{collect}))
	mustOK(t, ts, sysCall(ts, "audit", []Value{ustr("my.event"), MakeInt(1), ustr("two")}))
	mustOK(t, ts, sysCall(ts, "audit", []Value{ustr("other")}))
	mustOK(t, ts, sysCall(ts, "addaudithook", []Value{collect}))
	want := strings.TrimSpace(runCPython(t, `import sys
events = []
def collect(*a):
    if a[0] in ('my.event', 'other', 'sys.addaudithook'):
        events.append(a)
sys.addaudithook(collect)
sys.audit('my.event', 1, 'two')
sys.audit('other')
sys.addaudithook(collect)
print(repr(events))`))
	if got := reprOf(t, ts, events); got != want {
		t.Errorf("audit events:\n got  %s\n want %s", got, want)
	}

	// A hook that raises stops the event, and the exception propagates
	// from sys.audit; a RuntimeError of sys.addaudithook's own event
	// stops the adding silently (as CPython's test_audit checks).
	st2 := newSysTestState(t)
	ts2 := st2.ts
	hook := PyCFunction_NewEx(&PyMethodDef{
		MlName: "failing",
		MlMeth: methFastcall(func(ts *ThreadState, self Value, args []Value) Value {
			if len(args) > 0 && PyUnicode_Check(args[0]) {
				switch asStr(args[0]).goString() {
				case "sys.addaudithook":
					PyErr_SetString(ts, PyExc_RuntimeError, "no more hooks")
					return NULL
				case "bad":
					PyErr_SetString(ts, PyExc_ValueError, "bad event")
					return NULL
				}
			}
			return Py_None
		}),
		MlFlags: METH_FASTCALL,
	}, NULL, NULL)
	mustOK(t, ts2, sysCall(ts2, "addaudithook", []Value{hook}))
	if got, want := resultLine(t, ts2, sysCall(ts2, "audit", []Value{ustr("bad")})), "ValueError ('bad event',)"; got != want {
		t.Errorf("sys.audit('bad') with a failing hook: got %s, want %s", got, want)
	}
	if got, want := resultLine(t, ts2, sysCall(ts2, "addaudithook", []Value{hook})), "None"; got != want {
		t.Errorf("sys.addaudithook refused by a hook with RuntimeError: got %s, want %s", got, want)
	}
}

// TestStdioStreams compares the stdio.go streams with CPython's standard
// streams (sys.stdout and sys.stderr of a run whose output is a pipe) and
// with io.TextIOWrapper over io.BytesIO.
func TestStdioStreams(t *testing.T) {
	st := newSysTestState(t)
	ts := st.ts
	stdout := func() Value { return _PySys_GetRequiredAttrString(ts, "stdout") }
	stderr := func() Value { return _PySys_GetRequiredAttrString(ts, "stderr") }
	nl := "\n"
	// R(b, newline) reads b; W(errors) writes to a buffer.
	R := func(b string, newline *string) Value {
		return mustOK(t, ts, newStdioTextStream(ts, strings.NewReader(b), nil, "<stdin>", "utf-8", "strict", newline, false, false))
	}
	W := func(errors string) Value {
		return mustOK(t, ts, newStdioTextStream(ts, nil, new(bytes.Buffer), "<w>", "utf-8", errors, &nl, false, false))
	}
	// stdin is a sys.stdin as create_stdio makes it, over an empty input
	// (runCPython's standard input is /dev/null).
	stdin := func() Value {
		r := mustOK(t, ts, newStdioTextStream(ts, strings.NewReader(""), nil, "<stdin>", "utf-8", "strict", &nl, false, false))
		if PyObject_SetAttrString(ts, r, "mode", ustr("r")) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		return r
	}
	m := func(v Value, name string, args ...Value) Value { return callMethod(ts, v, name, args) }
	seq := func(f ...func() Value) Value {
		items := make([]Value, len(f))
		for i, g := range f {
			items[i] = g()
			if items[i].IsNULL() {
				return NULL
			}
		}
		return _PyTuple_FromArray(items).value()
	}
	readlines := func(r Value, n int) Value {
		l := PyList_New(0).value()
		for i := 0; i < n; i++ {
			line := m(r, "readline")
			if line.IsNULL() || PyList_Append(ts, l, line) < 0 {
				return NULL
			}
		}
		return l
	}
	surrogate := func(s string) Value {
		return PyNumber_Add(ts, ustr(s), st.call(t, st.builtin(t, "chr"), MakeInt(0xdc80)))
	}
	compareWithCPython(t, ts, `import io
def R(b, newline=None):
    return io.TextIOWrapper(io.BytesIO(b), encoding='utf-8', newline=newline)
def W(errors='strict'):
    return io.TextIOWrapper(io.BytesIO(), encoding='utf-8', errors=errors, newline='\n')`, []exprCase{
		{"repr(sys.stdout)", func() Value { return PyObject_Repr(ts, stdout()) }},
		{"repr(sys.stderr)", func() Value { return PyObject_Repr(ts, stderr()) }},
		{"type(sys.stdout).__name__", func() Value { return attrOf(ts, typeValue(Py_TYPE(stdout())), "__name__") }},
		{"type(sys.stdout).__module__", func() Value { return attrOf(ts, typeValue(Py_TYPE(stdout())), "__module__") }},
		{"sys.stdout.name", func() Value { return attrOf(ts, stdout(), "name") }},
		{"sys.stdout.mode", func() Value { return attrOf(ts, stdout(), "mode") }},
		{"sys.stdout.encoding", func() Value { return attrOf(ts, stdout(), "encoding") }},
		{"sys.stdout.errors", func() Value { return attrOf(ts, stdout(), "errors") }},
		{"sys.stderr.errors", func() Value { return attrOf(ts, stderr(), "errors") }},
		{"sys.stdout.line_buffering", func() Value { return attrOf(ts, stdout(), "line_buffering") }},
		{"sys.stderr.line_buffering", func() Value { return attrOf(ts, stderr(), "line_buffering") }},
		{"sys.stdout.write_through", func() Value { return attrOf(ts, stdout(), "write_through") }},
		{"sys.stdout.newlines", func() Value { return attrOf(ts, stdout(), "newlines") }},
		{"sys.stdout.closed", func() Value { return attrOf(ts, stdout(), "closed") }},
		{"sys.stdout.readable()", func() Value { return m(stdout(), "readable") }},
		{"sys.stdout.writable()", func() Value { return m(stdout(), "writable") }},
		{"sys.stdout.seekable()", func() Value { return m(stdout(), "seekable") }},
		{"sys.stdout.isatty()", func() Value { return m(stdout(), "isatty") }},
		{"sys.stdout.read()", func() Value { return m(stdout(), "read") }},
		{"sys.stdout.readline()", func() Value { return m(stdout(), "readline") }},
		{"sys.stdout.write(1)", func() Value { return m(stdout(), "write", MakeInt(1)) }},
		{"sys.stdout.write()", func() Value { return m(stdout(), "write") }},
		{"sys.stdout.flush()", func() Value { return m(stdout(), "flush") }},
		{"(lambda r: [r.readline() for _ in range(5)])(R(b'a\\r\\nb\\rc\\nd'))", func() Value { return readlines(R("a\r\nb\rc\nd", nil), 5) }},
		{"R(b'a\\r\\nb\\rc\\nd').read()", func() Value { return m(R("a\r\nb\rc\nd", nil), "read") }},
		{"(lambda r: (r.read(3), r.read(), r.read()))(R(b'a\\r\\nb\\rc\\nd'))", func() Value {
			r := R("a\r\nb\rc\nd", nil)
			return seq(func() Value { return m(r, "read", MakeInt(3)) }, func() Value { return m(r, "read") }, func() Value { return m(r, "read") })
		}},
		{"(lambda r: (r.readline(2), r.readline(), r.readline(-1), r.readline()))(R(b'hello\\nworld'))", func() Value {
			r := R("hello\nworld", nil)
			return seq(func() Value { return m(r, "readline", MakeInt(2)) }, func() Value { return m(r, "readline") },
				func() Value { return m(r, "readline", MakeInt(-1)) }, func() Value { return m(r, "readline") })
		}},
		{"R(b'a\\r\\nb\\rc\\nd').readlines()", func() Value { return m(R("a\r\nb\rc\nd", nil), "readlines") }},
		{"list(R(b'x\\ny'))", func() Value { return st.call(t, typeValue(&PyList_Type), R("x\ny", nil)) }},
		{"(lambda r: (r.readline(), r.readline()))(R(b'a\\r\\nb', '\\n'))", func() Value {
			r := R("a\r\nb", &nl)
			return seq(func() Value { return m(r, "readline") }, func() Value { return m(r, "readline") })
		}},
		{"R(b'caf\\xc3\\xa9\\n').readline()", func() Value { return m(R("caf\xc3\xa9\n", nil), "readline") }},
		{"R(b'').read()", func() Value { return m(R("", nil), "read") }},
		{"R(b'').readline()", func() Value { return m(R("", nil), "readline") }},
		{"R(b'abc').read(None)", func() Value { return m(R("abc", nil), "read", Py_None) }},
		{"R(b'abc').read('x')", func() Value { return m(R("abc", nil), "read", ustr("x")) }},
		{"R(b'abc').readline(None)", func() Value { return m(R("abc", nil), "readline", Py_None) }},
		{"R(b'abc').readline(1.5)", func() Value { return m(R("abc", nil), "readline", MakeFloat(1.5)) }},
		{"R(b'abc').readable()", func() Value { return m(R("abc", nil), "readable") }},
		{"repr(sys.stdin)", func() Value { return PyObject_Repr(ts, stdin()) }},
		{"sys.stdin.writable()", func() Value { return m(stdin(), "writable") }},
		{"sys.stdin.write('x')", func() Value { return m(stdin(), "write", ustr("x")) }},
		{"sys.stdin.read()", func() Value { return m(stdin(), "read") }},
		{"sys.stdin.line_buffering", func() Value { return attrOf(ts, stdin(), "line_buffering") }},
		{"R(b'abc').newlines", func() Value { return attrOf(ts, R("abc", nil), "newlines") }},
		{"W().write(1)", func() Value { return m(W("strict"), "write", MakeInt(1)) }},
		{"W().write('a\\nb')", func() Value { return m(W("strict"), "write", ustr("a\nb")) }},
		{"(lambda w: (w.write('a\\nb'), w.closed, w.close(), w.closed))(W())", func() Value {
			w := W("strict")
			return seq(func() Value { return m(w, "write", ustr("a\nb")) }, func() Value { return attrOf(ts, w, "closed") },
				func() Value { return m(w, "close") }, func() Value { return attrOf(ts, w, "closed") })
		}},
		{"(lambda w: (w.close(), w.write('x')))(W())", func() Value {
			w := W("strict")
			return seq(func() Value { return m(w, "close") }, func() Value { return m(w, "write", ustr("x")) })
		}},
		{"(lambda w: (w.close(), w.flush()))(W())", func() Value {
			w := W("strict")
			return seq(func() Value { return m(w, "close") }, func() Value { return m(w, "flush") })
		}},
		{"(lambda w: (w.close(), w.close()))(W())", func() Value {
			w := W("strict")
			return seq(func() Value { return m(w, "close") }, func() Value { return m(w, "close") })
		}},
		{"(lambda w: w.__enter__() is w)(W())", func() Value {
			w := W("strict")
			e := m(w, "__enter__")
			if e.IsNULL() {
				return NULL
			}
			return PyBool_FromLong(Is(e, w))
		}},
		{"(lambda w: (w.__exit__(None, None, None), w.closed))(W())", func() Value {
			w := W("strict")
			return seq(func() Value { return m(w, "__exit__", Py_None, Py_None, Py_None) }, func() Value { return attrOf(ts, w, "closed") })
		}},
		{"W().encoding", func() Value { return attrOf(ts, W("strict"), "encoding") }},
		{"W('backslashreplace').errors", func() Value { return attrOf(ts, W("backslashreplace"), "errors") }},
		{"W().line_buffering", func() Value { return attrOf(ts, W("strict"), "line_buffering") }},
		{"W().write_through", func() Value { return attrOf(ts, W("strict"), "write_through") }},
		{"W().write('a\\udc80')", func() Value { return m(W("strict"), "write", surrogate("a")) }},
		{"W('backslashreplace').write('a\\udc80')", func() Value { return m(W("backslashreplace"), "write", surrogate("a")) }},
		{"W().fileno()", func() Value { return m(W("strict"), "fileno") }},
		{"W().isatty()", func() Value { return m(W("strict"), "isatty") }},
		{"W().writelines(('a', 'b'))", func() Value { return m(W("strict"), "writelines", PyTuple_Pack(ustr("a"), ustr("b"))) }},
		{"W().writelines((1,))", func() Value { return m(W("strict"), "writelines", PyTuple_Pack(MakeInt(1))) }},
		{"io.UnsupportedOperation.__mro__", func() Value { return attrOf(ts, stdioUnsupportedOperation(ts), "__mro__") }},
	})

	// What the streams wrote.
	st.stdout.Reset()
	st.stderr.Reset()
	mustOK(t, ts, m(stdout(), "write", ustr("out\n")))
	mustOK(t, ts, m(stderr(), "write", surrogate("a")))
	mustOK(t, ts, m(stderr(), "write", ustr("é\n")))
	if got, want := st.stderr.String(), "a\\udc80é\n"; got != want {
		t.Errorf("sys.stderr wrote %q, want %q", got, want)
	}
	if got := st.stdout.String(); got != "" {
		t.Errorf("sys.stdout wrote %q before a flush, want nothing (it is block-buffered)", got)
	}
	st.flush(t)
	if got, want := st.stdout.String(), "out\n"; got != want {
		t.Errorf("sys.stdout wrote %q, want %q", got, want)
	}
}

// TestBreakpointHookEnvironment runs sys.breakpointhook() with orochi and
// with CPython under values of $PYTHONBREAKPOINT, which orochi reads from
// the run's environment (PyConfig.Environ) unless -E is given. The
// programs put a module pdb whose set_trace is abs in sys.modules: the
// hook of an unset (or ignored) variable.
func TestBreakpointHookEnvironment(t *testing.T) {
	python := cpython(t)
	src := "import sys\n" +
		"m = type(sys)('pdb')\n" +
		"m.set_trace = abs\n" +
		"sys.modules['pdb'] = m\n" +
		"try:\n" +
		"    print(repr(sys.breakpointhook()))\n" +
		"except Exception as e:\n" +
		"    print(type(e).__name__, e)\n"
	for _, c := range []struct {
		env  []string
		optE bool
	}{
		{[]string{"PYTHONBREAKPOINT=0"}, false},
		{[]string{"PYTHONBREAKPOINT=0"}, true},
		{[]string{"PYTHONBREAKPOINT=len"}, false},
		{[]string{"PYTHONBREAKPOINT=builtins.len"}, false},
		{[]string{"PYTHONBREAKPOINT="}, false},
		{nil, false},
	} {
		env := append([]string{"PYTHONHASHSEED=0", "PYTHONDONTWRITEBYTECODE=1"}, c.env...)
		args := []string{"-P", "-s", "-B", "-c", src}
		if c.optE {
			args = append([]string{"-E"}, args...)
		}
		cmd := cpytest.Child(t, python, args...)
		cmd.Env = env
		var wantOut, wantErr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &wantOut, &wantErr
		if err := cmd.Run(); err != nil {
			t.Fatalf("python3: %v\n%s", err, wantErr.String())
		}
		var gotOut, gotErr bytes.Buffer
		status := py_BytesMain(append([]string{"orochi"}, args...), strings.NewReader(""), &gotOut, &gotErr, env)
		if status != 0 || gotOut.String() != wantOut.String() || gotErr.String() != wantErr.String() {
			t.Errorf("%v -E=%v:\n got  %d %q %q\n want 0 %q %q", c.env, c.optE, status, gotOut.String(), gotErr.String(), wantOut.String(), wantErr.String())
		}
	}
}

// TestSysThreadsFromPython checks against CPython sys.setswitchinterval and
// sys.getswitchinterval, which keep the interval of the GIL (ceval_gil.go),
// and sys._current_frames and sys._current_exceptions, which report the
// thread states of the interpreter (pystate_threads.go), with their audit
// events.
func TestSysThreadsFromPython(t *testing.T) {
	for _, c := range []struct{ name, src string }{
		{"switchinterval", `import sys
print(sys.getswitchinterval())
sys.setswitchinterval(0.001)
print(sys.getswitchinterval())
for bad in (0, -1.0, 0.0, -1e-300):
    try:
        sys.setswitchinterval(bad)
    except ValueError as e:
        print(type(e).__name__, e)
print(sys.getswitchinterval())
sys.setswitchinterval(1e-7)
print(sys.getswitchinterval())
sys.setswitchinterval(2.5e-6)
print(sys.getswitchinterval())
sys.setswitchinterval(True)
print(sys.getswitchinterval())
try:
    sys.setswitchinterval('x')
except TypeError as e:
    print(type(e).__name__, e)
`},
		{"one thread", `import sys, _thread
def hook(event, args):
    if event.startswith('sys._current'):
        print('audit', event, args)
sys.addaudithook(hook)
me = _thread.get_ident()
frames = sys._current_frames()
print(type(frames).__name__, list(frames) == [me])
print(frames[me] is sys._getframe(), frames[me].f_code.co_name, frames[me].f_lineno)
def f():
    return sys._current_frames()[me]
print(f().f_code.co_name)
print(list(sys._current_exceptions().values()))
try:
    raise ValueError('v')
except ValueError as e:
    excs = sys._current_exceptions()
    print(list(excs) == [me], excs[me] is e)
print(list(sys._current_exceptions().values()))
print(sys._current_frames.__doc__)
print(sys._current_exceptions.__doc__)
print(sys._current_frames.__text_signature__, sys._current_exceptions.__text_signature__)
`},
		{"two threads", `import sys, _thread
started = _thread.allocate_lock(); started.acquire()
go = _thread.allocate_lock(); go.acquire()
finished = _thread.allocate_lock(); finished.acquire()
def worker():
    try:
        raise KeyError('k')
    except KeyError:
        started.release()
        go.acquire()
    finished.release()
_thread.start_new_thread(worker, ())
started.acquire()
me = _thread.get_ident()
frames = sys._current_frames()
excs = sys._current_exceptions()
others = [t for t in frames if t != me]
print(len(frames), len(others), sorted(frames) == sorted(excs))
print(frames[others[0]].f_code.co_name, frames[others[0]].f_lineno)
print(repr(excs[others[0]]), excs[me])
go.release()
finished.acquire()
`},
	} {
		t.Run(c.name, func(t *testing.T) {
			checkSameAsCPython(t, c.src)
		})
	}
}
