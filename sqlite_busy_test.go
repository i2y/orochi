package orochi

import (
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/stdlib"
)

// TestSQLiteWaitEnds runs each method of sqlite3 in a loop while another thread is
// in a function that a statement of the same connection calls, which has the
// connection until it returns. The thread is there before the loop begins, or comes
// at some moment of it. The wait for it ends with the time limit, it is not
// disturbed, and the connection works afterwards.
func TestSQLiteWaitEnds(t *testing.T) {
	const prelude = `
import sqlite3, threading, time
def new(**kw):
    c = sqlite3.connect(':memory:', check_same_thread=False, **kw)
    c.executescript("create table t(x); create table u(x unique); insert into u values (1); create table b(x blob); insert into b values (zeroblob(100))")
    c.executemany('insert into t values (?)', [(i,) for i in range(20)]); c.commit()
    return c
c = new(); d = new(); n = 0
def enter(c, wait):
    global thread, release, entered, got
    release, entered, got = threading.Event(), threading.Event(), []
    def f(release=release, entered=entered): entered.set(); release.wait(30); return 1
    c.create_function('f', 0, f); cursor = c.cursor()
    def run(got=got):
        time.sleep(wait)
        try: got.append([tuple(r) for r in cursor.execute('select f()')])
        except BaseException as e: got.append(e)
    thread = threading.Thread(target=run, daemon=True); thread.start()
    if not wait: entered.wait()
class A:
    def step(self, x): pass
    inverse = step
    def finalize(self): return 1
    value = finalize
`
	const release = "was = entered.is_set(); release.set(); thread.join(20)\n"
	const after = `
assert got == [[(1,)]], got
assert c.execute('select 1').fetchall() == [(1,)]
c.rollback(); c.execute('insert into t values (1)'); c.commit()
other = [] # the connection is free for another thread too
thread = threading.Thread(target=lambda: other.append(c.execute('select 1').fetchone()), daemon=True); thread.start(); thread.join(10)
assert other, 'the connection is in use'; was`
	for _, test := range []struct {
		name, prepare, code string
		after               string // before the connection is used again
		once                bool   // the thread is there before
	}{
		{name: "execute", code: "c.execute('select 1')"},
		{name: "execute with rows", code: "c.execute('select x from t').fetchall()"},
		{name: "execute new SQL", code: "n += 1; c.execute('select %d' % n)"},
		{name: "execute a cursor again", prepare: "r = c.cursor()", code: "r.execute('select x from t'); r.fetchone()"},
		{name: "execute two statements", code: "c.execute('select 1; select 2')"},
		{name: "execute an error", code: "c.execute('insert into u values (1)')"},
		{name: "execute bad SQL", code: "c.execute('select nothing')"},
		{name: "insert", code: "c.execute('insert into t values (?)', (1,)); c.rollback()"},
		{name: "insert returning", code: "c.execute('insert into t values (?) returning x', (1,)).fetchall(); c.rollback()"},
		{name: "insert in autocommit mode", prepare: "c.isolation_level = None", code: "c.execute('insert into t values (1) returning x'); c.execute('delete from t where x = 1')"},
		{name: "named parameters", code: "c.execute('select :a, :b', {'a': 1, 'b': 'x'}).fetchone()"},
		{name: "executemany", code: "c.executemany('insert into t values (?)', [(1,), (2.5,), ('a',), (b'b',), (None,), (1 << 70,)])"},
		{name: "executescript", prepare: "r = c.cursor()", code: "r.executescript('begin; insert into t values (1); rollback; select 1')"},
		{name: "fetchone", code: "r = c.execute('select a.x from t a, t b'); [r.fetchone() for _ in range(300)]"},
		{name: "fetchmany", code: "r = c.execute('select a.x from t a, t b'); r.fetchmany(300)"},
		{name: "iteration", code: "for row in c.execute('select a.x, b.x from t a, t b'): pass"},
		{name: "text_factory", prepare: "c.text_factory = lambda b: b.decode()", code: "c.execute(\"select 'a', 1.5, x'00', null, 'b' from t\").fetchall()"},
		{name: "converters", prepare: "c = new(detect_types=sqlite3.PARSE_COLNAMES | sqlite3.PARSE_DECLTYPES); sqlite3.register_converter('T', bytes)",
			code: "c.execute('select x as \"x [T]\", 1 from t').fetchall()"},
		{name: "row factory", prepare: "c.row_factory = sqlite3.Row", code: "[tuple(r) for r in c.execute('select x from t')]", after: "c.row_factory = None"},
		{name: "cursor close", code: "r = c.execute('select x from t'); r.fetchone(); r.close()"},
		{name: "commit", code: "c.execute('begin'); c.commit()"},
		{name: "rollback", code: "c.execute('begin'); c.rollback()"},
		{name: "with", code: "with c: c.execute('insert into t values (1)')"},
		{name: "in_transaction", code: "c.in_transaction; c.total_changes"},
		{name: "isolation_level", code: "c.isolation_level = None; c.isolation_level = ''"},
		{name: "autocommit", code: "c.autocommit = False; c.autocommit = True", after: "c.autocommit = True"},
		{name: "create_function", code: "c.create_function('g', 1, len)"},
		{name: "create_aggregate", code: "c.create_aggregate('g', 1, A)"},
		{name: "create_window_function", code: "c.create_window_function('g', 1, A)"},
		{name: "create_collation", code: "c.create_collation('g', lambda a, b: 0)"},
		{name: "set_authorizer", code: "c.set_authorizer(lambda *a: 0); c.set_authorizer(None)"},
		{name: "set_progress_handler", code: "c.set_progress_handler(lambda: 0, 1000); c.set_progress_handler(None, 0)"},
		{name: "set_trace_callback", code: "c.set_trace_callback(lambda s: None); c.set_trace_callback(None)"},
		{name: "blobopen", code: "with c.blobopen('b', 'x', 1): pass"},
		{name: "blob", prepare: "b = c.blobopen('b', 'x', 1)", code: "b.seek(0); b.read(); b.seek(0); b.write(b'abc'); b[0]; b[1] = 2; b[0:5]", after: "b.close()"},
		{name: "blob close", prepare: "b = c.blobopen('b', 'x', 1)", code: "b.close()", after: "b.close()", once: true},
		{name: "getlimit", code: "c.getlimit(sqlite3.SQLITE_LIMIT_SQL_LENGTH); c.setlimit(sqlite3.SQLITE_LIMIT_SQL_LENGTH, 1000)"},
		{name: "getconfig", code: "c.getconfig(sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY); c.setconfig(sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY, False)"},
		{name: "serialize", code: "c.serialize()"},
		{name: "deserialize", prepare: "s = c.serialize()", code: "c.deserialize(s)"},
		{name: "backup", code: "c.backup(d)"},
		{name: "backup to the connection", code: "d.backup(c)"},
		{name: "backup in steps", code: "c.backup(d, pages=1)", once: true},
		{name: "backup in steps to the connection", code: "d.backup(c, pages=1)", once: true},
		{name: "iterdump", code: "list(c.iterdump())"},
		{name: "close", code: "c.close()", once: true},
		{name: "init again", code: "c.__init__(':memory:', check_same_thread=False)", once: true},
		{name: "close with rows", prepare: "r = c.execute('select x from t'); r.fetchone(); b = c.blobopen('b', 'x', 1)", code: "c.close()", after: "b.close()", once: true},
		{name: "close with a transaction", prepare: "c = new(autocommit=False); c.execute('insert into t values (1)')", code: "c.close()", once: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			const limit, grace = 200 * time.Millisecond, 300 * time.Millisecond
			ctx := context.Background()
			waits := []float64{0}
			for range 4 {
				if !test.once {
					waits = append(waits, 0.001+0.03*rand.Float64())
				}
			}
			for _, wait := range waits {
				e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, CancelGrace: grace, NoSandbox: true, Limits: Limits{Timeout: 20 * time.Second}})
				if err != nil {
					t.Fatal(err)
				}
				run := func(code string) *Result {
					t.Helper()
					res, err := e.Execute(ctx, code)
					if err != nil || res.Exception != nil || res.Stop != StopFinished {
						t.Fatalf("after %gs: %v, %s, %+v\n%s", wait, err, res.Stop, res.Exception, code)
					}
					return res
				}
				run(prelude + test.prepare)
				run(fmt.Sprintf("enter(c, %g)", wait))
				short, cancel := context.WithTimeout(ctx, limit)
				start := time.Now()
				waits := time.AfterFunc(limit+grace+3*time.Second, func() {
					buf := make([]byte, 4<<20)
					for g := range strings.SplitSeq(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
						if strings.Contains(g, "sqliteMutexLockBlocking") {
							t.Logf("a thread waits:\n%s", g)
						}
					}
				})
				res, err := e.Execute(short, "while True:\n  try:\n    "+test.code+"\n  except (sqlite3.Error, OverflowError): pass")
				took := time.Since(start)
				waits.Stop()
				cancel()
				if took > limit+grace+3*time.Second {
					t.Errorf("after %gs: Execute returned after %v", wait, took)
				}
				if err != nil || res.Stop != StopCancelled && res.Stop != StopTime || res.SessionLost {
					t.Errorf("after %gs: %v, %s, %+v, want the end at the deadline", wait, err, res.Stop, res.Exception)
				}
				if t.Failed() {
					e.Close()
					return
				}
				res = run(release + test.after + after)
				if res.Value != "True" && wait == 0 {
					t.Errorf("the thread was not in the function: %s", res.Value)
				}
				e.Close()
			}
		})
	}
}

