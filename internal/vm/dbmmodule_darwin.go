/* DBM module using dictionary interface */

// The _dbm module: Modules/_dbmmodule.c of CPython 3.15.3 with its Argument
// Clinic code (clinic/_dbmmodule.c.h).
//
// orochi:
//   - The module is there on macOS only, where the functions of <ndbm.h> are
//     libSystem's (over the hash files of Berkeley DB, "name.db"). On linux
//     they would be those of a library that orochi does not have.
//   - dbm_dealloc closes the database, which writes what it has not written
//     yet. Here that is a release that Go's collector queues once the object
//     is unreachable (finalize.go), and what is still open when the
//     interpreter ends is closed then (dbm_fini).
//   - The GIL protects the objects, as the critical sections do in C.
//   - A sandboxed program cannot open a database: libSystem opens the files
//     by itself, past the sandbox.

package vm

import (
	"os"
	"runtime"
	"slices"
	"unsafe"
)

const which_dbm = "GNU gdbm"

type _dbm_state struct {
	dbm_type  *TypeObject
	dbm_error Value
}

func get_dbm_state(ts *ThreadState, module Value) *_dbm_state {
	return PyModule_GetState(ts, module).(*_dbm_state)
}

// dbm_handle holds a DBM pointer of libSystem, 0 once it is closed. The
// interpreter lists those that are open (dbm_interp_state).
type dbm_handle struct {
	db uintptr
}

// dbm_interp_state is the open databases of an interpreter.
type dbm_interp_state struct {
	open []*dbm_handle
}

// dbm_release closes h, with the GIL.
func dbm_release(ts *ThreadState, h *dbm_handle) {
	if h.db == 0 {
		return
	}
	dbm_close(h.db)
	h.db = 0
	st := &ts.interp.dbm
	if i := slices.Index(st.open, h); i >= 0 {
		st.open = slices.Delete(st.open, i, i+1)
	}
}

// dbm_fini closes the databases that are open at the end of the interpreter
// of ts, after its objects are finalized.
func dbm_fini(ts *ThreadState) {
	for _, h := range slices.Clone(ts.interp.dbm.open) {
		dbm_release(ts, h)
	}
}

type dbmobject struct {
	Object
	flags   int
	di_size int /* -1 means recompute */
	di_dbm  *dbm_handle
	state   *_dbm_state // PyType_GetModuleState(Py_TYPE(self))
}

func dbmobject_CAST(op Value) *dbmobject {
	return (*dbmobject)(unsafe.Pointer(op.O))
}

/* the functions of libSystem */

const (
	DBM_INSERT  = 0
	DBM_REPLACE = 1
)

// datum is a datum of libSystem: dptr points to memory of the database,
// good until its next call, or to a Go buffer for the time of a call.
type datum struct {
	dptr  uintptr
	dsize uintptr
}

// bytes copies the data of d.
func (d datum) bytes() string {
	if d.dsize == 0 {
		return ""
	}
	return string(unsafe.Slice(*(**byte)(unsafe.Pointer(&d.dptr)), d.dsize))
}

var (
	dbm_open_trampoline_addr     uintptr
	dbm_close_trampoline_addr    uintptr
	dbm_fetch_trampoline_addr    uintptr
	dbm_store_trampoline_addr    uintptr
	dbm_delete_trampoline_addr   uintptr
	dbm_firstkey_trampoline_addr uintptr
	dbm_nextkey_trampoline_addr  uintptr
	dbm_error_trampoline_addr    uintptr
	dbm_clearerr_trampoline_addr uintptr
)

//go:cgo_import_dynamic dbm_libc_dbm_open dbm_open "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic dbm_libc_dbm_close dbm_close "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic dbm_libc_dbm_fetch dbm_fetch "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic dbm_libc_dbm_store dbm_store "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic dbm_libc_dbm_delete dbm_delete "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic dbm_libc_dbm_firstkey dbm_firstkey "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic dbm_libc_dbm_nextkey dbm_nextkey "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic dbm_libc_dbm_error dbm_error "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic dbm_libc_dbm_clearerr dbm_clearerr "/usr/lib/libSystem.B.dylib"

// dbm_buffer returns a copy of s that is never empty.
func dbm_buffer(s string) []byte {
	return append([]byte(s), 0)
}

