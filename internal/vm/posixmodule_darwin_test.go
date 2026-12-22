package vm

import "testing"

// TestPosixChflags compares chflags and lchflags with CPython's.
func TestPosixChflags(t *testing.T) {
	checkPosixProgram(t, posixDocs+`
import stat
posix.chdir(D)
docs('chflags', 'lchflags')
posix.close(posix.open('f', posix.O_RDWR | posix.O_CREAT))
posix.symlink('f', 'l')
posix.symlink('none', 'dangling')
def flags(*names):
    return [posix.lstat(n).st_flags for n in names or ('f', 'l')]
HID, NODUMP = stat.UF_HIDDEN, stat.UF_NODUMP
show('chflags', lambda: (posix.chflags('f', HID), flags()))
show('chflags link', lambda: (posix.chflags('l', NODUMP), flags()))
show('chflags nofollow', lambda: (posix.chflags('l', HID, follow_symlinks=False), flags()))
show('chflags positional', lambda: (posix.chflags('l', NODUMP, False), flags()))
show('chflags nofollow file', lambda: (posix.chflags('f', HID | NODUMP, follow_symlinks=0), flags()))
show('chflags keywords', lambda: (posix.chflags(path=b'f', flags=0, follow_symlinks=True), flags()))
show('lchflags', lambda: (posix.lchflags('l', HID), flags()))
show('lchflags file', lambda: (posix.lchflags('f', NODUMP), flags()))
show('lchflags keywords', lambda: (posix.lchflags(path='l', flags=0), flags()))
show('lchflags dir', lambda: (posix.lchflags('.', HID), flags('.')))
show('chflags dir', lambda: (posix.chflags('.', 0), flags('.')))
show('chflags high bits', lambda: (posix.chflags('f', 2**40 | HID), flags()))
show('lchflags high bits', lambda: (posix.lchflags('f', 2**40), flags()))
show('chflags system', posix.chflags, 'f', stat.SF_ARCHIVED)
show('lchflags system', posix.lchflags, 'l', stat.SF_ARCHIVED)
show('chflags -1', posix.chflags, 'f', -1)
show('immutable', lambda: (posix.chflags('f', stat.UF_IMMUTABLE), flags()))
show('unlink immutable', posix.unlink, 'f')
show('mutable', lambda: (posix.chflags('f', 0), flags()))
for f in (posix.chflags, posix.lchflags):
    n = f.__name__
    show(n + ' missing', f, 'nope', 0)
    show(n + ' missing bytes', f, b'nope', 0)
    show(n + ' dangling', f, 'dangling', 0)
    show(n + ' empty', f, '', 0)
    show(n + ' int', f, 3, 0)
    show(n + ' None', f, None, 0)
    show(n + ' nul', f, 'a\0b', 0)
    show(n + ' str', f, 'f', 'x')
    show(n + ' float', f, 'f', 1.5)
    show(n + ' one', f, 'f')
    show(n + ' none', f)
    show(n + ' four', f, 'f', 0, 1, 2)
    show(n + ' bad keyword', lambda: f('f', 0, foo=1))
import warnings
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always')
    show('chflags 2**64', posix.chflags, 'nope', 2**64)
    show('lchflags 2**70', posix.lchflags, 'nope', 2**70)
    show('warnings', lambda: [(x.category.__name__, str(x.message)) for x in w])
class B:
    def __bool__(self):
        raise KeyError('b')
show('chflags bool raises', lambda: posix.chflags('f', 0, follow_symlinks=B()))
show('lchflags in functions', lambda: 'HAVE_LCHFLAGS' in posix._have_functions)
`, nil)
}

