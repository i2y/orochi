//go:build darwin || linux

package vm

import "testing"

// posixDocs is Python code that shows the docstrings and signatures of the
// functions names of posix.
const posixDocs = `
def docs(*names):
    for name in names:
        f = getattr(posix, name, None)
        show('doc ' + name, lambda: (f.__name__, f.__doc__, f.__text_signature__, f.__module__))
`

// TestPosixVectorIO compares readv, writev, pwrite, preadv and pwritev with
// CPython's.
func TestPosixVectorIO(t *testing.T) {
	checkPosixProgram(t, posixDocs+`
import array, sys
posix.chdir(D)
docs('readv', 'writev', 'pwrite', 'preadv', 'pwritev')
fd = posix.open('f', posix.O_RDWR | posix.O_CREAT)
ro = posix.open('f', posix.O_RDONLY)
wo = posix.open('f', posix.O_WRONLY)
def content():
    return posix.pread(fd, 1000, 0)

show('writev', posix.writev, fd, [b'abc', b'', bytearray(b'defg'), memoryview(b'xhix')[1:3]])
show('content', content)
show('writev array', posix.writev, fd, (array.array('H', [1, 2]),))
show('writev empty', posix.writev, fd, [])
show('writev empty tuple', posix.writev, fd, ())
show('writev empty bytes', posix.writev, fd, [b''])
show('writev str', posix.writev, fd, 'abc')
show('writev item str', posix.writev, fd, [b'a', 'b'])
show('writev bytes', posix.writev, fd, b'abc')
show('writev int', posix.writev, fd, 3)
show('writev set', posix.writev, fd, {b'a'})
show('writev iter', posix.writev, fd, iter([b'a']))
show('writev generator', posix.writev, fd, (b for b in [b'a']))
show('writev discontiguous', posix.writev, fd, [memoryview(b'abcdef')[::2]])
show('writev read-only fd', posix.writev, ro, [b'a'])
show('writev bad fd', posix.writev, 9999, [b'a'])
show('writev fd -1', posix.writev, -1, [b'a'])
show('writev fd -1 str', posix.writev, -1, 'a')
show('writev fd str', posix.writev, 'x', [b'a'])
show('writev fd float', posix.writev, 1.5, [b'a'])
show('writev fd big', posix.writev, 2**40, [b'a'])
show('writev fd None', posix.writev, None, [b'a'])
show('writev one', posix.writev, fd)
show('writev three', posix.writev, fd, [], 1)
show('writev keyword', lambda: posix.writev(fd, buffers=[]))
show('writev 1024', posix.writev, fd, [b'x'] * 1024)
show('writev 1025', posix.writev, fd, [b'x'] * 1025)

class Seq:
    def __init__(self, n, items):
        self.n, self.items = n, items
    def __len__(self):
        return self.n
    def __getitem__(self, i):
        if isinstance(self.items, Exception):
            raise self.items
        return self.items[i]
show('writev seq', posix.writev, fd, Seq(2, [b'one', b'two', b'three']))
show('writev seq short', posix.writev, fd, Seq(3, [b'one', b'two']))
show('writev seq raises', posix.writev, fd, Seq(3, KeyError('no')))
show('writev seq len raises', posix.writev, fd, Seq(-1, []))
show('writev seq len type', posix.writev, fd, Seq('a', []))
show('buffer free after an error', lambda: (lambda b: [show('w', posix.writev, fd, [b, 'x']), b.append(1), b])(bytearray(b'a')))

posix.ftruncate(fd, 0)
posix.lseek(fd, 0, 0)
show('pwrite', posix.pwrite, fd, b'0123456789', 0)
show('pwrite at', posix.pwrite, fd, b'xy', 4)
show('pwrite position', posix.lseek, fd, 0, 1)
show('content', content)
show('pwrite past', posix.pwrite, fd, bytearray(b'zz'), 14)
show('content', content)
show('pwrite empty', posix.pwrite, fd, b'', 100)
show('pwrite negative', posix.pwrite, fd, b'a', -1)
show('pwrite str', posix.pwrite, fd, 'a', 0)
show('pwrite offset str', posix.pwrite, fd, b'a', 'x')
show('pwrite offset float', posix.pwrite, fd, b'a', 1.5)
show('pwrite offset None', posix.pwrite, fd, b'a', None)
show('pwrite offset big', posix.pwrite, fd, b'a', 2**64)
show('pwrite offset max', posix.pwrite, fd, b'a', 2**63 - 1)
show('pwrite two', posix.pwrite, fd, b'a')
show('pwrite read-only', posix.pwrite, ro, b'a', 0)
show('pwrite bad fd', posix.pwrite, 9999, b'a', 0)
show('pwrite keyword', lambda: posix.pwrite(fd, b'a', offset=0))
r, w = posix.pipe()
show('pwrite pipe', posix.pwrite, w, b'a', 0)

posix.lseek(fd, 0, 0)
def read(f, sizes, *args, **kw):
    bufs = [bytearray(b'-' * n) for n in sizes]
    return f(fd, bufs, *args, **kw), bufs
show('readv', read, posix.readv, [3, 0, 5])
show('readv position', posix.lseek, fd, 0, 1)
show('readv end', read, posix.readv, [5, 5])
show('readv at end', read, posix.readv, [5, 5])
show('readv none', read, posix.readv, [])
show('readv bytes item', posix.readv, fd, [b'abc'])
show('readv read-only item', posix.readv, fd, [memoryview(b'abc')])
show('readv str', posix.readv, fd, 'abc')
show('readv int', posix.readv, fd, 5)
show('readv bytearray', posix.readv, fd, bytearray(3))
show('readv write-only fd', posix.readv, wo, [bytearray(3)])
show('readv bad fd', posix.readv, 9999, [bytearray(3)])
show('readv one', posix.readv, fd)
show('readv 1025', read, lambda *a: (posix.readv(*a), None)[1], [1] * 1025)
a = array.array('i', [0, 0])
show('readv array', lambda: (posix.pwritev(fd, [array.array('i', [7, 8])], 0), posix.lseek(fd, 0, 0), posix.readv(fd, [a]), a))

posix.pwrite(fd, b'0123456789', 0)
posix.lseek(fd, 1, 0)
show('preadv', read, posix.preadv, [3, 2], 2)
show('preadv position', posix.lseek, fd, 0, 1)
show('preadv flags 0', read, posix.preadv, [3, 2], 2, 0)
show('preadv end', read, posix.preadv, [3, 2], 1000)
show('preadv negative', read, posix.preadv, [3, 2], -2)
show('preadv none', read, posix.preadv, [], 0)
show('preadv two', posix.preadv, fd, [])
show('preadv five', posix.preadv, fd, [], 0, 0, 0)
show('preadv str', posix.preadv, fd, 'abc', 0)
show('preadv int', posix.preadv, fd, 5, 0)
show('preadv offset str', posix.preadv, fd, [], 'x')
show('preadv flags str', posix.preadv, fd, [], 0, 'x')
show('preadv flags big', posix.preadv, fd, [], 0, 2**40)
show('preadv bytes item', posix.preadv, fd, [b'abc'], 0)
show('preadv bad fd', posix.preadv, 9999, [bytearray(1)], 0)
show('preadv pipe', posix.preadv, r, [bytearray(1)], 0)
show('pwritev', posix.pwritev, fd, [b'AB', b'', b'CD'], 3)
show('content', content)
show('pwritev flags 0', posix.pwritev, fd, [b'EF'], 0, 0)
show('content', content)
show('pwritev position', posix.lseek, fd, 0, 1)
show('pwritev none', posix.pwritev, fd, [], 0)
show('pwritev negative', posix.pwritev, fd, [b'a'], -2)
show('pwritev two', posix.pwritev, fd, [])
show('pwritev str', posix.pwritev, fd, 'abc', 0)
show('pwritev int', posix.pwritev, fd, 5, 0)
show('pwritev offset float', posix.pwritev, fd, [], 1.5)
show('pwritev read-only', posix.pwritev, ro, [b'a'], 0)
show('pwritev bad fd', posix.pwritev, 9999, [b'a'], 0)
show('pwritev pipe', posix.pwritev, w, [b'a'], 0)
if sys.platform == 'darwin':
    # Linux's results depend on the file system and the kernel.
    show('preadv flags', posix.preadv, fd, [bytearray(1)], 0, 1)
    show('preadv flags str buffers', posix.preadv, fd, 5, 0, 1)
    show('preadv flags bad item', posix.preadv, fd, [1], 0, 1)
    show('pwritev flags', posix.pwritev, fd, [b'a'], 0, 1)
    show('pwritev flags negative', posix.pwritev, fd, [b'a'], 0, -1)

show('writev pipe', posix.writev, w, [b'hello ', b'world'])
bufs = [bytearray(4), bytearray(100)]
show('readv pipe', lambda: (posix.readv(r, bufs), bufs[0], bytes(bufs[1][:7])))
posix.set_blocking(r, False)
show('readv pipe empty', posix.readv, r, [bytearray(1)])
posix.close(w)
show('readv pipe closed', posix.readv, r, [bytearray(1)])
`, nil)
}

// TestPosixVectorIOInterrupted checks that a signal interrupts a readv that
// waits, as it does in CPython: the handler runs, and the call goes on, or
// ends with the exception of the handler.
func TestPosixVectorIOInterrupted(t *testing.T) {
	checkSameAsCPython(t, `
import os, signal, threading
r, w = os.pipe()
calls = []
def handler(signum, frame):
    calls.append(signum)
    if len(calls) == 1:
        os.write(w, b'data')
    else:
        raise ZeroDivisionError('handler')
old = signal.signal(signal.SIGALRM, handler)
try:
    b = bytearray(10)
    signal.setitimer(signal.ITIMER_REAL, 0.05)
    print(os.readv(r, [b]), b, len(calls))
    signal.setitimer(signal.ITIMER_REAL, 0.05)
    try:
        print(os.readv(r, [b]))
    except ZeroDivisionError as e:
        print('raised', e, len(calls))
finally:
    signal.setitimer(signal.ITIMER_REAL, 0)
    signal.signal(signal.SIGALRM, old)
    os.close(r)
    os.close(w)
`)
}
