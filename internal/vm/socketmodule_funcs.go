//go:build darwin || linux

// Translates the module functions and initialization of
// Modules/socketmodule.c of CPython 3.15.3 with
// Modules/clinic/socketmodule.c.h (see socketmodule.go).
//
// orochi: the module state is the interpreter state of socketmodule.go
// (see its header); the C API capsule holds a Go struct, whose references
// the collector keeps (there is no sock_capi_free, objects being freed by
// Go).

package vm

import (
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

// socket_constant is a constant that socket_exec adds.
type socket_constant struct {
	name  string
	value int64
}

/* gethostname() and sethostname(). */

func socket_gethostname(ts *ThreadState, self Value) Value {
	if PySys_Audit(ts, "socket.gethostname") < 0 {
		return NULL
	}
	buf := make([]byte, 1024)
	_save := PyEval_SaveThread(ts)
	res := libc_gethostname(ts, buf[:len(buf)-1])
	PyEval_RestoreThread(_save)
	if res < 0 {
		return set_error(ts)
	}
	buf[len(buf)-1] = 0
	return PyUnicode_DecodeFSDefault(ts, cstringAt(buf))
}

func socket_sethostname(ts *ThreadState, self Value, args *TupleObject) Value {
	var hnobj Value
	var buf Py_buffer
	var res int

	if !PyArg_ParseTuple(ts, args, "S:sethostname", &hnobj) {
		PyErr_Clear(ts)
		if !PyArg_ParseTuple(ts, args, "O&:sethostname",
			PyUnicode_FSConverter, &hnobj) {
			return NULL
		}
	}

	if PySys_Audit(ts, "socket.sethostname", hnobj) < 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: the host name is the system's (sandbox.go).
		return sandboxForbid(ts)
	}

	res = PyObject_GetBuffer(ts, hnobj, &buf, PyBUF_SIMPLE)
	if res == 0 {
		_save := PyEval_SaveThread(ts)
		res = libc_sethostname(ts, buf.Buf[:buf.Len])
		PyEval_RestoreThread(_save)
		PyBuffer_Release(ts, &buf)
	}
	if res != 0 {
		return set_error(ts)
	}
	return Py_None
}

/* gethostbyname(), gethostbyname_ex() and gethostbyaddr(). */

func socket_gethostbyname(ts *ThreadState, self Value, args *TupleObject) Value {
	var name string
	ret := NULL

	if !PyArg_ParseTuple(ts, args, "et:gethostbyname", cstr("idna"), &name) {
		return NULL
	}
	if PySys_Audit(ts, "socket.gethostbyname", args) < 0 {
		goto finally
	}
	{
		state := get_module_state(self)
		var addrbuf unix.RawSockaddrInet4
		rc := setipaddr(ts, state, name, (*sock_addr_t)(unsafe.Pointer(&addrbuf)),
			int(unsafe.Sizeof(addrbuf)), unix.AF_INET)
		if rc < 0 {
			goto finally
		}
		ret = make_ipv4_addr(ts, &addrbuf)
	}
finally:
	return ret
}

// sock_decode_hostname decodes a host name of the netdb library (UTF-8
// outside Windows).
func sock_decode_hostname(ts *ThreadState, name string) Value {
	return PyUnicode_DecodeUTF8(ts, name, cstring{})
}

// gethost_common is the common part of gethostbyname_ex and
// gethostbyaddr.
func gethost_common(ts *ThreadState, state *socket_state, h hostent, herr int,
	addr *sock_addr_t, alen int, af int) Value {
	name_list := NULL
	addr_list := NULL

	if herr != 0 {
		return set_herror(ts, state, herr)
	}
	if h.h_addrtype != af {
		ts.errno = int(unix.EAFNOSUPPORT)
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}

	switch af {
	case unix.AF_INET:
		if alen < unix.SizeofSockaddrInet4 {
			return NULL
		}
	case unix.AF_INET6:
		if alen < unix.SizeofSockaddrInet6 {
			return NULL
		}
	}

	name_list = PyList_New(0).value()
	addr_list = PyList_New(0).value()

	for _, host_alias := range h.h_aliases {
		tmp := PyUnicode_DecodeUTF8(ts, host_alias, cstring{})
		if tmp.IsNULL() {
			return NULL
		}
		if PyList_Append(ts, name_list, tmp) != 0 {
			return NULL
		}
	}

	for _, host_address := range h.h_addr_list {
		var tmp Value
		switch af {
		case unix.AF_INET:
			var sin unix.RawSockaddrInet4
			sin.Family = sa_family_t(af)
			sockaddr_in_set_len(&sin)
			copy(sin.Addr[:], host_address)
			tmp = make_ipv4_addr(ts, &sin)
			if len(h.h_addr_list) != 0 && alen >= int(unsafe.Sizeof(sin)) {
				copy(addr.bytes()[:unsafe.Sizeof(sin)], unsafe.Slice((*byte)(unsafe.Pointer(&sin)), unsafe.Sizeof(sin)))
			}
		case unix.AF_INET6:
			var sin6 unix.RawSockaddrInet6
			sin6.Family = sa_family_t(af)
			sockaddr_in6_set_len(&sin6)
			copy(sin6.Addr[:], host_address)
			tmp = make_ipv6_addr(ts, &sin6)
			if len(h.h_addr_list) != 0 && alen >= int(unsafe.Sizeof(sin6)) {
				copy(addr.bytes()[:unsafe.Sizeof(sin6)], unsafe.Slice((*byte)(unsafe.Pointer(&sin6)), unsafe.Sizeof(sin6)))
			}
		default:
			PyErr_SetString(ts, PyExc_OSError,
				"unsupported address family")
			return NULL
		}

		if tmp.IsNULL() {
			return NULL
		}
		if PyList_Append(ts, addr_list, tmp) != 0 {
			return NULL
		}
	}

	name := sock_decode_hostname(ts, h.h_name)
	if name.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(name, name_list, addr_list)
}

