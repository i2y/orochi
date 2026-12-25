// Translates Python/crossinterp_data_lookup.h of CPython 3.15.3 with the
// declarations of Include/internal/pycore_crossinterp_data_registry.h: the
// registry of the types whose objects make cross-interpreter data, and the
// data of the builtin types it registers (None, int, bytes, str, bool,
// float and tuple), of code objects and of functions.
//
// orochi: how this differs from CPython:
//   - A registry entry of a heap type holds the type through its weak
//     reference only: C's cls pointer, which may dangle once the type is
//     freed, would keep the type alive in Go. The global registry's static
//     types are held by cls.
//   - The data of a str is its kind and a view of its code units (the Go
//     string of the str, which is not written once the str is made, so that
//     another interpreter reads it while the owning one runs); the data of
//     bytes is the Go string of the bytes object, which is not written
//     either. The new object is made from them in the other interpreter, as
//     C's are.
//   - C's _PyXIData_InitWithSize allocates the data with PyMem_RawCalloc;
//     here the caller passes the Go value of the data (see crossinterp.go).
//     _PyBytes_GetXIDataWrapped takes the data, a pointer to a struct whose
//     first field is _PyBytes_data_t, for C's size.
//   - The global registry is the run's (_PyRuntimeState.xi), as C's is the
//     runtime's.

package vm

import "sync"

// dlcontext_t is the pair of registries that a lookup uses: the run's,
// of the static types, and the interpreter's, of the heap types.
type dlcontext_t struct {
	global *_PyXIData_lookup_t
	local  *_PyXIData_lookup_t
}

// _PyXIData_regitem_t is an entry of a registry.
type _PyXIData_regitem_t struct {
	prev *_PyXIData_regitem_t
	next *_PyXIData_regitem_t
	// cls is the static type of the entry. orochi: nil for a heap type,
	// which weakref holds (see the top of the file).
	cls *TypeObject
	/* This is NULL for builtin types. */
	weakref  Value
	refcount int
	getdata  _PyXIData_getdata_t
}

// _PyXIData_registry_t is a registry of the types whose objects make
// cross-interpreter data.
type _PyXIData_registry_t struct {
	global      bool /* builtin types or heap types */
	initialized bool
	mutex       sync.Mutex
	head        *_PyXIData_regitem_t
}

// _PyXIData_lookup_t is the lookup state of the run or of an interpreter.
type _PyXIData_lookup_t struct {
	// XXX Remove this field once we have a tp_* slot.
	registry _PyXIData_registry_t
}

/* used in crossinterp.c */

func xid_lookup_init(state *_PyXIData_lookup_t) {
	_xidregistry_init(&state.registry)
}

func xid_lookup_fini(state *_PyXIData_lookup_t) {
	_xidregistry_fini(&state.registry)
}

func get_lookup_context(ts *ThreadState, res *dlcontext_t) int {
	global := _PyXI_GET_GLOBAL_STATE(ts.interp)
	local := _PyXI_GET_STATE(ts.interp)
	*res = dlcontext_t{
		global: &global.data_lookup,
		local:  &local.data_lookup,
	}
	return 0
}

func lookup_getdata(ctx *dlcontext_t, obj Value) _PyXIData_getdata_t {
	/* Cross-interpreter objects are looked up by exact match on the class.
	   We can reassess this policy when we move from a global registry to a
	   tp_* slot. */
	return _lookup_getdata_from_registry(ctx, obj)
}

/* exported API */

// _PyXIData_GetNotShareableErrorType returns the NotShareableError type of
// the interpreter of ts.
func _PyXIData_GetNotShareableErrorType(ts *ThreadState) Value {
	return get_notshareableerror_type(ts)
}

// _PyXIData_SetNotShareableError raises NotShareableError(msg).
func _PyXIData_SetNotShareableError(ts *ThreadState, msg string) {
	cause := NULL
	set_notshareableerror(ts, cause, true, msg)
}

