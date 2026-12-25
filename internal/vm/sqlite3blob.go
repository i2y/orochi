//go:build !orochi_nosqlite

// Translates Modules/_sqlite/blob.c of CPython 3.15.3: sqlite3.Blob.
// See sqlite3module.go for the translation notes.

package vm

import (
	"strings"
	"weak"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

type sqliteBlob struct {
	Object
	// The blob handle is in a sqliteBlobHandle of its own, which the Go
	// cleanup of the blob object closes (blob_dealloc's close_blob) without
	// keeping the object alive.
	*sqliteBlobHandle
	connection  *sqliteConnection
	offset      int
	weakreflist *weakrefList
}

type sqliteBlobHandle struct {
	blob uintptr
	// con is its connection, whose database stays open while the handle
	// closes. It is weak, as a handle outlives its Blob.
	con weak.Pointer[sqliteConnection]
	// users counts the calls that use the handle without the GIL, and closing
	// is the handle that a close has left to the last of them.
	users   int
	closing uintptr
	// stmts is that of its connection.
	stmts *sqliteStmtSet
	db    uintptr // the connection of blob, which lives as long as blob
}

var sqliteBlobType TypeObject

func sqliteBlobCAST(op Value) *sqliteBlob { return cast[sqliteBlob](op.O) }

// sqliteCloseBlob is close_blob.
//
// orochi: when another thread reads or writes the blob, C frees the handle
// under it. Here that thread closes the handle (sqliteUnuseBlob).
func sqliteCloseBlob(ts *ThreadState, self *sqliteBlobHandle) {
	if self.blob != 0 {
		blob := self.blob
		self.blob = 0
		if self.users > 0 {
			self.closing = blob
			return
		}
		con := self.con.Value()
		if con != nil {
			sqliteUseDB(con)
			defer sqliteUnuseDB(ts, con)
		}
		sqliteCloseBlobHandle(ts, blob, self.db, con != nil)
	}
}

// sqliteCloseBlobHandle closes blob, a handle of the connection db. used says
// that the caller keeps db open.
func sqliteCloseBlobHandle(ts *ThreadState, blob, db uintptr, used bool) {
	tls := sqliteThreadTLS(ts)
	call := sqliteBlockClose(ts, db, used)
	save := PyEval_SaveThread(ts)
	sqlite3.Xsqlite3_blob_close(tls, blob)
	call.end()
	PyEval_RestoreThread(save)
}

// sqliteUseBlob returns the handle of self for a call that releases the GIL
// while it uses the handle. sqliteUnuseBlob ends the use.
func sqliteUseBlob(self *sqliteBlobHandle) uintptr {
	self.users++
	return self.blob
}

func sqliteUnuseBlob(ts *ThreadState, self *sqliteBlobHandle) {
	if !_PyThreadState_IsAttached(ts) {
		return // orochi: as sqliteUnuseDB
	}
	self.users--
	if self.users == 0 && self.closing != 0 {
		blob := self.closing
		self.closing = 0
		sqliteCloseBlobHandle(ts, blob, self.db, true)
	}
}

// sqliteHoldBlob is sqliteUseBlob, and sqliteHold for the call with the handle. It
// returns false with an exception, and sqliteUnuseBlob is not needed then. A function
// of the program that the method called before, such as the __buffer__ of an argument,
// can have closed self, and with it the connection: self.db is gone then, and the call
// gets no handle, for which SQLite has the same error.
func sqliteHoldBlob(ts *ThreadState, self *sqliteBlob) (blob uintptr, held sqliteHeld, ok bool) {
	blob = sqliteUseBlob(self.sqliteBlobHandle)
	if blob == 0 {
		sqliteBlobSetError(ts, self, sqlite3.SQLITE_MISUSE)
	} else if sqliteCheckLeft(ts, self.connection.state, self.db) { // orochi: sqlite3end.go
		held, ok = sqliteHold(ts, self.db)
	}
	if !ok {
		sqliteUnuseBlob(ts, self.sqliteBlobHandle)
	}
	return blob, held, ok
}

func sqliteCloseAllBlobs(ts *ThreadState, self *sqliteConnection) {
	if self.blobs.IsNULL() {
		return
	}
	items := append([]Value(nil), asList(self.blobs).ObItem...)
	for _, weakref := range items {
		var blobV Value
		if PyWeakref_GetRef(ts, weakref, &blobV) == 0 || blobV.IsNULL() {
			continue
		}
		sqliteCloseBlob(ts, sqliteBlobCAST(blobV).sqliteBlobHandle)
	}
}

func sqliteCheckBlob(ts *ThreadState, self *sqliteBlob) bool {
	if !sqliteCheckConnection(ts, self.connection) || !sqliteCheckThread(ts, self.connection) {
		return false
	}
	if self.blob == 0 {
		PyErr_SetString(ts, asType(self.connection.state.ProgrammingError),
			"Cannot operate on a closed blob.")
		return false
	}
	return true
}

func sqliteBlobSetError(ts *ThreadState, self *sqliteBlob, rc int32) {
	sqliteSetErrorFromCode(ts, self.connection.state, sqliteThreadTLS(ts), rc)
}

func sqliteBlobReadMultiple(ts *ThreadState, self *sqliteBlob, length, offset int) Value {
	tls := sqliteThreadTLS(ts)
	if length == 0 {
		return PyBytes_FromStringAndSize("")
	}
	if length < 0 { // PyBytesWriter_Create
		PyErr_SetString(ts, PyExc_ValueError, "size must be >= 0")
		return NULL
	}
	p := libc.Xmalloc(tls, typesSizeT(length))
	if p == 0 {
		return PyErr_NoMemory(ts)
	}
	defer libc.Xfree(tls, p)
	// (A Blob whose row changed does not keep the database open.)
	sqliteUseDB(self.connection)
	defer sqliteUnuseDB(ts, self.connection)
	blob, held, ok := sqliteHoldBlob(ts, self)
	if !ok {
		return NULL
	}
	save := PyEval_SaveThread(ts)
	rc := sqlite3.Xsqlite3_blob_read(tls, blob, p, int32(length), int32(offset))
	held.letGo()
	PyEval_RestoreThread(save)
	sqliteUnuseBlob(ts, self.sqliteBlobHandle)
	if rc != sqlite3.SQLITE_OK {
		sqliteBlobSetError(ts, self, rc)
		return NULL
	}
	s := sqliteGoStringN(p, int32(length))
	return PyBytes_FromStringAndSize(s)
}

func sqliteBlobReadSingle(ts *ThreadState, self *sqliteBlob, offset int) Value {
	v := sqliteBlobReadMultiple(ts, self, 1, offset)
	if v.IsNULL() {
		return NULL
	}
	data := PyBytes_AS_STRING(v)
	return MakeInt(int64(data[0]))
}

func sqliteBlobRead(ts *ThreadState, selfV Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "read", len(args), 0, 1) {
		return NULL
	}
	self := sqliteBlobCAST(selfV)
	length := -1
	if len(args) == 1 {
		length = PyLong_AsInt(ts, args[0])
		if length == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if !sqliteCheckBlob(ts, self) {
		return NULL
	}
	tls := sqliteThreadTLS(ts)
	blobLen := int(sqlite3.Xsqlite3_blob_bytes(tls, self.blob))
	maxRead := blobLen - self.offset
	if length < 0 || length > maxRead {
		length = maxRead
	}
	if length == 0 {
		return PyBytes_FromStringAndSize("")
	}
	buffer := sqliteBlobReadMultiple(ts, self, length, self.offset)
	if buffer.IsNULL() {
		return NULL
	}
	self.offset += length
	return buffer
}

func sqliteBlobInnerWrite(ts *ThreadState, self *sqliteBlob, data []byte, offset int) int {
	tls := sqliteThreadTLS(ts)
	blobLen := int(sqlite3.Xsqlite3_blob_bytes(tls, self.blob))
	remaining := blobLen - offset
	if len(data) > remaining {
		PyErr_SetString(ts, PyExc_ValueError, "data longer than blob length")
		return -1
	}
	p := sqliteLibcBytes(tls, data)
	if p == 0 {
		PyErr_NoMemory(ts)
		return -1
	}
	defer libc.Xfree(tls, p)
	// (A Blob whose row changed does not keep the database open.)
	sqliteUseDB(self.connection)
	defer sqliteUnuseDB(ts, self.connection)
	blob, held, ok := sqliteHoldBlob(ts, self)
	if !ok {
		return -1
	}
	call := sqliteBlock(ts, self.db)
	save := PyEval_SaveThread(ts)
	rc := sqlite3.Xsqlite3_blob_write(tls, blob, p, int32(len(data)), int32(offset))
	call.end()
	held.letGo()
	PyEval_RestoreThread(save)
	sqliteUnuseBlob(ts, self.sqliteBlobHandle)
	if rc != sqlite3.SQLITE_OK {
		sqliteBlobSetError(ts, self, rc)
		return -1
	}
	return 0
}

func sqliteBlobWrite(ts *ThreadState, selfV, arg Value) Value {
	self := sqliteBlobCAST(selfV)
	var view Py_buffer
	if PyObject_GetBuffer(ts, arg, &view, PyBUF_SIMPLE) != 0 {
		return NULL
	}
	if !sqliteCheckBlob(ts, self) {
		PyBuffer_Release(ts, &view)
		return NULL
	}
	data := append([]byte(nil), view.Buf[:view.Len]...)
	PyBuffer_Release(ts, &view)
	if sqliteBlobInnerWrite(ts, self, data, self.offset) < 0 {
		return NULL
	}
	self.offset += len(data)
	return Py_None
}

func sqliteBlobSeek(ts *ThreadState, selfV Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "seek", len(args), 1, 2) {
		return NULL
	}
	self := sqliteBlobCAST(selfV)
	offset := PyLong_AsInt(ts, args[0])
	if offset == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	origin := 0
	if len(args) == 2 {
		origin = PyLong_AsInt(ts, args[1])
		if origin == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if !sqliteCheckBlob(ts, self) {
		return NULL
	}
	blobLen := int(sqlite3.Xsqlite3_blob_bytes(sqliteThreadTLS(ts), self.blob))
	switch origin {
	case 0:
	case 1:
		if offset > mathMaxInt32-self.offset {
			PyErr_SetString(ts, PyExc_OverflowError, "seek offset results in overflow")
			return NULL
		}
		offset += self.offset
	case 2:
		if offset > mathMaxInt32-blobLen {
			PyErr_SetString(ts, PyExc_OverflowError, "seek offset results in overflow")
			return NULL
		}
		offset += blobLen
	default:
		PyErr_SetString(ts, PyExc_ValueError,
			"'origin' should be os.SEEK_SET, os.SEEK_CUR, or os.SEEK_END")
		return NULL
	}
	if offset < 0 || offset > blobLen {
		PyErr_SetString(ts, PyExc_ValueError, "offset out of blob range")
		return NULL
	}
	self.offset = offset
	return Py_None
}

func sqliteBlobTell(ts *ThreadState, selfV Value) Value {
	self := sqliteBlobCAST(selfV)
	if !sqliteCheckBlob(ts, self) {
		return NULL
	}
	return MakeInt(int64(self.offset))
}

func sqliteBlobEnter(ts *ThreadState, selfV Value) Value {
	self := sqliteBlobCAST(selfV)
	if !sqliteCheckBlob(ts, self) {
		return NULL
	}
	return selfV
}

func sqliteBlobExit(ts *ThreadState, selfV Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "__exit__", len(args), 3, 3) {
		return NULL
	}
	self := sqliteBlobCAST(selfV)
	if !sqliteCheckBlob(ts, self) {
		return NULL
	}
	if !sqliteBlobCloseHeld(ts, self) {
		return NULL
	}
	return Py_False
}

