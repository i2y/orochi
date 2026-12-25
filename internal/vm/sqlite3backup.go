//go:build !orochi_nosqlite

// Backup, serialization, limits and database configuration of
// Modules/_sqlite/connection.c. See sqlite3module.go for the translation
// notes.

// The notice of Modules/_sqlite/connection.c:
/* connection.c - the connection type
 *
 * Copyright (C) 2004-2010 Gerhard Häring <gh@ghaering.de>
 *
 * This file is part of pysqlite.
 *
 * This software is provided 'as-is', without any express or implied
 * warranty.  In no event will the authors be held liable for any damages
 * arising from the use of this software.
 *
 * Permission is granted to anyone to use this software for any purpose,
 * including commercial applications, and to alter it and redistribute it
 * freely, subject to the following restrictions:
 *
 * 1. The origin of this software must not be misrepresented; you must not
 *    claim that you wrote the original software. If you use this software
 *    in a product, an acknowledgment in the product documentation would be
 *    appreciated but is not required.
 * 2. Altered source versions must be plainly marked as such, and must not be
 *    misrepresented as being the original software.
 * 3. This notice may not be removed or altered from any source distribution.
 */

package vm

import (
	"math"
	"slices"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

/* --- backup --------------------------------------------------------------- */

var sqliteBackupParser = _PyArg_Parser{keywords: []string{"target", "pages", "progress", "name", "sleep"}, fname: "backup"}

func sqliteConnectionBackup(ts *ThreadState, selfV Value, args []Value, kwnames *TupleObject) Value {
	var buf [5]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteBackupParser, 1, 1, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	self := sqliteConnectionCAST(selfV)
	if !PyObject_TypeCheck(unpacked[0], &sqliteConnectionType) {
		_PyArg_BadArgument(ts, "backup", "argument 'target'", sqliteConnectionType.TpName, unpacked[0])
		return NULL
	}
	target := sqliteConnectionCAST(unpacked[0])
	pages := -1
	progress := Py_None
	name := "main"
	sleep := 0.25
	if !unpacked[1].IsNULL() {
		pages = PyLong_AsInt(ts, unpacked[1])
		if pages == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if !unpacked[2].IsNULL() {
		progress = unpacked[2]
	}
	if !unpacked[3].IsNULL() {
		var ok bool
		name, ok = sqliteUTF8Name(ts, "backup", unpacked[3])
		if !ok {
			return NULL
		}
	}
	if !unpacked[4].IsNULL() {
		sleep = PyFloat_AsDouble(ts, unpacked[4])
		if sleep == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}

	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	if !sqliteCheckConnection(ts, target) || !sqliteCheckCallback(ts, target) {
		return NULL
	}
	if target == self {
		PyErr_SetString(ts, PyExc_ValueError, "target cannot be the same connection instance")
		return NULL
	}
	if !Is(progress, Py_None) && !PyCallable_Check(progress) {
		PyErr_SetString(ts, PyExc_TypeError, "progress argument must be a callable")
		return NULL
	}
	if pages == 0 {
		pages = -1
	}
	// orochi: sqlite3guard.go.
	if !sqliteCheckNoTarget(ts, self) || !sqliteCheckNoTarget(ts, target) {
		return NULL
	}
	if sqliteUsesSchema(ts, target.db) {
		sqliteSchemaLockedError(ts, target)
		return NULL
	}

	db, targetDB := sqliteUseDB(self), sqliteUseDB(target)
	defer sqliteUnuseDB(ts, self)
	defer sqliteUnuseDB(ts, target)
	tls := sqliteThreadTLS(ts)
	zdest := sqliteCString(tls, "main")
	zsource := sqliteCString(tls, name)
	// orochi: a dropped cursor of either connection (sqlite3dropped.go).
	if !sqliteSettleReads(ts, self) || !sqliteSettleConnection(ts, target) ||
		pages > 0 && !sqliteBecomeTarget(ts, self, target, db, targetDB) { // orochi: sqlite3guard.go
		libc.Xfree(tls, zdest)
		libc.Xfree(tls, zsource)
		return NULL
	}
	if pages < 0 {
		return sqliteBackupAtOnce(ts, self, target, db, targetDB, tls, zdest, zsource, progress, sleep)
	}
	defer func() {
		if _PyThreadState_IsAttached(ts) { // as sqliteUnuseDB
			target.backups--
		}
	}()
	mutex, targetMutex := sqlite3.Xsqlite3_db_mutex(tls, db), sqlite3.Xsqlite3_db_mutex(tls, targetDB)
	var failed sqliteDBError
	held, ok := sqliteHoldBoth(ts, db, targetDB)
	if !ok {
		libc.Xfree(tls, zdest)
		libc.Xfree(tls, zsource)
		return NULL
	}
	save := PyEval_SaveThread(ts)
	sqliteMutexEnterBoth(tls, mutex, targetMutex)
	var backup uintptr
	if sqliteReads(targetDB) { // orochi: sqlite3guard.go
		failed = sqliteDBError{sqlite3.SQLITE_ERROR, sqlite3.SQLITE_ERROR, "destination database is in use"}
	} else if backup = sqlite3.Xsqlite3_backup_init(tls, targetDB, zdest, db, zsource); backup == 0 {
		failed = sqliteReadDBError(tls, targetDB)
	}
	sqliteMutexLeave(tls, targetMutex)
	sqliteMutexLeave(tls, mutex)
	held.letGo()
	restore_or(save, func() { sqliteBackupLeft(ts, tls, backup, false) })
	libc.Xfree(tls, zdest)
	libc.Xfree(tls, zsource)
	if backup == 0 {
		failed.set(ts, self.state)
		return NULL
	}

	// orochi: a backup that is left open would keep both databases open when
	// progress panics or the thread ends in the middle (runtime_end.go).
	calling, finished := false, false
	defer func() {
		if !finished {
			sqliteBackupLeft(ts, tls, backup, calling)
		}
	}()
	// finish does not wait for a thread that uses one of the connections when the
	// cancellation of the Run has ended the wait (sqliteHold), or an exception is
	// set: it returns sqliteRefused then, and leaves the end to the connection.
	stmts := self.stmts // of db, also when progress closes self
	finish := func() int32 {
		var held sqliteHeldBoth
		if ts.cancel != nil {
			ok := PyErr_Occurred(ts) == nil
			if ok {
				held, ok = sqliteHoldBoth(ts, db, targetDB)
			}
			if !ok {
				finished = true
				sqliteBackupLater(ts, stmts, &sqliteBackup{handle: backup, source: self, target: target, db: db})
				return sqliteRefused
			}
		}
		save := PyEval_SaveThread(ts)
		calling = true
		rc := sqlite3.Xsqlite3_backup_finish(tls, backup)
		finished = true
		held.letGo()
		PyEval_RestoreThread(save)
		return rc
	}
	var rc int32
	for {
		if held, ok = sqliteHoldBoth(ts, db, targetDB); !ok {
			finish()
			return NULL
		}
		call := sqliteBlock2(ts, db, targetDB)
		save = PyEval_SaveThread(ts)
		calling = true
		rc = sqlite3.Xsqlite3_backup_step(tls, backup, int32(pages))
		calling = false
		call.end()
		held.letGo()
		PyEval_RestoreThread(save)

		if !Is(progress, Py_None) {
			remaining := sqlite3.Xsqlite3_backup_remaining(tls, backup)
			pagecount := sqlite3.Xsqlite3_backup_pagecount(tls, backup)
			res := PyObject_Vectorcall(ts, progress,
				[]Value{MakeInt(int64(rc)), MakeInt(int64(remaining)), MakeInt(int64(pagecount))}, nil)
			if res.IsNULL() {
				finish()
				return NULL
			}
		}

		if (rc == sqlite3.SQLITE_BUSY || rc == sqlite3.SQLITE_LOCKED) && !sqliteBackupWait(ts, self, db, tls, sleep) {
			finish()
			return NULL
		}
		if rc != sqlite3.SQLITE_OK && rc != sqlite3.SQLITE_BUSY && rc != sqlite3.SQLITE_LOCKED {
			break
		}
	}

	if rc = finish(); rc == sqliteRefused {
		return NULL
	}
	if rc != sqlite3.SQLITE_OK {
		sqliteSetErrorFromCall(ts, self.state, tls, targetDB, rc)
		return NULL
	}
	return Py_None
}

// sqliteBackup is a backup that its thread has left to the connection of the source.
// It uses both connections until it is finished: SQLite keeps only the source from
// being closed.
type sqliteBackup struct {
	handle         uintptr // 0 when it is finished
	source, target *sqliteConnection
	db             uintptr // of the source
}

// sqliteBackupLater finishes b, now or when no other thread uses the connection of
// the source (sqlite3later.go), whose statements are in stmts, or at the end of the
// run. An exception is set, and the caller uses both connections.
func sqliteBackupLater(ts *ThreadState, stmts *sqliteStmtSet, b *sqliteBackup) {
	sqliteUseDB(b.source)
	sqliteUseDB(b.target)
	b.target.backups++
	e := &ts.interp.runtime.end
	e.mu.Lock()
	e.backups = append(e.backups, b.handle)
	e.mu.Unlock()
	exc := PyErr_GetRaisedException(ts)
	stmts.collected(ts, sqliteLater{backup: b})
	PyErr_SetRaisedException(ts, exc)
}

// finish finishes the backup and gives the connections back, which can close them.
func (b *sqliteBackup) finish(ts *ThreadState) {
	backup := b.handle
	b.handle = 0
	e := &ts.interp.runtime.end
	save := PyEval_SaveThread(ts)
	sqlite3.Xsqlite3_backup_finish(sqliteThreadTLS(ts), backup)
	with_lock(&e.mu, func() {
		e.backups = slices.DeleteFunc(e.backups, func(other uintptr) bool { return other == backup })
	})
	PyEval_RestoreThread(save)
	b.target.backups--
	sqliteUnuseDB(ts, b.target)
	sqliteUnuseDB(ts, b.source)
}

// sqliteBackupLeft finishes backup, which its thread leaves without the end of the
// loop. calling says that it leaves a call, in the middle of a change or of the wait
// for a connection that a thread that has ended was using: the end of the run, which
// inherits the mutexes of the connections, finishes the backup then, and also when the
// thread itself has ended, which could wait for such a mutex.
func sqliteBackupLeft(ts *ThreadState, tls *libc.TLS, backup uintptr, calling bool) {
	if backup == 0 {
		return
	}
	if calling || sqliteThreadEnds(ts) {
		e := &ts.interp.runtime.end
		e.mu.Lock()
		e.backups = append(e.backups, backup)
		e.mu.Unlock()
		return
	}
	sqlite3.Xsqlite3_backup_finish(tls, backup)
}

// sqliteBackupWait waits before a backup of self, from db, tries again to get the lock
// of a database. It returns false with an exception when a signal or the end of
// the Run ends the wait, or when a thread that has ended left db with the lock.
func sqliteBackupWait(ts *ThreadState, self *sqliteConnection, db uintptr, tls *libc.TLS, sleep float64) bool {
	if !sqliteCheckLeft(ts, self.state, db) { // orochi: sqlite3end.go
		return false
	}
	self.state.cursors.settle(ts, collectFailure, nil) // orochi: sqlite3dropped.go
	// orochi: the cancellation of the Run, or the end of the interpreter, ends
	// the wait and the backup, which C tries again for ever.
	ms := int32(sleep * 1000.0)
	if cancel_interrupts(ts) {
		return pysleep(ts, PyTime_t(max(ms, 1))*1000000) >= 0 && _PyThreadState_CheckCancel(ts) == 0
	}
	save := PyEval_SaveThread(ts)
	sqlite3.Xsqlite3_sleep(tls, ms)
	PyEval_RestoreThread(save)
	// orochi: without a progress callback C runs no signal handler, and
	// tries again for ever.
	return PyErr_CheckSignals(ts) >= 0
}

// sqliteBackupAtOnce is the backup in one step (pages < 0) from db, the handle
// of self, to targetDB, that of target. It frees zdest and zsource.
//
// orochi: C lets go of the mutexes of the databases between its calls, and a
// statement of the target that another thread runs there can make the next call
// crash. Here one hold of both mutexes covers all calls, so that other threads
// can use the connections as in C: they wait for the mutex. A step that finds a
// database locked ends the backup, and the next try begins a new one.
//
// When a memory fault ends the run (runtime_end.go), the thread ends where it
// takes the GIL back: the backup is finished then, and the mutexes are left.
func sqliteBackupAtOnce(ts *ThreadState, self, target *sqliteConnection, db, targetDB uintptr, tls *libc.TLS, zdest, zsource uintptr, progress Value, sleep float64) Value {
	defer libc.Xfree(tls, zdest)
	defer libc.Xfree(tls, zsource)
	mutex, targetMutex := sqlite3.Xsqlite3_db_mutex(tls, db), sqlite3.Xsqlite3_db_mutex(tls, targetDB)
	var backup uintptr // not 0 while it is not finished
	defer func() { sqliteBackupLeft(ts, tls, backup, true) }()
	for {
		// Another thread may start a backup in more than one step.
		if !sqliteEnter(ts, self) {
			return NULL
		}
		if !sqliteEnter(ts, target) {
			sqliteLeave(self)
			return NULL
		}
		var rc, remaining, pagecount int32
		var failed sqliteDBError
		held, ok := sqliteHoldBoth(ts, db, targetDB)
		if !ok {
			sqliteLeave(self)
			sqliteLeave(target)
			return NULL
		}
		call := sqliteBlock2(ts, db, targetDB)
		save := PyEval_SaveThread(ts)
		sqliteMutexEnterBoth(tls, mutex, targetMutex)
		backup = sqlite3.Xsqlite3_backup_init(tls, targetDB, zdest, db, zsource)
		begun := backup != 0
		if begun {
			rc = sqlite3.Xsqlite3_backup_step(tls, backup, -1)
			remaining = sqlite3.Xsqlite3_backup_remaining(tls, backup)
			pagecount = sqlite3.Xsqlite3_backup_pagecount(tls, backup)
			sqlite3.Xsqlite3_backup_finish(tls, backup)
			backup = 0
		}
		if rc != sqlite3.SQLITE_DONE {
			failed = sqliteReadDBError(tls, targetDB)
		}
		sqliteMutexLeave(tls, targetMutex)
		sqliteMutexLeave(tls, mutex)
		call.end()
		held.letGo()
		PyEval_RestoreThread(save)
		sqliteLeave(self)
		sqliteLeave(target)

		if begun && !Is(progress, Py_None) {
			res := PyObject_Vectorcall(ts, progress,
				[]Value{MakeInt(int64(rc)), MakeInt(int64(remaining)), MakeInt(int64(pagecount))}, nil)
			if res.IsNULL() {
				return NULL
			}
		}
		if rc == sqlite3.SQLITE_BUSY || rc == sqlite3.SQLITE_LOCKED {
			if !sqliteBackupWait(ts, self, db, tls, sleep) {
				return NULL
			}
			continue
		}
		if rc == sqlite3.SQLITE_DONE {
			return Py_None
		}
		if failed.set(ts, self.state) == sqlite3.SQLITE_OK && PyErr_Occurred(ts) == nil {
			sqliteSetErrorFromCode(ts, self.state, tls, rc)
		}
		return NULL
	}
}

/* --- serialize and deserialize -------------------------------------------- */

var sqliteSerializeParser = _PyArg_Parser{keywords: []string{"name"}, fname: "serialize"}

func sqliteConnectionSerialize(ts *ThreadState, selfV Value, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteSerializeParser, 0, 0, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	name := "main"
	if len(unpacked) > 0 && !unpacked[0].IsNULL() {
		var ok bool
		name, ok = sqliteUTF8Name(ts, "serialize", unpacked[0])
		if !ok {
			return NULL
		}
	}
	self := sqliteConnectionCAST(selfV)
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	if !sqliteEnter(ts, self) { // orochi: sqlite3guard.go
		return NULL
	}
	defer func() {
		if _PyThreadState_IsAttached(ts) { // as sqliteUnuseDB
			sqliteLeave(self)
		}
	}()
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	held, ok := sqliteHold(ts, db)
	if !ok {
		return NULL
	}
	tls := sqliteThreadTLS(ts)
	zname := sqliteCString(tls, name)
	sizep := tls.Alloc(8) // sqlite3_int64
	flags := uint32(sqlite3.SQLITE_SERIALIZE_NOCOPY)
	call := sqliteBlock(ts, db)
	save := PyEval_SaveThread(ts)
	// orochi: C copies the memory of the database after the call, when
	// another thread can have changed or replaced the database. Here the
	// mutex of the connection is held until the copy is made.
	mutex := sqlite3.Xsqlite3_db_mutex(tls, db)
	sqlite3.Xsqlite3_mutex_enter(tls, mutex)
	ts.sqliteRuns = append(ts.sqliteRuns, db) // it runs a PRAGMA
	data := sqlite3.Xsqlite3_serialize(tls, db, zname, sizep, flags)
	if data == 0 {
		flags &^= uint32(sqlite3.SQLITE_SERIALIZE_NOCOPY)
		data = sqlite3.Xsqlite3_serialize(tls, db, zname, sizep, flags)
	}
	sqliteRan(ts, db)
	size := uint64(libc.AtomicLoadNInt64(sizep, 0))
	var copied string
	tooLarge := size > math.MaxInt || allocTooLarge(int(size))
	if data != 0 && size != 0 && !tooLarge {
		copied = string(libc.GoBytes(data, int(size)))
	}
	sqlite3.Xsqlite3_mutex_leave(tls, mutex)
	call.end()
	held.letGo()
	restore_or(save, func() {
		if flags&uint32(sqlite3.SQLITE_SERIALIZE_NOCOPY) == 0 {
			sqlite3.Xsqlite3_free(tls, data)
		}
	})
	tls.Free(8)
	libc.Xfree(tls, zname)
	if data == 0 {
		if _PyThreadState_CheckCancel(ts) != 0 {
			// orochi: the cancellation of the Run ended the call.
			return NULL
		}
		PyErr_Format(ts, asType(self.OperationalError), "unable to serialize '%s'", name)
		return NULL
	}
	if tooLarge {
		if flags&uint32(sqlite3.SQLITE_SERIALIZE_NOCOPY) == 0 {
			sqlite3.Xsqlite3_free(tls, data)
		}
		PyErr_NoMemory(ts)
		return NULL
	}
	res := PyBytes_FromStringAndSize(copied)
	if flags&uint32(sqlite3.SQLITE_SERIALIZE_NOCOPY) == 0 {
		sqlite3.Xsqlite3_free(tls, data)
	}
	return res
}

var sqliteDeserializeParser = _PyArg_Parser{keywords: []string{"", "name"}, fname: "deserialize"}

func sqliteConnectionDeserialize(ts *ThreadState, selfV Value, args []Value, kwnames *TupleObject) Value {
	var buf [2]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteDeserializeParser, 1, 1, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	var data []byte
	var view Py_buffer
	haveView := false
	if PyUnicode_Check(unpacked[0]) {
		s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(unpacked[0]))
		if !ok {
			return NULL
		}
		data = []byte(s)
	} else {
		if PyObject_GetBuffer(ts, unpacked[0], &view, PyBUF_SIMPLE) != 0 {
			return NULL
		}
		haveView = true
		data = view.Buf[:view.Len]
	}
	name := "main"
	if len(unpacked) > 1 && !unpacked[1].IsNULL() {
		var ok bool
		name, ok = sqliteUTF8Name(ts, "deserialize", unpacked[1])
		if !ok {
			if haveView {
				PyBuffer_Release(ts, &view)
			}
			return NULL
		}
	}

	self := sqliteConnectionCAST(selfV)
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) ||
		!sqliteCheckNoTarget(ts, self) || // orochi: sqlite3guard.go
		!sqliteSettleConnection(ts, self) { // orochi: sqlite3dropped.go
		if haveView {
			PyBuffer_Release(ts, &view)
		}
		return NULL
	}
	if sqliteUsesSchema(ts, self.db) {
		if haveView {
			PyBuffer_Release(ts, &view)
		}
		sqliteSchemaLockedError(ts, self)
		return NULL
	}
	if !sqliteEnter(ts, self) { // orochi: sqlite3guard.go
		if haveView {
			PyBuffer_Release(ts, &view)
		}
		return NULL
	}
	entered := true
	leave := func() {
		if entered && _PyThreadState_IsAttached(ts) { // as sqliteUnuseDB
			entered = false
			sqliteLeave(self)
		}
	}
	defer leave()
	tls := sqliteThreadTLS(ts)
	size := uint64(len(data))
	bufptr := sqlite3.Xsqlite3_malloc64(tls, size)
	if bufptr == 0 {
		leave()
		if haveView {
			PyBuffer_Release(ts, &view)
		}
		return PyErr_NoMemory(ts)
	}
	if len(data) != 0 {
		sqliteCopyBuffer(tls, bufptr, data)
	}
	zname := sqliteCString(tls, name)
	flags := uint32(sqlite3.SQLITE_DESERIALIZE_FREEONCLOSE | sqlite3.SQLITE_DESERIALIZE_RESIZEABLE)
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	rc := int32(sqliteRefused)
	if held, ok := sqliteHold(ts, db); ok {
		call := sqliteBlock(ts, db)
		save := PyEval_SaveThread(ts)
		rc = sqlite3.Xsqlite3_deserialize(tls, db, zname, bufptr, sqlite3.Tsqlite3_int64(size), sqlite3.Tsqlite3_int64(size), flags)
		call.end()
		held.letGo()
		PyEval_RestoreThread(save)
	} else {
		sqlite3.Xsqlite3_free(tls, bufptr)
	}
	libc.Xfree(tls, zname)
	leave() // __release_buffer__ can start a backup to self
	if haveView {
		PyBuffer_Release(ts, &view)
	}
	if rc == sqliteRefused {
		return NULL
	}
	if rc != sqlite3.SQLITE_OK {
		sqliteSetErrorFromCall(ts, self.state, tls, db, rc)
		return NULL
	}
	return Py_None
}

