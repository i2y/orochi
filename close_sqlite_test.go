//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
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
	// uses calls a function in a statement, which locks the cache that S shares.
	const shares = "S = 'file:' + P + '?cache=shared'\ndef shared(): return sqlite3.connect(S, uri=True, isolation_level=None, check_same_thread=False)\n" +
		"c = con(); c.execute('create table u(x)'); c.execute('insert into u values (1)'); c.close()\n" +
		"b = shared(); b.create_function('f', 1, sleep)\ndef uses(): start(lambda: b.execute('select f(x) from u').fetchall()); started.wait()\n"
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
		// The end interrupts a statement that goes on, and not only when it is over.
		{name: "finalizer that waits for the end of a statement", code: "import host\nclass D:\n  def __del__(self, ended=host.threads_ended): ended()\nd = D()\n" +
			"def f(): c = con(); write(c); endless(c)\nstart(f)"},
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
		// SQLite has compiled statements for a table that it does not know yet.
		{name: "authorizer of a new virtual table", code: "def f(): c = con(); write(c); compiles(c, 1, 'create virtual table v using fts5(a)')\nstart(f)", rounds: 5},
		{name: "authorizer of a virtual table", code: "def f(): c = con(); tree(c); compiles(c, 2, 'select a, (select max(x) from t) from v where a > 3')\nstart(f)", rounds: 5},
		{name: "authorizer, and a window function with rows", code: "class W:\n  def step(self, x): pass\n  inverse = step\n  def value(self): return 1\n  finalize = value\n" +
			"def f():\n  c = con(); c.create_window_function('w', 1, W); write(c); r = c.execute('select w(x) over (order by x rows 3 preceding) from t'); r.fetchone()\n" +
			"  compiles(c, 1, 'select x from t')\nstart(f)", rounds: 5},
		{name: "table-valued function", code: "def f(): c = con(); write(c); c.execute('create table u(a, b, c)'); r = c.execute('select * from pragma_table_info(?)', ('u',)); r.fetchone(); sleep()\nstart(f)", rounds: 5},
		// The close of a connection waits for the cache that it shares with one that is
		// in a function.
		{name: "close of a shared cache", code: shares + "a = shared(); write(a); uses(); also(a.close)", noSandbox: true},
		{name: "open of a shared cache", code: shares + "uses(); also(shared); also(shared)", noSandbox: true},
		// The finalizer waits for the second thread, which waits for the first.
		{name: "finalizer that opens a shared cache", code: shares + "class D:\n  def __del__(self, connect=sqlite3.connect, S=S): connect(S, uri=True)\nd = D(); uses(); also(shared)", noSandbox: true},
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
			host := threadsEndedModule(t, c.name, threads)
			it := startTestInterpreter(t, func(o *Options) {
				if noSandbox(o); sandboxed {
					o.Sandbox = &Sandbox{Write: []string{dir}}
				}
				o.Modules = []*Module{host}
			})
			// Often the threads are in their waits when the end comes, and sometimes
			// right before them.
			end := fmt.Sprintf("\nstarted.wait(); time.sleep(%g)", max(0, 0.015*rand.Float64()-0.005))
			if err := mustExec(t, it, code+"c = con(); c.execute('begin'); c.execute('create table t(x)'); c.executemany('insert into t values (?)', [(i,) for i in range(50)]); c.execute('commit'); c.close(); del c\n"+c.code+end); err != nil {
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
			if !comesTrue(func() bool { return !exists(path + "-journal") }) {
				t.Errorf("%s, in a sandbox %v: the journal is left", c.name, sandboxed)
			}
			if !comesTrue(func() bool { return descriptorsOf(path) == 0 }) {
				t.Errorf("%s, in a sandbox %v: the file stays open", c.name, sandboxed)
			}
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// TestCloseWithSandboxedThreadInSQLite closes interpreters whose thread is in a function
// of the host that a statement of SQLite calls, and lets the thread go on when the sandbox
// is released. The thread then rolls back its transaction as the sandbox allows it: the
// journal goes away, but no file outside, where the name of the directory leads now.
func TestCloseWithSandboxedThreadInSQLite(t *testing.T) {
	for _, c := range []struct {
		name    string
		others  bool // another sandbox is in use
		renamed bool // the directory of the database is another one then
		fault   bool // a fault has ended the interpreter
	}{
		{name: "alone"},
		{name: "beside another sandbox", others: true},
		{name: "in a renamed directory", renamed: true},
		{name: "in a renamed directory beside another sandbox", others: true, renamed: true},
		{name: "after a fault beside another sandbox", others: true, fault: true},
		{name: "after a fault in a renamed directory", renamed: true, fault: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			sandboxed := func(allowed Sandbox, modules ...*Module) *testInterpreter {
				return startTestInterpreter(t, func(o *Options) {
					noSandbox(o)
					o.Sandbox, o.Modules = &allowed, modules
				})
			}
			if c.others {
				other := sandboxed(Sandbox{})
				defer mustReturn(t, "Close", func() { other.Close() })
			}
			top, outside := t.TempDir(), t.TempDir()
			dir := filepath.Join(top, "dir")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path, foreign := filepath.Join(dir, "db"), filepath.Join(outside, "db-journal")
			if err := os.WriteFile(foreign, []byte("not SQLite's"), 0o600); err != nil {
				t.Fatal(err)
			}
			threads := interpreterThreads()
			called, goes := make(chan struct{}), make(chan struct{})
			it := sandboxed(Sandbox{Write: []string{top}}, NewModule("host", Members{"waits": Func("waits", func(th *Thread, args Args) (Object, error) {
				close(called)
				th.Detach(func() { <-goes })
				return None, nil
			})}))
			if err := mustExec(t, it, "import sqlite3, threading, host\n"+
				"def f():\n"+
				"  c = sqlite3.connect("+pyStr(path)+", isolation_level=None); c.execute('create table t(x)'); c.create_function('waits', 0, host.waits)\n"+
				"  c.execute('begin'); c.execute('insert into t values (1)'); c.execute('select waits()')\n"+
				"threading.Thread(target=f, daemon=True).start()\n"); err != nil {
				t.Fatalf("%v\n%s", err, it.stderr.String())
			}
			<-called
			if !exists(path + "-journal") {
				t.Fatal("no journal")
			}
			if c.fault {
				if err := it.Exec(context.Background(), "RW = "+pyStr(top)+faultPrelude+"cut()[0]"); !errors.Is(err, ErrInterpreterEnded) {
					t.Errorf("error %v, want ErrInterpreterEnded", err)
				}
			}
			mustReturn(t, "Close", func() {
				if err := it.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			})
			own := path
			if c.renamed {
				own = filepath.Join(top, "old", "db")
				if err := errors.Join(os.Rename(dir, filepath.Dir(own)), os.Symlink(outside, dir)); err != nil {
					t.Fatal(err)
				}
			}
			close(goes)
			if !comesTrue(func() bool { return threadsLeft(threads) == "" }) {
				t.Fatal("the thread does not end")
			}
			if descriptorsOf(own) != 0 {
				t.Error("the database is open")
			}
			if left := exists(own + "-journal"); left != c.renamed {
				t.Errorf("the journal is left: %v", left)
			}
			if !exists(foreign) {
				t.Error("a file outside the sandbox is gone")
			}
			if n := descriptorsOf(top); n != 0 {
				t.Errorf("the directory of the sandbox has %d descriptors", n)
			}
		})
	}
}

