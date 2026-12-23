package vm

import "testing"

// strRandomPrelude makes random strs of every kind: of few characters, so that
// searches and splits find something, with spaces, line breaks, letters of
// special case mappings and surrogates. show prints a digest of the results of
// every 100 calls, which locates a difference, and the calls of the block that
// WANT names.
const strRandomPrelude = `
import random, hashlib, sys
r = random.Random(20261223)
ALPHABETS = ['ab', 'abc ', 'aB1 \t\n', 'xX,;', '\r\n\x0b\x0c\x1c\x1d\x1e\x85a', 'a\xe9\xdf\xb5\xff', 'a\xa0\xaa\xb2\xbd1',
             'a\u3042\u3044', 'a\u03a3\u03c3\u0130\u01c5', 'a\u2028\u2029\u3000 ', 'a\ud800\udfff', 'a\U0001f600\U00010400', '0123456789', '-+_ 0123',
             'the quick brown fox. ', '\x00\x01\x7f\x80', "'\"\\a", '<>&"a', 'AZaz@[' + chr(96) + '{']
class S(str): pass
def text(most=14, alphabet=None):
    n = r.choice((0, 1, 2, 3, r.randrange(most), r.randrange(most), r.randrange(4 * most)))
    a = alphabet or r.choice(ALPHABETS)
    if alphabet is None and r.random() < .2: a += r.choice(ALPHABETS)
    s = ''.join([r.choice(a) for _ in range(n)])
    return S(s) if r.random() < .04 else s
def piece(s):
    if not s or r.random() < .3: return text(4)
    i = r.randrange(len(s)); p = s[i:i + r.choice((1, 1, 2, 3, 5, len(s)))]
    return S(p) if r.random() < .04 else p
def index(): return r.choice((None, 0, 1, -1, 3, -4, r.randrange(-60, 60), 2**70, -2**70))
block, calls = {}, {}
def show(name, f, *args, **kw):
    try: x = f(*args, **kw)
    except Exception as e: x = type(e).__name__, str(e)
    n = calls[name] = calls.get(name, 0) + 1
    y = [type(x).__name__, ascii(x)]
    if isinstance(x, (str, bytes, list, tuple, bytearray)): y.append(sys.getsizeof(x))
    if isinstance(x, (list, tuple)): y.append([(type(e).__name__, sys.getsizeof(e)) for e in x])
    if isinstance(x, str): y.append((hash(x) == hash(str(x)[:1] + str(x)[1:]), len(x) == 1 and x < '\u0100' and x is chr(ord(x))))
    if (name, n // 100) == WANT: print(name, n, ascii(args), kw, y)
    h = block.setdefault(name, hashlib.md5()); h.update(repr(([a for a in args if not callable(a)], kw, y)).encode('utf-8', 'surrogatepass'))
    if n % 100 == 0: print(name, n // 100 - 1, h.hexdigest())
WANT = None
`

// TestStrSearchRandom compares the searches of str and bytes with CPython's.
func TestStrSearchRandom(t *testing.T) {
	checkSameAsCPython(t, strRandomPrelude+`
for _ in range(6000):
    s = text(); p = piece(s); a = [p]
    for _ in range(r.choice((0, 0, 1, 2))): a.append(index())
    for m in 'find rfind index rindex count startswith endswith'.split(): show(m, getattr(s, m), *a)
    show('in', s.__contains__, p)
    t = tuple(piece(s) for _ in range(r.randrange(4)))
    show('startswith_t', s.startswith, t, *a[1:]); show('endswith_t', s.endswith, t, *a[1:])
    show('removeprefix', s.removeprefix, p); show('removesuffix', s.removesuffix, p)
    b = s.encode('utf-8', 'surrogatepass'); q = piece(s).encode('utf-8', 'surrogatepass')
    if r.random() < .3: b = bytearray(b)
    a[0] = r.choice((q, q, q, bytearray(q), memoryview(q), r.randrange(-2, 258)))
    if isinstance(a[0], memoryview): n = lambda f: lambda *x: f(q, *x[1:]) if 0 else f(memoryview(q), *a[1:])
    else: n = lambda f: f
    c = [q if isinstance(a[0], memoryview) else a[0]] + a[1:]
    for m in 'find rfind index rindex count startswith endswith'.split(): show('b.' + m, n(getattr(b, m)), *c)
    show('b.in', n(b.__contains__), c[0])
for x in (1, None, b'a', ('a', 1), (1, 'a'), [], ('b', b'a')):
    for m in 'find rfind index rindex count startswith endswith __contains__'.split(): show('wrong', getattr('abc', m), x)
print(calls['wrong'])
for m in 'find startswith count'.split():
    for a in ((), ('a', 'b'), ('a', 1, 2, 3), ('a', 1.5)):
        try: getattr('abc', m)(*a)
        except TypeError as e: print(e)
`)
}

