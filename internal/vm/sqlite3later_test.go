//go:build !orochi_nosqlite

package vm

import (
	"runtime/debug"
	"testing"
	"time"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteLaterSetup gives a program lock(con) and unlock(), which take the mutex of a
// connection and give it back as another thread does that is in a call of SQLite,
// wanted(), whether a thread waits for it, statements(con), the number of its
// statements that are not finalized, later(con), the number of the releases that wait
// for the connection, listed(), the number of the connections with such, safepoint(),
// which does what a thread does at a safe point when finalizers are queued, turns(),
// the number of the waits for a connection, and turn(max, again), which sets how many
// milliseconds such a wait takes and how long nobody waits after one in vain.
func sqliteLaterSetup(tls *libc.TLS) func(ts *ThreadState, main Value) string {
	var mutex uintptr
	return func(ts *ThreadState, main Value) string {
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
			{MlName: "wanted", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
				return PyBool_FromLong(sqliteMutexOf(mutex).mu._bits.Load()&_Py_HAS_PARKED != 0)
			})},
			{MlName: "turns", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
				return MakeInt(int64(sqlite_get_state(ts).turns))
			})},
			{MlName: "turn", MlFlags: METH_VARARGS, MlMeth: methVarargs(func(ts *ThreadState, _ Value, args *TupleObject) Value {
				state := sqlite_get_state(ts)
				state.turnMax = time.Duration(PyLong_AsLongLong(ts, args.ObItem[0])) * time.Millisecond
				state.turnAgain = time.Duration(PyLong_AsLongLong(ts, args.ObItem[1])) * time.Millisecond
				return Py_None
			})},
			{MlName: "statements", MlFlags: METH_O, MlMeth: methO(func(ts *ThreadState, _, con Value) Value {
				return MakeInt(int64(len(sqliteConnectionCAST(con).stmts.m)))
			})},
			{MlName: "later", MlFlags: METH_O, MlMeth: methO(func(ts *ThreadState, _, con Value) Value {
				return MakeInt(int64(len(sqliteConnectionCAST(con).stmts.later)))
			})},
			{MlName: "listed", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
				return MakeInt(int64(len(sqlite_get_state(ts).later)))
			})},
			{MlName: "safepoint", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
				python_sweep_all_frames(ts)
				collectGoGarbage()
				ts.interp.fin.finalizersWait()
				runFinalizerQueue(ts, true)
				return Py_None
			})},
		} {
			if PyDict_SetItemString(ts, main, ml.MlName, PyCFunction_NewEx(ml, NULL, NULL)) < 0 {
				return "no " + ml.MlName
			}
		}
		return ""
	}
}

// A statement that execute() makes because another cursor uses the cached one is
// finalized when its cursor is done with it, without a collection: each of many
// threads with one connection would otherwise leave one for each of its statements.
func TestSQLiteStatementOfOneCursor(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	tls := libc.NewTLS()
	defer tls.Close()
	stdout, stderr := runASTProgramSetup(t, `import sqlite3
con = sqlite3.connect(':memory:', isolation_level=None)
con.create_function('fails', 2, lambda a, b: 1 / 0 if b and a >= b else a)
con.execute('create table t(a unique)')
con.executemany('insert into t values(?)', [(i,) for i in range(5)])
sql = 'select a from t'
first = con.execute(sql)
print(first.fetchone())
before = statements(con)
def failed(f, *args):
    try: f(*args)
    except sqlite3.Error as e: return type(e).__name__, str(e)
for i in range(20): con.execute(sql).fetchall()
print('all rows', statements(con) - before)
cur = con.cursor()
for i in range(20): cur.execute(sql)
print('executed again', statements(con) - before)
cur.close()
print('closed', statements(con) - before)
cur = con.execute(sql)
cur.__init__(con)
print('initialized again', statements(con) - before)
for row in con.execute(sql): pass
print('iterated', statements(con) - before)
print(failed(con.executemany, sql, [()]), statements(con) - before)
print(failed(con.execute, sql, (1,)), statements(con) - before)
sql = 'select fails(a, ?) from t'
keeps = con.execute(sql, (0,))
before = statements(con)
print(failed(con.execute, sql, ('x', 'y')), statements(con) - before)
print(failed(con.execute, sql, (-1,)), statements(con) - before)
print(failed(con.execute(sql, (0.5,)).fetchall), statements(con) - before)
print(first.fetchall(), len(keeps.fetchall()), statements(con) - before)
con.close()
`, sqliteLaterSetup(tls))
	want := `(0,)
all rows 0
executed again 1
closed 0
initialized again 0
iterated 0
('ProgrammingError', 'executemany() can only execute DML statements.') 0
('ProgrammingError', 'Incorrect number of bindings supplied. The current statement uses 0, and there are 1 supplied.') 0
('ProgrammingError', 'Incorrect number of bindings supplied. The current statement uses 1, and there are 2 supplied.') 0
('OperationalError', 'user-defined function raised exception') 0
('OperationalError', 'user-defined function raised exception') 0
[(1,), (2,), (3,), (4,)] 5 0
`
	if stdout != want {
		t.Errorf("got:\n%s\nwant:\n%s\nstderr:\n%s", stdout, want, stderr)
	}
}

