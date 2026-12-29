// os.chflags and os.lchflags of Modules/posixmodule.c and
// Modules/clinic/posixmodule.c.h (3.15.3), which linux does not have.

package vm

import "golang.org/x/sys/unix"

// sandbox_file_flags are the flags of a file that a sandbox lets through: the
// ones that the module stat has names for, which shutil.copystat takes from
// another file. The system decides which of them the user may change.
const sandbox_file_flags = UF_NODUMP | UF_IMMUTABLE | UF_APPEND | UF_OPAQUE | UF_COMPRESSED | UF_TRACKED | UF_DATAVAULT |
	UF_HIDDEN | SF_ARCHIVED | SF_IMMUTABLE | SF_APPEND | SF_RESTRICTED | SF_NOUNLINK | SF_FIRMLINK | SF_DATALESS

// SF_RESTRICTED is the flag of <sys/stat.h> for files that only entitled
// programs may write.
const SF_RESTRICTED = 0x00080000

// Chflags is chflags(2) (follow) or lchflags of path in the sandbox: a Write
// entry. It needs no right to read the file, but on a file system without
// setattrlist.
func (sb *Sandbox) Chflags(path string, flags uint32, follow bool) error {
	err := sb.walk(path, sbWalkFlags(follow)|sbWriting, func(at *sbAt) error {
		if err := sbNeed(at.perm, sbWrite); err != nil {
			return err
		}
		if err := sbResolveLast(at, follow); err != nil {
			return err
		}
		return sbRetry(func() error { return lchflagsat(at.dirfd, at.name, flags) })
	})
	if err == unix.ENOTSUP {
		return sb.WithFile(path, follow, true, func(fd int) error { return unix.Fchflags(fd, int(flags)) })
	}
	return err
}

// os_chflags_impl is os.chflags (HAVE_CHFLAGS, HAVE_LCHFLAGS).
func os_chflags_impl(ts *ThreadState, module Value, path *path_t, flags uint64, follow_symlinks int) Value {
	var result int

	if PySys_Audit(ts, "os.chflags", path.object, PyLong_FromUnsignedLong(flags)) < 0 {
		return NULL
	}

	sb := ts.interp.sandbox
	if sandboxDeniesFlags(ts, int(flags), sandbox_file_flags) { // orochi: sandbox.go
		return NULL
	}
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: a Write entry (sandbox.go).
		result = posix_result(ts, sb.Chflags(*path.narrow, uint32(flags), follow_symlinks != 0))
	} else if follow_symlinks == 0 {
		result = posix_result(ts, lchflags(*path.narrow, flags))
	} else {
		result = posix_result(ts, unix.Chflags(*path.narrow, int(flags)))
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error(ts, path)
	}

	return Py_None
}

// os_lchflags_impl is os.lchflags (HAVE_LCHFLAGS). orochi: the body of
// os.chflags with follow_symlinks false, which it repeats in C.
func os_lchflags_impl(ts *ThreadState, module Value, path *path_t, flags uint64) Value {
	return os_chflags_impl(ts, module, path, flags, 0)
}

const os_chflags__doc__ = "chflags($module, /, path, flags, follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Set file flags.\n" +
	"\n" +
	"If follow_symlinks is False, and the last element of the path is\n" +
	"a symbolic link, chflags() will change flags on the symbolic link itself\n" +
	"instead of the file the link points to.\n" +
	"follow_symlinks may not be implemented on your platform.  If it is\n" +
	"unavailable, using it will raise a NotImplementedError."

var OS_CHFLAGS_METHODDEF = PyMethodDef{MlName: "chflags", MlMeth: methFastcallKw(os_chflags), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_chflags__doc__}

var os_chflags_parser = _PyArg_Parser{keywords: []string{"path", "flags", "follow_symlinks"}, fname: "chflags"}

// os_chflags parses the arguments of chflags (Argument Clinic).
func os_chflags(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	path := PATH_T_INITIALIZE_P("chflags", "path", false, false, false, false)
	var flags uint64
	follow_symlinks := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_chflags_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if !PyIndex_Check(args[1]) {
		_PyArg_BadArgument(ts, "chflags", "argument 'flags'", "int", args[1])
		goto exit
	}
	{
		var buf [8]byte // sizeof(unsigned long)
		if !pyLong_AsNativeBytesUnsigned(ts, args[1], buf[:]) {
			goto exit
		}
		flags = nativeUint(buf[:])
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	follow_symlinks = PyObject_IsTrue(ts, args[2])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_pos:
	return_value = os_chflags_impl(ts, module, &path, flags, follow_symlinks)

exit:
	return return_value
}

const os_lchflags__doc__ = "lchflags($module, /, path, flags)\n" +
	"--\n" +
	"\n" +
	"Set file flags.\n" +
	"\n" +
	"This function will not follow symbolic links.\n" +
	"Equivalent to chflags(path, flags, follow_symlinks=False)."

var OS_LCHFLAGS_METHODDEF = PyMethodDef{MlName: "lchflags", MlMeth: methFastcallKw(os_lchflags), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_lchflags__doc__}

var os_lchflags_parser = _PyArg_Parser{keywords: []string{"path", "flags"}, fname: "lchflags"}

// os_lchflags parses the arguments of lchflags (Argument Clinic).
func os_lchflags(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [2]Value
	path := PATH_T_INITIALIZE_P("lchflags", "path", false, false, false, false)
	var flags uint64

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_lchflags_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if !PyIndex_Check(args[1]) {
		_PyArg_BadArgument(ts, "lchflags", "argument 'flags'", "int", args[1])
		goto exit
	}
	{
		var buf [8]byte // sizeof(unsigned long)
		if !pyLong_AsNativeBytesUnsigned(ts, args[1], buf[:]) {
			goto exit
		}
		flags = nativeUint(buf[:])
	}
	return_value = os_lchflags_impl(ts, module, &path, flags)

exit:
	return return_value
}
