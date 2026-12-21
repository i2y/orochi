package vm

import "testing"

// Differential tests against CPython 3.15 of the changes of 3.15 to the CJK
// codecs (Modules/cjkcodecs) and to pyexpat.

// A modifier above U+FFFF of a pair is not truncated to 16 bits: big5hkscs, the JIS X 0213 codecs and ISO-2022-JP-3 and -2004 (_codecs_hk.c, cjkcodecs.h and _codecs_iso2022.c), with every error handler and incremental encoders.
func TestPy315CJKNonBMPModifier(t *testing.T) {
	checkSameAsCPython(t, `import codecs, io
def t(label, f):
    try: print(label, 'OK', repr(f()))
    except BaseException as e: print(label, type(e).__name__, e)
for enc, s in [('big5hkscs','Ê\U00010304'),('big5hkscs','Ê\U00020000'),('big5hkscs','ê\U00010304'),('big5hkscs','Ê̄'),('big5hkscs','Ê\U0001030c'),
               ('euc_jisx0213','か\U0001309a'),('euc_jisx0213','か\U00020000'),('euc_jisx0213','か゚'),('euc_jisx0213','か'),
               ('shift_jisx0213','か\U0001309a'),('shift_jisx0213','か\U00020000'),('shift_jisx0213','か゚'),
               ('iso2022_jp_3','か\U0001309a'),('iso2022_jp_3','か\U00020000'),('iso2022_jp_3','か゚'),
               ('iso2022_jp_2004','か\U0001309a'),('iso2022_jp_2004','か\U00020000'),('iso2022_jp_2004','か゚'),
               ('iso2022_jp_2004','æ\U00010300'),('euc_jisx0213','æ\U00010300'),('euc_jisx0213','˩˥')]:
    for err in ['strict','replace','ignore','backslashreplace','xmlcharrefreplace']:
        t(f'{enc} {s!r} {err}', lambda: s.encode(enc, err))
        enc_ = codecs.getincrementalencoder(enc)(err)
        t(f'inc {enc} {s!r} {err}', lambda: [enc_.encode(c) for c in s] + [enc_.encode('', True)])
        enc_ = codecs.getincrementalencoder(enc)(err)
        t(f'incfull {enc} {s!r} {err}', lambda: enc_.encode(s, True))
`)
}

// An escape sequence designates a charset only to a plane that the codec has it in, and ASCII only to G0 (iso2022processesc).
func TestPy315CJKISO2022Designation(t *testing.T) {
	checkSameAsCPython(t, `import codecs, io
def t(label, f):
    try: print(label, 'OK', repr(f()))
    except BaseException as e: print(label, type(e).__name__, e)
seqs = [b'\x1b)B', b'\x1b(B', b'\x1b$)B', b'\x1b$(B', b'\x1b$)C', b'\x1b$(D', b'\x1b)I', b'\x1b(J', b'\x1b$@', b'\x1b$B', b'\x1b.A', b'\x1b.F', b'\x1b$)A', b'\x1b$(O', b'\x1b$(Q', b'\x1b$)D', b'\x1b)J',b'\x1b(I', b'\x1b$(P', b'\x1b&@\x1b$B']
for enc in ['iso2022_jp','iso2022_jp_1','iso2022_jp_2','iso2022_jp_2004','iso2022_jp_3','iso2022_jp_ext','iso2022_kr']:
    for sq in seqs:
        for err in ['strict','replace','ignore']:
            t(f'{enc} {sq!r} {err}', lambda: (sq+b'a').decode(enc, err))
            t(f'{enc} {sq!r}+ {err}', lambda: (sq+b'\x0e!!\x0f').decode(enc, err))
        d = codecs.getincrementaldecoder(enc)('replace')
        t(f'inc {enc} {sq!r}', lambda: ([d.decode(bytes([c])) for c in sq+b'a'], d.getstate()))
`)
}

