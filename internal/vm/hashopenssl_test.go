package vm

// Tests of hashopenssl.go (_hashlib) and scrypt.go: Python programs that use
// _hashlib run with orochi and with CPython 3.14 (built with OpenSSL 3),
// whose outputs must be the same. The programs use only the digests that
// both have (the digests of CPython's OpenSSL that Go lacks are not
// compared).

import (
	"strings"
	"testing"
)

// checkHashopensslProgram runs src with orochi and with CPython 3.14 and
// fails the test when their standard output or error differ. src may use
// REF_OPENSSL, the version of the reference's OpenSSL (refLibsPrelude).
func checkHashopensslProgram(t *testing.T, src string) {
	t.Helper()
	if !hashlibStartupImports() {
		t.Skip("the start-up does not install the import system")
	}
	checkSameAsCPython(t, refLibsPrelude(t)+src)
}

// hashopensslPrelude imports _hashlib as H and defines show(label, f), which
// prints repr(f()), or the type and message of the exception f raises, with
// the addresses in reprs masked (" @ 0x?", " at 0x?"); NAMES, the digests of fixed
// length; XOFS, the others; DATA, bytes of every value; and SIZES, lengths
// around the block sizes of the digests (64, 72, 104, 128, 136, 144, 168)
// and HASHLIB_GIL_MINSIZE (2048).
const hashopensslPrelude = `import _hashlib as H

def mask(s):
    for marker in (' @ 0x', ' at 0x'):
        out = []
        i = 0
        while True:
            j = s.find(marker, i)
            if j < 0:
                out.append(s[i:])
                break
            k = j + len(marker)
            while k < len(s) and s[k] in '0123456789abcdef':
                k += 1
            out.append(s[i:j] + marker + '?')
            i = k
        s = ''.join(out)
    return s

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(mask(label), '->', type(e).__name__ + ':', mask(str(e)))
    else:
        print(mask(label), '->', mask(repr(r)))

NAMES = ['md5', 'sha1', 'sha224', 'sha256', 'sha384', 'sha512', 'sha512_224',
         'sha512_256', 'sha3_224', 'sha3_256', 'sha3_384', 'sha3_512']
XOFS = ['shake_128', 'shake_256']
DATA = bytes(range(256)) * 520
SIZES = (0, 1, 3, 55, 56, 63, 64, 65, 71, 72, 73, 103, 104, 105, 111, 112,
         119, 120, 127, 128, 129, 135, 136, 137, 143, 144, 145, 167, 168, 169,
         255, 256, 257, 1000, 2047, 2048, 2049, 4096, 10000, 133120)
`

