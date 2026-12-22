//go:build darwin || linux

package orochi

import "testing"

// The programs of these tests pass only what the manual pages document for
// each call, so that a sandbox that lets something through does no harm.

// TestSandboxSocketArguments checks that a sandbox refuses the options of
// sockets that it does not know, where the system would take them, and lets
// the ordinary ones and the flags of messages through.
func TestSandboxSocketArguments(t *testing.T) {
	got := runSandboxed(t, Sandbox{Net: []string{"127.0.0.1"}}, nil, nil, `
import socket, struct
s = socket.socket()
def option(level, name, value):
    s.setsockopt(level, name, value)
    size = len(value) if isinstance(value, bytes) else 0
    return bool(s.getsockopt(level, name, size))
t('SO_REUSEADDR', option, socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
t('SO_LINGER', option, socket.SOL_SOCKET, socket.SO_LINGER, struct.pack('ii', 1, 1))
t('TCP_NODELAY', option, socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
t('a bytearray', option, socket.IPPROTO_TCP, socket.TCP_NODELAY, bytes(bytearray(struct.pack('i', 1))))
t('SO_ERROR', s.getsockopt, socket.SOL_SOCKET, socket.SO_ERROR)
t('SO_DEBUG', s.getsockopt, socket.SOL_SOCKET, socket.SO_DEBUG)
t('set SO_DEBUG', s.setsockopt, socket.SOL_SOCKET, socket.SO_DEBUG, 0)
t('no value', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, None, 4)
s.close()
t('closed', s.getsockopt, socket.SOL_SOCKET, socket.SO_ERROR)
a, b = socket.socketpair()
t('send', a.send, b'abc', getattr(socket, 'MSG_NOSIGNAL', 0))
t('peek', b.recv, 2, socket.MSG_PEEK)
t('recv', b.recv, 3, socket.MSG_WAITALL)
t('SO_TYPE', a.getsockopt, socket.SOL_SOCKET, socket.SO_TYPE)
`)
	checkLines(t, got, `
		SO_REUSEADDR: ok True
		SO_LINGER: ok True
		TCP_NODELAY: ok True
		a bytearray: ok True
		SO_ERROR: ok 0
		SO_DEBUG: PermissionError 1
		set SO_DEBUG: PermissionError 1
		no value: PermissionError 1
		closed: OSError 9
		send: ok 3
		peek: ok b'ab'
		recv: ok b'abc'
		SO_TYPE: ok 1
	`)
}

// TestSandboxReplacedSocket checks that the checks of a socket are those of
// the socket that its descriptor names now, whatever the object was made for.
func TestSandboxReplacedSocket(t *testing.T) {
	got := runSandboxed(t, Sandbox{Net: []string{"127.0.0.1"}}, nil, nil, `
import socket
def replaced(family, call):
    with socket.socket() as new, socket.socket(family) as s:
        os.dup2(new.fileno(), s.fileno())
        return call(s)
nodelay = lambda s: s.getsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY)
t('option', replaced, socket.AF_UNIX, nodelay)
t('option of inet6', replaced, socket.AF_INET6, nodelay)
t('listen', replaced, socket.AF_UNIX, lambda s: s.listen())
t('bind', replaced, socket.AF_UNIX, lambda s: s.bind('/no/such/path'))
t('bind of inet6', replaced, socket.AF_INET6, lambda s: s.bind(('::ffff:127.0.0.1', 0)))
def closed(call):
    s = socket.socket()
    os.close(s.fileno())
    try:
        call(s)
    finally:
        s.detach()
t('closed', closed, nodelay)
t('listen of a closed one', closed, lambda s: s.listen())
`)
	checkLines(t, got, `
		option: ok 0
		option of inet6: ok 0
		listen: PermissionError 13
		bind: PermissionError 1
		bind of inet6: PermissionError 1
		closed: OSError 9
		listen of a closed one: OSError 9
	`)
}

