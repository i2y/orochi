//go:build darwin || linux

package orochi

import (
	"context"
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
started = threading.Event()
def con(): return sqlite3.connect(P, isolation_level=None, check_same_thread=False)
def start(f): threading.Thread(target=f, daemon=True).start()
def write(c): c.execute('begin immediate'); c.execute('insert into t values (-1)')
def sleep(*args): started.set(); time.sleep(1000)
ENDLESS = 'with recursive n(i) as (select 1 union all select i + 1 from n) select count(*) from n'
`
	const finalizer = "c = con()\nclass D:\n  def __del__(self, c=c): c.execute('select 1').fetchall()\nd = D()\n"
	const end = "\nstarted.wait(); time.sleep(0.01)"
	other := startTestInterpreter(t, noSandbox)
	defer closeSoon(t, other)
	for _, c := range []struct {
		name, code string
		commits    bool // the threads commit rows of -1
	}{
		{name: "statement", code: "def f(): c = con(); write(c); started.set(); c.execute(ENDLESS)\nstart(f)"},
		{name: "nothing", code: "def f(): c = con(); write(c); sleep()\nstart(f)"},
		{name: "rows", code: "def f(): c = con(); r = c.execute('select a.x from t a, t b, t c'); r.fetchone(); sleep()\nstart(f)"},
		{name: "function", code: "def f(): c = con(); c.create_function('f', 0, sleep); write(c); c.execute('select f()')\nstart(f)"},
		{name: "two threads", code: "c = con()\ndef f(): c.create_function('f', 0, sleep); write(c); c.execute('select f()')\nstart(f); started.wait(); start(lambda: c.execute('select 1').fetchall())"},
		{name: "lock", code: "a = con(); write(a)\ndef f(): c = sqlite3.connect(P, isolation_level=None, timeout=1000); started.set(); c.execute('begin immediate')\nstart(f)"},
		{name: "backup", code: "a = con()\ndef f(): b = sqlite3.connect(P + '2'); a.backup(b, pages=1, progress=sleep)\nstart(f)"},
		{name: "backup waits", code: "a = con(); b = con(); b.execute('begin exclusive')\ndef f(): c = sqlite3.connect(P + '2'); started.set(); a.backup(c, sleep=1000)\nstart(f)"},
		{name: "blob", code: "def f():\n  c = con(); c.execute('update t set x = zeroblob(100) where rowid = 1'); write(c); b = c.blobopen('t', 'x', 1); b.write(b'abc'); del c; sleep()\nstart(f)"},
		{name: "wal", code: "def f(): c = con(); c.execute('pragma journal_mode = wal'); write(c); sleep()\nstart(f)"},
		{name: "many connections", code: "def f():\n  while True: c = con(); write(c); c.execute('commit'); started.set(); c.close()\nfor _ in range(4): start(f)", commits: true},
		// The end finalizes a cursor of a connection that a thread is in a call with,
		// has ended in, or waits for.
		{name: "one connection", code: "c = con()\ndef f():\n  started.set()\n  while True: c.execute('insert into t values (-1)'); c.execute('select count(*) from t').fetchall()\nfor _ in range(8): start(f)", commits: true},
		{name: "cursor and statement", code: "c = con(); r = c.execute('select x from t'); r.fetchone()\ndef f(): write(c); started.set(); c.execute(ENDLESS)\nstart(f)"},
		{name: "cursor and function", code: "c = con(); r = c.execute('select x from t'); r.fetchone()\ndef f(): c.create_function('f', 0, sleep); write(c); c.execute('select f()')\nstart(f)"},
		// A finalizer of the program uses such a connection at the end.
		{name: "finalizer and statement", code: finalizer + "def f(): write(c); started.set(); c.execute(ENDLESS)\nstart(f)"},
		{name: "finalizer and function", code: finalizer + "def f(): c.create_function('f', 0, sleep); write(c); c.execute('select f()')\nstart(f)"},
	} {
		for _, sandboxed := range []bool{false, true} {
			dir := t.TempDir()
			path := filepath.Join(dir, "db")
			code := "P = " + pyStr(path) + prelude
			it := startTestInterpreter(t, func(o *Options) {
				if noSandbox(o); sandboxed {
					o.Sandbox = &Sandbox{Write: []string{dir}}
				}
			})
			if err := execSoon(t, it, code+"c = con(); c.execute('create table t(x)'); c.executemany('insert into t values (?)', [(i,) for i in range(50)]); c.close(); del c\n"+c.code+end); err != nil {
				t.Fatalf("%s: %v\n%s", c.name, err, it.stderr.String())
			}
			if sandboxed {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				if err := it.CloseContext(ctx); err != nil {
					t.Errorf("%s: CloseContext: %v", c.name, err)
				}
				cancel()
			} else {
				closeSoon(t, it)
			}
			// On a busy machine the threads that the end has woken can take a moment.
			check := "c = sqlite3.connect(P, timeout=20, isolation_level=None); c.execute('begin immediate')\n" +
				"n = c.execute('select count(*) from t where x = -1').fetchone()[0]; c.execute('commit'); c.close()\n"
			if !c.commits {
				check += "assert n == 0, n"
			}
			if err := execSoon(t, other, code+check); err != nil {
				t.Errorf("%s, in a sandbox %v: the file after Close: %v", c.name, sandboxed, err)
			}
			if _, err := os.Stat(path + "-journal"); err == nil {
				t.Errorf("%s, in a sandbox %v: the journal is left", c.name, sandboxed)
			}
		}
	}
}

// TestCloseContextSQLiteWaitEnds ends interpreters whose exit function or finalizer
// uses, or closes, a connection while a daemon thread is in a function that a
// statement of it calls, which has the connection. CloseContext returns once its
// time is over, and the file is free then.
func TestCloseContextSQLiteWaitEnds(t *testing.T) {
	const prelude = `
import sqlite3, threading, time, atexit
started = threading.Event()
def con(): return sqlite3.connect(P, isolation_level=None, check_same_thread=False)
def sleep(): started.set(); time.sleep(1000)
c = con(); c.execute('create table t(x)'); c.execute('insert into t values (zeroblob(10))')
c.create_function('f', 0, sleep)
def enter():
    threading.Thread(target=lambda: c.execute('insert into t values (f())'), daemon=True).start(); started.wait()
`
	other := startTestInterpreter(t, noSandbox)
	defer closeSoon(t, other)
	for _, test := range []struct{ name, code string }{
		{"uses", "atexit.register(lambda: c.execute('select count(*) from t').fetchall()); enter()"},
		{"catches", "def f():\n  try: c.execute('select 1')\n  except BaseException: c.execute('select 2')\natexit.register(f); enter()"},
		{"fetches", "r = c.execute('select a.x from t a, t b'); atexit.register(r.fetchall); enter()"},
		{"commits", "c.isolation_level = ''\natexit.register(c.commit); enter()"},
		{"closes", "atexit.register(c.close); enter()"},
		{"closes with rows", "r = c.execute('select x from t'); r.fetchone(); b = c.blobopen('t', 'x', 1)\natexit.register(c.close); enter()"},
		{"finalizer", "class D:\n  def __del__(self, c=c): c.execute('select 1').fetchall(); c.close()\nd = D(); enter()"},
		{"backup", "d = sqlite3.connect(':memory:'); atexit.register(lambda: c.backup(d)); enter()"},
	} {
		path := filepath.Join(t.TempDir(), "db")
		code := "P = " + pyStr(path) + prelude
		const limit, grace = 200 * time.Millisecond, 300 * time.Millisecond
		it := startTestInterpreter(t, func(o *Options) { noSandbox(o); o.CancelGrace = grace })
		if err := execSoon(t, it, code+test.code); err != nil {
			t.Fatalf("%s: %v\n%s", test.name, err, it.stderr.String())
		}
		done, start := make(chan error, 1), time.Now()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			done <- it.CloseContext(ctx)
		}()
		select {
		case <-done:
			if took := time.Since(start); took > limit+grace+3*time.Second {
				t.Errorf("%s: CloseContext returned after %v", test.name, took)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: CloseContext does not return", test.name)
		}
		if err := execSoon(t, other, "import sqlite3\nc = sqlite3.connect("+pyStr(path)+", timeout=20, isolation_level=None); c.execute('begin immediate')\n"+
			"n = c.execute('select count(*) from t').fetchone()[0]; c.execute('commit'); c.close(); assert n == 1, n"); err != nil {
			t.Errorf("%s: the file after CloseContext: %v", test.name, err)
		}
	}
}
