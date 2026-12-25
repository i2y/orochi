// orochi's importer of a standard library held in an fs.FS. It is modeled
// on zipimport: a path hook recognizes the virtual standard-library
// directory, and its loader provides source, data, filenames, packages and
// importlib.resources traversal. Embedded files have no modification time,
// so the optional cache uses checked-hash pyc files (PEP 552).

package vm

import (
	_ "embed"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// embeddedStdlibRel returns the relative standard-library path of the
// platform ("lib/python3.15" on POSIX, "Lib" on Windows), with the path
// separator of the platform.
func embeddedStdlibRel(config *PyConfig) string {
	if MS_WINDOWS {
		return "Lib"
	}
	platlibdir := PLATLIBDIR
	if config != nil && config.Platlibdir != nil && *config.Platlibdir != "" {
		platlibdir = *config.Platlibdir
	}
	return platlibdir + string(SEP) + "python3.15" + ABI_THREAD
}

// embeddedStdlibSplit splits path into the installation prefix and the
// path inside its standard-library directory when path is under a
// standard <prefix>/lib/python3.15 layout.
func embeddedStdlibSplit(config *PyConfig, path string) (prefix, inner string, ok bool) {
	rel := embeddedStdlibRel(config)
	sep := string(SEP)
	needle := sep + rel
	searchPath := path
	searchNeedle := needle
	if MS_WINDOWS {
		searchPath = strings.ReplaceAll(searchPath, "/", `\`)
		searchNeedle = strings.ReplaceAll(searchNeedle, "/", `\`)
		idx := strings.LastIndex(strings.ToLower(searchPath), strings.ToLower(searchNeedle))
		if idx < 0 {
			return "", "", false
		}
		return splitEmbeddedStdlibAt(path, idx, len(needle))
	}
	idx := strings.LastIndex(searchPath, searchNeedle)
	if idx < 0 {
		return "", "", false
	}
	return splitEmbeddedStdlibAt(path, idx, len(needle))
}

func splitEmbeddedStdlibAt(path string, idx, needleLen int) (prefix, inner string, ok bool) {
	sep := string(SEP)
	rest := path[idx+needleLen:]
	if rest != "" && !strings.HasPrefix(rest, sep) {
		return "", "", false
	}
	prefix = path[:idx]
	if prefix == "" && !MS_WINDOWS {
		prefix = sep
	}
	inner = strings.TrimPrefix(rest, sep)
	return prefix, inner, true
}

// embeddedRealStdlibAt reports whether prefix physically has either
// platform-independent landmark of getpath.py.
func embeddedRealStdlibAt(config *PyConfig, prefix string) bool {
	rel := embeddedStdlibRel(config)
	for _, name := range []string{"os.py", "os.pyc"} {
		path := getpath_joinpath_go(prefix, getpath_joinpath_go(rel, name))
		st, err := os.Stat(path)
		if err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// embeddedVirtualCandidate reports whether the embedded library may answer
// for a landmark under prefix. The virtual installation uses the build's
// installation prefix, as CPython's fallback path configuration does; a
// real installation found next to the executable or through PYTHONHOME is
// found by the unmodified search before that fallback. On Windows, where
// the build prefix is empty, the executable's own directory is the
// installation prefix, as it is for an installed python.exe.
func embeddedVirtualCandidate(config *PyConfig, prefix string) bool {
	if config == nil || config.EmbeddedStdlib == nil {
		return false
	}
	if PREFIX != "" && prefix == PREFIX {
		return true
	}
	if EXEC_PREFIX != "" && prefix == EXEC_PREFIX {
		return true
	}
	if MS_WINDOWS && config.Executable != nil && *config.Executable != "" {
		return prefix == filepath.Dir(*config.Executable)
	}
	return false
}

// embeddedVirtualIsFile answers getpath.py's isfile for the embedded
// library's platform-independent landmarks.
func embeddedVirtualIsFile(config *PyConfig, path string) bool {
	prefix, inner, ok := embeddedStdlibSplit(config, path)
	if !ok || !embeddedVirtualCandidate(config, prefix) {
		return false
	}
	if inner != "os.py" && inner != "os.pyc" {
		return false
	}
	rel := strings.ReplaceAll(inner, string(SEP), "/")
	st, err := fs.Stat(config.EmbeddedStdlib, rel)
	return err == nil && !st.IsDir()
}

// embeddedVirtualIsDir answers getpath.py's isdir for the embedded
// standard-library directory and its platform-dependent lib-dynload
// landmark. lib-dynload is virtual even though the fs.FS has no such
// directory: orochi's extension modules are built in. The testcapi build
// has extension modules, in a real lib-dynload (testcapi.go).
func embeddedVirtualIsDir(config *PyConfig, path string) bool {
	prefix, inner, ok := embeddedStdlibSplit(config, path)
	if ok {
		if !embeddedVirtualCandidate(config, prefix) {
			return false
		}
		if inner == "" {
			st, err := fs.Stat(config.EmbeddedStdlib, ".")
			return err == nil && st.IsDir()
		}
		if !MS_WINDOWS && !testcapiBuild && inner == "lib-dynload" {
			// A real but incomplete installation keeps CPython's exec_prefix
			// warning when the embedded library is only a fallback.
			if config.EmbeddedStdlibIsFallback && embeddedRealStdlibAt(config, prefix) {
				return false
			}
			return true
		}
		rel := strings.ReplaceAll(inner, string(SEP), "/")
		st, err := fs.Stat(config.EmbeddedStdlib, rel)
		return err == nil && st.IsDir()
	}
	if MS_WINDOWS {
		// Windows' platform-dependent landmark is <prefix>\DLLs, outside Lib.
		sep := string(SEP)
		suffix := sep + PLATLIBDIR
		if strings.HasSuffix(strings.ToLower(path), strings.ToLower(suffix)) {
			prefix := path[:len(path)-len(suffix)]
			if prefix == "" {
				prefix = sep
			}
			return embeddedVirtualCandidate(config, prefix)
		}
	}
	return false
}

// embeddedStdlibStat is _embedded_stat(name) of the standard library's
// importer: embeddedStat of the library.
func embeddedStdlibStat(ts *ThreadState, self Value, args []Value) Value {
	return embeddedStat(ts, ts.interp.config.EmbeddedStdlib, args)
}

// embeddedStat returns 1 for a file of fsys, 2 for a directory and 0 for
// nothing.
func embeddedStat(ts *ThreadState, fsys fs.FS, args []Value) Value {
	if len(args) != 1 || !PyUnicode_Check(args[0]) {
		PyErr_BadArgument(ts)
		return NULL
	}
	name, _ := PyUnicode_AsGoString(args[0])
	if k, ok := fsys.(interface{ EmbeddedKind(name string) int }); ok {
		return PyLong_FromLong(int64(k.EmbeddedKind(name)))
	}
	st, err := fs.Stat(fsys, name)
	if err != nil {
		return PyLong_FromLong(0)
	}
	if st.IsDir() {
		return PyLong_FromLong(2)
	}
	return PyLong_FromLong(1)
}

// An embeddedPycRead is the pyc file of the library that _embedded_read
// returned last on a thread, when the library is part of the executable:
// its name and the bytes object, which _embedded_code unmarshals without
// the verifier. static says that the bytes are those of the executable, not
// a copy (stringReader).
type embeddedPycRead struct {
	name   string
	data   Value
	static bool
}

// A stringReader is an fs.FS, as the embedded library's is, that can return
// what a file holds as a string that is part of the executable, and so
// takes no memory and is never freed. ReadString returns false for a file
// that it can only read as fs.ReadFile does, or not at all.
type stringReader interface {
	ReadString(name string) (string, bool)
}

// isEmbeddedPycName reports whether name is a file of a __pycache__
// directory of the library, such as json/__pycache__/__init__.orochi-315.pyc.
func isEmbeddedPycName(name string) bool {
	return strings.HasSuffix(name, ".pyc") && path.Base(path.Dir(name)) == "__pycache__"
}

// embeddedStdlibRead is _embedded_read(name) of the standard library's
// importer: embeddedRead of the library, which records the pyc files that
// _embedded_code may unmarshal without the verifier.
func embeddedStdlibRead(ts *ThreadState, self Value, args []Value) Value {
	config := &ts.interp.config.PyConfig
	return embeddedReadPyc(ts, config.EmbeddedStdlib, config.EmbeddedStdlibTrusted, args)
}

// embeddedReadPyc is embeddedRead, which records a pyc file for embeddedCode
// when the files are part of the executable.
func embeddedReadPyc(ts *ThreadState, fsys fs.FS, trusted bool, args []Value) Value {
	v, name, static := embeddedRead(ts, fsys, args)
	if !v.IsNULL() && trusted && isEmbeddedPycName(name) {
		ts.embeddedPyc = embeddedPycRead{name: name, data: v, static: static}
	}
	return v
}

// embeddedRead returns the contents of the file of fsys that args name, as
// bytes, or NULL with OSError raised, the name, and whether the bytes are
// part of the executable (stringReader).
func embeddedRead(ts *ThreadState, fsys fs.FS, args []Value) (v Value, name string, static bool) {
	if len(args) != 1 || !PyUnicode_Check(args[0]) {
		PyErr_BadArgument(ts)
		return NULL, "", false
	}
	name, _ = PyUnicode_AsGoString(args[0])
	if r, ok := fsys.(stringReader); ok {
		if data, ok := r.ReadString(name); ok {
			return PyBytes_FromString(data), name, true
		}
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		PyErr_SetString(ts, PyExc_OSError, err.Error())
		return NULL, name, false
	}
	return bytesFromSlice(data), name, false // the caller of ReadFile may keep the slice
}

// embeddedStdlibCode is _embedded_code(name, data): the code object of the
// bytecode file name of the library, unmarshaled from data[16:] without the
// marshal verifier, as the frozen modules are, when the library is part of
// the executable (EmbeddedStdlibTrusted) and data is the bytes object that
// the thread's last _embedded_read of a pyc file returned for name. The
// importer reads a pyc file once, checks its 16-byte header and unmarshals
// the rest, as CPython's SourceLoader.get_code does; that the bytes came
// from the library is what lets it skip the verifier. _embedded_code
// returns None otherwise, and for a name that is not a file of a
// __pycache__ directory: the importer then unmarshals data with
// marshal.loads, which verifies it.
func embeddedStdlibCode(ts *ThreadState, self Value, args []Value) Value {
	config := &ts.interp.config.PyConfig
	if len(args) == 2 {
		noteLibraryCode(ts, args[1])
	}
	return embeddedCode(ts, config.EmbeddedStdlibTrusted && config.EmbeddedStdlib != nil, args)
}

// embeddedCode is _embedded_code of files that are part of the executable, if
// trusted says so.
func embeddedCode(ts *ThreadState, trusted bool, args []Value) Value {
	if len(args) != 2 || !PyUnicode_Check(args[0]) || !PyBytes_Check(args[1]) {
		PyErr_BadArgument(ts)
		return NULL
	}
	name, _ := PyUnicode_AsGoString(args[0])
	last := ts.embeddedPyc
	ts.embeddedPyc = embeddedPycRead{}
	if !trusted || !isEmbeddedPycName(name) ||
		last.name != name || !Is(last.data, args[1]) {
		return Py_None
	}
	data := PyBytes_AS_STRING(args[1])
	if len(data) < 16 {
		return Py_None
	}
	co := PyMarshal_ReadTrustedObjectFromString(ts, data[16:], last.static)
	if co.IsNULL() {
		return NULL
	}
	if !PyCode_Check(co) {
		return Py_None
	}
	return co
}

// embeddedStdlibListdir is _embedded_listdir(name) of the standard
// library's importer: embeddedListdir of the library.
func embeddedStdlibListdir(ts *ThreadState, self Value, args []Value) Value {
	return embeddedListdir(ts, ts.interp.config.EmbeddedStdlib, args)
}

// embeddedListdir returns the names of the entries of the directory of
// fsys that args name, as a tuple, or NULL with OSError raised.
func embeddedListdir(ts *ThreadState, fsys fs.FS, args []Value) Value {
	if len(args) != 1 || !PyUnicode_Check(args[0]) {
		PyErr_BadArgument(ts)
		return NULL
	}
	name, _ := PyUnicode_AsGoString(args[0])
	if name == "" {
		name = "."
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		PyErr_SetString(ts, PyExc_OSError, err.Error())
		return NULL
	}
	items := make([]Value, 0, len(entries))
	for _, entry := range entries {
		items = append(items, PyUnicode_FromString(entry.Name()))
	}
	return PyTuple_Pack(items...)
}

func embeddedCacheRead(ts *ThreadState, self Value, args []Value) Value {
	if len(args) != 1 || !PyUnicode_Check(args[0]) {
		PyErr_BadArgument(ts)
		return NULL
	}
	name, _ := PyUnicode_AsGoString(args[0])
	var data []byte
	var err error
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: a sandboxed interpreter reads the host's cache, and
		// nothing else, through these functions, which its code can
		// reach (sandbox.go).
		data, err = sb.readCache(ts.interp.config.EmbeddedStdlibCacheDir, name)
	} else {
		data, err = os.ReadFile(name)
	}
	if err != nil {
		return Py_None
	}
	return bytesFromSlice(data)
}

func embeddedCacheWrite(ts *ThreadState, self Value, args []Value) Value {
	if len(args) != 2 || !PyUnicode_Check(args[0]) || !PyBytes_Check(args[1]) {
		PyErr_BadArgument(ts)
		return NULL
	}
	name, _ := PyUnicode_AsGoString(args[0])
	data := PyBytes_AS_STRING(args[1])
	if ts.interp.sandbox != nil {
		// orochi: a sandboxed interpreter never writes the cache, whose
		// bytecode other interpreters run (sandbox.go).
		return Py_False
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o777); err != nil {
		return Py_False
	}
	tmp, err := os.CreateTemp(filepath.Dir(name), ".tmp-orochi-*")
	if err != nil {
		return Py_False
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		tmp.Close()
		if !ok {
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(data); err != nil {
		return Py_False
	}
	if err := tmp.Close(); err != nil {
		return Py_False
	}
	if err := os.Rename(tmpName, name); err != nil {
		return Py_False
	}
	ok = true
	return Py_True
}

// embeddedStdlibPythonSource is the bootstrap of the fs.FS importer. Its
// marshaled code is in embedded_stdlib_code.go.
//
//go:embed embedded_stdlib.py
var embeddedStdlibPythonSource string

var embeddedStdlibMethods = []PyMethodDef{
	{MlName: "_embedded_stat", MlMeth: methFastcall(embeddedStdlibStat), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_read", MlMeth: methFastcall(embeddedStdlibRead), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_code", MlMeth: methFastcall(embeddedStdlibCode), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_listdir", MlMeth: methFastcall(embeddedStdlibListdir), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_cache_read", MlMeth: methFastcall(embeddedCacheRead), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_cache_write", MlMeth: methFastcall(embeddedCacheWrite), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_root_of", MlMeth: methFastcall(embeddedStdlibRootOf), MlFlags: METH_FASTCALL},
}

// embeddedStdlibRootOf is _embedded_root_of(path) of the standard library's
// importer: None, as the library has the root _embedded_root only.
func embeddedStdlibRootOf(ts *ThreadState, self Value, args []Value) Value {
	return Py_None
}

// embeddedStdlibRoot returns the virtual standard-library directory.
func embeddedStdlibRoot(config *PyConfig) string {
	if config.StdlibDir != nil && *config.StdlibDir != "" {
		return *config.StdlibDir
	}
	return filepath.Join(PREFIX, "lib", "python3.15")
}

// installEmbeddedStdlib installs the fs.FS importer before the encodings
// import. It returns -1 with an exception set on error.
func installEmbeddedStdlib(ts *ThreadState) int {
	config := &ts.interp.config.PyConfig
	if config.EmbeddedStdlib == nil {
		return 0
	}
	root := embeddedStdlibRoot(config)
	if config.EmbeddedStdlibIsFallback {
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			return 0
		}
	}

	path := PySys_GetObject(ts, "path")
	if path.IsNULL() || !PyList_Check(path) {
		PyErr_SetString(ts, PyExc_SystemError, "sys.path is not a list")
		return -1
	}
	rootValue := PyUnicode_FromString(root)
	seen := false
	for _, item := range asList(path).ObItem {
		if PyUnicode_Check(item) {
			s, _ := PyUnicode_AsGoString(item)
			if s == root {
				seen = true
				break
			}
		}
	}
	if !seen {
		if PyList_Append(ts, path, rootValue) < 0 {
			return -1
		}
	}

	if runEmbeddedBootstrap(ts, embeddedStdlibMethods, root, config.EmbeddedStdlibCacheDir).IsNULL() {
		return -1
	}
	return 0
}

// runEmbeddedBootstrap runs the bootstrap of the fs.FS importer
// (embedded_stdlib.py) in new globals, with the functions of methods, which
// read the files that it serves at root, and the bytecode cache directory
// cacheDir ("" for none). The bootstrap puts the importer's path hook first
// in sys.path_hooks. It returns the globals, or NULL with an exception set.
func runEmbeddedBootstrap(ts *ThreadState, methods []PyMethodDef, root, cacheDir string) Value {
	dict := PyDict_New()
	if dict.IsNULL() {
		return NULL
	}
	builtins := PyEval_GetBuiltins(ts)
	if builtins.IsNULL() || PyDict_SetItemString(ts, dict, "__builtins__", builtins) < 0 {
		return NULL
	}
	for i := range methods {
		m := &methods[i]
		fn := PyCFunction_NewEx(m, NULL, NULL)
		if fn.IsNULL() || PyDict_SetItemString(ts, dict, m.MlName, fn) < 0 {
			return NULL
		}
	}
	// The name belongs to importlib, as those of importlib._bootstrap and
	// importlib._bootstrap_external do, whose place this importer takes for the
	// embedded files: debuggers that skip the modules "importlib*" (pdb and bdb)
	// skip its frames too.
	vals := map[string]Value{
		"__name__":            PyUnicode_FromString("importlib._embedded"),
		"_embedded_root":      PyUnicode_FromString(root),
		"_embedded_cache_dir": PyUnicode_FromString(cacheDir),
		"_embedded_sep":       PyUnicode_FromString(string(os.PathSeparator)),
	}
	for name, value := range vals {
		if PyDict_SetItemString(ts, dict, name, value) < 0 {
			return NULL
		}
	}
	var co Value
	if embeddedStdlibBootstrapFingerprint == currentFrozenCodeFingerprint() {
		co = PyMarshal_ReadTrustedObjectFromString(ts, embeddedStdlibBootstrapMarshaled, true)
	} else {
		noteFrozenSourceCompilation()
		co = Py_CompileStringObject(ts, []byte(embeddedStdlibPythonSource), PyUnicode_FromString("<embedded stdlib>"), Py_file_input, nil, 0)
	}
	if co.IsNULL() {
		return NULL
	}
	if r := PyEval_EvalCode(ts, co, asDict(dict), dict); r.IsNULL() {
		return NULL
	}
	return dict
}

// The importer of the program of a binary that orochi-compile built
// (AOTMain). orochi: none of this is CPython's. It follows how CPython
// runs a zipapp (python app.pyz): the bootstrap of the standard library's
// importer runs again, with functions that read the program's files
// (PyConfig.EmbeddedProgram), and its path hook serves them at
// EmbeddedProgramRoot, the path of the executable, as zipimport serves the
// files of a zipapp at the path of the archive: the module pkg.mod of the
// program has the file <executable>/pkg/mod.py. Its importer has no
// bytecode cache, as zipimport writes none. orochi-compile puts the bytecode
// of the files beside them, which is part of the executable as the files are,
// so _embedded_code takes it without the verifier; a module without bytecode
// is compiled at each run.
//
// The program's packages (PyConfig.EmbeddedProgramPackages) are in
// directories of the files. They have entries at the end of sys.path, which
// the same path hook serves, and a finder on sys.meta_path that answers
// importlib.metadata (embedded_packages.go).

var embeddedProgramMethods = []PyMethodDef{
	{MlName: "_embedded_stat", MlMeth: methFastcall(embeddedProgramStat), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_read", MlMeth: methFastcall(embeddedProgramRead), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_code", MlMeth: methFastcall(embeddedProgramCode), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_listdir", MlMeth: methFastcall(embeddedProgramListdir), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_cache_read", MlMeth: methFastcall(embeddedCacheRead), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_cache_write", MlMeth: methFastcall(embeddedCacheWrite), MlFlags: METH_FASTCALL},
	{MlName: "_embedded_root_of", MlMeth: methFastcall(embeddedProgramRootOf), MlFlags: METH_FASTCALL},
}

// embeddedProgramRootIn returns the start of name, a path of the program's
// root or of a file in it, that is the root, or "" when name is no such
// path. The root may be written in another way than EmbeddedProgramRoot: a
// binary run as ./app has the root /cwd/./app, and the processes that the
// spawn method of multiprocessing starts from it are run as /cwd/app, get
// the sys.path of the first and the normalized path of the entry script.
func embeddedProgramRootIn(config *PyConfig, name string) string {
	root := config.EmbeddedProgramRoot
	if name == root || strings.HasPrefix(name, root+string(os.PathSeparator)) {
		return root
	}
	clean := filepath.Clean(root)
	if !strings.HasPrefix(filepath.Clean(name), clean) {
		return ""
	}
	base := filepath.Base(clean)
	for end := 0; ; {
		i := strings.Index(name[end:], base)
		if i < 0 {
			return ""
		}
		end += i + len(base)
		if (end == len(name) || os.IsPathSeparator(name[end])) && filepath.Clean(name[:end]) == clean {
			return name[:end]
		}
	}
}

// embeddedProgramRootOf is _embedded_root_of(path) of the program's
// importer: the program's root as path writes it, or None.
func embeddedProgramRootOf(ts *ThreadState, self Value, args []Value) Value {
	if len(args) != 1 || !PyUnicode_Check(args[0]) {
		PyErr_BadArgument(ts)
		return NULL
	}
	name, ok := PyUnicode_AsGoString(args[0])
	if root := embeddedProgramRootIn(&ts.interp.config.PyConfig, name); ok && root != "" {
		return PyUnicode_FromString(root)
	}
	return Py_None
}

func embeddedProgramStat(ts *ThreadState, self Value, args []Value) Value {
	return embeddedStat(ts, ts.interp.config.EmbeddedProgram, args)
}

func embeddedProgramRead(ts *ThreadState, self Value, args []Value) Value {
	return embeddedReadPyc(ts, ts.interp.config.EmbeddedProgram, true, args)
}

func embeddedProgramListdir(ts *ThreadState, self Value, args []Value) Value {
	return embeddedListdir(ts, ts.interp.config.EmbeddedProgram, args)
}

// embeddedProgramCode is _embedded_code(name, data) of the program's
// importer: the program's files are always part of the executable.
func embeddedProgramCode(ts *ThreadState, self Value, args []Value) Value {
	return embeddedCode(ts, true, args)
}

// installEmbeddedProgram installs the importer of the files of the program
// of an orochi-compile binary, after the standard library's. It returns -1
// with an exception set on error.
func installEmbeddedProgram(ts *ThreadState) int {
	config := &ts.interp.config.PyConfig
	if config.EmbeddedProgram == nil {
		return 0
	}
	dict := runEmbeddedBootstrap(ts, embeddedProgramMethods, config.EmbeddedProgramRoot, "")
	if dict.IsNULL() {
		return -1
	}
	ts.interp.embeddedProgramGlobals = dict
	if config.programFiles == nil {
		config.programFiles = newProgramFiles(config.EmbeddedProgram, config.EmbeddedProgramRoot)
	}
	ts.interp.programFiles = config.programFiles
	if len(config.EmbeddedProgramPackages) == 0 {
		return 0
	}
	path, metaPath := PySys_GetObject(ts, "path"), PySys_GetObject(ts, "meta_path")
	if path.IsNULL() || !PyList_Check(path) || metaPath.IsNULL() || !PyList_Check(metaPath) {
		PyErr_SetString(ts, PyExc_SystemError, "sys.path or sys.meta_path is not a list")
		return -1
	}
	dirs := make([]Value, 0, len(config.EmbeddedProgramPackages))
	for _, dir := range config.EmbeddedProgramPackages {
		if PyList_Append(ts, path, PyUnicode_FromString(joinEmbeddedProgramPath(config.EmbeddedProgramRoot, dir))) < 0 {
			return -1
		}
		dirs = append(dirs, PyUnicode_FromString(dir))
	}
	return PyList_Append(ts, metaPath, valueOf(&embeddedPackagesFinder{
		Object:  Object{ObType: &embeddedPackagesFinder_Type},
		set:     &embeddedPackageSet{},
		globals: dict,
		dirs:    PyTuple_Pack(dirs...),
	}))
}

// embeddedProgramMainLoader sets d's __loader__, the dict of __main__, to
// the loader of the program's entry script, whose file is filename: an
// _EmbeddedFileLoader of the program's importer, as set_main_loader sets
// it to a SourceFileLoader for a script on disk. It returns -1 with an
// exception set on error.
func embeddedProgramMainLoader(ts *ThreadState, d, filename Value) int {
	globals := ts.interp.embeddedProgramGlobals
	if globals.IsNULL() {
		PyErr_SetString(ts, PyExc_SystemError, "the importer of the program is not installed")
		return -1
	}
	loaderType := PyDict_GetItemString(ts, globals, "_EmbeddedFileLoader")
	if loaderType.IsNULL() {
		PyErr_SetString(ts, PyExc_SystemError, "the importer of the program has no _EmbeddedFileLoader")
		return -1
	}
	loader := PyObject_CallFunctionObjArgs(ts, loaderType, _Py_ID.__main__.value(), filename)
	if loader.IsNULL() {
		return -1
	}
	if PyDict_SetItemString(ts, d, "__loader__", loader) < 0 {
		return -1
	}
	return 0
}
