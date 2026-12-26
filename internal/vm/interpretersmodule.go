// The _interpreters module: CPython 3.15.3's Modules/_interpretersmodule.c,
// the low-level access to interpreter primitives that
// concurrent.interpreters uses.
//
// How this differs from C:
//   - There is no current thread state: the functions take the caller's
//     (ts), and the code that runs in another interpreter runs in the
//     thread state of its session (session.init_tstate), which C makes
//     current.
//   - CrossInterpreterBufferView is a static type that the interpreters
//     share (C makes a heap type per module from XIBufferViewType_spec),
//     as multibytecodec.go's types are; the module state points at it.
//     C's module state of m_size bytes is a Go value that the exec
//     function sets (PyModule_SetState), and the GC functions
//     (module_traverse, module_clear, module_free) disappear.
//   - xibufferview_dealloc runs as a Go cleanup (runtime.AddCleanup) when
//     the collector finds the view unreachable, as the releases of
//     finalize.go do: it posts the release of the buffer to the
//     interpreter that shared it, as a pending call, where C releases it
//     at once when the view is freed in that interpreter. It finds that
//     interpreter among those of the view's run without raising (C's
//     _PyInterpreterState_LookUpID raises InterpreterNotFoundError, which
//     it clears).
//   - The static names that each of the three modules of
//     _interpreters_common.h defines (module_state, get_module_state,
//     module_exec, ...) have the prefix interpreters_ here.

package vm

import (
	"runtime"
	"unsafe"
	"weak"
)

const _interpreters_MODULE_NAME_STR = "_interpreters"

func _get_current_interp(ts *ThreadState) *Interpreter {
	// PyInterpreterState_Get() aborts if lookup fails, so don't need
	// to check the result for NULL.
	return ts.interp
}

func look_up_interp(ts *ThreadState, idobj Value) *Interpreter {
	return _PyInterpreterState_LookUpIDObject(ts, idobj)
}

func interpreters_get_current_module(ts *ThreadState) Value {
	name := PyUnicode_FromString(_interpreters_MODULE_NAME_STR)
	mod := PyImport_GetModule(ts, name)
	if mod.IsNULL() {
		return NULL
	}
	return mod
}

func is_running_main(interp *Interpreter) bool {
	if _PyInterpreterState_IsRunningMain(interp) {
		return true
	}
	// Unlike with the general C-API, we can be confident that someone
	// using this module for the main interpreter is doing so through
	// the main program.  Thus we can make this extra check.  This benefits
	// applications that embed Python but haven't been updated yet
	// to call _PyInterpreterState_SetRunningMain().
	if _Py_IsMainInterpreter(interp) {
		return true
	}
	return false
}

func is_notshareable_raised(tstate *ThreadState) bool {
	exctype := _PyXIData_GetNotShareableErrorType(tstate)
	return PyErr_GivenExceptionMatches(tstate, tstate.currentException, exctype)
}

func unwrap_not_shareable(tstate *ThreadState, failure *_PyXI_failure) {
	if _PyXI_UnwrapNotShareableError(tstate, failure) < 0 {
		PyErr_Clear(tstate)
	}
}

/* Cross-interpreter Buffer Views *******************************************/

/* When a memoryview object is "shared" between interpreters,
 * its underlying "buffer" memory is actually shared, rather than just
 * copied.  This facilitates efficient use of that data where otherwise
 * interpreters are strictly isolated.  However, this also means that
 * the underlying data is subject to the complexities of thread-safety,
 * which the user must manage carefully.
 *
 * When the memoryview is "shared", it is essentially copied in the same
 * way as PyMemory_FromObject() does, but in another interpreter.
 * The Py_buffer value is copied like normal, including the "buf" pointer,
 * with one key exception.
 *
 * When a Py_buffer is released and it holds a reference to an object,
 * that object gets a chance to call its bf_releasebuffer() (if any)
 * before the object is decref'ed.  The same is true with the memoryview
 * tp_dealloc, which essentially calls PyBuffer_Release().
 *
 * The problem for a Py_buffer shared between two interpreters is that
 * the naive approach breaks interpreter isolation.  Operations on an
 * object must only happen while that object's interpreter is active.
 * If the copied mv->view.obj pointed to the original memoryview then
 * the PyBuffer_Release() would happen under the wrong interpreter.
 *
 * To work around this, we set mv->view.obj on the copied memoryview
 * to a wrapper object with the only job of releasing the original
 * buffer in a cross-interpreter-safe way.
 */

// XXX Note that there is still an issue to sort out, where the original
// interpreter is destroyed but code in another interpreter is still
// using dependent buffers.  Using such buffers segfaults.  This will
// require a careful fix.  In the meantime, users will have to be
// diligent about avoiding the problematic situation.

type xibufferview struct {
	Object
	view     *Py_buffer
	interpid int64
}

// xibufferview_release is what xibufferview_dealloc reads of a view: it
// does not refer to the view, so that the Go cleanup that calls it runs
// once the view is unreachable. runtime is the run of the view, among
// whose interpreters it looks up interpid: weak, as they refer to the view.
type xibufferview_release struct {
	runtime  weak.Pointer[_PyRuntimeState]
	view     *Py_buffer
	interpid int64
}

func xibufferview_from_buffer(ts *ThreadState, cls *TypeObject, view *Py_buffer, interpid int64) Value {
	copied := new(Py_buffer)
	/* This steals the view->obj reference  */
	*copied = *view

	self := &xibufferview{
		Object:   Object{ObType: cls},
		view:     copied,
		interpid: interpid,
	}
	runtime.AddCleanup(self, guarded_cleanup(ts, xibufferview_dealloc), &xibufferview_release{
		runtime:  weak.Make(ts.interp.runtime),
		view:     copied,
		interpid: interpid,
	})
	return valueOf(self)
}

// xibufferview_dealloc releases the buffer of a view that has become
// unreachable, in the interpreter that shared it. orochi: it runs on a
// goroutine of Go's runtime (see the header).
func xibufferview_dealloc(self *xibufferview_release) {
	if self.view != nil {
		runtime := self.runtime.Value()
		var interp *Interpreter
		if self.interpid >= 0 && runtime != nil {
			with_head_lock(runtime, func() {
				interp = interp_look_up_id(nil, runtime, self.interpid)
			})
		}
		if interp == nil {
			/* The interpreter is no longer alive. */
			// PyMem_RawFree(self->view): Go's collector frees it.
		} else {
			// XXX Emit a warning? (C clears the error of a failure.)
			_PyBuffer_ReleaseInInterpreterAndRawFree(nil, interp, self.view)
		}
	}

	/* "Instances of heap-allocated types hold a reference to their type."
	 * See: https://docs.python.org/3.11/howto/isolating-extensions.html#garbage-collection-protocol
	 * See: https://docs.python.org/3.11/c-api/typeobj.html#c.PyTypeObject.tp_traverse
	 */
	// XXX Why don't we implement Py_TPFLAGS_HAVE_GC, e.g. Py_tp_traverse,
	// like we do for _abc._abc_data?
}

