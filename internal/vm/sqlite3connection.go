//go:build !orochi_nosqlite

// Translates Modules/_sqlite/connection.c of CPython 3.14.6: the
// sqlite3.Connection type. Callback registration is in sqlite3callbacks.go;
// backup, serialize and Blob creation are here but use helpers of the other
// sqlite3 files. See sqlite3module.go for the translation notes.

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
	"strings"
	"weak"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

type sqliteConnection struct {
	Object
	db    uintptr
	state *sqliteState

	detectTypes          int
	isolationLevel       string
	isolationLevelIsNone bool
	autocommit           int
	checkSameThread      int
	initialized          int
	threadIdent          uint64

	statementCache Value
	cursors        Value
	blobs          Value
	createdCursors int

	rowFactory  Value
	textFactory Value

	traceCtx      *sqliteCallbackContext
	progressCtx   *sqliteCallbackContext
	authorizerCtx *sqliteCallbackContext
	sandboxAuth   *sqliteSandboxAuth // orochi: in a sandbox (sqlite3sandbox.go)

	// Exception objects (C's borrowed references).
	Warning           Value
	Error             Value
	InterfaceError    Value
	DatabaseError     Value
	DataError         Value
	OperationalError  Value
	IntegrityError    Value
	InternalError     Value
	ProgrammingError  Value
	NotSupportedError Value

	// stmts is the set of the statements of db that are not finalized.
	stmts *sqliteStmtSet

	// users counts the calls that use a database handle of the connection
	// (sqliteUseDB), and closing holds the handles that close() or a second
	// __init__ has left to them.
	users   int
	closing []sqliteClosing
	// backups counts the backups in progress that write to the database of the
	// connection in more than one step (sqliteCheckNoTarget).
	backups int
	// entered counts the calls of SQLite that sqliteEnter let through and that
	// have not returned.
	entered int
	// closedBy is the id of the thread state that closed the connection.
	closedBy uint64
}

// sqliteClosing is a handle to close, and the set of its statements when they
// go with it.
type sqliteClosing struct {
	db    uintptr
	stmts *sqliteStmtSet
}

// sqliteUseDB returns the database handle of self for a call that releases
// the GIL while it uses the handle, or that runs Python code before it uses it
// again. sqliteUnuseDB ends the use. Most functions of SQLite take the mutex
// of the handle, and waiting for it releases the GIL (sqliteMutexLockBlocking).
//
// orochi: C reads self->db again after each such point, where another thread
// (check_same_thread=False) or a callback can have closed the connection: the
// handle is NULL or freed then, and the process crashes. Here the last user
// closes the handle. Both functions need the GIL, which guards users.
func sqliteUseDB(self *sqliteConnection) uintptr {
	self.users++
	return self.db
}

func sqliteUnuseDB(ts *ThreadState, self *sqliteConnection) {
	if !_PyThreadState_IsAttached(ts) {
		return // orochi: the thread ends without the GIL (runtime_end.go)
	}
	self.users--
	for self.users == 0 && len(self.closing) > 0 {
		c := self.closing[0]
		self.closing = self.closing[1:]
		sqliteStmtsRelease(ts, self.state, c.stmts)
		sqliteCloseDB(ts, c.db)
	}
}

// sqliteGetAutocommit is sqlite3_get_autocommit of the handle of self, which
// waits for the mutex of the handle.
func sqliteGetAutocommit(ts *ThreadState, self *sqliteConnection) int32 {
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	return sqlite3.Xsqlite3_get_autocommit(sqliteThreadTLS(ts), db)
}

func sqliteCloseDB(ts *ThreadState, db uintptr) {
	if run_has_ended(ts) {
		return // orochi: the end of the run closes it (sqlite3end.go)
	}
	sqliteCloseExpiredBlobs(ts, db) // orochi: sqlite3guard.go
	if !sqliteDBClosing(ts, db) {
		return // orochi: sqlite3end.go
	}
	tls := sqliteThreadTLS(ts)
	save := PyEval_SaveThread(ts)
	// The v2 close call always returns SQLITE_OK if given a valid database
	// pointer (which we do), so we can safely ignore the return value.
	sqlite3.Xsqlite3_close_v2(tls, db)
	PyEval_RestoreThread(save)
}

func sqliteConnectionCAST(op Value) *sqliteConnection { return cast[sqliteConnection](op.O) }

var sqliteConnectionType TypeObject

func sqliteStateOfConnection(ts *ThreadState, self *sqliteConnection) *sqliteState {
	if self.state != nil {
		return self.state
	}
	return sqlite_get_state(ts)
}

// sqliteProgrammingError raises the ProgrammingError of the state of con
// with message, or the exception that making the state raised.
func sqliteProgrammingError(ts *ThreadState, con *sqliteConnection, message string) {
	if state := sqliteStateOfConnection(ts, con); state != nil {
		PyErr_SetString(ts, asType(state.ProgrammingError), message)
	}
}

func sqliteCheckThread(ts *ThreadState, self *sqliteConnection) bool {
	if self.checkSameThread != 0 {
		ident := PyThread_get_thread_ident(ts)
		if ident != self.threadIdent {
			PyErr_Format(ts, asType(self.state.ProgrammingError),
				"SQLite objects created in a thread can only be used in that same thread. The object was created in thread id %d and this is thread id %d.",
				self.threadIdent, ident)
			return false
		}
	}
	return true
}

func sqliteCheckConnection(ts *ThreadState, con *sqliteConnection) bool {
	if con.initialized == 0 {
		sqliteProgrammingError(ts, con, "Base Connection.__init__ not called.")
		return false
	}
	if con.db == 0 {
		sqliteProgrammingError(ts, con, "Cannot operate on a closed database.")
		return false
	}
	return true
}

func sqliteGetIsolationLevel(ts *ThreadState, arg Value) (string, bool, bool) {
	// Returns level, isNone, ok.
	if Is(arg, Py_None) {
		return "", true, true
	}
	if !PyUnicode_Check(arg) {
		PyErr_SetString(ts, PyExc_TypeError, "isolation_level must be str or None")
		return "", false, false
	}
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
	if !ok {
		return "", false, false
	}
	if strings.IndexByte(s, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return "", false, false
	}
	for _, candidate := range []string{"", "DEFERRED", "IMMEDIATE", "EXCLUSIVE"} {
		// sqlite3_stricmp: ASCII case folding only.
		if len(s) == len(candidate) && sqliteHasPrefixFold(s, strings.ToLower(candidate)) {
			return candidate, false, true
		}
	}
	PyErr_SetString(ts, PyExc_ValueError,
		"isolation_level string must be '', 'DEFERRED', 'IMMEDIATE', or 'EXCLUSIVE'")
	return "", false, false
}

