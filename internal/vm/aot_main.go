// The run of the program of a binary that cmd/orochi-compile or orochi.bundle
// built (AOTProgram). orochi: none of this is CPython's. The binary runs its
// entry script as the orochi command runs a script (python app.py), and shows
// the program's files as CPython shows the files of a zipapp (python
// app.pyz):
//   - sys.argv is the binary's command line, not parsed for options (the
//     configuration's parse_argv is 0), but for sys.argv[0], which is the
//     path that the binary was run by, as a zipapp's is the path of the
//     archive that the kernel gives the interpreter of its #! line: the
//     command line's first argument when it has a separator (./app), and
//     the file that a search of PATH finds when it has none and the shell
//     found the binary on PATH (app). sys.orig_argv is the command line.
//   - The program's root, the directory of its entry script, is at the
//     path of the executable, sys.argv[0] made absolute as CPython makes a
//     zipapp's path absolute (_Py_abspath, without normalizing it:
//     /cwd/./app), or os.Executable when sys.argv[0] is not the executable
//     (a name that another program gave it). The importer of the program's
//     files (installEmbeddedProgram, embedded_stdlib.go) serves the module
//     pkg.mod at <root>/pkg/mod.py, as zipimport serves a zipapp's at
//     <archive>/pkg/mod.py. sys.path[0] is the root, as it is a zipapp's
//     archive, also in safe-path mode.
//   - The entry script runs as the __main__ module, as a script on disk
//     does (_PyRun_SimpleFile): __file__ is its path at the root
//     while it runs, __cached__ is not set, __spec__ is None, and its
//     __loader__ is an _EmbeddedFileLoader, which reads its source from
//     the program's files as a SourceFileLoader reads a script's from
//     disk. Its code is compiled with the file's path at the root as
//     co_filename, as the importer compiles the modules' code, so that
//     the compiled functions of the program bind to it (aotBind).
//   - sys.executable is the binary, and multiprocessing starts its helper
//     processes with sys.executable and the options and the -c command of an
//     interpreter. The binary runs those command lines, and no others, as
//     the orochi command does (multiprocessingHelper): a process that the
//     spawn method starts runs the program's entry script again as the
//     module __mp_main__, from the program's files (embeddedProgramOpenCode),
//     and then its task.
//   - A program that starts sys.executable again with the path of its entry
//     script ([sys.executable, __file__, ...]) gets the sys.argv that the
//     orochi command gives it, as does one that starts it with its own
//     command line ([sys.executable, *sys.argv]). One that starts it as an
//     interpreter (-c, -m), or as it was started itself, would run its main
//     program without end: such a process ends with a message (aotSelfStart,
//     aot_selfstart.go).
//
// A binary of orochi.bundle may run a module in place of a script, as the
// orochi command does with -m, and may have arguments of its own, which are in
// front of the command line's in sys.argv.

package vm

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// An AOTProgram is the program of a binary.
type AOTProgram struct {
	// Files are the program's files, rooted at the directory of its entry
	// script.
	Files fs.FS

	// Entry is the slash-separated path in Files of the entry script, or of
	// the file of Module.
	Entry string

	// Module is the module that runs as __main__, as with the option -m, or ""
	// for the script Entry.
	Module string

	// Args are the arguments in front of those of the command line.
	Args []string

	// Packages are the directories in Files that hold packages, as
	// site-packages does, for sys.path (PyConfig.EmbeddedProgramPackages).
	Packages []string
}

// An aotProgram is the program of a run.
type aotProgram struct {
	AOTProgram

	// root is the path at which the run shows files: the executable's.
	root string

	// temp is AOTRoot.Temp.
	temp string

	// argv is the command line of the run, sys.orig_argv, which is
	// sys.argv but for argv[0], the path of the executable
	// (aotProgramPath).
	argv []string

	// helper says that the run is a helper process of multiprocessing,
	// whose command line is an interpreter's.
	helper mpHelper
}

// An mpHelper is a kind of helper process of multiprocessing.
type mpHelper int

const (
	mpNone            mpHelper = iota // no helper process: the program's run
	mpSpawn                           // a process of the spawn method (multiprocessing/spawn.py)
	mpResourceTracker                 // multiprocessing/resource_tracker.py
	mpForkserver                      // the server of the forkserver method (multiprocessing/forkserver.py)
)

