package vm

// UseCFileLimit does nothing on windows, which has no RLIMIT_NOFILE and
// whose Go runtime changes no limit (fdlimit_unix.go).
func UseCFileLimit() {}
