package vm

import "testing"

// TestHexlifyLengths checks bytes.hex, bytearray.hex, memoryview.hex and
// binascii.hexlify for every byte value and for the lengths around the
// groups of bytes that are converted at once.
func TestHexlifyLengths(t *testing.T) {
	checkSameAsCPython(t, `
import binascii
b = bytes(range(256))
print(b.hex())
print(bytes(reversed(b)).hex())
for n in range(36):
    for start in (0, 5, 96, 150, 220):
        s = b[start:start + n]
        print(n, start, s.hex(), bytearray(s).hex() == s.hex(), memoryview(s).hex() == s.hex(), binascii.hexlify(s), s.hex(':', 5))
print(memoryview(b)[::3].hex(), memoryview(b)[::-1].hex())
`)
}

// TestBytesTranslateLengths checks bytes.translate for the lengths around
// the groups of bytes that are translated at once, and that a bytes object
// without a changed byte is returned itself.
func TestBytesTranslateLengths(t *testing.T) {
	checkSameAsCPython(t, `
b = bytes(range(256))
rev = b[::-1]
class S(bytes): pass
one = bytearray(b); one[7] = 0
for n in range(28):
    s = b[:n]
    r = s.translate(b)
    print(n, r is s, r, s.translate(rev), s.translate(one) is s, s.translate(one), s.translate(memoryview(rev)) == s.translate(rev))
    x = S(s)
    y = x.translate(b)
    print(type(y).__name__, y is x, y == s, bytearray(s).translate(rev))
print(b.translate(rev).translate(rev) == b, b.translate(b) is b)
for n in (0, 1, 5, 9, 256):
    s = b[:n]
    for table in (None, b, rev, one):
        for delete in (b'', b'\x07', b'\x00\x01\x02', b'zz', b[128:], b, bytearray(b'\x03'), memoryview(b'\x04\x04')):
            r = s.translate(table, delete=delete)
            print(n, r is s, hash(r) == hash(bytes(r)), r if n < 256 else sum(r) * 1000 + len(r))
            x = S(s).translate(table, delete)
            print(type(x).__name__, x == r, bytearray(s).translate(table, delete) == r)
for bad in (b[:255], b + b'x', b'', 'x' * 256, 5):
    try: print(b.translate(bad))
    except Exception as e: print(type(e).__name__, e)
`)
}

// TestJsonEscapeRuns checks the JSON strings with a character that needs an
// escape, or that is not ASCII, at each place of the groups of characters
// that are examined at once, in strings of each kind.
func TestJsonEscapeRuns(t *testing.T) {
	checkSameAsCPython(t, `
import json
from json import encoder
fs = [encoder.c_encode_basestring_ascii, encoder.c_encode_basestring, json.dumps,
      json.JSONEncoder(ensure_ascii=False).encode, lambda s: json.dumps([s, {s: s}]),
      lambda s: json.dumps([s, {s: s}], ensure_ascii=False)]
chars = ['\0', '\x01', '\x08', '\t', '\n', '\x0c', '\r', '\x1f', ' ', '!', '"', '#', '[', '\\', ']', '~', '\x7f',
         '\x80', '\xa0', '\xdc', '\xff', 'Ā', '∢', '\ud800', '￿', '\U00010000', '\U0010ffff']
for c in chars:
    for n in (0, 1, 7, 8, 9, 15, 16, 17, 25):
        for tail in (0, 1, 8, 9):
            s = 'abcdefgh' * 4
            s = s[:n] + c + s[:tail]
            out = [f(s) for f in fs]
            print([ascii(x) for x in out] if n in (1, 8) else [hash(x) != 0 and len(x) for x in out],
                  [json.loads(x) == s for x in out[:4]])
            t = s[:n] + c + c + s[:tail] + c
            print([ascii(f(t)) for f in fs[:2]])
for c in range(256):
    s = 'x' * 3 + chr(c) + 'y' * 12
    print(c, ascii(fs[0](s)), ascii(fs[1](s)))
class S(str):
    def __str__(self): return 'no'
print(json.dumps([S('abcdefghij'), S('a"'), S('é' * 9)]), json.dumps(S('abcdefghij'), ensure_ascii=False))
for f in fs[:2]:
    for bad in (b'abc', 5, None):
        try: print(f(bad))
        except TypeError as e: print(e)
`)
}

