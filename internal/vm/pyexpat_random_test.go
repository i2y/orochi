package vm

import "testing"

// TestExpatRandomSameAsCPython parses random documents, half of them damaged,
// in several encodings and in pieces of several sizes, and compares every event
// with its position, and the error.
func TestExpatRandomSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib, random
import xml.etree.ElementTree as ET
from xml.parsers import expat

R = random.Random(20261223)
NAMES = ['b', 'c', 'd', 'a', 'item', 'x-1', 'n.b_c', 'long' * 20, 'p:a', 'p:item', 'été', '\u65e5\u672c', 'A9', 'z\xb7', 'n' * 300, 'xml:lang', 'q:un']
TEXT = ['text', ' ', '\n', '\r\n', '\r', '\t', ']', ']] ', ' >', 'é\u1234', '\u65e5' * 9, '&amp;', '&#65;', '&#x1F600;', '&e;', '&f;', 'w' * 90, '"', "'", '\x7f', '\xff', '0123456789abcdef']
BAD = ['<', '&', ']]>', '\x01', '\x00', '\ufffe', '&none;', '&#0;', '&#xD800;', '<!--', '<?', '=', '"', '</', ';', '\U0001F600', '<1>', '&#', '<![CDATA[', ':', '>', '%']

def text(quote=''):
    s = ''.join(t for t in R.choices(TEXT, k=R.randrange(6)) if t != quote)
    return s.replace('&e;', '&f;') if quote and R.random() < .98 else s

def element(depth):
    n = R.choice(NAMES)
    names = R.choices(NAMES, k=R.randrange(5) if R.random() < .5 else 0)
    if R.random() < .95: names = list(dict.fromkeys(names))
    atts = ''
    for a in names:
        q = R.choice('\'"')
        atts += R.choice([' ', '\n', '  ', '\t']) + a + R.choice(['=', ' = ', '=\n']) + q + text(q) + q
    if R.random() < .1: atts += ' xmlns:p="urn:%d"' % R.randrange(3)
    if R.random() < .05: atts += ' xmlns="urn:d"'
    atts += R.choice(['', '', ' ', '\n'])
    if depth == 0 or R.random() < .2: return '<%s%s/>' % (n, atts)
    body = ''.join(R.choice([element, element, other, other])(depth - 1) for _ in range(R.randrange(5)))
    return '<%s%s>%s</%s%s>' % (n, atts, body, n, R.choice(['', '', ' ', '\n']))

def other(depth):
    k = R.randrange(10)
    if k == 0: return '<!-- c %s-->' % R.choice(NAMES)
    if k == 1: return '<?pi %s?>' % text()
    if k == 2: return '<![CDATA[%s]]>' % R.choice(['', '<a>&', 'é]', ']]', 'r\r\ns', 'x' * 70])
    return text()

DTD = '''<!DOCTYPE a [
<!ENTITY e "ent&#x31;<b k='v'>in</b>"><!ENTITY f "plain">
<!ATTLIST a k CDATA "dflt" id ID #IMPLIED t NMTOKENS " x  y ">
<!ATTLIST item p:x CDATA "&f;" xmlns:q CDATA "urn:q">
<!ELEMENT a ANY>
]>
'''

def document():
    s = '<a xmlns:p="urn:p" xmlns:q="urn:q">' + ''.join(R.choice([element, other])(4) for _ in range(6)) + '</a>'
    if '&e;' in s or '&f;' in s or R.random() < .3: s = DTD + s
    if R.random() < .5:
        for _ in range(R.randrange(1, 3)):
            i = R.randrange(len(s))
            s = s[:i] + R.choice(BAD + ['']) + s[i + R.randrange(3):]
    return s

def encode(s):
    e = R.choice(['utf-8', 'utf-8', 'utf-8', 'utf-16', 'utf-16-le', 'utf-16-be', 'iso-8859-1', 'us-ascii', 'cp1252', 'koi8-r'])
    if not e.startswith('utf'):
        for a, b in (('été', 'ete'), ('\u65e5\u672c', 'nihon'), ('z\xb7', 'z')): s = s.replace(a, b)
    head = '' if e.startswith('utf-16') else '<?xml version="1.0" encoding="%s"?>\n' % e
    b = (head + s).encode(e, 'xmlcharrefreplace' if R.random() < .5 and not e.startswith('utf') else 'replace')
    if e == 'utf-16-le': b = b'\xff\xfe' + b
    if e == 'utf-16-be': b = b'\xfe\xff' + b
    if R.random() < .1:
        i = R.randrange(len(b))
        b = b[:i] + bytes(R.choices(range(256), k=2)) + b[i + 1:]
    return b

def events(b, size, ns, prefixes, buffered):
    p = expat.ParserCreate(None, ns)
    p.namespace_prefixes = prefixes
    p.buffer_text = buffered
    p.ordered_attributes = True
    out = []
    def handler(name):
        def f(*args):
            out.append((name, args, p.CurrentLineNumber, p.CurrentColumnNumber, p.CurrentByteIndex))
        return f
    for name in ('StartElementHandler', 'EndElementHandler', 'CharacterDataHandler', 'ProcessingInstructionHandler',
                 'CommentHandler', 'StartCdataSectionHandler', 'EndCdataSectionHandler',
                 'StartNamespaceDeclHandler', 'EndNamespaceDeclHandler', 'AttlistDeclHandler'):
        setattr(p, name, handler(name))
    error = ''
    try:
        for i in range(0, len(b), size):
            p.Parse(b[i:i + size], False)
        p.Parse(b'', True)
    except (expat.ExpatError, ValueError, LookupError) as e:
        error = (type(e).__name__, str(e), p.ErrorCode, p.ErrorLineNumber, p.ErrorColumnNumber, p.ErrorByteIndex)
    out.append((p.CurrentLineNumber, p.CurrentColumnNumber, p.CurrentByteIndex))
    return out, error

errors = 0
for n in range(700):
    b = encode(document())
    size = R.choice([1, 2, 3, 7, 64, 1000, 10**6])
    ns, prefixes, buffered = R.choice([None, ' ', '}']), R.random() < .5, R.random() < .3
    out, error = events(b, size, ns, prefixes, buffered)
    errors += error != ''
    try:
        tree = hashlib.md5(ET.tostring(ET.fromstring(b))).hexdigest()[:8]
    except (ET.ParseError, ValueError, LookupError) as e:
        tree = str(e)
    print(n, len(b), size, len(out), hashlib.md5(ascii(out).encode()).hexdigest()[:8], error, tree)
print(errors)
`)
}
