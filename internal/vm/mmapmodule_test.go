//go:build darwin || linux

package vm

import "testing"

// TestMmapDifferential exercises the Unix mmap type as a file mapping,
// anonymous mapping, sequence and buffer, including its error paths, and
// compares every printed result with CPython 3.15.
func TestMmapDifferential(t *testing.T) {
	checkSameAsCPython(t, `import mmap, os, sys
print('constants', mmap.ACCESS_READ, mmap.ACCESS_WRITE, mmap.ACCESS_COPY, mmap.PROT_READ, mmap.PROT_WRITE, mmap.MAP_SHARED, mmap.MAP_PRIVATE, hasattr(mmap, 'MAP_ANON'), hasattr(mmap, 'MADV_NORMAL'))
path = 'orochi-mmap-probe-%d' % os.getpid()
fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_TRUNC, 0o600)
os.write(fd, b'abcdefghijklmnopqrstuvwxyz' * 4)
def exc(label, fn):
    try:
        print(label, fn())
    except BaseException as e:
        print(label, type(e).__name__, str(e))
m = mmap.mmap(fd, 0)
print('file-repr', repr(m))
print('attrs', len(m), m.size(), m.tell(), m.closed)
print('index', m[0], m[-1], m[103])
print('slices', m[:5], m[-4:], m[10:2:-2], m[::25], m[200:])
print('find', m.find(b'abc'), m.find(b'abc', 1), m.find(b'zz'), m.rfind(b'abc'), m.rfind(b'abc', 0, 4))
print('read', m.read(3), m.tell(), m.read_byte(), m.readline(), m.tell())
m.seek(0)
print('seek', m.seek(2), m.seek(-1, 1), m.seek(-2, 2), m.tell())
exc('seek-bad', lambda: m.seek(-99))
exc('seek-type', lambda: m.seek(1, 9))
m[0] = 65
m[1:4] = b'BCD'
print('write-index', m[:6], m.read(0))
m.write(b'xy')
print('write', m.tell(), m[:8])
m.seek(0)
m.write_byte(90)
print('write-byte', m.tell(), m[:9])
exc('write-byte-range', lambda: m.write_byte(256))
print('move-before', m[:16])
print('move', m.move(8, 0, 4), m[:16])
exc('move-range', lambda: m.move(0, 100, 20))
print('flush', m.flush(), m.flush(0, 10))
exc('flush-range', lambda: m.flush(1000, 2))
if hasattr(m, 'madvise'):
    print('madvise', m.madvise(mmap.MADV_NORMAL), m.madvise(mmap.MADV_RANDOM, 0, 5))
    exc('madvise-range', lambda: m.madvise(mmap.MADV_NORMAL, m.size() + 1))
else:
    print('madvise', 'absent')
print('resize-before', len(m))
exc('resize', lambda: m.resize(len(m) + 1))
print('resize-after', len(m))
v = memoryview(m)
print('buffer', bytes(v[:8]), v.readonly, len(v))
v[4:6] = b'QR'
print('buffer-write', m[:8])
v.release()
mv = memoryview(m)
print('exports-close-exc', end=' ')
try:
    m.close()
except BaseException as e:
    print(type(e).__name__, str(e))
else:
    print('NOERROR')
mv.release()
m.close()
print('closed', m.closed, repr(m))
exc('closed-read', lambda: m.read(1))
exc('closed-len', lambda: len(m))
os.close(fd)
fd = os.open(path, os.O_RDWR)
r = mmap.mmap(fd, 0, access=mmap.ACCESS_READ)
print('access-read', r[:4], memoryview(r).readonly)
exc('read-only-assign', lambda: r.__setitem__(0, 65))
exc('read-only-write', lambda: r.write(b'x'))
r.close()
c = mmap.mmap(fd, 0, access=mmap.ACCESS_COPY)
print('access-copy', c[:4], memoryview(c).readonly)
c[:4] = b'copy'
print('copy-write', c[:4], m[:4] if not m.closed else b'closed')
c.close()
os.close(fd)
a = mmap.mmap(-1, 4096)
print('anon', len(a), a[:8], memoryview(a).readonly)
a[:] = b'x' * 4096
print('anon-write', a[:4], a[-4:])
a.close()
exc('anon-slice-too-big', lambda: mmap.mmap(-1, 8).__setitem__(slice(None), b'x' * 9))
exc('bad-access', lambda: mmap.mmap(-1, 8, access=99))
exc('empty-file', lambda: mmap.mmap(os.open('orochi-mmap-empty-%d' % os.getpid(), os.O_RDWR | os.O_CREAT | os.O_TRUNC, 0o600), 0))
exc('negative-length', lambda: mmap.mmap(-1, -1))
try:
    os.unlink(path)
except OSError:
    pass
try:
    os.unlink('orochi-mmap-empty-%d' % os.getpid())
except OSError:
    pass
`)
}

// mmap.flush of no bytes, at the start of a page, inside one and at the end of the map.
func TestMmapFlushNoBytes(t *testing.T) {
	checkSameAsCPython(t, `import mmap, tempfile
page = mmap.PAGESIZE
with tempfile.TemporaryFile() as f:
    f.truncate(3 * page)
    for args in ((-1, 3 * page), (f.fileno(), 3 * page), (f.fileno(), 2 * page - 5)):
        with mmap.mmap(*args) as m:
            m[1] = 65
            for offset in (0, 1, 100, page, page + 1, len(m) - 1, len(m)):
                for kwargs in ({}, {'flags': mmap.MS_SYNC}, {'flags': mmap.MS_ASYNC}, {'flags': mmap.MS_INVALIDATE}, {'flags': 1 << 20}):
                    try: print(offset, kwargs, m.flush(offset, 0, **kwargs))
                    except Exception as e: print(offset, kwargs, type(e).__name__, e)
`)
}

// read() when resize() has moved the end of the map before the position.
func TestMmapReadBehindEnd(t *testing.T) {
	checkSameAsCPython(t, `import mmap, tempfile
page = mmap.PAGESIZE
with tempfile.TemporaryFile() as f:
    f.truncate(2 * page)
    for args in ((-1, 2 * page, mmap.MAP_PRIVATE), (f.fileno(), 2 * page)):
        for n in ((), (0,), (5,), (None,), (-1,)):
            m = mmap.mmap(*args)
            m.seek(page + 5)
            if hasattr(m, 'resize'):
                try: m.resize(100)
                except (SystemError, OSError, ValueError) as e: print(type(e).__name__)
            for call in (lambda: len(m.read(*n)), m.tell, lambda: len(m.readline()), lambda: m.find(b'x'), lambda: m.rfind(b'x'), m.read_byte, lambda: m.write(b''), lambda: m.write(b'x')):
                try: print(n, call())
                except Exception as e: print(n, type(e).__name__, e)
            m.close()
            f.truncate(2 * page)
print('__getattribute__' in vars(mmap.mmap))
`)
}
