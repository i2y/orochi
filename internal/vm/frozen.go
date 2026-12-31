// Translates Python/frozen.c of CPython 3.15.3: the tables of the frozen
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
	for _, table := range [][]_frozen{bootstrap_modules, stdlib_modules, test_modules, orochi_modules} {
		for _, m := range table {
			out = append(out, FrozenModuleSpec{m.name, m.source, m.frozenid, m.isPackage})
		}
	}
	out = append(out, FrozenModuleSpec{"getpath", "getpath.py", "getpath", false})
	m := truststore_macos
	out = append(out, FrozenModuleSpec{m.name, m.source, m.frozenid, m.isPackage})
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
	// pythonrun - interactive
	{"linecache", "linecache.py", "linecache", false},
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

// orochi_modules is the package orochi (internal/frozen/orochi), which
// exists only frozen: orochi.install, the installer of pylock.toml files,
// orochi.sync, which syncs the environment of a uv project with it,
// orochi.bundle, which makes one executable of a program, and the copy of
// packaging that the first uses. orochi is an application of the runtime
// that declares its own frozen modules, so they are PyImport_FrozenModules
// (below), which CPython looks up before the frozen modules of the standard
// library and whatever -X frozen_modules says, and lists in
// _imp._frozen_module_names(). Their aliases have no original name, as
// __hello_only__'s, so their specs have no file in the standard library.
var orochi_modules = []_frozen{
	{"orochi", "orochi/__init__.py", "orochi", true},
	{"orochi._anyio", "orochi/_anyio.py", "orochi._anyio", false},
	{"orochi._asgi", "orochi/_asgi.py", "orochi._asgi", false},
	{"orochi._async", "orochi/_async.py", "orochi._async", false},
	{"orochi._web", "orochi/_web.py", "orochi._web", false},
	{"orochi._wsgi", "orochi/_wsgi.py", "orochi._wsgi", false},
	{"orochi.bundle", "orochi/bundle.py", "orochi.bundle", false},
	{"orochi.install", "orochi/install.py", "orochi.install", false},
	{"orochi.serve", "orochi/serve.py", "orochi.serve", false},
	{"orochi.sync", "orochi/sync.py", "orochi.sync", false},
	{"orochi._packaging", "orochi/_packaging/__init__.py", "orochi._packaging", true},
	{"orochi._packaging._elffile", "orochi/_packaging/_elffile.py", "orochi._packaging._elffile", false},
	{"orochi._packaging._manylinux", "orochi/_packaging/_manylinux.py", "orochi._packaging._manylinux", false},
	{"orochi._packaging._musllinux", "orochi/_packaging/_musllinux.py", "orochi._packaging._musllinux", false},
	{"orochi._packaging._parser", "orochi/_packaging/_parser.py", "orochi._packaging._parser", false},
	{"orochi._packaging._tokenizer", "orochi/_packaging/_tokenizer.py", "orochi._packaging._tokenizer", false},
	{"orochi._packaging.markers", "orochi/_packaging/markers.py", "orochi._packaging.markers", false},
	{"orochi._packaging.pylock", "orochi/_packaging/pylock.py", "orochi._packaging.pylock", false},
	{"orochi._packaging.specifiers", "orochi/_packaging/specifiers.py", "orochi._packaging.specifiers", false},
	{"orochi._packaging.tags", "orochi/_packaging/tags.py", "orochi._packaging.tags", false},
	{"orochi._packaging.utils", "orochi/_packaging/utils.py", "orochi._packaging.utils", false},
	{"orochi._packaging.version", "orochi/_packaging/version.py", "orochi._packaging.version", false},
}

// truststore_macos is the module _macos of the package truststore on macOS,
// whose own is for ctypes. It is found by the name that it has in each copy of
// the package (truststoreFrozen), and is in no list.
var truststore_macos = _frozen{"truststore._macos", "orochi/_truststore.py", "orochi._truststore", false}

var aliases = []_module_alias{
	{"_frozen_importlib", origName("importlib._bootstrap")},
	{"_frozen_importlib_external", origName("importlib._bootstrap_external")},
	{"__hello_alias__", origName("__hello__")},
	{"__phello_alias__", origName("__hello__")},
	{"__phello_alias__.spam", origName("__hello__")},
	{"__phello__.__init__", origName("<__phello__")},
	{"__phello__.ham.__init__", origName("<__phello__.ham")},
	{"__hello_only__", nil},
	{"orochi", nil},
	{"orochi._anyio", nil},
	{"orochi._asgi", nil},
	{"orochi._async", nil},
	{"orochi._web", nil},
	{"orochi._wsgi", nil},
	{"orochi.bundle", nil},
	{"orochi.install", nil},
	{"orochi.serve", nil},
	{"orochi.sync", nil},
	{"orochi._packaging", nil},
	{"orochi._packaging._elffile", nil},
	{"orochi._packaging._manylinux", nil},
	{"orochi._packaging._musllinux", nil},
	{"orochi._packaging._parser", nil},
	{"orochi._packaging._tokenizer", nil},
	{"orochi._packaging.markers", nil},
	{"orochi._packaging.pylock", nil},
	{"orochi._packaging.specifiers", nil},
	{"orochi._packaging.tags", nil},
	{"orochi._packaging.utils", nil},
	{"orochi._packaging.version", nil},
}

// _PyImport_FrozenAliases are the aliases of the frozen modules.
var _PyImport_FrozenAliases = aliases

// PyImport_FrozenModules is the collection of frozen modules that an
// embedding application sets, nil for none: CPython's
// PyImport_FrozenModules, which is looked up before the others.
// orochi: the modules of the package orochi (orochi_modules).
var PyImport_FrozenModules = orochi_modules
