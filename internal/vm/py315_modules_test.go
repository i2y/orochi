package vm

// Differential tests of the modules of numbers, text and data of CPython 3.15.

import "testing"

func TestPy315MathFloatFunctions(t *testing.T) {
	// C leaves open which zero fmax(0.0, -0.0) is, and which NaN comes out of
	// two. orochi's results are those of CPython on arm64 everywhere; the C
	// library of x86-64 has others.
	checkSameAsCPython(t, `
import math, os, struct

arm64 = os.uname().machine in ('arm64', 'aarch64')

def bits(x):
    return struct.pack('>d', x).hex()

def show(label, f):
    try:
        v = f()
    except Exception as e:
        print(label, type(e).__name__ + ':', e)
        return
    if type(v) is not float:
        print(label, repr(v))
    elif arm64 or v:
        print(label, repr(v), bits(v) if arm64 or v == v else '')
    else:
        print(label, abs(v))

vals = [0.0, -0.0, 5e-324, -5e-324, 2.225073858507201e-308,
        2.2250738585072014e-308, 1.5, -1.5, float('inf'), -float('inf'), float('nan')]
for x in vals:
    show(('isnormal', x.hex()), lambda x=x: math.isnormal(x))
    show(('issubnormal', x.hex()), lambda x=x: math.issubnormal(x))
    show(('signbit', x.hex()), lambda x=x: math.signbit(x))

nan = float('nan')
neg_nan = struct.unpack('>d', bytes.fromhex('fff8000000000000'))[0]
payload_nan = struct.unpack('>d', bytes.fromhex('7ff8000000000001'))[0]
signaling_nan = struct.unpack('>d', bytes.fromhex('7ff0000000000001'))[0]
pairs = [(0.0, -0.0), (-0.0, 0.0), (1.5, -2.5), (nan, 1.5), (1.5, nan),
         (nan, nan), (neg_nan, nan), (payload_nan, neg_nan), (signaling_nan, nan),
         (payload_nan, 1.5), (1.5, payload_nan), (signaling_nan, 1.5), (1.5, signaling_nan),
         (signaling_nan, -0.0), (nan, signaling_nan), (float('inf'), 1e308), (-float('inf'), 1e308),
         (float('inf'), -float('inf')), (5e-324, 0.0)]
for x, y in pairs:
    show(('fmax', x.hex(), y.hex()), lambda x=x, y=y: math.fmax(x, y))
    show(('fmin', x.hex(), y.hex()), lambda x=x, y=y: math.fmin(x, y))

for expr in [
    'math.fmax()', 'math.fmax(1)', 'math.fmax(1, 2, 3)', 'math.fmax(None, 1)',
    'math.fmax(1, None)', 'math.fmax(x=1, y=2)', 'math.fmin()',
    'math.fmin("1", 2)', 'math.signbit()', 'math.signbit(None)', 'math.signbit(1, 2)',
    'math.isnormal(None)', 'math.issubnormal(None)',
    'math.fmax(10**10000, 1)', 'math.fmin(1, 10**10000)',
]:
    show(('error', expr), lambda expr=expr: eval(expr))

for name in ('fmax', 'fmin', 'signbit', 'isnormal', 'issubnormal'):
    f = getattr(math, name)
    print(name, f.__module__, f.__qualname__, ascii(f.__doc__), ascii(f.__text_signature__))
`)
}

func TestPy315MathIntegerNamespace(t *testing.T) {
	checkSameAsCPython(t, `
import math, sys

def show(label, f):
    try:
        print(label, ascii(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

mi = math.integer
print('name/doc/package', mi.__name__, ascii(mi.__doc__), ascii(mi.__package__))
print('same-sys', sys.modules.get('math.integer') is mi, sys.modules.get('_math_integer') is mi)
print('names', sorted(x for x in dir(mi) if not x.startswith('__')))
for name in ('comb', 'factorial', 'gcd', 'isqrt', 'lcm', 'perm'):
    f = getattr(math, name)
    g = getattr(mi, name)
    print(name, f is g, f.__self__ is mi, f.__module__, f.__qualname__, ascii(f.__text_signature__), ascii(f.__doc__))

import math.integer as direct
print('direct', direct is mi, direct.__name__)
import _math_integer
print('private', _math_integer is mi, _math_integer.__name__)

print('values', math.gcd(), math.gcd(-12, 18, 30), math.lcm(), math.lcm(-4, 6), math.isqrt(0), math.isqrt(15),
      math.factorial(20), math.perm(5), math.perm(5, 2), math.comb(5, 2), math.comb(100, 50))
for expr in [
    'math.gcd(None)', 'math.lcm(1.5)', 'math.isqrt(-1)', 'math.isqrt(1.5)',
    'math.factorial(-1)', 'math.factorial(2**100)', 'math.perm(-1)', 'math.perm(1, -1)',
    'math.perm(2**100, 2**100)', 'math.comb(-1, 0)', 'math.comb(1, -1)', 'math.comb(2**100, 2**99)',
    'math.integer.gcd()', 'math.integer.comb(5, 2)', 'math.factorial()', 'math.gcd(a=1)',
]:
    show(('error', expr), lambda expr=expr: eval(expr))
`)
}

func TestPy315MathLogHugeIndex(t *testing.T) {
	checkSameAsCPython(t, `
import math

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

class Huge:
    def __index__(self):
        print('Huge index')
        return 10**10000

class HugeSub(int):
    pass

class BadIndex:
    def __index__(self):
        print('BadIndex index')
        return 1.5

class FloatAndIndex:
    def __float__(self):
        print('FloatAndIndex float')
        return 2.0
    def __index__(self):
        print('FloatAndIndex index')
        return 10**10000

for obj in (Huge(), HugeSub(10**10000), FloatAndIndex()):
    for name in ('log', 'log2', 'log10'):
        show((type(obj).__name__, name), lambda obj=obj, name=name: getattr(math, name)(obj))
show('log-base-huge', lambda: math.log(Huge(), 10))
show('log-zero-index', lambda: math.log(type('Z', (), {'__index__': lambda self: 0})()))
show('log-negative-index', lambda: math.log(type('N', (), {'__index__': lambda self: -1})()))
try:
    math.log(BadIndex())
except Exception as e:
    print('bad-index', type(e).__name__)
`)
}

func TestPy315MathIsqrtIntSubclassCompare(t *testing.T) {
	checkSameAsCPython(t, `
import math

class Lie(int):
    def __lt__(self, other):
        print('Lie lt called')
        return False

class Boom(int):
    def __lt__(self, other):
        print('Boom lt called')
        raise RuntimeError('must not be called')

for cls in (Lie, Boom):
    for n in (15, 2**64, 2**100 + 12345):
        try:
            print(cls.__name__, n, math.isqrt(cls(n)))
        except Exception as e:
            print(cls.__name__, n, type(e).__name__ + ':', e)
`)
}

func TestPy315MathIntegerImportForms(t *testing.T) {
	checkSameAsCPython(t, `
import math.integer as mi
import math, sys
print(mi is math.integer, sys.modules.get('math.integer') is mi, sys.modules.get('_math_integer') is mi)
`)
	checkSameAsCPython(t, `
import _math_integer as mi
import sys
print(mi.__name__, sys.modules.get('math.integer'), sys.modules.get('_math_integer') is mi, 'math' in sys.modules)
`)
}

func TestPy315BinasciiAlphabetsAndDocs(t *testing.T) {
	checkSameAsCPython(t, `
import binascii

for name in sorted(x for x in dir(binascii) if x.endswith('ALPHABET')):
    print(name, getattr(binascii, name))
for name in ('b2a_base64', 'a2b_base64', 'b2a_base32', 'a2b_base32', 'b2a_base85', 'a2b_base85',
             'b2a_ascii85', 'a2b_ascii85', 'a2b_hex', 'unhexlify', 'hexlify', 'b2a_hex'):
    f = getattr(binascii, name)
    print(name, ascii(f.__text_signature__), ascii(f.__doc__))
`)
}

func TestPy315BinasciiBase64(t *testing.T) {
	checkSameAsCPython(t, `
import binascii

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

data = bytes(range(256)) + b'abc'
for n in list(range(8)) + [45, 256, len(data)]:
    d = data[:n]
    for kw in ({}, {'padded': False}, {'newline': False}, {'wrapcol': 1}, {'wrapcol': 4}, {'wrapcol': 7, 'newline': False}):
        show(('b64e', n, kw), lambda d=d, kw=kw: binascii.b2a_base64(d, **kw))
for kw in ({'alphabet': binascii.URLSAFE_BASE64_ALPHABET}, {'alphabet': binascii.CRYPT_ALPHABET, 'padded': False}):
    show(('b64e-alpha', kw), lambda kw=kw: binascii.b2a_base64(b'\xfb\xff\xfeabc', **kw))

encoded = [b'', b'YQ==', b'YWI=', b'YWJj', b'YQ==\n', b'Y Q==', b'YQ==\x00', b'YQ', b'YWI', b'YWJj', b'AAAA\nAAAA']
for s in encoded:
    for kw in ({}, {'padded': False}, {'strict_mode': True}, {'ignorechars': b' \x00\n'}, {'strict_mode': False, 'ignorechars': b' \x00\n'}):
        show(('b64d', s, kw), lambda s=s, kw=kw: binascii.a2b_base64(s, **kw))
for s in (b'AB==', b'AC==', b'AAA=', b'AAB=', b'AAAA', b'AABA'):
    show(('b64canon', s), lambda s=s: binascii.a2b_base64(s, canonical=True))
    show(('b64plain', s), lambda s=s: binascii.a2b_base64(s))
for s in (b'=AAA', b'A===', b'AA==AA', b'AA==A', b'AA=A', b'A', b'AAAAA', b'AA==\nAA'):
    show(('b64err', s), lambda s=s: binascii.a2b_base64(s, strict_mode=True))
for kw in ({'alphabet': binascii.URLSAFE_BASE64_ALPHABET}, {'alphabet': binascii.CRYPT_ALPHABET}):
    show(('b64d-alpha', kw), lambda kw=kw: binascii.a2b_base64(binascii.b2a_base64(b'\xfb\xff\xfeabc', **kw), **kw))
for expr in [
    "binascii.b2a_base64(b'x', alphabet=b'a')",
    "binascii.b2a_base64(b'x', alphabet='abcdef')",
    "binascii.a2b_base64(b'x', alphabet=b'a')",
    "binascii.a2b_base64(b'x', alphabet='abcdef')",
    "binascii.b2a_base64(b'x', wrapcol=-1)",
    "binascii.b2a_base64(b'x', wrapcol=2**63)",
    "binascii.b2a_base64(b'x', 1)",
    "binascii.b2a_base64(data=b'x')",
    "binascii.a2b_base64(b'x', strict_mode=None)",
    "binascii.a2b_base64(b'x', ignorechars=1)",
]:
    show(('b64call', expr), lambda expr=expr: eval(expr))
`)
}