// TestStrPredicatesRandom compares the methods that test the characters of a
// str, and strip, with CPython's, for each character below U+0400 too.
func TestStrPredicatesRandom(t *testing.T) {
	checkSameAsCPython(t, strRandomPrelude+`
tests = 'isalpha isalnum isdigit isdecimal isnumeric isspace isupper islower istitle isprintable isidentifier isascii'.split()
for m in tests:
    for i in range(0x400): show(m, getattr(chr(i), m)); show(m, getattr('a' + chr(i), m)); show(m, getattr(chr(i) + 'A1', m))
words = ['Ab', 'ab', 'AB', 'A', 'a', '1', ' ', '_', '\xaa', '\xdf', '\xc4', '\u01c5', '\u3042', '']
for _ in range(6000):
    s = text(); w = ''.join([r.choice(words) for _ in range(r.randrange(5))])
    for m in tests: show(m, getattr(s, m)); show(m, getattr(w, m))
    p = r.choice((piece(s), text(5), None, r.choice(s) if s else 'a', s[:1] + s[-1:]))
    for m in 'strip lstrip rstrip'.split(): show(m, getattr(s, m), p); show(m, getattr(s, m)); show(m, getattr(' ' + s + ' \t', m))
for x in (1, b'a', []):
    for m in 'strip lstrip rstrip'.split(): show(m, getattr('abc', m), x)
for a in ((1, 2), ('a', None, 3)):
    try: 'abc'.strip(*a)
    except TypeError as e: print(e)
`)
}

// TestStrSplitRandom compares the splits and partitions of str and bytes with
// CPython's, the sizes of the lists and of their items included.
func TestStrSplitRandom(t *testing.T) {
	checkSameAsCPython(t, strRandomPrelude+`
for _ in range(8000):
    s = text(r.choice((14, 14, 14, 100))); p = piece(s)
    most = r.choice(((), (), (1,), (0,), (2,), (-1,), (5,), (index(),)))
    for m in 'split rsplit'.split(): show(m, getattr(s, m), p, *most); show(m, getattr(s, m), *(None,) + most if most else ())
    for m in 'partition rpartition'.split(): show(m, getattr(s, m), p)
    show('splitlines', s.splitlines); show('splitlines', s.splitlines, True); show('splitlines', s.splitlines, keepends=False)
    b = s.encode('latin-1', 'replace'); q = piece(s).encode('latin-1', 'replace')
    if r.random() < .3: b = bytearray(b)
    if r.random() < .2: q = bytearray(q)
    for m in 'split rsplit'.split(): show('b.' + m, getattr(b, m), q, *most); show('b.' + m, getattr(b, m), *(None,) + most if most else ())
    for m in 'partition rpartition'.split(): show('b.' + m, getattr(b, m), q)
    show('b.splitlines', b.splitlines, r.random() < .5)
s = 'a b' * 20
x = s.split(); x.append('c'); print(len(x), sys.getsizeof(x)); x = s.split(None, 3); x.append('c'); print(x, sys.getsizeof(x))
x = 'a,b'.split(','); x += 'cd'; print(x, sys.getsizeof(x))
whole = 'one' + str(len(s))
for f in (whole.split, whole.rsplit, whole.splitlines, lambda: whole.split(','), lambda: whole.rsplit('::')): print(f()[0] is whole)
w = S(whole); print(type(w.split()[0]), type(w.split(',')[0]), type(w.splitlines()[0]), type(w.rsplit('::')[0]))
for a, k in (((1,), {}), ((None, 'a'), {}), ((), {'sep': ' ', 'maxsplit': 1}), (('b',), {'maxsplit': 1}), (('b', 1, 2), {}), ((), {'x': 1}), ((b'a',), {}), ((' ', 1.5), {})):
    for m in 'split rsplit'.split():
        try: print(getattr('a b c', m)(*a, **k))
        except Exception as e: print(type(e), e)
`)
}

