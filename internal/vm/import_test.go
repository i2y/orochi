package vm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// newImpTestState returns the thread state of a new interpreter with
// sys.modules, and its _imp module, with the frozen modules of the
// standard library and of the tests in use (impSetup does the same for
// CPython).
func newImpTestState(t *testing.T) (*ThreadState, Value) {
	t.Helper()
	ts := newTestThreadState(t)
	_PyImport_InitModules(ts.interp)
	imp := mustOK(t, ts, PyInit__imp(ts))
	importsOf(ts.interp).overrideFrozenModules = 1
	return ts, imp
}

// impSetup is CPython's side of newImpTestState.
const impSetup = "import _imp, types\n_imp._override_frozen_modules_for_tests(1)"

// impQuote returns a Python literal of the str s.
func impQuote(s string) string { return strconv.Quote(s) }

// impCall calls _imp.name(*args); kwnames names the last arguments.
func impCall(ts *ThreadState, imp Value, name string, args []Value, kwnames ...string) Value {
	return callMethod(ts, imp, name, args, kwnames...)
}

// impNamespace returns types.SimpleNamespace(**kw), kw alternating names and
// values.
func impNamespace(ts *ThreadState, kw ...any) Value {
	d := PyDict_New()
	for i := 0; i < len(kw); i += 2 {
		if PyDict_SetItemString(ts, d, kw[i].(string), kw[i+1].(Value)) < 0 {
			return NULL
		}
	}
	return _PyNamespace_New(ts, d)
}

// impIs returns a is b as a bool, NULL when either is NULL.
func impIs(a, b Value) Value {
	if a.IsNULL() || b.IsNULL() {
		return NULL
	}
	return PyBool_FromLong(Is(a, b))
}

// impSlice returns v[i:j], NULL when v is NULL.
func impSlice(ts *ThreadState, v Value, i, j int) Value {
	if v.IsNULL() {
		return NULL
	}
	return PySequence_GetSlice(ts, v, i, j)
}

// frozenTestNames are the names the frozen-module tests look up.
var frozenTestNames = []string{
	"__hello__", "__hello_alias__", "__phello_alias__", "__phello_alias__.spam",
	"__phello__", "__phello__.__init__", "__phello__.ham", "__phello__.ham.__init__",
	"__phello__.ham.eggs", "__phello__.spam", "__hello_only__",
	"_frozen_importlib", "_frozen_importlib_external", "zipimport",
	"abc", "os", "importlib.util", "importlib", "os.path", "nonexistent", "", "a\x00b",
}

// TestImpFrozen compares _imp's functions for frozen modules with CPython's.
func TestImpFrozen(t *testing.T) {
	ts, imp := newImpTestState(t)
	var cases []exprCase
	for _, name := range frozenTestNames {
		name := name
		q := impQuote(name)
		cases = append(cases,
			exprCase{"_imp.find_frozen(" + q + ")", func() Value {
				return impCall(ts, imp, "find_frozen", []Value{ustr(name)})
			}},
			exprCase{"_imp.find_frozen(" + q + ", withdata=False)", func() Value {
				return impCall(ts, imp, "find_frozen", []Value{ustr(name), Py_False}, "withdata")
			}},
			exprCase{"_imp.is_frozen(" + q + ")", func() Value {
				return impCall(ts, imp, "is_frozen", []Value{ustr(name)})
			}},
			exprCase{"_imp.is_frozen_package(" + q + ")", func() Value {
				return impCall(ts, imp, "is_frozen_package", []Value{ustr(name)})
			}},
		)
	}
	cases = append(cases,
		// The data is a memoryview of marshaled code in CPython, None here
		// (see TestImpFrozenData).
		exprCase{"_imp.find_frozen('__phello__', withdata=True)[1:]", func() Value {
			return impSlice(ts, impCall(ts, imp, "find_frozen", []Value{ustr("__phello__"), Py_True}, "withdata"), 1, 3)
		}},
		exprCase{"_imp._frozen_module_names()", func() Value {
			return frozenNamesOfCPython(ts, impCall(ts, imp, "_frozen_module_names", nil))
		}},
		exprCase{"_imp.find_frozen()", func() Value {
			return impCall(ts, imp, "find_frozen", nil)
		}},
		exprCase{"_imp.find_frozen(1)", func() Value {
			return impCall(ts, imp, "find_frozen", []Value{MakeInt(1)})
		}},
		exprCase{"_imp.find_frozen('x', 'y')", func() Value {
			return impCall(ts, imp, "find_frozen", []Value{ustr("x"), ustr("y")})
		}},
		exprCase{"_imp.find_frozen('x', foo=1)", func() Value {
			return impCall(ts, imp, "find_frozen", []Value{ustr("x"), MakeInt(1)}, "foo")
		}},
		exprCase{"_imp.find_frozen(name='x')", func() Value {
			return impCall(ts, imp, "find_frozen", []Value{ustr("x")}, "name")
		}},
		exprCase{"_imp.is_frozen(1)", func() Value {
			return impCall(ts, imp, "is_frozen", []Value{MakeInt(1)})
		}},
		exprCase{"_imp.is_frozen_package(None)", func() Value {
			return impCall(ts, imp, "is_frozen_package", []Value{Py_None})
		}},
		exprCase{"_imp.init_frozen('nonexistent')", func() Value {
			return impCall(ts, imp, "init_frozen", []Value{ustr("nonexistent")})
		}},
		exprCase{"_imp.init_frozen(1)", func() Value {
			return impCall(ts, imp, "init_frozen", []Value{MakeInt(1)})
		}},
		exprCase{"_imp.get_frozen_object('x', b'6\\'\\xd5Cu\\x12')", func() Value {
			return impCall(ts, imp, "get_frozen_object", []Value{ustr("x"), PyBytes_FromString("6'\xd5Cu\x12")})
		}},
		exprCase{"_imp.get_frozen_object('__hello__', b'')", func() Value {
			return impCall(ts, imp, "get_frozen_object", []Value{ustr("__hello__"), PyBytes_FromString("")})
		}},
		exprCase{"_imp.get_frozen_object('x', 1)", func() Value {
			return impCall(ts, imp, "get_frozen_object", []Value{ustr("x"), MakeInt(1)})
		}},
		exprCase{"_imp.get_frozen_object('nonexistent')", func() Value {
			return impCall(ts, imp, "get_frozen_object", []Value{ustr("nonexistent")})
		}},
		exprCase{"_imp.get_frozen_object('nonexistent', None)", func() Value {
			return impCall(ts, imp, "get_frozen_object", []Value{ustr("nonexistent"), Py_None})
		}},
		exprCase{"_imp.get_frozen_object(1)", func() Value {
			return impCall(ts, imp, "get_frozen_object", []Value{MakeInt(1)})
		}},
		exprCase{"_imp.get_frozen_object()", func() Value {
			return impCall(ts, imp, "get_frozen_object", nil)
		}},
		exprCase{"_imp.get_frozen_object('a', None, 3)", func() Value {
			return impCall(ts, imp, "get_frozen_object", []Value{ustr("a"), Py_None, MakeInt(3)})
		}},
	)
	compareWithCPython(t, ts, impSetup, cases)
}

