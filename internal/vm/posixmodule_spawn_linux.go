//go:build linux

// The linux parts of posixmodule_spawn_unix.go: the attributes of
// posix_spawn as a Go structure, and the child that applies them, written
// from POSIX's description of posix_spawn, posix_spawnp and the functions
// of <spawn.h>, and the manual pages posix_spawn(3) and exec(3). As POSIX
// has it, the signal mask, the actions of signals, the scheduler, the
// session, the process group and the ids come first, then the file actions
// in order, and then the program.

package vm

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// <spawn.h>
const (
	POSIX_SPAWN_RESETIDS      = 0x01
	POSIX_SPAWN_SETPGROUP     = 0x02
	POSIX_SPAWN_SETSIGDEF     = 0x04
	POSIX_SPAWN_SETSIGMASK    = 0x08
	POSIX_SPAWN_SETSCHEDPARAM = 0x10
	POSIX_SPAWN_SETSCHEDULER  = 0x20
	POSIX_SPAWN_SETSID        = 0x80

	HAVE_POSIX_SPAWN_FILE_ACTIONS_ADDCLOSEFROM_NP = true

	// POSIX: a close action of a descriptor that is not open is no error.
	posix_spawn_close_ignored = true
)

// posix_spawn_DEFPATH is the PATH that posix_spawnp searches without the
// variable: confstr(_CS_PATH), as exec(3) says.
const posix_spawn_DEFPATH = "/bin:/usr/bin"

// posix_spawnattr_t is the attributes of a new process.
type posix_spawnattr_t struct {
	flags       int
	pgrp        int
	sigdefault  sigset_t
	sigmask     exec_child_mask
	schedpolicy int
	schedparam  sched_param
}

// The functions of <spawn.h>: they return their error number.

func posix_spawnattr_init(attr *posix_spawnattr_t) int {
	*attr = posix_spawnattr_t{}
	return 0
}

func posix_spawnattr_destroy(attr *posix_spawnattr_t) {}

func posix_spawnattr_setflags(attr *posix_spawnattr_t, flags int) int {
	attr.flags = flags
	return 0
}

func posix_spawnattr_setpgroup(attr *posix_spawnattr_t, pgroup int) int {
	attr.pgrp = pgroup
	return 0
}

func posix_spawnattr_setsigmask(attr *posix_spawnattr_t, sigmask sigset_t) int {
	attr.sigmask = exec_child_sigset(sigmask)
	return 0
}

func posix_spawnattr_setsigdefault(attr *posix_spawnattr_t, sigdefault sigset_t) int {
	attr.sigdefault = sigdefault
	return 0
}

// posix_spawnattr_setschedpolicy takes the policies that POSIX defines, and
// none of linux's own.
func posix_spawnattr_setschedpolicy(attr *posix_spawnattr_t, schedpolicy int) int {
	switch schedpolicy {
	case unix.SCHED_NORMAL, unix.SCHED_FIFO, unix.SCHED_RR:
		attr.schedpolicy = schedpolicy
		return 0
	}
	return int(unix.EINVAL)
}

func posix_spawnattr_setschedparam(attr *posix_spawnattr_t, schedparam *sched_param) int {
	attr.schedparam = *schedparam
	return 0
}

// posix_spawn_valid_fd reports whether fd can be the descriptor of a file
// action: POSIX has EBADF for a negative one and for one that is not below
// {OPEN_MAX}, the process's limit.
func posix_spawn_valid_fd(fd int) bool {
	return fd >= 0 && int64(fd) < sysconf_SC_OPEN_MAX()
}

// posix_spawn_child_open opens the file of act and returns its descriptor
// and the error number. POSIX: act.fd is closed before.
//
//go:norace
//go:nosplit
func posix_spawn_child_open(act *posix_spawn_file_action) (int, int) {
	posixsubprocess_child_close(act.fd)
	const at_fdcwd = ^uintptr(99) // AT_FDCWD
	r1, _, e := unix.RawSyscall6(unix.SYS_OPENAT, at_fdcwd, uintptr(unsafe.Pointer(act.path)),
		uintptr(act.oflag), uintptr(act.mode), 0, 0)
	return int(int32(r1)), int(e)
}

// posix_spawn_child_dup_self is the file action that duplicates fd to fd.
// POSIX: the descriptor stays open in the program. It returns the error
// number.
//
//go:nosplit
func posix_spawn_child_dup_self(fd int) int {
	return posixsubprocess_child_set_inheritable(fd, true)
}

// posix_spawn_scheduler sets the scheduler of attrp from the argument
// scheduler of posix_spawn: 0, or -1 with an exception.
func posix_spawn_scheduler(ts *ThreadState, module Value, scheduler Value, attrp *posix_spawnattr_t, all_flags *int) int {
	var py_schedpolicy, schedparam_obj Value
	var schedparam sched_param

	if !PyArg_ParseTuple(ts, asTuple(scheduler), "OO"+
		";A scheduler tuple must have two elements",
		&py_schedpolicy, &schedparam_obj) {
		return -1
	}
	if convert_sched_param(ts, module, schedparam_obj, &schedparam) == 0 {
		return -1
	}
	if !Is(py_schedpolicy, Py_None) {
		var schedpolicy int
		if !int_converter(ts, py_schedpolicy, &schedpolicy) {
			return -1
		}
		if errno := posix_spawnattr_setschedpolicy(attrp, schedpolicy); errno != 0 {
			ts.errno = errno
			posix_error(ts)
			return -1
		}
		*all_flags |= POSIX_SPAWN_SETSCHEDULER
	}
	if errno := posix_spawnattr_setschedparam(attrp, &schedparam); errno != 0 {
		ts.errno = errno
		posix_error(ts)
		return -1
	}
	*all_flags |= POSIX_SPAWN_SETSCHEDPARAM
	return 0
}

