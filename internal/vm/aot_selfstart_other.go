//go:build !darwin && !linux

package vm

// readProcessInfo is missing on this system: a binary does not see which
// process started it.
func readProcessInfo(pid int) (processInfo, bool) {
	return processInfo{}, false
}
