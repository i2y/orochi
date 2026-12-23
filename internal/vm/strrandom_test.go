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
