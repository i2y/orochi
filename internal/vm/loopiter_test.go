package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestLoopIterators runs random nests of loops over every kind of iterable, which
// end in every way, in functions and generators.
func TestLoopIterators(t *testing.T) {
	checkSameAsCPython(t, `
import random, gc
r = random.Random(11)
data = {"L": [1, 2, 3], "E": [], "T": (4, 5), "R": range(3), "R0": range(0), "R2": range(9, 2, -3), "D": {1: 2, 3: 4}, "S": {7}, "FS": frozenset([8]), "ST": "ab", "B": b"xy", "BIG": range(2**70, 2**70 + 2)}
srcs = list(data) + ["D.items()", "D.keys()", "D.values()", "iter(L)", "iter(T)", "iter(R)", "iter(D)", "iter(S)", "reversed(L)", "enumerate(L)", "zip(L, T)", "(q for q in L)", "[q for q in T]", "it", "it"]
def block(depth, ind, names, gen):
    out = []
    for _ in range(r.randrange(1, 4)):
        k = r.random(); p = " " * ind
        if k < .55 and depth < 4:
            v = f"v{depth}"; s = r.choice(srcs)
            out.append(f"{p}for {v} in {s}:")
            out.append(f"{p} n += 1")
            if r.random() < .2: out.append(f"{p} if n % {r.randrange(2, 5)} == 0: {r.choice(['break', 'continue'])}")
            out += block(depth + 1, ind + 1, names + [v], gen)
            if r.random() < .15: out += [f"{p} break"]
            if r.random() < .3: out += [f"{p}else: out.append('else')"]
        elif k < .7: out.append(f"{p}out.append(({', '.join(names)},))")
        elif k < .76: out.append(f"{p}if n > {r.randrange(5, 60)}: return n")
        elif k < .82: out += [f"{p}try:", f"{p} for w in L: {{}}[w]", f"{p}except KeyError: n += 1"]
        elif k < .9: out.append(f"{p}out.append([(a, b) for a in {r.choice(srcs)} for b in {r.choice(srcs)}])")
        elif gen: out.append(f"{p}yield n")
        else: out.append(f"{p}it = iter({r.choice(['L', 'T', 'R', 'D', 'S'])})")
        if r.random() < .02: out.append(f"{p}if n > 9: raise ValueError(n)")
    return out
def limit(x): return x[:40] if len(x) > 40 else x
total = 0
for i in range(250):
    gen = r.random() < .4
    src = "def f(out):\n n = 0; it = iter(L)\n" + "\n".join(block(0, 1, ["n"], gen))
    ns = dict(data)
    exec(src, ns); f = ns["f"]
    for rep in range(3):
        out = []
        try:
            if gen and "yield" in src:
                a, b = f(out), f(out); res = []
                for z in range(60):
                    g = a if r.random() < .5 else b
                    try: res.append(next(g))
                    except StopIteration as e: res.append(e.value)
            else: res = f(out)
        except ValueError as e: res = repr(e)
        text = repr((res, [str(o).split(" at ")[0] for o in limit(out)], len(out)))
        total += len(out)
        if rep == 0 and i % 5 == 0: print(i, text[:300])
        assert rep == 0 or text == last or gen, (src, last, text)
        last = text
print(total)
`)
}

