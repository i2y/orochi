//go:build darwin || linux

// Translates the parts of Modules/posixmodule.c and
// Modules/clinic/posixmodule.c.h of CPython 3.15.3 that the import system
// (importlib._bootstrap_external), os, posixpath, genericpath, stat,
// shutil, tempfile, pathlib, glob, fnmatch and site use on darwin and
// linux, as the built-in module posix; with _PyLong_FileDescriptor_Converter
// of Objects/fileobject.c, Argument Clinic's converter of file descriptors.
// posixmodule_darwin.go, posixmodule_linux.go and posixmodule_setids_unix.go
// hold what differs between the two platforms: the fields of stat_result, the constants of all_ins,
// the HAVE_* names of _have_functions, and the C library functions that
// golang.org/x/sys/unix does not have: on darwin translated from Apple's
// Libc, on linux written from the documented behavior of the C library.
//
// orochi: how this differs from CPython, and what is left out:
//   - Left out, and their HAVE_* names with them from _have_functions:
//     fork, fork1 and forkpty, so register_at_fork only keeps the
//     callables it is given (no Python code runs in a forked child, so they
//     are never called); plock, which the C libraries of darwin and linux do
//     not have; the Windows functions.
//   - In other files: execv, execve, system and the wait functions
//     (posixmodule_exec_unix.go); posix_spawn, posix_spawnp and the spawn*
//     functions, which CPython has in Lib/os.py
//     (posixmodule_spawn_unix.go); processes, sessions, priorities and ids
//     (posixmodule_process_unix.go, posixmodule_setids_unix.go);
//     terminals (posixmodule_tty_unix.go); sched_param and the functions of
//     linux alone (posixmodule_sched_linux.go).
//   - The functions for files that the modules above do not use are in
//     files of their own: posixmodule_vectorio_unix.go (readv, writev,
//     pwrite, preadv, pwritev), posixmodule_sendfile_darwin.go and
//     posixmodule_sendfile_linux.go (sendfile, copy_file_range, splice),
//     posixmodule_statvfs_unix.go, posixmodule_pathconf_unix.go (pathconf,
//     fpathconf, confstr), posixmodule_sync_unix.go (chroot, sync, lockf),
//     posixmodule_sync_linux.go (fdatasync, posix_fallocate,
//     posix_fadvise), posixmodule_chflags_darwin.go, posixmodule_mknod.go,
//     posixmodule_xattr_linux.go and posixmodule_linuxfds_linux.go
//     (memfd_create, eventfd, timerfd, getrandom).
//   - errno is the field errno of the thread state, ts.errno, as in
//     fileutils.go: the C library functions set it (posix_result and
//     posix_result_n for those that golang.org/x/sys/unix gives, and
//     those of posixmodule_darwin.go and posixmodule_linux.go), and the
//     error functions (posix_error, path_error and the others) read it,
//     where C sets and reads errno.
//   - Py_BEGIN_ALLOW_THREADS and Py_END_ALLOW_THREADS are
//     PyEval_SaveThread and PyEval_RestoreThread (ceval_gil.go).
//   - DirEntry and ScandirIterator are static types, shared by all
//     interpreters (registerStaticType), as _io's types are (iomodule.go).
//     CPython makes them heap types per module object with
//     PyType_FromModuleAndSpec. They stand for those heap types (see
//     specSlots of TypeObject): Python code sees the __flags__ and the
//     __module__ of heap types.
//   - The module state (_posixstate) is one per interpreter, made by the
//     first posixmodule_exec of the interpreter, not one per module
//     object: get_posix_state returns it, also where C reaches the module
//     of a type (PyType_GetModule of DirEntry's methods). So a second posix
//     module object of an interpreter (after del sys.modules['posix']) has
//     the same stat_result and other struct sequence types, where CPython
//     makes new ones.
//   - The environment is the interpreter's PyConfig.Environ (nil: the
//     process's environment, which CPython reads), so convertenviron reads
//     it and putenv and unsetenv change it.
//   - path_cleanup at the end of each Argument Clinic wrapper only frees
//     memory, and is left out.
//   - The module is built on darwin and linux only (the build constraint
//     above): on Windows, where CPython builds this file as the module nt,
//     orochi has neither module, and nothing adds one to the inittab.

package vm

import (
	"errors"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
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
	// orochi: a denial of the sandbox, whose OSError says so.
	if errno, ok := sandboxErrno(err); ok {
		return errno
	}
	return int(unix.EINVAL)
}

// posix_result returns the result of the C library function whose Go
// counterpart (golang.org/x/sys/unix's) returned err: 0, or -1 with C's
// errno, ts.errno, set. orochi: see the header.
func posix_result(ts *ThreadState, err error) int {
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return 0
}

// posix_result_n is posix_result for the Go counterpart of a C library
// function that returns a count, an offset or a descriptor:
// posix_result_n(ts)(n, err) is n, or -1 with ts.errno set.
func posix_result_n[T int | int64](ts *ThreadState) func(n T, err error) T {
	return func(n T, err error) T {
		if err != nil {
			ts.errno = posix_errno(err)
			return -1
		}
		return n
	}
}

const posix__doc__ = "This module provides access to operating system functionality that is\n" +
	"standardized by the C Standard and the POSIX standard (a thinly\n" +
	"disguised Unix interface).  Refer to the library manual and\n" +
	"corresponding Unix manual entries for more information on calls."

// --- Functions ------------------------------------------------------------

// register_at_forker appends fn to the list *lst, which it makes if
// there is none, and returns 0, or -1 with an exception.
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
		if _fd_converter(ts, o, p) == 0 {
			return 0
		}
		if ts.interp.sandbox != nil && *p != DEFAULT_DIR_FD {
			// orochi: an interpreter with a sandbox has no *at functions
			// (sandbox.go), as a platform without them.
			argument_unavailable_error(ts, "", "dir_fd")
			return 0
		}
		return 1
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
	StatxResultType     Value
	SchedParamType      Value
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

// posixStates holds the state of each interpreter's posix module
// (orochi: see the header).
var posixStates = NewInterpSlot[_posixstate]()

// get_posix_state returns the state of the posix module module. orochi:
// the state of the interpreter of ts (see the header), or nil before
// posixmodule_exec made it.
func get_posix_state(ts *ThreadState, module Value) *_posixstate {
	return posixStates.Get(ts)
}

// set_posix_state makes state the state of the posix module of the
// interpreter of ts, unless it has one, and returns the one it has.
// orochi: see the header.
func set_posix_state(ts *ThreadState, state *_posixstate) *_posixstate {
	if prev := posixStates.Get(ts); prev != nil {
		return prev
	}
	posixStates.Set(ts, state)
	return state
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
	var fn, self, res Value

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
		if lookupSpecialUnbound(ts, _Py_ID.__fspath__, o, &fn, &self) <= 0 || Is(fn, Py_None) {
			goto error_format
		}
		res = callSpecialMethod(ts, fn, self, NULL)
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
func fd_and_follow_symlinks_invalid(ts *ThreadState, function_name string, is_fd bool,
	follow_symlinks int) int {
	if is_fd && (follow_symlinks == 0) {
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
// interpreter of ts (see posix_environ): 0, or -1 with ts.errno set.
// orochi: the process's environment is Go's (os.Setenv), which reaches
// the C library's in programs that use cgo; the checks of name are the C
// library's.
func posix_setenv(ts *ThreadState, name, value string) int {
	if name == "" || strings.IndexByte(name, '=') >= 0 {
		ts.errno = int(unix.EINVAL)
		return -1
	}
	if ts.interp.config.Environ == nil && ts.interp.sandbox != nil {
		// orochi: a sandboxed interpreter changes its own view of the
		// environment only (sandbox.go).
		ts.interp.config.Environ = os.Environ()
	}
	if environ := ts.interp.config.Environ; environ != nil {
		entry := name + "=" + value
		// orochi: under configMu, against the copy that new_interpreter
		// makes of the configuration (pylifecycle.go).
		ts.interp.configMu.Lock()
		defer ts.interp.configMu.Unlock()
		for i, kv := range environ {
			if strings.HasPrefix(kv, name) && len(kv) > len(name) && kv[len(name)] == '=' {
				environ[i] = entry
				return 0
			}
		}
		ts.interp.config.Environ = append(environ, entry)
		return 0
	}
	return posix_result(ts, os.Setenv(name, value))
}

// posix_unsetenv is unsetenv(name) on the environment of the interpreter
// of ts (see posix_environ): 0, or -1 with ts.errno set. orochi: see
// posix_setenv; the C library removes every definition of name.
func posix_unsetenv(ts *ThreadState, name string) int {
	if name == "" || strings.IndexByte(name, '=') >= 0 {
		ts.errno = int(unix.EINVAL)
		return -1
	}
	if ts.interp.config.Environ == nil && ts.interp.sandbox != nil {
		// orochi: see posix_setenv.
		ts.interp.config.Environ = os.Environ()
	}
	if environ := ts.interp.config.Environ; environ != nil {
		// orochi: see posix_setenv.
		ts.interp.configMu.Lock()
		defer ts.interp.configMu.Unlock()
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
	return posix_result(ts, os.Unsetenv(name))
}

// posix_clearenv is clearenv() on the environment of the interpreter of
// ts (see posix_environ): 0, or -1 with ts.errno set. orochi: see
// posix_setenv.
func posix_clearenv(ts *ThreadState) int {
	if ts.interp.config.Environ == nil && ts.interp.sandbox != nil {
		// orochi: see posix_setenv.
		ts.interp.config.Environ = os.Environ()
	}
	if ts.interp.config.Environ != nil {
		// orochi: see posix_setenv.
		ts.interp.configMu.Lock()
		ts.interp.config.Environ = ts.interp.config.Environ[:0]
		ts.interp.configMu.Unlock()
		return 0
	}
	os.Clearenv()
	return 0
}

/* Set a POSIX-specific error from errno, and return NULL */

// posix_error raises the OSError of errno (ts.errno) and returns NULL.
func posix_error(ts *ThreadState) Value {
	return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
}

// posix_path_object_error raises the OSError of errno for path and
// returns NULL.
func posix_path_object_error(ts *ThreadState, path Value) Value {
	return PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, ts.errno, path)
}

// path_object_error raises the OSError of errno for path and returns
// NULL.
func path_object_error(ts *ThreadState, path Value) Value {
	return posix_path_object_error(ts, path)
}

// path_object_error2 raises the OSError of errno for path and path2 and
// returns NULL.
func path_object_error2(ts *ThreadState, path, path2 Value) Value {
	return PyErr_SetFromErrnoWithFilenameObjects(ts, PyExc_OSError, ts.errno, path, path2)
}

// path_error raises the OSError of errno for path and returns NULL.
func path_error(ts *ThreadState, path *path_t) Value {
	return path_object_error(ts, path.object)
}

// posix_path_error raises the OSError of errno for path and returns NULL.
func posix_path_error(ts *ThreadState, path *path_t) Value {
	return posix_path_object_error(ts, path.object)
}

// path_error2 raises the OSError of errno for path and path2 and returns
// NULL.
func path_error2(ts *ThreadState, path, path2 *path_t) Value {
	return path_object_error2(ts, path.object, path2.object)
}

/* POSIX generic methods */

// posix_fildes_fd calls fn(fd), retrying on EINTR, and returns None, or
// NULL with an exception.
func posix_fildes_fd(ts *ThreadState, fd int, fn func(int) error) Value {
	var res int
	async_err := 0

	for {
		_save := PyEval_SaveThread(ts)
		res = posix_result(ts, fn(fd))
		PyEval_RestoreThread(_save)
		if !(res != 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}
	if res != 0 {
		if async_err == 0 {
			return posix_error(ts)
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

// stat_result_fields returns the fields of os.stat_result on the platform.
// orochi: C names the fields 7 to 9 NULL and posixmodule_exec makes them
// PyStructSequence_UnnamedField (a C initializer cannot use its address);
// they have that name from the start here, since the descriptions are
// shared by the interpreters, whose posixmodule_exec may run at the same
// time.
func stat_result_fields() []PyStructSequence_Field {
	fields := []PyStructSequence_Field{
		{"st_mode", "protection bits"},
		{"st_ino", "inode"},
		{"st_dev", "device"},
		{"st_nlink", "number of hard links"},
		{"st_uid", "user ID of owner"},
		{"st_gid", "group ID of owner"},
		{"st_size", "total size, in bytes"},
		/* The NULL is replaced with PyStructSequence_UnnamedField later. */
		{PyStructSequence_UnnamedField, "integer time of last access"},
		{PyStructSequence_UnnamedField, "integer time of last modification"},
		{PyStructSequence_UnnamedField, "integer time of last change"},
		{"st_atime", "time of last access"},
		{"st_mtime", "time of last modification"},
		{"st_ctime", "time of last change"},
		{"st_atime_ns", "time of last access in nanoseconds"},
		{"st_mtime_ns", "time of last modification in nanoseconds"},
		{"st_ctime_ns", "time of last change in nanoseconds"},
	}
	if HAVE_STRUCT_STAT_ST_BLKSIZE != 0 {
		fields = append(fields, PyStructSequence_Field{"st_blksize", "blocksize for filesystem I/O"})
	}
	if HAVE_STRUCT_STAT_ST_BLOCKS != 0 {
		fields = append(fields, PyStructSequence_Field{"st_blocks", "number of blocks allocated"})
	}
	if HAVE_STRUCT_STAT_ST_RDEV != 0 {
		fields = append(fields, PyStructSequence_Field{"st_rdev", "device type (if inode device)"})
	}
	if HAVE_STRUCT_STAT_ST_FLAGS != 0 {
		fields = append(fields, PyStructSequence_Field{"st_flags", "user defined flags for file"})
	}
	if HAVE_STRUCT_STAT_ST_GEN != 0 {
		fields = append(fields, PyStructSequence_Field{"st_gen", "generation number"})
	}
	if HAVE_STRUCT_STAT_ST_BIRTHTIME != 0 {
		fields = append(fields, PyStructSequence_Field{"st_birthtime", "time of creation"})
	}
	return fields
}

// The indexes of the fields of stat_result that the platform may lack.
// orochi: MS_WINDOWS, HAVE_STRUCT_STAT_ST_FILE_ATTRIBUTES,
// HAVE_STRUCT_STAT_ST_FSTYPE and HAVE_STRUCT_STAT_ST_REPARSE_TAG are not
// defined on darwin and linux.
const (
	ST_BLKSIZE_IDX         = 15 + HAVE_STRUCT_STAT_ST_BLKSIZE
	ST_BLOCKS_IDX          = ST_BLKSIZE_IDX + HAVE_STRUCT_STAT_ST_BLOCKS
	ST_RDEV_IDX            = ST_BLOCKS_IDX + HAVE_STRUCT_STAT_ST_RDEV
	ST_FLAGS_IDX           = ST_RDEV_IDX + HAVE_STRUCT_STAT_ST_FLAGS
	ST_GEN_IDX             = ST_FLAGS_IDX + HAVE_STRUCT_STAT_ST_GEN
	ST_BIRTHTIME_IDX       = ST_GEN_IDX + HAVE_STRUCT_STAT_ST_BIRTHTIME
	ST_BIRTHTIME_NS_IDX    = ST_BIRTHTIME_IDX
	ST_FILE_ATTRIBUTES_IDX = ST_BIRTHTIME_NS_IDX
	ST_FSTYPE_IDX          = ST_FILE_ATTRIBUTES_IDX
	ST_REPARSE_TAG_IDX     = ST_FSTYPE_IDX
)

// stat_result_desc describes os.stat_result. orochi: C names it
// "stat_result" here and "os.stat_result" in posixmodule_exec; see
// stat_result_fields.
var stat_result_desc = PyStructSequence_Desc{
	"os.stat_result",     /* name */ /* see issue #19209 */
	stat_result__doc__,   /* doc */
	stat_result_fields(), // fields
	10,
}

// statvfs_result_desc describes os.statvfs_result. orochi: C names it
// "statvfs_result" here and "os.statvfs_result" in posixmodule_exec; see
// stat_result_fields.
var statvfs_result_desc = PyStructSequence_Desc{
	"os.statvfs_result",   /* name */ /* see issue #19209 */
	statvfs_result__doc__, /* doc */
	[]PyStructSequence_Field{
		{"f_bsize", ""},
		{"f_frsize", ""},
		{"f_blocks", ""},
		{"f_bfree", ""},
		{"f_bavail", ""},
		{"f_files", ""},
		{"f_ffree", ""},
		{"f_favail", ""},
		{"f_flag", ""},
		{"f_namemax", ""},
		{"f_fsid", ""},
	},
	10,
}

// waitid_result_desc describes posix.waitid_result (HAVE_WAITID).
// orochi: C names it "waitid_result" here and MODNAME ".waitid_result"
// in posixmodule_exec; see stat_result_fields.
var waitid_result_desc = PyStructSequence_Desc{
	MODNAME + ".waitid_result", /* name */
	waitid_result__doc__,       /* doc */
	[]PyStructSequence_Field{
		{"si_pid", ""},
		{"si_uid", ""},
		{"si_signo", ""},
		{"si_status", ""},
		{"si_code", ""},
	},
	5,
}

// statresult_new is the tp_new of os.stat_result: the struct sequence's,
// then the float times are the int ones where they are None.
func statresult_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var result Value

	// ht_module doesn't get set in PyStructSequence_NewType(),
	// so we can't use PyType_GetModule().
	mod := PyImport_GetModule(ts, internedValue(ts, MODNAME))
	if mod.IsNULL() {
		return NULL
	}
	state := get_posix_state(ts, mod)
	if state == nil {
		return NULL
	}

	result = state.statresult_new_orig(ts, typ, args, kwds)
	if result.IsNULL() {
		return NULL
	}
	/* If we have been initialized from a tuple,
	   st_?time might be set to None. Initialize it
	   from the int slots.  */
	for i := 7; i <= 9; i++ {
		if Is(PyStructSequence_GET_ITEM(result, i+3), Py_None) {
			PyStructSequence_SET_ITEM(result, i+3, PyStructSequence_GET_ITEM(result, i))
		}
	}
	return result
}

// orochi: _posix_clear, _posix_traverse and _posix_free are left out:
// the garbage collector of Go frees the module state.

// stat_nanosecond_timestamp returns the int of sec seconds and nsec
// nanoseconds in nanoseconds.
func stat_nanosecond_timestamp(ts *ThreadState, state *_posixstate, sec time_t, nsec uint64) Value {
	const SEC_TO_NS = 1000000000
	// orochi: time_t is 64 bits where orochi runs (SIZEOF_TIME_T != 4).
	/* 1677-09-21 00:12:44 to 2262-04-11 23:47:15 UTC inclusive */
	if math.MinInt64/SEC_TO_NS <= sec && sec <= math.MaxInt64/SEC_TO_NS-1 {
		return PyLong_FromLongLong(int64(sec)*SEC_TO_NS + int64(nsec))
	}
	s := _PyLong_FromTime_t(sec)
	ns_fractional := PyLong_FromUnsignedLong(nsec)
	if s.IsNULL() || ns_fractional.IsNULL() {
		return NULL
	}
	s_in_ns := PyNumber_Multiply(ts, s, state.billion)
	if s_in_ns.IsNULL() {
		return NULL
	}
	return PyNumber_Add(ts, s_in_ns, ns_fractional)
}

// fill_time stores the time sec + nsec nanoseconds in the fields of v at
// s_index (the int), f_index (the float) and ns_index (the int of
// nanoseconds), each when it is not negative, returning 0, or -1 with an
// exception.
func fill_time(ts *ThreadState, state *_posixstate, v Value, s_index, f_index, ns_index int, sec time_t, nsec uint64) int {
	if s_index >= 0 {
		s := _PyLong_FromTime_t(sec)
		if s.IsNULL() {
			return -1
		}
		PyStructSequence_SET_ITEM(v, s_index, s)
	}

	if f_index >= 0 {
		var float_s Value
		// orochi: Go fuses the multiplication and the addition of
		// sec + 1e-9*nsec into one instruction where the processor has one
		// (arm64), as clang fuses C's by default, so that darwin's results
		// are CPython's; gcc does not fuse them in the -std=c11 that
		// CPython's configure gives it, so on linux the conversion of the
		// product rounds it first, as C's multiplication does.
		if __APPLE__ {
			float_s = PyFloat_FromDouble(float64(sec) + 1e-9*float64(nsec))
		} else {
			float_s = PyFloat_FromDouble(float64(sec) + float64(1e-9*float64(nsec)))
		}
		if float_s.IsNULL() {
			return -1
		}
		PyStructSequence_SET_ITEM(v, f_index, float_s)
	}

	if ns_index >= 0 {
		ns_total := stat_nanosecond_timestamp(ts, state, sec, nsec)
		if ns_total.IsNULL() {
			return -1
		}
		PyStructSequence_SET_ITEM(v, ns_index, ns_total)
	}
	return 0
}

/* pack a system stat C structure into the Python stat tuple
   (used by posix_stat() and posix_fstat()) */

// _pystat_fromstructstat returns the stat_result of st, or NULL with an
// exception.
func _pystat_fromstructstat(ts *ThreadState, module Value, st *STRUCT_STAT) Value {
	state := get_posix_state(ts, module)
	StatResultType := state.StatResultType
	v := PyStructSequence_New(ts, asType(StatResultType))
	if v.IsNULL() {
		return NULL
	}
	var ansec, mnsec, cnsec uint64
	failed := false
	SET_ITEM := func(pos int, obj Value) {
		if failed {
			return
		}
		if obj.IsNULL() {
			failed = true
			return
		}
		PyStructSequence_SET_ITEM(v, pos, obj)
	}

	SET_ITEM(0, PyLong_FromLong(int64(st.Mode)))
	SET_ITEM(1, PyLong_FromUnsignedLongLong(uint64(st.Ino)))
	SET_ITEM(2, _PyLong_FromDev(dev_t(st.Dev)))
	SET_ITEM(3, PyLong_FromLong(int64(st.Nlink)))
	SET_ITEM(4, _PyLong_FromUid(st.Uid))
	SET_ITEM(5, _PyLong_FromGid(st.Gid))
	SET_ITEM(6, PyLong_FromLongLong(int64(st.Size)))
	if failed {
		goto error
	}

	// Set st_atime, st_mtime and st_ctime
	// HAVE_STAT_TV_NSEC (linux), HAVE_STAT_TV_NSEC2 (darwin)
	ansec = uint64(st.Atim.Nsec)
	mnsec = uint64(st.Mtim.Nsec)
	cnsec = uint64(st.Ctim.Nsec)
	if fill_time(ts, state, v, 7, 10, 13, time_t(st.Atim.Sec), ansec) < 0 {
		goto error
	}
	if fill_time(ts, state, v, 8, 11, 14, time_t(st.Mtim.Sec), mnsec) < 0 {
		goto error
	}
	if fill_time(ts, state, v, 9, 12, 15, time_t(st.Ctim.Sec), cnsec) < 0 {
		goto error
	}

	if HAVE_STRUCT_STAT_ST_BLKSIZE != 0 {
		SET_ITEM(ST_BLKSIZE_IDX, PyLong_FromLong(int64(st.Blksize)))
	}
	if HAVE_STRUCT_STAT_ST_BLOCKS != 0 {
		SET_ITEM(ST_BLOCKS_IDX, PyLong_FromLong(int64(st.Blocks)))
	}
	if HAVE_STRUCT_STAT_ST_RDEV != 0 {
		SET_ITEM(ST_RDEV_IDX, _PyLong_FromDev(dev_t(st.Rdev)))
	}
	if HAVE_STRUCT_STAT_ST_GEN != 0 {
		SET_ITEM(ST_GEN_IDX, PyLong_FromLong(int64(st_gen(st))))
	}
	if HAVE_STRUCT_STAT_ST_BIRTHTIME != 0 {
		var bsec, bnsec uint64
		birthtime := st_birthtimespec(st)
		bsec = uint64(int64(birthtime.Sec)) // (long)st->st_birthtime
		// HAVE_STAT_TV_NSEC2
		bnsec = uint64(birthtime.Nsec)
		// orochi: fused on arm64, as clang fuses C's (see fill_time).
		SET_ITEM(ST_BIRTHTIME_IDX, PyFloat_FromDouble(float64(bsec)+float64(bnsec)*1e-9))
	}
	if HAVE_STRUCT_STAT_ST_FLAGS != 0 {
		SET_ITEM(ST_FLAGS_IDX, PyLong_FromLong(int64(st_flags(st))))
	}
	if failed {
		goto error
	}

	return v

error:
	return NULL
}

/* POSIX methods */

// posix_do_stat is stat, lstat and fstat of path (a path or a file
// descriptor), relative to dir_fd, following symbolic links or not.
func posix_do_stat(ts *ThreadState, module Value, function_name string, path *path_t,
	dir_fd int, follow_symlinks int) Value {
	var st STRUCT_STAT
	var result int

	if path_and_dir_fd_invalid(ts, "stat", path, dir_fd) != 0 ||
		dir_fd_and_fd_invalid(ts, "stat", dir_fd, path.fd) != 0 ||
		fd_and_follow_symlinks_invalid(ts, "stat", path.is_fd, follow_symlinks) != 0 {
		return NULL
	}

	if ts.interp.programFiles != nil && !path.is_fd && path.narrow != nil {
		// orochi: a file of the program in the binary (program_files.go).
		if err, ours := programStat(ts, *path.narrow, &st); ours {
			if posix_result(ts, err) != 0 {
				return path_error(ts, path)
			}
			return _pystat_fromstructstat(ts, module, &st)
		}
	}

	sb := ts.interp.sandbox
	settled, written := false, ts.interp.fin.written // orochi: dropped_files.go
again:
	_save := PyEval_SaveThread(ts)
	if sb != nil && path.is_fd {
		// orochi: a descriptor of the code (sandbox_fds.go).
		result = posix_result(ts, sb.WithFd(path.fd, func() error { return unix.Fstat(path.fd, &st) }))
	} else if path.is_fd {
		result = posix_result(ts, unix.Fstat(path.fd, &st)) // FSTAT
	} else if sb != nil {
		// orochi: a Read entry (sandbox.go).
		result = posix_result(ts, sb.Stat(*path.narrow, follow_symlinks != 0, &st))
	} else if (follow_symlinks == 0) && (dir_fd == DEFAULT_DIR_FD) { // HAVE_LSTAT
		result = posix_result(ts, unix.Lstat(*path.narrow, &st)) // LSTAT
	} else if (dir_fd != DEFAULT_DIR_FD) || follow_symlinks == 0 { // HAVE_FSTATAT
		flags := 0
		if follow_symlinks == 0 {
			flags = unix.AT_SYMLINK_NOFOLLOW
		}
		result = posix_result(ts, unix.Fstatat(dir_fd, *path.narrow, &st, flags))
	} else {
		result = posix_result(ts, unix.Stat(*path.narrow, &st)) // STAT
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error(ts, path)
	}

	if !settled && (settleFile(ts, &st, nil) || written != ts.interp.fin.written) {
		// orochi: the program dropped a file object with data for the file.
		settled = true
		goto again
	}
	if path.is_fd {
		programFstat(ts, path.fd, &st) // orochi: program_files.go
	}
	return _pystat_fromstructstat(ts, module, &st)
}

// os_stat_impl is os.stat.
func os_stat_impl(ts *ThreadState, module Value, path *path_t, dir_fd int, follow_symlinks int) Value {
	return posix_do_stat(ts, module, "stat", path, dir_fd, follow_symlinks)
}

// os_lstat_impl is os.lstat.
func os_lstat_impl(ts *ThreadState, module Value, path *path_t, dir_fd int) Value {
	follow_symlinks := 0
	return posix_do_stat(ts, module, "lstat", path, dir_fd, follow_symlinks)
}

// os_access_impl is os.access.
func os_access_impl(ts *ThreadState, module Value, path *path_t, mode int, dir_fd int,
	effective_ids int, follow_symlinks int) int {
	var return_value int
	var result int

	sb := ts.interp.sandbox
	if sb != nil && mode&^(unix.R_OK|unix.W_OK|unix.X_OK) != 0 {
		return 0 // orochi: as for a mode that the system does not know
	}
	if ts.interp.programFiles != nil {
		// orochi: a file of the program in the binary (program_files.go).
		if err, ours := programAccess(ts, *path.narrow, uint32(mode)); ours {
			return b2i(err == nil)
		}
	}
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: a Read entry, and W_OK is false where the sandbox does
		// not allow writing (sandbox.go).
		result = posix_result(ts, sb.Access(*path.narrow, uint32(mode), follow_symlinks != 0, effective_ids != 0))
	} else if (dir_fd != DEFAULT_DIR_FD) ||
		effective_ids != 0 ||
		follow_symlinks == 0 { // HAVE_FACCESSAT
		flags := 0
		if follow_symlinks == 0 {
			flags |= unix.AT_SYMLINK_NOFOLLOW
		}
		if effective_ids != 0 {
			flags |= unix.AT_EACCESS
		}
		result = posix_result(ts, unix.Faccessat(dir_fd, *path.narrow, uint32(mode), flags))
	} else {
		result = posix_result(ts, unix.Access(*path.narrow, uint32(mode)))
	}
	PyEval_RestoreThread(_save)

	return_value = 0
	if result == 0 {
		return_value = 1
	}
	return return_value
}

// os_chdir_impl is os.chdir.
func os_chdir_impl(ts *ThreadState, module Value, path *path_t) Value {
	var result int

	if PySys_Audit(ts, "os.chdir", path.object) < 0 {
		return NULL
	}
	if !sandboxOwnProcess(ts) {
		// orochi: the working directory is the whole process's.
		if path.is_fd {
			return sandboxForbid(ts)
		}
		ts.interp.sandbox.note(SandboxRefusedNever, "")
		return sandboxRaise(ts, errSandboxForbidden, path.object)
	}
	sb := ts.interp.sandbox

	_save := PyEval_SaveThread(ts)
	if sb != nil && path.is_fd {
		result = posix_result(ts, sb.Fchdir(path.fd))
	} else if sb != nil {
		result = posix_result(ts, sb.Chdir(*path.narrow))
	} else if path.is_fd { // HAVE_FCHDIR
		result = posix_result(ts, unix.Fchdir(path.fd))
	} else {
		result = posix_result(ts, unix.Chdir(*path.narrow))
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error(ts, path)
	}

	return Py_None
}

// os_fchdir_impl is os.fchdir (HAVE_FCHDIR).
func os_fchdir_impl(ts *ThreadState, module Value, fd int) Value {
	if PySys_Audit(ts, "os.chdir", fd) < 0 {
		return NULL
	}
	if !sandboxOwnProcess(ts) {
		// orochi: the working directory is the whole process's.
		return sandboxForbid(ts)
	}
	if sb := ts.interp.sandbox; sb != nil {
		return posix_fildes_fd(ts, fd, sb.Fchdir)
	}
	return posix_fildes_fd(ts, fd, unix.Fchdir)
}

// CHMOD_DEFAULT_FOLLOW_SYMLINKS is the default of chmod's follow_symlinks
// (0 on Windows).
const CHMOD_DEFAULT_FOLLOW_SYMLINKS = 1

// os_chmod_impl is os.chmod.
func os_chmod_impl(ts *ThreadState, module Value, path *path_t, mode int, dir_fd int,
	follow_symlinks int) Value {
	var result int
	fchmodat_nofollow_unsupported := false

	audit_dir_fd := dir_fd
	if dir_fd == DEFAULT_DIR_FD {
		audit_dir_fd = -1
	}
	if PySys_Audit(ts, "os.chmod", path.object, mode, audit_dir_fd) < 0 {
		return NULL
	}

	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil && path.is_fd {
		// orochi: a change through a descriptor of the code (sandbox.go,
		// sandbox_fds.go).
		result = posix_result(ts, sb.WithFd(path.fd, func() error {
			return sb.Fchmod(path.fd, uint32(mode))
		}))
	} else if sb != nil {
		// orochi: a Write entry (sandbox.go).
		result = posix_result(ts, sb.Chmod(*path.narrow, uint32(mode), follow_symlinks != 0))
		fchmodat_nofollow_unsupported = result != 0 &&
			((ts.errno == int(unix.ENOTSUP)) || (ts.errno == int(unix.EOPNOTSUPP))) &&
			follow_symlinks == 0
	} else if path.is_fd { // HAVE_FCHMOD
		result = posix_result(ts, unix.Fchmod(path.fd, uint32(mode)))
	} else if HAVE_LCHMOD && (follow_symlinks == 0) && (dir_fd == DEFAULT_DIR_FD) {
		result = lchmod(ts, *path.narrow, uint32(mode))
	} else if (dir_fd != DEFAULT_DIR_FD) || follow_symlinks == 0 { // HAVE_FCHMODAT
		/*
		 * fchmodat() doesn't currently support AT_SYMLINK_NOFOLLOW!
		 * The documentation specifically shows how to use it,
		 * and then says it isn't implemented yet.
		 * (true on linux with glibc 2.15, and openindiana 3.x)
		 *
		 * Once it is supported, os.chmod will automatically
		 * support dir_fd and follow_symlinks=False.  (Hopefully.)
		 * Until then, we need to be careful what exception we raise.
		 */
		flags := 0
		if follow_symlinks == 0 {
			flags = unix.AT_SYMLINK_NOFOLLOW
		}
		result = fchmodat(ts, dir_fd, *path.narrow, uint32(mode), flags)
		/*
		 * But wait!  We can't throw the exception without allowing threads,
		 * and we can't do that in this nested scope.  (Macro trickery, sigh.)
		 */
		fchmodat_nofollow_unsupported = result != 0 &&
			((ts.errno == int(unix.ENOTSUP)) || (ts.errno == int(unix.EOPNOTSUPP))) &&
			follow_symlinks == 0
	} else {
		result = posix_result(ts, unix.Chmod(*path.narrow, uint32(mode))) // HAVE_CHMOD
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		if fchmodat_nofollow_unsupported {
			if dir_fd != DEFAULT_DIR_FD {
				dir_fd_and_follow_symlinks_invalid(ts, "chmod",
					dir_fd, follow_symlinks)
			} else {
				follow_symlinks_specified(ts, "chmod", follow_symlinks)
			}
			return NULL
		} else {
			return path_error(ts, path)
		}
	}

	return Py_None
}

// os_fchmod_impl is os.fchmod (HAVE_FCHMOD).
func os_fchmod_impl(ts *ThreadState, module Value, fd int, mode int) Value {
	var res int

	if PySys_Audit(ts, "os.chmod", fd, mode, -1) < 0 {
		return NULL
	}
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: a change through a descriptor (sandbox.go).
		_save := PyEval_SaveThread(ts)
		res = posix_result(ts, sb.Fchmod(fd, uint32(mode)))
		PyEval_RestoreThread(_save)
		if res != 0 {
			return posix_error(ts)
		}
		return Py_None
	}

	async_err := 0
	for {
		_save := PyEval_SaveThread(ts)
		res = posix_result(ts, unix.Fchmod(fd, uint32(mode)))
		PyEval_RestoreThread(_save)
		if !(res != 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}
	if res != 0 {
		if async_err == 0 {
			return posix_error(ts)
		}
		return NULL
	}

	return Py_None
}

// os_lchmod_impl is os.lchmod (HAVE_LCHMOD: darwin).
func os_lchmod_impl(ts *ThreadState, module Value, path *path_t, mode int) Value {
	var res int
	if PySys_Audit(ts, "os.chmod", path.object, mode, -1) < 0 {
		return NULL
	}
	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: a Write entry (sandbox.go).
		res = posix_result(ts, sb.Chmod(*path.narrow, uint32(mode), false))
	} else {
		res = lchmod(ts, *path.narrow, uint32(mode))
	}
	PyEval_RestoreThread(_save)
	if res != 0 {
		path_error(ts, path)
		return NULL
	}
	return Py_None
}

// os_fsync_impl is os.fsync (HAVE_FSYNC).
func os_fsync_impl(ts *ThreadState, module Value, fd int) Value {
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	return posix_fildes_fd(ts, fd, unix.Fsync)
}

// os_chown_impl is os.chown (HAVE_CHOWN).
func os_chown_impl(ts *ThreadState, module Value, path *path_t, uid uint32, gid uint32,
	dir_fd int, follow_symlinks int) Value {
	var result int

	if dir_fd_and_fd_invalid(ts, "chown", dir_fd, path.fd) != 0 ||
		fd_and_follow_symlinks_invalid(ts, "chown", path.is_fd, follow_symlinks) != 0 {
		return NULL
	}

	audit_dir_fd := dir_fd
	if dir_fd == DEFAULT_DIR_FD {
		audit_dir_fd = -1
	}
	if PySys_Audit(ts, "os.chown", path.object, uid, gid, audit_dir_fd) < 0 {
		return NULL
	}

	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil && path.is_fd {
		// orochi: a change through a descriptor of the code (sandbox.go,
		// sandbox_fds.go).
		result = posix_result(ts, sb.WithFd(path.fd, func() error {
			if err := sb.CheckFdChange(path.fd); err != nil {
				return err
			}
			return unix.Fchown(path.fd, int(int32(uid)), int(int32(gid)))
		}))
	} else if sb != nil {
		// orochi: a Write entry (sandbox.go).
		result = posix_result(ts, sb.Chown(*path.narrow, int(int32(uid)), int(int32(gid)), follow_symlinks != 0))
	} else if path.is_fd { // HAVE_FCHOWN
		result = posix_result(ts, unix.Fchown(path.fd, int(int32(uid)), int(int32(gid))))
	} else if (follow_symlinks == 0) && (dir_fd == DEFAULT_DIR_FD) { // HAVE_LCHOWN
		result = posix_result(ts, unix.Lchown(*path.narrow, int(int32(uid)), int(int32(gid))))
	} else if (dir_fd != DEFAULT_DIR_FD) || (follow_symlinks == 0) { // HAVE_FCHOWNAT
		flags := 0
		if follow_symlinks == 0 {
			flags = unix.AT_SYMLINK_NOFOLLOW
		}
		result = posix_result(ts, unix.Fchownat(dir_fd, *path.narrow, int(int32(uid)), int(int32(gid)), flags))
	} else {
		result = posix_result(ts, unix.Chown(*path.narrow, int(int32(uid)), int(int32(gid))))
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error(ts, path)
	}

	return Py_None
}

// os_fchown_impl is os.fchown (HAVE_FCHOWN).
func os_fchown_impl(ts *ThreadState, module Value, fd int, uid uint32, gid uint32) Value {
	var res int
	async_err := 0

	if PySys_Audit(ts, "os.chown", fd, uid, gid, -1) < 0 {
		return NULL
	}
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: a change through a descriptor (sandbox.go).
		if posix_result(ts, sb.CheckFdChange(fd)) != 0 {
			return posix_error(ts)
		}
	}

	for {
		_save := PyEval_SaveThread(ts)
		res = posix_result(ts, unix.Fchown(fd, int(int32(uid)), int(int32(gid))))
		PyEval_RestoreThread(_save)
		if !(res != 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}
	if res != 0 {
		if async_err == 0 {
			return posix_error(ts)
		}
		return NULL
	}

	return Py_None
}

// os_lchown_impl is os.lchown (HAVE_LCHOWN).
func os_lchown_impl(ts *ThreadState, module Value, path *path_t, uid uint32, gid uint32) Value {
	var res int
	if PySys_Audit(ts, "os.chown", path.object, uid, gid, -1) < 0 {
		return NULL
	}
	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: a Write entry (sandbox.go).
		res = posix_result(ts, sb.Chown(*path.narrow, int(int32(uid)), int(int32(gid)), false))
	} else {
		res = posix_result(ts, unix.Lchown(*path.narrow, int(int32(uid)), int(int32(gid))))
	}
	PyEval_RestoreThread(_save)
	if res != 0 {
		return path_error(ts, path)
	}
	return Py_None
}

// posix_getcwd returns the current working directory, as bytes if
// use_bytes is set, else as str.
func posix_getcwd(ts *ThreadState, use_bytes int) Value {
	const chunk = 1024
	var buf []byte
	var cwd []byte
	buflen := 0

	_save := PyEval_SaveThread(ts)
	for {
		// orochi: C checks buflen against PY_SSIZE_T_MAX and the result
		// of PyMem_RawRealloc; a Go allocation does not fail.
		buflen += chunk
		buf = make([]byte, buflen)

		cwd = getcwd(ts, buf)
		if !(cwd == nil && ts.errno == ERANGE) {
			break
		}
	}
	PyEval_RestoreThread(_save)

	if cwd == nil {
		posix_error(ts)
		return NULL
	}

	var obj Value
	if use_bytes != 0 {
		obj = PyBytes_FromStringAndSize(string(cwd))
	} else {
		obj = PyUnicode_DecodeFSDefault(ts, string(cwd))
	}
	if __linux__ {
		if len(cwd) == 0 || cwd[0] != '/' {
			/*
			 * On Linux >= 2.6.36 with glibc < 2.27, getcwd() can return a
			 * relative pathname starting with '(unreachable)'. We detect this
			 * and fail with ENOENT, matching newer glibc behaviour.
			 */
			ts.errno = ENOENT
			path_object_error(ts, obj)
			return NULL
		}
	}
	return obj
}

// os_getcwd_impl is os.getcwd.
func os_getcwd_impl(ts *ThreadState, module Value) Value {
	return posix_getcwd(ts, 0)
}

// os_getcwdb_impl is os.getcwdb.
func os_getcwdb_impl(ts *ThreadState, module Value) Value {
	return posix_getcwd(ts, 1)
}

// os_link_impl is os.link (HAVE_LINK).
func os_link_impl(ts *ThreadState, module Value, src *path_t, dst *path_t, src_dir_fd int,
	dst_dir_fd int, follow_symlinks int) Value {
	var result int

	// HAVE_LINKAT
	if follow_symlinks < 0 {
		follow_symlinks = 1
	}

	audit_src_dir_fd, audit_dst_dir_fd := src_dir_fd, dst_dir_fd
	if src_dir_fd == DEFAULT_DIR_FD {
		audit_src_dir_fd = -1
	}
	if dst_dir_fd == DEFAULT_DIR_FD {
		audit_dst_dir_fd = -1
	}
	if PySys_Audit(ts, "os.link", src.object, dst.object,
		audit_src_dir_fd, audit_dst_dir_fd) < 0 {
		return NULL
	}

	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: Write entries for both paths (sandbox.go).
		result = posix_result(ts, sb.Link(*src.narrow, *dst.narrow, follow_symlinks != 0))
	} else {
		flags := 0
		if follow_symlinks != 0 {
			flags = unix.AT_SYMLINK_FOLLOW
		}
		result = posix_result(ts, unix.Linkat(src_dir_fd, *src.narrow,
			dst_dir_fd, *dst.narrow, flags))
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error2(ts, src, dst)
	}

	return Py_None
}

// posix_DIR is the C library's DIR, a directory stream, as the C
// libraries of darwin and linux make it: a file descriptor read in blocks
// with the system call of their readdir (posix_getdents: getdirentries64
// on darwin, getdents64 on linux), whose entries readdir returns one at a
// time, skipping those the C library skips (posix_readdir_skip: on darwin
// those whose inode is 0 and whiteouts; glibc skips none since 2.37).
// orochi: Apple's readdir also hides the duplicate names of union mounts
// (DTF_NODUP), which this does not.
type posix_DIR struct {
	fd       int
	buf      []byte
	pos, end int
	basep    uintptr // getdirentries64's position (darwin)

	// orochi: of a directory of the program in the binary, which has no
	// descriptor (fd is -1), the entries that readdir has not returned
	// (program_files.go).
	program []posix_dirent
}

// posix_dirent is the part of the C library's struct dirent that
// posixmodule.c reads.
type posix_dirent struct {
	d_ino  uint64
	d_type uint8
	d_name string
}

// opendir is the C library's opendir: the directory stream of the
// directory name, or nil with ts.errno set.
func opendir(ts *ThreadState, name string) *posix_DIR {
	if entries, err, ours := programReadDir(ts, name); ours { // orochi: program_files.go
		if err != nil {
			ts.errno = posix_errno(err)
			return nil
		}
		return &posix_DIR{fd: -1, program: entries}
	}
	var fd int
	var err error
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: a Read entry (sandbox.go).
		fd, err = sb.Open(name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	} else {
		fd, err = unix.Open(name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	}
	if err != nil {
		ts.errno = posix_errno(err)
		return nil
	}
	return &posix_DIR{fd: fd, buf: make([]byte, posix_DIRBLKSIZ)}
}

// fdopendir is the C library's fdopendir: the directory stream of the
// descriptor fd, which it then owns, or nil with ts.errno set. fd must be
// a directory; it is made close-on-exec.
func fdopendir(ts *ThreadState, fd int) *posix_DIR {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		ts.errno = posix_errno(err)
		return nil
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		ts.errno = ENOTDIR
		return nil
	}
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: a Read entry for the directory that fd names now, as
		// for a listing by path: the descriptor may be the host's
		// (sandbox.go).
		if err := sb.CheckFdRead(fd); err != nil {
			ts.errno = posix_errno(err)
			return nil
		}
	}
	if fdopendir_check(ts, fd) < 0 {
		return nil
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, unix.FD_CLOEXEC); err != nil {
		ts.errno = posix_errno(err)
		return nil
	}
	return &posix_DIR{fd: fd, buf: make([]byte, posix_DIRBLKSIZ)}
}

// readdir is the C library's readdir: the next entry of dirp, or nil at
// its end (leaving ts.errno as it is) or with ts.errno set on an error.
func readdir(ts *ThreadState, dirp *posix_DIR) *posix_dirent {
	if dirp.fd < 0 { // orochi: program_files.go
		if len(dirp.program) == 0 {
			return nil
		}
		ep := &dirp.program[0]
		dirp.program = dirp.program[1:]
		return ep
	}
	for {
		if dirp.pos >= dirp.end {
			n := posix_getdents(ts, dirp.fd, dirp.buf, &dirp.basep)
			if n <= 0 {
				return nil
			}
			dirp.pos, dirp.end = 0, n
		}
		reclen, ep := posix_parse_dirent(dirp.buf[dirp.pos:dirp.end])
		if reclen <= 0 {
			// orochi: a record that does not fit in what the system
			// call returned (the C libraries trust the kernel here).
			dirp.pos = dirp.end
			ts.errno = int(unix.EIO)
			return nil
		}
		dirp.pos += reclen
		if posix_readdir_skip(&ep) {
			continue
		}
		return &ep
	}
}

// rewinddir is the C library's rewinddir: dirp reads from its start
// again.
func rewinddir(dirp *posix_DIR) {
	unix.Seek(dirp.fd, 0, 0)
	dirp.pos, dirp.end, dirp.basep = 0, 0, 0
}

// closedir is the C library's closedir: it closes dirp and its
// descriptor, returning 0, or -1 with ts.errno set.
func closedir(ts *ThreadState, dirp *posix_DIR) int {
	return posix_result(ts, dirp.close())
}

// close closes the descriptor of dirp, if it has one.
func (dirp *posix_DIR) close() error {
	if dirp.fd < 0 {
		return nil
	}
	return unix.Close(dirp.fd)
}

// _posix_listdir returns the names of the entries of the directory path
// (but . and ..), or NULL with an exception.
func _posix_listdir(ts *ThreadState, path *path_t, list Value) Value {
	var v Value
	var dirp *posix_DIR
	var ep *posix_dirent
	var return_str bool /* if false, return bytes */
	fd := -1            // HAVE_FDOPENDIR

	// orochi: the thread can end when it takes the GIL (restore_or).
	closed := false
	defer func() {
		if dirp != nil && !closed {
			dirp.close()
		}
	}()

	ts.errno = 0
	if path.is_fd { // HAVE_FDOPENDIR
		/* closedir() closes the FD, so we duplicate it */
		fd = sandboxDupFd(ts, path.fd) // orochi: _Py_dup (sandbox_fds.go)
		if fd == -1 {
			return NULL
		}

		return_str = true

		_save := PyEval_SaveThread(ts)
		dirp = fdopendir(ts, fd)
		PyEval_RestoreThread(_save)
	} else {
		var name string
		if path.narrow != nil {
			name = *path.narrow
			/* only return bytes if they specified a bytes object */
			return_str = !PyBytes_Check(path.object)
		} else {
			name = "."
			return_str = true
		}

		_save := PyEval_SaveThread(ts)
		dirp = opendir(ts, name)
		PyEval_RestoreThread(_save)
		if dirp == nil && collectDescriptors(ts) { // orochi: dropped_files.go
			dirp = opendir(ts, name)
		}
	}

	if dirp == nil {
		path_error(ts, path)
		list = NULL
		if fd != -1 {
			_save := PyEval_SaveThread(ts)
			unix.Close(fd)
			PyEval_RestoreThread(_save)
		}
		goto exit
	}
	list = PyList_New(0).value()
	for {
		ts.errno = 0
		_save := PyEval_SaveThread(ts)
		ep = readdir(ts, dirp)
		PyEval_RestoreThread(_save)
		if ep == nil {
			if ts.errno == 0 {
				break
			} else {
				path_error(ts, path)
				list = NULL
				goto exit
			}
		}
		if ep.d_name[0] == '.' &&
			(len(ep.d_name) == 1 ||
				(ep.d_name[1] == '.' && len(ep.d_name) == 2)) {
			continue
		}
		if return_str {
			v = PyUnicode_DecodeFSDefaultAndSize(ts, ep.d_name)
		} else {
			v = PyBytes_FromStringAndSize(ep.d_name)
		}
		if v.IsNULL() {
			list = NULL
			break
		}
		if PyList_Append(ts, list, v) != 0 {
			list = NULL
			break
		}
	}

exit:
	if dirp != nil {
		_save := PyEval_SaveThread(ts)
		if fd > -1 { // HAVE_FDOPENDIR
			rewinddir(dirp)
		}
		closed = true
		closedir(ts, dirp)
		PyEval_RestoreThread(_save)
	}

	return list
} /* end of _posix_listdir */

// os_listdir_impl is os.listdir.
func os_listdir_impl(ts *ThreadState, module Value, path *path_t) Value {
	obj := path.object
	if obj.IsNULL() {
		obj = Py_None
	}
	if PySys_Audit(ts, "os.listdir", obj) < 0 {
		return NULL
	}
	return _posix_listdir(ts, path, NULL)
}

// os__path_splitroot_ex_impl is os._path_splitroot_ex: the drive, root
// and tail of path. orochi: the wide path is the generalized UTF-8 of
// the str (see path_t), which _Py_skiproot measures in bytes.
func os__path_splitroot_ex_impl(ts *ThreadState, module Value, path *path_t) Value {
	var drvsize, rootsize int
	var drv, root, tail, result Value

	buffer := *path.wide

	drvsize, rootsize = _Py_skiproot(buffer)
	drv = PyUnicode_FromString(buffer[:drvsize])
	root = PyUnicode_FromString(buffer[drvsize : drvsize+rootsize])
	tail = PyUnicode_FromString(buffer[drvsize+rootsize:])
	if PyBytes_Check(path.object) {
		drv = PyUnicode_EncodeFSDefault(ts, drv)
		if drv.IsNULL() {
			goto exit
		}
		root = PyUnicode_EncodeFSDefault(ts, root)
		if root.IsNULL() {
			goto exit
		}
		tail = PyUnicode_EncodeFSDefault(ts, tail)
		if tail.IsNULL() {
			goto exit
		}
	}
	result = PyTuple_Pack(drv, root, tail)
exit:
	return result
}

// os__path_normpath_impl is os._path_normpath.
func os__path_normpath_impl(ts *ThreadState, module Value, path *path_t) Value {
	var result Value
	norm_path := _Py_normpath(*path.wide)
	if len(norm_path) == 0 {
		result = PyUnicode_FromOrdinal(ts, '.')
	} else {
		result = PyUnicode_FromString(norm_path)
	}
	if PyBytes_Check(path.object) {
		result = PyUnicode_EncodeFSDefault(ts, result)
	}
	return result
}

// os_mkdir_impl is os.mkdir.
func os_mkdir_impl(ts *ThreadState, module Value, path *path_t, mode int, dir_fd int) Value {
	var result int

	audit_dir_fd := dir_fd
	if dir_fd == DEFAULT_DIR_FD {
		audit_dir_fd = -1
	}
	if PySys_Audit(ts, "os.mkdir", path.object, mode, audit_dir_fd) < 0 {
		return NULL
	}
	if sandboxDeniesSetID(ts, mode&^unix.S_ISGID, path.object) { // orochi: a directory (sandbox_unix.go)
		return NULL
	}

	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: a Write entry (sandbox.go).
		result = posix_result(ts, sb.Mkdir(*path.narrow, uint32(mode)))
	} else if dir_fd != DEFAULT_DIR_FD { // HAVE_MKDIRAT
		result = posix_result(ts, unix.Mkdirat(dir_fd, *path.narrow, uint32(mode)))
	} else {
		result = posix_result(ts, unix.Mkdir(*path.narrow, uint32(mode)))
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error(ts, path)
	}
	return Py_None
}

