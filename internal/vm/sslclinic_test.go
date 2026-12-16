//go:build !orochi_nossl

package vm

// Differential tests of the Python-visible surface of _ssl against CPython
// 3.14's Modules/_ssl.c, Modules/_ssl/*.c and Modules/clinic/_ssl.c.h.
//
// sslIntrospectPrelude defines the helpers and the instances of the types
// (an _SSLContext, a MemoryBIO, an _SSLSocket, and the SSLSession and the
// Certificate of a handshake of two in-memory sockets). The surface test
// prints, for the module and for each type, every name with its __doc__,
// __text_signature__, signature and type flags (GC, BASETYPE, IMMUTABLETYPE,
// DISALLOW_INSTANTIATION), and the outcome of calling every method and of
// getting, setting and deleting every attribute with no arguments, wrong
// types, too many arguments, unknown and duplicate keywords. The semantics
// test runs the module functions, the context, socket, BIO, certificate and
// session methods with arguments whose outcome the clinic wrappers and the
// impls decide.
//
// What differs on purpose from the reference build (CPython with OpenSSL
// 3.6.4), and is left out of the programs:
//   - OPENSSL_VERSION, OPENSSL_VERSION_NUMBER, OPENSSL_VERSION_INFO and
//     _OPENSSL_API_VERSION name the library: only their types are printed.
//   - HAS_PHA, HAS_PSK, HAS_TLSv1 and HAS_TLSv1_1 are False: crypto/tls has no
//     post-handshake authentication, no TLS-PSK and no TLS 1.0 or 1.1. So
//     _SSLContext.post_handshake_auth (a read-only None, as of a build without
//     PHA) and _SSLSocket.verify_client_post_handshake are not exercised, a call
//     of set_psk_client_callback or set_psk_server_callback that gets past the
//     argument parsing prints PARSED (the reference installs the callback), and
//     the protocols PROTOCOL_TLSv1 and PROTOCOL_TLSv1_1 are not instantiated.
//   - get_ciphers and set_ciphers (the cipher tables of the library),
//     get_default_verify_paths, set_default_verify_paths, load_verify_locations,
//     get_ca_certs and cert_store_stats (the trust store) are not called.
//   - __file__, __loader__, __spec__ of the module (_ssl is built in), and
//     "__module__" in the __dict__ of the types (CPython's heap types keep it
//     there, orochi's static types take it from the name).
//   - the default options of a context, SSLSession.time and random bytes: only
//     their types are printed.
//   - the tls-unique channel binding of a TLS 1.3 connection (crypto/tls has
//     none): only the refused arguments of get_channel_binding are compared.
//   - msg_callback is stored but never called: crypto/tls has no hook for the
//     handshake messages.
//   - del of _SSLContext.keylog_filename and of the context, owner and session of
//     a socket crash CPython (a NULL value reaches Py_fopen and
//     PyObject_TypeCheck), so they are not deleted.

import "testing"

const sslIntrospectPrelude = `import _ssl, os, sys, inspect, re, pickle, copy, gc, weakref, warnings

base = '../../third_party/cpython-src/Lib/test/certdata'

def out(*a):
    print(*a)

def fmt(r):
    if isinstance(r, bytes) and len(r) == 1:
        return 'bytes1'     # RAND_bytes(1)
    if r is None or isinstance(r, (bool, int, float)):
        return repr(r)
    if isinstance(r, (str, bytes)) and len(r) < 60:
        return repr(r)
    return '<' + type(r).__name__ + '>'

def run(f, *a, **k):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        try:
            r = 'OK ' + fmt(f(*a, **k))
        except BaseException as e:
            r = type(e).__name__ + ': ' + str(e)
    for x in w:
        r += ' [%s: %s]' % (x.category.__name__, x.message)
    return r

MASK = 0x4000 | 0x400 | 0x100 | 0x80
def flags(t):
    return 'GC=%d BASE=%d IMMUTABLE=%d NOINST=%d' % (
        bool(t.__flags__ & 0x4000), bool(t.__flags__ & 0x400),
        bool(t.__flags__ & 0x100), bool(t.__flags__ & 0x80))

def sigof(f):
    try:
        return str(inspect.signature(f))
    except BaseException as e:
        return type(e).__name__ + ': ' + str(e)

# ---- instances --------------------------------------------------------
def new_ctx(proto=_ssl.PROTOCOL_TLS_CLIENT):
    return _ssl._SSLContext(proto)

def new_bio():
    return _ssl.MemoryBIO()

def new_sock():
    ctx = new_ctx()
    return ctx._wrap_bio(_ssl.MemoryBIO(), _ssl.MemoryBIO(), False)

def handshaken():
    sc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER)
    sc.load_cert_chain(os.path.join(base, 'keycert3.pem'))
    cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
    cc.check_hostname = False
    cc.verify_mode = _ssl.CERT_NONE
    ci, co, si, so = _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO()
    c = cc._wrap_bio(ci, co, False, 'localhost')
    s = sc._wrap_bio(si, so, True)
    cd = sd = False
    for _ in range(100):
        for obj, outp, other, isc in ((c, co, si, True), (s, so, ci, False)):
            if not (cd if isc else sd):
                try:
                    obj.do_handshake()
                    if isc: cd = True
                    else: sd = True
                except _ssl.SSLWantReadError:
                    pass
            if outp.pending:
                other.write(outp.read(outp.pending))
        if cd and sd:
            break
    return c, s

hc, hs = handshaken()
session = hc.session
chain = hc.get_unverified_chain()
cert = chain[0] if chain else None

makers = {
    '_SSLContext': new_ctx,
    'MemoryBIO': new_bio,
    '_SSLSocket': new_sock,
    'SSLSession': lambda: session,
    'Certificate': lambda: cert,
}
types = {
    '_SSLContext': _ssl._SSLContext,
    'MemoryBIO': _ssl.MemoryBIO,
    '_SSLSocket': type(new_sock()),
    'SSLSession': _ssl.SSLSession,
    'Certificate': _ssl.Certificate,
}
`

