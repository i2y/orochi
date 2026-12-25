//go:build !orochi_nosqlite

// Translates Modules/_sqlite/module.c, microprotocols.c, prepare_protocol.c,
// util.c and the generated argument parsing of Modules/_sqlite/clinic/module.c.h
// of CPython 3.15.3: the built-in module _sqlite3, over the C API of
// modernc.org/sqlite/lib (a Go translation of SQLite 3.54.1).
//
// orochi: how this differs from CPython:
//   - SQLite is modernc.org/sqlite/lib rather than the native library. The
//     module never goes through database/sql or the package's driver: it
//     calls sqlite3_* through lib.Xsqlite3_* with modernc.org/libc TLS and
//     memory. Loading native extensions is impossible, as with a CPython
//     built with SQLITE_OMIT_LOAD_EXTENSION.
//   - The types (sqlite3.Connection, sqlite3.Cursor, sqlite3.Row,
//     sqlite3.Blob and sqlite3.PrepareProtocol) are static types shared by
//     all interpreters, as zlib's are (zlibmodule.go). CPython makes
//     them heap types per module object with PyType_FromModuleAndSpec. They
//     stand for those heap types (see specSlots of TypeObject): Python code
//     sees the __flags__ and the __module__ of heap types, but every _sqlite3
//     module object of every interpreter has the same types.
//     sqlite3.Statement is not in the module namespace, as in CPython.
//   - The module state is one per interpreter, made by sqlite_get_state
//     (see zlibmodule.go for the pattern), so a second _sqlite3 module
//     object of an interpreter shares the first one's exception types and
//     adapter/converter registries.
//   - Deallocation (finalize.go). A Connection has CPython's tp_finalize
//     (connection_finalize: a ResourceWarning for an unclosed database,
//     then connection_close), run when Go finds it unreachable or at exit.
//     A statement, cursor or Blob has no finalizer; what its tp_dealloc
//     releases (stmt_dealloc finalizes the statement, cursor_clear resets
//     the statement that the cursor still reads, blob_dealloc closes the
//     handle) is released by a Go cleanup that queues the release on the
//     interpreter's finalizer queue (sqliteOnCollect). The cleanups hold
//     cells (sqliteStmtState, sqliteCursorRelease, sqliteBlobHandle), not
//     the objects. close() and a second __init__ finalize the statements
//     that no cursor is using, as dropping the cache frees them in CPython;
//     the rest are finalized when their cursors drop them.
//   - CPython's statement cache wraps the connection itself
//     (lru_cache(maxsize)(connection)), a reference cycle that its collector
//     frees. Go never frees a cycle that contains an object with a
//     finalizer, so here the cache wraps a function that calls the
//     connection through a weak pointer (sqliteConnectionCaller). A
//     connection in a cycle of the program's own (a trace callback that
//     refers to it) is finalized at exit, like any object with a finalizer
//     in a cycle.
//   - A statement that leaves the cache while no cursor uses it is
//     finalized at the next Go collection rather than at once, so a program
//     that runs many distinct SQL strings holds more SQLite memory between
//     collections.
//   - libc memory that SQLite writes through an out-parameter (the
//     sqlite3** of sqlite3_open_v2, the sqlite3_stmt** and tail of
//     sqlite3_prepare_v2, ...) is allocated on the libc TLS stack
//     (tls.Alloc), never taken from a Go variable: a goroutine's stack moves
//     when it grows, which would leave SQLite writing to a stale address.
//   - libc TLS is per Python thread, not per connection: sqlite3's
//     serialized connection mutex knows its owner by the TLS, and a Python
//     callback that reenters SQLite on the connection must look like the
//     same thread. TLS objects are closed when their thread state becomes
//     unreachable. sqlite3_interrupt uses a fresh TLS, as the modernc.org
//     driver does, because it may run while another thread uses the
//     connection's caller TLS.
//   - SQLite mutexes are the GIL-aware implementation of sqlite3mutex.go.
//     SQLite may call Python while holding one; a contended mutex entry
//     therefore drops the GIL before blocking, avoiding the opposite-order
//     wait that otherwise deadlocks shared check_same_thread=False
//     connections. Uncontended and already-owned recursive entries do not
//     yield.
//   - CPython's callback_context is a C allocation with a reference count
//     because SQLite owns it until it destroys the registered function.
//     Here callback contexts are Go values in a process-wide table keyed by
//     the numeric user-data passed to SQLite; the destructor callback
//     removes them. sqlite3_create_function_v2 and sqlite3_close_v2 do not
//     run Python code.