// TestStrJoinRandom compares join, f-strings, the repetition and the
// concatenation of strs of all kinds with CPython's.
func TestStrJoinRandom(t *testing.T) {
	checkSameAsCPython(t, strRandomPrelude+`
class L(list): pass
for _ in range(8000):
    a = r.choice(ALPHABETS) if r.random() < .5 else None
    l = [text(r.choice((3, 14, 14, 40)), a) for _ in range(r.randrange(7))]
    if r.random() < .03: l.insert(r.randrange(len(l) + 1), r.choice((1, b'a', None)))
    s = r.choice(('', '', ', ', '-', text(3), text(30)))
    show('join', s.join, l); show('join', s.join, tuple(l)); show('join', lambda: s.join(iter(l))); show('join', s.join, L(l))
    x, y, z = (text(20, a) for _ in range(3))
    show('fstring', lambda: f'{x}{y}'); show('fstring', lambda: f'<{x}:{y}>{z}'); show('fstring', lambda: f'\u3042{x}{y}')
    show('concat', x.__add__, y); show('concat', lambda: x + y + z)
    show('repeat', x.__mul__, r.choice((0, 1, 2, 3, 7, 30, -1)))
    x += y; x += z; show('concat', lambda: x)
for l in (1, 'abc', {'a': 1}, [1], ['a', 2], [S('a')], [S('')], [''], [], ['a'], ['', ''], (c for c in 'ab')):
    for s in ('', ',', S('--')):
        try: x = s.join(l); print(x, type(x), len(x) == 1 and x is chr(ord(x)))
        except TypeError as e: print(e)
`)
}

// TestStrCaseRandom compares the methods that change the case, and replace,
// with CPython's.
func TestStrCaseRandom(t *testing.T) {
	checkSameAsCPython(t, strRandomPrelude+`
cases = 'lower upper title capitalize swapcase casefold'.split()
for m in cases:
    for i in range(0x250): show(m, getattr(chr(i), m)); show(m, getattr('a' + chr(i) + 'Bc', m))
for n in range(40):
    for a in ('aZ', '@[' + chr(96) + '{Az', 'aB \xe9\xc9', '\xff\xdfab', '\xb5A'):
        s = text(n + 1, a) + r.choice(a) * n
        for m in cases: show(m, getattr(s, m))
for _ in range(6000):
    s = text(); p = piece(s); q = r.choice((piece(s), text(3), text(3), ''))
    for m in cases: show(m, getattr(s, m))
    show('replace', s.replace, p, q); show('replace', s.replace, p, q, r.choice((0, 1, 2, 3, -1, 100)))
    if s: c = r.choice(s); show('replace', s.replace, c, r.choice('ab\xe9\u3042\x00')); show('replace', s.replace, c, q); show('replace', s.replace, c, '', count=2)
    b = s.encode('latin-1', 'replace'); p = p.encode('latin-1', 'replace'); q = q.encode('latin-1', 'replace')
    if r.random() < .3: b = bytearray(b)
    for m in cases[:5]: show('b.' + m, getattr(b, m))
    show('b.replace', b.replace, p, q); show('b.replace', b.replace, p, q, r.choice((0, 1, 2, 3, -1, 100)))
s = 'unchanged' + str(len(cases)); print(s.replace('x', 'y') is s, s.replace('a', 'b', 0) is s, type(S('ab').replace('x', 'y')), s.replace('u', 'u') is s, s.lower() is s)
for a in ((), ('a',), ('a', 1), (1, 'a'), ('a', 'b', 'c'), ('a', 'b', 1, 2), ('a', 'b', 1.5), ('a', b'b')):
    try: print('abc'.replace(*a))
    except TypeError as e: print(e)
`)
}

