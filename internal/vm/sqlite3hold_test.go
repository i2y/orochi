//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// TestSQLiteCloseBeforeBlobOpen closes a connection while blobopen() waits in another
// thread for the end of a statement of a third one.
func TestSQLiteCloseBeforeBlobOpen(t *testing.T) {
	ts := newInitializedThreadState(t)
	waited := PyCFunction_NewEx(&PyMethodDef{MlName: "waited", MlFlags: METH_O, MlMeth: methO(func(ts *ThreadState, self, con Value) Value {
		m := sqliteMutexOf(sqlite3.Xsqlite3_db_mutex(sqliteThreadTLS(ts), sqliteConnectionCAST(con).db))
		save := PyEval_SaveThread(ts)
		defer PyEval_RestoreThread(save)
		waitParked(t, &m.mu)
		return Py_None
	})}, NULL, NULL)
	if PyDict_SetItemString(ts, PyEval_GetBuiltins(ts), "waited", waited) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if status := PyRun_SimpleStringFlags(ts, []byte(`
import sqlite3, threading
con = sqlite3.connect(':memory:', check_same_thread=False, isolation_level=None)
con.executescript('create table t(a); insert into t values (zeroblob(10)), (1); begin')
rows = con.execute('select a from t'); rows.fetchone()
inside, go, got = threading.Event(), threading.Event(), []
def f(): inside.set(); go.wait(); return 1
con.create_function('f', 0, f)
def blobopen():
    try: got.append(con.blobopen('t', 'a', 1))
    except Exception as e: got.append((type(e), str(e)))
threads = [threading.Thread(target=con.execute, args=('select f()',)), threading.Thread(target=blobopen)]
threads[0].start(); inside.wait()
threads[1].start(); waited(con)
con.close(); go.set()
for thread in threads: thread.join()
assert got == [(sqlite3.ProgrammingError, 'Cannot operate on a closed database.')], got
`), nil); status != 0 {
		t.Error("the program failed")
	}
}

// TestSQLiteBlobClosedInMethod closes a Blob, or its connection, in the functions of
// the program that the methods of the Blob call before they use SQLite, and gives the
// memory of the connection to others. In a Run that can be interrupted the methods take
// the mutex of the connection first.
func TestSQLiteBlobClosedInMethod(t *testing.T) {
	const src = `
import sqlite3
other = sqlite3.connect(':memory:'); held = []; got = []
def new():
    global con, b
    con = sqlite3.connect(':memory:'); con.execute('create table t(a)'); con.execute('insert into t values (zeroblob(100))')
    b = con.blobopen('t', 'a', 1)
def act():
    close()
    for n in range(400, 2100, 50): # memory of the size of a connection, with bytes of the program
        for _ in range(8): c = other.cursor(); c.execute('select ? union all select 1', (b'\xdb' * n,)); held.append(c)
class B:
    def __buffer__(self, flags): act(); return memoryview(b'xxx')
class I:
    def __index__(self): act(); return 1
def put(i, v): b[i] = v
wants = ['ValueError data longer than blob length', 'InterfaceError bad parameter or other API misuse', 'IndexError Blob slice assignment is wrong size',
         'IndexError Blob index out of range', 'IndexError Blob index out of range', b'', b''] + ['ProgrammingError Cannot operate on a closed '] * 3
for name, close in dict(database=lambda: con.close(), blob=lambda: b.close(), both=lambda: (b.close(), con.close())).items():
    for f, want in zip([lambda: put(slice(0, 3), B()), lambda: put(slice(0, 6, 2), B()), lambda: put(slice(I(), 7, 2), b'xxx'), lambda: put(I(), 1), lambda: b[I()],
              lambda: b[I():9], lambda: b[I():9:2], lambda: b.write(B()), lambda: b.read(I()), lambda: b.seek(I())], wants, strict=True):
        new()
        try: r = f()
        except Exception as e: r = type(e).__name__ + ' ' + str(e)
        if str(want).endswith(' closed '): want += ('blob' if name == 'blob' else 'database') + '.'
        assert r == want, (name, r, want)
print('done')
`
	checkSameAsCPython(t, src)
	ts, _ := newCancelTest(t)
	if status := PyRun_SimpleStringFlags(ts, []byte(src), nil); status != 0 {
		t.Error("the program failed in a Run that can be interrupted")
	}
}