// The notice of Modules/_sqlite/module.c:
/* module.c - the module itself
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

// The notice of Modules/_sqlite/util.c:
/* util.c - various utility functions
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

// The notice of Modules/_sqlite/microprotocols.c:
/* microprotocols.c - minimalist and non-validating protocols implementation
 *
 * Copyright (C) 2003-2004 Federico Di Gregorio <fog@debian.org>
 *
 * This file is part of psycopg and was adapted for pysqlite. Federico Di
 * Gregorio gave the permission to use it within pysqlite under the following
 * license:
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
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
	"weak"

	"modernc.org/libc"
	"modernc.org/libc/sys/types"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	sqlitePARSE_DECLTYPES            = 1
	sqlitePARSE_COLNAMES             = 2
	sqliteLEGACY_TRANSACTION_CONTROL = -1
)

const (
	sqliteAUTOCOMMIT_LEGACY   = sqliteLEGACY_TRANSACTION_CONTROL
	sqliteAUTOCOMMIT_ENABLED  = 1
	sqliteAUTOCOMMIT_DISABLED = 0
)

// sqliteState is the state of the _sqlite3 module (orochi: one per
// interpreter).
type sqliteState struct {
	// aggregates is set once the program has made an aggregate or a window
	// function (sqliteOnCollect). It is apart, as cleanups refer to it.
	aggregates *atomic.Bool

	Warning           Value
	Error             Value
	InterfaceError    Value
	DatabaseError     Value
	InternalError     Value
	OperationalError  Value
	ProgrammingError  Value
	IntegrityError    Value
	DataError         Value
	NotSupportedError Value

	BlobType            *TypeObject
	ConnectionType      *TypeObject
	CursorType          *TypeObject
	PrepareProtocolType *TypeObject
	RowType             *TypeObject
	StatementType       *TypeObject

	converters               Value
	lruCache                 Value
	psycoAdapters            Value
	baseTypeAdapted          bool
	enableCallbackTracebacks int

	strAdapt         Value
	strConform       Value
	strExecutescript Value
	strFinalize      Value
	strInverse       Value
	strStep          Value
	strUpper         Value
	strValue         Value

	// orochi: cursors and blobs are those that may have a lock
	// (sqlite3dropped.go).
	cursors, blobs sqliteHandles
	// later are the connections with something that waits to be released
	// (sqlite3later.go).
	later []*sqliteStmtSet
	// turnMax and turnAgain are sqliteTurnMax and sqliteTurnAgain, but for tests,
	// and turns counts the waits for a connection (sqliteWaitTurn).
	turnMax, turnAgain time.Duration
	turns              int
}

var sqliteStates = NewInterpSlot[sqliteState]()

// sqlite_get_state returns the state of the _sqlite3 module of the
// interpreter of ts, making it the first time. orochi: this stands for
// CPython's PyType_GetModuleState and PyType_GetModule, which static types
// cannot use (see zlibmodule.go).
func sqlite_get_state(ts *ThreadState) *sqliteState {
	if state := sqliteStates.Get(ts); state != nil {
		return state
	}
	if sqliteInitialize(ts) < 0 {
		return nil
	}

	state := &sqliteState{
		aggregates:          new(atomic.Bool),
		BlobType:            &sqliteBlobType,
		ConnectionType:      &sqliteConnectionType,
		CursorType:          &sqliteCursorType,
		PrepareProtocolType: &sqlitePrepareProtocolType,
		RowType:             &sqliteRowType,
		StatementType:       &sqliteStatementType,
		turnMax:             sqliteTurnMax,
		turnAgain:           sqliteTurnAgain,
	}
	failed := false
	makeExc := func(name string, base Value) Value {
		if failed {
			return NULL
		}
		v := PyErr_NewException(ts, "sqlite3."+name, base, nil)
		failed = v.IsNULL()
		return v
	}
	state.Error = makeExc("Error", typeValue(PyExc_Exception))
	state.Warning = makeExc("Warning", typeValue(PyExc_Exception))
	state.InterfaceError = makeExc("InterfaceError", state.Error)
	state.DatabaseError = makeExc("DatabaseError", state.Error)
	state.InternalError = makeExc("InternalError", state.DatabaseError)
	state.OperationalError = makeExc("OperationalError", state.DatabaseError)
	state.ProgrammingError = makeExc("ProgrammingError", state.DatabaseError)
	state.IntegrityError = makeExc("IntegrityError", state.DatabaseError)
	state.DataError = makeExc("DataError", state.DatabaseError)
	state.NotSupportedError = makeExc("NotSupportedError", state.DatabaseError)
	if failed {
		// orochi: C makes the state when the module is imported; here a method
		// of a static type can be the first to need it. The caller fails with
		// the exception that making the class raised, and the next one tries
		// again.
		return nil
	}
	state.lruCache = PyImport_ImportModuleAttrString(ts, "functools", "lru_cache")
	if state.lruCache.IsNULL() {
		return nil
	}

	state.converters = PyDict_New()
	state.psycoAdapters = PyDict_New()
	state.strAdapt = PyUnicode_FromString("__adapt__")
	state.strConform = PyUnicode_FromString("__conform__")
	state.strExecutescript = PyUnicode_FromString("executescript")
	state.strFinalize = PyUnicode_FromString("finalize")
	state.strInverse = PyUnicode_FromString("inverse")
	state.strStep = PyUnicode_FromString("step")
	state.strUpper = PyUnicode_FromString("upper")
	state.strValue = PyUnicode_FromString("value")

	if prev := sqliteStates.Get(ts); prev != nil {
		return prev
	}
	sqliteStates.Set(ts, state)
	return state
}

func get_sqlite_state(module Value) *sqliteState {
	state := asModule(module).mdState
	return state.(*sqliteState)
}

/* --- libc TLS and memory ------------------------------------------------ */

var sqliteTLSs struct {
	sync.Mutex
	tsOf map[*libc.TLS]sqliteThread
}

// sqliteThread is the thread state of a TLS. rt, its run, tells the threads of a
// run apart from those of the others, whose ts is not looked at: that can keep
// ended interpreters in memory (openInterps).
type sqliteThread struct {
	ts weak.Pointer[ThreadState]
	rt weak.Pointer[_PyRuntimeState]
}

// sqliteThreadTLS returns the libc TLS of the Python thread of ts. SQLite
// is told that this thread owns connection mutexes it enters recursively
// (notably when Python code called by SQLite uses SQLite again).
func sqliteThreadTLS(ts *ThreadState) *libc.TLS {
	if tls := (*libc.TLS)(ts.sqliteTLS); tls != nil {
		return tls
	}
	if th := ts.greenlets; th != nil {
		if n := len(th.spareTLSs); n != 0 {
			ts.sqliteTLS, th.spareTLSs = th.spareTLSs[n-1], th.spareTLSs[:n-1]
			return (*libc.TLS)(ts.sqliteTLS)
		}
	}
	tls := libc.NewTLS()
	ts.sqliteTLS = unsafe.Pointer(tls)
	own := tls.ID
	if ts.sqliteID == 0 {
		ts.sqliteID = own
	}
	tls.ID = ts.sqliteID // the thread owns the mutexes, whatever greenlet it runs
	thread := sqliteThread{weak.Make(ts), weak.Make(ts.interp.runtime)}
	sqliteTLSs.Lock()
	if sqliteTLSs.tsOf == nil {
		sqliteTLSs.tsOf = make(map[*libc.TLS]sqliteThread)
	}
	sqliteTLSs.tsOf[tls] = thread
	sqliteTLSs.Unlock()
	runtime.AddCleanup(ts, guarded_cleanup(ts, func(tls *libc.TLS) {
		sqliteTLSs.Lock()
		delete(sqliteTLSs.tsOf, tls)
		sqliteTLSs.Unlock()
		tls.ID = own
		tls.Close()
	}), tls)
	return tls
}

func sqliteTSOfTLS(tls *libc.TLS) *ThreadState {
	sqliteTLSs.Lock()
	thread, ok := sqliteTLSs.tsOf[tls]
	sqliteTLSs.Unlock()
	if !ok {
		return nil
	}
	return thread.ts.Value()
}

// sqliteWithCallbackGIL attaches the thread state whose SQLite call invoked a
// callback, as PyGILState_Ensure does. It returns false when the thread
// state is gone, or runs no Python code any more (sqliteRefusesCallbacks), and
// makes the statement fail (sqliteFail), as it does when fun
// panics: the panic goes on when SQLite has returned (panic_waits). fun is called with
// the GIL and the thread state is detached again before the callback
// returns to SQLite. All callbacks that run Python code are called here, so
// that the parsed schema of db, the handle of the connection that calls, is
// kept meanwhile (orochi: sqlite3guard.go).
func sqliteWithCallbackGIL(tls *libc.TLS, db uintptr, fun func(ts *ThreadState)) bool {
	ts := sqliteTSOfTLS(tls)
	if ts == nil || sqliteRefusesCallbacks(ts) {
		sqliteFail(tls, db)
		return false
	}
	sqliteAttach(ts)
	defer func() {
		// SQLite goes on after a panic of fun, and undoes the statement: a panic
		// through its code would leave it, and the locks of its files, in the middle.
		if r := recover(); r != nil {
			panic_waits(ts, r)
			sqliteFail(tls, db)
		}
		// A panic of fun can have left ts detached, or in another interpreter.
		if t := ts.thread.attached; t != nil {
			_PyThreadState_Detach(t)
		}
	}()
	if run_has_ended(ts) {
		sqliteFail(tls, db)
		return false
	}
	ts.sqliteCallbacks = append(ts.sqliteCallbacks, db)
	defer func() { ts.sqliteCallbacks = ts.sqliteCallbacks[:len(ts.sqliteCallbacks)-1] }()
	if triggers, locked := sqliteLockSchema(db); locked {
		ts.sqliteCompiles = append(ts.sqliteCompiles, db)
		defer func() {
			ts.sqliteCompiles = ts.sqliteCompiles[:len(ts.sqliteCompiles)-1]
			sqliteUnlockSchema(db, triggers)
		}()
	}
	fun(ts)
	return true
}

