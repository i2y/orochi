//go:build darwin || linux

// os.posix_spawn and os.posix_spawnp of Modules/posixmodule.c of CPython
// 3.15.3 (parse_posix_spawn_flags, parse_file_actions, py_posix_spawn),
// with their Argument Clinic wrappers of Modules/clinic/posixmodule.c.h,
// and os.spawnv, os.spawnve, os.spawnvp and os.spawnvpe, which CPython's
// Lib/os.py makes from os.fork.
//
// orochi:
//   - The new process. CPython calls the C library's posix_spawn, and the
//     program starts with the process's state as it is. In orochi that
//     state is partly Go's (the actions of the signals, the masks, the soft
//     RLIMIT_NOFILE: see posixmodule_exec_unix.go), and posix_spawn cannot
//     give a child all of the state that CPython's has: no attribute makes
//     it ignore a signal or sets a limit. So posix_spawn_run forks as
//     _posixsubprocess does (posixsubprocess_unix.go), and the child, which
//     only makes system calls, takes that state and then does what
//     posix_spawn does. On darwin it is posix_spawn itself, with
//     POSIX_SPAWN_SETEXEC, which replaces the calling process, but for
//     the file actions (posixmodule_spawn_darwin.go); on linux, where
//     posix_spawn is a function of the C library over fork and execve too,
//     the child follows its documentation (posixmodule_spawn_linux.go).
//   - The error of a child that cannot start the program comes back through
//     a pipe that execve closes. Its descriptor is one that no file action
//     names, so that the actions find the descriptors as posix_spawn does.
//   - spawnv, spawnve, spawnvp and spawnvpe. A Go program cannot go on
//     running in a forked child, so the module has no fork, and Lib/os.py
//     makes no spawn functions. The module has them instead, with P_WAIT,
//     P_NOWAIT and P_NOWAITO, which CPython's posix does not have, and
//     Lib/os.py builds spawnl, spawnle, spawnlp and spawnlpe on them, as on
//     Windows. They behave as the functions of Lib/os.py do: what the child
//     would do in Python before it calls execve (the conversion of the
//     arguments, the search of PATH, the audit events of os.exec) is done in
//     the parent, and when it fails, or no program starts, the child exits
//     with status 127. So the os.exec events of spawnvp come for every
//     directory of PATH before the first is tried. The callables of
//     os.register_at_fork are not called: no Python code runs in the child.
//   - In a sandbox with Exec, the child has the descriptors of the code and
//     none of the host's, as the children of _posixsubprocess
//     (sandbox_fork_exec_fds).

package vm

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// enum posix_spawn_file_actions_identifier
const (
	POSIX_SPAWN_OPEN      = 0
	POSIX_SPAWN_CLOSE     = 1
	POSIX_SPAWN_DUP2      = 2
	POSIX_SPAWN_CLOSEFROM = 3 // HAVE_POSIX_SPAWN_FILE_ACTIONS_ADDCLOSEFROM_NP
)

// posix_spawn_file_action is a file action: tag is one of
// POSIX_SPAWN_OPEN, POSIX_SPAWN_CLOSE, POSIX_SPAWN_DUP2 and
// POSIX_SPAWN_CLOSEFROM.
type posix_spawn_file_action struct {
	tag   int
	fd    int
	newfd int
	path  *byte
	oflag int
	mode  uint32
}

// posix_spawn_file_actions_t is the file actions of posix_spawn, which the
// child does in order. orochi: the C library's functions for it return
// their error number, as here.
type posix_spawn_file_actions_t struct {
	actions []posix_spawn_file_action
	// The descriptors that the actions name; the ones that they make; and
	// the ones that they duplicate without having made them.
	fds, targets, sources []int
}

func posix_spawn_file_actions_init(actions *posix_spawn_file_actions_t) int { return 0 }

func posix_spawn_file_actions_destroy(actions *posix_spawn_file_actions_t) {}

func posix_spawn_file_actions_addopen(actions *posix_spawn_file_actions_t, fd int, path string, oflag int, mode uint32) int {
	if !posix_spawn_valid_fd(fd) {
		return int(unix.EBADF)
	}
	actions.actions = append(actions.actions, posix_spawn_file_action{tag: POSIX_SPAWN_OPEN, fd: fd,
		path: posixsubprocess_nul(path), oflag: oflag, mode: mode})
	return 0
}

func posix_spawn_file_actions_addclose(actions *posix_spawn_file_actions_t, fd int) int {
	if !posix_spawn_valid_fd(fd) {
		return int(unix.EBADF)
	}
	actions.actions = append(actions.actions, posix_spawn_file_action{tag: POSIX_SPAWN_CLOSE, fd: fd})
	return 0
}

func posix_spawn_file_actions_adddup2(actions *posix_spawn_file_actions_t, fd, newfd int) int {
	if !posix_spawn_valid_fd(fd) || !posix_spawn_valid_fd(newfd) {
		return int(unix.EBADF)
	}
	actions.actions = append(actions.actions, posix_spawn_file_action{tag: POSIX_SPAWN_DUP2, fd: fd, newfd: newfd})
	return 0
}

func posix_spawn_file_actions_addclosefrom_np(actions *posix_spawn_file_actions_t, from int) int {
	if !posix_spawn_valid_fd(from) {
		return int(unix.EBADF)
	}
	actions.actions = append(actions.actions, posix_spawn_file_action{tag: POSIX_SPAWN_CLOSEFROM, fd: from})
	return 0
}

