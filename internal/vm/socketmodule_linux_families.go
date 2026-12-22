//go:build linux

// The linux address families of socketmodule.go other than AF_UNIX,
// AF_INET and AF_INET6 (AF_NETLINK, AF_QIPCRTR, AF_VSOCK, AF_RDS,
// AF_PACKET, AF_TIPC, AF_CAN and AF_ALG), and socket.sendmsg_afalg. The
// structures are those of the kernel's uapi headers.

package vm

import (
	"encoding/binary"
	"unsafe"

	"golang.org/x/sys/unix"
)

// sockaddr_nl is <linux/netlink.h>'s struct sockaddr_nl.
type sockaddr_nl struct {
	nl_family uint16
	nl_pad    uint16
	nl_pid    uint32
	nl_groups uint32
}

// sockaddr_qrtr is <linux/qrtr.h>'s struct sockaddr_qrtr.
type sockaddr_qrtr struct {
	sq_family uint16
	sq_node   uint32
	sq_port   uint32
}

// sockaddr_vm is <linux/vm_sockets.h>'s struct sockaddr_vm.
type sockaddr_vm struct {
	svm_family    uint16
	svm_reserved1 uint16
	svm_port      uint32
	svm_cid       uint32
	svm_flags     uint8
	svm_zero      [3]uint8
}

// sockaddr_alg is <linux/if_alg.h>'s struct sockaddr_alg.
type sockaddr_alg struct {
	salg_family uint16
	salg_type   [14]uint8
	salg_feat   uint32
	salg_mask   uint32
	salg_name   [64]uint8
}

// sockaddr_ll is <linux/if_packet.h>'s struct sockaddr_ll.
type sockaddr_ll struct {
	sll_family   uint16
	sll_protocol uint16
	sll_ifindex  int32
	sll_hatype   uint16
	sll_pkttype  uint8
	sll_halen    uint8
	sll_addr     [8]uint8
}

// sockaddr_tipc is <linux/tipc.h>'s struct sockaddr_tipc. orochi: addr is
// the union as its words: the type, lower and upper of nameseq; the type
// and instance of name.name, and name.domain; the ref and node of id.
type sockaddr_tipc struct {
	family   uint16
	addrtype uint8
	scope    int8
	addr     [3]uint32
}

// sockaddr_can is <linux/can.h>'s struct sockaddr_can. orochi: can_addr,
// the union of tp (rx_id and tx_id) and j1939 (name, pgn and addr), is the
// larger j1939; tp() is the other.
type sockaddr_can struct {
	can_family  uint16
	can_ifindex int32
	j1939       struct {
		name uint64
		pgn  uint32
		addr uint8
	}
}

// sockaddr_can_tp is the member can_addr.tp of struct sockaddr_can.
type sockaddr_can_tp struct{ rx_id, tx_id uint32 }

func (a *sockaddr_can) tp() *sockaddr_can_tp {
	return (*sockaddr_can_tp)(unsafe.Pointer(&a.j1939))
}

// ifreq is <linux/if.h>'s struct ifreq with the member ifr_ifindex of its
// union.
type ifreq struct {
	ifr_name    [unix.IFNAMSIZ]byte
	ifr_ifindex int32
	_           [20]byte
}

func (a *sock_addr_t) ll() *sockaddr_ll     { return (*sockaddr_ll)(unsafe.Pointer(a)) }
func (a *sock_addr_t) tipc() *sockaddr_tipc { return (*sockaddr_tipc)(unsafe.Pointer(a)) }
func (a *sock_addr_t) can() *sockaddr_can   { return (*sockaddr_can)(unsafe.Pointer(a)) }
func (a *sock_addr_t) nl() *sockaddr_nl     { return (*sockaddr_nl)(unsafe.Pointer(a)) }
func (a *sock_addr_t) qrtr() *sockaddr_qrtr { return (*sockaddr_qrtr)(unsafe.Pointer(a)) }
func (a *sock_addr_t) vm() *sockaddr_vm     { return (*sockaddr_vm)(unsafe.Pointer(a)) }
func (a *sock_addr_t) alg() *sockaddr_alg   { return (*sockaddr_alg)(unsafe.Pointer(a)) }

