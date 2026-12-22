# The text of floats, ints and strs in JSON, also of many random ones.
import hashlib
import random
import struct

from pydantic_core import to_json, to_jsonable_python

FLOATS = [
    0.0, -0.0, 1.0, -1.5, 0.1, 1e-4, 1e-5, 9.999999999999999e-06, 1e-6, 1e-7, 1.5e-9, 123456789.125, 1e15, 1e16, 9999999999999998.0, 1.5e16, 1e17,
    1e22, 1e23, 1e100, 1e-100, 5e-324, 2.2250738585072014e-308, 1.7976931348623157e308, 786611940535865.25, 0.3, 2 / 3, 1e21, 123456789012345680.0,
    float('inf'), float('-inf'), float('nan'),
]
for f in FLOATS:
    print(repr(f), to_json(f), to_json([f], inf_nan_mode='null'), to_json({f: 1}, inf_nan_mode='strings'))
for n in (0, -1, 2**31, 2**63 - 1, 2**63, -(2**63), -(2**63) - 1, 10**40, -(10**40), True):
    print(n, to_json(n), to_json({n: n}))

r = random.Random(20261223)
floats = [struct.unpack('<d', r.randbytes(8))[0] for _ in range(20000)]
floats += [r.uniform(-1e6, 1e6) for _ in range(5000)] + [round(r.uniform(0, 1000), 2) for _ in range(5000)]
floats += [r.randrange(2**53) / 2 ** r.randrange(12) for _ in range(5000)]
print(hashlib.sha256(to_json(floats)).hexdigest())

STRINGS = ['', 'plain', '"', '\\', '/', '\b\t\n\f\r', '\x00\x1f\x7f\x80', 'é', '€', '\uffff', '\U0001f600', '\U0010ffff', 'a"b\\c\nd', 'é"', '\u2028', '日本語' * 5]
for s in STRINGS:
    print(ascii(s), to_json(s), to_json(s, ensure_ascii=True), to_json({s: s}, ensure_ascii=True), to_json([s], indent=1))
alphabet = [chr(i) for i in range(0x100)] + ['€', '日', '\ud7ff', '\ue000', '\U0001f600', '"', '\\'] * 8
strings = [''.join(r.choices(alphabet, k=r.randrange(12))) for _ in range(5000)]
print(hashlib.sha256(to_json(strings)).hexdigest(), hashlib.sha256(to_json(strings, ensure_ascii=True)).hexdigest())
print(to_jsonable_python(strings) == strings)
for bad in ('\ud800', 'a\udfff', ['\ud800'], {'\ud800': 1}):
    for ascii_ in (False, True):
        try:
            print(to_json(bad, ensure_ascii=ascii_))
        except Exception as e:
            print(type(e).__name__, ascii(str(e)))

print('== indent')
nested = {'a': [], 'b': {}, 'c': [1, [2, {'d': None}]], 'e': (), 'f': [[]], 'g': {'h': {}}}
for indent in (None, 0, 1, 4):
    print(to_json(nested, indent=indent).decode())
print(len(to_json([1], indent=1000)))
