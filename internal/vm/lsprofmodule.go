// Translates Modules/_lsprof.c and Modules/clinic/_lsprof.c.h of CPython
// 3.15.3: the _lsprof module, the profiler of profiling.tracing and
// cProfile, over the events of sys.monitoring (monitoring.go). orochi:
//
//   - C creates the Profiler type per module with PyType_FromModuleAndSpec.
//     orochi shares one static type between interpreters, as its other
//     modules do. The two struct sequences are heap types of the module, as
//     in C, and the state of the module, which holds them, is one per
//     interpreter (lsprof_get_state), as getstats finds it through its
//     defining class in C.
//   - The critical sections of the methods are the GIL, as everywhere in
//     orochi.
//   - Go's collector frees the entries and the contexts, so there is no
//     POF_NOMEMORY for a failed allocation (newProfilerEntry sets it when
//     the description of a built-in function cannot be made), and no
//     deallocation. The callbacks that an enabled profiler has registered
//     refer to it, so it can go only after someone else took its tool id
//     (sys.monitoring.free_tool_id(2)). profiler_dealloc then also removes
//     the function of sys.setprofile, whoever set it; orochi leaves it.

package vm

import (
	"runtime"
	"sync"
	"time"
	"unsafe"
	"weak"
)

/************************************************************/
/* Written by Brett Rosen and Ted Czotter */

/* represents a function called from another function */
type ProfilerSubEntry struct {
	header             rotating_node_t // the key is the *ProfilerEntry
	tt                 PyTime_t
	it                 PyTime_t
	callcount          int64
	recursivecallcount int64
	recursionLevel     int64
}

/* represents a function or user defined block */
type ProfilerEntry struct {
	header             rotating_node_t // the key is the code object or *PyMethodDef
	userObj            Value           /* PyCodeObject, or a descriptive str for builtins */
	tt                 PyTime_t        /* total time in this entry */
	it                 PyTime_t        /* inline time in this entry (not in subcalls) */
	callcount          int64           /* how many times this was called */
	recursivecallcount int64           /* how many times called recursively */
	recursionLevel     int64
	calls              *rotating_node_t
}

type ProfilerContext struct {
	t0       PyTime_t
	subt     PyTime_t
	previous *ProfilerContext
	ctxEntry *ProfilerEntry
}

type ProfilerObject struct {
	Object
	profilerEntries         *rotating_node_t
	currentProfilerContext  *ProfilerContext
	freelistProfilerContext *ProfilerContext
	flags                   int
	activeTimers            uint /* may overlap if the profiler lock is released */
	externalTimer           Value
	externalTimerUnit       float64
	tool_id                 int
	missing                 Value
	random                  rotating_random // orochi: see rotatingtree.go
}

func ProfilerObject_CAST(op Value) *ProfilerObject { return cast[ProfilerObject](op.O) }

const (
	POF_ENABLED  = 0x001
	POF_SUBCALLS = 0x002
	POF_BUILTINS = 0x004
	POF_NOMEMORY = 0x100
)

// _lsprof_state is the state of the module. orochi: the type Profiler is
// ProfilerType (see the header).
type _lsprof_state struct {
	stats_entry_type    *TypeObject
	stats_subentry_type *TypeObject
}

// lsprofStates are the module states by interpreter.
var lsprofStates struct {
	sync.Mutex
	m map[weak.Pointer[Interpreter]]*_lsprof_state
}

// lsprof_get_state returns the state of the module in the interpreter of
// ts: that of its last execution, or nil before the first.
func lsprof_get_state(ts *ThreadState) *_lsprof_state {
	lsprofStates.Lock()
	defer lsprofStates.Unlock()
	return lsprofStates.m[weak.Make(ts.interp)]
}

// lsprof_set_state sets the state of the module in the interpreter of ts.
func lsprof_set_state(ts *ThreadState, state *_lsprof_state) {
	key := weak.Make(ts.interp)
	lsprofStates.Lock()
	defer lsprofStates.Unlock()
	if lsprofStates.m == nil {
		lsprofStates.m = make(map[weak.Pointer[Interpreter]]*_lsprof_state)
	}
	if lsprofStates.m[key] == nil {
		runtime.AddCleanup(ts.interp, func(key weak.Pointer[Interpreter]) {
			lsprofStates.Lock()
			delete(lsprofStates.m, key)
			lsprofStates.Unlock()
		}, key)
	}
	lsprofStates.m[key] = state
}

/*** External Timers ***/

