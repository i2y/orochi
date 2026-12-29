// Command orochi-compile compiles the functions of a Python program to Go
// ahead of time: the code of each function that it accepts runs as Go in
// place of orochi's interpreter, with the interpreter's results, exceptions
// and tracebacks, and the interpreter runs the rest of the program as
// before.
//
// Usage:
//
//	go run github.com/i2y/orochi/cmd/orochi-compile@<version> -report app.py
//	go run github.com/i2y/orochi/cmd/orochi-compile@<version> -out dir [-pkg name] app.py
//	go run github.com/i2y/orochi/cmd/orochi-compile@<version> -o app [-path dir]... [-data files]... app.py
//	go run github.com/i2y/orochi/cmd/orochi-compile@<version> -record types.json app.py args...
//	go run github.com/i2y/orochi/cmd/orochi-compile@<version> -version
//
// The program is app.py and the modules that it imports from its directory,
// the program's root, which is sys.path[0] when orochi runs app.py. They are
// found by following the import statements of each module statically, in the
// order of orochi's import system, without running any of the program's
// code. The built-in, frozen and standard-library modules are not followed,
// nor are the imports whose module names are not constants.
//
// -report prints the verdict of each function of the program, and of each
// import that was not followed, and builds nothing: for an accepted
// function, its signature and the stops of its compiled code by kind (the
// places where the compiled code hands its frame back to the interpreter);
// for a rejected one, the reason and the line, which names the callee when
// the reason is a rejected callee.
//
// -out writes a Go package to the directory dir for a Go program that
// embeds orochi (package github.com/i2y/orochi): zz_generated.go, with the
// compiled functions, which its init registers with orochi's runtime
// (package github.com/i2y/orochi/aotrt), and doc.go. The program imports it
// for that effect:
//
//	import _ "example.com/app/kernels"
//
// An interpreter of that program then runs the compiled code of a function
// when it loads the Python program's files from any directory: a function is
// registered by the path of its file in the program (pkg/mod.py), which the
// path of the loaded file ends in, and by its qualified name, first line,
// arguments and a hash of its code object, so that only the code that it
// was compiled from binds to it. The package must be built with the version
// of github.com/i2y/orochi that orochi-compile was built from, which doc.go
// names: aotrt has no compatibility promise.
//
// -o builds a binary that runs app.py as orochi app.py runs it: sys.argv is
// its command line, which it does not parse for options, app.py runs as the
// __main__ module, and the exit status, the signals and the tracebacks are
// orochi's. The binary embeds every .py file under the root, but none of a
// directory whose name starts with "." or is __pycache__, and shows them as
// CPython shows the files of a zipapp (python app.pyz): sys.argv[0] is the
// path that the binary was run by (./app, or the file that the search of
// PATH found for app), the root is a read-only directory at that path made
// absolute, so that sys.path[0] is the executable, the module pkg.mod has
// the file <executable>/pkg/mod.py and __main__ has <executable>/app.py.
// No path of the machine that built it is in it. The binary holds the
// bytecode of the modules too, so that no run compiles them.
//
// The root's other files, such as templates, are in the binary only when
// -data names them: a file, a folder, which stands for all files in it but
// those of __pycache__, or a pattern for them, under the root. On darwin and
// linux the program reads them, its .py files and those of the packages of
// -path as it reads any file, by paths made from __file__: for
// Path(__file__).parent / "templates", open, os.stat, os.listdir, os.scandir
// and what is built on them (pathlib, shutil, glob, os.walk) answer as for a
// folder beside app.py. The files have their modification times of the time
// of the build, in whole seconds. They cannot be written (OSError EROFS), and
// functions that need a real directory, such as os.chdir, fail with ENOTDIR,
// as the executable is a file. Programs that run in another process and
// libraries that are not Python, such as sqlite3, cannot open the paths:
// importlib.resources.as_file gives them a real file. A path relative to the
// working directory does not name a file in the binary.
//
// -path puts a folder of installed packages into the binary of -o, such as
// .venv/lib/python3.15/site-packages, so that it needs no file at run time.
// The folder is the directory <executable>/.site-packages at the end of
// sys.path, behind the program's modules and the standard library; the folder
// of a second -path is .site-packages-2. All its packages are in the binary,
// whether the program imports them or not, since an import can have a name
// that only the run knows, and with them their data files, for
// importlib.resources and pkgutil.get_data, and their metadata, for
// importlib.metadata. What a run cannot use is left out: __pycache__,
// extension modules (.so, .pyd, .dylib, .dll), which orochi cannot load and
// which orochi-compile names, what is for type checkers (.pyi, py.typed), the
// commands in bin, and pip. A .pth file is not followed: a package that is
// installed in place (editable) needs a -path of its own. A program that
// imports pydantic_core, cryptography, asyncpg, greenlet or rpds, or finds it
// in a folder of -path, gets the one that is written in Go in orochi, not that
// of the folder. The version in the folder must be the same, except for
// greenlet and rpds: no package asks for an exact version of them. A virtual
// environment under the root is not part of the program; its packages come with
// -path only.
//
// -with puts an extension module written in Go into the binary of -o, as
// orochi-build puts it into the orochi command (cmd/orochi-build): the package
// is one with a variable Module, the *orochi.Module.
//
// -sandbox and the -allow flags build a binary whose program always runs in a
// sandbox: they are the flags of the orochi command with these names (see its
// guide), as part of the binary. The command line of the binary is the
// program's alone and cannot change them. The program can read its own files,
// those in the binary, without a flag. A path that is not absolute is one in
// the directory in which the binary is started, and one that begins with ~/ is
// in the home directory of the user who starts it (quote it, or the shell puts
// yours there); it must exist by then. Whoever starts the binary controls its
// process: the sandbox protects them from the program, and not the program from
// them. It works on darwin and linux; elsewhere such a binary ends with an
// error.
//
// orochi-compile builds the binary with the go command, which must be on
// PATH, and the environment it runs in: go build -mod=mod -trimpath, in a
// temporary module that it removes afterwards, with the generated package,
// a main package and a go.mod that requires the version of
// github.com/i2y/orochi that orochi-compile was built from. An
// orochi-compile built from a checkout of orochi has no such version: give
// the checkout's directory with -orochi. The build uses the profile that
// the orochi command is built with (cmd/orochi/default.pgo, for
// profile-guided optimization), so that the code that runs in the
// interpreter is as fast as in the orochi command.
//
// -record runs app.py with the arguments that follow it, in the interpreter,
// as orochi app.py args... runs it, and writes to the file the types that the
// functions of the program met: those of the arguments and results, of the
// variables of the loops, and of the attributes of the program's classes. The
// run is slower than without it. It is a tool of sys.monitoring with the id 4,
// which the program can then not take; and as with every tool that watches
// calls, a function given to sys.setprofile sees the c_return of the call of
// sys.setprofile itself. A program that ends without
// the end of the interpreter (os._exit, a signal that it does not handle)
// leaves no file, and what the processes that it starts run is not recorded.
//
// -types gives such a file to -report, -out and -o, which then compile the
// functions for the types in it where the program has no annotation. The
// file is JSON, its order is the same for equal runs, and it is meant to be
// kept with the program. The entry of a function that has changed since the
// recording is not used. A type in the file is a guess: the compiled code
// tests it, and a wrong one costs speed, not correctness.
//
// The flags are:
//
//	-report
//		print the verdicts of the program's functions; build nothing
//	-out dir
//		write the package to the directory dir
//	-pkg name
//		the name of the package of -out (default: the base name of dir)
//	-o file
//		build the binary file
//	-path dir
//		put the packages of the folder dir into the binary of -o; the flag
//		may be given more than once
//	-data files
//		put a file, a folder or the files of a pattern ("static/*.css")
//		under the program's root into the binary of -o; the flag may be
//		given more than once
//	-with package
//		put the extension module written in Go that the package has into
//		the binary of -o: its import path, with @version or without, or
//		its directory (./fastgeo); the flag may be given more than once
//	-sandbox, -allow-read path, -allow-write path, -allow-net host[:port],
//	-allow-env name, -allow-exec, -sandbox-log, -confine none
//		run the program of -o in a sandbox that allows what the flags say
//		and nothing more, as these flags of the orochi command do; each
//		of the -allow flags implies -sandbox, and all but -allow-exec may
//		be given more than once
//	-orochi dir
//		build the binary with the checkout of github.com/i2y/orochi in
//		dir, by a replace directive: the checkout that orochi-compile was
//		built from
//	-work
//		keep the temporary module of -o, and print its directory
//	-record file
//		run the program in the interpreter and write the types that its
//		functions met to the file; all that follows the script is its
//		command line, so the flag stands before the script
//	-types file
//		use the types that -record wrote
//	-counters
//		make the compiled code count, for each function, how often it ran,
//		stopped and unwound after a callee's error: the package of -out
//		has WriteCounts, which writes the counts, and the binary of -o
//		writes them at exit to the file that the environment variable
//		OROCHI_COMPILE_COUNTS names; for tests and diagnosis
//	-version
//		print the version of orochi-compile, which is the version of
//		github.com/i2y/orochi that it was built from and that -o builds
//		the binary with, and exit
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/i2y/orochi/aotrt"
	"github.com/i2y/orochi/internal/gobuild"
)

