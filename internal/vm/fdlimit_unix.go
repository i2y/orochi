//go:build darwin || linux

// The soft RLIMIT_NOFILE of the programs that orochi starts.
//
// orochi: a C program such as CPython keeps the RLIMIT_NOFILE it inherits,
// and its children inherit it in turn. The init function of Go's syscall
// package raises the soft limit to the hard limit less one (on darwin, to
// kern.maxfilesperproc at most, which can lower it), and only Go's own
// syscall.StartProcess and syscall.Exec give a new program the limit it
// found (syscall/rlimit.go). internal/fdlimit records that limit before
// syscall's init runs, and this file does what Go's exec code does with
// it:
//   - the command (cmd/orochi) gives the process its limit back at
//     start-up, through UseCFileLimit, so that resource.getrlimit,
//     os.sysconf('SC_OPEN_MAX'), select and every child see the limit
//     they see under CPython. An embedding Go program keeps the limit Go
//     gave it: the library does not change the process's limit on its
//     own, and resource.getrlimit reports the process's limit.
//   - the children of _posixsubprocess (posixsubprocess_unix.go) and the
//     shell of os.system (posixmodule_exec_unix.go) get the soft limit the
//     process started with, which the child sets after fork, before
//     execve, as syscall.forkAndExecInChild does; and os.execv and
//     os.execve give the process that limit before execve, as syscall.Exec
//     does.
//   - none of this happens once RLIMIT_NOFILE was set since start-up: by
//     the Python program (resource.setrlimit, and resource.prlimit of the
//     process itself, clear the record), or by anything else, which is
//     seen when the process's limit is no longer the one Go's init left
//     (nofile_raised). That covers syscall.Setrlimit and
//     golang.org/x/sys/unix.Setrlimit in Go code, after which Go's own
//     exec code does not restore either, and the prlimit of another
//     process, as syscall.forkAndExecInChild checks for on linux. A change
//     back to the very limit Go's init left is not seen.
//   - posix_spawn and posix_spawnp are not in orochi's os module, so
//     subprocess forks through _posixsubprocess. posix_spawn has no
//     attribute for resource limits: its children would inherit the
//     process's limit, which is CPython's under the command, and Go's in
//     an embedding program.

package vm

import (
	"sync/atomic"
	"syscall"

	"github.com/i2y/orochi/internal/fdlimit"
	"golang.org/x/sys/unix"
)

// nofile_raised is the RLIMIT_NOFILE that Go's syscall package left at
// start-up, which this package's initialization (after syscall's) reads.
// nofile_raisedOK is whether getrlimit gave it.
var nofile_raised, nofile_raisedOK = nofile_getrlimit()

// nofile_cleared is set once RLIMIT_NOFILE was set since start-up through
// orochi (resource.setrlimit, resource.prlimit, UseCFileLimit, exec): the
// process's limit is then the one its children should inherit.
var nofile_cleared atomic.Bool

func nofile_getrlimit() (unix.Rlimit, bool) {
	var lim unix.Rlimit
	err := unix.Getrlimit(unix.RLIMIT_NOFILE, &lim)
	return lim, err == nil
}

// nofile_clear records that RLIMIT_NOFILE was set: children inherit the
// process's limit from now on.
func nofile_clear() {
	nofile_cleared.Store(true)
}

// nofile_restore returns the RLIMIT_NOFILE that a new program should start
// with and true, or false when it should inherit the process's limit (see
// the top of the file). It runs in the parent, before fork.
func nofile_restore() (unix.Rlimit, bool) {
	if nofile_cleared.Load() || !nofile_raisedOK {
		return unix.Rlimit{}, false
	}
	cur, max, ok := fdlimit.Original()
	if !ok || (cur == nofile_raised.Cur && max == nofile_raised.Max) {
		// Unknown, or Go did not change it.
		return unix.Rlimit{}, false
	}
	lim, ok := nofile_getrlimit()
	if !ok || lim != nofile_raised {
		// Set since start-up by something else than orochi.
		return unix.Rlimit{}, false
	}
	// Go changes the soft limit only; the hard one is the process's.
	return unix.Rlimit{Cur: cur, Max: lim.Max}, true
}

// nofile_restore_process gives the process the RLIMIT_NOFILE it started
// with, through syscall.Setrlimit so that Go's exec code no longer
// restores it either, when nofile_restore says to. On failure the process
// keeps its limit.
func nofile_restore_process() {
	lim, ok := nofile_restore()
	if !ok {
		return
	}
	if syscall.Setrlimit(syscall.RLIMIT_NOFILE, &syscall.Rlimit{Cur: lim.Cur, Max: lim.Max}) == nil {
		nofile_clear()
	}
}

// UseCFileLimit gives the process the soft RLIMIT_NOFILE that it started
// with, which Go's runtime raised (see the top of the file): the limit a C
// program such as CPython's python3 keeps. The command calls it before
// Python starts (orochi's); if setrlimit fails, the process keeps Go's
// limit, and its children still get the one it started with.
func UseCFileLimit() {
	nofile_restore_process()
}
