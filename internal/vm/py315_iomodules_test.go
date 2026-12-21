// Differential tests of _io (StringIO, BytesIO, the base classes, FileIO, TextIOWrapper and the buffered streams) of CPython 3.15: every program runs with orochi
// and with the CPython 3.15 reference; standard output, standard error and
// exit status must match.

package vm

import "testing"

// TestPy315StringIOTruncate checks the 3.15 conversion of
// StringIO.truncate's argument: the index protocol with the Py_ssize_t
// overflow error, the "negative pos value" message, and the re-check of
// the stream after __index__ ran.
func TestPy315StringIOTruncate(t *testing.T) {
	checkSameAsCPython(t, `
import io
def show(label, f, *args):
    try:
        print(label, repr(f(*args)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
s = io.StringIO('hello world')
show('truncate big', s.truncate, 2**100)
show('truncate float', s.truncate, 1.5)
show('truncate str', s.truncate, 'x')
show('truncate neg', s.truncate, -1)
show('truncate neg big', s.truncate, -2**100)
class Idx:
    def __index__(self): return 3
show('truncate index', s.truncate, Idx())
print('after index', s.getvalue())
class IdxBig:
    def __index__(self): return 2**100
show('truncate index big', s.truncate, IdxBig())
s2 = io.StringIO('hello')
s2.seek(2)
show('truncate none', s2.truncate)
class Closer:
    def __init__(self, f): self.f = f
    def __index__(self):
        self.f.close()
        return 3
s3 = io.StringIO('hello')
show('truncate closing', s3.truncate, Closer(s3))
s4 = io.StringIO('hello')
class Reinit:
    def __init__(self, f): self.f = f
    def __index__(self):
        self.f.__init__('x')
        return 3
show('truncate reinit', s4.truncate, Reinit(s4))
`)
}

// TestPy315BytesIOTruncate checks the PyNumber_AsSsize_t conversion of
// BytesIO.truncate's size in 3.15: the overflow error names the type,
// and the closed/exports checks run again after __index__.
func TestPy315BytesIOTruncate(t *testing.T) {
	checkSameAsCPython(t, `
import io
def show(label, f, *args):
    try:
        print(label, repr(f(*args)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
b = io.BytesIO(b'hello world')
show('truncate big', b.truncate, 2**100)
show('truncate float', b.truncate, 1.5)
show('truncate str', b.truncate, 'x')
show('truncate neg', b.truncate, -1)
class Idx:
    def __index__(self): return 3
show('truncate index', b.truncate, Idx())
print('after index', b.getvalue())
class IdxBig:
    def __index__(self): return 2**100
show('truncate index big', b.truncate, IdxBig())
class Closer:
    def __init__(self, f): self.f = f
    def __index__(self):
        self.f.close()
        return 3
b2 = io.BytesIO(b'hello')
show('truncate closing', b2.truncate, Closer(b2))
`)
}

// TestPy315BytesIOInitExports checks that a re-init of a BytesIO that
// has exports fails before resetting anything in 3.15: the position and
// the contents survive.
func TestPy315BytesIOInitExports(t *testing.T) {
	checkSameAsCPython(t, `
import io
b = io.BytesIO(b'hello')
b.seek(2)
mv = b.getbuffer()
try:
    b.__init__(b'xy')
except BaseException as e:
    print('init EXC', type(e).__name__, str(e))
print('tell', b.tell(), 'getvalue', b.getvalue())
del mv
b.__init__(b'xy')
print('re-init', b.tell(), b.getvalue())
mv2 = b.getbuffer()
try:
    b.__init__()
except BaseException as e:
    print('init empty EXC', type(e).__name__, str(e))
print('tell', b.tell(), 'getvalue', b.getvalue())
`)
}

// TestPy315IOBaseReadlineLimit checks the 3.15 fix of the peek scan of
// IOBase.readline: with a limit, a readline that takes several reads
// returns at most limit bytes.
func TestPy315IOBaseReadlineLimit(t *testing.T) {
	checkSameAsCPython(t, `
import io
class R(io.RawIOBase):
    def __init__(self):
        self.data = b'abcdefgh\nx'
        self.pos = 0
    def peek(self, n=1):
        return self.data[self.pos:self.pos+2]
    def read(self, n=-1):
        if self.pos >= len(self.data): return b''
        r = self.data[self.pos:self.pos+n]
        self.pos += len(r)
        return r
    def readable(self): return True
print('readline(5):', R().readline(5))
print('readline(4):', R().readline(4))
print('readline(8):', R().readline(8))
print('readline(-1):', R().readline(-1))
print('readline(100):', R().readline(100))
print('readline(0):', R().readline(0))
`)
}

