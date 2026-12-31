// Translates Modules/main.c of CPython 3.15.3, the main program of the
// python command, with the functions of other files that only it calls:
// _PyRun_AnyFile and PyRun_AnyFileExFlags of Python/pythonrun.c, and
// Py_fopen of Python/fileutils.c.
//
// orochi: how this differs from CPython, and what is left out:
//   - Py_BytesMain and Py_Main take the standard streams, and Py_RunMain
//     the thread state of the interpreter: see the top of pylifecycle.go.
//     All that a run prints goes to its streams, and a run does not exit
//     the process: Py_Exit unwinds to Py_RunMain or pymain_main
//     (runUnwindingExit), which return its status.
//   - The REPL that a terminal on stdin starts is _pyrepl's, as in
//     CPython. There is no readline module (Modules/readline.c wraps GNU
//     readline or libedit), so site.register_readline keeps the history
//     with _pyrepl.readline, as CPython does without one. The basic REPL
//     (_PyRun_InteractiveLoop of Python/pythonrun.c,
//     pythonrun_interactive.go) is what _PyRun_AnyFile runs for an
//     interactive file (PYTHON_BASIC_REPL, or -i with stdin not a
//     terminal), and what sys._baserepl runs when _pyrepl cannot drive the
//     terminal.
//   - C's stdin is a reader with a buffer of its own over the run's
//     standard input (cStdin), shared by its readers as a FILE is.
//   - exit_sigint does not kill the process with SIGINT: the run is
//     in-process (see the top of pylifecycle.go). It returns the status
//     that a shell gives a process killed by SIGINT, and the orochi
//     command, which is a process of its own, kills itself after the run
//     (UnhandledKeyboardInterrupt, ExitSigint).
//   - pymain_free has nothing to free, and there is no Py_InspectFlag (see
//     pymain_set_inspect).

package vm

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/i2y/orochi/internal/parser"
)

const COPYRIGHT = "Type \"help\", \"copyright\", \"credits\" or \"license\" " +
	"for more information."

/* --- pymain_init() ---------------------------------------------- */

// pymain_init pre-initializes and initializes the run of runtime from the
// command line args, and returns the thread state of its interpreter.
// orochi: runtime is the run's runtime state, which pymain_main makes
// (CPython's pymain_init initializes the process's, _PyRuntime_Initialize);
// the configuration takes its standard streams and environment.
func pymain_init(runtime *_PyRuntimeState, args *_PyArgv) (*ThreadState, PyStatus) {
	var status PyStatus
	var tstate *ThreadState

	var preconfig PyPreConfig
	PyPreConfig_InitPythonConfig(&preconfig)
	// orochi: the command line of an orochi-compile binary is its
	// program's, not parsed for options (AOTMain, aot_main.go).
	if runtime.aotProgram != nil && runtime.aotProgram.helper == mpNone {
		preconfig.ParseArgv = 0
	}

	status = _Py_PreInitializeFromPyArgv(runtime, &preconfig, args)
	if _PyStatus_EXCEPTION(status) {
		return nil, status
	}

	var config PyConfig
	PyConfig_InitPythonConfig(&config)
	// orochi: the run that the configuration configures.
	config.runtime = runtime
	config.Stdin = runtime.stdin
	config.Stdout = runtime.stdout
	config.Stderr = runtime.stderr
	config.Environ = runtime.environ
	config.EmbeddedStdlib = runtime.embeddedStdlib
	config.EmbeddedStdlibCacheDir = runtime.embeddedStdlibCacheDir
	config.EmbeddedStdlibIsFallback = runtime.embeddedStdlib != nil
	// The command's library is in its executable (stdlib.FS), so its
	// bytecode is the executable's own (Py_BytesMainWithEmbeddedStdlib).
	config.EmbeddedStdlibTrusted = runtime.embeddedStdlib != nil
	if runtime.aotProgram != nil {
		configureEmbeddedProgram(&config, runtime.aotProgram)
	}
	// orochi: a command line with a sandbox (sandbox_command.go).
	config.Sandbox = runtime.commandSandbox
	for _, arg := range runtime.commandOrigArgv {
		config.OrigArgv = append(config.OrigArgv, Py_DecodeLocale(runtime, arg))
	}
	if runtime.pathsOnly {
		config.InitMain = 0
	}

	/* pass NULL as the config: config is read from command line arguments,
	   environment variables, configuration files */
	if args.UseBytesArgv != 0 {
		status = PyConfig_SetBytesArgv(&config, args.BytesArgv)
	} else {
		status = PyConfig_SetArgv(&config, args.WcharArgv)
	}
	if _PyStatus_EXCEPTION(status) {
		goto done
	}

	tstate, status = Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		goto done
	}
	status = _PyStatus_OK()

done:
	PyConfig_Clear(&config)
	return tstate, status
}

/* --- pymain_run_python() ---------------------------------------- */

// pymain_check_signals calls pending calls like signal handlers (SIGINT).
func pymain_check_signals(ts *ThreadState) int {
	return Py_MakePendingCalls(ts)
}

// Non-zero if filename, command (-c) or module (-m) is set
// on the command line
func config_run_code(config *PyConfig) bool {
	return (config.RunCommand != nil ||
		config.RunFilename != nil ||
		config.RunModule != nil)
}

/* Return non-zero if stdin is a TTY or if -i command line option is used */
// orochi: stdin is the run's (config's runtime state), and isatty is
// stdioIsatty of stdio.go, which also answers sys.stdin.isatty().
func stdin_is_interactive(config *PyConfig) bool {
	return (stdioIsatty(config.runtime.stdin) || config.Interactive != 0)
}