// threadsEndedModule returns the module host, for finalizers of the program name: its
// function threads_ended waits until the threads of the interpreter have ended. threads
// is what interpreterThreads returned before the interpreter started.
func threadsEndedModule(t *testing.T, name string, threads map[string]string) *Module {
	return NewModule("host", Members{"threads_ended": Func("threads_ended", func(th *Thread, args Args) (Object, error) {
		th.Detach(func() {
			if !comesTrue(func() bool { return threadsLeft(threads) == "" }) {
				t.Errorf("%s: a thread does not end", name)
			}
		})
		return None, nil
	})})
}

// TestCloseEndsKeyDerivations closes interpreters with a daemon thread that derives a
// key, which takes minutes. As a statement of SQLite, the derivation ends before the
// finalization is over, which would take turns with it on one processor.
func TestCloseEndsKeyDerivations(t *testing.T) {
	for _, c := range []struct{ function, code string }{
		{"pbkdf2Key", "pbkdf2_hmac('sha512', b'', b'', 2**31 - 1, 1 << 20)"},
		{"scryptROMixBuf", "scrypt(b'', salt=b'', n=1 << 14, r=8, p=1 << 14, maxmem=2**26)"},
	} {
		threads := interpreterThreads()
		it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{threadsEndedModule(t, c.function, threads)} })
		if err := mustExec(t, it, "import hashlib, host, threading\nclass D:\n  def __del__(self, ended=host.threads_ended): ended()\n"+
			"d = D(); threading.Thread(target=lambda: hashlib."+c.code+", daemon=True).start()"); err != nil {
			t.Fatal(err)
		}
		if !comesTrue(func() bool { return strings.Contains(goroutineStacks(), "vm."+c.function+"(") }) {
			t.Errorf("%s does not run", c.function)
		}
		mustReturn(t, c.function+": Close", func() {
			if err := it.Close(); err != nil {
				t.Errorf("%s: Close: %v", c.function, err)
			}
		})
	}
}

