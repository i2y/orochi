//go:build darwin || linux

// The functions of Modules/posixmodule.c of CPython 3.15.3 that replace
// the process or wait for its children: os.execv and os.execve (with
// free_string_array, fsconvert_strdup, parse_envlist and parse_arglist),
// os.system, and os.wait, os.wait3, os.wait4 and os.waitid (with
// wait_helper), with their Argument Clinic wrappers of
// Modules/clinic/posixmodule.c.h. posixmodule_exec_darwin.go and
// posixmodule_exec_linux.go hold what differs between the platforms.
//
// orochi:
//   - Exec. CPython calls the C library's execv or execve, and the new
//     program starts with the process's state as it is: the signals that
//     the process ignores stay ignored (SIGPIPE and SIGXFSZ among them,
//     which CPython ignores at start-up), the ones it catches get their
//     default action (execve resets them), the calling thread's signal mask
//     and its pending signals stay, the descriptors without FD_CLOEXEC stay
//     open (PEP 446) and the resource limits are those of the process. In
//     orochi the process's state is partly Go's, and the state that Python
//     sees is partly the hub's (signalmodule_unix.go), so posix_exec gives
//     the process the state CPython would have before execve, and takes it
//     back when execve fails:
//       - the actions. The action of a signal as Python sees it
//         (sighub_c_disp, what PyOS_getsig returns) can differ from the
//         process's action: the hub catches a signal that a run blocks even
//         when Python ignores it, Go's runtime keeps its handler of SIGURG
//         and of the synchronous faults whatever Python sets. A signal that
//         Python ignores gets SIG_IGN; one that the process ignores and
//         Python does not gets SIG_DFL; the others are caught (execve resets
//         them) or SIG_DFL already.
//       - the mask. The hub has the masks (signalmodule_mask.go): the OS
//         thread that calls execve gets the one of the calling thread, so
//         that the new program starts with what signal.pthread_sigmask
//         reports, but for SIGURG, Go's preemption signal: on darwin,
//         syscall.Exec waits for the preemption signals that Go has sent
//         and its threads have not received, so a thread that blocks
//         SIGURG could make it wait forever, and a run of orochi never keeps
//         Go's SIGURG pending (signalmodule_unix.go). The signals that are
//         pending for the calling thread (sigpending) and that it blocks are
//         sent to the OS thread, so that the new program has them pending as
//         CPython's does.
//       - the descriptors. Go opens its own with O_CLOEXEC, as orochi opens
//         Python's non-inheritable ones (_Py_open, os.pipe): execve closes
//         them; nothing is to be done.
//       - the limits. Go raises the soft RLIMIT_NOFILE at start-up;
//         posix_exec gives the process the limit it started with before
//         execve, as syscall.Exec does, unless RLIMIT_NOFILE was set since
//         (fdlimit_unix.go), for execve by a path and linux's fexecve
//         alike. When execve fails, the process keeps the limit it started
//         with, as syscall.Exec leaves it, which is CPython's.
//       - the buffers. orochi keeps no data in Go below Python's io objects
//         (their writes are write(2) calls), so nothing is to be written
//         first; Python's own buffers are not flushed, as in CPython.
//     Other goroutines may run Go code meanwhile, as other threads of
//     CPython run C code: they see the actions that posix_exec gives for
//     as long as execve takes.
//   - System. CPython calls the C library's system(3); orochi calls
//     posix_system, written from POSIX and the manual pages. The process
//     ignores SIGINT and SIGQUIT while a call waits (sighub_system_ignore).
//     SIGCHLD is not blocked for the calling thread, as Go's runtime takes
//     the signals on any thread: its Python handler runs once for the shell
//     at the end of the call, as with the C library of linux; on darwin,
//     where CPython's main thread does not see the SIGCHLD of the shell when
//     the process has no other child, the hub leaves it out
//     (sighub_hold_chld). The shell has the environment of the time of the
//     call: another thread can change it as soon as the GIL is free. The
//     shell starts as a program of os.execv does (above), without pending
//     signals. The cancellation of the Run, which C does not have, kills
//     the shell (not what it started), as subprocess.run does when an
//     exception ends its wait.
//   - The waits that a signal interrupts in C (EINTR) are those of
//     waitpid_intr (posixmodule.go), which wait4_intr and waitid_intr
//     extend to wait3, wait4 and waitid.

package vm

