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
# The features of the expat that CPython links depend on its version and
# build (orochi's is the vendored 2.11.0): compare the stable ones.
print(sorted(k for k, v in expat.features if k in ('XML_DTD', 'XML_NS', 'XML_CONTEXT_BYTES')))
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
doc = '''<?xml version="1.0"?>
<!DOCTYPE root PUBLIC "-//pub//id" "sysid" [
<!ELEMENT root ANY>
]>
<root/>'''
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
try:
    p.Parse('', True)
except expat.ExpatError as e:
    print('after the end', e, e.code)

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
for dtd in ('[<!ENTITY % pe "<!ENTITY ge \'text\'>">]', '[<!ENTITY % pe "<!ENTITY ge \'text\'>"> %pe;]', 'SYSTEM "x"', 'SYSTEM "x" [%pe;]'):
    p = expat.ParserCreate()
    out = []
    p.SkippedEntityHandler = lambda n, ispe: out.append(('skip', n, ispe))
    p.CharacterDataHandler = lambda s: out.append(s)
    try:
        p.Parse('<!DOCTYPE d ' + dtd + '><d>&ge;</d>', True)
    except expat.ExpatError as e:
        print(e)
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
// unknown-encoding path: a single-byte codec registered at runtime. Expat
// accepts the map of an unknown encoding only if the ASCII characters that
// XML gives a meaning map to themselves, so the codec changes a byte above
// 0x7f: 0xa4 decodes to the euro sign instead of the currency sign. The
// search function takes the name in the forms of CPython 3.15
// ('my-single-byte') and 3.14 ('my_single_byte'), whose codec registries
// normalize it differently.
func TestPyexpatUnknownEncodingHandlerSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import codecs, xml.parsers.expat as expat

def lookup(name):
    if name not in ('my-single-byte', 'my_single_byte'):
        return None
    def decode(data, errors='strict'):
        return (bytes(data).decode('latin-1').replace('\xa4', '\u20ac'), len(data))
    def encode(data, errors='strict'):
        return (data.replace('\u20ac', '\xa4').encode('latin-1'), len(data))
    return codecs.CodecInfo(encode=encode, decode=decode, name='my-single-byte')
codecs.register(lookup)

doc = b'<?xml version="1.0" encoding="my-single-byte"?><d a="\xa4x">A\xa4B\xe9</d>'
p = expat.ParserCreate()
out = []
p.StartElementHandler = lambda name, attrs: out.append((name, attrs))
p.CharacterDataHandler = out.append
p.Parse(doc, True)
print('decoded', ascii(out))

# A map in which an ASCII character of XML's syntax is changed is refused.
def bad_lookup(name):
    if name not in ('bad-single-byte', 'bad_single_byte'):
        return None
    def decode(data, errors='strict'):
        return (bytes(data).replace(b'A', b'X').decode('latin-1'), len(data))
    return codecs.CodecInfo(encode=None, decode=decode, name='bad-single-byte')
codecs.register(bad_lookup)
p = expat.ParserCreate()
try:
    p.Parse(b'<?xml version="1.0" encoding="bad-single-byte"?><d>A</d>', True)
except expat.ExpatError as e:
    print('refused', e.code, expat.ErrorString(e.code))