// The reset functions of the ISO-2022 and HZ codecs call the init functions: getstate() after reset() or a final flush, and the stream reader and writer.
func TestPy315CJKISO2022Reset(t *testing.T) {
	checkSameAsCPython(t, `import codecs, io
def t(label, f):
    try: print(label, 'OK', repr(f()))
    except BaseException as e: print(label, type(e).__name__, e)
for enc in ['iso2022_jp','iso2022_jp_2','iso2022_jp_3','iso2022_kr','iso2022_jp_ext','iso2022_jp_2004','hz','euc_jp']:
    e = codecs.getincrementalencoder(enc)()
    t(f'{enc} enc1', lambda: (e.encode('あい'), e.getstate()))
    t(f'{enc} reset', lambda: (e.reset(), e.getstate()))
    t(f'{enc} enc2', lambda: (e.encode('あ'), e.getstate()))
    t(f'{enc} enc3 final', lambda: (e.encode('a', True), e.getstate()))
    t(f'{enc} enc4', lambda: (e.encode('a'), e.getstate()))
    t(f'{enc} enc5', lambda: (e.encode('あb'), e.getstate()))
    t(f'{enc} enc6 final empty', lambda: (e.encode('', True), e.getstate()))
    d = codecs.getincrementaldecoder(enc)()
    t(f'{enc} dec1', lambda: (d.decode(b'\x1b$B\x30\x21\x0e'), d.getstate()))
    t(f'{enc} dec1', lambda: (d.decode(b'\x1b$(D\x30\x21\x1b)'), d.getstate()))
    t(f'{enc} dreset', lambda: (d.reset(), d.getstate()))
    t(f'{enc} dec2', lambda: (d.decode(b'\x1b$)C\x0e'), d.getstate()))
    t(f'{enc} dec3', lambda: (d.decode(b'\x1b.A\x1bN'), d.getstate()))
    t(f'{enc} dec3', lambda: (d.decode(b'~{'), d.getstate()))
    # writer / stream
    import io
    b = io.BytesIO(); w = codecs.getwriter(enc)(b)
    t(f'{enc} writer', lambda: (w.write('あいa'), w.reset(), w.write('あ'), w.reset(), b.getvalue()))
    r = codecs.getreader(enc)(io.BytesIO(b.getvalue()))
    t(f'{enc} reader', lambda: (r.read(), r.reset(), r.read()))
    t(f'{enc} sr', lambda: codecs.getreader(enc)(io.BytesIO(b.getvalue())).readlines())
`)
}

// MAXDECPENDING is 16: escape sequences of 9 to 15 bytes are held, and setstate() of a corrupt ISO-2022 state does not trust a designation.
func TestPy315CJKMaxDecPending(t *testing.T) {
	checkSameAsCPython(t, `import codecs, io
def t(label, f):
    try: print(label, 'OK', repr(f()))
    except BaseException as e: print(label, type(e).__name__, e)
for enc in ['iso2022_jp','iso2022_jp_2','iso2022_jp_2004','iso2022_jp_ext','iso2022_kr','iso2022_jp_3']:
    for n in range(1, 18):
        t(f'{enc} pend {n}', lambda: codecs.getincrementaldecoder(enc)().decode(b'\x1b$' + b'(' * n))
        t(f'{enc} pend {n}b', lambda: codecs.getincrementaldecoder(enc)().decode(b'\x1b$' + b'(' * n + b'B', False))
        t(f'{enc} pend {n}f', lambda: codecs.getincrementaldecoder(enc)().decode(b'\x1b$(B' + b'x' * n, True))
        t(f'{enc} pend {n}c', lambda: codecs.getincrementaldecoder(enc)('replace').decode(b'\x1b$' + b'a'*n, True))
        t(f'{enc} pend {n}d', lambda: codecs.getincrementaldecoder(enc)().decode(b'\x1b$B' + b'!' * n, True))
    d = codecs.getincrementaldecoder(enc)()
    t(f'{enc} setstate corrupt', lambda: d.setstate((b'', 0x00000000000000ff)))
    for st in [0x5a, 0xffffffffff, 0x4141414141, 0x010203, 0x0e, 0x0100000000, 0x7f0000000f, 0x0100000001, 0x4242]:
        d = codecs.getincrementaldecoder(enc)('replace')
        t(f'{enc} setstate {st:x}', lambda: (d.setstate((b'', st)), d.decode(b'!!!!'), d.decode(b'\x0e!!\x0f'), d.getstate()))
`)
}

