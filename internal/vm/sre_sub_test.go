package vm

import "testing"

// TestSreSubSameAsCPython runs sub, subn and finditer over the ways in which
// their results are put together: literals, templates and functions, ASCII and
// other strings, subclasses, one and many pieces.
func TestSreSubSameAsCPython(t *testing.T) {
	t.Parallel()
	checkSreProgram(t, `
import re, sys
class S(str): pass
class B(bytes): pass
def show(f, *a):
    try:
        r = f(*a)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print(ascii(r), type(r).__name__, type(r[0]).__name__ if r else None)
texts = ['', 'a', 'ab', 'aba', 'bbb', 'a' * 50, 'ab' * 40, 'a\xe9b\xe9', '\u3042a\u3042', 'x\U0001f600ab', S('aba'), S(''), S('zz')]
repls = ['', 'x', 'xyz', 'a', '\xe9', '\u3042', '\U0001f600', S('q'), S(''), r'\\', r'<\g<0>>', r'\1', r'\1\1', r'[\1|\2]', r'\2\u3042' , r'\3', r'\n', lambda m: '', lambda m: m[0] * 2, lambda m: None, lambda m: S('s'),
         lambda m: 1, b'x', 1, None]
for source in ['a', 'b*', '(a)(b)?', '(a)|(b)', '^', '$', 'z', '', '(?=a)', 'a+', '.', '(?s:.*)']:
    p = re.compile(source)
    for i, repl in enumerate(repls):
        for text in texts:
            for count in (0, 1, 3, -1):
                print(ascii(source), i, ascii(text), count, end=' ')
                show(p.subn, repl, text, count)
    q = re.compile(source.encode())
    for i, repl in enumerate([b'', b'x', B(b'q'), bytearray(b'xy'), memoryview(b'z'), rb'<\g<0>>', rb'[\1|\2]', lambda m: b'-', lambda m: None, 'x', lambda m: 'x']):
        for text in [b'', b'a', b'aba', b'ab' * 40, B(b'aba'), bytearray(b'aba'), memoryview(b'bab'), B(b'')]:
            print(ascii(source), i, text if type(text) is not memoryview else 'view', end=' ')
            show(q.subn, repl, text)
# the same object where nothing is put together
s = 'a string that has no match'
r = 'a replacement'
print(re.sub('z', 'x', s) is s, re.sub('.+', r, s) is r, re.sub('z', r'<\g<0>>', s) is s, type(re.sub('z', 'x', S(s))), type(re.sub('.+', S(r), s)))
# the iterator of finditer
it = re.finditer('a', 'banana')
f, (call, sentinel) = it.__reduce__()
print(f is iter, sentinel, type(call).__name__, call())
print([m.span() for m in it], next(it, 'end'), it.__reduce__()[1])
class Text:
    pass
def again(it):
    return [m.span() for m in it]
it = re.finditer(rb'\d', bytearray(b'1a2b3'))
print(next(it), again(it), again(it))
m = re.match(r'(?P<x>a)(?P<y>b)?(?P<z>c)', 'ac')
print(m.groupdict(), m.groupdict(1), m.groups(), m.groups('-'), list(m.groupdict()))
`, sreEnv())
}
