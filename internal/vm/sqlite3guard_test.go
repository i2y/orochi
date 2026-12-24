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

// TestSqlite3TriggersInCompilation checks that a statement which a callback runs
// in the middle of a compilation leaves the triggers and the RETURNING clause of the
// first one alone. SQLite would go on with the triggers of the other table, and with
// a RETURNING clause that is freed.
func TestSqlite3TriggersInCompilation(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
con = sqlite3.connect(':memory:', isolation_level=None)
con.executescript("""create table t(a); create table u(a, b); create table log(x);
create trigger tt after insert on t begin insert into log values ('t'); end;
create trigger tu after insert on u begin insert into log values ('u'); end""")
def authorizer(action, *args):
    if todo and (first or action == sqlite3.SQLITE_FUNCTION): inner()
    return sqlite3.SQLITE_OK
def inner():
    rows.extend(con.execute(todo.pop()).fetchall())
    keep.extend(con.execute(f'select {i} union select 1') for i in range(50)) # in the memory of its clause
def run(statement, inner):
    global n
    n += 1
    todo.append(f'{inner} /* {n} */')
    r = con.execute(f'{statement} /* {n} */').fetchall() # compiled anew
    print(r, rows, *con.execute('select group_concat(x) from log').fetchone())
    con.execute('delete from log')
    rows.clear(); keep.clear()
todo, rows, keep, n = [], [], [], 0
con.set_authorizer(authorizer)
for first in True, False:
    for temp in 0, 1:
        if temp: con.executescript("""create temp trigger tv after insert on t begin insert into log values ('temp t'); end;
            create temp trigger uv after insert on u begin insert into log values ('temp u'); end""")
        run('insert into t values (abs(-1)) returning a', 'insert into u values (2, 3)')
        run('insert into t values (abs(-1)) returning a', 'insert into u values (2, 3) returning b, a')
        run('insert into t values (abs(-1)) returning a', 'insert into t values (5) returning a + 1')
        run('insert into t values (abs(-1))', 'insert into t values (5) returning a + 1')
        run('update t set a = abs(-2) returning a', 'insert into u values (2, 3) returning b')
        run('delete from t where abs(a) > 1 returning a', 'delete from u where a > 1 returning b')
        con.execute('delete from t'); con.execute('delete from u')
    con.executescript('drop trigger tv; drop trigger uv')
con.set_authorizer(None)
con.set_progress_handler(lambda: todo and inner(), 1)
run('insert into t values (abs(-1)) returning a', 'insert into t values (5) returning a + 1')
con.set_progress_handler(None, 1)
t(con.execute, 'pragma integrity_check')
`, `[(1,)] [] u,t
[(1,)] [(3, 2)] u,t
[(1,)] [(6,)] t,t
[] [(6,)] t,t
[(2,), (2,), (2,), (2,), (2,), (2,)] [(3,)] u
[(2,), (2,), (2,), (2,), (2,), (2,)] [(3,), (3,), (3,)] None
[(1,)] [] temp u,u,temp t,t
[(1,)] [(3, 2)] temp u,u,temp t,t
[(1,)] [(6,)] temp t,t,temp t,t
[] [(6,)] temp t,t,temp t,t
[(2,), (2,), (2,), (2,), (2,), (2,)] [(3,)] temp u,u
[(2,), (2,), (2,), (2,), (2,), (2,)] [(3,), (3,), (3,)] None
[(1,)] [] u,t
[(1,)] [(3, 2)] u,t
[(1,)] [(6,)] t,t
[] [(6,)] t,t
[(2,), (2,), (2,), (2,), (2,), (2,)] [(3,)] u
[(2,), (2,), (2,), (2,), (2,), (2,)] [(3,), (3,), (3,)] None
[(1,)] [] temp u,u,temp t,t
[(1,)] [(3, 2)] temp u,u,temp t,t
[(1,)] [(6,)] temp t,t,temp t,t
[] [(6,)] temp t,t,temp t,t
[(2,), (2,), (2,), (2,), (2,), (2,)] [(3,)] temp u,u
[(2,), (2,), (2,), (2,), (2,), (2,)] [(3,), (3,), (3,)] None
[(1,)] [(6,)] t,t
[('ok',)]
`)
}

// TestSqlite3FunctionsInCompilation checks that a callback cannot make another
// function of one that the statement calls while SQLite compiles it, or take away
// its collation. What it would call then is a function that needs, or lacks, the
// context of an aggregate, or none.
func TestSqlite3FunctionsInCompilation(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
class A:
    def step(self, *args): pass
    def finalize(self): return 'A'
    inverse = step
    value = finalize
def change():
    for change in ((con.create_aggregate, 'f', 1, A), (con.create_function, 'g', 1, str), (con.create_window_function, 'f', 1, A), (con.create_window_function, 'g', 1, None),
                   (con.create_function, 'sum', 1, str), (con.create_function, 'new', 1, str), (con.create_collation, 'c', None)):
        try: change[0](*change[1:])
        except sqlite3.OperationalError as e: errors.add(f'{change[0].__name__}: {e}')
        else: errors.add(f'{change[0].__name__}: made {change[1]}')
def call(*args):
    global n
    n -= 1
    if not n: change()
    return 0
for hook in 'set_authorizer', 'set_progress_handler':
    results, errors = set(), set()
    for q in ('select f(a), g(a) from t', 'select sum(a), f(a) from t group by a having g(a) > 1', 'select g(a) over (order by f(a)) from t', 'insert into t select f(a) from t returning f(a)',
              "insert into u values ('x'), ('y') returning b", "select b from u where b > 'a' order by b desc"):
        for i in range(1, 60):
            con = sqlite3.connect(':memory:', isolation_level=None)
            con.create_function('f', 1, abs); con.create_window_function('g', 1, A)
            con.create_collation('c', lambda a, b: (a > b) - (a < b))
            con.executescript("create table t(a); insert into t values (1), (2); create table u(b collate c unique); insert into u values ('v'), ('w')")
            n = i
            getattr(con, hook)(call, *[1] * (hook != 'set_authorizer'))
            try: results.add(str(con.execute(q).fetchall()))
            except sqlite3.OperationalError as e: errors.add(str(e)) # the collation went after the end of the statement
            n = 0
            getattr(con, hook)(None, *[1] * (hook != 'set_authorizer'))
            con.create_function('f', 1, str) # nothing is compiled any more
            assert con.execute('select f(1)').fetchall() == [('1',)]
            con.close()
    print(*sorted(errors), *sorted(results), sep='\n')
`, `create_aggregate: Error creating aggregate
create_collation: unable to delete/modify collation sequence due to active statements
create_function: Error creating function
create_window_function: database is locked
[('A',), ('A',)]
[('w',), ('v',)]
[('x',), ('y',)]
[(1, 'A')]
[(1, 1), (2, 2)]
[(1,), (2,)]
create_aggregate: Error creating aggregate
create_aggregate: made f
create_collation: made c
create_collation: unable to delete/modify collation sequence due to active statements
create_function: Error creating function
create_function: made g
create_function: made new
create_function: made sum
create_window_function: database is locked
create_window_function: made f
create_window_function: made g
[('A',), ('A',)]
[('w',), ('v',)]
[('x',), ('y',)]
[(1, 'A')]
[(1, 1), (2, 2)]
[(1,), (2,)]
`)
}

