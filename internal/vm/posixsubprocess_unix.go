//go:build darwin || linux

// The _posixsubprocess module (Modules/_posixsubprocess.c of CPython
// 3.15.3, with Modules/clinic/_posixsubprocess.c.h), subprocess's fork
// and exec helper.
//
// orochi:
//   - The child of fork is in a copy of a multithreaded Go program. As
//     Go's own syscall.forkAndExecInChild, it must not allocate, take a
//     lock, grow its stack or schedule: after fork it only reads memory
//     prepared in the parent and makes raw system calls (libc syscall
//     wrappers through rawSyscall on darwin, the kernel's system calls on
//     linux). It does not call opendir/readdir/closedir, which can
//     allocate and lock; it reads /dev/fd or /proc/self/fd with the
//     kernel's directory entries itself.
//   - preexec_fn cannot run there (it would call back into Python), so
//     fork_exec rejects it before forking, in the main interpreter too,
//     with the RuntimeError that CPython raises within subinterpreters.
//     CPython's PyGC_Disable/Enable, PyOS_BeforeFork,
//     PyOS_AfterFork_Child/Parent and the call of preexec_fn in the child
//     are gone with it.
//   - Linux's vfork path is not used: the child always comes from fork
//     (clone(SIGCHLD) on linux). vfork is an optimization here because
//     the child never runs Python.
//   - Go's runtime has its own fork protocol (syscall.runtime_BeforeFork
//     and runtime_AfterFork/InChild, as syscall.forkAndExecInChild calls
//     them): signals are blocked across fork and the child clears Go's
//     handlers and restores the mask. This is needed for the exec'ed
//     program not to inherit Go's blocked mask or handlers.
//   - The actions and the mask that Python sees are the hub's
//     (signalmodule_unix.go), where C's child has them from the process:
//     the child gives them to itself (exec_child_signals), as that of
//     posix_spawn does.
//   - The child gets the soft RLIMIT_NOFILE that the process started
//     with, which CPython's has, where Go's runtime raised the process's
//     at start-up (fdlimit_unix.go).
//   - os.Environ/posix_environ is the environment for env=None: CPython's
//     execv uses the C library's environ, while a Go program's
//     environment is os.Environ (or the interpreter's configured
//     environment; posixmodule.go documents this).
//   - Memory allocation failure is absent (Go does not return one), so
//     the MemoryError paths of the conversions are unreachable.

package vm

