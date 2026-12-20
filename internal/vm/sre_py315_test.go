package vm

// Differential tests of the _sre changes of CPython 3.15.3: the
// prefixmatch methods of patterns and scanners, which match is an alias
// of, the "no match if pos > endpos" fix of sre_match, and the rewrite of
// charset_loc_ignore, which closes a set under case before applying its
// negation. The programs run with orochi and with CPython 3.15 and their
// standard output, standard error and exit status must be the same.

import "testing"

// TestSrePy315Prefixmatch compares the prefixmatch and match methods of
// compiled patterns and scanners: their results, which are the same; the
// argument errors, which name prefixmatch() for both names; their doc,
// name, qualname and text signature (the alias keeps the raw docstring,
// whose signature line does not start with its name); and the pos/endpos
// semantics, where 3.15 matches nothing when pos > endpos, not even the
// empty string. The equality of the two methods is not probed: in 3.15
// p.match == p.prefixmatch, which meth_richcompare of methodobject.c
// answers from the function the methods share; orochi's answers from the
// method definitions, which are two (see the report).
func TestSrePy315Prefixmatch(t *testing.T) {
	checkSameAsCPython315(t, `
import re

def show(label, f):
    try:
        print(label, ascii(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', str(e))

p = re.compile('ab')
print('dir', 'prefixmatch' in dir(p), 'match' in dir(p))
print('names', p.match.__name__, p.prefixmatch.__name__)
print('qnames', p.match.__qualname__, p.prefixmatch.__qualname__)
print('tnames', type(p).match.__name__, type(p).prefixmatch.__name__)
print('tqnames', type(p).match.__qualname__, type(p).prefixmatch.__qualname__)
print('bdocs', ascii(p.match.__doc__), ascii(p.prefixmatch.__doc__))
print('tdocs', ascii(type(p).match.__doc__), ascii(type(p).prefixmatch.__doc__))
print('tsigs', ascii(p.match.__text_signature__), ascii(p.prefixmatch.__text_signature__))
print('ttsigs', ascii(type(p).match.__text_signature__), ascii(type(p).prefixmatch.__text_signature__))
print('mdoc', ascii(type(p.match('ab')).__doc__))

# results: the two names are the same method
for label, pos, endpos in (('at0', 0, 99), ('at1', 1, 99), ('pos>endpos', 3, 1), ('pos=endpos', 2, 2),
                           ('negpos', -1, 99), ('negend', 0, -1), ('beyond', 100, 99)):
    for meth in ('match', 'prefixmatch'):
        show('%s %s %d %d' % (label, meth, pos, endpos),
             lambda m=meth: getattr(p, m)('xabc', pos, endpos))

# the empty pattern is where pos > endpos changed in 3.15
e = re.compile('')
x = re.compile('x*')
for pat, name in ((e, 'empty'), (x, 'x*')):
    for pos, endpos in ((2, 1), (5, 1), (2, 2), (5, 5), (0, 0), (3, 0)):
        for meth in ('match', 'prefixmatch'):
            show('%s %s %d %d' % (name, meth, pos, endpos),
                 lambda m=meth, pp=pat: getattr(pp, m)('ab', pos, endpos))
show('full pos>endpos', lambda: x.fullmatch('ab', 2, 1))
show('search pos>endpos', lambda: p.search('xabc', 3, 1))
show('search empty pos>endpos', lambda: e.search('ab', 2, 1))

# argument errors: both names report prefixmatch()
for meth in ('match', 'prefixmatch'):
    m = getattr(p, meth)
    show(meth + ' none', lambda: m())
    show(meth + ' many', lambda: m('ab', 0, 1, 2))
    show(meth + ' badkw', lambda: m('ab', foo=1))
    show(meth + ' dup', lambda: m('ab', string='ab'))
    show(meth + ' kw', lambda: m(string='ab'))
    show(meth + ' poskw', lambda: m('xab', pos=1))
    show(meth + ' endkw', lambda: m('xab', endpos=3))
    show(meth + ' posfloat', lambda: m('ab', 1.0))
    show(meth + ' posstr', lambda: m('ab', '1'))
    show(meth + ' posbig', lambda: m('ab', 2**100))
    show(meth + ' posbigneg', lambda: m('ab', -2**100))
    show(meth + ' endbig', lambda: m('ab', 0, 2**100))
    show(meth + ' posindex', lambda: m('xab', 2**60 + 1))
    show(meth + ' intsubj', lambda: m(1))

# scanners: the two names, the no-argument errors, the progression
sc = p.scanner('abxab')
print('sc dir', 'prefixmatch' in dir(sc), 'match' in dir(sc))
print('sc names', sc.match.__name__, sc.prefixmatch.__name__)
print('sc qnames', sc.match.__qualname__, sc.prefixmatch.__qualname__)
print('sc tnames', type(sc).match.__name__, type(sc).prefixmatch.__name__)
print('sc bdocs', ascii(sc.match.__doc__), ascii(sc.prefixmatch.__doc__))
print('sc tdocs', ascii(type(sc).match.__doc__), ascii(type(sc).prefixmatch.__doc__))
print('sc tsigs', ascii(sc.match.__text_signature__), ascii(sc.prefixmatch.__text_signature__))
print('sc ttsigs', ascii(type(sc).match.__text_signature__), ascii(type(sc).prefixmatch.__text_signature__))
for meth in ('match', 'prefixmatch'):
    m = getattr(sc, meth)
    show('sc ' + meth + ' x', lambda: m(1))
    show('sc ' + meth + ' kw', lambda: m(x=1))
    show('sc ' + meth + ' kw2', lambda: m(**{}))
sc2 = p.scanner('abab')
show('sc prog', lambda: [sc2.match(), sc2.prefixmatch(), sc2.match(), sc2.prefixmatch(), sc2.match()])
sc3 = p.scanner('xabab', 1)
show('sc pos1', lambda: [sc3.prefixmatch(), sc3.match(), sc3.match()])
sc4 = e.scanner('')
show('sc empty', lambda: [sc4.prefixmatch(), sc4.match(), sc4.match()])
`)
}