// TestPosixSendfileDarwin compares sendfile, with headers and trailers,
// with CPython's.
func TestPosixSendfileDarwin(t *testing.T) {
	checkPosixProgram(t, posixDocs+`
posix.chdir(D)
docs('sendfile')
fd = posix.open('f', posix.O_RDWR | posix.O_CREAT)
posix.write(fd, bytes(range(65, 91)))
show('not a socket', posix.sendfile, fd, fd, 0, 1)
show('bad out', posix.sendfile, 9999, fd, 0, 1)
show('bad in', posix.sendfile, fd, 9999, 0, 1)
show('out -1', posix.sendfile, -1, fd, 0, 1)
show('count negative', posix.sendfile, fd, fd, 0, -1)
show('offset negative', posix.sendfile, fd, fd, -1, 1)
show('offset None', posix.sendfile, fd, fd, None, 1)
show('offset str', posix.sendfile, fd, fd, 'x', 1)
show('offset float', posix.sendfile, fd, fd, 1.5, 1)
show('count str', posix.sendfile, fd, fd, 0, 'x')
show('count big', posix.sendfile, fd, fd, 0, 2**64)
show('three', posix.sendfile, fd, fd, 0)
show('none', posix.sendfile)
show('eight', posix.sendfile, fd, fd, 0, 1, (), (), 0, 1)
show('headers int', posix.sendfile, fd, fd, 0, 1, 5)
show('headers None', lambda: posix.sendfile(fd, fd, 0, 1, headers=None))
show('headers str', posix.sendfile, fd, fd, 0, 1, ['x'])
show('trailers int', posix.sendfile, fd, fd, 0, 1, (), 5)
show('trailers str', posix.sendfile, fd, fd, 0, 1, (), ['x'])
show('flags str', posix.sendfile, fd, fd, 0, 1, (), (), 'x')
show('header too large', posix.sendfile, fd, fd, 0, 2**63 - 1, [b'x'])
show('header too large by one', posix.sendfile, fd, fd, 0, 2**63 - 3, [b'x', b'y'])
show('bad keyword', lambda: posix.sendfile(fd, fd, 0, 1, foo=1))
class S:
    def __len__(self):
        raise KeyError('len')
    def __getitem__(self, i):
        return b''
show('headers len raises', posix.sendfile, fd, fd, 0, 1, S())
show('trailers len raises', posix.sendfile, fd, fd, 0, 1, (), S())
`, nil)
	checkSameAsCPython(t, `
import os, socket, tempfile
with tempfile.TemporaryFile() as f:
    f.write(bytes(range(65, 91)) * 4)
    f.flush()
    fd = f.fileno()
    server = socket.create_server(('127.0.0.1', 0))
    a = socket.create_connection(server.getsockname())
    b, _ = server.accept()
    b.settimeout(60)
    def go(label, *args, **kw):
        try:
            n = os.sendfile(a.fileno(), fd, *args, **kw)
        except OSError as e:
            print(label, type(e).__name__, e.errno)
            return
        got = b''
        while len(got) < n:
            got += b.recv(n - len(got))
        print(label, n, got)
    go('all', 0, 0)
    go('ten', 0, 10)
    go('from 20', 20, 10)
    go('to the end', 100, 1000)
    go('past the end', 1000, 10)
    go('headers', 0, 5, headers=[b'head', bytearray(b'er')])
    go('headers positional', 0, 5, (b'h1', b'', b'h2'))
    go('trailers', 100, 4, trailers=[b'tail', memoryview(b'er')])
    go('both', 90, 0, [b'<<'], [b'>>'])
    go('both ten', 90, 10, [b'<<'], [b'>>'])
    go('empty sequences', 0, 3, [], ())
    go('empty header', 0, 3, [b''])
    go('flags', 0, 3, flags=0)
    go('bad flags', 0, 3, flags=1)
    go('keywords', offset=1, count=2)
    a.setblocking(False)
    total = 0
    f.truncate(1 << 22)
    size = 1 << 22
    while True:
        try:
            n = os.sendfile(a.fileno(), fd, 0, size)
        except BlockingIOError:
            break
        total += n
    print('would block', total > 0)
    a.close()
    while total:
        total -= len(b.recv(min(total, 1 << 20)))
    print('eof', b.recv(1), total)
    b.close()
    server.close()
`)
}
