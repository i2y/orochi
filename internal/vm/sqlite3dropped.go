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
// (sqliteConnectionReleaseBlobs, sqliteConnectionDropUsedStatements). A
// dropped connection keeps its transaction in CPython too, where it is part of
// a reference cycle.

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
// cursor or blob says what it holds, and obj is the Blob.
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

// set returns the statements of the connection of h.
func (h *sqliteHandle) set() *sqliteStmtSet {
	if h.blob != nil {
		return h.blob.stmts
	}
	return h.cursor.stmt.set
}

// sqliteHandles are the cursors, or the Blobs, that may have a lock. One that
// has none goes when a call of mayBeDropped meets it, so a program that
// fetches all rows of its queries has a list of about one.
type sqliteHandles []sqliteHandle

// add records a cursor that keeps its statement and is not in the list, or a
// Blob.
func (l *sqliteHandles) add(ts *ThreadState, state *sqliteState, h sqliteHandle) {
	if ts.interp.fin.settleLocks == nil {
		ts.interp.fin.settleLocks = func(ts *ThreadState) {
			state.cursors.settle(ts, collectLookup, nil)
			state.blobs.settle(ts, collectLookup, nil)
		}
		ts.interp.fin.locksHeld = func() bool {
			holds := func(h sqliteHandle) bool { return h.holds() }
			return slices.ContainsFunc(state.cursors, holds) || slices.ContainsFunc(state.blobs, holds)
		}
	}
	if h.cursor != nil {
		h.cursor.listed = true
	}
	*l = append(*l, h)
	idle_watch(ts.interp)
}

// state says whether there is an object with a lock that the program may have
// dropped, of those of the connection with the statements set, or of all when
// set is nil.
func (l *sqliteHandles) state(ts *ThreadState, set *sqliteStmtSet) dropState {
	for i := len(*l) - 1; i >= 0; i-- {
		h := &(*l)[i]
		if !h.holds() {
			if h.cursor != nil {
				h.cursor.listed = false
			}
			last := len(*l) - 1
			*h = (*l)[last]
			(*l)[last] = sqliteHandle{}
			*l = (*l)[:last]
			continue
		}
		if set != nil && h.set() != set {
			continue
		}
		if h.cursor != nil {
			if !h.cursor.inFrames(ts) {
				return dropMaybe
			}
		} else if o := h.obj.Value(); o == nil {
			return dropGone
		} else if !framesHold(ts, o) {
			return dropMaybe
		}
	}
	return dropNone
}

// mayBeDropped reports whether state finds an object.
func (l *sqliteHandles) mayBeDropped(ts *ThreadState, set *sqliteStmtSet) bool {
	return l.state(ts, set) != dropNone
}

// settle releases the locks of what the program dropped, of the objects that
// state looks at. With a set, the caller uses its connection next.
func (l *sqliteHandles) settle(ts *ThreadState, how collectHow, set *sqliteStmtSet) {
	if l.mayBeDropped(ts, set) {
		collectDropped(ts, how, nil, func() dropState { return l.state(ts, set) })
	}
	if set != nil {
		set.releaseLater(ts, sqliteTurn)
	} else {
		sqlite_get_state(ts).releaseLater(ts)
	}
}

// mayHoldLocks reports whether there is an object that may have a lock, dropped or
// not.
func (state *sqliteState) mayHoldLocks() bool {
	return len(state.cursors) != 0 || len(state.blobs) != 0 || len(state.later) != 0
}

// sqliteStillOpen reports whether self has the database db that it had before
// a collection. A finalizer may have closed it.
func sqliteStillOpen(ts *ThreadState, self *sqliteConnection, db uintptr) bool {
	if PyErr_Occurred(ts) != nil { // of a wait that ended (sqliteWaitTurn)
		return false
	}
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
	if !self.state.mayHoldLocks() {
		return true
	}
	db := self.db
	self.state.cursors.settle(ts, collectFailure, self.stmts)
	self.state.blobs.settle(ts, collectFailure, self.stmts)
	return sqliteStillOpen(ts, self, db)
}

