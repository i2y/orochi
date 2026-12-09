//go:build darwin || linux

// Translates the parts of Modules/posixmodule.c and
// Modules/clinic/posixmodule.c.h of CPython 3.14.6 that the import system
// (importlib._bootstrap_external), os, posixpath, genericpath, stat,
// shutil, tempfile, pathlib, glob, fnmatch and site use on darwin and
// linux, as the built-in module posix; with _PyLong_FileDescriptor_Converter
// of Objects/fileobject.c, Argument Clinic's converter of file descriptors.
// posixmodule_darwin.go and posixmodule_linux.go hold what differs between
// the two platforms: the fields of stat_result, the constants of all_ins,
// the HAVE_* names of _have_functions, and the C library functions that
// golang.org/x/sys/unix does not have, translated from the C libraries
// (Apple's Libc, glibc).
//
// orochi: how this differs from CPython, and what is left out:
//   - Left out, with their HAVE_* names in _have_functions: process
//     creation (fork, fork1, forkpty, the exec* and spawn* functions,
//     posix_spawn, posix_spawnp, system: they need subprocess support), so
//     register_at_fork only keeps the callables it is given (orochi does
//     not fork, so they are never called); wait, wait3, wait4, waitid and
//     pidfd_open (waitpid and the W* functions are here; the waitid_result
//     type is made, as CPython makes it); scheduling (the sched_*
//     functions and sched_param, nice, getpriority, setpriority); extended
//     attributes (getxattr, setxattr, removexattr, listxattr); sendfile,
//     copy_file_range, splice and _fcopyfile; memfd_create, eventfd and
//     the timerfd functions; login_tty, openpty, posix_openpt, grantpt,
//     unlockpt, ptsname, ttyname and ctermid; getrandom (urandom is
//     here); statvfs and fstatvfs (the statvfs_result type is made, as
//     CPython makes it); confstr, sysconf, fpathconf, pathconf and their
//     name tables; chflags, lchflags and chroot; mkfifo, mknod, major,
//     minor and makedev; readv, readinto, writev, pread, pwrite, preadv
//     and pwritev (the readers need writable buffers, which orochi does
//     not have without the buffer protocol); lockf, posix_fallocate,
//     posix_fadvise, sync and fdatasync; the set*id functions, getresuid,
//     getresgid, getgrouplist, initgroups, getpgid, getpgrp, setpgrp,
//     getsid, setsid, setpgid, tcgetpgrp, tcsetpgrp, killpg, plock and
//     abort; setns and unshare; the Windows functions.
//   - Py_BEGIN_ALLOW_THREADS has no equivalent yet: comments mark where C
//     releases the GIL.
//   - C reads the global errno after a failed call; here each call returns
//     its errno (posix_errno), which the error functions take.
//   - An unclosed scandir iterator cannot raise its ResourceWarning when
//     it is collected: orochi has no finalizers. A Go cleanup closes its
//     directory instead (ScandirIterator_cleanup).
//   - PyType_FromModuleAndSpec is not translated: posix_type_from_spec
//     makes the DirEntry and ScandirIterator types from their specs, as
//     structseq.go's structseq_type_from_spec does.
//   - The environment is the interpreter's PyConfig.Environ (nil: the
//     process's environment, which CPython reads), so convertenviron reads
//     it and putenv and unsetenv change it.
//   - path_cleanup at the end of each Argument Clinic wrapper only frees
//     memory, and is left out.

package vm

