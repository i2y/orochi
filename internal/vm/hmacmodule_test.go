package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// needsHmacBlake2 skips a test of HMAC with BLAKE2 where CPython has none: on
// x86-64 its _hmac asks for the vectorized variants, which its build leaves out
// of Hacl_Streaming_HMAC.c, and raises ValueError.
func needsHmacBlake2(t *testing.T) {
	t.Helper()
	cpytest.Needs(t, "import _hmac; _hmac.new(b'k', digestmod='blake2s'); _hmac.new(b'k', digestmod='blake2b')", "HMAC with BLAKE2")
}

// TestHmacModule compares the module _hmac (hmacmodule.go) with CPython's:
// every digest over keys and messages around the block sizes, the streaming
// interface, its copies, and the errors of the arguments.
func TestHmacModule(t *testing.T) {
	needsHmacBlake2(t)
	checkSameAsCPython(t, `
import _hmac, array

def show(label, f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
        print(label, repr(r))
    except BaseException as e:
        print(label, type(e).__name__, type(e).__module__, e)

DATA = bytes(i * 7 % 256 for i in range(5000))
NAMES = ['md5', 'sha1', 'sha224', 'sha256', 'sha384', 'sha512',
         'sha2_224', 'sha2_256', 'sha2_384', 'sha2_512',
         'sha3_224', 'sha3_256', 'sha3_384', 'sha3_512',
         'blake2s', 'blake2b', 'blake2s_32', 'blake2b_32', 'MD5', 'Sha2_256', 'BLAKE2B']
SIZES = [0, 1, 16, 63, 64, 65, 71, 72, 73, 103, 104, 105, 127, 128, 129,
         135, 136, 137, 143, 144, 145, 1000]
for name in NAMES:
    h = _hmac.new(b'k', digestmod=name)
    print(name, h.name, h.block_size, h.digest_size, repr(h).split(' @ ')[0], h.__sizeof__())
    for k in SIZES:
        for m in (0, 1, 64, 127, 128, 129, 2048, 2049, 5000):
            h = _hmac.new(DATA[:k], DATA[:m], name)
            one = _hmac.compute_digest(DATA[:k], DATA[:m], name)
            s = _hmac.new(DATA[:k], digestmod=name)
            s.update(DATA[:m // 3])
            c = s.copy()
            s.update(msg=DATA[m // 3:m])
            assert h.digest() == one == s.digest() == s.digest(), (name, k, m)
            assert h.hexdigest() == one.hex()
            assert c.digest() == _hmac.compute_digest(DATA[:k], DATA[:m // 3], name)
            assert type(c) is _hmac.HMAC and c.name == h.name
            if m in (0, 129, 5000):
                print(k, m, h.hexdigest())

functions = [n for n in dir(_hmac) if n.startswith('compute_')]
print(functions)
for n in functions:
    f = getattr(_hmac, n)
    print(n, f.__doc__, f.__text_signature__, f.__name__, f.__module__)
    if n != 'compute_digest':
        print(f(b'key', b'message').hex(), f(bytearray(200), memoryview(DATA)).hex())
        show(n, f)
        show(n, f, b'a')
        show(n, f, b'a', b'b', b'c')
        show(n, f, b'a', msg=b'b')
        show(n, f, 'a', b'b')
        show(n, f, b'a', None)

for name in ('sha512_256', 'shake_128', 'nope', '', 'md5\0', 'MD5\0x', '\0', 'm\xe9', 'sha-256',
             '\ud800', b'md5', None, 5, print.__class__):
    show(('new', name), lambda: _hmac.new(b'k', b'm', name).hexdigest())
    show(('compute', name), lambda: _hmac.compute_digest(b'k', b'm', name).hex())

class S(str):
    def lower(self):
        print('lower')
        return result
for result in ('md5', 'x', 'MD5', '\udc00', 5):
    print(ascii(result))
    show('S', lambda: _hmac.new(b'', digestmod=S('MD5')).name)
class R(str):
    def lower(self): 1/0
show('R', lambda: _hmac.new(b'', digestmod=R('MD5')).name)
show('R', lambda: _hmac.new(b'', digestmod=R('md5')).name)

show('no args', _hmac.new)
show('no digestmod', _hmac.new, b'k')
show('no digestmod', _hmac.new, b'k', b'm')
show('digestmod None', _hmac.new, b'k', b'm', None)
show('4 args', _hmac.new, b'k', b'm', 'md5', 1)
show('bad keyword', _hmac.new, b'k', x=1)
show('str key', _hmac.new, 'k', digestmod='md5')
show('None key', _hmac.new, None, digestmod='md5')
show('str msg', _hmac.new, b'k', 'm', 'md5')
show('int msg', _hmac.new, b'k', 3, 'md5')
show('array', lambda: _hmac.new(array.array('i', [1, 2]), array.array('d', [1.5]), 'md5').hexdigest())
show('2-d', lambda: _hmac.new(b'k', memoryview(bytes(4)).cast('B', [2, 2]), 'md5').hexdigest())
show('strided', lambda: _hmac.new(b'k', memoryview(bytes(4))[::2], 'md5').hexdigest())
show('None msg', lambda: _hmac.new(b'k', None, 'md5').hexdigest())
show('keywords', lambda: _hmac.new(key=b'k', msg=b'm', digestmod='md5').hexdigest())
show('compute keywords', lambda: _hmac.compute_digest(key=b'k', msg=b'm', digest='md5').hex())
show('compute no digest', _hmac.compute_digest, b'k', b'm')

h = _hmac.new(b'k', digestmod='md5')
show('update', h.update)
show('update', h.update, b'a', b'b')
show('update', h.update, 'a')
show('update', h.update, None)
show('update', h.update, data=b'a')
show('update', h.update, bytearray(b'abc'))
show('copy', h.copy, 1)
show('copy', h.copy, x=1)
show('digest', h.digest, 1)
show('name', setattr, h, 'name', 'x')
show('attribute', setattr, h, 'x', 1)
show('type', _hmac.HMAC)
show('subclass', type, 'T', (_hmac.HMAC,), {})
show('type attribute', setattr, _hmac.HMAC, 'x', 1)
print(_hmac.HMAC, _hmac.HMAC.__name__, _hmac.HMAC.__module__, _hmac.HMAC.__doc__, _hmac.HMAC.__basicsize__)
for n in ('copy', 'update', 'digest', 'hexdigest'):
    f = getattr(_hmac.HMAC, n)
    print(n, f.__doc__, f.__text_signature__)
print(_hmac.new.__doc__, _hmac.new.__text_signature__)
print(_hmac.UnknownHashError, _hmac.UnknownHashError.__mro__, _hmac._GIL_MINSIZE, _hmac.__doc__)
print([n for n in dir(_hmac) if not n.startswith('__')])
`)
}