// sock_ifname returns the name of the interface ifindex, or "" for the
// index 0 or an interface that does not exist (AF_PACKET and AF_CAN of
// makesockaddr).
func sock_ifname(ts *ThreadState, sockfd SOCKET_T, ifindex int32) string {
	if ifindex == 0 {
		return ""
	}
	ifr := ifreq{ifr_ifindex: ifindex}
	if ioctl_ptr(ts, sockfd, unix.SIOCGIFNAME, unsafe.Pointer(&ifr)) != 0 {
		return ""
	}
	return cstringAt(ifr.ifr_name[:])
}

func makesockaddr_platform(ts *ThreadState, sockfd SOCKET_T, addr *sock_addr_t, addrlen int, proto int) Value {
	switch sockaddr_family(addr) {
	case unix.AF_NETLINK:
		a := addr.nl()
		return PyTuple_Pack(PyLong_FromUnsignedLong(uint64(a.nl_pid)), PyLong_FromUnsignedLong(uint64(a.nl_groups)))
	case unix.AF_QIPCRTR:
		a := addr.qrtr()
		return PyTuple_Pack(PyLong_FromUnsignedLong(uint64(a.sq_node)), PyLong_FromUnsignedLong(uint64(a.sq_port)))
	case unix.AF_VSOCK:
		a := addr.vm()
		return PyTuple_Pack(PyLong_FromUnsignedLong(uint64(a.svm_cid)), PyLong_FromUnsignedLong(uint64(a.svm_port)))
	case unix.AF_RDS:
		// RDS sockets use sockaddr_in.
		a := addr.in()
		addrobj := make_ipv4_addr(ts, a)
		if addrobj.IsNULL() {
			return NULL
		}
		return PyTuple_Pack(addrobj, PyLong_FromLong(int64(ntohs(a.Port))))
	case unix.AF_PACKET:
		a := addr.ll()
		ifname := PyUnicode_DecodeUTF8(ts, sock_ifname(ts, sockfd, a.sll_ifindex), cstring{})
		if ifname.IsNULL() {
			return NULL
		}
		// orochi: at most the rest of the union, which C reads past.
		hwaddr := addr.bytes()[unsafe.Offsetof(a.sll_addr):]
		return PyTuple_Pack(ifname,
			PyLong_FromLong(int64(ntohs(a.sll_protocol))),
			PyLong_FromLong(int64(a.sll_pkttype)),
			PyLong_FromLong(int64(a.sll_hatype)),
			PyBytes_FromStringAndSize(string(hwaddr[:min(int(a.sll_halen), len(hwaddr))])))
	case unix.AF_TIPC:
		a := addr.tipc()
		var v1, v2, v3 uint32
		switch a.addrtype {
		case unix.TIPC_ADDR_NAMESEQ:
			v1, v2, v3 = a.addr[0], a.addr[1], a.addr[2]
		case unix.TIPC_ADDR_NAME:
			v1, v2, v3 = a.addr[0], a.addr[1], a.addr[1]
		case unix.TIPC_ADDR_ID:
			v1, v2, v3 = a.addr[1], a.addr[0], 0
		default:
			PyErr_SetString(ts, PyExc_ValueError, "Invalid address type")
			return NULL
		}
		return PyTuple_Pack(
			PyLong_FromUnsignedLong(uint64(a.addrtype)),
			PyLong_FromUnsignedLong(uint64(v1)),
			PyLong_FromUnsignedLong(uint64(v2)),
			PyLong_FromUnsignedLong(uint64(v3)),
			PyLong_FromUnsignedLong(uint64(uint32(a.scope))))
	case unix.AF_CAN:
		a := addr.can()
		ifname := unicode_fsdecode(ts, sock_ifname(ts, sockfd, a.can_ifindex))
		if ifname.IsNULL() {
			return NULL
		}
		switch proto {
		case unix.CAN_ISOTP:
			return PyTuple_Pack(ifname,
				PyLong_FromUnsignedLong(uint64(a.tp().rx_id)),
				PyLong_FromUnsignedLong(uint64(a.tp().tx_id)))
		case unix.CAN_J1939:
			return PyTuple_Pack(ifname,
				PyLong_FromUnsignedLong(a.j1939.name),
				PyLong_FromUnsignedLong(uint64(a.j1939.pgn)),
				PyLong_FromLong(int64(a.j1939.addr)))
		default:
			return PyTuple_Pack(ifname)
		}
	case unix.AF_ALG:
		a := addr.alg()
		type_ := PyUnicode_DecodeUTF8(ts, cstringAt(a.salg_type[:]), cstring{})
		if type_.IsNULL() {
			return NULL
		}
		name := PyUnicode_DecodeUTF8(ts, cstringAt(a.salg_name[:]), cstring{})
		if name.IsNULL() {
			return NULL
		}
		return PyTuple_Pack(type_, name,
			PyLong_FromUnsignedLong(uint64(a.salg_feat)),
			PyLong_FromUnsignedLong(uint64(a.salg_mask)))
	}
	return makesockaddr_default(addr)
}