// TestStrCodecRandom compares the encoding of strs and the decoding of bytes,
// right and wrong, with CPython's.
func TestStrCodecRandom(t *testing.T) {
	checkSameAsCPython(t, strRandomPrelude+`
import codecs
names = ['utf-8', 'utf8', 'UTF-8', 'U8', 'utf_8', 'Utf 8', 'utf-16', 'UTF16', 'utf-16-le', 'utf-32', 'ascii', 'us-ascii', 'ASCII', '646', 'latin-1', 'Latin1', 'iso-8859-1',
         'ISO8859-1', 'iso8859_1', 'L1', 'cp1252', 'utf-8-sig', 'utf\x008', '', 'nothing', '\u3042', '--utf8', 'utf8-', 'utf.8', 'latin_1!']
handlers = ['strict', 'ignore', 'replace', 'backslashreplace', 'surrogateescape', 'surrogatepass', 'xmlcharrefreplace', 'namereplace', 'unknown']
for e in names:
    show('names', 'a\xe9b'.encode, e); show('names', b'a\xe9b'.decode, e); show('names', b'abc'.decode, e); show('names', 'abc'.encode, e)
    show('names', b''.decode, e); show('names', ''.encode, e)
for i in list(range(0x900)) + [0xd7ff, 0xd800, 0xdfff, 0xe000, 0xfffe, 0xffff, 0x10000, 0x10ffff]:
    show('one', chr(i).encode, 'utf-8', 'surrogatepass'); show('one', chr(i).encode('utf-8', 'surrogatepass').decode)
pieces = [b'a', b'abc', b'abcdefghi', b'\xc3\xa9', b'\xe3\x81\x82', b'\xf0\x9f\x98\x80', b'\xc2\x80', b'\xdf\xbf', b'\xe0\xa0\x80', b'\xf4\x8f\xbf\xbf', b'\xed\x9f\xbf']
wrong = [b'\x80', b'\xc0\x80', b'\xc1', b'\xc3', b'\xe3\x81', b'\xe3', b'\xe0\x9f\xbf', b'\xed\xa0\x80', b'\xf0\x8f\xbf\xbf', b'\xf4\x90\x80\x80', b'\xf0\x9f\x98', b'\xf5', b'\xff']
for _ in range(8000):
    s = text(r.choice((14, 40))); e = r.choice(('utf-8', 'utf-8', 'ascii', 'latin-1', 'utf-16')); h = r.choice(handlers)
    show('encode', s.encode); show('encode', s.encode, e); show('encode', s.encode, e, h); show('encode', s.encode, errors=h)
    b = b''.join([r.choice(pieces[:r.choice((3, 4, 5, 6, 11))]) for _ in range(r.randrange(12))])
    show('decode', b.decode); show('decode', bytearray(b).decode, 'utf-8'); show('decode', str, b, e, h)
    if r.random() < .5:
        i = r.randrange(len(b) + 1); b = b[:i] + r.choice(wrong) + b[i:]
    show('wrong', b.decode, e, h); show('wrong', b.decode, 'utf-8', h); show('wrong', b.decode)
    show('partial', codecs.utf_8_decode, b[:r.randrange(len(b) + 1)], h, False)
    d = codecs.getincrementaldecoder('utf-8')('replace'); i = r.randrange(len(b) + 1); show('partial', lambda: (d.decode(b[:i]), d.decode(b[i:], True)))
for a, k in ((('a', 'b', 'c'), {}), ((1,), {}), (('utf-8', 1), {}), ((), {'errors': 'strict'}), ((), {'encoding': 'ascii', 'errors': 'x'}), ((None,), {}), (('a\x00',), {}), ((), {'x': 1})):
    for f in ('abc'.encode, b'abc'.decode):
        try: print(f(*a, **k))
        except Exception as e: print(type(e), e)
`)
}

