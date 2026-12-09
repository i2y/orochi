// Tests of bytes_methods.go: the methods that bytes shares with bytearray
// (Objects/bytes_methods.c and the bytes instances of the stringlib
// templates), through the methods of bytes, with CPython 3.14 printing
// the same (checkSameAsCPython). The programs use bytesTestPrelude
// (bytesobject_test.go).

package vm

import "testing"

// TestBytesFind checks find, index, rfind, rindex and count
// (bytes_methods.go's find_internal and _Py_bytes_count) with bytes and
// integer subsequences, every kind of start and end, the errors of their
// arguments and long haystacks (stringlib.go's fastsearch with uint8).
func TestBytesFind(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
hay = b'abcabcabcXabc'
subs = [b'abc', b'a', b'c', b'X', b'', b'abcd', b'zz', b'cab', 97, 88, 0, I(98), BS(b'bc'), hay, hay + b'!']
ranges = [(), (0,), (1,), (-3,), (100,), (-100,), (2, 8), (2, -2), (8, 2), (None, 5), (3, None), (None, None), (I(1), I(9)), (2**100,), (-2**100, 2**100), (0, 0), (13, 13), (14, 14)]
for m in ('find', 'rfind', 'index', 'rindex', 'count'):
    for sub in subs:
        print(m, repr(sub), end=' ')
        for r in ranges:
            try:
                v = getattr(hay, m)(sub, *r)
            except BaseException as e:
                v = type(e).__name__ + ': ' + str(e)
            print(v, end='; ')
        print()
for m in ('find', 'rfind', 'index', 'rindex', 'count'):
    show(getattr(hay, m), 'a')
    show(getattr(hay, m), 256)
    show(getattr(hay, m), -1)
    show(getattr(hay, m), 2**100)
    show(getattr(hay, m), 1.5)
    show(getattr(hay, m), None)
    show(getattr(hay, m), b'a', 'x')
    show(getattr(hay, m), b'a', 0, 1.5)
    show(getattr(hay, m))
    show(getattr(hay, m), b'a', 1, 2, 3)
    show(getattr(hay, m), sub=b'a')
show(b''.find, b'')
show(b''.rfind, b'')
show(b''.count, b'')
show(b''.find, b'', 1)
show(b'aaaa'.count, b'aa')
show(b'aaaa'.count, b'a', 1, 3)
show(b'aaaa'.count, 97, -2)
show((b'ab' * 3000 + b'abc').find, b'abc')
show((b'ab' * 3000 + b'abc').rfind, b'ab', 0, 4000)
show((b'x' * 40000 + b'needle' + b'x' * 40000).find, b'needle')
show((b'x' * 40000 + b'needle' + b'x' * 40000).count, b'x' * 1000)
show((b'aab' * 10000).count, b'aab')
show((b'abcdefgh' * 5000).rfind, b'defgha')
`)
}

// TestBytesStartsEndsWith checks startswith and endswith with bytes,
// tuples, start and end, and their errors.
func TestBytesStartsEndsWith(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
hay = b'abcabcabcXabc'
ranges = [(), (0,), (1,), (-3,), (100,), (-100,), (2, 8), (2, -2), (8, 2), (None, 5), (3, None), (None, None), (I(1), I(9)), (2**100,), (-2**100, 2**100), (0, 0), (13, 13), (14, 14)]
for m in ('startswith', 'endswith'):
    for sub in (b'abc', b'', b'X', b'bc', (b'x', b'abc'), (b'x', b'y'), (), BS(b'ab'), (BS(b'a'),), hay, hay + b'!'):
        print(m, repr(sub), end=' ')
        for r in ranges:
            try:
                v = getattr(hay, m)(sub, *r)
            except BaseException as e:
                v = type(e).__name__ + ': ' + str(e)
            print(v, end='; ')
        print()
    show(getattr(hay, m), 'a')
    show(getattr(hay, m), 97)
    show(getattr(hay, m), ('a',))
    show(getattr(hay, m), (b'a', 'b'))
    show(getattr(hay, m), (b'x', 1))
    show(getattr(hay, m), [b'a'])
    show(getattr(hay, m), None)
    show(getattr(hay, m))
    show(getattr(hay, m), b'a', 'x')
    show(getattr(hay, m), b'a', 1, 2, 3)
`)
}