// TestSqlite3AuthorizerOffInCompilation checks a callback that takes the authorizer
// away. SQLite calls it once for every column of a table when it has found that there
// is one, and puts it back after an ALTER TABLE.
func TestSqlite3AuthorizerOffInCompilation(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
def call(*args):
    global n, off
    n -= 1
    if not n:
        try: con.set_authorizer(None)
        except sqlite3.ProgrammingError as e: seen.add(str(e))
        else: off = calls
    return 0
def authorizer(*args):
    global calls
    calls += 1
    return call()
for q in 'insert into t select * from tt', 'vacuum', 'alter table t rename column a to z', 'alter table t drop column b', 'delete from t', 'select f() from t':
    for kind in ('authorizer', 'progress handler') if 'f()' not in q else ('function',):
        seen = set()
        for i in [*range(1, 60), *range(60, 600, 9)]:
            con = sqlite3.connect(':memory:', isolation_level=None)
            con.executescript('create table t(a, b, c); create table tt(a, b, c); insert into tt values (1, 2, 3); insert into t values (4, 5, 6)')
            calls, off, n = 0, None, i
            con.set_authorizer(authorizer if kind == 'authorizer' else lambda *args: 0)
            if kind == 'progress handler': con.set_progress_handler(call, 1)
            if kind == 'function': con.create_function('f', 0, call)
            seen.add(str(con.execute(q).fetchall()))
            assert off is None or off == calls, (q, off, calls)
            con.set_progress_handler(None, 0)
            seen.add(str(con.execute('select count(*) from t').fetchall()))
            con.set_authorizer(lambda *args: sqlite3.SQLITE_DENY)
            try: con.execute('select 1 from t')
            except sqlite3.DatabaseError as e: seen.add(str(e))
            con.set_authorizer(None)
            assert con.execute('select 1 from t limit 1').fetchall() in ([(1,)], []) and con.execute('pragma integrity_check').fetchall() == [('ok',)]
            con.close()
            if n > 0: break
        print(kind, q, *sorted(seen), sep='\n    ')
`, `authorizer
    insert into t select * from tt
    [(2,)]
    []
    not authorized
progress handler
    insert into t select * from tt
    [(2,)]
    []
    not authorized
authorizer
    vacuum
    A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    [(1,)]
    []
    not authorized
progress handler
    vacuum
    A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    [(1,)]
    []
    not authorized
authorizer
    alter table t rename column a to z
    [(1,)]
    []
    not authorized
progress handler
    alter table t rename column a to z
    A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    [(1,)]
    []
    not authorized
authorizer
    alter table t drop column b
    [(1,)]
    []
    not authorized
progress handler
    alter table t drop column b
    A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    [(1,)]
    []
    not authorized
authorizer
    delete from t
    [(0,)]
    []
    not authorized
progress handler
    delete from t
    [(0,)]
    []
    not authorized
function
    select f() from t
    [(0,)]
    [(1,)]
    not authorized
`)
}

// TestSqlite3CallbackInVirtualTable checks what a callback may do while SQLite makes
// or uses a virtual table, whose module runs statements that call it. It may do nothing
// with the connection then: SQLite uses the parsed table until the module has made it,
// a rollback takes away the list of the modules in the transaction that one just begins,
// and a module does not expect to be used in the middle of its work.
func TestSqlite3CallbackInVirtualTable(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
def call(*args):
    global n
    n -= 1
    if not n:
        try: con.execute(act).fetchall()
        except sqlite3.Error as e: errors.add(f'{type(e).__name__}: {e}')
        else: errors.add('no error')
    return 0
for act in 'pragma temp_store=1', 'pragma writable_schema=reset', 'rollback', 'drop table t', 'insert into t values (2)', 'select a from t':
    for hook in 'set_authorizer', 'set_progress_handler':
        errors, rows = set(), set()
        for q, use in (('create virtual table v using fts5(x)', "insert into v values ('a b'); select 1"), ('create virtual table v using rtree(id, a, b)', 'insert into v values (1, 2, 3)'),
                       ("insert into ft values ('a c')", "create view v as select x from ft where ft match 'a'"), ("select * from ft where ft match 'a' order by rank", "create view v as select x from ft where ft match 'a'"), ('delete from rt where a > 1', 'create view v as select * from rt')):
            for i in [*range(1, 30), *range(30, 300, 7)]:
                con = sqlite3.connect(':memory:', isolation_level=None)
                con.executescript('''create table t(a); insert into t values (1); create temp table tt(a);
                    create virtual table ft using fts5(x); insert into ft values ('a b'), ('b'); create virtual table rt using rtree(id, a, b); insert into rt values (1, 1, 1), (2, 2, 2)''')
                n = i
                getattr(con, hook)(call, *[1] * (hook != 'set_authorizer'))
                try: con.execute(q)
                except sqlite3.DatabaseError as e: errors.add(f'create: {e}')
                n = 0
                getattr(con, hook)(None, *[1] * (hook != 'set_authorizer'))
                try: con.executescript(use); rows.add(str(con.execute('select * from v').fetchall()))
                except sqlite3.DatabaseError as e: errors.add(f'use: {e}')
                assert con.execute('pragma integrity_check').fetchall() == [('ok',)]
                con.close()
        print(act, hook, *sorted(errors), *sorted(rows), sep='\n    ')
`, `pragma temp_store=1
    set_authorizer
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    no error
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
pragma temp_store=1
    set_progress_handler
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    create: SQL logic error
    no error
    use: no such table: v
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
pragma writable_schema=reset
    set_authorizer
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    no error
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
pragma writable_schema=reset
    set_progress_handler
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    create: abort due to ROLLBACK
    no error
    use: no such table: v
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
rollback
    set_authorizer
    OperationalError: cannot rollback - no transaction is active
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
rollback
    set_progress_handler
    OperationalError: cannot rollback - no transaction is active
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
drop table t
    set_authorizer
    OperationalError: database schema is locked
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
drop table t
    set_progress_handler
    OperationalError: database table is locked
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    no error
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
insert into t values (2)
    set_authorizer
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    no error
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
insert into t values (2)
    set_progress_handler
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    no error
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
select a from t
    set_authorizer
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    no error
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
select a from t
    set_progress_handler
    ProgrammingError: A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
    no error
    [('a b',), ('a c',)]
    [('a b',)]
    [(1, 1.0, 1.0)]
    [(1, 2.0, 3.0)]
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

// TestSqlite3CallbackInVacuum has callbacks that ignore the ATTACH of a VACUUM,
// or change the list of databases while it runs.
func TestSqlite3CallbackInVacuum(t *testing.T) {
	checkRaisesHere(t, `
import sqlite3
def t(f, *args):
    try: r = f(*args)
    except Exception as e: print(type(e).__name__, e)
    else: print(r.fetchall() if isinstance(r, sqlite3.Cursor) else r)
con = sqlite3.connect(':memory:', isolation_level=None)
def collation(a, b):
    if acts: t(con.execute, acts.pop())
    return (a > b) - (a < b)
acts = []
con.create_collation('c', collation)
con.executescript("create table t(a text collate c); create index i on t(a); insert into t values ('x'), ('y'), ('z')")
con.set_authorizer(lambda action, *args: sqlite3.SQLITE_IGNORE if action == sqlite3.SQLITE_ATTACH else sqlite3.SQLITE_OK)
t(con.execute, 'vacuum')
t(con.execute, "attach ':memory:' as m")
con.set_authorizer(None)
acts += ["attach ':memory:' as m", "attach ':memory:' as m", 'create table u(a)', 'select 1']
while acts: t(con.execute, 'vacuum')
def progress():
    global calls
    calls += 1
    if calls == n:
        try: con.execute("attach ':memory:' as m")
        except sqlite3.Error as e: errors.add(str(e))
        else: attached.append(n)
n = 0
errors, attached = set(), []
while True:
    n += 1; calls = 0
    con.set_progress_handler(progress, 1)
    con.execute('vacuum')
    con.set_progress_handler(None, 1)
    if attached[-1:] == [n]: con.execute('detach m')
    if calls < n: break
print(n > 50, *sorted(errors), len(attached) < 5)
t(con.execute, 'select a from t')
t(con.execute, 'pragma database_list')
t(con.execute, 'pragma integrity_check')
`, `DatabaseError authorization denied
[]
ProgrammingError A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
ProgrammingError A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
[]
ProgrammingError A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
ProgrammingError A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.
[]
True A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table. True
[('x',), ('y',), ('z',)]
[(0, 'main', '')]
[('ok',)]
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

// TestSqlite3BackupAtOnce checks that a backup in one step, the default, leaves
// both connections usable for other threads and for its progress callback, and
// that backups in opposite directions work at the same time.
func TestSqlite3BackupAtOnce(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
import threading
def make(n):
    con = sqlite3.connect(':memory:', isolation_level=None, check_same_thread=False)
    con.execute('create table t(a)')
    con.executemany('insert into t values (?)', [('x' * 500,)] * n)
    return con
a, b = make(100), make(100)
errors, reads, stop = [], 0, False
def read():
    global reads
    while not stop:
        try:
            if b.execute('select count(*) from t').fetchall() == [(100,)]: reads += 1
        except Exception as e: errors.append(e)
def copy(x, y):
    try:
        for i in range(50): x.backup(y)
    except Exception as e: errors.append(e)
reader = threading.Thread(target=read)
reader.start()
try:
    while not errors and reads < 50:
        try: a.backup(b)
        except sqlite3.OperationalError as e:
            # The reader is between execute() and fetchall().
            if str(e) != 'destination database is in use': raise
finally: stop = True
reader.join()
print(errors)
threads = [threading.Thread(target=copy, args=args) for args in ((a, b), (b, a))]
for thread in threads: thread.start()
for thread in threads: thread.join()
print(errors)
def progress(*args):
    print(args[0], args[1])
    t(b.execute, 'select count(*) from t')
make(10).backup(b, progress=progress)
def progress(*args): 1 / 0
t(make(20).backup, b, progress=progress)
t(b.execute, 'select count(*) from t')
t(b.execute, 'pragma integrity_check')
b.execute('begin')
b.execute('delete from t')
t(a.backup, b)
t(a.backup, b, name='none')
b.execute('rollback')
t(a.backup, b, name='none')
`, `[]
[]
101 0
[(10,)]
ZeroDivisionError division by zero
[(20,)]
[('ok',)]
OperationalError destination database is in use
OperationalError unknown database none
OperationalError unknown database none
`)
}

// TestSqlite3BackupAtOnceAndCallback checks a backup in one step while a
// callback of either connection, in another thread, uses the other one.
func TestSqlite3BackupAtOnceAndCallback(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
import threading
def make():
    con = sqlite3.connect(':memory:', isolation_level=None, check_same_thread=False)
    con.execute('create table t(a)')
    con.execute('insert into t values (1)')
    return con
a, b = make(), make()
for con, other in (a, b), (b, a):
    started = threading.Event()
    def f():
        started.set()
        for i in range(200): other.execute('select a from t').fetchall()
        return 5
    con.create_function('f', 0, f)
    def run():
        try: t(con.execute, 'select f()')
        finally: started.set()
    thread = threading.Thread(target=run)
    thread.start()
    started.wait()
    while thread.is_alive():
        try: a.backup(b)
        except sqlite3.OperationalError as e:
            if str(e) != 'destination database is in use': raise
    thread.join()
t(b.execute, 'select a from t')
`, `[(5,)]
[(5,)]
[(1,)]
`)
}

