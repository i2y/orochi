//go:build darwin || linux

// The functions of Modules/posixmodule.c of CPython 3.15.3 for processes,
// process groups, sessions, priorities and user and group ids, with their
// Argument Clinic wrappers of Modules/clinic/posixmodule.c.h: os.abort,
// os.killpg, os.getpgid, os.getpgrp, os.setpgrp, os.setpgid, os.getsid,
// os.setsid, os.tcgetpgrp, os.tcsetpgrp, os.nice, os.getpriority,
// os.setpriority, os.setuid, os.seteuid, os.setgid, os.setegid,
// os.getgrouplist, os.initgroups, os.sched_get_priority_max,
// os.sched_get_priority_min and os.sched_yield.
// posixmodule_process_darwin.go and posixmodule_process_linux.go hold the
// C library functions that golang.org/x/sys/unix does not have, and
// posixmodule_sched_linux.go the functions that only linux has.
//
// orochi:
//   - In a sandbox (sandbox.go), the functions that change the process or
//     send signals raise PermissionError; those that only read are
//     allowed, as os.getppid is.
//   - On linux, the priority, the scheduling and the CPU affinity belong to
//     a thread, and a Python thread of orochi runs on any thread of the
//     process. So a change of the calling process (who or pid 0, or its
//     pid) is made in all its threads, where C changes the calling thread
//     (0) or the main one (posix_all_threads, posixmodule_process_linux.go).
//     A program with one thread sees no difference.

package vm

import (
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

// pid_t_converter is Argument Clinic's PyLong_AsPid of arg: false with an
// exception. orochi: pid_t is an int on darwin and linux.
func pid_t_converter(ts *ThreadState, arg Value, pid *int) bool {
	*pid = PyLong_AsInt(ts, arg)
	return *pid != -1 || PyErr_Occurred(ts) == nil
}

// int_converter is Argument Clinic's PyLong_AsInt of arg: false with an
// exception.
func int_converter(ts *ThreadState, arg Value, i *int) bool {
	*i = PyLong_AsInt(ts, arg)
	return *i != -1 || PyErr_Occurred(ts) == nil
}

/* --- os.abort and os.killpg ---------------------------------------------- */

const os_abort__doc__ = "abort($module, /)\n" +
	"--\n" +
	"\n" +
	"Abort the interpreter immediately.\n" +
	"\n" +
	"This function 'dumps core' or otherwise fails in the hardest way\n" +
	"possible on the hosting operating system.  This function never returns."

// os_abort_impl is os.abort.
func os_abort_impl(ts *ThreadState, module Value) Value {
	if ts.interp.sandbox != nil {
		// orochi: the process is the host's (sandbox.go).
		return sandboxForbid(ts)
	}
	faulthandler_abort(ts) // abort()
	/*NOTREACHED*/
	return NULL
}

// os_abort is the wrapper of abort (METH_NOARGS).
func os_abort(ts *ThreadState, module Value) Value {
	return os_abort_impl(ts, module)
}

const os_killpg__doc__ = "killpg($module, pgid, signal, /)\n" +
	"--\n" +
	"\n" +
	"Kill a process group with a signal."

// os_killpg_impl is os.killpg (HAVE_KILLPG).
func os_killpg_impl(ts *ThreadState, module Value, pgid int, signal int) Value {
	if PySys_Audit(ts, "os.killpg", pgid, signal) < 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: the processes are the host's (sandbox.go).
		return sandboxForbid(ts)
	}
	/* XXX some man pages make the `pgid` parameter an int, others
	   a pid_t. Since getpgrp() returns a pid_t, we assume killpg should
	   take the same type. Moreover, pid_t is always at least as wide as
	   int (else compilation of this module fails), which is safe. */
	// orochi: as os.kill, it waits for the hub to have a signal that the
	// process sends itself (_PyOS_Kill, signalmodule_unix.go).
	err := sighub_kill(signal, pgid == 0 || pgid == unix.Getpgrp(), func() error {
		return posix_killpg(pgid, signal)
	})
	if posix_result(ts, err) == -1 {
		return posix_error(ts)
	}
	return Py_None
}

