package vm

// UseCFileLimit does nothing on windows, which has no RLIMIT_NOFILE and
// whose Go runtime changes no limit (fdlimit_unix.go).
func UseCFileLimit() {}

// UseCFileDescriptors does nothing on windows, whose Go runtime keeps
// handles, not descriptors (startup_fds_unix.go).
func UseCFileDescriptors(free func()) {}

// own_fd is false: orochi opens no descriptor for itself here.
func own_fd(fd int) bool { return false }