import (
	"runtime"
	"slices"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// free_string_array frees an array made by parse_arglist or parse_envlist.
// orochi: Go collects it; this does nothing.
func free_string_array(array []string, count int) {}

// fsconvert_strdup converts o with PyUnicode_FSConverter: true and the
// bytes in *out, or false with an exception.
func fsconvert_strdup(ts *ThreadState, o Value, out *string) bool {
	var ub Value
	if PyUnicode_FSConverter(ts, o, &ub) == 0 {
		return false
	}
	*out = PyBytes_AS_STRING(ub)
	return true
}

// parse_envlist converts the mapping env to the "key=value" strings of
// execve's environment, with their count in *envc_ptr, or returns nil with
// an exception.
func parse_envlist(ts *ThreadState, env Value, envc_ptr *int) []string {
	var keys, vals Value

	i := PyMapping_Size(ts, env)
	if i < 0 {
		return nil
	}
	if i >= maxSsize/8 { // PyMem_NEW
		PyErr_NoMemory(ts)
		return nil
	}
	keys = PyMapping_Keys(ts, env)
	if keys.IsNULL() {
		return nil
	}
	vals = PyMapping_Values(ts, env)
	if vals.IsNULL() {
		return nil
	}
	if !PyList_Check(keys) || !PyList_Check(vals) {
		PyErr_Format(ts, PyExc_TypeError,
			"env.keys() or env.values() is not a list")
		return nil
	}
	envlist := []string{}

	for pos := 0; pos < i; pos++ {
		// The 'key' and 'val' must be strong references because of
		// possible side-effects by PyUnicode_FS{Converter,Decoder}().
		key := PyList_GetItemRef(ts, keys, pos)
		if key.IsNULL() {
			return nil
		}
		val := PyList_GetItemRef(ts, vals, pos)
		if val.IsNULL() {
			return nil
		}

		var key2, val2 Value
		if PyUnicode_FSConverter(ts, key, &key2) == 0 {
			return nil
		}
		if PyUnicode_FSConverter(ts, val, &val2) == 0 {
			return nil
		}
		k := PyBytes_AS_STRING(key2)
		if len(k) == 0 || indexByte(k[1:], '=') >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "illegal environment variable name")
			return nil
		}
		// PyBytes_FromFormat("%s=%s", ...): the FS converter refused
		// embedded null bytes, so %s takes the whole strings.
		keyval := PyBytes_FromStringAndSize(k + "=" + PyBytes_AS_STRING(val2))
		if keyval.IsNULL() {
			return nil
		}

		var entry string
		if !fsconvert_strdup(ts, keyval, &entry) {
			return nil
		}
		envlist = append(envlist, entry)
	}

	*envc_ptr = len(envlist)
	return envlist
}

// indexByte is strchr on a Go string: the index of c in s, or -1.
func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// parse_arglist converts the first *argc items of the list or tuple argv
// to execve's arguments, or returns nil with an exception (and *argc the
// count converted).
func parse_arglist(ts *ThreadState, argv Value, argc *int) []string {
	// PyMem_NEW(char *, *argc+1). orochi: the array grows with the items
	// got, as *argc is what the __len__ of a subclass says.
	const size = int(unsafe.Sizeof(uintptr(0)))
	if *argc >= maxSsize/size || allocTooLarge((*argc+1)*size) {
		*argc = 0
		PyErr_NoMemory(ts)
		return nil
	}
	var argvlist []string
	for i := 0; i < *argc; i++ {
		item := PySequence_GetItem(ts, argv, i) // PySequence_ITEM
		if item.IsNULL() {
			*argc = i
			return nil
		}
		var arg string
		if !fsconvert_strdup(ts, item, &arg) {
			*argc = i
			return nil
		}
		argvlist = append(argvlist, arg)
	}
	return argvlist
}

// os_execv_impl is os.execv (HAVE_EXECV).
func os_execv_impl(ts *ThreadState, module Value, path *path_t, argv Value) Value {
	var argvlist []string
	var argc int

	interp := ts.interp
	if !_PyInterpreterState_HasFeature(interp, Py_RTFLAGS_EXEC) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"exec not supported for isolated subinterpreters")
		return NULL
	}

	/* execv has two arguments: (path, argv), where
	   argv is a list or tuple of strings. */

	if !PyList_Check(argv) && !PyTuple_Check(argv) {
		PyErr_SetString(ts, PyExc_TypeError,
			"execv() arg 2 must be a tuple or list")
		return NULL
	}
	argc = PySequence_Size(ts, argv)
	if argc < 1 {
		PyErr_SetString(ts, PyExc_ValueError, "execv() arg 2 must not be empty")
		return NULL
	}

	argvlist = parse_arglist(ts, argv, &argc)
	if argvlist == nil {
		return NULL
	}
	if argvlist[0] == "" {
		PyErr_SetString(ts, PyExc_ValueError,
			"execv() arg 2 first element cannot be empty")
		free_string_array(argvlist, argc)
		return NULL
	}

	if PySys_Audit(ts, "os.exec", path.object, argv, Py_None) < 0 {
		free_string_array(argvlist, argc)
		return NULL
	}
	if sandboxDeniesExec(ts, path.object) {
		return NULL
	}

	// execv(path->narrow, argvlist): execve with the environment
	// (posix_environ, which is C's environ in orochi).
	posix_exec(ts, path, argvlist, posix_environ(ts))

	/* If we get here it's definitely an error */

	posix_error(ts)
	free_string_array(argvlist, argc)
	return NULL
}

