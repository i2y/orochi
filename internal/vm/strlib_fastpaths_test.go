// Differential tests (checkSameAsCPython) of the fast paths of the regex
// engine, the codecs and the str/bytes methods: the data-stack and literal-prefix handling of _sre, the
// word-at-a-time ASCII scans of the decoders, the single-allocation pieces
// of split and the direct-to-writer int formatting of repr.

package vm

import "testing"

// TestSreFastpathsSameAsCPython covers literal prefixes (length 1 and
// longer, dense and sparse hits), charset-started patterns, backtracking
// over repeats, groups and their spans/lastindex, pos/endpos, bytes
// patterns, the IGNORECASE/ASCII/UNICODE flags, overlapping finds, sub
// with a callable, and scanners.
func TestSreFastpathsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import re

def show(m):
    if m is None:
        print('no match')
    else:
        print('match', m.span(), m.groups(), m.lastindex, m.pos, m.endpos)

# literal prefix of length 1, sparse and dense hits
p = re.compile('Python|Perl')
for s in ['-' * 200 + 'Perl' + '-' * 30, 'PPPPythonPPP', 'no hit here',
          'Perl', 'Python', 'P', '']:
    show(p.search(s))
    show(p.match(s))

# literal prefix longer than 1, overlap table use
p = re.compile('ababc')
for s in ['ababababc', 'ababc', 'xababababc', 'ababxababc', 'ab']:
    show(p.search(s))

# charset-started patterns
p = re.compile('[0a-z][a-z0-9]*,')
for s in ['--a5,b7,c9,--', 'zzz', '0,', '-0a,']:
    show(p.search(s))

# repeats and backtracking
for pat, s in [(r'.*Python', 'xxPythxxPythonxx'), (r'.*P.*y.*t.*h.*o.*n.*', 'zPythonz'),
               (r'(a+)+b', 'aaaaaaaaaaaaaaaaab'), (r'(a|aa)+b', 'aaaaab'),
               (r'a*', 'aaa'), (r'a*?', 'aaa'), (r'a+?', 'aaa'),
               (r'(?:[a-z][a-z0-9]*,)+', 'a5,b7,c9,tail'),
               (r'(Python)\1', 'PythonPython'), (r'(Python)\1', 'PythonPerlx')]:
    show(re.compile(pat).search(s))

# groups, lastindex and spans with alternation and nesting
p = re.compile(r'(?P<word>x?)(a)?(b(?:c(d)?))')
for s in ['xabcd', 'bcd', 'abd', '']:
    m = p.match(s)
    if m:
        print(m.span(), m.groups(), m.lastindex, m.span(3), m.start(4), m.end(4),
              m.groupdict(), m.regs if hasattr(m, 'regs') else 'noregs')
    else:
        print('no match')

# pos/endpos slicing
p = re.compile(r'\d+')
s = 'abc123def456'
print(p.search(s).span(), p.search(s, 4).span(), p.search(s, 4, 9).span(),
      p.search(s, 0, 3), p.match(s, 3).span())
show(p.search(s, -3))
print(re.compile(r'').search('abc', 2, 2).span())

# bytes patterns and bytes-like objects
pb = re.compile(rb'Pyt(on)')
show(pb.search(b'xxPythonxx'))
show(pb.search(bytearray(b'xxPythonxx')))
show(pb.search(memoryview(b'xxPythonxx')))
try:
    re.compile('x').search(b'x')
except TypeError as e:
    print('TypeError', e)
try:
    re.compile(b'x').search('x')
except TypeError as e:
    print('TypeError', e)

# flags: IGNORECASE, ASCII, UNICODE with unicode words and digits
for flags in [re.I, re.I | re.A, re.A, re.U, 0]:
    p = re.compile(r'\w+', flags)
    print(flags, p.match('é123 x').span() if p.match('é123 x') else None)
    p = re.compile(r'strasse', flags)
    print(flags, bool(p.match('STRASSE')), bool(p.match('straße')))
p = re.compile(r'\d+')
print(p.match('١٢٣45').span())  # arabic-indic digits are unicode digits

# finditer overlapping behavior and sub with a callable
print([m.span() for m in re.finditer(r'a+', 'aXaaXaaa')])
print([m.group() for m in re.finditer(r'(?=(\w+))', 'abcd')][:3])
def repl(m):
    return '<' + m.group(1).upper() + '>'
