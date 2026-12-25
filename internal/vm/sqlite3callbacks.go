//go:build !orochi_nosqlite

// Callback contexts and SQLite-to-Python trampolines of
// Modules/_sqlite/connection.c. The scalar, aggregate, window, collation,
// authorizer, progress and trace callbacks are implemented here.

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
	"sync"
	"unsafe"
	"weak"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteCallbackContext is CPython's callback_context. Go memory
// management makes the reference count unnecessary. SQLite's user data is
// the number of the context in sqliteCallbacks. The context of a function,
// aggregate or collation is owned by SQLite in CPython: the table holds it
// until SQLite destroys the registration. The context of a connection's
// trace, progress or authorizer callback is owned by the connection
// (connection_traverse visits it): the table holds it weakly, and the
// connection's field keeps it, until free_callback_contexts or a new
// callback replaces it.
type sqliteCallbackContext struct {
	callable     Value
	state        *sqliteState
	registration uintptr
	// db is the handle of the connection.
	db uintptr
}

var sqliteCallbacks struct {
	sync.Mutex
	next  uintptr
	m     map[uintptr]*sqliteCallbackContext
	weakm map[uintptr]weak.Pointer[sqliteCallbackContext]
}

func sqliteNextCallbackID() uintptr {
	sqliteCallbacks.next++
	if sqliteCallbacks.next == 0 {
		sqliteCallbacks.next++
	}
	return sqliteCallbacks.next
}

func sqliteRegisterCallbackContext(callable Value, state *sqliteState, db uintptr) uintptr {
	ctx := &sqliteCallbackContext{callable: callable, state: state, db: db}
	sqliteCallbacks.Lock()
	if sqliteCallbacks.m == nil {
		sqliteCallbacks.m = make(map[uintptr]*sqliteCallbackContext)
	}
	id := sqliteNextCallbackID()
	ctx.registration = id
	sqliteCallbacks.m[id] = ctx
	sqliteCallbacks.Unlock()
	return id
}

func sqliteCallbackContextOf(id uintptr) *sqliteCallbackContext {
	sqliteCallbacks.Lock()
	ctx := sqliteCallbacks.m[id]
	if ctx == nil {
		ctx = sqliteCallbacks.weakm[id].Value()
	}
	sqliteCallbacks.Unlock()
	return ctx
}

func sqliteUnregisterCallbackContext(id uintptr) {
	sqliteCallbacks.Lock()
	delete(sqliteCallbacks.m, id)
	delete(sqliteCallbacks.weakm, id)
	sqliteCallbacks.Unlock()
}

// sqliteDestructorTrampoline is the xDestroy callback of functions and
// collations. It runs inside SQLite, perhaps with the Python thread
// detached; dropping the Go table entry is all it has to do.
func sqliteDestructorTrampoline(tls *libc.TLS, id uintptr) {
	sqliteUnregisterCallbackContext(id)
}

var sqliteDestructorPtr = sqliteCFuncPointer(sqliteDestructorTrampoline)

func sqliteUserDataCtx(tls *libc.TLS, context uintptr) *sqliteCallbackContext {
	return sqliteCallbackContextOf(sqlite3.Xsqlite3_user_data(tls, context))
}

func sqliteSetSQLiteError(tls *libc.TLS, context uintptr, msg string) {
	cs := sqliteCString(tls, msg)
	sqlite3.Xsqlite3_result_error(tls, context, cs, -1)
	libc.Xfree(tls, cs)
}

func sqlitePrintOrClearTraceback(ts *ThreadState, ctx *sqliteCallbackContext) {
	if ctx.state.enableCallbackTracebacks != 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored on sqlite3 callback %R", ctx.callable)
	} else {
		PyErr_Clear(ts)
	}
}

func sqliteBuildPyParams(ts *ThreadState, tls *libc.TLS, context uintptr, argc int32, argv uintptr) Value {
	argsT := PyTuple_New(int(argc))
	for i := int32(0); i < argc; i++ {
		cur := libc.AtomicLoadNUintptr(argv+uintptr(i)*unsafe.Sizeof(uintptr(0)), 0)
		var v Value
		switch sqlite3.Xsqlite3_value_type(tls, cur) {
		case sqlite3.SQLITE_INTEGER:
			v = MakeInt(sqlite3.Xsqlite3_value_int64(tls, cur))
		case sqlite3.SQLITE_FLOAT:
			v = MakeFloat(sqlite3.Xsqlite3_value_double(tls, cur))
		case sqlite3.SQLITE_TEXT:
			p := sqlite3.Xsqlite3_value_text(tls, cur)
			if p == 0 {
				db := sqlite3.Xsqlite3_context_db_handle(tls, context)
				if sqlite3.Xsqlite3_errcode(tls, db) == sqlite3.SQLITE_NOMEM {
					PyErr_NoMemory(ts)
					return NULL
				}
			}
			n := sqlite3.Xsqlite3_value_bytes(tls, cur)
			v = PyUnicode_DecodeUTF8(ts, sqliteGoStringN(p, n), cstring{})
		case sqlite3.SQLITE_BLOB:
			p := sqlite3.Xsqlite3_value_blob(tls, cur)
			if p == 0 {
				db := sqlite3.Xsqlite3_context_db_handle(tls, context)
				if sqlite3.Xsqlite3_errcode(tls, db) == sqlite3.SQLITE_NOMEM {
					PyErr_NoMemory(ts)
					return NULL
				}
			}
			n := sqlite3.Xsqlite3_value_bytes(tls, cur)
			v = PyBytes_FromStringAndSize(sqliteGoStringN(p, n))
		default:
			v = Py_None
		}
		if v.IsNULL() {
			return NULL
		}
		PyTuple_SET_ITEM(argsT, int(i), v)
	}
	return argsT.value()
}