import (
	"errors"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// MODNAME is the name of the module ("nt" on Windows).
const MODNAME = "posix"

// posix_errno returns the errno of err, an error of golang.org/x/sys/unix,
// syscall or os, and 0 for nil. orochi: C's functions set errno, Go's
// return it.
func posix_errno(err error) int {
	if err == nil {
		return 0
	}
	var e syscall.Errno
	if errors.As(err, &e) {
		return int(e)
	}
	return int(unix.EINVAL)
}

const posix__doc__ = "This module provides access to operating system functionality that is\n" +
	"standardized by the C Standard and the POSIX standard (a thinly\n" +
	"disguised Unix interface).  Refer to the library manual and\n" +
	"corresponding Unix manual entries for more information on calls."

// --- Functions ------------------------------------------------------------

// register_at_forker appends func to the list *lst, making it first.
func register_at_forker(ts *ThreadState, lst *Value, fn Value) int {
	if fn.IsNULL() { /* nothing to register? do nothing. */
		return 0
	}
	if lst.IsNULL() {
		*lst = PyList_New(0).value()
	}
	return PyList_Append(ts, *lst, fn)
}

// _PyLong_FromUid returns the int of the user id uid.
func _PyLong_FromUid(uid uint32) Value {
	if uid == ^uint32(0) { // (uid_t)-1
		return PyLong_FromLong(-1)
	}
	return PyLong_FromUnsignedLong(uint64(uid))
}

// _PyLong_FromGid returns the int of the group id gid.
func _PyLong_FromGid(gid uint32) Value {
	if gid == ^uint32(0) { // (gid_t)-1
		return PyLong_FromLong(-1)
	}
	return PyLong_FromUnsignedLong(uint64(gid))
}

// _Py_Uid_Converter converts obj to a user id in *p, returning 1, or 0
// with an exception. orochi: uid_t is a 32-bit unsigned integer on darwin
// and linux, and long has 64 bits.
func _Py_Uid_Converter(ts *ThreadState, obj Value, p *uint32) int {
	var uid uint32
	var index Value
	var overflow int
	var result int64
	var uresult uint64

	index = _PyNumber_Index(ts, obj)
	if index.IsNULL() {
		PyErr_Format(ts, PyExc_TypeError,
			"uid should be integer, not %.200s",
			_PyType_Name(Py_TYPE(obj)))
		return 0
	}

	/*
	 * Handling uid_t is complicated for two reasons:
	 *  * Although uid_t is (always?) unsigned, it still
	 *    accepts -1.
	 *  * We don't know its size in advance--it may be
	 *    bigger than an int, or it may be smaller than
	 *    a long.
	 *
	 * So a bit of defensive programming is in order.
	 * Start with interpreting the value passed
	 * in as a signed long and see if it works.
	 */

	result, overflow = PyLong_AsLongAndOverflow(index)

	if overflow == 0 {
		uid = uint32(result)

		if result == -1 {
			if PyErr_Occurred(ts) != nil {
				goto fail
			}
			/* It's a legitimate -1, we're done. */
			goto success
		}

		/* Any other negative number is disallowed. */
		if result < 0 {
			goto underflow
		}

		/* Ensure the value wasn't truncated. */
		if int64(uid) != result { // sizeof(uid_t) < sizeof(long)
			goto underflow
		}
		goto success
	}

	if overflow < 0 {
		goto underflow
	}

	/*
	 * Okay, the value overflowed a signed long.  If it
	 * fits in an *unsigned* long, it may still be okay,
	 * as uid_t may be unsigned long on this platform.
	 */
	uresult = PyLong_AsUnsignedLong(ts, index)
	if PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			goto overflow
		}
		goto fail
	}

	uid = uint32(uresult)

	/*
	 * If uid == (uid_t)-1, the user actually passed in ULONG_MAX,
	 * but this value would get interpreted as (uid_t)-1  by chown
	 * and its siblings.   That's not what the user meant!  So we
	 * throw an overflow exception instead.   (We already
	 * handled a real -1 with PyLong_AsLongAndOverflow() above.)
	 */
	if uid == ^uint32(0) {
		goto overflow
	}

	/* Ensure the value wasn't truncated. */
	if uint64(uid) != uresult { // sizeof(uid_t) < sizeof(long)
		goto overflow
	}
	/* fallthrough */

success:
	*p = uid
	return 1

underflow:
	PyErr_SetString(ts, PyExc_OverflowError,
		"uid is less than minimum")
	goto fail

overflow:
	PyErr_SetString(ts, PyExc_OverflowError,
		"uid is greater than maximum")
	/* fallthrough */

fail:
	return 0
}

