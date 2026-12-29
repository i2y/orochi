"""AESGCM, HKDF and HKDFExpand."""

import array
import copy
import mmap
import pickle

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.bindings._rust import openssl
from cryptography.hazmat.primitives import hashes, hmac
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.kdf import KeyDerivationFunction
from cryptography.hazmat.primitives.kdf.hkdf import HKDF, HKDFExpand
from oraclelib import show

SHA = hashes.SHA256()
LONG = bytes(range(256)) * 300


class Meta(type):
    def __repr__(cls):
        return 'a class'


class Odd(metaclass=Meta):
    pass


class Index:
    def __init__(self, n):
        self.n = n

    def __index__(self):
        if isinstance(self.n, Exception):
            raise self.n
        return self.n


print('--- the classes')
for c in (AESGCM, HKDF, HKDFExpand):
    print(c.__module__, c.__qualname__, repr(c.__doc__), c.__text_signature__)
    for n, v in sorted(vars(c).items()):
        if n[0] != '_':
            f = getattr(c, n)
            print('  ', n, type(v).__name__, f.__text_signature__, repr(f.__doc__ or None))  # an empty text is as good as none
    show('subclass', type, 'X', (c,), {})
print(issubclass(HKDF, KeyDerivationFunction), issubclass(HKDFExpand, KeyDerivationFunction), issubclass(AESGCM, KeyDerivationFunction))
for o in (AESGCM(b'k' * 16), HKDF(SHA, 5, None, None), HKDFExpand(SHA, 5, None)):
    show('pickle', pickle.dumps, o)
    show('copy', copy.copy, o)
    print(hasattr(o, '__dict__'), hasattr(o, 'algorithm'))
    print(o == o, o != o, hash(o) == hash(o))

print('--- AESGCM')
for size in (16, 24, 32):
    k = bytes(range(size))
    a = AESGCM(k)
    for nonce in (b'n' * 8, b'n' * 12, b'n' * 13, b'n' * 16, bytes(range(128))):
        for data in (b'', b'x', b'sixteen bytes ab', b'd' * 33, LONG[:5000]):
            for aad in (None, b'', b'aad', LONG[:1000]):
                sealed = a.encrypt(nonce, data, aad)
                print(size, len(nonce), len(data), None if aad is None else len(aad), sealed[:8].hex(), sealed[-16:].hex(), len(sealed), a.decrypt(nonce, sealed, aad) == data)
print(hash(AESGCM(b'k' * 32).encrypt(b'n' * 12, LONG, None)) == hash(AESGCM(b'k' * 32).encrypt(b'n' * 12, LONG, b'')))
a = AESGCM(bytearray(b'k' * 32))
sealed = a.encrypt(b'n' * 12, b'some data', b'aad')
print(sealed.hex())
for i in (0, 8, 9, 24):
    bad = bytearray(sealed)
    bad[i] ^= 1
    show(f'byte {i}', a.decrypt, b'n' * 12, bytes(bad), b'aad')
show('other nonce', a.decrypt, b'N' * 12, sealed, b'aad')
show('longer nonce', a.decrypt, b'n' * 13, sealed, b'aad')
show('other aad', a.decrypt, b'n' * 12, sealed, b'AAD')
show('no aad', a.decrypt, b'n' * 12, sealed, None)
show('other key', AESGCM(b'K' * 32).decrypt, b'n' * 12, sealed, b'aad')
for n in (0, 1, 15, 16, 17, 24):
    show(f'{n} bytes', a.decrypt, b'n' * 12, sealed[:n], b'aad')
try:
    a.decrypt(b'n' * 12, sealed, b'')
except InvalidTag as e:
    print(repr(e), e.args)

print('--- arguments of AESGCM')
for n in (0, 1, 15, 17, 23, 25, 31, 33, 64):
    show(f'key of {n}', AESGCM, b'k' * n)
for n in (0, 1, 7, 8, 128, 129, 1000):
    show(f'nonce of {n}', a.encrypt, b'n' * n, b'data', None)
    show(f'nonce of {n}', a.decrypt, b'n' * n, b'data', None)
    show(f'nonce of {n}', a.decrypt, b'n' * n, b'd' * 20, None)
BUFFERS = (bytearray(b'0123456789ab'), memoryview(b'0123456789ab'), memoryview(b'0123456789ab').cast('I'), array.array('H', [1, 2, 3, 4, 5, 6]))
for v in BUFFERS:
    show('nonce', a.encrypt, v, b'data', b'aad')
    show('data', a.encrypt, b'n' * 12, v, b'aad')
    show('aad', a.encrypt, b'n' * 12, b'data', v)
