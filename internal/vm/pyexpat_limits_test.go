package vm

import "testing"

// Entities of an external DTD, the names of elements in a namespace, and documents at the limit of allocations.
func TestPyexpatNamespacesAndLimits(t *testing.T) {
	checkSameAsCPython(t, `from xml.parsers import expat
def parse(data, sep=None, setup=None):
    p = expat.ParserCreate(None, sep)
    out = []
    p.StartElementHandler = lambda n, a: out.append(('+', n, a))
    p.EndElementHandler = lambda n: out.append(('-', n))
    if setup: setup(p, out)
    try: out.append(p.Parse(data, True))
    except (expat.ExpatError, MemoryError) as e: out.append((type(e).__name__, str(e)))
    return out
def dtd(standalone, text, inner='', entities={}, context=[]):
    def setup(p, out):
        p.SetParamEntityParsing(expat.XML_PARAM_ENTITY_PARSING_ALWAYS)
        def external(c, b, s, q):
            sub = p.ExternalEntityParserCreate(c)
            sub.ExternalEntityRefHandler = lambda c, b, s, q: sub.ExternalEntityParserCreate(c).Parse(entities[s], True)
            sub.EntityDeclHandler = lambda *a: out.append(a)
            sub.Parse(text, True)
            return 1
        p.ExternalEntityRefHandler = external
    return parse(('<?xml version="1.0" standalone="%s"?><!DOCTYPE a SYSTEM "d" [%s]><a/>' % (standalone, inner)).encode(), None, setup)
# A default value of an external DTD that names an entity.
for standalone in 'yes', 'no':
    for text in b'<!ATTLIST a b CDATA "x&nope;y">', b'<!ENTITY e "v"><!ATTLIST a b CDATA "x&e;y">', b'<!ATTLIST a b CDATA "x&later;y"><!ENTITY later "v">':
        print(standalone, dtd(standalone, text), dtd(standalone, text, '<!ENTITY nope "1">'))
# An external parameter entity in the value of an entity.
print(dtd('no', b'<!ENTITY % pe SYSTEM "x"><!ENTITY e "abc%pe;def">', entities={'x': b'XYZ'}))
print(dtd('no', b'<!ENTITY % pe SYSTEM "x"><!ENTITY % in "[%pe;]"><!ENTITY e "abc%in;def%pe;">', entities={'x': b'XYZ'}))
# The names of elements that share the buffer of a namespace URI.
for sep in ' ', '', '}':
    for prefixes in False, True:
        def setup(p, out):
            p.namespace_prefixes = prefixes
            p.StartNamespaceDeclHandler = lambda *a: out.append(('ns', a))
            p.EndNamespaceDeclHandler = lambda *a: out.append(('/ns', a))
        data = '<p:a xmlns:p="u" xmlns="d" p:x="1" x="2">'
        names = [('p:' if i % 3 else '') + 'n' * (1 + i * 11 % 71) for i in range(12)]
        for n in names: data += '<%s><p:e p:y="3"/><f/><p:long%s/>' % (n, 'g' * len(n))
        data += '<q:z xmlns:q="u" q:y="4" p:z="5"/><z xmlns=""><z xmlns="other"/></z>'
        for n in reversed(names): data += '</%s>' % n
        print(repr(sep), prefixes, parse(data.encode() + b'</p:a>', sep, setup))
print(parse(b'<a xmlns:p="u" xmlns:q="u" p:x="1" q:x="2"/>', ' '), parse(b'<a xmlns:p="u" p:x="1" p:x="2"/>', ' '))
# Many attributes with a long namespace URI, more than the limit of allocations accepts.
uri = b'u' * 60000
out = parse(b'<a xmlns:p="' + uri + b'"><a ' + b' '.join(b'p:z%x=""' % i for i in range(5000)) + b'/></a>', ' ')
print(len(out), out[-1])
# Many external entities in a document with many entities: the parsers of the entities are freed.
def setup(p, out):
    def external(c, b, s, q):
        p.ExternalEntityParserCreate(c).Parse(b'<x/>', True)
        return 1
    p.ExternalEntityRefHandler = external
data = b'<!DOCTYPE a [' + b''.join(b'<!ENTITY e%d "v">' % i for i in range(1000)) + b'<!ENTITY x SYSTEM "x">]><a>' + b'&x;' * 1500 + b'</a>'
out = parse(data, None, setup)
print(len(out), out[-1])
# Names, comments, instructions and entity references that repeat take no memory.
p = expat.ParserCreate()
p.SetAllocTrackerActivationThreshold(1000000)
p.SetAllocTrackerMaximumAmplification(1.0)
p.CommentHandler = p.ProcessingInstructionHandler = p.StartElementHandler = lambda *a: None
p.Parse(b'<!DOCTYPE a [<!ENTITY e "v"><!ATTLIST b x CDATA "y">]><a>')
for i in range(3000): p.Parse(b'<b attribute="value &e; &e;" other="&e;"/><!-- comment --><?target data?>&e;<c d="' + b'v' * 300 + b'">text</c>')
print(p.Parse(b'</a>', True))
`)
}

