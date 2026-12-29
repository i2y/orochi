//go:build (darwin || linux) && !orochi_nopydantic && !orochi_noasyncpg && !orochi_nogreenlet && !orochi_nocryptography && !orochi_norpds

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPydocSearch checks that pydoc, which imports every built-in module,
// searches all modules when typing_extensions, which pydantic_core needs, is
// not there: the extension modules of the packages in the executable are no
// built-in modules.
func TestPydocSearch(t *testing.T) {
	out, ok := runPython(t, os.Args[0], nil, "-I", "-S", "-c", `
import importlib.util, pydoc, sys
print(importlib.util.find_spec('typing_extensions'), [n for n in sys.builtin_module_names if '.' in n])
pydoc.apropos('fnmatch')
pydoc.help('modules fnmatch')
`)
	const found = "fnmatch - Filename matching with shell patterns.\n"
	if !ok || !strings.HasPrefix(out, "None []\n") || strings.Count(out, found) != 2 {
		t.Errorf("ok=%v, output\n%s", ok, out)
	}
	if out, ok := runPython(t, os.Args[0], nil, "-E", "-s", "-S", "-m", "pydoc", "-k", "fnmatch"); !ok || !strings.Contains(out, found) {
		t.Errorf("pydoc -k: ok=%v, output\n%s", ok, out)
	}
}

// extensionProgram imports the extension modules of the packages in the
// executable in the ways that importlib has.
const extensionProgram = `
import _imp, importlib, importlib.util, inspect, pickle, sys
from importlib.machinery import BuiltinImporter
print([type(f).__name__ if not isinstance(f, type) else f.__name__ for f in sys.meta_path])
from pydantic_core import PydanticUndefined, TzInfo, Url
assert pickle.loads(pickle.dumps(Url)) is Url and pickle.loads(pickle.dumps(PydanticUndefined)) is PydanticUndefined
assert pickle.loads(pickle.dumps(TzInfo(60))) == TzInfo(60)
for name in ('pydantic_core._pydantic_core', 'asyncpg.pgproto.pgproto', 'asyncpg.protocol.record',
             'asyncpg.protocol._protocol', 'greenlet._greenlet', 'cryptography.hazmat.bindings._rust', 'rpds.rpds'):
    spec = importlib.util.find_spec(name)
    module = importlib.import_module(name)
    loader = spec.loader
    assert module.__spec__ == spec and module.__loader__ is loader and spec.name == name, spec
    assert (spec.origin, spec.has_location, spec.cached, spec.submodule_search_locations) == ('embedded', False, None, None), spec
    assert repr(module) == f"<module {name!r} (embedded)>", module
    assert module.__package__ == spec.parent == name.rpartition('.')[0]
    assert not hasattr(module, '__file__') and not hasattr(module, '__path__')
    assert (loader.is_package(name), loader.get_code(name), loader.get_source(name)) == (False, None, None)
    assert name not in sys.builtin_module_names and _imp.is_builtin(name) == 0 and BuiltinImporter.find_spec(name) is None
    assert loader.find_spec(name + 'x') is None and loader.find_spec('math') is None
    classes = {k: v for k, v in vars(module).items() if isinstance(v, type)}
    module.added = 1
    assert importlib.reload(module) is module and module.added == 1
    assert all(vars(module)[k] is v for k, v in classes.items())
    del sys.modules[name]
    again = importlib.import_module(name)
    assert again is not module and vars(again).keys() == vars(module).keys() - {'added'}, name
    sys.modules[name] = module
for args in (), (1,):
    try:
        loader.find_spec(*args)
    except TypeError as e:
        print(e)
for spec in 1, importlib.util.spec_from_loader('none.such', loader):
    try:
        loader.create_module(spec)
    except (AttributeError, ImportError) as e:
        print(type(e).__name__, e)
import asyncpg, greenlet, rpds
from cryptography.hazmat.primitives import hashes
print(greenlet.greenlet(lambda x: x + 1).switch(1), hashes.Hash(hashes.SHA256()).finalize().hex()[:8], asyncpg.Range(1, 2), rpds.List([1]))
print([sys.modules[n].__file__.startswith(sys.path[0]) for n in ('pydantic_core', 'asyncpg', 'greenlet', 'cryptography', 'rpds')])
`

