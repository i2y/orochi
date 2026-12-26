package orochi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

// protoVec is the value of the class Vec: an immutable vector with the operators.
type protoVec struct{ x, y float64 }

func newVecClass() *Class[protoVec] {
	// both returns an operator of two vectors or of a vector and a number.
	both := func(f func(a, b float64) float64) Operator[protoVec] {
		return func(t *Thread, v protoVec, other Object, reflected bool) (Object, error) {
			c := ClassOf[protoVec](t)
			w, ok := c.Value(t, other)
			if !ok {
				n, err := t.Float(other)
				if err != nil {
					return NotImplemented, nil
				}
				w = protoVec{n, n}
			}
			if reflected {
				v, w = w, v
			}
			return c.Bind(t, protoVec{f(v.x, w.x), f(v.y, w.y)})
		}
	}
	one := func(f func(a float64) float64) Operator[protoVec] {
		return func(t *Thread, v protoVec, other Object, reflected bool) (Object, error) {
			if other.valid() || reflected {
				return Object{}, errors.New("there is another operand")
			}
			return ClassOf[protoVec](t).Bind(t, protoVec{f(v.x), f(v.y)})
		}
	}
	return NewClass(ClassDef[protoVec]{
		Name: "Vec", Owned: true,
		New: func(t *Thread, args Args) (v protoVec, err error) {
			if ClassOf[protoVec](t) == nil || ClassOf[int](t) != nil || t.Self().valid() {
				return v, errors.New("ClassOf or Self is wrong in New")
			}
			return v, args.Unpack("Vec", &v.x, &v.y)
		},
		Signatures: map[string]string{"__new__": "x, y"},
		Repr:       func(_ *Thread, v protoVec) (string, error) { return fmt.Sprintf("Vec(%g, %g)", v.x, v.y), nil },
		Equal:      func(_ *Thread, v, w protoVec) (bool, error) { return v == w, nil },
		Hash: func(_ *Thread, v protoVec) (uint64, error) {
			return math.Float64bits(v.x) ^ 3*math.Float64bits(v.y), nil
		},
		Operators: map[string]Operator[protoVec]{
			"+": both(func(a, b float64) float64 { return a + b }), "-": both(func(a, b float64) float64 { return a - b }),
			"*": both(func(a, b float64) float64 { return a * b }), "/": both(func(a, b float64) float64 { return a / b }),
			"//": both(func(a, b float64) float64 { return math.Floor(a / b) }), "%": both(math.Mod), "**": both(math.Pow),
			"@": func(t *Thread, v protoVec, other Object, _ bool) (Object, error) {
				w, ok := ClassOf[protoVec](t).Value(t, other)
				if !ok {
					return NotImplemented, nil
				}
				return t.NewFloat(v.x*w.x + v.y*w.y), nil
			},
			"neg": one(func(a float64) float64 { return -a }), "pos": one(func(a float64) float64 { return a }), "abs": one(math.Abs),
			"bool":  func(t *Thread, v protoVec, _ Object, _ bool) (Object, error) { return t.NewBool(v != protoVec{}), nil },
			"float": func(t *Thread, v protoVec, _ Object, _ bool) (Object, error) { return t.NewFloat(v.x), nil },
			"in": func(t *Thread, v protoVec, x Object, _ bool) (Object, error) {
				n, err := t.Float(x)
				return t.NewBool(n == v.x || n == v.y), err
			},
		},
	})
}

// protoBits is the value of Bits, a mutable set of 64 bits.
type protoBits struct{ bits uint64 }