print(re.sub(r'(\w+)', repl, 'one two 三'))
print(re.sub(rb'\d', lambda m: b'#', b'a1b2', count=1))
print(re.subn(r'x+', '-', 'xxxxaXx'))

# empty matches, fullmatch, split
print([m.span() for m in re.finditer(r'x*', 'axbc')])
print(re.fullmatch(r'a.c', 'abc').span(), re.fullmatch(r'a.c', 'abc\n'))
print(re.split(r'\s+', 'a  b\tc\nd'), re.split(r'\s+', 'a  b\tc\nd', maxsplit=1))
print(re.split(r'(;)','a;b;;c'))

# scanners
sc = re.compile(r'\w+').scanner(' one two')
print(sc.search().span(), sc.match(), sc.search())
sc = re.compile(r'\w+').scanner('one two')
print(sc.match().span(), sc.search().span(), sc.search())
scb = re.compile(rb'\w+').scanner(bytearray(b'one two'))
print(scb.match().span(), scb.search().span(), scb.search())

# lookarounds
for pat in [r'(?<=a)b', r'(?<!a)b', r'a(?=b)', r'a(?!b)', r'(?<=a{2})b', r'\bthere\b']:
    for s in ['ab', 'xb', 'aab', 'there is', 'wherethere']:
        m = re.compile(pat).search(s)
        print(pat, s, m.span() if m else None)

# catastrophic-ish backtracking stays correct
print(re.compile(r'(x+x+)+y').search('xxxxxxxxxx'))
print(re.compile(r'(x+x+)+y').search('xxxxxxxxxxxxxxxxxxxxy').span())

# UCS2/UCS4 strings through the width dispatch
for s in ['\u0100\u0101 Python \u0102', '\U00010000Python\U0001ffff', 'é' * 40 + 'Perl']:
    show(re.compile('Python|Perl').search(s))
    print(re.compile(r'\w+').match(s).span())
print(re.compile('\u0100+').search('x\u0100\u0100y').span())
print(re.compile('\U00010000+').search('x\U00010000y').span())
`)
}

// TestDecodeFastpathsSameAsCPython covers the UTF-8 decoder's ASCII fast
// path (the word-at-a-time scan, including non-ASCII at every offset of a
// machine word), the encoding name shortcuts, the error handlers and
// bytes-like inputs.
func TestDecodeFastpathsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
# ASCII fast path at lengths around the machine word
for n in [0, 1, 7, 8, 9, 15, 16, 17, 63, 64, 100]:
    b = b'x' * n
    print(n, b.decode() == 'x' * n, len(b.decode('utf-8')))
# non-ASCII at every position of the first two words: error positions
for pos in range(17):
    b = b'x' * pos + b'\xc3\xa9' + b'y' * 20
    try:
        r = b.decode('ascii')
        print(pos, 'ok', len(r))
    except UnicodeDecodeError as e:
        print(pos, 'err', e.start, e.end, str(e)[:40])
# valid multibyte at every alignment
for pos in range(9):
    b = b'x' * pos + b'\xc3\xa9' + b'y' * 20
    print(pos, b.decode('utf-8') == 'x' * pos + 'é' + 'y' * 20)
# incomplete and invalid sequences with strict/ignore/replace/surrogateescape
for b in [b'\xc3', b'\xc3(', b'\x80abc', b'a\xffz', b'\xed\xa0\x80', b'\xf4\x90\x80\x80',
          b'abc\xe2\x82', b'\xc0\x80']:
    for err in ['strict', 'ignore', 'replace', 'surrogateescape', 'backslashreplace']:
        try:
            r = b.decode('utf-8', err)
            print(b, err, ascii(r))
        except UnicodeDecodeError as e:
            print(b, err, 'err', e.start, e.end, e.reason)
# encoding names and normalization
for enc in ['utf-8', 'utf8', 'utf_8', 'UTF-8', 'ascii', 'us-ascii', 'latin1',
            'latin-1', 'iso-8859-1', 'iso8859-1', 'utf-16', 'utf-32']:
    print(enc, b'a\xc3\xa9b'.decode(enc, 'replace'))
# bytes-like objects
print(bytearray(b'abc').decode())
print(str(memoryview(b'abc'), 'utf-8'), hasattr(memoryview, 'decode'))
print(b''.decode() is ''.encode() or b''.decode() == '', len(b''.decode()))
# positional and keyword arguments
print(b'x'.decode('utf-8', 'strict'), b'\xff'.decode(errors='replace'))
try:
    b'x'.decode('bogus-encoding')
except LookupError as e:
    print('LookupError', str(e))
try:
    b'x'.decode(1)
except TypeError as e:
    print('TypeError', e)
# str.decode does not exist; str input to codecs paths
try:
    codecs_decode = __import__('codecs').decode
    print(codecs_decode(b'abc'))
    codecs_decode('abc')
except TypeError as e:
    print('TypeError', e)
`)
}

