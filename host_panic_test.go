//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// What a panic of the host's Go code, which the host recovers, leaves of an
// interpreter that goes on (runtime_unwind.go in internal/vm).

// recovered runs code and returns the panic that leaves the Run, or its error.
func recovered(t *testing.T, it *testInterpreter, code string) (r any, err error) {
	t.Helper()
	return recoveredIn(t, it.Exec, code)
}

// runOnMain is Exec on the main thread state, as the Execute of an Executor has it.
func (it *testInterpreter) runOnMain(ctx context.Context, code string) error {
	err, _ := it.runMain(ctx, 0, 0, false, func(th *Thread) error { return th.Exec(code) })
	return err
}

func recoveredIn(t *testing.T, exec func(context.Context, string) error, code string) (r any, err error) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { r = recover() }()
		err = exec(context.Background(), code)
	}()
	select {
	case <-done:
	case <-time.After(hangTime):
		t.Fatalf("the Run does not return\n%s\n%s", code, goroutineStacks())
	}
	return r, err
}

// mineWriter is a Writer of the host's that panics with "mine" once when it is
// armed (arm_out of panicModuleOf).
type mineWriter struct{ armed bool }

func (w *mineWriter) Write(p []byte) (int, error) {
	if w.armed {
		w.armed = false
		panic("mine")
	}
	return len(p), nil
}

// panicModule is a module host whose panic function panics with "mine" at the
// call with the number that arm got, counted from 1.
func panicModule() *Module { return panicModuleOf(new(mineWriter)) }

func panicModuleOf(w *mineWriter) *Module {
	at := 0
	return NewModule("host", Members{
		"arm_out": FuncOf("arm_out", func() { w.armed = true }),
		// guarded calls its argument, and recovers a panic.
		"guarded": Func("guarded", func(th *Thread, args Args) (obj Object, err error) {
			defer func() {
				if recover() != nil {
					obj, err = th.NewStr("recovered"), nil
				}
			}()
			return th.Call(args.Arg(0))
		}),
		"arm": FuncOf("arm", func(n int) { at = n }),
		"panic": Func("panic", func(th *Thread, args Args) (Object, error) {
			if at--; at == 0 {
				panic("mine")
			}
			return th.NewInt(0), nil
		}),
	})
}

// sqliteCallbackCases are the ways in which SQLite calls a function of the program,
// f, in statements that read and that write: the set-up and the statement.
var sqliteCallbackCases = []struct{ name, setup, sql string }{
	{"function", "c.create_function('f', 1, f)", "select f(a) from t"},
	{"function in an update", "c.create_function('f', 1, f)", "update t set a = a + 10 + f(b)"},
	{"function in a RETURNING clause", "c.create_function('f', 1, f)", "insert into t values (9, 9) returning f(a)"},
	{"aggregate step", "class A:\n  def step(self, x): f()\n  def finalize(self): return 1\nc.create_aggregate('f', 1, A)", "select f(a) from t"},
	{"aggregate finalize", "class A:\n  def step(self, x): pass\n  def finalize(self): return f()\nc.create_aggregate('f', 1, A)", "select f(a) from t group by b"},
	{"window", "class A:\n  step = inverse = lambda self, x: f()\n  def value(self): return f()\n  finalize = value\nc.create_window_function('f', 1, A)",
		"select f(a) over (order by a rows between 1 preceding and 1 following) from t"},
	{"collation", "c.create_collation('f', f)", "select a from t order by cast(a as text) collate f"},
	{"index with a collation", "c.create_collation('f', f)", "create index j on t(cast(a as text) collate f)"},
	{"trace", "c.set_trace_callback(f)", "insert into t values (9, 9)"},
	{"progress", "c.set_progress_handler(f, 1)", "update t set a = a + 10"},
	{"progress in a VACUUM", "c.set_progress_handler(f, 1)", "vacuum"},
	{"authorizer", "c.set_authorizer(f)", "update t set a = a + 10"},
	{"authorizer of a table", "c.set_authorizer(f)", "create virtual table v using fts5(a)"},
	{"authorizer of ALTER TABLE", "c.set_authorizer(f)", "alter table t rename a to y"},
}

const sqliteCallbackPrelude = `
import gc, host, sqlite3
def connect(): return sqlite3.connect(DB, uri=True, isolation_level=None, check_same_thread=False, timeout=0)
c = connect()
if not c.execute("select 1 from sqlite_schema").fetchall():
    c.executescript("create table t(a, b); create index i on t(b); insert into t values (1, 1), (2, 2), (3, 3), (4, 4)")
def f(*args): return host.panic()
`

// sqliteCallbackAfter uses the database after the panic, with the connection and
// with another one.
const sqliteCallbackAfter = `
host.arm(0)
c.set_trace_callback(None); c.set_progress_handler(None, 0); c.set_authorizer(None); c.create_collation('f', lambda a, b: 0)
def rows(c): return c.execute("select a, b from t order by b").fetchall()
want = [(1, 1), (2, 2), (3, 3), (4, 4)]
assert not c.in_transaction, 'in a transaction'
assert rows(c) == want, rows(c)
o = connect()
assert rows(o) == want, rows(o)
for x in o, c:
    x.execute("begin immediate"); x.execute("insert into t values (5, 5)"); x.execute("rollback")
    assert x.execute("pragma integrity_check").fetchall() == [('ok',)]
c.close(); o.close(); del c, o, x
`

