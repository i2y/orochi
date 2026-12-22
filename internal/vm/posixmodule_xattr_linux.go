// os.getxattr, os.setxattr, os.removexattr and os.listxattr of
// Modules/posixmodule.c and Modules/clinic/posixmodule.c.h (3.15.3), which
// CPython has on linux only.

package vm

import (
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// USE_XATTRS and the limits of <linux/limits.h>.
const (
	XATTR_SIZE_MAX = 65536
	XATTR_LIST_MAX = 65536
)

// xattr_calls are the three forms of a call on extended attributes: of a
// descriptor, of a path, and of a path whose last symbolic link is not
// followed.
type xattr_calls struct {
	byFd   func(fd int) error
	byPath func(name string) error
	byLink func(name string) error
}

// xattr_call makes the call of calls for path, whose name is name, without
// the GIL: it returns 0, or -1 with ts.errno set. write says that the call
// changes the file, for the sandbox.
func xattr_call(ts *ThreadState, path *path_t, name string, follow_symlinks int, write bool, calls xattr_calls) int {
	var err error
	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil && path.is_fd {
		// orochi: a descriptor of the code, and a Write entry for a change
		// (sandbox_fds.go, sandbox.go).
		err = sb.WithFd(path.fd, func() error {
			if write {
				if err := sb.CheckFdChange(path.fd); err != nil {
					return err
				}
			}
			return calls.byFd(path.fd)
		})
	} else if sb != nil {
		// orochi: a Read or a Write entry (sandbox.go). The calls do not
		// take a descriptor that only names a file (O_PATH), but its name
		// in /proc, which is that of the file itself. Without /proc the
		// file has no attributes, which shutil.copystat takes as an answer.
		err = sb.WithFile(name, follow_symlinks != 0, write, func(fd int) error {
			err := calls.byPath("/proc/self/fd/" + strconv.Itoa(fd))
			if err == unix.ENOENT {
				return unix.ENOTSUP // no /proc
			}
			return err
		})
	} else if path.is_fd {
		err = calls.byFd(path.fd)
	} else if follow_symlinks != 0 {
		err = calls.byPath(name)
	} else {
		err = calls.byLink(name)
	}
	PyEval_RestoreThread(_save)
	return posix_result(ts, err)
}

// sandbox_xattr_check is the check of a change of the attribute attr in a
// sandbox: nil for the attributes of users (user.*) and the access control
// lists, which are the rights of the file as its mode is. The others are for
// the system, for example the capabilities of a program (security.*), and a
// host that runs as root could change them (xattr(7)).
func sandbox_xattr_check(attr string) error {
	if strings.HasPrefix(attr, "user.") || attr == "system.posix_acl_access" || attr == "system.posix_acl_default" {
		return nil
	}
	return errSandboxForbidden
}

// sandbox_denies_xattr reports whether a sandbox refuses a change of the
// attribute attr of path: it raises the PermissionError then, which
// shutil.copystat takes for an attribute that cannot be copied.
func sandbox_denies_xattr(ts *ThreadState, path *path_t, attr string) bool {
	if ts.interp.sandbox == nil {
		return false
	}
	err := sandbox_xattr_check(attr)
	if err != nil {
		sandboxRaise(ts, err, path.object)
	}
	return err != nil
}

// path_narrow is path.narrow, or none when it is NULL.
func path_narrow(path *path_t, none string) string {
	if path.narrow == nil {
		return none
	}
	return *path.narrow
}

// os_getxattr_impl is os.getxattr.
func os_getxattr_impl(ts *ThreadState, module Value, path *path_t, attribute *path_t, follow_symlinks int) Value {
	if fd_and_follow_symlinks_invalid(ts, "getxattr", path.is_fd, follow_symlinks) != 0 {
		return NULL
	}

	if PySys_Audit(ts, "os.getxattr", path.object, attribute.object) < 0 {
		return NULL
	}

	if !path.is_fd {
		// orochi: the program's files have no attributes (program_files.go).
		var st unix.Stat_t
		if err, ours := programStat(ts, path_narrow(path, ""), &st); ours {
			if err == nil {
				err = unix.ENODATA
			}
			posix_result(ts, err)
			return path_error(ts, path)
		}
	}

	attr := *attribute.narrow
	for _, buffer_size := range [...]int{128, XATTR_SIZE_MAX} {
		buffer := make([]byte, buffer_size)
		var result int
		if xattr_call(ts, path, path_narrow(path, ""), follow_symlinks, false, xattr_calls{
			func(fd int) (err error) { result, err = unix.Fgetxattr(fd, attr, buffer); return err },
			func(name string) (err error) { result, err = unix.Getxattr(name, attr, buffer); return err },
			func(name string) (err error) { result, err = unix.Lgetxattr(name, attr, buffer); return err },
		}) < 0 {
			if ts.errno == int(unix.ERANGE) {
				continue
			}
			break
		}
		return PyBytes_FromStringAndSize(string(buffer[:result]))
	}
	return path_error(ts, path)
}

// os_setxattr_impl is os.setxattr.
func os_setxattr_impl(ts *ThreadState, module Value, path *path_t, attribute *path_t, value *Py_buffer,
	flags int, follow_symlinks int) Value {
	if fd_and_follow_symlinks_invalid(ts, "setxattr", path.is_fd, follow_symlinks) != 0 {
		return NULL
	}

	data := value.Buf[:value.Len]
	if PySys_Audit(ts, "os.setxattr", path.object, attribute.object,
		PyBytes_FromStringAndSize(string(data)), flags) < 0 {
		return NULL
	}

	attr := *attribute.narrow
	// orochi: sandbox.go
	if sandboxDeniesFlags(ts, flags, unix.XATTR_CREATE|unix.XATTR_REPLACE) || sandbox_denies_xattr(ts, path, attr) {
		return NULL
	}
	if xattr_call(ts, path, path_narrow(path, ""), follow_symlinks, true, xattr_calls{
		func(fd int) error { return unix.Fsetxattr(fd, attr, data, flags) },
		func(name string) error { return unix.Setxattr(name, attr, data, flags) },
		func(name string) error { return unix.Lsetxattr(name, attr, data, flags) },
	}) != 0 {
		return path_error(ts, path)
	}

	return Py_None
}

// os_removexattr_impl is os.removexattr.
func os_removexattr_impl(ts *ThreadState, module Value, path *path_t, attribute *path_t, follow_symlinks int) Value {
	if fd_and_follow_symlinks_invalid(ts, "removexattr", path.is_fd, follow_symlinks) != 0 {
		return NULL
	}

	if PySys_Audit(ts, "os.removexattr", path.object, attribute.object) < 0 {
		return NULL
	}

	attr := *attribute.narrow
	if sandbox_denies_xattr(ts, path, attr) { // orochi: sandbox.go
		return NULL
	}
	if xattr_call(ts, path, path_narrow(path, ""), follow_symlinks, true, xattr_calls{
		func(fd int) error { return unix.Fremovexattr(fd, attr) },
		func(name string) error { return unix.Removexattr(name, attr) },
		func(name string) error { return unix.Lremovexattr(name, attr) },
	}) != 0 {
		return path_error(ts, path)
	}

	return Py_None
}

// os_listxattr_impl is os.listxattr.
func os_listxattr_impl(ts *ThreadState, module Value, path *path_t, follow_symlinks int) Value {
	if fd_and_follow_symlinks_invalid(ts, "listxattr", path.is_fd, follow_symlinks) != 0 {
		return NULL
	}

	object := path.object
	if object.IsNULL() {
		object = Py_None
	}
	if PySys_Audit(ts, "os.listxattr", object) < 0 {
		return NULL
	}

	name := path_narrow(path, ".")
	if !path.is_fd {
		// orochi: the program's files have no attributes (program_files.go).
		var st unix.Stat_t
		if err, ours := programStat(ts, name, &st); ours {
			if posix_result(ts, err) != 0 {
				return path_error(ts, path)
			}
			return PyList_New(0).value()
		}
	}

	for _, buffer_size := range [...]int{256, XATTR_LIST_MAX} {
		buffer := make([]byte, buffer_size)
		var length int
		if xattr_call(ts, path, name, follow_symlinks, false, xattr_calls{
			func(fd int) (err error) { length, err = unix.Flistxattr(fd, buffer); return err },
			func(name string) (err error) { length, err = unix.Listxattr(name, buffer); return err },
			func(name string) (err error) { length, err = unix.Llistxattr(name, buffer); return err },
		}) < 0 {
			if ts.errno == int(unix.ERANGE) {
				continue
			}
			break
		}

		result := PyList_New(0).value()
		for rest := string(buffer[:length]); ; {
			name, after, found := strings.Cut(rest, "\x00")
			if !found {
				return result
			}
			attribute := PyUnicode_DecodeFSDefaultAndSize(ts, name)
			if attribute.IsNULL() || PyList_Append(ts, result, attribute) != 0 {
				return NULL
			}
			rest = after
		}
	}
	return path_error(ts, path)
}

const os_getxattr__doc__ = "getxattr($module, /, path, attribute, *, follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Return the value of extended attribute attribute on path.\n" +
	"\n" +
	"path may be either a string, a path-like object, or an open file\n" +
	"descriptor.\n" +
	"If follow_symlinks is False, and the last element of the path is\n" +
	"a symbolic link, getxattr will examine the symbolic link itself\n" +
	"instead of the file the link points to."

var OS_GETXATTR_METHODDEF = PyMethodDef{MlName: "getxattr", MlMeth: methFastcallKw(os_getxattr), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_getxattr__doc__}

var os_getxattr_parser = _PyArg_Parser{keywords: []string{"path", "attribute", "follow_symlinks"}, fname: "getxattr"}

// os_getxattr parses the arguments of getxattr (Argument Clinic).
func os_getxattr(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	path := PATH_T_INITIALIZE_P("getxattr", "path", false, false, false, true)
	attribute := PATH_T_INITIALIZE_P("getxattr", "attribute", false, false, false, false)
	follow_symlinks := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_getxattr_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if path_converter(ts, args[1], &attribute) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	follow_symlinks = PyObject_IsTrue(ts, args[2])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_getxattr_impl(ts, module, &path, &attribute, follow_symlinks)

exit:
	return return_value
}

const os_setxattr__doc__ = "setxattr($module, /, path, attribute, value, flags=0, *,\n" +
	"         follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Set extended attribute attribute on path to value.\n" +
	"\n" +
	"path may be either a string, a path-like object,  or an open file\n" +
	"descriptor.\n" +
	"If follow_symlinks is False, and the last element of the path is\n" +
	"a symbolic link, setxattr will modify the symbolic link itself instead\n" +
	"of the file the link points to."

var OS_SETXATTR_METHODDEF = PyMethodDef{MlName: "setxattr", MlMeth: methFastcallKw(os_setxattr), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_setxattr__doc__}

var os_setxattr_parser = _PyArg_Parser{keywords: []string{"path", "attribute", "value", "flags", "follow_symlinks"}, fname: "setxattr"}

// os_setxattr parses the arguments of setxattr (Argument Clinic).
func os_setxattr(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [5]Value
	noptargs := len(args) - 3 // nargs + len(kwnames) - 3
	path := PATH_T_INITIALIZE_P("setxattr", "path", false, false, false, true)
	attribute := PATH_T_INITIALIZE_P("setxattr", "attribute", false, false, false, false)
	var value Py_buffer
	flags := 0
	follow_symlinks := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_setxattr_parser,
		/*minpos*/ 3 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if path_converter(ts, args[1], &attribute) == 0 {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[2], &value, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[3].IsNULL() {
		flags = PyLong_AsInt(ts, args[3])
		if flags == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	follow_symlinks = PyObject_IsTrue(ts, args[4])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_setxattr_impl(ts, module, &path, &attribute, &value, flags, follow_symlinks)

exit:
	/* Cleanup for value */
	if !value.Obj.IsNULL() {
		PyBuffer_Release(ts, &value)
	}
	return return_value
}

const os_removexattr__doc__ = "removexattr($module, /, path, attribute, *, follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Remove extended attribute attribute on path.\n" +
	"\n" +
	"path may be either a string, a path-like object, or an open file\n" +
	"descriptor.\n" +
	"If follow_symlinks is False, and the last element of the path is\n" +
	"a symbolic link, removexattr will modify the symbolic link itself\n" +
	"instead of the file the link points to."

var OS_REMOVEXATTR_METHODDEF = PyMethodDef{MlName: "removexattr", MlMeth: methFastcallKw(os_removexattr), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_removexattr__doc__}

var os_removexattr_parser = _PyArg_Parser{keywords: []string{"path", "attribute", "follow_symlinks"}, fname: "removexattr"}

// os_removexattr parses the arguments of removexattr (Argument Clinic).
func os_removexattr(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	path := PATH_T_INITIALIZE_P("removexattr", "path", false, false, false, true)
	attribute := PATH_T_INITIALIZE_P("removexattr", "attribute", false, false, false, false)
	follow_symlinks := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_removexattr_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if path_converter(ts, args[1], &attribute) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	follow_symlinks = PyObject_IsTrue(ts, args[2])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_removexattr_impl(ts, module, &path, &attribute, follow_symlinks)

exit:
	return return_value
}

const os_listxattr__doc__ = "listxattr($module, /, path=None, *, follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Return a list of extended attributes on path.\n" +
	"\n" +
	"path may be either None, a string, a path-like object, or an open file\n" +
	"descriptor.  If path is None, listxattr will examine the current\n" +
	"directory.\n" +
	"If follow_symlinks is False, and the last element of the path is\n" +
	"a symbolic link, listxattr will examine the symbolic link itself instead\n" +
	"of the file the link points to."

var OS_LISTXATTR_METHODDEF = PyMethodDef{MlName: "listxattr", MlMeth: methFastcallKw(os_listxattr), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_listxattr__doc__}

var os_listxattr_parser = _PyArg_Parser{keywords: []string{"path", "follow_symlinks"}, fname: "listxattr"}

// os_listxattr parses the arguments of listxattr (Argument Clinic).
func os_listxattr(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [2]Value
	noptargs := len(args) // nargs + len(kwnames)
	path := PATH_T_INITIALIZE_P("listxattr", "path", true, false, false, true)
	follow_symlinks := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_listxattr_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		if path_converter(ts, args[0], &path) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	follow_symlinks = PyObject_IsTrue(ts, args[1])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_listxattr_impl(ts, module, &path, follow_symlinks)

exit:
	return return_value
}