/* --- results and aggregate instances -------------------------------------- */

func sqliteCopyToC(tls *libc.TLS, data string) uintptr {
	n := len(data)
	if n == 0 {
		n = 1
	}
	p := sqliteCmem(tls, n)
	if p == 0 {
		return 0
	}
	if len(data) != 0 {
		copy(libc.GoBytes(p, len(data)), data)
	}
	return p
}

// sqliteSetResult is CPython's _pysqlite_set_result. It returns 0, or -1
// with a Python exception set.
func sqliteSetResult(ts *ThreadState, tls *libc.TLS, context uintptr, pyval Value) int {
	switch {
	case Is(pyval, Py_None):
		sqlite3.Xsqlite3_result_null(tls, context)
	case PyLong_Check(pyval):
		value := sqliteLongAsInt64(ts, pyval)
		if value == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		sqlite3.Xsqlite3_result_int64(tls, context, value)
	case PyFloat_Check(pyval):
		value := PyFloat_AsDouble(ts, pyval)
		if value == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		sqlite3.Xsqlite3_result_double(tls, context, value)
	case PyUnicode_Check(pyval):
		str, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(pyval))
		if !ok {
			return -1
		}
		if len(str) > math.MaxInt32 {
			PyErr_SetString(ts, PyExc_OverflowError, "string is longer than INT_MAX bytes")
			return -1
		}
		p := sqliteCopyToC(tls, str)
		if p == 0 {
			PyErr_NoMemory(ts)
			return -1
		}
		sqlite3.Xsqlite3_result_text(tls, context, p, int32(len(str)), sqlite3.SQLITE_TRANSIENT)
		libc.Xfree(tls, p)
	case PyObject_CheckBuffer(pyval):
		var view Py_buffer
		if PyObject_GetBuffer(ts, pyval, &view, PyBUF_SIMPLE) != 0 {
			return -1
		}
		if view.Len > math.MaxInt32 {
			PyErr_SetString(ts, PyExc_OverflowError, "BLOB longer than INT_MAX bytes")
			PyBuffer_Release(ts, &view)
			return -1
		}
		p := sqliteCmem(tls, max(view.Len, 1))
		if p == 0 {
			PyBuffer_Release(ts, &view)
			PyErr_NoMemory(ts)
			return -1
		}
		if view.Len != 0 {
			copy(libc.GoBytes(p, view.Len), view.Buf)
		}
		sqlite3.Xsqlite3_result_blob(tls, context, p, int32(view.Len), sqlite3.SQLITE_TRANSIENT)
		libc.Xfree(tls, p)
		PyBuffer_Release(ts, &view)
	default:
		ctx := sqliteUserDataCtx(tls, context)
		if ctx != nil {
			PyErr_Format(ts, asType(ctx.state.ProgrammingError),
				"User-defined functions cannot return '%s' values to SQLite",
				Py_TYPE(pyval).TpName)
		} else {
			PyErr_SetString(ts, PyExc_SystemError, "sqlite callback context is gone")
		}
		return -1
	}
	return 0
}

func sqliteSetCallbackSQLiteError(ts *ThreadState, tls *libc.TLS, context uintptr, msg string) {
	if PyErr_ExceptionMatches(ts, PyExc_MemoryError) {
		sqlite3.Xsqlite3_result_error_nomem(tls, context)
	} else if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
		sqlite3.Xsqlite3_result_error_toobig(tls, context)
	} else {
		sqliteSetSQLiteError(tls, context, msg)
	}
	if ctx := sqliteUserDataCtx(tls, context); ctx != nil {
		if ctx.state.enableCallbackTracebacks != 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored on sqlite3 callback %R", ctx.callable)
		} else {
			PyErr_Clear(ts)
		}
	} else {
		PyErr_Clear(ts)
	}
}

// SQLite aggregate context memory cannot hold a Go pointer. It holds the
// numeric key of this table; the table keeps the aggregate object alive
// until SQLite calls the final callback, as CPython's PyObject* in that
// memory does.
var sqliteAggregates struct {
	sync.Mutex
	next uint64
	m    map[uint64]Value
}

func sqliteAggregatePut(v Value) uint64 {
	sqliteAggregates.Lock()
	if sqliteAggregates.m == nil {
		sqliteAggregates.m = make(map[uint64]Value)
	}
	sqliteAggregates.next++
	id := sqliteAggregates.next
	if id == 0 {
		sqliteAggregates.next++
		id = sqliteAggregates.next
	}
	sqliteAggregates.m[id] = v
	sqliteAggregates.Unlock()
	return id
}

