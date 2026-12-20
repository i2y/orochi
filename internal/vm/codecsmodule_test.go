package vm

import (
	"strconv"
	"testing"
)

// newCodecsInterp is newCodecsTestInterp with the _codecs module in
// sys.modules, so that "import _codecs" finds it: the start-up does not
// install importlib yet (pylifecycle.go), which would find it in the
// inittab.
func newCodecsInterp(t *testing.T) *codecsInterp {
	t.Helper()
	ci := newCodecsTestInterp(t)
	var mod Value
	if p := codecsCatchPanic(func() { mod = PyInit__codecs(ci.ts) }); p != "" {
		t.Fatalf("PyInit__codecs: %s", p)
	}
	mustOK(t, ci.ts, mod)
	if PyObject_SetItem(ci.ts, _PyImport_GetModules(ci.ts.interp), PyUnicode_FromString("_codecs"), mod) < 0 {
		t.Fatalf("sys.modules['_codecs'] = ...: %s", formatExceptionForPanic(ci.ts))
	}
	return ci
}

// checkCodecsProgram runs src in a new codecsInterp with the _codecs
// module and with CPython, and reports the differences of their output.
func checkCodecsProgram(t *testing.T, src string) {
	t.Helper()
	checkCodecsProgramIn(t, newCodecsInterp(t), src)
}

// checkCodecsProgram315 is checkCodecsProgram against CPython 3.15, for
// the codec registry that 3.15 changed: the names it passes to the search
// functions, and _codecs._normalize_encoding.
func checkCodecsProgram315(t *testing.T, src string) {
	t.Helper()
	checkCodecsProgramIn315(t, newCodecsInterp(t), src)
}

// codecsPrelude is the start of the programs of the tests: show prints
// what a call returns or the exception it raises, with the attributes of
// a UnicodeError; HANDLERS are the error handlers the codecs are run with:
// NULL (None), an empty name, the built-in ones, two written in Python
// and an unknown one.
const codecsPrelude = `import _codecs

def show(f, *a, **k):
    try:
        r = f(*a, **k)
    except Exception as e:
        print('  ', type(e).__name__, ascii(str(e)))
        if isinstance(e, UnicodeError):
            print('    ', e.encoding, ascii(e.object), e.start, e.end, ascii(e.reason))
        n = getattr(e, '__notes__', None)
        if n:
            print('    notes', n)
    else:
        print('  ', ascii(r))

def handler(exc):
    return ('<%d:%d>' % (exc.start, exc.end), exc.end)

def bytes_handler(exc):
    return (b'<B>', exc.end)

_codecs.register_error('test.handler', handler)
_codecs.register_error('test.bytes', bytes_handler)
HANDLERS = [None, '', 'strict', 'ignore', 'replace', 'backslashreplace', 'xmlcharrefreplace',
            'namereplace', 'surrogateescape', 'surrogatepass', 'test.handler', 'test.bytes',
            'test.unknown']
`

// TestCodecsModuleEncoders compares the encoders of _codecs with every
// error handler: lone and paired surrogates, every code unit size, the
// byte orders of UTF-16 and UTF-32 and the characters that the escape
// codecs and UTF-7 treat apart.
func TestCodecsModuleEncoders(t *testing.T) {
	checkCodecsProgram(t, codecsPrelude+`
STRS = ['', 'abc', 'a\xe9b', '\xff\u0100', 'a\u20acb', 'a\U0001f600b', 'a\ud800b', 'a\udc80b',
        '\udcff\udc80', '\ud800\udc00', '\ud83d\ude00', 'x\x00\x7f\x80\xff\u0100\uffff\U00010000\U0010ffff',
        '+-/\\~\t\n\r !', 'a+b', '+', 'a+\u20ac+-b', '\u1234\u5678\U00012345', '\x01\x1f\x7f\x9f\xa0',
        '\ud800', 'a\udfff', '\udbff\udfff\udc00\ud800', 'A\u0300\u2028', '\ue000\U000e0001\U0010fffd']
ENCODERS = [
    ('utf_7_encode', ()), ('utf_8_encode', ()), ('utf_16_encode', ()), ('utf_16_encode', (1,)),
    ('utf_16_encode', (-1,)), ('utf_16_encode', (2,)), ('utf_16_le_encode', ()), ('utf_16_be_encode', ()),
    ('utf_32_encode', ()), ('utf_32_encode', (1,)), ('utf_32_encode', (-1,)), ('utf_32_le_encode', ()),
    ('utf_32_be_encode', ()), ('unicode_escape_encode', ()), ('raw_unicode_escape_encode', ()),
    ('latin_1_encode', ()), ('ascii_encode', ()), ('charmap_encode', (None,)),
]
for name, extra in ENCODERS:
    f = getattr(_codecs, name)
    for s in STRS:
        for h in HANDLERS:
            print(name, extra, ascii(s), h)
            show(f, s, h, *extra)
    print(name, 'no errors')
    show(f, 'a\xe9\u20ac')
`)
}