for v in ('0123456789ab', 5, None, [1], Odd(), Odd, 1.5):
    show('key', AESGCM, v)
    for f in (a.encrypt, a.decrypt):
        show('nonce', f, v, b'd' * 20, b'aad')
        show('data', f, b'n' * 12, v, b'aad')
        show('aad', f, b'n' * 12, b'd' * 20, v)
show('two are wrong', a.encrypt, 5, 6, 7)
show('two are wrong', a.encrypt, b'short', 6, 7)
show('two are wrong', a.encrypt, b'short', b'', 7)
for args, kw in (((), {}), ((b'n' * 12,), {}), ((b'n' * 12, b'd'), {}), ((b'n' * 12, b'd', None, None), {}), ((b'n' * 12,), {'data': b'd'}), ((b'n' * 12,), {'data': b'd', 'associated_data': None}), ((b'n' * 12, b'd', None), {'nonce': b''}), ((b'n' * 12, b'd', None), {'x': 1})):
    show('encrypt', a.encrypt, *args, **kw)
    show('decrypt', a.decrypt, *args, **kw)
show('no key', AESGCM)
show('key by name', AESGCM, key=b'k' * 16)
show('two keys', AESGCM, b'k' * 16, b'k')
for v in (128, 192, 256, 0, 1, 64, 129, 512, -1, 2**31, 2**63, 2**64, True, '128', None, 128.0, b'', Index(128), Index(5), Index(-1), Index(KeyError('k'))):
    k = show(f'generate_key {v!r}' if not isinstance(v, Index) else 'generate_key', lambda: len(AESGCM.generate_key(v)))
show('generate_key', AESGCM.generate_key)
show('generate_key', AESGCM.generate_key, 128, 5)
show('generate_key', lambda: len(AESGCM.generate_key(bit_length=192)))
show('generate_key', lambda: len(a.generate_key(192)))
print(AESGCM.generate_key(128) != AESGCM.generate_key(128), type(AESGCM.generate_key(128)))

big = mmap.mmap(-1, 2**31)  # nothing reads it
show('long data', a.encrypt, b'n' * 12, big, None)
show('long aad', a.encrypt, b'n' * 12, b'', big)
show('long data, short nonce', a.encrypt, b'n', big, None)
show('long aad', a.decrypt, b'n' * 12, b'd' * 20, big)
show('long aad, short data', a.decrypt, b'n' * 12, b'd' * 2, big)
big.close()
for v in (*[memoryview(bytes(16)).cast(c) for c in ('c', 'b', '@B', '@c', '?', 'Q')], memoryview(bytes(16)).cast('B', (4, 4)), array.array('B', bytes(16)), array.array('b', bytes(16))):
    show('hash', hashes.Hash(SHA).update, v)
    show('hmac', hmac.HMAC, v, SHA)
    show('aes', AESGCM, v)

print('--- HKDF')
# The test cases of RFC 5869.
print(HKDF(SHA, 42, bytes(range(13)), bytes(range(0xF0, 0xFA))).derive(b'\x0b' * 22).hex())
print(HKDF(SHA, 82, bytes(range(0x60, 0xB0)), bytes(range(0xB0, 0x100))).derive(bytes(range(0x50))).hex())
print(HKDF(SHA, 42, b'', b'').derive(b'\x0b' * 22).hex())
print(HKDF(hashes.SHA1(), 42, None, b'').derive(b'\x0c' * 22).hex())
ALL = [hashes.MD5(), hashes.SHA1(), hashes.SHA224(), hashes.SHA256(), hashes.SHA384(), hashes.SHA512(), hashes.SHA512_224(), hashes.SHA512_256(), hashes.SHA3_224(), hashes.SHA3_256(), hashes.SHA3_384(), hashes.SHA3_512(), hashes.BLAKE2b(64), hashes.BLAKE2s(32), hashes.SHAKE128(10), hashes.SHAKE256(100)]
for h in ALL:
    for salt in (None, b'', b'salt', b's' * 300):
        for info in (None, b'', b'info' * 100):
            o = show(h.name, HKDF, h, 100, salt, info)
            if o:
                show('derive', o.derive, b'secret')
    o = show(h.name, HKDFExpand, h, 100, b'info')
    if o:
        for secret in (b'', b'secret', b'k' * 20, b'k' * 32, b'k' * 200):
            show('derive', HKDFExpand(h, 100, b'info').derive, secret)
            show('derive', HKDFExpand(h, 100, None).derive, secret)

print('--- lengths')
for h in (hashes.MD5(), SHA, hashes.SHA512(), hashes.SHAKE128(10)):
    most = 255 * h.digest_size
    for n in (0, 1, most, most + 1, 2**40):
        for c, more in ((HKDF, (None, None)), (HKDFExpand, (None,))):
            o = show(f'{h.name} {n}', c, h, n, *more)
            if o:
                show('derive', lambda: (lambda b: (len(b), hash(b) and b[-8:]))(o.derive(b'k' * 64)))
