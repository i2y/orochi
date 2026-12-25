//go:build !orochi_nosqlite

// The databases of a run that has ended while its threads used them: orochi's
// own. A memory fault has ended it (runtime_end.go), or the ordinary end of its
// main interpreter, with threads that end with it (run_finalized).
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
// them (sqliteMutexInherit), and are unlocked then. So does the thread that
// finalizes an interpreter inherit them, which finalizes the statements and the
// connections that the threads do not use. The mutexes that SQLite has for the
// whole process are held by no such call: it calls no function of the program
// with them and touches no mapped memory. A thread that waits for a mutex inside
// SQLite does not end there with its run, and with its interpreter only after it
// has unlocked the mutex (sqliteMutexLockBlocking).

package vm

import (
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"unsafe"
	"weak"

	"modernc.org/libc"
	"modernc.org/libc/sys/types"
	sqlite3 "modernc.org/sqlite/lib"
)

func init() {
	sqliteEndInterrupt = sqliteInterruptEnded
	sqliteEndRelease = sqliteReleaseEnded
	sqliteThreadLeaves = sqliteKeepMutexes
}

// sqliteDBOpened records db, which was just opened for the run of ts, or whose
// close has not ended.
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

// sqliteDBCloses counts a thread of the run of ts that closes a database, for
// run_finalized, until the caller calls the function that it returns.
func sqliteDBCloses(ts *ThreadState) (closed func()) {
	e := &ts.interp.runtime.end
	count := func(n int) { with_lock(&e.mu, func() { e.closes += n }) }
	count(1)
	return func() { count(-1) }
}

// sqliteDBStays records db, which the caller closes next, until SQLite frees it,
// and with it its mutex: SQLite keeps it, with its locks, as long as it has a
// statement or a Blob. The cursors and the Blobs of a connection go on with those
// of the database that it had before a second __init__.
func sqliteDBStays(ts *ThreadState, db uintptr) {
	e := &ts.interp.runtime.end
	if e.ch == nil {
		return
	}
	sqliteMutexOf(sqlite3.Xsqlite3_db_mutex(sqliteThreadTLS(ts), db)).freed = func() {
		e.mu.Lock()
		delete(e.databases, db)
		e.mu.Unlock()
	}
	sqliteDBOpened(ts, db)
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

// sqliteThreadEnds reports whether the thread of ts ends when it wants the GIL:
// its run has ended, or its interpreter is finalized.
func sqliteThreadEnds(ts *ThreadState) bool {
	return run_has_ended(ts) || ts.state.Load() == _Py_THREAD_SHUTTING_DOWN
}

// sqliteRefusesCallbacks reports whether a function of the program that SQLite
// calls with the thread of ts does not run: the thread ends when it wants the GIL,
// the program is over and ts closes its databases (run_finalized), or a panic waits
// for the end of the call of SQLite (panic_waits).
func sqliteRefusesCallbacks(ts *ThreadState) bool {
	return sqliteThreadEnds(ts) || ts.interp.runtime.end.finalized.Load() || ts.thread.panicked != nil
}

// sqliteFail makes the statement of db that is calling a function of the program
// fail, for a function that does not run: SQLite would otherwise go on, and commit,
// with NULL for the result of the function, or with two texts that are equal for the
// collation, which damages an index. The error is that of a failed allocation: it is
// the one that SQLite looks for after each call, also of a function that has no way
// to report an error, and before each commit. The caller has the mutex of db.
func sqliteFail(tls *libc.TLS, db uintptr) {
	if db == 0 {
		return
	}
	// The exported function that sets the error wants the context of a function
	// call, of which it uses the result and, of that, the connection.
	const context = unsafe.Sizeof(sqlite3.Tsqlite3_context{})
	const size = context + unsafe.Sizeof(sqlite3.TMem{})
	p := tls.Alloc(int(size))
	defer tls.Free(int(size))
	libc.Xmemset(tls, p, 0, types.Size_t(size))
	libc.AtomicStoreNUintptr(p+unsafe.Offsetof(sqlite3.Tsqlite3_context{}.FpOut), p+context, 0)
	libc.AtomicStoreNUintptr(p+context+unsafe.Offsetof(sqlite3.TMem{}.Fdb), db, 0)
	sqlite3.Xsqlite3_result_error_nomem(tls, p)
}

// sqliteForgetCalls makes SQLite forget the calls with the connection db that threads
// have left in the middle when they ended. What such a call compiled, or connected as a
// virtual table, was in the stack of its thread, which is gone, and SQLite would write
// an error into it. In a commit so was the list of the virtual tables that have changes,
// and SQLite would wait for its return with the end of the transaction. As long as a
// call runs SQLite takes an error of its memory for one that lasts.
func sqliteForgetCalls(db uintptr) {
	if libc.AtomicLoadNUintptr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FaVTrans), 0) == 0 {
		libc.AtomicStoreNInt32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FnVTrans), 0, 0)
	}
	libc.AtomicStoreNUintptr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FpParse), 0, 0)
	libc.AtomicStoreNUintptr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FpVtabCtx), 0, 0)
	libc.AtomicStoreNInt32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FnVdbeExec), 0, 0)
	libc.AtomicStoreNUint8(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FmallocFailed), 0, 0)
}

