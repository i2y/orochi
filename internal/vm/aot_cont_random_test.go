package vm

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

const aotContWorld = `
import sys
nan = float('nan')
class K:
    def __init__(self, v): self.v = v
    def __hash__(self): return hash(self.v)
    def __eq__(self, o): log.append(1); return self.v == (o.v if isinstance(o, K) else o)
    def __repr__(self): return 'K(%r)' % (self.v,)
class S2(str): pass
pool = [1, 1.0, True, 0, -0.0, False, -1, -2, -1.0, nan, 2**61 - 1, 2**61 - 2, 2**80, 2.0**80, None, 'a', 'b', 'c', 'dd', '\u65e5', b'a', (1, 2), (1.0, True, 2), (1.0, 2), ((-1,), 'x'), 8, 16, 24, 32, 40, K(1), K('a'), S2('a'), 1024, 5, 13, 21, [1]]
d = {}
s = set()
l = []
its = []
def mk(k):
    return [lambda: iter(d), lambda: iter(d.values()), lambda: iter(d.items()), lambda: iter(s), lambda: iter(l), lambda: reversed(l), lambda: enumerate(d.items()), lambda: enumerate(l, 3), lambda: zip(l, d), lambda: zip(d, s), lambda: zip(s, l), lambda: zip(d.values(), 'abcde'), lambda: enumerate(zip(l, s)), lambda: zip(l, range(5), d), lambda: zip(enumerate(l), d), lambda: enumerate(s, sys.maxsize - 1), lambda: enumerate(enumerate(d)), lambda: zip(l, d, strict=True)][k]()
def hints():
    out = []
    for i in its:
        try: out.append(i.__length_hint__())
        except Exception as e: out.append(type(e).__name__)
    return out
def state(): return repr((d, s, l, sys.getsizeof(d), sys.getsizeof(s), sys.getsizeof(l), len(log), hints()))
def nx(i):
    try: return repr(next(i))
    except Exception as e: return type(e).__name__ + str(e)
`

