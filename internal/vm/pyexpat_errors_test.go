package vm

import "testing"

// With the empty namespace separator, a NUL, the name that expat gives with namespace_prefixes ends before the prefix: C's strings end at the NUL.
func TestPyexpatNulSeparator(t *testing.T) {
	checkSameAsCPython(t, `import pyexpat
for sep in ('', ' ', 'x', None):
    for prefixes in (False, True):
        p = pyexpat.ParserCreate(None, sep)
        p.namespace_prefixes = prefixes
        for h in ('StartElementHandler', 'EndElementHandler', 'StartNamespaceDeclHandler', 'EndNamespaceDeclHandler', 'AttlistDeclHandler'):
            setattr(p, h, lambda *a, h=h: print(sep, prefixes, h, a))
        p.Parse(b'<!DOCTYPE p:a [<!ATTLIST p:a p:z CDATA "d">]><p:a xmlns:p="u" p:x="1" y="2" xml:lang="e"><b xmlns="v" p:k="2"/><p:c/></p:a>', True)
        print(sorted(map(str, p.intern)))
    p = pyexpat.ParserCreate(None, sep)
    try: p.Parse(b'<a xmlns:p="u" xmlns:q="u" p:x="" q:x=""/>', True)
    except pyexpat.ExpatError as e: print(sep, e)
`)
}

// Parse() after an error: the parser stays before the token with the error, except after a CDATA or ignored section that ended in the same call (nextPtr of doCdataSection and doIgnoreSection), so the error is raised again, with the positions that C computes.
func TestPyexpatParseAfterError(t *testing.T) {
	checkSameAsCPython(t, `import pyexpat
docs = [b'<a>&nope</a>', b'<a><b></c>', b'<?xml version="1.x"?><a/>', b'<a>\n<b/><![CDATA[c]]>\n</b>', b'<a><![CDATA[c]]>text<![CDATA[]]>&undef;</a>',
        b'<a></a>\nzz', b'<!DOCTYPE a [<!ENTITY e "&#x;">]><a/>', b'<!DOCTYPE a [<!ENTITY e "<![CDATA[x]]></b>">]><a>\n&e;</a>', b'<a>\xff', b'zz', b'',
        '<?xml version="1.0" encoding="utf-16"?><a>&undef;</a>'.encode('utf-16')]
def positions(p):
    return p.ErrorCode, p.ErrorLineNumber, p.ErrorColumnNumber, p.ErrorByteIndex, p.CurrentLineNumber, p.CurrentColumnNumber, p.CurrentByteIndex
for doc in docs:
    for cut in (0, 3, len(doc) // 2):
        for more in (b'', b'<z/>', b'more text here, and more'):
            for final in (False, True):
                for encoding in (None, 'nope'):
                    p = pyexpat.ParserCreate(encoding)
                    p.StartCdataSectionHandler = lambda: print('  cdata', positions(p))
                    print(doc, cut, more, final, encoding)
                    for data, end in ((doc[:cut], False), (doc[cut:], final), (more, False), (more, final), (more, True)):
                        try: r = p.Parse(data, end)
                        except Exception as e: r = type(e).__name__, str(e)
                        print(' ', r, positions(p))
# The external subset and an external parameter entity: ignored sections, and an entity value.
for sub in (b'<![IGNORE[ x ]]>\n<!ENTITY e "&#x;">', b'<![IGNORE[ x ]]><!ENTITY e "v">\n<x', b'<?xml version="1.0" encoding="utf-8"?>\n<x', b'\xef\xbb\xbf\n<x', b'\xef\xbb\xbfvalue', b'<![IGNORE[ x'):
    for doc in (b'<!DOCTYPE a SYSTEM "s"><a/>', b'<!DOCTYPE a [<!ENTITY % p SYSTEM "s"> %p; ]><a/>', b'<!DOCTYPE a SYSTEM "s" [<!ENTITY % p SYSTEM "s">]><a/>'):
        for cut in (0, 4, 18):
            p = pyexpat.ParserCreate()
            p.SetParamEntityParsing(pyexpat.XML_PARAM_ENTITY_PARSING_ALWAYS)
            def ext(context, base, sysid, pubid):
                s = p.ExternalEntityParserCreate(context)
                for data, end in ((sub[:cut], False), (sub[cut:], False), (b'', False), (b'', True), (b'', True)):
                    try: r = s.Parse(data, end)
                    except pyexpat.ExpatError as e: r = str(e)
                    print('  ext', r, positions(s))
                return 1
            p.ExternalEntityRefHandler = ext
            print(sub, doc, cut)
            try: print(p.Parse(doc, True))
            except pyexpat.ExpatError as e: print(e)
`)
}

// A handler that is removed, or ordered_attributes that changes, while the arguments of the handler are made. CPython 3.14.6 crashes in all of them.
func TestPyexpatHandlerRemoved(t *testing.T) {
	out, stderr, status := runOrochi(`import pyexpat
class Key(str):
    __hash__ = str.__hash__
    def __eq__(self, other):
        if actions: actions.pop()()
        return str.__eq__(self, other)
def run(name, action, handlers, text=False):
    p = pyexpat.ParserCreate(intern={Key('aa'): 'aa', Key('bb'): 'bb'})
    got = []
    p.buffer_text = True
    for h in handlers:
        setattr(p, h, lambda *a, h=h: got.append(h))
    if text:
        p.CharacterDataHandler = lambda s: action(p)
    else:
        actions.append(lambda: action(p))
    print(name, p.Parse(b'<!DOCTYPE aa [<!ELEMENT aa ANY>]><aa bb="1">text<?bb x?><dd/></aa>', True), got)
actions = []
def remove(*names):
    def action(p):
        for n in names: setattr(p, n, None)
    return action
run('start', remove('StartElementHandler'), ['StartElementHandler', 'EndElementHandler'])
run('ordered', lambda p: setattr(p, 'ordered_attributes', True), ['StartElementHandler'])
run('element', remove('ElementDeclHandler'), ['ElementDeclHandler', 'StartElementHandler'])
run('instruction', remove('ProcessingInstructionHandler'), ['ProcessingInstructionHandler', 'EndElementHandler'], True)
`)
	want := "start 1 ['EndElementHandler', 'EndElementHandler']\n" +
		"ordered 1 ['StartElementHandler', 'StartElementHandler']\n" +
		"element 1 ['StartElementHandler', 'StartElementHandler']\n" +
		"instruction 1 ['EndElementHandler', 'EndElementHandler']\n"
	if status != 0 || out != want {
		t.Errorf("status %d\n%s\n%.3000s", status, out, stderr)
	}
}