// parse_posix_spawn_flags sets *attrp from the keyword arguments of
// posix_spawn: 0, or -1 with an exception and *attrp destroyed.
func parse_posix_spawn_flags(ts *ThreadState, module Value, func_name string, setpgroup Value,
	resetids int, setsid int, setsigmask Value, setsigdef Value, scheduler Value, attrp *posix_spawnattr_t) int {
	all_flags := 0

	// check raises the error of a posix_spawnattr function, which returns
	// its error number.
	check := func(errno int) bool {
		if errno != 0 {
			ts.errno = errno
			posix_error(ts)
			return false
		}
		return true
	}

	if !check(posix_spawnattr_init(attrp)) {
		return -1
	}

	if !setpgroup.IsNULL() && !Is(setpgroup, Py_None) {
		var pgid int
		if !pid_t_converter(ts, setpgroup, &pgid) {
			goto fail
		}
		if !check(posix_spawnattr_setpgroup(attrp, pgid)) {
			goto fail
		}
		all_flags |= POSIX_SPAWN_SETPGROUP
	}

	if resetids != 0 {
		all_flags |= POSIX_SPAWN_RESETIDS
	}

	if setsid != 0 {
		all_flags |= POSIX_SPAWN_SETSID
	}

	if !setsigmask.IsNULL() {
		var set sigset_t
		if _Py_Sigset_Converter(ts, setsigmask, &set) == 0 {
			goto fail
		}
		if !check(posix_spawnattr_setsigmask(attrp, set)) {
			goto fail
		}
		all_flags |= POSIX_SPAWN_SETSIGMASK
	}

	if !setsigdef.IsNULL() {
		var set sigset_t
		if _Py_Sigset_Converter(ts, setsigdef, &set) == 0 {
			goto fail
		}
		if !check(posix_spawnattr_setsigdefault(attrp, set)) {
			goto fail
		}
		all_flags |= POSIX_SPAWN_SETSIGDEF
	}

	if !scheduler.IsNULL() && !Is(scheduler, Py_None) {
		// orochi: with POSIX_SPAWN_SETSCHEDULER, which darwin lacks
		// (posixmodule_spawn_linux.go).
		if posix_spawn_scheduler(ts, module, scheduler, attrp, &all_flags) < 0 {
			goto fail
		}
	}

	if !check(posix_spawnattr_setflags(attrp, all_flags)) {
		goto fail
	}

	return 0

fail:
	posix_spawnattr_destroy(attrp)
	return -1
}

// parse_file_actions sets *file_actionsp from the file_actions argument of
// posix_spawn: 0, or -1 with an exception and *file_actionsp destroyed.
// orochi: C's temp_buffer keeps the paths for old versions of the C
// library, which do not copy them; here they are Go's.
func parse_file_actions(ts *ThreadState, file_actions Value, file_actionsp *posix_spawn_file_actions_t) int {
	seq := PySequence_Fast(ts, file_actions,
		"file_actions must be a sequence or None")
	if seq.IsNULL() {
		return -1
	}

	check := func(errno int) bool {
		if errno != 0 {
			ts.errno = errno
			posix_error(ts)
			return false
		}
		return true
	}

	if !check(posix_spawn_file_actions_init(file_actionsp)) {
		return -1
	}

	for i := 0; i < len(PySequence_Fast_ITEMS(seq)); i++ {
		file_action := PySequence_Fast_ITEMS(seq)[i]
		if !PyTuple_Check(file_action) || PyTuple_GET_SIZE(asTuple(file_action)) == 0 {
			PyErr_SetString(ts, PyExc_TypeError,
				"Each file_actions element must be a non-empty tuple")
			goto fail
		}
		tag := PyLong_AsLong(ts, PyTuple_GET_ITEM(asTuple(file_action), 0))
		if tag == -1 && PyErr_Occurred(ts) != nil {
			goto fail
		}

		/* Populate the file_actions object */
		var tag_obj Value
		switch {
		case tag == POSIX_SPAWN_OPEN:
			var fd, oflag int
			var path Value
			var mode uint64
			if !PyArg_ParseTuple(ts, asTuple(file_action), "OiO&ik"+
				";A open file_action tuple must have 5 elements",
				&tag_obj, &fd, PyUnicode_FSConverter, &path,
				&oflag, &mode) {
				goto fail
			}
			if !check(posix_spawn_file_actions_addopen(file_actionsp,
				fd, PyBytes_AS_STRING(path), oflag, uint32(mode))) {
				goto fail
			}
			file_actionsp.targets = append(file_actionsp.targets, fd)
			file_actionsp.fds = append(file_actionsp.fds, fd)
		case tag == POSIX_SPAWN_CLOSE:
			var fd int
			if !PyArg_ParseTuple(ts, asTuple(file_action), "Oi"+
				";A close file_action tuple must have 2 elements",
				&tag_obj, &fd) {
				goto fail
			}
			if !check(posix_spawn_file_actions_addclose(file_actionsp, fd)) {
				goto fail
			}
			file_actionsp.fds = append(file_actionsp.fds, fd)
		case tag == POSIX_SPAWN_DUP2:
			var fd1, fd2 int
			if !PyArg_ParseTuple(ts, asTuple(file_action), "Oii"+
				";A dup2 file_action tuple must have 3 elements",
				&tag_obj, &fd1, &fd2) {
				goto fail
			}
			if !check(posix_spawn_file_actions_adddup2(file_actionsp, fd1, fd2)) {
				goto fail
			}
			if !slices.Contains(file_actionsp.targets, fd1) {
				file_actionsp.sources = append(file_actionsp.sources, fd1)
			}
			file_actionsp.targets = append(file_actionsp.targets, fd2)
			file_actionsp.fds = append(file_actionsp.fds, fd1, fd2)
		case tag == POSIX_SPAWN_CLOSEFROM && HAVE_POSIX_SPAWN_FILE_ACTIONS_ADDCLOSEFROM_NP:
			var fd int
			if !PyArg_ParseTuple(ts, asTuple(file_action), "Oi"+
				";A closefrom file_action tuple must have 2 elements",
				&tag_obj, &fd) {
				goto fail
			}
			if !check(posix_spawn_file_actions_addclosefrom_np(file_actionsp, fd)) {
				goto fail
			}
		default:
			PyErr_SetString(ts, PyExc_TypeError,
				"Unknown file_actions identifier")
			goto fail
		}
	}

	return 0

fail:
	posix_spawn_file_actions_destroy(file_actionsp)
	return -1
}

