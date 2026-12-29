// Translates the parts of Python/pylifecycle.c of CPython 3.15.3 that start
// an interpreter for a run of the command line and end it: the
// pre-initialization and the initialization from a PyConfig, the sys and
// builtins modules, the standard streams and the __main__ module, the
// subinterpreters (new_interpreter and Py_EndInterpreter), the
// finalization, the fatal errors of the start-up (Py_ExitStatusException),
// Py_Exit and Py_FdIsInteractive; with them _PyImport_InitDefaultImportFunc
// of Python/import.c, which pycore_init_builtins calls, and
// _PyInterpreterState_Clear and interpreter_clear of Python/pystate.c,
// which the finalization calls.
//
// orochi: how this differs from CPython, and what is left out:
//   - There is no process-wide runtime (CPython's _PyRuntime): each run of
//     the start-up has a _PyRuntimeState of its own, which the
//     configuration carries (PyConfig.runtime, which the interpreter's
//     copy of the configuration keeps: interp.config.runtime), and which
//     holds the run's interpreters (interp.runtime): its main interpreter,
//     which Py_InitializeFromConfig makes, and the subinterpreters that
//     new_interpreter makes (Py_NewInterpreterFromConfig). Nor is there a
//     current thread state: Py_InitializeFromConfig returns the thread
//     state of the main interpreter, which Py_RunMain, Py_FinalizeEx and
//     Py_Exit take, and new_interpreter, Py_EndInterpreter and
//     resolve_final_tstate take the thread state that the caller runs.
//   - The _io module is built for darwin and linux only (ioModuleBuilt):
//     on the other platforms, Windows among them, the start-up installs no
//     importers of files (_PyImport_InitExternal, import.go), whose
//     importlib._bootstrap_external imports _io, and does not set
//     builtins.open (init_set_builtins_open): so the modules that can be
//     imported there are the built-in and frozen ones (see
//     init_interp_main).
//   - On darwin and linux the standard streams are the _io streams of
//     pylifecycle_stdio_unix.go over PyConfig's Stdin, Stdout and Stderr;
//     where _io is not built they are the text streams of stdio.go
//     (pylifecycle_stdio_other.go).
//   - What orochi does not have is neither set up nor torn down: the
//     GILState API (PyGILState_*), the memory allocators and the objects'
//     state (so use_main_obmalloc of an interpreter's configuration only
//     sets its feature flag), the tables of tracemalloc (tracemalloc.go),
//     the perf trampoline, the JIT and its executors, cross-interpreter
//     data, the code and dtoa states, the interpreter's callable cache, the
//     watcher of the builtins' dict,
//     Py_REF_DEBUG's and Py_TRACE_REFS's reports, pymalloc's statistics,
//     the statistics of Py_STATS and Py_HASH_STATS builds (_PyEval_Fini,
//     _PyHash_Fini), and the streams of Android's and Apple's system logs.
//     The static types are the process's, readied once (initStaticTypes in
//     typeobject.go).
//   - The C library's LC_CTYPE locale, which the pre-initialization sets
//     and coerces (PEP 538), is emulated for each run (see setlocale), and
//     after the start-up for the run (libc_current_ctype of
//     fileutils.go), as are the environment of a run that has one of its
//     own (PyConfig.Environ, which a subinterpreter copies from the main
//     interpreter's configuration) and the time zone of time.tzset: what
//     a subinterpreter sets there, the main interpreter does not see,
//     where CPython's are the process's.
//   - The finalization (_Py_Finalize) waits for the threads of the
//     threading module, makes the pending calls, calls the functions of the
//     atexit module (_PyAtExit_Call), removes and clears the other thread
//     states, flushes the standard streams, collects garbage, clears the
//     modules (finalize_modules: the values of their dicts become None,
//     those of sys and builtins last) and the import state, clears the
//     interpreter state that its modules keep (see interpreter_clear) and
//     calls the functions of Py_AtExit. It ends the subinterpreters that
//     are left (finalize_subinterpreters), and removes the main
//     interpreter from the runtime's list with its thread states, the
//     caller's among them, which it detaches (finalize_interp_delete), so
//     that Py_InitializeFromConfig can start the run again from the same
//     configuration; Go's collector frees them. Before the modules are
//     destroyed (in finalize_modules, once the attributes of sys that hold
//     a program's values are None), and again after the interpreter is
//     cleared, it finalizes
//     the objects that are still alive and have a finalizer (`__del__`,
//     flushing and closing files: finalizeLiveObjects in finalize.go), and
//     so does Py_EndInterpreter for a subinterpreter. There are no
//     reference counts: an object is not deallocated when its last
//     reference goes, and a collection runs Go's collector and the
//     callbacks of the weak references to what it freed (gcmodule.go).
//     So a module that only sys.modules held dies at the
//     collection that finalize_modules makes after emptying sys.modules,
//     where CPython's dies at once: either way, its dict is not cleared.
//     And what waits in a standard stream after the first flush_std_files
//     (the second finds sys.stdout None, as CPython's does) is written when
//     the finalization after the interpreter is cleared finalizes the
//     stream, where CPython's stream writes it out when it is deallocated.
//   - Exiting: a run of Py_RunMain (and so of Py_BytesMain) does not exit
//     the process: Py_Exit unwinds to Py_RunMain or pymain_main with a
//     panic (exitPanic) that they recover, and Py_ExitStatusException
//     returns the exit status to its caller, so that programs that embed
//     orochi, and the tests, run the command line in-process. Outside such
//     a run, Py_Exit exits the process as CPython does.
//   - The C library's streams, which CPython's messages of the start-up and
//     of fatal errors go to, are the run's: _PyRuntimeState's stdin, stdout
//     and stderr, which its interpreters, the subinterpreters with GILs of
//     their own among them, read and write through the locks of the run's
//     streams (stdoutLock, stderrLock, stdinLock), as the C library's stdio
//     functions take the lock of their FILE.

package vm