// TestStrBytesRandom compares the methods of bytes and bytearray with
// CPython's, with results around the sizes where the room of a bytes object
// changes.
func TestStrBytesRandom(t *testing.T) {
	checkSameAsCPython(t, strRandomPrelude+`
class B(bytes): pass
PARTS = [b'ab', b'aB1 \t\n', b'\r\n\x0b\x0c a', b'\xe3\x81\x82a', b'0123456789', b'-+_ 0', b'the quick BROWN fox.', b'\x00\x01\x7f\x80\xff', b"'\"\\a"]
def raw(most=14):
    n = r.choice((0, 1, 2, 3, 15, 16, 17, 32, 33, 224, 225, r.randrange(most), r.randrange(most), r.randrange(300))); a = r.choice(PARTS)
    b = bytes([r.choice(a) for _ in range(n)])
    return r.choice((b, b, b, b, bytearray(b), B(b)))
def part(b):
    if not b or r.random() < .3: return raw(4)[:4]
    i = r.randrange(len(b)); return b[i:i + r.choice((1, 1, 2, 3, 5, len(b)))]
for _ in range(5000):
    b = raw(); p = part(b); q = part(raw()); n = r.choice((-1, -1, 0, 1, 2, 5))
    show('concat', lambda: b + p); show('concat', lambda: p + b); show('repeat', lambda: b * n)
    show('in', lambda: p in b); show('in', lambda: b[:1] in b); show('in', b.__contains__, r.choice((0, 97, 255, 256, -1, 'a', None, 1.5, 2**80)))
    show('in', lambda: memoryview(p) in b)
    show('slice', lambda: b[index():index()]); show('slice', lambda: b[index():index():r.choice((1, 2, -1, -3, 0))]); show('index', lambda: b[r.randrange(-20, 20)])
    show('replace', b.replace, p, q, n); show('replace', b.replace, p, q); show('replace', b.replace, p[:1], q[:1], n)
    show('split', b.split, p, n); show('split', b.rsplit, p, n); show('split', b.split); show('split', b.rsplit, None, n); show('splitlines', b.splitlines, n > 0)
    show('partition', b.partition, p); show('partition', b.rpartition, p); show('strip', b.strip); show('strip', b.strip, p); show('strip', b.lstrip, p); show('strip', b.rstrip, p)
    show('join', p.join, [part(b) for _ in range(r.randrange(5))]); show('join', b.join, (q, p))
    for m in 'lower upper title capitalize swapcase isalpha isdigit isalnum isspace islower isupper istitle isascii hex'.split(): show(m, getattr(b, m))
    show('eq', lambda: (b == p, b < p, b == bytes(b), hash(bytes(b)) == hash(bytes(bytearray(b)))))
    show('new', bytes, b); show('new', bytearray, b); show('new', bytes, list(b)); show('repr', repr, b); show('fill', b.center, len(b) + n, b'*'); show('fill', b.zfill, len(b) + n)
    show('percent', lambda: b'<%s|%b>' % (b, p)); show('removeprefix', b.removeprefix, p); show('removesuffix', b.removesuffix, p); show('expandtabs', b.expandtabs, n)
`)
}

