package vm

import "testing"

// The tests of the built-in module _elementtree (elementtreemodule.go) run
// the same programs with orochi and with CPython and compare what they
// print. Addresses in reprs are replaced by 0xADDR.

// TestElementTreeIsAccelerated checks that xml.etree.ElementTree uses the
// types of _elementtree.
func TestElementTreeIsAccelerated(t *testing.T) {
	checkSameAsCPython(t, `
import _elementtree
import xml.etree.ElementTree as ET
print(ET.Element is _elementtree.Element, ET.TreeBuilder is _elementtree.TreeBuilder,
      ET.XMLParser is _elementtree.XMLParser, ET.SubElement is _elementtree.SubElement,
      ET.ParseError is _elementtree.ParseError)
print(ET.Element.__module__, ET.Element.__qualname__, ET.Element.__basicsize__)
print(ET.ParseError.__mro__)
`)
}

// TestElementTreeElement is Element: construction, sequence and mapping
// behaviour, searching, iteration, copying and pickling.
func TestElementTreeElement(t *testing.T) {
	checkSameAsCPython(t, `
import re as _re, builtins as _b
def print(*a, **k):
    _b.print(*[_re.sub(r'0x[0-9a-f]+', '0xADDR', str(x)) for x in a], **k)
import io, pickle, copy, sys, warnings
import xml.etree.ElementTree as ET

def show(f):
    try:
        r = f()
        print(repr(r) if not isinstance(r, ET.Element) else ET.tostring(r))
    except BaseException as e:
        print(type(e).__name__, e, getattr(e, 'code', None), getattr(e, 'position', None))

doc = '''<?xml version="1.0"?>
<!DOCTYPE root [<!ENTITY ent "entity text">]>
<root xmlns:n="urn:x" a="1" n:b="2"><!-- c --><?pi data?>
 <n:item id="3">text &ent; more<sub/>tail<![CDATA[cd<>]]></n:item>
 <empty/>
 <deep><a><b><c>x</c></b></a></deep>
</root>'''
root = ET.fromstring(doc)
print(ET.tostring(root))
print(ET.tostring(root, encoding='unicode', xml_declaration=True))
print([(e.tag, e.attrib, e.text, e.tail) for e in root.iter()])
print(list(root.itertext()))
print(root.findall('.//{urn:x}item'), root.find('empty'), root.findtext('empty'), root.findtext('nothing', 'dflt'))
print(root.find('{urn:x}item', {'n': 'urn:x'}))
print(root.findall('*'), root.findall('./deep/a'), list(root.iterfind('.//c')))
print(root.get('a'), root.get('zz'), root.get('zz', 5), root.keys(), root.items())
print(len(root), root[0], root[-1], root[1:3], root[::-1], root[10:])
show(lambda: root[10])
show(lambda: root['x'])
show(lambda: root.insert('a', root))
e = ET.Element('x', {'k': 'v'}, z='1')
print(ET.tostring(e), e.attrib)
show(lambda: ET.Element())
show(lambda: ET.SubElement(e, 'y', attrib={'a': 'b'}, c='d'))
show(lambda: ET.SubElement(5, 'y'))
show(lambda: e.append(5))
show(lambda: e.extend([ET.Element('q'), 5]))
show(lambda: e.extend(5))
print(ET.tostring(e))
e[0:1] = [ET.Element('r'), ET.Element('s')]
print(ET.tostring(e))
del e[0]
print(ET.tostring(e))
e[::2] = [ET.Element('ee')]
print(ET.tostring(e))
show(lambda: e.__setitem__(slice(None, None, 2), [1, 2, 3]))
e.extend(ET.Element('t%d' % i) for i in range(10))
del e[1::3]
print(ET.tostring(e))
del e[::-2]
print(ET.tostring(e))
e[0] = ET.Element('zero')
show(lambda: e.__setitem__(0, 3))
show(lambda: e.__setitem__(99, ET.Element('z')))
show(lambda: e.__delitem__(99))
show(lambda: e.remove(ET.Element('nope')))
e.remove(e[1])
print(ET.tostring(e))
print(repr(e)[:20], bool(ET.Element('a')) if False else '')
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always')
    print(bool(e), bool(ET.Element('a')))
    print([str(x.message) for x in w], [x.category.__name__ for x in w])
e.clear(); print(ET.tostring(e), e.attrib)
e.tag = 'ntag'; e.text = 'txt'; e.tail = 'tl'; e.attrib = {'a': 'b'}
print(ET.tostring(e))
show(lambda: delattr(e, 'tag'))
show(lambda: e.set('q', 'r'))
print(e.get('q'))
# pickling
for proto in range(2, pickle.HIGHEST_PROTOCOL + 1):
    r2 = pickle.loads(pickle.dumps(root, proto))
    print(proto, ET.tostring(r2) == ET.tostring(root))
print(root.__getstate__().keys())
print(copy.copy(root) is root, ET.tostring(copy.copy(root)) == ET.tostring(root))
d = copy.deepcopy(root)
print(ET.tostring(d) == ET.tostring(root), d[0] is root[0])
show(lambda: root.__deepcopy__(3))
show(lambda: root.__setstate__(3))
x = ET.Element('x'); x.__setstate__({'tag': 't', 'attrib': {'a': '1'}, 'text': 'tx', 'tail': 'tl', '_children': [ET.Element('c')]})
print(ET.tostring(x))
show(lambda: x.__setstate__({'tag': 't', '_children': 3}))
show(lambda: x.__setstate__({'tag': 't', '_children': [3]}))
show(lambda: x.__setstate__({'attrib': {}}))
# subclass
class E(ET.Element):
    def __init__(self, *a, **k):
        super().__init__(*a, **k); self.extra = 1
s = E('sub', a='1'); s.append(E('c'))
print(ET.tostring(s), s.extra, type(copy.deepcopy(s)).__name__, type(pickle.loads(pickle.dumps(s))).__name__)
print(sys.getsizeof(ET.Element('a')))
print(ET.Element.__init__.__doc__, ET.Element.find.__doc__, ET.Element.find.__text_signature__)
import inspect
for n in ('append','clear','extend','find','findall','findtext','get','insert','items','iter','iterfind','itertext','keys','makeelement','remove','set'):
    print(n, getattr(ET.Element, n).__text_signature__)
print(e.makeelement('m', {'a': 'b'}), show(lambda: e.makeelement('m', 3)))
show(lambda: e.insert(0, 3))
show(lambda: e.iter(5))
print(list(root.iter('*'))[:3], list(root.iter(None))[:2], list(root.iter('empty')))
print(list(root.iter(b'empty')))
it = root.iter(); print(type(it).__name__, type(it).__module__, iter(it) is it)
# mutation during iteration
r = ET.fromstring('<a><b/><c/><d/></a>')
for el in r.iter():
    if el.tag == 'b': r.remove(el)
print([x.tag for x in r])
# comments/PIs
r = ET.fromstring('<a><!--c--><?p x?></a>', parser=ET.XMLParser(target=ET.TreeBuilder(insert_comments=True, insert_pis=True)))
print(ET.tostring(r), [x.tag for x in r])
print(ET.tostring(ET.Comment('hi')), ET.tostring(ET.ProcessingInstruction('p', 't')))
`)
}