// sqliteLeftInCall is called at the end of the thread of ts for the connection whose
// mutex is m, when the thread leaves a call of SQLite with it in the middle, before
// the thread that finalizes the interpreter uses the connection. The rest of the call
// would have put back what it had changed for a while: during a compilation there can
// be no authorizer, or errors that do not count. So SQLite compiles no statement with
// the connection any more: it believes that a call runs and that there is no memory.
func sqliteLeftInCall(ts *ThreadState, m *sqliteGILMutex) {
	if m.db == 0 {
		return // that of a cache
	}
	m.left = true
	sqliteForgetCalls(m.db)
	libc.AtomicStoreNInt32(m.db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FnVdbeExec), 1, 0)
	sqliteFail(sqliteThreadTLS(ts), m.db)
}

// sqliteLeftError is the error of a connection that was left in the middle of a call:
// not that there is no memory (sqliteLeftInCall).
var sqliteLeftError = sqliteDBError{sqlite3.SQLITE_INTERRUPT, sqlite3.SQLITE_INTERRUPT, "interrupted"}

// sqliteCheckLeft is called before the program uses db, an open handle or 0, for a
// statement, a Blob or a backup, which reads and writes also where SQLite compiles
// nothing. It returns false with an exception in a finalizer at the end of the
// interpreter, when a thread has left a call with db in the middle, and waits for one
// that is about to.
func sqliteCheckLeft(ts *ThreadState, state *sqliteState, db uintptr) bool {
	if _PyInterpreterState_GetFinalizing(ts.interp) != ts || db == 0 {
		return true
	}
	tls := sqliteThreadTLS(ts)
	mutex := sqlite3.Xsqlite3_db_mutex(tls, db)
	sqliteMutexEnter(tls, mutex)
	left := sqliteMutexOf(mutex).left
	sqliteMutexLeave(tls, mutex)
	if left {
		sqliteLeftError.set(ts, state)
	}
	return !left
}

// sqliteOfLeftCall reports whether rc, of the reset or the end of a statement, comes
// from what sqliteLeftInCall does: no error to tell of.
func sqliteOfLeftCall(ts *ThreadState, rc int32) bool {
	return rc == sqlite3.SQLITE_NOMEM && _PyInterpreterState_GetFinalizing(ts.interp) == ts
}

// sqliteOwner returns the thread state of the thread whose TLS has the number
// id, or nil.
func sqliteOwner(id int32) *ThreadState {
	sqliteTLSs.Lock()
	defer sqliteTLSs.Unlock()
	for tls, thread := range sqliteTLSs.tsOf {
		if tls.ID == id {
			return thread.ts.Value()
		}
	}
	return nil
}

// sqliteOwnerGone reports whether the thread whose TLS has the number id
// has ended with its run or its interpreter, or ends with it and waits for a mutex
// of SQLite itself: its owner can be the thread that asks, or wait for that one.
func sqliteOwnerGone(id int32) bool {
	t := sqliteOwner(id)
	return t != nil && sqliteThreadEnds(t) && (t.thread.gone.Load() || t.sqliteWaits.Load() != nil)
}

