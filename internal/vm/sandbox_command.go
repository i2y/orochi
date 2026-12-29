// The start of the orochi command under a sandbox (orochi --allow-read and
// its other flags; the package command). CPython has nothing like it.
//
// The sandbox must be there before the first Python code that is not orochi's
// own: the site module runs the lines of the .pth files of installed
// packages, which is where the malicious releases of packages put their code.
// So what the program needs without asking (its own modules, the installed
// packages) is found first, by Py_CommandPaths, which makes the core of an
// interpreter, runs the calculation of the paths in it (getpath, orochi's own
// code) and nothing else, and is given up. The command then confines its
// process and starts again with Py_BytesMainInSandbox.

package vm

import (
	"io"
	"io/fs"
	"strconv"
)

// CommandPaths is what a command line of the orochi command says of the files
// that its program needs.
type CommandPaths struct {
	// Executable is sys.executable.
	Executable string
	// SearchPath is sys.path as it is before the site module, without the
	// directory of the program. The entries of PYTHONPATH, which are at its
	// start, are in PythonPath too.
	SearchPath []string
	PythonPath []string
	// Prefixes are sys.prefix and sys.exec_prefix, below which are the
	// installed packages, in the directory SitePackages; BasePrefixes are
	// those of the interpreter that a virtual environment is made of.
	Prefixes     []string
	BasePrefixes []string
	SitePackages string
	// Site says that the site module is imported, and UserSite that it may
	// add the packages of the user.
	Site     bool
	UserSite bool
	// Script is the file that the command line names, and Module the module
	// (-m), or "".
	Script string
	Module string
	// Args are the arguments of the program, sys.argv without its first item.
	Args []string
	// Program is the first entry of sys.path, the directory of the program,
	// where HasProgram is set; "" is the working directory. It is the
	// Script itself when that is a directory.
	Program    string
	HasProgram bool
	// Startup is the file of $PYTHONSTARTUP, when the prompt is to run it.
	Startup string
}

// SitePackages is CommandPaths.SitePackages.
var SitePackages = "lib/python" + strconv.Itoa(PY_MAJOR_VERSION) + "." + strconv.Itoa(PY_MINOR_VERSION) + "/site-packages"

// Py_CommandPaths returns the CommandPaths of the command line args, and
// nil and the exit status when the command line ends the command (--version,
// or an option that does not exist): it has written what there is to say.
// It runs no code but orochi's own.
func Py_CommandPaths(args []string, stdin io.Reader, stdout, stderr io.Writer, library fs.FS, cacheDir string) (paths *CommandPaths, status int) {
	runtime := new(_PyRuntimeState)
	_PyRuntimeState_Init(runtime, stdin, stdout, stderr, nil)
	runtime.embeddedStdlib = library
	runtime.embeddedStdlibCacheDir = cacheDir
	runtime.isCommand = true
	runtime.pathsOnly = true
	status = runUnwindingExit(runtime, func() int {
		ts, status := pymain_init(runtime, &_PyArgv{UseBytesArgv: 1, BytesArgv: args})
		if _PyStatus_IS_EXIT(status) {
			return status.Exitcode
		}
		if _PyStatus_EXCEPTION(status) {
			return pymain_exit_error(runtime, status)
		}
		config := &ts.interp.config.PyConfig
		if status := _PyConfig_InitImportConfig(ts, config); _PyStatus_EXCEPTION(status) {
			return pymain_exit_error(runtime, status)
		}
		paths = commandPaths(runtime, config)
		return 0
	})
	return paths, status
}

// commandPaths is the CommandPaths of config, whose paths are calculated.
func commandPaths(runtime *_PyRuntimeState, config *PyConfig) *CommandPaths {
	// The configuration has decoded names; files have the bytes.
	encode := func(s *string) string {
		if s == nil {
			return ""
		}
		if b := Py_EncodeLocale(runtime, *s, nil); b != nil {
			return *b
		}
		return *s
	}
	p := &CommandPaths{
		Executable:   encode(config.Executable),
		Prefixes:     []string{encode(config.Prefix), encode(config.ExecPrefix)},
		BasePrefixes: []string{encode(config.BasePrefix), encode(config.BaseExecPrefix)},
		SitePackages: SitePackages,
		Site:         config.SiteImport != 0,
		UserSite:     config.UserSiteDirectory != 0,
		Script:       encode(config.RunFilename),
		Module:       encode(config.RunModule),
	}
	for i := range config.ModuleSearchPaths {
		p.SearchPath = append(p.SearchPath, encode(&config.ModuleSearchPaths[i]))
	}
	for i := range config.Argv {
		if i > 0 {
			p.Args = append(p.Args, encode(&config.Argv[i]))
		}
	}
	if env := encode(config.PythonpathEnv); env != "" {
		p.PythonPath = splitSearchPath(env)
	}
	if config.SafePath == 0 {
		var path0 Value
		if _PyPathConfig_ComputeSysPath0(runtime, config.Argv, &path0) > 0 {
			dir := PyUnicode_AsUTF8(asStr(path0))
			p.Program, p.HasProgram = encode(&dir), true
		}
	}
	if !config_run_code(config) && config.UseEnvironment != 0 && stdin_is_interactive(config) {
		p.Startup = _Py_GetEnv(config.Environ, config.UseEnvironment, "PYTHONSTARTUP")
	}
	return p
}

// splitSearchPath splits the value of PYTHONPATH.
func splitSearchPath(s string) []string {
	var out []string
	for start, i := 0, 0; i <= len(s); i++ {
		if i == len(s) || rune(s[i]) == DELIM {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}

// Py_BytesMainInSandbox is Py_BytesMainWithEmbeddedStdlib with the sandbox sb,
// which holds from the first Python code of the interpreter on. origArgs is
// the command line that the user gave (sys.orig_argv). sb must not be nil.
func Py_BytesMainInSandbox(sb *Sandbox, args, origArgs []string, stdin io.Reader, stdout, stderr io.Writer, library fs.FS, cacheDir string, extensions ...BuiltinModule) int {
	setUp := func(runtime *_PyRuntimeState) {
		runtime.commandSandbox = sb
		runtime.commandOrigArgv = origArgs
	}
	return pymainMainSetUp(setUp, &_PyArgv{UseBytesArgv: 1, BytesArgv: args}, stdin, stdout, stderr, nil, library, cacheDir, nil, extensions...)
}