// TestSqlite3BackupTargetInThreads starts backups to a connection while other
// threads run statements with it: a backup waits for the calls that are on
// their way into SQLite, and the later ones raise.
func TestSqlite3BackupTargetInThreads(t *testing.T) {
	const prelude = `
import sqlite3, sys, threading, time
def backup(source, target, **options):
    source.backup(target, **options)
def close(target):
    target.close()
def until_in(f, thread):
    # Until thread is in the line of f, where others run only while it waits, or has ended.
    while thread.is_alive():
        frame = sys._current_frames().get(thread.ident)
        if frame and frame.f_code is f.__code__ and frame.f_lineno == frame.f_code.co_firstlineno + 1: break
        time.sleep(0.001)
`
	checkSameAsCPython(t, prelude+`
source = sqlite3.connect(':memory:', isolation_level=None)
source.executescript('create table t(a); insert into t values (1), (2)')
target = sqlite3.connect(':memory:', isolation_level=None, check_same_thread=False)
# A statement of another thread is in progress.
started = threading.Event()
def f():
    started.set()
    until_in(backup, threading.main_thread())
    return 5
target.create_function('f', 0, f)
rows = []
thread = threading.Thread(target=lambda: rows.append(target.execute('select f()').fetchall()))
thread.start()
started.wait()
print(backup(source, target), target.execute('select * from t').fetchall())
thread.join()
print(rows)
# A statement of this thread is in progress.
target = sqlite3.connect(':memory:', isolation_level=None)
def f():
    print(source.backup(target))
    return 6
target.create_function('f', 0, f)
print(target.execute('select f()').fetchall(), target.execute('select * from t').fetchall())
`)
	checkRaisesHere(t, prelude+`
source = sqlite3.connect(':memory:', isolation_level=None)
source.execute('create table t(a)')
source.executemany('insert into t values (?)', [('x' * 600,)] * 100)
target = sqlite3.connect(':memory:', isolation_level=None, check_same_thread=False)
others, backups = set(), 0
def run(f):
    # The first backup can come late on a busy machine.
    while time.monotonic() < end or not backups and time.monotonic() < end + 120:
        try: f()
        except sqlite3.Error: pass # the target is in use, or empty
        except Exception as e: others.add(repr(e))
end = time.monotonic() + 1.5
threads = [threading.Thread(target=run, args=(f,)) for f in (
    lambda: target.execute('select count(*) from t').fetchall(), lambda: target.executescript('select 1; select a from t'),
    lambda: target.executemany('insert into t values (?)', iter([(1,), (2,)])), lambda: target.serialize())]
for thread in threads: thread.start()
def in_steps():
    global backups
    source.backup(target, pages=1, progress=lambda *args: None)
    backups += 1
run(in_steps)
for thread in threads: thread.join()
print(backups > 0, others, target.execute('pragma integrity_check').fetchall())

# Statements that are compiled for a target without a schema.
def read(target):
    while not stop:
        try: target.execute('select count(*) from t').fetchall()
        except sqlite3.Error: pass
        except Exception as e: others.add(repr(e))
new, end = None, time.monotonic() + 2
while not new or time.monotonic() < end:
    new = sqlite3.connect(':memory:', isolation_level=None, check_same_thread=False)
    stop = False
    threads = [threading.Thread(target=read, args=(new,)) for i in range(4)]
    for thread in threads: thread.start()
    try:
        for i in range(10):
            try: source.backup(new, pages=7)
            except sqlite3.Error: pass # a statement reads the target
    finally: stop = True
    for thread in threads: thread.join()
print(others, new.execute('pragma integrity_check').fetchall())

# Backups in both directions.
one = sqlite3.connect(':memory:', isolation_level=None, check_same_thread=False)
source.backup(one)
end = time.monotonic() + 0.5
threads = [threading.Thread(target=run, args=(f,)) for f in (
    lambda: one.backup(target), lambda: target.backup(one), lambda: one.backup(target, pages=1), lambda: target.backup(one, pages=1))]
for thread in threads: thread.start()
for thread in threads: thread.join()
print(others, one.execute('pragma integrity_check').fetchall())

# Another thread closes the target while the backup waits for a call.
target = sqlite3.connect(':memory:', isolation_level=None, check_same_thread=False)
started = threading.Event()
def f():
    started.set()
    closer.join()
target.create_function('f', 0, f)
def closes():
    until_in(backup, threading.main_thread())
    close(target)
closer = threading.Thread(target=closes)
closer.start()
caller = threading.Thread(target=lambda: target.execute('select f()'))
caller.start()
started.wait()
try: print(backup(source, target, pages=1))
except sqlite3.Error as e: print(type(e).__name__, e)
caller.join()
source.backup(one, pages=1)
`, `True set() [('ok',)]
set() [('ok',)]
set() [('ok',)]
ProgrammingError Cannot operate on a closed database.
`)
}