// _Py_Gid_Converter converts obj to a group id in *p, returning 1, or 0
// with an exception. orochi: gid_t is a 32-bit unsigned integer on
// darwin and linux, and long has 64 bits.
func _Py_Gid_Converter(ts *ThreadState, obj Value, p *uint32) int {
	var gid uint32
	var index Value
	var overflow int
	var result int64
	var uresult uint64

	index = _PyNumber_Index(ts, obj)
	if index.IsNULL() {
		PyErr_Format(ts, PyExc_TypeError,
			"gid should be integer, not %.200s",
			_PyType_Name(Py_TYPE(obj)))
		return 0
	}

	/*
	 * Handling gid_t is complicated for two reasons:
	 *  * Although gid_t is (always?) unsigned, it still
	 *    accepts -1.
	 *  * We don't know its size in advance--it may be
	 *    bigger than an int, or it may be smaller than
	 *    a long.
	 *
	 * So a bit of defensive programming is in order.
	 * Start with interpreting the value passed
	 * in as a signed long and see if it works.
	 */

	result, overflow = PyLong_AsLongAndOverflow(index)

	if overflow == 0 {
		gid = uint32(result)

		if result == -1 {
			if PyErr_Occurred(ts) != nil {
				goto fail
			}
			/* It's a legitimate -1, we're done. */
			goto success
		}

		/* Any other negative number is disallowed. */
		if result < 0 {
			goto underflow
		}

		/* Ensure the value wasn't truncated. */
		if int64(gid) != result { // sizeof(gid_t) < sizeof(long)
			goto underflow
		}
		goto success
	}

	if overflow < 0 {
		goto underflow
	}

	/*
	 * Okay, the value overflowed a signed long.  If it
	 * fits in an *unsigned* long, it may still be okay,
	 * as gid_t may be unsigned long on this platform.
	 */
	uresult = PyLong_AsUnsignedLong(ts, index)
	if PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			goto overflow
		}
		goto fail
	}

	gid = uint32(uresult)

	/*
	 * If gid == (gid_t)-1, the user actually passed in ULONG_MAX,
	 * but this value would get interpreted as (gid_t)-1  by chown
	 * and its siblings.   That's not what the user meant!  So we
	 * throw an overflow exception instead.   (We already
	 * handled a real -1 with PyLong_AsLongAndOverflow() above.)
	 */
	if gid == ^uint32(0) {
		goto overflow
	}

	/* Ensure the value wasn't truncated. */
	if uint64(gid) != uresult { // sizeof(gid_t) < sizeof(long)
		goto overflow
	}
	/* fallthrough */

success:
	*p = gid
	return 1

underflow:
	PyErr_SetString(ts, PyExc_OverflowError,
		"gid is less than minimum")
	goto fail

overflow:
	PyErr_SetString(ts, PyExc_OverflowError,
		"gid is greater than maximum")
	/* fallthrough */

fail:
	return 0
}

// DEFAULT_DIR_FD is the dir_fd of a path that is not relative to a
// directory descriptor.
const DEFAULT_DIR_FD = unix.AT_FDCWD

// _fd_converter converts the integer o to a file descriptor in *p,
// returning 1, or 0 with an exception.
func _fd_converter(ts *ThreadState, o Value, p *int) int {
	var overflow int
	var long_value int64

	if PyBool_Check(o) {
		if PyErr_WarnEx(ts, PyExc_RuntimeWarning,
			"bool is used as a file descriptor", 1) != 0 {
			return 0
		}
	}
	index := _PyNumber_Index(ts, o)
	if index.IsNULL() {
		return 0
	}

	long_value, overflow = PyLong_AsLongAndOverflow(index)
	if overflow > 0 || long_value > INT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"fd is greater than maximum")
		return 0
	}
	if overflow < 0 || long_value < INT_MIN {
		PyErr_SetString(ts, PyExc_OverflowError,
			"fd is less than minimum")
		return 0
	}

	*p = int(long_value)
	return 1
}

// dir_fd_converter converts the dir_fd argument o (None or an integer)
// to *p, returning 1, or 0 with an exception.
func dir_fd_converter(ts *ThreadState, o Value, p *int) int {
	if Is(o, Py_None) {
		*p = DEFAULT_DIR_FD
		return 1
	} else if PyIndex_Check(o) {
		return _fd_converter(ts, o, p)
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"argument should be integer or None, not %.200s",
			_PyType_Name(Py_TYPE(o)))
		return 0
	}
}

