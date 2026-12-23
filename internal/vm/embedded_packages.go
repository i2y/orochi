// Python packages that Go packages add to the interpreters of a program:
// files in an fs.FS, as a directory of site-packages holds them, with their
// .dist-info directory.
//
// orochi: none of this is CPython's. A package whose extension module is
// written in Go cannot come from a wheel, so its Python files are part of the
// executable, beside the module. AppendEmbeddedPackages is to them what
// PyImport_AppendInittab is to the module. Each interpreter gets a finder at
// the end of sys.meta_path, so that a package found on sys.path comes first
// and an import of anything else costs nothing. The finder answers
// importlib's find_spec for the names of the packages, and
// importlib.metadata's find_distributions. The files are served by the
// importer of the embedded standard library (embedded_stdlib.py) at a virtual
// directory in the standard library's, which is set up at the first import.

package vm

import (
	_ "embed"
	"io/fs"
	"path/filepath"
	"unsafe"
)

// An embeddedPackageSet is what one call of AppendEmbeddedPackages adds.
type embeddedPackageSet struct {
	dir   string
	files fs.FS
	names []string
}

// embeddedPackageSets are the sets of the program, in the order of the calls.
// Only init functions add to it.
var embeddedPackageSets []embeddedPackageSet

// AppendEmbeddedPackages adds the top-level packages names, whose files are in
// files, to every interpreter that starts later. dir is the name of the
// virtual directory that the modules' __file__ shows; it must be another one
// for each call. Call it from an init function.
func AppendEmbeddedPackages(dir string, files fs.FS, names ...string) {
	embeddedPackageSets = append(embeddedPackageSets, embeddedPackageSet{dir, files, names})
}

// embeddedPackagesFinder is the finder of one set in one interpreter.
type embeddedPackagesFinder struct {
	Object
	set *embeddedPackageSet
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
}

// installEmbeddedPackages appends the finders of the sets to sys.meta_path.
// It returns -1 with an exception set on error.
func installEmbeddedPackages(ts *ThreadState) int {
	if len(embeddedPackageSets) == 0 {
		return 0
	}
	metaPath := PySys_GetObject(ts, "meta_path")
	if metaPath.IsNULL() || !PyList_Check(metaPath) {
		PyErr_SetString(ts, PyExc_SystemError, "sys.meta_path is not a list")
		return -1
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
func embeddedPackagesRoot(ts *ThreadState, set *embeddedPackageSet) string {
	return filepath.Join(embeddedStdlibRoot(&ts.interp.config.PyConfig), set.dir)
}

// importer returns the globals of the importer of the files of f, which it
// sets up at the first call, or NULL with an exception set.
func (f *embeddedPackagesFinder) importer(ts *ThreadState) Value {
	if !f.globals.IsNULL() {
		return f.globals
	}
	files := f.set.files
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
	name, _ := PyUnicode_AsGoString(fullname)
	found := false
	for _, n := range f.set.names {
		if n == name {
			found = true
			break
		}
	}
	if !found {
		return Py_None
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
	return PyObject_CallOneArg(ts, find, context)
}
