//go:build !orochi_nosqlite

// The object types of Modules/_sqlite: PrepareProtocol and Row here,
// Connection, Cursor, Statement and Blob in their own files. See
// sqlite3module.go for the translation notes.

// The notice of Modules/_sqlite/row.c:
/* row.c - an enhanced tuple for database rows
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

// The notice of Modules/_sqlite/prepare_protocol.c:
/* prepare_protocol.c - the protocol for preparing values for SQLite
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
	"sync"
	"time"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

/* --- PrepareProtocol ------------------------------------------------------ */

type sqlitePrepareProtocol struct {
	Object
}

var sqlitePrepareProtocolType TypeObject

func sqlitePrepareProtocolInit(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	return 0
}

/* --- Statement ------------------------------------------------------------- */

// sqliteStatement is pysqlite_Statement. Its handle lives in a
// sqliteStmtState of its own, which the connection's set of statements and
// the statement's Go cleanup refer to without keeping the statement object
// alive.
type sqliteStatement struct {
	Object
	*sqliteStmtState
}

// sqliteStmtState is the SQLite side of a statement: its libc handle, which
// stmt_dealloc finalizes (here the Go cleanup of the statement object, or
// the closing of the connection, whichever comes first), and the cursor
// that uses it.
type sqliteStmtState struct {
	st    uintptr
	isDML int
	// ownerToken is the token of the cursor currently using the statement.
	// It is Python-level state, unlike sqlite3_stmt_busy: it stays set while
	// the owning cursor is inside sqlite3_step with the GIL detached, so a
	// second cursor cannot take the same cached statement in that window,
	// and closing the connection does not finalize it.
	ownerToken uint64
	// own says that the cursor that uses the statement is all that refers to it:
	// the statement was made because the cached one was in use.
	own bool
	// users counts the calls that use the statement while the GIL is released
	// (sqliteStmtUse), and closing says that the last of them finalizes it:
	// another thread, which closes the connection or runs the finalizers of
	// the program's objects, would free the statement, and even the mutex that
	// the call waits for.
	users   int
	closing bool
	set     *sqliteStmtSet
}

// sqliteStmtSet holds the statements of one database handle that are not
// finalized, so that closing the connection can finalize those no cursor
// uses: in CPython, Py_CLEAR(self->statement_cache) frees them, as nothing
// else refers to them. It holds the states, not the statement objects, so
// the objects are freed when the program drops them.
type sqliteStmtSet struct {
	mu sync.Mutex
	m  map[*sqliteStmtState]struct{}
	// shared is not 0 when another thread can use the connection (sqliteHoldShared):
	// with a check_same_thread that is false, and while a thread releases what was
	// collected (releaseLater), which can call the finalize of a window function.
	shared int
	// handlers is how many calls of the progress handler of the connection are in
	// progress (sqlite3guard.go). The GIL guards it.
	handlers int

	// later holds what was collected while another thread used the connection
	// (sqlite3later.go), and locks says that one of it can have a lock. listed says
	// that the set is in sqliteState.later, and retries that tryLater looks again,
	// after delay. waited is the time of the last wait that was in vain. The GIL
	// guards them.
	later                  []sqliteLater
	locks, listed, retries bool
	delay                  time.Duration
	waited                 time.Time
}

func (set *sqliteStmtSet) add(s *sqliteStmtState) {
	set.mu.Lock()
	if set.m == nil {
		set.m = make(map[*sqliteStmtState]struct{})
	}
	set.m[s] = struct{}{}
	set.mu.Unlock()
}

func (set *sqliteStmtSet) remove(s *sqliteStmtState) {
	set.mu.Lock()
	delete(set.m, s)
	set.mu.Unlock()
}

// finalize finalizes the statements of the set that no cursor uses, or all
// of them (used). A statement that a cursor uses may be one that another
// thread steps (see sqliteConnectionDropUsedStatements).
func (set *sqliteStmtSet) finalize(ts *ThreadState, used bool) {
	if set == nil {
		return
	}
	set.mu.Lock()
	var found []*sqliteStmtState
	for s := range set.m {
		if s.ownerToken == 0 || used {
			found = append(found, s)
		}
	}
	set.mu.Unlock()
	for _, s := range found {
		// Finalizing one releases the GIL: a cursor may take another
		// meanwhile.
		if s.ownerToken == 0 || used {
			sqliteStmtFinalize(ts, s)
		}
	}
}

