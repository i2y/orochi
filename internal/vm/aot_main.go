// The run of the program of a binary that cmd/orochi-compile built
// (AOTMain). orochi: none of this is CPython's. The binary runs its entry
// script as the orochi command runs a script (python app.py), and shows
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
//     does (_PyRun_SimpleFileObject): __file__ is its path at the root
//     while it runs, __cached__ is None and __spec__ is None, and its
//     __loader__ is an _EmbeddedFileLoader, which reads its source from
//     the program's files as a SourceFileLoader reads a script's from
//     disk. Its code is compiled with the file's path at the root as
//     co_filename, as the importer compiles the modules' code, so that
//     the compiled functions of the program bind to it (aotBind).

package vm

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
)

// An aotProgram is the program of the run of an orochi-compile binary.
type aotProgram struct {
	// files are the program's files, rooted at the directory of its entry
	// script.
	files fs.FS

	// entry is the slash-separated path in files of the entry script.
	entry string

	// root is the path at which the run shows files: the executable's.
	root string

	// argv is the command line of the run, sys.orig_argv, which is
	// sys.argv but for argv[0], the path of the executable
	// (aotProgramPath).
	argv []string
}

// AOTMain runs the program of a binary that orochi-compile built, as the
// orochi command runs its entry script with Py_BytesMainWithEmbeddedStdlib,
// and returns the exit status. args is the binary's command line, which is
// sys.argv: it is not parsed for the command's options. program holds the
// program's files, rooted at the directory of the entry script, and entry
// is the slash-separated path in program of the script. library and
// cacheDir are as for Py_BytesMainWithEmbeddedStdlib. See the top of the
// file for how the run shows the files.
func AOTMain(args []string, stdin io.Reader, stdout, stderr io.Writer, library fs.FS, cacheDir string, program fs.FS, entry string) int {
	argv0, root := aotProgramPath(args)
	argv := slices.Clone(args)
	if len(argv) > 0 {
		argv[0] = argv0
	}
	_args := _PyArgv{
		UseBytesArgv: 1,
		BytesArgv:    argv,
		WcharArgv:    nil}
	return pymainMainEmbedded(&_args, stdin, stdout, stderr, nil, library, cacheDir, &aotProgram{
		files: program,
		entry: entry,
		root:  root,
		argv:  slices.Clone(args),
	})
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
		if abs, ok := _Py_abspath(path); ok {
			return path, abs
		}
	}
	if exeErr == nil && exe != "" {
		return argv0, exe
	}
	if abs, ok := _Py_abspath(argv0); ok {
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
// the entry script at the root. The root and the command line are
// decoded as the command line is (Py_DecodeLocale).
func configureEmbeddedProgram(config *PyConfig, program *aotProgram) {
	config.ParseArgv = 0
	_PyArgv_AsWstrList(&_PyArgv{UseBytesArgv: 1, BytesArgv: program.argv}, &config.OrigArgv)
	root := Py_DecodeLocale(program.root)
	config.EmbeddedProgram = program.files
	config.EmbeddedProgramRoot = root
	config.EmbeddedProgramEntry = program.entry
	filename := joinEmbeddedProgramPath(root, program.entry)
	config.RunFilename = &filename
}

// pymain_run_embedded_program runs the entry script of the program of an
// orochi-compile binary as the __main__ module, as pymain_run_file_obj
// runs a script, and returns the exit status.
func pymain_run_embedded_program(ts *ThreadState, config *PyConfig) int {
	filename := PyUnicode_FromString(*config.RunFilename)
	if filename.IsNULL() {
		PyErr_Print(ts)
		return -1
	}
	program_name := PyUnicode_FromString(*config.ProgramName)
	if program_name.IsNULL() {
		PyErr_Print(ts)
		return -1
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

	// Call pending calls like signal handlers (SIGINT)
	if Py_MakePendingCalls(ts) == -1 {
		return pymain_exit_err_print(ts)
	}

	cf := _PyCompilerFlags_INIT()
	run := runEmbeddedProgramMain(ts, bytes.NewReader(source), filename, &cf)
	return b2i(run != 0)
}

// runEmbeddedProgramMain runs the source fp of the entry script of the
// program, named filename, as the __main__ module, and prints the
// exception that ends it, as _PyRun_SimpleFileObject runs a script's
// source: with the program's loader as __main__.__loader__. It returns 0,
// or -1 when the code raised an exception.
func runEmbeddedProgramMain(ts *ThreadState, fp io.Reader, filename Value, flags *PyCompilerFlags) int {
	ret := -1

	mainModule := PyImport_AddModuleRef(ts, "__main__")
	if mainModule.IsNULL() {
		return -1
	}
	dict := PyModule_GetDict(ts, mainModule)

	setFileName := false
	var v Value
	hasFile := PyDict_ContainsString(ts, dict, "__file__")
	if hasFile < 0 {
		goto done
	}
	if hasFile == 0 {
		if PyDict_SetItemString(ts, dict, "__file__", filename) < 0 {
			goto done
		}
		if PyDict_SetItemString(ts, dict, "__cached__", Py_None) < 0 {
			goto done
		}
		setFileName = true
	}

	if embeddedProgramMainLoader(ts, dict, filename) < 0 {
		writeStderr("python: failed to set __main__.__loader__\n")
		ret = -1
		goto done
	}
	v = pyrun_file(ts, fp, filename, Py_file_input, dict, dict, false, flags)
	flush_io(ts)
	if v.IsNULL() {
		PyErr_Print(ts)
		goto done
	}
	ret = 0

done:
	if setFileName {
		if PyDict_PopString(ts, dict, "__file__", nil) < 0 {
			PyErr_Print(ts)
		}
		if PyDict_PopString(ts, dict, "__cached__", nil) < 0 {
			PyErr_Print(ts)
		}
	}
	return ret
}