// py_posix_spawn is os.posix_spawn, and os.posix_spawnp when
// use_posix_spawnp.
func py_posix_spawn(ts *ThreadState, use_posix_spawnp bool, module Value, path *path_t, argv Value,
	env Value, file_actions Value, setpgroup Value, resetids int, setsid int, setsigmask Value,
	setsigdef Value, scheduler Value) Value {
	func_name := "posix_spawn"
	if use_posix_spawnp {
		func_name = "posix_spawnp"
	}
	var argvlist, envlist []string
	var file_actions_buf posix_spawn_file_actions_t
	var attr posix_spawnattr_t
	var argc, envc int
	var child *posix_spawn_child
	var pid, err_code int

	/* posix_spawn and posix_spawnp have three arguments: (path, argv, env), where
	   argv is a list or tuple of strings and env is a dictionary
	   like posix.environ. */

	if !PyList_Check(argv) && !PyTuple_Check(argv) {
		PyErr_Format(ts, PyExc_TypeError,
			"%s: argv must be a tuple or list", func_name)
		return NULL
	}
	argc = PySequence_Size(ts, argv)
	if argc < 1 {
		PyErr_Format(ts, PyExc_ValueError,
			"%s: argv must not be empty", func_name)
		return NULL
	}

	if !PyMapping_Check(env) && !Is(env, Py_None) {
		PyErr_Format(ts, PyExc_TypeError,
			"%s: environment must be a mapping object or None", func_name)
		return NULL
	}

	if !scheduler.IsNULL() && !PyTuple_Check(scheduler) && !Is(scheduler, Py_None) {
		PyErr_Format(ts, PyExc_TypeError,
			"%s: scheduler must be a tuple or None", func_name)
		return NULL
	}

	argvlist = parse_arglist(ts, argv, &argc)
	if argvlist == nil {
		return NULL
	}
	if argvlist[0] == "" {
		PyErr_Format(ts, PyExc_ValueError,
			"%s: argv first element cannot be empty", func_name)
		return NULL
	}

	if Is(env, Py_None) {
		envlist = posix_environ(ts)
	} else {
		envlist = parse_envlist(ts, env, &envc)
		if envlist == nil {
			return NULL
		}
	}

	if !file_actions.IsNULL() && !Is(file_actions, Py_None) {
		if parse_file_actions(ts, file_actions, &file_actions_buf) != 0 {
			return NULL
		}
		defer posix_spawn_file_actions_destroy(&file_actions_buf)
	}

	if parse_posix_spawn_flags(ts, module, func_name, setpgroup, resetids, setsid,
		setsigmask, setsigdef, scheduler, &attr) != 0 {
		return NULL
	}
	defer posix_spawnattr_destroy(&attr)

	if PySys_Audit(ts, "os.posix_spawn", path.object, argv, env) < 0 {
		return NULL
	}
	if sandboxDeniesExec(ts, path.object) {
		return NULL
	}
	child = posix_spawn_child_new(ts, argvlist, envlist)
	child.paths = []*byte{posixsubprocess_nul(*path.narrow)}
	if use_posix_spawnp && !strings.Contains(*path.narrow, "/") {
		for _, dir := range posix_spawn_PATH(ts) {
			child.paths = append(child.paths, posixsubprocess_nul(dir+"/"+*path.narrow))
		}
	}
	if posixsubprocess_deniesHost(ts, child.paths, child.argv) {
		return NULL
	}
	settleAllFiles(ts) // orochi: dropped_files.go

	child.actions = &file_actions_buf
	child.attr = &attr
	if sb := ts.interp.sandbox; sb != nil {
		release, ok := child.sandbox_fds(ts, sb, file_actions_buf.sources)
		if !ok {
			return NULL
		}
		defer release()
	}

	// orochi: as in C, the GIL is held until the child has started the
	// program.
	for collected := false; ; collected = true {
		if use_posix_spawnp {
			pid, err_code = posix_spawnp(ts, child, *path.narrow)
		} else {
			child.paths = []*byte{posixsubprocess_nul(*path.narrow)}
			pid, err_code = posix_spawn_run(child)
		}
		ts.errno = err_code
		if err_code == 0 || collected || !collectDescriptors(ts) { // orochi: dropped_files.go
			break
		}
	}

	if err_code != 0 {
		ts.errno = err_code
		PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, ts.errno, path.object)
		return NULL
	}
	return PyLong_FromLong(int64(pid)) // PyLong_FromPid
}

/* --- the child ------------------------------------------------------------ */