// TestSqlite3BackupTargetReads checks a backup in several steps to a connection
// with a cursor over a temporary or an attached database, which the progress
// callback uses. CPython crashes in the step after it.
func TestSqlite3BackupTargetReads(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
source = sqlite3.connect(':memory:', isolation_level=None)
source.execute('create table t(a)')
source.executemany('insert into t values (?)', [('x' * 600,)] * 50)
results = []
for schema in 'temp', 'other':
    for use in (lambda: cur[0].fetchone(), lambda: cur[0].fetchall(), lambda: cur[0].close(), lambda: cur.clear()):
        target = sqlite3.connect(':memory:', isolation_level=None)
        target.execute("attach ':memory:' as other")
        target.execute('create table %s.x(a)' % schema)
        target.executemany('insert into %s.x values (?)' % schema, [(1,), (2,), (3,)])
        cur = [target.execute('select a from %s.x' % schema)]
        cur[0].fetchone()
        try: source.backup(target, pages=2, progress=lambda *args: use())
        except sqlite3.OperationalError as e: results.append((str(e), e.sqlite_errorname))
        cur[0].fetchall()
        source.backup(target, pages=2, progress=lambda *args: use())
        results += target.execute('select count(*) from t')
print(results == [('destination database is in use', 'SQLITE_ERROR'), (50,)] * 8)
# The end of deserialize() can start a backup.
class Buffer:
    def __buffer__(self, flags): return memoryview(data)
    def __release_buffer__(self, view): print(source.backup(target, pages=1))
data = source.serialize()
target.deserialize(Buffer())
# A cursor that reads no database can go on.
target = sqlite3.connect(':memory:', isolation_level=None)
cur = target.execute('values (1), (2), (3)')
source.backup(target, pages=30, progress=lambda *args: print(cur.fetchone()))
print(target.execute('select count(*) from t').fetchall())
`, "True\nNone\n(1,)\n[(50,)]\n")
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

// TestSqlite3SecondInitWithoutAutocommit checks a second __init__ of a
// connection with autocommit=False, which rolls back and closes the first one.
func TestSqlite3SecondInitWithoutAutocommit(t *testing.T) {
	checkSameAsCPython(t, `
import os, sqlite3, tempfile
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'a.db')
    con = sqlite3.connect(path, autocommit=False)
    con.execute('create table t(a)')
    con.commit()
    for autocommit in False, True, False, sqlite3.LEGACY_TRANSACTION_CONTROL:
        con.execute('insert into t values (1)')
        con.__init__(path, autocommit=autocommit)
        print(con.autocommit, con.in_transaction, con.execute('select * from t').fetchall())
    con.close()