// Out-parameters of SQLite calls (sqlite3 **, sqlite3_stmt **, int *, ...)
// are in the thread's libc stack (tls.Alloc), never in Go memory: the C code
// holds their address as a uintptr, which neither keeps a Go object alive
// nor follows a goroutine stack that moves when it grows or shrinks during
// the call.
const (
	sqlitePtrSize  = unsafe.Sizeof(uintptr(0)) // for address arithmetic
	sqlitePtrBytes = int(sqlitePtrSize)        // for tls.Alloc and tls.Free
)

// sqliteLoadPtr reads the pointer stored at p, libc memory.
func sqliteLoadPtr(p uintptr) uintptr { return libc.AtomicLoadNUintptr(p, 0) }

// sqliteOnCollect makes release(ts, arg) run with the GIL on a thread of
// ts's interpreter after Go's collector finds obj unreachable: what C does
// in the tp_dealloc of obj's type, the release of a SQLite handle. arg must
// not refer to obj. Of the objects found together those with a lower rank go
// first: a statement that still reads the database would make the commit of a
// Blob fail. aggregates is the flag of the state for a release that ends a
// statement, and nil for others: a window function that has rows left gets a call
// of its finalize method then, which is Python code.
//
// These releases do not count among those for which the finalization of the
// interpreter collects (finalizerReleaseRegistered): they do nothing once the
// connection is closed, an open connection counts itself
// (sqliteConnectionIdle), and so does what has a lock (locksHeld).
func sqliteOnCollect[T any](ts *ThreadState, obj Value, rank uint8, aggregates *atomic.Bool, release func(ts *ThreadState, arg T), arg T) {
	wi := interpreterWeakPointer(ts.interp)
	runtime.AddCleanup(obj.O, func(arg T) {
		runs := actionNative
		if aggregates != nil && aggregates.Load() {
			runs = actionPython
		}
		finalizerEnqueueAction(wi, rank, runs, func(ts *ThreadState) { release(ts, arg) })
	}, arg)
}

func sqliteCmem(tls *libc.TLS, n int) uintptr {
	return libc.Xmalloc(tls, typesSizeT(n))
}

func typesSizeT(n int) types.Size_t { return types.Size_t(n) }

func sqliteCString(tls *libc.TLS, s string) uintptr {
	p, err := libc.CString(s)
	if err != nil {
		panic(err) // validated callers pass strings without NUL
	}
	return p
}

func sqliteGoBytes(p uintptr, n int32) []byte {
	if p == 0 || n <= 0 {
		return nil
	}
	return append([]byte(nil), libc.GoBytes(p, int(n))...)
}

func sqliteGoStringN(p uintptr, n int32) string {
	if p == 0 || n <= 0 {
		return ""
	}
	return string(libc.GoBytes(p, int(n)))
}

func sqliteGoString(p uintptr) string {
	if p == 0 {
		return ""
	}
	return libc.GoString(p)
}

/* --- microprotocols ------------------------------------------------------ */

func sqlite_microprotocols_add(ts *ThreadState, state *sqliteState, typ Value, proto, cast Value) int {
	key := PyTuple_Pack(typ, proto)
	return PyDict_SetItem(ts, state.psycoAdapters, key, cast)
}

func sqlite_microprotocols_adapt(ts *ThreadState, state *sqliteState, obj, proto, alt Value) Value {
	key := PyTuple_Pack(typeValue(Py_TYPE(obj)), proto)
	var adapter Value
	if PyDict_GetItemRef(ts, state.psycoAdapters, key, &adapter) < 0 {
		return NULL
	}
	if !adapter.IsNULL() {
		return PyObject_CallOneArg(ts, adapter, obj)
	}

	if PyObject_GetOptionalAttr(ts, proto, state.strAdapt, &adapter) < 0 {
		return NULL
	}
	if !adapter.IsNULL() {
		adapted := PyObject_CallOneArg(ts, adapter, obj)
		if Is(adapted, Py_None) {
			// None means unadapted.
		} else if !adapted.IsNULL() || !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			return adapted
		} else {
			PyErr_Clear(ts)
		}
	}

	if PyObject_GetOptionalAttr(ts, obj, state.strConform, &adapter) < 0 {
		return NULL
	}
	if !adapter.IsNULL() {
		adapted := PyObject_CallOneArg(ts, adapter, proto)
		if Is(adapted, Py_None) {
			// None means unadapted.
		} else if !adapted.IsNULL() || !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			return adapted
		} else {
			PyErr_Clear(ts)
		}
	}

	if !alt.IsNULL() {
		return alt
	}
	PyErr_SetString(ts, asType(state.ProgrammingError), "can't adapt")
	return NULL
}

/* --- errors -------------------------------------------------------------- */

