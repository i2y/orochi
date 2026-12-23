// Tests of the buffer exporters and of the types that read buffers when
// Python code that they call changes them half way: an argument's __index__,
// an exporter's __buffer__ and __release_buffer__.

package vm

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

const reentrantPrologue = `
import gc, warnings
warnings.simplefilter('ignore', FutureWarning) # a second Struct.__init__()
def t(f, *args):
    try:
        print(repr(f(*args)))
    except Exception as e:
        print(type(e).__name__, e)
class Buf:
    def __init__(self, data, name='Buf'): self.data = data; self.name = name
    def __buffer__(self, flags): return memoryview(self.data)
    def __release_buffer__(self, view): print('release', self.name); view.release()
`

// inChild runs f, whose failure is the end of the process or an endless
// wait, in a process of its own: the test t of the test binary.
func inChild(t *testing.T, f func()) {
	t.Helper()
	const env = "OROCHI_REENTRANT_TEST"
	if os.Getenv(env) == t.Name() {
		f()
		return
	}
	cmd := cpytest.Child(t, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), env+"="+t.Name())
	timer := time.AfterFunc(2*time.Minute, func() { cmd.Process.Kill() })
	defer timer.Stop()
	if out, err := cmd.CombinedOutput(); err != nil {
		if len(out) > 4000 {
			out = out[:4000]
		}
		t.Fatalf("child: %v\n%s", err, out)
	}
}

// checkOutput runs src, for which CPython has no defined result, and
// compares what it prints with want.
func checkOutput(t *testing.T, src, want string) {
	t.Helper()
	out, errOut, status := runOrochi(src)
	if status != 0 || errOut != "" {
		t.Errorf("exit status %d, stderr:\n%s", status, errOut)
	}
	if out != want {
		t.Errorf("stdout differs:\n%s", lineDiff(out, want))
	}
}

// TestStructInitDuringPack gives a Struct another format while it packs:
// the values go where the format that it began with says. CPython reads the
// codes that it has freed.
func TestStructInitDuringPack(t *testing.T) {
	inChild(t, func() {
		checkOutput(t, reentrantPrologue+`
import struct
class Init:
    def __init__(self, s, fmt, r=7): self.s = s; self.fmt = fmt; self.r = r
    def __index__(self): self.s.__init__(self.fmt); return self.r
    def __float__(self): self.s.__init__(self.fmt); return 1.5
    def __bool__(self): self.s.__init__(self.fmt); return True
for fmt in '', 'b', '100i', '0s', '3d':
    for old, args in ('>hhh', (1, 2)), ('>4sh', (b'abcd',)), ('b', ()):
        s = struct.Struct(old)
        n = s.size
        t(s.pack, Init(s, fmt), *args) if old != '>4sh' else t(s.pack, *args, Init(s, fmt))
        print(s.size, end=' ')
        s = struct.Struct(old)
        b = bytearray(n)
        t(s.pack_into, b, 0, Init(s, fmt), *args) if old != '>4sh' else t(s.pack_into, b, 0, *args, Init(s, fmt))
        print(b)
s = struct.Struct('>fh'); t(s.pack, Init(s, ''), 1)
s = struct.Struct('>?h'); t(s.pack, Init(s, ''), 1)
`, reentrantPackWant())
	})
}

func reentrantPackWant() string {
	var want string
	for _, size := range []string{"0", "1", "400", "0", "24"} {
		want += `b'\x00\x07\x00\x01\x00\x02'` + "\n" + size + " None\nbytearray(b'\\x00\\x07\\x00\\x01\\x00\\x02')\n" +
			`b'abcd\x00\x07'` + "\n" + size + " None\nbytearray(b'abcd\\x00\\x07')\n" +
			`b'\x07'` + "\n" + size + " None\nbytearray(b'\\x07')\n"
	}
	return want + `b'?\xc0\x00\x00\x00\x01'` + "\n" + `b'\x01\x00\x01'` + "\n"
}

// TestStructInitDuringIterUnpack gives the Struct of an iter_unpack()
// another format between two items, and while iter_unpack() asks for the
// buffer. CPython divides by zero, reads past the buffer or never ends.
func TestStructInitDuringIterUnpack(t *testing.T) {
	inChild(t, func() {
		checkOutput(t, reentrantPrologue+`
import struct, operator
for fmt in '', '0s', '4h', '2b', '100q':
    s = struct.Struct('>h')
    it = s.iter_unpack(bytes(range(8)))
    print(next(it), operator.length_hint(it))
    s.__init__(fmt)
    print(operator.length_hint(it))
    t(list, it)
class Init(Buf):
    def __buffer__(self, flags): s.__init__(self.name); return super().__buffer__(flags)
for fmt in '', '0s', '>i', '3b':
    s = struct.Struct('>h')
    t(lambda: list(s.iter_unpack(Init(bytes(range(8)), fmt))))
`, `(1,) 3
0
error cannot iteratively unpack with a struct of length 0
(1,) 3
0
error cannot iteratively unpack with a struct of length 0
(1,) 3
0
error iterative unpacking requires a buffer of a multiple of 8 bytes
(1,) 3
3
[(2, 3), (4, 5), (6, 7)]
(1,) 3
0
error iterative unpacking requires a buffer of a multiple of 800 bytes
release 
error cannot iteratively unpack with a struct of length 0
release 0s
error cannot iteratively unpack with a struct of length 0
release >i
[(66051,), (67438087,)]
release 3b
error iterative unpacking requires a buffer of a multiple of 3 bytes
`)
	})
}