/* --- limits --------------------------------------------------------------- */

func sqliteSetlimitImpl(ts *ThreadState, self *sqliteConnection, category, limit int) Value {
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	held, ok := sqliteHold(ts, db)
	if !ok {
		return NULL
	}
	old := sqlite3.Xsqlite3_limit(sqliteThreadTLS(ts), db, int32(category), int32(limit))
	held.letGo()
	if old < 0 {
		PyErr_SetString(ts, asType(self.ProgrammingError), "'category' is out of bounds")
		return NULL
	}
	return MakeInt(int64(old))
}

func sqliteConnectionSetlimit(ts *ThreadState, selfV Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "setlimit", len(args), 2, 2) {
		return NULL
	}
	category := PyLong_AsInt(ts, args[0])
	if category == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	limit := PyLong_AsInt(ts, args[1])
	if limit == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return sqliteSetlimitImpl(ts, sqliteConnectionCAST(selfV), category, limit)
}

func sqliteConnectionGetlimit(ts *ThreadState, selfV, arg Value) Value {
	category := PyLong_AsInt(ts, arg)
	if category == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return sqliteSetlimitImpl(ts, sqliteConnectionCAST(selfV), category, -1)
}

/* --- configuration --------------------------------------------------------- */

func sqliteIsIntConfig(op int) bool {
	switch int32(op) {
	case sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY,
		sqlite3.SQLITE_DBCONFIG_ENABLE_TRIGGER,
		sqlite3.SQLITE_DBCONFIG_ENABLE_FTS3_TOKENIZER,
		sqlite3.SQLITE_DBCONFIG_ENABLE_LOAD_EXTENSION,
		sqlite3.SQLITE_DBCONFIG_NO_CKPT_ON_CLOSE,
		sqlite3.SQLITE_DBCONFIG_ENABLE_QPSG,
		sqlite3.SQLITE_DBCONFIG_TRIGGER_EQP,
		sqlite3.SQLITE_DBCONFIG_RESET_DATABASE,
		sqlite3.SQLITE_DBCONFIG_DEFENSIVE,
		sqlite3.SQLITE_DBCONFIG_WRITABLE_SCHEMA,
		sqlite3.SQLITE_DBCONFIG_DQS_DDL,
		sqlite3.SQLITE_DBCONFIG_DQS_DML,
		sqlite3.SQLITE_DBCONFIG_LEGACY_ALTER_TABLE,
		sqlite3.SQLITE_DBCONFIG_ENABLE_VIEW,
		sqlite3.SQLITE_DBCONFIG_LEGACY_FILE_FORMAT,
		sqlite3.SQLITE_DBCONFIG_TRUSTED_SCHEMA:
		return true
	default:
		return false
	}
}

