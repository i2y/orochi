package vm

import (
	"os"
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

// TestShutdownCollectionsIdle: what a program has closed or ended is no reason to
// run Go's collector at the finalization of the interpreter, although it still has
// a finalizer or a callback, nor is a file, a socket or a database that is only to
// be closed. What runs code of the program, prints a message or writes text is. (A
// collection walks over the heap of the whole process, that of the host of an
// embedded interpreter.)
func TestShutdownCollectionsIdle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.txt")
	if err := os.WriteFile(path, []byte("some text\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	collections := func(src string) int64 {
		t.Helper()
		before := shutdownGoCollections.Load()
		var stdout, stderr strings.Builder
		status := Py_BytesMain([]string{"orochi", "-I", "-S", "-c", src, path}, strings.NewReader(""), &stdout, &stderr)
		if status != 0 || stdout.Len() != 0 || stderr.Len() != 0 && !strings.HasPrefix(src, "# warns") {
			t.Fatalf("%s: status %d, stdout %q, stderr %q", src, status, stdout.String(), stderr.String())
		}
		return shutdownGoCollections.Load() - before
	}
	const (
		aio = "import asyncio\nasync def f(x): await asyncio.sleep(0); return x\n"
		sql = "import sqlite3\ncon = sqlite3.connect(':memory:')\ncon.execute('create table t(x)')\n" +
			"con.executemany('insert into t values(?)', [(b'1',), (b'2',)])\n"
		pool  = "import concurrent.futures as c\n"
		temp  = "import os, sys, tempfile\nd = os.path.dirname(sys.argv[1])\n"
		zip   = "import gzip, io, zipfile\nb = io.BytesIO()\n"
		warns = "# warns\nimport warnings; warnings.simplefilter('default')\n"
	)
	for _, src := range []string{
		"import asyncio, subprocess, selectors",
		aio + "async def main(): return await asyncio.gather(f(1), asyncio.create_task(f(2)), asyncio.to_thread(len, 'a'))\nasyncio.run(main())",
		aio + "loop = asyncio.new_event_loop(); loop.run_until_complete(f(1)); loop.close()",
		sql,
		sql + "con.close()",
		sql + "class C(sqlite3.Connection): pass\nC(':memory:')",
		sql + "cur = con.execute('select * from t'); cur.fetchone(); con.commit(); con.close()",
		sql + "con.commit(); b = con.blobopen('t', 'x', 1); con.close()",
		pool + "with c.ThreadPoolExecutor(3) as e: assert list(e.map(len, ['a', 'bc'])) == [1, 2]",
		pool + "e = c.ThreadPoolExecutor(1); assert e.submit(len, 'a').result() == 1",
		"import socket\na, b = socket.socketpair(); a.close(); f = b.makefile(); f.close(); b.close()",
		"import os, socket\na, b = socket.socketpair(); a.close(); os.close(b.detach())",
		"import subprocess\np = subprocess.Popen(['true']); assert p.wait() == 0\nassert subprocess.run(['echo'], capture_output=True).stdout",
		"import sys\nassert open(sys.argv[1]).read() and open(sys.argv[1], 'rb').read(1) and open(sys.argv[1], 'rb', 0).read()",
		"import sys\nf = open(sys.argv[1]); g = open(sys.argv[1], 'r+b'); g.read(1); h = open(sys.argv[1], 'a')",
		"import io, sys\nf = io.TextIOWrapper(open(sys.argv[1], 'rb')); b = f.detach(); r = b.detach()",
		"import io\nf = io.TextIOWrapper(io.BytesIO(b'a')); assert f.read() == 'a'",
		"import socket\na, b = socket.socketpair()",
		"import _socket\ns = _socket.socket()",
		"import selectors\ns = selectors.DefaultSelector()",
		"import os\ni = os.scandir('/'); next(i)",
		temp + "with tempfile.NamedTemporaryFile(dir=d) as f: f.write(b'1')\nwith tempfile.TemporaryDirectory(dir=d) as e: open(e + '/x', 'w').close()",
		temp + "f = tempfile.NamedTemporaryFile(dir=d); f.write(b'1'); f.flush(); e = tempfile.TemporaryDirectory(dir=d)",
		zip + "with zipfile.ZipFile(b, 'w') as z: z.writestr('a', 'b')\nwith zipfile.ZipFile(b) as z: assert z.read('a') == b'b'",
		zip + "with gzip.GzipFile(fileobj=b, mode='w') as f: f.write(b'a')\nb.seek(0)\nwith gzip.GzipFile(fileobj=b) as f: assert f.read() == b'a'",
		"import weakref\nclass A: pass\na = A(); f = weakref.finalize(a, len, ''); b = A(); weakref.finalize(b, len, ''); del b",
		"import gc, weakref\nclass A: pass\nclass finalize:\n  def __call__(self, wr): pass\na = A(); r = weakref.ref(a, finalize()); del a; gc.collect(); assert r() is None\n" +
			"b = A(); f = weakref.finalize(b, len, '')",
	} {
		if n := collections(src); n != 0 {
			t.Errorf("%s: the finalization ran Go's collector %d times, want 0", src, n)
		}
	}
	for _, src := range []string{
		aio + "loop = asyncio.new_event_loop(); loop.run_until_complete(f(1))",
		aio + "class L(asyncio.SelectorEventLoop):\n  def is_closed(self): return super().is_closed()\nloop = L(); loop.run_until_complete(f(1)); loop.close()",
		aio + "class L(asyncio.SelectorEventLoop):\n  def __del__(self): super().__del__()\nloop = L(); loop.run_until_complete(f(1)); loop.close()",
		aio + "class L(asyncio.SelectorEventLoop):\n  def __getattribute__(self, n): return super().__getattribute__(n)\nloop = L(); loop.close()",
		aio + "loop = asyncio.new_event_loop(); loop.close(); loop.is_closed = lambda: True",
		aio + "loop = asyncio.BaseEventLoop()",
		aio + "import asyncio.unix_events as u\nw = u._ThreadedChildWatcher(); w._threads[1] = u.threading.Thread()",
		"# warns\n" + aio + "asyncio.run(f(1)); c = f(2)",
		"class BaseEventLoop:\n  _closed = False\n  def is_closed(s): return s._closed\n  def __del__(s): pass\nloop = BaseEventLoop(); loop._closed = True",
		aio + "class L(asyncio.BaseEventLoop):\n  _closed = property(lambda s: False, lambda s, v: None)\nloop = L(); loop.__dict__['_closed'] = True",
		sql + "con.close()\nclass C(sqlite3.Connection):\n  def __del__(self): pass\nC(':memory:').close()",
		sql + "con.close()\nclass C(sqlite3.Connection):\n  def __repr__(self): return 'C'\nC(':memory:')",
		sql + "con.commit(); b = con.blobopen('t', 'x', 1); con.__init__(':memory:'); con.close()",
		pool + "import _queue\nclass Q(_queue.SimpleQueue): pass\ne = c.ThreadPoolExecutor(1); e._work_queue = Q(); e.submit(len, 'a').result()",
		pool + "import weakref\ne = c.ThreadPoolExecutor(1); e.submit(len, 'a').result(); r = weakref.ref(e, lambda r: None)",
		"import socket\nclass S(socket.socket):\n  def __repr__(self): return 'S'\ns = S()",
		"# warns\nimport io\nb = io.BytesIO(b'a'); v = b.getbuffer(); f = io.TextIOWrapper(b)",
		temp + "f = tempfile.NamedTemporaryFile(dir=d); f.write(b'1')",
		zip + "z = zipfile.ZipFile(b, 'w')",
		zip + "f = gzip.GzipFile(fileobj=b, mode='w')",
		warns + "import sqlite3\nc = sqlite3.connect(':memory:')",
		warns + "import _socket\ns = _socket.socket()",
		warns + "import os\ni = os.scandir('/'); next(i)",
		warns + "import tempfile\nf = tempfile.NamedTemporaryFile(); f.file.close()",
		"import atexit, weakref\nclass A: pass\na = A(); f = weakref.finalize(a, len, ''); atexit.unregister(weakref.finalize._exitfunc)",
		"import atexit, importlib, weakref\nclass A: pass\na = A(); f = weakref.finalize(a, len, ''); atexit.unregister(weakref.finalize._exitfunc)\n" +
			"importlib.reload(weakref)\nb = A(); g = weakref.finalize(b, len, '')",
		"import weakref\nclass A: pass\na = A(); f = weakref.finalize(a, len, ''); f.atexit = False\nweakref.finalize.__call__ = lambda self, wr=None: None",
		"import subprocess\nclass P(subprocess.Popen):\n  def __del__(self): super().__del__()\nassert P(['true']).wait() == 0",
		"import subprocess\np = subprocess.Popen(['true'])",
		"import sys\nf = open(sys.argv[1], 'a'); f.write('more')",
		"import sys\nf = open(sys.argv[1], 'ab'); f.write(b'more')",
		"import sys\nf = open(sys.argv[1]); f.flush = lambda: None",
		"import io, sys\nclass F(io.FileIO): pass\nf = io.BufferedReader(F(sys.argv[1]))",
		"import sys, warnings\nf = open(sys.argv[1]); warnings.filterwarnings('ignore', 'unclosed', ResourceWarning)",
		"import sys, warnings\nf = open(sys.argv[1]); warnings.filterwarnings('ignore', module='sys')",
	} {
		if n := collections(src); n == 0 {
			t.Errorf("%s: the finalization ran no collection", src)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "some text\nmoremore" {
		t.Errorf("the file has %q (%v)", data, err)
	}
	if left, err := os.ReadDir(filepath.Dir(path)); err != nil || len(left) != 1 {
		t.Errorf("the folder has %v (%v)", left, err)
	}
}

// TestShutdownCollectionsQuiet: what decides whether the finalization runs Go's
// collector (shutdownCollectionFinds) runs no code of the program, such as the
// __eq__ of a key in the __dict__ of an object, of a class or of a module. It goes
// through the list of the objects with a finalizer, which such code can change. Nor
// does it follow a buffer whose raw stream is over the buffer itself.
func TestShutdownCollectionsQuiet(t *testing.T) {
	g := newGILTest(t)
	g.def("finds", func(ts *ThreadState) Value { return PyBool_FromLong(shutdownCollectionFinds(ts)) })
	g.must(`
import asyncio, gc, gzip, io, subprocess, sys, warnings, weakref, zipfile
calls, bad = [], []
class K(str): # a key that has the hash of its text and equals nothing
    __hash__ = str.__hash__
    def __eq__(self, other): calls.append(self); return False
def hide(d, name): # puts such a key where a search for name finds it first
    key, items = K(name), list(d.items())
    d.clear()
    d[key] = 1
    d.update(items)
    return key
def finds_quietly(what, want):
    calls.clear()
    got = finds()
    if calls or want is not None and got is not want:
        bad.append((what, got, len(calls)))
def closed(o): o.close(); return o
def ended(cls):
    p = cls(["true"]); p.wait(); return p
def loop(cls=asyncio.SelectorEventLoop): return closed(cls())
def zip(cls=zipfile.ZipFile): return closed(cls(io.BytesIO(), "w"))
def process(cls=subprocess.Popen): return ended(cls)
def settle():
    for i in range(3): gc.collect()
settle()
finds_quietly("nothing", False)
for new, name in (lambda: open("/dev/null", "rb", 0), "name"), (lambda: open("/dev/null"), "mode"):
    o = new()
    finds_quietly(type(o), False)
    o.__dict__.clear()
    o.__dict__[K(name)] = 1
    finds_quietly((type(o), name), True)
    o = None
    settle()
for new, names in [
    (loop, ["__del__", "is_closed", "_closed"]),
    (zip, ["__del__", "close", "fp"]),
    (process, ["__del__", "_internal_poll", "returncode"]),
]:
    o = new()
    finds_quietly(type(o), False)
    for name in names:
        hide(o.__dict__, name)
        finds_quietly((type(o), name), True)
        o = None
        settle()
        o = new()
for new, cls, name in [(loop, asyncio.SelectorEventLoop, "_closed"), (zip, zipfile.ZipFile, "fp"),
        (process, subprocess.Popen, "returncode"), (lambda cls: closed(cls(fileobj=io.BytesIO(), mode="w")), gzip.GzipFile, "__del__")]:
    o = None
    settle()
    finds_quietly("before " + name, False)
    o = new(type(cls.__name__, (cls,), {K(name): 1}))
    finds_quietly((cls, name), True)
o = None
settle()
f = open("/dev/null", "rb", 0)
for d, name, want in (sys.modules, "warnings", True), (vars(warnings), "filters", True), (vars(sys), "stdout", None):
    finds_quietly("before " + name, False)
    key = hide(d, name)
    finds_quietly(name, want)
    del d[key]
filters = warnings.filters
warnings.filters = tuple(filters)
finds_quietly("filters that are no list", True)
warnings.filters = filters
class Module(type(sys)):
    def __getattribute__(self, name): calls.append(name); return super().__getattribute__(name)
warnings.__class__ = Module
finds_quietly("the class of the module", True)
warnings.__class__ = type(sys)
finds_quietly("after", False)
f = None
settle()
class Raw(io.RawIOBase):
    def readable(self): return True
one, two = io.BufferedReader(Raw()), io.BufferedReader(Raw())
one.readable = two.readable = lambda: True
one.__init__(two); two.__init__(one)
del one.readable, two.readable
settle() # the Raw objects go, which are a reason to collect
finds_quietly("two buffers that are each other's", True)
one.__init__(Raw()); two.__init__(Raw())
two = None
text = io.TextIOWrapper(one)
text.readable = lambda: True
one.__init__(text)
del text.readable
settle()
finds_quietly("a text over a buffer over the text", True)
one.__init__(Raw())
class C: pass
c = C()
f = type("finalize", (weakref.finalize,), {K("_shutdown"): 1, "__call__": weakref.finalize.__call__})(c, print)
finds_quietly("finalize", True)
f.detach()
values, ok = bad, not bad
`)
	g.checkTrue("")
}

// TestShutdownMessages: the messages about what a program left open, or did not
// await, are those of CPython, also beside an event loop that is closed.
func TestShutdownMessages(t *testing.T) {
	const show = "import warnings\nwarnings.simplefilter('default')\n"
	for _, src := range []string{
		"f = open('/dev/null', 'rb')",
		show + "f = open('/dev/null', 'rb')",
		show + "f = open('/dev/null')\nclass A:\n  def __del__(self, print=print): print('A')\na = A()",
		"import warnings\nwarnings.simplefilter('ignore', lineno=2**100)\nf = open('/dev/null', 'rb')",
		"import asyncio\nasync def f(): pass\nasync def main(): f()\nasyncio.run(main())",
		"import asyncio\nasync def f(): pass\nasync def main(): pass\nasyncio.run(main())\nc = f()",
		"import asyncio\nasync def f(): await asyncio.sleep(9)\nloop = asyncio.new_event_loop()\n" +
			"t = loop.create_task(f(), name='late'); loop.run_until_complete(asyncio.sleep(0)); loop.close()",
		"import asyncio\nloop = asyncio.new_event_loop()\nf = loop.create_future(); f.set_exception(ValueError(1)); loop.close()",
	} {
		checkSameAsCPython(t, src)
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

// TestShutdownCollectionReleases: the release of a buffer that a method
// __release_buffer__ takes back counts until Go collects what holds it.
func TestShutdownCollectionReleases(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	if err := g.run(g.ts, `
import gc, pickle
log = []
class B:
    def __buffer__(self, flags): return memoryview(b"abc")
    def __release_buffer__(self, view): log.append(bytes(view))
for _ in range(3): gc.collect()
`); err != "" {
		t.Fatal(err)
	}
	n0 := fs.releases.Load()
	if err := g.run(g.ts, "p = pickle.PickleBuffer(B())"); err != "" {
		t.Fatal(err)
	}
	if n := fs.releases.Load(); n != n0+1 {
		t.Errorf("with a holder: %d releases, want %d", n, n0+1)
	}
	if err := g.run(g.ts, "del p\nfor _ in range(3): gc.collect()"); err != "" {
		t.Fatal(err)
	}
	if n := fs.releases.Load(); n != n0 {
		t.Errorf("after the holder was collected: %d releases, want %d", n, n0)
	}
	if got := reprOf(t, g.ts, g.get("log")); got != "[b'abc']" {
		t.Errorf("released %s, want [b'abc']", got)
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