// TestBytesSplit checks split and rsplit (the bytes instance of
// stringlib/split.h) on whitespace and on separators, every maxsplit, the
// arguments and their errors, and the identity of an unsplit result.
func TestBytesSplit(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
texts = [b'', b' ', b'a', b'a b  c ', b'  a\tb\nc\x0bd\x0ce\rf\x1cg  ', b'a,b,,c,', b',', b',,', b'abcabcab', b'\xa0x\xa0', b'x\x85y']
seps = [None, b',', b' ', b'ab', b'abc', b'cab', BS(b','), b'x']
for t in texts:
    for sep in seps:
        for ms in (-1, 0, 1, 2, 100, -5, 2**100):
            for m in ('split', 'rsplit'):
                try:
                    v = getattr(t, m)(sep, ms)
                except BaseException as e:
                    v = type(e).__name__ + ': ' + str(e)
                print(m, repr(t), repr(sep), ms, v)
for m in ('split', 'rsplit'):
    show(getattr(b'a b', m), b'')
    show(getattr(b'a b', m), '')
    show(getattr(b'a b', m), ' ')
    show(getattr(b'a b', m), 1)
    show(getattr(b'a b', m), None, 'x')
    show(getattr(b'a b', m), None, 1.5)
    show(getattr(b'a b', m), None, I(1))
    show(getattr(b'a b c', m), maxsplit=1)
    show(getattr(b'a,b,c', m), sep=b',', maxsplit=1)
    show(getattr(b'a b', m), b' ', 1, 2)
    show(getattr(b'a b', m), x=1)
    show(getattr(b'a b', m), b' ', sep=b' ')
    show(getattr(b'a b', m), -2**100, maxsplit=1)
show(lambda: [len(x) for x in (b'a ' * 30).split()])
show(lambda: (b'a,' * 30).rsplit(b',', 15))
show(lambda: (b'ab,' * 30).split(b'ab,', 13))
x = b'abc'
print(x.split()[0] is x, x.split(b',')[0] is x, x.rsplit()[0] is x, x.rsplit(b'zz')[0] is x, x.split(b'zz')[0] is x)
print(type(BS(b'a b').split()[0]), BS(b'abc').split()[0] is BS(b'abc'))
`)
}

// TestBytesPartition checks partition and rpartition
// (stringlib/partition.h).
func TestBytesPartition(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
for t in (b'', b'a', b'abc', b'a,b,c', b',,', b'abcabc'):
    for sep in (b',', b'a', b'c', b'abc', b'bca', b'x', b'abcabcabc', BS(b','), b'\x00'):
        print(repr(t), repr(sep), t.partition(sep), t.rpartition(sep))
show(b'abc'.partition, b'')
show(b'abc'.rpartition, b'')
show(b'abc'.partition, 'a')
show(b'abc'.partition, 97)
show(b'abc'.partition)
show(b'abc'.partition, b'a', b'b')
t = b'abc'
print(t.partition(b'x')[0] is t, t.rpartition(b'x')[2] is t, t.partition(b'x')[1] is b''.join([]))
sep = BS(b'b')
print(t.partition(sep)[1] is sep, type(t.partition(sep)[1]))
`)
}