func TestPy315BinasciiBase32(t *testing.T) {
	checkSameAsCPython(t, `
import binascii

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

data = bytes(range(251))
for n in list(range(11)) + [250, 251]:
    d = data[:n]
    for kw in ({}, {'padded': False}, {'wrapcol': 1}, {'wrapcol': 8}, {'wrapcol': 9}):
        show(('b32e', n, kw), lambda d=d, kw=kw: binascii.b2a_base32(d, **kw))
show('b32e-hex', lambda: binascii.b2a_base32(b'abcdef', alphabet=binascii.BASE32HEX_ALPHABET))
for s in (b'', b'MY======', b'MZXQ====', b'MZXW6===', b'MZXW6YQ=', b'MZXW6YTB', b'MY', b'MZXQ', b'MZXW6', b'MZXW6YQ', b'MZXW6YTB'):
    for kw in ({}, {'padded': False}, {'ignorechars': b' \n'}):
        show(('b32d', s, kw), lambda s=s, kw=kw: binascii.a2b_base32(s + (b' ' if kw.get('ignorechars') else b''), **kw))
for s in (b'MF======', b'ME======', b'MZXF====', b'MZXW6YTB', b'MZXW6YTC'):
    show(('b32canon', s), lambda s=s: binascii.a2b_base32(s, canonical=True))
for s in (b'=AAAAAAA', b'A', b'AAA', b'AAAAAA', b'AAAAAAAAA', b'AA======AA', b'AA==AA', b'AA======'):
    show(('b32err', s), lambda s=s: binascii.a2b_base32(s))
for expr in [
    "binascii.b2a_base32(b'x', alphabet=b'a')",
    "binascii.a2b_base32(b'x', alphabet=b'a')",
    "binascii.b2a_base32(b'x', alphabet='abcdef')",
    "binascii.a2b_base32(b'x', alphabet='abcdef')",
    "binascii.b2a_base32(b'x', wrapcol=-1)",
    "binascii.b2a_base32(b'x', wrapcol=2**63)",
    "binascii.a2b_base32(b'x', ignorechars=1)",
]:
    show(('b32call', expr), lambda expr=expr: eval(expr))
`)
}

func TestPy315BinasciiAscii85(t *testing.T) {
	checkSameAsCPython(t, `
import binascii

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

parts = [b'', b'a', b'ab', b'abc', b'abcd', b'\0\0\0\0', b'    ', b'abcd\0', bytes(range(32))]
for d in parts:
    for kw in ({}, {'foldspaces': True}, {'pad': True}, {'adobe': True}, {'wrapcol': 1}, {'wrapcol': 2, 'adobe': True}, {'wrapcol': 5}):
        show(('a85e', d, kw), lambda d=d, kw=kw: binascii.b2a_ascii85(d, **kw))
for s in (b'', b'z', b'y', b'zz', b'!!!!!', b'<~z~>', b'<~!!!!~>', b'0e', b'0eN', b'0eNr', b'0eNr!'):
    for kw in ({}, {'foldspaces': True}, {'adobe': True}, {'ignorechars': b' \n'}, {'canonical': True}):
        show(('a85d', s, kw), lambda s=s, kw=kw: binascii.a2b_ascii85(s, **kw))
for s in (b'uuuuu', b'v!!!!', b'zzzzz', b'a', b'az', b'!!!!!'):
    show(('a85err', s), lambda s=s: binascii.a2b_ascii85(s))
for expr in [
    "binascii.a2b_ascii85(b'z', adobe=True)",
    "binascii.a2b_ascii85(b'<~z', adobe=True)",
    "binascii.a2b_ascii85(b'<~z~>x', adobe=True)",
    "binascii.a2b_ascii85(b'y')",
    "binascii.a2b_ascii85(b'y', foldspaces=True)",
    "binascii.b2a_ascii85(b'x', wrapcol=-1)",
    "binascii.b2a_ascii85(b'x', wrapcol=2**63)",
    "binascii.a2b_ascii85(b'x', ignorechars=1)",
]:
    show(('a85call', expr), lambda expr=expr: eval(expr))
`)
}

func TestPy315BinasciiBase85(t *testing.T) {
	checkSameAsCPython(t, `
import binascii

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

parts = [b'', b'a', b'ab', b'abc', b'abcd', b'\0\0\0\0', b'abcd\0', bytes(range(32))]
for d in parts:
    for kw in ({}, {'pad': True}, {'wrapcol': 1}, {'wrapcol': 5}, {'alphabet': binascii.Z85_ALPHABET}):
        show(('b85e', d, kw), lambda d=d, kw=kw: binascii.b2a_base85(d, **kw))
for s in (b'', b'0', b'00', b'000', b'0000', b'00000', b'vpA.S', b'0e', b'0eN', b'0eNr', b'0eNr!'):
    for kw in ({}, {'ignorechars': b' \n'}, {'canonical': True}):
        show(('b85d', s, kw), lambda s=s, kw=kw: binascii.a2b_base85(s, **kw))
show('b85z85', lambda: binascii.a2b_base85(binascii.b2a_base85(bytes(range(64)), alphabet=binascii.Z85_ALPHABET), alphabet=binascii.Z85_ALPHABET))
for s in (b'uuuuu', b'v!!!!', b'a', b'0000!', b'00001'):
    show(('b85err', s), lambda s=s: binascii.a2b_base85(s))
for expr in [
    "binascii.b2a_base85(b'x', alphabet=b'a')",
    "binascii.a2b_base85(b'x', alphabet=b'a')",
    "binascii.b2a_base85(b'x', alphabet='abcdef')",
    "binascii.a2b_base85(b'x', alphabet='abcdef')",
    "binascii.b2a_base85(b'x', wrapcol=-1)",
    "binascii.b2a_base85(b'x', wrapcol=2**63)",
    "binascii.a2b_base85(b'x', ignorechars=1)",
]:
    show(('b85call', expr), lambda expr=expr: eval(expr))
`)
}

func TestPy315BinasciiHex(t *testing.T) {
	checkSameAsCPython(t, `
import binascii

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

for s in (b'', b'00', b'0', b'012', b'01 23', b'01:23', b'0x', b'xx', '01 23'):
    for kw in ({}, {'ignorechars': b' :'}, {'ignorechars': b'x'}):
        show(('hexd', s, kw), lambda s=s, kw=kw: binascii.a2b_hex(s, **kw))
        show(('unhex', s, kw), lambda s=s, kw=kw: binascii.unhexlify(s, **kw))
for n in (1, -1, 2, -2, 100, -100, 2**63-1, -2**63, 2**63, 2**100, -2**100):
    show(('hexe', n), lambda n=n: binascii.hexlify(b'abcdef', b':', n))
for expr in [
    "binascii.a2b_hex(b'00', ignorechars=1)",
    "binascii.a2b_hex(b'00', 1)",
    "binascii.hexlify(b'x', bytes_per_sep='x')",
]:
    show(('hexcall', expr), lambda expr=expr: eval(expr))
`)
}

func TestPy315BinasciiCPythonEdges(t *testing.T) {
	checkSameAsCPython(t, `
import binascii

def out(v):
    if type(v) is bytes and len(v) > 80:
        return (len(v), v[:20], v[-20:], sum(v))
    return v

def show(label, f):
    try:
        print(label, repr(out(f())))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

def check_ignore(func, prefix):
    empty = b''
    data = b'\n \n'
    ignorechars = b' \n'
    for label, call in [
        ('empty', lambda: func(empty, ignorechars=ignorechars)),
        ('empty-empty', lambda: func(empty, ignorechars=empty)),
        ('data', lambda: func(data, ignorechars=ignorechars)),
        ('data-empty', lambda: func(data, ignorechars=empty)),
        ('data-no-space', lambda: func(data, ignorechars=ignorechars[1:])),
        ('data-no-newline', lambda: func(data, ignorechars=ignorechars[:-1])),
        ('str', lambda: func(empty, ignorechars='')),
        ('list', lambda: func(empty, ignorechars=[])),
        ('none', lambda: func(empty, ignorechars=None)),
    ]:
        show((prefix, label), call)

check_ignore(binascii.a2b_base64, 'b64ignore')
check_ignore(binascii.a2b_base32, 'b32ignore')
check_ignore(binascii.a2b_base85, 'b85ignore')
for data, ign in [
    (b'\nab==', b'\n'), (b'ab:(){:|:&};:==', b':;(){}|&'), (b'a\x00b==', b'\x00'),
    (b'ab=:=', b':'), (b'ab==:', b':'), (b'abc=:', b':'), (b'\r\n', b'\r'), (b'\r\n', b'\r\n'),
    (b'*\n', b'*'), (b'*\n', b'*\n'),
]:
    show(('b64invalid', data, ign, False), lambda data=data: binascii.a2b_base64(data))
    show(('b64invalid', data, ign, True), lambda data=data, ign=ign: binascii.a2b_base64(data, ignorechars=ign))
show('b64alphaignore', lambda: binascii.a2b_base64(b'+A-/B_', ignorechars=b'+/-_'))
show('b64alphaignore-url', lambda: binascii.a2b_base64(b'+A-/B_', ignorechars=b'+/-_', alphabet=binascii.URLSAFE_BASE64_ALPHABET))

for payload in [b'', b'\x00', b'\xff', b'ab\x00', b'abc', bytes(range(256)), bytes((i * 37 + i // 7) % 256 for i in range(1024))]:
    for enc, dec, name in [
        (binascii.b2a_base64, binascii.a2b_base64, 'b64'),
        (binascii.b2a_base32, binascii.a2b_base32, 'b32'),
        (binascii.b2a_base85, binascii.a2b_base85, 'b85'),
        (binascii.b2a_ascii85, binascii.a2b_ascii85, 'a85'),
    ]:
        show(('roundtrip', name, len(payload)), lambda payload=payload, enc=enc, dec=dec: (enc(payload), dec(enc(payload), canonical=True) == payload))

for payload in [b'\x00', b'\xff', b'ab\x00']:
    canonical_enc = binascii.b2a_base85(payload)
    accepted = []
    for digit in binascii.BASE85_ALPHABET:
        candidate = canonical_enc[:-1] + bytes([digit])
        try:
            result = binascii.a2b_base85(candidate, canonical=True)
            if result == payload:
                accepted.append(candidate)
        except binascii.Error:
            pass
    print('b85unique', payload, accepted, canonical_enc)
    canonical_enc = binascii.b2a_ascii85(payload)
    accepted = []
    for digit in range(33, 118):
        candidate = canonical_enc[:-1] + bytes([digit])
        try:
            result = binascii.a2b_ascii85(candidate, canonical=True)
            if result == payload:
                accepted.append(candidate)
        except binascii.Error:
            pass
    print('a85unique', payload, accepted, canonical_enc)

for s in [b'V', b'0', b'VF', b'VPa!s', b'!!!!!', b'z', b'z!!!!!', b'zz', b'<~@:E_W~>']:
    show(('canon85', s), lambda s=s: binascii.a2b_base85(s, canonical=True))
    show(('canona85', s), lambda s=s: binascii.a2b_ascii85(s, canonical=True, adobe=s.startswith(b'<~')))
for s in [b'}', b'|O', b'|Nt', b'|NsD', b'|NsC1', b'|NsC0~', b'|NsC0|NsC0|NsD0', b'\xda', b'00\0\0', b'Z )*']:
    show(('b85err2', s), lambda s=s: binascii.a2b_base85(s))
for s in [b'\n', b'<~ ~>', b'z|z', b'zz!!|', b'<~B P~@~>', b'zy}']:
    for kw in ({'ignorechars': b'\n'}, {'ignorechars': b' |!z<~>y}', 'foldspaces': True, 'adobe': True}):
        show(('a85ignore2', s, kw), lambda s=s, kw=kw: binascii.a2b_ascii85(s, **kw))

for n in (255, 256, 511, 512, 513, 1024, 4096):
    data = bytes((i * 37 + i // 7) % 256 for i in range(n))
    for label, call in [
        ('b64', lambda data=data: binascii.b2a_base64(data, wrapcol=76)),
        ('b32', lambda data=data: binascii.b2a_base32(data, wrapcol=64)),
        ('b85', lambda data=data: binascii.b2a_base85(data, wrapcol=75)),
        ('a85', lambda data=data: binascii.b2a_ascii85(data, wrapcol=75, adobe=True)),
    ]:
        show(('large', label, n), call)
`)
}

