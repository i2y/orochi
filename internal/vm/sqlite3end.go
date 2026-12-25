//go:build !orochi_nosqlite

// The databases of a run that a memory fault has ended (runtime_end.go):
// orochi's own.
//
// The finalizers and the cleanups that close a database and finalize its
// statements wait for a thread of the interpreter that calls them, and no
// thread of an ended run does. SQLite's file locks are the process's, so an
// open database would keep other interpreters, and the host, from the
// file. So the run keeps the numbers of its open databases, and closes them
// once no thread of the run can use one any more: a thread can be in a long
// query, which the end of the run interrupts, or hold the GIL in a long
// operation, after which it uses a connection before it looks whether the
// run has ended.
//
// The fault, or the end of the run in a function of the program that SQLite
// calls, leaves a call of SQLite in the middle, with the mutexes that it
// holds: that of its connection, and those of the caches that the connection
// shares with others (cache=shared), also of other interpreters. They stay
// locked while the databases of the run are closed, by a thread that inherits
// them (sqliteMutexInherit), and are unlocked then. The mutexes that SQLite has for the whole process are held
// by no such call: it calls no function of the program with them and touches
// no mapped memory, and a thread that waits for a mutex, or for the GIL,
// inside SQLite does not end there (sqliteMutexLockBlocking).

package vm

import (
	"runtime"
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

// sqliteOwnerGone reports whether the thread whose TLS has the number id
// has ended with its run.
func sqliteOwnerGone(id int32) bool {
	sqliteTLSs.Lock()
	defer sqliteTLSs.Unlock()
	for tls, wp := range sqliteTLSs.tsOf {
		if tls.ID == id {
			t := wp.Value()
			return t != nil && run_has_ended(t) && t.thread.gone.Load()
		}
	}
	return false
}

// sqliteReleaseEnded closes the databases of the ended run rt with the
// thread of ts, which holds no GIL, and returns true, unless another thread
// holds a GIL of the run, or has used SQLite and still runs: the last of them
// does it then (run_thread_gone). A thread that runs Python code when the run
// ends can still open a database before it notices: each thread that ends
// closes those that there are.
func sqliteReleaseEnded(rt *_PyRuntimeState, ts *ThreadState) (done bool) {
	rt.end.releaseMu.Lock()
	defer rt.end.releaseMu.Unlock()
	// The GILs first. A thread that takes one from now on finds that the run
	// has ended (take_gil), but in the middle of a call of SQLite
	// (sqliteAttach): that one has a TLS, and so has each thread that
	// released its GIL to call SQLite.
	if run_holds_gil(rt) {
		return false
	}
	// The TLSs of the run, by number.
	tlss := map[int32]*libc.TLS{}
	busy := false
	sqliteTLSs.Lock()
	for tls, wp := range sqliteTLSs.tsOf {
		t := wp.Value()
		if t == nil || t.interp.runtime != rt {
			continue
		}
		tlss[tls.ID] = tls
		if t.thread != ts.thread && !t.thread.gone.Load() {
			busy = true
		}
	}
	sqliteTLSs.Unlock()
	if busy {
		return false
	}
	if len(tlss) == 0 {
		return true
	}
	e := &rt.end
	e.mu.Lock()
	databases := e.databases
	e.databases = nil
	e.mu.Unlock()
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	// The TLS of ts, whose sandbox says which files SQLite may delete.
	tls := sqliteThreadTLS(ts)
	defer runtime.KeepAlive(ts) // the TLS knows it by a weak pointer
	tlss[tls.ID] = tls
	sqliteHeirs.Store(tls.ID, tlss)
	sqliteHeirCount.Add(1)
	defer func() {
		sqliteForgetMutexes(tlss)
		sqliteHeirs.Delete(tls.ID)
		sqliteHeirCount.Add(-1)
	}()
	for db := range databases {
		sqliteCloseEnded(tls, db)
	}
	return true
}

// sqliteCloseEnded closes db with its statements, which no thread uses, with
// tls, an heir of the threads of the run (sqliteMutexInherit). Should SQLite
// stumble over what a call that never ended left, db stays open.
func sqliteCloseEnded(tls *libc.TLS, db uintptr) {
	defer func() { _ = recover() }()
	sqliteRemoveCallbacks(tls, db)
	// What was not committed is rolled back, and nothing else is written: no
	// checkpoint of a WAL, whose index can be the memory that is gone.
	if args := libc.Xmalloc(tls, 16); args != 0 {
		sqlite3.Xsqlite3_db_config(tls, db, sqlite3.SQLITE_DBCONFIG_NO_CKPT_ON_CLOSE, libc.VaList(args, int32(1), uintptr(0)))
		libc.Xfree(tls, args)
	}
	for {
		stmt := sqlite3.Xsqlite3_next_stmt(tls, db, 0)
		if stmt == 0 {
			break
		}
		sqlite3.Xsqlite3_finalize(tls, stmt)
	}
	sqlite3.Xsqlite3_close_v2(tls, db)
}

// sqliteForgetMutexes unlocks the mutexes that a TLS of tlss still has: no
// call of SQLite is under way on any of them.
func sqliteForgetMutexes(tlss map[int32]*libc.TLS) {
	forget := func(m *sqliteGILMutex) {
		if id := atomic.LoadInt32(&m.id); id != 0 && tlss[id] != nil {
			m.forget()
		}
	}
	for typ := int32(sqlite3.SQLITE_MUTEX_STATIC_MASTER); typ <= sqlite3.SQLITE_MUTEX_STATIC_VFS3; typ++ {
		forget(sqliteStaticMutex(typ))
	}
	for shard := range sqliteMutexShards {
		if sp := sqliteMutexShards[shard].Load(); sp != nil {
			for slot := range sp.objects {
				forget(&sp.objects[slot])
			}
		}
	}
}