func dbm_open(file string, flags, mode int) (uintptr, error) {
	buf := dbm_buffer(file)
	r, _, errno := posix_syscallPtr(dbm_open_trampoline_addr, uintptr(unsafe.Pointer(&buf[0])), uintptr(flags), uintptr(mode))
	runtime.KeepAlive(buf)
	if r == 0 {
		return 0, errno
	}
	return r, nil
}

func dbm_close(db uintptr) {
	posix_syscall(dbm_close_trampoline_addr, db, 0, 0)
}

func dbm_fetch(db uintptr, key string) datum {
	buf := dbm_buffer(key)
	r1, r2, _ := posix_syscall(dbm_fetch_trampoline_addr, db, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(key)))
	runtime.KeepAlive(buf)
	return datum{r1, r2}
}

func dbm_store(db uintptr, key, content string, flags int) int {
	kbuf, cbuf := dbm_buffer(key), dbm_buffer(content)
	r, _, _ := posix_syscall6(dbm_store_trampoline_addr, db,
		uintptr(unsafe.Pointer(&kbuf[0])), uintptr(len(key)),
		uintptr(unsafe.Pointer(&cbuf[0])), uintptr(len(content)), uintptr(flags))
	runtime.KeepAlive(kbuf)
	runtime.KeepAlive(cbuf)
	return int(int32(r))
}

func dbm_delete(db uintptr, key string) int {
	buf := dbm_buffer(key)
	r, _, _ := posix_syscall(dbm_delete_trampoline_addr, db, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(key)))
	runtime.KeepAlive(buf)
	return int(int32(r))
}

func dbm_firstkey(db uintptr) datum {
	r1, r2, _ := posix_syscall(dbm_firstkey_trampoline_addr, db, 0, 0)
	return datum{r1, r2}
}

func dbm_nextkey(db uintptr) datum {
	r1, r2, _ := posix_syscall(dbm_nextkey_trampoline_addr, db, 0, 0)
	return datum{r1, r2}
}

func dbm_error(db uintptr) bool {
	r, _, _ := posix_syscall(dbm_error_trampoline_addr, db, 0, 0)
	return int32(r) != 0
}

func dbm_clearerr(db uintptr) {
	posix_syscall(dbm_clearerr_trampoline_addr, db, 0, 0)
}

// check_dbmobject_open returns the open database of v, or 0 with err set.
func check_dbmobject_open(ts *ThreadState, v *dbmobject) uintptr {
	if v.di_dbm.db == 0 {
		PyErr_SetString(ts, asType(v.state.dbm_error), "DBM object has already been closed")
	}
	return v.di_dbm.db
}

func newdbmobject(ts *ThreadState, state *_dbm_state, file string, flags, mode int) Value {
	/* See issue #19296 */
	db, err := dbm_open(file, flags, mode)
	if err != nil {
		return PyErr_SetFromErrnoWithFilenameObject(ts, asType(state.dbm_error), posix_errno(err),
			PyUnicode_DecodeFSDefault(ts, file))
	}
	dp := &dbmobject{
		Object:  Object{ObType: state.dbm_type},
		flags:   flags,
		di_size: -1,
		di_dbm:  &dbm_handle{db},
		state:   state,
	}
	ts.interp.dbm.open = append(ts.interp.dbm.open, dp.di_dbm)
	wi := interpreterWeakPointer(ts.interp)
	finalizerReleaseRegistered(ts)
	runtime.AddCleanup(dp, func(h *dbm_handle) {
		finalizerEnqueueRelease(wi, 0, actionNative, func(ts *ThreadState) { dbm_release(ts, h) })
	}, dp.di_dbm)
	return valueOf(dp)
}

/* Methods */

func dbm_length(ts *ThreadState, self Value) int {
	dp := dbmobject_CAST(self)
	db := check_dbmobject_open(ts, dp)
	if db == 0 {
		return -1
	}
	if dp.di_size < 0 {
		size := 0
		for key := dbm_firstkey(db); key.dptr != 0; key = dbm_nextkey(db) {
			size++
		}
		dp.di_size = size
	}
	return dp.di_size
}

