"""What the module does not have raises UnsupportedAlgorithm with the right reason, and never something else. The original has all of it, so this
program has no output of the original."""

import base64

import cryptography.fernet
from cryptography.exceptions import UnsupportedAlgorithm, _Reasons
from cryptography.hazmat.backends import default_backend
from cryptography.hazmat.primitives import cmac, hashes, keywrap, padding as sym_padding, poly1305, serialization as S
from cryptography.hazmat.primitives.asymmetric import dh, dsa, ec, ed448, ed25519, rsa, utils, x448, x25519
from cryptography.hazmat.primitives.asymmetric.padding import MGF1, PSS, PKCS1v15
from cryptography.hazmat.primitives.ciphers import Cipher, aead, algorithms, modes
from cryptography.hazmat.primitives.kdf import argon2, hkdf, pbkdf2, scrypt
from oraclelib import key, numbers

R = _Reasons
SHA = hashes.SHA256()
K, P = key(), key().public_key()


def expect(reason, f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except UnsupportedAlgorithm as e:
        assert e._reason == reason, (f, e, e._reason)
        assert str(e)
    else:
        raise AssertionError(f'{f} returned {r!r}')


backend = default_backend()
assert not backend.cipher_supported(algorithms.AES(b'k' * 16), modes.CBC(b'i' * 16))
assert not backend.elliptic_curve_supported(ec.SECP256R1())
assert not backend.scrypt_supported() and not backend.argon2_supported() and not backend.hash_supported(hashes.SM3())
expect(R.UNSUPPORTED_CIPHER, Cipher(algorithms.AES(b'k' * 16), modes.CBC(b'i' * 16)).encryptor)
expect(R.UNSUPPORTED_CIPHER, Cipher(algorithms.AES(b'k' * 16), modes.GCM(b'i' * 16)).decryptor)
expect(R.UNSUPPORTED_CIPHER, keywrap.aes_key_wrap, b'k' * 16, b'k' * 16)
expect(R.UNSUPPORTED_CIPHER, cmac.CMAC, algorithms.AES(b'k' * 16))
for c in (aead.AESGCM, aead.AESCCM, aead.AESSIV, aead.AESOCB3, aead.AESGCMSIV, aead.ChaCha20Poly1305):
    expect(R.UNSUPPORTED_CIPHER, c, b'k' * 32)
    expect(R.UNSUPPORTED_CIPHER, c.generate_key, 128)
f = cryptography.fernet.Fernet(cryptography.fernet.Fernet.generate_key())
expect(R.UNSUPPORTED_PADDING, f.encrypt, b'data')
expect(R.UNSUPPORTED_PADDING, sym_padding.PKCS7(128).padder)
expect(R.UNSUPPORTED_PADDING, sym_padding.PKCS7(128).unpadder)
expect(R.UNSUPPORTED_MAC, poly1305.Poly1305, b'k' * 32)
expect(R.UNSUPPORTED_MAC, poly1305.Poly1305.generate_tag, b'k' * 32, b'')
expect(R.UNSUPPORTED_ELLIPTIC_CURVE, ec.generate_private_key, ec.SECP256R1())
expect(R.UNSUPPORTED_ELLIPTIC_CURVE, ec.derive_private_key, 5, ec.SECP256R1())
expect(R.UNSUPPORTED_ELLIPTIC_CURVE, ec.EllipticCurvePublicNumbers, 1, 2, ec.SECP256R1())
expect(R.UNSUPPORTED_ELLIPTIC_CURVE, ec.EllipticCurvePublicKey.from_encoded_point, ec.SECP256R1(), b'\4' + b'x' * 64)
for c in (ed25519.Ed25519PrivateKey, ed448.Ed448PrivateKey):
    expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, c.generate)
    expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, c.from_private_bytes, b'x' * 32)
for c in (x25519.X25519PrivateKey, x448.X448PrivateKey):
    expect(R.UNSUPPORTED_EXCHANGE_ALGORITHM, c.generate)
expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, ed25519.Ed25519PublicKey.from_public_bytes, b'x' * 32)
expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, dsa.generate_parameters, 1024)
expect(R.UNSUPPORTED_DIFFIE_HELLMAN, dh.generate_parameters, 2, 1024)
expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, utils.encode_dss_signature, 1, 2)
expect(R.UNSUPPORTED_HASH, hkdf.HKDF, algorithm=SHA, length=5, salt=None, info=None)
expect(R.UNSUPPORTED_HASH, pbkdf2.PBKDF2HMAC(SHA, 5, b's', 10).derive, b'k')
for c in (scrypt.Scrypt, argon2.Argon2id):
    expect(R.UNSUPPORTED_HASH, c, salt=b'')