// os_killpg parses the arguments of killpg (Argument Clinic).
func os_killpg(ts *ThreadState, module Value, args []Value) Value {
	var pgid, signal int
	if !_PyArg_CheckPositional(ts, "killpg", len(args), 2, 2) {
		return NULL
	}
	if !pid_t_converter(ts, args[0], &pgid) {
		return NULL
	}
	if !int_converter(ts, args[1], &signal) {
		return NULL
	}
	return os_killpg_impl(ts, module, pgid, signal)
}

/* --- process groups and sessions ----------------------------------------- */

const os_getpgid__doc__ = "getpgid($module, /, pid)\n" +
	"--\n" +
	"\n" +
	"Call the system call getpgid(), and return the result."

var os_getpgid_parser = _PyArg_Parser{keywords: []string{"pid"}, fname: "getpgid"}

// os_getpgid_impl is os.getpgid (HAVE_GETPGID).
func os_getpgid_impl(ts *ThreadState, module Value, pid int) Value {
	if sandboxDeniesPid(ts, pid) {
		return NULL
	}
	pgid := posix_result_n[int](ts)(unix.Getpgid(pid))
	if pgid < 0 {
		return posix_error(ts)
	}
	return PyLong_FromLong(int64(pgid)) // PyLong_FromPid
}

// os_getpgid parses the arguments of getpgid (Argument Clinic).
func os_getpgid(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var pid int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_getpgid_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !pid_t_converter(ts, args[0], &pid) {
		return NULL
	}
	return os_getpgid_impl(ts, module, pid)
}

const os_getpgrp__doc__ = "getpgrp($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the current process group id."

// os_getpgrp is os.getpgrp (HAVE_GETPGRP, METH_NOARGS).
func os_getpgrp(ts *ThreadState, module Value) Value {
	return PyLong_FromLong(int64(unix.Getpgrp())) // PyLong_FromPid
}

const os_setpgrp__doc__ = "setpgrp($module, /)\n" +
	"--\n" +
	"\n" +
	"Make the current process the leader of its process group."

// os_setpgrp_impl is os.setpgrp (HAVE_SETPGRP).
func os_setpgrp_impl(ts *ThreadState, module Value) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	// setpgrp(), which is setpgid(0, 0)
	if posix_result(ts, unix.Setpgid(0, 0)) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_setpgrp is the wrapper of setpgrp (METH_NOARGS).
func os_setpgrp(ts *ThreadState, module Value) Value {
	return os_setpgrp_impl(ts, module)
}

const os_setpgid__doc__ = "setpgid($module, pid, pgrp, /)\n" +
	"--\n" +
	"\n" +
	"Call the system call setpgid(pid, pgrp)."

// os_setpgid_impl is os.setpgid (HAVE_SETPGID).
func os_setpgid_impl(ts *ThreadState, module Value, pid int, pgrp int) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	if posix_result(ts, unix.Setpgid(pid, pgrp)) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_setpgid parses the arguments of setpgid (Argument Clinic).
func os_setpgid(ts *ThreadState, module Value, args []Value) Value {
	var pid, pgrp int
	if !_PyArg_CheckPositional(ts, "setpgid", len(args), 2, 2) {
		return NULL
	}
	if !pid_t_converter(ts, args[0], &pid) {
		return NULL
	}
	if !pid_t_converter(ts, args[1], &pgrp) {
		return NULL
	}
	return os_setpgid_impl(ts, module, pid, pgrp)
}

const os_getsid__doc__ = "getsid($module, pid, /)\n" +
	"--\n" +
	"\n" +
	"Call the system call getsid(pid) and return the result."

// os_getsid is os.getsid (HAVE_GETSID, METH_O).
func os_getsid(ts *ThreadState, module Value, arg Value) Value {
	var pid int
	if !pid_t_converter(ts, arg, &pid) {
		return NULL
	}
	if sandboxDeniesPid(ts, pid) {
		return NULL
	}
	sid := posix_result_n[int](ts)(unix.Getsid(pid))
	if sid < 0 {
		return posix_error(ts)
	}
	return PyLong_FromLong(int64(sid))
}

