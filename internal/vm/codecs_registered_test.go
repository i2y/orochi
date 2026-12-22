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