// sqliteEndOwner ends the statement or the wait of the thread whose TLS has the
// number id, when it is one that ends with the interpreter that ts finalizes: ts
// waits for a mutex of SQLite that it has. When it waits for another mutex itself,
// sqliteEndOwner ends the thread that has that one: the first ends then
// (sqliteOwnerGone). The other threads go on to the end of the finalization
// (cancel_end_waits). sqliteEndOwner returns the number of the thread, and does nothing
// to the one that it has ended before.
func sqliteEndOwner(ts *ThreadState, id, ended int32) int32 {
	sqliteTLSs.Lock()
	threads := len(sqliteTLSs.tsOf)
	sqliteTLSs.Unlock()
	for range threads { // They can wait for each other.
		t := sqliteOwner(id)
		if t == nil || t.interp != ts.interp || t.state.Load() != _Py_THREAD_SHUTTING_DOWN {
			break
		}
		if waits := t.sqliteWaits.Load(); waits != nil {
			id = atomic.LoadInt32(waits)
		} else if id != ended {
			cancel_end_wait(t)
			t.interp.endingPipe.finish()
			return id
		} else {
			break
		}
	}
	return ended
}

// sqliteLeft has, by the numbers of their TLSs, the thread states of the threads
// that ended with their interpreter in the middle of a call of SQLite, until the
// databases of the run are closed.
var sqliteLeft struct {
	sync.Mutex
	threads map[int32]*ThreadState
}

// sqliteKeepMutexes is called at the end of the thread of ts, which ends with its
// interpreter. When it was in a function of the program that SQLite called, it
// keeps its mutexes for the thread that finalizes the interpreter, and for that
// which closes the databases. A mutex of the whole process, which it can only have
// had when it waited for another one, is unlocked: nothing is half done then.
func sqliteKeepMutexes(ts *ThreadState) {
	if ts.sqliteID == 0 {
		return
	}
	keeps := false
	sqliteEachMutex(func(m *sqliteGILMutex, static bool) {
		if atomic.LoadInt32(&m.id) != ts.sqliteID {
			return
		}
		if static {
			m.forget()
		} else {
			sqliteLeftInCall(ts, m)
			keeps = true
		}
	})
	if !keeps {
		return
	}
	sqliteLeft.Lock()
	defer sqliteLeft.Unlock()
	if sqliteLeft.threads == nil {
		sqliteLeft.threads = make(map[int32]*ThreadState)
	}
	sqliteLeft.threads[ts.sqliteID] = ts
	sqliteHeirCount.Add(1)
}

// sqliteLeaveOpen is called when the thread of ts ends in its wait for m. In the
// middle of sqlite3_open_v2, m is that of a cache that the new connection shares with
// others (cache=shared), which has counted it already. Nobody closes a connection that
// is not open yet, so the end of the run takes it off the count (sqliteUncount): the
// cache, and the database file with its locks, would stay open.
func sqliteLeaveOpen(tls *libc.TLS, ts *ThreadState, m *sqliteGILMutex) {
	opens := false
	sqliteEachMutex(func(own *sqliteGILMutex, _ bool) {
		// The mutex of a connection that sqlite3_open_v2 has not returned.
		if atomic.LoadInt32(&own.id) == tls.ID && own.recursive && own.db == 0 {
			opens = true
		}
	})
	if !opens {
		return
	}
	e := &ts.interp.runtime.end
	e.mu.Lock()
	defer e.mu.Unlock()
	e.caches = append(e.caches, uintptr(unsafe.Pointer(m)))
}

// sqliteUncount takes one connection off the count of the cache whose mutex is m, if
// it is one of a connection of databases (sqliteLeaveOpen).
func sqliteUncount(tls *libc.TLS, m uintptr, databases map[uintptr]struct{}) {
	for db := range databases {
		files := libc.AtomicLoadNUintptr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FaDb), 0)
		for i := range uintptr(libc.AtomicLoadNInt32(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FnDb), 0)) {
			tree := libc.AtomicLoadNUintptr(files+i*unsafe.Sizeof(sqlite3.TDb{})+unsafe.Offsetof(sqlite3.TDb{}.FpBt), 0)
			if tree == 0 {
				continue
			}
			cache := libc.AtomicLoadNUintptr(tree+unsafe.Offsetof(sqlite3.TBtree{}.FpBt), 0)
			mutex := sqliteMutexOf(libc.AtomicLoadNUintptr(cache+unsafe.Offsetof(sqlite3.TBtShared{}.Fmutex), 0))
			if uintptr(unsafe.Pointer(mutex)) != m {
				continue
			}
			list := sqliteMutexAlloc(tls, sqlite3.SQLITE_MUTEX_STATIC_MASTER)
			sqliteMutexEnter(tls, list)
			count := cache + unsafe.Offsetof(sqlite3.TBtShared{}.FnRef)
			libc.AtomicStoreNInt32(count, libc.AtomicLoadNInt32(count, 0)-1, 0)
			sqliteMutexLeave(tls, list)
			return
		}
	}
}