const os_setsid__doc__ = "setsid($module, /)\n" +
	"--\n" +
	"\n" +
	"Call the system call setsid()."

// os_setsid_impl is os.setsid (HAVE_SETSID).
func os_setsid_impl(ts *ThreadState, module Value) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	if posix_result_n[int](ts)(unix.Setsid()) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_setsid is the wrapper of setsid (METH_NOARGS).
func os_setsid(ts *ThreadState, module Value) Value {
	return os_setsid_impl(ts, module)
}

const os_tcgetpgrp__doc__ = "tcgetpgrp($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Return the process group associated with the terminal specified by fd."

// os_tcgetpgrp_impl is os.tcgetpgrp (HAVE_TCGETPGRP).
func os_tcgetpgrp_impl(ts *ThreadState, module Value, fd int) Value {
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	pgid := posix_result_n[int](ts)(tcgetpgrp(fd))
	if pgid < 0 {
		return posix_error(ts)
	}
	return PyLong_FromLong(int64(pgid)) // PyLong_FromPid
}

// os_tcgetpgrp parses the argument of tcgetpgrp (METH_O).
func os_tcgetpgrp(ts *ThreadState, module Value, arg Value) Value {
	var fd int
	if !int_converter(ts, arg, &fd) {
		return NULL
	}
	return os_tcgetpgrp_impl(ts, module, fd)
}

const os_tcsetpgrp__doc__ = "tcsetpgrp($module, fd, pgid, /)\n" +
	"--\n" +
	"\n" +
	"Set the process group associated with the terminal specified by fd."

// os_tcsetpgrp_impl is os.tcsetpgrp (HAVE_TCSETPGRP).
func os_tcsetpgrp_impl(ts *ThreadState, module Value, fd int, pgid int) Value {
	if ts.interp.sandbox != nil {
		// orochi: as fcntl.ioctl refuses TIOCSPGRP (sandbox.go).
		return sandboxForbid(ts)
	}
	if !sandboxFdUse(ts, fd) { // orochi: runtime_fds.go
		return NULL
	}
	if posix_result(ts, tcsetpgrp(fd, pgid)) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_tcsetpgrp parses the arguments of tcsetpgrp (Argument Clinic).
func os_tcsetpgrp(ts *ThreadState, module Value, args []Value) Value {
	var fd, pgid int
	if !_PyArg_CheckPositional(ts, "tcsetpgrp", len(args), 2, 2) {
		return NULL
	}
	if !int_converter(ts, args[0], &fd) {
		return NULL
	}
	if !pid_t_converter(ts, args[1], &pgid) {
		return NULL
	}
	return os_tcsetpgrp_impl(ts, module, fd, pgid)
}

/* --- priorities ---------------------------------------------------------- */

const os_nice__doc__ = "nice($module, increment, /)\n" +
	"--\n" +
	"\n" +
	"Add increment to the priority of process and return the new priority."

// os_nice_impl is os.nice (HAVE_NICE).
func os_nice_impl(ts *ThreadState, module Value, increment int) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}

	/* There are two flavours of 'nice': one that returns the new
	   priority (as required by almost all standards out there) and the
	   Linux/FreeBSD one, which returns '0' on success and advices
	   the use of getpriority() to get the new priority.

	   If we are of the nice family that returns the new priority, we
	   need to clear errno before the call, and check if errno is filled
	   before calling posix_error() on a returnvalue of -1, because the
	   -1 may be the actual new priority! */

	value, errno := posix_nice(increment)
	if value == -1 && errno != 0 {
		/* either nice() or getpriority() returned an error */
		ts.errno = errno
		return posix_error(ts)
	}
	return PyLong_FromLong(int64(value))
}

// os_nice parses the argument of nice (METH_O).
func os_nice(ts *ThreadState, module Value, arg Value) Value {
	var increment int
	if !int_converter(ts, arg, &increment) {
		return NULL
	}
	return os_nice_impl(ts, module, increment)
}

