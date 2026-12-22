package vm

// Differential tests of the codec registry of CPython 3.15:
// _codecs._normalize_encoding, which encodings.normalize_encoding uses, and
// the normalized name that codecs.lookup passes to the search functions.

import "testing"

func TestPy315CodecsNormalizeEncoding(t *testing.T) {
	checkSameAsCPython(t, `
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
	checkSameAsCPython(t, `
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

// A decoder that Python code registers gets a read-only memoryview of the
// bytes, however they come.
func TestRegisteredDecoderInput(t *testing.T) {
	checkSameAsCPython(t, `
import codecs

kept = []
def decode(b, errors='strict'):
    print('decode', type(b).__name__, b.readonly, b.format, b.shape, b.obj, bytes(b), errors)
    kept.append(b)
    return bytes(b).decode('latin-1').upper(), len(b)
def encode(s, errors='strict'):
    print('encode', type(s).__name__, s, errors)
    return s.lower().encode('latin-1'), len(s)
codecs.register(lambda name: codecs.CodecInfo(encode, decode, name='mine') if name == 'mine' else None)

for v in b'abc', bytearray(b'abc'), memoryview(b'abcd')[::2].tobytes(), memoryview(b'xyz'):
    print(str(v, 'mine'), str(v, 'mine', 'ignore'))
print(b'abc'.decode('mine'), bytearray(b'xy').decode('mine', 'replace'), repr(b''.decode('mine')))
print('ABC'.encode('mine'))
print(codecs.decode(memoryview(b'q'), 'mine'), type(kept[-1]))
try:
    kept[0][0] = 1
except TypeError as e:
    print(e)

def decode(b, errors='strict'):
    return b, len(b)
codecs.register(lambda name: codecs.CodecInfo(encode, decode, name='same') if name == 'same' else None)
try:
    b'abc'.decode('same')
except TypeError as e:
    print(e)
`)
}

// A registered encoder that returns a bytearray gives bytes with a
// RuntimeWarning.
func TestRegisteredEncoderReturnsBytearray(t *testing.T) {
	checkSameAsCPython(t, `
import codecs, warnings

class A(bytearray): pass
class B(bytes): pass
results = {'array': bytearray(b'xyz'), 'empty': bytearray(), 'sub': A(b'sub'), 'bytes': B(b'sub'),
           'view': memoryview(b'xyz'), 'text': 'xyz', 'none': None}
def search(name):
    if name in results:
        return codecs.CodecInfo(lambda s, errors='strict': (results[name], len(s)), None, name=name)
codecs.register(search)

def show(f, *args):
    try:
        r = f(*args)
        print(' ', type(r).__name__, r.tobytes() if isinstance(r, memoryview) else r)
    except Exception as e:
        print(' ', type(e).__name__, e)
for name in results:
    for action in 'always', 'error':
        print(name, action)
        with warnings.catch_warnings(record=True) as shown:
            warnings.simplefilter(action)
            show('abc'.encode, name)
            show(bytes, 'abc', name)
            show(bytearray, 'abc', name)
            show(codecs.encode, 'abc', name)
        for w in shown:
            print('  warning', w.category.__name__, w.message, w.lineno)
r = 'abc'.encode('array')
results['array'][:] = b'changed'
print(r)
`)
}
