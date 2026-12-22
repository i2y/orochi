//go:build darwin || linux

// os.mkfifo, os.mknod, os.major, os.minor and os.makedev of
// Modules/posixmodule.c and Modules/clinic/posixmodule.c.h (3.14.6). The
// platform parts (dev_t, the device macros, mkfifoat and mknodat) are in
// posixmodule_darwin.go and posixmodule_linux.go.
//
// orochi: an interpreter with a sandbox has no mkfifo and no mknod (they
// raise the PermissionError of sandboxForbid), as it has no device nodes.

package vm

import "golang.org/x/sys/unix"

// _Py_Dev_Converter converts the int obj (or an object with __index__)
// to the device number *p, returning 1, or 0 with an exception.
func _Py_Dev_Converter(ts *ThreadState, obj Value, p *dev_t) int {
	if !PyLong_Check(obj) {
		obj = _PyNumber_Index(ts, obj)
		if obj.IsNULL() {
			return 0
		}
	}
	if have_NODEV && _PyLong_IsNegative(obj) {
		result, overflow := PyLong_AsLongLongAndOverflow(ts, obj)
		if result == -1 && PyErr_Occurred(ts) != nil {
			return 0
		}
		nodev := NODEV
		if overflow == 0 && result == int64(nodev) {
			*p = NODEV
			return 1
		}
	}

	result := PyLong_AsUnsignedLongLong(ts, obj)
	if result == ^uint64(0) && PyErr_Occurred(ts) != nil {
		return 0
	}
	if uint64(dev_t(result)) != result {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C dev_t")
		return 0
	}
	*p = dev_t(result)
	return 1
}

