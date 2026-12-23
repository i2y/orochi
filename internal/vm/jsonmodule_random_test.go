package vm

import "testing"

// TestJSONRandomSameAsCPython encodes random data with random options and reads
// it and damaged copies of it back, from strs of each kind.
func TestJSONRandomSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib, json, random, sys

R = random.Random(20261223)
CHARS = 'abcdefgh XYZ0123456789' * 3 + '"\\/\x00\x08\t\n\x1f\x7f\x80é\xff\u20ac\ud800\udc00\uffff\U0001f600'

def string():
    k = R.randrange(4)
    if k < 3: s = 'plain text of a json document, plain text'[:R.randrange(42)]
    else: s = ''.join(R.choices(CHARS, k=R.randrange(40)))
    if s and R.random() < .3:
        i = R.randrange(len(s))
        s = s[:i] + R.choice(CHARS) + s[i + 1:]
    return s

def number():
    k = R.randrange(5)
    if k == 0: return R.randrange(-10, 300)
    if k == 1: return R.choice([1, -1]) * (10 ** R.randrange(25) + R.randrange(-2, 3))
    if k == 2: return R.choice([1, -1]) * (2 ** R.randrange(130) + R.randrange(-2, 3))
    if k == 3: return R.random() * float('1e%d' % R.randrange(-320, 308)) # not 10.0 ** n: its last bit is the C library's
    return R.choice([0.0, -0.0, 1.0, -1.0, 1e16, 1e22, 5e-324, float('inf'), float('-inf'), float('nan')])

def key():
    k = R.choice([string, string, string, number, lambda: R.choice([True, None])])()
    return k if k == k else 'NaN' # each NaN is another key in CPython

class S(str): pass
class I(int): pass
class D(dict): pass

def make(depth):
    k = R.randrange(12)
    if depth == 0 or k < 7:
        return R.choice([string, string, number, number, lambda: R.choice([True, False, None]), lambda: S(string()), lambda: I(R.randrange(99))])()
    if k < 9: return R.choice([list, tuple])(make(depth - 1) for _ in range(R.randrange(8)))
    return R.choice([dict, dict, D])({key(): make(depth - 1) for _ in range(R.randrange(8))})

def attempt(f, *args, **kw):
    try:
        return f(*args, **kw)
    except (ValueError, TypeError, RecursionError) as e:
        return type(e).__name__ + ': ' + str(e) + repr(getattr(e, '__notes__', ''))

def digest(x): return hashlib.md5(ascii(x).encode()).hexdigest()[:10]

NUMBERS = ['0', '-0', '-', '', '00', '01', '-01', '1.', '1.e5', '.5', '1e', '1e+', '1E-', '1e5', '1E+05', '-1.5e-3x', '1.0', '1_0', '+1', '- 1', '1 2',
    '9' * 17, '9' * 18, '9' * 19, '-' + '9' * 18, '-' + '9' * 19, '1' + '0' * 18, '0' * 19, '9223372036854775807', '-9223372036854775808', '9223372036854775808',
    '1' * 4300, '1' * 4301, '-' + '1' * 4301, '1' * 4301 + '.5', '1e400', '-1e400', '1e-400', '\u0661', '1\u0661', '\uff11', '123\x00', '1\ud800', 'NaN', '-Infinity', '-Inf']
for x in NUMBERS:
    for s in (x, '[%s]' % x, '[%s,"\u20ac"]' % x, '["\U0001f600",%s]' % x, '{"a":%s}' % x, ' %s ' % x):
        r = attempt(json.loads, s)
        print(ascii(x)[:40], len(s), ascii(r)[:300], type(r).__name__,
              ascii(attempt(json.loads, s, parse_int=lambda v: ('int', v)))[:200], ascii(attempt(json.loads, s, parse_float=lambda v: ('float', v)))[:200])

for n in range(1500):
    x = make(5)
    kw = {}
    if R.random() < .5: kw['ensure_ascii'] = False
    if R.random() < .3: kw['separators'] = R.choice([(',', ':'), ('', ''), ('\u20ac', ' '), (', \n', ' = '), (',\xe9', ':')])
    if R.random() < .3: kw['indent'] = R.choice([0, 1, '\t', '\u20ac'])
    if R.random() < .1: kw['allow_nan'] = False
    if R.random() < .1: kw['sort_keys'] = True
    if R.random() < .1: kw['skipkeys'] = True
    s = attempt(json.dumps, x, **kw)
    line = [n, len(s), digest(s), digest(attempt(json.loads, s))]
    for _ in range(3):
        i = R.randrange(len(s) + 1)
        t = s[:i] + R.choice(['', '', '"', ',', ']', '}', '0', '-', '.', 'e', ' ', '\\', '\x01', '\u20ac', '\U0001f600']) + s[i + R.randrange(3):]
        line.append(digest(attempt(json.loads, t)))
    print(*line)

# A default function that changes the containers while they are encoded.
class X: pass
def change(o):
    if type(d) is dict: d.clear(); d.update({str(i): i for i in range(50)}); return 'x'
d = {i: X() for i in range(5)}
print(json.dumps(d, default=change))
l = [1, X(), 2, 3]
print(json.dumps(l, default=lambda o: l.clear()))
`)
}