func sqliteAutocommitConverter(ts *ThreadState, val Value) (int, bool) {
	if Is(val, Py_True) {
		return sqliteAUTOCOMMIT_ENABLED, true
	}
	if Is(val, Py_False) {
		return sqliteAUTOCOMMIT_DISABLED, true
	}
	if PyLong_Check(val) && PyLong_AsLong(ts, val) == sqliteLEGACY_TRANSACTION_CONTROL && PyErr_Occurred(ts) == nil {
		return sqliteAUTOCOMMIT_LEGACY, true
	}
	PyErr_SetString(ts, PyExc_ValueError,
		"autocommit must be True, False, or sqlite3.LEGACY_TRANSACTION_CONTROL")
	return 0, false
}

func sqliteConnectionExecStmt(ts *ThreadState, self *sqliteConnection, sql string) int {
	// orochi: another thread can have closed the connection after the caller's
	// check of it (see sqliteUseDB). A second __init__ has cleared initialized
	// when it closes the connection.
	if self.db == 0 {
		sqliteProgrammingError(ts, self, "Cannot operate on a closed database.")
		return -1
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	if !sqliteCheckStatement(ts, self, db, func() string { return sql }) { // orochi: sqlite3guard.go
		return -1
	}
	tls := sqliteThreadTLS(ts)
	csql := sqliteCString(tls, sql)
	defer libc.Xfree(tls, csql)
	out := tls.Alloc(sqlitePtrBytes)
	if sqlite3.Xsqlite3_get_autocommit(tls, db) != 0 {
		// orochi: a transaction starts, with a snapshot of its own
		// (sqlite3dropped.go).
		if !sqliteSettleReads(ts, self) {
			tls.Free(sqlitePtrBytes)
			return -1
		}
	}
	var stmt uintptr
	rc := sqliteRetry(ts, self, csql, func(tls *libc.TLS) int32 {
		return sqliteRunOnce(tls, db, csql, len(sql), out, 0, &stmt)
	})
	tls.Free(sqlitePtrBytes)
	if rc != sqlite3.SQLITE_OK {
		sqliteSetErrorOfCall(ts, self, tls, db, rc)
	}
	sqliteFinalizeOnce(ts, stmt)
	if rc != sqlite3.SQLITE_OK {
		return -1
	}
	return 0
}

// sqliteRunOnce prepares the first statement of sql, a C string of n bytes,
// unless *stmt is that already, and runs it to its end. The caller finalizes
// it (sqliteFinalizeOnce) when it no longer needs db: a callback of the
// statement can close the connection, whose memory SQLite then frees with its
// last statement.
func sqliteRunOnce(tls *libc.TLS, db, sql uintptr, n int, out, tail uintptr, stmt *uintptr) int32 {
	if *stmt == 0 {
		rc := sqlite3.Xsqlite3_prepare_v2(tls, db, sql, int32(n+1), out, tail)
		if rc != sqlite3.SQLITE_OK {
			return rc
		}
		*stmt = sqliteLoadPtr(out)
	}
	for sqlite3.Xsqlite3_step(tls, *stmt) == sqlite3.SQLITE_ROW {
	}
	// It returns the error of the step.
	return sqlite3.Xsqlite3_reset(tls, *stmt)
}

// sqliteSetErrorOfCall is _pysqlite_seterror for a call with db that failed
// with rc. db is the handle that con had when the call began. C goes on with
// it when a callback has closed con, and SQLite answers that it is not that of
// an open database. A finalizer that closed con has left an exception
// (sqliteRetry).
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

func sqliteFinalizeOnce(ts *ThreadState, stmt uintptr) {
	if stmt == 0 {
		return
	}
	tls := sqliteThreadTLS(ts)
	save := PyEval_SaveThread(ts)
	sqlite3.Xsqlite3_finalize(tls, stmt)
	PyEval_RestoreThread(save)
}

func sqliteNewStatementCache(ts *ThreadState, self *sqliteConnection, state *sqliteState, maxsize int) Value {
	inner := PyObject_CallOneArg(ts, state.lruCache, MakeInt(int64(maxsize)))
	if inner.IsNULL() {
		return NULL
	}
	return PyObject_CallOneArg(ts, inner, sqliteConnectionCaller(self))
}

// sqliteConnectionCaller returns what the statement cache wraps. CPython's
// cache wraps the connection itself (lru_cache(maxsize)(self)), a reference
// cycle that its collector frees. Go does not run the finalizer of an
// object in a cycle (runtime.SetFinalizer), so the cache here wraps a
// function that calls the connection through a weak pointer, and a
// connection that the program drops is finalized (connection_finalize).
// The cache is not visible to Python code.
func sqliteConnectionCaller(self *sqliteConnection) Value {
	wp := weak.Make(self)
	def := &PyMethodDef{
		MlName: "__call__",
		MlMeth: methO(func(ts *ThreadState, _, sql Value) Value {
			con := wp.Value()
			if con == nil {
				PyErr_SetString(ts, PyExc_ReferenceError, "weakly-referenced object no longer exists")
				return NULL
			}
			return PyObject_CallOneArg(ts, valueOf(con), sql)
		}),
		MlFlags: METH_O,
	}
	return PyCFunction_NewEx(def, NULL, NULL)
}

var sqliteConnectionInitParser = _PyArg_Parser{
	keywords: []string{"database", "timeout", "detect_types", "isolation_level", "check_same_thread", "factory", "cached_statements", "uri", "autocommit"},
	fname:    "Connection",
}

func sqliteConnectionInit(ts *ThreadState, selfV Value, argsT *TupleObject, kwargs *DictObject) int {
	self := sqliteConnectionCAST(selfV)
	args := argsT.ObItem
	nargs := len(args)
	if nargs > 1 && nargs <= 8 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"Passing more than 1 positional argument to _sqlite3.Connection() is deprecated. Parameters 'timeout', 'detect_types', 'isolation_level', 'check_same_thread', 'factory', 'cached_statements' and 'uri' will become keyword-only parameters in Python 3.15.", 1) != 0 {
			return -1
		}
	}
	var buf [9]Value
	fastargs := _PyArg_UnpackKeywords(ts, args, nargs, kwargs, nil, &sqliteConnectionInitParser, 1, 8, 0, false, buf[:])
	if fastargs == nil {
		return -1
	}
	// The fast path returns the caller's short argument slice rather than
	// argsbuf; clinic's generated code then never touches the missing tail
	// because noptargs is zero. Indexing a fixed Go slice is easier and has
	// the same NULL-for-missing meaning.
	copy(buf[:], fastargs)
	fastargs = buf[:]
	database := fastargs[0]
	timeout := 5.0
	detectTypes := 0
	isolationLevel := ""
	isolationNone := false
	checkSameThread := 1
	cacheSize := 128
	uri := 0
	autocommit := sqliteLEGACY_TRANSACTION_CONTROL

	if !fastargs[1].IsNULL() {
		timeout = PyFloat_AsDouble(ts, fastargs[1])
		if timeout == -1.0 && PyErr_Occurred(ts) != nil {
			return -1
		}
	}
	if !fastargs[2].IsNULL() {
		detectTypes = PyLong_AsInt(ts, fastargs[2])
		if detectTypes == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
	}
	if !fastargs[3].IsNULL() {
		var ok bool
		isolationLevel, isolationNone, ok = sqliteGetIsolationLevel(ts, fastargs[3])
		if !ok {
			return -1
		}
	}
	if !fastargs[4].IsNULL() {
		checkSameThread = PyObject_IsTrue(ts, fastargs[4])
		if checkSameThread < 0 {
			return -1
		}
	}
	if !fastargs[6].IsNULL() {
		cacheSize = PyLong_AsInt(ts, fastargs[6])
		if cacheSize == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
	}
	if !fastargs[7].IsNULL() {
		uri = PyObject_IsTrue(ts, fastargs[7])
		if uri < 0 {
			return -1
		}
	}
	if !fastargs[8].IsNULL() {
		var ok bool
		autocommit, ok = sqliteAutocommitConverter(ts, fastargs[8])
		if !ok {
			return -1
		}
	}
	return sqliteConnectionInitImpl(ts, self, database, timeout, detectTypes,
		isolationLevel, isolationNone, checkSameThread, cacheSize, uri, autocommit)
}

