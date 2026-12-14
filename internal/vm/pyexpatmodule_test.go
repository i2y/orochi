package vm

import "testing"

// TestPyexpatBasicSameAsCPython compares the basic handler call sequences
// of well-formed documents with CPython: elements, attributes, character
// data, comments, processing instructions and CDATA.
func TestPyexpatBasicSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
p = expat.ParserCreate()
events = []
p.StartElementHandler = lambda n, a: events.append(('start', n, sorted(a.items())))
p.EndElementHandler = lambda n: events.append(('end', n))
p.CharacterDataHandler = lambda d: events.append(('chars', d))
p.CommentHandler = lambda d: events.append(('comment', d))
p.ProcessingInstructionHandler = lambda t, d: events.append(('pi', t, d))
p.StartCdataSectionHandler = lambda: events.append(('cdstart',))
p.EndCdataSectionHandler = lambda: events.append(('cdend',))
p.Parse('<doc a="1" b="2">text<![CDATA[raw<>&]]><!-- c --><?pi data?><sub/>tail</doc>', True)
for e in events:
    print(e)
`)
}

// TestPyexpatErrorsSameAsCPython compares malformed-document exceptions:
// the message, code, lineno and offset of ExpatError.
func TestPyexpatErrorsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
cases = [
    '<doc>',
    '<doc></doc\x00',
    '<doc><sub></doc>',
    'junk',
    '<doc/>trailing',
    '<doc>&#x110000;</doc>',
    '<doc>&undef;</doc>',
    '<doc a="1" a="2"/>',
    '<doc>\n\n\n<x',
    '<>',
    '<doc><!-- x',
    '<doc><![CDATA[unterminated',
    '<doc>&#xD800;</doc>',
    '< doc/>',
    '<doc><a></b></doc>',
]
for c in cases:
    p = expat.ParserCreate()
    try:
        p.Parse(c, True)
        print(repr(c), 'OK')
    except expat.ExpatError as e:
        print(repr(c), e.code, str(e), e.lineno, e.offset)
`)
}

// TestPyexpatNamespacesSameAsCPython compares namespace processing with
// and without triplets.
func TestPyexpatNamespacesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
for triplets in (False, True):
    p = expat.ParserCreate(namespace_separator='|')
    events = []
    p.StartElementHandler = lambda n, a: events.append(('start', n, sorted(a.items())))
    p.EndElementHandler = lambda n: events.append(('end', n))
    p.StartNamespaceDeclHandler = lambda pfx, uri: events.append(('ns+', pfx, uri))
    p.EndNamespaceDeclHandler = lambda pfx: events.append(('ns-', pfx))
    p.namespace_prefixes = triplets
    p.Parse('<d xmlns="urn:default" xmlns:p="urn:pns"><p:e p:a="1" a="2"/><f/></d>', True)
    print('triplets', triplets)
    for e in events:
        print(' ', e)
p = expat.ParserCreate(namespace_separator='|')
try:
    p.Parse('<q:d/>', True)
except expat.ExpatError as e:
    print('unbound', e.code, str(e))
`)
}

// TestPyexpatEntitiesSameAsCPython compares entity declarations and
// expansion, skipped entities and the default handler.
func TestPyexpatEntitiesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
doc = '<!DOCTYPE d [\n<!ENTITY e "expanded">\n<!ENTITY x "&e;&e;">\n<!ENTITY u SYSTEM "sys" NDATA not>\n<!NOTATION not SYSTEM "notsys">\n]>'
p = expat.ParserCreate()
events = []
p.StartElementHandler = lambda n, a: events.append(('start', n))
p.EndElementHandler = lambda n: events.append(('end', n))
p.CharacterDataHandler = lambda d: events.append(('chars', d))
p.EntityDeclHandler = lambda *a: events.append(('entdecl',) + a)
p.NotationDeclHandler = lambda *a: events.append(('notation',) + a)
p.UnparsedEntityDeclHandler = lambda *a: events.append(('unparsed',) + a)
p.Parse(doc + '<d>&x;</d>', True)
for e in events:
    print(e)

# recursive entity
p = expat.ParserCreate()
try:
    p.Parse('<!DOCTYPE d [<!ENTITY r "&r;">]><d>&r;</d>', True)
except expat.ExpatError as e:
    print('recursive', e.code, str(e))

# default handler sees entities unexpanded
p = expat.ParserCreate()
out = []
p.DefaultHandler = lambda d: out.append(('dflt', d))
p.CharacterDataHandler = lambda d: out.append(('chars', d))
p.Parse('<d>&amp;text</d>', True)
print(out)
`)
}

