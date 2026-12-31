//go:build !orochi_nossl

package vm

import (
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// truststorePrelude defines CHAINS, the certificates of cpytest.Truststore,
// context, which makes an ssl.SSLContext, and show, which prints what a call
// gives. DIR is the directory.
const truststorePrelude = `
import json, ssl, sys
sys.path.insert(0, DIR)
import truststore
from truststore._macos import _configure_context, _verify_peercerts_impl as verify
CHAINS = {k: [bytes.fromhex(c) for c in v] for k, v in json.load(open(DIR + '/chains.json')).items()}
def context(anchors=('root',), check=True, mode=ssl.CERT_REQUIRED, flags=0):
    c = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    c.check_hostname = False
    c.verify_mode = mode
    c.check_hostname = check
    c.verify_flags |= flags
    for a in anchors:
        c.load_verify_locations(cadata=CHAINS[a][0])
    return c
def show(name, f, *args):
    try:
        r = f(*args)
    except Exception as e:
        print(name, '->', type(e).__module__, type(e).__qualname__, ascii(str(e)), ascii(e.args), sorted((k, ascii(v)) for k, v in vars(e).items()))
    else:
        print(name, '->', r)
HOSTS = {'wildcard': 'a.wild.test', 'IDNA': 'xn--bcher-kva.test'}
`

func truststoreProgram(t *testing.T, src string) string {
	t.Helper()
	dir := cpytest.Truststore(t, "http://127.0.0.1:9")
	return "DIR = " + quotePy(dir) + truststorePrelude + src
}

func quotePy(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// TestTruststoreSameAsCPython compares what macOS says about chains of
// certificates through truststore's own module, on CPython, with what it says
// through orochi's.
func TestTruststoreSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, truststoreProgram(t, `
for name in sorted(CHAINS):
    if name in ('fetch', 'long CN'):
        continue # one asks the network, and the other's name is too long for truststore
    host = HOSTS.get(name, 'good.test')
    for h in host, 'bad.test', None:
        show((name, h), verify, context(), CHAINS[name], h)
    show((name, 'no check'), verify, context(check=False), CHAINS[name], 'bad.test')
    show((name, 'optional'), verify, context(mode=ssl.CERT_OPTIONAL), CHAINS[name], host)
    show((name, 'optional, bad name'), verify, context(mode=ssl.CERT_OPTIONAL), CHAINS[name], 'bad.test')
    show((name, 'none'), verify, context(check=False, mode=ssl.CERT_NONE), CHAINS[name], None)
    show((name, 'no anchor'), verify, context(()), CHAINS[name], host)
    show((name, 'two anchors'), verify, context(('other root', 'root')), CHAINS[name], host)
for h in ('127.0.0.1', '::1', '[::1]', '127.0.0.2', '::2', 'localhost', 'GOOD.TEST', 'good.test.', '.good.test', '', ' ', '.', 'good.test ',
          'good.test\0.bad.test', 'bad.test\0', 'x.good.test', '*.test', '*', 'b\xfccher.test', 'g\u043e\u043ed.test', '\udc80', 'a' * 300, 'good..test', '\n'):
    show(('name', ascii(h)), verify, context(), CHAINS['good'], h)
for h in 'wild.test', 'b.a.wild.test', 'A.WILD.test', '*.wild.test', '.wild.test':
    show(('wildcard', h), verify, context(), CHAINS['wildcard'], h)
for flag in ssl.VERIFY_CRL_CHECK_LEAF, ssl.VERIFY_CRL_CHECK_CHAIN:
    for mode in ssl.CERT_REQUIRED, ssl.CERT_OPTIONAL:
        for name in 'good', 'unknown', 'expired', 'self-signed':
            show((flag, mode, name), verify, context(flags=flag, mode=mode), CHAINS[name], 'good.test')
good = CHAINS['good']
show('empty', verify, context(), [], 'good.test')
show('tuple', verify, context(), tuple(good), 'good.test')
show('iterator', verify, context(), iter(good), 'good.test')
show('a byte more', verify, context(), [good[0] + b'\0', good[1]], 'good.test')
show('None', verify, context(), None, 'good.test')
show('number', verify, context(), 1, 'good.test')
show('name number', verify, context(), good, 1)
show('name bytes', verify, context(), good, b'good.test')
show('no context', verify, None, good)
show('no context, name', verify, None, good, 'good.test')
show('no argument', verify)
show('keywords', lambda: verify(ssl_context=context(), cert_chain=good, server_hostname='good.test'))
`))
}

