//go:build !orochi_nosqlite

package vm

import (
	"testing"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// close() of the connection or of the cursor in a callback of the call that uses it. The insert, executemany, executescript and parameters lines are those of
// CPython 3.15.3 with an SQLite that checks its arguments. CPython crashes in some of the others, so the output is checked here: each call ends with the
// result it would have had, or says that the database is closed.
func TestSQLiteCloseInsideCall(t *testing.T) {
	stdout, stderr, status := runOrochi(`import sqlite3, threading, sys
# close() of the connection, and of the cursor, inside the calls that use them.
def new():
    con = sqlite3.connect(':memory:', check_same_thread=False)
    con.execute('create table t(a, b)')
    con.executemany('insert into t values(?, ?)', [(i, 'x') for i in range(20)])
    con.commit()
    return con
def closer(con):
    def f(*args):
        con.close()
        return 1
    return f
def show(name, f):
    try: r = f()
    except Exception as e: r = type(e).__name__, str(e)
    print(name, r)
con = new(); con.create_function('f', 1, closer(con))
show('execute', lambda: type(con.execute('select f(a) from t')).__name__)
con = new(); con.create_function('f', 1, closer(con))
show('insert', lambda: con.execute('insert into t select f(a), 1 from t limit 1').rowcount)
con = new(); con.create_function('f', 1, closer(con))
show('executemany', lambda: con.executemany('insert into t values(f(?), 1)', [(1,), (2,)]).rowcount)
con = new(); con.create_function('f', 1, closer(con)); cur = con.execute('select case when a = 1 then f(a) else a end from t')
show('next', lambda: next(cur))
show('next again', lambda: next(cur))
con = new(); con.create_function('f', 1, closer(con)); cur = con.cursor()
show('executescript', lambda: type(cur.executescript('select f(1); select 2;')).__name__)
con = new(); con.set_progress_handler(lambda: con.close(), 1)
show('commit', lambda: con.commit())
con, other = new(), sqlite3.connect(':memory:')
show('backup', lambda: con.backup(other, pages=1, progress=closer(con)))
con, other = new(), sqlite3.connect(':memory:')
show('backup target', lambda: con.backup(other, pages=1, progress=closer(other)))
con = new()
class Text:
    def __call__(self, b): con.close(); return b
con.text_factory = Text(); cur = con.execute('select b, a from t')
show('text_factory', lambda: next(cur))
con = new(); cur = con.execute('select a from t'); con.create_function('g', 1, lambda x: cur.close())
show('cursor', lambda: con.execute('select g(1)').fetchall())
con = new(); cur = con.cursor(); con.create_function('h', 1, lambda x: next(cur)); 
show('own cursor', lambda: cur.execute('select h(a) from t').fetchall())
class Params:
    def __iter__(self): return self
    n = 0
    def __next__(self):
        con.close(); self.n += 1
        if self.n > 3: raise StopIteration
        return (1, 2)
con = new()
show('parameters', lambda: con.executemany('insert into t values(?, ?)', Params()).rowcount)
`)
	want := `execute Cursor
insert 0
executemany 0
next (0,)
next again ('ProgrammingError', 'Cannot operate on a closed database.')
executescript ('InterfaceError', 'bad parameter or other API misuse')
commit None
backup None
backup target None
text_factory (b'x', 0)
cursor [(None,)]
own cursor ('OperationalError', 'user-defined function raised exception')
parameters 0
`
	if stdout != want || status != 0 {
		t.Errorf("status %d\ngot:\n%s\nwant:\n%s\nstderr:\n%s", status, stdout, want, stderr)
	}
}

// Threads that share a connection, a cursor and a blob while one of them closes the connection: errors, and no Go panic.
func TestSQLiteCloseWithThreads(t *testing.T) {
	stdout, stderr, status := runOrochi(`import sqlite3, threading
# Threads share a connection, a cursor and a blob, and one closes them.
unexpected = []
threading.excepthook = unexpected.append
def work(f, results):
    try:
        for _ in range(200): f()
    except sqlite3.Error as e: results.append(e)
    except StopIteration: pass
for repeat in range(40):
    con = sqlite3.connect(':memory:', check_same_thread=False, isolation_level=None)
    con.execute('create table t(a, b)')
    con.executemany('insert into t values(?, ?)', [(i, b'x' * 50) for i in range(300)])
    cur, blob, other, results = con.execute('select a from t'), con.blobopen('t', 'b', 1), con.cursor(), []
    calls = [lambda: next(cur), lambda: cur.execute('select b from t'), lambda: con.execute('select count(*) from t').fetchone(), lambda: blob.read(10) and blob.seek(0),
             lambda: con.commit(), lambda: con.serialize(), lambda: other.executescript('begin; insert into t values(1, 2); commit;'),
             lambda: other.execute('insert into t values(3, 4)').lastrowid]
    threads = [threading.Thread(target=work, args=(f, results)) for f in calls]
    for t in threads: t.start()
    if repeat % 4: threads[repeat % 8].join(0.001 * (repeat % 4))
    if repeat % 3 == 0: blob.close()
    con.close()
    for t in threads: t.join()
print('done', unexpected)
`)
	if stdout != "done []\n" || status != 0 {
		t.Errorf("status %d\n%s\n%s", status, stdout, stderr)
	}
}

// TestSQLiteSettleClosedConnection: commit() waits for the mutex of the handle, and another thread can close the connection
// meanwhile, while a cursor of it that the program dropped still has rows left.
func TestSQLiteSettleClosedConnection(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `import sqlite3
con = sqlite3.connect(":memory:")
next(con.execute("select 1 union all select 2"))
`); err != "" {
		t.Fatal(err)
	}
	con := cast[sqliteConnection](g.get("con").O)
	db := con.db
	con.db = 0
	open := sqliteSettleReads(g.ts, con)
	con.db = db
	if open || PyErr_Occurred(g.ts) == nil {
		t.Error("a closed connection counts as open")
	}
	PyErr_Clear(g.ts)
	if err := g.run(g.ts, "con.close()"); err != "" {
		t.Error(err)
	}
}