// TestMatchClassAttributes checks the class patterns whose attributes are
// looked up without and with the check for an attribute that is given twice.
func TestMatchClassAttributes(t *testing.T) {
	checkSameAsCPython(t, `
log = []
class P:
    __match_args__ = ('x', 'y', 'x')
    def __init__(self, **k): self.__dict__.update(k)
    def __getattr__(self, name):
        log.append(name)
        if name == 'bad': raise ValueError(name)
        raise AttributeError(name)
class Q(P): __match_args__ = ['x']
class R(P): __match_args__ = (1, 'x')
class I(int): pass
class N(type):
    def __getattribute__(self, name):
        log.append('type.' + name)
        return super().__getattribute__(name)
class M(metaclass=N): x = 1
def pats(p):
    yield lambda: [0 for _ in [0] if (lambda: None)()]
    def f1():
        match p:
            case P(): return 'P()'
    def f2():
        match p:
            case P(x=1): return 'x=1'
            case P(x=a): return 'x', a
    def f3():
        match p:
            case P(a): return 'pos', a
    def f4():
        match p:
            case P(a, b): return 'pos2', a, b
    def f5():
        match p:
            case P(a, x=b): return 'twice', a, b
    def f6():
        match p:
            case P(a, b, c): return 'args twice', a, b, c
    def f7():
        match p:
            case P(a, b, c, d): return 'too many', a
    def f8():
        match p:
            case P(y=a, x=b, z=c): return 'kw3', a, b, c
            case P(y=a, x=b): return 'kw2', a, b
    def f9():
        match p:
            case P(bad=a): return a
    def f10():
        match p:
            case Q(a): return a
    def f11():
        match p:
            case R(a): return a
    def f12():
        match p:
            case int(a): return 'int', a
            case str(a): return 'str', a
    def f13():
        match p:
            case int(a, real=b): return 'int', a, b
    def f14():
        match p:
            case int(a, b): return 'int', a, b
    def f15():
        match p:
            case M(): return 'M'
    def f16():
        match p:
            case M(x=a): return 'M', a
            case object(x=a): return 'object', a
    yield from (f1, f2, f3, f4, f5, f6, f7, f8, f9, f10, f11, f12, f13, f14, f15, f16)
for p in (P(), P(x=1), P(x=2), P(x=2, y=3), P(x=2, y=3, z=4), Q(x=5), R(x=6), 7, I(8), True, 'nine', None, M()):
    for f in pats(p):
        log.clear()
        try: r = f()
        except Exception as e: r = type(e).__name__, str(e)
        print(type(p).__name__, f.__name__, r, log)
def notclass(x):
    match x:
        case len(): return 1
try: notclass(3)
except TypeError as e: print(e)
def notclass(x):
    match x:
        case len(a): return 1
try: notclass(3)
except TypeError as e: print(e)
`)
}

// TestSetMembershipExact checks in and not in for sets and frozensets, their
// subclasses, unhashable items and a set as the item.
func TestSetMembershipExact(t *testing.T) {
	checkSameAsCPython(t, `
class S(set):
    def __contains__(self, x): return x == 'magic'
class F(frozenset): pass
class H:
    def __init__(self, v, h): self.v = v; self.h = h
    def __hash__(self):
        if self.h is None: raise ValueError('no hash')
        return self.h
    def __eq__(self, other):
        if self.v == 'raise': raise KeyError('eq')
        return True
items = [1, 1.0, True, 'a', 'zz', (1, 2), None, frozenset((3,)), {3}, {9}, [], {}, slice(1), H(1, 1), H(1, None), H('raise', 1), 'magic', S((3,)), 2**70, float('nan')]
data = (1, 'a', (1, 2), frozenset((3,)), 2**70)
for c in (set(), set(data), frozenset(data), S(data), F(data), {1, 2}.union, dict.fromkeys(data), frozenset()):
    for x in items:
        r = []
        for f in (lambda: x in c, lambda: x not in c):
            try: r.append(f())
            except Exception as e: r.append((type(e).__name__, str(e)))
        print(type(c).__name__, type(x).__name__, r)
class Mut:
    def __init__(self, s): self.s = s
    def __hash__(self): return 1
    def __eq__(self, other): self.s.clear(); return False
s = {1, 2, 3}
print(Mut(s) in s, s)
`)
}