`)
	// The callbacks are those of the first __init__. CPython crashes, or raises
	// DatabaseError with the authorizer.
	checkRaisesHere(t, sqliteGuardPrologue+`
def callback(*args):
    print('callback', args)
    con.__init__(':memory:')
for name, args in ('set_trace_callback', ()), ('set_progress_handler', (1,)), ('set_authorizer', ()):
    con = sqlite3.connect(':memory:', autocommit=False)
    getattr(con, name)(callback, *args)
    con.__init__(':memory:', autocommit=False)
    t(con.execute, 'select 1')
`, "[(1,)]\n[(1,)]\n[(1,)]\n")
}

// TestSqlite3BlobOpenAndClose checks blobopen() while another thread closes the
// connection. In CPython close() waits for the end of the call.
func TestSqlite3BlobOpenAndClose(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
import os, tempfile, threading
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'a.db')
    con = sqlite3.connect(path)
    con.executescript('create table t(a); insert into t values (zeroblob(10))')
    con.close()
    con = sqlite3.connect(path, check_same_thread=False)
    threads = []
    def progress():
        if not threads:
            threads.append(threading.Thread(target=con.close))
            threads[0].start()
            threads[0].join()
    con.set_progress_handler(progress, 1)
    t(con.blobopen, 't', 'a', 1)
    t(con.blobopen, 't', 'a', 1)
`, `InterfaceError bad parameter or other API misuse
ProgrammingError Cannot operate on a closed database.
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

// TestSqlite3CallbackEmptyStatements checks that an authorizer cannot change
// the schema with a statement that follows empty ones or a byte order mark,
// which SQLite skips, or with a PRAGMA.
func TestSqlite3CallbackEmptyStatements(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
con = sqlite3.connect(':memory:')
con.executescript('create table t(a); create index i on t(a); insert into t values (1)')
acts = [';drop table t', '\ufeffdrop table t', '; ;-- comment\n;/* */\ufeff; drop index i',
        'pragma schema_version = 9', 'pragma optimize(0x10002)', ';;select a from t']
def authorizer(*args):
    if acts:
        con.set_authorizer(None)
        t(con.execute, acts.pop(0))
    return sqlite3.SQLITE_OK
while acts:
    con.set_authorizer(authorizer)
    t(con.execute, f'select a, {len(acts)} from t where a > 0')
con.set_authorizer(None)
t(con.execute, ';drop table t')
`, `OperationalError database schema is locked
[(1, 6)]
OperationalError database schema is locked
[(1, 5)]
OperationalError database schema is locked
[(1, 4)]
OperationalError database schema is locked
[(1, 3)]
OperationalError database schema is locked
[(1, 2)]
[(1,)]
[(1, 1)]
[]
`)
}