/* Display the current Python exception and return an exitcode */
func pymain_err_print(ts *ThreadState, exitcode_p *int) int {
	var exitcode int
	if _Py_HandleSystemExitAndKeyboardInterrupt(ts, &exitcode) != 0 {
		*exitcode_p = exitcode
		return 1
	}

	PyErr_Print(ts)
	return 0
}

// pymain_exit_err_print displays the current Python exception and returns
// the exit status: 1, or that of a SystemExit.
func pymain_exit_err_print(ts *ThreadState) int {
	exitcode := 1
	pymain_err_print(ts, &exitcode)
	return exitcode
}

// Write an exitcode into *exitcode and return 1 if we have to exit Python.
// Return 0 otherwise.
func pymain_get_importer(ts *ThreadState, filename string, importer_p *Value, exitcode *int) int {
	var sys_path0, importer Value

	sys_path0 = PyUnicode_FromString(filename) // PyUnicode_FromWideChar
	if sys_path0.IsNULL() {
		goto error
	}

	importer = PyImport_GetImporter(ts, sys_path0)
	if importer.IsNULL() {
		goto error
	}

	if Is(importer, Py_None) {
		return 0
	}

	*importer_p = sys_path0
	return 0

error:
	PySys_WriteStderr(ts, "Failed checking if argv[0] is an import path entry\n")
	return pymain_err_print(ts, exitcode)
}

// pymain_sys_path_add_path0 inserts path0 at the start of sys.path.
func pymain_sys_path_add_path0(ts *ThreadState, interp *Interpreter, path0 Value) int {
	var sys_path Value
	sysdict := interp.sysdict
	if sysdict != nil {
		sys_path = PyDict_GetItemWithError(ts, sysdict.value(), _Py_ID.path.value())
		if sys_path.IsNULL() && PyErr_Occurred(ts) != nil {
			return -1
		}
	} else {
		sys_path = NULL
	}
	if sys_path.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "unable to get sys.path")
		return -1
	}

	if PyDict_SetItemString(ts, sysdict.value(), "_path0", path0) < 0 {
		return -1
	}

	if PyList_Insert(ts, sys_path, 0, path0) != 0 {
		return -1
	}
	return 0
}

// pymain_header writes the version and the copyright notice to stderr
// before the interactive loop.
// orochi: stderr is the run's C stream (sysConfigStderr of sysmodule.go).
func pymain_header(ts *ThreadState, config *PyConfig) {
	if config.Quiet != 0 {
		return
	}

	if config.Verbose == 0 && (config_run_code(config) || !stdin_is_interactive(config)) {
		return
	}

	stderr := sysConfigStderr(ts.interp)
	fmt.Fprintf(stderr, "Python %s on %s\n", Py_GetVersion(), Py_GetPlatform())
	if config.SiteImport != 0 {
		fmt.Fprintf(stderr, "%s\n", COPYRIGHT)
	}
}

// pymain_import_readline imports readline and rlcompleter when the
// interactive loop will read a terminal.
func pymain_import_readline(ts *ThreadState, config *PyConfig) int {
	if pymain_check_signals(ts) < 0 {
		return -1
	}

	if config.Isolated != 0 {
		return 0
	}
	if config.Inspect == 0 && config_run_code(config) {
		return 0
	}
	if !stdioIsatty(config.runtime.stdin) {
		return 0
	}

	mod := PyImport_ImportModule(ts, "readline")
	if mod.IsNULL() {
		PyErr_Clear(ts)
	}
	mod = PyImport_ImportModule(ts, "rlcompleter")
	if mod.IsNULL() {
		PyErr_Clear(ts)
	}
	return 0
}

// pymain_run_command runs command, the argument of -c, as the __main__
// module, and returns the exit status.
func pymain_run_command(ts *ThreadState, command string) int {
	var unicode, bytes Value
	var cf PyCompilerFlags

	unicode = PyUnicode_FromString(command) // PyUnicode_FromWideChar(command, -1)
	if unicode.IsNULL() {
		goto error
	}

	if PySys_Audit(ts, "cpython.run_command", unicode) < 0 {
		return pymain_exit_err_print(ts)
	}

	unicode = _PyUnicode_Dedent(ts, unicode)
	if unicode.IsNULL() {
		goto error
	}

	bytes = PyUnicode_AsUTF8String(ts, unicode)
	if bytes.IsNULL() {
		goto error
	}

	cf = _PyCompilerFlags_INIT()
	cf.CfFlags |= PyCF_IGNORE_COOKIE
	{
		result := NULL
		stringObj := PyUnicode_FromString("<string>")
		if !stringObj.IsNULL() {
			result = _PyRun_SimpleString(ts, []byte(PyBytes_AS_STRING(bytes)), stringObj, &cf)
		}
		if result.IsNULL() {
			return pymain_exit_err_print(ts)
		}
	}
	return 0

error:
	PySys_WriteStderr(ts, "Unable to decode the command from the command line:\n")
	return pymain_exit_err_print(ts)
}