const os_getpriority__doc__ = "getpriority($module, /, which, who)\n" +
	"--\n" +
	"\n" +
	"Return program scheduling priority."

var os_getpriority_parser = _PyArg_Parser{keywords: []string{"which", "who"}, fname: "getpriority"}

// os_getpriority_impl is os.getpriority (HAVE_GETPRIORITY).
func os_getpriority_impl(ts *ThreadState, module Value, which int, who int) Value {
	// orochi: the own process and the own process group only; a user is a
	// question about other processes (sandboxDeniesPid).
	if sb := ts.interp.sandbox; sb != nil && !sb.exec {
		own := which == unix.PRIO_PROCESS && who == os.Getpid() ||
			which == unix.PRIO_PGRP && who == unix.Getpgrp()
		if which != unix.PRIO_PROCESS && which != unix.PRIO_PGRP || who != 0 && !own {
			return sandboxForbid(ts)
		}
	}
	retval, errno := posix_getpriority(which, who)
	if errno != 0 {
		ts.errno = errno
		return posix_error(ts)
	}
	return PyLong_FromLong(int64(retval))
}

// os_getpriority parses the arguments of getpriority (Argument Clinic).
func os_getpriority(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	var which, who int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_getpriority_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !int_converter(ts, args[0], &which) {
		return NULL
	}
	if !int_converter(ts, args[1], &who) {
		return NULL
	}
	return os_getpriority_impl(ts, module, which, who)
}

const os_setpriority__doc__ = "setpriority($module, /, which, who, priority)\n" +
	"--\n" +
	"\n" +
	"Set program scheduling priority."

var os_setpriority_parser = _PyArg_Parser{keywords: []string{"which", "who", "priority"}, fname: "setpriority"}

// os_setpriority_impl is os.setpriority (HAVE_SETPRIORITY).
func os_setpriority_impl(ts *ThreadState, module Value, which int, who int, priority int) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	if posix_result(ts, posix_setpriority(which, who, priority)) == -1 {
		return posix_error(ts)
	}
	return Py_None
}

// os_setpriority parses the arguments of setpriority (Argument Clinic).
func os_setpriority(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	var which, who, priority int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_setpriority_parser,
		/*minpos*/ 3 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !int_converter(ts, args[0], &which) {
		return NULL
	}
	if !int_converter(ts, args[1], &who) {
		return NULL
	}
	if !int_converter(ts, args[2], &priority) {
		return NULL
	}
	return os_setpriority_impl(ts, module, which, who, priority)
}

/* --- scheduling ---------------------------------------------------------- */

const os_sched_get_priority_max__doc__ = "sched_get_priority_max($module, /, policy)\n" +
	"--\n" +
	"\n" +
	"Get the maximum scheduling priority for policy."

var os_sched_get_priority_max_parser = _PyArg_Parser{keywords: []string{"policy"}, fname: "sched_get_priority_max"}

// os_sched_get_priority_max_impl is os.sched_get_priority_max
// (HAVE_SCHED_GET_PRIORITY_MAX).
func os_sched_get_priority_max_impl(ts *ThreadState, module Value, policy int) Value {
	/* make sure that errno is cleared before the call */
	max, errno := sched_get_priority_max(policy)
	if max == -1 && errno != 0 {
		ts.errno = errno
		return posix_error(ts)
	}
	return PyLong_FromLong(int64(max))
}

// os_sched_get_priority_max parses the arguments of
// sched_get_priority_max (Argument Clinic).
func os_sched_get_priority_max(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var policy int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_sched_get_priority_max_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !int_converter(ts, args[0], &policy) {
		return NULL
	}
	return os_sched_get_priority_max_impl(ts, module, policy)
}

const os_sched_get_priority_min__doc__ = "sched_get_priority_min($module, /, policy)\n" +
	"--\n" +
	"\n" +
	"Get the minimum scheduling priority for policy."

var os_sched_get_priority_min_parser = _PyArg_Parser{keywords: []string{"policy"}, fname: "sched_get_priority_min"}