// TestDroppedHolderReleasesInPython drops a finditer(), an iter_unpack() and
// a PickleBuffer over an object with a method __release_buffer__ before they
// are at their end. The method runs on a thread of the interpreter, not on
// the goroutine of Go's collector, which ended the process.
func TestDroppedHolderReleasesInPython(t *testing.T) {
	inChild(t, func() {
		checkSameAsCPython(t, reentrantPrologue+`
import re, struct, pickle, sys, threading
class Raises(Buf):
    def __release_buffer__(self, view): super().__release_buffer__(view); raise ValueError('from release')
class Kept(Buf):
    def __release_buffer__(self, view): kept.append(self); super().__release_buffer__(view)
kept = []
sys.unraisablehook = lambda u: print('unraisable', type(u.exc_value).__name__, u.exc_value)
def drop(make):
    it = make()
    if hasattr(it, '__next__'): next(it)
for cls in Buf, Raises, Kept:
    for name, make in (('finditer', lambda: re.finditer(b'a', cls(b'aaaa', 'finditer'))),
                       ('scanner', lambda: re.compile(b'a').scanner(cls(b'aaaa', 'scanner'))),
                       ('iter_unpack', lambda: struct.iter_unpack('b', cls(b'aaaa', 'iter_unpack'))),
                       ('PickleBuffer', lambda: pickle.PickleBuffer(cls(b'aaaa', 'PickleBuffer')))):
        drop(make)
        gc.collect()
        print('collected', name)
print(len(kept), [k.name for k in kept])
it = re.finditer(b'a', Buf(b'aa', 'used up'))
print(len(list(it)))
del it
gc.collect()
p = pickle.PickleBuffer(Buf(b'aa', 'released'))
p.release(); p.release()
t(memoryview, p)
del p
gc.collect()
n = threading.Thread(target=lambda: [drop(lambda: re.finditer(b'a', Buf(b'aaaa', 'thread'))) for i in range(3)])
n.start(); n.join()
gc.collect()
print('end')
`)
	})
}

// TestHoldersOfMemoryview releases a memoryview, and resizes its bytearray,
// after what held it was dropped: the loop left with break is the common
// case. A holder that is still there keeps its export.
func TestHoldersOfMemoryview(t *testing.T) {
	checkSameAsCPython(t, reentrantPrologue+`
import re, struct, pickle, array, mmap
def loop(make, data):
    with memoryview(data) as m:
        for x in make(m): break
    return 'left'
def called(make, data):
    with memoryview(data) as m: make(m)
    return 'left'
def held(make, data):
    m = memoryview(data)
    it = [make(m)]
    t(m.release)
    print(len(m))
    it.clear()
    t(m.release)
    return 'left'
finditer = lambda m: re.finditer(b'a', m)
iter_unpack = lambda m: struct.iter_unpack('b', m)
mapped = mmap.mmap(-1, 4)
mapped[:] = b'aaaa'
for data in bytearray(b'aaaa'), b'aaaa', array.array('b', b'aaaa'), mapped:
    print(type(data).__name__)
    for make in finditer, iter_unpack:
        t(loop, make, data)
    for make in finditer, iter_unpack, pickle.PickleBuffer:
        t(called, make, data)
        t(held, make, data)
data = bytearray(b'aaaa')
for make in finditer, iter_unpack, pickle.PickleBuffer:
    make(data)
    data.append(97)
    it = make(data)
    t(data.append, 97)
    it = None
    data.append(97)
print(data)
print(pickle.loads(pickle.dumps(pickle.PickleBuffer(data), protocol=5)))
data.clear()
buffers = []
data = bytearray(b'aaaa')
s = pickle.dumps(pickle.PickleBuffer(data), protocol=5, buffer_callback=buffers.append)
t(data.append, 97)
print(pickle.loads(s, buffers=buffers) is data)
buffers[0].release()
data.append(97)
print(data)
`)
}

