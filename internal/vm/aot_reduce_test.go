package vm

import (
	"cmp"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

// The tests of aot_reduce.go make each call next to the builtin's own, on the
// same operands. Where the function reports that it does not cover them, the
// builtin raises, or an item is of a type whose methods are Python code.

// aotReduceCheck compares what the function of compiled code found, r and ok,
// with what the builtin returns.
func aotReduceCheck(t *testing.T, ts *ThreadState, name string, r Value, ok, known bool, want Value) (covered bool) {
	t.Helper()
	raised := want.IsNULL()
	PyErr_Clear(ts)
	switch {
	case !ok:
		if !raised && known {
			t.Errorf("%s: not covered, want %s", name, reprOf(t, ts, want))
		}
	case raised:
		t.Errorf("%s: %s, and the builtin raises", name, reprOf(t, ts, r))
	case !Is(r, want) && (Py_TYPE(r) != Py_TYPE(want) || reprOf(t, ts, r) != reprOf(t, ts, want)):
		t.Errorf("%s: %s, want %s", name, reprOf(t, ts, r), reprOf(t, ts, want))
	}
	return ok
}

func TestAOTReduce(t *testing.T) {
	ts := listThreadState(t)
	pool := aotPool(t, ts)
	rnd := rand.New(rand.NewPCG(1, 2))
	covered := map[string]int{}
	none := MakeInt(-77)
	for range 6000 {
		// The items are neighbours in the pool, where most have an order.
		from := rnd.IntN(len(pool))
		items := make([]Value, rnd.IntN(5))
		known := true
		for i := range items {
			items[i] = pool[min(from+rnd.IntN(6), len(pool)-1)]
			known = known && aotKnown(items[i])
		}
		v := listFromSlice(items).value()
		if rnd.IntN(2) == 0 {
			v = PyTuple_Pack(items...)
		}
		name := reprOf(t, ts, v)
		for _, c := range []struct {
			name string
			f    func(ts *ThreadState, v, other Value) (Value, bool)
			op   func(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value
		}{{"min", AOTMinOf, builtin_min}, {"max", AOTMaxOf, builtin_max}} {
			r, ok := c.f(ts, v, NULL)
			want := c.op(ts, NULL, []Value{v}, nil)
			if aotReduceCheck(t, ts, c.name+" of "+name, r, ok, known, want) {
				covered[c.name]++
				if !Is(r, want) {
					t.Errorf("%s of %s is another object", c.name, name)
				}
			}
			if r, ok := c.f(ts, v, none); len(items) == 0 && (!ok || !Is(r, none)) {
				t.Errorf("%s of no items with a default: %t", c.name, ok)
			}
		}
		r, ok := AOTAnyOf(ts, v)
		if aotReduceCheck(t, ts, "any of "+name, boolValue(r), ok, known, builtin_any(ts, NULL, v)) {
			covered["any"]++
		}
		r, ok = AOTAllOf(ts, v)
		if aotReduceCheck(t, ts, "all of "+name, boolValue(r), ok, known, builtin_all(ts, NULL, v)) {
			covered["all"]++
		}
	}
	for _, name := range []string{"min", "max", "any", "all"} {
		if covered[name] < 1000 {
			t.Errorf("only %d calls of %s are covered", covered[name], name)
		}
	}
}

func TestAOTSumRange(t *testing.T) {
	ends := []int64{0, 1, 2, 3, 7, -1, -2, -9, 100, 1 << 31, 1<<32 + 1, 1 << 62, math.MaxInt64 - 1, math.MaxInt64, math.MinInt64, math.MinInt64 + 1}
	small := func(x int64) bool { return x > -1<<20 && x < 1<<20 }
	covered := 0
	for _, lo := range ends {
		for _, hi := range ends {
			for _, step := range ends {
				for _, start := range ends {
					// n*(2*lo + (n-1)*step)/2 + start, in ints of any size.
					n := new(big.Int)
					if step > 0 && lo < hi || step < 0 && lo > hi {
						n.Sub(big.NewInt(hi), big.NewInt(lo))
						n.Quo(n.Sub(n, big.NewInt(int64(cmp.Compare(step, 0)))), big.NewInt(step))
						n.Add(n, big.NewInt(1))
					}
					want := new(big.Int).Sub(n, big.NewInt(1))
					want.Mul(want, big.NewInt(step))
					want.Add(want, new(big.Int).Lsh(big.NewInt(lo), 1))
					want.Rsh(want.Mul(want, n), 1)
					want.Add(want, big.NewInt(start))
					r, ok := AOTSumRange(lo, hi, step, start)
					if ok && (step == 0 || want.Cmp(big.NewInt(r)) != 0) {
						t.Errorf("sum(range(%d, %d, %d), %d): %d, want %s", lo, hi, step, start, r, want)
					}
					if ok {
						covered++
					} else if step != 0 && small(lo) && small(hi) && small(step) && small(start) {
						t.Errorf("sum(range(%d, %d, %d), %d): not covered", lo, hi, step, start)
					}
				}
			}
		}
	}
	if covered < 10000 {
		t.Errorf("only %d sums are covered", covered)
	}
}

func boolValue(b bool) Value {
	if b {
		return Py_True
	}
	return Py_False
}

func TestAOTNumberBuiltins(t *testing.T) {
	ts := listThreadState(t)
	pool := aotPool(t, ts)
	for _, a := range pool {
		for _, b := range pool {
			r, ok := AOTDivmod(ts, a, b)
			aotReduceCheck(t, ts, "divmod of "+reprOf(t, ts, a)+", "+reprOf(t, ts, b), r, ok,
				aotClassOf(a) == aotNumber && aotClassOf(b) == aotNumber, builtin_divmod(ts, NULL, []Value{a, b}))
		}
	}

	ints := []int64{0, 1, -1, 2, 3, -3, 7, 10, 97, -1000, 1<<31 - 1, 1 << 32, 1000000007, 1<<62 + 1, math.MaxInt64 - 1, math.MaxInt64, math.MinInt64}
	for _, a := range ints {
		for _, b := range ints {
			for _, m := range ints {
				args := []Value{MakeInt(a), MakeInt(b), MakeInt(m)}
				r, ok := AOTPowMod(a, b, m)
				// The interpreter has the inverses and the negative moduli.
				aotReduceCheck(t, ts, "pow of "+reprOf(t, ts, PyTuple_Pack(args...)), MakeInt(r), ok, b >= 0 && m > 0, builtin_pow(ts, NULL, args, nil))
			}
		}
	}

	floats := []float64{0, math.Copysign(0, -1), 0.5, 1.5, 2.5, -0.5, -1.5, -2.5, 0.49999999999999994, 4503599627370497.5, 1 << 53, 1<<62 + 1024,
		math.MaxInt64, math.MinInt64, 1e300, math.MaxFloat64, 5e-324, math.Inf(1), math.Inf(-1), math.NaN(), 2.675, 1.005, 1234.5678, -0.05}
	for _, x := range floats {
		r, ok := AOTRound(x)
		aotReduceCheck(t, ts, "round of "+reprOf(t, ts, MakeFloat(x)), MakeInt(r), ok, math.Abs(x) < 1<<63, builtin_round(ts, NULL, []Value{MakeFloat(x)}, nil))
		for _, n := range []int64{0, 1, 2, 3, -1, -2, 15, 17, 308, 400, -308, -400, math.MaxInt64, math.MinInt64} {
			r, ok := AOTRoundDigits(ts, x, n)
			args := []Value{MakeFloat(x), MakeInt(n)}
			aotReduceCheck(t, ts, "round of "+reprOf(t, ts, PyTuple_Pack(args...)), MakeFloat(r), ok, true, builtin_round(ts, NULL, args, nil))
		}
	}
}

// aotInstancesProgram makes objects whose __class__ is their type, and others:
// those that claim another class, and those whose types look attributes up in a
// way of their own.
const aotInstancesProgram = `
class Plain: pass
class Int(int): pass
class Str(str): pass
class Claims:
    __class__ = int
class Property:
    @property
    def __class__(self):
        asked.append(1)
        return float
class Getattr:
    def __getattr__(self, name): raise KeyError(name)
class Getattribute:
    def __getattribute__(self, name):
        asked.append(1)
        return str if name == '__class__' else object.__getattribute__(self, name)
class Below(Property): pass
class Hides(int):
    __class__ = str
class Meta(type): pass
class Made(metaclass=Meta): pass
asked = []
plain = [Plain(), Int(3), Str('x'), Made(), object(), len, print, lambda: 1, [], {}, set(), (), b'', None, True, 1, 2.5, 'x', 10**30,
         range(3), Ellipsis, NotImplemented, ValueError('x'), (i for i in ())]
others = [Claims(), Property(), Getattribute(), Below(), Hides(1), Getattr(), Made, Plain, int, Int, type]
`

func TestAOTIsInstance(t *testing.T) {
	ts := newInitializedThreadState(t)
	globals := PyModule_GetDict(ts, PyImport_AddModuleRef(ts, "__main__"))
	if PyRun_StringFlags(ts, []byte(aotInstancesProgram), Py_file_input, globals, globals, nil).IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	list := func(name string) []Value {
		var v Value
		if PyDict_GetItemStringRef(ts, globals, name, &v) <= 0 {
			t.Fatal(name)
		}
		return asList(v).ObItem
	}
	for _, name := range []string{"plain", "others"} {
		for _, v := range list(name) {
			for _, b := range []AOTBuiltin{AOTBuiltinInt, AOTBuiltinFloat, AOTBuiltinBool, AOTBuiltinStr} {
				r, ok := AOTIsInstance(ts, v, b)
				if len(list("asked")) != 0 {
					t.Fatalf("isinstance of %s ran Python code", Py_TYPE(v).TpName)
				}
				class := typeValue(aotBuiltinType(b))
				want := builtin_isinstance(ts, NULL, []Value{v, class})
				if PyRun_StringFlags(ts, []byte("asked.clear()"), Py_file_input, globals, globals, nil).IsNULL() {
					t.Fatal(formatExceptionForPanic(ts))
				}
				if want.IsNULL() {
					t.Fatal(formatExceptionForPanic(ts))
				}
				if ok && boolValue(r).O != want.O || !ok && name == "plain" {
					t.Errorf("isinstance of a %s, %s: %t, %t, want %t", Py_TYPE(v).TpName, asType(class).TpName, r, ok, Is(want, Py_True))
				}
			}
		}
	}
}
