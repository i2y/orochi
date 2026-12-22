//go:build darwin || linux

// The resource module (Modules/resource.c of CPython 3.15.3, with
// Modules/clinic/resource.c.h). orochi:
//
//   - getrlimit, setrlimit, getrusage and prlimit are the raw syscalls
//     of x/sys/unix, not the C library's, which are the same calls on
//     darwin and linux. getpagesize is Go's os.Getpagesize, the page
//     size of the machine, which is what sysconf(_SC_PAGE_SIZE) and
//     getpagesize(3) return on both platforms.
//   - The module is built on darwin and linux only (the build constraint
//     above): CPython has no resource module on Windows.
//   - The state, one struct sequence type, is the module object's
//     (PyModule_SetState in resource_exec), as in C.
//   - rlim_t is uint64 on both platforms and pid_t is int32.
//   - struct rusage's fields are x/sys/unix's Rusage's: same layout,
//     Go names.
//   - Setting RLIMIT_NOFILE (setrlimit, or prlimit of the process itself)
//     tells orochi's children to inherit the process's limit from then on,
//     instead of the one the process started with, which Go's runtime
//     raised (fdlimit_unix.go). x/sys/unix's Setrlimit and Prlimit are
//     syscall's, which tells Go's own exec code the same.

package vm

import (
	"os"

	"golang.org/x/sys/unix"
)

// doubletime is resource.c's doubletime.
func doubletime(sec, usec int64) float64 {
	return float64(sec) + float64(usec)*0.000001
}

const struct_rusage__doc__ = "struct_rusage: Result from getrusage.\n\n" +
	"This object may be accessed either as a tuple of\n" +
	"    (utime,stime,maxrss,ixrss,idrss,isrss,minflt,majflt,\n" +
	"    nswap,inblock,oublock,msgsnd,msgrcv,nsignals,nvcsw,nivcsw)\n" +
	"or via the attributes ru_utime, ru_stime, ru_maxrss, and so on."

func struct_rusage_fields() []PyStructSequence_Field {
	return []PyStructSequence_Field{
		{"ru_utime", "user time used"},
		{"ru_stime", "system time used"},
		{"ru_maxrss", "max. resident set size"},
		{"ru_ixrss", "shared memory size"},
		{"ru_idrss", "unshared data size"},
		{"ru_isrss", "unshared stack size"},
		{"ru_minflt", "page faults not requiring I/O"},
		{"ru_majflt", "page faults requiring I/O"},
		{"ru_nswap", "number of swap outs"},
		{"ru_inblock", "block input operations"},
		{"ru_oublock", "block output operations"},
		{"ru_msgsnd", "IPC messages sent"},
		{"ru_msgrcv", "IPC messages received"},
		{"ru_nsignals", "signals received"},
		{"ru_nvcsw", "voluntary context switches"},
		{"ru_nivcsw", "involuntary context switches"},
	}
}

var struct_rusage_desc = PyStructSequence_Desc{
	"resource.struct_rusage", /* name */
	struct_rusage__doc__,     /* doc */
	struct_rusage_fields(),   /* fields */
	16,                       /* n_in_sequence */
}

type resourcemodulestate struct {
	StructRUsageType *TypeObject
}

func get_resource_state(ts *ThreadState, module Value) *resourcemodulestate {
	state, _ := PyModule_GetState(ts, module).(*resourcemodulestate)
	return state
}

const resource_getrusage__doc__ = "getrusage($module, who, /)\n" +
	"--\n" +
	"\n"

//[clinic input]
// resource.getrusage
//
//     who: int
//     /
//
//[clinic start generated code]

func resource_getrusage(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var who int

	who = PyLong_AsInt(ts, arg)
	if who == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = resource_getrusage_impl(ts, module, who)

exit:
	return return_value
}

