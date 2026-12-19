//go:build linux

package orochi

import "golang.org/x/sys/unix"

// filterArchDenied are the system calls of amd64 that the filter must refuse.
var filterArchDenied = map[string]int{"iopl": unix.SYS_IOPL, "ioperm": unix.SYS_IOPERM}