// TestSandboxWithoutNet checks that code without a Net entry makes no socket
// of the internet, and that what does not need one works.
func TestSandboxWithoutNet(t *testing.T) {
	_, rw, _ := sandboxDirs(t)
	got := runSandboxed(t, Sandbox{Write: []string{rw}}, nil, map[string]string{"RW": rw}, `
import asyncio, socket
t('stream', socket.socket)
t('datagram', socket.socket, socket.AF_INET, socket.SOCK_DGRAM)
t('inet6', socket.socket, socket.AF_INET6)
t('dual stack', socket.has_dualstack_ipv6)
t('create_connection', socket.create_connection, ('127.0.0.1', 9), 1)
t('create_server', socket.create_server, ('127.0.0.1', 0))
t('unix', lambda: socket.socket(socket.AF_UNIX).close())
t('socketpair', lambda: [s.close() for s in socket.socketpair()])
t('socketpair of inet', socket.socketpair, socket.AF_INET)
async def main():
    await asyncio.sleep(0)
    return await asyncio.to_thread(lambda: 'done')
t('asyncio', lambda: asyncio.run(main()))
`)
	checkLines(t, got, `
		stream: PermissionError 13
		datagram: PermissionError 13
		inet6: PermissionError 13
		dual stack: ok False
		create_connection: PermissionError 13
		create_server: PermissionError 13
		unix: ok None
		socketpair: ok [None, None]
		socketpair of inet: PermissionError 1
		asyncio: ok 'done'
	`)
}

// TestSandboxNetLibrary runs servers and clients of the standard library in
// a sandbox whose Net entry is the loopback address, for the options and
// flags that they use.
func TestSandboxNetLibrary(t *testing.T) {
	_, rw, _ := sandboxDirs(t)
	got := runSandboxed(t, Sandbox{Write: []string{rw}, Net: []string{"127.0.0.1", "::1"}}, nil, map[string]string{"RW": rw}, `
import asyncio, http.server, socket, socketserver, threading, urllib.request
async def echo(reader, writer):
    writer.write(await reader.readline())
    await writer.drain()
    writer.close()
    await writer.wait_closed()
async def streams():
    server = await asyncio.start_server(echo, '127.0.0.1', 0, reuse_address=True, reuse_port=True)
    async with server:
        reader, writer = await asyncio.open_connection(*server.sockets[0].getsockname())
        writer.write(b'hello\n')
        data = await reader.read()
        writer.close()
        await writer.wait_closed()
        return data
t('asyncio streams', lambda: asyncio.run(streams()))
async def datagrams():
    loop = asyncio.get_running_loop()
    got = loop.create_future()
    class P(asyncio.DatagramProtocol):
        def datagram_received(self, data, addr):
            got.set_result(data)
    server, _ = await loop.create_datagram_endpoint(P, local_addr=('127.0.0.1', 0))
    client, _ = await loop.create_datagram_endpoint(asyncio.DatagramProtocol, remote_addr=server.get_extra_info('sockname'),
        allow_broadcast=True)
    client.sendto(b'datagram')
    data = await asyncio.wait_for(got, 10)
    client.close()
    server.close()
    return data
t('asyncio datagrams', lambda: asyncio.run(datagrams()))
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header('Content-Length', '2')
        self.end_headers()
        self.wfile.write(b'ok')
    def log_message(self, *a): pass
def web():
    with http.server.ThreadingHTTPServer(('127.0.0.1', 0), H) as httpd:
        threading.Thread(target=httpd.serve_forever, daemon=True).start()
        try:
            return urllib.request.urlopen('http://127.0.0.1:%d/' % httpd.server_port, timeout=10).read()
        finally:
            httpd.shutdown()
t('http.server', web)
def listen():
    with socket.create_server(('127.0.0.1', 0), backlog=1, reuse_port=True) as s:
        return s.getsockname()[0]
t('create_server', listen)
t('listen without a bind', lambda: socket.socket().listen())
t('listen without a bind, inet6', lambda: socket.socket(socket.AF_INET6).listen())
def refused():
    # Linux tells the port that the connection had, which the socket lost.
    with socket.create_server(('127.0.0.1', 0)) as s:
        address = s.getsockname()
    with socket.socket() as c:
        try:
            c.connect(address)
        except ConnectionRefusedError:
            pass
        try:
            c.listen()
        except OSError as e:
            return e.errno == (13 if sys.platform == 'linux' else 22)
t('listen after a refused connection', refused)
def again():
    with socket.create_server(('127.0.0.1', 0)) as s:
        s.listen(3)
t('listen again', again)
def adopt():
    with socket.create_server(('127.0.0.1', 0)) as s, socket.create_connection(s.getsockname()) as c, s.accept()[0] as d:
        with socket.socket(fileno=os.dup(d.fileno())) as e:
            c.sendall(b'x')
            return e.recv(1), e.getsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY)
t('adopt', adopt)
`)
	checkLines(t, got, `
		asyncio streams: ok b'hello\n'
		asyncio datagrams: ok b'datagram'
		http.server: ok b'ok'
		create_server: ok '127.0.0.1'
		listen without a bind: PermissionError 13
		listen without a bind, inet6: PermissionError 13
		listen after a refused connection: ok True
		listen again: ok None
		adopt: ok (b'x', 0)
	`)
}