// TestSrePy315CharsetLocIgnore compares the sets of bytes patterns under
// re.LOCALE | re.IGNORECASE, which the rewrite of charset_loc_ignore
// changed: the set is closed under the case of the locale before its
// negation applies, so [^bc] no longer matches b'B'. Each pattern runs
// against every one of the 256 byte values; the same sets without LOCALE
// and on str patterns follow, whose compilation and behavior did not
// change. The member types of the compiled sets are literals ([^bm],
// [a-ce]), a charset bitmap ([^bmx], [bdfh-x]), a range ([^b-e]) and a
// category ([^\w], [^\sxyz]).
func TestSrePy315CharsetLocIgnore(t *testing.T) {
	checkSameAsCPython315(t, `
import re

def bitmap(p):
    bits = 0
    for c in range(256):
        if p.match(bytes([c])):
            bits |= 1 << c
    return '%064x' % bits

bytes_pats = [
    # LITERAL members
    rb'(?Li)[bm]', rb'(?Li)[^bm]', rb'(?Li)[\xe9\xfe]', rb'(?Li)[^\xe9\xfe]',
    # CHARSET bitmap members
    rb'(?Li)[bmkor]', rb'(?Li)[^bmkor]', rb'(?Li)[bdfh-x]', rb'(?Li)[^bdfh-x]',
    rb'(?Li)[^acegikmoqsuwy]', rb'(?Li)[acegikmoqsuwy13579]',
    # RANGE members
    rb'(?Li)[b-e]', rb'(?Li)[^b-e]', rb'(?Li)[\xb0-\xbf]', rb'(?Li)[^\xb0-\xbf]',
    rb'(?Li)[a-ce]', rb'(?Li)[^a-ce]',
    # CATEGORY members
    rb'(?Li)[\w]', rb'(?Li)[^\w]', rb'(?Li)[\d]', rb'(?Li)[^\d]',
    rb'(?Li)[\sxyz]', rb'(?Li)[^\sxyz]', rb'(?Li)[\W]', rb'(?Li)[\S]',
    # mixed members
    rb'(?Li)[bc\w]', rb'(?Li)[^bc\d]', rb'(?Li)[^b-eqxc]', rb'(?Li)[b-eqxc]',
    # the single-character forms, LITERAL_LOC_IGNORE and NOT_LITERAL_LOC_IGNORE
    rb'(?Li)z', rb'(?Li)[z]', rb'(?Li)[^z]', rb'(?Li)[^\xe9]', rb'(?Li)\xe9',
]
for pat in bytes_pats:
    print(ascii(pat), bitmap(re.compile(pat)))

print('--- the same without LOCALE')
for pat in bytes_pats:
    pat2 = pat.replace(b'(?Li)', b'(?i)')
    print(ascii(pat2), bitmap(re.compile(pat2)))

print('--- the same on str patterns')
def strbitmap(p):
    bits = 0
    for c in range(256):
        if p.match(chr(c)):
            bits |= 1 << c
    return '%064x' % bits
for pat in bytes_pats:
    pat2 = pat.decode('latin-1').replace('(?Li)', '(?i)')
    print(ascii(pat2), strbitmap(re.compile(pat2)))
print('--- str with LOCALE is an error')
try:
    re.compile('(?Li)[bc]'.encode().decode())
except Exception as ex:
    print(type(ex).__name__ + ':', str(ex))
`)
}
