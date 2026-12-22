package vm

import "testing"

// close() of the connection or of the cursor in a callback of the call that uses it. CPython 3.15.3 crashes in some of these (sqlite3_last_insert_rowid
// and others of a NULL handle), so the output is checked here: each call ends with the result it would have had, or says that the database is closed.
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
insert 1
executemany 2
next (0,)
next again ('ProgrammingError', 'Cannot operate on a closed database.')
executescript Cursor
commit None
backup None
backup target None
text_factory (b'x', 0)
cursor [(None,)]
own cursor ('OperationalError', 'user-defined function raised exception')
parameters 3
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
    except SystemError: pass  # another thread has reset the error code of the database, as in C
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