`)
}

// TestPyexpatArgumentsSameAsCPython compares the argument handling of the
// methods and the module function, which follows the Argument Clinic
// output of pyexpat.c: positional-only parameters, the str converter's
// messages, the integer and float converters of the setters, and the
// deletion of attributes.
func TestPyexpatArgumentsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat

def t(label, f):
    try:
        r = f()
        print(label, "->", repr(r))
    except BaseException as e:
        print(label, "!!", type(e).__name__, e)

p = expat.ParserCreate()
t("Parse kw isfinal", lambda: p.Parse(b"<a/>", isfinal=True))
p = expat.ParserCreate()
t("Parse no args", lambda: p.Parse())
t("Parse 3 args", lambda: p.Parse(b"<a/>", True, 1))
t("Parse int", lambda: p.Parse(5))
t("Parse None", lambda: p.Parse(None))
p = expat.ParserCreate()
t("Parse isfinal obj", lambda: p.Parse(b"<a/>", [1]))
p = expat.ParserCreate()
t("Parse surrogate str", lambda: p.Parse("<a>\ud800</a>"))
t("ParseFile noargs", lambda: p.ParseFile())
t("ParseFile 2", lambda: p.ParseFile(1, 2))
t("ParseFile int", lambda: p.ParseFile(1))
t("SetBase int", lambda: p.SetBase(1))
t("SetBase none", lambda: p.SetBase())
t("SetBase nul", lambda: p.SetBase("a\0b"))
t("SetBase ok", lambda: (p.SetBase("http://x/"), p.GetBase()))
t("GetBase args", lambda: p.GetBase(1))
t("EEPC no args", lambda: p.ExternalEntityParserCreate())
t("EEPC int", lambda: p.ExternalEntityParserCreate(1))
t("EEPC None", lambda: type(p.ExternalEntityParserCreate(None)).__name__)
t("EEPC None None", lambda: p.ExternalEntityParserCreate(None, None))
t("EEPC kw", lambda: p.ExternalEntityParserCreate(context=None))
t("EEPC nul", lambda: p.ExternalEntityParserCreate("a\0b"))
t("EEPC enc int", lambda: p.ExternalEntityParserCreate("a", 3))
t("EEPC enc nul", lambda: p.ExternalEntityParserCreate("a", "a\0"))
t("EEPC 3", lambda: p.ExternalEntityParserCreate("a", "utf-8", 3))
t("UFDTD", lambda: p.UseForeignDTD())
t("UFDTD 0", lambda: p.UseForeignDTD(0))
t("UFDTD 2", lambda: p.UseForeignDTD(1, 2))
t("UFDTD kw", lambda: p.UseForeignDTD(flag=1))
t("UFDTD list", lambda: p.UseForeignDTD([]))

for nm in ["SetBillionLaughsAttackProtectionActivationThreshold", "SetAllocTrackerActivationThreshold"]:
    f = getattr(p, nm)
    t(nm + " none", lambda: f())
    t(nm + " -1", lambda: f(-1))
    t(nm + " 1.5", lambda: f(1.5))
    t(nm + " str", lambda: f("1"))
    t(nm + " 2**64", lambda: f(2**64))
    t(nm + " 2**64-1", lambda: f(2**64 - 1))
    t(nm + " True", lambda: f(True))
    t(nm + " 2", lambda: f(1, 2))
    t(nm + " kw", lambda: f(threshold=1))
    class I:
        def __index__(self): return 5
    t(nm + " index", lambda: f(I()))
for nm in ["SetBillionLaughsAttackProtectionMaximumAmplification", "SetAllocTrackerMaximumAmplification"]:
    f = getattr(p, nm)
    t(nm + " none", lambda: f())
    t(nm + " 0.5", lambda: f(0.5))
    t(nm + " nan", lambda: f(float("nan")))
    t(nm + " inf", lambda: f(float("inf")))
    t(nm + " 2", lambda: f(2))
    t(nm + " str", lambda: f("a"))
    t(nm + " big", lambda: f(10**400))
    t(nm + " 1e39", lambda: f(1e39))
    t(nm + " kw", lambda: f(max_factor=2))
    class FL:
        def __float__(self): return 3.0
    t(nm + " __float__", lambda: f(FL()))
t("SRDE none", lambda: p.SetReparseDeferralEnabled())
t("SRDE 0", lambda: (p.SetReparseDeferralEnabled(0), p.GetReparseDeferralEnabled()))
t("SRDE kw", lambda: p.SetReparseDeferralEnabled(enabled=1))
t("GRDE args", lambda: p.GetReparseDeferralEnabled(1))

for a in ["buffer_text", "buffer_size", "buffer_used", "namespace_prefixes", "ordered_attributes",
          "specified_attributes", "intern", "ErrorCode", "StartElementHandler", "CharacterData"]:
    t("get " + a, lambda: getattr(p, a))
    def d():
        delattr(p, a)
    t("del " + a, d)
for a, v in [("buffer_size", 0), ("buffer_size", -1), ("buffer_size", "x"), ("buffer_size", 2**31),
             ("buffer_size", 2**70), ("buffer_size", 1.5), ("buffer_text", []), ("buffer_used", 1),
             ("intern", {}), ("ErrorCode", 1), ("nonexist", 1), ("StartElementHandler", 5),
             ("namespace_prefixes", "a"), ("ordered_attributes", None), ("specified_attributes", 1)]:
    def s():
        setattr(p, a, v); return getattr(p, a)
    t("set %s=%r" % (a, v if not isinstance(v, int) or v < 1000 else "big"), s)

t("ErrorString 1", lambda: expat.ErrorString(1))
t("ErrorString 0", lambda: expat.ErrorString(0))
t("ErrorString 99", lambda: expat.ErrorString(99))
t("ErrorString -1", lambda: expat.ErrorString(-1))
t("ErrorString str", lambda: expat.ErrorString("a"))
t("ErrorString float", lambda: expat.ErrorString(1.0))
t("ErrorString big", lambda: expat.ErrorString(2**70))
t("ErrorString kw", lambda: expat.ErrorString(code=1))
t("ErrorString 2**32+2", lambda: expat.ErrorString(2**32 + 2))

t("PC nul sep", lambda: expat.ParserCreate(None, "a\0"))
t("PC nul enc", lambda: expat.ParserCreate("a\0"))
t("PC long sep", lambda: expat.ParserCreate(None, "ab"))
t("PC int enc", lambda: expat.ParserCreate(1))
t("PC int sep", lambda: expat.ParserCreate(None, 1))
t("PC kw", lambda: type(expat.ParserCreate(encoding="utf-8", namespace_separator=" ")).__name__)
t("PC empty sep", lambda: type(expat.ParserCreate(None, "")).__name__)
t("PC 3", lambda: expat.ParserCreate(None, None, 1))
t("PC intern", lambda: expat.ParserCreate(None, None, {}).intern)
t("PC intern bad", lambda: expat.ParserCreate(None, None, 1))
print(expat.ParserCreate.__doc__)
print(expat.ErrorString.__doc__)
print(p.Parse.__doc__)
print(p.ExternalEntityParserCreate.__doc__)
print(p.SetBillionLaughsAttackProtectionMaximumAmplification.__doc__)
import inspect
for f in (expat.ParserCreate, p.Parse, p.ExternalEntityParserCreate, expat.ErrorString,
          p.SetBillionLaughsAttackProtectionMaximumAmplification, p.UseForeignDTD, p.SetBase):
    try:
        print("sig", inspect.signature(f))
    except ValueError:
        print("sig: ValueError")
`)
}

