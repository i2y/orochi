//go:build (darwin || linux) && !orochi_nosqlite

package vm

// Differential tests of the changes that CPython 3.15 made to Modules/_io,
// Modules/_sqlite, Modules/signalmodule.c and Modules/termios.c. Each
// program runs with orochi and with CPython 3.15 and must print the same.
// Where a program needs a file, it makes it in a temporary directory.

import "testing"

// TestIOFileIOAndRawIOBase checks the open() and TextIOWrapper docstrings of 3.15, the mode of a FileIO opened with w+, FileIO.readall of a file that is not readable and its arguments, and RawIOBase.readline with a limit across peeks.
func TestIOFileIOAndRawIOBase(t *testing.T) {
	checkSameAsCPython(t, `
import io, os, tempfile, sys, warnings

def show(label, f):
    try:
        print(label, repr(f()))
    except BaseException as e:
        print(label, type(e).__name__, e)

# open() doc
print(io.open.__doc__.splitlines()[:6])
print([l for l in io.open.__doc__.splitlines() if 'encoding' in l][:6])
print(io.TextIOWrapper.__doc__.splitlines()[:10])

# FileIO mode strings
import shutil
d = tempfile.mkdtemp()
p = os.path.join(d, 'a')
for m in ['w', 'w+', 'wb+', 'x', 'x+', 'a', 'a+', 'r+']:
    if m.startswith('r') or m.startswith('x'):
        try: os.unlink(p)
        except FileNotFoundError: pass
        if m.startswith('r'): open(p,'w').close()
    f = io.FileIO(p, m)
    print(m, f.mode, repr(f).split(' mode=')[1])
    f.close()
# readall on write-only
f = io.FileIO(p, 'w')
show('readall wo', f.readall)
show('readall args', lambda: f.readall(1))
show('readall kw', lambda: f.readall(a=1))
f.close()
f = io.FileIO(p, 'r')
show('readall', f.readall)
show('readall closed', lambda: (f.close(), f.readall()))
show('FileIO.readall doc', lambda: io.FileIO.readall.__doc__[:40])
# RawIOBase.read
class R(io.RawIOBase):
    def readinto(self, b):
        self.mv = b
        return 1
class R2(io.RawIOBase):
    def readinto(self, b):
        b[0:2] = b'ab'
        return 2
show('rawread ok', lambda: R2().read(5))
class R3(io.RawIOBase):
    def readinto(self, b):
        return 9
show('rawread big', lambda: R3().read(5))
class R4(io.RawIOBase):
    def readinto(self, b):
        return None
show('rawread none', lambda: R4().read(5))
class R5(io.RawIOBase):
    def readinto(self, b):
        return 'x'
show('rawread str', lambda: R5().read(5))
# readline limit
class P(io.BufferedIOBase):
    def __init__(self, data): self.d = io.BytesIO(data)
    def peek(self, n=0): return self.d.getvalue()[self.d.tell():][:n+3]
    def read(self, n=-1): return self.d.read(n)
for lim in [0,1,2,3,5,6,7,8,9,10]:
    class Q(io.RawIOBase):
        def __init__(s, data): s.p=0; s.data=data
        def readinto(s, b):
            n=min(len(b),len(s.data)-s.p); b[:n]=s.data[s.p:s.p+n]; s.p+=n; return n
        def peek(s, n=1): return s.data[s.p:s.p+5]
        def readable(s): return True
    show('rl%d'%lim, lambda: Q(b'abcdefgh\nij').readline(lim))

shutil.rmtree(d)
`)
}