// TestHashopensslModule compares the module, its types, functions,
// docstrings and text signatures.
func TestHashopensslModule(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
print(H.__name__, repr(H.__doc__), [n for n in dir(H) if n != '__file__'])
print(H._GIL_MINSIZE, H.get_fips_mode(), type(H._constructors).__name__, type(H.openssl_md_meth_names).__name__)
print(sorted(H.openssl_md_meth_names & set(NAMES + XOFS)) == sorted(NAMES + XOFS))
print({mask(repr(k)): v for k, v in H._constructors.items()})
for n in sorted(dir(H)):
    f = getattr(H, n)
    if callable(f) and not isinstance(f, type):
        print(n, type(f).__name__, repr(f.__doc__), repr(f.__text_signature__), f.__module__, f.__qualname__)
print(H.UnsupportedDigestmodError, H.UnsupportedDigestmodError.__mro__, H.UnsupportedDigestmodError.__module__)
for tp in (H.HASH, H.HASHXOF, H.HMAC):
    print(tp, tp.__name__, tp.__qualname__, tp.__module__, tp.__mro__)
    print(repr(tp.__doc__), repr(tp.__text_signature__))
    print(tp.__basicsize__, tp.__itemsize__, tp.__weakrefoffset__, tp.__dictoffset__)
    # orochi: the types are static types: their flags lack
    # Py_TPFLAGS_HEAPTYPE (1 << 9) and have _Py_TPFLAGS_STATIC_BUILTIN
    # (1 << 1), and their dicts lack the __module__ of CPython's heap types.
    print(hex(tp.__flags__ & ~(1 << 9 | 1 << 1)), tp.__flags__ & (1 << 10) != 0, tp.__hash__ is object.__hash__)
    print(sorted(k for k in tp.__dict__ if k != '__module__'))
    for name in sorted(tp.__dict__):
        if name.startswith('__'):
            continue
        m = tp.__dict__[name]
        print(' ', name, type(m).__name__, repr(getattr(m, '__doc__', '?')), repr(getattr(m, '__text_signature__', '?')))
show('HASH()', lambda: H.HASH())
show('HASHXOF()', lambda: H.HASHXOF())
show('HMAC()', lambda: H.HMAC())
show('HASH.__new__(HASH)', lambda: H.HASH.__new__(H.HASH))
class S(H.HASH): pass
show('subclass instance', lambda: S())
try:
    class S2(H.HMAC): pass
except TypeError as e:
    print(type(e).__name__, e)
try:
    H.HASH.x = 1
except TypeError as e:
    print(type(e).__name__, e)
show('HASH.digest(1)', lambda: H.HASH.digest(1))
show('HASHXOF.digest(sha256)', lambda: H.HASHXOF.digest(H.new('sha256'), 3))
# OpenSSL 3.4 took away the default length of SHAKE-128 and SHAKE-256,
# which OpenSSL 3.0 to 3.3 give 16 and 32 bytes.
if REF_OPENSSL >= (3, 4):
    show('HASH.digest(shake)', lambda: H.HASH.digest(H.new('shake_128')))
    show('HASH.hexdigest(shake)', lambda: H.HASH.hexdigest(H.new('shake_128')))
    show('HASH.digest_size(shake)', lambda: H.HASH.digest_size.__get__(H.new('shake_128')))
show('HASH.copy(shake)', lambda: type(H.HASH.copy(H.new('shake_128'))))
show('setattr', lambda: setattr(H.new('md5'), 'name', 'x'))
show('setattr', lambda: setattr(H.hmac_new(b'k', b'', 'md5'), 'digest_size', 1))
import pickle, copy
show('pickle HASH', lambda: pickle.dumps(H.new('md5')))
show('pickle HMAC', lambda: pickle.dumps(H.hmac_new(b'k', b'', 'md5')))
show('copy.copy HASH', lambda: copy.copy(H.new('md5')).hexdigest())
show('copy.deepcopy HMAC', lambda: copy.deepcopy(H.hmac_new(b'k', b'', 'md5')).hexdigest())
`)
}

// TestHashopensslDigests compares the digests, their attributes and the
// results of update, digest, hexdigest and copy for many lengths.
func TestHashopensslDigests(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
for name in NAMES:
    f = getattr(H, 'openssl_' + name)
    h = f()
    print(name, h.name, h.digest_size, h.block_size, type(h) is H.HASH, mask(repr(h)))
    for n in SIZES:
        d = DATA[:n]
        h = H.new(name, d)
        assert h.digest().hex() == h.hexdigest()
        assert f(d).digest() == h.digest() == H.new(name, data=d).digest() == f(data=d).digest()
        assert f(string=d).digest() == h.digest()
        assert H.new(name, string=d).digest() == h.digest()
        e = H.new(name)
        e.update(d[:n // 2])
        e.update(d[n // 2:])
        assert e.digest() == h.digest()
        print(name, n, h.hexdigest())
    h = f(b'abc')
    a = h.hexdigest()
    h.digest()
    print(name, 'unchanged', h.hexdigest() == a)
    h.update(b'def')
    c = h.copy()
    h.update(b'g')
    print(name, 'copy', c.hexdigest() == f(b'abcdef').hexdigest(), h.hexdigest() == f(b'abcdefg').hexdigest(),
          type(c) is type(h), c is not h)
    for src in (bytearray(b'abc'), memoryview(b'abc'), memoryview(bytearray(b'abc')), memoryview(b'xabc')[1:],
                __import__('array').array('B', b'abc'), __import__('array').array('i', [1, 2])):
        print(name, type(src).__name__, f(src).hexdigest())
    # a hash of a large object: updates of 2048 bytes and more release the GIL
    big = DATA * 4
    h = f(big)
    h2 = f()
    h2.update(big)
    h3 = f()
    for i in range(0, len(big), 3000):
        h3.update(big[i:i + 3000])
    print(name, 'big', h.hexdigest() == h2.hexdigest() == h3.hexdigest(), h.hexdigest())
    h.update(big)
    print(name, 'big update', h.hexdigest())
    h = f(DATA[:3000])
    print(name, 'copy after big', h.copy().hexdigest() == h.hexdigest())
`)
}