// TestPyexpatHandlerTracebackSameAsCPython compares the frame that
// _PyTraceback_Add puts in the traceback of an exception of a handler: its
// function, its file and its line in pyexpat.c, for every kind of handler.
func TestPyexpatHandlerTracebackSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import traceback, sys
from xml.parsers import expat

def run(name, data, **kw):
    p = expat.ParserCreate(**kw)
    def h(*a):
        raise RuntimeError("x")
    if name == "SkippedEntityHandler":
        p.SetParamEntityParsing(expat.XML_PARAM_ENTITY_PARSING_ALWAYS)
    setattr(p, name, h)
    try:
        p.Parse(data, True)
    except RuntimeError:
        tb = sys.exc_info()[2]
        es = traceback.extract_tb(tb)
        return [(f.name, f.filename.rsplit("/", 1)[-1], f.lineno) for f in es[1:2]], tb.tb_next.tb_frame.f_code.co_firstlineno, tb.tb_next.tb_frame.f_globals, len(es)
    return None

cases = [
 ("StartElementHandler", b"<a/>", {}),
 ("EndElementHandler", b"<a/>", {}),
 ("ProcessingInstructionHandler", b"<a/><?x y?>", {}),
 ("CharacterDataHandler", b"<a>t</a>", {}),
 ("UnparsedEntityDeclHandler", b"<!DOCTYPE a [<!ENTITY e SYSTEM 's' NDATA n>]><a/>", {}),
 ("NotationDeclHandler", b"<!DOCTYPE a [<!NOTATION n SYSTEM 's'>]><a/>", {}),
 ("StartNamespaceDeclHandler", b"<a xmlns:p='u'/>", {"namespace_separator": " "}),
 ("EndNamespaceDeclHandler", b"<a xmlns:p='u'/>", {"namespace_separator": " "}),
 ("CommentHandler", b"<a/><!--c-->", {}),
 ("StartCdataSectionHandler", b"<a><![CDATA[x]]></a>", {}),
 ("EndCdataSectionHandler", b"<a><![CDATA[x]]></a>", {}),
 ("DefaultHandler", b"<a/>", {}),
 ("DefaultHandlerExpand", b"<a/>", {}),
 ("NotStandaloneHandler", b"<?xml version='1.0' standalone='no'?><!DOCTYPE a SYSTEM 's'><a/>", {}),
 ("ExternalEntityRefHandler", b"<!DOCTYPE a [<!ENTITY e SYSTEM 's'>]><a>&e;</a>", {}),
 ("StartDoctypeDeclHandler", b"<!DOCTYPE a><a/>", {}),
 ("EndDoctypeDeclHandler", b"<!DOCTYPE a><a/>", {}),
 ("EntityDeclHandler", b"<!DOCTYPE a [<!ENTITY e 'v'>]><a/>", {}),
 ("XmlDeclHandler", b"<?xml version='1.0'?><a/>", {}),
 ("ElementDeclHandler", b"<!DOCTYPE a [<!ELEMENT a EMPTY>]><a/>", {}),
 ("AttlistDeclHandler", b"<!DOCTYPE a [<!ATTLIST a x CDATA #IMPLIED>]><a/>", {}),
 ("SkippedEntityHandler", b"<!DOCTYPE a SYSTEM 's'><a>&e;</a>", {}),
]
for name, data, kw in cases:
    print(name, run(name, data, **kw))