func getsockaddrarg_platform(ts *ThreadState, s *PySocketSockObject, args Value,
	addrbuf *sock_addr_t, len_ret *int, caller string) int {
	switch s.sock_family {
	case unix.AF_NETLINK:
		var pid, groups uint32
		addr := addrbuf.nl()
		*addr = sockaddr_nl{}
		if !PyTuple_Check(args) {
			PyErr_Format(ts,
				PyExc_TypeError,
				"%s(): AF_NETLINK address must be tuple, not %.500s",
				caller, Py_TYPE(args).TpName)
			return 0
		}
		if !PyArg_ParseTuple(ts, asTuple(args),
			"II;AF_NETLINK address must be a pair "+
				"(pid, groups)",
			&pid, &groups) {
			return 0
		}
		addr.nl_family = unix.AF_NETLINK
		addr.nl_pid = pid
		addr.nl_groups = groups
		*len_ret = int(unsafe.Sizeof(*addr))
		return 1
	case unix.AF_QIPCRTR:
		var node, port uint32
		addr := addrbuf.qrtr()
		*addr = sockaddr_qrtr{}
		if !PyTuple_Check(args) {
			PyErr_Format(ts,
				PyExc_TypeError,
				"getsockaddrarg: "+
					"AF_QIPCRTR address must be tuple, not %.500s",
				Py_TYPE(args).TpName)
			return 0
		}
		if !PyArg_ParseTuple(ts, asTuple(args), "II:getsockaddrarg", &node, &port) {
			return 0
		}
		addr.sq_family = unix.AF_QIPCRTR
		addr.sq_node = node
		addr.sq_port = port
		*len_ret = int(unsafe.Sizeof(*addr))
		return 1
	case unix.AF_VSOCK:
		addr := addrbuf.vm()
		var port, cid uint32
		*addr = sockaddr_vm{}
		if !PyTuple_Check(args) {
			PyErr_Format(ts,
				PyExc_TypeError,
				"getsockaddrarg: "+
					"AF_VSOCK address must be tuple, not %.500s",
				Py_TYPE(args).TpName)
			return 0
		}
		if !PyArg_ParseTuple(ts, asTuple(args), "II:getsockaddrarg", &cid, &port) {
			return 0
		}
		addr.svm_family = sa_family_t(s.sock_family)
		addr.svm_port = port
		addr.svm_cid = cid
		*len_ret = int(unsafe.Sizeof(*addr))
		return 1
	case unix.AF_RDS:
		return getsockaddrarg_inet(ts, s, args, addrbuf, len_ret, caller)
	case unix.AF_PACKET:
		return getsockaddrarg_packet(ts, s, args, addrbuf, len_ret, caller)
	case unix.AF_TIPC:
		var atype, v1, v2, v3 uint32
		scope := uint32(unix.TIPC_CLUSTER_SCOPE)

		if !PyTuple_Check(args) {
			PyErr_Format(ts,
				PyExc_TypeError,
				"%s(): AF_TIPC address must be tuple, not %.500s",
				caller, Py_TYPE(args).TpName)
			return 0
		}

		if !PyArg_ParseTuple(ts, asTuple(args),
			"IIII|I;AF_TIPC address must be a tuple "+
				"(addr_type, v1, v2, v3[, scope])",
			&atype, &v1, &v2, &v3, &scope) {
			return 0
		}

		addr := addrbuf.tipc()
		*addr = sockaddr_tipc{}

		addr.family = unix.AF_TIPC
		addr.scope = int8(scope)
		addr.addrtype = uint8(atype)

		switch atype {
		case unix.TIPC_ADDR_NAMESEQ:
			addr.addr = [3]uint32{v1, v2, v3}
		case unix.TIPC_ADDR_NAME:
			addr.addr = [3]uint32{v1, v2, 0}
		case unix.TIPC_ADDR_ID:
			addr.addr = [3]uint32{v2, v1, 0}
		default:
			/* Shouldn't happen */
			PyErr_SetString(ts, PyExc_TypeError, "Invalid address type")
			return 0
		}

		*len_ret = int(unsafe.Sizeof(*addr))
		return 1
	case unix.AF_CAN:
		return getsockaddrarg_can(ts, s, args, addrbuf, len_ret, caller)
	case unix.AF_ALG:
		var type_, name string
		var feat, mask uint16
		sa := addrbuf.alg()

		*sa = sockaddr_alg{}
		sa.salg_family = unix.AF_ALG

		if !PyTuple_Check(args) {
			PyErr_Format(ts, PyExc_TypeError,
				"%s(): AF_ALG address must be tuple, not %.500s",
				caller, Py_TYPE(args).TpName)
			return 0
		}
		if !PyArg_ParseTuple(ts, asTuple(args),
			"ss|HH;AF_ALG address must be a tuple "+
				"(type, name[, feat[, mask]])",
			&type_, &name, &feat, &mask) {
			return 0
		}
		// orochi: H writes the low half of these unsigned ints in C.
		sa.salg_feat, sa.salg_mask = uint32(feat), uint32(mask)
		/* sockaddr_alg has fixed-sized char arrays for type, and name
		 * both must be NULL terminated.
		 */
		if len(type_) >= len(sa.salg_type) {
			PyErr_SetString(ts, PyExc_ValueError, "AF_ALG type too long.")
			return 0
		}
		copy(sa.salg_type[:], type_)
		if len(name) >= len(sa.salg_name) {
			PyErr_SetString(ts, PyExc_ValueError, "AF_ALG name too long.")
			return 0
		}
		copy(sa.salg_name[:], name)

		*len_ret = int(unsafe.Sizeof(*sa))
		return 1
	}
	return getsockaddrarg_default(ts, caller)
}

