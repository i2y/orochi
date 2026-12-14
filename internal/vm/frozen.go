// Translates Python/frozen.c of CPython 3.14.6: the tables of the frozen
// modules and of their aliases.
//
// orochi: a frozen module is its source (package internal/frozen, copied
// from CPython's Lib/ by tools/gen-frozen.sh) plus the marshaled code object
// that tools/gen-frozen-code makes at build time, as CPython's frozen.c holds
// the output of Programs/_freeze_module. import.go unmarshals the generated
// code when the module is first wanted (unmarshal_frozen_code); the source
// remains embedded for regeneration and as a fallback for a stale generated
// file.

package vm

// _frozen describes a frozen module (CPython's struct _frozen). orochi:
// source, the path of the module's source in internal/frozen, takes the
// place of code and size ("" is C's NULL code: the module is present but
// marked as unimportable), and frozenid, the module whose source it is,
// is the name of the array of code that CPython's entry points to
// (_Py_M__<frozenid>): the NAME of the code's file name "<frozen NAME>".
type _frozen struct {
	name      string // ASCII encoded string
	source    string
	frozenid  string
	isPackage bool
}

// FrozenModuleSpec describes a module whose source is frozen for a
// generator outside this package (tools/gen-frozen-code).
type FrozenModuleSpec struct {
	Name      string
	Source    string
	FrozenID  string
	IsPackage bool
}

// FrozenModuleSpecsForGeneration returns every frozen module, and getpath,
// which is frozen into the executable without being importable.
func FrozenModuleSpecsForGeneration() []FrozenModuleSpec {
	var out []FrozenModuleSpec
	for _, table := range [][]_frozen{bootstrap_modules, stdlib_modules, test_modules} {
		for _, m := range table {
			out = append(out, FrozenModuleSpec{m.name, m.source, m.frozenid, m.isPackage})
		}
	}
	out = append(out, FrozenModuleSpec{"getpath", "getpath.py", "getpath", false})
	return out
}

// _module_alias maps a frozen module to the module it is a copy of
// (CPython's struct _module_alias). orig is nil for none (C's NULL).
type _module_alias struct {
	name string // ASCII encoded string
	orig *string
}

// origName returns the orig of an alias whose original module is s.
func origName(s string) *string { return &s }

var bootstrap_modules = []_frozen{
	{"_frozen_importlib", "importlib/_bootstrap.py", "importlib._bootstrap", false},
	{"_frozen_importlib_external", "importlib/_bootstrap_external.py", "importlib._bootstrap_external", false},
	{"zipimport", "zipimport.py", "zipimport", false},
}

var stdlib_modules = []_frozen{
	// stdlib - startup, without site (python -S)
	{"abc", "abc.py", "abc", false},
	{"codecs", "codecs.py", "codecs", false},
	{"io", "io.py", "io", false},
	// stdlib - startup, with site
	{"_collections_abc", "_collections_abc.py", "_collections_abc", false},
	{"_sitebuiltins", "_sitebuiltins.py", "_sitebuiltins", false},
	{"genericpath", "genericpath.py", "genericpath", false},
	{"ntpath", "ntpath.py", "ntpath", false},
	{"posixpath", "posixpath.py", "posixpath", false},
	{"os", "os.py", "os", false},
	{"site", "site.py", "site", false},
	{"stat", "stat.py", "stat", false},
	// runpy - run module with -m
	{"importlib.util", "importlib/util.py", "importlib.util", false},
	{"importlib.machinery", "importlib/machinery.py", "importlib.machinery", false},
	{"runpy", "runpy.py", "runpy", false},
}

var test_modules = []_frozen{
	{"__hello__", "__hello__.py", "__hello__", false},
	{"__hello_alias__", "__hello__.py", "__hello__", false},
	{"__phello_alias__", "__hello__.py", "__hello__", true},
	{"__phello_alias__.spam", "__hello__.py", "__hello__", false},
	{"__phello__", "__phello__/__init__.py", "__phello__", true},
	{"__phello__.__init__", "__phello__/__init__.py", "__phello__", false},
	{"__phello__.ham", "__phello__/ham/__init__.py", "__phello__.ham", true},
	{"__phello__.ham.__init__", "__phello__/ham/__init__.py", "__phello__.ham", false},
	{"__phello__.ham.eggs", "__phello__/ham/eggs.py", "__phello__.ham.eggs", false},
	{"__phello__.spam", "__phello__/spam.py", "__phello__.spam", false},
	{"__hello_only__", "frozen_only.py", "frozen_only", false},
}

// _PyImport_FrozenBootstrap, _PyImport_FrozenStdlib and
// _PyImport_FrozenTest are the frozen modules of the import system, of the
// standard library and of the tests.
var (
	_PyImport_FrozenBootstrap = bootstrap_modules
	_PyImport_FrozenStdlib    = stdlib_modules
	_PyImport_FrozenTest      = test_modules
)

var aliases = []_module_alias{
	{"_frozen_importlib", origName("importlib._bootstrap")},
	{"_frozen_importlib_external", origName("importlib._bootstrap_external")},
	{"__hello_alias__", origName("__hello__")},
	{"__phello_alias__", origName("__hello__")},
	{"__phello_alias__.spam", origName("__hello__")},
	{"__phello__.__init__", origName("<__phello__")},
	{"__phello__.ham.__init__", origName("<__phello__.ham")},
	{"__hello_only__", nil},
}

// _PyImport_FrozenAliases are the aliases of the frozen modules.
var _PyImport_FrozenAliases = aliases

// PyImport_FrozenModules is the collection of frozen modules that an
// embedding application sets, nil for none: CPython's
// PyImport_FrozenModules, which is looked up before the others.
var PyImport_FrozenModules []_frozen