// internal_rename is os.rename and, with is_replace, os.replace.
func internal_rename(ts *ThreadState, src *path_t, dst *path_t, src_dir_fd int, dst_dir_fd int, is_replace int) Value {
	var result int

	dir_fd_specified := (src_dir_fd != DEFAULT_DIR_FD) ||
		(dst_dir_fd != DEFAULT_DIR_FD)

	audit_src_dir_fd, audit_dst_dir_fd := src_dir_fd, dst_dir_fd
	if src_dir_fd == DEFAULT_DIR_FD {
		audit_src_dir_fd = -1
	}
	if dst_dir_fd == DEFAULT_DIR_FD {
		audit_dst_dir_fd = -1
	}
	if PySys_Audit(ts, "os.rename", src.object, dst.object,
		audit_src_dir_fd, audit_dst_dir_fd) < 0 {
		return NULL
	}

	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: Write entries for both paths (sandbox.go).
		result = posix_result(ts, sb.Rename(*src.narrow, *dst.narrow))
	} else if dir_fd_specified { // HAVE_RENAMEAT
		result = posix_result(ts, unix.Renameat(src_dir_fd, *src.narrow, dst_dir_fd, *dst.narrow))
	} else {
		result = posix_result(ts, unix.Rename(*src.narrow, *dst.narrow))
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error2(ts, src, dst)
	}
	return Py_None
}

// os_rename_impl is os.rename.
func os_rename_impl(ts *ThreadState, module Value, src *path_t, dst *path_t, src_dir_fd int,
	dst_dir_fd int) Value {
	return internal_rename(ts, src, dst, src_dir_fd, dst_dir_fd, 0)
}

// os_replace_impl is os.replace.
func os_replace_impl(ts *ThreadState, module Value, src *path_t, dst *path_t, src_dir_fd int,
	dst_dir_fd int) Value {
	return internal_rename(ts, src, dst, src_dir_fd, dst_dir_fd, 1)
}

// os_rmdir_impl is os.rmdir.
func os_rmdir_impl(ts *ThreadState, module Value, path *path_t, dir_fd int) Value {
	var result int

	audit_dir_fd := dir_fd
	if dir_fd == DEFAULT_DIR_FD {
		audit_dir_fd = -1
	}
	if PySys_Audit(ts, "os.rmdir", path.object, audit_dir_fd) < 0 {
		return NULL
	}

	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: a Write entry (sandbox.go).
		result = posix_result(ts, sb.Unlink(*path.narrow, true))
	} else if dir_fd != DEFAULT_DIR_FD { // HAVE_UNLINKAT
		result = posix_result(ts, unix.Unlinkat(dir_fd, *path.narrow, unix.AT_REMOVEDIR))
	} else {
		result = posix_result(ts, unix.Rmdir(*path.narrow))
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error(ts, path)
	}

	return Py_None
}

// os_umask_impl is os.umask.
func os_umask_impl(ts *ThreadState, module Value, mask int) Value {
	if !sandboxOwnProcess(ts) {
		// orochi: the mask is the whole process's (sandbox.go).
		return sandboxForbid(ts)
	}
	i := unix.Umask(mask)
	if i < 0 {
		// orochi: umask cannot fail, so errno is what an earlier call
		// left in ts.errno, as in C.
		return posix_error(ts)
	}
	return PyLong_FromLong(int64(i))
}

// os_unlink_impl is os.unlink.
func os_unlink_impl(ts *ThreadState, module Value, path *path_t, dir_fd int) Value {
	var result int

	audit_dir_fd := dir_fd
	if dir_fd == DEFAULT_DIR_FD {
		audit_dir_fd = -1
	}
	if PySys_Audit(ts, "os.remove", path.object, audit_dir_fd) < 0 {
		return NULL
	}

	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: a Write entry (sandbox.go).
		result = posix_result(ts, sb.Unlink(*path.narrow, false))
	} else if dir_fd != DEFAULT_DIR_FD { // HAVE_UNLINKAT
		result = posix_result(ts, unix.Unlinkat(dir_fd, *path.narrow, 0))
	} else {
		result = posix_result(ts, unix.Unlink(*path.narrow))
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error(ts, path)
	}

	return Py_None
}

// os_remove_impl is os.remove.
func os_remove_impl(ts *ThreadState, module Value, path *path_t, dir_fd int) Value {
	return os_unlink_impl(ts, module, path, dir_fd)
}

var uname_result_fields = []PyStructSequence_Field{
	{"sysname", "operating system name"},
	{"nodename", "name of machine on network (implementation-defined)"},
	{"release", "operating system release"},
	{"version", "operating system version"},
	{"machine", "hardware identifier"},
}

// uname_result_desc describes posix.uname_result.
var uname_result_desc = PyStructSequence_Desc{
	MODNAME + ".uname_result", /* name */
	uname_result__doc__,       /* doc */
	uname_result_fields,
	5,
}

// os_uname_impl is os.uname (HAVE_UNAME).
func os_uname_impl(ts *ThreadState, module Value) Value {
	var u unix.Utsname
	var res int
	var value Value

	_save := PyEval_SaveThread(ts)
	res = uname(ts, &u)
	PyEval_RestoreThread(_save)
	if res < 0 {
		return posix_error(ts)
	}

	UnameResultType := get_posix_state(ts, module).UnameResultType
	value = PyStructSequence_New(ts, asType(UnameResultType))
	if value.IsNULL() {
		return NULL
	}

	SET := func(i int, field []byte) bool {
		o := PyUnicode_DecodeFSDefault(ts, charbuf_str(field))
		if o.IsNULL() {
			return false
		}
		PyStructSequence_SET_ITEM(value, i, o)
		return true
	}

	if !SET(0, u.Sysname[:]) ||
		!SET(1, u.Nodename[:]) ||
		!SET(2, u.Release[:]) ||
		!SET(3, u.Version[:]) ||
		!SET(4, u.Machine[:]) {
		return NULL
	}

	return value
}