func sqliteBlobLength(ts *ThreadState, op Value) int {
	self := sqliteBlobCAST(op)
	if !sqliteCheckBlob(ts, self) {
		return -1
	}
	return int(sqlite3.Xsqlite3_blob_bytes(sqliteThreadTLS(ts), self.blob))
}

func sqliteBlobSubscriptIndex(ts *ThreadState, self *sqliteBlob, item Value) int {
	i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)
	if i == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	blobLen := int(sqlite3.Xsqlite3_blob_bytes(sqliteThreadTLS(ts), self.blob))
	if i < 0 {
		i += blobLen
	}
	if i < 0 || i >= blobLen {
		PyErr_SetString(ts, PyExc_IndexError, "Blob index out of range")
		return -1
	}
	return i
}

func sqliteBlobSliceInfo(ts *ThreadState, self *sqliteBlob, item Value, start, stop, step, slicelen *int) int {
	if PySlice_Unpack(ts, item, start, stop, step) < 0 {
		return -1
	}
	length := int(sqlite3.Xsqlite3_blob_bytes(sqliteThreadTLS(ts), self.blob))
	*slicelen = PySlice_AdjustIndices(length, start, stop, *step)
	return 0
}

func sqliteBlobSubscriptSlice(ts *ThreadState, self *sqliteBlob, item Value) Value {
	var start, stop, step, length int
	if sqliteBlobSliceInfo(ts, self, item, &start, &stop, &step, &length) < 0 {
		return NULL
	}
	if length == 0 {
		return PyBytes_FromStringAndSize("")
	}
	if step < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Blob doesn't support slices with a negative step")
		return NULL
	}
	if step == 1 {
		return sqliteBlobReadMultiple(ts, self, length, start)
	}
	blob := sqliteBlobReadMultiple(ts, self, stop-start, start)
	if blob.IsNULL() {
		return NULL
	}
	src := PyBytes_AS_STRING(blob)
	out := make([]byte, length)
	for i, j := 0, 0; i < length; i, j = i+1, j+step {
		out[i] = src[j]
	}
	return PyBytes_FromStringAndSize(string(out))
}