// TestPy315FileIOMode checks that FileIO.mode of a file opened 'w+' is
// 'wb+' in 3.15 (was 'rb+'), that readall of a write-only file is the
// unsupported operation, and readall's argument errors.
func TestPy315FileIOMode(t *testing.T) {
	checkSameAsCPython(t, `
import io, os, tempfile
def show(label, f, *args, **kw):
    try:
        print(label, repr(f(*args, **kw)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
d = tempfile.mkdtemp()
for mode in ['w', 'a', 'w+', 'a+', 'x', 'x+', 'wb', 'wb+', 'ab+']:
    p = os.path.join(d, 'f' + mode.replace('+', 'p'))
    f = io.FileIO(p, mode)
    print(mode, '->', repr(f.mode))
    f.close()
p = os.path.join(d, 'rf')
w = open(p, 'wb')
w.write(b'hello')
w.close()
for mode in ['r', 'r+', 'rb', 'rb+']:
    f = io.FileIO(p, mode)
    print(mode, '->', repr(f.mode))
    f.close()
f = io.FileIO(os.path.join(d, 'wf'), 'w')
show('readall on w', f.readall)
show('read on w', f.read)
show('read(5) on w', f.read, 5)
show('readall(1)', f.readall, 1)
show('readall kw', f.readall, x=1)
print('sig', io.FileIO.readall.__text_signature__)
f.close()
f = io.FileIO(p, 'r')
show('readall on r', f.readall)
show('readall again', f.readall)
f.close()
`)
}

// TestPy315TextIOWrapperState checks the 3.15 state edges of
// TextIOWrapper: closed of an uninitialized object is True, the delete
// error of _CHUNK_SIZE names the attribute, and buffer is a getset that
// is None once detached.
func TestPy315TextIOWrapperState(t *testing.T) {
	checkSameAsCPython(t, `
import io
def show(label, f, *args):
    try:
        print(label, repr(f(*args)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
u = io.TextIOWrapper.__new__(io.TextIOWrapper)
show('uninit closed', lambda: u.closed)
show('uninit buffer', lambda: u.buffer)
show('uninit read', lambda: u.read())
show('uninit write', lambda: u.write('x'))
t = io.TextIOWrapper(io.BytesIO(b'x'))
print('chunk', t._CHUNK_SIZE)
t._CHUNK_SIZE = 512
print('chunk2', t._CHUNK_SIZE)
show('del chunk', lambda: t.__delattr__('_CHUNK_SIZE'))
print('chunk3', t._CHUNK_SIZE)
show('chunk zero', lambda: setattr(t, '_CHUNK_SIZE', 0))
show('chunk neg', lambda: setattr(t, '_CHUNK_SIZE', -1))
show('chunk str', lambda: setattr(t, '_CHUNK_SIZE', 'x'))
print('buffer type', type(type(t).buffer).__name__)
buf = t.detach()
print('after detach buffer', t.buffer)
show('closed after detach', lambda: t.closed)
show('fileno after detach', t.fileno)
show('detach again', t.detach)
print(type(buf).__name__)
`)
}

// TestPy315BufferedClosedError checks that write/flush of a buffered
// stream propagate an error raised by the raw stream's closed property
// in 3.15, rather than replacing it with a closed-file ValueError.
func TestPy315BufferedClosedError(t *testing.T) {
	checkSameAsCPython(t, `
import io
class WeirdRaw(io.RawIOBase):
    @property
    def closed(self):
        raise RuntimeError('closed exploded')
    def writable(self): return True
    def write(self, b): return len(b)
w = io.BufferedWriter(WeirdRaw())
for label, f, args in [
    ('write', w.write, (b'x',)),
    ('flush', w.flush, ()),
    ('close', w.close, ()),
]:
    try:
        print(label, repr(f(*args)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
class Raw2(io.RawIOBase):
    def writable(self): return True
    def write(self, b): return len(b)
w2 = io.BufferedWriter(Raw2())
w2.write(b'x')
print('normal write flush', w2.flush())
w2.close()
print('normal close ok')
`)
}

// --- item 4: the hash modules ---