func TestPy315BinasciiPaddingMatrix(t *testing.T) {
	checkSameAsCPython(t, `
import binascii

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

base32_cases = [
 b'a', b'AA-', b'ABCDE==!', b'ab:(){:|:&};:==',
 b'AB======C', b'AB======CD', b'ABCD====E', b'ABCDE===FGH', b'ABCDEFG=H', b'432Z====55555555',
 b'BE======EF', b'BEEF====C', b'BEEFC===AK', b'BEEFCAK=E',
 b'BE=======', b'BE========', b'BEEF=====', b'BEEF======', b'BEEFC====', b'BEEFC=====',
 b'BEEFCAK==', b'BEEFCAK===', b'BEEFCAKE=', b'BEEFCAKE=========',
 b'=', b'==', b'========', b'=========', b'=BEEFCAKE', b'=========BEEFCAKE', b' =BEEFCAKE',
 b'AB', b'ABCD', b'ABCDE', b'ABCDEFG', b'BE=', b'BE=====', b'BEEFC==',
 b'BE=EF===', b'BE==EF==', b'BEEF=C==', b'BEEFC=AK',
 b'A', b'ABC', b'ABCDEF', b'ABCDEFGHI', b'ABCDEFGHIJK', b'ABCDEFGHIJKLMN',
 b'A=', b'A===', b'ABC====', b'ABCDEF=', b'B=E=====', b'B==E====', b'BEE=F===', b'BEE==F==',
 b'BEEFCA=K', b'BEEFCA=====K', b' A', b' ABC', b' ABCDEF', b' A=======', b' ABC=====',
]
for s in base32_cases:
    for kw in ({}, {'ignorechars': b' '}, {'ignorechars': b'='}, {'padded': False}, {'padded': False, 'ignorechars': b'='}):
        show(('b32matrix', s, kw), lambda s=s, kw=kw: binascii.a2b_base32(s, **kw))
for s in [b'AB======', b'AD======', b'AAAB====', b'AAAP====', b'AAAAB===', b'AAAAAAB=', b'AAAAAAH=',
          b'AA======', b'AAAA====', b'AAAAA===', b'AAAAAAA=', b'AAAAAAAA']:
    show(('b32canon2', s), lambda s=s: binascii.a2b_base32(s, canonical=True))

base64_cases = [
 b'ab==c=', b'ab==cd', b'abc=d', b'ab', b'ab=', b'abc', b'abcdef', b'abcdef=', b'abcdefg',
 b'a=b=', b'a\nb=', b'a', b'abc', b'abcde', b'abcdefghi', b'a=', b'a==', b'a===', b'abc=',
 b'abcde=', b'abcdefgh=', b'=ab==', b' =abcd', b'i\xb7\x1d', b'ab===', b'ab====',
]
for s in base64_cases:
    for kw in ({}, {'strict_mode': True}, {'strict_mode': True, 'ignorechars': b'='}, {'ignorechars': b' '}, {'padded': False}, {'padded': False, 'ignorechars': b'='}):
        show(('b64matrix', s, kw), lambda s=s, kw=kw: binascii.a2b_base64(s, **kw))

wraps = [b'www.python.org', b'this is a test', b'a test!!!!!!!    ', b'\0' * 56, b'a']
for data in wraps:
    for n in (1, 2, 5, 6, 7, 9, 10, 11, 14, 16, 23, 123):
        show(('a85wrap', data, n), lambda data=data, n=n: binascii.b2a_ascii85(data, wrapcol=n))
        show(('a85wrapa', data, n), lambda data=data, n=n: binascii.b2a_ascii85(data, wrapcol=n, adobe=True))
        show(('b85wrap', data, n), lambda data=data, n=n: binascii.b2a_base85(data, wrapcol=n))
        show(('b32wrap', data, n), lambda data=data, n=n: binascii.b2a_base32(data, wrapcol=n))
        show(('b64wrap', data, n), lambda data=data, n=n: binascii.b2a_base64(data, wrapcol=n))
`)
}

func TestPy315ZlibCombine(t *testing.T) {
	checkSameAsCPython(t, `
import zlib, warnings

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

def warned(label, f):
    with warnings.catch_warnings(record=True) as ws:
        warnings.simplefilter('always')
        try:
            result = repr(f())
        except Exception as e:
            result = type(e).__name__ + ': ' + str(e)
    print(label, result, [(w.category.__name__, str(w.message)) for w in ws])

data = bytes((i * 37 + i // 5) % 256 for i in range(10000))
for n in (0, 1, 2, 3, 17, 100, 4096, 9999, 10000):
    a, b = data[:n], data[n:]
    print('split', n,
          zlib.adler32_combine(zlib.adler32(a), zlib.adler32(b), len(b)) == zlib.adler32(data),
          zlib.crc32_combine(zlib.crc32(a), zlib.crc32(b), len(b)) == zlib.crc32(data),
          zlib.adler32_combine(zlib.adler32(a), zlib.adler32(b), len(b)),
          zlib.crc32_combine(zlib.crc32(a), zlib.crc32(b), len(b)))
for length in (0, 1, 2, 31, 32, 65520, 65521, 65522, 2**31-1, 2**31, 2**32, 2**62, 2**63-1):
    show(('len', length), lambda length=length: (zlib.adler32_combine(0x12345678, 0x9abcdef0, length),
                                                  zlib.crc32_combine(0x12345678, 0x9abcdef0, length)))
for expr in [
    'zlib.adler32_combine(1, 1, -1)', 'zlib.crc32_combine(1, 1, -1)',
    'zlib.adler32_combine(1, 1, -(2**63))', 'zlib.adler32_combine(1, 1, 2**63)',
    'zlib.adler32_combine(1, 1, 1.0)', 'zlib.adler32_combine(1, 1, None)',
    'zlib.adler32_combine(1, 1, True)', 'zlib.crc32_combine(1, 1, False)',
    'zlib.adler32_combine(1.0, 1, 1)', 'zlib.adler32_combine(1, None, 1)',
    'zlib.adler32_combine(1, 1)', 'zlib.adler32_combine(1, 1, 1, 1)',
    'zlib.adler32_combine(adler1=1, adler2=1, len2=1)',
]:
    show(('call', expr), lambda expr=expr: eval(expr))
for value in (-2, -1, 0, 1, 2**31-1, 2**31, 2**32-1, 2**32, 2**64-1, 2**64, 2**100):
    warned(('checksum-value', value), lambda value=value: (zlib.adler32_combine(value, value, 1),
                                                            zlib.crc32_combine(value, value, 1),
                                                            zlib.adler32(b'', value), zlib.crc32(b'', value)))
class I(int): pass
class Idx:
    def __index__(self): return 3
for x in (I(2), Idx()):
    show(('len-type', type(x).__name__), lambda x=x: (zlib.adler32_combine(1, 1, x), zlib.crc32_combine(1, 1, x)))
    show(('checksum-type', type(x).__name__), lambda x=x: (zlib.adler32(b'', x), zlib.crc32(b'', x)))
`)
}

func TestPy315ZlibModuleGetattr(t *testing.T) {
	checkSameAsCPython(t, `
import zlib, warnings

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

print('dir', '__version__' in dir(zlib), '__version__' in vars(zlib), '__getattr__' in dir(zlib))
print('doc', repr(zlib.__doc__))
with warnings.catch_warnings(record=True) as ws:
    warnings.simplefilter('always')
    show('version1', lambda: zlib.__version__)
    show('version2', lambda: getattr(zlib, '__version__'))
    print('warnings', [(w.category.__name__, str(w.message)) for w in ws])
for arg in ('x', '__version__', 1, None):
    show(('module-getattr', arg), lambda arg=arg: zlib.__getattr__(arg))
show('module-getattr-noargs', lambda: zlib.__getattr__())
show('module-getattr-twoargs', lambda: zlib.__getattr__('x', 'y'))
print('ga attrs', zlib.__getattr__.__name__, zlib.__getattr__.__module__, repr(zlib.__getattr__.__doc__))
`)
}