// TestLoopIteratorsEscape gets hold of the iterators of loops that run.
func TestLoopIteratorsEscape(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
class L(list): pass
class O: pass
def g(x):
    for a in x: yield a
    for a in x: yield a
    yield 'end'
def held():
    x = [1, 2, 3]
    i = g(x); next(i)
    its = [o for o in gc.get_referents(i) if type(o).__name__ == "list_iterator"]
    rest = list(i)
    for a in x:
        for b in [7, 8]:
            for o in its: assert list(o) == []
            rest.append(b)
    return rest
print(held())
def user():
    out = []
    it = iter([1, 2])
    for a in it: out.append(a)
    for a in [5, 6]: out.append((a, list(it)))
    for a in it: out.append(a)
    d = iter({1: 2}); r = iter(range(2)); t = iter((1, 2)); s = iter({3})
    for x in d, r, t, s:
        for a in x: out.append(a)
    for a in {1: 2}:
        for b in range(2):
            for c in (1, 2):
                for e in {3}: out.append([list(x) for x in (d, r, t, s)])
    return out
print(user())
def freed():
    o = O(); w = weakref.ref(o)
    for a in [o]: break
    for b in [1]: pass
    del o, a
    return w
w = freed()
for i in range(3): [0 for q in [1, 2]]
gc.collect()
print(w() is None)
def grow():
    x = [1, 2]; out = []
    for a in x:
        if len(x) < 6: x.append(a + 2)
        out.append(a)
    for a in x: x.clear(); out.append(a)
    d = {1: 1}
    try:
        for k in d: d[k + 1] = 1
    except RuntimeError as e: out.append(str(e))
    try:
        for k, v in d.items(): d[k + 9] = 1
    except RuntimeError as e: out.append(str(e))
    s = {1}
    try:
        for k in s: s.add(5)
    except RuntimeError as e: out.append(str(e))
    for k in {4: 5}: out.append(k)
    for k in {6}: out.append(k)
    return out
print(grow(), grow())
`)
}

// TestComprehensionLists fills lists by comprehensions of every length.
func TestComprehensionLists(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def sizes(n):
    l = list(range(n)); t = tuple(l); d = dict.fromkeys(l); s = set(l)
    out = [[x for x in l], [x for x in t], [x for x in range(n)], [x for x in d], [k for k, v in d.items()], [x for x in s],
           [x for x in l if x & 1], [x if x & 1 else 0 for x in l], [(x, y) for x in l[:3] for y in l], [x for x in iter(l)], [y for x in [l] for y in x]]
    for o in out: o.append(1)
    return [(len(o), sys.getsizeof(o), o[-3:]) for o in out]
for n in list(range(70)) + [100, 500, 999, 1000, 1001, 1500]:
    for rep in range(2): print(n, sizes(n))
def changes(k):
    l = [1, 2, 3, 4, 5, 6]
    a = [l.append(x) or x for x in l if len(l) < 20] if k == 0 else [l.pop() for x in l] if k == 1 else [(l.append(x) if len(l) < 30 else 0, x)[1] for x in l]
    return a, l
for k in range(3): print(changes(k), changes(k))
def fails(l):
    try: return [1 // x for x in l]
    except ZeroDivisionError: return "zero"
print(fails([1] * 9), fails([1] * 7 + [0, 1]))
def shrink(l):
    a = [x for x in l]
    sz = [sys.getsizeof(a)]
    while a: a.pop(); sz.append(sys.getsizeof(a))
    a.extend(l); sz.append(sys.getsizeof(a)); a.clear(); sz.append(sys.getsizeof(a)); a.append(1); sz.append(sys.getsizeof(a))
    return sz
print(shrink(range(40)), shrink(range(40)), shrink(list(range(9))))
`)
}