var sqliteErrorCodes = []struct {
	name  string
	value int32
}{
	{"SQLITE_ABORT", sqlite3.SQLITE_ABORT},
	{"SQLITE_AUTH", sqlite3.SQLITE_AUTH},
	{"SQLITE_BUSY", sqlite3.SQLITE_BUSY},
	{"SQLITE_CANTOPEN", sqlite3.SQLITE_CANTOPEN},
	{"SQLITE_CONSTRAINT", sqlite3.SQLITE_CONSTRAINT},
	{"SQLITE_CORRUPT", sqlite3.SQLITE_CORRUPT},
	{"SQLITE_DONE", sqlite3.SQLITE_DONE},
	{"SQLITE_EMPTY", sqlite3.SQLITE_EMPTY},
	{"SQLITE_ERROR", sqlite3.SQLITE_ERROR},
	{"SQLITE_FORMAT", sqlite3.SQLITE_FORMAT},
	{"SQLITE_FULL", sqlite3.SQLITE_FULL},
	{"SQLITE_INTERNAL", sqlite3.SQLITE_INTERNAL},
	{"SQLITE_INTERRUPT", sqlite3.SQLITE_INTERRUPT},
	{"SQLITE_IOERR", sqlite3.SQLITE_IOERR},
	{"SQLITE_LOCKED", sqlite3.SQLITE_LOCKED},
	{"SQLITE_MISMATCH", sqlite3.SQLITE_MISMATCH},
	{"SQLITE_MISUSE", sqlite3.SQLITE_MISUSE},
	{"SQLITE_NOLFS", sqlite3.SQLITE_NOLFS},
	{"SQLITE_NOMEM", sqlite3.SQLITE_NOMEM},
	{"SQLITE_NOTADB", sqlite3.SQLITE_NOTADB},
	{"SQLITE_NOTFOUND", sqlite3.SQLITE_NOTFOUND},
	{"SQLITE_OK", sqlite3.SQLITE_OK},
	{"SQLITE_PERM", sqlite3.SQLITE_PERM},
	{"SQLITE_PROTOCOL", sqlite3.SQLITE_PROTOCOL},
	{"SQLITE_RANGE", sqlite3.SQLITE_RANGE},
	{"SQLITE_READONLY", sqlite3.SQLITE_READONLY},
	{"SQLITE_ROW", sqlite3.SQLITE_ROW},
	{"SQLITE_SCHEMA", sqlite3.SQLITE_SCHEMA},
	{"SQLITE_TOOBIG", sqlite3.SQLITE_TOOBIG},
	{"SQLITE_NOTICE", sqlite3.SQLITE_NOTICE},
	{"SQLITE_WARNING", sqlite3.SQLITE_WARNING},
	{"SQLITE_ABORT_ROLLBACK", sqlite3.SQLITE_ABORT_ROLLBACK},
	{"SQLITE_BUSY_RECOVERY", sqlite3.SQLITE_BUSY_RECOVERY},
	{"SQLITE_CANTOPEN_FULLPATH", sqlite3.SQLITE_CANTOPEN_FULLPATH},
	{"SQLITE_CANTOPEN_ISDIR", sqlite3.SQLITE_CANTOPEN_ISDIR},
	{"SQLITE_CANTOPEN_NOTEMPDIR", sqlite3.SQLITE_CANTOPEN_NOTEMPDIR},
	{"SQLITE_CORRUPT_VTAB", sqlite3.SQLITE_CORRUPT_VTAB},
	{"SQLITE_IOERR_ACCESS", sqlite3.SQLITE_IOERR_ACCESS},
	{"SQLITE_IOERR_BLOCKED", sqlite3.SQLITE_IOERR_BLOCKED},
	{"SQLITE_IOERR_CHECKRESERVEDLOCK", sqlite3.SQLITE_IOERR_CHECKRESERVEDLOCK},
	{"SQLITE_IOERR_CLOSE", sqlite3.SQLITE_IOERR_CLOSE},
	{"SQLITE_IOERR_DELETE", sqlite3.SQLITE_IOERR_DELETE},
	{"SQLITE_IOERR_DELETE_NOENT", sqlite3.SQLITE_IOERR_DELETE_NOENT},
	{"SQLITE_IOERR_DIR_CLOSE", sqlite3.SQLITE_IOERR_DIR_CLOSE},
	{"SQLITE_IOERR_DIR_FSYNC", sqlite3.SQLITE_IOERR_DIR_FSYNC},
	{"SQLITE_IOERR_FSTAT", sqlite3.SQLITE_IOERR_FSTAT},
	{"SQLITE_IOERR_FSYNC", sqlite3.SQLITE_IOERR_FSYNC},
	{"SQLITE_IOERR_LOCK", sqlite3.SQLITE_IOERR_LOCK},
	{"SQLITE_IOERR_NOMEM", sqlite3.SQLITE_IOERR_NOMEM},
	{"SQLITE_IOERR_RDLOCK", sqlite3.SQLITE_IOERR_RDLOCK},
	{"SQLITE_IOERR_READ", sqlite3.SQLITE_IOERR_READ},
	{"SQLITE_IOERR_SEEK", sqlite3.SQLITE_IOERR_SEEK},
	{"SQLITE_IOERR_SHMLOCK", sqlite3.SQLITE_IOERR_SHMLOCK},
	{"SQLITE_IOERR_SHMMAP", sqlite3.SQLITE_IOERR_SHMMAP},
	{"SQLITE_IOERR_SHMOPEN", sqlite3.SQLITE_IOERR_SHMOPEN},
	{"SQLITE_IOERR_SHMSIZE", sqlite3.SQLITE_IOERR_SHMSIZE},
	{"SQLITE_IOERR_SHORT_READ", sqlite3.SQLITE_IOERR_SHORT_READ},
	{"SQLITE_IOERR_TRUNCATE", sqlite3.SQLITE_IOERR_TRUNCATE},
	{"SQLITE_IOERR_UNLOCK", sqlite3.SQLITE_IOERR_UNLOCK},
	{"SQLITE_IOERR_WRITE", sqlite3.SQLITE_IOERR_WRITE},
	{"SQLITE_LOCKED_SHAREDCACHE", sqlite3.SQLITE_LOCKED_SHAREDCACHE},
	{"SQLITE_READONLY_CANTLOCK", sqlite3.SQLITE_READONLY_CANTLOCK},
	{"SQLITE_READONLY_RECOVERY", sqlite3.SQLITE_READONLY_RECOVERY},
	{"SQLITE_CONSTRAINT_CHECK", sqlite3.SQLITE_CONSTRAINT_CHECK},
	{"SQLITE_CONSTRAINT_COMMITHOOK", sqlite3.SQLITE_CONSTRAINT_COMMITHOOK},
	{"SQLITE_CONSTRAINT_FOREIGNKEY", sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY},
	{"SQLITE_CONSTRAINT_FUNCTION", sqlite3.SQLITE_CONSTRAINT_FUNCTION},
	{"SQLITE_CONSTRAINT_NOTNULL", sqlite3.SQLITE_CONSTRAINT_NOTNULL},
	{"SQLITE_CONSTRAINT_PRIMARYKEY", sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY},
	{"SQLITE_CONSTRAINT_TRIGGER", sqlite3.SQLITE_CONSTRAINT_TRIGGER},
	{"SQLITE_CONSTRAINT_UNIQUE", sqlite3.SQLITE_CONSTRAINT_UNIQUE},
	{"SQLITE_CONSTRAINT_VTAB", sqlite3.SQLITE_CONSTRAINT_VTAB},
	{"SQLITE_READONLY_ROLLBACK", sqlite3.SQLITE_READONLY_ROLLBACK},
	{"SQLITE_IOERR_MMAP", sqlite3.SQLITE_IOERR_MMAP},
	{"SQLITE_NOTICE_RECOVER_ROLLBACK", sqlite3.SQLITE_NOTICE_RECOVER_ROLLBACK},
	{"SQLITE_NOTICE_RECOVER_WAL", sqlite3.SQLITE_NOTICE_RECOVER_WAL},
	{"SQLITE_BUSY_SNAPSHOT", sqlite3.SQLITE_BUSY_SNAPSHOT},
	{"SQLITE_IOERR_GETTEMPPATH", sqlite3.SQLITE_IOERR_GETTEMPPATH},
	{"SQLITE_WARNING_AUTOINDEX", sqlite3.SQLITE_WARNING_AUTOINDEX},
	{"SQLITE_CANTOPEN_CONVPATH", sqlite3.SQLITE_CANTOPEN_CONVPATH},
	{"SQLITE_IOERR_CONVPATH", sqlite3.SQLITE_IOERR_CONVPATH},
	{"SQLITE_CONSTRAINT_ROWID", sqlite3.SQLITE_CONSTRAINT_ROWID},
	{"SQLITE_READONLY_DBMOVED", sqlite3.SQLITE_READONLY_DBMOVED},
	{"SQLITE_AUTH_USER", sqlite3.SQLITE_AUTH_USER},
	{"SQLITE_IOERR_VNODE", sqlite3.SQLITE_IOERR_VNODE},
	{"SQLITE_IOERR_AUTH", sqlite3.SQLITE_IOERR_AUTH},
	{"SQLITE_OK_LOAD_PERMANENTLY", sqlite3.SQLITE_OK_LOAD_PERMANENTLY},
	{"SQLITE_IOERR_BEGIN_ATOMIC", sqlite3.SQLITE_IOERR_BEGIN_ATOMIC},
	{"SQLITE_IOERR_COMMIT_ATOMIC", sqlite3.SQLITE_IOERR_COMMIT_ATOMIC},
	{"SQLITE_IOERR_ROLLBACK_ATOMIC", sqlite3.SQLITE_IOERR_ROLLBACK_ATOMIC},
	{"SQLITE_ERROR_MISSING_COLLSEQ", sqlite3.SQLITE_ERROR_MISSING_COLLSEQ},
	{"SQLITE_ERROR_RETRY", sqlite3.SQLITE_ERROR_RETRY},
	{"SQLITE_READONLY_CANTINIT", sqlite3.SQLITE_READONLY_CANTINIT},
	{"SQLITE_READONLY_DIRECTORY", sqlite3.SQLITE_READONLY_DIRECTORY},
	{"SQLITE_CORRUPT_SEQUENCE", sqlite3.SQLITE_CORRUPT_SEQUENCE},
	{"SQLITE_LOCKED_VTAB", sqlite3.SQLITE_LOCKED_VTAB},
	{"SQLITE_CANTOPEN_DIRTYWAL", sqlite3.SQLITE_CANTOPEN_DIRTYWAL},
	{"SQLITE_ERROR_SNAPSHOT", sqlite3.SQLITE_ERROR_SNAPSHOT},
	{"SQLITE_CANTOPEN_SYMLINK", sqlite3.SQLITE_CANTOPEN_SYMLINK},
	{"SQLITE_CONSTRAINT_PINNED", sqlite3.SQLITE_CONSTRAINT_PINNED},
	{"SQLITE_OK_SYMLINK", sqlite3.SQLITE_OK_SYMLINK},
	{"SQLITE_BUSY_TIMEOUT", sqlite3.SQLITE_BUSY_TIMEOUT},
	{"SQLITE_CORRUPT_INDEX", sqlite3.SQLITE_CORRUPT_INDEX},
	{"SQLITE_IOERR_DATA", sqlite3.SQLITE_IOERR_DATA},
	{"SQLITE_IOERR_CORRUPTFS", sqlite3.SQLITE_IOERR_CORRUPTFS},
}