// TestSQLiteBackupLeft ends a backup in steps while another thread uses its source:
// by the time limit, or by an exception of the progress function. That does not wait
// for the other thread. The connection finishes the backup when it is free, and the
// file of the target is not locked any more.
func TestSQLiteBackupLeft(t *testing.T) {
	const files = `
import sqlite3, threading, time
def connect(name): return sqlite3.connect(folder + '/' + name, check_same_thread=False, timeout=0)
def locked(name):
    o = connect(name)
    try: o.execute('create table w(x)'); o.execute('drop table w')
    except sqlite3.OperationalError: return True
    finally: o.close()
    return False
def free(name):
    end = time.monotonic() + 10
    while locked(name):
        assert time.monotonic() < end, name + ' stays locked'
        time.sleep(0.005)
`
	const prelude = `
c, d = connect('source'), connect('target')
c.execute('create table t(x)'); c.executemany('insert into t values (?)', [('x' * 3000,) for _ in range(50)]); c.commit()
release, entered = threading.Event(), threading.Event()
def f(): entered.set(); release.wait(30); return 1
c.create_function('f', 0, f)
def enter(left, total):
    if left > total - 2 or entered.is_set(): return False
    threading.Thread(target=lambda: c.execute('select f()').fetchall(), daemon=True).start(); entered.wait()
    return True
def step(status, left, total): enter(left, total)
def fails(status, left, total):
    if enter(left, total): raise ValueError
def waits(status, left, total):
    if enter(left, total): time.sleep(30)
def again():
    try: c.backup(d)
    except sqlite3.OperationalError: time.sleep(0.005); again() # the first backup ends at this moment
def closes(status, left, total):
    if enter(left, total): d.close(); c.close(); time.sleep(30)
`
	const limit, grace = 200 * time.Millisecond, 300 * time.Millisecond
	for _, progress := range []string{"step", "fails", "waits", "closes"} {
		for _, after := range []struct{ name, code string }{
			{"goes on", "release.set(); free('target'); again(); assert d.execute('select count(*) from t').fetchone() == (50,); c.close(); d.close()"},
			{"closes the connections", "d.close(); release.set(); c.close(); free('target'); free('source')"},
			{"closes the interpreter", ""},
		} {
			if progress == "closes" && after.name == "goes on" {
				continue
			}
			t.Run(progress+", "+after.name, func(t *testing.T) {
				t.Parallel()
				ctx, folder := context.Background(), t.TempDir()
				start := func() (*Executor, func(code string)) {
					e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, CancelGrace: grace, NoSandbox: true, Limits: Limits{Timeout: 20 * time.Second}})
					if err != nil {
						t.Fatal(err)
					}
					run := func(code string) {
						t.Helper()
						if res, err := e.Execute(ctx, code); err != nil || res.Exception != nil || res.Stop != StopFinished {
							t.Fatalf("%v, %+v\n%s", err, res, code)
						}
					}
					run(fmt.Sprintf("folder = %q", folder) + files)
					return e, run
				}
				e, run := start()
				run(prelude)
				short, cancel := context.WithTimeout(ctx, limit)
				defer cancel()
				begin := time.Now()
				res, err := e.Execute(short, "c.backup(d, pages=1, progress="+progress+")")
				if took := time.Since(begin); err != nil || res.Stop == StopFinished || res.SessionLost || took > limit+grace+3*time.Second {
					t.Fatalf("%v after %v: %+v", err, took, res)
				}
				run("assert entered.is_set() and locked('target')")
				if after.code != "" {
					run(after.code)
				}
				begin = time.Now()
				if err := e.Close(); err != nil || time.Since(begin) > 5*time.Second {
					t.Errorf("Close: %v after %v", err, time.Since(begin))
				}
				e, run = start()
				run("free('source'); free('target')")
				e.Close()
			})
		}
	}
}