// The HZ encoder writes "~~" for "~" in one step and the decoder asks for two bytes before it reads the second.
func TestPy315CJKHZ(t *testing.T) {
	checkSameAsCPython(t, `import codecs, io
def t(label, f):
    try: print(label, 'OK', repr(f()))
    except BaseException as e: print(label, type(e).__name__, e)
for enc in ['hz']:
    for s in ['~', '~~', 'a~b', '中~', '中~~中', '~{', '~}', '~\n', 'a中']:
        t(f'{enc} {s!r}', lambda: s.encode(enc))
        e = codecs.getincrementalencoder(enc)()
        t(f'{enc} inc {s!r}', lambda: [e.encode(c) for c in s] + [e.encode('', True)])
    for b in [b'~', b'a~', b'~~', b'~{', b'~{~', b'~{~}', b'~{!!~}', b'~\n', b'~}', b'~x', b'~{\x21', b'~{\x21\x21~', b'~{\x21\x21~}~']:
        for err in ['strict','replace','ignore']:
            t(f'{enc} {b!r} {err}', lambda: b.decode(enc, err))
        d = codecs.getincrementaldecoder(enc)('replace')
        t(f'{enc} inc {b!r}', lambda: ([d.decode(bytes([c])) for c in b], d.decode(b'', True), d.getstate()))
`)
}

// The errors of the arguments of the methods of the incremental encoders and decoders: the clinic code of multibytecodec.c.h, including setstate(None).
func TestPy315CJKIncrementalArgs(t *testing.T) {
	checkSameAsCPython(t, `import codecs, _multibytecodec as m
def t(label, f):
    try:
        r = f()
        print(label, 'OK', repr(r))
    except BaseException as e:
        print(label, type(e).__name__, e, getattr(e,'__notes__',None))
for name in ['iso2022_jp','euc_jp','hz','big5hkscs']:
    E = codecs.getincrementalencoder(name)
    D = codecs.getincrementaldecoder(name)
    for tag, cls in (('E',E),('D',D)):
        o = cls()
        for arg in [None, 1, 1.5, 'x', b'x', (), (b'',1), (b'',0,1), (1,2), (b'',1.5), (b'x'*20,0), [b'',0], bytearray(b'')]:
            t(f'{name} {tag} setstate {arg!r}', lambda: cls().setstate(arg))
        t(f'{name} {tag} setstate2', lambda: o.setstate())
        t(f'{name} {tag} setstate3', lambda: o.setstate(1,2))
        t(f'{name} {tag} getstate1', lambda: o.getstate(1))
        t(f'{name} {tag} reset1', lambda: o.reset(1))
        t(f'{name} {tag} reset', lambda: o.reset())
        t(f'{name} {tag} getstate', lambda: o.getstate())
    for tag, fn, args in [('E', lambda o:o.encode, [(), (None,), (1,), ('a','x'), ('a',None), ('a',[]), ('a',0,1), {'final':1}, {'finl':1}, (b'a',), ('a', 1.5), ('a', 'x')]),
                          ('D', lambda o:o.decode, [(), (None,), (1,), ('a',), (b'a','x'), (b'a',None), (b'a',[]), (b'a',0,1), (bytearray(b'a'),), ([1],), (b'a', 1.5)])]:
        o = (E if tag=='E' else D)()
        for a in args:
            if isinstance(a, dict):
                t(f'{name} {tag} kw {a!r}', lambda: fn(o)('a' if tag=='E' else b'a', **a))
            else:
                t(f'{name} {tag} {a!r}', lambda: fn(o)(*a))
    t(f'{name} E setstate big', lambda: E().setstate(2**200))
    t(f'{name} E setstate neg', lambda: E().setstate(-1))
    t(f'{name} E setstate true', lambda: E().setstate(True))
    t(f'{name} D setstate big', lambda: D().setstate((b'', 2**80)))
    t(f'{name} D setstate neg', lambda: D().setstate((b'', -1)))
    t(f'{name} D setstate long', lambda: D().setstate((b'1234567890123456789', 0)))
    t(f'{name} D setstate 9..16', lambda: D().setstate((b'1234567890123456', 0)))
    t(f'{name} D setstate 17', lambda: D().setstate((b'12345678901234567', 0)))
    t(f'{name} D setstate subclass', lambda: D().setstate(type('T',(tuple,),{})((b'',0))))
    class B(bytes): pass
    t(f'{name} D setstate bytes subclass', lambda: D().setstate((B(b'ab'),0)))
`)
}

