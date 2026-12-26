package vm

import (
	"runtime"
	"testing"
)

const lendPrologue = `
import io, pickle
def t(f, *args):
    try:
        return f(*args)
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
def put(v, i, x): v[i] = x
class Raw(io.RawIOBase):
    keep = staticmethod(lambda v: v)
    def __init__(self): self.kept = []
    def readable(self): return True
    def writable(self): return True
    def readinto(self, v):
        n = min(len(v), 1000)
        v[:n] = b'x' * n
        self.kept.append(self.keep(v))
        return n
    def write(self, v):
        self.kept.append(self.keep(v))
        return len(v)
def part(v): return v[:]
class Holder(Raw):
    keep = staticmethod(part)
def wrapped(v): return pickle.PickleBuffer(v)
class Wrapper(Raw):
    keep = staticmethod(wrapped)
`

func checkLendOutput(t *testing.T, src, want string) {
	t.Helper()
	out, errOut, status := runOrochi(lendPrologue + src)
	if status != 0 || out != want {
		t.Errorf("status %d, stderr %s\n%s", status, errOut, lineDiff(out, want))
	}
}

// The view that a raw stream gets looks the same as in CPython during the call.
func TestLentViewDuringCall(t *testing.T) {
	checkSameAsCPython(t, lendPrologue+`
class Show(Raw):
    keep = staticmethod(lambda v: print(v.obj, v.format, v.itemsize, v.readonly, v.nbytes, v.shape,
                                        v.strides, v.suboffsets, v.c_contiguous, bytes(v[:4])))
    def write(self, v): self.keep(v); return min(len(v), 7)
class Buf:
    data = bytearray(40)
    def __buffer__(self, flags): return memoryview(self.data)
    def __release_buffer__(self, view): print('release'); view.release()
import array, mmap
bio = io.BytesIO(bytes(40))
for new in (lambda: bytearray(40), lambda: array.array('i', range(10)), lambda: memoryview(bytearray(80))[20:60],
            Buf, lambda: mmap.mmap(-1, 40), bio.getbuffer):
    r, r1, w = io.BufferedReader(Show(), 8), io.BufferedReader(Show(), 8), io.BufferedWriter(Show(), 8)
    for f in (r.readinto, r1.readinto1, w.write):
        x = new()
        print(t(f, x))
        with memoryview(x) as m: print(m.tolist()[:3])
        w.flush()
        if isinstance(x, mmap.mmap): x.close()
        if isinstance(x, bytearray): x.clear()
        if isinstance(x, memoryview): x.release()
b = io.BufferedReader(Show(), 8)
print(b.read(20), b.read1(30), b.read(3), b.peek(1)[:4])
class Once(Show):
    n = 0
    def readinto(self, v): self.n += 1; return super().readinto(v) if self.n < 3 else 0
print(len(io.BufferedReader(Once(), 8).read(3000)))
`)
}

// A view that a raw stream keeps is released when the call returns, and the
// mapping can be closed.
func TestLentViewAfterCall(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("needs mmap")
	}
	checkLendOutput(t, `
import mmap
for call in (lambda r, m: io.BufferedReader(r, 8).readinto(m), lambda r, m: io.BufferedWriter(r, 8).write(m)):
    r = Raw(); m = mmap.mmap(-1, 4096)
    call(r, m)
    print(t(m.close), t(len, r.kept[0]))
    print(t(lambda: r.kept[0][0]))
    for cls in (Holder, Wrapper):
        r = cls(); m = mmap.mmap(-1, 4096)
        call(r, m)
        print(t(m.close), bytes(memoryview(r.kept[0])[:1]))
        for v in r.kept: v.release()
        if cls is Holder: print(t(m.close), m.closed)
`, `None ValueError: operation forbidden on released memoryview object
ValueError: operation forbidden on released memoryview object
BufferError: cannot close exported pointers exist b'x'
None True
BufferError: cannot close exported pointers exist b'x'
None ValueError: operation forbidden on released memoryview object
ValueError: operation forbidden on released memoryview object
BufferError: cannot close exported pointers exist b'\x00'
None True
BufferError: cannot close exported pointers exist b'\x00'
`)
}

// A bytes object stays what it was when it was made, whatever the stream that
// filled it does with the views that it has kept. A bytearray that a view still
// uses does not give its memory away.
func TestLentViewBytesStay(t *testing.T) {
	checkLendOutput(t, `
def change(r):
    for v in r.kept:
        try:
            v = memoryview(v)
            v[0] = 90
        except ValueError: pass
def takes(r):
    b = bytearray(1 << 16)
    io.BufferedReader(r, 8).readinto(b)
    return t(b.take_bytes)
def value(r):
    b = io.BytesIO(bytes(1 << 16))
    with b.getbuffer() as g: io.BufferedReader(r, 8).readinto(g)
    return t(b.getvalue)
class Pick:
    def __init__(self, r, op): self.r = r; self.data = io.BytesIO(b'\x80\x05' + op + (1 << 17).to_bytes(8, 'little') + bytes(1 << 17) + b'.')
    def read(self, n): return self.data.read(n)
    def readline(self): return self.data.readline()
    def readinto(self, v): n = self.data.readinto(v); self.r.kept.append(self.r.keep(v)); return n
def takepick(r): return pickle.load(Pick(r, b'\x96')).take_bytes()
for name, f in (('read', lambda r: io.BufferedReader(r, 4).read(12)),
                ('read long', lambda r: io.BufferedReader(r, 4).read(5000)),
                ('read1', lambda r: io.BufferedReader(r, 4).read1(900)),
                ('take_bytes', takes), ('getvalue', value),
                ('pickle bytes', lambda r: pickle.load(Pick(r, b'\x8e'))), ('pickle bytearray', takepick)):
    for cls in (Raw, Holder, Wrapper):
        r = cls(); b = f(r)
        if isinstance(b, str): print(name, cls.__name__, b); continue
        old = b[:1], b.count(b'Z')
        assert r.kept
        change(r)
        if (b[:1], b.count(b'Z')) != old: print(name, cls.__name__, 'changed')
print('done')
`, `take_bytes Holder BufferError: Existing exports of data: object cannot be re-sized
take_bytes Wrapper BufferError: Existing exports of data: object cannot be re-sized
done
`)
}
