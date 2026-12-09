//go:build unix

// The errno values of the platform that Objects/exceptions.c of CPython
// 3.14.6 maps to subclasses of OSError.

package vm

import "syscall"

const (
	EAGAIN       = int(syscall.EAGAIN)
	EALREADY     = int(syscall.EALREADY)
	EINPROGRESS  = int(syscall.EINPROGRESS)
	EWOULDBLOCK  = int(syscall.EWOULDBLOCK)
	EPIPE        = int(syscall.EPIPE)
	ESHUTDOWN    = int(syscall.ESHUTDOWN)
	ECHILD       = int(syscall.ECHILD)
	ECONNABORTED = int(syscall.ECONNABORTED)
	ECONNREFUSED = int(syscall.ECONNREFUSED)
	ECONNRESET   = int(syscall.ECONNRESET)
	EEXIST       = int(syscall.EEXIST)
	ENOENT       = int(syscall.ENOENT)
	EISDIR       = int(syscall.EISDIR)
	ENOTDIR      = int(syscall.ENOTDIR)
	EINTR        = int(syscall.EINTR)
	EACCES       = int(syscall.EACCES)
	EPERM        = int(syscall.EPERM)
	ESRCH        = int(syscall.ESRCH)
	ETIMEDOUT    = int(syscall.ETIMEDOUT)

	// The errno values of the math functions (float and complex).
	EDOM   = int(syscall.EDOM)
	ERANGE = int(syscall.ERANGE)
)