func CallExternalTimer(ts *ThreadState, pObj *ProfilerObject) PyTime_t {
	o := _PyObject_CallNoArgs(ts, pObj.externalTimer)

	if o.IsNULL() {
		PyErr_FormatUnraisable(ts, "Exception ignored while calling "+
			"_lsprof timer %R", pObj.externalTimer)
		return 0
	}

	var result PyTime_t
	var err int
	if pObj.externalTimerUnit > 0.0 {
		/* interpret the result as an integer that will be scaled
		   in profiler_getstats() */
		var n int64
		err = PyLong_AsInt64(ts, o, &n)
		result = PyTime_t(n)
	} else {
		/* interpret the result as a double measured in seconds.
		   As the profiler works with PyTime_t internally
		   we convert it to a large integer */
		err = _PyTime_FromSecondsObject(ts, &result, o, _PyTime_ROUND_FLOOR)
	}
	if err < 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored while calling "+
			"_lsprof timer %R", pObj.externalTimer)
		return 0
	}
	return result
}

func call_timer(ts *ThreadState, pObj *ProfilerObject) PyTime_t {
	if !pObj.externalTimer.IsNULL() {
		/* Converting or releasing the result and reporting an unraisable
		   exception can all run Python code. */
		pObj.activeTimers++
		result := CallExternalTimer(ts, pObj)
		pObj.activeTimers--
		return result
	}
	// orochi: PyTime_PerfCounterRaw(&t) enters and leaves the runtime's
	// system call state on darwin, at each end of each call that is
	// profiled. The runtime's own reading of the same clock does not, and
	// only the differences of the times are used.
	return PyTime_t(time.Since(profiler_epoch))
}

// profiler_epoch is what call_timer counts from.
var profiler_epoch = time.Now()

/*** ProfilerObject ***/

func normalizeUserObj(ts *ThreadState, obj Value) Value {
	if !PyCFunction_Check(obj) {
		return obj
	}
	/* Replace built-in function objects with a descriptive string
	   because of built-in methods -- keeping a reference to
	   __self__ is probably not a good idea. */
	fn := cast[PyCFunctionObject](obj.O)

	if fn.mSelf.IsNULL() {
		/* built-in function: look up the module name */
		mod := fn.mModule
		modname := NULL
		if !mod.IsNULL() {
			if PyUnicode_Check(mod) {
				modname = mod
			} else if PyModule_Check(mod) {
				modname = PyModule_GetNameObject(ts, mod)
				if modname.IsNULL() {
					PyErr_Clear(ts)
				}
			}
		}
		if !modname.IsNULL() {
			if !_PyUnicode_EqualToASCIIString(asStr(modname), "builtins") {
				return PyUnicode_FromFormat(ts, "<%U.%s>", modname,
					fn.mMl.MlName)
			}
		}
		return PyUnicode_FromFormat(ts, "<%s>", fn.mMl.MlName)
	}
	/* built-in method: try to return
	   repr(getattr(type(__self__), __name__))
	*/
	self := fn.mSelf
	name := PyUnicode_FromString(fn.mMl.MlName)
	modname := fn.mModule

	if !name.IsNULL() {
		mo := _PyType_Lookup(ts, Py_TYPE(self), asStr(name))
		if !mo.IsNULL() {
			res := PyObject_Repr(ts, mo)
			if !res.IsNULL() {
				return res
			}
		}
	}
	/* Otherwise, use __module__ */
	PyErr_Clear(ts)
	if !modname.IsNULL() && PyUnicode_Check(modname) {
		return PyUnicode_FromFormat(ts, "<built-in method %S.%s>",
			modname, fn.mMl.MlName)
	}
	return PyUnicode_FromFormat(ts, "<built-in method %s>",
		fn.mMl.MlName)
}

func newProfilerEntry(ts *ThreadState, pObj *ProfilerObject, key unsafe.Pointer, userObj Value) *ProfilerEntry {
	userObj = normalizeUserObj(ts, userObj)
	if userObj.IsNULL() {
		PyErr_Clear(ts)
		pObj.flags |= POF_NOMEMORY
		return nil
	}
	self := &ProfilerEntry{userObj: userObj}
	self.header.key = key
	RotatingTree_Add(&pObj.profilerEntries, &self.header)
	return self
}

func getEntry(pObj *ProfilerObject, key unsafe.Pointer) *ProfilerEntry {
	return (*ProfilerEntry)(unsafe.Pointer(RotatingTree_Get(&pObj.random, &pObj.profilerEntries, key)))
}

func getSubEntry(pObj *ProfilerObject, caller *ProfilerEntry, entry *ProfilerEntry) *ProfilerSubEntry {
	return (*ProfilerSubEntry)(unsafe.Pointer(RotatingTree_Get(&pObj.random, &caller.calls,
		unsafe.Pointer(entry))))
}

func newSubEntry(caller *ProfilerEntry, entry *ProfilerEntry) *ProfilerSubEntry {
	self := &ProfilerSubEntry{}
	self.header.key = unsafe.Pointer(entry)
	RotatingTree_Add(&caller.calls, &self.header)
	return self
}