// TestSQLiteCollectedWaitEnds uses a connection that only its thread may use, while
// another thread that has collected a cursor of it is in the finalize of a window
// function. The time limit ends that wait too.
func TestSQLiteCollectedWaitEnds(t *testing.T) {
	const prelude = `
import sqlite3, threading, time, gc
c = sqlite3.connect(':memory:', isolation_level=None)
c.execute('create table t(x)'); c.executemany('insert into t values (?)', [(i,) for i in range(1000)])
main, entered, release = threading.get_ident(), threading.Event(), threading.Event()
class W:
    def step(self, x): pass
    inverse = step
    def value(self): return 1
    def finalize(self):
        if threading.get_ident() != main: entered.set(); release.wait(30)
        return 1
c.create_window_function('w', 1, W)
def drop(): c.execute('select w(x) over (order by x rows between 1 preceding and current row) from t').fetchone()
def collect():
    while not entered.is_set(): gc.collect(); time.sleep(0.001)
r = c.execute('select a.x from t a, t b'); r.fetchone()
threading.Thread(target=collect, daemon=True).start()
while not entered.is_set(): drop(); entered.wait(1)
`
	const limit, grace = 200 * time.Millisecond, 300 * time.Millisecond
	for _, code := range []string{"c.execute('select 1')", "c.executemany('insert into t values (?)', [(1,)])", "r.fetchall()", "next(r)", "r.close()"} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, CancelGrace: grace, Limits: Limits{Timeout: 20 * time.Second}})
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			if res, err := e.Execute(ctx, prelude); err != nil || res.Stop != StopFinished {
				t.Fatalf("%v, %+v", err, res)
			}
			short, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			begin := time.Now()
			res, err := e.Execute(short, code)
			if took := time.Since(begin); err != nil || res.Stop == StopFinished || res.SessionLost || took > limit+grace+3*time.Second {
				t.Errorf("%v after %v: %+v", err, took, res)
			}
			if res, err := e.Execute(ctx, "release.set(); assert c.execute('select count(*) from t').fetchone() == (1000,)"); err != nil || res.Stop != StopFinished {
				t.Errorf("%v, %+v", err, res)
			}
		})
	}
}