expect(R.UNSUPPORTED_HASH, hashes.Hash, hashes.SM3())

# Keys of other algorithms are recognized.
SPKI = {
    'EC': 'MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEaxfR8uEsQkf4vOblY6RA8ncDfYEt6zOg9KE5RdiYwpZP40Li/hp/m47n60p8D54WK84zV2sxXs7LtkBoN79R9Q==',
    'Ed25519': 'MCowBQYDK2VwAyEA11qYAYKxCrfVS/7TyWQHOg7hcvPapiMlrwIaaPcHURo=',
}
expect(R.UNSUPPORTED_ELLIPTIC_CURVE, S.load_der_public_key, base64.b64decode(SPKI['EC']))
expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, S.load_der_public_key, base64.b64decode(SPKI['Ed25519']))
expect(R.UNSUPPORTED_ELLIPTIC_CURVE, S.load_pem_public_key, b'-----BEGIN PUBLIC KEY-----\n' + SPKI['EC'].encode() + b'\n-----END PUBLIC KEY-----\n')
expect(R.UNSUPPORTED_ELLIPTIC_CURVE, S.load_pem_private_key, b'-----BEGIN EC PRIVATE KEY-----\nMAA=\n-----END EC PRIVATE KEY-----\n', None)
ed = bytes.fromhex('302e020100300506032b657004220420') + bytes(32)
expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, S.load_der_private_key, ed, None)

# RSA beyond crypto/rsa. Such keys load, show their numbers and are written; what needs the arithmetic is not supported.
small = numbers(768)
expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, small.private_key().sign, b'm', PKCS1v15(), SHA)
expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, small.private_key().decrypt, b'\1' * 96, PKCS1v15())
n = numbers().public_numbers.n
for e in (2**33 + 1, 2**2000 + 1 if n.bit_length() > 2001 else 2**100 + 1, 4):
    q = rsa.RSAPublicNumbers(e, n).public_key()
    assert S.load_pem_public_key(q.public_bytes(S.Encoding.PEM, S.PublicFormat.SubjectPublicKeyInfo)).public_numbers().e == e
    expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, q.encrypt, b'm', PKCS1v15())
    expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, q.verify, b's', b'm', PKCS1v15(), SHA)
huge = rsa.RSAPublicNumbers(65537, 2**16385 + 1).public_key()
expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, huge.encrypt, b'm', PKCS1v15())
expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, rsa.generate_private_key, 3, 2048)
expect(R.UNSUPPORTED_PUBLIC_KEY_ALGORITHM, rsa.generate_private_key, 65537, 10**6)
expect(R.UNSUPPORTED_MGF, K.sign, b'm', PSS(MGF1(hashes.SHA1()), 20), SHA)
expect(R.UNSUPPORTED_MGF, P.verify, b'\0' * 128, b'm', PSS(MGF1(hashes.SHA1()), 20), SHA)
# An empty salt is "any length" for crypto/rsa: a check that accepted other lengths would be wrong.
expect(R.UNSUPPORTED_PADDING, K.sign, b'm', PSS(MGF1(SHA), 0), SHA)
expect(R.UNSUPPORTED_PADDING, P.verify, K.sign(b'm', PSS(MGF1(SHA), 20), SHA), b'm', PSS(MGF1(SHA), 0), SHA)
expect(R.UNSUPPORTED_HASH, K.sign, b'm', PKCS1v15(), hashes.SM3())

# Encrypted keys with other schemes.
def element(tag, *content):
    b = b''.join(content)
    assert len(b) < 128
    return bytes([tag, len(b)]) + b


for oid in ('2a864886f70d010c0103', '2a864886f70d010503'):
    expect(R.UNSUPPORTED_SERIALIZATION, S.load_der_private_key, element(48, element(48, element(6, bytes.fromhex(oid))), element(4, b'x' * 16)), b'pw')

# The bytes of a buffer that is not contiguous are not next to each other.
h = hashes.Hash(SHA)
try:
    h.update(memoryview(b'abcd')[::2])
except BufferError:
    pass
else:
    raise AssertionError('no BufferError')

for name in ('cryptography.x509', 'cryptography.hazmat.primitives.serialization.pkcs12', 'cryptography.hazmat.asn1'):
    try:
        __import__(name)
    except ModuleNotFoundError as e:
        assert e.name == name
    else:
        raise AssertionError(name)

import importlib.metadata
d = importlib.metadata.distribution('cryptography')
assert d.version == '46.0.3' and not any(r.startswith('cffi') for r in d.requires), d.requires
print('ok')