// TestLoopIteratorsJump sets f_lineno from one loop into another.
func TestLoopIteratorsJump(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def f(out, l):
    for a in l:
        out.append(('a', a))
    for b in (5, 6):
        out.append(('b', b))
        out.append('after b')
    for c in range(2):
        for d in {7: 8}.items():
            out.append(('d', d))
        out.append(('c', c))
    else:
        out.append('else')
    return out
first = f.__code__.co_firstlineno
def run(at, to, times=1):
    left = [times]
    def tr(frame, event, arg):
        if frame.f_code is not f.__code__: return None
        if event == 'line' and frame.f_lineno == first + at and left[0]:
            left[0] -= 1
            frame.f_lineno = first + to
        return tr
    out = []
    sys.settrace(tr)
    try: f(out, [1, 2, 3])
    except BaseException as e: out.append((type(e).__name__, str(e)))
    finally: sys.settrace(None)
    return out
for at in range(1, 13):
    for to in range(1, 13):
        print(at, to, run(at, to), len(f([], [1, 2])))
`)
}

// TestLoopIteratorsShown gets hold of the iterators of running loops in the
// other ways: the frame of a traceback, sys._current_frames and gc.get_objects.
func TestLoopIteratorsShown(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys, threading
def its(o): return [x for x in gc.get_referents(o) if type(x).__name__.endswith('iterator') and type(x).__name__ != 'callable_iterator']
# CPython makes no iterator for the loops over lists and tuples.
def names(kept): return [type(k).__name__ for k in kept if type(k).__name__ not in ('list_iterator', 'tuple_iterator')]
def same(kept, seqs):
    for s in seqs:
        for a in s: pass
        for a in s:
            for k in kept: assert list(k) == [], k
    return names(kept)
seqs = [[1, 2], (3, 4), range(5), {6: 7}, {8, 9}]
def boom(s):
    for a in s: raise ValueError(a)
def after(s, kept):
    for a in s:
        kept += its(sys._getframe())
    for a in s: assert all(list(k) == [] for k in kept)
def by_traceback(s):
    try: boom(s)
    except ValueError as e:
        got = its(e.__traceback__.tb_next.tb_frame)
        for g in got: list(g)
        return got
def agen(s):
    for a in s: yield a
for n in range(6):
    for s in seqs:
        kept = by_traceback(s)
        print(same(kept, seqs))
        kept = []; after(s, kept); print(len(kept) > 0, same(kept, seqs))
        g = agen(s); next(g); kept = its(g.gi_frame) + its(g); list(g)
        print(same(kept, seqs))
        print(its(g))
stop, on = threading.Event(), threading.Event()
def other():
    for r in range(8):
        for s in seqs:
            for a in s:
                on.set(); stop.wait(); stop.clear()
t = threading.Thread(target=other); t.start()
found = set()
while t.is_alive():
    if on.wait(0.01):
        on.clear()
        f = sys._current_frames().get(t.ident)
        while f is not None and f.f_code.co_name != 'other': f = f.f_back
        if f is not None:
            kept = its(f)
            f = None
            found.update(names(kept))
        stop.set()
t.join()
for k in kept: assert list(k) == []
print(sorted(found))
print(same(kept, seqs))
`)
}

const loopReaders = `def inside(x):
    out = []
    for a in x: out.append([a, 1])
    return out
def after(x):
    for a in x: pass
    return [1]
def handled(x):
    k = [0, 0, 0, [0 for a in x]]
    try: raise KeyError
    except KeyError: return [1]
def again(x):
    out = []
    for a in x: pass
    for b in x: out = b
    return out
def back(x, n, m):
    out = []
    for a in x: out = a
    while n: n = m
    return out
`

