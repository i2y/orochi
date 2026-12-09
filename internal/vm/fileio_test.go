//go:build io_pending

// orochi: this file of the _io module builds only with -tags io_pending
// until the names it needs from other files exist (see the module's
// report), so that the package builds without it.

package vm

// Differential tests of fileio.go (see iomodule_test.go's helpers): each
// program opens files in a temporary directory of its own (DIR in the
// output). The programs print no file descriptor, whose numbers differ
// between the processes.
//
// Left out: non-blocking descriptors (os.pipe and os.set_blocking, which
// need the posix module) and terminals (isatty on a tty).

import "testing"

// TestFileIOReadWrite compares FileIO's reads, writes, positions and
// truncation over a file, and its attributes.
func TestFileIOReadWrite(t *testing.T) {
	ioCheckProgramDir(t, func(dir string) string {
		return `
d = ` + ioPyStr(dir) + `
p = d + '/f'
f = _io.FileIO(p, 'w')
show('repr', lambda: repr(f))
show('attrs', lambda: (f.name == p, f.mode, f.closefd, f.closed, f.readable(), f.writable(), f.seekable(), f.isatty()))
show('_isatty_open_only', lambda: f._isatty_open_only())
show('fileno', lambda: type(f.fileno()).__name__)
show('_finalizing', lambda: f._finalizing)
show('write', lambda: f.write(b'hello world\n'))
show('write empty', lambda: f.write(b''))
show('write bytearray', lambda: f.write(bytearray(b'second line\n')))
show('write str', lambda: f.write('x'))
show('write none', lambda: f.write(None))
show('write no args', lambda: f.write())
show('read on w', lambda: f.read())
show('read(1) on w', lambda: f.read(1))
show('readinto on w', lambda: f.readinto(bytearray(2)))
show('readall on w', lambda: f.readall())
show('tell', lambda: f.tell())
show('seek(0)', lambda: f.seek(0))
show('seek(0, 2)', lambda: f.seek(0, 2))
show('seek(-3, 2)', lambda: f.seek(-3, 2))
show('seek(2, 1)', lambda: f.seek(2, 1))
show('seek(-1)', lambda: f.seek(-1))
show('seek(0, 3)', lambda: f.seek(0, 3))
show('seek(2**63)', lambda: f.seek(2**63))
show('seek(1.5)', lambda: f.seek(1.5))
show('seek(x)', lambda: f.seek('x'))
show('seek(0, x)', lambda: f.seek(0, 'x'))
show('seek()', lambda: f.seek())
show('seek(True)', lambda: f.seek(True))
show('truncate(5)', lambda: (f.truncate(5), f.tell()))
show('truncate()', lambda: (f.seek(3), f.truncate(), f.tell()))
show('truncate(-1)', lambda: f.truncate(-1))
show('truncate(1.5)', lambda: f.truncate(1.5))
show('truncate(None)', lambda: f.truncate(None))
show('truncate(100)', lambda: f.truncate(100))
show('seek past end', lambda: (f.seek(10), f.write(b'Z'), f.tell()))
show('close', lambda: f.close())
show('closed', lambda: f.closed)
show('repr closed', lambda: repr(f))
show('mode closed', lambda: f.mode)
show('close again', lambda: f.close())
for name in ['read', 'readall', 'fileno', 'isatty', 'readable', 'writable', 'seekable', 'tell',
             'truncate', '_isatty_open_only']:
    show(name + ' closed', lambda: getattr(f, name)())
show('write closed', lambda: f.write(b'x'))
show('seek closed', lambda: f.seek(0))
show('readinto closed', lambda: f.readinto(bytearray(1)))
show('enter closed', lambda: f.__enter__())
r = _io.FileIO(p)
show('mode r', lambda: (r.mode, r.readable(), r.writable()))
show('read(5)', lambda: r.read(5))
show('read(0)', lambda: r.read(0))
show('read(-1)', lambda: r.read(-1))
show('read() at end', lambda: r.read())
show('read(None)', lambda: (r.seek(0), r.read(None)))
show('readall', lambda: (r.seek(1), r.readall()))
ba = bytearray(4)
show('readinto', lambda: (r.seek(0), r.readinto(ba), ba))
show('readinto at end', lambda: (r.seek(0, 2), r.readinto(ba), ba))
show('readinto bytes', lambda: r.readinto(b'abc'))
show('readinto str', lambda: r.readinto('abc'))
show('read(x)', lambda: r.read('x'))
show('read(1.0)', lambda: r.read(1.0))
show('read(1, 2)', lambda: r.read(1, 2))
show('readline', lambda: (r.seek(0), r.readline()))
show('readlines', lambda: (r.seek(0), r.readlines()))
show('iter', lambda: (r.seek(0), [x for x in r]))
show('write on r', lambda: r.write(b'x'))
show('truncate on r', lambda: r.truncate(0))
show('getstate', lambda: r.__getstate__())
show('_finalizing set', lambda: (setattr(r, '_finalizing', True), r._finalizing))
show('_finalizing int', lambda: setattr(r, '_finalizing', 1))
show('_finalizing del', lambda: delattr(r, '_finalizing'))
show('_blksize', lambda: type(r._blksize).__name__)
show('dict', lambda: r.__dict__)
r.extra = 1
show('dict after', lambda: r.__dict__)
r.close()
big = _io.FileIO(d + '/big', 'w+')
show('big write', lambda: big.write(bytes(range(256)) * 400))
show('big readall', lambda: (big.seek(0), len(big.readall())))
show('big read', lambda: (big.seek(70000), len(big.read()), big.tell()))
show('big readall middle', lambda: (big.seek(1000), len(big.readall())))
big.close()
`
	})
}