// multiprocessingHelper returns the kind of the helper process of
// multiprocessing that args, a command line, starts: the executable, the
// options of subprocess._args_from_interpreter_flags, -c and the command
// that multiprocessing writes. The arguments of its call must be the numbers
// that it writes (file descriptors, handles, process ids), so that the
// command line of a binary cannot make it run other Python code.
func multiprocessingHelper(args []string) mpHelper {
	i := skipInterpreterOptions(args, "OdBSvbqIEsP")
	if i+1 >= len(args) || args[i] != "-c" {
		return mpNone
	}
	command, rest := args[i+1], args[i+2:]
	if call, ok := strings.CutPrefix(command, "from multiprocessing.spawn import spawn_main; spawn_main("); ok {
		call, ok = strings.CutSuffix(call, ")")
		if !ok || len(rest) != 1 || rest[0] != "--multiprocessing-fork" {
			return mpNone
		}
		for arg := range strings.SplitSeq(call, ", ") {
			name, value, _ := strings.Cut(arg, "=")
			switch name {
			case "tracker_fd", "pipe_handle", "parent_pid":
			default:
				return mpNone
			}
			if value != "None" && !isDecimal(value) {
				return mpNone
			}
		}
		return mpSpawn
	}
	if call, ok := strings.CutPrefix(command, "from multiprocessing.resource_tracker import main;main("); ok {
		if fd, ok := strings.CutSuffix(call, ")"); ok && isDecimal(fd) && len(rest) == 0 {
			return mpResourceTracker
		}
		return mpNone
	}
	if strings.HasPrefix(command, "import sys; from multiprocessing.forkserver import main; main(") {
		return mpForkserver
	}
	return mpNone
}

// skipInterpreterOptions returns the index in args, a command line, of the
// first argument that is not an option of the interpreter: one or more of
// the letters flags, -W with its value attached, or -X and its value.
func skipInterpreterOptions(args []string, flags string) int {
	i := 1
	for ; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "-X":
			i++
		case strings.HasPrefix(arg, "-W"):
		case len(arg) > 1 && arg[0] == '-' && strings.Trim(arg[1:], flags) == "":
		default:
			return i
		}
	}
	return i
}

// frozenHelperArgs returns the command line of an interpreter for args, the
// command line that multiprocessing writes for a process of the spawn method
// when the program has set sys.frozen (spawn.get_command_line): the
// executable, --multiprocessing-fork and the arguments of spawn_main. A
// frozen program must call multiprocessing.freeze_support, which runs the
// process, before it starts one. A binary does it for the program, which
// otherwise starts processes without end. It returns args when they are no
// such command line.
func frozenHelperArgs(args []string) []string {
	if len(args) < 3 || args[1] != "--multiprocessing-fork" {
		return args
	}
	spawn := []string{args[0], "-c",
		"from multiprocessing.spawn import spawn_main; spawn_main(" + strings.Join(args[2:], ", ") + ")", args[1]}
	if multiprocessingHelper(spawn) != mpSpawn {
		return args
	}
	return spawn
}