// TestLoopIteratorFromMarshal runs code that the compiler does not make, as
// marshal can bring it: it reads the register of the iterator inside the loop,
// after it, in a handler and by another loop, or goes back to the FOR_ITER after
// the loop. No other loop may get an iterator
// that it keeps.
func TestLoopIteratorFromMarshal(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := marshalTestCompile(t, ts, loopReaders, "<iter>")
	changed := 0
	walkTestCodeObjects(module, func(co *PyCodeObject) {
		if co.coQualname.goString() == "<module>" {
			return
		}
		co.code = bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
		if co.coQualname.goString() == "again" {
			// The second loop goes on with the iterator of the first.
			var gets []int
			for pc := range co.code {
				if co.code[pc].Op == bytecode.OpGetIter {
					gets = append(gets, pc)
				}
			}
			if len(gets) != 2 || co.code[gets[0]].A != co.code[gets[1]].A || co.code[gets[1]-1].Op != bytecode.OpMove {
				t.Fatalf("the loops of again: %v", co.code)
			}
			co.code[gets[1]-1] = bytecode.Instr{Op: bytecode.OpNop}
			co.code[gets[1]] = bytecode.Instr{Op: bytecode.OpNop}
			changed++
			return
		}
		if co.coQualname.goString() == "back" {
			// The end of the second loop goes back to the FOR_ITER of the
			// first, whose iterator is exhausted.
			step, jumps := -1, 0
			for pc := range co.code {
				switch in := &co.code[pc]; in.Op {
				case bytecode.OpForIter:
					step = pc
				case bytecode.OpJumpBackward:
					if jumps++; jumps == 2 {
						in.A = int32(step)
						changed++
					}
				}
			}
			return
		}
		for pc := range co.code {
			if co.code[pc].Op != bytecode.OpGetIter {
				continue
			}
			for i := pc + 2; i < len(co.code); i++ {
				if in := &co.code[i]; in.Op == bytecode.OpLoadInt && in.B == 1 {
					*in = bytecode.Instr{Op: bytecode.OpMove, A: in.A, B: co.code[pc].A}
					changed++
					return
				}
			}
		}
	})
	if changed != 5 {
		t.Fatalf("%d functions of 5 are changed", changed)
	}
	data := marshalTestDump(t, ts, module.value(), Py_MARSHAL_VERSION)
	loaded, msg := marshalTestLoad(ts, data)
	if loaded.IsNULL() {
		t.Fatalf("the changed code does not load: %s", msg)
	}
	globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
	if PyEval_EvalCode(ts, loaded, asDict(globals), globals).IsNULL() {
		t.Fatalf("module: %s", formatExceptionForPanic(ts))
	}
	src := `def run():
    for n in range(12):
        for s in [1, 2], (3, 4), {5: 6, 7: 8}, {9, 10}, {1: 2, 3: 4}.items():
            kept = [i[1] for i in inside(s)] + after(s)
            left = [len(list(k)) for k in kept]
            more = handled(s) + handled(iter(s))
            assert [list(k) for k in more] == [[], []] and more[0] is not more[1], more
            assert again(s) == again(iter(s)) == [], again(s)
            kept += more
            for a in s: pass
            for a in s:
                for k in kept: assert list(k) == []
            for b in range(3):
                for k in kept: assert list(k) == []
            seen.append(left)
        for args in (3,), (1, 4):
            kept = [i[1] for i in inside(range(*args))] + after(range(*args))
            seen.append([len(list(k)) for k in kept])
            for b in range(3):
                for k in kept: assert list(k) == []
def run_back():
    kinds = [lambda: [1, 2], lambda: (3, 4), lambda: range(4), lambda: {5: 6}, lambda: {5: 6}.values(), lambda: {5: 6}.items(), lambda: {9}, lambda: frozenset([9]),
        lambda: zip([1], [2]), lambda: enumerate([1]), lambda: iter([1, 2]), lambda: "ab", lambda: (i for i in range(3))]
    ends = [2, 4, 3, 5, 6, (5, 6), 9, 9, (1, 2), (0, 1), 2, "b", 2]
    for kind, end in list(zip(kinds, ends)) * 2:
        for i in range(12): assert back(kind(), 0, 0) == end
        for i in range(12): assert back(kind(), 1, 0) == end, end
seen = []
run()
run_back()
r = str(set(map(str, seen)))
`
	if PyEval_EvalCode(ts, marshalTestCompile(t, ts, src, "<run>").value(), asDict(globals), globals).IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	t.Log(asStr(PyDict_GetItemString(ts, globals, "r")).goString())
}

// TestListFromOwnIterator makes lists with comprehensions over iterators that
// the program has made, and has taken items from, or all of them.
func TestListFromOwnIterator(t *testing.T) {
	checkSameAsCPython(t, `
import sys
class L(list): pass
class T(tuple): pass
class D(dict): pass
class S(set): pass
def plain(it): return [x for x in it]
def more(it): return [(x, 1) for x in it]
def show(it):
    a, b = plain(it), None
    return len(a), sys.getsizeof(a), str(a)[:40]
for i in range(20): plain([1, 2]); more([1, 2])
makers = [list, tuple, L, T, S, set, frozenset, dict.fromkeys, D.fromkeys, lambda r: dict.fromkeys(r).values(), lambda r: dict.fromkeys(r).items(), lambda r: r,
    lambda r: reversed(list(r)), lambda r: reversed(dict.fromkeys(r)), lambda r: zip(r, r), enumerate, lambda r: (i for i in r), lambda r: map(abs, r)]
for k, make in enumerate(makers):
    for n in 0, 1, 2, 4, 5, 9, 17, 40, 100:
        for used in 0, 1, 3, n - 1, n, n + 1:
            it = iter(make(range(n)))
            for i in range(used): next(it, None)
            print(k, n, used, show(it), show(it), more(it))
for cls in list, L:
    for start in 3, 10:
        a = cls(range(start)); it = iter(a); next(it); next(it)
        a.extend(range(20)); print(show(it), show(it)); a.append(1); print(show(it))
        a = cls(range(start)); it = iter(a); next(it); next(it); next(it)
        del a[1:]; print(show(it)); a.extend(range(9)); print(show(it), more(it))
for cls in dict, D, set, S:
    a = cls.fromkeys(range(5)) if hasattr(cls, "fromkeys") else cls(range(5))
    it = iter(a); next(it)
    if isinstance(a, dict): del a[4]
    else: a.remove(4)
    for i in range(3):
        try: print(plain(it))
        except RuntimeError as e: print(e)
print("end")
`)
}