// TestSQLiteHostPanic checks a panic of the host in each function that SQLite calls:
// the statement is undone, and its connection, the others of the database and the end
// of the interpreter go on as after an exception.
func TestSQLiteHostPanic(t *testing.T) {
	for _, db := range []string{"%s/%d.db", "file:%s/%d.db?cache=shared"} {
		it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
		dir := t.TempDir()
		for i, tt := range sqliteCallbackCases {
			setup := "DB = " + pyStr(fmt.Sprintf(db, dir, i)) + sqliteCallbackPrelude + tt.setup + "\n"
			panics := 0
			for n := 1; ; n++ {
				if n > 20 {
					n += n / 4
				}
				r, err := recovered(t, it, setup+fmt.Sprintf(`
host.arm(%d)
try: c.execute("begin") if "vacuum" != %q else None; c.execute(%q).fetchall(); c.execute("rollback") if c.in_transaction else None
except BaseException as e: print("handler", repr(e), flush=True)
finally: print("finally", flush=True)
`, n, tt.sql, tt.sql))
				if r == nil {
					if err != nil || it.stdout.String() != "finally\n" {
						t.Errorf("%s, call %d: %v\n%s", tt.name, n, err, it.stdout.String())
					}
					it.stdout.Reset()
					break
				}
				panics++
				if r != "mine" || it.stdout.Len() != 0 || it.stderr.Len() != 0 {
					t.Errorf("%s, call %d: panic %v\n%s%s", tt.name, n, r, it.stdout.String(), it.stderr.String())
				}
				it.stdout.Reset()
				it.stderr.Reset()
				if r, err := recovered(t, it, "if c.in_transaction: c.execute('rollback')\n"+sqliteCallbackAfter); r != nil || err != nil {
					t.Fatalf("%s, after the panic of call %d: panic %v, error %v", tt.name, n, r, err)
				}
			}
			if panics == 0 {
				t.Errorf("%s: the function is not called", tt.name)
			}
		}
		closeSoon(t, it)
	}
}

// TestSQLiteHostPanicLeftOpen checks the end of an interpreter after such a panic
// when nothing has closed the connection.
func TestSQLiteHostPanicLeftOpen(t *testing.T) {
	db := pyStr("file:" + t.TempDir() + "/db?cache=shared")
	other := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
	defer closeSoon(t, other)
	if err := other.Exec(context.Background(), "DB = "+db+sqliteCallbackPrelude); err != nil {
		t.Fatal(err)
	}
	for _, after := range []string{"pass", "del c; gc.collect()", "class D:\n  def __del__(self, c=c): c.execute('select 1').fetchall()\nd = D()"} {
		it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
		r, err := recovered(t, it, "DB = "+db+sqliteCallbackPrelude+"c.execute('begin'); c.create_function('f', 1, f); host.arm(3); c.execute('update t set a = f(b)')")
		if r != "mine" {
			t.Errorf("panic %v, error %v", r, err)
		}
		if _, err := recovered(t, it, after); err != nil {
			t.Errorf("%s: %v", after, err)
		}
		closeSoon(t, it)
		if r, err := recovered(t, other, "import gc\nc = connect()"+sqliteCallbackAfter); r != nil || err != nil {
			t.Errorf("%s: another interpreter: panic %v, error %v", after, r, err)
		}
	}
}

// TestSQLiteHostPanicOfThread calls SQLite with the Thread, without Python code
// around the call: the panic leaves the call of the Thread.
func TestSQLiteHostPanicOfThread(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
	defer closeSoon(t, it)
	var r any
	err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec("DB = ':memory:'" + sqliteCallbackPrelude + "c.create_function('f', 1, f)\nhost.arm(2)\nexecute = c.execute"); err != nil {
			return err
		}
		execute, err := th.Eval("execute")
		if err != nil {
			return err
		}
		func() {
			defer func() { r = recover() }()
			_, err := th.Call(execute, th.NewStr("update t set a = f(b)"))
			t.Errorf("the call returns: %v", err)
		}()
		return th.Exec("host.arm(0)\nassert c.execute('select a from t order by a').fetchall() == [(1,), (2,), (3,), (4,)]")
	})
	if r != "mine" || err != nil {
		t.Errorf("panic %v, error %v", r, err)
	}
}

