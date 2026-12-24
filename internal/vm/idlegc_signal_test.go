//go:build darwin || linux

package vm

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func init() {
	signalChildModes["wake"] = signalWakeChild
}

// TestIdleRunAfterHandlerRaised: what the program dropped is finalized while it
// waits, also when the handler of the last signal raised an exception, which
// leaves the flag of the signals set though none waits for its handler. The
// read ends when the finalizer closes the other end of the pipe.
func TestIdleRunAfterHandlerRaised(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os
class Closer:
    def __init__(self, fd):
        self.fd = fd
    def __del__(self):
        os.close(self.fd)
def dropped():
    r, w = os.pipe()
    Closer(w)
    return r
def handler(n, frame):
    raise KeyError(n)
signal.signal(signal.SIGUSR1, handler)
for i in range(2):
    try:
        signal.raise_signal(signal.SIGUSR1)
    except KeyError as e:
        print(e)
    print(os.read(dropped(), 1))
`)
}

// signalCallsPrelude defines calls(f, args, ...), which makes calls that look at no
// signal in between, as no Python code runs. interrupt_main trips a signal that
// interrupts no wait.
const signalCallsPrelude = `
import _signal, functools, operator, os, select, socket, threading
from _thread import interrupt_main
U1, U2 = signal.SIGUSR1, signal.SIGUSR2
seen = []
def calls(*fs):
    return list(map(operator.call, [functools.partial(*f) for f in fs]))
def noting(n, frame):
    seen.append(n)
def raising(n, frame):
    raise KeyError(n)
signal.signal(U1, raising)
signal.signal(U2, noting)
`

// TestSignalAfterHandlerRaised: the handler of a signal that came with one whose
// handler raises an exception runs soon after it, whatever ran the first, and what the
// program drops then is finalized while it waits.
func TestSignalAfterHandlerRaised(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", signalCallsPrelude+`
class Closer:
    def __init__(self, fd):
        self.fd = fd
    def __del__(self):
        os.close(self.fd)
def dropped():
    r, w = os.pipe()
    Closer(w)
    return r
look = _signal.pthread_sigmask, signal.SIG_BLOCK, [] # C code that looks at the signals
for last in [look], []:
    try:
        calls((interrupt_main, U1), (interrupt_main, U2), *last)
    except KeyError as e:
        first = e
    for i in range(10):
        pass
    print(seen, first)
    seen.clear()
    print(os.read(dropped(), 1))
`)
}

// TestIdleRunWhileHandlerWaits: a signal that interrupts no wait has come, whose
// handler runs after the wait. Meanwhile the files and sockets are closed that the
// program dropped, for which it waits.
func TestIdleRunWhileHandlerWaits(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", signalCallsPrelude+`
def file():
    r, w = os.pipe()
    open(w, 'wb', buffering=0)
    return r
def sock():
    a, b = socket.socketpair()
    return a.detach()
def ends(fd): # a lock that a thread releases when it has read the end of fd
    lock = threading.Lock()
    lock.acquire()
    threading.Thread(target=lambda: (os.read(fd, 1), lock.release()), daemon=True).start()
    return lock
trip = interrupt_main, U2
for dropped in file, sock:
    print(calls(trip, (os.read, dropped(), 1))[1], seen)
    print(len(calls(trip, (select.select, [dropped()], [], []))[1][0]), seen)
    print(calls(trip, (ends(dropped()).acquire,))[1], seen)
`)
}

// TestSignalWakeWaitsForHandlers: the wake for the finalizers leaves the wait
// alone while a signal waits for its handler, and only then.
func TestSignalWakeWaitsForHandlers(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "wake", "")
	want := "raised: flag 1, 1 wakes\nwaiting: flag 1, 0 wakes\nran: flag 0, 1 wakes\n"
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("got %q, %q, %s; want %q, \"\", exit 0", out, errOut, end, want)
	}
}

func signalWakeChild() {
	ts := signalStart()
	run := func(src string) {
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			os.Exit(1)
		}
	}
	state := sighub_state(ts.interp)
	wake := func(what string) {
		n := state.wakes.Load()
		state.signal_wake()
		fmt.Printf("%s: flag %d, %d wakes\n", what, state.is_tripped.Load(), state.wakes.Load()-n)
	}
	run(`
import signal
def handler(n, frame):
    raise KeyError(n)
signal.signal(signal.SIGUSR1, handler)
try:
    signal.raise_signal(signal.SIGUSR1)
except KeyError:
    pass
`)
	wake("raised")
	trip_signal(state, int(unix.SIGUSR1), 0)
	wake("waiting")
	if _PyErr_CheckSignals(ts) == 0 {
		os.Exit(1)
	}
	PyErr_Clear(ts)
	if _PyErr_CheckSignals(ts) != 0 {
		os.Exit(1)
	}
	wake("ran")
	Py_FinalizeEx(ts)
}