// TestSplitStripFastpathsSameAsCPython covers the whitespace and separator
// splits (the single-allocation pieces), maxsplit, empty and ASCII/latin1/
// UCS2/UCS4 inputs, the strips and their object identity rules.
func TestSplitStripFastpathsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
for s in ['hello world', '  a  b  ', 'a', '', '   ', 'a b c d e f g h i j k l m n o',
          'xa0xb', 'é é é', '𝟙 2 𝟛']:
    print(ascii(s.split()), ascii(s.split(None, 1)), ascii(s.rsplit(None, 1)))
for s in ['a,b,,c', ',', ',,', '']:
    print(s.split(','), s.split(',', 0), s.split(',', 1), s.rsplit(',', 1))
print('a,b'.split(',', -1), 'a,b,c'.split(',', 5))
print('aaa'.split('a'), 'aaa'.split('aa'))
# maxsplit as non-int and negative
print('a b c'.split(None, -5), 'a b c'.split(None, True))
try:
    'a'.split(1)
except TypeError as e:
    print('TypeError', e)
try:
    'a'.split('')
except ValueError as e:
    print('ValueError', e)
# whitespace definitions across kinds
print('a\x0bb\x1cc\x1ed\x85e'.split())
print('\u2003x\u2003'.split(), ascii('\u2003x\u2003'.split()))
# strips: identity of the unchanged exact str, and content otherwise
s = 'hello'
print(s.strip() is s, s.lstrip() is s, s.rstrip() is s)
e = ''
print(e.strip() is e)
for x in ['  a  ', '\t\r\nx\r\n\t', 'aa', '  ', 'éxé']:
    print(ascii(x.strip()), ascii(x.lstrip()), ascii(x.rstrip()))
print('xyxyhixyxy'.strip('xy'), 'xyxyhixyxy'.lstrip('xy'), 'xyxyhixyxy'.rstrip('xy'))
print('\x00 x \x00'.strip('\x00').strip())
class S(str): pass
sub = S('hello')
print(type(sub.strip()).__name__, sub.strip() == 'hello')
print(type(S(' x ').strip()).__name__)
# bytes split/strip parity
print(b'a  b'.split(), b'a,b,,c'.split(b','), b'  x  '.strip(), b'abbaa'.strip(b'ab'))
print(bytearray(b'a b').split(), b''.split(), b''.split(b','))
`)
}

// TestReprIntFastpathSameAsCPython covers the direct-to-writer formatting
// of exact ints in the repr/str of containers: small and large ints,
// negatives, bools (a subclass, not an exact int), int subclasses with
// overridden repr, nested containers and the decimal digit limit.
func TestReprIntFastpathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
print(repr([1, 2, 3, 4, 5, 6, 7, 8, 9, 10]))
print(repr([-1, 0, 12345678901234567890, -98765432109876543210]))
print(repr([True, False, None]))
print(repr((1, [2, (3,)], {4: 5})))
print(repr({1: 'a', 2: [3]}))
print(str([10, 20]), str((30,)))
class I(int):
    def __repr__(self):
        return 'I!'
class J(int):
    pass
print(repr([I(5)]), repr([J(6)]))
print(repr(10**100), repr(-(10**100)))
print(repr([10**30 + 7, -(10**30 + 7)]))
import sys
print(sys.get_int_max_str_digits())
try:
    sys.set_int_max_str_digits(640)
    for v in 10**700, [10**700]:
        try:
            repr(v)
        except ValueError as e:
            print('ValueError', str(e)[:60])
    print(repr([10**639]), len(repr(-10**639)))
finally:
    sys.set_int_max_str_digits(4300)
# f-strings and format use the same writer paths
print(f'{[1, 2, 3]} and {(4, 5)}')
print('{}|{}'.format([6], (7,)))
print('%r' % ((8, 9),))
`)
}