// TestSqlite3PlannerCallbacks checks a collation and a deterministic function
// that use their connection after another connection changed the schema. The
// planner calls them with the samples of ANALYZE, in the middle of the
// compilation of a statement.
func TestSqlite3PlannerCallbacks(t *testing.T) {
	checkRaisesHere(t, sqliteGuardPrologue+`
import os, tempfile
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'a.db')
    con = sqlite3.connect(path, isolation_level=None)
    other = sqlite3.connect(path, isolation_level=None)
    kind = None
    calls = 0
    def act(k):
        global kind, calls
        if k != kind: return
        kind = None
        calls += 1
        other.execute(f'create table n{calls}(a, b, c, d)')
        try: con.execute('select count(*) from t').fetchall()
        except sqlite3.OperationalError as e: errors.add(str(e))
        for i in range(20): con.execute(f'select {i}, "{"z" * i * 13}" as q').fetchall()
        kind = k
    def collation(a, b):
        act('collation')
        return (a > b) - (a < b)
    def function(x):
        act('function')
        return x
    con.create_collation('c', collation)
    con.create_function('f', 1, function, deterministic=True)
    con.executescript('create table t(a text collate c, b); create index i on t(a, b); create table l(m)')
    for i in range(6):
        con.execute(f'create trigger u{i} after update on t begin insert into l values (new.a || {i}); end')
    con.executemany('insert into t values (?, ?)', [('k%04d' % (i % 200), i) for i in range(600)])
    con.execute('analyze')
    errors = set()
    for kind in 'collation', 'function':
        k, calls = kind, 0
        for i in range(3):
            con.execute(f"explain update t set b = {i} /* {k} */ where a > f('k0100') and a < 'k0150'").fetchall()
        kind = None
        print(k, calls > 0, errors)
        for i in range(calls): other.execute(f'drop table n{i + 1}')
    t(con.execute, "update t set b = 0 where a > f('k0100') and a < 'k0150'")
    t(con.execute, 'select count(*) from l')
    con.close()
    other.close()
`, `collation True {'database schema has changed'}
function True {'database schema has changed'}
[]
[(882,)]
`)
}

