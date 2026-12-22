//go:build darwin || linux

// The functions of Modules/posixmodule.c of CPython 3.15.3 for terminals
// and pseudo-terminals, with their Argument Clinic wrappers of
// Modules/clinic/posixmodule.c.h: os.ttyname, os.ctermid,
// os.posix_openpt, os.grantpt, os.unlockpt, os.ptsname and os.login_tty.
// os.openpty is in posixmodule.go. posixmodule_process_darwin.go and
// posixmodule_process_linux.go hold the C library functions.
//
// orochi:
//   - The C library's grantpt starts no program on darwin and linux, so
//     os.grantpt does not set SIGCHLD to SIG_DFL around it, which C does
//     for the systems whose grantpt runs a set-user-id program: the
//     interpreters of the process share the action.
//   - In a sandbox, the descriptors are the code's own (sandbox_fds.go),
//     and login_tty, which starts a session, raises PermissionError.

package vm

import "golang.org/x/sys/unix"

const os_ttyname__doc__ = "ttyname($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Return the name of the terminal device connected to 'fd'.\n" +
	"\n" +
	"  fd\n" +
	"    Integer file descriptor handle."

// os_ttyname_impl is os.ttyname (HAVE_TTYNAME_R).
func os_ttyname_impl(ts *ThreadState, module Value, fd int) Value {
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	// orochi: ttyname_r makes a buffer of sysconf(_SC_TTY_NAME_MAX) bytes.
	name, ret := ttyname_r(fd)
	if ret != 0 {
		ts.errno = ret
		return posix_error(ts)
	}
	return PyUnicode_DecodeFSDefault(ts, name)
}

// os_ttyname parses the argument of ttyname (METH_O).
func os_ttyname(ts *ThreadState, module Value, arg Value) Value {
	var fd int
	if !int_converter(ts, arg, &fd) {
		return NULL
	}
	return os_ttyname_impl(ts, module, fd)
}

const os_ctermid__doc__ = "ctermid($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the name of the controlling terminal for this process."

// os_ctermid is os.ctermid (HAVE_CTERMID, METH_NOARGS). orochi: the C
// library's ctermid gives _PATH_TTY on darwin and linux.
func os_ctermid(ts *ThreadState, module Value) Value {
	return PyUnicode_DecodeFSDefault(ts, "/dev/tty")
}

const os_posix_openpt__doc__ = "posix_openpt($module, oflag, /)\n" +
	"--\n" +
	"\n" +
	"Open and return a file descriptor for a master pseudo-terminal device.\n" +
	"\n" +
	"Performs a posix_openpt() C function call. The oflag argument is used to\n" +
	"set file status flags and file access modes as specified in the manual\n" +
	"page of posix_openpt() of your system."

// os_posix_openpt_impl is os.posix_openpt (HAVE_POSIX_OPENPT).
func os_posix_openpt_impl(ts *ThreadState, module Value, oflag int) int {
	// OpenBSD posix_openpt() rejects any flag other than O_RDWR and
	// O_NOCTTY; the fd is made non-inheritable below in any case.
	oflag |= unix.O_CLOEXEC

	// orochi: the flags of posix_openpt(3) (sandbox.go).
	if sandboxDeniesFlags(ts, oflag, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK) {
		return -1
	}
	fd := posix_result_n[int](ts)(posix_openpt(oflag))
	if fd == -1 {
		posix_error(ts)
		return -1
	}

	// Just in case, likely a no-op given O_CLOEXEC above.
	if _Py_set_inheritable(ts, fd, 0, nil) < 0 {
		unix.Close(fd)
		return -1
	}

	// orochi: the code's descriptor (sandbox_fds.go).
	sandboxFdAdd(ts, fd)
	return fd
}

// os_posix_openpt parses the argument of posix_openpt (METH_O).
func os_posix_openpt(ts *ThreadState, module Value, arg Value) Value {
	var oflag int
	if !int_converter(ts, arg, &oflag) {
		return NULL
	}
	_return_value := os_posix_openpt_impl(ts, module, oflag)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(_return_value))
}

const os_grantpt__doc__ = "grantpt($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Grant access to the slave pseudo-terminal device.\n" +
	"\n" +
	"  fd\n" +
	"    File descriptor of a master pseudo-terminal device.\n" +
	"\n" +
	"Performs a grantpt() C function call."

// os_grantpt_impl is os.grantpt (HAVE_GRANTPT).
func os_grantpt_impl(ts *ThreadState, module Value, fd int) Value {
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if posix_result(ts, grantpt(fd)) == -1 {
		return posix_error(ts)
	}
	return Py_None
}