func sqliteAggregateGet(id uint64) Value {
	sqliteAggregates.Lock()
	v := sqliteAggregates.m[id]
	sqliteAggregates.Unlock()
	return v
}

func sqliteAggregateDelete(id uint64) {
	sqliteAggregates.Lock()
	delete(sqliteAggregates.m, id)
	sqliteAggregates.Unlock()
}

func sqliteAggregateRead(mem uintptr) uint64 {
	return libc.AtomicLoadNUint64(mem, 0)
}

func sqliteAggregateWrite(mem uintptr, id uint64) {
	libc.AtomicStoreNUint64(mem, id, 0)
}

func sqliteAggregateInstance(ts *ThreadState, tls *libc.TLS, context uintptr, create bool) (uintptr, uint64, Value) {
	n := int32(0)
	if create {
		n = int32(unsafe.Sizeof(uint64(0)))
	}
	mem := sqlite3.Xsqlite3_aggregate_context(tls, context, n)
	if mem == 0 {
		return 0, 0, NULL
	}
	id := sqliteAggregateRead(mem)
	if id != 0 {
		return mem, id, sqliteAggregateGet(id)
	}
	return mem, 0, NULL
}

/* --- function, aggregate and window trampolines ---------------------------- */

func sqliteFuncTrampoline(tls *libc.TLS, context uintptr, argc int32, argv uintptr) {
	sqliteWithCallbackGIL(tls, sqlite3.Xsqlite3_context_db_handle(tls, context), func(ts *ThreadState) {
		ctx := sqliteUserDataCtx(tls, context)
		if ctx == nil {
			return
		}
		args := sqliteBuildPyParams(ts, tls, context, argc, argv)
		var retval Value
		if !args.IsNULL() {
			retval = PyObject_CallObject(ts, ctx.callable, args)
		}
		ok := false
		if !retval.IsNULL() {
			ok = sqliteSetResult(ts, tls, context, retval) == 0
		}
		if !ok {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_SystemError, "sqlite callback failed without an exception")
			}
			sqliteSetCallbackSQLiteError(ts, tls, context, "user-defined function raised exception")
		}
	})
}

func sqliteStepTrampoline(tls *libc.TLS, context uintptr, argc int32, params uintptr) {
	sqliteWithCallbackGIL(tls, sqlite3.Xsqlite3_context_db_handle(tls, context), func(ts *ThreadState) {
		ctx := sqliteUserDataCtx(tls, context)
		if ctx == nil {
			return
		}
		mem, id, instance := sqliteAggregateInstance(ts, tls, context, true)
		if mem == 0 {
			PyErr_NoMemory(ts)
			sqliteSetCallbackSQLiteError(ts, tls, context, "unable to allocate SQLite aggregate context")
			return
		}
		if id == 0 {
			instance = PyObject_CallNoArgs(ts, ctx.callable)
			if instance.IsNULL() {
				sqliteSetCallbackSQLiteError(ts, tls, context,
					"user-defined aggregate's '__init__' method raised error")
				return
			}
			id = sqliteAggregatePut(instance)
			sqliteAggregateWrite(mem, id)
		}
		if instance.IsNULL() {
			PyErr_SetString(ts, PyExc_SystemError, "sqlite aggregate instance is gone")
			sqliteSetCallbackSQLiteError(ts, tls, context,
				"user-defined aggregate's 'step' method raised error")
			return
		}
		stepmethod := PyObject_GetAttr(ts, instance, ctx.state.strStep)
		if stepmethod.IsNULL() {
			sqliteSetCallbackSQLiteError(ts, tls, context,
				"user-defined aggregate's 'step' method not defined")
			return
		}
		args := sqliteBuildPyParams(ts, tls, context, argc, params)
		if args.IsNULL() {
			// CPython jumps out without setting a SQLite error here: the
			// conversion exception itself is what the execute call raises.
			return
		}
		result := PyObject_CallObject(ts, stepmethod, args)
		if result.IsNULL() {
			sqliteSetCallbackSQLiteError(ts, tls, context,
				"user-defined aggregate's 'step' method raised error")
		}
	})
}

func sqliteFinalTrampoline(tls *libc.TLS, context uintptr) {
	if !sqliteWithCallbackGIL(tls, sqlite3.Xsqlite3_context_db_handle(tls, context), func(ts *ThreadState) {
		mem, id, instance := sqliteAggregateInstance(ts, tls, context, false)
		if mem == 0 || id == 0 || instance.IsNULL() {
			// No rows matched, or initialization failed before an instance
			// was made: the aggregate result is NULL.
			return
		}
		ctx := sqliteUserDataCtx(tls, context)
		if ctx == nil {
			return
		}
		exc := PyErr_GetRaisedException(ts)
		result := PyObject_CallMethodNoArgs(ts, instance, ctx.state.strFinalize)
		sqliteAggregateDelete(id)
		ok := false
		if !result.IsNULL() {
			ok = sqliteSetResult(ts, tls, context, result) == 0
		}
		if !ok {
			attrErr := PyErr_ExceptionMatches(ts, PyExc_AttributeError)
			_PyErr_ChainExceptions1(ts, exc)
			if attrErr {
				sqliteSetCallbackSQLiteError(ts, tls, context,
					"user-defined aggregate's 'finalize' method not defined")
			} else {
				sqliteSetCallbackSQLiteError(ts, tls, context,
					"user-defined aggregate's 'finalize' method raised error")
			}
		} else {
			PyErr_SetRaisedException(ts, exc)
		}
	}) {
		// The table does not keep the instance, which nobody finalizes.
		if mem := sqlite3.Xsqlite3_aggregate_context(tls, context, 0); mem != 0 {
			sqliteAggregateDelete(sqliteAggregateRead(mem))
		}
	}
}