// pymain_run_pyrepl runs the REPL of _pyrepl and returns the exit
// status; pythonstartup says whether it runs PYTHONSTARTUP.
func pymain_run_pyrepl(ts *ThreadState, pythonstartup int) int {
	var console, kwargs, consoleResult, mainModule Value
	var emptyTuple *TupleObject
	stderr := sysConfigStderr(ts.interp)

	pyrepl := PyImport_ImportModule(ts, "_pyrepl.main")
	if pyrepl.IsNULL() {
		fmt.Fprintf(stderr, "Could not import _pyrepl.main\n")
		return pymain_exit_err_print(ts)
	}
	console = PyObject_GetAttrString(ts, pyrepl, "interactive_console")
	if console.IsNULL() {
		fmt.Fprintf(stderr, "Could not access _pyrepl.main.interactive_console\n")
		return pymain_exit_err_print(ts)
	}
	emptyTuple = PyTuple_New(0)
	if emptyTuple == nil {
		return pymain_exit_err_print(ts)
	}
	kwargs = PyDict_New()
	if kwargs.IsNULL() {
		return pymain_exit_err_print(ts)
	}
	mainModule = PyImport_AddModuleRef(ts, "__main__")
	if mainModule.IsNULL() {
		return pymain_exit_err_print(ts)
	}
	value := PyBool_FromLong(pythonstartup != 0)
	if PyDict_SetItemString(ts, kwargs, "mainmodule", mainModule) != 0 ||
		PyDict_SetItemString(ts, kwargs, "pythonstartup", value) != 0 {
		return pymain_exit_err_print(ts)
	}
	consoleResult = PyObject_Call(ts, console, emptyTuple, asDict(kwargs))
	if consoleResult.IsNULL() {
		return pymain_exit_err_print(ts)
	}
	return 0
}

// pymain_run_module runs the module modname as __main__ with
// runpy._run_module_as_main (with set_argv0, sys.argv[0] becomes the
// module's file name), and returns the exit status.
func pymain_run_module(ts *ThreadState, modname string, set_argv0 int) int {
	var module, runmodule, runargs, result Value
	stderr := sysConfigStderr(ts.interp)
	if PySys_Audit(ts, "cpython.run_module", PyUnicode_FromString(modname)) < 0 {
		return pymain_exit_err_print(ts)
	}
	runmodule = PyImport_ImportModuleAttrString(ts, "runpy",
		"_run_module_as_main")
	if runmodule.IsNULL() {
		fmt.Fprintf(stderr, "Could not import runpy._run_module_as_main\n")
		return pymain_exit_err_print(ts)
	}
	module = PyUnicode_FromString(modname) // PyUnicode_FromWideChar
	if module.IsNULL() {
		fmt.Fprintf(stderr, "Could not convert module name to unicode\n")
		return pymain_exit_err_print(ts)
	}
	runargs = PyTuple_Pack(module, PyBool_FromLong(set_argv0 != 0))
	if runargs.IsNULL() {
		fmt.Fprintf(stderr,
			"Could not create arguments for runpy._run_module_as_main\n")
		return pymain_exit_err_print(ts)
	}
	result = PyObject_Call(ts, runmodule, asTuple(runargs), nil)
	if result.IsNULL() {
		return pymain_exit_err_print(ts)
	}
	return 0
}

// pymain_run_file_obj runs the file filename as the __main__ module (with
// skip_source_first_line, without its first line: -x), and returns the
// exit status. program_name starts the messages of a file that cannot be
// run.
func pymain_run_file_obj(ts *ThreadState, program_name, filename Value,
	skip_source_first_line int) int {
	if PySys_Audit(ts, "cpython.run_file", filename) < 0 {
		return pymain_exit_err_print(ts)
	}

	fp, errno := Py_fopen(ts, filename, "rb")
	if fp == nil {
		// Ignore the OSError
		PyErr_Clear(ts)
		// TODO(picnixz): strerror() is locale dependent but not PySys_FormatStderr().
		PySys_FormatStderr(ts, "%S: can't open file %R: [Errno %d] %s\n",
			program_name, filename, errno, strerror(errno))
		return 2
	}

	// orochi: the C stream's buffer, which ungetc pushes the newline back
	// into, is a bufio.Reader over the file.
	var stream io.Reader = fp
	if skip_source_first_line != 0 {
		buf := bufio.NewReader(fp)
		/* Push back first newline so line numbers remain the same */
		for {
			ch, err := buf.ReadByte() // getc(fp)
			if err != nil {           // EOF
				break
			}
			if ch == '\n' {
				_ = buf.UnreadByte() // ungetc(ch, fp)
				break
			}
		}
		stream = struct {
			io.Reader
			io.Closer
		}{buf, fp}
	}

	sb, err := fp.Stat() // _Py_fstat_noraise(fileno(fp), &sb)
	if err == nil && sb.IsDir() {
		PySys_FormatStderr(ts, "%S: %R is a directory, cannot continue\n",
			program_name, filename)
		fp.Close()
		return 1
	}

	if pymain_check_signals(ts) < 0 {
		fp.Close()
		return pymain_exit_err_print(ts)
	}

	/* _PyRun_AnyFile(closeit=1) calls fclose(fp) before running code */
	cf := _PyCompilerFlags_INIT()
	result := _PyRun_AnyFile(ts, stream, filename, 1, &cf)
	if result.IsNULL() {
		return pymain_exit_err_print(ts)
	}
	return 0
}

// pymain_run_file runs the file of the command line (config's
// run_filename), and returns the exit status.
func pymain_run_file(ts *ThreadState, config *PyConfig) int {
	filename := PyUnicode_FromString(*config.RunFilename) // PyUnicode_FromWideChar
	if filename.IsNULL() {
		return pymain_exit_err_print(ts)
	}
	program_name := PyUnicode_FromString(*config.ProgramName) // PyUnicode_FromWideChar
	if program_name.IsNULL() {
		return pymain_exit_err_print(ts)
	}

	exitcode := pymain_run_file_obj(ts, program_name, filename,
		config.SkipSourceFirstLine)
	return exitcode
}

