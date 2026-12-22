//go:build darwin

// The darwin parts of mmapmodule.go: the constants of <sys/mman.h> that
// mmap_exec adds, macOS's F_FULLFSYNC, and the absence of mremap.

package vm

import "golang.org/x/sys/unix"

// mmap_F_FULLFSYNC is <sys/fcntl.h>'s F_FULLFSYNC.
const mmap_F_FULLFSYNC = 51

// mmap_HAVE_MREMAP is CPython's HAVE_MREMAP on darwin.
const mmap_HAVE_MREMAP = false

// mmap_mremap is unreachable on darwin (mmap_HAVE_MREMAP is false).
func mmap_mremap(data []byte, new_size int) ([]byte, error) {
	return nil, unix.ENOSYS
}

// mmap_fullfsync is mmapmodule.c's macOS workaround for issue #11277:
// fsync(2) is not enough on OS X; fcntl(fd, F_FULLFSYNC) forces DISKSYNC.
func mmap_fullfsync(ts *ThreadState, fd int) {
	if fd != -1 {
		_ = libc_fcntl(ts, fd, mmap_F_FULLFSYNC, 0)
	}
}

// mmap_annotate is _PyAnnotateMemoryMap where PR_SET_VMA_ANON_NAME does
// not exist: it does nothing.
func mmap_annotate(ts *ThreadState, data []byte, name string) int { return 0 }

func mmap_add_platform_constants(ts *ThreadState, module Value) int {
	constants := []struct {
		name  string
		value int64
	}{
		{"PROT_EXEC", 0x4},
		{"PROT_READ", 0x1},
		{"PROT_WRITE", 0x2},
		{"MAP_SHARED", 0x1},
		{"MAP_PRIVATE", 0x2},
		{"MAP_ANON", 0x1000},
		{"MAP_ANONYMOUS", 0x1000},
		{"MAP_NORESERVE", 0x40},
		{"MAP_NOEXTEND", 0x100},
		{"MAP_HASSEMAPHORE", 0x200},
		{"MAP_NOCACHE", 0x400},
		{"MAP_JIT", 0x800},
		{"MAP_RESILIENT_CODESIGN", 0x2000},
		{"MAP_RESILIENT_MEDIA", 0x4000},
		{"MAP_32BIT", 0x8000},
		{"MAP_TRANSLATED_ALLOW_EXECUTE", 0x20000},
		{"MAP_UNIX03", 0x40000},
		{"MAP_TPRO", 0x80000},
	}
	for _, constant := range constants {
		if PyModule_AddIntConstant(ts, module, constant.name, constant.value) < 0 {
			return -1
		}
	}
	return 0
}

// mmapSandboxFlags are the flags of mmap that a sandboxed interpreter may
// use. Not among them: MAP_FIXED, which replaces the mappings that are
// there, and MAP_JIT and MAP_TPRO, whose pages are read-only for a thread
// until it says otherwise.
const mmapSandboxFlags = unix.MAP_SHARED | unix.MAP_PRIVATE | unix.MAP_ANON |
	unix.MAP_NORESERVE | unix.MAP_NOEXTEND | unix.MAP_HASSEMAPHORE | unix.MAP_NOCACHE |
	unix.MAP_RESILIENT_CODESIGN | unix.MAP_RESILIENT_MEDIA | unix.MAP_32BIT |
	0x40000 // MAP_UNIX03

// mmapSandboxAdvice reports whether a sandboxed interpreter may give the
// advice option to madvise: the ones that the module names.
func mmapSandboxAdvice(option int) bool {
	switch option {
	case unix.MADV_NORMAL, unix.MADV_RANDOM, unix.MADV_SEQUENTIAL, unix.MADV_WILLNEED,
		unix.MADV_DONTNEED, unix.MADV_FREE, unix.MADV_FREE_REUSABLE, unix.MADV_FREE_REUSE:
		return true
	}
	return false
}

func mmap_add_madvise_constants(ts *ThreadState, module Value) int {
	constants := []struct {
		name  string
		value int64
	}{
		{"MADV_NORMAL", 0},
		{"MADV_RANDOM", 1},
		{"MADV_SEQUENTIAL", 2},
		{"MADV_WILLNEED", 3},
		{"MADV_DONTNEED", 4},
		{"MADV_FREE", 5},
		{"MADV_FREE_REUSABLE", 7},
		{"MADV_FREE_REUSE", 8},
	}
	for _, constant := range constants {
		if PyModule_AddIntConstant(ts, module, constant.name, constant.value) < 0 {
			return -1
		}
	}
	return 0
}

// mmap_msync is msync of size bytes at offset of data.
func mmap_msync(data []byte, offset, size, flags int) error {
	return unix.Msync(data[offset:offset+size], flags)
}