func sqliteInverseTrampoline(tls *libc.TLS, context uintptr, argc int32, params uintptr) {
	sqliteWithCallbackGIL(tls, sqlite3.Xsqlite3_context_db_handle(tls, context), func(ts *ThreadState) {
		ctx := sqliteUserDataCtx(tls, context)
		if ctx == nil {
			return
		}
		_, id, instance := sqliteAggregateInstance(ts, tls, context, true)
		if id == 0 || instance.IsNULL() {
			return
		}
		method := PyObject_GetAttr(ts, instance, ctx.state.strInverse)
		if method.IsNULL() {
			sqliteSetCallbackSQLiteError(ts, tls, context,
				"user-defined aggregate's 'inverse' method not defined")
			return
		}
		args := sqliteBuildPyParams(ts, tls, context, argc, params)
		if args.IsNULL() {
			sqliteSetCallbackSQLiteError(ts, tls, context,
				"unable to build arguments for user-defined aggregate's 'inverse' method")
			return
		}
		result := PyObject_CallObject(ts, method, args)
		if result.IsNULL() {
			sqliteSetCallbackSQLiteError(ts, tls, context,
				"user-defined aggregate's 'inverse' method raised error")
		}
	})
}

func sqliteValueTrampoline(tls *libc.TLS, context uintptr) {
	sqliteWithCallbackGIL(tls, sqlite3.Xsqlite3_context_db_handle(tls, context), func(ts *ThreadState) {
		ctx := sqliteUserDataCtx(tls, context)
		if ctx == nil {
			return
		}
		_, id, instance := sqliteAggregateInstance(ts, tls, context, true)
		if id == 0 || instance.IsNULL() {
			return
		}
		result := PyObject_CallMethodNoArgs(ts, instance, ctx.state.strValue)
		if result.IsNULL() {
			attrErr := PyErr_ExceptionMatches(ts, PyExc_AttributeError)
			if attrErr {
				sqliteSetCallbackSQLiteError(ts, tls, context,
					"user-defined aggregate's 'value' method not defined")
			} else {
				sqliteSetCallbackSQLiteError(ts, tls, context,
					"user-defined aggregate's 'value' method raised error")
			}
			return
		}
		if sqliteSetResult(ts, tls, context, result) < 0 {
			sqliteSetCallbackSQLiteError(ts, tls, context,
				"unable to set result from user-defined aggregate's 'value' method")
		}
	})
}

var (
	sqliteFuncPtr    = sqliteCFuncPointer(sqliteFuncTrampoline)
	sqliteStepPtr    = sqliteCFuncPointer(sqliteStepTrampoline)
	sqliteFinalPtr   = sqliteCFuncPointer(sqliteFinalTrampoline)
	sqliteInversePtr = sqliteCFuncPointer(sqliteInverseTrampoline)
	sqliteValuePtr   = sqliteCFuncPointer(sqliteValueTrampoline)
)

/* --- collation, authorizer, progress and trace ----------------------------- */

func sqliteCollationTrampoline(tls *libc.TLS, context uintptr, len1 int32, data1 uintptr, len2 int32, data2 uintptr) int32 {
	result := int32(0)
	ctx := sqliteCallbackContextOf(context)
	if ctx == nil {
		return result
	}
	sqliteWithCallbackGIL(tls, ctx.db, func(ts *ThreadState) {
		if PyErr_Occurred(ts) != nil {
			return
		}
		string1 := PyUnicode_DecodeUTF8(ts, sqliteGoStringN(data1, len1), cstring{})
		if string1.IsNULL() {
			return
		}
		string2 := PyUnicode_DecodeUTF8(ts, sqliteGoStringN(data2, len2), cstring{})
		if string2.IsNULL() {
			return
		}
		retval := PyObject_Vectorcall(ts, ctx.callable, []Value{string1, string2}, nil)
		if retval.IsNULL() {
			return
		}
		intval := retval
		if !PyLong_Check(intval) {
			intval = _PyNumber_Index(ts, intval)
			if intval.IsNULL() {
				// CPython clears conversion errors here; a bad collation
				// result is equality as far as SQLite is concerned.
				PyErr_Clear(ts)
				return
			}
		}
		longval, overflow := PyLong_AsLongAndOverflow(intval)
		if overflow != 0 {
			result = int32(overflow)
		} else if longval > 0 {
			result = 1
		} else if longval < 0 {
			result = -1
		}
	})
	return result
}