// TestSQLiteInternalError makes a mistake in each function that SQLite calls: the
// interpreter ends, and another one goes on with the database, whose cache they
// share.
func TestSQLiteInternalError(t *testing.T) {
	other := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
	defer closeSoon(t, other)
	dir := t.TempDir()
	for i, tt := range sqliteCallbackCases {
		for _, n := range []int{1, 2} {
			db := "DB = " + pyStr(fmt.Sprintf("file:%s/%d.db?cache=shared", dir, i)) + sqliteCallbackPrelude
			if err := other.Exec(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
			_, err := recovered(t, it, db+fmt.Sprintf(`
import _mistake
calls = 0
def f(*args):
    global calls
    calls += 1
    if calls == %d: _mistake.pointer()
    return 0
%s
c.execute(%q).fetchall()
_mistake.fatal() # it is not called as often
`, n, tt.setup, tt.sql))
			var mistake *InternalError
			if !errors.As(err, &mistake) || !strings.Contains(err.Error(), "nil pointer") && n == 1 {
				t.Errorf("%s: %v", tt.name, err)
			}
			if strings.Contains(err.Error(), "nil pointer") {
				// Before Close too.
				if r, err := recovered(t, other, sqliteCallbackAfter); r != nil || err != nil {
					t.Fatalf("%s: another interpreter: panic %v, error %v", tt.name, r, err)
				}
			}
			closeSoon(t, it)
		}
	}
}

// TestHostPanicUnwinds checks what is left of the code that a panic of the host leaves:
// the main thread of an Executor and a Run on a thread of its own go on as after an
// exception, 300 times.
func TestHostPanicUnwinds(t *testing.T) {
	const after = `
import sys, gc, asyncio, threading, warnings, contextvars, io
def check():
    assert sys._getframe(1).f_back is None, 'frames are left'
    assert sys.exception() is None
    assert sys.getprofile() is None and sys.gettrace() is None
    r = []
    class E:
        def __del__(self): r.append(1)
    E(); gc.collect()
    assert r == [1], 'finalizers do not run'
    async def two():
        async def g(): yield 2
        async for x in g(): await asyncio.sleep(0)
        return x
    assert asyncio.run(two()) == 2
    sys.setprofile(lambda *a: r.append(a)); len(''); sys.setprofile(None)
    assert len(r) > 1, 'nothing is profiled'
    with warnings.catch_warnings(): warnings.simplefilter('ignore'); warnings.warn('x')
    def deep(n): return n and deep(n - 1)
    deep(sys.getrecursionlimit() - 50)
    t = threading.Thread(target=lambda: r.append('thread')); t.start(); t.join()
    assert r[-1] == 'thread'
check()
`
	for _, tt := range []struct{ name, code, after string }{
		{"function", "def f(): host.panic()\nf()", ""},
		{"deep", "def f(n): f(n - 1) if n else host.panic()\nf(500)", ""},
		{"finally", "try: host.panic()\nexcept BaseException as e: bad = e\nfinally: bad = 1", "assert 'bad' not in globals()"},
		{"loop", "import asyncio\nasync def f(): host.panic()\nasyncio.run(f())", ""},
		{"kept loop", "import asyncio\nloop = globals().get('loop') or asyncio.new_event_loop()\nasync def f(): host.panic()\nloop.run_until_complete(f())",
			"async def one(): return 1\nassert loop.run_until_complete(one()) == 1"},
		{"context", "import contextvars\nv = contextvars.ContextVar('v', default=0)\nctx = contextvars.copy_context()\ndef f(): v.set(1); contextvars.copy_context().run(host.panic)\nctx.run(f)",
			"assert v.get() == 0; assert ctx.run(v.get) == 1"},
		{"special methods", "class C:\n  def __getitem__(self, i): host.panic(); return i\n  def __len__(self): host.panic(); return 1\n  def __bool__(self): host.panic(); return True\n  @property\n  def p(self): host.panic(); return 1\n" +
			"def f(c, k):\n  for i in range(40):\n    if i == 39: host.arm(k)\n    c.p; c[i]; len(c); a = 1 if c else 2\nhost.arm(0); k = globals().get('k', 0) % 4 + 1; f(C(), k)",
			"c = C(); assert (c.p, c[7], len(c), bool(c)) == (1, 7, 1, True)"},
		{"handler", "def f():\n  try: 1/0\n  except ZeroDivisionError: host.panic()\nf()", ""},
		{"finalizer", "import gc\nclass D:\n  def __del__(self): host.panic()\nD(); gc.collect()", ""},
		{"weakref callback", "import weakref, gc\nclass D: pass\nd = D(); w = weakref.ref(d, lambda w: host.panic()); del d; gc.collect()", ""},
		{"profile", "import sys\nsys.setprofile(lambda *a: host.panic())\nlen('')", ""},
		{"store", "import sys, dis\nM = sys.monitoring; I, L = M.events.INSTRUCTION, M.events.BRANCH_LEFT\nb = bytearray(b'abc')\ndef g(b): return memoryview(b)\n" +
			"def f(b):\n  for x in map(memoryview, [b]): pass\n  x = None\n  y = g(b)\nstores = {i.offset for i in dis.get_instructions(f) if i.opname == 'STORE_FAST'}\n" +
			"M.use_tool_id(4, 't'); M.register_callback(4, L, lambda *a: host.panic()); M.register_callback(4, I, lambda c, o: host.panic() if o in stores else None)\n" +
			"turn = globals().get('turn', 0) + 1; host.arm(1 + turn % 4)\nM.set_local_events(4, f.__code__, I | L); f(b)",
			"M.set_local_events(4, f.__code__, 0); M.free_tool_id(4); b.append(1); f(b); b.append(2)"},
		{"old value of a store", "import sys, weakref\nM = sys.monitoring; I = M.events.INSTRUCTION\nclass Old: pass\ndef f():\n  global fr, w\n  fr = sys._getframe(); y = Old(); w = weakref.ref(y)\n  y = host.panic()\n" +
			"M.use_tool_id(4, 't'); M.register_callback(4, I, lambda *a: None); M.set_local_events(4, f.__code__, I); f()",
			"import gc; M.set_local_events(4, f.__code__, 0); M.free_tool_id(4); fr.clear(); gc.collect(); assert w() is None"},
		{"trace", "import sys\ndef tr(*a): host.panic()\nsys.settrace(tr)\ndef f(): pass\nf()", ""},
		{"repr", "class R:\n  def __repr__(self): host.panic()\nl = [0]\nl.append([R(), l])\nrepr(l)", "l[1][0] = 1; assert repr(l) == '[0, [1, [...]]]', repr(l)"},
		{"generator", "def g():\n  try: yield host.panic()\n  finally: bad = 1\nx = g()\ndef f(): yield from x\ny = f(); next(y)",
			"assert not x.gi_running and x.gi_frame is None and y.gi_frame is None; assert list(x) == []"},
		{"frame", "import sys\ndef f(a): global fr; fr = sys._getframe(); b = 2; host.panic()\nf(1)", "assert fr.f_locals['b'] == 2, fr.f_locals; fr.clear()"},
		{"sort key", "l = [3, 1, 2]\nl2 = sorted(l, key=lambda x: host.panic())", "assert sorted(l) == [1, 2, 3]"},
		{"sort", "class K:\n  def __init__(self, n): self.n = n\n  def __lt__(self, o): host.panic(); return self.n < o.n\nwas = [K(i * 7919 % 1000) for i in range(1000)]\nl = was[:]\nhost.arm(1 + (globals().get('turn', 0) * 79) % 8000); turn = globals().get('turn', 0) + 1\nl.sort()",
			"assert len(l) == 1000 and set(map(id, l)) == set(map(id, was)); l.sort(); assert [x.n for x in l] == list(range(1000))"},
		{"sort tuples", "class K(int):\n  def __lt__(self, o): host.panic(); return int(self) < int(o)\nwas = [(K(i * 7919 % 1000), i) for i in range(1000)]\nl = was[:]\nhost.arm(1 + (globals().get('turn', 0) * 49) % 5000); turn = globals().get('turn', 0) + 1\nl.sort(reverse=True)",
			"assert len(l) == 1000 and set(map(id, l)) == set(map(id, was))"},
		{"callback of the collector", "import gc\ndef cb(*a): host.panic()\ngc.callbacks.append(cb)\ngc.collect()", "gc.callbacks.clear()"},
		{"update", "def g(): yield 'a', 1; host.panic()\nd = {}\nd.update(g())", "assert d == {'a': 1}; d.update(b=2)"},
		{"buffered file", "import io\nclass R(io.RawIOBase):\n  def writable(self): return True\n  def write(self, b): host.panic(); return len(b)\nr = R(); w = io.BufferedWriter(r); w.write(b'x'); w.flush()",
			"w.flush(); w.close()"},
		{"import", "import sys, os, tempfile\nd = tempfile.mkdtemp(); open(d + '/pm.py', 'w').write('import host\\nhost.panic()'); sys.path.insert(0, d)\nimport pm",
			"assert 'pm' not in sys.modules; import pm; sys.path.remove(d); del sys.modules['pm']"},
		{"finder", "import sys\nclass F:\n  def find_spec(self, *a): host.panic()\nsys.meta_path.insert(0, F())\nimport nosuch", "del sys.meta_path[0]\ntry: import nosuch\nexcept ImportError: pass"},
		{"warnings", "import warnings\nwarnings.showwarning = lambda *a, **k: host.panic()\nwith warnings.catch_warnings(): warnings.simplefilter('always'); warnings.showwarning = lambda *a, **k: host.panic(); warnings.warn('x')",
			"import importlib; warnings.resetwarnings(); importlib.reload(warnings)"},
		{"tls callback", "import test.certdata, os; CERT = os.path.join(os.path.dirname(test.certdata.__file__) if test.certdata.__file__ else test.certdata.__path__[0], 'keycert.pem')\n" + tlsPair + "sctx.sni_callback = lambda *a: host.panic()\nshake()", "try: s.do_handshake()\nexcept ssl.SSLError: pass"},
		{"stdout", "host.arm_out(); print('x', flush=True)", "print('x', flush=True)"},
		{"subinterpreter", "from concurrent import interpreters\nip = interpreters.create()\nhost.arm_out(); ip.exec('def f(n): return f(n - 1) if n else print(1, flush=True)\\nf(50)')", "ip.exec('x = 1'); ip.close()"},
		{"locks", "import threading\nk, j = threading.RLock(), threading.Lock()\ndef f():\n  with k: host.panic()\nwith j, k:\n  try: f()\n  finally: pass",
			"assert not j.locked(); r = []; t = threading.Thread(target=lambda: (k.acquire(timeout=30) and (k.release(), r.append(1)))); t.start(); t.join(); assert r"},
		{"logging", "import logging, sys\nlogging.basicConfig(stream=sys.stdout, force=True); host.arm_out(); logging.error('x')",
			"import threading; t = threading.Thread(target=logging.error, args=('x',)); t.start(); t.join()"},
		{"compiled call", "def f(x):\n  t = 0\n  for i in range(3000): t += i\n  if x: host.panic()\n  return t\nfor i in range(200): f(0)\nf(1)", ""},
		{"backup", "import sqlite3\na, b = (sqlite3.connect(':memory:', check_same_thread=False) for _ in 'ab')\na.executescript('create table t(a); insert into t values (zeroblob(100000))')\na.backup(b, pages=1, progress=lambda *x: host.panic())",
			"a.execute('insert into t values (1)'); a.commit(); a.backup(b); assert b.execute('select count(*) from t').fetchall() == [(2,)]; a.close(); b.close()"},
		{"thread", "import threading\ndef f(): pass\nt = threading.Thread(target=f); t.start(); t.join()\nhost.panic()", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := new(mineWriter)
			it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Stdout, o.Modules = stdlib.FS, w, []*Module{panicModuleOf(w)} })
			defer closeSoon(t, it)
			for _, run := range []func(string) (any, error){
				func(code string) (any, error) { return recoveredIn(t, it.runOnMain, code) },
				func(code string) (any, error) { return recovered(t, it, code) },
			} {
				for n := range 101 {
					if r, err := run("import host\nhost.arm(1)\n" + tt.code); r != "mine" {
						t.Fatalf("%d: panic %v, error %v", n, r, err)
					}
					if n%100 != 0 && tt.after == "" {
						continue
					}
					code := tt.after
					if n%100 == 0 {
						code += after
					}
					if r, err := run("host.arm(0)\n" + code); r != nil || err != nil {
						t.Fatalf("%d, afterwards: panic %v, error %v", n, r, err)
					}
				}
			}
		})
	}
}

