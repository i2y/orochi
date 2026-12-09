// Translates the parts of Python/pylifecycle.c of CPython 3.14.6 that start
// an interpreter for a run of the command line and end it: the
// pre-initialization and the initialization from a PyConfig, the sys and
// builtins modules, the standard streams and the __main__ module, the
// finalization, the fatal errors of the start-up (Py_ExitStatusException),
// Py_Exit and Py_FdIsInteractive; with them _PyImport_InitDefaultImportFunc
// of Python/import.c, which pycore_init_builtins calls.
//
// orochi: how this differs from CPython, and what is left out:
//   - There is no process-wide runtime (CPython's _PyRuntime): each run of
//     the start-up has a _PyRuntimeState of its own, which the
//     configuration carries (PyConfig.runtime, which the interpreter's
//     copy of the configuration keeps: interp.config.runtime). Nor is there
//     a current thread state: Py_InitializeFromConfig returns the thread
//     state of the interpreter it makes, which Py_RunMain, Py_FinalizeEx and
//     Py_Exit take. Each run's interpreter is the main interpreter of its
//     runtime (_Py_IsMainInterpreter), run by its main thread.
//   - The import system (importlib) is not installed yet: _PyImport_InitCore
//     and _PyImport_InitExternal (import.go) are not called, as the
//     built-in modules that importlib needs are not all there (see
//     pycore_interp_init and init_interp_main), so the modules that can be
//     imported are those in sys.modules (sys, builtins, __main__); the site
//     module is not imported, as with -S (init_import_site is not called),
//     and __main__.__loader__ stays unset (add_main_module).
//   - The io module is not translated: the standard streams are the text
//     streams of stdio.go over PyConfig's Stdin, Stdout and Stderr (see
//     create_stdio), and builtins.open is not set (init_set_builtins_open).
//   - What orochi does not have is neither set up nor torn down: the GIL
//     and the thread states' binding, the memory allocators, signals,
//     faulthandler, tracemalloc, the perf trampoline, the JIT,
//     subinterpreters and cross-interpreter data, the code and dtoa states,
//     the codecs' initialization (_PyUnicode_InitEncodings: the encodings
//     are UTF-8, see initconfig.go), the interpreter's callable cache, the
//     copy of the builtins and the watcher of their dict, the locale
//     coercion and its warning (see initconfig.go), and the streams of
//     Android's and Apple's system logs. The static types and the exception
//     state are made by newInterpreter (pystate.go).
//   - The finalization (_Py_Finalize) waits for the threads of the
//     threading module, flushes the standard streams and calls the
//     functions of Py_AtExit. It does not collect garbage (PyGC_Collect
//     would run Go's collector, gcmodule.go), clear the modules
//     (finalize_modules, _PyImport_FiniExternal, _PyImport_FiniCore) or
//     clear and delete the interpreter, which Go's collector frees once the
//     run is over. The atexit module (Modules/atexitmodule.c), whose
//     functions _PyAtExit_Call calls, is not translated yet.
//   - Exiting: a run of Py_RunMain (and so of Py_BytesMain) does not exit
//     the process: Py_Exit unwinds to Py_RunMain or pymain_main with a
//     panic (exitPanic) that they recover, and Py_ExitStatusException
//     returns the exit status to its caller, so that programs that embed
//     orochi, and the tests, run the command line in-process. Outside such
//     a run, Py_Exit exits the process as CPython does.
//   - The C library's streams, which CPython's messages of the start-up and
//     of fatal errors go to, are the run's: _PyRuntimeState's stdin, stdout
//     and stderr.

package vm

import (
	"bufio"
	"fmt"
	"io"
	"os"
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
	finalizing *ThreadState

	// mainTstate is the thread state of the main interpreter's main
	// thread (CPython's main_tstate).
	mainTstate *ThreadState

	// preconfig is the pre-configuration in use (CPython's preconfig).
	preconfig PyPreConfig

	// origArgv is the command line as given (CPython's orig_argv, which
	// Py_GetArgcArgv returns).
	origArgv []string

	// atexitCallbacks are the functions of Py_AtExit (CPython's
	// atexit.callbacks).
	atexitCallbacks []func()

	// unhandledKeyboardInterrupt is set when a KeyboardInterrupt ended the
	// program's code (CPython's signals.unhandled_keyboard_interrupt):
	// Py_RunMain then exits as SIGINT would.
	unhandledKeyboardInterrupt int

	// fatalErrorReentrant is set while fatal_error runs (its static
	// reentrant variable in CPython).
	fatalErrorReentrant int

	// orochi: the C library's stdin, stdout and stderr, and the
	// environment (nil: the process's), from the configuration that
	// started the run.
	stdin          io.Reader
	stdout, stderr io.Writer
	environ        []string

	// cstdin is C's stdin as the readers of the C library's stream read
	// it, with the buffer of what they read ahead (see cStdin in
	// pymain.go); nil until it is first read.
	cstdin *bufio.Reader

	// exitUnwinds counts the calls of Py_RunMain and pymain_main that
	// recover the panic of Py_Exit (see the top of the file).
	exitUnwinds int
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
	return _PyStatus_OK()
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
	config.runtime = runtime
	return runtime, _PyStatus_OK()
}