func clearEntries(pObj *ProfilerObject) {
	pObj.profilerEntries = nil
	/* release the memory hold by the ProfilerContexts */
	pObj.currentProfilerContext = nil
	pObj.freelistProfilerContext = nil
}

func initContext(ts *ThreadState, pObj *ProfilerObject, self *ProfilerContext, entry *ProfilerEntry) {
	self.ctxEntry = entry
	self.subt = 0
	self.previous = pObj.currentProfilerContext
	pObj.currentProfilerContext = self
	entry.recursionLevel++
	if pObj.flags&POF_SUBCALLS != 0 && self.previous != nil {
		/* find or create an entry for me in my caller's entry */
		caller := self.previous.ctxEntry
		subentry := getSubEntry(pObj, caller, entry)
		if subentry == nil {
			subentry = newSubEntry(caller, entry)
		}
		subentry.recursionLevel++
	}
	self.t0 = call_timer(ts, pObj)
}

// profilerStop is Stop of _lsprof.c.
func profilerStop(ts *ThreadState, pObj *ProfilerObject, self *ProfilerContext, entry *ProfilerEntry) {
	tt := call_timer(ts, pObj) - self.t0
	it := tt - self.subt
	if self.previous != nil {
		self.previous.subt += tt
	}
	pObj.currentProfilerContext = self.previous
	entry.recursionLevel--
	if entry.recursionLevel == 0 {
		entry.tt += tt
	} else {
		entry.recursivecallcount++
	}
	entry.it += it
	entry.callcount++
	if pObj.flags&POF_SUBCALLS != 0 && self.previous != nil {
		/* find or create an entry for me in my caller's entry */
		caller := self.previous.ctxEntry
		subentry := getSubEntry(pObj, caller, entry)
		if subentry != nil {
			subentry.recursionLevel--
			if subentry.recursionLevel == 0 {
				subentry.tt += tt
			} else {
				subentry.recursivecallcount++
			}
			subentry.it += it
			subentry.callcount++
		}
	}
}

// ptrace_enter_call. orochi: for a built-in function or method, userObj and
// self_arg are the callable and first argument of the event, which only a new
// entry makes the bound method of (see get_methoddef_from_callable); self_arg
// is NULL for a code object.
func ptrace_enter_call(ts *ThreadState, pObj *ProfilerObject, key unsafe.Pointer, userObj, self_arg Value) {
	/* entering a call to the function identified by 'key'
	   (which can be a PyCodeObject or a PyMethodDef pointer) */

	/* Events raised by the external timer must be ignored: it can run
	   arbitrary code while a context is still being unwound. */
	if pObj.activeTimers != 0 {
		return
	}

	/* In the case of entering a generator expression frame via a
	 * throw (gen_send_ex(.., 1)), we may already have an
	 * Exception set here. We must not mess around with this
	 * exception, and some of the code under here assumes that
	 * PyErr_* is its own to mess around with, so we have to
	 * save and restore any current exception. */
	exc := PyErr_GetRaisedException(ts)

	profEntry := getEntry(pObj, key)
	if profEntry == nil {
		if !self_arg.IsNULL() {
			userObj = get_cfunc_from_callable(ts, userObj, self_arg, pObj.missing)
		}
		profEntry = newProfilerEntry(ts, pObj, key, userObj)
	}
	if profEntry != nil {
		/* grab a ProfilerContext out of the free list */
		pContext := pObj.freelistProfilerContext
		if pContext != nil {
			pObj.freelistProfilerContext = pContext.previous
		} else {
			/* free list exhausted, allocate a new one */
			pContext = &ProfilerContext{}
		}
		initContext(ts, pObj, pContext, profEntry)
	}

	PyErr_SetRaisedException(ts, exc)
}

func ptrace_leave_call(ts *ThreadState, pObj *ProfilerObject, key unsafe.Pointer) {
	/* leaving a call to the function identified by 'key' */
	if pObj.activeTimers != 0 {
		return
	}

	pContext := pObj.currentProfilerContext
	if pContext == nil {
		return
	}
	profEntry := getEntry(pObj, key)
	if profEntry != nil {
		profilerStop(ts, pObj, pContext, profEntry)
	} else {
		pObj.currentProfilerContext = pContext.previous
	}
	/* put pContext into the free list */
	pContext.previous = pObj.freelistProfilerContext
	pObj.freelistProfilerContext = pContext
}

func profiler_pending_exception(ts *ThreadState, pObj *ProfilerObject) int {
	if pObj.flags&POF_NOMEMORY != 0 {
		pObj.flags -= POF_NOMEMORY
		PyErr_SetString(ts, PyExc_MemoryError,
			"memory was exhausted while profiling")
		return -1
	}
	return 0
}

/************************************************************/

