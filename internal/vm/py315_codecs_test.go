package vm

// Differential tests of the codec registry of CPython 3.15:
// _codecs._normalize_encoding, which encodings.normalize_encoding uses, and
// the normalized name that codecs.lookup passes to the search functions.

import "testing"

func TestPy315CodecsNormalizeEncoding(t *testing.T) {
	checkSameAsCPython315(t, `
import _codecs

def show(label, f):
    try:
        print(label, ascii(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

for s in ('utf-8', 'UTF-8', 'utf_8', '  Latin  1 ', 'iso-8859-1', 'a.b-c', '..', '-x-', '',
          'x' * 300, 'é-ü', 'a\x00b', '\x00', 'a\tb\nc', 'été', 'ab12', '_x_'):
    show(ascii(s)[:40], lambda s=s: _codecs._normalize_encoding(s))
show('surrogate', lambda: _codecs._normalize_encoding('a\udc80'))
show('bytes', lambda: _codecs._normalize_encoding(b'utf-8'))
show('int', lambda: _codecs._normalize_encoding(1))
show('keyword', lambda: _codecs._normalize_encoding(encoding='UTF 8'))
show('none', lambda: _codecs._normalize_encoding())
show('two', lambda: _codecs._normalize_encoding('a', 'b'))
show('bad keyword', lambda: _codecs._normalize_encoding(name='a'))
class S(str):
    pass
show('str subclass', lambda: _codecs._normalize_encoding(S('Ab-C')))
f = _codecs._normalize_encoding
print(f.__name__, f.__qualname__, f.__module__)
print(ascii(f.__doc__))
print(ascii(f.__text_signature__))
`)
}

func TestPy315CodecsLookupNormalizesName(t *testing.T) {
	checkSameAsCPython315(t, `
import codecs

seen = []
def search(name):
    seen.append(name)
    return None
codecs.register(search)
for name in ('No Such Codec', 'NO-SUCH codec 2', 'x\tY  z', 'Ünï cödé', 'a_B.c-D', ' lead', 'trail '):
    try:
        codecs.lookup(name)
    except LookupError as e:
        print('LookupError:', e)
print([ascii(s) for s in seen])
codecs.unregister(search)
`)
}
