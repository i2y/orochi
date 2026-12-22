//go:build darwin || linux

// os.chroot, os.sync and os.lockf of Modules/posixmodule.c and
// Modules/clinic/posixmodule.c.h (3.15.3). The function lockf is in
// posixmodule_sync_darwin.go and posixmodule_sync_linux.go.
//
// orochi: an interpreter with a sandbox has no chroot and no sync, which
// reach the whole process and the whole system (sandboxForbid).

package vm

import (
	"time"

	"golang.org/x/sys/unix"
)

// The commands of lockf (<unistd.h>).
const (
	unix_F_ULOCK = 0
	unix_F_LOCK  = 1
	unix_F_TLOCK = 2
	unix_F_TEST  = 3
)

// os_chroot_impl is os.chroot (HAVE_CHROOT).
func os_chroot_impl(ts *ThreadState, module Value, path *path_t) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts) // orochi: the whole process (sandbox.go)
	}
	_save := PyEval_SaveThread(ts)
	res := posix_result(ts, unix.Chroot(*path.narrow))
	PyEval_RestoreThread(_save)
	if res < 0 {
		return path_error(ts, path)
	}
	return Py_None
}

// os_sync_impl is os.sync (HAVE_SYNC).
func os_sync_impl(ts *ThreadState, module Value) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts) // orochi: every file system (sandbox.go)
	}
	_save := PyEval_SaveThread(ts)
	unix.Sync()
	PyEval_RestoreThread(_save)
	return Py_None
}

// lock_intr makes a call that waits for the lock of a file: block is the
// call and try the one that does not wait. Both return 0, or -1 with
// ts.errno set. e interrupts the wait, and the result is -1 with EINTR then.
// orochi: no signal interrupts a system call (signalmodule_eintr.go) and
// nothing tells when a lock is free, so the wait asks for it again and
// again. The kernel does not know that the process waits then: two
// processes that wait for each other's locks go on until they are
// interrupted, where one of them has EDEADLK in C (fcntl(2)).
func lock_intr(ts *ThreadState, e eintr, try, block func() int) int {
	if e.none() {
		return block()
	}
	const longest = 50 * time.Millisecond
	for delay := time.Millisecond; ; delay = min(2*delay, longest) {
		if ret := try(); ret == 0 {
			return ret
		}
		switch ts.errno {
		case EAGAIN:
		case int(unix.EACCES):
			// Of some file systems for a lock of another process too.
			return block()
		default:
			return -1
		}
		ev := e.event()
		if e.interrupted() {
			ts.errno = EINTR
			return -1
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ev:
			timer.Stop()
		}
	}
}

// os_lockf_impl is os.lockf (HAVE_LOCKF).
func os_lockf_impl(ts *ThreadState, module Value, fd int, command int, length int64) Value {
	if PySys_Audit(ts, "os.lockf", fd, command, length) < 0 {
		return NULL
	}

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	e := eintr_start_restartable(ts)
	_save := PyEval_SaveThread(ts)
	call := func() int { return posix_result(ts, lockf(fd, command, length)) }
	var res int
	if command == unix_F_LOCK {
		try := func() int { return posix_result(ts, lockf(fd, unix_F_TLOCK, length)) }
		res = lock_intr(ts, e, try, call)
	} else {
		res = call()
	}
	PyEval_RestoreThread(_save)

	if res < 0 {
		return posix_error(ts)
	}

	return Py_None
}

const os_chroot__doc__ = "chroot($module, /, path)\n" +
	"--\n" +
	"\n" +
	"Change root directory to path."

var OS_CHROOT_METHODDEF = PyMethodDef{MlName: "chroot", MlMeth: methFastcallKw(os_chroot), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_chroot__doc__}

var os_chroot_parser = _PyArg_Parser{keywords: []string{"path"}, fname: "chroot"}

// os_chroot parses the argument of chroot (Argument Clinic).
func os_chroot(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [1]Value
	path := PATH_T_INITIALIZE_P("chroot", "path", false, false, false, false)

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_chroot_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	return_value = os_chroot_impl(ts, module, &path)

exit:
	return return_value
}

const os_sync__doc__ = "sync($module, /)\n" +
	"--\n" +
	"\n" +
	"Force write of everything to disk."

var OS_SYNC_METHODDEF = PyMethodDef{MlName: "sync", MlMeth: methNoargs(os_sync), MlFlags: METH_NOARGS, MlDoc: os_sync__doc__}

// os_sync is the wrapper of os.sync (Argument Clinic).
func os_sync(ts *ThreadState, module Value) Value {
	return os_sync_impl(ts, module)
}

const os_lockf__doc__ = "lockf($module, fd, command, length, /)\n" +
	"--\n" +
	"\n" +
	"Apply, test or remove a POSIX lock on an open file descriptor.\n" +
	"\n" +
	"  fd\n" +
	"    An open file descriptor.\n" +
	"  command\n" +
	"    One of F_LOCK, F_TLOCK, F_ULOCK or F_TEST.\n" +
	"  length\n" +
	"    The number of bytes to lock, starting at the current position."

var OS_LOCKF_METHODDEF = PyMethodDef{MlName: "lockf", MlMeth: methFastcall(os_lockf), MlFlags: METH_FASTCALL, MlDoc: os_lockf__doc__}

// os_lockf parses the arguments of lockf (Argument Clinic).
func os_lockf(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var command int
	var length int64

	if !_PyArg_CheckPositional(ts, "lockf", nargs, 3, 3) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	command = PyLong_AsInt(ts, args[1])
	if command == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if Py_off_t_converter(ts, args[2], &length) == 0 {
		goto exit
	}
	return_value = os_lockf_impl(ts, module, fd, command, length)

exit:
	return return_value
}