var profiler_entry_fields = []PyStructSequence_Field{
	{"code", "code object or built-in function name"},
	{"callcount", "how many times this was called"},
	{"reccallcount", "how many times called recursively"},
	{"totaltime", "total time in this entry"},
	{"inlinetime", "inline time in this entry (not in subcalls)"},
	{"calls", "details of the calls"},
}

var profiler_subentry_fields = []PyStructSequence_Field{
	{"code", "called code object or built-in function name"},
	{"callcount", "how many times this is called"},
	{"reccallcount", "how many times this is called recursively"},
	{"totaltime", "total time spent in this call"},
	{"inlinetime", "inline time (not in further subcalls)"},
}

var profiler_entry_desc = PyStructSequence_Desc{
	Name:        "_lsprof.profiler_entry",
	Fields:      profiler_entry_fields,
	NInSequence: 6,
}

var profiler_subentry_desc = PyStructSequence_Desc{
	Name:        "_lsprof.profiler_subentry",
	Fields:      profiler_subentry_fields,
	NInSequence: 5,
}

type statscollector_t struct {
	list    *ListObject
	sublist Value
	factor  float64
	state   *_lsprof_state
}

func statsForSubEntry(ts *ThreadState, node *rotating_node_t, collect *statscollector_t) int {
	sentry := (*ProfilerSubEntry)(unsafe.Pointer(node))
	entry := (*ProfilerEntry)(sentry.header.key)
	sinfo := PyObject_CallOneArg(ts, typeValue(collect.state.stats_subentry_type),
		PyTuple_Pack(
			entry.userObj,
			PyLong_FromLong(sentry.callcount),
			PyLong_FromLong(sentry.recursivecallcount),
			PyFloat_FromDouble(collect.factor*float64(sentry.tt)),
			PyFloat_FromDouble(collect.factor*float64(sentry.it))))
	if sinfo.IsNULL() {
		return -1
	}
	return PyList_Append(ts, collect.sublist, sinfo)
}

func statsForEntry(ts *ThreadState, node *rotating_node_t, collect *statscollector_t) int {
	entry := (*ProfilerEntry)(unsafe.Pointer(node))
	if entry.callcount == 0 {
		return 0 /* skip */
	}

	if entry.calls != nil {
		collect.sublist = PyList_New(0).value()
		if RotatingTree_Enum(entry.calls, func(node *rotating_node_t) int {
			return statsForSubEntry(ts, node, collect)
		}) != 0 {
			return -1
		}
	} else {
		collect.sublist = Py_None
	}

	info := PyObject_CallOneArg(ts, typeValue(collect.state.stats_entry_type),
		PyTuple_Pack(
			entry.userObj,
			PyLong_FromLong(entry.callcount),
			PyLong_FromLong(entry.recursivecallcount),
			PyFloat_FromDouble(collect.factor*float64(entry.tt)),
			PyFloat_FromDouble(collect.factor*float64(entry.it)),
			collect.sublist))
	if info.IsNULL() {
		return -1
	}
	return PyList_Append(ts, collect.list.value(), info)
}

func _lsprof_Profiler_getstats_impl(ts *ThreadState, self *ProfilerObject) Value {
	var collect statscollector_t
	collect.state = lsprof_get_state(ts)
	if profiler_pending_exception(ts, self) != 0 {
		return NULL
	}
	if self.externalTimer.IsNULL() || self.externalTimerUnit == 0.0 {
		onesec := _PyTime_FromSeconds(1)
		collect.factor = float64(1) / float64(onesec)
	} else {
		collect.factor = self.externalTimerUnit
	}

	collect.list = PyList_New(0)
	if RotatingTree_Enum(self.profilerEntries, func(node *rotating_node_t) int {
		return statsForEntry(ts, node, &collect)
	}) != 0 {
		return NULL
	}
	return collect.list.value()
}

func profiler_setSubcalls(pObj *ProfilerObject, nvalue int) {
	if nvalue == 0 {
		pObj.flags &^= POF_SUBCALLS
	} else if nvalue > 0 {
		pObj.flags |= POF_SUBCALLS
	}
}

func profiler_setBuiltins(pObj *ProfilerObject, nvalue int) {
	if nvalue == 0 {
		pObj.flags &^= POF_BUILTINS
	} else if nvalue > 0 {
		pObj.flags |= POF_BUILTINS
	}
}

func _lsprof_Profiler__pystart_callback_impl(ts *ThreadState, self *ProfilerObject, code, instruction_offset Value) Value {
	ptrace_enter_call(ts, self, unsafe.Pointer(code.O), code, NULL)

	return Py_None
}

func _lsprof_Profiler__pythrow_callback_impl(ts *ThreadState, self *ProfilerObject, code, instruction_offset,
	exception Value) Value {
	ptrace_enter_call(ts, self, unsafe.Pointer(code.O), code, NULL)

	return Py_None
}