// _PyXIData_FormatNotShareableError raises NotShareableError with the
// message that format makes of args.
func _PyXIData_FormatNotShareableError(ts *ThreadState, format string, args ...any) {
	cause := NULL
	format_notshareableerror_v(ts, cause, true, format, args)
}

// _PyXI_UnwrapNotShareableError replaces a raised NotShareableError with
// its cause, recording it in failure; it returns -1 when the exception is
// not a NotShareableError.
func _PyXI_UnwrapNotShareableError(ts *ThreadState, failure *_PyXI_failure) int {
	exctype := get_notshareableerror_type(ts)
	if !PyErr_ExceptionMatches(ts, asType(exctype)) {
		return -1
	}
	exc := PyErr_GetRaisedException(ts)
	if failure != nil {
		code := _PyXI_ERR_NOT_SHAREABLE
		if _PyXI_InitFailure(ts, failure, code, exc) < 0 {
			return -1
		}
	}
	cause := PyException_GetCause(exc)
	if !cause.IsNULL() {
		exc = cause
	}
	PyErr_SetRaisedException(ts, exc)
	return 0
}

// _PyXIData_Lookup returns the functions that make the cross-interpreter
// data of obj, which are nil when its type is not registered.
func _PyXIData_Lookup(ts *ThreadState, obj Value) _PyXIData_getdata_t {
	var ctx dlcontext_t
	if get_lookup_context(ts, &ctx) < 0 {
		return _PyXIData_getdata_t{}
	}
	return lookup_getdata(&ctx, obj)
}

/***********************************************/
/* a registry of {type -> _PyXIData_getdata_t} */
/***********************************************/

/* For now we use a global registry of shareable classes.
   An alternative would be to add a tp_* slot for a class's
   _PyXIData_getdata_t.  It would be simpler and more efficient. */

/* registry lifecycle */

func _xidregistry_init(registry *_PyXIData_registry_t) {
	if registry.initialized {
		return
	}
	registry.initialized = true

	if registry.global {
		// Registering the builtins is cheap so we don't bother doing it lazily.
		_register_builtins_for_crossinterpreter_data(registry)
	}
}

func _xidregistry_fini(registry *_PyXIData_registry_t) {
	if !registry.initialized {
		return
	}
	registry.initialized = false

	_xidregistry_clear(registry)
}

/* registry thread safety */

func _xidregistry_lock(registry *_PyXIData_registry_t) {
	if registry.global {
		registry.mutex.Lock()
	}
	// else: Within an interpreter we rely on the GIL instead of a separate lock.
}

func _xidregistry_unlock(registry *_PyXIData_registry_t) {
	if registry.global {
		registry.mutex.Unlock()
	}
}

/* accessing the registry */

func _get_xidregistry_for_type(ctx *dlcontext_t, cls *TypeObject) *_PyXIData_registry_t {
	if cls.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
		return &ctx.local.registry
	}
	return &ctx.global.registry
}

func _xidregistry_find_type(xidregistry *_PyXIData_registry_t, cls *TypeObject) *_PyXIData_regitem_t {
	cur := xidregistry.head
	for cur != nil {
		registered := cur.cls
		if !cur.weakref.IsNULL() {
			// cur is/was a heap type.
			ref := _PyWeakref_GET_REF(cur.weakref)
			if ref.IsNULL() {
				// The weakly ref'ed object was freed.
				cur = _xidregistry_remove_entry(xidregistry, cur)
				continue
			}
			registered = asType(ref)
		}
		if registered == cls {
			return cur
		}
		cur = cur.next
	}
	return nil
}

func _lookup_getdata_from_registry(ctx *dlcontext_t, obj Value) _PyXIData_getdata_t {
	cls := Py_TYPE(obj)

	xidregistry := _get_xidregistry_for_type(ctx, cls)
	_xidregistry_lock(xidregistry)
	defer _xidregistry_unlock(xidregistry)

	matched := _xidregistry_find_type(xidregistry, cls)
	var getdata _PyXIData_getdata_t
	if matched != nil {
		getdata = matched.getdata
	}
	return getdata
}