// TestSqlite3CallbackAfterThreads: a function of the program can use its connection
// after many statements of threads that share the connection, and is refused where
// SQLite runs a statement of its own, as before.
func TestSqlite3CallbackAfterThreads(t *testing.T) {
	checkRaisesHere(t, `
import sqlite3, threading
con = sqlite3.connect(':memory:', isolation_level=None, check_same_thread=False)
con.executescript("""create table t(a); insert into t values (1), (2);
    create virtual table f using fts5(x); insert into f values ('a b'), ('a')""")
con.create_function('f', 1, lambda x: con.execute('select ? + 1', (x,)).fetchone()[0])
def use():
    """How often each of two callbacks can use the connection."""
    allowed, refused, busy = 0, 0, False
    for i in range(5):
        try: allowed += con.execute('select sum(f(a)) from t').fetchone() == (5,)
        except sqlite3.Error as e: print(e)
    def handler():
        nonlocal refused, busy
        if not busy:
            busy = True
            try: con.execute('select 2').fetchall()
            except sqlite3.ProgrammingError: refused += 1
            busy = False
        return 0
    con.set_progress_handler(handler, 1)
    con.execute("select * from f where f match 'a' order by rank").fetchall()
    con.set_progress_handler(None, 0)
    return allowed, refused
def work():
    for i in range(3000): con.execute('select a from t').fetchall()
use() # what is made once
before = use()
threads = [threading.Thread(target=work) for i in range(8)]
for thread in threads: thread.start()
for thread in threads: thread.join()
print(before[0], before[1] > 0, use() == before)
con.close()
`, `5 True True
`)
}