func socket_gethostbyname_ex(ts *ThreadState, self Value, args *TupleObject) Value {
	var name string
	var h hostent
	var herr int
	var addr sock_addr_t
	ret := NULL

	if !PyArg_ParseTuple(ts, args, "et:gethostbyname_ex", cstr("idna"), &name) {
		return NULL
	}
	if PySys_Audit(ts, "socket.gethostbyname", args) < 0 {
		goto finally
	}
	{
		state := get_module_state(self)
		if setipaddr(ts, state, name, &addr, int(unsafe.Sizeof(addr)), unix.AF_INET) < 0 {
			goto finally
		}
		var ok bool
		if h, herr, ok = sock_gethost(ts, func(ts *ThreadState) (hostent, int) { return libc_gethostbyname(ts, name) }); !ok {
			goto finally
		}
		if sb := ts.interp.sandbox; sb != nil && herr == 0 {
			sb.Learn(name, sandbox_hostent_addrs(h))
		}
		ret = gethost_common(ts, state, h, herr, &addr, int(unsafe.Sizeof(addr)), sockaddr_family(&addr))
	}
finally:
	return ret
}

func socket_gethostbyaddr(ts *ThreadState, self Value, args *TupleObject) Value {
	var ip_num string
	var h hostent
	var herr int
	var addr sock_addr_t
	var ap []byte
	af := unix.AF_UNSPEC
	var state *socket_state
	ret := NULL

	if !PyArg_ParseTuple(ts, args, "et:gethostbyaddr", cstr("idna"), &ip_num) {
		return NULL
	}
	if PySys_Audit(ts, "socket.gethostbyaddr", args) < 0 {
		goto finally
	}
	state = get_module_state(self)
	if setipaddr(ts, state, ip_num, &addr, int(unsafe.Sizeof(addr)), af) < 0 {
		goto finally
	}
	af = sockaddr_family(&addr)
	switch af {
	case unix.AF_INET:
		ap = addr.in().Addr[:]
	case unix.AF_INET6:
		ap = addr.in6().Addr[:]
	default:
		PyErr_SetString(ts, PyExc_OSError, "unsupported address family")
		goto finally
	}
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: the lookup of the name reaches the network
		// (sandbox_net.go).
		if a, ok := netip.AddrFromSlice(ap); !ok || !sb.AllowsAddrLookup(a) {
			sb.noteAddr(a, 0)
			sandboxRaise(ts, errSandboxDenied, PyUnicode_FromString(ip_num))
			goto finally
		}
	}
	{
		var ok bool
		if h, herr, ok = sock_gethost(ts, func(ts *ThreadState) (hostent, int) { return libc_gethostbyaddr(ts, ap, af) }); !ok {
			goto finally
		}
		ret = gethost_common(ts, state, h, herr, &addr, int(unsafe.Sizeof(addr)), af)
	}
finally:
	return ret
}

/* The service and protocol databases. */

func socket_getservbyname(ts *ThreadState, self Value, args *TupleObject) Value {
	var name, protoArg string
	var proto cstring // NULL unless given, as C's proto
	if !PyArg_ParseTuple(ts, args, "s|s:getservbyname", &name, &protoArg) {
		return NULL
	}
	if PyTuple_GET_SIZE(args) > 1 {
		proto = cstr(protoArg)
	}
	if PySys_Audit(ts, "socket.getservbyname", name, proto) < 0 {
		return NULL
	}
	_save := PyEval_SaveThread(ts)
	sp := libc_getservbyname(ts, name, proto)
	PyEval_RestoreThread(_save)
	if sp == nil {
		PyErr_SetString(ts, PyExc_OSError, "service/proto not found")
		return NULL
	}
	return PyLong_FromLong(int64(ntohs(uint16(sp.s_port))))
}