// TestPyexpatChunkedSameAsCPython compares byte-at-a-time parsing and
// buffer_text behavior.
func TestPyexpatChunkedSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
doc = '<d a="1">text<sub/>more</d>'
for size in (1, 3, 100):
    p = expat.ParserCreate()
    events = []
    p.StartElementHandler = lambda n, a: events.append(('s', n))
    p.EndElementHandler = lambda n: events.append(('e', n))
    p.CharacterDataHandler = lambda d: events.append(('c', d))
    for i in range(0, len(doc), size):
        p.Parse(doc[i:i+size], False)
    p.Parse(b'', True)
    merged = []
    for kind, *rest in events:
        if kind == 'c' and merged and merged[-1][0] == 'c':
            merged[-1] = ('c', merged[-1][1] + rest[0])
        else:
            merged.append((kind,) + tuple(rest))
    print(size, merged)

# buffer_text coalescing
p = expat.ParserCreate()
p.buffer_text = True
out = []
p.CharacterDataHandler = out.append
p.Parse('<d>abcdef</d>', True)
print('buffered', out)
print('buffer_size', p.buffer_size, 'buffer_used', p.buffer_used, 'buffer_text', p.buffer_text)
`)
}

// TestPyexpatAttributesSameAsCPython compares ordered_attributes and
// specified_attributes, including DTD default attributes.
func TestPyexpatAttributesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
p = expat.ParserCreate()
p.ordered_attributes = True
out = []
p.StartElementHandler = lambda n, a: out.append((n, a))
p.Parse('<d z="1" a="2" m="3"/>', True)
print('ordered', out)

doc = '<!DOCTYPE d [<!ATTLIST e x CDATA "dflt">]><d><e y="sp"/></d>'
for spec in (False, True):
    p = expat.ParserCreate()
    p.ordered_attributes = True
    p.specified_attributes = spec
    out = []
    p.StartElementHandler = lambda n, a: out.append((n, a))
    p.Parse(doc, True)
    print('specified', spec, out)
`)
}

// TestPyexpatXmlDeclSameAsCPython compares XmlDeclHandler and misc module
// attributes.
func TestPyexpatXmlDeclSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
p = expat.ParserCreate()
out = []
p.XmlDeclHandler = lambda *a: out.append(a)
p.Parse("<?xml version='1.0' encoding='utf-8' standalone='yes'?><d/>", True)
print(out)
p2 = expat.ParserCreate()
out2 = []
p2.XmlDeclHandler = lambda *a: out2.append(a)
p2.Parse("<d/>", True)
print(out2)
print('expat-version', expat.version_info[0] == 2)
print(expat.ErrorString(1), '|', expat.ErrorString(2), '|', expat.ErrorString(0))
print(expat.errors.XML_ERROR_SYNTAX, expat.errors.XML_ERROR_TAG_MISMATCH)
print(expat.errors.codes['syntax error'], expat.errors.messages[7])
print(sorted(x for x in dir(expat.model) if x.startswith('XML_C')))
print(expat.features)
print(sorted((k, v) for k, v in vars(expat.model).items() if not k.startswith('_')))
`)
}

// TestPyexpatEncodingsSameAsCPython compares encoding handling: latin-1,
// utf-16 variants, unknown encodings and the unknown encoding error.
func TestPyexpatEncodingsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
# latin-1 declared
doc = '<?xml version="1.0" encoding="iso-8859-1"?><d>\xe9</d>'.encode('latin-1')
p = expat.ParserCreate()
out = []
p.CharacterDataHandler = out.append
p.Parse(doc, True)
print('latin1', out)

# utf-16 with bom
doc = '<d>hi</d>'.encode('utf-16')
p = expat.ParserCreate()
out = []
p.CharacterDataHandler = out.append
p.Parse(doc, True)
print('utf16', out)

# unknown encoding raises
p = expat.ParserCreate()
try:
    p.Parse('<?xml version="1.0" encoding="bogus-encoding-xyz"?><d>x</d>', True)
    print('bogus ok')
except expat.ExpatError as e:
    print('bogus', e.code, str(e))

# str input forces utf-8
p = expat.ParserCreate()
out = []
p.CharacterDataHandler = out.append
p.Parse('<d>\N{LATIN SMALL LETTER E WITH ACUTE}</d>', True)
print('strinput', out)
`)
}