// close() inside a statement that writes and returns rows: in the statement itself, in a converter of its rows, and in another thread.
func TestSQLiteCloseInReturning(t *testing.T) {
	stdout, stderr, status := runOrochi(`import sqlite3, threading
def con():
    c = sqlite3.connect(':memory:', check_same_thread=False)
    c.execute('create table t(a, b)')
    return c
for where in range(1, 5):
    c = con(); n = 0
    def f(x):
        global n
        n += 1
        if n == where: c.close()
        return x
    c.create_function('f', 1, f)
    try: print(where, c.execute('insert into t values (1, 2), (3, 4), (5, 6) returning f(a), b').fetchall())
    except sqlite3.Error as e: print(where, type(e).__name__, e)
c = sqlite3.connect(':memory:', detect_types=sqlite3.PARSE_COLNAMES)
c.execute('create table t(a)')
sqlite3.register_converter('x', lambda b: (c.close(), b)[1])
cur = c.execute('insert into t values (1), (2) returning a as "a [x]"')
for i in range(3):
    try: print(cur.fetchone())
    except sqlite3.Error as e: print(type(e).__name__, e)
for i in range(40):
    c = con()
    def work():
        try:
            while True: c.execute('insert into t values (1, 2), (3, 4) returning a, b').fetchall()
        except (sqlite3.Error, SystemError): pass
    t = [threading.Thread(target=work) for _ in range(3)]
    for x in t: x.start()
    c.close()
    for x in t: x.join()
print('done')
`)
	closed := "ProgrammingError Cannot operate on a closed database.\n"
	want := "1 " + closed + "2 " + closed + "3 " + closed + "4 [(1, 2), (3, 4), (5, 6)]\n(b'1',)\n" + closed + closed + "done\n"
	if stdout != want || status != 0 {
		t.Errorf("status %d\n%s\n%s", status, stdout, stderr)
	}
}