// sqliteDBConfigBool is sqlite3_db_config(db, op, enable, &actual).
func sqliteDBConfigBool(tls *libc.TLS, db uintptr, op, enable int) (int32, int) {
	const vaSlot = 8
	va := libc.Xmalloc(tls, typesSizeT(2*vaSlot))
	if va == 0 {
		return sqlite3.SQLITE_NOMEM, 0
	}
	actualp := tls.Alloc(8) // int
	rc := sqlite3.Xsqlite3_db_config(tls, db, int32(op), libc.VaList(va, int32(enable), actualp))
	actual := int(libc.AtomicLoadNInt32(actualp, 0))
	tls.Free(8)
	libc.Xfree(tls, va)
	return rc, actual
}

func sqliteConnectionSetconfigImpl(ts *ThreadState, self *sqliteConnection, op, enable int) Value {
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	if !sqliteIsIntConfig(op) {
		PyErr_Format(ts, PyExc_ValueError, "unknown config 'op': %d", op)
		return NULL
	}
	tls := sqliteThreadTLS(ts)
	held, ok := sqliteHold(ts, db)
	if !ok {
		return NULL
	}
	rc, actual := sqliteDBConfigBool(tls, db, op, enable)
	held.letGo()
	if rc != sqlite3.SQLITE_OK {
		sqliteSetErrorFromCall(ts, self.state, tls, db, rc)
		return NULL
	}
	if enable != actual {
		PyErr_SetString(ts, asType(self.OperationalError), "Unable to set config")
		return NULL
	}
	return Py_None
}

