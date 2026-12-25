//go:build darwin || linux

package vm

// Differential tests of bufferedio.go: each program runs with orochi and
// with CPython 3.15 (bufferedCheckProgram), which must print the same. The
// raw streams are instances of Raw (bufferedPrelude), a Python class that
// records the calls the buffered object makes in its log, and FileIO over
// temporary files. TestBufferedLockContention, which needs a second
// thread, drives the objects from Go.
//
// CPython finalizes a buffered object when its last reference goes (it
// closes it, which flushes it and closes its raw stream), and orochi does
// not (see bufferedio.go's header). So the programs keep every buffered
// object whose raw stream they look at again, and leave none whose close
// would fail (CPython would print "Exception ignored" at exit).
//
// Left out: read(2**40) and the like, which orochi fails with MemoryError
// past its allocation bound (allocTooLarge) where CPython on a 64-bit
// platform allocates lazily and succeeds; non-blocking FileIO (os.pipe and
// os.set_blocking), where BlockingIOError gets FileIO's errno (EAGAIN).

import (
	"strings"
	"testing"
	"time"
)

// bufferedPrelude defines show(label, f), which prints repr(f()), or the
// type and message of the exception f raises with its cause or context,
// with the addresses masked; Raw and RawAll, raw streams over bytes that
// log the calls made on them; and log(raw), which prints and clears the log.
const bufferedPrelude = `import _io

def mask(s):
    out = []
    i = 0
    while True:
        j = s.find(' at 0x', i)
        if j < 0:
            out.append(s[i:])
            return ''.join(out)
        k = j + 6
        while k < len(s) and s[k] in '0123456789abcdef':
            k += 1
        out.append(s[i:j] + ' at 0x?')
        i = k

def fmt_exc(e):
    s = type(e).__name__ + ': ' + mask(str(e))
    if e.__cause__ is not None:
        s += ' [cause ' + fmt_exc(e.__cause__) + ']'
    elif e.__context__ is not None and not e.__suppress_context__:
        s += ' [context ' + fmt_exc(e.__context__) + ']'
    return s

def show(label, f):
    try:
        r = mask(repr(f()))
    except Exception as e:
        r = fmt_exc(e)
    print(label, '->', r)

class Raw:
    """A raw stream over the bytes data at the position pos. fails maps a
    method to the exceptions its next calls raise, results to the value
    its next call returns instead; chunk and wchunk bound the bytes of one
    readinto or read and of one write; block makes readinto, read and
    write return None."""
    def __init__(self, data=b'', **kw):
        self.data = data
        self.pos = 0
        self.log = []
        self.closed = False
        self.chunk = None
        self.wchunk = None
        self.block = False
        self.fails = {}
        self.results = {}
        for k in kw:
            setattr(self, k, kw[k])
    def _hook(self, what):
        if what in self.fails:
            e = self.fails[what].pop(0)
            if not self.fails[what]:
                del self.fails[what]
            self.log.append(what + ' raises ' + type(e).__name__)
            raise e
        if what in self.results:
            self.log.append(what + ' returns ' + mask(repr(self.results[what])))
            return True
        return False
    def readable(self):
        return True
    def writable(self):
        return True
    def seekable(self):
        return True
    def isatty(self):
        return False
    def fileno(self):
        return 99
    def flush(self):
        if self._hook('flush'):
            return self.results.pop('flush')
        self.log.append('flush')
    def close(self):
        if self._hook('close'):
            return self.results.pop('close')
        self.log.append('close')
        self.closed = True
    def tell(self):
        if self._hook('tell'):
            return self.results.pop('tell')
        self.log.append('tell %d' % self.pos)
        return self.pos
    def seek(self, pos, whence=0):
        if self._hook('seek'):
            return self.results.pop('seek')
        if whence == 0:
            self.pos = pos
        elif whence == 1:
            self.pos += pos
        elif whence == 2:
            self.pos = len(self.data) + pos
        else:
            raise ValueError('whence %d' % whence)
        self.log.append('seek %d %d -> %d' % (pos, whence, self.pos))
        return self.pos
    def truncate(self, pos=None):
        if self._hook('truncate'):
            return self.results.pop('truncate')
        if pos is None:
            pos = self.pos
        if pos > len(self.data):
            self.data = self.data + bytes(pos - len(self.data))
        else:
            self.data = self.data[:pos]
        self.log.append('truncate %d' % pos)
        return pos
    def readinto(self, b):
        if self._hook('readinto'):
            return self.results.pop('readinto')
        if self.block:
            self.log.append('readinto %d blocks' % len(b))
            return None
        n = len(b)
        if self.chunk is not None:
            n = min(n, self.chunk)
        d = self.data[self.pos:self.pos + n]
        b[:len(d)] = d
        self.pos += len(d)
        self.log.append('readinto %d -> %d' % (len(b), len(d)))
        return len(d)
    def read(self, n=-1):
        if self._hook('read'):
            return self.results.pop('read')
        if self.block:
            self.log.append('read blocks')
            return None
        end = len(self.data) if n < 0 else self.pos + n
        if self.chunk is not None:
            end = min(end, self.pos + self.chunk)
        d = self.data[self.pos:end]
        self.pos += len(d)
        self.log.append('read %d -> %d' % (n, len(d)))
        return d
    def write(self, b):
        if self._hook('write'):
            return self.results.pop('write')
        if self.block:
            self.log.append('write %d blocks' % len(b))
            return None
        d = b.tobytes()
        if self.wchunk is not None:
            d = d[:self.wchunk]
        if self.pos > len(self.data):
            self.data = self.data + bytes(self.pos - len(self.data))
        self.data = self.data[:self.pos] + d + self.data[self.pos + len(d):]
        self.pos += len(d)
        self.log.append('write %d -> %r' % (len(b), d))
        return len(d)
    def _dealloc_warn(self, source):
        self.log.append('_dealloc_warn ' + type(source).__name__)

class RawAll(Raw):
    def readall(self):
        if self._hook('readall'):
            return self.results.pop('readall')
        d = self.data[self.pos:]
        self.pos = len(self.data)
        self.log.append('readall -> %d' % len(d))
        return d

def log(raw):
    print('  log:', '; '.join(raw.log))
    raw.log.clear()

keep = []
`

// bufferedCheckProgram runs bufferedPrelude followed by src with orochi
// and with CPython 3.15 (checkSameAsCPython).
func bufferedCheckProgram(t *testing.T, src string) {
	t.Helper()
	checkSameAsCPython(t, bufferedPrelude+src)
}

// TestBufferedReaderRead compares BufferedReader's reads (peek, read,
// read1, readline, readinto, readinto1, iteration) and its positions
// (tell, seek inside and outside the buffer), with the raw calls they
// make.
func TestBufferedReaderRead(t *testing.T) {
	bufferedCheckProgram(t, `
r = Raw(b'abcdefghijklmnopqrstuvwxyz\n0123456789\nXYZ', name='raw-a')
b = _io.BufferedReader(r, 8)
log(r)
show('repr', lambda: b)
show('raw is r', lambda: b.raw is r)
show('name', lambda: b.name)
show('mode', lambda: b.mode)
show('closed', lambda: b.closed)
show('readable', lambda: b.readable())
show('writable', lambda: b.writable())
show('seekable', lambda: b.seekable())
show('isatty', lambda: b.isatty())
show('fileno', lambda: b.fileno())
show('flush', lambda: b.flush())
log(r)
show('peek()', lambda: b.peek())
show('peek(100)', lambda: b.peek(100))
show('read(3)', lambda: b.read(3))
show('tell()', lambda: b.tell())
show('read1(2)', lambda: b.read1(2))
show('read1()', lambda: b.read1())
show('read1(0)', lambda: b.read1(0))
log(r)
show('read1(5)', lambda: b.read1(5))
show('read(0)', lambda: b.read(0))
show('read(20)', lambda: b.read(20))
show('tell()', lambda: b.tell())
log(r)
show('readline()', lambda: b.readline())
show('readline(3)', lambda: b.readline(3))
show('readline(0)', lambda: b.readline(0))
show('readline(None)', lambda: b.readline(None))
show('read(None)', lambda: b.read(None))
show('read()', lambda: b.read())
show('peek() at EOF', lambda: b.peek())
show('read1() at EOF', lambda: b.read1())
show('read(5) at EOF', lambda: b.read(5))
show('readline() at EOF', lambda: b.readline())
show('tell()', lambda: b.tell())
log(r)

# Seeks inside the buffer do not call the raw stream.
show('seek(0)', lambda: b.seek(0))
show('peek(1)', lambda: b.peek(1))
show('seek(5)', lambda: b.seek(5))
show('read(1)', lambda: b.read(1))
show('seek(-2, 1)', lambda: b.seek(-2, 1))
show('read(1)', lambda: b.read(1))
show('seek(3, 1)', lambda: b.seek(3, 1))
show('read(1)', lambda: b.read(1))
show('seek(9, 1)', lambda: b.seek(9, 1))
show('read(1)', lambda: b.read(1))
show('seek(-3, 2)', lambda: b.seek(-3, 2))
show('read()', lambda: b.read())
show('seek(100)', lambda: b.seek(100))
show('read()', lambda: b.read())
show('tell()', lambda: b.tell())
log(r)

# Iteration.
show('seek(0)', lambda: b.seek(0))
show('next', lambda: next(b))
show('list', lambda: list(b))
show('next at EOF', lambda: next(b))
show('seek(27)', lambda: b.seek(27))
show('iter is b', lambda: iter(b) is b)
show('list', lambda: list(b))
log(r)

# readinto and readinto1, through the buffer and straight into the
# caller's buffer.
r2 = Raw(bytes(range(65, 91)) * 2)
b2 = _io.BufferedReader(r2, 4)
ba = bytearray(3)
show('readinto(3)', lambda: b2.readinto(ba))
show('ba', lambda: ba)
log(r2)
ba = bytearray(2)
show('readinto(2) buffered', lambda: b2.readinto(ba))
show('ba', lambda: ba)
ba = bytearray(10)
show('readinto(10)', lambda: b2.readinto(ba))
show('ba', lambda: ba)
log(r2)
ba = bytearray(3)
show('readinto1(3)', lambda: b2.readinto1(ba))
show('ba', lambda: ba)
ba = bytearray(10)
show('readinto1(10) buffered', lambda: b2.readinto1(ba))
show('ba', lambda: ba)
show('readinto1(10)', lambda: b2.readinto1(ba))
show('ba', lambda: ba)
log(r2)
r2.chunk = 3
ba = bytearray(9)
show('readinto(9) chunk 3', lambda: b2.readinto(ba))
show('ba', lambda: ba)
ba = bytearray(9)
show('readinto1(9) chunk 3', lambda: b2.readinto1(ba))
show('ba', lambda: ba)
log(r2)
ba = bytearray(0)
show('readinto(0)', lambda: b2.readinto(ba))
ba = bytearray(40)
show('readinto(40) to EOF', lambda: b2.readinto(ba))
show('ba', lambda: ba)
show('readinto at EOF', lambda: b2.readinto(ba))
show('readinto1 at EOF', lambda: b2.readinto1(ba))
log(r2)

# Block-sized reads: the whole blocks go straight to the result
# (MINUS_LAST_BLOCK), with a buffer size that is a power of 2 and one
# that is not.
for size in (4, 5):
    r3 = Raw(bytes(range(48, 48 + 40)))
    b3 = _io.BufferedReader(r3, size)
    show('size %d read(1)' % size, lambda: b3.read(1))
    show('size %d read(13)' % size, lambda: b3.read(13))
    show('size %d read(3)' % size, lambda: b3.read(3))
    show('size %d tell' % size, lambda: b3.tell())
    show('size %d read(30)' % size, lambda: b3.read(30))
    log(r3)
    keep.append(b3)
keep.extend([b, b2])
`)
}