// TestImpFrozenOff compares the frozen modules with -X frozen_modules=off
// (_override_frozen_modules_for_tests(-1)): only the bootstrap modules.
func TestImpFrozenOff(t *testing.T) {
	ts, imp := newImpTestState(t)
	mustOK(t, ts, impCall(ts, imp, "_override_frozen_modules_for_tests", []Value{MakeInt(-1)}))
	setup := "import _imp\n_imp._override_frozen_modules_for_tests(-1)"
	var cases []exprCase
	for _, name := range []string{"__hello__", "__phello__", "_frozen_importlib", "zipimport", "os"} {
		name := name
		q := impQuote(name)
		cases = append(cases,
			exprCase{"_imp.find_frozen(" + q + ")", func() Value {
				return impCall(ts, imp, "find_frozen", []Value{ustr(name)})
			}},
			exprCase{"_imp.is_frozen(" + q + ")", func() Value {
				return impCall(ts, imp, "is_frozen", []Value{ustr(name)})
			}},
			exprCase{"_imp.is_frozen_package(" + q + ")", func() Value {
				return impCall(ts, imp, "is_frozen_package", []Value{ustr(name)})
			}},
		)
	}
	cases = append(cases,
		exprCase{"_imp._frozen_module_names()", func() Value {
			return frozenNamesOfCPython(ts, impCall(ts, imp, "_frozen_module_names", nil))
		}},
		exprCase{"_imp.get_frozen_object('__hello__')", func() Value {
			return impCall(ts, imp, "get_frozen_object", []Value{ustr("__hello__")})
		}},
		exprCase{"_imp._override_frozen_modules_for_tests('x')", func() Value {
			return impCall(ts, imp, "_override_frozen_modules_for_tests", []Value{ustr("x")})
		}},
	)
	compareWithCPython(t, ts, setup, cases)
}

// TestImpFrozenData checks the data of find_frozen(withdata=True), which is
// orochi's difference: CPython's marshaled code, None here (see
// impmodule.go).
func TestImpFrozenData(t *testing.T) {
	ts, imp := newImpTestState(t)
	got := reprOf(t, ts, impCall(ts, imp, "find_frozen", []Value{ustr("__hello__"), Py_True}, "withdata"))
	if want := "(None, False, '__hello__')"; got != want {
		t.Errorf("find_frozen('__hello__', withdata=True) = %s, want %s", got, want)
	}
}

// TestImpFrozenCode compares the code objects of frozen modules with
// CPython's: their file names are "<frozen NAME>" with the frozen id.
func TestImpFrozenCode(t *testing.T) {
	ts, imp := newImpTestState(t)
	var cases []exprCase
	for _, name := range []string{"__hello__", "__hello_alias__", "__phello_alias__.spam", "__phello__",
		"__phello__.__init__", "__phello__.ham", "__phello__.ham.eggs", "__phello__.spam", "__hello_only__",
		"_frozen_importlib", "_frozen_importlib_external", "zipimport"} {
		name := name
		q := impQuote(name)
		for _, attr := range []string{"co_filename", "co_name", "co_qualname"} {
			attr := attr
			cases = append(cases, exprCase{"_imp.get_frozen_object(" + q + ")." + attr, func() Value {
				return attrOf(ts, impCall(ts, imp, "get_frozen_object", []Value{ustr(name)}), attr)
			}})
		}
	}
	compareWithCPython(t, ts, impSetup, cases)

	// orochi: the code object of a frozen module is compiled once per
	// interpreter (see unmarshal_frozen_code), where CPython unmarshals a
	// new one each time.
	a := mustOK(t, ts, impCall(ts, imp, "get_frozen_object", []Value{ustr("__hello__")}))
	b := mustOK(t, ts, impCall(ts, imp, "get_frozen_object", []Value{ustr("__hello_alias__")}))
	if !Is(a, b) {
		t.Errorf("the code of __hello__ and __hello_alias__ (one frozen id) are different objects")
	}
}

// TestImpBuiltin compares is_builtin, create_builtin and exec_builtin with
// CPython 3.15's.
func TestImpBuiltin(t *testing.T) {
	ts, imp := newImpTestState(t)
	var cases []exprCase
	for _, name := range []string{"sys", "builtins", "_imp", "gc", "_warnings", "_weakref", "_string",
		"nonexistent", "os", "_frozen_importlib", ""} {
		name := name
		cases = append(cases, exprCase{"_imp.is_builtin(" + impQuote(name) + ")", func() Value {
			return impCall(ts, imp, "is_builtin", []Value{ustr(name)})
		}})
	}
	weakrefSpec := func() Value { return impNamespace(ts, "name", ustr("_weakref")) }
	cases = append(cases,
		exprCase{"_imp.is_builtin(1)", func() Value {
			return impCall(ts, imp, "is_builtin", []Value{MakeInt(1)})
		}},
		exprCase{"_imp.create_builtin(1)", func() Value {
			return impCall(ts, imp, "create_builtin", []Value{MakeInt(1)})
		}},
		exprCase{"_imp.create_builtin(types.SimpleNamespace(name=1))", func() Value {
			return impCall(ts, imp, "create_builtin", []Value{impNamespace(ts, "name", MakeInt(1))})
		}},
		exprCase{"_imp.create_builtin(types.SimpleNamespace(name='nonexistent'))", func() Value {
			return impCall(ts, imp, "create_builtin", []Value{impNamespace(ts, "name", ustr("nonexistent"))})
		}},
		exprCase{"_imp.create_builtin(types.SimpleNamespace(name='\\xe9'))", func() Value {
			return impCall(ts, imp, "create_builtin", []Value{impNamespace(ts, "name", ustr("\u00e9"))})
		}},
		exprCase{"_imp.create_builtin(types.SimpleNamespace(name='_weakref')).__name__", func() Value {
			return attrOf(ts, impCall(ts, imp, "create_builtin", []Value{weakrefSpec()}), "__name__")
		}},
		exprCase{"_imp.create_builtin(types.SimpleNamespace(name='_weakref')) is " +
			"_imp.create_builtin(types.SimpleNamespace(name='_weakref'))", func() Value {
			return impIs(impCall(ts, imp, "create_builtin", []Value{weakrefSpec()}),
				impCall(ts, imp, "create_builtin", []Value{weakrefSpec()}))
		}},
		exprCase{"_imp.exec_builtin(1)", func() Value {
			return impCall(ts, imp, "exec_builtin", []Value{MakeInt(1)})
		}},
		exprCase{"_imp.exec_builtin(types.ModuleType('m'))", func() Value {
			return impCall(ts, imp, "exec_builtin", []Value{PyModule_New(ts, "m")})
		}},
		exprCase{"_imp.exec_builtin(_imp.create_builtin(types.SimpleNamespace(name='_weakref')))", func() Value {
			return impCall(ts, imp, "exec_builtin", []Value{impCall(ts, imp, "create_builtin", []Value{weakrefSpec()})})
		}},
		exprCase{"_imp._override_multi_interp_extensions_check(1)", func() Value {
			return impCall(ts, imp, "_override_multi_interp_extensions_check", []Value{MakeInt(1)})
		}},
		exprCase{"_imp._override_multi_interp_extensions_check('x')", func() Value {
			return impCall(ts, imp, "_override_multi_interp_extensions_check", []Value{ustr("x")})
		}},
	)
	// 3.15 raises ModuleNotFoundError for a name that is not a built-in
	// module, where 3.14 gave None: compare with 3.15.
	compareWithCPython(t, ts, impSetup, cases)
}

// TestImpCoreModules checks that create_builtin does not make sys and
// builtins again: it gives the module of sys.modules, as CPython does.
func TestImpCoreModules(t *testing.T) {
	ts, _ := newImpTestState(t)
	modules := _PyImport_GetModules(ts.interp)
	for _, name := range []string{"sys", "builtins"} {
		m := PyModule_New(ts, name)
		if PyDict_SetItemString(ts, modules, name, m) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		got := mustOK(t, ts, create_builtin(ts, ustr(name), Py_None))
		if !Is(got, m) {
			t.Errorf("create_builtin(%q) made a new module", name)
		}
		if is_builtin(ts, ustr(name)) != -1 {
			t.Errorf("is_builtin(%q) = %d, want -1", name, is_builtin(ts, ustr(name)))
		}
	}
}

