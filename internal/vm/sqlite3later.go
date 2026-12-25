//go:build !orochi_nosqlite

// The release of the statements, the cursors and the Blobs of _sqlite3 that were
// collected while another thread uses their connection: orochi's own.
//
// In CPython the thread that drops such an object gives it back to SQLite, and
// waits for the connection if it has to. Here any thread can be the one that runs
// the finalizers, also one that has nothing to do with the connection, and it runs
// all that a collection found. It would wait for its turn once for each object,
// while the threads that use the connection go on dropping others, and for as long
// as a function of the program takes that SQLite calls in one of them. So it leaves
// the object to the connection (sqliteStmtSet.later), and what is there is released
//
//   - by the next statement of the connection, before it begins (sqliteSettleReads),
//     but not in a callback that comes in the middle of an operation;
//   - by a call that needs the locks that dropped objects have, and by gc.collect(),
//     which wait for the connection a while (sqliteState.releaseLater);
//   - or soon, at a safe point at which no thread uses the connection (tryLater).

package vm

import (
	"math"
	"slices"
	"sync/atomic"
	"time"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteLater is a release that waits for the connection.
type sqliteLater struct {
	s     *sqliteStmtState  // the statement to finalize,
	reset bool              // or to reset, as its cursor is gone
	blob  *sqliteBlobHandle // the Blob to close
	// backup is the backup to finish, which was not collected: its thread was not to
	// wait for the connection, that of the source.
	backup *sqliteBackup
}

// done reports whether nothing is left to do: the connection was closed, or the
// statement is not in progress any more.
func (l sqliteLater) done(tls *libc.TLS) bool {
	if l.backup != nil {
		return l.backup.handle == 0
	}
	if l.blob != nil {
		return l.blob.blob == 0
	}
	return l.s.st == 0 || l.reset && (l.s.ownerToken != 0 || sqlite3.Xsqlite3_stmt_busy(tls, l.s.st) == 0)
}

// locks reports whether the object can have a lock of the database.
func (l sqliteLater) locks(tls *libc.TLS) bool {
	return l.blob != nil || l.backup != nil || sqlite3.Xsqlite3_stmt_busy(tls, l.s.st) != 0
}

func (l sqliteLater) db(tls *libc.TLS) uintptr {
	if l.backup != nil {
		return l.backup.db
	}
	if l.blob != nil {
		return l.blob.db
	}
	return sqlite3.Xsqlite3_db_handle(tls, l.s.st)
}

// use keeps the handle of the object, and with it the memory of the connection,
// until unuse, which does what release was asked for meanwhile.
func (l sqliteLater) use() {
	if l.backup != nil {
		sqliteUseDB(l.backup.source)
	} else if l.blob != nil {
		sqliteUseBlob(l.blob)
	} else {
		sqliteStmtUse(l.s)
	}
}

func (l sqliteLater) unuse(ts *ThreadState) {
	if l.backup != nil {
		sqliteUnuseDB(ts, l.backup.source)
	} else if l.blob != nil {
		sqliteUnuseBlob(ts, l.blob)
	} else {
		sqliteStmtUnuse(ts, l.s)
	}
}

func (l sqliteLater) release(ts *ThreadState) {
	switch {
	case l.backup != nil:
		l.backup.finish(ts)
	case l.blob != nil:
		sqliteCloseBlob(ts, l.blob)
	case !l.reset:
		sqliteStmtFinalize(ts, l.s)
	default:
		if sqliteStmtReset(ts, l.s) == sqlite3.SQLITE_OK {
			return
		}
		// orochi: the cursor is gone, so the state of the interpreter
		// stands for get_module_state_by_cursor.
		state := sqlite_get_state(ts)
		PyErr_SetString(ts, asType(state.InternalError), "cannot reset statement")
		PyErr_FormatUnraisable(ts, "Exception ignored in cursor_clear()")
	}
}

// collected releases an object of the connection of set that was collected, now or
// when the connection is free. The caller runs the finalizers.
func (set *sqliteStmtSet) collected(ts *ThreadState, l sqliteLater) {
	set.later = append(set.later, l)
	set.locks = set.locks || l.locks(sqliteThreadTLS(ts))
	set.releaseLater(ts, 0)
	if len(set.later) == 0 {
		return
	}
	set.tryLater(ts)
	if !set.listed {
		set.listed = true
		state := sqlite_get_state(ts)
		state.later = append(state.later, set)
		ts.interp.fin.releaseLater = state.releaseLater
	}
}

// next takes the first of set.later.
func (set *sqliteStmtSet) next() sqliteLater {
	l := set.later[0]
	set.later[0] = sqliteLater{}
	set.later = set.later[1:]
	return l
}

// releaseLater releases what is in set.later. When another thread uses the
// connection, it waits for its turn, for as long as sqliteWaitTurn does for wait. It
// does nothing where no Python code may run (dropped.go), if there can be some: the
// finalize() of a window function.
func (set *sqliteStmtSet) releaseLater(ts *ThreadState, wait time.Duration) {
	if len(set.later) == 0 || (ts.unwinds || ts.rawFile > 0) && sqlite_get_state(ts).aggregates.Load() {
		return
	}
	tls := sqliteThreadTLS(ts)
	for {
		for len(set.later) != 0 && set.later[0].done(tls) {
			set.next()
		}
		if len(set.later) == 0 {
			set.later, set.locks, set.delay = nil, false, 0
			if set.listed {
				set.listed = false
				state := sqlite_get_state(ts)
				state.later = slices.DeleteFunc(state.later, func(other *sqliteStmtSet) bool { return other == set })
			}
			return
		}
		// Whoever closes the connection meanwhile leaves this one, and so the
		// memory of the connection.
		kept := set.later[0]
		db := kept.db(tls)
		if called, compiles := sqliteCallbackOf(ts, db); called && (compiles || set.handlers != 0 || set.inside(ts, db)) {
			return
		}
		kept.use()
		set.shared++
		mutex := sqlite3.Xsqlite3_db_mutex(tls, db)
		if sqlite3.Xsqlite3_mutex_try(tls, mutex) != sqlite3.SQLITE_OK && !sqliteWaitTurn(ts, tls, mutex, wait) {
			set.shared--
			kept.unuse(ts)
			return
		}
		for len(set.later) != 0 {
			if l := set.next(); !l.done(tls) {
				l.release(ts)
			}
		}
		// The last statement of a connection that the program closed frees it,
		// with the mutex, and so does the end of the last use, that of a backup.
		if kept.backup != nil || libc.AtomicLoadNUint8(db+sqliteOpenState, 0) == sqliteStateZombie {
			sqlite3.Xsqlite3_mutex_leave(tls, mutex)
			kept.unuse(ts)
		} else {
			kept.unuse(ts)
			sqlite3.Xsqlite3_mutex_leave(tls, mutex)
		}
		set.shared--
	}
}

// How long sqliteWaitTurn waits.
const (
	// sqliteTurn is for a caller that uses the connection next: until it is its
	// turn, as in the call that follows.
	sqliteTurn time.Duration = -1
	// sqliteTurnMax is for the connections that the caller does not use: the
	// function of the program that SQLite calls in the other thread may wait for
	// something that the caller has.
	sqliteTurnMax = 100 * time.Millisecond
	// sqliteTurnAgain is how long nobody waits again for a connection that such a
	// wait was in vain for: every statement of the other connections may come here.
	sqliteTurnAgain = time.Second
)

// sqliteWaitTurn waits until ts has the mutex of a connection, which another thread
// has, and reports whether it has it. When the cancellation of the Run ends a wait
// for sqliteTurn, the interrupt is raised (sqliteHold).
func sqliteWaitTurn(ts *ThreadState, tls *libc.TLS, mutex uintptr, wait time.Duration) bool {
	switch {
	case wait == 0 || sqliteOwnThread(ts, mutex):
		return false
	case wait < 0 && ts.cancel != nil && _PyInterpreterState_GetFinalizing(ts.interp) != ts:
		_, ok := sqliteHoldTurn(ts, tls, sqliteMutexOf(mutex))
		return ok
	case PyThreadState_CancelPending(ts):
		return false
	case wait < 0 || _PyInterpreterState_GetFinalizing(ts.interp) == ts:
		sqlite3.Xsqlite3_mutex_enter(tls, mutex)
		return true
	}
	sqlite_get_state(ts).turns++
	m := sqliteMutexOf(mutex)
	locked, attached := false, false
	defer func() {
		if locked && !attached {
			m.forget() // the thread ends where it wants the GIL
		}
	}()
	save := PyEval_SaveThread(ts)
	if _PyMutex_LockTimed(nil, &m.mu, PyTime_t(wait), _Py_LOCK_DONT_DETACH) == PY_LOCK_ACQUIRED {
		atomic.StoreInt32(&m.id, tls.ID)
		m.cnt = 1
		locked = true
	}
	PyEval_RestoreThread(save)
	attached = true
	return locked
}

// sqliteOwnThread reports whether another greenlet of the thread of ts has mutex:
// it cannot give it back while this one waits.
func sqliteOwnThread(ts *ThreadState, mutex uintptr) bool {
	if ts.greenlets == nil {
		return false
	}
	t := sqliteOwner(atomic.LoadInt32(&sqliteMutexOf(mutex).id))
	return t != nil && t.thread == ts.thread
}

// tryLater makes a thread of the interpreter release what is in set.later at a safe
// point in some milliseconds, if the connection is free then, and else again after
// twice the time.
func (set *sqliteStmtSet) tryLater(ts *ThreadState) {
	if set.retries {
		return
	}
	set.retries = true
	set.delay = min(max(2*set.delay, 5*time.Millisecond), 500*time.Millisecond)
	runs := actionNative
	if sqlite_get_state(ts).aggregates.Load() {
		runs = actionPython
	}
	wi := interpreterWeakPointer(ts.interp)
	time.AfterFunc(set.delay, func() {
		run_guard_of(wi, func() {
			interp := wi.Value()
			if interp == nil {
				return
			}
			interp.fin.enqueue(interp, finQueued{seq: math.MaxUint64 - math.MaxUint8, runs: runs, action: func(ts *ThreadState) {
				set.retries = false
				set.releaseLater(ts, 0)
				if len(set.later) != 0 {
					set.tryLater(ts)
				}
			}})
		})
	})
}

// releaseLater releases what the collected objects of all connections still have. It
// waits for the threads that use a connection of which one can have a lock, but not
// long.
func (state *sqliteState) releaseLater(ts *ThreadState) {
	if len(state.later) == 0 {
		return
	}
	end := time.Now().Add(state.turnMax)
	finalizing := _PyInterpreterState_GetFinalizing(ts.interp) == ts
	for _, set := range slices.Clone(state.later) {
		var wait time.Duration
		if set.locks && (finalizing || time.Since(set.waited) >= state.turnAgain) {
			wait = max(time.Until(end), 0)
		}
		set.releaseLater(ts, wait)
		if wait > 0 && len(set.later) != 0 {
			set.waited = time.Now()
		}
	}
}

// sqliteStmtCollected is stmt_dealloc.
func sqliteStmtCollected(ts *ThreadState, s *sqliteStmtState) {
	if s.st != 0 {
		s.set.collected(ts, sqliteLater{s: s})
	}
}

// sqliteCursorCollected is the stmt_reset of cursor_clear, which
// cursor_dealloc calls: a cursor that the program drops while it still has
// rows to fetch resets its statement, which ends the statement's read of
// the database and makes it free for other cursors.
func sqliteCursorCollected(ts *ThreadState, rel *sqliteCursorRelease) {
	s := rel.stmt
	rel.stmt = nil
	if s == nil || s.ownerToken != rel.token {
		return
	}
	s.ownerToken = 0
	s.set.collected(ts, sqliteLater{s: s, reset: true})
}

// sqliteBlobCollected is blob_dealloc's close_blob.
func sqliteBlobCollected(ts *ThreadState, h *sqliteBlobHandle) {
	if h.blob != 0 {
		h.stmts.collected(ts, sqliteLater{blob: h})
	}
}