// os_execve_impl is os.execve (HAVE_EXECV, with HAVE_FEXECVE on linux).
func os_execve_impl(ts *ThreadState, module Value, path *path_t, argv Value, env Value) Value {
	var argvlist []string
	var envlist []string
	var argc, envc int

	interp := ts.interp
	if !_PyInterpreterState_HasFeature(interp, Py_RTFLAGS_EXEC) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"exec not supported for isolated subinterpreters")
		return NULL
	}

	/* execve has three arguments: (path, argv, env), where
	   argv is a list or tuple of strings and env is a dictionary
	   like posix.environ. */

	if !PyList_Check(argv) && !PyTuple_Check(argv) {
		PyErr_SetString(ts, PyExc_TypeError,
			"execve: argv must be a tuple or list")
		goto fail_0
	}
	argc = PySequence_Size(ts, argv)
	if argc < 1 {
		PyErr_SetString(ts, PyExc_ValueError, "execve: argv must not be empty")
		return NULL
	}

	if !PyMapping_Check(env) {
		PyErr_SetString(ts, PyExc_TypeError,
			"execve: environment must be a mapping object")
		goto fail_0
	}

	argvlist = parse_arglist(ts, argv, &argc)
	if argvlist == nil {
		goto fail_0
	}
	if argvlist[0] == "" {
		PyErr_SetString(ts, PyExc_ValueError,
			"execve: argv first element cannot be empty")
		goto fail_0
	}

	envlist = parse_envlist(ts, env, &envc)
	if envlist == nil {
		goto fail_0
	}

	if PySys_Audit(ts, "os.exec", path.object, argv, env) < 0 {
		goto fail_1
	}
	if sandboxDeniesExec(ts, path.object) {
		goto fail_1
	}

	// HAVE_FEXECVE: fexecve(path->fd, ...) when path is a descriptor, else
	// execve(path->narrow, ...).
	posix_exec(ts, path, argvlist, envlist)

	/* If we get here it's definitely an error */

	posix_path_error(ts, path)
fail_1:
	free_string_array(envlist, envc)
fail_0:
	if argvlist != nil {
		free_string_array(argvlist, argc)
	}
	return NULL
}

// posix_exec replaces the process with the program of path (its fd when
// path.is_fd, linux's fexecve), with the arguments argv and the
// environment envp, as the C library's execve does, after giving the
// process the state CPython's would have (see the top of the file). It
// returns only when the exec fails, with ts.errno set and the state taken
// back.
func posix_exec(ts *ThreadState, path *path_t, argv, envp []string) {
	if !path.is_fd && path.narrow == nil {
		// execve(NULL, ...): C passes a NULL path, which the kernel
		// refuses.
		ts.errno = int(unix.EFAULT)
		return
	}
	if path.is_fd {
		// orochi: a descriptor of the code (sandbox_fds.go).
		if !sandboxFdHold(ts, path.fd) {
			return
		}
		defer sandboxFdDone(ts, path.fd)
	}

	settleAllFiles(ts) // orochi: dropped_files.go

	// The mask and the pending signals are the calling thread's, which
	// must be the one that calls execve.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// No action changes until execve, or until the state is back.
	sighub.mu.Lock()
	defer sighub.mu.Unlock()

	var oldmask exec_thread_sigset
	state := sighub_state(ts.interp)
	maskSet := false
	if state != nil {
		mask := sighub_program_mask(ts)
		mask.del(int(unix.SIGURG))
		if errno := exec_thread_setmask(mask, &oldmask); errno == 0 {
			maskSet = true
		}
	}

	// The actions of the new program (see the top of the file).
	ign, dfl := exec_signal_actions()
	var saved []exec_saved_action
	set := func(sigs []int, handler PyOS_sighandler_t) {
		for _, sig := range sigs {
			var old sigaction_t
			act := sigaction_make(uintptr(handler))
			var errno int
			if sigaction(sig, &act, &old, &errno) == 0 {
				saved = append(saved, exec_saved_action{sig, old})
			}
		}
	}
	set(ign, SIG_IGN)
	set(dfl, SIG_DFL)

	// The signals that are pending for the thread and that it blocks stay
	// pending in the new program.
	if maskSet {
		pending := state.thread_pending(ts) & state.thread_mask(ts)
		for sig := 1; sig < Py_NSIG; sig++ {
			if pending.has(sig) && sig != int(unix.SIGURG) {
				exec_thread_kill(sig)
			}
		}
	}

	// The limit the process started with (see the top of the file).
	nofile_restore_process()

	var errno int
	if path.is_fd {
		errno = exec_fexecve(path.fd, argv, envp)
	} else {
		errno = posix_errno(syscall.Exec(*path.narrow, argv, envp))
	}

	// The exec failed: take the state back. The signals sent to this
	// thread above reach the hub when the mask is back, which keeps them
	// pending for the run.
	for i := len(saved) - 1; i >= 0; i-- {
		var ignored int
		sigaction(saved[i].sig, &saved[i].act, nil, &ignored)
	}
	if maskSet {
		exec_thread_setmask_back(&oldmask)
	}
	ts.errno = errno
}

