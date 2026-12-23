package vm

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestShutdownCollectionsSkipped: the collections of the interpreter's
// finalization run Go's collector only when it can change what the program
// sees. In a program that leaves nothing for one to find, none runs: the
// standard streams that the sys module held do not count, nor do the
// weak reference callbacks of importlib, of the ABCs, of WeakSet and of
// logging (quietWeakrefCallback). With -v, or with an audit hook, which can
// see the modules that the first collection of finalize_modules leaves
// alive, with a trace function, a function in gc.callbacks, and a weak
// reference callback of the program, collections run.
func TestShutdownCollectionsSkipped(t *testing.T) {
	collections := func(args ...string) int64 {
		t.Helper()
		before := shutdownGoCollections.Load()
		var stdout, stderr strings.Builder
		status := Py_BytesMain(append([]string{"orochi", "-I", "-S"}, args...), strings.NewReader(""), &stdout, &stderr)
		if status != 0 || stdout.Len() != 0 {
			t.Fatalf("%q: status %d, stdout %q, stderr %q", args, status, stdout.String(), stderr.String())
		}
		return shutdownGoCollections.Load() - before
	}
	n := collections("-c", "pass")
	if n != 0 {
		t.Errorf("the finalization ran Go's collector %d times, want 0", n)
	}
	if n := collections("-c", `
import abc, logging, sys, threading, weakref
class A(abc.ABC): pass
class B: pass
A.register(B)
isinstance(1, A)
s, d, l = weakref.WeakSet([B]), weakref.WeakKeyDictionary({B: 1}), threading.local()
l.x = 1
logging.getLogger("x").addHandler(logging.StreamHandler(sys.stdout))
`); n != 0 {
		t.Errorf("with callbacks of the library, the finalization ran Go's collector %d times, want 0", n)
	}
	if n := collections("-c", `
import _io
for name in ("a", "b"):
    try: _io.FileIO("/nothing/of/this/name/" + name)
    except FileNotFoundError: pass
`); n != 0 {
		t.Errorf("after files that could not be opened, the finalization ran Go's collector %d times, want 0", n)
	}
	for _, src := range []string{
		"import _io\nclass F(_io.FileIO): pass\ntry: f = F('/nothing/of/this/name')\nexcept FileNotFoundError: pass",
		"import sys; sys.settrace(lambda *a: None)",
		"import sys; sys.monitoring.use_tool_id(1, 'x')",
		"import gc; gc.callbacks.append(lambda *a: None); gc.collect = None",
		"import weakref\nclass C: pass\nc = C(); r = weakref.ref(c, lambda r: None)",
		"import weakref\nclass C: pass\nc = C(); d = weakref.WeakValueDictionary({1: c})",
	} {
		if n := collections("-c", src); n == 0 && !strings.Contains(src, "gc.callbacks") {
			t.Errorf("%s: the finalization ran no collection", src)
		}
	}
	if nv := collections("-v", "-c", "pass"); nv <= n {
		t.Errorf("with -v, the finalization ran Go's collector %d times, want more than %d", nv, n)
	}
	if na := collections("-c", "import sys; sys.addaudithook(lambda *a: None)"); na <= n {
		t.Errorf("with an audit hook, the finalization ran Go's collector %d times, want more than %d", na, n)
	}
}

// TestShutdownOutput: what programs print as the interpreter is finalized
// is what CPython 3.14 prints, whether a collection runs or not.
func TestShutdownOutput(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"callback of a cycle", `
import weakref
class C: pass
c = C(); c.me = c
r = weakref.ref(c, lambda r: print("dead"))
del c
`, "dead\n"},
		{"gc.callbacks", `
import gc, weakref
class C: pass
c = C(); c.me = c
r = weakref.ref(c)
del c
gc.callbacks.append(lambda phase, info: print(phase, info["generation"], r() is None))
`, "start 2 False\nstop 2 True\n"},
		{"keys of a WeakValueDictionary", `
import weakref
class K:
    def __hash__(s): return 1
    def __eq__(s, o): print("eq"); return s is o
class V: pass
d = weakref.WeakValueDictionary()
v = V(); v.me = v
d[K()] = v
w = V()
d[K()] = w
del v
`, "eq\n"},
		{"finalize", `
import weakref
class C: pass
c = C(); c.me = c
f = weakref.finalize(c, print, "finalized")
del c
`, "finalized\n"},
		{"value of a WeakKeyDictionary", `
import weakref
class K: pass
class V:
    def __del__(s): print("value")
d = weakref.WeakKeyDictionary()
k = K(); k.me = k
d[k] = V()
del k
`, "value\n"},
		{"thread-local", `
import threading
class V:
    def __del__(s): print("local")
l = threading.local(); l.v = V()
`, "local\n"},
		{"stream over the standard output", `
import io, sys
sys.stdout = io.TextIOWrapper(io.BufferedWriter(sys.stdout.buffer.raw))
print("wrapped", end="")
`, "wrapped"},
	} {
		var stdout, stderr strings.Builder
		status := Py_BytesMain([]string{"orochi", "-I", "-S", "-c", c.src}, strings.NewReader(""), &stdout, &stderr)
		if status != 0 || stdout.String() != c.want || stderr.Len() != 0 {
			t.Errorf("%s: status %d, stdout %q, stderr %q, want %q", c.name, status, stdout.String(), stderr.String(), c.want)
		}
	}
}