// TestCodecsModuleDecoders compares the decoders of _codecs with every
// error handler, with final true and false: truncated and invalid
// sequences, BOMs, odd lengths, encoded surrogates, out of range code
// points and the escapes that the escape codecs and UTF-7 decode.
func TestCodecsModuleDecoders(t *testing.T) {
	checkCodecsProgram(t, codecsPrelude+`
DATAS = [b'', b'abc', b'\xff', b'a\xffb', b'\xc3\xa9', b'\xc3', b'a\xe2\x82', b'\xe2\x82\xac',
         b'\xf0\x9f\x98\x80', b'\xf0\x9f\x98', b'\xf0\x9f', b'\xed\xa0\x80', b'\xed\xb2\x80',
         b'\xed\xa0\xbd\xed\xb8\x80', b'\x80abc', b'\xc0\xaf', b'\xe0\x80\xaf', b'\xf4\x90\x80\x80',
         b'\xf8\x88\x80\x80\x80', b'\xc3\xa9\xff\xc3', b'a\xf1\x80\x80',
         b'+AGEAYgBj-', b'+2D3eAA-', b'+2D3eAA', b'+2D0-', b'+3gA-', b'+', b'+-', b'+AGE', b'+AG', b'+A',
         b'a+Zm9v', b'+/v8-', b'+/v8', b'+\xff', b'\x80', b'+AGE-+AGI', b'+AGEx', b'a+-b+', b'+AGE.',
         b'\xff\xfe', b'\xfe\xff', b'\xff\xfea\x00', b'\xfe\xff\x00a', b'a\x00b', b'a', b'a\x00b\x00c',
         b'\x00\xd8', b'\x00\xdc', b'\x00\xd8\x00\xdc', b'\x3d\xd8\x00\xde', b'\x00\xd8a\x00', b'\xd8\x00\xdc\x00',
         b'\xd8\x3d\xde\x00', b'\x3d\xd8', b'\x3d\xd8\x00', b'a\x00\x00\xdc\x00',
         b'\xff\xfe\x00\x00a\x00\x00\x00', b'\x00\x00\xfe\xff\x00\x00\x00a', b'a\x00\x00\x00', b'\x00\x00\x11\x00',
         b'\x00\x00\x00\x11', b'\x00\xd8\x00\x00', b'\x00\x00\xd8\x00', b'a\x00\x00', b'\x00\x00\x00a\x00',
         b'\xff\xfe\x00\x00', b'\x00\x00\xfe\xff', b'\xff\xfe\x00',
         b'\\x41\\u20ac\\U0001f600\\N{DIGIT ONE}', b'\\', b'\\x4', b'\\x4g', b'\\xg', b'\\u12', b'\\u12x4',
         b'\\U0011ffff', b'\\U0001f60', b'\\N{', b'\\N', b'\\N{FOO}', b'\\N{DIGIT ONE', b'\\N{}', b'\\N{digit one}',
         b'\\101\\0\\12', b'a\\\nb', b'\\u20ac\\U0001F600', b'\xe9\\u00e9', b'\\\\\\t\\n\\r\\"\\\'\\a\\b\\f\\v',
         b'\\uD800\\uDC00', b'\\ud83d', b'\\N{LATIN SMALL LETTER E WITH ACUTE}x', b'\\N{CJK UNIFIED IDEOGRAPH-4E00}']
DECODERS = [('utf_7_decode', True), ('utf_8_decode', True), ('utf_16_decode', True),
            ('utf_16_le_decode', True), ('utf_16_be_decode', True), ('utf_32_decode', True),
            ('utf_32_le_decode', True), ('utf_32_be_decode', True), ('unicode_escape_decode', True),
            ('raw_unicode_escape_decode', True), ('latin_1_decode', False), ('ascii_decode', False)]
for name, stateful in DECODERS:
    f = getattr(_codecs, name)
    for d in DATAS:
        for h in HANDLERS:
            if stateful:
                for final in (False, True):
                    print(name, ascii(d), h, final)
                    show(f, d, h, final)
            else:
                print(name, ascii(d), h)
                show(f, d, h)
    print(name, 'defaults')
    show(f, b'a\xc3\xa9\\x41+-')
for name in ('utf_16_ex_decode', 'utf_32_ex_decode'):
    f = getattr(_codecs, name)
    for d in DATAS[:70]:
        for bo in (0, 1, -1, 2):
            for final in (False, True):
                print(name, ascii(d), bo, final)
                show(f, d, 'replace', bo, final)
    show(f, b'')
`)
}

