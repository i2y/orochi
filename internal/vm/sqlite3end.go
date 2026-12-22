//go:build !orochi_nosqlite

// The databases of a run that a memory fault has ended (runtime_end.go):
// orochi's own.
//
// The finalizers and the cleanups that close a database and finalize its
// statements wait for a thread of the interpreter that calls them, and no
// thread of an ended run does. SQLite's file locks are the process's, so an
// open database would keep other interpreters, and the host, from the
// file. So the run keeps the numbers of its open databases, and its Close
// closes them, once no thread of the run is in SQLite any more: a thread
// can be in a long query, which the end of the run interrupts.

package vm

import (
	"runtime/debug"
	"sync/atomic"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

func init() {
	sqliteEndInterrupt = sqliteInterruptEnded
	sqliteEndRelease = sqliteReleaseEnded
}

// sqliteDBOpened records db, which was just opened for the run of ts.
func sqliteDBOpened(ts *ThreadState, db uintptr) {
	e := &ts.interp.runtime.end
	if e.ch == nil {
		return
	}
	e.mu.Lock()
	if e.databases == nil {
		e.databases = make(map[uintptr]struct{})
	}
	e.databases[db] = struct{}{}
	e.mu.Unlock()
}

// sqliteDBClosing takes db, which the caller closes next, off the record. It
// reports false when the end of the run closes it.
func sqliteDBClosing(ts *ThreadState, db uintptr) bool {
	e := &ts.interp.runtime.end
	if e.ch == nil {
		return true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.databases[db]
	delete(e.databases, db)
	return ok
}

// sqliteInterruptEnded interrupts the queries of the run rt, which has
// ended.
func sqliteInterruptEnded(rt *_PyRuntimeState) {
	e := &rt.end
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.databases) == 0 {
		return
	}
	tls := libc.NewTLS()
	for db := range e.databases {
		sqlite3.Xsqlite3_interrupt(tls, db)
	}
	tls.Close()
}

// sqliteReleaseEnded closes the databases of the ended run rt with the
// thread of ts, unless another thread that used SQLite still runs: the
// last of them does it then (run_thread_gone).
func sqliteReleaseEnded(rt *_PyRuntimeState, ts *ThreadState) {
	busy := false
	sqliteTLSs.Lock()
	for _, wp := range sqliteTLSs.tsOf {
		t := wp.Value()
		if t != nil && t != ts && t.interp.runtime == rt && t.thread != ts.thread && !t.thread.gone.Load() {
			busy = true
			break
		}
	}
	sqliteTLSs.Unlock()
	if busy {
		return
	}
	e := &rt.end
	e.mu.Lock()
	databases := e.databases
	e.databases = nil
	e.mu.Unlock()
	if len(databases) == 0 {
		return
	}
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	tls := sqliteThreadTLS(ts)
	for db := range databases {
		sqliteCloseEnded(tls, db)
	}
}

// sqliteCloseEnded closes db with its statements, which no thread uses. The
// panic that ended the run can have left a call of SQLite in the middle, as
// one that called a function of the run's code. The mutex that the call
// held is then nobody's. Should SQLite stumble over what the call left,
// db stays open.
func sqliteCloseEnded(tls *libc.TLS, db uintptr) {
	defer func() { _ = recover() }()
	if m := sqliteMutexOf(sqlite3.Xsqlite3_db_mutex(tls, db)); m != nil && atomic.LoadInt32(&m.id) != 0 {
		m.cnt = 0
		atomic.StoreInt32(&m.id, 0)
		m.Unlock()
	}
	sqliteRemoveCallbacks(tls, db)
	for {
		stmt := sqlite3.Xsqlite3_next_stmt(tls, db, 0)
		if stmt == 0 {
			break
		}
		sqlite3.Xsqlite3_finalize(tls, stmt)
	}
	sqlite3.Xsqlite3_close_v2(tls, db)
}