// _PyRuntime_Finalize is called at the end of a run. orochi: the runtime
// state is garbage once the run is over: there is nothing to free.
func _PyRuntime_Finalize() {}

// _PyRuntimeState_GetFinalizing returns the thread state that finalizes
// the run, or nil.
func _PyRuntimeState_GetFinalizing(runtime *_PyRuntimeState) *ThreadState {
	return runtime.finalizing
}

// _PyRuntimeState_SetFinalizing records the thread state that finalizes
// the run.
func _PyRuntimeState_SetFinalizing(runtime *_PyRuntimeState, tstate *ThreadState) {
	runtime.finalizing = tstate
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
// its run. orochi: every run has one interpreter, its main one.
func _Py_IsMainInterpreter(interp *Interpreter) bool {
	return true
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
	// time), _Py_DumpTraceback_Init and _Py_HashRandomization_Init (the
	// hash secret is the process's, set from PYTHONHASHSEED by
	// hashSecretFromEnv in typeobject.go) have nothing to do.

	status = _PyImport_Init()
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	// orochi: _PyInterpreterState_Enable has nothing to do: the run makes
	// one interpreter.
	return _PyStatus_OK()
}

// pycore_create_interpreter makes the main interpreter of the run with
// the configuration src_config, and stores its thread state in *tstate_p.
func pycore_create_interpreter(runtime *_PyRuntimeState, src_config *PyConfig, tstate_p **ThreadState) PyStatus {
	var status PyStatus
	// orochi: newInterpreter makes the interpreter and its thread state
	// (CPython's _PyInterpreterState_New and _PyThreadState_New), with the
	// static types and the exception state (pycore_init_types).
	interp, tstate, err := newInterpreter()
	if err != nil {
		return _PyStatus_ERR(err.Error())
	}

	status = _PyConfig_Copy(&interp.config.PyConfig, src_config)
	if _PyStatus_EXCEPTION(status) {
		return status
	}
	// orochi: the fields of interpConfig that the runtime reads besides
	// PyConfig's.
	interp.config.bytesWarning = interp.config.BytesWarning
	interp.config.safePath = interp.config.SafePath != 0

	// orochi: _PyGILState_Init, init_interp_settings, _PyObject_InitState,
	// _PyMem_init_obmalloc, _PyTraceMalloc_Init, _PyThreadState_Bind and
	// init_interp_create_gil: see the top of the file.

	runtime.mainTstate = tstate

	*tstate_p = tstate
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
	// common constants (all and any join those that newInterpreter sets)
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
	return 0
}

// pycore_interp_init makes the sys and builtins modules of the interpreter
// of tstate.
func pycore_interp_init(tstate *ThreadState) PyStatus {
	interp := tstate.interp
	var status PyStatus
	var sysmod Value

	// orochi: _Py_InitializeRecursionLimits, pycore_init_global_objects,
	// _PyCode_Init and _PyDtoa_Init: see the top of the file.

	// The GC must be initialized before the first GC collection.
	status = _PyGC_Init(interp)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	// orochi: pycore_init_types: newInterpreter readied the types.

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

	// orochi: _PyXI_Init: there are no subinterpreters.

	// orochi: _PyImport_InitCore is not called yet: importlib._bootstrap
	// needs built-in modules that orochi does not have yet (_thread and
	// _warnings, which _setup imports); see the top of the file. The call
	// is
	//
	//	config := _PyInterpreterState_GetConfig(interp)
	//	status = _PyImport_InitCore(tstate, sysmod, config.InstallImportlib)
	//	if _PyStatus_EXCEPTION(status) {
	//		goto done
	//	}
	status = _PyStatus_OK()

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
	status = _PyConfig_InitImportConfig(&interp.config.PyConfig)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if interpreter_update_config(tstate, 1) < 0 {
		return _PyStatus_ERR("failed to update the Python config")
	}

	// orochi: _PyImport_InitExternal is not called yet, as
	// _PyImport_InitCore is not (see pycore_interp_init); the
	// importlib._bootstrap_external that it installs also needs the
	// built-in modules marshal and posix (nt on Windows). The call is
	//
	//	status = _PyImport_InitExternal(tstate)
	//	if _PyStatus_EXCEPTION(status) {
	//		return status
	//	}

	// orochi: _PyFaulthandler_Init, _PyUnicode_InitEncodings,
	// _PySignal_Init, _PyTraceMalloc_Start and the perf trampoline: see the
	// top of the file.

	status = init_sys_streams(tstate)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = init_set_builtins_open(tstate)
	if _PyStatus_EXCEPTION(status) {
		return status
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
		// orochi: init_import_site() is not called: the site module
		// needs the import system (see the top of the file).
	}

	// orochi: emit_stderr_warning_for_legacy_locale (the locale is not
	// coerced: see initconfig.go) and the tier 2 optimizer (_Py_TIER2):
	// see the top of the file.

	if !is_main_interp {
		// The main interpreter is handled in Py_Main(), for now.
		if config.SysPath0 != nil {
			path0 := PyUnicode_FromString(*config.SysPath0)
			sysdict := interp.sysdict
			if sysdict == nil {
				return _PyStatus_ERR("can't initialize sys.path[0]")
			}
			sys_path := PyDict_GetItemWithError(tstate, sysdict.value(), internedValue(tstate, "path"))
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

	if _PySys_GetOptionalAttr(ts, internedValue(ts, "stdout"), &file) < 0 {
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
	if _PySys_GetOptionalAttr(ts, internedValue(ts, "stderr"), &file) < 0 {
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

// resolve_final_tstate returns the thread state that finalizes runtime:
// its main thread state. orochi: there is no current thread state to
// swap.
func resolve_final_tstate(runtime *_PyRuntimeState) *ThreadState {
	return runtime.mainTstate
}

// _Py_Finalize ends the run of runtime: it waits for the threading
// module's threads, calls the exit functions and flushes the standard
// streams. It returns -1 when flushing failed.
// orochi: see the top of the file for the steps left out.
func _Py_Finalize(runtime *_PyRuntimeState) int {
	status := 0

	/* Bail out early if already finalized (or never initialized). */
	if runtime.initialized == 0 {
		return status
	}

	/* Get final thread state pointer. */
	tstate := resolve_final_tstate(runtime)

	// orochi: the interpreter has no finalizing flag (interp->finalizing,
	// which blocks some operations), as it has no other threads to block.

	// Wrap up existing "threading"-module-created, non-daemon threads.
	wait_for_thread_shutdown(tstate)

	// orochi: _Py_FinishPendingCalls: there are no pending calls.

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

	// orochi: finalize_subinterpreters and _PyEval_StopTheWorldAll: there
	// are no subinterpreters and no other threads.

	/* Remaining daemon threads will be trapped in PyThread_hang_thread
	   when they attempt to take the GIL (ex: PyEval_RestoreThread()). */
	_PyRuntimeState_SetFinalizing(runtime, tstate)
	runtime.initialized = 0
	runtime.coreInitialized = 0

	/* Flush sys.stdout and sys.stderr */
	if flush_std_files(tstate) < 0 {
		status = -1
	}

	// orochi: _PySignal_Fini, PyGC_Collect, _PyImport_FiniExternal,
	// finalize_modules and _PyEval_Fini: see the top of the file.

	/* Flush sys.stdout and sys.stderr (again, in case more was printed) */
	if flush_std_files(tstate) < 0 {
		status = -1
	}

	// orochi: _PyTraceMalloc_Fini, _PyImport_FiniCore, _PyImport_Fini,
	// _PyFaulthandler_Fini and _PyHash_Fini: see the top of the file.

	finalize_interp_clear(tstate)
	// orochi: finalize_interp_delete: Go's collector frees the
	// interpreter.

	call_ll_exitfuncs(runtime)

	_PyRuntime_Finalize()
	return status
}

// finalize_interp_clear clears the interpreter of tstate as it is
// finalized. orochi: the generic types and the audit hooks are cleared;
// _PyInterpreterState_Clear, the exception group type, the hash secret,
// the argument parsers and the file system encoding are left to Go's
// collector, which frees them with the interpreter.
func finalize_interp_clear(tstate *ThreadState) {
	is_main_interp := true // orochi: each run has one interpreter.

	_Py_clear_generic_types(tstate.interp)

	/* Clear all loghooks */
	/* Both _PySys_Audit function and users still need PyObject, such as tuple.
	   Call _PySys_ClearAuditHooks when PyObject available. */
	if is_main_interp {
		_PySys_ClearAuditHooks(tstate)
	}
}

// Py_FinalizeEx ends the run of the interpreter of ts (see _Py_Finalize).
// orochi: CPython ends its one runtime.
func Py_FinalizeEx(ts *ThreadState) int {
	runtime := ts.interp.config.runtime
	if runtime == nil {
		return 0
	}
	return _Py_Finalize(runtime)
}

// Py_Finalize is Py_FinalizeEx without its result.
func Py_Finalize(ts *ThreadState) {
	_ = Py_FinalizeEx(ts)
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

// create_stdio returns the standard stream name ("<stdin>", "<stdout>" or
// "<stderr>"), for writing when write_mode is set, with encoding and
// errors: CPython's io.TextIOWrapper over io.open(fd).
// orochi: the io module is not translated: the stream is stdio.go's text
// stream over f, the Go reader or writer of PyConfig's Stdin, Stdout or
// Stderr, which reads and writes the run's C stream itself (CPython's
// buffered binary layer, whose buffering -u turns off, is not there; the
// text layer keeps the line buffering and write-through that CPython
// chooses). A nil f is CPython's invalid file descriptor.
func create_stdio(tstate *ThreadState, config *PyConfig, f any, write_mode int, name string, encoding, errors string) Value {
	var line_buffering, write_through bool
	buffered_stdio := config.BufferedStdio

	if f == nil { // !_Py_IsValidFD(fd)
		return Py_None
	}

	/* stdin is always opened in buffered mode, first because it shouldn't
	   make a difference in common use cases, second because TextIOWrapper
	   depends on the presence of a read1() method which only exists on
	   buffered streams.
	*/

	isatty := stdioIsatty(f) // raw.isatty()
	if buffered_stdio == 0 {
		write_through = true
	} else {
		write_through = false
	}
	if buffered_stdio != 0 && (isatty || name == "<stderr>") { // fd == fileno(stderr)
		line_buffering = true
	} else {
		line_buffering = false
	}

	var newline *string
	if MS_WINDOWS {
		/* sys.stdin: enable universal newline mode, translate "\r\n" and "\r"
		   newlines to "\n".
		   sys.stdout and sys.stderr: translate "\n" to "\r\n". */
		newline = nil
	} else {
		/* sys.stdin: split lines at "\n".
		   sys.stdout and sys.stderr: don't translate newlines (use "\n"). */
		nl := "\n"
		newline = &nl
	}

	var r io.Reader
	var w io.Writer
	var mode string
	if write_mode != 0 {
		w, _ = f.(io.Writer)
	} else {
		r, _ = f.(io.Reader)
	}
	stream := newStdioTextStream(tstate, r, w, name, encoding, errors, newline, line_buffering, write_through)
	if stream.IsNULL() {
		return NULL
	}

	if write_mode != 0 {
		mode = "w"
	} else {
		mode = "r"
	}
	text := PyUnicode_FromString(mode)
	if PyObject_SetAttr(tstate, stream, internedValue(tstate, "mode"), text) < 0 {
		return NULL
	}
	return stream
}

/* Set builtins.open to io.open */
// orochi: the io module is not translated, so there is no io.open to
// set: builtins.open stays unset.
func init_set_builtins_open(tstate *ThreadState) PyStatus {
	return _PyStatus_OK()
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

	// orochi: PyImport_ImportModule("io"): see create_stdio.

	/* Set sys.stdin */
	/* Under some conditions stdin, stdout and stderr may not be connected
	 * and fileno() may point to an invalid file descriptor. For example
	 * GUI apps don't have valid standard streams by default.
	 */
	std = create_stdio(tstate, config, readerOrNil(config.Stdin), 0, "<stdin>",
		*config.StdioEncoding,
		*config.StdioErrors)
	if std.IsNULL() {
		goto error
	}
	PySys_SetObject(tstate, "__stdin__", std)
	_PySys_SetAttr(tstate, internedValue(tstate, "stdin"), std)

	/* Set sys.stdout */
	std = create_stdio(tstate, config, writerOrNil(config.Stdout), 1, "<stdout>",
		*config.StdioEncoding,
		*config.StdioErrors)
	if std.IsNULL() {
		goto error
	}
	PySys_SetObject(tstate, "__stdout__", std)
	_PySys_SetAttr(tstate, internedValue(tstate, "stdout"), std)

	/* Set sys.stderr, replaces the preliminary stderr */
	std = create_stdio(tstate, config, writerOrNil(config.Stderr), 1, "<stderr>",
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
	if _PySys_SetAttr(tstate, internedValue(tstate, "stderr"), std) < 0 {
		goto error
	}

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

// _Py_FatalError_DumpTracebacks writes the stack of the run's thread.
// orochi: _Py_DumpTracebackThreads (Python/traceback.c) is not
// translated: the run has one thread, whose id is the address of its
// thread state (the goroutine has no thread id), and the frames are not
// written, only "<no Python frame>" when there are none, which is the case
// of the errors of the start-up. With no thread state, as in CPython
// before the interpreter is made, nothing is written after the newline.
func _Py_FatalError_DumpTracebacks(fd io.Writer, interp *Interpreter, tstate *ThreadState) {
	putsNoraise(fd, "\n")

	/* display the current Python stack */
	if tstate == nil {
		return
	}
	putsNoraise(fd, "Current thread 0x")
	putsNoraise(fd, fmt.Sprintf("%016x", uintptr(unsafe.Pointer(tstate))))
	putsNoraise(fd, " (most recent call first):\n")
	if tstate.currentFrame == nil {
		putsNoraise(fd, "  <no Python frame>\n")
	}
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
	if _PySys_GetOptionalAttr(tstate, internedValue(tstate, "stderr"), &ferr) < 0 {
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
func fatal_error_dump_runtime(fd io.Writer, runtime *_PyRuntimeState) {
	putsNoraise(fd, "Python runtime state: ")
	finalizing := _PyRuntimeState_GetFinalizing(runtime)
	if finalizing != nil {
		putsNoraise(fd, "finalizing (tstate=0x")
		putsNoraise(fd, fmt.Sprintf("%016x", uintptr(unsafe.Pointer(finalizing))))
		putsNoraise(fd, ")")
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
// orochi: CPython exits the process (see the top of the file); the
// extension modules (_Py_DumpExtensionModules) are none, and there is no
// faulthandler to disable.
func fatal_error(runtime *_PyRuntimeState, fd io.Writer, header int, prefix string, msg string, status int) int {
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

	fatal_error_dump_runtime(fd, runtime)

	// Check if the current thread has a Python thread state
	// and holds the GIL.
	//
	// tss_tstate is NULL if Py_FatalError() is called from a C thread which
	// has no Python thread state.
	//
	// tss_tstate != tstate if the current Python thread does not hold the GIL.
	// orochi: the current thread state is the run's main thread state,
	// once the interpreter is made.
	tstate := runtime.mainTstate
	var interp *Interpreter
	if tstate != nil {
		interp = tstate.interp
	}
	has_tstate_and_gil := tstate != nil

	if has_tstate_and_gil {
		/* If an exception is set, print the exception with its traceback */
		if _Py_FatalError_PrintExc(tstate) == 0 {
			/* No exception is set, or an exception is set without traceback */
			_Py_FatalError_DumpTracebacks(fd, interp, tstate)
		}
	} else {
		_Py_FatalError_DumpTracebacks(fd, interp, tstate)
	}

	/* Check if the current Python thread hold the GIL */
	if has_tstate_and_gil {
		/* Flush sys.stdout and sys.stderr */
		flush_std_files(tstate)
	}

	return fatal_error_exit(status)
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

// Wait until threading._shutdown completes, provided
// the threading module was imported in the first place.
// The shutdown routine will wait until all non-daemon
// "threading" threads have completed.
func wait_for_thread_shutdown(tstate *ThreadState) {
	threading := PyImport_GetModule(tstate, internedValue(tstate, "threading"))
	if threading.IsNULL() {
		if PyErr_Occurred(tstate) != nil {
			PyErr_FormatUnraisable(tstate, "Exception ignored on threading shutdown")
		}
		/* else: threading not imported */
		return
	}
	result := PyObject_CallMethodNoArgs(tstate, threading, internedValue(tstate, "_shutdown"))
	if result.IsNULL() {
		PyErr_FormatUnraisable(tstate, "Exception ignored on threading shutdown")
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
	if runtime != nil && _Py_Finalize(runtime) < 0 {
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