// TestElementTreeParsing is XMLParser, TreeBuilder, iterparse and the pull
// parser: targets, events, namespaces, entities, encodings and errors.
func TestElementTreeParsing(t *testing.T) {
	checkSameAsCPython(t, `
import re as _re, builtins as _b
def print(*a, **k):
    _b.print(*[_re.sub(r'0x[0-9a-f]+', '0xADDR', str(x)) for x in a], **k)
import io, sys, warnings
import xml.etree.ElementTree as ET

def show(f):
    try:
        r = f()
        print(repr(r) if not isinstance(r, ET.Element) else ET.tostring(r))
    except BaseException as e:
        print(type(e).__name__, e, getattr(e, 'code', None), getattr(e, 'position', None))

class T:
    def __init__(self): self.log = []
    def start(self, tag, attrib): self.log.append(('start', tag, dict(attrib)))
    def end(self, tag): self.log.append(('end', tag))
    def data(self, d): self.log.append(('data', d))
    def comment(self, t): self.log.append(('comment', t))
    def pi(self, t, d): self.log.append(('pi', t, d))
    def doctype(self, n, p, s): self.log.append(('doctype', n, p, s))
    def start_ns(self, p, u): self.log.append(('start_ns', p, u))
    def end_ns(self, p): self.log.append(('end_ns', p))
    def close(self): return self.log

doc = '<?xml version="1.0" encoding="utf-8"?><!DOCTYPE r PUBLIC "-//pub" "sys.dtd"><r xmlns="urn:d" xmlns:p="urn:p" p:a="1" b="2"><!--c--><?pi d?>t<p:x>é€</p:x>&#65;&lt;<![CDATA[z]]></r>'
for d in (doc, doc.encode()):
    p = ET.XMLParser(target=T())
    p.feed(d)
    print(p.close())
p = ET.XMLParser(target=T(), encoding='utf-8')
p.feed(doc.encode('latin-1', 'replace') if False else doc.encode())
print(p.close()[:3])
# partial target
class T2:
    def start(self, tag, attrib): print('s', tag, attrib)
p = ET.XMLParser(target=T2()); p.feed('<a x="1"><b/></a>'); print(p.close())
class T3:
    def doctype(self, *a): print('dt', a)
p = ET.XMLParser(target=T3()); p.feed('<!DOCTYPE a SYSTEM "x"><a/>'); print(p.close())
# doctype ignored warning on parser subclass
class P(ET.XMLParser):
    def doctype(self, *a): pass
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always')
    p = P(); p.feed('<!DOCTYPE a SYSTEM "x"><a/>'); p.close()
    print([(x.category.__name__, str(x.message)) for x in w])
# errors
for bad in ['<a>', '<a></b>', '', '<a/><b/>', '<a b=1/>', '&x;', '<a>&undef;</a>', b'<?xml version="1.0" encoding="bogus"?><a/>', '<a>\x00</a>', 'x<a/>']:
    show(lambda: ET.fromstring(bad))
class TE:
    def start(self, t, a): raise KeyError('boom')
p = ET.XMLParser(target=TE())
show(lambda: p.feed('<a/>'))
show(lambda: ET.XMLParser(target=TE()).feed(5))
show(lambda: ET.XMLParser(5))
show(lambda: ET.XMLParser(encoding=5))
show(lambda: ET.XMLParser(encoding='a\0b'))
show(lambda: ET.XMLParser(1, 2))
show(lambda: ET.XMLParser(bogus=1))
p = ET.XMLParser(); print(p.version[:5], type(p.entity), type(p.target).__name__)
show(lambda: setattr(p, 'target', 1))
show(lambda: ET.XMLParser.__new__(ET.XMLParser).feed(b'x'))
show(lambda: ET.XMLParser.__new__(ET.XMLParser).close())
show(lambda: ET.XMLParser.__new__(ET.XMLParser)._setevents([]))
p = ET.XMLParser(); p.entity['foo'] = 'FOO'; p.feed('<a>&foo;&bar;</a>') if False else None
p = ET.XMLParser(); p.entity['foo'] = 'FOO'
show(lambda: p.feed('<!DOCTYPE a [<!ENTITY zz "q">]><a>&foo;</a>'))
p = ET.XMLParser(); show(lambda: p.feed('<a>&bar;</a>')); 
# feed bytes-like
p = ET.XMLParser(); p.feed(bytearray(b'<a>')); p.feed(memoryview(b'x</a>')); print(ET.tostring(p.close()))
p = ET.XMLParser(); p.feed('<a>'); p.feed('é'); p.flush(); p.feed('</a>'); print(ET.tostring(p.close(), 'unicode'))
# iterparse
src = io.BytesIO(b'<a xmlns:n="u"><b>1</b><!--c--><?pi x?><c/></a>')
for ev, el in ET.iterparse(src, events=('start', 'end', 'comment', 'pi', 'start-ns', 'end-ns')):
    print(ev, el if el is None or isinstance(el, (tuple, str)) else (el.tag, el.text))
show(lambda: list(ET.iterparse(io.BytesIO(b'<a></a>'), events=('bogus',))))
show(lambda: list(ET.iterparse(io.BytesIO(b'<a></a>'), events=[5])))
show(lambda: list(ET.iterparse(io.BytesIO(b'<a><b></a>'))))
# pull parser
pp = ET.XMLPullParser(events=('start', 'end'))
pp.feed('<a><b>'); print([(e, x.tag) for e, x in pp.read_events()])
pp.feed('</b></a>'); print([(e, x.tag) for e, x in pp.read_events()]); pp.close()
pp = ET.XMLPullParser(); pp.feed(b'<a>'); show(lambda: pp.feed(b'</b>'))
# TreeBuilder
tb = ET.TreeBuilder()
tb.start('a', {}); tb.data('x'); tb.data('y'); tb.start('b', {'k': 'v'}); tb.end('b'); tb.data('tail'); tb.comment('c'); tb.pi('p', 'd'); tb.end('a')
print(ET.tostring(tb.close()))
tb = ET.TreeBuilder(insert_comments=True, insert_pis=True)
tb.start('a', {}); tb.data('1'); tb.comment('c'); tb.data('2'); tb.pi('p', 'd'); tb.data('3'); tb.end('a')
print(ET.tostring(tb.close()))
tb = ET.TreeBuilder(element_factory=lambda t, a: ET.Element(t.upper(), a))
tb.start('a', {'z': '1'}); tb.start('b', {}); tb.end('b'); tb.end('a'); print(ET.tostring(tb.close()))
show(lambda: ET.TreeBuilder().end('a'))
show(lambda: (lambda t: (t.start('a', {}), t.end('a'), t.start('b', {})))(ET.TreeBuilder()))
show(lambda: ET.TreeBuilder().start('a', 5))
show(lambda: ET.TreeBuilder(1, 2))
show(lambda: ET.TreeBuilder(bogus=1))
show(lambda: ET.TreeBuilder().pi())
print(ET.TreeBuilder().close(), ET.TreeBuilder().data('x'))
# custom element_factory returning non-Element
class Mine:
    def __init__(self, tag, attrib): self.tag, self.attrib, self.text, self.tail, self.kids = tag, attrib, None, None, []
    def append(self, c): self.kids.append(c)
tb = ET.TreeBuilder(element_factory=Mine)
tb.start('a', {}); tb.data('t'); tb.start('b', {}); tb.data('u'); tb.end('b'); tb.data('v'); tb.end('a')
r = tb.close(); print(r.tag, r.text, r.kids[0].text, r.kids[0].tail)
# _set_factories
import _elementtree
show(lambda: _elementtree._set_factories(1, 2))
show(lambda: _elementtree._set_factories(None, 2))
print(_elementtree._set_factories.__doc__)
print(_elementtree.SubElement, sorted(n for n in dir(_elementtree) if not n.startswith('__')))
print(ET.ParseError.__mro__, ET.ParseError is _elementtree.ParseError)
# parse a file
print(ET.parse(io.BytesIO(b'<a><b>1</b><b>2</b></a>')).getroot().findall('b'))
print(ET.tostring(ET.XML('<a>' + 'x' * 100000 + '</a>'))[:20])
print(len(ET.fromstringlist(['<a>', '<b/>' * 5000, '</a>'])))
tree = ET.ElementTree(ET.fromstring('<a><b/></a>')); tree.write(sys.stdout, encoding='unicode'); print()
ET.indent(tree); print(ET.tostring(tree.getroot()))
print(ET.canonicalize('<a  b="1" ><c/></a>'))
print(ET.dump(tree.getroot()))
`)
}

