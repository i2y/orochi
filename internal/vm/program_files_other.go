//go:build !darwin && !linux

package vm

// programOpened is empty: the program's files are files on darwin and linux
// only.
type programOpened struct{}

func fileDevice(path string) uint64 { return 0 }

func fdInherits(fd int) bool { return false }
