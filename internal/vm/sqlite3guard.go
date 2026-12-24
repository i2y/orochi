//go:build !orochi_nosqlite

// Guards of _sqlite3 for Python code that SQLite calls in the middle of its
// work: what a callback does with the connection that calls it. They are
// orochi's own: a fault in SQLite would end the process of the host, with all of
// its interpreters.

package vm

import (
	"slices"
	"strings"
	"unsafe"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteCompiles reports whether SQLite compiles a statement with db, reads its
// schema, or makes a virtual table, which runs statements. It calls the authorizer
// and the progress handler then, and, where the planner compares with the samples of
// ANALYZE, collations and deterministic functions; it keeps pointers to tables,
// indexes, triggers and databases of the parsed schema meanwhile.
func sqliteCompiles(db uintptr) bool {
	return sqliteLoadPtr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FpParse)) != 0 ||
		sqliteLoadPtr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FpVtabCtx)) != 0 ||
		libc.AtomicLoadNUint8(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.Finit1)+unsafe.Offsetof(sqlite3.Tsqlite3InitInfo{}.Fbusy), 0) != 0
}

// sqliteBusy reports whether SQLite compiles or runs a statement with db. The
// caller has the mutex of db.
func sqliteBusy(db uintptr) bool {
	return sqliteCompiles(db) || libc.AtomicLoadNInt32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FnVdbeActive), 0) != 0
}

// sqliteLockSchema keeps the parsed schema of db while a callback runs in the
// middle of a compilation: a statement of the callback that finds that another
// connection changed the schema would free it. SQLite does the same for the
// callbacks of virtual tables. The caller has the mutex of db, as SQLite calls
// it. The result, for sqliteUnlockSchema, is what sqliteTempTriggers returns.
func sqliteLockSchema(db uintptr) (triggers []sqliteTempTrigger, locked bool) {
	if !sqliteCompiles(db) {
		return nil, false
	}
	p := db + unsafe.Offsetof(sqlite3.Tsqlite3{}.FnSchemaLock)
	libc.AtomicStoreNUint32(p, libc.AtomicLoadNUint32(p, 0)+1, 0)
	return sqliteTempTriggers(db), true
}

func sqliteUnlockSchema(db uintptr, triggers []sqliteTempTrigger) {
	for _, t := range triggers {
		**(**sqlite3.TTrigger)(unsafe.Pointer(&t.p)) = t.trigger
	}
	p := db + unsafe.Offsetof(sqlite3.Tsqlite3{}.FnSchemaLock)
	libc.AtomicStoreNUint32(p, libc.AtomicLoadNUint32(p, 0)-1, 0)
}

// sqliteTempTrigger is a trigger of the temporary database, at p.
type sqliteTempTrigger struct {
	p       uintptr
	trigger sqlite3.TTrigger
}

// sqliteTempTriggers returns the triggers of the temporary database of db as they
// are, with the RETURNING clauses of the statements that SQLite compiles, which are
// triggers of that database for it. The compilation of an INSERT, an UPDATE or a
// DELETE links them into the list of the triggers of its table. So does that of a
// statement that a callback runs in the middle of the first one, which would then
// go on with the triggers of the other table, and with a RETURNING clause that is
// freed.
func sqliteTempTriggers(db uintptr) (triggers []sqliteTempTrigger) {
	schema := sqliteLoadPtr(sqliteLoadPtr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FaDb)) + unsafe.Sizeof(sqlite3.TDb{}) + unsafe.Offsetof(sqlite3.TDb{}.FpSchema))
	if schema == 0 {
		return nil
	}
	e := sqliteLoadPtr(schema + unsafe.Offsetof(sqlite3.TSchema{}.FtrigHash) + unsafe.Offsetof(sqlite3.THash{}.Ffirst))
	for ; e != 0; e = sqliteLoadPtr(e + unsafe.Offsetof(sqlite3.THashElem{}.Fnext)) {
		p := sqliteLoadPtr(e + unsafe.Offsetof(sqlite3.THashElem{}.Fdata))
		triggers = append(triggers, sqliteTempTrigger{p, **(**sqlite3.TTrigger)(unsafe.Pointer(&p))})
	}
	return triggers
}

// sqliteCallbackOf reports whether SQLite calls ts for db, the handle of a connection,
// in the current greenlet or in one that waits, and whether it compiles a statement
// meanwhile. No other thread runs a callback of db then: ts has its mutex.
func sqliteCallbackOf(ts *ThreadState, db uintptr) (called, compiles bool) {
	called, compiles = slices.Contains(ts.sqliteCallbacks, db), slices.Contains(ts.sqliteCompiles, db)
	if ts.greenlets != nil && ts.greenlets.called != 0 {
		for r := range ts.waitingGreenlets {
			called = called || slices.Contains(r.sqliteCallbacks, db)
			compiles = compiles || slices.Contains(r.sqliteCompiles, db)
		}
	}
	return called, compiles
}