// TestHashopensslXOF compares the SHAKE objects.
func TestHashopensslXOF(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
for name in XOFS:
    f = getattr(H, 'openssl_' + name)
    h = f(b'abc')
    print(name, h.name, h.digest_size, h.block_size, type(h) is H.HASHXOF, isinstance(h, H.HASH), mask(repr(h)))
    for n in (0, 1, 135, 136, 137, 167, 168, 169, 5000):
        h = f(DATA[:n])
        for length in (0, 1, 2, 31, 32, 33, 64, 135, 136, 137, 167, 168, 169, 336, 1000):
            d = h.digest(length)
            assert len(d) == length
            assert h.hexdigest(length) == d.hex()
            assert h.digest(length=length) == d
            assert h.hexdigest(length=length) == d.hex()
            print(name, n, length, d.hex())
        long = h.digest(100000)
        print(name, n, 'long', long[-32:].hex(), long[:1000] == h.digest(1000))
    h = f(b'abc')
    a = h.digest(10)
    h.digest(500)
    print(name, 'unchanged', h.digest(10) == a, h.digest(5) == a[:5])
    h.update(b'def')
    print(name, 'update after digest', h.digest(20) == f(b'abcdef').digest(20))
    c = h.copy()
    h.update(b'g')
    print(name, 'copy', type(c).__name__, c.digest(20) == f(b'abcdef').digest(20), h.digest(20) == f(b'abcdefg').digest(20))
    show(name + '.digest()', lambda: h.digest())
    show(name + '.hexdigest()', lambda: h.hexdigest())
    show(name + '.digest(-1)', lambda: h.digest(-1))
    show(name + '.hexdigest(-1)', lambda: h.hexdigest(-1))
    show(name + '.digest(2 ** 63)', lambda: h.digest(2 ** 63))
    show(name + '.hexdigest(2 ** 63)', lambda: h.hexdigest(2 ** 63))
    show(name + ".digest('a')", lambda: h.digest('a'))
    show(name + '.digest(1.5)', lambda: h.digest(1.5))
    show(name + '.digest(None)', lambda: h.digest(None))
    show(name + '.digest(True)', lambda: h.digest(True))
    show(name + '.digest(1, 2)', lambda: h.digest(1, 2))
    show(name + '.digest(length=1, x=2)', lambda: h.digest(length=1, x=2))
    show(name + '.hexdigest()', lambda: h.hexdigest())
    show(name + '.hexdigest(1, 2)', lambda: h.hexdigest(1, 2))
    class I:
        def __index__(self): return 3
    show(name + '.digest(index)', lambda: h.digest(I()))
    show(name + '.hexdigest(index)', lambda: h.hexdigest(I()))
`)
}

// TestHashopensslNames compares the names that new() and the other functions
// resolve to digests, and the errors for the others.
func TestHashopensslNames(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
names = ['md5', 'MD5', 'Md5', 'sha1', 'SHA1', 'sha-1', 'SHA-1', 'ssl3-md5', 'SSL3-MD5', 'ssl3-sha1',
         'sha224', 'SHA224', 'sha-224', 'sha2-224', 'SHA2-224', 'sha256', 'SHA256', 'Sha256', 'sha-256', 'SHA-256',
         'sha2-256', 'sha384', 'SHA384', 'sha-384', 'sha2-384', 'sha512', 'SHA512', 'sha-512', 'sha2-512',
         'sha512_224', 'SHA512_224', 'sha512-224', 'sha-512/224', 'SHA2-512/224', 'SHA512/224', 'sha512/224',
         'sha512_256', 'SHA512_256', 'Sha512_256', 'sha512-256', 'SHA-512/256', 'sha2-512/256',
         'sha3_224', 'SHA3_224', 'sha3-224', 'SHA3-224', 'sha3_256', 'sha3-256', 'sha3_384', 'sha3-384',
         'sha3_512', 'sha3-512', 'shake_128', 'SHAKE_128', 'shake128', 'SHAKE128', 'shake-128', 'SHAKE-128',
         'shake_256', 'shake256', 'SHAKE-256', 'SHAKE_256',
         '1.2.840.113549.2.5', '1.3.14.3.2.26', '2.16.840.1.101.3.4.2.1', '2.16.840.1.101.3.4.2.2',
         '2.16.840.1.101.3.4.2.3', '2.16.840.1.101.3.4.2.4', '2.16.840.1.101.3.4.2.5', '2.16.840.1.101.3.4.2.6',
         '2.16.840.1.101.3.4.2.7', '2.16.840.1.101.3.4.2.8', '2.16.840.1.101.3.4.2.9', '2.16.840.1.101.3.4.2.10',
         '2.16.840.1.101.3.4.2.11', '2.16.840.1.101.3.4.2.12', '2.16.840.1.101.3.4.2.13',
         ' sha256', 'sha256\t', '\tsha256', 'sha256\n', 'sha256:', 'sha256:md5',
         'id-sha256', 'sha256WithRSAEncryption', 'RSA-SHA256', 'foo', '', ' ', 'sha', 'sha2', 'SHA3_256',
         'md4', 'md2', 'whirlpool', 'mdc2', 'é', '\ud800', 'sha256é']
# OpenSSL 3.4 came to find a name with trailing spaces as the name without
# them; OpenSSL 3.0 to 3.3 find none.
if REF_OPENSSL >= (3, 4):
    names += ['sha256 ', 'sha256  ', 'SHA-256 ', 'SHA3-512 ']
def xof(n):
    try:
        return type(H.new(n)).__name__ == 'HASHXOF'
    except Exception:
        return False
for n in names:
    def f():
        h = H.new(n, b'abc')
        return (h.name, type(h).__name__, h.digest_size, h.block_size, h.digest(16 if h.digest_size == 0 else None).hex())
    show('new(%a)' % n, f)
    show('hmac_new(%a)' % n, lambda: H.hmac_new(b'k', b'abc', n).hexdigest())
    show('hmac_digest(%a)' % n, lambda: H.hmac_digest(b'k', b'abc', n).hex())
    # OpenSSL 3.4's PBKDF2 refuses the XOFs (xof digests not allowed).
    if REF_OPENSSL >= (3, 4) or not xof(n):
        show('pbkdf2_hmac(%a)' % n, lambda: H.pbkdf2_hmac(n, b'p', b's', 2, 10).hex())
show('new(NUL)', lambda: H.new('sha256\x00'))
show('hmac_new(NUL)', lambda: H.hmac_new(b'k', b'abc', 'sha256\x00junk').hexdigest())
show('hmac_new(NUL)', lambda: H.hmac_new(b'k', b'abc', 'md5\x00').hexdigest())
show('hmac_digest(NUL)', lambda: H.hmac_digest(b'k', b'abc', '\x00sha256'))
show('pbkdf2_hmac(NUL)', lambda: H.pbkdf2_hmac('sha256\x00', b'p', b's', 2))
for n in ('md5', 'sha1', 'sha224', 'sha256', 'sha384', 'sha512', 'sha3_224', 'sha3_256', 'sha3_384', 'sha3_512', 'shake_128', 'shake_256'):
    f = getattr(H, 'openssl_' + n)
    print(n, f.__doc__ == f.__doc__, f.__name__, repr(f.__text_signature__), H._constructors[f])
`)
}

