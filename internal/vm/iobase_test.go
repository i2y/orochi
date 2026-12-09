//go:build io_pending

// orochi: this file of the _io module builds only with -tags io_pending
// until the names it needs from other files exist (see the module's
// report), so that the package builds without it.

package vm

// Differential tests of iobase.go (see iomodule_test.go's helpers):
// _IOBase and _RawIOBase, called directly and through Python subclasses.
//
// Left out: the finalization (iobase_finalize closes an object that is
// collected while open, and reports the errors of its close), which
// orochi does not run (see iobase.go's header).

import "testing"

// TestIOBase compares the methods of _IOBase itself: the unsupported
// operations, the checks, the closed state and the context manager.
func TestIOBase(t *testing.T) {
	ioCheckProgram(t, `
b = _io._IOBase()
show('seek', lambda: b.seek(0))
show('seek(0, 1)', lambda: b.seek(0, 1))
show('seek()', lambda: b.seek())
show('tell', lambda: b.tell())
show('truncate', lambda: b.truncate())
show('truncate(1)', lambda: b.truncate(1))
show('fileno', lambda: b.fileno())
show('flush', lambda: b.flush())
show('flush(1)', lambda: b.flush(1))
show('readable', lambda: b.readable())
show('writable', lambda: b.writable())
show('seekable', lambda: b.seekable())
show('isatty', lambda: b.isatty())
show('closed', lambda: b.closed)
show('_checkClosed', lambda: b._checkClosed())
show('_checkClosed(1)', lambda: b._checkClosed(1))
show('_checkReadable', lambda: b._checkReadable())
show('_checkWritable', lambda: b._checkWritable())
show('_checkSeekable', lambda: b._checkSeekable())
show('_checkReadable(True)', lambda: b._checkReadable(True))
show('readline', lambda: b.readline())
show('readlines', lambda: b.readlines())
show('writelines', lambda: b.writelines([b'a']))
show('writelines([])', lambda: b.writelines([]))
show('writelines(1)', lambda: b.writelines(1))
show('iter', lambda: iter(b) is b)
show('next', lambda: next(b))
show('enter', lambda: b.__enter__() is b)
show('dict', lambda: b.__dict__)
b.attr = 1
show('dict after', lambda: b.__dict__)
show('exit', lambda: b.__exit__(None, None, None))
show('closed after exit', lambda: b.closed)
show('exit closed', lambda: b.__exit__(None, None, None))
show('close again', lambda: b.close())
show('enter closed', lambda: b.__enter__())
show('iter closed', lambda: iter(b))
show('next closed', lambda: next(b))
show('flush closed', lambda: b.flush())
show('readline closed', lambda: b.readline())
show('readlines closed', lambda: b.readlines())
show('writelines closed', lambda: b.writelines([]))
show('_checkClosed closed', lambda: b._checkClosed())
show('seek closed', lambda: b.seek(0))
show('fileno closed', lambda: b.fileno())
show('isatty closed', lambda: b.isatty())
show('readable closed', lambda: b.readable())
show('IOBase(1)', lambda: _io._IOBase(1))
show('IOBase(x=1)', lambda: _io._IOBase(x=1))
c = _io._IOBase()
with c as w:
    show('with', lambda: (w is c, c.closed))
show('after with', lambda: c.closed)
d = _io._IOBase()
try:
    with d:
        raise KeyError('k')
except KeyError as e:
    show('with raises', lambda: (repr(e), d.closed))
`)
}

