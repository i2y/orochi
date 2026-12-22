//go:build darwin || linux

// Modules/termios.c: the termios module of CPython 3.15.3, translated
// function by function. orochi: the terminal operations are the ioctls
// of golang.org/x/sys/unix, as the task specifies; termios_darwin.go and
// termios_linux.go have what the C library's tc* functions of each
// platform do with them, and the constants of the platform headers.

package vm

const termios__doc__ = "This module provides an interface to the Posix calls for tty I/O control.\n" +
	"For a complete description of these calls, see the Posix or Unix manual\n" +
	"pages. It is only available for those Unix versions that support Posix\n" +
	"termios style tty I/O control.\n" +
	"\n" +
	"All functions in this module take a file descriptor fd as their first\n" +
	"argument. This can be an integer file descriptor, such as returned by\n" +
	"sys.stdin.fileno(), or a file object, such as sys.stdin itself."

// termiosmodulestate is the state of the termios module (CPython's
// termiosmodulestate): its exception.
type termiosmodulestate struct {
	TermiosError Value
}

// get_termios_state returns the state of the termios module module.
func get_termios_state(module Value) *termiosmodulestate {
	state := PyModule_GetState(nil, module)
	if state == nil {
		return nil
	}
	return state.(*termiosmodulestate)
}

const termios_tcgetattr__doc__ = "tcgetattr($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Get the tty attributes for file descriptor fd.\n" +
	"\n" +
	"Returns a list [iflag, oflag, cflag, lflag, ispeed, ospeed, cc]\n" +
	"where cc is a list of the tty special characters (each a string of\n" +
	"length 1, except the items with indices VMIN and VTIME, which are\n" +
	"integers when these fields are defined).  The interpretation of the\n" +
	"flags and the speeds as well as the indexing in the cc array must be\n" +
	"done using the symbolic constants defined in this module."