// TestHashopensslArguments compares the argument handling of the
// constructors and new().
func TestHashopensslArguments(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
fs = [H.openssl_md5, H.openssl_sha256, H.openssl_sha3_256, H.openssl_shake_128]
for f in fs:
    n = f.__name__
    show(n + '()', lambda: f().hexdigest() if f is not H.openssl_shake_128 else f().hexdigest(4))
    show(n + '(str)', lambda: f('x'))
    show(n + '(string=str)', lambda: f(string='x'))
    show(n + '(data=str)', lambda: f(data='x'))
    show(n + '(None)', lambda: f(None))
    show(n + '(data=None)', lambda: f(data=None))
    show(n + '(string=None)', lambda: f(string=None))
    show(n + '(1)', lambda: f(1))
    show(n + '(data, string)', lambda: f(b'a', string=b'b'))
    show(n + '(data=, string=)', lambda: f(data=b'a', string=b'b'))
    show(n + '(string=b)', lambda: f(string=b'abc').name)
    show(n + '(a, b)', lambda: f(b'a', b'b'))
    show(n + '(foo=)', lambda: f(b'a', foo=1))
    show(n + '(usedforsecurity=0)', lambda: f(b'a', usedforsecurity=0).name)
    show(n + '(usedforsecurity=False)', lambda: f(usedforsecurity=False).name)
    show(n + '(usedforsecurity=[])', lambda: f(usedforsecurity=[]).name)
    show(n + '(usedforsecurity=Err)', lambda: f(usedforsecurity=type('E', (), {'__bool__': lambda s: 1 / 0})()))
    show(n + '(memoryview 2d)', lambda: f(memoryview(bytearray(4)).cast('B', (2, 2))))
    show(n + '(noncontiguous)', lambda: f(memoryview(bytearray(b'abcd'))[::2]))
    show(n + '(array)', lambda: f(__import__('array').array('d', [1.5])).name)
    show(n + '(usedforsecurity=True, data)', lambda: f(usedforsecurity=True, data=b'abc').name)
    show(n + '.update(str)', lambda: f().update('x'))
    show(n + '.update()', lambda: f().update())
    show(n + '.update(a, b)', lambda: f().update(b'a', b'b'))
    show(n + '.update(obj=)', lambda: f().update(obj=b'a'))
    show(n + '.update(None)', lambda: f().update(None))
    show(n + '.update(1)', lambda: f().update(1))
    show(n + '.update(2d)', lambda: f().update(memoryview(bytearray(4)).cast('B', (2, 2))))
    show(n + '.copy(1)', lambda: f().copy(1))
    show(n + '.digest(1)', lambda: f().digest(1) if f is not H.openssl_shake_128 else 0)
    show(n + '.hexdigest(1)', lambda: f().hexdigest(1) if f is not H.openssl_shake_128 else 0)
show('new()', lambda: H.new())
show('new(1)', lambda: H.new(1))
show('new(b)', lambda: H.new(b'sha256'))
show('new(name=)', lambda: H.new(name='sha256', data=b'a').hexdigest())
show('new(data=, name=)', lambda: H.new(data=b'a', name='sha256').hexdigest())
show('new(name, data)', lambda: H.new('sha256', b'a').hexdigest())
show('new(name, str)', lambda: H.new('sha256', 'a'))
show('new(name, data, 3)', lambda: H.new('sha256', b'a', 3))
show('new(name, string=)', lambda: H.new('sha256', string=b'a').hexdigest())
show('new(name, None)', lambda: H.new('sha256', None))
show('new(name, data, string)', lambda: H.new('sha256', b'a', string=b'b'))
show('new(name, foo=)', lambda: H.new('sha256', foo=1))
show('new(name, usedforsecurity=False)', lambda: H.new('sha256', usedforsecurity=False).name)
show('new(name, usedforsecurity=0, string=)', lambda: H.new('md5', usedforsecurity=0, string=b'abc').hexdigest())
show('new(name, 1, 2)', lambda: H.new('sha256', 1, 2))
class S(str): pass
show('new(S)', lambda: H.new(S('sha256')).name)
`)
}

// TestHashopensslHMAC compares HMAC objects, hmac_new and hmac_digest.
func TestHashopensslHMAC(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
KEYS = [b'', b'k', b'key', bytes(range(63)), bytes(range(64)), bytes(range(65)), bytes(range(127)),
        bytes(range(128)), bytes(range(129)), bytes(range(143)), bytes(range(144)), bytes(range(145)),
        DATA[:200], DATA[:1000]]
for name in NAMES:
    f = getattr(H, 'openssl_' + name)
    for key in KEYS:
        for msg in (b'', b'abc', DATA[:100], DATA[:5000]):
            for dm in (name, f):
                m = H.hmac_new(key, msg, dm)
                d = m.digest()
                assert d.hex() == m.hexdigest()
                assert d == H.hmac_digest(key, msg, dm)
                assert d == H.hmac_new(key, msg, digestmod=dm).digest()
                assert d == H.hmac_new(key=key, msg=msg, digestmod=dm).digest()
                m2 = H.hmac_new(key, digestmod=dm)
                m2.update(msg[:7])
                m2.update(msg[7:])
                assert d == m2.digest()
            print(name, len(key), len(msg), d.hex())
    m = H.hmac_new(b'key', b'abc', name)
    print(name, m.name, m.digest_size, m.block_size, type(m) is H.HMAC, mask(repr(m)))
    a = m.hexdigest()
    m.digest()
    print(name, 'unchanged', m.hexdigest() == a)
    m.update(b'def')
    c = m.copy()
    m.update(b'g')
    print(name, 'copy', c.hexdigest() == H.hmac_new(b'key', b'abcdef', name).hexdigest(),
          m.hexdigest() == H.hmac_new(b'key', b'abcdefg', name).hexdigest(), type(c) is type(m), c is not m)
    # big messages release the GIL
    big = DATA * 4
    m = H.hmac_new(b'key', big, name)
    m2 = H.hmac_new(b'key', digestmod=name)
    m2.update(big)
    m3 = H.hmac_new(b'key', digestmod=name)
    for i in range(0, len(big), 3000):
        m3.update(big[i:i + 3000])
    print(name, 'big', m.hexdigest() == m2.hexdigest() == m3.hexdigest() == H.hmac_digest(b'key', big, name).hex(), m.hexdigest())
    c = m.copy()
    c.update(b'x')
    print(name, 'big copy', m.hexdigest() != c.hexdigest(), m.hexdigest() == H.hmac_new(b'key', big, name).hexdigest())
for src in (bytearray(b'abc'), memoryview(b'abc'), memoryview(bytearray(b'abc'))):
    print(type(src).__name__, H.hmac_new(src, src, 'sha256').hexdigest(), H.hmac_digest(src, src, 'sha256').hex())
show('hmac_new(key)', lambda: H.hmac_new(b'k'))
show('hmac_new(key, msg)', lambda: H.hmac_new(b'k', b'm'))
show('hmac_new(key, msg=None, digestmod=)', lambda: H.hmac_new(b'k', None, 'md5').hexdigest())
show('hmac_new(key, digestmod=None)', lambda: H.hmac_new(b'k', digestmod=None))
show('hmac_new(key, digestmod=1)', lambda: H.hmac_new(b'k', digestmod=1))
show('hmac_new(key, digestmod=[])', lambda: H.hmac_new(b'k', digestmod=[]))
show('hmac_new(key, digestmod=len)', lambda: H.hmac_new(b'k', digestmod=len))
show('hmac_new(key, digestmod=b)', lambda: H.hmac_new(b'k', digestmod=b'md5'))
show('hmac_new(key, digestmod=H.new)', lambda: H.hmac_new(b'k', digestmod=H.new))
show('hmac_new(key, digestmod=H.HASH)', lambda: H.hmac_new(b'k', digestmod=H.HASH))
show('hmac_new(key, digestmod=hashlib.sha256)', lambda: H.hmac_new(b'k', digestmod=__import__('hashlib').sha256).name)
show('hmac_new(str)', lambda: H.hmac_new('k', b'm', 'md5'))
show('hmac_new(key, str)', lambda: H.hmac_new(b'k', 'm', 'md5'))
show('hmac_new(key, 1)', lambda: H.hmac_new(b'k', 1, 'md5'))
show('hmac_new(2d)', lambda: H.hmac_new(memoryview(bytearray(4)).cast('B', (2, 2)), b'm', 'md5'))
show('hmac_new()', lambda: H.hmac_new())
show('hmac_new(foo=)', lambda: H.hmac_new(b'k', b'm', 'md5', foo=1))
show('hmac_new(a, b, c, d)', lambda: H.hmac_new(b'k', b'm', 'md5', 1))
show('hmac_digest(key, msg)', lambda: H.hmac_digest(b'k', b'm'))
show('hmac_digest(key, msg, 1)', lambda: H.hmac_digest(b'k', b'm', 1))
show('hmac_digest(str, msg, md5)', lambda: H.hmac_digest('k', b'm', 'md5'))
show('hmac_digest(key, str, md5)', lambda: H.hmac_digest(b'k', 'm', 'md5'))
show('hmac_digest(key=, msg=, digest=)', lambda: H.hmac_digest(key=b'k', msg=b'm', digest='md5').hex())
show('hmac_digest(digestmod=)', lambda: H.hmac_digest(b'k', b'm', digestmod='md5'))
show('hmac_digest(shake)', lambda: H.hmac_digest(b'k', b'm', 'shake_128'))
show('hmac_new(shake)', lambda: H.hmac_new(b'k', b'm', 'shake_256'))
show('hmac_new(openssl_shake)', lambda: H.hmac_new(b'k', b'm', H.openssl_shake_128))
m = H.hmac_new(b'k', b'm', 'md5')
show('update(str)', lambda: m.update('x'))
show('update(None)', lambda: m.update(None))
show('update()', lambda: m.update())
show('update(msg=)', lambda: m.update(msg=b'x'))
show('update(msg=, x=)', lambda: m.update(msg=b'x', x=1))
show('update(a, b)', lambda: m.update(b'x', b'y'))
show('update(2d)', lambda: m.update(memoryview(bytearray(4)).cast('B', (2, 2))))
show('digest(1)', lambda: m.digest(1))
show('hexdigest(1)', lambda: m.hexdigest(1))
show('copy(1)', lambda: m.copy(1))
`)
}

