package runtimefds

// 256 is the usual limit of open files on darwin. A number costs two system
// calls at every start, so that a higher limit is followed only up to 1024.
const (
	most_taken = 1024
	most_free  = 256
)

// close_range reports false: darwin has no such system call.
func close_range(first, last int) bool { return false }

// drop_cpu_limit does nothing: only linux has cgroups.
func drop_cpu_limit() {}
