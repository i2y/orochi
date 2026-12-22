// The darwin constants of the resource module: those of the #ifdef
// blocks of resource_exec that <sys/resource.h> defines. RLIM_NLIMITS
// is 9 and RLIM_INFINITY is 0x7fffffffffffffff (xnu's rlim_t is
// unsigned, but its infinity is INT64_MAX).

package vm

import "golang.org/x/sys/unix"

// RLIM_NLIMITS is <sys/resource.h>'s: the number of resource limits.
const RLIM_NLIMITS = 9

// RLIM_INFINITY_u64 is RLIM_INFINITY as a uint64.
const RLIM_INFINITY_u64 = 0x7fffffffffffffff

type resource_constant struct {
	name  string
	value int
}

// resource_all_ins_constants are the constants of resource_exec's
// #ifdef blocks, in their order, that darwin defines.
func resource_all_ins_constants() []resource_constant {
	return []resource_constant{
		{"RLIMIT_CPU", unix.RLIMIT_CPU},
		{"RLIMIT_FSIZE", unix.RLIMIT_FSIZE},
		{"RLIMIT_DATA", unix.RLIMIT_DATA},
		{"RLIMIT_STACK", unix.RLIMIT_STACK},
		{"RLIMIT_CORE", unix.RLIMIT_CORE},
		{"RLIMIT_NOFILE", unix.RLIMIT_NOFILE},
		{"RLIMIT_AS", unix.RLIMIT_AS},
		{"RLIMIT_RSS", unix.RLIMIT_AS}, /* RLIMIT_RSS is RLIMIT_AS */
		{"RLIMIT_NPROC", unix.RLIMIT_NPROC},
		{"RLIMIT_MEMLOCK", unix.RLIMIT_MEMLOCK},
		{"RUSAGE_SELF", unix.RUSAGE_SELF},
		{"RUSAGE_CHILDREN", unix.RUSAGE_CHILDREN},
	}
}

// resource_platform_methods are the methods of the platform beyond the
// shared ones: none on darwin, which has no prlimit.
func resource_platform_methods() []PyMethodDef {
	return nil
}

// sandbox_rusage_who are the arguments of getrusage(2) that a sandbox allows.
var sandbox_rusage_who = []int{unix.RUSAGE_SELF, unix.RUSAGE_CHILDREN}