// TestHashopensslPBKDF2 compares pbkdf2_hmac.
func TestHashopensslPBKDF2(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
for name in NAMES:
    for pw, salt in ((b'', b''), (b'password', b'salt'), (b'p' * 200, b's' * 300), (bytes(range(256)), bytes(range(255)))):
        for iters in (1, 2, 5, 100):
            for dklen in (None, 1, 20, 33, 64, 100, 300):
                print(name, len(pw), len(salt), iters, dklen, H.pbkdf2_hmac(name, pw, salt, iters, dklen).hex())
print(H.pbkdf2_hmac('sha256', b'password', b'salt', 100000).hex())
print(H.pbkdf2_hmac('SHA256', b'password', b'salt', 3, dklen=10).hex(), H.pbkdf2_hmac(hash_name='sha1', password=b'password', salt=b'salt', iterations=3, dklen=10).hex())
print(H.pbkdf2_hmac('sha512', bytearray(b'pw'), memoryview(b'salt'), 7).hex())
class I:
    def __index__(self): return 3
cases = [('sha256', b'p', b's', 0), ('sha256', b'p', b's', -1), ('sha256', b'p', b's', 2**31), ('sha256', b'p', b's', 2**63), ('sha256', b'p', b's', 2**64),
         ('sha256', b'p', b's', 1.5), ('sha256', b'p', b's', '1'), ('sha256', b'p', b's', None), ('sha256', b'p', b's', I()),
         ('sha256', b'p', b's', True), ('sha256', b'p', b's', 1, 0), ('sha256', b'p', b's', 1, -1),
         ('sha256', b'p', b's', 1, 2**31), ('sha256', b'p', b's', 1, 2**63), ('sha256', b'p', b's', 1, 1.5),
         ('sha256', b'p', b's', 1, '1'), ('sha256', b'p', b's', 1, I()), ('sha256', b'p', b's', 1, True),
         ('sha256', 'p', b's', 1), ('sha256', b'p', 's', 1), ('sha256', b'p', b's'), ('sha256', b'p'),
         (b'sha256', b'p', b's', 1), (1, b'p', b's', 1), ('nope', b'p', b's', 1), ('nope', 'p', b's', 0),
         ('sha256', 'p', 's', 0), ('nope', b'p', b's', 0),
         ('shake_128', b'p', b's', 0), ('shake_128', b'p', b's', 1, 0), ('sha256', memoryview(bytearray(4)).cast('B', (2, 2)), b's', 1),
         ('sha256', b'p', b's', 1, 2, 3)]
# OpenSSL 3.4 took away the default length of SHAKE (the length of a key
# without dklen) and made PBKDF2 refuse the XOFs.
if REF_OPENSSL >= (3, 4):
    cases += [('shake_128', b'p', b's', 1), ('shake_256', b'p', b's', 1, 10)]
for args in cases:
    show('pbkdf2_hmac%r' % (args[:3] + args[3:],), lambda: H.pbkdf2_hmac(*args).hex())
show('pbkdf2_hmac(kw)', lambda: H.pbkdf2_hmac('sha256', b'p', b's', iterations=2, dklen=5).hex())
show('pbkdf2_hmac(foo=)', lambda: H.pbkdf2_hmac('sha256', b'p', b's', 2, foo=5))
show('pbkdf2_hmac(missing)', lambda: H.pbkdf2_hmac('sha256', b'p', b's', dklen=5))
show('pbkdf2_hmac(dup)', lambda: H.pbkdf2_hmac('sha256', b'p', b's', 2, iterations=5))
`)
}

// TestHashopensslScrypt compares scrypt, including OpenSSL's checks of the
// parameters.
func TestHashopensslScrypt(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
print(H.scrypt(b'', salt=b'', n=16, r=1, p=1).hex())
print(H.scrypt(b'password', salt=b'NaCl', n=1024, r=8, p=16).hex())
print(H.scrypt(b'pleaseletmein', salt=b'SodiumChloride', n=16384, r=8, p=1).hex())
for n, r, p, dklen in ((2, 1, 1, 1), (4, 2, 3, 20), (32, 3, 2, 64), (64, 8, 2, 100), (1024, 1, 1, 33), (2 ** 12, 2, 1, 129)):
    print(n, r, p, dklen, H.scrypt(b'pw', salt=b'salt', n=n, r=r, p=p, dklen=dklen).hex())
print(H.scrypt(bytearray(b'pw'), salt=memoryview(b'salt'), n=16, r=1, p=1, maxmem=2**20, dklen=7).hex())
for n, r, p, m in [(2, 0, 1, 0), (2, 1, 0, 0), (2, 0, 0, 0), (2, 1, 1, 0), (1, 1, 1, 0), (0, 1, 1, 0), (3, 1, 1, 0),
                   (2**32, 1, 1, 0), (2**63, 1, 1, 0), (2**64 - 1, 1, 1, 0), (2**64, 1, 1, 0), (2, 2**32, 1, 0),
                   (2, 2**32 - 1, 1, 0), (2, 1, 2**32, 1), (2, 1, 2**30, 0), (2, 1, 2**30 - 1, 0),
                   (2, 1, 2**30 - 1, 2**31 - 1), (2**14, 8, 1, 0), (2**14, 8, 1, 16 * 1024 * 1024),
                   (2**14, 8, 1, 2**31 - 1), (2**15, 8, 1, 0), (2**20, 8, 1, 0), (2**14, 8, 1, 2**31),
                   (2**14, 8, 1, -1), (2, 1, 1, 2**31 - 1), (2**17, 1, 1, 2**31 - 1), (2**17, 1, 1, 0),
                   (2**16, 1, 1, 0), (2**15, 1, 1, 0), (2**14, 2**20, 1, 0), (2**16, 2**14, 1, 0),
                   (4, 2**16, 1, 0), (2, 2**16, 1, 0), (2, 2**15, 1, 0), (2**15, 2, 1, 0), (2**30, 1, 1, 0),
                   (2**40, 1, 1, 2**31 - 1), (2**62, 1, 1, 2**31 - 1), (2**63, 1, 1, 2**31 - 1),
                   (2, 2**32 + 1, 2**32 + 1, 0), (2**33, 2**32, 1, 0), (2, 1, 1, 33554432), (2**18, 1, 1, 33554431),
                   (2**15, 1, 1, 33554432), (2**15, 1, 1, 32 * 1024 * 1024 + 128 * 2**15 + 129)]:
    show('scrypt(n=%d, r=%d, p=%d, maxmem=%d)' % (n, r, p, m), lambda: H.scrypt(b'p', salt=b's', n=n, r=r, p=p, maxmem=m, dklen=1).hex())
class I:
    def __index__(self): return 4
for kw in [dict(dklen=0), dict(dklen=-1), dict(dklen=2**31), dict(dklen=2**31, maxmem=0), dict(dklen=1.5), dict(dklen='1'),
           dict(dklen=I()), dict(maxmem=1.5), dict(maxmem=I()), dict(maxmem=True), dict(n=-2), dict(n=2.0), dict(n='2'),
           dict(n=None), dict(n=I()), dict(n=True), dict(r=-1), dict(r=1.0), dict(p=-1), dict(p=None), dict(n=2**64),
           dict(r=2**64), dict(p=2**64), dict(foo=1)]:
    args = dict(salt=b's', n=2, r=1, p=1, dklen=1)
    args.update(kw)
    show('scrypt(%s)' % ', '.join('%s=%r' % i for i in kw.items()), lambda: H.scrypt(b'p', **args).hex())
show('scrypt(str)', lambda: H.scrypt('p', salt=b's', n=2, r=1, p=1))
show('scrypt(salt=str)', lambda: H.scrypt(b'p', salt='s', n=2, r=1, p=1))
show('scrypt(2d)', lambda: H.scrypt(memoryview(bytearray(4)).cast('B', (2, 2)), salt=b's', n=2, r=1, p=1))
show('scrypt(pos salt)', lambda: H.scrypt(b'p', b's', n=2, r=1, p=1))
show('scrypt(pos n)', lambda: H.scrypt(b'p', b's', 2, 1, 1))
show('scrypt(no p)', lambda: H.scrypt(b'p', salt=b's', n=2, r=1))
show('scrypt(no salt)', lambda: H.scrypt(b'p', n=2, r=1, p=1))
show('scrypt(no password)', lambda: H.scrypt(salt=b's', n=2, r=1, p=1))
show('scrypt(password=)', lambda: H.scrypt(password=b'p', salt=b's', n=2, r=1, p=1, dklen=3).hex())
show('scrypt()', lambda: H.scrypt())
`)
}

