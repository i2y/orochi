package vm

import (
	"testing"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// codeCachesSource defines many(), which runs functions of more caches than
// youngCachesMax allows for.
const codeCachesSource = `
class C:
    def __init__(self, n): self.n = n
    @property
    def double(self): return self.n * 2
    def __getitem__(self, i): return self.n + i
def helper(x, *, k=1): return x.real + k
def work(n, then=None):
    c = C(n)
    total = 0
    for i in range(4):
        total += helper(i, k=len("ab")) + c.double + c[i] + isinstance(c, C)
        if then is not None and i == 1:
            then()
    return total
def outer(depth):
    return work(depth, many) if depth == 0 else outer(depth - 1) + 1
def gen():
    for i in range(3):
        yield helper(i) + C(i).double
round = 0
def many():
    global round
    round += 1
    ns = {}
    exec("\n".join(f"def f{i}(a):\n x = a + {round}\n return " + " + ".join(["x.real"] * 100) for i in range(200)), ns)
    for i in range(200):
        assert ns[f"f{i}"](1) == 100 * (1 + round)
`

func codeCachesOf(g *gilTest, name string) bool {
	return cast[PyFunctionObject](g.get(name).O).funcCode.coInline != nil
}

// TestCachesDropped: a function that no frame runs loses its caches after
// many others have run, and works as before.
func TestCachesDropped(t *testing.T) {
	g := newGILTest(t)
	check := func(src string) {
		t.Helper()
		if err := g.run(g.ts, src); err != "" {
			t.Fatal(err)
		}
	}
	check(codeCachesSource + `
want = work(5)
assert want == 84
it = gen()
assert next(it) == 1
`)
	if !framestressBuild && !codeCachesOf(g, "work") {
		t.Fatal("work has no caches after it ran")
	}
	check("many()")
	// The framestress build drops them at each function that runs for the first
	// time, so that these have come back often enough to keep them.
	if !framestressBuild && (codeCachesOf(g, "work") || codeCachesOf(g, "helper")) {
		t.Error("the functions have their caches after many others ran")
	}
	if n := g.ts.interp.youngCacheCount; n > youngCachesMax {
		t.Errorf("the caches of %d instructions wait", n)
	}
	check("assert next(it) == 4 and work(5) == want")
	dropYoungCaches(g.ts.interp)
	if codeCachesOf(g, "work") && !framestressBuild {
		t.Error("work has its caches after they were dropped")
	}
	if len(g.ts.interp.youngCaches) != 0 || g.ts.interp.youngCacheCount != 0 {
		t.Errorf("%d functions wait after they were dropped", len(g.ts.interp.youngCaches))
	}
	check(`
for i in range(4):
    assert outer(0) == 24 and outer(3) == 27 and work(5) == want
assert next(it) == 7 and list(it) == []
`)
	dropYoungCaches(g.ts.interp)
	if !codeCachesOf(g, "work") || !codeCachesOf(g, "helper") {
		t.Errorf("a function that came back %d times has lost its caches", maxCacheDrops)
	}
}

// TestStartCachesDropped: the functions that the start ran have no caches
// afterwards, and are not nearer to keeping them, and the thread has no memory
// of its sorts and no chunks of frames.
func TestStartCachesDropped(t *testing.T) {
	g := newGILTest(t)
	started := append([]*PyCodeObject(nil), g.ts.interp.youngCaches...)
	drops := make([]uint8, len(started))
	for i, co := range started {
		drops[i] = co.coCacheDrops
	}
	if len(started) == 0 {
		t.Fatal("the start ran no functions")
	}
	if g.ts.sortState == nil {
		t.Error("the start sorted nothing")
	}
	PyInterpreterState_DropStartCaches(g.ts)
	if g.ts.sortState != nil {
		t.Error("the memory of the start's sorts is left")
	}
	if g.ts.datastack != nil || g.ts.spareChunk != nil || g.ts.framestack != nil || g.ts.frameChunks != nil {
		t.Error("the thread has kept chunks of frames")
	}
	for i, co := range started {
		if co.coInline != nil {
			t.Errorf("%s has its caches after the start", PyUnicode_AsUTF8(co.coName))
		}
		if co.coCacheDrops != drops[i] {
			t.Errorf("%s: %d drops, want %d", PyUnicode_AsUTF8(co.coName), co.coCacheDrops, drops[i])
		}
	}
	if n := g.ts.interp.youngCacheCount; n != 0 {
		t.Errorf("the caches of %d instructions wait", n)
	}
	if err := g.run(g.ts, "import colorsys, bisect\nassert bisect.bisect(sorted([3, 1, 2]), 2) == 2"); err != "" {
		t.Error(err)
	}
}

// TestCachesDroppedInKeywords: the caches of a function are dropped while its
// frame is set up, by what the comparison of a keyword runs.
func TestCachesDroppedInKeywords(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, codeCachesSource+`
class S(str):
    __hash__ = str.__hash__
    def __eq__(self, other):
        many()
        return str.__eq__(self, other)
def f(first, second): return helper(first) + second
assert f(**{S("first"): 1, S("second"): 2}) == 4
def f(first, **kw): return helper(first) + kw["second"]
assert f(**{S("first"): 1, "second": 2}) == 4
def f(first, second): return helper(first) + second
import functools
assert functools.partial(f, **{S("second"): 2})(1) == 4
assert round > 2
`); err != "" {
		t.Fatal(err)
	}
}