func TestPy315ZlibNegativeAndFlush(t *testing.T) {
	checkSameAsCPython(t, `
import zlib

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

data = zlib.compress(b'hello world')
for expr in [
    "zlib.decompress(data, bufsize=-1)", "zlib.decompress(data, bufsize=-100)",
    "zlib.decompress(data, bufsize=0)", "zlib.decompress(data, bufsize=1)",
    "zlib.decompressobj().decompress(data, -1)",
    "zlib.decompressobj().decompress(data, max_length=-1)",
    "zlib.decompressobj().decompress(data, -100)",
]:
    show(('neg', expr), lambda expr=expr, data=data: eval(expr))
for length in (0, 1, 5, 100):
    d = zlib.decompressobj()
    print('pre', length, d.decompress(data))
    show(('flush1', length), lambda d=d, length=length: d.flush(length))
    show(('flush2', length), lambda d=d, length=length: d.flush(length))
    show(('after', length), lambda d=d: d.decompress(b''))
    print('attrs', length, d.eof, d.unused_data, d.unconsumed_tail)
d = zlib.decompressobj()
print('trailing', d.decompress(data + b'junk'), d.unused_data, d.eof)
show('flush-trailing', lambda: d.flush())
print('trailing-attrs', d.eof, d.unused_data, d.unconsumed_tail)
for n in (1, 5, 11):
    d = zlib.decompressobj()
    print('max', n, d.decompress(data, n), d.unconsumed_tail, d.eof)
    show(('maxflush', n), lambda d=d: d.flush())
`)
}

func TestPy315ZlibDecompressorType(t *testing.T) {
	checkSameAsCPython(t, `
import zlib

def mask(s):
    out = []
    i = 0
    while True:
        j = s.find(' at 0x', i)
        if j < 0:
            out.append(s[i:])
            return ''.join(out)
        k = j + 6
        while k < len(s) and s[k] in '0123456789abcdef':
            k += 1
        out.append(s[i:j] + ' at 0x?')
        i = k

def show(label, f):
    try:
        print(label, mask(repr(f())))
    except Exception as e:
        print(label, type(e).__name__ + ':', mask(str(e)))

z = zlib._ZlibDecompressor
print('type', z.__name__, z.__qualname__, z.__module__, repr(z.__doc__), repr(getattr(z, '__text_signature__', '?')))
print('new', repr(z.__new__.__doc__), repr(getattr(z.__new__, '__text_signature__', '?')))
print('dict', sorted(z.__dict__))
for name in sorted(z.__dict__):
    m = z.__dict__[name]
    print('member', name, type(m).__name__, repr(m.__doc__), repr(getattr(m, '__text_signature__', '?')))
for expr in [
    'zlib._ZlibDecompressor()', 'zlib._ZlibDecompressor(15)', 'zlib._ZlibDecompressor(wbits=15)',
    'zlib._ZlibDecompressor(1, 2, 3)', 'zlib._ZlibDecompressor(wbits=1)',
    'zlib._ZlibDecompressor(zdict=1)', "zlib._ZlibDecompressor(wbits='x')",
    'zlib._ZlibDecompressor(15, b"x", bad=1)', 'zlib._ZlibDecompressor(15, wbits=15)',
]:
    show(('ctor', expr), lambda expr=expr: eval(expr))
o = zlib._ZlibDecompressor()
for name in ('eof', 'unused_data', 'needs_input', 'x'):
    show(('set', name), lambda name=name: setattr(o, name, 1))
for tp in (type(zlib.compressobj()), type(zlib.decompressobj()), zlib._ZlibDecompressor):
    show(('settype', tp.__name__), lambda tp=tp: setattr(tp, 'x', 1))
`)
}

func TestPy315MultibyteStatefulErrors(t *testing.T) {
	checkSameAsCPython(t, `
import codecs, io

text = '\u4e16\u4e16'
encoding = 'iso-2022-jp'
expected = b'\x1b$B@$@$'
reset = b'\x1b(B'

def outcome(f):
    try:
        return ('ok', repr(f()))
    except Exception as e:
        return ('err', type(e).__name__, str(e))

for final in (False, True):
    encoder = codecs.getincrementalencoder(encoding)()
    state = encoder.getstate()
    print('initial-error', final, outcome(lambda: encoder.encode(text + '\U0001f600', final)), encoder.getstate() == state, encoder.getstate())
    print('after-error', final, encoder.encode(text), encoder.getstate())
encoder = codecs.getincrementalencoder(encoding)()
print('plain', encoder.encode(text))
state = encoder.getstate()
for final in (False, True):
    print('shift-error', final, outcome(lambda: encoder.encode('a\U0001f600', final)), encoder.getstate() == state, encoder.getstate())
print('shift-ascii', encoder.encode('a'))

for chunks in (0, 1, 2):
    stream = io.BytesIO()
    writer = codecs.getwriter(encoding)(stream)
    writer.reset()
    print('reset-empty', chunks, stream.getvalue())
    for _ in range(chunks):
        writer.write(text)
        writer.reset()
    print('reset-written', chunks, stream.getvalue())
    writer.reset()
    print('reset-again', chunks, stream.getvalue())

stream = io.BytesIO()
writer = codecs.getwriter(encoding)(stream)
print('writer-error', outcome(lambda: writer.write(text + '\U0001f600')), stream.getvalue())
writer.write(text)
print('writer-after-error', stream.getvalue())
`)
}

func TestPy315FunctoolsPartialKeywords(t *testing.T) {
	checkSameAsCPython(t, `
import functools

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

def f(*args, **kwargs):
    return args, kwargs

def g(a, b, c=0, **kw):
    return a, b, c, kw

cases = []
p = functools.partial(f, 1)
cases.append(('empty-kw-call', lambda: p(x=2)))
cases.append(('empty-kw-pos-call', lambda: p(7, x=2, y=3)))
p = functools.partial(f, functools.Placeholder, 3)
cases.append(('ph-kw-call', lambda: p(2, x=4)))
cases.append(('ph-two-kw-call', lambda: p(2, 9, x=4, y=5)))
p = functools.partial(f, 1, x=1, y=1)
cases.append(('merge-override', lambda: p(2, x=9, z=3)))
cases.append(('merge-no-override', lambda: p(2, z=3)))
cases.append(('merge-empty-call', lambda: p()))
p = functools.partial(f, functools.Placeholder, 3, x=1, y=1)
cases.append(('ph-merge-override', lambda: p(2, 8, x=9, z=3)))
p = functools.partial(g, 1, c=10)
cases.append(('named-override', lambda: p(2, c=30, x=4)))
cases.append(('named-positional', lambda: p(2, 3, x=4)))
for label, call in cases:
    show(label, call)
print('reduce-doc', repr(functools.reduce.__doc__), repr(functools.reduce.__text_signature__))
`)
}

func TestPy315ItertoolsNegativeArgs(t *testing.T) {
	checkSameAsCPython(t, `
import itertools

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

show('tee-neg', lambda: itertools.tee([], -1))
show('tee-neg1', lambda: itertools.tee([1], -100))
show('comb-neg', lambda: itertools.combinations(range(3), -1))
show('comb-negbig', lambda: itertools.combinations(range(3), -2**70))
show('cwr-neg', lambda: itertools.combinations_with_replacement(range(3), -1))
show('comb-precedence', lambda: itertools.combinations(1, -1))
show('cwr-precedence', lambda: itertools.combinations_with_replacement(1, -1))
show('comb-precedence2', lambda: itertools.combinations(None, -1))
show('perm-neg', lambda: itertools.permutations(range(3), -1))
show('tee-n0', lambda: itertools.tee([], 0))
show('comb-r0', lambda: list(itertools.combinations(range(3), 0)))
show('cwr-r0', lambda: list(itertools.combinations_with_replacement(range(3), 0)))
show('tee-str', lambda: itertools.tee([], 'x'))
show('comb-str', lambda: itertools.combinations(range(3), 'x'))
show('comb-float', lambda: itertools.combinations(range(3), 1.5))
show('tee-index', lambda: len(itertools.tee([], 1 if True else 2)))
class Idx:
    def __index__(self): return -3
show('tee-index-neg', lambda: itertools.tee([], Idx()))
show('comb-index-neg', lambda: itertools.combinations(range(3), Idx()))
show('cwr-index-neg', lambda: itertools.combinations_with_replacement(range(3), Idx()))
`)
}

func TestPy315JsonScanstringClinic(t *testing.T) {
	checkSameAsCPython(t, `
import _json

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

print('scan-ts', repr(_json.scanstring.__text_signature__))
print('scan-doc', repr(_json.scanstring.__doc__))
print('eba-ts', repr(_json.encode_basestring_ascii.__text_signature__))
print('eb-ts', repr(_json.encode_basestring.__text_signature__))
print('eba-doc', repr(_json.encode_basestring_ascii.__doc__))
print('eb-doc', repr(_json.encode_basestring.__doc__))
show('scan-0args', lambda: _json.scanstring())
show('scan-1arg', lambda: _json.scanstring('x'))
show('scan-4args', lambda: _json.scanstring('x', 0, True, 4))
show('scan-5args', lambda: _json.scanstring('x', 0, True, 4, 5))
show('scan-nonstr', lambda: _json.scanstring(42, 0))
show('scan-none', lambda: _json.scanstring(None, 0))
show('scan-bytes', lambda: _json.scanstring(b'x', 0))
show('scan-list', lambda: _json.scanstring([], 0))
show('scan-kwarg', lambda: _json.scanstring('x', 0, strict=True))
show('scan-kwarg2', lambda: _json.scanstring(pystr='x', end=0))
show('scan-endstr', lambda: _json.scanstring('x', 'a'))
show('scan-endfloat', lambda: _json.scanstring('x', 1.5))
show('scan-endobj', lambda: _json.scanstring('x', object()))
show('scan-endhuge', lambda: _json.scanstring('x', 2**70))
show('scan-end-none', lambda: _json.scanstring('x', None))
class I:
    def __index__(self): return 0
show('scan-end-index-obj', lambda: _json.scanstring('"a"', I()))
class BadBool:
    def __bool__(self): 1/0
show('scan-strict-bad', lambda: _json.scanstring('"a"', 0, BadBool()))
show('scan-strict-bad2', lambda: _json.scanstring('"a"', 0, BadBool()))
show('scan-strict-zero', lambda: _json.scanstring('"a"', 0, 0))
show('scan-strict-empty', lambda: _json.scanstring('"a"', 0, ''))
show('scan-basic', lambda: _json.scanstring('"abc"', 0))
show('scan-strict3', lambda: _json.scanstring('"a\\x"', 0, strict=1))
show('eba-nonstr', lambda: _json.encode_basestring_ascii(42))
show('eb-nonstr', lambda: _json.encode_basestring(42))
show('eba-none', lambda: _json.encode_basestring_ascii(None))
show('eba-bytes', lambda: _json.encode_basestring_ascii(b'x'))
show('eba-basic', lambda: _json.encode_basestring_ascii('a"b\\n'))
show('eb-basic', lambda: _json.encode_basestring('a"b\\né'))
show('eba-0args', lambda: _json.encode_basestring_ascii())
show('eba-2args', lambda: _json.encode_basestring_ascii('a', 'b'))
show('eba-kwarg', lambda: _json.encode_basestring_ascii(pystr='a'))
`)
}