// TestPercentOneCharacter compares which one-character results of % are the
// shared strs with CPython.
func TestPercentOneCharacter(t *testing.T) {
	checkSameAsCPython(t, `
for f in '%.0f %g %.1g %.0g %G %1.0f %-.0f %d %i %u %x %o %.0d %.1d %1d %s %.1s %1s %r %c'.split():
    for x in (0.0, 7.0, 5e-324, 7, True, 'a'):
        try: y = f % x
        except TypeError: continue
        if len(y) == 1: print(f, x, y, y is chr(ord(y)))
`)
}

// TestStrFormatResultObjects shows which object str.format gives when there is
// nothing to put together: the format, the last field, or the str that is there
// once for no or one character.
func TestStrFormatResultObjects(t *testing.T) {
	checkSameAsCPython(t, `
class S(str):
    def __repr__(self): return 'S'
s = S('abc'); t = 'xabc'[1:]; e = S(''); one = S('a')
print(type(s.format()), type(s.format(1)), type(e.format()), type(one.format()), type(S('{}').format(s)), type(S('a{}').format('')))
print(t.format() is t, t.format(5) is t, s.format() is s, e.format() is '', one.format() is chr(97), one.format() == 'a')
print([x is y for x, y in ((''.format(), ''), ('{}'.format(''), ''), ('{}{}'.format('', ''), ''), ('{}'.format(7), chr(55)), ('a{}'.format(''), chr(97)), ('{}'.format('ab'), 'ab'), ('{}'.format(t), t), ('{}'.format('\xe9a'[:1]), chr(233)))])
print(type(s.format_map({})), t.format_map({}) is t, '{a}'.format(a='xa'[1:]) is chr(97))
print([type(f.format(*a)).__name__ + str([f.format(*a) is x for x in a]) for f in ('{}', '{}{}', '{}{}{}', 'a{}', '{}a', '') for a in ((t, '', t), ('', t, ''), ('', '', t), (t, t, t), (7, '', ''), ('', 7, t), (s, s, s), ('', s, ''))])
print("end")
`)
}