# The first handler's exception stops the parser: nothing else is called.
p = expat.ParserCreate()
seen = []
def start(name, attrs):
    seen.append(name)
    raise ValueError(name)
p.StartElementHandler = start
p.EndElementHandler = lambda n: seen.append("end " + n)
try:
    p.Parse(b"<a><b/></a>", True)
except ValueError as e:
    print("stopped", e, seen)
`)
}

// TestPyexpatReviewFixesSameAsCPython compares documents whose errors and
// events depend on details of expat's tokenizer and prolog processing that
// a differential fuzzer found different from CPython's: the position of
// the error of a bad XML declaration or public identifier, the colon of
// a namespace-aware parser in a single-byte encoding that expat does not
// know, and the parameter flag of an entity declaration.
func TestPyexpatReviewFixesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
from xml.parsers import expat

def parse(data, ns=None, enc=None, **handlers):
    p = expat.ParserCreate(enc, ns)
    for k, v in handlers.items():
        setattr(p, k, v)
    out = []
    p.EntityDeclHandler = lambda *a: out.append(("entity", a))
    p.StartElementHandler = lambda n, a: out.append(("start", n))
    p.EndElementHandler = lambda n: out.append(("end", n))
    try:
        p.Parse(data, True)
        r = "ok"
    except expat.ExpatError as e:
        r = (e.code, e.lineno, e.offset, str(e))
    return r, p.ErrorCode, p.ErrorLineNumber, p.ErrorColumnNumber, p.ErrorByteIndex, out

docs = [
 b"<?xml ?><a/>",
 b"<?xml version='1.0' ?><a/>",
 b"<?xml version='1.0' encoding ?><a/>",
 b"<?xml version='1.0' encoding='x' standalone='maybe'?><a/>",
 b"<?xml version='1.0' encoding='x' standalone='yes' junk?><a/>",
 b"<?xml version=\"1.0'?><a/>",
 b"<!DOCTYPE a PUBLIC 'bad\x01id' 's'><a/>",
 b"<!DOCTYPE a PUBLIC 'ok id' 's'><a/>",
 b"<!DOCTYPE a PUBLIC 'bad^id' 's'><a/>",
 b"<!DOCTYPE a [<!ENTITY e PUBLIC 'p^q' 's'>]><a/>",
 b"<!DOCTYPE a [<!NOTATION n PUBLIC 'p^q'>]><a/>",
 b"<!DOCTYPE a [<!ENTITY e PUBLIC 'p\x01q' 's'>]><a/>",
 b"<!DOCTYPE a [<!NOTATION n PUBLIC 'p\x01q'>]><a/>",
 b"<!DOCTYPE a [<!ENTITY % pe SYSTEM 'p.ent'>]><a/>",
 b"<!DOCTYPE a [<!ENTITY % pe 'v'><!ENTITY e 'v'>]><a/>",
 b"<!DOCTYPE a [<!ENTITY % pe PUBLIC 'pub' 'p.ent'><!ENTITY e SYSTEM 's.ent'>]><a/>",
]
for d in docs:
    print(d, parse(d))
    print(d, parse(d, ns=" "))

# Predefined entity references count one byte of expansion without being
# checked themselves: with a factor of 1 and no activation threshold the
# breach shows at the token after the reference.
for amp in (1.0, 1.5, 2.0):
    for d in (b"<r>more &amp; &lt; &#65; x</r>", b"<r a='&amp; &lt;'>t &gt;</r>", b"<r>&amp;&amp;&amp;</r>"):
        p = expat.ParserCreate()
        p.SetBillionLaughsAttackProtectionActivationThreshold(0)
        p.SetBillionLaughsAttackProtectionMaximumAmplification(amp)
        out = []
        p.CharacterDataHandler = out.append
        p.StartElementHandler = lambda n, a: out.append((n, a))
        try:
            p.Parse(d, True)
            r = "ok"
        except expat.ExpatError as e:
            r = (e.code, e.lineno, e.offset)
        print(amp, d, r, out)

# A single-byte encoding that expat does not know, with and without
# namespace processing: the colon must stay a colon.
for enc in ("latin-1", "koi8-r", "cp1252", "iso-8859-15"):
    for body in ("<a/>a:", "<a:b xmlns:a='u'/>", "<a xmlns:a='u'><a:b/>:</a>", "<:a/>", "<a:/>", "<a:b:c/>"):
        d = ("<?xml version='1.0' encoding='%s'?>" % enc + body).encode("latin-1")
        print(enc, body, parse(d, ns=" "))
        print(enc, body, parse(d))

# The default handler of a parser that converts its input moves the start of
# the event to the end of what it reported, also for a partial line break
# at the end of the document.
def go(doc, ns, dflt, dexp, mode):
    p = expat.ParserCreate(None, ns)
    ev = []
    if dflt: p.DefaultHandler = lambda d: ev.append(("D", d))
    if dexp: p.DefaultHandlerExpand = lambda d: ev.append(("DE", d))
    p.StartElementHandler = lambda n, a: ev.append(("S", n))
    try:
        if mode == "whole":
            p.Parse(doc, True)
        elif mode == "split":
            p.Parse(doc[:-1], False)
            p.Parse(doc[-1:], True)
        else:
            for i in range(len(doc)):
                p.Parse(doc[i:i+1], False)
            p.Parse(b"", True)
        r = "ok"
    except expat.ExpatError as e:
        r = str(e)
    return r, (p.CurrentLineNumber, p.CurrentColumnNumber, p.CurrentByteIndex), ev

for decl in (b"", b"<?xml version='1.0' encoding='ISO-8859-1'?>", b"<?xml version='1.0' encoding='UTF-8'?>"):
    for tail in (b"\r", b"\n", b" \r", b"\r\n"):
        for ns in (None, "!"):
            for dflt, dexp in ((1, 0), (0, 1), (1, 1)):
                for mode in ("whole", "split", "chunks"):
                    print(decl[-12:], tail, ns, dflt, dexp, mode, go(decl + b"<r>x</r>" + tail, ns, dflt, dexp, mode))
`)
}