// sqliteAuthorizerString converts an argument of authorizer_callback as
// Py_BuildValue's "s" does: NULL is None, and the text is decoded strictly.
func sqliteAuthorizerString(ts *ThreadState, p uintptr) Value {
	if p == 0 {
		return Py_None
	}
	return PyUnicode_DecodeUTF8(ts, sqliteGoString(p), cstring{})
}

func sqliteAuthorizerTrampoline(tls *libc.TLS, context uintptr, action int32, arg1, arg2, dbname, source uintptr) int32 {
	ctx := sqliteCallbackContextOf(context)
	if ctx == nil {
		return sqlite3.SQLITE_DENY
	}
	return sqliteAuthorizerCall(tls, ctx, action, arg1, arg2, dbname, source)
}

// sqliteAuthorizerCall calls the authorizer of ctx (authorizer_callback).
func sqliteAuthorizerCall(tls *libc.TLS, ctx *sqliteCallbackContext, action int32, arg1, arg2, dbname, source uintptr) int32 {
	rc := int32(sqlite3.SQLITE_DENY)
	sqliteWithCallbackGIL(tls, ctx.db, func(ts *ThreadState) {
		// PyObject_CallFunction(callable, "issss", ...): a string that is
		// not UTF-8 fails the call.
		var strs [4]Value
		for i, p := range [4]uintptr{arg1, arg2, dbname, source} {
			if strs[i] = sqliteAuthorizerString(ts, p); strs[i].IsNULL() {
				sqlitePrintOrClearTraceback(ts, ctx)
				rc = int32(sqlite3.SQLITE_DENY)
				return
			}
		}
		args := PyTuple_Pack(MakeInt(int64(action)), strs[0], strs[1], strs[2], strs[3])
		ret := PyObject_CallObject(ts, ctx.callable, args)
		if ret.IsNULL() {
			sqlitePrintOrClearTraceback(ts, ctx)
			rc = int32(sqlite3.SQLITE_DENY)
			return
		}
		if PyLong_Check(ret) {
			rc = int32(PyLong_AsInt(ts, ret))
			if rc == -1 && PyErr_Occurred(ts) != nil {
				sqlitePrintOrClearTraceback(ts, ctx)
				rc = int32(sqlite3.SQLITE_DENY)
			}
			if rc == sqlite3.SQLITE_IGNORE && action == sqlite3.SQLITE_ATTACH && sqliteVacuums(ctx.db) {
				// orochi: VACUUM does not check that its ATTACH was ignored,
				// and takes what follows the list of databases for one.
				rc = int32(sqlite3.SQLITE_DENY)
			}
		} else {
			rc = int32(sqlite3.SQLITE_DENY)
		}
	})
	return rc
}

func sqliteProgressTrampoline(tls *libc.TLS, context uintptr) int32 {
	rc := int32(0)
	ctx := sqliteCallbackContextOf(context)
	if ctx == nil {
		return rc
	}
	sqliteWithCallbackGIL(tls, ctx.db, func(ts *ThreadState) {
		ret := PyObject_CallNoArgs(ts, ctx.callable)
		if ret.IsNULL() {
			rc = -1
		} else {
			rc = int32(PyObject_IsTrue(ts, ret))
		}
		if rc < 0 {
			sqlitePrintOrClearTraceback(ts, ctx)
		}
	})
	return rc
}

func sqliteTraceTrampoline(tls *libc.TLS, typ uint32, context uintptr, stmt, sql uintptr) int32 {
	if typ != uint32(sqlite3.SQLITE_TRACE_STMT) {
		return 0
	}
	ctx := sqliteCallbackContextOf(context)
	if ctx == nil {
		return 0
	}
	sqliteWithCallbackGIL(tls, ctx.db, func(ts *ThreadState) {
		var pyStatement Value
		expanded := sqlite3.Xsqlite3_expanded_sql(tls, stmt)
		if expanded == 0 {
			db := sqlite3.Xsqlite3_db_handle(tls, stmt)
			if sqlite3.Xsqlite3_errcode(tls, db) == sqlite3.SQLITE_NOMEM {
				PyErr_NoMemory(ts)
				return
			}
			PyErr_SetString(ts, asType(ctx.state.DataError),
				"Expanded SQL string exceeds the maximum string length")
			sqlitePrintOrClearTraceback(ts, ctx)
			pyStatement = PyUnicode_DecodeUTF8(ts, sqliteGoString(sql), cstring{})
		} else {
			pyStatement = PyUnicode_DecodeUTF8(ts, sqliteGoString(expanded), cstring{})
			sqlite3.Xsqlite3_free(tls, expanded)
		}
		if !pyStatement.IsNULL() {
			PyObject_CallOneArg(ts, ctx.callable, pyStatement)
		}
		if PyErr_Occurred(ts) != nil {
			sqlitePrintOrClearTraceback(ts, ctx)
		}
	})
	return 0
}