// descriptorsOf returns how many descriptors of the process are open on the file path.
func descriptorsOf(path string) (n int) {
	var file, open syscall.Stat_t
	if syscall.Stat(path, &file) != nil {
		return -1
	}
	entries, _ := os.ReadDir("/dev/fd")
	for _, entry := range entries {
		fd, err := strconv.Atoi(entry.Name())
		if err == nil && syscall.Fstat(fd, &open) == nil && open.Dev == file.Dev && open.Ino == file.Ino {
			n++
		}
	}
	return n
}

// TestFinalizerSQLiteLeftInCall ends daemon threads in each of the calls that SQLite
// makes of an authorizer, of a progress handler and of a function in the middle of its
// work, and uses the connection afterwards, in a finalizer. SQLite has changed for a
// while then what the rest of its work would have put back: so the connection runs no
// statement any more, and what the thread had not committed is rolled back.
func TestFinalizerSQLiteLeftInCall(t *testing.T) {
	const prelude = `
import gc, sqlite3, threading, time, host
def con(): return sqlite3.connect(P, isolation_level=None, check_same_thread=False)
c = con(); c.execute('begin'); c.execute('create table t(a, b)'); c.execute('create index i on t(b)'); c.executemany('insert into t values (?, ?)', [(i, -i) for i in range(5)]); c.execute('commit'); c.close()
class W:
  def step(self, x): pass
  inverse = step
  def value(self): return 1
  finalize = value
c = con(); c.execute('select 2').fetchall(); c.create_window_function('w', 1, W)
rows = [] if Q == 'vacuum' else [c.execute('select w(x) over (order by x rows 1 preceding) from (select 1 as x union select 2 union select 3)')]
[r.fetchone() for r in rows]
stops, over, calls = threading.Event(), [], []
def stop(*args): # its Nth call does not return
  calls.append(args)
  if len(calls) == N: stops.set(); time.sleep(1000)
  return 0
def f():
  try: c.execute(Q).fetchall()
  finally: over.append(1); stops.set()
class D:
  def __del__(self, c=c, Error=sqlite3.OperationalError, ran=host.ran, rows=rows, collect=gc.collect, close=N % 3 == 0):
    for sql in 'select 1', 'select 2', 'select a from t', 'select b, nosuch(1) from t order by nosuch', 'create table n(x)', "attach ':memory:' as n", 'commit':
      try: c.execute(sql).fetchall()
      except Error as e: str(e) == 'interrupted' or ran(sql + ': ' + str(e))
      else: ran(sql)
    if close: rows.clear(); collect(); c.close()
`
	const (
		authorizer = "c.set_authorizer(stop)"
		progress   = "c.set_progress_handler(stop, 1)"
		loaded     = "c.execute('select 1 from t').fetchall(); " // the schema is loaded before
		begin      = "c.execute('begin'); "
	)
	other := startTestInterpreter(t, noSandbox)
	defer mustReturn(t, "Close", func() { other.Close() })
	for _, test := range []struct{ name, setup, sql string }{
		{"schema", begin + progress, "select a from t"},
		{"compilation", loaded + authorizer, "select a from t where a > 1 union select b from t where a > 2 order by 1"},
		{"compilation with a progress handler", loaded + progress, "select a from t where a > 1 union select b from t where a > 2 order by 1"},
		{"returning", begin + authorizer, "insert into t values (-1, -1) returning b"},
		{"alter table", begin + authorizer, "alter table t rename a to z"},
		{"alter table with a progress handler", begin + progress, "alter table t rename to z"},
		{"virtual table", begin + authorizer, "create virtual table v using fts5(a)"},
		{"virtual table with a progress handler", begin + progress, "create virtual table v using rtree(a, b, c)"},
		{"commit of a virtual table", begin + "c.execute('create virtual table v using fts5(a)'); c.execute('insert into v values (1)'); " + authorizer, "commit"},
		{"vacuum", progress, "vacuum"},
		{"check", begin + progress, "pragma integrity_check"},
		{"function", begin + "c.create_function('f', 1, stop)", "update t set a = f(b)"},
		{"collation", begin + "c.create_collation('f', stop)", "create index j on t(cast(a as text) collate f)"},
	} {
		dir := t.TempDir()
		over := false // the statement ends before its call number n
		for n := 1; ; n += 1 + n/3 {
			path := filepath.Join(dir, fmt.Sprintf("db%d", n))
			host := NewModule("host", Members{
				"over": Func("over", func(*Thread, Args) (Object, error) {
					over = true
					return None, nil
				}),
				"ran": Func("ran", func(_ *Thread, args Args) (Object, error) {
					var sql string
					err := args.Unpack("ran", &sql)
					t.Errorf("%s, call %d: the finalizer runs %q", test.name, n, sql)
					return None, err
				}),
			})
			it := startTestInterpreter(t, func(o *Options) {
				if noSandbox(o); n%2 == 0 {
					o.Sandbox = &Sandbox{Write: []string{dir}}
				}
				o.Modules = []*Module{host}
			})
			code := fmt.Sprintf("P = %s; N = %d; Q = %s", pyStr(path), n, pyStr(test.sql)) + prelude + test.setup +
				"\nthreading.Thread(target=f, daemon=True).start(); stops.wait()\nif over: host.over()\nelse: d = D()"
			if err := mustExec(t, it, code); err != nil {
				t.Fatalf("%s, call %d: %v\n%s", test.name, n, err, it.stderr.String())
			}
			mustReturn(t, test.name+": Close", func() {
				if err := it.Close(); err != nil {
					t.Errorf("%s, call %d: Close: %v", test.name, n, err)
				}
			})
			if s := it.stderr.String(); s != "" {
				t.Errorf("%s, call %d: %s", test.name, n, s)
			}
			if over {
				if n == 1 {
					t.Errorf("%s: SQLite calls nothing", test.name)
				}
				break
			}
			if err := mustExec(t, other, "import sqlite3\nc = sqlite3.connect("+pyStr(path)+", isolation_level=None); c.execute('begin immediate')\n"+
				"r = c.execute('select a, b from t').fetchall(), c.execute('select name from sqlite_master').fetchall(), c.execute('pragma integrity_check').fetchall(); c.close()\n"+
				"assert r == ([(i, -i) for i in range(5)], [('t',), ('i',)], [('ok',)]), r\n"+
				"try: sqlite3.connect(':memory:').execute('select x')\nexcept sqlite3.Error as e: assert str(e) == 'no such column: x', e"); err != nil {
				t.Errorf("%s, call %d: the file after Close: %v", test.name, n, err)
			}
		}
	}
}