// TestFileIOModes compares the modes FileIO accepts and rejects, creating
// and appending, and the errors of open(2).
func TestFileIOModes(t *testing.T) {
	ioCheckProgramDir(t, func(dir string) string {
		return `
d = ` + ioPyStr(dir) + `
p = d + '/f'
for mode in ['rw', 'rr', 'ww', 'r++', '++', '', 'b', 'q', 'rt', 'r b', 'wx', 'ax', 'ra', 'U', 'rU', '+']:
    show('mode ' + repr(mode), lambda: _io.FileIO(p, mode))
show('mode int', lambda: _io.FileIO(p, 1))
show('mode bytes', lambda: _io.FileIO(p, b'r'))
show('missing', lambda: _io.FileIO(d + '/missing'))
show('missing r+', lambda: _io.FileIO(d + '/missing', 'r+'))
show('dir', lambda: _io.FileIO(d))
show('dir w', lambda: _io.FileIO(d, 'w'))
show('dir in path', lambda: _io.FileIO(p + '/x', 'w'))
def mode(m, data=None):
    g = _io.FileIO(p, m)
    r = [g.mode, g.readable(), g.writable(), g.tell()]
    if data is not None:
        r.append(g.write(data))
        r.append(g.tell())
    g.close()
    return r
def contents():
    g = _io.FileIO(p)
    r = g.read()
    g.close()
    return r
show('x', lambda: (mode('x', b'created'), contents()))
show('x exists', lambda: mode('x'))
show('xb', lambda: mode('xb'))
show('x+ exists', lambda: mode('x+'))
show('a', lambda: (mode('a', b'+appended'), contents()))
show('ab', lambda: (mode('ab', b'+again'), contents()))
show('a+', lambda: mode('a+'))
show('r+', lambda: (mode('r+', b'R'), contents()))
show('rb+', lambda: mode('rb+'))
show('+r', lambda: mode('+r'))
show('br', lambda: mode('br'))
show('w+', lambda: (mode('w+', b'new'), contents()))
show('w', lambda: (mode('w'), contents()))
q = _io.FileIO(d + '/q', 'x+')
show('x+ new', lambda: (q.mode, q.write(b'abc'), q.seek(0), q.read()))
q.close()
show('a seeks to end', lambda: (mode('w', b'0123'), mode('a'), contents()))
`
	})
}