func _lsprof_Profiler__pyreturn_callback_impl(ts *ThreadState, self *ProfilerObject, code, instruction_offset,
	retval Value) Value {
	ptrace_leave_call(ts, self, unsafe.Pointer(code.O))

	return Py_None
}

// get_cfunc_from_callable returns the built-in function or method that a call
// of callable with the first argument self_arg runs, or NULL.
func get_cfunc_from_callable(ts *ThreadState, callable, self_arg, missing Value) Value {
	if PyCFunction_Check(callable) {
		return callable
	}
	if Py_IS_TYPE(callable, &PyMethodDescr_Type) {
		/* For backwards compatibility need to
		 * convert to builtin method */

		/* If no arg, skip */
		if Is(self_arg, missing) {
			return NULL
		}
		meth := Py_TYPE(callable).TpDescrGet(ts,
			callable, self_arg, typeValue(Py_TYPE(self_arg)))
		if meth.IsNULL() {
			PyErr_Clear(ts)
			return NULL
		}
		if PyCFunction_Check(meth) {
			return meth
		}
	}
	return NULL
}

// get_methoddef_from_callable returns the m_ml of what get_cfunc_from_callable
// returns, or nil for NULL. orochi: C makes the bound method of a method
// descriptor at each CALL and C_RETURN event, only for its m_ml, except in a
// new entry; here that is the descriptor's, after the check of method_get.
func get_methoddef_from_callable(callable, self_arg, missing Value) *PyMethodDef {
	if PyCFunction_Check(callable) {
		return cast[PyCFunctionObject](callable.O).mMl
	}
	if Py_IS_TYPE(callable, &PyMethodDescr_Type) {
		descr := cast[PyMethodDescrObject](callable.O)
		if !Is(self_arg, missing) && PyObject_TypeCheck(self_arg, descr.dType) {
			return descr.dMethod
		}
	}
	return nil
}

func _lsprof_Profiler__ccall_callback_impl(ts *ThreadState, self *ProfilerObject, code, instruction_offset,
	callable, self_arg Value) Value {
	if self.flags&POF_BUILTINS != 0 {
		ml := get_methoddef_from_callable(callable, self_arg, self.missing)

		if ml != nil {
			ptrace_enter_call(ts, self,
				unsafe.Pointer(ml),
				callable, self_arg)
		}
	}
	return Py_None
}

func _lsprof_Profiler__creturn_callback_impl(ts *ThreadState, self *ProfilerObject, code, instruction_offset,
	callable, self_arg Value) Value {
	if self.flags&POF_BUILTINS != 0 {
		ml := get_methoddef_from_callable(callable, self_arg, self.missing)

		if ml != nil {
			ptrace_leave_call(ts, self,
				unsafe.Pointer(ml))
		}
	}
	return Py_None
}

var profiler_callback_table = []struct {
	event           int
	callback_method string
}{
	{PY_MONITORING_EVENT_PY_START, "_pystart_callback"},
	{PY_MONITORING_EVENT_PY_RESUME, "_pystart_callback"},
	{PY_MONITORING_EVENT_PY_THROW, "_pythrow_callback"},
	{PY_MONITORING_EVENT_PY_RETURN, "_pyreturn_callback"},
	{PY_MONITORING_EVENT_PY_YIELD, "_pyreturn_callback"},
	{PY_MONITORING_EVENT_PY_UNWIND, "_pyreturn_callback"},
	{PY_MONITORING_EVENT_CALL, "_ccall_callback"},
	{PY_MONITORING_EVENT_C_RETURN, "_creturn_callback"},
	{PY_MONITORING_EVENT_C_RAISE, "_creturn_callback"},
}

// profiler_call_monitoring is PyObject_CallMethod(monitoring, name, ...).
func profiler_call_monitoring(ts *ThreadState, monitoring Value, name string, args ...Value) Value {
	return PyObject_CallMethodObjArgs(ts, monitoring, PyUnicode_FromString(name), args...)
}

func _lsprof_Profiler_enable_impl(ts *ThreadState, self *ProfilerObject, subcalls, builtins int) Value {
	all_events := 0
	profiler_setSubcalls(self, subcalls)
	profiler_setBuiltins(self, builtins)

	monitoring := _PySys_GetRequiredAttrString(ts, "monitoring")
	if monitoring.IsNULL() {
		return NULL
	}

	tool_id := PyLong_FromLong(int64(self.tool_id))
	check := profiler_call_monitoring(ts, monitoring,
		"use_tool_id",
		tool_id, PyUnicode_FromString("cProfile"))
	if check.IsNULL() {
		return NULL
	}

	for _, entry := range profiler_callback_table {
		event := 1 << entry.event
		callback := PyObject_GetAttrString(ts, valueOf(self), entry.callback_method)
		if callback.IsNULL() {
			return NULL
		}
		register_result := profiler_call_monitoring(ts, monitoring, "register_callback",
			tool_id,
			PyLong_FromLong(int64(event)), callback)
		if register_result.IsNULL() {
			return NULL
		}
		all_events |= event
	}

	event_result := profiler_call_monitoring(ts, monitoring, "set_events",
		tool_id, PyLong_FromLong(int64(all_events)))
	if event_result.IsNULL() {
		return NULL
	}

	self.flags |= POF_ENABLED
	return Py_None
}