// TestPyexpatExternEntitySameAsCPython compares external entity handling:
// the ref handler's arguments, subparser parsing, ParseFile and
// GetInputContext.
func TestPyexpatExternEntitySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
import io

doc = '<!DOCTYPE d [<!ENTITY ext SYSTEM "foo.xml">]><d>&ext;</d>'
p = expat.ParserCreate()
p.SetParamEntityParsing(expat.XML_PARAM_ENTITY_PARSING_ALWAYS)
out = []
def extref(context, base, sysid, pubid):
    out.append(('extref', context, base, sysid, pubid))
    sub = p.ExternalEntityParserCreate(context)
    sub.CharacterDataHandler = lambda d: out.append(('extchars', d))
    sub.Parse('<sub>extbody</sub>', True)
    return 1
p.ExternalEntityRefHandler = extref
p.CharacterDataHandler = lambda d: out.append(('chars', d))
p.Parse(doc, True)
print(out)

# ParseFile
p2 = expat.ParserCreate()
out2 = []
p2.StartElementHandler = lambda n, a: out2.append(n)
p2.CharacterDataHandler = lambda d: out2.append(d)
p2.EndElementHandler = lambda n: out2.append('/' + n)
p2.ParseFile(io.BytesIO(b'<x>fdata</x>'))
print('parsefile', out2)

# GetInputContext inside a handler
p3 = expat.ParserCreate()
out3 = []
def start(n, a):
    out3.append(p3.GetInputContext())
p3.StartElementHandler = start
p3.Parse(b'<abc def="1">x</abc>', True)
print('inputcontext', out3)
print('outside', p3.GetInputContext())
`)
}

// TestPyexpatHandlerEdgeSameAsCPython compares handler clearing, exception
// propagation from handlers, interning and namespace triplets.
func TestPyexpatHandlerEdgeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat

# exception in handler propagates with its type and message
p = expat.ParserCreate()
def boom(n, a):
    raise ValueError('custom-message')
p.StartElementHandler = boom
try:
    p.Parse('<d><e/></d>', True)
except ValueError as e:
    print('handlerexc', type(e).__name__, str(e))
except expat.ExpatError as e:
    print('handlerexc expat', e.code, str(e))

# interning: same object identity for repeated names
p = expat.ParserCreate()
ids = []
p.StartElementHandler = lambda n, a: ids.append((n, id(n)))
p.Parse('<d><d/><d/></d>', True)
print('interned', len(set(i for _, i in ids)) == 1)
p2 = expat.ParserCreate(intern=None)
ids2 = []
p2.StartElementHandler = lambda n, a: ids2.append((n, id(n)))
p2.Parse('<d><d/><d/></d>', True)
print('nointern-ok', len(ids2))

# clearing a handler with None
p3 = expat.ParserCreate()
out3 = []
p3.StartElementHandler = lambda n, a: out3.append('start')
p3.StartElementHandler = None
print('cleared', p3.StartElementHandler)
p3.Parse('<d/>', True)
print('afterclear', out3)

# reading handler attributes back
p4 = expat.ParserCreate()
f = lambda n, a: None
p4.EndElementHandler = f
print('readback', p4.EndElementHandler is f, p4.CommentHandler)
`)
}

