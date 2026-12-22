// Translates Python/legacy_tracing.c of CPython 3.15.3: sys.settrace and
// sys.setprofile as legacy events layered on sys.monitoring. CPython puts
// small vectorcall objects in the monitoring callback table; orochi calls
// the equivalent handlers directly for the two reserved tool ids.

package vm

const (
	PyTrace_CALL        = 0
	PyTrace_EXCEPTION   = 1
	PyTrace_LINE        = 2
	PyTrace_RETURN      = 3
	PyTrace_C_CALL      = 4
	PyTrace_C_EXCEPTION = 5
	PyTrace_C_RETURN    = 6
	PyTrace_OPCODE      = 7
)

// legacyWhatString returns the static string of the event what for the
// profile and trace functions (whatstrings of Python/sysmodule.c).
func legacyWhatString(ts *ThreadState, what int) Value {
	whatstrings := [8]*StrObject{
		_Py_ID.call,
		_Py_ID.exception,
		_Py_ID.line,
		_Py_ID.return_,
		_Py_ID.c_call,
		_Py_ID.c_exception,
		_Py_ID.c_return,
		_Py_ID.opcode,
	}
	return whatstrings[what].value()
}

// legacyCurrentFrame returns the frame object visible to the legacy hook.
func legacyCurrentFrame(ts *ThreadState) *PyFrameObject {
	frame := PyEval_GetFrame(ts)
	if frame == nil {
		PyErr_SetString(ts, PyExc_SystemError, "Missing frame when calling trace function.")
	}
	return frame
}

// callLegacyHook is call_trampoline: invoke the Python hook with
// (frame, event-name, arg).
func callLegacyHook(ts *ThreadState, callback Value, frame *PyFrameObject, what int, arg Value) Value {
	if arg.IsNULL() {
		arg = Py_None
	}
	return vectorcallStack(ts, callback, []Value{valueOf(frame), legacyWhatString(ts, what), arg}, nil)
}

// legacyProfileHook is profile_trampoline. A hook error turns profiling off.
func legacyProfileHook(ts *ThreadState, frame *PyFrameObject, what int, arg Value) int {
	profile := ts.profileObj
	if profile.IsNULL() {
		return 0
	}
	result := callLegacyHook(ts, profile, frame, what, arg)
	if result.IsNULL() {
		_PyEval_SetProfile(ts, NULL)
		return -1
	}
	return 0
}

// legacyTraceHook is trace_trampoline. A non-None result becomes the frame's
// local trace function; None leaves the existing one unchanged.
func legacyTraceHook(ts *ThreadState, frame *PyFrameObject, what int, arg Value) int {
	if what != PyTrace_LINE && what != PyTrace_OPCODE && frame.fTraceOpcodes {
		if _PyEval_SetOpcodeTrace(ts, frame, true) != 0 {
			return -1
		}
	}
	callback := ts.traceObj
	if what != PyTrace_CALL {
		callback = frame.fTrace
	}
	if callback.IsNULL() {
		return 0
	}
	result := callLegacyHook(ts, callback, frame, what, arg)
	if result.IsNULL() {
		_PyEval_SetTrace(ts, NULL)
		frame.fTrace = NULL
		return -1
	}
	if !Is(result, Py_None) {
		frame.fTrace = result
	}
	return 0
}

func legacyProfileCall(ts *ThreadState, frame *PyFrameObject, what int, arg Value) int {
	if ts.profileObj.IsNULL() {
		return 0
	}
	return legacyProfileHook(ts, frame, what, arg)
}

// legacyExceptionTuple makes the (type, value, traceback) argument of a
// legacy exception event.
func legacyExceptionTuple(ts *ThreadState, exc Value) Value {
	typ := typeValue(Py_TYPE(exc))
	tb := PyException_GetTraceback(exc)
	if tb.IsNULL() {
		tb = Py_None
	}
	return PyTuple_Pack(typ, exc, tb)
}