// TestCachesDroppedOfThreads: a thread that waits in a function keeps the
// caches of the frames that it will go on with.
func TestCachesDroppedOfThreads(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, codeCachesSource+`
import threading
ready, go, results = threading.Barrier(5), threading.Event(), []
def wait():
    ready.wait()
    go.wait()
def run(n):
    results.append(work(n, wait) if n else outer(0))
def start():
    threads = [threading.Thread(target=run, args=(n,)) for n in range(1, 5)]
    for t in threads: t.start()
    ready.wait()
    many()
    go.set()
    for t in threads: t.join()
start()
assert sorted(results) == [work(n) for n in range(1, 5)]
`); err != "" {
		t.Fatal(err)
	}
}

// TestCachesDroppedWithEmptyFrame: a frame without a code object, which the
// other walks over the frames allow for, does not stop the dropping.
func TestCachesDroppedWithEmptyFrame(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, codeCachesSource+"work(5)"); err != "" {
		t.Fatal(err)
	}
	current := g.ts.currentFrame
	g.ts.currentFrame = &_PyInterpreterFrame{previous: current}
	defer func() { g.ts.currentFrame = current }()
	dropYoungCaches(g.ts.interp)
	if codeCachesOf(g, "work") && !framestressBuild {
		t.Error("work has its caches after they were dropped")
	}
}

// TestBodyCaches: the body of a module or a class gives its caches back when
// its run ends, unless it runs elsewhere, and has its own when it runs again.
func TestBodyCaches(t *testing.T) {
	g := newGILTest(t)
	code := func(name string) *PyCodeObject { return asCode(g.get(name)) }
	if err := g.run(g.ts, `
import types
co = compile("""
n += 1
class C(Base):
    len('ab')
    if n < depth:
        exec(co, globals())
    x = n + len('abc')
seen.append((n, C.x))
""", "body", "exec")
C = next(c for c in co.co_consts if isinstance(c, types.CodeType))
class Base: pass
def ns(depth):
    return {'n': 0, 'depth': depth, 'seen': [], 'co': co, 'Base': Base}
d = ns(1)
exec(co, d)
assert d['seen'] == [(1, 4)], d['seen']
`); err != "" {
		t.Fatal(err)
	}
	for _, name := range []string{"co", "C"} {
		if code(name).coInline != nil || code(name).coCacheDrops != bodyRun {
			t.Errorf("%s has its caches after its run", name)
		}
	}
	for i := range g.ts.interp.bodyCaches {
		if first, _ := g.ts.interp.bodyCaches[i].Get().(*inlineCache); first != nil {
			for _, c := range unsafe.Slice(first, bodyCachesMin<<i) {
				if c != (inlineCache{}) {
					t.Fatal("caches that wait are not empty")
				}
			}
		}
	}
	if err := g.run(g.ts, `
for i in range(3):
    d = ns(3)
    exec(co, d)
    assert d['seen'] == [(3, 6), (3, 6), (3, 6)], d['seen']
`); err != "" {
		t.Fatal(err)
	}
	if code("co").coInline == nil || code("C").coInline == nil {
		t.Error("a body that ran again has no caches of its own")
	}

	// A first run that runs itself, in this thread and in another one.
	if err := g.run(g.ts, `
import threading
co = compile("""
n += 1
if n < 4:
    exec(co, globals())
    if n == 4:
        n += 1
        t = threading.Thread(target=exec, args=(co, globals()))
        t.start()
        t.join()
total = sum(len(s) for s in ('a', 'bc')) + n
""", "body2", "exec")
d = {'n': 0, 'co': co, 'threading': threading}
exec(co, d)
assert d['total'] == 9 and d['n'] == 6, d
`); err != "" {
		t.Fatal(err)
	}
	if code("co").coInline == nil {
		t.Error("a body lost its caches while it ran")
	}
}

