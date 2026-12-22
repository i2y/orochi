// Tests of memoryview_exports.go: the exports that temporary memoryviews
// hold on a bytearray (or an mmap, memoryview_exports_unix_test.go) no
// longer block the exporter's resize once the running code does not hold
// the view, as CPython's reference counts do, and the decision does not
// depend on how fast Go's cleanup goroutine runs. The Python programs run
// with orochi and with CPython 3.15 (checkSameAsCPython), which must print
// the same.

package vm

import (
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// memoryviewExportIterations is the loop count of the export tests: n
// normally, stress under OROCHI_STRESS=1. Small counts show the old
// failures already (a temporary view whose export nothing gave back
// blocked every resize); the heavy counts are for a machine that has the
// minutes, since the mmap and shared-memory paths run a collection per
// operation by design.
func memoryviewExportIterations(n, stress int) int {
	if os.Getenv("OROCHI_STRESS") == "1" {
		return stress
	}
	return n
}

// memoryviewExportsByteArrayTemporaries resizes a bytearray after each kind
// of temporary memoryview, n times in each frame shape: module level, a
// function, a function whose caller holds the temporary, and a try
// statement (which keeps handler edges around the temporaries).
func memoryviewExportsByteArrayTemporaries(n int) string {
	return fmt.Sprintf(`N = %d
b = bytearray(16)
for i in range(N):
    len(memoryview(b))
    b.append(i & 255)
    memoryview(b)[0]
    b.extend(b'xy')
    bytes(memoryview(b)[1:3])
    b += b'z'
    m = memoryview(b)
    m.tolist()
    del m
    del b[:2]
    v = memoryview(b).cast('B')
    v = None
    b.insert(0, i & 255)
    with memoryview(b) as w:
        w[0]
    b.pop()
print('module', len(b), sum(b) %% 997)

def grow(x, i):
    x.append(i & 255)

def in_function():
    b = bytearray(16)
    for i in range(N):
        len(memoryview(b))
        b.extend(b'12')
        t = memoryview(b)[1:5]
        t = None
        b.clear()
        b.extend(b'abc')
        grow(b, i)
        b.resize(8)
        bytes(memoryview(b)[2:4])
        del b[0]
    return len(b), bytes(b)
print('function', in_function())

def caller_temp():
    b = bytearray(4)
    for i in range(N):
        len(memoryview(b))
        grow(b, i)
    return len(b)
print('caller', caller_temp())

def in_try():
    b = bytearray(4)
    errors = 0
    for i in range(N):
        try:
            len(memoryview(b))
            b.append(i & 255)
        except BufferError:
            errors += 1
    return len(b), errors
print('try', in_try())

def in_try_finally():
    b = bytearray(4)
    for i in range(N):
        try:
            memoryview(b)[0]
        finally:
            b.append(1)
    return len(b)
print('try-finally', in_try_finally())
`, n)
}

// TestMemoryviewExportsByteArrayTemporaries checks that a temporary view no
// longer blocks a resize, in every frame shape above.
func TestMemoryviewExportsByteArrayTemporaries(t *testing.T) {
	checkSameAsCPython(t, memoryviewExportsByteArrayTemporaries(memoryviewExportIterations(30, 2000)))
}

// TestMemoryviewExportsByteArrayLive checks that a view that the running
// code still holds keeps its export and raises CPython's BufferError (a
// variable, a slice of a deleted view, a pending operand, a with
// statement, a live local or caller), and that the resize succeeds once
// the last reference is gone. A view that only an object holds — a list,
// dict, attribute, closure of a frame that is not running, suspended
// generator — is the deliberate difference of memoryview_exports.go: the
// resize proceeds and the view fails when it is next used;
// TestMemoryviewExportScanDeliberateDifference covers those.
func TestMemoryviewExportsByteArrayLive(t *testing.T) {
	checkSameAsCPython(t, `def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, 'ok', r)

b = bytearray(b'abcdef')
m = memoryview(b)
show('live-global', lambda: b.append(1))
show('live-extend', lambda: b.extend(b'x'))
show('live-clear', lambda: b.clear())
show('live-del-slice', lambda: b.__delitem__(slice(0, 2)))
show('live-iadd', lambda: b.__iadd__(b'x'))
show('live-resize', lambda: b.resize(2))
show('same-size-ok', lambda: b.resize(len(b)))
s = m[1:3]
del m
show('live-slice-of-deleted', lambda: b.append(1))
del s
show('after-del', lambda: b.append(1))

def pending():
    return (memoryview(b), b.append(7))
show('pending-operand', pending)
show('after-pending', lambda: b.append(7))

def local_then_resize():
    v = memoryview(b)
    try:
        b.append(8)
    except BufferError as e:
        print('live-local', e)
    v = None
    b.append(8)
    return len(b)
print('local-then-resize', local_then_resize())

def appends(x):
    x.append(9)
def outer():
    v = memoryview(b)
    try:
        appends(b)
    except BufferError as e:
        print('live-in-caller', e)
    v.release()
    appends(b)
    return len(b)
print('outer', outer())

def inner_temp():
    len(memoryview(b))
    appends(b)
    return len(b)
print('temp-in-caller', inner_temp())

with memoryview(b) as w:
    show('live-with', lambda: b.append(10))
show('with-exited', lambda: b.append(10))
print(bytes(b))

class BA(bytearray):
    pass
sub = BA(b'abc')
for i in range(200):
    len(memoryview(sub))
    sub.append(i)
print('subclass', len(sub))
v1 = memoryview(sub)
v2 = v1.cast('B')[1:]
del v1
show('live-cast-slice', lambda: sub.append(1))
del v2
show('cast-slice-dropped', lambda: sub.append(1))
`)
}

// memoryviewExportsByteArrayLight returns the program that the scheduling
// tests repeat n times: a temporary view per resize, no handler to catch a
// failure, so that the first BufferError ends the program with its
// traceback.
func memoryviewExportsByteArrayLight(n int) string {
	return fmt.Sprintf(`b = bytearray(16)
for i in range(%d):
    len(memoryview(b))
    b.append(i & 255)
print(len(b), sum(b) %% 997)
`, n)
}

// memoryviewExportsThreadLoad is the same with a Python thread that keeps
// the interpreter lock busy.
func memoryviewExportsThreadLoad(n int) string {
	return fmt.Sprintf(`import threading
N = %d
stop = False
def spin():
    x = 0
    while not stop:
        x += 1
t = threading.Thread(target=spin)
t.start()
b = bytearray(16)
for i in range(N):
    len(memoryview(b))
    b.append(i & 255)
stop = True
t.join()
print(len(b), sum(b) %% 997)
`, n)
}

// busyGoroutines starts n goroutines that compute and yield until the test
// ends, so that the goroutines of the interpreter, of the collector and of
// Go's cleanups wait for a processor behind runnable ones.
func busyGoroutines(t *testing.T, n int) {
	t.Helper()
	var stop atomic.Bool
	var sink atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			x := int64(0)
			for !stop.Load() {
				for j := int64(0); j < 2000; j++ {
					x += j ^ x>>3
				}
				sink.Store(x)
				runtime.Gosched()
			}
		}()
	}
	t.Cleanup(func() {
		stop.Store(true)
		wg.Wait()
	})
}