/* updating the registry */

func _xidregistry_add_type(ts *ThreadState, xidregistry *_PyXIData_registry_t,
	cls *TypeObject, getdata _PyXIData_getdata_t) int {
	newhead := &_PyXIData_regitem_t{
		refcount: 1,
		getdata:  getdata,
	}
	if cls.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
		// XXX Assign a callback to clear the entry from the registry?
		newhead.weakref = PyWeakref_NewRef(ts, typeValue(cls), NULL)
		if newhead.weakref.IsNULL() {
			return -1
		}
	} else {
		// orochi: only a static type is held here (see the top of the
		// file).
		newhead.cls = cls
	}
	newhead.next = xidregistry.head
	if newhead.next != nil {
		newhead.next.prev = newhead
	}
	xidregistry.head = newhead
	return 0
}

func _xidregistry_remove_entry(xidregistry *_PyXIData_registry_t, entry *_PyXIData_regitem_t) *_PyXIData_regitem_t {
	next := entry.next
	if entry.prev != nil {
		entry.prev.next = next
	} else {
		xidregistry.head = next
	}
	if next != nil {
		next.prev = entry.prev
	}
	return next
}

func _xidregistry_clear(xidregistry *_PyXIData_registry_t) {
	xidregistry.head = nil
}

// _PyXIData_RegisterClass registers getdata as the function that makes
// the cross-interpreter data of the objects of cls.
func _PyXIData_RegisterClass(ts *ThreadState, cls Value, getdata _PyXIData_getdata_t) int {
	if !PyType_Check(cls) {
		PyErr_Format(ts, PyExc_ValueError, "only classes may be registered")
		return -1
	}
	if getdata.basic == nil && getdata.fallback == nil {
		PyErr_Format(ts, PyExc_ValueError, "missing 'getdata' func")
		return -1
	}

	res := 0
	var ctx dlcontext_t
	if get_lookup_context(ts, &ctx) < 0 {
		return -1
	}
	t := asType(cls)
	xidregistry := _get_xidregistry_for_type(&ctx, t)
	_xidregistry_lock(xidregistry)
	defer _xidregistry_unlock(xidregistry)

	matched := _xidregistry_find_type(xidregistry, t)
	if matched != nil {
		matched.refcount += 1
	} else {
		res = _xidregistry_add_type(ts, xidregistry, t, getdata)
	}
	return res
}

// _PyXIData_UnregisterClass drops a registration of cls; it returns 1 when
// cls was registered, else 0.
func _PyXIData_UnregisterClass(ts *ThreadState, cls *TypeObject) int {
	res := 0
	var ctx dlcontext_t
	if get_lookup_context(ts, &ctx) < 0 {
		return -1
	}
	xidregistry := _get_xidregistry_for_type(&ctx, cls)
	_xidregistry_lock(xidregistry)
	defer _xidregistry_unlock(xidregistry)

	matched := _xidregistry_find_type(xidregistry, cls)
	if matched != nil {
		matched.refcount -= 1
		if matched.refcount == 0 {
			_xidregistry_remove_entry(xidregistry, matched)
		}
		res = 1
	}
	return res
}

/********************************************/
/* cross-interpreter data for builtin types */
/********************************************/

// bytes

// _PyBytes_data_t is the data of a bytes object. orochi: bytes holds the
// Go string of the object (C's pointer and length).
type _PyBytes_data_t struct {
	bytes string
}

// bytesDataHolder is the data of a wrapped bytes object
// (_PyBytes_GetXIDataWrapped), which starts with a _PyBytes_data_t.
type bytesDataHolder interface {
	bytesData() *_PyBytes_data_t
}

func (d *_PyBytes_data_t) bytesData() *_PyBytes_data_t { return d }

