//go:build linux

// The functions of Modules/posixmodule.c of CPython 3.15.3 for processes
// that linux has and darwin does not, with their Argument Clinic wrappers
// of Modules/clinic/posixmodule.c.h: os.sched_param and the sched_*
// functions that take or return it (with convert_sched_param),
// os.sched_rr_get_interval, os.sched_setaffinity, os.sched_getaffinity,
// os.setresuid, os.setresgid, os.getresuid, os.getresgid, os.pidfd_open,
// os.setns and os.unshare. os.plock is left out: the C library of linux
// has no plock.
//
// orochi: the kernel's attributes of a thread. In C, sched_setscheduler,
// sched_setparam, sched_setaffinity, setns and unshare with pid 0 (or
// without a pid) change the calling thread. A Python thread of orochi runs
// on any thread of the process, so they change all of them
// (posix_all_threads and, for setns and unshare,
// syscall.AllThreadsSyscall); see also posixmodule_process_unix.go.

package vm

import (
	"math"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const os_sched_param__doc__ = "sched_param(sched_priority)\n" +
	"--\n" +
	"\n" +
	"Currently has only one field: sched_priority\n" +
	"\n" +
	"  sched_priority\n" +
	"    A scheduling parameter."

// sched_param is struct sched_param.
type sched_param struct {
	sched_priority int32
}

// os_sched_param_impl is os.sched_param.__new__.
func os_sched_param_impl(ts *ThreadState, typ *TypeObject, sched_priority Value) Value {
	res := PyStructSequence_New(ts, typ)
	if res.IsNULL() {
		return NULL
	}
	PyStructSequence_SET_ITEM(res, 0, sched_priority)
	return res
}

var os_sched_param_parser = _PyArg_Parser{keywords: []string{"sched_priority"}, fname: "sched_param"}

// os_sched_param parses the arguments of sched_param (Argument Clinic).
func os_sched_param(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var argsbuf [1]Value
	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil, &os_sched_param_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	return os_sched_param_impl(ts, typ, fastargs[0])
}

// os_sched_param_reduce is os.sched_param.__reduce__.
func os_sched_param_reduce(ts *ThreadState, self Value) Value {
	// Py_BuildValue("(O(O))", Py_TYPE(self), PyStructSequence_GetItem(self, 0))
	return PyTuple_Pack(typeValue(Py_TYPE(self)), PyTuple_Pack(PyStructSequence_GET_ITEM(self, 0)))
}

var os_sched_param_reduce_method = PyMethodDef{MlName: "__reduce__", MlMeth: methNoargs(os_sched_param_reduce),
	MlFlags: METH_NOARGS | METH_COEXIST}

var sched_param_desc = PyStructSequence_Desc{
	Name:        MODNAME + ".sched_param",
	Doc:         os_sched_param__doc__,
	Fields:      []PyStructSequence_Field{{"sched_priority", "the scheduling priority"}},
	NInSequence: 1,
}

// posix_add_sched_param adds sched_param to the module m, as
// posixmodule_exec does.
func posix_add_sched_param(ts *ThreadState, m Value, state *_posixstate, newState bool) int {
	if newState {
		state.SchedParamType = typeValueOrNULL(PyStructSequence_NewType(ts, &sched_param_desc))
	}
	if PyModule_AddObjectRef(ts, m, "sched_param", state.SchedParamType) < 0 {
		return -1
	}
	if newState {
		typ := asType(state.SchedParamType)
		typ.TpNew = os_sched_param
		// _PyType_AddMethod(typ, &os_sched_param_reduce_method)
		descr := PyDescr_NewMethod(ts, typ, &os_sched_param_reduce_method)
		if descr.IsNULL() {
			return -1
		}
		if PyDict_SetItemString(ts, _PyType_GetDict(ts, typ).value(), "__reduce__", descr) < 0 {
			return -1
		}
		PyType_Modified(ts, typ)
	}
	return 0
}

// convert_sched_param converts param, a sched_param, to *res: 1, or 0 with
// an exception.
func convert_sched_param(ts *ThreadState, module Value, param Value, res *sched_param) int {
	if Py_TYPE(param) != asType(get_posix_state(ts, module).SchedParamType) {
		PyErr_SetString(ts, PyExc_TypeError, "must have a sched_param object")
		return 0
	}
	priority := PyLong_AsLong(ts, PyStructSequence_GET_ITEM(param, 0))
	if priority == -1 && PyErr_Occurred(ts) != nil {
		return 0
	}
	if priority > math.MaxInt32 || priority < math.MinInt32 {
		PyErr_SetString(ts, PyExc_OverflowError, "sched_priority out of range")
		return 0
	}
	res.sched_priority = int32(priority)
	return 1
}

const os_sched_getscheduler__doc__ = "sched_getscheduler($module, pid, /)\n" +
	"--\n" +
	"\n" +
	"Get the scheduling policy for the process identified by pid.\n" +
	"\n" +
	"Passing 0 for pid returns the scheduling policy for the calling process."

// os_sched_getscheduler_impl is os.sched_getscheduler
// (HAVE_SCHED_SETSCHEDULER).
func os_sched_getscheduler_impl(ts *ThreadState, module Value, pid int) Value {
	if sandboxDeniesPid(ts, pid) {
		return NULL
	}
	policy, _, e := unix.Syscall(unix.SYS_SCHED_GETSCHEDULER, uintptr(pid), 0, 0)
	if e != 0 {
		ts.errno = int(e)
		return posix_error(ts)
	}
	return PyLong_FromLong(int64(int32(policy)))
}

// os_sched_getscheduler parses the argument of sched_getscheduler (METH_O).
func os_sched_getscheduler(ts *ThreadState, module Value, arg Value) Value {
	var pid int
	if !pid_t_converter(ts, arg, &pid) {
		return NULL
	}
	return os_sched_getscheduler_impl(ts, module, pid)
}

const os_sched_setscheduler__doc__ = "sched_setscheduler($module, pid, policy, param, /)\n" +
	"--\n" +
	"\n" +
	"Set the scheduling policy for the process identified by pid.\n" +
	"\n" +
	"If pid is 0, the calling process is changed.\n" +
	"param is an instance of sched_param."

// os_sched_setscheduler_impl is os.sched_setscheduler
// (HAVE_SCHED_SETSCHEDULER).
func os_sched_setscheduler_impl(ts *ThreadState, module Value, pid int, policy int, param_obj Value) Value {
	var param sched_param
	if convert_sched_param(ts, module, param_obj, &param) == 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: the processes are the host's (sandbox.go).
		return sandboxForbid(ts)
	}

	/*
	 ** sched_setscheduler() returns 0 in Linux, but the previous
	 ** scheduling policy under Solaris/Illumos, and others.
	 ** On error, -1 is returned in all Operating Systems.
	 */
	if posix_result(ts, posix_all_threads(pid, func(tid int) error {
		return posix_syscall_err(unix.SYS_SCHED_SETSCHEDULER, uintptr(tid), uintptr(policy), uintptr(unsafe.Pointer(&param)))
	})) == -1 {
		return posix_error(ts)
	}
	return Py_None
}