// TestHostPanicOfTool checks the session of an Executor after a panic of a tool.
func TestHostPanicOfTool(t *testing.T) {
	boom := func(ctx context.Context, args string) (string, error) { panic("mine") }
	e := newTestExecutor(t, ExecOptions{Tools: []Tool{{Name: "a", Async: true, Call: boom}, {Name: "s", Call: boom}}})
	run := func(code string) (r any) {
		defer func() { r = recover() }()
		if res := execute(t, e, code); res.Exception != nil {
			t.Errorf("%s: %s", code, res.Exception.Traceback)
		}
		return nil
	}
	for _, code := range []string{
		"import tools\ntools.s()",
		"import tools, asyncio\nasyncio.run(tools.a())",
		"import tools\nawait tools.a()",
		"import tools\nasync def f(): tools.s()\nawait f()",
	} {
		for range 101 {
			r := run(code)
			if p, ok := r.(*vm.HostPanic); ok {
				r = p.Value
			}
			if r != "mine" {
				t.Fatalf("%q: panic %v", code, r)
			}
		}
		for _, after := range []string{
			"import sys\nassert sys._getframe().f_back is None",
			"import asyncio\nassert asyncio.run(asyncio.sleep(0, 1)) == 1",
			"import asyncio\nassert await asyncio.sleep(0, 2) == 2",
		} {
			if r := run(after); r != nil {
				t.Errorf("%q, then %q: panic %v", code, after, r)
			}
		}
	}
}

