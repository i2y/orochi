//go:build linux

// The linux parts of mmapmodule.go: the constants of <sys/mman.h> that
// mmap_exec adds and mremap. macOS's F_FULLFSYNC does not exist.

package vm

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// mmap_HAVE_MREMAP is CPython's HAVE_MREMAP on linux.
const mmap_HAVE_MREMAP = true

// mmap_mremap is mremap(old, old_size, new_size, MREMAP_MAYMOVE) of Linux.
func mmap_mremap(data []byte, new_size int) ([]byte, error) {
	data, err := unix.Mremap(data, new_size, unix.MREMAP_MAYMOVE)
	if err == nil {
		mapped_add(uintptr(unsafe.Pointer(unsafe.SliceData(data))), uintptr(len(data)))
	}
	return data, err
}

// mmap_msync is msync of size bytes at offset of data. A size of 0 is one
// for the kernel to judge by the address, where unix.Msync passes that of a
// variable of its own (EINVAL).
func mmap_msync(data []byte, offset, size, flags int) error {
	if size != 0 {
		return unix.Msync(data[offset:offset+size], flags)
	}
	addr := uintptr(unsafe.Pointer(unsafe.SliceData(data))) + uintptr(offset)
	if _, _, errno := unix.Syscall(unix.SYS_MSYNC, addr, 0, uintptr(flags)); errno != 0 {
		return errno
	}
	return nil
}

func mmap_fullfsync(ts *ThreadState, fd int) {}

// mmap_annotate is Linux's _PyAnnotateMemoryMap: prctl(PR_SET_VMA,
// PR_SET_VMA_ANON_NAME, addr, size, name) in development mode.
func mmap_annotate(ts *ThreadState, data []byte, name string) int {
	if ts == nil || ts.interp == nil || ts.interp.config.DevMode == 0 || len(data) == 0 {
		return 0
	}
	n := append([]byte(name), 0)
	err := unix.PrctlArg5Ptr(unix.PR_SET_VMA, unix.PR_SET_VMA_ANON_NAME,
		uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), unsafe.Pointer(&n[0]))
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return 0
}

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
		{"MAP_DENYWRITE", 0x800},
		{"MAP_EXECUTABLE", 0x1000},
		{"MAP_ANON", 0x20},
		{"MAP_ANONYMOUS", 0x20},
		{"MAP_POPULATE", 0x8000},
		{"MAP_STACK", 0x20000},
		{"MAP_NORESERVE", 0x4000},
	}
	for _, constant := range constants {
		if PyModule_AddIntConstant(ts, module, constant.name, constant.value) < 0 {
			return -1
		}
	}
	// MAP_32BIT is an x86 flag; asm-generic (arm64, for one) does not
	// define it.
	if runtime.GOARCH == "amd64" || runtime.GOARCH == "386" {
		if PyModule_AddIntConstant(ts, module, "MAP_32BIT", 0x40) < 0 {
			return -1
		}
	}
	return 0
}

// mmapSandboxFlags are the flags of mmap that a sandboxed interpreter may
// use. Not among them: MAP_FIXED and MAP_FIXED_NOREPLACE, which name an
// address, MAP_GROWSDOWN, MAP_SYNC, and MAP_HUGETLB and MAP_LOCKED, which
// take memory from the whole machine.
const mmapSandboxFlags = unix.MAP_SHARED | unix.MAP_PRIVATE | unix.MAP_ANONYMOUS |
	unix.MAP_NORESERVE | unix.MAP_POPULATE | unix.MAP_NONBLOCK | unix.MAP_STACK |
	unix.MAP_DENYWRITE | unix.MAP_EXECUTABLE |
	0x40 // MAP_32BIT of x86

// mmapSandboxAdvice reports whether a sandboxed interpreter may give the
// advice option to madvise. Not among them: MADV_HWPOISON and
// MADV_SOFT_OFFLINE, which take memory from the machine, and what this list
// does not know.
func mmapSandboxAdvice(option int) bool {
	switch option {
	case unix.MADV_NORMAL, unix.MADV_RANDOM, unix.MADV_SEQUENTIAL, unix.MADV_WILLNEED,
		unix.MADV_DONTNEED, unix.MADV_FREE, unix.MADV_REMOVE, unix.MADV_DONTFORK, unix.MADV_DOFORK,
		unix.MADV_MERGEABLE, unix.MADV_UNMERGEABLE, unix.MADV_HUGEPAGE, unix.MADV_NOHUGEPAGE,
		unix.MADV_DONTDUMP, unix.MADV_DODUMP, unix.MADV_WIPEONFORK, unix.MADV_KEEPONFORK,
		unix.MADV_COLD, unix.MADV_PAGEOUT, unix.MADV_POPULATE_READ, unix.MADV_POPULATE_WRITE,
		unix.MADV_COLLAPSE:
		return true
	}
	return false
}

// mmap_add_madvise_constants adds the MADV_* constants that <sys/mman.h>
// defines. MADV_SOFT_OFFLINE is not among them: only the kernel's
// <linux/mman.h>, which mmapmodule.c does not include, has it.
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
		{"MADV_REMOVE", 9},
		{"MADV_DONTFORK", 10},
		{"MADV_DOFORK", 11},
		{"MADV_HWPOISON", 100},
		{"MADV_MERGEABLE", 12},
		{"MADV_UNMERGEABLE", 13},
		{"MADV_HUGEPAGE", 14},
		{"MADV_NOHUGEPAGE", 15},
		{"MADV_DONTDUMP", 16},
		{"MADV_DODUMP", 17},
		{"MADV_FREE", 8},
	}
	for _, constant := range constants {
		if PyModule_AddIntConstant(ts, module, constant.name, constant.value) < 0 {
			return -1
		}
	}
	return 0
}
