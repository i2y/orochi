//go:build darwin

// The darwin parts of posixmodule_spawn_unix.go: the attributes of
// posix_spawn are the C library's, and the child that posix_spawn_run forks
// calls the C library's posix_spawn with POSIX_SPAWN_SETEXEC, so the kernel
// gives the attributes their meaning, as it does in CPython.

package vm

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// <spawn.h> and <sys/spawn.h>
const (
	POSIX_SPAWN_RESETIDS   = 0x0001
	POSIX_SPAWN_SETPGROUP  = 0x0002
	POSIX_SPAWN_SETSIGDEF  = 0x0004
	POSIX_SPAWN_SETSIGMASK = 0x0008
	POSIX_SPAWN_SETEXEC    = 0x0040
	POSIX_SPAWN_SETSID     = 0x0400

	HAVE_POSIX_SPAWN_FILE_ACTIONS_ADDCLOSEFROM_NP = false

	// A file action that closes a descriptor which is not open is EBADF.
	posix_spawn_close_ignored = false
)

// posix_spawn_DEFPATH is the PATH that the C library's posix_spawnp searches
// without the variable (_PATH_DEFPATH).
const posix_spawn_DEFPATH = "/usr/bin:/bin"

// posix_spawnattr_t is the C library's type, a pointer to its own memory.
type posix_spawnattr_t struct {
	p uintptr
	// orochi: see posix_spawn_child_attributes.
	flags, pgroup int
}

var posix_sp_posix_spawn_trampoline_addr uintptr

//go:cgo_import_dynamic posix_sp_libc_posix_spawn posix_spawn "/usr/lib/libSystem.B.dylib"

var posix_sp_posix_spawnattr_init_trampoline_addr uintptr

//go:cgo_import_dynamic posix_sp_libc_posix_spawnattr_init posix_spawnattr_init "/usr/lib/libSystem.B.dylib"

var posix_sp_posix_spawnattr_destroy_trampoline_addr uintptr

//go:cgo_import_dynamic posix_sp_libc_posix_spawnattr_destroy posix_spawnattr_destroy "/usr/lib/libSystem.B.dylib"

var posix_sp_posix_spawnattr_setflags_trampoline_addr uintptr

//go:cgo_import_dynamic posix_sp_libc_posix_spawnattr_setflags posix_spawnattr_setflags "/usr/lib/libSystem.B.dylib"

var posix_sp_posix_spawnattr_setsigmask_trampoline_addr uintptr

//go:cgo_import_dynamic posix_sp_libc_posix_spawnattr_setsigmask posix_spawnattr_setsigmask "/usr/lib/libSystem.B.dylib"

var posix_sp_posix_spawnattr_setsigdefault_trampoline_addr uintptr

//go:cgo_import_dynamic posix_sp_libc_posix_spawnattr_setsigdefault posix_spawnattr_setsigdefault "/usr/lib/libSystem.B.dylib"

// The functions of <spawn.h>: they return their error number.

func posix_spawnattr_init(attr *posix_spawnattr_t) int {
	r1, _, _ := posix_syscall(posix_sp_posix_spawnattr_init_trampoline_addr, uintptr(unsafe.Pointer(attr)), 0, 0)
	return int(int32(r1))
}

func posix_spawnattr_destroy(attr *posix_spawnattr_t) {
	posix_syscall(posix_sp_posix_spawnattr_destroy_trampoline_addr, uintptr(unsafe.Pointer(attr)), 0, 0)
}

func posix_spawnattr_setflags(attr *posix_spawnattr_t, flags int) int {
	attr.flags = flags
	flags &^= POSIX_SPAWN_SETSID | POSIX_SPAWN_SETPGROUP
	r1, _, _ := posix_syscall(posix_sp_posix_spawnattr_setflags_trampoline_addr, uintptr(unsafe.Pointer(attr)),
		uintptr(flags|POSIX_SPAWN_SETEXEC), 0)
	return int(int32(r1))
}

func posix_spawnattr_setpgroup(attr *posix_spawnattr_t, pgroup int) int {
	attr.pgroup = pgroup
	return 0
}

func posix_spawnattr_setsigmask(attr *posix_spawnattr_t, sigmask sigset_t) int {
	set := uint32(sigmask)
	r1, _, _ := posix_syscall(posix_sp_posix_spawnattr_setsigmask_trampoline_addr, uintptr(unsafe.Pointer(attr)),
		uintptr(unsafe.Pointer(&set)), 0)
	return int(int32(r1))
}

func posix_spawnattr_setsigdefault(attr *posix_spawnattr_t, sigdefault sigset_t) int {
	set := uint32(sigdefault)
	r1, _, _ := posix_syscall(posix_sp_posix_spawnattr_setsigdefault_trampoline_addr, uintptr(unsafe.Pointer(attr)),
		uintptr(unsafe.Pointer(&set)), 0)
	return int(int32(r1))
}

// posix_spawn_valid_fd reports whether the C library takes fd for the
// descriptor of a file action.
func posix_spawn_valid_fd(fd int) bool {
	return fd >= 0 && fd < 10240 // OPEN_MAX
}