// _posixstate is the state of the posix module.
type _posixstate struct {
	billion             Value
	DirEntryType        Value
	ScandirIteratorType Value
	statresult_new_orig newfunc
	StatResultType      Value
	StatVFSResultType   Value
	TerminalSizeType    Value
	TimesResultType     Value
	UnameResultType     Value
	WaitidResultType    Value
	st_mode             Value
	// times() clock frequency in hertz; used by os.times()
	ticks_per_second int64

	// orochi: the callables of register_at_fork, which C keeps in the
	// interpreter (interp->before_forkers, after_forkers_parent and
	// after_forkers_child). orochi does not fork, so nothing calls them.
	before_forkers, after_forkers_parent, after_forkers_child Value
}

// get_posix_state returns the state of the posix module.
func get_posix_state(module Value) *_posixstate {
	state := asModule(module).mdState // _PyModule_GetState(module)
	return state.(*_posixstate)
}

/*
 * A PyArg_ParseTuple "converter" function
 * that handles filesystem paths in the manner
 * preferred by the os module.
 *
 * path_converter accepts (Unicode) strings and their
 * subclasses, and bytes and their subclasses.  What
 * it does with the argument depends on path.make_wide:
 *
 *   * If path.make_wide is nonzero, if we get a (Unicode)
 *     string we extract the wchar_t * and return it; if we
 *     get bytes we decode to wchar_t * and return that.
 *
 *   * If path.make_wide is zero, if we get bytes we extract
 *     the char_t * and return it; if we get a (Unicode)
 *     string we encode to char_t * and return that.
 *
 * path_converter also optionally accepts signed
 * integers (representing open file descriptors) instead
 * of path strings.
 *
 * Input fields:
 *   path.nullable
 *     If nonzero, the path is permitted to be None.
 *   path.nonstrict
 *     If nonzero, the path is permitted to contain
 *     embedded null characters and have any length.
 *   path.make_wide
 *     If nonzero, the converter always uses wide, decoding if necessary, else
 *     it always uses narrow, encoding if necessary. The default value is
 *     nonzero on Windows, else zero.
 *   path.suppress_value_error
 *     If nonzero, raising ValueError is suppressed.
 *   path.allow_fd
 *     If nonzero, the path is permitted to be a file handle
 *     (a signed int) instead of a string.
 *   path.function_name
 *     If non-NULL, path_converter will use that as the name
 *     of the function in error messages.
 *     (If path.function_name is NULL it omits the function name.)
 *   path.argument_name
 *     If non-NULL, path_converter will use that as the name
 *     of the parameter in error messages.
 *     (If path.argument_name is NULL it uses "path".)
 *
 * Output fields:
 *   path.wide
 *     Points to the path if it was expressed as Unicode
 *     or if it was bytes and decoded to Unicode.
 *   path.narrow
 *     Points to the path if it was expressed as bytes,
 *     or if it was Unicode and encoded to bytes.
 *   path.fd
 *     Contains a file descriptor if path.accept_fd was true
 *     and the caller provided a signed integer instead of any
 *     sort of string.
 *   path.is_fd
 *     True if path was provided as a file descriptor.
 *
 *     WARNING: if your "path" parameter is optional, and is
 *     unspecified, path_converter will never get called.
 *     So if you set allow_fd, you *MUST* initialize path.fd = -1
 *     yourself!
 *   path.value_error
 *     If nonzero, then suppress_value_error was specified and a ValueError
 *     occurred.
 *   path.length
 *     The length of the path in characters, if specified as
 *     a string.
 *   path.object
 *     The original object passed in (if get a PathLike object,
 *     the result of PyOS_FSPath() is treated as the original object).
 *     Own a reference to the object.
 *   path.cleanup
 *     For internal use only.  May point to a temporary object.
 *     (Pay no attention to the man behind the curtain.)
 *
 *   At most one of path.wide or path.narrow will be non-NULL.
 *   If path was None and path.nullable was set,
 *     or if path was an integer and path.allow_fd was set,
 *     both path.wide and path.narrow will be NULL
 *     and path.length will be 0.
 *
 *   path_converter takes care to not write to the path_t
 *   unless it's successful.  However it must reset the
 *   "cleanup" field each time it's called.
 *
 * Use as follows:
 *      path_t path;
 *      memset(&path, 0, sizeof(path));
 *      PyArg_ParseTuple(args, "O&", path_converter, &path);
 *      // ... use values from path ...
 *      path_cleanup(&path);
 *
 * (Note that if PyArg_Parse fails you don't need to call
 * path_cleanup().  However it is safe to do so.)
 */

