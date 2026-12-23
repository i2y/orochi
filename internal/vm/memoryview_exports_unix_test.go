//go:build darwin || linux

// Tests of memoryview_exports.go for the Unix mmap type, and for
// multiprocessing.shared_memory, whose buffer is a memoryview of an mmap
// that _posixshmem's file descriptor maps: SharedMemory.close() closes the
// mmap, so it takes the same path as mmap.close().

package vm

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// memoryviewExportsMmapProgram closes (and resizes) mmaps after temporary
// memoryviews, 2000 times in each frame shape, and checks that views that
// are still referred to keep their exports.
func memoryviewExportsMmapProgram(n int) string {
	return fmt.Sprintf(`import mmap, os, sys

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, 'ok', r)

N = %d
for i in range(N):
    m = mmap.mmap(-1, 4096)
    memoryview(m)[0]
    m.close()
print('module-loop', m.closed)

def in_function():
    n = 0
    for i in range(N):
        m = mmap.mmap(-1, 4096)
        len(memoryview(m))
        bytes(memoryview(m)[:4])
        v = memoryview(m)
        v = None
        m.close()
        n += m.closed
    return n
print('function-loop', in_function())

def with_block():
    n = 0
    for i in range(N):
        with mmap.mmap(-1, 4096) as m:
            memoryview(m).cast('B')[1]
        n += m.closed
    return n
print('with-block', with_block())

def in_try():
    errors = 0
    for i in range(N):
        m = mmap.mmap(-1, 4096)
        try:
            memoryview(m)[0]
            m.close()
        except BufferError:
            errors += 1
        finally:
            m.closed or m.close()
    return errors
print('try', in_try())

def closes_in_callee(mm):
    mm.close()
def caller_temp():
    n = 0
    for i in range(N):
        m = mmap.mmap(-1, 4096)
        len(memoryview(m))
        closes_in_callee(m)
        n += m.closed
    return n
print('caller-temp', caller_temp())

# Live views keep their exports, as in CPython.
m = mmap.mmap(-1, 4096)
v = memoryview(m)
show('live-close', m.close)
s = v[1:2]
v.release()
show('live-slice-close', m.close)
del s
show('slice-dropped-close', m.close)
print('closed', m.closed)

m = mmap.mmap(-1, 4096)
views = [memoryview(m)]
show('live-list-close', m.close)
views.clear()
show('list-cleared-close', m.close)

m = mmap.mmap(-1, 4096)
def pending():
    return (memoryview(m), m.close())
show('pending-operand', pending)
m.close() if not m.closed else None

class MM(mmap.mmap):
    pass
m = MM(-1, 4096)
for i in range(200):
    len(memoryview(m))
    bytes(memoryview(m)[:2])
v = memoryview(m).cast('B')[1:]
show('live-subclass-close', m.close)
del v
show('subclass-close', m.close)

# resize needs a file, and a platform with mremap: where there is none,
# CPython's SystemError follows the export check.
path = 'orochi-memview-%%d' %% os.getpid()
fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_TRUNC, 0o600)
try:
    os.ftruncate(fd, 4096)
    m = mmap.mmap(fd, 0)
    memoryview(m)[0]
    show('resize-after-temporary', lambda: m.resize(8192))
    v = memoryview(m)
    show('resize-live', lambda: m.resize(8192))
    v = None
    show('resize-after-drop', lambda: m.resize(8192))
    print(len(m))
    m.close()
finally:
    os.close(fd)
    os.unlink(path)
`, n)
}

// memoryviewExportsMmapLight returns the program that the scheduling tests
// repeat n times.
func memoryviewExportsMmapLight(n int) string {
	return fmt.Sprintf(`import mmap
for i in range(%d):
    m = mmap.mmap(-1, 4096)
    memoryview(m)[0]
    m.close()
print('closed', m.closed)
`, n)
}

// memoryviewExportsSharedMemoryProgram creates, views, closes and unlinks
// shared memory blocks 2000 times, and checks that a live view of the
// buffer keeps the mapping exported.
func memoryviewExportsSharedMemoryProgram(n int) string {
	return fmt.Sprintf(`from multiprocessing import shared_memory

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, 'ok', r)

N = %d
for i in range(N):
    sm = shared_memory.SharedMemory(create=True, size=64)
    len(memoryview(sm.buf))
    sm.buf[0]
    bytes(sm.buf[:4])
    sm.close()
    sm.unlink()
print('module-loop', sm.size >= 64)

def with_try_finally():
    n = 0
    for i in range(N):
        sm = shared_memory.SharedMemory(create=True, size=64)
        try:
            len(memoryview(sm.buf))
            sm.buf[1:3].tobytes()
        finally:
            sm.close()
            sm.unlink()
            n += 1
    return n
print('try-finally', with_try_finally())

def closes_in_callee(s):
    s.close()
    s.unlink()
def caller_temp():
    n = 0
    for i in range(N):
        sm = shared_memory.SharedMemory(create=True, size=64)
        memoryview(sm.buf)[0]
        closes_in_callee(sm)
        n += 1
    return n
print('caller-temp', caller_temp())

# A live view of the buffer keeps the mapping exported.
sm = shared_memory.SharedMemory(create=True, size=64)
v = sm.buf[:4]
show('live-view-close', sm.close)
show('live-view-close-again', sm.close)
v.release()
show('released-close', sm.close)
sm.unlink()

sm = shared_memory.SharedMemory(create=True, size=64)
views = [memoryview(sm.buf)]
show('live-list-close', sm.close)
views.clear()
show('list-cleared-close', sm.close)
sm.unlink()
print('done')
`, n)
}

