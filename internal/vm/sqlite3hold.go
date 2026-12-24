//go:build !orochi_nosqlite

package vm

import (
	"sync/atomic"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// A function of the program that SQLite calls runs with the mutex of its
// connection, for as long as it likes, and another thread that uses the
// connection waits for the mutex in the middle of a call of SQLite, which
// nothing can end there. So the methods take the mutex before the calls, in a
// wait that the cancellation of the Run of the thread ends (cancel.go): the
// calls of SQLite then only count its locks.
//
// A hold covers calls that follow one another without Python code between them,
// other than that which SQLite calls: a thread that waited for another one there,
// or for its lock, would keep it from the connection. A call without a hold waits
// until the other thread is done.

// sqliteHeld is what sqliteHold took: the mutex of a connection, or nil.
type sqliteHeld = *sqliteGILMutex

// letGo ends the hold. It needs no GIL, and comes before what can close the
// connection.
func (m *sqliteGILMutex) letGo() {
	if m != nil {
		m.leave()
	}
}

// sqliteHold takes the mutex of db, a handle that stays open meanwhile, for the
// calls of SQLite that follow, or takes nothing in a thread that no cancellation
// interrupts. It returns false when the cancellation ended the wait for another
// thread: the interrupt is raised then, unless an exception is set already, and
// the caller makes none of its calls. ts has the GIL, which the wait releases.
func sqliteHold(ts *ThreadState, db uintptr) (sqliteHeld, bool) {
	if ts.cancel == nil {
		return nil, true
	}
	return sqliteHoldFor(ts, db)
}

// sqliteHoldShared is sqliteHold in the methods that run for every statement and
// row. Only one thread can call them unless the connection, whose statements are
// in set, was made with check_same_thread=False: it has no other one to wait for.
func sqliteHoldShared(ts *ThreadState, set *sqliteStmtSet, db uintptr) (held sqliteHeld, ok bool) {
	ok = true
	if ts.cancel != nil && set.shared != 0 { // written so that it is inlined
		held, ok = sqliteHoldFor(ts, db)
	}
	return
}

// sqliteHoldStmt is sqliteHoldShared for a call with the statement s.
func sqliteHoldStmt(ts *ThreadState, s *sqliteStmtState) (held sqliteHeld, ok bool) {
	ok = true
	if ts.cancel != nil && s.set.shared != 0 {
		held, ok = sqliteHoldForStmt(ts, s.st)
	}
	return
}

func sqliteHoldForStmt(ts *ThreadState, st uintptr) (sqliteHeld, bool) {
	return sqliteHoldFor(ts, sqlite3.Xsqlite3_db_handle(sqliteThreadTLS(ts), st))
}

func sqliteHoldFor(ts *ThreadState, db uintptr) (sqliteHeld, bool) {
	if db == 0 {
		return nil, true
	}
	tls := sqliteThreadTLS(ts)
	m := sqliteMutexOf(sqlite3.Xsqlite3_db_mutex(tls, db))
	if m.enterNow(tls) {
		return m, true
	}
	if _PyInterpreterState_GetFinalizing(ts.interp) == ts {
		// It ends the other threads, and waits for that (sqliteMutexWait).
		return nil, true
	}
	return sqliteHoldTurn(ts, tls, m)
}

// sqliteHoldTurn waits until ts has m, which another thread has, or until the
// cancellation ends the wait.
func sqliteHoldTurn(ts *ThreadState, tls *libc.TLS, m *sqliteGILMutex) (sqliteHeld, bool) {
	for {
		if sqliteHoldEnds(ts) {
			return nil, false
		}
		if sqliteHoldWait(ts, tls, m) {
			return m, true
		}
	}
}

// enterNow enters m, a recursive mutex, if that takes no wait.
func (m *sqliteGILMutex) enterNow(tls *libc.TLS) bool {
	if atomic.LoadInt32(&m.id) == tls.ID {
		m.cnt++
		return true
	}
	if m.TryLock() {
		m.own(tls)
		return true
	}
	return sqliteMutexInherit(tls, m)
}

// sqliteHoldEnds reports whether the cancellation ends the wait of ts for a
// connection, and raises the interrupt when no exception is set.
func sqliteHoldEnds(ts *ThreadState) bool {
	if PyErr_Occurred(ts) != nil {
		return PyThreadState_CancelPending(ts)
	}
	return _PyThreadState_CheckCancel(ts) != 0
}

// sqliteHoldWait waits for m until ts has it, and returns true, or until the
// cancellation has moved on.
func sqliteHoldWait(ts *ThreadState, tls *libc.TLS, m *sqliteGILMutex) bool {
	c, stage, _ := cancel_wait(ts)
	locked, attached := false, false
	defer func() {
		if locked && !attached {
			m.leave() // the thread ends where it wants the GIL
		}
	}()
	save := PyEval_SaveThread(ts)
	switch sqliteMutexWait(tls, ts, m, func() bool { return cancel_moved(c, stage) }) {
	case sqliteMutexLocked:
		m.own(tls)
		locked = true
	case sqliteMutexInherited:
		locked = true
	}
	PyEval_RestoreThread(save)
	attached = true
	return locked
}

// sqliteHoldBoth is sqliteHold for a call that uses two connections. It never
// waits for one while it holds the other (sqliteMutexEnterBoth).
func sqliteHoldBoth(ts *ThreadState, a, b uintptr) (sqliteHeldBoth, bool) {
	if ts.cancel == nil {
		return sqliteHeldBoth{}, true
	}
	tls := sqliteThreadTLS(ts)
	for {
		first, ok := sqliteHoldFor(ts, a)
		if !ok || first == nil {
			return sqliteHeldBoth{}, ok
		}
		if m := sqliteMutexOf(sqlite3.Xsqlite3_db_mutex(tls, b)); m.enterNow(tls) {
			return sqliteHeldBoth{first, m}, true
		}
		first.letGo()
		a, b = b, a
	}
}

type sqliteHeldBoth [2]sqliteHeld

func (h sqliteHeldBoth) letGo() {
	h[1].letGo()
	h[0].letGo()
}