// TestSreDeepBacktrackingSameAsCPython drives the data stack of the engine
// deep (thousands of nested contexts and saved marks), shrinks it and
// grows it again inside one match and across the matches of one state
// (sub, findall and scanners reset the state between matches), and uses the
// same pattern again from inside a sub callback, which has its own state.
func TestSreDeepBacktrackingSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import re

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, 'EXC', type(e).__name__, e)
    else:
        print(label, r)

def m2(m):
    return None if m is None else (m.span(), m.groups(), m.lastindex)

n = 600
subjects = {
    'ab': 'ab' * n + 'c',
    'abx': 'ab' * n + 'x' + 'ab' * 50 + 'c',
    'a': 'a' * n,
    'nest': '(' * 200 + ')' * 200,
    'words': ' '.join(['w%d' % i for i in range(150)]),
}
pats = [
    r'(?:a|b)*c', r'(a|b)*c', r'((a)|(b))*c', r'(?:ab)*c', r'(ab)*?c', r'(?:a|b)*?c',
    r'(?:a|b)*+c', r'(?>(?:a|b)*)c', r'(?:a|b)*+b', r'a*a', r'a*?$', r'(a*)*$', r'(a+)+$',
    r'(?:a|b)+x(?:a|b)+c', r'(a)(b)?(?:a|b)*c', r'(?=(a|b)+c)\w', r'(?<=ab)(?:ab)*c',
    r'(\w+) (?:(\w+) ?)+', r'(?:\(+\)+)+', r'(?:w(\d+) )+', r'(w\d+)(?: (w\d+))*',
    r'(?:(?:a|b){2}){5,}c', r'(?:a{1,3}b?){100,}', r'(a|ab)(c|bcd)?(d*)',
]
for pat in pats:
    p = re.compile(pat)
    for name, s in subjects.items():
        show('%s %s search' % (pat, name), lambda: m2(p.search(s)))
        show('%s %s match' % (pat, name), lambda: m2(p.match(s)))
        show('%s %s fullmatch' % (pat, name), lambda: m2(p.fullmatch(s)))
        show('%s %s findall' % (pat, name), lambda: len(p.findall(s)))
        show('%s %s sub' % (pat, name), lambda: len(p.sub('x', s)))
        show('%s %s split' % (pat, name), lambda: len(p.split(s)))
        show('%s %s spans' % (pat, name), lambda: [m.span() for m in p.finditer(s)][:5])

# the same state across matches: scanner interleaving search and match
p = re.compile(r'(a|b)*?c|(?:a|b)+')
sc = p.scanner('ab' * 500 + 'c' + 'ab' * 300 + 'x' + 'ab' * 10)
res = []
while True:
    m = sc.search()
    if m is None:
        break
    res.append(m.span())
print(res)

# the same pattern used again inside a sub callback (a state per call)
inner = re.compile(r'(a|b)+?c')
outer = re.compile(r'(?:a|b)+c')
def cb(m):
    mm = inner.search(m.group(0))
    return '<%d,%s>' % (len(m.group(0)), mm.span() if mm else None) + str(len(inner.findall(m.group(0))))
print(outer.sub(cb, ('ab' * 200 + 'c ') * 20))
rec = re.compile(r'(?:a|b)+c')
def cb2(m):
    return str(len(rec.sub(lambda k: 'k', m.group(0) * 2)))
