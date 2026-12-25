// The locks that a mistake in orochi's own code must not leave locked: orochi's
// own, with no counterpart in CPython, where a mistake ends the process.
//
// A panic of Go ends the run in which it happens, and nothing else of the process
// (runtime_end.go). A mutex of the process that the panic left locked would stop
// every other interpreter, and one of the run that a goroutine of Go's own takes
// too, or the hub of the signals, would stop the finalizers or the signals of the
// whole program. So the critical sections of these either have nothing in them that
// can panic, only assignments, comparisons, atomics and appends, or unlock in a
// deferred call, as with_lock does. What they guard is whole after a panic at any
// place: a section makes a value aside and publishes it in one step, or a deferred
// call puts it right.

package vm

import "sync"

// with_lock calls f with mu locked, for a part of a function.
func with_lock(mu sync.Locker, f func()) {
	mu.Lock()
	defer mu.Unlock()
	f()
}