func xibufferview_getbuf(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	/* Only PyMemoryView_FromObject() should ever call this,
	   via _memoryview_from_xid() below. */
	self := (*xibufferview)(unsafe.Pointer(op.O))
	*view = *self.view
	/* This is the workaround mentioned earlier. */
	view.Obj = op
	// XXX Should we leave it alone?
	view.Internal = nil
	return 0
}

// XIBufferViewType is _interpreters.CrossInterpreterBufferView (C's
// XIBufferViewType_spec; see the header).
var XIBufferViewType TypeObject

type xibuffer struct {
	view Py_buffer
	used int
}

func _memoryview_from_xid(ts *ThreadState, data *_PyXIData_t) Value {
	view := data.data.(*xibuffer)

	cls := _get_current_xibufferview_type(ts)
	if cls == nil {
		return NULL
	}

	obj := xibufferview_from_buffer(ts, cls, &view.view, data.interpid)
	if obj.IsNULL() {
		return NULL
	}
	res := PyMemoryView_FromObject(ts, obj)
	if res.IsNULL() {
		return NULL
	}
	view.used = 1
	return res
}

func _pybuffer_shared_free(ts *ThreadState, data any) {
	view := data.(*xibuffer)
	if view.used == 0 {
		PyBuffer_Release(ts, &view.view)
	}
	// PyMem_RawFree(data): Go's collector frees it.
}

func _pybuffer_shared(tstate *ThreadState, obj Value, data *_PyXIData_t) int {
	view := &xibuffer{}
	view.used = 0
	/* This will increment the memoryview's export count, which won't get
	 * decremented until the view sent to other interpreters is released. */
	if PyObject_GetBuffer(tstate, obj, &view.view, PyBUF_FULL_RO) < 0 {
		return -1
	}
	memoryview_keep_buffer(&view.view)
	/* The view holds a reference to the object, so we don't worry
	 * about also tracking it on the cross-interpreter data. */
	_PyXIData_Init(data, tstate.interp, view, NULL, _memoryview_from_xid)
	data.free = _pybuffer_shared_free
	return 0
}

func register_memoryview_xid(ts *ThreadState, mod Value, p_state **TypeObject) int {
	// XIBufferView
	// orochi: the type is static (see the header).
	cls := &XIBufferViewType
	if PyModule_AddType(ts, mod, cls) < 0 {
		return -1
	}
	*p_state = cls

	// Register XID for the builtin memoryview type.
	if ensure_xid_class(ts, &PyMemoryView_Type, GETDATA(_pybuffer_shared)) < 0 {
		return -1
	}
	// We don't ever bother un-registering memoryview.

	return 0
}

/* module state *************************************************************/

type interpreters_module_state struct {
	/* heap types */
	XIBufferViewType *TypeObject
}

func interpreters_get_module_state(ts *ThreadState, mod Value) *interpreters_module_state {
	state, _ := PyModule_GetState(ts, mod).(*interpreters_module_state)
	return state
}

func interpreters_get_current_module_state(ts *ThreadState) *interpreters_module_state {
	mod := interpreters_get_current_module(ts)
	if mod.IsNULL() {
		mod = PyImport_ImportModule(ts, _interpreters_MODULE_NAME_STR)
		if mod.IsNULL() {
			return nil
		}
	}
	if PyModule_Check(mod) {
		if state := interpreters_get_module_state(ts, mod); state != nil {
			return state
		}
	}
	// orochi: C takes the state of whatever sys.modules has under the name.
	PyErr_SetString(ts, PyExc_SystemError, "sys.modules['_interpreters'] is not the _interpreters module")
	return nil
}

func _get_current_xibufferview_type(ts *ThreadState) *TypeObject {
	state := interpreters_get_current_module_state(ts)
	if state == nil {
		return nil
	}
	return state.XIBufferViewType
}

/* interpreter-specific code ************************************************/

// init_named_config sets config to the named configuration. orochi: name
// is C's NUL-terminated string, "" for C's NULL; it ends at its first NUL
// character, as strcmp reads it.
func init_named_config(ts *ThreadState, config *PyInterpreterConfig, name string) int {
	if i := indexNUL(name); i >= 0 {
		name = name[:i]
	}
	if name == "" || name == "default" {
		name = "isolated"
	}

	if name == "isolated" {
		*config = _PyInterpreterConfig_INIT()
	} else if name == "legacy" {
		*config = _PyInterpreterConfig_LEGACY_INIT()
	} else if name == "empty" {
		*config = PyInterpreterConfig{}
	} else {
		PyErr_Format(ts, PyExc_ValueError,
			"unsupported config name '%s'", name)
		return -1
	}
	return 0
}

func config_from_object(ts *ThreadState, configobj Value, config *PyInterpreterConfig) int {
	if configobj.IsNULL() || Is(configobj, Py_None) {
		if init_named_config(ts, config, "") < 0 {
			return -1
		}
	} else if PyUnicode_Check(configobj) {
		utf8name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(configobj))
		if !ok {
			return -1
		}
		if init_named_config(ts, config, utf8name) < 0 {
			return -1
		}
	} else {
		dict := PyObject_GetAttrString(ts, configobj, "__dict__")
		if dict.IsNULL() {
			PyErr_Format(ts, PyExc_TypeError, "bad config %R", configobj)
			return -1
		}
		res := _PyInterpreterConfig_InitFromDict(ts, config, dict)
		if res < 0 {
			return -1
		}
	}
	return 0
}

// interp_call is the function and arguments of a call in another
// interpreter. orochi: C's func is fn.
type interp_call struct {
	fn            *_PyXIData_t
	args          *_PyXIData_t
	kwargs        *_PyXIData_t
	_preallocated struct {
		fn     _PyXIData_t
		args   _PyXIData_t
		kwargs _PyXIData_t
	}
}

func _interp_call_clear(ts *ThreadState, call *interp_call) {
	if call.fn != nil {
		_PyXIData_Clear(ts, nil, call.fn)
	}
	if call.args != nil {
		_PyXIData_Clear(ts, nil, call.args)
	}
	if call.kwargs != nil {
		_PyXIData_Clear(ts, nil, call.kwargs)
	}
	*call = interp_call{}
}

