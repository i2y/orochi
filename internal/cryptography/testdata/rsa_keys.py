"""RSA keys: their numbers, and reading and writing them."""

import copy

from cryptography.hazmat.primitives import hashes, serialization as S
from cryptography.hazmat.primitives.asymmetric import padding, rsa
from oraclelib import key, numbers, show

E, PF, F, NO, PW = S.Encoding, S.PrivateFormat, S.PublicFormat, S.NoEncryption(), S.BestAvailableEncryption(b'pw')
K, N = key(), numbers()
P, M = K.public_key(), N.public_numbers

print('--- keys and numbers')
for bits in (1024, 1025, 1536, 2048):
    k = key(bits)
    print(k.key_size, k.public_key().key_size, k.private_numbers() == numbers(bits), k.public_key().public_numbers() == numbers(bits).public_numbers, hash(k.private_numbers()) == hash(numbers(bits)))
print(isinstance(K, rsa.RSAPrivateKey), isinstance(P, rsa.RSAPublicKey), P == K.public_key(), P != K.public_key(), P == 5, P == key(seed=2).public_key(), K == copy.copy(K), copy.copy(K) is K, copy.copy(P) is P)
show('hash of a public key', hash, P)
show('less', lambda: P < P)
show('deepcopy', copy.deepcopy, P)
print(M, rsa.RSAPublicNumbers(3, 15) == rsa.RSAPublicNumbers(3, 15), rsa.RSAPublicNumbers(3, 15) != rsa.RSAPublicNumbers(3, 17), M == 5, N == 5, N != key(seed=2).private_numbers(), hash(rsa.RSAPublicNumbers(3, 15)) == hash(rsa.RSAPublicNumbers(3, 15)))
show('less', lambda: M < M)
show('less', lambda: N < N)
show('set', setattr, M, 'n', 5)
show('numbers', rsa.RSAPublicNumbers, 5)
show('numbers', rsa.RSAPublicNumbers, n=5, e=3)
show('numbers', rsa.RSAPrivateNumbers, 1, 2, 3)
for e, n in ((3, 15), (65537, 2**1023 + 1), (2, 2**1024 + 1), (1, 2**1024 + 1), (-3, 5), ('x', 5), (3, 5.0), (True, 7), (5, 2**1024 + 2), (2**33 + 1, 2**1024 + 1), (2**1024 + 5, 2**1024 + 1), (2**64 + 1, 2**2048 + 1), (3, 2**17000 + 1), (65537, 0), (3, -7)):
    show('public key', lambda: rsa.RSAPublicNumbers(e, n).public_key().key_size)
n = M.n
FIELDS = ('p', 'q', 'd', 'dmp1', 'dmq1', 'iqmp', 'public_numbers')
for name, change in {
    'same': {}, 'swapped': {'p': N.q, 'q': N.p}, 'p': {'p': N.p + 2}, 'p even': {'p': N.p + 1}, 'p 1': {'p': 1}, 'q 0': {'q': 0}, 'd': {'d': N.d + 2}, 'd even': {'d': N.d + 1}, 'd 0': {'d': 0}, 'd big': {'d': n + 1}, 'd negative': {'d': -5}, 'd str': {'d': 'x'},
    'dmp1': {'dmp1': N.dmp1 + 2}, 'dmp1 even': {'dmp1': N.dmp1 + 1}, 'dmp1 big': {'dmp1': n}, 'dmq1': {'dmq1': N.dmq1 + 2}, 'dmq1 even': {'dmq1': N.dmq1 + 1}, 'iqmp': {'iqmp': N.iqmp + 1}, 'iqmp 0': {'iqmp': 0}, 'iqmp big': {'iqmp': N.p + 1}, 'iqmp bigger': {'iqmp': n},
    'public': {'public_numbers': 5}, 'e': {'public_numbers': rsa.RSAPublicNumbers(3, n)}, 'e even': {'public_numbers': rsa.RSAPublicNumbers(4, n)}, 'e 1': {'public_numbers': rsa.RSAPublicNumbers(1, n)}, 'n': {'public_numbers': rsa.RSAPublicNumbers(65537, n + 2)}, 'n 1': {'public_numbers': rsa.RSAPublicNumbers(65537, 1)},
}.items():
    show(name, lambda: rsa.RSAPrivateNumbers(**{f: getattr(N, f) for f in FIELDS} | change).private_key().key_size)