// posix_spawn_child_open opens the file of act and returns its descriptor
// and the error number.
//
//go:norace
//go:nosplit
func posix_spawn_child_open(act *posix_spawn_file_action) (int, int) {
	r1, _, errno := posixsubprocess_rawSyscall(posixsubprocess_open_trampoline_addr,
		uintptr(unsafe.Pointer(act.path)), uintptr(act.oflag), uintptr(uint16(act.mode)))
	return int(int32(r1)), int(errno)
}

// posix_spawn_child_dup_self is the file action that duplicates fd to fd,
// which changes nothing: a close-on-exec descriptor stays one. It returns the
// error number.
//
//go:nosplit
func posix_spawn_child_dup_self(fd int) int {
	_, errno := posixsubprocess_child_fcntl(fd, unix.F_GETFD, 0)
	return errno
}

// posix_spawn_scheduler sets the scheduler of attrp from the argument
// scheduler of posix_spawn: 0, or -1 with an exception. darwin has no
// POSIX_SPAWN_SETSCHEDULER.
func posix_spawn_scheduler(ts *ThreadState, module Value, scheduler Value, attrp *posix_spawnattr_t, all_flags *int) int {
	PyErr_SetString(ts, PyExc_NotImplementedError,
		"The scheduler option is not supported in this system.")
	return -1
}

// posix_spawn_child_attributes makes the session and the process group of
// posix_spawn's attributes in the child, and returns the error number.
//
// orochi: what the kernel does otherwise with POSIX_SPAWN_SETEXEC, the
// child does itself. The kernel makes the session and the process group
// after it has replaced the program, and kills the process when that fails,
// where the caller of posix_spawn gets the error number; and it does not
// let a file action name a descriptor that is close-on-exec.
//
//go:norace
//go:noinline
//go:nosplit
func posix_spawn_child_attributes(child *posix_spawn_child) int {
	attr := child.attr
	if attr.flags&POSIX_SPAWN_SETSID != 0 {
		if errno := posixsubprocess_child_setsid(); errno != 0 {
			return errno
		}
	}
	if attr.flags&POSIX_SPAWN_SETPGROUP != 0 {
		return posixsubprocess_child_setpgid(0, attr.pgroup)
	}
	return 0
}

// posix_spawn_child_program replaces the child with its program, with the
// other attributes, by the C library's posix_spawn. It returns the error
// number, which is posix_spawn's result.
//
//go:norace
//go:noinline
//go:nosplit
func posix_spawn_child_program(child *posix_spawn_child) int {
	r1, _, _ := posixsubprocess_rawSyscall6(posix_sp_posix_spawn_trampoline_addr,
		uintptr(unsafe.Pointer(&child.pid)), uintptr(unsafe.Pointer(child.paths[0])),
		0, uintptr(unsafe.Pointer(child.attr)),
		uintptr(unsafe.Pointer(&child.argv[0])), uintptr(unsafe.Pointer(&child.envp[0])))
	return int(int32(r1))
}

// posix_spawn_child_fexecve is never called on darwin (PATH_HAVE_FEXECVE).
//
//go:nosplit
func posix_spawn_child_fexecve(fd int, argv, envp **byte) {}

// posix_spawnp is os.posix_spawnp for child and the program file. It
// returns the pid and 0, or -1 and the error number.
//
// orochi: the search of PATH, as execvp(3) describes it. A file that the
// kernel has no format for is a script of /bin/sh. After E2BIG, ENOMEM and
// ETXTBSY there is no other attempt; after any other error the search goes
// on unless the file is there and is not refused with EACCES. The error of
// the whole search is EACCES when a file was refused, and ENOENT otherwise.
// Each attempt is a child of its own, so stat skips the directories without
// the file, but for the last one, whose child does the file actions and may
// report their error instead.
func posix_spawnp(ts *ThreadState, child *posix_spawn_child, file string) (int, int) {
	try := func(path string) (int, int) {
		child.paths = []*byte{posixsubprocess_nul(path)}
		pid, err := posix_spawn_run(child)
		if unix.Errno(err) == unix.ENOEXEC {
			argv := child.argv
			child.argv = append([]*byte{argv[0], posixsubprocess_nul(path)}, argv[1:]...)
			child.paths = []*byte{posixsubprocess_nul("/bin/sh")}
			pid, err = posix_spawn_run(child)
			child.argv = argv
		}
		return pid, err
	}

	if strings.Contains(file, "/") {
		return try(file)
	}
	if file == "" {
		return -1, int(unix.ENOENT)
	}
	result := int(unix.ENOENT)
	dirs := posix_spawn_PATH(ts)
	for i, dir := range dirs {
		if dir == "" {
			dir = "." // the current directory
		}
		path := dir + "/" + file
		var st unix.Stat_t
		found := unix.Stat(path, &st)
		if (found == unix.ENOENT || found == unix.ENOTDIR) && i < len(dirs)-1 {
			continue
		}
		pid, err := try(path)
		switch unix.Errno(err) {
		case 0, unix.E2BIG, unix.ENOMEM, unix.ETXTBSY:
			return pid, err
		case unix.EACCES:
			if found == nil {
				result = err
			}
		case unix.ENOENT, unix.ENOTDIR, unix.ELOOP, unix.ENAMETOOLONG:
			// Of the path, or of the interpreter that the file names.
		default:
			if found == nil {
				return pid, err
			}
		}
	}
	return -1, result
}