import (
	"math"
	"os"
	"sort"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The Go runtime's fork protocol, as syscall.forkAndExecInChild uses it.

//go:linkname posixsubprocess_runtime_BeforeFork syscall.runtime_BeforeFork
func posixsubprocess_runtime_BeforeFork()

//go:linkname posixsubprocess_runtime_AfterFork syscall.runtime_AfterFork
func posixsubprocess_runtime_AfterFork()

//go:linkname posixsubprocess_runtime_AfterForkInChild syscall.runtime_AfterForkInChild
func posixsubprocess_runtime_AfterForkInChild()

// _pos_int_from_ascii converts ASCII digits to a positive int, no libc
// call. It returns -1 on error.
//
//go:nosplit
func _pos_int_from_ascii(name []byte) int {
	num := 0
	i := 0
	for i < len(name) && name[i] >= '0' && name[i] <= '9' {
		num = num*10 + int(name[i]-'0')
		i++
	}
	if i >= len(name) || name[i] != 0 {
		return -1
	}
	return num
}

// _sanity_check_python_fd_sequence reports whether there is a problem
// with fd_sequence: it must be a sorted tuple of positive int file
// descriptors.
func _sanity_check_python_fd_sequence(ts *ThreadState, fd_sequence Value) bool {
	prev_fd := int64(-1)
	for seq_idx := 0; seq_idx < PyTuple_GET_SIZE(asTuple(fd_sequence)); seq_idx++ {
		py_fd := PyTuple_GET_ITEM(asTuple(fd_sequence), seq_idx)
		if !PyLong_Check(py_fd) {
			return true
		}
		iter_fd := PyLong_AsLong(ts, py_fd)
		if iter_fd == -1 && PyErr_Occurred(ts) != nil {
			/* The caller turns this into the generic bad-value error. */
			PyErr_Clear(ts)
			return true
		}
		if iter_fd < 0 || iter_fd <= prev_fd || iter_fd > math.MaxInt32 {
			return true
		}
		prev_fd = iter_fd
	}
	return false
}

// _is_fd_in_sorted_fd_sequence reports whether fd is in the sorted fd
// sequence.
//
//go:nosplit
func _is_fd_in_sorted_fd_sequence(fd int, fd_sequence []int) bool {
	search_min := 0
	search_max := len(fd_sequence) - 1
	if search_max < 0 {
		return false
	}
	for search_min <= search_max {
		middle := (search_min + search_max) / 2
		middle_fd := fd_sequence[middle]
		if fd == middle_fd {
			return true
		}
		if fd > middle_fd {
			search_min = middle + 1
		} else {
			search_max = middle - 1
		}
	}
	return false
}

// posixsubprocess_nul copies s into NUL-terminated memory for exec.
func posixsubprocess_nul(s string) *byte {
	buf := make([]byte, len(s)+1)
	copy(buf, s)
	return &buf[0]
}

// _PySequence_BytesToCharpArray flattens a sequence of bytes objects into
// a NULL-terminated array of NUL-terminated byte strings.
func _PySequence_BytesToCharpArray(ts *ThreadState, self Value) ([]*byte, bool) {
	argc := PySequence_Size(ts, self)
	if argc < 0 {
		return nil, false
	}
	if argc > (math.MaxInt-8)/8 {
		PyErr_NoMemory(ts)
		return nil, false
	}
	// orochi: the array grows with the items, as a length may be much more
	// than the items there are.
	array := make([]*byte, 0, min(argc, 1024)+1)
	for i := 0; i < argc; i++ {
		item := PySequence_GetItem(ts, self, i)
		if item.IsNULL() {
			return nil, false
		}
		var data string
		if PyBytes_AsStringAndSize(ts, item, &data, nil) < 0 {
			return nil, false
		}
		array = append(array, posixsubprocess_nul(data))
	}
	return append(array, nil), true
}

// convert_fds_to_keep_to_c converts the Python pass_fds tuple to ints.
func convert_fds_to_keep_to_c(ts *ThreadState, py_fds_to_keep Value) ([]int, bool) {
	length := PyTuple_GET_SIZE(asTuple(py_fds_to_keep))
	c_fds_to_keep := make([]int, length)
	for i := 0; i < length; i++ {
		fdobj := PyTuple_GET_ITEM(asTuple(py_fds_to_keep), i)
		fd := PyLong_AsLong(ts, fdobj)
		if fd == -1 && PyErr_Occurred(ts) != nil {
			return nil, false
		}
		if fd < 0 || fd > math.MaxInt32 {
			PyErr_SetString(ts, PyExc_ValueError,
				"fd out of range in fds_to_keep.")
			return nil, false
		}
		c_fds_to_keep[i] = int(fd)
	}
	return c_fds_to_keep, true
}

// posixsubprocess_ConvertArgs converts process_args with
// PyUnicode_FSConverter and makes its argv array.
func posixsubprocess_ConvertArgs(ts *ThreadState, process_args Value) ([]*byte, bool) {
	if Is(process_args, Py_None) {
		return nil, true
	}
	fast_args := PySequence_Fast(ts, process_args, "argv must be a tuple")
	if fast_args.IsNULL() {
		return nil, false
	}
	items := PySequence_Fast_ITEMS(fast_args)
	num_args := len(items)
	argv := make([]*byte, num_args+1)
	for arg_num := 0; arg_num < num_args; arg_num++ {
		current := len(PySequence_Fast_ITEMS(fast_args))
		if current != num_args {
			PyErr_SetString(ts, PyExc_RuntimeError, "args changed during iteration")
			return nil, false
		}
		borrowed_arg := PySequence_Fast_ITEMS(fast_args)[arg_num]
		var converted_arg Value
		if PyUnicode_FSConverter(ts, borrowed_arg, &converted_arg) == 0 {
			return nil, false
		}
		argv[arg_num] = posixsubprocess_nul(PyBytes_AS_STRING(converted_arg))
	}
	return argv, true
}

// posixsubprocess_ConvertCwd converts cwd with PyUnicode_FSConverter.
func posixsubprocess_ConvertCwd(ts *ThreadState, cwd_obj Value) (*byte, bool) {
	if Is(cwd_obj, Py_None) {
		return nil, true
	}
	var cwd_obj2 Value
	if PyUnicode_FSConverter(ts, cwd_obj, &cwd_obj2) == 0 {
		return nil, false
	}
	return posixsubprocess_nul(PyBytes_AS_STRING(cwd_obj2)), true
}

// posixsubprocessChildParams are the conversions and arguments that
// child_exec reads after fork. Everything it points to is allocated in
// the parent.
type posixsubprocessChildParams struct {
	execArray       []*byte
	argv            []*byte
	envp            []*byte
	cwd             *byte
	p2cread         int
	p2cwrite        int
	c2pread         int
	c2pwrite        int
	errread         int
	errwrite        int
	errpipe_read    int
	errpipe_write   int
	close_fds       bool
	restore_signals bool
	call_setsid     bool
	pgid_to_set     int
	gid             uint32
	extraGroupSize  int
	extraGroups     []uint32
	uid             uint32
	child_umask     int
	fdsToKeep       []int
	maxFD           int
	direntBuf       []byte
	signals         exec_child_signals
	restoreNofile   bool        // set nofile before exec
	nofile          unix.Rlimit // RLIMIT_NOFILE (fdlimit_unix.go)
	runtimeFds      []int       // startup_fds_unix.go
}

// posixsubprocess_charp_data returns the argv/envp pointer of a
// NUL-terminated array. arr is nil only for a NULL C array.
//
//go:nosplit
func posixsubprocess_charp_data(arr []*byte) **byte {
	if arr == nil {
		return nil
	}
	return &arr[0]
}

// posixsubprocess_max_fd guesses the maximum file descriptor for the
// brute-force close fallback, as safe_get_max_fd does with sysconf.
// orochi: the resource limit is the same value on darwin and linux;
// without it the legacy default is 256.
func posixsubprocess_max_fd() int {
	var rlim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &rlim); err == nil {
		if rlim.Max > math.MaxInt32 {
			return math.MaxInt32
		}
		return int(rlim.Max)
	}
	return 256
}