func sqliteBlobSubscript(ts *ThreadState, op, item Value) Value {
	self := sqliteBlobCAST(op)
	if !sqliteCheckBlob(ts, self) {
		return NULL
	}
	if PyIndex_Check(item) {
		i := sqliteBlobSubscriptIndex(ts, self, item)
		if i < 0 {
			return NULL
		}
		return sqliteBlobReadSingle(ts, self, i)
	}
	if PySlice_Check(item) {
		return sqliteBlobSubscriptSlice(ts, self, item)
	}
	PyErr_SetString(ts, PyExc_TypeError, "Blob indices must be integers")
	return NULL
}

func sqliteBlobAssSubscriptIndex(ts *ThreadState, self *sqliteBlob, item, value Value) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "Blob doesn't support item deletion")
		return -1
	}
	if !PyLong_Check(value) {
		PyErr_Format(ts, PyExc_TypeError,
			"'%s' object cannot be interpreted as an integer", Py_TYPE(value).TpName)
		return -1
	}
	i := sqliteBlobSubscriptIndex(ts, self, item)
	if i < 0 {
		return -1
	}
	val := PyLong_AsLong(ts, value)
	if val == -1 && PyErr_Occurred(ts) != nil {
		PyErr_Clear(ts)
		val = -1
	}
	if val < 0 || val > 255 {
		PyErr_SetString(ts, PyExc_ValueError, "byte must be in range(0, 256)")
		return -1
	}
	return sqliteBlobInnerWrite(ts, self, []byte{byte(val)}, i)
}