// posix_spawn_child is what the child of posix_spawn_run reads after fork,
// all of it allocated in the parent.
type posix_spawn_child struct {
	// The programs to try, in order; none for a child that only exits. fd
	// is the program instead when it is not -1 (linux's fexecve).
	paths []*byte
	fd    int
	argv  []*byte
	envp  []*byte

	// posix_spawn's; nil for the spawn functions.
	actions *posix_spawn_file_actions_t
	attr    *posix_spawnattr_t

	// The state that the process has for Python (posixmodule_exec_unix.go).
	signals exec_child_signals
	// The RLIMIT_NOFILE to set, if restoreNofile (fdlimit_unix.go).
	restoreNofile bool
	nofile        unix.Rlimit

	// The pipe for the error number of a child that starts no program, or
	// -1; pipeFds is the descriptor alone, for the closes that spare it.
	errpipe int
	pipeFds []int
	errno   int32

	// The descriptors of the sandbox's code, sorted: the child closes the
	// others from 3 on, if closeFds.
	closeFds bool
	keepFds  []int

	maxFD     int
	direntBuf []byte

	runtimeFds []int // startup_fds_unix.go

	pid int32 // where posix_spawn stores a pid (darwin)
}

// posix_spawn_child_new returns a child with the arguments argv and the
// environment envp, and the state of the process as Python sees it.
func posix_spawn_child_new(ts *ThreadState, argv, envp []string) *posix_spawn_child {
	child := &posix_spawn_child{
		fd:      -1,
		argv:    make([]*byte, len(argv)+1),
		envp:    make([]*byte, len(envp)+1),
		errpipe: -1,
		maxFD:   posixsubprocess_max_fd(),
		// As fork_exec's (posixsubprocess_unix.go).
		direntBuf: make([]byte, 8192),
	}
	for i, arg := range argv {
		child.argv[i] = posixsubprocess_nul(arg)
	}
	for i, entry := range envp {
		child.envp[i] = posixsubprocess_nul(entry)
	}
	child.signals = exec_child_signals_of(ts)
	child.nofile, child.restoreNofile = nofile_restore()
	child.runtimeFds = runtime_child_fds()
	return child
}

// sandbox_fds gives the child the descriptors of the code of sb alone, held
// until release is called: it closes the others from 3 on. It raises
// OSError (EBADF) when a descriptor of sources, which a file action
// duplicates, is not the code's. orochi: see sandbox_fork_exec_fds.
func (child *posix_spawn_child) sandbox_fds(ts *ThreadState, sb *Sandbox, sources []int) (release func(), ok bool) {
	var held []int
	release = func() {
		for _, fd := range held {
			sb.fds.done(fd)
		}
	}
	for _, fd := range sources {
		if !sb.fds.use(fd) {
			release()
			ts.errno = int(unix.EBADF) | sandboxErrnoFlag
			PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			return nil, false
		}
		held = append(held, fd)
	}
	for _, fd := range sb.fds.inRange(3, math.MaxInt32) {
		if sb.fds.use(fd) {
			held = append(held, fd)
			child.keepFds = append(child.keepFds, fd)
		}
	}
	child.closeFds = true
	return release, true
}

