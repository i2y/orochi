// Translates the parts of Python/initconfig.c and Python/preconfig.c of
// CPython 3.15.3 (with the types of Include/cpython/initconfig.h and
// Include/internal/pycore_initconfig.h) that a run of the command line
// needs: PyStatus, PyConfig and PyPreConfig, the parsing of the command
// line and its usage texts, and the environment variables.
//
// orochi: how this differs from CPython, and what is left out:
//   - Strings are wide strings in CPython: the command line and the
//     environment decoded with Py_DecodeLocale. Here they are generalized
//     UTF-8 (internal/gutf8), which PyUnicode_FromString takes: see
//     Py_DecodeLocale. A string that may be NULL in C is a *string, a
//     PyWideStringList is a []string.
//   - CPython reads the environment with getenv(); orochi reads
//     PyConfig.Environ (nil: the process's environment), so the functions
//     that read it take it as an argument where the C ones do not.
//   - There is no process-wide state: the global configuration variables
//     (Py_VerboseFlag, ...), Py_GETENV, config_get_global_vars,
//     config_set_global_vars, preconfig_get_global_vars and
//     preconfig_set_global_vars, PySys_AddWarnOption and PySys_AddXOption
//     before the initialization (_PySys_ReadPreinitWarnOptions,
//     _PySys_ReadPreinitXOptions), and the PyInitConfig API are left out.
//     PyConfig_Get and PyConfig_Set are in capi_config_testcapi.go,
//     _PyConfig_AsDict and _PyConfig_FromDict in configdict.go. The
//     pre-initialization is per run (see _PyRuntimeState in
//     pylifecycle.go).
//   - The locale: the C library's LC_CTYPE locale, which the
//     pre-initialization sets and coerces (PEP 538), is emulated for each
//     run (pylifecycle.go's setlocale, over fileutils.go's C library on
//     darwin and linux: see initconfig_unix.go). It chooses the error
//     handler of the standard streams and, when the UTF-8 Mode (PEP 540) is
//     off, their encoding (config_get_locale_encoding) and, on linux as in
//     CPython, that of the command line, the environment and the file
//     names (Py_DecodeLocale, config_get_fs_encoding).
//   - The memory allocators: PYTHONMALLOC is checked, with its error, but
//     selects nothing. The C streams are not set up (config_init_stdio:
//     orochi's standard streams are Go writers).
//   - The global path configuration of Python/pathconfig.c does not
//     exist: Py_SetPath, Py_SetProgramName and Py_SetPythonHome are not
//     translated. Modules/getpath.c and the conversions of PyConfig that
//     it uses are getpath.go and configdict.go.
//   - The options of builds that orochi is not: Py_DEBUG (-X presite),
//     Py_STATS, Py_TRACE_REFS and the free-threaded build (PYTHON_GIL and
//     -X gil fail as in a build with the GIL, which orochi has), and the
//     legacy Windows options (PYTHONLEGACYWINDOWSFSENCODING,
//     PYTHONLEGACYWINDOWSSTDIO), which are read on Windows but change
//     nothing.

package vm

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/gutf8"
)

/* --- Command line options --------------------------------------- */

/*
 * Help text markup (matching Lib/_colorize.py Argparse theme).
 *
 * Color spans, #X{...}  where "}" resets to default color:
 *   #b{...}  label              bold yellow
 *   #B{...}  summary label      yellow
 *   #E{...}  env var (primary)  bold cyan
 *   #e{...}  env var reference  cyan
 *   #h{...}  heading            bold blue
 *   #L{...}  long option        bold cyan
 *   #s{...}  short option       bold green
 *   #S{...}  summary short opt  green
 *
 * Runtime substitutions (no "{" follows):
 *   #P  program name (bold magenta)
 *   #D  path separator (DELIM)
 *   #H  PYTHONHOMEHELP default search path
 *
 * fprint_help walks the string, expanding color codes only when colorize=1
 * and substituting runtime values regardless.
 */

// _Py_can_colorize reports whether the help written to f can have ANSI
// color codes (Lib/_colorize.py:can_colorize). orochi: f is the run's Go
// writer; the Windows console mode check is left out with the Windows
// console.
func _Py_can_colorize(config *PyConfig, f io.Writer) int {
	env := _Py_GetEnv(config.Environ, config.UseEnvironment, "PYTHON_COLORS")
	if env != "" {
		if env == "0" {
			return 0
		}
		if env == "1" {
			return 1
		}
	}
	if _, ok := getenv(config.Environ, "NO_COLOR"); ok {
		return 0
	}
	if _, ok := getenv(config.Environ, "FORCE_COLOR"); ok {
		return 1
	}
	if env, ok := getenv(config.Environ, "TERM"); ok && env == "dumb" {
		return 0
	}
	return b2i(stdioIsatty(f))
}

// fprint_help walks help text, expanding markup:
//
//   - #X{...}: color span (only emitted when colorize is set; '}' resets)
//   - #X: runtime substitution (program name, DELIM, PYTHONHOMEHELP)
//
// See the markup table above.
func fprint_help(runtime *_PyRuntimeState, f io.Writer, text string, colorize int, program *string) {
	for i := 0; i < len(text); {
		if text[i] == '#' && i+1 < len(text) {
			code := text[i+1]
			if i+2 < len(text) && text[i+2] == '{' {
				/* Color span open */
				var seq string
				switch code {
				case 'h': // heading
					seq = "\x1b[1;34m"
				case 'E': // env var primary
					seq = "\x1b[1;36m"
				case 'e': // env var reference
					seq = "\x1b[36m"
				case 'L': // long option
					seq = "\x1b[1;36m"
				case 'b': // label
					seq = "\x1b[1;33m"
				case 'B': // summary label
					seq = "\x1b[33m"
				case 's': // short option
					seq = "\x1b[1;32m"
				case 'S': // summary short option
					seq = "\x1b[32m"
				}
				if colorize != 0 && seq != "" {
					cfputs(seq, f)
				}
				i += 3 // skip "#X{"
				continue
			}
			/* Runtime substitution */
			switch code {
			case 'P': // program name with bold magenta
				if colorize != 0 {
					cfputs("\x1b[1;35m", f)
				}
				if program != nil {
					if str := Py_EncodeLocale(runtime, *program, nil); str != nil {
						cfputs(*str, f)
					}
				}
				if colorize != 0 {
					cfputs("\x1b[0m", f)
				}
			case 'D':
				cfputs(string(DELIM), f)
			case 'H':
				cfputs(PYTHONHOMEHELP, f)
			default: // unknown: emit literally
				cfputs("#"+string(code), f)
			}
			i += 2 // skip "#X"
			continue
		}
		if text[i] == '}' {
			if colorize != 0 {
				cfputs("\x1b[0m", f)
			}
			i++
			continue
		}
		cfputs(text[i:i+1], f)
		i++
	}
}

/* Short usage message */
const usage_line = "#h{usage:} #P [#S{option}] #S{...} " +
	"[#S{-c} #B{cmd} | #S{-m} #B{mod} | #S{file} | #S{-}] " +
	"[#S{arg}] #S{...}\n"

/* Long help message */
/* Lines sorted by option name; keep in sync with usage_envvars below */
const usage_help = "#h{Options (and corresponding environment variables):}\n" +
	"#s{-b}     : issue warnings about converting bytes/bytearray to str and comparing\n" +
	"         bytes/bytearray with str or bytes with int. (#S{-bb}: issue errors)\n" +
	"         deprecated since 3.15 and will become no-op in 3.17.\n" +
	"#s{-B}     : don't write .pyc files on import; also #e{PYTHONDONTWRITEBYTECODE}#B{=x}\n" +
	"#s{-c} #b{cmd} : program passed in as string (terminates option list)\n" +
	"#s{-d}     : turn on parser debugging output (for experts only, only works on\n" +
	"         debug builds); also #e{PYTHONDEBUG}#B{=x}\n" +
	"#s{-E}     : ignore #e{PYTHON*} environment variables (such as #e{PYTHONPATH})\n" +
	"#s{-h}     : print this help message and exit (also #S{-?} or #e{--help})\n" +
	"#s{-i}     : inspect interactively after running script; forces a prompt even\n" +
	"         if stdin does not appear to be a terminal; also #e{PYTHONINSPECT}#B{=x}\n" +
	"#s{-I}     : isolate Python from the user's environment (implies #S{-E}, #S{-P} and #S{-s})\n" +
	"#s{-m} #b{mod} : run library module as a script (terminates option list)\n" +
	"#s{-O}     : remove assert and __debug__-dependent statements; add .opt-1 before\n" +
	"         .pyc extension; also #e{PYTHONOPTIMIZE}#B{=x}\n" +
	"#s{-OO}    : do #S{-O} changes and also discard docstrings; add .opt-2 before\n" +
	"         .pyc extension\n" +
	"#s{-P}     : don't prepend a potentially unsafe path to sys.path; also\n" +
	"         #e{PYTHONSAFEPATH}\n" +
	"#s{-q}     : don't print version and copyright messages on interactive startup\n" +
	"#s{-s}     : don't add user site directory to sys.path; also #e{PYTHONNOUSERSITE}#B{=x}\n" +
	"#s{-S}     : don't imply 'import site' on initialization\n" +
	"#s{-u}     : force the stdout and stderr streams to be unbuffered;\n" +
	"         this option has no effect on stdin; also #e{PYTHONUNBUFFERED}#B{=x}\n" +
	"#s{-v}     : verbose (trace import statements); also #e{PYTHONVERBOSE}#B{=x}\n" +
	"         can be supplied multiple times to increase verbosity\n" +
	"#s{-V}     : print the Python version number and exit (also #e{--version})\n" +
	"         when given twice, print more information about the build\n" +
	"#s{-W} #b{arg} : warning control; #B{arg} is action:message:category:module:lineno\n" +
	"         also #e{PYTHONWARNINGS}#B{=arg}\n" +
	"#s{-x}     : skip first line of source, allowing use of non-Unix forms of #!cmd\n" +
	"#s{-X} #b{opt} : set implementation-specific option\n" +
	"#L{--check-hash-based-pycs} #b{always|default|never}:\n" +
	"         control how Python invalidates hash-based .pyc files\n" +
	"#L{--help-env}: print help about Python environment variables and exit\n" +
	"#L{--help-xoptions}: print help about implementation-specific #S{-X} options and exit\n" +
	"#L{--help-all}: print complete help information and exit\n" +
	"\n" +
	"#h{Arguments:}\n" +
	"#s{file}   : program read from script file\n" +
	"#s{-}      : program read from stdin (default; interactive mode if a tty)\n" +
	"#s{arg} #b{...}: arguments passed to program in sys.argv[1:]\n"

// usage_xoptions is the help of the -X options. orochi: the lines of
// -X gil, -X presite, -X pystats and -X tlbc, which only free-threaded,
// debug and Py_STATS builds have, are left out, as in CPython's default
// build.
const usage_xoptions = "#h{The following implementation-specific options are available:}\n" +
	"#s{-X} #L{context_aware_warnings}#b{=[0|1]}: if true (#B{1}) then the warnings module will\n" +
	"         use a context variables; if false (#B{0}) then the warnings module will\n" +
	"         use module globals, which is not concurrent-safe; set to true for\n" +
	"         free-threaded builds and false otherwise; also\n" +
	"         #e{PYTHON_CONTEXT_AWARE_WARNINGS}\n" +
	"#s{-X} #L{cpu_count}#b{=N}: override the return value of os.cpu_count();\n" +
	"         #S{-X} #e{cpu_count}#B{=default} cancels overriding; also #e{PYTHON_CPU_COUNT}\n" +
	"#s{-X} #L{dev} : enable Python Development Mode; also #e{PYTHONDEVMODE}\n" +
	"#s{-X} #L{disable-remote-debug}: disable remote debugging; also #e{PYTHON_DISABLE_REMOTE_DEBUG}\n" +
	"#s{-X} #L{faulthandler}: dump the Python traceback on fatal errors;\n" +
	"         also #e{PYTHONFAULTHANDLER}\n" +
	"#s{-X} #L{frozen_modules}#b{=[on|off]}: whether to use frozen modules; the default is \"#B{on}\"\n" +
	"         for installed Python and \"#B{off}\" for a local build;\n" +
	"         also #e{PYTHON_FROZEN_MODULES}\n" +
	"#s{-X} #L{importtime}#b{[=2]}: show how long each import takes; use #S{-X} #e{importtime}#B{=2} to\n" +
	"         log imports of already-loaded modules; also #e{PYTHONPROFILEIMPORTTIME}\n" +
	"#s{-X} #L{int_max_str_digits}#b{=N}: limit the size of int<->str conversions;\n" +
	"         0 disables the limit; also #e{PYTHONINTMAXSTRDIGITS}\n" +
	"#s{-X} #L{lazy_imports}#b{=[all|normal]}: control global lazy imports;\n" +
	"         default is #B{normal}; also #e{PYTHON_LAZY_IMPORTS}\n" +
	"#s{-X} #L{no_debug_ranges}: don't include extra location information in code objects;\n" +
	"         also #e{PYTHONNODEBUGRANGES}\n" +
	"#s{-X} #L{pathconfig_warnings}#b{=[0|1]}: if true (#B{1}) then path configuration is allowed\n" +
	"         to log warnings into stderr; if false (#B{0}) suppress these warnings;\n" +
	"         set to true by default; also #e{PYTHON_PATHCONFIG_WARNINGS}\n" +
	"#s{-X} #L{perf}: support the Linux \"perf\" profiler; also #e{PYTHONPERFSUPPORT}#B{=1}\n" +
	"#s{-X} #L{perf_jit}: support the Linux \"perf\" profiler with DWARF support;\n" +
	"         also #e{PYTHON_PERF_JIT_SUPPORT}#B{=1}\n" +
	"#s{-X} #L{pycache_prefix}#b{=PATH}: write .pyc files to a parallel tree instead of to the\n" +
	"         code tree; also #e{PYTHONPYCACHEPREFIX}\n" +
	"#s{-X} #L{showrefcount}: output the total reference count and number of used\n" +
	"         memory blocks when the program finishes or after each statement in\n" +
	"         the interactive interpreter; only works on debug builds\n" +
	"#s{-X} #L{thread_inherit_context}#b{=[0|1]}: enable (#B{1}) or disable (#B{0}) threads inheriting\n" +
	"         context vars by default; enabled by default in the free-threaded\n" +
	"         build and disabled otherwise; also #e{PYTHON_THREAD_INHERIT_CONTEXT}\n" +
	"#s{-X} #L{tracemalloc}#b{[=N]}: trace Python memory allocations; N sets a traceback limit\n" +
	"         of #B{N} frames (default: #B{1}); also #e{PYTHONTRACEMALLOC}#B{=N}\n" +
	"#s{-X} #L{utf8}#b{[=0|1]}: enable (#B{1}) or disable (#B{0}) UTF-8 mode; also #e{PYTHONUTF8}\n" +
	"#s{-X} #L{warn_default_encoding}: enable opt-in EncodingWarning for 'encoding=None';\n" +
	"         also #e{PYTHONWARNDEFAULTENCODING}\n"