const sslIntrospectSurface = `# Values that legitimately differ from OpenSSL's are not printed.
# OPENSSL_VERSION*, _OPENSSL_API_VERSION: version of the library.
# HAS_PHA, HAS_PSK, HAS_TLSv1, HAS_TLSv1_1: crypto/tls has no post-handshake
# authentication, no PSK, and no TLS 1.0 or 1.1.
VERSION_DEPENDENT = {'OPENSSL_VERSION', 'OPENSSL_VERSION_NUMBER', 'OPENSSL_VERSION_INFO',
                     '_OPENSSL_API_VERSION', 'HAS_PHA', 'HAS_PSK', 'HAS_TLSv1', 'HAS_TLSv1_1',
                     '__file__', '__loader__', '__spec__', '__cached__', '__builtins__'}

UNSAFE_DEL = {('_SSLContext', 'keylog_filename'), ('_SSLSocket', 'context'),
              ('_SSLSocket', 'owner'), ('_SSLSocket', 'session')}

out('== module')
# __file__, __loader__, __spec__, __cached__: _ssl is a built-in module of orochi, an
# extension module of CPython.
for name in sorted(dir(_ssl)):
    if name in ('__file__', '__loader__', '__spec__', '__cached__', '__builtins__'):
        continue
    v = getattr(_ssl, name)
    if name in VERSION_DEPENDENT:
        out(name, type(v).__name__)
    elif isinstance(v, type):
        out(name, 'type', repr(v.__doc__), v.__module__, v.__qualname__, flags(v), [b.__qualname__ for b in v.__mro__])
    elif callable(v):
        out(name, type(v).__name__, repr(v.__doc__), getattr(v, '__text_signature__', None), sigof(v))
    else:
        out(name, '=', repr(v))

# Call batteries
POS = [(), ('x',), (1,), (None,), (b'x',), (1.5,), ([],), (object,), (2**70,), (-1,),
       ('x', 'y'), (1, 2), (None, None), (b'x', b'y'), ('x', 'y', 'z'), (1, 2, 3), (None, None, None),
       (1, 2, 3, 4), (1, 2, 3, 4, 5), (1, 2, 3, 4, 5, 6, 7, 8)]

def battery(label, getf, skip_noargs=False, skip=()):
    f = getf()
    try:
        sig = inspect.signature(f)
        params = list(sig.parameters.values())
    except BaseException:
        sig = None
        params = []
    for a in POS:
        if label in skip:
            continue
        if not a and skip_noargs:
            continue
        r = run(getf(), *a)
        if label in PSK_CALLS and psk_parsed(r):
            r = 'PARSED'
        out(' ', label, 'args=%s' % (tuple(type(x).__name__ if not isinstance(x, (int, str, bytes, float, type(None))) else x for x in a),), r)
    kws = [p.name for p in params if p.kind in (p.POSITIONAL_OR_KEYWORD, p.KEYWORD_ONLY)]
    posonly = [p.name for p in params if p.kind == p.POSITIONAL_ONLY and p.name not in ('self', 'module')]
    for k in kws + posonly + ['zzz']:
        for v in (1, 'x'):
            r = run(getf(), **{k: v})
            if label in PSK_CALLS and psk_parsed(r):
                r = 'PARSED'
            out(' ', label, 'kw %s=%s' % (k, v), r)
    for k in kws[:1]:
        r = run(getf(), 'x', **{k: 1})
        if label in PSK_CALLS and psk_parsed(r):
            r = 'PARSED'
        out(' ', label, 'dup %s' % k, r)
    out(' ', label, 'two kw', run(getf(), zzz=1, yyy=2))

def psk_parsed(r):
    return r.startswith(('OK', 'NotImplementedError', 'TypeError: callback must be callable',
                         'SSLError: Cannot add PSK server callback'))

# calls that block, use the network or depend on OpenSSL's tables are skipped:
#   get_default_verify_paths: the paths and variables of the OpenSSL build.
#   set_default_verify_paths, load_verify_locations, get_ca_certs, cert_store_stats:
#     the trust store; checked by the verification tests (not compared here).
#   get_ciphers, set_ciphers: the cipher tables of the library.
# set_psk_client_callback, set_psk_server_callback: with valid arguments the reference
# installs the callback while crypto/tls has no TLS-PSK (HAS_PSK is False), so a call that
# gets past the argument parsing prints PARSED instead of its outcome.
PSK_CALLS = {'_SSLContext.set_psk_client_callback', '_SSLContext.set_psk_server_callback'}
# _SSLSocket.verify_client_post_handshake: HAS_PHA differs, crypto/tls has no
#   post-handshake authentication.
SKIP_CALLS = {'_SSLSocket.verify_client_post_handshake', '_SSLContext.get_ciphers', '_SSLContext.set_ciphers',
              '_SSLContext.set_default_verify_paths', '_SSLContext.load_verify_locations',
              '_SSLContext.get_ca_certs', '_SSLContext.cert_store_stats',
              '_ssl.get_default_verify_paths'}

out('== module functions')
for name in sorted(dir(_ssl)):
    v = getattr(_ssl, name)
    if callable(v) and not isinstance(v, type):
        if '_ssl.' + name in SKIP_CALLS:
            continue
        out(name)
        battery(name, lambda v=v: v)

for tname, t in types.items():
    out('== type', tname, repr(t.__doc__), t.__module__, t.__qualname__, flags(t), t.__text_signature__)
    # '__module__' is not in the __dict__ of the static types of orochi (CPython makes
    # these types from specs, so they keep it there); t.__module__ is compared above.
    out('  names', sorted(k for k in vars(t) if k != '__module__'))
    for k in sorted(vars(t)):
        if k == '__module__':
            continue
        d = vars(t)[k]
        out(' ', k, type(d).__name__, repr(getattr(d, '__doc__', None)) if k != '__doc__' else repr(d),
            getattr(d, '__text_signature__', None))
    out('  new', run(t))
    out('  new1', run(t, 1))
    out('  newkw', run(t, x=1))
    out('  subclass', run(lambda: type('S', (t,), {})))
    mk = makers[tname]
    inst = mk()
    out('  repr', None if inst is None else re.sub(r'0x[0-9a-f]+', '0x', repr(inst)))
    out('  instance dict', run(setattr, inst, 'foo', 1))
    out('  weakref', run(weakref.ref, inst))
    out('  pickle', run(pickle.dumps, inst))
    out('  copy', run(copy.copy, inst))
    out('  gc tracked', run(gc.is_tracked, inst))
    for k in sorted(vars(t)):
        d = vars(t)[k]
        if type(d).__name__ == 'method_descriptor':
            name = tname + '.' + k
            out(' ', name, sigof(d))
            if name in SKIP_CALLS:
                continue
            battery(name, lambda mk=mk, k=k: getattr(mk(), k))
    for k in sorted(vars(t)):
        d = vars(t)[k]
        if type(d).__name__ == 'getset_descriptor':
            if k == 'post_handshake_auth':
                # HAS_PHA differs: crypto/tls has no post-handshake authentication, so
                # the property is the one of a build without PHA (None, read-only).
                continue
            out('  getset', k)
            # the default options are the bit set of the OpenSSL build
            # SSLSession.time is the time of the creation of the session
            out('   get', run(lambda: type(getattr(mk(), k)).__name__) if k in ('options', 'time') else run(getattr, mk(), k))
            for v in (None, 'x', 1, 0, -1, 2**70, 1.5, b'x', object, True, os.devnull, 2, 3, 768, 769, 770, 771, 772, -2, -3, 5, 0x10000):
                if k == 'keylog_filename' and v in ('x', b'x'):
                    continue    # would create a file named x
                inst = mk()
                r = run(setattr, inst, k, v)
                out('   set %r' % (v if not isinstance(v, type) else 'object',), r, '->', run(getattr, inst, k) if r.startswith('OK') else '')
            # CPython 3.14.6 passes the NULL of a deletion to the setters: the ones that
            # PyArg_Parse their value raise TypeError, but Py_fopen(NULL) (keylog_filename)
            # and PyObject_TypeCheck(NULL) (the setters of the socket) crash the interpreter.
            if (tname, k) not in UNSAFE_DEL:
                out('   del', run(delattr, mk(), k))
    if tname == '_SSLContext':
        pass

out('== sni callback and friends')
for proto in (_ssl.PROTOCOL_TLS_CLIENT, _ssl.PROTOCOL_TLS_SERVER):
    c = new_ctx(proto)
    out(proto, run(setattr, c, 'sni_callback', lambda *a: None), run(setattr, c, 'sni_callback', 1), run(setattr, c, 'sni_callback', None))
    out(proto, run(setattr, c, '_msg_callback', lambda *a: None), run(setattr, c, '_msg_callback', 1), run(setattr, c, '_msg_callback', None), run(getattr, c, '_msg_callback'))
    f = lambda *a: None
    c._msg_callback = f
    out(c._msg_callback is f)
`