// pymain_run_startup runs the file that PYTHONSTARTUP names, before the
// interactive loop. It returns 1 with the exit status in *exitcode when
// the run must end (a SystemExit), else 0.
// orochi: the environment is the run's (config's Environ), which is
// bytes on Windows too (see initconfig.go): there is no _wgetenv branch.
func pymain_run_startup(ts *ThreadState, config *PyConfig, exitcode *int) int {
	var ret int
	if config.UseEnvironment == 0 {
		return 0
	}
	var startup Value
	var fp *os.File
	var save_errno int
	var cf PyCompilerFlags
	env := _Py_GetEnv(config.Environ, config.UseEnvironment, "PYTHONSTARTUP")
	if env == "" { // env == NULL
		return 0
	}
	startup = PyUnicode_DecodeFSDefault(ts, env)
	if startup.IsNULL() {
		goto error
	}
	if PySys_Audit(ts, "cpython.run_startup", startup) < 0 {
		goto error
	}

	fp, save_errno = Py_fopen(ts, startup, "r")
	if fp == nil {
		PyErr_Clear(ts)
		PySys_WriteStderr(ts, "Could not open PYTHONSTARTUP\n")

		PyErr_SetFromErrnoWithFilenameObjects(ts, PyExc_OSError, save_errno, startup, NULL)
		goto error
	}

	cf = _PyCompilerFlags_INIT()
	{
		result := _PyRun_SimpleFile(ts, fp, startup, false, &cf)
		fp.Close()
		if result.IsNULL() {
			goto error
		}
	}
	ret = 0

done:
	return ret

error:
	ret = pymain_err_print(ts, exitcode)
	goto done
}

// Write an exitcode into *exitcode and return 1 if we have to exit Python.
// Return 0 otherwise.
func pymain_run_interactive_hook(ts *ThreadState, exitcode *int) int {
	var hook, result Value
	if _PySys_GetOptionalAttrString(ts, "__interactivehook__", &hook) < 0 {
		goto error
	}
	if hook.IsNULL() {
		return 0
	}

	if PySys_Audit(ts, "cpython.run_interactivehook", hook) < 0 {
		goto error
	}

	result = _PyObject_CallNoArgs(ts, hook)
	if result.IsNULL() {
		goto error
	}

	return 0

error:
	PySys_WriteStderr(ts, "Failed calling sys.__interactivehook__\n")
	return pymain_err_print(ts, exitcode)
}

// pymain_set_inspect sets -i's flag (config's inspect). In CPython it
// goes through PyConfig_Set("inspect", value), which raises the
// cpython.PyConfig_Set audit event and updates sys.flags.inspect with
// the configuration. orochi does not expose the public PyConfig_Set API
// (see initconfig.go), so this is its effect for the one option here.
func pymain_set_inspect(ts *ThreadState, config *PyConfig, inspect int) {
	value := PyLong_FromLong(int64(inspect))
	if value.IsNULL() || pymain_config_set_inspect(ts, config, value) < 0 {
		fmt.Fprintf(sysConfigStderr(ts.interp), "Could not set the inspect flag\n")
		PyErr_Print(ts)
	}
}

// pymain_config_set_inspect is the inspect case of PyConfig_Set: audit,
// then set sys.flags.inspect and config.Inspect. The option is boolean,
// whose nonzero values normalize to 1 in sys.flags and the configuration.
func pymain_config_set_inspect(ts *ThreadState, config *PyConfig, value Value) int {
	if PySys_Audit(ts, "cpython.PyConfig_Set", "inspect", value) < 0 {
		return -1
	}
	intValue := int(PyLong_AsInt(ts, value))
	if intValue == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if intValue != 0 {
		intValue = 1
	}
	flag := PyLong_FromLong(int64(intValue))
	if flag.IsNULL() {
		return -1
	}
	if _PySys_SetFlagObj(ts, 1, flag) < 0 {
		return -1
	}
	config.Inspect = intValue
	return 0
}

// _pymain_run_repl runs the interactive loop on the standard input:
// _pyrepl when it is available on a terminal, else the basic loop.
func _pymain_run_repl(ts *ThreadState, config *PyConfig, startup int) int {
	if pymain_check_signals(ts) < 0 {
		return pymain_exit_err_print(ts)
	}

	if PySys_Audit(ts, "cpython.run_stdin") < 0 {
		return pymain_exit_err_print(ts)
	}

	if stdioIsatty(config.runtime.stdin) &&
		_Py_GetEnv(config.Environ, config.UseEnvironment, "PYTHON_BASIC_REPL") == "" {
		pyrepl := PyImport_ImportModule(ts, "_pyrepl")
		if !pyrepl.IsNULL() {
			return pymain_run_pyrepl(ts, startup)
		}
		if !PyErr_ExceptionMatches(ts, PyExc_ModuleNotFoundError) {
			fmt.Fprintf(sysConfigStderr(ts.interp), "Could not import _pyrepl.main\n")
			return pymain_exit_err_print(ts)
		}
		PyErr_Clear(ts)
	}

	cf := _PyCompilerFlags_INIT()
	result := NULL
	stdinObj := PyUnicode_FromString("<stdin>")
	if !stdinObj.IsNULL() {
		result = _PyRun_AnyFile(ts, cStdin(config.runtime), stdinObj, 0, &cf)
	}
	if result.IsNULL() {
		return pymain_exit_err_print(ts)
	}
	return 0
}

