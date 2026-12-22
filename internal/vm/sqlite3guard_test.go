//go:build !orochi_nosqlite

package vm

import "testing"

// The programs of this file end CPython with a segmentation fault, or, where
// it says so, with another error.

const sqliteGuardPrologue = `
import sqlite3
def t(f, *args, **kwargs):
    try: r = f(*args, **kwargs)
    except Exception as e: print(type(e).__name__, e)
    else: print(r.fetchall() if isinstance(r, sqlite3.Cursor) else r)
`

// TestSqlite3CallbackInCompilation checks what an authorizer may do with the
// connection that compiles the statement: it may not change the schema.
func TestSqlite3CallbackInCompilation(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
con = sqlite3.connect(':memory:')
con.executescript('create table t(a); create index i on t(a); insert into t values (1)')
data = con.serialize()
other = sqlite3.connect(':memory:')
def run(*acts):
    global n
    def authorizer(*args):
        nonlocal busy
        if todo and not busy:
            busy = True
            t(*todo.pop())
            busy = False
        return sqlite3.SQLITE_OK
    busy = False
    todo = list(reversed(acts))
    con.set_authorizer(authorizer)
    while todo:
        n += 1
        t(con.execute, f'select a, {n} from t where a > 0')
    con.set_authorizer(None)
n = 0
run(
    (con.execute, 'drop table t'),
    (con.execute, 'CREATE TABLE u(a)'),
    (con.execute, '-- comment\n /* and */ alter table t rename to v'),
    (con.execute, "attach ':memory:' as x"),
    (con.execute, 'vacuum'))
run(
    (con.executescript, 'select 1; drop table t'),
    (con.deserialize, data),
    (other.backup, con),
    (con.execute, 'select a from t'))
run(
    (con.execute, 'insert into t values (2)'),
    (con.rollback,),
    (con.execute, 'select a from t'))
con.execute('begin')
con.execute('create table w(a)')
run((con.rollback,), (con.execute, 'rollback'), (con.execute, 'select a from w'))
con.rollback()
t(con.execute, 'select a from w')
t(con.execute, 'pragma integrity_check')
t(con.execute, 'drop table t')
t(con.execute, 'select * from sqlite_schema')
`, `OperationalError database schema is locked
OperationalError database schema is locked
OperationalError database schema is locked
[(1, 1)]
OperationalError database schema is locked
OperationalError database schema is locked
[(1, 2)]
OperationalError database schema is locked
OperationalError database schema is locked
OperationalError database schema is locked
[(1, 3)]
[(1,)]
[(1, 4)]
[]
None
[(1,)]
[(1, 5)]
OperationalError database schema is locked
OperationalError database schema is locked
[]
[(1, 6)]
OperationalError no such table: w
[('ok',)]
[]
[]
`)
}

// TestSqlite3SchemaChangeInCompilation checks an authorizer that uses its
// connection after another connection changed the schema of the database.
func TestSqlite3SchemaChangeInCompilation(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
import os, tempfile
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'a.db')
    con = sqlite3.connect(path, isolation_level=None)
    con.executescript('create table t(a); create index i on t(a); insert into t values (1)')
    other = sqlite3.connect(path, isolation_level=None)
    n = 0
    def authorizer(*args):
        global n
        n += 1
        if n < 6:
            other.execute(f'create table t{n}(a)')
            try: con.execute('select a from t').fetchall()
            except sqlite3.OperationalError as e: print(e)
        return sqlite3.SQLITE_OK
    con.set_authorizer(authorizer)
    for i in range(5):
        t(con.execute, f'select a, {i} from t where a > 0')
    con.set_authorizer(None)
    t(con.execute, 'select count(*) from sqlite_schema')
    con.close()
    other.close()
`, `database schema has changed
database schema has changed
database schema has changed
database schema has changed
database schema has changed
[(1, 0)]
[(1, 1)]
[(1, 2)]
[(1, 3)]
[(1, 4)]
[(7,)]
`)
}