// path_t is a path argument (see path_converter). orochi: a C string
// that may be NULL is a pointer here (narrow, wide). The wide string, a
// wchar_t string in C, is the generalized UTF-8 of the path, the package's
// form of a str's code points (lone surrogates included), so length counts
// its bytes where C counts wchar_t units; on darwin and linux only
// _path_normpath and _path_splitroot_ex use either.
type path_t struct {
	// Input fields
	function_name        string // C's NULL is ""
	argument_name        string // C's NULL is ""
	nullable             bool
	nonstrict            bool
	make_wide            bool
	suppress_value_error bool
	allow_fd             bool
	// Output fields
	wide        *string
	narrow      *string
	fd          int
	is_fd       bool
	value_error bool
	length      int
	object      Value
	cleanup     Value
}

// PATH_T_INITIALIZE returns a path_t with the input fields given.
func PATH_T_INITIALIZE(function_name, argument_name string, nullable, nonstrict,
	make_wide, suppress_value_error, allow_fd bool) path_t {
	return path_t{function_name: function_name, argument_name: argument_name,
		nullable: nullable, nonstrict: nonstrict, make_wide: make_wide,
		suppress_value_error: suppress_value_error, allow_fd: allow_fd,
		fd: -1}
}

// PATH_T_INITIALIZE_P is PATH_T_INITIALIZE with make_wide set on Windows
// only.
func PATH_T_INITIALIZE_P(function_name, argument_name string, nullable,
	nonstrict, suppress_value_error, allow_fd bool) path_t {
	return PATH_T_INITIALIZE(function_name, argument_name, nullable, nonstrict, false,
		suppress_value_error, allow_fd)
}

// path_cleanup releases what path_converter stored in path.
func path_cleanup(path *path_t) {
	path.wide = nil
	path.object = NULL
	path.cleanup = NULL
}