// sqliteStep is sqlite3_step for stmt, a statement of the program, which
// ts.sqliteRuns counts (inside).
func sqliteStep(ts *ThreadState, tls *libc.TLS, db, stmt uintptr) int32 {
	ts.sqliteRuns = append(ts.sqliteRuns, db)
	rc := sqlite3.Xsqlite3_step(tls, stmt)
	sqliteRan(ts, db)
	return rc
}

// sqliteExec is sqlite3_exec for one statement, which has no rows, as sqliteStep is.
func sqliteExec(ts *ThreadState, tls *libc.TLS, db, sql uintptr) int32 {
	ts.sqliteRuns = append(ts.sqliteRuns, db)
	rc := sqlite3.Xsqlite3_exec(tls, db, sql, 0, 0, 0)
	sqliteRan(ts, db)
	return rc
}

// sqlitePrepare is sqlite3_prepare_v2 for a statement of the program, as sqliteStep
// is.
func sqlitePrepare(ts *ThreadState, tls *libc.TLS, db, sql uintptr, n int32, stmt, tail uintptr) int32 {
	ts.sqliteRuns = append(ts.sqliteRuns, db)
	rc := sqlite3.Xsqlite3_prepare_v2(tls, db, sql, n, stmt, tail)
	sqliteRan(ts, db)
	return rc
}

// sqliteRan takes the last call with db off ts.sqliteRuns. A call of another greenlet
// can have begun after it.
func sqliteRan(ts *ThreadState, db uintptr) {
	last := len(ts.sqliteRuns) - 1
	if ts.sqliteRuns[last] != db {
		ts.sqliteRuns[slices.Index(ts.sqliteRuns, db)] = ts.sqliteRuns[last]
	}
	ts.sqliteRuns = ts.sqliteRuns[:last]
}

// inside reports whether SQLite is in the middle of a statement that it runs or
// compiles itself, while it is in one of the program: the modules of virtual tables
// do that, and VACUUM and ALTER TABLE. ts runs a callback of db, the handle of the
// connection of set. The state of a module, and what such a statement began, is not
// fit for others then.
func (set *sqliteStmtSet) inside(ts *ThreadState, db uintptr) bool {
	// Each call for the program runs one statement or compiles one: the step of a
	// statement compiles it again where the schema has changed.
	n := libc.AtomicLoadNInt32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FnVdbeExec), 0)
	for p := sqliteLoadPtr(db + unsafe.Offsetof(sqlite3.Tsqlite3{}.FpParse)); p != 0; p = sqliteLoadPtr(p + unsafe.Offsetof(sqlite3.TParse{}.FpOuterParse)) {
		n++
	}
	for _, run := range ts.sqliteRuns {
		if run == db {
			n--
		}
	}
	if n > 0 || sqliteLoadPtr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FpVtabCtx)) != 0 {
		return true
	}
	if set.handlers == 0 {
		return false
	}
	// sqlite3_blob_reopen, with which the modules read their pages, runs its
	// statement from the instruction 4 on, and does not count it.
	for v := sqliteLoadPtr(db + unsafe.Offsetof(sqlite3.Tsqlite3{}.FpVdbe)); v != 0; v = sqliteLoadPtr(v + unsafe.Offsetof(sqlite3.TVdbe{}.FpVNext)) {
		if sqliteLoadPtr(v+unsafe.Offsetof(sqlite3.TVdbe{}.FzSql)) == 0 && libc.AtomicLoadNInt32(v+unsafe.Offsetof(sqlite3.TVdbe{}.Fpc), 0) == 4 &&
			libc.AtomicLoadNUint8(v+unsafe.Offsetof(sqlite3.TVdbe{}.FeVdbeState), 0) == sqlite3.VDBE_RUN_STATE {
			return true
		}
	}
	return false
}

// sqliteCheckCallback raises ProgrammingError when a callback, which ts runs, uses
// its connection self in the middle of an operation of SQLite (inside), or while
// another greenlet waits in a callback of a compilation with it: compilations that
// begin and end in the order of two threads leave SQLite with a pointer to one that
// is over. SQLite forbids an authorizer and a progress handler any use, and does not
// check it. Outside of a sandbox what works in CPython works, and the other functions
// of this file refuse the rest.
func sqliteCheckCallback(ts *ThreadState, self *sqliteConnection) bool {
	called, compiles := sqliteCallbackOf(ts, self.db)
	switch {
	case self.db == 0 || !called:
		return true
	case compiles && !slices.Contains(ts.sqliteCompiles, self.db):
		sqliteProgrammingError(ts, self, "SQLite objects cannot be used while another greenlet compiles a statement with the connection.")
	case self.sandboxAuth != nil && (compiles || self.stmts.handlers != 0):
		sqliteProgrammingError(ts, self, "An authorizer or a progress handler cannot use its connection in a sandbox.")
	case self.stmts.inside(ts, self.db):
		sqliteProgrammingError(ts, self, "A callback cannot use its connection in the middle of an operation of SQLite, as on a virtual table.")
	default:
		return true
	}
	return false
}

