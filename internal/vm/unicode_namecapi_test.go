package vm

import "testing"

// unicodeNameCAPIShow is the show function of the programs of these tests:
// it prints what a call returns, or the exception it raises with its
// context and cause (and the attributes of the UnicodeError subclasses).
const unicodeNameCAPIShow = `import sys, _codecs

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print('  ', label, type(e).__name__, ascii(str(e)),
              type(e.__context__).__name__, type(e.__cause__).__name__)
        if isinstance(e, (UnicodeEncodeError, UnicodeDecodeError, UnicodeTranslateError)):
            print('    ', e.encoding, ascii(e.object), e.start, e.end, ascii(e.reason))
    else:
        print('  ', label, ascii(r))
`

// TestUnicodeNameCAPI compares, with CPython, the two users of the name C
// API of the unicodedata module (_PyUnicode_GetNameCAPI): the namereplace
// error handler, through the encoders and called directly, with code
// points of every width (named, unnamed, Hangul syllables, CJK
// ideographs, the aliases and named sequences of the private use area,
// surrogates), and the \N{...} escapes of the unicode-escape decoder
// (names in either case, aliases, named sequences, which it rejects,
// malformed and incomplete escapes, with each error handler). The
// programs write no \N escape in a str literal: CPython's compiler
// decodes those with the name C API, which imports unicodedata, where
// orochi's parser has its own name database (internal/pyunicode).
func TestUnicodeNameCAPI(t *testing.T) {
	ci := newCodecsTestInterp(t)
	checkCodecsProgramIn315(t, ci, unicodeNameCAPIShow+`
print('unicodedata' in sys.modules)
STRS = ['a\xe9', '\x00\x7f\x80\x9f\xa0\xff', '\U00000100\U000020ac\U0000ac00\U0000d7a3\U0000d7a4',
        '\U00004e00\U00009fff\U00003400\U00020000\U0002a6df\U00017000\U00018800',
        '\U0000d800\U0000dbff\U0000dc00\U0000dfff', '\U0000e000\U0000f8ff\U00000378\U0000fffe\U0000ffff',
        '\U000f0000\U000f0001\U000f01d7\U000f01d8\U000f0200\U000f0201\U000f03a5\U000f03a6',
        '\U0001f600\U0001f1ef\U0010ffff\U000e0001', 'x\U0000d800\U0000d800y\U0001f600z']
for s in STRS:
    print(ascii(s))
    show('ascii', lambda: _codecs.ascii_encode(s, 'namereplace'))
    show('latin_1', lambda: _codecs.latin_1_encode(s, 'namereplace'))
    show('utf_8', lambda: _codecs.utf_8_encode(s, 'namereplace'))
    show('charmap', lambda: _codecs.charmap_encode(s, 'namereplace', {}))
    show('str.encode', lambda: s.encode('ascii', 'namereplace'))
    h = _codecs.lookup_error('namereplace')
    for start, end in ((0, len(s)), (1, len(s)), (0, 1), (2, 1), (-5, 2), (0, 100), (len(s), len(s) + 3)):
        show('handler %d %d' % (start, end),
             lambda: h(UnicodeEncodeError('ascii', s, start, end, 'r')))

NAMES = [b'SPACE', b'space', b'Space', b'LATIN SMALL LETTER E WITH ACUTE',
         b'latin small letter e with acute', b'EURO SIGN', b'GRINNING FACE',
         b'HANGUL SYLLABLE GA', b'HANGUL SYLLABLE GAG', b'hangul syllable gag',
         b'HANGUL SYLLABLE HIH', b'HANGUL SYLLABLE GAX', b'HANGUL SYLLABLE ',
         b'CJK UNIFIED IDEOGRAPH-4E00', b'cjk unified ideograph-4e00',
         b'CJK UNIFIED IDEOGRAPH-20000', b'CJK UNIFIED IDEOGRAPH-FFFF',
         b'CJK UNIFIED IDEOGRAPH-4E0', b'CJK UNIFIED IDEOGRAPH-', b'TANGUT IDEOGRAPH-17000',
         b'LATIN CAPITAL LETTER GHA', b'BYTE ORDER MARK', b'NULL', b'BEL', b'BELL',
         b'LATIN CAPITAL LETTER A WITH MACRON AND GRAVE', b'KEYCAP NUMBER SIGN',
         b' SPACE', b'SPACE ', b'SP ACE', b'NO SUCH NAME', b'x' * 300, b'\xc3\xa9', b'\x00']
for name in NAMES:
    print(ascii(name))
    for errors in ('strict', 'replace', 'ignore', 'backslashreplace'):
        show(errors, lambda: _codecs.unicode_escape_decode(b'ab\\N{' + name + b'}cd', errors))
print('unicodedata' in sys.modules)

for data in (b'\\N', b'\\Nx', b'\\N{', b'\\N{}', b'\\N{SPACE', b'ab\\N{SPA', b'\\N}',
             b'\\N{SPACE}\\N{SPACE}', b'\\N{SPACE}}', b'\\N{{SPACE}', b'\\\\N{SPACE}'):
    print(ascii(data))
    for errors in ('strict', 'replace', 'backslashreplace'):
        for final in (True, False):
            show('%s %s' % (errors, final),
                 lambda: _codecs.unicode_escape_decode(data, errors, final))
    show('raw', lambda: _codecs.raw_unicode_escape_decode(data))
`)
}