// _PyBytes_GetData fills data with the bytes of obj.
func _PyBytes_GetData(ts *ThreadState, obj Value, data *_PyBytes_data_t) int {
	if !PyBytes_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "expected bytes, got %R", obj)
		return -1
	}
	var bytes string
	var len int
	if PyBytes_AsStringAndSize(ts, obj, &bytes, &len) < 0 {
		return -1
	}
	*data = _PyBytes_data_t{
		bytes: bytes,
	}
	return 0
}

// _PyBytes_FromData returns a bytes object of data.
func _PyBytes_FromData(data *_PyBytes_data_t) Value {
	return PyBytes_FromStringAndSize(data.bytes)
}

// _PyBytes_FromXIData is the new_object function of the data of bytes.
func _PyBytes_FromXIData(ts *ThreadState, xidata *_PyXIData_t) Value {
	data := xidata.data.(bytesDataHolder).bytesData()
	return _PyBytes_FromData(data)
}

func _bytes_shared(ts *ThreadState, obj Value, data bytesDataHolder, newfunc xid_newobjfunc,
	xidata *_PyXIData_t) int {
	if _PyXIData_InitWithSize(xidata, ts.interp, data, obj, newfunc) < 0 {
		return -1
	}
	if _PyBytes_GetData(ts, obj, data.bytesData()) < 0 {
		_PyXIData_Clear(ts, ts.interp, xidata)
		return -1
	}
	return 0
}

// _PyBytes_GetXIData makes the cross-interpreter data of the bytes obj.
func _PyBytes_GetXIData(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	if !PyBytes_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "expected bytes, got %R", obj)
		return -1
	}
	return _bytes_shared(ts, obj, &_PyBytes_data_t{}, _PyBytes_FromXIData, xidata)
}

// _PyBytes_GetXIDataWrapped makes the cross-interpreter data of the bytes
// obj in data, a struct whose first field is the _PyBytes_data_t, with
// the new_object function newfunc. orochi: data stands for C's size.
func _PyBytes_GetXIDataWrapped(ts *ThreadState, obj Value, data bytesDataHolder,
	newfunc xid_newobjfunc, xidata *_PyXIData_t) *_PyBytes_data_t {
	if !PyBytes_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "expected bytes, got %R", obj)
		return nil
	}
	if newfunc == nil {
		if _, ok := data.(*_PyBytes_data_t); ok {
			PyErr_SetString(ts, PyExc_ValueError, "missing new_object func")
			return nil
		}
		newfunc = _PyBytes_FromXIData
	}
	if _bytes_shared(ts, obj, data, newfunc, xidata) < 0 {
		return nil
	}
	return data.bytesData()
}

// str

type _shared_str_data struct {
	kind int
	// buffer is the code units: a []uint8, []uint16 or []uint32 view of
	// the data of the str (see the top of the file).
	buffer any
	len    int
}

func _new_str_object(ts *ThreadState, xidata *_PyXIData_t) Value {
	shared := xidata.data.(*_shared_str_data)
	return PyUnicode_FromKindAndData(ts, shared.kind, shared.buffer)
}

func _str_shared(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	shared := &_shared_str_data{}
	if _PyXIData_InitWithSize(xidata, ts.interp, shared, obj, _new_str_object) < 0 {
		return -1
	}
	s := asStr(obj)
	shared.kind = PyUnicode_KIND(s)
	switch shared.kind {
	case PyUnicode_1BYTE_KIND:
		shared.buffer = PyUnicode_1BYTE_DATA(s)
	case PyUnicode_2BYTE_KIND:
		shared.buffer = PyUnicode_2BYTE_DATA(s)
	default:
		shared.buffer = PyUnicode_4BYTE_DATA(s)
	}
	shared.len = PyUnicode_GET_LENGTH(s)
	return 0
}

// int

func _new_long_object(ts *ThreadState, xidata *_PyXIData_t) Value {
	return PyLong_FromSsize_t(xidata.data.(int))
}