func sqliteBlobAssSubscriptSlice(ts *ThreadState, self *sqliteBlob, item, value Value) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "Blob doesn't support slice deletion")
		return -1
	}
	var start, stop, step, length int
	if sqliteBlobSliceInfo(ts, self, item, &start, &stop, &step, &length) < 0 {
		return -1
	}
	var view Py_buffer
	if PyObject_GetBuffer(ts, value, &view, PyBUF_SIMPLE) < 0 {
		return -1
	}
	data := append([]byte(nil), view.Buf[:view.Len]...)
	PyBuffer_Release(ts, &view)
	if len(data) != length {
		PyErr_SetString(ts, PyExc_IndexError, "Blob slice assignment is wrong size")
		return -1
	}
	if length == 0 {
		return 0
	}
	if step < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Blob doesn't support slices with a negative step")
		return -1
	}
	if step == 1 {
		return sqliteBlobInnerWrite(ts, self, data, start)
	}
	/* Read the affected region, patch it and write it back. */
	size := stop - start
	if size <= 0 {
		/* start > stop for a negative step; see gh-150449. */
		PyErr_SetString(ts, PyExc_ValueError, "size must be >= 0")
		return -1
	}
	blob := sqliteBlobReadMultiple(ts, self, size, start)
	if blob.IsNULL() {
		return -1
	}
	buf := []byte(PyBytes_AS_STRING(blob))
	for i, j := 0, 0; i < length; i, j = i+1, j+step {
		buf[j] = data[i]
	}
	return sqliteBlobInnerWrite(ts, self, buf, start)
}