// TestIOBytesIOStringIOTruncate checks BytesIO.truncate and __init__ and StringIO.truncate: the argument rules, the messages, and the checks after __index__.
func TestIOBytesIOStringIOTruncate(t *testing.T) {
	checkSameAsCPython(t, `
import io, os, tempfile, sys, warnings, signal
def show(label, f):
    try:
        print(label, repr(f()))
    except BaseException as e:
        print(label, type(e).__name__, e)

# BytesIO
b = io.BytesIO(b'abcdef')
show('trunc big', lambda: b.truncate(2**63))
show('trunc big2', lambda: b.truncate(2**70))
show('trunc neg', lambda: b.truncate(-1))
show('trunc float', lambda: b.truncate(1.5))
class Idx:
    def __index__(s): b.close(); return 1
b = io.BytesIO(b'abcdef')
show('trunc idx closes', lambda: b.truncate(Idx()))
b = io.BytesIO(b'abcdef')
class Idx2:
    def __index__(s):
        global g
        g = b.getbuffer(); return 1
x = Idx2()
show('trunc idx exports', lambda: b.truncate(x))
g.release()
b = io.BytesIO(b'abcdef')
show('trunc big none', lambda: b.truncate(2**63-1))
show('trunc ok', lambda: b.truncate(3))
show('val', lambda: b.getvalue())
# __init__ reinit with exports
b = io.BytesIO(b'abc')
mv = b.getbuffer()
b.read(1)
show('reinit exports', lambda: b.__init__(b'zzz'))
show('pos after', lambda: (b.tell(), bytes(mv)))
mv.release()
b2 = io.BytesIO()
b2.seek(2**63-2)
show('write huge', lambda: b2.write(b'ab'))
b2 = io.BytesIO()
b2.seek(sys.maxsize)
show('write max', lambda: b2.write(b'a'))
show('write max2', lambda: b2.write(b'abcd'))

# StringIO truncate
s = io.StringIO('hello world')
show('s trunc neg', lambda: s.truncate(-1))
show('s trunc', lambda: s.truncate(5))
show('s trunc none', lambda: s.truncate(None))
show('s trunc kw', lambda: s.truncate(pos=3))
show('s trunc str', lambda: s.truncate('a'))
show('s trunc float', lambda: s.truncate(1.5))
show('s trunc big', lambda: s.truncate(2**70))
show('s trunc nargs', lambda: s.truncate(1, 2))
class SIdx:
    def __init__(s, io): s.io = io
    def __index__(s): s.io.close(); return 1
s = io.StringIO('abc')
show('s trunc closes', lambda: s.truncate(SIdx(s)))
class SIdx2:
    def __index__(s): return True
s = io.StringIO('abc')
show('s trunc idx', lambda: s.truncate(SIdx2()))
s = io.StringIO('abc')
s.seek(2)
show('s trunc default', lambda: (s.truncate(), s.getvalue(), s.tell()))
show('doc', lambda: io.StringIO.truncate.__doc__)
show('sig', lambda: io.StringIO.truncate.__text_signature__)
`)
}