// TestBufferedReaderReadall compares read() and read(None), which read
// with the raw stream's readall or, without one, its read until EOF.
func TestBufferedReaderReadall(t *testing.T) {
	bufferedCheckProgram(t, `
for cls in (Raw, RawAll):
    print(cls.__name__)
    r = cls(b'0123456789' * 3, chunk=7)
    b = _io.BufferedReader(r, 8)
    show('read()', lambda: b.read())
    show('read() at EOF', lambda: b.read())
    log(r)
    r.pos = 0
    show('seek(0)', lambda: b.seek(0))
    show('read(3)', lambda: b.read(3))
    show('read()', lambda: b.read())
    log(r)
    r.pos = 0
    show('seek(0)', lambda: b.seek(0))
    show('read(3)', lambda: b.read(3))
    r.block = True
    show('read() blocks after buffered bytes', lambda: b.read())
    show('read() blocks', lambda: b.read())
    r.block = False
    log(r)
    r.pos = 0
    show('seek(0)', lambda: b.seek(0))
    show('read(3)', lambda: b.read(3))
    r.results['readall' if cls is RawAll else 'read'] = 'text'
    show('read() of str', lambda: b.read())
    r.results.clear()
    r.fails['readall' if cls is RawAll else 'read'] = [KeyError('k')]
    show('read() raises', lambda: b.read())
    show('tell()', lambda: b.tell())
    log(r)
    keep.append(b)

r = RawAll(b'abc')
b = _io.BufferedReader(r, 8)
r.results['readall'] = None
show('readall None', lambda: b.read())
r.results['readall'] = b''
show('readall empty', lambda: b.read())
r.results['readall'] = bytearray(b'xy')
show('readall bytearray', lambda: b.read())
log(r)
keep.append(b)

class NoRead:
    closed = False
    def readable(self):
        return True
    def readinto(self, b):
        return 0
    def flush(self):
        pass
    def close(self):
        pass
b = _io.BufferedReader(NoRead())
show('read() without read', lambda: b.read())
keep.append(b)
`)
}

// TestBufferedReaderNonBlocking compares the reads of a raw stream whose
// readinto returns None (a non-blocking stream that would block).
func TestBufferedReaderNonBlocking(t *testing.T) {
	bufferedCheckProgram(t, `
r = Raw(b'abcdefghijklmnopqrstuvwxyz', block=True)
b = _io.BufferedReader(r, 8)
show('read(5)', lambda: b.read(5))
show('read(20)', lambda: b.read(20))
show('read1(5)', lambda: b.read1(5))
show('peek()', lambda: b.peek())
show('readline()', lambda: b.readline())
ba = bytearray(4)
show('readinto(4)', lambda: b.readinto(ba))
ba = bytearray(20)
show('readinto(20)', lambda: b.readinto(ba))
show('readinto1(20)', lambda: b.readinto1(ba))
show('next', lambda: next(b))
log(r)
r.block = False
show('peek()', lambda: b.peek())
r.block = True
show('read(5) partly buffered', lambda: b.read(5))
show('read(10) partly buffered', lambda: b.read(10))
ba = bytearray(10)
show('readinto(10) partly buffered', lambda: b.readinto(ba))
show('ba', lambda: ba)
show('readline()', lambda: b.readline())
log(r)
r.block = False
r.chunk = 3
show('read(12)', lambda: b.read(12))
r.chunk = None
show('read(30)', lambda: b.read(30))
log(r)
r.block = False
keep.append(b)
`)
}

// TestBufferedReaderRawErrors compares what reads do when the raw
// stream's readinto, tell or seek fails or returns a bad value, and the
// retries after EINTR (_PyIO_trap_eintr).
func TestBufferedReaderRawErrors(t *testing.T) {
	bufferedCheckProgram(t, `
r = Raw(b'abcdefghijklmnopqrstuvwxyz')
b = _io.BufferedReader(r, 8)
for value in (100, 9, -1, -2, 'x', 2**70, 1.5):
    r.results['readinto'] = value
    show('readinto returns %r: read(3)' % (value,), lambda: b.read(3))
    r.results.clear()

# A length that is a bool (an index) counts. readinto writes the byte it
# counts: a length past what it wrote would show the buffer's bytes that
# no read wrote, which in CPython are what PyMem_Malloc left there.
class RawBool(Raw):
    def readinto(self, b):
        return Raw.readinto(self, b) == 1
rb = RawBool(b'xyz', chunk=1)
bb = _io.BufferedReader(rb, 8)
show('readinto returns True: read(3)', lambda: bb.read(3))
show('readinto returns False: read(3)', lambda: bb.read(3))
log(rb)
r.results['readinto'] = 9
show('readinto returns 9: peek()', lambda: b.peek())
r.results['readinto'] = -1
show('readinto returns -1: read1(4)', lambda: b.read1(4))
r.results['readinto'] = 'x'
show("readinto returns 'x': readline()", lambda: b.readline())
r.results.clear()
log(r)

r.fails['readinto'] = [KeyError('boom')]
show('readinto raises', lambda: b.read(3))
r.fails['readinto'] = [OSError(4, 'Interrupted system call')] * 3
show('readinto interrupted 3 times', lambda: b.read(3))
r.fails['readinto'] = [InterruptedError(4, 'x'), OSError(5, 'Input/output error')]
show('interrupted, then EIO', lambda: b.read(10))
r.fails['readinto'] = [OSError(2**32 + 4, 'errno truncated to EINTR')]
show('errno 2**32+4', lambda: b.read(10))
r.fails['readinto'] = [OSError('one argument')]
show('OSError without errno', lambda: b.read(10))
r.fails['readinto'] = [OSError('a', 'b')]
show('OSError with a str errno', lambda: b.read(10))
r.fails['readinto'] = [OSError(4.0, 'b')]
show('OSError with a float errno', lambda: b.read(10))
class Four:
    def __index__(self):
        return 4
r.fails['readinto'] = [OSError(Four(), 'b')]
show('OSError with an __index__ errno', lambda: b.read(10))
r.fails['readinto'] = [BlockingIOError(11, 'would block', 3)]
show('BlockingIOError', lambda: b.read(10))
log(r)

for value in (-5, 'x', 2**70, None, 3.5):
    r.results['tell'] = value
    show('tell returns %r: tell()' % (value,), lambda: b.tell())
    r.results.clear()
r.fails['tell'] = [ValueError('no tell')]
show('tell raises', lambda: b.tell())
for value in (-1, 'x', None):
    r.results['seek'] = value
    show('seek returns %r: seek(30)' % (value,), lambda: b.seek(30))
    r.results.clear()
r.fails['seek'] = [OSError(4, 'seek interrupted')]
show('seek interrupted', lambda: b.seek(30))
show('tell()', lambda: b.tell())
log(r)

# _buffered_init clears the error of the first tell, and abs_pos stays
# unknown.
r = Raw(b'0123456789')
r.fails['tell'] = [ValueError('no tell')]
b = _io.BufferedReader(r, 4)
log(r)
show('read(2)', lambda: b.read(2))
show('tell()', lambda: b.tell())
log(r)
r.results['tell'] = 0
show('tell() with a raw position before the buffer', lambda: b.tell())
show('seek(1)', lambda: b.seek(1))
log(r)
keep.append(b)
`)
}