show('skip', lambda: N.private_key(None, unsafe_skip_rsa_key_validation=True).key_size)
show('skip', N.private_key, None, True)
print(rsa.rsa_recover_prime_factors(M.n, M.e, N.d) in ((N.p, N.q), (N.q, N.p)), rsa.rsa_crt_iqmp(N.p, N.q) == N.iqmp, rsa.rsa_crt_dmp1(N.d, N.p) == N.dmp1)
show('generate', rsa.generate_private_key, 65537, 1023)
show('generate', rsa.generate_private_key, 5, 1024)
show('generate', rsa.generate_private_key, 65537, 'x')
for bits in (1024, 1031, 2048):
    k = show('generate', rsa.generate_private_key, 65537, bits)
    print(k.key_size, k.private_numbers().public_numbers.e, k.private_numbers().private_key().private_numbers() == k.private_numbers(), k.public_key() == rsa.generate_private_key(65537, 1024).public_key())


class Own(S.KeySerializationEncryption):
    pass


print('--- writing')
SSH = PF.OpenSSH.encryption_builder().kdf_rounds(5).build(b'pw')
for e in (*E, 'x'):
    for f in (*PF, 'x'):
        for c in (NO, PW, SSH, Own(), 'x'):
            name = f'{e} {f} {type(c).__name__}'
            if c is PW and e in (E.PEM, E.DER) and f in (PF.PKCS8, PF.TraditionalOpenSSL) and (e, f) != (E.DER, PF.TraditionalOpenSSL):
                r = K.private_bytes(e, f, c)
                print(name, len(r), r[:27])
            elif c is NO and e is E.PEM and f is PF.OpenSSH:
                r = K.private_bytes(e, f, c)  # with a random number in it
                print(name, len(r), S.load_ssh_private_key(r, None).private_numbers() == N)
            else:
                show(name, K.private_bytes, e, f, c)
    for f in (*F, 'x'):
        show(f'{e} {f}', P.public_bytes, e, f)
# Not as a PEM text: nobody should take the key of a test for a real one.
print((K.private_bytes(E.PEM, PF.PKCS8, NO).decode() + K.private_bytes(E.PEM, PF.TraditionalOpenSSL, NO).decode() + P.public_bytes(E.PEM, F.SubjectPublicKeyInfo).decode() + P.public_bytes(E.PEM, F.PKCS1).decode()).replace('-----', '='))
for k in (key(1025), key(1536), key(e=3)):
    show('other sizes', k.private_bytes, E.DER, PF.PKCS8, NO)
for size in (1, 1023, 1024):
    for f in (PF.PKCS8, PF.TraditionalOpenSSL):
        show(f'password of {size}', lambda: S.load_pem_private_key(K.private_bytes(E.PEM, f, S.BestAvailableEncryption(b'p' * size)), b'p' * size).private_numbers() == N)
show('arguments', K.private_bytes, E.PEM)
show('arguments', P.public_bytes, encoding=E.DER, format=F.PKCS1)

print('--- reading PEM')
good8, good1, pub8, pub1 = K.private_bytes(E.PEM, PF.PKCS8, NO), K.private_bytes(E.PEM, PF.TraditionalOpenSSL, NO), P.public_bytes(E.PEM, F.SubjectPublicKeyInfo), P.public_bytes(E.PEM, F.PKCS1)
enc8, enc1 = K.private_bytes(E.PEM, PF.PKCS8, PW), K.private_bytes(E.PEM, PF.TraditionalOpenSSL, PW)


def private(name, f, data, password=None):
    r = show(name, f, data, password)
    if r is not None:
        print('  ', r.private_numbers() == N)


def public(name, f, data):
    r = show(name, f, data)
    if r is not None:
        print('  ', r.key_size, r == P)


for name, data in (('8', good8), ('1', good1), ('encrypted 8', enc8), ('encrypted 1', enc1)):
    for password in (None, b'pw', b'', 'pw', bytearray(b'pw'), 5):
        private(f'{name} {password!r}', S.load_pem_private_key, data, password)
    public(name, S.load_pem_public_key, data)