var (
	sqliteCollationPtr  = sqliteCFuncPointer(sqliteCollationTrampoline)
	sqliteAuthorizerPtr = sqliteCFuncPointer(sqliteAuthorizerTrampoline)
	sqliteProgressPtr   = sqliteCFuncPointer(sqliteProgressTrampoline)
	sqliteTracePtr      = sqliteCFuncPointer(sqliteTraceTrampoline)
)

/* --- connection registration methods --------------------------------------- */

func sqliteCheckNumParams(ts *ThreadState, self *sqliteConnection, db uintptr, n int, name string) bool {
	limit := int(sqlite3.Xsqlite3_limit(sqliteThreadTLS(ts), db,
		sqlite3.SQLITE_LIMIT_FUNCTION_ARG, -1))
	if n < -1 || n > limit {
		PyErr_Format(ts, asType(self.ProgrammingError),
			"'%s' must be between -1 and %d, not %d", name, limit, n)
		return false
	}
	return true
}

// sqliteUTF8Name converts the name argument of fname as clinic's str
// converter does: displayname is how clinic names the argument ("argument
// 1" for a positional-only one, "argument 'name'" otherwise).
func sqliteUTF8Name(ts *ThreadState, fname string, v Value, displayname ...string) (string, bool) {
	if !PyUnicode_Check(v) {
		dn := "argument 'name'"
		if len(displayname) > 0 {
			dn = displayname[0]
		}
		_PyArg_BadArgument(ts, fname, dn, "str", v)
		return "", false
	}
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(v))
	if !ok {
		return "", false
	}
	if strings.IndexByte(s, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return "", false
	}
	return s, true
}

func sqliteCreateFunctionImpl(ts *ThreadState, self *sqliteConnection, name string, narg int, fn Value, deterministic bool) Value {
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	if !sqliteCheckNumParams(ts, self, db, narg, "narg") {
		return NULL
	}
	flags := int32(sqlite3.SQLITE_UTF8)
	if deterministic {
		flags |= sqlite3.SQLITE_DETERMINISTIC
	}
	if !sqliteSettleConnection(ts, self) { // orochi: sqlite3dropped.go
		return NULL
	}
	if sqliteUsesFunctions(ts, db) { // orochi: sqlite3guard.go
		PyErr_SetString(ts, asType(self.OperationalError), "Error creating function")
		return NULL
	}
	id := sqliteRegisterCallbackContext(fn, self.state, db)
	tls := sqliteThreadTLS(ts)
	zname := sqliteCString(tls, name)
	rc := sqlite3.Xsqlite3_create_function_v2(tls, db, zname, int32(narg), flags,
		id, sqliteFuncPtr, 0, 0, sqliteDestructorPtr)
	libc.Xfree(tls, zname)
	if rc != sqlite3.SQLITE_OK {
		sqliteUnregisterCallbackContext(id)
		PyErr_SetString(ts, asType(self.OperationalError), "Error creating function")
		return NULL
	}
	return Py_None
}

func sqliteConnectionCreateFunction(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var buf [4]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteCreateFunctionParser, 3, 3, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	if nargs < 3 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"Passing keyword arguments 'name', 'narg' and 'func' to "+
				"_sqlite3.Connection.create_function() is deprecated. Parameters "+
				"'name', 'narg' and 'func' will become positional-only in Python "+
				"3.15.", 1) != 0 {
			return NULL
		}
	}
	name, ok := sqliteUTF8Name(ts, "create_function", unpacked[0])
	if !ok {
		return NULL
	}
	narg := PyLong_AsInt(ts, unpacked[1])
	if narg == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	deterministic := false
	if len(unpacked) > 3 && !unpacked[3].IsNULL() {
		b := PyObject_IsTrue(ts, unpacked[3])
		if b < 0 {
			return NULL
		}
		deterministic = b != 0
	}
	return sqliteCreateFunctionImpl(ts, sqliteConnectionCAST(selfV), name, narg, unpacked[2], deterministic)
}

var sqliteCreateFunctionParser = _PyArg_Parser{keywords: []string{"name", "narg", "func", "deterministic"}, fname: "create_function"}

func sqliteConnectionCreateAggregate(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var buf [3]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteCreateAggregateParser, 3, 3, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	if nargs < 3 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"Passing keyword arguments 'name', 'n_arg' and 'aggregate_class' "+
				"to _sqlite3.Connection.create_aggregate() is deprecated. "+
				"Parameters 'name', 'n_arg' and 'aggregate_class' will become "+
				"positional-only in Python 3.15.", 1) != 0 {
			return NULL
		}
	}
	self := sqliteConnectionCAST(selfV)
	name, ok := sqliteUTF8Name(ts, "create_aggregate", unpacked[0])
	if !ok {
		return NULL
	}
	narg := PyLong_AsInt(ts, unpacked[1])
	if narg == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	if !sqliteCheckNumParams(ts, self, db, narg, "n_arg") {
		return NULL
	}
	if !sqliteSettleConnection(ts, self) { // orochi: sqlite3dropped.go
		return NULL
	}
	if sqliteUsesFunctions(ts, db) { // orochi: sqlite3guard.go
		PyErr_SetString(ts, asType(self.OperationalError), "Error creating aggregate")
		return NULL
	}
	self.state.aggregates.Store(true) // orochi: sqliteOnCollect
	id := sqliteRegisterCallbackContext(unpacked[2], self.state, db)
	tls := sqliteThreadTLS(ts)
	zname := sqliteCString(tls, name)
	rc := sqlite3.Xsqlite3_create_function_v2(tls, db, zname, int32(narg), sqlite3.SQLITE_UTF8,
		id, 0, sqliteStepPtr, sqliteFinalPtr, sqliteDestructorPtr)
	libc.Xfree(tls, zname)
	if rc != sqlite3.SQLITE_OK {
		sqliteUnregisterCallbackContext(id)
		PyErr_SetString(ts, asType(self.OperationalError), "Error creating aggregate")
		return NULL
	}
	return Py_None
}

