// The linux constants of the resource module: those of the #ifdef
// blocks of resource_exec that <sys/resource.h> defines, and prlimit,
// which linux has and darwin does not. RLIM_NLIMITS is 16
// (<sys/resource.h>'s RLIM_NLIMITS) and RLIM_INFINITY is all ones, which
// rlim2py reads as 2**64-1.

package vm

import (
	"os"

	"golang.org/x/sys/unix"
)

// RLIM_NLIMITS is <sys/resource.h>'s: the number of resource limits.
const RLIM_NLIMITS = 16

// RLIM_INFINITY_u64 is RLIM_INFINITY as a uint64.
const RLIM_INFINITY_u64 = 0xffffffffffffffff

type resource_constant struct {
	name  string
	value int
}

// resource_all_ins_constants are the constants of resource_exec's
// #ifdef blocks, in their order, that linux defines.
func resource_all_ins_constants() []resource_constant {
	return []resource_constant{
		{"RLIMIT_CPU", unix.RLIMIT_CPU},
		{"RLIMIT_FSIZE", unix.RLIMIT_FSIZE},
		{"RLIMIT_DATA", unix.RLIMIT_DATA},
		{"RLIMIT_STACK", unix.RLIMIT_STACK},
		{"RLIMIT_CORE", unix.RLIMIT_CORE},
		{"RLIMIT_NOFILE", unix.RLIMIT_NOFILE},
		{"RLIMIT_OFILE", unix.RLIMIT_NOFILE}, /* glibc: #define RLIMIT_OFILE RLIMIT_NOFILE */
		{"RLIMIT_AS", unix.RLIMIT_AS},
		{"RLIMIT_RSS", unix.RLIMIT_RSS},
		{"RLIMIT_NPROC", unix.RLIMIT_NPROC},
		{"RLIMIT_MEMLOCK", unix.RLIMIT_MEMLOCK},
		{"RLIMIT_MSGQUEUE", unix.RLIMIT_MSGQUEUE},
		{"RLIMIT_NICE", unix.RLIMIT_NICE},
		{"RLIMIT_RTPRIO", unix.RLIMIT_RTPRIO},
		{"RLIMIT_RTTIME", unix.RLIMIT_RTTIME},
		{"RLIMIT_SIGPENDING", unix.RLIMIT_SIGPENDING},
		{"RUSAGE_SELF", unix.RUSAGE_SELF},
		{"RUSAGE_CHILDREN", unix.RUSAGE_CHILDREN},
		{"RUSAGE_THREAD", unix.RUSAGE_THREAD},
	}
}

const resource_prlimit__doc__ = "prlimit($module, pid, resource, limits=None, /)\n" +
	"--\n" +
	"\n"

//[clinic input]
// resource.prlimit
//
//     pid: pid_t
//     resource: int
//     limits: object = None
//     /
//
//[clinic start generated code]

func resource_prlimit(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var pid int32
	var resource int
	limits := Py_None

	if !_PyArg_CheckPositional(ts, "prlimit", len(args), 2, 3) {
		goto exit
	}
	{
		p := PyLong_AsInt(ts, args[0])
		if p == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		pid = int32(p)
	}
	{
		r := PyLong_AsInt(ts, args[1])
		if r == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		resource = r
	}
	if len(args) == 3 {
		limits = args[2]
	}
	return_value = resource_prlimit_impl(ts, module, pid, resource, limits)

exit:
	return return_value
}

func resource_prlimit_impl(ts *ThreadState, module Value, pid int32, resource int, limits Value) Value {
	var old_limit, new_limit unix.Rlimit

	if resource < 0 || resource >= RLIM_NLIMITS {
		PyErr_SetString(ts, PyExc_ValueError,
			"invalid resource specified")
		return NULL
	}

	limitsArg := limits
	if limitsArg.IsNULL() {
		limitsArg = Py_None
	}
	if PySys_Audit(ts, "resource.prlimit", int(pid), resource, limitsArg) < 0 {
		return NULL
	}
	if ts.interp.sandbox != nil && !Is(limits, Py_None) {
		// orochi: the limits are the whole process's, or another
		// process's (sandbox.go); reading the own ones is allowed.
		return sandboxForbid(ts)
	}
	if sandboxDeniesPid(ts, int(pid)) {
		return NULL
	}

	var err error
	if !Is(limits, Py_None) {
		if py2rlimit(ts, limits, &new_limit) < 0 {
			return NULL
		}
		err = unix.Prlimit(int(pid), resource, &new_limit, &old_limit)
		if err == nil && resource == unix.RLIMIT_NOFILE && (pid == 0 || int(pid) == os.Getpid()) {
			nofile_clear()
		}
	} else {
		err = unix.Prlimit(int(pid), resource, nil, &old_limit)
	}

	if err != nil {
		errno := posix_errno(err)
		if errno == int(unix.EINVAL) {
			PyErr_SetString(ts, PyExc_ValueError,
				"current limit exceeds maximum limit")
		} else {
			ts.errno = errno
			return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		return NULL
	}
	return rlimit2py(ts, old_limit)
}

// resource_platform_methods are the methods of the platform beyond the
// shared ones: prlimit, which goes between getrlimit and setrlimit.
func resource_platform_methods() []PyMethodDef {
	return []PyMethodDef{
		{MlName: "prlimit", MlMeth: methFastcall(resource_prlimit), MlFlags: METH_FASTCALL, MlDoc: resource_prlimit__doc__},
	}
}

// sandbox_rusage_who are the arguments of getrusage(2) that a sandbox allows.
var sandbox_rusage_who = []int{unix.RUSAGE_SELF, unix.RUSAGE_CHILDREN, unix.RUSAGE_THREAD}
