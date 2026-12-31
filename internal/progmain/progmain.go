// Package progmain runs the Python program of a binary, which orochi-compile or
// orochi.bundle built, as the program of the process.
package progmain

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"

	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/progsandbox"
	"github.com/i2y/orochi/internal/vm"
)

// A Program is the program of a binary.
type Program struct {
	vm.AOTProgram
	Library fs.FS            // the standard library
	Modules []hostapi.Module // extension modules written in Go

	// Sandboxed confines the process and returns the sandbox of the program,
	// or starts the process again for it (Sandboxed). It is nil for a program
	// without a sandbox.
	Sandboxed func(p *Program, cacheDir string) (*vm.Sandbox, *progsandbox.State, error)

	// Builder is the command that built the binary, and Dash what its options
	// begin with, for the messages.
	Builder, Dash string
}

// Main runs the program with the command line of the process (os.Args), and
// returns the exit status for os.Exit. The caller has called
// vm.UseCFileDescriptors before. See aotrt.Main.
func Main(p *Program) int {
	var added []vm.BuiltinModule
	if len(p.Modules) != 0 {
		var err error
		if added, err = hostapi.Extensions(p.Modules); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
	}
	cacheDir := ""
	if userCacheDir, err := os.UserCacheDir(); err == nil {
		cacheDir = userCacheDir + string(os.PathSeparator) + "orochi"
	}
	run := func() int {
		return p.AOTProgram.Main(os.Args, os.Stdin, os.Stdout, os.Stderr, p.Library, cacheDir, added...)
	}
	if p.Sandboxed != nil {
		// The first process does not come back from here, but with an error.
		sb, state, err := p.Sandboxed(p, cacheDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", filepath.Base(os.Args[0]), err)
			return 2
		}
		run = func() int {
			return p.MainInSandbox(sb, state.Root, state.Args, os.Stdin, os.Stdout, os.Stderr, p.Library, state.CacheDir, added...)
		}
	}
	vm.UseCSignalDefaults()
	vm.UseCFileLimit()
	if os.Getenv("GOGC") == "" {
		vm.PyMem_PaceGC()
	}
	var profile *os.File
	if path := os.Getenv("OROCHI_CPUPROFILE"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "orochi: cannot create CPU profile %q: %v\n", path, err)
			return 2
		}
		if hz := os.Getenv("OROCHI_CPUPROFILE_HZ"); hz != "" {
			if n, err := strconv.Atoi(hz); err == nil && n > 0 && n <= 2000 {
				runtime.SetCPUProfileRate(n)
			}
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			fmt.Fprintf(os.Stderr, "orochi: cannot start CPU profile %q: %v\n", path, err)
			f.Close()
			return 2
		}
		profile = f
	}
	status := run()
	vm.PairStatsDump()
	if profile != nil {
		pprof.StopCPUProfile()
		profile.Close()
	}
	if vm.UnhandledKeyboardInterrupt() {
		status = vm.ExitSigint()
	}
	return status
}