// TestIOTextIOWrapperBuffer checks TextIOWrapper: the buffer getset, closed on an object that is not initialized, deleting _CHUNK_SIZE, detach while flush detaches, and writes of empty text that reach the buffer no more.
func TestIOTextIOWrapperBuffer(t *testing.T) {
	checkSameAsCPython(t, `
import io, os, sys, gc
def show(label, f):
    try:
        print(label, repr(f()))
    except BaseException as e:
        print(label, type(e).__name__, e)

T = io.TextIOWrapper
show('buffer descr', lambda: type(T.__dict__['buffer']).__name__)
show('buffer descr2', lambda: type(T.__dict__['encoding']).__name__)
u = T.__new__(T)
show('u.buffer', lambda: u.buffer)
show('u.closed', lambda: u.closed)
show('u.name', lambda: u.name)
show('u.fileno', lambda: u.fileno())
show('u.seekable', lambda: u.seekable())
show('u.readable', lambda: u.readable())
show('u.writable', lambda: u.writable())
show('u.isatty', lambda: u.isatty())
show('u.flush', lambda: u.flush())
show('u.detach', lambda: u.detach())
show('u.tell', lambda: u.tell())
show('u.truncate', lambda: u.truncate())
show('u.close', lambda: u.close())
show('u repr', lambda: repr(u))
t = T(io.BytesIO(b'abc'), encoding='utf-8')
show('t.buffer', lambda: type(t.buffer).__name__)
bb = t.detach()
show('detached.buffer', lambda: t.buffer)
show('detached.closed', lambda: t.closed)
show('detached.name', lambda: t.name)
show('detached.fileno', lambda: t.fileno())
show('detached.seekable', lambda: t.seekable())
show('detached.readable', lambda: t.readable())
show('detached.writable', lambda: t.writable())
show('detached.isatty', lambda: t.isatty())
show('detached.detach', lambda: t.detach())
show('detached.flush', lambda: t.flush())
show('detached.close', lambda: t.close())
show('detached.truncate', lambda: t.truncate())
show('detached.repr', lambda: repr(t))
t = T(io.BytesIO(b'abc'), encoding='utf-8')
show('chunk del', lambda: delattr(t, '_CHUNK_SIZE'))
show('chunk set', lambda: setattr(t, '_CHUNK_SIZE', 0))
show('chunk set s', lambda: setattr(t, '_CHUNK_SIZE', 'a'))
show('chunk get', lambda: t._CHUNK_SIZE)
class S(T): pass
s = S(io.BytesIO(b'abc'), encoding='utf-8')
show('chunk del sub', lambda: delattr(s, '_CHUNK_SIZE'))
show('buffer set', lambda: setattr(t, 'buffer', 1))
show('buffer del', lambda: delattr(t, 'buffer'))

# detach during flush: buffer.flush detaches the wrapper
class B(io.BytesIO):
    wrapper = None
    def flush(self):
        if self.wrapper is not None:
            w, self.wrapper = self.wrapper, None
            w.detach()
        return super().flush()
b = B()
w = T(b, encoding='utf-8')
b.wrapper = w
w.write('x')
show('detach reentrant', lambda: w.detach())
show('after', lambda: w.buffer)

# empty write with write_through counts buffer.write calls
class W(io.BufferedIOBase):
    def __init__(self): self.calls = []
    def writable(self): return True
    def write(self, b):
        self.calls.append(bytes(b)); return len(b)
    def flush(self): self.calls.append('flush')
w = W()
t = T(w, encoding='utf-8', write_through=True)
t.write('')
t.write('a')
t.write('')
show('calls', lambda: w.calls)
w = W()
t = T(w, encoding='utf-8', line_buffering=True)
t.write('')
t.write('\n')
t.write('')
show('calls2', lambda: w.calls)
w = W()
t = T(w, encoding='utf-8')
t.write('')
t.flush()
show('calls3', lambda: w.calls)
# newline translation giving empty? encoder with replace
w = W()
t = T(w, encoding='utf-16', write_through=True)
t.write('')
show('calls4', lambda: w.calls)
`)
}

// TestIOBufferedClosedAndDetach checks the Buffered classes: an error of raw.closed is raised, close and detach after a reentrant detach, and BufferedRWPair.__init__ run twice.
func TestIOBufferedClosedAndDetach(t *testing.T) {
	checkSameAsCPython(t, `
import io
def show(label, f):
    try:
        print(label, repr(f()))
    except BaseException as e:
        print(label, type(e).__name__, e)

# raw whose .closed raises
class Raw(io.RawIOBase):
    boom = False
    def readable(self): return True
    def writable(self): return True
    def seekable(self): return False
    def readinto(self, b): return 0
    def write(self, b): return len(b)
    @property
    def closed(self):
        if self.boom: raise RuntimeError('closed boom')
        return False
    def flush(self): pass
r = Raw()
for cls in (io.BufferedReader, io.BufferedWriter, io.BufferedRandom):
    r = Raw()
    try:
        b = cls(r)
    except Exception as e:
        print(cls.__name__, 'init', type(e).__name__, e); continue
    r.boom = True
    for name, args in [('read', ()), ('read1', ()), ('peek', ()), ('readinto', (bytearray(2),)), ('readline', ()), ('write', (b'x',)), ('flush', ()), ('close', ()), ('truncate', ()), ('tell', ()), ('seek', (0,))]:
        if hasattr(b, name):
            show(cls.__name__ + '.' + name, lambda: getattr(b, name)(*args))
    r.boom = False

# close: flush detaches
class Raw2(io.RawIOBase):
    def writable(self): return True
    def readable(self): return True
    def write(self, b): return len(b)
    def readinto(self, b): return 0
holder = []
class BW(io.BufferedWriter):
    def flush(self):
        if holder:
            holder.pop().detach()
        return super().flush()
bw = BW(Raw2())
holder.append(bw)
show('close/detach', lambda: bw.close())
show('closed', lambda: bw.closed)
bw = BW(Raw2())
holder.append(bw)
show('detach/detach', lambda: bw.detach())
show('after', lambda: bw.closed)

# detach during raw call: raw.flush calls detach (holds lock)
bw2 = None
class Raw3(io.RawIOBase):
    def writable(self): return True
    def write(self, b):
        try: bw2.detach()
        except BaseException as e: print('reentrant detach', type(e).__name__, e)
        return len(b)
bw2 = io.BufferedWriter(Raw3(), buffer_size=4)
show('write', lambda: bw2.write(b'abcdefgh'))
# rwpair reinit
a = io.BufferedReader(io.BytesIO(b'x'))
class W(io.RawIOBase):
    def writable(self): return True
    def write(self, b): return len(b)
class Rd(io.RawIOBase):
    def readable(self): return True
    def readinto(self, b): return 0
p = io.BufferedRWPair(Rd(), W())
r1, w1 = p.read, p.write
p.__init__(Rd(), W())
show('pair reinit', lambda: p.read(1))
class BadW(io.RawIOBase):
    def writable(self): return False
show('pair bad', lambda: p.__init__(Rd(), BadW()))
show('pair still works', lambda: p.read(1))
`)
}