// TestCodecsModuleStateful feeds the stateful decoders their input a byte
// at a time, as the incremental decoders do, checking what each call
// consumes.
func TestCodecsModuleStateful(t *testing.T) {
	checkCodecsProgram(t, codecsPrelude+`
def feed(name, data, errors, *extra):
    f = getattr(_codecs, name)
    buf = b''
    out = []
    for i in range(len(data)):
        buf += data[i:i+1]
        try:
            r = f(buf, errors, *extra, False)
        except UnicodeError as e:
            out.append('E%d:%d' % (e.start, e.end))
            buf = b''
            continue
        out.append(r[0])
        buf = buf[r[1]:]
    try:
        r = f(buf, errors, *extra, True)
        out.append(r[0])
    except UnicodeError as e:
        out.append('E%d:%d' % (e.start, e.end))
    print(name, ascii(data), errors, ascii(out), ascii(buf))

TEXT = 'a\xe9\u20ac\U0001f600+-\\x41\ud800'
for name, enc in [('utf_7_decode', 'utf_7_encode'), ('utf_8_decode', 'utf_8_encode'),
                  ('utf_16_le_decode', 'utf_16_le_encode'), ('utf_16_be_decode', 'utf_16_be_encode'),
                  ('utf_16_decode', 'utf_16_encode'), ('utf_32_decode', 'utf_32_encode'),
                  ('utf_32_le_decode', 'utf_32_le_encode'), ('utf_32_be_decode', 'utf_32_be_encode'),
                  ('unicode_escape_decode', 'unicode_escape_encode'),
                  ('raw_unicode_escape_decode', 'raw_unicode_escape_encode')]:
    data = getattr(_codecs, enc)(TEXT, 'surrogatepass')[0]
    for errors in ('strict', 'replace', 'surrogatepass', 'surrogateescape'):
        feed(name, data, errors)
        feed(name, data + b'\xff', errors)
        feed(name, data[:-1], errors)
def prefixes(f, d, bo):
    out = []
    for i in range(len(d) + 1):
        try:
            out.append(f(d[:i], 'strict', bo, False))
        except UnicodeDecodeError as e:
            out.append('%s %d %d %s' % (e.encoding, e.start, e.end, e.reason))
    return out
for d in [b'\xff\xfea\x00\x00\xd8\x00\xdc', b'\xfe\xff\x00a\xd8\x00\xdc\x00\x00']:
    for bo in (0, 1, -1):
        print('utf_16_ex_decode', ascii(d), bo, prefixes(_codecs.utf_16_ex_decode, d, bo))
for d in [b'\xff\xfe\x00\x00a\x00\x00\x00', b'\x00\x00\xfe\xff\x00\x00\x00a']:
    for bo in (0, 1, -1):
        print('utf_32_ex_decode', ascii(d), bo, prefixes(_codecs.utf_32_ex_decode, d, bo))
`)
}

// TestCodecsModuleEscapes compares escape_encode, escape_decode and
// readbuffer_encode, and the DeprecationWarnings of the escape decoders
// for invalid escapes (shown once each on the standard error, as the
// default filter of __main__ shows them).
func TestCodecsModuleEscapes(t *testing.T) {
	checkCodecsProgram(t, codecsPrelude+`
for d in [b'', b'abc', b"'\\\t\n\r\"", b'\x00\x1f\x7f\x80\xff', bytes(range(256))]:
    show(_codecs.escape_encode, d)
    show(_codecs.escape_encode, d, None)
    show(_codecs.escape_encode, d, 'strict')
for d in [b'', b'abc', b'\\x41\\n\\t\\\\', b'\\', b'a\\', b'\\x', b'\\x4', b'\\x4g', b'\\xgg', b'\\101\\0\\7',
          b'a\\\nb', b'\\a\\b\\f\\v\\"\\\'', '\\x41\xe9', 'abc', '\\', b'\\x41\\x4']:
    for h in [None, '', 'strict', 'ignore', 'replace', 'test.unknown', 'test.handler']:
        print('escape_decode', ascii(d), h)
        show(_codecs.escape_decode, d, h)
for d in [b'', b'abc', 'abc', '\xe9\U0001f600']:
    show(_codecs.readbuffer_encode, d)
    show(_codecs.readbuffer_encode, d, 'strict')
print('warnings')
show(_codecs.escape_decode, b'\\q\\777\\8')
show(_codecs.escape_decode, b'\\400')
show(_codecs.unicode_escape_decode, b'\\q\\777\\8')
show(_codecs.unicode_escape_decode, b'\\400\\q')
show(_codecs.unicode_escape_decode, b'\\z', 'strict', False)
show(_codecs.raw_unicode_escape_decode, b'\\q\\777')
show(_codecs.unicode_escape_decode, '\\x41\xe9\\u20ac')
show(_codecs.raw_unicode_escape_decode, '\\u20ac\xe9')
`)
}

