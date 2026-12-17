// The helpers that CPython 3.14.6's Modules/_interpreters_common.h gives
// the _interpreters, _interpqueues and _interpchannels modules
// (interpretersmodule.go, interpqueuesmodule.go, interpchannelsmodule.go).
//
// How this differs from C:
//   - The header is included by the three modules, each with its own
//     static copies; here they are the package's functions, which all
//     three call. The parts that C compiles only for some modules
//     (REGISTERS_HEAP_TYPES, HAS_FALLBACK, HAS_UNBOUND_ITEMS) are always
//     here.
//   - There is no current thread state: the functions take the caller's.

package vm

// GETDATA is the getdata of an XI data function of a type without a
// fallback.
func GETDATA(fn xidatafunc) _PyXIData_getdata_t {
	return _PyXIData_getdata_t{basic: fn}
}

func ensure_xid_class(ts *ThreadState, cls *TypeObject, getdata _PyXIData_getdata_t) int {
	return _PyXIData_RegisterClass(ts, typeValue(cls), getdata)
}

// #ifdef REGISTERS_HEAP_TYPES
func clear_xid_class(ts *ThreadState, cls *TypeObject) int {
	return _PyXIData_UnregisterClass(ts, cls)
}

// #endif

func _get_interpid(ts *ThreadState, data *_PyXIData_t) int64 {
	var interpid int64
	if data != nil {
		interpid = data.interpid // _PyXIData_INTERPID(data)
	} else {
		interpid = PyInterpreterState_GetID(ts, ts.interp)
	}
	return interpid
}

// #ifdef HAS_FALLBACK
func resolve_fallback(ts *ThreadState, arg int, dflt xidata_fallback_t,
	p_fallback *xidata_fallback_t) int {
	if arg < 0 {
		*p_fallback = dflt
		return 0
	}
	var fallback xidata_fallback_t
	if arg == int(_PyXIDATA_XIDATA_ONLY) {
		fallback = _PyXIDATA_XIDATA_ONLY
	} else if arg == int(_PyXIDATA_FULL_FALLBACK) {
		fallback = _PyXIDATA_FULL_FALLBACK
	} else {
		PyErr_Format(ts, PyExc_ValueError, "unsupported fallback %d", arg)
		return -1
	}
	*p_fallback = fallback
	return 0
}

// #endif

/* unbound items ************************************************************/

// #ifdef HAS_UNBOUND_ITEMS

type unboundop_t = int

const (
	UNBOUND_REMOVE  = 1
	UNBOUND_ERROR   = 2
	UNBOUND_REPLACE = 3
)

// It would also be possible to add UNBOUND_REPLACE where the replacement
// value is user-provided.  There would be some limitations there, though.
// Another possibility would be something like UNBOUND_COPY, where the
// object is released but the underlying data is copied (with the "raw"
// allocator) and used when the item is popped off the queue.

func check_unbound(unboundop int) bool {
	switch unboundop {
	case UNBOUND_REMOVE, UNBOUND_ERROR, UNBOUND_REPLACE:
		return true
	default:
		return false
	}
}

func resolve_unboundop(ts *ThreadState, arg int, dflt unboundop_t, p_unboundop *unboundop_t) int {
	if arg < 0 {
		*p_unboundop = dflt
		return 0
	}
	var op unboundop_t
	if arg == UNBOUND_REMOVE {
		op = UNBOUND_REMOVE
	} else if arg == UNBOUND_ERROR {
		op = UNBOUND_ERROR
	} else if arg == UNBOUND_REPLACE {
		op = UNBOUND_REPLACE
	} else {
		PyErr_Format(ts, PyExc_ValueError, "unsupported unboundop %d", arg)
		return -1
	}
	*p_unboundop = op
	return 0
}

// #endif