/* Envvars that don't have equivalent command-line options are listed first */
// orochi: the lines of PYTHONDUMPREFS, PYTHONDUMPREFSFILE, PYTHON_GIL,
// PYTHON_PRESITE, PYTHONSTATS and PYTHON_TLBC, which only Py_TRACE_REFS,
// free-threaded, debug and Py_STATS builds have, are left out, as in
// CPython's default build; the lines of macOS and Windows are in on those
// systems only (isApple, MS_WINDOWS).
var usage_envvars = "#h{Environment variables that change behavior:}\n" +
	"#E{PYTHONASYNCIODEBUG}: enable asyncio debug mode\n" +
	"#E{PYTHON_BASIC_REPL}: use the traditional parser-based REPL\n" +
	"#E{PYTHONBREAKPOINT}: if this variable is set to #B{0}, it disables the default\n" +
	"                  debugger.  It can be set to the callable of your debugger of\n" +
	"                  choice.\n" +
	"#E{PYTHONCASEOK}    : ignore case in 'import' statements (Windows)\n" +
	"#E{PYTHONCOERCECLOCALE}: if this variable is set to #B{0}, it disables the locale\n" +
	"                  coercion behavior.  Use #e{PYTHONCOERCECLOCALE}#B{=warn} to request\n" +
	"                  display of locale coercion and locale compatibility warnings\n" +
	"                  on stderr.\n" +
	"#E{PYTHON_COLORS}   : if this variable is set to #B{1}, the interpreter will colorize\n" +
	"                  various kinds of output.  Setting it to #B{0} deactivates\n" +
	"                  this behavior.\n" +
	ifString(isApple, "#E{PYTHONEXECUTABLE}: set sys.argv[0] to this value (macOS only)\n") +
	"#E{PYTHONHASHSEED}  : if this variable is set to 'random', a random value is used\n" +
	"                  to seed the hashes of str and bytes objects.  It can also be\n" +
	"                  set to an integer in the range [0,4294967295] to get hash\n" +
	"                  values with a predictable seed.\n" +
	"#E{PYTHON_HISTORY}  : the location of a .python_history file.\n" +
	"#E{PYTHONHOME}      : alternate <prefix> directory (or <prefix>#D<exec_prefix>).\n" +
	"                  The default module search path uses #H.\n" +
	"#E{PYTHONIOENCODING}: encoding[:errors] used for stdin/stdout/stderr\n" +
	ifString(MS_WINDOWS, "#E{PYTHONLEGACYWINDOWSFSENCODING}: use legacy \"mbcs\" encoding for file system\n"+
		"#E{PYTHONLEGACYWINDOWSSTDIO}: use legacy Windows stdio\n") +
	"#E{PYTHONMALLOC}    : set the Python memory allocators and/or install debug hooks\n" +
	"                  on Python memory allocators.  Use #e{PYTHONMALLOC}#B{=debug} to\n" +
	"                  install debug hooks.\n" +
	"#E{PYTHONMALLOCSTATS}: print memory allocator statistics\n" +
	"#E{PYTHONPATH}      : '#D'-separated list of directories prefixed to the\n" +
	"                  default module search path.  The result is sys.path.\n" +
	"#E{PYTHONPLATLIBDIR}: override sys.platlibdir\n" +
	"#E{PYTHONSTARTUP}   : file executed on interactive startup (no default)\n" +
	"#E{PYTHONUSERBASE}  : defines the user base directory (site.USER_BASE)\n" +
	"\n" +
	"#h{These variables have equivalent command-line options (see }#e{--help} for details):\n" +
	"#E{PYTHON_CONTEXT_AWARE_WARNINGS}: if true (#B{1}), enable thread-safe warnings\n" +
	"                  module behaviour (#S{-X} #e{context_aware_warnings})\n" +
	"#E{PYTHON_CPU_COUNT}: override the return value of os.cpu_count() (#S{-X} #e{cpu_count})\n" +
	"#E{PYTHONDEBUG}     : enable parser debug mode (#S{-d})\n" +
	"#E{PYTHONDEVMODE}   : enable Python Development Mode (#S{-X} #e{dev})\n" +
	"#E{PYTHONDONTWRITEBYTECODE}: don't write .pyc files (#S{-B})\n" +
	"#E{PYTHONFAULTHANDLER}: dump the Python traceback on fatal errors (#S{-X} #e{faulthandler})\n" +
	"#E{PYTHON_FROZEN_MODULES}: whether to use frozen modules; the default is \"#B{on}\"\n" +
	"                  for installed Python and \"#B{off}\" for a local build\n" +
	"                  (#S{-X} #e{frozen_modules})\n" +
	"#E{PYTHONINSPECT}   : inspect interactively after running script (#S{-i})\n" +
	"#E{PYTHONINTMAXSTRDIGITS}: limit the size of int<->str conversions;\n" +
	"                  0 disables the limit (#S{-X} #e{int_max_str_digits}#B{=N})\n" +
	"#E{PYTHON_LAZY_IMPORTS}: control global lazy imports (#S{-X} #e{lazy_imports})\n" +
	"#E{PYTHONNODEBUGRANGES}: don't include extra location information in code objects\n" +
	"                  (#S{-X} #e{no_debug_ranges})\n" +
	"#E{PYTHONNOUSERSITE}: disable user site directory (#S{-s})\n" +
	"#E{PYTHONOPTIMIZE}  : enable level 1 optimizations (#S{-O})\n" +
	"#E{PYTHON_PERF_JIT_SUPPORT}: enable Linux \"perf\" profiler support with JIT\n" +
	"                  (#S{-X} #e{perf_jit})\n" +
	"#E{PYTHONPERFSUPPORT}: support the Linux \"perf\" profiler (#S{-X} #e{perf})\n" +
	"#E{PYTHONPROFILEIMPORTTIME}: show how long each import takes (#S{-X} #e{importtime})\n" +
	"#E{PYTHONPYCACHEPREFIX}: root directory for bytecode cache (pyc) files\n" +
	"                  (#S{-X} #e{pycache_prefix})\n" +
	"#E{PYTHONSAFEPATH}  : don't prepend a potentially unsafe path to sys.path.\n" +
	"#E{PYTHON_THREAD_INHERIT_CONTEXT}: if true (#B{1}), threads inherit context vars\n" +
	"                  (#S{-X} #e{thread_inherit_context})\n" +
	"#E{PYTHONTRACEMALLOC}: trace Python memory allocations (#S{-X} #e{tracemalloc})\n" +
	"#E{PYTHONUNBUFFERED}: disable stdout/stderr buffering (#S{-u})\n" +
	"#E{PYTHONUTF8}      : control the UTF-8 mode (#S{-X} #e{utf8})\n" +
	"#E{PYTHONVERBOSE}   : trace import statements (#S{-v})\n" +
	"#E{PYTHONWARNDEFAULTENCODING}: enable opt-in EncodingWarning for 'encoding=None'\n" +
	"                  (#S{-X} #e{warn_default_encoding})\n" +
	"#E{PYTHONWARNINGS}  : warning control (#S{-W})\n"

// PYTHONHOMEHELP is the default module search path that the help of
// PYTHONHOME names.
var PYTHONHOMEHELP = map[bool]string{true: "<prefix>\\python{major}{minor}", false: "<prefix>/lib/pythonX.X"}[MS_WINDOWS]

// MS_WINDOWS is set on Windows, as the C macro.
const MS_WINDOWS = runtime.GOOS == "windows"

// isApple is set on Apple's systems (C's __APPLE__).
const isApple = runtime.GOOS == "darwin" || runtime.GOOS == "ios"

// DELIM is the separator of the paths in PYTHONPATH (osdefs.h).
var DELIM = map[bool]rune{true: ';', false: ':'}[MS_WINDOWS]

// ifString returns s when cond is set, else the empty string: the #ifdef
// around a piece of a C string.
func ifString(cond bool, s string) string {
	if cond {
		return s
	}
	return ""
}

/* --- PyStatus ----------------------------------------------- */

// PyStatus is the result of a step of the initialization: success, an
// error with its message, or the request to exit with a status.
type PyStatus struct {
	Type     int    // _PyStatus_TYPE_OK, _PyStatus_TYPE_ERROR or _PyStatus_TYPE_EXIT
	Func     string // the function that failed (C's __func__), or ""
	ErrMsg   string
	Exitcode int
}

// The values of PyStatus.Type.
const (
	_PyStatus_TYPE_OK    = 0
	_PyStatus_TYPE_ERROR = 1
	_PyStatus_TYPE_EXIT  = 2
)

/* Almost all errors causing Python initialization to fail */

// _PyStatus_GET_FUNC returns the name of the function that called the
// caller of _PyStatus_GET_FUNC: C's __func__ in the _PyStatus_ERR macro.
// orochi: read from the Go call stack, so that the Go functions, which
// keep their C names, give the names that CPython gives.
// The name is that of the Go function without its package, and without
// the suffix of a closure (".func1"), whose C code is part of the function.
func _PyStatus_GET_FUNC(skip int) string {
	pc := make([]uintptr, skip+4)
	n := runtime.Callers(1, pc)
	frames := runtime.CallersFrames(pc[:n])
	// frame 0 is _PyStatus_GET_FUNC, 1 its caller, skip+1 the function
	for i := 0; ; i++ {
		frame, more := frames.Next()
		if i == skip+1 {
			name := frame.Function
			if j := strings.LastIndexByte(name, '/'); j >= 0 {
				name = name[j+1:]
			}
			if j := strings.IndexByte(name, '.'); j >= 0 {
				name = name[j+1:]
			}
			if j := strings.IndexByte(name, '.'); j >= 0 {
				name = name[:j]
			}
			return name
		}
		if !more {
			return ""
		}
	}
}

// _PyStatus_OK returns success.
func _PyStatus_OK() PyStatus { return PyStatus{Type: _PyStatus_TYPE_OK} }

/* other fields are set to 0 */

// _PyStatus_ERR returns the error errMsg of the calling function.
func _PyStatus_ERR(errMsg string) PyStatus {
	return PyStatus{
		Type:   _PyStatus_TYPE_ERROR,
		Func:   _PyStatus_GET_FUNC(1),
		ErrMsg: errMsg}
}

/* other fields are set to 0 */

const _PyStatus_NO_MEMORY_ERRMSG = "memory allocation failed"

// _PyStatus_NO_MEMORY returns the error of a failed allocation.
func _PyStatus_NO_MEMORY() PyStatus {
	return PyStatus{
		Type:   _PyStatus_TYPE_ERROR,
		Func:   _PyStatus_GET_FUNC(1),
		ErrMsg: _PyStatus_NO_MEMORY_ERRMSG}
}

// _PyStatus_EXIT returns the request to exit with exitcode.
func _PyStatus_EXIT(exitcode int) PyStatus {
	return PyStatus{
		Type:     _PyStatus_TYPE_EXIT,
		Exitcode: exitcode}
}

// _PyStatus_IS_ERROR reports whether err is an error.
func _PyStatus_IS_ERROR(err PyStatus) bool { return err.Type == _PyStatus_TYPE_ERROR }

// _PyStatus_IS_EXIT reports whether err asks to exit.
func _PyStatus_IS_EXIT(err PyStatus) bool { return err.Type == _PyStatus_TYPE_EXIT }

// _PyStatus_EXCEPTION reports whether err is an error or asks to exit.
func _PyStatus_EXCEPTION(err PyStatus) bool { return err.Type != _PyStatus_TYPE_OK }

// _PyStatus_UPDATE_FUNC makes err the error of the calling function.
func _PyStatus_UPDATE_FUNC(err *PyStatus) { err.Func = _PyStatus_GET_FUNC(1) }

// PyStatus_Ok returns success.
func PyStatus_Ok() PyStatus { return _PyStatus_OK() }

// PyStatus_Error returns the error errMsg.
func PyStatus_Error(errMsg string) PyStatus {
	return PyStatus{Type: _PyStatus_TYPE_ERROR,
		ErrMsg: errMsg}
}

// PyStatus_NoMemory returns the error of a failed allocation.
func PyStatus_NoMemory() PyStatus { return PyStatus_Error("memory allocation failed") }

// PyStatus_Exit returns the request to exit with exitcode.
func PyStatus_Exit(exitcode int) PyStatus { return _PyStatus_EXIT(exitcode) }

// PyStatus_IsError reports whether status is an error.
func PyStatus_IsError(status PyStatus) bool { return _PyStatus_IS_ERROR(status) }

// PyStatus_IsExit reports whether status asks to exit.
func PyStatus_IsExit(status PyStatus) bool { return _PyStatus_IS_EXIT(status) }

// PyStatus_Exception reports whether status is an error or asks to exit.
func PyStatus_Exception(status PyStatus) bool { return _PyStatus_EXCEPTION(status) }

// _PyErr_SetFromPyStatus raises the error status as a RuntimeError.
func _PyErr_SetFromPyStatus(ts *ThreadState, status PyStatus) {
	if !_PyStatus_IS_ERROR(status) {
		PyErr_Format(ts, PyExc_SystemError,
			"_PyErr_SetFromPyStatus() status is not an error")
		return
	}

	errMsg := status.ErrMsg
	if len(errMsg) == 0 {
		PyErr_Format(ts, PyExc_SystemError,
			"_PyErr_SetFromPyStatus() status has no error message")
		return
	}

	if errMsg == _PyStatus_NO_MEMORY_ERRMSG {
		PyErr_NoMemory(ts)
		return
	}

	fn := status.Func
	if fn != "" {
		PyErr_Format(ts, PyExc_RuntimeError, "%s: %s", fn, errMsg)
	} else {
		PyErr_Format(ts, PyExc_RuntimeError, "%s", errMsg)
	}
}

/* --- PyWideStringList ------------------------------------------------ */

// orochi: a PyWideStringList is a []string; the functions that copy and
// free lists go away.

// PyWideStringList_Insert inserts item into *list at index (at the end
// when index is past it).
func PyWideStringList_Insert(list *[]string, index int, item string) PyStatus {
	n := len(*list)
	if index < 0 {
		return _PyStatus_ERR("PyWideStringList_Insert index must be >= 0")
	}
	if index > n {
		index = n
	}
	*list = slices.Insert(*list, index, item)
	return _PyStatus_OK()
}

// PyWideStringList_Append appends item to *list.
func PyWideStringList_Append(list *[]string, item string) PyStatus {
	return PyWideStringList_Insert(list, len(*list), item)
}

// _PyWideStringList_Extend appends the items of list2 to *list.
func _PyWideStringList_Extend(list *[]string, list2 []string) PyStatus {
	for _, item := range list2 {
		status := PyWideStringList_Append(list, item)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}
	return _PyStatus_OK()
}

// _PyWideStringList_Find reports whether list holds item.
func _PyWideStringList_Find(list []string, item string) bool {
	return slices.Contains(list, item)
}

// _PyWideStringList_AsList returns the list of the str of each item.
func _PyWideStringList_AsList(list []string) Value {
	items := make([]Value, len(list))
	for i, item := range list {
		items[i] = PyUnicode_FromString(item)
	}
	return listFromSlice(items).value()
}

// _PyWideStringList_AsTuple returns the tuple of the str of each item.
func _PyWideStringList_AsTuple(list []string) Value {
	items := make([]Value, len(list))
	for i, item := range list {
		items[i] = PyUnicode_FromString(item)
	}
	return PyTuple_Pack(items...)
}

/* --- Py_GetArgcArgv() ------------------------------------------- */

// _Py_SetArgcArgv records argv as the command line of the run, which
// Py_GetArgcArgv returns.
func _Py_SetArgcArgv(runtime *_PyRuntimeState, argv []string) int {
	runtime.origArgv = slices.Clone(argv)
	return 0
}

// Py_GetArgcArgv returns the command line of the run of ts, as given
// before Python modified it (PyConfig.OrigArgv).
// orochi: _PyConfig_Write() records it per run.
func Py_GetArgcArgv(ts *ThreadState) []string {
	if ts.interp.config.runtime == nil {
		return nil
	}
	return ts.interp.config.runtime.origArgv
}

/* --- PyConfig ---------------------------------------------- */

// The values of PyConfig.ConfigInit (_PyConfigInitEnum).
const (
	/* Py_Initialize() API: backward compatibility with Python 3.6 and 3.7 */
	_PyConfig_INIT_COMPAT   = 1
	_PyConfig_INIT_PYTHON   = 2
	_PyConfig_INIT_ISOLATED = 3
)