// TestPyexpatDoctypeSameAsCPython compares doctype declarations and the
// xml decl standalone variants.
func TestPyexpatDoctypeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
doc = ''' + "'" + '''<?xml version="1.0"?>
<!DOCTYPE root PUBLIC "-//pub//id" "sysid" [
<!ELEMENT root ANY>
]>
<root/>''' + "'" + '''
p = expat.ParserCreate()
out = []
p.StartDoctypeDeclHandler = lambda *a: out.append(('dtstart',) + a)
p.EndDoctypeDeclHandler = lambda: out.append(('dtend',))
p.ElementDeclHandler = lambda n, m: out.append(('eldecl', n, m))
p.Parse(doc, True)
for e in out:
    print(e)

# SYSTEM id only
p = expat.ParserCreate()
out = []
p.StartDoctypeDeclHandler = lambda *a: out.append(('dtstart',) + a)
p.EndDoctypeDeclHandler = lambda: out.append(('dtend',))
p.Parse('<!DOCTYPE r SYSTEM "only-sys"><r/>', True)
print(out)

# no internal subset close
p = expat.ParserCreate()
out = []
p.StartDoctypeDeclHandler = lambda *a: out.append(a)
p.Parse('<!DOCTYPE r><r/>', True)
print(out)
`)
}

// TestPyexpatMiscSameAsCPython compares SetBase/GetBase, the reparse
// deferral API, buffer_size/used attributes and error positions for
// multi-line documents.
func TestPyexpatMiscSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat
p = expat.ParserCreate()
print('deferral', p.GetReparseDeferralEnabled())
p.SetReparseDeferralEnabled(False)
print('deferral', p.GetReparseDeferralEnabled())
p.SetReparseDeferralEnabled(True)
p.SetBase('base-uri')
print('base', p.GetBase())
p.buffer_text = True
p.buffer_size = 4096
print('sizes', p.buffer_size, p.buffer_used, p.buffer_text)
out = []
p.CharacterDataHandler = out.append
p.Parse('<d>' + 'x' * 5000 + '</d>', True)
print('large chars len', len(out[0]), len(out))
p.Parse('', True)

# error positions across newlines
for nl in ('\\n', '\\r', '\\r\\n'):
    p = expat.ParserCreate()
    try:
        p.Parse('<d>' + nl + nl + '  &bad;</d>', True)
    except expat.ExpatError as e:
        print('nl', repr(nl), e.lineno, e.offset)

# attributes of ExpatError
p = expat.ParserCreate()
try:
    p.Parse('<d></e>', True)
except expat.ExpatError as e:
    print('attrs', e.code, e.lineno, e.offset, str(e))
    print('types', type(e.code).__name__, type(e.lineno).__name__)
`)
}

// TestPyexpatElementTreeSameAsCPython compares ElementTree, minidom and
// plistlib round trips of the constructs they parse.
func TestPyexpatElementTreeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.etree.ElementTree as ET
t = ET.fromstring('<root a="1"><child x="2">text<sub/>tail</child><empty/></root>')
print(t.tag, sorted(t.attrib.items()), len(t))
print(t[0].tag, t[0].text, t[0].tail, t[1].tag)

# iterparse events
events = list(ET.iterparse(__import__('io').BytesIO(b'<r><a>1</a><b/></r>'), events=('start', 'end')))
print([(e, el.tag) for e, el in events])

# XMLPullParser
pull = ET.XMLPullParser(events=['start', 'end'])
pull.feed('<r><a>')
pull.feed('text</a></r>')
got = []
for ev, el in pull.read_events():
    got.append((ev, el.tag, el.text))
print(got)

