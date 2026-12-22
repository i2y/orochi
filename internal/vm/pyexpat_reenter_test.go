package vm

import "testing"

// Parse() and ParseFile() raise RuntimeError in a handler of the same parser,
// as in CPython 3.15, and the outer call goes on. In CPython 3.14 the inner
// call changes the buffer of the outer one, which then fails or reads freed
// memory.
func TestPyexpatParseInHandler(t *testing.T) {
	checkChild(t, `
import pyexpat, io
X = '<!DOCTYPE a [<!ENTITY e "x">]><a c="1"><!--c-->text<b/></a>'
acts = {
    'str': lambda p: p.Parse('<x/>'),
    'bytes': lambda p: p.Parse(b'<x/>'),
    'final': lambda p: p.Parse('', True),
    'file': lambda p: p.ParseFile(io.BytesIO(b'<x/>')),
}
for handler in ('StartDoctypeDeclHandler', 'EndDoctypeDeclHandler', 'EntityDeclHandler', 'StartElementHandler',
                'EndElementHandler', 'CommentHandler', 'CharacterDataHandler', 'DefaultHandler'):
    for name, act in acts.items():
        for way in 'whole', 'file', 'chars':
            p = pyexpat.ParserCreate()
            seen = set()
            def cb(*args):
                try:
                    seen.add(act(p))
                except RuntimeError as e:
                    seen.add(str(e))
            setattr(p, handler, cb)
            if way == 'whole':
                r = p.Parse(X, True)
            elif way == 'file':
                r = p.ParseFile(io.BytesIO(X.encode()))
            else:
                for c in X:
                    p.Parse(c)
                r = p.Parse('', True)
            want = 'cannot call %s() from within a handler' % ('ParseFile' if name == 'file' else 'Parse')
            if r != 1 or seen != {want}:
                print(handler, name, way, r, seen)

# another parser, and a parser for an external entity, can parse in a handler
p = pyexpat.ParserCreate()
def start(name, attrs):
    print(name, pyexpat.ParserCreate().Parse('<x/>', True), p.ExternalEntityParserCreate('e').Parse('<y/>', True) if name == 'b' else '')
p.StartElementHandler = start
print(p.Parse('<a><b/></a>', True))
`, "a 1 \ny 1 \nb 1 1\n1\n", "", 0)
}

// The methods of an XMLParser called by its target: feed(), flush(), close()
// and _parse_whole() raise ParseError and the outer call goes on, __init__()
// gives the object a new parser. CPython 3.14 does not come to the end of this
// program and CPython 3.15 crashes. orochi did not come to the end either, or
// ended with a nil pointer dereference.
func TestXMLParserCallInTarget(t *testing.T) {
	checkChild(t, `
import io
from _elementtree import XMLParser
from xml.etree.ElementTree import ParseError
X = '<!DOCTYPE a SYSTEM "x"><a xmlns:x="y">t<!--c--><?p i?><b/></a>'
names = 'start', 'end', 'data', 'comment', 'pi', 'start_ns', 'end_ns', 'doctype'
class Target:
    pass
acts = {
    'feed': lambda p: p.feed('<q/>'),
    'close': lambda p: p.close(),
    'whole': lambda p: p._parse_whole(io.BytesIO(b'<q/>')),
    'flush': lambda p: p.flush(),
    'init': lambda p: p.__init__(target=Target()),
}
for name, act in acts.items():
    for method in names:
        for way in 'feed', 'whole':
            seen = []
            def cb(*args):
                if not seen:
                    try:
                        seen.append(act(p))
                    except ParseError:
                        seen.append('ParseError')
            target = Target()
            for m in names:
                setattr(target, m, cb if m == method else lambda *args: None)
            p = XMLParser(target=target)
            try:
                if way == 'feed':
                    p.feed(X)
                    p.close()
                else:
                    p._parse_whole(io.BytesIO(X.encode()))
                r = 'ok'
            except ParseError:
                r = 'ParseError'
            if seen != [None if name == 'init' else 'ParseError'] or r != 'ok' and name != 'init':
                print(name, method, way, seen, r)
print('end')
`, "end\n", "", 0)
}

// A default handler that is removed, or raises an exception, while expat passes
// one piece of text to it in several calls. CPython 3.14 crashes; the output is
// that of CPython 3.15.
func TestPyexpatDefaultHandlerRemoved(t *testing.T) {
	checkChild(t, `
import pyexpat
X = b'<?xml version="1.0" encoding="iso-8859-1"?><a><!--' + b'\xe9' * 5000 + b'--></a>'
for name in 'DefaultHandler', 'DefaultHandlerExpand':
    for act in 'none', 'raise', 'other':
        p = pyexpat.ParserCreate()
        calls = []
        def h(s):
            calls.append(len(s))
            if len(s) > 100: # a part of the comment
                if act == 'raise':
                    raise ValueError
                setattr(p, name, None if act == 'none' else calls.append)
        setattr(p, name, h)
        try:
            r = p.Parse(X, True)
        except ValueError:
            r = 'ValueError'
        print(name, act, r, len(calls), getattr(p, name) is None)
`, `DefaultHandler none 1 3 True
DefaultHandler raise ValueError 3 True
DefaultHandler other 1 13 False
DefaultHandlerExpand none 1 3 True
DefaultHandlerExpand raise ValueError 3 True
DefaultHandlerExpand other 1 13 False
`, "", 0)
}