// exec_saved_action is the action of a signal that posix_exec changed.
type exec_saved_action struct {
	sig int
	act sigaction_t
}

// exec_signal_actions returns the signals whose action the process must
// change for a new program to start as it does under CPython: those that
// Python ignores but the process does not (they get SIG_IGN), and those
// that the process ignores but Python does not (they get SIG_DFL). The
// other signals are caught by the process, which execve resets, or have
// the action that Python gave them. The caller holds sighub.mu.
func exec_signal_actions() (ign, dfl []int) {
	for sig := 1; sig < Py_NSIG; sig++ {
		if sig == int(unix.SIGKILL) || sig == int(unix.SIGSTOP) {
			continue
		}
		var context sigaction_t
		var errno int
		if sigaction(sig, nil, &context, &errno) < 0 {
			continue // a signal that the C library keeps (linux)
		}
		h := sigaction_handler(&context)
		disp := sighub_c_disp(sig, &context)
		switch {
		case disp == SIG_IGN && h != uintptr(SIG_IGN):
			ign = append(ign, sig)
		case disp != SIG_IGN && h == uintptr(SIG_IGN):
			dfl = append(dfl, sig)
		}
	}
	return ign, dfl
}

// exec_child_signals is the signal state that a child gives itself after
// fork for the program that it executes, all of it allocated in the
// parent: the actions that Python sees, which the process does not have
// (exec_signal_actions), and the mask (sighub_program_mask).
type exec_child_signals struct {
	ign, dfl []int
	mask     exec_child_mask
}

// exec_child_signals_of returns the signal state of a child of the thread
// of ts.
func exec_child_signals_of(ts *ThreadState) exec_child_signals {
	var signals exec_child_signals
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	signals.ign, signals.dfl = exec_signal_actions()
	for sig := 1; sig < Py_NSIG; sig++ {
		// Go's runtime, which clears its handlers in the child, takes an
		// action of sighub_setraw for one of them.
		if sighub.raw[sig] && sighub.rawHandler[sig] == SIG_IGN {
			signals.ign = append(signals.ign, sig)
		}
	}
	signals.mask = exec_child_sigset(sighub_program_mask(ts))
	return signals
}

// apply gives the child after fork, whose handlers Go's runtime has
// cleared, the actions and the mask. As child_exec, it must not allocate,
// take a lock or schedule.
//
//go:norace
//go:nosplit
func (signals *exec_child_signals) apply() {
	for _, sig := range signals.ign {
		act := sigaction_t{sa_handler: uintptr(SIG_IGN)}
		posixsubprocess_child_sigaction(sig, &act)
	}
	for _, sig := range signals.dfl {
		act := sigaction_t{sa_handler: uintptr(SIG_DFL)}
		posixsubprocess_child_sigaction(sig, &act)
	}
	exec_child_setmask(&signals.mask)
}

/* --- os.system ---------------------------------------------------------- */

// os_system_impl is os.system (HAVE_SYSTEM).
func os_system_impl(ts *ThreadState, module Value, command Value) int {
	var result int
	bytes := PyBytes_AS_STRING(command) // PyBytes_AsString

	if PySys_Audit(ts, "os.system", command) < 0 {
		return -1
	}
	if sandboxDeniesExec(ts, NULL) {
		return -1
	}

	settleAllFiles(ts) // orochi: dropped_files.go
	environ := slices.Clone(posix_environ(ts))
	_save := PyEval_SaveThread(ts)
	result = posix_system(ts, bytes, environ)
	PyEval_RestoreThread(_save)
	if result == -1 && ts.errno == EINTR {
		// orochi: the interrupt of the Run, which nothing raises any more when
		// the caller is no Python code, as at the end of the interpreter.
		PyErr_CheckSignals(ts)
	}
	return result
}

// posix_system_params is what the child of posix_system uses, made before
// fork.
type posix_system_params struct {
	path          *byte
	argv, envp    []*byte
	ignore        sigset_t // the signals that the shell ignores
	mask          exec_child_mask
	nofile        unix.Rlimit // RLIMIT_NOFILE (fdlimit_unix.go)
	restoreNofile bool
}