// TestMemoryviewExportsMmap compares mmap.close() and resize() after
// temporary views, and with live ones, with CPython's.
func TestMemoryviewExportsMmap(t *testing.T) {
	checkSameAsCPython(t, memoryviewExportsMmapProgram(memoryviewExportIterations(20, 2000)))
}

// orochiExecutable is a freshly built orochi command, with the Python home
// that finds the standard library, for the tests whose program starts a
// Python child (multiprocessing's resource tracker): the in-process
// interpreter's executable is the Go test binary.
type orochiExecutable struct{ bin, home string }

func newOrochiExecutable(t *testing.T) orochiExecutable {
	t.Helper()
	home := filepath.Join(t.TempDir(), "pythonhome")
	if err := makeTestPythonhome(home, testStdlibDir, "lib"); err != nil {
		t.Fatal(err)
	}
	return orochiExecutable{buildOrochiExecutable(t), home}
}

// run runs the Python program file as a process and returns its standard
// output, standard error and exit status.
func (e orochiExecutable) run(t testing.TB, file string) (string, string, int) {
	cmd := cpytest.Child(t, e.bin, "-P", "-s", "-B", file)
	cmd.Env = append(cpytest.Env(), "PYTHONHOME="+e.home)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			status = exitErr.ExitCode()
		} else {
			status = -1
			stderr.WriteString(err.Error())
		}
	}
	return stdout.String(), stderr.String(), status
}

// checkProgramSameAsCPython writes src to a file and runs it with CPython
// and with the orochi executable e (several times, when times is more than
// one, at once), failing the test when the output or exit status of a run
// differs from CPython's.
func checkProgramSameAsCPython(t *testing.T, e orochiExecutable, src string, times int) {
	t.Helper()
	program := filepath.Join(t.TempDir(), "program.py")
	if err := os.WriteFile(program, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	wantOut, wantErr, wantStatus := runProgramCPython(t, cpython(t), program)
	type result struct {
		out, err string
		status   int
	}
	results := make([]result, times)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, errOut, status := e.run(t, program)
			results[i] = result{out, errOut, status}
		}()
	}
	wg.Wait()
	for i, r := range results {
		if r.status != wantStatus || r.out != wantOut || r.err != wantErr {
			t.Errorf("run %d of %d: status %d, want %d\nstdout differs:\n%s\nstderr differs:\n%s",
				i+1, times, r.status, wantStatus, lineDiff(r.out, wantOut), lineDiff(r.err, wantErr))
		}
	}
}

// TestMemoryviewExportsSharedMemory compares SharedMemory.close() and
// unlink() after temporary views of .buf, and with live ones, with
// CPython's. It runs the orochi executable, whose resource tracker child
// is another orochi.
func TestMemoryviewExportsSharedMemory(t *testing.T) {
	checkProgramSameAsCPython(t, newOrochiExecutable(t), memoryviewExportsSharedMemoryProgram(memoryviewExportIterations(20, 2000)), 1)
}

// TestMemoryviewExportsPosixshmem maps a _posixshmem file descriptor, as
// SharedMemory does, and closes the mapping after a temporary view.
func TestMemoryviewExportsPosixshmem(t *testing.T) {
	checkSameAsCPython(t, fmt.Sprintf(`import _posixshmem, mmap, os
name = '/orochi-memview-%%d' %% os.getpid()
n = 0
for i in range(%d):
    fd = _posixshmem.shm_open(name, os.O_CREAT | os.O_EXCL | os.O_RDWR, 0o600)
    try:
        os.ftruncate(fd, 64)
        m = mmap.mmap(fd, 64)
        len(memoryview(m))
        memoryview(m)[0]
        m.close()
        n += m.closed
    finally:
        os.close(fd)
        _posixshmem.shm_unlink(name)
print('closed', n)
`, memoryviewExportIterations(20, 2000)))
}

// TestMemoryviewExportsMmapScheduling repeats the close after a temporary
// view under the conditions of memoryviewExportsSchedules: it must succeed
// every time.
func TestMemoryviewExportsMmapScheduling(t *testing.T) {
	memoryviewExportsSchedules(t, func(t *testing.T, n int) {
		src := memoryviewExportsMmapLight(n)
		wantOut, wantErr, wantStatus := runCPythonFull(t, src)
		gotOut, gotErr, gotStatus := runOrochi(src)
		if gotStatus != wantStatus || gotOut != wantOut || gotErr != wantErr {
			t.Errorf("status %d, want %d\nstdout differs:\n%s\nstderr differs:\n%s",
				gotStatus, wantStatus, lineDiff(gotOut, wantOut), lineDiff(gotErr, wantErr))
		}
	})
}

// TestMemoryviewExportsParallelProcesses runs the bytearray and mmap
// programs in as many orochi processes as there are processors at
// once, which keeps the operating system from running Go's cleanup
// goroutine promptly: each must print what CPython prints.
func TestMemoryviewExportsParallelProcesses(t *testing.T) {
	n := memoryviewExportIterations(30, 2000)
	checkProgramSameAsCPython(t, newOrochiExecutable(t),
		memoryviewExportsByteArrayLight(n)+memoryviewExportsMmapLight(n), runtime.NumCPU())
}