var sqliteStatementType TypeObject

func sqliteStatementCreate(ts *ThreadState, connection *sqliteConnection, sql Value) *sqliteStatement {
	state := connection.state
	if !PyUnicode_Check(sql) {
		PyErr_SetString(ts, PyExc_TypeError, "operation parameter must be str")
		return nil
	}
	sqlC, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(sql))
	if !ok {
		return nil
	}
	tls := sqliteThreadTLS(ts)
	db := sqliteUseDB(connection)
	defer sqliteUnuseDB(ts, connection)
	held, ok := sqliteHold(ts, db)
	if !ok {
		return nil
	}
	maxLength := sqlite3.Xsqlite3_limit(tls, db, sqlite3.SQLITE_LIMIT_SQL_LENGTH, -1)
	held.letGo()
	if len(sqlC) > int(maxLength) {
		PyErr_SetString(ts, asType(connection.state.DataError), "query string is too large")
		return nil
	}
	if strings.IndexByte(sqlC, 0) >= 0 {
		PyErr_SetString(ts, asType(connection.state.ProgrammingError),
			"the query contains a null character")
		return nil
	}

	if !sqliteEnter(ts, connection) { // orochi: sqlite3guard.go
		return nil
	}
	if held, ok = sqliteHold(ts, db); !ok {
		sqliteLeave(connection)
		return nil
	}
	csql := sqliteCString(tls, sqlC)
	defer libc.Xfree(tls, csql)
	out := tls.Alloc(2 * sqlitePtrBytes)
	call := sqliteBlock(ts, db)
	save := PyEval_SaveThread(ts)
	rc := sqlitePrepare(ts, tls, db, csql, int32(len(sqlC)+1), out, out+sqlitePtrSize)
	stmt, tail := sqliteLoadPtr(out), sqliteLoadPtr(out+sqlitePtrSize)
	tailOff := len(sqlC)
	if tail != 0 && tail >= csql && tail-csql <= uintptr(len(sqlC)) {
		tailOff = int(tail - csql)
	}
	several, frc := false, int32(sqlite3.SQLITE_OK)
	if rc == sqlite3.SQLITE_OK && sqliteLStripSQL(sqlC[tailOff:]) != "" {
		several = true
		frc = sqlite3.Xsqlite3_finalize(tls, stmt)
	}
	call.end()
	held.letGo()
	PyEval_RestoreThread(save)
	sqliteLeave(connection)
	tls.Free(2 * sqlitePtrBytes)
	if rc != sqlite3.SQLITE_OK {
		sqliteSetErrorFromCall(ts, state, tls, db, rc)
		return nil
	}
	if several {
		PyErr_SetString(ts, asType(connection.state.ProgrammingError),
			"You can only execute one statement at a time.")
		if frc != sqlite3.SQLITE_OK {
			exc := PyErr_GetRaisedException(ts)
			PyErr_SetString(ts, asType(connection.state.InternalError), "cannot finalize statement")
			_PyErr_ChainExceptions1(ts, exc)
		}
		return nil
	}

	// Determine if the statement is a DML statement. SELECT is the only
	// exception. See #9924. (PyOS_strnicmp: ASCII case folding.)
	isDML := 0
	if p := sqliteLStripSQL(sqlC); sqliteHasPrefixFold(p, "insert") ||
		sqliteHasPrefixFold(p, "update") || sqliteHasPrefixFold(p, "delete") ||
		sqliteHasPrefixFold(p, "replace") {
		isDML = 1
	}

	v := PyType_GenericAlloc(ts, state.StatementType, 0)
	self := cast[sqliteStatement](v.O)
	self.sqliteStmtState = &sqliteStmtState{st: stmt, isDML: isDML, set: connection.stmts}
	connection.stmts.add(self.sqliteStmtState)
	sqliteOnCollect(ts, v, 0, state.aggregates, sqliteStmtCollected, self.sqliteStmtState)
	return self
}

// sqliteHasPrefixFold reports whether s begins with the lower-case ASCII
// word prefix, ignoring ASCII case (PyOS_strnicmp).
func sqliteHasPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

