// The check of a binary that orochi-compile built against a program that
// starts itself without end. orochi: none of this is CPython's.
//
// Programs start sys.executable to run Python code in another process:
// [sys.executable, "-c", code], [sys.executable, "-m", module] or
// [sys.executable, script]. In a binary, sys.executable is the binary, which
// runs its program for these command lines too, and the program starts the
// next process. So a binary looks at the processes that it was started from:
//   - Started by a process of the same binary with -c or -m, after the
//     options of an interpreter, it does not run, unless that process has
//     -c or -m there too: then it is an option of the program.
//   - Started by a process of the same binary that has the same command line
//     and environment, and was itself started by one, it does not run. A
//     program that starts itself once, or that tells the new process by an
//     argument or an environment variable what to do, is not stopped. Two
//     scripts (x.py) are the same command line: their names may be random.
//   - Below selfStartDepth processes of the same binary it does not run.
//
// A shell that runs one command (sh -c) between two processes does not
// count. The process that started this one may have ended: then there is
// nothing to look at.

package vm

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// selfStartDepth is the number of processes of a binary, each started by
// the one before, below which no other one runs.
const selfStartDepth = 32

// A processInfo is what the system tells about a running process.
type processInfo struct {
	pid, ppid int

	// exe is a path of the file that the process executes.
	exe string

	// args and env are the command line and the environment that it was
	// started with.
	args, env []string
}

// aotSelfStart returns the message with which this process, a binary that
// orochi-compile built with the command line args, ends in place of running
// its program, or "" when it runs it.
func aotSelfStart(args []string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	self, ok := readProcessInfo(os.Getpid())
	if !ok {
		return ""
	}
	return selfStartMessage(args, self, readProcessInfo, func(p processInfo) bool { return sameFile(p.exe, exe) })
}

// selfStartMessage is aotSelfStart for the process self with the command
// line args: read returns the process of a pid, and same reports whether a
// process executes the binary.
func selfStartMessage(args []string, self processInfo, read func(pid int) (processInfo, bool), same func(processInfo) bool) string {
	// starter returns the process of the binary that started p.
	starter := func(p processInfo) (processInfo, bool) {
		for range selfStartDepth {
			parent, ok := read(p.ppid)
			if !ok {
				break
			}
			if same(parent) {
				return parent, true
			}
			if len(parent.args) < 3 || parent.args[1] != "-c" {
				break
			}
			p = parent
		}
		return processInfo{}, false
	}
	if parent, ok := starter(self); ok {
		if option := interpreterCommand(args); option != "" && interpreterCommand(parent.args) != option {
			return fmt.Sprintf("the program started sys.executable with %s, but sys.executable is the program's binary, not a Python interpreter", option)
		}
		if sameStart(self, parent) {
			if _, ok := starter(parent); ok {
				return "the program starts itself without end: sys.executable is the program's binary, not a Python interpreter"
			}
		}
	}
	depth := 0
	for p, n := self, 0; n < 1024; n++ {
		var ok bool
		if p, ok = read(p.ppid); !ok {
			break
		}
		if same(p) {
			depth++
		}
	}
	if depth >= selfStartDepth {
		return fmt.Sprintf("the program started itself %d times, each from the one before", depth)
	}
	return ""
}

// startedAgain reports whether arg, the first argument of this process, is the
// binary root, and a process of the binary started this one. The user of a
// program that reads files may give it the binary itself.
func startedAgain(arg, root string) bool {
	if !sameFile(arg, root) {
		return false
	}
	parent, ok := readProcessInfo(os.Getppid())
	return ok && sameFile(parent.exe, root)
}

// interpreterCommand returns -c or -m when args, a command line, starts an
// interpreter with a command or a module, and "" when it does not.
func interpreterCommand(args []string) string {
	if i := skipInterpreterOptions(args, "OdBSvbqIEsPui"); i+1 < len(args) && (args[i] == "-c" || args[i] == "-m") {
		return args[i]
	}
	return ""
}

// sameStart reports whether a and b were started with the same command line
// and environment.
func sameStart(a, b processInfo) bool {
	command := func(p processInfo) []string {
		if len(p.args) > 1 && strings.HasSuffix(p.args[1], ".py") {
			return []string{".py"}
		}
		return p.args[min(1, len(p.args)):]
	}
	environ := func(p processInfo) []string {
		env := slices.DeleteFunc(slices.Clone(p.env), func(entry string) bool {
			// A shell changes these.
			name, _, _ := strings.Cut(entry, "=")
			return name == "SHLVL" || name == "_" || name == "PWD" || name == "OLDPWD"
		})
		slices.Sort(env)
		return env
	}
	return slices.Equal(command(a), command(b)) && slices.Equal(environ(a), environ(b))
}