func sqliteConnectionInitImpl(ts *ThreadState, self *sqliteConnection, database Value,
	timeout float64, detectTypes int, isolationLevel string, isolationNone bool,
	checkSameThread, cacheSize, uri, autocommit int) int {
	if PySys_Audit(ts, "sqlite3.connect", database) < 0 {
		return -1
	}
	state := sqlite_get_state(ts)
	if state == nil {
		return -1
	}
	var bytesV Value
	if PyUnicode_FSConverter(ts, database, &bytesV) != Py_CLEANUP_SUPPORTED {
		return -1
	}
	if self.initialized != 0 {
		self.initialized = 0
		sqliteConnectionDropStatements(ts, self)
		if self.db != 0 && !sqliteSettleConnection(ts, self) { // orochi: sqlite3dropped.go
			return -1
		}
		if self.db != 0 && self.autocommit == sqliteAUTOCOMMIT_DISABLED {
			// connection_clear drops the callbacks. orochi: so the ROLLBACK
			// calls none with a connection that is half closed. SQLite still
			// has them in C, where the ROLLBACK crashes or, with an
			// authorizer, fails.
			tls, db := sqliteThreadTLS(ts), sqliteUseDB(self)
			sqliteRemoveCallbacks(tls, db)
			sqliteUnuseDB(ts, self)
		}
		if sqliteConnectionClose(ts, self, nil) < 0 {
			return -1
		}
	}

	// orochi: a shelf that the program dropped may be over this database
	// (dropped.go).
	settleDatabases(ts)

	path := PyBytes_AS_STRING(bytesV)
	tls := sqliteThreadTLS(ts)
	// orochi: SQLite's files in a sandbox (sqlite3sandbox.go).
	sqliteInstallSandboxHooks(tls)
	var sandboxAuth *sqliteSandboxAuth
	if sb := ts.interp.sandbox; sb != nil {
		if !sqliteSandboxHooksReady() {
			sandboxForbid(ts)
			return -1
		}
		if err := sqliteSandboxCheck(sb, path, uri != 0); err != nil {
			sandboxRaise(ts, err, database)
			return -1
		}
		sandboxAuth = sqliteNewSandboxAuth(sb, uri != 0)
	}
	cpath := sqliteCString(tls, path)
	flags := int32(sqlite3.SQLITE_OPEN_READWRITE | sqlite3.SQLITE_OPEN_CREATE)
	if uri != 0 {
		flags |= sqlite3.SQLITE_OPEN_URI
	}
	if sandboxAuth != nil {
		// Not the shared cache of another connection of the process.
		flags |= sqlite3.SQLITE_OPEN_PRIVATECACHE
	}
	out := tls.Alloc(sqlitePtrBytes)
	save := PyEval_SaveThread(ts)
	rc := sqlite3.Xsqlite3_open_v2(tls, cpath, out, flags, 0)
	db := sqliteLoadPtr(out)
	if rc == sqlite3.SQLITE_CANTOPEN && db != 0 {
		// orochi: dropped files may have all descriptors (dropped_files.go).
		errno := int(sqlite3.Xsqlite3_system_errno(tls, db))
		PyEval_RestoreThread(save)
		ts.errno = errno
		again := collectDescriptors(ts)
		save = PyEval_SaveThread(ts)
		if again {
			sqlite3.Xsqlite3_close(tls, db)
			rc = sqlite3.Xsqlite3_open_v2(tls, cpath, out, flags, 0)
			db = sqliteLoadPtr(out)
		}
	}
	if rc == sqlite3.SQLITE_OK {
		sqlite3.Xsqlite3_busy_timeout(tls, db, int32(timeout*1000))
		sqliteDBOpened(ts, db)
	}
	PyEval_RestoreThread(save)
	tls.Free(sqlitePtrBytes)
	libc.Xfree(tls, cpath)
	if db == 0 && rc == sqlite3.SQLITE_NOMEM {
		PyErr_NoMemory(ts)
		return -1
	}
	if rc != sqlite3.SQLITE_OK {
		sqliteFreeSandboxAuth(sandboxAuth)
		if db != 0 {
			sqliteSetErrorFromDB(ts, state, tls, db)
			save = PyEval_SaveThread(ts)
			sqlite3.Xsqlite3_close(tls, db)
			PyEval_RestoreThread(save)
		} else {
			sqliteSetErrorFromCode(ts, state, tls, rc)
		}
		return -1
	}

	statementCache := sqliteNewStatementCache(ts, self, state, cacheSize)
	if statementCache.IsNULL() {
		sqliteFreeSandboxAuth(sandboxAuth)
		sqliteDBClosing(ts, db)
		save = PyEval_SaveThread(ts)
		sqlite3.Xsqlite3_close(tls, db)
		PyEval_RestoreThread(save)
		return -1
	}
	cursors := PyList_New(0).value()
	blobs := PyList_New(0).value()

	self.db = db
	self.stmts = &sqliteStmtSet{}
	self.state = state
	self.detectTypes = detectTypes
	self.isolationLevel = isolationLevel
	self.isolationLevelIsNone = isolationNone
	self.autocommit = autocommit
	self.checkSameThread = checkSameThread
	self.threadIdent = PyThread_get_thread_ident(ts)
	self.statementCache = statementCache
	self.cursors = cursors
	self.blobs = blobs
	self.createdCursors = 0
	self.rowFactory = Py_None
	self.textFactory = typeValue(&PyUnicode_Type)
	self.traceCtx = nil
	self.progressCtx = nil
	self.authorizerCtx = nil
	self.sandboxAuth = sandboxAuth
	if sandboxAuth != nil {
		sqlite3.Xsqlite3_set_authorizer(tls, db, sqliteSandboxAuthorizerPtr, sandboxAuth.registration)
	}

	self.Warning = state.Warning
	self.Error = state.Error
	self.InterfaceError = state.InterfaceError
	self.DatabaseError = state.DatabaseError
	self.DataError = state.DataError
	self.OperationalError = state.OperationalError
	self.IntegrityError = state.IntegrityError
	self.InternalError = state.InternalError
	self.ProgrammingError = state.ProgrammingError
	self.NotSupportedError = state.NotSupportedError

	if PySys_Audit(ts, "sqlite3.connect/handle", valueOf(self)) < 0 {
		return -1
	}
	self.initialized = 1
	if autocommit == sqliteAUTOCOMMIT_DISABLED {
		if sqliteConnectionExecStmt(ts, self, "BEGIN") < 0 {
			return -1
		}
	}
	return 0
}

