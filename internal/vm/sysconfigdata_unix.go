//go:build darwin || linux

// The sysconfig data module of a POSIX build of CPython 3.15.3
// (Lib/sysconfig/__init__.py's _get_sysconfigdata_name and the
// _sysconfigdata_*.py file generated from the build's Makefile). orochi:
// there is no CPython configure or Makefile run, so the module is built
// in and build_time_vars holds the variables that mean something for an
// orochi build, not the hundreds of C compiler and CPython object-file
// variables of a CPython build; the C compiler's own are there for the
// build tools (see sysconfigdataCompiler). PREFIX, EXEC_PREFIX and PLATLIBDIR are
// the same -ldflags -X build constants getpath uses, read when the module
// is initialized so an installed orochi reports its own layout; TZPATH is
// configure.ac's default. SOABI uses sys.implementation.cache_tag because
// orochi has no CPython C ABI (and no dynamically loaded C extensions).
// The linux multiarch triplets are the GNU triplets described at
// sysImplementationMultiarch.

package vm

import (
	"runtime"
	"slices"
)

// sysconfigdataCompiler returns CC, CXX, CCSHARED, LDSHARED and
// LDCXXSHARED: the platform's C compiler, as CPython's configure finds it,
// without the flags of CPython's own build. orochi loads no C extensions,
// but build tools read these variables before they build one: setuptools'
// customize_compiler joins them as strings, and on macOS _osx_support's
// takes the first word of CC and CXX, so empty or missing ones make them
// fail with a TypeError or an IndexError. With the compiler named, the
// build of an extension fails when it compiles, or the extension is never
// imported (importlib.machinery.EXTENSION_SUFFIXES is empty), and a package
// whose C extensions are optional (markupsafe's speedups, for example) runs
// its Python code instead.
func sysconfigdataCompiler() (cc, cxx, ccshared, ldshared, ldcxxshared string) {
	if runtime.GOOS == "darwin" {
		return "clang", "clang++", "", "clang -bundle -undefined dynamic_lookup", "clang++ -bundle -undefined dynamic_lookup"
	}
	return "gcc", "g++", "-fPIC", "gcc -shared", "g++ -shared"
}