func TestPy315JsonScanstringUnicodeEscapeEnd(t *testing.T) {
	checkSameAsCPython(t, jsonPrelude+`
# The end of a \\uXXXX escape at the end of the input is not the invalid
# escape of 3.14: the string is unterminated.
show(_json.scanstring, '"\\u0041', 1)
show(_json.scanstring, '"\\u004', 1)
show(_json.scanstring, '"\\u00', 1)
show(_json.scanstring, '"\\u0', 1)
show(_json.scanstring, '"\\u', 1)
show(_json.scanstring, '"\\', 1)
show(_json.scanstring, '"\\u0041"', 1)
show(_json.scanstring, '"\\u00ff"', 1)
show(_json.scanstring, '"\\u0041x"', 1)
show(loads, '"\\u0041')
show(loads, '"\\u0041')
show(loads, '"\\u0041"')
`)
}

func TestPy315JsonArrayHook(t *testing.T) {
	checkSameAsCPython(t, jsonPrelude+`
show(loads, '[]', array_hook=tuple)
show(loads, '[1, 2]', array_hook=tuple)
show(loads, '[[1], [2, [3]]]', array_hook=tuple)
show(loads, '[{"a": [1]}]', array_hook=tuple)
show(loads, '[  ]', array_hook=tuple)
show(loads, '[\t1 , 2 ]', array_hook=tuple)
show(loads, '[1]', array_hook=lambda x: None)
show(loads, '[1]', array_hook=lambda x: 1/0)
show(loads, '[1]', array_hook=lambda: 5)
show(loads, '{"a": [1, {"b": [2]}]}', array_hook=tuple)
show(loads, '"a"', array_hook=tuple)
show(loads, '[1]', array_hook=42)
show(loads, '[[[[[]]]]]', array_hook=tuple)
show(loads, '[1]', array_hook=list)
d = Decoder(array_hook=tuple)
print('scanner-attr', d.scan_once.__self__ if hasattr(d.scan_once, '__self__') else 'noself')
scan = _json.make_scanner(d)
print('member', scan.array_hook)
print('member-readonly-type', type(type(scan).__dict__['array_hook']).__name__)
try:
    scan.array_hook = list
except (TypeError, AttributeError) as e:
    print('member-set', describe(e))
show(loads, '[1, [2]]')
class Ctx:
    pass
c = Ctx()
c.strict = True
c.object_hook = None
c.object_pairs_hook = None
c.parse_float = float
c.parse_int = int
c.parse_constant = _CONSTANTS.__getitem__
try:
    _json.make_scanner(c)
    print('no-array-hook-attr', 'no error')
except Exception as e:
    print('no-array-hook-attr', describe(e))
c.array_hook = None
sc = _json.make_scanner(c)
print('scanner-made', type(sc).__name__, sc.array_hook)
print('end')
`)
}

func TestPy315ElementTree(t *testing.T) {
	checkSameAsCPython(t, `
import xml.etree.ElementTree as ET
import _elementtree

def mask(s):
    i = s.find(' at 0x')
    while i >= 0:
        j = i + 6
        while j < len(s) and s[j] in '0123456789abcdef':
            j += 1
        s = s[:i] + ' at 0x?' + s[j:]
        i = s.find(' at 0x', i + 1)
    return s

def show(label, f):
    try:
        print(label, mask(repr(f())))
    except Exception as e:
        print(label, type(e).__name__ + ':', mask(str(e)))

a = ET.Element('a')
b = ET.SubElement(a, 'b')
c = ET.Element('c')
show('remove-found', lambda: (a.remove(b), list(a)))
show('remove-missing', lambda: a.remove(c))
show('remove-missing2', lambda: a.remove(b))
d = ET.Element('d')
d.append(ET.Element('e'))
show('remove-missing-nested', lambda: d.remove(b))
show('remove-nonelement', lambda: a.remove(42))
class Eq:
    def __eq__(self, other): return True
    def __repr__(self): return '<EQ>'
e2 = ET.Element('x')
e2.append(ET.Element('y'))
show('remove-eq', lambda: (e2.remove(Eq()), len(e2)))
show('remove-eq-missing', lambda: d.remove(Eq()))
show('attrib-frozendict', lambda: ET.Element('a', frozendict({'x': '1'})).attrib)
show('attrib-kw-frozendict', lambda: ET.Element('a', attrib=frozendict({'x': '1'})).attrib)
show('attrib-bad', lambda: ET.Element('a', 42))
show('attrib-bad-str', lambda: ET.Element('a', 'x'))
show('attrib-kw-bad', lambda: ET.Element('a', attrib=42))
e = ET.Element('a')
show('setter-frozendict', lambda: setattr(e, 'attrib', frozendict({'y': '2'})) or e.attrib)
show('setter-bad', lambda: setattr(e, 'attrib', 42))
# Large input crosses the 1MB chunk boundary of expat_parse_large.
big = '<r>' + '<i x="1">text</i>' * 100000 + '</r>'
p = _elementtree.XMLParser()
show('feed-big', lambda: (p.feed(big), len(p.close())))
buf = big.encode()
p2 = _elementtree.XMLParser()
show('feed-big-bytes', lambda: (p2.feed(buf), len(p2.close())))
p3 = _elementtree.XMLParser()
half = len(buf) // 2
show('feed-split', lambda: (p3.feed(buf[:half]), p3.feed(buf[half:]), len(p3.close())))
`)
}

func TestPy315ElementTreeReadfileEncoding(t *testing.T) {
	checkSameAsCPython(t, `
import xml.etree.ElementTree as ET
import io

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

# A text file whose document declares an encoding: the declaration does
# not apply to already-decoded text.
text = '<?xml version="1.0" encoding="latin-1"?><r>é</r>'
show('str-latin1-decl', lambda: ET.parse(io.StringIO(text)).getroot().text)
text2 = '<?xml version="1.0" encoding="utf-16"?><r>ab</r>'
show('str-utf16-decl', lambda: ET.parse(io.StringIO(text2)).getroot().text)
show('bytes-latin1', lambda: ET.parse(io.BytesIO('<?xml version="1.0" encoding="latin-1"?><r>é</r>'.encode('latin-1'))).getroot().text)
class Reader:
    def __init__(self, chunks):
        self.chunks = chunks
    def read(self, n=-1):
        if not self.chunks:
            return ''
        return self.chunks.pop(0)
# First chunk bytes, then str: no utf-8 forcing after the first chunk.
mixed = Reader(['<?xml version="1.0" encoding="latin-1"?><r>'.encode('latin-1'), 'é</r>'])
show('mixed-bytes-then-str', lambda: ET.parse(mixed).getroot().text)
mixed2 = Reader(['<?xml version="1.0" encoding="latin-1"?><r>', 'é</r>'])
show('str-then-str', lambda: ET.parse(mixed2).getroot().text)
`)
}

func TestPy315PyexpatReentrantParse(t *testing.T) {
	checkSameAsCPython(t, `
import xml.parsers.expat as expat

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

def t1():
    p = expat.ParserCreate()
    def start(name, attrs):
        p.Parse('<x/>', False)
    p.StartElementHandler = start
    p.Parse('<a><b/></a>', True)
show('reentrant-parse', t1)

def t2():
    p = expat.ParserCreate()
    def start(name, attrs):
        p.ParseFile(open('/dev/null', 'rb'))
    p.StartElementHandler = start
    p.Parse('<a><b/></a>', True)
show('reentrant-parsefile', t2)

def t3():
    p = expat.ParserCreate()
    out = []
    def cd(data):
        out.append(data)
        try:
            p.Parse('x', False)
        except RuntimeError as e:
            out.append(type(e).__name__)
    p.CharacterDataHandler = cd
    p.Parse('<a>text</a>', True)
    return out
show('reentrant-in-cd', t3)

def t4():
    p = expat.ParserCreate()
    def end(name):
        p.ParseFile(None)
    p.EndElementHandler = end
    p.Parse('<a></a>', True)
show('reentrant-pf-end', t4)

def t5():
    # Parse outside a handler still works after an error-free parse.
    p = expat.ParserCreate()
    p.Parse('<a>', False)
    p.Parse('</a>', True)
    return 'ok'
show('normal-after', t5)
`)
}