// getsockaddrarg_packet is the AF_PACKET branch of getsockaddrarg.
func getsockaddrarg_packet(ts *ThreadState, s *PySocketSockObject, args Value,
	addrbuf *sock_addr_t, len_ret *int, caller string) int {
	var ifr ifreq
	var interfaceName string
	var protoNumber int
	hatype := 0
	pkttype := unix.PACKET_HOST
	var haddr Py_buffer

	if !PyTuple_Check(args) {
		PyErr_Format(ts,
			PyExc_TypeError,
			"%s(): AF_PACKET address must be tuple, not %.500s",
			caller, Py_TYPE(args).TpName)
		return 0
	}
	/* XXX: improve the default error message according to the
	   documentation of AF_PACKET, which would be added as part
	   of bpo-25041. */
	if !PyArg_ParseTuple(ts, asTuple(args),
		"si|iiy*;AF_PACKET address must be a tuple of "+
			"two to five elements",
		&interfaceName, &protoNumber, &pkttype, &hatype,
		&haddr) {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			PyErr_Format(ts, PyExc_OverflowError,
				"%s(): address argument out of range", caller)
		}
		return 0
	}
	defer PyBuffer_Release(ts, &haddr)
	copy(ifr.ifr_name[:len(ifr.ifr_name)-1], interfaceName)
	if ioctl_ptr(ts, get_sock_fd(s), unix.SIOCGIFINDEX, unsafe.Pointer(&ifr)) < 0 {
		s.errorhandler(ts)
		return 0
	}
	if haddr.Len > 8 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Hardware address must be 8 bytes or less")
		return 0
	}
	if protoNumber < 0 || protoNumber > 0xffff {
		PyErr_Format(ts,
			PyExc_OverflowError,
			"%s(): proto must be 0-65535.", caller)
		return 0
	}
	addr := addrbuf.ll()
	*addr = sockaddr_ll{}
	addr.sll_family = unix.AF_PACKET
	addr.sll_protocol = htons(uint16(protoNumber))
	addr.sll_ifindex = ifr.ifr_ifindex
	addr.sll_pkttype = uint8(pkttype)
	addr.sll_hatype = uint16(hatype)
	addr.sll_halen = uint8(copy(addr.sll_addr[:], haddr.Buf[:haddr.Len]))
	*len_ret = int(unsafe.Sizeof(*addr))
	return 1
}