// memoryviewExportsSchedules runs check under the conditions in which the
// release of a temporary view's export used to depend on how soon Go's
// cleanup goroutine ran: all the processors, one processor, one processor
// and busy goroutines, every processor busy. check repeats its operation
// n times.
func memoryviewExportsSchedules(t *testing.T, check func(t *testing.T, n int)) {
	n := memoryviewExportIterations(30, 2000)
	t.Run("default", func(t *testing.T) { check(t, n) })
	t.Run("one-processor", func(t *testing.T) {
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
		check(t, n)
	})
	t.Run("one-processor-busy", func(t *testing.T) {
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
		busyGoroutines(t, 4)
		check(t, n)
	})
	t.Run("all-processors-busy", func(t *testing.T) {
		busyGoroutines(t, 2*runtime.NumCPU())
		check(t, n)
	})
}

// TestMemoryviewExportsByteArrayScheduling repeats the resize after a
// temporary view under those conditions: each must print what CPython
// prints, every time.
func TestMemoryviewExportsByteArrayScheduling(t *testing.T) {
	memoryviewExportsSchedules(t, func(t *testing.T, n int) {
		src := memoryviewExportsByteArrayLight(n)
		wantOut, wantErr, wantStatus := runCPythonFull(t, src)
		gotOut, gotErr, gotStatus := runOrochi(src)
		if gotStatus != wantStatus || gotOut != wantOut || gotErr != wantErr {
			t.Errorf("status %d, want %d\nstdout differs:\n%s\nstderr differs:\n%s",
				gotStatus, wantStatus, lineDiff(gotOut, wantOut), lineDiff(gotErr, wantErr))
		}
	})
}