// TestLoopIteratorsJumpToCase jumps out of the body of a loop to a case that
// keeps the subject of its match statement, which is the iterator of the loop
// then. No other loop may get it, also when a generator jumped while it waited.
func TestLoopIteratorsJumpToCase(t *testing.T) {
	checkSameAsCPython(t, `
import sys, warnings
warnings.simplefilter("ignore")
def f(a, out):
    for i in a:
        out.append(i)
    match a:
        case [9, 9]:
            pass
        case x:
            out.append(x)
def g(a, out):
    for i in a:
        yield i
    match a:
        case [9, 9]:
            pass
        case x:
            out.append(x)
def jump(func, frame):
    first = func.__code__.co_firstlineno
    if frame.f_lineno == first + 2:
        frame.f_lineno = first + 6
def tracer(func):
    def tr(frame, event, arg):
        if frame.f_code is not func.__code__: return None
        if event == "line": jump(func, frame)
        return tr
    return tr
def useup(x):
    n = 0
    for _ in x: n += 1
    return n
def other(data, probe):
    seen = []
    for s in data:
        seen.append(s)
        assert next(probe, None) is None
    return seen
makers = [lambda k: [k, k + 1, k + 2, k + 3], lambda k: (k, k + 1, k + 2, k + 3), lambda k: {k + i: i for i in range(4)}, lambda k: {k + i: i for i in range(4)}.items(),
    lambda k: {k + i: -i for i in range(4)}.values(), lambda k: {k + i for i in range(4)}, lambda k: range(k, k + 4)]
def check(kind, make, x):
    # C has no iterator for a loop over a list or a tuple: the subject is another object.
    if hasattr(x, "__next__"): useup(x)
    else: x = iter(())
    for i in range(3): assert other(make(100), x) == list(make(100)), kind
for kind, make in enumerate(makers):
    for i in range(20): f(make(0), []); list(g(make(0), [])); other(make(0), iter(())); useup(make(0))
    out = []
    sys.settrace(tracer(f))
    try: f(make(0), out)
    finally: sys.settrace(None)
    check(kind, make, out[-1])
    # The frame of a generator that waits.
    out = []
    gen = g(make(0), out); next(gen); next(gen)
    sys.settrace(tracer(g))
    gen.gi_frame.f_trace = tracer(g)
    try:
        try: jump(g, gen.gi_frame)
        except ValueError as e: print(kind, e)
        try: next(gen)
        except (StopIteration, ValueError) as e: print(kind, type(e).__name__)
    finally: sys.settrace(None)
    if out: check(kind, make, out[-1])
    print(kind, len(out))
`)
}