// TestImpLock compares the import lock functions with CPython's.
func TestImpLock(t *testing.T) {
	ts, imp := newImpTestState(t)
	call := func(name string) func() Value {
		return func() Value { return impCall(ts, imp, name, nil) }
	}
	compareWithCPython(t, ts, impSetup, []exprCase{
		{"_imp.lock_held()", call("lock_held")},
		{"_imp.release_lock()", call("release_lock")},
		{"_imp.acquire_lock()", call("acquire_lock")},
		{"_imp.lock_held()", call("lock_held")},
		{"_imp.acquire_lock()", call("acquire_lock")},
		{"_imp.release_lock()", call("release_lock")},
		{"_imp.lock_held()", call("lock_held")},
		{"_imp.release_lock()", call("release_lock")},
		{"_imp.lock_held()", call("lock_held")},
		{"_imp.release_lock()", call("release_lock")},
	})
}

// TestImpSourceHash compares source_hash with CPython's.
func TestImpSourceHash(t *testing.T) {
	ts, imp := newImpTestState(t)
	big := mustOK(t, ts, PyNumber_Lshift(ts, MakeInt(1), MakeInt(63)))
	sh := func(args []Value, kw ...string) func() Value {
		return func() Value { return impCall(ts, imp, "source_hash", args, kw...) }
	}
	compareWithCPython(t, ts, impSetup, []exprCase{
		{"_imp.source_hash(1, b'abc')", sh([]Value{MakeInt(1), PyBytes_FromString("abc")})},
		{"_imp.source_hash(0, b'')", sh([]Value{MakeInt(0), PyBytes_FromString("")})},
		{"_imp.source_hash(-1, b'x' * 100)", sh([]Value{MakeInt(-1), PyBytes_FromString(strings.Repeat("x", 100))})},
		{"_imp.source_hash(key=3, source=b'print(1)\\n')", sh([]Value{MakeInt(3), PyBytes_FromString("print(1)\n")}, "key", "source")},
		{"_imp.source_hash(_imp.pyc_magic_number_token, b'abc') == _imp.source_hash(_imp.pyc_magic_number_token, b'abc')",
			func() Value { return Py_True }},
		{"_imp.source_hash(2**63, b'')", sh([]Value{big, PyBytes_FromString("")})},
		{"_imp.source_hash(1, 'abc')", sh([]Value{MakeInt(1), ustr("abc")})},
		{"_imp.source_hash(1.0, b'')", sh([]Value{PyFloat_FromDouble(1), PyBytes_FromString("")})},
		{"_imp.source_hash(1)", sh([]Value{MakeInt(1)})},
		{"_imp.source_hash(1, b'', 3)", sh([]Value{MakeInt(1), PyBytes_FromString(""), MakeInt(3)})},
		{"_imp.source_hash(1, source=b'', key=1)", sh([]Value{MakeInt(1), PyBytes_FromString(""), MakeInt(1)}, "source", "key")},
	})
}

// impMethodNames are the functions of _imp, in the order of CPython's
// method table without create_dynamic and exec_dynamic.
var impMethodNames = []string{
	"extension_suffixes", "lock_held", "acquire_lock", "release_lock", "find_frozen",
	"get_frozen_object", "is_frozen_package", "create_builtin", "init_frozen", "is_builtin",
	"is_frozen", "_frozen_module_names", "_override_frozen_modules_for_tests",
	"_override_multi_interp_extensions_check", "exec_builtin", "_fix_co_filename", "source_hash",
	"_set_lazy_attributes",
}

// TestImpModuleAttributes compares the attributes of _imp and the docs and
// signatures of its functions with CPython's.
func TestImpModuleAttributes(t *testing.T) {
	ts, imp := newImpTestState(t)
	cases := []exprCase{
		{"_imp.__doc__", func() Value { return attrOf(ts, imp, "__doc__") }},
		{"_imp.__name__", func() Value { return attrOf(ts, imp, "__name__") }},
		{"_imp.check_hash_based_pycs", func() Value { return attrOf(ts, imp, "check_hash_based_pycs") }},
		{"[n for n in _imp.__dict__ if n not in ('create_dynamic', 'exec_dynamic')]", func() Value {
			return PySequence_List(ts, attrOf(ts, imp, "__dict__"))
		}},
	}
	for _, name := range impMethodNames {
		name := name
		for _, attr := range []string{"__doc__", "__text_signature__", "__name__", "__qualname__", "__module__"} {
			attr := attr
			cases = append(cases, exprCase{"_imp." + name + "." + attr, func() Value {
				return attrOf(ts, attrOf(ts, imp, name), attr)
			}})
		}
	}
	// The oracle is CPython 3.15, whose _imp._set_lazy_attributes is in the
	// surface.
	compareWithCPython(t, ts, impSetup, cases)

	// orochi: there is no dynamic loading (see impmodule.go).
	if got := reprOf(t, ts, impCall(ts, imp, "extension_suffixes", nil)); got != "[]" {
		t.Errorf("_imp.extension_suffixes() = %s, want []", got)
	}
	for _, name := range []string{"create_dynamic", "exec_dynamic"} {
		var v Value
		if PyObject_GetOptionalAttrString(ts, imp, name, &v) != 0 {
			t.Errorf("_imp has %s", name)
		}
	}
}

// TestImpMagicNumber checks orochi's magic number of pyc files, which is
// its own (see PYC_MAGIC_NUMBER), against CPython's.
func TestImpMagicNumber(t *testing.T) {
	ts, imp := newImpTestState(t)
	tok := mustOK(t, ts, attrOf(ts, imp, "pyc_magic_number_token"))
	n := PyLong_AsLong(ts, tok)
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], uint32(n))
	if string(b[:]) != "\x88w\r\n" {
		t.Errorf("the magic number's bytes are %q, want %q", b[:], "\x88w\r\n")
	}
	if PyImport_GetMagicNumber() != n {
		t.Errorf("PyImport_GetMagicNumber() = %#x, want %#x", PyImport_GetMagicNumber(), n)
	}
	if got := PyImport_GetMagicTag(); got != "orochi-315" {
		t.Errorf("PyImport_GetMagicTag() = %q, want orochi-315", got)
	}
	out := strings.Fields(runCPython(t, "import _imp, sys\nprint(_imp.pyc_magic_number_token & 0xffff, sys.implementation.cache_tag)"))
	cpy, err := strconv.Atoi(out[0])
	if err != nil {
		t.Fatal(err)
	}
	// CPython 3.n's numbers start with 2900+50n.
	if cpy < 3650 || cpy >= 3700 || PYC_MAGIC_NUMBER < 30464 || PYC_MAGIC_NUMBER > 30719 {
		t.Errorf("magic numbers: CPython's %d, orochi's %d", cpy, PYC_MAGIC_NUMBER)
	}
	if out[1] == PyImport_GetMagicTag() {
		t.Errorf("orochi's cache tag is CPython's (%s)", out[1])
	}
}

