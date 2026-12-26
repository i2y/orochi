package vm

import "testing"

// An empty encoding name is the name of an encoding that does not exist, not
// the absence of a name.
func TestPyexpatEmptyEncoding(t *testing.T) {
	checkSameAsCPython(t, `
import pyexpat
from _elementtree import XMLParser
for enc in ('', None, 'utf-8', 'bogus'):
    for new in pyexpat.ParserCreate, lambda e: pyexpat.ParserCreate(e, ' '), lambda e: XMLParser(encoding=e):
        try:
            p = new(enc)
            if hasattr(p, 'feed'): p.feed('<r/>'); print(repr(enc), p.close().tag)
            else: print(repr(enc), p.Parse(b'<r/>', True))
        except Exception as e: print(repr(enc), type(e).__name__, e)
p = pyexpat.ParserCreate()
def ext(context, base, sysid, pubid):
    for enc in ('', 'latin-1'):
        try: print(p.ExternalEntityParserCreate(context, enc).Parse(b'<x/>', True))
        except Exception as e: print(type(e).__name__, e)
    return 1
p.ExternalEntityRefHandler = ext
p.Parse(b'<!DOCTYPE r [<!ENTITY e SYSTEM "e">]><r>&e;</r>', True)
`)
}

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