// path_converter converts the path argument o into *path (see above),
// returning Py_CLEANUP_SUPPORTED, or 0 with an exception. A NULL o cleans
// path up.
func path_converter(ts *ThreadState, o Value, path *path_t) int {
	var bytes Value
	length := 0
	var is_index, is_bytes, is_unicode bool
	var narrow string
	var wo Value
	var wide string
	var fn, res Value

	FORMAT_EXCEPTION := func(exc *TypeObject, format string) {
		function_name, sep := "", ""
		if path.function_name != "" {
			function_name, sep = path.function_name, ": "
		}
		argument_name := "path"
		if path.argument_name != "" {
			argument_name = path.argument_name
		}
		PyErr_Format(ts, exc, "%s%s"+format, function_name, sep, argument_name)
	}

	/* Py_CLEANUP_SUPPORTED support */
	if o.IsNULL() {
		path_cleanup(path)
		return 1
	}

	/* Ensure it's always safe to call path_cleanup(). */
	path.object, path.cleanup = NULL, NULL
	/* path->object owns a reference to the original object */

	if Is(o, Py_None) && path.nullable {
		path.wide = nil
		path.narrow = nil
		path.fd = -1
		goto success_exit
	}

	/* Only call this here so that we don't treat the return value of
	   os.fspath() as an fd or buffer. */
	is_index = path.allow_fd && PyIndex_Check(o)
	is_bytes = PyBytes_Check(o)
	is_unicode = PyUnicode_Check(o)

	if !is_index && !is_unicode && !is_bytes {
		/* Inline PyOS_FSPath() for better error messages. */
		fn = _PyObject_LookupSpecial(ts, o, internedStr(ts, "__fspath__"))
		if fn.IsNULL() || Is(fn, Py_None) {
			goto error_format
		}
		res = _PyObject_CallNoArgs(ts, fn)
		if res.IsNULL() {
			goto error_exit
		} else if PyUnicode_Check(res) {
			is_unicode = true
		} else if PyBytes_Check(res) {
			is_bytes = true
		} else {
			PyErr_Format(ts, PyExc_TypeError,
				"expected %.200s.__fspath__() to return str or bytes, "+
					"not %.200s", _PyType_Name(Py_TYPE(o)),
				_PyType_Name(Py_TYPE(res)))
			goto error_exit
		}

		/* still owns a reference to the original object */
		o = res
	}

	if is_unicode {
		if path.make_wide {
			// orochi: PyUnicode_AsWideCharString, which cannot fail here.
			wide = PyUnicode_AsUTF8(asStr(o))
			length = len(wide)
			if !path.nonstrict && strings.IndexByte(wide, 0) >= 0 { // wcslen(wide) != (size_t)length
				FORMAT_EXCEPTION(PyExc_ValueError,
					"embedded null character in %s")
				goto error_exit
			}

			path.wide = &wide
			path.narrow = nil
			path.fd = -1
			goto success_exit
		}
		bytes = PyUnicode_EncodeFSDefault(ts, o)
		if bytes.IsNULL() {
			goto error_exit
		}
	} else if is_bytes {
		bytes = o
	} else if is_index {
		if _fd_converter(ts, o, &path.fd) == 0 {
			goto error_exit
		}
		path.wide = nil
		path.narrow = nil
		path.is_fd = true
		goto success_exit
	} else {
		goto error_format
	}

	length = PyBytes_GET_SIZE(bytes)
	narrow = PyBytes_AS_STRING(bytes)
	if !path.nonstrict && strings.IndexByte(narrow, 0) >= 0 { // strlen(narrow) != (size_t)length
		FORMAT_EXCEPTION(PyExc_ValueError, "embedded null character in %s")
		goto error_exit
	}

	if path.make_wide {
		wo = PyUnicode_DecodeFSDefaultAndSize(ts, narrow)
		if wo.IsNULL() {
			goto error_exit
		}

		// orochi: PyUnicode_AsWideCharString, which cannot fail here.
		wide = PyUnicode_AsUTF8(asStr(wo))
		length = len(wide)
		if !path.nonstrict && strings.IndexByte(wide, 0) >= 0 { // wcslen(wide) != (size_t)length
			FORMAT_EXCEPTION(PyExc_ValueError,
				"embedded null character in %s")
			goto error_exit
		}
		path.wide = &wide
		path.narrow = nil
	} else {
		path.wide = nil
		path.narrow = &narrow
		if Is(bytes, o) {
			/* Still a reference owned by path->object, don't have to
			worry about path->narrow is used after free. */
		} else {
			path.cleanup = bytes
		}
	}
	path.fd = -1
	goto success_exit

error_format:
	{
		function_name, sep := "", ""
		if path.function_name != "" {
			function_name, sep = path.function_name, ": "
		}
		argument_name := "path"
		if path.argument_name != "" {
			argument_name = path.argument_name
		}
		var expected string
		switch {
		case path.allow_fd && path.nullable:
			expected = "string, bytes, os.PathLike, " +
				"integer or None"
		case path.allow_fd:
			expected = "string, bytes, os.PathLike or integer"
		case path.nullable:
			expected = "string, bytes, os.PathLike or None"
		default:
			expected = "string, bytes or os.PathLike"
		}
		PyErr_Format(ts, PyExc_TypeError, "%s%s%s should be %s, not %.200s",
			function_name, sep, argument_name, expected,
			_PyType_Name(Py_TYPE(o)))
	}
	goto error_exit

success_exit:
	path.value_error = false
	path.length = length
	path.object = o
	return Py_CLEANUP_SUPPORTED

error_exit:
	if !path.suppress_value_error ||
		!PyErr_ExceptionMatches(ts, PyExc_ValueError) {
		return 0
	}
	PyErr_Clear(ts)
	path.wide = nil
	path.narrow = nil
	path.fd = -1
	path.value_error = true
	path.length = 0
	path.object = NULL
	return Py_CLEANUP_SUPPORTED
}

// argument_unavailable_error raises the NotImplementedError of an
// argument that the platform cannot honor.
func argument_unavailable_error(ts *ThreadState, function_name, argument_name string) {
	function_sep := ""
	if function_name != "" { // (function_name != NULL)
		function_sep = ": "
	}
	PyErr_Format(ts, PyExc_NotImplementedError,
		"%s%s%s unavailable on this platform",
		function_name, function_sep, argument_name)
}