// posix_spawn_pipe makes the pipe of the child's error: close-on-exec
// descriptors from 3 on that are not in fds, the ones that file actions
// name.
func posix_spawn_pipe(fds []int) (r, w int, errno int) {
	var p [2]int
	// As os.Pipe does where there is no pipe2: no child is forked between
	// the pipe and its close-on-exec flags.
	syscall.ForkLock.RLock()
	err := unix.Pipe(p[:])
	if err == nil {
		unix.CloseOnExec(p[0])
		unix.CloseOnExec(p[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return -1, -1, posix_errno(err)
	}
	for i := range p {
		next := p[i]
		for next < 3 || slices.Contains(fds, next) {
			next = max(next+1, 3)
		}
		for next != p[i] {
			fd, err := unix.FcntlInt(uintptr(p[i]), unix.F_DUPFD_CLOEXEC, next)
			if err != nil {
				unix.Close(p[0])
				unix.Close(p[1])
				return -1, -1, posix_errno(err)
			}
			unix.Close(p[i])
			p[i] = fd
			next = fd
			for slices.Contains(fds, next) {
				next++
			}
		}
	}
	return p[0], p[1], 0
}

// posix_spawn_run starts child and waits until its program has started. It
// returns the child's pid and 0, or -1 and the error number of what failed,
// after it has reaped the child.
func posix_spawn_run(child *posix_spawn_child) (int, int) {
	r, w, errno := posix_spawn_pipe(child.actions.fds)
	if errno != 0 {
		return -1, errno
	}
	child.errpipe = w
	child.pipeFds = []int{w}
	keep := child.keepFds
	if child.closeFds {
		child.keepFds = append(append([]int(nil), keep...), w)
		slices.Sort(child.keepFds)
	}
	pid, errno := posix_spawn_fork(child)
	child.keepFds = keep
	unix.Close(w)
	if errno != 0 {
		unix.Close(r)
		return -1, errno
	}

	var buf [4]byte
	n := 0
	for n < len(buf) {
		m, err := unix.Read(r, buf[n:])
		if err == unix.EINTR {
			continue
		}
		if err != nil || m <= 0 {
			break
		}
		n += m
	}
	unix.Close(r)
	if n < len(buf) {
		return pid, 0 // the program has started
	}
	for {
		if _, err := unix.Wait4(pid, nil, 0, nil); err != unix.EINTR {
			break
		}
	}
	return -1, int(binary.NativeEndian.Uint32(buf[:]))
}

// posix_spawn_fork forks and runs the program of child in the child, as
// do_fork_exec does (posixsubprocess_unix.go). It returns the child's pid,
// or -1 and errno.
//
//go:norace
func posix_spawn_fork(child *posix_spawn_child) (int, int) {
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

	// The child. orochi: it goes on in steps, one after the other, so that
	// their frames fit in the stack that a nosplit function has.
	posix_spawn_child_state(child)
	if child.attr != nil {
		errno = posix_spawn_child_attributes(child)
		if errno == 0 {
			errno = posix_spawn_child_actions(child)
		}
		if errno == 0 {
			errno = posix_spawn_child_program(child)
		}
	} else {
		posix_spawn_child_execve(child)
	}
	posix_spawn_child_fail(child, errno)
	return -1, 0 // unreachable: the child execs or exits
}

// posix_spawn_child_state gives the child the state that the process has for
// Python. As child_exec, the functions of the child must not allocate, take
// a lock or schedule.
//
//go:norace
//go:noinline
//go:nosplit
func posix_spawn_child_state(child *posix_spawn_child) {
	// Go's runtime blocked the signals in BeforeFork: clear its handlers
	// and give the thread its mask back, as child_exec does.
	posixsubprocess_runtime_AfterForkInChild()
	runtime_child_close(child.runtimeFds)
	child.signals.apply()
	if child.closeFds {
		posixsubprocess_close_open_fds(3, child.keepFds, child.maxFD, child.direntBuf)
	}
	if child.restoreNofile {
		posixsubprocess_child_setrlimit_nofile(&child.nofile)
	}
}

// posix_spawn_child_fail ends a child that has started no program: it
// writes the error number to errpipe and exits with 127.
//
//go:norace
//go:noinline
//go:nosplit
func posix_spawn_child_fail(child *posix_spawn_child, errno int) {
	if child.errpipe != -1 {
		child.errno = int32(errno)
		child_write(child.errpipe, unsafe.Pointer(&child.errno), 4)
	}
	for {
		posixsubprocess_child_exit(127)
	}
}

// posix_spawn_child_actions does the file actions of child in the child and
// returns the error number of the one that fails.
//
//go:norace
//go:noinline
//go:nosplit
func posix_spawn_child_actions(child *posix_spawn_child) int {
	for i := range child.actions.actions {
		if errno := posix_spawn_child_action(child, &child.actions.actions[i]); errno != 0 {
			return errno
		}
	}
	return 0
}

// posix_spawn_child_action does the file action act in the child and
// returns its error number.
//
//go:norace
//go:noinline
//go:nosplit
func posix_spawn_child_action(child *posix_spawn_child, act *posix_spawn_file_action) int {
	switch act.tag {
	case POSIX_SPAWN_CLOSE:
		if errno := posixsubprocess_child_close(act.fd); errno != 0 && !posix_spawn_close_ignored {
			return errno
		}
	case POSIX_SPAWN_OPEN:
		fd, errno := posix_spawn_child_open(act)
		if errno != 0 {
			return errno
		}
		if fd != act.fd {
			if errno := posixsubprocess_child_dup2(fd, act.fd); errno != 0 {
				return errno
			}
			posixsubprocess_child_close(fd)
		}
	case POSIX_SPAWN_DUP2:
		if act.fd == act.newfd {
			return posix_spawn_child_dup_self(act.fd)
		}
		return posixsubprocess_child_dup2(act.fd, act.newfd)
	case POSIX_SPAWN_CLOSEFROM:
		// orochi: the pipe of the error stays; execve closes it.
		posixsubprocess_close_open_fds(act.fd, child.pipeFds, child.maxFD, child.direntBuf)
	}
	return 0
}

// posix_spawn_child_execve tries the programs of child in order, as the
// search of PATH does: it goes on to the next one after any error, and
// returns when none has started.
//
//go:norace
//go:noinline
//go:nosplit
func posix_spawn_child_execve(child *posix_spawn_child) {
	if child.fd != -1 {
		posix_spawn_child_fexecve(child.fd, &child.argv[0], &child.envp[0])
		return
	}
	for _, path := range child.paths {
		posixsubprocess_child_execve(path, &child.argv[0], &child.envp[0])
	}
}

// posix_spawn_PATH returns the directories of the variable PATH of the
// interpreter's environment, which is C's environ in orochi, or those of
// the C library's default when it has none.
func posix_spawn_PATH(ts *ThreadState) []string {
	path := posix_spawn_DEFPATH
	for _, entry := range posix_environ(ts) {
		if value, ok := strings.CutPrefix(entry, "PATH="); ok {
			path = value
			break
		}
	}
	return strings.Split(path, ":")
}

/* --- spawnv, spawnve, spawnvp and spawnvpe --------------------------------- */

// The modes of the spawn functions (Lib/os.py).
const (
	os_P_WAIT    = 0
	os_P_NOWAIT  = 1
	os_P_NOWAITO = os_P_NOWAIT
)

// spawn_func is the exec function that os_spawnvef's child calls.
type spawn_func int

const (
	spawn_execv spawn_func = iota
	spawn_execve
	spawn_execvp
	spawn_execvpe
)

// os_spawnvef is _spawnvef of Lib/os.py, the helper of the spawn functions.
// orochi: see the top of the file. env is NULL for the functions that take
// none.
func os_spawnvef(ts *ThreadState, module Value, mode, file, args, env Value, fn spawn_func) Value {
	// Internal helper; func is the exec*() function to use
	if !PyTuple_Check(args) && !PyList_Check(args) {
		PyErr_SetString(ts, PyExc_TypeError, "argv must be a tuple or a list")
		return NULL
	}
	ok := PyObject_IsTrue(ts, args)
	if ok > 0 {
		first := PySequence_GetItem(ts, args, 0)
		if first.IsNULL() {
			return NULL
		}
		ok = PyObject_IsTrue(ts, first)
	}
	if ok < 0 {
		return NULL
	}
	if ok == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "argv first element cannot be empty")
		return NULL
	}

	// pid = fork(): os_fork_impl's checks.
	interp := ts.interp
	if _PyInterpreterState_GetFinalizing(interp) != nil {
		PyErr_SetString(ts, PyExc_PythonFinalizationError,
			"can't fork at interpreter shutdown")
		return NULL
	}
	if !_PyInterpreterState_HasFeature(interp, Py_RTFLAGS_FORK) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"fork not supported for isolated subinterpreters")
		return NULL
	}
	if PySys_Audit(ts, "os.fork") < 0 {
		return NULL
	}
	if sandboxDeniesExec(ts, file) {
		return NULL
	}
	settleAllFiles(ts) // orochi: dropped_files.go

	// The child: func(file, args) or func(file, args, env), and _exit(127)
	// for any exception.
	child := spawn_child(ts, file, args, env, fn)
	if child == nil {
		PyErr_Clear(ts)
		child = posix_spawn_child_new(ts, nil, nil)
	}
	if posixsubprocess_deniesHost(ts, child.paths, child.argv) {
		return NULL
	}
	if sb := ts.interp.sandbox; sb != nil {
		release, ok := child.sandbox_fds(ts, sb, nil)
		if !ok {
			return NULL
		}
		defer release()
	}
	pid, errno := posix_spawn_fork(child)
	if errno != 0 {
		ts.errno = errno
		return posix_error(ts)
	}

	// Parent
	nowait := PyObject_RichCompareBool(ts, mode, PyLong_FromLong(os_P_NOWAIT), Py_EQ)
	if nowait < 0 {
		return NULL
	}
	if nowait > 0 {
		return PyLong_FromLong(int64(pid)) // Caller is responsible for waiting!
	}
	for {
		res := os_waitpid_impl(ts, module, pid, 0)
		if res.IsNULL() {
			return NULL
		}
		sts := PyTuple_GET_ITEM(asTuple(res), 1)
		if WIFSTOPPED(PyLong_AsInt(ts, sts)) != 0 {
			continue
		}
		return os_waitstatus_to_exitcode_impl(ts, module, sts)
	}
}