// os_mkfifo_impl is os.mkfifo.
func os_mkfifo_impl(ts *ThreadState, module Value, path *path_t, mode int, dir_fd int) Value {
	var result int
	async_err := 0

	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	for {
		_save := PyEval_SaveThread(ts)
		if dir_fd != DEFAULT_DIR_FD { // HAVE_MKFIFOAT
			result = posix_mkfifoat(ts, dir_fd, *path.narrow, uint32(mode))
		} else {
			result = posix_result(ts, unix.Mkfifo(*path.narrow, uint32(mode)))
		}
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

	return Py_None
}

// os_mknod_impl is os.mknod.
func os_mknod_impl(ts *ThreadState, module Value, path *path_t, mode int, device dev_t, dir_fd int) Value {
	var result int
	async_err := 0

	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	for {
		_save := PyEval_SaveThread(ts)
		if dir_fd != DEFAULT_DIR_FD { // HAVE_MKNODAT
			result = posix_mknodat(ts, dir_fd, *path.narrow, uint32(mode), device)
		} else {
			result = posix_mknod(ts, *path.narrow, uint32(mode), device)
		}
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

	return Py_None
}

// major_minor_conv returns the int of a major or minor number.
func major_minor_conv(value uint32) Value {
	nodev := NODEV
	if have_NODEV && value == uint32(nodev) {
		return PyLong_FromLong(int64(int32(uint32(nodev))))
	}
	return PyLong_FromUnsignedLong(uint64(value))
}

// major_minor_check reports that value fits in the unsigned int of the
// device macros.
func major_minor_check(value dev_t) bool {
	if have_NODEV && value == NODEV {
		return true
	}
	return dev_t(uint32(value)) == value
}

// os_major_impl is os.major.
func os_major_impl(ts *ThreadState, module Value, device dev_t) Value {
	return major_minor_conv(dev_major(device))
}

// os_minor_impl is os.minor.
func os_minor_impl(ts *ThreadState, module Value, device dev_t) Value {
	return major_minor_conv(dev_minor(device))
}

// os_makedev_impl is os.makedev; it returns the device number, with
// ok false and an exception when an argument does not fit.
func os_makedev_impl(ts *ThreadState, module Value, major dev_t, minor dev_t) (dev_t, bool) {
	if !major_minor_check(major) || !major_minor_check(minor) {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C unsigned int")
		return 0, false
	}
	return dev_makedev(major, minor), true
}

var os_mkfifo_parser = _PyArg_Parser{keywords: []string{"path", "mode", "dir_fd"}, fname: "mkfifo"}

// os_mkfifo parses the arguments of mkfifo (Argument Clinic).
func os_mkfifo(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	path := PATH_T_INITIALIZE_P("mkfifo", "path", false, false, false, false)
	mode := 438
	dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_mkfifo_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		mode = PyLong_AsInt(ts, args[1])
		if mode == -1 && PyErr_Occurred(ts) != nil {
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
	if dir_fd_converter(ts, args[2], &dir_fd) == 0 { // MKFIFOAT_DIR_FD_CONVERTER
		goto exit
	}
skip_optional_kwonly:
	return_value = os_mkfifo_impl(ts, module, &path, mode, dir_fd)

exit:
	return return_value
}

var os_mknod_parser = _PyArg_Parser{keywords: []string{"path", "mode", "device", "dir_fd"}, fname: "mknod"}

// os_mknod parses the arguments of mknod (Argument Clinic).
func os_mknod(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [4]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	path := PATH_T_INITIALIZE_P("mknod", "path", false, false, false, false)
	mode := 384
	var device dev_t
	dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_mknod_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		mode = PyLong_AsInt(ts, args[1])
		if mode == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[2].IsNULL() {
		if _Py_Dev_Converter(ts, args[2], &device) == 0 {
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
	if dir_fd_converter(ts, args[3], &dir_fd) == 0 { // MKNODAT_DIR_FD_CONVERTER
		goto exit
	}
skip_optional_kwonly:
	return_value = os_mknod_impl(ts, module, &path, mode, device, dir_fd)

exit:
	return return_value
}

// os_major parses the argument of major (Argument Clinic).
func os_major(ts *ThreadState, module Value, arg Value) Value {
	var device dev_t

	if _Py_Dev_Converter(ts, arg, &device) == 0 {
		return NULL
	}
	return os_major_impl(ts, module, device)
}

// os_minor parses the argument of minor (Argument Clinic).
func os_minor(ts *ThreadState, module Value, arg Value) Value {
	var device dev_t

	if _Py_Dev_Converter(ts, arg, &device) == 0 {
		return NULL
	}
	return os_minor_impl(ts, module, device)
}

// os_makedev parses the arguments of makedev (Argument Clinic).
func os_makedev(ts *ThreadState, module Value, args []Value) Value {
	var major, minor dev_t

	if !_PyArg_CheckPositional(ts, "makedev", len(args), 2, 2) {
		return NULL
	}
	if _Py_Dev_Converter(ts, args[0], &major) == 0 {
		return NULL
	}
	if _Py_Dev_Converter(ts, args[1], &minor) == 0 {
		return NULL
	}
	dev, ok := os_makedev_impl(ts, module, major, minor)
	if !ok {
		return NULL
	}
	return _PyLong_FromDev(dev)
}

const os_mkfifo__doc__ = "mkfifo($module, /, path, mode=438, *, dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Create a \"fifo\" (a POSIX named pipe).\n" +
	"\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative to\n" +
	"that directory.\n" +
	"dir_fd may not be implemented on your platform.  If it is unavailable,\n" +
	"using it will raise a NotImplementedError."

const os_mknod__doc__ = "mknod($module, /, path, mode=384, device=0, *, dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Create a node in the file system.\n" +
	"\n" +
	"Create a node in the file system (file, device special file or named\n" +
	"pipe) at path.  mode specifies both the permissions to use and the\n" +
	"type of node to be created, being combined (bitwise OR) with one of\n" +
	"S_IFREG, S_IFCHR, S_IFBLK, and S_IFIFO.  If S_IFCHR or S_IFBLK is set\n" +
	"on mode, device defines the newly created device special file (probably\n" +
	"using os.makedev()).  Otherwise device is ignored.\n" +
	"\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative\n" +
	"to that directory.\n" +
	"dir_fd may not be implemented on your platform.  If it is unavailable,\n" +
	"using it will raise a NotImplementedError."

const os_major__doc__ = "major($module, device, /)\n" +
	"--\n" +
	"\n" +
	"Extracts a device major number from a raw device number."

const os_minor__doc__ = "minor($module, device, /)\n" +
	"--\n" +
	"\n" +
	"Extracts a device minor number from a raw device number."

const os_makedev__doc__ = "makedev($module, major, minor, /)\n" +
	"--\n" +
	"\n" +
	"Composes a raw device number from the major and minor device numbers."

var OS_MKFIFO_METHODDEF = PyMethodDef{MlName: "mkfifo", MlMeth: methFastcallKw(os_mkfifo), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_mkfifo__doc__}

var OS_MKNOD_METHODDEF = PyMethodDef{MlName: "mknod", MlMeth: methFastcallKw(os_mknod), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_mknod__doc__}

var OS_MAJOR_METHODDEF = PyMethodDef{MlName: "major", MlMeth: methO(os_major), MlFlags: METH_O, MlDoc: os_major__doc__}

var OS_MINOR_METHODDEF = PyMethodDef{MlName: "minor", MlMeth: methO(os_minor), MlFlags: METH_O, MlDoc: os_minor__doc__}

var OS_MAKEDEV_METHODDEF = PyMethodDef{MlName: "makedev", MlMeth: methFastcall(os_makedev), MlFlags: METH_FASTCALL, MlDoc: os_makedev__doc__}