// TestBufferedWriter compares BufferedWriter's writes, flushes, seeks and
// truncations, with the raw calls they make: short writes, writes larger
// than the buffer, and raw streams that would block (BlockingIOError).
func TestBufferedWriter(t *testing.T) {
	bufferedCheckProgram(t, `
w = Raw(name='raw-w', mode='wb')
b = _io.BufferedWriter(w, 8)
log(w)
show('repr', lambda: b)
show('mode', lambda: b.mode)
show('readable', lambda: b.readable())
show('writable', lambda: b.writable())
show('write(abc)', lambda: b.write(b'abc'))
show('tell', lambda: b.tell())
log(w)
show('write(defgh)', lambda: b.write(b'defgh'))
log(w)
show('write(ij)', lambda: b.write(b'ij'))
show('write(empty)', lambda: b.write(b''))
show('flush', lambda: b.flush())
show('flush again', lambda: b.flush())
log(w)
show('write 20 bytes', lambda: b.write(b'0123456789' * 2))
show('tell', lambda: b.tell())
log(w)
show('write 11 bytes', lambda: b.write(b'ABCDEFGHIJK'))
log(w)
show('write(bytearray)', lambda: b.write(bytearray(b'ba')))
show('flush', lambda: b.flush())
log(w)
show('data', lambda: w.data)

# Seeks flush the buffer; relative seeks count the buffered bytes.
show('write(xy)', lambda: b.write(b'xy'))
show('seek(2)', lambda: b.seek(2))
show('write(Q)', lambda: b.write(b'Q'))
show('seek(1, 1)', lambda: b.seek(1, 1))
show('write(RS)', lambda: b.write(b'RS'))
show('seek(-1, 2)', lambda: b.seek(-1, 2))
show('tell', lambda: b.tell())
show('write(z)', lambda: b.write(b'z'))
show('seek(0, 2)', lambda: b.seek(0, 2))
log(w)
show('data', lambda: w.data)
show('write(tail)', lambda: b.write(b'tail'))
show('truncate(3)', lambda: b.truncate(3))
show('tell', lambda: b.tell())
show('write(more)', lambda: b.write(b'more'))
show('truncate()', lambda: b.truncate())
show('truncate(None)', lambda: b.truncate(None))
log(w)
show('data', lambda: w.data)

# Short writes.
w2 = Raw(wchunk=3)
b2 = _io.BufferedWriter(w2, 8)
show('write(abcdefg)', lambda: b2.write(b'abcdefg'))
show('flush', lambda: b2.flush())
show('write 20 bytes', lambda: b2.write(b'0123456789' * 2))
show('flush', lambda: b2.flush())
log(w2)
show('data', lambda: w2.data)

# The raw stream would block.
w3 = Raw()
b3 = _io.BufferedWriter(w3, 8)
show('write(abcde)', lambda: b3.write(b'abcde'))
w3.block = True
def blocked(label, f):
    try:
        r = f()
    except BlockingIOError as e:
        print(label, '->', fmt_exc(e), e.errno, repr(e.strerror), e.characters_written, e.args)
    else:
        print(label, '->', repr(r))
blocked('write(fghij) blocks', lambda: b3.write(b'fghij'))
blocked('write(k) after', lambda: b3.write(b'k'))
blocked('flush blocks', lambda: b3.flush())
blocked('write 20 bytes', lambda: b3.write(b'0123456789' * 2))
log(w3)
w3.block = False
show('flush', lambda: b3.flush())
log(w3)
show('data', lambda: w3.data)
w3.block = True
blocked('write 20 bytes, empty buffer', lambda: b3.write(b'0123456789' * 2))
blocked('write 8 bytes', lambda: b3.write(b'ABCDEFGH'))
log(w3)
w3.block = False
show('flush', lambda: b3.flush())
log(w3)
show('data', lambda: w3.data)
show('write 8 bytes', lambda: b3.write(b'abcdefgh'))
w3.results['write'] = None
blocked('write 9 bytes, a write returns None', lambda: b3.write(b'ABCDEFGHI'))
log(w3)
w3.fails['write'] = [BlockingIOError(11, 'raw would block', 2)]
blocked('write 9 bytes, a write raises BlockingIOError', lambda: b3.write(b'123456789'))
log(w3)
show('flush', lambda: b3.flush())
log(w3)
show('data', lambda: w3.data)

# The raw stream fails or returns bad values.
w4 = Raw()
b4 = _io.BufferedWriter(w4, 4)
for value in (5, -1, 'x', 2**70, 1.5):
    show('write(ab)', lambda: b4.write(b'ab'))
    w4.results['write'] = value
    show('write returns %r: flush' % (value,), lambda: b4.flush())
    w4.results.clear()
    show('flush', lambda: b4.flush())
    log(w4)
w4.fails['write'] = [OSError(4, 'x'), InterruptedError(4, 'y')]
show('write(abcdef) interrupted twice', lambda: b4.write(b'abcdef'))
w4.fails['write'] = [OSError(5, 'Input/output error')]
show('write(cd) fails', lambda: b4.write(b'cd'))
show('write(efgh) fails', lambda: b4.write(b'efgh'))
show('flush', lambda: b4.flush())
w4.fails['seek'] = [ValueError('no seek')]
show('write(xy)', lambda: b4.write(b'xy'))
show('seek(0) fails', lambda: b4.seek(0))
show('flush', lambda: b4.flush())
log(w4)
show('data', lambda: w4.data)

# Closing flushes and closes the raw stream once.
show('write(last)', lambda: b4.write(b'last'))
show('write(!)', lambda: b4.write(b'!'))
show('close', lambda: b4.close())
show('closed', lambda: b4.closed)
show('close again', lambda: b4.close())
log(w4)
show('data', lambda: w4.data)
w5 = Raw()
b5 = _io.BufferedWriter(w5, 4)
show('write(ab)', lambda: b5.write(b'ab'))
w5.fails['write'] = [OSError(5, 'flush fails')]
w5.fails['close'] = [ValueError('close fails')]
show('close, flush and close fail', lambda: b5.close())
show('closed', lambda: b5.closed)
w5.fails['close'] = [ValueError('close fails again')]
show('close fails', lambda: b5.close())
log(w5)
w5.closed = True
w6 = Raw()
b6 = _io.BufferedWriter(w6, 4)
show('write(ab)', lambda: b6.write(b'ab'))
w6.fails['write'] = [OSError(5, 'flush fails')]
show('close, flush fails', lambda: b6.close())
show('closed', lambda: b6.closed)
log(w6)
keep.extend([b, b2, b3, b4, b5, b6])
`)
}

// TestBufferedRandom compares BufferedRandom's reads and writes on the
// same buffer: writes after reads, reads after writes, seeks, peeks and
// truncations, with the raw calls they make.
func TestBufferedRandom(t *testing.T) {
	bufferedCheckProgram(t, `
r = Raw(b'0123456789abcdefghijklmnopqrstuvwxyz', name=3)
b = _io.BufferedRandom(r, 8)
log(r)
show('repr', lambda: b)
show('readable', lambda: b.readable())
show('writable', lambda: b.writable())
show('read(2)', lambda: b.read(2))
show('write(XY)', lambda: b.write(b'XY'))
show('tell', lambda: b.tell())
show('read(3)', lambda: b.read(3))
show('tell', lambda: b.tell())
log(r)
show('data', lambda: r.data)
show('seek(1, 1)', lambda: b.seek(1, 1))
show('peek(1)', lambda: b.peek(1))
show('write 9 bytes', lambda: b.write(b'ABCDEFGHI'))
show('tell', lambda: b.tell())
log(r)
show('data', lambda: r.data)
show('seek(-3, 2)', lambda: b.seek(-3, 2))
show('readline()', lambda: b.readline())
show('write(!)', lambda: b.write(b'!'))
show('flush', lambda: b.flush())
log(r)
show('data', lambda: r.data)
show('seek(4)', lambda: b.seek(4))
show('write(w)', lambda: b.write(b'w'))
show('read1(3)', lambda: b.read1(3))
show('write(v)', lambda: b.write(b'v'))
show('peek()', lambda: b.peek())
show('write(u)', lambda: b.write(b'u'))
ba = bytearray(3)
show('readinto(3)', lambda: b.readinto(ba))
show('ba', lambda: ba)
show('write(t)', lambda: b.write(b't'))
show('readline()', lambda: b.readline())
show('write(s)', lambda: b.write(b's'))
show('read()', lambda: b.read())
show('tell', lambda: b.tell())
log(r)
show('data', lambda: r.data)
show('seek(10)', lambda: b.seek(10))
show('write(ab)', lambda: b.write(b'ab'))
show('truncate()', lambda: b.truncate())
show('tell', lambda: b.tell())
show('read()', lambda: b.read())
show('seek(0)', lambda: b.seek(0))
show('read(4)', lambda: b.read(4))
show('truncate(20)', lambda: b.truncate(20))
show('tell', lambda: b.tell())
show('read()', lambda: b.read())
log(r)
show('data', lambda: r.data)
show('seek(0)', lambda: b.seek(0))
show('list', lambda: list(b))
show('seek(2)', lambda: b.seek(2))
show('write 20 bytes', lambda: b.write(b'#' * 20))
show('tell', lambda: b.tell())
show('seek(0)', lambda: b.seek(0))
show('read()', lambda: b.read())
log(r)
show('close', lambda: b.close())
log(r)
show('data', lambda: r.data)

# The raw position the read buffer leaves is put back before a write
# that does not fit (issue #6629).
r = Raw(b'abcdefghijklmnop')
b = _io.BufferedRandom(r, 4)
show('read(1)', lambda: b.read(1))
show('write 6 bytes', lambda: b.write(b'012345'))
show('tell', lambda: b.tell())
show('read(2)', lambda: b.read(2))
log(r)
show('data', lambda: r.data)
r.block = True
show('read(10) blocks', lambda: b.read(10))
show('write 6 bytes blocks', lambda: b.write(b'ABCDEF'))
r.block = False
show('flush', lambda: b.flush())
log(r)
show('data', lambda: r.data)
keep.append(b)
`)
}