// posix_spawn_child_attributes gives the child what its attributes say. It
// returns the error number of what failed.
//
//go:norace
//go:noinline
//go:nosplit
func posix_spawn_child_attributes(child *posix_spawn_child) int {
	attr := child.attr
	const same = ^uintptr(0) // setresuid(2): the id is not changed

	if attr.flags&POSIX_SPAWN_SETSIGMASK != 0 {
		exec_child_setmask(&attr.sigmask)
	}
	if attr.flags&POSIX_SPAWN_SETSIGDEF != 0 {
		// SIGKILL and SIGSTOP always have their default action, and
		// sigaction(2) refuses them: its errors do not matter here.
		for sig := 1; sig <= 64; sig++ {
			if attr.sigdefault>>uint(sig-1)&1 != 0 {
				act := sigaction_t{sa_handler: uintptr(SIG_DFL)}
				posixsubprocess_child_sigaction(sig, &act)
			}
		}
	}

	// The scheduler, while the process still has its privileges.
	var e unix.Errno
	param := uintptr(unsafe.Pointer(&attr.schedparam))
	switch {
	case attr.flags&POSIX_SPAWN_SETSCHEDULER != 0:
		_, _, e = unix.RawSyscall(unix.SYS_SCHED_SETSCHEDULER, 0, uintptr(attr.schedpolicy), param)
	case attr.flags&POSIX_SPAWN_SETSCHEDPARAM != 0:
		_, _, e = unix.RawSyscall(unix.SYS_SCHED_SETPARAM, 0, param, 0)
	}
	if e != 0 {
		return int(e)
	}

	// The session before the group, which is one of the session.
	if attr.flags&POSIX_SPAWN_SETSID != 0 {
		if errno := posixsubprocess_child_setsid(); errno != 0 {
			return errno
		}
	}
	if attr.flags&POSIX_SPAWN_SETPGROUP != 0 {
		if errno := posixsubprocess_child_setpgid(0, attr.pgrp); errno != 0 {
			return errno
		}
	}

	// The effective ids become the real ones, the user's last: it may be
	// the one with the privileges.
	if attr.flags&POSIX_SPAWN_RESETIDS != 0 {
		gid, _, _ := unix.RawSyscall(unix.SYS_GETGID, 0, 0, 0)
		if _, _, e = unix.RawSyscall(unix.SYS_SETRESGID, same, gid, same); e != 0 {
			return int(e)
		}
		uid, _, _ := unix.RawSyscall(unix.SYS_GETUID, 0, 0, 0)
		if _, _, e = unix.RawSyscall(unix.SYS_SETRESUID, same, uid, same); e != 0 {
			return int(e)
		}
	}
	return 0
}

// posix_spawn_child_program tries child's programs in order, which are the
// files of posix_spawnp's search of PATH. As exec(3) says, the search goes
// on after a file that is not there and after one that is refused with
// EACCES, and EACCES is then the error when no other is found. Any other
// error ends it (ELOOP, ENAMETOOLONG and ENOEXEC as seen in experiments). It
// returns the error number.
//
//go:norace
//go:noinline
//go:nosplit
func posix_spawn_child_program(child *posix_spawn_child) int {
	result := 0
	for _, path := range child.paths {
		errno := posixsubprocess_child_execve(path, &child.argv[0], &child.envp[0])
		if result != int(unix.EACCES) {
			result = errno
		}
		switch unix.Errno(errno) {
		case unix.EACCES, unix.ENOENT, unix.ENOTDIR:
		default:
			return errno
		}
	}
	return result
}

var posix_spawn_empty_path [1]byte

// posix_spawn_child_fexecve is fexecve in the child of the spawn functions:
// execveat(fd, "", argv, envp, AT_EMPTY_PATH).
//
//go:norace
//go:nosplit
func posix_spawn_child_fexecve(fd int, argv, envp **byte) {
	unix.RawSyscall6(unix.SYS_EXECVEAT, uintptr(fd), uintptr(unsafe.Pointer(&posix_spawn_empty_path[0])),
		uintptr(unsafe.Pointer(argv)), uintptr(unsafe.Pointer(envp)), unix.AT_EMPTY_PATH, 0)
}

// posix_spawnp is os.posix_spawnp for child and the program file: the child
// looks for it in the directories of PATH, unless its name has a slash. It
// returns the pid and 0, or -1 and the error number.
func posix_spawnp(ts *ThreadState, child *posix_spawn_child, file string) (int, int) {
	child.paths = nil
	switch {
	case file == "":
		// execve(2)'s error for an empty name, which no directory has.
		return -1, int(unix.ENOENT)
	case strings.Contains(file, "/"):
		child.paths = append(child.paths, posixsubprocess_nul(file))
	default:
		for _, dir := range posix_spawn_PATH(ts) {
			if dir != "" { // POSIX: an empty one is the current directory
				dir += "/"
			}
			child.paths = append(child.paths, posixsubprocess_nul(dir+file))
		}
	}
	return posix_spawn_run(child)
}