// spawn_child returns the child that calls the exec function fn of Lib/os.py
// or of the module with file, args and env, or nil with the exception that
// the function raises before it calls execve.
func spawn_child(ts *ThreadState, file, args, env Value, fn spawn_func) *posix_spawn_child {
	if (fn == spawn_execve || fn == spawn_execvpe) && Is(env, Py_None) {
		// if env is None: func(file, args)
		PyErr_SetString(ts, PyExc_TypeError, "missing required argument 'env'")
		return nil
	}
	name := "execv"
	allow_fd := false
	if !env.IsNULL() {
		name = "execve"
		allow_fd = PATH_HAVE_FEXECVE
	}

	files := []Value{file}
	if fn == spawn_execvp || fn == spawn_execvpe {
		var ok bool
		if files, ok = spawn_search(ts, file, env); !ok {
			return nil
		}
	}

	// The arguments and the environment, as os_execv_impl and
	// os_execve_impl convert them.
	convert := func() *posix_spawn_child {
		argc := PySequence_Size(ts, args)
		if argc < 1 {
			PyErr_SetString(ts, PyExc_ValueError, "argv must not be empty")
			return nil
		}
		if !env.IsNULL() && !PyMapping_Check(env) {
			PyErr_SetString(ts, PyExc_TypeError,
				"execve: environment must be a mapping object")
			return nil
		}
		argvlist := parse_arglist(ts, args, &argc)
		if argvlist == nil {
			return nil
		}
		if argvlist[0] == "" {
			PyErr_SetString(ts, PyExc_ValueError, "argv first element cannot be empty")
			return nil
		}
		var envlist []string
		if env.IsNULL() {
			envlist = posix_environ(ts)
		} else {
			var envc int
			if envlist = parse_envlist(ts, env, &envc); envlist == nil {
				return nil
			}
		}
		return posix_spawn_child_new(ts, argvlist, envlist)
	}

	var child *posix_spawn_child
	event_env := env
	if env.IsNULL() {
		event_env = Py_None
	}
	for _, f := range files {
		path := PATH_T_INITIALIZE_P(name, "path", false, false, false, allow_fd)
		ok := path_converter(ts, f, &path) != 0
		if ok && child == nil {
			child = convert()
			ok = child != nil
		}
		if ok {
			ok = PySys_Audit(ts, "os.exec", path.object, args, event_env) >= 0
		}
		if !ok {
			// _execvpe goes on to the next directory after an OSError;
			// another exception ends the search.
			if child == nil {
				return nil
			}
			if !PyErr_ExceptionMatches(ts, PyExc_OSError) {
				PyErr_Clear(ts)
				break
			}
			PyErr_Clear(ts)
			continue
		}
		if path.is_fd {
			child.fd = path.fd
			break
		}
		child.paths = append(child.paths, posixsubprocess_nul(*path.narrow))
	}
	return child
}