func profiler_flush_unmatched(ts *ThreadState, pObj *ProfilerObject) {
	for pObj.currentProfilerContext != nil {
		pContext := pObj.currentProfilerContext
		profEntry := pContext.ctxEntry
		if profEntry != nil {
			profilerStop(ts, pObj, pContext, profEntry)
		} else {
			pObj.currentProfilerContext = pContext.previous
		}
	}
}

func _lsprof_Profiler_disable_impl(ts *ThreadState, self *ProfilerObject) Value {
	if self.activeTimers != 0 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot disable profiler in external timer")
		return NULL
	}
	if self.flags&POF_ENABLED != 0 {
		monitoring := _PySys_GetRequiredAttrString(ts, "monitoring")

		if monitoring.IsNULL() {
			return NULL
		}

		tool_id := PyLong_FromLong(int64(self.tool_id))
		for _, entry := range profiler_callback_table {
			result := profiler_call_monitoring(ts, monitoring, "register_callback", tool_id,
				PyLong_FromLong(1<<entry.event), Py_None)
			if result.IsNULL() {
				return NULL
			}
		}

		result := profiler_call_monitoring(ts, monitoring, "set_events", tool_id, PyLong_FromLong(0))
		if result.IsNULL() {
			return NULL
		}

		result = profiler_call_monitoring(ts, monitoring, "free_tool_id", tool_id)
		if result.IsNULL() {
			return NULL
		}

		self.flags &^= POF_ENABLED
		profiler_flush_unmatched(ts, self)
	}

	if profiler_pending_exception(ts, self) != 0 {
		return NULL
	}
	return Py_None
}

func _lsprof_Profiler_clear_impl(ts *ThreadState, self *ProfilerObject) Value {
	if self.activeTimers != 0 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot clear profiler in external timer")
		return NULL
	}
	clearEntries(self)
	return Py_None
}

// profiler_traverse is the tp_traverse of the type Profiler, for
// gc.get_referents (gcreferents.go).
func profiler_traverse(s *gcReferentScanner, op Value) {
	self := ProfilerObject_CAST(op)
	if tp := Py_TYPE(op); tp == &ProfilerType { // subtype_traverse visits the heap types
		s.visit(typeValue(tp))
	}
	s.visit(self.externalTimer)
	s.visit(self.missing)
}

func profiler_init_impl(ts *ThreadState, self *ProfilerObject, timer Value, timeunit float64,
	subcalls, builtins int) int {
	if self.activeTimers != 0 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot initialize profiler in external timer")
		return -1
	}
	profiler_setSubcalls(self, subcalls)
	profiler_setBuiltins(self, builtins)
	if Is(timer, Py_None) {
		timer = NULL
	}
	self.externalTimerUnit = timeunit
	self.externalTimer = timer
	self.tool_id = PY_MONITORING_PROFILER_ID

	monitoring := _PySys_GetRequiredAttrString(ts, "monitoring")
	if monitoring.IsNULL() {
		return -1
	}
	self.missing = PyObject_GetAttrString(ts, monitoring, "MISSING")
	if self.missing.IsNULL() {
		return -1
	}
	return 0
}

func _lsprof_exec(ts *ThreadState, module Value) int {
	state := &_lsprof_state{}

	// orochi: ProfilerType is static and ready (registerStaticType).
	if PyModule_AddType(ts, module, &ProfilerType) < 0 {
		return -1
	}

	state.stats_entry_type = PyStructSequence_NewType(ts, &profiler_entry_desc)
	if state.stats_entry_type == nil {
		return -1
	}
	if PyModule_AddType(ts, module, state.stats_entry_type) < 0 {
		return -1
	}

	state.stats_subentry_type = PyStructSequence_NewType(ts, &profiler_subentry_desc)
	if state.stats_subentry_type == nil {
		return -1
	}
	if PyModule_AddType(ts, module, state.stats_subentry_type) < 0 {
		return -1
	}

	lsprof_set_state(ts, state)
	return 0
}

/* Modules/clinic/_lsprof.c.h */