// TestCodecsModuleCharmap compares charmap_build (EncodingMap and dict
// results), charmap_encode and charmap_decode with every kind of mapping
// and their errors.
func TestCodecsModuleCharmap(t *testing.T) {
	checkCodecsProgram(t, codecsPrelude+`
cp = ''.join(chr(i) for i in range(128)) + '\u20ac\ufffe\u201a\u0192\u201e\u2026\u2020\u2021' + \
     ''.join(chr(i) for i in range(0x88, 0x100))
emap = _codecs.charmap_build(cp)
print(type(emap).__name__, type(emap).__module__, type(emap).__qualname__, emap.size(), emap.size.__doc__)
print(type(emap).__doc__, type(emap).__base__, type(emap).__basicsize__, type(emap).__itemsize__)
show(type(emap))
show(lambda: type(emap).__new__(type(emap)))
show(lambda: emap.x)
show(emap.size, 1)
for table in ['', 'a', '\x00', '\x00a', '\x00' + 'b' * 300, ''.join(chr(i) for i in range(256)),
              ''.join(chr(0x100 * i) for i in range(256)), '\x00\U00010000', '\x00\ufffe\ufffe',
              ''.join(chr(i) for i in range(255, -1, -1)), '\x00' + ''.join(chr(0x4000 + 17 * i) for i in range(255))]:
    try:
        m = _codecs.charmap_build(table)
    except Exception as e:
        print(ascii(table[:3]), type(e).__name__, e)
        continue
    if isinstance(m, dict):
        print('dict', len(m), sorted(m.items())[:5])
    else:
        print(type(m).__name__, m.size())
show(_codecs.charmap_build, b'abc')
show(_codecs.charmap_build)

dmap = {ord('a'): ord('A'), ord('b'): b'BB', ord('c'): None, ord('d'): b'', 0x20ac: 0x80,
        ord('?'): ord('?'), 0x1f600: b'\xf0'}
MAPS = [None, emap, dmap, {}, {ord('a'): 'x'}, {ord('a'): 256}, {ord('a'): -1}, {ord('a'): 1.5},
        {ord('a'): b'xyz' * 100}, [ord('A')] * 200, 'abc']
STRS = ['', 'abc', 'a\u20acb', 'a\xe9b', 'a\U0001f600b', 'a\ud800b', 'abcd?', '\x81\x9d', 'a' * 50 + '\u20ac' * 3]
for i, m in enumerate(MAPS):
    for s in STRS:
        for h in HANDLERS:
            print('charmap_encode', i, ascii(s), h)
            show(_codecs.charmap_encode, s, h, m)

decode_tables = [None, cp, cp[:10], 'ab\ufffec', '\U0001f600\x00', {}, {ord('a'): 'X', ord('b'): None, ord('c'): 0x20ac,
                 ord('d'): 'long', ord('e'): '', ord('f'): 0x10ffff, ord('g'): '\U0001f600'},
                 {ord('a'): 0x110000}, {ord('a'): -1}, {ord('a'): b'x'}, {ord('a'): 1.5}, {ord('a'): 0xfffe},
                 [0x41, None, 'xy'] * 50, 5]
DATAS = [b'', b'abc', b'\x80\x81\x82', b'abcdefgh', b'\xff\x00', b'a\x80', bytes(range(256))]
for i, m in enumerate(decode_tables):
    for d in DATAS:
        for h in HANDLERS:
            print('charmap_decode', i, ascii(d), h)
            show(_codecs.charmap_decode, d, h, m)
show(_codecs.charmap_decode, b'abc')
show(_codecs.charmap_decode, b'abc', None)
show(_codecs.charmap_encode, 'abc')
`)
}