import xml.dom.minidom as minidom
d = minidom.parseString('<root a="1"><child>text</child><!-- c --></root>')
print('dom', d.documentElement.tagName, d.documentElement.getAttribute('a'))
print('child', d.documentElement.childNodes[0].tagName, d.documentElement.childNodes[0].firstChild.data)

import plistlib
for v in ({'a': 1, 'b': 'x'}, [1, 2.5, True], 'plain'):
    print(plistlib.loads(plistlib.dumps(v)))
`)
}

// TestPyexpatParamEntitySameAsCPython compares parameter entities,
// standalone declarations and the skipped-entity path.
func TestPyexpatParamEntitySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat

# parameter entities in the internal subset
doc = '<!DOCTYPE d [<!ENTITY % pe "<!ELEMENT d ANY>">%pe;]><d/>'
for pep in (expat.XML_PARAM_ENTITY_PARSING_NEVER, expat.XML_PARAM_ENTITY_PARSING_ALWAYS, expat.XML_PARAM_ENTITY_PARSING_UNLESS_STANDALONE):
    p = expat.ParserCreate()
    p.SetParamEntityParsing(pep)
    out = []
    p.ElementDeclHandler = lambda n, m: out.append(('el', n))
    try:
        p.Parse(doc, True)
        print('pep', pep, out)
    except expat.ExpatError as e:
        print('pep', pep, 'error', e.code)

# standalone document must not use external parameter entities
for decl in ("<?xml version='1.0' standalone='yes'?>", "<?xml version='1.0' standalone='no'?>"):
    p = expat.ParserCreate()
    p.SetParamEntityParsing(expat.XML_PARAM_ENTITY_PARSING_UNLESS_STANDALONE)
    out = []
    p.ExternalEntityRefHandler = lambda *a: out.append(('extref',) + a) or 1
    p.Parse(decl + '<!DOCTYPE d [<!ENTITY % x SYSTEM "e">%x;]><d/>', True)
    print('standalone', 'yes' in decl, out)

# skipped entities: undefined general entity with a skipped handler
p = expat.ParserCreate()
out = []
p.SkippedEntityHandler = lambda n, ispe: out.append(('skip', n, ispe))
p.Parse('<!DOCTYPE d [<!ENTITY % pe "<!ENTITY ge \'text\'>">]><d>&ge;</d>', True)
print('skipped', out)

# xml decl standalone attribute reported as 1/0/-1
for decl in ("<?xml version='1.0' encoding='utf-8' standalone='yes'?>", "<?xml version='1.0' standalone='no'?>", '<?xml version="1.0"?>'):
    p = expat.ParserCreate()
    out = []
    p.XmlDeclHandler = lambda *a: out.append(a)
    p.Parse(decl + '<d/>', True)
    print('xmldecl', out)
`)
}

// TestPyexpatUnknownEncodingHandlerSameAsCPython exercises the successful
// unknown-encoding path: a single-byte codec registered at runtime.
func TestPyexpatUnknownEncodingHandlerSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import codecs, xml.parsers.expat as expat

# a single-byte encoding where byte 0x41 maps to 'X'
class MyCodecInfo:
    pass
def lookup(name):
    if name != 'my-single-byte':
        return None
    def decode(data, errors='strict'):
        return (bytes(data).replace(b'A', b'X').decode('latin-1'), len(data))
    import encodings
    def encode(data, errors='strict'):
        return (data.replace('X', 'A').encode('latin-1'), len(data))
    class C(codecs.Codec):
        def encode(self, input, errors='strict'):
            return encode(input, errors)
        def decode(self, input, errors='strict'):
            return decode(input, errors)
    return codecs.CodecInfo(encode=encode, decode=decode, name='my-single-byte')
codecs.register(lookup)

doc = b'<?xml version="1.0" encoding="my-single-byte"?><d>AAA</d>'
p = expat.ParserCreate()
out = []
p.CharacterDataHandler = out.append
p.Parse(doc, True)
print('decoded', out)
`)
}