// charbuf_str returns the C string at the start of b: its bytes up to the
// first NUL.
func charbuf_str(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// utime_t holds the times of os.utime.
type utime_t struct {
	now      int
	atime_s  time_t
	atime_ns int64
	mtime_s  time_t
	mtime_ns int64
}

/*
 * these macros assume that "ut" is a pointer to a utime_t
 * they also intentionally leak the declaration of a pointer named "time"
 */

// UTIME_TO_TIMESPEC returns the times of ut for utimensat and futimens:
// nil for now.
func UTIME_TO_TIMESPEC(ut *utime_t) *[2]unix.Timespec {
	if ut.now != 0 {
		return nil
	}
	return &[2]unix.Timespec{
		{Sec: ut.atime_s, Nsec: ut.atime_ns},
		{Sec: ut.mtime_s, Nsec: ut.mtime_ns},
	}
}

// utime_dir_fd sets the times of path relative to dir_fd
// (HAVE_UTIMENSAT), returning 0, or -1 with ts.errno set.
func utime_dir_fd(ts *ThreadState, ut *utime_t, dir_fd int, path string, follow_symlinks int) int {
	// __APPLE__: HAVE_UTIMENSAT_RUNTIME
	flags := 0
	if follow_symlinks == 0 {
		flags = unix.AT_SYMLINK_NOFOLLOW
	}
	time := UTIME_TO_TIMESPEC(ut)
	return utimensat(ts, dir_fd, path, time, flags)
}

// FUTIMENSAT_DIR_FD_CONVERTER is dir_fd_converter (HAVE_UTIMENSAT).

// utime_fd sets the times of the file of fd (HAVE_FUTIMENS), returning 0,
// or -1 with ts.errno set.
func utime_fd(ts *ThreadState, ut *utime_t, fd int) int {
	// HAVE_FUTIMENS_RUNTIME
	time := UTIME_TO_TIMESPEC(ut)
	return futimens(ts, fd, time)
}

// PATH_UTIME_HAVE_FD is set: utime takes a file descriptor.
const PATH_UTIME_HAVE_FD = true

// utime_nofollow_symlinks sets the times of the symbolic link path
// (UTIME_HAVE_NOFOLLOW_SYMLINKS: HAVE_UTIMENSAT), returning 0, or -1 with
// ts.errno set.
func utime_nofollow_symlinks(ts *ThreadState, ut *utime_t, path string) int {
	// HAVE_UTIMENSAT_RUNTIME
	time := UTIME_TO_TIMESPEC(ut)
	return utimensat(ts, DEFAULT_DIR_FD, path, time, unix.AT_SYMLINK_NOFOLLOW)
}

// utime_default sets the times of path, following symbolic links,
// returning 0, or -1 with ts.errno set.
func utime_default(ts *ThreadState, ut *utime_t, path string) int {
	// __APPLE__: HAVE_UTIMENSAT_RUNTIME; else HAVE_UTIMENSAT
	time := UTIME_TO_TIMESPEC(ut)
	return utimensat(ts, DEFAULT_DIR_FD, path, time, 0)
}

// utimensat is the C library's utimensat (times nil is now): 0, or -1
// with ts.errno set.
func utimensat(ts *ThreadState, dir_fd int, path string, times *[2]unix.Timespec, flags int) int {
	if times == nil {
		return posix_result(ts, unix.UtimesNanoAt(dir_fd, path, nil, flags))
	}
	return posix_result(ts, unix.UtimesNanoAt(dir_fd, path, times[:], flags))
}

// split_py_long_to_s_and_ns splits the int of nanoseconds py_long into
// seconds (*s) and nanoseconds (*ns), returning 1, or 0 with an exception.
func split_py_long_to_s_and_ns(ts *ThreadState, module Value, py_long Value, s *time_t, ns *int64) int {
	result := 0
	var divmod Value
	divmod = PyNumber_Divmod(ts, py_long, get_posix_state(ts, module).billion)
	if divmod.IsNULL() {
		goto exit
	}
	if !PyTuple_Check(divmod) || PyTuple_GET_SIZE(asTuple(divmod)) != 2 {
		PyErr_Format(ts, PyExc_TypeError,
			"%.200s.__divmod__() must return a 2-tuple, not %.200s",
			_PyType_Name(Py_TYPE(py_long)), _PyType_Name(Py_TYPE(divmod)))
		goto exit
	}
	*s = _PyLong_AsTime_t(ts, PyTuple_GET_ITEM(asTuple(divmod), 0))
	if (*s == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	*ns = PyLong_AsLong(ts, PyTuple_GET_ITEM(asTuple(divmod), 1))
	if (*ns == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}

	result = 1
exit:
	return result
}

// os_utime_impl is os.utime.
func os_utime_impl(ts *ThreadState, module Value, path *path_t, times Value, ns Value,
	dir_fd int, follow_symlinks int) Value {
	var result int
	var utime utime_t

	if !Is(times, Py_None) && !ns.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError,
			"utime: you may specify either 'times'"+
				" or 'ns' but not both")
		return NULL
	}

	if !Is(times, Py_None) {
		var a_sec, m_sec time_t
		var a_nsec, m_nsec int64
		if !PyTuple_CheckExact(times) || (PyTuple_Size(ts, times) != 2) {
			PyErr_SetString(ts, PyExc_TypeError,
				"utime: 'times' must be either"+
					" a tuple of two numbers or None")
			return NULL
		}
		utime.now = 0
		if _PyTime_ObjectToTimespec(ts, PyTuple_GET_ITEM(asTuple(times), 0),
			&a_sec, &a_nsec, _PyTime_ROUND_FLOOR) == -1 ||
			_PyTime_ObjectToTimespec(ts, PyTuple_GET_ITEM(asTuple(times), 1),
				&m_sec, &m_nsec, _PyTime_ROUND_FLOOR) == -1 {
			return NULL
		}
		utime.atime_s = a_sec
		utime.atime_ns = a_nsec
		utime.mtime_s = m_sec
		utime.mtime_ns = m_nsec
	} else if !ns.IsNULL() {
		if !PyTuple_CheckExact(ns) || (PyTuple_Size(ts, ns) != 2) {
			PyErr_SetString(ts, PyExc_TypeError,
				"utime: 'ns' must be a tuple of two ints")
			return NULL
		}
		utime.now = 0
		if split_py_long_to_s_and_ns(ts, module, PyTuple_GET_ITEM(asTuple(ns), 0),
			&utime.atime_s, &utime.atime_ns) == 0 ||
			split_py_long_to_s_and_ns(ts, module, PyTuple_GET_ITEM(asTuple(ns), 1),
				&utime.mtime_s, &utime.mtime_ns) == 0 {
			return NULL
		}
	} else {
		/* times and ns are both None/unspecified. use "now". */
		utime.now = 1
	}

	if path_and_dir_fd_invalid(ts, "utime", path, dir_fd) != 0 ||
		dir_fd_and_fd_invalid(ts, "utime", dir_fd, path.fd) != 0 ||
		fd_and_follow_symlinks_invalid(ts, "utime", path.is_fd, follow_symlinks) != 0 {
		return NULL
	}

	audit_ns := ns
	if ns.IsNULL() {
		audit_ns = Py_None
	}
	audit_dir_fd := dir_fd
	if dir_fd == DEFAULT_DIR_FD {
		audit_dir_fd = -1
	}
	if PySys_Audit(ts, "os.utime", path.object, times, audit_ns,
		audit_dir_fd) < 0 {
		return NULL
	}

	// orochi: a dropped file object that writes later would change the time
	// again (dropped_files.go).
	if !path.is_fd && dir_fd == DEFAULT_DIR_FD {
		settlePath(ts, *path.narrow)
	}
	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil && path.is_fd {
		// orochi: a change through a descriptor of the code (sandbox.go,
		// sandbox_fds.go).
		if !sb.fds.use(path.fd) {
			result = posix_result(ts, errSandboxBadFd)
		} else {
			result = posix_result(ts, sb.CheckFdChange(path.fd))
			if result == 0 {
				result = utime_fd(ts, &utime, path.fd)
			}
			sb.fds.done(path.fd)
		}
	} else if sb != nil {
		// orochi: a Write entry (sandbox.go).
		result = posix_result(ts, sb.Utime(*path.narrow, UTIME_TO_TIMESPEC(&utime), follow_symlinks != 0))
	} else if (follow_symlinks == 0) && (dir_fd == DEFAULT_DIR_FD) { // UTIME_HAVE_NOFOLLOW_SYMLINKS
		result = utime_nofollow_symlinks(ts, &utime, *path.narrow)
	} else if (dir_fd != DEFAULT_DIR_FD) || (follow_symlinks == 0) { // HAVE_UTIMENSAT
		result = utime_dir_fd(ts, &utime, dir_fd, *path.narrow, follow_symlinks)
	} else if path.is_fd { // HAVE_FUTIMENS
		result = utime_fd(ts, &utime, path.fd)
	} else {
		result = utime_default(ts, &utime, *path.narrow)
	}
	PyEval_RestoreThread(_save)

	if __APPLE__ {
		/* See utime_dir_fd implementation */
		if result == -1 && ts.errno == int(unix.ENOSYS) {
			argument_unavailable_error(ts, "", "dir_fd")
			return NULL
		}
	}

	if result < 0 {
		path_error(ts, path)
		return NULL
	}

	return Py_None
}

/* Process operations */

// os__exit_impl is os._exit: the process ends with status, without
// normal exit processing.
func os__exit_impl(ts *ThreadState, module Value, status int) Value {
	if !sandboxOwnProcess(ts) {
		// orochi: the process is the host's (sandbox.go).
		return sandboxForbid(ts)
	}
	settleAllFiles(ts) // orochi: dropped_files.go
	// orochi: Go's syscall.Exit is the C library's _exit (darwin) or the
	// exit_group system call (linux, glibc's _exit).
	syscall.Exit(status)
	return NULL /* Make gcc -Wall happy */
}

// Helper function to validate arguments.
// Returns 0 on success.  non-zero on failure with a TypeError raised.
// If obj is non-NULL it must be callable.
func check_null_or_callable(ts *ThreadState, obj Value, obj_name string) int {
	if !obj.IsNULL() && !PyCallable_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "'%s' must be callable, not %s",
			obj_name, _PyType_Name(Py_TYPE(obj)))
		return -1
	}
	return 0
}

// os_register_at_fork_impl is os.register_at_fork. orochi: HAVE_FORK
// is not defined (see the header), but register_at_fork is kept, for the
// modules that call it when it exists (threading, logging and others):
// it checks and keeps the callables, which are never called.
func os_register_at_fork_impl(ts *ThreadState, module Value, before Value,
	after_in_child Value, after_in_parent Value) Value {
	if before.IsNULL() && after_in_child.IsNULL() && after_in_parent.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "At least one argument is required.")
		return NULL
	}
	if check_null_or_callable(ts, before, "before") != 0 ||
		check_null_or_callable(ts, after_in_child, "after_in_child") != 0 ||
		check_null_or_callable(ts, after_in_parent, "after_in_parent") != 0 {
		return NULL
	}
	// orochi: interp is the module state (see _posixstate).
	interp := get_posix_state(ts, module)

	if register_at_forker(ts, &interp.before_forkers, before) != 0 {
		return NULL
	}
	if register_at_forker(ts, &interp.after_forkers_child, after_in_child) != 0 {
		return NULL
	}
	if register_at_forker(ts, &interp.after_forkers_parent, after_in_parent) != 0 {
		return NULL
	}
	return Py_None
}

// os_getegid_impl is os.getegid (HAVE_GETEGID).
func os_getegid_impl(ts *ThreadState, module Value) Value {
	return _PyLong_FromGid(uint32(unix.Getegid()))
}

// os_geteuid_impl is os.geteuid (HAVE_GETEUID).
func os_geteuid_impl(ts *ThreadState, module Value) Value {
	return _PyLong_FromUid(uint32(unix.Geteuid()))
}

// os_getgid_impl is os.getgid (HAVE_GETGID).
func os_getgid_impl(ts *ThreadState, module Value) Value {
	return _PyLong_FromGid(uint32(unix.Getgid()))
}

// os_getpid_impl is os.getpid.
func os_getpid_impl(ts *ThreadState, module Value) Value {
	return PyLong_FromLong(int64(unix.Getpid())) // PyLong_FromPid
}

// os_getgroups_impl is os.getgroups (HAVE_GETGROUPS).
func os_getgroups_impl(ts *ThreadState, module Value) Value {
	// Call getgroups with length 0 to get the actual number of groups
	n := getgroups(ts, 0, nil)
	if n < 0 {
		return posix_error(ts)
	}

	if n == 0 {
		return PyList_New(0).value()
	}

	grouplist := make([]uint32, n) // PyMem_New(gid_t, n)

	n = getgroups(ts, n, grouplist)
	if n == -1 {
		posix_error(ts)
		return NULL
	}

	result := PyList_New(n)
	for i := 0; i < n; i++ {
		group := _PyLong_FromGid(grouplist[i])
		PyList_SET_ITEM(result, i, group)
	}

	return result.value()
}

// os_getppid_impl is os.getppid (HAVE_GETPPID).
func os_getppid_impl(ts *ThreadState, module Value) Value {
	return PyLong_FromLong(int64(unix.Getppid())) // PyLong_FromPid
}

// os_getlogin_impl is os.getlogin (HAVE_GETLOGIN, HAVE_GETLOGIN_R).
func os_getlogin_impl(ts *ThreadState, module Value) Value {
	result := NULL
	// HAVE_MAXLOGNAME: char name[MAXLOGNAME + 1]
	name := make([]byte, getlogin_name_size)
	err := getlogin_r(name)
	if err != 0 {
		old_errno := ts.errno
		ts.errno = err
		posix_error(ts)
		ts.errno = old_errno
	} else {
		result = PyUnicode_DecodeFSDefault(ts, charbuf_str(name))
	}
	return result
}

// os_getuid_impl is os.getuid (HAVE_GETUID).
func os_getuid_impl(ts *ThreadState, module Value) Value {
	return _PyLong_FromUid(uint32(unix.Getuid()))
}

// os_kill_impl is os.kill (HAVE_KILL).
func os_kill_impl(ts *ThreadState, module Value, pid int, signal int) Value {
	if PySys_Audit(ts, "os.kill", pid, signal) < 0 {
		return NULL
	}
	if !sandboxOwnProcess(ts) || ts.interp.sandbox != nil && pid != os.Getpid() {
		// orochi: the processes are the host's (sandbox.go). Where the process
		// is the code's, it may send itself a signal, by its number: 0 and the
		// negative ones are groups.
		return sandboxForbid(ts)
	}
	settleAllFiles(ts) // orochi: dropped_files.go
	// orochi: _PyOS_Kill waits for the hub to trip a signal the process
	// sends itself, as C's kill delivers it before returning
	// (signalmodule_unix.go).
	if posix_result(ts, _PyOS_Kill(pid, signal)) == -1 {
		return posix_error(ts)
	}

	// Check immediately if the signal was sent to the current process.
	// Don't micro-optimize pid == getpid(), since PyErr_SetString() check
	// is cheap.
	if PyErr_CheckSignals(ts) != 0 {
		return NULL
	}

	return Py_None
}

// os_waitpid_impl is os.waitpid (HAVE_WAITPID).
func os_waitpid_impl(ts *ThreadState, module Value, pid int, options int) Value {
	if sandboxDeniesExec(ts, NULL) {
		return NULL
	}
	var res int
	async_err := 0
	var status unix.WaitStatus // WAIT_TYPE
	status = 0                 // WAIT_STATUS_INT(status) = 0

	for {
		// orochi: a signal whose action has no SA_RESTART interrupts the
		// wait of the thread that handles signals, as EINTR interrupts it
		// in C (waitpid_intr).
		e := eintr_start_restartable(ts)
		_save := PyEval_SaveThread(ts)
		res = waitpid_intr(ts, e, pid, &status, options) // waitpid
		PyEval_RestoreThread(_save)
		if !(res < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}
	if res < 0 {
		if async_err == 0 {
			return posix_error(ts)
		}
		return NULL
	}

	return PyTuple_Pack(PyLong_FromLong(int64(res)), PyLong_FromLong(int64(int32(status))))
}

// waitpid_intr is waitpid for a wait that e interrupts
// (signalmodule_eintr.go). Without WNOHANG, a helper goroutine waits for a
// change of state of the children of pid with waitid and WNOWAIT, which
// reaps nothing (waitid_start), while the call waits on the helper and on
// the run's event; then waitpid takes the change at once. An interrupted
// wait fails with EINTR. Its helper waits until a child of pid changes
// state, which is harmless (WNOWAIT), and the next wait for pid waits on
// it.
func waitpid_intr(ts *ThreadState, e eintr, pid int, status *unix.WaitStatus, options int) int {
	if options&^waitpid_options != 0 {
		ts.errno = int(unix.EINVAL)
		return -1
	}
	return wait4_intr(ts, e, pid, status, options, nil)
}

// wait4_intr is wait4 for a wait that e interrupts: waitpid_intr with the
// resource usage of the child in *rusage (nil for none), for wait, wait3
// and wait4 (posixmodule_exec_unix.go).
func wait4_intr(ts *ThreadState, e eintr, pid int, status *unix.WaitStatus, options int, rusage *unix.Rusage) int {
	if options&^wait4_options != 0 {
		ts.errno = int(unix.EINVAL) // before a wait, as the kernel
		return -1
	}
	options &^= wait_thread_options
	e = e.without_end()
	for !e.none() && options&unix.WNOHANG == 0 {
		idtype, id := waitid_P_PID, pid
		switch {
		case pid == -1:
			idtype, id = waitid_P_ALL, 0
		case pid == 0:
			idtype, id = waitid_P_PGID, unix.Getpgrp()
		case pid < -1:
			idtype, id = waitid_P_PGID, -pid
		}
		wopts := unix.WEXITED | unix.WNOWAIT | options&waitid_passed_options
		if options&unix.WUNTRACED != 0 {
			wopts |= unix.WSTOPPED
		}
		if options&unix.WCONTINUED != 0 {
			wopts |= unix.WCONTINUED
		}
		done := waitid_start(ts, waitid_key{idtype, id, wopts})
		ev := e.event()
		for waiting := true; waiting; {
			if e.interrupted() {
				ts.errno = EINTR
				return -1
			}
			if e.finalize(ts) {
				continue
			}
			select {
			case <-done:
				waiting = false
			case <-ev:
				ev = e.event()
			case <-run_end_event(ts): // the thread ends when it wants the GIL
				ts.errno = EINTR
				return -1
			}
		}
		if e.cancel == nil {
			break
		}
		// Another thread may have reaped the child, and this call would
		// wait for the next one in the kernel, where the cancellation does
		// not reach it.
		if n, err := unix.Wait4(pid, status, options|unix.WNOHANG, rusage); n != 0 || err != nil {
			return posix_result_n[int](ts)(n, err)
		}
	}
	return posix_result_n[int](ts)(unix.Wait4(pid, status, options, rusage))
}

// waitid_key is what a helper of waitpid_intr waits for: the children of
// an id, and the options of waitid.
type waitid_key struct {
	idtype, id, options int
}

// waitid_helpers are the helpers of waitpid_intr that wait, by what they
// wait for.
var waitid_helpers struct {
	mu sync.Mutex
	m  map[waitid_key]chan struct{}
}

// waitid_start returns a channel that is closed when a child of key
// changes state, or waitid fails (the call that follows reports the
// error): that of the helper that waits for key already, or that of a new
// one. A mistake in a new one ends the run of ts.
func waitid_start(ts *ThreadState, key waitid_key) <-chan struct{} {
	waitid_helpers.mu.Lock()
	defer waitid_helpers.mu.Unlock()
	if done := waitid_helpers.m[key]; done != nil {
		return done
	}
	if waitid_helpers.m == nil {
		waitid_helpers.m = make(map[waitid_key]chan struct{})
	}
	done := make(chan struct{})
	waitid_helpers.m[key] = done
	wi := interpreterWeakPointer(ts.interp)
	go func() {
		defer func() {
			with_lock(&waitid_helpers.mu, func() { delete(waitid_helpers.m, key) })
			close(done)
		}()
		run_guard_of(wi, func() {
			for waitid(key.idtype, key.id, key.options) == EINTR {
			}
		})
	}()
	return done
}

// os_readlink_impl is os.readlink (HAVE_READLINK).
func os_readlink_impl(ts *ThreadState, module Value, path *path_t, dir_fd int) Value {
	buffer := make([]byte, MAXPATHLEN+1) // char buffer[MAXPATHLEN+1]
	var length int

	if ts.interp.programFiles != nil {
		// orochi: the program in the binary has no links (program_files.go).
		if err, ours := programNoLink(ts, *path.narrow); ours {
			posix_result(ts, err)
			return path_error(ts, path)
		}
	}

	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: a Read entry (sandbox.go).
		target, err := sb.Readlink(*path.narrow)
		if len(target) > MAXPATHLEN {
			target, err = "", unix.ENAMETOOLONG
		}
		length = posix_result_n[int](ts)(copy(buffer, target), err)
	} else if dir_fd != DEFAULT_DIR_FD { // HAVE_READLINKAT
		length = posix_result_n[int](ts)(unix.Readlinkat(dir_fd, *path.narrow, buffer[:MAXPATHLEN]))
	} else {
		length = posix_result_n[int](ts)(unix.Readlink(*path.narrow, buffer[:MAXPATHLEN]))
	}
	PyEval_RestoreThread(_save)

	if length < 0 {
		return path_error(ts, path)
	}

	if PyUnicode_Check(path.object) {
		return PyUnicode_DecodeFSDefaultAndSize(ts, string(buffer[:length]))
	} else {
		return PyBytes_FromStringAndSize(string(buffer[:length]))
	}
}

// os_symlink_impl is os.symlink (HAVE_SYMLINK).
func os_symlink_impl(ts *ThreadState, module Value, src *path_t, dst *path_t,
	target_is_directory int, dir_fd int) Value {
	var result int

	audit_dir_fd := dir_fd
	if dir_fd == DEFAULT_DIR_FD {
		audit_dir_fd = -1
	}
	if PySys_Audit(ts, "os.symlink", src.object, dst.object,
		audit_dir_fd) < 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: never allowed: the host may follow a link that the code
		// made in a shared directory (sandbox.go).
		ts.errno = int(unix.EPERM) | sandboxErrnoFlag
		return path_error2(ts, src, dst)
	}

	_save := PyEval_SaveThread(ts)
	if dir_fd != DEFAULT_DIR_FD { // HAVE_SYMLINKAT
		result = posix_result(ts, unix.Symlinkat(*src.narrow, dir_fd, *dst.narrow))
	} else {
		result = posix_result(ts, unix.Symlink(*src.narrow, *dst.narrow))
	}
	PyEval_RestoreThread(_save)

	if result != 0 {
		return path_error2(ts, src, dst)
	}

	return Py_None
}

var times_result_fields = []PyStructSequence_Field{
	{"user", "user time"},
	{"system", "system time"},
	{"children_user", "user time of children"},
	{"children_system", "system time of children"},
	{"elapsed", "elapsed time since an arbitrary point in the past"},
}

// times_result_desc describes posix.times_result. orochi: C names it
// "times_result" here and MODNAME ".times_result" in posixmodule_exec;
// see stat_result_fields.
var times_result_desc = PyStructSequence_Desc{
	MODNAME + ".times_result", /* name */
	times_result__doc__,       /* doc */
	times_result_fields,
	5,
}

// build_times_result returns the times_result of the times given.
func build_times_result(ts *ThreadState, module Value, user float64, system float64,
	children_user float64, children_system float64,
	elapsed float64) Value {
	TimesResultType := get_posix_state(ts, module).TimesResultType
	value := PyStructSequence_New(ts, asType(TimesResultType))
	if value.IsNULL() {
		return NULL
	}

	SET := func(i int, field float64) {
		o := PyFloat_FromDouble(field)
		PyStructSequence_SET_ITEM(value, i, o)
	}

	SET(0, user)
	SET(1, system)
	SET(2, children_user)
	SET(3, children_system)
	SET(4, elapsed)

	return value
}

// os_times_impl is os.times.
func os_times_impl(ts *ThreadState, module Value) Value {
	state := get_posix_state(ts, module)
	ticks_per_second := state.ticks_per_second
	var process tms
	// orochi: clock_t c is the int64 of the C library's times, which the
	// time module has (timemodule_unix.go and the platforms' files).
	var c int64

	ts.errno = 0
	c = times(&process)
	if c == -1 { // (clock_t) -1
		// orochi: times does not set ts.errno: it does not fail on darwin
		// and linux.
		return posix_error(ts)
	}

	return build_times_result(ts, module,
		float64(process.tms_utime)/float64(ticks_per_second),
		float64(process.tms_stime)/float64(ticks_per_second),
		float64(process.tms_cutime)/float64(ticks_per_second),
		float64(process.tms_cstime)/float64(ticks_per_second),
		float64(c)/float64(ticks_per_second))
}

// os_open_impl is os.open.
func os_open_impl(ts *ThreadState, module Value, path *path_t, flags int, mode int, dir_fd int) int {
	var fd int
	async_err := 0

	atomic_flag_works := &_Py_open_cloexec_works // O_CLOEXEC

	flags |= unix.O_CLOEXEC // O_CLOEXEC

	if PySys_Audit(ts, "open", path.object, Py_None, flags) < 0 {
		return -1
	}

	// orochi: what the program dropped is written before the file is
	// truncated, and before it is read (dropped.go).
	settleDatabases(ts)
	if flags&unix.O_TRUNC != 0 && dir_fd == DEFAULT_DIR_FD && path.narrow != nil {
		settlePath(ts, *path.narrow)
	}

	sb := ts.interp.sandbox
	if sandboxDeniesFlags(ts, flags, sandbox_open_flags) { // orochi: sandbox.go
		return -1
	}
	if sandboxDeniesSetID(ts, mode, path.object) { // orochi: sandbox_unix.go
		return -1
	}
	collected := false
	for {
		// orochi: a signal interrupts the open of a FIFO (intr_call), as
		// EINTR does in C.
		e := eintr_start_open(ts)
		_save := PyEval_SaveThread(ts)
		if pfd, err, ours := programOpen(ts, *path.narrow, flags); ours {
			fd = posix_result_n[int](ts)(pfd, err) // orochi: program_files.go
		} else if sb != nil {
			// orochi: a Read entry, or a Write entry for the flags that
			// write or create (sandbox.go).
			fd = posix_result_n[int](ts)(sandbox_open_intr(ts, e, sb, *path.narrow, flags, uint32(mode)))
		} else if dir_fd != DEFAULT_DIR_FD { // HAVE_OPENAT
			fd = intr_call(ts, e, intr_again, func() int {
				return posix_result_n[int](ts)(unix.Openat(dir_fd, *path.narrow, flags, uint32(mode)))
			})
		} else {
			fd = intr_call(ts, e, intr_again, func() int {
				return posix_result_n[int](ts)(unix.Open(*path.narrow, flags, uint32(mode)))
			})
		}
		restore_or_close(_save, fd)
		if fd < 0 && !collected && collectDescriptors(ts) { // orochi: dropped_files.go
			collected = true
			continue
		}
		if !(fd < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}

	if fd < 0 {
		if async_err == 0 {
			PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, ts.errno, path.object)
		}
		return -1
	}

	if _Py_set_inheritable(ts, fd, 0, atomic_flag_works) < 0 {
		unix.Close(fd)
		return -1
	}
	// orochi: the code's descriptor (sandbox_fds.go).
	sandboxFdAdd(ts, fd)
	settleFd(ts, fd) // orochi: dropped_files.go

	return fd
}

// os_close_impl is os.close.
func os_close_impl(ts *ThreadState, module Value, fd int) Value {
	var res int
	/* We do not want to retry upon EINTR: see http://lwn.net/Articles/576478/
	 * and http://linux.derkeiler.com/Mailing-Lists/Kernel/2005-09/3000.html
	 * for more details.
	 */
	_save := PyEval_SaveThread(ts)
	if ts.interp.sandbox != nil {
		// orochi: through the table of descriptors, which the number
		// leaves first (sandbox_fds.go).
		res = sandboxFdClose(ts, fd)
	} else if hidden_fd(fd) {
		sandboxSetBadFd(ts) // orochi: not open (runtime_fds.go)
		res = -1
	} else {
		res = posix_result(ts, cancel_close(ts, fd))
	}
	PyEval_RestoreThread(_save)
	if res < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_closerange_impl is os.closerange: it closes the descriptors from
// fd_low to fd_high - 1, ignoring errors.
func os_closerange_impl(ts *ThreadState, module Value, fd_low int, fd_high int) Value {
	_save := PyEval_SaveThread(ts)
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: only the descriptors of the code (sandbox_fds.go).
		for _, fd := range sb.fds.inRange(fd_low, fd_high-1) {
			sb.fds.closeWaiting(ts, fd)
		}
	} else {
		if ts.cancel != nil {
			// orochi: one of them may be a socket whose close waits.
			cancel_close_lingering(ts, fd_low, fd_high-1)
		}
		// orochi: but for the Go runtime's and orochi's own (runtime_fds.go).
		runtime_closerange(fd_low, fd_high-1, _Py_closerange)
	}
	PyEval_RestoreThread(_save)
	return Py_None
}

// os_dup_impl is os.dup.
func os_dup_impl(ts *ThreadState, module Value, fd int) int {
	// orochi: a descriptor of the code, and a new one (sandbox_fds.go).
	if !sandboxFdUse(ts, fd) {
		return -1
	}
	defer sandboxFdDone(ts, fd)
	newfd := _Py_dup(ts, fd)
	sandboxFdAdd(ts, newfd)
	return newfd
}

// dup3_works is os.dup2's static dup3_works (HAVE_DUP3): -1 before the
// first dup3, then whether dup3 works. orochi: atomic, since the
// interpreters of a process share it and may run at the same time.
var dup3_works atomic.Int32

func init() { dup3_works.Store(-1) }

// os_dup2_impl is os.dup2 (dup2() is provided by the C library).
func os_dup2_impl(ts *ThreadState, module Value, fd int, fd2 int, inheritable int) int {
	res := 0

	if sb := ts.interp.sandbox; sb != nil {
		// orochi: both are descriptors of the code, and fd2, which dup2
		// replaces, is not the host's (sandbox_fds.go).
		if !sandboxFdUse(ts, fd) {
			return -1
		}
		defer sandboxFdDone(ts, fd)
		if err := sb.fds.useTarget(fd2); err != nil {
			sandboxRaise(ts, err, NULL)
			return -1
		}
		defer sb.fds.done(fd2)
	} else if hidden_fd(fd) || runtime_owns_fd(fd2) ||
		own_fd(fd2) && !(_Py_IsValidFD(ts, fd) != 0 && intr_fd_yield(fd2)) {
		// orochi: not open for the code, or not to be replaced
		// (runtime_fds.go), but an interrupt fd makes way.
		sandboxSetBadFd(ts)
		posix_error(ts)
		return -1
	}

	if ts.cancel != nil && fd != fd2 && close_lingers(fd2) {
		// orochi: dup2 closes fd2, and nothing interrupts the wait of the
		// close (cancel_close).
		close_linger_off(fd2)
	}

	/* dup2() can fail with EINTR if the target FD is already open, because it
	 * then has to be closed. See os_close_impl() for why we don't handle EINTR
	 * upon close(), and therefore below.
	 */
	// orochi: darwin lacks F_DUP2FD_CLOEXEC and dup3, so it takes the
	// dup2 branch below; linux has dup3 (HAVE_DUP3).
	if HAVE_DUP3 && inheritable == 0 && dup3_works.Load() != 0 {
		_save := PyEval_SaveThread(ts)
		res = dup3(ts, fd, fd2, unix.O_CLOEXEC)
		PyEval_RestoreThread(_save)
		if res < 0 {
			if dup3_works.Load() == -1 {
				if ts.errno != int(unix.ENOSYS) {
					dup3_works.Store(1)
				} else {
					dup3_works.Store(0)
				}
			}
			if dup3_works.Load() != 0 {
				posix_error(ts)
				return -1
			}
		}
	}

	if !HAVE_DUP3 || inheritable != 0 || dup3_works.Load() == 0 {
		_save := PyEval_SaveThread(ts)
		res = dup2(ts, fd, fd2)
		PyEval_RestoreThread(_save)
		if res < 0 {
			posix_error(ts)
			return -1
		}

		if inheritable == 0 && _Py_set_inheritable(ts, fd2, 0, nil) < 0 {
			if sb := ts.interp.sandbox; sb != nil {
				sb.fds.close(fd2) // orochi: sandbox_fds.go
			} else {
				unix.Close(fd2)
			}
			return -1
		}
	}

	return res
}

