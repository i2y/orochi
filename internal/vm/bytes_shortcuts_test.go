//go:build darwin || linux

package vm

import "testing"

// TestBytesShortcuts compares the operations of bytes, bytearray and memoryview
// that have a shorter way for exact types and small ints with CPython 3.15: with
// the arguments that take it, those at its limits and those that do not.
func TestBytesShortcuts(t *testing.T) {
	checkSameAsCPython(t, `
import gc, re, sys, time
class B(bytes): pass
class BA(bytearray): pass
class I:
    def __init__(self, i): self.i = i
    def __index__(self): return self.i
    def __repr__(self): return 'I%d' % self.i
class Grow:
    # An index that changes the bytearray that it is used on.
    def __init__(self, b, i): self.b, self.i = b, i
    def __index__(self):
        self.b.clear()
        return self.i
def show(f, *args, **kwargs):
    try: r = f(*args, **kwargs)
    except BaseException as e: r = f'{type(e).__name__}: {e}'
    else: r = f'{r!r} {type(r).__name__}'
    print(re.sub('0x[0-9a-f]+', '0x', r))

data = [b'', b'a', b'hello', b'hello world, hello', bytes(range(256)), b'\0' * 40, 'é'.encode() * 9, b'x' * 300, b'\xff\xfe']
def kinds(b): return b, B(b), bytearray(b), BA(b), memoryview(b), memoryview(bytearray(b))
ints = [0, 1, 104, 108, 255, 256, -1, 2**70, True, I(108), I(999), 2.0, None]
subs = [b'', b'l', b'lo', B(b'l'), bytearray(b'lo'), memoryview(b'l'), 'l', *ints]
for d in data:
    for k in kinds(d):
        print(type(k).__name__, len(d))
        show(tuple, k); show(list, k); show(bytes, k); show(bytearray, k); show(len, k)
        for i in [0, 1, -1, 17, -300, 300, 2**70, True, I(1), 'x', None]: show(lambda: k[i])
        for i, j in (0, 3), (1, None), (None, None), (-3, -1), (5, 2): show(lambda: bytes(k[i:j]))
        for o in kinds(b'hello')[:4]:
            show(lambda: k == o); show(lambda: k != o); show(lambda: k < o); show(lambda: o >= k); show(lambda: k > o)
        show(lambda: k == 'hello'); show(lambda: k < 'hello'); show(lambda: k == k)
        for s in subs: show(lambda: s in k)
        if isinstance(k, memoryview): continue
        for n in 0, 1, 2, 3, 40, -1, True, 'x', None, 2**62: show(lambda: k * n)
        for s in subs:
            for name in 'find', 'count', 'rfind', 'index':
                f = getattr(k, name)
                show(f, s); show(f, s, 3); show(f, s, -4, -1); show(f, s, 500); show(f, s, 4, 2)
        for s in subs[:7]:
            for name in 'split', 'rsplit', 'startswith', 'endswith', 'partition', 'strip', 'removeprefix', 'removesuffix':
                show(getattr(k, name), s)
            show(k.replace, s, b'__'); show(lambda: k + s); show(k.join, [s, s])
        show(k.decode); show(k.decode, 'latin-1'); show(k.decode, 'ascii'); show(k.decode, 'utf-8', 'replace'); show(k.decode, errors='ignore')

for v in (*ints, 'x', b'a', B(b'abc'), bytearray(b'ab'), BA(b'abc'), memoryview(b'abcdef')[::2], [1, 2], [256], (1, 'a'), {1: 2}, range(3), 'text'):
    show(bytearray, v); show(BA, v); show(bytearray, v, 'utf-8')
show(bytearray); show(BA); show(bytearray, b'a', 'ascii'); show(lambda: bytearray(source=b'ab')); show(lambda: bytearray(x=1)); show(bytearray, 1, 2, 3, 4)
b = bytearray(b'abc'); v = memoryview(b)
show(b.__init__, b'q'); print(b); v.release(); show(b.__init__, b); print(b); b.__init__(b'xyz'); print(b, bytearray(b) is b)

for k in bytearray(b'hello'), BA(b'hello'):
    for i in 0, -1, 4, 5, -6, True, I(2), 2**70, 'x':
        for v in 0, 65, 255, 256, -1, 2**70, True, I(66), I(300), 'a', b'a', None:
            show(k.__setitem__, i, v); print(k)
k = bytearray(b'hello'); show(k.__setitem__, 1, Grow(k, 65)); print(k)
k = bytearray(b'hello'); show(k.__setitem__, Grow(k, 1), 65); print(k)
k = bytearray(b'hello'); show(lambda: k[Grow(k, 1)]); show(lambda: k.find(Grow(k, 104))); print(k)

for s in '', '61', '6162', '61 62', ' 6162 ', '616', '6g', 'g6', '6162g1', '\n61\t62', 'AbCdEf', '61\0', 'é1', '6é', '61' * 200, '6 1', b'6162', bytearray(b'61 62'), memoryview(b'616'), 5, None:
    show(bytes.fromhex, s); show(B.fromhex, s); show(bytearray.fromhex, s)

for k in b'', b',', b'a', b'a,b', b',a,,bc,', b',' * 30, b'ab,' * 40, B(b'a,b'), B(b'ab'), bytearray(b'a,b,'), b'a,b,' * 5000:
    for sep in b',', b'b,', B(b','), bytearray(b','), memoryview(b','), b'', ',', None, 5:
        show(lambda: [len(x) for x in (k.split(sep), k.rsplit(sep))]) if len(k) > 1000 else (show(k.split, sep), show(k.rsplit, sep))
        for n in 0, 1, 2, 11, 12, 13, -1, I(1), 2.0: show(lambda: [x[:200] for x in k.split(sep, n)[:20]])
    show(lambda: len(k.split())); show(k[:50].split, sep=b',', maxsplit=1); show(k[:50].split, b',', 1, 2); show(k[:50].split, x=1); show(lambda: k.split(b'~')[0] is k); show(lambda: k.split(b',', 0)[0] is k)
    show(lambda: sys.getsizeof(k.split(b',')) > 0)

for fmt in b'%d', b'%i|', b'<%u', b'%x\r\n', b'%X', b'%o', b'%#x', b'%#o', b'%5d', b'%-5x|', b'%05d', b'%+d', b'% x', b'%.3d', b'%c', b'%s', b'%d%%':
    for v in 0, 7, -7, 255, 65535, -4096, 2**62, -2**62, 2**63, -2**63, 2**70, True, I(5), 2.7, b'x', '5', None:
        show(lambda: fmt % v); show(lambda: fmt % (v,)); show(lambda: bytearray(fmt) % v); show(lambda: (fmt * 3) % (v, v, v)); show(lambda: (b'-' * 505 + fmt) % v)

m = memoryview(bytearray(b'abcdef'))
for v in m, m[::2], m[::-1], m[1:4], m.cast('b'), m.cast('H'), m.cast('c'), m.cast('B', (2, 3)), m.toreadonly(), m[3:3]:
    for i in 0, 1, -1, 2, 5, 6, -6, -7, True, I(1), 2**70, (0,), (1, 1): show(lambda: v[i])
m.release(); show(lambda: m[0])

# The builtins of METH_NOARGS at a call that is warm, and calls that they refuse.
def f(g, *a): return g(*a)
def g0(g): return g()
for _ in range(50): g0(gc.isenabled); g0(sys.getrecursionlimit)
show(g0, gc.isenabled); show(f, gc.isenabled, 1); show(g0, len); show(g0, globals().__class__); show(g0, abs); show(lambda: g0(time.time) > 0)
show(g0, [].copy); show(g0, [3].pop); show(g0, {}.popitem); show(g0, iter([]).__next__); show(g0, lambda: 7); print(type(g0(locals)), type(g0(globals)))
`)
}