// What was collected of a connection that another thread uses waits for the
// connection, and the thread that runs the finalizers does not.
func TestSQLiteCollectedInUse(t *testing.T) {
	tls := libc.NewTLS()
	defer tls.Close()
	var stdout, stderr string
	returns(t, func() {
		stdout, stderr = runASTProgramSetup(t, `import gc, os, sqlite3, tempfile, threading, time
def make(cached_statements=128):
    path = os.path.join(tempfile.mkdtemp(), 'db')
    con = sqlite3.connect(path, isolation_level=None, check_same_thread=False, cached_statements=cached_statements)
    con.execute('create table t(a, b)')
    con.executemany('insert into t values(?, ?)', [(i, b'12345') for i in range(5)])
    return path, con
def writes(path):
    other = sqlite3.connect(path, isolation_level=None, timeout=0)
    try:
        other.execute('insert into t values(9, null)')
        return 'free'
    except sqlite3.OperationalError as e:
        return str(e)
    finally: other.close()
def evict(con): con.execute('select 1').fetchall(); con.execute('select 2').fetchall()
def cursor(con): con.execute('select a from t').fetchone()
def blob(con): con.blobopen('t', 'b', 1).write(b'x')
safepoint()
minute = 60 * 1000
turn(60 * minute, 0)
for f in evict, cursor, blob:
    path, con = make(1)
    f(con)
    lock(con)
    before = turns()
    safepoint()
    waiting = later(con)
    safepoint()
    still = later(con) > 0
    waits = turns() - before
    unlock()
    # The connection is free: one of the next safe points releases it.
    start = time.monotonic()
    while later(con) and time.monotonic() - start < 60: time.sleep(0.001)
    print(f.__name__, waits, waiting > 0, still, later(con), statements(con) <= 1, writes(path))

# The next statement of the connection releases it first.
path, con = make(1)
evict(con)
lock(con); safepoint(); unlock()
n = later(con)
con.execute('select 3').fetchall()
print('statement', n > 0, later(con))

# gc.collect() waits for the lock of a dropped cursor.
path, con = make()
cursor(con)
lock(con); safepoint()
n = later(con)
def unlock_wanted():
    start = time.monotonic()
    while not wanted() and time.monotonic() - start < 60: time.sleep(0.001)
    unlock()
thread = threading.Thread(target=unlock_wanted); thread.start()
gc.collect()
print('collect', n, later(con), writes(path))
thread.join()

# So does a statement of another connection that finds the database locked.
path, con = make()
other = sqlite3.connect(path, isolation_level=None, timeout=0)
cursor(con)
lock(con); safepoint(); unlock()
n = later(con)
other.execute('insert into t values(10, null)')
print('locked', n, later(con))

# A connection that stays in use does not hold up each statement of the others.
path, con = make()
other = sqlite3.connect(':memory:')
other.execute('create table t(b)'); other.execute('insert into t values (zeroblob(5))')
opened = other.blobopen('t', 'b', 1)
cursor(con)
lock(con); safepoint()
turn(1, 60 * minute)
before = turns()
for i in range(50): other.execute('select 1').fetchall()
print('others', later(con), turns() - before)
unlock(); opened.close()
con.execute('select 3').fetchall()

# The connection is closed meanwhile.
path, con = make(1)
evict(con); cursor(con); blob(con)
lock(con); safepoint()
n = later(con)
unlock()
con.close()
safepoint(); gc.collect()
print('closed', n > 2, writes(path))

# The cached statement of a dropped cursor stays usable, before and after its reset.
path, con = make()
cursor(con)
lock(con); safepoint(); unlock()
a = con.execute('select a from t')
print('cached', a.fetchone(), con.execute('select a from t').fetchall(), a.fetchall())
print('listed', listed())
`, sqliteLaterSetup(tls))
	})
	want := `evict 0 True True 0 True free
cursor 0 True True 0 True free
blob 0 True True 0 True free
statement True 0
collect 1 0 free
locked 1 0
others 1 1
closed True free
cached (0,) [(0,), (1,), (2,), (3,), (4,)] [(1,), (2,), (3,), (4,)]
listed 0
`
	if stdout != want {
		t.Errorf("got:\n%s\nwant:\n%s\nstderr:\n%s", stdout, want, stderr)
	}
}