// os_sched_get_priority_min_impl is os.sched_get_priority_min
// (HAVE_SCHED_GET_PRIORITY_MAX).
func os_sched_get_priority_min_impl(ts *ThreadState, module Value, policy int) Value {
	/* make sure that errno is cleared before the call */
	min, errno := sched_get_priority_min(policy)
	if min == -1 && errno != 0 {
		ts.errno = errno
		return posix_error(ts)
	}
	return PyLong_FromLong(int64(min))
}

// os_sched_get_priority_min parses the arguments of
// sched_get_priority_min (Argument Clinic).
func os_sched_get_priority_min(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var policy int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_sched_get_priority_min_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !int_converter(ts, args[0], &policy) {
		return NULL
	}
	return os_sched_get_priority_min_impl(ts, module, policy)
}

const os_sched_yield__doc__ = "sched_yield($module, /)\n" +
	"--\n" +
	"\n" +
	"Voluntarily relinquish the CPU."

// os_sched_yield_impl is os.sched_yield. orochi: the threads of Python are
// goroutines, so the thread yields to them with runtime.Gosched, which
// gives the CPU to the other goroutines that wait for one.
func os_sched_yield_impl(ts *ThreadState, module Value) Value {
	_save := PyEval_SaveThread(ts)
	runtime.Gosched() // sched_yield()
	PyEval_RestoreThread(_save)
	return Py_None
}

// os_sched_yield is the wrapper of sched_yield (METH_NOARGS).
func os_sched_yield(ts *ThreadState, module Value) Value {
	return os_sched_yield_impl(ts, module)
}

/* --- user and group ids -------------------------------------------------- */

const os_setuid__doc__ = "setuid($module, uid, /)\n" +
	"--\n" +
	"\n" +
	"Set the current process's user id."