// TestPyexpatFirstChunkSameAsCPython feeds documents in pieces, so that the
// first piece is parsed where it lies and the position and the byte index
// of the events, of the end of each piece and of the errors depend on what
// expat keeps of it. It also feeds a long token in pieces of several sizes,
// where the sizes of expat's buffers decide when a partial token is
// scanned again.
func TestPyexpatFirstChunkSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
from xml.parsers import expat

def feed(pieces, ns=None, deferral=True, dflt=False):
    p = expat.ParserCreate(None, ns)
    p.buffer_text = False
    ev = []
    def pos():
        return (p.CurrentLineNumber, p.CurrentColumnNumber, p.CurrentByteIndex)
    p.StartElementHandler = lambda n, a: ev.append(("S", n, pos()))
    p.EndElementHandler = lambda n: ev.append(("E", n, pos()))
    p.CharacterDataHandler = lambda d: ev.append(("C", len(d), pos()))
    p.CommentHandler = lambda d: ev.append(("#", d, pos()))
    p.ProcessingInstructionHandler = lambda t, d: ev.append(("P", t, pos()))
    p.EntityDeclHandler = lambda *a: ev.append(("ENT", a[0], pos()))
    if dflt:
        p.DefaultHandler = lambda d: ev.append(("D", len(d), pos()))
    if not deferral:
        p.SetReparseDeferralEnabled(False)
    ends = []
    r = "ok"
    try:
        for i, piece in enumerate(pieces):
            p.Parse(piece, i == len(pieces) - 1)
            ends.append((len(ev), pos()))
    except expat.ExpatError as e:
        r = (e.code, e.lineno, e.offset)
        ends.append(("err", r, p.ErrorLineNumber, p.ErrorColumnNumber, p.ErrorByteIndex, pos()))
    return r, ends, ev