const extensionOutput = `['BuiltinImporter', 'FrozenImporter', 'ExtensionImporter', 'PathFinder', 'PackageFinder', 'PackageFinder', 'PackageFinder', 'PackageFinder', 'PackageFinder']
find_spec() missing required argument 'fullname' (pos 1)
find_spec() argument 1 must be str, not int
AttributeError 'int' object has no attribute 'name'
ModuleNotFoundError none.such module not found
2 e3b0c442 <Range [1, 2)> List([1])
`

// TestEmbeddedExtensions runs extensionProgram with the packages of the
// executable, and with a folder that has the files of their wheels for
// CPython, whose extension modules orochi cannot load.
func TestEmbeddedExtensions(t *testing.T) {
	internal, err := filepath.Abs("../../internal")
	if err != nil {
		t.Fatal(err)
	}
	typing := filepath.Join(internal, "pydantic", "testdata", "site")
	program := func(paths ...string) string {
		return "import sys\nsys.path[:0] = '" + strings.Join(paths, "|") + "'.split('|')\n" + extensionProgram
	}
	run := func(name, src, last string) {
		out, ok := runPython(t, os.Args[0], nil, "-I", "-S", "-c", src)
		if want := extensionOutput + last; !ok || out != want {
			t.Errorf("%s: ok=%v, got\n%swant\n%s", name, ok, out, want)
		}
	}
	run("executable", program(typing), "[False, False, False, False, False]\n")

	site := t.TempDir()
	for _, name := range []string{"pydantic", "asyncpg", "greenlet", "cryptography", "rpds"} {
		if err := os.CopyFS(site, os.DirFS(filepath.Join(internal, name, "python"))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{
		"pydantic_core/_pydantic_core.cpython-315-darwin.so", "asyncpg/pgproto/pgproto.cpython-315-darwin.so",
		"asyncpg/protocol/record.cpython-315-darwin.so", "asyncpg/protocol/record/recordobj.h",
		"greenlet/_greenlet.cpython-315-darwin.so", "cryptography/hazmat/bindings/_rust.abi3.so", "rpds/rpds.cpython-315-darwin.so",
	} {
		file := filepath.Join(site, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("machine code"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("site", program(site, typing), "[True, True, True, True, True]\n")
}

// TestVerboseExtension checks the line of python -v for an extension module.
func TestVerboseExtension(t *testing.T) {
	out, ok := runPython(t, os.Args[0], nil, "-I", "-S", "-v", "-c", "import greenlet")
	if !ok || !strings.Contains(out, "\nimport 'greenlet._greenlet' # <importlib._embedded.ExtensionImporter object at 0x") {
		t.Errorf("ok=%v, output\n%s", ok, out)
	}
}

// TestExtensionImporterAtEnd calls the importer of the extension modules when
// the interpreter has let go of importlib: it raises, and the process goes on.
func TestExtensionImporterAtEnd(t *testing.T) {
	out, ok := runPython(t, os.Args[0], nil, "-I", "-S", "-c", `
import sys, greenlet
L = sys.modules['greenlet._greenlet'].__loader__
S = L.find_spec('greenlet._greenlet')
def hook(e, a, w=sys.__stderr__.write, L=L, S=S, m=sys.modules['greenlet._greenlet'], r=repr, ei=sys.exception):
    if e == 'cpython.PyInterpreterState_Clear':
        for f, x in (L.find_spec, S.name), (L.find_spec, 'x'), (L.create_module, S), (L.exec_module, m):
            try:
                w(r(f(x)) + '\n')
            except:
                w('raised: ' + r(ei()) + '\n')
sys.addaudithook(hook)
`)
	const raised = "raised: SystemError('null argument to internal routine')\n"
	if want := raised + "None\n" + raised + raised; !ok || out != want {
		t.Errorf("ok=%v, got\n%swant\n%s", ok, out, want)
	}
}
