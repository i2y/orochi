"""Signatures and encryption with RSA. Every key is the same in each run, and so is what is printed: the signatures of PKCS #1 v1.5, and the
messages that a ciphertext with a wrong padding decrypts to."""

import hashlib

from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.asymmetric import padding, utils
from cryptography.hazmat.primitives.asymmetric.padding import MGF1, OAEP, PSS, PKCS1v15
from oraclelib import key, numbers, show

K = key(2048)
P = K.public_key()
SHA = hashes.SHA256()
SIGNING = [hashes.MD5(), hashes.SHA1(), hashes.SHA224(), SHA, hashes.SHA384(), hashes.SHA512(), hashes.SHA512_224(), hashes.SHA512_256(), hashes.SHA3_224(), hashes.SHA3_256(), hashes.SHA3_384(), hashes.SHA3_512()]
OAEPS = [hashes.SHA1(), hashes.SHA224(), SHA, hashes.SHA384(), hashes.SHA512()]


class OwnPadding(padding.AsymmetricPadding):
    name = 'own'


class OwnMGF(padding.MGF):
    pass


print('--- PKCS1v15 signatures')
for h in SIGNING:
    s = show(h.name, K.sign, b'message', PKCS1v15(), h)
    d = hashes.Hash(h)
    d.update(b'message')
    d = d.finalize()
    print(K.sign(d, PKCS1v15(), utils.Prehashed(h)) == s, P.verify(s, b'message', PKCS1v15(), h), P.verify(s, d, PKCS1v15(), utils.Prehashed(h)), P.recover_data_from_signature(s, PKCS1v15(), h) == d)
    print(P.recover_data_from_signature(s, PKCS1v15(), None).hex())
    show('another message', P.verify, s, b'messagf', PKCS1v15(), h)
    show('another hash', P.verify, s, b'message', PKCS1v15(), hashes.SHA3_256() if h.name == 'sha256' else SHA)
for bits in (1024, 1025, 1031, 1536):
    show(str(bits), key(bits).sign, b'm', PKCS1v15(), SHA)
show('e 3', key(e=3).sign, b'm', PKCS1v15(), SHA)
s = K.sign(b'm', PKCS1v15(), SHA)
for v in (b'', s[:-1], s + b'\0', b'\0' + s, b'\0' * 256, b'\xff' * 256, bytes([s[0] ^ 1]) + s[1:], numbers(2048).public_numbers.n.to_bytes(256, 'big'), (1).to_bytes(256, 'big')):
    show('bad', P.verify, v, b'm', PKCS1v15(), SHA)
    show('bad', P.recover_data_from_signature, v, PKCS1v15(), SHA)
    show('bad', P.recover_data_from_signature, v, PKCS1v15(), None)
show('recover', P.recover_data_from_signature, s, PKCS1v15(), hashes.SHA1())
show('recover', P.recover_data_from_signature, s, PSS(MGF1(SHA), 5), SHA)
show('recover', P.recover_data_from_signature, s, PKCS1v15(), utils.Prehashed(SHA))
show('recover', P.recover_data_from_signature, s, PSS(MGF1(SHA), PSS.AUTO), None)
# The hash's prefix is right and the padding is not.
info = P.recover_data_from_signature(s, PKCS1v15(), None)
N = numbers(2048)
for em in (b'\0\2' + b'\xff' * (253 - len(info)) + b'\0' + info, b'\0\1' + b'\xff' * (252 - len(info)) + b'\0' + info + b'\0', b'\0\1' + b'\xff' * 7 + b'\0' + info + b'x' * (246 - len(info)), b'\0\1' + b'\xff' * 8 + b'\0' + b'x' * 245, b'\0\1' + b'\xff' * 254):
    forged = pow(int.from_bytes(em, 'big'), N.d, N.public_numbers.n).to_bytes(256, 'big')
    show('forged', P.verify, forged, b'm', PKCS1v15(), SHA)
    show('forged', P.recover_data_from_signature, forged, PKCS1v15(), SHA)
    show('forged', P.recover_data_from_signature, forged, PKCS1v15(), None)