func socket_getservbyport(ts *ThreadState, self Value, args *TupleObject) Value {
	var port int
	var protoArg string
	var proto cstring // NULL unless given, as C's proto
	if !PyArg_ParseTuple(ts, args, "i|s:getservbyport", &port, &protoArg) {
		return NULL
	}
	if PyTuple_GET_SIZE(args) > 1 {
		proto = cstr(protoArg)
	}
	if port < 0 || port > 0xffff {
		PyErr_SetString(ts, PyExc_OverflowError,
			"getservbyport: port must be 0-65535.")
		return NULL
	}
	if PySys_Audit(ts, "socket.getservbyport", port, proto) < 0 {
		return NULL
	}
	_save := PyEval_SaveThread(ts)
	sp := libc_getservbyport(ts, int(htons(uint16(int16(port)))), proto)
	PyEval_RestoreThread(_save)
	if sp == nil {
		PyErr_SetString(ts, PyExc_OSError, "port/proto not found")
		return NULL
	}
	return PyUnicode_DecodeUTF8(ts, sp.s_name, cstring{})
}

func socket_getprotobyname(ts *ThreadState, self Value, args *TupleObject) Value {
	var name string
	if !PyArg_ParseTuple(ts, args, "s:getprotobyname", &name) {
		return NULL
	}
	_save := PyEval_SaveThread(ts)
	sp := libc_getprotobyname(ts, name)
	PyEval_RestoreThread(_save)
	if sp == nil {
		PyErr_SetString(ts, PyExc_OSError, "protocol not found")
		return NULL
	}
	return PyLong_FromLong(int64(sp.p_proto))
}

/* close(), dup() and socketpair(). */

func socket_close(ts *ThreadState, self, fdobj Value) Value {
	fd := PyLong_AsSocket_t(ts, fdobj)
	if fd == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	_save := PyEval_SaveThread(ts)
	res := sandboxClose(ts, fd) // orochi: libc_close (sandbox_fds.go)
	PyEval_RestoreThread(_save)
	if res < 0 && !CHECK_ERRNO(ts, int(unix.ECONNRESET)) {
		return set_error(ts)
	}
	return Py_None
}

func socket_dup(ts *ThreadState, self, fdobj Value) Value {
	fd := PyLong_AsSocket_t(ts, fdobj)
	if fd == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if !sandboxFdHold(ts, fd) {
		// orochi: a descriptor of the code (sandbox_fds.go).
		return set_error(ts)
	}
	defer sandboxFdDone(ts, fd)
	newfd := _Py_dup(ts, fd)
	if newfd == INVALID_SOCKET {
		return NULL
	}
	sandboxFdAdd(ts, newfd) // orochi: the code's (sandbox_fds.go)
	newfdobj := PyLong_FromSocket_t(newfd)
	if newfdobj.IsNULL() {
		sandboxClose(ts, newfd)
	}
	return newfdobj
}

func socket_socketpair(ts *ThreadState, self Value, args *TupleObject) Value {
	var sv [2]int32
	family, type_, proto := unix.AF_UNIX, unix.SOCK_STREAM, 0
	res := NULL
	state := get_module_state(self)
	var atomic_flag_works *int32
	if HAVE_SOCK_CLOEXEC {
		atomic_flag_works = &sock_cloexec_works
	}
	var ret int
	var s0, s1 *PySocketSockObject

	if !PyArg_ParseTuple(ts, args, "|iii:socketpair", &family, &type_, &proto) {
		return NULL
	}
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: a pair is of AF_UNIX in a sandbox (sandbox_socket.go).
		err := errSandboxForbidden
		if family == unix.AF_UNIX {
			err = sandbox_socket_check(sb, family, type_, proto)
		}
		if err != nil {
			return sandboxRaise(ts, err, NULL)
		}
	}

	collected := false
	opened := [2]unownedFd{{ts, INVALID_SOCKET}, {ts, INVALID_SOCKET}}
	defer opened[0].close()
	defer opened[1].close()
again:
	_save := PyEval_SaveThread(ts)
	if HAVE_SOCK_CLOEXEC && atomic.LoadInt32(&sock_cloexec_works) != 0 {
		ret = libc_socketpair(ts, family, type_|SOCK_CLOEXEC, proto, &sv)
		if atomic.LoadInt32(&sock_cloexec_works) == -1 {
			if ret >= 0 {
				atomic.StoreInt32(&sock_cloexec_works, 1)
			} else if ts.errno == int(unix.EINVAL) {
				atomic.StoreInt32(&sock_cloexec_works, 0)
				ret = libc_socketpair(ts, family, type_, proto, &sv)
			}
		}
	} else {
		ret = libc_socketpair(ts, family, type_, proto, &sv)
	}
	if ret >= 0 {
		restore_or_close(_save, int(sv[0]), int(sv[1]))
	} else {
		PyEval_RestoreThread(_save)
	}

	if ret < 0 && !collected && collectDescriptors(ts) { // orochi: dropped_files.go
		collected = true
		goto again
	}
	if ret < 0 {
		return set_error(ts)
	}
	opened[0].fd, opened[1].fd = int(sv[0]), int(sv[1])
	// orochi: the code's, held until socketpair returns (sandbox_fds.go).
	sandboxFdAddHeld(ts, int(sv[0]))
	sandboxFdAddHeld(ts, int(sv[1]))
	defer sandboxFdDone(ts, int(sv[0]))
	defer sandboxFdDone(ts, int(sv[1]))

	if _Py_set_inheritable(ts, int(sv[0]), 0, atomic_flag_works) < 0 {
		goto finally
	}
	if _Py_set_inheritable(ts, int(sv[1]), 0, atomic_flag_works) < 0 {
		goto finally
	}

	s0 = new_sockobject(ts, state, int(sv[0]), family, type_, proto, &opened[0])
	if s0 == nil {
		goto finally
	}
	s1 = new_sockobject(ts, state, int(sv[1]), family, type_, proto, &opened[1])
	if s1 == nil {
		goto finally
	}
	res = PyTuple_Pack(valueOf(s0), valueOf(s1))