func sqlite_error_name(rc int32) string {
	for _, e := range sqliteErrorCodes {
		if e.value == rc {
			return e.name
		}
	}
	return ""
}

func sqliteExceptionClass(ts *ThreadState, state *sqliteState, code int32) Value {
	switch code {
	case sqlite3.SQLITE_OK:
		PyErr_Clear(ts)
		return NULL
	case sqlite3.SQLITE_INTERNAL, sqlite3.SQLITE_NOTFOUND:
		return state.InternalError
	case sqlite3.SQLITE_NOMEM:
		return PyErr_NoMemory(ts)
	case sqlite3.SQLITE_ERROR, sqlite3.SQLITE_PERM, sqlite3.SQLITE_ABORT,
		sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED, sqlite3.SQLITE_READONLY,
		sqlite3.SQLITE_INTERRUPT, sqlite3.SQLITE_IOERR, sqlite3.SQLITE_FULL,
		sqlite3.SQLITE_CANTOPEN, sqlite3.SQLITE_PROTOCOL, sqlite3.SQLITE_EMPTY,
		sqlite3.SQLITE_SCHEMA:
		return state.OperationalError
	case sqlite3.SQLITE_CORRUPT:
		return state.DatabaseError
	case sqlite3.SQLITE_TOOBIG:
		return state.DataError
	case sqlite3.SQLITE_CONSTRAINT, sqlite3.SQLITE_MISMATCH:
		return state.IntegrityError
	case sqlite3.SQLITE_MISUSE, sqlite3.SQLITE_RANGE:
		return state.InterfaceError
	default:
		return state.DatabaseError
	}
}

func sqliteRaiseException(ts *ThreadState, typ Value, errcode int32, errmsg string) {
	msg := PyUnicode_DecodeUTF8(ts, errmsg, cstring{})
	if msg.IsNULL() {
		return
	}
	exc := PyObject_CallOneArg(ts, typ, msg)
	if exc.IsNULL() {
		return
	}
	if PyObject_SetAttrString(ts, exc, "sqlite_errorcode", MakeInt(int64(errcode))) < 0 {
		return
	}
	name := sqlite_error_name(errcode)
	if name == "" {
		name = "unknown"
	}
	if PyObject_SetAttrString(ts, exc, "sqlite_errorname", PyUnicode_FromString(name)) < 0 {
		return
	}
	PyErr_SetObject(ts, asType(typ), exc)
}

// sqliteSetErrorFromDB is set_error_from_db: it returns the error code of
// db, or SQLITE_OK where no exception is to be raised. When the wait for another
// thread that uses db ended (sqliteHold), the exception is that of the end.
func sqliteSetErrorFromDB(ts *ThreadState, state *sqliteState, tls *libc.TLS, db uintptr) int32 {
	held, ok := sqliteHold(ts, db)
	if !ok {
		return sqlite3.SQLITE_INTERRUPT
	}
	e := sqliteReadDBError(tls, db)
	held.letGo()
	return e.set(ts, state)
}

// sqliteDBError is a copy of the error of a database. orochi: a caller that
// holds the mutex of the database during the call that failed and
// sqliteReadDBError gets the error of that call, and not that of another
// thread.
type sqliteDBError struct {
	code, extended int32
	message        string
}

func sqliteReadDBError(tls *libc.TLS, db uintptr) sqliteDBError {
	if db != 0 {
		// orochi: without the mutex, which can give up the GIL, another
		// thread frees the message before it is copied.
		mutex := sqlite3.Xsqlite3_db_mutex(tls, db)
		sqliteMutexEnter(tls, mutex)
		defer sqliteMutexLeave(tls, mutex)
		if sqliteMutexOf(mutex).left {
			return sqliteLeftError // orochi: sqlite3end.go
		}
	}
	return sqliteDBError{sqlite3.Xsqlite3_errcode(tls, db), sqlite3.Xsqlite3_extended_errcode(tls, db),
		sqliteGoString(sqlite3.Xsqlite3_errmsg(tls, db))}
}

func (e sqliteDBError) set(ts *ThreadState, state *sqliteState) int32 {
	errorcode := e.code
	if ts.sandboxSQLite.err != nil && sqliteSandboxRaise(ts, errorcode) {
		// orochi: the sandbox's authorizer refused (sqlite3sandbox.go).
		return errorcode
	}
	if code := errorcode & 0xff; (code == sqlite3.SQLITE_INTERRUPT || code == sqlite3.SQLITE_BUSY) &&
		_PyThreadState_CheckCancel(ts) != 0 {
		// orochi: the cancellation of the Run ended the call (sqliteBlock).
		return errorcode
	}
	excClass := sqliteExceptionClass(ts, state, errorcode)
	if excClass.IsNULL() {
		// No new exception need be raised.
		return sqlite3.SQLITE_OK
	}
	sqliteRaiseException(ts, excClass, e.extended, e.message)
	return errorcode
}