// pymain_run_stdin runs the standard input as the __main__ module: as a
// file, or in the interactive loop when it is a terminal (or with -i).
func pymain_run_stdin(ts *ThreadState, config *PyConfig) int {
	if stdin_is_interactive(config) {
		// do exit on SystemExit
		pymain_set_inspect(ts, config, 0)

		var exitcode int
		if pymain_run_startup(ts, config, &exitcode) != 0 {
			return exitcode
		}

		if pymain_run_interactive_hook(ts, &exitcode) != 0 {
			return exitcode
		}
	}

	return _pymain_run_repl(ts, config, 0)
}

// pymain_repl runs the interactive loop after the program when -i or
// PYTHONINSPECT asks for it.
func pymain_repl(ts *ThreadState, config *PyConfig, exitcode *int) {
	/* Check this environment variable at the end, to give programs the
	   opportunity to set it from Python. */
	// orochi: a program changes the environment that the run reads only
	// when it is the process's (config's Environ is nil).
	if config.Inspect == 0 && _Py_GetEnv(config.Environ, config.UseEnvironment, "PYTHONINSPECT") != "" {
		pymain_set_inspect(ts, config, 1)
	}

	if !(config.Inspect != 0 && stdin_is_interactive(config) && config_run_code(config)) {
		return
	}

	pymain_set_inspect(ts, config, 0)
	if pymain_run_interactive_hook(ts, exitcode) != 0 {
		return
	}

	*exitcode = _pymain_run_repl(ts, config, 1)
}

// pymain_run_python runs what the command line asks for (a command, a
// module, a file or the standard input), then the interactive loop if
// asked for, and stores the exit status in *exitcode.
func pymain_run_python(ts *ThreadState, exitcode *int) {
	setRunningMain := false
	var main_importer_path Value
	interp := ts.interp
	/* pymain_repl() and pymain_run_stdin() modify the config */
	config := _PyInterpreterState_GetConfig(interp)
	var path0 Value
	var res int

	/* ensure path config is written into global variables */
	status := _PyPathConfig_UpdateGlobal(config)
	if _PyStatus_EXCEPTION(status) {
		_PyErr_SetFromPyStatus(ts, status)
		goto error
	}

	// XXX Calculate config->sys_path_0 in getpath.py.
	// The tricky part is that we can't check the path importers yet
	// at that point.
	// assert(config->sys_path_0 == NULL);

	// orochi: the entry script of the program of an orochi-compile binary
	// is a file of the program's importer, whose path hook would take it
	// for a directory of the program (AOTMain).
	if config.RunFilename != nil && config.EmbeddedProgram == nil {
		/* If filename is a package (ex: directory or ZIP file) which contains
		   __main__.py, main_importer_path is set to filename and will be
		   prepended to sys.path.

		   Otherwise, main_importer_path is left unchanged. */
		if pymain_get_importer(ts, *config.RunFilename, &main_importer_path,
			exitcode) != 0 {
			return
		}
	}

	// import readline and rlcompleter before script dir is added to sys.path
	if pymain_import_readline(ts, config) < 0 {
		goto error
	}

	if !main_importer_path.IsNULL() {
		path0 = main_importer_path
	} else if config.EmbeddedProgram != nil {
		// orochi: the program's root, at the executable's path, as a
		// zipapp's archive is main_importer_path (AOTMain).
		path0 = PyUnicode_FromString(config.EmbeddedProgramRoot)
	} else if config.SafePath == 0 {
		res = _PyPathConfig_ComputeSysPath0(config.runtime, config.Argv, &path0)
		if res < 0 {
			goto error
		} else if res == 0 {
			path0 = NULL
		}
	}
	// XXX Apply config->sys_path_0 in init_interp_main().  We have
	// to be sure to get readline/rlcompleter imported at the correct time.
	if !path0.IsNULL() {
		wstr := PyUnicode_AsUTF8(asStr(path0)) // PyUnicode_AsWideCharString(path0, NULL)
		config.SysPath0 = &wstr                // _PyMem_RawWcsdup(wstr)
		// orochi: the copy of sys_path_0 that
		// _PyModule_IsPossiblyShadowing (moduleobject.go) reads.
		interp.config.sysPath0 = wstr
		interp.config.haveSysPath0 = true
		res = pymain_sys_path_add_path0(ts, interp, path0)
		if res < 0 {
			goto error
		}
	}

	pymain_header(ts, config)

	// CPython ignores the result here: Py_Main() is the process's one
	// program, so the failure cases do not occur. orochi's helper returns
	// one for its embedders; reaching it here would be the same impossible
	// reentry, while setRunningMain must still scope SetNotRunningMain.
	_ = _PyInterpreterState_SetRunningMain(ts, interp)
	setRunningMain = true
	// assert(!PyErr_Occurred());

	if pymain_check_signals(ts) < 0 {
		goto error
	}

	if program := ts.interp.runtime.aotProgram; program != nil && program.helper == mpSpawn && program.Module == "" &&
		embeddedProgramSpawnSource(ts, config) < 0 {
		goto error
	}

	if r := interp.runtime.aotRecorder; r != nil {
		r.install(ts)
	}

	if config.RunCommand != nil {
		*exitcode = pymain_run_command(ts, *config.RunCommand)
	} else if config.RunModule != nil {
		*exitcode = pymain_run_module(ts, *config.RunModule, 1)
	} else if !main_importer_path.IsNULL() {
		*exitcode = pymain_run_module(ts, "__main__", 0)
	} else if config.EmbeddedProgram != nil {
		// orochi: the entry script of an orochi-compile binary (AOTMain).
		*exitcode = pymain_run_embedded_program(ts, config)
	} else if config.RunFilename != nil {
		*exitcode = pymain_run_file(ts, config)
	} else {
		*exitcode = pymain_run_stdin(ts, config)
	}

	if pymain_check_signals(ts) < 0 {
		goto error
	}

	pymain_repl(ts, config, exitcode)
	goto done

error:
	*exitcode = pymain_exit_err_print(ts)

done:
	if setRunningMain {
		_PyInterpreterState_SetNotRunningMain(interp)
	}
}

