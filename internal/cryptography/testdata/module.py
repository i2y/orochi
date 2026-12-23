"""The names of the module, its classes and its functions."""

import copy
import pickle

import cryptography
from cryptography import exceptions, fernet
from cryptography.hazmat.backends import default_backend
from cryptography.hazmat.bindings import _rust
from cryptography.hazmat.bindings._rust import ObjectIdentifier, exceptions as rust_exceptions, openssl
from cryptography.hazmat.primitives import cmac, constant_time, hashes, hmac, keywrap, padding, poly1305, serialization
from cryptography.hazmat.primitives.asymmetric import dh, dsa, ec, ed448, ed25519, rsa, utils, x448, x25519
from cryptography.hazmat.primitives.ciphers import aead, algorithms, modes
from cryptography.hazmat.primitives.kdf import argon2, concatkdf, hkdf, kbkdf, pbkdf2, scrypt, x963kdf
from cryptography.hazmat.primitives.twofactor import hotp, totp
from oraclelib import key, show

print(cryptography.__version__, _rust.__name__)
absent = {'x509', 'ocsp', 'pkcs7', 'pkcs12', 'test_support', 'declarative_asn1'}
print(sorted(set(_rust.__all__) - absent))
for name, m in sorted(vars(openssl).items()):
    if type(m) is type(openssl):
        print(name, m.__name__, sorted(m.__all__))
print(sorted(openssl.__all__))
print({n: v for n, v in sorted(vars(openssl).items()) if n.startswith('CRYPTOGRAPHY')})
print(openssl.is_fips_enabled(), openssl.capture_error_stack(), type(openssl._providers).__name__)
backend = default_backend()
print(backend.name, backend.openssl_version_number() == openssl.openssl_version(), backend.scrypt_supported.__name__)


def describe(c):
    print(c.__module__, c.__qualname__, repr(c.__doc__), c.__text_signature__)
    for n, v in sorted(vars(c).items()):
        if n[0] != '_' or n in ('__copy__', '__deepcopy__'):
            print('  ', n, type(v).__name__, getattr(v, '__text_signature__', None), repr(v.__doc__ or None))  # an empty text is as good as none


for c in (openssl.hashes.Hash, openssl.hashes.XOFHash, openssl.hmac.HMAC, openssl.rsa.RSAPrivateKey, openssl.rsa.RSAPublicKey, openssl.rsa.RSAPrivateNumbers, openssl.rsa.RSAPublicNumbers, ObjectIdentifier):
    describe(c)
for f in (openssl.rsa.generate_private_key, openssl.keys.load_pem_private_key, openssl.keys.load_der_private_key, openssl.keys.load_pem_public_key, openssl.keys.load_der_public_key, openssl.hashes.hash_supported):
    print(f.__name__, f.__text_signature__)

R = rust_exceptions._Reasons
for n in sorted(vars(R)):
    if n[0] != '_':
        r = getattr(R, n)
        print(repr(r), int(r), r == int(r), r != int(r), r == r, r == 'x', r != getattr(R, 'UNSUPPORTED_MAC'))
show('hash of a reason', hash, R.UNSUPPORTED_HASH)
show('a reason is less', lambda: R.UNSUPPORTED_HASH < R.UNSUPPORTED_MAC)
show('new reason', R)
show('new key', openssl.rsa.RSAPrivateKey)
show('new public key', openssl.rsa.RSAPublicKey)
for c in (hashes.Hash, hmac.HMAC, openssl.rsa.RSAPublicKey, ObjectIdentifier, R):
    show('subclass', type, 'X', (c,), {})
print(exceptions.UnsupportedAlgorithm('a', R.UNSUPPORTED_MAC)._reason, exceptions.InternalError('m', []).err_code)

print('--- object identifiers')
for v in ('', '1', '1.2', '3.1', '1.39', '1.40', '1.2.', '1..2', 'x', '1.2.3.99999999999999999999', '2.999.1', '0.0', 5, '1.2.03', '1.2.-3', '1.2.4294967296', '1.2.840.113549.1.1.1', '2.5.4.3', '1.2.3', '01.2', '10.2', ' 1.2', '1.2 ', '2.100.' + '7.' * 60 + '1', '2.100.' + '7.' * 63 + '1'):
    o = show(repr(v)[:40], ObjectIdentifier, v)
    if o:
        print('  ', o, o.dotted_string, o._name, copy.deepcopy(o) == o, hash(o) == hash(ObjectIdentifier(v)), o == ObjectIdentifier('1.2'), o != 5)
show('less', lambda: ObjectIdentifier('1.2') < ObjectIdentifier('1.3'))
show('set', setattr, ObjectIdentifier('1.2'), 'dotted_string', '1')
for v in (ObjectIdentifier('1.2'), key(), key().public_key(), key().public_key().public_numbers()):
    show('pickle', pickle.dumps, v)
print(ec.EllipticCurveOID.SECP256R1.dotted_string, serialization.Encoding.PEM, constant_time.bytes_eq(b'a', b'a'), constant_time.bytes_eq(b'a', b'b'))