// sqliteLStripSQL strips leading whitespace and comments, as statement.c's
// lstrip_sql does. It returns "" when only whitespace and comments remain.
func sqliteLStripSQL(sql string) string {
	for i := 0; i < len(sql); i++ {
		switch sql[i] {
		case ' ', '\t', '\f', '\n', '\r':
		case '-':
			if i+1 < len(sql) && sql[i+1] == '-' {
				i += 2
				for i < len(sql) && sql[i] != '\n' {
					i++
				}
				if i >= len(sql) {
					return ""
				}
				i--
			} else {
				return sql[i:]
			}
		case '/':
			if i+1 < len(sql) && sql[i+1] == '*' {
				i += 2
				for i < len(sql) && (sql[i] != '*' || i+1 >= len(sql) || sql[i+1] != '/') {
					i++
				}
				if i >= len(sql) {
					return ""
				}
				i++
			} else {
				return sql[i:]
			}
		default:
			return sql[i:]
		}
	}
	return ""
}

// sqliteStatementReset is stmt_reset for a statement of a cursor. Its result is
// sqliteRefused, with an exception, when the wait for another thread ended
// (sqliteHold): the statement is not reset then.
func sqliteStatementReset(ts *ThreadState, self *sqliteStatement) int32 {
	s := self.sqliteStmtState
	if ts.cancel != nil && s.st != 0 && s.set.shared != 0 {
		return sqliteStatementResetHeld(ts, s)
	}
	return sqliteStmtReset(ts, s)
}

func sqliteStatementResetHeld(ts *ThreadState, s *sqliteStmtState) int32 {
	rc := int32(sqliteRefused)
	sqliteStmtUse(s)
	if held, ok := sqliteHoldStmt(ts, s); ok {
		rc = sqliteStmtResetHeld(ts, s, held)
	}
	sqliteStmtUnuse(ts, s)
	return rc
}

// sqliteStmtReset is stmt_reset.
func sqliteStmtReset(ts *ThreadState, s *sqliteStmtState) int32 {
	return sqliteStmtResetHeld(ts, s, nil)
}

// sqliteStmtResetHeld is sqliteStmtReset, and ends the hold.
func sqliteStmtResetHeld(ts *ThreadState, s *sqliteStmtState, held sqliteHeld) int32 {
	if s.st == 0 {
		held.letGo()
		return sqlite3.SQLITE_OK
	}
	tls := sqliteThreadTLS(ts)
	st := sqliteStmtUse(s)
	var call *sqliteCall
	if cancel_interrupts(ts) && sqlite3.Xsqlite3_stmt_busy(tls, st) != 0 {
		// orochi: the end of a statement that has changed the database
		// commits, which can wait for a lock.
		call = sqliteBlock(ts, sqlite3.Xsqlite3_db_handle(tls, st))
	}
	save := PyEval_SaveThread(ts)
	rc := sqlite3.Xsqlite3_reset(tls, st)
	call.end()
	held.letGo()
	PyEval_RestoreThread(save)
	sqliteStmtUnuse(ts, s)
	if sqliteOfLeftCall(ts, rc) {
		return sqlite3.SQLITE_OK
	}
	return rc
}

// sqliteStmtUse returns the handle of s for a call that releases the GIL while
// it uses the handle. sqliteStmtUnuse ends the use.
func sqliteStmtUse(s *sqliteStmtState) uintptr {
	s.users++
	return s.st
}

func sqliteStmtUnuse(ts *ThreadState, s *sqliteStmtState) {
	if !_PyThreadState_IsAttached(ts) {
		// orochi: the thread has ended without the GIL, perhaps in the middle of
		// the statement, which the end of the run finalizes (sqliteCloseEnded).
		return
	}
	s.users--
	if s.users == 0 && s.closing {
		sqliteStmtFinalize(ts, s)
	}
}