var sqliteCreateAggregateParser = _PyArg_Parser{keywords: []string{"name", "n_arg", "aggregate_class"}, fname: "create_aggregate"}

func sqliteConnectionCreateWindowFunction(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var buf [3]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteCreateWindowFunctionParser, 3, 3, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	self := sqliteConnectionCAST(selfV)
	name, ok := sqliteUTF8Name(ts, "create_window_function", unpacked[0], "argument 1")
	if !ok {
		return NULL
	}
	numParams := PyLong_AsInt(ts, unpacked[1])
	if numParams == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	if !sqliteCheckNumParams(ts, self, db, numParams, "num_params") {
		return NULL
	}
	if !sqliteSettleConnection(ts, self) { // orochi: sqlite3dropped.go
		return NULL
	}
	tls := sqliteThreadTLS(ts)
	if sqliteUsesFunctions(ts, db) { // orochi: sqlite3guard.go
		sqliteSetErrorFromCode(ts, self.state, tls, sqlite3.SQLITE_BUSY)
		return NULL
	}
	zname := sqliteCString(tls, name)
	var rc int32
	if Is(unpacked[2], Py_None) {
		rc = sqlite3.Xsqlite3_create_window_function(tls, db, zname, int32(numParams), sqlite3.SQLITE_UTF8,
			0, 0, 0, 0, 0, 0)
	} else {
		self.state.aggregates.Store(true) // orochi: sqliteOnCollect
		id := sqliteRegisterCallbackContext(unpacked[2], self.state, db)
		rc = sqlite3.Xsqlite3_create_window_function(tls, db, zname, int32(numParams), sqlite3.SQLITE_UTF8,
			id, sqliteStepPtr, sqliteFinalPtr, sqliteValuePtr, sqliteInversePtr, sqliteDestructorPtr)
		if rc != sqlite3.SQLITE_OK {
			sqliteUnregisterCallbackContext(id)
		}
	}
	libc.Xfree(tls, zname)
	if rc != sqlite3.SQLITE_OK {
		sqliteSetErrorFromCode(ts, self.state, tls, rc)
		return NULL
	}
	return Py_None
}

func sqliteConnectionCreateCollation(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var buf [2]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteCreateCollationParser, 2, 2, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	name, ok := sqliteUTF8Name(ts, "create_collation", unpacked[0], "argument 1")
	if !ok {
		return NULL
	}
	self := sqliteConnectionCAST(selfV)
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	callable := unpacked[1]
	if !sqliteSettleConnection(ts, self) { // orochi: sqlite3dropped.go
		return NULL
	}
	tls := sqliteThreadTLS(ts)
	zname := sqliteCString(tls, name)
	var rc int32
	id := uintptr(0)
	if Is(callable, Py_None) {
		rc = sqlite3.Xsqlite3_create_collation_v2(tls, db, zname, sqlite3.SQLITE_UTF8, 0, 0, 0)
	} else {
		if !PyCallable_Check(callable) {
			libc.Xfree(tls, zname)
			PyErr_SetString(ts, PyExc_TypeError, "parameter must be callable")
			return NULL
		}
		id = sqliteRegisterCallbackContext(callable, self.state, db)
		rc = sqlite3.Xsqlite3_create_collation_v2(tls, db, zname, sqlite3.SQLITE_UTF8,
			id, sqliteCollationPtr, sqliteDestructorPtr)
	}
	libc.Xfree(tls, zname)
	if rc != sqlite3.SQLITE_OK {
		if id != 0 {
			sqliteUnregisterCallbackContext(id)
		}
		sqliteSetErrorFromCall(ts, self.state, tls, db, rc)
		return NULL
	}
	return Py_None
}

func sqliteReplaceConnectionCallback(slot **sqliteCallbackContext, ctx *sqliteCallbackContext) {
	old := *slot
	*slot = ctx
	if old != nil {
		sqliteUnregisterCallbackContext(old.registration)
	}
}

// sqliteNewConnectionCallback makes the context of a connection's trace,
// progress or authorizer callback, which the connection holds. db is the
// connection's handle.
func sqliteNewConnectionCallback(callable Value, state *sqliteState, db uintptr) *sqliteCallbackContext {
	ctx := &sqliteCallbackContext{callable: callable, state: state, db: db}
	sqliteCallbacks.Lock()
	if sqliteCallbacks.weakm == nil {
		sqliteCallbacks.weakm = make(map[uintptr]weak.Pointer[sqliteCallbackContext])
	}
	ctx.registration = sqliteNextCallbackID()
	sqliteCallbacks.weakm[ctx.registration] = weak.Make(ctx)
	sqliteCallbacks.Unlock()
	return ctx
}