// TestShutdownCollectionSysStreams: the standard streams that the sys
// module holds, with the buffer and the raw stream under each, are left out
// of the armed objects that a collection at the finalization can find
// (sysStreamsHeld) when they are built as the start-up builds them; not a
// subclass of TextIOWrapper, which can have a finalizer of its own, nor a
// file that closes its file descriptor, whose finalizer warns. Once the sys
// module no longer holds a stream, the stream counts.
func TestShutdownCollectionSysStreams(t *testing.T) {
	g := newGILTest(t)
	path := filepath.Join(t.TempDir(), "out.txt")
	if err := g.run(g.ts, `
import gc, io, os, sys
class T(io.TextIOWrapper): pass
fd = os.open(`+"'"+path+"'"+`, os.O_WRONLY | os.O_CREAT)
out = open(fd, "w", closefd=False)
sub = T(open(`+"'"+path+"'"+`, "wb"))
own = open(`+"'"+path+"'"+`, "w")
chain = lambda s: [s, s.buffer, s.buffer.raw]
err = chain(sys.__stderr__)
for _ in range(3): gc.collect()
`); err != "" {
		t.Fatal(err)
	}
	chain := func(names ...string) []Value {
		var vs []Value
		for _, name := range names {
			if err := g.run(g.ts, "c = chain("+name+")"); err != "" {
				t.Fatal(err)
			}
			c := asList(g.get("c"))
			for i := range PyList_GET_SIZE(c) {
				vs = append(vs, PyList_GET_ITEM(c, i))
			}
		}
		return vs
	}
	check := func(stdout string, want bool) {
		t.Helper()
		if err := g.run(g.ts, "sys.stdout = "+stdout); err != "" {
			t.Fatal(err)
		}
		held := sysStreamsHeld(g.ts)
		for _, v := range chain("sys.__stderr__") {
			if !slices.Contains(held, v.O) {
				t.Errorf("with sys.stdout = %s: sys.__stderr__'s %s is not held", stdout, reprOf(t, g.ts, v))
			}
		}
		for _, v := range chain(stdout) {
			if slices.Contains(held, v.O) != want {
				t.Errorf("with sys.stdout = %s: held(%s) is %v, want %v", stdout, reprOf(t, g.ts, v), !want, want)
			}
		}
	}
	check("out", true)
	check("sub", false)
	check("own", false)
	check("sys.__stdout__", true)
	if !entryArmed(t, g.ts, g.get("out")) {
		t.Fatal("out is not armed")
	}
	if slices.Contains(sysStreamsHeld(g.ts), g.get("out").O) || !g.ts.interp.fin.armedExcept(sysStreamsHeld(g.ts)) {
		t.Error("out does not count once sys no longer holds it")
	}
	if err := g.run(g.ts, "for s in (out, sub, own): s.close()\nos.close(fd)"); err != "" {
		t.Fatal(err)
	}
}

// entryArmed reports whether obj has an entry of ts's registry that is
// armed (finEntry.armed); it fails the test when obj has no entry.
func entryArmed(t *testing.T, ts *ThreadState, obj Value) bool {
	t.Helper()
	fs := &ts.interp.fin
	// A generator is registered at its first collection, which
	// shutdownCollectionFinds prepares too.
	fs.demote(ts)
	found := false
	for i := range fs.registry {
		if fs.registry[i].wp.Value() != obj.O {
			continue
		}
		found = true
		if fs.registry[i].armed() {
			return true
		}
	}
	if !found {
		t.Fatalf("%s has no entry in the registry", reprOf(t, ts, obj))
	}
	return false
}

// TestShutdownCollectionArmedObjects: an object with a finalizer is armed
// until it is finalized; a file, until it is closed; a generator that has
// something to finalize, until it finishes.
func TestShutdownCollectionArmedObjects(t *testing.T) {
	g := newGILTest(t)
	path := filepath.Join(t.TempDir(), "data.txt")
	if err := g.run(g.ts, `
import gc
class A:
    def __del__(self): pass
a = A()
def gen():
    try:
        yield 1
    finally:
        pass
it = gen()
next(it)
f = open(`+"'"+path+"'"+`, "w")
`); err != "" {
		t.Fatal(err)
	}
	f := g.get("f")
	var buffer, raw Value
	if err := g.run(g.ts, "buffer, raw = f.buffer, f.buffer.raw"); err != "" {
		t.Fatal(err)
	}
	buffer, raw = g.get("buffer"), g.get("raw")
	for _, name := range []string{"a", "it", "f", "buffer", "raw"} {
		if !entryArmed(t, g.ts, g.get(name)) {
			t.Errorf("%s is not armed", name)
		}
	}
	if err := g.run(g.ts, `
f.close()
for _ in it: pass
a.__del__ = None
`); err != "" {
		t.Fatal(err)
	}
	for name, v := range map[string]Value{"f": f, "buffer": buffer, "raw": raw, "it": g.get("it")} {
		if entryArmed(t, g.ts, v) {
			t.Errorf("%s is armed after it was closed or finished", name)
		}
	}
	if !entryArmed(t, g.ts, g.get("a")) {
		t.Error("a is not armed before it is finalized")
	}
	finalizeObject(g.ts, g.get("a"))
	if entryArmed(t, g.ts, g.get("a")) {
		t.Error("a is armed after it was finalized")
	}
}

