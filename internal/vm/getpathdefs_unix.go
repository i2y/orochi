//go:build !windows

// The defaults of the path configuration's build constants on the
// platforms other than Windows (Modules/getpath.c of CPython 3.15.3).
// They are string variables initialized with constants so that a build
// can set them with -ldflags -X, as CPython's build sets the macros of
// Modules/getpath.c.

package vm

var (
	// DEFAULT_PROGRAM_NAME is the program name when the command line has
	// none (Modules/getpath.py), EXE_SUFFIX the suffix of executables,
	// and PLATLIBDIR the default of sys.platlibdir.
	DEFAULT_PROGRAM_NAME = "python3"
	EXE_SUFFIX           = ""
	PLATLIBDIR           = "lib"

	// PREFIX, EXEC_PREFIX, PYTHONPATH, VPATH, PYDEBUGEXT, PYWINVER and
	// ABI_THREAD are the build constants of getpath.py. VPATH is empty
	// in a build of orochi, which has no CPython build tree.
	PREFIX      = "/usr/local"
	EXEC_PREFIX = "/usr/local"
	PYTHONPATH  = ""
	VPATH       = ""
	PYDEBUGEXT  = ""
	PYWINVER    = ""
	ABI_THREAD  = ""
)