// TestBufferedRWPair compares BufferedRWPair, which forwards to a reader
// and a writer.
func TestBufferedRWPair(t *testing.T) {
	bufferedCheckProgram(t, `
rr = Raw(b'hello\nworld\n')
ww = Raw()
p = _io.BufferedRWPair(rr, ww, 4)
log(rr)
log(ww)
show('repr', lambda: mask(repr(p)).split(' object')[0])
show('read(3)', lambda: p.read(3))
show('peek()', lambda: p.peek())
show('peek(1)', lambda: p.peek(1))
show('read1(10)', lambda: p.read1(10))
ba = bytearray(3)
show('readinto(3)', lambda: p.readinto(ba))
show('ba', lambda: ba)
show('readinto1(3)', lambda: p.readinto1(ba))
show('ba', lambda: ba)
show('read()', lambda: p.read())
show('read(1, 2)', lambda: p.read(1, 2))
show('read(size=1)', lambda: p.read(size=1))
show('peek(1, 2)', lambda: p.peek(1, 2))
show('readinto()', lambda: p.readinto())
show('write(abc)', lambda: p.write(b'abc'))
show('write(b=1)', lambda: p.write(b=1))
show('write()', lambda: p.write())
show('flush', lambda: p.flush())
show('flush(1)', lambda: p.flush(1))
show('readable', lambda: p.readable())
show('writable', lambda: p.writable())
show('seekable', lambda: p.seekable())
show('isatty', lambda: p.isatty())
rr.isatty = lambda: 'reader isatty'
show('isatty of the reader', lambda: p.isatty())
ww.isatty = lambda: 'writer isatty'
show('isatty of the writer', lambda: p.isatty())
ww.isatty = lambda: 1 / 0
show('isatty of the writer fails', lambda: p.isatty())
del rr.isatty, ww.isatty
show('closed', lambda: p.closed)
show('detach', lambda: p.detach())
log(rr)
log(ww)
show('data', lambda: ww.data)
ww.fails['close'] = [ValueError('writer close fails')]
show('close, writer fails', lambda: p.close())
ww.fails['close'] = [ValueError('writer close fails')]
rr.fails['close'] = [KeyError('reader close fails')]
show('close, both fail', lambda: p.close())
show('close', lambda: p.close())
show('closed', lambda: p.closed)
show('read closed', lambda: p.read())
show('write closed', lambda: p.write(b'x'))
log(rr)
log(ww)

show('2 arguments and buffer_size', lambda: _io.BufferedRWPair(Raw(), Raw(), buffer_size=3))
show('1 argument', lambda: _io.BufferedRWPair(Raw()))
show('4 arguments', lambda: _io.BufferedRWPair(Raw(), Raw(), 1, 2))
show('buffer_size 0', lambda: _io.BufferedRWPair(Raw(), Raw(), 0))
show("buffer_size 'x'", lambda: _io.BufferedRWPair(Raw(), Raw(), 'x'))
class NotReadable(Raw):
    def readable(self):
        return False
class NotWritable(Raw):
    def writable(self):
        return False
show('reader not readable', lambda: _io.BufferedRWPair(NotReadable(), Raw()))
show('writer not writable', lambda: _io.BufferedRWPair(Raw(), NotWritable()))
show('reader without readable', lambda: _io.BufferedRWPair(object(), Raw()))

u = _io.BufferedRWPair.__new__(_io.BufferedRWPair)
show('uninitialized read', lambda: u.read())
show('uninitialized write', lambda: u.write(b''))
show('uninitialized flush', lambda: u.flush())
show('uninitialized closed', lambda: u.closed)
show('uninitialized close', lambda: u.close())

class Pair(_io.BufferedRWPair):
    pass
show('subclass with keywords', lambda: Pair(Raw(), Raw(), buffer_size=3))
class Pair2(_io.BufferedRWPair):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
show('subclass __init__ with keywords', lambda: Pair2(Raw(), Raw(), buffer_size=3))
p2 = Pair(Raw(b'xyz'), Raw(), 2)
show('subclass read', lambda: p2.read())
keep.extend([p, u, p2])
`)
}

// TestBufferedIOBase compares _io._BufferedIOBase: its methods that raise
// UnsupportedOperation, and readinto and readinto1, which call read and
// read1.
func TestBufferedIOBase(t *testing.T) {
	bufferedCheckProgram(t, `
B = _io._BufferedIOBase
show('bases', lambda: B.__bases__)
show('mro', lambda: B.__mro__)
for name in ('BufferedReader', 'BufferedWriter', 'BufferedRandom', 'BufferedRWPair'):
    show(name + ' bases', lambda: getattr(_io, name).__bases__)
o = B()
show('detach()', lambda: o.detach())
show('detach(1)', lambda: o.detach(1))
show('detach(x=1)', lambda: o.detach(x=1))
show('read()', lambda: o.read())
show('read(5)', lambda: o.read(5))
show('read(None)', lambda: o.read(None))
show("read('x')", lambda: o.read('x'))
show('read(2**40)', lambda: o.read(2**40))
show('read(1, 2)', lambda: o.read(1, 2))
show('read(size=1)', lambda: o.read(size=1))
show('read1()', lambda: o.read1())
show('read1(5)', lambda: o.read1(5))
show('read1(1.5)', lambda: o.read1(1.5))
show('write()', lambda: o.write())
show('write(1)', lambda: o.write(1))
show('write(1, 2)', lambda: o.write(1, 2))
show('write(b=1)', lambda: o.write(b=1))
ba = bytearray(4)
show('readinto(4)', lambda: o.readinto(ba))
show("readinto(b'x')", lambda: o.readinto(b'x'))
show('readinto()', lambda: o.readinto())
show('readinto1(4)', lambda: o.readinto1(ba))
show('readinto1(1)', lambda: o.readinto1(1))
show('UnsupportedOperation', lambda: issubclass(_io.UnsupportedOperation, (OSError, ValueError)))
try:
    o.read()
except _io.UnsupportedOperation as e:
    print('caught', type(e).__module__, type(e).__name__, e.args)

class Reader(B):
    def __init__(self, results):
        self.results = results
        self.calls = []
    def read(self, n=-1):
        self.calls.append(('read', n))
        return self.results.pop(0)
    def read1(self, n=-1):
        self.calls.append(('read1', n))
        return self.results.pop(0)
o = Reader([b'abc', b'abcdef', 'str', b'', bytearray(b'x'), b'wxyz', b'12345', None])
ba = bytearray(5)
show('readinto, 3 bytes', lambda: o.readinto(ba))
show('ba', lambda: ba)
show('readinto, 6 bytes', lambda: o.readinto(ba))
show('readinto, str', lambda: o.readinto(ba))
show('readinto, empty', lambda: o.readinto(ba))
show('readinto, bytearray', lambda: o.readinto(ba))
show('readinto1, 4 bytes', lambda: o.readinto1(ba))
show('ba', lambda: ba)
show('readinto1, 5 bytes', lambda: o.readinto1(ba))
show('ba', lambda: ba)
show('readinto1, None', lambda: o.readinto1(ba))
show('calls', lambda: o.calls)
show('detach', lambda: o.detach())
`)
}

