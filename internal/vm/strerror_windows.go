//go:build windows

package vm

import "syscall"

// strerror returns the message of errno as PyErr_SetFromErrno gives it on
// Windows: the C runtime's _sys_errlist for errno values it lists, else the
// system's message for a Windows error code.
//
// orochi: the fallback is Go's FormatMessage text, in US English where
// CPython asks for the default language, with its trailing newline removed
// but not, as CPython also does, trailing dots.
func strerror(errno int) string {
	if errno > 0 && errno < len(_sys_errlist) {
		return _sys_errlist[errno]
	}
	return syscall.Errno(errno).Error()
}

// _sys_errlist is the Microsoft C runtime's table of errno messages.
var _sys_errlist = [...]string{
	"No error",
	"Operation not permitted",
	"No such file or directory",
	"No such process",
	"Interrupted function call",
	"Input/output error",
	"No such device or address",
	"Arg list too long",
	"Exec format error",
	"Bad file descriptor",
	"No child processes",
	"Resource temporarily unavailable",
	"Not enough space",
	"Permission denied",
	"Bad address",
	"Unknown error",
	"Resource device",
	"File exists",
	"Improper link",
	"No such device",
	"Not a directory",
	"Is a directory",
	"Invalid argument",
	"Too many open files in system",
	"Too many open files",
	"Inappropriate I/O control operation",
	"Unknown error",
	"File too large",
	"No space left on device",
	"Invalid seek",
	"Read-only file system",
	"Too many links",
	"Broken pipe",
	"Domain error",
	"Result too large",
	"Unknown error",
	"Resource deadlock avoided",
	"Unknown error",
	"Filename too long",
	"No locks available",
	"Function not implemented",
	"Directory not empty",
	"Illegal byte sequence",
}