// TestCodecsModuleRegistry compares the codec registry: the names search
// functions get (normalization), the cache, unregister, what a search
// function may return, encode and decode through the registry with their
// keyword arguments, and the notes on the exceptions of codecs. It runs
// against CPython 3.15, whose normalizestring only lowercases the name and
// turns spaces into hyphens.
func TestCodecsModuleRegistry(t *testing.T) {
	checkCodecsProgram315(t, codecsPrelude+`
def enc(s, errors='strict'):
    print('    enc', ascii(s), errors)
    if not isinstance(s, str):
        raise TypeError('enc takes str, not ' + type(s).__name__)
    return (s.upper().encode('ascii', errors), len(s))
def dec(b, errors='strict'):
    if type(b).__name__ == 'memoryview':
        # PyUnicode_Decode passes the codec a memoryview (orochi: bytes,
        # until memoryview exists)
        b = bytes(b)
    print('    dec', ascii(b), errors)
    if not isinstance(b, bytes):
        raise TypeError('dec takes bytes, not ' + type(b).__name__)
    return (str(b, 'latin-1').lower(), len(b))
def bad(s, errors='strict'):
    return 'not a tuple'
def bad2(s, errors='strict'):
    return ('x',)
def raises(s, errors='strict'):
    raise ValueError('codec says no')
def tobytes(s, errors='strict'):
    return (b'x', 1)
def tostr(s, errors='strict'):
    return ('x', 1)
class Info(tuple):
    pass
def search(name):
    print('  search', ascii(name))
    if name == 'orochi_test':
        return (enc, dec, None, None)
    if name == 'orochi_bad':
        return (bad, bad2, None, None)
    if name == 'orochi_raises':
        return (raises, raises, None, None)
    if name == 'orochi_types':
        return (tobytes, tostr, None, None)
    if name == 'orochi_swapped':
        return (tostr, tobytes, None, None)
    if name == 'orochi_info':
        i = Info((enc, dec, None, None))
        i._is_text_encoding = False
        return i
    if name == 'orochi_info_text':
        i = Info((enc, dec, None, None))
        i._is_text_encoding = True
        return i
    if name == 'orochi_3':
        return (enc, dec, None)
    if name == 'orochi_str':
        return 'abcd'
    if name == 'orochi_list':
        return [enc, dec, None, None]
    if name == 'orochi_raise':
        raise KeyError('search raised')
    return None

def showlookup(n):
    try:
        r = _codecs.lookup(n)
    except Exception as e:
        print('  ', type(e).__name__, ascii(str(e)))
        n = getattr(e, '__notes__', None)
        if n:
            print('    notes', n)
    else:
        print('  ', type(r).__name__, len(r), [getattr(x, '__name__', x) for x in r],
              getattr(r, '_is_text_encoding', '-'))

show(_codecs.register, 5)
show(_codecs.register, search)
show(_codecs.register, search)
for n in ['orochi_test', 'OROCHI_TEST', 'Orochi-Test', 'orochi test', 'orochi.test', ' orochi_test ',
          'orochi__test', 'orochi\xe9', 'orochi_3', 'orochi_str', 'orochi_list', 'orochi_raise',
          'unknown_codec_xyz', '', '-', 'a b-c.d', 'UTF8-orochi', 'orochi\x00x', 'orochi\udc80',
          'orochi_info', 'orochi_info_text']:
    print('lookup', ascii(n))
    showlookup(n)
    print('again')
    show(lambda n: _codecs.lookup(n) is _codecs.lookup(n), n)
show(_codecs.lookup, 5)
show(_codecs.lookup)
for obj, name in [('abc', 'orochi_test'), ('a\xe9', 'orochi_test'), (b'ABC', 'orochi_test'),
                  ('x', 'orochi_bad'), ('x', 'orochi_raises'), ('x', 'orochi_types'),
                  ('x', 'orochi_swapped'), ('x', 'orochi_info'), ('x', 'orochi_info_text'),
                  ('x', 'unknown_codec_xyz'), (5, 'orochi_test')]:
    for h in [None, 'strict', 'ignore', '']:
        print('encode', ascii(obj), name, h)
        if h is None:
            show(_codecs.encode, obj, name)
        else:
            show(_codecs.encode, obj, name, h)
        print('decode', ascii(obj), name, h)
        if h is None:
            show(_codecs.decode, obj, name)
        else:
            show(_codecs.decode, obj, name, h)
show(_codecs.encode, obj='abc', encoding='orochi_test', errors='ignore')
show(_codecs.decode, b'ABC', errors='ignore', encoding='orochi_test')
show(_codecs.encode, 'abc', encoding=None)
show(_codecs.encode, 'abc', 'orochi_test', None)
show(_codecs.encode, 'abc', 'orochi_test', errors=5)
show(_codecs.encode, 'abc', 'orochi_test', 'strict', 4)
show(_codecs.encode, 'abc', 'orochi_test', foo=1)
show(_codecs.encode, 'abc', 'orochi_test', encodin=1)
show(_codecs.encode, 'abc', 'orochi_test', encoding='x')
show(_codecs.encode)
show(_codecs.decode, encoding='x')
show(_codecs.encode, 'abc', 'ascii\x00')
show(_codecs.decode, b'abc', 'orochi_test', 'str\x00ict')
print('str methods')
show(str.encode, 'abc', 'orochi_test')
show(str.encode, 'abc', 'orochi_types')
show(str.encode, 'abc', 'orochi_swapped')
show(str.encode, 'abc', 'orochi_info')
show(str.encode, 'abc', 'orochi_info_text')
show(str.encode, 'abc', 'orochi_raises')
show(str, b'ABC', 'orochi_test')
show(str, b'ABC', 'orochi_types')
show(str, b'ABC', 'orochi_swapped')
show(str, b'ABC', 'orochi_info')
show(str, b'ABC', 'orochi_raises', 'strict')
print('unregister')
show(_codecs.unregister, 5)
show(_codecs.unregister, search)
show(_codecs.unregister, search)
showlookup('orochi_test')
show(_codecs.register, search)
showlookup('orochi_test')
`)
}

