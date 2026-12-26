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