// TestBufferedArguments compares the argument errors of the methods and
// constructors, the members raw and _finalizing, __sizeof__,
// __getstate__, and the documentation of the types and their methods.
func TestBufferedArguments(t *testing.T) {
	bufferedCheckProgram(t, `
r = Raw(b'abcdef')
b = _io.BufferedReader(r)
show('read(-2)', lambda: b.read(-2))
show("read('1')", lambda: b.read('1'))
show('read(1.5)', lambda: b.read(1.5))
show('read(1, 2)', lambda: b.read(1, 2))
show('read(size=1)', lambda: b.read(size=1))
show('read(2**63)', lambda: b.read(2**63))
show('read(2**63 - 1)', lambda: b.read(2**63 - 1))
show('read(2**62)', lambda: b.read(2**62))
show('read1(None)', lambda: b.read1(None))
show("read1('1')", lambda: b.read1('1'))
show('read1(2**63)', lambda: b.read1(2**63))
show('read1(2**63 - 1)', lambda: b.read1(2**63 - 1))
show('read1(1, 2)', lambda: b.read1(1, 2))
show('read1(-5)', lambda: b.read1(-5))
show('peek(None)', lambda: b.peek(None))
show('peek(-1)', lambda: b.peek(-1))
show('peek(1, 2)', lambda: b.peek(1, 2))
show("readline('x')", lambda: b.readline('x'))
show('readline(1, 2)', lambda: b.readline(1, 2))
show('readline(size=1)', lambda: b.readline(size=1))
show('seek()', lambda: b.seek())
show("seek('a')", lambda: b.seek('a'))
show('seek(1.5)', lambda: b.seek(1.5))
show('seek(2**70)', lambda: b.seek(2**70))
show('seek(0, 5)', lambda: b.seek(0, 5))
show('seek(0, -1)', lambda: b.seek(0, -1))
show('seek(0, 3)', lambda: b.seek(0, 3))
show('seek(0, 4)', lambda: b.seek(0, 4))
show('seek(0, 2**40)', lambda: b.seek(0, 2**40))
show('seek(0, 1.5)', lambda: b.seek(0, 1.5))
show('seek(0, 0, 0)', lambda: b.seek(0, 0, 0))
show('seek(target=0)', lambda: b.seek(target=0))
show('truncate()', lambda: b.truncate())
show('truncate(1, 2)', lambda: b.truncate(1, 2))
show('truncate(pos=1)', lambda: b.truncate(pos=1))
show("readinto(b'ab')", lambda: b.readinto(b'ab'))
show('readinto(1)', lambda: b.readinto(1))
show('readinto()', lambda: b.readinto())
show('readinto1(None)', lambda: b.readinto1(None))
show('write(x)', lambda: b.write(b'x'))
show('_dealloc_warn()', lambda: b._dealloc_warn())
show('_dealloc_warn(1)', lambda: b._dealloc_warn(1))
show('detach(1)', lambda: b.detach(1))
show('tell(1)', lambda: b.tell(1))
show('flush(1)', lambda: b.flush(1))
show('__sizeof__()', lambda: b.__sizeof__())
show('__getstate__()', lambda: b.__getstate__())
show('raw = 1', lambda: setattr(b, 'raw', 1))
show('del raw', lambda: delattr(b, 'raw'))
show('_finalizing', lambda: b._finalizing)
show('_finalizing = 1', lambda: setattr(b, '_finalizing', 1))
show('del _finalizing', lambda: delattr(b, '_finalizing'))
show('_finalizing = True', lambda: setattr(b, '_finalizing', True))
show('_finalizing', lambda: b._finalizing)
b._finalizing = False
show('attribute', lambda: setattr(b, 'x', 1))
show('__dict__', lambda: b.__dict__)
log(r)
keep.append(b)

w = Raw()
bw = _io.BufferedWriter(w, 16)
show('write()', lambda: bw.write())
show('write(1, 2)', lambda: bw.write(1, 2))
show("write('abc')", lambda: bw.write('abc'))
show('write(1)', lambda: bw.write(1))
show('write(None)', lambda: bw.write(None))
show('truncate(pos=1)', lambda: bw.truncate(pos=1))
show("truncate('x')", lambda: bw.truncate('x'))
show('__sizeof__()', lambda: bw.__sizeof__())
show('__getstate__()', lambda: bw.__getstate__())
show('read', lambda: bw.read(1))
show('read1', lambda: bw.read1(1))
show('peek', lambda: getattr(bw, 'peek'))
show('readinto', lambda: bw.readinto(bytearray(1)))
log(w)
keep.append(bw)

class Sub(_io.BufferedReader):
    pass
s = Sub(Raw(), 100)
show('subclass __sizeof__()', lambda: s.__sizeof__())
show('subclass __getstate__()', lambda: s.__getstate__())
s.close()
show('closed __sizeof__()', lambda: s.__sizeof__())
keep.append(s)
show('uninitialized __sizeof__()', lambda: _io.BufferedReader.__new__(_io.BufferedReader).__sizeof__())

for cls in (_io.BufferedReader, _io.BufferedWriter, _io.BufferedRandom):
    n = cls.__name__
    show(n + '()', lambda: cls())
    show(n + '(raw, 0)', lambda: cls(Raw(), 0))
    show(n + '(raw, -1)', lambda: cls(Raw(), -1))
    show(n + "(raw, '1')", lambda: cls(Raw(), '1'))
    show(n + '(raw, 1.0)', lambda: cls(Raw(), 1.0))
    show(n + '(raw, 1, 2)', lambda: cls(Raw(), 1, 2))
    show(n + '(raw, x=1)', lambda: cls(Raw(), x=1))
    show(n + '(raw, raw=1)', lambda: cls(Raw(), raw=1))
    show(n + '(raw=raw, buffer_size=3)', lambda: cls(raw=Raw(), buffer_size=3))
    show(n + '(buffer_size=3)', lambda: cls(buffer_size=3))
    show(n + '(raw, 2**62)', lambda: cls(Raw(), 2**62))
    show(n + '(raw, 2**63)', lambda: cls(Raw(), 2**63))
    show(n + '(object())', lambda: cls(object()))
    show(n + '(raw, None)', lambda: cls(Raw(), None))

class Never(Raw):
    def readable(self):
        return False
    def writable(self):
        return False
    def seekable(self):
        return False
show('BufferedReader(not readable)', lambda: _io.BufferedReader(Never()))
show('BufferedWriter(not writable)', lambda: _io.BufferedWriter(Never()))
show('BufferedRandom(not seekable)', lambda: _io.BufferedRandom(Never()))
class Odd(Raw):
    def readable(self):
        return 'yes'
    def seekable(self):
        return 0
show('BufferedReader(readable returns a str)', lambda: _io.BufferedReader(Odd()))
show('BufferedRandom(seekable returns 0)', lambda: _io.BufferedRandom(Odd()))
class Bad(Raw):
    def readable(self):
        raise KeyError('readable')
show('BufferedReader(readable raises)', lambda: _io.BufferedReader(Bad()))

# __init__ again replaces the raw stream and the buffer.
r1 = Raw(b'first')
r2 = Raw(b'second')
b = _io.BufferedReader(r1, 4)
show('read(2)', lambda: b.read(2))
show('__init__(r2)', lambda: b.__init__(r2, 3))
show('raw is r2', lambda: b.raw is r2)
show('read()', lambda: b.read())
show('__init__(0)', lambda: b.__init__(r1, 0))
show('read() after a failed __init__', lambda: b.read())
show('repr after a failed __init__', lambda: b)
keep.append(b)

def descr(cls):
    print(cls.__name__, repr(cls.__doc__), repr(cls.__text_signature__))
    for name in sorted(cls.__dict__):
        v = cls.__dict__[name]
        kind = type(v).__name__
        if kind in ('method_descriptor', 'getset_descriptor', 'member_descriptor'):
            print(' ', name, kind, repr(v.__doc__), repr(getattr(v, '__text_signature__', None)))
        elif kind == 'wrapper_descriptor':
            print(' ', name, kind)
for cls in (_io._BufferedIOBase, _io.BufferedReader, _io.BufferedWriter, _io.BufferedRWPair, _io.BufferedRandom):
    descr(cls)
    print(' ', cls.__module__, cls.__qualname__, cls.__flags__ & (1 << 8 | 1 << 10 | 1 << 14))
`)
}

// TestBufferedStates compares what each method does on a buffered object
// that is closed, detached or not initialized, the reprs, the reentrant
// calls, and close's call of the raw stream's _dealloc_warn when the
// object is finalizing.
func TestBufferedStates(t *testing.T) {
	bufferedCheckProgram(t, `
def calls(label, b):
    print(label)
    show('  read', lambda: b.read())
    show('  read(1)', lambda: b.read(1))
    show('  read1', lambda: b.read1())
    show('  peek', lambda: b.peek())
    show('  readline', lambda: b.readline())
    show('  readinto', lambda: b.readinto(bytearray(2)))
    show('  readinto1', lambda: b.readinto1(bytearray(2)))
    show('  next', lambda: next(b))
    show('  write', lambda: b.write(b'x'))
    show('  flush', lambda: b.flush())
    show('  seek', lambda: b.seek(0))
    show('  seek(0, 9)', lambda: b.seek(0, 9))
    show('  tell', lambda: b.tell())
    show('  truncate', lambda: b.truncate())
    show('  close', lambda: b.close())
    show('  detach', lambda: b.detach())
    show('  closed', lambda: b.closed)
    show('  name', lambda: b.name)
    show('  mode', lambda: b.mode)
    show('  raw', lambda: b.raw)
    show('  fileno', lambda: b.fileno())
    show('  isatty', lambda: b.isatty())
    show('  readable', lambda: b.readable())
    show('  writable', lambda: b.writable())
    show('  seekable', lambda: b.seekable())
    show('  _dealloc_warn', lambda: b._dealloc_warn(1))
    show('  __sizeof__', lambda: b.__sizeof__())
    show('  repr', lambda: b)

for cls in (_io.BufferedReader, _io.BufferedWriter, _io.BufferedRandom):
    n = cls.__name__
    r = Raw(b'abc', name='n')
    b = cls(r, 4)
    b.close()
    calls(n + ' closed', b)
    log(r)
    r = Raw(b'abc', name='n')
    b = cls(r, 4)
    show('detach', lambda: b.detach() is r)
    calls(n + ' detached', b)
    log(r)
    calls(n + ' not initialized', cls.__new__(cls))
    keep.append(b)

# A closed raw stream with bytes still buffered: reads go on until the
# buffer is used.
r = Raw(b'abcdefgh')
b = _io.BufferedReader(r, 4)
show('read(1)', lambda: b.read(1))
r.closed = True
show('read(1)', lambda: b.read(1))
show('peek()', lambda: b.peek())
show('readline()', lambda: b.readline())
show('read(1)', lambda: b.read(1))
show('read(1)', lambda: b.read(1))
show('read(1) all used', lambda: b.read(1))
r.closed = False
show('read(1) reopened', lambda: b.read(1))
log(r)
keep.append(b)

# closed of the raw stream raises.
class BadClosed(Raw):
    @property
    def closed(self):
        raise KeyError('closed')
    @closed.setter
    def closed(self, value):
        pass
r = BadClosed(b'abcdefgh')
b = _io.BufferedReader(r, 4)
show('read(1)', lambda: b.read(1))
show('closed', lambda: b.closed)
show('read(10)', lambda: b.read(10))
show('close', lambda: b.close())
keep.append(b)

# Reprs.
show('no name', lambda: _io.BufferedReader(Raw()))
show('name 1', lambda: _io.BufferedWriter(Raw(name=1)))
show('name str', lambda: _io.BufferedRandom(Raw(name='a\nb')))
class Sub(_io.BufferedReader):
    pass
show('subclass', lambda: Sub(Raw(name='s')))
class NameRaises(Raw):
    @property
    def name(self):
        raise self.exc
r = NameRaises()
b = _io.BufferedReader(r)
r.exc = ValueError('v')
show('name raises ValueError', lambda: b)
r.exc = KeyError('k')
show('name raises KeyError', lambda: b)
r.exc = AttributeError('a')
show('name raises AttributeError', lambda: b)
keep.append(b)
r = Raw()
b = _io.BufferedReader(r)
r.name = b
show('name is the buffered object', lambda: b)
r.name = [b]
show('name holds the buffered object', lambda: b)
keep.append(b)

# Reentrant calls.
class Reenter(Raw):
    def readinto(self, buf):
        if self.target is not None:
            t, self.target = self.target, None
            self.log.append('reenter')
            self.inner = self.op(t)
        return Raw.readinto(self, buf)
r = Reenter(b'abcdefgh', name='re')
b = _io.BufferedReader(r, 4)
r.target, r.op = b, lambda t: t.read(1)
show('reentrant read', lambda: b.read(3))
r.target, r.op = b, lambda t: t.peek()
show('reentrant peek', lambda: b.read(3))
r.target, r.op = b, lambda t: t.read(0)
show('read(0) inside', lambda: b.read(3))
show('inner', lambda: r.inner)
log(r)
keep.append(b)
r = Reenter(b'abcdefgh')
b = _io.BufferedRandom(r, 4)
r.target, r.op = b, lambda t: t.write(b'x')
show('reentrant write', lambda: b.read(3))
r.target, r.op = b, lambda t: t.close()
show('reentrant close', lambda: b.read(3))
show('closed', lambda: b.closed)
log(r)
keep.append(b)

# close of a finalizing object calls _dealloc_warn of the raw stream.
r = Raw()
b = _io.BufferedWriter(r)
b._finalizing = True
show('close finalizing', lambda: b.close())
log(r)
r = Raw()
del Raw._dealloc_warn
b = _io.BufferedWriter(r)
b._finalizing = True
show('close finalizing, no _dealloc_warn', lambda: b.close())
log(r)
show('_dealloc_warn without it', lambda: _io.BufferedReader(Raw())._dealloc_warn(None))
keep.append(b)
`)
}

