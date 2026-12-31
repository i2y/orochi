//go:build (darwin || linux) && !orochi_nosqlite

package vm

import "testing"

// sqliteDroppedPrelude starts the programs of this file: table(path) makes a
// database with three rows and first(con) reads one of them through a cursor
// that it drops, which has rows left.
const sqliteDroppedPrelude = droppedPrelude + `
import sqlite3
def table(name, **k):
    con = sqlite3.connect(P(name), timeout=0.2, **k)
    con.execute("create table t(a)"); con.execute("insert into t values (1), (2), (3)"); con.commit()
    return con
def first(con): return con.execute("select a from t").fetchone()
def count(con): return con.execute("select count(*) from t").fetchall()
def insert(con): con.execute("insert into t values (9)"); con.commit()
`

// TestSQLiteDroppedCursorLocks checks that a cursor that the program dropped
// with rows left is in the way of nothing: neither of another connection or
// process nor of a statement or a call that needs the database for itself.
func TestSQLiteDroppedCursorLocks(t *testing.T) {
	checkSameAsCPython(t, sqliteDroppedPrelude+`
a = table("a"); b = sqlite3.connect(P("a"), timeout=0.2)
first(a); show("other connection", lambda: insert(b))
for row in a.execute("select a from t"): break
del row
show("loop left", lambda: insert(b))
first(a); show("script", lambda: b.executescript("insert into t values (5); insert into t values (6);") and None)
first(a); show("many", lambda: (b.executemany("insert into t values (?)", [(1,), (2,)]), b.commit()) and None)
show("count", lambda: count(b))
first(a); show("drop", lambda: a.execute("drop table t") and None)
a = table("b", isolation_level=None)
first(a); show("vacuum", lambda: a.execute("vacuum") and None)
a.execute("attach ':memory:' as m"); a.execute("create table m.u(a)"); a.execute("insert into m.u values (1), (2)")
a.execute("select a from m.u").fetchone(); show("detach", lambda: a.execute("detach m") and None)
a.create_function("f", 0, lambda: 1); first(a); show("function", lambda: a.create_function("f", 0, lambda: 2))
a.create_collation("c", lambda x, y: 0); first(a); show("collation", lambda: a.create_collation("c", None))
first(a); show("journal", lambda: a.execute("pragma journal_mode=wal").fetchall())
a = table("c"); b = table("d")
first(b); show("backup", lambda: a.backup(b)); first(a); show("backup from", lambda: a.backup(b))
data = a.serialize(); first(a); show("deserialize", lambda: a.deserialize(data))
import subprocess
a = table("e"); first(a)
show("sqlite3 of a process", lambda: subprocess.run(["/usr/bin/true"]).returncode); show("then", lambda: insert(sqlite3.connect(P("e"), timeout=0.2)))
a = table("f"); b = sqlite3.connect(P("f"), timeout=0.2, isolation_level=None)
def returning(con): return con.execute("insert into t values (7), (8) returning a, a + 1").fetchall()
first(a); show("returning", lambda: returning(b)); show("count", lambda: count(b))
def update(con): return con.execute("update t set a = 0 where a > 6 returning a").fetchone()
first(a); show("update returning", lambda: update(b)); show("changes", lambda: (b.total_changes, count(a)))
live = a.execute("select a from t"); live.fetchone()
show("returning live", lambda: returning(b)); live.close(); show("count", lambda: count(b))
a = sqlite3.connect(P("e")); live = a.execute("select a from t"); live.fetchone()
b = sqlite3.connect(P("e"), timeout=0.1); show("live", lambda: insert(b)); live.close(); b.rollback(); show("closed", lambda: insert(b))
`)
}

// TestSQLiteDroppedCursorTimeout checks that the timeout of a connection is
// what the program set, also while a dropped cursor may have a lock.
func TestSQLiteDroppedCursorTimeout(t *testing.T) {
	checkSameAsCPython(t, sqliteDroppedPrelude+`
a = table("a")
def timeout(): return a.execute("pragma busy_timeout").fetchall()
show("timeout", timeout); first(a); show("dropped", timeout)
first(a); a.execute("PRAGMA Busy_Timeout = 300").fetchall(); show("set", timeout)
first(a); a.executescript("pragma busy_timeout = 400"); show("script", timeout)
first(a); a.execute("pragma busy_timeout = 0").fetchall(); show("zero", timeout)
a.execute("pragma busy_timeout = 500").fetchall(); first(a); insert(a); show("kept", timeout)
`)
}