// sqliteConnectionClose is connection_close. stmts is the set of the statements
// and Blobs that go with the handle (sqliteStmtsRelease), or nil.
func sqliteConnectionClose(ts *ThreadState, self *sqliteConnection, stmts *sqliteStmtSet) int {
	if self.db == 0 {
		return 0
	}
	rc := 0
	db := self.db
	if self.autocommit == sqliteAUTOCOMMIT_DISABLED && sqliteGetAutocommit(ts, self) == 0 {
		if sqliteConnectionExecStmt(ts, self, "ROLLBACK") < 0 {
			rc = -1
		}
	}
	if self.db != db {
		// orochi: another thread closed the connection meanwhile.
		return rc
	}

	self.db = 0
	self.closedBy = ts.id
	// orochi: C frees the callbacks after sqlite3_close_v2(), which releases
	// the GIL: they can be those of an __init__ in another thread then.
	callbacks := sqliteConnection{traceCtx: self.traceCtx, progressCtx: self.progressCtx,
		authorizerCtx: self.authorizerCtx, sandboxAuth: self.sandboxAuth}
	self.traceCtx, self.progressCtx, self.authorizerCtx, self.sandboxAuth = nil, nil, nil, nil
	if self.users > 0 {
		self.closing = append(self.closing, sqliteClosing{db, stmts})
	} else {
		sqliteStmtsRelease(ts, self.state, stmts) // orochi: sqlite3dropped.go
		sqliteCloseDB(ts, db)
	}
	sqliteFreeCallbackContexts(&callbacks)
	return rc
}

// sqliteConnectionDropStatements drops the statement cache, as close() and
// connection_clear (the tp_clear of connection_dealloc and of a second
// __init__) do. In CPython that frees the statements that no cursor uses,
// and stmt_dealloc finalizes them; here they are finalized at once.
func sqliteConnectionDropStatements(ts *ThreadState, self *sqliteConnection) {
	self.statementCache = NULL
	self.stmts.finalizeIdle(ts)
}

// sqliteFreeCallbackContexts is free_callback_contexts.
func sqliteFreeCallbackContexts(self *sqliteConnection) {
	sqliteReplaceConnectionCallback(&self.traceCtx, nil)
	sqliteReplaceConnectionCallback(&self.progressCtx, nil)
	sqliteReplaceConnectionCallback(&self.authorizerCtx, nil)
	sqliteFreeSandboxAuth(self.sandboxAuth)
	self.sandboxAuth = nil
}

// sqliteRemoveCallbacks is remove_callbacks.
func sqliteRemoveCallbacks(tls *libc.TLS, db uintptr) {
	sqlite3.Xsqlite3_trace_v2(tls, db, uint32(sqlite3.SQLITE_TRACE_STMT), 0, 0)
	sqlite3.Xsqlite3_progress_handler(tls, db, 0, 0, 0)
	sqlite3.Xsqlite3_set_authorizer(tls, db, 0, 0)
}

// sqliteConnectionFinalize is connection_finalize, the tp_finalize of
// sqlite3.Connection, followed by what connection_dealloc's tp_clear frees.
func sqliteConnectionFinalize(ts *ThreadState, selfV Value) {
	con := sqliteConnectionCAST(selfV)
	exc := PyErr_GetRaisedException(ts)

	// If close is implicitly called as a result of interpreter tear-down,
	// we must not call back into Python.
	teardown := _Py_IsInterpreterFinalizing(ts.interp)
	if teardown && con.db != 0 {
		sqliteRemoveCallbacks(sqliteThreadTLS(ts), con.db)
	}

	// Clean up if user has not called .close() explicitly.
	if con.db != 0 {
		if PyErr_ResourceWarning(ts, selfV, 1, "unclosed database in %R", selfV) != 0 {
			// Spurious errors can appear at shutdown.
			if PyErr_ExceptionMatches(ts, PyExc_Warning) {
				PyErr_FormatUnraisable(ts, "Exception ignored while finalizing database connection %R", selfV)
			}
		}
	}
	if sqliteConnectionClose(ts, con, con.stmts) < 0 {
		if teardown {
			PyErr_Clear(ts)
		} else {
			PyErr_FormatUnraisable(ts, "Exception ignored while closing database %R", selfV)
		}
	}
	sqliteConnectionDropStatements(ts, con)

	PyErr_SetRaisedException(ts, exc)
}