func newBitsClass() *Class[*protoBits] {
	set := func(f func(a, b uint64) uint64, inPlace bool) Operator[*protoBits] {
		return func(t *Thread, v *protoBits, other Object, reflected bool) (Object, error) {
			c := ClassOf[*protoBits](t)
			w, ok := c.Value(t, other)
			if !ok {
				return NotImplemented, nil
			}
			if inPlace {
				v.bits = f(v.bits, w.bits)
				return t.Self(), nil
			}
			return c.Bind(t, &protoBits{f(v.bits, w.bits)})
		}
	}
	shift := func(f func(a uint64, n uint) uint64) Operator[*protoBits] {
		return func(t *Thread, v *protoBits, other Object, reflected bool) (Object, error) {
			n, err := t.Int(other)
			if err != nil || reflected {
				return NotImplemented, nil
			}
			return ClassOf[*protoBits](t).Bind(t, &protoBits{f(v.bits, uint(n))})
		}
	}
	number := func(t *Thread, v *protoBits, _ Object, _ bool) (Object, error) { return t.NewInt(int64(v.bits)), nil }
	compare := func(f func(a, b uint64) bool) Operator[*protoBits] {
		return func(t *Thread, v *protoBits, other Object, _ bool) (Object, error) {
			w, ok := ClassOf[*protoBits](t).Value(t, other)
			if !ok {
				n, err := t.Int(other)
				if err != nil {
					return NotImplemented, nil
				}
				w = &protoBits{uint64(n)}
			}
			return t.NewBool(f(v.bits, w.bits)), nil
		}
	}
	or, and, xor := func(a, b uint64) uint64 { return a | b }, func(a, b uint64) uint64 { return a & b }, func(a, b uint64) uint64 { return a ^ b }
	return NewClass(ClassDef[*protoBits]{
		Name: "Bits", Owned: true,
		New: func(t *Thread, args Args) (*protoBits, error) {
			b := &protoBits{}
			return b, args.Unpack("Bits", &b.bits)
		},
		Methods: map[string]Method[*protoBits]{"add": func(t *Thread, v *protoBits, args Args) (Object, error) {
			var n uint
			err := args.Unpack("add", &n)
			v.bits |= 1 << n
			return t.Self(), err
		}},
		Operators: map[string]Operator[*protoBits]{
			"|": set(or, false), "&": set(and, false), "^": set(xor, false), "|=": set(or, true), "&=": set(and, true), "^=": set(xor, true),
			"<<": shift(func(a uint64, n uint) uint64 { return a << n }), ">>": shift(func(a uint64, n uint) uint64 { return a >> n }),
			"invert": func(t *Thread, v *protoBits, _ Object, _ bool) (Object, error) {
				return ClassOf[*protoBits](t).Bind(t, &protoBits{^v.bits})
			},
			"divmod": func(t *Thread, v *protoBits, other Object, reflected bool) (Object, error) {
				return t.NewTuple(t.Self(), other, t.NewBool(reflected))
			},
			"int": number, "index": number,
			"len": func(t *Thread, v *protoBits, _ Object, _ bool) (Object, error) {
				n := 0
				for b := v.bits; b != 0; b &= b - 1 {
					n++
				}
				if v.bits == 1<<63 {
					n = -1
				}
				return t.NewInt(int64(n)), nil
			},
			"==": compare(func(a, b uint64) bool { return a == b }), "<=": compare(func(a, b uint64) bool { return a&^b == 0 }),
			"<": compare(func(a, b uint64) bool { return a&^b == 0 && a != b }),
		},
	})
}

