package vm

// Tests of the objects of io that another thread, or Python code that an operation calls, closes, detaches or initializes again in the middle of the
// operation (bufferedio.go, textio.go). CPython 3.15.3 crashes in all three programs, so they run with orochi only: an exception is as good as a
// result, and a Go panic is the failure.

import (
	"strings"
	"testing"
)

func checkSharedIO(t *testing.T, src string) {
	t.Helper()
	stdout, stderr, status := runOrochi(src)
	if !strings.HasSuffix(stdout, "done\n") || status != 0 {
		t.Errorf("status %d\n%s\n%s", status, stdout, stderr)
	}
}

// Threads wait for the lock of a buffered object while another one closes or detaches it.
func TestBufferedCloseWhileWaiting(t *testing.T) {
	checkSharedIO(t, `import io, threading, time

class Raw(io.RawIOBase):
    """A raw stream whose first call of readinto() or write() waits until it is told to go on."""
    def __init__(self):
        self.entered, self.go, self.first = threading.Event(), threading.Event(), True
    def wait(self):
        if self.first:
            self.first = False
            self.entered.set()
            self.go.wait(20)
        if self.closed:
            raise ValueError('I/O operation on closed file')
    def readable(self): return True
    def writable(self): return True
    def seekable(self): return True
    def seek(self, pos, whence=0): return 0
    def tell(self): return 0
    def truncate(self, pos=None): return 0
    def readinto(self, b):
        self.wait()
        b[:] = bytes([97]) * len(b)
        return len(b)
    def write(self, b):
        self.wait()
        return len(b)

def call(f, *args):
    try: result = f(*args)
    except Exception as e: result = type(e).__name__, str(e)
    results.append(result)

operations = [('read', 3), ('read', 100), ('read1', 3), ('readinto', bytearray(3)), ('readinto1', bytearray(100)), ('readline', 3),
              ('peek',), ('seek', 5), ('flush',), ('write', b'x'), ('write', b'x' * 100), ('truncate', 3), ('tell',)]
allowed = {('ValueError', m) for m in ('I/O operation on closed file', 'I/O operation on closed file.', 'write to closed file', 'read of closed file', 'peek of closed file',
           'raw stream has been detached', 'I/O operation on uninitialized object')}
for cls in io.BufferedReader, io.BufferedRandom, io.BufferedWriter:
    for end in 'close', 'detach':
        for name, *args in operations:
            if not hasattr(cls, name) or (cls is io.BufferedReader and name in ('write', 'truncate')): continue
            for order in range(4):
                raw, results = Raw(), []
                f = cls(raw, 16)
                if cls is io.BufferedWriter:
                    f.write(b'abc')
                    start = f.flush, ()
                else:
                    start = f.read, (4,)
                threads = [threading.Thread(target=call, args=(start[0], *start[1]))]
                threads[0].start()
                raw.entered.wait(20)
                more = [threading.Thread(target=call, args=(getattr(f, end),)), threading.Thread(target=call, args=(getattr(f, name), *args))]
                if order % 2: more.reverse()
                for t in more:
                    t.start()
                    time.sleep(0.002)
                raw.go.set()
                for t in threads + more: t.join(20)
                bad = [r for r in results if isinstance(r, tuple) and r not in allowed]
                if bad or len(results) != 3: print(cls.__name__, end, name, bad, len(results))
print('done')
`)
}

// A method of the raw stream detaches the buffered object, or runs its __init__ with another size.
func TestBufferedChangeInsideOperation(t *testing.T) {
	checkSharedIO(t, `import io
# Methods of the raw stream that change the buffered object in the middle of an operation.
class Raw(io.BytesIO):
    todo = None
    where = ''
    def run(self, name):
        if self.where == name and self.todo:
            f, self.todo = self.todo, None
            f()
    @property
    def closed(self):
        self.run('closed')
        return False
    def readinto(self, b): self.run('readinto'); return super().readinto(b)
    def write(self, b): self.run('write'); return super().write(b)
    def seek(self, *a): self.run('seek'); return super().seek(*a)
    def tell(self): self.run('tell'); return super().tell()
    def seekable(self): self.run('seekable'); return True
def block(b):
    raise BlockingIOError(11, 'full', 0)
operations = [('read', 3), ('read', 100), ('read',), ('read1', 3), ('readinto', bytearray(3)), ('readinto', bytearray(100)), ('readline',),
              ('peek',), ('seek', 5), ('seek', -2, 1), ('flush',), ('write', b'x'), ('write', b'x' * 100), ('truncate', 3), ('tell',), ('close',)]
for cls in io.BufferedReader, io.BufferedRandom, io.BufferedWriter:
    for where in 'closed', 'readinto', 'write', 'seek', 'tell', 'seekable':
        for change in 'detach', 'init 1', 'init 4', 'init 64', 'init 0', 'init -5', 'init bad':
            for name, *args in operations:
                for before in range(3):
                    raw = Raw(b'0123456789\n' * 9)
                    f = cls(raw, 32)
                    try:
                        if before == 1: f.read(4)
                        if before == 2: f.write(b'abcd')
                    except io.UnsupportedOperation: continue
                    raw.where = where
                    if change == 'detach': raw.todo = f.detach
                    elif change == 'init bad': raw.todo = lambda: f.__init__(io.StringIO())
                    else: raw.todo = lambda: f.__init__(Raw(b'new'), int(change[5:]))
                    try: r = getattr(f, name)(*args)
                    except Exception as e: r = type(e).__name__
                    try: r2 = f.read(2), f.tell()
                    except Exception as e: r2 = type(e).__name__
                    try: f.close()
                    except Exception as e: pass
print('done')
`)
}