func TestPy315DatetimeClinic(t *testing.T) {
	checkSameAsCPython(t, `
import datetime

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

# constructor argument errors of the clinic conversion
show('date-noargs', lambda: datetime.date())
show('date-4args', lambda: datetime.date(1, 2, 3, 4))
show('date-str', lambda: datetime.date('1', 2, 3))
show('date-huge', lambda: datetime.date(2**31, 1, 1))
show('date-kw', lambda: datetime.date(year=2020, month=1, day=1))
show('date-badkw', lambda: datetime.date(2020, 1, 1, hour=1))
show('td-day', lambda: datetime.timedelta(day=1))
show('td-8args', lambda: datetime.timedelta(1, 2, 3, 4, 5, 6, 7, 8))
show('td-str', lambda: datetime.timedelta(1, 'x'))
show('td-float', lambda: datetime.timedelta(days=1.5))
show('td-norm', lambda: datetime.timedelta(days=1, hours=2))
show('time-6args', lambda: datetime.time(1, 2, 3, 4, 5, 6))
show('time-fold', lambda: datetime.time(fold=1))
show('time-str', lambda: datetime.time('a'))
show('dt-2args', lambda: datetime.datetime(1, 2))
show('dt-kwonly', lambda: datetime.datetime(2020, 1, 1, 0, 0, 0, 0, None, 0))
show('dt-foldkw', lambda: datetime.datetime(2020, 1, 1, fold=1))
show('dt-tzkw', lambda: datetime.datetime(2020, 1, 1, tzinfo=datetime.timezone.utc))

# fromordinal, METH_O conversion, overflow in the parser
show('ord-noargs', lambda: datetime.date.fromordinal())
show('ord-float', lambda: datetime.date.fromordinal(1.5))
show('ord-huge', lambda: datetime.date.fromordinal(2**31))
show('ord-zero', lambda: datetime.date.fromordinal(0))
show('ord-one', lambda: datetime.date.fromordinal(1))
show('ord-str', lambda: datetime.date.fromordinal('1'))
show('ord-2args', lambda: datetime.date.fromordinal(1, 2))
show('ord-kw', lambda: datetime.date.fromordinal(ordinal=1))

# fromisoformat type errors
show('fiso-int', lambda: datetime.date.fromisoformat(42))
show('fiso-none', lambda: datetime.date.fromisoformat(None))
show('fiso-bytes', lambda: datetime.date.fromisoformat(b'2020-01-01'))
show('tfiso-int', lambda: datetime.time.fromisoformat(42))
show('dtfiso-int', lambda: datetime.datetime.fromisoformat(42))

# fromisocalendar: huge values overflow in the parser now
show('fic-norm', lambda: datetime.date.fromisocalendar(2020, 1, 1))
show('fic-missing', lambda: datetime.date.fromisocalendar(2020, 1))
show('fic-huge', lambda: datetime.date.fromisocalendar(2**31, 1, 1))
show('fic-kw', lambda: datetime.date.fromisocalendar(year=2020, week=1, day=1))
show('fic-pos3', lambda: datetime.date.fromisocalendar(2020, 1, 1))

# timezone constructor
show('tz-int', lambda: datetime.timezone(1))
show('tz-nameint', lambda: datetime.timezone(datetime.timedelta(0), 1))
show('tz-ok', lambda: datetime.timezone(datetime.timedelta(0), 'x'))
show('tz-kw', lambda: datetime.timezone(offset=datetime.timedelta(0)))
show('tz-noargs', lambda: datetime.timezone())
show('tz-3args', lambda: datetime.timezone(datetime.timedelta(0), 'x', 1))

# strptime is positional-only now
show('stp-ok', lambda: datetime.datetime.strptime('2020', '%Y').year)
show('stp-3args', lambda: datetime.datetime.strptime('2020', '%Y', 'x'))
show('stp-int', lambda: datetime.datetime.strptime(2020, '%Y'))
show('stp-fmtint', lambda: datetime.datetime.strptime('2020', 1))
show('stp-kw', lambda: datetime.datetime.strptime('2020', format='%Y'))
show('dstp-ok', lambda: datetime.date.strptime('2020', '%Y').year)
show('dstp-kw', lambda: datetime.date.strptime('2020', format='%Y'))
show('tstp-ok', lambda: datetime.time.strptime('01:02', '%H:%M'))
show('tstp-kw', lambda: datetime.time.strptime('01:02', format='%H:%M'))

# strftime and __format__
show('stf-ok', lambda: datetime.date(2020, 3, 4).strftime('%Y'))
show('stf-kw', lambda: datetime.date(2020, 3, 4).strftime(format='%Y'))
show('stf-int', lambda: datetime.date(2020, 3, 4).strftime(1))
show('stf-noargs', lambda: datetime.date(2020, 3, 4).strftime())
show('fmt-ok', lambda: format(datetime.date(2020, 3, 4), '%Y'))
show('fmt-empty', lambda: format(datetime.date(2020, 3, 4), ''))
show('fmt-int', lambda: datetime.date(2020, 3, 4).__format__(1))
show('tfmt-int', lambda: datetime.time(1, 2, 3).__format__(1))
show('tstf-ok', lambda: datetime.time(1, 2, 3).strftime('%H'))
show('tstf-kw', lambda: datetime.time(1, 2, 3).strftime(format='%H'))

# isoformat sep/timespec conversion
show('iso-plain', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat())
show('iso-space', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat(' '))
show('iso-longsep', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat('ab'))
show('iso-emptysep', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat(''))
show('iso-intsep', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat(1))
show('iso-nonesep', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat(None))
show('iso-ts', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat('T', 'hours'))
show('iso-tskw', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat(timespec='milliseconds'))
show('iso-tsbad', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat(timespec='bad'))
show('iso-tsbytes', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat(timespec=b'hours'))
show('iso-tsint', lambda: datetime.datetime(2020, 1, 1, 1, 2, 3).isoformat(timespec=1))
show('tiso-plain', lambda: datetime.time(1, 2, 3).isoformat())
show('tiso-ts', lambda: datetime.time(1, 2, 3).isoformat(timespec='minutes'))
show('tiso-tsbad', lambda: datetime.time(1, 2, 3).isoformat(timespec='x'))
show('tiso-tsbytes', lambda: datetime.time(1, 2, 3).isoformat(timespec=b'hours'))
show('tiso-tsnull', lambda: datetime.time(1, 2, 3).isoformat(timespec='a\\x00b'))

# combine type errors
show('comb-ok', lambda: datetime.datetime.combine(datetime.date(2020, 1, 1), datetime.time(1, 2)))
show('comb-baddate', lambda: datetime.datetime.combine(1, datetime.time(1, 2)))
show('comb-badtime', lambda: datetime.datetime.combine(datetime.date(2020, 1, 1), 1))
show('comb-dt', lambda: datetime.datetime.combine(datetime.datetime(2020, 1, 1), datetime.time(1, 2)))
show('comb-kw', lambda: datetime.datetime.combine(date=datetime.date(2020, 1, 1), time=datetime.time(1, 2)))

# astimezone and reduce argument errors
show('astz-utc', lambda: datetime.datetime(2020, 1, 1).astimezone(datetime.timezone.utc).tzinfo)
show('astz-int', lambda: datetime.datetime(2020, 1, 1).astimezone(1))
show('redx', lambda: datetime.datetime(2020, 1, 1).__reduce_ex__(2)[0])
show('redx-str', lambda: datetime.datetime(2020, 1, 1).__reduce_ex__('x'))
show('redx-none', lambda: datetime.datetime(2020, 1, 1).__reduce_ex__(None))
show('tredx-str', lambda: datetime.time(1, 2).__reduce_ex__('x'))

# docstrings and text signatures
show('date-doc', lambda: datetime.date.__doc__)
show('time-doc', lambda: datetime.time.__doc__)
show('dt-doc', lambda: datetime.datetime.__doc__)
show('td-doc', lambda: datetime.timedelta.__doc__)
show('tzinfo-doc', lambda: datetime.tzinfo.__doc__)
show('tz-doc', lambda: datetime.timezone.__doc__)
show('today-doc', lambda: datetime.date.today.__doc__)
show('today-ts', lambda: datetime.date.today.__text_signature__)
show('fiso-ts', lambda: datetime.date.fromisoformat.__text_signature__)
show('comb-ts', lambda: datetime.datetime.combine.__text_signature__)
show('tiso-tsig', lambda: datetime.time.isoformat.__text_signature__)
show('dtiso-tsig', lambda: datetime.datetime.isoformat.__text_signature__)
show('tstf-tsig', lambda: datetime.time.strftime.__text_signature__)
show('now-tsig', lambda: datetime.datetime.now.__text_signature__)
show('stp-tsig', lambda: datetime.datetime.strptime.__text_signature__)
show('redx-doc', lambda: datetime.time.__reduce_ex__.__doc__)
show('dt-type-doc', lambda: datetime.datetime.__doc__[:30])
show('utcnow-ts', lambda: datetime.datetime.utcnow.__text_signature__)
show('ufts-ts', lambda: datetime.datetime.utcfromtimestamp.__text_signature__)
show('ft-ts', lambda: datetime.datetime.fromtimestamp.__text_signature__)
show('date-ts', lambda: datetime.date.__text_signature__)
show('td-ts', lambda: datetime.timedelta.__text_signature__)
show('time-ts', lambda: datetime.time.__text_signature__)
show('tz-ts', lambda: datetime.timezone.__text_signature__)
`)
}

func TestPy315DatetimeIsoParse(t *testing.T) {
	checkSameAsCPython(t, `
import datetime

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

# the timezone field range check of 3.15 (-6)
for x in ['2020-01-01T00:00:00+25:00', '2020-01-01T00:00:00+24:00',
          '2020-01-01T00:00:00+23:59:60', '2020-01-01T00:00:00+00:00:60',
          '2020-01-01T00:00:00-25:00', '2020-01-01T00:00:00+24:01',
          '2020-01-01T00:00:00+23:59:59', '2020-01-01T00:00:00+23:59']:
    show('dtz-'+x, lambda x=x: datetime.datetime.fromisoformat(x))
for x in ['25:00', '12:30:45+25:00', '12:30:45+24:00', '12:30:45+23:59:60',
          '12:30:45+00:00:00.5', '12:30:45-00:00:00.5']:
    show('tz-'+x, lambda x=x: datetime.time.fromisoformat(x))

# +00:00:00.5 is no longer UTC: utcoffset is 0.5 seconds
r = datetime.datetime.fromisoformat('2020-01-01T00:00:00+00:00:00.5')
print('halfsec-tz', repr(r.tzinfo), r.utcoffset())
print('halfsec-is-utc', r.tzinfo is datetime.timezone.utc)
r2 = datetime.datetime.fromisoformat('2020-01-01T00:00:00+00:00')
print('zero-is-utc', r2.tzinfo is datetime.timezone.utc)
r3 = datetime.datetime.fromisoformat('2020-01-01T00:00:00Z')
print('zulu-is-utc', r3.tzinfo is datetime.timezone.utc)

# hour 24 is midnight of the next day only for a valid date (3.15 checks
# month >= 1 and day >= 1 before the rollover)
for x in ['2020-01-00T24:00', '2020-00-01T24:00', '2020-13-01T24:00',
          '2020-01-31T24:00', '2020-02-29T24:00', '2021-02-29T24:00',
          '2020-12-31T24:00:00', '2020-01-01T24:00:01', '2020-01-00T24:00:01',
          '2020-W01-1T24:00', '2020-001T24:00']:
    show('h24-'+x, lambda x=x: datetime.datetime.fromisoformat(x))

# decimal mark at the very end of the input
for x in ['2020-01-01T12:30:45.', '2020-01-01T12:30:45,', '2020-01-01T12:30:45.x',
          '2020-01-01T12:30:45.5', '2020-01-01T12:30:45,5']:
    show('dec-'+x, lambda x=x: datetime.datetime.fromisoformat(x))
for x in ['12:30:45.', '12:30:45,', '12.', '12:30.']:
    show('tdec-'+x, lambda x=x: datetime.time.fromisoformat(x))

# trailing garbage in dates
for x in ['2020-01-01x', '2020-01-010', '2020-01-01 ', '20200101x',
          '2020-W01-1x', '2020W011 ', '2020-01-01']:
    show('d-'+x, lambda x=x: datetime.date.fromisoformat(x))
`)
}