// child_write is _Py_write_noraise for the short error-pipe writes:
// write once, retrying EINTR.
//
//go:nosplit
func child_write(fd int, buf unsafe.Pointer, count uintptr) {
	for {
		errno := posixsubprocess_child_write_raw(fd, buf, count)
		if errno != int(unix.EINTR) {
			return
		}
	}
}

// child_write_string writes s to fd, ignoring errors as child_exec does.
//
//go:nosplit
func child_write_string(fd int, s string) {
	if len(s) == 0 {
		return
	}
	child_write(fd, unsafe.Pointer(unsafe.StringData(s)), uintptr(len(s)))
}

// child_error is child_exec's error: serialization for subprocess.py:
// "exception name:hex errno:description".
//
//go:nosplit
func child_error(errpipe_write int, errno int, err_msg string) {
	if errno != 0 {
		child_write_string(errpipe_write, "OSError:")
		var hex_errno [16]byte
		cur := len(hex_errno)
		for errno != 0 && cur != 0 {
			cur--
			hex_errno[cur] = "0123456789abcdef"[errno%16]
			errno /= 16
		}
		child_write(errpipe_write, unsafe.Pointer(&hex_errno[cur]), uintptr(len(hex_errno)-cur))
		child_write_string(errpipe_write, ":")
	} else {
		child_write_string(errpipe_write, "SubprocessError:0:")
	}
	child_write_string(errpipe_write, err_msg)
}

// make_inheritable makes the pass_fds inheritable, except errpipe_write,
// whose close-on-exec flag reports a successful exec. It returns errno.
//
//go:nosplit
func make_inheritable(c_fds_to_keep []int, errpipe_write int) int {
	for _, fd := range c_fds_to_keep {
		if fd == errpipe_write {
			continue
		}
		if errno := posixsubprocess_child_set_inheritable(fd, true); errno != 0 {
			return errno
		}
	}
	return 0
}