// A method of the buffer, the encoder or the decoder detaches the TextIOWrapper, or runs its __init__ or reconfigure().
func TestTextIOChangeInsideOperation(t *testing.T) {
	checkSharedIO(t, `import io, codecs
# Python code that runs during an operation of a TextIOWrapper and clears its encoder, decoder and encoding.
todo = None
def run(name):
    global todo
    if todo and todo[0] == name:
        f, todo = todo[1], None
        f()
class Buffer(io.BytesIO):
    @property
    def closed(self): run('closed'); return False
    def read1(self, n=-1): run('read'); return super().read1(n)
    def read(self, n=-1): run('read'); return super().read(n)
    def write(self, b): run('write'); return super().write(b)
    def tell(self): run('tell'); return super().tell()
    def seek(self, *a): run('seek'); return super().seek(*a)
    def flush(self): run('flush')
class Decoder(codecs.IncrementalDecoder):
    def decode(self, data, final=False): run('decode'); return bytes(data).decode('latin-1')
    def getstate(self): run('getstate'); return b'', 0
    def setstate(self, state): run('setstate')
    def reset(self): run('reset')
class Encoder(codecs.IncrementalEncoder):
    def encode(self, s, final=False): run('encode'); return s.encode('latin-1')
    def setstate(self, state): run('setstate')
    def reset(self): run('reset')
base = codecs.lookup('latin-1')
info = codecs.CodecInfo(base.encode, base.decode, base.streamreader, base.streamwriter, Encoder, Decoder, 'todocodec')
codecs.register(lambda name: info if name == 'todocodec' else None)
def fail(f, *args, **kwargs):
    def call():
        try: f.__init__(*args, **kwargs)
        except Exception: pass
    return call
operations = [('read', 3), ('read',), ('readline',), ('readline', 2), ('write', 'ab\n'), ('write', 'x' * 9000), ('seek', 0), ('seek', 0, 1), ('seek', 0, 2),
              ('tell',), ('flush',), ('truncate', 3), ('reconfigure',), ('detach',), ('close',), ('__repr__',), ('__next__',)]
for where in 'closed', 'read', 'write', 'tell', 'seek', 'flush', 'decode', 'getstate', 'setstate', 'encode', 'reset':
    for change in range(6):
        for newline in None, '', '\r\n':
            for name, *args in operations:
                for before in range(4):
                    todo = None
                    f = io.TextIOWrapper(Buffer(b'0123456789\r\n' * 9), encoding='todocodec', newline=newline)
                    if before == 1: f.read(4)
                    if before == 2: f.write('abcd')
                    if before == 3: f.readline()
                    todo = where, [f.detach, fail(f, Buffer(), encoding='nope'), fail(f, Buffer(), encoding='latin-1', newline='x'),
                                   fail(f, None, encoding='todocodec'), fail(f, Buffer(b'new'), encoding='latin-1'), lambda: f.reconfigure(encoding='utf-8')][change]
                    kwargs = {'encoding': None, 'errors': 'replace', 'newline': '\n'} if name == 'reconfigure' else {}
                    try: getattr(f, name)(*args, **kwargs)
                    except (Exception, StopIteration): pass
                    todo = None
                    try: f.close()
                    except Exception: pass
print('done')
`)
}

// Threads that share a BufferedReader get each line once, also when one waits for the lock while another reads. (In CPython 3.15.3 a thread that waited
// goes on with the position from before the wait, and lines come twice or in parts, so the program checks itself.)
func TestBufferedReadlineShared(t *testing.T) {
	stdout, stderr, status := runOrochi(`import io, os, sys, tempfile, threading, collections
sys.setswitchinterval(1e-6)
class Raw(io.RawIOBase):
    def __init__(self, data): self.data, self.pos = data, 0
    def readable(self): return True
    def readinto(self, b):
        n = min(len(b), len(self.data) - self.pos); b[:n] = self.data[self.pos:self.pos + n]; self.pos += n
        return n
lines = [b'%d-%s\n' % (i, b'x' * (i % 23)) for i in range(6000)]
bad = 0
for i in range(10):
    f = io.BufferedReader(Raw(b''.join(lines)), 16 + i)
    got = [[] for _ in range(4)]
    def work(mine):
        while line := f.readline(): mine.append(line)
    t = [threading.Thread(target=work, args=(g,)) for g in got]
    for x in t: x.start()
    for x in t: x.join()
    bad += collections.Counter(l for g in got for l in g) != collections.Counter(lines)
print('wrong', bad)
`)
	if stdout != "wrong 0\n" || status != 0 {
		t.Errorf("status %d\n%s\n%.3000s", status, stdout, stderr)
	}
}
