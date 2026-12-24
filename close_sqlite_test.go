//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCloseReleasesDatabases ends interpreters whose threads use a database file:
// in a statement, in a function that a statement calls, with rows that were not
// fetched, or not at all, with the connection in a local variable. The locks of
// SQLite are the process's: the file must be free for the other interpreters once
// Close has returned, and what was not committed is rolled back.
func TestCloseReleasesDatabases(t *testing.T) {
	const prelude = `
import sqlite3, threading, time
started = threading.Event() # set by a thread right before what it is to be in at the end, or in that
def con(p=None): return sqlite3.connect(p or P, isolation_level=None, check_same_thread=False)
def start(f): threading.Thread(target=f, daemon=True).start()
def also(f): begins = threading.Event(); start(lambda: (begins.set(), f())); begins.wait()
def write(c): c.execute('begin immediate'); c.execute('insert into t values (-1)')
def sleep(*args): started.set(); time.sleep(1000)
def virtual(c):
  c.execute('create virtual table v using fts5(a)'); c.executemany('insert into v values (?)', [('a b',)] * 50)
  r = c.execute("select * from v where v match 'a'"); r.fetchone(); return r
def tree(c):
  c.execute('create virtual table v using rtree(id, a, b, +c)'); write(c); c.executemany('insert into v values (?, ?, ?, ?)', [(i, i, i + 1, 'c') for i in range(500)])
def compiles(c, n, q): # sleeps in the nth SELECT of q, while SQLite compiles it, in memory that is full of x
  c.execute('select ' + ','.join(["'" + 'x' * 1000 + "'"] * 60)).fetchall()
  left = [0] * (n - 1)
  def authorizer(action, *args):
    if action == sqlite3.SQLITE_SELECT: left.pop() if left else sleep()
    return 0
  c.set_authorizer(authorizer); c.execute(q)
def endless(c): # a statement that is under way when it sets started
  c.create_function('ready', 0, started.set)
  c.execute('with recursive n(i) as (select 1 union all select i + 1 from n) select count(*) from n where i <> 1000 or ready()')
`
	const finalizer = "c = con()\nclass D:\n  def __del__(self, c=c): c.execute('select 1').fetchall()\nd = D()\n"
	other := startTestInterpreter(t, noSandbox)
	defer mustReturn(t, "Close", func() { other.Close() })
	for _, c := range []struct {
		name, code string
		commits    bool // the threads commit rows of -1
		noSandbox  bool // a sandbox refuses the program
		rounds     int  // how often, when the moment of the end matters
	}{
		{name: "statement", code: "def f(): c = con(); write(c); endless(c)\nstart(f)"},
		{name: "nothing", code: "def f(): c = con(); write(c); sleep()\nstart(f)"},
		{name: "rows", code: "def f(): c = con(); r = c.execute('select a.x from t a, t b, t c'); r.fetchone(); sleep()\nstart(f)"},
		{name: "function", code: "def f(): c = con(); c.create_function('f', 0, sleep); write(c); c.execute('select f()')\nstart(f)"},
		{name: "two threads", code: "c = con()\ndef f(): c.create_function('f', 0, sleep); write(c); c.execute('select f()')\nstart(f); started.wait(); also(lambda: c.execute('select 1').fetchall())"},
		{name: "lock", code: "a = con(); write(a)\ndef f(): c = sqlite3.connect(P, isolation_level=None, timeout=1000); started.set(); c.execute('begin immediate')\nstart(f)"},
		{name: "backup", code: "a = con()\ndef f(): b = sqlite3.connect(P + '2'); a.backup(b, pages=1, progress=sleep)\nstart(f)"},
		{name: "backup waits", code: "a = con(); b = con(); b.execute('begin exclusive')\ndef f(): c = sqlite3.connect(P + '2'); started.set(); a.backup(c, sleep=1000)\nstart(f)"},
		{name: "backup of a connection in use", code: "a = con(); write(a); a.create_function('f', 0, sleep); go = threading.Event(); steps = threading.Event()\n" +
			"def progress(*args):\n  if not go.is_set(): go.set(); started.wait(); steps.set()\n" +
			"def f(): b = sqlite3.connect(P + '2'); a.backup(b, pages=1, progress=progress)\nstart(f); start(lambda: (go.wait(), a.execute('select f()'))); steps.wait()"},
		{name: "end of a backup of a connection in use", code: "a = con(); write(a); a.create_function('f', 0, sleep); go = threading.Event(); steps = threading.Event()\n" +
			"def progress(*args): go.set(); started.wait(); steps.set(); raise SystemExit\n" +
			"def f(): b = sqlite3.connect(P + '2'); a.backup(b, pages=1, progress=progress)\nstart(f); start(lambda: (go.wait(), a.execute('select f()'))); steps.wait()"},
		{name: "blob", code: "def f():\n  c = con(); c.execute('update t set x = zeroblob(100) where rowid = 1'); write(c); b = c.blobopen('t', 'x', 1); b.write(b'abc'); del c; sleep()\nstart(f)"},
		{name: "wal", code: "def f(): c = con(); c.execute('pragma journal_mode = wal'); write(c); sleep()\nstart(f)"},
		{name: "many connections", code: "def f():\n  while True: c = con(); write(c); c.execute('commit'); started.set(); c.close()\nfor _ in range(4): start(f)", commits: true},
		// The end finalizes a cursor of a connection that a thread is in a call with,
		// has ended in, or waits for.
		{name: "one connection", code: "c = con()\ndef f():\n  started.set()\n  while True: c.execute('insert into t values (-1)'); c.execute('select count(*) from t').fetchall()\nfor _ in range(8): start(f)", commits: true},
		{name: "cursor and statement", code: "c = con(); r = c.execute('select x from t'); r.fetchone()\ndef f(): write(c); endless(c)\nstart(f)"},
		{name: "cursor and function", code: "c = con(); r = c.execute('select x from t'); r.fetchone()\ndef f(): c.create_function('f', 0, sleep); write(c); c.execute('select f()')\nstart(f)"},
		// A statement outside a transaction, half of whose changes are made.
		{name: "half a statement", code: "def g(x):\n  if x == 10: sleep()\n  return -1\ndef f(): c = con(); c.create_function('g', 1, g); c.execute('update t set x = g(x)')\nstart(f)"},
		// The end collects the cursor and the statement once the thread has ended.
		{name: "half a statement, collected", code: "import gc, host\nc = sqlite3.connect(P, isolation_level=None, check_same_thread=False, cached_statements=0)\nr = c.execute('select x from t'); r.fetchone()\n" +
			"def g(x):\n  while x == 10: started.set()\n  return -1\nc.create_function('g', 1, g)\n" +
			"class D:\n  def __del__(self, ended=host.threads_ended, gc=gc.collect, c=c):\n    ended()\n    for _ in range(3): gc()\nd = D()\nstart(lambda: c.execute('update t set x = g(x)'))"},
		// The program is over: the end of a statement calls no method of an aggregate.
		{name: "aggregate", code: "class A:\n  def step(self, x):\n    started.set()\n    while True: pass\n  def finalize(self, sleep=time.sleep): sleep(1000)\n" +
			"def f(): c = con(); c.create_aggregate('a', 1, A); write(c); c.execute('select a(x) from t')\nstart(f)"},
		// No thread that is left has used SQLite.
		{name: "opened by a thread that has gone", code: "import gc\nl = []\ndef g(): c = con(); write(c); l.append(c)\n" +
			"t = threading.Thread(target=g); t.start(); t.join(); del t; gc.collect()\ndef f(): c = l.pop(); sleep()\nstart(f)"},
		// Each of two threads is in a function of its own connection and waits for the
		// connection of the other one.
		{name: "two connections that wait for each other", code: "both = threading.Barrier(2); uses = threading.Semaphore(0)\n" +
			"def f(mine, other):\n  mine.create_function('f', 0, lambda: (both.wait(), started.set(), uses.release(), other.execute('select 1')) and 1)\n  mine.execute('select f()').fetchall()\n" +
			"a = con(); b = con(); write(a); start(lambda: f(a, b)); start(lambda: f(b, a)); uses.acquire(); uses.acquire()"},
		// A finalizer of the program uses such a connection at the end.
		{name: "finalizer and statement", code: finalizer + "def f(): write(c); endless(c)\nstart(f)"},
		{name: "finalizer and function", code: finalizer + "def f(): c.create_function('f', 0, sleep); write(c); c.execute('select f()')\nstart(f)"},
		// Connections with a transaction and a cursor that has rows, closed all the time.
		{name: "close with rows", code: "def f():\n  while True:\n    c = con(); write(c); r = c.execute('select x from t'); r.fetchone(); c.close(); started.set()\nstart(f)", rounds: 20},
		// A cursor and a Blob go on with the database that the connection had before.
		{name: "cursor after a second __init__", code: "c = con(); write(c); r = c.execute('select x from t'); r.fetchone(); c.__init__(':memory:'); assert r.fetchone(); started.set()"},
		{name: "blob after a second __init__", code: "c = con(); c.execute('update t set x = zeroblob(100) where rowid = 1'); write(c); b = c.blobopen('t', 'x', 1); c.__init__(':memory:'); assert len(b.read()) == 100; started.set()"},
		// A virtual table has statements of its own.
		{name: "virtual table", code: "def f(): c = con(); write(c); r = virtual(c); sleep()\nstart(f)", rounds: 5},
		{name: "virtual table after a second __init__", code: "c = con(); write(c); r = virtual(c); c.__init__(':memory:'); assert r.fetchone(); started.set()", rounds: 5},
		{name: "rtree with rows", code: "def f(): c = con(); tree(c); r = c.execute('select * from v where a > 3'); r.fetchone(); sleep()\nstart(f)", rounds: 5},
		{name: "rtree", code: "def f(): c = con(); tree(c); sleep()\nstart(f)", rounds: 5},
		{name: "rtree after a rollback", code: "def f(): c = con(); tree(c); c.execute('rollback'); r = c.execute('select x from t'); r.fetchone(); write(con()); sleep()\nstart(f)", rounds: 5},
		{name: "virtual table whose content calls a function", code: "def f():\n  c = con(); c.create_function('g', 1, sleep); write(c); c.execute('create view w as select rowid as id, g(x) as a from t')\n" +
			"  c.execute(\"create virtual table v using fts5(a, content='w', content_rowid='id')\"); c.execute(\"insert into v(rowid, a) values (1, 'a b')\"); c.execute(\"select a from v where v match 'a'\").fetchall()\nstart(f)", rounds: 5},
		{name: "authorizer", code: "def f(): c = con(); write(c); compiles(c, 1, 'insert into t select x from t')\nstart(f)", rounds: 5},
		{name: "authorizer of a virtual table", code: "def f(): c = con(); tree(c); compiles(c, 2, 'select a, (select max(x) from t) from v where a > 3')\nstart(f)", rounds: 5},
		{name: "table-valued function", code: "def f(): c = con(); write(c); c.execute('create table u(a, b, c)'); r = c.execute('select * from pragma_table_info(?)', ('u',)); r.fetchone(); sleep()\nstart(f)", rounds: 5},
		// The close of a connection waits for the cache that it shares with one that is
		// in a function.
		{name: "close of a shared cache", code: "def shared(): return sqlite3.connect('file:' + P + '?cache=shared', uri=True, isolation_level=None, check_same_thread=False)\n" +
			"c = con(); c.execute('create table u(x)'); c.execute('insert into u values (1)'); c.close()\n" +
			"a = shared(); b = shared(); b.create_function('f', 1, sleep); write(a)\n" +
			"start(lambda: b.execute('select f(x) from u').fetchall()); started.wait(); also(a.close)", noSandbox: true},
	} {
		for i := range 2 * max(c.rounds, 1) {
			sandboxed := i%2 == 1
			if sandboxed && c.noSandbox {
				continue
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "db")
			code := "P = " + pyStr(path) + prelude
			threads := interpreterThreads()
			// threads_ended is for the finalizers: it waits until the threads of the
			// interpreter have ended.
			host := NewModule("host", Members{"threads_ended": Func("threads_ended", func(th *Thread, args Args) (Object, error) {
				th.Detach(func() {
					if !comesTrue(func() bool { return threadsLeft(threads) == "" }) {
						t.Errorf("%s: a thread does not end", c.name)
					}
				})
				return None, nil
			})})
			it := startTestInterpreter(t, func(o *Options) {
				if noSandbox(o); sandboxed {
					o.Sandbox = &Sandbox{Write: []string{dir}}
				}
				o.Modules = []*Module{host}
			})
			// Often the threads are in their waits when the end comes, and sometimes
			// right before them.
			end := fmt.Sprintf("\nstarted.wait(); time.sleep(%g)", max(0, 0.015*rand.Float64()-0.005))
			if err := mustExec(t, it, code+"c = con(); c.execute('create table t(x)'); c.executemany('insert into t values (?)', [(i,) for i in range(50)]); c.close(); del c\n"+c.code+end); err != nil {
				t.Fatalf("%s: %v\n%s", c.name, err, it.stderr.String())
			}
			if sandboxed {
				ctx, cancel := context.WithCancel(context.Background()) // it does not end before
				mustReturn(t, c.name+": CloseContext", func() {
					if err := it.CloseContext(ctx); err != nil {
						t.Errorf("%s: CloseContext: %v", c.name, err)
					}
				})
				cancel()
			} else {
				mustReturn(t, c.name+": Close", func() {
					if err := it.Close(); err != nil {
						t.Errorf("%s: Close: %v", c.name, err)
					}
				})
			}
			// On a busy machine the threads that the end has woken can take a moment.
			check := "c = con(':memory:'); virtual(c); c.close()\n" +
				"c = sqlite3.connect(P, timeout=60, isolation_level=None); c.execute('begin immediate')\n" +
				"n = c.execute('select count(*) from t where x = -1').fetchone()[0]; c.execute('commit'); c.close()\n"
			if !c.commits {
				check += "assert n == 0, n"
			}
			if err := mustExec(t, other, code+check); err != nil {
				t.Errorf("%s, in a sandbox %v: the file after Close: %v", c.name, sandboxed, err)
			}
			if _, err := os.Stat(path + "-journal"); err == nil {
				t.Errorf("%s, in a sandbox %v: the journal is left", c.name, sandboxed)
			}
		}
	}
}

