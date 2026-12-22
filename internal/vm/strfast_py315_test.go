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