// posix_system is system(3) in the environment environ: it runs command with
// /bin/sh and returns its wait status, that of exit(127) when the shell
// cannot be run, or -1 with ts.errno set when there is no child or its status
// is not to be had. The caller does not hold the GIL.
func posix_system(ts *ThreadState, command string, environ []string) int {
	// Only the cancellation interrupts the wait: C's goes on after a signal.
	var e eintr
	e.cancel, e.stage, e.pre = cancel_wait(ts)
	e = e.without_end()
	if e.interrupted() {
		ts.errno = EINTR
		return -1
	}

	p := &posix_system_params{path: posixsubprocess_nul("/bin/sh")}
	for _, arg := range append(posix_system_argv[:len(posix_system_argv):len(posix_system_argv)], command) {
		p.argv = append(p.argv, posixsubprocess_nul(arg))
	}
	p.argv = append(p.argv, nil)
	for _, entry := range environ {
		p.envp = append(p.envp, posixsubprocess_nul(entry))
	}
	p.envp = append(p.envp, nil)
	p.nofile, p.restoreNofile = nofile_restore()

	state := sighub_state(ts.interp)
	counted := false
	defer func() {
		if !counted {
			return
		}
		sighub.mu.Lock()
		defer sighub.mu.Unlock()
		if sighub.systems--; sighub.systems == 0 {
			sighub_system_restore(int(unix.SIGINT))
			sighub_system_restore(int(unix.SIGQUIT))
		}
	}()
	with_lock(&sighub.mu, func() {
		for sig := 1; sig < Py_NSIG; sig++ {
			var context sigaction_t
			var errno int
			if sigaction(sig, nil, &context, &errno) < 0 {
				continue
			}
			if sighub.systemIgnored[sig] {
				context = sighub.systemSaved[sig]
			}
			if sighub_c_disp(sig, &context) == SIG_IGN {
				p.ignore.add(sig)
			}
		}
		p.mask = exec_child_sigset(sighub_program_mask(ts))
		sighub.systems++
		counted = true
		sighub_system_ignore(int(unix.SIGINT))
		sighub_system_ignore(int(unix.SIGQUIT))
	})

	if system_drops_SIGCHLD && state != nil && state == eintr_state(ts) {
		defer sighub_hold_chld()()
	}

	status := -1
	// The hub has had the SIGCHLD of the shell when this returns, as C's
	// system unblocks it before it returns.
	if err := sighub_kill(int(unix.SIGCHLD), true, func() error {
		pid, errno := posix_system_fork(p)
		if errno != 0 {
			return syscall.Errno(errno)
		}
		status = posix_system_wait(ts, e, pid)
		if status == -1 {
			return syscall.Errno(ts.errno)
		}
		return nil
	}); err != nil {
		ts.errno = posix_errno(err)
	}
	return status
}

// posix_system_wait returns the wait status of the shell pid, or -1 with
// ts.errno set: ECHILD when something else reaped it, or EINTR when the
// cancellation interrupted the wait of e, which kills it.
func posix_system_wait(ts *ThreadState, e eintr, pid int) int {
	var status unix.WaitStatus
	cancelled := false
	for wait4_intr(ts, e, pid, &status, 0, nil) < 0 {
		if ts.errno != EINTR {
			return -1
		}
		if e.interrupted() {
			unix.Kill(pid, unix.SIGKILL)
			e, cancelled = eintr{}, true
		}
	}
	if cancelled {
		ts.errno = EINTR
		return -1
	}
	return int(status)
}

// posix_system_fork forks and runs posix_system_child in the child: the
// pid, or an errno value (see do_fork_exec).
//
//go:norace
func posix_system_fork(p *posix_system_params) (pid int, errno int) {
	syscall.ForkLock.Lock()
	posixsubprocess_runtime_BeforeFork()
	pid, errno = posixsubprocess_child_fork()
	if errno == 0 && pid == 0 {
		posix_system_child(p)
	}
	posixsubprocess_runtime_AfterFork()
	syscall.ForkLock.Unlock()
	return pid, errno
}

// posix_system_child gives the child the state of a new program and runs
// the shell. It must not allocate, take a lock or grow its stack (see the
// top of posixsubprocess_unix.go).
//
//go:norace
//go:noinline
//go:nosplit
func posix_system_child(p *posix_system_params) {
	posixsubprocess_runtime_AfterForkInChild()
	for sig := 1; sig < Py_NSIG; sig++ {
		act := sigaction_t{} // SIG_DFL
		if p.ignore>>(sig-1)&1 != 0 {
			act.sa_handler = uintptr(SIG_IGN)
		}
		posixsubprocess_child_sigaction(sig, &act)
	}
	exec_child_setmask(&p.mask)
	if p.restoreNofile {
		posixsubprocess_child_setrlimit_nofile(&p.nofile)
	}
	posixsubprocess_child_execve(p.path, &p.argv[0], &p.envp[0])
	for {
		posixsubprocess_child_exit(127)
	}
}

/* --- the wait functions ------------------------------------------------- */