func sqliteConnectionSetconfig(ts *ThreadState, selfV Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "setconfig", len(args), 1, 2) {
		return NULL
	}
	op := PyLong_AsInt(ts, args[0])
	if op == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	enable := 1
	if len(args) == 2 {
		enable = PyObject_IsTrue(ts, args[1])
		if enable < 0 {
			return NULL
		}
	}
	return sqliteConnectionSetconfigImpl(ts, sqliteConnectionCAST(selfV), op, enable)
}

func sqliteConnectionGetconfig(ts *ThreadState, selfV, arg Value) Value {
	op := PyLong_AsInt(ts, arg)
	if op == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	self := sqliteConnectionCAST(selfV)
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	if !sqliteIsIntConfig(op) {
		PyErr_Format(ts, PyExc_ValueError, "unknown config 'op': %d", op)
		return NULL
	}
	tls := sqliteThreadTLS(ts)
	held, ok := sqliteHold(ts, db)
	if !ok {
		return NULL
	}
	rc, current := sqliteDBConfigBool(tls, db, op, -1)
	held.letGo()
	if rc != sqlite3.SQLITE_OK {
		sqliteSetErrorFromCall(ts, self.state, tls, db, rc)
		return NULL
	}
	return PyBool_FromLong(current != 0)
}