// TestHashopensslCompareDigest compares compare_digest.
func TestHashopensslCompareDigest(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
import array
class B:
    def __buffer__(self, flags): return memoryview(b'abc')
vals = [b'', b'a', b'abc', b'abd', b'abcd', bytearray(b'abc'), memoryview(b'abc'), memoryview(bytearray(b'abc')),
        memoryview(b'abc')[::1], 'abc', 'abd', 'abcd', '', 'é', 'aé', 'abc\x00', array.array('B', b'abc'),
        array.array('i', [1, 2]), memoryview(bytearray(4)).cast('B', (2, 2)), memoryview(bytearray(b'abcd'))[::2],
        None, 1, 1.5, [], B()]
for a in vals:
    for b in vals:
        show('compare_digest(%s, %s)' % (type(a).__name__, type(b).__name__), lambda: H.compare_digest(a, b))
        print(mask(repr(a)) if not isinstance(a, memoryview) else 'mv', mask(repr(b)) if not isinstance(b, memoryview) else 'mv')
show('compare_digest()', lambda: H.compare_digest())
show('compare_digest(a)', lambda: H.compare_digest(b'a'))
show('compare_digest(a, b, c)', lambda: H.compare_digest(b'a', b'b', b'c'))
show('compare_digest(a=, b=)', lambda: H.compare_digest(a=b'a', b=b'b'))
print(H.compare_digest.__doc__)
print(H.compare_digest(b'x' * 100000, b'x' * 100000), H.compare_digest(b'x' * 100000, b'x' * 99999 + b'y'))
`)
}

// TestHashopensslHashlibHmac compares hashlib and hmac, which use _hashlib.
func TestHashopensslHashlibHmac(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
import hashlib, hmac
print(hashlib.sha256 is H.openssl_sha256, hashlib.md5 is H.openssl_md5, hashlib.sha3_256 is H.openssl_sha3_256,
      hashlib.shake_128 is H.openssl_shake_128, hashlib.pbkdf2_hmac is H.pbkdf2_hmac, hashlib.scrypt is H.scrypt,
      hmac.compare_digest is H.compare_digest, hashlib.new is not H.new)
print(set(NAMES[:6] + ['sha3_224', 'sha3_256', 'sha3_384', 'sha3_512', 'shake_128', 'shake_256']) <= hashlib.algorithms_available)
for name in NAMES:
    print(name, type(hashlib.new(name, b'abc')).__name__, hashlib.new(name, b'abc').hexdigest(), hashlib.new(name.upper() if name[:4] != 'sha3' else name, b'abc').hexdigest())
print(hashlib.pbkdf2_hmac('sha256', b'password', b'salt', 2).hex(), hashlib.pbkdf2_hmac('sha1', b'password', b'salt', 2, 5).hex())
print(hashlib.scrypt(b'password', salt=b'NaCl', n=16, r=1, p=1).hex())
for dm in ('sha256', hashlib.sha256, H.openssl_sha256, lambda d=b'': hashlib.sha256(d), 'md5', hashlib.md5, hashlib.sha3_256, 'sha3_512'):
    h = hmac.new(b'key', b'abc', dm)
    print(type(h).__name__, h.name, h.digest_size, h.block_size, h.hexdigest(), type(h._hmac).__name__ if h._hmac else None)
    h2 = h.copy()
    h2.update(b'x')
    print(h.hexdigest() != h2.hexdigest(), mask(repr(h)).split(' at ')[0])
print(hmac.digest(b'key', b'abc', 'sha256').hex(), hmac.digest(b'key', b'abc', hashlib.sha256).hex(), hmac.digest(b'key', b'abc', lambda: hashlib.sha256()).hex())
show('hmac.new(digestmod missing)', lambda: hmac.new(b'k', b'm'))
show('hmac.new(str key)', lambda: hmac.new('k', b'm', 'md5'))
show('hmac.new(bad digestmod)', lambda: hmac.new(b'k', b'm', 'nope'))
show('hmac.digest(bad digestmod)', lambda: hmac.digest(b'k', b'm', 'nope'))
show('hashlib.new(bad)', lambda: hashlib.new('nope'))
show('hashlib.new(bad)', lambda: hashlib.new('foo', b'abc'))
show('hashlib.sha256(str)', lambda: hashlib.sha256('x'))
show('hashlib.sha256(usedforsecurity=False)', lambda: hashlib.sha256(b'x', usedforsecurity=False).hexdigest())
show('hashlib.file_digest', lambda: hashlib.file_digest(__import__('io').BytesIO(b'abc' * 100000), 'sha256').hexdigest())
show('hashlib.file_digest', lambda: hashlib.file_digest(__import__('io').BytesIO(b'abc' * 100000), hashlib.sha3_256).hexdigest())
`)
}