// TestBytesJoin checks bytes.join (stringlib/join.h): lists, tuples,
// iterators, the errors of non-bytes items and the identity of a single
// item.
func TestBytesJoin(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
show(b','.join, [b'a', b'b', b'c'])
show(b','.join, [])
show(b','.join, [b'a'])
show(b','.join, (b'a', BS(b'b')))
show(b','.join, iter([b'x', b'y']))
show(b','.join, [b'a', 'b'])
show(b','.join, [b'a', 1])
show(b','.join, 5)
show(b','.join, 'abc')
show(b','.join, b'abc')
show(b''.join, [b'a' * 3, b'', b'b'])
show(b'--'.join, [BS(b'only')])
show(b'xy'.join, [b''] * 5)
show(b','.join)
lst = [b'q']
print(b','.join(lst) is lst[0], b''.join([b'a', b'']) == b'a')
show(lambda: len(b'.'.join([b'x' * 1000] * 2000)))
class G:
    def __iter__(self):
        yield b'a'
        raise RuntimeError('mid-join')
show(b','.join, G())
`)
}

// TestBytesStrip checks strip, lstrip and rstrip with and without bytes to
// strip.
func TestBytesStrip(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
for t in (b'', b'  ', b'  a b  ', b'\t\n\x0b\x0c\r a \x1c\x85\xa0', b'xxaxx', b'abc', b'\x00a\x00'):
    for arg in ((), (None,), (b'x',), (b' ',), (b'',), (b'ax',), (b'\x00',), (BS(b'x'),)):
        print(repr(t), arg, t.strip(*arg), t.lstrip(*arg), t.rstrip(*arg))
for m in ('strip', 'lstrip', 'rstrip'):
    show(getattr(b'ab', m), 'a')
    show(getattr(b'ab', m), 97)
    show(getattr(b'ab', m), b'a', b'b')
    show(getattr(b'ab', m), chars=b'a')
y = b'abc'
print(y.strip() is y, y.strip(b'x') is y, y.lstrip(b'x') is y, y.rstrip() is y, y.strip(b'a') is y)
print(type(BS(b' a ').strip()), BS(b'a').strip() is BS(b'a'))
`)
}

// TestBytesReplace checks replace (stringlib/transmogrify.h's replace
// functions): every case of empty, single-byte and longer old and new
// values, every count, the errors and the identity of an unchanged result.
func TestBytesReplace(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
for t in (b'', b'a', b'aaa', b'abcabc', b'abab', b'Python'):
    for old, new in ((b'', b''), (b'', b'.'), (b'', b'-='), (b'a', b''), (b'ab', b''), (b'a', b'x'), (b'ab', b'xy'),
                     (b'a', b'xyz'), (b'ab', b'x'), (b'abc', b'XYZW'), (b'zz', b'y'), (b'aa', b'b'), (b'ba', b'')):
        for cnt in (-1, 0, 1, 2, 100, -2**100, 2**100):
            try:
                v = t.replace(old, new, cnt)
            except BaseException as e:
                v = type(e).__name__ + ': ' + str(e)
            print(repr(t), repr(old), repr(new), cnt, v)
show(b'abc'.replace, 'a', b'b')
show(b'abc'.replace, b'a', 'b')
show(b'abc'.replace, b'a', b'b', 'x')
show(b'abc'.replace, b'a', b'b', 1.5)
show(b'abc'.replace, b'a', b'b', I(1))
show(b'abc'.replace, b'a')
show(b'abc'.replace, b'a', b'b', 1, 2)
show(b'abc'.replace, b'a', b'b', count=1)
show(lambda: b'abc'.replace(b'', b'x' * 2**62))
show(lambda: (b'a' * 10).replace(b'a', b'x' * 2**60))
z = b'abc'
print(z.replace(b'x', b'y') is z, z.replace(b'a', b'a', 0) is z, z.replace(b'', b'') is z, z.replace(b'abcd', b'') is z, z.replace(b'b', b'b') is z)
print(type(BS(b'abc').replace(b'x', b'y')), BS(b'a').replace(b'q', b'r') is BS(b'a'))
`)
}

// TestBytesRemoveAffix checks removeprefix and removesuffix.
func TestBytesRemoveAffix(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
for t in (b'', b'abc', b'abcabc'):
    for a in (b'', b'a', b'abc', b'abcd', b'c', b'bc', BS(b'ab')):
        print(repr(t), repr(a), t.removeprefix(a), t.removesuffix(a))
show(b'abc'.removeprefix, 'a')
show(b'abc'.removesuffix, 99)
show(b'abc'.removeprefix)
w = b'abc'
print(w.removeprefix(b'x') is w, w.removesuffix(b'') is w, type(BS(b'ab').removeprefix(b'a')), type(BS(b'ab').removeprefix(b'x')))
`)
}