// child_exec is _posixsubprocess.c's child_exec. It must not allocate,
// take a lock or schedule; see the top of the file.
//
//go:norace
//go:noinline
//go:nosplit
func child_exec(params *posixsubprocessChildParams) {
	var saved_errno int
	var errno int
	err_msg := "noexec"

	runtime_child_close(params.runtimeFds)

	if errno = make_inheritable(params.fdsToKeep, params.errpipe_write); errno != 0 {
		goto error
	}

	/* Close parent's pipe ends. */
	if params.p2cwrite != -1 {
		if errno = posixsubprocess_child_close(params.p2cwrite); errno != 0 {
			goto error
		}
	}
	if params.c2pread != -1 {
		if errno = posixsubprocess_child_close(params.c2pread); errno != 0 {
			goto error
		}
	}
	if params.errread != -1 {
		if errno = posixsubprocess_child_close(params.errread); errno != 0 {
			goto error
		}
	}
	if errno = posixsubprocess_child_close(params.errpipe_read); errno != 0 {
		goto error
	}

	/* When duping fds, if one is 0, 1 or 2 it can be overwritten. */
	if params.c2pwrite == 0 {
		params.c2pwrite, errno = posixsubprocess_child_dup(params.c2pwrite)
		if errno != 0 {
			goto error
		}
		if errno = posixsubprocess_child_set_inheritable(params.c2pwrite, false); errno != 0 {
			goto error
		}
	}
	for params.errwrite == 0 || params.errwrite == 1 {
		params.errwrite, errno = posixsubprocess_child_dup(params.errwrite)
		if errno != 0 {
			goto error
		}
		if errno = posixsubprocess_child_set_inheritable(params.errwrite, false); errno != 0 {
			goto error
		}
	}

	/* Dup fds for the child; make no-op dup2 cases inheritable ourselves. */
	if params.p2cread == 0 {
		if errno = posixsubprocess_child_set_inheritable(params.p2cread, true); errno != 0 {
			goto error
		}
	} else if params.p2cread != -1 {
		if errno = posixsubprocess_child_dup2(params.p2cread, 0); errno != 0 {
			goto error
		}
	}

	if params.c2pwrite == 1 {
		if errno = posixsubprocess_child_set_inheritable(params.c2pwrite, true); errno != 0 {
			goto error
		}
	} else if params.c2pwrite != -1 {
		if errno = posixsubprocess_child_dup2(params.c2pwrite, 1); errno != 0 {
			goto error
		}
	}

	if params.errwrite == 2 {
		if errno = posixsubprocess_child_set_inheritable(params.errwrite, true); errno != 0 {
			goto error
		}
	} else if params.errwrite != -1 {
		if errno = posixsubprocess_child_dup2(params.errwrite, 2); errno != 0 {
			goto error
		}
	}

	if params.cwd != nil {
		if errno = posixsubprocess_child_chdir(params.cwd); errno != 0 {
			err_msg = "noexec:chdir"
			goto error
		}
	}

	if params.child_umask >= 0 {
		posixsubprocess_child_umask(params.child_umask)
	}

	// Go's runtime blocked signals in BeforeFork. Clear its handlers and
	// give the child the actions and the mask of Python before the exec;
	// then apply CPython's restoration of the signals Python ignores. See
	// the top of the file.
	posixsubprocess_runtime_AfterForkInChild()
	params.signals.apply()
	if params.restore_signals {
		posixsubprocess_child_restore_signals()
	}

	if params.call_setsid {
		if errno = posixsubprocess_child_setsid(); errno != 0 {
			goto error
		}
	}

	if params.pgid_to_set >= 0 {
		if errno = posixsubprocess_child_setpgid(0, params.pgid_to_set); errno != 0 {
			goto error
		}
	}

	if params.extraGroupSize >= 0 {
		var groups *uint32
		if len(params.extraGroups) != 0 {
			groups = &params.extraGroups[0]
		}
		if errno = posixsubprocess_child_setgroups(params.extraGroupSize, groups); errno != 0 {
			goto error
		}
	}

	if params.gid != ^uint32(0) {
		if errno = posixsubprocess_child_setregid(params.gid); errno != 0 {
			goto error
		}
	}

	if params.uid != ^uint32(0) {
		if errno = posixsubprocess_child_setreuid(params.uid); errno != 0 {
			goto error
		}
	}

	err_msg = ""
	if params.close_fds {
		posixsubprocess_close_open_fds(3, params.fdsToKeep, params.maxFD, params.direntBuf)
	}

	// orochi: the RLIMIT_NOFILE that the process started with, which
	// Go's runtime raised, as syscall.forkAndExecInChild gives it back
	// (fdlimit_unix.go).
	if params.restoreNofile {
		posixsubprocess_child_setrlimit_nofile(&params.nofile)
	}

	/* This loop matches os.py _execvpe's PATH search. */
	saved_errno = 0
	errno = 0
	for i := 0; i < len(params.execArray); i++ {
		executable := params.execArray[i]
		if executable == nil {
			break
		}
		errno = posixsubprocess_child_execve(executable,
			posixsubprocess_charp_data(params.argv),
			posixsubprocess_charp_data(params.envp))
		if errno != int(unix.ENOENT) && errno != int(unix.ENOTDIR) && saved_errno == 0 {
			saved_errno = errno
		}
	}
	if saved_errno != 0 {
		errno = saved_errno
	}

error:
	child_error(params.errpipe_write, errno, err_msg)
	for {
		posixsubprocess_child_exit(255)
	}
}