finally:
	opened[0].taken()
	opened[1].taken()
	if res.IsNULL() {
		if s0 == nil {
			sandboxClose(ts, int(sv[0])) // orochi: libc_close
		}
		if s1 == nil {
			sandboxClose(ts, int(sv[1])) // orochi: libc_close
		}
	}
	return res
}

/* The byte-order and address-conversion functions. */

func _socket_ntohs(ts *ThreadState, module, arg Value) Value {
	var x uint16
	if _PyLong_UInt16_Converter(ts, arg, &x) == 0 {
		return NULL
	}
	return PyLong_FromUnsignedLong(uint64(ntohs(x)))
}

func _socket_ntohl(ts *ThreadState, module, arg Value) Value {
	var x uint32
	if _PyLong_UInt32_Converter(ts, arg, &x) == 0 {
		return NULL
	}
	return PyLong_FromUnsignedLong(uint64(ntohl(x)))
}

func _socket_htons(ts *ThreadState, module, arg Value) Value {
	var x uint16
	if _PyLong_UInt16_Converter(ts, arg, &x) == 0 {
		return NULL
	}
	return PyLong_FromUnsignedLong(uint64(htons(x)))
}

func _socket_htonl(ts *ThreadState, module, arg Value) Value {
	var x uint32
	if _PyLong_UInt32_Converter(ts, arg, &x) == 0 {
		return NULL
	}
	return PyLong_FromUnsignedLong(uint64(htonl(x)))
}

func _socket_inet_aton(ts *ThreadState, module, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "inet_aton", "argument", "str", arg)
		return NULL
	}
	ip_addr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
	if !ok {
		return NULL
	}
	if containsNUL(ip_addr) {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	var buf [4]byte
	if libc_inet_aton(ip_addr, &buf) != 0 {
		return PyBytes_FromStringAndSize(string(buf[:]))
	}
	PyErr_SetString(ts, PyExc_OSError,
		"illegal IP address string passed to inet_aton")
	return NULL
}

func _socket_inet_ntoa(ts *ThreadState, module, arg Value) Value {
	var packed_ip Py_buffer
	if PyObject_GetBuffer(ts, arg, &packed_ip, PyBUF_SIMPLE) != 0 {
		return NULL
	}
	if packed_ip.Len != 4 {
		PyErr_SetString(ts, PyExc_OSError,
			"packed IP wrong length for inet_ntoa")
		PyBuffer_Release(ts, &packed_ip)
		return NULL
	}
	var packed_addr [4]byte
	copy(packed_addr[:], packed_ip.Buf[:4])
	PyBuffer_Release(ts, &packed_ip)
	return PyUnicode_FromString(libc_inet_ntoa(packed_addr))
}

func socket_inet_pton(ts *ThreadState, self Value, args *TupleObject) Value {
	var af int
	var ip string
	if !PyArg_ParseTuple(ts, args, "is:inet_pton", &af, &ip) {
		return NULL
	}
	var packed [16]byte
	retval := libc_inet_pton(ts, af, ip, packed[:])
	if retval < 0 {
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	} else if retval == 0 {
		PyErr_SetString(ts, PyExc_OSError,
			"illegal IP address string passed to inet_pton")
		return NULL
	} else if af == unix.AF_INET {
		return PyBytes_FromStringAndSize(string(packed[:4]))
	} else if af == unix.AF_INET6 {
		return PyBytes_FromStringAndSize(string(packed[:16]))
	} else {
		PyErr_SetString(ts, PyExc_OSError, "unknown address family")
		return NULL
	}
}

func socket_inet_ntop(ts *ThreadState, self Value, args *TupleObject) Value {
	var af int
	var packed_ip Py_buffer
	if !PyArg_ParseTuple(ts, args, "iy*:inet_ntop", &af, &packed_ip) {
		return NULL
	}
	if af == unix.AF_INET {
		if packed_ip.Len != 4 {
			PyErr_SetString(ts, PyExc_ValueError,
				"invalid length of packed IP address string")
			PyBuffer_Release(ts, &packed_ip)
			return NULL
		}
	} else if af == unix.AF_INET6 {
		if packed_ip.Len != 16 {
			PyErr_SetString(ts, PyExc_ValueError,
				"invalid length of packed IP address string")
			PyBuffer_Release(ts, &packed_ip)
			return NULL
		}
	} else {
		PyErr_Format(ts, PyExc_ValueError,
			"unknown address family %d", af)
		PyBuffer_Release(ts, &packed_ip)
		return NULL
	}
	retval, ok := libc_inet_ntop(ts, af, packed_ip.Buf[:packed_ip.Len], INET6_ADDRSTRLEN)
	if !ok {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		PyBuffer_Release(ts, &packed_ip)
		return NULL
	}
	PyBuffer_Release(ts, &packed_ip)
	return PyUnicode_FromString(retval)
}

