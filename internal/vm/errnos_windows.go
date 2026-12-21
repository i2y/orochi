// The errno values that Objects/exceptions.c of CPython 3.15.3 maps to
// subclasses of OSError on Windows: the C runtime's errno.h, with the
// WinSock codes where it has no value, and WSAETIMEDOUT besides.

package vm

const (
	EAGAIN       = 11
	EALREADY     = 103
	EINPROGRESS  = 112
	EWOULDBLOCK  = 140
	EPIPE        = 32
	ESHUTDOWN    = 10058 // WSAESHUTDOWN
	ECHILD       = 10
	ECONNABORTED = 106
	ECONNREFUSED = 107
	ECONNRESET   = 108
	EEXIST       = 17
	ENOENT       = 2
	EISDIR       = 21
	ENOTDIR      = 20
	EINTR        = 4
	EACCES       = 13
	EPERM        = 1
	ESRCH        = 3
	ETIMEDOUT    = 138

	// The errno values of the math functions (float and complex).
	EDOM   = 33
	ERANGE = 34

	WSAETIMEDOUT = 10060
)

func init() {
	errnomapEntries = append(errnomapEntries, struct {
		typ  **TypeObject
		code int
	}{&PyExc_TimeoutError, WSAETIMEDOUT})
}