// TestBytesTranslate checks translate and maketrans.
func TestBytesTranslate(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
table = bytes.maketrans(b'abc', b'xyz')
print(table)
ident = bytes.maketrans(b'', b'')
print(ident == bytes(range(256)))
for t in (b'', b'abc', b'aabbccdd', bytes(range(256))):
    for args in ((table,), (None,), (table, b'a'), (None, b'ab'), (table, b''), (None, b''), (ident,), (table, b'xyz'), (BS(table),), (None, BS(b'c'))):
        try:
            v = t.translate(*args)
        except BaseException as e:
            v = type(e).__name__ + ': ' + str(e)
        print(repr(t)[:40], len(args), v)
show(b'abc'.translate, None, delete=b'b')
show(b'abc'.translate, table, delete=b'x')
show(b'abc'.translate, b'x')
show(b'abc'.translate, 'x' * 256)
show(b'abc'.translate, None, 'x')
show(b'abc'.translate, None, 98)
show(b'abc'.translate)
show(b'abc'.translate, None, b'', b'')
show(b'abc'.translate, table=None)
show(b'abc'.translate, None, deletechars=b'a')
s = b'abc'
print(s.translate(None) is s, s.translate(ident) is s, s.translate(table) is s, s.translate(None, b'x') is s, s.translate(None, b'') is s)
print(type(BS(b'abc').translate(None)), BS(b'abc').translate(None) is BS(b'abc'))
show(bytes.maketrans, b'ab', b'c')
show(bytes.maketrans, 'a', 'b')
show(bytes.maketrans, b'a')
show(bytes.maketrans, b'a', b'b', b'c')
show(bytes.maketrans, frm=b'a', to=b'b')
show(b'x'.maketrans, b'a', b'b')
show(BS.maketrans, b'a', b'b')
show(bytes.maketrans, b'aa', b'bc')
`)
}

// TestBytesExpandtabs checks expandtabs (stringlib/transmogrify.h).
func TestBytesExpandtabs(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
for t in (b'', b'\t', b'a\tb', b'abc\tdef\tg', b'a\tb\nc\td\re\tf', b'\t\t', b'12345678\t9', b'x' * 7 + b'\t'):
    for ts_ in ((), (0,), (1,), (4,), (8,), (-1,), (3,)):
        print(repr(t), ts_, t.expandtabs(*ts_))
show(b'a\tb'.expandtabs, tabsize=4)
show(b'a\tb'.expandtabs, 'x')
show(b'a\tb'.expandtabs, 2**31)
show(b'a\tb'.expandtabs, -2**31 - 1)
show(b'a\tb'.expandtabs, 1.5)
show(b'a\tb'.expandtabs, I(3))
show(b'a\tb'.expandtabs, 4, 4)
show(b'a\tb'.expandtabs, tabsiz=4)
e = b'abc'
print(e.expandtabs() is e)
`)
}