// TestHostPanicOfStdlib checks what an Execute says of an interpreter that a panic of the
// host's fs.FS has ended: in the start of a subinterpreter, where nothing can go on.
func TestHostPanicOfStdlib(t *testing.T) {
	var bad atomic.Bool
	files := &startFS{base: stdlib.FS, at: func(int64) error {
		if bad.Load() {
			panic("mine")
		}
		return nil
	}}
	e := newTestExecutor(t, ExecOptions{Stdlib: files})
	checkStop(t, execute(t, e, "x = 1; import _interpreters"), StopFinished, "")
	bad.Store(true)
	r, err := recoveredIn(t, func(ctx context.Context, code string) error {
		_, err := e.Execute(ctx, code)
		return err
	}, "_interpreters.create()")
	bad.Store(false)
	if r != "mine" {
		t.Fatalf("the panic of the host's fs.FS: %v, %v", r, err)
	}
	res := execute(t, e, "x")
	if res.Stop != StopCrash || !res.SessionLost || res.Crash != ErrInterpreterEnded || !strings.Contains(res.Hint, "was not run. The names") {
		t.Errorf("after it: %s\nCrash: %v", resultJSON(res), res.Crash)
	}
	checkStop(t, execute(t, e, "x = 2"), StopFinished, "")
}