// TestMemoryviewExportsByteArrayThreadLoad is the same while another Python
// thread keeps the interpreter lock busy.
func TestMemoryviewExportsByteArrayThreadLoad(t *testing.T) {
	checkSameAsCPython(t, memoryviewExportsThreadLoad(memoryviewExportIterations(30, 2000)))
}

// temporaryViews makes n views of ba (some of views, which share the managed
// buffer) and drops them: nothing refers to any of them when it returns.
//
//go:noinline
func temporaryViews(t *testing.T, ts *ThreadState, ba Value, n int) {
	t.Helper()
	var prev Value
	for i := 0; i < n; i++ {
		src := ba
		if i%2 == 1 && !prev.IsNULL() {
			src = prev
		}
		prev = mustOK(t, ts, PyMemoryView_FromObject(ts, src))
	}
}

// TestMemoryviewExportsSettle drives the exporter's side directly: right
// after the views are dropped, _canresize returns, with no waiting and no
// yielding, and the bytearray has no exports left. A view that no running
// frame holds (this test keeps it in a Go variable, which the scan of
// memoryview_exports.go does not look at) is the scan's deliberate
// difference: the resize proceeds and the view is a released view from
// then on, whose use raises ValueError and whose release() does not give
// the export back twice. The Python tests hold their views in frames,
// where they keep their exports.
func TestMemoryviewExportsSettle(t *testing.T) {
	ts := newInitializedThreadState(t)
	ba := mustOK(t, ts, PyByteArray_FromStringAndSize(ts, nil, 16))
	self := _PyByteArray_CAST(ba)
	exports := func() int64 { return atomic.LoadInt64(&self.ob_exports) }

	check := func(t *testing.T, n int) {
		for i := 0; i < n; i++ {
			temporaryViews(t, ts, ba, 1+i%5)
			if !_canresize(ts, self) {
				t.Fatalf("iteration %d: %s", i, formatExceptionForPanic(ts))
			}
			if n := exports(); n != 0 {
				t.Fatalf("iteration %d: %d exports left", i, n)
			}
		}
	}
	memoryviewExportsSchedules(t, func(t *testing.T, n int) { check(t, n/4) })

	// A view no frame holds does not block the resize: its export is
	// released, once, and the view becomes a released one.
	held := mustOK(t, ts, PyMemoryView_FromObject(ts, ba))
	if !_canresize(ts, self) {
		t.Fatalf("unscanned view blocks the resize: %s", formatExceptionForPanic(ts))
	}
	if n := exports(); n != 0 {
		t.Fatalf("%d exports after the scan release, want 0", n)
	}
	PyErr_Clear(ts)
	// Using the view raises the released-memoryview ValueError, with
	// orochi's explanation.
	item := memory_subscript(ts, held, PyLong_FromSsize_t(0))
	if !item.IsNULL() {
		t.Errorf("a scan-released view reads: %v", item)
	} else {
		got := formatExceptionForPanic(ts)
		want := "ValueError: operation forbidden on released memoryview object " +
			"(orochi: the bytearray was resized while this memoryview was held outside the running code; " +
			"CPython raises BufferError at that resize, so the resize is the line to change; " +
			"run with -X dev for CPython's behavior)"
		if got != want {
			t.Errorf("scan-released view:\ngot:  %s\nwant: %s", got, want)
		}
		PyErr_Clear(ts)
	}
	// release() of the scan-released view does not give the export back
	// twice, and the resize still proceeds.
	mustOK(t, ts, memoryview_release_impl(ts, _PyMemoryView_CAST(held)))
	if n := exports(); n != 0 {
		t.Errorf("%d exports after release of the scan-released view, want 0", n)
	}
	temporaryViews(t, ts, ba, 3)
	if !_canresize(ts, self) {
		t.Errorf("after release: %s", formatExceptionForPanic(ts))
	}
	runtime.KeepAlive(held)
}