// termios_tcgetattr_impl is the implementation of termios.tcgetattr.
func termios_tcgetattr_impl(ts *ThreadState, module Value, fd int) Value {
	if !termios_hold(ts, module, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	state := get_termios_state(module)

	save := PyEval_SaveThread(ts)
	mode, errno := termiosTcgetattr(fd)
	PyEval_RestoreThread(save)
	if errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	ispeed := termiosCfgetispeed(mode)
	ospeed := termiosCfgetospeed(mode)

	cc := PyList_New(termiosNCCS).value()
	if cc.IsNULL() {
		return NULL
	}

	for i := 0; i < termiosNCCS; i++ {
		ch := string([]byte{mode.Cc[i]})
		v := PyBytes_FromStringAndSize(ch)
		if v.IsNULL() {
			return NULL
		}
		if PyList_SetItem(ts, cc, i, v) < 0 {
			return NULL
		}
	}

	/* Convert the MIN and TIME slots to integer.  On some systems, the
	   MIN and TIME slots are the same as the EOF and EOL slots.  So we
	   only do this in noncanonical input mode.  */
	if mode.Lflag&termiosICANON == 0 {
		v := PyLong_FromLong(int64(mode.Cc[termiosVMIN]))
		if v.IsNULL() {
			return NULL
		}
		if PyList_SetItem(ts, cc, termiosVMIN, v) < 0 {
			return NULL
		}
		v = PyLong_FromLong(int64(mode.Cc[termiosVTIME]))
		if v.IsNULL() {
			return NULL
		}
		if PyList_SetItem(ts, cc, termiosVTIME, v) < 0 {
			return NULL
		}
	}

	v := PyList_New(7).value()
	if v.IsNULL() {
		return NULL
	}

	ADD_LONG_ITEM := func(index int, val int64) bool {
		l := PyLong_FromLong(val)
		if l.IsNULL() {
			return false
		}
		return PyList_SetItem(ts, v, index, l) == 0
	}

	if !ADD_LONG_ITEM(0, int64(mode.Iflag)) ||
		!ADD_LONG_ITEM(1, int64(mode.Oflag)) ||
		!ADD_LONG_ITEM(2, int64(mode.Cflag)) ||
		!ADD_LONG_ITEM(3, int64(mode.Lflag)) ||
		!ADD_LONG_ITEM(4, int64(ispeed)) ||
		!ADD_LONG_ITEM(5, int64(ospeed)) {
		return NULL
	}

	if PyList_SetItem(ts, v, 6, cc) < 0 {
		return NULL
	}
	return v
}

// termios_hold holds fd, a descriptor of the code of a sandbox, until
// sandboxFdDone (sandbox_fds.go), or raises termios.error (EBADF) for a
// number that is not the code's.
func termios_hold(ts *ThreadState, module Value, fd int) bool {
	if sandboxFdHold(ts, fd) {
		return true
	}
	PyErr_SetFromErrno(ts, asType(get_termios_state(module).TermiosError), ts.errno)
	return false
}

// termios_fd is the clinic fildes converter of the termios methods.
func termios_fd(ts *ThreadState, arg Value) (int, bool) {
	fd := PyObject_AsFileDescriptor(ts, arg)
	if fd < 0 {
		return 0, false
	}
	return fd, true
}

// termios_tcgetattr is the clinic wrapper of termios.tcgetattr (METH_O).
func termios_tcgetattr(ts *ThreadState, module, arg Value) Value {
	fd, ok := termios_fd(ts, arg)
	if !ok {
		return NULL
	}
	return termios_tcgetattr_impl(ts, module, fd)
}

const termios_tcsetattr__doc__ = "tcsetattr($module, fd, when, attributes, /)\n" +
	"--\n" +
	"\n" +
	"Set the tty attributes for file descriptor fd.\n" +
	"\n" +
	"The attributes to be set are taken from the attributes argument, which\n" +
	"is a list like the one returned by tcgetattr(). The when argument\n" +
	"determines when the attributes are changed: termios.TCSANOW to\n" +
	"change immediately, termios.TCSADRAIN to change after transmitting all\n" +
	"queued output, or termios.TCSAFLUSH to change after transmitting all\n" +
	"queued output and discarding all queued input."

// termios_tcsetattr_impl is the implementation of termios.tcsetattr.
func termios_tcsetattr_impl(ts *ThreadState, module Value, fd, when int, term Value) Value {
	if !termios_hold(ts, module, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if !PyList_Check(term) || PyList_Size(ts, term) != 7 {
		PyErr_SetString(ts, PyExc_TypeError,
			"tcsetattr, arg 3: must be 7 element list")
		return NULL
	}

	if sandboxDeniesFdChange(ts, fd, sbFdChange) {
		// orochi: a change of the terminal (sandbox.go).
		return NULL
	}

	/* Get the old mode, in case there are any hidden fields... */
	state := get_termios_state(module)

	save := PyEval_SaveThread(ts)
	mode, errno := termiosTcgetattr(fd)
	PyEval_RestoreThread(save)
	if errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	var ispeed, ospeed int64
	SET_FROM_LIST := func(n int) (int64, bool) {
		item := PyList_GetItem(ts, term, n)
		num := PyLong_AsLong(ts, item)
		if num == -1 && PyErr_Occurred(ts) != nil {
			return 0, false
		}
		return num, true
	}
	var num int64
	var ok bool
	if num, ok = SET_FROM_LIST(0); !ok {
		return NULL
	}
	mode.Iflag = termiosTcflag(num)
	if num, ok = SET_FROM_LIST(1); !ok {
		return NULL
	}
	mode.Oflag = termiosTcflag(num)
	if num, ok = SET_FROM_LIST(2); !ok {
		return NULL
	}
	mode.Cflag = termiosTcflag(num)
	if num, ok = SET_FROM_LIST(3); !ok {
		return NULL
	}
	mode.Lflag = termiosTcflag(num)
	if ispeed, ok = SET_FROM_LIST(4); !ok {
		return NULL
	}
	if ospeed, ok = SET_FROM_LIST(5); !ok {
		return NULL
	}

	cc := PyList_GetItem(ts, term, 6)
	if !PyList_Check(cc) || PyList_Size(ts, cc) != termiosNCCS {
		PyErr_Format(ts, PyExc_TypeError,
			"tcsetattr: attributes[6] must be %d element list",
			termiosNCCS)
		return NULL
	}

	for i := 0; i < termiosNCCS; i++ {
		v := PyList_GetItem(ts, cc, i)

		if PyBytes_Check(v) && PyBytes_Size(ts, v) == 1 {
			s, _ := PyBytes_AsString(ts, v)
			mode.Cc[i] = s[0]
		} else if PyLong_Check(v) {
			num := PyLong_AsLong(ts, v)
			if num == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			mode.Cc[i] = byte(num)
		} else {
			PyErr_SetString(ts, PyExc_TypeError,
				"tcsetattr: elements of attributes must be bytes objects of length 1 or integers")
			return NULL
		}
	}

	if errno = termiosCfsetispeed(mode, ispeed); errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}
	if errno = termiosCfsetospeed(mode, ospeed); errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	// orochi: TCSADRAIN and TCSAFLUSH wait until the output is read, which
	// the cancellation of the Run of ts interrupts.
	errno = termios_wait(ts, when != tcTCSANOW, func() int { return termiosTcsetattr(fd, when, mode) })
	if errno == EINTR && PyErr_CheckSignals(ts) != 0 {
		return NULL
	}
	if errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	return Py_None
}

// termios_tcsetattr is the clinic wrapper of termios.tcsetattr
// (METH_FASTCALL).
func termios_tcsetattr(ts *ThreadState, module Value, args []Value) Value {
	var returnValue Value
	var fd int
	var when int
	var term Value
	nargs := len(args)

	if nargs != 3 {
		PyErr_Format(ts, PyExc_TypeError, "tcsetattr expected 3 arguments, got %zd", nargs)
		goto exit
	}
	{
		var ok bool
		fd, ok = termios_fd(ts, args[0])
		if !ok {
			goto exit
		}
	}
	when = PyLong_AsInt(ts, args[1])
	if when == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	term = args[2]
	returnValue = termios_tcsetattr_impl(ts, module, fd, when, term)

exit:
	return returnValue
}

const termios_tcsendbreak__doc__ = "tcsendbreak($module, fd, duration, /)\n" +
	"--\n" +
	"\n" +
	"Send a break on file descriptor fd.\n" +
	"\n" +
	"A zero duration sends a break for 0.25-0.5 seconds; a nonzero duration\n" +
	"has a system dependent meaning."

// termios_tcsendbreak_impl is the implementation of termios.tcsendbreak.
func termios_tcsendbreak_impl(ts *ThreadState, module Value, fd, duration int) Value {
	if !termios_hold(ts, module, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sandboxDeniesFdChange(ts, fd, sbFdChange) {
		// orochi: a change of the terminal (sandbox.go).
		return NULL
	}
	state := get_termios_state(module)

	save := PyEval_SaveThread(ts)
	errno := termiosTcsendbreak(fd, duration)
	PyEval_RestoreThread(save)
	if errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	return Py_None
}

// termios_tcsendbreak is the clinic wrapper of termios.tcsendbreak.
func termios_tcsendbreak(ts *ThreadState, module Value, args []Value) Value {
	var returnValue Value
	var fd int
	var duration int
	nargs := len(args)

	if nargs != 2 {
		PyErr_Format(ts, PyExc_TypeError, "tcsendbreak expected 2 arguments, got %zd", nargs)
		goto exit
	}
	{
		var ok bool
		fd, ok = termios_fd(ts, args[0])
		if !ok {
			goto exit
		}
	}
	duration = PyLong_AsInt(ts, args[1])
	if duration == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	returnValue = termios_tcsendbreak_impl(ts, module, fd, duration)

exit:
	return returnValue
}

const termios_tcdrain__doc__ = "tcdrain($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Wait until all output written to file descriptor fd has been transmitted."

// termios_wait makes call, a call on a terminal, with the GIL released, and
// returns its errno. orochi: the cancellation of the Run of ts interrupts a
// call that waits until the output of the terminal is read (waits): EINTR
// then.
func termios_wait(ts *ThreadState, waits bool, call func() int) int {
	var e eintr
	if waits {
		e.cancel, e.stage, e.pre = cancel_wait(ts)
	}
	_save := PyEval_SaveThread(ts)
	errno := 0
	if intr_call(ts, e, intr_again, func() int {
		if errno = call(); errno != 0 {
			ts.errno = errno
			return -1
		}
		return 0
	}) < 0 {
		errno = ts.errno
	}
	PyEval_RestoreThread(_save)
	return errno
}

// termios_tcdrain_impl is the implementation of termios.tcdrain.
func termios_tcdrain_impl(ts *ThreadState, module Value, fd int) Value {
	if !termios_hold(ts, module, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	state := get_termios_state(module)

	errno := termios_wait(ts, true, func() int { return termiosTcdrain(fd) })
	if errno == EINTR && PyErr_CheckSignals(ts) != 0 {
		return NULL
	}
	if errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	return Py_None
}

// termios_tcdrain is the clinic wrapper of termios.tcdrain (METH_O).
func termios_tcdrain(ts *ThreadState, module, arg Value) Value {
	fd, ok := termios_fd(ts, arg)
	if !ok {
		return NULL
	}
	return termios_tcdrain_impl(ts, module, fd)
}

const termios_tcflush__doc__ = "tcflush($module, fd, queue, /)\n" +
	"--\n" +
	"\n" +
	"Discard queued data on file descriptor fd.\n" +
	"\n" +
	"The queue selector specifies which queue: termios.TCIFLUSH for the input\n" +
	"queue, termios.TCOFLUSH for the output queue, or termios.TCIOFLUSH for\n" +
	"both queues."

// termios_tcflush_impl is the implementation of termios.tcflush.
func termios_tcflush_impl(ts *ThreadState, module Value, fd, queue int) Value {
	if !termios_hold(ts, module, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sandboxDeniesFdChange(ts, fd, sbFdChange) {
		// orochi: a change of the terminal (sandbox.go).
		return NULL
	}
	state := get_termios_state(module)

	save := PyEval_SaveThread(ts)
	errno := termiosTcflush(fd, queue)
	PyEval_RestoreThread(save)
	if errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	return Py_None
}

// termios_tcflush is the clinic wrapper of termios.tcflush.
func termios_tcflush(ts *ThreadState, module Value, args []Value) Value {
	var returnValue Value
	var fd int
	var queue int
	nargs := len(args)

	if nargs != 2 {
		PyErr_Format(ts, PyExc_TypeError, "tcflush expected 2 arguments, got %zd", nargs)
		goto exit
	}
	{
		var ok bool
		fd, ok = termios_fd(ts, args[0])
		if !ok {
			goto exit
		}
	}
	queue = PyLong_AsInt(ts, args[1])
	if queue == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	returnValue = termios_tcflush_impl(ts, module, fd, queue)

exit:
	return returnValue
}

const termios_tcflow__doc__ = "tcflow($module, fd, action, /)\n" +
	"--\n" +
	"\n" +
	"Suspend or resume input or output on file descriptor fd.\n" +
	"\n" +
	"The action argument can be termios.TCOOFF to suspend output,\n" +
	"termios.TCOON to restart output, termios.TCIOFF to suspend input,\n" +
	"or termios.TCION to restart input."

// termios_tcflow_impl is the implementation of termios.tcflow.
func termios_tcflow_impl(ts *ThreadState, module Value, fd, action int) Value {
	if !termios_hold(ts, module, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sandboxDeniesFdChange(ts, fd, sbFdChange) {
		// orochi: a change of the terminal (sandbox.go).
		return NULL
	}
	state := get_termios_state(module)

	save := PyEval_SaveThread(ts)
	errno := termiosTcflow(fd, action)
	PyEval_RestoreThread(save)
	if errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	return Py_None
}

// termios_tcflow is the clinic wrapper of termios.tcflow.
func termios_tcflow(ts *ThreadState, module Value, args []Value) Value {
	var returnValue Value
	var fd int
	var action int
	nargs := len(args)

	if nargs != 2 {
		PyErr_Format(ts, PyExc_TypeError, "tcflow expected 2 arguments, got %zd", nargs)
		goto exit
	}
	{
		var ok bool
		fd, ok = termios_fd(ts, args[0])
		if !ok {
			goto exit
		}
	}
	action = PyLong_AsInt(ts, args[1])
	if action == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	returnValue = termios_tcflow_impl(ts, module, fd, action)

exit:
	return returnValue
}

const termios_tcgetwinsize__doc__ = "tcgetwinsize($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Get the tty winsize for file descriptor fd.\n" +
	"\n" +
	"Returns a tuple (ws_row, ws_col)."

// termios_tcgetwinsize_impl is the implementation of
// termios.tcgetwinsize. TIOCGWINSZ is defined on darwin and linux.
func termios_tcgetwinsize_impl(ts *ThreadState, module Value, fd int) Value {
	if !termios_hold(ts, module, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	state := get_termios_state(module)

	save := PyEval_SaveThread(ts)
	w, errno := termiosTcgetwinsize(fd)
	PyEval_RestoreThread(save)
	if errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	v := PyTuple_New(2).value()
	if v.IsNULL() {
		return NULL
	}

	if PyTuple_SetItem(ts, v, 0, PyLong_FromLong(int64(w.Row))) != 0 {
		return NULL
	}
	if PyTuple_SetItem(ts, v, 1, PyLong_FromLong(int64(w.Col))) != 0 {
		return NULL
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return v
}

// termios_tcgetwinsize is the clinic wrapper of termios.tcgetwinsize
// (METH_O).
func termios_tcgetwinsize(ts *ThreadState, module, arg Value) Value {
	fd, ok := termios_fd(ts, arg)
	if !ok {
		return NULL
	}
	return termios_tcgetwinsize_impl(ts, module, fd)
}

const termios_tcsetwinsize__doc__ = "tcsetwinsize($module, fd, winsize, /)\n" +
	"--\n" +
	"\n" +
	"Set the tty winsize for file descriptor fd.\n" +
	"\n" +
	"The winsize to be set is taken from the winsize argument, which\n" +
	"is a two-item tuple (ws_row, ws_col) like the one returned by\n" +
	"tcgetwinsize()."

// termios_tcsetwinsize_impl is the implementation of
// termios.tcsetwinsize. TIOCGWINSZ and TIOCSWINSZ are defined on darwin
// and linux.
func termios_tcsetwinsize_impl(ts *ThreadState, module Value, fd int, winsz Value) Value {
	if !termios_hold(ts, module, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sandboxDeniesFdChange(ts, fd, sbFdChange) {
		// orochi: a change of the terminal (sandbox.go).
		return NULL
	}
	if !PySequence_Check(winsz) || PySequence_Size(ts, winsz) != 2 {
		PyErr_SetString(ts, PyExc_TypeError,
			"tcsetwinsize, arg 2: must be a two-item sequence")
		return NULL
	}

	var winsz0, winsz1 int64
	tmpItem := PySequence_GetItem(ts, winsz, 0)
	if tmpItem.IsNULL() {
		return NULL
	}
	winsz0 = PyLong_AsLong(ts, tmpItem)
	if winsz0 == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	tmpItem = PySequence_GetItem(ts, winsz, 1)
	if tmpItem.IsNULL() {
		return NULL
	}
	winsz1 = PyLong_AsLong(ts, tmpItem)
	if winsz1 == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	state := get_termios_state(module)

	/* Get the old winsize because it might have
	   more fields such as xpixel, ypixel. */
	save := PyEval_SaveThread(ts)
	w, errno := termiosTcgetwinsize(fd)
	PyEval_RestoreThread(save)
	if errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	row := uint16(winsz0)
	col := uint16(winsz1)
	if int64(row) != winsz0 || int64(col) != winsz1 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"winsize value(s) out of range.")
		return NULL
	}
	w.Row = row
	w.Col = col

	save = PyEval_SaveThread(ts)
	errno = termiosTcsetwinsize(fd, w)
	PyEval_RestoreThread(save)
	if errno != 0 {
		return PyErr_SetFromErrno(ts, asType(state.TermiosError), errno)
	}

	return Py_None
}

// termios_tcsetwinsize is the clinic wrapper of termios.tcsetwinsize.
func termios_tcsetwinsize(ts *ThreadState, module Value, args []Value) Value {
	var returnValue Value
	var fd int
	var winsz Value
	nargs := len(args)

	if nargs != 2 {
		PyErr_Format(ts, PyExc_TypeError, "tcsetwinsize expected 2 arguments, got %zd", nargs)
		goto exit
	}
	{
		var ok bool
		fd, ok = termios_fd(ts, args[0])
		if !ok {
			goto exit
		}
	}
	winsz = args[1]
	returnValue = termios_tcsetwinsize_impl(ts, module, fd, winsz)

exit:
	return returnValue
}

var (
	TERMIOS_TCGETATTR_METHODDEF    = PyMethodDef{MlName: "tcgetattr", MlMeth: methO(termios_tcgetattr), MlFlags: METH_O, MlDoc: termios_tcgetattr__doc__}
	TERMIOS_TCSETATTR_METHODDEF    = PyMethodDef{MlName: "tcsetattr", MlMeth: methFastcall(termios_tcsetattr), MlFlags: METH_FASTCALL, MlDoc: termios_tcsetattr__doc__}
	TERMIOS_TCSENDBREAK_METHODDEF  = PyMethodDef{MlName: "tcsendbreak", MlMeth: methFastcall(termios_tcsendbreak), MlFlags: METH_FASTCALL, MlDoc: termios_tcsendbreak__doc__}
	TERMIOS_TCDRAIN_METHODDEF      = PyMethodDef{MlName: "tcdrain", MlMeth: methO(termios_tcdrain), MlFlags: METH_O, MlDoc: termios_tcdrain__doc__}
	TERMIOS_TCFLUSH_METHODDEF      = PyMethodDef{MlName: "tcflush", MlMeth: methFastcall(termios_tcflush), MlFlags: METH_FASTCALL, MlDoc: termios_tcflush__doc__}
	TERMIOS_TCFLOW_METHODDEF       = PyMethodDef{MlName: "tcflow", MlMeth: methFastcall(termios_tcflow), MlFlags: METH_FASTCALL, MlDoc: termios_tcflow__doc__}
	TERMIOS_TCGETWINSIZE_METHODDEF = PyMethodDef{MlName: "tcgetwinsize", MlMeth: methO(termios_tcgetwinsize), MlFlags: METH_O, MlDoc: termios_tcgetwinsize__doc__}
	TERMIOS_TCSETWINSIZE_METHODDEF = PyMethodDef{MlName: "tcsetwinsize", MlMeth: methFastcall(termios_tcsetwinsize), MlFlags: METH_FASTCALL, MlDoc: termios_tcsetwinsize__doc__}
)

var termios_methods = []PyMethodDef{
	TERMIOS_TCGETATTR_METHODDEF,
	TERMIOS_TCSETATTR_METHODDEF,
	TERMIOS_TCSENDBREAK_METHODDEF,
	TERMIOS_TCDRAIN_METHODDEF,
	TERMIOS_TCFLUSH_METHODDEF,
	TERMIOS_TCFLOW_METHODDEF,
	TERMIOS_TCGETWINSIZE_METHODDEF,
	TERMIOS_TCSETWINSIZE_METHODDEF,
}

// termios_exec is the Py_mod_exec slot of the termios module.
func termios_exec(ts *ThreadState, module Value) int {
	state := &termiosmodulestate{}
	state.TermiosError = PyErr_NewException(ts, "termios.error", NULL, nil)
	PyModule_SetState(module, state)
	if PyModule_AddObjectRef(ts, module, "error", state.TermiosError) < 0 {
		return -1
	}

	for _, constant := range termiosConstants {
		if len(constant.name) >= 3 && constant.name[:3] == "TIO" {
			// gh-119770: Convert value to unsigned int for ioctl()
			// constants, constants can be negative on macOS whereas
			// ioctl() expects an unsigned long 'request'.
			value := uint64(uint32(constant.value))
			if PyModule_AddObjectRef(ts, module, constant.name, PyLong_FromUnsignedLong(value)) < 0 {
				return -1
			}
		} else {
			if PyModule_AddIntConstant(ts, module, constant.name, constant.value) < 0 {
				return -1
			}
		}
	}
	return 0
}

// termiosmodule is the definition of the termios module.
var termiosmodule = PyModuleDef{
	MName:    "termios",
	MDoc:     termios__doc__,
	MMethods: termios_methods,
	MExec:    termios_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_termios makes the termios module.
func PyInit_termios(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &termiosmodule)
}

func init() {
	PyImport_AppendInittab("termios", PyInit_termios)
}