// TestPy315PickleMemoDict checks the backup memo dict for non-contiguous
// memo keys of 3.15's _pickle: sparse keys no longer allocate huge memo
// arrays, memo gets migrate entries to the array, memo clear resets it.
func TestPy315PickleMemoDict(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, io

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

# a LONG_BINPUT of a sparse key uses the dict instead of a giant array;
# before 3.15 this raised MemoryError or took gigabytes.
data = (b'\x80\x04X\x01\x00\x00\x00ar' + (100000).to_bytes(4, 'little')
        + b'j' + (100000).to_bytes(4, 'little') + b'.')
show('sparse-roundtrip', lambda: pickle.loads(data))
# migration: a dense memo array plus sparse entries
data2 = (b'\x80\x04]r' + (0).to_bytes(4, 'little')
         + b'X\x01\x00\x00\x00zr' + (99999).to_bytes(4, 'little')
         + b'h\x00' + b'j' + (99999).to_bytes(4, 'little') + b'e.')
show('mixed', lambda: pickle.loads(data2))
# memo value not found, each opcode
show('get-missing', lambda: pickle.loads(b'\x80\x04j' + (5).to_bytes(4, 'little') + b'.'))
show('binget-missing', lambda: pickle.loads(b'\x80\x04h\x05.'))
show('get-str-missing', lambda: pickle.loads(b'g7\n.'))
show('get-neg', lambda: pickle.loads(b'g-1\n.'))
# memo proxy clear resets memo_len and drops the dict
u = pickle.Unpickler(io.BytesIO(b''))
m = u.memo
m.clear()
show('proxy-clear', lambda: m.copy())
# memo assignment still has the pre-existing quirk of 3.14 and 3.15:
# entries written into the old array vanish with it.
u2 = pickle.Unpickler(io.BytesIO(b''))
u2.memo = {0: 'zero', 1: 'one'}
show('memo-assign-quirk', lambda: u2.memo.copy())
`)
}

// TestPy315PickleFrames checks the frame enforcement of PEP 3154 that
// 3.15's _pickle adds: a read may not cross the end of its frame, a frame
// may not begin inside another, and both raise UnpicklingError.
func TestPy315PickleFrames(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, io

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

data = pickle.dumps([1, 'two', b'three', 4.5], protocol=4)
show('roundtrip', lambda: pickle.loads(data))
# a frame inside a frame: the inner FRAME opcode starts before the outer ends
p3 = b'\x80\x04\x95' + (3).to_bytes(8, 'little') + b']\x95\x00' + b'.'
show('frame-in-frame', lambda: pickle.loads(p3))
# adjacent frames drain exactly: fine
p = (b'\x80\x04\x95' + (1).to_bytes(8, 'little') + b']'
     + b'\x95' + (1).to_bytes(8, 'little') + b']' + b'N.')
show('nested-frames-ok', lambda: pickle.loads(p))
# an opcode at the exact end of its frame drains it; its argument bytes
# continue past the end (enforcement is per read).
p2 = b'\x80\x04\x95' + (1).to_bytes(8, 'little') + b'C' + b'\x01a.'
show('straddle-op', lambda: pickle.loads(p2))
# a read of several bytes crossing the end fails
p4 = b'\x80\x04\x95' + (2).to_bytes(8, 'little') + b'C\x05' + b'ab' + b'.'
show('straddle-read', lambda: pickle.loads(p4))
show('straddle-file', lambda: pickle.load(io.BytesIO(p4)))
# same through a line read: INT inside a frame cut before its newline
p5 = b'\x80\x04\x95' + (2).to_bytes(8, 'little') + b'I1' + b'\n.'
show('straddle-line', lambda: pickle.loads(p5))

class SlowReader(io.BytesIO):
    def read(self, n=-1):
        if n is None or n < 0:
            return super().read(n)
        return super().read(min(n, 7))

# large frames from slow files: the whole frame is fetched first
big = pickle.dumps(bytes(200000), protocol=4)
show('big-file', lambda: len(pickle.load(SlowReader(big))))
big2 = pickle.dumps(bytearray(150000), protocol=4)
show('big-bytearray', lambda: len(pickle.load(SlowReader(big2))))
bigl = pickle.dumps(list(range(100000)), protocol=4)
show('big-list', lambda: len(pickle.load(SlowReader(bigl))))
# consecutive pickles in one stream
two = pickle.dumps(1, protocol=4) + pickle.dumps(2, protocol=4)
def twoobjs():
    f = io.BytesIO(two)
    return (pickle.load(f), pickle.load(f))
show('two-in-stream', twoobjs)
`)
}

// TestPy315PickleChunkedReads checks the geometrically growing chunks of
// large file reads of 3.15's _pickle: the first read is capped at 1 MiB,
// the chunks double, and a truncated huge payload no longer allocates its
// declared size.
func TestPy315PickleChunkedReads(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, io

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

class ChunkLog(io.BytesIO):
    def __init__(self, data):
        super().__init__(data)
        self.sizes = []
    def read(self, n=-1):
        self.sizes.append(n)
        return super().read(n)

# 3 MiB + 17 bytes force the chunked path
big3 = pickle.dumps(bytes(3*1024*1024 + 17), protocol=4)
show('big3m', lambda: len(pickle.load(io.BytesIO(big3))))
def logged():
    f = ChunkLog(big3)
    r = len(pickle.load(f))
    return (r, f.sizes)
show('read-sizes', logged)
bigba = pickle.dumps(bytearray(3*1024*1024 + 9), protocol=4)
def loggedba():
    f = ChunkLog(bigba)
    r = len(pickle.load(f))
    return (r, f.sizes)
show('read-sizes-ba', loggedba)
# a declared BINBYTES8 of 2**40 with a truncated input errors instead of
# allocating 1 TiB
p4 = (b'\x80\x04\x95' + (20).to_bytes(8, 'little')
      + b'\x8e' + (2**40).to_bytes(8, 'little') + b'short')
show('huge-truncated', lambda: pickle.loads(p4))
show('huge-truncated-file', lambda: pickle.load(io.BytesIO(p4)))
# same for the in-memory buffer
show('huge-mem', lambda: pickle.loads(b'\x80\x04\x8e' + (2**40).to_bytes(8, 'little') + b'x'))
`)
}

// TestPy315PickleBatches checks the batch writers of 3.15's _pickle: the
// last item goes out with APPEND or SETITEM instead of an empty-batch
// MARK, exact multiples of BATCHSIZE no longer write a trailing empty
// batch, and a mutation of the serialized container raises RuntimeError.
func TestPy315PickleBatches(t *testing.T) {
	checkSameAsCPython(t, `
import pickle

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

for proto in (1, 2, 3, 4, 5):
    d = dict(zip(range(1000), range(1000)))
    l = list(range(1000))
    st = set(range(1000))
    print('p%d' % proto,
          len(pickle.dumps(d, protocol=proto)),
          len(pickle.dumps(l, protocol=proto)),
          len(pickle.dumps(st, protocol=proto)))
d2 = dict(zip(range(1001), range(1001)))
l2 = list(range(1001))
print('1001', len(pickle.dumps(d2)), len(pickle.dumps(l2)))
print('d-tail', pickle.dumps(d2)[-30:])
print('l-tail', pickle.dumps(l2)[-30:])
print('rt', len(pickle.loads(pickle.dumps(list(range(2000))))))
print('rt-d', len(pickle.loads(pickle.dumps(dict(zip(range(2000), range(2000)))))))
print('rt-s', len(pickle.loads(pickle.dumps(set(range(2000)), protocol=4))))
# one-item containers use SETITEM/APPEND, as before
print('one', len(pickle.dumps([0])), len(pickle.dumps({0: 0})))

class Evil:
    def __init__(self, lst): self.lst = lst
    def __reduce__(self):
        self.lst.clear()
        return (int, ())

def mutate_list():
    l = [Evil(None)]
    l[0].lst = l
    l.extend(range(20))
    return pickle.dumps(l)
show('mut-list', mutate_list)

class EvilD:
    def __init__(self, d): self.d = d
    def __reduce__(self):
        self.d.clear()
        return (int, ())
def mutate_dict():
    d = {}
    e = EvilD(d)
    for i in range(20):
        d[i] = i
    d['evil'] = e
    return pickle.dumps(d)
show('mut-dict', mutate_dict)

class EvilS:
    def __init__(self, st): self.st = st
    def __reduce__(self):
        self.st.clear()
        return (int, ())
def mutate_set():
    st = set(range(30))
    st.add(EvilS(st))
    return pickle.dumps(st)
show('mut-set', mutate_set)
`)
}

// TestPy315PickleStrictness checks the small unpickling strictness
// changes of 3.15's _pickle: only "00" and "01" unpickle as bools, and an
// empty APPENDS/SETITEMS/ADDITEMS batch no longer returns early.
func TestPy315PickleStrictness(t *testing.T) {
	checkSameAsCPython(t, `
import pickle

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

# protocol 0 INT strings: 3.14 made a bool of anything parsing to 0 or 1;
# 3.15 wants exactly '00' or '01'.
for txt in (b'I00\n.', b'I01\n.', b'I+1\n.', b'I-0\n.', b'I1\n.', b'I0\n.', b'I 1\n.'):
    show(txt[:5].decode('latin1'), lambda t=txt: pickle.loads(t))
# empty batches: 3.14 returned early, 3.15 checks the type below the mark
show('appends-nonlist', lambda: pickle.loads(b'I1\n(e.'))
show('appends-list', lambda: pickle.loads(b'](e.'))
show('setitems-nondict', lambda: pickle.loads(b'I1\n(u.'))
show('setitems-dict', lambda: pickle.loads(b'}(u.'))
show('additems-nonset', lambda: pickle.loads(b'\x80\x04I1\n(\x90.'))
show('additems-set', lambda: pickle.loads(b'\x80\x04\x8f(\x90.'))
show('setitems-odd', lambda: pickle.loads(b'}(I1\nu.'))
`)
}

// TestPy315PickleMangle checks the name mangling of 3.15's save_global:
// a private name in a dotted path is mangled with its parent, as the
// compiler mangles it, and __mp_main__ is rejected like __main__.
func TestPy315PickleMangle(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, types, sys

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

mod = types.ModuleType('manglemod')
sys.modules['manglemod'] = mod

class A: pass
class Hidden: pass
A._A__hidden = Hidden
mod.A = A
Hidden.__module__ = 'manglemod'
Hidden.__qualname__ = 'A.__hidden'

for proto in (0, 1, 2, 3, 4, 5):
    show('mangled-p%d' % proto, lambda p=proto: pickle.loads(pickle.dumps(Hidden, protocol=p)) is Hidden)
show('p0-bytes', lambda: pickle.dumps(Hidden, protocol=0))
# double underscore but dunder-suffixed: not private, not mangled
class Dunder: pass
Dunder.__module__ = 'manglemod'
Dunder.__qualname__ = 'A.__both__'
A.__both__ = Dunder
show('dunder-p4', lambda: pickle.dumps(Dunder, protocol=4))
# a name in __mp_main__ is rejected
class MP: pass
MP.__module__ = '__mp_main__'
show('mp-main', lambda: pickle.dumps(MP))
class Plain: pass
show('plain', lambda: pickle.loads(pickle.dumps(Plain)) is Plain)
`)
}