// TestUnicodeNameCAPIImportFails compares, with CPython, what the users of
// the name C API do when _PyUnicode_GetNameCAPI cannot import the
// capsule: unicodedata is None in sys.modules, a module without the
// capsule, one whose _ucnhash_CAPI is not a capsule, one whose
// __getattr__ raises, and not a module. The \N escapes of the
// unicode-escape decoder then raise UnicodeError, whatever the error
// handler, and the namereplace handler raises the error of the import. A
// failed import is not kept, so the next call imports again; the capsule,
// once imported, is kept, so making the import fail again changes
// nothing.
func TestUnicodeNameCAPIImportFails(t *testing.T) {
	ci := newCodecsTestInterp(t)
	checkCodecsProgramIn315(t, ci, unicodeNameCAPIShow+`
def calls():
    for data in (b'ab\\N{SPACE}cd', b'\\N', b'\\Nx', b'\\N{}', b'ab\\N{SPA', b'abc', b'\\x41\\u00e9'):
        for errors in ('strict', 'ignore', 'backslashreplace'):
            for final in (True, False):
                show('decode %a %s %s' % (data, errors, final),
                     lambda: _codecs.unicode_escape_decode(data, errors, final))
    show('ascii', lambda: _codecs.ascii_encode('a\xe9', 'namereplace'))
    show('latin_1', lambda: _codecs.latin_1_encode('a\U000020ac', 'namereplace'))
    show('utf_8', lambda: _codecs.utf_8_encode('a\U0000d800', 'namereplace'))
    show('utf_8 ascii', lambda: _codecs.utf_8_encode('a\xe9', 'namereplace'))
    show('str.encode', lambda: 'a\xe9b'.encode('ascii', 'namereplace'))
    h = _codecs.lookup_error('namereplace')
    show('handler', lambda: h(UnicodeEncodeError('ascii', 'a\xe9', 1, 2, 'r')))
    show('handler empty', lambda: h(UnicodeEncodeError('ascii', 'a\xe9', 2, 1, 'r')))
    show('handler ValueError', lambda: h(ValueError('x')))
    show('handler UnicodeDecodeError', lambda: h(UnicodeDecodeError('ascii', b'\xff', 0, 1, 'r')))
    show('handler TypeError', lambda: h(1))
    print('  ', 'unicodedata' in sys.modules, type(sys.modules.get('unicodedata')).__name__)

print('None in sys.modules')
sys.modules['unicodedata'] = None
calls()

print('a module without the capsule')
sys.modules['unicodedata'] = type(sys)('unicodedata')
calls()

print('a module whose _ucnhash_CAPI is not a capsule')
m = type(sys)('unicodedata')
m._ucnhash_CAPI = 42
sys.modules['unicodedata'] = m
calls()

print('a module whose __getattr__ raises')
m = type(sys)('unicodedata')
def getattr_(name):
    raise ZeroDivisionError('no ' + name)
m.__getattr__ = getattr_
sys.modules['unicodedata'] = m
calls()

print('not a module')
sys.modules['unicodedata'] = 'not a module'
calls()

print('imported')
del sys.modules['unicodedata']
calls()

print('None again')
sys.modules['unicodedata'] = None
calls()
`)
}