// TestSQLiteConnectArguments checks sqlite3: keyword-only and positional-only parameters of connect and Connection, the signatures, autocommit, Cursor.row_factory and arraysize, no weakrefs to cursors, and SQLITE_KEYWORDS.
func TestSQLiteConnectArguments(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3, warnings, weakref
warnings.simplefilter('error', DeprecationWarning)
warnings.simplefilter('ignore', ResourceWarning)
def show(label, f):
    try:
        print(label, repr(f()))
    except BaseException as e:
        print(label, type(e).__name__, e)

show('connect pos', lambda: sqlite3.connect(':memory:', 5.0))
show('connect pos3', lambda: sqlite3.connect(':memory:', 5.0, 0, None, True, sqlite3.Connection))
show('connect kw', lambda: sqlite3.connect(':memory:', timeout=1.0).close())
show('Connection pos', lambda: sqlite3.Connection(':memory:', 5.0))
show('Connection pos0', lambda: sqlite3.Connection())
show('Connection kw', lambda: sqlite3.Connection(':memory:', timeout=2, check_same_thread=False).close())
show('connect nodb', lambda: sqlite3.connect())
class C(sqlite3.Connection):
    pass
show('factory kw', lambda: type(sqlite3.connect(':memory:', factory=C)).__name__)
show('connect sig', lambda: sqlite3.connect.__text_signature__)
show('connect doc', lambda: sqlite3.connect.__doc__)
show('Connection doc', lambda: sqlite3.Connection.__doc__[:30])
c = sqlite3.connect(':memory:')
f = lambda x: x
show('create_function kw', lambda: c.create_function(name='f', narg=1, func=f))
show('create_function ok', lambda: c.create_function('f', 1, f))
show('create_function det', lambda: c.create_function('g', 1, f, deterministic=True))
show('create_function badname', lambda: c.create_function(1, 1, f))
show('create_function sig', lambda: c.create_function.__text_signature__)
show('create_function doc', lambda: c.create_function.__doc__)
show('create_aggregate kw', lambda: c.create_aggregate(name='f', n_arg=1, aggregate_class=object))
show('create_aggregate badname', lambda: c.create_aggregate(1, 1, object))
show('create_aggregate sig', lambda: c.create_aggregate.__text_signature__)
show('create_aggregate doc', lambda: c.create_aggregate.__doc__)
show('set_authorizer kw', lambda: c.set_authorizer(authorizer_callback=None))
show('set_authorizer', lambda: c.set_authorizer(None))
show('set_authorizer sig', lambda: (c.set_authorizer.__text_signature__, c.set_authorizer.__doc__))
show('progress kw', lambda: c.set_progress_handler(progress_handler=None, n=1))
show('progress mixed', lambda: c.set_progress_handler(None, n=1))
show('progress', lambda: c.set_progress_handler(None, 1))
show('progress sig', lambda: (c.set_progress_handler.__text_signature__, c.set_progress_handler.__doc__))
show('trace kw', lambda: c.set_trace_callback(trace_callback=None))
show('trace', lambda: c.set_trace_callback(None))
show('trace sig', lambda: (c.set_trace_callback.__text_signature__, c.set_trace_callback.__doc__))
show('execute sig', lambda: (c.execute.__text_signature__, c.execute.__doc__))
show('autocommit big', lambda: sqlite3.connect(':memory:', autocommit=2**70))
show('autocommit big2', lambda: sqlite3.connect(':memory:', autocommit=-2**70))
show('autocommit neg', lambda: sqlite3.connect(':memory:', autocommit=-1).autocommit)
show('autocommit set', lambda: setattr(c, 'autocommit', 2**70))
show('autocommit del', lambda: delattr(c, 'autocommit'))
show('autocommit bad', lambda: setattr(c, 'autocommit', 5))
show('autocommit float', lambda: sqlite3.connect(':memory:', autocommit=1.5))
# cursor
cur = c.cursor()
show('weakrefs', lambda: weakref.getweakrefcount(cur))
show('rowfactory', lambda: cur.row_factory)
show('rowfactory del', lambda: delattr(cur, 'row_factory'))
cur.row_factory = sqlite3.Row
show('rowfactory set', lambda: cur.row_factory)
show('rf type', lambda: type(type(cur).row_factory).__name__)
show('arraysize del', lambda: delattr(cur, 'arraysize'))
show('arraysize bad', lambda: setattr(cur, 'arraysize', 'x'))
show('arraysize neg', lambda: setattr(cur, 'arraysize', -1))
show('arraysize', lambda: cur.arraysize)
show('arraysize ok', lambda: (setattr(cur, 'arraysize', 5), cur.arraysize))
for i in range(250):
    c.cursor()
show('cursors attr', lambda: hasattr(c, 'cursors'))
# keywords
show('SQLITE_KEYWORDS', lambda: (type(sqlite3.SQLITE_KEYWORDS).__name__, len(sqlite3.SQLITE_KEYWORDS) > 100, 'SELECT' in sqlite3.SQLITE_KEYWORDS, all(type(k) is str for k in sqlite3.SQLITE_KEYWORDS)))
show('has', lambda: hasattr(sqlite3, 'SQLITE_KEYWORDS'))
`)
}

// TestSQLiteBlobSlicesAndRowHash checks sqlite3: Blob slices with a negative step and Row.__hash__ of unhashable data.
func TestSQLiteBlobSlicesAndRowHash(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3
def show(label, f):
    try:
        print(label, repr(f()))
    except BaseException as e:
        print(label, type(e).__name__, e)

c = sqlite3.connect(':memory:')
c.execute('create table t(b blob)')
c.execute('insert into t values (zeroblob(10))')
blob = c.blobopen('t', 'b', 1)
blob[:] = bytes(range(10))
show('slice', lambda: blob[1:8:2])
show('neg step', lambda: blob[8:1:-2])
show('neg step full', lambda: blob[::-1])
show('neg step empty', lambda: blob[1:8:-1])
show('neg step -1', lambda: blob[5:2:-1])
show('set neg', lambda: blob.__setitem__(slice(8, 1, -2), b'abcd'))
show('set neg wrongsize', lambda: blob.__setitem__(slice(8, 1, -2), b'ab'))
show('set neg empty', lambda: blob.__setitem__(slice(1, 8, -1), b''))
show('set step2', lambda: blob.__setitem__(slice(0, 10, 3), b'wxyz'))
show('after', lambda: blob[:])
show('set step 1 byte', lambda: blob.__setitem__(slice(2, 3, 2), b'Q'))
show('after2', lambda: blob[:])
show('read', lambda: blob.read(3))
show('read single', lambda: blob[4])
show('read oob', lambda: blob[20])
show('seek', lambda: (blob.seek(2), blob.tell(), blob.read(0)))
show('write long', lambda: blob.write(b'x' * 20))
# readonly blob write error
rb = c.blobopen('t', 'b', 1, readonly=True)
show('ro write', lambda: rb.write(b'x'))
show('ro setitem', lambda: rb.__setitem__(0, 1))
show('ro slice', lambda: rb.__setitem__(slice(0, 4, 2), b'xy'))
# the invalidated blob: error from code
c.execute('update t set b = zeroblob(2)')
show('invalid read', lambda: blob.read(1))
show('invalid write', lambda: blob.write(b'z'))
show('invalid item', lambda: blob[0])
show('invalid slice', lambda: blob[0:2])
show('invalid setitem', lambda: blob.__setitem__(0, 1))
# row hash
c.text_factory = lambda b: [b]
c.row_factory = sqlite3.Row
r = c.execute("select 'x' as a").fetchone()
show('row hash unhashable', lambda: hash(r))
c.text_factory = str
r = c.execute("select 'x' as a, 2 as b").fetchone()
show('row hash', lambda: hash(r) == hash(c.execute("select 'x' as a, 2 as b").fetchone()))
show('row hash set', lambda: len({r, c.execute("select 'x' as a, 2 as b").fetchone()}))
`)
}

