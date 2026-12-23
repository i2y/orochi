//go:build darwin || linux

package vm

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestGreenletsPinDescriptors: the socket calls of two greenlets that Python
// code interrupts do not end in the reverse order of their begin. Each closes
// the descriptor that its own address names, and no other. A sandbox makes such
// descriptors on linux only: here they are those of a pipe.
func TestGreenletsPinDescriptors(t *testing.T) {
	ts := newInitializedThreadState(t)
	if m := PyInit__greenlet(ts); m.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	isOpen := func(fd int) bool {
		_, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		return err == nil
	}
	greenlet := func(run func(ts *ThreadState)) Value {
		f := PyCFunction_NewEx(&PyMethodDef{MlName: "run", MlFlags: METH_FASTCALL, MlMeth: methFastcall(func(ts *ThreadState, self Value, args []Value) Value {
			run(ts)
			return Py_None
		})}, NULL, NULL)
		return PyObject_CallFunctionObjArgs(ts, valueOf(greenletModuleStateOf(ts).greenletType), f)
	}
	switchTo := func(ts *ThreadState, g Value) {
		if PyObject_CallMethodNoArgs(ts, g, PyUnicode_FromString("switch")).IsNULL() {
			t.Error(formatExceptionForPanic(ts))
		}
	}
	var fds [3]int
	if err := unix.Pipe(fds[:2]); err != nil {
		t.Fatal(err)
	}
	var err error
	if fds[2], err = unix.Dup(fds[1]); err != nil {
		t.Fatal(err)
	}
	// call is a socket call: during is the code that runs between the check of
	// its address and the system call.
	call := func(ts *ThreadState, fd int, during func()) {
		defer sandboxUnpin(ts, len(ts.sandboxPins))
		ts.sandboxPins = append(ts.sandboxPins, fd)
		during()
		if !isOpen(fd) {
			t.Errorf("the descriptor %d is closed during its call", fd)
		}
	}
	main := valueOf(greenletCurrent(ts).current)
	var a, b Value
	a = greenlet(func(ts *ThreadState) {
		call(ts, fds[0], func() { switchTo(ts, b) })
		if isOpen(fds[0]) || !isOpen(fds[1]) || !isOpen(fds[2]) {
			t.Error("the call of a did not close its own descriptor alone")
		}
	})
	b = greenlet(func(ts *ThreadState) {
		call(ts, fds[1], func() {
			call(ts, fds[2], func() { switchTo(ts, a) })
			if isOpen(fds[2]) || !isOpen(fds[1]) {
				t.Error("the inner call of b did not close its own descriptor alone")
			}
			switchTo(ts, main)
		})
	})
	switchTo(ts, a) // a begins, b begins, a ends
	switchTo(ts, b)
	if n := len(ts.sandboxPins); n != 0 {
		t.Errorf("%d descriptors of a and b are left with the main greenlet", n)
	}
	switchTo(ts, b)
	if isOpen(fds[1]) {
		t.Error("the call of b left its descriptor open")
	}
}