// TestMmapCloseAfterReturnedView closes a mapping after a function has
// returned a memoryview of it that nothing keeps.
func TestMmapCloseAfterReturnedView(t *testing.T) {
	checkSameAsCPython(t, `
import mmap
def view(mapped): return memoryview(mapped)
def deeper(mapped): return view(mapped)
for f in view, deeper:
    for n in 1, 2, 5:
        mapped = mmap.mmap(-1, 4096)
        for i in range(n): f(mapped)
        mapped.close()
        mapped = mmap.mmap(-1, 4096)
        for i in range(n): kept = f(mapped)
        try: mapped.close()
        except BufferError as e: print(e)
        kept = None
        mapped.close()
print('closed')
`)
}

// TestZlibReentrantZdict calls a decompressor from the __buffer__ and
// __release_buffer__ of its own zdict, which CPython waits for for ever.
func TestZlibReentrantZdict(t *testing.T) {
	inChild(t, func() {
		checkOutput(t, reentrantPrologue+`
import zlib, copy
D = b'dictionary'
c = zlib.compressobj(zdict=D)
z = c.compress(b'dictionary ' * 5) + c.flush()
class Dict:
    armed = ''
    def __buffer__(self, flags):
        if self.armed == 'buffer': self.call()
        return memoryview(D)
    def __release_buffer__(self, view):
        if self.armed == 'release': self.call()
        view.release()
    def call(self):
        self.armed = ''
        for f in self.calls: t(*f)
for armed in 'buffer', 'release':
    zd = Dict()
    d = zlib.decompressobj(zdict=zd)
    zd.calls = (d.decompress, z), (d.flush,), (d.copy,), (copy.copy, d)
    zd.armed = armed
    t(d.decompress, z)
    print(d.eof)
`, strings.Repeat(strings.Repeat("RuntimeError reentrant call of a decompressor from its zdict\n", 4)+
			"b'dictionary dictionary dictionary dictionary dictionary '\nTrue\n", 2))
	})
}

// TestMultibyteDecodeOfView decodes a memoryview of a part of a buffer with
// the multibyte codecs, which went on to the end of the whole buffer.
func TestMultibyteDecodeOfView(t *testing.T) {
	checkSameAsCPython(t, reentrantPrologue+`
import codecs, _codecs, array
text = '日本語テキスト'
for enc in 'cp932', 'euc_jp', 'gb18030', 'big5', 'cp949', 'iso2022_jp', 'hz':
    data = text.encode(enc, 'replace')
    for o in bytearray(data), data, array.array('B', data):
        m = memoryview(o)
        for n in 0, 1, 2, 3, 4, 7, len(data):
            for v in m[:n], m[n:], m[2:n], Buf(m[:n], enc):
                t(str, v, enc, 'replace')
                t(codecs.lookup(enc).decode, v, 'replace')
                d = codecs.getincrementaldecoder(enc)('replace')
                t(d.decode, v)
                t(d.decode, m[n:n+2])
                t(d.decode, b'', True)
b = bytearray(b'secret-secret'); del b[3:]
t(str, b, 'cp932')
t(str, memoryview(b'abcdef')[::2], 'cp932')
`)
}

// TestMemoryviewCompareWithOtherStruct replaces struct.Struct, which
// memoryview's comparison imports, by a class whose unpack_from returns other
// objects than tuples. CPython reads them as tuples.
func TestMemoryviewCompareWithOtherStruct(t *testing.T) {
	inChild(t, func() {
		checkOutput(t, reentrantPrologue+`
import struct, array
class S:
    def __init__(self, fmt): pass
    def unpack_from(self, view): return self.r
a, b = (memoryview(array.array('w', 'ab')) for i in range(2))
real = struct.Struct
struct.Struct = S
for S.r in [1], 5, 'x', None, {}, 1.5, (1,), (), (1, 2):
    t(lambda: a == b)
struct.Struct = real
print(a == b)
`, `TypeError unpack_from() should return a tuple, not list
TypeError unpack_from() should return a tuple, not int
TypeError unpack_from() should return a tuple, not str
TypeError unpack_from() should return a tuple, not NoneType
TypeError unpack_from() should return a tuple, not dict
TypeError unpack_from() should return a tuple, not float
True
True
True
False
`)
	})
}

// TestHashlibConstructorsChanged changes the names of the digests in the dict
// behind the proxy _hashlib._constructors, which a __ror__ is given.
func TestHashlibConstructorsChanged(t *testing.T) {
	inChild(t, func() {
		checkSameAsCPython(t, reentrantPrologue+`
import _hashlib
class Get:
    def __ror__(self, other): self.d = other
g = Get()
_hashlib._constructors | g
f = _hashlib.openssl_sha256
old = g.d[f]
for new in 5, b'sha256', None, [], 'sha512', old:
    g.d[f] = new
    t(_hashlib.hmac_digest, b'k', b'm', f)
`)
	})
}

