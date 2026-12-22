package vm

import "testing"

func TestSocketBasicDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import socket
print('module', socket.AF_INET, socket.SOCK_STREAM, socket.SOL_SOCKET, socket.SO_REUSEADDR)
s = socket.socket()
print('sock', s.family, s.type, s.proto, s.fileno() >= 0, s.getblocking(), s.gettimeout())
s.close()
print('closed', s.fileno())
`)
}

func TestSocketPairDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import socket
a, b = socket.socketpair()
print('pair', a.family, a.type, a.proto, a.fileno() >= 0, b.fileno() >= 0)
a.send(b'abc')
print('recv', b.recv(3))
b.sendall(b'defgh')
print('recv2', a.recv(5))
print('names', a.getsockname(), b.getpeername())
a.close(); b.close()
try:
    a.recv(1)
except OSError as e:
    print('closederr', type(e).__name__, e.errno, str(e))
`)
}

func TestSocketTCPDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import socket
server = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
server.bind(('127.0.0.1', 0))
server.listen(5)
name = server.getsockname()
print('bound', name[0], type(name[1]).__name__, name[1] > 0)
client = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
client.connect(('127.0.0.1', name[1]))
conn, peer = server.accept()
print('accepted', conn.family, peer[0], peer[1] == client.getsockname()[1])
client.sendall(b'hello')
print('serverrecv', conn.recv(5))
conn.send(b'world!')
print('clientrecv', client.recv(6))
print('peername', client.getpeername()[0], client.getpeername()[1] == name[1])
for s in (conn, client, server):
    s.close()
`)
}

func TestSocketUDPDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import socket
server = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
server.bind(('127.0.0.1', 0))
client = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
client.bind(('127.0.0.1', 0))
sname = server.getsockname()
cname = client.getsockname()
client.sendto(b'udp-data', sname)
data, addr = server.recvfrom(100)
print('udp', data, addr[0], addr == cname)
server.sendto(b'back', addr)
print('back', client.recv(100))
buf = bytearray(20)
n, addr2 = client.recvfrom_into(buf) if False else (0, None)
client.close(); server.close()
try:
    server.recv(1)
except OSError as e:
    print('closederr', type(e).__name__, e.errno, str(e))
`)
}

func TestSocketUnixDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import os, socket, tempfile
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'sock')
    server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    server.bind(path)
    server.listen(1)
    print('unixbound', os.path.exists(path), server.getsockname() == path)
    client = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    client.connect(path)
    conn, peer = server.accept()
    print('unixpeer', peer)
    client.send(b'abc')
    print('unixrecv', conn.recv(3))
    conn.close(); client.close(); server.close()
`)
}

func TestSocketTimeoutAndNonblockingDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import socket
a, b = socket.socketpair()
b.setblocking(False)
try:
    b.recv(1)
except OSError as e:
    print('nonblocking', type(e).__name__, e.errno, str(e))
print('blockingflag', b.getblocking(), b.gettimeout())
b.settimeout(0.01)
print('timeoutvalue', b.gettimeout(), b.getblocking())
try:
    b.recv(1)
except OSError as e:
    print('timeout', type(e).__name__, getattr(e, 'errno', None), str(e))
b.settimeout(None)
a.send(b'x')
print('after', b.recv(1))
a.close(); b.close()
try:
    socket.socket().settimeout(-1)
except ValueError as e:
    print('badtimeout', str(e))
`)
}

func TestSocketMakefileDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import socket
a, b = socket.socketpair()
fa = a.makefile('rb')
fb = b.makefile('wb')
print('files', type(fa).__name__, type(fb).__name__, fa.fileno() >= 0, fb.fileno() >= 0)
fb.write(b'line one\nline two\n')
fb.flush()
print('readline', fa.readline())
fb.write(b'rest')
fb.flush()
print('read', fa.read(4))
print('detachvalid', fa.fileno() >= 0)
fa.close(); fb.close(); a.close(); b.close()
`)
}

func TestSocketAncillaryDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import os, socket
a, b = socket.socketpair()
fd = os.dup(1)
try:
    a.sendmsg([b'x'], [(socket.SOL_SOCKET, socket.SCM_RIGHTS, fd.to_bytes(4, 'little'))])
    msg, anc, flags, addr = b.recvmsg(1, socket.CMSG_SPACE(4))
    print('ancillary', msg, len(anc), anc[0][0], anc[0][1], len(anc[0][2]), flags, addr)
finally:
    os.close(fd)

r, w = os.pipe()
try:
    socket.send_fds(a, [b'F'], [r])
    data, fds, flags, addr = socket.recv_fds(b, 1, socket.CMSG_LEN(4))
    print('fdpassed', data, len(fds), flags, addr)
    os.write(w, b'pipe')
    print('pipedata', os.read(fds[0], 4))
    os.close(fds[0])
finally:
    os.close(r); os.close(w)
a.close(); b.close()
`)
}

func TestSocketConstantsAndConversionDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import socket
names = ['AF_INET', 'AF_INET6', 'AF_UNIX', 'AF_UNSPEC', 'SOCK_STREAM', 'SOCK_DGRAM',
         'SOL_SOCKET', 'SO_REUSEADDR', 'SO_TYPE', 'IPPROTO_TCP', 'IPPROTO_UDP',
         'SHUT_RD', 'SHUT_WR', 'SHUT_RDWR', 'AI_PASSIVE', 'AI_CANONNAME',
         'AI_NUMERICHOST', 'AI_NUMERICSERV', 'NI_NUMERICHOST', 'NI_NUMERICSERV',
         'NI_DGRAM', 'SOMAXCONN']
print('constants', [(n, getattr(socket, n)) for n in names])
print('byteorder', socket.htons(0x1234), socket.ntohs(0x1234), socket.htonl(0x12345678), socket.ntohl(0x12345678))
print('aton', socket.inet_aton('127.0.0.1'), socket.inet_aton('1.2.3.4'))
print('ntoa', socket.inet_ntoa(b'\x7f\x00\x00\x01'))
print('pton', socket.inet_pton(socket.AF_INET, '127.0.0.1'), socket.inet_pton(socket.AF_INET6, '::1'))
print('ntop', socket.inet_ntop(socket.AF_INET, b'\x7f\x00\x00\x01'), socket.inet_ntop(socket.AF_INET6, bytes(15) + b'\x01'))
print('cmsg', socket.CMSG_LEN(1), socket.CMSG_SPACE(1), socket.CMSG_LEN(4), socket.CMSG_SPACE(4))
print('interfaces', socket.if_indextoname(1), socket.if_nametoindex(socket.if_indextoname(1)))
print('ifindexlist', any(name == socket.if_indextoname(1) and index == 1 for index, name in socket.if_nameindex()))
`)
}

func TestSocketErrorMessagesDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import socket

def show(label, fn):
    try:
        fn()
    except Exception as e:
        print(label, type(e).__name__, getattr(e, 'errno', None), str(e))

show('atonbad', lambda: socket.inet_aton('not-an-address'))
show('ptonbad', lambda: socket.inet_pton(socket.AF_INET, '999.1.1.1'))
show('ptonfamily', lambda: socket.inet_pton(999, '1.1.1.1'))
show('ntoplen', lambda: socket.inet_ntop(socket.AF_INET, b'abc'))
show('badbindtype', lambda: socket.socket().bind(12))
show('badbindtuple', lambda: socket.socket().bind(('127.0.0.1',)))
show('badconnecthost', lambda: socket.socket().connect(('256.256.256.256', 80)))
show('badfamily', lambda: socket.socket(999999, socket.SOCK_STREAM))
show('servbad', lambda: socket.getservbyname('orochi-no-such-service', 'tcp'))
show('protobad', lambda: socket.getprotobyname('orochi-no-such-protocol'))
show('closebad', lambda: socket.close(999999))
`)
}

// TestSocketSethostnameErrorsDifferential checks the arguments of
// socket.sethostname, which takes bytes ("S") or converts its argument
// with PyUnicode_FSConverter ("O&"), and of an AF_SYSTEM address given by
// name, or that is no pair (darwin), without changing the host name: an audit hook stops the
// calls whose argument converts, and only a user other than root sets the
// host name to its own name (EPERM).
func TestSocketSethostnameErrorsDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import os, pathlib, socket, sys

def show(label, fn, *args):
    try:
        fn(*args)
        print(label, 'returned')
    except Exception as e:
        print(label, type(e).__name__, getattr(e, 'errno', None), str(e))

class Stop(Exception):
    pass
stop = True
seen = []
def hook(event, args):
    if event == 'socket.sethostname':
        seen.append(args)
        if stop:
            raise Stop(event)
sys.addaudithook(hook)

