//go:build linux

package vm

import (
	"bytes"
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

// socketFamiliesPrelude defines show, which prints the result of a call or
// its exception. The families that need a privilege or a kernel module get
// their addresses with a socket object of that family over the descriptor
// of an AF_INET socket: its address is parsed, and the kernel refuses it.
const socketFamiliesPrelude = `
import _socket, os, socket, sys
from socket import *

def show(label, fn, *args, **kwds):
    try:
        r = fn(*args, **kwds)
    except Exception as e:
        print(label, type(e).__name__, getattr(e, 'errno', None), e)
    else:
        print(label, r)
    return None

udp = _socket.socket(AF_INET, SOCK_DGRAM)
def over(family, proto=0, type=SOCK_DGRAM):
    return _socket.socket(family, type, proto, fileno=os.dup(udp.fileno()))

class Index:
    def __index__(self): return 7
class BadIndex:
    def __index__(self): raise ZeroDivisionError('index')
`

// TestSocketLinuxFamilyArguments compares the arguments that each address
// family of Linux takes: types, numbers of items, ranges and messages, for
// the methods that take an address.
func TestSocketLinuxFamilyArguments(t *testing.T) {
	checkSameAsCPython(t, socketFamiliesPrelude+`
addresses = [None, 5, 'x', b'x', [1, 2], (), (1,), (1, 2), (1, 2, 3), ('a', 2), (1, 'a'), (1.5, 2), (None, None),
             (-1, 2), (2**32, 2), (2**70, 1), (1, -2**63), (Index(), 2), (BadIndex(), 2), (True, False)]
for name, proto in [('AF_NETLINK', 0), ('AF_QIPCRTR', 0), ('AF_VSOCK', 0), ('AF_TIPC', 0), ('AF_PACKET', 0), ('AF_ALG', 0),
                    ('AF_CAN', CAN_RAW), ('AF_CAN', CAN_BCM), ('AF_CAN', CAN_ISOTP), ('AF_CAN', CAN_J1939),
                    ('AF_CAN', 0), ('AF_CAN', 99), ('AF_X25', 0)]:
    s = over(globals()[name], proto)
    for a in addresses:
        show((name, proto, str(a).split(' object')[0]), s.bind, a)
    for a in (5, (1, 2, 3, 4, 5, 6)):
        show((name, proto, a), s.connect, a)
        show((name, proto, a), s.connect_ex, a)
        show((name, proto, a), s.sendto, b'x', a)
        show((name, proto, a), s.sendmsg, [b'x'], [], 0, a)
    s.close()

s = over(AF_PACKET)
for a in [('lo', 0), ('lo', -1), ('lo', 65535), ('lo', 65536), ('lo', 2**40), ('lo', 0, 2**31), ('lo', 0, 0, 2**31),
          ('lo', 0, 1, 2), ('lo', 0, 1, 2, b''), ('lo', 0, 1, 2, b'12345678'), ('lo', 0, 1, 2, b'123456789'),
          ('lo', 0, 1, 2, 'str'), ('lo', 0, 1, 2, bytearray(6)), ('lo', 0, 1, 2, memoryview(b'abcdef')[::2]),
          ('lo', 0, 1, 2, b'', 6), ('no-such-if', 0), ('no-such-if', 70000, 0, 0, b'123456789'), ('', 0),
          ('a\0b', 0), (b'lo', 0), ('x' * 40, 0), ('\udc80', 0), ('lo', 1.5), ('lo', '1'), ('lo', 0, None)]:
    show(('packet', str(a).split('<memory at')[0]), s.bind, a)
s.close()

s = over(AF_TIPC)
for a in [(1, 2, 3, 4), (1, 2, 3, 4, 5), (2, 1, 1, 0, -1), (3, 0, 0, 0), (0, 0, 0, 0), (4, 0, 0, 0), (257, 1, 2, 3),
          (1, 2, 3), (1, 2, 3, 4, 5, 6), ('1', 2, 3, 4), (1, 2, 3, 4, None), (2**32 + 2, 1, 1, 0)]:
    show(('tipc', a), s.bind, a)
s.close()

for proto in (CAN_RAW, CAN_BCM, CAN_ISOTP, CAN_J1939):
    s = over(AF_CAN, proto)
    rest = {CAN_ISOTP: (1, 2), CAN_J1939: (1, 2, 3)}.get(proto, ())
    for name in ('', b'', 'lo', b'lo', 'no-such-if', 'x' * 15, 'x' * 16, 'x' * 1000, '\udc80', 'a\0b', 5, None,
                 os.fsencode('lo'), '\u3042' * 5, '\u3042' * 6):
        show(('can', proto, name), s.bind, (name, *rest))
    s.close()
s = over(AF_CAN, CAN_ISOTP)
for a in [('', 1), ('', -1, 2**64 + 5), ('', None, 1), ('', 1, 2, 3), ('', 1.5, 2), ('', Index(), 3), ('', BadIndex(), 3)]:
    show(('isotp', len(a)), s.bind, a)
s.close()
s = over(AF_CAN, CAN_J1939)
for a in [('', 1, 2), ('', -1, 2**32 + 1, 256), ('', None, 1, 1), ('', 1, None, 1), ('', 1, 2, None), ('', 1, 2, 3, 4),
          ('', 1.5, 2, 3), ('', 1, 1.5, 3), ('', 1, 1, 3.5), ('', 1, 1, BadIndex())]:
    show(('j1939', len(a)), s.bind, a)
s.close()

s = over(AF_ALG)
for a in [('hash', 'sha256'), ('x' * 13, 'n'), ('x' * 14, 'n'), ('t', 'n' * 63), ('t', 'n' * 64), ('x' * 14, 'n' * 64),
          ('\u3042' * 5, 'n'), ('a\0', 'n'), ('\udc80', 'n'), (b'hash', 'n'), ('t', 'n', 1), ('t', 'n', 1, 2), ('t', 'n', -1, 2**40),
          ('t', 'n', 'x'), ('t', 'n', 1, 2, 3), ('t',)]:
    show(('alg', a), s.bind, a)
s.close()
`)
}

// TestSocketLinuxFamilyAddresses compares the addresses that the kernel
// takes and gives back, of the families that need no privilege.
func TestSocketLinuxFamilyAddresses(t *testing.T) {
	checkSameAsCPython(t, socketFamiliesPrelude+`
def opened(label, *args):
    try:
        return socket(*args)
    except OSError as e:
        print(label, 'not here', e.errno)

s = opened('netlink', AF_NETLINK, SOCK_RAW, NETLINK_ROUTE)
if s:
    print(s.getsockname())
    s.bind((0, 0))
    print(s.getsockname()[0] > 0, s.getsockname()[1], s.getsockname()[0] == os.getpid())
    show('again', s.bind, (os.getpid() + 100000, 0))
    # An RTM_GETLINK request for the interface 1, answered by the kernel.
    import struct
    request = struct.pack('=IHHIIBxHiII', 32, 18, 1, 7, 0, 0, 0, 1, 0, 0)
    print(s.sendto(request, (0, 0)))
    data, address = s.recvfrom(65536)
    print(struct.unpack_from('=HHI', data, 4)[0], struct.unpack_from('=I', data, 8), address)
    s.connect((0, 0))
    print(s.getpeername(), s.sendmsg([request], [], 0, (0, 0)))
    data, ancdata, flags, address = s.recvmsg(65536)
    print(ancdata, flags, address)
    s.close()
    s = socket(AF_NETLINK, SOCK_RAW, NETLINK_ROUTE)
    s.bind((4000000001, 1))
    print(s.getsockname())
    s.close()

for proto, type in ((CAN_RAW, SOCK_RAW), (CAN_BCM, SOCK_DGRAM)):
    s = opened('can', AF_CAN, type, proto)
    if s:
        show('name', s.getsockname)
        show('any', s.connect if proto == CAN_BCM else s.bind, ('',))
        show('name', s.getsockname)
        show('lo', s.bind, ('lo',))
        show('peer', s.getpeername)
        s.close()

s = opened('packet', AF_PACKET, SOCK_RAW, 0)
if s:
    print(s.getsockname())
    s.bind(('lo', 0x88b5))
    print(s.getsockname())
    s.bind(('lo', 0x88b6, PACKET_OUTGOING, 5, b'abcdef'))
    print(s.getsockname())
    s.close()

s = opened('tipc', AF_TIPC, SOCK_RDM)
if s:
    name = s.getsockname()
    print(len(name), name[0], name[3:], name[2] > 0)
    show('bind', s.bind, (TIPC_ADDR_NAMESEQ, 7000, 10, 20, TIPC_NODE_SCOPE))
    show('bind name', s.bind, (TIPC_ADDR_NAME, 7001, 10, 0))
    show('bind id', s.bind, (TIPC_ADDR_ID, 0, 0, 0))
    c = socket(AF_TIPC, SOCK_RDM)
    show('send', c.sendto, b'data', (TIPC_ADDR_NAME, 7000, 15, 0))
    s.settimeout(60)
    data, address = s.recvfrom(100)
    print(data, address[0], address[1:4] == c.getsockname()[1:4], address[4])
    show('back', s.sendto, b'back', address)
    c.settimeout(60)
    data, address = c.recvfrom(100)
    print(data, address[1:4] == s.getsockname()[1:4])
    c.close(); s.close()
    a, b = socket(AF_TIPC, SOCK_STREAM), socket(AF_TIPC, SOCK_STREAM)
    show('peer', a.getpeername)
    a.bind((TIPC_ADDR_NAMESEQ, 7002, 1, 1))
    a.listen()
    b.settimeout(60); a.settimeout(60)
    b.connect((TIPC_ADDR_NAME, 7002, 1, 0))
    c, address = a.accept()
    print(address[0], address[1:4] == b.getsockname()[1:4], b.getpeername()[1:4] == c.getsockname()[1:4])
    a.close(); b.close(); c.close()
`)
}

// TestSocketLinuxMakesockaddr checks the addresses that no test can get
// from the kernel without a privilege or a device: the structures are laid
// out as the kernel's uapi headers have them, and makesockaddr gives the
// tuples that C's makesockaddr gives for them.
func TestSocketLinuxMakesockaddr(t *testing.T) {
	ts := newInitializedThreadState(t)
	repr := func(proto int, b ...byte) string {
		var addr sock_addr_t
		copy(addr.bytes(), b)
		v := makesockaddr(ts, -1, &addr, len(b), proto)
		if v.IsNULL() {
			err := PyErr_GetRaisedException(ts)
			return Py_TYPE(err).TpName + ": " + PyUnicode_AsUTF8(asStr(PyObject_Str(ts, err)))
		}
		return PyUnicode_AsUTF8(asStr(PyObject_Repr(ts, v)))
	}
	for _, c := range []struct {
		proto int
		want  string
		addr  []byte
	}{
		// <linux/if_packet.h>: the protocol is in network byte order. An
		// address longer than sll_addr (InfiniBand) goes on after it.
		{0, `('', 2054, 4, 65534, b'\x01\x02\x03\x04\x05\x06')`,
			[]byte{17, 0, 8, 6, 0, 0, 0, 0, 0xfe, 0xff, 4, 6, 1, 2, 3, 4, 5, 6, 0, 0}},
		{0, `('', 0, 0, 0, b'ABCDEFGHIJ')`,
			[]byte{17, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 10, 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'I', 'J'}},
		// <linux/can.h>
		{unix.CAN_RAW, `('',)`, []byte{29, 0, 0, 0, 0, 0, 0, 0}},
		{unix.CAN_ISOTP, `('', 291, 2147483649)`,
			[]byte{29, 0, 0, 0, 0, 0, 0, 0, 0x23, 1, 0, 0, 1, 0, 0, 0x80, 0, 0, 0, 0, 0, 0, 0, 0}},
		{unix.CAN_J1939, `('', 9223372036854775809, 262143, 254)`,
			[]byte{29, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0x80, 0xff, 0xff, 3, 0, 254, 0, 0, 0}},
		// <linux/tipc.h>
		{0, `(1, 7, 8, 9, 3)`, []byte{30, 0, 1, 3, 7, 0, 0, 0, 8, 0, 0, 0, 9, 0, 0, 0}},
		{0, `(2, 7, 8, 8, 4294967295)`, []byte{30, 0, 2, 0xff, 7, 0, 0, 0, 8, 0, 0, 0, 9, 0, 0, 0}},
		{0, `(3, 8, 7, 0, 0)`, []byte{30, 0, 3, 0, 7, 0, 0, 0, 8, 0, 0, 0, 9, 0, 0, 0}},
		{0, `ValueError: Invalid address type`, []byte{30, 0, 4, 0, 7, 0, 0, 0, 8, 0, 0, 0, 9, 0, 0, 0}},
		// <linux/vm_sockets.h>, <linux/qrtr.h>
		{0, `(4294967295, 5)`, []byte{40, 0, 0, 0, 5, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0}},
		{0, `(5, 4294967294)`, []byte{42, 0, 0, 0, 5, 0, 0, 0, 0xfe, 0xff, 0xff, 0xff}},
	} {
		if got := repr(c.proto, c.addr...); got != c.want {
			t.Errorf("the address % x is %s, want %s", c.addr, got, c.want)
		}
	}
}

// TestSocketLinuxGetsockaddrarg checks the bytes that getsockaddrarg makes
// of the addresses of TestSocketLinuxMakesockaddr's families.
func TestSocketLinuxGetsockaddrarg(t *testing.T) {
	ts := newInitializedThreadState(t)
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skip(err)
	}
	index := byte(lo.Index)
	globals := PyModule_GetDict(ts, PyImport_AddModuleRef(ts, "__main__"))
	for _, c := range []struct {
		family, proto int
		args          string
		want          []byte
	}{
		{unix.AF_PACKET, 0, `('lo', 2054, 4, 65534, b'abcdef')`,
			[]byte{17, 0, 8, 6, index, 0, 0, 0, 0xfe, 0xff, 4, 6, 'a', 'b', 'c', 'd', 'e', 'f', 0, 0}},
		{unix.AF_PACKET, 0, `('lo', 3)`, []byte{17, 0, 0, 3, index, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}},
		{unix.AF_CAN, unix.CAN_RAW, `('lo',)`, append([]byte{29, 0, 0, 0, index}, make([]byte, 19)...)},
		{unix.AF_CAN, unix.CAN_ISOTP, `('', 291, -1)`,
			[]byte{29, 0, 0, 0, 0, 0, 0, 0, 0x23, 1, 0, 0, 0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0, 0, 0, 0, 0}},
		{unix.AF_CAN, unix.CAN_J1939, `('lo', 2**63 + 1, 262143, 254)`,
			[]byte{29, 0, 0, 0, index, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0x80, 0xff, 0xff, 3, 0, 254, 0, 0, 0}},
		{unix.AF_TIPC, 0, `(1, 7, 8, 9)`, []byte{30, 0, 1, 2, 7, 0, 0, 0, 8, 0, 0, 0, 9, 0, 0, 0}},
		{unix.AF_TIPC, 0, `(2, 7, 8, 9, 3)`, []byte{30, 0, 2, 3, 7, 0, 0, 0, 8, 0, 0, 0, 0, 0, 0, 0}},
		{unix.AF_TIPC, 0, `(3, 7, 8, 9, -1)`, []byte{30, 0, 3, 0xff, 8, 0, 0, 0, 7, 0, 0, 0, 0, 0, 0, 0}},
		{unix.AF_VSOCK, 0, `(-1, 5)`, []byte{40, 0, 0, 0, 5, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0}},
		{unix.AF_QIPCRTR, 0, `(5, 2**32 - 2)`, []byte{42, 0, 0, 0, 5, 0, 0, 0, 0xfe, 0xff, 0xff, 0xff}},
		{unix.AF_NETLINK, 0, `(5, 6)`, []byte{16, 0, 0, 0, 5, 0, 0, 0, 6, 0, 0, 0}},
		{unix.AF_ALG, 0, `('hash', 'md5', 1, 65538)`,
			append(append([]byte{38, 0, 'h', 'a', 's', 'h', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0}, "md5"...), make([]byte, 61)...)},
	} {
		s := &PySocketSockObject{sock_family: c.family, sock_proto: c.proto, errorhandler: set_error}
		set_sock_fd(s, fd)
		var addr sock_addr_t
		var n int
		args := PyRun_StringFlags(ts, []byte(c.args), Py_eval_input, globals, globals, nil)
		if args.IsNULL() || getsockaddrarg(ts, s, args, &addr, &n, "bind") == 0 {
			t.Errorf("family %d: %s: %s", c.family, c.args, formatExceptionForPanic(ts))
			PyErr_Clear(ts)
			continue
		}
		if got := addr.bytes()[:n]; !bytes.Equal(got, c.want) {
			t.Errorf("family %d: %s is\n% x, want\n% x", c.family, c.args, got, c.want)
		}
	}
}