func _interp_call_pack(tstate *ThreadState, call *interp_call, fn, args, kwargs Value) int {
	fallback := _PyXIDATA_FULL_FALLBACK
	// Handle the func.
	if !PyCallable_Check(fn) {
		PyErr_Format(tstate, PyExc_TypeError,
			"expected a callable, got %R", fn)
		return -1
	}
	if _PyFunction_GetXIData(tstate, fn, &call._preallocated.fn) < 0 {
		exc := PyErr_GetRaisedException(tstate)
		if _PyPickle_GetXIData(tstate, fn, &call._preallocated.fn) < 0 {
			PyErr_SetRaisedException(tstate, exc)
			return -1
		}
	}
	call.fn = &call._preallocated.fn
	// Handle the args.
	if args.IsNULL() || Is(args, Py_None) {
		// Leave it empty.
	} else {
		if PyTuple_GET_SIZE(asTuple(args)) > 0 {
			if _PyObject_GetXIData(
				tstate, args, fallback, &call._preallocated.args) < 0 {
				_interp_call_clear(tstate, call)
				return -1
			}
			call.args = &call._preallocated.args
		}
	}
	// Handle the kwargs.
	if kwargs.IsNULL() || Is(kwargs, Py_None) {
		// Leave it empty.
	} else {
		if PyDict_GET_SIZE(asDict(kwargs)) > 0 {
			if _PyObject_GetXIData(
				tstate, kwargs, fallback, &call._preallocated.kwargs) < 0 {
				_interp_call_clear(tstate, call)
				return -1
			}
			call.kwargs = &call._preallocated.kwargs
		}
	}
	return 0
}

func wrap_notshareable(tstate *ThreadState, label string) {
	if !is_notshareable_raised(tstate) {
		return
	}
	cause := PyErr_GetRaisedException(tstate)
	_PyXIData_FormatNotShareableError(tstate, "%s not shareable", label)
	exc := PyErr_GetRaisedException(tstate)
	PyException_SetCause(exc, cause)
	PyErr_SetRaisedException(tstate, exc)
}

// _interp_call_unpack makes the function and arguments of call in the
// interpreter of tstate, the thread state of the session.
func _interp_call_unpack(tstate *ThreadState, call *interp_call,
	p_func, p_args, p_kwargs *Value) int {
	// Unpack the func.
	fn := _PyXIData_NewObject(tstate, call.fn)
	if fn.IsNULL() {
		wrap_notshareable(tstate, "func")
		return -1
	}
	// Unpack the args.
	var args Value
	if call.args == nil {
		args = PyTuple_New(0).value()
	} else {
		args = _PyXIData_NewObject(tstate, call.args)
		if args.IsNULL() {
			wrap_notshareable(tstate, "args")
			return -1
		}
	}
	// Unpack the kwargs.
	var kwargs Value
	if call.kwargs != nil {
		kwargs = _PyXIData_NewObject(tstate, call.kwargs)
		if kwargs.IsNULL() {
			wrap_notshareable(tstate, "kwargs")
			return -1
		}
	}
	*p_func = fn
	*p_args = args
	*p_kwargs = kwargs
	return 0
}

// _make_call makes call in the interpreter of tstate, the thread state of
// the session.
func _make_call(tstate *ThreadState, call *interp_call,
	p_result *Value, failure *_PyXI_failure) int {
	// Get the func and args.
	var fn, args, kwargs Value
	if _interp_call_unpack(tstate, call, &fn, &args, &kwargs) < 0 {
		_PyXI_InitFailure(tstate, failure, _PyXI_ERR_OTHER, NULL)
		unwrap_not_shareable(tstate, failure)
		return -1
	}

	// orochi: a subclass of tuple or dict is pickled, and its __reduce__
	// can make something else of it; C takes it for a tuple or dict.
	if !PyTuple_Check(args) {
		PyErr_Format(tstate, PyExc_TypeError, "argument list must be a tuple, not %T", args)
		return -1
	}
	if !kwargs.IsNULL() && !PyDict_Check(kwargs) {
		PyErr_Format(tstate, PyExc_TypeError, "keyword list must be a dictionary, not %T", kwargs)
		return -1
	}

	// Make the call.
	var kwdict *DictObject
	if !kwargs.IsNULL() {
		kwdict = asDict(kwargs)
	}
	resobj := PyObject_Call(tstate, fn, asTuple(args), kwdict)
	if resobj.IsNULL() {
		return -1
	}
	*p_result = resobj
	return 0
}

// _run_script runs script in the interpreter of tstate, the thread state
// of the session, with ns as its globals and locals.
func _run_script(tstate *ThreadState, script *_PyXIData_t, ns Value, failure *_PyXI_failure) int {
	code := _PyXIData_NewObject(tstate, script)
	if code.IsNULL() {
		_PyXI_InitFailure(tstate, failure, _PyXI_ERR_NOT_SHAREABLE, NULL)
		return -1
	}
	result := PyEval_EvalCode(tstate, code, asDict(ns), ns)
	if result.IsNULL() {
		_PyXI_InitFailure(tstate, failure, _PyXI_ERR_UNCAUGHT_EXCEPTION, NULL)
		return -1
	}
	// We throw away the result.
	return 0
}

type run_result struct {
	result  Value
	excinfo Value
}

func _run_result_clear(runres *run_result) {
	runres.result = NULL
	runres.excinfo = NULL
}

func _run_in_interpreter(tstate *ThreadState, interp *Interpreter,
	script *_PyXIData_t, call *interp_call,
	shareables Value, runres *run_result) int {
	res := -1
	failure := _PyXI_NewFailure()
	session := _PyXI_NewSession()
	var result _PyXI_session_result
	var exitres int

	// Prep and switch interpreters.
	if _PyXI_Enter(tstate, session, interp, shareables, &result) < 0 {
		// If an error occurred at this step, it means that interp
		// was not prepared and switched.
		_PyXI_FreeSession(session)
		_PyXI_FreeFailure(failure)
		return -1
	}

	// Run in the interpreter.
	if script != nil {
		mainns := _PyXI_GetMainNamespace(session, failure)
		if mainns.IsNULL() {
			goto finally
		}
		res = _run_script(session.init_tstate, script, mainns, failure)
	} else {
		var resobj Value
		res = _make_call(session.init_tstate, call, &resobj, failure)
		if res == 0 {
			res = _PyXI_Preserve(session, "resobj", resobj, failure)
			if res < 0 {
				goto finally
			}
		}
	}

finally:
	// Clean up and switch back.
	exitres = _PyXI_Exit(session, failure, &result)
	_PyXI_FreeSession(session)
	_PyXI_FreeFailure(failure)

	res = exitres
	if PyErr_Occurred(tstate) != nil {
		// It's a directly propagated exception.
	} else if res < 0 {
		runres.excinfo = result.excinfo
		res = -1
	} else {
		runres.result = _PyXI_GetPreserved(tstate, &result, "resobj")
		if PyErr_Occurred(tstate) != nil {
			res = -1
		}
	}
	_PyXI_ClearResult(&result)
	return res
}