// TestPy315DecimalClinic checks the clinic conversion of 3.15's _decimal:
// the error messages of every argument-shape of the Decimal and Context
// methods, positional-only enforcement, the keyword-only arguments of
// localcontext, and the special non-clinic shapes of create_decimal and
// divmod.
func TestPy315DecimalClinic(t *testing.T) {
	checkSameAsCPython(t, `
import _decimal
from _decimal import Decimal, Context, localcontext
def showv(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)
d = Decimal('1.5')
e = Decimal('2.25')
c = Context()
# unary methods: ($self, /, context=None)
showv('sqrt-badkw', lambda: d.sqrt(foo=1))
showv('sqrt-extra', lambda: d.sqrt(1, 2))
showv('sqrt-badctx', lambda: d.sqrt(context=5))
showv('sqrt-posctx', lambda: d.sqrt(None))
showv('logb-badkw', lambda: d.logb(foo=1))
showv('exp-extra', lambda: d.exp(1, 2))
# hand-written noargs wrappers
showv('copy_abs-badkw', lambda: d.copy_abs(foo=1))
showv('copy_abs-extra', lambda: d.copy_abs(1))
showv('radix-badkw', lambda: d.radix(foo=1))
showv('radix-extra', lambda: d.radix(1))
showv('astuple-extra', lambda: d.as_tuple(1))
showv('int-ratio-kw', lambda: d.as_integer_ratio(x=1))
# METH_NOARGS survivors
showv('isfinite-badkw', lambda: d.is_finite(foo=1))
showv('isfinite-extra', lambda: d.is_finite(1))
# predicates with context
showv('isnormal-badkw', lambda: d.is_normal(foo=1))
showv('issub-extra', lambda: d.is_subnormal(1, 2))
# binary methods: ($self, /, other, context=None)
showv('compare-noargs', lambda: d.compare())
showv('compare-extra', lambda: d.compare(e, 2, 3))
showv('compare-badkw', lambda: d.compare(e, foo=1))
showv('compare-kwother', lambda: d.compare(other=e))
showv('max-missing', lambda: d.max())
showv('logical_and-badkw', lambda: d.logical_and(e, foo=1))
# ternary
showv('fma-extra', lambda: d.fma(e, e, e, e))
showv('fma-badkw', lambda: d.fma(e, e, foo=1))
showv('fma-kw', lambda: d.fma(other=e, third=e))
# quantize: ($self, /, exp, rounding=None, context=None)
showv('quantize-badkw', lambda: d.quantize(e, foo=1))
showv('quantize-extra', lambda: d.quantize(e, None, None, 4))
showv('quantize-kw', lambda: d.quantize(exp=e, rounding='ROUND_UP'))
showv('quantize-badround', lambda: d.quantize(e, rounding=5))
# integral family: ($self, /, rounding=None, context=None)
showv('integv-badkw', lambda: d.to_integral_value(foo=1))
showv('integv-kw', lambda: d.to_integral_value(rounding='ROUND_UP'))
showv('integv-extra', lambda: d.to_integral_exact(1, 2, 3))
# dunders and classmethods
showv('round-badkw', lambda: d.__round__(foo=1))
showv('round-extra', lambda: d.__round__(1, 2))
showv('format-extra', lambda: d.__format__('f', None, 3))
showv('format-int', lambda: d.__format__(5))
showv('ff-noargs', lambda: Decimal.from_float())
showv('ff-kw', lambda: Decimal.from_float(f=1.5))
showv('ff-extra', lambda: Decimal.from_float(1.5, 2))
showv('fn-noargs', lambda: Decimal.from_number())
showv('fn-kw', lambda: Decimal.from_number(1, x=2))
# constructors
showv('ctor-badkw', lambda: Decimal('1', foo=1))
showv('ctor-3args', lambda: Decimal(1, 2, 3))
showv('ctor-kwctx', lambda: Decimal('1', context=None))
showv('ctxctor-badkw', lambda: Context(foo=1))
showv('ctxctor-9args', lambda: Context(1,2,3,4,5,6,7,8,9))
showv('ctxctor-positional', lambda: Context(28, 'ROUND_UP', -5, 5, 1, 0, [], []))
# context methods: positional-only
showv('c-sqrt-badkw', lambda: c.sqrt(d, foo=1))
showv('c-sqrt-noargs', lambda: c.sqrt())
showv('c-sqrt-extra', lambda: c.sqrt(d, d))
showv('c-add-kw', lambda: c.add(x=d, y=e))
showv('c-add-noargs', lambda: c.add())
showv('c-add-extra', lambda: c.add(d, e, e))
showv('c-fma-kw', lambda: c.fma(d, e, z=e))
showv('c-power-badkw', lambda: c.power(d, 2, foo=1))
showv('c-power-kwmod', lambda: c.power(d, 2, modulo=3))
showv('c-power-kwall', lambda: c.power(a=d, b=2))
showv('c-power-extra', lambda: c.power(d, 2, 3, 4))
showv('c-quantize-kw', lambda: c.quantize(d, exp=e))
# non-clinic specials
showv('cd-badkw', lambda: c.create_decimal(d, foo=1))
showv('cd-extra', lambda: c.create_decimal(d, d, d, d, d))
showv('cd-none', lambda: c.create_decimal())
showv('divmod-kw', lambda: c.divmod(x=d, y=e))
showv('divmod-noargs', lambda: c.divmod())
showv('divmod-1arg', lambda: c.divmod(d))
showv('divmod-3args', lambda: c.divmod(d, e, e))
showv('copy-badkw', lambda: c.copy(foo=1))
showv('copy-extra', lambda: c.copy(d))
showv('c-radix-extra', lambda: c.radix(1))
showv('c-radix-badkw', lambda: c.radix(foo=1))
# localcontext keyword-only after ctx
showv('lc-pos2', lambda: localcontext(c, 30))
showv('lc-kwprec', lambda: type(localcontext(c, prec=30)).__name__)
showv('lc-badkw', lambda: localcontext(c, foo=1))
showv('lc-extra', lambda: localcontext(c, 1, 2, 3, 4, 5, 6, 7, 8, 9))
showv('lc-nonctx', lambda: localcontext(5))
`)
}

// TestPy315DecimalModule checks SPEC_VERSION and the deprecated
// __version__ module attribute of 3.15's _decimal.
func TestPy315DecimalModule(t *testing.T) {
	checkSameAsCPython(t, `
import _decimal, warnings
print('spec', _decimal.SPEC_VERSION)
print('spec-type', type(_decimal.SPEC_VERSION).__name__)
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always')
    v2 = _decimal.__version__
    print('dversion', v2, len(w), w[0].category.__name__ if w else '-', str(w[0].message) if w else '-')
try:
    _decimal.nonexistent_attr
except AttributeError as e:
    print('attrerr', e)
print('has-spec', hasattr(_decimal, 'SPEC_VERSION'))
# signatures and docs of converted methods
from _decimal import Decimal, Context
for obj, names in ((Decimal, ('sqrt', 'compare', 'quantize', 'fma', 'copy_abs', 'radix', 'is_normal', 'to_integral_value', 'as_integer_ratio', 'from_float')),
                   (Context, ('add', 'sqrt', 'power', 'create_decimal', 'divmod', 'copy'))):
    for n in names:
        m = getattr(obj, n)
        print(n, repr(getattr(m, '__text_signature__', None)))
print('lc-ts', getattr(decimal.localcontext, '__text_signature__', None))
`)
}

// TestPy315DecimalBehavior checks the arithmetic and conversion results of
// _decimal against 3.15 after the clinic conversion, including signed
// zeros, NaNs, infinities, huge exponents, rounding modes and pickles.
func TestPy315DecimalBehavior(t *testing.T) {
	checkSameAsCPython(t, `
from _decimal import Decimal, Context
import pickle
vals = ['0', '-0', '1.5', '2.25', 'NaN', '-NaN', 'sNaN', 'Inf', '-Inf', '1E+999999', '1E-999999', '123456789012345678901234567890']
for a in vals:
    da = Decimal(a)
    print('repr', a, repr(da), str(da))
    for m in ('sqrt','exp','ln','log10','logb','normalize','next_plus','next_minus','number_class','adjusted','copy_abs','copy_negate','canonical','conjugate','radix'):
        try:
            r = getattr(da, m)()
            print(m, a, str(r) if isinstance(r, Decimal) else r)
        except Exception as e:
            print(m, a, type(e).__name__)
    for b in ('2', '0', 'NaN'):
        db = Decimal(b)
        for m in ('compare','compare_total','max','min','remainder_near','same_quantum'):
            try:
                print('bin', a, m, b, str(getattr(da, m)(db)))
            except Exception as ex:
                print('bin', a, m, b, type(ex).__name__)
    print('tuple', a, da.as_tuple())
    print('eng', a, da.to_eng_string())
    for proto in range(6):
        print('pickle', a, proto, repr(pickle.loads(pickle.dumps(da, proto))) == repr(da))
for prec in (1, 28):
    for rounding in ('ROUND_UP','ROUND_DOWN','ROUND_HALF_EVEN','ROUND_05UP'):
        cc = Context(prec=prec, rounding=rounding)
        print('ctx', prec, rounding, str(cc.sqrt(Decimal(2))), str(cc.divide(Decimal(1), Decimal(3))))
# keyword forms produce identical results
d = Decimal('1.5')
e = Decimal('2.25')
print('kw-results', d.max(e, context=None), d.quantize(exp=e), d.fma(other=e, third=e))
c = Context()
try: print('ctx-kw-power', c.power(d, 2, modulo=7))
except Exception as e: print(type(e).__name__, e)
print('ctx-kw-power', c.power(Decimal(3), 2, modulo=7))
print('end')
`)
}
