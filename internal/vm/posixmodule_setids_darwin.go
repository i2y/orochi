//go:build darwin

package vm

import "syscall"

// posixSetgroups is libSystem's setgroups. Process credentials are
// process-wide on Darwin, so the thin libSystem call is the C library's
// operation itself.
func posixSetgroups(groups []uint32) error {
	var list *uint32
	if len(groups) != 0 {
		list = &groups[0]
	}
	if errno := posixsubprocess_child_setgroups(len(groups), list); errno != 0 {
		return syscall.Errno(errno)
	}
	return nil
}