// TestBufferedFileIO compares the buffered types over FileIO, whose
// closed checks are FileIO's own (fast_closed_checks) when both types are
// the module's.
func TestBufferedFileIO(t *testing.T) {
	path, _ := ioTempPath(t, "data.bin")
	src := strings.ReplaceAll(`
path = PATH
f = _io.FileIO(path, 'w')
f.write(b'line one\nline two\nline three\n')
f.close()

f = _io.FileIO(path, 'r')
b = _io.BufferedReader(f, 8)
show('repr', lambda: b)
show('name', lambda: b.name == path)
show('mode', lambda: b.mode)
show('fileno', lambda: b.fileno() == f.fileno())
show('isatty', lambda: b.isatty())
show('seekable', lambda: b.seekable())
show('readline', lambda: b.readline())
show('peek', lambda: b.peek())
show('read(3)', lambda: b.read(3))
show('tell', lambda: b.tell())
show('read1', lambda: b.read1())
show('list', lambda: list(b))
show('seek(5)', lambda: b.seek(5))
ba = bytearray(12)
show('readinto', lambda: b.readinto(ba))
show('ba', lambda: ba)
show('read()', lambda: b.read())
show('seek(-6, 2)', lambda: b.seek(-6, 2))
show('read()', lambda: b.read())
show('__sizeof__', lambda: b.__sizeof__())
show('close', lambda: b.close())
show('closed', lambda: b.closed)
show('f.closed', lambda: f.closed)
for name in ('read', 'read1', 'peek', 'readline', 'tell', 'fileno', 'flush', 'isatty', 'seekable'):
    show(name + ' closed', lambda: getattr(b, name)())
show('seek closed', lambda: b.seek(0))
show('readinto closed', lambda: b.readinto(ba))
show('next closed', lambda: next(b))
show('repr closed', lambda: b)

f = _io.FileIO(path, 'r+')
b = _io.BufferedRandom(f, 8)
show('repr', lambda: b)
show('mode', lambda: b.mode)
show('read(4)', lambda: b.read(4))
show('write', lambda: b.write(b' ONE'))
show('seek(0, 2)', lambda: b.seek(0, 2))
show('write', lambda: b.write(b'line four\n'))
show('tell', lambda: b.tell())
show('seek(0)', lambda: b.seek(0))
show('read()', lambda: b.read())
show('truncate(9)', lambda: b.truncate(9))
show('tell', lambda: b.tell())
show('seek(0)', lambda: b.seek(0))
show('read()', lambda: b.read())
f.close()
show('read after f.close()', lambda: b.read())
show('write after f.close()', lambda: b.write(b'x'))
show('flush after f.close()', lambda: b.flush())
show('close after f.close()', lambda: b.close())
show('closed', lambda: b.closed)

f = _io.FileIO(path, 'w')
b = _io.BufferedWriter(f, 4)
show('mode', lambda: b.mode)
show('write', lambda: b.write(b'abc'))
show('write', lambda: b.write(b'defghij'))
show('detach', lambda: b.detach() is f)
show('detached repr', lambda: b)
show('f.tell', lambda: f.tell())
show('write after detach', lambda: b.write(b'x'))
f.close()
f = _io.FileIO(path, 'r')
show('contents', lambda: f.readall())
f.close()

class Sub(_io.BufferedReader):
    pass
f = _io.FileIO(path, 'r')
b = Sub(f, 4)
show('subclass read(2)', lambda: b.read(2))
f.close()
show('subclass read(2) after f.close()', lambda: b.read(2))
show('subclass read(2) after f.close()', lambda: b.read(2))
show('subclass close', lambda: b.close())
`, "PATH", ioPyStr(path))
	bufferedCheckProgram(t, src)
}

// TestBufferedOpen compares the buffered objects that _io.open makes.
func TestBufferedOpen(t *testing.T) {
	path, _ := ioTempPath(t, "open.bin")
	src := strings.ReplaceAll(`
path = PATH
with _io.open(path, 'wb') as b:
    show('wb', lambda: type(b).__name__)
    show('write', lambda: b.write(b'0123456789'))
    show('raw', lambda: type(b.raw).__name__)
with _io.open(path, 'rb', buffering=4) as b:
    show('rb', lambda: type(b).__name__)
    show('read(3)', lambda: b.read(3))
    show('peek', lambda: b.peek())
    show('__sizeof__', lambda: b.__sizeof__() - _io.BufferedReader.__basicsize__)
with _io.open(path, 'r+b') as b:
    show('r+b', lambda: type(b).__name__)
    show('seek', lambda: b.seek(5))
    show('write', lambda: b.write(b'XY'))
    show('seek(0)', lambda: b.seek(0))
    show('read', lambda: b.read())
show('closed', lambda: b.closed)
with _io.open(path, 'ab') as b:
    show('ab', lambda: type(b).__name__)
    show('write', lambda: b.write(b'!'))
    show('tell', lambda: b.tell())
with _io.open(path, 'rb') as b:
    show('read', lambda: b.read())
`, "PATH", ioPyStr(path))
	bufferedCheckProgram(t, src)
}

// TestBufferedLockContention checks a call on a buffered object whose lock
// another thread holds: ENTER_BUFFERED waits for the lock with the GIL
// released (_enter_buffered_busy's Py_BEGIN_ALLOW_THREADS), so that the
// other thread, which takes the GIL to let the lock go (LEAVE_BUFFERED runs
// with the GIL held), can release it; then the call goes on, with the GIL
// taken again.
//
// orochi: the start-up does not create the GIL yet (see the top of
// pylifecycle.go), so the test creates it, as init_interp_create_gil
// does, when there is none.
func TestBufferedLockContention(t *testing.T) {
	ts := newInitializedThreadState(t)
	if !gil_created(ts.interp.ceval.gil) {
		_PyEval_InitGIL(ts, 1)
	}
	call := func(obj Value, name string, args ...Value) Value {
		return PyObject_CallMethodObjArgs(ts, obj, PyUnicode_FromString(name), args...)
	}
	show := func(v Value) string {
		if v.IsNULL() {
			return formatExceptionForPanic(ts)
		}
		return reprOf(t, ts, v)
	}
	bio := mustOK(t, ts, PyObject_CallNoArgs(ts, typeValue(&PyBytesIO_Type)))
	b := mustOK(t, ts, PyObject_CallOneArg(ts, typeValue(&PyBufferedWriter_Type), bio))
	self := buffered_CAST(b)
	other := PyThreadState_New(ts.interp)

	// The other thread holds the lock, as ENTER_BUFFERED leaves it, until
	// it gets the GIL.
	if bufferedAcquireLock(self.lock, 0) == 0 {
		t.Fatal("the lock of a new buffered object is held")
	}
	if bufferedAcquireLock(self.lock, 0) != 0 {
		t.Fatal("a held lock was acquired again")
	}
	if st := bufferedAcquireLockTimed(self.lock, 1000); st != PY_LOCK_FAILURE {
		t.Fatalf("a timed acquisition of a held lock gave %d", st)
	}
	self.owner = PyThread_get_thread_ident(other)
	released := make(chan struct{})
	go func() {
		PyEval_AcquireThread(other)
		LEAVE_BUFFERED(self)
		PyEval_ReleaseThread(other)
		close(released)
	}()

	result := make(chan Value)
	go func() { result <- call(b, "write", bytesFromSlice([]byte("abc"))) }()
	select {
	case r := <-result:
		if got := show(r); got != "3" {
			t.Errorf("write -> %s, want 3", got)
		}
	case <-time.After(time.Minute):
		t.Fatal("write did not end: it waits for the lock with the GIL held")
	}
	<-released
	if gil := ts.interp.ceval.gil; gil.locked.Load() != 1 || gil.lastHolder.Load() != ts {
		t.Errorf("the thread state of the call does not hold the GIL after it")
	}
	if self.owner != 0 {
		t.Errorf("owner %d after the call, want 0", self.owner)
	}
	if got := show(call(b, "flush")); got != "None" {
		t.Errorf("flush -> %s", got)
	}
	if got := show(call(bio, "getvalue")); got != "b'abc'" {
		t.Errorf("getvalue -> %s, want b'abc'", got)
	}
}

