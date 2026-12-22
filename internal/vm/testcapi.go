//go:build testcapi

// The testcapi build: Go translations of the extension modules with which
// CPython's own tests reach the C API (_testcapi, _testlimitedcapi,
// _testinternalcapi and others, the files *_testcapi.go), whose functions
// call orochi's Go functions of the same names as C's. A normal build has
// none of it: the modules are not in the binary, not importable and not in
// sys.builtin_module_names.
//
// As in CPython, these modules are shared libraries, not built-in modules:
// importlib's ExtensionFileLoader finds a file with the suffix of
// extension modules on sys.path, and _imp.create_dynamic loads it
// (dynload_testcapi.go). The file is a stub, a line of text that names one
// of the libraries of this table, whose symbols are the functions
// PyInit_<name> and PyModExport_<name>. tools/build-testcapi.sh builds the
// tagged binary, <dir>/bin/orochi, and writes the stubs, which
// _imp._testcapi_stubs() gives, into <dir>/lib/python3.15/lib-dynload,
// where getpath finds them.

package vm

import "sort"

// testcapiBuild reports whether this binary has the test modules.
const testcapiBuild = true

// PyModInitFunction is the init function of an extension module: it
// returns a module (single-phase init) or a definition, an object of
// PyModuleDef_Type (multi-phase init).
type PyModInitFunction = func(ts *ThreadState) Value

// PyModExportFunction is the export function of an extension module: it
// returns the slots of the module.
type PyModExportFunction = func(ts *ThreadState) []PySlot

// testcapiLibraries are the libraries of the test modules, with their
// symbols: PyModInitFunction for PyInit_*, PyModExportFunction for
// PyModExport_*.
var testcapiLibraries = map[string]map[string]any{}

// testcapiLibrary adds a library. The Go file of a module calls it from
// an init function.
func testcapiLibrary(name string, symbols map[string]any) {
	if _, ok := testcapiLibraries[name]; ok {
		panic("orochi: the test library " + name + " is added twice")
	}
	testcapiLibraries[name] = symbols
}

// testcapiStubPrefix starts the line of a stub file.
const testcapiStubPrefix = "orochi test library: "

// _imp__testcapi_stubs is _imp._testcapi_stubs(), a function that only
// the testcapi build has: a dict of the names of the stub files and their
// contents.
func _imp__testcapi_stubs(ts *ThreadState, module Value) Value {
	var libs []string
	for lib := range testcapiLibraries {
		libs = append(libs, lib)
	}
	sort.Strings(libs)
	d := PyDict_New()
	for _, lib := range libs {
		if PyDict_SetItemString(ts, d, lib+_PyImport_DynLoadFiletab[0],
			PyUnicode_FromString(testcapiStubPrefix+lib+"\n")) < 0 {
			return NULL
		}
	}
	return d
}

// testcapiModule is a test module whose C code is in several files, each of
// which adds its functions and its types to the module: _testcapi,
// _testlimitedcapi and _testinternalcapi.
type testcapiModule struct {
	def   PyModuleDef
	inits []func(ts *ThreadState, mod Value) int
}

var (
	testcapi_module         = newTestcapiModule("_testcapi")
	testlimitedcapi_module  = newTestcapiModule("_testlimitedcapi")
	testinternalcapi_module = newTestcapiModule("_testinternalcapi")
)

// newTestcapiModule makes the module name, with multi-phase
// initialization, and its library.
func newTestcapiModule(name string) *testcapiModule {
	m := &testcapiModule{}
	m.def.MName = name
	m.def.MSlotsAny = []PyModuleDef_SlotAny{
		{Py_mod_abi, PyABIInfo_DEFAULT()},
		{Py_mod_exec, m.exec},
		{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
		{Py_mod_gil, Py_MOD_GIL_NOT_USED},
	}
	testcapiLibrary(name, map[string]any{
		"PyInit_" + name: PyModInitFunction(func(ts *ThreadState) Value { return PyModuleDef_Init(ts, &m.def) }),
	})
	return m
}

// add adds the functions methods to the module, and init, unless it is
// nil, to what the execution of the module runs. The Go file of a C file
// calls it from an init function (C's _PyTestCapi_Init_*).
func (m *testcapiModule) add(methods []PyMethodDef, init func(ts *ThreadState, mod Value) int) {
	m.def.MMethods = append(m.def.MMethods, methods...)
	if init != nil {
		m.inits = append(m.inits, init)
	}
}

// exec is the exec function of the module.
func (m *testcapiModule) exec(ts *ThreadState, mod Value) int {
	for _, init := range m.inits {
		if init(ts, mod) < 0 {
			return -1
		}
	}
	return 0
}