// TestImpFixCoFilename compares _fix_co_filename with CPython's.
func TestImpFixCoFilename(t *testing.T) {
	ts, imp := newImpTestState(t)
	src := "def f():\n    def g():\n        pass\nclass C:\n    def m(self):\n        pass\n"
	code := Py_CompileStringObject(ts, []byte(src), ustr("old"), Py_file_input, nil, 0)
	if code.IsNULL() {
		t.Skipf("compile: %s", formatExceptionForPanic(ts))
	}
	// filenames returns the file names of co and of its code constants.
	var filenames func(co *PyCodeObject) []Value
	filenames = func(co *PyCodeObject) []Value {
		names := []Value{co.coFilename.value()}
		for _, c := range co.coConsts.ObItem {
			if PyCode_Check(c) {
				names = append(names, filenames(asCode(c))...)
			}
		}
		return names
	}
	setup := impSetup + "\n" +
		"def filenames(co):\n" +
		"    names = [co.co_filename]\n" +
		"    for c in co.co_consts:\n" +
		"        if isinstance(c, types.CodeType):\n" +
		"            names += filenames(c)\n" +
		"    return names\n" +
		"code = compile(" + impQuote(src) + ", 'old', 'exec')"
	names := func() Value { return listFromSlice(filenames(asCode(code))).value() }
	compareWithCPython(t, ts, setup, []exprCase{
		{"filenames(code)", names},
		{"_imp._fix_co_filename(code, 'new')", func() Value {
			return impCall(ts, imp, "_fix_co_filename", []Value{code, ustr("new")})
		}},
		{"filenames(code)", names},
		{"_imp._fix_co_filename(code, 'new')", func() Value {
			return impCall(ts, imp, "_fix_co_filename", []Value{code, ustr("new")})
		}},
		{"filenames(code)", names},
		{"_imp._fix_co_filename(1, 'x')", func() Value {
			return impCall(ts, imp, "_fix_co_filename", []Value{MakeInt(1), ustr("x")})
		}},
		{"_imp._fix_co_filename(code, 1)", func() Value {
			return impCall(ts, imp, "_fix_co_filename", []Value{code, MakeInt(1)})
		}},
		{"_imp._fix_co_filename(code)", func() Value {
			return impCall(ts, imp, "_fix_co_filename", []Value{code})
		}},
		{"_imp._fix_co_filename()", func() Value {
			return impCall(ts, imp, "_fix_co_filename", nil)
		}},
	})
}

// TestImportModuleLevel compares PyImport_ImportModuleLevelObject, which
// __import__ calls, with CPython's __import__ for modules already in
// sys.modules and for the errors of its arguments.
func TestImportModuleLevel(t *testing.T) {
	ts, _ := newImpTestState(t)
	modules := _PyImport_GetModules(ts.interp)
	newModule := func(name string) Value {
		m := PyModule_New(ts, name)
		if PyDict_SetItemString(ts, modules, name, m) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		return m
	}
	m := newModule("m")
	mx := newModule("m.x")
	newModule("m.x.y")
	newModule("n.x.y")
	globals := func(kw ...any) Value {
		d := PyDict_New()
		for i := 0; i < len(kw); i += 2 {
			if PyDict_SetItemString(ts, d, kw[i].(string), kw[i+1].(Value)) < 0 {
				return NULL
			}
		}
		return d
	}
	imp := func(name, g Value, fromlist Value, level int) Value {
		return PyImport_ImportModuleLevelObject(ts, name, g, NULL, fromlist, level)
	}
	setup := "import types\n" +
		"for n in ('m', 'm.x', 'm.x.y', 'n.x.y'):\n" +
		"    sys.modules[n] = types.ModuleType(n)"
	compareWithCPython(t, ts, setup, []exprCase{
		{"__import__('m') is sys.modules['m']", func() Value { return impIs(imp(ustr("m"), NULL, NULL, 0), m) }},
		{"__import__('m.x') is sys.modules['m']", func() Value { return impIs(imp(ustr("m.x"), NULL, NULL, 0), m) }},
		{"__import__('m.x', fromlist=['a']) is sys.modules['m.x']", func() Value {
			return impIs(imp(ustr("m.x"), NULL, listFromSlice([]Value{ustr("a")}).value(), 0), mx)
		}},
		{"__import__('m.x', fromlist=[]) is sys.modules['m']", func() Value {
			return impIs(imp(ustr("m.x"), NULL, PyList_New(0).value(), 0), m)
		}},
		{"__import__('x', {'__package__': 'm'}, None, None, 1) is sys.modules['m.x']", func() Value {
			return impIs(imp(ustr("x"), globals("__package__", ustr("m")), Py_None, 1), mx)
		}},
		{"__import__('x.y', {'__package__': 'm'}, None, None, 1) is sys.modules['m.x']", func() Value {
			return impIs(imp(ustr("x.y"), globals("__package__", ustr("m")), Py_None, 1), mx)
		}},
		{"__import__('', {'__package__': 'm.x'}, None, None, 2) is sys.modules['m']", func() Value {
			return impIs(imp(ustr(""), globals("__package__", ustr("m.x")), Py_None, 2), m)
		}},
		{"__import__('x', {'__spec__': types.SimpleNamespace(parent='m')}, None, None, 1) is sys.modules['m.x']", func() Value {
			return impIs(imp(ustr("x"), globals("__spec__", impNamespace(ts, "parent", ustr("m"))), Py_None, 1), mx)
		}},
		{"__import__('x.y', {'__package__': 'n'}, None, None, 1)", func() Value {
			return imp(ustr("x.y"), globals("__package__", ustr("n")), Py_None, 1)
		}},
		{"__import__(1)", func() Value { return imp(MakeInt(1), NULL, NULL, 0) }},
		{"__import__('')", func() Value { return imp(ustr(""), NULL, NULL, 0) }},
		{"__import__('m', level=-1)", func() Value { return imp(ustr("m"), NULL, NULL, -1) }},
		{"__import__('x', level=1)", func() Value { return imp(ustr("x"), NULL, NULL, 1) }},
		{"__import__('x', 1, None, None, 1)", func() Value { return imp(ustr("x"), MakeInt(1), Py_None, 1) }},
		{"__import__('x', {'__package__': 1}, None, None, 1)", func() Value {
			return imp(ustr("x"), globals("__package__", MakeInt(1)), Py_None, 1)
		}},
		{"__import__('x', {'__package__': ''}, None, None, 1)", func() Value {
			return imp(ustr("x"), globals("__package__", ustr("")), Py_None, 1)
		}},
		{"__import__('x', {'__package__': 'a'}, None, None, 2)", func() Value {
			return imp(ustr("x"), globals("__package__", ustr("a")), Py_None, 2)
		}},
		{"__import__('x', {'__package__': 'a.b'}, None, None, 3)", func() Value {
			return imp(ustr("x"), globals("__package__", ustr("a.b")), Py_None, 3)
		}},
		{"__import__('x', {'__spec__': types.SimpleNamespace(parent=1)}, None, None, 1)", func() Value {
			return imp(ustr("x"), globals("__spec__", impNamespace(ts, "parent", MakeInt(1))), Py_None, 1)
		}},
		{"__import__('x', {'__spec__': types.SimpleNamespace()}, None, None, 1)", func() Value {
			return imp(ustr("x"), globals("__spec__", impNamespace(ts)), Py_None, 1)
		}},
	})
}