const sslIntrospectSemantics = `# ---- semantics ----------------------------------------------------------
import socket
sk = socket.socket()
out('== semantics')
def case(label, f, *a, **k):
    out(' ', label, run(f, *a, **k))

for a in ('1.2.3.4', '1.3.6.1.5.5.7.3.1', 'serverAuth', '2.5.4.3', 'foo.bar', '1.2.3.4.', '1 2', '1.2.', '1.',
          '.1', '1..2', '0.39', '0.40', '3.1', '', 'commonName', 'CN', '1.2.x', 'a' * 120):
    for nm in (False, True):
        case('txt2obj %r %s' % (a, nm), _ssl.txt2obj, a, nm)
case('txt2obj name kw', _ssl.txt2obj, 'CN', name=True)
case('txt2obj nul', _ssl.txt2obj, 'a\0b')
for n in (-1, 0, 1, 13, 99999, 2**31, -2**31 - 1, True, 1.0):
    case('nid2obj %r' % (n,), _ssl.nid2obj, n)
for n in (0, 5, -1, 2**31, 'x', 1.0, None):
    case('RAND_bytes %r' % (n,), lambda n=n: len(_ssl.RAND_bytes(n)))
case('RAND_status', _ssl.RAND_status)
for a in (('abc', 1.0), (b'x', 1), (bytearray(b'x'), 1), (memoryview(b'x'), 1), (1, 1), ('x', 'y'), ('x', None),
          ('\udc80', 1.0), (b'x', 2**1000), ([], 1.0)):
    case('RAND_add %s' % (re.sub(r'0x[0-9a-f]+', '0x', repr(a)),), _ssl.RAND_add, *a)

kc = os.path.join(base, 'keycert3.pem')
case('_test_decode_cert ok keys', lambda: sorted(_ssl._test_decode_cert(kc)))
case('_test_decode_cert missing', _ssl._test_decode_cert, os.path.join(base, 'nonexistent.pem'))
case('_test_decode_cert nonpem', _ssl._test_decode_cert, os.path.join(base, 'ca-key.pem') if os.path.exists(os.path.join(base, 'ca-key.pem')) else kc + 'x')
case('_test_decode_cert bytes', _ssl._test_decode_cert, os.fsencode(kc) + b'x')
case('_test_decode_cert nul', _ssl._test_decode_cert, 'a\0b')
case('_test_decode_cert pathlike', lambda: sorted(_ssl._test_decode_cert(__import__('pathlib').Path(kc))))
case('_test_decode_cert int', _ssl._test_decode_cert, 1)

bio = _ssl.MemoryBIO()
case('bio pending/eof', lambda: (bio.pending, bio.eof))
case('bio write', bio.write, b'abcdef')
case('bio write bytearray', bio.write, bytearray(b'gh'))
case('bio write memoryview', bio.write, memoryview(b'ij'))
case('bio write str', bio.write, 'x')
case('bio write nonbuffer', bio.write, 1)
case('bio pending', lambda: bio.pending)
case('bio read 0', bio.read, 0)
case('bio read 2', bio.read, 2)
case('bio read huge', bio.read, 2**70)
case('bio read float', bio.read, 1.5)
case('bio read None', bio.read, None)
case('bio read -1', bio.read, -1)
case('bio read ()', bio.read)
case('bio eof', lambda: bio.eof)
case('bio write_eof', bio.write_eof)
case('bio eof2', lambda: bio.eof)
case('bio write after eof', bio.write, b'x')
case('bio write empty after eof', bio.write, b'')
case('bio subclass', lambda: type('B', (_ssl.MemoryBIO,), {})().pending)
case('bio subclass args', lambda: type('B', (_ssl.MemoryBIO,), {})(1))
case('ctx subclass args', lambda: type('C', (_ssl._SSLContext,), {})(_ssl.PROTOCOL_TLS_CLIENT).protocol)
case('ctx subclass kw', lambda: type('C', (_ssl._SSLContext,), {})(protocol=_ssl.PROTOCOL_TLS_CLIENT))
case('ctx subclass init', lambda: type('C', (_ssl._SSLContext,), {'__init__': lambda self, *a, **k: None})(_ssl.PROTOCOL_TLS_CLIENT, x=1).protocol)

for p in (_ssl.PROTOCOL_TLS, _ssl.PROTOCOL_TLS_CLIENT, _ssl.PROTOCOL_TLS_SERVER, _ssl.PROTOCOL_TLSv1_2, 0, 1, 2, 5, 99, -1, 2**31, 1.0, '1', None, True):
    case('ctx new %r' % (p,), lambda p=p: _ssl._SSLContext(p).protocol)
for name in ('PROTOCOL_TLS', 'PROTOCOL_TLSv1_2'):
    case('ctx new fixed %s' % name, lambda name=name: (lambda c: (c.minimum_version, c.maximum_version, c.verify_mode, c.check_hostname))(_ssl._SSLContext(getattr(_ssl, name))))

# verify_mode / check_hostname interplay
c = new_ctx()
case('client defaults', lambda: (c.verify_mode, c.check_hostname, c.verify_flags, c._host_flags, c.minimum_version, c.maximum_version, c.num_tickets, c.security_level, c.protocol))
case('verify_mode NONE with check_hostname', setattr, c, 'verify_mode', _ssl.CERT_NONE)
case('verify_mode 7', setattr, c, 'verify_mode', 7)
case('check_hostname off', setattr, c, 'check_hostname', False)
case('verify_mode NONE', setattr, c, 'verify_mode', _ssl.CERT_NONE)
case('check_hostname on', setattr, c, 'check_hostname', True)
case('verify_mode after', lambda: c.verify_mode)
case('check_hostname []', setattr, c, 'check_hostname', [])
case('check_hostname after', lambda: c.check_hostname)
sc = new_ctx(_ssl.PROTOCOL_TLS_SERVER)
case('server defaults', lambda: (sc.verify_mode, sc.check_hostname, sc.num_tickets, sc.protocol))
case('server num_tickets 5', setattr, sc, 'num_tickets', 5)
case('server num_tickets after', lambda: sc.num_tickets)
case('server num_tickets -1', setattr, sc, 'num_tickets', -1)
case('client num_tickets 5', setattr, c, 'num_tickets', 5)
case('client num_tickets -1', setattr, c, 'num_tickets', -1)
case('verify_flags set', lambda: (setattr(c, 'verify_flags', 4), c.verify_flags)[1])
case('verify_flags set 0x100', lambda: (setattr(c, 'verify_flags', 0x100), c.verify_flags)[1])
case('verify_flags set -1', setattr, c, 'verify_flags', -1)
case('_host_flags set', lambda: (setattr(c, '_host_flags', 1), c._host_flags)[1])
case('_host_flags set -1', setattr, c, '_host_flags', -1)
case('_host_flags set 2**32', setattr, c, '_host_flags', 2**32)
for what in ('minimum_version', 'maximum_version'):
    for v in (_ssl.PROTO_MINIMUM_SUPPORTED, _ssl.PROTO_MAXIMUM_SUPPORTED, _ssl.PROTO_SSLv3, _ssl.PROTO_TLSv1,
              _ssl.PROTO_TLSv1_1, _ssl.PROTO_TLSv1_2, _ssl.PROTO_TLSv1_3, 0, 5):
        case('%s=%r' % (what, v), lambda what=what, v=v: (lambda c: (setattr(c, what, v), getattr(c, what))[1])(new_ctx()))
    case('%s on TLSv1_2 ctx' % what, setattr, _ssl._SSLContext(_ssl.PROTOCOL_TLSv1_2), what, _ssl.PROTO_TLSv1_3)
for o in (0, 1, _ssl.OP_NO_TLSv1_1, _ssl.OP_NO_SSLv3, _ssl.OP_NO_COMPRESSION, 2**64 - 1, 2**64, -1, 1.5, '1', None):
    case('options=%r' % (o,), lambda o=o: (lambda c: (setattr(c, 'options', o), c.options)[1])(new_ctx()))
case('options clear no warn', lambda: (lambda c: (setattr(c, 'options', c.options | _ssl.OP_NO_TLSv1_3), setattr(c, 'options', c.options & ~_ssl.OP_NO_TLSv1_3), c.options & _ssl.OP_NO_TLSv1_3)[2])(new_ctx()))

# sni/msg callbacks
for proto in (_ssl.PROTOCOL_TLS_CLIENT, _ssl.PROTOCOL_TLS_SERVER):
    cc = new_ctx(proto)
    fn = lambda *a: None
    for what in ('sni_callback', '_msg_callback'):
        case('%s set callable p=%d' % (what, proto), setattr, cc, what, fn)
        case('%s is' % what, lambda: getattr(cc, what) is fn)
        case('%s set 1' % what, setattr, cc, what, 1)
        case('%s after bad' % what, lambda: getattr(cc, what))
        case('%s set callable again' % what, setattr, cc, what, fn)
        case('%s set None' % what, setattr, cc, what, None)
        case('%s after None' % what, lambda: getattr(cc, what))
        case('%s del' % what, delattr, cc, what)
case('keylog_filename', lambda: (lambda c: (setattr(c, 'keylog_filename', os.devnull), c.keylog_filename, setattr(c, 'keylog_filename', None), c.keylog_filename)[1::2])(new_ctx()))
case('keylog_filename 1', setattr, new_ctx(), 'keylog_filename', 1)
case('keylog_filename missing dir', setattr, new_ctx(), 'keylog_filename', '/nonexistent-dir/x')
case('keylog_filename nul', setattr, new_ctx(), 'keylog_filename', 'a\0b')
case('keylog_filename after error', lambda: (lambda c: (setattr(c, 'keylog_filename', os.devnull), run(setattr, c, 'keylog_filename', 1), c.keylog_filename)[2])(new_ctx()))

# ctx methods
c = new_ctx()
case('_set_alpn_protocols', c._set_alpn_protocols, b'\x02h2')
case('_set_alpn_protocols str', c._set_alpn_protocols, 'h2')
case('_set_alpn_protocols bytearray', c._set_alpn_protocols, bytearray(b'\x02h2'))
case('set_ecdh_curve prime256v1', c.set_ecdh_curve, 'prime256v1')
case('set_ecdh_curve bytes', c.set_ecdh_curve, b'prime256v1')
case('set_ecdh_curve foo', c.set_ecdh_curve, 'foo')
case('set_ecdh_curve foo bytes', c.set_ecdh_curve, b'foo')
case('set_ecdh_curve 1', c.set_ecdh_curve, 1)
case('set_ecdh_curve nul', c.set_ecdh_curve, 'a\0b')
case('set_ciphers nul', c.set_ciphers, 'a\0b')
case('set_ciphers bytes', c.set_ciphers, b'ALL')
case('set_ciphers bogus', c.set_ciphers, 'bogus-cipher-name')
case('set_ciphers empty', c.set_ciphers, '')
case('set_ciphers surrogate', c.set_ciphers, '\udc80')
case('load_cert_chain nonexistent', c.load_cert_chain, os.path.join(base, 'nonexistent.pem'))
case('load_cert_chain 1', c.load_cert_chain, 1)
case('load_cert_chain None', c.load_cert_chain, None)
case('load_cert_chain keyfile 1', c.load_cert_chain, kc, 1)
case('load_cert_chain keyfile missing', c.load_cert_chain, kc, os.path.join(base, 'nonexistent.pem'))
case('load_cert_chain ok', c.load_cert_chain, kc)
case('load_cert_chain ok kw', c.load_cert_chain, certfile=kc, keyfile=kc, password=None)
case('load_cert_chain password 1', c.load_cert_chain, kc, None, 1)
case('load_cert_chain password str', c.load_cert_chain, kc, None, 'x')
case('load_cert_chain password bytes', c.load_cert_chain, kc, None, b'x')
case('load_cert_chain password callable', c.load_cert_chain, kc, None, lambda: 1)
case('load_cert_chain password []', c.load_cert_chain, kc, None, [])
case('load_cert_chain pathlike', c.load_cert_chain, __import__('pathlib').Path(kc))
case('load_cert_chain nul', c.load_cert_chain, 'a\0b')
enc = os.path.join(base, 'keycert.passwd.pem')
if os.path.exists(enc):
    case('load_cert_chain enc right', c.load_cert_chain, enc, None, 'somepass')
    case('load_cert_chain enc right bytes', c.load_cert_chain, enc, None, b'somepass')
    case('load_cert_chain enc right callable', c.load_cert_chain, enc, None, lambda: 'somepass')
    case('load_cert_chain enc bad', c.load_cert_chain, enc, None, 'bad')
    case('load_cert_chain enc callable int', c.load_cert_chain, enc, None, lambda: 1)
    case('load_cert_chain enc callable raises', c.load_cert_chain, enc, None, lambda: 1/0)
    case('load_cert_chain enc long', c.load_cert_chain, enc, None, 'x' * 2000)
    case('load_cert_chain enc callable long', c.load_cert_chain, enc, None, lambda: b'x' * 2000)
    case('load_cert_chain plain with bad pw type', c.load_cert_chain, kc, None, lambda: 1)
dh = os.path.join(base, 'ffdh3072.pem')
case('load_dh_params missing', c.load_dh_params, os.path.join(base, 'nonexistent.pem'))
case('load_dh_params 1', c.load_dh_params, 1)
case('load_dh_params nul', c.load_dh_params, 'a\0b')
case('load_dh_params nodh', c.load_dh_params, kc)
if os.path.exists(dh):
    case('load_dh_params ok', c.load_dh_params, dh)
    case('load_dh_params ok bytes', c.load_dh_params, os.fsencode(dh))

# wrap
c = new_ctx()
sc = new_ctx(_ssl.PROTOCOL_TLS_SERVER)
def wb(ctx, *a, **k):
    return ctx._wrap_bio(_ssl.MemoryBIO(), _ssl.MemoryBIO(), *a, **k)
class W: pass
class Wref:
    __slots__ = ()
for label, f in (
    ('server on client ctx', lambda: wb(c, True)),
    ('client on server ctx', lambda: wb(sc, False)),
    ('host empty', lambda: wb(c, False, '')),
    ('host dot', lambda: wb(c, False, '.example.com')),
    ('host unicode', lambda: wb(c, False, 'é')),
    ('host nul', lambda: wb(c, False, 'a\0b')),
    ('host int', lambda: wb(c, False, 1)),
    ('host bytes', lambda: wb(c, False, b'x')),
    ('host ok', lambda: wb(c, False, 'example.com').server_hostname),
    ('host ip', lambda: wb(c, False, '127.0.0.1').server_hostname),
    ('host kw', lambda: wb(c, False, server_hostname='example.com').server_hostname),
    ('host empty server-side first', lambda: wb(c, True, '')),
    ('owner int', lambda: wb(c, False, None, 1)),
    ('owner obj', lambda: wb(c, False, None, W())),
    ('owner obj is', lambda: (lambda o: wb(c, False, None, o).owner is o)(W())),
    ('owner slots', lambda: wb(c, False, None, Wref())),
    ('owner kw', lambda: (lambda o: wb(c, False, owner=o).owner is o)(W())),
    ('owner None', lambda: wb(c, False, None, None).owner),
    ('session 1', lambda: wb(c, False, None, None, 1)),
    ('session kw 1', lambda: wb(c, False, session=1)),
    ('session other ctx', lambda: wb(new_ctx(), False, session=session)),
    ('session server', lambda: wb(sc, True, session=session)),
    ('session server other ctx', lambda: wb(new_ctx(_ssl.PROTOCOL_TLS_SERVER), True, session=session)),
    ('incoming wrong', lambda: c._wrap_bio(1, _ssl.MemoryBIO(), False)),
    ('outgoing wrong', lambda: c._wrap_bio(_ssl.MemoryBIO(), None, False)),
    ('incoming None', lambda: c._wrap_bio(None, _ssl.MemoryBIO(), False)),
    ('server_side object', lambda: wb(c, [])),
    ('wrap_socket socket', lambda: c._wrap_socket(sk, False)),
    ('wrap_socket socket host', lambda: c._wrap_socket(sk, False, 'example.com').server_hostname),
    ('wrap_socket socket server on client', lambda: c._wrap_socket(sk, True)),
    ('wrap_socket 1', lambda: c._wrap_socket(1, False)),
    ('wrap_socket None', lambda: c._wrap_socket(None, False)),
    ('wrap_socket kw', lambda: c._wrap_socket(sock=sk, server_side=False)),
    ('wrap_socket host empty', lambda: c._wrap_socket(sk, False, '')),
    ('wrap_socket owner 1', lambda: c._wrap_socket(sk, False, None, owner=1)),
    ('wrap_socket owner positional', lambda: c._wrap_socket(sk, False, None, 1)),
):
    case('wrap ' + label, lambda f=f: (lambda r: r if not isinstance(r, _ssl._SSLContext) else r)(f()))

# socket attributes
hc, hs = handshaken()
cs = new_sock()
case('sock context get', lambda: type(cs.context).__name__)
case('sock context set 1', setattr, cs, 'context', 1)
case('sock context set None', setattr, cs, 'context', None)
case('sock context set ctx', lambda: setattr(cs, 'context', new_ctx()))
case('sock owner set 1', setattr, cs, 'owner', 1)
case('sock owner set None', setattr, cs, 'owner', None)
case('sock owner set obj', lambda: (lambda o: (setattr(cs, 'owner', o), cs.owner is o)[1])(W()))
case('sock server_side set', setattr, cs, 'server_side', True)
case('sock server_hostname set', setattr, cs, 'server_hostname', 'x')
case('sock session_reused set', setattr, cs, 'session_reused', 1)
case('sock session set 1', setattr, cs, 'session', 1)
case('sock session set None', setattr, cs, 'session', None)
case('sock session set other ctx', setattr, cs, 'session', session)
case('client session set after handshake (other ctx first)', setattr, hc, 'session', session)
case('server session set', setattr, hs, 'session', session)
case('server session set 1', setattr, hs, 'session', 1)
case('sock session get none', lambda: new_sock().session)
case('sock session get', lambda: type(hc.session).__name__)
case('sock session_reused', lambda: (hc.session_reused, hs.session_reused))
case('client session same ctx after handshake', lambda: setattr(hc, 'session', hc.session))
case('sock session set after handshake 2', lambda: setattr(hc, 'session', _ssl.SSLSession) )
case('sock getpeercert early', cs.getpeercert)
case('sock getpeercert early binary', cs.getpeercert, True)
case('sock getpeercert', lambda: hc.getpeercert())
case('sock getpeercert binary', lambda: type(hc.getpeercert(True)).__name__)
case('sock getpeercert server', lambda: hs.getpeercert())
case('sock getpeercert 1', lambda: hc.getpeercert(1))
case('sock getpeercert []', lambda: type(hc.getpeercert([])).__name__)
# tls-unique of a TLS 1.3 connection: crypto/tls has no ConnectionState.TLSUnique for TLS 1.3,
# so the value is only compared for the arguments that are refused.
case('sock get_channel_binding x', hc.get_channel_binding, 'x')
case('sock get_channel_binding 1', hc.get_channel_binding, 1)
case('sock get_channel_binding nul', hc.get_channel_binding, 'a\0b')
case('sock get_channel_binding tls-server-end-point', hc.get_channel_binding, 'tls-server-end-point')
case('sock cipher early', cs.cipher)
case('sock version early', cs.version)
case('sock version', lambda: hc.version())
case('sock pending', hc.pending)
case('sock shared_ciphers client', hc.shared_ciphers)
case('sock selected_alpn', hc.selected_alpn_protocol)
case('sock compression', hc.compression)
case('sock read neg', hc.read, -1)
case('sock read neg buffer', lambda: hc.read(-1, bytearray(4)))
case('sock read float', hc.read, 1.5)
case('sock read zero', hc.read, 0)
case('sock read 0 buffer', lambda: hc.read(0, bytearray(0)))
case('sock read bytes buffer', hc.read, 1, b'xxxx')
case('sock read str buffer', hc.read, 1, 'xxxx')
case('sock read 1 2 3', hc.read, 1, bytearray(1), 3)
case('sock read None', hc.read, None)
case('sock read huge', hc.read, 2**70)
case('sock read nodata', hc.read, 10)
case('sock write str', hc.write, 'x')
case('sock write int', hc.write, 1)
case('sock write bytes', hc.write, b'hello')
case('sock write bytearray', hc.write, bytearray(b'hello'))
case('sock write memoryview', hc.write, memoryview(b'hello'))
case('sock write empty', hc.write, b'')
case('sock server read', lambda: (hs.read(100)))
case('sock verify_client_post_handshake early', lambda: type(cs.verify_client_post_handshake).__name__)
case('sock get_verified_chain', lambda: type(hc.get_verified_chain()).__name__)
case('sock get_unverified_chain', lambda: len(hc.get_unverified_chain()))
case('sock get_unverified_chain early', cs.get_unverified_chain)
case('sock server get_unverified_chain', lambda: hs.get_unverified_chain())
case('sock shutdown early', cs.shutdown)

# Certificate and SSLSession
case('cert repr', lambda: re.sub(r'0x[0-9a-f]+', '0x', repr(cert)))
case('cert public_bytes', lambda: cert.public_bytes()[:30])
case('cert public_bytes PEM', lambda: cert.public_bytes(_ssl.ENCODING_PEM)[:30])
case('cert public_bytes DER', lambda: cert.public_bytes(_ssl.ENCODING_DER)[:4])
case('cert public_bytes AUX', lambda: cert.public_bytes(0x101)[:40])
case('cert public_bytes AUX same len', lambda: len(cert.public_bytes(0x101)) - len(cert.public_bytes(1)))
case('cert public_bytes 3', cert.public_bytes, 3)
case('cert public_bytes 0', cert.public_bytes, 0)
case('cert public_bytes x', cert.public_bytes, 'x')
case('cert public_bytes kw', lambda: cert.public_bytes(format=2)[:4])
case('cert public_bytes kw bad', cert.public_bytes, fmt=2)
case('cert public_bytes 2 args', cert.public_bytes, 1, 2)
case('cert public_bytes huge', cert.public_bytes, 2**70)
case('cert eq self', lambda: cert == cert)
case('cert eq other', lambda: cert == hc.get_unverified_chain()[0])
case('cert eq obj', lambda: cert == 1)
case('cert lt', lambda: cert < cert)
case('cert ne', lambda: cert != cert)
case('cert hash type', lambda: type(hash(cert)).__name__)
case('cert get_info', lambda: sorted(cert.get_info()))
case('cert get_info values', lambda: {k: v for k, v in cert.get_info().items() if k in ('version', 'serialNumber', 'notBefore', 'notAfter', 'subject', 'issuer')})
case('session eq self', lambda: session == session)
case('session eq other', lambda: session == hc.session)
case('session ne', lambda: session != session)
case('session lt', lambda: session < session)
case('session eq obj', lambda: session == 1)
case('session hash', lambda: type(hash(session)).__name__)
case('session attrs', lambda: (type(session.id).__name__, type(session.time).__name__, type(session.timeout).__name__, type(session.ticket_lifetime_hint).__name__, type(session.has_ticket).__name__))
case('session attr set', setattr, session, 'time', 1)
sk.close()
`

func TestSSLSurfaceSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslIntrospectPrelude+sslIntrospectSurface)
}

func TestSSLSemanticsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslIntrospectPrelude+sslIntrospectSemantics)
}
