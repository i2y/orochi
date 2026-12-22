//go:build testcapi

package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTestcapiModules loads every library of the testcapi build from a stub
// file, as tools/build-testcapi.sh writes them, and calls the functions
// test_* of _testcapi, _testlimitedcapi and _testinternalcapi, as CPython's
// test_capi.test_misc does. It needs no CPython.
func TestTestcapiModules(t *testing.T) {
	dir := t.TempDir()
	for lib := range testcapiLibraries {
		if err := os.WriteFile(filepath.Join(dir, lib+_PyImport_DynLoadFiletab[0]), []byte(testcapiStubPrefix+lib+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ts := newInitializedThreadState(t)
	ns := PyDict_New()
	PyDict_SetItemString(ts, ns, "__builtins__", ts.interp.builtins.value())
	PyDict_SetItemString(ts, ns, "directory", PyUnicode_FromString(dir))
	failures := PyList_New(0).value()
	PyDict_SetItemString(ts, ns, "failures", failures)
	src := `
import importlib, os, sys, warnings
warnings.simplefilter('ignore')
sys.path.insert(0, directory)
names = sorted(name.partition('.')[0] for name in os.listdir(directory))
assert '_testcapi' in names, names
for name in names:
    assert name not in sys.builtin_module_names, name
    try:
        module = importlib.import_module(name)
        assert module.__file__.startswith(directory), module
    except BaseException as e:
        failures.append(f'import {name}: {type(e).__name__}: {e}')
        continue
    if name not in ('_testcapi', '_testlimitedcapi', '_testinternalcapi'):
        continue
    tests = [n for n in dir(module) if n.startswith('test_')]
    assert tests, name
    for n in tests:
        try:
            getattr(module, n)()
        except BaseException as e:
            failures.append(f'{name}.{n}: {type(e).__name__}: {e}')
`
	if PyRun_StringFlags(ts, []byte(src), Py_file_input, ns, ns, nil).IsNULL() {
		PyErr_Print(ts)
		t.Fatal("the source raised an exception")
	}
	var lines []string
	for _, failure := range asList(failures).ObItem {
		lines = append(lines, asStr(failure).goString())
	}
	if len(lines) > 0 {
		t.Errorf("%d failures:\n%s", len(lines), strings.Join(lines, "\n"))
	}
}