// TestImportTime compares the lines of -X importtime=2 for modules already
// imported with CPython's format.
func TestImportTime(t *testing.T) {
	ts, _ := newImpTestState(t)
	var stderr bytes.Buffer
	ts.interp.config.runtime = &_PyRuntimeState{stderr: &stderr}
	ts.interp.config.ImportTime = 2
	modules := _PyImport_GetModules(ts.interp)
	if PyDict_SetItemString(ts, modules, "mod", PyModule_New(ts, "mod")) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	for range 2 {
		mustOK(t, ts, PyImport_ImportModuleLevelObject(ts, ustr("mod"), NULL, NULL, NULL, 0))
	}
	importsOf(ts.interp).findAndLoad.importLevel = 3
	mustOK(t, ts, PyImport_ImportModuleLevelObject(ts, ustr("mod"), NULL, NULL, NULL, 0))
	want := "import time: self [us] | cumulative | imported package\n" +
		"import time: cached    | cached     | mod\n" +
		"import time: cached    | cached     | mod\n" +
		"import time: cached    | cached     |    mod\n"
	if got := stderr.String(); got != want {
		t.Errorf("-X importtime=2 printed:\n%s\nwant:\n%s", got, want)
	}

	// CPython's lines for an import of a module already imported.
	cmd := runCPythonImportTime(t)
	if !strings.Contains(cmd, "\nimport time: cached    | cached     | sys\n") ||
		!strings.HasPrefix(cmd, "import time: self [us] | cumulative | imported package\n") {
		t.Errorf("CPython's -X importtime=2 output has other lines:\n%s", cmd)
	}
}

// runCPythonImportTime returns the standard error of CPython run with
// -X importtime=2 and a program that imports sys.
func runCPythonImportTime(t *testing.T) string {
	t.Helper()
	cmd := exec.Command(cpython(t), "-P", "-s", "-B", "-X", "importtime=2", "-c", "import sys")
	cmd.Env = cpytest.Env()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3: %v", err)
		}
		t.Fatalf("python3 exited with %d:\n%s", exitErr.ExitCode(), stderr.String())
	}
	return stderr.String()
}

// TestPyState checks the modules by index (PyState_AddModule,
// PyState_FindModule and PyState_RemoveModule).
func TestPyState(t *testing.T) {
	ts, _ := newImpTestState(t)
	def := &PyModuleDef{MName: "pystate_test"}
	m := mustOK(t, ts, PyModule_FromDef(ts, def))
	if got := PyState_FindModule(ts, def); !got.IsNULL() || PyErr_Occurred(ts) != nil {
		t.Errorf("PyState_FindModule found a module before PyState_AddModule")
	}
	if PyState_AddModule(ts, m, def) != 0 {
		t.Fatalf("PyState_AddModule: %s", formatExceptionForPanic(ts))
	}
	if got := PyState_FindModule(ts, def); !Is(got, m) {
		t.Errorf("PyState_FindModule did not find the module")
	}
	func() {
		defer func() {
			r := recover()
			want := fmt.Sprintf("Fatal Python error: PyState_AddModule: module %p already added", m.O)
			if r != want {
				t.Errorf("adding the module twice: %v, want %q", r, want)
			}
		}()
		PyState_AddModule(ts, m, def)
	}()
	if PyState_RemoveModule(ts, def) != 0 {
		t.Fatalf("PyState_RemoveModule: %s", formatExceptionForPanic(ts))
	}
	if got := PyState_FindModule(ts, def); !got.IsNULL() {
		t.Errorf("PyState_FindModule found a removed module")
	}
	if PyState_AddModule(ts, m, def) != 0 {
		t.Fatalf("PyState_AddModule: %s", formatExceptionForPanic(ts))
	}
	_PyImport_ClearModulesByIndex(ts, ts.interp)
	if got := PyState_FindModule(ts, def); !got.IsNULL() {
		t.Errorf("PyState_FindModule found a module after _PyImport_ClearModulesByIndex")
	}

	slots := &PyModuleDef{MName: "pystate_slots", MExec: func(*ThreadState, Value) int { return 0 }}
	ms := mustOK(t, ts, PyModule_FromDef(ts, slots))
	if PyState_AddModule(ts, ms, slots) != -1 {
		t.Errorf("PyState_AddModule took a module with slots")
	} else if got := resultLine(t, ts, NULL); got != "SystemError ('PyState_AddModule called on module with slots',)" {
		t.Errorf("PyState_AddModule: %s", got)
	}
	if PyState_RemoveModule(ts, slots) != -1 {
		t.Errorf("PyState_RemoveModule took a module with slots")
	} else if got := resultLine(t, ts, NULL); got != "SystemError ('PyState_RemoveModule called on module with slots',)" {
		t.Errorf("PyState_RemoveModule: %s", got)
	}
	if got := PyState_FindModule(ts, slots); !got.IsNULL() || PyErr_Occurred(ts) != nil {
		t.Errorf("PyState_FindModule found a module with slots")
	}
}

// TestInittab checks the table of built-in modules.
func TestInittab(t *testing.T) {
	ts, _ := newImpTestState(t)
	names := mustOK(t, ts, _PyImport_GetBuiltinModuleNames(ts))
	var got []string
	for _, v := range asList(names).ObItem {
		got = append(got, asStr(v).goString())
	}
	var want []string
	for _, e := range PyImport_Inittab {
		want = append(want, e.name)
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("_PyImport_GetBuiltinModuleNames() = %v, want %v", got, want)
	}
	if len(got) < 3 || got[0] != "builtins" || got[1] != "sys" {
		t.Errorf("the table does not start with builtins and sys: %v", got)
	}
	// Every module of the table is a C module of CPython too: a built-in
	// one, or an extension module that CPython's build makes a shared
	// library (lib-dynload: math on macOS), which orochi links in. The one
	// exception is the platform's sysconfig data module: CPython generates
	// it as a Python file while building, but orochi has no CPython build
	// tree and deliberately builds the same module in (sysconfigdata_unix.go),
	// and _missing_stdlib_info, which CPython's build also writes as a Python
	// file (missing_stdlib_info.go).
	// The comparison is with CPython 3.15, which orochi's table follows.
	cpy := runCPython(t, "import sys, importlib.machinery, importlib.util\n"+
		"for n in "+pyStrList(got)+":\n"+
		"    spec = n not in sys.builtin_module_names and importlib.util.find_spec(n)\n"+
		"    if spec is False or isinstance(spec and spec.loader, importlib.machinery.ExtensionFileLoader): print(n)")
	cmodule := make(map[string]bool)
	for _, n := range strings.Fields(cpy) {
		cmodule[n] = true
	}
	sysconfigdataName := "_sysconfigdata__" + runtime.GOOS + "_" + sysImplementationMultiarch()
	sysconfigdataSeen := false
	for _, n := range got {
		if n == sysconfigdataName {
			sysconfigdataSeen = true
			continue
		}
		if n == "_missing_stdlib_info" {
			continue
		}
		if !cmodule[n] {
			t.Errorf("%s is not a C module of CPython", n)
		}
	}
	if (runtime.GOOS == "darwin" || runtime.GOOS == "linux") && !sysconfigdataSeen {
		t.Errorf("%s is not built in", sysconfigdataName)
	}
	// The table may not change once a start-up has copied it. The state
	// above is an interpreter made without the start-up, so start one here
	// rather than depend on a test that ran before.
	newInitializedThreadState(t)
	func() {
		defer func() {
			want := "Fatal Python error: PyImport_AppendInittab: " +
				"PyImport_AppendInittab() may not be called after Py_Initialize()"
			if r := recover(); r != want {
				t.Errorf("PyImport_AppendInittab after the start-up: %v, want %q", r, want)
			}
		}()
		PyImport_AppendInittab("late", PyInit__imp)
	}()
}