func sqliteConnectionSetAuthorizer(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteSetAuthorizerParser, 1, 1, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	if nargs < 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"Passing keyword argument 'authorizer_callback' to "+
				"_sqlite3.Connection.set_authorizer() is deprecated. Parameter "+
				"'authorizer_callback' will become positional-only in Python "+
				"3.15.", 1) != 0 {
			return NULL
		}
	}
	self := sqliteConnectionCAST(selfV)
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	callable := unpacked[0]
	if a := self.sandboxAuth; a != nil {
		// orochi: the sandbox's authorizer stays, and calls this one after
		// its own checks (sqlite3sandbox.go).
		var ctx *sqliteCallbackContext
		if !Is(callable, Py_None) {
			ctx = sqliteNewConnectionCallback(callable, self.state, db)
		}
		a.user.Store(ctx)
		sqliteReplaceConnectionCallback(&self.authorizerCtx, ctx)
		return Py_None
	}
	tls := sqliteThreadTLS(ts)
	var rc int32
	if Is(callable, Py_None) {
		rc = sqlite3.Xsqlite3_set_authorizer(tls, db, 0, 0)
		sqliteReplaceConnectionCallback(&self.authorizerCtx, nil)
	} else {
		ctx := sqliteNewConnectionCallback(callable, self.state, db)
		rc = sqlite3.Xsqlite3_set_authorizer(tls, db, sqliteAuthorizerPtr, ctx.registration)
		sqliteReplaceConnectionCallback(&self.authorizerCtx, ctx)
	}
	if rc != sqlite3.SQLITE_OK {
		PyErr_SetString(ts, asType(self.OperationalError), "Error setting authorizer callback")
		sqliteReplaceConnectionCallback(&self.authorizerCtx, nil)
		return NULL
	}
	return Py_None
}

func sqliteConnectionSetProgressHandler(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var buf [2]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteSetProgressHandlerParser, 2, 2, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	if nargs < 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"Passing keyword argument 'progress_handler' to "+
				"_sqlite3.Connection.set_progress_handler() is deprecated. "+
				"Parameter 'progress_handler' will become positional-only in "+
				"Python 3.15.", 1) != 0 {
			return NULL
		}
	}
	n := PyLong_AsInt(ts, unpacked[1])
	if n == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	self := sqliteConnectionCAST(selfV)
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	callable := unpacked[0]
	tls := sqliteThreadTLS(ts)
	if Is(callable, Py_None) {
		sqlite3.Xsqlite3_progress_handler(tls, db, 0, 0, 0)
		sqliteReplaceConnectionCallback(&self.progressCtx, nil)
	} else {
		ctx := sqliteNewConnectionCallback(callable, self.state, db)
		sqlite3.Xsqlite3_progress_handler(tls, db, int32(n), sqliteProgressPtr, ctx.registration)
		sqliteReplaceConnectionCallback(&self.progressCtx, ctx)
	}
	return Py_None
}

func sqliteConnectionSetTraceCallback(ts *ThreadState, selfV Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteSetTraceCallbackParser, 1, 1, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	if nargs < 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"Passing keyword argument 'trace_callback' to "+
				"_sqlite3.Connection.set_trace_callback() is deprecated. Parameter "+
				"'trace_callback' will become positional-only in Python"+
				" 3.15.", 1) != 0 {
			return NULL
		}
	}
	self := sqliteConnectionCAST(selfV)
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) {
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	callable := unpacked[0]
	tls := sqliteThreadTLS(ts)
	if Is(callable, Py_None) {
		sqlite3.Xsqlite3_trace_v2(tls, db, uint32(sqlite3.SQLITE_TRACE_STMT), 0, 0)
		sqliteReplaceConnectionCallback(&self.traceCtx, nil)
	} else {
		ctx := sqliteNewConnectionCallback(callable, self.state, db)
		sqlite3.Xsqlite3_trace_v2(tls, db, uint32(sqlite3.SQLITE_TRACE_STMT), sqliteTracePtr, ctx.registration)
		sqliteReplaceConnectionCallback(&self.traceCtx, ctx)
	}
	return Py_None
}

var (
	sqliteSetAuthorizerParser      = _PyArg_Parser{keywords: []string{"authorizer_callback"}, fname: "set_authorizer"}
	sqliteSetProgressHandlerParser = _PyArg_Parser{keywords: []string{"progress_handler", "n"}, fname: "set_progress_handler"}
	sqliteSetTraceCallbackParser   = _PyArg_Parser{keywords: []string{"trace_callback"}, fname: "set_trace_callback"}
)

var (
	sqliteCreateWindowFunctionParser = _PyArg_Parser{keywords: []string{"", "", ""}, fname: "create_window_function"}
	sqliteCreateCollationParser      = _PyArg_Parser{keywords: []string{"", ""}, fname: "create_collation"}
)