// close() in one thread while others register callbacks and read settings, which wait for the mutex of the handle without the GIL.
func TestSQLiteCloseWhileRegistering(t *testing.T) {
	stdout, stderr, status := runOrochi(`import sqlite3, threading, time
calls = [lambda c: c.create_function('f', 1, lambda x: x), lambda c: c.create_aggregate('g', 1, list), lambda c: c.create_window_function('w', 1, list),
         lambda c: c.create_collation('co', lambda a, b: 0), lambda c: c.set_authorizer(lambda *a: 0), lambda c: c.set_progress_handler(lambda: 0, 100),
         lambda c: c.set_trace_callback(lambda s: None), lambda c: c.getlimit(1), lambda c: c.getconfig(sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY)]
bad = []
for i in range(400):
    c = sqlite3.connect(':memory:', check_same_thread=False)
    c.executescript('create table t(a); insert into t values (1), (2), (3)')
    def work(call):
        try:
            while True: call(c)
        except sqlite3.Error: pass
        except BaseException as e: bad.append(repr(e))
    def query(c):
        for row in c.execute('with recursive r(n) as (select 1 union all select n + 1 from r where n < 2000) select max(n) from r'): pass
    threads = [threading.Thread(target=work, args=(f,)) for f in (query, query, calls[i % len(calls)], calls[i % len(calls)])]
    for t in threads: t.start()
    time.sleep(0.0005 * (i % 4))
    c.close()
    for t in threads: t.join(60)
    if any(t.is_alive() for t in threads): bad.append('hangs')
print('done', sorted(set(bad)))
`)
	if stdout != "done []\n" || status != 0 {
		t.Errorf("status %d\n%s\n%s", status, stdout, stderr)
	}
}

// Threads wait for the mutex of a connection that another one closes: the properties, commit() and a Blob whose row changed. The database was freed under
// them, and a later connection got a mutex that stayed locked.
func TestSQLiteCloseWhileOthersWait(t *testing.T) {
	stdout, stderr, status := runOrochi(`import sqlite3, threading, time
def loop(con, f):
    try:
        while True: f()
    except sqlite3.ProgrammingError: pass
    except sqlite3.Error as e: errors.add(type(e).__name__)
def run(repeat):
    con = sqlite3.connect(':memory:', check_same_thread=False, isolation_level=None)
    con.execute('create table t(a, b)')
    con.executemany('insert into t values(?, ?)', [(i, b'x' * 2000) for i in range(50)])
    blob = con.blobopen('t', 'b', 1)
    if repeat % 2: con.execute('update t set a = a + 1')
    calls = [lambda: con.in_transaction, lambda: con.total_changes, con.commit, con.rollback, lambda: con.in_transaction, con.serialize, lambda: blob.write(b'')]
    threads = [threading.Thread(target=loop, args=(con, f), daemon=True) for f in calls]
    for t in threads: t.start()
    time.sleep(0.0005 * (repeat % 5))
    con.close()
    for t in threads: t.join(60)
    return any(t.is_alive() for t in threads)
errors, unexpected = set(), []
threading.excepthook = lambda a: unexpected.append(repr(a.exc_value))
def main():
    for i in range(40):
        if run(i): stuck.append(i); break
    done.append(1)
stuck, done = [], []
t = threading.Thread(target=main, daemon=True); t.start(); t.join(300)
print(stuck, done, unexpected[:3], errors <= {'OperationalError'}, flush=True)
`)
	if stdout != "[] [1] [] True\n" || status != 0 {
		t.Errorf("status %d\n%s\n%s", status, stdout, stderr)
	}
}