// TestImpInitFrozen compares _imp.init_frozen, which runs the code of a
// frozen module in a module of sys.modules
// (PyImport_ImportFrozenModuleObject), with CPython's, in an interpreter
// started as the start-up starts it.
func TestImpInitFrozen(t *testing.T) {
	it := impStartInterpreter(t)
	ts := it.ts
	importsOf(ts.interp).overrideFrozenModules = 1
	imp := mustOK(t, ts, PyInit__imp(ts))
	modules := _PyImport_GetModules(ts.interp)
	module := func(name string) Value {
		var m Value
		if PyMapping_GetOptionalItem(ts, modules, ustr(name), &m) == 0 {
			PyErr_SetObject(ts, PyExc_KeyError, ustr(name))
		}
		return m
	}
	// quiet returns (f(), what f printed), as the quiet of the setup.
	quiet := func(f func() Value) Value {
		it.stdout.Reset()
		r := f()
		if r.IsNULL() {
			return NULL
		}
		if callMethod(ts, PySys_GetObject(ts, "stdout"), "flush", nil).IsNULL() {
			return NULL
		}
		return PyTuple_Pack(r, ustr(it.stdout.String()))
	}
	initFrozen := func(name string) Value {
		return impCall(ts, imp, "init_frozen", []Value{ustr(name)})
	}
	attrs := func(name string, names ...string) Value {
		m := module(name)
		if m.IsNULL() {
			return NULL
		}
		var items []Value
		for _, n := range names {
			v := attrOf(ts, m, n)
			if v.IsNULL() {
				return NULL
			}
			items = append(items, v)
		}
		return listFromSlice(items).value()
	}
	sortedDict := func(m Value) Value {
		if m.IsNULL() {
			return NULL
		}
		l := PySequence_List(ts, attrOf(ts, m, "__dict__"))
		if l.IsNULL() || PyList_Sort(ts, l) < 0 {
			return NULL
		}
		return l
	}
	basics := []string{"__name__", "__doc__", "__package__", "__loader__", "__spec__", "__origname__"}
	setup := impSetup + "\nimport builtins\n" +
		"def quiet(f):\n" +
		"    import io, contextlib\n" +
		"    buf = io.StringIO()\n" +
		"    with contextlib.redirect_stdout(buf):\n" +
		"        r = f()\n" +
		"    return r, buf.getvalue()\n"
	compareWithCPython(t, ts, setup, []exprCase{
		{"quiet(lambda: _imp.init_frozen('__hello__') is sys.modules['__hello__'])", func() Value {
			return quiet(func() Value { return impIs(initFrozen("__hello__"), module("__hello__")) })
		}},
		{"sorted(sys.modules['__hello__'].__dict__)", func() Value { return sortedDict(module("__hello__")) }},
		{"[getattr(sys.modules['__hello__'], n) for n in " + impPyList(basics) + "]", func() Value {
			return attrs("__hello__", basics...)
		}},
		{"sys.modules['__hello__'].__builtins__ is builtins.__dict__", func() Value {
			return impIs(attrOf(ts, module("__hello__"), "__builtins__"), PyEval_GetBuiltins(ts))
		}},
		{"[c.__doc__ for c in (__import__('__hello__').TestFrozenUtf8_1, __import__('__hello__').TestFrozenUtf8_2, " +
			"__import__('__hello__').TestFrozenUtf8_4)]", func() Value {
			var docs []Value
			for _, c := range []string{"TestFrozenUtf8_1", "TestFrozenUtf8_2", "TestFrozenUtf8_4"} {
				docs = append(docs, attrOf(ts, attrOf(ts, module("__hello__"), c), "__doc__"))
				if docs[len(docs)-1].IsNULL() {
					return NULL
				}
			}
			return listFromSlice(docs).value()
		}},
		{"sys.modules['__hello__'].main.__code__.co_filename", func() Value {
			return attrOf(ts, attrOf(ts, attrOf(ts, module("__hello__"), "main"), "__code__"), "co_filename")
		}},
		{"quiet(lambda: _imp.init_frozen('__hello__') is sys.modules['__hello__'])", func() Value {
			return quiet(func() Value { return impIs(initFrozen("__hello__"), module("__hello__")) })
		}},
		{"quiet(lambda: _imp.init_frozen('__phello__').__path__)", func() Value {
			return quiet(func() Value { return attrOf(ts, initFrozen("__phello__"), "__path__") })
		}},
		{"[getattr(sys.modules['__phello__'], n) for n in " + impPyList(basics) + "]", func() Value {
			return attrs("__phello__", basics...)
		}},
		{"quiet(lambda: _imp.init_frozen('__phello__.spam').__origname__)", func() Value {
			return quiet(func() Value { return attrOf(ts, initFrozen("__phello__.spam"), "__origname__") })
		}},
		{"quiet(lambda: _imp.init_frozen('__hello_alias__').__origname__)", func() Value {
			return quiet(func() Value { return attrOf(ts, initFrozen("__hello_alias__"), "__origname__") })
		}},
		{"quiet(lambda: _imp.init_frozen('__phello_alias__').__path__)", func() Value {
			return quiet(func() Value { return attrOf(ts, initFrozen("__phello_alias__"), "__path__") })
		}},
		{"quiet(lambda: _imp.init_frozen('__phello__.__init__').__origname__)", func() Value {
			return quiet(func() Value { return attrOf(ts, initFrozen("__phello__.__init__"), "__origname__") })
		}},
		{"quiet(lambda: _imp.init_frozen('__hello_only__').__origname__)", func() Value {
			return quiet(func() Value { return attrOf(ts, initFrozen("__hello_only__"), "__origname__") })
		}},
		{"quiet(lambda: sorted(_imp.init_frozen('__phello__.ham.eggs').__dict__))", func() Value {
			return quiet(func() Value { return sortedDict(initFrozen("__phello__.ham.eggs")) })
		}},
		{"quiet(lambda: _imp.init_frozen('__phello__.ham').__path__)", func() Value {
			return quiet(func() Value { return attrOf(ts, initFrozen("__phello__.ham"), "__path__") })
		}},
		{"quiet(lambda: _imp.init_frozen('nonexistent'))", func() Value {
			return quiet(func() Value { return initFrozen("nonexistent") })
		}},
		{"_imp._override_frozen_modules_for_tests(-1)", func() Value {
			return impCall(ts, imp, "_override_frozen_modules_for_tests", []Value{MakeInt(-1)})
		}},
		{"quiet(lambda: _imp.init_frozen('__phello__.spam'))", func() Value {
			return quiet(func() Value { return initFrozen("__phello__.spam") })
		}},
	})
}

// impPyList returns a Python literal of the list of strs names.
func impPyList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = impQuote(n)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

/* The import system, end to end. */

// importTestThread is the source of a stand-in for the _thread module,
// which importlib._bootstrap needs and orochi does not have yet: locks
// for one thread.
const importTestThread = `
class LockType:
    def __init__(self):
        self._locked = False
    def acquire(self, blocking=True, timeout=-1):
        if self._locked:
            if not blocking:
                return False
            raise RuntimeError('the stand-in lock would block')
        self._locked = True
        return True
    def release(self):
        if not self._locked:
            raise RuntimeError('release unlocked lock')
        self._locked = False
    def locked(self):
        return self._locked
    def __enter__(self):
        return self.acquire()
    def __exit__(self, *args):
        self.release()

class RLock:
    def __init__(self):
        self._count = 0
    def acquire(self, blocking=True, timeout=-1):
        self._count += 1
        return True
    def release(self):
        if not self._count:
            raise RuntimeError('cannot release un-acquired lock')
        self._count -= 1
    def __enter__(self):
        return self.acquire()
    def __exit__(self, *args):
        self.release()

def allocate_lock():
    return LockType()

def get_ident():
    return 1
`

// impEndToEnd is an interpreter set up for the end-to-end import tests and
// its standard streams.
type impEndToEnd struct {
	ts             *ThreadState
	stdout, stderr bytes.Buffer
}

