//go:build !orochi_nosqlite

// Translates Modules/_sqlite/cursor.c of CPython 3.15.3: the
// sqlite3.Cursor type, statement binding, type conversion and the execution
// engine. See sqlite3module.go for the translation notes.

// The notice of Modules/_sqlite/cursor.c:
/* cursor.c - the cursor type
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

// The notice of Modules/_sqlite/statement.c:
/* statement.c - the statement type
 *
 * Copyright (C) 2005-2010 Gerhard Häring <gh@ghaering.de>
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
	"encoding/binary"
	"math"
	"strings"
	"sync/atomic"
	"unsafe"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

type sqliteCursor struct {
	Object
	connection  *sqliteConnection
	description Value
	rowCastMap  Value
	arraysize   uint32
	lastrowid   Value
	rowcount    int64
	rowFactory  Value
	statement   *sqliteStatement
	closed      int
	locked      int
	initialized int
	ownerToken  uint64
	// rel is what the Go cleanup of the cursor needs to reset the statement
	// that the cursor uses when it is collected (cursor_clear). It is made,
	// and the cleanup attached, the first time the cursor keeps a statement
	// after execute returns (sqliteCursorKeepStatement): a cursor that never
	// has rows pending needs no cleanup.
	rel *sqliteCursorRelease
	// pending holds the rows of a statement that writes, which execute has
	// run to its end (sqliteCursorBufferRows).
	pending *sqlitePendingRows

	weakreflist *weakrefList
}

// sqlitePendingRows is what is left to fetch of a statement that writes and
// returns rows, and that has already run to its end. It does not refer to
// the statement, which the cursor has released: closing the connection
// finalizes it.
type sqlitePendingRows struct {
	// names holds the names of the columns, for the error of a text that is
	// not UTF-8.
	names []string
	// chunks holds the rows in the order of the fetches, encoded by
	// sqliteAppendColumn; a chunk has whole rows only, so that a fetched
	// chunk is freed. pos is the start of the next row in chunks[0].
	chunks [][]byte
	pos    int
	// left is the number of rows that are not fetched.
	left int
	// isDML and changes are those of the statement: changes is
	// sqlite3_changes() after the last step, which the cursor's rowcount
	// takes when the last row is fetched.
	isDML   bool
	changes int64
}

// sqlitePendingChunk is the size from which sqliteCursorBufferRows starts
// another chunk.
const sqlitePendingChunk = 64 << 10

// sqliteColumnHasBlob is set in the type byte of an encoded column that has
// a converter: the bytes of sqlite3_column_blob(), which the converter
// takes, follow the value.
const sqliteColumnHasBlob = 0x80

// sqliteAppendColumn appends column i of the current row of st to b: a byte
// with its type, then an integer as a varint, a float as its 8 bytes, or a
// text or BLOB as its length and bytes. It returns nil when SQLite is out of
// memory.
func sqliteAppendColumn(tls *libc.TLS, db, st uintptr, i int32, converter bool, b []byte) []byte {
	typ := sqlite3.Xsqlite3_column_type(tls, st, i)
	at := len(b)
	b = append(b, byte(typ))
	appendBytes := func(p uintptr) bool {
		if p == 0 {
			if sqlite3.Xsqlite3_errcode(tls, db) == sqlite3.SQLITE_NOMEM {
				return false
			}
			b = binary.AppendUvarint(b, 0)
			return true
		}
		n := int(sqlite3.Xsqlite3_column_bytes(tls, st, i))
		b = binary.AppendUvarint(b, uint64(n))
		b = append(b, libc.GoBytes(p, n)...)
		return true
	}
	ok := true
	switch typ {
	case sqlite3.SQLITE_NULL:
	case sqlite3.SQLITE_INTEGER:
		b = binary.AppendVarint(b, sqlite3.Xsqlite3_column_int64(tls, st, i))
	case sqlite3.SQLITE_FLOAT:
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(sqlite3.Xsqlite3_column_double(tls, st, i)))
	case sqlite3.SQLITE_TEXT:
		ok = appendBytes(sqlite3.Xsqlite3_column_text(tls, st, i))
	default:
		ok = appendBytes(sqlite3.Xsqlite3_column_blob(tls, st, i))
	}
	if ok && converter && typ != sqlite3.SQLITE_NULL {
		b[at] |= sqliteColumnHasBlob
		ok = appendBytes(sqlite3.Xsqlite3_column_blob(tls, st, i))
	}
	if !ok {
		return nil
	}
	return b
}

// sqliteCursorRelease is the statement that a cursor uses and the cursor's
// owner token, which the cursor's Go cleanup reads: it must not refer to the
// cursor.
//
// stmt is set while the cursor has rows to fetch and no call of its own runs
// the statement.
type sqliteCursorRelease struct {
	stmt  *sqliteStmtState
	token uint64
	// addr is the address of the cursor, for inFrames.
	addr uintptr
	// listed says that the cursor is in sqliteState.cursors.
	listed bool
}

// inFrames is framesHold for the cursor of rel. A weak pointer to each cursor
// with rows to fetch would cost a tenth of a small SELECT.
func (rel *sqliteCursorRelease) inFrames(ts *ThreadState) bool {
	o := framesFind(ts, rel.addr)
	return o != nil && PyObject_TypeCheck(Value{O: o}, &sqliteCursorType) && cast[sqliteCursor](o).rel == rel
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
	if sqliteStmtReset(ts, s) != sqlite3.SQLITE_OK {
		// orochi: the cursor is gone, so the state of the interpreter
		// stands for get_module_state_by_cursor.
		state := sqlite_get_state(ts)
		PyErr_SetString(ts, asType(state.InternalError), "cannot reset statement")
		PyErr_FormatUnraisable(ts, "Exception ignored in cursor_clear()")
	}
}

var sqliteCursorType TypeObject

var sqliteCursorOwnerTokens atomic.Uint64

// sqliteReleaseStatement drops the cursor's use of its statement. Resetting
// is the caller's job where CPython resets. The owner mark is separate from
// SQLite's busy bit: it covers the whole sqlite3_step call, including the
// window after SQLite has made the statement idle but before the owning
// Python thread has reacquired the GIL and finished with it.
func sqliteReleaseStatement(self *sqliteCursor) {
	if self.statement != nil && self.statement.ownerToken == self.ownerToken {
		self.statement.ownerToken = 0
	}
	self.statement = nil
	if self.rel != nil {
		self.rel.stmt = nil
	}
}

// sqliteAdoptStatement marks statement as used by self. A cached statement
// owned by another cursor is never shared with that cursor.
func sqliteAdoptStatement(self *sqliteCursor, statement *sqliteStatement) {
	self.statement = statement
	statement.ownerToken = self.ownerToken
}

// sqliteCursorKeepStatement is called when execute returns with rows still
// to fetch: the cursor keeps its statement, which its collection must reset
// (cursor_clear).
func sqliteCursorKeepStatement(ts *ThreadState, self *sqliteCursor) {
	if self.rel == nil {
		self.rel = &sqliteCursorRelease{token: self.ownerToken, addr: uintptr(unsafe.Pointer(self))}
		sqliteOnCollect(ts, valueOf(self), 0, self.connection.state.aggregates, sqliteCursorCollected, self.rel)
	}
	self.rel.stmt = self.statement.sqliteStmtState
	if !self.rel.listed {
		// orochi: sqlite3dropped.go.
		state := self.connection.state
		state.cursors.add(ts, state, sqliteHandle{cursor: self.rel})
	}
}

func sqliteCursorCAST(op Value) *sqliteCursor { return cast[sqliteCursor](op.O) }

// get_module_state_by_cursor.
func sqliteModuleStateByCursor(ts *ThreadState, cursor *sqliteCursor) *sqliteState {
	if cursor.connection != nil && cursor.connection.state != nil {
		return cursor.connection.state
	}
	return sqlite_get_state(ts)
}

// cursor_sqlite3_internal_error raises InternalError with error_message,
// chaining the exception that is set when chain_exceptions.
func sqliteCursorInternalError(ts *ThreadState, cursor *sqliteCursor, errorMessage string, chainExceptions bool) {
	state := sqliteModuleStateByCursor(ts, cursor)
	if chainExceptions {
		exc := PyErr_GetRaisedException(ts)
		PyErr_SetString(ts, asType(state.InternalError), errorMessage)
		_PyErr_ChainExceptions1(ts, exc)
	} else {
		PyErr_SetString(ts, asType(state.InternalError), errorMessage)
	}
}

func sqliteCursorCannotResetStmtError(ts *ThreadState, cursor *sqliteCursor, chainExceptions bool) {
	sqliteCursorInternalError(ts, cursor, "cannot reset statement", chainExceptions)
}

func sqliteCheckCursorLocked(ts *ThreadState, cur *sqliteCursor) bool {
	if cur.locked != 0 {
		PyErr_SetString(ts, asType(cur.connection.state.ProgrammingError),
			"Recursive use of cursors not allowed.")
		return false
	}
	return true
}

func sqliteCursorInit(ts *ThreadState, selfV Value, args *TupleObject, kwds *DictObject) int {
	state := sqlite_get_state(ts)
	if state == nil {
		return -1
	}
	baseTp := state.CursorType
	if (Py_TYPE(selfV) == baseTp || isFunc(Py_TYPE(selfV).TpNew, baseTp.TpNew)) && !_PyArg_NoKeywords(ts, "Cursor", kwds) {
		return -1
	}
	var connectionV Value
	if !_PyArg_UnpackStack(ts, args.ObItem, "Cursor", 1, 1, &connectionV) {
		return -1
	}
	if !PyObject_TypeCheck(connectionV, state.ConnectionType) {
		PyErr_Format(ts, PyExc_TypeError, "Cursor() argument 1 must be sqlite3.Connection, not %.50s", typeNameOrNone(connectionV))
		return -1
	}
	self := sqliteCursorCAST(selfV)
	if !sqliteCheckCursorLocked(ts, self) {
		return -1
	}
	connection := sqliteConnectionCAST(connectionV)
	self.connection = connection
	sqliteReleaseStatement(self)
	self.pending = nil
	self.ownerToken = sqliteCursorOwnerTokens.Add(1)
	if self.rel != nil {
		self.rel.token = self.ownerToken
	}
	self.rowCastMap = NULL
	self.description = Py_None
	self.lastrowid = Py_None
	self.arraysize = 1
	self.closed = 0
	self.rowcount = -1
	self.rowFactory = Py_None
	if !sqliteCheckThread(ts, connection) {
		return -1
	}
	self.initialized = 1
	return 0
}

func sqliteCheckCursor(ts *ThreadState, cur *sqliteCursor) bool {
	if cur.initialized == 0 {
		state := sqlite_get_state(ts)
		if state == nil {
			return false
		}
		PyErr_SetString(ts, asType(state.ProgrammingError),
			"Base Cursor.__init__ not called.")
		return false
	}
	if cur.closed != 0 {
		PyErr_SetString(ts, asType(cur.connection.state.ProgrammingError),
			"Cannot operate on a closed cursor.")
		return false
	}
	return sqliteCheckThread(ts, cur.connection) &&
		sqliteCheckConnection(ts, cur.connection) &&
		sqliteCheckCursorLocked(ts, cur)
}

func sqliteBeginTransaction(ts *ThreadState, self *sqliteConnection) int {
	return sqliteConnectionExecStmt(ts, self, "BEGIN "+self.isolationLevel)
}

func sqliteGetStatementFromCache(ts *ThreadState, self *sqliteCursor, operation Value, db uintptr) *sqliteStatement {
	// orochi: close() drops the cache, in another thread also since the
	// caller's check of the connection (see sqliteUseDB).
	if !sqliteCheckConnection(ts, self.connection) {
		return nil
	}
	cache := self.connection.statementCache
	if cache.IsNULL() {
		// close() rolls a transaction back after it dropped the cache.
		PyErr_SetString(ts, asType(self.connection.state.ProgrammingError), "Cannot operate on a closed database.")
		return nil
	}
	v := PyObject_CallOneArg(ts, cache, operation)
	if v.IsNULL() {
		return nil
	}
	if !Py_IS_TYPE(v, self.connection.state.StatementType) {
		// orochi: __call__ of a subclass of Connection made it. C takes any
		// object for a statement.
		PyErr_Format(ts, PyExc_TypeError, "%.200s.__call__() must return a statement, not %.200s",
			Py_TYPE(valueOf(self.connection)).TpName, Py_TYPE(v).TpName)
		return nil
	}
	// orochi: such a __call__ can close the connection too, or open it again,
	// or return a statement of another one, which nothing keeps open for this
	// call.
	if !sqliteCheckConnection(ts, self.connection) {
		return nil
	}
	s := cast[sqliteStatement](v.O)
	if self.connection.db != db || s.set != self.connection.stmts {
		PyErr_SetString(ts, asType(self.connection.state.ProgrammingError), "The statement is not one of this connection.")
		return nil
	}
	return s
}

func sqliteLibcBytes(tls *libc.TLS, b []byte) uintptr {
	n := len(b)
	if n == 0 {
		n = 1
	}
	p := libc.Xmalloc(tls, typesSizeT(n))
	if p == 0 {
		return 0
	}
	if len(b) != 0 {
		sqliteCopyBuffer(tls, p, b)
	}
	return p
}

// sqliteCopyBuffer copies b, the memory of a buffer, to p, which it frees
// when a memory fault in b ends the thread (runtime_end.go).
func sqliteCopyBuffer(tls *libc.TLS, p uintptr, b []byte) {
	copied := false
	defer func() {
		if !copied {
			libc.Xfree(tls, p)
		}
	}()
	copy(libc.GoBytes(p, len(b)), b)
	copied = true
}

func sqliteLibcStringBytes(tls *libc.TLS, s string) uintptr {
	n := len(s)
	if n == 0 {
		n = 1
	}
	p := libc.Xmalloc(tls, typesSizeT(n))
	if p == 0 {
		return 0
	}
	if len(s) != 0 {
		copy(libc.GoBytes(p, len(s)), s)
	}
	return p
}

// sqliteBindParam is bind_param. Its result is sqliteRefused, with an exception,
// when the wait for another thread ended (sqliteHold).
func sqliteBindParam(ts *ThreadState, state *sqliteState, self *sqliteStatement, pos int32, parameter Value) int32 {
	tls := sqliteThreadTLS(ts)
	st := self.st
	if Is(parameter, Py_None) {
		held, ok := sqliteHoldStmt(ts, self.sqliteStmtState)
		if !ok {
			return sqliteRefused
		}
		rc := sqlite3.Xsqlite3_bind_null(tls, st, pos)
		held.letGo()
		return rc
	}

	if PyLong_Check(parameter) {
		value := sqliteLongAsInt64(ts, parameter)
		if value == -1 && PyErr_Occurred(ts) != nil {
			return sqlite3.SQLITE_ERROR
		}
		held, ok := sqliteHoldStmt(ts, self.sqliteStmtState)
		if !ok {
			return sqliteRefused
		}
		rc := sqlite3.Xsqlite3_bind_int64(tls, st, pos, value)
		held.letGo()
		return rc
	}
	if PyFloat_Check(parameter) {
		value := PyFloat_AsDouble(ts, parameter)
		if value == -1 && PyErr_Occurred(ts) != nil {
			return sqlite3.SQLITE_ERROR
		}
		held, ok := sqliteHoldStmt(ts, self.sqliteStmtState)
		if !ok {
			return sqliteRefused
		}
		rc := sqlite3.Xsqlite3_bind_double(tls, st, pos, value)
		held.letGo()
		return rc
	}
	if PyUnicode_Check(parameter) {
		s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(parameter))
		if !ok {
			return sqlite3.SQLITE_ERROR
		}
		if len(s) > mathMaxInt32 {
			PyErr_SetString(ts, PyExc_OverflowError, "string longer than INT_MAX bytes")
			return sqlite3.SQLITE_ERROR
		}
		p := sqliteLibcStringBytes(tls, s)
		if p == 0 {
			PyErr_NoMemory(ts)
			return sqlite3.SQLITE_ERROR
		}
		rc := int32(sqliteRefused)
		if held, ok := sqliteHoldStmt(ts, self.sqliteStmtState); ok {
			rc = sqlite3.Xsqlite3_bind_text(tls, st, pos, p, int32(len(s)), sqlite3.SQLITE_TRANSIENT)
			held.letGo()
		}
		libc.Xfree(tls, p)
		return rc
	}
	if PyObject_CheckBuffer(parameter) {
		var view Py_buffer
		if PyObject_GetBuffer(ts, parameter, &view, PyBUF_SIMPLE) != 0 {
			return sqlite3.SQLITE_ERROR
		}
		if view.Len > mathMaxInt32 {
			PyErr_SetString(ts, PyExc_OverflowError, "BLOB longer than INT_MAX bytes")
			PyBuffer_Release(ts, &view)
			return sqlite3.SQLITE_ERROR
		}
		data := view.Buf[:view.Len]
		p := sqliteLibcBytes(tls, data)
		PyBuffer_Release(ts, &view)
		if p == 0 {
			PyErr_NoMemory(ts)
			return sqlite3.SQLITE_ERROR
		}
		rc := int32(sqliteRefused)
		if held, ok := sqliteHoldStmt(ts, self.sqliteStmtState); ok {
			rc = sqlite3.Xsqlite3_bind_blob(tls, st, pos, p, int32(view.Len), sqlite3.SQLITE_TRANSIENT)
			held.letGo()
		}
		libc.Xfree(tls, p)
		return rc
	}

	PyErr_Format(ts, asType(state.ProgrammingError),
		"Error binding parameter %d: type '%s' is not supported",
		pos, Py_TYPE(parameter).TpName)
	return sqlite3.SQLITE_ERROR
}

const mathMaxInt32 = int(^uint32(0) >> 1)

func sqliteNeedAdapt(state *sqliteState, obj Value) bool {
	if state.baseTypeAdapted {
		return true
	}
	return !(PyLong_CheckExact(obj) || PyFloat_CheckExact(obj) ||
		PyUnicode_CheckExact(obj) || PyByteArray_CheckExact(obj))
}

func sqliteBindParameters(ts *ThreadState, state *sqliteState, self *sqliteStatement, parameters Value) {
	tls := sqliteThreadTLS(ts)
	numParamsNeeded := int(sqlite3.Xsqlite3_bind_parameter_count(tls, self.st))

	isSeq := PyTuple_CheckExact(parameters) || PyList_CheckExact(parameters) ||
		(!PyDict_Check(parameters) && PySequence_Check(parameters))
	if isSeq {
		var numParams int
		if PyTuple_CheckExact(parameters) {
			numParams = PyTuple_GET_SIZE(asTuple(parameters))
		} else if PyList_CheckExact(parameters) {
			numParams = PyList_GET_SIZE(asList(parameters))
		} else {
			numParams = PySequence_Size(ts, parameters)
			if numParams == -1 {
				return
			}
		}
		if numParams != numParamsNeeded {
			PyErr_Format(ts, asType(state.ProgrammingError),
				"Incorrect number of bindings supplied. The current statement uses %d, and there are %zd supplied.",
				numParamsNeeded, numParams)
			return
		}
		for i := 0; i < numParams; i++ {
			name := sqlite3.Xsqlite3_bind_parameter_name(tls, self.st, int32(i+1))
			if name != 0 {
				ns := sqliteGoString(name)
				if ns != "" && ns[0] != '?' {
					PyErr_Format(ts, asType(state.ProgrammingError),
						"Binding %d ('%s') is a named parameter, but you supplied a sequence which requires nameless (qmark) placeholders.",
						i+1, ns)
					return
				}
			}

			var current Value
			if PyTuple_CheckExact(parameters) {
				current = PyTuple_GET_ITEM(asTuple(parameters), i)
			} else if PyList_CheckExact(parameters) {
				current = PyList_GetItem(ts, parameters, i)
			} else {
				current = PySequence_GetItem(ts, parameters, i)
			}
			if current.IsNULL() {
				return
			}
			adapted := current
			if sqliteNeedAdapt(state, current) {
				adapted = sqlite_microprotocols_adapt(ts, state, current,
					typeValue(state.PrepareProtocolType), current)
				if adapted.IsNULL() {
					return
				}
			}
			rc := sqliteBindParam(ts, state, self, int32(i+1), adapted)
			if rc == sqliteRefused {
				return
			}
			if rc != sqlite3.SQLITE_OK {
				exc := PyErr_GetRaisedException(ts)
				db := sqlite3.Xsqlite3_db_handle(tls, self.st)
				sqliteSetErrorFromDB(ts, state, tls, db)
				_PyErr_ChainExceptions1(ts, exc)
				return
			}
		}
		return
	}

	if PyDict_Check(parameters) {
		for i := 1; i <= numParamsNeeded; i++ {
			bindingNamePtr := sqlite3.Xsqlite3_bind_parameter_name(tls, self.st, int32(i))
			if bindingNamePtr == 0 {
				PyErr_Format(ts, asType(state.ProgrammingError),
					"Binding %d has no name, but you supplied a dictionary (which has only names).", i)
				return
			}
			bindingName := sqliteGoString(bindingNamePtr)
			if bindingName != "" {
				bindingName = bindingName[1:]
			}
			var current Value
			found := PyMapping_GetOptionalItemString(ts, parameters, bindingName, &current)
			if found == -1 {
				return
			}
			if found == 0 {
				PyErr_Format(ts, asType(state.ProgrammingError),
					"You did not supply a value for binding parameter :%s.", bindingName)
				return
			}
			adapted := current
			if sqliteNeedAdapt(state, current) {
				adapted = sqlite_microprotocols_adapt(ts, state, current,
					typeValue(state.PrepareProtocolType), current)
				if adapted.IsNULL() {
					return
				}
			}
			rc := sqliteBindParam(ts, state, self, int32(i), adapted)
			if rc == sqliteRefused {
				return
			}
			if rc != sqlite3.SQLITE_OK {
				exc := PyErr_GetRaisedException(ts)
				db := sqlite3.Xsqlite3_db_handle(tls, self.st)
				sqliteSetErrorFromDB(ts, state, tls, db)
				_PyErr_ChainExceptions1(ts, exc)
				return
			}
		}
		return
	}

	PyErr_SetString(ts, asType(state.ProgrammingError), "parameters are of unsupported type")
}

func sqliteGetConverter(ts *ThreadState, state *sqliteState, keystr string) Value {
	key := PyUnicode_FromString(keystr)
	upcase := PyObject_CallMethodNoArgs(ts, key, state.strUpper)
	if upcase.IsNULL() {
		return NULL
	}
	return PyDict_GetItemWithError(ts, state.converters, upcase)
}

// sqliteBuildRowCastMap is build_row_cast_map. It returns -2 with an exception when
// the wait for another thread that uses db ended (sqliteHold).
func sqliteBuildRowCastMap(ts *ThreadState, self *sqliteCursor, db uintptr) int {
	if self.connection.detectTypes == 0 {
		return 0
	}
	self.rowCastMap = PyList_New(0).value()
	tls := sqliteThreadTLS(ts)
	count := int(sqlite3.Xsqlite3_column_count(tls, self.statement.st))
	for i := 0; i < count; i++ {
		converter := NULL
		if self.connection.detectTypes&sqlitePARSE_COLNAMES != 0 {
			held, ok := sqliteHold(ts, db)
			if !ok {
				self.rowCastMap = NULL
				return -2
			}
			colnamePtr := sqlite3.Xsqlite3_column_name(tls, self.statement.st, int32(i))
			colname := sqliteGoString(colnamePtr)
			held.letGo()
			if colnamePtr == 0 {
				PyErr_NoMemory(ts)
				self.rowCastMap = NULL
				return -1
			}
			typeStart := -1
			for pos := 0; pos < len(colname); pos++ {
				if colname[pos] == '[' {
					typeStart = pos + 1
				} else if colname[pos] == ']' && typeStart >= 0 {
					converter = sqliteGetConverter(ts, self.connection.state, colname[typeStart:pos])
					if converter.IsNULL() && PyErr_Occurred(ts) != nil {
						self.rowCastMap = NULL
						return -1
					}
					break
				}
			}
		}
		if converter.IsNULL() && self.connection.detectTypes&sqlitePARSE_DECLTYPES != 0 {
			held, ok := sqliteHold(ts, db)
			if !ok {
				self.rowCastMap = NULL
				return -2
			}
			decltypePtr := sqlite3.Xsqlite3_column_decltype(tls, self.statement.st, int32(i))
			decltype := sqliteGoString(decltypePtr)
			held.letGo()
			if decltypePtr != 0 {
				end := len(decltype)
				for pos := 0; pos < len(decltype); pos++ {
					if decltype[pos] == ' ' || decltype[pos] == '(' {
						end = pos
						break
					}
				}
				converter = sqliteGetConverter(ts, self.connection.state, decltype[:end])
				if converter.IsNULL() && PyErr_Occurred(ts) != nil {
					self.rowCastMap = NULL
					return -1
				}
			}
		}
		if converter.IsNULL() {
			converter = Py_None
		}
		if PyList_Append(ts, self.rowCastMap, converter) != 0 {
			self.rowCastMap = NULL
			return -1
		}
	}
	return 0
}

func sqliteBuildColumnName(ts *ThreadState, self *sqliteCursor, colname string) Value {
	if self.connection.detectTypes&sqlitePARSE_COLNAMES != 0 {
		pos := len(colname)
		for i := 0; i < len(colname); i++ {
			if colname[i] == '[' {
				pos = i
				if i != 0 && colname[i-1] == ' ' {
					pos--
				}
				break
			}
		}
		colname = colname[:pos]
	}
	return PyUnicode_DecodeUTF8(ts, colname, cstring{})
}

// sqliteUTF8DecodeErrorMessage formats the error as CPython does with
// PyOS_snprintf into char buf[200]: C strings end at NUL and at most 198
// bytes are kept before the ASCII/replace decode.
func sqliteUTF8DecodeErrorMessage(colname, text string) string {
	cstringBytes := func(s string) []byte {
		if i := strings.IndexByte(s, 0); i >= 0 {
			s = s[:i]
		}
		return []byte(s)
	}
	msg := make([]byte, 0, 198)
	msg = append(msg, "Could not decode to UTF-8 column '"...)
	msg = append(msg, cstringBytes(colname)...)
	msg = append(msg, "' with text '"...)
	msg = append(msg, cstringBytes(text)...)
	msg = append(msg, "'"...)
	if len(msg) > 198 {
		msg = msg[:198]
	}
	return string(msg)
}

func sqliteASCIIReplace(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] < 0x80 {
			b.WriteByte(s[i])
		} else {
			b.WriteRune('�')
		}
	}
	return b.String()
}

// sqliteFetchRowHeld is sqliteFetchOneRow with a hold (sqliteHold): one for the
// whole row, if that runs no Python code.
func sqliteFetchRowHeld(ts *ThreadState, self *sqliteCursor, db uintptr) Value {
	factory := self.connection.textFactory
	if self.connection.detectTypes != 0 || !Is(factory, typeValue(&PyUnicode_Type)) &&
		!Is(factory, typeValue(&PyBytes_Type)) && !Is(factory, typeValue(&PyByteArray_Type)) {
		return sqliteFetchOneRow(ts, self, true)
	}
	held, ok := sqliteHold(ts, db)
	if !ok {
		return NULL
	}
	defer held.letGo()
	return sqliteFetchOneRow(ts, self, false)
}

// sqliteFetchOneRow is _pysqlite_fetch_one_row, with a hold for each column
// (sqliteHold), or without.
func sqliteFetchOneRow(ts *ThreadState, self *sqliteCursor, holds bool) Value {
	tls := sqliteThreadTLS(ts)
	save := PyEval_SaveThread(ts)
	numcols := int(sqlite3.Xsqlite3_data_count(tls, self.statement.st))
	PyEval_RestoreThread(save)
	rowT := PyTuple_New(numcols)
	row := rowT.value()
	db := sqlite3.Xsqlite3_db_handle(tls, self.statement.st)
	for i := 0; i < numcols; i++ {
		converter := sqliteColumnConverter(self, i)
		var converted Value
		var held sqliteHeld
		if holds {
			var ok bool
			if held, ok = sqliteHold(ts, db); !ok {
				return NULL
			}
		}
		if !Is(converter, Py_None) {
			blobPtr := sqlite3.Xsqlite3_column_blob(tls, self.statement.st, int32(i))
			if blobPtr == 0 {
				noMemory := sqlite3.Xsqlite3_errcode(tls, db) == sqlite3.SQLITE_NOMEM
				held.letGo()
				if noMemory {
					PyErr_NoMemory(ts)
					return NULL
				}
				converted = Py_None
			} else {
				nbytes := sqlite3.Xsqlite3_column_bytes(tls, self.statement.st, int32(i))
				item := PyBytes_FromStringAndSize(sqliteGoStringN(blobPtr, nbytes))
				held.letGo()
				converted = PyObject_CallOneArg(ts, converter, item)
			}
		} else {
			save = PyEval_SaveThread(ts)
			coltype := sqlite3.Xsqlite3_column_type(tls, self.statement.st, int32(i))
			PyEval_RestoreThread(save)
			switch coltype {
			case sqlite3.SQLITE_NULL:
				held.letGo()
				converted = Py_None
			case sqlite3.SQLITE_INTEGER:
				converted = MakeInt(sqlite3.Xsqlite3_column_int64(tls, self.statement.st, int32(i)))
				held.letGo()
			case sqlite3.SQLITE_FLOAT:
				converted = MakeFloat(sqlite3.Xsqlite3_column_double(tls, self.statement.st, int32(i)))
				held.letGo()
			case sqlite3.SQLITE_TEXT:
				textPtr := sqlite3.Xsqlite3_column_text(tls, self.statement.st, int32(i))
				if textPtr == 0 && sqlite3.Xsqlite3_errcode(tls, db) == sqlite3.SQLITE_NOMEM {
					held.letGo()
					PyErr_NoMemory(ts)
					return NULL
				}
				nbytes := sqlite3.Xsqlite3_column_bytes(tls, self.statement.st, int32(i))
				text := sqliteGoStringN(textPtr, nbytes)
				held.letGo()
				converted = sqliteConvertText(ts, self, text, func() string {
					held, ok := sqliteHold(ts, db)
					if !ok {
						return "" // the interrupt is raised again after the error
					}
					defer held.letGo()
					return sqliteGoString(sqlite3.Xsqlite3_column_name(tls, self.statement.st, int32(i)))
				})
			default:
				blobPtr := sqlite3.Xsqlite3_column_blob(tls, self.statement.st, int32(i))
				if blobPtr == 0 && sqlite3.Xsqlite3_errcode(tls, db) == sqlite3.SQLITE_NOMEM {
					held.letGo()
					PyErr_NoMemory(ts)
					return NULL
				}
				nbytes := sqlite3.Xsqlite3_column_bytes(tls, self.statement.st, int32(i))
				converted = PyBytes_FromStringAndSize(sqliteGoStringN(blobPtr, nbytes))
				held.letGo()
			}
		}
		if converted.IsNULL() {
			return NULL
		}
		PyTuple_SET_ITEM(rowT, i, converted)
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return row
}

// sqliteColumnConverter returns the converter of column i, or None.
func sqliteColumnConverter(self *sqliteCursor, i int) Value {
	if self.connection.detectTypes != 0 && !self.rowCastMap.IsNULL() && i < PyList_GET_SIZE(asList(self.rowCastMap)) {
		return PyList_GET_ITEM(asList(self.rowCastMap), i)
	}
	return Py_None
}

// sqliteConvertText makes the object of a text of a row with the connection's
// text_factory: the SQLITE_TEXT case of _pysqlite_fetch_one_row. colname
// returns the name of the text's column.
func sqliteConvertText(ts *ThreadState, self *sqliteCursor, text string, colname func() string) Value {
	factory := self.connection.textFactory
	if Is(factory, typeValue(&PyUnicode_Type)) {
		converted := PyUnicode_DecodeUTF8(ts, text, cstring{})
		if converted.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_UnicodeDecodeError) {
			PyErr_Clear(ts)
			msg := sqliteUTF8DecodeErrorMessage(colname(), text)
			PyErr_SetObject(ts, asType(self.connection.OperationalError), PyUnicode_FromString(sqliteASCIIReplace(msg)))
		}
		return converted
	}
	if Is(factory, typeValue(&PyBytes_Type)) {
		return PyBytes_FromStringAndSize(text)
	}
	if Is(factory, typeValue(&PyByteArray_Type)) {
		return PyByteArray_FromStringAndSize(ts, []byte(text), len(text))
	}
	return PyObject_CallOneArg(ts, factory, PyBytes_FromStringAndSize(text))
}

// sqliteCursorBufferRows runs the statement of self, which has a row, to its
// end, and keeps its rows for the fetches.
//
// orochi: C leaves the statement where it is until its rows are fetched or
// the cursor is dropped, whose cursor_dealloc resets it. As nothing tells
// orochi at once that a cursor is dropped, a statement that writes would stay
// active until a collection: SQLite commits nothing in autocommit mode while
// one is, so that `con.execute("PRAGMA journal_mode = wal")`, which dbm.sqlite3
// runs, kept every later write of the connection out of the database, and
// commit() failed with "SQL statements in progress". Such a statement does all
// its writes in its first step (RETURNING) or has one row (PRAGMA), so that
// only the time of its last step differs, with one exception: each step of
// PRAGMA incremental_vacuum frees a page, and here all of them run even if
// nobody fetches its (empty) rows. What a program can see while rows are left:
//   - total_changes and changes() count the statement's changes already, as
//     they do in C once the last row is fetched; rowcount does not;
//   - commit(), VACUUM and DROP TABLE of the table work, where C fails with
//     "SQL statements in progress" or "database table is locked";
//   - an error of the last step (a "database is locked" of the commit in
//     autocommit mode, an interrupt) is raised by execute(), not by a fetch.
//
// The last step commits in autocommit mode, for which a dropped object may
// have the lock (sqlite3dropped.go). SQLite has undone the statement then, and
// it runs again from its start.
//
// db is the handle of sqliteUseDB. It returns -1 with an exception set.
func sqliteCursorBufferRows(ts *ThreadState, self *sqliteCursor, db uintptr) int {
	tls := sqliteThreadTLS(ts)
	con, s := self.connection, self.statement.sqliteStmtState
	st := sqliteStmtUse(s)
	defer sqliteStmtUnuse(ts, s)
	pending := &sqlitePendingRows{isDML: self.statement.isDML != 0}
	ncols := sqlite3.Xsqlite3_data_count(tls, st)
	converters := make([]bool, ncols)
	held, ok := sqliteHold(ts, db)
	if !ok {
		return -1
	}
	for i := range converters {
		converters[i] = !Is(sqliteColumnConverter(self, i), Py_None)
		pending.names = append(pending.names, sqliteGoString(sqlite3.Xsqlite3_column_name(tls, st, int32(i))))
	}
	held.letGo()
	again, noMemory := false, false
	// Without the GIL.
	run := func(tls *libc.TLS) int32 {
		var chunk []byte
		rc := int32(sqlite3.SQLITE_ROW)
		if again {
			pending.chunks, pending.left = nil, 0
			rc = sqlite3.Xsqlite3_step(tls, st)
		}
		again = true
		for rc == sqlite3.SQLITE_ROW {
			if len(chunk) >= sqlitePendingChunk {
				pending.chunks = append(pending.chunks, chunk)
				chunk = make([]byte, 0, len(chunk)+len(chunk)/8)
			}
			for i := range ncols {
				if chunk = sqliteAppendColumn(tls, db, st, i, converters[i], chunk); chunk == nil {
					noMemory = true
					return sqlite3.SQLITE_NOMEM
				}
			}
			pending.left++
			rc = sqlite3.Xsqlite3_step(tls, st)
		}
		if rc != sqlite3.SQLITE_DONE {
			// It returns the same error.
			return sqlite3.Xsqlite3_reset(tls, st)
		}
		pending.chunks = append(pending.chunks, chunk)
		pending.changes = int64(sqlite3.Xsqlite3_changes(tls, db))
		return rc
	}
	var rc int32
	commits := int32(0)
	if con.db == db && pending.isDML {
		if commits = sqliteAutocommitOf(ts, db); commits == sqliteRefused {
			return -1
		}
	}
	if commits != 0 {
		rc = sqliteRetryEntered(ts, con, db, sqlite3.Xsqlite3_sql(tls, st), false, run)
	} else {
		rc = sqliteCallOnce(ts, con, db, false, run)
	}
	if rc == sqliteRefused {
		return -1
	}
	if noMemory {
		PyErr_NoMemory(ts)
		return -1
	}
	if rc != sqlite3.SQLITE_DONE {
		if con.db == db && PyErr_Occurred(ts) != nil {
			sqlitePrintOrClearCallbackError(ts, con.state)
		}
		sqliteSetErrorOfCall(ts, con, tls, db, rc)
		return -1
	}
	self.pending = pending
	return 0
}

// sqliteFetchPendingRow is _pysqlite_fetch_one_row for the rows of
// sqliteCursorBufferRows. It returns the row and the position after it.
func sqliteFetchPendingRow(ts *ThreadState, self *sqliteCursor, pending *sqlitePendingRows) (Value, int) {
	b := pending.chunks[0][pending.pos:]
	takeBytes := func() string {
		n, w := binary.Uvarint(b)
		text := string(b[w : w+int(n)])
		b = b[w+int(n):]
		return text
	}
	rowT := PyTuple_New(len(pending.names))
	for i := range pending.names {
		typ := b[0]
		b = b[1:]
		var integer int64
		var float float64
		var text string
		switch typ &^ sqliteColumnHasBlob {
		case sqlite3.SQLITE_NULL:
		case sqlite3.SQLITE_INTEGER:
			v, w := binary.Varint(b)
			integer = v
			b = b[w:]
		case sqlite3.SQLITE_FLOAT:
			float = math.Float64frombits(binary.LittleEndian.Uint64(b))
			b = b[8:]
		default:
			text = takeBytes()
		}
		var blob string
		if typ&sqliteColumnHasBlob != 0 {
			typ &^= sqliteColumnHasBlob
			blob = takeBytes()
		}
		converter := sqliteColumnConverter(self, i)
		var converted Value
		switch {
		case !Is(converter, Py_None):
			// sqlite3_column_blob() is NULL for a NULL and for an empty
			// value.
			if blob == "" {
				converted = Py_None
			} else {
				converted = PyObject_CallOneArg(ts, converter, PyBytes_FromStringAndSize(blob))
			}
		case typ == sqlite3.SQLITE_NULL:
			converted = Py_None
		case typ == sqlite3.SQLITE_INTEGER:
			converted = MakeInt(integer)
		case typ == sqlite3.SQLITE_FLOAT:
			converted = MakeFloat(float)
		case typ == sqlite3.SQLITE_TEXT:
			converted = sqliteConvertText(ts, self, text, func() string { return pending.names[i] })
		default:
			converted = PyBytes_FromStringAndSize(text)
		}
		if converted.IsNULL() {
			return NULL, 0
		}
		PyTuple_SET_ITEM(rowT, i, converted)
	}
	return rowT.value(), len(pending.chunks[0]) - len(b)
}

// sqliteCursorNextPending is the part of pysqlite_cursor_iternext that
// fetches a row and steps, for the rows of sqliteCursorBufferRows.
func sqliteCursorNextPending(ts *ThreadState, self *sqliteCursor) Value {
	pending := self.pending
	self.locked = 1 // GH-80254: Prevent recursive use of cursors.
	row, pos := sqliteFetchPendingRow(ts, self, pending)
	self.locked = 0
	if row.IsNULL() {
		return NULL
	}
	pending.pos = pos
	if pos == len(pending.chunks[0]) && len(pending.chunks) > 1 {
		pending.chunks[0] = nil
		pending.chunks = pending.chunks[1:]
		pending.pos = 0
	}
	pending.left--
	if pending.left == 0 {
		if pending.isDML {
			self.rowcount = pending.changes
		}
		self.pending = nil
	}
	return row
}

// sqliteStmtStep is the step of the statement s, or sqliteRefused with an
// exception.
func sqliteStmtStep(ts *ThreadState, s *sqliteStmtState) int32 {
	tls := sqliteThreadTLS(ts)
	st := sqliteStmtUse(s)
	db := sqlite3.Xsqlite3_db_handle(tls, st)
	rc := int32(sqliteRefused)
	if held, ok := sqliteHoldStmt(ts, s); ok {
		call := sqliteBlock(ts, db)
		save := PyEval_SaveThread(ts)
		rc = sqlite3.Xsqlite3_step(tls, st)
		call.end()
		held.letGo()
		PyEval_RestoreThread(save)
	}
	sqliteStmtUnuse(ts, s)
	return rc
}

// sqliteStmtFirstStep is sqliteStmtStep for the first step of s, a statement
// of con with the handle db, which takes the locks: a dropped object may have
// them (sqlite3dropped.go). The result is that of sqliteRetry.
func sqliteStmtFirstStep(ts *ThreadState, con *sqliteConnection, db uintptr, s *sqliteStmtState) int32 {
	if len(con.state.cursors) == 0 && len(con.state.blobs) == 0 || con.db != db {
		// A callback of the statement can have closed con for executemany.
		if !sqliteEnter(ts, con) {
			return sqliteRefused
		}
		rc := sqliteStmtStep(ts, s)
		sqliteLeave(con)
		return rc
	}
	st := sqliteStmtUse(s)
	defer sqliteStmtUnuse(ts, s)
	return sqliteRetry(ts, con, db, sqlite3.Xsqlite3_sql(sqliteThreadTLS(ts), st), func(tls *libc.TLS) int32 {
		rc := sqlite3.Xsqlite3_step(tls, st)
		if rc != sqlite3.SQLITE_ROW && rc != sqlite3.SQLITE_DONE {
			// For the next step; it returns the same error.
			rc = sqlite3.Xsqlite3_reset(tls, st)
		}
		return rc
	})
}

// sqliteCall is a call of SQLite that can run for as long as the program
// likes: a statement, or the wait for a lock of the database that another
// connection holds. The cancellation of a Run interrupts it as
// Connection.interrupt does, and ends the wait for the lock, which SQLite's
// own interruption leaves alone, as if the timeout of the connection had
// passed.
type sqliteCall struct {
	*cancelBlocked
	ts      *ThreadState // when the call is in ts.sqliteCalls
	dbs     [2]uintptr   // the second is 0 for all calls but that of a backup
	timeout [2]int32     // the connections'
	ended   bool
}

// The offsets of the timeout, of the state and of u1.isInterrupted, the first
// member of a union, in the struct sqlite3, and the state of a connection
// that was closed while it was in use.
const (
	sqliteOpenState     = unsafe.Offsetof(sqlite3.Tsqlite3{}.FeOpenState)
	sqliteStateZombie   = sqlite3.SQLITE_STATE_ZOMBIE
	sqliteBusyTimeout   = unsafe.Offsetof(sqlite3.Tsqlite3{}.FbusyTimeout)
	sqliteIsInterrupted = unsafe.Offsetof(sqlite3.Tsqlite3{}.Fu1)
)

// sqliteBlock begins a sqliteCall on db, nil in a thread whose calls nothing
// interrupts (cancel_interrupts), except in a greenlet, which can be unwound out
// of it. db is 0 for a statement that is finalized.
func sqliteBlock(ts *ThreadState, db uintptr) *sqliteCall {
	return sqliteBlock2(ts, db, 0)
}

// sqliteBlock2 is sqliteBlock for a call that waits for the locks of two
// connections.
func sqliteBlock2(ts *ThreadState, db, db2 uintptr) *sqliteCall {
	if db == 0 {
		return nil
	}
	if ts.cancel != nil {
		call := &sqliteCall{dbs: [2]uintptr{db, db2}}
		call.cancelBlocked = cancel_block(ts, call)
		return call
	}
	if th := ts.greenlets; th != nil && th.current != th.main {
		call := &sqliteCall{ts: ts, dbs: [2]uintptr{db, db2}}
		ts.sqliteCalls = append(ts.sqliteCalls, call)
		call.cancelBlocked = cancel_block(ts, call) // nil but in a thread that Python code started
		return call
	}
	if cancel_interrupts(ts) {
		// The end of the interpreter ends the call: the statement would go on
		// after it.
		call := &sqliteCall{dbs: [2]uintptr{db, db2}}
		call.cancelBlocked = cancel_block(ts, call)
		return call
	}
	return nil
}

// sqliteBlockClose is sqliteBlock for a call that ends a blob of db, which
// can commit what was written. used says that the caller keeps db open. If
// not, the program may have closed or dropped the connection, and the call
// frees it when the blob was the last to use it: such a connection only loses
// its timeout.
func sqliteBlockClose(ts *ThreadState, db uintptr, used bool) *sqliteCall {
	if cancel_interrupts(ts) && (!used || libc.AtomicLoadNUint8(db+sqliteOpenState, 0) == sqliteStateZombie) {
		libc.AtomicStorePInt32(db+sqliteBusyTimeout, 0)
		return nil
	}
	return sqliteBlock(ts, db)
}

func (call *sqliteCall) unblock() {
	// Not the thread's TLS, which the call uses.
	tls := libc.NewTLS()
	for i, db := range call.dbs {
		if db == 0 {
			continue
		}
		if !call.ended {
			call.timeout[i] = libc.AtomicLoadPInt32(db + sqliteBusyTimeout)
			libc.AtomicStorePInt32(db+sqliteBusyTimeout, 0)
		}
		sqlite3.Xsqlite3_interrupt(tls, db)
	}
	call.ended = true
	tls.Close()
}

// end ends the call. The caller calls it before it finalizes the statement:
// a statement keeps the memory of a connection that a callback closed.
func (call *sqliteCall) end() {
	if call == nil {
		return
	}
	call.cancelBlocked.end()
	if ts := call.ts; ts != nil {
		ts.sqliteCalls = ts.sqliteCalls[:len(ts.sqliteCalls)-1]
		if ts.unwinds {
			cancel_unwind(ts)
		}
	}
	if !call.ended {
		return
	}
	for i, db := range call.dbs {
		if db == 0 {
			continue
		}
		libc.AtomicStorePInt32(db+sqliteBusyTimeout, call.timeout[i])
		// SQLite ends an interruption only when no statement of the
		// connection is active: one whose rows the program has not fetched
		// would make every later statement fail.
		libc.AtomicStorePInt32(db+sqliteIsInterrupted, 0)
	}
}

func sqlitePrintOrClearCallbackError(ts *ThreadState, state *sqliteState) {
	if state.enableCallbackTracebacks != 0 {
		PyErr_Print(ts)
	} else {
		PyErr_Clear(ts)
	}
}

// sqliteChanges is sqlite3_changes for con, whose handle was db when the call
// began. A callback of the statement can have closed con: C calls it with NULL
// then, for which it returns 0 when SQLite is built to check its arguments.
// It returns false with an exception when the wait for another thread ended
// (sqliteHold).
func sqliteChanges(ts *ThreadState, tls *libc.TLS, con *sqliteConnection, db uintptr) (int64, bool) {
	if sqliteClosedInCall(ts, con, db) {
		return 0, true
	}
	held, ok := sqliteHoldShared(ts, con.stmts, db)
	if !ok {
		return 0, false
	}
	changes := int64(sqlite3.Xsqlite3_changes(tls, db))
	held.letGo()
	return changes, true
}

// sqliteCursorDescribe sets the description of self, whose statement has numcols
// columns. It returns false with an exception.
func sqliteCursorDescribe(ts *ThreadState, self *sqliteCursor, db uintptr, numcols int) bool {
	held, ok := sqliteHoldShared(ts, self.connection.stmts, db)
	if !ok {
		return false
	}
	defer held.letGo()
	tls := sqliteThreadTLS(ts)
	descrT := PyTuple_New(numcols)
	self.description = descrT.value()
	for i := 0; i < numcols; i++ {
		colnamePtr := sqlite3.Xsqlite3_column_name(tls, self.statement.st, int32(i))
		if colnamePtr == 0 {
			PyErr_NoMemory(ts)
			return false
		}
		columnName := sqliteBuildColumnName(ts, self, sqliteGoString(colnamePtr))
		if columnName.IsNULL() {
			return false
		}
		descriptor := PyTuple_Pack(columnName, Py_None, Py_None, Py_None, Py_None, Py_None, Py_None)
		PyTuple_SET_ITEM(descrT, i, descriptor)
	}
	return true
}

// sqliteCursorEndStatement drops the statement of self, whose reset had the
// result rc. One that was not reset (sqliteRefused) and has rows to fetch stays
// with self.
func sqliteCursorEndStatement(ts *ThreadState, self *sqliteCursor, rc int32) {
	if rc == sqliteRefused && sqlite3.Xsqlite3_stmt_busy(sqliteThreadTLS(ts), self.statement.st) != 0 {
		sqliteCursorKeepStatement(ts, self)
		return
	}
	sqliteReleaseStatement(self)
}

func sqliteQueryExecute(ts *ThreadState, self *sqliteCursor, multiple bool, operation, secondArgument Value) Value {
	// The handle stays open until the end of this call (sqliteUseDB).
	var db uintptr
	if self.connection != nil {
		db = sqliteUseDB(self.connection)
		defer sqliteUnuseDB(ts, self.connection)
	}
	var parametersIter, parametersList Value
	retErr := func() Value {
		// orochi: C unlocks the cursor here, and stmt_reset() releases the GIL
		// after it: another thread can use the cursor before this one drops
		// the statement.
		defer func() { self.locked = 0 }()
		if PyErr_Occurred(ts) != nil {
			// The unread rows go with the statement that C resets.
			self.pending = nil
			if self.statement != nil {
				sqlite3State, rc := int32(sqliteRefused), int32(sqliteRefused)
				if held, ok := sqliteHold(ts, db); ok {
					sqlite3State = sqlite3.Xsqlite3_errcode(sqliteThreadTLS(ts), db)
					held.letGo()
					// stmt_reset() may return a previously set exception,
					// either triggered because of Python or sqlite3.
					rc = sqliteStatementReset(ts, self.statement)
				}
				sqliteCursorEndStatement(ts, self, rc)
				if sqlite3State == sqlite3.SQLITE_OK && rc != sqlite3.SQLITE_OK && rc != sqliteRefused {
					sqliteCursorCannotResetStmtError(ts, self, true)
				}
			}
			self.rowcount = -1
			return NULL
		}
		if self.statement != nil {
			sqliteCursorEndStatement(ts, self, sqliteRefused)
		}
		return valueOf(self)
	}
	// resetFailure is C's reset_failure: stmt_reset failed with rc and no
	// exception is set, or it was refused.
	resetFailure := func(rc int32) Value {
		if rc == sqliteRefused {
			return retErr()
		}
		self.locked = 0
		self.rowcount = -1
		self.pending = nil
		sqliteReleaseStatement(self)
		sqliteCursorCannotResetStmtError(ts, self, false)
		return NULL
	}

	if !sqliteCheckCursor(ts, self) {
		if self.locked != 0 {
			// orochi: C unlocks the cursor and drops the statement that the
			// outer call is still running, which can crash it.
			return NULL
		}
		return retErr()
	}
	self.locked = 1

	if multiple {
		if PyIter_Check(secondArgument) {
			parametersIter = secondArgument
		} else {
			parametersIter = PyObject_GetIter(ts, secondArgument)
			if parametersIter.IsNULL() {
				return retErr()
			}
		}
	} else {
		parametersList = PyList_New(0).value()
		if secondArgument.IsNULL() {
			secondArgument = PyTuple_New(0).value()
		}
		if PyList_Append(ts, parametersList, secondArgument) != 0 {
			return retErr()
		}
		parametersIter = PyObject_GetIter(ts, parametersList)
		if parametersIter.IsNULL() {
			return retErr()
		}
	}

	self.description = Py_None
	self.pending = nil
	if self.statement != nil {
		// Reset pending statements on this cursor.
		if rc := sqliteStatementReset(ts, self.statement); rc != sqlite3.SQLITE_OK {
			return resetFailure(rc)
		}
		sqliteReleaseStatement(self)
	}
	if PyUnicode_Check(operation) && !sqliteCheckStatement(ts, self.connection, db, func() string { return PyUnicode_AsUTF8(asStr(operation)) }) {
		return retErr() // orochi: sqlite3guard.go
	}
	cached := sqliteGetStatementFromCache(ts, self, operation, db)
	if cached == nil {
		return retErr()
	}
	state := self.connection.state
	tls := sqliteThreadTLS(ts)
	if (cached.ownerToken != 0 && cached.ownerToken != self.ownerToken) ||
		sqlite3.Xsqlite3_stmt_busy(tls, cached.st) != 0 {
		fresh := sqliteStatementCreate(ts, self.connection, operation)
		if fresh == nil {
			return retErr()
		}
		sqliteAdoptStatement(self, fresh)
	} else {
		sqliteAdoptStatement(self, cached)
	}
	if multiple && sqlite3.Xsqlite3_stmt_readonly(tls, self.statement.st) != 0 {
		PyErr_SetString(ts, asType(state.ProgrammingError),
			"executemany() can only execute DML statements.")
		return retErr()
	}
	if rc := sqliteStatementReset(ts, self.statement); rc != sqlite3.SQLITE_OK {
		return resetFailure(rc)
	}
	if self.connection.db == db && !sqliteSettleReads(ts, self.connection) { // orochi: sqlite3dropped.go
		return retErr()
	}
	if sqliteUsesSchema(ts, db) && sqliteChangesSchema(tls, self.statement.st) { // orochi: sqlite3guard.go
		sqliteSchemaLockedError(ts, self.connection)
		return retErr()
	}
	if self.statement.isDML != 0 {
		self.rowcount = 0
	} else {
		self.rowcount = -1
	}

	if self.connection.autocommit == sqliteAUTOCOMMIT_LEGACY &&
		!self.connection.isolationLevelIsNone &&
		self.statement.isDML != 0 {
		autocommit := int32(sqliteRefused)
		if held, ok := sqliteHoldShared(ts, self.connection.stmts, db); ok {
			autocommit = sqlite3.Xsqlite3_get_autocommit(tls, db)
			held.letGo()
		}
		if autocommit < 0 || autocommit > 0 && sqliteBeginTransaction(ts, self.connection) < 0 {
			return retErr()
		}
	}

	for {
		parameters := PyIter_Next(ts, parametersIter)
		if parameters.IsNULL() {
			break
		}
		sqliteBindParameters(ts, state, self.statement, parameters)
		if PyErr_Occurred(ts) != nil {
			return retErr()
		}
		rc := sqliteStmtFirstStep(ts, self.connection, db, self.statement.sqliteStmtState)
		if rc != sqlite3.SQLITE_DONE && rc != sqlite3.SQLITE_ROW {
			if rc == sqliteRefused {
				return retErr()
			}
			if rc == sqlite3.SQLITE_MISUSE && self.connection.db != db && PyErr_Occurred(ts) != nil {
				// orochi: a finalizer closed the connection (sqliteRetry).
				return retErr()
			}
			if PyErr_Occurred(ts) != nil {
				sqlitePrintOrClearCallbackError(ts, state)
			}
			if sqliteClosedInCall(ts, self.connection, db) {
				// The handle is NULL for C.
				sqliteSetErrorFromDB(ts, state, tls, self.connection.db)
			} else if self.statement.st == 0 {
				// The step of a NULL statement (SQL of only spaces and
				// comments) fails without an error of db: no exception.
				sqliteSetErrorFromDB(ts, state, tls, db)
			} else {
				sqliteSetErrorFromCall(ts, state, tls, db, rc)
			}
			return retErr()
		}
		if PyErr_Occurred(ts) != nil {
			// orochi: a collation raised, which SQLite does not know. C goes
			// on and asks for the next parameters with the exception set.
			return retErr()
		}
		if n := sqliteBuildRowCastMap(ts, self, db); n != 0 {
			if n == -1 {
				_PyErr_FormatFromCause(ts, asType(state.OperationalError), "Error while building row_cast_map")
			}
			return retErr()
		}
		save := PyEval_SaveThread(ts)
		numcols := int(sqlite3.Xsqlite3_column_count(tls, self.statement.st))
		PyEval_RestoreThread(save)
		if Is(self.description, Py_None) && numcols > 0 && !sqliteCursorDescribe(ts, self, db, numcols) {
			return retErr()
		}
		if rc == sqlite3.SQLITE_DONE {
			if self.statement.isDML != 0 {
				changes, ok := sqliteChanges(ts, tls, self.connection, db)
				if !ok {
					return retErr()
				}
				self.rowcount += changes
			}
			if rc := sqliteStatementReset(ts, self.statement); rc != sqlite3.SQLITE_OK {
				return resetFailure(rc)
			}
		}
	}

	if !multiple {
		lastrowid := int64(0)
		if !sqliteClosedInCall(ts, self.connection, db) { // orochi: see sqliteChanges
			held, ok := sqliteHoldShared(ts, self.connection.stmts, db)
			if !ok {
				return retErr()
			}
			save := PyEval_SaveThread(ts)
			lastrowid = sqlite3.Xsqlite3_last_insert_rowid(tls, db)
			held.letGo()
			PyEval_RestoreThread(save)
		}
		self.lastrowid = MakeInt(lastrowid)
	}
	if self.statement != nil && sqlite3.Xsqlite3_stmt_busy(tls, self.statement.st) != 0 &&
		sqlite3.Xsqlite3_stmt_readonly(tls, self.statement.st) == 0 {
		if sqliteCursorBufferRows(ts, self, db) < 0 {
			return retErr()
		}
		if rc := sqliteStatementReset(ts, self.statement); rc != sqlite3.SQLITE_OK {
			return resetFailure(rc)
		}
	}
	return retErr()
}

func sqliteCursorExecute(ts *ThreadState, selfV Value, args []Value) Value {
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
	return sqliteQueryExecute(ts, sqliteCursorCAST(selfV), false, args[0], parameters)
}

func sqliteCursorExecutemany(ts *ThreadState, selfV Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "executemany", len(args), 2, 2) {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "executemany", "argument 1", "str", args[0])
		return NULL
	}
	return sqliteQueryExecute(ts, sqliteCursorCAST(selfV), true, args[0], args[1])
}

func sqliteCursorExecutescript(ts *ThreadState, selfV, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "executescript", "argument", "str", arg)
		return NULL
	}
	script, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
	if !ok {
		return NULL
	}
	if strings.IndexByte(script, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	return sqliteCursorExecutescriptImpl(ts, sqliteCursorCAST(selfV), selfV, script)
}

// sqliteCursorExecutescriptImpl is pysqlite_cursor_executescript_impl.
func sqliteCursorExecutescriptImpl(ts *ThreadState, self *sqliteCursor, selfV Value, script string) Value {
	if !sqliteCheckCursor(ts, self) {
		return NULL
	}
	tls := sqliteThreadTLS(ts)
	db := sqliteUseDB(self.connection)
	defer sqliteUnuseDB(ts, self.connection)
	if !sqliteCheckNoTarget(ts, self.connection) { // orochi: sqlite3guard.go
		return NULL
	}
	sqlLen := len(script)
	held, ok := sqliteHold(ts, db)
	if !ok {
		return NULL
	}
	maxLength := sqlite3.Xsqlite3_limit(tls, db, sqlite3.SQLITE_LIMIT_SQL_LENGTH, -1)
	autocommit := sqlite3.Xsqlite3_get_autocommit(tls, db)
	held.letGo()
	if uint64(sqlLen) > uint64(uint32(maxLength)) {
		PyErr_SetString(ts, asType(self.connection.DataError), "query string is too large")
		return NULL
	}

	// Commit if needed
	if self.connection.autocommit == sqliteAUTOCOMMIT_LEGACY && autocommit == 0 {
		commit := sqliteCString(tls, "COMMIT")
		rc := sqliteRetry(ts, self.connection, db, commit, func(tls *libc.TLS) int32 {
			return sqlite3.Xsqlite3_exec(tls, db, commit, 0, 0, 0)
		})
		libc.Xfree(tls, commit)
		if rc != sqlite3.SQLITE_OK {
			sqliteSetErrorOfCall(ts, self.connection, tls, db, rc)
			return NULL
		}
	}

	// One copy of the script in C memory; each statement starts at the tail
	// of the one before, as in C.
	cscript := sqliteCString(tls, script)
	defer libc.Xfree(tls, cscript)
	out := tls.Alloc(2 * sqlitePtrBytes)
	sql := cscript
	rc := int32(sqlite3.SQLITE_OK)
	for {
		if self.connection.db == db && !sqliteSettleReads(ts, self.connection) { // orochi: sqlite3dropped.go
			rc = sqlite3.SQLITE_MISUSE
			break
		}
		if !sqliteCheckStatement(ts, self.connection, db, func() string { return sqliteGoString(sql) }) {
			// orochi: sqlite3guard.go.
			tls.Free(2 * sqlitePtrBytes)
			return NULL
		}
		inUse, refused := sqliteUsesSchema(ts, db), false
		rc = sqliteRetry(ts, self.connection, db, sql, func(tls *libc.TLS) int32 {
			rc := sqlite3.Xsqlite3_prepare_v2(tls, db, sql, int32(sqlLen+1), out, out+sqlitePtrSize)
			if rc == sqlite3.SQLITE_OK {
				stmt := sqliteLoadPtr(out)
				refused = inUse && sqliteChangesSchema(tls, stmt)
				for !refused && sqlite3.Xsqlite3_step(tls, stmt) == sqlite3.SQLITE_ROW {
				}
				rc = sqlite3.Xsqlite3_finalize(tls, stmt)
			}
			return rc
		})
		if refused {
			tls.Free(2 * sqlitePtrBytes)
			sqliteSchemaLockedError(ts, self.connection)
			return NULL
		}
		if rc != sqlite3.SQLITE_OK {
			break
		}
		tail := sqliteLoadPtr(out + sqlitePtrSize)
		if libc.AtomicLoadNUint8(tail, 0) == 0 {
			break
		}
		if self.connection.db != db {
			rc = sqlite3.SQLITE_MISUSE // a callback closed the connection
			break
		}
		sqlLen -= int(tail - sql)
		sql = tail
	}
	tls.Free(2 * sqlitePtrBytes)
	if rc != sqlite3.SQLITE_OK {
		sqliteSetErrorOfCall(ts, self.connection, tls, db, rc)
		return NULL
	}
	return selfV
}

func sqliteCursorIternext(ts *ThreadState, op Value) Value {
	self := sqliteCursorCAST(op)
	if !sqliteCheckCursor(ts, self) {
		return NULL
	}
	if self.pending != nil {
		row := sqliteCursorNextPending(ts, self)
		if !row.IsNULL() && !Is(self.rowFactory, Py_None) {
			row = PyObject_Vectorcall(ts, self.rowFactory, []Value{op, row}, nil)
		}
		return row
	}
	if self.statement == nil {
		return NULL
	}
	s := self.statement.sqliteStmtState
	stmt := s.st
	if stmt == 0 || sqlite3.Xsqlite3_data_count(sqliteThreadTLS(ts), stmt) == 0 {
		return NULL
	}
	db := sqliteUseDB(self.connection)
	defer sqliteUnuseDB(ts, self.connection)
	self.locked = 1
	var row Value
	if ts.cancel == nil || !s.set.shared {
		row = sqliteFetchOneRow(ts, self, false)
	} else {
		row = sqliteFetchRowHeld(ts, self, db)
	}
	if row.IsNULL() {
		self.locked = 0
		return NULL
	}
	// orochi: the cursor stays locked during the step, and the reset after
	// it. In C another thread, or a callback of the step, can drop the
	// statement there, and the process crashes.
	rc := sqliteStmtStep(ts, s)
	tls := sqliteThreadTLS(ts)
	if rc == sqliteRefused {
		self.locked = 0
		return NULL
	}
	if rc == sqlite3.SQLITE_DONE {
		if self.statement.isDML != 0 {
			changes, ok := sqliteChanges(ts, tls, self.connection, db)
			if !ok {
				sqliteCursorEndStatement(ts, self, sqliteRefused)
				self.locked = 0
				return NULL
			}
			self.rowcount = changes
		}
		rc = sqliteStatementReset(ts, self.statement)
		sqliteCursorEndStatement(ts, self, rc)
		self.locked = 0
		if rc != sqlite3.SQLITE_OK {
			if rc != sqliteRefused {
				sqliteCursorCannotResetStmtError(ts, self, false)
			}
			return NULL
		}
	} else if rc != sqlite3.SQLITE_ROW {
		if sqliteClosedInCall(ts, self.connection, db) {
			db = self.connection.db // NULL
		}
		rc = sqliteSetErrorFromDB(ts, self.connection.state, tls, db)
		resetRc := sqliteStatementReset(ts, self.statement)
		sqliteCursorEndStatement(ts, self, resetRc)
		self.locked = 0
		if rc == sqlite3.SQLITE_OK && resetRc != sqlite3.SQLITE_OK && resetRc != sqliteRefused {
			sqliteCursorCannotResetStmtError(ts, self, false)
		}
		return NULL
	}
	self.locked = 0
	if !Is(self.rowFactory, Py_None) {
		row = PyObject_Vectorcall(ts, self.rowFactory, []Value{op, row}, nil)
	}
	return row
}

func sqliteCursorFetchone(ts *ThreadState, selfV Value) Value {
	row := sqliteCursorIternext(ts, selfV)
	if row.IsNULL() && PyErr_Occurred(ts) == nil {
		return Py_None
	}
	return row
}

func sqliteCursorFetchmany(ts *ThreadState, selfV Value, args []Value, kwnames *TupleObject) Value {
	self := sqliteCursorCAST(selfV)
	maxrows := self.arraysize
	var buf [1]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteFetchmanyParser, 0, 1, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	if len(unpacked) > 0 && !unpacked[0].IsNULL() {
		if _PyLong_UInt32_Converter(ts, unpacked[0], &maxrows) == 0 {
			return NULL
		}
	}
	list := PyList_New(0).value()
	for maxrows > 0 {
		row := sqliteCursorIternext(ts, selfV)
		if row.IsNULL() {
			break
		}
		if PyList_Append(ts, list, row) < 0 {
			break
		}
		maxrows--
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return list
}

var sqliteFetchmanyParser = _PyArg_Parser{keywords: []string{"size"}, fname: "fetchmany"}

func sqliteCursorFetchall(ts *ThreadState, selfV Value) Value {
	list := PyList_New(0).value()
	for {
		row := sqliteCursorIternext(ts, selfV)
		if row.IsNULL() {
			break
		}
		if PyList_Append(ts, list, row) < 0 {
			break
		}
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return list
}

func sqliteCursorSetinputsizes(ts *ThreadState, selfV, sizes Value) Value {
	return Py_None
}

func sqliteCursorSetoutputsize(ts *ThreadState, selfV Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "setoutputsize", len(args), 1, 2) {
		return NULL
	}
	return Py_None
}

func sqliteCursorClose(ts *ThreadState, selfV Value) Value {
	self := sqliteCursorCAST(selfV)
	if !sqliteCheckCursorLocked(ts, self) {
		return NULL
	}
	if self.connection == nil {
		state := sqlite_get_state(ts)
		if state == nil {
			return NULL
		}
		PyErr_SetString(ts, asType(state.ProgrammingError),
			"Base Cursor.__init__ not called.")
		return NULL
	}
	if !sqliteCheckThread(ts, self.connection) || !sqliteCheckConnection(ts, self.connection) {
		return NULL
	}
	if self.statement != nil {
		self.locked = 1 // orochi: as in sqliteCursorIternext
		rc := sqliteStatementReset(ts, self.statement)
		self.locked = 0
		if rc == sqliteRefused {
			return NULL
		}
		// Force self->statement to be NULL even if stmt_reset() may have
		// failed to avoid a possible double-free if someone calls close()
		// twice as a leak here would be better than a double-free.
		sqliteReleaseStatement(self)
		if rc != sqlite3.SQLITE_OK {
			sqliteCursorCannotResetStmtError(ts, self, false)
			return NULL
		}
	}
	self.pending = nil
	self.closed = 1
	return Py_None
}

func sqliteCursorGetArraysize(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromUInt32(sqliteCursorCAST(obj).arraysize)
}

func sqliteCursorSetArraysize(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_Format(ts, PyExc_AttributeError,
			"attribute 'arraysize' of '%.100s' objects cannot be deleted",
			Py_TYPE(obj).TpName)
		return -1
	}
	var arraysize uint32
	if PyLong_AsUInt32(ts, value, &arraysize) < 0 {
		return -1
	}
	sqliteCursorCAST(obj).arraysize = arraysize
	return 0
}

var sqliteCursorMethods = []PyMethodDef{
	{MlName: "close", MlMeth: methNoargs(sqliteCursorClose), MlFlags: METH_NOARGS, MlDoc: "close($self, /)\n--\n\nCloses the cursor."},
	{MlName: "executemany", MlMeth: methFastcall(sqliteCursorExecutemany), MlFlags: METH_FASTCALL, MlDoc: "executemany($self, sql, seq_of_parameters, /)\n--\n\nRepeatedly executes an SQL statement."},
	{MlName: "executescript", MlMeth: methO(sqliteCursorExecutescript), MlFlags: METH_O, MlDoc: "executescript($self, sql_script, /)\n--\n\nExecutes multiple SQL statements at once."},
	{MlName: "execute", MlMeth: methFastcall(sqliteCursorExecute), MlFlags: METH_FASTCALL, MlDoc: "execute($self, sql, parameters=(), /)\n--\n\nExecutes an SQL statement."},
	{MlName: "fetchall", MlMeth: methNoargs(sqliteCursorFetchall), MlFlags: METH_NOARGS, MlDoc: "fetchall($self, /)\n--\n\nFetches all rows from the resultset."},
	{MlName: "fetchmany", MlMeth: methFastcallKw(sqliteCursorFetchmany), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "fetchmany($self, /, size=1)\n--\n\nFetches several rows from the resultset.\n\n  size\n    The default value is set by the Cursor.arraysize attribute."},
	{MlName: "fetchone", MlMeth: methNoargs(sqliteCursorFetchone), MlFlags: METH_NOARGS, MlDoc: "fetchone($self, /)\n--\n\nFetches one row from the resultset."},
	{MlName: "setinputsizes", MlMeth: methO(sqliteCursorSetinputsizes), MlFlags: METH_O, MlDoc: "setinputsizes($self, sizes, /)\n--\n\nRequired by DB-API. Does nothing in sqlite3."},
	{MlName: "setoutputsize", MlMeth: methFastcall(sqliteCursorSetoutputsize), MlFlags: METH_FASTCALL, MlDoc: "setoutputsize($self, size, column=None, /)\n--\n\nRequired by DB-API. Does nothing in sqlite3."},
}

func sqliteCursorObjectMember(name string, get func(*sqliteCursor) *Value) PyMemberDef {
	return readonlyMember(objectMember[sqliteCursor](name, get, ""))
}

var sqliteCursorMembers = []PyMemberDef{
	// connection is a Go pointer rather than a Value; the getter reads it as
	// CPython's _Py_T_OBJECT member does.
	{Name: "connection", Get: sqliteCursorConnectionGet, Flags: Py_READONLY, ReadOnly: true},
	sqliteCursorObjectMember("description", func(s *sqliteCursor) *Value { return &s.description }),
	sqliteCursorObjectMember("lastrowid", func(s *sqliteCursor) *Value { return &s.lastrowid }),
	{Name: "rowcount", Get: func(ts *ThreadState, obj Value) Value { return MakeInt(sqliteCursorCAST(obj).rowcount) }, Flags: Py_READONLY, ReadOnly: true},
}

func sqliteCursorGetRowFactory(ts *ThreadState, obj Value, closure any) Value {
	self := sqliteCursorCAST(obj)
	if self.rowFactory.IsNULL() {
		// orochi: a cursor whose __init__ has not run; C reads NULL.
		return Py_None
	}
	return self.rowFactory
}

func sqliteCursorSetRowFactory(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError,
			"cannot delete row_factory attribute")
		return -1
	}
	sqliteCursorCAST(obj).rowFactory = value
	return 0
}

var sqliteCursorGetsets = []PyGetSetDef{
	{Name: "arraysize", Get: sqliteCursorGetArraysize, Set: sqliteCursorSetArraysize},
	{Name: "row_factory", Get: sqliteCursorGetRowFactory, Set: sqliteCursorSetRowFactory},
}

func init() {
	sqliteCursorType = TypeObject{
		TpName:           "sqlite3.Cursor",
		specSlots:        true,
		TpBasicsize:      104,
		TpDoc:            "SQLite database cursor class.",
		TpIter:           PyObject_SelfIter,
		TpIternext:       sqliteCursorIternext,
		TpMethods:        sqliteCursorMethods,
		TpMembers:        sqliteCursorMembers,
		TpGetset:         sqliteCursorGetsets,
		TpInit:           sqliteCursorInit,
		TpWeaklistoffset: 96,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOfWeak(0, func(c *sqliteCursor) **weakrefList { return &c.weakreflist }),
	}
}

func sqliteCursorConnectionGet(ts *ThreadState, obj Value) Value {
	c := sqliteCursorCAST(obj).connection
	if c == nil {
		return Py_None
	}
	return valueOf(c)
}