// config is what the command line asks for.
type config struct {
	report   bool
	out      string // -out
	pkg      string // -pkg
	binary   string // -o
	orochi   string // -orochi
	work     bool
	counters bool
	entry    string               // app.py
	record   string               // -record
	types    string               // -types
	args     []string             // the arguments of app.py (-record)
	paths    []string             // -path, in the order of the command line
	data     []string             // -data
	with     []*gobuild.Extension // -with
	sandbox  *aotrt.Permissions   // -sandbox, -allow-read and the like, or nil

	// printVersion is -version: print the version and do nothing else.
	printVersion bool

	// command is the command line, for the comments of the generated
	// files.
	command string

	// version is the version of the module github.com/i2y/orochi that the
	// command was built from (gobuild.Version), and fetchable says whether
	// the go command can fetch the module at that version.
	version   string
	fetchable bool

	// env is the environment of the go command (nil: the process's).
	env []string

	stdout, stderr io.Writer
}

// parseArgs reads the command line args. The flags may come before and
// after the entry script.
func parseArgs(args []string, stderr io.Writer) (*config, error) {
	cfg := &config{command: gobuild.CommandLine("orochi-compile", args), stderr: stderr}
	var withs []string // -with
	flags := flag.NewFlagSet("orochi-compile", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: orochi-compile -report app.py")
		fmt.Fprintln(stderr, "       orochi-compile -out dir [-pkg name] [-counters] app.py")
		fmt.Fprintln(stderr, "       orochi-compile -o file [-path dir]... [-data files]... [-with package]... [-sandbox] [-allow-...]... [-orochi dir] [-work] [-counters] app.py")
		fmt.Fprintln(stderr, "       orochi-compile -record file app.py [args...]")
		fmt.Fprintln(stderr, "       orochi-compile -version")
		flags.PrintDefaults()
	}
	flags.BoolVar(&cfg.report, "report", false, "print the verdicts of the program's functions; build nothing")
	flags.StringVar(&cfg.out, "out", "", "write the package to the `directory`")
	flags.StringVar(&cfg.pkg, "pkg", "", "the `name` of the package of -out (default: the base name of its directory)")
	flags.StringVar(&cfg.binary, "o", "", "build the binary `file`")
	flags.StringVar(&cfg.orochi, "orochi", "", "build the binary with the checkout of github.com/i2y/orochi in `dir`")
	flags.BoolVar(&cfg.work, "work", false, "keep the temporary module of -o and print its directory")
	flags.BoolVar(&cfg.counters, "counters", false, "count the runs, stops and unwinds of each compiled function")
	flags.StringVar(&cfg.record, "record", "", "run the program in the interpreter and write the types that its functions met to the `file`")
	flags.StringVar(&cfg.types, "types", "", "use the types in the `file` that -record wrote")
	flags.Func("path", "put the packages of the `folder` (site-packages) into the binary of -o; may be given more than once", func(dir string) error {
		if dir == "" {
			return errors.New("give a folder")
		}
		cfg.paths = append(cfg.paths, dir)
		return nil
	})
	flags.Func("data", "put the `files` (a file, a folder or a pattern, under the program's root) into the binary of -o; may be given more than once", func(name string) error {
		if name == "" {
			return errors.New("give a file, a folder or a pattern")
		}
		cfg.data = append(cfg.data, name)
		return nil
	})
	flags.Func("with", "put the extension module written in Go that the `package` has (its import path, with @version or without, or its directory) into the binary of -o; may be given more than once", func(arg string) error {
		withs = append(withs, arg)
		return nil
	})
	sandboxFlags(flags, &cfg.sandbox)
	flags.BoolVar(&cfg.printVersion, "version", false, "print the version of orochi-compile and exit")
	var positional []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		args = flags.Args()
		if len(args) == 0 {
			break
		}
		positional = append(positional, args[0])
		args = args[1:]
		if cfg.record != "" {
			// What follows is the program's.
			cfg.args = args
			break
		}
	}
	if cfg.printVersion {
		if len(positional) != 0 || cfg.report || cfg.out != "" || cfg.binary != "" || cfg.pkg != "" || cfg.orochi != "" || cfg.work || cfg.counters || cfg.record != "" || cfg.types != "" || cfg.paths != nil || cfg.data != nil || withs != nil || cfg.sandbox != nil {
			return nil, errors.New("-version takes no other flags and no script")
		}
		return cfg, nil
	}
	modes := 0
	for _, on := range []bool{cfg.report, cfg.out != "", cfg.binary != "", cfg.record != ""} {
		if on {
			modes++
		}
	}
	switch {
	case len(positional) != 1:
		flags.Usage()
		return nil, errors.New("give one Python script, the program's entry")
	case modes != 1:
		flags.Usage()
		return nil, errors.New("give one of -report, -out, -o and -record, and -record before the script")
	case cfg.pkg != "" && cfg.out == "":
		return nil, errors.New("-pkg names the package of -out: give -out")
	case (cfg.orochi != "" || cfg.work) && cfg.binary == "":
		return nil, errors.New("-orochi and -work are for the build of -o")
	case cfg.paths != nil && cfg.binary == "":
		return nil, errors.New("-path is for the build of -o")
	case cfg.data != nil && cfg.binary == "":
		return nil, errors.New("-data is for the build of -o")
	case cfg.sandbox != nil && cfg.binary == "":
		return nil, errors.New("-sandbox and the -allow flags are for the build of -o")
	case withs != nil && cfg.binary == "":
		return nil, errors.New("-with is for the build of -o")
	case cfg.counters && cfg.binary == "" && cfg.out == "":
		return nil, errors.New("-counters is for -out and -o")
	case cfg.types != "" && cfg.record != "":
		return nil, errors.New("-types is for -report, -out and -o")
	}
	cfg.entry = positional[0]
	var err error
	if cfg.with, err = gobuild.ParseExtensions(withs); err != nil {
		return nil, err
	}
	return cfg, nil
}

// orochiModule is the path of orochi's module.
const orochiModule = gobuild.Module

// run runs the command with the command line args and returns its exit
// status.
func run(args []string, stdout, stderr io.Writer, env []string) int {
	cfg, err := parseArgs(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "orochi-compile:", err)
		return 2
	}
	cfg.version, cfg.fetchable = gobuild.Version()
	if cfg.printVersion {
		fmt.Fprintln(stdout, "orochi-compile", cfg.version)
		return 0
	}
	cfg.stdout, cfg.env = stdout, env
	if cfg.record != "" {
		return record(cfg)
	}
	if err := compile(cfg); err != nil {
		fmt.Fprintln(stderr, "orochi-compile:", err)
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, nil))
}

// absPath returns the absolute, cleaned form of path.
func absPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}