// TestHmacWithoutHashlib runs hmac and its use of _hmac: BLAKE2, which it
// asks _hmac for, and every digest once _hashlib is missing.
func TestHmacWithoutHashlib(t *testing.T) {
	needsHmacBlake2(t)
	checkSameAsCPython(t, `
import sys
import hashlib, hmac
print(hmac.new(b'k', b'm', 'blake2s').hexdigest(), hmac.digest(b'k', b'm', 'blake2b').hex())
print(hmac.new(b'k', b'm', hashlib.blake2b).hexdigest())
for m in ('hashlib', 'hmac'):
    del sys.modules[m]
sys.modules['_hashlib'] = None
import hashlib, hmac
for name in ('md5', 'sha1', 'sha256', 'sha3_512', 'blake2b', 'sha512_256', 'shake_128', 'x'):
    try:
        h = hmac.new(b'k' * 200, b'm', name)
        c = h.copy()
        c.update(b'n' * 5000)
        print(h.name, h.digest_size, h.block_size, h.hexdigest(), c.hexdigest())
        print(hmac.digest(b'k', b'm', name).hex())
    except Exception as e:
        print(name, type(e).__name__, e)
`)
}

// TestHmacModuleThreads updates one object from threads, with messages for
// which update releases the GIL.
func TestHmacModuleThreads(t *testing.T) {
	needsHmacBlake2(t)
	checkSameAsCPython(t, `
import _hmac, threading
h = _hmac.new(b'k', digestmod='blake2b')
def work():
    for _ in range(50):
        h.update(b'x' * 4000)
        h.copy().digest()
        h.update(b'x' * 10)
threads = [threading.Thread(target=work) for _ in range(4)]
for t in threads: t.start()
for t in threads: t.join()
print(h.hexdigest() == _hmac.compute_digest(b'k', b'x' * (4010 * 200), 'blake2b'), h.hexdigest())
`)
}