// A method of the raw stream that runs __init__ of the buffered object above
// it gets the RuntimeError of a reentrant call, as for the other operations.
// CPython 3.15.3 replaces the lock that the interrupted operation holds and
// aborts ("PyMutex_Unlock: unlocking mutex that is not locked").
func TestBufferedInitInsideOperation(t *testing.T) {
	stdout, stderr, code := runOrochi(`
import io
class Raw(io.BytesIO):
    def __init__(self, data=b''):
        super().__init__(data)
        self.todo = None
    def _run(self):
        f, self.todo = self.todo, None
        if f:
            f()
    def truncate(self, pos=None):
        self._run()
        return super().truncate(pos)
    def readinto(self, b):
        self._run()
        return super().readinto(b)
    def write(self, b):
        self._run()
        return super().write(b)
    def seek(self, *a):
        self._run()
        return super().seek(*a)
for name, op in [('truncate', lambda f: f.truncate(2)), ('read', lambda f: f.read(3)), ('readline', lambda f: f.readline()),
                 ('peek', lambda f: f.peek()), ('write', lambda f: (f.write(b'abc'), f.flush())), ('seek', lambda f: f.seek(4)),
                 ('readinto', lambda f: f.readinto(bytearray(3))), ('big write', lambda f: f.write(b'z' * 40))]:
    raw = Raw(b'0123456789' * 4)
    f = io.BufferedRandom(raw, 8)
    raw.todo = lambda: f.__init__(Raw(b'new'), 16)
    try:
        r = op(f)
    except Exception as e:
        r = type(e).__name__, str(e).partition(' inside')[0]
    print(name, r, f.closed, raw.todo)
    f.close()
    f.__init__(Raw(b'new'), 16)
    print(f.read())
`)
	want := `truncate ('RuntimeError', 'reentrant call') False None
b'new'
read ('RuntimeError', 'reentrant call') False None
b'new'
readline ('RuntimeError', 'reentrant call') False None
b'new'
peek ('RuntimeError', 'reentrant call') False None
b'new'
write ('RuntimeError', 'reentrant call') False None
b'new'
seek ('RuntimeError', 'reentrant call') False None
b'new'
readinto ('RuntimeError', 'reentrant call') False None
b'new'
big write ('RuntimeError', 'reentrant call') False None
b'new'
`
	if stdout != want || code != 0 {
		t.Errorf("exit %d\ngot:\n%s\nwant:\n%s\nstderr:\n%s", code, stdout, want, stderr)
	}
}

// The __init__ of a buffered object in one thread waits for the operation of
// another thread, and the threads that wait for the object as well go on. In
// CPython 3.15.3 the operation aborts the process when it ends.
func TestBufferedInitWaitsForOperation(t *testing.T) {
	stdout, stderr, code := runOrochi(`
import io, threading, time
class Raw(io.RawIOBase):
    started = threading.Event()
    busy = 0
    def __init__(self, c): self.c = c
    def readable(self): return True
    def readinto(self, b):
        Raw.busy += 1
        if Raw.busy > 1:
            print('two operations at once')
        self.started.set()
        time.sleep(0.02)
        Raw.busy -= 1
        b[:] = self.c * len(b)
        return 1
f = io.BufferedReader(Raw(b'a'), 64)
first = []
rest = []
threads = [threading.Thread(target=lambda: first.append(f.read(10)), daemon=True)]
threads += [threading.Thread(target=lambda: rest.append(f.read(3)), daemon=True) for _ in range(3)]
threads[0].start()
Raw.started.wait()
for t in threads[1:]:
    t.start()
time.sleep(0.05)
f.__init__(Raw(b'b'), 2)
print(f.read(3))
for t in threads:
    t.join(60)
    print(t.is_alive())
print(first, set(rest) <= {b'aaa', b'bbb'}, len(rest))
`)
	want := `b'bbb'
False
False
False
False
[b'aaaaaaaaaa'] True 3
`
	if stdout != want || code != 0 {
		t.Errorf("exit %d\ngot:\n%s\nwant:\n%s\nstderr:\n%s", code, stdout, want, stderr)
	}
}

// A detach() that comes between the checks of an operation and its lock, in
// the closed property of the raw stream or in another thread, makes the
// operation raise the ValueError of a detached stream. CPython 3.15.3 crashes.
// write() and close() look at closed with the lock held, so there the detach()
// is the one that fails.
func TestBufferedDetachBeforeOperation(t *testing.T) {
	stdout, stderr, code := runOrochi(`
import io, threading, time
class Raw(io.BytesIO):
    todo = None
    gate = None
    @property
    def closed(self):
        f, self.todo = self.todo, None
        if f:
            f()
        return super().closed
    def readinto(self, b):
        if self.gate:
            self.gate.set()
            time.sleep(0.05)
        return super().readinto(b)
for name, args in [('read', (100,)), ('read', ()), ('read1', (9,)), ('readinto', (bytearray(100),)), ('readline', ()), ('peek', ()),
                   ('seek', (2,)), ('truncate', (2,)), ('flush', ()), ('write', (b'z' * 40,)), ('close', ()), ('detach', ())]:
    raw = Raw(b'0123456789' * 4)
    f = io.BufferedRandom(raw, 8)
    raw.todo = f.detach
    try:
        r = getattr(f, name)(*args)
    except Exception as e:
        r = type(e).__name__, str(e).partition(' inside')[0]
    print(name, r)
raw = Raw(b'0123456789' * 4)
f = io.BufferedReader(raw, 8)
raw.gate = threading.Event()
res = []
def run(op):
    try:
        res.append(type(op()).__name__)
    except ValueError as e:
        res.append(str(e))
threads = [threading.Thread(target=run, args=(op,)) for op in [f.readline, f.detach] + [lambda: f.read(30)] * 4]
threads[0].start()
raw.gate.wait()
for t in threads[1:]:
    t.start()
for t in threads:
    t.join()
print(res.count('Raw'), len(res), set(res) <= {'Raw', 'bytes', 'raw stream has been detached'})
`)
	want := `read ('ValueError', 'raw stream has been detached')
read ('ValueError', 'raw stream has been detached')
read1 ('ValueError', 'raw stream has been detached')
readinto ('ValueError', 'raw stream has been detached')
readline ('ValueError', 'raw stream has been detached')
peek ('ValueError', 'raw stream has been detached')
seek ('ValueError', 'raw stream has been detached')
truncate ('ValueError', 'raw stream has been detached')
flush ('ValueError', 'raw stream has been detached')
write ('RuntimeError', 'reentrant call')
close ('RuntimeError', 'reentrant call')
detach ('ValueError', 'raw stream has been detached')
1 6 True
`
	if stdout != want || code != 0 {
		t.Errorf("exit %d\ngot:\n%s\nwant:\n%s\nstderr:\n%s", code, stdout, want, stderr)
	}
}

// The cases in which a buffered object has no buffer, or a position outside
// of it: a close() before the lock of the operation, an __init__ with a
// smaller buffer, and a write that would block after a seek() back in the
// data read ahead. CPython 3.15.3 crashes or writes behind its buffer.
func TestBufferedPositionOutsideBuffer(t *testing.T) {
	stdout, stderr, code := runOrochi(`
import io
class Raw(io.BytesIO):
    todo = None
    @property
    def closed(self):
        f, self.todo = self.todo, None
        if f:
            f()
            return False
        return super().closed
def show(name, f, *args):
    try:
        r = f(*args)
    except Exception as e:
        r = type(e).__name__, str(e)
    print(name, r)
for name, args in [('read', (3,)), ('read', ()), ('read1', (3,)), ('readinto', (bytearray(3),)), ('readline', ()), ('peek', ()), ('truncate', (2,)), ('flush', ())]:
    raw = Raw(b'0123456789')
    f = io.BufferedRandom(raw, 8)
    raw.todo = f.close
    show(name, getattr(f, name), *args)

f = io.BufferedReader(io.BytesIO(b'0123456789' * 10), 64)
f.read(50)
f.__init__(io.BytesIO(b'ab\ncd'), 2)
show('new', f.readline)
show('new', f.read, 0)
show('new', f.read)

class Blocking(io.BytesIO):
    def write(self, b):
        return None
for back in 0, 3, 40:
    f = io.BufferedRandom(Blocking(b'0123456789' * 10), 64)
    f.read(10)
    f.write(b'xy')
    f.seek(back)
    show('big', f.write, b'z' * 61)
    show('small', f.write, b'q')
    show('empty', f.write, b'')
    show('big', f.write, b'z' * 100)
    show('line', f.readline)
    show('nothing', f.read, 0)
    try:
        f.close()
    except BlockingIOError as e:
        print('close', e)
`)
	want := `read ('ValueError', 'I/O operation on closed file.')
read ('ValueError', 'I/O operation on closed file.')
read1 ('ValueError', 'I/O operation on closed file.')
readinto ('ValueError', 'I/O operation on closed file.')
readline ('ValueError', 'I/O operation on closed file.')
peek ('ValueError', 'I/O operation on closed file.')
truncate ('ValueError', 'I/O operation on closed file.')
flush ('ValueError', 'I/O operation on closed file.')
new b'ab\n'
new b''
new b'cd'
big 61
small 1
empty 0
big ('BlockingIOError', '[Errno 0] write could not complete without blocking')
line ('BlockingIOError', '[Errno 0] write could not complete without blocking')
nothing b''
close [Errno 0] write could not complete without blocking
big 61
small 1
empty 0
big ('BlockingIOError', '[Errno 0] write could not complete without blocking')
line ('BlockingIOError', '[Errno 0] write could not complete without blocking')
nothing b''
close [Errno 0] write could not complete without blocking
big 61
small 1
empty 0
big ('BlockingIOError', '[Errno 0] write could not complete without blocking')
line ('BlockingIOError', '[Errno 0] write could not complete without blocking')
nothing b''
close [Errno 0] write could not complete without blocking
`
	if stdout != want || code != 0 {
		t.Errorf("exit %d\ngot:\n%s\nwant:\n%s\nstderr:\n%s", code, stdout, want, stderr)
	}
}

