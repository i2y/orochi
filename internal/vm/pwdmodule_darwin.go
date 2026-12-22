//go:build darwin || linux

// The darwin password database of pwdmodule.go: libSystem's getpwuid_r,
// getpwnam_r and the getpwent iteration, called through trampolines
// (pwdmodule_darwin.s) as golang.org/x/sys/unix calls the C library, for
// the same struct passwd that CPython's pwdmodule.c fills.
//
// orochi: libSystem's memory is opaque to Go — a uintptr of libSystem's
// must never become an unsafe.Pointer (vet's unsafeptr check, and the
// garbage collector's, both agree) — so the strings and the structures
// that getpwent returns are read by libSystem itself, through strlen and
// memcpy trampolines.

package vm

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The layout of darwin's struct passwd (<pwd.h>): the pointers and
// fields at their offsets in the 72 bytes of the 64-bit structure.
const (
	sizeof_passwd        = 72
	passwd_pw_name_off   = 0
	passwd_pw_passwd_off = 8
	passwd_pw_uid_off    = 16
	passwd_pw_gid_off    = 20
	passwd_pw_gecos_off  = 40
	passwd_pw_dir_off    = 48
	passwd_pw_shell_off  = 56
)

var pwd_memcpy_trampoline_addr uintptr

//go:cgo_import_dynamic pwd_libc_memcpy memcpy "/usr/lib/libSystem.B.dylib"

var pwd_strlen_trampoline_addr uintptr

//go:cgo_import_dynamic pwd_libc_strlen strlen "/usr/lib/libSystem.B.dylib"

// libcCopy copies n bytes of libSystem's memory at src into dst with
// libSystem's memcpy.
func libcCopy(dst *byte, src uintptr, n int) {
	if n == 0 {
		return
	}
	posix_syscall(pwd_memcpy_trampoline_addr, uintptr(unsafe.Pointer(dst)), src, uintptr(n))
}

// libcCopyValue reads the bytes of one uintptr of libSystem's memory at src.
func libcCopyValue(src uintptr) uintptr {
	var v uintptr
	libcCopy((*byte)(unsafe.Pointer(&v)), src, 8)
	return v
}

// libcString reads the C string of libSystem's memory at p, sized by
// libSystem's strlen.
func libcString(p uintptr) string {
	if p == 0 {
		return ""
	}
	// The strings of the password database are short; the bound only
	// stops a corrupt entry from copying without end.
	const maxLen = 1 << 20
	n, _, _ := posix_syscall(pwd_strlen_trampoline_addr, p, 0, 0)
	if n == 0 {
		return ""
	}
	if n > maxLen {
		n = maxLen
	}
	buf := make([]byte, n)
	libcCopy(&buf[0], p, int(n))
	return string(buf)
}

// passwdPtrAt returns the foreign pointer field of the struct passwd
// copy at pw.
func passwdPtrAt(pw []byte, off uintptr) uintptr {
	return *(*uintptr)(unsafe.Pointer(&pw[off]))
}

// passwdUint32At returns the 32-bit field of the struct passwd copy at pw.
func passwdUint32At(pw []byte, off uintptr) uint32 {
	return *(*uint32)(unsafe.Pointer(&pw[off]))
}

// pwdEntryOfPasswd reads the struct passwd copy at pw into a Go entry.
// The strings of its fields are in libSystem's memory, which libcString
// copies before the entry's database call returns.
func pwdEntryOfPasswd(pw []byte) *pwdEntry {
	return &pwdEntry{
		pwName:   libcString(passwdPtrAt(pw, passwd_pw_name_off)),
		pwPasswd: libcString(passwdPtrAt(pw, passwd_pw_passwd_off)),
		pwUid:    passwdUint32At(pw, passwd_pw_uid_off),
		pwGid:    passwdUint32At(pw, passwd_pw_gid_off),
		pwGecos:  libcString(passwdPtrAt(pw, passwd_pw_gecos_off)),
		pwDir:    libcString(passwdPtrAt(pw, passwd_pw_dir_off)),
		pwShell:  libcString(passwdPtrAt(pw, passwd_pw_shell_off)),
	}
}