// legacyExitLine returns the line exposed for a return, yield or unwind
// event. CPython's duplicate_exits_without_lineno gives every exit
// instruction a line. When orochi's shared exit block still has no position,
// the line of the path that reached it is the nearest preceding instruction
// with one.
func legacyExitLine(frame *PyFrameObject) int {
	line := PyFrame_GetLineNumber(frame)
	if line >= 0 {
		return line
	}
	iframe := frame.fFrame
	co := _PyFrame_GetCode(iframe)
	for pc := iframe.instrPtr - 1; pc >= 0; pc-- {
		if l := monitoringLine(co, pc); l >= 0 {
			return int(l)
		}
	}
	return -1
}

func legacySetExitLine(frame *PyFrameObject, call func() int) int {
	line := legacyExitLine(frame)
	if line < 0 {
		return call()
	}
	old := frame.fLineno
	frame.fLineno = line
	err := call()
	frame.fLineno = old
	return err
}

// legacyTraceLine is trace_line: suppress line events when f_trace_lines is
// false and expose the event line through f_lineno only for the callback.
func legacyTraceLine(ts *ThreadState, frame *PyFrameObject, line int) int {
	if !frame.fTraceLines || line < 0 {
		return 0
	}
	frame.fLineno = line
	err := legacyTraceHook(ts, frame, PyTrace_LINE, Py_None)
	frame.fLineno = 0
	return err
}

// _PyEval_SetOpcodeTrace turns the INSTRUCTION event of sys.settrace's tool
// on or off for the code of frame.
func _PyEval_SetOpcodeTrace(ts *ThreadState, frame *PyFrameObject, enable bool) int {
	co := _PyFrame_GetCode(frame.fFrame)
	md := co.monitoring()
	events := md.localEvents[PY_MONITORING_SYS_TRACE_ID]
	if enable {
		if events&(1<<PY_MONITORING_EVENT_INSTRUCTION) != 0 {
			return 0
		}
		events |= 1 << PY_MONITORING_EVENT_INSTRUCTION
	} else {
		if events&(1<<PY_MONITORING_EVENT_INSTRUCTION) == 0 {
			return 0
		}
		events &^= 1 << PY_MONITORING_EVENT_INSTRUCTION
	}
	md.localEvents[PY_MONITORING_SYS_TRACE_ID] = events
	md.localVersions[PY_MONITORING_SYS_TRACE_ID] = ts.interp.monitoring.toolVersions[PY_MONITORING_SYS_TRACE_ID]
	monitoringVersionChanged(ts)
	return 0
}