// TestSQLiteOldBlobClosedTwice closes a Blob in two threads at once after a second
// __init__ of its connection: nothing but the Blob keeps its database then. The thread
// that waits for the database uses it once more after the wait, so the other thread
// does not close it under the waiting one.
func TestSQLiteOldBlobClosedTwice(t *testing.T) {
	ts, _ := newCancelTest(t)
	tls := libc.NewTLS()
	defer tls.Close()
	var mutex atomic.Uintptr
	waits := func(n int) func() bool {
		return func() bool {
			m := sqliteMutexOf(mutex.Load())
			return m != nil && parkedOn(unsafe.Pointer(&m.mu._bits)) == n
		}
	}
	var closed atomic.Bool
	for _, ml := range []*PyMethodDef{
		{MlName: "lock", MlFlags: METH_O, MlMeth: methO(func(ts *ThreadState, _, blob Value) Value {
			mutex.Store(sqlite3.Xsqlite3_db_mutex(tls, sqliteBlobCAST(blob).db))
			sqlite3.Xsqlite3_mutex_enter(tls, mutex.Load())
			return Py_None
		})},
		{MlName: "waited", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
			save := PyEval_SaveThread(ts)
			defer PyEval_RestoreThread(save)
			if !comesTrue(waits(1)) {
				t.Error("the first thread does not wait for the database")
			}
			return Py_None
		})},
		{MlName: "closed", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
			closed.Store(true)
			return Py_None
		})},
	} {
		if PyDict_SetItemString(ts, PyEval_GetBuiltins(ts), ml.MlName, PyCFunction_NewEx(ml, NULL, NULL)) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
	}
	unlocked := make(chan struct{})
	go func() {
		defer close(unlocked)
		if !comesTrue(func() bool { return closed.Load() || waits(2)() }) {
			t.Error("the second thread does not close the Blob")
		} else if !closed.Load() {
			t.Error("the second thread waits for the database, to close it under the first one")
		}
		sqlite3.Xsqlite3_mutex_leave(tls, mutex.Load())
	}()
	if status := PyRun_SimpleStringFlags(ts, []byte(`
import sqlite3, threading
con = sqlite3.connect(':memory:', check_same_thread=False, isolation_level=None)
con.execute('create table t(a)'); con.execute('insert into t values (zeroblob(10))')
blob = con.blobopen('t', 'a', 1)
con.__init__(':memory:', check_same_thread=False)
def second(): waited(); blob.close(); closed()
thread = threading.Thread(target=second)
lock(blob); thread.start()
blob.close(); thread.join()
try: blob.read()
except sqlite3.ProgrammingError as e: assert str(e) == 'Cannot operate on a closed blob.', e
else: assert False
assert con.execute('select 1').fetchall() == [(1,)]
`), nil); status != 0 {
		t.Error("the program failed")
	}
	<-unlocked
}

