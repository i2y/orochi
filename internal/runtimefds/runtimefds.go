// Package runtimefds has Go's runtime open its own file descriptors out of
// the way of a Python program.
//
// python3 starts with no descriptors but those it inherits: the first file
// that a program opens has the number 3, and a program may give a file any
// number (os.dup2(fd, 3) before os.execv). Go's runtime has descriptors of
// its own: its poller's (a kqueue on darwin, an epoll and an eventfd on
// linux), which it opens when the program first uses a timer or a
// non-blocking file; on darwin a pipe, for the first signal that os/signal
// catches; and on linux the file of the cgroup's CPU limit, which it opens
// before anything else, to follow the limit with GOMAXPROCS. Python code
// cannot close or replace them (runtime_owns_fd in internal/vm), which
// fails with EBADF, so they should have numbers that no program uses.
//
// A new descriptor has the lowest number that is free, so this package takes
// the low numbers (from), has the runtime open its poller, and gives the
// numbers back with Free. It does so in its init function, because the
// poller is open before main otherwise: golang.org/x/sys/cpu reads a file of
// /proc in its initialization on linux, and package os starts the poller for
// a standard input that is in non-blocking mode. The Go specification
// ("Package initialization") initializes the packages of a program one at a
// time: at each step, the one that comes first in the list sorted by import
// path among those whose imports are all initialized. This package imports
// only packages that os imports too, and its path (github.com/...) sorts
// before golang.org/... and os, so it is initialized before them. It must
// not import anything that imports os.
//
// A command that runs Python programs imports this package and calls
// vm.UseCFileDescriptors(runtimefds.Free) first of all, which has the
// runtime make darwin's pipe before it frees the numbers. The library does
// not: the descriptors of a Go program that embeds orochi are that program's
// own matter.
//
// Nothing here is needed for a program to run. Where a step fails, or a
// later version of Go does something else, the runtime's descriptors have
// low numbers, and runtime_owns_fd, which asks the runtime for them, keeps
// them open all the same.
package runtimefds