const _lsprof_Profiler_getstats__doc__ = "getstats($self, /)\n" +
	"--\n" +
	"\n" +
	"list of profiler_entry objects.\n" +
	"\n" +
	"getstats() -> list of profiler_entry objects\n" +
	"\n" +
	"Return all information collected by the profiler.\n" +
	"Each profiler_entry is a tuple-like object with the\n" +
	"following attributes:\n" +
	"\n" +
	"    code          code object\n" +
	"    callcount     how many times this was called\n" +
	"    reccallcount  how many times called recursively\n" +
	"    totaltime     total time in this entry\n" +
	"    inlinetime    inline time in this entry (not in subcalls)\n" +
	"    calls         details of the calls\n" +
	"\n" +
	"The calls attribute is either None or a list of\n" +
	"profiler_subentry objects:\n" +
	"\n" +
	"    code          called code object\n" +
	"    callcount     how many times this is called\n" +
	"    reccallcount  how many times this is called recursively\n" +
	"    totaltime     total time spent in this call\n" +
	"    inlinetime    inline time (not in further subcalls)"

func _lsprof_Profiler_getstats(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "getstats() takes no arguments")
		return NULL
	}
	return _lsprof_Profiler_getstats_impl(ts, ProfilerObject_CAST(self))
}

const _lsprof_Profiler__pystart_callback__doc__ = "_pystart_callback($self, code, instruction_offset, /)\n" +
	"--\n" +
	"\n"

func _lsprof_Profiler__pystart_callback(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "_pystart_callback", len(args), 2, 2) {
		return NULL
	}
	return _lsprof_Profiler__pystart_callback_impl(ts, ProfilerObject_CAST(self), args[0], args[1])
}

const _lsprof_Profiler__pythrow_callback__doc__ = "_pythrow_callback($self, code, instruction_offset, exception, /)\n" +
	"--\n" +
	"\n"

func _lsprof_Profiler__pythrow_callback(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "_pythrow_callback", len(args), 3, 3) {
		return NULL
	}
	return _lsprof_Profiler__pythrow_callback_impl(ts, ProfilerObject_CAST(self), args[0], args[1], args[2])
}

const _lsprof_Profiler__pyreturn_callback__doc__ = "_pyreturn_callback($self, code, instruction_offset, retval, /)\n" +
	"--\n" +
	"\n"

func _lsprof_Profiler__pyreturn_callback(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "_pyreturn_callback", len(args), 3, 3) {
		return NULL
	}
	return _lsprof_Profiler__pyreturn_callback_impl(ts, ProfilerObject_CAST(self), args[0], args[1], args[2])
}

const _lsprof_Profiler__ccall_callback__doc__ = "_ccall_callback($self, code, instruction_offset, callable, self_arg, /)\n" +
	"--\n" +
	"\n"

func _lsprof_Profiler__ccall_callback(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "_ccall_callback", len(args), 4, 4) {
		return NULL
	}
	return _lsprof_Profiler__ccall_callback_impl(ts, ProfilerObject_CAST(self), args[0], args[1], args[2], args[3])
}

const _lsprof_Profiler__creturn_callback__doc__ = "_creturn_callback($self, code, instruction_offset, callable, self_arg,\n" +
	"                  /)\n" +
	"--\n" +
	"\n"

func _lsprof_Profiler__creturn_callback(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "_creturn_callback", len(args), 4, 4) {
		return NULL
	}
	return _lsprof_Profiler__creturn_callback_impl(ts, ProfilerObject_CAST(self), args[0], args[1], args[2], args[3])
}

const _lsprof_Profiler_enable__doc__ = "enable($self, /, subcalls=True, builtins=True)\n" +
	"--\n" +
	"\n" +
	"Start collecting profiling information.\n" +
	"\n" +
	"  subcalls\n" +
	"    If True, also records for each function\n" +
	"    statistics separated according to its current caller.\n" +
	"  builtins\n" +
	"    If True, records the time spent in\n" +
	"    built-in functions separately from their caller."

var _lsprof_Profiler_enable_parser = _PyArg_Parser{
	keywords: []string{"subcalls", "builtins"},
	fname:    "enable",
}

func _lsprof_Profiler_enable(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var returnValue Value
	var argsbuf [2]Value
	nargs := builtinNargs(args, kwnames)
	noptargs := len(args)
	subcalls := 1
	builtins := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_lsprof_Profiler_enable_parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		subcalls = PyObject_IsTrue(ts, args[0])
		if subcalls < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	builtins = PyObject_IsTrue(ts, args[1])
	if builtins < 0 {
		goto exit
	}
skip_optional_pos:
	returnValue = _lsprof_Profiler_enable_impl(ts, ProfilerObject_CAST(self), subcalls, builtins)

exit:
	return returnValue
}

const _lsprof_Profiler_disable__doc__ = "disable($self, /)\n" +
	"--\n" +
	"\n" +
	"Stop collecting profiling information."