/* module level code ********************************************************/

func get_whence(interp *Interpreter) int {
	return _PyInterpreterState_GetWhence(interp)
}

// resolve_interp returns the interpreter whose ID is idobj (NULL: that of
// ts).
func resolve_interp(ts *ThreadState, idobj Value, restricted, reqready bool, op string) *Interpreter {
	var interp *Interpreter
	if idobj.IsNULL() {
		interp = ts.interp
	} else {
		interp = look_up_interp(ts, idobj)
		if interp == nil {
			return nil
		}
	}

	if reqready && !_PyInterpreterState_IsReady(interp) {
		if idobj.IsNULL() {
			PyErr_Format(ts, PyExc_InterpreterError,
				"cannot %s current interpreter (not ready)", op)
		} else {
			PyErr_Format(ts, PyExc_InterpreterError,
				"cannot %s interpreter %R (not ready)", op, idobj)
		}
		return nil
	}

	if restricted && get_whence(interp) != _PyInterpreterState_WHENCE_STDLIB {
		if idobj.IsNULL() {
			PyErr_Format(ts, PyExc_InterpreterError,
				"cannot %s unrecognized current interpreter", op)
		} else {
			PyErr_Format(ts, PyExc_InterpreterError,
				"cannot %s unrecognized interpreter %R", op, idobj)
		}
		return nil
	}

	return interp
}

func get_summary(interp *Interpreter) Value {
	idobj := _PyInterpreterState_GetIDObject(interp)
	if idobj.IsNULL() {
		return NULL
	}
	whenceobj := PyLong_FromLong(int64(get_whence(interp)))
	return PyTuple_Pack(idobj, whenceobj)
}

func interp_new_config(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var name string
	if !PyArg_ParseTuple(ts, args, "|s:"+_interpreters_MODULE_NAME_STR+".new_config",
		&name) {
		return NULL
	}
	overrides := kwds

	var config PyInterpreterConfig
	if init_named_config(ts, &config, name) < 0 {
		return NULL
	}

	if overrides != nil && PyDict_GET_SIZE(overrides) > 0 {
		if _PyInterpreterConfig_UpdateFromDict(ts, &config, overrides.value()) < 0 {
			return NULL
		}
	}

	dict := _PyInterpreterConfig_AsDict(ts, &config)
	if dict.IsNULL() {
		return NULL
	}

	return _PyNamespace_New(ts, dict)
}

const new_config_doc = "new_config($module, name='isolated', /, **overrides)\n" +
	"--\n" +
	"\n" +
	"Return a representation of a new PyInterpreterConfig.\n" +
	"\n" +
	"The name determines the initial values of the config.  Supported named\n" +
	"configs are: default, isolated, legacy, and empty.\n" +
	"\n" +
	"Any keyword arguments are set on the corresponding config fields,\n" +
	"overriding the initial values."

var _interpreters_create_parser = &_PyArg_Parser{keywords: []string{"config", "reqrefs"}, fname: "create"}

func interp_create(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of create
	// (METH_FASTCALL|METH_KEYWORDS), of the arguments that the tuple and
	// the dict bring.  The reads of the entries of the unpacked arguments
	// are guarded by the count of the passed optional arguments, as in
	// the clinic wrapper.
	var configobj Value
	reqrefs := 0

	argsbuf := make([]Value, 2)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpreters_create_parser, 0, 1, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	noptargs := len(args.ObItem) + nkwargs
	if noptargs != 0 && !unpacked[0].IsNULL() {
		configobj = unpacked[0]
		noptargs--
	}
	if noptargs != 0 && !unpacked[1].IsNULL() {
		reqrefs = PyObject_IsTrue(ts, unpacked[1])
		if reqrefs < 0 {
			return NULL
		}
	}

	var config PyInterpreterConfig
	if config_from_object(ts, configobj, &config) < 0 {
		return NULL
	}

	whence := _PyInterpreterState_WHENCE_STDLIB
	interp := _PyXI_NewInterpreter(ts, &config, &whence, nil, nil)
	if interp == nil {
		// XXX Move the chained exception to interpreters.create()?
		exc := PyErr_GetRaisedException(ts)
		PyErr_SetString(ts, PyExc_InterpreterError, "interpreter creation failed")
		_PyErr_ChainExceptions1(ts, exc)
		return NULL
	}

	idobj := _PyInterpreterState_GetIDObject(interp)
	if idobj.IsNULL() {
		_PyXI_EndInterpreter(ts, interp, nil, nil)
		return NULL
	}

	if reqrefs != 0 {
		// Decref to 0 will destroy the interpreter.
		_PyInterpreterState_RequireIDRef(interp, true)
	}

	return idobj
}

const create_doc = "create($module, /, config='isolated', *, reqrefs=False)\n" +
	"--\n" +
	"\n" +
	"Create a new interpreter and return a unique generated ID.\n" +
	"\n" +
	"The caller is responsible for destroying the interpreter before exiting,\n" +
	"typically by using _interpreters.destroy().  This can be managed\n" +
	"automatically by passing \"reqrefs=True\" and then using _incref() and\n" +
	"_decref() appropriately.\n" +
	"\n" +
	"\"config\" must be a valid interpreter config or the name of a\n" +
	"predefined config ('isolated' or 'legacy').  The default\n" +
	"is 'isolated'."

var _interpreters_destroy_parser = &_PyArg_Parser{keywords: []string{"id", "restrict"}, fname: "destroy"}

func interp_destroy(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of destroy, as in create.
	var id Value
	restricted := 0

	argsbuf := make([]Value, 2)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpreters_destroy_parser, 1, 1, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	id = unpacked[0]
	noptargs := len(args.ObItem) + nkwargs - 1
	if noptargs != 0 && !unpacked[1].IsNULL() {
		restricted = PyObject_IsTrue(ts, unpacked[1])
		if restricted < 0 {
			return NULL
		}
	}

	// Look up the interpreter.
	reqready := false
	interp := resolve_interp(ts, id, restricted != 0, reqready, "destroy")
	if interp == nil {
		return NULL
	}

	// Ensure we don't try to destroy the current interpreter.
	current := _get_current_interp(ts)
	if interp == current {
		PyErr_SetString(ts, PyExc_InterpreterError,
			"cannot destroy the current interpreter")
		return NULL
	}

	// Ensure the interpreter isn't running.
	/* XXX We *could* support destroying a running interpreter but
	   aren't going to worry about it for now. */
	if is_running_main(interp) {
		PyErr_Format(ts, PyExc_InterpreterError, "interpreter running")
		return NULL
	}

	// Destroy the interpreter.
	// orochi: unless another thread is about to run code in it, or makes or
	// ends it (interplife.go).
	began := interp_begin_end(interp)
	for began == interpInSession {
		if r := interp_wait_leaving(ts, interp); r < 0 {
			return NULL
		} else if r == 0 {
			break
		}
		began = interp_begin_end(interp)
	}
	switch began {
	case interpStarting:
		PyErr_Format(ts, PyExc_InterpreterError,
			"cannot destroy interpreter %R (not ready)", id)
		return NULL
	case interpInSession:
		PyErr_Format(ts, PyExc_InterpreterError, "interpreter running")
		return NULL
	case interpEnding:
		PyErr_Format(ts, PyExc_InterpreterNotFoundError,
			"unrecognized interpreter ID %lld", interp.id)
		return NULL
	}
	_PyXI_EndInterpreter(ts, interp, nil, nil)

	return Py_None
}