// wait_helper returns the (pid, status, rusage) of wait3 and wait4, or
// raises the error of errno when pid is -1.
func wait_helper(ts *ThreadState, module Value, pid int, status int, ru *unix.Rusage) Value {
	if pid == -1 {
		return posix_error(ts)
	}

	// If wait succeeded but no child was ready to report status, ru will not
	// have been populated.
	if pid == 0 {
		*ru = unix.Rusage{}
	}

	struct_rusage := PyImport_ImportModuleAttrString(ts, "resource", "struct_rusage")
	if struct_rusage.IsNULL() {
		return NULL
	}

	// orochi: C takes whatever the module has under the name for the type,
	// and crashes when it is no type or has fewer fields.
	if !PyType_Check(struct_rusage) {
		PyErr_Format(ts, PyExc_TypeError, "resource.struct_rusage must be a type, not %T", struct_rusage)
		return NULL
	}

	/* XXX(nnorwitz): Copied (w/mods) from resource.c, there should be only one. */
	result := PyStructSequence_New(ts, asType(struct_rusage))
	if result.IsNULL() {
		return NULL
	}
	if n := REAL_SIZE(result); n < 16 {
		PyErr_Format(ts, PyExc_TypeError, "resource.struct_rusage must have 16 fields, not %d", n)
		return NULL
	}

	pos := 0
	SET_RESULT := func(item Value) bool {
		if item.IsNULL() {
			return false
		}
		PyStructSequence_SET_ITEM(result, pos, item)
		pos++
		return true
	}

	if !SET_RESULT(PyFloat_FromDouble(doubletime(int64(ru.Utime.Sec), int64(ru.Utime.Usec)))) ||
		!SET_RESULT(PyFloat_FromDouble(doubletime(int64(ru.Stime.Sec), int64(ru.Stime.Usec)))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Maxrss))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Ixrss))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Idrss))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Isrss))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Minflt))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Majflt))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Nswap))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Inblock))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Oublock))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Msgsnd))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Msgrcv))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Nsignals))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Nvcsw))) ||
		!SET_RESULT(PyLong_FromLong(int64(ru.Nivcsw))) {
		return NULL
	}

	// Py_BuildValue("NiN", PyLong_FromPid(pid), status, result)
	return PyTuple_Pack(PyLong_FromLong(int64(pid)), PyLong_FromLong(int64(int32(status))), result)
}