// sqliteSetErrorFromCall is sqliteSetErrorFromDB after a call that returned
// the error rc. orochi: another thread can have used db since that call, so
// that db has no error any more. C returns NULL without an exception then,
// which is a SystemError; here the exception is that of rc.
func sqliteSetErrorFromCall(ts *ThreadState, state *sqliteState, tls *libc.TLS, db uintptr, rc int32) {
	if sqliteSetErrorFromDB(ts, state, tls, db) == sqlite3.SQLITE_OK && PyErr_Occurred(ts) == nil {
		sqliteSetErrorFromCode(ts, state, tls, rc)
	}
}

func sqliteSetErrorFromCode(ts *ThreadState, state *sqliteState, tls *libc.TLS, code int32) {
	excClass := sqliteExceptionClass(ts, state, code)
	if excClass.IsNULL() {
		return
	}
	errmsg := sqliteGoString(sqlite3.Xsqlite3_errstr(tls, code))
	sqliteRaiseException(ts, excClass, code, errmsg)
}

// sqliteAddKeywordTuple is add_keyword_tuple: SQLITE_KEYWORDS, the tuple of
// the keywords of SQLite's SQL.
func sqliteAddKeywordTuple(ts *ThreadState, module Value, state *sqliteState, tls *libc.TLS) int {
	count := int(sqlite3.Xsqlite3_keyword_count(tls))
	keywords := PyTuple_New(count)
	if keywords == nil {
		return -1
	}
	out := tls.Alloc(2 * sqlitePtrBytes)
	defer tls.Free(2 * sqlitePtrBytes)
	for i := 0; i < count; i++ {
		result := sqlite3.Xsqlite3_keyword_name(tls, int32(i), out, out+uintptr(sqlitePtrBytes))
		if result != sqlite3.SQLITE_OK {
			sqliteSetErrorFromCode(ts, state, tls, result)
			return -1
		}
		keyword := sqliteLoadPtr(out)
		size := libc.AtomicLoadNInt32(out+uintptr(sqlitePtrBytes), 0)
		kwd := PyUnicode_FromString(sqliteGoStringN(keyword, size))
		if kwd.IsNULL() {
			return -1
		}
		keywords.ObItem[i] = kwd
	}
	return PyModule_AddObjectRef(ts, module, "SQLITE_KEYWORDS", keywords.value())
}

func sqliteLongAsInt64(ts *ThreadState, v Value) int64 {
	value, overflow := PyLong_AsLongLongAndOverflow(ts, v)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if overflow == 0 {
		return value
	}
	PyErr_SetString(ts, PyExc_OverflowError,
		"Python int too large to convert to SQLite INTEGER")
	return -1
}

// sqliteFixedArgs makes the result of _PyArg_UnpackKeywords the fixed-size
// argsbuf that Argument Clinic uses: the fast path can return the caller's
// shorter slice, while missing optional arguments must read as NULL.
func sqliteFixedArgs(unpacked, buf []Value) []Value {
	copy(buf, unpacked)
	return buf
}

/* --- module functions ---------------------------------------------------- */

func sqlite_complete_statement_impl(ts *ThreadState, statement string) Value {
	tls := sqliteThreadTLS(ts)
	cs := sqliteCString(tls, statement)
	rc := sqlite3.Xsqlite3_complete(tls, cs)
	libc.Xfree(tls, cs)
	return PyBool_FromLong(rc != 0)
}

var sqliteCompleteStatementParser = _PyArg_Parser{keywords: []string{"statement"}, fname: "complete_statement"}

func sqlite_complete_statement(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteCompleteStatementParser, 1, 1, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	if !PyUnicode_Check(unpacked[0]) {
		_PyArg_BadArgument(ts, "complete_statement", "argument 'statement'", "str", unpacked[0])
		return NULL
	}
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(unpacked[0]))
	if !ok {
		return NULL
	}
	if strings.IndexByte(s, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	return sqlite_complete_statement_impl(ts, s)
}

func sqlite_enable_callback_tracebacks(ts *ThreadState, module, arg Value) Value {
	enable := PyLong_AsInt(ts, arg)
	if enable == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	get_sqlite_state(module).enableCallbackTracebacks = enable
	return Py_None
}

func sqlite_adapt(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "adapt", len(args), 1, 3) {
		return NULL
	}
	state := get_sqlite_state(module)
	proto := typeValue(state.PrepareProtocolType)
	if len(args) >= 2 {
		proto = args[1]
	}
	alt := NULL
	if len(args) >= 3 {
		alt = args[2]
	}
	return sqlite_microprotocols_adapt(ts, state, args[0], proto, alt)
}

func sqlite_register_adapter(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "register_adapter", len(args), 2, 2) {
		return NULL
	}
	state := get_sqlite_state(module)
	if Is(args[0], typeValue(&PyLong_Type)) || Is(args[0], typeValue(&PyFloat_Type)) ||
		Is(args[0], typeValue(&PyUnicode_Type)) || Is(args[0], typeValue(&PyByteArray_Type)) {
		state.baseTypeAdapted = true
	}
	if sqlite_microprotocols_add(ts, state, args[0], typeValue(state.PrepareProtocolType), args[1]) == -1 {
		return NULL
	}
	return Py_None
}

func sqlite_register_converter(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "register_converter", len(args), 2, 2) {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "register_converter", "argument 1", "str", args[0])
		return NULL
	}
	state := get_sqlite_state(module)
	name := PyObject_CallMethodNoArgs(ts, args[0], state.strUpper)
	if name.IsNULL() {
		return NULL
	}
	if PyDict_SetItem(ts, state.converters, name, args[1]) != 0 {
		return NULL
	}
	return Py_None
}

// sqlite_connect calls the factory (Connection by default) with the
// arguments unchanged.
func sqlite_connect(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	state := get_sqlite_state(module)
	factory := typeValue(state.ConnectionType)
	nargs := builtinNargs(args, kwnames)
	if nargs > 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"connect() takes at most 1 positional arguments (%zd given)", nargs)
		return NULL
	}
	if kwnames != nil {
		for i, item := range kwnames.ObItem {
			if PyUnicode_EqualToUTF8(item, "factory") {
				factory = args[nargs+i]
				break
			}
		}
	}
	return PyObject_Vectorcall(ts, factory, args, kwnames)
}