// sqliteSettleClose is called before the program closes self. It closes the
// generators that the program dropped and that have a cursor of self with rows
// to fetch: a `with closing(con.execute(sql))` in one closes the cursor then,
// which raises an exception once self is closed.
func sqliteSettleClose(ts *ThreadState, self *sqliteConnection) {
	pending := func() dropState {
		found := dropNone
		for i := range self.state.cursors {
			h := &self.state.cursors[i]
			if !h.holds() || h.set() != self.stmts {
				continue
			}
			// Without a generator that keeps it, a dropped cursor needs
			// nothing but the release of its statement.
			if !h.cursor.inFrames(ts) {
				state := generatorHolds(ts, h.cursor.addr)
				if state == dropGone || state == dropMaybe && ts.interp.fin.enough() {
					return state
				}
				found = max(found, state)
			}
		}
		return found
	}
	if self.db == 0 || len(self.state.cursors) == 0 || pending() == dropNone {
		return
	}
	settleQueue(ts)
	if pending() != dropNone {
		collectDropped(ts, collectLookup, func(o *Object) bool {
			return slices.ContainsFunc(self.state.cursors, func(h sqliteHandle) bool {
				return h.set() == self.stmts && generatorHas(o, h.cursor.addr)
			})
		}, pending)
	}
}

// sqliteRetry runs call, which runs sql, a C string or 0, and returns a result
// code of SQLite for the connection self, without the GIL. When the call
// fails for a lock that a dropped object may have, it runs it again. The first
// time it does not wait as long as the connection's timeout says, if there is
// such an object: the lock may be this process's own. A finalizer may close
// self: then there is an exception, and the result is an error. The result is
// sqliteRefused, with an exception, when self is the target of a backup, or when
// the cancellation of the Run ended the wait for another thread (sqliteHold).
//
// db is the handle of sqliteUseDB, which the caller still uses.
func sqliteRetry(ts *ThreadState, self *sqliteConnection, db, sql uintptr, call func(tls *libc.TLS) int32) int32 {
	return sqliteRetryEntered(ts, self, db, sql, true, call)
}

// sqliteRetryEntered is sqliteRetry. enter is false for a statement in
// progress, which needs no sqliteEnter.
func sqliteRetryEntered(ts *ThreadState, self *sqliteConnection, db, sql uintptr, enter bool, call func(tls *libc.TLS) int32) int32 {
	tls := sqliteThreadTLS(ts)
	if self.db != db || !self.state.cursors.mayBeDropped(ts, nil) && !self.state.blobs.mayBeDropped(ts, nil) && len(self.state.later) == 0 {
		return sqliteCallOnce(ts, self, db, enter, call)
	}

	if enter && !sqliteEnter(ts, self) {
		return sqliteRefused
	}
	held, ok := sqliteHold(ts, db)
	if !ok {
		if enter {
			sqliteLeave(self)
		}
		return sqliteRefused
	}
	block := sqliteBlock(ts, db)
	save := PyEval_SaveThread(ts)
	// The timeout that the program set, also with PRAGMA busy_timeout. The
	// mutex keeps the change from the calls of other threads.
	mutex := sqlite3.Xsqlite3_db_mutex(tls, db)
	sqlite3.Xsqlite3_mutex_enter(tls, mutex)
	timeout := libc.AtomicLoadNInt32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FbusyTimeout), 0)
	if timeout > 0 && strings.Contains(strings.ToLower(sqliteGoString(sql)), "busy_timeout") {
		// The PRAGMA must see the timeout, and what it sets must stay.
		timeout = 0
	}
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
	held.letGo()
	PyEval_RestoreThread(save)
	if enter {
		sqliteLeave(self)
	}
	if !locked || PyErr_Occurred(ts) != nil {
		return rc
	}

	self.state.cursors.settle(ts, collectFailure, nil)
	self.state.blobs.settle(ts, collectFailure, nil)
	if !sqliteStillOpen(ts, self, db) {
		return sqlite3.SQLITE_MISUSE
	}
	return sqliteCallOnce(ts, self, db, enter, call)
}