func TestClassOperators(t *testing.T) {
	module := NewModule("ops", Members{"Vec": newVecClass(), "Bits": newBitsClass()})
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	defer closeTestInterpreter(t, k)
	if err := k.Exec(context.Background(), `
from ops import Vec, Bits
import operator

def fails(kind, text, f, *args):
    try:
        r = f(*args)
    except kind as e:
        assert text in str(e), (e, text)
    else:
        assert False, (r, text)

a, b = Vec(1, 2), Vec(x=3, y=5)
for got, want in [
    (a + b, 'Vec(4, 7)'), (b - a, 'Vec(2, 3)'), (a * 2, 'Vec(2, 4)'), (2 * a, 'Vec(2, 4)'), (10 - a, 'Vec(9, 8)'),
    (b / a, 'Vec(3, 2.5)'), (b // 2, 'Vec(1, 2)'), (b % 2, 'Vec(1, 1)'), (a ** 2, 'Vec(1, 4)'), (2 ** a, 'Vec(2, 4)'),
    (a @ b, '13.0'), (-a, 'Vec(-1, -2)'), (+a, 'Vec(1, 2)'), (abs(-a), 'Vec(1, 2)'), (float(b), '3.0'),
    (sum([a, b], Vec(0, 0)), 'Vec(4, 7)'), (a.__radd__(b), 'Vec(4, 7)'), (a.__rsub__(b), 'Vec(2, 3)'), (pow(a, 2), 'Vec(1, 4)'),
]:
    assert repr(got) == want, (got, want)
c = a
c += b
assert repr(c) == 'Vec(4, 7)' and repr(a) == 'Vec(1, 2)'
assert bool(a) and not Vec(0, 0) and 2 in a and 3 not in a
fails(TypeError, "unsupported operand type(s) for +: 'ops.Vec' and 'str'", operator.add, a, 'x')
fails(TypeError, "unsupported operand type(s) for +: 'NoneType' and 'ops.Vec'", operator.add, None, a)
fails(TypeError, "unsupported operand type(s) for @: 'ops.Vec' and 'int'", operator.matmul, a, 2)
fails(TypeError, "unsupported operand type(s) for ** or pow(): 'ops.Vec', 'int', 'int'", pow, a, 2, 3)
fails(TypeError, 'must be real number, not str', operator.contains, a, 'x')
fails(TypeError, "bad operand type for unary ~", operator.invert, a)
fails(TypeError, "object of type 'ops.Vec' has no len()", len, a)

# Another class gets its turn.
class Other:
    def __radd__(self, o): return ('radd', o)
    def __add__(self, o): return NotImplemented
    def __eq__(self, o): return 'other'
o = Other()
assert (a + o)[0] == 'radd' and (a == o) == 'other'
fails(TypeError, 'unsupported operand', operator.add, o, a)

# Equality and hash.
assert a == Vec(1, 2) and not a != Vec(1, 2) and a != b and a != 1 and not a == 1
assert {a: 1, b: 2}[Vec(1.0, 2.0)] == 1 and hash(a) == hash(Vec(1, 2)) and len({a, b, Vec(1, 2)}) == 2
fails(TypeError, "'<' not supported between instances of 'ops.Vec' and 'ops.Vec'", operator.lt, a, b)

x, y = Bits(5), Bits(3)
assert (int(x | y), int(x & y), int(x ^ y), int(x << 2), int(x >> 1)) == (7, 1, 6, 20, 2)
assert int(~x & Bits(255 & 0xffff)) == 250 and len(x) == 2 and [10, 11, 12, 13][y] == 13 and hex(x) == '0x5'
z = x
z |= y
assert z is x and int(x) == 7
z &= Bits(6); z ^= Bits(1)
assert z is x and int(x) == 7
assert x.add(4).add(5) is x and int(x) == 55
d = divmod(x, 3); e = divmod('q', x)
assert d[0] is x and d[1:] == (3, False) and e[0] is x and e[1:] == ('q', True)
fails(TypeError, 'unsupported operand', lambda: 1 << x)
assert x == 55 and 55 == x and x != 54 and y < x and y <= x and not x < y and x > y and x >= y and y <= 3 and 3 >= y
assert x != 'a' and not x == 'a'
fails(TypeError, "'<' not supported between instances of 'ops.Bits' and 'str'", operator.lt, x, 'a')
fails(TypeError, "unhashable type", hash, x)
fails(RuntimeError, 'ops.Bits operator len returned a negative length', len, Bits(1 << 63))
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}
}

// protoInts is the value of the classes of ints: a list of them.
type protoInts struct {
	items []int64
	len   func() (int, error)
}

func newIntsClass(name string, mutable bool, more func(*ClassDef[*protoInts])) *Class[*protoInts] {
	seq := &Sequence[*protoInts]{
		Len: func(_ *Thread, v *protoInts) (int, error) {
			if v.len != nil {
				return v.len()
			}
			return len(v.items), nil
		},
		Item: func(t *Thread, v *protoInts, i int) (Object, error) { return t.NewInt(v.items[i]), nil },
	}
	if mutable {
		seq.Set = func(t *Thread, v *protoInts, i int, value Object) error {
			n, err := t.Int(value)
			if err == nil {
				v.items[i] = n
			}
			return err
		}
		seq.Delete = func(t *Thread, v *protoInts, i int) error {
			v.items = slices.Delete(v.items, i, i+1)
			return nil
		}
	}
	def := ClassDef[*protoInts]{
		Name: name, Owned: true, Sequence: seq,
		New: func(t *Thread, args Args) (*protoInts, error) {
			v := &protoInts{}
			return v, t.ToGo(args.Arg(0), &v.items)
		},
	}
	if more != nil {
		more(&def)
	}
	return NewClass(def)
}

func TestClassSequence(t *testing.T) {
	count := 0
	module := NewModule("seq", Members{
		"Ints":   newIntsClass("Ints", true, nil),
		"ROInts": newIntsClass("ROInts", false, nil),
		"Fast": newIntsClass("Fast", false, func(def *ClassDef[*protoInts]) {
			def.Iter = func(t *Thread, v *protoInts) (Object, error) {
				count++
				list, err := t.FromGo(v.items)
				if err != nil {
					return Object{}, err
				}
				iter, err := t.Eval("iter")
				if err != nil {
					return Object{}, err
				}
				return t.Call(iter, list)
			}
			def.Compare = func(_ *Thread, v, w *protoInts) (int, error) { return slices.Compare(v.items, w.items), nil }
		}),
		"Bad": newIntsClass("Bad", false, func(def *ClassDef[*protoInts]) {
			def.New = func(t *Thread, args Args) (*protoInts, error) {
				return &protoInts{len: func() (int, error) { return -5, nil }}, nil
			}
		}),
		"Huge": newIntsClass("Huge", false, func(def *ClassDef[*protoInts]) {
			def.New = func(t *Thread, args Args) (*protoInts, error) {
				return &protoInts{items: []int64{1}, len: func() (int, error) { return math.MaxInt, nil }}, nil
			}
			def.Sequence.Item = func(*Thread, *protoInts, int) (Object, error) { return Object{}, LookupError }
		}),
	})
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	defer closeTestInterpreter(t, k)
	if err := k.Exec(context.Background(), `
import collections.abc, itertools, operator, random
from seq import Ints, ROInts, Fast, Bad, Huge

def outcome(f, *args):
    try:
        return f(*args)
    except Exception as e:
        return type(e), str(e).replace('ROInts', 'Ints').replace('Ints', 'list')

# As a list does it: every index and slice of the lengths 0 to 5, to read, assign and
# delete.
values = [None, -7, -6, -5, -2, -1, 0, 1, 2, 4, 5, 6, 1 << 70, -1 << 70]
keys = [v for v in values if v is not None] + [True, 'a', None, 1.5, (1, 2)]
keys += [slice(a, b, c) for a in values for b in values for c in (None, 1, 2, -1, -3, 1 << 70)]
keys += [slice('a'), slice(None, None, 0)]
n = 0
for size in range(6):
    items = list(range(10, 10 + size))
    for key in keys:
        n += 1
        want = outcome(operator.getitem, items, key)
        for cls in (Ints, ROInts):
            got = outcome(operator.getitem, cls(items), key)
            assert got == want, (size, key, got, want)
        ours, theirs = Ints(items), list(items)
        a, b = outcome(operator.delitem, ours, key), outcome(operator.delitem, theirs, key)
        assert a == b and list(ours) == theirs, (size, key, a, b, list(ours), theirs)
        value = 99 if not isinstance(key, slice) else list(range(50, 50 + (len(want) if type(want) is list else 1)))
        ours, theirs = Ints(items), list(items)
        a, b = outcome(operator.setitem, ours, key, value), outcome(operator.setitem, theirs, key, value)
        assert a == b and list(ours) == theirs, (size, key, a, b, list(ours), theirs)
assert n > 7000, n

s = Ints([3, 1, 2, 1])
assert (len(s), list(s), sorted(s), list(reversed(s)), sum(s), max(s)) == (4, [3, 1, 2, 1], [1, 1, 2, 3], [1, 2, 1, 3], 7, 3)
assert 2 in s and 9 not in s and s.index(1) == 1 and s.index(1, 2) == 3 and s.count(1) == 2
assert outcome(s.index, 9)[0] is ValueError
assert isinstance(s, collections.abc.Sequence) and not isinstance(s, collections.abc.MutableSequence)
match s:
    case [3, *rest, last]: assert (rest, last) == ([1, 2], 1)
    case _: assert False
a, *b = s
assert (a, b) == (3, [1, 2, 1])
s[1:3] = (n for n in (7, 8))
assert list(s) == [3, 7, 8, 1]
s[:] = s
s[::-1] = s
assert list(s) == [1, 8, 7, 3]
assert outcome(operator.setitem, s, slice(1, 3), [1]) == (ValueError, 'attempt to assign sequence of size 1 to slice of size 2')
assert outcome(operator.setitem, s, slice(1, 3), 5) == (TypeError, 'must assign iterable to a slice')
assert outcome(operator.setitem, s, 0, 'x')[0] is TypeError and list(s) == [1, 8, 7, 3]
assert outcome(operator.setitem, s, slice(1, 3), [5, 'x'])[0] is TypeError and list(s) == [1, 5, 7, 3]
r = ROInts([1])
assert outcome(operator.setitem, r, 0, 1) == (TypeError, "'seq.list' object does not support item assignment")
assert outcome(operator.delitem, r, 0) in [(TypeError, "'seq.list' object does not support item deletion"), (TypeError, "'seq.list' object doesn't support item deletion")]

# The key changes the sequence while its __index__ runs.
class Key:
    def __index__(self):
        del s[:]
        return 2
assert outcome(operator.getitem, s, Key())[0] is IndexError and len(s) == 0
s = Ints([1, 2, 3, 4])
assert s[Key():] == []
s = Ints([1, 2, 3, 4])
assert outcome(operator.setitem, s, slice(Key(), None), [1, 2])[0] is ValueError

# An iterator sees what is there at each step.
s = Ints([1, 2])
it = iter(s)
assert next(it) == 1
del s[:]
assert list(it) == [] and it.__length_hint__() == 0

f = Fast([1, 2, 3])
assert list(f) == [1, 2, 3] and 2 in f and f < Fast([1, 3]) and f == Fast([1, 2, 3]) and f != [1, 2, 3] and f >= Fast([])
assert max(Fast([1]), f, Fast([0])) is f

bad = Bad()
for g in (len, list, lambda b: b[0], lambda b: b[1:], lambda b: 1 in b):
    assert outcome(g, bad) == (RuntimeError, 'seq.Bad Len returned a negative length'), outcome(g, bad)
huge = Huge()
assert outcome(operator.getitem, huge, slice(None)) == (LookupError, '')
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}
	if count != 2 {
		t.Errorf("Iter was called %d times", count)
	}
}