var pwd_getpwuid_r_trampoline_addr uintptr

//go:cgo_import_dynamic pwd_libc_getpwuid_r getpwuid_r "/usr/lib/libSystem.B.dylib"

var pwd_getpwnam_r_trampoline_addr uintptr

//go:cgo_import_dynamic pwd_libc_getpwnam_r getpwnam_r "/usr/lib/libSystem.B.dylib"

var pwd_getpwent_trampoline_addr uintptr

//go:cgo_import_dynamic pwd_libc_getpwent getpwent "/usr/lib/libSystem.B.dylib"

var pwd_setpwent_trampoline_addr uintptr

//go:cgo_import_dynamic pwd_libc_setpwent setpwent "/usr/lib/libSystem.B.dylib"

var pwd_endpwent_trampoline_addr uintptr

//go:cgo_import_dynamic pwd_libc_endpwent endpwent "/usr/lib/libSystem.B.dylib"

// posix_getpwuid_r is libSystem's getpwuid_r: the entry of uid, with
// found false when there is none. orochi: the buffer is a Go slice that
// the ERANGE growth reallocates, as CPython's loop does.
func posix_getpwuid_r(ts *ThreadState, uid uint32) (p *pwdEntry, found bool) {
	bufsize := 1024 // DEFAULT_BUFFER_SIZE
	for {
		buf := make([]byte, bufsize)
		pw := make([]byte, sizeof_passwd)
		var result uintptr
		status, _, _ := posix_syscall6(pwd_getpwuid_r_trampoline_addr,
			uintptr(uid),
			uintptr(unsafe.Pointer(&pw[0])),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(bufsize),
			uintptr(unsafe.Pointer(&result)),
			0)
		if status != 0 {
			if int(status) == int(unix.ERANGE) {
				bufsize <<= 1
				continue
			}
			return nil, false
		}
		if result == 0 {
			return nil, false
		}
		return pwdEntryOfPasswd(pw), true
	}
}

// posix_getpwnam_r is libSystem's getpwnam_r: the entry of name, with
// found false when there is none.
func posix_getpwnam_r(ts *ThreadState, name string) (p *pwdEntry, found bool) {
	nameBuf := append([]byte(name), 0)
	bufsize := 1024 // DEFAULT_BUFFER_SIZE
	for {
		buf := make([]byte, bufsize)
		pw := make([]byte, sizeof_passwd)
		var result uintptr
		status, _, _ := posix_syscall6(pwd_getpwnam_r_trampoline_addr,
			uintptr(unsafe.Pointer(&nameBuf[0])),
			uintptr(unsafe.Pointer(&pw[0])),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(bufsize),
			uintptr(unsafe.Pointer(&result)),
			0)
		if status != 0 {
			if int(status) == int(unix.ERANGE) {
				bufsize <<= 1
				continue
			}
			return nil, false
		}
		if result == 0 {
			return nil, false
		}
		return pwdEntryOfPasswd(pw), true
	}
}

// posix_getpwent_all is the iteration of pwd.getpwall: setpwent, the
// entries of getpwent until NULL, and endpwent, as libSystem iterates
// the directory. orochi: the static struct passwd that getpwent returns
// is copied into a Go entry before the next call, as mkpwent copies the
// strings in C.
func posix_getpwent_all(ts *ThreadState) []*pwdEntry {
	// orochi: libSystem keeps the iteration of getpwent in thread-local
	// storage, so the goroutine must not migrate between the calls.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	posix_syscall(pwd_setpwent_trampoline_addr, 0, 0, 0)
	var entries []*pwdEntry
	pw := make([]byte, sizeof_passwd)
	for {
		r1, _, _ := posix_syscallPtr(pwd_getpwent_trampoline_addr, 0, 0, 0)
		if r1 == 0 {
			break
		}
		libcCopy(&pw[0], r1, sizeof_passwd)
		entries = append(entries, pwdEntryOfPasswd(pw))
	}
	posix_syscall(pwd_endpwent_trampoline_addr, 0, 0, 0)
	return entries
}