// TestTruststoreContext compares truststore.SSLContext in handshakes, for a
// socket and for the two buffers of an event loop, the copy of truststore that
// pip has inside, and the change of the ssl module.
func TestTruststoreContext(t *testing.T) {
	checkSameAsCPython(t, truststoreProgram(t, `
import socket, threading
c = context()
with _configure_context(c) as v:
    print(v, c.check_hostname, c.verify_mode)
    with _configure_context(c):
        print(c.check_hostname, c.verify_mode)
print(c.check_hostname, c.verify_mode)
try:
    with _configure_context(c):
        1 / 0
except ZeroDivisionError:
    print(c.check_hostname, c.verify_mode)
show('no context', lambda: _configure_context(None).__enter__())

def server(name):
    s = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    s.load_cert_chain(f'{DIR}/{name}.pem')
    return s
# Made here: the change of the ssl module would make them truststore's, which refuse
# a client that has no certificate.
SERVERS = {name: server(name) for name in ('good', 'expired', 'unknown', 'self')}
def client(module, *settings):
    c = module.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    c.load_verify_locations(DIR + '/root.pem')
    for k, v in settings:
        setattr(c, k, v)
    return c
def over_sockets(c, name, host):
    a, b = socket.socketpair()
    with a, b:
        a.settimeout(30), b.settimeout(30)
        def serve():
            try:
                with SERVERS[name].wrap_socket(b, server_side=True) as s:
                    s.sendall(s.recv(100).upper())
            except OSError:
                pass
        th = threading.Thread(target=serve)
        th.start()
        try:
            with c.wrap_socket(a, server_hostname=host) as s:
                s.sendall(b'hello')
                return s.recv(100)
        finally:
            a.close()
            th.join()
def over_buffers(c, name, host):
    ab, ba = ssl.MemoryBIO(), ssl.MemoryBIO()
    a = c.wrap_bio(ba, ab, server_hostname=host)
    b = SERVERS[name].wrap_bio(ab, ba, server_side=True)
    done = 0
    while done != 3:
        for bit, side in (1, a), (2, b):
            if not done & bit:
                try:
                    side.do_handshake()
                    done |= bit
                except ssl.SSLWantReadError:
                    pass
    a.write(b'hello')
    return b.read()
sys.path.insert(0, DIR + '/pip.whl')
from pip._vendor import truststore as inside
for module in truststore, inside:
    for f in over_sockets, over_buffers:
        for name in 'good', 'expired', 'unknown', 'self':
            for host in 'localhost', '127.0.0.1', 'bad.test':
                show((module.__name__, f.__name__, name, host), f, client(module), name, host)
        show('no check', f, client(module, ('check_hostname', False)), 'good', 'bad.test')
        show('nothing asked', f, client(module, ('check_hostname', False), ('verify_mode', ssl.CERT_NONE)), 'unknown', None)
        show('no name', f, client(module), 'good', None)
        show('flags', f, client(module, ('verify_flags', ssl.VERIFY_CRL_CHECK_LEAF)), 'good', 'localhost')
truststore.inject_into_ssl()
print(ssl.SSLContext is truststore.SSLContext)
c = ssl.create_default_context(cafile=DIR + '/root.pem')
print(type(c) is truststore.SSLContext, isinstance(c, ssl.SSLContext))
show('injected', over_sockets, c, 'good', 'localhost')
show('injected', over_sockets, c, 'unknown', 'localhost')
truststore.extract_from_ssl()
print(ssl.SSLContext is truststore.SSLContext)
`))
}