// TestMemoryviewReleasedInUse releases a memoryview of an mmap, and closes the
// mmap, from the index of an assignment and from the __buffer__ of what the
// view is compared with. CPython goes on with the memory that is gone.
func TestMemoryviewReleasedInUse(t *testing.T) {
	inChild(t, func() {
		checkOutput(t, reentrantPrologue+`
import mmap, struct
def close():
    m.release(); mm.close()
class Index:
    def __index__(self): close(); return 1
class Compared:
    def __buffer__(self, flags): t(close); return memoryview(bytes(4096))
for f in 'c', 'B', 'b', '?', 'h', 'd':
    mm = mmap.mmap(-1, 4096)
    m = memoryview(mm).cast(f)
    t(m.__setitem__, Index(), b'x' if f == 'c' else 1)
    mm = mmap.mmap(-1, 4096)
    m = memoryview(mm).cast(f)
    t(m.__getitem__, Index())
mm = mmap.mmap(-1, 4096)
m = memoryview(mm)
print(m == Compared(), m != Compared(), Compared() == m)
class S:
    def __init__(self, fmt): pass
    def unpack_from(self, view):
        global armed
        if armed: armed = False; t(close)
        return 1,
real = struct.Struct
struct.Struct = S
armed = True
print(m == m.cast('b'))
armed = True
print(m.cast('b') == m)
struct.Struct = real
t(close)
print(m == m, m == Compared())
`, func() string {
			const released = "ValueError operation forbidden on released memoryview object\n"
			const held = "BufferError memoryview has 1 exported buffer\n"
			return strings.Repeat(released, 12) + held + held + held + "True False True\n" +
				held + "True\n" + held + "True\nNone\nTrue False\n"
		}())
	})
}

// TestResizeBehindOtherView resizes a bytearray whose memory a variable holds
// through one more object: the memoryview that a method __buffer__ returned,
// or a memoryview that a finditer() or an iter_unpack() reads.
func TestResizeBehindOtherView(t *testing.T) {
	checkSameAsCPython(t, reentrantPrologue+`
import re, struct, pickle
class Sub(bytearray):
    def __buffer__(self, flags): return super().__buffer__(flags)
class Hands:
    def __init__(self, data): self.data = data
    def __buffer__(self, flags): return memoryview(self.data)
def held(name, make, b):
    print(name)
    m = make(b)
    t(b.append, 97)
    t(b.clear)
    del m
    t(b.append, 98)
    print(b)
makes = (('memoryview', memoryview), ('finditer', lambda x: re.finditer(b'a', x)),
         ('iter_unpack', lambda x: struct.iter_unpack('b', x)), ('PickleBuffer', pickle.PickleBuffer))
for name, make in makes:
    held(name + ' of a subclass', make, Sub(b'aaaa'))
    held(name + ' of a memoryview', lambda b: make(memoryview(b)), bytearray(b'aaaa'))
    held(name + ' of a __buffer__', lambda b: make(Hands(b)), bytearray(b'aaaa'))
    held(name + ' of a slice of a __buffer__', lambda b: make(memoryview(Hands(b))[1:]), bytearray(b'aaaa'))
b = Sub(b'abc')
m = b.__buffer__(0)
t(b.clear)
print(m.tobytes())
`)
}

// TestTextIOWrapperInitDuringInit calls __init__ of a TextIOWrapper from the
// seekable() of the buffer that its __init__ is given. When the inner call
// fails, the outer one leaves a wrapper without a buffer.
func TestTextIOWrapperInitDuringInit(t *testing.T) {
	inChild(t, func() {
		checkOutput(t, reentrantPrologue+`
import io
class Reader(io.BufferedReader):
    def seekable(self): seekable(self); return True
class Writer(io.BufferedWriter):
    def seekable(self): seekable(self); return True
def seekable(self):
    if self.armed: self.armed = False; t(f.__init__, io.BytesIO(b'other'), 'no such codec')
for cls in Reader, Writer:
    b = cls(io.BytesIO(b'text')); b.armed = True
    f = io.TextIOWrapper.__new__(io.TextIOWrapper)
    f.__init__(b, 'ascii')
    t(f.read); t(f.write, 'a'); t(f.close); t(lambda: f.closed); t(lambda: f.errors)
    print(f)
    f.__init__(b, 'ascii')
    print(f)
`, strings.Repeat("LookupError unknown encoding: no such codec\n"+
			strings.Repeat("ValueError underlying buffer has been detached\n", 4)+
			"ValueError I/O operation on uninitialized object\n"+
			"<_io.TextIOWrapper encoding=<NULL>>\n<_io.TextIOWrapper encoding='ascii'>\n", 2))
	})
}