// TestHashopensslThreads hashes with several threads: the objects take
// their lock when an update is large enough for the GIL to be released.
func TestHashopensslThreads(t *testing.T) {
	checkHashopensslProgram(t, hashopensslPrelude+`
import threading
big = DATA * 8
for name in ('sha256', 'sha3_256', 'md5'):
    shared = H.new(name)
    mac = H.hmac_new(b'key', digestmod=name)
    errors = []
    def work(i):
        try:
            for _ in range(20):
                shared.update(big)
                mac.update(big)
                shared.copy().hexdigest()
                mac.copy().hexdigest()
                H.new(name, big).digest()
                H.hmac_digest(b'k', big, name)
                H.pbkdf2_hmac(name, b'p', b's', 50)
        except BaseException as e:
            errors.append(repr(e))
    ts = [threading.Thread(target=work, args=(i,)) for i in range(4)]
    for th in ts: th.start()
    for th in ts: th.join()
    ref = H.new(name)
    refmac = H.hmac_new(b'key', digestmod=name)
    for _ in range(80):
        ref.update(big)
        refmac.update(big)
    print(name, errors, shared.hexdigest() == ref.hexdigest(), mac.hexdigest() == refmac.hexdigest())
`)
}

// TestHashopensslSkipped makes sure that the digests Go lacks are
// unsupported, as in an OpenSSL without them (see hashopenssl.go).
func TestHashopensslUnsupportedDigests(t *testing.T) {
	out, _, status := runOrochi(`
import _hashlib as H
for name in ('md5-sha1', 'ripemd160', 'RIPEMD-160',
             'sm3', 'keccak-256', 'null', 'md4', 'whirlpool'):
    try:
        H.new(name)
    except H.UnsupportedDigestmodError as e:
        print(name, 'unsupported:', e)
print(sorted(H.openssl_md_meth_names))
`)
	if status != 0 {
		t.Fatalf("status %d", status)
	}
	for _, name := range []string{"md5-sha1", "ripemd160", "sm3", "keccak-256", "null"} {
		if !strings.Contains(out, name+" unsupported: [digital envelope routines] unsupported") {
			t.Errorf("%s is not unsupported:\n%s", name, out)
		}
	}
}