docs = [
    b"<?xml version='1.0'?>\n<!DOCTYPE a [<!ENTITY e 'v&#65;w'>]>\r\n<a x='1'>t<!--c--><?pi d?>&e;\r<b/>\n\xc3\xa9</a>\n",
    b"<a>\r\n\r\n<b>text</b>\r\n</a>\r",
    b"<a><b></a>",
    b"<a>\xc3\xa9\xff</a>",
    b"<a>&nope;</a>",
    b"<a x='1' x='2'/>",
    b"<a>t</a><b/>",
    b"<a>\n  <b>\n  </c>\n</a>",
]
for d in docs:
    for ns in (None, " "):
        for cut in range(len(d) + 1):
            for dflt in (False, True):
                print(d[:8], ns, cut, dflt, feed([d[:cut], d[cut:]], ns, True, dflt))
        for cut in range(1, len(d), 5):
            print(d[:8], ns, "three", cut, feed([d[:cut], d[cut:cut + 3], d[cut + 3:]], ns))
        print(d[:8], ns, "bytes", feed([d[i:i + 1] for i in range(len(d))], ns))

# Long tokens in pieces of several sizes, with deferral on and off.
big = [
    b"<a>" + b"x" * 5000 + b"</a>",
    b"<a>" + b"<b>" + b"y" * 3000 + b"</b>" * 1 + b"<!--" + b"z" * 2500 + b"--></a>",
    b"<a x='" + b"v" * 4000 + b"'>t</a>",
    b"<!-- " + b"c" * 1500 + b" --><a/>",
]
for d in big:
    for size in (1, 7, 100, 513, 1000, 1024, 1025, 2000, 2047, 2048, 2049, 3000, 4096):
        for deferral in (True, False):
            pieces = [d[i:i + size] for i in range(0, len(d), size)]
            print(len(d), size, deferral, feed(pieces, None, deferral))
`)
}

// TestViewsOfPartOfABuffer checks the functions that take a bytes-like object
// with a memoryview of a part of a longer one, of which they take the part
// only.
func TestViewsOfPartOfABuffer(t *testing.T) {
	checkSameAsCPython(t, `
import array, _pickle, pickle, pyexpat, _elementtree, sqlite3, marshal, zlib, _bz2, _lzma, io
def t(name, f, data, *rest):
    data = bytes(data)
    n = len(data) + 16
    whole = b'<<<<<<<<' + data + b'>' * (8 + -n % 8)
    for exporter in whole, bytearray(whole), array.array('B', whole), array.array('Q', whole):
        view = memoryview(exporter)
        view = view.cast('B')[8:8 + len(data)] if view.itemsize > 1 else view[8:8 + len(data)]
        try: r = f(view, *rest)
        except Exception as e: r = type(e).__name__, str(e)
        print(name, type(exporter).__name__, r)