// PyConfig is the configuration of an interpreter. Its fields are
// CPython's (Doc/c-api/init_config.rst documents them); -1 in an int means
// "not set yet" until PyConfig_Read() fills it in.
type PyConfig struct {
	ConfigInit int /* _PyConfigInitEnum value */

	Isolated              int
	UseEnvironment        int
	DevMode               int
	InstallSignalHandlers int
	UseHashSeed           int
	HashSeed              uint64
	Faulthandler          int
	Tracemalloc           int
	PerfProfiling         int
	RemoteDebug           int
	ImportTime            int
	CodeDebugRanges       int
	ShowRefCount          int
	DumpRefs              int
	DumpRefsFile          *string
	MallocStats           int
	PymallocHugepages     int
	FilesystemEncoding    *string
	FilesystemErrors      *string
	PycachePrefix         *string
	ParseArgv             int
	OrigArgv              []string
	Argv                  []string
	Xoptions              []string
	Warnoptions           []string
	SiteImport            int
	BytesWarning          int
	WarnDefaultEncoding   int
	Inspect               int
	Interactive           int
	OptimizationLevel     int
	ParserDebug           int
	WriteBytecode         int
	Verbose               int
	Quiet                 int
	UserSiteDirectory     int
	ConfigureCStdio       int
	BufferedStdio         int
	StdioEncoding         *string
	StdioErrors           *string
	LegacyWindowsStdio    int // Windows only
	CheckHashPycsMode     *string
	UseFrozenModules      int
	SafePath              int
	IntMaxStrDigits       int
	ThreadInheritContext  int
	ContextAwareWarnings  int
	LazyImports           int
	UseSystemLogger       int // Apple's systems only

	CpuCount int

	/* --- Path configuration inputs ------------ */
	PathconfigWarnings int
	ProgramName        *string
	PythonpathEnv      *string
	Home               *string
	Platlibdir         *string

	/* --- Path configuration outputs ----------- */
	ModuleSearchPathsSet int
	ModuleSearchPaths    []string
	StdlibDir            *string
	Executable           *string
	BaseExecutable       *string
	Prefix               *string
	BasePrefix           *string
	ExecPrefix           *string
	BaseExecPrefix       *string

	/* --- Parameter only used by Py_Main() ---------- */
	SkipSourceFirstLine int
	RunCommand          *string
	RunModule           *string
	RunFilename         *string

	/* --- Set by Py_Main() -------------------------- */
	SysPath0 *string

	/* --- Private fields ---------------------------- */

	// Install importlib? If equals to 0, importlib is not initialized at all.
	// Needed by freeze_importlib.
	InstallImportlib int

	// If equal to 0, stop Python initialization before the "main" phase.
	InitMain int

	// If non-zero, we believe we're running from a source tree.
	IsPythonBuild int

	/* --- orochi: for embedding --------------------- */

	// Stdin, Stdout and Stderr are the standard streams of the
	// interpreter (CPython's are the C library's): sys.stdin, sys.stdout
	// and sys.stderr wrap them, and the messages of the start-up and of
	// fatal errors go to them. PyConfig_InitPythonConfig sets the
	// process's.
	Stdin          io.Reader
	Stdout, Stderr io.Writer

	// Environ is the environment as os.Environ() gives it; nil means the
	// process's environment.
	Environ []string

	// EmbeddedStdlib is a standard library in an fs.FS, rooted as CPython's
	// Lib is, and EmbeddedStdlibCacheDir its optional checked-hash bytecode
	// cache directory. They are orochi's embedding support, not PyConfig
	// members. EmbeddedStdlibIsFallback is set for the command: a real library
	// found by the path configuration then takes precedence.
	// EmbeddedStdlibTrusted says that the library is part of the executable,
	// as the command's is: the importer reads the bytecode of its
	// __pycache__ directories without the marshal verifier, as it reads the
	// frozen modules (_embedded_code).
	EmbeddedStdlib           fs.FS
	EmbeddedStdlibCacheDir   string
	EmbeddedStdlibIsFallback bool
	EmbeddedStdlibTrusted    bool

	// NoPathFiles says that the path configuration reads none of the files
	// that it looks for next to the executable: ._pth, pyvenv.cfg and
	// pybuilddir.txt. It is orochi's, not a PyConfig member: the executable
	// of an embedding is a program of its own, whose Options name its paths.
	NoPathFiles bool

	// Embedded says that a Go program runs the interpreter (the public
	// package): what is a fatal error of the command at its end, a buffered
	// file whose lock another thread holds, is an exception.
	Embedded int

	// EndOnFault makes a mistake in orochi's own code, or a fault of mapped memory,
	// end the run and not the process, from its first moment (runtime_end.go). It
	// is orochi's, for a Go program that runs the interpreter.
	EndOnFault bool

	// EmbeddedProgram is the program of a binary that orochi-compile built
	// (AOTMain), or nil: its files, rooted at the program's root, which a
	// second importer of the embedded standard library's kind serves at
	// EmbeddedProgramRoot, the path of the executable (aotProgramPath), as
	// zipimport serves the files of a zipapp at the archive's path;
	// EmbeddedProgramEntry is the slash-separated path in it of the script
	// that the run runs as __main__ (RunFilename is EmbeddedProgramRoot
	// joined with it). They are orochi's, not PyConfig members.
	EmbeddedProgram      fs.FS
	EmbeddedProgramRoot  string
	EmbeddedProgramEntry string

	// EmbeddedProgramPackages are the directories of EmbeddedProgram that
	// hold packages, as site-packages does: sys.path has them after the
	// standard library, and importlib.metadata finds their distributions.
	EmbeddedProgramPackages []string

	// programFiles gives the program's files to open, stat and their like
	// (program_files.go), or is nil.
	programFiles *programFiles

	// Sandbox is the allow-list of files, hosts and subprocesses of the
	// interpreter (orochi's; sandbox.go), or nil for none. The interpreter
	// has it from its creation, before its first Python code runs.
	Sandbox *Sandbox

	// SandboxShared says that Sandbox is that of another interpreter of the
	// process (PyConfig_Another), which the new one shares, as a
	// subinterpreter does: with its table of descriptors, which has the
	// standard streams already, or not any more.
	SandboxShared bool

	// BuiltinModules are built-in modules of the run only: its table of
	// built-in modules has them after PyImport_Inittab's. They are the
	// host modules of an embedding, which C adds to PyImport_Inittab
	// before Py_Initialize; orochi's runs each have a table of their own,
	// so that runs open at once can have different host modules.
	BuiltinModules []BuiltinModule

	// runtime is the state of the run that reads the configuration and
	// initializes the interpreter (CPython's _PyRuntime): see
	// _PyRuntimeState. It is made by the first function that needs it.
	runtime *_PyRuntimeState
}

// BuiltinModule is a built-in module of a run (PyConfig.BuiltinModules): an
// entry of its table of built-in modules (struct _inittab).
type BuiltinModule struct {
	Name string
	Init func(ts *ThreadState) Value
	// Packages are the Python files that come with the module, or nil.
	Packages *PackageSet
}

// MAX_HASH_SEED is the largest value of PYTHONHASHSEED.
const MAX_HASH_SEED = 4294967295

// _PyMem_RawWcsdup returns a copy of s: a string that is not NULL.
func _PyMem_RawWcsdup(s string) *string { return &s }

/* Free memory allocated in config, but don't clear all attributes */
// orochi: the strings and lists become NULL, as in C; Go's garbage
// collector frees them.
func PyConfig_Clear(config *PyConfig) {
	config.PycachePrefix = nil
	config.PythonpathEnv = nil
	config.Home = nil
	config.ProgramName = nil

	config.Argv = nil
	config.Warnoptions = nil
	config.Xoptions = nil
	config.ModuleSearchPaths = nil
	config.ModuleSearchPathsSet = 0
	config.StdlibDir = nil

	config.Executable = nil
	config.BaseExecutable = nil
	config.Prefix = nil
	config.BasePrefix = nil
	config.ExecPrefix = nil
	config.BaseExecPrefix = nil
	config.Platlibdir = nil
	config.SysPath0 = nil

	config.FilesystemEncoding = nil
	config.FilesystemErrors = nil
	config.StdioEncoding = nil
	config.StdioErrors = nil
	config.RunCommand = nil
	config.RunModule = nil
	config.RunFilename = nil
	config.CheckHashPycsMode = nil

	config.OrigArgv = nil
}

// _PyConfig_InitCompatConfig sets config to the defaults of the
// Py_Initialize() API.
func _PyConfig_InitCompatConfig(config *PyConfig) {
	*config = PyConfig{}

	config.ConfigInit = _PyConfig_INIT_COMPAT
	config.ImportTime = -1
	config.Isolated = -1
	config.UseEnvironment = -1
	config.DevMode = -1
	config.InstallSignalHandlers = 1
	config.UseHashSeed = -1
	config.Faulthandler = -1
	config.Tracemalloc = -1
	config.PerfProfiling = -1
	config.RemoteDebug = -1
	config.ModuleSearchPathsSet = 0
	config.ParseArgv = 0
	config.SiteImport = -1
	config.BytesWarning = -1
	config.WarnDefaultEncoding = 0
	config.Inspect = -1
	config.Interactive = -1
	config.OptimizationLevel = -1
	config.ParserDebug = -1
	config.WriteBytecode = -1
	config.Verbose = -1
	config.Quiet = -1
	config.UserSiteDirectory = -1
	config.ConfigureCStdio = 0
	config.BufferedStdio = -1
	config.InstallImportlib = 1
	config.CheckHashPycsMode = nil
	config.PathconfigWarnings = -1
	config.InitMain = 1
	if MS_WINDOWS {
		config.LegacyWindowsStdio = -1
	}
	config.UseFrozenModules = 1
	config.SafePath = 0
	config.IntMaxStrDigits = -1
	config.IsPythonBuild = 0
	config.CodeDebugRanges = 1
	config.CpuCount = -1
	config.ThreadInheritContext = 0
	config.ContextAwareWarnings = 0
	config.LazyImports = -1
	if isApple {
		config.UseSystemLogger = 0 // USE_SYSTEM_LOGGER_DEFAULT on macOS
	}

	// orochi: the process's standard streams.
	config.Stdin = os.Stdin
	config.Stdout = os.Stdout
	config.Stderr = os.Stderr
}

// config_init_defaults sets config to the defaults of the Python and the
// isolated configurations.
func config_init_defaults(config *PyConfig) {
	_PyConfig_InitCompatConfig(config)

	config.Isolated = 0
	config.UseEnvironment = 1
	config.SiteImport = 1
	config.BytesWarning = 0
	config.Inspect = 0
	config.Interactive = 0
	config.OptimizationLevel = 0
	config.ParserDebug = 0
	config.WriteBytecode = 1
	config.Verbose = 0
	config.Quiet = 0
	config.UserSiteDirectory = 1
	config.BufferedStdio = 1
	config.PathconfigWarnings = 1
	if MS_WINDOWS {
		config.LegacyWindowsStdio = 0
	}
	config.ThreadInheritContext = 0
	config.ContextAwareWarnings = 0
	if isApple {
		config.UseSystemLogger = 0
	}
}

// PyConfig_InitPythonConfig sets config to the defaults of the python
// command: environment variables and command line arguments are read.
func PyConfig_InitPythonConfig(config *PyConfig) {
	config_init_defaults(config)

	config.ConfigInit = _PyConfig_INIT_PYTHON
	config.ConfigureCStdio = 1
	config.ParseArgv = 1
}

// PyConfig_InitIsolatedConfig sets config to the defaults of an
// interpreter isolated from the system.
func PyConfig_InitIsolatedConfig(config *PyConfig) {
	config_init_defaults(config)

	config.ConfigInit = _PyConfig_INIT_ISOLATED
	config.Isolated = 1
	config.UseEnvironment = 0
	config.UserSiteDirectory = 0
	config.DevMode = 0
	config.InstallSignalHandlers = 0
	config.UseHashSeed = 0
	config.Tracemalloc = 0
	config.PerfProfiling = 0
	config.IntMaxStrDigits = defaultMaxStrDigits // _PY_LONG_DEFAULT_MAX_STR_DIGITS
	config.SafePath = 1
	config.PathconfigWarnings = 0
	config.ThreadInheritContext = 0
	if MS_WINDOWS {
		config.LegacyWindowsStdio = 0
	}
	if isApple {
		config.UseSystemLogger = 0
	}
}

/* Copy str into *config_str (duplicate the string) */
func PyConfig_SetString(config *PyConfig, config_str **string, str *string) PyStatus {
	status := _Py_PreInitializeFromConfig(config, nil)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	var str2 *string
	if str != nil {
		str2 = _PyMem_RawWcsdup(*str)
	} else {
		str2 = nil
	}
	*config_str = str2
	return _PyStatus_OK()
}

// config_set_bytes_string stores in *config_str the bytes str (NULL:
// none) decoded with Py_DecodeLocale.
func config_set_bytes_string(config *PyConfig, config_str **string, str *string, decode_err_msg string) PyStatus {
	status := _Py_PreInitializeFromConfig(config, nil)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	var str2 *string
	if str != nil {
		// orochi: Py_DecodeLocale never fails (see it), so
		// decode_err_msg is never the error.
		str2 = _PyMem_RawWcsdup(Py_DecodeLocale(config.runtime, *str))
	} else {
		str2 = nil
	}
	*config_str = str2
	return _PyStatus_OK()
}

// CONFIG_SET_BYTES_STR is config_set_bytes_string with the error message
// "cannot decode NAME".
func CONFIG_SET_BYTES_STR(config *PyConfig, config_str **string, str string, name string) PyStatus {
	return config_set_bytes_string(config, config_str, &str, "cannot decode "+name)
}

// PyConfig_SetBytesString stores in *config_str the bytes str decoded with
// Py_DecodeLocale.
func PyConfig_SetBytesString(config *PyConfig, config_str **string, str *string) PyStatus {
	return config_set_bytes_string(config, config_str, str, "cannot decode string")
}

// _PyConfig_Copy copies config2 to config.
// orochi: a copy of the struct, with copies of its lists; the strings of
// Go are immutable, so they are shared.
func _PyConfig_Copy(config *PyConfig, config2 *PyConfig) PyStatus {
	PyConfig_Clear(config)
	*config = *config2
	config.OrigArgv = slices.Clone(config2.OrigArgv)
	config.Argv = slices.Clone(config2.Argv)
	config.Xoptions = slices.Clone(config2.Xoptions)
	config.Warnoptions = slices.Clone(config2.Warnoptions)
	config.ModuleSearchPaths = slices.Clone(config2.ModuleSearchPaths)
	config.Environ = slices.Clone(config2.Environ)
	return _PyStatus_OK()
}

// config_get_env returns the environment variable name, or "" when it is
// unset or empty or the environment is not used.
func config_get_env(config *PyConfig, name string) string {
	return _Py_GetEnv(config.Environ, config.UseEnvironment, name)
}

/* Get a copy of the environment variable as wchar_t*.
   Return 0 on success, but *dest can be NULL.
   Return -1 on memory allocation failure. Return -2 on decoding error. */
// orochi: there is one environment, of bytes, on Windows too (Go
// converts Windows' to UTF-8), so the _wgetenv branch goes away.
func config_get_env_dup(config *PyConfig, dest **string, name string, decode_err_msg string) PyStatus {
	if config.UseEnvironment == 0 {
		*dest = nil
		return _PyStatus_OK()
	}

	v, ok := getenv(config.Environ, name)
	if !ok || v == "" {
		*dest = nil
		return _PyStatus_OK()
	}

	return config_set_bytes_string(config, dest, &v, decode_err_msg)
}

// CONFIG_GET_ENV_DUP is config_get_env_dup with the error message
// "cannot decode NAME".
func CONFIG_GET_ENV_DUP(config *PyConfig, dest **string, name string) PyStatus {
	return config_get_env_dup(config, dest, name, "cannot decode "+name)
}

// config_get_xoption returns the -X option name ("name" or
// "name=value"), or "" and false.
func config_get_xoption(config *PyConfig, name string) (string, bool) {
	return _Py_get_xoption(config.Xoptions, name)
}

// config_get_xoption_value returns the value of the -X option name (the
// empty string for "-X name"), or "" and false.
func config_get_xoption_value(config *PyConfig, name string) (string, bool) {
	xoption, ok := config_get_xoption(config, name)
	if !ok {
		return "", false
	}
	if sep := strings.IndexByte(xoption, '='); sep >= 0 {
		return xoption[sep+1:], true
	}
	return "", true
}

// config_init_hash_seed reads PYTHONHASHSEED.
func config_init_hash_seed(config *PyConfig) PyStatus {
	seed_text := config_get_env(config, "PYTHONHASHSEED")

	/* Convert a text seed to a numeric one */
	if seed_text != "" && seed_text != "random" {
		seed, endptr, erange := strtoulEndptr(seed_text)
		if endptr != len(seed_text) ||
			seed > MAX_HASH_SEED ||
			erange {
			return _PyStatus_ERR("PYTHONHASHSEED must be \"random\" " +
				"or an integer in range [0; 4294967295]")
		}
		/* Use a specific hash */
		config.UseHashSeed = 1
		config.HashSeed = seed
	} else {
		/* Use a random hash */
		config.UseHashSeed = 0
		config.HashSeed = 0
	}
	return _PyStatus_OK()
}

// PyConfig_SetProcessHashSeed gives config the hash seed that PYTHONHASHSEED
// of the process's environment asks for, if it has a valid value (orochi's:
// for a Go program that embeds an interpreter, whose configuration is
// isolated and has an environment of its own).
func PyConfig_SetProcessHashSeed(config *PyConfig) {
	env := PyConfig{UseEnvironment: 1} // Environ nil: the process's
	if status := config_init_hash_seed(&env); !_PyStatus_EXCEPTION(status) {
		config.UseHashSeed = env.UseHashSeed
		config.HashSeed = env.HashSeed
	}
}

// config_wstr_to_int converts the decimal wstr to *result as wcstol does,
// failing (-1) on anything after the number or outside the range of a C
// int.
func config_wstr_to_int(wstr string, result *int) int {
	value, endptr, erange := strtolEndptr(wstr)
	if endptr != len(wstr) || erange {
		return -1
	}
	if value < INT_MIN || value > INT_MAX {
		return -1
	}

	*result = int(value)
	return 0
}

// The range of a C int.
const (
	INT_MIN = -1 << 31
	INT_MAX = 1<<31 - 1
)

// config_read_gil reads PYTHON_GIL or -X gil, whose value has len
// characters and starts with first_char.
func config_read_gil(config *PyConfig, length int, first_char byte) PyStatus {
	if length == 1 && first_char == '0' {
		return _PyStatus_ERR("Disabling the GIL is not supported by this build")
	} else if length == 1 && first_char == '1' {
		return _PyStatus_OK()
	} else {
		return _PyStatus_ERR("PYTHON_GIL / -X gil must be \"0\" or \"1\"")
	}
}