// A call that waits for the mutex of a connection holds the connection's database (sqliteUseDB), or the statement that it resets: another thread that
// closes them meanwhile leaves that to the call. Otherwise the call goes on with freed memory, and seldom only: another connection hangs then.
func TestSQLiteWaitingCallsHoldDatabase(t *testing.T) {
	tls := libc.NewTLS()
	defer tls.Close()
	var mutex uintptr
	setup := func(ts *ThreadState, main Value) string {
		for _, ml := range []*PyMethodDef{
			{MlName: "lock", MlFlags: METH_O, MlMeth: methO(func(ts *ThreadState, _, con Value) Value {
				mutex = sqlite3.Xsqlite3_db_mutex(tls, sqliteConnectionCAST(con).db)
				sqlite3.Xsqlite3_mutex_enter(tls, mutex)
				return Py_None
			})},
			{MlName: "unlock", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
				sqlite3.Xsqlite3_mutex_leave(tls, mutex)
				return Py_None
			})},
			{MlName: "users", MlFlags: METH_O, MlMeth: methO(func(ts *ThreadState, _, con Value) Value {
				return MakeInt(int64(sqliteConnectionCAST(con).users))
			})},
			{MlName: "stepping", MlFlags: METH_O, MlMeth: methO(func(ts *ThreadState, _, cur Value) Value {
				s := sqliteCursorCAST(cur).statement
				return MakeInt(int64(s.users))
			})},
		} {
			if PyDict_SetItemString(ts, main, ml.MlName, PyCFunction_NewEx(ml, NULL, NULL)) < 0 {
				return "no " + ml.MlName
			}
		}
		return ""
	}
	stdout, stderr := runASTProgramSetup(t, `import sqlite3, threading, time
def check(name, f, holds=None):
    con = sqlite3.connect(':memory:', check_same_thread=False, isolation_level=None)
    con.execute('create table t(a, b)')
    con.executemany('insert into t values(?, ?)', [(1, b'x' * 50), (2, b'y')])
    blob, cur = con.blobopen('t', 'b', 1), con.execute('select a from t')
    result = []
    def work():
        try: f(con, blob, cur)
        except sqlite3.Error as e: result.append(type(e).__name__)
    t = threading.Thread(target=work)
    lock(con)
    try:
        t.start()
        end = time.monotonic() + 60
        while not (held := holds(cur) if holds else users(con)) and t.is_alive() and time.monotonic() < end: time.sleep(0.001)
    finally: unlock()
    t.join()
    print(name, held, result, users(con), con.execute('select count(*) from t').fetchone())
check('in_transaction', lambda con, blob, cur: con.in_transaction)
check('total_changes', lambda con, blob, cur: con.total_changes)
check('commit', lambda con, blob, cur: con.commit())
check('rollback', lambda con, blob, cur: con.rollback())
check('autocommit', lambda con, blob, cur: setattr(con, 'autocommit', True))
check('read', lambda con, blob, cur: blob.read(1))
check('write', lambda con, blob, cur: blob.write(b'a'))
check('blob close', lambda con, blob, cur: blob.close())
check('reset', lambda con, blob, cur: cur.close(), stepping)
`, setup)
	want := `in_transaction 1 [] 0 (2,)
total_changes 1 [] 0 (2,)
commit 1 [] 0 (2,)
rollback 1 [] 0 (2,)
autocommit 1 [] 0 (2,)
read 1 [] 0 (2,)
write 1 [] 0 (2,)
blob close 1 [] 0 (2,)
reset 1 [] 0 (2,)
`
	if stdout != want {
		t.Errorf("got:\n%s\nwant:\n%s\nstderr:\n%s", stdout, want, stderr)
	}
}

// TestSQLiteCloseByOtherThread checks a call whose connection another thread closes during a step of it: the call has the result, or the error of sqlite3,
// that it would have had without that. In CPython the two threads wait for each other here, and without the join() the call goes on with a handle
// that is NULL or freed.
func TestSQLiteCloseByOtherThread(t *testing.T) {
	stdout, stderr, status := runOrochi(`import sqlite3, threading
def check(name, call, bad):
    con = sqlite3.connect(':memory:', check_same_thread=False)
    # Without a statement in the cache, which close() would finalize: that waits for the step.
    con.executescript('create table t(a); insert into t values (1), (2)')
    def f(a):
        if a == 1: return 0
        t = threading.Thread(target=con.close); t.start(); t.join()
        if bad: raise ValueError
        return 5
    con.create_function('f', 1, f)
    try: result = call(con)
    except Exception as e: result = type(e).__name__, str(e)
    try: con.total_changes; result = 'open'
    except sqlite3.ProgrammingError: pass
    print(name, bad, result)
for bad in False, True:
    check('insert', lambda con: con.execute('insert into t values (f(2))').rowcount, bad)
    check('executemany', lambda con: con.executemany('insert into t values (f(?))', [(1,), (2,)]).rowcount, bad)
    check('lastrowid', lambda con: con.execute('insert into t values (f(2))').lastrowid, bad)
    check('fetch', lambda con: next(con.execute('select f(a) from t')), bad)
`)
	failed := "True ('OperationalError', 'user-defined function raised exception')\n"
	want := "insert False 1\nexecutemany False 2\nlastrowid False 3\nfetch False (0,)\n" +
		"insert " + failed + "executemany " + failed + "lastrowid " + failed + "fetch " + failed
	if stdout != want || status != 0 {
		t.Errorf("status %d\ngot:\n%s\nwant:\n%s\nstderr:\n%s", status, stdout, want, stderr)
	}
}