/* --- pymain_main() ---------------------------------------------- */

// pymain_free frees what the finalization leaves.
// orochi: _PyPathConfig_ClearGlobal and _Py_ClearArgcArgv have nothing to
// free: the state of a run is garbage once it is over.
func pymain_free(runtime *_PyRuntimeState) {
	_PyImport_Fini2()

	/* Free global variables which cannot be freed in Py_Finalize():
	   configuration options set before Py_Initialize() which should
	   remain valid after Py_Finalize(), since
	   Py_Initialize()-Py_Finalize() can be called multiple times. */
	_PyRuntime_Finalize()
}

// STATUS_CONTROL_C_EXIT is the status of a Windows process ended by
// Ctrl-C: the NTSTATUS 0xC000013A, which exit_sigint returns as an int.
const STATUS_CONTROL_C_EXIT = -0x3FFFFEC6 // (int)0xC000013A

// exit_sigint returns the exit status of a program that a
// KeyboardInterrupt ended.
// orochi: CPython kills itself with SIGINT (on POSIX), so that a calling
// process such as a shell knows about the ^C; the run is in-process (see
// the top of the file), so it returns the status that a shell shows for a
// process killed by SIGINT.
func exit_sigint() int {
	/* bpo-1054041: We need to exit via the
	 * SIG_DFL handler for SIGINT if KeyboardInterrupt went unhandled.
	 * If we don't, a calling process such as a shell may not know
	 * about the user's ^C.  https://www.cons.org/cracauer/sigint.html */
	if MS_WINDOWS {
		/* cmd.exe detects this, prints ^C, and offers to terminate. */
		/* https://msdn.microsoft.com/en-us/library/cc704588.aspx */
		return STATUS_CONTROL_C_EXIT
	}
	return int(syscall.SIGINT) + 128
}

// pymain_exit_error ends a run whose initialization failed with status,
// and returns the exit status (see Py_ExitStatusException).
func pymain_exit_error(runtime *_PyRuntimeState, status PyStatus) int {
	if _PyStatus_IS_EXIT(status) {
		/* If it's an error rather than a regular exit, leave Python runtime
		   alive: Py_ExitStatusException() uses the current exception and use
		   sys.stdout in this case. */
		pymain_free(runtime)
	}
	return Py_ExitStatusException(runtime, status)
}

// Py_RunMain runs what the command line of the configuration of the
// interpreter of ts asks for (Py_InitializeFromConfig started it),
// finalizes the run, and returns the exit status.
// orochi: CPython runs the current interpreter, and exits the process
// in Py_Exit (see the top of the file).
func Py_RunMain(ts *ThreadState) int {
	runtime := ts.interp.config.runtime
	lastRunMainSigint.Store(false)
	return runUnwindingExit(runtime, func() int {
		exitcode := 0

		runtime.unhandledKeyboardInterrupt.Store(0)

		pymain_run_python(ts, &exitcode)

		if Py_FinalizeEx(ts) < 0 {
			/* Value unlikely to be confused with a non-error exit status or
			   other special meaning */
			exitcode = 120
		}

		pymain_free(runtime)

		if runtime.unhandledKeyboardInterrupt.Load() != 0 {
			lastRunMainSigint.Store(true)
			exitcode = exit_sigint()
		}

		return exitcode
	})
}

// lastRunMainSigint records whether the last Py_RunMain of the process
// returned the status of exit_sigint (UnhandledKeyboardInterrupt).
var lastRunMainSigint atomic.Bool

// UnhandledKeyboardInterrupt reports whether the last run of Py_RunMain in
// the process (Py_Main, Py_BytesMain and the others) returned the status
// of exit_sigint: a KeyboardInterrupt ended the program. CPython's python3
// then kills itself by SIGINT, as the orochi command does with ExitSigint.
func UnhandledKeyboardInterrupt() bool {
	return lastRunMainSigint.Load()
}

// pymain_main runs the python command with the command line args, and
// returns the exit status.
// orochi: it makes the run's runtime state, with the standard streams
// stdin, stdout and stderr (nil: an invalid file descriptor) and the
// environment environ (nil: the process's); see the top of
// pylifecycle.go.
func pymain_main(args *_PyArgv, stdin io.Reader, stdout, stderr io.Writer, environ []string) int {
	return pymainMainEmbedded(args, stdin, stdout, stderr, environ, nil, "", nil)
}

// pymainMainEmbedded is pymain_main with the embedded standard library of
// a single-binary command, and the program of an orochi-compile binary
// (nil for the command: AOTMain).
func pymainMainEmbedded(args *_PyArgv, stdin io.Reader, stdout, stderr io.Writer, environ []string, embeddedStdlib fs.FS, cacheDir string, program *aotProgram, extensions ...BuiltinModule) int {
	return pymainMainSetUp(nil, args, stdin, stdout, stderr, environ, embeddedStdlib, cacheDir, program, extensions...)
}