// isDecimal reports whether s is a string of decimal digits.
func isDecimal(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// AOTMain runs the script entry of the files program as the program of a binary
// (AOTProgram.Main).
func AOTMain(args []string, stdin io.Reader, stdout, stderr io.Writer, library fs.FS, cacheDir string, program fs.FS, entry string, packages []string, extensions ...BuiltinModule) int {
	p := &AOTProgram{Files: program, Entry: entry, Packages: packages}
	return p.Main(args, stdin, stdout, stderr, library, cacheDir, extensions...)
}

// Main runs the program of a binary, as the orochi command runs a script or a
// module with Py_BytesMainWithEmbeddedStdlib, and returns the exit status. args
// is the binary's command line, which is sys.argv: it is not parsed for the
// command's options. library, cacheDir and extensions are as for
// Py_BytesMainWithEmbeddedStdlib. See the top of the file for how the run shows
// the files.
func (p *AOTProgram) Main(args []string, stdin io.Reader, stdout, stderr io.Writer, library fs.FS, cacheDir string, extensions ...BuiltinModule) int {
	root := AOTProgramRoot(args)
	if message := AOTRefuses(args); message != "" {
		if stderr != nil {
			io.WriteString(stderr, root.Argv0+": "+message+"\n")
		}
		return 1
	}
	return p.MainInSandbox(nil, root, args, stdin, stdout, stderr, library, cacheDir, extensions...)
}

// AOTRefuses returns the message with which a binary with the command line args
// ends in place of running its program, or "" when it runs it.
func AOTRefuses(args []string) string {
	args = frozenHelperArgs(args)
	switch multiprocessingHelper(args) {
	case mpForkserver:
		// The server forks a process for each task: os.fork is missing.
		return "the forkserver start method of multiprocessing needs os.fork, which orochi does not have: use the spawn start method"
	case mpNone:
		return aotSelfStart(args)
	}
	return ""
}

// AOTHelperFiles returns the descriptors, besides the standard streams, that a
// binary with the command line args was started with when it is a helper process
// of multiprocessing: the pipes and what else the program that started it has
// given it, by numbers that it writes into the pipe.
func AOTHelperFiles(args []string) []int {
	if multiprocessingHelper(frozenHelperArgs(args)) == mpNone {
		return nil
	}
	last := 4096 // for a process that is confined already, and may not list them
	if dir, err := os.Open("/dev/fd"); err == nil {
		names, _ := dir.Readdirnames(-1)
		dir.Close()
		for _, name := range names {
			if fd, err := strconv.Atoi(name); err == nil {
				last = max(last, fd)
			}
		}
	}
	var fds []int
	for fd := 3; fd <= last; fd++ {
		// Those that this process opened itself are closed on exec.
		if fdInherits(fd) {
			fds = append(fds, fd)
		}
	}
	return fds
}

// MainInSandbox is Main for a process that confined itself for the
// program (package progsandbox), whose sandbox is sb, or nil for none: the
// process that started it has called AOTRefuses and AOTProgramRoot, as this
// one may not look for the answers.
func (p *AOTProgram) MainInSandbox(sb *Sandbox, at AOTRoot, args []string, stdin io.Reader, stdout, stderr io.Writer, library fs.FS, cacheDir string, extensions ...BuiltinModule) int {
	args = frozenHelperArgs(args)
	helper := multiprocessingHelper(args)
	_args := _PyArgv{
		UseBytesArgv: 1,
		BytesArgv:    p.argv(at, args, helper),
		WcharArgv:    nil}
	setUp := func(runtime *_PyRuntimeState) { runtime.commandSandbox = sb }
	return pymainMainSetUp(setUp, &_args, stdin, stdout, stderr, nil, library, cacheDir, &aotProgram{
		AOTProgram: *p,
		root:       at.Path,
		temp:       at.Temp,
		argv:       slices.Clone(args),
		helper:     helper,
	}, extensions...)
}

// argv returns sys.argv for the command line args, or the command line that
// the interpreter parses for a helper process of multiprocessing.
func (p *AOTProgram) argv(at AOTRoot, args []string, helper mpHelper) []string {
	argv := slices.Clone(args)
	if len(argv) == 0 && len(p.Args) != 0 {
		argv = []string{""}
	}
	if len(argv) == 0 {
		return argv
	}
	argv[0] = at.Argv0
	if helper != mpNone {
		return argv
	}
	if at.Again || len(argv) > 1 && filepath.Clean(argv[1]) == joinEmbeddedProgramPath(filepath.Clean(at.Path), p.Entry) {
		// [sys.executable, __file__, ...]: no file on disk has this path, as
		// the root is the executable.
		argv = slices.Delete(argv, 1, 2)
	} else {
		argv = slices.Insert(argv, 1, p.Args...)
	}
	if p.Module != "" {
		// runpy sets it to the path of the module's file.
		argv[0] = "-m"
	}
	return argv
}

// An AOTRoot says where the files of a binary's program are.
type AOTRoot struct {
	Argv0 string // sys.argv[0] of the run
	Path  string // the program's root
	Temp  string // where the interpreter can make the files of unlinkedFile, or ""

	// Again says that a process of the program started this one with
	// [sys.executable, *sys.argv]: the second argument is the executable too,
	// where the command line of an interpreter has the script.
	Again bool
}

// AOTProgramRoot returns the AOTRoot of the command line args.
func AOTProgramRoot(args []string) AOTRoot {
	argv0, root := aotProgramPath(args)
	return AOTRoot{Argv0: argv0, Path: root, Again: len(args) > 1 && startedAgain(args[1], root)}
}

// AOTTempFiles is a regular expression for the paths of the files that a run
// whose AOTRoot.Temp is dir makes in it, and removes at once.
func AOTTempFiles(dir string) string {
	return "^" + regexp.QuoteMeta(dir+"/") + strings.ReplaceAll(programTempName, "*", "[0-9]+") + "$"
}

// aotProgramPath returns sys.argv[0] of the run of the command line args,
// and the program's root: the path that the binary was run by and its
// absolute path, or args[0] and os.Executable when that path is not the
// executable's. See the top of the file.
func aotProgramPath(args []string) (argv0, root string) {
	exe, exeErr := os.Executable()
	if len(args) == 0 || args[0] == "" {
		return "", exe
	}
	argv0 = args[0]
	path := ""
	if strings.ContainsAny(argv0, "/"+string(os.PathSeparator)) {
		path = argv0
	} else if found, err := exec.LookPath(argv0); err == nil {
		path = found
	}
	if path != "" && (exeErr != nil || sameFile(path, exe)) {
		if abs, ok := _Py_abspath(nil, path); ok {
			return path, abs
		}
	}
	if exeErr == nil && exe != "" {
		return argv0, exe
	}
	if abs, ok := _Py_abspath(nil, argv0); ok {
		return argv0, abs
	}
	return argv0, argv0
}

// sameFile reports whether the files a and b are one file.
func sameFile(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

// joinEmbeddedProgramPath returns the path at root of the file rel of the
// program (slash-separated), with the separator of the paths of the
// embedded importers (_embedded_sep, embedded_stdlib.py).
func joinEmbeddedProgramPath(root, rel string) string {
	sep := string(os.PathSeparator)
	rel = path.Clean(rel)
	if sep != "/" {
		rel = strings.ReplaceAll(rel, "/", sep)
	}
	if strings.HasSuffix(root, sep) {
		return root + rel
	}
	return root + sep + rel
}

// configureEmbeddedProgram sets config for the run of program: the
// command line is not parsed (sys.argv is all of it), and the run runs
// the entry script at the root, or the module. The root and the command line
// are decoded as the command line is (Py_DecodeLocale). The command line of a
// helper process of multiprocessing is parsed, and runs its -c command.
func configureEmbeddedProgram(config *PyConfig, program *aotProgram) {
	root := Py_DecodeLocale(config.runtime, program.root)
	config.EmbeddedProgram = program.Files
	config.EmbeddedProgramRoot = root
	config.EmbeddedProgramEntry = program.Entry
	config.EmbeddedProgramPackages = program.Packages
	config.programFiles = newProgramFiles(program.Files, program.root)
	config.programFiles.temp = program.temp
	if program.helper != mpNone {
		return
	}
	config.ParseArgv = 0
	_PyArgv_AsWstrList(config.runtime, &_PyArgv{UseBytesArgv: 1, BytesArgv: program.argv}, &config.OrigArgv)
	if program.Module != "" {
		module := program.Module
		config.RunModule = &module
		return
	}
	filename := joinEmbeddedProgramPath(root, program.Entry)
	config.RunFilename = &filename
}

// pymain_run_embedded_program runs the entry script of the program of a
// binary as the __main__ module, as pymain_run_file_obj
// runs a script, and returns the exit status.
func pymain_run_embedded_program(ts *ThreadState, config *PyConfig) int {
	filename := PyUnicode_FromString(*config.RunFilename)
	if filename.IsNULL() {
		return pymain_exit_err_print(ts)
	}
	program_name := PyUnicode_FromString(*config.ProgramName)
	if program_name.IsNULL() {
		return pymain_exit_err_print(ts)
	}
	if PySys_Audit(ts, "cpython.run_file", filename) < 0 {
		return pymain_exit_err_print(ts)
	}

	source, err := fs.ReadFile(config.EmbeddedProgram, config.EmbeddedProgramEntry)
	if err != nil {
		PySys_FormatStderr(ts, "%S: can't open file %R: [Errno %d] %s\n",
			program_name, filename, ENOENT, strerror(ENOENT))
		return 2
	}

	if pymain_check_signals(ts) < 0 {
		return pymain_exit_err_print(ts)
	}

	cf := _PyCompilerFlags_INIT()
	result := runEmbeddedProgramMain(ts, bytes.NewReader(source), filename, &cf)
	if result.IsNULL() {
		return pymain_exit_err_print(ts)
	}
	return 0
}

// runEmbeddedProgramMain runs the source fp of the entry script of the
// program, named filename, as the __main__ module, as _PyRun_SimpleFile
// runs a script's source: with the program's loader as
// __main__.__loader__. It returns the result of the module, or NULL when
// the code raised an exception; the caller prints it.
func runEmbeddedProgramMain(ts *ThreadState, fp io.Reader, filename Value, flags *PyCompilerFlags) Value {
	res := NULL
	setFileName := false
	var dict, v Value

	mainModule := PyImport_AddModuleRef(ts, "__main__")
	if mainModule.IsNULL() {
		return NULL
	}
	dict = PyModule_GetDict(ts, mainModule)

	hasFile := PyDict_ContainsString(ts, dict, "__file__")
	if hasFile < 0 {
		goto done
	}
	if hasFile == 0 {
		if PyDict_SetItemString(ts, dict, "__file__", filename) < 0 {
			writeStderr("python: failed to set __main__.__file__\n")
			goto done
		}
		setFileName = true
	}

	if embeddedProgramMainLoader(ts, dict, filename) < 0 {
		writeStderr("python: failed to set __main__.__loader__\n")
		goto done
	}
	v = _PyRun_File(ts, fp, filename, Py_file_input, dict, dict, false, flags)
	flush_io(ts)
	res = v

done:
	if setFileName {
		if PyDict_PopString(ts, dict, "__file__", nil) < 0 {
			writeStderr("python: failed to delete __main__.__file__\n")
			res = NULL
		}
	}
	return res
}

// embeddedProgramSource returns the contents of the file of the program of
// an orochi-compile binary at the path name, or false when name is no path
// of such a file.
func embeddedProgramSource(ts *ThreadState, name string) ([]byte, bool) {
	config := &ts.interp.config.PyConfig
	if config.EmbeddedProgram == nil {
		return nil, false
	}
	root := embeddedProgramRootIn(config, name)
	if root == "" || name == root {
		return nil, false
	}
	data, err := fs.ReadFile(config.EmbeddedProgram, filepath.ToSlash(name[len(root)+1:]))
	return data, err == nil
}

// embeddedProgramOpenCode returns a stream of the file of the program at
// path, a str, or NULL without an exception when there is none:
// PyFile_OpenCodeObject opens the program's files with it, so that
// runpy.run_path runs the entry script in a process that the spawn method
// of multiprocessing started.
func embeddedProgramOpenCode(ts *ThreadState, path Value) Value {
	name, ok := PyUnicode_AsGoString(path)
	if !ok {
		return NULL
	}
	data, ok := embeddedProgramSource(ts, name)
	if !ok {
		return NULL
	}
	bytesIO := PyImport_ImportModuleAttrString(ts, "_io", "BytesIO")
	if bytesIO.IsNULL() {
		return NULL
	}
	return PyObject_CallFunctionObjArgs(ts, bytesIO, PyBytes_FromString(string(data)))
}

// embeddedProgramSpawnSource lets linecache find the source of the entry
// script of the program in a process that the spawn method of
// multiprocessing started, for its tracebacks: there runpy.run_path runs
// the script, without a __loader__ that has the source. A module has one there
// too, as runpy.run_module runs it. It returns -1 with
// an exception set on error.
func embeddedProgramSpawnSource(ts *ThreadState, config *PyConfig) int {
	globals := PyDict_New()
	if globals.IsNULL() ||
		PyDict_SetItemString(ts, globals, "__name__", _Py_ID.__main__.value()) < 0 ||
		embeddedProgramMainLoader(ts, globals, PyUnicode_FromString(joinEmbeddedProgramPath(config.EmbeddedProgramRoot, config.EmbeddedProgramEntry))) < 0 {
		return -1
	}
	lazycache := PyImport_ImportModuleAttrString(ts, "linecache", "lazycache")
	if lazycache.IsNULL() {
		return -1
	}
	filename := joinEmbeddedProgramPath(filepath.Clean(config.EmbeddedProgramRoot), config.EmbeddedProgramEntry)
	if PyObject_CallFunctionObjArgs(ts, lazycache, PyUnicode_FromString(filename), globals).IsNULL() {
		return -1
	}
	return 0
}