// TestSignalPthreadKillAndTermiosWinsize checks signal.pthread_kill with a thread id that is out of range, sigtimedwait docstring, and tcsetwinsize with a sequence whose items raise.
func TestSignalPthreadKillAndTermiosWinsize(t *testing.T) {
	checkSameAsCPython(t, `
import signal, threading, termios, warnings, sys
def show(label, f):
    try:
        print(label, repr(f()))
    except BaseException as e:
        print(label, type(e).__name__, e)

show('sigtimedwait doc', lambda: signal.sigtimedwait.__doc__)
tid = threading.get_ident()
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always')
    show('pk0', lambda: signal.pthread_kill(tid, 0))
    show('pk big', lambda: signal.pthread_kill(tid + 2**64, 0))
    show('pk big2', lambda: signal.pthread_kill(tid + 2**100, 0))
    print([(x.category.__name__, str(x.message)) for x in w])
with warnings.catch_warnings():
    warnings.simplefilter('error')
    show('pk big err', lambda: signal.pthread_kill(tid + 2**64, 0))
# POSIX leaves a thread id that was never created undefined: glibc dereferences
# (pthread_t)-1 and crashes CPython, while darwin documents ESRCH. Test it only
# where it is defined.
if sys.platform == 'darwin':
    show('pk neg', lambda: signal.pthread_kill(-1, 0))
show('pk float', lambda: signal.pthread_kill(1.5, 0))
show('pk str', lambda: signal.pthread_kill('a', 0))
class Idx:
    def __index__(s): return tid
show('pk index', lambda: signal.pthread_kill(Idx(), 0))
show('pk badsig', lambda: signal.pthread_kill(tid, 2**40))
show('pk nargs', lambda: signal.pthread_kill(tid))
show('pk doc', lambda: signal.pthread_kill.__text_signature__)

class Seq:
    def __init__(s, items): s.items = items
    def __len__(s): return 2
    def __getitem__(s, i):
        v = s.items[i]
        if isinstance(v, BaseException): raise v
        return v
show('ws0 raises', lambda: termios.tcsetwinsize(0, Seq([RuntimeError('first'), 1])))
show('ws1 raises', lambda: termios.tcsetwinsize(0, Seq([1, RuntimeError('second')])))
show('ws str', lambda: termios.tcsetwinsize(0, Seq(['a', 1])))
show('ws notseq', lambda: termios.tcsetwinsize(0, 5))
show('ws size', lambda: termios.tcsetwinsize(0, (1, 2, 3)))
class Short:
    def __len__(s): return 2
    def __getitem__(s, i): raise IndexError('nope')
show('ws short', lambda: termios.tcsetwinsize(0, Short()))
`)
}

// TestPyErrCheckSignalsRaisesAsyncExc checks that PyErr_CheckSignals raises
// the exception that PyThreadState_SetAsyncExc asked the thread for, as
// the eval loop does at its next check (Modules/signalmodule.c).
func TestPyErrCheckSignalsRaisesAsyncExc(t *testing.T) {
	g := newGILTest(t)
	if e := g.run(g.ts, "class Stop(Exception):\n    pass\n"); e != "" {
		t.Fatal(e)
	}
	stop := g.get("Stop")
	if n := PyThreadState_SetAsyncExc(g.ts, g.ts.threadId, stop); n != 1 {
		t.Fatalf("SetAsyncExc = %d", n)
	}
	if PyErr_CheckSignals(g.ts) != -1 {
		t.Fatal("PyErr_CheckSignals did not report the asynchronous exception")
	}
	exc := PyErr_GetRaisedException(g.ts)
	if exc.IsNULL() || !PyObject_TypeCheck(exc, asType(stop)) {
		t.Fatalf("PyErr_CheckSignals raised %v, want Stop", exc)
	}
	if PyErr_CheckSignals(g.ts) != 0 {
		t.Fatal("the asynchronous exception was raised twice")
	}
}