// pymainMainSetUp is pymainMainEmbedded with setUp, which sets more fields of
// the state of the run once it is initialized, or nil.
func pymainMainSetUp(setUp func(runtime *_PyRuntimeState), args *_PyArgv, stdin io.Reader, stdout, stderr io.Writer, environ []string, embeddedStdlib fs.FS, cacheDir string, program *aotProgram, extensions ...BuiltinModule) int {
	runtime := new(_PyRuntimeState)
	_PyRuntimeState_Init(runtime, stdin, stdout, stderr, environ)
	if setUp != nil {
		setUp(runtime)
	}
	runtime.embeddedStdlib = embeddedStdlib
	runtime.embeddedStdlibCacheDir = cacheDir
	runtime.isCommand = true
	runtime.aotProgram = program
	runtime.extensions = extensions
	return runUnwindingExit(runtime, func() int {
		tstate, status := pymain_init(runtime, args)
		if _PyStatus_IS_EXIT(status) {
			pymain_free(runtime)
			return status.Exitcode
		}
		if _PyStatus_EXCEPTION(status) {
			return pymain_exit_error(runtime, status)
		}

		return Py_RunMain(tstate)
	})
}

// runUnwindingExit returns f(), or the exit status of the Py_Exit that
// ended it: the C exit() that ends a run (see the top of pylifecycle.go).
func runUnwindingExit(runtime *_PyRuntimeState, f func() int) (status int) {
	runtime.exitUnwinds++
	defer func() {
		runtime.exitUnwinds--
		if r := recover(); r != nil {
			e, ok := r.(exitPanic)
			if !ok {
				// orochi: a crash of the program: report it as CPython's
				// fatal error or faulthandler would (see _Py_CrashHook).
				_Py_CrashHook(runtime, runtime.mainTstate, r)
				panic(r)
			}
			status = e.status
		}
	}()
	return f()
}

// Py_Main runs orochi as the python command does with the command line
// args (args[0] is the program name), wide strings, and the standard
// streams given, and returns the exit status (see Py_BytesMain).
func Py_Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	_args := _PyArgv{
		UseBytesArgv: 0,
		BytesArgv:    nil,
		WcharArgv:    args}
	return pymain_main(&_args, stdin, stdout, stderr, nil)
}

// Py_BytesMain runs orochi as the python command does with the command
// line args (args[0] is the program name) and the standard streams given,
// and returns the exit status.
// orochi: the run reads the process's environment; all that it prints
// goes to stdout and stderr (sys.stdout and sys.stderr write to them, and
// the usage texts and the fatal errors too), and it reads the standard
// input from stdin. A nil stream is a file descriptor that is not open:
// sys.stdin, sys.stdout or sys.stderr is None, and what goes to a nil
// stdout or stderr is lost.
func Py_BytesMain(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return py_BytesMain(args, stdin, stdout, stderr, nil)
}

// Py_BytesMainWithEmbeddedStdlib is Py_BytesMain for a single-binary
// command: library is used when the path configuration finds no real
// standard library, and cacheDir is its checked-hash bytecode cache.
// library must be part of the executable, as stdlib.FS is: the bytecode it
// carries is read as the frozen modules are, without the marshal verifier.
// extensions are extension modules of the executable, as those of
// AppendEmbeddedExtension are, for the interpreters of this run only.
func Py_BytesMainWithEmbeddedStdlib(args []string, stdin io.Reader, stdout, stderr io.Writer, library fs.FS, cacheDir string, extensions ...BuiltinModule) int {
	_args := _PyArgv{
		UseBytesArgv: 1,
		BytesArgv:    args,
		WcharArgv:    nil}
	return pymainMainEmbedded(&_args, stdin, stdout, stderr, nil, library, cacheDir, nil, extensions...)
}

// py_BytesMain is Py_BytesMain with the environment environ (nil: the
// process's), in the form of os.Environ().
func py_BytesMain(args []string, stdin io.Reader, stdout, stderr io.Writer, environ []string) int {
	_args := _PyArgv{
		UseBytesArgv: 1,
		BytesArgv:    args,
		WcharArgv:    nil}
	return pymain_main(&_args, stdin, stdout, stderr, environ)
}

/* --- Python/pythonrun.c ----------------------------------------- */

// _PyCompilerFlags_INIT returns the initial compiler flags
// (Include/cpython/compile.h): no flags, feature version
// PY_MINOR_VERSION.
func _PyCompilerFlags_INIT() PyCompilerFlags {
	return PyCompilerFlags{CfFlags: 0, CfFeatureVersion: parser.PY_MINOR_VERSION}
}

// cStdin returns the C stream stdin of runtime: a reader of the run's
// standard input with a buffer of its own, made when it is first needed,
// which every reader of C's stdin shares, as they share the buffer of the
// FILE. The tokenizer's file input reads lines from it, so what one
// statement of the interactive loop reads ahead stays for the next, and
// sys.stdin, which reads the standard input itself, does not see it, as
// in CPython, where sys.stdin reads file descriptor 0.
// orochi: the buffer holds cStdinBufsiz bytes, where C's holds
// st_blksize bytes (on macOS 16384 for a pipe, 4096 for a file), so that
// the tokenizer, which buffers its file in tokenizer.BUFSIZ bytes, reads
// through it (bufio.NewReaderSize returns a *bufio.Reader that is large
// enough). A stdin that is not open (nil) reads as an empty file.
func cStdin(runtime *_PyRuntimeState) *bufio.Reader {
	if r := runtime.cstdin.Load(); r != nil {
		return r
	}
	// orochi: the interpreters of the run share the stream, and those
	// with GILs of their own come here at once.
	runtime.stdinLock.Lock()
	defer runtime.stdinLock.Unlock()
	if runtime.cstdin.Load() == nil {
		var r io.Reader = strings.NewReader("")
		if readerOrNil(runtime.stdin) != nil {
			r = cStdioReader(runtime, runtime.stdin)
		}
		runtime.cstdin.Store(bufio.NewReaderSize(r, cStdinBufsiz))
	}
	return runtime.cstdin.Load()
}