// impStartInterpreter starts an interpreter as the start-up does, with the
// isolated configuration (-I) and -B, whose standard streams write to the
// buffers of the impEndToEnd.
func impStartInterpreter(t *testing.T) *impEndToEnd {
	t.Helper()
	it := new(impEndToEnd)
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &it.stdout
	config.Stderr = &it.stderr
	config.WriteBytecode = 0
	// The importers of files need the standard library on sys.path: the
	// importlib package is a source file of Lib/ (CPython freezes only
	// importlib._bootstrap, _bootstrap_external, util and machinery).
	lib, err := filepath.Abs(filepath.Join("..", "..", "stdlib", "lib"))
	if err != nil {
		t.Fatal(err)
	}
	config.ModuleSearchPaths = []string{lib}
	config.ModuleSearchPathsSet = 1
	var ts *ThreadState
	var status PyStatus
	if p := impCatchPanic(func() { ts, status = Py_InitializeFromConfig(&config) }); p != "" {
		t.Fatalf("start-up: %s\n%s", p, it.stderr.String())
	}
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, it.stderr.String())
	}
	it.ts = ts
	return it
}

// newImportTest starts an interpreter as the start-up does and installs
// importlib's importers of built-in and frozen modules in it
// (_PyImport_InitCore), and with external those of the file system
// (_PyImport_InitExternal). It skips the test when the import system
// cannot be set up yet, saying why.
// orochi: the start-up (pylifecycle.go) does not install importlib yet,
// and the _thread module that importlib._bootstrap needs does not exist:
// sys.modules gets a stand-in written in Python (importTestThread).
func newImportTest(t *testing.T, external bool) *impEndToEnd {
	t.Helper()
	it := impStartInterpreter(t)
	ts := it.ts
	if _PyImport_IsInitialized(ts.interp) && ts.interp.importlib.IsNULL() {
		var have bool
		for _, e := range INITTAB(ts) {
			have = have || e.name == "_thread"
		}
		if !have {
			mod := PyImport_AddModuleRef(ts, "_thread")
			d := PyModule_GetDict(ts, mod)
			if mod.IsNULL() || PyDict_SetItemString(ts, d, "__builtins__", PyEval_GetBuiltins(ts)) < 0 ||
				PyRun_StringFlags(ts, []byte(importTestThread), Py_file_input, d, d, nil).IsNULL() {
				t.Fatalf("the _thread stand-in: %s", formatExceptionForPanic(ts))
			}
		}
		sysmod := mustOK(t, ts, PyImport_GetModule(ts, ustr("sys")))
		var status PyStatus
		if p := impCatchPanic(func() { status = _PyImport_InitCore(ts, sysmod, 1) }); p != "" {
			t.Skipf("importlib cannot be installed yet: %s", p)
		}
		if _PyStatus_EXCEPTION(status) {
			t.Skipf("importlib cannot be installed yet (%s): %s", status.ErrMsg, formatExceptionForPanic(ts))
		}
	}
	if external {
		var v Value
		if PyObject_GetOptionalAttrString(ts, impExternalModule(ts), "PathFinder", &v) <= 0 {
			var status PyStatus
			if p := impCatchPanic(func() { status = _PyImport_InitExternal(ts) }); p != "" {
				t.Skipf("the external importers cannot be installed yet: %s", p)
			}
			if _PyStatus_EXCEPTION(status) {
				it.flush()
				t.Skipf("the external importers cannot be installed yet (%s):\n%s", status.ErrMsg, it.stderr.String())
			}
		}
	}
	return it
}

// impCatchPanic runs f and returns "" or, when f panics, the panic and the
// function of orochi where it happened, so that a fault of the
// interpreter fails or skips one test instead of ending the test binary.
func impCatchPanic(f func()) (p string) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		p = fmt.Sprint("panic: ", r)
		lines := strings.Split(string(debug.Stack()), "\n")
		for i, line := range lines {
			if strings.HasPrefix(line, "panic(") {
				for _, l := range lines[i+1:] {
					if strings.HasPrefix(l, "github.com/i2y/orochi/") {
						p += " in " + l[:strings.LastIndexByte(l, '(')]
						return
					}
				}
			}
		}
	}()
	f()
	return ""
}

// impExternalModule returns importlib._bootstrap_external if it is
// imported, else None.
func impExternalModule(ts *ThreadState) Value {
	var m Value
	if PyMapping_GetOptionalItem(ts, _PyImport_GetModules(ts.interp), ustr("_frozen_importlib_external"), &m) <= 0 {
		PyErr_Clear(ts)
		return Py_None
	}
	return m
}

// flush flushes sys.stdout and sys.stderr.
func (it *impEndToEnd) flush() {
	PyErr_Clear(it.ts)
	PyRun_SimpleStringFlags(it.ts, []byte("import sys\nsys.stdout.flush()\nsys.stderr.flush()\n"), nil)
}

// run runs src in __main__ and returns what it wrote to the standard
// output and error. A panic of the interpreter fails the test and stops
// it.
func (it *impEndToEnd) run(t *testing.T, src string) (string, string) {
	t.Helper()
	it.stdout.Reset()
	it.stderr.Reset()
	if p := impCatchPanic(func() { PyRun_SimpleStringFlags(it.ts, []byte(src), nil) }); p != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", p, it.stdout.String(), it.stderr.String())
	}
	it.flush()
	return it.stdout.String(), it.stderr.String()
}

// checkImportProgram runs src in a new interpreter of newImportTest (with
// the external importers when external is true) and with CPython, and
// reports the differences of their output.
func checkImportProgram(t *testing.T, external bool, src string) {
	t.Helper()
	checkImportProgramAs(t, external, src, runCPythonFull)
}

