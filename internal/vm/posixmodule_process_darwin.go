//go:build darwin

// The darwin parts of posixmodule_process_unix.go and
// posixmodule_tty_unix.go: the C library functions that
// golang.org/x/sys/unix does not have, called through trampolines
// (posixmodule_process_darwin.s).

package vm

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

var posix_proc_killpg_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_killpg killpg "/usr/lib/libSystem.B.dylib"

var posix_proc_nice_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_nice nice "/usr/lib/libSystem.B.dylib"

var posix_proc_getpriority_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_getpriority getpriority "/usr/lib/libSystem.B.dylib"

var posix_proc_sched_get_priority_max_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_sched_get_priority_max sched_get_priority_max "/usr/lib/libSystem.B.dylib"

var posix_proc_sched_get_priority_min_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_sched_get_priority_min sched_get_priority_min "/usr/lib/libSystem.B.dylib"

var posix_proc_getgrouplist_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_getgrouplist getgrouplist "/usr/lib/libSystem.B.dylib"

var posix_proc_initgroups_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_initgroups initgroups "/usr/lib/libSystem.B.dylib"

var posix_proc_ttyname_r_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_ttyname_r ttyname_r "/usr/lib/libSystem.B.dylib"

var posix_proc_posix_openpt_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_posix_openpt posix_openpt "/usr/lib/libSystem.B.dylib"

var posix_proc_grantpt_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_grantpt grantpt "/usr/lib/libSystem.B.dylib"

var posix_proc_unlockpt_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_unlockpt unlockpt "/usr/lib/libSystem.B.dylib"

var posix_proc_ptsname_r_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_ptsname_r ptsname_r "/usr/lib/libSystem.B.dylib"

var posix_proc_login_tty_trampoline_addr uintptr

//go:cgo_import_dynamic posix_proc_libc_login_tty login_tty "/usr/lib/libSystem.B.dylib"

// posix_syscall_errno calls a C library function whose result -1 is an
// error only when it sets errno, which it clears first. It returns the
// int result and errno, or 0.
func posix_syscall_errno(fn, a1, a2 uintptr) (int, int) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	posix_syscall(posix_zeroerrno_trampoline_addr, 0, 0, 0)
	r1, _, errno := posix_syscall(fn, a1, a2, 0)
	return int(int32(r1)), int(errno)
}

// posix_syscall_error is the error of a C library function that returned
// -1 with errno e, or nil.
func posix_syscall_error(r1 uintptr, e syscall.Errno) error {
	if int32(r1) == -1 {
		return e
	}
	return nil
}

// posix_killpg is the C library's killpg.
func posix_killpg(pgid int, sig int) error {
	r1, _, e := posix_syscall(posix_proc_killpg_trampoline_addr, uintptr(pgid), uintptr(sig), 0)
	return posix_syscall_error(r1, e)
}

// posix_nice is the C library's nice: the new priority and errno, which is
// 0 when a priority of -1 is no error.
func posix_nice(increment int) (int, int) {
	return posix_syscall_errno(posix_proc_nice_trampoline_addr, uintptr(increment), 0)
}

// posix_getpriority is the C library's getpriority, with errno as
// posix_nice returns it.
func posix_getpriority(which int, who int) (int, int) {
	return posix_syscall_errno(posix_proc_getpriority_trampoline_addr, uintptr(which), uintptr(who))
}

// posix_setpriority is the C library's setpriority. orochi: with
// PRIO_DARWIN_THREAD it changes the thread of the process that runs the
// calling goroutine.
func posix_setpriority(which int, who int, priority int) error {
	return unix.Setpriority(which, who, priority)
}

// sched_get_priority_max is the C library's: its result and errno.
func sched_get_priority_max(policy int) (int, int) {
	return posix_syscall_errno(posix_proc_sched_get_priority_max_trampoline_addr, uintptr(policy), 0)
}

// sched_get_priority_min is the C library's: its result and errno.
func sched_get_priority_min(policy int) (int, int) {
	return posix_syscall_errno(posix_proc_sched_get_priority_min_trampoline_addr, uintptr(policy), 0)
}

// posix_seteuid is the C library's seteuid.
func posix_seteuid(euid uint32) error { return unix.Seteuid(int(euid)) }

// posix_setegid is the C library's setegid.
func posix_setegid(egid uint32) error { return unix.Setegid(int(egid)) }

