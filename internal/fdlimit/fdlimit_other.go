//go:build !darwin && !(linux && (amd64 || arm64 || loong64 || riscv64))

package fdlimit

// getrlimitNofile records nothing: the platform has no RLIMIT_NOFILE
// (windows), or this package does not know its system call (other
// architectures of linux), where children keep the limit they inherit.
func getrlimitNofile() (cur, max uint64, ok bool) {
	return 0, 0, false
}