func _long_shared(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	/* Note that this means the size of shareable ints is bounded by
	 * sys.maxsize.  Hence on 32-bit architectures that is half the
	 * size of maximum shareable ints on 64-bit.
	 */
	value := PyLong_AsSsize_t(ts, obj)
	if value == -1 && PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			PyErr_SetString(ts, PyExc_OverflowError, "try sending as bytes")
		}
		return -1
	}
	_PyXIData_Init(xidata, ts.interp, value, NULL, _new_long_object)
	// xidata->obj and xidata->free remain NULL
	return 0
}

// float

func _new_float_object(ts *ThreadState, xidata *_PyXIData_t) Value {
	value_ptr := xidata.data.(*float64)
	return PyFloat_FromDouble(*value_ptr)
}

func _float_shared(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	shared := new(float64)
	if _PyXIData_InitWithSize(xidata, ts.interp, shared, NULL, _new_float_object) < 0 {
		return -1
	}
	*shared = PyFloat_AsDouble(ts, obj)
	return 0
}

// None

func _new_none_object(ts *ThreadState, xidata *_PyXIData_t) Value {
	// XXX Singleton refcounts are problematic across interpreters...
	return Py_None
}

func _none_shared(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	_PyXIData_Init(xidata, ts.interp, nil, NULL, _new_none_object)
	// xidata->data, xidata->obj and xidata->free remain NULL
	return 0
}

// bool

func _new_bool_object(ts *ThreadState, xidata *_PyXIData_t) Value {
	if xidata.data.(bool) {
		return Py_True
	}
	return Py_False
}

func _bool_shared(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	_PyXIData_Init(xidata, ts.interp, Is(obj, Py_True), NULL, _new_bool_object)
	// xidata->obj and xidata->free remain NULL
	return 0
}

// tuple

type _shared_tuple_data struct {
	len   int
	items []*_PyXIData_t
}

func _new_tuple_object(ts *ThreadState, xidata *_PyXIData_t) Value {
	shared := xidata.data.(*_shared_tuple_data)
	tuple := PyTuple_New(shared.len)

	for i := 0; i < shared.len; i++ {
		item := _PyXIData_NewObject(ts, shared.items[i])
		if item.IsNULL() {
			return NULL
		}
		tuple.ObItem[i] = item // PyTuple_SET_ITEM
	}
	return tuple.value()
}

func _tuple_shared_free(ts *ThreadState, data any) {
	shared := data.(*_shared_tuple_data)
	for i := 0; i < shared.len; i++ {
		if shared.items[i] != nil {
			_PyXIData_Release(ts, shared.items[i])
			shared.items[i] = nil
		}
	}
}

func _tuple_shared(ts *ThreadState, obj Value, fallback xidata_fallback_t, xidata *_PyXIData_t) int {
	t := asTuple(obj)
	shared := &_shared_tuple_data{len: PyTuple_GET_SIZE(t)}
	shared.items = make([]*_PyXIData_t, shared.len)

	for i := 0; i < shared.len; i++ {
		xidata_i := _PyXIData_New()
		item := PyTuple_GET_ITEM(t, i)

		res := -1
		if _Py_EnterRecursiveCallTstate(ts, " while sharing a tuple") == 0 {
			res = _PyObject_GetXIData(ts, item, fallback, xidata_i)
			_Py_LeaveRecursiveCallTstate(ts)
		}
		if res < 0 {
			_tuple_shared_free(ts, shared)
			return -1
		}
		shared.items[i] = xidata_i
	}
	_PyXIData_Init(xidata, ts.interp, shared, obj, _new_tuple_object)
	xidata.free = _tuple_shared_free // _PyXIData_SET_FREE
	return 0
}

// code

// _PyCode_FromXIData is the new_object function of the data of a code
// object.
func _PyCode_FromXIData(ts *ThreadState, xidata *_PyXIData_t) Value {
	return _PyMarshal_ReadObjectFromXIData(ts, xidata)
}

// _PyCode_GetXIData makes the cross-interpreter data of the code object
// obj (its marshal data).
func _PyCode_GetXIData(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	if !PyCode_Check(obj) {
		_PyXIData_FormatNotShareableError(ts, "expected code, got %R", obj)
		return -1
	}
	if _PyMarshal_GetXIData(ts, obj, xidata) < 0 {
		return -1
	}
	xidata.new_object = _PyCode_FromXIData // _PyXIData_SET_NEW_OBJECT
	return 0
}

