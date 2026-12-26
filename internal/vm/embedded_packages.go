// Python packages that Go packages add to the interpreters of a program:
// files in an fs.FS, as a directory of site-packages holds them, with their
// .dist-info directory.
//
// orochi: none of this is CPython's. A package whose extension module is
// written in Go cannot come from a wheel, so its Python files are part of the
// executable, beside the module. AppendEmbeddedPackages is to them what
// AppendEmbeddedExtension is to the module. Each interpreter gets a finder at
// the end of sys.meta_path, so that a package found on sys.path comes first
// and an import of anything else costs nothing. The finder answers
// importlib's find_spec for the names of the packages, and
// importlib.metadata's find_distributions. The files are served by the
// importer of the embedded standard library (embedded_stdlib.py) at a virtual
// directory in the standard library's, which is set up at the first import.
//
// The extension modules have an importer of their own, before the PathFinder:
// the packages have folders of stubs (.pyi) with the names of their extension
// modules, which the PathFinder takes for namespace packages.
//
// A module of a run (BuiltinModule) can have a set too, which only the
// interpreters of the run have. Its finder is before the PathFinder, which it asks
// itself: a package that is found on sys.path comes first there too, but not a
// namespace package. The folder that holds the Go source of an extension often has
// the name of the package, and is one when it is in the directory of the program.

package vm

import (
	_ "embed"
	"io/fs"
	"path/filepath"
	"slices"
	"unsafe"
)

// A PackageSet is a set of Python packages, as AppendEmbeddedPackages takes them:
// Names are the top-level packages and modules in Files, and Dir is the name of the
// virtual directory.
type PackageSet struct {
	Dir   string
	Files fs.FS
	Names []string
}

// embeddedPackageSets are the sets of the program, in the order of the calls.
// Only init functions add to it.
var embeddedPackageSets []PackageSet

// AppendEmbeddedPackages adds the top-level packages names, whose files are in
// files, to every interpreter that starts later. dir is the name of the
// virtual directory that the modules' __file__ shows; it must be another one
// for each call. Call it from an init function.
func AppendEmbeddedPackages(dir string, files fs.FS, names ...string) {
	embeddedPackageSets = append(embeddedPackageSets, PackageSet{dir, files, names})
}

// PyImport_IsPackageOfProgram reports whether name is a module of the standard
// library or a package of AppendEmbeddedPackages.
func PyImport_IsPackageOfProgram(name string) bool {
	return slices.Contains(_Py_stdlib_module_names, name) ||
		slices.ContainsFunc(embeddedPackageSets, func(set PackageSet) bool { return slices.Contains(set.Names, name) })
}

// embeddedPackagesFinder is the finder of one set in one interpreter.
type embeddedPackagesFinder struct {
	Object
	set *PackageSet
	// first says that the finder is before the PathFinder.
	first bool
	// globals are the globals of the importer's bootstrap, NULL until the
	// first import.
	globals Value
	// dirs is NULL, or the tuple of the directories of packages in the
	// program of an orochi-compile binary, whose importer globals are. Such a
	// finder has no names: the entries of sys.path find the modules.
	dirs Value
}

var embeddedPackagesFinder_Type TypeObject

