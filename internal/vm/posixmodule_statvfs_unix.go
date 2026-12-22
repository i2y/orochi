//go:build darwin || linux

// os.statvfs and os.fstatvfs of Modules/posixmodule.c and
// Modules/clinic/posixmodule.c.h (3.15.3). The struct that the system
// calls fill, and the items that os.statvfs_result has from it
// (statvfs_items), are in posixmodule_statvfs_darwin.go and
// posixmodule_statvfs_linux.go.

package vm

import "golang.org/x/sys/unix"

// _pystatvfs_fromstructstatfs makes the os.statvfs_result of st (in C also
// _pystatvfs_fromstructstatvfs).
func _pystatvfs_fromstructstatfs(ts *ThreadState, module Value, st *unix.Statfs_t) Value {
	StatVFSResultType := get_posix_state(ts, module).StatVFSResultType
	v := PyStructSequence_New(ts, asType(StatVFSResultType))
	if v.IsNULL() {
		return NULL
	}
	for i, item := range statvfs_items(st) {
		PyStructSequence_SET_ITEM(v, i, item)
	}
	return v
}

// os_fstatvfs_impl is os.fstatvfs (HAVE_FSTATVFS).
func os_fstatvfs_impl(ts *ThreadState, module Value, fd int) Value {
	var st unix.Statfs_t
	var result int
	async_err := 0

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	for {
		_save := PyEval_SaveThread(ts)
		result = posix_result(ts, unix.Fstatfs(fd, &st))
		PyEval_RestoreThread(_save)
		if !(result != 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}
	if result != 0 {
		if async_err == 0 {
			return posix_error(ts)
		}
		return NULL
	}

	return _pystatvfs_fromstructstatfs(ts, module, &st)
}

// os_statvfs_impl is os.statvfs (HAVE_STATVFS, HAVE_FSTATVFS).
func os_statvfs_impl(ts *ThreadState, module Value, path *path_t) Value {
	var st unix.Statfs_t
	var result int

	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil && path.is_fd {
		// orochi: a descriptor of the code (sandbox_fds.go).
		result = posix_result(ts, sb.WithFd(path.fd, func() error { return unix.Fstatfs(path.fd, &st) }))
	} else if sb != nil {
		// orochi: a Read entry (sandbox.go).
		result = posix_result(ts, sb.WithFile(*path.narrow, true, false, func(fd int) error { return unix.Fstatfs(fd, &st) }))
	} else if path.is_fd {
		result = posix_result(ts, unix.Fstatfs(path.fd, &st))
	} else {
		result = posix_result(ts, unix.Statfs(*path.narrow, &st))
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error(ts, path)
	}

	return _pystatvfs_fromstructstatfs(ts, module, &st)
}

const os_fstatvfs__doc__ = "fstatvfs($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Perform an fstatvfs system call on the given fd.\n" +
	"\n" +
	"Equivalent to statvfs(fd)."

var OS_FSTATVFS_METHODDEF = PyMethodDef{MlName: "fstatvfs", MlMeth: methO(os_fstatvfs), MlFlags: METH_O, MlDoc: os_fstatvfs__doc__}

// os_fstatvfs parses the argument of fstatvfs (Argument Clinic).
func os_fstatvfs(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var fd int

	fd = PyLong_AsInt(ts, arg)
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_fstatvfs_impl(ts, module, fd)

exit:
	return return_value
}

const os_statvfs__doc__ = "statvfs($module, /, path)\n" +
	"--\n" +
	"\n" +
	"Perform a statvfs system call on the given path.\n" +
	"\n" +
	"path may always be specified as a string.\n" +
	"On some platforms, path may also be specified as an open file\n" +
	"descriptor.  If this functionality is unavailable, using it raises\n" +
	"an exception."

var OS_STATVFS_METHODDEF = PyMethodDef{MlName: "statvfs", MlMeth: methFastcallKw(os_statvfs), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_statvfs__doc__}

var os_statvfs_parser = _PyArg_Parser{keywords: []string{"path"}, fname: "statvfs"}

// os_statvfs parses the argument of statvfs (Argument Clinic).
func os_statvfs(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [1]Value
	path := PATH_T_INITIALIZE_P("statvfs", "path", false, false, false, true /* PATH_HAVE_FSTATVFS */)

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_statvfs_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	return_value = os_statvfs_impl(ts, module, &path)

exit:
	return return_value
}