func sqliteConnectionCloseMethod(ts *ThreadState, selfV Value) Value {
	self := sqliteConnectionCAST(selfV)
	if !sqliteCheckThread(ts, self) {
		return NULL
	}
	if self.initialized == 0 {
		sqliteProgrammingError(ts, self, "Base Connection.__init__ not called.")
		return NULL
	}
	sqliteSettleClose(ts, self) // orochi: sqlite3dropped.go
	sqliteCloseAllBlobs(ts, self)
	sqliteConnectionDropStatements(ts, self)
	if sqliteConnectionClose(ts, self, self.stmts) < 0 {
		return NULL
	}
	return Py_None
}

func sqliteConnectionCursorImpl(ts *ThreadState, self *sqliteConnection, factory Value) Value {
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	if factory.IsNULL() {
		factory = typeValue(self.state.CursorType)
	}
	cursor := PyObject_CallOneArg(ts, factory, valueOf(self))
	if cursor.IsNULL() {
		return NULL
	}
	if !PyObject_TypeCheck(cursor, self.state.CursorType) {
		PyErr_Format(ts, PyExc_TypeError,
			"factory must return a cursor, not %.100s", Py_TYPE(cursor).TpName)
		return NULL
	}
	sqliteDropUnusedCursorReferences(ts, self)
	if !Is(self.rowFactory, Py_None) {
		cast[sqliteCursor](cursor.O).rowFactory = self.rowFactory
	}
	return cursor
}

func sqliteConnectionCursor(ts *ThreadState, selfV Value, args []Value, kwnames *TupleObject) Value {
	self := sqliteConnectionCAST(selfV)
	var buf [1]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteCursorFactoryParser, 0, 1, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	factory := NULL
	if !unpacked[0].IsNULL() {
		factory = unpacked[0]
	}
	return sqliteConnectionCursorImpl(ts, self, factory)
}

var sqliteCursorFactoryParser = _PyArg_Parser{keywords: []string{"factory"}, fname: "cursor"}

// sqliteDropUnusedCursorReferences is _pysqlite_drop_unused_cursor_references.
func sqliteDropUnusedCursorReferences(ts *ThreadState, self *sqliteConnection) {
	// we only need to do this once in a while
	n := self.createdCursors
	self.createdCursors++
	if n < 200 {
		return
	}
	self.createdCursors = 0
	if self.cursors.IsNULL() {
		return
	}
	newList := PyList_New(0).value()
	for _, weakref := range asList(self.cursors).ObItem {
		if _PyWeakref_IsDead(weakref) {
			continue
		}
		if PyList_Append(ts, newList, weakref) != 0 {
			return
		}
	}
	self.cursors = newList
}

func sqliteConnectionCommitImpl(ts *ThreadState, self *sqliteConnection) Value {
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	if self.autocommit == sqliteAUTOCOMMIT_LEGACY {
		if sqliteGetAutocommit(ts, self) == 0 {
			if sqliteConnectionExecStmt(ts, self, "COMMIT") < 0 {
				return NULL
			}
		}
	} else if self.autocommit == sqliteAUTOCOMMIT_DISABLED {
		if sqliteConnectionExecStmt(ts, self, "COMMIT") < 0 {
			return NULL
		}
		if sqliteConnectionExecStmt(ts, self, "BEGIN") < 0 {
			return NULL
		}
	}
	return Py_None
}

func sqliteConnectionCommit(ts *ThreadState, selfV Value) Value {
	return sqliteConnectionCommitImpl(ts, sqliteConnectionCAST(selfV))
}

func sqliteConnectionRollbackImpl(ts *ThreadState, self *sqliteConnection) Value {
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	if self.autocommit == sqliteAUTOCOMMIT_LEGACY {
		if sqliteGetAutocommit(ts, self) == 0 {
			if sqliteConnectionExecStmt(ts, self, "ROLLBACK") < 0 {
				return NULL
			}
		}
	} else if self.autocommit == sqliteAUTOCOMMIT_DISABLED {
		if sqliteConnectionExecStmt(ts, self, "ROLLBACK") < 0 {
			return NULL
		}
		if sqliteConnectionExecStmt(ts, self, "BEGIN") < 0 {
			return NULL
		}
	}
	return Py_None
}

func sqliteConnectionRollback(ts *ThreadState, selfV Value) Value {
	return sqliteConnectionRollbackImpl(ts, sqliteConnectionCAST(selfV))
}

func sqliteConnectionCall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	self := sqliteConnectionCAST(callable)
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	if !_PyArg_NoKwnames(ts, "sqlite3.Connection", kwnames) {
		return NULL
	}
	var sql Value
	if !_PyArg_ParseStack(ts, args, "U", &sql) {
		return NULL
	}
	st := sqliteStatementCreate(ts, self, sql)
	if st == nil {
		return NULL
	}
	return valueOf(st)
}

func sqliteConnectionExecuteImpl(ts *ThreadState, self *sqliteConnection, sql, parameters Value) Value {
	cursor := sqliteConnectionCursorImpl(ts, self, NULL)
	if cursor.IsNULL() {
		return NULL
	}
	result := sqliteQueryExecute(ts, cast[sqliteCursor](cursor.O), false, sql, parameters)
	if result.IsNULL() {
		return NULL
	}
	return cursor
}

func sqliteConnectionExecute(ts *ThreadState, selfV Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "execute", len(args), 1, 2) {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "execute", "argument 1", "str", args[0])
		return NULL
	}
	parameters := NULL
	if len(args) == 2 {
		parameters = args[1]
	}
	return sqliteConnectionExecuteImpl(ts, sqliteConnectionCAST(selfV), args[0], parameters)
}

func sqliteConnectionExecutemany(ts *ThreadState, selfV Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "executemany", len(args), 2, 2) {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "executemany", "argument 1", "str", args[0])
		return NULL
	}
	self := sqliteConnectionCAST(selfV)
	cursor := sqliteConnectionCursorImpl(ts, self, NULL)
	if cursor.IsNULL() {
		return NULL
	}
	result := sqliteQueryExecute(ts, cast[sqliteCursor](cursor.O), true, args[0], args[1])
	if result.IsNULL() {
		return NULL
	}
	return cursor
}