var sqliteModuleMethods = []PyMethodDef{
	{MlName: "adapt", MlMeth: methFastcall(sqlite_adapt), MlFlags: METH_FASTCALL, MlDoc: "adapt($module, obj, proto=PrepareProtocolType, alt=<unrepresentable>, /)\n--\n\nAdapt given object to given protocol."},
	{MlName: "complete_statement", MlMeth: methFastcallKw(sqlite_complete_statement), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "complete_statement($module, /, statement)\n--\n\nChecks if a string contains a complete SQL statement."},
	{MlName: "connect", MlMeth: methFastcallKw(sqlite_connect), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "connect($module, /, database, *, timeout=5.0, detect_types=0,\n        isolation_level='', check_same_thread=True,\n        factory=ConnectionType, cached_statements=128, uri=False,\n        autocommit=sqlite3.LEGACY_TRANSACTION_CONTROL)\n--\n\nOpen a connection to the SQLite database file 'database'.\n\nYou can use \":memory:\" to open a database connection to a database that\nresides in RAM instead of on disk."},
	{MlName: "enable_callback_tracebacks", MlMeth: methO(sqlite_enable_callback_tracebacks), MlFlags: METH_O, MlDoc: "enable_callback_tracebacks($module, enable, /)\n--\n\nEnable or disable callback functions throwing errors to stderr."},
	{MlName: "register_adapter", MlMeth: methFastcall(sqlite_register_adapter), MlFlags: METH_FASTCALL, MlDoc: "register_adapter($module, type, adapter, /)\n--\n\nRegister a function to adapt Python objects to SQLite values."},
	{MlName: "register_converter", MlMeth: methFastcall(sqlite_register_converter), MlFlags: METH_FASTCALL, MlDoc: "register_converter($module, typename, converter, /)\n--\n\nRegister a function to convert SQLite values to Python objects."},
}

func sqliteAddException(ts *ThreadState, module Value, state *sqliteState, name string, exc Value) int {
	return PyModule_AddObjectRef(ts, module, name, exc)
}

// sqliteInitialize is the part of module_exec that makes SQLite ready.
func sqliteInitialize(ts *ThreadState) int {
	tls := sqliteThreadTLS(ts)
	if err := sqliteConfigureMutex(tls); err != nil {
		PyErr_SetString(ts, PyExc_ImportError, err.Error())
		return -1
	}
	if sqlite3.Xsqlite3_libversion_number(tls) < 3015002 {
		PyErr_SetString(ts, PyExc_ImportError, "sqlite3: SQLite 3.15.2 or higher required")
		return -1
	}
	if rc := sqlite3.Xsqlite3_initialize(tls); rc != sqlite3.SQLITE_OK {
		PyErr_SetString(ts, PyExc_ImportError, sqliteGoString(sqlite3.Xsqlite3_errstr(tls, rc)))
		return -1
	}
	return 0
}