// sqliteStmtFinalize finalizes the handle of s, once. The last call that uses s
// does it, if there is one.
func sqliteStmtFinalize(ts *ThreadState, s *sqliteStmtState) {
	if s.st == 0 {
		return
	}
	var resetRc int32
	if cancel_interrupts(ts) && s.users == 0 && sqlite3.Xsqlite3_stmt_busy(sqliteThreadTLS(ts), s.st) != 0 {
		// orochi: what can wait is done before the statement is gone, which
		// can free the connection.
		s.closing = false
		resetRc = sqliteStmtReset(ts, s)
		if s.st == 0 {
			return // another thread finalized it meanwhile
		}
	}
	if s.users > 0 {
		s.closing = true
		return
	}
	st := s.st
	s.st = 0
	s.set.remove(s)
	tls := sqliteThreadTLS(ts)
	var rc int32
	if sqlite3.Xsqlite3_stmt_busy(tls, st) != 0 ||
		libc.AtomicLoadNUint8(sqlite3.Xsqlite3_db_handle(tls, st)+sqliteOpenState, 0) == sqliteStateZombie {
		save := PyEval_SaveThread(ts)
		rc = sqlite3.Xsqlite3_finalize(tls, st)
		PyEval_RestoreThread(save)
	} else {
		// orochi: this only frees memory. The wait for another thread that uses
		// the connection gives the GIL up (sqlite3mutex.go).
		rc = sqlite3.Xsqlite3_finalize(tls, st)
	}
	if (rc != sqlite3.SQLITE_OK || resetRc != sqlite3.SQLITE_OK) && !sqliteOfLeftCall(ts, rc) {
		state := sqlite_get_state(ts)
		PyErr_SetString(ts, asType(state.InternalError), "cannot finalize statement")
		PyErr_FormatUnraisable(ts, "Exception ignored in stmt_dealloc()")
	}
}

/* --- Row ------------------------------------------------------------------- */

type sqliteRow struct {
	Object
	data        Value
	description Value
}

var sqliteRowType TypeObject

func sqliteRowNew(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	state := sqlite_get_state(ts)
	if state == nil {
		return NULL
	}
	baseTp := state.RowType
	if (typ == baseTp || isFunc(typ.TpInit, baseTp.TpInit)) && !_PyArg_NoKeywords(ts, "Row", kwds) {
		return NULL
	}
	var cursor, data Value
	if !PyArg_UnpackTuple(ts, args, "Row", 2, 2, &cursor, &data) {
		return NULL
	}
	if !PyObject_TypeCheck(cursor, state.CursorType) {
		PyErr_Format(ts, PyExc_TypeError, "Row() argument 1 must be sqlite3.Cursor, not %.50s", typeNameOrNone(cursor))
		return NULL
	}
	if !PyTuple_Check(data) {
		PyErr_Format(ts, PyExc_TypeError, "Row() argument 2 must be tuple, not %.50s", typeNameOrNone(data))
		return NULL
	}
	// orochi: a cursor whose __init__ has not run has no description (C's
	// NULL, on which Py_NewRef crashes); raise what its methods raise.
	description := cast[sqliteCursor](cursor.O).description
	if description.IsNULL() {
		PyErr_SetString(ts, asType(state.ProgrammingError),
			"Base Cursor.__init__ not called.")
		return NULL
	}
	v := PyType_GenericAlloc(ts, typ, 0)
	row := cast[sqliteRow](v.O)
	row.data = data
	row.description = description
	return v
}

func sqliteRowItem(ts *ThreadState, op Value, idx int) Value {
	self := cast[sqliteRow](op.O)
	return PyTuple_GetItem(ts, self.data, idx)
}

func sqliteEqualIgnoreCase(ts *ThreadState, left, right Value) int {
	eq := PyObject_RichCompareBool(ts, left, right, Py_EQ)
	if eq != 0 {
		return eq
	}
	if !PyUnicode_Check(left) || !PyUnicode_Check(right) {
		return 0
	}
	l, r := asStr(left), asStr(right)
	if !PyUnicode_IS_ASCII(l) || !PyUnicode_IS_ASCII(r) {
		return 0
	}
	if PyUnicode_GET_LENGTH(l) != PyUnicode_GET_LENGTH(r) {
		return 0
	}
	ld, rd := PyUnicode_1BYTE_DATA(l), PyUnicode_1BYTE_DATA(r)
	for i := range ld {
		if Py_TOLOWER(ld[i]) != Py_TOLOWER(rd[i]) {
			return 0
		}
	}
	return 1
}

func sqliteRowSubscript(ts *ThreadState, op, idx Value) Value {
	self := cast[sqliteRow](op.O)
	if PyLong_Check(idx) {
		i := PyNumber_AsSsize_t(ts, idx, PyExc_IndexError)
		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if i < 0 {
			i += PyTuple_GET_SIZE(asTuple(self.data))
		}
		return PyTuple_GetItem(ts, self.data, i)
	}
	if PyUnicode_Check(idx) {
		if Is(self.description, Py_None) {
			PyErr_Format(ts, PyExc_IndexError, "No item with key %R", idx)
			return NULL
		}
		nitems := PyTuple_GET_SIZE(asTuple(self.description))
		for i := 0; i < nitems; i++ {
			descr := PyTuple_GET_ITEM(asTuple(self.description), i)
			name := PyTuple_GET_ITEM(asTuple(descr), 0)
			eq := sqliteEqualIgnoreCase(ts, idx, name)
			if eq < 0 {
				return NULL
			}
			if eq != 0 {
				return PyTuple_GetItem(ts, self.data, i)
			}
		}
		PyErr_SetString(ts, PyExc_IndexError, "No item with that key")
		return NULL
	}
	if PySlice_Check(idx) {
		return PyObject_GetItem(ts, self.data, idx)
	}
	PyErr_SetString(ts, PyExc_IndexError, "Index must be int or string")
	return NULL
}