// TestFinalizerSQLiteConnection uses a connection in a finalizer at the end of the
// interpreter, which ends a daemon thread that uses it, or does not. The connection of
// a thread that was in a function that SQLite called does nothing more.
func TestFinalizerSQLiteConnection(t *testing.T) {
	const program = `
import sqlite3, threading, time, host
def con():
  m = sqlite3.connect(':memory:', isolation_level=None, check_same_thread=False)
  m.execute('create table t(x)'); m.execute('insert into t values (zeroblob(10))'); return m
c = con(); c.execute('select 2').fetchall(); r = c.execute('select x from t union all select 1'); r.fetchone(); b = c.blobopen('t', 'x', 1)
started = threading.Event(); m = con()
def sleep(): started.set(); time.sleep(1000)
c.create_function('sleep', 0, sleep); c.create_function('ready', 0, started.set); m.create_function('close', 0, m.close)
def put(b): b[0:4:2] = b'ab'
class D:
  def __del__(self, c=c, r=r, b=b, m=m, data=m.serialize(), put=put, result=host.result):
    for name, f in {
        'read': lambda: b.read(3), 'write': lambda: b.write(b'x'), 'index': lambda: b[1], 'slice': lambda: put(b), 'close of the Blob': b.close, 'row': r.fetchone, 'close of the cursor': r.close,
        'statement': lambda: c.execute('select 3').fetchall(), 'statement again': lambda: c.execute('select 2').fetchall(), 'executemany': lambda: c.executemany('insert into t values (?)', [(1,), (2,)]),
        'script': lambda: c.executescript('select 1'), 'blobopen': lambda: c.blobopen('t', 'x', 1).close(), 'serialize': c.serialize,
        'backup': lambda: c.backup(m), 'backup in steps': lambda: c.backup(m, pages=1), 'backup to it': lambda: m.backup(c), 'backup to it in steps': lambda: m.backup(c, pages=1),
        'deserialize': lambda: c.deserialize(data), 'changes': lambda: c.total_changes, 'closed in a call': lambda: m.executemany('insert into t values (close())', [(), ()]), 'close': c.close}.items():
      try: f()
      except Exception as e: result(name, type(e).__name__ + ': ' + str(e))
      else: result(name, 'done')
`
	for _, test := range []struct {
		name, use   string
		interrupted []string // what is; everything else is done
	}{
		{"nothing", "(started.set(), time.sleep(1000))", nil},
		// A backup in steps would have to wait for the thread to come back.
		{"a statement", "c.execute('with recursive n(i) as (select 1 union all select i + 1 from n) select count(*) from n where i <> 1000 or ready()')", []string{"backup to it in steps"}},
		{"a function", "c.execute('select sleep()')", []string{"read", "write", "index", "slice", "row", "statement", "statement again", "executemany", "script", "blobopen", "serialize",
			"backup", "backup in steps", "backup to it", "backup to it in steps", "deserialize"}},
	} {
		for _, sandboxed := range []bool{false, true} {
			var results []string
			it := startTestInterpreter(t, func(o *Options) {
				if noSandbox(o); sandboxed {
					o.Sandbox = &Sandbox{}
				}
				o.Modules = []*Module{NewModule("host", Members{"result": Func("result", func(_ *Thread, args Args) (Object, error) {
					var name, result string
					err := args.Unpack("result", &name, &result)
					results = append(results, name+" "+result)
					want := "done"
					if slices.Contains(test.interrupted, name) {
						want = "OperationalError: interrupted"
					} else if sandboxed && name == "deserialize" {
						want = "PermissionError: [Errno 13] Permission denied by the sandbox: 'x'"
					}
					if result != want {
						t.Errorf("%s, in a sandbox %v: %s: got %s, want %s", test.name, sandboxed, name, result, want)
					}
					return None, err
				})})}
			})
			if err := mustExec(t, it, program+"threading.Thread(target=lambda *uses: "+test.use+", args=(c, r, b, m), daemon=True).start(); started.wait(); d = D()"); err != nil {
				t.Fatalf("%s: %v\n%s", test.name, err, it.stderr.String())
			}
			mustReturn(t, test.name+": Close", func() {
				if err := it.Close(); err != nil {
					t.Errorf("%s: Close: %v", test.name, err)
				}
			})
			if s := it.stderr.String(); s != "" || len(results) != 21 {
				t.Errorf("%s, in a sandbox %v: %d results, %s", test.name, sandboxed, len(results), s)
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
