// Translates Modules/errnomodule.c of CPython 3.14.6: the errno module, the
// errno symbols of the platform and errorcode, the dict that maps their
// values to their names.
//
// orochi: errno_exec adds the symbols in the order of C's add_errcode
// calls, which errno_codes lists with the macro that each tests with
// #ifdef (and, for the ones with an #else branch, the WinSock macro that
// Windows uses in its place). The values of the macros, which C takes from
// the platform's headers, are errno_macros, in errnomodule_darwin.go,
// errnomodule_linux.go and errnomodule_windows.go; a macro that a
// platform's headers do not define is not in its errno_macros. The
// #if defined(__wasi__) block, which defines ESHUTDOWN as EPIPE on WASI,
// is left out: orochi does not run on WASI.

package vm

/*
 * Pull in the system error definitions
 */

// errno_methods are the functions of the errno module: none.
var errno_methods = []PyMethodDef{}

/* Helper function doing the dictionary inserting */

// _add_errcode adds name_str with the value code_int to module_dict and
// code_int with the value name_str to error_dict.
func _add_errcode(ts *ThreadState, module_dict, error_dict Value, name_str string, code_int int) int {
	name := PyUnicode_FromString(name_str)
	code := PyLong_FromLong(int64(code_int))

	/* insert in modules dict */
	if PyDict_SetItem(ts, module_dict, name, code) < 0 {
		return -1
	}
	/* insert in errorcode dict */
	if PyDict_SetItem(ts, error_dict, code, name) < 0 {
		return -1
	}
	return 0
}

// errno_exec adds errorcode and the errno symbols to the errno module.
func errno_exec(ts *ThreadState, module Value) int {
	module_dict := PyModule_GetDict(ts, module) // Borrowed ref.
	if module_dict.IsNULL() {
		return -1
	}
	error_dict := PyDict_New()
	if PyDict_SetItemString(ts, module_dict, "errorcode", error_dict) < 0 {
		return -1
	}

	/*
	 * The names and comments are borrowed from linux/include/errno.h,
	 * which should be pretty all-inclusive.  However, the Solaris specific
	 * names and comments are borrowed from sys/errno.h in Solaris.
	 * MacOSX specific names and comments are borrowed from sys/errno.h in
	 * MacOSX.
	 */
	for _, c := range errno_codes {
		// #ifdef macro
		code, ok := errno_macros[c.macro]
		if !ok && c.wsa != "" {
			// #else #ifdef wsa
			code, ok = errno_macros[c.wsa]
		}
		if !ok {
			continue
		}
		if _add_errcode(ts, module_dict, error_dict, c.name, code) < 0 {
			return -1
		}
	}

	return 0
}

