// Package fdlimit records the RLIMIT_NOFILE that the process started with,
// before the Go runtime changes it.
//
// The init function of Go's syscall package (syscall/rlimit.go) raises
// the soft RLIMIT_NOFILE to the hard limit less one (on darwin, to
// kern.maxfilesperproc at most, which can lower it), and keeps the limit
// it found in a variable that only its own fork and exec code reads:
// syscall.StartProcess and syscall.Exec give the new program that limit
// back. A C program such as CPython keeps the limit it inherited, which
// its children inherit in turn, so orochi needs the limit Go found for
// its own children and for its command (see internal/vm/fdlimit_unix.go).
//
// This package reads the limit in its init function, before syscall's
// init runs. The Go specification ("Package initialization") initializes
// the packages of a program one at a time: at each step, the package that
// comes first in the list sorted by import path among those whose imports
// are all initialized. This package imports nothing but unsafe, which has
// no initialization, so it is ready from the start, and its import path
// (github.com/...) sorts before "syscall": it is initialized before
// syscall, whatever imports it. It must not import anything that imports
// syscall, and must stay at a path that sorts before "syscall".
//
// The limit is written once, by init, before main and before any other
// goroutine starts, and never again, so it is read without
// synchronization by any number of goroutines and interpreters.
package fdlimit

// original is the RLIMIT_NOFILE that the process started with, and
// recorded whether getrlimit gave it.
var (
	original struct{ cur, max uint64 }
	recorded bool
)

// Original returns the soft and hard RLIMIT_NOFILE that the process
// started with, before Go's syscall package raised the soft one, and true;
// or false when it is unknown (getrlimit failed, or the platform has no
// RLIMIT_NOFILE or is not one this package reads it on).
func Original() (cur, max uint64, ok bool) {
	return original.cur, original.max, recorded
}

func init() {
	original.cur, original.max, recorded = getrlimitNofile()
}