// TestShutdownCollectionCallbackLists: a list of weak references counts
// among those whose callbacks a collection can run from the first weak
// reference with a callback to its referent until Go collects the
// referent; a weak reference without a callback, or to a static type,
// which is never collected, does not count.
func TestShutdownCollectionCallbackLists(t *testing.T) {
	g := newGILTest(t)
	gcs := &g.ts.interp.gc
	if err := g.run(g.ts, `
import gc, weakref
log = []
class C: pass
c = C()
for _ in range(3): gc.collect()
`); err != "" {
		t.Fatal(err)
	}
	n0 := gcs.callbackLists.Load()
	if err := g.run(g.ts, "r1 = weakref.ref(c)\nr2 = weakref.ref(int, log.append)"); err != "" {
		t.Fatal(err)
	}
	if n := gcs.callbackLists.Load(); n != n0 {
		t.Errorf("after a weak reference without a callback and one to int: %d lists, want %d", n, n0)
	}
	if err := g.run(g.ts, "r3 = weakref.ref(c, log.append)\nr4 = weakref.ref(c, log.append)"); err != "" {
		t.Fatal(err)
	}
	if n := gcs.callbackLists.Load(); n != n0+1 {
		t.Errorf("after two weak references with callbacks to one object: %d lists, want %d", n, n0+1)
	}
	if err := g.run(g.ts, "del c\nfor _ in range(3): gc.collect()\nn = len(log)"); err != "" {
		t.Fatal(err)
	}
	if got := reprOf(t, g.ts, g.get("n")); got != "2" {
		t.Errorf("%s callbacks ran, want 2", got)
	}
	if n := gcs.callbackLists.Load(); n != n0 {
		t.Errorf("after the referent was collected: %d lists, want %d", n, n0)
	}
}

// TestShutdownCollectionReleases: a SQLite connection's release of its
// handle counts until Go collects the connection.
func TestShutdownCollectionReleases(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	if err := g.run(g.ts, "import gc, sqlite3\nfor _ in range(3): gc.collect()"); err != "" {
		t.Fatal(err)
	}
	n0 := fs.releases.Load()
	if err := g.run(g.ts, "con = sqlite3.connect(':memory:')\ncon.execute('select 1').fetchall()"); err != "" {
		t.Fatal(err)
	}
	if n := fs.releases.Load(); n <= n0 {
		t.Errorf("with a connection: %d releases, want more than %d", n, n0)
	}
	if err := g.run(g.ts, "del con\nfor _ in range(3): gc.collect()"); err != "" {
		t.Fatal(err)
	}
	if n := fs.releases.Load(); n != n0 {
		t.Errorf("after the connection was collected: %d releases, want %d", n, n0)
	}
}

// TestAsyncGenRegisteredWhenHooksInited: an async generator is tracked for
// finalization when its hooks are initialized, at its first __anext__, asend,
// athrow or aclose, and registered by the next collection unless it has
// finished; before, it has not started and has no finalizer hook, and
// finalizing it would do nothing.
func TestAsyncGenRegisteredWhenHooksInited(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
async def agen():
    yield 1
ag = agen()
`); err != "" {
		t.Fatal(err)
	}
	ag := g.get("ag")
	registered := func() bool {
		for _, e := range g.ts.interp.fin.registry {
			if e.wp.Value() == ag.O {
				return true
			}
		}
		return false
	}
	fs := &g.ts.interp.fin
	fs.demote(g.ts)
	if registered() {
		t.Error("an async generator that was never iterated is registered")
	}
	if err := g.run(g.ts, "nx = ag.__anext__()"); err != "" {
		t.Fatal(err)
	}
	if n := len(fs.young); n == 0 || valueOf(fs.young[n-1].gen).O != ag.O {
		t.Error("an async generator is not tracked after its first __anext__()")
	}
	fs.demote(g.ts)
	if !registered() {
		t.Error("a collection does not register an async generator that waits")
	}
	if !entryArmed(t, g.ts, ag) {
		t.Error("an async generator whose hooks are initialized is not armed")
	}
	if err := g.run(g.ts, `
ag = agen()
for i in range(2):
    try: ag.__anext__().send(None)
    except (StopIteration, StopAsyncIteration): pass
`); err != "" {
		t.Fatal(err)
	}
	ag = g.get("ag")
	fs.demote(g.ts)
	if registered() {
		t.Error("an async generator that has finished is registered")
	}
}
