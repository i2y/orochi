// Package command is the orochi command as a function: the main package of a
// program that is the orochi command with extension modules written in Go.
//
//	package main
//
//	import (
//		"example.com/fastgeo"
//		"github.com/i2y/orochi/command"
//	)
//
//	func main() { command.Main(fastgeo.Module) }
//
// orochi-build (cmd/orochi-build) writes and builds such a program. The build
// tags that leave parts out of the orochi command, such as orochi_nopydantic,
// do so here too.
package command

import (
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"strconv"

	"github.com/i2y/orochi"
	// The built-in module _orochi_bundle, of python -m orochi.bundle.
	_ "github.com/i2y/orochi/internal/bundler"
	"github.com/i2y/orochi/internal/embedprog"
	"github.com/i2y/orochi/internal/hostapi"
	// The built-in module _orochi_install, of python -m orochi.install.
	_ "github.com/i2y/orochi/internal/installer"
	"github.com/i2y/orochi/internal/progsandbox"
	"github.com/i2y/orochi/internal/runtimefds"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// Main runs the orochi command, as python3 runs, with the command line of the
// process, and ends the process with the command's exit status. The programs
// that it runs can import modules: extension modules written in Go, made by
// orochi.NewModule. A dotted name, such as "fastgeo._native", is that of a
// module in the package fastgeo, whose Python files are on sys.path.
//
// They are extension modules to Python code, as those of a wheel are: they are
// not in sys.builtin_module_names. The interpreters that the program makes with
// concurrent.interpreters cannot import them, as they cannot import CPython's
// single-phase extension modules. The code of orochi --mcp can import those
// that --allow-module names. An Interpreter that Go code of a module opens has
// those that its Options name.
//
// The functions of modules hold the GIL of the interpreter that calls them
// unless they release it (Thread.Detach). A panic in one ends the process, as a
// crash in an extension module written in C does.
//
// Main ends the process with status 2 when modules has a nil module, two of one
// name, or one with the name of a module that is part of orochi.
//
// The program must call Main first, before it starts goroutines or opens
// files: Main gives the process the state that a C program starts with.
func Main(modules ...*orochi.Module) {
	// python3 starts with no descriptors but those it inherits; Go's runtime
	// has some, which go out of the way.
	vm.UseCFileDescriptors(runtimefds.Free)
	// When an Executor with the ChildProcess backend started this process,
	// ChildMain serves it and exits; otherwise it returns at once.
	orochi.ChildMain(stdlib.FS, modules...)
	named := make([]hostapi.Module, len(modules))
	for i, m := range modules {
		named[i] = m
	}
	// An executable of orochi.bundle has a program inside, which runs in place
	// of the command.
	if p, err := embedprog.Own(); p != nil || err != nil {
		os.Exit(runBundled(p, err, named))
	}
	extensions, err := hostapi.Extensions(named)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	// --mcp is orochi's own first flag; python3 rejects it, so no
	// valid python3 command line changes meaning. Every other command line
	// goes to Py_BytesMainWithEmbeddedStdlib below.
	if len(os.Args) > 1 && os.Args[1] == "--mcp" {
		os.Exit(runMCP(os.Args[2:], modules))
	}
	cacheDir := ""
	if userCacheDir, err := os.UserCacheDir(); err == nil {
		cacheDir = userCacheDir + string(os.PathSeparator) + "orochi"
	}
	// The flags of the sandbox (sandbox.go), which python3 rejects too. The
	// process that they start comes here again, and gets its sandbox.
	sandbox, sandboxed, err := progsandbox.Resume()
	if err != nil {
		sandboxFail(err)
	}
	if sandbox == nil {
		flags, args, err := parseSandboxFlags(os.Args)
		if err != nil {
			writeSandboxUsage(os.Stderr, err)
			os.Exit(2)
		}
		if flags != nil {
			startSandboxed(flags, args, cacheDir)
		}
	}

	// python3 is a C program, which starts with the default action of
	// every signal; Go's runtime ignores SIGALRM, SIGUSR1 and others that
	// end a C program.
	vm.UseCSignalDefaults()
	// python3 keeps the RLIMIT_NOFILE it inherits; Go's runtime raised the
	// soft limit at start-up. Every child, os.sysconf('SC_OPEN_MAX') and
	// resource.getrlimit see the inherited one again.
	vm.UseCFileLimit()
	// When the environment does not set GOGC, orochi sets the room of the
	// collector itself, after each collection anew (internal/vm/gcpace.go).
	if os.Getenv("GOGC") == "" {
		vm.PyMem_PaceGC()
	}
	// OROCHI_CPUPROFILE names a file to write a Go CPU profile to. This is
	// an implementation facility, not a Python or CPython command-line flag.
	var profile *os.File
	if path := os.Getenv("OROCHI_CPUPROFILE"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "orochi: cannot create CPU profile %q: %v\n", path, err)
			os.Exit(2)
		}
		if hz := os.Getenv("OROCHI_CPUPROFILE_HZ"); hz != "" {
			if n, err := strconv.Atoi(hz); err == nil && n > 0 && n <= 2000 {
				runtime.SetCPUProfileRate(n)
			}
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			fmt.Fprintf(os.Stderr, "orochi: cannot start CPU profile %q: %v\n", path, err)
			f.Close()
			os.Exit(2)
		}
		profile = f
	}
	var status int
	if sandbox != nil {
		status = vm.Py_BytesMainInSandbox(sandbox, sandboxed.Args, sandboxed.OrigArgs, os.Stdin, os.Stdout, os.Stderr, stdlib.FS, sandboxed.CacheDir, extensions...)
	} else {
		status = vm.Py_BytesMainWithEmbeddedStdlib(os.Args, os.Stdin, os.Stdout, os.Stderr, stdlib.FS, cacheDir, extensions...)
	}
	vm.PairStatsDump()
	if profile != nil {
		pprof.StopCPUProfile()
		profile.Close()
	}
	if vm.UnhandledKeyboardInterrupt() {
		// python3 ends by SIGINT when a KeyboardInterrupt ended the program
		// (exit_sigint of Modules/main.c), so that a calling shell knows
		// about the user's ^C, and stops a loop that runs the command.
		status = vm.ExitSigint()
	}
	os.Exit(status)
}
