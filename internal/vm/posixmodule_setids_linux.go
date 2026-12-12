//go:build linux

package vm

import "syscall"

// posixSetgroups is Linux's process-wide setgroups. Go's syscall package
// performs it on every thread (its glibc setgroups replacement); a raw
// syscall would change only the calling thread.
func posixSetgroups(groups []uint32) error {
	gids := make([]int, len(groups))
	for i, gid := range groups {
		gids[i] = int(gid)
	}
	return syscall.Setgroups(gids)
}