/* getaddrinfo() and getnameinfo(). */

func socket_getaddrinfo(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	kwnames := []string{"host", "port", "family", "type", "proto", "flags"}
	var hints addrinfo
	var res0 []addrinfo
	var hobj, pobj Value
	var pstr Value
	var hptr, pptr cstring
	family, socktype, protocol, flags := unix.AF_UNSPEC, 0, 0, 0
	var error int
	all := NULL
	var idna Value

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "OO|iiii:getaddrinfo",
		kwnames, &hobj, &pobj, &family, &socktype, &protocol, &flags) {
		return NULL
	}
	if Is(hobj, Py_None) {
		hptr = cstring{}
	} else if PyUnicode_Check(hobj) {
		idna = PyUnicode_AsEncodedString(ts, hobj, cstr("idna"), cstring{})
		if idna.IsNULL() {
			return NULL
		}
		hptr = cstr(PyBytes_AS_STRING(idna))
	} else if PyBytes_Check(hobj) {
		hptr = cstr(PyBytes_AS_STRING(hobj))
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"getaddrinfo() argument 1 must be string or None")
		return NULL
	}
	if !hptr.isNULL() && strings.IndexByte(hptr.s, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"getaddrinfo() host must not contain null characters")
		goto err
	}
	if PyIndex_Check(pobj) {
		pstr = PyNumber_Index(ts, pobj)
		if pstr.IsNULL() {
			goto err
		}
		pstr = PyObject_Str(ts, pstr)
		if pstr.IsNULL() {
			goto err
		}
		s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(pstr))
		if !ok {
			goto err
		}
		pptr = cstr(s)
	} else if PyUnicode_Check(pobj) {
		s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(pobj))
		if !ok {
			goto err
		}
		pptr = cstr(s)
	} else if PyBytes_Check(pobj) {
		pptr = cstr(PyBytes_AS_STRING(pobj))
	} else if Is(pobj, Py_None) {
		pptr = cstring{}
	} else {
		PyErr_SetString(ts, PyExc_OSError, "Int or String expected")
		goto err
	}
	if !pptr.isNULL() && strings.IndexByte(pptr.s, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"getaddrinfo() port must not contain null characters")
		goto err
	}
	if runtime.GOOS == "darwin" && flags&AI_NUMERICSERV != 0 &&
		(pptr.isNULL() || pptr.s == "0") {
		/* On OSX up to at least OSX 10.8 getaddrinfo crashes
		 * if AI_NUMERICSERV is set and the servname is NULL or "0".
		 * This workaround avoids a segfault in libsystem.
		 */
		pptr = cstr("00")
	}

	if PySys_Audit(ts, "socket.getaddrinfo",
		hobj, pobj, family, socktype, protocol) < 0 {
		goto err
	}
	if sb := ts.interp.sandbox; sb != nil && !hptr.isNULL() && flags&AI_NUMERICHOST == 0 && !sb.AllowsName(hptr.s) {
		// orochi: the resolution reaches the network (sandbox_net.go).
		sb.note(SandboxRefusedNet, sandboxNoteName(hptr.s, pptr.s))
		sandboxRaise(ts, errSandboxDenied, PyUnicode_FromString(hptr.s))
		goto err
	}

	hints.ai_family = family
	hints.ai_socktype = socktype
	hints.ai_protocol = protocol
	hints.ai_flags = flags
	{
		var ok bool
		if res0, error, ok = sock_getaddrinfo(ts, hptr, pptr, hints); !ok {
			goto err
		}
	}
	if error != 0 {
		res0 = nil
		state := get_module_state(self)
		set_gaierror(ts, state, error)
		goto err
	}
	if sb := ts.interp.sandbox; sb != nil && !hptr.isNULL() {
		sb.Learn(hptr.s, sandbox_addrinfo_addrs(res0))
	}

	all = PyList_New(0).value()
	for _, res := range res0 {
		addr := makesockaddr(ts, -1, res.ai_addr, int(res.ai_addrlen), protocol)
		if addr.IsNULL() {
			goto err
		}
		canon := sock_decode_hostname(ts, res.ai_canonname.s) // "" for NULL
		if canon.IsNULL() {
			goto err
		}
		single := PyTuple_Pack(PyLong_FromLong(int64(res.ai_family)),
			PyLong_FromLong(int64(res.ai_socktype)),
			PyLong_FromLong(int64(res.ai_protocol)),
			canon,
			addr)
		if single.IsNULL() {
			goto err
		}
		if PyList_Append(ts, all, single) != 0 {
			goto err
		}
	}
	return all

err:
	return NULL
}