const destroy_doc = "destroy($module, /, id, *, restrict=False)\n" +
	"--\n" +
	"\n" +
	"Destroy the identified interpreter.\n" +
	"\n" +
	"Attempting to destroy the current interpreter raises InterpreterError.\n" +
	"So does an unrecognized ID."

var _interpreters_list_all_parser = &_PyArg_Parser{keywords: []string{"require_ready"}, fname: "list_all"}

func interp_list_all(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of list_all, as in create.
	reqready := 0

	argsbuf := make([]Value, 1)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil,
		_interpreters_list_all_parser, 0, 0, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	noptargs := len(args.ObItem) + nkwargs
	if noptargs != 0 && !unpacked[0].IsNULL() {
		reqready = PyObject_IsTrue(ts, unpacked[0])
		if reqready < 0 {
			return NULL
		}
	}

	ids := PyList_New(0).value()

	interp := PyInterpreterState_Head(ts.interp.runtime)
	for interp != nil {
		if reqready == 0 || _PyInterpreterState_IsReady(interp) {
			item := get_summary(interp)
			if item.IsNULL() {
				return NULL
			}

			// insert at front of list
			res := PyList_Insert(ts, ids, 0, item)
			if res < 0 {
				return NULL
			}
		}
		interp = PyInterpreterState_Next(interp)
	}

	return ids
}

const list_all_doc = "list_all($module, /, *, require_ready=False)\n" +
	"--\n" +
	"\n" +
	"Return a list containing the ID of every existing interpreter."

func interp_get_current(ts *ThreadState, self Value) Value {
	interp := _get_current_interp(ts)
	if interp == nil {
		return NULL
	}
	return get_summary(interp)
}

const get_current_doc = "get_current($module, /)\n" +
	"--\n" +
	"\n" +
	"Return (ID, whence) of the current interpreter."

func interp_get_main(ts *ThreadState, self Value) Value {
	interp := _PyInterpreterState_Main(ts.interp.runtime)
	return get_summary(interp)
}

const get_main_doc = "get_main($module, /)\n" +
	"--\n" +
	"\n" +
	"Return (ID, whence) of the main interpreter."

var _interpreters_set___main___attrs_parser = &_PyArg_Parser{keywords: []string{"id", "updates", "restrict"}, fname: "set___main___attrs"}

func interp_set___main___attrs(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of set___main___attrs,
	// as in create.
	var id, updates Value
	restricted := 0

	argsbuf := make([]Value, 3)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil,
		_interpreters_set___main___attrs_parser, 2, 2, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	id = unpacked[0]
	if !PyDict_Check(unpacked[1]) {
		_PyArg_BadArgument(ts, "set___main___attrs", "argument 'updates'", "dict", unpacked[1])
		return NULL
	}
	updates = unpacked[1]
	noptargs := len(args.ObItem) + nkwargs - 2
	if noptargs != 0 && !unpacked[2].IsNULL() {
		restricted = PyObject_IsTrue(ts, unpacked[2])
		if restricted < 0 {
			return NULL
		}
	}

	// Look up the interpreter.
	reqready := true
	interp := resolve_interp(ts, id, restricted != 0, reqready, "update __main__ for")
	if interp == nil {
		return NULL
	}

	// Check the updates.
	size := PyDict_Size(ts, updates)
	if size < 0 {
		return NULL
	}
	if size == 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"arg 2 must be a non-empty dict")
		return NULL
	}

	session := _PyXI_NewSession()

	// Prep and switch interpreters, including apply the updates.
	if _PyXI_Enter(ts, session, interp, updates, nil) < 0 {
		_PyXI_FreeSession(session)
		return NULL
	}

	// Clean up and switch back.
	res := _PyXI_Exit(session, nil, nil)
	_PyXI_FreeSession(session)
	if res < 0 {
		// unreachable
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_RuntimeError, "unresolved error")
		}
		return NULL
	}

	return Py_None
}

const set___main___attrs_doc = "set___main___attrs($module, /, id, updates, *, restrict=False)\n" +
	"--\n" +
	"\n" +
	"Bind the given attributes in the interpreter's __main__ module."

func _handle_script_error(runres *run_result) Value {
	if runres.excinfo.IsNULL() {
		return NULL
	}
	return runres.excinfo
}

var _interpreters_exec_parser = &_PyArg_Parser{keywords: []string{"id", "code", "shared", "restrict"}, fname: "exec"}

// interp_execfamily_unpack parses the arguments of the clinic wrappers
// of exec, run_string and run_func (METH_FASTCALL|METH_KEYWORDS), of the
// arguments that the tuple and the dict bring: two positional arguments,
// the optional positional-or-keyword shared, the keyword-only restrict.
// The reads of the entries of the unpacked arguments are guarded by the
// count of the passed optional arguments, as in the clinic wrappers.
// arg2name, when not empty, is the name of the second parameter of a
// wrapper that converts it with unicode, as in run_string.
func interp_execfamily_unpack(ts *ThreadState, args *TupleObject, kwds *DictObject, parser *_PyArg_Parser, fname, arg2name string,
	id, arg2, shared *Value, restricted *int) bool {
	argsbuf := make([]Value, 4)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		parser, 2, 3, 0, false, argsbuf)
	if unpacked == nil {
		return false
	}
	*id = unpacked[0]
	if arg2name != "" && !PyUnicode_Check(unpacked[1]) {
		_PyArg_BadArgument(ts, fname, "argument '"+arg2name+"'", "str", unpacked[1])
		return false
	}
	*arg2 = unpacked[1]
	noptargs := len(args.ObItem) + nkwargs - 2
	if noptargs != 0 {
		if !unpacked[2].IsNULL() {
			if !PyDict_Check(unpacked[2]) {
				_PyArg_BadArgument(ts, fname, "argument 'shared'", "dict", unpacked[2])
				return false
			}
			*shared = unpacked[2]
			noptargs--
		}
	}
	if noptargs != 0 && !unpacked[3].IsNULL() {
		*restricted = PyObject_IsTrue(ts, unpacked[3])
		if *restricted < 0 {
			return false
		}
	}
	return true
}