print(rec.sub(cb2, ('ab' * 100 + 'c ') * 5))
`)
}

// TestReprIntWriterDigitLimitSameAsCPython checks that the ints that
// repr/str of a container format straight into the writer obey
// sys.set_int_max_str_digits as the ints that repr() formats alone do, at the
// limit and one digit past it, and without a limit.
func TestReprIntWriterDigitLimitSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def show(label, f):
    try:
        r = f()
    except ValueError as e:
        print(label, 'ValueError', e)
    else:
        print(label, len(r), r[:12], r[-12:])

old = sys.get_int_max_str_digits()
try:
    for limit in (640, 0):
        sys.set_int_max_str_digits(limit)
        for digits in (639, 640, 641, 700):
            big = 10 ** (digits - 1)
            for label, f in [('repr', repr), ('str', str)]:
                show('%d %d %s alone' % (limit, digits, label), lambda: f(big))
                show('%d %d %s list' % (limit, digits, label), lambda: f([1, big, -big]))
                show('%d %d %s tuple' % (limit, digits, label), lambda: f((big,)))
                show('%d %d %s dict' % (limit, digits, label), lambda: f({big: -big}))
            show('%d %d fstring' % (limit, digits), lambda: f'{[big]}')
            show('%d %d format' % (limit, digits), lambda: '{}'.format((-big,)))
            show('%d %d percent' % (limit, digits), lambda: '%r|%s' % ([big], (big,)))
            show('%d %d set' % (limit, digits), lambda: repr({big}))
finally:
    sys.set_int_max_str_digits(old)
`)
}

// TestDecodeAlignmentSameAsCPython decodes slices of one buffer at every
// offset modulo a machine word, for every length up to a few words and with
// the one non-ASCII byte (or none) at every position, through the codecs
// that scan a word at a time (the max-char scan of latin-1 and the ASCII
// scan of utf-8 and ascii) and through str.split, whose pieces come from
// the same latin-1 constructor.
func TestDecodeAlignmentSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib

def digest(parts):
    return hashlib.sha256('\x00'.join(parts).encode('utf-8', 'surrogatepass')).hexdigest()[:16]

for kind, odd in (('latin1', b'\xe9'), ('utf8-2', b'\xc3\xa9'), ('invalid', b'\xff'), ('hi', b'\x80')):
    out = []
    n = 0
    for off in range(9):
        for length in range(0, 42):
            for pos in range(-1, length):
                body = bytearray(b'a b' * (length // 3 + 1))[:length]
                if pos >= 0:
                    body[pos:pos + len(odd)] = odd
                    body = body[:length]
                raw = b'#' * off + bytes(body) + b'#' * 3
                view = memoryview(raw)[off:off + length]
                for codec, err in (('latin-1', 'strict'), ('utf-8', 'replace'), ('ascii', 'replace'),
                                   ('utf-8', 'surrogateescape'), ('utf-8', 'backslashreplace')):
                    s = str(view, codec, err)
                    out.append(ascii(s) + str(s.isascii()) + str(max(s, default='')))
                    if codec == 'latin-1':
                        out.append(ascii(s.split()) + ascii(s.split(' ', 2)))
                    n += 1
    print(kind, n, digest(out))
`)
}

// TestSreFinditerBufferExportSameAsCPython checks that a bytearray cannot be
// resized while a finditer() iterator over it is held by a local, a loop or
// a variable that is read again, and can be once the iterator is exhausted
// (test_re's test_keep_buffer, and the same through a for loop).
func TestSreFinditerBufferExportSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import re, gc

b = bytearray(b'x')
it = re.finditer(b'a', b)
try:
    b.extend(b'x' * 400)
except BufferError as e:
    print('BufferError', e)
print(list(it))
del it
gc.collect()
b.extend(b'x' * 400)
print(len(b))

def loop():
    b = bytearray(b'xaxa')
    out = []
    for m in re.finditer(b'a', b):
        try:
            b.extend(b'y' * 400)
            out.append('resized')
        except BufferError:
            out.append('BufferError')
    b.extend(b'y' * 400)
    return out, len(b)
print(loop())

def kept():
    b = bytearray(b'xaxa')
    it = re.finditer(b'a', b)
    next(it)
    try:
        b.extend(b'y' * 400)
        r = 'resized'
    except BufferError:
        r = 'BufferError'
    rest = list(it)
    b.extend(b'y' * 400)
    return r, len(rest), len(b)
print(kept())

def mapped():
    b = bytearray(b'xaxa')
    ms = list(re.finditer(b'a', b))   # exhausted: no export
    b.extend(b'y' * 400)
    return len(ms), len(b)
print(mapped())

def pattern_calls():
    b = bytearray(b'xaxa')
    p = re.compile(b'a')
    p.search(b); p.findall(b); p.sub(b'-', b); p.split(b)
    b.extend(b'y' * 400)
    return len(b)
print(pattern_calls())
`)
}