func socket_getnameinfo(ts *ThreadState, self Value, args *TupleObject) Value {
	var sa Value
	flags, flowinfo, scope_id := 0, uint32(0), uint32(0)
	var hostp string
	var port int
	var res []addrinfo
	var error int

	if !PyArg_ParseTuple(ts, args, "Oi:getnameinfo", &sa, &flags) {
		return NULL
	}
	if !PyTuple_Check(sa) {
		PyErr_SetString(ts, PyExc_TypeError,
			"getnameinfo() argument 1 must be a tuple")
		return NULL
	}
	if !PyArg_ParseTuple(ts, asTuple(sa), "si|II;getnameinfo(): illegal sockaddr argument",
		&hostp, &port, &flowinfo, &scope_id) {
		return NULL
	}
	if flowinfo > 0xfffff {
		PyErr_SetString(ts, PyExc_OverflowError,
			"getnameinfo(): flowinfo must be 0-1048575.")
		return NULL
	}

	if PySys_Audit(ts, "socket.getnameinfo", sa) < 0 {
		return NULL
	}

	pbuf := strconv.Itoa(port)
	hints := addrinfo{ai_family: unix.AF_UNSPEC, ai_socktype: unix.SOCK_DGRAM, ai_flags: AI_NUMERICHOST}
	{
		var ok bool
		if res, error, ok = sock_getaddrinfo(ts, cstr(hostp), cstr(pbuf), hints); !ok {
			goto fail
		}
	}
	if error != 0 {
		state := get_module_state(self)
		set_gaierror(ts, state, error)
		goto fail
	}
	if len(res) != 1 {
		// res->ai_next: service lookup can give the address once for each
		// socket type; the numeric host and the datagram hint give one on
		// darwin. Treat the first as the address when a platform's resolver
		// returns repetitions of it, and report C's error for different ones.
		only := true
		for _, r := range res[1:] {
			if r.ai_family != res[0].ai_family || r.ai_addr == nil || res[0].ai_addr == nil ||
				string(r.ai_addr.bytes()[:r.ai_addrlen]) != string(res[0].ai_addr.bytes()[:res[0].ai_addrlen]) {
				only = false
			}
		}
		if !only {
			PyErr_SetString(ts, PyExc_OSError,
				"sockaddr resolved to multiple addresses")
			goto fail
		}
	}
	switch res[0].ai_family {
	case unix.AF_INET:
		if PyTuple_GET_SIZE(asTuple(sa)) != 2 {
			PyErr_SetString(ts, PyExc_OSError,
				"IPv4 sockaddr must be 2 tuple")
			goto fail
		}
	case unix.AF_INET6:
		sin6 := res[0].ai_addr.in6()
		sin6.Flowinfo = htonl(flowinfo)
		sin6.Scope_id = scope_id
	}
	if sb := ts.interp.sandbox; sb != nil && flags&NI_NUMERICHOST == 0 {
		// orochi: the lookup of the name reaches the network
		// (sandbox_net.go).
		if a, ok := sandbox_sockaddr_ip(res[0].ai_addr); !ok || !sb.AllowsAddrLookup(a) {
			sb.noteAddr(a, 0)
			sandboxRaise(ts, errSandboxDenied, sa)
			goto fail
		}
	}
	{
		type result struct {
			host, serv string
			error      int
		}
		addr, addrlen := res[0].ai_addr, res[0].ai_addrlen
		r, ok := sock_lookup(ts, nil, func(ts *ThreadState) result {
			host, serv, error := libc_getnameinfo(ts, addr, addrlen, NI_MAXHOST, NI_MAXSERV, flags)
			return result{host, serv, error}
		})
		if !ok {
			goto fail
		}
		host, serv, err := r.host, r.serv, r.error
		if err != 0 {
			state := get_module_state(self)
			set_gaierror(ts, state, err)
			goto fail
		}
		name := sock_decode_hostname(ts, host)
		if name.IsNULL() {
			goto fail
		}
		service := PyUnicode_DecodeUTF8(ts, serv, cstring{})
		if service.IsNULL() {
			goto fail
		}
		return PyTuple_Pack(name, service)
	}

fail:
	return NULL
}

/* The default timeout. */

func socket_getdefaulttimeout(ts *ThreadState, self Value) Value {
	state := get_module_state(self)
	timeout := state.defaulttimeout.Load()
	if timeout < 0 {
		return Py_None
	}
	return PyFloat_FromDouble(PyTime_AsSecondsDouble(timeout))
}

func socket_setdefaulttimeout(ts *ThreadState, self, arg Value) Value {
	var timeout PyTime_t
	if socket_parse_timeout(ts, &timeout, arg) < 0 {
		return NULL
	}
	state := get_module_state(self)
	state.defaulttimeout.Store(timeout)
	return Py_None
}

/* Network interface names. */