// TestArrayIndexKinds checks the items and slices of arrays that are read, set
// and deleted, with every kind of index.
func TestArrayIndexKinds(t *testing.T) {
	checkSameAsCPython(t, `
from array import array
class I:
    def __index__(self): return 1
class B:
    def __index__(self): raise ValueError('index')
class A(array): pass
def show(f):
    try: return f()
    except Exception as e: return type(e).__name__, str(e)
def set_(a, i, v): a[i] = v; return a
def del_(a, i): del a[i]; return a
for cls in (array, A):
    for code, data in (('i', [1, 2, 3, 4]), ('d', [1.5, 2.5, 3.5]), ('b', []), ('w', 'héllo')):
        for i in (0, 1, -1, -9, 9, I(), B(), True, 1.0, 'x', None, 2**70, slice(None), slice(1, 3), slice(None, None, -1), slice(None, None, 2), slice(5, 1), slice(B(), 1), slice(0, 0)):
            mk = lambda: cls(code, data)
            print(code, i if type(i) not in (I, B, slice) else type(i).__name__, show(lambda: mk()[i]), show(lambda: del_(mk(), i)))
            for v in (7, 'z', None, mk(), array('i', [8, 9]), array('d', [8.5]), [1, 2]):
                print('  ', show(lambda: set_(mk(), i, v)))
a = array('i', [1, 2, 3]); a[1:1] = a; print(a); a[::2] = a[:3]; print(a)
m = memoryview(a)
print(show(lambda: set_(a, slice(0, 1), array('i'))), show(lambda: del_(a, 0)), a)
`)
}

// TestBytesTranslateBufferRelease checks when bytes.translate reads and
// releases the table and the deleted bytes, whose __release_buffer__ can write
// to the other one.
func TestBytesTranslateBufferRelease(t *testing.T) {
	checkSameAsCPython(t, `
log = []
class Buf:
    def __init__(self, name, data): self.name, self.data, self.act = name, bytearray(data), None
    def __buffer__(self, flags): log.append('get ' + self.name); return memoryview(self.data)
    def __release_buffer__(self, view):
        log.append('release ' + self.name); view.release()
        if self.act: self.act()
def change(o, i, v): o.data[i] = v
for s in (b'', b'abc', b'abc' * 9):
    for dele in (b'', b'c', b'cx'):
        for who in ('table', 'delete', 'none'):
            table, delete = Buf('table', range(256)), Buf('delete', dele)
            if who == 'delete': delete.act = lambda: change(table, 97, 90)
            if who == 'table' and dele: table.act = lambda: change(delete, 0, 98)
            log.clear(); print(s, dele, who, s.translate(table, delete), log)
            log.clear(); print(s.translate(None, delete), log)
            log.clear(); print(s.translate(table, dele), s.translate(bytes(range(255, -1, -1)), delete), log)
`)
}

// TestSetMembershipHashErrors checks that only a set without a hash is looked
// up as the frozenset equal to it, and that an error of __eq__ is raised.
func TestSetMembershipHashErrors(t *testing.T) {
	checkSameAsCPython(t, `
def show(f):
    try: return f()
    except Exception as e: return type(e).__name__, str(e), type(e.__context__).__name__
class Eq:
    def __init__(self, exc): self.exc = exc
    def __hash__(self): return 7
    def __eq__(self, other): raise self.exc
class HashSet(set):
    def __hash__(self): return 7
    def __eq__(self, other): return NotImplemented
class BadHashSet(set):
    exc = TypeError('hash')
    def __hash__(self): raise self.exc
class ValueHashSet(BadHashSet): exc = ValueError('hash')
class BadHash:
    def __hash__(self): raise TypeError('mine')
for exc in (TypeError('eq'), ValueError('eq'), KeyError('eq')):
    for s in ({Eq(exc)}, frozenset([Eq(exc)]), {frozenset([1]), Eq(exc)}):
        for key in (HashSet([1]), BadHashSet([1]), ValueHashSet([1]), {1}, frozenset([1]), {2}, [], BadHash()):
            print(type(s).__name__, type(key).__name__, show(lambda: key in s), show(lambda: key not in s),
                show(lambda: type(s).__contains__(s, key)), show(lambda: s.issuperset([key])))
            if type(s) is set:
                print('  ', show(lambda: s.copy().discard(key)), str(show(lambda: s.copy().remove(key)))[:60])
`)
}

// TestCycleSavedItems checks itertools.cycle when code takes items from the
// list that it keeps.
func TestCycleSavedItems(t *testing.T) {
	checkSameAsCPython(t, `
import gc, itertools
def show(f):
    try: return f()
    except Exception as e: return type(e).__name__, str(e)
for size in (0, 1, 2, 3):
    for asked in range(7):
        c = itertools.cycle([1, 2, 3]); got = [next(c) for _ in range(asked)]
        saved = [o for o in gc.get_referents(c) if type(o) is list and o[:asked] == got[:3]]
        for l in saved: del l[size:]
        print(size, asked, got, [show(lambda: next(c)) for _ in range(5)])
`)
}