// os_sched_setscheduler parses the arguments of sched_setscheduler
// (Argument Clinic).
func os_sched_setscheduler(ts *ThreadState, module Value, args []Value) Value {
	var pid, policy int
	if !_PyArg_CheckPositional(ts, "sched_setscheduler", len(args), 3, 3) {
		return NULL
	}
	if !pid_t_converter(ts, args[0], &pid) {
		return NULL
	}
	if !int_converter(ts, args[1], &policy) {
		return NULL
	}
	return os_sched_setscheduler_impl(ts, module, pid, policy, args[2])
}

const os_sched_getparam__doc__ = "sched_getparam($module, pid, /)\n" +
	"--\n" +
	"\n" +
	"Returns scheduling parameters for the process identified by pid.\n" +
	"\n" +
	"If pid is 0, returns parameters for the calling process.\n" +
	"Return value is an instance of sched_param."

// os_sched_getparam_impl is os.sched_getparam (HAVE_SCHED_SETPARAM).
func os_sched_getparam_impl(ts *ThreadState, module Value, pid int) Value {
	if sandboxDeniesPid(ts, pid) {
		return NULL
	}
	var param sched_param
	if posix_result(ts, posix_syscall_err(unix.SYS_SCHED_GETPARAM, uintptr(pid), uintptr(unsafe.Pointer(&param)), 0)) != 0 {
		return posix_error(ts)
	}
	SchedParamType := get_posix_state(ts, module).SchedParamType
	result := PyStructSequence_New(ts, asType(SchedParamType))
	if result.IsNULL() {
		return NULL
	}
	PyStructSequence_SET_ITEM(result, 0, PyLong_FromLong(int64(param.sched_priority)))
	return result
}