func socket_if_nameindex(ts *ThreadState, self Value) Value {
	list := PyList_New(0).value()
	ni := libc_if_nameindex(ts)
	if ni == nil {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	for _, nii := range ni {
		if nii.if_index == 0 {
			break
		}
		name := unicode_fsdecode(ts, nii.if_name)
		if name.IsNULL() {
			return NULL
		}
		ni_tuple := PyTuple_Pack(PyLong_FromUnsignedLong(uint64(nii.if_index)), name)
		if ni_tuple.IsNULL() || PyList_Append(ts, list, ni_tuple) == -1 {
			return NULL
		}
	}
	return list
}

func _socket_if_nametoindex(ts *ThreadState, module, arg Value) Value {
	var oname Value
	if PyUnicode_FSConverter(ts, arg, &oname) == 0 {
		return NULL
	}
	ts.errno = int(unix.ENODEV) // in case 'if_nametoindex' does not set errno
	index := libc_if_nametoindex(ts, PyBytes_AS_STRING(oname))
	if index == 0 {
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	return PyLong_FromUnsignedLong(uint64(index))
}

func _socket_if_indextoname(ts *ThreadState, module, arg Value) Value {
	var index NET_IFINDEX
	if _PyLong_NetIfindex_Converter(ts, arg, &index) == 0 {
		return NULL
	}
	ts.errno = int(unix.ENXIO) // in case 'if_indextoname' does not set errno
	name, ok := libc_if_indextoname(ts, index)
	if !ok {
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	return PyUnicode_DecodeFSDefault(ts, name)
}

/* CMSG_LEN() and CMSG_SPACE(). */

func socket_CMSG_LEN(ts *ThreadState, self Value, args *TupleObject) Value {
	var length int
	var result uint64
	if !PyArg_ParseTuple(ts, args, "n:CMSG_LEN", &length) {
		return NULL
	}
	if length < 0 || !get_CMSG_LEN(uint64(length), &result) {
		PyErr_Format(ts, PyExc_OverflowError, "CMSG_LEN() argument out of range")
		return NULL
	}
	return PyLong_FromSize_t(uint(result))
}

func socket_CMSG_SPACE(ts *ThreadState, self Value, args *TupleObject) Value {
	var length int
	var result uint64
	if !PyArg_ParseTuple(ts, args, "n:CMSG_SPACE", &length) {
		return NULL
	}
	if length < 0 || !get_CMSG_SPACE(uint64(length), &result) {
		PyErr_SetString(ts, PyExc_OverflowError,
			"CMSG_SPACE() argument out of range")
		return NULL
	}
	return PyLong_FromSize_t(uint(result))
}

/* The C API capsule. */

func sock_capi_traverse(ts *ThreadState, capsule Value, visit visitproc, arg any) int {
	capi := PyCapsule_GetPointer(ts, capsule, cstr(PySocket_CAPSULE_NAME)).(*PySocketModule_APIObject)
	return visit(ts, typeValue(capi.Sock_Type), arg)
}

func sock_capi_clear(ts *ThreadState, capsule Value) int {
	capi := PyCapsule_GetPointer(ts, capsule, cstr(PySocket_CAPSULE_NAME)).(*PySocketModule_APIObject)
	capi.Sock_Type = nil
	return 0
}

func sock_capi_destroy(ts *ThreadState, capsule Value) {
	// Objects are freed by Go's collector (see the top of the file).
}

func sock_get_api(ts *ThreadState, state *socket_state) *PySocketModule_APIObject {
	return &PySocketModule_APIObject{
		Sock_Type:     state.sock_type,
		error:         typeValue(PyExc_OSError),
		timeout_error: typeValue(PyExc_TimeoutError),
	}
}

/* Module initialization. */

const socket_module_doc = "Implementation module for socket operations.\n\nSee the socket module for documentation."

func socket_exec(ts *ThreadState, m Value) int {
	state := socket_get_state(ts)
	if state == nil {
		return -1
	}
	PyModule_SetState(m, state)
	state.defaulttimeout.Store(_PYTIME_FROMSECONDS(-1))

	if PyModule_AddObjectRef(ts, m, "herror", state.socket_herror) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, m, "gaierror", state.socket_gaierror) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, m, "error", typeValue(PyExc_OSError)) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, m, "timeout", typeValue(PyExc_TimeoutError)) < 0 {
		return -1
	}

	state.sock_type = &sock_type
	if PyModule_AddObjectRef(ts, m, "SocketType", typeValue(state.sock_type)) < 0 {
		return -1
	}
	if PyModule_AddType(ts, m, state.sock_type) < 0 {
		return -1
	}

	has_ipv6 := Py_False
	if ENABLE_IPV6 {
		has_ipv6 = Py_True
	}
	if PyModule_AddObjectRef(ts, m, "has_ipv6", has_ipv6) < 0 {
		return -1
	}

	capi := sock_get_api(ts, state)
	capsule := PyCapsule_New(ts, capi, cstr(PySocket_CAPSULE_NAME), sock_capi_destroy)
	if capsule.IsNULL() {
		return -1
	}
	if _PyCapsule_SetTraverse(ts, capsule, sock_capi_traverse, sock_capi_clear) < 0 {
		return -1
	}
	if PyModule_Add(ts, m, PySocket_CAPI_NAME, capsule) < 0 {
		return -1
	}

	for _, c := range socket_constants {
		if PyModule_AddIntConstant(ts, m, c.name, c.value) < 0 {
			return -1
		}
	}
	return 0
}