func sqliteBlobAssSubscript(ts *ThreadState, op, item, value Value) int {
	self := sqliteBlobCAST(op)
	if !sqliteCheckBlob(ts, self) {
		return -1
	}
	if PyIndex_Check(item) {
		return sqliteBlobAssSubscriptIndex(ts, self, item, value)
	}
	if PySlice_Check(item) {
		return sqliteBlobAssSubscriptSlice(ts, self, item, value)
	}
	PyErr_SetString(ts, PyExc_TypeError, "Blob indices must be integers")
	return -1
}

// sqliteBlobCloseHeld closes self, whose connection is open. It returns false with
// an exception, and self stays open, when the wait for another thread ended
// (sqliteHold). Another thread that closes self meanwhile leaves the handle to this
// one: after a second __init__ of the connection the handle alone keeps self.db.
func sqliteBlobCloseHeld(ts *ThreadState, self *sqliteBlob) bool {
	if ts.cancel != nil && self.blob != 0 {
		sqliteUseDB(self.connection)
		defer sqliteUnuseDB(ts, self.connection)
		sqliteUseBlob(self.sqliteBlobHandle)
		held, ok := sqliteHold(ts, self.db)
		if !ok {
			sqliteUnuseBlob(ts, self.sqliteBlobHandle)
			return false
		}
		if self.db == self.connection.db { // which stays open until the end of the use
			defer held.letGo()
		} else {
			held.letGo()
		}
		sqliteUnuseBlob(ts, self.sqliteBlobHandle)
	}
	sqliteCloseBlob(ts, self.sqliteBlobHandle)
	return true
}

func sqliteBlobClose(ts *ThreadState, selfV Value) Value {
	self := sqliteBlobCAST(selfV)
	if !sqliteCheckConnection(ts, self.connection) || !sqliteCheckThread(ts, self.connection) {
		return NULL
	}
	if !sqliteBlobCloseHeld(ts, self) {
		return NULL
	}
	return Py_None
}

