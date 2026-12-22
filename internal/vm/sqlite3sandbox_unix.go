//go:build !orochi_nosqlite && (darwin || linux)

package vm

import (
	"errors"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
	"modernc.org/libc"
	"modernc.org/libc/sys/types"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteSyscalls holds the system calls of SQLite's unix VFSes (one table
// for all of them) that name files, as they were before
// sqliteInstallSandboxHooks replaced them: the replacements call them for
// a thread whose interpreter has no sandbox. mmap and mremap, which map a
// WAL's index and, with PRAGMA mmap_size, the database, tell
// runtime_end_maps.go what they mapped.
var sqliteSyscalls struct {
	once                                                      sync.Once
	ok                                                        bool
	open, access, stat, lstat, readlink, unlink, mkdir, rmdir uintptr
	mmap, mremap                                              uintptr
}

// sqliteInstallSandboxHooks replaces those system calls, once. Every
// connection calls it before it opens its database, so that no thread is
// in SQLite's file code when the table changes.
func sqliteInstallSandboxHooks(tls *libc.TLS) {
	sqliteSyscalls.once.Do(func() {
		vfs := sqlite3.Xsqlite3_vfs_find(tls, 0)
		if vfs == 0 {
			return
		}
		var v sqlite3.Tsqlite3_vfs
		version := libc.AtomicLoadNInt32(vfs+unsafe.Offsetof(v.FiVersion), 0)
		getp := libc.AtomicLoadNUintptr(vfs+unsafe.Offsetof(v.FxGetSystemCall), 0)
		setp := libc.AtomicLoadNUintptr(vfs+unsafe.Offsetof(v.FxSetSystemCall), 0)
		if version < 3 || getp == 0 || setp == 0 {
			return
		}
		get := *(*func(*libc.TLS, uintptr, uintptr) uintptr)(unsafe.Pointer(&struct{ uintptr }{getp}))
		set := *(*func(*libc.TLS, uintptr, uintptr, uintptr) int32)(unsafe.Pointer(&struct{ uintptr }{setp}))
		hooks := []struct {
			name string
			def  *uintptr
			fn   uintptr
		}{
			{"open", &sqliteSyscalls.open, sqliteCFuncPointer(sqliteSandboxOpen)},
			{"access", &sqliteSyscalls.access, sqliteCFuncPointer(sqliteSandboxAccess)},
			{"stat", &sqliteSyscalls.stat, sqliteCFuncPointer(sqliteSandboxStat)},
			{"lstat", &sqliteSyscalls.lstat, sqliteCFuncPointer(sqliteSandboxLstat)},
			{"readlink", &sqliteSyscalls.readlink, sqliteCFuncPointer(sqliteSandboxReadlink)},
			{"unlink", &sqliteSyscalls.unlink, sqliteCFuncPointer(sqliteSandboxUnlink)},
			{"mkdir", &sqliteSyscalls.mkdir, sqliteCFuncPointer(sqliteSandboxMkdir)},
			{"rmdir", &sqliteSyscalls.rmdir, sqliteCFuncPointer(sqliteSandboxRmdir)},
			{"mmap", &sqliteSyscalls.mmap, sqliteCFuncPointer(sqliteMmap)},
			{"mremap", &sqliteSyscalls.mremap, sqliteCFuncPointer(sqliteMremap)},
		}
		for _, h := range hooks {
			z := sqliteCString(tls, h.name)
			*h.def = get(tls, vfs, z)
			libc.Xfree(tls, z)
			if *h.def == 0 && h.def != &sqliteSyscalls.mremap {
				return
			}
		}
		for _, h := range hooks {
			if *h.def == 0 {
				continue // no mremap on macOS
			}
			z := sqliteCString(tls, h.name)
			rc := set(tls, vfs, z, h.fn)
			libc.Xfree(tls, z)
			if rc != sqlite3.SQLITE_OK {
				return
			}
		}
		sqliteSyscalls.ok = true
	})
}

// sqliteSandboxHooksReady reports whether SQLite's files are checked: a
// sandboxed interpreter cannot connect otherwise.
func sqliteSandboxHooksReady() bool { return sqliteSyscalls.ok }

// sqliteSandboxOf returns the sandbox of the interpreter whose thread calls
// SQLite with tls, or nil.
func sqliteSandboxOf(tls *libc.TLS) *Sandbox {
	if sandboxLive.Load() == 0 {
		return nil
	}
	if ts := sqliteTSOfTLS(tls); ts != nil {
		return ts.interp.sandbox
	}
	return nil
}

// sqliteSetErrno sets the errno of tls to that of err: EACCES or EPERM for
// a refusal of the sandbox.
func sqliteSetErrno(tls *libc.TLS, err error) {
	errno := int32(unix.EIO)
	var en unix.Errno
	if e, ok := sandboxErrno(err); ok {
		errno = int32(e &^ sandboxErrnoFlag)
	} else if errors.As(err, &en) {
		errno = int32(en)
	}
	libc.AtomicStoreNInt32(libc.X__errno_location(tls), errno, 0)
}

// sqliteStoreStat copies st to the struct stat at buf, which has its
// layout (modernc.org/libc fills one with unix.Stat or the kernel's).
func sqliteStoreStat(buf uintptr, st *unix.Stat_t) {
	words := unsafe.Slice((*uint64)(unsafe.Pointer(st)), unsafe.Sizeof(*st)/8)
	for i, w := range words {
		libc.AtomicStoreNUint64(buf+uintptr(i)*8, w, 0)
	}
}

// sqliteTempDir reports whether dir is one that unixTempFileDir tries for
// SQLite's temporary files: sqlite3_temp_directory, $SQLITE_TMPDIR,
// $TMPDIR (of the process, which only the host sets), /var/tmp, /usr/tmp,
// /tmp or ".".
func sqliteTempDir(tls *libc.TLS, dir string) bool {
	switch dir {
	case "/var/tmp", "/usr/tmp", "/tmp", ".":
		return true
	}
	if p := sqlite3.Xsqlite3_temp_directory; p != 0 && libc.GoString(p) == dir {
		return true
	}
	for _, name := range [...]string{"SQLITE_TMPDIR", "TMPDIR"} {
		z := sqliteCString(tls, name)
		v := libc.Xgetenv(tls, z)
		libc.Xfree(tls, z)
		if v != 0 && libc.GoString(v) == dir {
			return true
		}
	}
	return false
}

// sqliteTempFile reports whether path is a temporary file of SQLite, as
// unixGetTempname names it ("etilqs_" and hexadecimal digits in a
// directory of sqliteTempDir), for an open with flags that makes a new file
// (O_CREAT|O_EXCL) or, with flags -1, for another call.
func sqliteTempFile(tls *libc.TLS, path string, flags int32) bool {
	if flags != -1 && flags&(unix.O_CREAT|unix.O_EXCL) != unix.O_CREAT|unix.O_EXCL {
		return false
	}
	i := strings.LastIndex(path, "/etilqs_")
	if i < 0 {
		return false
	}
	hex := path[i+len("/etilqs_"):]
	if len(hex) == 0 || len(hex) > 16 {
		return false
	}
	for j := 0; j < len(hex); j++ {
		if c := hex[j]; !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return sqliteTempDir(tls, path[:i])
}

func sqliteSandboxOpen(tls *libc.TLS, path uintptr, flags, mode int32) int32 {
	if ts := sqliteTSOfTLS(tls); ts != nil && ts.cancel != nil {
		// The open of a FIFO would wait for its other end, where nothing
		// interrupts it. O_NONBLOCK means nothing for a regular file.
		flags |= unix.O_NONBLOCK
	}
	if sb := sqliteSandboxOf(tls); sb != nil {
		if p := libc.GoString(path); !sqliteTempFile(tls, p, flags) {
			fd, err := sb.Open(p, int(flags), uint32(mode))
			if err != nil {
				sqliteSetErrno(tls, err)
				return -1
			}
			return int32(fd)
		}
	}
	return (*(*func(*libc.TLS, uintptr, int32, int32) int32)(unsafe.Pointer(&struct{ uintptr }{sqliteSyscalls.open})))(tls, path, flags, mode)
}

func sqliteSandboxAccess(tls *libc.TLS, path uintptr, mode int32) int32 {
	if sb := sqliteSandboxOf(tls); sb != nil {
		if p := libc.GoString(path); !sqliteTempDir(tls, p) && !sqliteTempFile(tls, p, -1) {
			if err := sb.Access(p, uint32(mode), true, false); err != nil {
				sqliteSetErrno(tls, err)
				return -1
			}
			return 0
		}
	}
	return (*(*func(*libc.TLS, uintptr, int32) int32)(unsafe.Pointer(&struct{ uintptr }{sqliteSyscalls.access})))(tls, path, mode)
}

func sqliteSandboxStat(tls *libc.TLS, path, buf uintptr) int32 {
	if sb := sqliteSandboxOf(tls); sb != nil {
		if p := libc.GoString(path); !sqliteTempDir(tls, p) {
			var st unix.Stat_t
			if err := sb.Stat(p, true, &st); err != nil {
				sqliteSetErrno(tls, err)
				return -1
			}
			sqliteStoreStat(buf, &st)
			return 0
		}
	}
	return (*(*func(*libc.TLS, uintptr, uintptr) int32)(unsafe.Pointer(&struct{ uintptr }{sqliteSyscalls.stat})))(tls, path, buf)
}

// sqliteSandboxLstat is lstat for unixFullPathname, which looks at each
// component of a path for links: a component the sandbox does not show is
// one that does not exist, so that the path is left as it is (the walk of
// its open resolves it).
func sqliteSandboxLstat(tls *libc.TLS, path, buf uintptr) int32 {
	if sb := sqliteSandboxOf(tls); sb != nil {
		var st unix.Stat_t
		if err := sb.Stat(libc.GoString(path), false, &st); err != nil {
			if _, denied := sandboxErrno(err); denied {
				err = unix.ENOENT
			}
			sqliteSetErrno(tls, err)
			return -1
		}
		sqliteStoreStat(buf, &st)
		return 0
	}
	return (*(*func(*libc.TLS, uintptr, uintptr) int32)(unsafe.Pointer(&struct{ uintptr }{sqliteSyscalls.lstat})))(tls, path, buf)
}

func sqliteSandboxReadlink(tls *libc.TLS, path, buf uintptr, size sqlite3.Tsize_t) sqlite3.Tssize_t {
	if sb := sqliteSandboxOf(tls); sb != nil {
		target, err := sb.Readlink(libc.GoString(path))
		if err != nil {
			sqliteSetErrno(tls, err)
			return -1
		}
		n := min(len(target), int(size))
		for i := 0; i < n; i++ {
			libc.AtomicStoreNUint8(buf+uintptr(i), target[i], 0)
		}
		return sqlite3.Tssize_t(n)
	}
	return (*(*func(*libc.TLS, uintptr, uintptr, sqlite3.Tsize_t) sqlite3.Tssize_t)(unsafe.Pointer(&struct{ uintptr }{sqliteSyscalls.readlink})))(tls, path, buf, size)
}

func sqliteSandboxUnlink(tls *libc.TLS, path uintptr) int32 {
	if sb := sqliteSandboxOf(tls); sb != nil {
		if p := libc.GoString(path); !sqliteTempFile(tls, p, -1) {
			if err := sb.Unlink(p, false); err != nil {
				sqliteSetErrno(tls, err)
				return -1
			}
			return 0
		}
	}
	return (*(*func(*libc.TLS, uintptr) int32)(unsafe.Pointer(&struct{ uintptr }{sqliteSyscalls.unlink})))(tls, path)
}

func sqliteSandboxMkdir(tls *libc.TLS, path uintptr, mode sqlite3.Tmode_t) int32 {
	if sb := sqliteSandboxOf(tls); sb != nil {
		if err := sb.Mkdir(libc.GoString(path), uint32(mode)); err != nil {
			sqliteSetErrno(tls, err)
			return -1
		}
		return 0
	}
	return (*(*func(*libc.TLS, uintptr, sqlite3.Tmode_t) int32)(unsafe.Pointer(&struct{ uintptr }{sqliteSyscalls.mkdir})))(tls, path, mode)
}

func sqliteSandboxRmdir(tls *libc.TLS, path uintptr) int32 {
	if sb := sqliteSandboxOf(tls); sb != nil {
		if err := sb.Unlink(libc.GoString(path), true); err != nil {
			sqliteSetErrno(tls, err)
			return -1
		}
		return 0
	}
	return (*(*func(*libc.TLS, uintptr) int32)(unsafe.Pointer(&struct{ uintptr }{sqliteSyscalls.rmdir})))(tls, path)
}

// The size of a Stat_t is a multiple of 8: sqliteStoreStat copies whole
// words.
var _ = [1]struct{}{}[unsafe.Sizeof(unix.Stat_t{})%8]

// sqliteMmap is SQLite's mmap.
func sqliteMmap(tls *libc.TLS, addr uintptr, size types.Size_t, prot, flags, fd int32, offset types.Off_t) uintptr {
	p := (*(*func(*libc.TLS, uintptr, types.Size_t, int32, int32, int32, types.Off_t) uintptr)(unsafe.Pointer(&struct{ uintptr }{sqliteSyscalls.mmap})))(tls, addr, size, prot, flags, fd, offset)
	if p != ^uintptr(0) { // MAP_FAILED
		mapped_add(p, uintptr(size))
	}
	return p
}

// sqliteMremap is SQLite's mremap.
func sqliteMremap(tls *libc.TLS, addr uintptr, old, size types.Size_t, flags int32, va uintptr) uintptr {
	p := (*(*func(*libc.TLS, uintptr, types.Size_t, types.Size_t, int32, uintptr) uintptr)(unsafe.Pointer(&struct{ uintptr }{sqliteSyscalls.mremap})))(tls, addr, old, size, flags, va)
	if p != ^uintptr(0) {
		mapped_add(p, uintptr(size))
	}
	return p
}