func interp_exec(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var id, code Value
	var shared Value
	restricted := 0
	if !interp_execfamily_unpack(ts, args, kwds, _interpreters_exec_parser, "exec", "",
		&id, &code, &shared, &restricted) {
		return NULL
	}

	reqready := true
	interp := resolve_interp(ts, id, restricted != 0, reqready, "exec code for")
	if interp == nil {
		return NULL
	}

	// We don't need the script to be "pure", which means it can use
	// global variables.  They will be resolved against __main__.
	var xidata _PyXIData_t
	if _PyCode_GetScriptXIData(ts, code, &xidata) < 0 {
		unwrap_not_shareable(ts, nil)
		return NULL
	}

	var runres run_result
	res := _run_in_interpreter(
		ts, interp, &xidata, nil, shared, &runres)
	_PyXIData_Release(ts, &xidata)
	if res < 0 {
		return _handle_script_error(&runres)
	}
	return Py_None
}

const exec_doc = "exec($module, /, id, code, shared={}, *, restrict=False)\n" +
	"--\n" +
	"\n" +
	"Execute the provided code in the identified interpreter.\n" +
	"\n" +
	"This is equivalent to running the builtin exec() under the target\n" +
	"interpreter, using the __dict__ of its __main__ module as both\n" +
	"globals and locals.\n" +
	"\n" +
	"\"code\" may be a string containing the text of a Python script.\n" +
	"\n" +
	"Functions (and code objects) are also supported, with some restrictions.\n" +
	"The code/function must not take any arguments or be a closure\n" +
	"(i.e. have cell vars).  Methods and other callables are not supported.\n" +
	"\n" +
	"If a function is provided, its code object is used and all its state\n" +
	"is ignored, including its __globals__ dict."

var _interpreters_run_string_parser = &_PyArg_Parser{keywords: []string{"id", "script", "shared", "restrict"}, fname: "run_string"}

func interp_run_string(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	const FUNCNAME = _interpreters_MODULE_NAME_STR + ".run_string"
	var id, script Value
	var shared Value
	restricted := 0
	if !interp_execfamily_unpack(ts, args, kwds, _interpreters_run_string_parser, "run_string", "script",
		&id, &script, &shared, &restricted) {
		return NULL
	}

	reqready := true
	interp := resolve_interp(ts, id, restricted != 0, reqready, "run a string in")
	if interp == nil {
		return NULL
	}

	if PyFunction_Check(script) || PyCode_Check(script) {
		_PyArg_BadArgument(ts, FUNCNAME, "argument 2", "a string", script)
		return NULL
	}

	var xidata _PyXIData_t
	if _PyCode_GetScriptXIData(ts, script, &xidata) < 0 {
		unwrap_not_shareable(ts, nil)
		return NULL
	}

	var runres run_result
	res := _run_in_interpreter(
		ts, interp, &xidata, nil, shared, &runres)
	_PyXIData_Release(ts, &xidata)
	if res < 0 {
		return _handle_script_error(&runres)
	}
	return Py_None
}

const run_string_doc = "run_string($module, /, id, script, shared={}, *, restrict=False)\n" +
	"--\n" +
	"\n" +
	"Execute the provided string in the identified interpreter.\n" +
	"\n" +
	"(See _interpreters.exec().)"

var _interpreters_run_func_parser = &_PyArg_Parser{keywords: []string{"id", "func", "shared", "restrict"}, fname: "run_func"}

func interp_run_func(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	const FUNCNAME = _interpreters_MODULE_NAME_STR + ".run_func"
	var id, fn Value
	var shared Value
	restricted := 0
	if !interp_execfamily_unpack(ts, args, kwds, _interpreters_run_func_parser, "run_func", "",
		&id, &fn, &shared, &restricted) {
		return NULL
	}

	reqready := true
	interp := resolve_interp(ts, id, restricted != 0, reqready, "run a function in")
	if interp == nil {
		return NULL
	}

	// We don't worry about checking globals.  They will be resolved
	// against __main__.
	var code Value
	if PyFunction_Check(fn) {
		code = PyFunction_GET_CODE(fn)
	} else if PyCode_Check(fn) {
		code = fn
	} else {
		_PyArg_BadArgument(ts, FUNCNAME, "argument 2", "a function", fn)
		return NULL
	}

	var xidata _PyXIData_t
	if _PyCode_GetScriptXIData(ts, code, &xidata) < 0 {
		unwrap_not_shareable(ts, nil)
		return NULL
	}

	var runres run_result
	res := _run_in_interpreter(
		ts, interp, &xidata, nil, shared, &runres)
	_PyXIData_Release(ts, &xidata)
	if res < 0 {
		return _handle_script_error(&runres)
	}
	return Py_None
}

const run_func_doc = "run_func($module, /, id, func, shared={}, *, restrict=False)\n" +
	"--\n" +
	"\n" +
	"Execute the body of the provided function in the identified interpreter.\n" +
	"\n" +
	"Code objects are also supported.  In both cases, closures and args\n" +
	"are not supported.  Methods and other callables are not supported\n" +
	"either.\n" +
	"\n" +
	"(See _interpreters.exec().)"

var _interpreters_call_parser = &_PyArg_Parser{keywords: []string{"id", "callable", "args", "kwargs",
	"preserve_exc", "restrict"}, fname: "call"}

func interp_call_(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of call, as in create.
	var id, callable Value
	var args_obj Value
	var kwargs_obj Value
	preserve_exc := 0
	restricted := 0

	argsbuf := make([]Value, 6)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpreters_call_parser, 2, 4, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	id = unpacked[0]
	callable = unpacked[1]
	noptargs := len(args.ObItem) + nkwargs - 2
	if noptargs != 0 {
		if !unpacked[2].IsNULL() {
			if !PyTuple_Check(unpacked[2]) {
				_PyArg_BadArgument(ts, "call", "argument 'args'", "tuple", unpacked[2])
				return NULL
			}
			args_obj = unpacked[2]
			noptargs--
			if noptargs == 0 {
				goto skipOptionalPos
			}
		}
		if !unpacked[3].IsNULL() {
			if !PyDict_Check(unpacked[3]) {
				_PyArg_BadArgument(ts, "call", "argument 'kwargs'", "dict", unpacked[3])
				return NULL
			}
			kwargs_obj = unpacked[3]
			noptargs--
		}
	}
skipOptionalPos:
	if noptargs != 0 {
		if !unpacked[4].IsNULL() {
			preserve_exc = PyObject_IsTrue(ts, unpacked[4])
			if preserve_exc < 0 {
				return NULL
			}
			noptargs--
		}
		if noptargs != 0 && !unpacked[5].IsNULL() {
			restricted = PyObject_IsTrue(ts, unpacked[5])
			if restricted < 0 {
				return NULL
			}
		}
	}

	reqready := true
	interp := resolve_interp(ts, id, restricted != 0, reqready, "make a call in")
	if interp == nil {
		return NULL
	}

	var call interp_call
	if _interp_call_pack(ts, &call, callable, args_obj, kwargs_obj) < 0 {
		return NULL
	}

	var res_and_exc Value
	var runres run_result
	if _run_in_interpreter(ts, interp, nil, &call, NULL, &runres) < 0 {
		if runres.excinfo.IsNULL() {
			goto finally
		}
	}
	res_and_exc = PyTuple_Pack(
		orNone(runres.result),
		orNone(runres.excinfo))

finally:
	_interp_call_clear(ts, &call)
	_run_result_clear(&runres)
	return res_and_exc
}