func init() {
	embeddedPackagesFinder_Type = TypeObject{
		TpName:      "importlib._embedded.PackageFinder",
		TpBasicsize: int(unsafe.Sizeof(embeddedPackagesFinder{})),
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		TpDoc:       "Finder of the Python packages that are part of the executable.",
		TpMethods: []PyMethodDef{
			{MlName: "find_spec", MlMeth: methVarargsKw(embeddedPackagesFindSpec), MlFlags: METH_VARARGS | METH_KEYWORDS,
				MlDoc: "find_spec($self, /, fullname, path=None, target=None)\n--\n\nReturn the spec of one of the packages, or None."},
			{MlName: "find_distributions", MlMeth: methVarargsKw(embeddedPackagesFindDistributions), MlFlags: METH_VARARGS | METH_KEYWORDS,
				MlDoc: "find_distributions($self, /, context=None)\n--\n\nReturn the distributions of the packages that match context."},
		},
		TpGetset: []PyGetSetDef{
			// As the classes of the other finders of sys.meta_path have it:
			// programs look there for finders that are not the interpreter's.
			{Name: "__module__", Get: func(ts *ThreadState, _ Value, _ any) Value { return PyUnicode_FromString("importlib._embedded") }},
		},
		layout: layoutOf[embeddedPackagesFinder](0),
	}
	registerStaticType(&embeddedPackagesFinder_Type)

	embeddedExtensionImporter_Type = TypeObject{
		TpName:      "importlib._embedded.ExtensionImporter",
		TpBasicsize: int(unsafe.Sizeof(embeddedExtensionImporter{})),
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		TpDoc:       "Finder and loader of the extension modules of the packages that are part of the executable.",
		TpMethods: []PyMethodDef{
			{MlName: "find_spec", MlMeth: methVarargsKw(embeddedExtensionFindSpec), MlFlags: METH_VARARGS | METH_KEYWORDS,
				MlDoc: "find_spec($self, /, fullname, path=None, target=None)\n--\n\nReturn the spec of one of the extension modules, or None."},
			{MlName: "create_module", MlMeth: methO(func(ts *ThreadState, _, spec Value) Value {
				return embeddedExtensionCall(ts, "create_builtin", spec)
			}), MlFlags: METH_O,
				MlDoc: "create_module($self, spec, /)\n--\n\nCreate an extension module."},
			{MlName: "exec_module", MlMeth: methO(func(ts *ThreadState, _, module Value) Value {
				if embeddedExtensionCall(ts, "exec_builtin", module).IsNULL() {
					return NULL
				}
				return Py_None
			}), MlFlags: METH_O,
				MlDoc: "exec_module($self, module, /)\n--\n\nInitialize an extension module."},
			{MlName: "is_package", MlMeth: methO(func(*ThreadState, Value, Value) Value { return Py_False }), MlFlags: METH_O,
				MlDoc: "is_package($self, fullname, /)\n--\n\nReturn False as an extension module is never a package."},
			{MlName: "get_code", MlMeth: methO(func(*ThreadState, Value, Value) Value { return Py_None }), MlFlags: METH_O,
				MlDoc: "get_code($self, fullname, /)\n--\n\nReturn None as an extension module has no code object."},
			{MlName: "get_source", MlMeth: methO(func(*ThreadState, Value, Value) Value { return Py_None }), MlFlags: METH_O,
				MlDoc: "get_source($self, fullname, /)\n--\n\nReturn None as an extension module has no source code."},
		},
		TpGetset: []PyGetSetDef{
			{Name: "__module__", Get: func(ts *ThreadState, _ Value, _ any) Value { return PyUnicode_FromString("importlib._embedded") }},
		},
		layout: layoutOf[embeddedExtensionImporter](0),
	}
	registerStaticType(&embeddedExtensionImporter_Type)
}

// AppendEmbeddedExtension adds the extension module name, made by initfunc, of
// a package of AppendEmbeddedPackages to every interpreter that starts later.
// Unlike a module of PyImport_AppendInittab it is no built-in module: it
// is not in sys.builtin_module_names, as the extension module of a wheel is
// not. Call it from an init function.
func AppendEmbeddedExtension(name string, initfunc func(ts *ThreadState) Value) {
	PyImport_ExtendInittab([]_inittab{{name: name, initfunc: initfunc, embedded: true}})
}

// embeddedExtensionImporter is the finder and loader of the modules of
// AppendEmbeddedExtension, as BuiltinImporter is both for built-in modules.
type embeddedExtensionImporter struct {
	Object
}

var embeddedExtensionImporter_Type TypeObject

// installEmbeddedExtensions puts the importer of the extension modules into
// sys.meta_path, behind the importers of built-in and frozen modules and
// before the PathFinder, if the program has such modules. It returns -1 with
// an exception set on error.
func installEmbeddedExtensions(ts *ThreadState) int {
	if !slices.ContainsFunc(INITTAB(ts), func(e _inittab) bool { return e.embedded }) {
		return 0
	}
	metaPath := PySys_GetObject(ts, "meta_path")
	if metaPath.IsNULL() || !PyList_Check(metaPath) {
		PyErr_SetString(ts, PyExc_SystemError, "sys.meta_path is not a list")
		return -1
	}
	importer := &embeddedExtensionImporter{Object{ObType: &embeddedExtensionImporter_Type}}
	return PyList_Insert(ts, metaPath, 2, valueOf(importer))
}