// spawn_search returns the files that _execvpe of Lib/os.py tries for file
// with the environment env (NULL: os.environ), or false with an exception.
func spawn_search(ts *ThreadState, file, env Value) ([]Value, bool) {
	os := PyImport_ImportModule(ts, "os")
	if os.IsNULL() {
		return nil, false
	}
	path := PyObject_GetAttrString(ts, os, "path")
	if path.IsNULL() {
		return nil, false
	}
	call := func(o Value, name string, args ...Value) Value {
		return PyObject_CallMethodObjArgs(ts, o, internedValue(ts, name), args...)
	}
	// if path.dirname(file): exec_func(file, *argrest)
	head := call(path, "dirname", file)
	if head.IsNULL() {
		return nil, false
	}
	switch PyObject_IsTrue(ts, head) {
	case -1:
		return nil, false
	case 1:
		return []Value{file}, true
	}
	if env.IsNULL() {
		if env = PyObject_GetAttrString(ts, os, "environ"); env.IsNULL() {
			return nil, false
		}
	}
	path_list := call(os, "get_exec_path", env)
	if path_list.IsNULL() {
		return nil, false
	}
	if file = call(os, "fsencode", file); file.IsNULL() {
		return nil, false
	}
	it := PyObject_GetIter(ts, path_list)
	if it.IsNULL() {
		return nil, false
	}
	var files []Value
	for {
		dir := PyIter_Next(ts, it)
		if dir.IsNULL() {
			return files, PyErr_Occurred(ts) == nil
		}
		if dir = call(os, "fsencode", dir); dir.IsNULL() {
			return nil, false
		}
		fullname := call(path, "join", dir, file)
		if fullname.IsNULL() {
			return nil, false
		}
		files = append(files, fullname)
	}
}

// The documentation of the spawn functions is that of Lib/os.py, after the
// signature that inspect reads.
const os_spawnv__doc__ = "spawnv($module, /, mode, file, args)\n" +
	"--\n" +
	"\n" +
	"spawnv(mode, file, args) -> integer\n" +
	"\n" +
	"Execute file with arguments from args in a subprocess.\n" +
	"If mode == P_NOWAIT return the pid of the process.\n" +
	"If mode == P_WAIT return the process's exit code if it exits normally;\n" +
	"otherwise return -SIG, where SIG is the signal that killed it. "

const os_spawnve__doc__ = "spawnve($module, /, mode, file, args, env)\n" +
	"--\n" +
	"\n" +
	"spawnve(mode, file, args, env) -> integer\n" +
	"\n" +
	"Execute file with arguments from args in a subprocess with the\n" +
	"specified environment.\n" +
	"If mode == P_NOWAIT return the pid of the process.\n" +
	"If mode == P_WAIT return the process's exit code if it exits normally;\n" +
	"otherwise return -SIG, where SIG is the signal that killed it. "

const os_spawnvp__doc__ = "spawnvp($module, /, mode, file, args)\n" +
	"--\n" +
	"\n" +
	"spawnvp(mode, file, args) -> integer\n" +
	"\n" +
	"Execute file (which is looked for along $PATH) with arguments from\n" +
	"args in a subprocess.\n" +
	"If mode == P_NOWAIT return the pid of the process.\n" +
	"If mode == P_WAIT return the process's exit code if it exits normally;\n" +
	"otherwise return -SIG, where SIG is the signal that killed it. "

const os_spawnvpe__doc__ = "spawnvpe($module, /, mode, file, args, env)\n" +
	"--\n" +
	"\n" +
	"spawnvpe(mode, file, args, env) -> integer\n" +
	"\n" +
	"Execute file (which is looked for along $PATH) with arguments from\n" +
	"args in a subprocess with the supplied environment.\n" +
	"If mode == P_NOWAIT return the pid of the process.\n" +
	"If mode == P_WAIT return the process's exit code if it exits normally;\n" +
	"otherwise return -SIG, where SIG is the signal that killed it. "

var (
	os_spawnv_parser   = _PyArg_Parser{keywords: []string{"mode", "file", "args"}, fname: "spawnv"}
	os_spawnve_parser  = _PyArg_Parser{keywords: []string{"mode", "file", "args", "env"}, fname: "spawnve"}
	os_spawnvp_parser  = _PyArg_Parser{keywords: []string{"mode", "file", "args"}, fname: "spawnvp"}
	os_spawnvpe_parser = _PyArg_Parser{keywords: []string{"mode", "file", "args", "env"}, fname: "spawnvpe"}
)

// os_spawn parses the arguments of the spawn function of parser, all of
// them required, and calls os_spawnvef.
func os_spawn(ts *ThreadState, module Value, args []Value, kwnames *TupleObject, parser *_PyArg_Parser, fn spawn_func) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	n := len(parser.keywords)
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
		/*minpos*/ n /*maxpos*/, n /*minkw*/, 0 /*varpos*/, false, argsbuf[:n])
	if args == nil {
		return NULL
	}
	env := NULL
	if n == 4 {
		env = args[3]
	}
	return os_spawnvef(ts, module, args[0], args[1], args[2], env, fn)
}

func os_spawnv(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return os_spawn(ts, module, args, kwnames, &os_spawnv_parser, spawn_execv)
}

func os_spawnve(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return os_spawn(ts, module, args, kwnames, &os_spawnve_parser, spawn_execve)
}

func os_spawnvp(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return os_spawn(ts, module, args, kwnames, &os_spawnvp_parser, spawn_execvp)
}

func os_spawnvpe(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return os_spawn(ts, module, args, kwnames, &os_spawnvpe_parser, spawn_execvpe)
}

/* --- Argument Clinic ------------------------------------------------------- */

const os_posix_spawn__doc__ = "posix_spawn($module, path, argv, env, /, *, file_actions=(),\n" +
	"            setpgroup=None, resetids=False, setsid=False,\n" +
	"            setsigmask=(), setsigdef=(), scheduler=None)\n" +
	"--\n" +
	"\n" +
	"Execute the program specified by path in a new process.\n" +
	"\n" +
	"  path\n" +
	"    Path of executable file.\n" +
	"  argv\n" +
	"    Tuple or list of strings.\n" +
	"  env\n" +
	"    Dictionary of strings mapping to strings.\n" +
	"  file_actions\n" +
	"    A sequence of file action tuples.\n" +
	"  setpgroup\n" +
	"    The pgroup to use with the POSIX_SPAWN_SETPGROUP flag.\n" +
	"  resetids\n" +
	"    If the value is `true` the POSIX_SPAWN_RESETIDS will be activated.\n" +
	"  setsid\n" +
	"    If the value is `true` the POSIX_SPAWN_SETSID or POSIX_SPAWN_SETSID_NP\n" +
	"    will be activated.\n" +
	"  setsigmask\n" +
	"    The sigmask to use with the POSIX_SPAWN_SETSIGMASK flag.\n" +
	"  setsigdef\n" +
	"    The sigmask to use with the POSIX_SPAWN_SETSIGDEF flag.\n" +
	"  scheduler\n" +
	"    A tuple with the scheduler policy (optional) and parameters."