// TestFileIOArguments compares the arguments of FileIO(): file
// descriptors, closefd, names of every kind, opener, and the keyword
// arguments.
func TestFileIOArguments(t *testing.T) {
	ioCheckProgramDir(t, func(dir string) string {
		return `
d = ` + ioPyStr(dir) + `
p = d + '/f'
w = _io.FileIO(p, 'w')
w.write(b'data')
w.close()
show('negative fd', lambda: _io.FileIO(-1))
show('negative fd 2', lambda: _io.FileIO(-5, 'w'))
show('float', lambda: _io.FileIO(1.5))
show('None', lambda: _io.FileIO(None))
show('list', lambda: _io.FileIO([]))
show('huge fd', lambda: _io.FileIO(2**31))
show('huge fd 2', lambda: _io.FileIO(2**70))
show('bytes name', lambda: _io.FileIO(p.encode()).name == p.encode())
show('bytes name repr', lambda: repr(_io.FileIO(p.encode())).replace(repr(p.encode()), 'P'))
show('nul in name', lambda: _io.FileIO(p + '\0'))
show('nul in bytes name', lambda: _io.FileIO(p.encode() + b'\0'))
class PathLike:
    def __fspath__(self):
        return p
pl = PathLike()
show('pathlike', lambda: (_io.FileIO(pl).name is pl, _io.FileIO(pl).read()))
class BadPath:
    def __fspath__(self):
        return 1
show('bad pathlike', lambda: _io.FileIO(BadPath()))
show('closefd name', lambda: _io.FileIO(p, closefd=False))
src = _io.FileIO(p)
fd = src.fileno()
g = _io.FileIO(fd, closefd=False)
show('fd', lambda: (g.name == fd, g.mode, g.closefd, g.read(2)))
show('fd repr', lambda: repr(g).replace(repr(fd), 'FD'))
g.close()
show('fd still open', lambda: (src.closed, src.read()))
show('fd mode w on r', lambda: _io.FileIO(fd, 'w', closefd=False).write(b'x'))
show('keywords', lambda: _io.FileIO(file=p, mode='r', closefd=True, opener=None).read())
show('bad keyword', lambda: _io.FileIO(p, foo=1))
show('too many', lambda: _io.FileIO(p, 'r', True, None, 1))
show('no args', lambda: _io.FileIO())
show('closefd str', lambda: _io.FileIO(p, 'r', 'x').closefd)
show('closefd 0', lambda: _io.FileIO(fd, 'r', 0).closefd)
other = _io.FileIO(p)
log = []
def opener(path, flags):
    log.append((path == p, flags))
    return other.fileno()
o = _io.FileIO(p, 'r', opener=opener)
show('opener', lambda: (log, o.read(), o.name == p))
o.close()
show('opener closed fd', lambda: other.read())
show('opener closed fd close', lambda: (other.close(), other.closed))
show('closed after failed close', lambda: other.closed)
show('opener str', lambda: _io.FileIO(p, 'r', opener=lambda path, flags: 'x'))
show('opener negative', lambda: _io.FileIO(p, 'r', opener=lambda path, flags: -1))
show('opener -5', lambda: _io.FileIO(p, 'r', opener=lambda path, flags: -5))
show('opener raises', lambda: _io.FileIO(p, 'r', opener=lambda path, flags: 1 / 0))
show('opener not callable', lambda: _io.FileIO(p, 'r', opener=1))
show('opener None result', lambda: _io.FileIO(p, 'r', opener=lambda path, flags: None))
flags = []
for m in ['r', 'w', 'x', 'a', 'r+', 'w+', 'a+']:
    def capture(path, fl):
        flags.append((m, fl))
        return -1
    try:
        _io.FileIO(d + '/opener_' + m, m, opener=capture)
    except ValueError:
        pass
show('opener flags', lambda: flags)
src.close()
`
	})
}
