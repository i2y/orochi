package vm

import "testing"

// TestUnicodeAsUTF8Surrogates compares, with CPython, the UnicodeEncodeError
// of the functions that take the UTF-8 of a str through
// PyUnicode_AsUTF8AndSize or PyUnicode_AsUTF8 (orochi's
// PyUnicode_AsUTF8AndCheck): the error covers the first run of
// consecutive surrogates (unicode_fill_utf8 and stringlib's
// utf8_encoder), and strs of every width without surrogates come out as
// their UTF-8 (the messages that repeat the str show it).
func TestUnicodeAsUTF8Surrogates(t *testing.T) {
	ci := newCodecsTestInterp(t)
	checkCodecsProgramIn(t, ci, `
import sys, _codecs, unicodedata

def show(label, f):
    try:
        r = f()
    except Exception as e:
        a = ''
        if isinstance(e, UnicodeError):
            a = ' %a %a %r %r %a' % (e.encoding, e.object, e.start, e.end, e.reason)
        print('  ', label, type(e).__name__, ascii(str(e)) + a)
    else:
        print('  ', label, ascii(r))

STRS = ['\U0000d800', '\U0000dfff', '\U0000d800\U0000d800', '\U0000d800\U0000dc00', 'a\U0000dfff\U0000d800b',
        '\U0000d800x\U0000dc00', '\U0000dc80' * 5 + 'x', 'ok\U0000dbff\U0000dfff\U0000d800',
        '\xe9\U0000d800\U0000dc80\xe9', '\U00010000\U0000d800\U0000dbff\U00010000', 'abc', '\xe9',
        '\U000020ac', '\U0001f600', 'a\xe9\U000020ac\U0001f600z', '\x00\U0000ffff\U0010ffff']
for s in STRS:
    print(ascii(s))
    show('unicodedata.lookup', lambda: unicodedata.lookup(s))
    show('compile mode', lambda: compile('1', 'f', s))
    show('eval', lambda: eval(s))
    show('exec', lambda: exec(s))
    show('compile', lambda: type(compile(s, 'f', 'exec')).__name__)
    show('float.__getformat__', lambda: float.__getformat__(s))
    show('sys.audit', lambda: sys.audit(s))
    show('_codecs.lookup', lambda: _codecs.lookup(s))
    show('str.encode encoding', lambda: 'a'.encode(s))
    show('str.encode errors', lambda: 'a\xe9'.encode('ascii', s))
    show('_codecs.utf_8_encode errors', lambda: _codecs.utf_8_encode('a\xe9\U0000d800', s))
    show('_codecs.lookup_error', lambda: _codecs.lookup_error(s))
    show('surrogatepass encoding', lambda: _codecs.lookup_error('surrogatepass')(
        UnicodeEncodeError(s, 'a\U0000d800', 1, 2, 'r')))
    show('memoryview.tobytes order', lambda: memoryview(b'ab').tobytes(s))
    show('format spec', lambda: format(1, s))
`)
}