for v in (-1, 2**63, 2**64, True, '5', None, 5.0, Index(5), Index(-1), Index(KeyError('k'))):
    o = show('length', HKDF, SHA, v, None, None)
    o and show('derive', o.derive, b'secret')
    o = show('length', HKDFExpand, SHA, v, None)
    o and show('derive', o.derive, b'secret')

for size in (0, 1, 2**57 - 1, 2**57, 2**63, 2**64, -1, 'x', None):
    h = type('H', (hashes.SHA256,), {'digest_size': size})()
    o = show(f'digest_size {size}', HKDFExpand, h, 1, None)
    o and size and show('derive', o.derive, b'k' * 32)
for h in (hashes.SHAKE256(10), hashes.SHA256, type('H', (), {'digest_size': 32})()):
    for c in (lambda: HKDF(h, 5, None, None), lambda: HKDFExpand(h, 5, None)):
        o = c()
        show('derive', o.derive, b'k' * 32)
        show('derive', o.derive, b'k' * 32)
        show('verify', c().verify, b'k' * 32, b'')
show('squeeze', hashes.XOFHash(hashes.SHAKE128(5)).squeeze, 2**63)
show('squeeze', hashes.XOFHash(hashes.SHAKE128(5)).squeeze, 2**64)

print('--- once')
for new in (lambda: HKDF(SHA, 16, b'salt', b'info'), lambda: HKDFExpand(SHA, 16, b'info')):
    o = new()
    k = show('derive', o.derive, b'k' * 32)
    show('derive', o.derive, b'k' * 32)
    show('verify', o.verify, b'k' * 32, k)
    show('derive', o.derive, 'x')
    show('verify', o.verify, b'k' * 32, 'x')
    show('verify', new().verify, b'k' * 32, k)
    show('verify', new().verify, b'k' * 32, k[:-1])
    show('verify', new().verify, b'k' * 32, b'')
    show('verify', new().verify, b'K' * 32, k)
    show('verify', new().verify, bytearray(b'k' * 32), k)
    show('verify', new().verify, b'k' * 32, bytearray(k))
    show('verify', new().verify, memoryview(b'k' * 32), memoryview(k))
    show('verify', new().verify, key_material=b'k' * 32, expected_key=k)
    show('verify', new().verify, b'k')
    show('verify', new().verify)
    show('derive', new().derive)
    show('derive', new().derive, b'', b'')
    show('derive', new().derive, key_material=b'k' * 32)
    o = new()
    show('derive', o.derive, 'x')
    show('derive', o.derive, b'k' * 32)
    o = new()
    show('verify', o.verify, b'x' * 32, k)
    show('derive', o.derive, b'k' * 32)
    for v in (*BUFFERS, 'x', 5, None, [1], Odd()):
        show('derive', new().derive, v)
        show('verify', new().verify, v, k)
        show('verify', new().verify, b'k' * 32, v)

print('--- arguments of HKDF and HKDFExpand')
for v in ('x', 5, None, b'', bytearray(b'abc'), memoryview(b'abc'), [1], Odd(), hashes.SHA256, 'sha256', hashes.SM3()):
    show('algorithm', HKDF, v, 5, None, None)
    show('algorithm', HKDFExpand, v, 5, None)
    if not isinstance(v, hashes.HashAlgorithm):
        show('salt', HKDF, SHA, 5, v, None)
        show('info', HKDF, SHA, 5, None, v)
        show('info', HKDFExpand, SHA, 5, v)
    show('backend', HKDF, SHA, 5, None, None, v)
    show('backend', HKDFExpand, SHA, 5, None, v)
show('two are wrong', HKDF, 5, 'x', 5, 5)
show('two are wrong', HKDF, 5, 10**6, 5, 5)
show('two are wrong', HKDF, 5, 10**6, None, None)
show('two are wrong', HKDFExpand, 5, 10**6, None)
show('two are wrong', HKDFExpand, 5, 10**6, 5)
for c in (HKDF, HKDFExpand):
    for n in range(7):
        show(f'{n} arguments', c, *(SHA, 5, None, None, None, None)[:n])
    show('names', c, algorithm=SHA, length=5, info=None)
    show('names', c, algorithm=SHA, length=5, info=None, salt=None)
    show('names', c, algorithm=SHA, length=5, info=None, salt=None, backend=5)
    show('names', c, SHA, 5, None, algorithm=SHA)
print(sorted(n for n in openssl.aead.__all__), sorted(n for n in openssl.kdf.__all__))