func embeddedExtensionFindSpec(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var fullname, path, target Value
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "U|OO:find_spec", []string{"fullname", "path", "target"}, &fullname, &path, &target) {
		return NULL
	}
	if !slices.ContainsFunc(INITTAB(ts), func(e _inittab) bool {
		return e.embedded && _PyUnicode_EqualToASCIIString(asStr(fullname), e.name)
	}) {
		return Py_None
	}
	spec := PyObject_CallMethodObjArgs(ts, ts.interp.importlib, PyUnicode_FromString("ModuleSpec"), fullname, self)
	// There is no file. The origin is what the repr of the module shows, as
	// "frozen" is for a frozen module.
	if spec.IsNULL() || PyObject_SetAttrString(ts, spec, "origin", PyUnicode_FromString("embedded")) < 0 {
		return NULL
	}
	return spec
}

// embeddedExtensionCall calls the function name of _imp with arg as
// BuiltinImporter does: through _call_with_frames_removed, so that tracebacks
// do not show the frames of importlib.
func embeddedExtensionCall(ts *ThreadState, name string, arg Value) Value {
	if ts.interp.importlib.IsNULL() {
		// An audit hook or a destructor at the end of the interpreter.
		return null_error(ts)
	}
	imp := PyObject_GetAttrString(ts, ts.interp.importlib, "_imp")
	if imp.IsNULL() {
		return NULL
	}
	f := PyObject_GetAttrString(ts, imp, name)
	if f.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodObjArgs(ts, ts.interp.importlib, PyUnicode_FromString("_call_with_frames_removed"), f, arg)
}

// installEmbeddedPackages adds the importer of the extension modules to
// sys.meta_path, and the finders of the sets at its end.
// It returns -1 with an exception set on error.
func installEmbeddedPackages(ts *ThreadState) int {
	if installEmbeddedExtensions(ts) < 0 {
		return -1
	}
	var sets []*PackageSet // of the run
	if runtime := ts.interp.config.runtime; runtime != nil {
		sets = runtime.packageSets
	}
	if len(embeddedPackageSets) == 0 && len(sets) == 0 {
		return 0
	}
	metaPath := PySys_GetObject(ts, "meta_path")
	if metaPath.IsNULL() || !PyList_Check(metaPath) {
		PyErr_SetString(ts, PyExc_SystemError, "sys.meta_path is not a list")
		return -1
	}
	for _, set := range sets {
		finder := &embeddedPackagesFinder{Object: Object{ObType: &embeddedPackagesFinder_Type}, set: set, first: true}
		if PyList_Insert(ts, metaPath, 2, valueOf(finder)) < 0 {
			return -1
		}
	}
	for i := range embeddedPackageSets {
		finder := &embeddedPackagesFinder{Object: Object{ObType: &embeddedPackagesFinder_Type}, set: &embeddedPackageSets[i]}
		if PyList_Append(ts, metaPath, valueOf(finder)) < 0 {
			return -1
		}
	}
	return 0
}

// embeddedPackagesRoot returns the virtual directory of set.
func embeddedPackagesRoot(ts *ThreadState, set *PackageSet) string {
	return filepath.Join(embeddedStdlibRoot(&ts.interp.config.PyConfig), set.Dir)
}

// importer returns the globals of the importer of the files of f, which it
// sets up at the first call, or NULL with an exception set.
func (f *embeddedPackagesFinder) importer(ts *ThreadState) Value {
	if !f.globals.IsNULL() {
		return f.globals
	}
	files := f.set.Files
	methods := []PyMethodDef{
		{MlName: "_embedded_stat", MlMeth: methFastcall(func(ts *ThreadState, _ Value, args []Value) Value {
			return embeddedStat(ts, files, args)
		}), MlFlags: METH_FASTCALL},
		{MlName: "_embedded_read", MlMeth: methFastcall(func(ts *ThreadState, _ Value, args []Value) Value {
			v, _, _ := embeddedRead(ts, files, args)
			return v
		}), MlFlags: METH_FASTCALL},
		// The files have no bytecode of their own.
		{MlName: "_embedded_code", MlMeth: methFastcall(func(ts *ThreadState, _ Value, args []Value) Value {
			return embeddedCode(ts, false, args)
		}), MlFlags: METH_FASTCALL},
		{MlName: "_embedded_listdir", MlMeth: methFastcall(func(ts *ThreadState, _ Value, args []Value) Value {
			return embeddedListdir(ts, files, args)
		}), MlFlags: METH_FASTCALL},
		{MlName: "_embedded_cache_read", MlMeth: methFastcall(embeddedCacheRead), MlFlags: METH_FASTCALL},
		{MlName: "_embedded_cache_write", MlMeth: methFastcall(embeddedCacheWrite), MlFlags: METH_FASTCALL},
		{MlName: "_embedded_root_of", MlMeth: methFastcall(embeddedStdlibRootOf), MlFlags: METH_FASTCALL},
	}
	config := &ts.interp.config.PyConfig
	globals := runEmbeddedBootstrap(ts, methods, embeddedPackagesRoot(ts, f.set), config.EmbeddedStdlibCacheDir)
	if globals.IsNULL() {
		return NULL
	}
	if f.globals.IsNULL() {
		// The bootstrap runs Python code, in which another thread can have
		// been here.
		f.globals = globals
	}
	return f.globals
}