// cStdinBufsiz is the size of the buffer of C's stdin (cStdin).
const cStdinBufsiz = 8192

// isCStdin reports whether fp is C's stdin (cStdin) of the run of ts: C's
// fp == stdin.
func isCStdin(ts *ThreadState, fp any) bool {
	runtime := ts.interp.config.runtime
	if runtime == nil {
		return false
	}
	cstdin := runtime.cstdin.Load()
	return cstdin != nil && fp == any(cstdin)
}

// cStreamFile returns the file that the C stream fp reads: the run's
// standard input for C's stdin, fp itself for others. isatty(fileno(fp))
// is stdioIsatty(cStreamFile(ts, fp)).
func cStreamFile(ts *ThreadState, fp any) any {
	if isCStdin(ts, fp) {
		return ts.interp.config.runtime.stdin
	}
	return fp
}

// _PyRun_AnyFile runs the file fp, named filename (NULL: "???"), in the
// interactive loop when it is interactive (_Py_FdIsInteractive), else as
// the __main__ module; with closeit it closes fp. It returns the result,
// or NULL when the code raised an exception; the caller prints it.
func _PyRun_AnyFile(ts *ThreadState, fp io.Reader, filename Value, closeit int,
	flags *PyCompilerFlags) Value {
	if filename.IsNULL() {
		filename = PyUnicode_FromString("???")
		if filename.IsNULL() {
			return NULL
		}
	}

	var result Value
	if _Py_FdIsInteractive(ts, fp, filename) != 0 {
		result = _PyRun_InteractiveLoop(ts, fp, filename, flags)
		if closeit != 0 {
			if c, ok := fp.(io.Closer); ok { // fclose(fp)
				c.Close()
			}
		}
	} else {
		result = _PyRun_SimpleFile(ts, fp, filename, closeit != 0, flags)
	}

	return result
}

// PyRun_AnyFileExFlags is _PyRun_AnyFile with filename bytes of the file
// system's encoding ("" for NULL), printing the exception that ends it.
func PyRun_AnyFileExFlags(ts *ThreadState, fp io.Reader, filename string, closeit int,
	flags *PyCompilerFlags) int {
	var filename_obj Value
	if filename != "" {
		filename_obj = PyUnicode_DecodeFSDefault(ts, filename)
		if filename_obj.IsNULL() {
			PyErr_Print(ts)
			return -1
		}
	}
	result := _PyRun_AnyFile(ts, fp, filename_obj, closeit, flags)
	if result.IsNULL() {
		PyErr_Print(ts)
		return -1
	}
	return 0
}

/* --- Python/fileutils.c ----------------------------------------- */

// Py_fopen opens the file path (str or bytes, or an os.PathLike) with
// mode, as C's fopen does, and returns it, or nil with OSError raised and
// the errno that fopen set.
// orochi: C's errno is the second result. The file is opened with
// os.OpenFile, which retries on EINTR (without calling the signal
// handlers) and makes the descriptor non-inheritable (set_inheritable), or
// as os.open does in a Run that can be cancelled (fopen_file); the modes are
// those of fopen: "r", "w", "a", with "+" and "b".
func Py_fopen(ts *ThreadState, path Value, mode string) (*os.File, int) {
	if PySys_Audit(ts, "open", path, PyUnicode_FromString(mode), MakeInt(0)) < 0 {
		return nil, 0
	}

	var f *os.File
	var saved_errno int
	var bytes Value
	if PyUnicode_FSConverter(ts, path, &bytes) == 0 {
		return nil, 0
	}
	path_bytes := PyBytes_AS_STRING(bytes)

	var flag int
	switch strings.ReplaceAll(mode, "b", "") {
	case "r":
		flag = os.O_RDONLY
	case "r+":
		flag = os.O_RDWR
	case "w":
		flag = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	case "w+":
		flag = os.O_RDWR | os.O_CREATE | os.O_TRUNC
	case "a":
		flag = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	case "a+":
		flag = os.O_RDWR | os.O_CREATE | os.O_APPEND
	default:
		saved_errno = int(syscall.EINVAL)
	}
	if saved_errno == 0 {
		var err error
		// orochi: with the GIL released; in a sandbox a Read entry, or a
		// Write entry for the modes that write (sandbox.go).
		f, err = fopen_file(ts, path_bytes, flag)
		if err != nil {
			if errno, ok := sandboxErrno(err); ok {
				PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, errno, path)
				return nil, errno &^ sandboxErrnoFlag
			}
			f = nil
			var errno syscall.Errno
			if errors.As(err, &errno) {
				saved_errno = int(errno)
			} else {
				saved_errno = int(syscall.EINVAL)
			}
		}
	}

	if f == nil {
		PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, saved_errno, path)
		return nil, saved_errno
	}

	return f, 0
}