// TestElementTreeMisc is encodings, readers, deep trees and argument
// checks.
func TestElementTreeMisc(t *testing.T) {
	checkSameAsCPython(t, `
import re as _re, builtins as _b
def print(*a, **k):
    _b.print(*[_re.sub(r'0x[0-9a-f]+', '0xADDR', str(x)) for x in a], **k)
import io, sys
import xml.etree.ElementTree as ET
def show(f):
    try:
        r = f()
        print(repr(r) if not isinstance(r, ET.Element) else ET.tostring(r))
    except BaseException as e:
        print(type(e).__name__, e, getattr(e, 'code', None), getattr(e, 'position', None))
p = ET.XMLParser(); p.entity['foo'] = 'FOO&'
show(lambda: p.feed('<!DOCTYPE a SYSTEM "x"><a>&foo;&bar;</a>' ))
p = ET.XMLParser(); p.entity['foo'] = 'FOO&'
p.feed('<!DOCTYPE a SYSTEM "x"><a>&foo;</a>' ); print(ET.tostring(p.close()))
class T:
    def __init__(s): s.l=[]
    def start(s,t,a): s.l.append(t)
    def data(s,d): s.l.append(d)
    def close(s): return s.l
p = ET.XMLParser(target=T()); p.entity['e']='ENT'
p.feed('<!DOCTYPE a SYSTEM "x"><a>1&e;2</a>'); print(p.close())
for enc, data in [('iso-8859-1', '<a>é</a>'), ('utf-16', '<a>é</a>'), ('cp1252', '<a>€</a>'), ('koi8-r', '<a>ж</a>'), ('utf-8', '<a>é€😀</a>')]:
    b = ('<?xml version="1.0" encoding="%s"?>' % enc + data).encode(enc)
    show(lambda: ET.fromstring(b).text)
show(lambda: ET.fromstring(b'<?xml version="1.0" encoding="shift_jis"?><a>\x82\xa0</a>').text)
show(lambda: ET.XMLParser(encoding='iso-8859-1').feed(b'<a>\xe9</a>'))
p = ET.XMLParser(encoding='iso-8859-1'); p.feed(b'<a>\xe9</a>'); print(p.close().text)
p = ET.XMLParser(encoding='nonsense'); show(lambda: p.feed(b'<a/>'))
show(lambda: ET.fromstring('<a>\ud800</a>'))
show(lambda: ET.XMLParser().feed('<a>\ud800</a>'))
f = io.StringIO('<a>x\ud800</a>')
show(lambda: ET.parse(f))
show(lambda: ET.parse(io.BytesIO(b'<a>' + b'x'*70000 + b'</a>')).getroot().text.__len__())
class R:
    def __init__(s): s.n = 0
    def read(s, n):
        s.n += 1
        if s.n == 1: return '<a>é</a>'
        return ''
show(lambda: ET.parse(R()).getroot().text)
class R2:
    def read(s, n): return 5
show(lambda: ET.parse(R2()))
class R3:
    def read(s, n): raise KeyError('k')
show(lambda: ET.parse(R3()))
show(lambda: ET.XMLParser()._parse_whole(3))
# huge nesting / recursion
d = ET.Element('r'); c = d
for i in range(500): c = ET.SubElement(c, 'n')
import copy
show(lambda: len(list(d.iter())))
show(lambda: len(ET.tostring(copy.deepcopy(d))))
# recursion deepcopy limit
c = ET.Element('r'); cur = c
for i in range(3000): cur = ET.SubElement(cur, 'n')
show(lambda: copy.deepcopy(c))
# element cycle repr
a = ET.Element('a'); a.append(a)
show(lambda: repr(a))
a.clear()
# weakref
import weakref
r = weakref.ref(ET.Element('x')); 
w = ET.Element('w'); wr = weakref.ref(w); print(wr() is w)
# attrib mutated
e = ET.Element('e'); e.attrib['a'] = 'b'; print(e.attrib, e.items(), e.keys()); e.set('c', 'd'); print(e.attrib)
e2 = ET.Element('e', e.attrib); e2.set('z', 1); print(e.attrib, e2.attrib)
print(ET.Element('a', None) if False else '')
show(lambda: ET.Element('a', attrib={'x': 1}))
show(lambda: ET.Element('a', {'x': 1}, attrib={'y': 2}))
show(lambda: ET.SubElement(ET.Element('p')))
show(lambda: ET.SubElement(ET.Element('p'), 'c', {}, {}))
class MyD(dict): pass
show(lambda: ET.Element('a', MyD(q=1)))
show(lambda: ET.Element('a', **{'attrib': MyD(q=1), 'z': 2}))
`)
}