func _lsprof_Profiler_disable(ts *ThreadState, self Value) Value {
	return _lsprof_Profiler_disable_impl(ts, ProfilerObject_CAST(self))
}

const _lsprof_Profiler_clear__doc__ = "clear($self, /)\n" +
	"--\n" +
	"\n" +
	"Clear all profiling information collected so far."

func _lsprof_Profiler_clear(ts *ThreadState, self Value) Value {
	return _lsprof_Profiler_clear_impl(ts, ProfilerObject_CAST(self))
}

const profiler_init__doc__ = "Profiler(timer=None, timeunit=0.0, subcalls=True, builtins=True)\n" +
	"--\n" +
	"\n" +
	"Build a profiler object using the specified timer function.\n" +
	"\n" +
	"The default timer is a fast built-in one based on real time.\n" +
	"For custom timer functions returning integers, 'timeunit' can\n" +
	"be a float specifying a scale (that is, how long each integer unit\n" +
	"is, in seconds)."

var profiler_init_parser = _PyArg_Parser{
	keywords: []string{"timer", "timeunit", "subcalls", "builtins"},
	fname:    "Profiler",
}

func profiler_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var argsbuf [4]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	timer := NULL
	timeunit := 0.0
	subcalls := 1
	builtins := 1

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &profiler_init_parser,
		/*minpos*/ 0 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		timer = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[1].IsNULL() {
		timeunit = PyFloat_AsDouble(ts, fastargs[1])
		if timeunit == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[2].IsNULL() {
		subcalls = PyObject_IsTrue(ts, fastargs[2])
		if subcalls < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	builtins = PyObject_IsTrue(ts, fastargs[3])
	if builtins < 0 {
		goto exit
	}
skip_optional_pos:
	return_value = profiler_init_impl(ts, ProfilerObject_CAST(self), timer, timeunit, subcalls, builtins)

exit:
	return return_value
}

var profiler_methods = []PyMethodDef{
	{MlName: "getstats", MlMeth: methMethod(_lsprof_Profiler_getstats), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _lsprof_Profiler_getstats__doc__},
	{MlName: "enable", MlMeth: methFastcallKw(_lsprof_Profiler_enable), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _lsprof_Profiler_enable__doc__},
	{MlName: "disable", MlMeth: methNoargs(_lsprof_Profiler_disable), MlFlags: METH_NOARGS, MlDoc: _lsprof_Profiler_disable__doc__},
	{MlName: "clear", MlMeth: methNoargs(_lsprof_Profiler_clear), MlFlags: METH_NOARGS, MlDoc: _lsprof_Profiler_clear__doc__},
	{MlName: "_pystart_callback", MlMeth: methFastcall(_lsprof_Profiler__pystart_callback), MlFlags: METH_FASTCALL, MlDoc: _lsprof_Profiler__pystart_callback__doc__},
	{MlName: "_pythrow_callback", MlMeth: methFastcall(_lsprof_Profiler__pythrow_callback), MlFlags: METH_FASTCALL, MlDoc: _lsprof_Profiler__pythrow_callback__doc__},
	{MlName: "_pyreturn_callback", MlMeth: methFastcall(_lsprof_Profiler__pyreturn_callback), MlFlags: METH_FASTCALL, MlDoc: _lsprof_Profiler__pyreturn_callback__doc__},
	{MlName: "_ccall_callback", MlMeth: methFastcall(_lsprof_Profiler__ccall_callback), MlFlags: METH_FASTCALL, MlDoc: _lsprof_Profiler__ccall_callback__doc__},
	{MlName: "_creturn_callback", MlMeth: methFastcall(_lsprof_Profiler__creturn_callback), MlFlags: METH_FASTCALL, MlDoc: _lsprof_Profiler__creturn_callback__doc__},
}

// ProfilerType is the type Profiler (C's per-module type; see the header).
var ProfilerType TypeObject

// _lsprofmodule is the definition of the _lsprof module.
var _lsprofmodule = PyModuleDef{
	MName:  "_lsprof",
	MDoc:   "Fast profiler",
	MExec:  _lsprof_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__lsprof makes the _lsprof module.
func PyInit__lsprof(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_lsprofmodule)
}

func init() {
	// _lsprof_profiler_type_spec. orochi: the type is static (see the
	// header).
	ProfilerType = TypeObject{
		TpName:      "_lsprof.Profiler",
		TpBasicsize: 80, // sizeof(ProfilerObject)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:     profiler_init__doc__,
		TpMethods: profiler_methods,
		TpInit:    profiler_init,
		specSlots: true,
		layout:    layoutOf[ProfilerObject](0),
	}
	registerStaticType(&ProfilerType)

	PyImport_AppendInittab("_lsprof", PyInit__lsprof)
}