const os_posix_spawnp__doc__ = "posix_spawnp($module, path, argv, env, /, *, file_actions=(),\n" +
	"             setpgroup=None, resetids=False, setsid=False,\n" +
	"             setsigmask=(), setsigdef=(), scheduler=None)\n" +
	"--\n" +
	"\n" +
	"Execute the program specified by path in a new process.\n" +
	"\n" +
	"  path\n" +
	"    Path of executable file.\n" +
	"  argv\n" +
	"    Tuple or list of strings.\n" +
	"  env\n" +
	"    Dictionary of strings mapping to strings.\n" +
	"  file_actions\n" +
	"    A sequence of file action tuples.\n" +
	"  setpgroup\n" +
	"    The pgroup to use with the POSIX_SPAWN_SETPGROUP flag.\n" +
	"  resetids\n" +
	"    If the value is `True` the POSIX_SPAWN_RESETIDS will be activated.\n" +
	"  setsid\n" +
	"    If the value is `True` the POSIX_SPAWN_SETSID or POSIX_SPAWN_SETSID_NP\n" +
	"    will be activated.\n" +
	"  setsigmask\n" +
	"    The sigmask to use with the POSIX_SPAWN_SETSIGMASK flag.\n" +
	"  setsigdef\n" +
	"    The sigmask to use with the POSIX_SPAWN_SETSIGDEF flag.\n" +
	"  scheduler\n" +
	"    A tuple with the scheduler policy (optional) and parameters."

var (
	os_posix_spawn_parser = _PyArg_Parser{keywords: []string{"", "", "", "file_actions", "setpgroup", "resetids",
		"setsid", "setsigmask", "setsigdef", "scheduler"}, fname: "posix_spawn"}
	os_posix_spawnp_parser = _PyArg_Parser{keywords: []string{"", "", "", "file_actions", "setpgroup", "resetids",
		"setsid", "setsigmask", "setsigdef", "scheduler"}, fname: "posix_spawnp"}
)

// posix_spawn_args parses the arguments of posix_spawn and posix_spawnp,
// whose clinic wrappers differ in their names only (Argument Clinic).
func posix_spawn_args(ts *ThreadState, use_posix_spawnp bool, module Value, args []Value, kwnames *TupleObject,
	parser *_PyArg_Parser) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [10]Value
	path := PATH_T_INITIALIZE_P(parser.fname, "path", false, false, false, false)
	resetids, setsid := 0, 0
	var opt [7]Value // the optional arguments: NULL when not given

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
		/*minpos*/ 3 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	defer path_cleanup(&path)
	if path_converter(ts, args[0], &path) == 0 {
		return NULL
	}
	argv := args[1]
	env := args[2]
	copy(opt[:], args[3:])
	if !opt[2].IsNULL() {
		if resetids = PyObject_IsTrue(ts, opt[2]); resetids < 0 {
			return NULL
		}
	}
	if !opt[3].IsNULL() {
		if setsid = PyObject_IsTrue(ts, opt[3]); setsid < 0 {
			return NULL
		}
	}
	return py_posix_spawn(ts, use_posix_spawnp, module, &path, argv, env, opt[0], opt[1],
		resetids, setsid, opt[4], opt[5], opt[6])
}

// os_posix_spawn is os.posix_spawn (HAVE_POSIX_SPAWN).
func os_posix_spawn(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return posix_spawn_args(ts, false, module, args, kwnames, &os_posix_spawn_parser)
}

// os_posix_spawnp is os.posix_spawnp (HAVE_POSIX_SPAWNP).
func os_posix_spawnp(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return posix_spawn_args(ts, true, module, args, kwnames, &os_posix_spawnp_parser)
}

// posix_spawn_methods are the methods of this file (posix_methods).
var posix_spawn_methods = []PyMethodDef{
	{MlName: "posix_spawn", MlMeth: methFastcallKw(os_posix_spawn), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_posix_spawn__doc__},
	{MlName: "posix_spawnp", MlMeth: methFastcallKw(os_posix_spawnp), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_posix_spawnp__doc__},
	{MlName: "spawnv", MlMeth: methFastcallKw(os_spawnv), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_spawnv__doc__},
	{MlName: "spawnve", MlMeth: methFastcallKw(os_spawnve), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_spawnve__doc__},
	{MlName: "spawnvp", MlMeth: methFastcallKw(os_spawnvp), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_spawnvp__doc__},
	{MlName: "spawnvpe", MlMeth: methFastcallKw(os_spawnvpe), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_spawnvpe__doc__},
}

// posix_add_spawn adds the modes of the spawn functions to the module m.
func posix_add_spawn(ts *ThreadState, m Value) int {
	for _, c := range []posix_int_constant{
		{"P_WAIT", os_P_WAIT}, {"P_NOWAIT", os_P_NOWAIT}, {"P_NOWAITO", os_P_NOWAITO},
	} {
		if PyModule_AddIntConstant(ts, m, c.name, c.value) != 0 {
			return -1
		}
	}
	return 0
}