// TestElementTreeSlices applies random insertions, removals, deletions and
// slice assignments to the children of an Element: orochi and CPython end up
// with the same children each time, including where both differ from a list.
func TestElementTreeSlices(t *testing.T) {
	checkSameAsCPython(t, `
import random, xml.etree.ElementTree as ET
random.seed(12345)
def tags(e): return ','.join(c.tag for c in e)
n = 0
for trial in range(3000):
    e = ET.Element('r'); lst = []
    for i in range(random.randint(0, 12)):
        c = ET.Element('c%d' % i); e.append(c); lst.append(c)
    op = random.choice(['del', 'set', 'setext', 'get', 'ins', 'rem', 'pop'])
    def sl():
        f = lambda: random.choice([None, random.randint(-15, 15)])
        s = random.choice([None, 1, 2, 3, -1, -2, -3])
        return slice(f(), f(), s)
    try:
        if op == 'del':
            s = sl(); del e[s]; del lst[s]
        elif op == 'set':
            s = sl(); new = [ET.Element('n%d' % j) for j in range(random.randint(0, 6))]
            e[s] = new; lst[s] = new
        elif op == 'setext':
            s = slice(random.choice([None, 0, 1, 5]), random.choice([None, 3, 7]), random.choice([2, 3, -1, -2]))
            new = [ET.Element('x%d' % j) for j in range(random.randint(0, 6))]
            e[s] = new; lst[s] = new
        elif op == 'get':
            s = sl(); r = e[s]; print([x.tag for x in r] == [x.tag for x in lst[s]])
        elif op == 'ins':
            k = random.randint(-15, 15); x = ET.Element('i'); e.insert(k, x); lst.insert(k, x)
        elif op == 'rem':
            if lst:
                x = random.choice(lst); e.remove(x); lst.remove(x)
        elif op == 'pop':
            if lst:
                k = random.randint(-len(lst), len(lst) - 1); del e[k]; del lst[k]
    except ValueError as ex:
        print(trial, op, 'ValueError', ex)
    if tags(e) != ','.join(c.tag for c in lst): print('differs from list', trial, op)
    print(trial, op, tags(e))
    n += len(e)
print('ok', n)
`)
}