// do_fork_exec forks and runs child_exec in the child. It returns the
// child's pid in the parent, or -1 and errno.
//
//go:norace
func do_fork_exec(params *posixsubprocessChildParams) (int, int) {
	// syscall.ForkLock synchronizes with other Go code making file
	// descriptors close-on-exec. The runtime protocol blocks signals and
	// prevents stack growth in the child, as in syscall.forkAndExecInChild.
	syscall.ForkLock.Lock()
	posixsubprocess_runtime_BeforeFork()
	pid, errno := posixsubprocess_child_fork()
	if errno != 0 {
		posixsubprocess_runtime_AfterFork()
		syscall.ForkLock.Unlock()
		return -1, errno
	}
	if pid != 0 {
		posixsubprocess_runtime_AfterFork()
		syscall.ForkLock.Unlock()
		return pid, 0
	}

	child_exec(params)
	return -1, 0 // unreachable: the child execs or exits
}

// posixsubprocess_deniesHost raises RuntimeError and returns true when the
// command line argv, which one of the paths of exec_array runs, starts a
// helper process of multiprocessing with the executable of a Go program that
// embeds orochi. orochi: sys.executable is that program, which would run
// again from its start in place of the helper process, and start the next
// one.
func posixsubprocess_deniesHost(ts *ThreadState, exec_array, argv []*byte) bool {
	if !posixsubprocess_startsHost(ts, exec_array, argv) {
		return false
	}
	PyErr_SetString(ts, PyExc_RuntimeError,
		"multiprocessing cannot start processes with sys.executable, which is the Go program that runs this code "+
			"and not a Python interpreter: give the path of an interpreter to multiprocessing.set_executable()")
	return true
}