// sysconfigdataBuildTimeVars returns the build_time_vars dict of the
// platform's sysconfig data module.
func sysconfigdataBuildTimeVars(ts *ThreadState) Value {
	vars := PyDict_New()
	setString := func(key, value string) bool {
		return PyDict_SetItemString(ts, vars, key, PyUnicode_FromString(value)) == 0
	}
	setInt := func(key string, value int64) bool {
		return PyDict_SetItemString(ts, vars, key, PyLong_FromLong(value)) == 0
	}

	multiarch := sysImplementationMultiarch()
	version := "3.15"
	soabi := _PySys_ImplCacheTag + "-" + multiarch
	libdir := EXEC_PREFIX + "/" + PLATLIBDIR
	binpythonlibdir := libdir + "/python" + version
	scriptdir := PREFIX + "/" + PLATLIBDIR
	pythonlibdir := scriptdir + "/python" + version
	includedir := PREFIX + "/include"
	confincludedir := EXEC_PREFIX + "/include"
	configdir := pythonlibdir + "/config-" + version + "-" + multiarch
	cc, cxx, ccshared, ldshared, ldcxxshared := sysconfigdataCompiler()

	strings := map[string]string{
		"ABIFLAGS":           "",
		"ABI_THREAD":         ABI_THREAD,
		"AR":                 "ar",
		"ARFLAGS":            "rcs",
		"BINDIR":             EXEC_PREFIX + "/bin",
		"BINLIBDEST":         binpythonlibdir,
		"BLDSHARED":          ldshared,
		"CC":                 cc,
		"CCSHARED":           ccshared,
		"CFLAGS":             "",
		"CONFINCLUDEDIR":     confincludedir,
		"CONFINCLUDEPY":      confincludedir + "/python" + version,
		"CPPFLAGS":           "",
		"CXX":                cxx,
		"DATADIR":            PREFIX + "/share",
		"DESTLIB":            pythonlibdir,
		"DESTSHARED":         binpythonlibdir + "/lib-dynload",
		"EXE":                EXE_SUFFIX,
		"EXT_SUFFIX":         "." + soabi + ".so",
		"INCLUDEDIR":         includedir,
		"INCLUDEPY":          includedir + "/python" + version,
		"LDCXXSHARED":        ldcxxshared,
		"LDFLAGS":            "",
		"LDSHARED":           ldshared,
		"LIBDEST":            pythonlibdir,
		"LIBDIR":             libdir,
		"LIBPL":              configdir,
		"LIBRARY":            "",
		"LDLIBRARY":          "",
		"MACHDEP":            runtime.GOOS,
		"MULTIARCH":          multiarch,
		"MULTIARCH_CPPFLAGS": "-DMULTIARCH=\"" + multiarch + "\"",
		"PLATLIBDIR":         PLATLIBDIR,
		"prefix":             PREFIX,
		"exec_prefix":        EXEC_PREFIX,
		"host_prefix":        PREFIX,
		"host_exec_prefix":   EXEC_PREFIX,
		"SCRIPTDIR":          scriptdir,
		"SHLIB_SUFFIX":       ".so",
		"SOABI":              soabi,
		"TZPATH":             "/usr/share/zoneinfo:/usr/lib/zoneinfo:/usr/share/lib/zoneinfo:/etc/zoneinfo",
		"VERSION":            version,

		// configure's --with-builtin-hashlib-hashes: the hashes of the
		// built-in modules, which hashlib has without _hashlib.
		"PY_BUILTIN_HASHLIB_HASHES": "md5,sha1,sha2,sha3,blake2",
	}
	longDoubleSize := int64(8) // darwin/arm64
	if runtime.GOOS == "linux" || runtime.GOARCH == "amd64" {
		longDoubleSize = 16
	}

	// os.urandom has no descriptor of a random device: it uses getentropy()
	// on macOS and the getrandom() system call on Linux.
	getrandom := int64(0)
	if runtime.GOOS == "linux" {
		getrandom = 1
	}

	ints := map[string]int64{
		"ALIGNOF_LONG":                    8,
		"ALIGNOF_SIZE_T":                  8,
		"DOUBLE_IS_LITTLE_ENDIAN_IEEE754": 1,
		"ENABLE_IPV6":                     1,
		"HAVE_GETENTROPY":                 1,
		"HAVE_GETRANDOM":                  getrandom,
		"HAVE_GETRANDOM_SYSCALL":          getrandom,
		"HAVE_LONG_DOUBLE":                1,
		"PY_COERCE_C_LOCALE":              1,
		"PY_SSL_DEFAULT_CIPHERS":          1,
		"Py_DEBUG":                        0,
		"Py_ENABLE_SHARED":                0,
		"Py_GIL_DISABLED":                 0,
		"Py_HASH_ALGORITHM":               0,
		"SIZEOF_DOUBLE":                   8,
		"SIZEOF_FLOAT":                    4,
		"SIZEOF_INT":                      4,
		"SIZEOF_LONG":                     8,
		"SIZEOF_LONG_DOUBLE":              longDoubleSize,
		"SIZEOF_LONG_LONG":                8,
		"SIZEOF_OFF_T":                    8,
		"SIZEOF_PID_T":                    4,
		"SIZEOF_SHORT":                    2,
		"SIZEOF_SIZE_T":                   8,
		"SIZEOF_TIME_T":                   8,
		"SIZEOF_UINTPTR_T":                8,
		"SIZEOF_VOID_P":                   8,
		"SIZEOF_WCHAR_T":                  4,
		"SIZEOF__BOOL":                    1,
		"WITH_DOC_STRINGS":                1,
	}
	// Go maps iterate in a randomized order. build_time_vars is a Python
	// dict whose order is visible, so insert every key in sorted order,
	// as the generated file does.
	keys := make([]string, 0, len(strings)+len(ints))
	for key := range strings {
		keys = append(keys, key)
	}
	for key := range ints {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if value, ok := strings[key]; ok {
			if !setString(key, value) {
				return NULL
			}
		} else if !setInt(key, ints[key]) {
			return NULL
		}
	}
	return vars
}

// sysconfigdata_exec adds build_time_vars to the module.
func sysconfigdata_exec(ts *ThreadState, module Value) int {
	vars := sysconfigdataBuildTimeVars(ts)
	if vars.IsNULL() {
		return -1
	}
	return PyModule_Add(ts, module, "build_time_vars", vars)
}

var sysconfigdatamodule = PyModuleDef{
	MName:  "_sysconfigdata",
	MDoc:   "system configuration generated and used by the sysconfig module",
	MExec:  sysconfigdata_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// sysconfigdataModuleName is the name sysconfig computes for the data
// module (sys.abiflags is empty in orochi).
func sysconfigdataModuleName() string {
	return "_sysconfigdata__" + runtime.GOOS + "_" + sysImplementationMultiarch()
}

// PyInit__sysconfigdata makes the platform's sysconfig data module. The
// init function's Go name cannot contain the hyphens of a linux multiarch
// triplet.
func PyInit__sysconfigdata(ts *ThreadState) Value {
	def := sysconfigdatamodule
	def.MName = sysconfigdataModuleName()
	return PyModule_FromDef(ts, &def)
}

func init() {
	PyImport_AppendInittab(sysconfigdataModuleName(), PyInit__sysconfigdata)
}