func dbm_bool(ts *ThreadState, self Value) int {
	dp := dbmobject_CAST(self)
	db := check_dbmobject_open(ts, dp)
	if db == 0 {
		return -1
	}

	if dp.di_size > 0 {
		/* Known non-zero size. */
		return 1
	}
	if dp.di_size == 0 {
		/* Known zero size. */
		return 0
	}

	/* Unknown size.  Ensure DBM object has an entry. */
	key := dbm_firstkey(db)
	if key.dptr == 0 {
		/* Empty. Cache this fact. */
		dp.di_size = 0
		return 0
	}
	/* Non-empty. Don't cache the length since we don't know. */
	return 1
}

func dbm_subscript(ts *ThreadState, self, key Value) Value {
	dp := dbmobject_CAST(self)
	var krec string
	var tmp_size int
	if !PyArg_Parse(ts, key, "s#", &krec, &tmp_size) {
		return NULL
	}

	db := check_dbmobject_open(ts, dp)
	if db == 0 {
		return NULL
	}
	drec := dbm_fetch(db, krec)
	if drec.dptr == 0 {
		PyErr_SetObject(ts, PyExc_KeyError, key)
		return NULL
	}
	if dbm_error(db) {
		dbm_clearerr(db)
		PyErr_SetString(ts, asType(dp.state.dbm_error), "")
		return NULL
	}
	return PyBytes_FromStringAndSize(drec.bytes())
}

func dbm_ass_sub(ts *ThreadState, self, v, w Value) int {
	dp := dbmobject_CAST(self)
	var krec, drec string
	var tmp_size int

	if !PyArg_Parse(ts, v, "s#", &krec, &tmp_size) {
		PyErr_SetString(ts, PyExc_TypeError,
			"dbm mappings have bytes or string keys only")
		return -1
	}
	db := check_dbmobject_open(ts, dp)
	if db == 0 {
		return -1
	}
	dbm_error_type := asType(dp.state.dbm_error)
	dp.di_size = -1
	if w.IsNULL() {
		if dbm_delete(db, krec) < 0 {
			dbm_clearerr(db)
			/* we might get a failure for reasons like file corrupted,
			   but we are not able to distinguish it */
			if dp.flags&os.O_RDWR != 0 {
				PyErr_SetObject(ts, PyExc_KeyError, v)
			} else {
				PyErr_SetString(ts, dbm_error_type, "cannot delete item from database")
			}
			return -1
		}
	} else {
		if !PyArg_Parse(ts, w, "s#", &drec, &tmp_size) {
			PyErr_SetString(ts, PyExc_TypeError,
				"dbm mappings have bytes or string elements only")
			return -1
		}
		// orochi: the conversion of w may have closed the database.
		db = check_dbmobject_open(ts, dp)
		if db == 0 {
			return -1
		}
		if dbm_store(db, krec, drec, DBM_REPLACE) < 0 {
			dbm_clearerr(db)
			PyErr_SetString(ts, dbm_error_type,
				"cannot add item to database")
			return -1
		}
	}
	if dbm_error(db) {
		dbm_clearerr(db)
		PyErr_SetString(ts, dbm_error_type, "")
		return -1
	}
	return 0
}

func _dbm_dbm_close(ts *ThreadState, self Value) Value {
	dbm_release(ts, dbmobject_CAST(self).di_dbm)
	return Py_None
}

func _dbm_dbm_keys(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "keys() takes no arguments")
		return NULL
	}
	db := check_dbmobject_open(ts, dbmobject_CAST(self))
	if db == 0 {
		return NULL
	}
	var v []Value
	for key := dbm_firstkey(db); key.dptr != 0; key = dbm_nextkey(db) {
		v = append(v, PyBytes_FromStringAndSize(key.bytes()))
	}
	return listFromSlice(v).value()
}

func dbm_contains(ts *ThreadState, self, arg Value) int {
	dp := dbmobject_CAST(self)
	db := check_dbmobject_open(ts, dp)
	if db == 0 {
		return -1
	}
	var key string
	if PyUnicode_Check(arg) {
		var ok bool
		key, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
		if !ok {
			return -1
		}
	} else if !PyBytes_Check(arg) {
		PyErr_Format(ts, PyExc_TypeError,
			"dbm key must be bytes or string, not %.100s",
			Py_TYPE(arg).TpName)
		return -1
	} else {
		key = PyBytes_AS_STRING(arg)
	}
	if dbm_fetch(db, key).dptr != 0 {
		return 1
	}
	return 0
}