func sqlite_exec(ts *ThreadState, module Value) int {
	state := sqlite_get_state(ts)
	if state == nil {
		return -1
	}
	PyModule_SetState(module, state)
	tls := sqliteThreadTLS(ts)

	for _, item := range []struct {
		name string
		typ  *TypeObject
	}{
		{"Blob", state.BlobType},
		{"Connection", state.ConnectionType},
		{"Cursor", state.CursorType},
		{"PrepareProtocol", state.PrepareProtocolType},
		{"Row", state.RowType},
	} {
		if PyModule_AddType(ts, module, item.typ) < 0 {
			return -1
		}
	}
	for _, item := range []struct {
		name string
		exc  Value
	}{
		{"Error", state.Error}, {"Warning", state.Warning},
		{"InterfaceError", state.InterfaceError}, {"DatabaseError", state.DatabaseError},
		{"InternalError", state.InternalError}, {"OperationalError", state.OperationalError},
		{"ProgrammingError", state.ProgrammingError}, {"IntegrityError", state.IntegrityError},
		{"DataError", state.DataError}, {"NotSupportedError", state.NotSupportedError},
	} {
		if sqliteAddException(ts, module, state, item.name, item.exc) < 0 {
			return -1
		}
	}

	for _, c := range sqliteErrorCodes {
		if PyModule_AddIntConstant(ts, module, c.name, int64(c.value)) < 0 {
			return -1
		}
	}
	for _, c := range []struct {
		name  string
		value int64
	}{
		{"PARSE_DECLTYPES", sqlitePARSE_DECLTYPES},
		{"PARSE_COLNAMES", sqlitePARSE_COLNAMES},
		{"SQLITE_DENY", sqlite3.SQLITE_DENY},
		{"SQLITE_IGNORE", sqlite3.SQLITE_IGNORE},
		{"SQLITE_CREATE_INDEX", sqlite3.SQLITE_CREATE_INDEX},
		{"SQLITE_CREATE_TABLE", sqlite3.SQLITE_CREATE_TABLE},
		{"SQLITE_CREATE_TEMP_INDEX", sqlite3.SQLITE_CREATE_TEMP_INDEX},
		{"SQLITE_CREATE_TEMP_TABLE", sqlite3.SQLITE_CREATE_TEMP_TABLE},
		{"SQLITE_CREATE_TEMP_TRIGGER", sqlite3.SQLITE_CREATE_TEMP_TRIGGER},
		{"SQLITE_CREATE_TEMP_VIEW", sqlite3.SQLITE_CREATE_TEMP_VIEW},
		{"SQLITE_CREATE_TRIGGER", sqlite3.SQLITE_CREATE_TRIGGER},
		{"SQLITE_CREATE_VIEW", sqlite3.SQLITE_CREATE_VIEW},
		{"SQLITE_DELETE", sqlite3.SQLITE_DELETE},
		{"SQLITE_DROP_INDEX", sqlite3.SQLITE_DROP_INDEX},
		{"SQLITE_DROP_TABLE", sqlite3.SQLITE_DROP_TABLE},
		{"SQLITE_DROP_TEMP_INDEX", sqlite3.SQLITE_DROP_TEMP_INDEX},
		{"SQLITE_DROP_TEMP_TABLE", sqlite3.SQLITE_DROP_TEMP_TABLE},
		{"SQLITE_DROP_TEMP_TRIGGER", sqlite3.SQLITE_DROP_TEMP_TRIGGER},
		{"SQLITE_DROP_TEMP_VIEW", sqlite3.SQLITE_DROP_TEMP_VIEW},
		{"SQLITE_DROP_TRIGGER", sqlite3.SQLITE_DROP_TRIGGER},
		{"SQLITE_DROP_VIEW", sqlite3.SQLITE_DROP_VIEW},
		{"SQLITE_INSERT", sqlite3.SQLITE_INSERT},
		{"SQLITE_PRAGMA", sqlite3.SQLITE_PRAGMA},
		{"SQLITE_READ", sqlite3.SQLITE_READ},
		{"SQLITE_SELECT", sqlite3.SQLITE_SELECT},
		{"SQLITE_TRANSACTION", sqlite3.SQLITE_TRANSACTION},
		{"SQLITE_UPDATE", sqlite3.SQLITE_UPDATE},
		{"SQLITE_ATTACH", sqlite3.SQLITE_ATTACH},
		{"SQLITE_DETACH", sqlite3.SQLITE_DETACH},
		{"SQLITE_ALTER_TABLE", sqlite3.SQLITE_ALTER_TABLE},
		{"SQLITE_REINDEX", sqlite3.SQLITE_REINDEX},
		{"SQLITE_ANALYZE", sqlite3.SQLITE_ANALYZE},
		{"SQLITE_CREATE_VTABLE", sqlite3.SQLITE_CREATE_VTABLE},
		{"SQLITE_DROP_VTABLE", sqlite3.SQLITE_DROP_VTABLE},
		{"SQLITE_FUNCTION", sqlite3.SQLITE_FUNCTION},
		{"SQLITE_SAVEPOINT", sqlite3.SQLITE_SAVEPOINT},
		{"SQLITE_RECURSIVE", sqlite3.SQLITE_RECURSIVE},
		{"SQLITE_LIMIT_LENGTH", sqlite3.SQLITE_LIMIT_LENGTH},
		{"SQLITE_LIMIT_SQL_LENGTH", sqlite3.SQLITE_LIMIT_SQL_LENGTH},
		{"SQLITE_LIMIT_COLUMN", sqlite3.SQLITE_LIMIT_COLUMN},
		{"SQLITE_LIMIT_EXPR_DEPTH", sqlite3.SQLITE_LIMIT_EXPR_DEPTH},
		{"SQLITE_LIMIT_COMPOUND_SELECT", sqlite3.SQLITE_LIMIT_COMPOUND_SELECT},
		{"SQLITE_LIMIT_VDBE_OP", sqlite3.SQLITE_LIMIT_VDBE_OP},
		{"SQLITE_LIMIT_FUNCTION_ARG", sqlite3.SQLITE_LIMIT_FUNCTION_ARG},
		{"SQLITE_LIMIT_ATTACHED", sqlite3.SQLITE_LIMIT_ATTACHED},
		{"SQLITE_LIMIT_LIKE_PATTERN_LENGTH", sqlite3.SQLITE_LIMIT_LIKE_PATTERN_LENGTH},
		{"SQLITE_LIMIT_VARIABLE_NUMBER", sqlite3.SQLITE_LIMIT_VARIABLE_NUMBER},
		{"SQLITE_LIMIT_TRIGGER_DEPTH", sqlite3.SQLITE_LIMIT_TRIGGER_DEPTH},
		{"SQLITE_LIMIT_WORKER_THREADS", sqlite3.SQLITE_LIMIT_WORKER_THREADS},
		{"SQLITE_DBCONFIG_ENABLE_FKEY", sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY},
		{"SQLITE_DBCONFIG_ENABLE_TRIGGER", sqlite3.SQLITE_DBCONFIG_ENABLE_TRIGGER},
		{"SQLITE_DBCONFIG_ENABLE_FTS3_TOKENIZER", sqlite3.SQLITE_DBCONFIG_ENABLE_FTS3_TOKENIZER},
		{"SQLITE_DBCONFIG_ENABLE_LOAD_EXTENSION", sqlite3.SQLITE_DBCONFIG_ENABLE_LOAD_EXTENSION},
		{"SQLITE_DBCONFIG_NO_CKPT_ON_CLOSE", sqlite3.SQLITE_DBCONFIG_NO_CKPT_ON_CLOSE},
		{"SQLITE_DBCONFIG_ENABLE_QPSG", sqlite3.SQLITE_DBCONFIG_ENABLE_QPSG},
		{"SQLITE_DBCONFIG_TRIGGER_EQP", sqlite3.SQLITE_DBCONFIG_TRIGGER_EQP},
		{"SQLITE_DBCONFIG_RESET_DATABASE", sqlite3.SQLITE_DBCONFIG_RESET_DATABASE},
		{"SQLITE_DBCONFIG_DEFENSIVE", sqlite3.SQLITE_DBCONFIG_DEFENSIVE},
		{"SQLITE_DBCONFIG_WRITABLE_SCHEMA", sqlite3.SQLITE_DBCONFIG_WRITABLE_SCHEMA},
		{"SQLITE_DBCONFIG_DQS_DDL", sqlite3.SQLITE_DBCONFIG_DQS_DDL},
		{"SQLITE_DBCONFIG_DQS_DML", sqlite3.SQLITE_DBCONFIG_DQS_DML},
		{"SQLITE_DBCONFIG_LEGACY_ALTER_TABLE", sqlite3.SQLITE_DBCONFIG_LEGACY_ALTER_TABLE},
		{"SQLITE_DBCONFIG_ENABLE_VIEW", sqlite3.SQLITE_DBCONFIG_ENABLE_VIEW},
		{"SQLITE_DBCONFIG_LEGACY_FILE_FORMAT", sqlite3.SQLITE_DBCONFIG_LEGACY_FILE_FORMAT},
		{"SQLITE_DBCONFIG_TRUSTED_SCHEMA", sqlite3.SQLITE_DBCONFIG_TRUSTED_SCHEMA},
	} {
		if PyModule_AddIntConstant(ts, module, c.name, c.value) < 0 {
			return -1
		}
	}

	if sqliteAddKeywordTuple(ts, module, state, tls) < 0 {
		return -1
	}

	if PyModule_AddStringConstant(ts, module, "sqlite_version",
		sqliteGoString(sqlite3.Xsqlite3_libversion(tls))) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "LEGACY_TRANSACTION_CONTROL", sqliteLEGACY_TRANSACTION_CONTROL) < 0 {
		return -1
	}
	mode := sqlite3.Xsqlite3_threadsafe(tls)
	threadsafety := int64(-1)
	switch mode {
	case 0:
		threadsafety = 0
	case 1:
		threadsafety = 3
	case 2:
		threadsafety = 1
	default:
		PyErr_Format(ts, asType(state.InterfaceError),
			"Unable to interpret SQLite threadsafety mode. Got %d, expected 0, 1, or 2", mode)
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "threadsafety", threadsafety) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "adapters", state.psycoAdapters) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "converters", state.converters) < 0 {
		return -1
	}
	return 0
}

var sqliteModule = PyModuleDef{
	MName:    "_sqlite3",
	MMethods: sqliteModuleMethods,
	MExec:    sqlite_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

func PyInit__sqlite3(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &sqliteModule)
}

func init() {
	gcPrivateFields[reflect.TypeOf(sqliteConnection{})] = []string{"blobs"}
	gcPrivateFields[reflect.TypeOf(sqliteCursor{})] = []string{"rowCastMap"}
	// Its state and its set of statements, of the connection, are not entered.
	gcReflectFollow[reflect.TypeOf(sqliteCallbackContext{})] = true
	registerStaticType(&sqlitePrepareProtocolType)
	registerStaticType(&sqliteConnectionType)
	registerStaticType(&sqliteCursorType)
	registerStaticType(&sqliteRowType)
	registerStaticType(&sqliteStatementType)
	registerStaticType(&sqliteBlobType)
	PyImport_AppendInittab("_sqlite3", PyInit__sqlite3)
}

// sqliteCFuncPointer converts a function defined by a function declaration to a
// C pointer, exactly as modernc.org/sqlite's own trampoline support does.
// The result of using it on closures is undefined.
func sqliteCFuncPointer[T any](f T) uintptr {
	return *(*uintptr)(unsafe.Pointer(&struct{ f T }{f}))
}
