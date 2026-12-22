//go:build darwin || linux

// The darwin group database of grpmodule.go: libSystem's getgrgid_r,
// getgrnam_r and the getgrent iteration, called through the trampolines
// of pwdmodule_darwin.s, for the same struct group that CPython's
// grpmodule.c fills.

package vm

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The layout of darwin's struct group (<grp.h>): the fields at their
// offsets in the 32 bytes of the 64-bit structure.
const (
	sizeof_group        = 32
	group_gr_name_off   = 0
	group_gr_passwd_off = 8
	group_gr_gid_off    = 16
	group_gr_mem_off    = 24
)

// grpEntryOfGroup reads the struct group copy at gr into a Go entry.
// orochi: gr_mem is a NULL-terminated array of libSystem pointers,
// walked one word at a time with libSystem's memcpy (libcCopyValue), as
// cstringAtPtr does for the strings.
func grpEntryOfGroup(gr []byte) *grpEntry {
	entry := &grpEntry{
		grName:   libcString(passwdPtrAt(gr, group_gr_name_off)),
		grPasswd: libcString(passwdPtrAt(gr, group_gr_passwd_off)),
		grGid:    passwdUint32At(gr, group_gr_gid_off),
	}
	// gr_mem is a NULL-terminated array of C strings.
	mem := passwdPtrAt(gr, group_gr_mem_off)
	for i := uintptr(0); mem != 0; i++ {
		p := libcCopyValue(mem + i*8)
		if p == 0 {
			break
		}
		entry.grMem = append(entry.grMem, libcString(p))
	}
	return entry
}

var grp_getgrgid_r_trampoline_addr uintptr

//go:cgo_import_dynamic grp_libc_getgrgid_r getgrgid_r "/usr/lib/libSystem.B.dylib"

var grp_getgrnam_r_trampoline_addr uintptr

//go:cgo_import_dynamic grp_libc_getgrnam_r getgrnam_r "/usr/lib/libSystem.B.dylib"

var grp_getgrent_trampoline_addr uintptr

//go:cgo_import_dynamic grp_libc_getgrent getgrent "/usr/lib/libSystem.B.dylib"

var grp_setgrent_trampoline_addr uintptr

//go:cgo_import_dynamic grp_libc_setgrent setgrent "/usr/lib/libSystem.B.dylib"

var grp_endgrent_trampoline_addr uintptr

//go:cgo_import_dynamic grp_libc_endgrent endgrent "/usr/lib/libSystem.B.dylib"

// posix_getgrgid_r is libSystem's getgrgid_r: the entry of gid, with
// found false when there is none. orochi: the buffer is a Go slice that
// the ERANGE growth reallocates, as CPython's loop does.
func posix_getgrgid_r(ts *ThreadState, gid uint32) (p *grpEntry, found bool) {
	bufsize := 1024 // DEFAULT_BUFFER_SIZE
	for {
		buf := make([]byte, bufsize)
		gr := make([]byte, sizeof_group)
		var result uintptr
		status, _, _ := posix_syscall6(grp_getgrgid_r_trampoline_addr,
			uintptr(gid),
			uintptr(unsafe.Pointer(&gr[0])),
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
		return grpEntryOfGroup(gr), true
	}
}

// posix_getgrnam_r is libSystem's getgrnam_r: the entry of name, with
// found false when there is none.
func posix_getgrnam_r(ts *ThreadState, name string) (p *grpEntry, found bool) {
	nameBuf := append([]byte(name), 0)
	bufsize := 1024 // DEFAULT_BUFFER_SIZE
	for {
		buf := make([]byte, bufsize)
		gr := make([]byte, sizeof_group)
		var result uintptr
		status, _, _ := posix_syscall6(grp_getgrnam_r_trampoline_addr,
			uintptr(unsafe.Pointer(&nameBuf[0])),
			uintptr(unsafe.Pointer(&gr[0])),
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
		return grpEntryOfGroup(gr), true
	}
}

// posix_getgrent_all is the iteration of grp.getgrall: setgrent, the
// entries of getgrent until NULL, and endgrent, as libSystem iterates
// the directory. orochi: the static struct group that getgrent returns
// is copied into a Go entry before the next call, as mkgrent copies the
// strings in C.
func posix_getgrent_all(ts *ThreadState) []*grpEntry {
	// orochi: libSystem keeps the iteration of getgrent in thread-local
	// storage, so the goroutine must not migrate between the calls.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	posix_syscall(grp_setgrent_trampoline_addr, 0, 0, 0)
	var entries []*grpEntry
	gr := make([]byte, sizeof_group)
	for {
		r1, _, _ := posix_syscallPtr(grp_getgrent_trampoline_addr, 0, 0, 0)
		if r1 == 0 {
			break
		}
		libcCopy(&gr[0], r1, sizeof_group)
		entries = append(entries, grpEntryOfGroup(gr))
	}
	posix_syscall(grp_endgrent_trampoline_addr, 0, 0, 0)
	return entries
}
