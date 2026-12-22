//go:build darwin

package vm

import (
	"fmt"
	"os"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"
)

func init() {
	signalChildModes["intrfd"] = signalIntrFdChild
}

// TestSignalInterruptFdReused checks the interrupt fd of the run
// (signalmodule_eintr.go) when the program closes its pipe and moves a new
// pipe to its numbers, which darwin gives the inode numbers of the pipe
// just closed: a signal writes nothing to the program's pipe, and the next
// wait makes a new pipe, leaving the program's open.
func TestSignalInterruptFdReused(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "intrfd", "")
	want := "same numbers and inodes\n" +
		"program's pipe empty\n" +
		"new pipe\n" +
		"program's pipe open and empty\n" +
		"new pipe written\n" +
		fmt.Sprintf("handled [%d, %d]\n", unix.SIGUSR1, unix.SIGUSR1)
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("got %q, %q, %s; want %q, \"\", exit 0", out, errOut, end, want)
	}
}

// signalIntrFdChild makes the run's interrupt fd, closes its ends and makes
// a pipe at once, which takes their inode numbers, and which it gives their
// numbers; then it
// sends itself SIGUSR1, whose handler appends to got, and makes the run's
// interrupt fd again, as a wait does.
func signalIntrFdChild() {
	ts := signalStart()
	run := func(src string) {
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			os.Exit(1)
		}
	}
	run("import _signal as signal\ngot = []\nsignal.signal(signal.SIGUSR1, lambda n, f: got.append(n))\n")
	state := sighub_state(ts.interp)
	ends := func() ([2]int, [2]fd_identity) {
		state.intr.mu.Lock()
		defer state.intr.mu.Unlock()
		return state.intr.fd, state.intr.id
	}
	if eintr_start(ts).intr_fd() < 0 {
		fmt.Println("no interrupt fd")
		os.Exit(1)
	}
	old, oldid := ends()

	// darwin numbers a pipe's inodes after its address in the kernel: a
	// pipe made right after one is closed takes its memory, so its inode
	// numbers too.
	runtime.LockOSThread()
	var p [2]int
	same := false
	q := old
	for try := 0; try < 100 && !same; try++ {
		unix.Close(q[0])
		unix.Close(q[1])
		if err := unix.Pipe(p[:]); err != nil {
			fmt.Println("pipe:", err)
			os.Exit(1)
		}
		for i := range p {
			// The run keeps its fd above the numbers that a pipe takes.
			if p[i] != old[i] {
				if err := unix.Dup2(p[i], old[i]); err != nil {
					fmt.Println("dup2:", err)
					os.Exit(1)
				}
				unix.Close(p[i])
				p[i] = old[i]
			}
		}
		id0, _ := fd_identity_of(p[0])
		id1, _ := fd_identity_of(p[1])
		same = p == old && id0 == oldid[0] && id1 == oldid[1]
		q = p
	}
	runtime.UnlockOSThread()
	if !same {
		fmt.Println("darwin gave the pipe other inode numbers")
		os.Exit(1)
	}
	fmt.Println("same numbers and inodes")
	unix.SetNonblock(p[0], true)
	empty := func() bool {
		var b [8]byte
		_, err := unix.Read(p[0], b[:])
		return err == unix.EAGAIN
	}

	// The trip writes to the run's interrupt fd, when the run has one:
	// _PyOS_Kill returns once the hub tripped the signal.
	_PyOS_Kill(unix.Getpid(), int(unix.SIGUSR1))
	PyErr_CheckSignals(ts)
	if empty() {
		fmt.Println("program's pipe empty")
	} else {
		fmt.Println("program's pipe written")
	}

	e := eintr_start(ts)
	if e.intr_fd() < 0 {
		fmt.Println("no interrupt fd")
		os.Exit(1)
	}
	cur, _ := ends()
	if cur[0] != p[0] && cur[1] != p[1] && cur[0] != p[1] && cur[1] != p[0] {
		fmt.Println("new pipe")
	} else {
		fmt.Println("same pipe")
	}
	_, err0 := unix.FcntlInt(uintptr(p[0]), unix.F_GETFD, 0)
	_, err1 := unix.FcntlInt(uintptr(p[1]), unix.F_GETFD, 0)
	if err0 == nil && err1 == nil && empty() {
		fmt.Println("program's pipe open and empty")
	} else {
		fmt.Println("program's pipe closed or written", err0, err1)
	}

	// A trip writes to the new pipe.
	_PyOS_Kill(unix.Getpid(), int(unix.SIGUSR1))
	PyErr_CheckSignals(ts)
	var b [8]byte
	if n, err := unix.Read(cur[0], b[:]); err == nil && n > 0 && empty() {
		fmt.Println("new pipe written")
	} else {
		fmt.Println("new pipe not written", n, err)
	}
	run("print('handled', got, flush=True)\n")
	Py_FinalizeEx(ts)
}