// sqliteCallOnce is a try of sqliteRetryEntered.
func sqliteCallOnce(ts *ThreadState, self *sqliteConnection, db uintptr, enter bool, call func(tls *libc.TLS) int32) int32 {
	if enter && !sqliteEnter(ts, self) {
		return sqliteRefused
	}
	rc := int32(sqliteRefused)
	if held, ok := sqliteHold(ts, db); ok {
		tls := sqliteThreadTLS(ts)
		block := sqliteBlock(ts, db)
		save := PyEval_SaveThread(ts)
		rc = call(tls)
		block.end()
		held.letGo()
		PyEval_RestoreThread(save)
	}
	if enter {
		sqliteLeave(self)
	}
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
// an error. It returns false with an exception when a finalizer or another thread
// closed self, or when the wait for another thread ended (sqliteHold). The caller
// uses the handle of self (sqliteUseDB).
func sqliteSettleReads(ts *ThreadState, self *sqliteConnection) bool {
	db := self.db
	if db == 0 { // closed by another thread, while the caller waited for its mutex
		return sqliteStillOpen(ts, self, db)
	}
	if len(self.stmts.later) != 0 {
		self.stmts.releaseLater(ts, sqliteTurn)
		if !sqliteStillOpen(ts, self, db) {
			return false
		}
	}
	if len(self.state.blobs) > 0 {
		self.state.blobs.settle(ts, collectLookup, nil)
		if !sqliteStillOpen(ts, self, db) {
			return false
		}
	}
	if !self.state.cursors.mayBeDropped(ts, self.stmts) {
		return true
	}
	switch sqliteAutocommitOf(ts, db) {
	case sqliteRefused:
		return false
	case 0:
		// The transaction has its snapshot, which CPython reads too.
		return sqliteStillOpen(ts, self, db)
	}
	if sqliteSnapshotIsOld(sqliteThreadTLS(ts), db) {
		self.state.cursors.settle(ts, collectLookup, self.stmts)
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

// sqliteConnectionReleaseBlobs closes the Blobs of self that the program
// dropped: self is about to be closed. If one were left, SQLite would keep the
// database open, with its locks, and with the last commits of a database in
// WAL mode in the -wal file, where a copy of the database file does not have
// them. sqliteConnectionDropUsedStatements does this for the statements.
func sqliteConnectionReleaseBlobs(ts *ThreadState, self *sqliteConnection) {
	if self.stmts == nil {
		return
	}
	for _, h := range slices.Clone(self.state.blobs) {
		if h.blob.stmts == self.stmts {
			sqliteCloseBlob(ts, h.blob)
		}
	}
}

// sqliteSetErrorOfCall is sqliteSetErrorFromCall for a failed call with db, the
// handle that con had when the call began. C goes on with it when a callback
// has closed con, and SQLite answers that it is not that of an open database.
// A finalizer that closed con has left an exception (sqliteRetry).
func sqliteSetErrorOfCall(ts *ThreadState, con *sqliteConnection, tls *libc.TLS, db uintptr, rc int32) {
	switch {
	case rc == sqliteRefused:
	case con.db != db && PyErr_Occurred(ts) != nil:
	case sqliteClosedInCall(ts, con, db):
		sqliteSetErrorFromCode(ts, con.state, tls, sqlite3.SQLITE_MISUSE)
	default:
		sqliteSetErrorFromCall(ts, con.state, tls, db, rc)
	}
}

// sqliteClosedInCall reports whether a callback, or a finalizer, closed con in
// a call of ts that began when con had the handle db. When another thread
// closed it, C goes on with a handle that is freed or NULL and may crash. Here
// the call has the result that it would have had without that.
func sqliteClosedInCall(ts *ThreadState, con *sqliteConnection, db uintptr) bool {
	return con.db != db && con.closedBy == ts.id
}