func resource_getrusage_impl(ts *ThreadState, module Value, who int) Value {
	var ru unix.Rusage

	if sandboxDeniesValue(ts, who, sandbox_rusage_who...) { // orochi: sandbox.go
		return NULL
	}
	if err := unix.Getrusage(who, &ru); err != nil {
		if posix_errno(err) == int(unix.EINVAL) {
			PyErr_SetString(ts, PyExc_ValueError,
				"invalid who parameter")
			return NULL
		}
		ts.errno = posix_errno(err)
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}

	result := PyStructSequence_New(ts,
		get_resource_state(ts, module).StructRUsageType)
	if result.IsNULL() {
		return NULL
	}

	PyStructSequence_SetItem(result, 0,
		PyFloat_FromDouble(doubletime(ru.Utime.Sec, int64(ru.Utime.Usec))))
	PyStructSequence_SetItem(result, 1,
		PyFloat_FromDouble(doubletime(ru.Stime.Sec, int64(ru.Stime.Usec))))
	PyStructSequence_SetItem(result, 2, PyLong_FromLong(int64(ru.Maxrss)))
	PyStructSequence_SetItem(result, 3, PyLong_FromLong(int64(ru.Ixrss)))
	PyStructSequence_SetItem(result, 4, PyLong_FromLong(int64(ru.Idrss)))
	PyStructSequence_SetItem(result, 5, PyLong_FromLong(int64(ru.Isrss)))
	PyStructSequence_SetItem(result, 6, PyLong_FromLong(int64(ru.Minflt)))
	PyStructSequence_SetItem(result, 7, PyLong_FromLong(int64(ru.Majflt)))
	PyStructSequence_SetItem(result, 8, PyLong_FromLong(int64(ru.Nswap)))
	PyStructSequence_SetItem(result, 9, PyLong_FromLong(int64(ru.Inblock)))
	PyStructSequence_SetItem(result, 10, PyLong_FromLong(int64(ru.Oublock)))
	PyStructSequence_SetItem(result, 11, PyLong_FromLong(int64(ru.Msgsnd)))
	PyStructSequence_SetItem(result, 12, PyLong_FromLong(int64(ru.Msgrcv)))
	PyStructSequence_SetItem(result, 13, PyLong_FromLong(int64(ru.Nsignals)))
	PyStructSequence_SetItem(result, 14, PyLong_FromLong(int64(ru.Nvcsw)))
	PyStructSequence_SetItem(result, 15, PyLong_FromLong(int64(ru.Nivcsw)))

	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	return result
}

// py2rlim converts obj to the rlim_t of out, as resource.c's py2rlim does.
func py2rlim(ts *ThreadState, obj Value, out *uint64) int {
	obj = PyNumber_Index(ts, obj)
	if obj.IsNULL() {
		return -1
	}
	neg := PyLong_IsNegative(ts, obj)
	var buf [8]byte
	bytes_ := PyLong_AsNativeBytes(ts, obj, buf[:],
		Py_ASNATIVEBYTES_NATIVE_ENDIAN|Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
	if bytes_ < 0 {
		return -1
	}
	*out = uint64(buf[0]) | uint64(buf[1])<<8 | uint64(buf[2])<<16 |
		uint64(buf[3])<<24 | uint64(buf[4])<<32 | uint64(buf[5])<<40 |
		uint64(buf[6])<<48 | uint64(buf[7])<<56
	if neg != 0 && *out == RLIM_INFINITY_u64 && bytes_ <= 8 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"Use RLIM_INFINITY instead of negative limit value.", 1) != 0 {
			return -1
		}
	} else if neg != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Cannot convert negative int")
		return -1
	} else if bytes_ > 8 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C rlim_t")
		return -1
	}
	return 0
}

func py2rlimit(ts *ThreadState, limits Value, rl_out *unix.Rlimit) int {
	limits = PySequence_Tuple(ts, limits)
	if limits.IsNULL() {
		/* Here limits is a borrowed reference */
		return -1
	}

	if PyTuple_Size(ts, limits) != 2 {
		PyErr_SetString(ts, PyExc_ValueError,
			"expected a tuple of 2 integers")
		return -1
	}
	curobj := PyTuple_GetItem(ts, limits, 0) // borrowed
	maxobj := PyTuple_GetItem(ts, limits, 1) // borrowed
	var cur, max uint64
	if py2rlim(ts, curobj, &cur) < 0 ||
		py2rlim(ts, maxobj, &max) < 0 {
		return -1
	}
	rl_out.Cur = cur
	rl_out.Max = max
	return 0
}

// rlim2py is resource.c's rlim2py: the unsigned int of value, so that
// RLIM_INFINITY is 2**64-1 where rlim_t is all ones.
func rlim2py(ts *ThreadState, value uint64) Value {
	var buf [8]byte
	for i := 0; i < 8; i++ {
		buf[i] = byte(value >> (8 * i))
	}
	return PyLong_FromUnsignedNativeBytes(ts, buf[:], Py_ASNATIVEBYTES_NATIVE_ENDIAN)
}

func rlimit2py(ts *ThreadState, rl unix.Rlimit) Value {
	cur := rlim2py(ts, rl.Cur)
	if cur.IsNULL() {
		return NULL
	}
	max := rlim2py(ts, rl.Max)
	return PyTuple_Pack(cur, max)
}

const resource_getrlimit__doc__ = "getrlimit($module, resource, /)\n" +
	"--\n" +
	"\n"

//[clinic input]
// resource.getrlimit
//
//     resource: int
//     /
//
//[clinic start generated code]

func resource_getrlimit(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var resource int

	resource = PyLong_AsInt(ts, arg)
	if resource == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = resource_getrlimit_impl(ts, module, resource)

exit:
	return return_value
}