// Another thread uses the parser while a handler runs: the exception of the next handler reaches the thread that parses.
func TestPyexpatOtherThread(t *testing.T) {
	checkSameAsCPython(t, `import threading, sys
from xml.parsers import expat
def case(name, touch, ns=2):
    p = expat.ParserCreate()
    in_h, go = threading.Event(), threading.Event()
    names = []
    def start(n, a):
        names.append((n, threading.current_thread() is main))
        if n == 'b':
            in_h.set(); go.wait(5)
        if n == 'd':
            raise KeyError('from handler')
    p.StartElementHandler = start
    main = threading.current_thread()
    seen = []
    done = threading.Event()
    def other():
        in_h.wait(5)
        try:
            touch(p)
        except Exception as e:
            seen.append(('touch', type(e).__name__, str(e)))
        go.set()
        if ns == 3:
            done.wait(5)
        try:
            for i in range(3):
                len('x')
            seen.append('other ok')
        except BaseException as e:
            seen.append(('other got', type(e).__name__, str(e)))
    t = threading.Thread(target=other); t.start()
    try:
        r = p.Parse(b'<a><b/><c/><d/><e/></a>', True)
        print(name, 'rv', r, names)
    except BaseException as e:
        print(name, type(e).__name__, e, names)
    done.set(); t.join(); print('   ', seen)
for ns in (2, 3):
    case('handler', lambda p: setattr(p, 'EndElementHandler', None), ns)
    case('buffer_text', lambda p: setattr(p, 'buffer_text', True), ns)
    case('buffer_size', lambda p: setattr(p, 'buffer_size', 100), ns)
    case('SetBase', lambda p: p.SetBase('x'), ns)
    case('Parse', lambda p: p.Parse(b'x'), ns)
    case('nothing', lambda p: None, ns)
# ParseFile with a read() during which another thread sets a handler
class F:
    def __init__(s): s.n = 0
    def read(s, n):
        s.n += 1
        if s.n == 1: return b'<a><b/>'
        if s.n == 2:
            t = threading.Thread(target=lambda: setattr(p, 'EndElementHandler', None)); t.start(); t.join()
            return b'<c/><d/>'
        return b''
p = expat.ParserCreate()
def st(n, a):
    if n == 'c': raise KeyError('file handler')
p.StartElementHandler = st
try: print('ParseFile rv', p.ParseFile(F()))
except BaseException as e: print('ParseFile', type(e).__name__, e)
# The same with ElementTree's parser.
import xml.etree.ElementTree as ET
class Target:
    def start(self, tag, attrs):
        if tag == 'b':
            t = threading.Thread(target=other); t.start(); t.join()
        if tag == 'd': raise KeyError('target')
def other():
    for f in (lambda: parser._setevents([], ('start',)), lambda: parser._setevents([], ('end',))):
        try: print('other', f())
        except Exception as e: print('other', type(e).__name__)
parser = ET.XMLParser(target=Target())
try: parser.feed('<a><b/><c/><d/></a>')
except Exception as e: print(type(e).__name__, e)
`)
}