// config_read_env_vars reads the environment variables.
func config_read_env_vars(config *PyConfig) PyStatus {
	var status PyStatus
	use_env := config.UseEnvironment
	environ := config.Environ

	/* Get environment variables */
	_Py_get_env_flag(environ, use_env, &config.ParserDebug, "PYTHONDEBUG")
	_Py_get_env_flag(environ, use_env, &config.Verbose, "PYTHONVERBOSE")
	_Py_get_env_flag(environ, use_env, &config.OptimizationLevel, "PYTHONOPTIMIZE")
	if config.Inspect == 0 && _Py_GetEnv(environ, use_env, "PYTHONINSPECT") != "" {
		config.Inspect = 1
	}

	dont_write_bytecode := 0
	_Py_get_env_flag(environ, use_env, &dont_write_bytecode, "PYTHONDONTWRITEBYTECODE")
	if dont_write_bytecode != 0 {
		config.WriteBytecode = 0
	}

	no_user_site_directory := 0
	_Py_get_env_flag(environ, use_env, &no_user_site_directory, "PYTHONNOUSERSITE")
	if no_user_site_directory != 0 {
		config.UserSiteDirectory = 0
	}

	unbuffered_stdio := 0
	_Py_get_env_flag(environ, use_env, &unbuffered_stdio, "PYTHONUNBUFFERED")
	if unbuffered_stdio != 0 {
		config.BufferedStdio = 0
	}

	if MS_WINDOWS {
		_Py_get_env_flag(environ, use_env, &config.LegacyWindowsStdio,
			"PYTHONLEGACYWINDOWSSTDIO")
	}

	if config_get_env(config, "PYTHONDUMPREFS") != "" {
		config.DumpRefs = 1
	}
	if config_get_env(config, "PYTHONMALLOCSTATS") != "" {
		config.MallocStats = 1
	}
	if env := _Py_GetEnv(environ, use_env, "PYTHON_PYMALLOC_HUGEPAGES"); env != "" {
		var value int
		if _Py_str_to_int(env, &value) < 0 || value < 0 {
			/* PYTHON_PYMALLOC_HUGEPAGES=text or negative
			   behaves as PYTHON_PYMALLOC_HUGEPAGES=1 */
			value = 1
		}
		config.PymallocHugepages = b2i(value > 0)
	}

	if config.DumpRefsFile == nil {
		status = CONFIG_GET_ENV_DUP(config, &config.DumpRefsFile, "PYTHONDUMPREFSFILE")
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.PythonpathEnv == nil {
		status = CONFIG_GET_ENV_DUP(config, &config.PythonpathEnv, "PYTHONPATH")
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.Platlibdir == nil {
		status = CONFIG_GET_ENV_DUP(config, &config.Platlibdir, "PYTHONPLATLIBDIR")
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.UseHashSeed < 0 {
		status = config_init_hash_seed(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config_get_env(config, "PYTHONSAFEPATH") != "" {
		config.SafePath = 1
	}

	gil := config_get_env(config, "PYTHON_GIL")
	if gil != "" {
		status = config_read_gil(config, len(gil), gil[0])
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	return _PyStatus_OK()
}

// config_init_cpu_count reads PYTHON_CPU_COUNT and -X cpu_count.
func config_init_cpu_count(config *PyConfig) PyStatus {
	env := config_get_env(config, "PYTHON_CPU_COUNT")
	if env != "" {
		cpu_count := -1
		if env == "default" {
			cpu_count = -1
		} else if _Py_str_to_int(env, &cpu_count) < 0 || cpu_count < 1 {
			goto error
		}
		config.CpuCount = cpu_count
	}

	if xoption, ok := config_get_xoption(config, "cpu_count"); ok {
		cpu_count := -1
		sep := strings.IndexByte(xoption, '=')
		if sep >= 0 {
			if xoption[sep+1:] == "default" {
				cpu_count = -1
			} else if config_wstr_to_int(xoption[sep+1:], &cpu_count) < 0 || cpu_count < 1 {
				goto error
			}
		} else {
			goto error
		}
		config.CpuCount = cpu_count
	}
	return _PyStatus_OK()

error:
	return _PyStatus_ERR("-X cpu_count=n option: n is missing or an invalid number, " +
		"n must be greater than 0")
}

// config_init_thread_inherit_context reads PYTHON_THREAD_INHERIT_CONTEXT
// and -X thread_inherit_context.
func config_init_thread_inherit_context(config *PyConfig) PyStatus {
	env := config_get_env(config, "PYTHON_THREAD_INHERIT_CONTEXT")
	if env != "" {
		var enabled int
		if _Py_str_to_int(env, &enabled) < 0 || (enabled < 0) || (enabled > 1) {
			return _PyStatus_ERR(
				"PYTHON_THREAD_INHERIT_CONTEXT=N: N is missing or invalid")
		}
		config.ThreadInheritContext = enabled
	}

	if xoption, ok := config_get_xoption(config, "thread_inherit_context"); ok {
		var enabled int
		sep := strings.IndexByte(xoption, '=')
		if sep < 0 || (config_wstr_to_int(xoption[sep+1:], &enabled) < 0) || (enabled < 0) || (enabled > 1) {
			return _PyStatus_ERR(
				"-X thread_inherit_context=n: n is missing or invalid")
		}
		config.ThreadInheritContext = enabled
	}
	return _PyStatus_OK()
}

// config_init_context_aware_warnings reads PYTHON_CONTEXT_AWARE_WARNINGS
// and -X context_aware_warnings.
func config_init_context_aware_warnings(config *PyConfig) PyStatus {
	env := config_get_env(config, "PYTHON_CONTEXT_AWARE_WARNINGS")
	if env != "" {
		var enabled int
		if _Py_str_to_int(env, &enabled) < 0 || (enabled < 0) || (enabled > 1) {
			return _PyStatus_ERR(
				"PYTHON_CONTEXT_AWARE_WARNINGS=N: N is missing or invalid")
		}
		config.ContextAwareWarnings = enabled
	}

	if xoption, ok := config_get_xoption(config, "context_aware_warnings"); ok {
		var enabled int
		sep := strings.IndexByte(xoption, '=')
		if sep < 0 || (config_wstr_to_int(xoption[sep+1:], &enabled) < 0) || (enabled < 0) || (enabled > 1) {
			return _PyStatus_ERR(
				"-X context_aware_warnings=n: n is missing or invalid")
		}
		config.ContextAwareWarnings = enabled
	}
	return _PyStatus_OK()
}

// config_init_lazy_imports reads PYTHON_LAZY_IMPORTS and -X lazy_imports.
func config_init_lazy_imports(config *PyConfig) PyStatus {
	lazy_imports := -1

	env := config_get_env(config, "PYTHON_LAZY_IMPORTS")
	if env != "" {
		if env == "all" {
			lazy_imports = 1
		} else if env == "normal" {
			lazy_imports = -1
		} else {
			return _PyStatus_ERR("PYTHON_LAZY_IMPORTS: invalid value; " +
				"expected 'all' or 'normal'")
		}
		config.LazyImports = lazy_imports
	}

	if x_value, ok := config_get_xoption_value(config, "lazy_imports"); ok {
		if x_value == "all" {
			lazy_imports = 1
		} else if x_value == "normal" {
			lazy_imports = -1
		} else {
			return _PyStatus_ERR("-X lazy_imports: invalid value; " +
				"expected 'all' or 'normal'")
		}
		config.LazyImports = lazy_imports
	}
	return _PyStatus_OK()
}

// config_init_pathconfig_warnings reads PYTHON_PATHCONFIG_WARNINGS and
// -X pathconfig_warnings.
func config_init_pathconfig_warnings(config *PyConfig) PyStatus {
	if env := config_get_env(config, "PYTHON_PATHCONFIG_WARNINGS"); env != "" {
		var enabled int
		if _Py_str_to_int(env, &enabled) < 0 || (enabled < 0) || (enabled > 1) {
			return _PyStatus_ERR(
				"PYTHON_PATHCONFIG_WARNINGS=N: N is missing or invalid")
		}
		config.PathconfigWarnings = enabled
	}

	if xoption, ok := config_get_xoption(config, "pathconfig_warnings"); ok {
		var enabled int
		sep := strings.IndexByte(xoption, '=')
		if sep < 0 || (config_wstr_to_int(xoption[sep+1:], &enabled) < 0) || (enabled < 0) || (enabled > 1) {
			return _PyStatus_ERR(
				"-X pathconfig_warnings=n: n is missing or invalid")
		}
		config.PathconfigWarnings = enabled
	}
	return _PyStatus_OK()
}

// config_init_tlbc reads PYTHON_TLBC and -X tlbc, which only the
// free-threaded build has.
func config_init_tlbc(config *PyConfig) PyStatus {
	return _PyStatus_OK()
}

// config_init_perf_profiling reads PYTHONPERFSUPPORT,
// PYTHON_PERF_JIT_SUPPORT, -X perf and -X perf_jit.
func config_init_perf_profiling(config *PyConfig) PyStatus {
	active := 0
	env := config_get_env(config, "PYTHONPERFSUPPORT")
	if env != "" {
		if _Py_str_to_int(env, &active) != 0 {
			active = 0
		}
		if active != 0 {
			config.PerfProfiling = 1
		}
	}
	if _, ok := config_get_xoption(config, "perf"); ok {
		config.PerfProfiling = 1
	}
	env = config_get_env(config, "PYTHON_PERF_JIT_SUPPORT")
	if env != "" {
		if _Py_str_to_int(env, &active) != 0 {
			active = 0
		}
		if active != 0 {
			config.PerfProfiling = 2
		}
	}
	if _, ok := config_get_xoption(config, "perf_jit"); ok {
		config.PerfProfiling = 2
	}

	return _PyStatus_OK()

}

// config_init_remote_debug sets config.remote_debug: 0, as in a build of
// CPython without Py_REMOTE_DEBUG (configure --without-remote-debug), which
// does not read PYTHON_DISABLE_REMOTE_DEBUG and -X disable-remote-debug.
func config_init_remote_debug(config *PyConfig) PyStatus {
	config.RemoteDebug = 0
	return _PyStatus_OK()

}

// config_init_tracemalloc reads PYTHONTRACEMALLOC and -X tracemalloc.
func config_init_tracemalloc(config *PyConfig) PyStatus {
	var nframe int
	var valid bool

	env := config_get_env(config, "PYTHONTRACEMALLOC")
	if env != "" {
		if _Py_str_to_int(env, &nframe) == 0 {
			valid = (nframe >= 0)
		} else {
			valid = false
		}
		if !valid {
			return _PyStatus_ERR("PYTHONTRACEMALLOC: invalid number of frames")
		}
		config.Tracemalloc = nframe
	}

	if xoption, ok := config_get_xoption(config, "tracemalloc"); ok {
		sep := strings.IndexByte(xoption, '=')
		if sep >= 0 {
			if config_wstr_to_int(xoption[sep+1:], &nframe) == 0 {
				valid = (nframe >= 0)
			} else {
				valid = false
			}
			if !valid {
				return _PyStatus_ERR("-X tracemalloc=NFRAME: " +
					"invalid number of frames")
			}
		} else {
			/* -X tracemalloc behaves as -X tracemalloc=1 */
			nframe = 1
		}
		config.Tracemalloc = nframe
	}
	return _PyStatus_OK()
}

// config_init_int_max_str_digits reads PYTHONINTMAXSTRDIGITS and
// -X int_max_str_digits.
func config_init_int_max_str_digits(config *PyConfig) PyStatus {
	var maxdigits int

	env := config_get_env(config, "PYTHONINTMAXSTRDIGITS")
	if env != "" {
		valid := false
		if _Py_str_to_int(env, &maxdigits) == 0 {
			valid = ((maxdigits == 0) || (maxdigits >= _PY_LONG_MAX_STR_DIGITS_THRESHOLD))
		}
		if !valid {
			return _PyStatus_ERR(
				"PYTHONINTMAXSTRDIGITS: invalid limit; must be >= " +
					"640" +
					" or 0 for unlimited.")
		}
		config.IntMaxStrDigits = maxdigits
	}

	if xoption, ok := config_get_xoption(config, "int_max_str_digits"); ok {
		sep := strings.IndexByte(xoption, '=')
		valid := false
		if sep >= 0 {
			if config_wstr_to_int(xoption[sep+1:], &maxdigits) == 0 {
				valid = ((maxdigits == 0) || (maxdigits >= _PY_LONG_MAX_STR_DIGITS_THRESHOLD))
			}
		}
		if !valid {
			return _PyStatus_ERR(
				"-X int_max_str_digits: invalid limit; must be >= " +
					"640" +
					" or 0 for unlimited.")
		}
		config.IntMaxStrDigits = maxdigits
	}
	if config.IntMaxStrDigits < 0 {
		config.IntMaxStrDigits = defaultMaxStrDigits // _PY_LONG_DEFAULT_MAX_STR_DIGITS
	}
	return _PyStatus_OK()
}

// config_init_pycache_prefix reads -X pycache_prefix and
// PYTHONPYCACHEPREFIX.
func config_init_pycache_prefix(config *PyConfig) PyStatus {
	if xoption, ok := config_get_xoption(config, "pycache_prefix"); ok {
		sep := strings.IndexByte(xoption, '=')
		if sep >= 0 && len(xoption[sep:]) > 1 {
			config.PycachePrefix = _PyMem_RawWcsdup(xoption[sep+1:])
		} else {
			// PYTHONPYCACHEPREFIX env var ignored
			// if "-X pycache_prefix=" option is used
			config.PycachePrefix = nil
		}
		return _PyStatus_OK()
	}

	return CONFIG_GET_ENV_DUP(config, &config.PycachePrefix,
		"PYTHONPYCACHEPREFIX")
}

// config_init_import_time reads PYTHONPROFILEIMPORTTIME and
// -X importtime.
func config_init_import_time(config *PyConfig) PyStatus {
	importtime := 0

	env := config_get_env(config, "PYTHONPROFILEIMPORTTIME")
	if env != "" {
		if _Py_str_to_int(env, &importtime) != 0 {
			importtime = 1
		}
		if importtime < 0 || importtime > 2 {
			return _PyStatus_ERR(
				"PYTHONPROFILEIMPORTTIME: numeric values other than 1 and 2 " +
					"are reserved for future use.")
		}
	}

	if x_value, ok := config_get_xoption_value(config, "importtime"); ok {
		if x_value == "" || config_wstr_to_int(x_value, &importtime) != 0 {
			importtime = 1
		}
		if importtime < 0 || importtime > 2 {
			return _PyStatus_ERR(
				"-X importtime: values other than 1 and 2 " +
					"are reserved for future use.")
		}
	}

	config.ImportTime = importtime
	return _PyStatus_OK()
}

// config_read_complex_options reads the options that both an environment
// variable and a -X option set.
func config_read_complex_options(config *PyConfig) PyStatus {
	/* More complex options configured by env var and -X option */
	if config.Faulthandler < 0 {
		if _, ok := config_get_xoption(config, "faulthandler"); config_get_env(config, "PYTHONFAULTHANDLER") != "" || ok {
			config.Faulthandler = 1
		}
	}
	if _, ok := config_get_xoption(config, "no_debug_ranges"); config_get_env(config, "PYTHONNODEBUGRANGES") != "" || ok {
		config.CodeDebugRanges = 0
	}

	var status PyStatus
	if config.ImportTime < 0 {
		status = config_init_import_time(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.Tracemalloc < 0 {
		status = config_init_tracemalloc(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.PerfProfiling < 0 {
		status = config_init_perf_profiling(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.RemoteDebug < 0 {
		status = config_init_remote_debug(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.IntMaxStrDigits < 0 {
		status = config_init_int_max_str_digits(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.CpuCount < 0 {
		status = config_init_cpu_count(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.PycachePrefix == nil {
		status = config_init_pycache_prefix(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	status = config_init_thread_inherit_context(config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = config_init_context_aware_warnings(config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if config.LazyImports < 0 {
		status = config_init_lazy_imports(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	status = config_init_tlbc(config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = config_init_pathconfig_warnings(config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	return _PyStatus_OK()
}

// config_get_stdio_errors returns the default error handler of the
// standard streams.
func config_get_stdio_errors(config *PyConfig, preconfig *PyPreConfig) string {
	if preconfig.Utf8Mode != 0 {
		/* UTF-8 Mode uses UTF-8/surrogateescape */
		return "surrogateescape"
	}

	if !MS_WINDOWS {
		loc := config.runtime.setlocale(LC_CTYPE, nil)
		if loc != nil {
			/* surrogateescape is the default in the legacy C and POSIX locales */
			if *loc == "C" || *loc == "POSIX" {
				return "surrogateescape"
			}

			if PY_COERCE_C_LOCALE {
				/* surrogateescape is the default in locale coercion target locales */
				if _Py_IsLocaleCoercionTarget(*loc) != 0 {
					return "surrogateescape"
				}
			}
		}

		return "strict"
	}
	/* On Windows, always use surrogateescape by default */
	return "surrogateescape"
}

// config_get_locale_encoding stores the encoding of the locale in
// *locale_encoding.
func config_get_locale_encoding(config *PyConfig, preconfig *PyPreConfig, locale_encoding **string) PyStatus {
	var encoding string
	if preconfig.Utf8Mode != 0 {
		encoding = "utf-8"
	} else {
		// _Py_GetLocaleEncoding(): the codeset of the run's LC_CTYPE
		// locale. It is an ASCII codeset name, which needs no decoding.
		encoding = config.runtime.nl_langinfo_CODESET()
		if encoding == "" {
			// Use UTF-8 if nl_langinfo() returns an empty string. It can
			// happen on macOS if the LC_CTYPE locale is not supported.
			encoding = "utf-8"
		}
	}
	return PyConfig_SetString(config, locale_encoding, &encoding)
}

// config_init_stdio_encoding sets the encoding and the error handler of
// the standard streams from PYTHONIOENCODING and the locale.
func config_init_stdio_encoding(config *PyConfig, preconfig *PyPreConfig) PyStatus {
	var status PyStatus

	// Exit if encoding and errors are defined
	if config.StdioEncoding != nil && config.StdioErrors != nil {
		return _PyStatus_OK()
	}

	/* PYTHONIOENCODING environment variable */
	opt := config_get_env(config, "PYTHONIOENCODING")
	if opt != "" {
		pythonioencoding := opt

		var errors *string
		if i := strings.IndexByte(pythonioencoding, ':'); i >= 0 {
			e := pythonioencoding[i+1:]
			pythonioencoding = pythonioencoding[:i]
			errors = &e
			if *errors == "" {
				errors = nil
			}
		}

		/* Does PYTHONIOENCODING contain an encoding? */
		if pythonioencoding != "" {
			if config.StdioEncoding == nil {
				status = CONFIG_SET_BYTES_STR(config, &config.StdioEncoding,
					pythonioencoding,
					"PYTHONIOENCODING environment variable")
				if _PyStatus_EXCEPTION(status) {
					return status
				}
			}

			/* If the encoding is set but not the error handler,
			   use "strict" error handler by default.
			   PYTHONIOENCODING=latin1 behaves as
			   PYTHONIOENCODING=latin1:strict. */
			if errors == nil {
				strict := "strict"
				errors = &strict
			}
		}

		if config.StdioErrors == nil && errors != nil {
			status = CONFIG_SET_BYTES_STR(config, &config.StdioErrors,
				*errors,
				"PYTHONIOENCODING environment variable")
			if _PyStatus_EXCEPTION(status) {
				return status
			}
		}
	}

	/* Choose the default error handler based on the current locale. */
	if config.StdioEncoding == nil {
		status = config_get_locale_encoding(config, preconfig,
			&config.StdioEncoding)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}
	if config.StdioErrors == nil {
		errors := config_get_stdio_errors(config, preconfig)

		status = PyConfig_SetString(config, &config.StdioErrors, &errors)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	return _PyStatus_OK()
}

// config_get_fs_encoding stores the encoding of the file names in
// *fs_encoding. orochi: the mbcs of legacy_windows_fs_encoding is left out,
// and the platforms whose C library is not emulated have UTF-8 file names,
// as those of _Py_FORCE_UTF8_FS_ENCODING.
func config_get_fs_encoding(config *PyConfig, preconfig *PyPreConfig, fs_encoding **string) PyStatus {
	if runtime.GOOS != "linux" || preconfig.Utf8Mode != 0 {
		utf8 := "utf-8"
		return PyConfig_SetString(config, fs_encoding, &utf8)
	}

	// _Py_GetForceASCII() is 0: see fileutils_linux.go's
	// fs_encoding_is_utf8.
	return config_get_locale_encoding(config, preconfig, fs_encoding)
}

// config_init_fs_encoding sets the encoding and the error handler of the
// file names.
func config_init_fs_encoding(config *PyConfig, preconfig *PyPreConfig) PyStatus {
	var status PyStatus

	if config.FilesystemEncoding == nil {
		status = config_get_fs_encoding(config, preconfig,
			&config.FilesystemEncoding)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.FilesystemErrors == nil {
		var errors string
		if MS_WINDOWS {
			errors = "surrogatepass"
		} else {
			errors = "surrogateescape"
		}
		status = PyConfig_SetString(config, &config.FilesystemErrors, &errors)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}
	return _PyStatus_OK()
}

// config_init_import reads the path configuration and the frozen modules
// options. ts is the thread state of the interpreter whose configuration
// it is, nil when there is none (orochi: there is no current one).
func config_init_import(ts *ThreadState, config *PyConfig, compute_path_config int) PyStatus {
	var status PyStatus

	status = _PyConfig_InitPathConfig(ts, config, compute_path_config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	env := config_get_env(config, "PYTHON_FROZEN_MODULES")
	if env == "" {
	} else if env == "on" {
		config.UseFrozenModules = 1
	} else if env == "off" {
		config.UseFrozenModules = 0
	} else {
		return PyStatus_Error("bad value for PYTHON_FROZEN_MODULES " +
			"(expected \"on\" or \"off\")")
	}

	/* -X frozen_modules=[on|off] */
	value, ok := config_get_xoption_value(config, "frozen_modules")
	if !ok {
	} else if value == "on" {
		config.UseFrozenModules = 1
	} else if value == "off" {
		config.UseFrozenModules = 0
	} else if len(value) == 0 {
		// "-X frozen_modules" and "-X frozen_modules=" both imply "on".
		config.UseFrozenModules = 1
	} else {
		return PyStatus_Error("bad value for option -X frozen_modules " +
			"(expected \"on\" or \"off\")")
	}

	return _PyStatus_OK()
}

// _PyConfig_InitImportConfig computes the path configuration of the
// interpreter of ts, config. orochi: there is no current thread state:
// the caller passes it.
func _PyConfig_InitImportConfig(ts *ThreadState, config *PyConfig) PyStatus {
	return config_init_import(ts, config, 1)
}

// config_read reads the options from the environment variables and the
// -X options, and sets the defaults of the rest.
func config_read(config *PyConfig, compute_path_config int) PyStatus {
	var status PyStatus
	preconfig := &config.runtime.preconfig

	if config.UseEnvironment != 0 {
		status = config_read_env_vars(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	/* -X options */
	if _, ok := config_get_xoption(config, "showrefcount"); ok {
		config.ShowRefCount = 1
	}

	if x_gil, ok := config_get_xoption_value(config, "gil"); ok {
		var first byte
		if len(x_gil) > 0 {
			first = x_gil[0]
		}
		status = config_read_gil(config, gutf8.RuneCountInString(x_gil), first)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	status = config_read_complex_options(config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if config.InstallImportlib != 0 {
		// orochi: no thread state, as C's current one at this point.
		status = config_init_import(nil, config, compute_path_config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	/* default values */
	if config.DevMode != 0 {
		if config.Faulthandler < 0 {
			config.Faulthandler = 1
		}
	}
	if config.Faulthandler < 0 {
		config.Faulthandler = 0
	}
	if config.Tracemalloc < 0 {
		config.Tracemalloc = 0
	}
	if config.LazyImports < 0 {
		config.LazyImports = -1 // Default is auto/unset
	}
	if config.PerfProfiling < 0 {
		config.PerfProfiling = 0
	}
	if config.RemoteDebug < 0 {
		config.RemoteDebug = -1
	}
	if config.UseHashSeed < 0 {
		config.UseHashSeed = 0
		config.HashSeed = 0
	}

	if config.FilesystemEncoding == nil || config.FilesystemErrors == nil {
		status = config_init_fs_encoding(config, preconfig)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	status = config_init_stdio_encoding(config, preconfig)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if len(config.Argv) < 1 {
		/* Ensure at least one (empty) argument is seen */
		status = PyWideStringList_Append(&config.Argv, "")
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.CheckHashPycsMode == nil {
		dflt := "default"
		status = PyConfig_SetString(config, &config.CheckHashPycsMode, &dflt)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.ConfigureCStdio < 0 {
		config.ConfigureCStdio = 1
	}

	// Only parse arguments once.
	if config.ParseArgv == 1 {
		config.ParseArgv = 2
	}

	return _PyStatus_OK()
}

/* Write the configuration:

   - set Py_xxx global configuration variables
   - initialize C standard streams (stdin, stdout, stderr) */
// orochi: there are no global configuration variables, and the C
// streams are not set up (config_init_stdio): orochi's standard streams
// are Go readers and writers, buffered (or not) by sys.stdout and
// sys.stderr.
func _PyConfig_Write(config *PyConfig, runtime *_PyRuntimeState) PyStatus {
	/* Write the new pre-configuration into _PyRuntime */
	preconfig := &runtime.preconfig
	preconfig.Isolated = config.Isolated
	preconfig.UseEnvironment = config.UseEnvironment
	preconfig.DevMode = config.DevMode

	if _Py_SetArgcArgv(runtime, config.OrigArgv) < 0 {
		return _PyStatus_NO_MEMORY()
	}

	return _PyStatus_OK()
}

/* --- PyConfig command line parser -------------------------- */

// config_usage writes the usage line and, when error is 0, the help of
// the options to standard output, else the hint to use -h to standard
// error.
func config_usage(config *PyConfig, error int, program string) {
	f := config.Stdout
	if error != 0 {
		f = config.Stderr
	}
	colorize := _Py_can_colorize(config, f)

	fprint_help(config.runtime, f, usage_line, colorize, &program)
	if error != 0 {
		cfputs("Try `python -h' for more information.\n", f)
	} else {
		fprint_help(config.runtime, f, usage_help, colorize, nil)
	}
}

// config_envvars_usage writes the help of the environment variables.
func config_envvars_usage(config *PyConfig) {
	colorize := _Py_can_colorize(config, config.Stdout)
	fprint_help(config.runtime, config.Stdout, usage_envvars, colorize, nil)
}

// config_xoptions_usage writes the help of the -X options.
func config_xoptions_usage(config *PyConfig) {
	colorize := _Py_can_colorize(config, config.Stdout)
	fprint_help(config.runtime, config.Stdout, usage_xoptions, colorize, nil)
}

// config_complete_usage writes the help of the options, the environment
// variables and the -X options.
func config_complete_usage(config *PyConfig, program string) {
	config_usage(config, 0, program)
	cfputs("\n", config.Stdout)
	config_envvars_usage(config)
	cfputs("\n", config.Stdout)
	config_xoptions_usage(config)
}

/* Parse the command line arguments */
func config_parse_cmdline(config *PyConfig, warnoptions *[]string, opt_index *int) PyStatus {
	var status PyStatus
	argv := config.Argv
	print_version := 0
	var program string
	if config.ProgramName != nil {
		program = *config.ProgramName
	} else if len(argv) >= 1 {
		program = argv[0]
	}

	g := _PyOS_ResetGetOpt(config.runtime, config.Stderr)
	for {
		longindex := -1
		c := g._PyOS_GetOpt(argv, &longindex)
		if c == EOF {
			break
		}

		if c == 'c' {
			if config.RunCommand == nil {
				/* -c is the last option; following arguments
				   that look like options are left for the
				   command to interpret. */
				command := g.optarg + "\n"
				config.RunCommand = &command
			}
			break
		}

		if c == 'm' {
			/* -m is the last option; following arguments
			   that look like options are left for the
			   module to interpret. */
			if config.RunModule == nil {
				config.RunModule = _PyMem_RawWcsdup(g.optarg)
			}
			break
		}

		switch c {
		// Integers represent long options, see Python/getopt.c
		case 0:
			// check-hash-based-pycs
			if g.optarg == "always" ||
				g.optarg == "never" ||
				g.optarg == "default" {
				status = PyConfig_SetString(config, &config.CheckHashPycsMode,
					&g.optarg)
				if _PyStatus_EXCEPTION(status) {
					return status
				}
			} else {
				cfputs("--check-hash-based-pycs must be one of "+
					"'default', 'always', or 'never'\n", config.Stderr)
				config_usage(config, 1, program)
				return _PyStatus_EXIT(2)
			}

		case 1:
			// help-all
			config_complete_usage(config, program)
			return _PyStatus_EXIT(0)

		case 2:
			// help-env
			config_envvars_usage(config)
			return _PyStatus_EXIT(0)

		case 3:
			// help-xoptions
			config_xoptions_usage(config)
			return _PyStatus_EXIT(0)

		case 'b':
			config.BytesWarning++

		case 'd':
			config.ParserDebug++

		case 'i':
			config.Inspect++
			config.Interactive++

		case 'E', 'I', 'X':
			/* option handled by _PyPreCmdline_Read() */

		case 'O':
			config.OptimizationLevel++

		case 'P':
			config.SafePath = 1

		case 'B':
			config.WriteBytecode = 0

		case 's':
			config.UserSiteDirectory = 0

		case 'S':
			config.SiteImport = 0

		case 't':
			/* ignored for backwards compatibility */

		case 'u':
			config.BufferedStdio = 0

		case 'v':
			config.Verbose++

		case 'x':
			config.SkipSourceFirstLine = 1

		case 'h', '?':
			config_usage(config, 0, program)
			return _PyStatus_EXIT(0)

		case 'V':
			print_version++

		case 'W':
			status = PyWideStringList_Append(warnoptions, g.optarg)
			if _PyStatus_EXCEPTION(status) {
				return status
			}

		case 'q':
			config.Quiet++

		case 'R':
			config.UseHashSeed = 0

		/* This space reserved for other options */

		default:
			/* unknown argument: parsing failed */
			config_usage(config, 1, program)
			return _PyStatus_EXIT(2)
		}
	}

	if print_version != 0 {
		version := PY_VERSION
		if print_version >= 2 {
			version = Py_GetVersion()
		}
		cfputs("Python "+version+"\n", config.Stdout)
		return _PyStatus_EXIT(0)
	}

	if config.RunCommand == nil && config.RunModule == nil &&
		g.optind < len(argv) &&
		argv[g.optind] != "-" &&
		config.RunFilename == nil {
		config.RunFilename = _PyMem_RawWcsdup(argv[g.optind])
	}

	if config.RunCommand != nil || config.RunModule != nil {
		/* Backup _PyOS_optind */
		g.optind--
	}

	*opt_index = g.optind

	return _PyStatus_OK()
}

/* Get warning options from PYTHONWARNINGS environment variable. */
func config_init_env_warnoptions(config *PyConfig, warnoptions *[]string) PyStatus {
	var status PyStatus
	/* CONFIG_GET_ENV_DUP requires dest to be initialized to NULL */
	var env *string
	status = CONFIG_GET_ENV_DUP(config, &env, "PYTHONWARNINGS")
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	/* env var is not set or is empty */
	if env == nil {
		return _PyStatus_OK()
	}

	// orochi: the tokens of wcstok(env, L","): the non-empty pieces
	// between commas.
	for _, warning := range strings.Split(*env, ",") {
		if warning == "" {
			continue
		}
		status = PyWideStringList_Append(warnoptions, warning)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}
	return _PyStatus_OK()
}

// warnoptions_append appends option to *options unless config's or
// *options already hold it.
func warnoptions_append(config *PyConfig, options *[]string, option string) PyStatus {
	/* config_init_warnoptions() add existing config warnoptions at the end:
	   ensure that the new option is not already present in this list to
	   prevent change the options order when config_init_warnoptions() is
	   called twice. */
	if _PyWideStringList_Find(config.Warnoptions, option) {
		/* Already present: do nothing */
		return _PyStatus_OK()
	}
	if _PyWideStringList_Find(*options, option) {
		/* Already present: do nothing */
		return _PyStatus_OK()
	}
	return PyWideStringList_Append(options, option)
}

// warnoptions_extend appends each option of options2 to *options as
// warnoptions_append does.
func warnoptions_extend(config *PyConfig, options *[]string, options2 []string) PyStatus {
	for _, item := range options2 {
		status := warnoptions_append(config, options, item)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}
	return _PyStatus_OK()
}

// config_init_warnoptions sets config's warnoptions (sys.warnoptions)
// from the -W options, PYTHONWARNINGS, -b and -X dev.
func config_init_warnoptions(config *PyConfig, cmdline_warnoptions, env_warnoptions, sys_warnoptions []string) PyStatus {
	var status PyStatus
	var options []string

	/* Priority of warnings options, lowest to highest:
	 *
	 * - any implicit filters added by _warnings.c/warnings.py
	 * - PyConfig.dev_mode: "default" filter
	 * - PYTHONWARNINGS environment variable
	 * - '-W' command line options
	 * - PyConfig.bytes_warning ('-b' and '-bb' command line options):
	 *   "default::BytesWarning" or "error::BytesWarning" filter
	 * - early PySys_AddWarnOption() calls
	 * - PyConfig.warnoptions
	 *
	 * PyConfig.warnoptions is copied to sys.warnoptions. Since the warnings
	 * module works on the basis of "the most recently added filter will be
	 * checked first", we add the lowest precedence entries first so that later
	 * entries override them.
	 */

	if config.DevMode != 0 {
		status = warnoptions_append(config, &options, "default")
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	status = warnoptions_extend(config, &options, env_warnoptions)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = warnoptions_extend(config, &options, cmdline_warnoptions)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	/* If the bytes_warning_flag isn't set, bytesobject.c and bytearrayobject.c
	 * don't even try to emit a warning, so we skip setting the filter in that
	 * case.
	 */
	if config.BytesWarning != 0 {
		var filter string
		if config.BytesWarning > 1 {
			filter = "error::BytesWarning"
		} else {
			filter = "default::BytesWarning"
		}
		status = warnoptions_append(config, &options, filter)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	status = warnoptions_extend(config, &options, sys_warnoptions)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	/* Always add all PyConfig.warnoptions options */
	status = _PyWideStringList_Extend(&options, config.Warnoptions)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	config.Warnoptions = options
	return _PyStatus_OK()
}

// config_update_argv makes config's argv the arguments from opt_index on,
// with argv[0] "-c" or "-m" for a command or a module.
func config_update_argv(config *PyConfig, opt_index int) PyStatus {
	cmdline_argv := config.Argv
	var config_argv []string

	/* Copy argv to be able to modify it (to force -c/-m) */
	if len(cmdline_argv) <= opt_index {
		/* Ensure at least one (empty) argument is seen */
		status := PyWideStringList_Append(&config_argv, "")
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	} else {
		config_argv = slices.Clone(cmdline_argv[opt_index:])
	}

	var arg0 string
	if config.RunCommand != nil {
		/* Force sys.argv[0] = '-c' */
		arg0 = "-c"
	} else if config.RunModule != nil {
		/* Force sys.argv[0] = '-m'*/
		arg0 = "-m"
	}

	if arg0 != "" {
		config_argv[0] = arg0
	}

	config.Argv = config_argv
	return _PyStatus_OK()
}

// core_read_precmdline reads the options of the command line that the
// pre-configuration reads (-E, -I and -X) into config.
func core_read_precmdline(config *PyConfig, precmdline *_PyPreCmdline) PyStatus {
	var status PyStatus

	if config.ParseArgv == 1 {
		precmdline.Argv = slices.Clone(config.Argv)
	}

	var preconfig PyPreConfig

	status = _PyPreConfig_InitFromPreConfig(&preconfig, &config.runtime.preconfig)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	_PyPreConfig_GetConfig(&preconfig, config)

	status = _PyPreCmdline_Read(precmdline, &preconfig)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = _PyPreCmdline_SetConfig(precmdline, config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}
	return _PyStatus_OK()
}

/* Get run_filename absolute path */
func config_run_filename_abspath(config *PyConfig) PyStatus {
	if config.RunFilename == nil {
		return _PyStatus_OK()
	}

	if !MS_WINDOWS {
		if _Py_isabs(*config.RunFilename) {
			/* path is already absolute */
			return _PyStatus_OK()
		}
	}

	abs_filename, ok := _Py_abspath(config.runtime, *config.RunFilename)
	if !ok {
		/* failed to get the absolute path of the command line filename:
		   ignore the error, keep the relative path */
		return _PyStatus_OK()
	}

	config.RunFilename = &abs_filename
	return _PyStatus_OK()
}

// config_read_cmdline reads the command line and the warning options.
func config_read_cmdline(config *PyConfig) PyStatus {
	var status PyStatus
	var cmdline_warnoptions []string
	var env_warnoptions []string
	var sys_warnoptions []string

	if config.ParseArgv < 0 {
		config.ParseArgv = 1
	}

	if config.ParseArgv == 1 {
		var opt_index int
		status = config_parse_cmdline(config, &cmdline_warnoptions, &opt_index)
		if _PyStatus_EXCEPTION(status) {
			return status
		}

		status = config_run_filename_abspath(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}

		status = config_update_argv(config, opt_index)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	} else {
		status = config_run_filename_abspath(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if config.UseEnvironment != 0 {
		status = config_init_env_warnoptions(config, &env_warnoptions)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	/* Handle early PySys_AddWarnOption() calls */
	// orochi: there are none (see the top of the file).

	status = config_init_warnoptions(config,
		cmdline_warnoptions,
		env_warnoptions,
		sys_warnoptions)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	return _PyStatus_OK()
}

// _PyConfig_SetPyArgv sets config's argv to the arguments args (decoded
// with Py_DecodeLocale when they are bytes).
func _PyConfig_SetPyArgv(config *PyConfig, args *_PyArgv) PyStatus {
	status := _Py_PreInitializeFromConfig(config, args)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	return _PyArgv_AsWstrList(config.runtime, args, &config.Argv)
}

// Set config.argv: decode argv using Py_DecodeLocale(). Pre-initialize Python
// if needed to ensure that encodings are properly configured.
func PyConfig_SetBytesArgv(config *PyConfig, argv []string) PyStatus {
	args := _PyArgv{
		UseBytesArgv: 1,
		BytesArgv:    argv,
		WcharArgv:    nil}
	return _PyConfig_SetPyArgv(config, &args)
}

// PyConfig_SetArgv sets config's argv to argv, which is already decoded.
func PyConfig_SetArgv(config *PyConfig, argv []string) PyStatus {
	args := _PyArgv{
		UseBytesArgv: 0,
		BytesArgv:    nil,
		WcharArgv:    argv}
	return _PyConfig_SetPyArgv(config, &args)
}

// PyConfig_SetWideStringList sets *list to a copy of items.
func PyConfig_SetWideStringList(config *PyConfig, list *[]string, items []string) PyStatus {
	status := _Py_PreInitializeFromConfig(config, nil)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	*list = slices.Clone(items)
	return _PyStatus_OK()
}

// Read the configuration into PyConfig from:
//
//   - Command line arguments
//   - Environment variables
//   - Py_xxx global configuration variables
//
// The only side effects are to modify config and to call _Py_SetArgcArgv().
func _PyConfig_Read(config *PyConfig, compute_path_config int) PyStatus {
	var status PyStatus

	status = _Py_PreInitializeFromConfig(config, nil)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	// orochi: config_get_global_vars(): there are no global variables.

	if len(config.OrigArgv) == 0 &&
		!(len(config.Argv) == 1 &&
			config.Argv[0] == "") {
		config.OrigArgv = slices.Clone(config.Argv)
	}

	precmdline := _PyPreCmdline_INIT(config.Environ)
	status = core_read_precmdline(config, &precmdline)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if config.Isolated != 0 {
		config.SafePath = 1
		config.UseEnvironment = 0
		config.UserSiteDirectory = 0
	}

	status = config_read_cmdline(config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	/* Handle early PySys_AddXOption() calls */
	// orochi: there are none (see the top of the file).

	status = config_read(config, compute_path_config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	return _PyStatus_OK()
}

// PyConfig_Read reads the configuration from the command line and the
// environment variables into config, without the path configuration.
func PyConfig_Read(config *PyConfig) PyStatus {
	return _PyConfig_Read(config, 0)
}

// config_add_xoption adds the -X option str to dict: its name with the
// value after "=", or True.
func config_add_xoption(ts *ThreadState, dict Value, str string) int {
	var name, value Value

	name_end := strings.IndexByte(str, '=')
	if name_end < 0 {
		name = PyUnicode_FromString(str)
		value = Py_True
	} else {
		name = PyUnicode_FromString(str[:name_end])
		value = PyUnicode_FromString(str[name_end+1:])
	}
	if PyDict_SetItem(ts, dict, name, value) < 0 {
		return -1
	}
	return 0
}

// _PyConfig_CreateXOptionsDict returns sys._xoptions: the dict of
// config's -X options.
func _PyConfig_CreateXOptionsDict(ts *ThreadState, config *PyConfig) Value {
	dict := PyDict_New()
	if dict.IsNULL() {
		return NULL
	}

	for _, option := range config.Xoptions {
		if config_add_xoption(ts, dict, option) < 0 {
			return NULL
		}
	}
	return dict
}

/* --- Python/preconfig.c ------------------------------------------ */

// _PyArgv is the command line given to the start-up: bytes to decode
// with Py_DecodeLocale or wide strings.
// orochi: the count of arguments is the length of the slices.
type _PyArgv struct {
	UseBytesArgv int
	BytesArgv    []string
	WcharArgv    []string
}

/* Decode bytes_argv using Py_DecodeLocale() */
func _PyArgv_AsWstrList(runtime *_PyRuntimeState, args *_PyArgv, list *[]string) PyStatus {
	if args.UseBytesArgv != 0 {
		wargv := make([]string, 0, len(args.BytesArgv))
		for _, a := range args.BytesArgv {
			// orochi: Py_DecodeLocale never fails, so the error
			// DECODE_LOCALE_ERR("command line arguments") never
			// happens.
			arg := Py_DecodeLocale(runtime, a)
			wargv = append(wargv, arg)
		}

		*list = wargv
	} else {
		*list = slices.Clone(args.WcharArgv)
	}
	return _PyStatus_OK()
}

// _PyPreCmdline is what the pre-configuration reads of the command line.
type _PyPreCmdline struct {
	Argv                []string
	Xoptions            []string /* "-X value" option */
	Isolated            int      /* -I option */
	UseEnvironment      int      /* -E option */
	DevMode             int      /* -X dev and PYTHONDEVMODE */
	WarnDefaultEncoding int      /* -X warn_default_encoding and PYTHONWARNDEFAULTENCODING */

	// environ is the environment (nil: the process's). orochi: CPython
	// reads the process's with getenv().
	environ []string
}

// _PyPreCmdline_INIT returns an empty _PyPreCmdline over the environment
// environ.
func _PyPreCmdline_INIT(environ []string) _PyPreCmdline {
	return _PyPreCmdline{
		UseEnvironment: -1,
		Isolated:       -1,
		DevMode:        -1,
		environ:        environ}
}

/* Note: _PyPreCmdline_INIT sets other fields to 0/NULL */

// _PyPreCmdline_SetArgv sets cmdline's argv to the arguments args.
func _PyPreCmdline_SetArgv(runtime *_PyRuntimeState, cmdline *_PyPreCmdline, args *_PyArgv) PyStatus {
	return _PyArgv_AsWstrList(runtime, args, &cmdline.Argv)
}

// precmdline_get_preconfig copies the options that config sets into
// cmdline.
func precmdline_get_preconfig(cmdline *_PyPreCmdline, config *PyPreConfig) {
	if config.Isolated != -1 {
		cmdline.Isolated = config.Isolated
	}
	if config.UseEnvironment != -1 {
		cmdline.UseEnvironment = config.UseEnvironment
	}
	if config.DevMode != -1 {
		cmdline.DevMode = config.DevMode
	}
}

// precmdline_set_preconfig copies cmdline's options into config.
func precmdline_set_preconfig(cmdline *_PyPreCmdline, config *PyPreConfig) {
	config.Isolated = cmdline.Isolated
	config.UseEnvironment = cmdline.UseEnvironment
	config.DevMode = cmdline.DevMode
}

// _PyPreCmdline_SetConfig copies cmdline's options and -X options into
// config.
func _PyPreCmdline_SetConfig(cmdline *_PyPreCmdline, config *PyConfig) PyStatus {
	status := _PyWideStringList_Extend(&config.Xoptions, cmdline.Xoptions)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	config.Isolated = cmdline.Isolated
	config.UseEnvironment = cmdline.UseEnvironment
	config.DevMode = cmdline.DevMode
	config.WarnDefaultEncoding = cmdline.WarnDefaultEncoding
	return _PyStatus_OK()
}

/* Parse the command line arguments */
func precmdline_parse_cmdline(cmdline *_PyPreCmdline) PyStatus {
	argv := cmdline.Argv

	g := _PyOS_ResetGetOpt(nil, io.Discard)
	/* Don't log parsing errors into stderr here: PyConfig_Read()
	   is responsible for that */
	g.opterr = 0
	for {
		longindex := -1
		c := g._PyOS_GetOpt(argv, &longindex)

		if c == EOF || c == 'c' || c == 'm' {
			break
		}

		switch c {
		case 'E':
			cmdline.UseEnvironment = 0

		case 'I':
			cmdline.Isolated = 1

		case 'X':
			status := PyWideStringList_Append(&cmdline.Xoptions,
				g.optarg)
			if _PyStatus_EXCEPTION(status) {
				return status
			}

		default:
			/* ignore other argument:
			   handled by PyConfig_Read() */
		}
	}

	return _PyStatus_OK()
}

// _PyPreCmdline_Read reads -E, -I, -X, PYTHONDEVMODE and
// PYTHONWARNDEFAULTENCODING into cmdline.
func _PyPreCmdline_Read(cmdline *_PyPreCmdline, preconfig *PyPreConfig) PyStatus {
	precmdline_get_preconfig(cmdline, preconfig)

	if preconfig.ParseArgv != 0 {
		status := precmdline_parse_cmdline(cmdline)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	/* isolated, use_environment */
	if cmdline.Isolated < 0 {
		cmdline.Isolated = 0
	}
	if cmdline.Isolated > 0 {
		cmdline.UseEnvironment = 0
	}
	if cmdline.UseEnvironment < 0 {
		cmdline.UseEnvironment = 0
	}

	/* dev_mode */
	if _, ok := _Py_get_xoption(cmdline.Xoptions, "dev"); cmdline.DevMode < 0 &&
		(ok ||
			_Py_GetEnv(cmdline.environ, cmdline.UseEnvironment, "PYTHONDEVMODE") != "") {
		cmdline.DevMode = 1
	}
	if cmdline.DevMode < 0 {
		cmdline.DevMode = 0
	}

	// warn_default_encoding
	if _, ok := _Py_get_xoption(cmdline.Xoptions, "warn_default_encoding"); ok ||
		_Py_GetEnv(cmdline.environ, cmdline.UseEnvironment, "PYTHONWARNDEFAULTENCODING") != "" {
		cmdline.WarnDefaultEncoding = 1
	}

	return _PyStatus_OK()
}

/* --- PyPreConfig ----------------------------------------------- */

// PyPreConfig is the configuration that CPython reads before the
// interpreter's: the locale, the UTF-8 Mode and the memory allocators.
type PyPreConfig struct {
	ConfigInit int /* _PyConfigInitEnum value */

	/* Parse Py_PreInitializeFromBytesArgs() arguments?
	   See PyConfig.parse_argv */
	ParseArgv int

	/* If greater than 0, enable isolated mode: sys.path contains
	   neither the script's directory nor the user's site-packages directory.

	   Set to 1 by the -I command line option. If set to -1 (default), inherit
	   Py_IsolatedFlag value. */
	Isolated int

	/* If greater than 0: use environment variables.
	   Set to 0 by -E command line option. If set to -1 (default), it is
	   set to !Py_IgnoreEnvironmentFlag. */
	UseEnvironment int

	/* Set the LC_CTYPE locale to the user preferred locale? If equals to 0,
	   set coerce_c_locale and coerce_c_locale_warn to 0. */
	ConfigureLocale int

	/* Coerce the LC_CTYPE locale if it's equal to "C"? (PEP 538) ... */
	CoerceCLocale int

	/* Emit a warning if the LC_CTYPE locale is coerced? ... */
	CoerceCLocaleWarn int

	// LegacyWindowsFsEncoding is read on Windows only (CPython's
	// MS_WINDOWS member).
	LegacyWindowsFsEncoding int

	/* Enable UTF-8 mode? (PEP 540)

	   If equal to 1, use the UTF-8 encoding and use "surrogateescape" for the
	   stdin & stdout error handlers.

	   Enabled by default (equal to 1; PEP 686), or if Py_UTF8Mode=1,
	   or if "-X utf8=1" or PYTHONUTF8=1.

	   Set to 0 by "-X utf8=0" or PYTHONUTF8=0. */
	Utf8Mode int

	/* If non-zero, enable the Python Development Mode.

	   Set to 1 by the -X dev command line option. Set by the PYTHONDEVMODE
	   environment variable. */
	DevMode int

	/* Memory allocator: PYTHONMALLOC env var.
	   See PyMemAllocatorName for valid values. */
	Allocator int
}

// The values of PyPreConfig.Allocator (PyMemAllocatorName).
const (
	PYMEM_ALLOCATOR_NOT_SET = iota
	PYMEM_ALLOCATOR_DEFAULT
	PYMEM_ALLOCATOR_DEBUG
	PYMEM_ALLOCATOR_MALLOC
	PYMEM_ALLOCATOR_MALLOC_DEBUG
	PYMEM_ALLOCATOR_PYMALLOC
	PYMEM_ALLOCATOR_PYMALLOC_DEBUG
	PYMEM_ALLOCATOR_MIMALLOC
	PYMEM_ALLOCATOR_MIMALLOC_DEBUG
)

// _PyPreConfig_InitCompatConfig sets config to the defaults of the
// Py_Initialize() API.
func _PyPreConfig_InitCompatConfig(config *PyPreConfig) {
	*config = PyPreConfig{}

	config.ConfigInit = _PyConfig_INIT_COMPAT
	config.ParseArgv = 0
	config.Isolated = -1
	config.UseEnvironment = -1
	config.ConfigureLocale = 1

	/* gh-80624: C locale coercion (PEP 538) is disabled by default using
	   the Compat configuration.

	   Py_UTF8Mode=0 disables the UTF-8 mode. PYTHONUTF8 environment variable
	   is ignored (even if use_environment=1). */
	config.Utf8Mode = 1
	config.CoerceCLocale = 0
	config.CoerceCLocaleWarn = 0

	config.DevMode = -1
	config.Allocator = PYMEM_ALLOCATOR_NOT_SET
	if MS_WINDOWS {
		config.LegacyWindowsFsEncoding = -1
	}
}

// PyPreConfig_InitPythonConfig sets config to the defaults of the python
// command.
func PyPreConfig_InitPythonConfig(config *PyPreConfig) {
	_PyPreConfig_InitCompatConfig(config)

	config.ConfigInit = _PyConfig_INIT_PYTHON
	config.Isolated = 0
	config.ParseArgv = 1
	config.UseEnvironment = 1
	/* Set to -1 to enable C locale coercion (PEP 538) depending on
	   the LC_CTYPE locale, PYTHONUTF8 and PYTHONCOERCECLOCALE
	   environment variables. */
	config.CoerceCLocale = -1
	config.CoerceCLocaleWarn = -1
	config.Utf8Mode = -1
	if MS_WINDOWS {
		config.LegacyWindowsFsEncoding = 0
	}
}

// PyPreConfig_InitIsolatedConfig sets config to the defaults of an
// interpreter isolated from the system.
func PyPreConfig_InitIsolatedConfig(config *PyPreConfig) {
	_PyPreConfig_InitCompatConfig(config)

	config.ConfigInit = _PyConfig_INIT_ISOLATED
	config.ConfigureLocale = 0
	config.Isolated = 1
	config.UseEnvironment = 0
	config.Utf8Mode = 1
	config.DevMode = 0
	if MS_WINDOWS {
		config.LegacyWindowsFsEncoding = 0
	}
}

// _PyPreConfig_InitFromPreConfig sets config to the Python
// configuration's defaults, then to config2.
func _PyPreConfig_InitFromPreConfig(config *PyPreConfig, config2 *PyPreConfig) PyStatus {
	PyPreConfig_InitPythonConfig(config)
	preconfig_copy(config, config2)
	return _PyStatus_OK()
}

// _PyPreConfig_InitFromConfig sets preconfig to the defaults of config's
// kind, then to config's options.
func _PyPreConfig_InitFromConfig(preconfig *PyPreConfig, config *PyConfig) {
	switch config.ConfigInit {
	case _PyConfig_INIT_PYTHON:
		PyPreConfig_InitPythonConfig(preconfig)
	case _PyConfig_INIT_ISOLATED:
		PyPreConfig_InitIsolatedConfig(preconfig)
	default:
		_PyPreConfig_InitCompatConfig(preconfig)
	}

	_PyPreConfig_GetConfig(preconfig, config)
}

// preconfig_copy copies config2 to config.
func preconfig_copy(config *PyPreConfig, config2 *PyPreConfig) {
	*config = *config2
}

// _PyPreConfig_GetConfig copies the options that config sets into
// preconfig.
func _PyPreConfig_GetConfig(preconfig *PyPreConfig, config *PyConfig) {
	if config.ParseArgv != -1 {
		preconfig.ParseArgv = config.ParseArgv
	}
	if config.Isolated != -1 {
		preconfig.Isolated = config.Isolated
	}
	if config.UseEnvironment != -1 {
		preconfig.UseEnvironment = config.UseEnvironment
	}
	if config.DevMode != -1 {
		preconfig.DevMode = config.DevMode
	}
}

// _Py_GetEnv returns the environment variable name of environ (nil: the
// process's environment), or "" when it is unset or empty or
// use_environment is 0.
func _Py_GetEnv(environ []string, use_environment int, name string) string {
	if use_environment == 0 {
		return ""
	}

	v, ok := getenv(environ, name)
	if ok && v != "" {
		return v
	}
	return ""
}

// getenv returns the variable name of environ, or of the process's
// environment when environ is nil: C's getenv(), which returns the first
// definition.
func getenv(environ []string, name string) (string, bool) {
	if environ == nil {
		return os.LookupEnv(name)
	}
	for _, kv := range environ {
		if len(kv) > len(name) && kv[len(name)] == '=' && kv[:len(name)] == name {
			return kv[len(name)+1:], true
		}
	}
	return "", false
}

// _Py_str_to_int converts the decimal str to *result as strtol does,
// failing (-1) on anything after the number or outside the range of a C
// int.
func _Py_str_to_int(str string, result *int) int {
	value, endptr, erange := strtolEndptr(str)
	if endptr != len(str) || erange {
		return -1
	}
	if value < INT_MIN || value > INT_MAX {
		return -1
	}

	*result = int(value)
	return 0
}

// _Py_get_env_flag raises *flag to the value of the environment variable
// name: its number, or 1 for anything that is not a number at least 0.
func _Py_get_env_flag(environ []string, use_environment int, flag *int, name string) {
	v := _Py_GetEnv(environ, use_environment, name)
	if v == "" {
		return
	}
	var value int
	if _Py_str_to_int(v, &value) < 0 || value < 0 {
		/* PYTHONDEBUG=text and PYTHONDEBUG=-2 behave as PYTHONDEBUG=1 */
		value = 1
	}
	if *flag < value {
		*flag = value
	}
}

// _Py_get_xoption returns the first -X option of xoptions named name
// ("name" or "name=value"), or "" and false.
func _Py_get_xoption(xoptions []string, name string) (string, bool) {
	for _, option := range xoptions {
		n := option
		if sep := strings.IndexByte(option, '='); sep >= 0 {
			n = option[:sep]
		}
		if n == name {
			return option, true
		}
	}
	return "", false
}

// preconfig_init_utf8_mode reads -X utf8 and PYTHONUTF8 into config's
// utf8_mode, which defaults to 1. orochi: with the runtime state, whose
// LC_CTYPE locale it no longer reads.
func preconfig_init_utf8_mode(runtime *_PyRuntimeState, config *PyPreConfig, cmdline *_PyPreCmdline) PyStatus {
	if MS_WINDOWS {
		if config.LegacyWindowsFsEncoding != 0 {
			config.Utf8Mode = 0
		}
	}

	if config.Utf8Mode >= 0 {
		return _PyStatus_OK()
	}

	if xopt, ok := _Py_get_xoption(cmdline.Xoptions, "utf8"); ok {
		if sep := strings.IndexByte(xopt, '='); sep >= 0 {
			xopt = xopt[sep+1:]
			if xopt == "1" {
				config.Utf8Mode = 1
			} else if xopt == "0" {
				config.Utf8Mode = 0
			} else {
				return _PyStatus_ERR("invalid -X utf8 option value")
			}
		} else {
			config.Utf8Mode = 1
		}
		return _PyStatus_OK()
	}

	opt := _Py_GetEnv(cmdline.environ, config.UseEnvironment, "PYTHONUTF8")
	if opt != "" {
		if opt == "1" {
			config.Utf8Mode = 1
		} else if opt == "0" {
			config.Utf8Mode = 0
		} else {
			return _PyStatus_ERR("invalid PYTHONUTF8 environment " +
				"variable value")
		}
		return _PyStatus_OK()
	}

	config.Utf8Mode = 1
	return _PyStatus_OK()
}

// preconfig_init_coerce_c_locale reads PYTHONCOERCECLOCALE and whether the
// LC_CTYPE locale is the legacy C locale, which is coerced (PEP 538).
// orochi: with the runtime state (see _Py_LegacyLocaleDetected).
func preconfig_init_coerce_c_locale(runtime *_PyRuntimeState, config *PyPreConfig, environ []string) {
	if config.ConfigureLocale == 0 {
		config.CoerceCLocale = 0
		config.CoerceCLocaleWarn = 0
		return
	}

	env := _Py_GetEnv(environ, config.UseEnvironment, "PYTHONCOERCECLOCALE")
	if env != "" {
		if env == "0" {
			if config.CoerceCLocale < 0 {
				config.CoerceCLocale = 0
			}
		} else if env == "warn" {
			if config.CoerceCLocaleWarn < 0 {
				config.CoerceCLocaleWarn = 1
			}
		} else {
			if config.CoerceCLocale < 0 {
				config.CoerceCLocale = 1
			}
		}
	}

	/* Test if coerce_c_locale equals to -1 or equals to 1:
	   PYTHONCOERCECLOCALE=1 doesn't imply that the C locale is always coerced.
	   It is only coerced if if the LC_CTYPE locale is "C". */
	if config.CoerceCLocale < 0 || config.CoerceCLocale == 1 {
		/* The C locale enables the C locale coercion (PEP 538) */
		if _Py_LegacyLocaleDetected(runtime, 0) != 0 {
			config.CoerceCLocale = 2
		} else {
			config.CoerceCLocale = 0
		}
	}

	if config.CoerceCLocaleWarn < 0 {
		config.CoerceCLocaleWarn = 0
	}
}

// preconfig_init_allocator reads PYTHONMALLOC.
// orochi: the name is checked as CPython's default build checks it, but
// selects nothing (see the top of the file).
func preconfig_init_allocator(config *PyPreConfig, environ []string) PyStatus {
	if config.Allocator == PYMEM_ALLOCATOR_NOT_SET {
		/* bpo-34247. The PYTHONMALLOC environment variable has the priority
		   over PYTHONDEV env var and "-X dev" command line option.
		   For example, PYTHONMALLOC=malloc PYTHONDEVMODE=1 sets the memory
		   allocators to "malloc" (and not to "debug"). */
		envvar := _Py_GetEnv(environ, config.UseEnvironment, "PYTHONMALLOC")
		if envvar != "" {
			var name int
			if _PyMem_GetAllocatorName(envvar, &name) < 0 {
				return _PyStatus_ERR("PYTHONMALLOC: unknown allocator")
			}
			config.Allocator = name
		}
	}

	if config.DevMode != 0 && config.Allocator == PYMEM_ALLOCATOR_NOT_SET {
		config.Allocator = PYMEM_ALLOCATOR_DEBUG
	}
	return _PyStatus_OK()
}

// _PyMem_GetAllocatorName stores in *allocator the allocator named name
// (Objects/obmalloc.c, in a build with pymalloc and mimalloc), or returns
// -1 for an unknown name.
func _PyMem_GetAllocatorName(name string, allocator *int) int {
	switch name {
	case "", "default":
		*allocator = PYMEM_ALLOCATOR_DEFAULT
	case "debug":
		*allocator = PYMEM_ALLOCATOR_DEBUG
	case "pymalloc":
		*allocator = PYMEM_ALLOCATOR_PYMALLOC
	case "pymalloc_debug":
		*allocator = PYMEM_ALLOCATOR_PYMALLOC_DEBUG
	case "mimalloc":
		*allocator = PYMEM_ALLOCATOR_MIMALLOC
	case "mimalloc_debug":
		*allocator = PYMEM_ALLOCATOR_MIMALLOC_DEBUG
	case "malloc":
		*allocator = PYMEM_ALLOCATOR_MALLOC
	case "malloc_debug":
		*allocator = PYMEM_ALLOCATOR_MALLOC_DEBUG
	default:
		/* unknown allocator */
		return -1
	}
	return 0
}

// preconfig_read reads the pre-configuration from the command line and
// the environment variables.
// orochi: with the runtime state, whose C library's locale
// preconfig_init_coerce_c_locale and preconfig_init_utf8_mode read.
func preconfig_read(runtime *_PyRuntimeState, config *PyPreConfig, cmdline *_PyPreCmdline) PyStatus {
	var status PyStatus

	status = _PyPreCmdline_Read(cmdline, config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	precmdline_set_preconfig(cmdline, config)

	/* legacy_windows_fs_encoding, coerce_c_locale, utf8_mode */
	if MS_WINDOWS {
		_Py_get_env_flag(cmdline.environ, config.UseEnvironment,
			&config.LegacyWindowsFsEncoding,
			"PYTHONLEGACYWINDOWSFSENCODING")
	}

	preconfig_init_coerce_c_locale(runtime, config, cmdline.environ)

	status = preconfig_init_utf8_mode(runtime, config, cmdline)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	/* allocator */
	status = preconfig_init_allocator(config, cmdline.environ)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	return _PyStatus_OK()
}

/* Read the configuration from:

   - command line arguments
   - environment variables
   - Py_xxx global configuration variables
   - the LC_CTYPE locale */
// orochi: _PyRuntime_Initialize() has made runtime.
func _PyPreConfig_Read(runtime *_PyRuntimeState, config *PyPreConfig, args *_PyArgv) PyStatus {
	var status PyStatus

	// orochi: preconfig_get_global_vars(): there are no global variables.

	/* Copy LC_CTYPE locale, since it's modified later */
	loc := runtime.setlocale(LC_CTYPE, nil)
	if loc == nil {
		return _PyStatus_ERR("failed to LC_CTYPE locale")
	}
	init_ctype_locale := *loc

	/* Save the config to be able to restore it if encodings change */
	var save_config PyPreConfig

	status = _PyPreConfig_InitFromPreConfig(&save_config, config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	/* Set LC_CTYPE to the user preferred locale */
	if config.ConfigureLocale != 0 {
		_Py_SetLocaleFromEnv(runtime, LC_CTYPE)
	}

	var save_runtime_config PyPreConfig
	preconfig_copy(&save_runtime_config, &runtime.preconfig)

	cmdline := _PyPreCmdline_INIT(runtime.environ)
	locale_coerced := 0
	loops := 0

	for {
		utf8_mode := config.Utf8Mode

		/* Watchdog to prevent an infinite loop */
		loops++
		if loops == 3 {
			status = _PyStatus_ERR("Encoding changed twice while " +
				"reading the configuration")
			goto done
		}

		/* bpo-34207: Py_DecodeLocale() and Py_EncodeLocale() depend
		   on the utf8_mode and legacy_windows_fs_encoding members
		   of _PyRuntime.preconfig. */
		preconfig_copy(&runtime.preconfig, config)

		if args != nil {
			// Set command line arguments at each iteration. If they are bytes
			// strings, they are decoded from the new encoding.
			status = _PyPreCmdline_SetArgv(runtime, &cmdline, args)
			if _PyStatus_EXCEPTION(status) {
				goto done
			}
		}

		status = preconfig_read(runtime, config, &cmdline)
		if _PyStatus_EXCEPTION(status) {
			goto done
		}

		/* The legacy C locale assumes ASCII as the default text encoding, which
		 * causes problems not only for the CPython runtime, but also other
		 * components like GNU readline.
		 *
		 * Accordingly, when the CLI detects it, it attempts to coerce it to a
		 * more capable UTF-8 based alternative.
		 *
		 * See the documentation of the PYTHONCOERCECLOCALE setting for more
		 * details.
		 */
		encoding_changed := 0
		if config.CoerceCLocale != 0 && locale_coerced == 0 {
			locale_coerced = 1
			_Py_CoerceLegacyLocale(runtime, 0)
			encoding_changed = 1
		}

		if utf8_mode == -1 {
			if config.Utf8Mode == 1 {
				/* UTF-8 Mode enabled */
				encoding_changed = 1
			}
		} else {
			if config.Utf8Mode != utf8_mode {
				encoding_changed = 1
			}
		}

		if encoding_changed == 0 {
			break
		}

		/* Reset the configuration before reading again the configuration,
		   just keep UTF-8 Mode and coerce C locale value. */
		new_utf8_mode := config.Utf8Mode
		new_coerce_c_locale := config.CoerceCLocale
		preconfig_copy(config, &save_config)
		config.Utf8Mode = new_utf8_mode
		config.CoerceCLocale = new_coerce_c_locale

		/* The encoding changed: read again the configuration
		   with the new encoding */
	}
	status = _PyStatus_OK()

done:
	// Revert side effects
	runtime.setlocale(LC_CTYPE, &init_ctype_locale)
	preconfig_copy(&runtime.preconfig, &save_runtime_config)
	// orochi: _PyPreCmdline_Clear(&cmdline): there is nothing to free.
	return status
}

/* Write the pre-configuration:

   - set the memory allocators
   - set Py_xxx global configuration variables
   - set the LC_CTYPE locale (coerce C locale, PEP 538) and set the UTF-8 mode
     (PEP 540)

   The applied configuration is written into _PyRuntime.preconfig.
   If the C locale cannot be coerced, set coerce_c_locale to 0.

   Do nothing if called after Py_Initialize(): ignore the new
   pre-configuration. */
// orochi: there are no allocators and no global variables to set (see
// the top of the file).
func _PyPreConfig_Write(runtime *_PyRuntimeState, src_config *PyPreConfig) PyStatus {
	var config PyPreConfig

	status := _PyPreConfig_InitFromPreConfig(&config, src_config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if runtime.coreInitialized != 0 {
		/* bpo-34008: Calling this functions after Py_Initialize() ignores
		   the new configuration. */
		return _PyStatus_OK()
	}

	// orochi: _PyMem_SetupAllocators() and preconfig_set_global_vars():
	// see the top of the file.

	if config.ConfigureLocale != 0 {
		if config.CoerceCLocale != 0 {
			if _Py_CoerceLegacyLocale(runtime, config.CoerceCLocaleWarn) == 0 {
				/* C locale not coerced */
				config.CoerceCLocale = 0
			}
		}

		/* Set LC_CTYPE to the user preferred locale */
		_Py_SetLocaleFromEnv(runtime, LC_CTYPE)
	}

	/* Write the new pre-configuration into _PyRuntime */
	preconfig_copy(&runtime.preconfig, &config)

	return _PyStatus_OK()
}

/* --- The path configuration (Python/pathconfig.c, Modules/getpath.c) --- */

// _PyPathConfig_UpdateGlobal copies the path configuration of config to
// the process's (_Py_path_config). orochi: there is no global path
// configuration; Py_GetPath and the like are not translated.
func _PyPathConfig_UpdateGlobal(config *PyConfig) PyStatus {
	return _PyStatus_OK()
}

// Compute module search path from argv[0] or the current working
// directory ("-m module" case) which will be prepended to sys.argv:
// sys.path[0].
//
// Return 1 if the path is correctly resolved and written into *path0_p.
//
// Return 0 if it fails to resolve the full path. For example, return 0 if the
// current working directory has been removed (bpo-36236) or if argv is empty.
//
// Raise an exception and return -1 on error.
func _PyPathConfig_ComputeSysPath0(runtime *_PyRuntimeState, argv []string, path0_p *Value) int {
	if len(argv) == 0 {
		/* Leave sys.path unchanged if sys.argv is empty */
		return 0
	}

	argv0 := argv[0]
	have_module_arg := argv0 == "-m"
	have_script_arg := !have_module_arg && argv0 != "-c"

	path0 := argv0
	n := 0

	if have_module_arg {
		fullpath, ok := _Py_wgetcwd(runtime)
		if !ok {
			return 0
		}
		path0 = fullpath
		n = len(path0)
	}

	if !MS_WINDOWS { // HAVE_READLINK
		var link string
		nr := 0

		if have_script_arg {
			link, nr = _Py_wreadlink(runtime, path0)
		}
		if nr > 0 {
			/* It's a symlink */
			if link[0] == SEP {
				path0 = link /* Link to absolute path */
			} else if strings.IndexByte(link, SEP) < 0 {
				/* Link without path */
			} else {
				/* Must join(dirname(path0), link) */
				q := strings.LastIndexByte(path0, SEP)
				if q < 0 {
					/* path0 without path */
					path0 = link
				} else {
					path0 = path0[:q+1] + link
				}
			}
		}
	}

	p := -1

	if MS_WINDOWS { // SEP == '\\'
		/* Special case for Microsoft filename syntax */
		if have_script_arg {
			/* Replace the first element in argv with the full path. */
			// orochi: GetFullPathNameW is filepath.Abs.
			if cpath := Py_EncodeLocale(runtime, path0, nil); cpath != nil {
				if fullpath, err := filepath.Abs(*cpath); err == nil {
					path0 = Py_DecodeLocale(runtime, fullpath)
				}
			}
			p = strings.LastIndexByte(path0, '\\')
			/* Test for alternate separator */
			from := 0
			if p >= 0 {
				from = p
			}
			if q := strings.LastIndexByte(path0[from:], '/'); q >= 0 {
				p = from + q
			}
			if p >= 0 {
				n = p + 1
				if n > 1 && path0[p-1] != ':' {
					n-- /* Drop trailing separator */
				}
			}
		}
	} else {
		/* All other filename syntaxes */
		if have_script_arg {
			if fullpath, ok := _Py_wrealpath(runtime, path0); ok { // HAVE_REALPATH
				path0 = fullpath
			}
			p = strings.LastIndexByte(path0, SEP)
		}
		if p >= 0 {
			n = p + 1
			if n > 1 { /* Special case for Unix filename syntax */
				/* Drop trailing separator */
				n--
			}
		}
	}

	*path0_p = PyUnicode_FromString(path0[:n])
	return 1
}

/* --- The locale and the file names (Python/fileutils.c, ...) ------ */

// Py_DecodeLocale decodes arg, bytes of the command line, the environment
// or a file name, into a wide string (generalized UTF-8), with the
// surrogateescape error handler: a byte that is not part of a character
// becomes the code point U+DC00 plus the byte. It decodes from UTF-8 on
// macOS (_Py_FORCE_UTF8_FS_ENCODING), in the UTF-8 Mode and in UTF-8
// locales, and else from the encoding of the LC_CTYPE locale
// (run_locale_ctype). orochi: runtime is C's _PyRuntime, whose
// pre-configuration and locale say which; nil, for a call that belongs to
// no run, is UTF-8. This is fileutils.go's _Py_DecodeLocaleEx with
// current_locale 0, which cannot fail with this error handler.
func Py_DecodeLocale(runtime *_PyRuntimeState, arg string) string {
	if wstr, ok := decode_run_locale(runtime, arg); ok {
		return wstr
	}
	i := 0
	for i < len(arg) {
		r, size := utf8.DecodeRuneInString(arg[i:])
		if r == utf8.RuneError && size <= 1 {
			break
		}
		i += size
	}
	if i == len(arg) {
		return arg
	}
	b := make([]byte, 0, len(arg)+8)
	b = append(b, arg[:i]...)
	for i < len(arg) {
		r, size := utf8.DecodeRuneInString(arg[i:])
		if r == utf8.RuneError && size <= 1 {
			b = gutf8.AppendRune(b, 0xDC00+rune(arg[i]))
			i++
			continue
		}
		b = append(b, arg[i:i+size]...)
		i += size
	}
	return string(b)
}

// Py_EncodeLocale is in initconfig_unix.go and initconfig_other.go.

// _Py_isabs reports whether path is absolute (Python/fileutils.c).
func _Py_isabs(path string) bool {
	if MS_WINDOWS {
		return filepath.IsAbs(path)
	}
	return len(path) > 0 && path[0] == SEP
}

// _Py_wgetcwd returns the current directory, as getcwd() gives it
// (Python/fileutils.c). orochi: not os.Getwd, which prefers $PWD.
func _Py_wgetcwd(runtime *_PyRuntimeState) (string, bool) {
	cwd, err := libc_getwd()
	if err != nil {
		return "", false
	}
	return Py_DecodeLocale(runtime, cwd), true
}

// _Py_abspath returns the absolute path of path: the current directory
// for "" and ".", path when it is absolute, else the current directory
// and path joined by SEP, without normalization (Python/fileutils.c).
// orochi: on Windows, the absolute path of filepath.Abs in place of
// GetFullPathNameW.
func _Py_abspath(runtime *_PyRuntimeState, path string) (string, bool) {
	if path == "" || path == "." {
		return _Py_wgetcwd(runtime)
	}

	if _Py_isabs(path) {
		return path, true
	}

	if MS_WINDOWS {
		cpath := Py_EncodeLocale(runtime, path, nil)
		if cpath == nil {
			return "", false
		}
		abs, err := filepath.Abs(*cpath)
		if err != nil {
			return "", false
		}
		return Py_DecodeLocale(runtime, abs), true
	}
	cwd, ok := _Py_wgetcwd(runtime)
	if !ok {
		/* unable to get the current directory */
		return "", false
	}
	return cwd + string(SEP) + path, true
}

// _Py_skiproot returns the sizes of the drive and of the root of path
// (Python/fileutils.c).
func _Py_skiproot(path string) (drvsize, rootsize int) {
	at := func(i int) byte {
		if i < len(path) {
			return path[i]
		}
		return 0
	}
	if !MS_WINDOWS {
		IS_SEP := func(i int) bool { return at(i) == SEP }
		drvsize = 0
		if !IS_SEP(0) {
			// Relative path, e.g.: 'foo'
			rootsize = 0
		} else if !IS_SEP(1) || IS_SEP(2) {
			// Absolute path, e.g.: '/foo', '///foo', '////foo', etc.
			rootsize = 1
		} else {
			// Precisely two leading slashes, e.g.: '//foo'. Implementation defined per POSIX, see
			// https://pubs.opengroup.org/onlinepubs/9699919799/basedefs/V1_chap04.html#tag_04_13
			rootsize = 2
		}
		return drvsize, rootsize
	}

	IS_END := func(i int) bool { return i >= len(path) }
	IS_SEP := func(i int) bool { return at(i) == '\\' || at(i) == '/' }
	SEP_OR_END := func(i int) bool { return IS_SEP(i) || IS_END(i) }
	if IS_SEP(0) {
		if IS_SEP(1) {
			// Device drives, e.g. \\.\device or \\?\device
			// UNC drives, e.g. \\server\share or \\?\UNC\server\share
			var idx int
			if at(2) == '?' && IS_SEP(3) &&
				(at(4) == 'U' || at(4) == 'u') &&
				(at(5) == 'N' || at(5) == 'n') &&
				(at(6) == 'C' || at(6) == 'c') &&
				IS_SEP(7) {
				idx = 8
			} else {
				idx = 2
			}
			for !SEP_OR_END(idx) {
				idx++
			}
			if IS_END(idx) {
				drvsize = idx
				rootsize = 0
			} else {
				idx++
				for !SEP_OR_END(idx) {
					idx++
				}
				drvsize = idx
				if IS_END(idx) {
					rootsize = 0
				} else {
					rootsize = 1
				}
			}
		} else {
			// Relative path with root, e.g. \Windows
			drvsize = 0
			rootsize = 1
		}
	} else if !IS_END(0) && at(1) == ':' {
		drvsize = 2
		if IS_SEP(2) {
			// Absolute drive-letter path, e.g. X:\Windows
			rootsize = 1
		} else {
			// Relative path with drive, e.g. X:Windows
			rootsize = 0
		}
	} else {
		// Relative path, e.g. Windows
		drvsize = 0
		rootsize = 0
	}
	return drvsize, rootsize
}

// _Py_normpath returns path normalized: "." segments and repeated
// separators removed, ".." segments collapsed with the segment before
// them, the trailing separator dropped (on Windows "/" becomes "\\")
// (Python/fileutils.c, _Py_normpath_and_size). orochi: the C function
// works in place on a NUL-terminated buffer; the indexes here stand for
// its pointers, and 0 for the NUL.
func _Py_normpath(path string) string {
	if path == "" {
		return path
	}
	buf := []byte(path)
	at := func(i int) byte {
		if i < len(buf) {
			return buf[i]
		}
		return 0
	}
	ALTSEP := byte(0)
	if MS_WINDOWS {
		ALTSEP = '/'
	}
	IS_END := func(i int) bool { return i >= len(buf) }
	IS_SEP := func(i int) bool { return at(i) == SEP || (ALTSEP != 0 && at(i) == ALTSEP) }
	SEP_OR_END := func(i int) bool { return IS_SEP(i) || IS_END(i) }

	p1 := 0          // sequentially scanned address in the path
	p2 := 0          // destination of a scanned character to be ljusted
	minP2 := 0       // the beginning of the destination range
	lastC := byte(0) // the last ljusted character, p2[-1] in most cases

	drvsize, rootsize := _Py_skiproot(path)
	if drvsize != 0 || rootsize != 0 {
		// Skip past root and update minP2
		p1 = drvsize + rootsize
		if ALTSEP == 0 {
			p2 = p1
		} else {
			for ; p2 < p1; p2++ {
				if buf[p2] == ALTSEP {
					buf[p2] = SEP
				}
			}
		}
		minP2 = p2 - 1
		lastC = buf[minP2]
		if MS_WINDOWS {
			if lastC != SEP {
				minP2++
			}
		}
	}
	if at(p1) == '.' && SEP_OR_END(p1+1) {
		// Skip leading '.\'
		p1++
		lastC = at(p1)
		if ALTSEP != 0 && lastC == ALTSEP {
			lastC = SEP
		}
		for IS_SEP(p1) {
			p1++
		}
	}

	/* if pEnd is specified, check that. Else, check for null terminator */
	for ; !IS_END(p1); p1++ {
		c := buf[p1]
		if ALTSEP != 0 && c == ALTSEP {
			c = SEP
		}
		if lastC == SEP {
			if c == '.' {
				sep_at_1 := SEP_OR_END(p1 + 1)
				sep_at_2 := !sep_at_1 && SEP_OR_END(p1+2)
				if sep_at_2 && at(p1+1) == '.' {
					p3 := p2
					for p3 != minP2 {
						p3--
						if buf[p3] != SEP {
							break
						}
					}
					for p3 != minP2 && buf[p3-1] != SEP {
						p3--
					}
					if p2 == minP2 ||
						(buf[p3] == '.' && at(p3+1) == '.' && IS_SEP(p3+2)) {
						// Previous segment is also ../, so append instead.
						// Relative path does not absorb ../ at minP2 as well.
						buf[p2] = '.'
						p2++
						buf[p2] = '.'
						p2++
						lastC = '.'
					} else if buf[p3] == SEP {
						// Absolute path, so absorb segment
						p2 = p3 + 1
					} else {
						p2 = p3
					}
					p1 += 1
				} else if sep_at_1 {
				} else {
					lastC = c
					buf[p2] = c
					p2++
				}
			} else if c == SEP {
			} else {
				lastC = c
				buf[p2] = c
				p2++
			}
		} else {
			lastC = c
			buf[p2] = c
			p2++
		}
	}
	end := p2 // *p2 = L'\0'
	if p2 != minP2 {
		for {
			p2--
			if p2 == minP2 || buf[p2] != SEP {
				break
			}
			end = p2 // *p2 = L'\0'
		}
	} else {
		p2--
	}
	_ = p2 // *normsize = p2 - path + 1
	return string(buf[:end])
}

// _Py_wreadlink returns the target of the symbolic link path and its
// length, or a length of -1 when path is not a link or cannot be read
// (Python/fileutils.c, which also fails for a target of MAXPATHLEN bytes
// or more).
func _Py_wreadlink(runtime *_PyRuntimeState, path string) (string, int) {
	cpath := Py_EncodeLocale(runtime, path, nil) // _Py_EncodeLocaleRaw(path, NULL)
	if cpath == nil {
		return "", -1 // errno = EINVAL
	}
	link, err := os.Readlink(*cpath)
	if err != nil {
		return "", -1
	}
	wbuf := Py_DecodeLocale(runtime, link)
	return wbuf, len(wbuf)
}

// _Py_wrealpath returns the canonicalized absolute path of path, as
// realpath() gives it, and whether that worked (Python/fileutils.c).
// orochi: realpath() is filepath.EvalSymlinks of the path made absolute
// without cleaning it, which resolves the symbolic links and the ".."
// segments in order as realpath() does; on macOS, realpath() also gives
// each name the case it has on disk, which this does not.
func _Py_wrealpath(runtime *_PyRuntimeState, path string) (string, bool) {
	if path == "" {
		return "", false // errno = ENOENT
	}
	ccpath := Py_EncodeLocale(runtime, path, nil) // _Py_EncodeLocaleRaw(path, NULL)
	if ccpath == nil {
		return "", false // errno = EINVAL
	}
	cpath := *ccpath
	if !filepath.IsAbs(cpath) {
		cwd, err := libc_getwd()
		if err != nil {
			return "", false
		}
		cpath = cwd + string(os.PathSeparator) + cpath
	}
	res, err := filepath.EvalSymlinks(cpath)
	if err != nil {
		return "", false
	}
	return Py_DecodeLocale(runtime, res), true
}

// cfprintf_ls is fprintf(fp, format, wstr) for a format whose one
// conversion is %ls, of the wide string wstr. orochi: the C library
// converts wstr with its LC_CTYPE locale, and prints nothing when it
// cannot convert it; here wstr is encoded as Py_EncodeLocale encodes it,
// which gives the same but for the surrogates U+DC80..U+DCFF, which become
// the bytes they stand for where the C library fails.
func cfprintf_ls(runtime *_PyRuntimeState, fp io.Writer, format string, wstr string) {
	str := Py_EncodeLocale(runtime, wstr, nil)
	if str == nil {
		return
	}
	cfputs(strings.Replace(format, "%ls", *str, 1), fp)
}

// cfputs writes s to the C stream fp, ignoring errors: C's fputs and
// fprintf to stdout and stderr. orochi: fp is the run's stream, a Go
// writer, nil for a stream that is not open, where the text is lost.
func cfputs(s string, fp io.Writer) {
	if fp != nil {
		_, _ = io.WriteString(fp, s)
	}
}

// strtolEndptr parses the decimal integer at the start of s as C's strtol
// (and wcstol) with base 10 do: leading white space, a sign and digits.
// It returns the value, the index of the first byte not parsed (0 when
// there is no number), and whether the value overflowed (ERANGE, with
// the value clamped).
func strtolEndptr(s string) (value int64, endptr int, erange bool) {
	i := 0
	for i < len(s) && (s[i] == ' ' || ('\t' <= s[i] && s[i] <= '\r')) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	var u uint64
	for i < len(s) && '0' <= s[i] && s[i] <= '9' {
		d := uint64(s[i] - '0')
		if u > (1<<63)/10 || u*10 > 1<<63-d {
			erange = true
		} else {
			u = u*10 + d
		}
		i++
	}
	if i == start {
		/* no digits */
		return 0, 0, false
	}
	switch {
	case erange && neg:
		return -1 << 63, i, true
	case erange:
		return 1<<63 - 1, i, true
	case neg:
		return -int64(u), i, false
	case u > 1<<63-1:
		return 1<<63 - 1, i, true
	}
	return int64(u), i, false
}

// strtoulEndptr parses the decimal integer at the start of s as C's strtoul with
// base 10 does: as strtol, but a "-" negates the unsigned value. It
// returns the value, the index of the first byte not parsed (0 when there
// is no number), and whether the value overflowed (ERANGE).
func strtoulEndptr(s string) (value uint64, endptr int, erange bool) {
	i := 0
	for i < len(s) && (s[i] == ' ' || ('\t' <= s[i] && s[i] <= '\r')) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	var u uint64
	for i < len(s) && '0' <= s[i] && s[i] <= '9' {
		d := uint64(s[i] - '0')
		if u > (1<<64-1)/10 || u*10 > 1<<64-1-d {
			erange = true
		} else {
			u = u*10 + d
		}
		i++
	}
	if i == start {
		/* no digits */
		return 0, 0, false
	}
	if erange {
		return 1<<64 - 1, i, true
	}
	if neg {
		u = -u
	}
	return u, i, false
}