var sqliteBlobMethods = []PyMethodDef{
	{MlName: "close", MlMeth: methNoargs(sqliteBlobClose), MlFlags: METH_NOARGS, MlDoc: "close($self, /)\n--\n\nClose the blob."},
	{MlName: "__enter__", MlMeth: methNoargs(sqliteBlobEnter), MlFlags: METH_NOARGS, MlDoc: "__enter__($self, /)\n--\n\nBlob context manager enter."},
	{MlName: "__exit__", MlMeth: methFastcall(sqliteBlobExit), MlFlags: METH_FASTCALL, MlDoc: "__exit__($self, type, val, tb, /)\n--\n\nBlob context manager exit."},
	{MlName: "read", MlMeth: methFastcall(sqliteBlobRead), MlFlags: METH_FASTCALL, MlDoc: "read($self, length=-1, /)\n--\n\nRead data at the current offset position.\n\n  length\n    Read length in bytes.\n\nIf the end of the blob is reached, the data up to end of file will\nbe returned.  When length is not specified, or is negative,\nBlob.read() will read until the end of the blob."},
	{MlName: "seek", MlMeth: methFastcall(sqliteBlobSeek), MlFlags: METH_FASTCALL, MlDoc: "seek($self, offset, origin=0, /)\n--\n\nSet the current access position to offset.\n\nThe origin argument defaults to os.SEEK_SET (absolute blob\npositioning).  Other values for origin are os.SEEK_CUR (seek\nrelative to the current position) and os.SEEK_END (seek relative to\nthe blob's end)."},
	{MlName: "tell", MlMeth: methNoargs(sqliteBlobTell), MlFlags: METH_NOARGS, MlDoc: "tell($self, /)\n--\n\nReturn the current access position for the blob."},
	{MlName: "write", MlMeth: methO(sqliteBlobWrite), MlFlags: METH_O, MlDoc: "write($self, data, /)\n--\n\nWrite data at the current offset.\n\nThis function cannot change the blob length.  Writing beyond the end\nof the blob will result in an exception being raised."},
}

func sqliteBlobOpenImpl(ts *ThreadState, self *sqliteConnection, table, col string, rowid int64, readonly int, name string) Value {
	if !sqliteCheckThread(ts, self) || !sqliteCheckConnection(ts, self) ||
		!sqliteCheckNoTarget(ts, self) { // orochi: sqlite3guard.go
		return NULL
	}
	db := sqliteUseDB(self)
	defer sqliteUnuseDB(ts, self)
	if !sqliteSettleReads(ts, self) { // orochi: sqlite3dropped.go
		return NULL
	}
	tls := sqliteThreadTLS(ts)
	zdb := sqliteCString(tls, name)
	ztable := sqliteCString(tls, table)
	zcol := sqliteCString(tls, col)
	wr := int32(1)
	if readonly != 0 {
		wr = 0
	}
	out := tls.Alloc(sqlitePtrBytes)
	rc := sqliteRetry(ts, self, db, 0, func(tls *libc.TLS) int32 {
		return sqlite3.Xsqlite3_blob_open(tls, db, zdb, ztable, zcol, rowid, wr, out)
	})
	blob := sqliteLoadPtr(out)
	tls.Free(sqlitePtrBytes)
	libc.Xfree(tls, zdb)
	libc.Xfree(tls, ztable)
	libc.Xfree(tls, zcol)
	if self.db != db {
		// orochi: another thread, or a finalizer, closed the connection.
		if rc == sqlite3.SQLITE_OK {
			sqliteCloseBlobHandle(ts, blob, db, true)
			if PyErr_Occurred(ts) == nil {
				sqliteSetErrorFromCode(ts, self.state, tls, sqlite3.SQLITE_MISUSE)
			}
			return NULL
		}
		sqliteSetErrorOfCall(ts, self, tls, db, rc)
		return NULL
	}
	if rc == sqliteRefused {
		return NULL
	}
	if rc != sqlite3.SQLITE_OK && _PyThreadState_CheckCancel(ts) != 0 {
		// orochi: the cancellation of the Run ended the call, whose code is
		// SQLITE_ERROR when it was reading the schema.
		return NULL
	}
	if rc == sqlite3.SQLITE_MISUSE {
		sqliteSetErrorFromCode(ts, self.state, tls, rc)
		return NULL
	}
	if rc != sqlite3.SQLITE_OK {
		sqliteSetErrorFromCall(ts, self.state, tls, db, rc)
		return NULL
	}
	v := PyType_GenericAlloc(ts, self.state.BlobType, 0)
	obj := sqliteBlobCAST(v)
	obj.connection = self
	obj.sqliteBlobHandle = &sqliteBlobHandle{blob: blob, db: db, con: weak.Make(self), stmts: self.stmts}
	obj.offset = 0
	sqliteOnCollect(ts, v, 1, nil, sqliteBlobCollected, obj.sqliteBlobHandle)
	// orochi: sqlite3dropped.go.
	self.state.blobs.add(ts, self.state, sqliteHandle{obj: weak.Make(v.O), blob: obj.sqliteBlobHandle})
	weakref := PyWeakref_NewRef(ts, v, NULL)
	if weakref.IsNULL() || PyList_Append(ts, self.blobs, weakref) < 0 {
		sqliteCloseBlob(ts, obj.sqliteBlobHandle)
		return NULL
	}
	return v
}