// TestBytesPad checks center, ljust, rjust and zfill, with their fill bytes
// and errors, and the MemoryError of a huge width.
func TestBytesPad(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
for t in (b'', b'a', b'ab', b'abc', b'-12', b'+3', b'-', b'+', b'x-1'):
    for w in (-1, 0, 1, 2, 3, 4, 5, 6, 7):
        print(repr(t), w, t.center(w), t.center(w, b'*'), t.ljust(w), t.ljust(w, b'-'), t.rjust(w), t.rjust(w, b'.'), t.zfill(w))
for m in ('center', 'ljust', 'rjust'):
    show(getattr(b'ab', m), 5, 'x')
    show(getattr(b'ab', m), 5, b'xy')
    show(getattr(b'ab', m), 5, b'')
    show(getattr(b'ab', m), 5, 120)
    show(getattr(b'ab', m), 'x')
    show(getattr(b'ab', m), 2**63)
    show(getattr(b'ab', m), 2**62)
    show(getattr(b'ab', m), I(4))
    show(getattr(b'ab', m))
    show(getattr(b'ab', m), 5, b'x', 3)
    show(getattr(b'ab', m), width=5)
    show(getattr(b'ab', m), 5, BS(b'#'))
show(b'ab'.zfill, 'x')
show(b'ab'.zfill, 2**63)
show(b'ab'.zfill, -2**63)
show(b'ab'.zfill)
show(b'ab'.zfill, I(4))
show(b'ab'.zfill, 2**62)
show(b'a'.ljust, 2**63 - 1)
show(b'a'.rjust, 2**63 - 2)
c = b'abc'
print(c.center(3) is c, c.ljust(2) is c, c.rjust(-1) is c, c.zfill(3) is c, c.center(4) is c)
print(type(BS(b'a').center(1)), type(BS(b'a').zfill(5)), BS(b'a').ljust(1) is BS(b'a'))
`)
}

// TestBytesCtype checks the is* methods on every single byte and on longer
// bytes, and lower, upper, title, capitalize and swapcase (bytes_methods.c
// and stringlib/ctype.h).
func TestBytesCtype(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
names = ('isspace', 'isalpha', 'isalnum', 'isascii', 'isdigit', 'islower', 'isupper', 'istitle')
for n in names:
    print(n, [i for i in range(256) if getattr(bytes([i]), n)()], getattr(b'', n)())
for t in (b'abc', b'ABC', b'Abc', b'Abc Def', b'ABC def', b'aBc', b'A1b', b'1a', b'A', b'Ab1C', b'a b', b' ', b'\x80a', b'Hello World', b'Hello world', b'HELLO', b'123', b'1A', b'Aa Aa', b'aA', b'\xc0\xe0', b'12a', b'abc\x00', b'\t\n'):
    print(repr(t), [getattr(t, n)() for n in names])
for t in (b'', b'abc', b'ABC', b'aBc dEf', b'hello world', b"they're bill's", b'\xe0\xc0 aB1cD', b'123abc', b'a1b2', b'_x', b'x' * 50):
    print(repr(t), t.lower(), t.upper(), t.title(), t.capitalize(), t.swapcase())
q = b'abc'
print(q.lower() is q, q.upper() is q, b''.lower() is b''.upper(), type(BS(b'a').lower()), (b'x').lower() is b'x'.lower())
show(b'a'.lower, 1)
show(b'a'.isalpha, 1)
`)
}

// TestBytesSplitlines checks splitlines with and without keepends.
func TestBytesSplitlines(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
for t in (b'', b'a', b'a\nb', b'a\r\nb\rc\n', b'\n', b'\r\n', b'\r\r\n\n', b'a\x0bb\x0cc\x1cd\x1de\x1ef\x85g', b'abc\n\n', b'\n\nabc'):
    print(repr(t), t.splitlines(), t.splitlines(True), t.splitlines(keepends=True), t.splitlines(False))
show(b'a\nb'.splitlines, 'x')
show(b'a\nb'.splitlines, 2)
show(b'a\nb'.splitlines, None)
show(b'a\nb'.splitlines, 1, 2)
show(b'a\nb'.splitlines, keepend=True)
class Bad:
    def __bool__(self): raise ValueError('no bool')
show(b'a\nb'.splitlines, Bad())
v = b'abc'
print(v.splitlines()[0] is v, type(BS(b'abc').splitlines()[0]))
`)
}

// TestBytesDecode checks decode with its encodings, error handlers and
// argument errors.
func TestBytesDecode(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
show(b'abc'.decode)
show(b'\xc3\xa9'.decode)
show(b'\xc3\xa9'.decode, 'utf-8')
show(b'\xc3\xa9'.decode, 'latin-1')
show(b'\xc3\xa9'.decode, encoding='ascii', errors='replace')
show(b'\xff'.decode)
show(b'\xff'.decode, 'ascii')
show(b'\xffab'.decode, 'utf-8', 'ignore')
show(b'\xffab'.decode, 'utf-8', 'surrogateescape')
show(b'\xffab'.decode, errors='backslashreplace')
show(b'abc'.decode, 1)
show(b'abc'.decode, 'utf-8', 1)
show(b'abc'.decode, 'a\0b')
show(b'abc'.decode, 'utf-8', 'strict', 1)
show(b'abc'.decode, encodin='x')
show(b'a\x00b'.decode, 'utf-8')
show(BS(b'xyz').decode)
show(b'\xe9'.decode, 'utf-8', 'nosuchhandler')
`)
}