// TestElementTreeFrozenDictAttrib is the acceptance of frozendict for
// attrib of 3.15 (PyAnyDict_Check of _elementtree.c): the constructor and
// its attrib keyword copy it into a dict, the setter keeps it.
func TestElementTreeFrozenDictAttrib(t *testing.T) {
	checkSameAsCPython315(t, `
import xml.etree.ElementTree as ET
e = ET.Element("a")
fd = frozendict(x="1")
e.attrib = fd
print(e.attrib, type(e.attrib).__name__)
try:
    e.attrib = 42
except TypeError as ex:
    print("setter err:", ex)
try:
    ET.Element("b", 42)
except TypeError as ex:
    print("ctor err:", ex)
e2 = ET.Element("c", frozendict(y="2"))
print(e2.attrib, type(e2.attrib).__name__)
e3 = ET.Element("d", attrib=frozendict(z="3"))
print(e3.attrib, type(e3.attrib).__name__)
e4 = ET.SubElement(e2, "sub", attrib=frozendict(w="4"))
print(e4.attrib, type(e4.attrib).__name__)
def show(f):
    try:
        r = f()
        print(repr(r) if not isinstance(r, ET.Element) else ET.tostring(r))
    except BaseException as e:
        print(type(e).__name__, e, getattr(e, 'code', None), getattr(e, 'position', None))
show(lambda: ET.Element('x', 5))
e5 = ET.Element('q')
show(lambda: setattr(e5, 'attrib', 3))
show(lambda: ET.SubElement(ET.Element('p'), 'c', {'a': 1}, attrib='no'))
show(lambda: ET.SubElement(ET.Element('p'), 'c', attrib='no'))
show(lambda: ET.Element('a', 'str'))
`)
}