// callLegacyMonitoring dispatches a PEP 669 event to the legacy hooks of
// the reserved tools. It has call_one_instrument's result protocol: 0 for a
// normal result, 1 for DISABLE and -1 for an exception.
func callLegacyMonitoringImpl(ts *ThreadState, tool, event int, args []Value) int {
	frame := legacyCurrentFrame(ts)
	if frame == nil {
		return -1
	}
	if tool == PY_MONITORING_SYS_PROFILE_ID {
		switch event {
		case PY_MONITORING_EVENT_PY_START, PY_MONITORING_EVENT_PY_RESUME, PY_MONITORING_EVENT_PY_THROW:
			return legacyProfileCall(ts, frame, PyTrace_CALL, Py_None)
		case PY_MONITORING_EVENT_PY_RETURN, PY_MONITORING_EVENT_PY_YIELD:
			return legacySetExitLine(frame, func() int { return legacyProfileCall(ts, frame, PyTrace_RETURN, args[2]) })
		case PY_MONITORING_EVENT_PY_UNWIND:
			return legacySetExitLine(frame, func() int { return legacyProfileCall(ts, frame, PyTrace_RETURN, NULL) })
		case PY_MONITORING_EVENT_CALL:
			return legacyProfileCEvent(ts, frame, PyTrace_C_CALL, args)
		case PY_MONITORING_EVENT_C_RETURN:
			return legacyProfileCEvent(ts, frame, PyTrace_C_RETURN, args)
		case PY_MONITORING_EVENT_C_RAISE:
			return legacyProfileCEvent(ts, frame, PyTrace_C_EXCEPTION, args)
		}
		return 0
	}

	switch event {
	case PY_MONITORING_EVENT_PY_START, PY_MONITORING_EVENT_PY_RESUME, PY_MONITORING_EVENT_PY_THROW:
		return legacyTraceHook(ts, frame, PyTrace_CALL, Py_None)
	case PY_MONITORING_EVENT_PY_RETURN, PY_MONITORING_EVENT_PY_YIELD:
		return legacySetExitLine(frame, func() int { return legacyTraceHook(ts, frame, PyTrace_RETURN, args[2]) })
	case PY_MONITORING_EVENT_PY_UNWIND:
		return legacySetExitLine(frame, func() int { return legacyTraceHook(ts, frame, PyTrace_RETURN, NULL) })
	case PY_MONITORING_EVENT_RAISE, PY_MONITORING_EVENT_STOP_ITERATION:
		tuple := legacyExceptionTuple(ts, args[2])
		if tuple.IsNULL() {
			return -1
		}
		return legacyTraceHook(ts, frame, PyTrace_EXCEPTION, tuple)
	case PY_MONITORING_EVENT_LINE:
		if ts.traceObj.IsNULL() {
			return 0
		}
		line64, _ := longValue(args[1])
		return legacyTraceLine(ts, frame, int(line64))
	case PY_MONITORING_EVENT_INSTRUCTION:
		if ts.traceObj.IsNULL() || !frame.fTraceOpcodes {
			return _PyEval_SetOpcodeTrace(ts, frame, false)
		}
		return legacyTraceHook(ts, frame, PyTrace_OPCODE, Py_None)
	case PY_MONITORING_EVENT_JUMP:
		if ts.traceObj.IsNULL() {
			return 0
		}
		from64, _ := longValue(args[1])
		to64, _ := longValue(args[2])
		from, to := int(from64/2), int(to64/2)
		if to > from {
			return 1
		}
		co := asCode(args[0])
		fromLine := monitoringLine(co, from)
		toLine := monitoringLine(co, to)
		if toLine != fromLine {
			return 1
		}
		if !frame.fTraceLines {
			return 0
		}
		return legacyTraceLine(ts, frame, int(toLine))
	}
	return 0
}

// legacyProfileCEvent implements sys_profile_call_or_return. Only built-in
// functions produce c_call/c_return/c_exception. For backwards compatibility
// a method descriptor is converted to the builtin method, and skipped if it has
// no argument.
func legacyProfileCEvent(ts *ThreadState, frame *PyFrameObject, what int, args []Value) int {
	callable := args[2]
	if PyCFunction_Check(callable) {
		return legacyProfileCall(ts, frame, what, callable)
	}
	if Py_IS_TYPE(callable, &PyMethodDescr_Type) {
		selfArg := args[3]
		if Is(selfArg, monitoringMISSING) {
			return 0
		}
		meth := Py_TYPE(callable).TpDescrGet(ts, callable, selfArg, typeValue(Py_TYPE(selfArg)))
		if meth.IsNULL() {
			return -1
		}
		return legacyProfileCall(ts, frame, what, meth)
	}
	return 0
}

func legacyEventsForTracing() int {
	return (1 << PY_MONITORING_EVENT_PY_START) | (1 << PY_MONITORING_EVENT_PY_RESUME) |
		(1 << PY_MONITORING_EVENT_PY_RETURN) | (1 << PY_MONITORING_EVENT_PY_YIELD) |
		(1 << PY_MONITORING_EVENT_RAISE) | (1 << PY_MONITORING_EVENT_LINE) |
		(1 << PY_MONITORING_EVENT_JUMP) | (1 << PY_MONITORING_EVENT_PY_UNWIND) |
		(1 << PY_MONITORING_EVENT_PY_THROW) | (1 << PY_MONITORING_EVENT_STOP_ITERATION)
}

func legacyEventsForProfiling() int {
	return (1 << PY_MONITORING_EVENT_PY_START) | (1 << PY_MONITORING_EVENT_PY_RESUME) |
		(1 << PY_MONITORING_EVENT_PY_RETURN) | (1 << PY_MONITORING_EVENT_PY_YIELD) |
		(1 << PY_MONITORING_EVENT_CALL) | (1 << PY_MONITORING_EVENT_PY_UNWIND) |
		(1 << PY_MONITORING_EVENT_PY_THROW)
}