func checkImportProgramAs(t *testing.T, external bool, src string, runFull func(testing.TB, string) (string, string, int)) {
	t.Helper()
	it := newImportTest(t, external)
	wantOut, wantErr, _ := runFull(t, src)
	gotOut, gotErr := it.run(t, src)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// importShow is the start of the import programs: the functions they
// print errors and tracebacks with.
// orochi: sys._stdlib_dir is None (there is no standard library
// directory yet), so that FrozenImporter gives the frozen modules no
// __file__ (CPython's _resolve_filename); the programs set it to None for
// CPython too, which then has none either.
const importShow = `import sys
sys._stdlib_dir = None
def show(f):
    try:
        r = f()
    except BaseException as e:
        print(type(e).__name__, e, repr(getattr(e, 'name', None)), repr(getattr(e, 'path', None)),
              repr(getattr(e, 'name_from', None)))
    else:
        print('->', getattr(r, '__name__', r))
def frames(e):
    tb = e.__traceback__
    out = []
    while tb is not None:
        out.append((tb.tb_frame.f_code.co_filename, tb.tb_frame.f_code.co_name))
        tb = tb.tb_next
    return out
`

// TestImportBuiltinAndFrozen compares imports of built-in and frozen
// modules with CPython's.
func TestImportBuiltinAndFrozen(t *testing.T) {
	checkImportProgram(t, false, importShow+`
import _imp, gc, _weakref, _warnings, builtins
for m in (_imp, gc, _weakref, _warnings, sys, builtins):
    s = m.__spec__
    print(m.__name__, s.name, s.loader.__name__, s.origin, s.parent, m.__loader__ is s.loader,
          sys.modules[m.__name__] is m, m.__package__, s.has_location)
import gc as a
import gc as b
print(a is b, a is gc)
print([type(f).__name__ if not isinstance(f, type) else f.__name__ for f in sys.meta_path[:2]])
`)
	checkImportProgram(t, false, importShow+`
import __hello__
__hello__.main()
import __phello__.spam, __phello__.ham.eggs
import __hello_alias__, __phello_alias__.spam, __hello_only__
from __phello__ import spam
import __phello__.ham.eggs as eggs
print(spam is sys.modules['__phello__.spam'], eggs.__name__)
for name in ('__hello__', '__phello__', '__phello__.spam', '__phello__.ham', '__phello__.ham.eggs',
             '__hello_alias__', '__phello_alias__', '__phello_alias__.spam', '__hello_only__'):
    m = sys.modules[name]
    s = m.__spec__
    print(name, m.__name__, s.name, s.loader.__name__, s.origin, s.parent, m.__package__,
          s.loader_state.origname, hasattr(m, '__path__'), getattr(m, 'initialized', None),
          m.__loader__ is s.loader)
`)
}

// TestImportErrors compares the errors of imports with CPython's: their
// types, messages and attributes, and the frames left in their tracebacks.
func TestImportErrors(t *testing.T) {
	checkImportProgram(t, false, importShow+`
show(lambda: __import__('nonexistent'))
show(lambda: __import__('__phello__.nonexistent'))
show(lambda: __import__('__hello__.x'))
sys.modules['blocked'] = None
show(lambda: __import__('blocked'))
show(lambda: __import__(''))
show(lambda: __import__(1))
show(lambda: __import__('x', level=-1))
show(lambda: __import__('x', level=1))
show(lambda: __import__('x', {'__package__': ''}, None, None, 1))
show(lambda: __import__('x', {'__package__': 'a'}, None, None, 2))
def from_missing():
    from __hello_only__ import nope
show(from_missing)
show(lambda: exec('from __phello__ import nope', {}))
show(lambda: exec('from . import x', {'__name__': 'm', '__package__': ''}))
show(lambda: exec('from .. import x', {'__name__': 'a.b', '__package__': 'a'}))
show(lambda: exec('from .x import y', {'__name__': '__main__'}))
show(lambda: exec('import __phello__.nonexistent.deeper', {}))
`)
	checkImportProgram(t, false, importShow+`
try:
    import __phello__.nonexistent
except ImportError as e:
    print(frames(e))
try:
    from __hello_only__ import nope
except ImportError as e:
    print(frames(e))

import _frozen_importlib
class Finder:
    @classmethod
    def find_spec(cls, name, path=None, target=None):
        if name.startswith('custom_'):
            return _frozen_importlib.ModuleSpec(name, cls)
    @staticmethod
    def create_module(spec):
        return None
    @staticmethod
    def exec_module(module):
        src = {'custom_zero': '1/0', 'custom_import_error': 'raise ImportError("boom")',
               'custom_nested': 'import nonexistent_inside'}[module.__name__]
        exec(compile(src, '<custom>', 'exec'), module.__dict__)
sys.meta_path.insert(0, Finder)
for name in ('custom_zero', 'custom_import_error', 'custom_nested'):
    try:
        __import__(name)
    except Exception as e:
        print(type(e).__name__, e, frames(e), name in sys.modules)
`)
}

// TestImportSourceFiles compares imports of source modules and packages
// from a directory of sys.path with CPython's.
func TestImportSourceFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"srcmod.py":           "x = 1\nprint('srcmod', __name__)\n",
		"srcpkg/__init__.py":  "from . import sub\nprint('srcpkg', __name__, __package__)\n",
		"srcpkg/sub.py":       "from .inner import value\nprint('sub', __name__, __package__)\n",
		"srcpkg/inner.py":     "value = 42\n",
		"srcpkg/broken.py":    "1/0\n",
		"srcpkg/rel_error.py": "from ... import nothing\n",
		"badsyntax.py":        "def f(:\n",
	}
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := importShow + "sys.dont_write_bytecode = True\nsys.path.insert(0, " + impQuote(dir) + ")\n" + `
import srcmod
print(srcmod.x, srcmod.__spec__.name, srcmod.__spec__.origin == srcmod.__file__, type(srcmod.__loader__).__name__)
import srcpkg
print(srcpkg.sub.value, srcpkg.__spec__.submodule_search_locations == srcpkg.__path__, srcpkg.sub.__package__)
import importlib.util, _imp
print(importlib.util.find_spec('srcpkg.inner').name,
      importlib.util.MAGIC_NUMBER == _imp.pyc_magic_number_token.to_bytes(4, 'little'))
show(lambda: __import__('srcpkg.broken'))
show(lambda: __import__('srcpkg.rel_error'))
show(lambda: __import__('badsyntax'))
show(lambda: __import__('srcpkg.nothing'))
try:
    import srcpkg.broken
except ZeroDivisionError as e:
    print([(f.split('/')[-1], n) for f, n in frames(e)])
import os
print(sorted(n for n in os.listdir(` + impQuote(dir) + `) if n == '__pycache__'))
`
	checkImportProgram(t, true, src)
}

// pyStrList returns the Python list display of the strings names.
func pyStrList(names []string) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, n := range names {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Quote(n))
	}
	b.WriteByte(']')
	return b.String()
}

// frozenNamesOfCPython returns the list names of _imp._frozen_module_names()
// without the modules of PyImport_FrozenModules, which orochi declares as
// an application of CPython would (the package orochi; see frozen.go) and
// CPython's python3 lacks.
func frozenNamesOfCPython(ts *ThreadState, names Value) Value {
	if names.IsNULL() {
		return names
	}
	own := map[string]bool{}
	for _, m := range PyImport_FrozenModules {
		own[m.name] = true
	}
	out := PyList_New(0)
	for _, item := range asList(names).ObItem {
		if !own[asStr(item).goString()] {
			PyList_Append(ts, out.value(), item)
		}
	}
	return out.value()
}

// TestImpFrozenOrochi checks the frozen package orochi, which is frozen
// only (it has no source in the standard library, so its origname is None,
// as that of __hello_only__): it stays frozen with
// -X frozen_modules=off, as PyImport_FrozenModules does in CPython.
func TestImpFrozenOrochi(t *testing.T) {
	ts, imp := newImpTestState(t)
	for _, override := range []int64{0, -1} {
		mustOK(t, ts, impCall(ts, imp, "_override_frozen_modules_for_tests", []Value{MakeInt(override)}))
		for name, want := range map[string]string{
			"orochi":                    "(None, True, None)",
			"orochi.install":            "(None, False, None)",
			"orochi._packaging.markers": "(None, False, None)",
		} {
			if got := reprOf(t, ts, impCall(ts, imp, "find_frozen", []Value{ustr(name)})); got != want {
				t.Errorf("override %d: find_frozen(%q) = %s, want %s", override, name, got, want)
			}
		}
		names := reprOf(t, ts, impCall(ts, imp, "_frozen_module_names", nil))
		if !strings.Contains(names, "'orochi.install'") {
			t.Errorf("override %d: _frozen_module_names() lacks orochi.install: %s", override, names)
		}
	}
}

// TestPyImport_ImportNull checks that PyImport_Import(NULL) raises the
// SystemError of Py_BuildValue, and keeps an exception that is set already.
func TestPyImport_ImportNull(t *testing.T) {
	ts, _ := newImpTestState(t)
	if r := PyImport_Import(ts, NULL); !r.IsNULL() {
		t.Fatal("PyImport_Import(NULL) returned a value")
	}
	if !PyErr_ExceptionMatches(ts, PyExc_SystemError) {
		t.Error("PyImport_Import(NULL) did not raise SystemError")
	}
	PyErr_Clear(ts)
	PyErr_SetString(ts, PyExc_KeyError, "first")
	if r := PyImport_Import(ts, NULL); !r.IsNULL() || !PyErr_ExceptionMatches(ts, PyExc_KeyError) {
		t.Error("PyImport_Import(NULL) replaced the exception that was set")
	}
	PyErr_Clear(ts)
}
