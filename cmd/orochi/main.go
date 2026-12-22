// Command orochi runs Python programs as the python3 command does
// (Programs/python.c of CPython 3.15.3).
package main

import (
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"strconv"

	"github.com/i2y/orochi"
	// The built-in module _orochi_install, of python -m orochi.install.
	_ "github.com/i2y/orochi/internal/installer"
	"github.com/i2y/orochi/internal/runtimefds"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

func main() {
	// python3 starts with no descriptors but those it inherits; Go's runtime
	// has some, which go out of the way.
	vm.UseCFileDescriptors(runtimefds.Free)
	// When an Executor with the ChildProcess backend started this process,
	// ChildMain serves it and exits; otherwise it returns at once.
	orochi.ChildMain(stdlib.FS)
	// --mcp is orochi's own first flag; python3 rejects it, so no
	// valid python3 command line changes meaning. Every other command line
	// goes to Py_BytesMainWithEmbeddedStdlib below.
	if len(os.Args) > 1 && os.Args[1] == "--mcp" {
		os.Exit(runMCP(os.Args[2:]))
	}

	// python3 is a C program, which starts with the default action of
	// every signal; Go's runtime ignores SIGALRM, SIGUSR1 and others that
	// end a C program.
	vm.UseCSignalDefaults()
	// python3 keeps the RLIMIT_NOFILE it inherits; Go's runtime raised the
	// soft limit at start-up. Every child, os.sysconf('SC_OPEN_MAX') and
	// resource.getrlimit see the inherited one again.
	vm.UseCFileLimit()
	// GOGC defaults to 500 when the environment does not set it: speed was
	// chosen over memory. The heap may grow to about 6 times the live data
	// instead of about 2 times, and the geometric mean of the 21 benchmarks
	// is 0.961 of CPython's time against 1.015 under Go's default of 100.
	// A GOGC in the environment overrides it. The large tables of the
	// compressors do not count (internal/vm/gcpace.go).
	if os.Getenv("GOGC") == "" {
		vm.PyMem_SetGCPercent(500)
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
	cacheDir := ""
	if userCacheDir, err := os.UserCacheDir(); err == nil {
		cacheDir = userCacheDir + string(os.PathSeparator) + "orochi"
	}
	status := vm.Py_BytesMainWithEmbeddedStdlib(os.Args, os.Stdin, os.Stdout, os.Stderr, stdlib.FS, cacheDir)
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
