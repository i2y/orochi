package vm

import "testing"

// Parse() and ParseFile() raise RuntimeError in the decoder of an encoding that
// the parser asks for, as in a handler, and the outer call goes on.
func TestPyexpatParseInDecoder(t *testing.T) {
	checkChild(t, `
import codecs, io, pyexpat
seen = []
def decode(b, errors='strict'):
    for f in (lambda: p.Parse(b'<y/>'), lambda: p.Parse('', True), lambda: p.ParseFile(io.BytesIO(b'<y/>'))):
        try: seen.append(f())
        except Exception as e: seen.append(f'{type(e).__name__}: {e}')
    return bytes(range(256)).decode('latin-1'), 256
codecs.register(lambda n: codecs.CodecInfo(None, decode, name='x') if n.replace('-', '_') == 'x_act' else None)
p = pyexpat.ParserCreate()
p.StartElementHandler = lambda *a: print(a)
print(p.Parse(b"<?xml version='1.0' encoding='x-act'?><r a='\xe9'>b</r>", True))
print(*seen, sep='\n')
`, `('r', {'a': 'é'})
1
RuntimeError: cannot call Parse() from within a handler
RuntimeError: cannot call Parse() from within a handler
RuntimeError: cannot call ParseFile() from within a handler
`, "", 0)
}
