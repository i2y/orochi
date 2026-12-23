"""Hash, XOFHash and HMAC."""

import sys

from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.backends import default_backend
from cryptography.hazmat.primitives import hashes, hmac
from oraclelib import show

ALL = [hashes.MD5(), hashes.SHA1(), hashes.SHA224(), hashes.SHA256(), hashes.SHA384(), hashes.SHA512(), hashes.SHA512_224(), hashes.SHA512_256(), hashes.SHA3_224(), hashes.SHA3_256(), hashes.SHA3_384(), hashes.SHA3_512(), hashes.BLAKE2b(64), hashes.BLAKE2s(32), hashes.SHAKE128(10), hashes.SHAKE256(100)]
LONG = bytes(range(256)) * 400
for a in ALL:
    print('---', a.name, default_backend().hash_supported(a), default_backend().hmac_supported(a))
    for data in (b'', b'abc', LONG):
        h = hashes.Hash(a)
        for i in range(0, len(data), 1000):
            h.update(data[i : i + 1000])
        print(h.finalize().hex())
    h = hashes.Hash(a)
    h.update(b'one')
    c = h.copy()
    h.update(b'two')
    c.update(memoryview(b'three'))
    print(h.finalize().hex(), c.finalize().hex(), c.algorithm is a)
    for k in (b'', b'key', b'k' * 300):
        h = show('hmac', hmac.HMAC, k, a)
        if h:
            h.update(b'one')
            c = h.copy()
            h.update(b'two')
            c.update(bytearray(b'three'))
            tag = c.copy().finalize()
            print(h.finalize().hex(), tag.hex(), h.algorithm is a, c.copy().verify(tag))
            show('bad tag', c.verify, tag[:-1] + bytes([tag[-1] ^ 1]))
            show('again', c.verify, tag)

print('--- use after the end')
for new in (lambda: hashes.Hash(hashes.SHA256()), lambda: hashes.Hash(hashes.SHAKE128(5)), lambda: hmac.HMAC(b'k', hashes.SHA256())):
    h = new()
    show('finalize', h.finalize)
    show('finalize', h.finalize)
    show('update', h.update, b'')
    show('update', h.update, 'x')
    show('copy', h.copy)
    if isinstance(h, hmac.HMAC):
        show('verify', h.verify, b'')
        show('verify', h.verify, 'x')

print('--- arguments')
h = hashes.Hash(hashes.SHA256())
for v in ('a', 5, None, [1], bytearray(b'x'), memoryview(b'y')):
    show(repr(type(v)), h.update, v)
    show('key', hmac.HMAC, v, hashes.SHA256())
show('update', h.update)
show('update', h.update, b'', b'')
show('update', h.update, data=b'')
show('update', h.update, dat=b'')
print(h.finalize().hex())
for args in ((), (hashes.SHA256,), ('sha256',), (None,), (hashes.SHA256(), 5), (hashes.SHA256(), 5, 6)):
    show('Hash', hashes.Hash, *args)
show('Hash', hashes.Hash, algorithm=hashes.SHA1(), backend=None)
show('Hash', hashes.Hash, hashes.SHA1(), algorithm=hashes.SHA1())
show('HMAC', hmac.HMAC, b'k')
show('HMAC', hmac.HMAC, b'k', 'sha256')


class Named(hashes.HashAlgorithm):
    digest_size = 5
    block_size = 5

    def __init__(self, name):
        self._name = name

    @property
    def name(self):
        if isinstance(self._name, Exception):
            raise self._name
        return self._name


for name in ('mine', 'sha256', 5, KeyError('k')):
    h = show(f'own {name!r}', hashes.Hash, Named(name))
    if h:
        print(h.finalize().hex())
    show('supported', default_backend().hash_supported, Named(name))
print(default_backend().hash_supported(5))

print('--- XOFHash')
for cls in (hashes.SHAKE128, hashes.SHAKE256):
    x = hashes.XOFHash(cls(sys.maxsize))
    x.update(b'abc')
    c = x.copy()
    print(x.squeeze(5), x.squeeze(5), x.squeeze(0), x.squeeze(1000).hex())
    show('update', x.update, b'')
    d = x.copy()
    show('update', d.update, b'')
    print(d.squeeze(7) == x.squeeze(7), c.squeeze(3), type(x.algorithm).__name__)
    show('negative', x.squeeze, -1)
    show('str', x.squeeze, 'x')
    x = hashes.XOFHash(cls(10))
    show('too much', x.squeeze, 11)
    show('update', x.update, b'')
    c = x.copy()
    for n in (4, 7, 6, 0, 1):
        show('of 10', x.squeeze, n)
    show('a copy', c.squeeze, 10)
    show('a copy', c.squeeze, True)
    for n in (2**64, -2**70, 2.0):
        show(repr(n), x.squeeze, n)
    for n in ('x', 2**70, 5.0):
        a = cls(5)
        a._digest_size = n
        show('digest_size', hashes.XOFHash, a)
        show('digest_size', hashes.Hash(a).finalize) if n != 'x' else None
for v in (hashes.SHA256(), 5, None, hashes.SHAKE128):
    show('XOFHash', hashes.XOFHash, v)
try:
    hmac.HMAC(b'', hashes.SHA1()).verify(b'')
except InvalidSignature as e:
    print(repr(e))