// errno_codes are the add_errcode calls of errno_exec, in their order: the
// name, the macro that #ifdef tests and whose value the name gets, the
// macro of the #else branch, if any, and the comment.
var errno_codes = []struct {
	name, macro, wsa, comment string
}{
	{"ENODEV", "ENODEV", "", "No such device"},
	{"ENOCSI", "ENOCSI", "", "No CSI structure available"},
	{"EHOSTUNREACH", "EHOSTUNREACH", "WSAEHOSTUNREACH", "No route to host"},
	{"ENOMSG", "ENOMSG", "", "No message of desired type"},
	{"EUCLEAN", "EUCLEAN", "", "Structure needs cleaning"},
	{"EL2NSYNC", "EL2NSYNC", "", "Level 2 not synchronized"},
	{"EL2HLT", "EL2HLT", "", "Level 2 halted"},
	{"ENODATA", "ENODATA", "", "No data available"},
	{"ENOTBLK", "ENOTBLK", "", "Block device required"},
	{"ENOSYS", "ENOSYS", "", "Function not implemented"},
	{"EPIPE", "EPIPE", "", "Broken pipe"},
	{"EINVAL", "EINVAL", "WSAEINVAL", "Invalid argument"},
	{"EOVERFLOW", "EOVERFLOW", "", "Value too large for defined data type"},
	{"EADV", "EADV", "", "Advertise error"},
	{"EINTR", "EINTR", "WSAEINTR", "Interrupted system call"},
	{"EUSERS", "EUSERS", "WSAEUSERS", "Too many users"},
	{"ENOTEMPTY", "ENOTEMPTY", "WSAENOTEMPTY", "Directory not empty"},
	{"ENOBUFS", "ENOBUFS", "WSAENOBUFS", "No buffer space available"},
	{"EPROTO", "EPROTO", "", "Protocol error"},
	{"EREMOTE", "EREMOTE", "WSAEREMOTE", "Object is remote"},
	{"ENAVAIL", "ENAVAIL", "", "No XENIX semaphores available"},
	{"ECHILD", "ECHILD", "", "No child processes"},
	{"ELOOP", "ELOOP", "WSAELOOP", "Too many symbolic links encountered"},
	{"EXDEV", "EXDEV", "", "Cross-device link"},
	{"E2BIG", "E2BIG", "", "Arg list too long"},
	{"ESRCH", "ESRCH", "", "No such process"},
	{"EMSGSIZE", "EMSGSIZE", "WSAEMSGSIZE", "Message too long"},
	{"EAFNOSUPPORT", "EAFNOSUPPORT", "WSAEAFNOSUPPORT", "Address family not supported by protocol"},
	{"EBADR", "EBADR", "", "Invalid request descriptor"},
	{"EHOSTDOWN", "EHOSTDOWN", "WSAEHOSTDOWN", "Host is down"},
	{"EPFNOSUPPORT", "EPFNOSUPPORT", "WSAEPFNOSUPPORT", "Protocol family not supported"},
	{"ENOPROTOOPT", "ENOPROTOOPT", "WSAENOPROTOOPT", "Protocol not available"},
	{"EBUSY", "EBUSY", "", "Device or resource busy"},
	{"EWOULDBLOCK", "EWOULDBLOCK", "WSAEWOULDBLOCK", "Operation would block"},
	{"EBADFD", "EBADFD", "", "File descriptor in bad state"},
	{"EDOTDOT", "EDOTDOT", "", "RFS specific error"},
	{"EISCONN", "EISCONN", "WSAEISCONN", "Transport endpoint is already connected"},
	{"ENOANO", "ENOANO", "", "No anode"},
	{"ESHUTDOWN", "ESHUTDOWN", "WSAESHUTDOWN", "Cannot send after transport endpoint shutdown"},
	{"ECHRNG", "ECHRNG", "", "Channel number out of range"},
	{"ELIBBAD", "ELIBBAD", "", "Accessing a corrupted shared library"},
	{"ENONET", "ENONET", "", "Machine is not on the network"},
	{"EBADE", "EBADE", "", "Invalid exchange"},
	{"EBADF", "EBADF", "WSAEBADF", "Bad file number"},
	{"EMULTIHOP", "EMULTIHOP", "", "Multihop attempted"},
	{"EIO", "EIO", "", "I/O error"},
	{"EUNATCH", "EUNATCH", "", "Protocol driver not attached"},
	{"EPROTOTYPE", "EPROTOTYPE", "WSAEPROTOTYPE", "Protocol wrong type for socket"},
	{"ENOSPC", "ENOSPC", "", "No space left on device"},
	{"ENOEXEC", "ENOEXEC", "", "Exec format error"},
	{"EALREADY", "EALREADY", "WSAEALREADY", "Operation already in progress"},
	{"ENETDOWN", "ENETDOWN", "WSAENETDOWN", "Network is down"},
	{"ENOTNAM", "ENOTNAM", "", "Not a XENIX named type file"},
	{"EACCES", "EACCES", "WSAEACCES", "Permission denied"},
	{"ELNRNG", "ELNRNG", "", "Link number out of range"},
	{"EILSEQ", "EILSEQ", "", "Illegal byte sequence"},
	{"ENOTDIR", "ENOTDIR", "", "Not a directory"},
	{"ENOTUNIQ", "ENOTUNIQ", "", "Name not unique on network"},
	{"EPERM", "EPERM", "", "Operation not permitted"},
	{"EDOM", "EDOM", "", "Math argument out of domain of func"},
	{"EXFULL", "EXFULL", "", "Exchange full"},
	{"ECONNREFUSED", "ECONNREFUSED", "WSAECONNREFUSED", "Connection refused"},
	{"EISDIR", "EISDIR", "", "Is a directory"},
	{"EPROTONOSUPPORT", "EPROTONOSUPPORT", "WSAEPROTONOSUPPORT", "Protocol not supported"},
	{"EROFS", "EROFS", "", "Read-only file system"},
	{"EADDRNOTAVAIL", "EADDRNOTAVAIL", "WSAEADDRNOTAVAIL", "Cannot assign requested address"},
	{"EIDRM", "EIDRM", "", "Identifier removed"},
	{"ECOMM", "ECOMM", "", "Communication error on send"},
	{"ESRMNT", "ESRMNT", "", "Srmount error"},
	{"EREMOTEIO", "EREMOTEIO", "", "Remote I/O error"},
	{"EL3RST", "EL3RST", "", "Level 3 reset"},
	{"EBADMSG", "EBADMSG", "", "Not a data message"},
	{"ENFILE", "ENFILE", "", "File table overflow"},
	{"ELIBMAX", "ELIBMAX", "", "Attempting to link in too many shared libraries"},
	{"ESPIPE", "ESPIPE", "", "Illegal seek"},
	{"ENOLINK", "ENOLINK", "", "Link has been severed"},
	{"ENETRESET", "ENETRESET", "WSAENETRESET", "Network dropped connection because of reset"},
	{"ETIMEDOUT", "ETIMEDOUT", "WSAETIMEDOUT", "Connection timed out"},
	{"ENOENT", "ENOENT", "", "No such file or directory"},
	{"EEXIST", "EEXIST", "", "File exists"},
	{"EDQUOT", "EDQUOT", "WSAEDQUOT", "Quota exceeded"},
	{"ENOSTR", "ENOSTR", "", "Device not a stream"},
	{"EBADSLT", "EBADSLT", "", "Invalid slot"},
	{"EBADRQC", "EBADRQC", "", "Invalid request code"},
	{"ELIBACC", "ELIBACC", "", "Can not access a needed shared library"},
	{"EFAULT", "EFAULT", "WSAEFAULT", "Bad address"},
	{"EFBIG", "EFBIG", "", "File too large"},
	{"EDEADLK", "EDEADLK", "", "Resource deadlock would occur"},
	{"ENOTCONN", "ENOTCONN", "WSAENOTCONN", "Transport endpoint is not connected"},
	{"EDESTADDRREQ", "EDESTADDRREQ", "WSAEDESTADDRREQ", "Destination address required"},
	{"ELIBSCN", "ELIBSCN", "", ".lib section in a.out corrupted"},
	{"ENOLCK", "ENOLCK", "", "No record locks available"},
	{"EISNAM", "EISNAM", "", "Is a named type file"},
	{"ECONNABORTED", "ECONNABORTED", "WSAECONNABORTED", "Software caused connection abort"},
	{"ENETUNREACH", "ENETUNREACH", "WSAENETUNREACH", "Network is unreachable"},
	{"ESTALE", "ESTALE", "WSAESTALE", "Stale NFS file handle"},
	{"ENOSR", "ENOSR", "", "Out of streams resources"},
	{"ENOMEM", "ENOMEM", "", "Out of memory"},
	{"ENOTSOCK", "ENOTSOCK", "WSAENOTSOCK", "Socket operation on non-socket"},
	{"ESTRPIPE", "ESTRPIPE", "", "Streams pipe error"},
	{"EMLINK", "EMLINK", "", "Too many links"},
	{"ERANGE", "ERANGE", "", "Math result not representable"},
	{"ELIBEXEC", "ELIBEXEC", "", "Cannot exec a shared library directly"},
	{"EL3HLT", "EL3HLT", "", "Level 3 halted"},
	{"ECONNRESET", "ECONNRESET", "WSAECONNRESET", "Connection reset by peer"},
	{"EADDRINUSE", "EADDRINUSE", "WSAEADDRINUSE", "Address already in use"},
	{"EOPNOTSUPP", "EOPNOTSUPP", "WSAEOPNOTSUPP", "Operation not supported on transport endpoint"},
	{"EREMCHG", "EREMCHG", "", "Remote address changed"},
	{"EAGAIN", "EAGAIN", "", "Try again"},
	{"ENAMETOOLONG", "ENAMETOOLONG", "WSAENAMETOOLONG", "File name too long"},
	{"ENOTTY", "ENOTTY", "", "Not a typewriter"},
	{"ERESTART", "ERESTART", "", "Interrupted system call should be restarted"},
	{"ESOCKTNOSUPPORT", "ESOCKTNOSUPPORT", "WSAESOCKTNOSUPPORT", "Socket type not supported"},
	{"ETIME", "ETIME", "", "Timer expired"},
	{"EBFONT", "EBFONT", "", "Bad font file format"},
	{"EDEADLOCK", "EDEADLOCK", "", "Error EDEADLOCK"},
	{"ETOOMANYREFS", "ETOOMANYREFS", "WSAETOOMANYREFS", "Too many references: cannot splice"},
	{"EMFILE", "EMFILE", "WSAEMFILE", "Too many open files"},
	{"ETXTBSY", "ETXTBSY", "", "Text file busy"},
	{"EINPROGRESS", "EINPROGRESS", "WSAEINPROGRESS", "Operation now in progress"},
	{"ENXIO", "ENXIO", "", "No such device or address"},
	{"ENOPKG", "ENOPKG", "", "Package not installed"},
	{"WSASY", "WSASY", "", "Error WSASY"},
	{"WSAEHOSTDOWN", "WSAEHOSTDOWN", "", "Host is down"},
	{"WSAENETDOWN", "WSAENETDOWN", "", "Network is down"},
	{"WSAENOTSOCK", "WSAENOTSOCK", "", "Socket operation on non-socket"},
	{"WSAEHOSTUNREACH", "WSAEHOSTUNREACH", "", "No route to host"},
	{"WSAELOOP", "WSAELOOP", "", "Too many symbolic links encountered"},
	{"WSAEMFILE", "WSAEMFILE", "", "Too many open files"},
	{"WSAESTALE", "WSAESTALE", "", "Stale NFS file handle"},
	{"WSAVERNOTSUPPORTED", "WSAVERNOTSUPPORTED", "", "Error WSAVERNOTSUPPORTED"},
	{"WSAENETUNREACH", "WSAENETUNREACH", "", "Network is unreachable"},
	{"WSAEPROCLIM", "WSAEPROCLIM", "", "Error WSAEPROCLIM"},
	{"WSAEFAULT", "WSAEFAULT", "", "Bad address"},
	{"WSANOTINITIALISED", "WSANOTINITIALISED", "", "Error WSANOTINITIALISED"},
	{"WSAEUSERS", "WSAEUSERS", "", "Too many users"},
	{"WSAMAKEASYNCREPL", "WSAMAKEASYNCREPL", "", "Error WSAMAKEASYNCREPL"},
	{"WSAENOPROTOOPT", "WSAENOPROTOOPT", "", "Protocol not available"},
	{"WSAECONNABORTED", "WSAECONNABORTED", "", "Software caused connection abort"},
	{"WSAENAMETOOLONG", "WSAENAMETOOLONG", "", "File name too long"},
	{"WSAENOTEMPTY", "WSAENOTEMPTY", "", "Directory not empty"},
	{"WSAESHUTDOWN", "WSAESHUTDOWN", "", "Cannot send after transport endpoint shutdown"},
	{"WSAEAFNOSUPPORT", "WSAEAFNOSUPPORT", "", "Address family not supported by protocol"},
	{"WSAETOOMANYREFS", "WSAETOOMANYREFS", "", "Too many references: cannot splice"},
	{"WSAEACCES", "WSAEACCES", "", "Permission denied"},
	{"WSATR", "WSATR", "", "Error WSATR"},
	{"WSABASEERR", "WSABASEERR", "", "Error WSABASEERR"},
	{"WSADESCRIPTIO", "WSADESCRIPTIO", "", "Error WSADESCRIPTIO"},
	{"WSAEMSGSIZE", "WSAEMSGSIZE", "", "Message too long"},
	{"WSAEBADF", "WSAEBADF", "", "Bad file number"},
	{"WSAECONNRESET", "WSAECONNRESET", "", "Connection reset by peer"},
	{"WSAGETSELECTERRO", "WSAGETSELECTERRO", "", "Error WSAGETSELECTERRO"},
	{"WSAETIMEDOUT", "WSAETIMEDOUT", "", "Connection timed out"},
	{"WSAENOBUFS", "WSAENOBUFS", "", "No buffer space available"},
	{"WSAEDISCON", "WSAEDISCON", "", "Error WSAEDISCON"},
	{"WSAEINTR", "WSAEINTR", "", "Interrupted system call"},
	{"WSAEPROTOTYPE", "WSAEPROTOTYPE", "", "Protocol wrong type for socket"},
	{"WSAHOS", "WSAHOS", "", "Error WSAHOS"},
	{"WSAEADDRINUSE", "WSAEADDRINUSE", "", "Address already in use"},
	{"WSAEADDRNOTAVAIL", "WSAEADDRNOTAVAIL", "", "Cannot assign requested address"},
	{"WSAEALREADY", "WSAEALREADY", "", "Operation already in progress"},
	{"WSAEPROTONOSUPPORT", "WSAEPROTONOSUPPORT", "", "Protocol not supported"},
	{"WSASYSNOTREADY", "WSASYSNOTREADY", "", "Error WSASYSNOTREADY"},
	{"WSAEWOULDBLOCK", "WSAEWOULDBLOCK", "", "Operation would block"},
	{"WSAEPFNOSUPPORT", "WSAEPFNOSUPPORT", "", "Protocol family not supported"},
	{"WSAEOPNOTSUPP", "WSAEOPNOTSUPP", "", "Operation not supported on transport endpoint"},
	{"WSAEISCONN", "WSAEISCONN", "", "Transport endpoint is already connected"},
	{"WSAEDQUOT", "WSAEDQUOT", "", "Quota exceeded"},
	{"WSAENOTCONN", "WSAENOTCONN", "", "Transport endpoint is not connected"},
	{"WSAEREMOTE", "WSAEREMOTE", "", "Object is remote"},
	{"WSAEINVAL", "WSAEINVAL", "", "Invalid argument"},
	{"WSAEINPROGRESS", "WSAEINPROGRESS", "", "Operation now in progress"},
	{"WSAGETSELECTEVEN", "WSAGETSELECTEVEN", "", "Error WSAGETSELECTEVEN"},
	{"WSAESOCKTNOSUPPORT", "WSAESOCKTNOSUPPORT", "", "Socket type not supported"},
	{"WSAGETASYNCERRO", "WSAGETASYNCERRO", "", "Error WSAGETASYNCERRO"},
	{"WSAMAKESELECTREPL", "WSAMAKESELECTREPL", "", "Error WSAMAKESELECTREPL"},
	{"WSAGETASYNCBUFLE", "WSAGETASYNCBUFLE", "", "Error WSAGETASYNCBUFLE"},
	{"WSAEDESTADDRREQ", "WSAEDESTADDRREQ", "", "Destination address required"},
	{"WSAECONNREFUSED", "WSAECONNREFUSED", "", "Connection refused"},
	{"WSAENETRESET", "WSAENETRESET", "", "Network dropped connection because of reset"},
	{"WSAN", "WSAN", "", "Error WSAN"},
	{"ENOMEDIUM", "ENOMEDIUM", "", "No medium found"},
	{"EMEDIUMTYPE", "EMEDIUMTYPE", "", "Wrong medium type"},
	{"ECANCELED", "ECANCELED", "", "Operation Canceled"},
	{"ENOKEY", "ENOKEY", "", "Required key not available"},
	{"EHWPOISON", "EHWPOISON", "", "Memory page has hardware error"},
	{"EKEYEXPIRED", "EKEYEXPIRED", "", "Key has expired"},
	{"EKEYREVOKED", "EKEYREVOKED", "", "Key has been revoked"},
	{"EKEYREJECTED", "EKEYREJECTED", "", "Key was rejected by service"},
	{"EOWNERDEAD", "EOWNERDEAD", "", "Owner died"},
	{"ENOTRECOVERABLE", "ENOTRECOVERABLE", "", "State not recoverable"},
	{"ERFKILL", "ERFKILL", "", "Operation not possible due to RF-kill"},
	{"ECANCELED", "ECANCELED", "", "Operation canceled"},
	{"ENOTSUP", "ENOTSUP", "", "Operation not supported"},
	{"EOWNERDEAD", "EOWNERDEAD", "", "Process died with the lock"},
	{"ENOTRECOVERABLE", "ENOTRECOVERABLE", "", "Lock is not recoverable"},
	{"ELOCKUNMAPPED", "ELOCKUNMAPPED", "", "Locked lock was unmapped"},
	{"ENOTACTIVE", "ENOTACTIVE", "", "Facility is not active"},
	{"EAUTH", "EAUTH", "", "Authentication error"},
	{"EBADARCH", "EBADARCH", "", "Bad CPU type in executable"},
	{"EBADEXEC", "EBADEXEC", "", "Bad executable (or shared library)"},
	{"EBADMACHO", "EBADMACHO", "", "Malformed Mach-o file"},
	{"EBADRPC", "EBADRPC", "", "RPC struct is bad"},
	{"EDEVERR", "EDEVERR", "", "Device error"},
	{"EFTYPE", "EFTYPE", "", "Inappropriate file type or format"},
	{"ENEEDAUTH", "ENEEDAUTH", "", "Need authenticator"},
	{"ENOATTR", "ENOATTR", "", "Attribute not found"},
	{"ENOPOLICY", "ENOPOLICY", "", "Policy not found"},
	{"EPROCLIM", "EPROCLIM", "", "Too many processes"},
	{"EPROCUNAVAIL", "EPROCUNAVAIL", "", "Bad procedure for program"},
	{"EPROGMISMATCH", "EPROGMISMATCH", "", "Program version wrong"},
	{"EPROGUNAVAIL", "EPROGUNAVAIL", "", "RPC prog. not avail"},
	{"EPWROFF", "EPWROFF", "", "Device power is off"},
	{"ERPCMISMATCH", "ERPCMISMATCH", "", "RPC version wrong"},
	{"ESHLIBVERS", "ESHLIBVERS", "", "Shared library version mismatch"},
	{"EQFULL", "EQFULL", "", "Interface output queue is full"},
	{"ENOTCAPABLE", "ENOTCAPABLE", "", "Capabilities insufficient"},
}

// errno__doc__ is the doc of the errno module.
const errno__doc__ = "This module makes available standard errno system symbols.\n" +
	"\n" +
	"The value of each symbol is the corresponding integer value,\n" +
	"e.g., on most systems, errno.ENOENT equals the integer 2.\n" +
	"\n" +
	"The dictionary errno.errorcode maps numeric codes to symbol names,\n" +
	"e.g., errno.errorcode[2] could be the string 'ENOENT'.\n" +
	"\n" +
	"Symbols that are not relevant to the underlying system are not defined.\n" +
	"\n" +
	"To map error codes to error messages, use the function os.strerror(),\n" +
	"e.g. os.strerror(2) could return 'No such file or directory'."

// errnomodule is the definition of the errno module.
var errnomodule = PyModuleDef{
	MName:    "errno",
	MDoc:     errno__doc__,
	MMethods: errno_methods,
	MExec:    errno_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_errno makes the errno module.
func PyInit_errno(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &errnomodule)
}

func init() {
	PyImport_AppendInittab("errno", PyInit_errno)
}