// posixsubprocess_startsHost is the check of posixsubprocess_deniesHost.
func posixsubprocess_startsHost(ts *ThreadState, exec_array, argv []*byte) bool {
	if ts.interp.runtime.isCommand {
		return false
	}
	var args []string
	for _, arg := range argv {
		if arg != nil {
			args = append(args, unix.BytePtrToString(arg))
		}
	}
	if multiprocessingHelper(frozenHelperArgs(args)) == mpNone {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	for _, path := range exec_array {
		if path != nil && sameFile(unix.BytePtrToString(path), exe) {
			return true
		}
	}
	return false
}

// subprocess_fork_exec_impl is the implementation of
// _posixsubprocess.fork_exec.
func subprocess_fork_exec_impl(ts *ThreadState, module Value, process_args Value,
	executable_list Value, close_fds int,
	py_fds_to_keep Value, cwd_obj Value,
	env_list Value, p2cread int, p2cwrite int,
	c2pread int, c2pwrite int, errread int,
	errwrite int, errpipe_read int, errpipe_write int,
	restore_signals int, call_setsid int,
	pgid_to_set int, gid_object Value,
	extra_groups_packed Value,
	uid_object Value, child_umask int,
	preexec_fn Value) Value {

	interp := ts.interp
	if !Is(preexec_fn, Py_None) &&
		_PyInterpreterState_GetFinalizing(interp) != nil {
		PyErr_SetString(ts, PyExc_PythonFinalizationError,
			"preexec_fn not supported at interpreter shutdown")
		return NULL
	}
	if !Is(preexec_fn, Py_None) && interp != PyInterpreterState_Main(interp.runtime) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"preexec_fn not supported within subinterpreters")
		return NULL
	}

	if close_fds != 0 && errpipe_write < 3 {
		PyErr_SetString(ts, PyExc_ValueError, "errpipe_write must be >= 3")
		return NULL
	}
	if _sanity_check_python_fd_sequence(ts, py_fds_to_keep) {
		PyErr_SetString(ts, PyExc_ValueError, "bad value(s) in fds_to_keep")
		return NULL
	}

	exec_array, ok := _PySequence_BytesToCharpArray(ts, executable_list)
	if !ok {
		return NULL
	}

	argv, ok := posixsubprocess_ConvertArgs(ts, process_args)
	if !ok {
		return NULL
	}

	var envp []*byte
	if !Is(env_list, Py_None) {
		envp, ok = _PySequence_BytesToCharpArray(ts, env_list)
		if !ok {
			return NULL
		}
	} else {
		// orochi: execv's inherited environment (see the top of the file).
		env_entries := posix_environ(ts)
		envp = make([]*byte, len(env_entries)+1)
		for i, entry := range env_entries {
			envp[i] = posixsubprocess_nul(entry)
		}
	}

	cwd, ok := posixsubprocess_ConvertCwd(ts, cwd_obj)
	if !ok {
		return NULL
	}

	extra_group_size := -2
	var extra_groups []uint32
	if !Is(extra_groups_packed, Py_None) {
		if !PyList_Check(extra_groups_packed) {
			PyErr_SetString(ts, PyExc_TypeError,
				"setgroups argument must be a list")
			return NULL
		}
		extra_group_size = PySequence_Size(ts, extra_groups_packed)
		if extra_group_size < 0 {
			return NULL
		}
		if extra_group_size > posixsubprocess_MAX_GROUPS {
			PyErr_SetString(ts, PyExc_ValueError, "too many extra_groups")
			return NULL
		}
		if extra_group_size > 0 {
			extra_groups = make([]uint32, extra_group_size)
		}
		for i := 0; i < extra_group_size; i++ {
			elem := PySequence_GetItem(ts, extra_groups_packed, i)
			if elem.IsNULL() {
				return NULL
			}
			if !PyLong_Check(elem) {
				PyErr_SetString(ts, PyExc_TypeError,
					"extra_groups must be integers")
				return NULL
			}
			var gid uint32
			if _Py_Gid_Converter(ts, elem, &gid) == 0 {
				PyErr_SetString(ts, PyExc_ValueError, "invalid group id")
				return NULL
			}
			extra_groups[i] = gid
		}
	}

	gid := ^uint32(0)
	if !Is(gid_object, Py_None) {
		if _Py_Gid_Converter(ts, gid_object, &gid) == 0 {
			return NULL
		}
	}

	uid := ^uint32(0)
	if !Is(uid_object, Py_None) {
		if _Py_Uid_Converter(ts, uid_object, &uid) == 0 {
			return NULL
		}
	}

	c_fds_to_keep, ok := convert_fds_to_keep_to_c(ts, py_fds_to_keep)
	if !ok {
		return NULL
	}

	if PySys_Audit(ts, "_posixsubprocess.fork_exec",
		executable_list, process_args, env_list) < 0 {
		return NULL
	}
	if sandboxDeniesExec(ts, NULL) {
		return NULL
	}
	// orochi: preexec_fn cannot call back into Python in a child of the
	// multithreaded Go runtime. Reject it before forking in the main
	// interpreter too, as CPython does within subinterpreters, once the
	// other arguments are checked.
	if !Is(preexec_fn, Py_None) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"preexec_fn not supported within subinterpreters")
		return NULL
	}
	if posixsubprocess_deniesHost(ts, exec_array, argv) {
		return NULL
	}
	settleAllFiles(ts) // orochi: dropped_files.go
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: the descriptors that the child gets are the code's,
		// held until it has its copies (sandbox_fds.go).
		release, keep, ok := sandbox_fork_exec_fds(ts, sb, close_fds != 0, c_fds_to_keep, errpipe_write,
			p2cread, p2cwrite, c2pread, c2pwrite, errread, errwrite, errpipe_read, errpipe_write)
		if !ok {
			return NULL
		}
		defer release()
		if close_fds == 0 {
			close_fds = 1
			c_fds_to_keep = keep
		}
	}

	var direntBuf []byte
	if close_fds != 0 {
		// The child cannot allocate the directory-entry buffer after
		// fork; 8192 bytes holds many linux_dirent64 or dirent records.
		direntBuf = make([]byte, 8192)
	}

	params := &posixsubprocessChildParams{
		execArray:       exec_array,
		argv:            argv,
		envp:            envp,
		cwd:             cwd,
		p2cread:         p2cread,
		p2cwrite:        p2cwrite,
		c2pread:         c2pread,
		c2pwrite:        c2pwrite,
		errread:         errread,
		errwrite:        errwrite,
		errpipe_read:    errpipe_read,
		errpipe_write:   errpipe_write,
		close_fds:       close_fds != 0,
		restore_signals: restore_signals != 0,
		call_setsid:     call_setsid != 0,
		pgid_to_set:     pgid_to_set,
		gid:             gid,
		extraGroupSize:  extra_group_size,
		extraGroups:     extra_groups,
		uid:             uid,
		child_umask:     child_umask,
		fdsToKeep:       c_fds_to_keep,
		maxFD:           posixsubprocess_max_fd(),
		direntBuf:       direntBuf,
	}

	params.nofile, params.restoreNofile = nofile_restore()
	params.runtimeFds = runtime_child_fds()
	params.signals = exec_child_signals_of(ts)

	pid, errno := do_fork_exec(params)
	if errno != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, errno)
		return NULL
	}
	if pid == -1 {
		return NULL
	}
	return PyLong_FromLong(int64(pid)) // PyLong_FromPid
}

