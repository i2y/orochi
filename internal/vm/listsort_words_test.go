package vm

import (
	"math"
	"math/big"
	"slices"
	"strings"
	"testing"
)

// TestSortByWordsRandom compares list.sort, which sorts these lists by words
// where it can, with sorts whose comparisons are calls of a method, which the
// merge sort does: the same objects in the same places, or the same error.
func TestSortByWordsRandom(t *testing.T) {
	checkSameAsCPython(t, `
import math, random
R = random.Random(20261229)
class K:
    __slots__ = 'v',
    def __init__(self, v): self.v = v
    def __lt__(self, o): return self.v < o.v
def text(alphabet, top):
    some = [''.join(R.choice(alphabet) for _ in range(R.randrange(top + 1))) for _ in range(R.choice((1, 3, 20, 100)))]
    start = R.choice(('', '', R.choice(alphabet) * R.randrange(40)))
    return lambda: start + R.choice(some) + R.choice(('', '', R.choice(alphabet)))
def column(kind, depth=0):
    if kind == 0: n = R.choice((1, 3, 100, 10**4)); return lambda: R.randrange(-n, n + 1)
    if kind == 1: return lambda: R.choice((-2**63, 2**63 - 1, -2**62, 0, 1, -1, 2**31, R.getrandbits(63) - 2**62))
    if kind == 2: return lambda: R.choice((0.0, -0.0, 1.5, -1.5, math.inf, -math.inf, 5e-324, -5e-324, 1e308))
    if kind == 3: return lambda: R.gauss(0, 1)
    if kind == 4: return text('ab', 9)
    if kind == 5: return text('a\0', 18)
    if kind == 6: return text('a\xe9\xff\x80', 9)
    if kind == 7: return text('a\u3042\uffff\xe9', 8)
    if kind == 8: return text('a\U0001f600\U0010ffff\u3042\0', 7)
    if kind == 9: return text('abcdefghijklmnopqrstuvwxyz0123456789', 25)
    if kind == 10: v = column(R.randrange(10))(); return lambda: v
    columns = [column(R.randrange(15 if depth < 5 else 11), depth + 1) for _ in range(R.randrange(1, 4))]
    if kind == 11: return lambda: tuple([c() for c in columns[:R.randrange(len(columns) + 1)]])
    if kind == 12:
        odd = R.choice((None, True, 2**64, math.nan, 'x', 1.5, 3, b'x'))
        return lambda: odd if R.random() < .02 else columns[0]()
    return lambda: tuple([c() for c in columns])
def shaped(l, how):
    n = len(l)
    try:
        if how == 0: l.sort(key=K)
        elif how == 1: l.sort(key=K, reverse=True)
        elif how == 2: l[:n // 2] = sorted(l[:n // 2], key=K)
        elif how == 3: l[n // 9:] = sorted(l[n // 9:], key=K)
    except TypeError:
        pass
    return l
def result(f):
    try:
        return f()
    except TypeError as e:
        return str(e).split("'")[0]
def same(a, b):
    if isinstance(a, str) or isinstance(b, str):
        return a == b
    return len(a) == len(b) and all(x is y or repr(x) == repr(y) and type(x) in (int, float) for x, y in zip(a, b))
sorts = 0
for kind in list(range(15)) * 12:
    c = column(kind)
    n = R.choice((2, 15, 16, 17, 20, 21, 40, 64, 65, 129, 400, 1500, 5000))
    l = shaped([c() for _ in range(n)], R.randrange(8))
    for reverse in False, True:
        want = result(lambda: sorted(l, key=K, reverse=reverse))
        items = [[v] for v in l]
        for want, got in ((want, result(lambda: sorted(l, reverse=reverse))),
                          (result(lambda: sorted(items, key=lambda i: K(i[0]), reverse=reverse)), result(lambda: sorted(items, key=lambda i: i[0], reverse=reverse)))):
            sorts += 1
            if not same(want, got):
                print('differs', kind, n, reverse, repr(l)[:200], repr(want)[:200], repr(got)[:200])
print(sorts)
`)
}

// TestSortByWordsTakes checks which keys sortByWords sorts, and that it leaves
// the list alone when it does not.
func TestSortByWordsTakes(t *testing.T) {
	ts := newTestThreadState(t)
	str := func(s string) Value { return PyUnicode_FromString(s) }
	tuple := func(items ...Value) Value { return PyTuple_Pack(items...) }
	mixed := func(n int, f func(i int) Value) []Value { // in no order
		l := make([]Value, n)
		for i := range l {
			l[i] = f(i)
		}
		for i := range l { // the same order each time
			j := (i*i*31 + i*7919 + 5) % n
			l[i], l[j] = l[j], l[i]
		}
		return l
	}
	deep := func(n, equal int) []Value {
		return mixed(n, func(i int) Value {
			items := make([]Value, equal+1)
			for j := range items {
				items[j] = PyLong_FromLong(7)
			}
			items[equal] = PyLong_FromLong(int64(i))
			return tuple(items...)
		})
	}
	number := func(i int) Value { return PyLong_FromLong(int64(i)) }
	huge := PyLong_FromBig(new(big.Int).Lsh(big.NewInt(1), 70))
	with := func(l []Value, v Value) []Value { l[len(l)/2+1] = v; return l }
	for _, test := range []struct {
		name  string
		keys  []Value
		takes bool
	}{
		{"ints", mixed(100, number), true},
		{"few ints", mixed(wordSortMin-1, number), false},
		{"floats", mixed(100, func(i int) Value { return PyFloat_FromDouble(float64(i) / 3) }), true},
		{"strs", mixed(100, func(i int) Value { return str(strings.Repeat("x", i%9) + string(rune('a'+i%26))) }), true},
		{"wide strs", mixed(100, func(i int) Value { return str(string(rune(0x3042+i)) + "😀") }), true},
		{"tuples", mixed(100, func(i int) Value { return tuple(number(i%5), str("x"), tuple(number(i))) }), true},
		{"equal items", deep(100, 10), true},
		{"many equal items", deep(100, 100), false},
		{"very many equal items", deep(20, 200_000), false},
		{"sorted", func() []Value {
			l := make([]Value, 100)
			for i := range l {
				l[i] = number(i)
			}
			return l
		}(), false},
		{"a huge int", with(mixed(100, number), huge), false},
		{"a NaN", with(mixed(100, func(i int) Value { return PyFloat_FromDouble(float64(i)) }), PyFloat_FromDouble(math.NaN())), false},
		{"a float among ints", with(mixed(100, number), PyFloat_FromDouble(1)), false},
		{"a bool", with(mixed(100, number), Py_True), false},
		{"None in tuples", mixed(100, func(i int) Value {
			if i%50 == 1 {
				return tuple(number(1), Py_None)
			}
			return tuple(number(i%5), number(i))
		}), false},
	} {
		before := slices.Clone(test.keys)
		if got := sortByWords(ts, test.keys, nil, false); got != test.takes {
			t.Errorf("%s: sortByWords returned %t", test.name, got)
		}
		if test.takes {
			continue
		}
		for i := range before {
			if !Is(before[i], test.keys[i]) {
				t.Errorf("%s: sortByWords changed the list", test.name)
				break
			}
		}
	}
	if s := ts.wordSort; s == nil || s.keys != nil || s.words != nil || s.steps != 0 {
		t.Errorf("the state keeps what the last sort had")
	}
}