// TestTruststoreDamaged checks chains that end the process on CPython, where
// the arrays of the system get a NULL, and arguments of other types.
func TestTruststoreDamaged(t *testing.T) {
	out, errs, status := runOrochi(truststoreProgram(t, `
good, issuer = CHAINS['good']
def check(chain, want, code=None, anchors=('root',)):
    c = context(anchors)
    try:
        verify(c, chain, 'good.test')
    except Exception as e:
        got = type(e), getattr(e, 'verify_code', None)
        assert e.args[0], e
    else:
        got = None, None
    assert got == (want, code), (chain, got)
unreadable = ssl.SSLCertVerificationError, -26275 # errSecDecode
for der in b'', b'x', bytes(100), good[:-1], good[:100], good[1:], issuer[:-1], b'0\x84\xff\xff\xff\xff', b'0\x80\0\0':
    check([der], *unreadable)
    check([good, der], *unreadable)
    check([good, issuer, der], *unreadable)
# Bytes changed, one at a time: nothing is trusted, and the process goes on.
import random
for i in random.Random(1).sample(range(len(good)), 60):
    bad = good[:i] + bytes([good[i] ^ 0x55]) + good[i + 1:]
    show(i, verify, context(), [bad, issuer], 'good.test')
for bad in 'x', 1, None, bytearray(good), memoryview(good):
    check([bad], TypeError)
    check([good, bad], TypeError)
check('abc', TypeError)
# The message is as long as the name in it.
try:
    verify(context(), CHAINS['long CN'], 'good.test')
except ssl.SSLCertVerificationError as e:
    assert e.verify_code == -67602 and 'n' * 3000 in e.verify_message, e
else:
    raise AssertionError

t = sys.modules['truststore._macos']._go
def raises(*args):
    try:
        t.evaluate(*args)
    except Exception as e:
        return type(e)
assert raises() is raises([good], [], None) is raises([good], [], None, 0, 0) is TypeError
assert raises((good,), [], None, 0) is raises([good], None, None, 0) is raises([good], [], 'good.test', 0) is raises([good], ['x'], None, 0) is TypeError
class Bad:
    def __bool__(self): 1 / 0
assert raises([good], [], None, Bad()) is ZeroDivisionError
# A name that is no text must not become a policy for any name.
assert raises([good, issuer], CHAINS['root'], b'\xff\xfe', 0) is ssl.SSLError
assert t.evaluate([good, issuer], CHAINS['root'], b'good.test', 0) is None
assert t.evaluate([good, issuer], CHAINS['root'], b'', 0)[0] == -67602
# An anchor that the system cannot read is none, and does not hide the others.
assert t.evaluate([good, issuer], [b'x', *CHAINS['root'], b''], b'good.test', 0) is None
assert t.evaluate([good, issuer], [b'x'], b'good.test', 0) == t.evaluate([good, issuer], [], b'good.test', 0) != None
`))
	if status != 0 || errs != "" {
		t.Fatalf("exit status %d\n%s%s", status, out, errs)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if !strings.Contains(line, "ssl SSLCertVerificationError") {
			t.Errorf("a changed certificate: %s", line)
		}
	}
}

