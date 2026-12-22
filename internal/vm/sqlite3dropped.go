//go:build !orochi_nosqlite

// The cursors and Blobs of _sqlite3 that the program dropped (dropped.go).
//
// A cursor with rows to fetch has a statement that is not done: its
// connection reads the database, with a lock that other connections and
// processes meet, and with one snapshot of a database in WAL mode. A Blob has
// a transaction open. CPython resets the statement and closes the Blob when
// the program drops the object; here that waits for a collection. So a call
// that fails for a lock collects what the program dropped and tries again
// (sqliteRetry), a statement that would read an old snapshot, or miss what a
// Blob wrote, collects first (sqliteSettleReads), as starting a process does,
// and closing a connection releases what is left of it
// (sqliteConnectionRelease). A dropped connection keeps its transaction in
// CPython too, where it is part of a reference cycle.

package vm

import (
	"bytes"
	"slices"
	"strings"
	"unsafe"
	"weak"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteHandle is an object that the program may drop while it has a lock:
// cursor or blob says what it holds.
type sqliteHandle struct {
	obj    weak.Pointer[Object]
	cursor *sqliteCursorRelease
	blob   *sqliteBlobHandle
}

// holds reports whether h may still have a lock.
func (h *sqliteHandle) holds() bool {
	if h.blob != nil {
		return h.blob.blob != 0
	}
	s := h.cursor.stmt
	return s != nil && s.st != 0 && s.ownerToken == h.cursor.token
}

// noteHandle records a cursor that keeps its statement for the first time, or
// a Blob.
func (state *sqliteState) noteHandle(ts *ThreadState, h sqliteHandle) {
	if state.handles == nil {
		ts.interp.fin.settleLocks = func(ts *ThreadState) { state.settle(ts, nil) }
	}
	if len(state.handles) == cap(state.handles) && len(state.handles) >= 16 {
		state.handles = slices.DeleteFunc(state.handles, func(h sqliteHandle) bool {
			// A live cursor that is done may run another statement.
			return h.obj.Value() == nil && !h.holds()
		})
		state.handles = slices.Grow(state.handles, len(state.handles)+1)
	}
	state.handles = append(state.handles, h)
}

// mayBeDropped reports whether there is an object with a lock that the
// program may have dropped, of those that want accepts.
func (state *sqliteState) mayBeDropped(ts *ThreadState, want func(h *sqliteHandle) bool) bool {
	for i := len(state.handles) - 1; i >= 0; i-- {
		h := &state.handles[i]
		if want != nil && !want(h) || !h.holds() {
			continue
		}
		if o := h.obj.Value(); o == nil || !framesHold(ts, o) {
			return true
		}
	}
	return false
}

// settle releases the locks of what the program dropped, of the objects that
// want accepts.
func (state *sqliteState) settle(ts *ThreadState, want func(h *sqliteHandle) bool) {
	if state.mayBeDropped(ts, want) {
		collectDropped(ts, func() bool { return !state.mayBeDropped(ts, want) })
	}
}

// ofConnection accepts the cursors and the Blobs of self.
func (self *sqliteConnection) ofConnection(h *sqliteHandle) bool {
	if h.blob != nil {
		return h.blob.stmts == self.stmts
	}
	return h.cursor.stmt != nil && h.cursor.stmt.set == self.stmts
}

// sqliteStillOpen reports whether self has the database db that it had before
// a collection. A finalizer may have closed it.
func sqliteStillOpen(ts *ThreadState, self *sqliteConnection, db uintptr) bool {
	if self.db != 0 && self.db == db {
		return true
	}
	PyErr_SetString(ts, asType(self.state.ProgrammingError), "Cannot operate on a closed database.")
	return false
}

// sqliteSettleConnection releases the statements that dropped cursors of self
// have: the caller changes what no active statement may use. It returns false
// with an exception when a finalizer closed self.
func sqliteSettleConnection(ts *ThreadState, self *sqliteConnection) bool {
	if len(self.state.handles) == 0 {
		return true
	}
	db := self.db
	self.state.settle(ts, self.ofConnection)
	return sqliteStillOpen(ts, self, db)
}

// sqliteRetry runs call, which returns a result code of SQLite for the
// connection self, without the GIL. When the call fails for a lock that a
// dropped object may have, it runs it again. The first time it does not wait
// as long as the connection's timeout says, if there is such an object: the
// lock may be this process's own. A finalizer may close self: then there is an
// exception, and the result is an error.
func sqliteRetry(ts *ThreadState, self *sqliteConnection, call func(tls *libc.TLS) int32) int32 {
	tls := sqliteThreadTLS(ts)
	db := self.db
	if len(self.state.handles) == 0 || !self.state.mayBeDropped(ts, nil) {
		block := sqliteBlock(ts, db)
		save := PyEval_SaveThread(ts)
		rc := call(tls)
		block.end()
		PyEval_RestoreThread(save)
		return rc
	}

	block := sqliteBlock(ts, db)
	save := PyEval_SaveThread(ts)
	// The timeout that the program set, also with PRAGMA busy_timeout. The
	// mutex keeps the change from the calls of other threads.
	mutex := sqlite3.Xsqlite3_db_mutex(tls, db)
	sqlite3.Xsqlite3_mutex_enter(tls, mutex)
	timeout := libc.AtomicLoadNInt32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FbusyTimeout), 0)
	if timeout > 0 {
		sqlite3.Xsqlite3_busy_timeout(tls, db, 0)
	}
	rc := call(tls)
	block.end() // before the change of the timeout, which it can have made too
	if timeout > 0 {
		sqlite3.Xsqlite3_busy_timeout(tls, db, timeout)
	}
	locked := sqliteIsLockError(tls, db, rc)
	sqlite3.Xsqlite3_mutex_leave(tls, mutex)
	PyEval_RestoreThread(save)
	if !locked || PyErr_Occurred(ts) != nil {
		return rc
	}

	self.state.settle(ts, nil)
	if !sqliteStillOpen(ts, self, db) {
		return sqlite3.SQLITE_MISUSE
	}
	block = sqliteBlock(ts, db)
	save = PyEval_SaveThread(ts)
	rc = call(tls)
	block.end()
	PyEval_RestoreThread(save)
	return rc
}