// TestSQLiteHoldsEnd runs the methods of sqlite3, and their errors, in a thread that
// a cancellation interrupts. After each of them, and in each function of the program
// that runs without a call of SQLite, the thread has no mutex of SQLite, and another
// thread can use the connection.
func TestSQLiteHoldsEnd(t *testing.T) {
	ts, cancel := newCancelTest(t)
	mutexes := func() (n int64) {
		sqliteEachMutex(func(m *sqliteGILMutex, static bool) {
			if id := atomic.LoadInt32(&m.id); id != 0 && id == ts.sqliteID {
				n++
			}
		})
		return n
	}
	has := PyCFunction_NewEx(&PyMethodDef{MlName: "mutexes", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(own *ThreadState, self Value) Value {
		if own != ts {
			return MakeInt(0)
		}
		return MakeInt(mutexes())
	})}, NULL, NULL)
	if PyDict_SetItemString(ts, PyEval_GetBuiltins(ts), "mutexes", has) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if status := PyRun_SimpleStringFlags(ts, []byte(`
import gc, sqlite3, threading
main, bad, ran, place = threading.get_ident(), [], set(), None

def other(con):
    'Another thread uses con.'
    got = []
    def run():
        try: got.append(con.execute('select 1').fetchall())
        except Exception as e: got.append(e)
    thread = threading.Thread(target=run, daemon=True); thread.start(); thread.join(60)
    if got != [[(1,)]]: bad.append((place, 'another thread', got))

def inside(what):
    'A function of the program, which SQLite does not call.'
    if threading.get_ident() == main:
        ran.add(what)
        if mutexes(): bad.append((place, what, mutexes()))
        other(c); c.execute('select 1').fetchall()

def new(**kw):
    con = sqlite3.connect(':memory:', check_same_thread=False, **kw)
    con.executescript("create table t(x T); create table u(x unique); insert into u values (1); create table b(x blob); insert into b values (zeroblob(100))")
    con.executemany('insert into t values (?)', [(i,) for i in range(20)]); con.commit()
    return con

class Raises(Exception): pass

class Adapted:
    def __init__(self, fails=False): self.fails = fails
    def adapt(self):
        inside('adapter')
        if self.fails: raise Raises
        return 3
sqlite3.register_adapter(Adapted, Adapted.adapt)

class Conforms(Adapted):
    def __conform__(self, protocol):
        inside('__conform__')
        if self.fails: raise Raises
        return 4

class Sequence:
    def __init__(self, fails=False): self.fails = fails
    def __len__(self): inside('__len__'); return 1
    def __getitem__(self, i):
        inside('__getitem__')
        if self.fails: raise Raises
        return 5

class Names(dict):
    def __missing__(self, name):
        inside('__missing__')
        if name == 'fails': raise Raises
        return 6

class Buffer:
    def __init__(self, fails=False): self.fails = fails
    def __buffer__(self, flags):
        inside('__buffer__')
        if self.fails: raise Raises
        return memoryview(b'abc')

class Dropped:
    def __del__(self): inside('__del__')

class Aggregate:
    def step(self, x): pass
    inverse = step
    def finalize(self): return 1
    value = finalize

def convert(b):
    inside('converter')
    if b == b'7': raise Raises
    return b
sqlite3.register_converter('T', convert)

def text(b):
    inside('text_factory')
    if b == b'fails': raise Raises
    return b.decode()

def row(cursor, r):
    inside('row_factory')
    if r[0] == 7: raise Raises
    return r

def rows(fails=False):
    for i in range(3):
        inside('iterator'); yield (i,)
    if fails: raise Raises

def drop():
    'A cursor with rows left, in a cycle with an object that has a finalizer.'
    cycle = [c.execute('select x from t'), Dropped()]
    next(cycle[0]); cycle.append(cycle)

def interrupted():
    c.set_progress_handler(lambda: 1, 1)
    try: return c.execute('select count(*) from t a, t b, t c').fetchall()
    finally: c.set_progress_handler(None, 0)

def interrupted_fetch():
    r = c.execute('select a.x from t a, t b, t c'); r.fetchone(); c.set_progress_handler(lambda: 1, 1)
    try: return r.fetchall()
    finally: c.set_progress_handler(None, 0)

def factory(name, value, f):
    def run():
        setattr(c, name, value)
        try: return f()
        finally: setattr(c, name, str if name == 'text_factory' else None)
    return run

def closed(f):
    def run():
        con = new(); r = con.execute('select x from t'); r.fetchone(); b = con.blobopen('b', 'x', 1); con.close()
        return f(con, r, b)
    return run

def blob(f, **kw):
    def run():
        with c.blobopen('b', 'x', 1, **kw) as b: return f(b)
    return run

def write(b): b.write(b'abc'); b[0] = 1; b[0:3] = b'xyz'; b.seek(0); return b.read(), b[0], b[0:9:2]

def fail(*args): raise Raises

c, d = new(), new()
calls = {
    'execute': lambda: c.execute('select x from t').fetchall(),
    'fetchone': lambda: c.execute('select x from t').fetchone(),
    'fetchmany': lambda: c.execute('select x from t').fetchmany(5),
    'iteration': lambda: [None for r in c.execute('select x from t')],
    'cursor again': lambda: (r := c.execute('select x from t')) and r.execute('select 1') and r.close(),
    'same SQL twice': lambda: (r := c.execute('select x from t')) and c.execute('select x from t').fetchall() and r.fetchall(),
    'wrong SQL': lambda: c.execute('select nothing'),
    'no SQL': lambda: c.execute(' '),
    'two statements': lambda: c.execute('select 1; select 2'),
    'null character': lambda: c.execute('select 1\0'),
    'too many parameters': lambda: c.execute('select ?', (1, 2)),
    'too few parameters': lambda: c.execute('select ?, ?', (1,)),
    'named, a sequence': lambda: c.execute('select :a', (1,)),
    'unnamed, a dict': lambda: c.execute('select ?', {'a': 1}),
    'missing name': lambda: c.execute('select :a', {}),
    'wrong type': lambda: c.execute('select ?', (object(),)),
    'large int': lambda: c.execute('select ?', (1 << 70,)),
    'surrogate': lambda: c.execute('select ?', ('\ud800',)),
    'parameters': lambda: c.execute('select ?, ?, ?, ?, ?', (1, 'a', 2.5, None, b'b')).fetchall(),
    'names': lambda: c.execute('select :a, :b', {'a': 1, 'b': 'x'}).fetchall(),
    'constraint': lambda: c.execute('insert into u values (1)'),
    'insert': lambda: c.execute('insert into t values (1)').rowcount and c.rollback(),
    'returning': lambda: c.execute('insert into t values (1) returning x').fetchall() and c.rollback(),
    'adapter': lambda: c.execute('select ?, ?', (Adapted(), 1)).fetchall(),
    'adapter fails': lambda: c.execute('select ?, ?', (1, Adapted(True))),
    'conform': lambda: c.execute('select ?, ?', (Conforms(), 1)).fetchall(),
    'conform fails': lambda: c.execute('select ?, ?', (1, Conforms(True))),
    'sequence': lambda: c.execute('select ?', Sequence()).fetchall(),
    'sequence fails': lambda: c.execute('select ?', Sequence(True)),
    'mapping': lambda: c.execute('select :a, :b', Names()).fetchall(),
    'mapping fails': lambda: c.execute('select :a, :fails', Names()),
    'buffer': lambda: c.execute('select ?, ?', (Buffer(), 1)).fetchall(),
    'buffer fails': lambda: c.execute('select ?, ?', (1, Buffer(True))),
    'executemany': lambda: c.executemany('insert into t values (?)', rows()) and c.rollback(),
    'executemany fails': lambda: c.executemany('insert into t values (?)', rows(True)),
    'executemany, wrong row': lambda: c.executemany('insert into t values (?)', [(1,), (2, 3)]),
    'executemany, a query': lambda: c.executemany('select ?', [(1,)]),
    'rollback after': lambda: c.rollback(),
    'executescript': lambda: c.executescript('begin; insert into t values (1); rollback;'),
    'executescript fails': lambda: c.executescript('select 1; select nothing'),
    'text_factory': factory('text_factory', text, lambda: c.execute("select 'a', 1, 'b'").fetchall()),
    'text_factory fails': factory('text_factory', text, lambda: c.execute("select 'a', 'fails'").fetchall()),
    'text not UTF-8': lambda: c.execute("select cast(x'ff' as text)").fetchall(),
    'row_factory': factory('row_factory', row, lambda: c.execute('select 1').fetchall()),
    'row_factory fails': factory('row_factory', row, lambda: c.execute('select x from t').fetchall()),
    'callback': lambda: c.create_function('g', 1, lambda x: c.execute('select ?', (x,)).fetchone()[0]) or c.execute('select g(x) from t').fetchall(),
    'callback fails': lambda: c.create_function('g', 1, fail) or c.execute('select g(x) from t').fetchall(),
    'commit': lambda: c.execute('begin') and c.commit(),
    'with': lambda: c.__enter__() and c.__exit__(None, None, None),
    'attributes': lambda: (c.in_transaction, c.total_changes, c.isolation_level),
    'isolation_level': lambda: setattr(c, 'isolation_level', None) or setattr(c, 'isolation_level', ''),
    'autocommit': lambda: setattr(d, 'autocommit', False) or setattr(d, 'autocommit', True) or d.commit(),
    'create_function fails': lambda: c.create_function('g', 10000, len),
    'create_aggregate': lambda: c.create_aggregate('g', 1, Aggregate) or c.create_window_function('g', 1, Aggregate) or c.create_window_function('g', 1, None),
    'create_window_function fails': lambda: c.create_window_function('g', 10000, Aggregate),
    'create_collation': lambda: c.create_collation('g', lambda a, b: 0) or c.execute('select x from t order by x collate g').fetchall() and c.create_collation('g', None),
    'set_authorizer': lambda: (con := new()) and con.set_authorizer(lambda *a: 1) or con.execute('select x from t'),
    'no authorizer': lambda: c.set_authorizer(None),
    'set_trace_callback': lambda: c.set_trace_callback(lambda s: None) or c.execute('select 1') and c.set_trace_callback(None),
    'interrupted': interrupted,
    'interrupted fetch': interrupted_fetch,
    'interrupt': lambda: new().interrupt(),
    'blob': blob(write),
    'blob, past the end': blob(lambda b: b.write(b'x' * 200)),
    'blob, wrong index': blob(lambda b: b[200]),
    'blob, read only': blob(write, name='main') and (lambda: c.blobopen('b', 'x', 1, readonly=True).write(b'a')),
    'blob expires': blob(lambda b: c.execute('update b set x = zeroblob(9)') and b.read()),
    'blobopen fails': lambda: c.blobopen('b', 'nothing', 1),
    'rollback of the blob': lambda: c.rollback(),
    'limits': lambda: c.setlimit(sqlite3.SQLITE_LIMIT_SQL_LENGTH, c.getlimit(sqlite3.SQLITE_LIMIT_SQL_LENGTH)),
    'limits fail': lambda: c.getlimit(1000),
    'config': lambda: c.setconfig(sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY, c.getconfig(sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY)),
    'config fails': lambda: c.getconfig(1),
    'serialize': lambda: d.deserialize(c.serialize()),
    'serialize fails': lambda: c.serialize(name='nothing'),
    'deserialize fails': lambda: d.deserialize(b'nothing') or d.execute('select * from t'),
    'backup': lambda: c.backup(d),
    'backup in steps': lambda: c.backup(d, pages=1, progress=lambda *a: inside('progress of a backup')),
    'backup fails': lambda: c.backup(d, pages=1, progress=fail),
    'backup, wrong name': lambda: c.backup(d, name='nothing'),
    'iterdump': lambda: list(c.iterdump()),
    'dropped': lambda: drop() or c.commit() or c.execute('create table v(x)') and c.execute('drop table v') and gc.collect(),
    'closed, execute': closed(lambda con, r, b: con.execute('select 1')),
    'closed, fetch': closed(lambda con, r, b: r.fetchone()),
    'closed, blob': closed(lambda con, r, b: b.read()),
    'closed, commit': closed(lambda con, r, b: con.commit()),
    'closed, cursor': closed(lambda con, r, b: r.close()),
    'closed twice': closed(lambda con, r, b: con.close()),
    'closed in a callback': lambda: (con := new()) and con.create_function('g', 0, con.close) or con.execute('select g()').fetchall(),
    'init again': lambda: (con := new()) and con.__init__(':memory:') or con.execute('select 1').fetchall() and con.close(),
}
results = {}
for place, f in calls.items():
    try: f(); results[place] = None
    except Exception as e: results[place] = type(e).__name__
    if mutexes(): bad.append((place, 'after the call', mutexes()))
    other(c)
c = new(detect_types=sqlite3.PARSE_DECLTYPES | sqlite3.PARSE_COLNAMES)
for place in 'select x from t limit 3', 'select x from t', 'select 1 as "x [T]", 2':
    try: c.execute(place).fetchall()
    except Raises: pass
    if mutexes(): bad.append((place, 'after the call', mutexes()))
    other(c)
gc.callbacks.append(lambda phase, info: inside('callback of the collector')); gc.collect(); gc.callbacks.clear()

assert not bad, bad
want = {'adapter', '__conform__', '__len__', '__getitem__', '__missing__', '__buffer__', '__del__', 'converter', 'text_factory',
        'row_factory', 'iterator', 'progress of a backup', 'callback of the collector'}
assert ran == want, ran ^ want
fails = {k for k, v in results.items() if v}
assert not (missing := {k for k in results if 'fails' in k} - fails), missing
`), nil); status != 0 {
		t.Fatal("a call kept a mutex, or a function ran with one")
	}

	time.AfterFunc(50*time.Millisecond, cancel)
	returns(t, func() {
		if PyRun_SimpleStringFlags(ts, []byte("while True: c.execute('select a.x, ? from t a, t b', (Conforms(),)).fetchall()"), nil) == 0 {
			t.Error("the loop was not interrupted")
		}
	})
	if n := mutexes(); n != 0 {
		t.Errorf("the thread has %d mutexes after the interrupt", n)
	}
}