print('--- PSS')
for h in SIGNING:
    for salt in (1, 20, h.digest_size, 254 - h.digest_size, PSS.MAX_LENGTH, PSS.DIGEST_LENGTH):
        pss = PSS(MGF1(h), salt)
        s = K.sign(b'message', pss, h)
        # One other signature in 256 has the same salt of one byte.
        same = all(s == K.sign(b'message', pss, h) for _ in range(20))
        print(h.name, len(s), P.verify(s, b'message', pss, h), P.verify(s, b'message', PSS(MGF1(h), PSS.AUTO), h), same)
        show('another length', P.verify, s, b'message', PSS(MGF1(h), 7), h)
        show('another message', P.verify, s, b'messagf', pss, h)
    show('long', K.sign, b'm', PSS(MGF1(h), 255 - h.digest_size), h)
    show('long', P.verify, s, b'm', PSS(MGF1(h), 255 - h.digest_size), h)
for bits in (1024, 1025, 1031, 1536):
    k = key(bits)
    s = k.sign(b'm', PSS(MGF1(SHA), PSS.MAX_LENGTH), SHA)
    print(bits, len(s), k.public_key().verify(s, b'm', PSS(MGF1(SHA), PSS.MAX_LENGTH), SHA))
show('too short a key', key().sign, b'm', PSS(MGF1(hashes.SHA512()), PSS.DIGEST_LENGTH), hashes.SHA512())
show('auto', K.sign, b'm', PSS(MGF1(SHA), PSS.AUTO), SHA)
show('own mgf', K.sign, b'm', PSS(OwnMGF(), 5), SHA)
for v in (b'', b'x', b'\0' * 256, b'\xff' * 256, K.sign(b'm', PKCS1v15(), SHA)):
    show('bad', P.verify, v, b'm', PSS(MGF1(SHA), PSS.AUTO), SHA)

print('--- PKCS1v15 encryption')
for size in (0, 1, 100, 245, 246, 300):
    c = show if size > 245 else None
    if c:
        show(f'{size} bytes', P.encrypt, b'x' * size, PKCS1v15())
    else:
        print(size, K.decrypt(P.encrypt(b'x' * size, PKCS1v15()), PKCS1v15()) == b'x' * size)
for v in (b'', b'x', b'\0' * 255, b'\0' * 257, b'\xff' * 256, N.public_numbers.n.to_bytes(256, 'big')):
    show('bad', K.decrypt, v, PKCS1v15())
# A wrong padding has a message that depends on the key and the ciphertext.
for bits in (1024, 1025, 1536, 2048):
    k = key(bits)
    size = (bits + 7) // 8
    for i in range(40):
        c = (int.from_bytes(hashlib.shake_128(b'%d' % i).digest(size), 'big') % numbers(bits).public_numbers.n).to_bytes(size, 'big')
        m = k.decrypt(c, PKCS1v15())
        print(bits, i, len(m), hashlib.sha256(m).hexdigest(), k.decrypt(c, PKCS1v15()) == m)
    print(k.decrypt(b'\0' * size, PKCS1v15()).hex(), k.decrypt(b'\0' * (size - 1) + b'\1', PKCS1v15()).hex())
size = 256
for em in (b'\0\2' + b'\1' * 7 + b'\0' + b'm' * 246, b'\0\2' + b'\1' * 8 + b'\0' + b'm' * 245, b'\0\1' + b'\1' * 8 + b'\0' + b'm' * 245, b'\0\2' + b'\1' * 254, b'\0\2' + b'\1' * 253 + b'\0', b'\1\2' + b'\1' * 8 + b'\0' + b'm' * 245):
    c = pow(int.from_bytes(em, 'big'), 65537, N.public_numbers.n).to_bytes(size, 'big')
    show('made', K.decrypt, c, PKCS1v15())