// TestHostRecoversHostPanic calls Python code from a function of the host that recovers
// the panic of another one: the code around the call goes on as it was.
func TestHostRecoversHostPanic(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
	defer closeSoon(t, it)
	const code = `
import asyncio, contextvars, gc, host, io, sys, threading, warnings
v = contextvars.ContextVar('v', default=0)
def fall(n):
    if n: return fall(n - 1)
    v.set(5)
    try: 1 / 0
    except ZeroDivisionError: host.arm(1); host.panic()
def g(): yield contextvars.copy_context().run(fall, 20)
def depth():
    f, n = sys._getframe(), 0
    while f: f, n = f.f_back, n + 1
    return n
def deep(n): return n and deep(n - 1)
async def main():
    v.set(1)
    for i in range(300):
        was, x = depth(), g()
        try: raise KeyError(i)
        except KeyError as e:
            assert host.guarded(lambda: next(x)) == 'recovered'
            assert sys.exception() is e
        assert v.get() == 1 and depth() == was and x.gi_frame is None
        await asyncio.sleep(0)
    deep(sys.getrecursionlimit() - 100)
    return 'done'
assert asyncio.run(main()) == 'done'

# The locks of files: the one taken within the call is free, the one around it is not.
class Raw(io.RawIOBase):
    def __init__(self, f): self.f, self.got = f, b''
    def writable(self): return True
    def write(self, b): self.f(); self.got += bytes(b); return len(b)
def fail():
    if armed: host.arm(1); host.panic()
inner = io.BufferedWriter(Raw(fail))
def outer_write():
    assert host.guarded(inner.flush) == 'recovered'
    try: outer.write(b'z')
    except RuntimeError as e: assert 'reentrant' in str(e), e
    else: assert 0, 'the lock is free'
outer = io.BufferedWriter(Raw(outer_write))
for _ in range(100):
    armed = True
    inner.write(b'x'); outer.write(b'y'); outer.flush()
    armed = False
    t = threading.Thread(target=inner.flush); t.start(); t.join()
assert inner.raw.got == b'x' * 100 and outer.raw.got == b'y' * 100

# The exception that is handled around the call keeps its traceback.
import traceback
def held():
    host.arm(1)
    try: {}['x']
    except KeyError:
        assert host.guarded(host.panic) == 'recovered'
        return len(traceback.extract_tb(sys.exception().__traceback__))
def raises():
    host.arm(1)
    try: {}['x']
    except KeyError:
        host.guarded(host.panic)
        raise
for i in range(100):
    assert held() == 1, held()
    try: raises()
    except KeyError as e:
        names = [f.name for f in traceback.extract_tb(e.__traceback__)]
        assert names == ['<module>', 'raises'], names

# A finalizer, a collection, a repr and a warning go on around the call.
class D:
    def __del__(self): r.append(host.guarded(lambda: fall(3)))
r = []; D(); gc.collect(); D(); gc.collect()
assert r == ['recovered'] * 2, r
class R:
    def __repr__(self): host.guarded(lambda: repr(l)); return host.guarded(lambda: fall(3))
l = [R()]; l.append(l)
assert repr(l) == '[recovered, [...]]', repr(l)
l.sort(key=lambda x: host.guarded(lambda: fall(3)))
assert len(l) == 2
`
	if r, err := recovered(t, it, code); r != nil || err != nil {
		t.Errorf("panic %v, error %v", r, err)
	}
	// In the function of a Run itself.
	err := it.Run(context.Background(), func(th *Thread) error {
		f, err := th.Eval("lambda: fall(200)")
		if err != nil {
			return err
		}
		for range 300 {
			func() {
				defer func() {
					if r := recover(); r != "mine" {
						t.Errorf("panic %v", r)
					}
				}()
				th.Call(f)
			}()
		}
		return th.Exec("assert depth() == 2, depth()\ndeep(sys.getrecursionlimit() - 100)")
	})
	if err != nil {
		t.Error(err)
	}
}

// TestHostRecoversInternalError makes a mistake in what the methods of Thread run, and
// recovers it: the interpreter ends all the same, where the function returns or uses the
// Thread again.
func TestHostRecoversInternalError(t *testing.T) {
	methods := map[string]func(th *Thread, x Object) error{
		"Attr":       func(th *Thread, x Object) error { _, err := th.Attr(x, "a"); return err },
		"SetAttr":    func(th *Thread, x Object) error { return th.SetAttr(x, "a", None) },
		"DelAttr":    func(th *Thread, x Object) error { return th.DelAttr(x, "a") },
		"HasAttr":    func(th *Thread, x Object) error { _, err := th.HasAttr(x, "a"); return err },
		"Call":       func(th *Thread, x Object) error { _, err := th.Call(x); return err },
		"CallKw":     func(th *Thread, x Object) error { _, err := th.CallKw(x, nil, nil); return err },
		"CallMethod": func(th *Thread, x Object) error { _, err := th.CallMethod(x, "__call__"); return err },
		"Item":       func(th *Thread, x Object) error { _, err := th.Item(x, x); return err },
		"SetItem":    func(th *Thread, x Object) error { return th.SetItem(x, x, x) },
		"DelItem":    func(th *Thread, x Object) error { return th.DelItem(x, x) },
		"Len":        func(th *Thread, x Object) error { _, err := th.Len(x); return err },
		"Contains":   func(th *Thread, x Object) error { _, err := th.Contains(x, None); return err },
		"Iter":       func(th *Thread, x Object) error { return th.Iter(x, func(Object) error { return nil }) },
		"Repr":       func(th *Thread, x Object) error { _, err := th.Repr(x); return err },
		"Str":        func(th *Thread, x Object) error { _, err := th.Str(x); return err },
		"Truth":      func(th *Thread, x Object) error { _, err := th.Truth(x); return err },
		"Compare":    func(th *Thread, x Object) error { _, err := th.Compare(x, LT, x); return err },
		"Int":        func(th *Thread, x Object) error { _, err := th.Int(x); return err },
		"BigInt":     func(th *Thread, x Object) error { _, err := th.BigInt(x); return err },
		"Float":      func(th *Thread, x Object) error { _, err := th.Float(x); return err },
		"Exec":       func(th *Thread, x Object) error { return th.Exec("x()") },
		"Eval":       func(th *Thread, x Object) error { _, err := th.Eval("x()"); return err },
	}
	const code = `
import _mistake
def f(*args): _mistake.pointer()
class X:
    __call__ = __getitem__ = __setitem__ = __delitem__ = __len__ = __contains__ = __iter__ = __repr__ = f
    __str__ = __lt__ = __index__ = __float__ = __hash__ = f
    a = property(f, f, f)
class T(X): __bool__ = f
x = T()
`
	for name, call := range methods {
		for _, how := range []string{"returns", "uses", "panics", "in the Run"} {
			t.Run(name+" "+how, func(t *testing.T) {
				guarded := func(th *Thread, x Object) (err error) {
					defer func() {
						if recover() == nil {
							t.Error("no panic")
						}
						switch how {
						case "uses":
							th.Exec("import sys")
							t.Error("the Thread goes on")
						case "panics":
							panic("mine")
						}
					}()
					return call(th, x)
				}
				mod := NewModule("host", Members{"call": Func("call", func(th *Thread, args Args) (Object, error) {
					return None, guarded(th, args.Arg(0))
				})})
				it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{mod} })
				r, err := recoveredIn(t, func(ctx context.Context, code string) error {
					return it.Run(ctx, func(th *Thread) error {
						if err := th.Exec(code); err != nil || how != "in the Run" {
							return err
						}
						x, err := th.Eval("x")
						if err != nil {
							return err
						}
						return guarded(th, x)
					})
				}, map[bool]string{true: code, false: code + "import host\nhost.call(x)\nprint('goes on', flush=True)"}[how == "in the Run"])
				if want := map[bool]any{true: "mine", false: nil}[how == "panics"]; r != want {
					t.Errorf("panic %v", r)
				}
				if r != nil {
					err = it.Exec(context.Background(), "pass")
				}
				var mistake *InternalError
				if !errors.As(err, &mistake) || !strings.Contains(err.Error(), "nil pointer") || !strings.Contains(string(mistake.Stack), "internal/vm.") {
					t.Errorf("error %v", err)
				}
				if it.stdout.Len() != 0 {
					t.Error(it.stdout.String())
				}
				closeSoon(t, it)
			})
		}
	}
}