// os_sched_getparam parses the argument of sched_getparam (METH_O).
func os_sched_getparam(ts *ThreadState, module Value, arg Value) Value {
	var pid int
	if !pid_t_converter(ts, arg, &pid) {
		return NULL
	}
	return os_sched_getparam_impl(ts, module, pid)
}

const os_sched_setparam__doc__ = "sched_setparam($module, pid, param, /)\n" +
	"--\n" +
	"\n" +
	"Set scheduling parameters for the process identified by pid.\n" +
	"\n" +
	"If pid is 0, sets parameters for the calling process.\n" +
	"param should be an instance of sched_param."

// os_sched_setparam_impl is os.sched_setparam (HAVE_SCHED_SETPARAM).
func os_sched_setparam_impl(ts *ThreadState, module Value, pid int, param_obj Value) Value {
	var param sched_param
	if convert_sched_param(ts, module, param_obj, &param) == 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}

	if posix_result(ts, posix_all_threads(pid, func(tid int) error {
		return posix_syscall_err(unix.SYS_SCHED_SETPARAM, uintptr(tid), uintptr(unsafe.Pointer(&param)), 0)
	})) != 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_sched_setparam parses the arguments of sched_setparam (Argument
// Clinic).
func os_sched_setparam(ts *ThreadState, module Value, args []Value) Value {
	var pid int
	if !_PyArg_CheckPositional(ts, "sched_setparam", len(args), 2, 2) {
		return NULL
	}
	if !pid_t_converter(ts, args[0], &pid) {
		return NULL
	}
	return os_sched_setparam_impl(ts, module, pid, args[1])
}

const os_sched_rr_get_interval__doc__ = "sched_rr_get_interval($module, pid, /)\n" +
	"--\n" +
	"\n" +
	"Return the round-robin quantum for the process identified by pid, in seconds.\n" +
	"\n" +
	"Value returned is a float."

// os_sched_rr_get_interval_impl is os.sched_rr_get_interval
// (HAVE_SCHED_RR_GET_INTERVAL): -1.0 with an exception.
func os_sched_rr_get_interval_impl(ts *ThreadState, module Value, pid int) float64 {
	if sandboxDeniesPid(ts, pid) {
		return -1.0
	}
	var interval unix.Timespec
	if posix_result(ts, posix_syscall_err(unix.SYS_SCHED_RR_GET_INTERVAL, uintptr(pid), uintptr(unsafe.Pointer(&interval)), 0)) != 0 {
		posix_error(ts)
		return -1.0
	}
	nsec := 1e-9 * float64(interval.Nsec)
	return float64(interval.Sec) + nsec
}

// os_sched_rr_get_interval parses the argument of sched_rr_get_interval
// (METH_O).
func os_sched_rr_get_interval(ts *ThreadState, module Value, arg Value) Value {
	var pid int
	if !pid_t_converter(ts, arg, &pid) {
		return NULL
	}
	_return_value := os_sched_rr_get_interval_impl(ts, module, pid)
	if _return_value == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyFloat_FromDouble(_return_value)
}

/* The minimum number of CPUs allocated in a cpu_set_t */
const NCPUS_START = 64 // sizeof(unsigned long) * CHAR_BIT

// cpu_set_t is a CPU set of the kernel: a bit per CPU in unsigned longs.
type cpu_set_t []uint64

// CPU_ALLOC returns a CPU set with room for ncpus CPUs, all bits 0
// (CPU_ZERO_S). Its size is CPU_ALLOC_SIZE(ncpus).
func CPU_ALLOC(ncpus int) cpu_set_t { return make(cpu_set_t, (ncpus+63)/64) }

const os_sched_setaffinity__doc__ = "sched_setaffinity($module, pid, mask, /)\n" +
	"--\n" +
	"\n" +
	"Set the CPU affinity of the process identified by pid to mask.\n" +
	"\n" +
	"mask should be an iterable of integers identifying CPUs."

// os_sched_setaffinity_impl is os.sched_setaffinity
// (HAVE_SCHED_SETAFFINITY).
func os_sched_setaffinity_impl(ts *ThreadState, module Value, pid int, mask Value) Value {
	if ts.interp.sandbox != nil {
		// orochi: the processes are the host's (sandbox.go). First, for the
		// set of a high CPU number takes up to 256 MB.
		return sandboxForbid(ts)
	}

	iterator := PyObject_GetIter(ts, mask)
	if iterator.IsNULL() {
		return NULL
	}

	ncpus := NCPUS_START
	cpu_set := CPU_ALLOC(ncpus)

	for {
		item := PyIter_Next(ts, iterator)
		if item.IsNULL() {
			break
		}
		if !PyIndex_Check(item) {
			PyErr_Format(ts, PyExc_TypeError,
				"expected an iterator of ints, "+
					"but iterator yielded %R",
				typeValue(Py_TYPE(item)))
			return NULL
		}
		cpu := PyLong_AsLong(ts, item)
		if cpu < 0 {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_ValueError, "negative CPU number")
			}
			return NULL
		}
		if cpu > math.MaxInt32-1 {
			PyErr_SetString(ts, PyExc_OverflowError, "CPU number too large")
			return NULL
		}
		if int(cpu) >= ncpus {
			/* Grow CPU mask to fit the CPU number */
			newncpus := ncpus
			for newncpus <= int(cpu) {
				if newncpus > math.MaxInt32/2 {
					newncpus = int(cpu) + 1
				} else {
					newncpus = newncpus * 2
				}
			}
			newmask := CPU_ALLOC(newncpus)
			copy(newmask, cpu_set)
			cpu_set = newmask
			ncpus = newncpus
		}
		cpu_set[cpu/64] |= 1 << (uint(cpu) % 64) // CPU_SET_S
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	if posix_result(ts, posix_all_threads(pid, func(tid int) error {
		return posix_syscall_err(unix.SYS_SCHED_SETAFFINITY, uintptr(tid), uintptr(len(cpu_set)*8),
			uintptr(unsafe.Pointer(&cpu_set[0])))
	})) != 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_sched_setaffinity parses the arguments of sched_setaffinity (Argument
// Clinic).
func os_sched_setaffinity(ts *ThreadState, module Value, args []Value) Value {
	var pid int
	if !_PyArg_CheckPositional(ts, "sched_setaffinity", len(args), 2, 2) {
		return NULL
	}
	if !pid_t_converter(ts, args[0], &pid) {
		return NULL
	}
	return os_sched_setaffinity_impl(ts, module, pid, args[1])
}

const os_sched_getaffinity__doc__ = "sched_getaffinity($module, pid, /)\n" +
	"--\n" +
	"\n" +
	"Return the affinity of the process identified by pid (or the current process if zero).\n" +
	"\n" +
	"The affinity is returned as a set of CPU identifiers."

// os_sched_getaffinity_impl is os.sched_getaffinity
// (HAVE_SCHED_SETAFFINITY).
func os_sched_getaffinity_impl(ts *ThreadState, module Value, pid int) Value {
	if sandboxDeniesPid(ts, pid) {
		return NULL
	}
	ncpus := NCPUS_START
	var mask cpu_set_t

	for {
		mask = CPU_ALLOC(ncpus)
		// orochi: the system call writes the CPUs that the kernel has and
		// returns their size in bytes; the rest of the mask is 0 already.
		err := posix_syscall_err(unix.SYS_SCHED_GETAFFINITY, uintptr(pid), uintptr(len(mask)*8),
			uintptr(unsafe.Pointer(&mask[0])))
		if err == nil {
			break
		}
		ts.errno = posix_errno(err)
		if ts.errno != int(unix.EINVAL) {
			return posix_error(ts)
		}
		if ncpus > math.MaxInt32/2 {
			PyErr_SetString(ts, PyExc_OverflowError,
				"could not allocate a large enough CPU set")
			return NULL
		}
		ncpus *= 2
	}

	res := PySet_New(ts, NULL)
	if res.IsNULL() {
		return NULL
	}
	for cpu := 0; cpu < len(mask)*64; cpu++ {
		if mask[cpu/64]&(1<<(uint(cpu)%64)) != 0 { // CPU_ISSET_S
			if PySet_Add(ts, res, PyLong_FromLong(int64(cpu))) != 0 {
				return NULL
			}
		}
	}
	return res
}

// os_sched_getaffinity parses the argument of sched_getaffinity (METH_O).
func os_sched_getaffinity(ts *ThreadState, module Value, arg Value) Value {
	var pid int
	if !pid_t_converter(ts, arg, &pid) {
		return NULL
	}
	return os_sched_getaffinity_impl(ts, module, pid)
}

/* --- user and group ids -------------------------------------------------- */

// three_ids_converter converts the arguments of
// setresuid or setresgid with converter: false with an exception.
func three_ids_converter(ts *ThreadState, fname string, args []Value, ids *[3]uint32,
	converter func(ts *ThreadState, obj Value, p *uint32) int) bool {
	if !_PyArg_CheckPositional(ts, fname, len(args), 3, 3) {
		return false
	}
	for i := range ids {
		if converter(ts, args[i], &ids[i]) == 0 {
			return false
		}
	}
	return true
}

const os_setresuid__doc__ = "setresuid($module, ruid, euid, suid, /)\n" +
	"--\n" +
	"\n" +
	"Set the current process's real, effective, and saved user ids."

// os_setresuid_impl is os.setresuid (HAVE_SETRESUID). orochi: the
// functions of the syscall package change the ids of all the threads, as
// the C library's do (posixmodule_setids_unix.go).
func os_setresuid_impl(ts *ThreadState, module Value, ruid, euid, suid uint32) Value {
	if ts.interp.sandbox != nil {
		// orochi: the ids are the whole process's (sandbox.go).
		return sandboxForbid(ts)
	}
	if posix_result(ts, syscall.Setresuid(int(ruid), int(euid), int(suid))) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_setresuid parses the arguments of setresuid (Argument Clinic).
func os_setresuid(ts *ThreadState, module Value, args []Value) Value {
	var ids [3]uint32
	if !three_ids_converter(ts, "setresuid", args, &ids, _Py_Uid_Converter) {
		return NULL
	}
	return os_setresuid_impl(ts, module, ids[0], ids[1], ids[2])
}

const os_setresgid__doc__ = "setresgid($module, rgid, egid, sgid, /)\n" +
	"--\n" +
	"\n" +
	"Set the current process's real, effective, and saved group ids."

// os_setresgid_impl is os.setresgid (HAVE_SETRESGID).
func os_setresgid_impl(ts *ThreadState, module Value, rgid, egid, sgid uint32) Value {
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	if posix_result(ts, syscall.Setresgid(int(rgid), int(egid), int(sgid))) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

// os_setresgid parses the arguments of setresgid (Argument Clinic).
func os_setresgid(ts *ThreadState, module Value, args []Value) Value {
	var ids [3]uint32
	if !three_ids_converter(ts, "setresgid", args, &ids, _Py_Gid_Converter) {
		return NULL
	}
	return os_setresgid_impl(ts, module, ids[0], ids[1], ids[2])
}

const os_getresuid__doc__ = "getresuid($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a tuple of the current process's real, effective, and saved user ids."

// os_getresuid is os.getresuid (HAVE_GETRESUID, METH_NOARGS).
func os_getresuid(ts *ThreadState, module Value) Value {
	ruid, euid, suid := unix.Getresuid()
	return PyTuple_Pack(_PyLong_FromUid(uint32(ruid)), _PyLong_FromUid(uint32(euid)), _PyLong_FromUid(uint32(suid)))
}

const os_getresgid__doc__ = "getresgid($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a tuple of the current process's real, effective, and saved group ids."

// os_getresgid is os.getresgid (HAVE_GETRESGID, METH_NOARGS).
func os_getresgid(ts *ThreadState, module Value) Value {
	rgid, egid, sgid := unix.Getresgid()
	return PyTuple_Pack(_PyLong_FromGid(uint32(rgid)), _PyLong_FromGid(uint32(egid)), _PyLong_FromGid(uint32(sgid)))
}

/* --- pidfd_open and namespaces -------------------------------------------- */

const os_pidfd_open__doc__ = "pidfd_open($module, /, pid, flags=0)\n" +
	"--\n" +
	"\n" +
	"Return a file descriptor referring to the process *pid*.\n" +
	"\n" +
	"The descriptor can be used to perform process management without races\n" +
	"and signals."

var os_pidfd_open_parser = _PyArg_Parser{keywords: []string{"pid", "flags"}, fname: "pidfd_open"}

// os_pidfd_open_impl is os.pidfd_open.
func os_pidfd_open_impl(ts *ThreadState, module Value, pid int, flags uint32) Value {
	if sandboxDeniesExec(ts, NULL) {
		// orochi: a reference to a process of the host, with which waitid
		// waits: with Exec only, as the wait functions (sandbox.go).
		return NULL
	}
	fd := posix_result_n[int](ts)(unix.PidfdOpen(pid, int(flags)))
	if fd < 0 {
		return posix_error(ts)
	}
	// orochi: the code's descriptor (sandbox_fds.go).
	sandboxFdAdd(ts, fd)
	return PyLong_FromLong(int64(fd))
}

// os_pidfd_open parses the arguments of pidfd_open (Argument Clinic).
func os_pidfd_open(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	var pid int
	var flags uint32

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_pidfd_open_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !pid_t_converter(ts, args[0], &pid) {
		return NULL
	}
	if len(args) > 1 && !args[1].IsNULL() {
		if _PyLong_UnsignedInt_Converter(ts, args[1], &flags) == 0 {
			return NULL
		}
	}
	return os_pidfd_open_impl(ts, module, pid, flags)
}

const os_setns__doc__ = "setns($module, /, fd, nstype=0)\n" +
	"--\n" +
	"\n" +
	"Move the calling thread into different namespaces.\n" +
	"\n" +
	"  fd\n" +
	"    A file descriptor to a namespace.\n" +
	"  nstype\n" +
	"    Type of namespace."

var os_setns_parser = _PyArg_Parser{keywords: []string{"fd", "nstype"}, fname: "setns"}

// os_setns_impl is os.setns (HAVE_SETNS). orochi: all the threads of the
// process move to the namespace, so that every Python thread is in it. The
// kernel refuses (EINVAL) the namespaces that a thread cannot enter while
// it shares its attributes with others: user, mount and time namespaces.
// In a program built with cgo, whose threads Go does not know, it is
// ENOTSUP (syscall.AllThreadsSyscall).
func os_setns_impl(ts *ThreadState, module Value, fd int, nstype int) Value {
	if ts.interp.sandbox != nil {
		// orochi: the namespaces are the process's (sandbox.go).
		return sandboxForbid(ts)
	}

	_save := PyEval_SaveThread(ts)
	res := posix_result(ts, posix_setns_all(fd, nstype))
	PyEval_RestoreThread(_save)

	if res != 0 {
		return posix_error(ts)
	}
	return Py_None
}

// posix_setns_all is setns(fd, nstype) in all the threads of the process.
func posix_setns_all(fd int, nstype int) error {
	if _, _, e := syscall.AllThreadsSyscall(unix.SYS_SETNS, uintptr(fd), uintptr(nstype), 0); e != 0 {
		return e
	}
	return nil
}

// os_setns parses the arguments of setns (Argument Clinic).
func os_setns(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	nstype := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_setns_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	fd := PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		return NULL
	}
	if len(args) > 1 && !args[1].IsNULL() {
		if !int_converter(ts, args[1], &nstype) {
			return NULL
		}
	}
	return os_setns_impl(ts, module, fd, nstype)
}

const os_unshare__doc__ = "unshare($module, /, flags)\n" +
	"--\n" +
	"\n" +
	"Disassociate parts of a process (or thread) execution context.\n" +
	"\n" +
	"  flags\n" +
	"    Namespaces to be unshared."

var os_unshare_parser = _PyArg_Parser{keywords: []string{"flags"}, fname: "unshare"}

// os_unshare_impl is os.unshare (HAVE_UNSHARE). orochi: see posix_unshare.
func os_unshare_impl(ts *ThreadState, module Value, flags int) Value {
	if ts.interp.sandbox != nil {
		// orochi: the namespaces are the process's (sandbox.go).
		return sandboxForbid(ts)
	}

	_save := PyEval_SaveThread(ts)
	res := posix_result(ts, posix_unshare(flags))
	PyEval_RestoreThread(_save)

	if res != 0 {
		return posix_error(ts)
	}
	return Py_None
}

// posix_unshare_files are the namespaces that posix_unshare can move the
// whole process to, with their files in /proc/thread-self/ns.
var posix_unshare_files = []struct {
	flag int
	name string
}{
	{unix.CLONE_NEWCGROUP, "cgroup"},
	{unix.CLONE_NEWIPC, "ipc"},
	{unix.CLONE_NEWNET, "net"},
	{unix.CLONE_NEWUTS, "uts"},
}

// posix_unshare is unshare(flags) for the process, as a process with one
// thread sees it. orochi: the system call changes the calling thread only.
//   - CLONE_FS, CLONE_FILES and CLONE_SYSVSEM end the sharing of the
//     working directory, the descriptors and the semaphore adjustments with
//     other processes. The threads of a Go program must go on sharing them,
//     and Go starts no process that shares them, so nothing is to be done.
//   - A new cgroup, IPC, network or UTS namespace is made by one thread, and
//     then all the threads enter it.
//   - The others are EINVAL, the kernel's error for a process with more
//     than one thread: a user, mount or time namespace cannot be entered by
//     the other threads, nor can a new PID namespace before it has a
//     process.
func posix_unshare(flags int) error {
	const nothing = unix.CLONE_FS | unix.CLONE_FILES | unix.CLONE_SYSVSEM
	var namespaces int
	for _, ns := range posix_unshare_files {
		namespaces |= ns.flag
	}
	if flags&^(nothing|namespaces) != 0 {
		return unix.EINVAL
	}
	// Without flags the call changes nothing, but a policy (seccomp) may
	// refuse it.
	if err := unix.Unshare(0); err != nil {
		return err
	}
	flags &^= nothing
	if flags == 0 {
		return nil
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// The namespaces to go back to when the other threads cannot follow.
	var old, new_ []int
	defer func() {
		for _, fd := range append(old, new_...) {
			unix.Close(fd)
		}
	}()
	open := func(fds *[]int) error {
		for _, ns := range posix_unshare_files {
			if flags&ns.flag == 0 {
				continue
			}
			fd, err := unix.Open("/proc/thread-self/ns/"+ns.name, unix.O_RDONLY|unix.O_CLOEXEC, 0)
			if err != nil {
				return err
			}
			*fds = append(*fds, fd)
		}
		return nil
	}
	back := func(err error) error {
		for _, fd := range old {
			if e := unix.Setns(fd, 0); e != nil {
				// This thread stays in the new namespaces: it must run no
				// other goroutine, so the lock is not undone and the
				// thread ends with this goroutine.
				runtime.LockOSThread()
				break
			}
		}
		return err
	}
	if err := open(&old); err != nil {
		return err
	}
	if err := unix.Unshare(flags); err != nil {
		return err
	}
	if err := open(&new_); err != nil {
		return back(err)
	}
	for i, fd := range new_ {
		if err := posix_setns_all(fd, 0); err != nil {
			for _, prev := range old[:i] {
				posix_setns_all(prev, 0)
			}
			return back(err)
		}
	}
	return nil
}

// os_unshare parses the arguments of unshare (Argument Clinic).
func os_unshare(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var flags int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_unshare_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !int_converter(ts, args[0], &flags) {
		return NULL
	}
	return os_unshare_impl(ts, module, flags)
}

// posix_platform_methods are the functions of the module that linux has
// and darwin does not (posix_methods).
var posix_platform_methods = []PyMethodDef{
	{MlName: "sched_getscheduler", MlMeth: methO(os_sched_getscheduler), MlFlags: METH_O, MlDoc: os_sched_getscheduler__doc__},
	{MlName: "sched_setscheduler", MlMeth: methFastcall(os_sched_setscheduler), MlFlags: METH_FASTCALL, MlDoc: os_sched_setscheduler__doc__},
	{MlName: "sched_getparam", MlMeth: methO(os_sched_getparam), MlFlags: METH_O, MlDoc: os_sched_getparam__doc__},
	{MlName: "sched_setparam", MlMeth: methFastcall(os_sched_setparam), MlFlags: METH_FASTCALL, MlDoc: os_sched_setparam__doc__},
	{MlName: "sched_rr_get_interval", MlMeth: methO(os_sched_rr_get_interval), MlFlags: METH_O, MlDoc: os_sched_rr_get_interval__doc__},
	{MlName: "sched_setaffinity", MlMeth: methFastcall(os_sched_setaffinity), MlFlags: METH_FASTCALL, MlDoc: os_sched_setaffinity__doc__},
	{MlName: "sched_getaffinity", MlMeth: methO(os_sched_getaffinity), MlFlags: METH_O, MlDoc: os_sched_getaffinity__doc__},
	{MlName: "setresuid", MlMeth: methFastcall(os_setresuid), MlFlags: METH_FASTCALL, MlDoc: os_setresuid__doc__},
	{MlName: "setresgid", MlMeth: methFastcall(os_setresgid), MlFlags: METH_FASTCALL, MlDoc: os_setresgid__doc__},
	{MlName: "getresuid", MlMeth: methNoargs(os_getresuid), MlFlags: METH_NOARGS, MlDoc: os_getresuid__doc__},
	{MlName: "getresgid", MlMeth: methNoargs(os_getresgid), MlFlags: METH_NOARGS, MlDoc: os_getresgid__doc__},
	{MlName: "pidfd_open", MlMeth: methFastcallKw(os_pidfd_open), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_pidfd_open__doc__},
	{MlName: "setns", MlMeth: methFastcallKw(os_setns), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_setns__doc__},
	{MlName: "unshare", MlMeth: methFastcallKw(os_unshare), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_unshare__doc__},
}