// Py_off_t_converter converts arg, an int, to the Py_off_t *addr (off_t:
// int64 on darwin and linux, HAVE_LARGEFILE_SUPPORT being undefined, as
// long is 64 bits), returning 1, or 0 with an exception. orochi: the
// type Py_off_t is _io's (iomodule.go); posixmodule.c's own typedef is
// written int64 here.
func Py_off_t_converter(ts *ThreadState, arg Value, addr *int64) int {
	*addr = PyLong_AsLong(ts, arg)
	if PyErr_Occurred(ts) != nil {
		return 0
	}
	return 1
}

// PyLong_FromPy_off_t returns the int of the Py_off_t offset.
func PyLong_FromPy_off_t(offset int64) Value {
	return PyLong_FromLong(offset)
}

// os_lseek_impl is os.lseek: the new position of fd, or -1 with an
// exception.
func os_lseek_impl(ts *ThreadState, module Value, fd int, position int64, how int) int64 {
	var result int64

	/* Turn 0, 1, 2 into SEEK_{SET,CUR,END} */
	switch how {
	case 0:
		how = unix.SEEK_SET
	case 1:
		how = unix.SEEK_CUR
	case 2:
		how = unix.SEEK_END
	}

	if sandboxDeniesWhence(ts, how) { // orochi: sandbox_unix.go
		return -1
	}
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	settleSharedFd(ts, fd) // orochi: dropped_files.go
	_save := PyEval_SaveThread(ts)
	result = posix_result_n[int64](ts)(unix.Seek(fd, position, how))
	PyEval_RestoreThread(_save)

	if result < 0 {
		posix_error(ts)
	}

	return result
}

// os_read_impl is os.read.
func os_read_impl(ts *ThreadState, module Value, fd int, length int) Value {
	var n int

	if length < 0 {
		ts.errno = int(unix.EINVAL)
		return posix_error(ts)
	}

	length = min(length, _PY_READ_MAX)

	// orochi: C reads into the memory of a new bytes object of length
	// bytes and shrinks it (_PyBytes_Resize).
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	settleReadFd(ts, fd) // orochi: dropped_files.go
	buffer := bufferedNewBytes(ts, read_size(fd, length))
	if buffer == nil {
		return NULL
	}
	n = _Py_read(ts, fd, buffer)
	if n == -1 {
		return NULL
	}

	return bytesFromPart(buffer, n)
}

// os_pread_impl is os.pread.
func os_pread_impl(ts *ThreadState, module Value, fd int, length int, offset int64) Value {
	var n int
	async_err := 0

	if length < 0 {
		ts.errno = int(unix.EINVAL)
		return posix_error(ts)
	}
	buffer := PyBytes_FromStringAndSizeNULL(ts, length)
	if buffer.IsNULL() {
		return NULL
	}

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	settleFd(ts, fd) // orochi: dropped_files.go
	for {
		_save := PyEval_SaveThread(ts)
		var err error
		n, err = unix.Pread(fd, bytesData(buffer), offset)
		if err != nil {
			n = -1
			ts.errno = posix_errno(err)
		}
		PyEval_RestoreThread(_save)
		if !(n < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}

	if n < 0 {
		if async_err == 0 {
			posix_error(ts)
		}
		return NULL
	}
	if n != length {
		_PyBytes_Resize(ts, &buffer, n)
	}
	return buffer
}

// os_readinto_impl is os.readinto: the number of bytes read into buffer,
// or -1 with an exception.
func os_readinto_impl(ts *ThreadState, module Value, fd int, buffer *Py_buffer) int {
	// assert(buffer->len >= 0)
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	result := _Py_read(ts, fd, buffer.Buf[:buffer.Len])
	/* Ensure negative is never returned without an error. Simplifies calling
	   code. _Py_read should succeed, possibly reading 0 bytes, _or_ set an
	   error. */
	// assert(result >= 0 || (result == -1 && PyErr_Occurred()))
	return result
}

// os_write_impl is os.write: the number of bytes written, or -1 with an
// exception.
func os_write_impl(ts *ThreadState, module Value, fd int, data *Py_buffer) int {
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	settleSharedFd(ts, fd) // orochi: dropped_files.go
	return _Py_write(ts, fd, data.Buf[:data.Len])
}

// os_fstat_impl is os.fstat.
func os_fstat_impl(ts *ThreadState, module Value, fd int) Value {
	var st STRUCT_STAT
	var res int
	async_err := 0

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)

	written := ts.interp.fin.written // orochi: dropped_files.go
	for {
		_save := PyEval_SaveThread(ts)
		res = posix_result(ts, unix.Fstat(fd, &st)) // FSTAT
		PyEval_RestoreThread(_save)
		if !(res != 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}
	if res != 0 {
		if async_err == 0 {
			return posix_error(ts)
		}
		return NULL
	}

	if settleFile(ts, &st, nil) || written != ts.interp.fin.written { // orochi: dropped_files.go
		if err := unix.Fstat(fd, &st); err != nil {
			ts.errno = posix_errno(err)
			return posix_error(ts)
		}
	}
	programFstat(ts, fd, &st) // orochi: program_files.go
	return _pystat_fromstructstat(ts, module, &st)
}

// os_isatty_impl is os.isatty.
func os_isatty_impl(ts *ThreadState, module Value, fd int) int {
	var return_value int
	// orochi: a number that is not the code's is not open, so not a
	// terminal (sandbox_fds.go).
	if !sandboxFdHold(ts, fd) {
		return 0
	}
	defer sandboxFdDone(ts, fd)
	_save := PyEval_SaveThread(ts)
	return_value = isatty(ts, fd)
	PyEval_RestoreThread(_save)
	return return_value
}

// os_pipe_impl is os.pipe (HAVE_PIPE).
func os_pipe_impl(ts *ThreadState, module Value) Value {
	var fds [2]int
	var res int
	collected := false
	restore := func(_save *ThreadState) {
		if res == 0 {
			restore_or_close(_save, fds[0], fds[1])
		} else {
			PyEval_RestoreThread(_save)
		}
	}

	pipe := func() {
		_save := PyEval_SaveThread(ts)
		res = posix_result(ts, unix.Pipe(fds[:]))
		restore(_save)

		if res == 0 {
			if _Py_set_inheritable(ts, fds[0], 0, nil) < 0 {
				unix.Close(fds[0])
				unix.Close(fds[1])
				res = -2
				return
			}
			if _Py_set_inheritable(ts, fds[1], 0, nil) < 0 {
				unix.Close(fds[0])
				unix.Close(fds[1])
				res = -2
				return
			}
		}
	}

again:
	if HAVE_PIPE2 {
		_save := PyEval_SaveThread(ts)
		res = pipe2(ts, fds[:], unix.O_CLOEXEC)
		restore(_save)

		if res != 0 && ts.errno == int(unix.ENOSYS) {
			pipe()
		}
	} else {
		pipe()
	}
	if res == -1 && !collected && collectDescriptors(ts) { // orochi: dropped_files.go
		collected = true
		goto again
	}
	// orochi: -2 stands for the return NULL of C's failed
	// _Py_set_inheritable, which happens inside the conditional code.
	if res == -2 {
		return NULL
	}
	if res != 0 {
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	// orochi: the code's descriptors (sandbox_fds.go).
	sandboxFdAdd(ts, fds[0])
	sandboxFdAdd(ts, fds[1])

	return PyTuple_Pack(PyLong_FromLong(int64(fds[0])), PyLong_FromLong(int64(fds[1])))
}

// os_pipe2_impl is os.pipe2 (HAVE_PIPE2: linux).
func os_pipe2_impl(ts *ThreadState, module Value, flags int) Value {
	var fds [2]int
	var res int

	if sandboxDeniesFlags(ts, flags, sandbox_pipe_flags) { // orochi: sandbox.go
		return NULL
	}
	res = pipe2(ts, fds[:], flags)
	if res != 0 {
		return posix_error(ts)
	}
	// orochi: the code's descriptors (sandbox_fds.go).
	sandboxFdAdd(ts, fds[0])
	sandboxFdAdd(ts, fds[1])

	return PyTuple_Pack(PyLong_FromLong(int64(fds[0])), PyLong_FromLong(int64(fds[1])))
}

// os_ftruncate_impl is os.ftruncate (HAVE_FTRUNCATE).
func os_ftruncate_impl(ts *ThreadState, module Value, fd int, length int64) Value {
	var result int
	async_err := 0

	if PySys_Audit(ts, "os.truncate", fd, length) < 0 {
		return NULL
	}
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: a change through a descriptor (sandbox.go).
		_save := PyEval_SaveThread(ts)
		result = posix_result(ts, sb.CheckFdChange(fd))
		PyEval_RestoreThread(_save)
		if result != 0 {
			return posix_error(ts)
		}
	}

	settleFd(ts, fd) // orochi: dropped_files.go
	for {
		_save := PyEval_SaveThread(ts)
		result = posix_result(ts, unix.Ftruncate(fd, length))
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

// os_truncate_impl is os.truncate (HAVE_TRUNCATE).
func os_truncate_impl(ts *ThreadState, module Value, path *path_t, length int64) Value {
	var result int

	if path.is_fd {
		return os_ftruncate_impl(ts, module, path.fd, length)
	}

	if PySys_Audit(ts, "os.truncate", path.object, length) < 0 {
		return NULL
	}

	settlePath(ts, *path.narrow) // orochi: dropped_files.go
	sb := ts.interp.sandbox
	_save := PyEval_SaveThread(ts)
	if sb != nil {
		// orochi: a Write entry (sandbox.go).
		result = posix_result(ts, sb.Truncate(*path.narrow, length))
	} else {
		result = posix_result(ts, unix.Truncate(*path.narrow, length))
	}
	PyEval_RestoreThread(_save)
	if result < 0 {
		return posix_path_error(ts, path)
	}

	return Py_None
}

// os_putenv_impl is os.putenv.
func os_putenv_impl(ts *ThreadState, module Value, name Value, value Value) Value {
	name_string := PyBytes_AS_STRING(name)
	value_string := PyBytes_AS_STRING(value)

	if strings.IndexByte(name_string, '=') >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "illegal environment variable name")
		return NULL
	}

	if PySys_Audit(ts, "os.putenv", name, value) < 0 {
		return NULL
	}

	if posix_setenv(ts, name_string, value_string) != 0 {
		return posix_error(ts)
	}

	return Py_None
}

// os_unsetenv_impl is os.unsetenv.
func os_unsetenv_impl(ts *ThreadState, module Value, name Value) Value {
	if PySys_Audit(ts, "os.unsetenv", name) < 0 {
		return NULL
	}
	err := posix_unsetenv(ts, PyBytes_AS_STRING(name))
	if err != 0 {
		return posix_error(ts)
	}

	return Py_None
}

// os__clearenv_impl is os._clearenv (HAVE_CLEARENV).
func os__clearenv_impl(ts *ThreadState, module Value) Value {
	if PySys_Audit(ts, "os._clearenv") < 0 {
		return NULL
	}
	if posix_clearenv(ts) != 0 {
		return posix_error(ts)
	}
	return Py_None
}

const os__clearenv__doc__ = "_clearenv($module, /)\n--\n\n"

func os__clearenv(ts *ThreadState, module Value) Value {
	return os__clearenv_impl(ts, module)
}

var OS__CLEARENV_METHODDEF = PyMethodDef{MlName: "_clearenv", MlMeth: methNoargs(os__clearenv), MlFlags: METH_NOARGS, MlDoc: os__clearenv__doc__}

// os_strerror_impl is os.strerror.
func os_strerror_impl(ts *ThreadState, module Value, code int) Value {
	// orochi: strerror (strerror_unix.go) never fails, as the C
	// libraries' strerror never returns NULL.
	message := strerror(code)
	return PyUnicode_DecodeLocale(ts, message, cstr("surrogateescape"))
}

// os_WCOREDUMP_impl is os.WCOREDUMP (HAVE_SYS_WAIT_H).
func os_WCOREDUMP_impl(ts *ThreadState, module Value, status int) int {
	wait_status := status // WAIT_STATUS_INT(wait_status) = status
	return WCOREDUMP(wait_status)
}

// os_WIFCONTINUED_impl is os.WIFCONTINUED.
func os_WIFCONTINUED_impl(ts *ThreadState, module Value, status int) int {
	wait_status := status
	return WIFCONTINUED(wait_status)
}

// os_WIFSTOPPED_impl is os.WIFSTOPPED.
func os_WIFSTOPPED_impl(ts *ThreadState, module Value, status int) int {
	wait_status := status
	return WIFSTOPPED(wait_status)
}

// os_WIFSIGNALED_impl is os.WIFSIGNALED.
func os_WIFSIGNALED_impl(ts *ThreadState, module Value, status int) int {
	wait_status := status
	return WIFSIGNALED(wait_status)
}

// os_WIFEXITED_impl is os.WIFEXITED.
func os_WIFEXITED_impl(ts *ThreadState, module Value, status int) int {
	wait_status := status
	return WIFEXITED(wait_status)
}

// os_WEXITSTATUS_impl is os.WEXITSTATUS.
func os_WEXITSTATUS_impl(ts *ThreadState, module Value, status int) int {
	wait_status := status
	return WEXITSTATUS(wait_status)
}

// os_WTERMSIG_impl is os.WTERMSIG.
func os_WTERMSIG_impl(ts *ThreadState, module Value, status int) int {
	wait_status := status
	return WTERMSIG(wait_status)
}

// os_WSTOPSIG_impl is os.WSTOPSIG.
func os_WSTOPSIG_impl(ts *ThreadState, module Value, status int) int {
	wait_status := status
	return WSTOPSIG(wait_status)
}

// os_getloadavg_impl is os.getloadavg (HAVE_GETLOADAVG).
func os_getloadavg_impl(ts *ThreadState, module Value) Value {
	var loadavg [3]float64
	if getloadavg(loadavg[:], 3) != 3 {
		PyErr_SetString(ts, PyExc_OSError, "Load averages are unobtainable")
		return NULL
	} else {
		return PyTuple_Pack(PyFloat_FromDouble(loadavg[0]), PyFloat_FromDouble(loadavg[1]), PyFloat_FromDouble(loadavg[2]))
	}
}

// os_device_encoding_impl is os.device_encoding.
func os_device_encoding_impl(ts *ThreadState, module Value, fd int) Value {
	// orochi: a number that is not the code's is not open, so not a
	// terminal (sandbox_fds.go).
	if !sandboxFdHold(ts, fd) {
		return Py_None
	}
	defer sandboxFdDone(ts, fd)
	return _Py_device_encoding(ts, fd)
}

// os_urandom_impl is os.urandom.
func os_urandom_impl(ts *ThreadState, module Value, size int) Value {
	var bytes Value
	var result int

	if size < 0 {
		return PyErr_Format(ts, PyExc_ValueError,
			"negative argument not allowed")
	}
	bytes = PyBytes_FromStringAndSizeNULL(ts, size)
	if bytes.IsNULL() {
		return NULL
	}

	result = _PyOS_URandom(ts, bytesData(bytes))
	if result == -1 {
		return NULL
	}
	return bytes
}

/* Terminal size querying */

const TerminalSize_docstring = "A tuple of (columns, lines) for holding terminal window size"

var TerminalSize_fields = []PyStructSequence_Field{
	{Name: "columns", Doc: "width of the terminal window in characters"},
	{Name: "lines", Doc: "height of the terminal window in characters"},
}

var TerminalSize_desc = PyStructSequence_Desc{
	Name:        "os.terminal_size",
	Doc:         TerminalSize_docstring,
	Fields:      TerminalSize_fields,
	NInSequence: 2,
}

// os_get_terminal_size_impl is os.get_terminal_size (TERMSIZE_USE_IOCTL).
func os_get_terminal_size_impl(ts *ThreadState, module Value, fd int) Value {
	var columns, lines int
	var termsize Value

	/* Under some conditions stdout may not be connected and
	 * fileno(stdout) may point to an invalid file descriptor. For example
	 * GUI apps don't have valid standard streams by default.
	 *
	 * If this happens, and the optional fd argument is not present,
	 * the ioctl below will fail returning EBADF. This is what we want.
	 */

	// TERMSIZE_USE_IOCTL
	{
		if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
			return NULL
		}
		/* The ioctl of some devices that are no terminals fails with
		 * another error or succeeds. */
		if isatty(ts, fd) == 0 {
			sandboxFdDone(ts, fd)
			return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		w, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
		sandboxFdDone(ts, fd)
		if posix_result(ts, err) != 0 {
			return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		columns = int(w.Col)
		lines = int(w.Row)
	}

	TerminalSizeType := get_posix_state(ts, module).TerminalSizeType
	termsize = PyStructSequence_New(ts, asType(TerminalSizeType))
	if termsize.IsNULL() {
		return NULL
	}

	pos := 0

	SET_TERMSIZE := func(item Value) bool {
		if item.IsNULL() {
			return false
		}
		PyStructSequence_SET_ITEM(termsize, pos, item)
		pos++
		return true
	}

	if !SET_TERMSIZE(PyLong_FromLong(int64(columns))) ||
		!SET_TERMSIZE(PyLong_FromLong(int64(lines))) {
		return NULL
	}

	return termsize
}

// os_cpu_count_impl is os.cpu_count.
func os_cpu_count_impl(ts *ThreadState, module Value) Value {
	config := &ts.interp.config // _Py_GetConfig()
	if config.CpuCount > 0 {
		return PyLong_FromLong(int64(config.CpuCount))
	}

	ncpu := 0
	// HAVE_SYSCONF && _SC_NPROCESSORS_ONLN
	ncpu = sysconf_SC_NPROCESSORS_ONLN()

	if ncpu < 1 {
		return Py_None
	}
	return PyLong_FromLong(int64(ncpu))
}

// os_get_inheritable_impl is os.get_inheritable.
func os_get_inheritable_impl(ts *ThreadState, module Value, fd int) int {
	var return_value int
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	return_value = _Py_get_inheritable(ts, fd)
	return return_value
}

// os_set_inheritable_impl is os.set_inheritable.
func os_set_inheritable_impl(ts *ThreadState, module Value, fd int, inheritable int) Value {
	var result int
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)

	result = _Py_set_inheritable(ts, fd, inheritable, nil)
	if result < 0 {
		return NULL
	}
	return Py_None
}

// os_get_blocking_impl is os.get_blocking.
func os_get_blocking_impl(ts *ThreadState, module Value, fd int) int {
	var blocking int
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)

	blocking = _Py_get_blocking(ts, fd)
	return blocking
}

// os_set_blocking_impl is os.set_blocking.
func os_set_blocking_impl(ts *ThreadState, module Value, fd int, blocking int) Value {
	var result int
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)

	result = _Py_set_blocking(ts, fd, blocking)
	if result < 0 {
		return NULL
	}
	return Py_None
}

// DirEntry is os.DirEntry (HAVE_DIRENT_D_TYPE: darwin and linux).
type DirEntry struct {
	Object
	name   Value
	path   Value
	stat   Value
	lstat  Value
	d_type uint8 // HAVE_DIRENT_D_TYPE
	d_ino  uint64
	dir_fd int
}

// DirEntry_CAST is C's DirEntry_CAST.
func DirEntry_CAST(op Value) *DirEntry { return cast[DirEntry](op.O) }

// DirEntry_Type is os.DirEntry (C's DirEntryType_spec). orochi: a static
// type (see the header).
var DirEntry_Type TypeObject

// os_DirEntry_is_symlink_impl is DirEntry.is_symlink.
func os_DirEntry_is_symlink_impl(ts *ThreadState, self *DirEntry, defining_class *TypeObject) int {
	// HAVE_DIRENT_D_TYPE
	/* POSIX */
	if self.d_type != unix.DT_UNKNOWN {
		return b2i(self.d_type == unix.DT_LNK)
	} else {
		return DirEntry_test_mode(ts, defining_class, self, 0, unix.S_IFLNK)
	}
}

// os_DirEntry_is_junction_impl is DirEntry.is_junction.
func os_DirEntry_is_junction_impl(ts *ThreadState, self *DirEntry) int {
	return 0
}

// DirEntry_fetch_stat returns the stat_result of the entry, following
// symbolic links if follow_symlinks is set.
func DirEntry_fetch_stat(ts *ThreadState, module Value, self *DirEntry, follow_symlinks int) Value {
	var result int
	var st STRUCT_STAT
	var ub Value

	/* POSIX */
	if PyUnicode_FSConverter(ts, self.path, &ub) == 0 {
		return NULL
	}
	path := PyBytes_AS_STRING(ub)
	if self.dir_fd == DEFAULT_DIR_FD {
		// orochi: a file of the program in the binary (program_files.go).
		if err, ours := programStat(ts, path, &st); ours {
			if posix_result(ts, err) != 0 {
				path_object_error(ts, self.path)
				return NULL
			}
			return _pystat_fromstructstat(ts, module, &st)
		}
	}
	settled, written := false, ts.interp.fin.written // orochi: dropped_files.go
again:
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: a Read entry (sandbox.go). An entry of scandir(fd) is
		// in the directory that the descriptor names now, which the code
		// may have replaced with dup2 since the listing.
		_save := PyEval_SaveThread(ts)
		if self.dir_fd != DEFAULT_DIR_FD {
			// orochi: a descriptor of the code (sandbox_fds.go).
			result = posix_result(ts, sb.WithFd(self.dir_fd, func() error {
				if dir, ok := sbFdPath(self.dir_fd); ok {
					return sb.Stat(dir+"/"+path, follow_symlinks != 0, &st)
				}
				return errSandboxDenied
			}))
		} else {
			result = posix_result(ts, sb.Stat(path, follow_symlinks != 0, &st))
		}
		PyEval_RestoreThread(_save)
	} else if self.dir_fd != DEFAULT_DIR_FD {
		// HAVE_FSTATAT, HAVE_FSTATAT_RUNTIME
		flags := 0
		if follow_symlinks == 0 {
			flags = unix.AT_SYMLINK_NOFOLLOW
		}
		_save := PyEval_SaveThread(ts)
		result = posix_result(ts, unix.Fstatat(self.dir_fd, path, &st, flags))
		PyEval_RestoreThread(_save)
	} else {
		_save := PyEval_SaveThread(ts)
		if follow_symlinks != 0 {
			result = posix_result(ts, unix.Stat(path, &st))
		} else {
			result = posix_result(ts, unix.Lstat(path, &st))
		}
		PyEval_RestoreThread(_save)
	}

	saved_errno := ts.errno

	if result != 0 {
		ts.errno = saved_errno
		path_object_error(ts, self.path)
		return NULL
	}

	if !settled && (settleFile(ts, &st, nil) || written != ts.interp.fin.written) {
		// orochi: the program dropped a file object with data for the file.
		settled = true
		goto again
	}
	return _pystat_fromstructstat(ts, module, &st)
}

// DirEntry_get_lstat returns the entry's lstat_result, fetching it once.
func DirEntry_get_lstat(ts *ThreadState, defining_class *TypeObject, self *DirEntry) Value {
	if self.lstat.IsNULL() {
		// orochi: PyType_GetModule(defining_class); the module only
		// leads to the state, which get_posix_state finds from ts.
		module := NULL
		/* POSIX */
		self.lstat = DirEntry_fetch_stat(ts, module, self, 0)
	}
	return self.lstat
}

// os_DirEntry_stat_impl is DirEntry.stat.
func os_DirEntry_stat_impl(ts *ThreadState, self *DirEntry, defining_class *TypeObject, follow_symlinks int) Value {
	if follow_symlinks == 0 {
		return DirEntry_get_lstat(ts, defining_class, self)
	}

	if self.stat.IsNULL() {
		result := os_DirEntry_is_symlink_impl(ts, self, defining_class)
		if result == -1 {
			return NULL
		}
		if result != 0 {
			module := NULL // PyType_GetModule(defining_class): see DirEntry_get_lstat
			self.stat = DirEntry_fetch_stat(ts, module, self, 1)
		} else {
			self.stat = DirEntry_get_lstat(ts, defining_class, self)
		}
	}

	return self.stat
}

// DirEntry_test_mode reports whether the entry's file type is mode_bits:
// 1 or 0, or -1 with an exception.
// Set exception and return -1 on error, 0 for False, 1 for True
func DirEntry_test_mode(ts *ThreadState, defining_class *TypeObject, self *DirEntry, follow_symlinks int, mode_bits uint32) int {
	var stat Value
	var st_mode Value
	var mode int64
	var result int
	var is_symlink bool // MS_WINDOWS || HAVE_DIRENT_D_TYPE
	var need_stat bool
	var state *_posixstate

	// HAVE_DIRENT_D_TYPE
	is_symlink = self.d_type == unix.DT_LNK
	need_stat = self.d_type == unix.DT_UNKNOWN || (follow_symlinks != 0 && is_symlink)

	if need_stat {
		stat = os_DirEntry_stat_impl(ts, self, defining_class, follow_symlinks)
		if stat.IsNULL() {
			if PyErr_ExceptionMatches(ts, PyExc_FileNotFoundError) {
				/* If file doesn't exist (anymore), then return False
				   (i.e., say it's not a file/directory) */
				PyErr_Clear(ts)
				return 0
			}
			goto error
		}
		state = get_posix_state(ts, NULL) // get_posix_state(PyType_GetModule(defining_class))
		st_mode = PyObject_GetAttr(ts, stat, state.st_mode)
		if st_mode.IsNULL() {
			goto error
		}

		mode = PyLong_AsLong(ts, st_mode)
		if mode == -1 && PyErr_Occurred(ts) != nil {
			goto error
		}
		st_mode = NULL
		stat = NULL
		result = b2i(uint32(mode)&unix.S_IFMT == mode_bits)
	} else if is_symlink {
		// assert(mode_bits != S_IFLNK)
		result = 0
	} else {
		// assert(mode_bits == S_IFDIR || mode_bits == S_IFREG)
		/* POSIX */
		if mode_bits == unix.S_IFDIR {
			result = b2i(self.d_type == unix.DT_DIR)
		} else {
			result = b2i(self.d_type == unix.DT_REG)
		}
	}

	return result

error:
	return -1
}

// os_DirEntry_is_dir_impl is DirEntry.is_dir.
func os_DirEntry_is_dir_impl(ts *ThreadState, self *DirEntry, defining_class *TypeObject, follow_symlinks int) int {
	return DirEntry_test_mode(ts, defining_class, self, follow_symlinks, unix.S_IFDIR)
}

// os_DirEntry_is_file_impl is DirEntry.is_file.
func os_DirEntry_is_file_impl(ts *ThreadState, self *DirEntry, defining_class *TypeObject, follow_symlinks int) int {
	return DirEntry_test_mode(ts, defining_class, self, follow_symlinks, unix.S_IFREG)
}

// os_DirEntry_inode_impl is DirEntry.inode.
func os_DirEntry_inode_impl(ts *ThreadState, self *DirEntry) Value {
	/* POSIX */
	return PyLong_FromUnsignedLongLong(self.d_ino)
}

// DirEntry_repr is repr(DirEntry).
func DirEntry_repr(ts *ThreadState, op Value) Value {
	self := DirEntry_CAST(op)
	return PyUnicode_FromFormat(ts, "<DirEntry %R>", self.name)
}

// os_DirEntry___fspath___impl is DirEntry.__fspath__.
func os_DirEntry___fspath___impl(ts *ThreadState, self *DirEntry) Value {
	return self.path
}

var DirEntry_members = []PyMemberDef{
	{Name: "name", Get: DirEntry_name_get, Flags: Py_READONLY, ReadOnly: true,
		Doc: "the entry's base filename, relative to scandir() \"path\" argument"},
	{Name: "path", Get: DirEntry_path_get, Flags: Py_READONLY, ReadOnly: true,
		Doc: "the entry's full path name; equivalent to\nos.path.join(scandir_path, entry.name)"},
}

// DirEntry_name_get reads the member name (Py_T_OBJECT_EX), which is
// never NULL once the entry is made.
func DirEntry_name_get(ts *ThreadState, obj Value) Value {
	return DirEntry_member_get(ts, obj, DirEntry_CAST(obj).name, "name")
}

// DirEntry_path_get reads the member path (Py_T_OBJECT_EX).
func DirEntry_path_get(ts *ThreadState, obj Value) Value {
	return DirEntry_member_get(ts, obj, DirEntry_CAST(obj).path, "path")
}

// DirEntry_member_get is PyMember_GetOne of a Py_T_OBJECT_EX member whose
// value is v.
func DirEntry_member_get(ts *ThreadState, obj Value, v Value, name string) Value {
	if v.IsNULL() {
		PyErr_Format(ts, PyExc_AttributeError,
			"'%.200s' object has no attribute '%s'",
			Py_TYPE(obj).TpName, name)
		return NULL
	}
	return v
}

/* --- Modules/clinic/posixmodule.c.h ------------------------------ */

// orochi: the Argument Clinic code of the functions translated here,
// where C includes it.

var os_stat_parser = _PyArg_Parser{keywords: []string{"path", "dir_fd", "follow_symlinks"}, fname: "stat"}