// sqliteVacuums reports whether db runs a VACUUM. It attaches a temporary
// database, vacuum_ and a number, and keeps its index and a pointer to it to
// the end, but the flag only until the tables are copied. The caller has the
// mutex of db.
func sqliteVacuums(db uintptr) bool {
	if libc.AtomicLoadNUint32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FmDbFlags), 0)&sqlite3.DBFLAG_Vacuum != 0 {
		return true
	}
	last := libc.AtomicLoadNInt32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FnDb), 0) - 1
	name := sqliteLoadPtr(sqliteLoadPtr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FaDb)) + uintptr(last)*unsafe.Sizeof(sqlite3.TDb{}) +
		unsafe.Offsetof(sqlite3.TDb{}.FzDbSName))
	return name != 0 && sqliteHasPrefixFold(sqliteGoString(name), "vacuum_")
}

// sqliteUsesSchema reports whether this thread runs a callback of a
// compilation or a VACUUM with db. (Where another thread has db, the next call
// of SQLite waits for it.)
func sqliteUsesSchema(ts *ThreadState, db uintptr) bool {
	tls := sqliteThreadTLS(ts)
	return sqliteMutexHeld(tls, sqlite3.Xsqlite3_db_mutex(tls, db)) != 0 && (sqliteCompiles(db) || sqliteVacuums(db))
}

// sqliteUsesFunctions reports whether this thread runs a callback of a compilation
// with db, which may not change a function or a collation: SQLite looks the functions
// of the statement up more than once, and calls one that has become an aggregate, or
// no longer is one, as what it was. So it does with a collation that is gone. SQLite
// itself refuses the change only while a statement runs.
func sqliteUsesFunctions(ts *ThreadState, db uintptr) bool { return sqliteUsesSchema(ts, db) }

// sqliteSchemaStatements are the first words of the statements that change the
// parsed schema or the list of the databases of a connection.
var sqliteSchemaStatements = [...]string{
	"create", "drop", "alter", "attach", "detach", "vacuum", "reindex", "analyze",
}

// sqliteCheckStatement reports whether self can run the statement sql now, or
// raises OperationalError. db is the handle of sqliteUseDB.
func sqliteCheckStatement(ts *ThreadState, self *sqliteConnection, db uintptr, sql func() string) bool {
	if !sqliteCheckNoTarget(ts, self) {
		return false
	}
	if !sqliteUsesSchema(ts, db) {
		return true
	}
	s := sql()
	// SQLite skips empty statements and byte order marks too.
	for n := -1; n != len(s); s = strings.TrimLeft(s, ";\ufeff") {
		s = sqliteLStripSQL(s)
		n = len(s)
	}
	// A rollback takes back the tables that the transaction made.
	refused := sqliteHasPrefixFold(s, "rollback") &&
		libc.AtomicLoadNUint32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FmDbFlags), 0)&sqlite3.DBFLAG_SchemaChange != 0
	refused = refused || slices.ContainsFunc(sqliteSchemaStatements[:], func(word string) bool {
		return sqliteHasPrefixFold(s, word)
	})
	if refused {
		sqliteSchemaLockedError(ts, self)
	}
	return !refused
}

// sqliteChangesSchema reports whether the program of the prepared statement
// stmt changes the parsed schema, its version or its statistics. A callback of
// a compilation may not run it, whatever its text is: PRAGMA optimize runs
// ANALYZE.
func sqliteChangesSchema(tls *libc.TLS, stmt uintptr) bool {
	if stmt == 0 || sqlite3.Xsqlite3_stmt_isexplain(tls, stmt) != 0 {
		return false
	}
	op := sqliteLoadPtr(stmt + unsafe.Offsetof(sqlite3.TVdbe{}.FaOp))
	for range libc.AtomicLoadNInt32(stmt+unsafe.Offsetof(sqlite3.TVdbe{}.FnOp), 0) {
		switch libc.AtomicLoadNUint8(op+unsafe.Offsetof(sqlite3.TVdbeOp{}.Fopcode), 0) {
		case sqlite3.OP_ParseSchema, sqlite3.OP_DropTable, sqlite3.OP_DropIndex, sqlite3.OP_DropTrigger,
			sqlite3.OP_LoadAnalysis, sqlite3.OP_Vacuum, sqlite3.OP_SqlExec:
			return true
		case sqlite3.OP_SetCookie:
			if libc.AtomicLoadNInt32(op+unsafe.Offsetof(sqlite3.TVdbeOp{}.Fp2), 0) == sqlite3.BTREE_SCHEMA_VERSION {
				return true
			}
		}
		op += unsafe.Sizeof(sqlite3.TVdbeOp{})
	}
	return false
}