// TestCodecsModuleErrorHandlers compares the registry of error handlers,
// the built-in handlers called directly with exceptions of every kind,
// and the checks of what a handler returns (types, negative and out of
// range positions).
func TestCodecsModuleErrorHandlers(t *testing.T) {
	checkCodecsProgram(t, codecsPrelude+`
for n in ['strict', 'ignore', 'replace', 'xmlcharrefreplace', 'backslashreplace', 'namereplace',
          'surrogateescape', 'surrogatepass', 'test.handler']:
    h = _codecs.lookup_error(n)
    print(n, h.__name__ if hasattr(h, '__name__') else h, type(h).__name__, h is _codecs.lookup_error(n))
show(_codecs.lookup_error, 'unknown')
show(_codecs.lookup_error, '')
show(_codecs.lookup_error, 'str\x00ict')
show(_codecs.lookup_error, 5)
show(_codecs.register_error, 'test.x', 5)
show(_codecs.register_error, 5, handler)
show(_codecs.register_error, 'test.x')
show(_codecs._unregister_error, 'strict')
show(_codecs._unregister_error, 'surrogateescape')
show(_codecs._unregister_error, 'test.none')
_codecs.register_error('test.tmp', handler)
show(_codecs._unregister_error, 'test.tmp')
show(_codecs._unregister_error, 'test.tmp')
show(_codecs.lookup_error, 'test.tmp')
show(_codecs._unregister_error, 5)

EXCS = [UnicodeEncodeError('ascii', 'a\xe9\u20ac\U0001f600\ud800b', 1, 5, 'boom'),
        UnicodeEncodeError('utf-8', 'a\ud800\udc80\udfffb', 1, 4, 'surrogates not allowed'),
        UnicodeEncodeError('utf-16', 'a\ud800b', 1, 2, 'x'),
        UnicodeEncodeError('utf-32-be', 'a\ud800b', 1, 2, 'x'),
        UnicodeEncodeError('ascii', 'abc', 2, 1, 'empty'),
        UnicodeEncodeError('ascii', 'abc', 5, 9, 'past'),
        UnicodeEncodeError('ascii', 'a\x00\U000e0001', 0, 3, 'names'),
        UnicodeDecodeError('utf-8', b'a\xed\xa0\x80b', 1, 2, 'invalid'),
        UnicodeDecodeError('utf-8', b'a\xff\x80b', 1, 3, 'invalid'),
        UnicodeDecodeError('utf-16-le', b'\x00\xd8a', 0, 2, 'x'),
        UnicodeDecodeError('utf-16-be', b'\xd8\x00a', 0, 2, 'x'),
        UnicodeDecodeError('utf-32', b'\x00\xd8\x00\x00', 0, 4, 'x'),
        UnicodeDecodeError('ascii', b'ab', 1, 1, 'empty'),
        UnicodeDecodeError('ascii', b'\x7f\x80', 0, 2, 'x'),
        UnicodeTranslateError('a\xe9\ud800b', 1, 3, 'tr'),
        UnicodeTranslateError('ab', 2, 1, 'tr'),
        ValueError('not a unicode error'), 'not an exception']
for n in ['strict', 'ignore', 'replace', 'xmlcharrefreplace', 'backslashreplace', 'namereplace',
          'surrogateescape', 'surrogatepass']:
    h = _codecs.lookup_error(n)
    for e in EXCS:
        print(n, type(e).__name__, ascii(getattr(e, 'object', e)), getattr(e, 'start', None), getattr(e, 'end', None))
        show(h, e)
    show(h)

def desc(r):
    if isinstance(r, tuple):
        return ascii(tuple(getattr(v, '__name__', v) for v in r))
    return ascii(r)
def ret(value):
    def h(exc):
        if isinstance(value, tuple):
            return tuple(v(exc) if callable(v) else v for v in value)
        return value
    return h
def END(exc):
    return exc.end
def LEN(exc):
    return len(exc.object)
def PAST(exc):
    return len(exc.object) + 1
def BEFORE(exc):
    return -len(exc.object) - 1
# A handler that returns a position before the end of the error makes the
# codec run into the error again, forever: the positions are past it.
RESULTS = [('X', END), ('X', LEN), ('X', -1), ('X', PAST), ('X', BEFORE), ('X', 100), ('X', -100),
           ('X', 2**70), ('X', -2**70), ('X', '1'), ('X', 1.0), ('X', None), (b'X', END), (5, END), ('X',),
           ('X', 1, 2), ['X', 3], 'X', None, ('\xe9', END), ('\ud800', END), (b'\xff', END), ('', END),
           ('XX', END), ('\U0001f600' * 3, END)]
DTABLE = ''.join(map(chr, range(255))) + '\ufffe'
for i, r in enumerate(RESULTS):
    _codecs.register_error('test.ret%d' % i, ret(r))
    for name, s in [('ascii_encode', 'ab\xe9c'), ('latin_1_encode', 'ab\u20acc'), ('utf_8_encode', 'ab\ud800c'),
                    ('utf_16_le_encode', 'ab\ud800c'), ('utf_32_be_encode', 'ab\ud800c'),
                    ('charmap_encode', 'ab\u20acc'), ('utf_7_encode', 'ab\ud800c')]:
        print(name, desc(r))
        show(getattr(_codecs, name), s, 'test.ret%d' % i)
    for name, d in [('ascii_decode', b'ab\xffc'), ('utf_8_decode', b'ab\xffc'), ('utf_16_le_decode', b'a\x00\x00\xdcc\x00'),
                    ('utf_32_le_decode', b'a\x00\x00\x00\x00\xd8\x00\x00c\x00\x00\x00'), ('unicode_escape_decode', b'ab\\xzc'),
                    ('raw_unicode_escape_decode', b'ab\\u12zc'), ('charmap_decode', b'ab\xffc'), ('utf_7_decode', b'ab+\xffc')]:
        print(name, desc(r))
        if name == 'charmap_decode':
            show(getattr(_codecs, name), d, 'test.ret%d' % i, DTABLE)
        else:
            show(getattr(_codecs, name), d, 'test.ret%d' % i)

def swap(exc):
    if isinstance(exc, UnicodeDecodeError):
        exc.object = b'0123\xff56789'
    return ('!', exc.end)
_codecs.register_error('test.swap', swap)
show(_codecs.utf_8_decode, b'ab\xffc', 'test.swap', True)
show(_codecs.ascii_decode, b'ab\xffc', 'test.swap')
show(_codecs.utf_16_le_decode, b'a\x00\x00\xdcc\x00', 'test.swap', True)
show(_codecs.unicode_escape_decode, b'ab\\xzc', 'test.swap', True)
def raiser(exc):
    raise KeyError('from the handler')
_codecs.register_error('test.raiser', raiser)
show(_codecs.utf_8_decode, b'ab\xffc', 'test.raiser', True)
show(_codecs.ascii_encode, 'ab\xffc', 'test.raiser')
def again(exc):
    if exc.end < len(exc.object):
        return ('?', exc.end)
    return ('?', exc.end)
_codecs.register_error('test.again', again)
show(_codecs.ascii_encode, '\xe9' * 5, 'test.again')
show(_codecs.utf_8_decode, b'\xff' * 5, 'test.again')
`)
}