// dir_fd_unavailable is the converter of dir_fd for functions that cannot
// take one.
func dir_fd_unavailable(ts *ThreadState, o Value, p *int) int {
	var dir_fd int
	if dir_fd_converter(ts, o, &dir_fd) == 0 {
		return 0
	}
	if dir_fd != DEFAULT_DIR_FD {
		argument_unavailable_error(ts, "", "dir_fd")
		return 0
	}
	*p = dir_fd
	return 1
}

// fd_specified raises the error of a file descriptor that function_name
// cannot take, returning 1, or returns 0 when fd is -1.
func fd_specified(ts *ThreadState, function_name string, fd int) int {
	if fd == -1 {
		return 0
	}

	argument_unavailable_error(ts, function_name, "fd")
	return 1
}

// follow_symlinks_specified raises the error of follow_symlinks=False,
// which function_name cannot honor, returning 1, or returns 0.
func follow_symlinks_specified(ts *ThreadState, function_name string, follow_symlinks int) int {
	if follow_symlinks != 0 {
		return 0
	}

	argument_unavailable_error(ts, function_name, "follow_symlinks")
	return 1
}

// path_and_dir_fd_invalid raises the ValueError of a dir_fd given without
// a path, returning 1, or returns 0.
func path_and_dir_fd_invalid(ts *ThreadState, function_name string, path *path_t, dir_fd int) int {
	if path.wide == nil && (dir_fd != DEFAULT_DIR_FD) && path.narrow == nil {
		PyErr_Format(ts, PyExc_ValueError,
			"%s: can't specify dir_fd without matching path",
			function_name)
		return 1
	}
	return 0
}

// dir_fd_and_fd_invalid raises the ValueError of a dir_fd given with a
// file descriptor, returning 1, or returns 0.
func dir_fd_and_fd_invalid(ts *ThreadState, function_name string, dir_fd, fd int) int {
	if (dir_fd != DEFAULT_DIR_FD) && (fd != -1) {
		PyErr_Format(ts, PyExc_ValueError,
			"%s: can't specify both dir_fd and fd",
			function_name)
		return 1
	}
	return 0
}

// fd_and_follow_symlinks_invalid raises the ValueError of
// follow_symlinks=False given with a file descriptor, returning 1, or
// returns 0.
func fd_and_follow_symlinks_invalid(ts *ThreadState, function_name string, fd int,
	follow_symlinks int) int {
	if (fd >= 0) && (follow_symlinks == 0) {
		PyErr_Format(ts, PyExc_ValueError,
			"%s: cannot use fd and follow_symlinks together",
			function_name)
		return 1
	}
	return 0
}

// dir_fd_and_follow_symlinks_invalid raises the ValueError of
// follow_symlinks=False given with a dir_fd, returning 1, or returns 0.
func dir_fd_and_follow_symlinks_invalid(ts *ThreadState, function_name string, dir_fd int,
	follow_symlinks int) int {
	if (dir_fd != DEFAULT_DIR_FD) && (follow_symlinks == 0) {
		PyErr_Format(ts, PyExc_ValueError,
			"%s: cannot use dir_fd and follow_symlinks together",
			function_name)
		return 1
	}
	return 0
}

/* Return a dictionary corresponding to the POSIX environment table */

// convertenviron returns the dict of the environment, whose keys and
// values are bytes. orochi: the environment is the interpreter's
// PyConfig.Environ, or the process's when that is nil (posix_environ).
func convertenviron(ts *ThreadState) Value {
	var d Value

	d = PyDict_New()
	e := posix_environ(ts)
	if e == nil {
		return d
	}
	for _, entry := range e {
		var k Value
		var v Value
		p := strings.IndexByte(entry, '=')
		if p < 0 {
			continue
		}
		k = PyBytes_FromStringAndSize(entry[:p])
		v = PyBytes_FromStringAndSize(entry[p+1:])
		if PyDict_SetDefaultRef(ts, d, k, v, nil) < 0 {
			return NULL
		}
	}
	return d
}

// posix_environ returns the environment of the interpreter of ts: its
// PyConfig.Environ, or the process's environment when that is nil (C's
// environ). orochi: an entry ends at its first NUL, as C's strings do.
func posix_environ(ts *ThreadState) []string {
	if environ := ts.interp.config.Environ; environ != nil {
		return environ
	}
	return os.Environ()
}