const call_doc = "call($module, /, id, callable, args=(), kwargs={}, *,\n" +
	"     preserve_exc=False, restrict=False)\n" +
	"--\n" +
	"\n" +
	"Call the provided object in the identified interpreter.\n" +
	"\n" +
	"Pass the given args and kwargs, if possible."

var _interpreters_is_shareable_parser = &_PyArg_Parser{keywords: []string{"obj"}, fname: "is_shareable"}

func object_is_shareable(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of is_shareable, as in
	// create.
	var obj Value

	argsbuf := make([]Value, 1)
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpreters_is_shareable_parser, 1, 1, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	obj = unpacked[0]

	if _PyObject_CheckXIData(ts, obj) == 0 {
		return Py_True
	}
	PyErr_Clear(ts)
	return Py_False
}

const is_shareable_doc = "is_shareable($module, /, obj)\n" +
	"--\n" +
	"\n" +
	"Return True if the object's data may be shared between interpreters and False otherwise."

var _interpreters_is_running_parser = &_PyArg_Parser{keywords: []string{"id", "restrict"}, fname: "is_running"}

func interp_is_running(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of is_running, as in create.
	var id Value
	restricted := 0

	argsbuf := make([]Value, 2)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpreters_is_running_parser, 1, 1, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	id = unpacked[0]
	noptargs := len(args.ObItem) + nkwargs - 1
	if noptargs != 0 && !unpacked[1].IsNULL() {
		restricted = PyObject_IsTrue(ts, unpacked[1])
		if restricted < 0 {
			return NULL
		}
	}

	reqready := true
	interp := resolve_interp(ts, id, restricted != 0, reqready, "check if running for")
	if interp == nil {
		return NULL
	}

	if is_running_main(interp) {
		return Py_True
	}
	return Py_False
}

const is_running_doc = "is_running($module, /, id, *, restrict=False)\n" +
	"--\n" +
	"\n" +
	"Return whether or not the identified interpreter is running."

var _interpreters_get_config_parser = &_PyArg_Parser{keywords: []string{"id", "restrict"}, fname: "get_config"}

func interp_get_config(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of get_config, as in
	// create.
	var idobj Value
	restricted := 0

	argsbuf := make([]Value, 2)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpreters_get_config_parser, 1, 1, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	idobj = unpacked[0]
	noptargs := len(args.ObItem) + nkwargs - 1
	if noptargs != 0 && !unpacked[1].IsNULL() {
		restricted = PyObject_IsTrue(ts, unpacked[1])
		if restricted < 0 {
			return NULL
		}
	}
	if Is(idobj, Py_None) {
		idobj = NULL
	}

	reqready := false
	interp := resolve_interp(ts, idobj, restricted != 0, reqready, "get the config of")
	if interp == nil {
		return NULL
	}

	var config PyInterpreterConfig
	if _PyInterpreterConfig_InitFromState(&config, interp) < 0 {
		return NULL
	}
	dict := _PyInterpreterConfig_AsDict(ts, &config)
	if dict.IsNULL() {
		return NULL
	}

	return _PyNamespace_New(ts, dict)
}

const get_config_doc = "get_config($module, /, id, *, restrict=False)\n" +
	"--\n" +
	"\n" +
	"Return a representation of the config used to initialize the interpreter."

var _interpreters_whence_parser = &_PyArg_Parser{keywords: []string{"id"}, fname: "whence"}

func interp_whence(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of whence, as in create.
	var id Value

	argsbuf := make([]Value, 1)
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpreters_whence_parser, 1, 1, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	id = unpacked[0]

	interp := look_up_interp(ts, id)
	if interp == nil {
		return NULL
	}

	whence := get_whence(interp)
	return PyLong_FromLong(int64(whence))
}

const whence_doc = "whence($module, /, id)\n" +
	"--\n" +
	"\n" +
	"Return an identifier for where the interpreter was created."

var _interpreters_incref_parser = &_PyArg_Parser{keywords: []string{"id", "implieslink", "restrict"}, fname: "incref"}

func interp_incref(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of incref, as in create.
	var id Value
	implieslink := 0
	restricted := 0

	argsbuf := make([]Value, 3)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpreters_incref_parser, 1, 1, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	id = unpacked[0]
	noptargs := len(args.ObItem) + nkwargs - 1
	if noptargs != 0 && !unpacked[1].IsNULL() {
		implieslink = PyObject_IsTrue(ts, unpacked[1])
		if implieslink < 0 {
			return NULL
		}
		noptargs--
	}
	if noptargs != 0 && !unpacked[2].IsNULL() {
		restricted = PyObject_IsTrue(ts, unpacked[2])
		if restricted < 0 {
			return NULL
		}
	}

	reqready := true
	interp := resolve_interp(ts, id, restricted != 0, reqready, "incref")
	if interp == nil {
		return NULL
	}

	if implieslink != 0 {
		// Decref to 0 will destroy the interpreter.
		_PyInterpreterState_RequireIDRef(interp, true)
	}
	_PyInterpreterState_IDIncref(interp)

	return Py_None
}

var _interpreters_decref_parser = &_PyArg_Parser{keywords: []string{"id", "restrict"}, fname: "decref"}

func interp_decref(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of decref, as in create.
	var id Value
	restricted := 0

	argsbuf := make([]Value, 2)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpreters_decref_parser, 1, 1, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	id = unpacked[0]
	noptargs := len(args.ObItem) + nkwargs - 1
	if noptargs != 0 && !unpacked[1].IsNULL() {
		restricted = PyObject_IsTrue(ts, unpacked[1])
		if restricted < 0 {
			return NULL
		}
	}

	reqready := true
	interp := resolve_interp(ts, id, restricted != 0, reqready, "decref")
	if interp == nil {
		return NULL
	}

	_PyInterpreterState_IDDecref(ts, interp)

	return Py_None
}

var _interpreters_capture_exception_parser = &_PyArg_Parser{keywords: []string{"exc"}, fname: "capture_exception"}