func _dbm_dbm_get(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var key string
	var key_length int
	default_value := Py_None
	if !PyArg_ParseArrayAndKeywords(ts, args, builtinNargs(args, kwnames), kwnames, "s#|O:get", []string{"", ""},
		&key, &key_length, &default_value) {
		return NULL
	}
	db := check_dbmobject_open(ts, dbmobject_CAST(self))
	if db == 0 {
		return NULL
	}
	val := dbm_fetch(db, key)
	if val.dptr != 0 {
		return PyBytes_FromStringAndSize(val.bytes())
	}

	return default_value
}

func _dbm_dbm_setdefault(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	dp := dbmobject_CAST(self)
	var key, content string
	var key_length, tmp_size int
	default_value := NULL
	if !PyArg_ParseArrayAndKeywords(ts, args, builtinNargs(args, kwnames), kwnames, "s#|O:setdefault", []string{"", ""},
		&key, &key_length, &default_value) {
		return NULL
	}
	db := check_dbmobject_open(ts, dp)
	if db == 0 {
		return NULL
	}
	val := dbm_fetch(db, key)
	if val.dptr != 0 {
		return PyBytes_FromStringAndSize(val.bytes())
	}
	if default_value.IsNULL() {
		default_value = PyBytes_FromStringAndSize("")
	} else {
		if !PyArg_Parse(ts, default_value, "s#", &content, &tmp_size) {
			PyErr_SetString(ts, PyExc_TypeError,
				"dbm mappings have bytes or string elements only")
			return NULL
		}
		// orochi: the conversion may have closed the database.
		db = check_dbmobject_open(ts, dp)
		if db == 0 {
			return NULL
		}
	}
	if dbm_store(db, key, content, DBM_INSERT) < 0 {
		dbm_clearerr(db)
		PyErr_SetString(ts, asType(dp.state.dbm_error), "cannot add item to database")
		return NULL
	}
	return default_value
}

func _dbm_dbm_clear(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "clear() takes no arguments")
		return NULL
	}
	dp := dbmobject_CAST(self)
	db := check_dbmobject_open(ts, dp)
	if db == 0 {
		return NULL
	}
	// Invalidate cache
	dp.di_size = -1
	for {
		key := dbm_firstkey(db)
		if key.dptr == 0 {
			break
		}
		if dbm_delete(db, key.bytes()) < 0 {
			dbm_clearerr(db)
			PyErr_SetString(ts, asType(dp.state.dbm_error), "cannot delete item from database")
			return NULL
		}
	}
	return Py_None
}

func dbm__enter__(ts *ThreadState, self Value) Value {
	return self
}

func dbm__exit__(ts *ThreadState, self Value, args *TupleObject) Value {
	return _dbm_dbm_close(ts, self)
}

var dbm_methods = []PyMethodDef{
	{MlName: "close", MlMeth: methNoargs(_dbm_dbm_close), MlFlags: METH_NOARGS,
		MlDoc: "close($self, /)\n" +
			"--\n" +
			"\n" +
			"Close the database."},
	{MlName: "keys", MlMeth: methMethod(_dbm_dbm_keys), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "keys($self, /)\n" +
			"--\n" +
			"\n" +
			"Return a list of all keys in the database."},
	{MlName: "get", MlMeth: methMethod(_dbm_dbm_get), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "get($self, key, default=None, /)\n" +
			"--\n" +
			"\n" +
			"Return the value for key if present, otherwise default."},
	{MlName: "setdefault", MlMeth: methMethod(_dbm_dbm_setdefault), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "setdefault($self, key, default=b'', /)\n" +
			"--\n" +
			"\n" +
			"Return the value for key if present, otherwise default.\n" +
			"\n" +
			"If key is not in the database, it is inserted with default as the\n" +
			"value."},
	{MlName: "clear", MlMeth: methMethod(_dbm_dbm_clear), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "clear($self, /)\n" +
			"--\n" +
			"\n" +
			"Remove all items from the database."},
	{MlName: "__enter__", MlMeth: methNoargs(dbm__enter__), MlFlags: METH_NOARGS},
	{MlName: "__exit__", MlMeth: methVarargs(dbm__exit__), MlFlags: METH_VARARGS},
}