const subprocess_fork_exec__doc__ = "fork_exec($module, args, executable_list, close_fds, pass_fds, cwd,\n" +
	"          env, p2cread, p2cwrite, c2pread, c2pwrite, errread, errwrite,\n" +
	"          errpipe_read, errpipe_write, restore_signals, call_setsid,\n" +
	"          pgid_to_set, gid, extra_groups, uid, child_umask, preexec_fn,\n" +
	"          /)\n" +
	"--\n" +
	"\n" +
	"Spawn a fresh new child process.\n" +
	"\n" +
	"Fork a child process, close parent file descriptors as appropriate in\n" +
	"the child and duplicate the few that are needed before calling exec() in\n" +
	"the child process.\n" +
	"\n" +
	"If close_fds is True, close file descriptors 3 and higher, except those\n" +
	"listed in the sorted tuple pass_fds.\n" +
	"\n" +
	"The preexec_fn, if supplied, will be called immediately before closing\n" +
	"file descriptors and exec.\n" +
	"\n" +
	"WARNING: preexec_fn is NOT SAFE if your application uses threads.\n" +
	"         It may trigger infrequent, difficult to debug deadlocks.\n" +
	"\n" +
	"If an error occurs in the child process before the exec, it is\n" +
	"serialized and written to the errpipe_write fd per subprocess.py.\n" +
	"\n" +
	"Returns: the child process's PID.\n" +
	"\n" +
	"Raises: Only on an error in the parent process."