import (
	"bufio"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// _PyRuntimeState is the state of a run, from the pre-initialization to the
// finalization: CPython's _PyRuntimeState, of which a process has one
// (_PyRuntime). orochi: one per run (see the top of the file). It also
// holds what C's library gives a process: the standard streams and the
// environment.
type _PyRuntimeState struct {
	/* Is running Py_PreInitialize()? */
	preinitializing int

	/* Is Python preinitialized? Set to 1 by Py_PreInitialize() */
	preinitialized int

	/* Is Python core initialized? Set to 1 by _Py_InitializeCore() */
	coreInitialized int

	/* Is Python fully initialized? Set to 1 by Py_Initialize() */
	initialized int

	/* Set by Py_FinalizeEx(). Only reset to NULL if Py_Initialize()
	   is called again. */
	// orochi: atomic, as C's _finalizing is (_Py_atomic_load_ptr_relaxed).
	finalizing atomic.Pointer[ThreadState]

	// interpreters is the list of the run's interpreters (CPython's
	// struct pyinterpreters).
	interpreters pyinterpreters

	/* Platform-specific identifier and PyThreadState, respectively, for the
	   main thread in the main interpreter. */
	// orochi: the identifier is the one of the thread that makes the main
	// interpreter, which its first thread state is bound to
	// (pycore_create_interpreter): a goroutine has no identifier to ask
	// for when the runtime is initialized (pystate_threads.go).
	mainThread PyThread_ident_t
	mainTstate *ThreadState

	// ceval is the runtime's part of the state of the evaluation loop
	// (CPython's _PyRuntime.ceval, ceval_gil.go).
	ceval _ceval_runtime_state

	// faulthandler is the state of the faulthandler module (CPython's
	// _PyRuntime.faulthandler, faulthandlermodule.go), nil until the
	// module is used. orochi: the run's, which its interpreters share.
	faulthandler any

	// importsInittab is the run's table of built-in modules (CPython's
	// imports.inittab): PyImport_Inittab and the run's own built-in
	// modules (_PyImport_Init).
	importsInittab []_inittab
	// extensions are the extension modules that the command's caller added
	// (Py_BytesMainWithEmbeddedStdlib, AOTMain); importsInittab has them.
	extensions []BuiltinModule
	// packageSets are the Python files that come with the run's own modules, the
	// built-in ones and the extensions.
	packageSets []*PackageSet

	// preconfig is the pre-configuration in use (CPython's preconfig).
	preconfig PyPreConfig

	// origArgv is the command line as given (CPython's orig_argv, which
	// Py_GetArgcArgv returns).
	origArgv []string

	// atexitCallbacks are the functions of Py_AtExit (CPython's
	// atexit.callbacks).
	atexitCallbacks []func()

	// cancelGivenUp is the number of the calls under way that the
	// cancellation of a Run gave up (orochi's, cancel_call).
	cancelGivenUp atomic.Int32

	// finalizationRounds is how often make_pre_finalization_calls may
	// repeat, 0 for no limit, as in CPython.
	finalizationRounds int

	// unhandledKeyboardInterrupt is set when a KeyboardInterrupt ended the
	// program's code (CPython's signals.unhandled_keyboard_interrupt), in
	// any interpreter of the run: Py_RunMain then exits as SIGINT would.
	unhandledKeyboardInterrupt atomic.Int32

	// fatalErrorReentrant is set while fatal_error runs (its static
	// reentrant variable in CPython).
	fatalErrorReentrant int

	// orochi: the C library's stdin, stdout and stderr, and the
	// environment (nil: the process's), from the configuration that
	// started the run.
	stdin          io.Reader
	stdout, stderr io.Writer
	environ        []string

	// embeddedStdlib and embeddedStdlibCacheDir are the standard library
	// and bytecode cache of a single-binary command run (nil and empty in
	// other runs).
	embeddedStdlib         fs.FS
	embeddedStdlibCacheDir string

	// isCommand says that the run is that of a command line (pymain): the
	// executable of the process runs as the python command does, or is a
	// binary of orochi-compile. In other runs it is a Go program that embeds
	// orochi.
	isCommand bool

	// commandSandbox is the sandbox of a command line that has one, and
	// commandOrigArgv its arguments as the user gave them
	// (Py_BytesMainInSandbox); nil in other runs. pathsOnly says that the
	// run is that of Py_CommandPaths, which stops before code that is not
	// orochi's own.
	commandSandbox  *Sandbox
	commandOrigArgv []string
	pathsOnly       bool

	// aotProgram is the program of the run of a binary that orochi-compile
	// built (AOTMain), nil in other runs.
	aotProgram *aotProgram

	// aotRecorder records the types of the run of orochi-compile -record
	// (aot_record.go), or is nil.
	aotRecorder *AOTRecorder

	// lc_ctype is the C library's LC_CTYPE locale of the run (see
	// setlocale): its name, setlocale(LC_CTYPE, NULL), and its codeset,
	// nl_langinfo(CODESET).
	lc_ctype struct{ name, codeset string }

	// libc_locale is the C library's locale of the run once it has started
	// (libc_locale.go).
	libc_locale libc_locale_state

	// cstdin is C's stdin as the readers of the C library's stream read
	// it, with the buffer of what they read ahead (see cStdin in
	// pymain.go); nil until it is first read.
	cstdin atomic.Pointer[bufio.Reader]

	// stdoutLock, stderrLock and stdinLock are the locks of the C
	// library's streams of the run, which its stdio functions take
	// (flockfile): a stderr that is the same Go writer as stdout takes
	// stdoutLock (cStdioWriter). orochi: the interpreters of the run,
	// which with GILs of their own run at once, read and write the run's
	// Go reader and writers through them (cStdioReader, cStdioWriter); an
	// *os.File needs none, as the system orders the reads and writes of
	// its file descriptor.
	stdoutLock, stderrLock, stdinLock sync.Mutex

	// exitUnwinds counts the calls of Py_RunMain and pymain_main that
	// recover the panic of Py_Exit (see the top of the file).
	exitUnwinds int

	// crashReported is set once _Py_CrashHook has reported the crash of
	// the program.
	crashReported atomic.Bool

	// end is the end of the run by a memory fault (runtime_end.go).
	end runEnd

	// xi is the run's cross-interpreter state (CPython's _PyRuntime.xi,
	// crossinterp_session.go).
	xi _PyXI_global_state_t

	// interpqueues is the state of the _interpqueues module that its
	// interpreters share (C's process-global _globals,
	// interpqueuesmodule.go).
	interpqueues interpqueues_globals

	// interpchannels is the same of the _interpchannels module
	// (interpchannelsmodule.go).
	interpchannels interpchannels_globals

	// uuid is the generator of time-based UUIDs of the _uuid module
	// (uuidmodule.go).
	uuid uuid_time_state

	// syslog is the state of the syslog module (syslogmodule.go).
	syslog syslog_state
}

// _PyRuntimeState_Init sets runtime to the state of a run that has not
// started, whose C streams are stdin, stdout and stderr and whose
// environment is environ (nil: the process's).
func _PyRuntimeState_Init(runtime *_PyRuntimeState, stdin io.Reader, stdout, stderr io.Writer, environ []string) PyStatus {
	*runtime = _PyRuntimeState{
		stdin:   stdin,
		stdout:  stdout,
		stderr:  stderr,
		environ: environ,
	}
	// orochi: the values of C's static initializer _PyRuntimeState_INIT.
	runtime.interpreters.next_id = -1
	runtime.xi.data_lookup.registry.global = true
	runtime.ceval.pendingMainthread.max = MAXPENDINGCALLS_MAIN
	runtime.ceval.pendingMainthread.maxloop = MAXPENDINGCALLSLOOP_MAIN
	// orochi: a C program starts in the "C" locale.
	runtime.lc_ctype.name, runtime.lc_ctype.codeset, _ = setlocale_LC_CTYPE(nil, "C")
	return _PyStatus_OK()
}

// pyinterpreters is the list of the interpreters of a runtime (CPython's
// struct pyinterpreters of Include/internal/pycore_runtime_structs.h).
type pyinterpreters struct {
	// orochi: a sync.Mutex, held for a few instructions (HEAD_LOCK).
	mutex sync.Mutex
	/* The linked list of interpreters, newest first. */
	head *Interpreter
	/* The runtime's initial interpreter, which has a special role
	   in the operation of the runtime.  It is also often the only
	   interpreter. */
	main *Interpreter
	/* next_id is an auto-numbered sequence of small
	   integers.  It gets initialized in _PyInterpreterState_Enable(),
	   which is called in Py_Initialize(), and used in
	   PyInterpreterState_New().  A negative interpreter ID
	   indicates an error occurred.  The main interpreter will
	   always have an ID of 0.  Overflow results in a RuntimeError.
	   If that becomes a problem later then we can adjust, e.g. by
	   using a Python int. */
	next_id int64
	// making counts the threads that make an interpreter and are not in the
	// one that they come from meanwhile (orochi's; interplife.go).
	making int
	// onlyMaker is, once the subinterpreters are finalized with the main
	// one, the identifier of the only thread that may make another
	// (orochi's; interplife.go).
	onlyMaker PyThread_ident_t
}

// _PyRuntime_Initialize returns the runtime state of the run that config
// configures, making it, with config's standard streams and environment,
// when config has none. orochi: CPython initializes its one runtime
// state, _PyRuntime, the first time, and its callers then take
// &_PyRuntime.
func _PyRuntime_Initialize(config *PyConfig) (*_PyRuntimeState, PyStatus) {
	if config.runtime != nil {
		return config.runtime, _PyStatus_OK()
	}

	runtime := new(_PyRuntimeState)
	status := _PyRuntimeState_Init(runtime, config.Stdin, config.Stdout, config.Stderr, config.Environ)
	if _PyStatus_EXCEPTION(status) {
		return nil, status
	}
	if config.EndOnFault {
		runtime.end.ch = make(chan struct{})
		runsEnd.Store(true)
	}
	config.runtime = runtime
	return runtime, _PyStatus_OK()
}

// _PyRuntime_Finalize is called at the end of a run. orochi: the runtime
// state is garbage once the run is over: there is nothing to free.
func _PyRuntime_Finalize() {}

// _PyRuntimeState_GetFinalizing returns the thread state that finalizes
// the run, or nil.
func _PyRuntimeState_GetFinalizing(runtime *_PyRuntimeState) *ThreadState {
	return runtime.finalizing.Load()
}

// _PyRuntimeState_SetFinalizing records the thread state that finalizes
// the run. orochi: C's _finalizing_id, the identifier of its thread, has
// no reader.
func _PyRuntimeState_SetFinalizing(runtime *_PyRuntimeState, tstate *ThreadState) {
	runtime.finalizing.Store(tstate)
}

// Py_IsFinalizing reports whether the run of ts is being finalized.
// orochi: CPython asks its one runtime, _PyRuntime.
func Py_IsFinalizing(ts *ThreadState) bool {
	return _PyRuntimeState_GetFinalizing(ts.interp.runtime) != nil
}

// _Py_IsCoreInitialized reports whether the core of the run of ts is
// initialized.
func _Py_IsCoreInitialized(ts *ThreadState) bool {
	runtime := ts.interp.config.runtime
	return runtime != nil && runtime.coreInitialized != 0
}

// Py_IsInitialized reports whether the run of ts is initialized.
func Py_IsInitialized(ts *ThreadState) bool {
	runtime := ts.interp.config.runtime
	return runtime != nil && runtime.initialized != 0
}

/* Helper functions to better handle the legacy C locale
 *
 * The legacy C locale assumes ASCII as the default text encoding, which
 * causes problems not only for the CPython runtime, but also other
 * components like GNU readline.
 *
 * Accordingly, when the CLI detects it, it attempts to coerce it to a
 * more capable UTF-8 based alternative as follows:
 *
 *     if (_Py_LegacyLocaleDetected()) {
 *         _Py_CoerceLegacyLocale();
 *     }
 *
 * See the documentation of the PYTHONCOERCECLOCALE setting for more details.
 *
 * Locale coercion also impacts the default error handler for the standard
 * streams: while the usual default is "strict", the default for the legacy
 * C locale and for any of the coercion target locales is "surrogateescape".
 */

// orochi: the functions below take the runtime state of the run, whose C
// library's locale (setlocale) and environment (getenv, setenv) they read
// and set: CPython's are the process's.

// _Py_LegacyLocaleDetected reports whether the LC_CTYPE locale is the
// legacy C locale; unless warn is set, not when LC_ALL is set (the locale
// is then not coerced).
func _Py_LegacyLocaleDetected(runtime *_PyRuntimeState, warn int) int {
	if !MS_WINDOWS {
		if warn == 0 {
			locale_override, _ := getenv(runtime.environ, "LC_ALL")
			if locale_override != "" {
				/* Don't coerce C locale if the LC_ALL environment variable
				   is set */
				return 0
			}
		}

		/* On non-Windows systems, the C and POSIX locales are considered
		   legacy locales */
		ctype_loc := runtime.setlocale(LC_CTYPE, nil)
		if ctype_loc != nil && (*ctype_loc == "C" || *ctype_loc == "POSIX") {
			return 1
		}
		return 0
	}
	/* Windows uses code pages instead of locales, so no locale is legacy */
	return 0
}

// _C_LOCALE_WARNING is the warning of a run in the legacy C locale.
const _C_LOCALE_WARNING = "Python runtime initialized with LC_CTYPE=C (a locale with default ASCII " +
	"encoding), which may cause Unicode compatibility problems. Using C.UTF-8, " +
	"C.utf8, or UTF-8 (if available) as alternative Unicode-compatible " +
	"locales is recommended.\n"

// emit_stderr_warning_for_legacy_locale writes _C_LOCALE_WARNING to
// sys.stderr when PYTHONCOERCECLOCALE is "warn" and the locale is the
// legacy C locale. orochi: with the thread state, which
// PySys_FormatStderr takes.
func emit_stderr_warning_for_legacy_locale(tstate *ThreadState, runtime *_PyRuntimeState) {
	preconfig := &runtime.preconfig
	if preconfig.CoerceCLocaleWarn != 0 && _Py_LegacyLocaleDetected(runtime, 1) != 0 {
		PySys_FormatStderr(tstate, "%s", _C_LOCALE_WARNING)
	}
}

// _LocaleCoercionTarget is a locale that the legacy C locale may be
// coerced to.
type _LocaleCoercionTarget struct {
	locale_name string /* The locale to try as a coercion target */
}

var _TARGET_LOCALES = []_LocaleCoercionTarget{
	{"C.UTF-8"},
	{"C.utf8"},
	{"UTF-8"},
}

// _Py_IsLocaleCoercionTarget reports whether ctype_loc is one of the
// locales that the legacy C locale is coerced to.
func _Py_IsLocaleCoercionTarget(ctype_loc string) int {
	for i := range _TARGET_LOCALES {
		if ctype_loc == _TARGET_LOCALES[i].locale_name {
			return 1
		}
	}
	return 0
}

// PY_COERCE_C_LOCALE is defined (pyconfig.h, configure's
// --with-c-locale-coercion, on by default) where the C locale is coerced:
// everywhere but on Windows.
const PY_COERCE_C_LOCALE = !MS_WINDOWS

const C_LOCALE_COERCION_WARNING = "Python detected LC_CTYPE=C: LC_CTYPE coerced to %.20s (set another locale " +
	"or PYTHONCOERCECLOCALE=0 to disable this locale coercion behavior).\n"

// _coerce_default_locale_settings sets LC_CTYPE to the locale target in
// the environment and the locale from the environment, returning 1, or 0
// when the environment cannot be set.
func _coerce_default_locale_settings(runtime *_PyRuntimeState, warn int, target *_LocaleCoercionTarget) int {
	newloc := target.locale_name

	/* Reset locale back to currently configured defaults */
	_Py_SetLocaleFromEnv(runtime, LC_ALL)

	/* Set the relevant locale environment variable */
	if runtime.setenv("LC_CTYPE", newloc) != 0 {
		cfputs("Error setting LC_CTYPE, skipping C locale coercion\n", runtime.stderr)
		return 0
	}
	if warn != 0 {
		cfputs(fmt.Sprintf(C_LOCALE_COERCION_WARNING, newloc), runtime.stderr)
	}

	/* Reconfigure with the overridden environment variables */
	_Py_SetLocaleFromEnv(runtime, LC_ALL)
	return 1
}

// _Py_CoerceLegacyLocale coerces the LC_CTYPE locale to the first of
// _TARGET_LOCALES that the C library has, unless LC_ALL is set, and
// returns whether it did.
func _Py_CoerceLegacyLocale(runtime *_PyRuntimeState, warn int) int {
	coerced := 0
	if PY_COERCE_C_LOCALE {
		var oldloc *string
		var locale_override string

		oldloc = runtime.setlocale(LC_CTYPE, nil) // _PyMem_RawStrdup()
		if oldloc == nil {
			return coerced
		}

		locale_override, _ = getenv(runtime.environ, "LC_ALL")
		if locale_override == "" {
			/* LC_ALL is also not set (or is set to an empty string) */
			for i := range _TARGET_LOCALES {
				target := &_TARGET_LOCALES[i]
				new_locale := runtime.setlocale(LC_CTYPE,
					&target.locale_name)
				if new_locale != nil {
					// !_Py_FORCE_UTF8_LOCALE && HAVE_LANGINFO_H && CODESET
					/* Also ensure that nl_langinfo works in this locale */
					codeset := runtime.nl_langinfo_CODESET()
					if codeset == "" {
						/* CODESET is not set or empty, so skip coercion */
						new_locale = nil
						_Py_SetLocaleFromEnv(runtime, LC_CTYPE)
						continue
					}
					/* Successfully configured locale, so make it the default */
					coerced = _coerce_default_locale_settings(runtime, warn, target)
					goto done
				}
			}
		}
		/* No C locale warning here, as Py_Initialize will emit one later */

		runtime.setlocale(LC_CTYPE, oldloc)

	done:
	}
	return coerced
}

// _Py_SetLocaleFromEnv() is a wrapper around setlocale(category, "") to
// isolate the idiosyncrasies of different libc implementations. It reads the
// appropriate environment variable and uses its value to select the locale for
// 'category'.
// orochi: __ANDROID__ is not defined.
func _Py_SetLocaleFromEnv(runtime *_PyRuntimeState, category lc_category) *string {
	empty := ""
	return runtime.setlocale(category, &empty)
}

// lc_category is a category of the C library's locale (<locale.h>), whose
// values are the platform files' (libc_locale_darwin.go and the others).
type lc_category int

// setlocale is setlocale(category, locale) of the C library (locale nil:
// NULL, to query the locale) for the run of runtime: it returns the name
// of the locale, or nil when it cannot set it. orochi: CPython's locale
// is the process's. orochi emulates the locale of the C library for each
// run: this is the LC_CTYPE locale of its start-up (fileutils.go,
// setlocale_LC_CTYPE), which libc_locale.go's locale of the run starts
// with. LC_ALL sets the LC_CTYPE locale (where setlocale(LC_ALL, "") would
// fail because another category's locale is not there, it sets it anyway),
// and only LC_CTYPE is queried.
func (runtime *_PyRuntimeState) setlocale(category lc_category, locale *string) *string {
	if locale == nil {
		name := runtime.lc_ctype.name
		return &name
	}
	name, codeset, ok := setlocale_LC_CTYPE(runtime.environ, *locale)
	if !ok {
		return nil
	}
	runtime.lc_ctype.name = name
	runtime.lc_ctype.codeset = codeset
	return &name
}

// nl_langinfo_CODESET is nl_langinfo(CODESET) of the C library for the run
// of runtime: the codeset of its LC_CTYPE locale (see setlocale).
func (runtime *_PyRuntimeState) nl_langinfo_CODESET() string {
	return runtime.lc_ctype.codeset
}

// setenv is setenv(name, value, 1) of the C library on the environment of
// the run of runtime, returning 0, or -1 when it fails. orochi: the
// process's environment is Go's (os.Setenv), for a run that reads it; the
// environment of another run is first copied (it is its caller's), then
// its first definition of name is replaced, as posixmodule.go's
// posix_setenv does.
func (runtime *_PyRuntimeState) setenv(name, value string) int {
	if runtime.environ == nil {
		if os.Setenv(name, value) != nil {
			return -1
		}
		return 0
	}
	entry := name + "=" + value
	environ := slices.Clone(runtime.environ)
	for i, kv := range environ {
		if len(kv) > len(name) && kv[len(name)] == '=' && kv[:len(name)] == name {
			environ[i] = entry
			runtime.environ = environ
			return 0
		}
	}
	runtime.environ = append(environ, entry)
	return 0
}

// _PyInterpreterState_GetConfig returns the configuration of interp.
func _PyInterpreterState_GetConfig(interp *Interpreter) *PyConfig {
	return &interp.config.PyConfig
}

// _Py_GetConfig returns the configuration of the interpreter of ts.
// orochi: CPython reads the current thread state's.
func _Py_GetConfig(ts *ThreadState) *PyConfig {
	return _PyInterpreterState_GetConfig(ts.interp)
}

// _Py_IsMainInterpreter reports whether interp is the main interpreter of
// its run (Include/internal/pycore_pystate.h).
func _Py_IsMainInterpreter(interp *Interpreter) bool {
	return interp == _PyInterpreterState_Main(interp.runtime)
}

// interpreter_update_config writes the configuration of the interpreter
// of ts to its runtime and to the sys module.
func interpreter_update_config(tstate *ThreadState, only_update_path_config int) int {
	config := &tstate.interp.config.PyConfig

	if only_update_path_config == 0 {
		status := _PyConfig_Write(config, config.runtime)
		if _PyStatus_EXCEPTION(status) {
			_PyErr_SetFromPyStatus(tstate, status)
			return -1
		}
	}

	if _Py_IsMainInterpreter(tstate.interp) {
		status := _PyPathConfig_UpdateGlobal(config)
		if _PyStatus_EXCEPTION(status) {
			_PyErr_SetFromPyStatus(tstate, status)
			return -1
		}
	}

	tstate.interp.intMaxStrDigits = config.IntMaxStrDigits

	// Update the sys module for the new configuration
	if _PySys_UpdateConfig(tstate) < 0 {
		return -1
	}
	return 0
}

/* Global initializations.  Can be undone by Py_Finalize().  Don't
   call this twice without an intervening Py_Finalize() call.

   Every call to Py_InitializeFromConfig, Py_Initialize or Py_InitializeEx
   must have a corresponding call to Py_Finalize.

   Locking: you must hold the interpreter lock while calling these APIs.
   (If the lock has not yet been initialized, that's equivalent to
   having the lock, but you cannot use multiple threads.)

*/

// pyinit_core_reconfigure applies config to the interpreter of a run whose
// core is initialized. orochi: the current thread state is the run's
// main thread state.
func pyinit_core_reconfigure(runtime *_PyRuntimeState, tstate_p **ThreadState, config *PyConfig) PyStatus {
	var status PyStatus
	tstate := runtime.mainTstate
	if tstate == nil {
		return _PyStatus_ERR("failed to read thread state")
	}
	*tstate_p = tstate

	interp := tstate.interp
	if interp == nil {
		return _PyStatus_ERR("can't make main interpreter")
	}

	status = _PyConfig_Write(config, runtime)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = _PyConfig_Copy(&interp.config.PyConfig, config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}
	config = _PyInterpreterState_GetConfig(interp)

	if config.InstallImportlib != 0 {
		status = _PyPathConfig_UpdateGlobal(config)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}
	return _PyStatus_OK()
}

// pycore_init_runtime writes config to runtime before the interpreter is
// made.
func pycore_init_runtime(runtime *_PyRuntimeState, config *PyConfig) PyStatus {
	if runtime.initialized != 0 {
		return _PyStatus_ERR("main interpreter already initialized")
	}

	status := _PyConfig_Write(config, runtime)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	/* Py_Finalize leaves _Py_Finalizing set in order to help daemon
	 * threads behave a little more gracefully at interpreter shutdown.
	 * We clobber it here so the new interpreter can start with a clean
	 * slate.
	 *
	 * However, this may still lead to misbehaviour if there are daemon
	 * threads still hanging around from a previous Py_Initialize/Finalize
	 * pair :(
	 */
	_PyRuntimeState_SetFinalizing(runtime, nil)

	// orochi: _Py_InitVersion (Py_GetVersion makes the version each
	// time) and _Py_DumpTraceback_Init have nothing to do.

	status = _Py_HashRandomization_Init(config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = _PyImport_Init(runtime, config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = _PyInterpreterState_Enable(runtime)
	if _PyStatus_EXCEPTION(status) {
		return status
	}
	return _PyStatus_OK()
}

// init_interp_settings sets the feature flags of interp from config.
func init_interp_settings(interp *Interpreter, config *PyInterpreterConfig) PyStatus {
	if config.UseMainObmalloc != 0 {
		interp.featureFlags |= Py_RTFLAGS_USE_MAIN_OBMALLOC
	} else if config.CheckMultiInterpExtensions == 0 {
		/* The reason: PyModuleDef.m_base.m_copy leaks objects between
		   interpreters. */
		return _PyStatus_ERR("per-interpreter obmalloc does not support " +
			"single-phase init extension modules")
	}

	if config.AllowFork != 0 {
		interp.featureFlags |= Py_RTFLAGS_FORK
	}
	if config.AllowExec != 0 {
		interp.featureFlags |= Py_RTFLAGS_EXEC
	}
	// Note that fork+exec is always allowed.

	if config.AllowThreads != 0 {
		interp.featureFlags |= Py_RTFLAGS_THREADS
	}
	if config.AllowDaemonThreads != 0 {
		interp.featureFlags |= Py_RTFLAGS_DAEMON_THREADS
	}

	if config.CheckMultiInterpExtensions != 0 {
		interp.featureFlags |= Py_RTFLAGS_MULTI_INTERP_EXTENSIONS
	}

	switch config.Gil {
	case PyInterpreterConfig_DEFAULT_GIL:
	case PyInterpreterConfig_SHARED_GIL:
	case PyInterpreterConfig_OWN_GIL:
	default:
		return _PyStatus_ERR("invalid interpreter config 'gil' value")
	}

	return _PyStatus_OK()
}

// init_interp_create_gil gives the interpreter of tstate its GIL, its own
// for PyInterpreterConfig_OWN_GIL and the main interpreter's otherwise,
// and attaches tstate, which takes it.
func init_interp_create_gil(tstate *ThreadState, gil int) {
	/* finalize_interp_delete() comment explains why _PyEval_FiniGIL() is
	   only called here. */
	// XXX This is broken with a per-interpreter GIL.
	_PyEval_FiniGIL(tstate.interp)

	/* Auto-thread-state API */
	// orochi: there is no GIL state API (_PyGILState_SetTstate).

	own_gil := 0
	if gil == PyInterpreterConfig_OWN_GIL {
		own_gil = 1
	}

	/* Create the GIL and take it */
	_PyEval_InitGIL(tstate, own_gil)
}

// pycore_create_interpreter makes the main interpreter of the run with
// the configuration src_config, and stores its thread state, which holds
// the interpreter's GIL, in *tstate_p.
func pycore_create_interpreter(runtime *_PyRuntimeState, src_config *PyConfig, tstate_p **ThreadState) PyStatus {
	var status PyStatus
	var interp *Interpreter
	status = _PyInterpreterState_New(nil, runtime, nil, &interp)
	if _PyStatus_EXCEPTION(status) {
		return status
	}
	_PyInterpreterState_SetWhence(interp, _PyInterpreterState_WHENCE_RUNTIME)
	interp._ready = 1

	status = _PyConfig_Copy(&interp.config.PyConfig, src_config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}
	// orochi: the fields of interpConfig that the runtime reads besides
	// PyConfig's.
	interp.config.bytesWarning = interp.config.BytesWarning
	interp.config.safePath = interp.config.SafePath != 0
	// orochi: the sandbox holds from the interpreter's first Python code.
	interp.sandbox = src_config.Sandbox
	if sb := src_config.Sandbox; sb != nil && src_config.SandboxShared {
		// orochi: as in new_interpreter. The streams are not granted again:
		// code can have closed one, whose number can be a connection of the
		// Go code by now.
		sb.Retain()
		interp.sandboxRetained = true
	} else if sb != nil {
		// orochi: the standard streams that are descriptors are the
		// code's to use (sandbox_fds.go).
		sb.GrantStdio(readerOrNil(src_config.Stdin), writerOrNil(src_config.Stdout), writerOrNil(src_config.Stderr))
	}

	/* Auto-thread-state API */
	// orochi: there is no GIL state API (_PyGILState_Init).

	config := _PyInterpreterConfig_LEGACY_INIT()
	// The main interpreter always has its own GIL and supports single-phase
	// init extensions.
	config.Gil = PyInterpreterConfig_OWN_GIL
	config.CheckMultiInterpExtensions = 0
	status = init_interp_settings(interp, &config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	// orochi: _PyObject_InitState and _PyMem_init_obmalloc: see the top of
	// the file; _PyTraceMalloc_Init: see tracemalloc.go.

	tstate := _PyThreadState_New(interp, _PyThreadState_WHENCE_INIT)
	if tstate == nil {
		return _PyStatus_ERR("can't make first thread")
	}
	runtime.mainTstate = tstate
	_PyThreadState_Bind(tstate)
	// orochi: the goroutine is the host's (runtime_end.go), before a Run too.
	tstate.thread.host = runtime.end.ch != nil
	// orochi: the main thread is the one that makes the main interpreter
	// (see _PyRuntimeState.mainThread), named as the process's main thread.
	runtime.mainThread = PyThread_get_thread_ident(tstate)
	tstate.threadName.set(threadNameMain())

	init_interp_create_gil(tstate, config.Gil)

	*tstate_p = tstate
	return _PyStatus_OK()
}

// pycore_init_types makes the types and the exception state of the
// interpreter of tstate. orochi: it takes the thread state, which raising
// needs. The static types are the process's (initStaticTypes in
// typeobject.go readies them once, with the types that
// _PyTypes_InitTypes, _PyLong_InitTypes, _PyUnicode_InitTypes,
// _PyFloat_InitTypes, _PyExc_InitTypes, _PyErr_InitTypes, _PyContext_Init
// and _PyInterpolation_InitTypes ready); there are no preallocated
// MemoryErrors (_PyExc_InitGlobalObjects) or datetime C API types
// (_PyDateTime_InitTypes); _PyXI_InitTypes records the cross-interpreter
// exception types in the interpreter's state.
func pycore_init_types(tstate *ThreadState) PyStatus {
	interp := tstate.interp

	// The end of _PyTypes_InitTypes:
	// Must be after static types are initialized
	if _Py_initialize_generic(tstate, interp) < 0 {
		return _PyStatus_ERR("Can't initialize generic types")
	}

	if _PyExc_InitState(tstate) < 0 {
		return _PyStatus_ERR("can't make the exception state")
	}

	status := _PyXI_InitTypes(interp)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	// orochi: the common constants that are static objects, which
	// CPython's pycore_init_builtins sets with the builtins all and any
	// (_PyBuiltin_Init sets those): an interpreter that no run made has no
	// builtins module, and runs code that loads them.
	interp.commonConsts[CONSTANT_ASSERTIONERROR] = typeValue(PyExc_AssertionError)
	interp.commonConsts[CONSTANT_NOTIMPLEMENTEDERROR] = typeValue(PyExc_NotImplementedError)
	interp.commonConsts[CONSTANT_BUILTIN_TUPLE] = typeValue(&PyTuple_Type)
	interp.commonConsts[CONSTANT_BUILTIN_LIST] = typeValue(&PyList_Type)
	interp.commonConsts[CONSTANT_BUILTIN_SET] = typeValue(&PySet_Type)
	for i, v := range commonConstantValues() {
		interp.commonConsts[CONSTANT_NONE+i] = v
	}

	return _PyStatus_OK()
}

// pycore_init_builtins makes the builtins module of the interpreter of
// tstate.
func pycore_init_builtins(tstate *ThreadState) PyStatus {
	interp := tstate.interp
	var modules, builtins_dict Value

	bimod := _PyBuiltin_Init(tstate)
	if bimod.IsNULL() {
		goto error
	}

	modules = _PyImport_GetModules(interp)
	if _PyImport_FixupBuiltin(tstate, bimod, "builtins", modules) < 0 {
		goto error
	}

	builtins_dict = PyModule_GetDict(tstate, bimod)
	if builtins_dict.IsNULL() {
		goto error
	}
	interp.builtins = asDict(builtins_dict)

	// orochi: the interpreter has no callable cache (isinstance, len,
	// list.append and object.__getattribute__); _PyBuiltin_Init sets the
	// common constants (all and any join those that pycore_init_types sets)
	// and adds the exceptions to the module (_PyBuiltins_AddExceptions).

	if copy := PyDict_Copy(tstate, builtins_dict); copy.IsNULL() {
		goto error
	} else {
		interp.builtinsCopy = asDict(copy)
	}

	if _PyImport_InitDefaultImportFunc(tstate, interp) < 0 {
		goto error
	}

	return _PyStatus_OK()

error:
	return _PyStatus_ERR("can't initialize builtins module")
}

// _PyImport_InitDefaultImportFunc sets the interpreter's __import__, which
// importlib and the IMPORT_NAME instruction compare with the builtins'
// (Python/import.c). orochi: it takes the thread state, which reading the
// dict needs.
func _PyImport_InitDefaultImportFunc(ts *ThreadState, interp *Interpreter) int {
	// Get the __import__ function
	var import_func Value
	if PyDict_GetItemStringRef(ts, interp.builtins.value(), "__import__", &import_func) <= 0 {
		return -1
	}
	interp.importFunc = import_func // IMPORT_FUNC(interp)

	// Get the __lazy_import__ function
	if PyDict_GetItemStringRef(ts, interp.builtins.value(), "__lazy_import__", &import_func) <= 0 {
		return -1
	}
	importsOf(interp).lazyImportFunc = import_func // LAZY_IMPORT_FUNC(interp)
	return 0
}

// pycore_interp_init makes the sys and builtins modules of the interpreter
// of tstate.
func pycore_interp_init(tstate *ThreadState) PyStatus {
	interp := tstate.interp
	var status PyStatus
	var sysmod Value
	var config *PyConfig // orochi: declared before the gotos

	// orochi: _Py_InitializeRecursionLimits, pycore_init_global_objects,
	// _PyCode_Init and _PyDtoa_Init: see the top of the file.

	// The GC must be initialized before the first GC collection.
	status = _PyGC_Init(interp)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = pycore_init_types(tstate)
	if _PyStatus_EXCEPTION(status) {
		goto done
	}

	if _PyWarnings_InitState(tstate) < 0 {
		return _PyStatus_ERR("can't initialize warnings")
	}

	status = _PyAtExit_Init(interp)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = _PySys_Create(tstate, &sysmod)
	if _PyStatus_EXCEPTION(status) {
		goto done
	}

	status = pycore_init_builtins(tstate)
	if _PyStatus_EXCEPTION(status) {
		goto done
	}

	status = _PyXI_Init(tstate)
	if _PyStatus_EXCEPTION(status) {
		goto done
	}

	config = _PyInterpreterState_GetConfig(interp)

	status = _PyImport_InitCore(tstate, sysmod, config.InstallImportlib)
	if _PyStatus_EXCEPTION(status) {
		goto done
	}

done:
	/* sys.modules['sys'] contains a strong reference to the module */
	return status
}

// pyinit_config makes the run's main interpreter, with its sys and
// builtins modules, from config.
func pyinit_config(runtime *_PyRuntimeState, tstate_p **ThreadState, config *PyConfig) PyStatus {
	status := pycore_init_runtime(runtime, config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	var tstate *ThreadState
	status = pycore_create_interpreter(runtime, config, &tstate)
	if _PyStatus_EXCEPTION(status) {
		return status
	}
	*tstate_p = tstate

	status = pycore_interp_init(tstate)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	/* Only when we get here is the runtime core fully initialized */
	runtime.coreInitialized = 1
	return _PyStatus_OK()
}

// _Py_PreInitializeFromPyArgv pre-initializes runtime from src_config and
// the command line args (NULL: none).
// orochi: the runtime is an argument (see the top of the file).
func _Py_PreInitializeFromPyArgv(runtime *_PyRuntimeState, src_config *PyPreConfig, args *_PyArgv) PyStatus {
	var status PyStatus

	if src_config == nil {
		return _PyStatus_ERR("preinitialization config is NULL")
	}

	if runtime.preinitialized != 0 {
		/* If it's already configured: ignored the new configuration */
		return _PyStatus_OK()
	}

	/* Note: preinitializing remains 1 on error, it is only set to 0
	   at exit on success. */
	runtime.preinitializing = 1

	var config PyPreConfig

	status = _PyPreConfig_InitFromPreConfig(&config, src_config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = _PyPreConfig_Read(runtime, &config, args)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = _PyPreConfig_Write(runtime, &config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	runtime.preinitializing = 0
	runtime.preinitialized = 1
	return _PyStatus_OK()
}

// Py_PreInitializeFromBytesArgs pre-initializes runtime from src_config and
// the command line argv, bytes.
func Py_PreInitializeFromBytesArgs(runtime *_PyRuntimeState, src_config *PyPreConfig, argv []string) PyStatus {
	args := _PyArgv{UseBytesArgv: 1, BytesArgv: argv}
	return _Py_PreInitializeFromPyArgv(runtime, src_config, &args)
}

// Py_PreInitializeFromArgs pre-initializes runtime from src_config and the
// command line argv, wide strings.
func Py_PreInitializeFromArgs(runtime *_PyRuntimeState, src_config *PyPreConfig, argv []string) PyStatus {
	args := _PyArgv{UseBytesArgv: 0, WcharArgv: argv}
	return _Py_PreInitializeFromPyArgv(runtime, src_config, &args)
}

// Py_PreInitialize pre-initializes runtime from src_config.
func Py_PreInitialize(runtime *_PyRuntimeState, src_config *PyPreConfig) PyStatus {
	return _Py_PreInitializeFromPyArgv(runtime, src_config, nil)
}

// _Py_PreInitializeFromConfig pre-initializes the run of config (making
// its runtime state) from config and the command line args (NULL:
// config's argv when config parses it).
func _Py_PreInitializeFromConfig(config *PyConfig, args *_PyArgv) PyStatus {
	runtime, status := _PyRuntime_Initialize(config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if runtime.preinitialized != 0 {
		/* Already initialized: do nothing */
		return _PyStatus_OK()
	}

	var preconfig PyPreConfig

	_PyPreConfig_InitFromConfig(&preconfig, config)

	if config.ParseArgv == 0 {
		return Py_PreInitialize(runtime, &preconfig)
	} else if args == nil {
		config_args := _PyArgv{
			UseBytesArgv: 0,
			WcharArgv:    config.Argv}
		return _Py_PreInitializeFromPyArgv(runtime, &preconfig, &config_args)
	} else {
		return _Py_PreInitializeFromPyArgv(runtime, &preconfig, args)
	}
}

// Begin interpreter initialization
//
// On return, the first thread and interpreter state have been created,
// but the compiler, signal handling, multithreading and
// multiple interpreter support, and codec infrastructure are not yet
// available.
//
// The import system will support builtin and frozen modules only.
// The only supported io is writing to sys.stderr
//
// If any operation invoked by this function fails, a fatal error is
// issued and the function does not return.
//
// Any code invoked from this function should *not* assume it has access
// to the Python C API (unless the API is explicitly listed as being
// safe to call without calling Py_Initialize first)
func pyinit_core(runtime *_PyRuntimeState, src_config *PyConfig, tstate_p **ThreadState) PyStatus {
	var status PyStatus

	status = _Py_PreInitializeFromConfig(src_config, nil)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	var config PyConfig
	PyConfig_InitPythonConfig(&config)

	status = _PyConfig_Copy(&config, src_config)
	if _PyStatus_EXCEPTION(status) {
		goto done
	}
	// orochi: the environment is the run's, which the pre-initialization
	// may have changed (_coerce_default_locale_settings): CPython's is the
	// process's, which no configuration copies.
	config.Environ = slices.Clone(runtime.environ)

	// Read the configuration, but don't compute the path configuration
	// (it is computed in the main init).
	status = _PyConfig_Read(&config, 0)
	if _PyStatus_EXCEPTION(status) {
		goto done
	}

	if runtime.coreInitialized == 0 {
		status = pyinit_config(runtime, tstate_p, &config)
	} else {
		status = pyinit_core_reconfigure(runtime, tstate_p, &config)
	}
	if _PyStatus_EXCEPTION(status) {
		goto done
	}

done:
	PyConfig_Clear(&config)
	return status
}

// Py_Initialize() has already been called: update the main interpreter
// configuration. Example of bpo-34008: Py_Main() called after
// Py_Initialize().
func pyinit_main_reconfigure(tstate *ThreadState) PyStatus {
	if interpreter_update_config(tstate, 0) < 0 {
		return _PyStatus_ERR("fail to reconfigure Python")
	}
	return _PyStatus_OK()
}

// init_interp_main completes the initialization of the interpreter of
// tstate: the path configuration, the rest of sys, the standard streams
// and the __main__ module.
func init_interp_main(tstate *ThreadState) PyStatus {
	var status PyStatus
	is_main_interp := _Py_IsMainInterpreter(tstate.interp)
	interp := tstate.interp
	config := _PyInterpreterState_GetConfig(interp)

	if config.InstallImportlib == 0 {
		/* Special mode for freeze_importlib: run with no import system
		 *
		 * This means anything which needs support from extension modules
		 * or pure Python code in the standard library won't work.
		 */
		if is_main_interp {
			interp.config.runtime.initialized = 1
		}
		return _PyStatus_OK()
	}

	// Initialize the import-related configuration.
	status = _PyConfig_InitImportConfig(tstate, &interp.config.PyConfig)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if interpreter_update_config(tstate, 1) < 0 {
		return _PyStatus_ERR("failed to update the Python config")
	}

	// orochi: not where the _io module is not built (see the top of the
	// file).
	if ioModuleBuilt {
		status = _PyImport_InitExternal(tstate)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	// The embedded standard library's path hook must be in place before
	// the encodings import, the first import of the standard library. Its
	// importers need _io, so it is limited to the same platforms as the
	// external importers.
	if ioModuleBuilt && installEmbeddedStdlib(tstate) < 0 {
		PyErr_Print(tstate)
		return _PyStatus_ERR("embedded standard library setup failed")
	}
	// orochi: the importer of the files of the program of a binary that
	// orochi-compile built (AOTMain), of the same kind.
	if ioModuleBuilt && installEmbeddedProgram(tstate) < 0 {
		PyErr_Print(tstate)
		return _PyStatus_ERR("embedded program setup failed")
	}
	// orochi: the finders of the Python packages that are part of the
	// executable.
	if installEmbeddedPackages(tstate) < 0 {
		PyErr_Print(tstate)
		return _PyStatus_ERR("embedded packages setup failed")
	}

	// orochi: _PyFaulthandler_Init is after init_sys_streams: the
	// preliminary stderr has no file descriptor.

	status = _PyUnicode_InitEncodings(tstate)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if is_main_interp {
		if _PySignal_Init(tstate, config.InstallSignalHandlers) < 0 {
			return _PyStatus_ERR("can't initialize signals")
		}
	}
	if tstate.interp.ceval.gil.idle == nil {
		// orochi: a run without signals (idlegc.go).
		idle_start(tstate, nil)
	}

	// orochi: the call of _PyTraceMalloc_Start is after init_sys_streams,
	// as it can print a line; the perf trampoline: see the top of the file.

	status = init_sys_streams(tstate)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if is_main_interp && config.Tracemalloc != 0 {
		if tracemalloc_start_at_init(tstate, config.Tracemalloc) < 0 {
			return _PyStatus_ERR("can't start tracemalloc")
		}
	}

	// orochi: not where the _io module is not built (see the top of the
	// file).
	if ioModuleBuilt {
		status = init_set_builtins_open(tstate)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	if is_main_interp {
		/* initialize the faulthandler module */
		status = _PyFaulthandler_Init(tstate, config.Faulthandler)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	// orochi: init_android_streams and init_apple_streams
	// (config->use_system_logger), and Py_DEBUG's run_presite: see the
	// top of the file.

	status = add_main_module(tstate, interp)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if is_main_interp {
		/* Initialize warnings. */
		var warnoptions Value
		if _PySys_GetOptionalAttrString(tstate, "warnoptions", &warnoptions) < 0 {
			return _PyStatus_ERR("can't initialize warnings")
		}
		if !warnoptions.IsNULL() && PyList_Check(warnoptions) &&
			PyList_Size(tstate, warnoptions) > 0 {
			warnings_module := PyImport_ImportModule(tstate, "warnings")
			if warnings_module.IsNULL() {
				putsNoraise(interp.config.runtime.stderr, "'import warnings' failed; traceback:\n")
				PyErr_Print(tstate) // _PyErr_Print(tstate)
			}
		}

		interp.config.runtime.initialized = 1
	}

	if config.SiteImport != 0 {
		status = init_import_site(tstate)
		if _PyStatus_EXCEPTION(status) {
			return status
		}
	}

	// Initialize lazy imports based on configuration. Do this after site
	// module is imported to avoid circular imports during startup.
	if config.LazyImports == 0 {
		return _PyStatus_ERR("PyConfig.lazy_imports=0 is not supported")
	}
	if config.LazyImports == 1 {
		if PyImport_SetLazyImportsMode(tstate, PyImport_LAZY_ALL) < 0 {
			return _PyStatus_ERR("failed to set lazy imports mode")
		}
	}
	// If config->lazy_imports == -1, use the default mode, no change needed.

	if is_main_interp {
		if !MS_WINDOWS {
			emit_stderr_warning_for_legacy_locale(tstate, interp.config.runtime)
		}
	}

	// orochi: the tier 2 optimizer (_Py_TIER2): see the top of the file.

	if !is_main_interp {
		// The main interpreter is handled in Py_Main(), for now.
		if config.SysPath0 != nil {
			path0 := PyUnicode_FromString(*config.SysPath0)
			sysdict := interp.sysdict
			if sysdict == nil {
				return _PyStatus_ERR("can't initialize sys.path[0]")
			}
			sys_path := PyDict_GetItemWithError(tstate, sysdict.value(), _Py_ID.path.value())
			if sys_path.IsNULL() {
				return _PyStatus_ERR("can't initialize sys.path[0]")
			}
			res := PyList_Insert(tstate, sys_path, 0, path0)
			if res != 0 {
				return _PyStatus_ERR("can't initialize sys.path[0]")
			}
		}
	}

	// orochi: the watcher of the builtins' dict (builtins_dict_watcher):
	// see the top of the file.

	interp.started = true // orochi: code_shared.go

	return _PyStatus_OK()
}

// Update interpreter state based on supplied configuration settings
//
// After calling this function, most of the restrictions on the interpreter
// are lifted. The only remaining incomplete settings are those related
// to the main module (sys.argv[0], __main__ metadata)
//
// Calling this when the interpreter is not initializing, is already
// initialized or without a valid current thread state is a fatal error.
// Other errors should be reported as normal Python exceptions with a
// non-zero return code.
func pyinit_main(tstate *ThreadState) PyStatus {
	interp := tstate.interp
	if interp.config.runtime.coreInitialized == 0 {
		return _PyStatus_ERR("runtime core not initialized")
	}

	if interp.config.runtime.initialized != 0 {
		return pyinit_main_reconfigure(tstate)
	}

	status := init_interp_main(tstate)
	if _PyStatus_EXCEPTION(status) {
		return status
	}
	return _PyStatus_OK()
}

// Py_InitializeFromConfig makes and initializes an interpreter as config
// says, and returns its thread state.
// orochi: CPython initializes the process's main interpreter, whose
// thread state becomes the current one; here the new interpreter's thread
// state is returned, also with an error once the interpreter is made (nil
// before). Py_InitializeEx and Py_Initialize, which start the process's
// runtime with the compatible configuration, are left out.
func Py_InitializeFromConfig(config *PyConfig) (*ThreadState, PyStatus) {
	if config == nil {
		return nil, _PyStatus_ERR("initialization config is NULL")
	}

	runtime, status := _PyRuntime_Initialize(config)
	if _PyStatus_EXCEPTION(status) {
		return nil, status
	}

	var tstate *ThreadState
	status = pyinit_core(runtime, config, &tstate)
	if _PyStatus_EXCEPTION(status) {
		return tstate, status
	}
	config = _PyInterpreterState_GetConfig(tstate.interp)

	if config.InitMain != 0 {
		status = pyinit_main(tstate)
		if _PyStatus_EXCEPTION(status) {
			return tstate, status
		}
	}

	return tstate, _PyStatus_OK()
}

// Py_InitializeMain completes the start of the interpreter of tstate, which
// Py_InitializeFromConfig began with a configuration whose InitMain is 0:
// what runs code that is not orochi's own (the encodings, the site module)
// is here. orochi: the _Py_InitializeMain of earlier versions of CPython.
func Py_InitializeMain(tstate *ThreadState) PyStatus {
	tstate.interp.config.InitMain = 1
	return pyinit_main(tstate)
}

// finalize_modules_delete_special sets builtins._ and the attributes of
// sys where user values hide (sys.path, sys.argv, sys.last_exc, ...) to
// None, and sys.stdin, sys.stdout and sys.stderr back to the streams of the
// start-up (sys.__stdin__, ...).
func finalize_modules_delete_special(tstate *ThreadState, verbose int) {
	// List of names to clear in sys
	sys_deletes := []string{
		"path", "argv", "ps1", "ps2", "last_exc",
		"last_type", "last_value", "last_traceback",
		"__interactivehook__",
		// path_hooks and path_importer_cache are cleared
		// by _PyImport_FiniExternal().
		// XXX Clear meta_path in _PyImport_FiniCore().
		"meta_path",
	}

	sys_files := []string{
		"stdin", "__stdin__",
		"stdout", "__stdout__",
		"stderr", "__stderr__",
	}

	interp := tstate.interp
	if verbose != 0 {
		PySys_WriteStderr(tstate, "# clear builtins._\n")
	}
	if PyDict_SetItemString(tstate, valueOf(interp.builtins), "_", Py_None) < 0 {
		PyErr_FormatUnraisable(tstate, "Exception ignored while setting builtin variable _")
	}

	for _, p := range sys_deletes {
		if _PySys_ClearAttrString(tstate, interp, p, verbose) < 0 {
			PyErr_FormatUnraisable(tstate, "Exception ignored while clearing sys.%s", p)
		}
	}
	for p := 0; p < len(sys_files); p += 2 {
		name := sys_files[p]
		orig_name := sys_files[p+1]
		if verbose != 0 {
			PySys_WriteStderr(tstate, "# restore sys.%s\n", name)
		}
		var value Value
		if PyDict_GetItemStringRef(tstate, valueOf(interp.sysdict), orig_name, &value) < 0 {
			PyErr_FormatUnraisable(tstate, "Exception ignored while restoring sys.%s", name)
		}
		if value.IsNULL() {
			value = Py_None
		}
		if PyDict_SetItemString(tstate, valueOf(interp.sysdict), name, value) < 0 {
			PyErr_FormatUnraisable(tstate, "Exception ignored while restoring sys.%s", name)
		}
	}
}

// finalize_remove_modules sets each value of modules (sys.modules) that is
// a module to None, and returns the list of the (name, weak reference)
// tuples of those modules, or NULL.
func finalize_remove_modules(tstate *ThreadState, modules Value, verbose int) Value {
	weaklist := valueOf(PyList_New(0))
	if weaklist.IsNULL() {
		PyErr_FormatUnraisable(tstate, "Exception ignored while removing modules")
	}

	STORE_MODULE_WEAKREF := func(name, mod Value) {
		if !weaklist.IsNULL() {
			wr := PyWeakref_NewRef(tstate, mod, NULL)
			if !wr.IsNULL() {
				tup := PyTuple_Pack(name, wr)
				if tup.IsNULL() || PyList_Append(tstate, weaklist, tup) < 0 {
					PyErr_FormatUnraisable(tstate, "Exception ignored while removing modules")
				}
			} else {
				PyErr_FormatUnraisable(tstate, "Exception ignored while removing modules")
			}
		}
	}

	CLEAR_MODULE := func(name, mod Value) {
		if PyModule_Check(mod) {
			if verbose != 0 && PyUnicode_Check(name) {
				PySys_FormatStderr(tstate, "# cleanup[2] removing %U\n", name)
			}
			STORE_MODULE_WEAKREF(name, mod)
			if PyObject_SetItem(tstate, modules, name, Py_None) < 0 {
				PyErr_FormatUnraisable(tstate, "Exception ignored while removing modules")
			}
		}
	}

	if PyDict_CheckExact(modules) {
		pos := 0
		var key, value Value
		for PyDict_Next(modules, &pos, &key, &value) {
			CLEAR_MODULE(key, value)
		}
	} else {
		iterator := PyObject_GetIter(tstate, modules)
		if iterator.IsNULL() {
			PyErr_FormatUnraisable(tstate, "Exception ignored while removing modules")
		} else {
			for {
				key := PyIter_Next(tstate, iterator)
				if key.IsNULL() {
					break
				}
				value := PyObject_GetItem(tstate, modules, key)
				if value.IsNULL() {
					PyErr_FormatUnraisable(tstate, "Exception ignored while removing modules")
					continue
				}
				CLEAR_MODULE(key, value)
			}
			if PyErr_Occurred(tstate) != nil {
				PyErr_FormatUnraisable(tstate, "Exception ignored while removing modules")
			}
		}
	}

	return weaklist
}

// finalize_clear_modules_dict empties modules (sys.modules).
func finalize_clear_modules_dict(tstate *ThreadState, modules Value) {
	if PyDict_CheckExact(modules) {
		PyDict_Clear(modules)
	} else {
		if PyObject_CallMethodNoArgs(tstate, modules, _Py_ID.clear.value()).IsNULL() {
			PyErr_FormatUnraisable(tstate, "Exception ignored while clearing sys.modules")
		}
	}
}

// finalize_restore_builtins makes the dict of builtins what it was at the
// end of the start-up again (the interpreter's builtins_copy).
func finalize_restore_builtins(tstate *ThreadState) {
	interp := tstate.interp
	dict := PyDict_Copy(tstate, valueOf(interp.builtins))
	if dict.IsNULL() {
		PyErr_FormatUnraisable(tstate, "Exception ignored while restoring builtins")
	}
	PyDict_Clear(valueOf(interp.builtins))
	if PyDict_Update(tstate, valueOf(interp.builtins), valueOf(interp.builtinsCopy)) != 0 {
		PyErr_FormatUnraisable(tstate, "Exception ignored while restoring builtins")
	}
	// orochi: Py_XDECREF(dict), which in C drops the replaced values
	// only once the originals are back, is Go's collector's.
	_ = dict
}

// finalize_modules_clear_weaklist clears the dicts of the modules of
// weaklist (see finalize_remove_modules) that are still alive, the last
// imported first, but for sys and builtins.
func finalize_modules_clear_weaklist(tstate *ThreadState, interp *Interpreter,
	weaklist Value, verbose int) {
	// First clear modules imported later
	for i := PyList_GET_SIZE(asList(weaklist)) - 1; i >= 0; i-- {
		tup := asTuple(PyList_GET_ITEM(asList(weaklist), i))
		name := PyTuple_GET_ITEM(tup, 0)
		mod := _PyWeakref_GET_REF(PyTuple_GET_ITEM(tup, 1))
		if mod.IsNULL() {
			continue
		}
		// assert(PyModule_Check(mod))
		dict := _PyModule_GetDict(mod) // borrowed reference
		if dict == interp.builtins || dict == interp.sysdict {
			continue
		}
		if verbose != 0 && PyUnicode_Check(name) {
			PySys_FormatStderr(tstate, "# cleanup[3] wiping %U\n", name)
		}
		_PyModule_Clear(tstate, mod)
	}
}

// finalize_clear_sys_builtins_dict clears the dicts of sys and builtins.
func finalize_clear_sys_builtins_dict(tstate *ThreadState, interp *Interpreter, verbose int) {
	// Clear sys dict
	if verbose != 0 {
		PySys_FormatStderr(tstate, "# cleanup[3] wiping sys\n")
	}
	_PyModule_ClearDict(tstate, valueOf(interp.sysdict))

	// Clear builtins dict
	if verbose != 0 {
		PySys_FormatStderr(tstate, "# cleanup[3] wiping builtins\n")
	}
	_PyModule_ClearDict(tstate, valueOf(interp.builtins))
}

/* Clear modules, as good as we can */
// XXX Move most of this to import.c.

// finalize_modules empties sys.modules and clears the dicts of the
// modules, sys and builtins last, at the finalization of the interpreter
// of tstate.
func finalize_modules(tstate *ThreadState) {
	interp := tstate.interp

	// Invalidate all executors and turn off JIT:
	// orochi: there is no JIT and no executor (see the top of the file).

	// Stop watching __builtin__ modifications
	// orochi: the dict of builtins is not watched (see the top of the
	// file): PyDict_Unwatch is left out.
	modules := _PyImport_GetModules(interp)
	if modules.IsNULL() {
		// Already done
		finalizeLiveObjects(tstate, interp.fin.stdioSeq) // orochi: see below.
		return
	}
	verbose := _PyInterpreterState_GetConfig(interp).Verbose

	// Delete some special builtins._ and sys attributes first.  These are
	// common places where user values hide and people complain when their
	// destructors fail.  Since the modules containing them are
	// deleted *last* of all, they would come too late in the normal
	// destruction order.  Sigh.
	//
	// XXX Perhaps these precautions are obsolete. Who knows?
	finalize_modules_delete_special(tstate, verbose)

	// orochi: finalize the objects that are still alive, those that the
	// modules hold among them, which CPython drops from here on, as it
	// removes the modules and collects them (and Go never frees the cycles
	// that contain an object with a Go finalizer). So their finalizers
	// (`__del__`, flushing and closing files) find sys.path, sys.argv,
	// sys.meta_path and the others above None and sys.stdout the stream of
	// the start-up, as in CPython: they cannot import a module that is not
	// loaded. But they find the loaded modules, their globals and
	// sys.modules intact, where CPython's find sys.modules empty in most
	// cases: its GzipFile.__del__ then fails to import warnings, and what
	// the file still holds is lost. The standard streams wait until the
	// modules are gone.
	finalizeLiveObjects(tstate, interp.fin.stdioSeq)

	// Remove all modules from sys.modules, hoping that garbage collection
	// can reclaim most of them: set all sys.modules values to None.
	//
	// We prepare a list which will receive (name, weakref) tuples of
	// modules when they are removed from sys.modules.  The name is used
	// for diagnosis messages (in verbose mode), while the weakref helps
	// detect those modules which have been held alive.
	weaklist := finalize_remove_modules(tstate, modules, verbose)

	// Clear the modules dict
	finalize_clear_modules_dict(tstate, modules)

	// Restore the original builtins dict, to ensure that any
	// user data gets cleared.
	finalize_restore_builtins(tstate)

	// Collect garbage
	_PyGC_CollectNoFail(tstate)

	// Dump GC stats before it's too late, since it uses the warnings
	// machinery.
	_PyGC_DumpShutdownStats(tstate, interp)

	if !weaklist.IsNULL() {
		// Now, if there are any modules left alive, clear their globals to
		// minimize potential leaks.  All C extension modules actually end
		// up here, since they are kept alive in the interpreter state.
		//
		// The special treatment of "builtins" here is because even
		// when it's not referenced as a module, its dictionary is
		// referenced by almost every module's __builtins__.  Since
		// deleting a module clears its dictionary (even if there are
		// references left to it), we need to delete the "builtins"
		// module last.  Likewise, we don't delete sys until the very
		// end because it is implicitly referenced (e.g. by print).
		//
		// Since dict is ordered in CPython 3.6+, modules are saved in
		// importing order.  First clear modules imported later.
		finalize_modules_clear_weaklist(tstate, interp, weaklist, verbose)
	}

	// orochi: CPython's deallocation of sys.stdout and sys.stderr, which
	// clearing the dict of sys below causes, flushes them. Go frees them
	// when it next collects, and flushes them only if a Go finalizer has
	// them, so flush them while they are in sys.
	flush_std_files(tstate)

	// Clear sys and builtins modules dict
	finalize_clear_sys_builtins_dict(tstate, interp, verbose)

	// Clear module dict copies stored in the interpreter state:
	// clear PyInterpreterState.modules_by_index and
	// clear PyModuleDef.m_base.m_copy (of extensions not using the multi-phase
	// initialization API)
	_PyImport_ClearModulesByIndex(tstate, interp)

	// Clear and delete the modules directory.  Actual modules will
	// still be there only if imported during the execution of some
	// destructor.
	_PyImport_ClearModules(interp)

	// Collect garbage once more
	_PyGC_CollectNoFail(tstate)
}

/* Flush stdout and stderr */

// file_is_closed reports whether the file object fobj is closed.
func file_is_closed(ts *ThreadState, fobj Value) bool {
	var r int
	tmp := PyObject_GetAttrString(ts, fobj, "closed")
	if tmp.IsNULL() {
		PyErr_Clear(ts)
		return false
	}
	r = PyObject_IsTrue(ts, tmp)
	if r < 0 {
		PyErr_Clear(ts)
	}
	return r > 0
}

// flush_std_files flushes sys.stdout and sys.stderr, and returns -1 when
// one of them fails.
func flush_std_files(ts *ThreadState) int {
	var file Value
	status := 0

	if _PySys_GetOptionalAttr(ts, _Py_ID.stdout.value(), &file) < 0 {
		status = -1
	} else if !file.IsNULL() && !Is(file, Py_None) && !file_is_closed(ts, file) {
		if _PyFile_Flush(ts, file) < 0 {
			status = -1
		}
	}
	if status < 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored while flushing sys.stdout")
	}

	file = NULL
	if _PySys_GetOptionalAttr(ts, _Py_ID.stderr.value(), &file) < 0 {
		PyErr_Clear(ts)
		status = -1
	} else if !file.IsNULL() && !Is(file, Py_None) && !file_is_closed(ts, file) {
		if _PyFile_Flush(ts, file) < 0 {
			PyErr_Clear(ts)
			status = -1
		}
	}

	return status
}

/* Undo the effect of Py_Initialize().

   Beware: if multiple interpreter and/or thread states exist, these
   are not wiped out; only the current thread and interpreter state
   are deleted.  But since everything else is deleted, those other
   interpreter and thread states should no longer be used.

   (XXX We should do better, e.g. wipe out all interpreters and
   threads.)

   Locking: as above.

*/

// resolve_final_tstate returns the thread state that finalizes runtime,
// its main thread state, which it attaches in place of tstate, the thread
// state that the caller runs, when tstate is another one of the main
// thread. orochi: there is no current thread state: the caller passes the
// one it runs. A thread state of the main interpreter on another thread
// (which runs the main thread state's code, as CPython's does) is left
// attached.
func resolve_final_tstate(runtime *_PyRuntimeState, tstate *ThreadState) *ThreadState {
	main_tstate := runtime.mainTstate
	main_interp := _PyInterpreterState_Main(runtime)

	if _Py_IsMainThread(tstate) {
		if tstate != main_tstate {
			/* This implies that Py_Finalize() was called while
			   a non-main interpreter was active or while the main
			   tstate was temporarily swapped out with another.
			   Neither case should be allowed, but, until we get around
			   to fixing that (and Py_Exit()), we're letting it go. */
			_PyThreadState_Swap(runtime, tstate, main_tstate)
		}
	} else {
		/* This is another unfortunate case where Py_Finalize() was
		   called when it shouldn't have been.  We can't simply switch
		   over to the main thread.  At the least, however, we can make
		   sure the main interpreter is active. */
		if !_Py_IsMainInterpreter(tstate.interp) {
			/* We don't go to the trouble of updating runtime->main_tstate
			   since it will be dead soon anyway. */
			main_tstate = _PyThreadState_New(main_interp, _PyThreadState_WHENCE_FINI)
			if main_tstate != nil {
				_PyThreadState_BindTo(main_tstate, tstate)
				_PyThreadState_Swap(runtime, tstate, main_tstate)
			} else {
				/* Fall back to the current tstate.  It's better than nothing. */
				// XXX No it's not
				main_tstate = tstate
			}
		}
	}

	/* We might want to warn if main_tstate->current_frame != NULL. */

	return main_tstate
}

// interp_has_threads reports whether a thread of the threading module that
// is not a daemon still runs in interp. The caller holds the head lock.
func interp_has_threads(interp *Interpreter) bool {
	/* This needs to check for non-daemon threads only, otherwise we get stuck
	 * in an infinite loop. */
	if interp.threads.head.next == nil {
		// No other threads active, easy way out.
		return false
	}

	for tstate := interp.threads.head; tstate != nil; tstate = tstate.next {
		if tstate.whence == _PyThreadState_WHENCE_THREADING {
			return true
		}
	}

	return false
}

// interp_has_pending_calls reports whether interp has pending calls.
func interp_has_pending_calls(interp *Interpreter) bool {
	return interp.ceval.pending.npending.Load() != 0
}

// interp_has_atexit_callbacks reports whether the atexit module of interp
// has functions to call.
func interp_has_atexit_callbacks(interp *Interpreter) bool {
	return PyList_GET_SIZE(asList(interp.atexit.callbacks)) != 0
}

// runtime_has_subinterpreters reports whether runtime has an interpreter
// besides the main one. The caller holds the head lock.
func runtime_has_subinterpreters(runtime *_PyRuntimeState) bool {
	return runtime.interpreters.head.next != nil ||
		runtime.interpreters.making != 0 // orochi: interplife.go
}

// make_pre_finalization_calls waits for the threads of the threading module,
// makes the pending calls, calls the exit functions and, with
// subinterpreters, ends the subinterpreters, until none of them is left.
// orochi: the finalization guards are left out (only C code takes them). C
// stops the world and holds the mutex of the pending calls from the last
// check until the interpreter is marked as finalizing; here the GIL, which
// the caller does not release in between, does the first, and a pending call
// that is added after the check is dropped, as after C's unlock.
func make_pre_finalization_calls(tstate *ThreadState, subinterpreters bool) {
	interp := tstate.interp
	/* Each of these functions can start one another, e.g. a pending call
	 * could start a thread or vice versa. To ensure that we properly clean
	 * call everything, we run these in a loop until none of them run anything. */
	pause := 20 * time.Microsecond
	for round := 1; ; round++ {
		// Wrap up existing "threading"-module-created, non-daemon threads.
		wait_for_thread_shutdown(tstate)

		// Make any remaining pending calls.
		_Py_FinishPendingCalls(tstate)

		/* The interpreter is still entirely intact at this point, and the
		 * exit funcs may be relying on that.  In particular, if some thread
		 * or exit func is still waiting to do an import, the import machinery
		 * expects Py_IsInitialized() to return true.  So don't say the
		 * runtime is uninitialized until after the exit funcs have run.
		 * Note that Threading.py uses an exit func to do a join on all the
		 * threads created thru it, so this also protects pending imports in
		 * the threads created via Threading.
		 */

		_PyAtExit_Call(tstate, tstate.interp)

		if subinterpreters {
			/* Clean up any lingering subinterpreters.
			 * Two preconditions need to be met here:
			 * 1. This has to happen before _PyRuntimeState_SetFinalizing is
			 *    called, or else threads might get prematurely blocked.
			 * 2. The world must not be stopped, as finalizers can run.
			 */
			finalize_subinterpreters(tstate)
		}

		has_threads, should_continue := false, false
		with_head_lock(interp.runtime, func() {
			has_subinterpreters := subinterpreters && runtime_has_subinterpreters(interp.runtime)
			has_threads = interp_has_threads(interp)
			should_continue = has_threads ||
				interp_has_atexit_callbacks(interp) ||
				interp_has_pending_calls(interp) ||
				has_subinterpreters
		})

		if !should_continue {
			break
		}

		// orochi: C's loop has no other end: an exit function whose thread
		// registers it again keeps the process running. The end of a Go
		// program's interpreter must not depend on the code that ran in it:
		// it stops here once the context of the finalization is done, when
		// the interrupt ends what the functions above run (cancel.go), or
		// after the rounds that the program allows.
		if c := tstate.cancel; c != nil && c.stage.Load() != cancelNone {
			c.leftOut = true
			break
		}
		if limit := interp.runtime.finalizationRounds; limit > 0 && round >= limit {
			break
		}

		// orochi: when threading is no longer in sys.modules, nothing above
		// waits for the thread that still runs, and C's loop spins with the
		// GIL that the thread needs to end. Release it for a moment.
		if has_threads {
			_PyThreadState_Detach(tstate)
			time.Sleep(pause)
			_PyThreadState_Attach(tstate)
			pause = min(2*pause, time.Millisecond)
		}
	}
}

// _Py_Finalize ends the run of runtime: it waits for the threading
// module's threads, calls the exit functions, ends the subinterpreters,
// flushes the standard streams, clears the modules and the interpreter.
// It returns -1 when flushing failed. caller is the thread state that the
// caller runs.
// orochi: see the top of the file for the steps left out. There is no
// current thread state: the caller passes the one it runs.
func _Py_Finalize(runtime *_PyRuntimeState, caller *ThreadState) int {
	status := 0

	/* Bail out early if already finalized (or never initialized). */
	if runtime.initialized == 0 {
		return status
	}

	/* Get final thread state pointer. */
	tstate := resolve_final_tstate(runtime, caller)

	// Block some operations.
	tstate.interp.finalizing = 1

	// orochi: what has died before the exit is finalized before the exit functions run,
	// also the callbacks that waited (weakrefwait.go).
	runPendingFinalizers(tstate)
	runPendingWeakrefCallbacks(tstate)
	make_pre_finalization_calls(tstate, true /*subinterpreters*/)
	hostasync_fini(tstate.interp) // orochi: hostasync.go
	idle_stop(tstate)             // orochi: idlegc.go

	// orochi: a finalization whose context is done does not wait for an
	// interpreter that another thread makes or ends, and the main interpreter
	// cannot go before that one. So the run ends as after a memory fault
	// (runtime_end.go), and the host's Close gives back what it has.
	if runtime.end.ch != nil && interp_left(runtime) {
		flush_std_files(tstate)
		run_end(runtime)
		_PyThreadState_HangThread(tstate)
	}

	// orochi: the copies of show_ref_count, dump_refs, dump_refs_file and
	// malloc_stats: see the top of the file.

	/* Ensure that remaining threads are detached */
	// orochi: _PyEval_StopTheWorldAll, and _PyEval_StartTheWorldAll
	// below, do nothing with the GIL: they stop the world of the
	// free-threaded build.

	/* Remaining daemon threads will be trapped in PyThread_hang_thread
	   when they attempt to take the GIL (ex: PyEval_RestoreThread()). */
	_PyInterpreterState_SetFinalizing(tstate.interp, tstate)
	_PyRuntimeState_SetFinalizing(runtime, tstate)
	runtime.initialized = 0
	runtime.coreInitialized = 0

	// XXX Call something like _PyImport_Disable() here?

	/* Remove the state of all threads of the interpreter, except for the
	   current thread. In practice, only daemon threads should still be alive,
	   except if wait_for_thread_shutdown() has been cancelled by CTRL+C.
	   We start the world once we are the only thread state left,
	   before we call destructors. */
	list := _PyThreadState_RemoveExcept(tstate)
	for p := list; p != nil; p = p.next {
		_PyThreadState_SetShuttingDown(p)
	}
	// orochi: what the frames of these threads hold is not finalized.
	tstate.interp.fin.daemons = list
	callsOver := cancel_end_calls(list) // orochi: cancel.go
	// orochi: tstate takes back the locks that the other threads hold or
	// wait for (_PyRecursiveMutex_TakeBack).
	_PyRecursiveMutex_TakeBack(tstate, &tstate.interp.importLock)
	_PyRecursiveMutex_TakeBack(tstate, &warnings_get_state(tstate.interp).lock)

	/* Clear frames of other threads to call objects destructors. Destructors
	   will be called in the current Python thread. Since
	   _PyRuntimeState_SetFinalizing() has been called, no other Python thread
	   can take the GIL at this point: if they try, they will hang in
	   _PyThreadState_HangThread. */
	_PyThreadState_DeleteList(list, 0 /*is_after_fork*/)
	finalizeBehindDaemons(tstate) // orochi: finalize.go

	/* At this point no Python code should be running at all.
	   The only thread state left should be the main thread of the main
	   interpreter (AKA tstate), in which this code is running right now.
	   There may be other OS threads running but none of them will have
	   thread states associated with them, nor will be able to create
	   new thread states.

	   Thus tstate is the only possible thread state from here on out.
	   It may still be used during finalization to run Python code as
	   needed or provide runtime state (e.g. sys.modules) but that will
	   happen sparingly.  Furthermore, the order of finalization aims
	   to not need a thread (or interpreter) state as soon as possible.
	*/
	// XXX Make sure we are preventing the creating of any new thread states
	// (or interpreters).

	/* Flush sys.stdout and sys.stderr */
	if flush_std_files(tstate) < 0 {
		status = -1
	}

	/* Disable signal handling */
	_PySignal_Fini(tstate)

	/* Collect garbage.  This may call finalizers; it's nice to call these
	 * before all modules are destroyed.
	 * XXX If a __del__ or weakref callback is triggered here, and tries to
	 * XXX import a module, bad things can happen, because Python no
	 * XXX longer believes it's initialized.
	 * XXX     Fatal Python error: Interpreter not initialized (version mismatch?)
	 * XXX is easy to provoke that way.  I've also seen, e.g.,
	 * XXX     Exception exceptions.ImportError: 'No module named sha'
	 * XXX         in <function callback at 0x008F5718> ignored
	 * XXX but I'm unclear on exactly how that one happens.  In any case,
	 * XXX I haven't seen a real-life report of either of these.
	 */
	finalizeCollect(tstate) // orochi: PyGC_Collect

	/* Destroy all modules */
	finalizeLiveImports(tstate) // orochi: see there.
	_PyImport_FiniExternal(tstate, tstate.interp)
	finalize_modules(tstate)

	/* Print debug stats if any */
	// orochi: _PyEval_Fini: see the top of the file.

	/* Flush sys.stdout and sys.stderr (again, in case more was printed) */
	if flush_std_files(tstate) < 0 {
		status = -1
	}

	/* Collect final garbage.  This disposes of cycles created by
	 * class definitions, for example.
	 * XXX This is disabled because it caused too many problems.  If
	 * XXX a __del__ or weakref callback triggers here, Python code has
	 * XXX a hard time running, because even the sys module has been
	 * XXX cleared out (sys.stdout is gone, sys.excepthook is gone, etc).
	 * XXX One symptom is a sequence of information-free messages
	 * XXX coming from threads (if a __del__ or callback is invoked,
	 * XXX other threads can execute too, and any exception they encounter
	 * XXX triggers a comedy of errors as subsystem after subsystem
	 * XXX fails to find what it *expects* to find in sys to help report
	 * XXX the exception and consequent unexpected failures).  I've also
	 * XXX seen segfaults then, after adding print statements to the
	 * XXX Python code getting called.
	 */
	// #if 0: _PyGC_CollectIfEnabled()

	/* Disable tracemalloc after all Python objects have been destroyed,
	   so it is possible to use tracemalloc in objects destructor. */
	// orochi: _PyTraceMalloc_Fini: see tracemalloc.go.

	/* Finalize any remaining import state */
	// XXX Move these up to where finalize_modules() is currently.
	_PyImport_FiniCore(tstate, tstate.interp)
	_PyImport_Fini(runtime)

	/* unload faulthandler module */
	_PyFaulthandler_Fini(tstate.interp)

	/* dump hash stats */
	// orochi: _PyHash_Fini: see the top of the file.

	finalize_interp_clear(tstate)

	// orochi: finalize what is left alive (see finalizeLiveObjects): the
	// standard streams, if something kept them alive until now, and what
	// the finalizers and the destruction of the modules made. Their
	// finalizers find the interpreter cleared, as CPython's find it while
	// the interpreter is cleared, before it is deleted.
	finalizeLiveObjects(tstate, 0)
	dbm_fini(tstate)

	// orochi: Go's collector frees the interpreter and its thread state,
	// which this detaches and removes, once nothing refers to them.
	interp := tstate.interp
	finalize_interp_delete(tstate, interp)
	callsOver()
	cancel_end_waits(interp, list) // orochi: cancel.go
	interp.left.take(interp)       // orochi: runtime_end.go
	run_finalized(tstate)

	call_ll_exitfuncs(runtime)

	_PyRuntime_Finalize()
	return status
}

// finalize_interp_clear clears the interpreter of tstate as it is
// finalized. orochi: the generic types, the interpreter state (see
// _PyInterpreterState_Clear) and the audit hooks are cleared; the
// exception group type, the hash secret, the argument parsers, the file
// system encoding, the static types and the dtoa state are left to Go's
// collector, which frees them with the interpreter; there is no perf
// trampoline and no memory allocator (delayed frees, mimalloc heaps).
func finalize_interp_clear(tstate *ThreadState) {
	is_main_interp := _Py_IsMainInterpreter(tstate.interp)

	_PyXI_Fini(tstate.interp)
	// orochi: _PyExc_ClearExceptionGroupType: see above.
	_Py_clear_generic_types(tstate.interp)

	/* Clear interpreter state and all thread states */
	_PyInterpreterState_Clear(tstate)

	/* Clear all loghooks */
	/* Both _PySys_Audit function and users still need PyObject, such as tuple.
	   Call _PySys_ClearAuditHooks when PyObject available. */
	if is_main_interp {
		_PySys_ClearAuditHooks(tstate)
	}

	// orochi: _Py_HashRandomization_Fini, _PyArg_Fini,
	// _Py_ClearFileSystemEncoding, _PyPerfTrampoline_Fini,
	// finalize_interp_types, _PyDtoa_Fini, _PyMem_FiniDelayed and
	// _PyThreadState_ClearMimallocHeaps: see above.
}

// finalize_interp_delete removes interp, cleared, from its runtime with
// its thread states. tcur is the thread state of the caller, which is
// detached when it belongs to interp. orochi: there is no current thread
// state (see PyInterpreterState_Delete).
func finalize_interp_delete(tcur *ThreadState, interp *Interpreter) {
	/* Cleanup auto-thread-state */
	// orochi: there is no GIL state API (_PyGILState_Fini).

	/* We can't call _PyEval_FiniGIL() here because destroying the GIL lock can
	   fail when it is being awaited by another running daemon thread (see
	   bpo-9901). Instead pycore_create_interpreter() destroys the previously
	   created GIL, which ensures that Py_Initialize / Py_FinalizeEx can be
	   called multiple times. */

	PyInterpreterState_Delete(tcur, interp)
}

// _PyInterpreterState_Clear clears the state of the interpreter of tstate
// and its thread states (Python/pystate.c).
func _PyInterpreterState_Clear(tstate *ThreadState) {
	_PyImport_ClearCore(tstate.interp)
	interpreter_clear(tstate.interp, tstate)
}

// interpreter_clear clears the state of interp, of which tstate is the
// current thread state (Python/pystate.c).
// orochi: it clears the thread states, the audit hooks of
// sys.addaudithook, the codec registry, the state of the _ast module, the
// atexit callbacks and the warnings state, and collects garbage a last
// time, and drops the interpreter's dict. What it leaves is Go's
// collector's to free with the interpreter, or is not in orochi: the
// monitoring tools, the configuration (PyConfig_Clear), the copies of the
// sys and builtins dicts, the fork hooks, the tier 2 executors, the
// collector's lists (_PyGC_Fini: gc.garbage and gc.callbacks), the dicts
// of sys and builtins, whose values finalize_modules has set to None
// (PyDict_Clear and Py_CLEAR would drop their keys and the dicts), and the
// watchers of dicts, types, functions, code objects and contexts.
func interpreter_clear(interp *Interpreter, tstate *ThreadState) {
	/* XXX Conditions we need to enforce:

	 * the GIL must be held by the current thread
	 * tstate must be the "current" thread state (current_fast_get())
	 * tstate->interp must be interp
	 * for the main interpreter, tstate must be the main thread
	 */
	// XXX Ideally, we would not rely on any thread state in this function
	// (and we would drop the "tstate" argument).

	if _PySys_Audit(tstate, "cpython.PyInterpreterState_Clear") < 0 {
		PyErr_Clear(tstate) // _PyErr_Clear(tstate)
	}

	// Clear the current/main thread state last.
	var p *ThreadState
	with_head_lock(interp, func() { p = interp.threads.head })
	for p != nil {
		// See https://github.com/python/cpython/issues/102126
		// Must be called without HEAD_LOCK held as it can deadlock
		// if any finalizer tries to acquire that lock.
		PyThreadState_Clear(p)
		with_head_lock(interp, func() { p = p.next })
	}
	if tstate.interp == interp {
		/* We fix tstate->_status below when we for sure aren't using it
		   (e.g. no longer need the GIL). */
		// XXX Eliminate the need to do this.
		tstate.status.cleared = false
	}

	/* It is possible that any of the objects below have a finalizer
	   that runs Python code or otherwise relies on a thread state
	   or even the interpreter state.  For now we trust that isn't
	   a problem.
	*/
	// XXX Make sure we properly deal with problematic finalizers.

	sysStateOf(interp).auditHooks = NULL // Py_CLEAR(interp->audit_hooks)
	// orochi: and the hook of the embedder (PySys_SetInterpreterAuditHook).
	interp.embedderAuditHook = nil

	// gh-140257: Threads have already been cleared, but daemon threads may
	// still access eval_breaker atomically via take_gil() right before they
	// hang. Use an atomic store to prevent data races during finalization.
	// orochi: there is no instrumentation_version (see ceval_gil.go). The
	// bounds of the finalization stay (cancel.go): the last finalizers, those
	// of the standard streams among them, are still to run.
	tstate.evalBreakerBits.And(_PY_CANCEL_BIT | _PY_STEPS_BIT)

	// orochi: the monitoring tools and PyConfig_Clear: see above.

	_PyCodec_Fini(interp)

	// orochi: the copies of sysdict and builtins, the fork hooks and
	// _Py_ClearExecutorDeletionList: see above.
	interp.dict = nil // Py_CLEAR(interp->dict)

	_PyAST_Fini(interp)
	_PyAtExit_Fini(tstate, interp)

	// All Python types must be destroyed before the last GC collection. Python
	// types create a reference cycle to themselves in their in their
	// PyTypeObject.tp_mro member (the tuple contains the type).

	/* Last garbage collection on this interpreter */
	_PyGC_CollectNoFail(tstate)
	// orochi: _PyGC_Fini: see above.

	// Finalize warnings after last gc so that any finalizers can
	// access warnings state
	_PyWarnings_Fini(interp)
	/* We don't clear sysdict and builtins until the end of this function.
	   Because clearing other attributes can execute arbitrary Python code
	   which requires sysdict and builtins. */
	// orochi: they are not cleared: see above.

	if tstate.interp == interp {
		/* We are now safe to fix tstate->_status.cleared. */
		// XXX Do this (much) earlier?
		tstate.status.cleared = true
	}

	// orochi: the watchers: see above.
}

// PyThreadState_LimitFinalization makes the finalization of the run of ts
// repeat the wait for the threads, the exit functions and the pending calls,
// which can start one another, at most rounds times (orochi's: for a Go
// program that closes an interpreter; 0 is no limit).
func PyThreadState_LimitFinalization(ts *ThreadState, rounds int) {
	ts.interp.runtime.finalizationRounds = rounds
}

// Py_FinalizeEx ends the run of the interpreter of ts (see _Py_Finalize).
// orochi: CPython ends its one runtime.
func Py_FinalizeEx(ts *ThreadState) int {
	runtime := ts.interp.config.runtime
	if runtime == nil {
		return 0
	}
	return _Py_Finalize(runtime, ts)
}

// Py_Finalize is Py_FinalizeEx without its result.
func Py_Finalize(ts *ThreadState) {
	_ = Py_FinalizeEx(ts)
}

/* Create and initialize a new interpreter and thread, and return the
   new thread.  This requires that Py_Initialize() has been called
   first.

   Unsuccessful initialization yields a NULL pointer.  Note that *no*
   exception information is available even in this case -- the
   exception information is held in the thread, and there is no
   thread.

   Locking: as above.

*/

// new_interpreter makes a new interpreter of the run of caller, as config
// says, and stores its thread state, attached, in *tstate_p (nil on
// error). caller is a thread state of the calling thread: the one that it
// runs (attached), which is then detached, and stays so when
// new_interpreter succeeds (the caller swaps back to it,
// _PyThreadState_Swap), or one that it detached (CPython's current thread
// state is then NULL, as for _interpreters.create, which swaps it out
// first). orochi: there is no current thread state, and no runtime of the
// process: the runtime is the run's of caller. The new thread state is
// bound to the thread of caller (pystate_threads.go), and takes the
// context and the cancellation of its Run over after the start-up
// (cancel.go).
func new_interpreter(caller *ThreadState, tstate_p **ThreadState,
	config *PyInterpreterConfig, whence int) PyStatus {
	var status PyStatus
	var tstate *ThreadState
	var interp *Interpreter
	var src_interp *Interpreter
	var src_config *PyConfig
	detached := false // orochi: see the error below

	// orochi: _PyRuntime_Initialize: the runtime is the run's.
	runtime := caller.interp.runtime

	if runtime.initialized == 0 {
		return _PyStatus_ERR("Py_Initialize must be called first")
	}

	/* Issue #10915, #15751: The GIL API doesn't work with multiple
	   interpreters: disable PyGILState_Check(). */
	// orochi: there is no GIL state API (pystate_threads.go).

	// XXX Might new_interpreter() have been called without the GIL held?
	var save_tstate *ThreadState
	if _PyThreadState_IsAttached(caller) {
		save_tstate = caller
	}
	status = _PyInterpreterState_New(save_tstate, runtime, caller, &interp)
	if interp == nil {
		goto error
	}
	_PyInterpreterState_SetWhence(interp, whence)
	interp._ready = 1

	/* From this point until the init_interp_create_gil() call,
	   we must not do anything that requires that the GIL be held
	   (or otherwise exist).  That applies whether or not the new
	   interpreter has its own GIL (e.g. the main interpreter). */
	if save_tstate != nil {
		_PyThreadState_Detach(save_tstate)
		detached = true
	}

	/* Copy the current interpreter config into the new interpreter */
	if save_tstate != nil {
		src_interp = save_tstate.interp
		src_config = _PyInterpreterState_GetConfig(save_tstate.interp)
	} else {
		/* No current thread state, copy from the main interpreter */
		main_interp := _PyInterpreterState_Main(runtime)
		src_interp = main_interp
		src_config = _PyInterpreterState_GetConfig(main_interp)
	}

	/* This does not require that the GIL be held. */
	// orochi: it holds the configMu of src_interp (pystate.go). orochi's
	// configuration changes after the start-up: PyConfig.Environ, the
	// run's own environment, which os.putenv and os.unsetenv change
	// (posix_setenv), and IntMaxStrDigits, which CPython's changes too;
	// their writers hold the GIL of src_interp and configMu. The threads
	// of src_interp run while the copy is made (save_tstate is detached; a
	// caller that runs no thread state holds no GIL), and a slice that
	// another thread writes would be copied torn. Taking the GIL of
	// src_interp for the copy would block where CPython does not, as when
	// the thread that holds the main interpreter's GIL waits for a caller
	// that runs no thread state.
	with_lock(&src_interp.configMu, func() {
		status = _PyConfig_Copy(&interp.config.PyConfig, src_config)
	})
	if _PyStatus_EXCEPTION(status) {
		goto error
	}
	// orochi: the fields of interpConfig that the runtime reads besides
	// PyConfig's (pycore_create_interpreter).
	interp.config.bytesWarning = interp.config.BytesWarning
	interp.config.safePath = interp.config.SafePath != 0
	// orochi: the sandbox of src_interp holds from the first Python code
	// of the new interpreter (sandbox.go): the two share it, with its
	// table of descriptors, as they share the process's descriptors. The
	// new interpreter releases it when it is deleted
	// (PyInterpreterState_Delete).
	if sb := src_interp.sandbox; sb != nil {
		sb.Retain()
		interp.sandbox = sb
		interp.sandboxRetained = true
	}
	// orochi: the threads that Python code starts in the new interpreter
	// watch the context of those of src_interp, with its grace
	// (PyInterpreterState_WatchThreads in cancel.go), so that what stops
	// the threads of src_interp, such as the end of a session of the public
	// package's Executor, stops them too.
	interp.threadsCtx, interp.threadsGrace = src_interp.threadsCtx, src_interp.threadsGrace

	/* This does not require that the GIL be held. */
	status = init_interp_settings(interp, config)
	if _PyStatus_EXCEPTION(status) {
		goto error
	}

	// orochi: _PyObject_InitState and _PyMem_init_obmalloc: see the top
	// of the file.

	// orochi: the hook of the embedder of the run (Options.Audit), which
	// stands for CPython's hooks of PySys_AddAuditHook, the runtime's
	// (sysmodule.go), is the main interpreter's.
	interp.embedderAuditHook = _PyInterpreterState_Main(runtime).embedderAuditHook

	tstate = _PyThreadState_New(interp, _PyThreadState_WHENCE_INIT)
	if tstate == nil {
		status = _PyStatus_NO_MEMORY()
		goto error
	}

	// orochi: bound to the thread of caller (see above).
	_PyThreadState_BindTo(tstate, caller)
	init_interp_create_gil(tstate, config.Gil)

	/* No objects have been created yet. */

	status = pycore_interp_init(tstate)
	if _PyStatus_EXCEPTION(status) {
		goto error
	}

	status = init_interp_main(tstate)
	if _PyStatus_EXCEPTION(status) {
		goto error
	}

	// orochi: the new thread state takes the context and the cancellation
	// of the Run of caller over once the start-up is done (cancel.go): the
	// cancellation interrupts the Run's code that the thread runs in the
	// new interpreter, not its start-up, as neither CPython's signals,
	// which only the main interpreter handles, nor an asynchronous
	// exception of the caller's thread state interrupt the start-up of a
	// subinterpreter.
	cancel_handover(caller, tstate)

	interp.starting.Store(false) // orochi: interplife.go
	*tstate_p = tstate
	return _PyStatus_OK()

error:
	*tstate_p = nil
	if tstate != nil {
		Py_EndInterpreter(tstate)
	} else if interp != nil {
		PyInterpreterState_Delete(nil, interp)
	}
	// orochi: save_tstate is attached again only when it was detached:
	// CPython's attaches it after _PyInterpreterState_New failed too (an
	// audit hook that raised), a fatal error ("non-NULL old thread
	// state").
	if save_tstate != nil && detached {
		_PyThreadState_Attach(save_tstate)
	}
	return status
}

// Py_NewInterpreterFromConfig makes a new interpreter of the run of
// caller, as config says (see new_interpreter).
func Py_NewInterpreterFromConfig(caller *ThreadState, tstate_p **ThreadState,
	config *PyInterpreterConfig) PyStatus {
	whence := _PyInterpreterState_WHENCE_CAPI
	return new_interpreter(caller, tstate_p, config, whence)
}

// Py_NewInterpreter makes a new interpreter of the run of caller with the
// legacy configuration, and returns its thread state (see
// new_interpreter). orochi: Py_ExitStatusException reports a failure and
// returns rather than exiting the process (see the top of the file):
// Py_NewInterpreter then returns nil.
func Py_NewInterpreter(caller *ThreadState) *ThreadState {
	var tstate *ThreadState
	whence := _PyInterpreterState_WHENCE_LEGACY_CAPI
	config := _PyInterpreterConfig_LEGACY_INIT()
	status := new_interpreter(caller, &tstate, &config, whence)
	if _PyStatus_EXCEPTION(status) {
		Py_ExitStatusException(caller.interp.runtime, status)
	}
	return tstate
}

/* Delete an interpreter.  This requires that the given thread state
   is current, and that the thread has no remaining frames.
   It is a fatal error to violate these constraints.

   (Py_FinalizeEx() doesn't have these constraints -- it zaps
   everything, regardless.)

   Locking: as above.

*/

// Py_EndInterpreter ends the interpreter of tstate, which must be attached
// and run no code: it waits for the interpreter's threads, makes its
// pending calls, calls its atexit functions, clears its modules and its
// state, and deletes it with its thread states, tstate among them, which
// is detached. orochi: there is no current thread state: tstate stands
// for it. As _Py_Finalize does, the objects of the interpreter that are
// still alive and have a finalizer are finalized before its modules are
// destroyed and after it is cleared (finalizeLiveObjects in finalize.go).
func Py_EndInterpreter(tstate *ThreadState) {
	interp := tstate.interp

	if !_PyThreadState_IsAttached(tstate) {
		Py_FatalError("Py_EndInterpreter: thread is not current")
	}
	if tstate.currentFrame != nil {
		Py_FatalError("Py_EndInterpreter: thread still has a frame")
	}
	interp.finalizing = 1
	// orochi: from here on the interpreter is gone for the other threads
	// (interplife.go), when the caller has not said so already.
	with_head_lock(interp.runtime, func() {
		interp.ending = true
	})

	runPendingFinalizers(tstate) // orochi: as in _Py_Finalize
	runPendingWeakrefCallbacks(tstate)
	make_pre_finalization_calls(tstate, false /*subinterpreters*/)
	hostasync_fini(interp) // orochi: hostasync.go
	idle_stop(tstate)      // orochi: idlegc.go

	// orochi: _PyEval_StopTheWorldAll, and _PyEval_StartTheWorldAll
	// below, do nothing with the GIL: they stop the world of the
	// free-threaded build.
	/* Remaining daemon threads will automatically exit
	   when they attempt to take the GIL (ex: PyEval_RestoreThread()). */
	_PyInterpreterState_SetFinalizing(interp, tstate)

	list := _PyThreadState_RemoveExcept(tstate)
	for p := list; p != nil; p = p.next {
		_PyThreadState_SetShuttingDown(p)
	}
	// orochi: what the frames of these threads hold is not finalized.
	tstate.interp.fin.daemons = list
	callsOver := cancel_end_calls(list) // orochi: cancel.go
	// orochi: tstate takes back the locks that the other threads hold or
	// wait for (_PyRecursiveMutex_TakeBack).
	_PyRecursiveMutex_TakeBack(tstate, &tstate.interp.importLock)
	_PyRecursiveMutex_TakeBack(tstate, &warnings_get_state(tstate.interp).lock)

	_PyThreadState_DeleteList(list, 0 /*is_after_fork*/)
	finalizeBehindDaemons(tstate) // orochi: finalize.go

	// XXX Call something like _PyImport_Disable() here?

	finalizeLiveImports(tstate) // orochi: see there.
	_PyImport_FiniExternal(tstate, tstate.interp)
	finalize_modules(tstate)
	_PyImport_FiniCore(tstate, tstate.interp)

	finalize_interp_clear(tstate)
	// orochi: see above.
	finalizeLiveObjects(tstate, 0)
	dbm_fini(tstate)
	if !interp_begin_delete(tstate) {
		_PyThreadState_HangThread(tstate) // orochi: the run has ended
	}
	finalize_interp_delete(tstate, interp)
	callsOver()
	cancel_end_waits(interp, list) // orochi: cancel.go
	interp.left.take(interp)       // orochi: runtime_end.go
}

// _Py_IsInterpreterFinalizing reports whether the finalization of interp
// (or of its runtime) has started: whether _Py_Finalize or
// Py_EndInterpreter has set the finalizing thread state.
func _Py_IsInterpreterFinalizing(interp *Interpreter) bool {
	/* We check the runtime first since, in a daemon thread,
	   interp might be dangling pointer. */
	finalizing := _PyRuntimeState_GetFinalizing(interp.runtime)
	if finalizing == nil {
		finalizing = _PyInterpreterState_GetFinalizing(interp)
	}
	return finalizing != nil
}

// finalize_subinterpreters ends the subinterpreters of the run that
// final_tstate, the main interpreter's thread state, finalizes, warning
// when there are some. orochi: the thread state is an argument (CPython's
// is the current one). The thread states that end the subinterpreters
// are bound to the thread of final_tstate. An interpreter that another
// thread, a daemon, makes or ends meanwhile is waited for (interplife.go).
func finalize_subinterpreters(final_tstate *ThreadState) {
	main_interp := _PyInterpreterState_Main(final_tstate.interp.runtime)
	runtime := main_interp.runtime
	interpreters := &runtime.interpreters

	/* Get the first interpreter in the list. */
	var interp *Interpreter
	making := false
	with_head_lock(runtime, func() {
		interp = interpreters.head
		if interp == main_interp {
			interp = interp.next
		}
		making = interpreters.making != 0 // orochi: interplife.go
		interpreters.onlyMaker = final_tstate.threadId
	})

	/* Bail out if there are no subinterpreters left. */
	if interp == nil && !making {
		return
	}

	/* Warn the user if they forgot to clean up subinterpreters. */
	PyErr_WarnEx(final_tstate,
		PyExc_RuntimeWarning,
		"remaining subinterpreters; "+
			"close them with Interpreter.close()",
		0)

	/* Swap out the current tstate, which we know must belong
	   to the main interpreter. */
	// orochi: each subinterpreter's thread state takes the cancellation of
	// the finalization over, which comes back when it is deleted (cancel.go).
	_PyThreadState_Detach(final_tstate)

	/* Clean up all remaining subinterpreters. */
	for {
		if interp = interp_next_to_finalize(final_tstate); interp == nil {
			break
		}

		/* Make a tstate for finalization. */
		tstate := _PyThreadState_NewBoundTo(interp, _PyThreadState_WHENCE_FINI, final_tstate)
		if tstate == nil {
			// XXX Some graceful way to always get a thread state?
			Py_FatalError("finalize_subinterpreters: thread state allocation failed")
		}
		// orochi: the bounds of the finalization go with the thread, and
		// come back when tstate is deleted (cancel.go).
		cancel_handover(final_tstate, tstate)

		/* Enter the subinterpreter. */
		_PyThreadState_Attach(tstate)

		/* Destroy the subinterpreter. */
		Py_EndInterpreter(tstate)
	}

	/* Switch back to the main interpreter. */
	_PyThreadState_Attach(final_tstate)
}

/* Add the __main__ module */

// add_main_module makes the __main__ module with __builtins__.
// orochi: __main__.__loader__ is BuiltinImporter only once importlib is
// installed (see the top of the file); until then it stays unset.
func add_main_module(tstate *ThreadState, interp *Interpreter) PyStatus {
	var m, d Value
	m = PyImport_AddModuleRef(tstate, "__main__") // PyImport_AddModuleObject
	if m.IsNULL() {
		return _PyStatus_ERR("can't create __main__ module")
	}

	d = PyModule_GetDict(tstate, m)

	has_builtins := PyDict_ContainsString(tstate, d, "__builtins__")
	if has_builtins < 0 {
		return _PyStatus_ERR("Failed to test __main__.__builtins__")
	}
	if has_builtins == 0 {
		bimod := PyImport_ImportModule(tstate, "builtins")
		if bimod.IsNULL() {
			return _PyStatus_ERR("Failed to retrieve builtins module")
		}
		if PyDict_SetItemString(tstate, d, "__builtins__", bimod) < 0 {
			return _PyStatus_ERR("Failed to initialize __main__.__builtins__")
		}
	}

	/* Main is a little special - BuiltinImporter is the most appropriate
	 * initial setting for its __loader__ attribute. A more suitable value
	 * will be set if __main__ gets further initialized later in the startup
	 * process.
	 */
	var loader Value
	if PyDict_GetItemStringRef(tstate, d, "__loader__", &loader) < 0 {
		return _PyStatus_ERR("Failed to test __main__.__loader__")
	}
	has_loader := !(loader.IsNULL() || Is(loader, Py_None))
	if !has_loader && !interp.importlib.IsNULL() {
		// _PyImport_GetImportlibLoader(interp, "BuiltinImporter")
		loader := PyObject_GetAttrString(tstate, interp.importlib, "BuiltinImporter")
		if loader.IsNULL() {
			return _PyStatus_ERR("Failed to retrieve BuiltinImporter")
		}
		if PyDict_SetItemString(tstate, d, "__loader__", loader) < 0 {
			return _PyStatus_ERR("Failed to initialize __main__.__loader__")
		}
	}
	return _PyStatus_OK()
}

/* Import the site module (not into __main__ though) */
func init_import_site(tstate *ThreadState) PyStatus {
	m := PyImport_ImportModule(tstate, "site")
	if m.IsNULL() {
		return _PyStatus_ERR("Failed to import the site module")
	}
	return _PyStatus_OK()
}

/* Set builtins.open to io.open */
func init_set_builtins_open(tstate *ThreadState) PyStatus {
	var wrapper Value
	var bimod Value
	res := _PyStatus_OK()

	if bimod = PyImport_ImportModule(tstate, "builtins"); bimod.IsNULL() {
		goto error
	}

	if wrapper = PyImport_ImportModuleAttrString(tstate, "_io", "open"); wrapper.IsNULL() {
		goto error
	}

	/* Set builtins.open */
	if PyObject_SetAttrString(tstate, bimod, "open", wrapper) == -1 {
		goto error
	}
	goto done

error:
	res = _PyStatus_ERR("can't initialize io.open")

done:
	return res
}

/* Create sys.stdin, sys.stdout and sys.stderr */
func init_sys_streams(tstate *ThreadState) PyStatus {
	var std Value
	res := _PyStatus_OK()
	config := _PyInterpreterState_GetConfig(tstate.interp)

	/* Check that stdin is not a directory
	   Using shell redirection, you can redirect stdin to a directory,
	   crashing the Python interpreter. Catch this common mistake here
	   and output a useful error message. Note that under MS Windows,
	   the shell already prevents that. */
	if !MS_WINDOWS {
		if f, ok := config.Stdin.(*os.File); ok && f != nil {
			if sb, err := f.Stat(); err == nil && sb.IsDir() { // _Py_fstat_noraise
				return _PyStatus_ERR("<stdin> is a directory, cannot continue")
			}
		}
	}

	ioModule := stdioIOModule(tstate, config)
	if ioModule.IsNULL() {
		goto error
	}

	/* Set sys.stdin */
	/* Under some conditions stdin, stdout and stderr may not be connected
	 * and fileno() may point to an invalid file descriptor. For example
	 * GUI apps don't have valid standard streams by default.
	 */
	std = create_stdio(tstate, config, ioModule, readerOrNil(config.Stdin), 0, "<stdin>",
		*config.StdioEncoding,
		*config.StdioErrors)
	if std.IsNULL() {
		goto error
	}
	PySys_SetObject(tstate, "__stdin__", std)
	_PySys_SetAttr(tstate, _Py_ID.stdin.value(), std)

	/* Set sys.stdout */
	std = create_stdio(tstate, config, ioModule, writerOrNil(config.Stdout), 1, "<stdout>",
		*config.StdioEncoding,
		*config.StdioErrors)
	if std.IsNULL() {
		goto error
	}
	PySys_SetObject(tstate, "__stdout__", std)
	_PySys_SetAttr(tstate, _Py_ID.stdout.value(), std)

	/* Set sys.stderr, replaces the preliminary stderr */
	std = create_stdio(tstate, config, ioModule, writerOrNil(config.Stderr), 1, "<stderr>",
		*config.StdioEncoding,
		"backslashreplace")
	if std.IsNULL() {
		goto error
	}

	// orochi: CPython looks the encoding of sys.stderr's codec up here,
	// so that writing to it in verbose mode does not import; the codec of
	// stdio.go's streams needs no import.

	if PySys_SetObject(tstate, "__stderr__", std) < 0 {
		goto error
	}
	if _PySys_SetAttr(tstate, _Py_ID.stderr.value(), std) < 0 {
		goto error
	}

	// orochi: the objects made so far, the streams among them, are
	// finalized after the modules are gone (finalizeLiveObjects).
	tstate.interp.fin.stdioSeq = tstate.interp.fin.nextSeq
	fileWritersForget(tstate) // orochi: dropped_files.go

	goto done

error:
	res = _PyStatus_ERR("can't initialize sys standard streams")

done:
	return res
}

// readerOrNil returns r as create_stdio's stream, nil for a nil reader
// (also a nil pointer in the interface).
func readerOrNil(r io.Reader) any {
	if r == nil {
		return nil
	}
	if f, ok := r.(*os.File); ok && f == nil {
		return nil
	}
	return r
}

// writerOrNil returns w as create_stdio's stream, nil for a nil writer
// (also a nil pointer in the interface).
func writerOrNil(w io.Writer) any {
	if w == nil {
		return nil
	}
	if f, ok := w.(*os.File); ok && f == nil {
		return nil
	}
	return w
}

// putsNoraise writes str to fd, ignoring errors: the PUTS macro of
// pylifecycle.c (_Py_write_noraise). orochi: fd is the run's C stream, a
// Go writer, which may be nil (an invalid file descriptor).
func putsNoraise(fd io.Writer, str string) {
	if fd != nil {
		io.WriteString(fd, str)
	}
}

// _Py_FatalError_DumpTracebacks writes the stacks of the threads of
// interp, with the thread of tstate as the current thread. With no thread
// state and no interpreter, as in CPython before the interpreter is made,
// nothing is written after the newline.
func _Py_FatalError_DumpTracebacks(fd io.Writer, interp *Interpreter, tstate *ThreadState) {
	putsNoraise(fd, "\n")

	/* display the current Python stack */
	_Py_DumpTracebackThreads(fd, interp, tstate)
}

/* Print the current exception (if an exception is set) with its traceback,
   or display the current Python stack.

   Don't call PyErr_PrintEx() and the except hook, because Py_FatalError() is
   called on catastrophic cases.

   Return 1 if the traceback was displayed, 0 otherwise. */

func _Py_FatalError_PrintExc(tstate *ThreadState) int {
	exc := PyErr_GetRaisedException(tstate) // _PyErr_GetRaisedException
	if exc.IsNULL() {
		/* No current exception */
		return 0
	}

	var ferr Value
	if _PySys_GetOptionalAttr(tstate, _Py_ID.stderr.value(), &ferr) < 0 {
		PyErr_Clear(tstate)
	}
	if ferr.IsNULL() || Is(ferr, Py_None) {
		/* sys.stderr is not set yet or set to None,
		   no need to try to display the exception */
		return 0
	}

	PyErr_DisplayException(tstate, exc)

	tb := PyException_GetTraceback(exc)
	has_tb := !tb.IsNULL() && !Is(tb, Py_None)

	/* sys.stderr may be buffered: call sys.stderr.flush() */
	if _PyFile_Flush(tstate, ferr) < 0 {
		PyErr_Clear(tstate)
	}

	return b2i(has_tb)
}

/* Print fatal error message and abort */

// fatal_error_dump_runtime writes the state of runtime to fd.
func fatal_error_dump_runtime(fd io.Writer, runtime *_PyRuntimeState, interp *Interpreter) {
	putsNoraise(fd, "Python runtime state: ")
	finalizing := _PyRuntimeState_GetFinalizing(runtime)
	if finalizing != nil {
		putsNoraise(fd, "finalizing (tstate=0x")
		putsNoraise(fd, fmt.Sprintf("%016x", uintptr(unsafe.Pointer(finalizing))))
		putsNoraise(fd, ")")
	} else if interp != nil && interp.finalizing != 0 {
		putsNoraise(fd, "finalizing")
	} else if runtime.initialized != 0 {
		putsNoraise(fd, "initialized")
	} else if runtime.coreInitialized != 0 {
		putsNoraise(fd, "core initialized")
	} else if runtime.preinitialized != 0 {
		putsNoraise(fd, "preinitialized")
	} else if runtime.preinitializing != 0 {
		putsNoraise(fd, "preinitializing")
	} else {
		putsNoraise(fd, "unknown")
	}
	putsNoraise(fd, "\n")
}

// fatal_error_exit returns the exit status of a fatal error: status, or
// for a negative status that of C's abort() (the process killed by
// SIGABRT, which a shell shows as 134).
// orochi: CPython exits or aborts the process (see the top of the file).
func fatal_error_exit(status int) int {
	if status < 0 {
		return 128 + 6 // abort(): SIGABRT
	}
	return status
}

// fatal_error writes the fatal error msg of the function prefix (when
// header is set), the state of the run and the stack or the exception
// being raised to fd, flushes the standard streams, and returns the exit
// status, status (see fatal_error_exit).
// orochi: CPython exits the process (see the top of the file); the current
// thread state is the run's main thread state, once the interpreter is
// made.
func fatal_error(runtime *_PyRuntimeState, fd io.Writer, header int, prefix string, msg string, status int) int {
	// Check if the current thread has a Python thread state
	// and holds the GIL.
	//
	// orochi: the current thread state is the run's main thread state,
	// once the interpreter is made.
	tstate := runtime.mainTstate
	var interp *Interpreter
	if tstate != nil {
		interp = tstate.interp
	}
	return fatal_error_tstate(runtime, tstate, interp, tstate != nil, fd, header, prefix, msg, status)
}

// fatal_error_thread is fatal_error for a thread without a thread state,
// of interp (tss_tstate is NULL if Py_FatalError() is called from a C
// thread which has no Python thread state).
func fatal_error_thread(runtime *_PyRuntimeState, interp *Interpreter, tstate *ThreadState, fd io.Writer, header int, prefix string, msg string) int {
	return fatal_error_tstate(runtime, tstate, interp, false, fd, header, prefix, msg, -1)
}

// fatal_error_tstate is fatal_error for the thread whose thread state is
// tstate (nil if it has none) of interp, which holds the GIL when
// has_tstate_and_gil is set.
func fatal_error_tstate(runtime *_PyRuntimeState, tstate *ThreadState, interp *Interpreter, has_tstate_and_gil bool, fd io.Writer, header int, prefix string, msg string, status int) int {
	if runtime.fatalErrorReentrant != 0 {
		/* Py_FatalError() caused a second fatal error.
		   Example: flush_std_files() raises a recursion error. */
		return fatal_error_exit(status)
	}
	runtime.fatalErrorReentrant = 1

	if header != 0 {
		putsNoraise(fd, "Fatal Python error: ")
		if prefix != "" {
			putsNoraise(fd, prefix)
			putsNoraise(fd, ": ")
		}
		if msg != "" {
			putsNoraise(fd, msg)
		} else {
			putsNoraise(fd, "<message not set>")
		}
		putsNoraise(fd, "\n")
	}

	fatal_error_dump_runtime(fd, runtime, interp)

	if has_tstate_and_gil {
		/* If an exception is set, print the exception with its traceback */
		if _Py_FatalError_PrintExc(tstate) == 0 {
			/* No exception is set, or an exception is set without traceback */
			_Py_FatalError_DumpTracebacks(fd, interp, tstate)
		}
	} else {
		_Py_FatalError_DumpTracebacks(fd, interp, tstate)
	}

	_Py_DumpExtensionModules(fd, interp)

	/* The main purpose of faulthandler is to display the traceback.
	   This function already did its best to display a traceback.
	   Disable faulthandler to prevent writing a second traceback
	   on abort(). */
	if has_tstate_and_gil {
		_PyFaulthandler_Fini(interp)
	}

	/* Check if the current Python thread hold the GIL */
	if has_tstate_and_gil {
		/* Flush sys.stdout and sys.stderr */
		flush_std_files(tstate)
	}

	return fatal_error_exit(status)
}

// _Py_CrashHook reports what the end of the program by the panic r, which
// a goroutine recovers before it lets it go on, is to CPython: a fatal
// error (Py_FatalError panics with the string "Fatal Python error: " and
// its message) writes what fatal_error writes, and a fault of Go code
// (a nil dereference, a division by zero) calls the handler of faulthandler
// when it is enabled. tstate is the thread state of the goroutine, nil when
// it has none.
// orochi: CPython's Py_FatalError aborts the process, and its faults are
// signals (see faulthandlermodule.go); the panic goes on after the report,
// with the Go stack, so that the report adds to what Go says.
func _Py_CrashHook(runtime *_PyRuntimeState, tstate *ThreadState, r any) {
	if runtime == nil || runtime.crashReported.Swap(true) {
		return
	}
	var interp *Interpreter
	if tstate != nil {
		interp = tstate.interp
	} else if runtime.mainTstate != nil {
		interp = runtime.mainTstate.interp
	}
	if msg, ok := r.(string); ok && strings.HasPrefix(msg, "Fatal Python error: ") {
		fatal_error_tstate(runtime, tstate, interp, tstate != nil && tstate.holdsGil,
			runtime.stderr, 1, "", strings.TrimPrefix(msg, "Fatal Python error: "), -1)
		return
	}
	_PyFaulthandler_Crash(interp, tstate, r)
	// The handler runs once for the program, as the process ends.
}

// Py_ExitStatusException exits with the exit status of status, or writes
// its fatal error to the run's standard error and exits with 1.
// orochi: it returns the exit status instead of exiting the process (see
// the top of the file).
func Py_ExitStatusException(runtime *_PyRuntimeState, status PyStatus) int {
	if _PyStatus_IS_EXIT(status) {
		return status.Exitcode // exit(status.exitcode)
	} else if _PyStatus_IS_ERROR(status) {
		return fatal_error(runtime, runtime.stderr, 1, status.Func, status.ErrMsg, 1)
	} else {
		Py_FatalError("Py_ExitStatusException() must not be called on success")
		return -1
	}
}

// handle_thread_shutdown_exception marks the "threading" threads as
// daemon threads and reports the exception of threading._shutdown().
// orochi: C stops the world; Go holds the head lock, as the other users of
// the list of thread states do.
func handle_thread_shutdown_exception(tstate *ThreadState) {
	interp := tstate.interp
	with_head_lock(interp, func() {
		for t := interp.threads.head; t != nil; t = t.next {
			if t.whence == _PyThreadState_WHENCE_THREADING {
				t.whence = _PyThreadState_WHENCE_THREADING_DAEMON
			}
		}
	})
	PyErr_FormatUnraisable(tstate, "Exception ignored on threading shutdown")
}

// Wait until threading._shutdown completes, provided
// the threading module was imported in the first place.
// The shutdown routine will wait until all non-daemon
// "threading" threads have completed.
func wait_for_thread_shutdown(tstate *ThreadState) {
	threading := PyImport_GetModule(tstate, _Py_ID.threading.value())
	if threading.IsNULL() {
		if PyErr_Occurred(tstate) != nil {
			handle_thread_shutdown_exception(tstate)
		}
		/* else: threading not imported */
		return
	}
	result := PyObject_CallMethodNoArgs(tstate, threading, _Py_ID._shutdown.value())
	if result.IsNULL() {
		handle_thread_shutdown_exception(tstate)
	}
}

// NEXITFUNCS is the most functions Py_AtExit registers.
const NEXITFUNCS = 32

// Py_AtExit registers fn to be called at the end of the run of ts, after
// the finalization, and returns 0, or -1 when NEXITFUNCS functions are
// registered. orochi: CPython registers it for the process's runtime.
func Py_AtExit(ts *ThreadState, fn func()) int {
	runtime := ts.interp.config.runtime
	if runtime == nil || len(runtime.atexitCallbacks) >= NEXITFUNCS {
		return -1
	}
	runtime.atexitCallbacks = append(runtime.atexitCallbacks, fn)
	return 0
}

// call_ll_exitfuncs calls the functions of Py_AtExit, the last registered
// first, then flushes the C streams stdout and stderr (cFlush of
// pythonrun_display.go).
func call_ll_exitfuncs(runtime *_PyRuntimeState) {
	for len(runtime.atexitCallbacks) > 0 {
		/* pop last function from the list */
		n := len(runtime.atexitCallbacks) - 1
		exitfunc := runtime.atexitCallbacks[n]
		runtime.atexitCallbacks = runtime.atexitCallbacks[:n]

		exitfunc()
	}

	cFlush(runtime.stdout) // fflush(stdout)
	cFlush(runtime.stderr) // fflush(stderr)
}

// exitPanic is the panic with which Py_Exit ends a run of Py_RunMain or
// pymain_main, which recover it and return status: C's exit(status).
type exitPanic struct {
	status int
}

// runtimeExit ends the run of runtime with status: C's exit(). It unwinds
// to Py_RunMain or pymain_main when one of them runs the run (or when
// there is no runtime: an interpreter made by newInterpreter), else it
// exits the process (see the top of the file).
func runtimeExit(runtime *_PyRuntimeState, status int) {
	if runtime == nil || runtime.exitUnwinds > 0 {
		panic(exitPanic{status})
	}
	os.Exit(status)
}

// Py_Exit finalizes the run of ts and exits with status sts (120 when the
// finalization failed).
// orochi: see runtimeExit; CPython reads the current thread state.
func Py_Exit(ts *ThreadState, sts int) {
	tstate := ts
	if tstate != nil && _PyThreadState_IsRunningMain(tstate) {
		_PyInterpreterState_SetNotRunningMain(tstate.interp)
	}
	var runtime *_PyRuntimeState
	if tstate != nil {
		runtime = tstate.interp.config.runtime
	}
	if runtime != nil && _Py_Finalize(runtime, tstate) < 0 {
		sts = 120
	}

	runtimeExit(runtime, sts)
}

/*
 * The file descriptor fd is considered ``interactive'' if either
 *   a) isatty(fd) is TRUE, or
 *   b) the -i flag was given, and the filename associated with
 *      the descriptor is NULL or "<stdin>" or "???".
 */
// orochi: fp is a Go reader (C's FILE), and filename "" is NULL.
func Py_FdIsInteractive(ts *ThreadState, fp any, filename string) int {
	if stdioIsatty(cStreamFile(ts, fp)) { // isatty(fileno(fp))
		return 1
	}
	if _Py_GetConfig(ts).Interactive == 0 {
		return 0
	}
	return b2i((filename == "") ||
		(filename == "<stdin>") ||
		(filename == "???"))
}

// _Py_FdIsInteractive is Py_FdIsInteractive with the filename a str or
// NULL.
func _Py_FdIsInteractive(ts *ThreadState, fp any, filename Value) int {
	if stdioIsatty(cStreamFile(ts, fp)) { // isatty(fileno(fp))
		return 1
	}
	if _Py_GetConfig(ts).Interactive == 0 {
		return 0
	}
	return b2i((filename.IsNULL()) ||
		(PyUnicode_CompareWithASCIIString(asStr(filename), "<stdin>") == 0) ||
		(PyUnicode_CompareWithASCIIString(asStr(filename), "???") == 0))
}
