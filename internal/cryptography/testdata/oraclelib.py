"""What the programs here share: keys that are the same in every run, and the printing of results and errors."""

import functools
import random
import re

from cryptography.hazmat.primitives.asymmetric import rsa


def prime(rnd, bits):
    while True:
        p = rnd.getrandbits(bits) | 1 | 3 << bits - 2
        if all(pow(a, p - 1, p) == 1 for a in (2, 3, 5)) and (p - 1) % 65537 and (p - 1) % 3:
            return p


@functools.cache
def numbers(bits=1024, e=65537, seed=1):
    rnd = random.Random(seed)
    p, q = prime(rnd, (bits + 1) // 2), prime(rnd, bits // 2)
    d = pow(e, -1, (p - 1) * (q - 1))
    return rsa.RSAPrivateNumbers(p, q, d, d % (p - 1), d % (q - 1), pow(q, -1, p), rsa.RSAPublicNumbers(e, p * q))


@functools.cache
def key(bits=1024, e=65537, seed=1):
    return numbers(bits, e, seed).private_key()


def text(v):
    if isinstance(v, bytes) and len(v) > 40:
        return f'{len(v)} bytes {v.hex()}'
    if isinstance(v, (int, str, bytes, tuple, list, bool, type(None))):
        return repr(v)
    return f'<{type(v).__module__}.{type(v).__qualname__}>'


def show(name, f, *args, **kwargs):
    """Prints and returns what f returns, or prints its exception."""
    try:
        r = f(*args, **kwargs)
    except Exception as e:
        s = str(e)
        # How a malformed key is malformed is in other words here.
        s = re.sub(r'(Details: ASN\.1 parsing error: ).*', r'\1...', s)
        reason = getattr(e, '_reason', None)
        print(f'{name}: {type(e).__module__}.{type(e).__name__}: {s}' + (f' {reason!r}' if reason is not None else ''))
        return None
    print(f'{name}: {text(r)}')
    return r