// TestSQLiteDroppedDescriptors checks that sqlite3.connect() closes what the
// program dropped when no file descriptor is left.
func TestSQLiteDroppedDescriptors(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the orochi binary")
	}
	checkProgramSameAsCPython(t, newOrochiExecutable(t), `
import os, resource, sqlite3, tempfile
resource.setrlimit(resource.RLIMIT_NOFILE, (64, resource.getrlimit(resource.RLIMIT_NOFILE)[1]))
with tempfile.TemporaryDirectory() as d:
    p = os.path.join(d, "a")
    for i in range(200):
        con = sqlite3.connect(p); con.execute("create table if not exists t(a)"); con.close()
        open(p)
    print("done")
`, 1)
}

// TestSQLiteDroppedCursorSnapshot checks that a statement reads the newest
// data of a database in WAL mode after the program dropped a cursor with rows
// left, which keeps an old snapshot, and that a live cursor keeps it.
func TestSQLiteDroppedCursorSnapshot(t *testing.T) {
	checkSameAsCPython(t, sqliteDroppedPrelude+`
a = table("a", isolation_level=None); a.execute("pragma journal_mode=wal").fetchall()
b = sqlite3.connect(P("a"), timeout=0.2, isolation_level=None)
for i in range(3):
    first(a); insert(b); show("count", lambda: count(a))
first(a); insert(b); show("write", lambda: insert(a)); show("count", lambda: count(b))
c = sqlite3.connect(P("a"), timeout=0.2)
first(c); insert(b); show("begin", lambda: insert(c)); show("count", lambda: count(b))
first(c); insert(b); show("script", lambda: c.executescript("create table n as select count(*) from t") and None)
show("copied", lambda: b.execute("select * from n").fetchall())
live = a.execute("select a from t"); live.fetchone(); insert(b)
show("live", lambda: count(a)); live.close(); show("closed", lambda: count(a))
`)
}

// TestSQLiteDroppedBlob checks that what the program wrote to a Blob that it
// dropped is in the database for the next statement and after the connection
// is closed.
func TestSQLiteDroppedBlob(t *testing.T) {
	checkSameAsCPython(t, sqliteDroppedPrelude+`
a = sqlite3.connect(P("a"), timeout=0.2)
a.execute("create table b(x)"); a.execute("insert into b values (zeroblob(5))"); a.commit()
b = sqlite3.connect(P("a"), timeout=0.2)
def value(con): return con.execute("select x from b").fetchall()
a.blobopen("b", "x", 1).write(b"abc"); show("same", lambda: value(a)); show("other", lambda: value(b))
a.blobopen("b", "x", 1).write(b"xyz"); show("other first", lambda: value(b))
def both():
    c = a.execute("select x from b, (select 1 union select 2)"); c.fetchone(); a.blobopen("b", "x", 1).write(b"new")
both(); show("with a cursor", lambda: value(b))
a.blobopen("b", "x", 1).write(b"end"); a.close(); show("closed", lambda: value(b))
`)
}

// TestSQLiteCloseWithCursors checks that closing a connection closes the
// database, whatever cursors are left: other connections can write, and the
// database file of a database in WAL mode has all commits.
func TestSQLiteCloseWithCursors(t *testing.T) {
	checkSameAsCPython(t, sqliteDroppedPrelude+`
a = table("a"); first(a); a.close()
show("write", lambda: insert(sqlite3.connect(P("a"), timeout=0.2)))
a = table("b", isolation_level=None); a.execute("pragma journal_mode=wal").fetchall()
insert(a); first(a); a.close()
show("files", lambda: sorted(n for n in os.listdir(D) if n.startswith("b")))
shutil.copy(P("b"), P("c")); show("copy", lambda: count(sqlite3.connect(P("c"))))
a = table("d"); first(a); a.__init__(P("d"), timeout=0.2); insert(sqlite3.connect(P("d"), timeout=0.2)); show("again", lambda: count(a))
`)
	// A cursor that is alive keeps the database open in CPython until the
	// program drops it; here it does not, and it cannot be used either.
	checkSameAsCPython(t, sqliteDroppedPrelude+`
a = table("a"); c = a.execute("select a from t"); c.fetchone(); a.close()
show("fetch", c.fetchone); show("close", c.close)
`)
}

