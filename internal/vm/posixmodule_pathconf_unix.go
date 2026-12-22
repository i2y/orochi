//go:build darwin || linux

// os.pathconf, os.fpathconf and os.confstr of Modules/posixmodule.c and
// Modules/clinic/posixmodule.c.h (3.15.3). Their name tables and the
// functions of the C library are in posixmodule_pathconf_darwin.go and
// posixmodule_pathconf_linux.go; conv_confname is in
// posixmodule_sysconf_unix.go.

package vm

import "golang.org/x/sys/unix"

// os_fpathconf_impl is os.fpathconf (HAVE_FPATHCONF).
func os_fpathconf_impl(ts *ThreadState, module Value, fd int, name int) int64 {
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	if sandbox_denies_confname(ts, posix_constants_pathconf, name) {
		ts.errno = int(unix.EINVAL)
		posix_error(ts)
		return -1
	}
	limit, err := posix_fpathconf(fd, name)
	if err != nil {
		posix_result(ts, err)
		posix_error(ts)
	}
	return limit
}

// os_pathconf_impl is os.pathconf (HAVE_PATHCONF, HAVE_FPATHCONF).
func os_pathconf_impl(ts *ThreadState, module Value, path *path_t, name int) int64 {
	var limit int64
	var err error

	if sb := ts.interp.sandbox; sb != nil {
		// orochi: a descriptor of the code (sandbox_fds.go), or a Read
		// entry (sandbox.go).
		conf := func(fd int) (err error) {
			if sandbox_denies_confname(ts, posix_constants_pathconf, name) {
				return unix.EINVAL
			}
			limit, err = posix_fpathconf(fd, name)
			return err
		}
		if path.is_fd {
			err = sb.WithFd(path.fd, func() error { return conf(path.fd) })
		} else {
			err = sb.WithFile(*path.narrow, true, false, conf)
		}
	} else if path.is_fd {
		limit, err = posix_fpathconf(path.fd, name)
	} else {
		limit, err = posix_pathconf(*path.narrow, name)
	}
	if err != nil {
		posix_result(ts, err)
		if ts.errno == int(unix.EINVAL) {
			/* could be a path or name problem */
			posix_error(ts)
		} else {
			path_error(ts, path)
		}
		return -1
	}

	return limit
}

// os_confstr_impl is os.confstr (HAVE_CONFSTR).
func os_confstr_impl(ts *ThreadState, module Value, name int) Value {
	if ts.interp.sandbox != nil && name >= confstr_user_names {
		// orochi: names of darwin that the table does not have, whose
		// values are directories of the user, made when they are missing
		// (sandbox.go).
		return sandboxForbid(ts)
	}
	if sandbox_denies_confname(ts, confstr_names(), name) {
		ts.errno = int(unix.EINVAL)
		return posix_error(ts)
	}
	value, ok, err := posix_confstr(name)
	if err != nil {
		posix_result(ts, err)
		return posix_error(ts)
	}
	if !ok {
		return Py_None
	}
	return PyUnicode_DecodeFSDefaultAndSize(ts, value)
}

// confstr_user_names is the first of darwin's _CS_DARWIN_USER_* names.
const confstr_user_names = 65536

const os_fpathconf__doc__ = "fpathconf($module, fd, name, /)\n" +
	"--\n" +
	"\n" +
	"Return the configuration limit name for the file descriptor fd.\n" +
	"\n" +
	"If there is no limit, return -1."

var OS_FPATHCONF_METHODDEF = PyMethodDef{MlName: "fpathconf", MlMeth: methFastcall(os_fpathconf), MlFlags: METH_FASTCALL, MlDoc: os_fpathconf__doc__}

// os_fpathconf parses the arguments of fpathconf (Argument Clinic).
func os_fpathconf(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var name int
	var ok bool
	var _return_value int64

	if !_PyArg_CheckPositional(ts, "fpathconf", nargs, 2, 2) {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	name, ok = conv_confname(ts, module, args[1], "pathconf_names")
	if !ok {
		goto exit
	}
	_return_value = os_fpathconf_impl(ts, module, fd, name)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(_return_value)

exit:
	return return_value
}

const os_pathconf__doc__ = "pathconf($module, /, path, name)\n" +
	"--\n" +
	"\n" +
	"Return the configuration limit name for the file or directory path.\n" +
	"\n" +
	"If there is no limit, return -1.\n" +
	"On some platforms, path may also be specified as an open file\n" +
	"descriptor.  If this functionality is unavailable, using it raises\n" +
	"an exception."

var OS_PATHCONF_METHODDEF = PyMethodDef{MlName: "pathconf", MlMeth: methFastcallKw(os_pathconf), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_pathconf__doc__}

var os_pathconf_parser = _PyArg_Parser{keywords: []string{"path", "name"}, fname: "pathconf"}

// os_pathconf parses the arguments of pathconf (Argument Clinic).
func os_pathconf(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [2]Value
	path := PATH_T_INITIALIZE_P("pathconf", "path", false, false, false, true /* PATH_HAVE_FPATHCONF */)
	var name int
	var ok bool
	var _return_value int64

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_pathconf_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	name, ok = conv_confname(ts, module, args[1], "pathconf_names")
	if !ok {
		goto exit
	}
	_return_value = os_pathconf_impl(ts, module, &path, name)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(_return_value)

exit:
	return return_value
}

const os_confstr__doc__ = "confstr($module, name, /)\n" +
	"--\n" +
	"\n" +
	"Return a string-valued system configuration variable."

var OS_CONFSTR_METHODDEF = PyMethodDef{MlName: "confstr", MlMeth: methO(os_confstr), MlFlags: METH_O, MlDoc: os_confstr__doc__}

// os_confstr parses the argument of confstr (Argument Clinic).
func os_confstr(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var name int
	var ok bool

	name, ok = conv_confname(ts, module, arg, "confstr_names")
	if !ok {
		goto exit
	}
	return_value = os_confstr_impl(ts, module, name)

exit:
	return return_value
}