// os_wait3_impl is os.wait3 (HAVE_WAIT3).
func os_wait3_impl(ts *ThreadState, module Value, options int) Value {
	if sandboxDeniesExec(ts, NULL) {
		return NULL
	}
	var pid int
	var ru unix.Rusage
	async_err := 0
	var status unix.WaitStatus // WAIT_TYPE
	status = 0                 // WAIT_STATUS_INT(status) = 0

	for {
		// orochi: see os_waitpid_impl.
		e := eintr_start_restartable(ts)
		_save := PyEval_SaveThread(ts)
		pid = wait4_intr(ts, e, -1, &status, options, &ru) // wait3
		PyEval_RestoreThread(_save)
		if !(pid < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}
	if pid < 0 {
		if async_err == 0 {
			return posix_error(ts)
		}
		return NULL
	}

	return wait_helper(ts, module, pid, int(status), &ru)
}

// os_wait4_impl is os.wait4 (HAVE_WAIT4).
func os_wait4_impl(ts *ThreadState, module Value, pid int, options int) Value {
	if sandboxDeniesExec(ts, NULL) {
		return NULL
	}
	var res int
	var ru unix.Rusage
	async_err := 0
	var status unix.WaitStatus // WAIT_TYPE
	status = 0                 // WAIT_STATUS_INT(status) = 0

	for {
		// orochi: see os_waitpid_impl.
		e := eintr_start_restartable(ts)
		_save := PyEval_SaveThread(ts)
		res = wait4_intr(ts, e, pid, &status, options, &ru) // wait4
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

	return wait_helper(ts, module, res, int(status), &ru)
}

// os_waitid_impl is os.waitid (HAVE_WAITID).
func os_waitid_impl(ts *ThreadState, module Value, idtype int, id uint32, options int) Value {
	if sandboxDeniesExec(ts, NULL) {
		return NULL
	}
	var res int
	async_err := 0
	var si waitid_siginfo
	si.si_pid = 0

	for {
		// orochi: see os_waitpid_impl.
		e := eintr_start_restartable(ts)
		_save := PyEval_SaveThread(ts)
		res = waitid_intr(ts, e, idtype, id, &si, options) // waitid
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

	if si.si_pid == 0 {
		return Py_None
	}

	WaitidResultType := get_posix_state(ts, module).WaitidResultType
	result := PyStructSequence_New(ts, asType(WaitidResultType))
	if result.IsNULL() {
		return NULL
	}

	pos := 0
	for _, item := range []Value{
		PyLong_FromLong(int64(si.si_pid)), // PyLong_FromPid
		_PyLong_FromUid(si.si_uid),
		PyLong_FromLong(int64(si.si_signo)),
		PyLong_FromLong(int64(si.si_status)),
		PyLong_FromLong(int64(si.si_code)),
	} {
		if item.IsNULL() {
			return NULL
		}
		PyStructSequence_SET_ITEM(result, pos, item)
		pos++
	}

	return result
}

// os_wait_impl is os.wait (HAVE_WAIT).
func os_wait_impl(ts *ThreadState, module Value) Value {
	if sandboxDeniesExec(ts, NULL) {
		return NULL
	}
	var pid int
	async_err := 0
	var status unix.WaitStatus // WAIT_TYPE
	status = 0                 // WAIT_STATUS_INT(status) = 0

	for {
		// orochi: see os_waitpid_impl.
		e := eintr_start_restartable(ts)
		_save := PyEval_SaveThread(ts)
		pid = wait4_intr(ts, e, -1, &status, 0, nil) // wait
		PyEval_RestoreThread(_save)
		if !(pid < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}
	if pid < 0 {
		if async_err == 0 {
			return posix_error(ts)
		}
		return NULL
	}

	return PyTuple_Pack(PyLong_FromLong(int64(pid)), PyLong_FromLong(int64(int32(status))))
}

// waitid_siginfo is the part of C's siginfo_t that waitid fills and
// os.waitid reads.
type waitid_siginfo struct {
	si_signo  int32
	si_code   int32
	si_pid    int32
	si_uid    uint32
	si_status int32
}

// waitid_intr is waitid for a wait that e interrupts, as waitpid_intr
// (posixmodule.go) is waitpid: without WNOHANG, a helper waits with
// WNOWAIT for a child of id to change state, then waitid takes the change
// at once. It returns 0 with *si filled, or -1 with ts.errno set.
func waitid_intr(ts *ThreadState, e eintr, idtype int, id uint32, si *waitid_siginfo, options int) int {
	options &^= wait_thread_options
	e = e.without_end()
	for !e.none() && options&unix.WNOHANG == 0 {
		done := waitid_start(ts, waitid_key{idtype, int(id), options | unix.WNOWAIT})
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
		// As in wait4_intr: another thread may have reaped the child.
		if errno := waitid_fill(idtype, id, si, options|unix.WNOHANG); errno != 0 {
			ts.errno = errno
			return -1
		}
		if si.si_pid != 0 {
			return 0
		}
	}
	if errno := waitid_fill(idtype, id, si, options); errno != 0 {
		ts.errno = errno
		return -1
	}
	return 0
}

/* --- Argument Clinic ---------------------------------------------------- */

const os_system__doc__ = "system($module, /, command)\n" +
	"--\n" +
	"\n" +
	"Execute the command in a subshell."

var os_system_parser = _PyArg_Parser{keywords: []string{"command"}, fname: "system"}

// os_system parses the arguments of system (Argument Clinic).
func os_system(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	return_value := NULL
	var argsbuf [1]Value
	var command Value
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_system_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyUnicode_FSConverter(ts, args[0], &command) == 0 {
		goto exit
	}
	_return_value = os_system_impl(ts, module, command)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

const os_execv__doc__ = "execv($module, path, argv, /)\n" +
	"--\n" +
	"\n" +
	"Execute an executable path with arguments, replacing current process.\n" +
	"\n" +
	"  path\n" +
	"    Path of executable file.\n" +
	"  argv\n" +
	"    Tuple or list of strings."

// os_execv parses the arguments of execv (Argument Clinic).
func os_execv(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	return_value := NULL
	path := PATH_T_INITIALIZE_P("execv", "path", false, false, false, false)
	var argv Value

	if !_PyArg_CheckPositional(ts, "execv", nargs, 2, 2) {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	argv = args[1]
	return_value = os_execv_impl(ts, module, &path, argv)

exit:
	/* Cleanup for path */
	path_cleanup(&path)

	return return_value
}

const os_execve__doc__ = "execve($module, /, path, argv, env)\n" +
	"--\n" +
	"\n" +
	"Execute an executable path with arguments, replacing current process.\n" +
	"\n" +
	"  path\n" +
	"    Path of executable file.\n" +
	"  argv\n" +
	"    Tuple or list of strings.\n" +
	"  env\n" +
	"    Dictionary of strings mapping to strings."

var os_execve_parser = _PyArg_Parser{keywords: []string{"path", "argv", "env"}, fname: "execve"}

// os_execve parses the arguments of execve (Argument Clinic).
func os_execve(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	return_value := NULL
	var argsbuf [3]Value
	path := PATH_T_INITIALIZE_P("execve", "path", false, false, false, PATH_HAVE_FEXECVE)
	var argv, env Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_execve_parser,
		/*minpos*/ 3 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if path_converter(ts, args[0], &path) == 0 {
		goto exit
	}
	argv = args[1]
	env = args[2]
	return_value = os_execve_impl(ts, module, &path, argv, env)

exit:
	/* Cleanup for path */
	path_cleanup(&path)

	return return_value
}

const os_wait3__doc__ = "wait3($module, /, options)\n" +
	"--\n" +
	"\n" +
	"Wait for completion of a child process.\n" +
	"\n" +
	"Returns a tuple of information about the child process:\n" +
	"  (pid, status, rusage)"

var os_wait3_parser = _PyArg_Parser{keywords: []string{"options"}, fname: "wait3"}

// os_wait3 parses the arguments of wait3 (Argument Clinic).
func os_wait3(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	return_value := NULL
	var argsbuf [1]Value
	var options int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_wait3_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	options = PyLong_AsInt(ts, args[0])
	if options == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_wait3_impl(ts, module, options)

exit:
	return return_value
}

const os_wait4__doc__ = "wait4($module, /, pid, options)\n" +
	"--\n" +
	"\n" +
	"Wait for completion of a specific child process.\n" +
	"\n" +
	"Returns a tuple of information about the child process:\n" +
	"  (pid, status, rusage)"

var os_wait4_parser = _PyArg_Parser{keywords: []string{"pid", "options"}, fname: "wait4"}

// os_wait4 parses the arguments of wait4 (Argument Clinic).
func os_wait4(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	return_value := NULL
	var argsbuf [2]Value
	var pid, options int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_wait4_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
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
	return_value = os_wait4_impl(ts, module, pid, options)

exit:
	return return_value
}

const os_waitid__doc__ = "waitid($module, idtype, id, options, /)\n" +
	"--\n" +
	"\n" +
	"Returns the result of waiting for a process or processes.\n" +
	"\n" +
	"  idtype\n" +
	"    Must be one of be P_PID, P_PGID or P_ALL.\n" +
	"  id\n" +
	"    The id to wait on.\n" +
	"  options\n" +
	"    Constructed from the ORing of one or more of WEXITED, WSTOPPED\n" +
	"    or WCONTINUED and additionally may be ORed with WNOHANG or WNOWAIT.\n" +
	"\n" +
	"Returns either waitid_result or None if WNOHANG is specified and there\n" +
	"are no children in a waitable state."

// idtype_t_converter converts arg to an idtype_t: 1, or 0 with an
// exception.
func idtype_t_converter(ts *ThreadState, arg Value, addr *int) int {
	value := PyLong_AsInt(ts, arg)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return 0
	}
	*addr = value // (idtype_t)(value)
	return 1
}

// os_waitid parses the arguments of waitid (Argument Clinic).
func os_waitid(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	return_value := NULL
	var idtype int
	var id uint32
	var options int

	if !_PyArg_CheckPositional(ts, "waitid", nargs, 3, 3) {
		goto exit
	}
	if idtype_t_converter(ts, args[0], &idtype) == 0 {
		goto exit
	}
	{
		pid := PyLong_AsInt(ts, args[1]) // (id_t)PyLong_AsPid
		id = uint32(pid)
		if id == ^uint32(0) && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	options = PyLong_AsInt(ts, args[2])
	if options == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_waitid_impl(ts, module, idtype, id, options)

exit:
	return return_value
}

const os_wait__doc__ = "wait($module, /)\n" +
	"--\n" +
	"\n" +
	"Wait for completion of a child process.\n" +
	"\n" +
	"Returns a tuple of information about the child process:\n" +
	"    (pid, status)"

// os_wait is the wrapper of wait (METH_NOARGS).
func os_wait(ts *ThreadState, module Value) Value {
	return os_wait_impl(ts, module)
}

var (
	OS_SYSTEM_METHODDEF = PyMethodDef{MlName: "system", MlMeth: methFastcallKw(os_system), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_system__doc__}
	OS_EXECV_METHODDEF  = PyMethodDef{MlName: "execv", MlMeth: methFastcall(os_execv), MlFlags: METH_FASTCALL, MlDoc: os_execv__doc__}
	OS_EXECVE_METHODDEF = PyMethodDef{MlName: "execve", MlMeth: methFastcallKw(os_execve), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_execve__doc__}
	OS_WAIT_METHODDEF   = PyMethodDef{MlName: "wait", MlMeth: methNoargs(os_wait), MlFlags: METH_NOARGS, MlDoc: os_wait__doc__}
	OS_WAIT3_METHODDEF  = PyMethodDef{MlName: "wait3", MlMeth: methFastcallKw(os_wait3), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_wait3__doc__}
	OS_WAIT4_METHODDEF  = PyMethodDef{MlName: "wait4", MlMeth: methFastcallKw(os_wait4), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_wait4__doc__}
	OS_WAITID_METHODDEF = PyMethodDef{MlName: "waitid", MlMeth: methFastcall(os_waitid), MlFlags: METH_FASTCALL, MlDoc: os_waitid__doc__}
)