// posix_getgrouplist is the C library's getgrouplist with os.getgrouplist's
// loop: the groups of user with basegid, in a list that starts with room
// for ngroups and doubles while it is too small. It returns false when the
// list would be larger than an int.
func posix_getgrouplist(user string, basegid uint32, ngroups int) ([]uint32, bool) {
	name := posixsubprocess_nul(user)
	for {
		groups := make([]uint32, ngroups)
		n := int32(ngroups)
		r1, _, _ := posix_syscall6(posix_proc_getgrouplist_trampoline_addr,
			uintptr(unsafe.Pointer(name)), uintptr(basegid),
			uintptr(unsafe.Pointer(&groups[0])), uintptr(unsafe.Pointer(&n)), 0, 0)
		if int32(r1) != -1 {
			/* Success */
			return groups[:n], true
		}
		/* getgrouplist() fails if the group list is too small */
		if int(n) > ngroups {
			ngroups = int(n)
			continue
		}
		/* Double the group list size */
		if ngroups > 0x7fffffff/2 {
			return nil, false
		}
		ngroups *= 2
	}
}

// posix_initgroups is the C library's initgroups.
func posix_initgroups(user string, basegid uint32) error {
	r1, _, e := posix_syscall(posix_proc_initgroups_trampoline_addr,
		uintptr(unsafe.Pointer(posixsubprocess_nul(user))), uintptr(basegid), 0)
	return posix_syscall_error(r1, e)
}

// ttyname_r is the C library's: the name of the terminal of fd, or its
// error number.
func ttyname_r(fd int) (string, int) {
	const _SC_TTY_NAME_MAX = 101
	size, errno := posix_sysconf(_SC_TTY_NAME_MAX)
	if size == -1 {
		return "", errno
	}
	buffer := make([]byte, size)
	r1, _, _ := posix_syscall(posix_proc_ttyname_r_trampoline_addr, uintptr(fd),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(size))
	if ret := int(int32(r1)); ret != 0 {
		return "", ret
	}
	return charbuf_str(buffer), 0
}

// posix_openpt is the C library's.
func posix_openpt(oflag int) (int, error) {
	r1, _, e := posix_syscall(posix_proc_posix_openpt_trampoline_addr, uintptr(oflag), 0, 0)
	return int(int32(r1)), posix_syscall_error(r1, e)
}

// grantpt is the C library's.
func grantpt(fd int) error {
	r1, _, e := posix_syscall(posix_proc_grantpt_trampoline_addr, uintptr(fd), 0, 0)
	return posix_syscall_error(r1, e)
}

// unlockpt is the C library's.
func unlockpt(fd int) error {
	r1, _, e := posix_syscall(posix_proc_unlockpt_trampoline_addr, uintptr(fd), 0, 0)
	return posix_syscall_error(r1, e)
}

// ptsname_r is the C library's: the name of the slave of the
// pseudo-terminal fd, or its result when that is not 0, which
// os.ptsname takes for an errno.
func ptsname_r(fd int) (string, int) {
	name := make([]byte, 1024+1) // MAXPATHLEN + 1
	r1, _, _ := posix_syscall(posix_proc_ptsname_r_trampoline_addr, uintptr(fd),
		uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	if ret := int(int32(r1)); ret != 0 {
		return "", ret
	}
	return charbuf_str(name), 0
}

// login_tty is the C library's.
func login_tty(fd int) error {
	r1, _, e := posix_syscall(posix_proc_login_tty_trampoline_addr, uintptr(fd), 0, 0)
	return posix_syscall_error(r1, e)
}

// need_terminal returns the kernel's error unless fd is a terminal. For the
// devices where that is ENODEV, the C library's functions give ENOTTY.
func need_terminal(fd int) error {
	_, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err == unix.ENODEV {
		return unix.ENOTTY
	}
	return err
}

// tcgetpgrp is the C library's. It asks for a terminal first: the kernel
// answers for a pipe or a socket, which has a process group for SIGIO.
func tcgetpgrp(fd int) (int, error) {
	if err := need_terminal(fd); err != nil {
		return -1, err
	}
	return unix.IoctlGetInt(fd, unix.TIOCGPGRP)
}

// tcsetpgrp is the C library's, for a terminal as tcgetpgrp.
func tcsetpgrp(fd int, pgrp int) error {
	if err := need_terminal(fd); err != nil {
		return err
	}
	return unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, pgrp)
}

// posix_platform_methods are the functions of the module that darwin has
// and linux does not.
var posix_platform_methods []PyMethodDef

// posix_add_sched_param is without effect: darwin has none of the
// functions that take a sched_param.
func posix_add_sched_param(ts *ThreadState, m Value, state *_posixstate, newState bool) int { return 0 }