// TestSqlite3BackupTarget checks a progress callback that uses the connection
// that the backup writes to.
func TestSqlite3BackupTarget(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
source = sqlite3.connect(':memory:')
source.execute('create table t(a)')
source.executemany('insert into t values (?)', [('x' * 500,)] * 100)
source.commit()
target = sqlite3.connect(':memory:')
third = sqlite3.connect(':memory:')
cursor = target.cursor()
acts = [(target.execute, 'select 1'), (target.execute, 'create table u(a)'), (cursor.execute, 'pragma user_version'),
        (target.executescript, 'select 1; select 2'), (target.serialize,), (target.deserialize, b''),
        (target.blobopen, 't', 'a', 1), (target.backup, third), (third.backup, target), (target.commit,)]
def progress(status, remaining, total):
    if acts: t(*acts.pop(0))
source.backup(target, pages=1, progress=progress)
print(len(acts), 'left')
t(target.execute, 'select count(*) from t')
t(target.execute, 'pragma integrity_check')
t(target.execute, 'create table u(a)')
def progress(*args): 1 / 0
t(source.backup, target, pages=1, progress=progress)
t(target.execute, 'select count(*) from t')
`, `OperationalError destination database is in use
OperationalError destination database is in use
OperationalError destination database is in use
OperationalError destination database is in use
OperationalError destination database is in use
OperationalError destination database is in use
OperationalError destination database is in use
OperationalError destination database is in use
OperationalError destination database is in use
None
0 left
[(100,)]
[('ok',)]
[]
ZeroDivisionError division by zero
[(100,)]
`)
}

// TestSqlite3ExpiredBlobAndInit checks a Blob whose row has changed when a
// second __init__ closes its database, which the Blob does not keep. CPython
// uses the freed database when it reads or closes the Blob.
func TestSqlite3ExpiredBlobAndInit(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
con = sqlite3.connect(':memory:', isolation_level=None)
con.execute('create table t(a)')
con.execute('insert into t values (zeroblob(10))')
blob = con.blobopen('t', 'a', 1, readonly=True)
con.execute('update t set a = zeroblob(20)')
t(blob.read)
con.__init__(':memory:')
t(blob.read)
t(blob.close)
t(con.execute, 'select 1')
`, `OperationalError query aborted
ProgrammingError Cannot operate on a closed blob.
None
[(1,)]
`)
}

// TestSqlite3StatementOfCall checks __call__ of a subclass of Connection that
// makes no statement.
func TestSqlite3StatementOfCall(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
class Connection(sqlite3.Connection):
    result = 5
    def __call__(self, sql):
        return super().__call__(sql) if self.result is None else self.result
con = Connection(':memory:')
for i, con.result in enumerate([5, 'select 1', con, sqlite3.Row, None]):
    t(con.execute, f'select {i}')
`, `TypeError Connection.__call__() must return a statement, not int
TypeError Connection.__call__() must return a statement, not str
TypeError Connection.__call__() must return a statement, not Connection
TypeError Connection.__call__() must return a statement, not type
[(4,)]
`)
}

// TestSqlite3FactoriesBeforeInit checks the factories of a Connection whose
// __init__ never ran.
func TestSqlite3FactoriesBeforeInit(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
con = sqlite3.Connection.__new__(sqlite3.Connection)
t(lambda: con.row_factory)
t(lambda: con.text_factory)
con.row_factory = con.text_factory = 5
print(con.row_factory, con.text_factory)
`, `ProgrammingError Base Connection.__init__ not called.
ProgrammingError Base Connection.__init__ not called.
5 5
`)
}

// TestSqlite3CollationRaisesInExecutemany checks executemany() with a
// collation that raises in a statement that succeeds. CPython calls __next__ of
// the parameters with the exception set, which is a SystemError.
func TestSqlite3CollationRaisesInExecutemany(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
con = sqlite3.connect(':memory:')
def collation(a, b): raise ZeroDivisionError('collation')
con.create_collation('c', collation)
con.execute('create table t(a collate c)')
con.execute('create index i on t(a)')
def parameters():
    for x in 'abc':
        print('next', x)
        yield x,
t(con.executemany, 'insert into t values (?)', parameters())
t(con.execute, 'select count(*) from t')
`, `next a
next b
ZeroDivisionError collation
[(2,)]
`)
}

// TestSqlite3CursorBeforeInit makes a cursor of a connection whose __init__
// never ran, where CPython 3.14 crashes.
func TestSqlite3CursorBeforeInit(t *testing.T) {
	checkRaisesHere(t, `
import sqlite3
con = sqlite3.Connection.__new__(sqlite3.Connection)
cursor = sqlite3.Cursor.__new__(sqlite3.Cursor)
for f in lambda: sqlite3.Cursor(con), lambda: cursor.__init__(con), cursor.fetchone, cursor.close:
    try: print(f())
    except Exception as e: print(type(e).__name__, e)
con.__init__(':memory:')
cursor.__init__(con)
print(cursor.execute('select 1').fetchall())
`, `ProgrammingError Base Connection.__init__ not called.
ProgrammingError Base Connection.__init__ not called.
ProgrammingError Base Cursor.__init__ not called.
ProgrammingError Base Connection.__init__ not called.
[(1,)]
`)
}