// TestCodecsModuleHandlerObject compares a decoding error handler that
// sets the object of the exception to what is not bytes.
func TestCodecsModuleHandlerObject(t *testing.T) {
	checkCodecsProgram(t, codecsPrelude+`
def setobj(exc):
    exc.object = 5
    return ('!', exc.end)
_codecs.register_error('test.setobj', setobj)
show(_codecs.utf_8_decode, b'ab\xffc', 'test.setobj', True)
show(_codecs.ascii_decode, b'ab\xffc', 'test.setobj')
show(_codecs.unicode_escape_decode, b'ab' + b'\\xzc', 'test.setobj', True)
`)
}

// TestCodecsModuleArguments compares the argument parsing of the codec
// functions: types, counts, NUL characters, the buffer protocol. It runs
// against CPython 3.15, whose _codecs has _normalize_encoding.
func TestCodecsModuleArguments(t *testing.T) {
	checkCodecsProgram315(t, codecsPrelude+`
NAMES = sorted(n for n in dir(_codecs) if not n.startswith('__'))
print(NAMES)
for n in NAMES:
    f = getattr(_codecs, n)
    print(n, type(f).__name__, f.__module__, f.__qualname__)
    print(' ', ascii(f.__doc__))
    print(' ', ascii(f.__text_signature__))
print(_codecs.__name__, _codecs.__doc__)
for n in NAMES:
    f = getattr(_codecs, n)
    if n in ('register', 'unregister', 'lookup', 'lookup_error', 'register_error', '_unregister_error',
             'encode', 'decode', 'charmap_build'):
        continue
    print(n)
    show(f)
    show(f, 5)
    show(f, 'abc', 5)
    show(f, b'abc', 5)
    show(f, 'abc', 'str\x00ict')
    show(f, 'a\udc80')
    show(f, 'a\udc80', 'strict')
    show(f, b'abc', None, 1, 2, 3, 4)
    show(f, 'abc', None, x=1)
    show(f, b'abc', 'strict', 'x')
    show(f, b'abc', 'strict', [])
    show(f, b'abc', 'strict', 2**40)
    show(f, b'abc', 'strict', 1.5)
    show(f, b'abc', 'strict', True)
`)
}