// TestStrFormatRandom compares format, str.format and % with CPython's.
func TestStrFormatRandom(t *testing.T) {
	checkSameAsCPython(t, strRandomPrelude+`
class I(int): pass
class F(float): pass
def number():
    k = r.randrange(9); n = r.choice((0, 1, 7, 10, 255, 1000, 99999, 123456, 10**6, 2**31, 10**15 + 3, 2**63 - 1, 2**63, 2**64, 10**25, r.randrange(1000), r.randrange(10**9)))
    if k < 4: return r.choice((n, -n))
    x = r.choice((0.0, 1.0, .5, 1.5, 2.5, .125, 1e-5, 1e-4, 9.995, 99999.5, 999999.5, 1e15, 1e16, 1e17, 1e20, 1e22, 1.7e308, 5e-324, float('inf'), float('nan'), 1 / 3, r.random(), r.random() * 10**r.randrange(-9, 25), float(n)))
    if k < 8: return r.choice((x, -x))
    return r.choice((True, False, I(n), F(x), None, 3 + 4j))
def spec():
    s = r.choice(('',) * 6 + ('<', '>', '^', '=', '*<', '0>', ' ^', 'x=', '<<', '\xe9>', '\u3042^', '0<', '=='))
    s += r.choice(('',) * 6 + ('+', '-', ' ')) + r.choice(('',) * 12 + ('z', '#', '#', '#')) + r.choice(('', '', '', '0', '00'))
    s += r.choice(('', '', '', '1', '2', '5', '8', '12', '20', '99', '100', '130', '007')) + r.choice(('',) * 6 + (',', '_', ',_'))
    s += r.choice(('',) * 5 + ('.0', '.1', '.2', '.2', '.3', '.6', '.10', '.17', '.20', '.21', '.40', '.', '.2,', '.3_'))
    return s + r.choice(('', '', 'd', 'd', 'f', 'f', 'f', 'e', 'E', 'g', 'G', 'F', '%', 'x', 'X', 'o', 'b', 's', 's', 'c', 'n', 'r', 'q', 'dd'))
for _ in range(30000):
    v = number() if r.random() < .75 else text(); s = spec()
    show('format', format, v, s)
    show('method', ('{:' + s + '}').format, v); show('method', ('a{0:' + s + '}|{0:' + s + '}').format, v)
def star(): return r.choice((0, 1, 5, 12, 100, 1500, -1, -5, -100, 2**63, 2**70, -2**70, 'a', 1.5, None, True))
def conversion(args):
    # The value of a * is small, or one that is refused before a str is made.
    s = '%' + r.choice(('',) * 6 + ('-', '0', '+', ' ', '#', '-0', '0-', '#0'))
    w = r.choice(('', '', '', '1', '5', '12', '99', '100', '007', '*')); p = r.choice(('',) * 5 + ('.0', '.1', '.2', '.3', '.17', '.20', '.21', '.', '.*'))
    args.extend([star() for c in w + p if c == '*']); args.append(number() if r.random() < .7 else text())
    return s + w + p + r.choice('dddiuussssrraxXofffeEgGFc%q')
for _ in range(20000):
    n = r.choice((1, 1, 2, 3)); a = []
    f = ''.join([r.choice(('', '', 'a', ': ', '%%', '\xe9', '\u3042')) + conversion(a) for _ in range(n)]) + r.choice(('', '', 'z'))
    k = r.randrange(12)
    if k == 0: a.append(number())
    elif k == 1: a.pop()
    show('percent', f.__mod__, tuple(a))
    if n == 1 and '*' not in f: show('percent1', f.__mod__, number()); show('percent1', f.__mod__, text())
a = 'hello'; b = '\xe9'
for f in ('%s', '%5s', '%6s', '%.5s', '%.9s', '%r'): print(f % a is a, f % (a,) is a, f % b is b)
for s in ('', 's', '5', '6', '.5', '.4', '<5s', '^5'): print(s, format(a, s) is a, ('{:' + s + '}').format(a) is a, format(b, s) is b, ('{:' + s + '}').format(b) is b)
for x in (7, 7.0, 'a', ''): print([y is chr(ord(y)) for f in ('%s', '%d', '%x', '%.0f', '%1s', '%1d', '%o', '%g', '%i') for y in [(f % x) if 's' in f or isinstance(x, int) or isinstance(x, float) and f not in ('%x', '%o') else 'a'] if len(y) == 1])
print([y is chr(ord(y)) for y in (format(7, 'd'), format(7, 'x'), format(7.0, '.0f'), format('', '1'), format('a', '1'), '{:d}'.format(7), '{:.0f}'.format(7.0), '{}'.format(7))])
class M(dict): pass
for x in ({'a': 1}, M(a=2), [1], (), (1, 2), {}): 
    for f in ('%s', '%(a)s', '%d', 'a', '%(a)5d%%', '%s%s', ''): show('mapping', f.__mod__, x)
print(sorted(calls.items())); print([h.hexdigest() for h in block.values()])
print('end')
`)
}

// TestShortSpec compares the short way of format with the general one.
func TestShortSpec(t *testing.T) {
	ts := listThreadState(t)
	general := func(v, spec Value) Value {
		switch Py_TYPE(v) {
		case &PyLong_Type:
			return int___format___impl(ts, v, spec)
		case &PyFloat_Type:
			return float___format___impl(ts, v, spec)
		}
		return unicode___format___impl(ts, v, spec)
	}
	values := append(aotTexts(ts), aotScalars()...)
	for _, v := range values {
		switch Py_TYPE(v) {
		case &PyLong_Type, &PyFloat_Type, &PyUnicode_Type:
		default:
			continue
		}
		for _, spec := range append([]string{"+.3e", "#x", "#X", "<#10x", "=+12,", ",.1f", "_d", "_x", "+g", ".0g", "=^20.3%", "0=9d", "x012d", " .1f"}, aotSpecs...) {
			s := PyUnicode_FromString(spec)
			if spec == "" || !asStr(s).ascii {
				continue
			}
			got := formatShort(v, spec)
			if got.IsNULL() {
				continue
			}
			aotSameStr(t, ts, "format of "+reprOf(t, ts, v)+" with "+spec, got, true, general(v, s), v)
		}
	}
}