var sqliteBlobOpenParser = _PyArg_Parser{keywords: []string{"", "", "", "readonly", "name"}, fname: "blobopen"}

func sqliteConnectionBlobopen(ts *ThreadState, selfV Value, args []Value, kwnames *TupleObject) Value {
	self := sqliteConnectionCAST(selfV)
	var buf [5]Value
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &sqliteBlobOpenParser, 3, 3, 0, false, buf[:])
	if unpacked == nil {
		return NULL
	}
	unpacked = sqliteFixedArgs(unpacked, buf[:])
	for i := 0; i < 2; i++ {
		if !PyUnicode_Check(unpacked[i]) {
			_PyArg_BadArgument(ts, "blobopen", []string{"argument 1", "argument 2"}[i], "str", unpacked[i])
			return NULL
		}
	}
	table, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(unpacked[0]))
	if !ok {
		return NULL
	}
	if strings.IndexByte(table, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	col, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(unpacked[1]))
	if !ok {
		return NULL
	}
	if strings.IndexByte(col, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	if !PyLong_Check(unpacked[2]) {
		PyErr_SetString(ts, PyExc_TypeError, "expected 'int'")
		return NULL
	}
	rowid := sqliteLongAsInt64(ts, unpacked[2])
	if rowid == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	readonly := 0
	if !unpacked[3].IsNULL() {
		readonly = PyObject_IsTrue(ts, unpacked[3])
		if readonly < 0 {
			return NULL
		}
	}
	name := "main"
	if !unpacked[4].IsNULL() {
		if !PyUnicode_Check(unpacked[4]) {
			_PyArg_BadArgument(ts, "blobopen", "argument 'name'", "str", unpacked[4])
			return NULL
		}
		var ok bool
		name, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(unpacked[4]))
		if !ok {
			return NULL
		}
		if strings.IndexByte(name, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return NULL
		}
	}
	return sqliteBlobOpenImpl(ts, self, table, col, rowid, readonly, name)
}

var sqliteBlob_slots = TypeSlots{
	PyMappingMethods: PyMappingMethods{
		MpLength:       sqliteBlobLength,
		MpSubscript:    sqliteBlobSubscript,
		MpAssSubscript: sqliteBlobAssSubscript,
	},
}

func init() {
	sqliteBlobType = TypeObject{
		TpName:           "sqlite3.Blob",
		specSlots:        true,
		TpBasicsize:      48,
		TpMethods:        sqliteBlobMethods,
		TpWeaklistoffset: 40,
		TypeSlots:        &sqliteBlob_slots,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		layout: layoutOfWeak(0, func(b *sqliteBlob) **weakrefList { return &b.weakreflist }),
	}
}