// TestSQLiteDroppedCursorFinalizerCloses checks that a finalizer that closes
// the connection, run by the collection that a statement of the connection
// starts, leaves an exception and not a crash.
func TestSQLiteDroppedCursorFinalizerCloses(t *testing.T) {
	out, errOut, status := runOrochi(`
import sqlite3, tempfile, os
class Closes:
    def __init__(self, con): self.con = con
    def __del__(self): self.con.close()
calls = [
    lambda a: a.execute("drop table t"),
    lambda a: a.executescript("drop table t; select 1"),
    lambda a: a.create_function("f", 0, lambda: 2),
    lambda a: a.execute("vacuum"),
    lambda a: a.executemany("insert into t values (?)", [(1,), (2,)]),
    lambda a: a.execute("insert into t values (1) returning a"),
]
def closed(p, call):
    a = sqlite3.connect(p, isolation_level=None, timeout=0.1)
    a.execute("pragma journal_mode=wal").fetchall()
    a.create_function("f", 0, lambda: 1)
    a.execute("create table t(a)"); a.execute("insert into t values (1), (2), (3)")
    b = sqlite3.connect(p, isolation_level=None)
    # Dropped at once: a collection between two drops would leave the call
    # no dropped cursor, and so no reason to collect.
    dropped = [a.execute("select a from t"), Closes(a)]
    dropped[0].fetchone()
    b.execute("insert into t values (4)")
    # Not left to the finalizer of b, which the call of the next database would run
    # first: on a slow disk it takes more than slowFinalizer.
    b.close()
    del dropped
    try: call(a)
    except sqlite3.ProgrammingError as e: return e
with tempfile.TemporaryDirectory() as d:
    for i, call in enumerate(calls):
        # After a finalizer that took slowFinalizer the call leaves the others for later,
        # and goes on. A busy machine can make any of them that slow, but not each time.
        for n in range(20):
            e = closed(os.path.join(d, f"{i}-{n}"), call)
            if e: break
        print(i, e or "done")
`)
	want := ""
	for _, n := range []string{"0", "1", "2", "3", "4", "5"} {
		want += n + " Cannot operate on a closed database.\n"
	}
	if status != 0 || errOut != "" || out != want {
		t.Errorf("status %d, stdout %q, want %q\nstderr: %s", status, out, want, errOut)
	}
}

// TestSQLiteStatementInUse checks that a statement that a call uses without
// the GIL, as the release of a dropped cursor does, is finalized at the end of
// the call and not by a close() of the connection in another thread.
func TestSQLiteStatementInUse(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import sqlite3
con = sqlite3.connect(':memory:')
cur = con.execute('select 1 union select 2')
`); err != "" {
		t.Fatal(err)
	}
	s := sqliteCursorCAST(g.get("cur")).statement.sqliteStmtState
	st := sqliteStmtUse(s)
	if err := g.run(g.ts, "con.close()"); err != "" {
		t.Fatal(err)
	}
	if s.st != st {
		t.Error("close() finalized the statement")
	} else if rc := sqliteStmtReset(g.ts, s); rc != 0 || s.st != st {
		t.Errorf("reset: %d", rc)
	}
	sqliteStmtUnuse(g.ts, s)
	if s.st != 0 || len(s.set.m) != 0 {
		t.Error("the statement is not finalized after its use")
	}
}

// TestSQLiteCloseWithDroppedGenerator checks that closing a connection closes
// the generators that the program dropped and that have one of its cursors,
// before, so that they say nothing, and leaves the others alone.
func TestSQLiteCloseWithDroppedGenerator(t *testing.T) {
	for name, src := range map[string]string{
		"dbm": `
import dbm.sqlite3
for i in range(3):
    db = dbm.sqlite3.open(P("a"), "c"); db["a"] = "1"; db["b"] = "2"
    print(len(next(iter(db)))); db.close()
`,
		"shelve": `
import shelve
s = shelve.open(P("s")); s["a"] = 1; s["b"] = 2
print(len(next(iter(s)))); print(len(next(iter(s.dict)))); print(s.popitem()[1] in (1, 2)); s.close()
`,
		"generator": `
import sqlite3
from contextlib import closing
con = sqlite3.connect(":memory:")
con.executescript("create table t(a); insert into t values (1), (2), (3)")
def rows():
    with closing(con.execute("select a from t")) as cu:
        for r in cu: yield r
def outer():
    try: yield from rows()
    finally: out.append("closed")
out = []; print(next(rows()), next(outer())); con.close()
print(out)
`,
		"alive": `
import sqlite3
from contextlib import closing
def rows(con):
    try:
        with closing(con.execute("select a from t")) as cu:
            for r in cu: yield r
    except sqlite3.ProgrammingError as e: print(e)
class C: pass
c = C(); c.con = sqlite3.connect(":memory:")
c.con.executescript("create table t(a); insert into t values (1), (2), (3)")
g = rows(c.con); c.h = rows(c.con); print(next(g), next(c.h)); c.con.close()
print(list(g), list(c.h))
`} {
		t.Run(name, func(t *testing.T) {
			checkSameAsCPython(t, droppedPrelude+src+"import gc; gc.collect(); print('end')\n")
		})
	}
}