// os_grantpt parses the argument of grantpt (METH_O).
func os_grantpt(ts *ThreadState, module Value, arg Value) Value {
	fd := PyObject_AsFileDescriptor(ts, arg)
	if fd < 0 {
		return NULL
	}
	return os_grantpt_impl(ts, module, fd)
}

const os_unlockpt__doc__ = "unlockpt($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Unlock a pseudo-terminal master/slave pair.\n" +
	"\n" +
	"  fd\n" +
	"    File descriptor of a master pseudo-terminal device.\n" +
	"\n" +
	"Performs an unlockpt() C function call."

// os_unlockpt_impl is os.unlockpt (HAVE_UNLOCKPT).
func os_unlockpt_impl(ts *ThreadState, module Value, fd int) Value {
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if posix_result(ts, unlockpt(fd)) == -1 {
		return posix_error(ts)
	}
	return Py_None
}

// os_unlockpt parses the argument of unlockpt (METH_O).
func os_unlockpt(ts *ThreadState, module Value, arg Value) Value {
	fd := PyObject_AsFileDescriptor(ts, arg)
	if fd < 0 {
		return NULL
	}
	return os_unlockpt_impl(ts, module, fd)
}

const os_ptsname__doc__ = "ptsname($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Return the name of the slave pseudo-terminal device.\n" +
	"\n" +
	"  fd\n" +
	"    File descriptor of a master pseudo-terminal device.\n" +
	"\n" +
	"If the ptsname_r() C function is available, it is called;\n" +
	"otherwise, performs a ptsname() C function call."

// os_ptsname_impl is os.ptsname (HAVE_PTSNAME_R).
func os_ptsname_impl(ts *ThreadState, module Value, fd int) Value {
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	name, ret := ptsname_r(fd)
	if ret != 0 {
		ts.errno = ret
		return posix_error(ts)
	}
	return PyUnicode_DecodeFSDefault(ts, name)
}

// os_ptsname parses the argument of ptsname (METH_O).
func os_ptsname(ts *ThreadState, module Value, arg Value) Value {
	fd := PyObject_AsFileDescriptor(ts, arg)
	if fd < 0 {
		return NULL
	}
	return os_ptsname_impl(ts, module, fd)
}

const os_login_tty__doc__ = "login_tty($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Prepare the tty of which fd is a file descriptor for a new login session.\n" +
	"\n" +
	"Make the calling process a session leader; make the tty the\n" +
	"controlling tty, the stdin, the stdout, and the stderr of the\n" +
	"calling process; close fd."

// os_login_tty_impl is os.login_tty (HAVE_LOGIN_TTY).
func os_login_tty_impl(ts *ThreadState, module Value, fd int) Value {
	if ts.interp.sandbox != nil {
		// orochi: the session and the standard streams are the process's.
		return sandboxForbid(ts)
	}
	if !sandboxFdUse(ts, fd) { // orochi: runtime_fds.go
		return NULL
	}
	if posix_result(ts, login_tty(fd)) == -1 {
		return posix_error(ts)
	}
	return Py_None
}

// os_login_tty parses the argument of login_tty (METH_O).
func os_login_tty(ts *ThreadState, module Value, arg Value) Value {
	fd := PyObject_AsFileDescriptor(ts, arg)
	if fd < 0 {
		return NULL
	}
	return os_login_tty_impl(ts, module, fd)
}

// posix_tty_methods are the methods of this file (posix_methods).
var posix_tty_methods = []PyMethodDef{
	{MlName: "ttyname", MlMeth: methO(os_ttyname), MlFlags: METH_O, MlDoc: os_ttyname__doc__},
	{MlName: "ctermid", MlMeth: methNoargs(os_ctermid), MlFlags: METH_NOARGS, MlDoc: os_ctermid__doc__},
	{MlName: "posix_openpt", MlMeth: methO(os_posix_openpt), MlFlags: METH_O, MlDoc: os_posix_openpt__doc__},
	{MlName: "grantpt", MlMeth: methO(os_grantpt), MlFlags: METH_O, MlDoc: os_grantpt__doc__},
	{MlName: "unlockpt", MlMeth: methO(os_unlockpt), MlFlags: METH_O, MlDoc: os_unlockpt__doc__},
	{MlName: "ptsname", MlMeth: methO(os_ptsname), MlFlags: METH_O, MlDoc: os_ptsname__doc__},
	{MlName: "login_tty", MlMeth: methO(os_login_tty), MlFlags: METH_O, MlDoc: os_login_tty__doc__},
}