// protoCount is the value of Count, an iterator from n on that ends before end.
type protoCount struct{ n, end int64 }

func newCountClass() *Class[*protoCount] {
	return NewClass(ClassDef[*protoCount]{
		Name: "Count", Owned: true,
		New: func(t *Thread, args Args) (*protoCount, error) {
			c := &protoCount{}
			return c, args.Unpack("Count", &c.end)
		},
		Next: func(t *Thread, c *protoCount) (Object, bool, error) {
			if c.n == c.end {
				return Object{}, false, nil
			}
			if c.n++; c.n == 1000 && c.end == 2000 {
				return Object{}, false, ValueError.Errorf("a thousand")
			}
			return t.NewInt(c.n - 1), true, nil
		},
	})
}

func TestClassIterator(t *testing.T) {
	counts := newCountClass()
	trees := NewClass(ClassDef[int]{
		Name: "Tree",
		New:  func(t *Thread, args Args) (n int, err error) { return n, args.Unpack("Tree", &n) },
		Iter: func(t *Thread, n int) (Object, error) {
			if n < 0 {
				return t.NewInt(1), nil
			}
			return counts.Bind(t, &protoCount{end: int64(n)})
		},
		Call: func(t *Thread, n int, args Args) (Object, error) {
			var a, b int
			err := args.Unpack("Tree", &a, &b)
			return t.NewInt(int64(100*n + 10*a + b)), err
		},
		Signatures: map[string]string{"__call__": "a, /, b=2"},
	})
	module := NewModule("iters", Members{"Count": counts, "Tree": trees})
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	defer closeTestInterpreter(t, k)
	if err := k.Exec(context.Background(), `
import inspect, itertools
from iters import Count, Tree

def fails(kind, text, f, *args):
    try:
        f(*args)
    except kind as e:
        assert str(e) == text, e
    else:
        assert False, text

c = Count(3)
assert iter(c) is c and next(c) == 0 and list(c) == [1, 2] and list(c) == [] and next(c, 'end') == 'end'
fails(StopIteration, '', next, c)
fails(StopIteration, '', c.__next__)
fails(ValueError, 'a thousand', sum, Count(2000))
assert [x for x in Tree(3)] == [0, 1, 2] and dict(zip('ab', Tree(5))) == {'a': 0, 'b': 1} and 4 in Tree(5)
assert list(itertools.chain(Tree(2), Tree(1))) == [0, 1, 0]
fails(TypeError, "iters.Tree.__iter__() must return an iterator, not int", list, Tree(-1))
t = Tree(3)
assert t(1) == 312 and t(4, b=5) == 345 and callable(t) and not callable(c)
fails(TypeError, "Tree.__call__() missing 1 required positional argument: 'a'", t)
assert str(inspect.signature(t)) == '(a, /, b=2)', inspect.signature(t)
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}

	// A loop of Go code over an iterator without an end stops at the end of the ctx.
	for _, src := range []string{"sum(Count(-1))", "-1 in Count(-1)", "for _ in Count(-1): pass"} {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		if err := k.Exec(ctx, src); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: error %v, want the end of the ctx", src, err)
		}
		cancel()
	}
}

func TestClassContextManager(t *testing.T) {
	var log []string
	exit := func(t *Thread, name string, exc Object) (bool, error) {
		text, err := t.Repr(exc)
		if err != nil {
			return false, err
		}
		log = append(log, name+" "+text)
		if name == "fails" {
			return false, OSError.Errorf("exit")
		}
		return name == "handles", nil
	}
	newName := func(t *Thread, args Args) (s string, err error) { return s, args.Unpack("CM", &s) }
	module := NewModule("cms", Members{
		"Plain": NewClass(ClassDef[string]{Name: "Plain", New: newName, Exit: exit}),
		"Entered": NewClass(ClassDef[string]{Name: "Entered", New: newName, Exit: exit, Enter: func(t *Thread, name string) (Object, error) {
			if name == "refuses" {
				return Object{}, PermissionError
			}
			return t.NewStr("entered " + name), nil
		}}),
	})
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	defer closeTestInterpreter(t, k)
	if err := k.Exec(context.Background(), `
import inspect
from cms import Plain, Entered
p = Plain('p')
with p as x:
    assert x is p
with Entered('e') as x:
    assert x == 'entered e'
with Entered('handles'):
    raise ValueError(1)
try:
    with Entered('refuses'):
        assert False
except PermissionError:
    pass
try:
    with Plain('passes'):
        raise ValueError(2)
except ValueError as e:
    assert e.args == (2,)
try:
    with Plain('fails'):
        raise ValueError(3)
except OSError as e:
    assert e.args == ('exit',) and type(e.__context__) is ValueError
assert str(inspect.signature(p.__exit__)) == '(exc_type, exc_value, traceback, /)'
try:
    p.__exit__()
except TypeError as e:
    assert 'Plain.__exit__() missing 3 required positional arguments' in str(e), e
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}
	if got, want := strings.Join(log, "\n"), "p None\ne None\nhandles ValueError(1)\npasses ValueError(2)\nfails ValueError(3)"; got != want {
		t.Errorf("log:\n%s\nwant:\n%s", got, want)
	}
}