func sqliteConnectionExecutescript(ts *ThreadState, selfV, scriptObj Value) Value {
	self := sqliteConnectionCAST(selfV)
	cursor := sqliteConnectionCursorImpl(ts, self, NULL)
	if cursor.IsNULL() {
		return NULL
	}
	result := PyObject_CallMethodObjArgs(ts, cursor, self.state.strExecutescript, scriptObj)
	if result.IsNULL() {
		return NULL
	}
	return cursor
}

func sqliteConnectionEnter(ts *ThreadState, selfV Value) Value {
	self := sqliteConnectionCAST(selfV)
	if !sqliteCheckConnection(ts, self) {
		return NULL
	}
	return selfV
}

func sqliteConnectionExit(ts *ThreadState, selfV Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "__exit__", len(args), 3, 3) {
		return NULL
	}
	self := sqliteConnectionCAST(selfV)
	commit := Is(args[0], Py_None) && Is(args[1], Py_None) && Is(args[2], Py_None)
	var result Value
	if commit {
		result = sqliteConnectionCommitImpl(ts, self)
	} else {
		result = sqliteConnectionRollbackImpl(ts, self)
	}
	if result.IsNULL() {
		if commit {
			exc := PyErr_GetRaisedException(ts)
			result = sqliteConnectionRollbackImpl(ts, self)
			if result.IsNULL() {
				_PyErr_ChainExceptions1(ts, exc)
			} else {
				PyErr_SetRaisedException(ts, exc)
			}
		}
		return NULL
	}
	return Py_False
}

func sqliteConnectionInterrupt(ts *ThreadState, selfV Value) Value {
	self := sqliteConnectionCAST(selfV)
	if !sqliteCheckConnection(ts, self) {
		return NULL
	}
	// Not the caller's TLS: this method may race with a sqlite call using it.
	tls := libc.NewTLS()
	sqlite3.Xsqlite3_interrupt(tls, self.db)
	tls.Close()
	return Py_None
}

func sqliteConnectionGetIsolationLevel(ts *ThreadState, obj Value, closure any) Value {
	self := sqliteConnectionCAST(obj)
	if !sqliteCheckConnection(ts, self) {
		return NULL
	}
	if !self.isolationLevelIsNone {
		return PyUnicode_FromString(self.isolationLevel)
	}
	return Py_None
}

func sqliteConnectionSetIsolationLevel(ts *ThreadState, obj, value Value, closure any) int {
	self := sqliteConnectionCAST(obj)
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "cannot delete attribute")
		return -1
	}
	if Is(value, Py_None) {
		self.isolationLevelIsNone = true
		self.isolationLevel = ""
		res := sqliteConnectionCommitImpl(ts, self)
		if res.IsNULL() {
			return -1
		}
		return 0
	}
	level, isNone, ok := sqliteGetIsolationLevel(ts, value)
	if !ok {
		return -1
	}
	self.isolationLevel = level
	self.isolationLevelIsNone = isNone
	return 0
}

func sqliteConnectionGetTotalChanges(ts *ThreadState, obj Value, closure any) Value {
	self := sqliteConnectionCAST(obj)
	if !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	return MakeInt(int64(sqlite3.Xsqlite3_total_changes(sqliteThreadTLS(ts), db)))
}

func sqliteConnectionGetInTransaction(ts *ThreadState, obj Value, closure any) Value {
	self := sqliteConnectionCAST(obj)
	if !sqliteCheckConnection(ts, self) {
		return NULL
	}
	return PyBool_FromLong(sqliteGetAutocommit(ts, self) == 0)
}

func sqliteConnectionGetAutocommit(ts *ThreadState, obj Value, closure any) Value {
	self := sqliteConnectionCAST(obj)
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	if self.autocommit == sqliteAUTOCOMMIT_ENABLED {
		return Py_True
	}
	if self.autocommit == sqliteAUTOCOMMIT_DISABLED {
		return Py_False
	}
	return MakeInt(sqliteLEGACY_TRANSACTION_CONTROL)
}

func sqliteConnectionSetAutocommit(ts *ThreadState, obj, val Value, closure any) int {
	self := sqliteConnectionCAST(obj)
	// orochi: C checks this from 3.15 on; the converter reads val.
	if val.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError,
			"cannot delete autocommit attribute")
		return -1
	}
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return -1
	}
	mode, ok := sqliteAutocommitConverter(ts, val)
	if !ok {
		return -1
	}
	self.autocommit = mode
	if mode == sqliteAUTOCOMMIT_ENABLED {
		if sqliteGetAutocommit(ts, self) == 0 {
			if sqliteConnectionExecStmt(ts, self, "COMMIT") < 0 {
				return -1
			}
		}
	} else if mode == sqliteAUTOCOMMIT_DISABLED {
		if sqliteGetAutocommit(ts, self) != 0 {
			if sqliteConnectionExecStmt(ts, self, "BEGIN") < 0 {
				return -1
			}
		}
	}
	return 0
}

func sqliteConnectionGetRowFactory(ts *ThreadState, obj Value, closure any) Value {
	return sqliteConnectionFactory(ts, sqliteConnectionCAST(obj), sqliteConnectionCAST(obj).rowFactory)
}

// sqliteConnectionFactory returns factory, the row_factory or text_factory of
// self. orochi: before __init__ it is NULL, which C dereferences.
func sqliteConnectionFactory(ts *ThreadState, self *sqliteConnection, factory Value) Value {
	if factory.IsNULL() {
		PyErr_SetString(ts, asType(sqliteStateOfConnection(ts, self).ProgrammingError),
			"Base Connection.__init__ not called.")
	}
	return factory
}

func sqliteConnectionSetRowFactory(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "cannot delete row_factory attribute")
		return -1
	}
	sqliteConnectionCAST(obj).rowFactory = value
	return 0
}

func sqliteConnectionGetTextFactory(ts *ThreadState, obj Value, closure any) Value {
	return sqliteConnectionFactory(ts, sqliteConnectionCAST(obj), sqliteConnectionCAST(obj).textFactory)
}

func sqliteConnectionSetTextFactory(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "cannot delete text_factory attribute")
		return -1
	}
	sqliteConnectionCAST(obj).textFactory = value
	return 0
}

func sqliteConnectionGetSig(ts *ThreadState, obj Value, closure any) Value {
	return PyUnicode_FromString("(sql, /)")
}