// TestNestedRunInternalError makes the mistake in a Run in the function of Detach, whose
// error the host drops: the Run around it ends too.
func TestNestedRunInternalError(t *testing.T) {
	var it *testInterpreter
	var inner error
	mod := NewModule("host", Members{"nested": Func("nested", func(th *Thread, args Args) (Object, error) {
		th.Detach(func() { inner = it.Exec(context.Background(), "import _mistake; _mistake.pointer()") })
		t.Error("the function goes on")
		return None, nil
	})})
	it = startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{mod} })
	_, err := recovered(t, it, "import host\nhost.nested()")
	var mistake *InternalError
	if !errors.As(inner, &mistake) || !errors.As(err, &mistake) {
		t.Errorf("the Run in Detach: %v, the one around it: %v", inner, err)
	}
	closeSoon(t, it)
}

type writerFunc func(b []byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// TestHostPanicOuterThread recovers a panic in functions of the host that Python code
// calls within a call of the Thread of the Run, and that use this Thread and not their
// own: the unwinding stops where the function was called, and not where the Run began.
func TestHostPanicOuterThread(t *testing.T) {
	var outer *Thread
	var get func(name string) Object
	caught := 0
	call := func(obj *Object, th *Thread, f Object) {
		defer func() {
			if r := recover(); r != "mine" {
				t.Errorf("panic %v", r)
			}
			caught++
			*obj = None
		}()
		_, err := th.Call(f)
		t.Errorf("no panic, error %v", err)
	}
	members := Members{"panic": Func("panic", func(*Thread, Args) (Object, error) { panic("mine") })}
	for name, f := range map[string]func(th *Thread, obj *Object){
		"outer":  func(th *Thread, obj *Object) { call(obj, outer, get("deep")) },
		"after":  func(th *Thread, obj *Object) { th.Call(get("fine")); call(obj, outer, get("deep")) },
		"mixed":  func(th *Thread, obj *Object) { call(obj, outer, get("deep")); call(obj, th, get("deep")) },
		"levels": func(th *Thread, obj *Object) { *obj, _ = outer.Call(get("calls_outer")) },
		"direct": func(th *Thread, obj *Object) { *obj, _ = outer.Call(get("host_outer")) },
		// The panic passes a function of the host that uses its own Thread.
		"pass_":  func(th *Thread, obj *Object) { *obj, _ = th.Call(get("deep")) },
		"passes": func(th *Thread, obj *Object) { call(obj, outer, get("calls_pass")) },
	} {
		members[name] = Func(name, func(th *Thread, args Args) (obj Object, err error) {
			f(th, &obj)
			return obj, nil
		})
	}
	it := startTestInterpreter(t, func(o *Options) {
		o.Stdlib, o.Modules = stdlib.FS, []*Module{NewModule("host", members)}
		o.Audit = func(th *Thread, event string, args []Object) error {
			if event == "mine" {
				var obj Object
				call(&obj, outer, get("deep"))
			}
			return nil
		}
		// A Writer has no Thread of its own.
		o.Stdout = writerFunc(func(b []byte) (int, error) {
			if strings.Contains(string(b), "mine") {
				var obj Object
				call(&obj, outer, get("deep"))
				outer.Call(get("fine"))
				call(&obj, outer, get("calls_pass"))
			}
			return len(b), nil
		})
	})
	defer closeSoon(t, it)
	for _, name := range []string{"outer", "after", "mixed", "levels", "direct", "passes", "audit", "writes", "all"} {
		err := it.Run(context.Background(), func(th *Thread) error {
			outer = th
			get = func(name string) Object {
				obj, err := outer.Eval(name)
				if err != nil {
					t.Error(err)
				}
				return obj
			}
			if err := th.Exec(`
import contextvars, host, sys
v = contextvars.ContextVar('v')
host_outer = host.outer
def fine(): pass
def deep(n=5):
    if n: return deep(n - 1)
    try: 1 / 0
    except ZeroDivisionError: contextvars.copy_context().run(fail)
def fail():
    v.set('fail')
    host.panic()
def calls_outer(): host.outer(); return calls_outer
def calls_pass(): host.pass_()
def audit(): sys.audit('mine')
def writes(): print('mine', flush=True)
def everything():
    for f in host.outer, host.after, host.mixed, host.levels, host.direct, host.passes, audit, writes: g(f)
def depth():
    f, n = sys._getframe(), 0
    while f: f, n = f.f_back, n + 1
    return n
def g(f, a=3):
    b, was = a + 1, depth()
    v.set(a)
    try: raise KeyError(a)
    except KeyError as e:
        f()
        assert sys.exception() is e
    assert depth() == was and v.get() == a
    return a + b
def top(f):
    l = [1, 2]
    return g(f) + len(l)
def r(n): return n and r(n - 1)
`); err != nil {
				return err
			}
			f := map[string]string{"audit": "audit", "writes": "writes", "all": "everything"}[name]
			if f == "" {
				f = "host." + name
			}
			for range 100 {
				res, err := th.Call(get("top"), get(f))
				if err != nil {
					return err
				}
				if n, err := th.Int(res); n != 9 || err != nil {
					t.Errorf("%s: top() returns %d, %v", name, n, err)
				}
			}
			return th.Exec("assert sys.exception() is None and depth() == 2\nr(sys.getrecursionlimit() - 100)")
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if caught == 0 {
			t.Errorf("%s: no panic", name)
		}
		caught = 0
	}
}

// TestHostPanicKeepsArguments recovers a panic in a function of the host whose arguments
// are on the stack of the thread, above the last frame: the Python code that it calls
// afterwards does not write over them, nor over a frame that is being made ready.
func TestHostPanicKeepsArguments(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) {
		o.Stdlib, o.Modules = stdlib.FS, []*Module{NewModule("host", Members{
			"panic": Func("panic", func(*Thread, Args) (Object, error) { panic("mine") }),
			"keeps": Func("keeps", func(th *Thread, args Args) (Object, error) {
				var was []Object
				for i := range args.Len() {
					was = append(was, args.Arg(i))
				}
				for _, name := range []string{"fail", "fill"} {
					f, err := th.Eval(name)
					if err != nil {
						return Object{}, err
					}
					func() {
						defer func() {
							if r := recover(); r != nil && (r != "mine" || name != "fail") {
								t.Errorf("panic %v", r)
							}
						}()
						if _, err = th.Call(f); err != nil {
							t.Error(err)
						}
					}()
				}
				for i, arg := range was {
					if !vm.Is(args.Arg(i).value, arg.value) {
						t.Errorf("argument %d of %d is another object", i, len(was))
					}
				}
				return None, nil
			}),
		})}
	})
	defer closeSoon(t, it)
	fill := "def fill():\n"
	for i := range 80 {
		fill += fmt.Sprintf("    v%d = 'local %d'\n", i, i)
	}
	fill += "    return deeper(20)\n"
	const code = `
import functools, host
def deeper(n):
    a = b = c = d = e = 'deeper'
    return n and deeper(n - 1)
def fail(n=3): return fail(n - 1) if n else host.panic()
class C:
    def __enter__(self): return self
    __exit__ = host.keeps
class Get:
    __get__ = host.keeps
class Has: x = Get()
class K(str):
    def __eq__(self, other): host.keeps(); return str.__eq__(self, other)
    def __hash__(self): return hash(str(self))
def f(a, b, c, *rest, x, y): return a, b, c, rest, x, y
def calls():
    here = [object() for i in range(5)]
    functools.partial(host.keeps, *here)()
    functools.partial(host.keeps, here, 1.5)(2.5, 'x')
    functools.reduce(host.keeps, here)
    list(map(host.keeps, here, here))
    with C(): pass
    try:
        with C(): raise KeyError
    except KeyError: pass
    Has().x
    assert f(1, 2, 3, 4, **{K('x'): 5, K('y'): 6}) == (1, 2, 3, (4,), 5, 6)
    assert len(here) == 5
for i in range(200): calls()
def nested(n): return nested(n - 1) if n else calls()
for i in range(0, 400, 7): nested(i) # over the ends of the chunks
`
	if r, err := recovered(t, it, fill+code); r != nil || err != nil {
		t.Errorf("panic %v, error %v", r, err)
	}
}
