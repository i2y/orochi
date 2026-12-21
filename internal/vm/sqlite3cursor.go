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
	"strings"
	"sync/atomic"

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
// returns rows, and that has already run to its end.
type sqlitePendingRows struct {
	// statement gives the names of the columns.
	statement *sqliteStatement
	// rows holds the rows in the order of the fetches; next is the index of
	// the first one that is not fetched.
	rows [][]sqliteColumn
	next int
	// changes is sqlite3_changes() after the last step, which the cursor's
	// rowcount takes when the last row is fetched.
	changes int64
}

// sqliteColumn is one column of a row in sqlitePendingRows: its type, and
// its value in the field of that type. text holds the bytes of a text or a
// BLOB, and also those of any other type when the column has a converter,
// which takes sqlite3_column_blob().
type sqliteColumn struct {
	typ     int32
	integer int64
	float   float64
	text    string
}

// sqliteCursorRelease is the statement that a cursor uses and the cursor's
// owner token, which the cursor's Go cleanup reads: it must not refer to the
// cursor.
type sqliteCursorRelease struct {
	stmt  *sqliteStmtState
	token uint64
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
	if self.rel != nil {
		self.rel.stmt = statement.sqliteStmtState
	}
}

// sqliteCursorKeepStatement is called when execute returns with rows still
// to fetch: the cursor keeps its statement, which its collection must reset
// (cursor_clear).
func sqliteCursorKeepStatement(ts *ThreadState, self *sqliteCursor) {
	if self.rel == nil {
		self.rel = &sqliteCursorRelease{token: self.ownerToken}
		sqliteOnCollect(ts, valueOf(self), sqliteCursorCollected, self.rel)
	}
	self.rel.stmt = self.statement.sqliteStmtState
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

func sqliteGetStatementFromCache(ts *ThreadState, self *sqliteCursor, operation Value) *sqliteStatement {
	cache := self.connection.statementCache
	v := PyObject_CallOneArg(ts, cache, operation)
	if v.IsNULL() {
		return nil
	}
	return cast[sqliteStatement](v.O)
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
		copy(libc.GoBytes(p, len(b)), b)
	}
	return p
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

func sqliteBindParam(ts *ThreadState, state *sqliteState, self *sqliteStatement, pos int32, parameter Value) int32 {
	tls := sqliteThreadTLS(ts)
	st := self.st
	if Is(parameter, Py_None) {
		return sqlite3.Xsqlite3_bind_null(tls, st, pos)
	}

	if PyLong_Check(parameter) {
		value := sqliteLongAsInt64(ts, parameter)
		if value == -1 && PyErr_Occurred(ts) != nil {
			return sqlite3.SQLITE_ERROR
		}
		return sqlite3.Xsqlite3_bind_int64(tls, st, pos, value)
	}
	if PyFloat_Check(parameter) {
		value := PyFloat_AsDouble(ts, parameter)
		if value == -1 && PyErr_Occurred(ts) != nil {
			return sqlite3.SQLITE_ERROR
		}
		return sqlite3.Xsqlite3_bind_double(tls, st, pos, value)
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
		rc := sqlite3.Xsqlite3_bind_text(tls, st, pos, p, int32(len(s)), sqlite3.SQLITE_TRANSIENT)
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
		rc := sqlite3.Xsqlite3_bind_blob(tls, st, pos, p, int32(view.Len), sqlite3.SQLITE_TRANSIENT)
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

func sqliteBuildRowCastMap(ts *ThreadState, self *sqliteCursor) int {
	if self.connection.detectTypes == 0 {
		return 0
	}
	self.rowCastMap = PyList_New(0).value()
	tls := sqliteThreadTLS(ts)
	count := int(sqlite3.Xsqlite3_column_count(tls, self.statement.st))
	for i := 0; i < count; i++ {
		converter := NULL
		if self.connection.detectTypes&sqlitePARSE_COLNAMES != 0 {
			colnamePtr := sqlite3.Xsqlite3_column_name(tls, self.statement.st, int32(i))
			if colnamePtr == 0 {
				PyErr_NoMemory(ts)
				self.rowCastMap = NULL
				return -1
			}
			colname := sqliteGoString(colnamePtr)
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
			decltypePtr := sqlite3.Xsqlite3_column_decltype(tls, self.statement.st, int32(i))
			if decltypePtr != 0 {
				decltype := sqliteGoString(decltypePtr)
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

func sqliteFetchOneRow(ts *ThreadState, self *sqliteCursor) Value {
	tls := sqliteThreadTLS(ts)
	save := PyEval_SaveThread(ts)
	numcols := int(sqlite3.Xsqlite3_data_count(tls, self.statement.st))
	PyEval_RestoreThread(save)
	rowT := PyTuple_New(numcols)
	row := rowT.value()
	db := self.connection.db
	for i := 0; i < numcols; i++ {
		converter := sqliteColumnConverter(self, i)
		var converted Value
		if !Is(converter, Py_None) {
			blobPtr := sqlite3.Xsqlite3_column_blob(tls, self.statement.st, int32(i))
			if blobPtr == 0 {
				if sqlite3.Xsqlite3_errcode(tls, db) == sqlite3.SQLITE_NOMEM {
					PyErr_NoMemory(ts)
					return NULL
				}
				converted = Py_None
			} else {
				nbytes := sqlite3.Xsqlite3_column_bytes(tls, self.statement.st, int32(i))
				item := PyBytes_FromStringAndSize(sqliteGoStringN(blobPtr, nbytes))
				converted = PyObject_CallOneArg(ts, converter, item)
			}
		} else {
			save = PyEval_SaveThread(ts)
			coltype := sqlite3.Xsqlite3_column_type(tls, self.statement.st, int32(i))
			PyEval_RestoreThread(save)
			switch coltype {
			case sqlite3.SQLITE_NULL:
				converted = Py_None
			case sqlite3.SQLITE_INTEGER:
				converted = MakeInt(sqlite3.Xsqlite3_column_int64(tls, self.statement.st, int32(i)))
			case sqlite3.SQLITE_FLOAT:
				converted = MakeFloat(sqlite3.Xsqlite3_column_double(tls, self.statement.st, int32(i)))
			case sqlite3.SQLITE_TEXT:
				textPtr := sqlite3.Xsqlite3_column_text(tls, self.statement.st, int32(i))
				if textPtr == 0 && sqlite3.Xsqlite3_errcode(tls, db) == sqlite3.SQLITE_NOMEM {
					PyErr_NoMemory(ts)
					return NULL
				}
				nbytes := sqlite3.Xsqlite3_column_bytes(tls, self.statement.st, int32(i))
				converted = sqliteConvertText(ts, self, self.statement, i, sqliteGoStringN(textPtr, nbytes))
			default:
				blobPtr := sqlite3.Xsqlite3_column_blob(tls, self.statement.st, int32(i))
				if blobPtr == 0 && sqlite3.Xsqlite3_errcode(tls, db) == sqlite3.SQLITE_NOMEM {
					PyErr_NoMemory(ts)
					return NULL
				}
				nbytes := sqlite3.Xsqlite3_column_bytes(tls, self.statement.st, int32(i))
				converted = PyBytes_FromStringAndSize(sqliteGoStringN(blobPtr, nbytes))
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

// sqliteConvertText makes the object of a text in column i of statement with
// the connection's text_factory: the SQLITE_TEXT case of
// _pysqlite_fetch_one_row.
func sqliteConvertText(ts *ThreadState, self *sqliteCursor, statement *sqliteStatement, i int, text string) Value {
	factory := self.connection.textFactory
	if Is(factory, typeValue(&PyUnicode_Type)) {
		converted := PyUnicode_DecodeUTF8(ts, text, cstring{})
		if converted.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_UnicodeDecodeError) {
			PyErr_Clear(ts)
			colname := sqliteGoString(sqlite3.Xsqlite3_column_name(sqliteThreadTLS(ts), statement.st, int32(i)))
			msg := sqliteUTF8DecodeErrorMessage(colname, text)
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
// commit() fails with "SQL statements in progress". Such a statement does all
// its writes in the first step (RETURNING) or has one row (PRAGMA), so only
// the time of its last step differs. It returns -1 with an exception set.
func sqliteCursorBufferRows(ts *ThreadState, self *sqliteCursor) int {
	tls := sqliteThreadTLS(ts)
	st := self.statement.st
	pending := &sqlitePendingRows{statement: self.statement}
	rc := int32(sqlite3.SQLITE_ROW)
	for rc == sqlite3.SQLITE_ROW {
		row := make([]sqliteColumn, sqlite3.Xsqlite3_data_count(tls, st))
		for i := range row {
			c := &row[i]
			c.typ = sqlite3.Xsqlite3_column_type(tls, st, int32(i))
			converter := !Is(sqliteColumnConverter(self, i), Py_None)
			if !converter {
				switch c.typ {
				case sqlite3.SQLITE_NULL:
					continue
				case sqlite3.SQLITE_INTEGER:
					c.integer = sqlite3.Xsqlite3_column_int64(tls, st, int32(i))
					continue
				case sqlite3.SQLITE_FLOAT:
					c.float = sqlite3.Xsqlite3_column_double(tls, st, int32(i))
					continue
				}
			}
			var p uintptr
			if c.typ == sqlite3.SQLITE_TEXT && !converter {
				p = sqlite3.Xsqlite3_column_text(tls, st, int32(i))
			} else {
				p = sqlite3.Xsqlite3_column_blob(tls, st, int32(i))
			}
			if p == 0 {
				if sqlite3.Xsqlite3_errcode(tls, self.connection.db) == sqlite3.SQLITE_NOMEM {
					PyErr_NoMemory(ts)
					return -1
				}
				if converter {
					// A NULL or an empty value, which is None and does not
					// reach the converter.
					c.typ = sqlite3.SQLITE_NULL
				}
				continue
			}
			c.text = sqliteGoStringN(p, sqlite3.Xsqlite3_column_bytes(tls, st, int32(i)))
		}
		pending.rows = append(pending.rows, row)
		rc = sqliteStmtStep(ts, st)
	}
	if rc != sqlite3.SQLITE_DONE {
		if PyErr_Occurred(ts) != nil {
			sqlitePrintOrClearCallbackError(ts, self.connection.state)
		}
		sqliteSetErrorFromDB(ts, self.connection.state, tls, self.connection.db)
		return -1
	}
	pending.changes = int64(sqlite3.Xsqlite3_changes(tls, self.connection.db))
	self.pending = pending
	return 0
}

// sqliteFetchPendingRow is _pysqlite_fetch_one_row for the rows of
// sqliteCursorBufferRows.
func sqliteFetchPendingRow(ts *ThreadState, self *sqliteCursor, pending *sqlitePendingRows) Value {
	columns := pending.rows[pending.next]
	rowT := PyTuple_New(len(columns))
	for i := range columns {
		c := &columns[i]
		converter := sqliteColumnConverter(self, i)
		var converted Value
		switch {
		case c.typ == sqlite3.SQLITE_NULL:
			converted = Py_None
		case !Is(converter, Py_None):
			converted = PyObject_CallOneArg(ts, converter, PyBytes_FromStringAndSize(c.text))
		case c.typ == sqlite3.SQLITE_INTEGER:
			converted = MakeInt(c.integer)
		case c.typ == sqlite3.SQLITE_FLOAT:
			converted = MakeFloat(c.float)
		case c.typ == sqlite3.SQLITE_TEXT:
			converted = sqliteConvertText(ts, self, pending.statement, i, c.text)
		default:
			converted = PyBytes_FromStringAndSize(c.text)
		}
		if converted.IsNULL() {
			return NULL
		}
		PyTuple_SET_ITEM(rowT, i, converted)
	}
	return rowT.value()
}

// sqliteCursorNextPending is the part of pysqlite_cursor_iternext that
// fetches a row and steps, for the rows of sqliteCursorBufferRows.
func sqliteCursorNextPending(ts *ThreadState, self *sqliteCursor) Value {
	pending := self.pending
	self.locked = 1
	row := sqliteFetchPendingRow(ts, self, pending)
	self.locked = 0
	if row.IsNULL() {
		return NULL
	}
	pending.rows[pending.next] = nil
	pending.next++
	if pending.next == len(pending.rows) {
		if pending.statement.isDML != 0 {
			self.rowcount = pending.changes
		}
		self.pending = nil
	}
	return row
}

func sqliteStmtStep(ts *ThreadState, statement uintptr) int32 {
	tls := sqliteThreadTLS(ts)
	save := PyEval_SaveThread(ts)
	rc := sqlite3.Xsqlite3_step(tls, statement)
	PyEval_RestoreThread(save)
	return rc
}

func sqlitePrintOrClearCallbackError(ts *ThreadState, state *sqliteState) {
	if state.enableCallbackTracebacks != 0 {
		PyErr_Print(ts)
	} else {
		PyErr_Clear(ts)
	}
}

func sqliteQueryExecute(ts *ThreadState, self *sqliteCursor, multiple bool, operation, secondArgument Value) Value {
	var parametersIter, parametersList Value
	// resetFailure is C's reset_failure: stmt_reset failed and no exception
	// is set.
	resetFailure := func() Value {
		self.locked = 0
		self.rowcount = -1
		sqliteReleaseStatement(self)
		sqliteCursorCannotResetStmtError(ts, self, false)
		return NULL
	}
	retErr := func() Value {
		self.locked = 0
		if PyErr_Occurred(ts) != nil {
			if self.statement != nil {
				sqlite3State := sqlite3.Xsqlite3_errcode(sqliteThreadTLS(ts), self.connection.db)
				// stmt_reset() may return a previously set exception,
				// either triggered because of Python or sqlite3.
				rc := sqliteStatementReset(ts, self.statement)
				sqliteReleaseStatement(self)
				if sqlite3State == sqlite3.SQLITE_OK && rc != sqlite3.SQLITE_OK {
					sqliteCursorCannotResetStmtError(ts, self, true)
				}
			}
			self.rowcount = -1
			return NULL
		}
		if self.statement != nil {
			if sqlite3.Xsqlite3_stmt_busy(sqliteThreadTLS(ts), self.statement.st) == 0 {
				sqliteReleaseStatement(self)
			} else {
				sqliteCursorKeepStatement(ts, self)
			}
		}
		return valueOf(self)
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
		if sqliteStatementReset(ts, self.statement) != sqlite3.SQLITE_OK {
			return resetFailure()
		}
		sqliteReleaseStatement(self)
	}
	cached := sqliteGetStatementFromCache(ts, self, operation)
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
	if sqliteStatementReset(ts, self.statement) != sqlite3.SQLITE_OK {
		return resetFailure()
	}
	if self.statement.isDML != 0 {
		self.rowcount = 0
	} else {
		self.rowcount = -1
	}

	if self.connection.autocommit == sqliteAUTOCOMMIT_LEGACY &&
		!self.connection.isolationLevelIsNone &&
		self.statement.isDML != 0 &&
		sqlite3.Xsqlite3_get_autocommit(tls, self.connection.db) != 0 {
		if sqliteBeginTransaction(ts, self.connection) < 0 {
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
		rc := sqliteStmtStep(ts, self.statement.st)
		if rc != sqlite3.SQLITE_DONE && rc != sqlite3.SQLITE_ROW {
			if PyErr_Occurred(ts) != nil {
				sqlitePrintOrClearCallbackError(ts, state)
			}
			sqliteSetErrorFromDB(ts, state, tls, self.connection.db)
			return retErr()
		}
		if sqliteBuildRowCastMap(ts, self) != 0 {
			_PyErr_FormatFromCause(ts, asType(state.OperationalError), "Error while building row_cast_map")
			return retErr()
		}
		save := PyEval_SaveThread(ts)
		numcols := int(sqlite3.Xsqlite3_column_count(tls, self.statement.st))
		PyEval_RestoreThread(save)
		if Is(self.description, Py_None) && numcols > 0 {
			descrT := PyTuple_New(numcols)
			self.description = descrT.value()
			for i := 0; i < numcols; i++ {
				colnamePtr := sqlite3.Xsqlite3_column_name(tls, self.statement.st, int32(i))
				if colnamePtr == 0 {
					PyErr_NoMemory(ts)
					return retErr()
				}
				columnName := sqliteBuildColumnName(ts, self, sqliteGoString(colnamePtr))
				if columnName.IsNULL() {
					return retErr()
				}
				descriptor := PyTuple_Pack(columnName, Py_None, Py_None, Py_None, Py_None, Py_None, Py_None)
				PyTuple_SET_ITEM(descrT, i, descriptor)
			}
		}
		if rc == sqlite3.SQLITE_DONE {
			if self.statement.isDML != 0 {
				self.rowcount += int64(sqlite3.Xsqlite3_changes(tls, self.connection.db))
			}
			if sqliteStatementReset(ts, self.statement) != sqlite3.SQLITE_OK {
				return resetFailure()
			}
		}
	}

	if !multiple {
		save := PyEval_SaveThread(ts)
		lastrowid := sqlite3.Xsqlite3_last_insert_rowid(tls, self.connection.db)
		PyEval_RestoreThread(save)
		self.lastrowid = MakeInt(lastrowid)
	}
	if self.statement != nil && sqlite3.Xsqlite3_stmt_busy(tls, self.statement.st) != 0 &&
		sqlite3.Xsqlite3_stmt_readonly(tls, self.statement.st) == 0 {
		if sqliteCursorBufferRows(ts, self) < 0 {
			return retErr()
		}
		if sqliteStatementReset(ts, self.statement) != sqlite3.SQLITE_OK {
			return resetFailure()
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
	db := self.connection.db
	sqlLen := len(script)
	maxLength := sqlite3.Xsqlite3_limit(tls, db, sqlite3.SQLITE_LIMIT_SQL_LENGTH, -1)
	if uint64(sqlLen) > uint64(uint32(maxLength)) {
		PyErr_SetString(ts, asType(self.connection.DataError), "query string is too large")
		return NULL
	}

	// Commit if needed
	if self.connection.autocommit == sqliteAUTOCOMMIT_LEGACY && sqlite3.Xsqlite3_get_autocommit(tls, db) == 0 {
		commit := sqliteCString(tls, "COMMIT")
		save := PyEval_SaveThread(ts)
		rc := sqlite3.Xsqlite3_exec(tls, db, commit, 0, 0, 0)
		PyEval_RestoreThread(save)
		libc.Xfree(tls, commit)
		if rc != sqlite3.SQLITE_OK {
			sqliteSetErrorFromDB(ts, self.connection.state, tls, db)
			return NULL
		}
	}

	// One copy of the script in C memory; each statement starts at the tail
	// of the one before, as in C.
	cscript := sqliteCString(tls, script)
	out := tls.Alloc(2 * sqlitePtrBytes)
	sql := cscript
	rc := int32(sqlite3.SQLITE_OK)
	for {
		save := PyEval_SaveThread(ts)
		rc = sqlite3.Xsqlite3_prepare_v2(tls, db, sql, int32(sqlLen+1), out, out+sqlitePtrSize)
		if rc == sqlite3.SQLITE_OK {
			stmt := sqliteLoadPtr(out)
			for {
				rc = sqlite3.Xsqlite3_step(tls, stmt)
				if rc != sqlite3.SQLITE_ROW {
					break
				}
			}
			rc = sqlite3.Xsqlite3_finalize(tls, stmt)
		}
		PyEval_RestoreThread(save)
		if rc != sqlite3.SQLITE_OK {
			break
		}
		tail := sqliteLoadPtr(out + sqlitePtrSize)
		if libc.AtomicLoadNUint8(tail, 0) == 0 {
			break
		}
		sqlLen -= int(tail - sql)
		sql = tail
	}
	tls.Free(2 * sqlitePtrBytes)
	libc.Xfree(tls, cscript)
	if rc != sqlite3.SQLITE_OK {
		sqliteSetErrorFromDB(ts, self.connection.state, tls, db)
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
	stmt := self.statement.st
	if stmt == 0 || sqlite3.Xsqlite3_data_count(sqliteThreadTLS(ts), stmt) == 0 {
		return NULL
	}
	self.locked = 1
	row := sqliteFetchOneRow(ts, self)
	self.locked = 0
	if row.IsNULL() {
		return NULL
	}
	rc := sqliteStmtStep(ts, stmt)
	tls := sqliteThreadTLS(ts)
	if rc == sqlite3.SQLITE_DONE {
		if self.statement.isDML != 0 {
			self.rowcount = int64(sqlite3.Xsqlite3_changes(tls, self.connection.db))
		}
		rc = sqliteStatementReset(ts, self.statement)
		sqliteReleaseStatement(self)
		if rc != sqlite3.SQLITE_OK {
			sqliteCursorCannotResetStmtError(ts, self, false)
			return NULL
		}
	} else if rc != sqlite3.SQLITE_ROW {
		rc = sqliteSetErrorFromDB(ts, self.connection.state, tls, self.connection.db)
		resetRc := sqliteStatementReset(ts, self.statement)
		sqliteReleaseStatement(self)
		if rc == sqlite3.SQLITE_OK && resetRc != sqlite3.SQLITE_OK {
			sqliteCursorCannotResetStmtError(ts, self, false)
		}
		return NULL
	}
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
		PyErr_SetString(ts, asType(state.ProgrammingError),
			"Base Cursor.__init__ not called.")
		return NULL
	}
	if !sqliteCheckThread(ts, self.connection) || !sqliteCheckConnection(ts, self.connection) {
		return NULL
	}
	if self.statement != nil {
		rc := sqliteStatementReset(ts, self.statement)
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
		TpBasicsize:      104,
		TpDoc:            "SQLite database cursor class.",
		TpIter:           PyObject_SelfIter,
		TpIternext:       sqliteCursorIternext,
		TpMethods:        sqliteCursorMethods,
		TpMembers:        sqliteCursorMembers,
		TpGetset:         sqliteCursorGetsets,
		TpInit:           sqliteCursorInit,
		TpNew:            PyType_GenericNew,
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