// sqliteIsLockError reports whether rc, the result of a call with db, is an
// error that a statement in progress causes.
func sqliteIsLockError(tls *libc.TLS, db uintptr, rc int32) bool {
	switch rc & 0xff {
	case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
		return true
	case sqlite3.SQLITE_ERROR:
		msg := sqliteGoString(sqlite3.Xsqlite3_errmsg(tls, db))
		return strings.HasSuffix(msg, " is locked") || strings.HasSuffix(msg, " in progress") ||
			strings.HasSuffix(msg, "from within a transaction")
	}
	return false
}

// sqliteSettleReads is called before a statement of self. It closes the Blobs
// that the program dropped, whose writes no other connection sees before, and
// it releases the dropped cursors of self when they keep it at an old
// snapshot of a database in WAL mode, which the statement would read without
// an error. It returns false with an exception when a finalizer closed self.
func sqliteSettleReads(ts *ThreadState, self *sqliteConnection) bool {
	state := self.state
	if len(state.handles) == 0 {
		return true
	}
	db := self.db
	state.settle(ts, func(h *sqliteHandle) bool { return h.blob != nil })
	if !sqliteStillOpen(ts, self, db) {
		return false
	}
	if !state.mayBeDropped(ts, self.ofConnection) {
		return true
	}
	tls := sqliteThreadTLS(ts)
	if sqlite3.Xsqlite3_get_autocommit(tls, db) == 0 {
		// The transaction has its snapshot, which CPython reads too.
		return true
	}
	if sqliteSnapshotIsOld(tls, db) {
		state.settle(ts, self.ofConnection)
	}
	return sqliteStillOpen(ts, self, db)
}

// sqliteSnapshotIsOld reports whether a statement in progress reads a
// database of db in WAL mode at a snapshot that is not the newest. It compares
// the two copies of the header of the wal-index, as SQLite's walIndexTryHdr
// does to decide whether a read that starts has a new snapshot.
func sqliteSnapshotIsOld(tls *libc.TLS, db uintptr) bool {
	const size = int32(unsafe.Sizeof(sqlite3.TWalIndexHdr{}))
	mutex := sqlite3.Xsqlite3_db_mutex(tls, db)
	if sqlite3.Xsqlite3_mutex_try(tls, mutex) != sqlite3.SQLITE_OK {
		return false // Another thread uses the connection.
	}
	defer sqlite3.Xsqlite3_mutex_leave(tls, mutex)
	dbs := sqliteLoadPtr(db + unsafe.Offsetof(sqlite3.Tsqlite3{}.FaDb))
	n := libc.AtomicLoadNInt32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FnDb), 0)
	for i := range uintptr(n) {
		p := sqliteLoadPtr(dbs + i*unsafe.Sizeof(sqlite3.TDb{}) + unsafe.Offsetof(sqlite3.TDb{}.FpBt))
		for _, field := range [...]uintptr{
			unsafe.Offsetof(sqlite3.TBtree{}.FpBt),
			unsafe.Offsetof(sqlite3.TBtShared{}.FpPager),
			unsafe.Offsetof(sqlite3.TPager{}.FpWal),
		} {
			if p != 0 {
				p = sqliteLoadPtr(p + field)
			}
		}
		if p == 0 || libc.AtomicLoadNInt32(p+unsafe.Offsetof(sqlite3.TWal{}.FnWiData), 0) == 0 {
			continue // Not in WAL mode, or not read yet.
		}
		index := sqliteLoadPtr(sqliteLoadPtr(p + unsafe.Offsetof(sqlite3.TWal{}.FapWiData)))
		if index == 0 {
			continue
		}
		own := sqliteGoBytes(p+unsafe.Offsetof(sqlite3.TWal{}.Fhdr), size)
		if !bytes.Equal(own, sqliteGoBytes(index, size)) {
			return true
		}
	}
	return false
}

// sqliteConnectionRelease finalizes the statements that cursors of self still
// have, and closes its Blobs: self is about to be closed, after which no
// cursor can fetch (those that are alive when a connection is initialized
// again can, and keep their statements). In CPython the statements go with the
// cursors, which the program may have dropped long ago. If one were left,
// SQLite would keep the database open, with its locks, and with the last
// commits of a database in WAL mode in the -wal file, where a copy of the
// database file does not have them. A statement that a thread is stepping
// stays.
func sqliteConnectionRelease(ts *ThreadState, self *sqliteConnection) {
	if self.stmts == nil {
		return
	}
	for _, h := range slices.Clone(self.state.handles) {
		if h.blob != nil && h.blob.stmts == self.stmts {
			sqliteCloseBlob(ts, h.blob)
		}
	}
	self.stmts.finalize(ts, func(s *sqliteStmtState) bool { return s.stepping == 0 })
}