func resource_getrlimit_impl(ts *ThreadState, module Value, resource int) Value {
	var rl unix.Rlimit

	if resource < 0 || resource >= RLIM_NLIMITS {
		PyErr_SetString(ts, PyExc_ValueError,
			"invalid resource specified")
		return NULL
	}

	if err := unix.Getrlimit(resource, &rl); err != nil {
		ts.errno = posix_errno(err)
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	return rlimit2py(ts, rl)
}

const resource_setrlimit__doc__ = "setrlimit($module, resource, limits, /)\n" +
	"--\n" +
	"\n"

//[clinic input]
// resource.setrlimit
//
//     resource: int
//     limits: object
//     /
//
//[clinic start generated code]

func resource_setrlimit(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var resource int
	var limits Value

	if !_PyArg_CheckPositional(ts, "setrlimit", len(args), 2, 2) {
		goto exit
	}
	resource = PyLong_AsInt(ts, args[0])
	if resource == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	limits = args[1]
	return_value = resource_setrlimit_impl(ts, module, resource, limits)

exit:
	return return_value
}

func resource_setrlimit_impl(ts *ThreadState, module Value, resource int, limits Value) Value {
	var rl unix.Rlimit

	if resource < 0 || resource >= RLIM_NLIMITS {
		PyErr_SetString(ts, PyExc_ValueError,
			"invalid resource specified")
		return NULL
	}

	limitsArg := limits
	if limitsArg.IsNULL() {
		limitsArg = Py_None
	}
	if PySys_Audit(ts, "resource.setrlimit", resource, limitsArg) < 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: the limits are the whole process's (sandbox.go).
		return sandboxForbid(ts)
	}

	if py2rlimit(ts, limits, &rl) < 0 {
		return NULL
	}

	err := unix.Setrlimit(resource, &rl)
	if err == nil && resource == unix.RLIMIT_NOFILE {
		nofile_clear()
	}
	if err != nil {
		errno := posix_errno(err)
		if errno == int(unix.EINVAL) {
			PyErr_SetString(ts, PyExc_ValueError,
				"current limit exceeds maximum limit")
		} else if errno == int(unix.EPERM) {
			PyErr_SetString(ts, PyExc_ValueError,
				"not allowed to raise maximum limit")
		} else {
			ts.errno = errno
			return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		return NULL
	}
	return Py_None
}

const resource_getpagesize__doc__ = "getpagesize($module, /)\n" +
	"--\n" +
	"\n"

func resource_getpagesize(ts *ThreadState, module Value) Value {
	return PyLong_FromLong(int64(os.Getpagesize()))
}

/* List of functions */

func resource_methods() []PyMethodDef {
	methods := []PyMethodDef{
		{MlName: "getrusage", MlMeth: methO(resource_getrusage), MlFlags: METH_O, MlDoc: resource_getrusage__doc__},
		{MlName: "getrlimit", MlMeth: methO(resource_getrlimit), MlFlags: METH_O, MlDoc: resource_getrlimit__doc__},
	}
	// RESOURCE_PRLIMIT_METHODDEF is between getrlimit and setrlimit.
	methods = append(methods, resource_platform_methods()...)
	methods = append(methods,
		PyMethodDef{MlName: "setrlimit", MlMeth: methFastcall(resource_setrlimit), MlFlags: METH_FASTCALL, MlDoc: resource_setrlimit__doc__},
		PyMethodDef{MlName: "getpagesize", MlMeth: methNoargs(resource_getpagesize), MlFlags: METH_NOARGS, MlDoc: resource_getpagesize__doc__},
	)
	return methods
}

/* Module initialization */

func resource_exec(ts *ThreadState, module Value) int {
	state := &resourcemodulestate{}
	PyModule_SetState(module, state)
	if PyModule_AddObjectRef(ts, module, "error", typeValue(PyExc_OSError)) < 0 {
		return -1
	}

	state.StructRUsageType = PyStructSequence_NewType(ts, &struct_rusage_desc)
	if state.StructRUsageType == nil {
		return -1
	}
	if PyModule_AddType(ts, module, state.StructRUsageType) < 0 {
		return -1
	}

	/* insert constants (the platform files give their names and values) */
	for _, c := range resource_all_ins_constants() {
		if PyModule_AddIntConstant(ts, module, c.name, int64(c.value)) < 0 {
			return -1
		}
	}

	if PyModule_Add(ts, module, "RLIM_INFINITY", rlim2py(ts, RLIM_INFINITY_u64)) < 0 {
		return -1
	}

	// RLIM_SAVED_CUR and RLIM_SAVED_MAX are RLIM_INFINITY on darwin and
	// linux.
	if PyModule_Add(ts, module, "RLIM_SAVED_CUR", rlim2py(ts, RLIM_INFINITY_u64)) < 0 {
		return -1
	}

	if PyModule_Add(ts, module, "RLIM_SAVED_MAX", rlim2py(ts, RLIM_INFINITY_u64)) < 0 {
		return -1
	}

	return 0
}

// resource_module is the definition of the resource module.
var resource_module = PyModuleDef{
	MName:    "resource",
	MMethods: resource_methods(),
	MExec:    resource_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_resource makes the resource module.
func PyInit_resource(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &resource_module)
}

func init() {
	PyImport_AppendInittab("resource", PyInit_resource)
}