lines = good8.split(b'\n')
for name, data in {
    'empty': b'', 'junk': b'junk', 'text before': b'hello\n' + good8, 'text after': good8 + b'more', 'two': good8 + good1, 'public first': pub8 + good8, 'crlf': good8.replace(b'\n', b'\r\n'), 'one line': b'\n'.join([lines[0], b''.join(lines[1:-2]), lines[-2], b'']), 'no newline': good8.rstrip(),
    'spaces': good8.replace(b'\n', b' \n'), 'indented': b'\n'.join(b'  ' + x for x in lines), 'bad base64': good8.replace(b'M', b'*', 1), 'cut': good8[:300], 'other end': good8.replace(b'END PRIVATE', b'END PUBLIC'), 'other label': good8.replace(b' PRIVATE', b' OTHER'), '8 as 1': good8.replace(b' PRIVATE', b' RSA PRIVATE'),
    '1 as 8': good1.replace(b' RSA PRIVATE', b' PRIVATE'), 'short': b'-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n', 'header': good8.replace(b'-----\n', b'-----\nX: y\n\n', 1), 'no data': b'-----BEGIN PRIVATE KEY-----\n-----END PRIVATE KEY-----\n',
    'public 8': pub8, 'public 1': pub1, 'public 1 as 8': pub1.replace(b'RSA PUBLIC', b'PUBLIC'), 'public 8 as 1': pub8.replace(b' PUBLIC', b' RSA PUBLIC'), 'certificate': b'-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n', 'bytearray': bytearray(good8), 'memoryview': memoryview(pub8), 'str': good8.decode(),
}.items():
    private(name, S.load_pem_private_key, data)
    public(name, S.load_pem_public_key, data)
iv = enc1.split(b',')[2][:32]
for name, data in {
    'des3': enc1.replace(b'AES-256-CBC', b'DES-EDE3-CBC').replace(iv, iv[:16]), 'aes128': enc1.replace(b'AES-256', b'AES-128'), 'aes192': enc1.replace(b'AES-256', b'AES-192'), 'unknown': enc1.replace(b'AES-256-CBC', b'FOO'), 'short iv': enc1.replace(iv, b'ABAB'), 'no info': enc1.replace(b'DEK-Info: ', b'DAK-Info: '),
    'no hex': enc1.replace(b'CBC,', b'CBC,ZZ'), 'no comma': enc1.replace(b'CBC,', b'CBC'), 'proc': enc1.replace(b'4,ENCRYPTED', b'4,XX'),
}.items():
    try:
        S.load_pem_private_key(data, b'pw')
    except ValueError as e:
        # A wrong cipher can end in a right padding once in 256 times.
        print(name, str(e) if 'deserialize' not in str(e) else 'Incorrect password, could not decrypt key')
show('arguments', S.load_pem_private_key, good8)
show('arguments', lambda: S.load_pem_private_key(good8, None, None, unsafe_skip_rsa_key_validation=True).key_size)
show('arguments', lambda: S.load_pem_public_key(pub8, backend=None).key_size)

print('--- reading DER')