func sqliteConnectionIterdump(ts *ThreadState, selfV Value, args []Value, kwnames *TupleObject) Value {
	self := sqliteConnectionCAST(selfV)
	var buf [1]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteIterdumpParser, 0, 0, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	filter := Py_None
	if len(unpacked) > 0 && !unpacked[0].IsNULL() {
		filter = unpacked[0]
	}
	if !sqliteCheckConnection(ts, self) {
		return NULL
	}
	iterdump := PyImport_ImportModuleAttrString(ts, "sqlite3.dump", "_iterdump")
	if iterdump.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, asType(self.OperationalError), "Failed to obtain _iterdump() reference")
		}
		return NULL
	}
	kwn := PyTuple_Pack(PyUnicode_FromString("filter"))
	return PyObject_Vectorcall(ts, iterdump, []Value{selfV, filter}, asTuple(kwn))
}

var sqliteIterdumpParser = _PyArg_Parser{keywords: []string{"filter"}, fname: "iterdump"}

func sqliteObjectMember(name string, get func(*sqliteConnection) *Value) PyMemberDef {
	return readonlyMember(objectMember[sqliteConnection](name, get, ""))
}

var sqliteConnectionMembers = []PyMemberDef{
	sqliteObjectMember("Warning", func(s *sqliteConnection) *Value { return &s.Warning }),
	sqliteObjectMember("Error", func(s *sqliteConnection) *Value { return &s.Error }),
	sqliteObjectMember("InterfaceError", func(s *sqliteConnection) *Value { return &s.InterfaceError }),
	sqliteObjectMember("DatabaseError", func(s *sqliteConnection) *Value { return &s.DatabaseError }),
	sqliteObjectMember("DataError", func(s *sqliteConnection) *Value { return &s.DataError }),
	sqliteObjectMember("OperationalError", func(s *sqliteConnection) *Value { return &s.OperationalError }),
	sqliteObjectMember("IntegrityError", func(s *sqliteConnection) *Value { return &s.IntegrityError }),
	sqliteObjectMember("InternalError", func(s *sqliteConnection) *Value { return &s.InternalError }),
	sqliteObjectMember("ProgrammingError", func(s *sqliteConnection) *Value { return &s.ProgrammingError }),
	sqliteObjectMember("NotSupportedError", func(s *sqliteConnection) *Value { return &s.NotSupportedError }),
}

var sqliteConnectionGetsets = []PyGetSetDef{
	{Name: "isolation_level", Get: sqliteConnectionGetIsolationLevel, Set: sqliteConnectionSetIsolationLevel},
	{Name: "total_changes", Get: sqliteConnectionGetTotalChanges},
	{Name: "in_transaction", Get: sqliteConnectionGetInTransaction},
	{Name: "autocommit", Get: sqliteConnectionGetAutocommit, Set: sqliteConnectionSetAutocommit},
	{Name: "__text_signature__", Get: sqliteConnectionGetSig},
	{Name: "row_factory", Get: sqliteConnectionGetRowFactory, Set: sqliteConnectionSetRowFactory},
	{Name: "text_factory", Get: sqliteConnectionGetTextFactory, Set: sqliteConnectionSetTextFactory},
}