func sqliteRowLength(ts *ThreadState, op Value) int {
	return PyTuple_GET_SIZE(asTuple(cast[sqliteRow](op.O).data))
}

func sqliteRowKeys(ts *ThreadState, self Value) Value {
	row := cast[sqliteRow](self.O)
	list := PyList_New(0).value()
	if Is(row.description, Py_None) {
		return list
	}
	nitems := PyTuple_GET_SIZE(asTuple(row.description))
	for i := 0; i < nitems; i++ {
		descr := PyTuple_GET_ITEM(asTuple(row.description), i)
		name := PyTuple_GET_ITEM(asTuple(descr), 0)
		if PyList_Append(ts, list, name) < 0 {
			return NULL
		}
	}
	return list
}

func sqliteRowIter(ts *ThreadState, op Value) Value {
	return PyObject_GetIter(ts, cast[sqliteRow](op.O).data)
}

func sqliteRowHash(ts *ThreadState, op Value) Py_hash_t {
	self := cast[sqliteRow](op.O)
	hash_description := PyObject_Hash(ts, self.description)
	if hash_description == -1 {
		return -1
	}
	hash_data := PyObject_Hash(ts, self.data)
	if hash_data == -1 {
		return -1
	}
	return hash_description ^ hash_data
}

func sqliteRowRichcompare(ts *ThreadState, op, other Value, opid int) Value {
	if opid != Py_EQ && opid != Py_NE {
		return Py_NotImplemented
	}
	self := cast[sqliteRow](op.O)
	state := sqlite_get_state(ts)
	if state == nil {
		return NULL
	}
	if PyObject_TypeCheck(other, state.RowType) {
		otherRow := cast[sqliteRow](other.O)
		eq := PyObject_RichCompareBool(ts, self.description, otherRow.description, Py_EQ)
		if eq < 0 {
			return NULL
		}
		if eq != 0 {
			return PyObject_RichCompare(ts, self.data, otherRow.data, opid)
		}
		return PyBool_FromLong(opid != Py_EQ)
	}
	return Py_NotImplemented
}

var sqliteRowMethods = []PyMethodDef{
	{MlName: "keys", MlMeth: methNoargs(sqliteRowKeys), MlFlags: METH_NOARGS, MlDoc: "keys($self, /)\n--\n\nReturns the keys of the row."},
}

var sqliteRow_slots = TypeSlots{
	PyMappingMethods: PyMappingMethods{
		MpLength:    sqliteRowLength,
		MpSubscript: sqliteRowSubscript,
	},
	PySequenceMethods: PySequenceMethods{
		SqLength: sqliteRowLength,
		SqItem:   sqliteRowItem,
	},
}

func init() {
	sqlitePrepareProtocolType = TypeObject{
		TpName:      "sqlite3.PrepareProtocol",
		specSlots:   true,
		TpBasicsize: 16,
		TpInit:      sqlitePrepareProtocolInit,
		TpDoc:       "PEP 246 style object adaption protocol type.",
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
		layout:      layoutOf[sqlitePrepareProtocol](0),
	}
	sqliteStatementType = TypeObject{
		TpName:      "sqlite3.Statement",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(pysqlite_Statement)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		layout: layoutOf[sqliteStatement](0),
	}
	sqliteRowType = TypeObject{
		TpName:        "sqlite3.Row",
		specSlots:     true,
		TpBasicsize:   32,
		TpHash:        sqliteRowHash,
		TpMethods:     sqliteRowMethods,
		TpRichcompare: sqliteRowRichcompare,
		TpIter:        sqliteRowIter,
		TpNew:         sqliteRowNew,
		TypeSlots:     &sqliteRow_slots,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[sqliteRow](0),
	}
}