def element(tag, *content):
    b = b''.join(content)
    size = bytes([len(b)]) if len(b) < 128 else bytes([128 | (len(b).bit_length() + 7) // 8]) + len(b).to_bytes((len(b).bit_length() + 7) // 8, 'big')
    return bytes([tag]) + size + b


def integer(v):
    return element(2, v.to_bytes(v.bit_length() // 8 + 1, 'big', signed=True))


def seq(*content):
    return element(48, *content)


def oid(h):
    return element(6, bytes.fromhex(h))


RSA, PSS, NULL = oid('2a864886f70d010101'), oid('2a864886f70d01010a'), b'\5\0'


def key1(version=0, more=b'', **change):
    v = {'n': n, 'e': 65537, 'd': N.d, 'p': N.p, 'q': N.q, 'dmp1': N.dmp1, 'dmq1': N.dmq1, 'iqmp': N.iqmp} | change
    return seq(integer(version), *map(integer, v.values()), more)


def key8(algorithm, data, version=0, more=b''):
    return seq(integer(version), seq(algorithm), element(4, data), more)


def pub(n=n, e=65537, more=b''):
    return seq(integer(n), integer(e), more)


def spki(algorithm, data, unused=b'\0'):
    return seq(seq(algorithm), element(3, unused + data))


print(key1() == K.private_bytes(E.DER, PF.TraditionalOpenSSL, NO), key8(RSA + NULL, key1()) == K.private_bytes(E.DER, PF.PKCS8, NO), spki(RSA + NULL, pub()) == P.public_bytes(E.DER, F.SubjectPublicKeyInfo))
for name, data in {
    '1': key1(), 'version 1': key1(1), 'version 2': key1(2), 'n': key1(n=n + 2), 'd': key1(d=N.d + 2), 'd 0': key1(d=0), 'd negative': key1(d=-5), 'n negative': key1(n=-5), 'e': key1(e=3), 'e even': key1(e=4), 'p': key1(p=N.p + 2), 'swapped': key1(p=N.q, q=N.p), 'dmp1': key1(dmp1=N.dmp1 + 2), 'iqmp': key1(iqmp=N.iqmp + 1), 'primes 0': key1(p=0, q=0),
    'one more': key1(more=integer(5)), 'cut': key1()[:-1], 'byte more': key1() + b'\0', '8': key8(RSA + NULL, key1()), '8 without NULL': key8(RSA, key1()), '8 parameters': key8(RSA + integer(5), key1()), '8 version 1': key8(RSA + NULL, key1(), 1), '8 attributes': key8(RSA + NULL, key1(), more=element(0xA0)), '8 more': key8(RSA + NULL, key1(), more=integer(1)),
    '8 byte more': key8(RSA + NULL, key1()) + b'\0', '8 cut': key8(RSA + NULL, key1())[:-1], '8 inner more': key8(RSA + NULL, key1() + b'x'), '8 bad d': key8(RSA + NULL, key1(d=N.d + 2)), '8 pss': key8(PSS, key1()), '8 unknown': key8(oid('2a030405'), b''), 'encrypted unknown': seq(seq(oid('2a030405')), element(4, b'x' * 16)),
    'empty': b'', 'empty sequence': seq(), 'integer': integer(5), 'long length': b'\x30\x83\0' + key1()[2:], 'indefinite': b'\x30\x80' + key1()[4:] + b'\0\0', 'x': b'x', 'huge length': b'\x30\x84\xff\xff\xff\xff', 'huger length': b'\x30\x88' + b'\xff' * 8,
}.items():
    private(name, S.load_der_private_key, data)
    show('  with a password', S.load_der_private_key, data, b'pw')
encrypted = K.private_bytes(E.DER, PF.PKCS8, PW)
for name, data in (('encrypted', encrypted), ('cut', encrypted[:-1]), ('more', encrypted + b'\0')):
    for password in (None, b'pw', b''):
        private(f'{name} {password}', S.load_der_private_key, data, password)
for name, data in {
    '1': pub(), 'more': pub(more=integer(4)), 'byte more': pub() + b'\0', 'e 0': pub(e=0), 'e 1': pub(e=1), 'e even': pub(e=4), 'e big': pub(e=2**33 + 1), 'e bigger than n': pub(e=n + 2), 'n even': pub(n + 1), 'n negative': pub(-5), 'e negative': pub(e=-5), 'spki': spki(RSA + NULL, pub()), 'without NULL': spki(RSA, pub()), 'parameters': spki(RSA + integer(5), pub()),
    'unused bits': spki(RSA + NULL, pub(), b'\1'), 'inner more': spki(RSA + NULL, pub() + b'x'), 'pss': spki(PSS, pub()), 'unknown': spki(oid('2a030405'), pub()), 'spki more': spki(RSA + NULL, pub()) + b'\0', 'spki e even': spki(RSA + NULL, pub(e=4)), 'private': key8(RSA + NULL, key1()), 'empty': b'', 'x': b'x', 'no bits': seq(seq(RSA + NULL), element(3)),
}.items():
    public(name, S.load_der_public_key, data)

print('--- OpenSSH')
ssh = P.public_bytes(E.OpenSSH, F.OpenSSH)
public('ssh', S.load_ssh_public_key, ssh)
print(S.ssh_key_fingerprint(P, hashes.SHA256()).hex(), padding.calculate_max_pss_salt_length(K, hashes.SHA256()))

generate = rsa.rust_openssl.rsa.generate_private_key
for args in ((65537, 2048.0), (65537.0, 2048), (65537, 'x'), (None, 2048), (65537, 2**70), (2**70, 2048), (-1, 2048), (65537, -1), (65537, 2**40)):
    show('generate', generate, *args)
