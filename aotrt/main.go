package aotrt

import (
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"runtime/pprof"
	"strconv"

	"github.com/i2y/orochi/internal/runtimefds"
	"github.com/i2y/orochi/internal/vm"
)

// Main runs the Python program of a binary that orochi-compile built, as
// the orochi command runs the program's entry script (orochi app.py), and
// returns the exit status for os.Exit. lib is the standard library
// (stdlib.FS), files are the program's files, rooted at the directory of
// the entry script, and entry is the slash-separated path in files of the
// script. packages are the directories in files that hold packages, as
// site-packages does: they are at the end of sys.path, and importlib.metadata
// finds the distributions in them. A file of files that has its bytecode in a
// __pycache__ directory, as the standard library's have, is not compiled, and
// that bytecode is not verified: files must be part of the executable, or as
// trusted as it is.
//
// The command line (os.Args) is sys.argv, which Main does not parse for
// the command's options, with the path that the binary was run by as
// sys.argv[0]: os.Args[0], or the file that a search of PATH finds for it
// when it has no separator, as the kernel gives a zipapp's interpreter the
// path of the archive. The files are shown as CPython shows the files of a
// zipapp: the root is a read-only directory at the executable's path, which
// is sys.path[0], and the entry script runs as __main__ with the path of
// its file there as __file__. The process is set up as the orochi
// command sets up its own: the descriptors of Go's runtime are out of the
// way of the program, the signals have C's default actions, the
// limit of open files is the inherited one, orochi paces the collector
// unless the environment sets GOGC, OROCHI_CPUPROFILE names a file for a CPU profile,
// and the bytecode cache of the standard library is the command's. When a
// KeyboardInterrupt ended the program, Main ends the process by SIGINT, as
// the command does.
func Main(lib, files fs.FS, entry string, packages ...string) int {
	vm.UseCFileDescriptors(runtimefds.Free)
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
	cacheDir := ""
	if userCacheDir, err := os.UserCacheDir(); err == nil {
		cacheDir = userCacheDir + string(os.PathSeparator) + "orochi"
	}
	status := vm.AOTMain(os.Args, os.Stdin, os.Stdout, os.Stderr, lib, cacheDir, files, entry, packages)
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
