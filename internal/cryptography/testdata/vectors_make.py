"""Prints what has a random part, for the other implementation to read (scripts/cryptography/oracle.py): signatures, ciphertexts and encrypted
keys, all of the keys of oraclelib."""

import base64
import json

from cryptography.hazmat.primitives import hashes, serialization as S
from cryptography.hazmat.primitives.asymmetric.padding import MGF1, OAEP, PSS, PKCS1v15
from oraclelib import key

SIGNING = ['MD5', 'SHA1', 'SHA224', 'SHA256', 'SHA384', 'SHA512', 'SHA512_224', 'SHA512_256', 'SHA3_224', 'SHA3_256', 'SHA3_384', 'SHA3_512']
OAEPS = ['SHA1', 'SHA224', 'SHA256', 'SHA384', 'SHA512']


def algorithm(name):
    return getattr(hashes, name)()


def main():
    out = []

    def add(kind, bits, data, *params):
        out.append([kind, bits, base64.b64encode(data).decode(), *params])

    for bits in (1024, 1025, 2048):
        k, p = key(bits), key(bits).public_key()
        for h in SIGNING:
            room = (bits + 6) // 8 - algorithm(h).digest_size - 2
            for salt in {1, min(room, 20), room}:
                add('pss', bits, k.sign(b'message', PSS(MGF1(algorithm(h)), salt), algorithm(h)), h, salt)
        for h in OAEPS:
            room = (bits + 7) // 8 - 2 * algorithm(h).digest_size - 2
            for mgf in OAEPS:
                if room >= 5:
                    add('oaep', bits, p.encrypt(b'hello', OAEP(MGF1(algorithm(mgf)), algorithm(h), b'label')), h, mgf)
        for size in (0, 5, (bits + 7) // 8 - 11):
            add('pkcs1', bits, p.encrypt(b'x' * size, PKCS1v15()), size)
        for password in (b'pw', b'\xff\0' * 40):
            for f in ('PKCS8', 'TraditionalOpenSSL'):
                add('key', bits, k.private_bytes(S.Encoding.PEM, S.PrivateFormat[f], S.BestAvailableEncryption(password)), password.hex())
        add('ssh', bits, k.private_bytes(S.Encoding.PEM, S.PrivateFormat.OpenSSH, S.NoEncryption()))
    print(json.dumps(out, indent=0))


if __name__ == '__main__':
    main()