// TestClassProtocolsUnbound checks that an ended binding is seen by every protocol.
func TestClassProtocolsUnbound(t *testing.T) {
	vec, ints, count := newVecClass(), newIntsClass("Ints", true, nil), newCountClass()
	cm := NewClass(ClassDef[int]{
		Name: "CM", Exit: func(*Thread, int, Object) (bool, error) { return false, nil },
		Call:    func(*Thread, int, Args) (Object, error) { return None, nil },
		Compare: func(_ *Thread, a, b int) (int, error) { return cmp.Compare(a, b), nil },
	})
	module := NewModule("gone", Members{"make": Func("make", func(t *Thread, _ Args) (Object, error) {
		var objs []Object
		add := func(obj Object, err error) Object {
			if err != nil {
				panic(err)
			}
			objs = append(objs, obj)
			return obj
		}
		v, i, c, m := add(vec.Bind(t, protoVec{1, 2})), add(ints.Bind(t, &protoInts{items: []int64{1}})), add(count.Bind(t, &protoCount{end: 5})), add(cm.Bind(t, 1))
		add(cm.Bind(t, 1))
		return joined(t.NewTuple(objs...))(vec.Release(t, v), ints.Release(t, i), count.Release(t, c), cm.Release(t, m))
	})})
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	defer closeTestInterpreter(t, k)
	if err := k.Exec(context.Background(), `
import gone, operator as op
v, i, c, m, live = gone.make()
def enter():
    with m: pass
for f in [lambda: v + 1, lambda: 1 + v, lambda: -v, lambda: bool(v), lambda: 1 in v, lambda: v == v, lambda: hash(v), lambda: float(v),
          lambda: len(i), lambda: i[0], lambda: i[:], lambda: op.setitem(i, 0, 1), lambda: op.delitem(i, 0), lambda: list(i), lambda: 1 in i,
          lambda: next(c), lambda: list(c), enter, lambda: m(), lambda: m < live, lambda: live < m, lambda: live == m]:
    try:
        r = f()
    except ReferenceError as e:
        assert str(e).endswith('object is no longer bound to a Go value')
    else:
        assert False, r
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}
}

// joined returns a function that returns obj and the errors that there are.
func joined(obj Object, err error) func(...error) (Object, error) {
	return func(errs ...error) (Object, error) { return obj, errors.Join(append(errs, err)...) }
}

func TestClassProtocolsPanics(t *testing.T) {
	op := func(*Thread, int, Object, bool) (Object, error) { return None, nil }
	seq := func() *Sequence[int] {
		return &Sequence[int]{Len: func(*Thread, int) (int, error) { return 0, nil }, Item: func(*Thread, int, int) (Object, error) { return None, nil }}
	}
	mapping := func() *Mapping[int] {
		return &Mapping[int]{Len: seq().Len, Get: func(*Thread, int, Object) (Object, bool, error) { return None, false, nil },
			Keys: func(*Thread, int) ([]Object, error) { return nil, nil }}
	}
	for _, c := range []struct {
		def  ClassDef[int]
		want string
	}{
		{ClassDef[int]{Sequence: &Sequence[int]{Len: seq().Len}}, "a Sequence needs Len and Item"},
		{ClassDef[int]{Sequence: seq(), Mapping: mapping()}, "both a Mapping and a Sequence"},
		{ClassDef[int]{Mapping: mapping(), Iter: func(*Thread, int) (Object, error) { return None, nil }}, "takes neither Iter nor Next"},
		{ClassDef[int]{Enter: func(*Thread, int) (Object, error) { return None, nil }}, "Enter needs Exit"},
		{ClassDef[int]{Operators: map[string]Operator[int]{"+": nil}}, "operator + is nil"},
		{ClassDef[int]{Operators: map[string]Operator[int]{"and": op}}, `there is no operator "and"`},
		{ClassDef[int]{Sequence: seq(), Operators: map[string]Operator[int]{"len": op}}, "operator len is that of"},
		{ClassDef[int]{Mapping: mapping(), Operators: map[string]Operator[int]{"in": op}}, "operator in is that of"},
		{ClassDef[int]{Equal: func(*Thread, int, int) (bool, error) { return true, nil }, Operators: map[string]Operator[int]{"!=": op}}, "operator != is that of Equal"},
		{ClassDef[int]{Compare: func(*Thread, int, int) (int, error) { return 0, nil }, Operators: map[string]Operator[int]{">": op}}, "operator > is that of Compare"},
		{ClassDef[int]{Signatures: map[string]string{"__call__": "a"}}, "Signatures has __call__, which is no method"},
		{ClassDef[int]{Call: func(*Thread, int, Args) (Object, error) { return None, nil }, Docs: map[string]string{"__call__": "a"}}, "Docs has __call__, which is no method"},
	} {
		func() {
			defer func() {
				if got := fmt.Sprint(recover()); !strings.Contains(got, c.want) {
					t.Errorf("panic %q, want %q", got, c.want)
				}
			}()
			c.def.Name = "C"
			NewClass(c.def)
		}()
	}
}

// BenchmarkClassProtocols measures the protocols, each once in a turn of a Python
// loop. The time of the loop alone is that of "pass".
func BenchmarkClassProtocols(b *testing.B) {
	module := NewModule("bench", Members{"Vec": newVecClass(), "Ints": newIntsClass("Ints", true, nil), "Count": newCountClass()})
	for _, c := range [][2]string{
		{"pass", "for _ in r: pass"}, {"add", "for _ in r: v + v"}, {"equal", "for _ in r: v == v"}, {"item", "for _ in r: s[1]"},
		{"set", "for _ in r: s[1] = 1"}, {"next", "for _ in Count(len(r)): pass"}, {"sequence", "for _ in Ints(l): pass"},
	} {
		b.Run(c[0], func(b *testing.B) {
			it := startTestInterpreter(b, func(o *Options) { o.Modules = []*Module{module} })
			defer closeTestInterpreter(b, it)
			if err := it.Exec(context.Background(), fmt.Sprintf("from bench import *\nr = range(%d)\nl = [1] * len(r)\nv = Vec(1, 2)\ns = Ints([1, 2])", b.N)); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			if err := it.Exec(context.Background(), c[1]); err != nil {
				b.Fatal(err)
			}
		})
	}
}
