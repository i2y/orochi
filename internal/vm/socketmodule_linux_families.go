//go:build linux

// The linux address families of socketmodule.go other than AF_UNIX,
// AF_INET and AF_INET6. orochi: this first version handles the families
// whose sockaddr layouts are fixed kernel ABI structures (AF_NETLINK,
// AF_QIPCRTR, AF_VSOCK, AF_RDS and AF_ALG) and leaves the interface-name
// families (AF_PACKET, AF_TIPC and AF_CAN) to the same bad-family error as
// an unknown family; completing those is tracked in the module report.

package vm

import (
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

func (a *sock_addr_t) nl() *sockaddr_nl     { return (*sockaddr_nl)(unsafe.Pointer(a)) }
func (a *sock_addr_t) qrtr() *sockaddr_qrtr { return (*sockaddr_qrtr)(unsafe.Pointer(a)) }
func (a *sock_addr_t) vm() *sockaddr_vm     { return (*sockaddr_vm)(unsafe.Pointer(a)) }
func (a *sock_addr_t) alg() *sockaddr_alg   { return (*sockaddr_alg)(unsafe.Pointer(a)) }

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
	case unix.AF_ALG:
		a := addr.alg()
		return PyTuple_Pack(
			PyUnicode_FromString(cstringAt(a.salg_type[:])),
			PyUnicode_FromString(cstringAt(a.salg_name[:])),
			PyLong_FromUnsignedLong(uint64(a.salg_feat)),
			PyLong_FromUnsignedLong(uint64(a.salg_mask)))
	}
	return makesockaddr_default(addr)
}

func getsockaddrarg_platform(ts *ThreadState, s *PySocketSockObject, args Value,
	addrbuf *sock_addr_t, len_ret *int, caller string) int {
	switch s.sock_family {
	case unix.AF_NETLINK:
		addr := addrbuf.nl()
		*addr = sockaddr_nl{}
		addr.nl_family = unix.AF_NETLINK
		if PyArg_ParseTuple(ts, asTuple(args), "II;AF_NETLINK address must be a tuple (pid, groups)", &addr.nl_pid, &addr.nl_groups) {
			return 0
		}
		*len_ret = int(unsafe.Sizeof(*addr))
		return 1
	case unix.AF_QIPCRTR:
		addr := addrbuf.qrtr()
		*addr = sockaddr_qrtr{}
		addr.sq_family = unix.AF_QIPCRTR
		if PyArg_ParseTuple(ts, asTuple(args), "II;AF_QIPCRTR address must be a tuple (node, port)", &addr.sq_node, &addr.sq_port) {
			return 0
		}
		*len_ret = int(unsafe.Sizeof(*addr))
		return 1
	case unix.AF_VSOCK:
		addr := addrbuf.vm()
		*addr = sockaddr_vm{}
		addr.svm_family = unix.AF_VSOCK
		if PyArg_ParseTuple(ts, asTuple(args), "II;AF_VSOCK address must be a tuple (cid, port)", &addr.svm_cid, &addr.svm_port) {
			return 0
		}
		*len_ret = int(unsafe.Sizeof(*addr))
		return 1
	case unix.AF_RDS:
		return getsockaddrarg_inet(ts, s, args, addrbuf, len_ret, caller)
	case unix.AF_ALG:
		addr := addrbuf.alg()
		*addr = sockaddr_alg{}
		addr.salg_family = unix.AF_ALG
		var type_, name string
		if !PyTuple_Check(args) {
			PyErr_Format(ts, PyExc_TypeError, "%s(): AF_ALG address must be tuple, not %.500s", caller, Py_TYPE(args).TpName)
			return 0
		}
		if PyArg_ParseTuple(ts, asTuple(args), "ss|HH;AF_ALG address must be a tuple (type, name[, feat[, mask]])", &type_, &name, &addr.salg_feat, &addr.salg_mask) {
			return 0
		}
		if len(type_) >= len(addr.salg_type) {
			PyErr_SetString(ts, PyExc_ValueError, "AF_ALG type too long.")
			return 0
		}
		copy(addr.salg_type[:], type_)
		if len(name) >= len(addr.salg_name) {
			PyErr_SetString(ts, PyExc_ValueError, "AF_ALG name too long.")
			return 0
		}
		copy(addr.salg_name[:], name)
		*len_ret = int(unsafe.Sizeof(*addr))
		return 1
	}
	return getsockaddrarg_default(ts, caller)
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
	case unix.AF_ALG:
		*len_ret = socklen_t(unsafe.Sizeof(sockaddr_alg{}))
		return 1
	}
	return getsockaddrlen_default(ts)
}