// TestBufferedRWPairInitAgain tests that __init__() of a BufferedRWPair that
// has a reader and a writer releases the writer first, so that it flushes
// before the reader closes a raw stream that the two share.
func TestBufferedRWPairInitAgain(t *testing.T) {
	checkSameAsCPython(t, `import gc, io, weakref

class Raw(io.RawIOBase):
    def __init__(self):
        self.written = []
    def readable(self):
        return True
    def writable(self):
        return True
    def write(self, b):
        self.written.append(bytes(b))
        return len(b)

def init_again():
    raw = Raw()
    pair = io.BufferedRWPair(raw, raw)
    pair.write(b'abc')
    ref = weakref.ref(raw)
    pair.__init__(Raw(), Raw())
    gc.collect()
    print(raw.written, raw.closed, pair.closed)
    del raw
    gc.collect()
    print(ref())

for i in range(5):
    init_again()
`)
}

// TestBufferedReadOfImpossibleSize checks that a read of a size that no
// bytes object can have, or that no address space holds, raises an error and
// leaves the object usable, also when the file has fewer bytes than that. For
// a size a little below that the machine decides: C's malloc gives 1 << 46
// bytes on a Linux whose vm.overcommit_memory is 1.
func TestBufferedReadOfImpossibleSize(t *testing.T) {
	checkSameAsCPython(t, `
import io, os, sys, tempfile

class Raw(io.RawIOBase):
    def __init__(self, data): self.f = io.BytesIO(data)
    def readable(self): return True
    def readinto(self, b): return self.f.readinto(b)

def show(tag, f):
    try:
        print(tag, f())
    except (MemoryError, OverflowError) as e:
        print(tag, type(e).__name__, e)

data = b'one\ntwo\nthree\n'
sizes = [sys.maxsize, sys.maxsize - 32, sys.maxsize - 33, sys.maxsize // 2 + 1, 1 << 48]
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'f')
    with open(path, 'wb') as f:
        f.write(data)
    for name, make in [
            ('reader', lambda: io.BufferedReader(io.FileIO(path), 4)),
            ('random', lambda: io.BufferedRandom(io.FileIO(path, 'r+'), 4)),
            ('pair', lambda: io.BufferedRWPair(io.FileIO(path), io.BytesIO(), 4)),
            ('raw', lambda: io.BufferedReader(Raw(data), 4))]:
        for method in 'read1', 'read':
            for n in sizes:
                tag = f'{name}.{method}({n:#x})'
                f = make()
                show(tag, lambda: getattr(f, method)(n))
                show(tag + ' again', lambda: getattr(f, method)(n))
                print(f.read(2), f.read1(100), f.read())
                # with bytes in the buffer, which read1 returns
                f = make()
                print(f.read(1))
                show(tag + ' after read(1)', lambda: getattr(f, method)(n))
                print(f.read())
    f = open(path, 'rb+', buffering=8)
    f.write(b'ONE')
    show('after a write', lambda: f.read1(sys.maxsize // 2 + 1))
    print(f.tell(), f.read1(), f.tell())
    f.close()
    print(open(path, 'rb').read())
`)
}

// TestBufferedRawAttributes checks that a buffered file calls the readinto and
// the write that the program has set on its FileIO, with memory that stays
// as it was.
func TestBufferedRawAttributes(t *testing.T) {
	checkSameAsCPython(t, `
import os, tempfile
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, "f")
    with open(path, "wb") as f:
        def write(b, write=f.raw.write):
            print("write", type(b), b.readonly, bytes(b[:9]), len(b))
            return write(b)
        f.write(b"one\ntwo\n")
        f.raw.write = write
        f.flush()
        f.write(b"three")
        del f.raw.write
        f.flush()
    kept = []
    with open(path, "rb") as f:
        def readinto(b, readinto=f.raw.readinto):
            kept.append(b)
            print("readinto", type(b), b.readonly, len(b))
            return readinto(b)
        f.raw.readinto = readinto
        print(f.readline(), f.read(2))
        with open(path, "rb") as other:
            print(other.readline())
        print(bytes(kept[0][:13]))
        del f.raw.readinto
        print(f.read(3), f.read(100))
        f.raw.readinto = lambda b: 1 / 0
        f.seek(0)
        try:
            f.readline()
        except ZeroDivisionError as e:
            print(repr(e))
        f.raw.readinto = lambda b: None
        print(f.read(1), f.peek())
        f.raw.readinto = lambda b: len(b) + 1
        try:
            f.read(1)
        except OSError as e:
            print(e)
`)
}

// TestBufferedRawAttributeOfOtherKey: the dict of the raw file has a key of the
// program that is equal to "readinto" from its nth comparison on, so one question for
// the method finds none, and the next one does. The memoryview that the method gets is
// always one of the reader's own buffer, not of memory through which all interpreters
// of the process read their files.
func TestBufferedRawAttributeOfOtherKey(t *testing.T) {
	out, errOut, status := runOrochi(`
import os, tempfile
class Key:
    def __init__(self, name, equal): self.name, self.equal, self.n = name, equal, 0
    def __hash__(self): return hash(self.name)
    def __eq__(self, other):
        self.n += 1
        return self.equal(self.n)
kept = []
def readinto(view):
    kept.append(view)
    view[:10] = b"mine\nmore\n"
    return 10
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, "f")
    with open(path, "wb") as f: f.write(b"mine\n" * 10)
    found = 0
    for n in range(1, 10): # one question makes a few comparisons, as the hash of the name is
        for read in (lambda f: f.read(4), lambda f: f.readline()[:4], lambda f: f.peek()[:4]):
            kept.clear()
            with open(path, "rb") as f:
                f.raw.__dict__[Key("readinto", lambda i: i >= n)] = readinto
                assert read(f) == b"mine"
                if kept:
                    found += 1
                    kept[0][:5] = b"MINE\n"
                    f.seek(0) # within the buffer
                    assert f.read(5) == b"MINE\n", n
    print(found > 0)

    # An exception of the comparison is that of the read or the write.
    def fails(i): raise KeyError(i)
    with open(path, "rb") as f:
        f.raw.__dict__[Key("readinto", fails)] = readinto
        for read in (lambda: f.read(4), lambda: f.read1(4), lambda: f.readline(), lambda: f.peek()):
            try: read()
            except KeyError as e: print(repr(e))
    with open(path, "wb") as f:
        key = Key("write", fails)
        f.raw.__dict__[key] = None
        f.write(b"other")
        try: f.flush()
        except KeyError as e: print(repr(e))
        key.equal = lambda i: False
    print(os.path.getsize(path))
`)
	const want = "True\nKeyError(1)\nKeyError(2)\nKeyError(3)\nKeyError(4)\nKeyError(1)\n5\n"
	if out != want || errOut != "" || status != 0 {
		t.Errorf("got %q, %q, %d, want %q", out, errOut, status, want)
	}
}

// TestBufferedOperationsLikeCPython compares random operations on files.
func TestBufferedOperationsLikeCPython(t *testing.T) {
	checkSameAsCPython(t, `
import os, random, tempfile, zlib
sizes = [0, 1, 7, 100, 511, 512, 513, 1024, 5000, 32767, 32768, 32769, 131071, 131072, 131073, 200000]
def run(path, r):
    size = lambda: r.choice(sizes) if r.random() < .8 else r.randrange(300)
    data = lambda n: (r.randbytes(97) * (n // 97 + 1))[:n].replace(b"\x05", b"\n")
    with open(path, "wb", 0) as f:
        f.write(data(size()))
    log = []
    with open(path, r.choice(["rb", "r+b", "wb", "w+b", "a+b"]), r.choice([-1, -1, 3, 100, 512, 4096, 200000])) as f:
        for _ in range(20):
            op = r.randrange(12)
            try:
                if op == 0: x = f.read(size())
                elif op == 1: x = f.read1(size())
                elif op == 2: x = f.readinto(b := bytearray(size())), bytes(b)
                elif op == 3: x = f.readline(), f.readline()
                elif op == 4: x = f.readline(size())
                elif op == 5: x = f.peek()
                elif op == 6: x = f.write(data(size()))
                elif op == 7: x = [f.write(data(r.randrange(40))) for _ in range(r.randrange(60))]
                elif op == 8: x = f.seek(size())
                elif op == 9: x = f.seek(r.randrange(-600, 600), 1)
                elif op == 10: x = f.truncate(size())
                else:
                    with open(path, "rb", 0) as g:
                        x = g.read(), f.tell(), f.raw.tell()
            except (OSError, ValueError, AttributeError) as e:
                x = type(e), str(e)
            log.append((op, zlib.crc32(repr(x).encode())))
    with open(path, "rb") as f:
        log.append(zlib.crc32(f.read()))
    return log
with tempfile.TemporaryDirectory() as d:
    for seed in range(250):
        print(seed, run(os.path.join(d, "f"), random.Random(seed)))
`)
}