// TestSocketSendmsgAfalg compares socket.sendmsg_afalg: its arguments, and
// the kernel's ciphers and hashes through it.
func TestSocketSendmsgAfalg(t *testing.T) {
	checkSameAsCPython(t, socketFamiliesPrelude+`
f = _socket.socket.sendmsg_afalg
print(f, f.__doc__, f.__text_signature__, list(vars(_socket.socket)).index('sendmsg_afalg') > 0)
show('family', udp.sendmsg_afalg)
show('family', udp.sendmsg_afalg, 1, 2, 3, x=4)
s = over(AF_ALG)
for args, kwds in [((), {}), (([],), {}), (([], 1), {}), (([], 1, 2, 3, 4, 5), {}), ((), {'x': 1}), ((), {'op': -1}),
                   ((), {'op': None}), ((), {'op': 1.0}), ((), {'op': 2**40}), ((), {'op': True, 'assoclen': -1}),
                   ((), {'op': 1, 'assoclen': 2**40}), ((), {'op': 1, 'assoclen': 'x'}), ((), {'op': 1, 'assoclen': None}),
                   ((), {'op': 1, 'iv': 'x'}), ((), {'op': 1, 'iv': None}), ((), {'op': 1, 'flags': 'x'}),
                   ((), {'op': 1, 'flags': 2**40}), ((5,), {'op': 1}), ((['x'],), {'op': 1}), ((None,), {'op': 1}),
                   ((b'ab',), {'op': 1}), (([b'x'],), {'msg': [], 'op': 1}), ((), {'msg': 5, 'op': 1})]:
    show((args, kwds), s.sendmsg_afalg, *args, **kwds)
s.close()

def alg(type, name):
    s = socket(AF_ALG, SOCK_SEQPACKET, 0)
    try:
        s.bind((type, name))
    except FileNotFoundError as e:
        print('no', name)
        s.close()
        return None
    return s
try:
    s = alg('hash', 'sha256')
except OSError as e:
    print('no AF_ALG', e.errno)
    sys.exit()
if s:
    show('name', s.getsockname)
    print(s.accept()[1])
    op, _ = s.accept()
    op.sendall(b'abc')
    print(op.recv(512).hex())
    show('hash', op.sendmsg_afalg, [b'ab', b'c'], op=ALG_OP_ENCRYPT, flags=MSG_MORE)
    op.close(); s.close()
s = alg('skcipher', 'cbc(aes)')
if s:
    key, iv, text = bytes(range(16)), bytes(range(16, 32)), b'Single block msg' * 3
    show('key', s.setsockopt, SOL_ALG, ALG_SET_KEY, key[:5])
    s.setsockopt(SOL_ALG, ALG_SET_KEY, key)
    op, _ = s.accept()
    print(op.sendmsg_afalg(op=ALG_OP_ENCRYPT, iv=iv, flags=MSG_MORE), op.sendall(text))
    secret = op.recv(len(text))
    print(secret.hex())
    print(op.sendmsg_afalg([secret[:16], bytearray(secret[16:])], op=ALG_OP_DECRYPT, iv=memoryview(iv)))
    print(op.recv(len(text)))
    show('iv', op.sendmsg_afalg, [text], op=ALG_OP_ENCRYPT, iv=b'short')
    show('iv', op.sendmsg_afalg, [text], op=ALG_OP_ENCRYPT, iv=b'')
    show('op', op.sendmsg_afalg, [text], op=5, iv=iv)
    op.close(); s.close()
s = alg('aead', 'gcm(aes)')
if s:
    key, iv, plain, assoc = bytes(range(16)), bytes(range(12)), b'plain text' * 3, b'associated'
    s.setsockopt(SOL_ALG, ALG_SET_KEY, key)
    s.setsockopt(SOL_ALG, ALG_SET_AEAD_AUTHSIZE, None, 16)
    op, _ = s.accept()
    print(op.sendmsg_afalg([assoc, plain], op=ALG_OP_ENCRYPT, iv=iv, assoclen=len(assoc)))
    out = op.recv(len(assoc) + len(plain) + 16)
    print(out[len(assoc):].hex())
    op.close()
    op, _ = s.accept()
    print(op.sendmsg_afalg([assoc + out[len(assoc):]], op=ALG_OP_DECRYPT, iv=iv, assoclen=len(assoc)))
    print(op.recv(len(assoc) + len(plain))[len(assoc):])
    op.close(); s.close()
`)
}
