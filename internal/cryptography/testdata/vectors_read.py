"""Reads what vectors_make printed, from the file that is its argument."""

import base64
import json
import sys

from cryptography.hazmat.primitives import serialization as S
from cryptography.hazmat.primitives.asymmetric.padding import MGF1, OAEP, PSS, PKCS1v15
from oraclelib import key, numbers
from vectors_make import algorithm

count = {}
with open(sys.argv[1]) as f:
    vectors = json.load(f)
for kind, bits, data, *params in vectors:
    data, k = base64.b64decode(data), key(bits)
    if kind == 'pss':
        h, salt = params
        for s in (salt, PSS.AUTO):
            k.public_key().verify(data, b'message', PSS(MGF1(algorithm(h)), s), algorithm(h))
    elif kind == 'oaep':
        h, mgf = params
        assert k.decrypt(data, OAEP(MGF1(algorithm(mgf)), algorithm(h), b'label')) == b'hello'
    elif kind == 'pkcs1':
        assert k.decrypt(data, PKCS1v15()) == b'x' * params[0]
    elif kind == 'key':
        assert S.load_pem_private_key(data, bytes.fromhex(params[0])).private_numbers() == numbers(bits)
    elif kind == 'ssh':
        assert S.load_ssh_private_key(data, None).private_numbers() == numbers(bits)
    count[kind] = count.get(kind, 0) + 1
print(count)