// TestStrIntRandom compares int of a str and str of an int with CPython's.
func TestStrIntRandom(t *testing.T) {
	checkSameAsCPython(t, strRandomPrelude+`
for n in range(140):
    for d in (-1, 0, 1):
        for v in (2**n + d, 10**(n // 3) + d): show('edges', str, v); show('edges', str, -v); show('edges', int, str(v)); show('edges', int, str(-v))
def digits(base):
    return ''.join([r.choice('0123456789abcdefghijklmnopqrstuvwxyz'[:base]) for _ in range(r.choice((0, 1, 2, 3, 5, 8, 14, 15, 16, 17, 18, 19, 20, 24, 37, 38, 39, 60)))])
for _ in range(30000):
    b = r.choice((10, 10, 10, 16, 16, 8, 2, 0, 0, 7, 36, 17, 1, 37, -1)); s = digits(b if 2 <= b <= 36 else r.choice((10, 16)))
    if r.random() < .3: s = s.upper()
    s = r.choice(('',) * 8 + ('0x', '0X', '0b', '0o', '0', '00', '_', '0x_')) + s
    s = r.choice(('',) * 6 + ('-', '+', '-', '--', '- ')) + s
    s = r.choice(('',) * 6 + (' ', '\n', '\t', '\x1c', '\xa0')) + s + r.choice(('',) * 6 + (' ', '\n', '  ', '\r\n', '\x00', '_', ' 1', '\u3000', 'g', '.'))
    if r.random() < .1 and s: i = r.randrange(len(s)); s = s[:i] + r.choice(('_', '\u0663', '\uff15', ' ', '-', '\u3042')) + s[i:]
    if r.random() < .04: s = S(s)
    show('int', int, s, b); show('int10', int, s)
    try: v = int(s, b)
    except ValueError: continue
    show('str', str, v); show('str', '%d'.__mod__, v); show('str', '{}|{:x}|{:,}'.format, v, v, v); show('str', lambda: f'{v}{v!r}')
    show('hash', lambda: (hash(v), v.bit_length(), v == int(str(v)), v + 1, -v, sys.getsizeof(v)))
print([h.hexdigest() for h in block.values()])
`)
}

// TestStrCharsRandom compares the lists and tuples of the characters of strs,
// repetition and translate with CPython's.
func TestStrCharsRandom(t *testing.T) {
	checkSameAsCPython(t, strRandomPrelude+`
for _ in range(6000):
    s = text(); n = r.choice((0, 1, 2, 3, 7, 8, 9, 17, 40, -1)); l = list(text(5))
    show('list', list, s); show('tuple', tuple, s); show('extend', lambda: (l.extend(s), l, sys.getsizeof(l))); show('extend', lambda: [*s, *l]); show('extend', lambda: (*s, *l))
    l2 = [1, 2, 3]; show('iadd', lambda: (l2.__iadd__(s), sys.getsizeof(l2), l2.append(1), sys.getsizeof(l2)))
    l3 = []; show('empty', lambda: (l3.extend(s), sys.getsizeof(l3), l3.append(1), sys.getsizeof(l3), l3[:0].extend('')))
    show('mul', lambda: s * n); show('mul', lambda: s[:1] * n); show('sorted', sorted, s); show('set', lambda: sorted(set(s)))
    m = {ord(c): r.choice((None, 'x', 'yy', '', 'z', 65, 0xe9, 0x3042, '\u3042', 'q')) for c in piece(s)}
    show('translate', s.translate, m); show('translate', s.translate, str.maketrans('ab', 'xy', ' ')); show('translate', s.translate, 'abc' * 50)
    show('identity', lambda: [c is d for c, d in zip(list(s), tuple(s)) if c < '\u0100'])
print([h.hexdigest() for h in block.values()])
`)
}
