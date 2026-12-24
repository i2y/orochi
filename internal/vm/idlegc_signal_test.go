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