// TestMemoryviewExportsOnce races the exporter's release of dead views with
// the Go cleanups that the collection queues for the same views: each
// export is given back once, so the count never goes negative, and it is
// zero when the exporter's check returns.
func TestMemoryviewExportsOnce(t *testing.T) {
	ts := newInitializedThreadState(t)
	ba := mustOK(t, ts, PyByteArray_FromStringAndSize(ts, nil, 16))
	self := _PyByteArray_CAST(ba)

	var stop atomic.Bool
	var lowest atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			if n := atomic.LoadInt64(&self.ob_exports); n < lowest.Load() {
				lowest.Store(n)
			}
		}
	}()
	for i := 0; i < 1000; i++ {
		temporaryViews(t, ts, ba, 1+i%7)
		if !_canresize(ts, self) {
			t.Fatalf("iteration %d: %s", i, formatExceptionForPanic(ts))
		}
		if n := atomic.LoadInt64(&self.ob_exports); n != 0 {
			t.Fatalf("iteration %d: %d exports left", i, n)
		}
	}
	stop.Store(true)
	wg.Wait()
	if n := lowest.Load(); n != 0 {
		t.Errorf("the export count went to %d: an export was given back twice", n)
	}
}

func memoryviewExportsArray(n int) string {
	return fmt.Sprintf(`import array
N = %d
a = array.array('i', [0])
for i in range(N):
    len(memoryview(a))
    a.append(i)
print('module', len(a))

def in_function():
    a = array.array('b', [0])
    for i in range(N):
        memoryview(a)[0]
        a.extend([1])
    return len(a)
print('function', in_function())

def in_try():
    a = array.array('d', [0.0])
    errors = 0
    for i in range(N):
        try:
            len(memoryview(a))
            a.append(1.0)
        except BufferError:
            errors += 1
    return len(a), errors
print('try', in_try())

def slices():
    a = array.array('i', range(10))
    for i in range(N):
        memoryview(a)[1:3].tolist()
        a[0:1] = array.array('i', [5, 6])
        del a[0]
    return len(a)
print('slices', slices())

def live():
    a = array.array('i', [1, 2, 3])
    v = memoryview(a)
    for op in (lambda: a.append(4), lambda: a.extend([4]), lambda: a.pop(),
               lambda: a.__delitem__(slice(0, 1)),
               lambda: a.__setitem__(slice(0, 1), array.array('i', [7, 8])),
               lambda: a.frombytes(b'\0\0\0\0')):
        try:
            op()
            print('no error')
        except BufferError as e:
            print('BufferError', e)
    a[0] = 9
    v.release()
    a.append(4)
    w = memoryview(a)
    del w
    a.append(5)
    return a.tolist()
print('live', live())
`, n)
}

// TestMemoryviewExportsArray checks array.array as an exporter: temporary
// views no longer block a resize, in each frame shape, and a view that is
// still referred to raises CPython's BufferError until it is released.
func TestMemoryviewExportsArray(t *testing.T) {
	checkSameAsCPython(t, memoryviewExportsArray(memoryviewExportIterations(30, 2000)))
}