// os_stat parses the arguments of stat (Argument Clinic).
func os_stat(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	path := PATH_T_INITIALIZE_P("stat", "path", false, false, false, true)
	dir_fd := DEFAULT_DIR_FD
	follow_symlinks := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_stat_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		if dir_fd_converter(ts, args[1], &dir_fd) == 0 { // FSTATAT_DIR_FD_CONVERTER
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	follow_symlinks = PyObject_IsTrue(ts, args[2])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_stat_impl(ts, module, &path, dir_fd, follow_symlinks)

exit:
	return return_value
}

var os_lstat_parser = _PyArg_Parser{keywords: []string{"path", "dir_fd"}, fname: "lstat"}

// os_lstat parses the arguments of lstat (Argument Clinic).
func os_lstat(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	path := PATH_T_INITIALIZE_P("lstat", "path", false, false, false, false)
	dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_lstat_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if dir_fd_converter(ts, args[1], &dir_fd) == 0 { // FSTATAT_DIR_FD_CONVERTER
		goto exit
	}
skip_optional_kwonly:
	return_value = os_lstat_impl(ts, module, &path, dir_fd)

exit:
	return return_value
}

var os_access_parser = _PyArg_Parser{keywords: []string{"path", "mode", "dir_fd", "effective_ids", "follow_symlinks"}, fname: "access"}

// os_access parses the arguments of access (Argument Clinic).
func os_access(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [5]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	path := PATH_T_INITIALIZE_P("access", "path", false, false, false, false)
	var mode int
	dir_fd := DEFAULT_DIR_FD
	effective_ids := 0
	follow_symlinks := 1
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_access_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	mode = PyLong_AsInt(ts, args[1])
	if mode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		if dir_fd_converter(ts, args[2], &dir_fd) == 0 { // FACCESSAT_DIR_FD_CONVERTER
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[3].IsNULL() {
		effective_ids = PyObject_IsTrue(ts, args[3])
		if effective_ids < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	follow_symlinks = PyObject_IsTrue(ts, args[4])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	_return_value = os_access_impl(ts, module, &path, mode, dir_fd, effective_ids, follow_symlinks)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

var os_chdir_parser = _PyArg_Parser{keywords: []string{"path"}, fname: "chdir"}

// os_chdir parses the arguments of chdir (Argument Clinic).
func os_chdir(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	path := PATH_T_INITIALIZE_P("chdir", "path", false, false, false, true /* PATH_HAVE_FCHDIR */)

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_chdir_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	return_value = os_chdir_impl(ts, module, &path)

exit:
	return return_value
}

var os_fchdir_parser = _PyArg_Parser{keywords: []string{"fd"}, fname: "fchdir"}

// os_fchdir parses the arguments of fchdir (Argument Clinic).
func os_fchdir(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var fd int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_fchdir_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	return_value = os_fchdir_impl(ts, module, fd)

exit:
	return return_value
}

var os_chmod_parser = _PyArg_Parser{keywords: []string{"path", "mode", "dir_fd", "follow_symlinks"}, fname: "chmod"}

// os_chmod parses the arguments of chmod (Argument Clinic).
func os_chmod(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [4]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	path := PATH_T_INITIALIZE_P("chmod", "path", false, false, false, true /* PATH_HAVE_FCHMOD */)
	var mode int
	dir_fd := DEFAULT_DIR_FD
	follow_symlinks := CHMOD_DEFAULT_FOLLOW_SYMLINKS

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_chmod_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	mode = PyLong_AsInt(ts, args[1])
	if mode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		if dir_fd_converter(ts, args[2], &dir_fd) == 0 { // FCHMODAT_DIR_FD_CONVERTER
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	follow_symlinks = PyObject_IsTrue(ts, args[3])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_chmod_impl(ts, module, &path, mode, dir_fd, follow_symlinks)

exit:
	return return_value
}

var os_fchmod_parser = _PyArg_Parser{keywords: []string{"fd", "mode"}, fname: "fchmod"}

// os_fchmod parses the arguments of fchmod (Argument Clinic).
func os_fchmod(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [2]Value
	var fd int
	var mode int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_fchmod_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	mode = PyLong_AsInt(ts, args[1])
	if mode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_fchmod_impl(ts, module, fd, mode)

exit:
	return return_value
}

var os_lchmod_parser = _PyArg_Parser{keywords: []string{"path", "mode"}, fname: "lchmod"}

// os_lchmod parses the arguments of lchmod (Argument Clinic).
func os_lchmod(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [2]Value
	path := PATH_T_INITIALIZE_P("lchmod", "path", false, false, false, false)
	var mode int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_lchmod_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	mode = PyLong_AsInt(ts, args[1])
	if mode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_lchmod_impl(ts, module, &path, mode)

exit:
	return return_value
}

var os_fsync_parser = _PyArg_Parser{keywords: []string{"fd"}, fname: "fsync"}

// os_fsync parses the arguments of fsync (Argument Clinic).
func os_fsync(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var fd int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_fsync_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	return_value = os_fsync_impl(ts, module, fd)

exit:
	return return_value
}

var os_chown_parser = _PyArg_Parser{keywords: []string{"path", "uid", "gid", "dir_fd", "follow_symlinks"}, fname: "chown"}

// os_chown parses the arguments of chown (Argument Clinic).
func os_chown(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [5]Value
	noptargs := len(args) - 3 // nargs + len(kwnames) - 3
	path := PATH_T_INITIALIZE_P("chown", "path", false, false, false, true /* PATH_HAVE_FCHOWN */)
	var uid uint32
	var gid uint32
	dir_fd := DEFAULT_DIR_FD
	follow_symlinks := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_chown_parser,
		/*minpos*/ 3 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if _Py_Uid_Converter(ts, args[1], &uid) == 0 {
		goto exit
	}
	if _Py_Gid_Converter(ts, args[2], &gid) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[3].IsNULL() {
		if dir_fd_converter(ts, args[3], &dir_fd) == 0 { // FCHOWNAT_DIR_FD_CONVERTER
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	follow_symlinks = PyObject_IsTrue(ts, args[4])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_chown_impl(ts, module, &path, uid, gid, dir_fd, follow_symlinks)

exit:
	return return_value
}

var os_fchown_parser = _PyArg_Parser{keywords: []string{"fd", "uid", "gid"}, fname: "fchown"}

// os_fchown parses the arguments of fchown (Argument Clinic).
func os_fchown(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [3]Value
	var fd int
	var uid uint32
	var gid uint32

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_fchown_parser,
		/*minpos*/ 3 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if _Py_Uid_Converter(ts, args[1], &uid) == 0 {
		goto exit
	}
	if _Py_Gid_Converter(ts, args[2], &gid) == 0 {
		goto exit
	}
	return_value = os_fchown_impl(ts, module, fd, uid, gid)

exit:
	return return_value
}

var os_lchown_parser = _PyArg_Parser{keywords: []string{"path", "uid", "gid"}, fname: "lchown"}

// os_lchown parses the arguments of lchown (Argument Clinic).
func os_lchown(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [3]Value
	path := PATH_T_INITIALIZE_P("lchown", "path", false, false, false, false)
	var uid uint32
	var gid uint32

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_lchown_parser,
		/*minpos*/ 3 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if _Py_Uid_Converter(ts, args[1], &uid) == 0 {
		goto exit
	}
	if _Py_Gid_Converter(ts, args[2], &gid) == 0 {
		goto exit
	}
	return_value = os_lchown_impl(ts, module, &path, uid, gid)

exit:
	return return_value
}

// os_getcwd parses the arguments of getcwd (Argument Clinic).
func os_getcwd(ts *ThreadState, module Value) Value {
	return os_getcwd_impl(ts, module)
}

// os_getcwdb parses the arguments of getcwdb (Argument Clinic).
func os_getcwdb(ts *ThreadState, module Value) Value {
	return os_getcwdb_impl(ts, module)
}

var os_link_parser = _PyArg_Parser{keywords: []string{"src", "dst", "src_dir_fd", "dst_dir_fd", "follow_symlinks"}, fname: "link"}

// os_link parses the arguments of link (Argument Clinic).
func os_link(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [5]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	src := PATH_T_INITIALIZE_P("link", "src", false, false, false, false)
	dst := PATH_T_INITIALIZE_P("link", "dst", false, false, false, false)
	src_dir_fd := DEFAULT_DIR_FD
	dst_dir_fd := DEFAULT_DIR_FD
	follow_symlinks := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_link_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &src) == 0 {
		goto exit
	}
	if path_converter(ts, args[1], &dst) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		if dir_fd_converter(ts, args[2], &src_dir_fd) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[3].IsNULL() {
		if dir_fd_converter(ts, args[3], &dst_dir_fd) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	follow_symlinks = PyObject_IsTrue(ts, args[4])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_link_impl(ts, module, &src, &dst, src_dir_fd, dst_dir_fd, follow_symlinks)

exit:
	return return_value
}

var os_listdir_parser = _PyArg_Parser{keywords: []string{"path"}, fname: "listdir"}

// os_listdir parses the arguments of listdir (Argument Clinic).
func os_listdir(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + len(kwnames) - 0
	path := PATH_T_INITIALIZE_P("listdir", "path", true, false, false, true /* PATH_HAVE_FDOPENDIR */)

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_listdir_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
skip_optional_pos:
	return_value = os_listdir_impl(ts, module, &path)

exit:
	return return_value
}

// os__path_splitroot_ex parses the argument of _path_splitroot_ex (Argument Clinic).
func os__path_splitroot_ex(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	path := PATH_T_INITIALIZE("_path_splitroot_ex", "path", false, true, true, false, false)

	if path_converter(ts, arg, &path) == 0 {
		goto exit
	}
	return_value = os__path_splitroot_ex_impl(ts, module, &path)

exit:
	path_cleanup(&path)
	return return_value
}

var os__path_normpath_parser = _PyArg_Parser{keywords: []string{"path"}, fname: "_path_normpath"}

// os__path_normpath parses the arguments of _path_normpath (Argument Clinic).
func os__path_normpath(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	path := PATH_T_INITIALIZE("_path_normpath", "path", false, true, true, false, false)

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os__path_normpath_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	return_value = os__path_normpath_impl(ts, module, &path)

exit:
	return return_value
}

var os_mkdir_parser = _PyArg_Parser{keywords: []string{"path", "mode", "dir_fd"}, fname: "mkdir"}

// os_mkdir parses the arguments of mkdir (Argument Clinic).
func os_mkdir(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	path := PATH_T_INITIALIZE_P("mkdir", "path", false, false, false, false)
	mode := 511
	dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_mkdir_parser,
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
	if dir_fd_converter(ts, args[2], &dir_fd) == 0 { // MKDIRAT_DIR_FD_CONVERTER
		goto exit
	}
skip_optional_kwonly:
	return_value = os_mkdir_impl(ts, module, &path, mode, dir_fd)

exit:
	return return_value
}

var os_rename_parser = _PyArg_Parser{keywords: []string{"src", "dst", "src_dir_fd", "dst_dir_fd"}, fname: "rename"}

// os_rename parses the arguments of rename (Argument Clinic).
func os_rename(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [4]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	src := PATH_T_INITIALIZE_P("rename", "src", false, false, false, false)
	dst := PATH_T_INITIALIZE_P("rename", "dst", false, false, false, false)
	src_dir_fd := DEFAULT_DIR_FD
	dst_dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_rename_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &src) == 0 {
		goto exit
	}
	if path_converter(ts, args[1], &dst) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		if dir_fd_converter(ts, args[2], &src_dir_fd) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if dir_fd_converter(ts, args[3], &dst_dir_fd) == 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_rename_impl(ts, module, &src, &dst, src_dir_fd, dst_dir_fd)

exit:
	return return_value
}

var os_replace_parser = _PyArg_Parser{keywords: []string{"src", "dst", "src_dir_fd", "dst_dir_fd"}, fname: "replace"}

// os_replace parses the arguments of replace (Argument Clinic).
func os_replace(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [4]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	src := PATH_T_INITIALIZE_P("replace", "src", false, false, false, false)
	dst := PATH_T_INITIALIZE_P("replace", "dst", false, false, false, false)
	src_dir_fd := DEFAULT_DIR_FD
	dst_dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_replace_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &src) == 0 {
		goto exit
	}
	if path_converter(ts, args[1], &dst) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		if dir_fd_converter(ts, args[2], &src_dir_fd) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if dir_fd_converter(ts, args[3], &dst_dir_fd) == 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_replace_impl(ts, module, &src, &dst, src_dir_fd, dst_dir_fd)

exit:
	return return_value
}

var os_rmdir_parser = _PyArg_Parser{keywords: []string{"path", "dir_fd"}, fname: "rmdir"}

// os_rmdir parses the arguments of rmdir (Argument Clinic).
func os_rmdir(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	path := PATH_T_INITIALIZE_P("rmdir", "path", false, false, false, false)
	dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_rmdir_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if dir_fd_converter(ts, args[1], &dir_fd) == 0 { // UNLINKAT_DIR_FD_CONVERTER
		goto exit
	}
skip_optional_kwonly:
	return_value = os_rmdir_impl(ts, module, &path, dir_fd)

exit:
	return return_value
}

// os_umask parses the arguments of umask (Argument Clinic).
func os_umask(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var mask int

	mask = PyLong_AsInt(ts, arg)
	if mask == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_umask_impl(ts, module, mask)

exit:
	return return_value
}

var os_unlink_parser = _PyArg_Parser{keywords: []string{"path", "dir_fd"}, fname: "unlink"}

// os_unlink parses the arguments of unlink (Argument Clinic).
func os_unlink(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	path := PATH_T_INITIALIZE_P("unlink", "path", false, false, false, false)
	dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_unlink_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if dir_fd_converter(ts, args[1], &dir_fd) == 0 { // UNLINKAT_DIR_FD_CONVERTER
		goto exit
	}
skip_optional_kwonly:
	return_value = os_unlink_impl(ts, module, &path, dir_fd)

exit:
	return return_value
}

var os_remove_parser = _PyArg_Parser{keywords: []string{"path", "dir_fd"}, fname: "remove"}

// os_remove parses the arguments of remove (Argument Clinic).
func os_remove(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	path := PATH_T_INITIALIZE_P("remove", "path", false, false, false, false)
	dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_remove_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if dir_fd_converter(ts, args[1], &dir_fd) == 0 { // UNLINKAT_DIR_FD_CONVERTER
		goto exit
	}
skip_optional_kwonly:
	return_value = os_remove_impl(ts, module, &path, dir_fd)

exit:
	return return_value
}

// os_uname parses the arguments of uname (Argument Clinic).
func os_uname(ts *ThreadState, module Value) Value {
	return os_uname_impl(ts, module)
}

var os_utime_parser = _PyArg_Parser{keywords: []string{"path", "times", "ns", "dir_fd", "follow_symlinks"}, fname: "utime"}

// os_utime parses the arguments of utime (Argument Clinic).
func os_utime(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [5]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	path := PATH_T_INITIALIZE_P("utime", "path", false, false, false, true /* PATH_UTIME_HAVE_FD */)
	times := Py_None
	var ns Value
	dir_fd := DEFAULT_DIR_FD
	follow_symlinks := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_utime_parser,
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
		times = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		ns = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[3].IsNULL() {
		if dir_fd_converter(ts, args[3], &dir_fd) == 0 { // FUTIMENSAT_DIR_FD_CONVERTER
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	follow_symlinks = PyObject_IsTrue(ts, args[4])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_utime_impl(ts, module, &path, times, ns, dir_fd, follow_symlinks)

exit:
	return return_value
}

var os__exit_parser = _PyArg_Parser{keywords: []string{"status"}, fname: "_exit"}

// os__exit parses the arguments of _exit (Argument Clinic).
func os__exit(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var status int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os__exit_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	status = PyLong_AsInt(ts, args[0])
	if status == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os__exit_impl(ts, module, status)

exit:
	return return_value
}

var os_register_at_fork_parser = _PyArg_Parser{keywords: []string{"before", "after_in_child", "after_in_parent"}, fname: "register_at_fork"}

// os_register_at_fork parses the arguments of register_at_fork (Argument Clinic).
func os_register_at_fork(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [3]Value
	noptargs := len(args) - 0 // nargs + len(kwnames) - 0
	var before Value
	var after_in_child Value
	var after_in_parent Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_register_at_fork_parser,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[0].IsNULL() {
		before = args[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[1].IsNULL() {
		after_in_child = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	after_in_parent = args[2]
skip_optional_kwonly:
	return_value = os_register_at_fork_impl(ts, module, before, after_in_child, after_in_parent)

exit:
	return return_value
}

// os_getegid parses the arguments of getegid (Argument Clinic).
func os_getegid(ts *ThreadState, module Value) Value {
	return os_getegid_impl(ts, module)
}

// os_geteuid parses the arguments of geteuid (Argument Clinic).
func os_geteuid(ts *ThreadState, module Value) Value {
	return os_geteuid_impl(ts, module)
}

// os_getgid parses the arguments of getgid (Argument Clinic).
func os_getgid(ts *ThreadState, module Value) Value {
	return os_getgid_impl(ts, module)
}

// os_getpid parses the arguments of getpid (Argument Clinic).
func os_getpid(ts *ThreadState, module Value) Value {
	return os_getpid_impl(ts, module)
}

// os_getgroups parses the arguments of getgroups (Argument Clinic).
func os_getgroups(ts *ThreadState, module Value) Value {
	return os_getgroups_impl(ts, module)
}

// os_getppid parses the arguments of getppid (Argument Clinic).
func os_getppid(ts *ThreadState, module Value) Value {
	return os_getppid_impl(ts, module)
}

// os_getlogin parses the arguments of getlogin (Argument Clinic).
func os_getlogin(ts *ThreadState, module Value) Value {
	return os_getlogin_impl(ts, module)
}

// os_getuid parses the arguments of getuid (Argument Clinic).
func os_getuid(ts *ThreadState, module Value) Value {
	return os_getuid_impl(ts, module)
}

// os_kill parses the arguments of kill (Argument Clinic).
func os_kill(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var pid int
	var signal int

	if !_PyArg_CheckPositional(ts, "kill", nargs, 2, 2) {
		goto exit
	}
	pid = PyLong_AsInt(ts, args[0]) // PyLong_AsPid
	if pid == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		signal = ival
	}
	return_value = os_kill_impl(ts, module, pid, signal)

exit:
	return return_value
}

// os__fcopyfile_impl is os._fcopyfile (__APPLE__).
func os__fcopyfile_impl(ts *ThreadState, module Value, in_fd int, out_fd int, flags int) Value {
	var ret int

	sb := ts.interp.sandbox
	// orochi: the flags that the module has names for (sandbox.go).
	if sandboxDeniesFlags(ts, flags, posix_COPYFILE_ACL|posix_COPYFILE_STAT|posix_COPYFILE_XATTR|posix_COPYFILE_DATA) {
		return NULL
	}
	if sb != nil {
		// orochi: descriptors of the code (sandbox_fds.go).
		if !sandboxFdUse(ts, in_fd) {
			return NULL
		}
		defer sandboxFdDone(ts, in_fd)
		if !sandboxFdUse(ts, out_fd) {
			return NULL
		}
		defer sandboxFdDone(ts, out_fd)
	}
	if sb != nil && flags&^posix_COPYFILE_DATA != 0 {
		// orochi: copying the metadata of a file changes the other, as
		// fchmod does (sandbox.go). The descriptors are copies, which other
		// threads of the code cannot give another file after the checks.
		if in_fd = sandboxDupFd(ts, in_fd); in_fd < 0 {
			return NULL
		}
		defer cancel_close(ts, in_fd)
		if out_fd = sandboxDupFd(ts, out_fd); out_fd < 0 {
			return NULL
		}
		defer cancel_close(ts, out_fd)
		var st unix.Stat_t
		if posix_result(ts, unix.Fstat(in_fd, &st)) != 0 {
			return posix_error(ts)
		}
		if sandboxDeniesSetID(ts, int(st.Mode), NULL) {
			return NULL
		}
		_save := PyEval_SaveThread(ts)
		ret = posix_result(ts, sb.CheckFdChange(out_fd))
		PyEval_RestoreThread(_save)
		if ret != 0 {
			return posix_error(ts)
		}
	}
	_save := PyEval_SaveThread(ts)
	ret = fcopyfile(ts, in_fd, out_fd, flags)
	PyEval_RestoreThread(_save)
	if ret < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os__fcopyfile parses the arguments of _fcopyfile (Argument Clinic).
func os__fcopyfile(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var in_fd int
	var out_fd int
	var flags int

	if !_PyArg_CheckPositional(ts, "_fcopyfile", nargs, 3, 3) {
		goto exit
	}
	in_fd = PyLong_AsInt(ts, args[0])
	if in_fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	out_fd = PyLong_AsInt(ts, args[1])
	if out_fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	flags = PyLong_AsInt(ts, args[2])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os__fcopyfile_impl(ts, module, in_fd, out_fd, flags)

exit:
	return return_value
}

// os_waitpid parses the arguments of waitpid (Argument Clinic).
func os_waitpid(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var pid int
	var options int

	if !_PyArg_CheckPositional(ts, "waitpid", nargs, 2, 2) {
		goto exit
	}
	pid = PyLong_AsInt(ts, args[0]) // PyLong_AsPid
	if pid == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	options = PyLong_AsInt(ts, args[1])
	if options == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_waitpid_impl(ts, module, pid, options)

exit:
	return return_value
}

var os_readlink_parser = _PyArg_Parser{keywords: []string{"path", "dir_fd"}, fname: "readlink"}

// os_readlink parses the arguments of readlink (Argument Clinic).
func os_readlink(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	path := PATH_T_INITIALIZE_P("readlink", "path", false, false, false, false)
	dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_readlink_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if dir_fd_converter(ts, args[1], &dir_fd) == 0 { // READLINKAT_DIR_FD_CONVERTER
		goto exit
	}
skip_optional_kwonly:
	return_value = os_readlink_impl(ts, module, &path, dir_fd)

exit:
	return return_value
}

var os_symlink_parser = _PyArg_Parser{keywords: []string{"src", "dst", "target_is_directory", "dir_fd"}, fname: "symlink"}

// os_symlink parses the arguments of symlink (Argument Clinic).
func os_symlink(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [4]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	src := PATH_T_INITIALIZE_P("symlink", "src", false, false, false, false)
	dst := PATH_T_INITIALIZE_P("symlink", "dst", false, false, false, false)
	target_is_directory := 0
	dir_fd := DEFAULT_DIR_FD

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_symlink_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &src) == 0 {
		goto exit
	}
	if path_converter(ts, args[1], &dst) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[2].IsNULL() {
		target_is_directory = PyObject_IsTrue(ts, args[2])
		if target_is_directory < 0 {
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
	if dir_fd_converter(ts, args[3], &dir_fd) == 0 { // SYMLINKAT_DIR_FD_CONVERTER
		goto exit
	}
skip_optional_kwonly:
	return_value = os_symlink_impl(ts, module, &src, &dst, target_is_directory, dir_fd)

exit:
	return return_value
}

// os_times parses the arguments of times (Argument Clinic).
func os_times(ts *ThreadState, module Value) Value {
	return os_times_impl(ts, module)
}

var os_open_parser = _PyArg_Parser{keywords: []string{"path", "flags", "mode", "dir_fd"}, fname: "open"}

// os_open parses the arguments of open (Argument Clinic).
func os_open(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [4]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	path := PATH_T_INITIALIZE_P("open", "path", false, false, false, false)
	var flags int
	mode := 511
	dir_fd := DEFAULT_DIR_FD
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_open_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	flags = PyLong_AsInt(ts, args[1])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[2].IsNULL() {
		mode = PyLong_AsInt(ts, args[2])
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
	if dir_fd_converter(ts, args[3], &dir_fd) == 0 { // OPENAT_DIR_FD_CONVERTER
		goto exit
	}
skip_optional_kwonly:
	_return_value = os_open_impl(ts, module, &path, flags, mode, dir_fd)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

var os_close_parser = _PyArg_Parser{keywords: []string{"fd"}, fname: "close"}

// os_close parses the arguments of close (Argument Clinic).
func os_close(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var fd int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_close_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_close_impl(ts, module, fd)

exit:
	return return_value
}

// os_closerange parses the arguments of closerange (Argument Clinic).
func os_closerange(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd_low int
	var fd_high int

	if !_PyArg_CheckPositional(ts, "closerange", nargs, 2, 2) {
		goto exit
	}
	fd_low = PyLong_AsInt(ts, args[0])
	if fd_low == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	fd_high = PyLong_AsInt(ts, args[1])
	if fd_high == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_closerange_impl(ts, module, fd_low, fd_high)

exit:
	return return_value
}

// os_dup parses the arguments of dup (Argument Clinic).
func os_dup(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var fd int
	var _return_value int

	fd = PyLong_AsInt(ts, arg)
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_dup_impl(ts, module, fd)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

var os_dup2_parser = _PyArg_Parser{keywords: []string{"fd", "fd2", "inheritable"}, fname: "dup2"}

// os_dup2 parses the arguments of dup2 (Argument Clinic).
func os_dup2(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	var fd int
	var fd2 int
	inheritable := 1
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_dup2_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	fd2 = PyLong_AsInt(ts, args[1])
	if fd2 == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	inheritable = PyObject_IsTrue(ts, args[2])
	if inheritable < 0 {
		goto exit
	}
skip_optional_pos:
	_return_value = os_dup2_impl(ts, module, fd, fd2, inheritable)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

// os_lseek parses the arguments of lseek (Argument Clinic).
func os_lseek(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var position int64 // Py_off_t
	var how int
	var _return_value int64 // Py_off_t

	if !_PyArg_CheckPositional(ts, "lseek", nargs, 3, 3) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if Py_off_t_converter(ts, args[1], &position) == 0 {
		goto exit
	}
	how = PyLong_AsInt(ts, args[2])
	if how == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_lseek_impl(ts, module, fd, position, how)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromPy_off_t(_return_value)

exit:
	return return_value
}

// os_read parses the arguments of read (Argument Clinic).
func os_read(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var length int

	if !_PyArg_CheckPositional(ts, "read", nargs, 2, 2) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		length = ival
	}
	return_value = os_read_impl(ts, module, fd, length)

exit:
	return return_value
}

// os_pread parses the arguments of pread (Argument Clinic).
func os_pread(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var length int
	var offset int64

	if !_PyArg_CheckPositional(ts, "pread", nargs, 3, 3) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		length = ival
	}
	if Py_off_t_converter(ts, args[2], &offset) == 0 {
		goto exit
	}
	return_value = os_pread_impl(ts, module, fd, length, offset)

exit:
	return return_value
}

// os_readinto parses the arguments of readinto (Argument Clinic).
func os_readinto(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var buffer Py_buffer
	var _return_value int

	if !_PyArg_CheckPositional(ts, "readinto", nargs, 2, 2) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[1], &buffer, PyBUF_WRITABLE) < 0 {
		_PyArg_BadArgument(ts, "readinto", "argument 2", "read-write bytes-like object", args[1])
		goto exit
	}
	_return_value = os_readinto_impl(ts, module, fd, &buffer)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

// os_write parses the arguments of write (Argument Clinic).
func os_write(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var data Py_buffer
	var _return_value int

	if !_PyArg_CheckPositional(ts, "write", nargs, 2, 2) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[1], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	_return_value = os_write_impl(ts, module, fd, &data)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

var os_fstat_parser = _PyArg_Parser{keywords: []string{"fd"}, fname: "fstat"}

// os_fstat parses the arguments of fstat (Argument Clinic).
func os_fstat(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var fd int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_fstat_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_fstat_impl(ts, module, fd)

exit:
	return return_value
}

// os_isatty parses the arguments of isatty (Argument Clinic).
func os_isatty(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var fd int
	var _return_value int

	fd = PyLong_AsInt(ts, arg)
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_isatty_impl(ts, module, fd)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

// os_pipe parses the arguments of pipe (Argument Clinic).
func os_pipe(ts *ThreadState, module Value) Value {
	return os_pipe_impl(ts, module)
}

// os_pipe2 parses the arguments of pipe2 (Argument Clinic).
func os_pipe2(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var flags int

	flags = PyLong_AsInt(ts, arg)
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_pipe2_impl(ts, module, flags)

exit:
	return return_value
}

// os_ftruncate parses the arguments of ftruncate (Argument Clinic).
func os_ftruncate(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var length int64 // Py_off_t

	if !_PyArg_CheckPositional(ts, "ftruncate", nargs, 2, 2) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if Py_off_t_converter(ts, args[1], &length) == 0 {
		goto exit
	}
	return_value = os_ftruncate_impl(ts, module, fd, length)

exit:
	return return_value
}

var os_truncate_parser = _PyArg_Parser{keywords: []string{"path", "length"}, fname: "truncate"}

// os_truncate parses the arguments of truncate (Argument Clinic).
func os_truncate(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [2]Value
	path := PATH_T_INITIALIZE_P("truncate", "path", false, false, false, true /* PATH_HAVE_FTRUNCATE */)
	var length int64 // Py_off_t

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_truncate_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	if Py_off_t_converter(ts, args[1], &length) == 0 {
		goto exit
	}
	return_value = os_truncate_impl(ts, module, &path, length)

exit:
	return return_value
}

// os_putenv parses the arguments of putenv (Argument Clinic).
func os_putenv(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var name Value
	var value Value

	if !_PyArg_CheckPositional(ts, "putenv", nargs, 2, 2) {
		goto exit
	}
	if PyUnicode_FSConverter(ts, args[0], &name) == 0 {
		goto exit
	}
	if PyUnicode_FSConverter(ts, args[1], &value) == 0 {
		goto exit
	}
	return_value = os_putenv_impl(ts, module, name, value)

exit:
	return return_value
}

// os_unsetenv parses the arguments of unsetenv (Argument Clinic).
func os_unsetenv(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var name Value

	if PyUnicode_FSConverter(ts, arg, &name) == 0 {
		goto exit
	}
	return_value = os_unsetenv_impl(ts, module, name)

exit:
	return return_value
}

// os_strerror parses the arguments of strerror (Argument Clinic).
func os_strerror(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var code int

	code = PyLong_AsInt(ts, arg)
	if code == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_strerror_impl(ts, module, code)

exit:
	return return_value
}

// os_WCOREDUMP parses the arguments of WCOREDUMP (Argument Clinic).
func os_WCOREDUMP(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var status int
	var _return_value int

	status = PyLong_AsInt(ts, arg)
	if status == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_WCOREDUMP_impl(ts, module, status)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

var os_WIFCONTINUED_parser = _PyArg_Parser{keywords: []string{"status"}, fname: "WIFCONTINUED"}

// os_WIFCONTINUED parses the arguments of WIFCONTINUED (Argument Clinic).
func os_WIFCONTINUED(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var status int
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_WIFCONTINUED_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	status = PyLong_AsInt(ts, args[0])
	if status == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_WIFCONTINUED_impl(ts, module, status)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

var os_WIFSTOPPED_parser = _PyArg_Parser{keywords: []string{"status"}, fname: "WIFSTOPPED"}

// os_WIFSTOPPED parses the arguments of WIFSTOPPED (Argument Clinic).
func os_WIFSTOPPED(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var status int
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_WIFSTOPPED_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	status = PyLong_AsInt(ts, args[0])
	if status == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_WIFSTOPPED_impl(ts, module, status)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

var os_WIFSIGNALED_parser = _PyArg_Parser{keywords: []string{"status"}, fname: "WIFSIGNALED"}

// os_WIFSIGNALED parses the arguments of WIFSIGNALED (Argument Clinic).
func os_WIFSIGNALED(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var status int
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_WIFSIGNALED_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	status = PyLong_AsInt(ts, args[0])
	if status == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_WIFSIGNALED_impl(ts, module, status)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

var os_WIFEXITED_parser = _PyArg_Parser{keywords: []string{"status"}, fname: "WIFEXITED"}

// os_WIFEXITED parses the arguments of WIFEXITED (Argument Clinic).
func os_WIFEXITED(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var status int
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_WIFEXITED_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	status = PyLong_AsInt(ts, args[0])
	if status == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_WIFEXITED_impl(ts, module, status)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

var os_WEXITSTATUS_parser = _PyArg_Parser{keywords: []string{"status"}, fname: "WEXITSTATUS"}

// os_WEXITSTATUS parses the arguments of WEXITSTATUS (Argument Clinic).
func os_WEXITSTATUS(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var status int
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_WEXITSTATUS_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	status = PyLong_AsInt(ts, args[0])
	if status == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_WEXITSTATUS_impl(ts, module, status)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

var os_WTERMSIG_parser = _PyArg_Parser{keywords: []string{"status"}, fname: "WTERMSIG"}

// os_WTERMSIG parses the arguments of WTERMSIG (Argument Clinic).
func os_WTERMSIG(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var status int
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_WTERMSIG_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	status = PyLong_AsInt(ts, args[0])
	if status == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_WTERMSIG_impl(ts, module, status)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

var os_WSTOPSIG_parser = _PyArg_Parser{keywords: []string{"status"}, fname: "WSTOPSIG"}

// os_WSTOPSIG parses the arguments of WSTOPSIG (Argument Clinic).
func os_WSTOPSIG(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var status int
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_WSTOPSIG_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	status = PyLong_AsInt(ts, args[0])
	if status == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_WSTOPSIG_impl(ts, module, status)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

// os_getloadavg parses the arguments of getloadavg (Argument Clinic).
func os_getloadavg(ts *ThreadState, module Value) Value {
	return os_getloadavg_impl(ts, module)
}

var os_device_encoding_parser = _PyArg_Parser{keywords: []string{"fd"}, fname: "device_encoding"}

// os_device_encoding parses the arguments of device_encoding (Argument Clinic).
func os_device_encoding(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var fd int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_device_encoding_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_device_encoding_impl(ts, module, fd)

exit:
	return return_value
}

// os_urandom parses the arguments of urandom (Argument Clinic).
func os_urandom(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var size int

	{
		ival := -1
		iobj := _PyNumber_Index(ts, arg)
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		size = ival
		if size < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"size cannot be negative")
			goto exit
		}
	}
	return_value = os_urandom_impl(ts, module, size)

exit:
	return return_value
}

// os_get_terminal_size parses the arguments of get_terminal_size (Argument Clinic).
func os_get_terminal_size(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	fd := 1 // fileno(stdout)

	if !_PyArg_CheckPositional(ts, "get_terminal_size", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = os_get_terminal_size_impl(ts, module, fd)

exit:
	return return_value
}

// os_cpu_count parses the arguments of cpu_count (Argument Clinic).
func os_cpu_count(ts *ThreadState, module Value) Value {
	return os_cpu_count_impl(ts, module)
}

// os_get_inheritable parses the arguments of get_inheritable (Argument Clinic).
func os_get_inheritable(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var fd int
	var _return_value int

	fd = PyLong_AsInt(ts, arg)
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_get_inheritable_impl(ts, module, fd)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

// os_set_inheritable parses the arguments of set_inheritable (Argument Clinic).
func os_set_inheritable(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var inheritable int

	if !_PyArg_CheckPositional(ts, "set_inheritable", nargs, 2, 2) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	inheritable = PyLong_AsInt(ts, args[1])
	if inheritable == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_set_inheritable_impl(ts, module, fd, inheritable)

exit:
	return return_value
}

// os_get_blocking parses the arguments of get_blocking (Argument Clinic).
func os_get_blocking(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var fd int
	var _return_value int

	fd = PyLong_AsInt(ts, arg)
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = os_get_blocking_impl(ts, module, fd)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

// os_set_blocking parses the arguments of set_blocking (Argument Clinic).
func os_set_blocking(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var blocking int

	if !_PyArg_CheckPositional(ts, "set_blocking", nargs, 2, 2) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	blocking = PyObject_IsTrue(ts, args[1])
	if blocking < 0 {
		goto exit
	}
	return_value = os_set_blocking_impl(ts, module, fd, blocking)

exit:
	return return_value
}

// os_DirEntry_is_symlink parses the arguments of DirEntry.is_symlink (Argument Clinic).
func os_DirEntry_is_symlink(ts *ThreadState, self Value, defining_class *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var _return_value int

	if nargs != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "is_symlink() takes no arguments")
		goto exit
	}
	_return_value = os_DirEntry_is_symlink_impl(ts, cast[DirEntry](self.O), defining_class)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

// os_DirEntry_is_junction parses the arguments of DirEntry.is_junction (Argument Clinic).
func os_DirEntry_is_junction(ts *ThreadState, self Value) Value {
	var return_value Value
	var _return_value int

	_return_value = os_DirEntry_is_junction_impl(ts, cast[DirEntry](self.O))
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

var os_DirEntry_stat_parser = _PyArg_Parser{keywords: []string{"follow_symlinks"}, fname: "stat"}

// os_DirEntry_stat parses the arguments of DirEntry.stat (Argument Clinic).
func os_DirEntry_stat(ts *ThreadState, self Value, defining_class *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + len(kwnames) - 0
	follow_symlinks := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_DirEntry_stat_parser,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	follow_symlinks = PyObject_IsTrue(ts, args[0])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_DirEntry_stat_impl(ts, cast[DirEntry](self.O), defining_class, follow_symlinks)

exit:
	return return_value
}

var os_DirEntry_is_dir_parser = _PyArg_Parser{keywords: []string{"follow_symlinks"}, fname: "is_dir"}

// os_DirEntry_is_dir parses the arguments of DirEntry.is_dir (Argument Clinic).
func os_DirEntry_is_dir(ts *ThreadState, self Value, defining_class *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + len(kwnames) - 0
	follow_symlinks := 1
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_DirEntry_is_dir_parser,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	follow_symlinks = PyObject_IsTrue(ts, args[0])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	_return_value = os_DirEntry_is_dir_impl(ts, cast[DirEntry](self.O), defining_class, follow_symlinks)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

var os_DirEntry_is_file_parser = _PyArg_Parser{keywords: []string{"follow_symlinks"}, fname: "is_file"}

// os_DirEntry_is_file parses the arguments of DirEntry.is_file (Argument Clinic).
func os_DirEntry_is_file(ts *ThreadState, self Value, defining_class *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + len(kwnames) - 0
	follow_symlinks := 1
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_DirEntry_is_file_parser,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	follow_symlinks = PyObject_IsTrue(ts, args[0])
	if follow_symlinks < 0 {
		goto exit
	}
skip_optional_kwonly:
	_return_value = os_DirEntry_is_file_impl(ts, cast[DirEntry](self.O), defining_class, follow_symlinks)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

// os_DirEntry_inode parses the arguments of DirEntry.inode (Argument Clinic).
func os_DirEntry_inode(ts *ThreadState, self Value) Value {
	return os_DirEntry_inode_impl(ts, cast[DirEntry](self.O))
}

// os_DirEntry___fspath__ parses the arguments of DirEntry.__fspath__ (Argument Clinic).
func os_DirEntry___fspath__(ts *ThreadState, self Value) Value {
	return os_DirEntry___fspath___impl(ts, cast[DirEntry](self.O))
}

var os_scandir_parser = _PyArg_Parser{keywords: []string{"path"}, fname: "scandir"}

// os_scandir parses the arguments of scandir (Argument Clinic).
func os_scandir(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + len(kwnames) - 0
	path := PATH_T_INITIALIZE_P("scandir", "path", true, false, false, true /* PATH_HAVE_FDOPENDIR */)

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_scandir_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
skip_optional_pos:
	return_value = os_scandir_impl(ts, module, &path)

exit:
	return return_value
}

var os_fspath_parser = _PyArg_Parser{keywords: []string{"path"}, fname: "fspath"}

// os_fspath parses the arguments of fspath (Argument Clinic).
func os_fspath(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var path Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_fspath_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	path = args[0]
	return_value = os_fspath_impl(ts, module, path)

exit:
	return return_value
}

var os_waitstatus_to_exitcode_parser = _PyArg_Parser{keywords: []string{"status"}, fname: "waitstatus_to_exitcode"}

// os_waitstatus_to_exitcode parses the arguments of waitstatus_to_exitcode (Argument Clinic).
func os_waitstatus_to_exitcode(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value

	var argsbuf [1]Value
	var status_obj Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_waitstatus_to_exitcode_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	status_obj = args[0]
	return_value = os_waitstatus_to_exitcode_impl(ts, module, status_obj)

exit:
	return return_value
}

// os__inputhook parses the arguments of _inputhook (Argument Clinic).
func os__inputhook(ts *ThreadState, module Value) Value {
	return os__inputhook_impl(ts, module)
}

// os__is_inputhook_installed parses the arguments of
// _is_inputhook_installed (Argument Clinic).
func os__is_inputhook_installed(ts *ThreadState, module Value) Value {
	return os__is_inputhook_installed_impl(ts, module)
}

// os__create_environ parses the arguments of _create_environ (Argument Clinic).
func os__create_environ(ts *ThreadState, module Value) Value {
	return os__create_environ_impl(ts, module)
}

// The METHODDEFs of the functions translated here.

var OS_STAT_METHODDEF = PyMethodDef{MlName: "stat", MlMeth: methFastcallKw(os_stat), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_stat__doc__}
var OS_LSTAT_METHODDEF = PyMethodDef{MlName: "lstat", MlMeth: methFastcallKw(os_lstat), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_lstat__doc__}
var OS_ACCESS_METHODDEF = PyMethodDef{MlName: "access", MlMeth: methFastcallKw(os_access), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_access__doc__}
var OS_CHDIR_METHODDEF = PyMethodDef{MlName: "chdir", MlMeth: methFastcallKw(os_chdir), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_chdir__doc__}
var OS_FCHDIR_METHODDEF = PyMethodDef{MlName: "fchdir", MlMeth: methFastcallKw(os_fchdir), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_fchdir__doc__}
var OS_CHMOD_METHODDEF = PyMethodDef{MlName: "chmod", MlMeth: methFastcallKw(os_chmod), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_chmod__doc__}
var OS_FCHMOD_METHODDEF = PyMethodDef{MlName: "fchmod", MlMeth: methFastcallKw(os_fchmod), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_fchmod__doc__}
var OS_LCHMOD_METHODDEF = PyMethodDef{MlName: "lchmod", MlMeth: methFastcallKw(os_lchmod), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_lchmod__doc__}
var OS_FSYNC_METHODDEF = PyMethodDef{MlName: "fsync", MlMeth: methFastcallKw(os_fsync), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_fsync__doc__}
var OS_CHOWN_METHODDEF = PyMethodDef{MlName: "chown", MlMeth: methFastcallKw(os_chown), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_chown__doc__}
var OS_FCHOWN_METHODDEF = PyMethodDef{MlName: "fchown", MlMeth: methFastcallKw(os_fchown), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_fchown__doc__}
var OS_LCHOWN_METHODDEF = PyMethodDef{MlName: "lchown", MlMeth: methFastcallKw(os_lchown), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_lchown__doc__}
var OS_GETCWD_METHODDEF = PyMethodDef{MlName: "getcwd", MlMeth: methNoargs(os_getcwd), MlFlags: METH_NOARGS, MlDoc: os_getcwd__doc__}
var OS_GETCWDB_METHODDEF = PyMethodDef{MlName: "getcwdb", MlMeth: methNoargs(os_getcwdb), MlFlags: METH_NOARGS, MlDoc: os_getcwdb__doc__}
var OS_LINK_METHODDEF = PyMethodDef{MlName: "link", MlMeth: methFastcallKw(os_link), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_link__doc__}
var OS_LISTDIR_METHODDEF = PyMethodDef{MlName: "listdir", MlMeth: methFastcallKw(os_listdir), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_listdir__doc__}
var OS__PATH_SPLITROOT_EX_METHODDEF = PyMethodDef{MlName: "_path_splitroot_ex", MlMeth: methO(os__path_splitroot_ex), MlFlags: METH_O, MlDoc: os__path_splitroot_ex__doc__}
var OS__PATH_NORMPATH_METHODDEF = PyMethodDef{MlName: "_path_normpath", MlMeth: methFastcallKw(os__path_normpath), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os__path_normpath__doc__}
var OS_MKDIR_METHODDEF = PyMethodDef{MlName: "mkdir", MlMeth: methFastcallKw(os_mkdir), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_mkdir__doc__}
var OS_RENAME_METHODDEF = PyMethodDef{MlName: "rename", MlMeth: methFastcallKw(os_rename), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_rename__doc__}
var OS_REPLACE_METHODDEF = PyMethodDef{MlName: "replace", MlMeth: methFastcallKw(os_replace), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_replace__doc__}
var OS_RMDIR_METHODDEF = PyMethodDef{MlName: "rmdir", MlMeth: methFastcallKw(os_rmdir), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_rmdir__doc__}
var OS_UMASK_METHODDEF = PyMethodDef{MlName: "umask", MlMeth: methO(os_umask), MlFlags: METH_O, MlDoc: os_umask__doc__}
var OS_UNLINK_METHODDEF = PyMethodDef{MlName: "unlink", MlMeth: methFastcallKw(os_unlink), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_unlink__doc__}
var OS_REMOVE_METHODDEF = PyMethodDef{MlName: "remove", MlMeth: methFastcallKw(os_remove), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_remove__doc__}
var OS_UNAME_METHODDEF = PyMethodDef{MlName: "uname", MlMeth: methNoargs(os_uname), MlFlags: METH_NOARGS, MlDoc: os_uname__doc__}
var OS_UTIME_METHODDEF = PyMethodDef{MlName: "utime", MlMeth: methFastcallKw(os_utime), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_utime__doc__}
var OS__FCOPYFILE_METHODDEF = PyMethodDef{MlName: "_fcopyfile", MlMeth: methFastcall(os__fcopyfile), MlFlags: METH_FASTCALL, MlDoc: os__fcopyfile__doc__}
var OS__EXIT_METHODDEF = PyMethodDef{MlName: "_exit", MlMeth: methFastcallKw(os__exit), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os__exit__doc__}
var OS_REGISTER_AT_FORK_METHODDEF = PyMethodDef{MlName: "register_at_fork", MlMeth: methFastcallKw(os_register_at_fork), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_register_at_fork__doc__}
var OS_GETEGID_METHODDEF = PyMethodDef{MlName: "getegid", MlMeth: methNoargs(os_getegid), MlFlags: METH_NOARGS, MlDoc: os_getegid__doc__}
var OS_GETEUID_METHODDEF = PyMethodDef{MlName: "geteuid", MlMeth: methNoargs(os_geteuid), MlFlags: METH_NOARGS, MlDoc: os_geteuid__doc__}
var OS_GETGID_METHODDEF = PyMethodDef{MlName: "getgid", MlMeth: methNoargs(os_getgid), MlFlags: METH_NOARGS, MlDoc: os_getgid__doc__}
var OS_GETPID_METHODDEF = PyMethodDef{MlName: "getpid", MlMeth: methNoargs(os_getpid), MlFlags: METH_NOARGS, MlDoc: os_getpid__doc__}
var OS_GETGROUPS_METHODDEF = PyMethodDef{MlName: "getgroups", MlMeth: methNoargs(os_getgroups), MlFlags: METH_NOARGS, MlDoc: os_getgroups__doc__}
var OS_GETPPID_METHODDEF = PyMethodDef{MlName: "getppid", MlMeth: methNoargs(os_getppid), MlFlags: METH_NOARGS, MlDoc: os_getppid__doc__}
var OS_GETLOGIN_METHODDEF = PyMethodDef{MlName: "getlogin", MlMeth: methNoargs(os_getlogin), MlFlags: METH_NOARGS, MlDoc: os_getlogin__doc__}
var OS_GETUID_METHODDEF = PyMethodDef{MlName: "getuid", MlMeth: methNoargs(os_getuid), MlFlags: METH_NOARGS, MlDoc: os_getuid__doc__}
var OS_KILL_METHODDEF = PyMethodDef{MlName: "kill", MlMeth: methFastcall(os_kill), MlFlags: METH_FASTCALL, MlDoc: os_kill__doc__}
var OS_WAITPID_METHODDEF = PyMethodDef{MlName: "waitpid", MlMeth: methFastcall(os_waitpid), MlFlags: METH_FASTCALL, MlDoc: os_waitpid__doc__}
var OS_READLINK_METHODDEF = PyMethodDef{MlName: "readlink", MlMeth: methFastcallKw(os_readlink), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_readlink__doc__}
var OS_SYMLINK_METHODDEF = PyMethodDef{MlName: "symlink", MlMeth: methFastcallKw(os_symlink), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_symlink__doc__}
var OS_TIMES_METHODDEF = PyMethodDef{MlName: "times", MlMeth: methNoargs(os_times), MlFlags: METH_NOARGS, MlDoc: os_times__doc__}
var OS_OPEN_METHODDEF = PyMethodDef{MlName: "open", MlMeth: methFastcallKw(os_open), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_open__doc__}
var OS_CLOSE_METHODDEF = PyMethodDef{MlName: "close", MlMeth: methFastcallKw(os_close), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_close__doc__}
var OS_CLOSERANGE_METHODDEF = PyMethodDef{MlName: "closerange", MlMeth: methFastcall(os_closerange), MlFlags: METH_FASTCALL, MlDoc: os_closerange__doc__}
var OS_DUP_METHODDEF = PyMethodDef{MlName: "dup", MlMeth: methO(os_dup), MlFlags: METH_O, MlDoc: os_dup__doc__}
var OS_DUP2_METHODDEF = PyMethodDef{MlName: "dup2", MlMeth: methFastcallKw(os_dup2), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_dup2__doc__}
var OS_LSEEK_METHODDEF = PyMethodDef{MlName: "lseek", MlMeth: methFastcall(os_lseek), MlFlags: METH_FASTCALL, MlDoc: os_lseek__doc__}
var OS_PREAD_METHODDEF = PyMethodDef{MlName: "pread", MlMeth: methFastcall(os_pread), MlFlags: METH_FASTCALL, MlDoc: os_pread__doc__}
var OS_READ_METHODDEF = PyMethodDef{MlName: "read", MlMeth: methFastcall(os_read), MlFlags: METH_FASTCALL, MlDoc: os_read__doc__}
var OS_READINTO_METHODDEF = PyMethodDef{MlName: "readinto", MlMeth: methFastcall(os_readinto), MlFlags: METH_FASTCALL, MlDoc: os_readinto__doc__}
var OS_WRITE_METHODDEF = PyMethodDef{MlName: "write", MlMeth: methFastcall(os_write), MlFlags: METH_FASTCALL, MlDoc: os_write__doc__}
var OS_FSTAT_METHODDEF = PyMethodDef{MlName: "fstat", MlMeth: methFastcallKw(os_fstat), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_fstat__doc__}
var OS_ISATTY_METHODDEF = PyMethodDef{MlName: "isatty", MlMeth: methO(os_isatty), MlFlags: METH_O, MlDoc: os_isatty__doc__}
var OS_PIPE_METHODDEF = PyMethodDef{MlName: "pipe", MlMeth: methNoargs(os_pipe), MlFlags: METH_NOARGS, MlDoc: os_pipe__doc__}
var OS_PIPE2_METHODDEF = PyMethodDef{MlName: "pipe2", MlMeth: methO(os_pipe2), MlFlags: METH_O, MlDoc: os_pipe2__doc__}
var OS_FTRUNCATE_METHODDEF = PyMethodDef{MlName: "ftruncate", MlMeth: methFastcall(os_ftruncate), MlFlags: METH_FASTCALL, MlDoc: os_ftruncate__doc__}
var OS_TRUNCATE_METHODDEF = PyMethodDef{MlName: "truncate", MlMeth: methFastcallKw(os_truncate), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_truncate__doc__}
var OS_PUTENV_METHODDEF = PyMethodDef{MlName: "putenv", MlMeth: methFastcall(os_putenv), MlFlags: METH_FASTCALL, MlDoc: os_putenv__doc__}
var OS_UNSETENV_METHODDEF = PyMethodDef{MlName: "unsetenv", MlMeth: methO(os_unsetenv), MlFlags: METH_O, MlDoc: os_unsetenv__doc__}
var OS_STRERROR_METHODDEF = PyMethodDef{MlName: "strerror", MlMeth: methO(os_strerror), MlFlags: METH_O, MlDoc: os_strerror__doc__}
var OS_WCOREDUMP_METHODDEF = PyMethodDef{MlName: "WCOREDUMP", MlMeth: methO(os_WCOREDUMP), MlFlags: METH_O, MlDoc: os_WCOREDUMP__doc__}
var OS_WIFCONTINUED_METHODDEF = PyMethodDef{MlName: "WIFCONTINUED", MlMeth: methFastcallKw(os_WIFCONTINUED), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_WIFCONTINUED__doc__}
var OS_WIFSTOPPED_METHODDEF = PyMethodDef{MlName: "WIFSTOPPED", MlMeth: methFastcallKw(os_WIFSTOPPED), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_WIFSTOPPED__doc__}
var OS_WIFSIGNALED_METHODDEF = PyMethodDef{MlName: "WIFSIGNALED", MlMeth: methFastcallKw(os_WIFSIGNALED), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_WIFSIGNALED__doc__}
var OS_WIFEXITED_METHODDEF = PyMethodDef{MlName: "WIFEXITED", MlMeth: methFastcallKw(os_WIFEXITED), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_WIFEXITED__doc__}
var OS_WEXITSTATUS_METHODDEF = PyMethodDef{MlName: "WEXITSTATUS", MlMeth: methFastcallKw(os_WEXITSTATUS), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_WEXITSTATUS__doc__}
var OS_WTERMSIG_METHODDEF = PyMethodDef{MlName: "WTERMSIG", MlMeth: methFastcallKw(os_WTERMSIG), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_WTERMSIG__doc__}
var OS_WSTOPSIG_METHODDEF = PyMethodDef{MlName: "WSTOPSIG", MlMeth: methFastcallKw(os_WSTOPSIG), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_WSTOPSIG__doc__}
var OS_GETLOADAVG_METHODDEF = PyMethodDef{MlName: "getloadavg", MlMeth: methNoargs(os_getloadavg), MlFlags: METH_NOARGS, MlDoc: os_getloadavg__doc__}
var OS_DEVICE_ENCODING_METHODDEF = PyMethodDef{MlName: "device_encoding", MlMeth: methFastcallKw(os_device_encoding), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_device_encoding__doc__}
var OS_URANDOM_METHODDEF = PyMethodDef{MlName: "urandom", MlMeth: methO(os_urandom), MlFlags: METH_O, MlDoc: os_urandom__doc__}
var OS_GET_TERMINAL_SIZE_METHODDEF = PyMethodDef{MlName: "get_terminal_size", MlMeth: methFastcall(os_get_terminal_size), MlFlags: METH_FASTCALL, MlDoc: os_get_terminal_size__doc__}
var OS_CPU_COUNT_METHODDEF = PyMethodDef{MlName: "cpu_count", MlMeth: methNoargs(os_cpu_count), MlFlags: METH_NOARGS, MlDoc: os_cpu_count__doc__}
var OS_GET_INHERITABLE_METHODDEF = PyMethodDef{MlName: "get_inheritable", MlMeth: methO(os_get_inheritable), MlFlags: METH_O, MlDoc: os_get_inheritable__doc__}
var OS_SET_INHERITABLE_METHODDEF = PyMethodDef{MlName: "set_inheritable", MlMeth: methFastcall(os_set_inheritable), MlFlags: METH_FASTCALL, MlDoc: os_set_inheritable__doc__}
var OS_GET_BLOCKING_METHODDEF = PyMethodDef{MlName: "get_blocking", MlMeth: methO(os_get_blocking), MlFlags: METH_O, MlDoc: os_get_blocking__doc__}
var OS_SET_BLOCKING_METHODDEF = PyMethodDef{MlName: "set_blocking", MlMeth: methFastcall(os_set_blocking), MlFlags: METH_FASTCALL, MlDoc: os_set_blocking__doc__}
var OS_DIRENTRY_IS_SYMLINK_METHODDEF = PyMethodDef{MlName: "is_symlink", MlMeth: methMethod(os_DirEntry_is_symlink), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: os_DirEntry_is_symlink__doc__}
var OS_DIRENTRY_IS_JUNCTION_METHODDEF = PyMethodDef{MlName: "is_junction", MlMeth: methNoargs(os_DirEntry_is_junction), MlFlags: METH_NOARGS, MlDoc: os_DirEntry_is_junction__doc__}
var OS_DIRENTRY_STAT_METHODDEF = PyMethodDef{MlName: "stat", MlMeth: methMethod(os_DirEntry_stat), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: os_DirEntry_stat__doc__}
var OS_DIRENTRY_IS_DIR_METHODDEF = PyMethodDef{MlName: "is_dir", MlMeth: methMethod(os_DirEntry_is_dir), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: os_DirEntry_is_dir__doc__}
var OS_DIRENTRY_IS_FILE_METHODDEF = PyMethodDef{MlName: "is_file", MlMeth: methMethod(os_DirEntry_is_file), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: os_DirEntry_is_file__doc__}
var OS_DIRENTRY_INODE_METHODDEF = PyMethodDef{MlName: "inode", MlMeth: methNoargs(os_DirEntry_inode), MlFlags: METH_NOARGS, MlDoc: os_DirEntry_inode__doc__}
var OS_DIRENTRY___FSPATH___METHODDEF = PyMethodDef{MlName: "__fspath__", MlMeth: methNoargs(os_DirEntry___fspath__), MlFlags: METH_NOARGS, MlDoc: os_DirEntry___fspath____doc__}
var OS_SCANDIR_METHODDEF = PyMethodDef{MlName: "scandir", MlMeth: methFastcallKw(os_scandir), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_scandir__doc__}
var OS_FSPATH_METHODDEF = PyMethodDef{MlName: "fspath", MlMeth: methFastcallKw(os_fspath), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_fspath__doc__}
var OS_WAITSTATUS_TO_EXITCODE_METHODDEF = PyMethodDef{MlName: "waitstatus_to_exitcode", MlMeth: methFastcallKw(os_waitstatus_to_exitcode), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_waitstatus_to_exitcode__doc__}
var OS__INPUTHOOK_METHODDEF = PyMethodDef{MlName: "_inputhook", MlMeth: methNoargs(os__inputhook), MlFlags: METH_NOARGS, MlDoc: os__inputhook__doc__}
var OS__IS_INPUTHOOK_INSTALLED_METHODDEF = PyMethodDef{MlName: "_is_inputhook_installed", MlMeth: methNoargs(os__is_inputhook_installed), MlFlags: METH_NOARGS, MlDoc: os__is_inputhook_installed__doc__}
var OS__CREATE_ENVIRON_METHODDEF = PyMethodDef{MlName: "_create_environ", MlMeth: methNoargs(os__create_environ), MlFlags: METH_NOARGS, MlDoc: os__create_environ__doc__}

var DirEntry_methods = []PyMethodDef{
	OS_DIRENTRY_IS_DIR_METHODDEF,
	OS_DIRENTRY_IS_FILE_METHODDEF,
	OS_DIRENTRY_IS_SYMLINK_METHODDEF,
	OS_DIRENTRY_IS_JUNCTION_METHODDEF,
	OS_DIRENTRY_STAT_METHODDEF,
	OS_DIRENTRY_INODE_METHODDEF,
	OS_DIRENTRY___FSPATH___METHODDEF,
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias),
		MlFlags: METH_O | METH_CLASS, MlDoc: "DirEntry is generic over the type of the path (str or bytes)"},
}

/* POSIX */

// join_path_filename returns path_narrow joined with filename by a
// separator ("." for a nil path_narrow).
func join_path_filename(path_narrow *string, filename string) string {
	var path string

	if path_narrow == nil { /* Default arg: "." */
		path = "."
	} else {
		path = *path_narrow
	}

	// orochi: C allocates the result and copies; Go concatenates.
	if len(path) > 0 && path[len(path)-1] != '/' {
		path += "/"
	}
	return path + filename
}

// DirEntry_from_posix_info returns a new DirEntry of the entry name of
// the directory path, or NULL with an exception.
func DirEntry_from_posix_info(ts *ThreadState, module Value, path *path_t, name string, d_ino uint64, d_type uint8) Value {
	var entry *DirEntry
	var joined_path string
	has_joined_path := false

	DirEntryType := get_posix_state(ts, module).DirEntryType
	entry = &DirEntry{Object: Object{ObType: asType(DirEntryType)}} // PyObject_New(DirEntry, DirEntryType)
	entry.name = NULL
	entry.path = NULL
	entry.stat = NULL
	entry.lstat = NULL

	if path.is_fd {
		entry.dir_fd = path.fd
	} else {
		entry.dir_fd = DEFAULT_DIR_FD
		joined_path = join_path_filename(path.narrow, name)
		has_joined_path = true
	}

	if path.narrow == nil || !PyBytes_Check(path.object) {
		entry.name = PyUnicode_DecodeFSDefaultAndSize(ts, name)
		if has_joined_path {
			entry.path = PyUnicode_DecodeFSDefault(ts, joined_path)
		}
	} else {
		entry.name = PyBytes_FromStringAndSize(name)
		if has_joined_path {
			entry.path = PyBytes_FromString(joined_path)
		}
	}
	if entry.name.IsNULL() {
		goto error
	}

	if path.is_fd {
		entry.path = entry.name
	} else if entry.path.IsNULL() {
		goto error
	}

	entry.d_type = d_type // HAVE_DIRENT_D_TYPE
	entry.d_ino = d_ino

	return valueOf(entry)

error:
	return NULL
}

// ScandirIterator is the iterator os.scandir returns.
type ScandirIterator struct {
	Object
	path path_t
	/* POSIX */
	dirp *posix_DIR
	fd   int // HAVE_FDOPENDIR
	// Sharing the iterator between threads is subject to race conditions:
	// which entries each thread receives is unspecified.  It must not
	// corrupt the iterator or crash.  Since we don't want close() to be
	// held up by a blocking directory read, we set the 'closed' flag if
	// there are reads in progress.
	read_mutex PyMutex
	closed     atomic.Bool
}

// ScandirIterator_CAST is C's ScandirIterator_CAST.
func ScandirIterator_CAST(op Value) *ScandirIterator { return cast[ScandirIterator](op.O) }

// ScandirIterator_Type is posix.ScandirIterator (C's
// ScandirIteratorType_spec). orochi: a static type (see the header).
var ScandirIterator_Type TypeObject

/* POSIX */

// ScandirIterator_is_closed reports whether the iterator's directory is
// closed.
func ScandirIterator_is_closed(iterator *ScandirIterator) bool {
	return iterator.closed.Load()
}

// ScandirIterator_closedir closes the iterator's directory, if it is
// open, or leaves that to the thread that is reading it.
func ScandirIterator_closedir(ts *ThreadState, iterator *ScandirIterator) {
	var dirp *posix_DIR

	iterator.closed.Store(true)
	if PyMutex_LockFast(&iterator.read_mutex) {
		// no reads in progress, we can close dirp
		dirp = iterator.dirp
		iterator.dirp = nil
		PyMutex_Unlock(&iterator.read_mutex)
	}

	if dirp != nil {
		_save := PyEval_SaveThread(ts)
		if iterator.path.is_fd { // HAVE_FDOPENDIR
			rewinddir(dirp)
		}
		closedir(ts, dirp)
		PyEval_RestoreThread(_save)
		finalizerRelease(valueOf(iterator), ScandirIterator_finalize)
	}
}

// ScandirIterator_release closes the directory of iterator without the GIL,
// unless a thread reads it, which closes it then (runtime_end.go).
func ScandirIterator_release(iterator *ScandirIterator) {
	if PyMutex_LockFast(&iterator.read_mutex) {
		dirp := iterator.dirp
		iterator.dirp = nil
		PyMutex_Unlock(&iterator.read_mutex)
		if dirp != nil {
			dirp.close()
		}
	}
}

// ScandirIterator_iternext returns the next DirEntry, or NULL at the end
// (closing the directory) or with an exception.
func ScandirIterator_iternext(ts *ThreadState, op Value) Value {
	iterator := ScandirIterator_CAST(op)
	var direntp *posix_dirent
	var name_len int
	var is_dot bool
	found := false
	err := 0

	PyMutex_Lock(ts, &iterator.read_mutex)
	/* Happens if the iterator is iterated twice, or closed explicitly */
	for iterator.dirp != nil && !iterator.closed.Load() {
		_save := PyEval_SaveThread(ts)
		ts.errno = 0
		direntp = readdir(ts, iterator.dirp)
		if direntp == nil {
			err = ts.errno
		}
		restore_or(_save, func() {
			PyMutex_Unlock(&iterator.read_mutex)
			if iterator.closed.Load() {
				ScandirIterator_release(iterator)
			}
		})

		if direntp == nil {
			break
		}

		/* Skip over . and .. */
		name_len = len(direntp.d_name) // NAMLEN(direntp)
		is_dot = direntp.d_name[0] == '.' &&
			(name_len == 1 || (direntp.d_name[1] == '.' && name_len == 2))
		if !is_dot {
			// orochi: direntp is a copy already, so there is no namebuf.
			found = true
			break
		}

		/* Loop till we get a non-dot directory or finish iterating */
	}
	PyMutex_Unlock(&iterator.read_mutex)

	if found && ScandirIterator_is_closed(iterator) {
		ScandirIterator_closedir(ts, iterator) // deferred close
	}

	if found {
		module := NULL // PyType_GetModule(Py_TYPE(iterator)): see DirEntry_get_lstat
		entry := DirEntry_from_posix_info(ts, module,
			&iterator.path, direntp.d_name,
			direntp.d_ino,
			direntp.d_type, // HAVE_DIRENT_D_TYPE
		)
		if !entry.IsNULL() {
			return entry
		}
	} else if err != 0 {
		ts.errno = err
		path_error(ts, &iterator.path)
	}

	/* Error or no more files */
	ScandirIterator_closedir(ts, iterator)
	return NULL
}

// ScandirIterator_close is ScandirIterator.close.
func ScandirIterator_close(ts *ThreadState, op Value) Value {
	self := ScandirIterator_CAST(op)
	ScandirIterator_closedir(ts, self)
	return Py_None
}

// ScandirIterator_enter is ScandirIterator.__enter__.
func ScandirIterator_enter(ts *ThreadState, self Value) Value {
	return self
}

// ScandirIterator_exit is ScandirIterator.__exit__.
func ScandirIterator_exit(ts *ThreadState, op Value, args *TupleObject) Value {
	self := ScandirIterator_CAST(op)
	ScandirIterator_closedir(ts, self)
	return Py_None
}

// ScandirIterator_finalize is the tp_finalize of ScandirIterator: it closes
// the directory, with a ResourceWarning when it was open.
func ScandirIterator_finalize(ts *ThreadState, op Value) {
	iterator := ScandirIterator_CAST(op)
	/* Save the current exception, if any. */
	exc := PyErr_GetRaisedException(ts)

	was_closed := ScandirIterator_is_closed(iterator)

	ScandirIterator_closedir(ts, iterator)

	if !was_closed {
		if PyErr_ResourceWarning(ts, op, 1,
			"unclosed scandir iterator %R", op) != 0 {
			/* Spurious errors can appear at shutdown */
			if PyErr_ExceptionMatches(ts, PyExc_Warning) {
				PyErr_FormatUnraisable(ts, "Exception ignored while finalizing "+
					"scandir iterator %R", op)
			}
		}
	}

	path_cleanup(&iterator.path)

	/* Restore the saved exception. */
	PyErr_SetRaisedException(ts, exc)
}

var ScandirIterator_methods = []PyMethodDef{
	{MlName: "__enter__", MlMeth: methNoargs(ScandirIterator_enter), MlFlags: METH_NOARGS},
	{MlName: "__exit__", MlMeth: methVarargs(ScandirIterator_exit), MlFlags: METH_VARARGS},
	{MlName: "close", MlMeth: methNoargs(ScandirIterator_close), MlFlags: METH_NOARGS},
}

// os_scandir_impl is os.scandir.
func os_scandir_impl(ts *ThreadState, module Value, path *path_t) Value {
	var iterator *ScandirIterator
	/* POSIX */
	var path_str string
	fd := -1 // HAVE_FDOPENDIR

	auditPath := path.object
	if auditPath.IsNULL() {
		auditPath = Py_None
	}
	if PySys_Audit(ts, "os.scandir", auditPath) < 0 {
		return NULL
	}

	ScandirIteratorType := get_posix_state(ts, module).ScandirIteratorType
	iterator = &ScandirIterator{Object: Object{ObType: asType(ScandirIteratorType)}} // PyObject_New(ScandirIterator, ScandirIteratorType)

	iterator.closed.Store(true)
	iterator.dirp = nil

	/* Move the ownership to iterator->path */
	iterator.path = *path
	*path = path_t{}

	/* POSIX */
	ts.errno = 0
	if iterator.path.is_fd { // HAVE_FDOPENDIR
		// HAVE_FDOPENDIR_RUNTIME
		/* closedir() closes the FD, so we duplicate it */
		fd = sandboxDupFd(ts, iterator.path.fd) // orochi: _Py_dup (sandbox_fds.go)
		if fd == -1 {
			goto error
		}

		_save := PyEval_SaveThread(ts)
		iterator.dirp = fdopendir(ts, fd)
		restore_or(_save, func() { ScandirIterator_release(iterator) })
	} else {
		if iterator.path.narrow != nil {
			path_str = *iterator.path.narrow
		} else {
			path_str = "."
		}

		_save := PyEval_SaveThread(ts)
		iterator.dirp = opendir(ts, path_str)
		restore_or(_save, func() { ScandirIterator_release(iterator) })
		if iterator.dirp == nil && collectDescriptors(ts) { // orochi: dropped_files.go
			iterator.dirp = opendir(ts, path_str)
		}
	}

	if iterator.dirp == nil {
		path_error(ts, &iterator.path)
		if fd != -1 { // HAVE_FDOPENDIR
			_save := PyEval_SaveThread(ts)
			unix.Close(fd)
			PyEval_RestoreThread(_save)
		}
		goto error
	}

	// orochi: the iterator has a finalizer from here on (PyObject_New).
	finalizerAllocated(ts, asType(ScandirIteratorType), valueOf(iterator))

	iterator.closed.Store(false)

	return valueOf(iterator)

error:
	return NULL
}

// Return the file system path representation of the object.
//
// If the object is str or bytes, then allow it to pass through with
// an incremented refcount. If the object defines __fspath__(), then
// return the result of that method. All other types raise a TypeError.
// orochi: PyOS_FSPath is in unicode_codecs.go.

// os_fspath_impl is os.fspath.
func os_fspath_impl(ts *ThreadState, module Value, path Value) Value {
	return PyOS_FSPath(ts, path)
}

/* Only check if WIFEXITED is available: expect that it comes
   with WEXITSTATUS, WIFSIGNALED, etc.

   os.waitstatus_to_exitcode() is implemented in C and not in Python, so
   subprocess can safely call it during late Python finalization without
   risking that used os attributes were set to None by finalize_modules(). */

// os_waitstatus_to_exitcode_impl is os.waitstatus_to_exitcode.
func os_waitstatus_to_exitcode_impl(ts *ThreadState, module Value, status_obj Value) Value {
	status := PyLong_AsInt(ts, status_obj)
	if status == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	wait_status := status // WAIT_STATUS_INT(wait_status) = status
	var exitcode int
	if WIFEXITED(wait_status) != 0 {
		exitcode = WEXITSTATUS(wait_status)
		/* Sanity check to provide warranty on the function behavior.
		   It should not occur in practice */
		if exitcode < 0 {
			PyErr_Format(ts, PyExc_ValueError, "invalid WEXITSTATUS: %i", exitcode)
			return NULL
		}
	} else if WIFSIGNALED(wait_status) != 0 {
		signum := WTERMSIG(wait_status)
		/* Sanity check to provide warranty on the function behavior.
		   It should not occurs in practice */
		if signum <= 0 {
			PyErr_Format(ts, PyExc_ValueError, "invalid WTERMSIG: %i", signum)
			return NULL
		}
		exitcode = -signum
	} else if WIFSTOPPED(wait_status) != 0 {
		/* Status only received if the process is being traced
		   or if waitpid() was called with WUNTRACED option. */
		signum := WSTOPSIG(wait_status)
		PyErr_Format(ts, PyExc_ValueError,
			"process stopped by delivery of signal %i",
			signum)
		return NULL
	} else {
		PyErr_Format(ts, PyExc_ValueError, "invalid wait status: %i", status)
		return NULL
	}
	return PyLong_FromLong(int64(exitcode))
}

// os__inputhook_impl is os._inputhook(): it calls PyOS_InputHook
// (myreadline.go), when it is set, without the GIL, and returns its result.
func os__inputhook_impl(ts *ThreadState, module Value) Value {
	result := 0
	if PyOS_InputHook != nil {
		_save := PyEval_SaveThread(ts)
		result = PyOS_InputHook()
		PyEval_RestoreThread(_save)
	}
	return PyLong_FromLong(int64(result))
}

// os__is_inputhook_installed_impl is os._is_inputhook_installed(): whether
// PyOS_InputHook is set.
func os__is_inputhook_installed_impl(ts *ThreadState, module Value) Value {
	return PyBool_FromLong(PyOS_InputHook != nil)
}

// os__create_environ_impl is os._create_environ.
func os__create_environ_impl(ts *ThreadState, module Value) Value {
	return convertenviron(ts)
}

// ifdef returns def where the C preprocessor keeps the METHODDEF of a
// function (defined is its HAVE_* macro), and otherwise the empty
// definition that the METHODDEF of a function the platform lacks expands
// to, which posix_methods_of leaves out.
func ifdef(defined bool, def PyMethodDef) PyMethodDef {
	if !defined {
		return PyMethodDef{}
	}
	return def
}

// posix_methods_of returns defs without the empty definitions.
func posix_methods_of(defs ...PyMethodDef) posix_method_list {
	methods := defs[:0]
	for _, def := range defs {
		if def.MlName != "" {
			methods = append(methods, def)
		}
	}
	return methods
}

type posix_method_list []PyMethodDef

// with returns the list with the methods of the module's other files.
func (methods posix_method_list) with(files ...[]PyMethodDef) []PyMethodDef {
	for _, defs := range files {
		methods = append(methods, defs...)
	}
	return methods
}

const os_openpty__doc__ = "openpty($module, /)\n" +
	"--\n" +
	"\n" +
	"Open a pseudo-terminal.\n" +
	"\n" +
	"Return a tuple of (master_fd, slave_fd) containing open file descriptors\n" +
	"for both the master and slave ends."

// os_openpty_impl is the implementation of os.openpty (HAVE_OPENPTY,
// which the platform files define). orochi: the pair itself is the
// platform's posixOpenpty; the fds are made non-inheritable here as
// everywhere.
func os_openpty_impl(ts *ThreadState, module Value) Value {
	masterFd, slaveFd, errno := posixOpenpty()
	if errno != 0 {
		ts.errno = errno
		return posix_error(ts)
	}

	if _Py_set_inheritable(ts, masterFd, 0, nil) < 0 {
		unix.Close(masterFd)
		unix.Close(slaveFd)
		return NULL
	}
	if _Py_set_inheritable(ts, slaveFd, 0, nil) < 0 {
		unix.Close(masterFd)
		unix.Close(slaveFd)
		return NULL
	}

	// Py_BuildValue("(ii)", master_fd, slave_fd)
	v := PyTuple_New(2).value()
	if v.IsNULL() {
		unix.Close(masterFd)
		unix.Close(slaveFd)
		return NULL
	}
	asTuple(v).ObItem[0] = PyLong_FromLong(int64(masterFd))
	asTuple(v).ObItem[1] = PyLong_FromLong(int64(slaveFd))
	// orochi: the code's descriptors (sandbox_fds.go).
	sandboxFdAdd(ts, masterFd)
	sandboxFdAdd(ts, slaveFd)
	return v
}

// os_openpty is the clinic wrapper of os.openpty (METH_NOARGS).
func os_openpty(ts *ThreadState, module Value) Value {
	return os_openpty_impl(ts, module)
}

var OS_OPENPTY_METHODDEF = PyMethodDef{MlName: "openpty", MlMeth: methNoargs(os_openpty), MlFlags: METH_NOARGS, MlDoc: os_openpty__doc__}

// posix_methods are the functions of the module, in C's order (the ones
// left out are listed in the header). The definition of a function that
// only the other platform has is empty.
var posix_methods = posix_methods_of(
	OS_STAT_METHODDEF,
	ifdef(HAVE_STATX, OS_STATX_METHODDEF),
	OS_ACCESS_METHODDEF,
	OS_CHDIR_METHODDEF,
	OS_CHFLAGS_METHODDEF,
	OS_CHMOD_METHODDEF,
	OS_FCHMOD_METHODDEF,
	ifdef(HAVE_LCHMOD, OS_LCHMOD_METHODDEF),
	OS_CHOWN_METHODDEF,
	OS_FCHOWN_METHODDEF,
	OS_LCHOWN_METHODDEF,
	OS_LCHFLAGS_METHODDEF,
	OS_CHROOT_METHODDEF,
	OS_GETCWD_METHODDEF,
	OS_GETCWDB_METHODDEF,
	OS_LINK_METHODDEF,
	OS_LISTDIR_METHODDEF,
	OS_LSTAT_METHODDEF,
	OS_MKDIR_METHODDEF,
	OS_READLINK_METHODDEF,
	OS_COPY_FILE_RANGE_METHODDEF,
	OS_SPLICE_METHODDEF,
	OS_RENAME_METHODDEF,
	OS_REPLACE_METHODDEF,
	OS_RMDIR_METHODDEF,
	OS_SYMLINK_METHODDEF,
	OS_SYSTEM_METHODDEF,
	OS_UMASK_METHODDEF,
	OS_UNAME_METHODDEF,
	OS_UNLINK_METHODDEF,
	OS_REMOVE_METHODDEF,
	OS_UTIME_METHODDEF,
	OS_TIMES_METHODDEF,
	OS__EXIT_METHODDEF,
	ifdef(__APPLE__, OS__FCOPYFILE_METHODDEF),
	OS_EXECV_METHODDEF,
	OS_EXECVE_METHODDEF,
	OS_REGISTER_AT_FORK_METHODDEF,
	ifdef(HAVE_OPENPTY, OS_OPENPTY_METHODDEF),
	OS_GETEGID_METHODDEF,
	OS_GETEUID_METHODDEF,
	OS_GETGID_METHODDEF,
	OS_GETGROUPS_METHODDEF,
	OS_GETPID_METHODDEF,
	OS_GETPPID_METHODDEF,
	OS_GETUID_METHODDEF,
	ifdef(HAVE_GETLOGIN, OS_GETLOGIN_METHODDEF),
	OS_KILL_METHODDEF,
	OS_SETREUID_METHODDEF,
	OS_SETREGID_METHODDEF,
	OS_SETGROUPS_METHODDEF,
	OS_WAIT_METHODDEF,
	OS_WAIT3_METHODDEF,
	OS_WAIT4_METHODDEF,
	OS_WAITID_METHODDEF,
	OS_WAITPID_METHODDEF,
	OS_OPEN_METHODDEF,
	OS_CLOSE_METHODDEF,
	OS_CLOSERANGE_METHODDEF,
	OS_DEVICE_ENCODING_METHODDEF,
	OS_DUP_METHODDEF,
	OS_DUP2_METHODDEF,
	OS_LOCKF_METHODDEF,
	OS_LSEEK_METHODDEF,
	OS_READ_METHODDEF,
	OS_READINTO_METHODDEF,
	OS_READV_METHODDEF,
	OS_PREAD_METHODDEF,
	OS_PREADV_METHODDEF,
	OS_WRITE_METHODDEF,
	OS_WRITEV_METHODDEF,
	OS_PWRITE_METHODDEF,
	OS_PWRITEV_METHODDEF,
	OS_SENDFILE_METHODDEF,
	OS_FSTAT_METHODDEF,
	OS_ISATTY_METHODDEF,
	OS_PIPE_METHODDEF,
	ifdef(HAVE_PIPE2, OS_PIPE2_METHODDEF),
	OS_MKFIFO_METHODDEF,
	OS_MKNOD_METHODDEF,
	OS_MAJOR_METHODDEF,
	OS_MINOR_METHODDEF,
	OS_MAKEDEV_METHODDEF,
	OS_FTRUNCATE_METHODDEF,
	OS_TRUNCATE_METHODDEF,
	OS_POSIX_FALLOCATE_METHODDEF,
	OS_POSIX_FADVISE_METHODDEF,
	OS_PUTENV_METHODDEF,
	OS_UNSETENV_METHODDEF,
	ifdef(HAVE_CLEARENV, OS__CLEARENV_METHODDEF),
	OS_STRERROR_METHODDEF,
	OS_FCHDIR_METHODDEF,
	OS_FSYNC_METHODDEF,
	OS_SYNC_METHODDEF,
	OS_FDATASYNC_METHODDEF,
	OS_WCOREDUMP_METHODDEF,
	OS_WIFCONTINUED_METHODDEF,
	OS_WIFSTOPPED_METHODDEF,
	OS_WIFSIGNALED_METHODDEF,
	OS_WIFEXITED_METHODDEF,
	OS_WEXITSTATUS_METHODDEF,
	OS_WTERMSIG_METHODDEF,
	OS_WSTOPSIG_METHODDEF,
	OS_FSTATVFS_METHODDEF,
	OS_STATVFS_METHODDEF,
	OS_CONFSTR_METHODDEF,
	OS_SYSCONF_METHODDEF,
	OS_FPATHCONF_METHODDEF,
	OS_PATHCONF_METHODDEF,
	OS__PATH_SPLITROOT_EX_METHODDEF,
	OS__PATH_NORMPATH_METHODDEF,
	OS_GETLOADAVG_METHODDEF,
	OS_URANDOM_METHODDEF,
	OS_GETXATTR_METHODDEF,
	OS_SETXATTR_METHODDEF,
	OS_REMOVEXATTR_METHODDEF,
	OS_LISTXATTR_METHODDEF,
	OS_GET_TERMINAL_SIZE_METHODDEF,
	OS_CPU_COUNT_METHODDEF,
	OS_GET_INHERITABLE_METHODDEF,
	OS_SET_INHERITABLE_METHODDEF,
	OS_GET_BLOCKING_METHODDEF,
	OS_SET_BLOCKING_METHODDEF,
	OS_SCANDIR_METHODDEF,
	OS_FSPATH_METHODDEF,
	OS_GETRANDOM_METHODDEF,
	OS_MEMFD_CREATE_METHODDEF,
	OS_EVENTFD_METHODDEF,
	OS_EVENTFD_READ_METHODDEF,
	OS_EVENTFD_WRITE_METHODDEF,
	OS_WAITSTATUS_TO_EXITCODE_METHODDEF,
	OS_TIMERFD_CREATE_METHODDEF,
	OS_TIMERFD_SETTIME_METHODDEF,
	OS_TIMERFD_SETTIME_NS_METHODDEF,
	OS_TIMERFD_GETTIME_METHODDEF,
	OS_TIMERFD_GETTIME_NS_METHODDEF,
	OS__INPUTHOOK_METHODDEF,
	OS__IS_INPUTHOOK_INSTALLED_METHODDEF,
	OS__CREATE_ENVIRON_METHODDEF,
).with(posix_process_methods, posix_tty_methods, posix_spawn_methods, posix_platform_methods)

// posix_int_constant is a constant of all_ins.
type posix_int_constant struct {
	name  string
	value int64
}

// all_ins adds the platform's constants to the module m. orochi: C
// adds each constant whose macro the platform's headers define
// (#ifdef); all_ins_constants (posixmodule_darwin.go,
// posixmodule_linux.go) are those of each platform, in C's order.
func all_ins(ts *ThreadState, m Value) int {
	for _, c := range all_ins_constants {
		if PyModule_AddIntConstant(ts, m, c.name, c.value) != 0 {
			return -1
		}
	}
	return 0
}

// have_function is an entry of have_functions. orochi: the probes of
// HAVE_*_RUNTIME are left out: they check the version of macOS that a
// binary built for older ones runs on, and Go's minimum macOS has all
// these functions.
type have_function struct {
	label string
}

// provide list of locally available functions
// so os.py can populate support_* lists
// orochi: have_functions (posixmodule_darwin.go, posixmodule_linux.go)
// lists the HAVE_* names of the platform that CPython lists, without
// those of the functions left out (see the header).

// posixmodule_exec initializes the module m.
func posixmodule_exec(ts *ThreadState, m Value) int {
	// orochi: the state is one per interpreter (see the header): the
	// first posixmodule_exec of an interpreter makes it and its types,
	// and a later one adds the same types to its module.
	state := get_posix_state(ts, m)
	new_state := state == nil
	if new_state {
		state = &_posixstate{}
	}

	/* Initialize environ dictionary */
	if PyModule_Add(ts, m, "environ", convertenviron(ts)) != 0 {
		return -1
	}

	if all_ins(ts, m) != 0 {
		return -1
	}

	// setup_confname_tables
	if setup_confname_table(ts, posix_constants_pathconf, "pathconf_names", m) != 0 {
		return -1
	}
	if setup_confname_table(ts, confstr_names(), "confstr_names", m) != 0 {
		return -1
	}
	if setup_confname_table(ts, posix_constants_sysconf, "sysconf_names", m) != 0 {
		return -1
	}

	if PyModule_AddObjectRef(ts, m, "error", typeValue(PyExc_OSError)) < 0 {
		return -1
	}

	// HAVE_WAITID
	// orochi: the name of waitid_result_desc is set where it is defined.
	if new_state {
		state.WaitidResultType = typeValueOrNULL(PyStructSequence_NewType(ts, &waitid_result_desc))
	}
	if PyModule_AddObjectRef(ts, m, "waitid_result", state.WaitidResultType) < 0 {
		return -1
	}

	// orochi: the name of stat_result_desc and its unnamed fields are set
	// where it is defined.
	if new_state {
		state.StatResultType = typeValueOrNULL(PyStructSequence_NewType(ts, &stat_result_desc))
	}
	if PyModule_AddObjectRef(ts, m, "stat_result", state.StatResultType) < 0 {
		return -1
	}
	if new_state {
		state.statresult_new_orig = asType(state.StatResultType).TpNew
		asType(state.StatResultType).TpNew = statresult_new
	}

	// orochi: the name of statvfs_result_desc is set where it is defined.
	if new_state {
		state.StatVFSResultType = typeValueOrNULL(PyStructSequence_NewType(ts, &statvfs_result_desc))
	}
	if PyModule_AddObjectRef(ts, m, "statvfs_result", state.StatVFSResultType) < 0 {
		return -1
	}

	if posix_add_statx(ts, m, state, new_state) < 0 {
		return -1
	}

	/* initialize sched_param_info */
	if posix_add_sched_param(ts, m, state, new_state) < 0 {
		return -1
	}

	// orochi: the modes of the spawn functions, which os.py takes from here.
	if posix_add_spawn(ts, m) < 0 {
		return -1
	}

	/* initialize TerminalSize_info */
	if new_state {
		state.TerminalSizeType = typeValueOrNULL(PyStructSequence_NewType(ts, &TerminalSize_desc))
	}
	if PyModule_AddObjectRef(ts, m, "terminal_size", state.TerminalSizeType) < 0 {
		return -1
	}

	/* initialize scandir types */
	// orochi: static types (see the header).
	state.ScandirIteratorType = typeValue(&ScandirIterator_Type)

	state.DirEntryType = typeValue(&DirEntry_Type)
	if PyModule_AddObjectRef(ts, m, "DirEntry", state.DirEntryType) < 0 {
		return -1
	}

	// orochi: the name of times_result_desc is set where it is defined.
	if new_state {
		state.TimesResultType = typeValueOrNULL(PyStructSequence_NewType(ts, &times_result_desc))
	}
	if PyModule_AddObjectRef(ts, m, "times_result", state.TimesResultType) < 0 {
		return -1
	}

	if new_state {
		state.UnameResultType = typeValueOrNULL(PyStructSequence_NewType(ts, &uname_result_desc))
	}
	if PyModule_AddObjectRef(ts, m, "uname_result", state.UnameResultType) < 0 {
		return -1
	}

	if new_state {
		if state.billion = PyLong_FromLong(1000000000); state.billion.IsNULL() {
			return -1
		}
		st_mode := PyUnicode_InternFromString(ts, "st_mode")
		if st_mode == nil {
			return -1
		}
		state.st_mode = st_mode.value()
	}

	/*
	 * provide list of locally available functions
	 * so os.py can populate support_* lists
	 */
	list := PyList_New(0).value()
	for _, trace := range have_functions {
		if ts.interp.sandbox != nil && sandbox_at_functions[trace.label] {
			// orochi: an interpreter with a sandbox has no *at
			// functions (sandbox.go), so os.supports_dir_fd holds only
			// lstat, which os.py adds for HAVE_LSTAT, and on linux
			// statx, which it adds where the function exists.
			continue
		}
		unicode := PyUnicode_DecodeASCII(ts, trace.label, cstring{})
		if unicode.IsNULL() {
			return -1
		}
		if PyList_Append(ts, list, unicode) != 0 {
			return -1
		}
	}

	if new_state {
		if _Py_GetTicksPerSecond(&state.ticks_per_second) < 0 {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"cannot read ticks_per_second")
			return -1
		}
		// assert(state->ticks_per_second >= 1)

		set_posix_state(ts, state)
	}

	return PyModule_Add(ts, m, "_have_functions", list)
}

// typeValueOrNULL returns the Value of t, or NULL for nil (a failed
// PyStructSequence_NewType).
func typeValueOrNULL(t *TypeObject) Value {
	if t == nil {
		return NULL
	}
	return typeValue(t)
}

// posixmodule is the definition of the module (C's posixmodule, with
// posixmodile_slots). orochi: the state is not the module's (see the
// header), so m_size, m_traverse, m_clear and m_free are left out.
var posixmodule = PyModuleDef{
	MName:    MODNAME,
	MDoc:     posix__doc__,
	MMethods: posix_methods,
	MExec:    posixmodule_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_posix makes the module (C's INITFUNC).
func PyInit_posix(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &posixmodule)
}

func init() {
	startNameTables = append(startNameTables, func(name func(string)) {
		for _, def := range []*PyModuleDef{&posixmodule, &_PyIO_Module} {
			def.functionNames(name)
		}
		for _, c := range all_ins_constants {
			name(c.name)
		}
	})

	// DirEntryType_slots and DirEntryType_spec.
	DirEntry_Type = TypeObject{
		TpName:      MODNAME + ".DirEntry",
		specSlots:   true,
		TpBasicsize: 72, // sizeof(DirEntry)
		TpRepr:      DirEntry_repr,
		TpMethods:   DirEntry_methods,
		TpMembers:   DirEntry_members,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		layout:      layoutOf[DirEntry](0),
	}
	registerStaticType(&DirEntry_Type)

	// ScandirIteratorType_slots and ScandirIteratorType_spec.
	ScandirIterator_Type = TypeObject{
		TpName:      MODNAME + ".ScandirIterator",
		specSlots:   true,
		TpBasicsize: 128, // sizeof(ScandirIterator)
		TpIter:      PyObject_SelfIter,
		TpIternext:  ScandirIterator_iternext,
		TpMethods:   ScandirIterator_methods,
		TpFinalize:  ScandirIterator_finalize,
		// bpo-40549: Py_TPFLAGS_BASETYPE should not be used, since
		// PyType_GetModule(Py_TYPE(self)) doesn't work on a subclass instance.
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_FINALIZE |
			Py_TPFLAGS_DISALLOW_INSTANTIATION,
		layout: layoutOf[ScandirIterator](0),
	}
	registerStaticType(&ScandirIterator_Type)
	registerFinalizerKind(ScandirIterator_finalize, finOther)
	registerFinalizerIdle(ScandirIterator_finalize, func(ts *ThreadState, o *Object) bool {
		return ScandirIterator_is_closed(cast[ScandirIterator](o)) || resourceWarningsIgnored(ts)
	})

	PyImport_AppendInittab(MODNAME, PyInit_posix)
}

/* --- The documentation (Modules/clinic/posixmodule.c.h) ------------ */

const os_stat__doc__ = "stat($module, /, path, *, dir_fd=None, follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Perform a stat system call on the given path.\n" +
	"\n" +
	"  path\n" +
	"    Path to be examined; can be string, bytes, a path-like object or\n" +
	"    open-file-descriptor int.\n" +
	"  dir_fd\n" +
	"    If not None, it should be a file descriptor open to a directory,\n" +
	"    and path should be a relative string; path will then be relative to\n" +
	"    that directory.\n" +
	"  follow_symlinks\n" +
	"    If False, and the last element of the path is a symbolic link,\n" +
	"    stat will examine the symbolic link itself instead of the file\n" +
	"    the link points to.\n" +
	"\n" +
	"dir_fd and follow_symlinks may not be implemented\n" +
	"  on your platform.  If they are unavailable, using them will raise a\n" +
	"  NotImplementedError.\n" +
	"\n" +
	"It's an error to use dir_fd or follow_symlinks when specifying path as\n" +
	"  an open file descriptor."

const os_lstat__doc__ = "lstat($module, /, path, *, dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Perform a stat system call on the given path, without following symbolic links.\n" +
	"\n" +
	"Like stat(), but do not follow symbolic links.\n" +
	"Equivalent to stat(path, follow_symlinks=False)."

const os_access__doc__ = "access($module, /, path, mode, *, dir_fd=None, effective_ids=False,\n" +
	"       follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Use the real uid/gid to test for access to a path.\n" +
	"\n" +
	"  path\n" +
	"    Path to be tested; can be string, bytes, or a path-like object.\n" +
	"  mode\n" +
	"    Operating-system mode bitfield.  Can be F_OK to test existence,\n" +
	"    or the inclusive-OR of R_OK, W_OK, and X_OK.\n" +
	"  dir_fd\n" +
	"    If not None, it should be a file descriptor open to a directory,\n" +
	"    and path should be relative; path will then be relative to that\n" +
	"    directory.\n" +
	"  effective_ids\n" +
	"    If True, access will use the effective uid/gid instead of\n" +
	"    the real uid/gid.\n" +
	"  follow_symlinks\n" +
	"    If False, and the last element of the path is a symbolic link,\n" +
	"    access will examine the symbolic link itself instead of the file\n" +
	"    the link points to.\n" +
	"\n" +
	"dir_fd, effective_ids, and follow_symlinks may not be implemented\n" +
	"  on your platform.  If they are unavailable, using them will raise a\n" +
	"  NotImplementedError.\n" +
	"\n" +
	"Note that most operations will use the effective uid/gid, therefore this\n" +
	"  routine can be used in a suid/sgid environment to test if the invoking\n" +
	"  user has the specified access to the path."

const os_chdir__doc__ = "chdir($module, /, path)\n" +
	"--\n" +
	"\n" +
	"Change the current working directory to the specified path.\n" +
	"\n" +
	"path may always be specified as a string.  On some platforms, path may\n" +
	"also be specified as an open file descriptor.  If this functionality is\n" +
	"unavailable, using it raises an exception."

const os_fchdir__doc__ = "fchdir($module, /, fd)\n" +
	"--\n" +
	"\n" +
	"Change to the directory of the given file descriptor.\n" +
	"\n" +
	"fd must be opened on a directory, not a file.\n" +
	"Equivalent to os.chdir(fd)."

const os_chmod__doc__ = "chmod($module, /, path, mode, *, dir_fd=None,\n" +
	"      follow_symlinks=(os.name != 'nt'))\n" +
	"--\n" +
	"\n" +
	"Change the access permissions of a file.\n" +
	"\n" +
	"  path\n" +
	"    Path to be modified.  May always be specified as a str, bytes, or\n" +
	"    a path-like object.  On some platforms, path may also be specified\n" +
	"    as an open file descriptor.  If this functionality is unavailable,\n" +
	"    using it raises an exception.\n" +
	"  mode\n" +
	"    Operating-system mode bitfield.\n" +
	"    Be careful when using number literals for *mode*. The conventional\n" +
	"    UNIX notation for numeric modes uses an octal base, which needs to\n" +
	"    be indicated with a ``0o`` prefix in Python.\n" +
	"  dir_fd\n" +
	"    If not None, it should be a file descriptor open to a directory,\n" +
	"    and path should be relative; path will then be relative to that\n" +
	"    directory.\n" +
	"  follow_symlinks\n" +
	"    If False, and the last element of the path is a symbolic link,\n" +
	"    chmod will modify the symbolic link itself instead of the file\n" +
	"    the link points to.\n" +
	"\n" +
	"It is an error to use dir_fd or follow_symlinks when specifying path as\n" +
	"  an open file descriptor.\n" +
	"dir_fd and follow_symlinks may not be implemented on your platform.\n" +
	"  If they are unavailable, using them will raise a NotImplementedError."

const os_fchmod__doc__ = "fchmod($module, /, fd, mode)\n" +
	"--\n" +
	"\n" +
	"Change the access permissions of the file given by file descriptor fd.\n" +
	"\n" +
	"  fd\n" +
	"    The file descriptor of the file to be modified.\n" +
	"  mode\n" +
	"    Operating-system mode bitfield.\n" +
	"    Be careful when using number literals for *mode*.  The conventional\n" +
	"    UNIX notation for numeric modes uses an octal base, which needs to\n" +
	"    be indicated with a ``0o`` prefix in Python.\n" +
	"\n" +
	"Equivalent to os.chmod(fd, mode)."

const os__fcopyfile__doc__ = "_fcopyfile($module, in_fd, out_fd, flags, /)\n" +
	"--\n" +
	"\n" +
	"Efficiently copy content or metadata of 2 regular file descriptors (macOS)."

const os_lchmod__doc__ = "lchmod($module, /, path, mode)\n" +
	"--\n" +
	"\n" +
	"Change the access permissions of a file, without following symbolic links.\n" +
	"\n" +
	"If path is a symlink, this affects the link itself rather than the\n" +
	"target.  Equivalent to chmod(path, mode, follow_symlinks=False)."

const os_fsync__doc__ = "fsync($module, /, fd)\n" +
	"--\n" +
	"\n" +
	"Force write of fd to disk."

const os_chown__doc__ = "chown($module, /, path, uid, gid, *, dir_fd=None, follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Change the owner and group id of path to the numeric uid and gid.\n" +
	"\n" +
	"  path\n" +
	"    Path to be examined; can be string, bytes, a path-like object, or\n" +
	"    open-file-descriptor int.\n" +
	"  dir_fd\n" +
	"    If not None, it should be a file descriptor open to a directory,\n" +
	"    and path should be relative; path will then be relative to that\n" +
	"    directory.\n" +
	"  follow_symlinks\n" +
	"    If False, and the last element of the path is a symbolic link,\n" +
	"    stat will examine the symbolic link itself instead of the file\n" +
	"    the link points to.\n" +
	"\n" +
	"path may always be specified as a string.  On some platforms, path may\n" +
	"also be specified as an open file descriptor.  If this functionality is\n" +
	"unavailable, using it raises an exception.\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative to\n" +
	"that directory.\n" +
	"If follow_symlinks is False, and the last element of the path is\n" +
	"a symbolic link, chown will modify the symbolic link itself instead of\n" +
	"the file the link points to.\n" +
	"It is an error to use dir_fd or follow_symlinks when specifying path as\n" +
	"an open file descriptor.\n" +
	"dir_fd and follow_symlinks may not be implemented on your platform.  If\n" +
	"they are unavailable, using them will raise a NotImplementedError."

const os_fchown__doc__ = "fchown($module, /, fd, uid, gid)\n" +
	"--\n" +
	"\n" +
	"Change the owner and group id of the file specified by file descriptor.\n" +
	"\n" +
	"Equivalent to os.chown(fd, uid, gid)."

const os_lchown__doc__ = "lchown($module, /, path, uid, gid)\n" +
	"--\n" +
	"\n" +
	"Change the owner and group id of path to the numeric uid and gid.\n" +
	"\n" +
	"This function will not follow symbolic links.\n" +
	"Equivalent to os.chown(path, uid, gid, follow_symlinks=False)."

const os_getcwd__doc__ = "getcwd($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a unicode string representing the current working directory."

const os_getcwdb__doc__ = "getcwdb($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a bytes string representing the current working directory."

const os_link__doc__ = "link($module, /, src, dst, *, src_dir_fd=None, dst_dir_fd=None,\n" +
	"     follow_symlinks=(os.name != 'nt'))\n" +
	"--\n" +
	"\n" +
	"Create a hard link to a file.\n" +
	"\n" +
	"If either src_dir_fd or dst_dir_fd is not None, it should be a file\n" +
	"descriptor open to a directory, and the respective path string (src or\n" +
	"dst) should be relative; the path will then be relative to that\n" +
	"directory.\n" +
	"If follow_symlinks is False, and the last element of src is a symbolic\n" +
	"link, link will create a link to the symbolic link itself instead of the\n" +
	"file the link points to.\n" +
	"src_dir_fd, dst_dir_fd, and follow_symlinks may not be implemented on\n" +
	"your platform.  If they are unavailable, using them will raise\n" +
	"a NotImplementedError."

const os_listdir__doc__ = "listdir($module, /, path=None)\n" +
	"--\n" +
	"\n" +
	"Return a list containing the names of the files in the directory.\n" +
	"\n" +
	"path can be specified as either str, bytes, or a path-like object.  If\n" +
	"path is bytes, the filenames returned will also be bytes; in all other\n" +
	"circumstances the filenames returned will be str.\n" +
	"If path is None, uses the path='.'.\n" +
	"On some platforms, path may also be specified as an open file\n" +
	"descriptor; the file descriptor must refer to a directory.  If this\n" +
	"functionality is unavailable, using it raises NotImplementedError.\n" +
	"\n" +
	"The list is in arbitrary order.  It does not include the special\n" +
	"entries '.' and '..' even if they are present in the directory."

const os__path_splitroot_ex__doc__ = "_path_splitroot_ex($module, path, /)\n" +
	"--\n" +
	"\n" +
	"Split a pathname into drive, root and tail.\n" +
	"\n" +
	"The tail contains anything after the root."

const os__path_normpath__doc__ = "_path_normpath($module, /, path)\n" +
	"--\n" +
	"\n" +
	"Normalize path, eliminating double slashes, etc."

const os_mkdir__doc__ = "mkdir($module, /, path, mode=511, *, dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Create a directory.\n" +
	"\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative to\n" +
	"that directory.\n" +
	"dir_fd may not be implemented on your platform.  If it is unavailable,\n" +
	"using it will raise a NotImplementedError.\n" +
	"\n" +
	"The mode argument is ignored on Windows.  Where it is used, the current\n" +
	"umask value is first masked out."

const os_rename__doc__ = "rename($module, /, src, dst, *, src_dir_fd=None, dst_dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Rename a file or directory.\n" +
	"\n" +
	"If either src_dir_fd or dst_dir_fd is not None, it should be a file\n" +
	"descriptor open to a directory, and the respective path string (src or\n" +
	"dst) should be relative; the path will then be relative to that\n" +
	"directory.\n" +
	"src_dir_fd and dst_dir_fd, may not be implemented on your platform.\n" +
	"If they are unavailable, using them will raise a NotImplementedError."

const os_replace__doc__ = "replace($module, /, src, dst, *, src_dir_fd=None, dst_dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Rename a file or directory, overwriting the destination.\n" +
	"\n" +
	"If either src_dir_fd or dst_dir_fd is not None, it should be a file\n" +
	"descriptor open to a directory, and the respective path string (src or\n" +
	"dst) should be relative; the path will then be relative to that\n" +
	"directory.\n" +
	"src_dir_fd and dst_dir_fd, may not be implemented on your platform.\n" +
	"If they are unavailable, using them will raise a NotImplementedError."

const os_rmdir__doc__ = "rmdir($module, /, path, *, dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Remove a directory.\n" +
	"\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative\n" +
	"to that directory.\n" +
	"dir_fd may not be implemented on your platform.\n" +
	"If it is unavailable, using it will raise a NotImplementedError."

const os_umask__doc__ = "umask($module, mask, /)\n" +
	"--\n" +
	"\n" +
	"Set the current numeric umask and return the previous umask."

const os_unlink__doc__ = "unlink($module, /, path, *, dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Remove a file (same as remove()).\n" +
	"\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative to\n" +
	"that directory.\n" +
	"dir_fd may not be implemented on your platform.\n" +
	"If it is unavailable, using it will raise a NotImplementedError."

const os_remove__doc__ = "remove($module, /, path, *, dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Remove a file (same as unlink()).\n" +
	"\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative\n" +
	"to that directory.\n" +
	"dir_fd may not be implemented on your platform.\n" +
	"If it is unavailable, using it will raise a NotImplementedError."

const os_uname__doc__ = "uname($module, /)\n" +
	"--\n" +
	"\n" +
	"Return an object identifying the current operating system.\n" +
	"\n" +
	"The object behaves like a named tuple with the following fields:\n" +
	"  (sysname, nodename, release, version, machine)"

const os_utime__doc__ = "utime($module, /, path, times=None, *, ns=<unrepresentable>,\n" +
	"      dir_fd=None, follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Set the access and modified time of path.\n" +
	"\n" +
	"path may always be specified as a string.  On some platforms, path may\n" +
	"also be specified as an open file descriptor.  If this functionality is\n" +
	"unavailable, using it raises an exception.\n" +
	"\n" +
	"If times is not None, it must be a tuple (atime, mtime);\n" +
	"atime and mtime should be expressed as float seconds since the epoch.\n" +
	"If ns is specified, it must be a tuple (atime_ns, mtime_ns);\n" +
	"atime_ns and mtime_ns should be expressed as integer nanoseconds\n" +
	"since the epoch.\n" +
	"If times is None and ns is unspecified, utime uses the current time.\n" +
	"Specifying tuples for both times and ns is an error.\n" +
	"\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative to\n" +
	"that directory.\n" +
	"If follow_symlinks is False, and the last element of the path is\n" +
	"a symbolic link, utime will modify the symbolic link itself instead of\n" +
	"the file the link points to.\n" +
	"It is an error to use dir_fd or follow_symlinks when specifying path as\n" +
	"an open file descriptor.\n" +
	"dir_fd and follow_symlinks may not be available on your platform.\n" +
	"If they are unavailable, using them will raise a NotImplementedError."

const os__exit__doc__ = "_exit($module, /, status)\n" +
	"--\n" +
	"\n" +
	"Exit to the system with specified status, without normal exit processing."

const os_register_at_fork__doc__ = "register_at_fork($module, /, *, before=<unrepresentable>,\n" +
	"                 after_in_child=<unrepresentable>,\n" +
	"                 after_in_parent=<unrepresentable>)\n" +
	"--\n" +
	"\n" +
	"Register callables to be called when forking a new process.\n" +
	"\n" +
	"  before\n" +
	"    A callable to be called in the parent before the fork() syscall.\n" +
	"  after_in_child\n" +
	"    A callable to be called in the child after fork().\n" +
	"  after_in_parent\n" +
	"    A callable to be called in the parent after fork().\n" +
	"\n" +
	"'before' callbacks are called in reverse order.\n" +
	"'after_in_child' and 'after_in_parent' callbacks are called in order."

const os_getegid__doc__ = "getegid($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the current process's effective group id."

const os_geteuid__doc__ = "geteuid($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the current process's effective user id."

const os_getgid__doc__ = "getgid($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the current process's group id."

const os_getpid__doc__ = "getpid($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the current process id."

const os_getgroups__doc__ = "getgroups($module, /)\n" +
	"--\n" +
	"\n" +
	"Return list of supplemental group IDs for the process."

const os_getppid__doc__ = "getppid($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the parent's process id.\n" +
	"\n" +
	"If the parent process has already exited, Windows machines will still\n" +
	"return its id; other systems will return the id of the 'init' process\n" +
	"(1)."

const os_getlogin__doc__ = "getlogin($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the actual login name."

const os_getuid__doc__ = "getuid($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the current process's user id."

const os_kill__doc__ = "kill($module, pid, signal, /)\n" +
	"--\n" +
	"\n" +
	"Kill a process with a signal."

const os_waitpid__doc__ = "waitpid($module, pid, options, /)\n" +
	"--\n" +
	"\n" +
	"Wait for completion of a given child process.\n" +
	"\n" +
	"Returns a tuple of information regarding the child process:\n" +
	"    (pid, status)\n" +
	"\n" +
	"The options argument is ignored on Windows."

const os_readlink__doc__ = "readlink($module, /, path, *, dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Return a string representing the path to which the symbolic link points.\n" +
	"\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative to\n" +
	"that directory.\n" +
	"\n" +
	"dir_fd may not be implemented on your platform.  If it is unavailable,\n" +
	"using it will raise a NotImplementedError."

const os_symlink__doc__ = "symlink($module, /, src, dst, target_is_directory=False, *, dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Create a symbolic link pointing to src named dst.\n" +
	"\n" +
	"target_is_directory is required on Windows if the target is to be\n" +
	"interpreted as a directory.  (On Windows, symlink requires Windows 6.0\n" +
	"or greater, and raises a NotImplementedError otherwise.)\n" +
	"target_is_directory is ignored on non-Windows platforms.\n" +
	"\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative\n" +
	"to that directory.\n" +
	"dir_fd may not be implemented on your platform.  If it is unavailable,\n" +
	"using it will raise a NotImplementedError."

const os_times__doc__ = "times($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a collection containing process timing information.\n" +
	"\n" +
	"The object returned behaves like a named tuple with these fields:\n" +
	"  (utime, stime, cutime, cstime, elapsed_time)\n" +
	"All fields are floating-point numbers."

const os_open__doc__ = "open($module, /, path, flags, mode=511, *, dir_fd=None)\n" +
	"--\n" +
	"\n" +
	"Open a file for low level IO.  Returns a file descriptor (integer).\n" +
	"\n" +
	"If dir_fd is not None, it should be a file descriptor open to\n" +
	"a directory, and path should be relative; path will then be relative to\n" +
	"that directory.\n" +
	"dir_fd may not be implemented on your platform.  If it is unavailable,\n" +
	"using it will raise a NotImplementedError."

const os_close__doc__ = "close($module, /, fd)\n" +
	"--\n" +
	"\n" +
	"Close a file descriptor."

const os_closerange__doc__ = "closerange($module, fd_low, fd_high, /)\n" +
	"--\n" +
	"\n" +
	"Closes all file descriptors in [fd_low, fd_high), ignoring errors."

const os_dup__doc__ = "dup($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Return a duplicate of a file descriptor."

const os_dup2__doc__ = "dup2($module, /, fd, fd2, inheritable=True)\n" +
	"--\n" +
	"\n" +
	"Duplicate file descriptor."

const os_lseek__doc__ = "lseek($module, fd, position, whence, /)\n" +
	"--\n" +
	"\n" +
	"Set the position of a file descriptor.  Return the new position.\n" +
	"\n" +
	"  fd\n" +
	"    An open file descriptor, as returned by os.open().\n" +
	"  position\n" +
	"    Position, interpreted relative to 'whence'.\n" +
	"  whence\n" +
	"    The relative position to seek from. Valid values are:\n" +
	"    - SEEK_SET: seek from the start of the file.\n" +
	"    - SEEK_CUR: seek from the current file position.\n" +
	"    - SEEK_END: seek from the end of the file.\n" +
	"\n" +
	"The return value is the number of bytes relative to the beginning of\n" +
	"the file."

const os_read__doc__ = "read($module, fd, length, /)\n" +
	"--\n" +
	"\n" +
	"Read from a file descriptor.  Returns a bytes object."

const os_pread__doc__ = "pread($module, fd, length, offset, /)\n" +
	"--\n" +
	"\n" +
	"Read a number of bytes from a file descriptor starting at a particular offset.\n" +
	"\n" +
	"Read length bytes from file descriptor fd, starting at offset bytes from\n" +
	"the beginning of the file.  The file offset remains unchanged."

const os_readinto__doc__ = "readinto($module, fd, buffer, /)\n" +
	"--\n" +
	"\n" +
	"Read into a buffer object from a file descriptor.\n" +
	"\n" +
	"The buffer should be mutable and bytes-like.  On success, returns the\n" +
	"number of bytes read.  Less bytes may be read than the size of the\n" +
	"buffer.  The underlying system call will be retried when interrupted by\n" +
	"a signal, unless the signal handler raises an exception.  Other errors\n" +
	"will not be retried and an error will be raised.\n" +
	"\n" +
	"Returns 0 if *fd* is at end of file or if the provided *buffer* has\n" +
	"length 0 (which can be used to check for errors without reading data).\n" +
	"Never returns negative."

const os_write__doc__ = "write($module, fd, data, /)\n" +
	"--\n" +
	"\n" +
	"Write a bytes object to a file descriptor."

const os_fstat__doc__ = "fstat($module, /, fd)\n" +
	"--\n" +
	"\n" +
	"Perform a stat system call on the given file descriptor.\n" +
	"\n" +
	"Like stat(), but for an open file descriptor.\n" +
	"Equivalent to os.stat(fd)."

const os_isatty__doc__ = "isatty($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the fd is connected to a terminal.\n" +
	"\n" +
	"Return True if the file descriptor is an open file descriptor\n" +
	"connected to the slave end of a terminal."

const os_pipe__doc__ = "pipe($module, /)\n" +
	"--\n" +
	"\n" +
	"Create a pipe.\n" +
	"\n" +
	"Returns a tuple of two file descriptors:\n" +
	"  (read_fd, write_fd)"

const os_pipe2__doc__ = "pipe2($module, flags, /)\n" +
	"--\n" +
	"\n" +
	"Create a pipe with flags set atomically.\n" +
	"\n" +
	"Returns a tuple of two file descriptors:\n" +
	"  (read_fd, write_fd)\n" +
	"\n" +
	"flags can be constructed by ORing together one or more of these values:\n" +
	"O_NONBLOCK, O_CLOEXEC."

const os_ftruncate__doc__ = "ftruncate($module, fd, length, /)\n" +
	"--\n" +
	"\n" +
	"Truncate a file, specified by file descriptor, to a specific length."

const os_truncate__doc__ = "truncate($module, /, path, length)\n" +
	"--\n" +
	"\n" +
	"Truncate a file, specified by path, to a specific length.\n" +
	"\n" +
	"On some platforms, path may also be specified as an open file\n" +
	"descriptor.  If this functionality is unavailable, using it raises\n" +
	"an exception."

const os_putenv__doc__ = "putenv($module, name, value, /)\n" +
	"--\n" +
	"\n" +
	"Change or add an environment variable."

const os_unsetenv__doc__ = "unsetenv($module, name, /)\n" +
	"--\n" +
	"\n" +
	"Delete an environment variable."

const os_strerror__doc__ = "strerror($module, code, /)\n" +
	"--\n" +
	"\n" +
	"Translate an error code to a message string."

const os_WCOREDUMP__doc__ = "WCOREDUMP($module, status, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the process returning status was dumped to a core file."

const os_WIFCONTINUED__doc__ = "WIFCONTINUED($module, /, status)\n" +
	"--\n" +
	"\n" +
	"Return True if a particular process was continued from a job control stop.\n" +
	"\n" +
	"Return True if the process returning status was continued from a\n" +
	"job control stop."

const os_WIFSTOPPED__doc__ = "WIFSTOPPED($module, /, status)\n" +
	"--\n" +
	"\n" +
	"Return True if the process returning status was stopped."

const os_WIFSIGNALED__doc__ = "WIFSIGNALED($module, /, status)\n" +
	"--\n" +
	"\n" +
	"Return True if the process returning status was terminated by a signal."

const os_WIFEXITED__doc__ = "WIFEXITED($module, /, status)\n" +
	"--\n" +
	"\n" +
	"Return True if the process returning status exited via the exit() system call."

const os_WEXITSTATUS__doc__ = "WEXITSTATUS($module, /, status)\n" +
	"--\n" +
	"\n" +
	"Return the process return code from status."

const os_WTERMSIG__doc__ = "WTERMSIG($module, /, status)\n" +
	"--\n" +
	"\n" +
	"Return the signal that terminated the process that provided the status value."

const os_WSTOPSIG__doc__ = "WSTOPSIG($module, /, status)\n" +
	"--\n" +
	"\n" +
	"Return the signal that stopped the process that provided the status value."

const os_getloadavg__doc__ = "getloadavg($module, /)\n" +
	"--\n" +
	"\n" +
	"Return average recent system load information.\n" +
	"\n" +
	"Return the number of processes in the system run queue averaged over\n" +
	"the last 1, 5, and 15 minutes as a tuple of three floats.\n" +
	"Raises OSError if the load average was unobtainable."

const os_device_encoding__doc__ = "device_encoding($module, /, fd)\n" +
	"--\n" +
	"\n" +
	"Return a string describing the encoding of a terminal's file descriptor.\n" +
	"\n" +
	"The file descriptor must be attached to a terminal.\n" +
	"If the device is not a terminal, return None."

const os_urandom__doc__ = "urandom($module, size, /)\n" +
	"--\n" +
	"\n" +
	"Return a bytes object containing random bytes suitable for cryptographic use."

const os_get_terminal_size__doc__ = "get_terminal_size($module, fd=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"Return the size of the terminal window as (columns, lines).\n" +
	"\n" +
	"The optional argument fd (default standard output) specifies\n" +
	"which file descriptor should be queried.\n" +
	"\n" +
	"If the file descriptor is not connected to a terminal, an OSError\n" +
	"is thrown.\n" +
	"\n" +
	"This function will only be defined if an implementation is\n" +
	"available for this system.\n" +
	"\n" +
	"shutil.get_terminal_size is the high-level function which should\n" +
	"normally be used, os.get_terminal_size is the low-level implementation."

const os_cpu_count__doc__ = "cpu_count($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the number of logical CPUs in the system.\n" +
	"\n" +
	"Return None if indeterminable."

const os_get_inheritable__doc__ = "get_inheritable($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Get the close-on-exe flag of the specified file descriptor."

const os_set_inheritable__doc__ = "set_inheritable($module, fd, inheritable, /)\n" +
	"--\n" +
	"\n" +
	"Set the inheritable flag of the specified file descriptor."

const os_get_blocking__doc__ = "get_blocking($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Get the blocking mode of the file descriptor.\n" +
	"\n" +
	"Return False if the O_NONBLOCK flag is set, True if the flag is cleared."

const os_set_blocking__doc__ = "set_blocking($module, fd, blocking, /)\n" +
	"--\n" +
	"\n" +
	"Set the blocking mode of the specified file descriptor.\n" +
	"\n" +
	"Set the O_NONBLOCK flag if blocking is False,\n" +
	"clear the O_NONBLOCK flag otherwise."

const os_DirEntry_is_symlink__doc__ = "is_symlink($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the entry is a symbolic link; cached per entry."

const os_DirEntry_is_junction__doc__ = "is_junction($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the entry is a junction; cached per entry."

const os_DirEntry_stat__doc__ = "stat($self, /, *, follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Return stat_result object for the entry; cached per entry."

const os_DirEntry_is_dir__doc__ = "is_dir($self, /, *, follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Return True if the entry is a directory; cached per entry."

const os_DirEntry_is_file__doc__ = "is_file($self, /, *, follow_symlinks=True)\n" +
	"--\n" +
	"\n" +
	"Return True if the entry is a file; cached per entry."

const os_DirEntry_inode__doc__ = "inode($self, /)\n" +
	"--\n" +
	"\n" +
	"Return inode of the entry; cached per entry."

const os_DirEntry___fspath____doc__ = "__fspath__($self, /)\n" +
	"--\n" +
	"\n" +
	"Returns the path for the entry."

const os_scandir__doc__ = "scandir($module, /, path=None)\n" +
	"--\n" +
	"\n" +
	"Return an iterator of DirEntry objects for given path.\n" +
	"\n" +
	"path can be specified as either str, bytes, or a path-like object.  If\n" +
	"path is bytes, the names of yielded DirEntry objects will also be bytes;\n" +
	"in all other circumstances they will be str.\n" +
	"\n" +
	"If path is None, uses the path='.'."

const os_fspath__doc__ = "fspath($module, /, path)\n" +
	"--\n" +
	"\n" +
	"Return the file system path representation of the object.\n" +
	"\n" +
	"If the object is str or bytes, then allow it to pass through as-is.  If\n" +
	"the object defines __fspath__(), then return the result of that method.\n" +
	"All other types raise a TypeError."

const os_waitstatus_to_exitcode__doc__ = "waitstatus_to_exitcode($module, /, status)\n" +
	"--\n" +
	"\n" +
	"Convert a wait status to an exit code.\n" +
	"\n" +
	"On Unix:\n" +
	"\n" +
	"* If WIFEXITED(status) is true, return WEXITSTATUS(status).\n" +
	"* If WIFSIGNALED(status) is true, return -WTERMSIG(status).\n" +
	"* Otherwise, raise a ValueError.\n" +
	"\n" +
	"On Windows, return status shifted right by 8 bits.\n" +
	"\n" +
	"On Unix, if the process is being traced or if waitpid() was called with\n" +
	"WUNTRACED option, the caller must first check if WIFSTOPPED(status) is\n" +
	"true.  This function must not be called if WIFSTOPPED(status) is true."

const os__inputhook__doc__ = "_inputhook($module, /)\n" +
	"--\n" +
	"\n" +
	"Calls PyOS_InputHook dropping the GIL first"

const os__is_inputhook_installed__doc__ = "_is_inputhook_installed($module, /)\n" +
	"--\n" +
	"\n" +
	"Checks if PyOS_InputHook is set"

const os__create_environ__doc__ = "_create_environ($module, /)\n" +
	"--\n" +
	"\n" +
	"Create the environment dictionary."

const stat_result__doc__ = "stat_result: Result from stat, fstat, or lstat.\n" +
	"\n" +
	"This object may be accessed either as a tuple of\n" +
	"  (mode, ino, dev, nlink, uid, gid, size, atime, mtime, ctime)\n" +
	"or via the attributes st_mode, st_ino, st_dev, st_nlink, and so on.\n" +
	"\n" +
	"Posix/windows: If your platform supports st_blksize, st_blocks, st_rdev,\n" +
	"or st_flags, they are available as attributes only.\n" +
	"\n" +
	"See os.stat for more information."

const statvfs_result__doc__ = "statvfs_result: Result from statvfs or fstatvfs.\n" +
	"\n" +
	"This object may be accessed either as a tuple of\n" +
	"  (bsize, frsize, blocks, bfree, bavail, files, ffree, favail, flag, namemax),\n" +
	"or via the attributes f_bsize, f_frsize, f_blocks, f_bfree, and so on.\n" +
	"\n" +
	"See os.statvfs for more information."

const waitid_result__doc__ = "waitid_result: Result from waitid.\n" +
	"\n" +
	"This object may be accessed either as a tuple of\n" +
	"  (si_pid, si_uid, si_signo, si_status, si_code),\n" +
	"or via the attributes si_pid, si_uid, and so on.\n" +
	"\n" +
	"See os.waitid for more information."

const uname_result__doc__ = "uname_result: Result from os.uname().\n" +
	"\n" +
	"This object may be accessed either as a tuple of\n" +
	"  (sysname, nodename, release, version, machine),\n" +
	"or via the attributes sysname, nodename, release, version, and machine.\n" +
	"\n" +
	"See os.uname for more information."

const times_result__doc__ = "times_result: Result from os.times().\n" +
	"\n" +
	"This object may be accessed either as a tuple of\n" +
	"  (user, system, children_user, children_system, elapsed),\n" +
	"or via the attributes user, system, children_user, children_system,\n" +
	"and elapsed.\n" +
	"\n" +
	"See os.times for more information."