// sqliteSchemaLockedError raises the error of a change of the schema that a
// callback of a compilation or a VACUUM may not make, with a message of SQLite.
func sqliteSchemaLockedError(ts *ThreadState, self *sqliteConnection) {
	PyErr_SetString(ts, asType(self.state.OperationalError), "database schema is locked")
}

// sqliteCheckNoTarget reports whether no backup in several steps to the database
// of self is in progress, or raises SQLite's error for a second one. The end of
// any statement that reads a database, be it the schema for a compilation, ends
// the transaction of the backup, and SQLite's next step dereferences NULL. A
// backup in one step does not count (sqliteBackupAtOnce). It is false with an
// exception, too, when self was left in a call (sqliteCheckLeft).
func sqliteCheckNoTarget(ts *ThreadState, self *sqliteConnection) bool {
	if self.backups != 0 {
		PyErr_SetString(ts, asType(self.state.OperationalError), "destination database is in use")
		return false
	}
	return sqliteCheckLeft(ts, self.state, self.db)
}

// sqliteRefused is the result, one that SQLite does not have, of a call that
// sqliteEnter or sqliteHold refused. There is an exception then.
const sqliteRefused = -1

// sqliteReads reports whether a statement of db that reads a database is in
// progress, also a temporary or an attached one, which sqlite3_backup_init does
// not look at. The caller has the mutex of db.
func sqliteReads(db uintptr) bool {
	return libc.AtomicLoadNInt32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FnVdbeRead), 0) != 0
}

// sqliteEnter is called right before a call of SQLite with the handle of self
// that can start or compile a statement gives up the GIL, and sqliteLeave when
// it has it again. It returns false, with an exception, when self is the target
// of a backup: the check at the start of the method can be long ago. The next
// step of a statement in progress needs neither: a backup does not start while
// a statement of its target reads (sqliteReads).
func sqliteEnter(ts *ThreadState, self *sqliteConnection) bool {
	if !sqliteCheckNoTarget(ts, self) {
		return false
	}
	self.entered++
	return true
}

func sqliteLeave(self *sqliteConnection) {
	self.entered--
}

// sqliteBecomeTarget makes target the target of a backup of source in several
// steps: from now on sqliteEnter lets no call through, and those before have
// returned. The caller uses their handles targetDB and db, and lowers
// target.backups when the backup has ended. sqliteBecomeTarget returns false
// with an exception when one of them is a target already, when another thread
// closes one, or when a signal or the end of the Run ends the wait. The threads that
// end with the interpreter do not return: nor does the one that finalizes it wait.
func sqliteBecomeTarget(ts *ThreadState, source, target *sqliteConnection, db, targetDB uintptr) bool {
	if !sqliteCheckNoTarget(ts, source) || !sqliteCheckNoTarget(ts, target) {
		return false
	}
	target.backups++
	tls := sqliteThreadTLS(ts)
	// Where this thread runs a callback of a call with target, the other calls
	// wait for the mutex until that one ends, which is after the backup.
	if sqliteMutexHeld(tls, sqlite3.Xsqlite3_db_mutex(tls, targetDB)) == 0 {
		for wait := PyTime_t(20_000); target.entered != 0; wait = min(2*wait, 5_000_000) {
			if _PyInterpreterState_GetFinalizing(ts.interp) == ts {
				sqliteLeftError.set(ts, target.state)
				target.backups--
				return false
			}
			if pysleep(ts, wait) < 0 || PyErr_CheckSignals(ts) < 0 || _PyThreadState_CheckCancel(ts) != 0 {
				target.backups--
				return false
			}
		}
	}
	if !sqliteStillOpen(ts, source, db) || !sqliteStillOpen(ts, target, targetDB) {
		target.backups--
		return false
	}
	return true
}

// sqliteCloseExpiredBlobs closes the Blobs of db whose row has changed: they
// have no statement any more that keeps the database open, which the caller
// closes, and SQLite uses it to close a Blob. close() closes all Blobs, but a
// second __init__ does not.
func sqliteCloseExpiredBlobs(ts *ThreadState, db uintptr) {
	for _, h := range slices.Clone(sqlite_get_state(ts).blobs) {
		b := h.blob
		if b.db == db && b.blob != 0 && sqliteLoadPtr(b.blob+unsafe.Offsetof(sqlite3.TIncrblob{}.FpStmt)) == 0 {
			sqliteCloseBlob(ts, b)
		}
	}
}
