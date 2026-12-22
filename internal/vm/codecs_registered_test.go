package vm

import "testing"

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