// posix_setenv is setenv(name, value, 1) on the environment of the
// interpreter of ts (see posix_environ), returning its errno or 0.
// orochi: the process's environment is Go's (os.Setenv), which reaches
// the C library's in programs that use cgo; the checks of name are the C
// library's.
func posix_setenv(ts *ThreadState, name, value string) int {
	if name == "" || strings.IndexByte(name, '=') >= 0 {
		return int(unix.EINVAL)
	}
	if environ := ts.interp.config.Environ; environ != nil {
		entry := name + "=" + value
		for i, kv := range environ {
			if strings.HasPrefix(kv, name) && len(kv) > len(name) && kv[len(name)] == '=' {
				environ[i] = entry
				return 0
			}
		}
		ts.interp.config.Environ = append(environ, entry)
		return 0
	}
	return posix_errno(os.Setenv(name, value))
}

// posix_unsetenv is unsetenv(name) on the environment of the interpreter
// of ts (see posix_environ), returning its errno or 0. orochi: see
// posix_setenv; the C library removes every definition of name.
func posix_unsetenv(ts *ThreadState, name string) int {
	if name == "" || strings.IndexByte(name, '=') >= 0 {
		return int(unix.EINVAL)
	}
	if environ := ts.interp.config.Environ; environ != nil {
		kept := environ[:0]
		for _, kv := range environ {
			if strings.HasPrefix(kv, name) && len(kv) > len(name) && kv[len(name)] == '=' {
				continue
			}
			kept = append(kept, kv)
		}
		ts.interp.config.Environ = kept
		return 0
	}
	return posix_errno(os.Unsetenv(name))
}

/* Set a POSIX-specific error from errno, and return NULL */

// posix_error raises the OSError of errno and returns NULL.
func posix_error(ts *ThreadState, errno int) Value {
	return PyErr_SetFromErrno(ts, PyExc_OSError, errno)
}

// posix_path_object_error raises the OSError of errno for path and
// returns NULL.
func posix_path_object_error(ts *ThreadState, path Value, errno int) Value {
	return PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, errno, path)
}

// path_object_error raises the OSError of errno for path and returns
// NULL.
func path_object_error(ts *ThreadState, path Value, errno int) Value {
	return posix_path_object_error(ts, path, errno)
}

// path_object_error2 raises the OSError of errno for path and path2 and
// returns NULL.
func path_object_error2(ts *ThreadState, path, path2 Value, errno int) Value {
	return PyErr_SetFromErrnoWithFilenameObjects(ts, PyExc_OSError, errno, path, path2)
}

// path_error raises the OSError of errno for path and returns NULL.
func path_error(ts *ThreadState, path *path_t, errno int) Value {
	return path_object_error(ts, path.object, errno)
}

// posix_path_error raises the OSError of errno for path and returns NULL.
func posix_path_error(ts *ThreadState, path *path_t, errno int) Value {
	return posix_path_object_error(ts, path.object, errno)
}

// path_error2 raises the OSError of errno for path and path2 and returns
// NULL.
func path_error2(ts *ThreadState, path, path2 *path_t, errno int) Value {
	return path_object_error2(ts, path.object, path2.object, errno)
}

/* POSIX generic methods */

// posix_fildes_fd calls fn(fd), retrying on EINTR, and returns None, or
// NULL with an exception.
func posix_fildes_fd(ts *ThreadState, fd int, fn func(int) error) Value {
	var errno int
	async_err := 0

	for {
		// Py_BEGIN_ALLOW_THREADS
		errno = posix_errno(fn(fd))
		// Py_END_ALLOW_THREADS
		if !(errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}
	if errno != 0 {
		if async_err == 0 {
			return posix_error(ts, errno)
		}
		return NULL
	}
	return Py_None
}

// _PyLong_FileDescriptor_Converter (Objects/fileobject.c) is Argument
// Clinic's converter of file descriptors (fildes): an int or an object
// with a fileno() method.
func _PyLong_FileDescriptor_Converter(ts *ThreadState, o Value, ptr *int) int {
	fd := PyObject_AsFileDescriptor(ts, o)
	if fd == -1 {
		return 0
	}
	*ptr = fd
	return 1
}
