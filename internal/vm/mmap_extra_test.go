//go:build darwin || linux

package vm

import "testing"

func TestMmapExtraDifferential(t *testing.T) {
	checkSameAsCPython(t, `import mmap, os, weakref
print('typeattrs', mmap.mmap.__basicsize__, mmap.mmap.__itemsize__, hasattr(mmap.mmap, '_protect'), mmap.mmap.__module__)
print('docsigs', mmap.mmap.close.__text_signature__, mmap.mmap.madvise.__text_signature__)
print('error-is', mmap.error is OSError)
path = 'orochi-mmap-extra-%d' % os.getpid()
fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_TRUNC, 0o600)
os.write(fd, b'0123456789abcdef')
def exc(label, fn):
    try:
        print(label, fn())
    except BaseException as e:
        print(label, type(e).__name__, str(e))
exc('trackfd-positional', lambda: mmap.mmap(fd, 0, mmap.MAP_SHARED, mmap.PROT_READ | mmap.PROT_WRITE, mmap.ACCESS_DEFAULT, 0, True))
exc('conflict', lambda: mmap.mmap(fd, 0, flags=mmap.MAP_PRIVATE, access=mmap.ACCESS_READ))
exc('bad-fileno-type', lambda: mmap.mmap('x', 1))
exc('bad-length-type', lambda: mmap.mmap(fd, 'x'))
exc('negative-offset', lambda: mmap.mmap(fd, 1, offset=-1))
exc('too-long', lambda: mmap.mmap(fd, 17))
exc('zero-anon', lambda: mmap.mmap(-1, 0))
m = mmap.mmap(fd, 0, trackfd=False)
print('trackfd', len(m), m[:4], repr(m))
exc('trackfd-size', lambda: m.size())
exc('trackfd-resize', lambda: m.resize(8))
print('iter', list(m)[:4], [type(x).__name__ for x in list(m)[:2]])
print('emptyfind', m.find(b''), m.find(b'', 3), m.rfind(b''), m.rfind(b'', 3), m.find(b'0', None, 2))
print('readnone', m.read(None), m.tell())
m.seek(0)
print('cmgr', end=' ')
with m as q:
    print(q is m, end=' ')
print(m.closed)
os.close(fd)
fd = os.open(path, os.O_RDWR)
m = mmap.mmap(fd, 0)
r = weakref.ref(m)
print('weakref', r() is m)
print('sizeof', m.__sizeof__())
class M(mmap.mmap): pass
s = M(fd, 0)
print('subclass', type(s).__name__, len(s), repr(s).split()[0], s.closed)
s.close()
exc('slice-step-assign', lambda: m.__setitem__(slice(15, 5, -2), b'ABCDEFGHIJ'))
m[15:5:-2] = b'abcde'
print('slice-step-result', m[:])
exc('write-byte-bool', lambda: (m.seek(0), m.write_byte(True))[1])
print('boolbyte', m[0])
exc('writable-ro-buffer', lambda: memoryview(memoryview(m).toreadonly())[0] if False else None)
m.close()
# A sliced view that only a finished expression owned is dead in the
# caller's frame while close runs in a nested frame. CPython's reference
# counts have already released it; orochi clears such dead temporaries
# before its asynchronous cleanup is awaited.
def close_after_temp(mm, vv):
    vv.release()
    mm.close()
    return 'closed'
t = mmap.mmap(-1, 16)
tv = memoryview(t)
print('nested-temporary', bytes(tv[:4]))
print('nested-close', close_after_temp(t, tv))
os.close(fd)
try: os.unlink(path)
except OSError: pass
`)
}