if hasattr(socket, 'sethostname'):
    show('int', socket.sethostname, 1)
    show('nul', socket.sethostname, 'a\0b')
    show('bytearray', socket.sethostname, bytearray(b'x'))
    show('none', socket.sethostname)
    show('two', socket.sethostname, 'a', 'b')
    show('str', socket.sethostname, 'orochi-test')
    show('bytes', socket.sethostname, b'orochi-test')
    show('pathlike', socket.sethostname, pathlib.PurePath('orochi-test'))
    print(seen)
    stop = False
    if os.geteuid() != 0:
        name = socket.gethostname()
        show('own name', socket.sethostname, name)
        show('own name bytes', socket.sethostname, name.encode())
if hasattr(socket, 'AF_SYSTEM') and hasattr(socket, 'SYSPROTO_CONTROL'):
    s = socket.socket(socket.AF_SYSTEM, socket.SOCK_DGRAM, socket.SYSPROTO_CONTROL)
    show('ctl unknown', s.connect, 'orochi.no.such.control')
    show('ctl nul', s.connect, 'a\0b')
    show('ctl long', s.connect, 'x' * 200)
    for address in (5, None, 1.5, b'x', [1, 2], (), (1,), ('a', 2), (1, 2, 3)):
        show(('ctl', address), s.connect, address)
    s.close()
`)
}

func TestSocketLocalResolutionDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import socket
print('hostname', socket.gethostname() == socket.gethostname(), len(socket.gethostname()) >= 0)
print('localhost', socket.gethostbyname('localhost'))
print('localhostex', socket.gethostbyname_ex('localhost')[0], sorted(socket.gethostbyname_ex('localhost')[2]))
infos = socket.getaddrinfo('127.0.0.1', 80, socket.AF_INET, socket.SOCK_STREAM)
print('gai', [(x[0], x[1], x[2], x[3], x[4]) for x in infos])
infos = socket.getaddrinfo(None, 0, socket.AF_INET, socket.SOCK_DGRAM, 0, socket.AI_PASSIVE)
print('gaipassive', [(x[0], x[1], x[2], x[3], x[4]) for x in infos])
print('gni', socket.getnameinfo(('127.0.0.1', 80), socket.NI_NUMERICHOST | socket.NI_NUMERICSERV))
print('serv', socket.getservbyname('http', 'tcp'), socket.getservbyport(80, 'tcp'))
print('proto', socket.getprotobyname('tcp'), socket.getprotobyname('udp'))
`)
}

// TestSocketNetdbAudit checks the audit events of the functions of socket
// that look up hosts and services while a hook is installed: their
// arguments are those of C's formats ("O" of the arguments, "ss" and
// "is", with None for a protocol that is not given), and a protocol of
// None is refused, as C's "s" refuses it.
func TestSocketNetdbAudit(t *testing.T) {
	checkSameAsCPython(t, `
import socket, sys
def hook(ev, args):
    if ev.startswith(('socket.gethost', 'socket.getserv')):
        print(ev, args)
sys.addaudithook(hook)
def call(f, *args):
    try:
        f(*args)
        print(f.__name__, 'ok')
    except TypeError as e:
        print(f.__name__, 'TypeError', e)
    except OSError as e:
        print(f.__name__, 'OSError')
call(socket.getservbyname, 'http')
call(socket.getservbyname, 'http', 'tcp')
call(socket.getservbyname, 'http', None)
call(socket.getservbyport, 80)
call(socket.getservbyport, 80, 'tcp')
call(socket.getservbyport, 80, None)
print(socket.gethostbyname('127.0.0.1'))
print(socket.gethostbyname_ex('127.0.0.1')[2])
print(socket.gethostbyaddr('127.0.0.1')[2])
`)
}

// With MSG_TRUNC, Linux returns the length of the whole datagram, which can be more than the buffer has.
func TestSocketMsgTruncDifferential(t *testing.T) {
	checkSameAsCPython(t, `import socket
a, b = socket.socketpair(socket.AF_UNIX, socket.SOCK_DGRAM)
b.settimeout(5)
for size in (0, 1, 10, 499, 500, 501, 1000):
    for call in (b.recv, b.recvfrom, lambda n, flags: b.recvmsg(n, 0, flags), lambda n, flags: b.recv_into(bytearray(n), n, flags),
                 lambda n, flags: b.recvmsg_into([bytearray(n)], 0, flags)):
        a.send(b'x' * 500)
        try: print(size, call(size, socket.MSG_TRUNC))
        except Exception as e: print(size, type(e).__name__, e)
        b.setblocking(False)
        try:
            while True: b.recv(1000)
        except BlockingIOError: pass
        b.settimeout(5)
a.close()
b.close()
`)
}