// A return value of ExternalEntityRef and NotStandalone handlers that is no int gets the note of invalid_expat_handler_rv; method docstrings are those of 3.15.
func TestPy315PyexpatHandlerReturn(t *testing.T) {
	checkSameAsCPython(t, `import pyexpat
p = pyexpat.ParserCreate()
for n in sorted(dir(p)):
    if n.startswith('_'): continue
    a = getattr(p, n)
    if callable(a):
        print(n, repr(a.__doc__), getattr(a,'__text_signature__',None))
for n in sorted(dir(pyexpat)):
    a = getattr(pyexpat, n)
    if callable(a) and not isinstance(a, type):
        print(n, repr(a.__doc__))
print(pyexpat.__doc__)
def run(rv, handler='ExternalEntityRefHandler'):
    p = pyexpat.ParserCreate()
    p.SetParamEntityParsing(pyexpat.XML_PARAM_ENTITY_PARSING_ALWAYS)
    def h(*a):
        return rv
    setattr(p, handler, h)
    try:
        p.Parse('<!DOCTYPE d SYSTEM "x.dtd"><d>&e;</d>' if 0 else '<!DOCTYPE d [<!ENTITY e SYSTEM "x">]><d>&e;</d>', True)
        return 'ok'
    except BaseException as e:
        return type(e).__name__, str(e), getattr(e, '__notes__', None)
for rv in [None, 'x', 1.5, 2**80, object(), 1, True, -1]:
    print('EER', type(rv).__name__, run(rv))
def run2(rv):
    p = pyexpat.ParserCreate()
    p.NotStandaloneHandler = lambda: rv
    try:
        p.Parse('<?xml version="1.0" standalone="no"?><!DOCTYPE d SYSTEM "x"><d/>', True)
        return 'ok'
    except BaseException as e:
        return type(e).__name__, str(e), getattr(e, '__notes__', None)
for rv in [None, 'x', 1.5, 2**80, object(), 1, True, 0]:
    print('NS', type(rv).__name__, run2(rv))
`)
}