// TestAOTContRandom runs random operations on a dict, a set, a list and
// iterators of them in two worlds: with the operations of compiled code in
// one, and the interpreter's in the other. After each the results, the
// exceptions, the contents and their order, the sizes and the calls of __eq__
// are the same.
func TestAOTContRandom(t *testing.T) {
	a := newAttrTest(t)
	done, all := map[string]int{}, map[string]int{}
	for seed := range 50 {
		w := [2]Value{PyDict_New(), PyDict_New()}
		for i := range w {
			PyDict_SetItemString(a.ts, w[i], "__builtins__", PyEval_GetBuiltins(a.ts))
			PyDict_SetItemString(a.ts, w[i], "log", PyList_New(0).value())
			g := a.globals
			a.globals = w[i]
			a.run(aotContWorld)
			a.globals = g
		}
		in := func(i int, src string) (Value, string) {
			v := PyRun_StringFlags(a.ts, []byte(src), Py_eval_input, w[i], w[i], nil)
			if v.IsNULL() {
				typ := PyErr_Occurred(a.ts).TpName
				PyErr_Clear(a.ts)
				return NULL, "raises " + typ
			}
			return v, asStr(PyObject_Repr(a.ts, v)).goString()
		}
		get := func(e string) Value { v, _ := in(0, e); return v }
		r := rand.New(rand.NewSource(int64(seed)))
		var hist []string
		npool := 38
		if r.Intn(2) == 0 {
			npool = 21 // no keys with code or tuples
		}
		nits := 0
		kinds := []int{}
		for range 120 {
			p, q := r.Intn(npool), r.Intn(npool)
			pk, qk := get(fmt.Sprintf("pool[%d]", p)), get(fmt.Sprintf("pool[%d]", q))
			d, s, l := get("d"), get("s"), get("l")
			var expr, got string
			ok := false
			res := func(v Value) string { return asStr(PyObject_Repr(a.ts, v)).goString() }
			op := r.Intn(24)
			if op < 9 && nits > 0 {
				op = 100
			}
			switch op {
			case 100:
				i := r.Intn(nits)
				if r.Intn(8) == 0 {
					which := r.Intn(2)
					expr = fmt.Sprintf([]string{"list(its[%d])", "tuple(its[%d])"}[which], i)
					var v Value
					if which == 0 {
						v, ok = AOTListOf(a.ts, get(fmt.Sprintf("its[%d]", i)))
					} else {
						v, ok = AOTTupleOf(a.ts, get(fmt.Sprintf("its[%d]", i)))
					}
					if ok {
						got = res(v)
					}
					break
				}
				expr = fmt.Sprintf("nx(its[%d])", i)
				it := get(fmt.Sprintf("its[%d]", i))
				var v Value
				st := AOTIterStop
				if r.Intn(2) == 0 && (kinds[i] == 2 || kinds[i] >= 6 && kinds[i] != 13) {
					var x, y Value
					x, y, st = AOTPairNext(a.ts, it)
					if st == AOTIterItem {
						v = PyTuple_Pack(x, y)
					}
				} else {
					v, st = AOTNext(a.ts, it)
				}
				if st == AOTIterItem && r.Intn(6) == 0 && kinds[i] < 6 && kinds[i] != 4 {
					AOTIterBack(it)
					v, st = AOTNext(a.ts, it)
				}
				switch st {
				case AOTIterItem:
					PyDict_SetItemString(a.ts, w[0], "_x", v)
					_, got = in(0, "repr(_x)")
					ok = true
				case AOTIterEnd:
					got, ok = "'StopIteration'", true
				}
			case 9, 10, 0, 1:
				expr = fmt.Sprintf("d.__setitem__(pool[%d], pool[%d])", p, q)
				ok, got = AOTDictStore(a.ts, d, pk, qk), "None"
			case 11, 12, 2:
				expr = fmt.Sprintf("d.__delitem__(pool[%d])", p)
				ok, got = AOTDictDelete(a.ts, d, pk), "None"
			case 13, 3:
				expr = fmt.Sprintf("(pool[%d] in d, d.get(pool[%d]))", p, p)
				v, found, k := AOTDictFind(a.ts, d, pk)
				if !found {
					v = Py_None
				}
				ok, got = k, res(PyTuple_Pack(PyBool_FromLong(found), v))
			case 14, 15, 4, 5:
				expr = fmt.Sprintf("s.add(pool[%d])", p)
				ok, got = AOTSetPut(a.ts, s, pk), "None"
			case 16:
				expr = fmt.Sprintf("s.discard(pool[%d])", p)
				_, ok = AOTSetDiscard(a.ts, s, pk)
				got = "None"
			case 17:
				expr = fmt.Sprintf("pool[%d] in s", p)
				var f bool
				f, ok = AOTSetHas(a.ts, s, pk)
				got = res(PyBool_FromLong(f))
			case 18, 6:
				expr = fmt.Sprintf("l.append(pool[%d])", p)
				ok, got = AOTListPush(a.ts, l, pk), "None"
			case 19:
				expr = "(l.pop(0), None)[1]"
				ok, got = AOTListPop(a.ts, l, 0), "None"
			case 20, 7, 8:
				k := r.Intn(18)
				_, _ = in(0, fmt.Sprintf("its.append(mk(%d))", k))
				_, _ = in(1, fmt.Sprintf("its.append(mk(%d))", k))
				kinds = append(kinds, k)
				hist = append(hist, fmt.Sprintf("its.append(mk(%d))", k))
				nits++
				continue
			case 21:
				if r.Intn(2) == 0 {
					expr = "s.update(l)"
					ok, got = AOTSetUpdate(a.ts, s, l), "None"
				} else {
					expr = "d.update(_e)"
					in(1, "(_e := {}) or None")
					in(1, "(_e := dict.fromkeys(l)) and None")
					in(0, "(_e := {}) or None")
					in(0, "(_e := dict.fromkeys(l)) and None")
					if e := get("_e"); !e.IsNULL() {
						ok, got = AOTDictUpdate(a.ts, d, e), "None"
					}
				}
			case 22:
				expr = "s.update(_e)"
				in(0, "(_e := set(d)) and None")
				in(1, "(_e := set(d)) and None")
				if e := get("_e"); !e.IsNULL() {
					ok, got = AOTSetUpdate(a.ts, s, e), "None"
				}
			case 23:
				expr = fmt.Sprintf("(l.index(pool[%d]), l.count(pool[%d]), pool[%d] in l)", p, p, p)
				i, ok1 := AOTSeqIndex(a.ts, l, pk)
				n, ok2 := AOTSeqCount(a.ts, l, pk)
				h, ok3 := AOTSeqHas(a.ts, l, pk)
				ok = ok1 && ok2 && ok3
				got = res(PyTuple_Pack(MakeInt(i), MakeInt(n), PyBool_FromLong(h)))
			}
			kind := strings.TrimRight(strings.SplitN(strings.TrimPrefix(expr, "("), "(", 2)[0], "0123456789]")
			all[kind]++
			if ok {
				done[kind]++
			}
			hist = append(hist, fmt.Sprintf("%s  # compiled %v", expr, ok))
			if PyErr_Occurred(a.ts) != nil {
				t.Fatalf("an exception is set after %s", expr)
			}
			if !ok {
				_, got = in(0, expr)
			}
			_, want := in(1, expr)
			_, s0 := in(0, "state()")
			_, s1 := in(1, "state()")
			if got != want || s0 != s1 {
				t.Fatalf("seed %d %s (ok %v): %s, want %s\n%s\n%s\n%s", seed, expr, ok, got, want, s0, s1, strings.Join(hist, "\n"))
			}
		}
	}
	for kind, n := range all {
		if n > 100 && done[kind] < n/20 {
			t.Errorf("compiled code did %d of %d %s", done[kind], n, kind)
		}
	}
}