print('--- OAEP')
for h in OAEPS:
    for mgf in OAEPS:
        for label in (None, b'', b'label', bytearray(b'label')):
            p = OAEP(MGF1(mgf), h, label)
            most = 256 - 2 * h.digest_size - 2
            for size in (0, 5, most):
                c = P.encrypt(b'x' * size, p)
                assert K.decrypt(c, p) == b'x' * size
            show(f'{h.name} {mgf.name} {label} long', P.encrypt, b'x' * (most + 1), p)
            show('another label', K.decrypt, c, OAEP(MGF1(mgf), h, b'other'))
c = P.encrypt(b'm', OAEP(MGF1(SHA), SHA, None))
for v in (b'', c[:-1], c + b'\0', b'\0' * 256, b'\xff' * 256, bytes([c[0] ^ 1]) + c[1:], N.public_numbers.n.to_bytes(256, 'big')):
    show('bad', K.decrypt, v, OAEP(MGF1(SHA), SHA, None))
show('another hash', K.decrypt, c, OAEP(MGF1(SHA), hashes.SHA1(), None))
show('another mgf', K.decrypt, c, OAEP(MGF1(hashes.SHA1()), SHA, None))
show('another key', key(2048, seed=2).decrypt, b'\1' * 256, OAEP(MGF1(SHA), SHA, None))
show('short key', key().public_key().encrypt, b'', OAEP(MGF1(hashes.SHA512()), hashes.SHA512(), None))
show('short key', key().decrypt, b'\0' * 128, OAEP(MGF1(hashes.SHA512()), hashes.SHA512(), None))
show('label', P.encrypt, b'm', OAEP(MGF1(SHA), SHA, 'str'))

print('--- arguments')
s = K.sign(b'm', PKCS1v15(), SHA)
for p in (PKCS1v15, 5, None, OwnPadding(), OAEP(MGF1(SHA), SHA, None), OAEP(OwnMGF(), SHA, None), PSS(MGF1(SHA), 5)):
    name = type(p).__name__
    if name != 'PSS':
        show(f'{name} sign', K.sign, b'm', p, SHA)
        show(f'{name} verify', P.verify, s, b'm', p, SHA)
    if name != 'OAEP' or isinstance(p.mgf, OwnMGF):
        show(f'{name} encrypt', P.encrypt, b'm', p)
        show(f'{name} decrypt', K.decrypt, b'\0' * 256, p)
for h in (hashes.BLAKE2b(64), hashes.BLAKE2s(32), hashes.SHAKE128(16), 'x', None, hashes.SHA256):
    show('hash', K.sign, b'm', PKCS1v15(), h)
    show('hash', P.verify, s, b'm', PKCS1v15(), h)
for h in (hashes.MD5(), hashes.SHA512_256(), hashes.SHA3_256(), hashes.BLAKE2s(32)):
    show('hash', P.encrypt, b'm', OAEP(MGF1(SHA), h, None))
    show('hash', K.decrypt, b'\0' * 256, OAEP(MGF1(h), SHA, None))
show('prehashed', K.sign, b'm', PKCS1v15(), utils.Prehashed(SHA))
show('prehashed', P.verify, s, b'm', PKCS1v15(), utils.Prehashed(SHA))
for v in ('x', 5, None):
    show('sign', K.sign, v, PKCS1v15(), SHA)
    show('verify', P.verify, v, b'm', PKCS1v15(), SHA)
    show('verify', P.verify, s, v, PKCS1v15(), SHA)
for v in ('x', bytearray(256), None):
    show('encrypt', P.encrypt, v, PKCS1v15())
    show('decrypt', K.decrypt, v, PKCS1v15())
print(P.verify(bytearray(s), memoryview(b'm'), PKCS1v15(), SHA), K.sign(bytearray(b'm'), padding=PKCS1v15(), algorithm=SHA) == s)
show('sign', K.sign, b'm')
show('verify', P.verify, b'm')
show('encrypt', P.encrypt)