// sqliteLeftTo reports whether the owner of a mutex, the number of a TLS, is a
// thread that has ended with the interpreter that the thread of tls finalizes.
func sqliteLeftTo(tls *libc.TLS, owner int32) bool {
	sqliteLeft.Lock()
	t := sqliteLeft.threads[owner]
	sqliteLeft.Unlock()
	if t == nil {
		return false
	}
	ts := sqliteTSOfTLS(tls)
	return ts != nil && ts.interp.runtime == t.interp.runtime && _PyInterpreterState_GetFinalizing(ts.interp) == ts
}

// sqliteReleaseEnded closes the databases of the ended run rt with the
// thread of ts, which holds no GIL, and returns true, unless another thread
// holds a GIL of the run, or has used SQLite and still runs: the last of them
// does it then (run_thread_gone, threadEnded). A thread that runs Python code
// when the run ends can still open a database before it notices: each thread
// that ends closes those that there are.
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
	run := weak.Make(rt)
	sqliteTLSs.Lock()
	for tls, thread := range sqliteTLSs.tsOf {
		if thread.rt != run {
			continue
		}
		t := thread.ts.Value()
		if t == nil {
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
	defer run_unkeep_files(rt)
	e := &rt.end
	e.mu.Lock()
	databases, backups, caches := e.databases, e.backups, e.caches
	e.databases, e.backups, e.caches = nil, nil, nil
	e.mu.Unlock()
	// The thread that opened a database can be gone, with its TLS.
	if len(tlss) == 0 && len(databases) == 0 {
		return true
	}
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
		sqliteLeft.Lock()
		defer sqliteLeft.Unlock()
		for id, t := range sqliteLeft.threads {
			if t.interp.runtime == rt {
				delete(sqliteLeft.threads, id)
				sqliteHeirCount.Add(-1)
			}
		}
	}()
	for _, m := range caches {
		sqliteUncount(tls, m, databases)
	}
	for _, backup := range backups {
		sqliteFinishEnded(tls, backup)
	}
	for db := range databases {
		sqliteCloseEnded(tls, db)
	}
	return true
}

// sqliteFinishEnded finishes backup, which would keep its source open, as
// sqliteCloseEnded closes a database.
func sqliteFinishEnded(tls *libc.TLS, backup uintptr) {
	defer func() { _ = recover() }()
	sqlite3.Xsqlite3_backup_finish(tls, backup)
}

