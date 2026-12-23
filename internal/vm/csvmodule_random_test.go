package vm

import "testing"

// TestCSVRandomSameAsCPython reads random lines and writes random rows with
// random dialects, with fields around the size of the reader's buffer and the
// limit of a field.
func TestCSVRandomSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import csv, hashlib, io, random

R = random.Random(20261223)
CHARS = 'abcdefgh012345.- ' * 2 + ',;"\'\\\t\r\n' * 2 + '\x00\xe9\xff\u20ac\U0001f600'

def dialect():
    kw = {}
    if R.random() < .3: kw['delimiter'] = R.choice(';\t |a\u20ac\xe9')
    if R.random() < .3: kw['quotechar'] = R.choice(["'", 'b', '\xff', '\u20ac', None])
    if R.random() < .3: kw['escapechar'] = R.choice(['\\', 'c', '\xe9', '\u20ac'])
    if R.random() < .3: kw['doublequote'] = False
    if R.random() < .3: kw['skipinitialspace'] = True
    if R.random() < .3: kw['strict'] = True
    if R.random() < .4: kw['quoting'] = R.choice([csv.QUOTE_ALL, csv.QUOTE_NONNUMERIC, csv.QUOTE_NONE, csv.QUOTE_STRINGS, csv.QUOTE_NOTNULL])
    if R.random() < .3: kw['lineterminator'] = R.choice(['\n', '\r', '', 'x', 'end\n', '\u20ac'])
    return kw

def attempt(f, *args, **kw):
    try:
        return f(*args, **kw)
    except (csv.Error, ValueError, TypeError) as e:
        return type(e).__name__ + ': ' + str(e)

def field():
    k = R.randrange(8)
    if k == 0: return R.randrange(-5, 1000)
    if k == 1: return R.choice([None, 1.5, '', ' ', True])
    if k < 5: return 'plain words 0123456789'[:R.randrange(22)]
    return ''.join(R.choices(CHARS, k=R.randrange(12)))

def digest(x): return hashlib.md5(ascii(x).encode()).hexdigest()[:10]

def rows(lines, kw):
    r = csv.reader(lines, **kw)
    out = []
    while True:
        x = attempt(next, r, 'end')
        out.append((x, r.line_num))
        if x == 'end' or len(out) > 60: return out

for n in range(4000):
    kw = attempt(dialect)
    data = [[field() for _ in range(R.randrange(5))] for _ in range(R.randrange(4))]
    out = []
    f = io.StringIO(newline='')
    w = attempt(csv.writer, f, **kw)
    if type(w) is str:
        print(n, w)
        continue
    for row in data: out.append(attempt(w.writerow, row))
    s = f.getvalue()
    old = csv.field_size_limit(R.choice([0, 1, 5, 131072, 131072, 131072]))
    back = rows(io.StringIO(s, newline=''), kw)
    t = ''.join(R.choices(CHARS, k=R.randrange(60)))
    other = rows(t.splitlines(True), kw)
    csv.field_size_limit(old)
    print(n, out, len(s), digest(s), digest(back), digest(other), back[-2:][0], other[-2:][0])

for size in (4094, 4095, 4096, 4097, 8191, 8192, 8193, 131071, 131072, 131073):
    for text in ('x' * size, '"' + 'y' * size + '"', 'a,' + 'x' * size + ',b', '"' + 'y,\n' * (size // 3) + '"', '\u20ac' + 'x' * size):
        out = rows([text], {})
        print(size, len(out), digest(out), [len(x) for x in out[0][0]][:4])
        f = io.StringIO(newline='')
        csv.writer(f).writerows([[text, 1], [text]])
        print(digest(f.getvalue()))
`)
}