func capture_exception(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of capture_exception, as
	// in create.
	var exc_arg Value

	argsbuf := make([]Value, 1)
	nkwargs := 0
	if kwds != nil {
		nkwargs = PyDict_GET_SIZE(kwds)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil,
		_interpreters_capture_exception_parser, 0, 1, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	noptargs := len(args.ObItem) + nkwargs
	if noptargs != 0 {
		exc_arg = unpacked[0]
	}

	exc := exc_arg
	if exc.IsNULL() || Is(exc, Py_None) {
		exc = PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			return Py_None
		}
	} else if !PyExceptionInstance_Check(exc) {
		PyErr_Format(ts, PyExc_TypeError, "expected exception, got %R", exc)
		return NULL
	}
	var captured, formatted Value
	var res int

	info := _PyXI_NewExcInfo(ts, exc)
	if info == nil {
		goto finally
	}
	captured = _PyXI_ExcInfoAsObject(ts, info)
	if captured.IsNULL() {
		goto finally
	}

	formatted = _PyXI_FormatExcInfo(ts, info)
	if formatted.IsNULL() {
		captured = NULL
		goto finally
	}
	res = PyObject_SetAttrString(ts, captured, "formatted", formatted)
	if res < 0 {
		captured = NULL
		goto finally
	}

finally:
	_PyXI_FreeExcInfo(info)
	if !Is(exc, exc_arg) {
		if PyErr_Occurred(ts) != nil {
			PyErr_SetRaisedException(ts, exc)
		} else {
			_PyErr_ChainExceptions1(ts, exc)
		}
	}
	return captured
}

const capture_exception_doc = "capture_exception($module, /, exc=None)\n" +
	"--\n" +
	"\n" +
	"Return a snapshot of an exception.\n" +
	"\n" +
	"If \"exc\" is None then the current exception, if any, is used (but not\n" +
	"cleared).  The returned snapshot is the same as what\n" +
	"_interpreters.exec() returns."

var interpreters_module_functions = []PyMethodDef{
	{MlName: "new_config", MlMeth: methVarargsKw(interp_new_config),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: new_config_doc},

	{MlName: "create", MlMeth: methVarargsKw(interp_create),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: create_doc},
	{MlName: "destroy", MlMeth: methVarargsKw(interp_destroy),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: destroy_doc},
	{MlName: "list_all", MlMeth: methVarargsKw(interp_list_all),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: list_all_doc},
	{MlName: "get_current", MlMeth: methNoargs(interp_get_current),
		MlFlags: METH_NOARGS, MlDoc: get_current_doc},
	{MlName: "get_main", MlMeth: methNoargs(interp_get_main),
		MlFlags: METH_NOARGS, MlDoc: get_main_doc},

	{MlName: "is_running", MlMeth: methVarargsKw(interp_is_running),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: is_running_doc},
	{MlName: "get_config", MlMeth: methVarargsKw(interp_get_config),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: get_config_doc},
	{MlName: "whence", MlMeth: methVarargsKw(interp_whence),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: whence_doc},
	{MlName: "exec", MlMeth: methVarargsKw(interp_exec),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: exec_doc},
	{MlName: "call", MlMeth: methVarargsKw(interp_call_),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: call_doc},
	{MlName: "run_string", MlMeth: methVarargsKw(interp_run_string),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: run_string_doc},
	{MlName: "run_func", MlMeth: methVarargsKw(interp_run_func),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: run_func_doc},

	{MlName: "set___main___attrs", MlMeth: methVarargsKw(interp_set___main___attrs),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: set___main___attrs_doc},

	{MlName: "incref", MlMeth: methVarargsKw(interp_incref),
		MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc:   "incref($module, /, id, *, implieslink=False, restrict=False)\n--\n\n"},
	{MlName: "decref", MlMeth: methVarargsKw(interp_decref),
		MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc:   "decref($module, /, id, *, restrict=False)\n--\n\n"},

	{MlName: "is_shareable", MlMeth: methVarargsKw(object_is_shareable),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: is_shareable_doc},

	{MlName: "capture_exception", MlMeth: methVarargsKw(capture_exception),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: capture_exception_doc},
}

/* initialization function */

const interpreters_module_doc = "This module provides primitive operations to manage Python interpreters.\n" +
	"The 'interpreters' module provides a more convenient interface."

func interpreters_module_exec(ts *ThreadState, mod Value) int {
	state := &interpreters_module_state{}
	PyModule_SetState(mod, state)

	for _, w := range []struct {
		name  string
		value int
	}{
		{"UNKNOWN", _PyInterpreterState_WHENCE_UNKNOWN},
		{"RUNTIME", _PyInterpreterState_WHENCE_RUNTIME},
		{"LEGACY_CAPI", _PyInterpreterState_WHENCE_LEGACY_CAPI},
		{"CAPI", _PyInterpreterState_WHENCE_CAPI},
		{"XI", _PyInterpreterState_WHENCE_XI},
		{"STDLIB", _PyInterpreterState_WHENCE_STDLIB},
	} {
		if PyModule_AddIntConstant(ts, mod, "WHENCE_"+w.name, int64(w.value)) < 0 {
			return -1
		}
	}

	// exceptions
	if PyModule_AddType(ts, mod, PyExc_InterpreterError) < 0 {
		return -1
	}
	if PyModule_AddType(ts, mod, PyExc_InterpreterNotFoundError) < 0 {
		return -1
	}
	exctype := _PyXIData_GetNotShareableErrorType(ts)
	if PyModule_AddType(ts, mod, asType(exctype)) < 0 {
		return -1
	}

	if register_memoryview_xid(ts, mod, &state.XIBufferViewType) < 0 {
		return -1
	}

	return 0
}

var interpreters_moduledef = PyModuleDef{
	MName:    _interpreters_MODULE_NAME_STR,
	MDoc:     interpreters_module_doc,
	MMethods: interpreters_module_functions,
	MExec:    interpreters_module_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__interpreters makes the _interpreters module.
func PyInit__interpreters(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &interpreters_moduledef)
}

// We don't bother with Py_bf_releasebuffer since we don't need it.
var xiBufferView_slots = TypeSlots{PyBufferProcs: PyBufferProcs{BfGetbuffer: xibufferview_getbuf}}

func init() {
	// XIBufferViewType_spec. orochi: the type is static (see the header).
	XIBufferViewType = TypeObject{
		TpName:      _interpreters_MODULE_NAME_STR + ".CrossInterpreterBufferView",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(xibufferview)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_IMMUTABLETYPE,
		TypeSlots: &xiBufferView_slots,
		layout:    layoutOf[xibufferview](0),
	}
	registerStaticType(&XIBufferViewType)

	PyImport_AppendInittab(_interpreters_MODULE_NAME_STR, PyInit__interpreters)
}