// TestIOBaseSubclass compares the methods of _IOBase that call the
// methods a subclass defines: readline through read and peek, readlines,
// iteration, writelines, close with a failing flush, and the checks that
// call readable, writable and seekable.
func TestIOBaseSubclass(t *testing.T) {
	ioCheckProgram(t, `
class Lines(_io._IOBase):
    def __init__(self, data, chunk=1):
        self.data = data
        self.pos = 0
        self.calls = []
    def read(self, n=-1):
        self.calls.append(n)
        if n < 0:
            n = len(self.data) - self.pos
        r = self.data[self.pos:self.pos + n]
        self.pos += len(r)
        return r
    def readable(self):
        return True

class Peek(Lines):
    def peek(self, n=0):
        self.calls.append(('peek', n))
        return self.data[self.pos:self.pos + 3]

for cls in [Lines, Peek]:
    name = cls.__name__
    r = cls(b'ab\ncd\n\nlast')
    show(name + ' readline', lambda: (r.readline(), r.calls))
    r.calls = []
    show(name + ' readline(1)', lambda: (r.readline(1), r.calls))
    r.calls = []
    show(name + ' readline(0)', lambda: (r.readline(0), r.calls))
    show(name + ' readline(None)', lambda: r.readline(None))
    show(name + ' readline(-1)', lambda: r.readline(-1))
    show(name + ' readline(x)', lambda: r.readline('x'))
    show(name + ' readline(1.0)', lambda: r.readline(1.0))
    show(name + ' readline(1, 2)', lambda: r.readline(1, 2))
    show(name + ' readlines', lambda: r.readlines())
    r.pos = 0
    show(name + ' readlines(1)', lambda: r.readlines(1))
    r.pos = 0
    show(name + ' readlines(4)', lambda: r.readlines(4))
    r.pos = 0
    show(name + ' readlines(0)', lambda: r.readlines(0))
    r.pos = 0
    show(name + ' readlines(None)', lambda: r.readlines(None))
    show(name + ' readlines(x)', lambda: r.readlines('x'))
    r.pos = 0
    show(name + ' iter', lambda: [x for x in r])
    show(name + ' next at end', lambda: next(r))
    show(name + ' _checkReadable', lambda: r._checkReadable())
    show(name + ' _checkWritable', lambda: r._checkWritable())

class BadRead(_io._IOBase):
    def __init__(self, result):
        self.result = result
    def read(self, n=-1):
        return self.result

class BadPeek(BadRead):
    def peek(self, n=0):
        return self.result

for result in ['str', 1, None, bytearray(b'x\n')]:
    show('read returns ' + repr(result), lambda: BadRead(result).readline())
    show('peek returns ' + repr(result), lambda: BadPeek(result).readline())

class Fail(_io._IOBase):
    def read(self, n=-1):
        raise KeyError('read failed')
show('read raises', lambda: Fail().readline())

class W(_io._IOBase):
    def __init__(self):
        self.log = []
    def write(self, b):
        self.log.append(b)
        return len(b)
w = W()
show('writelines', lambda: (w.writelines([b'a', b'bc', 'str', 1]), w.log))
show('writelines iter', lambda: (w.writelines(iter([b'x'])), w.log))
show('writelines gen', lambda: (w.writelines(b for b in [b'g']), w.log))
show('writelines non-iterable', lambda: w.writelines(None))

class WFail(_io._IOBase):
    def write(self, b):
        raise ValueError('write failed: ' + repr(b))
show('writelines raises', lambda: WFail().writelines([b'1', b'2']))

class Flush(_io._IOBase):
    def flush(self):
        raise KeyError('flush failed')
fl = Flush()
show('close with failing flush', lambda: fl.close())
show('closed after failing flush', lambda: fl.closed)
show('close again', lambda: fl.close())

class Checks(_io._IOBase):
    def readable(self):
        return 1
    def writable(self):
        return False
    def seekable(self):
        return 'yes'
k = Checks()
show('_checkReadable int', lambda: k._checkReadable())
show('_checkWritable False', lambda: k._checkWritable())
show('_checkSeekable str', lambda: k._checkSeekable())

class Closed(_io._IOBase):
    closed = True
cl = Closed()
show('closed attribute', lambda: cl._checkClosed())
show('closed attribute flush', lambda: cl.flush())
show('closed attribute enter', lambda: cl.__enter__())
show('closed attribute readline', lambda: cl.readline())

class ClosedRaises(_io._IOBase):
    @property
    def closed(self):
        raise KeyError('closed failed')
show('closed raises', lambda: ClosedRaises()._checkClosed())
show('closed raises iter', lambda: iter(ClosedRaises()))

class ClosedStr(_io._IOBase):
    closed = 'yes'
show('closed str', lambda: ClosedStr()._checkClosed())

class Tell(_io._IOBase):
    def seek(self, pos, whence=0):
        return (pos, whence)
show('tell calls seek', lambda: Tell().tell())
`)
}

// TestRawIOBase compares _RawIOBase's read and readall over readinto and
// read, with the results that are errors.
func TestRawIOBase(t *testing.T) {
	ioCheckProgram(t, `
class Chunks(_io._RawIOBase):
    def __init__(self, chunks):
        self.chunks = list(chunks)
    def readinto(self, b):
        if not self.chunks:
            return 0
        c = self.chunks.pop(0)
        if c is None or isinstance(c, (int, str)):
            return c
        b[:len(c)] = c
        return len(c)
    def readable(self):
        return True

show('read(3)', lambda: Chunks([b'ab', b'cd']).read(3))
show('read(0)', lambda: Chunks([b'ab']).read(0))
show('read()', lambda: Chunks([b'ab', b'cd', b'']).read())
show('read(-1)', lambda: Chunks([b'ab', b'cd']).read(-1))
show('read(None)', lambda: Chunks([b'ab', b'cd']).read(None))
show('readall', lambda: Chunks([b'ab', b'c', b'def']).readall())
show('readall None first', lambda: Chunks([None]).readall())
show('readall None after data', lambda: Chunks([b'ab', None]).readall())
show('read None', lambda: Chunks([None]).read(2))
show('read too many', lambda: Chunks([5]).read(2))
show('read negative', lambda: Chunks([-1]).read(2))
show('read str result', lambda: Chunks(['x']).read(2))
show('read(x)', lambda: Chunks([]).read('x'))
show('read(1.0)', lambda: Chunks([]).read(1.0))
show('read(1, 2)', lambda: Chunks([]).read(1, 2))
show('readline', lambda: Chunks([b'a', b'b', b'\n', b'c']).readline())
show('readlines', lambda: Chunks([b'a', b'\n', b'c']).readlines())
show('iter', lambda: [x for x in Chunks([b'x', b'\n', b'y'])])

class Reads(_io._RawIOBase):
    def __init__(self, chunks):
        self.chunks = list(chunks)
    def read(self, n=-1):
        if not self.chunks:
            return b''
        return self.chunks.pop(0)
show('readall over read', lambda: Reads([b'ab', b'cd']).readall())
show('readall read None', lambda: Reads([None]).readall())
show('readall read None after data', lambda: Reads([b'ab', None]).readall())
show('readall read str', lambda: Reads(['ab']).readall())
show('readall read bytearray', lambda: Reads([b'ab']).readall())

r = _io._RawIOBase()
show('read', lambda: r.read(1))
show('read()', lambda: r.read())
show('readall', lambda: r.readall())
show('readinto', lambda: r.readinto(b''))
show('write', lambda: r.write(b''))
show('readinto no args', lambda: r.readinto())
show('write no args', lambda: r.write())
show('mro', lambda: _io._RawIOBase.__mro__)
`)
}
