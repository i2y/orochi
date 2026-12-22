//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// TestRunEndFaultAddress checks that a fault ends the run only when its
// address is in memory that the run's code can have mapped.
func TestRunEndFaultAddress(t *testing.T) {
	ts := newTestThreadState(t)
	PyInterpreterState_EndOnFault(ts.interp)
	page := unix.Getpagesize()
	data, err := unix.Mmap(-1, 0, 4*page, unix.PROT_NONE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Munmap(data)
	addr := uintptr(unsafe.Pointer(&data[0]))
	fault := func(i int) (r any) {
		defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
		defer func() { r = recover() }()
		return data[i]
	}
	// The kernel can use the addresses of a mapping of an earlier test again.
	m := &mappedRanges
	m.mu.Lock()
	earlier := m.r
	m.r = nil
	m.mu.Unlock()
	defer func() {
		for _, r := range earlier {
			mapped_add(r.start, r.end-r.start)
		}
	}()
	if r := fault(page); run_is_fault(ts, r) {
		t.Errorf("a fault outside the mappings ends the run: %v", r)
	}
	mapped_add(addr+uintptr(page), uintptr(page)+1)
	for i, want := range []bool{false, true, true, false} {
		if got := run_is_fault(ts, fault(i*page+5)); got != want {
			t.Errorf("page %d: %v", i, got)
		}
	}
	mapped_add(addr, 1)
	if !run_is_fault(ts, fault(0)) || !run_is_fault(ts, fault(2*page)) {
		t.Error("a range that touches another")
	}
	var null *int
	if r := func() (r any) {
		defer func() { r = recover() }()
		return *null
	}(); run_is_fault(ts, r) {
		t.Errorf("a nil pointer ends the run: %v", r)
	}
}

// TestRunEndFaultElsewhere checks that a fault outside of mapped memory, a
// mistake in Go code, ends the process as it does without an interpreter,
// though the program recovers panics.
func TestRunEndFaultElsewhere(t *testing.T) {
	if os.Getenv("OROCHI_TEST_FAULT") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRunEndFaultElsewhere$")
		cmd.Env = append(os.Environ(), "OROCHI_TEST_FAULT=1")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "unexpected fault address") || !strings.Contains(string(out), "wildRead") {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	ts := newTestThreadState(t)
	PyInterpreterState_EndOnFault(ts.interp)
	data, err := unix.Mmap(-1, 0, unix.Getpagesize(), unix.PROT_NONE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { t.Logf("recovered: %v", recover()) }()
	old := PyThreadState_EnterRun(ts)
	defer PyThreadState_LeaveRun(ts, old)
	defer func() {
		if r := recover(); !PyThreadState_RunEnded(ts, r) {
			panic(r)
		}
	}()
	wildRead(data)
}

//go:noinline
func wildRead(data []byte) { runFatalByte = data[0] }