var socket_methods = []PyMethodDef{
	{MlName: "gethostbyname", MlMeth: methVarargs(socket_gethostbyname), MlFlags: METH_VARARGS, MlDoc: gethostbyname_doc},
	{MlName: "gethostbyname_ex", MlMeth: methVarargs(socket_gethostbyname_ex), MlFlags: METH_VARARGS, MlDoc: ghbn_ex_doc},
	{MlName: "gethostbyaddr", MlMeth: methVarargs(socket_gethostbyaddr), MlFlags: METH_VARARGS, MlDoc: gethostbyaddr_doc},
	{MlName: "gethostname", MlMeth: methNoargs(socket_gethostname), MlFlags: METH_NOARGS, MlDoc: gethostname_doc},
	{MlName: "sethostname", MlMeth: methVarargs(socket_sethostname), MlFlags: METH_VARARGS, MlDoc: sethostname_doc},
	{MlName: "getservbyname", MlMeth: methVarargs(socket_getservbyname), MlFlags: METH_VARARGS, MlDoc: getservbyname_doc},
	{MlName: "getservbyport", MlMeth: methVarargs(socket_getservbyport), MlFlags: METH_VARARGS, MlDoc: getservbyport_doc},
	{MlName: "getprotobyname", MlMeth: methVarargs(socket_getprotobyname), MlFlags: METH_VARARGS, MlDoc: getprotobyname_doc},
	{MlName: "close", MlMeth: methO(socket_close), MlFlags: METH_O, MlDoc: socket_close_doc},
	{MlName: "dup", MlMeth: methO(socket_dup), MlFlags: METH_O, MlDoc: dup_doc},
	{MlName: "socketpair", MlMeth: methVarargs(socket_socketpair), MlFlags: METH_VARARGS, MlDoc: socketpair_doc},
	{MlName: "ntohs", MlMeth: methO(_socket_ntohs), MlFlags: METH_O, MlDoc: _socket_ntohs__doc__},
	{MlName: "ntohl", MlMeth: methO(_socket_ntohl), MlFlags: METH_O, MlDoc: _socket_ntohl__doc__},
	{MlName: "htons", MlMeth: methO(_socket_htons), MlFlags: METH_O, MlDoc: _socket_htons__doc__},
	{MlName: "htonl", MlMeth: methO(_socket_htonl), MlFlags: METH_O, MlDoc: _socket_htonl__doc__},
	{MlName: "inet_aton", MlMeth: methO(_socket_inet_aton), MlFlags: METH_O, MlDoc: _socket_inet_aton__doc__},
	{MlName: "inet_ntoa", MlMeth: methO(_socket_inet_ntoa), MlFlags: METH_O, MlDoc: _socket_inet_ntoa__doc__},
	{MlName: "inet_pton", MlMeth: methVarargs(socket_inet_pton), MlFlags: METH_VARARGS, MlDoc: inet_pton_doc},
	{MlName: "inet_ntop", MlMeth: methVarargs(socket_inet_ntop), MlFlags: METH_VARARGS, MlDoc: inet_ntop_doc},
	{MlName: "getaddrinfo", MlMeth: methVarargsKw(socket_getaddrinfo), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: getaddrinfo_doc},
	{MlName: "getnameinfo", MlMeth: methVarargs(socket_getnameinfo), MlFlags: METH_VARARGS, MlDoc: getnameinfo_doc},
	{MlName: "getdefaulttimeout", MlMeth: methNoargs(socket_getdefaulttimeout), MlFlags: METH_NOARGS, MlDoc: getdefaulttimeout_doc},
	{MlName: "setdefaulttimeout", MlMeth: methO(socket_setdefaulttimeout), MlFlags: METH_O, MlDoc: setdefaulttimeout_doc},
	{MlName: "if_nameindex", MlMeth: methNoargs(socket_if_nameindex), MlFlags: METH_NOARGS, MlDoc: if_nameindex_doc},
	{MlName: "if_nametoindex", MlMeth: methO(_socket_if_nametoindex), MlFlags: METH_O, MlDoc: _socket_if_nametoindex__doc__},
	{MlName: "if_indextoname", MlMeth: methO(_socket_if_indextoname), MlFlags: METH_O, MlDoc: _socket_if_indextoname__doc__},
	{MlName: "CMSG_LEN", MlMeth: methVarargs(socket_CMSG_LEN), MlFlags: METH_VARARGS, MlDoc: CMSG_LEN_doc},
	{MlName: "CMSG_SPACE", MlMeth: methVarargs(socket_CMSG_SPACE), MlFlags: METH_VARARGS, MlDoc: CMSG_SPACE_doc},
}

// socketmodule is the definition of the _socket module.
var socketmodule = PyModuleDef{
	MName:    PySocket_MODULE_NAME,
	MDoc:     socket_module_doc,
	MMethods: socket_methods,
	MExec:    socket_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__socket makes the _socket module.
func PyInit__socket(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &socketmodule)
}

func init() {
	PyImport_AppendInittab(PySocket_MODULE_NAME, PyInit__socket)
}