// getsockaddrarg_can is the AF_CAN branch of getsockaddrarg.
func getsockaddrarg_can(ts *ThreadState, s *PySocketSockObject, args Value,
	addrbuf *sock_addr_t, len_ret *int, caller string) int {
	var interfaceName Value
	addr := addrbuf.can()
	*addr = sockaddr_can{}

	switch s.sock_proto {
	case unix.CAN_RAW, unix.CAN_BCM:
		if !PyTuple_Check(args) {
			PyErr_Format(ts, PyExc_TypeError,
				"%s(): AF_CAN address must be tuple, not %.500s",
				caller, Py_TYPE(args).TpName)
			return 0
		}
		if !PyArg_ParseTuple(ts, asTuple(args),
			"O&;AF_CAN address must be a tuple "+
				"(interface, )",
			PyUnicode_FSConverter, &interfaceName) {
			return 0
		}
		if !can_ifindex(ts, s, interfaceName, &addr.can_ifindex) {
			return 0
		}

	case unix.CAN_ISOTP:
		var rx_id, tx_id uint64

		if !can_args_tuple(ts, args) ||
			!PyArg_ParseTuple(ts, asTuple(args), "O&kk", PyUnicode_FSConverter,
				&interfaceName,
				&rx_id,
				&tx_id) {
			return 0
		}
		if !can_ifindex(ts, s, interfaceName, &addr.can_ifindex) {
			return 0
		}
		addr.tp().rx_id = uint32(rx_id)
		addr.tp().tx_id = uint32(tx_id)

	case unix.CAN_J1939:
		var j1939_name uint64 /* at least 64 bits */
		var j1939_pgn uint32  /* at least 32 bits */
		var j1939_addr uint8

		if !can_args_tuple(ts, args) ||
			!PyArg_ParseTuple(ts, asTuple(args), "O&KIB", PyUnicode_FSConverter,
				&interfaceName,
				&j1939_name,
				&j1939_pgn,
				&j1939_addr) {
			return 0
		}
		if !can_ifindex(ts, s, interfaceName, &addr.can_ifindex) {
			return 0
		}
		addr.j1939.name = j1939_name
		addr.j1939.pgn = j1939_pgn
		addr.j1939.addr = j1939_addr

	default:
		PyErr_Format(ts, PyExc_OSError,
			"%s(): unsupported CAN protocol", caller)
		return 0
	}

	addr.can_family = unix.AF_CAN
	*len_ret = int(unsafe.Sizeof(*addr))
	return 1
}

// can_args_tuple is the check of PyArg_ParseTuple that its argument is a
// tuple, which AF_CAN leaves to it for two of its protocols (orochi:
// PyArg_ParseTuple takes a *TupleObject).
func can_args_tuple(ts *ThreadState, args Value) bool {
	if !PyTuple_Check(args) {
		PyErr_SetString(ts, PyExc_SystemError,
			"new style getargs format but argument is not a tuple")
		return false
	}
	return true
}