// TestCodecsModuleEncodings imports the encodings package (Lib/encodings
// of CPython 3.14.6) through importlib, as _PyCodec_InitRegistry does at
// start-up, and compares the codecs that it registers: the text codecs of
// Python modules (charmap tables, cp*, iso8859_*, mac_*, utf_8_sig,
// punycode, ...), the aliases and the non-text codec rot13, with str
// methods and the codecs module. orochi: left out are the codecs whose
// modules import C modules that orochi does not have yet: the CJK codecs
// (_codecs_jp, ...), idna (unicodedata through stringprep), base64, hex,
// quopri and uu (binascii), zlib and bz2.
func TestCodecsModuleEncodings(t *testing.T) {
	lib := testLibDir()

	it := newImportTest(t, true)
	ts := it.ts
	// The codecs of encodings and the modules they import come from
	// CPython's sources.
	if _, errOut := it.run(t, "import sys\nsys.path[:] = ["+strconv.Quote(lib)+"]\n"); errOut != "" {
		t.Fatalf("sys.path: %s", errOut)
	}
	if ts.interp.codecs.initialized == 0 {
		var status PyStatus
		if p := impCatchPanic(func() { status = _PyCodec_InitRegistry(ts) }); p != "" {
			t.Fatalf("_PyCodec_InitRegistry: %s", p)
		}
		if _PyStatus_EXCEPTION(status) {
			it.flush()
			t.Fatalf("_PyCodec_InitRegistry: %s: %s\n%s", status.ErrMsg, formatExceptionForPanic(ts), it.stderr.String())
		}
	} else if _, errOut := it.run(t, "import encodings\n"); errOut != "" {
		// codecs_lazy_init made the codec state: what remains of
		// _PyCodec_InitRegistry is the import
		t.Fatalf("import encodings: %s", errOut)
	}
	wantOut, wantErr, _ := runCPythonFull(t, codecsEncodingsProgram)
	gotOut, gotErr := it.run(t, codecsEncodingsProgram)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// codecsEncodingsProgram is the program of TestCodecsModuleEncodings.
const codecsEncodingsProgram = `import codecs
def show(f, *a, **k):
    try:
        r = f(*a, **k)
    except Exception as e:
        print('  ', type(e).__name__, ascii(str(e)))
        if hasattr(e, 'encoding'):
            print('    ', e.encoding, ascii(e.object), e.start, e.end, ascii(e.reason))
        n = getattr(e, '__notes__', None)
        if n:
            print('    notes', n)
    else:
        print('  ', ascii(r))
TEXT = 'Az\xe9\xff\u0100\u20ac\u3042\U0001f600\ud800'
for name in ['utf-8', 'UTF8', 'utf_8_sig', 'utf-16', 'utf-16-le', 'utf-32', 'latin-1', 'ascii', 'cp1252',
             'cp437', 'iso8859-15', 'koi8-r', 'mac-roman', 'cp037', 'utf-7', 'unicode_escape',
             'raw_unicode_escape', 'punycode', 'palmos', 'hp-roman8', 'tis-620', 'charmap', 'undefined', 'mbcs',
             'oem', 'cp65001', 'nonexistent']:
    print(name)
    show(lambda: codecs.lookup(name).name)
    for errors in ['strict', 'replace', 'backslashreplace', 'xmlcharrefreplace', 'surrogateescape', 'ignore']:
        show(str.encode, TEXT, name, errors)
        show(str, b'Az\x80\x81\xe9\xff\xa4+AGE-\\x41', name, errors)
for name in ['rot13', 'rot_13', 'ROT-13', 'unknown']:
    print(name)
    show(lambda: codecs.lookup(name).name)
    show(lambda: codecs.lookup(name)._is_text_encoding)
    show(codecs.encode, 'hello world', name)
    show(codecs.decode, 'uryyb', name)
    show(codecs.encode, b'hello', name)
    show(str.encode, 'hello', name)
    show(str, b'hello', name)
show(lambda: codecs.getincrementaldecoder('utf-8')().decode(b'\xe2\x82'))
show(lambda: codecs.getincrementaldecoder('utf-16')().decode(b'\xff\xfea'))
show(lambda: codecs.getencoder('cp1252')('\u20ac'))
show(lambda: [codecs.lookup(n).name for n in ('latin1', 'L1', 'iso_8859_1', 'ISO-8859-1', '8859', 'cp819', 'u8', 'utf')])
import _codecs
show(_codecs.encode, 'abc', errors='strict')
show(_codecs.encode, 'a\xe9')
show(_codecs.decode, b'a\xc3\xa9')
show(_codecs.decode, b'a\xff', errors='replace')
show(lambda: _codecs.lookup('UTF-8').name)
show(lambda: _codecs.lookup('utf8') is _codecs.lookup('UTF8'))
`