var dbmtype_spec = PyType_Spec{
	name:      "_dbm.dbm",
	basicsize: 32, // sizeof(dbmobject)
	flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
		Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
	layout: layoutOf[dbmobject](0),
	slots: func(t *TypeObject) {
		t.TpMethods = dbm_methods
		t.OwnSlots().SqContains = dbm_contains
		t.OwnSlots().MpLength = dbm_length
		t.OwnSlots().MpSubscript = dbm_subscript
		t.OwnSlots().MpAssSubscript = dbm_ass_sub
		t.OwnSlots().NbBool = dbm_bool
	},
}

/* ----------------------------------------------------------------- */

const dbmopen__doc__ = "open($module, filename, flags='r', mode=0o666, /)\n" +
	"--\n" +
	"\n" +
	"Return a database object.\n" +
	"\n" +
	"  filename\n" +
	"    The filename to open.\n" +
	"  flags\n" +
	"    How to open the file.  \"r\" for reading, \"w\" for writing, etc.\n" +
	"  mode\n" +
	"    If creating a new file, the mode bits for the new file\n" +
	"    (e.g. os.O_RDWR)."

func dbmopen(ts *ThreadState, module Value, args []Value) Value {
	flags := "r"
	mode := 438
	if !_PyArg_CheckPositional(ts, "open", len(args), 1, 3) {
		return NULL
	}
	if len(args) >= 2 {
		if !PyUnicode_Check(args[1]) {
			_PyArg_BadArgument(ts, "open", "argument 2", "str", args[1])
			return NULL
		}
		var ok bool
		flags, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1]))
		if !ok {
			return NULL
		}
		if strlen(flags) != len(flags) {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return NULL
		}
	}
	if len(args) >= 3 {
		mode = PyLong_AsInt(ts, args[2])
		if mode == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return dbmopen_impl(ts, module, args[0], flags, mode)
}

func dbmopen_impl(ts *ThreadState, module, filename Value, flags string, mode int) Value {
	var iflags int
	state := get_dbm_state(ts, module)
	switch flags {
	case "r":
		iflags = os.O_RDONLY
	case "w":
		iflags = os.O_RDWR
	case "rw":
		/* Backward compatibility */
		iflags = os.O_RDWR | os.O_CREATE
	case "c":
		iflags = os.O_RDWR | os.O_CREATE
	case "n":
		iflags = os.O_RDWR | os.O_CREATE | os.O_TRUNC
	default:
		PyErr_SetString(ts, asType(state.dbm_error),
			"arg 2 to open should be 'r', 'w', 'c', or 'n'")
		return NULL
	}

	var filenamebytes Value
	if PyUnicode_FSConverter(ts, filename, &filenamebytes) == 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: see the top of the file.
		return sandboxForbid(ts)
	}

	return newdbmobject(ts, state, PyBytes_AS_STRING(filenamebytes), iflags, mode)
}

var dbmmodule_methods = []PyMethodDef{
	{MlName: "open", MlMeth: methFastcall(dbmopen), MlFlags: METH_FASTCALL, MlDoc: dbmopen__doc__},
}

func _dbm_exec(ts *ThreadState, module Value) int {
	state := &_dbm_state{}
	PyModule_SetState(module, state)
	state.dbm_type = PyType_FromModuleAndSpec(ts, module, &dbmtype_spec, nil)
	if state.dbm_type == nil {
		return -1
	}
	state.dbm_error = PyErr_NewException(ts, "_dbm.error", typeValue(PyExc_OSError), nil)
	if state.dbm_error.IsNULL() {
		return -1
	}
	if PyModule_AddStringConstant(ts, module, "library", which_dbm) < 0 {
		return -1
	}
	if PyModule_AddType(ts, module, asType(state.dbm_error)) < 0 {
		return -1
	}
	return 0
}

var _dbmmodule = PyModuleDef{
	MName:    "_dbm",
	MMethods: dbmmodule_methods,
	MExec:    _dbm_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__dbm makes the _dbm module.
func PyInit__dbm(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_dbmmodule)
}

func init() {
	PyImport_AppendInittab("_dbm", PyInit__dbm)
}
