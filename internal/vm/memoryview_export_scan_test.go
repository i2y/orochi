// Tests of the scan that decides whether a memoryview export is held by the
// running code (memoryview_exports.go), of the holders of exports outside
// memoryview, and of the development mode's exact check.

package vm

import (
	"bytes"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// memoryviewExportScanCorrectPrograms are the patterns whose temporary or
// explicitly finished views CPython releases before the resizing operation.
const memoryviewExportScanCorrectPrograms = `import array, io

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, 'ok', r)

# bytearray: asyncio's temporary, del, release() and a with-statement.
b = bytearray(b'abcdef')
x = bytes(memoryview(b)[:2])
del b[:2]
print('bytearray-temporary', x, bytes(b))
m = memoryview(b)
del m
show('bytearray-del', lambda: b.append(120))
m = memoryview(b)
m.release()
show('bytearray-release', lambda: b.append(121))
with memoryview(b) as w:
    w[0]
show('bytearray-with', lambda: b.append(122))
print('bytearray', bytes(b))

# array.array.
a = array.array('i', [1, 2, 3])
x = bytes(memoryview(a)[:4])
del a[:1]
print('array-temporary', len(x), a.tolist())
m = memoryview(a)
del m
show('array-del', lambda: a.append(4))
m = memoryview(a)
m.release()
show('array-release', lambda: a.append(5))
with memoryview(a) as w:
    w[0]
show('array-with', lambda: a.append(6))
print('array', a.tolist())

# io.BytesIO's getbuffer() returns the memoryview itself.
b = io.BytesIO(b'abcdef')
len(b.getbuffer())
show('bytesio-write', lambda: (b.write(b'x'), b.getvalue())[1])
len(b.getbuffer())
show('bytesio-truncate', lambda: b.truncate(3))
b = io.BytesIO(b'abcdef')
len(b.getbuffer())
show('bytesio-close', lambda: (b.close(), b.closed)[1])
b = io.BytesIO(b'abcdef')
m = b.getbuffer()
del m
show('bytesio-del', lambda: b.write(b'y'))
m = b.getbuffer()
m.release()
show('bytesio-release', lambda: b.write(b'z'))
b = io.BytesIO(b'abcdef')
with b.getbuffer() as w:
    w[0]
show('bytesio-with', lambda: b.write(b'q'))
print('bytesio', b.getvalue())
`

func TestMemoryviewExportScanCorrectPrograms(t *testing.T) {
	checkSameAsCPython(t, memoryviewExportScanCorrectPrograms)
}

// TestMemoryviewExportScanAsyncio runs asyncio's StreamReader use of a
// temporary memoryview over a local connection.
func TestMemoryviewExportScanAsyncio(t *testing.T) {
	checkSameAsCPython(t, `import asyncio

async def handler(reader, writer):
    writer.write(b'x' * 100)
    await writer.drain()
    writer.close()

async def main():
    server = await asyncio.start_server(handler, '127.0.0.1', 0)
    reader, writer = await asyncio.open_connection(
        '127.0.0.1', server.sockets[0].getsockname()[1])
    parts = []
    for i in range(3):
        parts.append(await reader.readexactly(17))
    writer.close()
    server.close()
    await server.wait_closed()
    return parts

parts = asyncio.run(main())
print('readexactly', len(parts), [len(p) for p in parts], sum(map(sum, parts)))
`)
}

// memoryviewExportScanHeldPrograms puts a view in each place that the scan
// of the running code must find.
const memoryviewExportScanHeldPrograms = `import threading

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, 'ok', r)

b = bytearray(b'abcdef')

def local_view():
    v = memoryview(b)
    show('local', lambda: b.append(1))
local_view()

m = memoryview(b)
s = m[1:3]
del m
show('slice-of-deleted', lambda: b.append(2))
del s

def pending():
    return (memoryview(b), b.append(3))
show('pending-operand', pending)

def with_block():
    with memoryview(b) as w:
        show('with-block', lambda: b.append(4))
with_block()

def cell_view():
    v = memoryview(b)
    def use_it():
        return v[0]
    show('cell-variable', lambda: b.append(5))
    return use_it
f = cell_view()
del f

module_b = bytearray(b'abcdef')
module_view = memoryview(module_b)
show('module-variable', lambda: module_b.append(6))
del module_view
show('module-cleared', lambda: module_b.append(6))

thread_b = bytearray(b'abcdef')
started = threading.Event()
stop = False

def worker():
    thread_view = memoryview(thread_b)
    started.set()
    while not stop:
        pass

t = threading.Thread(target=worker)
t.start()
started.wait()
show('other-thread', lambda: thread_b.append(7))
stop = True
t.join()
show('other-thread-ended', lambda: thread_b.append(7))
print('done', len(thread_b))
`

func TestMemoryviewExportScanHeld(t *testing.T) {
	checkSameAsCPython(t, memoryviewExportScanHeldPrograms)
}

const memoryviewExportScanDifferenceProgram = `class Holder:
    pass

def use(label, view):
    try:
        view[0]
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, 'no error')

# A list.
b = bytearray(b'abcdef')
views = [memoryview(b)]
b.append(1)
print('list-append', len(b))
use('list-use', views[0])

# A dict.
b = bytearray(b'abcdef')
d = {'view': memoryview(b)}
b.append(2)
print('dict-append', len(b))
use('dict-use', d['view'])

# An attribute.
b = bytearray(b'abcdef')
h = Holder()
h.view = memoryview(b)
b.append(3)
print('attribute-append', len(b))
use('attribute-use', h.view)

# A closure of a frame that is not running.
b = bytearray(b'abcdef')
def maker():
    v = memoryview(b)
    return lambda: v
f = maker()
b.append(5)
print('closure-append', len(b))
use('closure-use', f())

# Dropping the object afterwards changes nothing: the export is already
# released, and using or dropping the view must not release it twice.
b = bytearray(b'abcdef')
views = [memoryview(b)]
b.append(6)
views.clear()
b.append(7)
print('cleared-append', len(b))

# A suspended generator.
b = bytearray(b'abcdef')
def gen():
    v = memoryview(b)
    yield 'ready'
    try:
        v[0]
    except BaseException as e:
        yield type(e).__name__ + ': ' + str(e)
    else:
        yield 'no error'
g = gen()
print('generator-start', next(g))
b.append(4)
print('generator-append', len(b))
print('generator-use', next(g))
`

func TestMemoryviewExportScanDeliberateDifference(t *testing.T) {
	gotOut, gotErr, gotStatus := runOrochi(memoryviewExportScanDifferenceProgram)
	typeName := "bytearray"
	message := "operation forbidden on released memoryview object " +
		"(orochi: the " + typeName + " was resized while this memoryview was held outside the running code; " +
		"CPython raises BufferError at that resize, so the resize is the line to change; " +
		"run with -X dev for CPython's behavior)"
	want := "list-append 7\n" +
		"list-use ValueError " + message + "\n" +
		"dict-append 7\n" +
		"dict-use ValueError " + message + "\n" +
		"attribute-append 7\n" +
		"attribute-use ValueError " + message + "\n" +
		"closure-append 7\n" +
		"closure-use ValueError " + message + "\n" +
		"cleared-append 8\n" +
		"generator-start ready\n" +
		"generator-append 7\n" +
		"generator-use ValueError: " + message + "\n"
	if gotStatus != 0 || gotOut != want || gotErr != "" {
		t.Errorf("status %d\nstdout differs:\n%s\nstderr:\n%s", gotStatus, lineDiff(gotOut, want), gotErr)
	}
}

// TestMemoryviewExportScanStructIterUnpack checks the export held by a
// struct iter_unpack iterator: a live iterator blocks, and a dropped partly
// used one does not.
func TestMemoryviewExportScanStructIterUnpack(t *testing.T) {
	checkSameAsCPython(t, `import struct

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, 'ok', r)

b = bytearray(struct.pack('iii', 1, 2, 3))
it = struct.iter_unpack('i', b)
print('first', next(it))
show('live-iterator', lambda: b.append(4))
print('rest', list(it))
show('exhausted-iterator', lambda: b.append(4))

b = bytearray(struct.pack('ii', 5, 6))
it = struct.iter_unpack('i', b)
print('partly-used', next(it))
del it
show('dropped-iterator', lambda: b.append(7))
print('length', len(b))
`)
}

// TestMemoryviewExportScanReleasedMessage checks orochi's explanation on a
// view that the deliberate difference released.
func TestMemoryviewExportScanReleasedMessage(t *testing.T) {
	gotOut, gotErr, gotStatus := runOrochi(`b = bytearray(b'abc')
views = [memoryview(b)]
b.append(1)
try:
    views[0].tolist()
except ValueError as e:
    print(e)
`)
	want := "operation forbidden on released memoryview object " +
		"(orochi: the bytearray was resized while this memoryview was held outside the running code; " +
		"CPython raises BufferError at that resize, so the resize is the line to change; " +
		"run with -X dev for CPython's behavior)\n"
	if gotStatus != 0 || gotOut != want || gotErr != "" {
		t.Errorf("status %d\nstdout differs:\n%s\nstderr:\n%s", gotStatus, lineDiff(gotOut, want), gotErr)
	}
}

func runOrochiDevMode(src string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	status := Py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-X", "dev", "-c", src}, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), processExitStatus(status)
}

func runCPythonDevMode(t *testing.T, src string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(cpython(t), "-P", "-s", "-B", "-X", "dev", "-c", src)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// TestMemoryviewExportScanDevMode checks that -X dev keeps CPython's exact
// BufferError even when the view is held only by an object or a suspended
// generator.
func TestMemoryviewExportScanDevMode(t *testing.T) {
	src := `def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, 'ok', r)

b = bytearray(b'abc')
views = [memoryview(b)]
show('list', lambda: b.append(1))

b = bytearray(b'abc')
def gen():
    v = memoryview(b)
    yield 1
g = gen()
next(g)
show('generator', lambda: b.append(2))
`
	wantOut, wantErr, wantStatus := runCPythonDevMode(t, src)
	gotOut, gotErr, gotStatus := runOrochiDevMode(src)
	if gotStatus != wantStatus || gotOut != wantOut || gotErr != wantErr {
		t.Errorf("status %d, want %d\nstdout differs:\n%s\nstderr differs:\n%s",
			gotStatus, wantStatus, lineDiff(gotOut, wantOut), lineDiff(gotErr, wantErr))
	}
}

// TestMemoryviewExportScanExplicitMessage checks that a view released by
// memoryview.release() keeps CPython's plain message even when the same
// bytearray has had a scan release: the orochi explanation belongs only to
// the views the scan released.
func TestMemoryviewExportScanExplicitMessage(t *testing.T) {
	stdout, stderr, status := runOrochi(`b = bytearray(b'abcdef')
views = [memoryview(b)]
b.append(1)
v2 = memoryview(b)
v2.release()
try:
    v2[0]
except ValueError as e:
    print('explicit:', e)
try:
    views[0][0]
except ValueError as e:
    print('scan:', e)
`)
	if status != 0 {
		t.Fatalf("status %d, stderr %s", status, stderr)
	}
	want := "explicit: operation forbidden on released memoryview object\n" +
		"scan: operation forbidden on released memoryview object (orochi: the bytearray was resized while this memoryview was held outside the running code; CPython raises BufferError at that resize, so the resize is the line to change; run with -X dev for CPython's behavior)\n"
	if stdout != want {
		t.Errorf("stdout differs:\n--- got ---\n%s\n--- want ---\n%s", stdout, want)
	}
}

// TestMemoryviewExportScanGoHeldExport checks that an export that Go code
// holds directly through PyObject_GetBuffer, not through a memoryview,
// still blocks the resize: the scan release subtracts only the exports of
// memoryviews.
func TestMemoryviewExportScanGoHeldExport(t *testing.T) {
	ts := newInitializedThreadState(t)
	ba := mustOK(t, ts, PyByteArray_FromStringAndSize(ts, nil, 16))
	self := _PyByteArray_CAST(ba)

	// A memoryview export that nothing in the running frames holds is
	// released by the scan.
	mv := mustOK(t, ts, PyMemoryView_FromObject(ts, ba))
	_ = mv
	var view Py_buffer
	if PyObject_GetBuffer(ts, ba, &view, PyBUF_CONTIG_RO) < 0 {
		t.Fatalf("getbuffer: %s", formatExceptionForPanic(ts))
	}
	if _canresize(ts, self) {
		t.Errorf("a Go-held export does not block the resize")
	} else if got := formatExceptionForPanic(ts); got != "BufferError: Existing exports of data: object cannot be re-sized" {
		t.Errorf("Go-held export: %s", got)
	}
	PyErr_Clear(ts)
	PyBuffer_Release(ts, &view)
	if !_canresize(ts, self) {
		t.Errorf("after the Go release: %s", formatExceptionForPanic(ts))
	}
}

// TestMemoryviewExportScanStaleOutput resizes a buffer in a call whose result
// goes to a register that has the memory of a temporary of the previous call,
// which held a view: nothing refers to that view any more.
func TestMemoryviewExportScanStaleOutput(t *testing.T) {
	checkSameAsCPython(t, `import array, io

def view(x):
    return x.getbuffer() if isinstance(x, io.BytesIO) else memoryview(x)

def dropped(x):
    view(x)
    return 1

def popped(x):
    d = {'a': view(x), 'b': 1}
    d.popitem()
    d.pop('a')
    return d

def unpacked(x):
    a, *b = view(x)[:3], 1
    del a, b

def caught(x):
    try:
        view(x)[100]
    except IndexError:
        return 1

def sorted_(x):
    sorted([view(x)], key=len)

def closed(x):
    v = view(x)
    def f():
        return v
    del v
    return f

def generator(x):
    def g():
        for i in view(x):
            yield i
            break
        yield 2
    i = g()
    next(i)
    next(i)
    return i

def resize(x):
    try:
        if isinstance(x, io.BytesIO):
            x.seek(0, 2)
            x.write(b'12345678')
        elif isinstance(x, array.array):
            x.extend(x[:1])
        else:
            x.append(1)
        return 'resized'
    except BufferError as e:
        return 'BufferError', str(e)

for f in dropped, popped, unpacked, caught, sorted_, closed, generator:
    for x in bytearray(b'abcdefgh'), array.array('B', b'abcdefgh'), io.BytesIO(b'abcdefgh'):
        kept = f(x)
        print(f.__name__, type(x).__name__, resize(x))

# An argument and a temporary that the call uses still count.
def hold(v, x):
    return resize(x)
for x in bytearray(b'abcdefgh'), array.array('B', b'abcdefgh'), io.BytesIO(b'abcdefgh'):
    print(hold(view(x), x), [view(x), resize(x)][1], (lambda *a: a[1])(view(x), resize(x)))
    print(resize(x))
`)
}

// TestMemoryviewExportScanHeldByCall resizes a bytearray in a callback of a function that
// holds the buffer of an object with a method __buffer__: no variable refers to the
// memoryview that the method returned. After the function, nothing holds it, nor does an
// object that has kept the buffer once that is gone.
func TestMemoryviewExportScanHeldByCall(t *testing.T) {
	checkSameAsCPython(t, `
import array, binascii, hashlib, io, operator, pickle, re, struct, zlib
def resize(b):
    try:
        del b[:1]
        return 'resized'
    except BufferError as e:
        return 'BufferError', str(e)
class View:
    def __init__(self, b): self.b = b
    def __buffer__(self, flags): return memoryview(self.b)
class Array(bytearray):
    def __buffer__(self, flags): return super().__buffer__(flags)
class Number:
    def __init__(self, b): self.b = b
    def __index__(self):
        print(' ', resize(self.b))
        return 0
    def __bool__(self):
        print(' ', resize(self.b))
        return False
class Buffer:
    def __init__(self, b): self.b = b
    def __buffer__(self, flags):
        print(' ', resize(self.b))
        return memoryview(b'y')
class Raw(io.RawIOBase):
    def __init__(self, b): self.b = b
    def readable(self): return True
    def writable(self): return True
    def readinto(self, v):
        print(' ', resize(self.b))
        return 0
    def write(self, v):
        print(' ', resize(self.b))
        return len(v)
calls = {
    'b2a_qp': lambda b, x: binascii.b2a_qp(x, Number(b)),
    'crc32': lambda b, x: zlib.crc32(x, Number(b)),
    'compress': lambda b, x: zlib.compress(x, Number(b)),
    'readinto': lambda b, x: io.BufferedReader(Raw(b), 4).readinto(x),
    'write': lambda b, x: io.BufferedWriter(Raw(b), 4).write(x),
    'join': lambda b, x: b'-'.join([x, Buffer(b)]),
    'unpack_from': lambda b, x: struct.unpack_from('1s', x, Number(b)),
    'pack_into': lambda b, x: struct.pack_into('B', x, 0, Number(b)),
    'replace': lambda b, x: b'xx'.replace(x, Buffer(b)),
    'pbkdf2': lambda b, x: hashlib.pbkdf2_hmac('sha1', x, b's', Number(b)),
    'translate': lambda b, x: b'abc'.translate(x, Buffer(b)),
    'memoryview': lambda b, x: memoryview(x)[Number(b)],
    '+=': lambda b, x: operator.iadd(b, x),
    'extend': lambda b, x: b.extend(x),
    'slice': lambda b, x: memoryview(bytearray(256)).__setitem__(slice(Number(b), 256), x),
    'array': lambda b, x: array.array('B').frombytes(x),
    'find': lambda b, x: b'xx'.find(x, Number(b)),
    'nested': lambda b, x: zlib.crc32(x, zlib.crc32(x, Number(b)) * 0 + Number(b).__index__()),
    'iter_unpack': lambda b, x: resize(b) if next(struct.iter_unpack('1s', x)) else 0,
    'finditer': lambda b, x: resize(b) if next(re.finditer(b'1', x)) else 0,
    'PickleBuffer': lambda b, x: [pickle.PickleBuffer(x), resize(b)][1],
}
for name, call in calls.items():
    for make in View, lambda b: memoryview(View(b)), lambda b: b:
        for new in bytearray, Array:
            b = new(b'1' * 256)
            print(name, type(b).__name__)
            try:
                call(b, make(b))
            except (TypeError, ValueError, BufferError) as e:
                print(' ', type(e).__name__, e)
            print(' ', len(b), resize(b))
`)
}

// TestHeldBuffersKept: a buffer that an object keeps after the call that got it, and one
// that has been released, are not among the buffers that functions hold.
func TestHeldBuffersKept(t *testing.T) {
	ts := newTestThreadState(t)
	outer, inner, kept := &PyBufferWrapper{}, &PyBufferWrapper{}, &PyBufferWrapper{Object: Object{ObType: &_PyBufferWrapper_Type}}
	for _, bw := range []*PyBufferWrapper{outer, kept, inner} {
		memoryview_hold_buffer(ts, bw)
	}
	memoryview_keep_buffer(&Py_buffer{Obj: valueOf(kept)})
	if !slices.Equal(ts.heldBuffers, []*PyBufferWrapper{outer, inner}) {
		t.Errorf("%d buffers are held, want the first and the last one", len(ts.heldBuffers))
	}
	inner.unhold()
	outer.unhold()
	if len(ts.heldBuffers) != 0 {
		t.Error("a buffer is held after its release")
	}
}

// An item of a memoryview is a new float each time, so a nan is not in it.
func TestMemoryviewContainsNan(t *testing.T) {
	checkSameAsCPython(t, `
import array, struct
nan = float('nan')
m = memoryview(struct.pack('4d', 1.0, nan, -0.0, 2.5)).cast('d')
print(nan in m, 1.0 in m, 0 in m, 2.5 in m, 3 in m, m[1] in m)
print(nan in memoryview(array.array('f', [nan, 1.5])), 1.5 in memoryview(array.array('f', [nan, 1.5])))
class E:
    def __eq__(self, other): return other != other
print(E() in m)
`)
}

// A view that release() has ended says no more than that, whatever has become
// of the bytearray since.
func TestReleasedViewText(t *testing.T) {
	checkSameAsCPython(t, lendPrologue+`
def f():
    b = bytearray(range(20)); m = memoryview(b); x = memoryview(b)
    with x: x[2:6] = x[4:8]
    m.release()
    b.clear()
    print(t(len, x)); print(t(lambda: x[0])); print(t(x.tobytes))
f()
`)
}
