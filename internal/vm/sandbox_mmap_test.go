//go:build darwin || linux

package vm

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// TestSandboxMmapFlags checks which flags of mmap.mmap, madvise and flush a
// sandbox lets through. A recorder takes the place of the system calls: no
// value of the test reaches the kernel.
func TestSandboxMmapFlags(t *testing.T) {
	sb, err := NewSandbox(SandboxConfig{Read: []string{testStdlibDir, PREFIX}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sb.Release)
	ts := newSubinterpRunWith(t, strings.NewReader(""), io.Discard, func() string { return "" }, func(config *PyConfig) { config.Sandbox = sb })
	if e := subinterpExec(ts, `
import mmap
m = mmap.mmap(-1, 4 * mmap.PAGESIZE)
def call(f):
    try:
        f()
    except OSError as e:
        return type(e).__name__, e.errno
`); e != "" {
		t.Fatal(e)
	}
	var recorded []uint64
	sb.record = func(value uint64) { recorded = append(recorded, value) }
	defer func() { sb.record = nil }()
	check := func(call string, value int, allowed bool) {
		t.Helper()
		recorded = nil
		want, system := "('PermissionError', 1)", []uint64(nil)
		if allowed {
			want, system = "('OSError', 22)", []uint64{uint64(value)}
		}
		if got := subinterpEval(t, ts, "call(lambda: "+fmt.Sprintf(call, value)+")"); got != want || !slices.Equal(recorded, system) {
			t.Errorf(call+": %s with the system calls %#x, want %s with %#x", value, got, recorded, want, system)
		}
	}

	allowed := map[int]bool{unix.MADV_NORMAL: true, unix.MADV_RANDOM: true, unix.MADV_SEQUENTIAL: true,
		unix.MADV_WILLNEED: true, unix.MADV_DONTNEED: true, unix.MADV_FREE: true}
	refused := map[int]bool{-1: true, 1 << 20: true}
	if socket_linux {
		allowed[14], allowed[15] = true, true                       // MADV_HUGEPAGE, MADV_NOHUGEPAGE
		refused[100], refused[101], refused[102] = true, true, true // MADV_HWPOISON, MADV_SOFT_OFFLINE, MADV_GUARD_INSTALL
	} else {
		refused[6], refused[9], refused[10], refused[11] = true, true, true, true // the module does not name them
	}
	for option := -1; option < 200; option++ {
		ok := mmapSandboxAdvice(option)
		if allowed[option] && !ok || refused[option] && ok {
			t.Errorf("the advice %d: allowed is %v", option, ok)
		}
		check("m.madvise(%d)", option, ok)
	}
	check("m.madvise(%d)", 1<<20, false)

	const private = unix.MAP_PRIVATE | unix.MAP_ANON
	for bit := range 31 {
		flag := 1 << bit
		if flag == unix.MAP_FIXED && mmapSandboxFlags&flag != 0 {
			t.Error("MAP_FIXED is allowed")
		}
		check("mmap.mmap(-1, 4096, %d)", private|flag, mmapSandboxFlags&flag != 0)
	}
	for bit := range 31 {
		if flag := 1 << bit; flag > unix.PROT_READ|unix.PROT_WRITE|unix.PROT_EXEC {
			check("mmap.mmap(-1, 4096, "+fmt.Sprint(private)+", prot=%d)", flag, false)
		}
		flag := 1 << bit
		check("m.flush(flags=%d)", flag, flag&(unix.MS_SYNC|unix.MS_ASYNC|unix.MS_INVALIDATE) != 0)
	}
}