// TestLoopIteratorInHandler changes code so that a handler of nothing but the
// call of range, or of the GET_ITER, reads the register that the iterator is
// in, and raises an exception from the events of each instruction. No other
// loop may get it. Only a signal raises after the call has written it.
func TestLoopIteratorInHandler(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, test := range []struct {
		name string
		call bool
	}{{"call", true}, {"get", false}} {
		module := marshalTestCompile(t, ts, `def f(n, out):
    global t
    acc = 0
    zz = u = 1
    try:
        t = range(n)
    except ValueError:
        acc = None
        return acc
    for x in t:
        acc += x
    return acc
`, "<handlers>")
		get, called := -1, -1
		walkTestCodeObjects(module, func(co *PyCodeObject) {
			if co.coQualname.goString() == "<module>" {
				return
			}
			co.code = bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
			call, step, back, none := -1, -1, -1, -1
			for pc, in := range co.code {
				switch in.Op {
				case bytecode.OpCall:
					call = pc
				case bytecode.OpForIter:
					step = pc
				case bytecode.OpJumpBackward:
					back = pc
				case bytecode.OpLoadNone:
					if step >= 0 && none < 0 {
						none = pc
					}
				}
			}
			if call < 1 || step != call+4 || back < step || none < back || co.code[step].B == 8 {
				t.Fatalf("the code of f: %v", co.code)
			}
			covered := func(pc int) bool { return get_exception_handler(co, pc) != nil }
			if !covered(call) || !covered(call+1) || covered(call+2) {
				t.Fatalf("the try block of f: %v", co.code)
			}
			const r = 8
			body, callable := co.code[step], co.code[call].B
			// The first store writes r, so that a handler may read it.
			first := -1
			for pc, in := range co.code[:call] {
				if in.Op == bytecode.OpMove && in.A < int32(co.coNlocalsplus) {
					first = pc
				}
			}
			co.code[first] = bytecode.Instr{Op: bytecode.OpMove, A: r, B: co.code[first].B}
			at := call
			if test.call {
				co.code[call] = bytecode.Instr{Op: bytecode.OpNop}
				at++
			}
			co.code[at] = bytecode.Instr{Op: bytecode.OpCall, A: r, B: callable, C: 1}
			co.code[at+1] = bytecode.Instr{Op: bytecode.OpGetIter, A: r, B: r}
			co.code[at+2] = bytecode.Instr{Op: bytecode.OpForIter, A: body.A, B: r, C: body.C}
			for pc := at + 3; pc <= step; pc++ {
				co.code[pc] = bytecode.Instr{Op: bytecode.OpNop}
			}
			co.code[back].A = int32(at + 2)
			co.code[none] = bytecode.Instr{Op: bytecode.OpMove, A: co.code[none].A, B: r}
			called, get = at, at+1
		})
		loaded, msg := marshalTestLoad(ts, marshalTestDump(t, ts, module.value(), Py_MARSHAL_VERSION))
		if loaded.IsNULL() {
			t.Fatalf("%s: the changed code does not load: %s", test.name, msg)
		}
		walkTestCodeObjects(asCode(loaded), func(co *PyCodeObject) {
			if co.coQualname.goString() == "<module>" {
				return
			}
			if get_exception_handler(co, called) == nil || get_exception_handler(co, get) != nil == test.call || get_exception_handler(co, get+1) != nil {
				t.Fatalf("%s: other instructions are covered", test.name)
			}
		})
		globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
		run := marshalTestCompile(t, ts, `
import sys
mon = sys.monitoring
got = []
left = 0
def stop(*args):
    global left
    left -= 1
    if left == 0: raise ValueError
def other():
    for x in got:
        for _ in x: pass
        for i in range(3):
            seen = []
            for v in range(100, 104):
                seen.append(v)
                if hasattr(x, "__next__"): assert next(x, None) is None
            assert seen == [100, 101, 102, 103], seen
for i in range(20): assert f(3, 0) == 3
mon.use_tool_id(3, "test")
for event in mon.events.INSTRUCTION, mon.events.C_RETURN, mon.events.LINE:
    mon.register_callback(3, event, stop)
    mon.set_local_events(3, f.__code__, mon.events.CALL if event == mon.events.C_RETURN else event)
    for n in range(1, 60):
        left = n
        try: x = f(2, 0)
        except ValueError: x = None
        left = 0
        if not isinstance(x, (int, type(None))): got.append(x)
    mon.set_local_events(3, f.__code__, 0)
    mon.register_callback(3, event, None)
mon.free_tool_id(3)
other()
kinds = str(sorted({type(x).__name__ for x in got}))
`, "<run>")
		if PyEval_EvalCode(ts, loaded, asDict(globals), globals).IsNULL() || PyEval_EvalCode(ts, run.value(), asDict(globals), globals).IsNULL() {
			t.Fatalf("%s: %s", test.name, formatExceptionForPanic(ts))
		}
		t.Log(test.name, asStr(PyDict_GetItemString(ts, globals, "kinds")).goString())
	}
}