// mustExec runs code with a context that is never done, so that nothing but the end
// of the interpreter interrupts a wait, and returns its error.
func mustExec(t *testing.T, it *testInterpreter, code string) (err error) {
	t.Helper()
	mustReturn(t, "Exec", func() { err = it.Exec(context.Background(), code) })
	return err
}

// TestCloseContextSQLiteWaitEnds ends interpreters whose exit function or finalizer
// uses, or closes, a connection while a daemon thread is in a function that a
// statement of it calls, which has the connection. CloseContext returns once its
// context has ended, in the wait or right before it, and the file is free then.
func TestCloseContextSQLiteWaitEnds(t *testing.T) {
	const prelude = `
import sqlite3, threading, time, atexit, host
started = threading.Event()
def con(): return sqlite3.connect(P, isolation_level=None, check_same_thread=False)
def sleep(): started.set(); time.sleep(1000)
c = con(); c.execute('create table t(x)'); c.execute('insert into t values (zeroblob(10))')
c.create_function('f', 0, sleep)
def enter():
    threading.Thread(target=lambda: c.execute('insert into t values (f())'), daemon=True).start(); started.wait()
def last(): atexit.register(host.end) # the exit function that runs first
`
	other := startTestInterpreter(t, noSandbox)
	defer mustReturn(t, "Close", func() { other.Close() })
	for _, test := range []struct{ name, code string }{
		{"uses", "atexit.register(lambda: c.execute('select count(*) from t').fetchall()); enter(); last()"},
		{"catches", "def f():\n  try: c.execute('select 1')\n  except BaseException: c.execute('select 2')\natexit.register(f); enter(); last()"},
		{"fetches", "r = c.execute('select a.x from t a, t b'); atexit.register(r.fetchall); enter(); last()"},
		{"commits", "c.isolation_level = ''\natexit.register(c.commit); enter(); last()"},
		{"closes", "atexit.register(c.close); enter(); last()"},
		{"closes with rows", "r = c.execute('select x from t'); r.fetchone(); b = c.blobopen('t', 'x', 1)\natexit.register(c.close); enter(); last()"},
		// The wait of a finalizer ends without an interrupt, as the threads go on no more:
		// with the connection, whose statement can fail then, as that of the thread was ended.
		{"finalizer", "class D:\n  def __del__(self, c=c, end=host.end):\n    end()\n    try: c.execute('select 1').fetchall(); c.close()\n    finally:\n      while True: pass\nd = D(); enter()"},
		{"backup", "d = sqlite3.connect(':memory:'); atexit.register(lambda: c.backup(d)); enter(); last()"},
		{"backup in steps", "c.execute('update t set x = zeroblob(100000)'); d = sqlite3.connect(P + '2')\n" +
			"atexit.register(lambda: c.backup(d, pages=1, progress=lambda *args: started.is_set() or (enter(), host.end())))"},
	} {
		for _, pause := range []time.Duration{0, time.Millisecond, 20 * time.Millisecond} {
			path := filepath.Join(t.TempDir(), "db")
			code := "P = " + pyStr(path) + prelude
			ctx := newEndableContext()
			host, _ := endingModule(ctx, pause)
			it := startTestInterpreter(t, func(o *Options) {
				noSandbox(o)
				o.CancelGrace, o.Modules = 50*time.Millisecond, []*Module{host}
			})
			if err := mustExec(t, it, code+test.code); err != nil {
				t.Fatalf("%s: %v\n%s", test.name, err, it.stderr.String())
			}
			mustReturn(t, test.name+": CloseContext", func() {
				if err := it.CloseContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("%s, end after %v: CloseContext: %v", test.name, pause, err)
				}
			})
			if err := mustExec(t, other, "import sqlite3\nc = sqlite3.connect("+pyStr(path)+", timeout=60, isolation_level=None); c.execute('begin immediate')\n"+
				"n = c.execute('select count(*) from t').fetchone()[0]; c.execute('commit'); c.close(); assert n == 1, n\n"+
				"c = sqlite3.connect("+pyStr(path+"2")+", timeout=60, isolation_level=None); c.execute('begin exclusive'); c.close()"); err != nil {
				t.Errorf("%s, end after %v: the file after CloseContext: %v", test.name, pause, err)
			}
		}
	}
}