// can_ifindex sets *ifindex to the index of the interface interfaceName, a
// bytes object, or to 0 (any interface) for an empty name: the same lines
// in each protocol of AF_CAN in C.
func can_ifindex(ts *ThreadState, s *PySocketSockObject, interfaceName Value, ifindex *int32) bool {
	var ifr ifreq
	name := PyBytes_AS_STRING(interfaceName)

	if len(name) == 0 {
		ifr.ifr_ifindex = 0
	} else if len(name) < len(ifr.ifr_name) {
		copy(ifr.ifr_name[:], name)
		if ioctl_ptr(ts, get_sock_fd(s), unix.SIOCGIFINDEX, unsafe.Pointer(&ifr)) < 0 {
			s.errorhandler(ts)
			return false
		}
	} else {
		PyErr_SetString(ts, PyExc_OSError,
			"AF_CAN interface name too long")
		return false
	}
	*ifindex = ifr.ifr_ifindex
	return true
}

func getsockaddrlen_platform(ts *ThreadState, s *PySocketSockObject, len_ret *socklen_t) int {
	switch s.sock_family {
	case unix.AF_NETLINK:
		*len_ret = socklen_t(unsafe.Sizeof(sockaddr_nl{}))
		return 1
	case unix.AF_QIPCRTR:
		*len_ret = socklen_t(unsafe.Sizeof(sockaddr_qrtr{}))
		return 1
	case unix.AF_VSOCK:
		*len_ret = socklen_t(unsafe.Sizeof(sockaddr_vm{}))
		return 1
	case unix.AF_RDS:
		*len_ret = unix.SizeofSockaddrInet4
		return 1
	case unix.AF_PACKET:
		*len_ret = socklen_t(unsafe.Sizeof(sockaddr_ll{}))
		return 1
	case unix.AF_TIPC:
		*len_ret = socklen_t(unsafe.Sizeof(sockaddr_tipc{}))
		return 1
	case unix.AF_CAN:
		*len_ret = socklen_t(unsafe.Sizeof(sockaddr_can{}))
		return 1
	case unix.AF_ALG:
		*len_ret = socklen_t(unsafe.Sizeof(sockaddr_alg{}))
		return 1
	}
	return getsockaddrlen_default(ts)
}

var sock_sendmsg_afalg_keywords = []string{"msg", "op", "iv", "assoclen", "flags"}