// function

// _PyFunction_FromXIData is the new_object function of the data of a
// stateless function: a function of the unmarshalled code with the globals
// of __main__.
func _PyFunction_FromXIData(ts *ThreadState, xidata *_PyXIData_t) Value {
	// For now "stateless" functions are the only ones we must accommodate.

	code := _PyMarshal_ReadObjectFromXIData(ts, xidata)
	if code.IsNULL() {
		return NULL
	}
	// Create a new function.
	// For stateless functions (no globals) we use __main__ as __globals__,
	// just like we do for builtins like exec().
	globals := _PyEval_GetGlobalsFromRunningMain(ts) // borrowed
	if globals == nil {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		globals = asDict(PyDict_New())
	}
	if _PyEval_EnsureBuiltins(ts, globals.value(), nil) < 0 {
		return NULL
	}
	return PyFunction_New(ts, code, globals)
}

// _PyFunction_GetXIData makes the cross-interpreter data of the stateless
// function func (the marshal data of its code).
func _PyFunction_GetXIData(ts *ThreadState, fn Value, xidata *_PyXIData_t) int {
	if !PyFunction_Check(fn) {
		msg := "expected a function, got %R"
		format_notshareableerror(ts, NULL, false, msg, fn)
		return -1
	}
	if _PyFunction_VerifyStateless(ts, fn) < 0 {
		cause := PyErr_GetRaisedException(ts)
		msg := "only stateless functions are shareable"
		set_notshareableerror(ts, cause, false, msg)
		return -1
	}
	code := PyFunction_GET_CODE(fn)

	// Ideally code objects would be immortal and directly shareable.
	// In the meantime, we use marshal.
	if _PyMarshal_GetXIData(ts, code, xidata) < 0 {
		return -1
	}
	// Replace _PyMarshal_ReadObjectFromXIData.
	// (_PyFunction_FromXIData() will call it.)
	xidata.new_object = _PyFunction_FromXIData // _PyXIData_SET_NEW_OBJECT
	return 0
}

// registration

func _register_builtins_for_crossinterpreter_data(xidregistry *_PyXIData_registry_t) {
	REGISTER := func(t *TypeObject, getdata xidatafunc) int {
		return _xidregistry_add_type(nil, xidregistry, t, _PyXIData_getdata_t{basic: getdata})
	}
	REGISTER_FALLBACK := func(t *TypeObject, getdata xidatafbfunc) int {
		return _xidregistry_add_type(nil, xidregistry, t, _PyXIData_getdata_t{fallback: getdata})
	}
	// None
	if REGISTER(Py_TYPE(Py_None), _none_shared) != 0 {
		Py_FatalError("could not register None for cross-interpreter sharing")
	}

	// int
	if REGISTER(&PyLong_Type, _long_shared) != 0 {
		Py_FatalError("could not register int for cross-interpreter sharing")
	}

	// bytes
	if REGISTER(&PyBytes_Type, _PyBytes_GetXIData) != 0 {
		Py_FatalError("could not register bytes for cross-interpreter sharing")
	}

	// str
	if REGISTER(&PyUnicode_Type, _str_shared) != 0 {
		Py_FatalError("could not register str for cross-interpreter sharing")
	}

	// bool
	if REGISTER(&PyBool_Type, _bool_shared) != 0 {
		Py_FatalError("could not register bool for cross-interpreter sharing")
	}

	// float
	if REGISTER(&PyFloat_Type, _float_shared) != 0 {
		Py_FatalError("could not register float for cross-interpreter sharing")
	}

	// tuple
	if REGISTER_FALLBACK(&PyTuple_Type, _tuple_shared) != 0 {
		Py_FatalError("could not register tuple for cross-interpreter sharing")
	}

	// For now, we do not register PyCode_Type or PyFunction_Type.
}