// subprocess_fork_exec is the clinic wrapper of fork_exec (METH_FASTCALL).
func subprocess_fork_exec(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "fork_exec", len(args), 22, 22) {
		return NULL
	}
	process_args := args[0]
	executable_list := args[1]
	close_fds := PyObject_IsTrue(ts, args[2])
	if close_fds < 0 {
		return NULL
	}
	if !PyTuple_Check(args[3]) {
		_PyArg_BadArgument(ts, "fork_exec", "argument 4", "tuple", args[3])
		return NULL
	}
	py_fds_to_keep := args[3]
	cwd_obj := args[4]
	env_list := args[5]
	p2cread := PyLong_AsInt(ts, args[6])
	if p2cread == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	p2cwrite := PyLong_AsInt(ts, args[7])
	if p2cwrite == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	c2pread := PyLong_AsInt(ts, args[8])
	if c2pread == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	c2pwrite := PyLong_AsInt(ts, args[9])
	if c2pwrite == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	errread := PyLong_AsInt(ts, args[10])
	if errread == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	errwrite := PyLong_AsInt(ts, args[11])
	if errwrite == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	errpipe_read := PyLong_AsInt(ts, args[12])
	if errpipe_read == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	errpipe_write := PyLong_AsInt(ts, args[13])
	if errpipe_write == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	restore_signals := PyObject_IsTrue(ts, args[14])
	if restore_signals < 0 {
		return NULL
	}
	call_setsid := PyObject_IsTrue(ts, args[15])
	if call_setsid < 0 {
		return NULL
	}
	pgid_to_set := PyLong_AsInt(ts, args[16]) // PyLong_AsPid
	if pgid_to_set == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	child_umask := PyLong_AsInt(ts, args[20])
	if child_umask == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return subprocess_fork_exec_impl(ts, module, process_args, executable_list,
		close_fds, py_fds_to_keep, cwd_obj, env_list,
		p2cread, p2cwrite, c2pread, c2pwrite, errread, errwrite,
		errpipe_read, errpipe_write, restore_signals, call_setsid,
		pgid_to_set, args[17], args[18], args[19], child_umask, args[21])
}

const posixsubprocess_module_doc = "A POSIX helper for the subprocess module."

var posixsubprocess_methods = []PyMethodDef{
	{MlName: "fork_exec", MlMeth: methFastcall(subprocess_fork_exec), MlFlags: METH_FASTCALL, MlDoc: subprocess_fork_exec__doc__},
}

// _posixsubprocessmodule is the definition of the _posixsubprocess module.
var _posixsubprocessmodule = PyModuleDef{
	MName:    "_posixsubprocess",
	MDoc:     posixsubprocess_module_doc,
	MMethods: posixsubprocess_methods,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__posixsubprocess makes the _posixsubprocess module.
func PyInit__posixsubprocess(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_posixsubprocessmodule)
}

func init() {
	PyImport_AppendInittab("_posixsubprocess", PyInit__posixsubprocess)
}

// sandbox_fork_exec_fds checks that the descriptors fds and fdsToKeep (the
// pass_fds) that fork_exec gives the child are the code's, in a sandbox,
// and holds them until the function that it returns is called
// (sandbox_fds.go); it raises OSError (EBADF) for another. Without
// close_fds, the child would inherit every inheritable descriptor of the
// process, the host's included: it returns the descriptors that the child
// keeps then, the code's inheritable ones (held too), for fork_exec to
// close the others as with close_fds.
func sandbox_fork_exec_fds(ts *ThreadState, sb *Sandbox, closeFds bool, fdsToKeep []int, errpipe_write int,
	fds ...int) (func(), []int, bool) {
	var held []int
	release := func() {
		for _, fd := range held {
			sb.fds.done(fd)
		}
	}
	for _, list := range [][]int{fds, fdsToKeep} {
		for _, fd := range list {
			if fd == -1 {
				continue
			}
			if !sb.fds.use(fd) {
				release()
				ts.errno = int(unix.EBADF) | sandboxErrnoFlag
				PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
				return nil, nil, false
			}
			held = append(held, fd)
		}
	}
	if closeFds {
		return release, nil, true
	}
	keep := map[int]bool{errpipe_write: true}
	for _, fd := range fdsToKeep {
		keep[fd] = true
	}
	for _, fd := range sb.fds.inRange(3, math.MaxInt32) {
		if keep[fd] {
			continue
		}
		if !sb.fds.use(fd) {
			continue
		}
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC != 0 {
			sb.fds.done(fd)
			continue
		}
		held = append(held, fd)
		keep[fd] = true
	}
	sorted := make([]int, 0, len(keep))
	for fd := range keep {
		sorted = append(sorted, fd)
	}
	sort.Ints(sorted)
	return release, sorted, true
}