// TestMemoryviewExportsHolderCycle compares a bytearray or array
// that holds, as an attribute, the scanner of a re.finditer() or the
// iterator of struct.iter_unpack over it: once the program drops the
// exporter, the cycle is garbage and a weak reference to it clears, where
// the export state of the holder kept the exporter reachable. While the
// holder lives its export still blocks a resize of the exporter.
func TestMemoryviewExportsHolderCycle(t *testing.T) {
	checkSameAsCPython(t, `
import re, struct, weakref, gc, array

class Bytes(bytearray): pass
class Arr(array.array): pass

def check(name, make, holder):
    b = make()
    b.holder = holder(b)
    r = weakref.ref(b)
    del b
    gc.collect(); gc.collect()
    print(name, r() is None)

check("finditer bytearray", lambda: Bytes(b'a'), lambda b: re.finditer(b'a', b))
check("scanner bytearray", lambda: Bytes(b'a'), lambda b: re.compile(b'a').scanner(b))
check("finditer search", lambda: Bytes(b'ab'), lambda b: re.compile(b'b').finditer(b, 1))
check("iter_unpack bytearray", lambda: Bytes(b'\0\0\0\1'), lambda b: struct.iter_unpack('>i', b))
check("iter_unpack array", lambda: Arr('b', [0, 0, 0, 1]), lambda b: struct.iter_unpack('>i', b))
check("finditer str", lambda: type('S', (str,), {})('a'), lambda b: re.finditer('a', b))

# While the holder lives, its export blocks the exporter.
b = bytearray(b'abc')
it = re.finditer(b'b', b)
try:
    b.append(1)
except BufferError as e:
    print('BufferError', e)
print(next(it).span())
try:
    next(it)
except StopIteration:
    print('exhausted')
b.append(1)
print(bytes(b))
u = struct.iter_unpack('>H', bytearray(b'\0\1\0\2'))
print(list(u))
c = bytearray(b'\0\1\0\2')
u = struct.iter_unpack('>H', c)
try:
    c.append(0)
except BufferError as e:
    print('BufferError', e)
print(next(u))
del u
`)
}

// TestMemoryviewExportsHolderCycleThreads makes and drops cycles of a
// bytearray and the scanner or unpack iterator over it on several threads,
// with explicit releases racing the collector, and then checks that every
// exporter can be resized again. It is meant for go test -race.
func TestMemoryviewExportsHolderCycleThreads(t *testing.T) {
	checkSameAsCPython(t, fmt.Sprintf(`
import re, struct, gc, threading

class Bytes(bytearray): pass

N = %d
errors = []

def work(k):
    try:
        for i in range(N):
            b = Bytes(b'abab')
            if (i + k) %% 2:
                b.holder = re.finditer(b'b', b)
            else:
                b.holder = struct.iter_unpack('>H', b)
            it = b.holder
            if i %% 3 == 0:
                list(it)
            if i %% 5 == 0:
                gc.collect()
            if i %% 3 == 0:
                b.append(1)
            del b, it
    except BaseException as e:
        errors.append(repr(e))

ts = [threading.Thread(target=work, args=(k,)) for k in range(4)]
for t in ts: t.start()
for t in ts: t.join()
gc.collect()
print(errors)
`, memoryviewExportIterations(60, 600)))
}

// TestMemoryviewCleanupDuringClose: mmap.close waits for a Go cleanup that
// has started to give back the export of a dead view, where it raised
// BufferError. The mutex of the managed buffer stops the cleanup half-way.
func TestMemoryviewCleanupDuringClose(t *testing.T) {
	ts := newInitializedThreadState(t)
	d := PyDict_New()
	PyDict_SetItemString(ts, d, "__builtins__", ts.interp.builtins.value())
	run := func(src string) {
		t.Helper()
		if PyRun_StringFlags(ts, []byte(src), Py_file_input, d, d, nil).IsNULL() {
			PyErr_Print(ts)
			t.Fatalf("%s raised an exception", src)
		}
	}
	run("import mmap\nm = mmap.mmap(-1, 4096)\nv = memoryview(m)\n")
	st := _PyMemoryView_CAST(PyDict_GetItemString(ts, d, "v")).exportState
	if st == nil {
		t.Fatal("the view is not tracked")
	}
	st.mbuf.mu.Lock()
	go memoryview_view_cleanup(st)
	for !st.released.Load() {
		time.Sleep(time.Millisecond)
	}
	time.AfterFunc(50*time.Millisecond, st.mbuf.mu.Unlock)
	run("m.close()\nassert m.closed\n")
}