// sqliteCloseEnded closes db with its statements, which no thread uses, with
// tls, an heir of the threads of the run (sqliteMutexInherit). Should SQLite
// stumble over what a call that never ended left, db stays open.
//
// A statement in progress, one whose thread ended in a function that it called or
// one with rows that were not fetched, ends with the error of an interruption:
// without an error SQLite takes it for complete and, outside a transaction, commits
// the part of its changes that it had made.
//
// The thread that closed db can have ended in the middle (sqliteCloseDB): SQLite
// refuses a connection that it had begun to close.
func sqliteCloseEnded(tls *libc.TLS, db uintptr) {
	defer func() { _ = recover() }()
	sqliteForgetCalls(db)
	state := db + unsafe.Offsetof(sqlite3.Tsqlite3{}.FeOpenState)
	if p := *(**uint8)(unsafe.Pointer(&state)); *p == sqlite3.SQLITE_STATE_ZOMBIE {
		*p = sqlite3.SQLITE_STATE_OPEN
	}
	sqliteRemoveCallbacks(tls, db)
	// What was not committed is rolled back, and nothing else is written: no
	// checkpoint of a WAL, whose index can be the memory that is gone.
	if args := libc.Xmalloc(tls, 16); args != 0 {
		sqlite3.Xsqlite3_db_config(tls, db, sqlite3.SQLITE_DBCONFIG_NO_CKPT_ON_CLOSE, libc.VaList(args, int32(1), uintptr(0)))
		libc.Xfree(tls, args)
	}
	// The reset of a statement closes its cursors, and a cursor of a virtual table
	// finalizes the statements that it has. They are newer, and next_stmt goes from the
	// newest statement to the oldest.
	for stmt := sqlite3.Xsqlite3_next_stmt(tls, db, 0); stmt != 0; stmt = sqlite3.Xsqlite3_next_stmt(tls, db, stmt) {
		if !sqliteCompiled(stmt) {
			continue
		}
		if sqlite3.Xsqlite3_stmt_busy(tls, stmt) != 0 {
			libc.AtomicStoreNInt32(stmt+unsafe.Offsetof(sqlite3.TVdbe{}.Frc), sqlite3.SQLITE_INTERRUPT, 0)
		}
		sqlite3.Xsqlite3_reset(tls, stmt)
	}
	// sqlite3_close disconnects the virtual tables, which finalize the statements and
	// close the Blobs that they keep, and leaves db open when one of the program is left.
	sqliteFinalizeEnded(tls, db, false)
	if sqlite3.Xsqlite3_close(tls, db) == sqlite3.SQLITE_OK {
		return
	}
	sqliteFinalizeEnded(tls, db, true)
	// The statements that are left now are of a virtual table that no list of SQLite
	// has: its thread ended while the table was made, or in a commit. They would keep db
	// open, with its file. Nothing uses them any more. They cannot be finalized: one that
	// reads another virtual table can disconnect that one, which finalizes its own.
	libc.AtomicStoreNUintptr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FpVdbe), 0, 0)
	sqlite3.Xsqlite3_close_v2(tls, db)
}

// sqliteCompiled reports whether SQLite has compiled stmt. It has not when the thread
// ended in an authorizer: such a statement has fields that are not set yet, and no
// SQL. It can be finalized, but after a reset SQLite takes it for a whole one.
func sqliteCompiled(stmt uintptr) bool {
	state := stmt + unsafe.Offsetof(sqlite3.TVdbe{}.FeVdbeState)
	return **(**uint8)(unsafe.Pointer(&state)) != sqlite3.VDBE_INIT_STATE
}

// sqliteFinalizeEnded finalizes the statements of db, with those of Blobs, which have
// no SQL, if blobs is set. It leaves the statements that a table of fts5 or rtree
// prepares for itself, with a flag that no statement of the program has: the table
// finalizes them.
func sqliteFinalizeEnded(tls *libc.TLS, db uintptr, blobs bool) {
	for stmt := sqlite3.Xsqlite3_next_stmt(tls, db, 0); stmt != 0; {
		flags := stmt + unsafe.Offsetof(sqlite3.TVdbe{}.FprepFlags)
		if **(**uint8)(unsafe.Pointer(&flags))&sqlite3.SQLITE_PREPARE_PERSISTENT != 0 || !blobs && sqliteCompiled(stmt) && sqlite3.Xsqlite3_sql(tls, stmt) == 0 {
			stmt = sqlite3.Xsqlite3_next_stmt(tls, db, stmt)
			continue
		}
		sqlite3.Xsqlite3_finalize(tls, stmt)
		stmt = sqlite3.Xsqlite3_next_stmt(tls, db, 0) // that one can have finalized others
	}
}

// sqliteForgetMutexes unlocks the mutexes that a TLS of tlss still has: no
// call of SQLite is under way on any of them.
func sqliteForgetMutexes(tlss map[int32]*libc.TLS) {
	sqliteEachMutex(func(m *sqliteGILMutex, static bool) {
		if id := atomic.LoadInt32(&m.id); id != 0 && tlss[id] != nil {
			m.forget()
		}
	})
}

// sqliteEachMutex calls f for each mutex of SQLite. static says that it is one of
// the whole process.
func sqliteEachMutex(f func(m *sqliteGILMutex, static bool)) {
	for typ := int32(sqlite3.SQLITE_MUTEX_STATIC_MASTER); typ <= sqlite3.SQLITE_MUTEX_STATIC_VFS3; typ++ {
		f(sqliteStaticMutex(typ), true)
	}
	for shard := range sqliteMutexShards {
		if sp := sqliteMutexShards[shard].Load(); sp != nil {
			for slot := range sp.objects {
				f(&sp.objects[slot], false)
			}
		}
	}
}