// os_setuid_impl is os.setuid (HAVE_SETUID). orochi: on linux, the
// functions of golang.org/x/sys/unix change the ids of all the threads, as
// the C library's do (posixmodule_setids_unix.go).
func os_setuid_impl(ts *ThreadState, module Value, uid uint32) Value {
	if ts.interp.sandbox != nil {
		// orochi: the ids are the whole process's (sandbox.go).
		return sandboxForbid(ts)
	}
	if posix_result(ts, unix.Setuid(int(uid))) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_setuid parses the argument of setuid (METH_O).
func os_setuid(ts *ThreadState, module Value, arg Value) Value {
	var uid uint32
	if _Py_Uid_Converter(ts, arg, &uid) == 0 {
		return NULL
	}
	return os_setuid_impl(ts, module, uid)
}

const os_seteuid__doc__ = "seteuid($module, euid, /)\n" +
	"--\n" +
	"\n" +
	"Set the current process's effective user id."

// os_seteuid_impl is os.seteuid (HAVE_SETEUID).
func os_seteuid_impl(ts *ThreadState, module Value, euid uint32) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	if posix_result(ts, posix_seteuid(euid)) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_seteuid parses the argument of seteuid (METH_O).
func os_seteuid(ts *ThreadState, module Value, arg Value) Value {
	var euid uint32
	if _Py_Uid_Converter(ts, arg, &euid) == 0 {
		return NULL
	}
	return os_seteuid_impl(ts, module, euid)
}

const os_setegid__doc__ = "setegid($module, egid, /)\n" +
	"--\n" +
	"\n" +
	"Set the current process's effective group id."

// os_setegid_impl is os.setegid (HAVE_SETEGID).
func os_setegid_impl(ts *ThreadState, module Value, egid uint32) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	if posix_result(ts, posix_setegid(egid)) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_setegid parses the argument of setegid (METH_O).
func os_setegid(ts *ThreadState, module Value, arg Value) Value {
	var egid uint32
	if _Py_Gid_Converter(ts, arg, &egid) == 0 {
		return NULL
	}
	return os_setegid_impl(ts, module, egid)
}

const os_setgid__doc__ = "setgid($module, gid, /)\n" +
	"--\n" +
	"\n" +
	"Set the current process's group id."

// os_setgid_impl is os.setgid (HAVE_SETGID).
func os_setgid_impl(ts *ThreadState, module Value, gid uint32) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	if posix_result(ts, unix.Setgid(int(gid))) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_setgid parses the argument of setgid (METH_O).
func os_setgid(ts *ThreadState, module Value, arg Value) Value {
	var gid uint32
	if _Py_Gid_Converter(ts, arg, &gid) == 0 {
		return NULL
	}
	return os_setgid_impl(ts, module, gid)
}

const os_getgrouplist__doc__ = "getgrouplist($module, user, group, /)\n" +
	"--\n" +
	"\n" +
	"Returns a list of groups to which a user belongs.\n" +
	"\n" +
	"  user\n" +
	"    username to lookup\n" +
	"  group\n" +
	"    base group id of the user"

// basegid_converter converts the group argument of getgrouplist and
// initgroups: an int on darwin, a gid_t elsewhere, as their prototypes
// have it.
func basegid_converter(ts *ThreadState, arg Value, gid *uint32) bool {
	if __APPLE__ {
		var i int
		if !int_converter(ts, arg, &i) {
			return false
		}
		*gid = uint32(int32(i))
		return true
	}
	return _Py_Gid_Converter(ts, arg, gid) != 0
}

// os_getgrouplist_impl is os.getgrouplist (HAVE_GETGROUPLIST).
func os_getgrouplist_impl(ts *ThreadState, module Value, user string, basegid uint32) Value {
	/*
	 * NGROUPS_MAX is defined by POSIX.1 as the maximum
	 * number of supplemental groups a users can belong to.
	 * We have to increment it by one because
	 * getgrouplist() returns both the supplemental groups
	 * and the primary group, i.e. all of the groups the
	 * user belongs to.
	 */
	// orochi: posix_getgrouplist grows the list as C's loop does.
	groups, ok := posix_getgrouplist(user, basegid, 1+posixsubprocess_MAX_GROUPS)
	if !ok {
		return PyErr_NoMemory(ts)
	}

	list := PyList_New(0).value()
	for _, gid := range groups {
		var o Value
		if __APPLE__ {
			// PyLong_FromUnsignedLong((unsigned long)groups[i]), of an int
			o = PyLong_FromUnsignedLong(uint64(int64(int32(gid))))
		} else {
			o = _PyLong_FromGid(gid)
		}
		if o.IsNULL() {
			return NULL
		}
		if PyList_Append(ts, list, o) < 0 {
			return NULL
		}
	}
	return list
}

// os_getgrouplist parses the arguments of getgrouplist (Argument Clinic).
func os_getgrouplist(ts *ThreadState, module Value, args []Value) Value {
	var user string
	var basegid uint32

	if !_PyArg_CheckPositional(ts, "getgrouplist", len(args), 2, 2) {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "getgrouplist", "argument 1", "str", args[0])
		return NULL
	}
	bytes := PyUnicode_AsUTF8String(ts, args[0]) // PyUnicode_AsUTF8AndSize
	if bytes.IsNULL() {
		return NULL
	}
	user = PyBytes_AS_STRING(bytes)
	if indexByte(user, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	if !basegid_converter(ts, args[1], &basegid) {
		return NULL
	}
	return os_getgrouplist_impl(ts, module, user, basegid)
}

const os_initgroups__doc__ = "initgroups($module, username, gid, /)\n" +
	"--\n" +
	"\n" +
	"Initialize the group access list.\n" +
	"\n" +
	"Call the system initgroups() to initialize the group access list with\n" +
	"all of the groups of which the specified username is a member, plus the\n" +
	"specified group id."

// os_initgroups_impl is os.initgroups (HAVE_INITGROUPS).
func os_initgroups_impl(ts *ThreadState, module Value, oname Value, gid uint32) Value {
	username := PyBytes_AS_STRING(oname)

	if ts.interp.sandbox != nil {
		// orochi: the groups are the whole process's (sandbox.go).
		return sandboxForbid(ts)
	}
	if posix_result(ts, posix_initgroups(username, gid)) == -1 {
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	return Py_None
}

// os_initgroups parses the arguments of initgroups (Argument Clinic).
func os_initgroups(ts *ThreadState, module Value, args []Value) Value {
	var oname Value
	var gid uint32

	if !_PyArg_CheckPositional(ts, "initgroups", len(args), 2, 2) {
		return NULL
	}
	if PyUnicode_FSConverter(ts, args[0], &oname) == 0 {
		return NULL
	}
	if !basegid_converter(ts, args[1], &gid) {
		return NULL
	}
	return os_initgroups_impl(ts, module, oname, gid)
}

// posix_process_methods are the methods of this file (posix_methods).
var posix_process_methods = []PyMethodDef{
	{MlName: "abort", MlMeth: methNoargs(os_abort), MlFlags: METH_NOARGS, MlDoc: os_abort__doc__},
	{MlName: "killpg", MlMeth: methFastcall(os_killpg), MlFlags: METH_FASTCALL, MlDoc: os_killpg__doc__},
	{MlName: "getpgid", MlMeth: methFastcallKw(os_getpgid), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_getpgid__doc__},
	{MlName: "getpgrp", MlMeth: methNoargs(os_getpgrp), MlFlags: METH_NOARGS, MlDoc: os_getpgrp__doc__},
	{MlName: "setpgrp", MlMeth: methNoargs(os_setpgrp), MlFlags: METH_NOARGS, MlDoc: os_setpgrp__doc__},
	{MlName: "setpgid", MlMeth: methFastcall(os_setpgid), MlFlags: METH_FASTCALL, MlDoc: os_setpgid__doc__},
	{MlName: "getsid", MlMeth: methO(os_getsid), MlFlags: METH_O, MlDoc: os_getsid__doc__},
	{MlName: "setsid", MlMeth: methNoargs(os_setsid), MlFlags: METH_NOARGS, MlDoc: os_setsid__doc__},
	{MlName: "tcgetpgrp", MlMeth: methO(os_tcgetpgrp), MlFlags: METH_O, MlDoc: os_tcgetpgrp__doc__},
	{MlName: "tcsetpgrp", MlMeth: methFastcall(os_tcsetpgrp), MlFlags: METH_FASTCALL, MlDoc: os_tcsetpgrp__doc__},
	{MlName: "nice", MlMeth: methO(os_nice), MlFlags: METH_O, MlDoc: os_nice__doc__},
	{MlName: "getpriority", MlMeth: methFastcallKw(os_getpriority), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_getpriority__doc__},
	{MlName: "setpriority", MlMeth: methFastcallKw(os_setpriority), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_setpriority__doc__},
	{MlName: "sched_get_priority_max", MlMeth: methFastcallKw(os_sched_get_priority_max), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_sched_get_priority_max__doc__},
	{MlName: "sched_get_priority_min", MlMeth: methFastcallKw(os_sched_get_priority_min), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_sched_get_priority_min__doc__},
	{MlName: "sched_yield", MlMeth: methNoargs(os_sched_yield), MlFlags: METH_NOARGS, MlDoc: os_sched_yield__doc__},
	{MlName: "setuid", MlMeth: methO(os_setuid), MlFlags: METH_O, MlDoc: os_setuid__doc__},
	{MlName: "seteuid", MlMeth: methO(os_seteuid), MlFlags: METH_O, MlDoc: os_seteuid__doc__},
	{MlName: "setegid", MlMeth: methO(os_setegid), MlFlags: METH_O, MlDoc: os_setegid__doc__},
	{MlName: "setgid", MlMeth: methO(os_setgid), MlFlags: METH_O, MlDoc: os_setgid__doc__},
	{MlName: "getgrouplist", MlMeth: methFastcall(os_getgrouplist), MlFlags: METH_FASTCALL, MlDoc: os_getgrouplist__doc__},
	{MlName: "initgroups", MlMeth: methFastcall(os_initgroups), MlFlags: METH_FASTCALL, MlDoc: os_initgroups__doc__},
}