var sqliteConnectionMethods = []PyMethodDef{
	{MlName: "backup", MlMeth: methFastcallKw(sqliteConnectionBackup), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "backup($self, /, target, *, pages=-1, progress=None, name='main',\n       sleep=0.25)\n--\n\nMakes a backup of the database."},
	{MlName: "close", MlMeth: methNoargs(sqliteConnectionCloseMethod), MlFlags: METH_NOARGS, MlDoc: "close($self, /)\n--\n\nClose the database connection.\n\nAny pending transaction is not committed implicitly."},
	{MlName: "commit", MlMeth: methNoargs(sqliteConnectionCommit), MlFlags: METH_NOARGS, MlDoc: "commit($self, /)\n--\n\nCommit any pending transaction to the database.\n\nIf there is no open transaction, this method is a no-op."},
	{MlName: "create_aggregate", MlMeth: methMethod(sqliteConnectionCreateAggregate), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: "create_aggregate($self, /, name, n_arg, aggregate_class)\n--\n\nCreates a new aggregate.\n\nNote: Passing keyword arguments 'name', 'n_arg' and 'aggregate_class'\nto _sqlite3.Connection.create_aggregate() is deprecated. Parameters\n'name', 'n_arg' and 'aggregate_class' will become positional-only in\nPython 3.15.\n"},
	{MlName: "create_collation", MlMeth: methMethod(sqliteConnectionCreateCollation), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: "create_collation($self, name, callback, /)\n--\n\nCreates a collation function."},
	{MlName: "create_function", MlMeth: methMethod(sqliteConnectionCreateFunction), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: "create_function($self, /, name, narg, func, *, deterministic=False)\n--\n\nCreates a new function.\n\nNote: Passing keyword arguments 'name', 'narg' and 'func' to\n_sqlite3.Connection.create_function() is deprecated. Parameters\n'name', 'narg' and 'func' will become positional-only in Python 3.15.\n"},
	{MlName: "cursor", MlMeth: methFastcallKw(sqliteConnectionCursor), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "cursor($self, /, factory=<unrepresentable>)\n--\n\nReturn a cursor for the connection."},
	{MlName: "__enter__", MlMeth: methNoargs(sqliteConnectionEnter), MlFlags: METH_NOARGS, MlDoc: "__enter__($self, /)\n--\n\nCalled when the connection is used as a context manager.\n\nReturns itself as a convenience to the caller."},
	{MlName: "executemany", MlMeth: methFastcall(sqliteConnectionExecutemany), MlFlags: METH_FASTCALL, MlDoc: "executemany($self, sql, parameters, /)\n--\n\nRepeatedly executes an SQL statement."},
	{MlName: "executescript", MlMeth: methO(sqliteConnectionExecutescript), MlFlags: METH_O, MlDoc: "executescript($self, sql_script, /)\n--\n\nExecutes multiple SQL statements at once."},
	{MlName: "execute", MlMeth: methFastcall(sqliteConnectionExecute), MlFlags: METH_FASTCALL, MlDoc: "execute($self, sql, parameters=<unrepresentable>, /)\n--\n\nExecutes an SQL statement."},
	{MlName: "__exit__", MlMeth: methFastcall(sqliteConnectionExit), MlFlags: METH_FASTCALL, MlDoc: "__exit__($self, type, value, traceback, /)\n--\n\nCalled when the connection is used as a context manager.\n\nIf there was any exception, a rollback takes place; otherwise we\ncommit."},
	{MlName: "interrupt", MlMeth: methNoargs(sqliteConnectionInterrupt), MlFlags: METH_NOARGS, MlDoc: "interrupt($self, /)\n--\n\nAbort any pending database operation."},
	{MlName: "iterdump", MlMeth: methFastcallKw(sqliteConnectionIterdump), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "iterdump($self, /, *, filter=None)\n--\n\nReturns iterator to the dump of the database in an SQL text format.\n\n  filter\n    An optional LIKE pattern for database objects to dump"},
	{MlName: "rollback", MlMeth: methNoargs(sqliteConnectionRollback), MlFlags: METH_NOARGS, MlDoc: "rollback($self, /)\n--\n\nRoll back to the start of any pending transaction.\n\nIf there is no open transaction, this method is a no-op."},
	{MlName: "set_authorizer", MlMeth: methMethod(sqliteConnectionSetAuthorizer), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: "set_authorizer($self, /, authorizer_callback)\n--\n\nSet authorizer callback.\n\nNote: Passing keyword argument 'authorizer_callback' to\n_sqlite3.Connection.set_authorizer() is deprecated. Parameter\n'authorizer_callback' will become positional-only in Python 3.15.\n"},
	{MlName: "set_progress_handler", MlMeth: methMethod(sqliteConnectionSetProgressHandler), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: "set_progress_handler($self, /, progress_handler, n)\n--\n\nSet progress handler callback.\n\n  progress_handler\n    A callable that takes no arguments.\n    If the callable returns non-zero, the current query is\n    terminated, and an exception is raised.\n  n\n    The number of SQLite virtual machine instructions that are\n    executed between invocations of 'progress_handler'.\n\nIf 'progress_handler' is None or 'n' is 0, the progress handler is\ndisabled.\n\nNote: Passing keyword argument 'progress_handler' to\n_sqlite3.Connection.set_progress_handler() is deprecated. Parameter\n'progress_handler' will become positional-only in Python 3.15.\n"},
	{MlName: "set_trace_callback", MlMeth: methMethod(sqliteConnectionSetTraceCallback), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: "set_trace_callback($self, /, trace_callback)\n--\n\nSet a trace callback called for each SQL statement (passed as unicode).\n\nNote: Passing keyword argument 'trace_callback' to\n_sqlite3.Connection.set_trace_callback() is deprecated. Parameter\n'trace_callback' will become positional-only in Python 3.15.\n"},
	{MlName: "setlimit", MlMeth: methFastcall(sqliteConnectionSetlimit), MlFlags: METH_FASTCALL, MlDoc: "setlimit($self, category, limit, /)\n--\n\nSet connection run-time limits.\n\n  category\n    The limit category to be set.\n  limit\n    The new limit. If the new limit is a negative number, the limit\n    is unchanged.\n\nAttempts to increase a limit above its hard upper bound are silently\ntruncated to the hard upper bound. Regardless of whether or not the\nlimit was changed, the prior value of the limit is returned."},
	{MlName: "getlimit", MlMeth: methO(sqliteConnectionGetlimit), MlFlags: METH_O, MlDoc: "getlimit($self, category, /)\n--\n\nGet connection run-time limits.\n\n  category\n    The limit category to be queried."},
	{MlName: "serialize", MlMeth: methFastcallKw(sqliteConnectionSerialize), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "serialize($self, /, *, name='main')\n--\n\nSerialize a database into a byte string.\n\n  name\n    Which database to serialize.\n\nFor an ordinary on-disk database file, the serialization is just\na copy of the disk file.  For an in-memory database or a \"temp\"\ndatabase, the serialization is the same sequence of bytes which\nwould be written to disk if that database were backed up to disk."},
	{MlName: "deserialize", MlMeth: methFastcallKw(sqliteConnectionDeserialize), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "deserialize($self, data, /, *, name='main')\n--\n\nLoad a serialized database.\n\n  data\n    The serialized database content.\n  name\n    Which database to reopen with the deserialization.\n\nThe deserialize interface causes the database connection to\ndisconnect from the target database, and then reopen it as\nan in-memory database based on the given serialized data.\n\nThe deserialize interface will fail with SQLITE_BUSY if the database\nis currently in a read transaction or is involved in a backup\noperation."},
	{MlName: "create_window_function", MlMeth: methMethod(sqliteConnectionCreateWindowFunction), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: "create_window_function($self, name, num_params, aggregate_class, /)\n--\n\nCreates or redefines an aggregate window function. Non-standard.\n\n  name\n    The name of the SQL aggregate window function to be created or\n    redefined.\n  num_params\n    The number of arguments the step and inverse methods takes.\n  aggregate_class\n    A class with step(), finalize(), value(), and inverse() methods.\n    Set to None to clear the window function."},
	{MlName: "blobopen", MlMeth: methFastcallKw(sqliteConnectionBlobopen), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "blobopen($self, table, column, rowid, /, *, readonly=False, name='main')\n--\n\nOpen and return a BLOB object.\n\n  table\n    Table name.\n  column\n    Column name.\n  rowid\n    Row id.\n  readonly\n    Open the BLOB without write permissions.\n  name\n    Database name."},
	{MlName: "setconfig", MlMeth: methFastcall(sqliteConnectionSetconfig), MlFlags: METH_FASTCALL, MlDoc: "setconfig($self, op, enable=True, /)\n--\n\nSet a boolean connection configuration option.\n\n  op\n    The configuration verb; one of the sqlite3.SQLITE_DBCONFIG codes."},
	{MlName: "getconfig", MlMeth: methO(sqliteConnectionGetconfig), MlFlags: METH_O, MlDoc: "getconfig($self, op, /)\n--\n\nQuery a boolean connection configuration option.\n\n  op\n    The configuration verb; one of the sqlite3.SQLITE_DBCONFIG codes."},
}

func init() {
	registerFinalizerKind(sqliteConnectionFinalize, finOther)
	sqliteConnectionType = TypeObject{
		TpName:      "sqlite3.Connection",
		TpBasicsize: 224,
		TpDoc:       "SQLite database connection object.",
		TpMethods:   sqliteConnectionMethods,
		TpMembers:   sqliteConnectionMembers,
		TpGetset:    sqliteConnectionGetsets,
		TpInit:      sqliteConnectionInit,
		TpNew:       PyType_GenericNew,
		TpCall:      sqliteConnectionCall,
		TpFinalize:  sqliteConnectionFinalize,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[sqliteConnection](0),
	}
}

var _ = math.MaxInt