func embeddedPackagesFindSpec(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var fullname, path, target Value
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "U|OO:find_spec", []string{"fullname", "path", "target"}, &fullname, &path, &target) {
		return NULL
	}
	f := cast[embeddedPackagesFinder](self.O)
	if name, _ := PyUnicode_AsGoString(fullname); !slices.Contains(f.set.Names, name) {
		return Py_None
	}
	if f.first {
		spec := embeddedPackagesOnPath(ts, fullname)
		if spec.IsNULL() || !Is(spec, Py_None) {
			return spec
		}
	}
	globals := f.importer(ts)
	if globals.IsNULL() {
		return NULL
	}
	hook := PyDict_GetItemString(ts, globals, "_embedded_path_hook")
	if hook.IsNULL() {
		PyErr_SetString(ts, PyExc_SystemError, "the importer of the embedded packages has no path hook")
		return NULL
	}
	importer := PyObject_CallOneArg(ts, hook, PyUnicode_FromString(embeddedPackagesRoot(ts, f.set)))
	if importer.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodObjArgs(ts, importer, PyUnicode_FromString("find_spec"), fullname)
}

// embeddedPackagesOnPath returns the spec that the PathFinder has for the top-level
// module fullname, or None when it has none or that of a namespace package.
func embeddedPackagesOnPath(ts *ThreadState, fullname Value) Value {
	finder := _PyImport_GetImportlibExternalLoader(ts, "PathFinder")
	if finder.IsNULL() {
		return NULL
	}
	spec := PyObject_CallMethodObjArgs(ts, finder, PyUnicode_FromString("find_spec"), fullname)
	if spec.IsNULL() || Is(spec, Py_None) {
		return spec
	}
	loader := PyObject_GetAttrString(ts, spec, "loader")
	if loader.IsNULL() || Is(loader, Py_None) {
		return loader
	}
	return spec
}

// embeddedPackagesSource defines, in the globals of the importer, the
// function _find_distributions of the finders.
//
//go:embed embedded_packages.py
var embeddedPackagesSource string

func embeddedPackagesFindDistributions(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	context := Py_None
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "|O:find_distributions", []string{"context"}, &context) {
		return NULL
	}
	globals := cast[embeddedPackagesFinder](self.O).importer(ts)
	if globals.IsNULL() {
		return NULL
	}
	find := PyDict_GetItemString(ts, globals, "_find_distributions")
	if find.IsNULL() {
		co := Py_CompileStringObject(ts, []byte(embeddedPackagesSource), PyUnicode_FromString("<embedded packages>"), Py_file_input, nil, 0)
		if co.IsNULL() || PyEval_EvalCode(ts, co, asDict(globals), globals).IsNULL() {
			return NULL
		}
		find = PyDict_GetItemString(ts, globals, "_find_distributions")
		if find.IsNULL() {
			PyErr_SetString(ts, PyExc_SystemError, "the importer of the embedded packages has no _find_distributions")
			return NULL
		}
	}
	if dirs := cast[embeddedPackagesFinder](self.O).dirs; !dirs.IsNULL() {
		return PyObject_CallFunctionObjArgs(ts, PyDict_GetItemString(ts, globals, "_find_program_distributions"), dirs, context)
	}
	return PyObject_CallFunctionObjArgs(ts, find, context, PyBool_FromLong(cast[embeddedPackagesFinder](self.O).first))
}