func sock_sendmsg_afalg(ts *ThreadState, s Value, args *TupleObject, kwds *DictObject) Value {
	self := _PySocketSockObject_CAST(s)

	retval := NULL

	var i, ndatabufs int
	var databufs []Py_buffer
	data_arg := NULL

	var iv Py_buffer

	opobj := NULL
	op := -1

	assoclenobj := NULL
	assoclen := -1

	flags := 0

	var msg msghdr
	header := -1
	var ctx sock_sendmsg_ctx
	var controllen uint64
	var controlbuf []byte
	has_iv := false

	if self.sock_family != AF_ALG {
		PyErr_SetString(ts, PyExc_OSError,
			"algset is only supported for AF_ALG")
		return NULL
	}

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds,
		"|O$O!y*O!i:sendmsg_afalg", sock_sendmsg_afalg_keywords,
		&data_arg,
		&PyLong_Type, &opobj, &iv,
		&PyLong_Type, &assoclenobj, &flags) {
		return NULL
	}
	// orochi: C tests iv.buf, which is not NULL for an empty buffer.
	has_iv = !iv.Obj.IsNULL()

	/* op is a required, keyword-only argument >= 0 */
	if !opobj.IsNULL() {
		op = PyLong_AsInt(ts, opobj)
	}
	if op < 0 {
		/* override exception from PyLong_AsInt() */
		PyErr_SetString(ts, PyExc_TypeError,
			"Invalid or missing argument 'op'")
		goto finally
	}
	/* assoclen is optional but must be >= 0 */
	if !assoclenobj.IsNULL() {
		assoclen = PyLong_AsInt(ts, assoclenobj)
		if assoclen == -1 && PyErr_Occurred(ts) != nil {
			goto finally
		}
		if assoclen < 0 {
			PyErr_SetString(ts, PyExc_TypeError,
				"assoclen must be positive")
			goto finally
		}
	}

	controllen = CMSG_SPACE(4)
	if has_iv {
		controllen += CMSG_SPACE(sizeof_af_alg_iv + uint64(iv.Len))
	}
	if assoclen >= 0 {
		controllen += CMSG_SPACE(4)
	}

	controlbuf = make([]byte, controllen)

	msg.SetControllen(int(controllen))
	msg.control = controlbuf
	msg.Control = &controlbuf[0]

	/* Fill in an iovec for each message part, and save the Py_buffer
	   structs to release afterwards. */
	if !data_arg.IsNULL() {
		if sock_sendmsg_iovec(ts, self, data_arg, &msg, &databufs, &ndatabufs) == -1 {
			goto finally
		}
	}

	/* set operation to encrypt or decrypt */
	header = CMSG_FIRSTHDR(&msg)
	if header == -1 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"unexpected NULL result from CMSG_FIRSTHDR")
		goto finally
	}
	msg.cmsg(header).Level = unix.SOL_ALG
	msg.cmsg(header).Type = unix.ALG_SET_OP
	msg.cmsg(header).SetLen(int(CMSG_LEN(4)))
	binary.NativeEndian.PutUint32(msg.control[CMSG_DATA(header):], uint32(op))

	/* set initialization vector */
	if has_iv {
		header = CMSG_NXTHDR(&msg, header)
		if header == -1 {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"unexpected NULL result from CMSG_NXTHDR(iv)")
			goto finally
		}
		msg.cmsg(header).Level = unix.SOL_ALG
		msg.cmsg(header).Type = unix.ALG_SET_IV
		msg.cmsg(header).SetLen(int(CMSG_SPACE(sizeof_af_alg_iv + uint64(iv.Len))))
		// The struct af_alg_iv: ivlen and iv.
		alg_iv := msg.control[CMSG_DATA(header):]
		binary.NativeEndian.PutUint32(alg_iv, uint32(iv.Len))
		copy(alg_iv[sizeof_af_alg_iv:], iv.Buf[:iv.Len])
	}

	/* set length of associated data for AEAD */
	if assoclen >= 0 {
		header = CMSG_NXTHDR(&msg, header)
		if header == -1 {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"unexpected NULL result from CMSG_NXTHDR(assoc)")
			goto finally
		}
		msg.cmsg(header).Level = unix.SOL_ALG
		msg.cmsg(header).Type = unix.ALG_SET_AEAD_ASSOCLEN
		msg.cmsg(header).SetLen(int(CMSG_LEN(4)))
		binary.NativeEndian.PutUint32(msg.control[CMSG_DATA(header):], uint32(assoclen))
	}

	ctx.msg = &msg
	ctx.flags = flags
	if sock_call(ts, self, 1, sock_sendmsg_impl, &ctx) < 0 {
		goto finally
	}

	retval = PyLong_FromSsize_t(ctx.result)

finally:
	if has_iv {
		PyBuffer_Release(ts, &iv)
	}
	for i = 0; i < ndatabufs; i++ {
		PyBuffer_Release(ts, &databufs[i])
	}
	return retval
}

// sizeof_af_alg_iv is the size of <linux/if_alg.h>'s struct af_alg_iv, whose
// iv is a flexible array.
const sizeof_af_alg_iv = 4

const sendmsg_afalg_doc = "sendmsg_afalg([msg], *, op[, iv[, assoclen[, flags=MSG_MORE]]])\n\nSet operation mode, IV and length of associated data for an AF_ALG\noperation socket."

// sock_methods_platform is the platform's methods of the socket type.
var sock_methods_platform = []PyMethodDef{
	{
		MlName:  "sendmsg_afalg",
		MlMeth:  methVarargsKw(sock_sendmsg_afalg),
		MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc:   sendmsg_afalg_doc,
	},
}