// _PyEval_SetTrace makes function the trace function of the thread; NULL
// turns tracing off.
func _PyEval_SetTrace(ts *ThreadState, function Value) int {
	if _PySys_Audit(ts, "sys.settrace") < 0 {
		return -1
	}
	had := !ts.traceObj.IsNULL()
	has := !function.IsNULL()
	ts.traceObj = function
	if had != has {
		if has {
			ts.interp.sysTracingThreads++
		} else {
			ts.interp.sysTracingThreads--
		}
	}
	events := 0
	if ts.interp.sysTracingThreads != 0 {
		events = legacyEventsForTracing()
	}
	monitoringSetEvents(ts, PY_MONITORING_SYS_TRACE_ID, events)
	if ts.interp.sysTracingThreads != 0 {
		if iframe := ts.currentFrame; iframe != nil && iframe.frameObj != nil && iframe.frameObj.fTraceOpcodes {
			return _PyEval_SetOpcodeTrace(ts, iframe.frameObj, true)
		}
	}
	return 0
}

// _PyEval_SetProfile makes function the profile function of the thread; NULL
// turns profiling off.
func _PyEval_SetProfile(ts *ThreadState, function Value) int {
	if _PySys_Audit(ts, "sys.setprofile") < 0 {
		return -1
	}
	had := !ts.profileObj.IsNULL()
	has := !function.IsNULL()
	ts.profileObj = function
	if had != has {
		if has {
			ts.interp.sysProfilingThreads++
		} else {
			ts.interp.sysProfilingThreads--
		}
	}
	events := 0
	if ts.interp.sysProfilingThreads != 0 {
		events = legacyEventsForProfiling()
	}
	monitoringSetEvents(ts, PY_MONITORING_SYS_PROFILE_ID, events)
	return 0
}

func init() {
	callLegacyMonitoring = callLegacyMonitoringImpl
}

// _PyEval_SetTraceAllThreads is _PyEval_SetTrace for every thread of the
// interpreter.
func _PyEval_SetTraceAllThreads(ts *ThreadState, function Value) int {
	if _PySys_Audit(ts, "sys.settrace") < 0 {
		return -1
	}
	interp := ts.interp
	HEAD_LOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		had := !t.traceObj.IsNULL()
		has := !function.IsNULL()
		t.traceObj = function
		if had != has {
			if has {
				interp.sysTracingThreads++
			} else {
				interp.sysTracingThreads--
			}
		}
	}
	HEAD_UNLOCK(interp)
	events := 0
	if interp.sysTracingThreads != 0 {
		events = legacyEventsForTracing()
	}
	monitoringSetEvents(ts, PY_MONITORING_SYS_TRACE_ID, events)
	if interp.sysTracingThreads != 0 {
		HEAD_LOCK(interp)
		var frames []*PyFrameObject
		for t := interp.threads.head; t != nil; t = t.next {
			if iframe := t.currentFrame; iframe != nil && iframe.frameObj != nil && iframe.frameObj.fTraceOpcodes {
				frames = append(frames, iframe.frameObj)
			}
		}
		HEAD_UNLOCK(interp)
		for _, frame := range frames {
			if _PyEval_SetOpcodeTrace(ts, frame, true) != 0 {
				return -1
			}
		}
	}
	return 0
}

// _PyEval_SetProfileAllThreads is _PyEval_SetProfile for every thread of the
// interpreter.
func _PyEval_SetProfileAllThreads(ts *ThreadState, function Value) int {
	if _PySys_Audit(ts, "sys.setprofile") < 0 {
		return -1
	}
	interp := ts.interp
	HEAD_LOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		had := !t.profileObj.IsNULL()
		has := !function.IsNULL()
		t.profileObj = function
		if had != has {
			if has {
				interp.sysProfilingThreads++
			} else {
				interp.sysProfilingThreads--
			}
		}
	}
	HEAD_UNLOCK(interp)
	events := 0
	if interp.sysProfilingThreads != 0 {
		events = legacyEventsForProfiling()
	}
	monitoringSetEvents(ts, PY_MONITORING_SYS_PROFILE_ID, events)
	return 0
}