// TestBodyFormsDropped: a body that gave its caches back has no instruction of
// a form that depends on them, and runs again with other objects.
func TestBodyFormsDropped(t *testing.T) {
	g := newGILTest(t)
	check := func(src string) {
		t.Helper()
		if err := g.run(g.ts, src); err != "" {
			t.Fatal(err)
		}
	}
	check(`
class A:
    def __init__(self): self.x = 1
    def m(self): return self.x
class B:
    __slots__ = ("x",)
    def __init__(self): self.x = 2
    def m(self): return self.x * 10
code = compile("""
total = 0
for i in items:
    o = make()
    total += o.x + o.m() + i
    o.x = total
for i, j in pairs():
    total += i * j
""", "body", "exec")
ns = {"items": range(4), "make": A, "pairs": lambda: enumerate([1, 2, 3])}
exec(code, ns)
assert ns["total"] == 4 * 2 + 6 + 8, ns["total"]
`)
	co := asCode(g.get("code"))
	if co.coInline != nil {
		t.Error("the body has its caches after it ran")
	}
	for pc, in := range co.code {
		// The forms of calls check the cache of the instruction themselves, and
		// those of FOR_ITER have none.
		if in.Op != in.Op.Base() && hasSiteOp(in.Op.Base()) && in.Op.Base() != bytecode.OpForIter {
			t.Errorf("instruction %d has the form %d of %d without a cache", pc, in.Op, in.Op.Base())
		}
	}
	check(`
for make, x in (B, 2 + 20), (A, 2), (B, 2 + 20):
    ns = {"items": [0, 1, 2, 3], "make": make, "pairs": lambda: zip([1, 2], (3, 4))}
    exec(code, ns)
    assert ns["total"] == 4 * x + 6 + 11, (make, ns["total"])
`)
}

// TestStartChunksKept: a thread that runs a frame keeps its chunks when the
// caches are dropped, and its frames go on with their values.
func TestStartChunksKept(t *testing.T) {
	g := newGILTest(t)
	kept := false
	drop := PyCFunction_NewEx(&PyMethodDef{MlName: "drop", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
		PyInterpreterState_DropStartCaches(ts)
		kept = ts.datastack != nil && ts.framestack != nil
		return Py_None
	})}, NULL, NULL)
	if PyDict_SetItemString(g.ts, g.globals, "drop", drop) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	if err := g.run(g.ts, `
def f(n, *rest):
    values = [n] * 3
    if n == 0:
        drop()
    else:
        assert f(n - 1, *range(n)) == n - 1
    assert values == [n] * 3 and rest == tuple(range(len(rest)))
    return n
assert f(100) == 100
def g():
    x = 1
    drop()
    yield x
    drop()
    yield x + 1
assert list(g()) == [1, 2]
`); err != "" {
		t.Fatal(err)
	}
	if !kept {
		t.Error("the chunks of a running thread are gone")
	}
}