// The order of the checks of pyexpat.c handlers in 3.15: Parse and ParseFile from a handler, the default handler cleared in a callback, the intern dict that clears a handler while the arguments are built, buffer_text.
func TestPy315PyexpatHandlers(t *testing.T) {
	checkSameAsCPython(t, `import pyexpat
def tb(f):
    try: return ('ok', f())
    except BaseException as e: return (type(e).__name__, str(e), getattr(e,'__notes__',None))
# reentrant Parse / ParseFile
p = pyexpat.ParserCreate()
def h(name, attrs):
    print('re', tb(lambda: p.Parse('<b/>', True)))
    import io
    print('re2', tb(lambda: p.ParseFile(io.BytesIO(b'<b/>'))))
    print('ctx', p.GetInputContext())
p.StartElementHandler = h
print(tb(lambda: p.Parse('<a/>', True)))
print(p.GetInputContext())
# default handler set to None within callback with latin-1 long comment
p = pyexpat.ParserCreate()
cnt = []
def d(s):
    cnt.append(len(s)); p.DefaultHandler = None
p.DefaultHandler = d
print(tb(lambda: p.Parse(b'<?xml version="1.0" encoding="iso-8859-1"?><a><!--' + b'x'*50000 + b'--></a>', True)), len(cnt))
# reparse deferral copy
p = pyexpat.ParserCreate()
p.SetReparseDeferralEnabled(False)
p.SetParamEntityParsing(pyexpat.XML_PARAM_ENTITY_PARSING_ALWAYS)
res = []
def eer(ctx, base, sysid, pubid):
    q = p.ExternalEntityParserCreate(ctx)
    res.append(q.GetReparseDeferralEnabled())
    return 1
p.ExternalEntityRefHandler = eer
print(tb(lambda: p.Parse('<!DOCTYPE d [<!ENTITY e SYSTEM "x">]><d>&e;</d>', True)), res)
# line numbers
p = pyexpat.ParserCreate()
try: p.Parse('<a>\n<b></a>', True)
except pyexpat.ExpatError as e: print(e, e.lineno, e.offset, e.code)
print(p.ErrorLineNumber, p.ErrorColumnNumber, p.ErrorByteIndex, p.CurrentLineNumber, p.CurrentColumnNumber, p.CurrentByteIndex)
# handler sees subclass str keys in intern making handler None mid-build
class S(str):
    def __eq__(self, o):
        p2.StartElementHandler = None
        return str.__eq__(self, o)
    __hash__ = str.__hash__
p2 = pyexpat.ParserCreate(None, None, {S('a'): 1})
calls=[]
p2.StartElementHandler = lambda n,a: calls.append(n)
print(tb(lambda: p2.Parse('<a><a/></a>', True)), calls)
class S2(str):
    def __eq__(self, o):
        p3.CharacterDataHandler = None
        return str.__eq__(self, o)
    __hash__ = str.__hash__
p3 = pyexpat.ParserCreate(None, None, {S2('a'): 1})
c=[]
p3.CharacterDataHandler = lambda s: c.append(s)
p3.StartElementHandler = lambda n,a: None
print(tb(lambda: p3.Parse('<a>x<a>y</a></a>', True)), c)
# element decl handler cleared in intern eq
class S3(str):
    def __eq__(self, o):
        p4.ElementDeclHandler = None
        return str.__eq__(self, o)
    __hash__ = str.__hash__
p4 = pyexpat.ParserCreate(None, None, {S3('a'): 1})
c=[]
p4.ElementDeclHandler = lambda n,m: c.append(n)
print(tb(lambda: p4.Parse('<!DOCTYPE a [<!ELEMENT a EMPTY>]><a/>', True)), c)
# comment handler cleared in args (RC_HANDLER recheck)
class S4(str):
    def __eq__(self, o):
        p5.EndElementHandler = None
        return str.__eq__(self, o)
    __hash__ = str.__hash__
p5 = pyexpat.ParserCreate(None, None, {S4('a'): 1})
c=[]
p5.EndElementHandler = lambda n: c.append(n)
print(tb(lambda: p5.Parse('<a/>', True)), c)
# handler returning with weird in-callback state: set handler in callback
p6 = pyexpat.ParserCreate()
def sh(n,a):
    p6.StartElementHandler = None
p6.StartElementHandler = sh
print(tb(lambda: p6.Parse('<a><b/></a>', True)))
# buffer_text
p7 = pyexpat.ParserCreate()
p7.buffer_text = True
p7.buffer_size = 4
out=[]
p7.CharacterDataHandler = lambda s: out.append(s)
p7.Parse('<a>' + 'xy'*5 + '<![CDATA[abcdefghij]]>' + 'z'*9 + '</a>', True)
print(out)
`)
}

// With the empty namespace separator, a NUL, the name that expat gives with namespace_prefixes ends before the prefix: C's strings end at the NUL.
func TestPy315PyexpatNulSeparator(t *testing.T) {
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
func TestPy315PyexpatParseAfterError(t *testing.T) {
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

// The docstrings of the parser's methods.
func TestPy315PyexpatDocstrings(t *testing.T) {
	checkSameAsCPython(t, `import pyexpat
for name, value in sorted(vars(pyexpat.XMLParserType).items()):
    if callable(value) and not name.startswith('_'):
        print(name, value.__text_signature__, value.__doc__)
`)
}

// The docstrings and signatures of _multibytecodec.
func TestPy315MultibyteCodecDocstrings(t *testing.T) {
	checkSameAsCPython(t, `import _multibytecodec, _codecs_jp
objs = [_multibytecodec, type(_codecs_jp.getcodec('cp932'))] + [getattr(_multibytecodec, n) for n in sorted(dir(_multibytecodec)) if n.startswith('Multibyte')]
for obj in objs:
    print(obj.__name__, obj.__doc__)
    for name in sorted(vars(obj)):
        value = getattr(obj, name)
        if callable(value) and (not name.startswith('__') or name == '__create_codec'):
            print(name, repr(value.__doc__), value.__text_signature__)
`)
}
