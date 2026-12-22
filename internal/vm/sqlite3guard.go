//go:build !orochi_nosqlite

// Guards of _sqlite3 for Python code that SQLite calls in the middle of its
// work: what a callback does with the connection that calls it. CPython has
// none of them, and the process crashes there.

package vm

import (
	"slices"
	"unsafe"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteCompiles reports whether SQLite compiles a statement with db, or reads
// its schema. It calls the authorizer and the progress handler then, and keeps
// pointers to tables, indexes and databases of the parsed schema meanwhile.
func sqliteCompiles(db uintptr) bool {
	return sqliteLoadPtr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FpParse)) != 0 ||
		libc.AtomicLoadNUint8(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.Finit1)+unsafe.Offsetof(sqlite3.Tsqlite3InitInfo{}.Fbusy), 0) != 0
}

// sqliteLockSchema keeps the parsed schema of db while a callback runs in the
// middle of a compilation: a statement of the callback that finds that another
// connection changed the schema would free it. SQLite does the same for the
// callbacks of virtual tables. The caller has the mutex of db, as SQLite calls
// it. The result is for sqliteUnlockSchema.
func sqliteLockSchema(db uintptr) bool {
	if !sqliteCompiles(db) {
		return false
	}
	p := db + unsafe.Offsetof(sqlite3.Tsqlite3{}.FnSchemaLock)
	libc.AtomicStoreNUint32(p, libc.AtomicLoadNUint32(p, 0)+1, 0)
	return true
}

func sqliteUnlockSchema(db uintptr, locked bool) {
	if locked {
		p := db + unsafe.Offsetof(sqlite3.Tsqlite3{}.FnSchemaLock)
		libc.AtomicStoreNUint32(p, libc.AtomicLoadNUint32(p, 0)-1, 0)
	}
}

// sqliteInCompilation reports whether this thread runs a callback of a
// compilation with db. (Where another thread compiles, the next call of SQLite
// waits for it.)
func sqliteInCompilation(ts *ThreadState, db uintptr) bool {
	if !sqliteCompiles(db) {
		return false
	}
	tls := sqliteThreadTLS(ts)
	return sqliteMutexHeld(tls, sqlite3.Xsqlite3_db_mutex(tls, db)) != 0
}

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
	if !sqliteInCompilation(ts, db) {
		return true
	}
	s := sqliteLStripSQL(sql())
	// A rollback takes back the tables that the transaction made.
	const schemaChange = 1 // DBFLAG_SchemaChange
	refused := sqliteHasPrefixFold(s, "rollback") &&
		libc.AtomicLoadNUint32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FmDbFlags), 0)&schemaChange != 0
	refused = refused || slices.ContainsFunc(sqliteSchemaStatements[:], func(word string) bool {
		return sqliteHasPrefixFold(s, word)
	})
	if refused {
		sqliteSchemaLockedError(ts, self)
	}
	return !refused
}

// sqliteSchemaLockedError raises the error of a change of the schema that a
// callback of a compilation may not make, with a message of SQLite.
func sqliteSchemaLockedError(ts *ThreadState, self *sqliteConnection) {
	PyErr_SetString(ts, asType(self.state.OperationalError), "database schema is locked")
}

// sqliteCheckNoTarget reports whether no backup to the database of self is in
// progress, or raises SQLite's error for a second one. The end of any
// statement of self that reads a database would end the transaction of the
// backup, and SQLite's next step dereferences NULL.
func sqliteCheckNoTarget(ts *ThreadState, self *sqliteConnection) bool {
	if self.backups != 0 {
		PyErr_SetString(ts, asType(self.state.OperationalError), "destination database is in use")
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