// TestTruststoreModule checks where the import system finds the module.
func TestTruststoreModule(t *testing.T) {
	out, errs, status := runOrochi(truststoreProgram(t, `
import _imp, importlib, importlib.util, os
m = sys.modules['truststore._macos']
assert m.__spec__.origin == 'frozen' and not hasattr(m, '__file__') and m.__package__ == 'truststore', m
assert m.__spec__.loader_state.filename is None
assert importlib.reload(m) is m
assert 'truststore._macos' not in _imp._frozen_module_names()
# Its Go half is in no list, and no import finds it.
private = m._go.__name__
assert private == '_orochi_truststore', private
assert private not in sys.builtin_module_names and private not in sys.stdlib_module_names and private not in sys.modules
assert _imp.is_builtin(private) == 0 and importlib.util.find_spec(private) is None
import pkgutil
assert not [i.name for i in pkgutil.iter_modules() if 'orochi' in i.name]
try:
    importlib.import_module(private)
except ModuleNotFoundError as e:
    assert str(e) == "No module named '_orochi_truststore'", e
else:
    raise AssertionError
assert len(sys.meta_path) == 3, sys.meta_path
import ensurepip
sys.path.insert(0, DIR + '/pip.whl')
import pip._vendor.truststore._macos as inside
assert inside is not m and inside.__spec__.origin == 'frozen' and inside.__package__ == 'pip._vendor.truststore'
# The other names of truststore's module, and modules with such a name.
for src in 'from truststore._macos import Security', 'import ctypes', 'import _ctypes', 'import truststore._macos.x':
    try:
        exec(src)
    except ImportError as e:
        print(e)
os.makedirs(DIR + '/nottruststore/truststore')
for name in 'nottruststore/_macos.py', 'nottruststore/truststore/_macosx.py', 'truststore_macos.py':
    with open(DIR + '/' + name, 'w') as f:
        f.write('own = 1')
importlib.invalidate_caches()
import nottruststore._macos, nottruststore.truststore._macosx, truststore_macos
print(nottruststore._macos.own, nottruststore.truststore._macosx.own, truststore_macos.own)
try:
    verify(context(), CHAINS['self-signed'], 'good.test')
except ssl.SSLError:
    import traceback
    print(*[line.split(', line')[0] for line in traceback.format_exc().splitlines() if 'frozen' in line], sep='\n')
`))
	want := `cannot import name 'Security' from 'truststore._macos' (unknown location)
No module named '_ctypes'
No module named '_ctypes'
No module named 'truststore._macos.x'; 'truststore._macos' is not a package
1 1 1
  File "<frozen orochi._truststore>"
`
	if status != 0 || errs != "" || out != want {
		t.Errorf("exit status %d\n%s%s", status, out, errs)
	}
}

// TestTruststoreThreads makes evaluations in 32 threads at once, with one
// context for all and one for each.
func TestTruststoreThreads(t *testing.T) {
	out, errs, status := runOrochi(truststoreProgram(t, `
import threading
shared = context()
def ask(c, name):
    try:
        verify(c, CHAINS[name], 'good.test')
    except ssl.SSLCertVerificationError as e:
        return e.verify_code, e.verify_message
want = {name: ask(shared, name) for name in ('good', 'expired', 'unknown', 'self-signed', 'no issuer', 'many')}
assert want['good'] is None and want['expired'][0] == -67818 and None not in (want['unknown'], want['self-signed'], want['no issuer']), want
failures, start = [], threading.Barrier(32)
def work(i):
    start.wait()
    for name, answer in list(want.items()) * 4:
        got = ask(shared if i % 2 else context(), name)
        if got != answer:
            failures.append((name, got))
threads = [threading.Thread(target=work, args=(i,)) for i in range(32)]
for th in threads: th.start()
for th in threads: th.join()
print(failures)
`))
	if status != 0 || errs != "" || out != "[]\n" {
		t.Errorf("exit status %d\n%s%s", status, out, errs)
	}
}

// TestTruststoreMemory checks that an evaluation leaves nothing behind, in a
// process of its own: what the system allocates is not Go's.
func TestTruststoreMemory(t *testing.T) {
	out := runOrochiProcess(t, nil, "-P", "-s", "-B", "-c", truststoreProgram(t, `
import resource
c, crl = context(), context(flags=ssl.VERIFY_CRL_CHECK_LEAF)
def evaluate(n):
    for i in range(n):
        for name in 'good', 'expired', 'unknown', 'shuffled':
            try: verify(c, CHAINS[name], 'good.test')
            except ssl.SSLCertVerificationError: pass
        try: verify(c, [CHAINS['good'][0], b'x'], 'good.test')
        except ssl.SSLCertVerificationError: pass
        try: verify(c, [], 'good.test')
        except ssl.SSLError: pass
    return resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
first = evaluate(400)
print((evaluate(1700) - first) >> 20) # bytes on macOS
`))
	grown, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d MiB more after 10200 evaluations", grown)
	if grown > 10 { // 39 without the release of the certificates
		t.Errorf("%d MiB more after 10200 evaluations", grown)
	}
}