def expat(data, *cut):
    out = []
    p = pyexpat.ParserCreate()
    p.StartElementHandler = lambda *a: out.append(a)
    p.CharacterDataHandler = out.append
    p.Parse(data[:len(data) // 2])
    return out, p.Parse(data[len(data) // 2:], True)
t('expat', expat, b'<a b="c">d<e/></a>')
t('expat cut', expat, b'<a b="c">d<e/>')
t('expat empty', expat, b'')
def element(data):
    p = _elementtree.XMLParser()
    p.feed(data[:5]); p.feed(data[5:])
    return p.close().tag
t('XMLParser', element, b'<a b="c">d<e/></a>')
class File:
    def __init__(self, data): self.data = data
    def read(self, n):
        r, self.data = self.data[:n], self.data[n:]
        return r
    def readline(self): return self.read(5)
class File2(File):
    def readinto(self, b):
        r = self.read(len(b))
        b[:len(r)] = r
        return len(r)
for data in pickle.dumps([1, 'abc', b'x' * 9]), pickle.dumps([1, 'abc'], 0), pickle.dumps(b'y' * 300)[:-9], b'':
    t('loads', _pickle.loads, data)
    t('load', lambda v: _pickle.load(File(v)), data)
    t('load readinto', lambda v: _pickle.Unpickler(File2(v)).load(), data)
t('PickleBuffer', lambda v: _pickle.loads(_pickle.dumps(pickle.PickleBuffer(v), 5)), b'abcdefgh')
def outofband(v):
    buffers = []
    d = _pickle.dumps(pickle.PickleBuffer(v), 5, buffer_callback=buffers.append)
    return bytes(_pickle.loads(d, buffers=buffers)), bytes(_pickle.loads(d, buffers=[v]))
t('out of band', outofband, b'abcdefgh')
con = sqlite3.connect(':memory:')
con.create_function('f', 0, lambda: value)
con.execute('create table t(a)')
con.execute('insert into t values (zeroblob(8))')
con.commit()
def query(v):
    global value
    value = v
    return con.execute('select ?, f(), hex(f())', (v,)).fetchone()
t('parameter', query, b'abcdefgh')
def blob(v):
    with con.blobopen('t', 'a', 1) as b:
        b.write(v[:4]); b[4:8] = v[4:]
        b.seek(0)
        return b.read()
t('blob', blob, b'abcdefgh')
def deserialize(v):
    c = sqlite3.connect(':memory:')
    c.deserialize(v)
    r = c.execute('select a from t').fetchall(), len(c.serialize())
    c.close()
    return r
t('deserialize', deserialize, con.serialize())
con.close()
t('marshal', marshal.loads, marshal.dumps([1, 'abc', b'x' * 9]))
t('marshal cut', marshal.loads, marshal.dumps([1, 'abc', b'x' * 9])[:-3])
t('zlib', lambda v: zlib.decompress(zlib.compress(v)) + zlib.crc32(v).to_bytes(4) + zlib.adler32(v).to_bytes(4), b'abcdefgh')
t('decompress', lambda v: zlib.decompressobj().decompress(v), zlib.compress(b'abcdefgh'))
t('bz2', lambda v: (lambda c: c.compress(v) + c.flush())(_bz2.BZ2Compressor()), b'abcdefgh')
t('bz2 decompress', lambda v: (lambda d: (d.decompress(v), d.eof, d.unused_data))(_bz2.BZ2Decompressor()), (lambda c: c.compress(b'q' * 9) + c.flush())(_bz2.BZ2Compressor()))
t('lzma', lambda v: (lambda c: c.compress(v) + c.flush())(_lzma.LZMACompressor()), b'abcdefgh')
t('lzma decompress', lambda v: (lambda d: (d.decompress(v), d.eof, d.unused_data))(_lzma.LZMADecompressor()), (lambda c: c.compress(b'q' * 9) + c.flush())(_lzma.LZMACompressor()))
`)
}