// BLAKE2 through OpenSSL's names (blake2b512, blake2s256), which hmac.digest needs for a key that is not a bytes object.
func TestHashopensslBLAKE2(t *testing.T) {
	checkSameAsCPython(t, `import _hashlib, hashlib, hmac, pickle
print([n for n in sorted(_hashlib.openssl_md_meth_names) if 'blake' in n])
key, msg = b'key', b'message' * 50
for name in 'blake2b', 'blake2s', 'blake2b512', 'blake2s256', 'BLAKE2b512', 'blake2b-512', 'BLAKE2S-256', '1.3.6.1.4.1.1722.12.2.1.16', '1.3.6.1.4.1.1722.12.2.2.8', 'blake2b256':
    for f in (lambda: _hashlib.new(name, msg), lambda: _hashlib.new(name, msg).copy(), lambda: _hashlib.hmac_new(key, msg, name), lambda: hashlib.new(name, msg), lambda: hmac.new(key, msg, name)):
        try:
            h = f()
            h.update(b'more')
            h2 = h.copy()
            h2.update(b'x' * 5000)
            print(name, h.name, h.digest_size, h.block_size, h.hexdigest(), h2.hexdigest(), h.hexdigest())
        except Exception as e: print(name, type(e).__name__, e)
    for k in key, bytearray(key), memoryview(key), b'k' * 300, b'', 'key', None:
        for f in hmac.digest, _hashlib.hmac_digest:
            try: print(name, f(k, msg, name).hex())
            except Exception as e: print(name, type(e).__name__, e)
    for f in (lambda: hashlib.pbkdf2_hmac(name, b'pw', b'salt', 3), lambda: hashlib.pbkdf2_hmac(name, b'pw', b'salt', 3, 100)):
        try: print(f().hex())
        except Exception as e: print(name, type(e).__name__, e)
for d in hashlib.blake2b, hashlib.blake2s, hashlib.sha256, _hashlib.openssl_sha256:
    for k in key, memoryview(key):
        for f in (lambda: hmac.digest(k, msg, d).hex(), lambda: hmac.new(k, msg, d).hexdigest()):
            try: print(d, f())
            except Exception as e: print(d, type(e).__name__, e)
print('blake2b512' in hashlib.algorithms_available, 'blake2b' in hashlib.algorithms_available)
`)
}
