"""UUIDs: changes of good texts, and what the original says about them."""

import uuid

from oraclelib import *

u = '12345678-1234-4678-9234-567812345678'
v = SchemaValidator(cs.uuid_schema())


def result(x):
    try:
        return str(v.validate_python(x))
    except ValidationError as e:
        e = e.errors(include_url=False)[0]
        return e['type'] + ' ' + e.get('ctx', {}).get('error', '')


title('changes')
for s in u, u.replace('-', ''), '{' + u + '}', 'urn:uuid:' + u, 'uRn:UuId:' + u:
    for i in range(len(s) + 1):
        for c in '', '-', 'g', 'F', '{', '}', 'é', '日':
            for t in {s[:i] + c + s[i:]: 0, s[:i] + c + s[i + 1:]: 0}:
                print(ascii(t), result(t), result(t.encode()), sep=' | ')
title('forms')
for s in '', '{', '}', '{}', '{{}}', '-', '----', '1----', 'urn:uuid:', 'urn:uuid:-', '0' * 31, '0' * 33, '0' * 45, '0' * 46, 'x' * 45, 'x' * 46, 'é' * 16, 'é' * 18, 'é' * 23, '-' * 32, '-' * 36, '12345678-1234-4678-9234567812345678', '12345678-1234-4678-9234-5678-12345678', '123456781-234-4678-9234-567812345678':
    print(ascii(s), result(s), result(s.encode()), sep=' | ')
title('characters whose low byte is a hexadecimal digit or a hyphen, and others')
for c in map(chr, (0x130, 0x139, 0x13A, 0x141, 0x146, 0x147, 0x161, 0x166, 0x167, 0x12D, 0x22D, 0x663, 0x4E2D, 0x10061, 0x1FF2D)):
    for s in c, c + 'x', 'x' + c, f'a{c}b', c + '-1-2-3-4', f'1-2{c}3-4-5', f'1{c}2{c}3{c}4{c}5', f'{{{c}}}', 'urn:uuid:' + c, c * 16, f'12345678{c}1234-1234-1234-123456789012', c * 4 + '-1234-1234-1234-123456789012', '12345678-1234-1234-1234-' + c * 6:
        print(ascii(s), result(s), sep=' | ')
title('bytes')
for n in range(20):
    print(n, result(bytes(range(200, 200 + n))), result(b'\x40' * n))


def ok(f, x):
    try:
        f(x)
    except ValidationError:
        return False
    return True


title('versions and variants')
for version in 1, 3, 4, 5, 6, 7, 8:
    w = SchemaValidator(cs.uuid_schema(version=version))
    for digit in '0123456789abcdef':
        for variant in '078bcdef':
            t = f'12345678-1234-{digit}678-{variant}234-567812345678'
            r = [w.isinstance_python(t), w.isinstance_python(uuid.UUID(t)), w.isinstance_python(uuid.UUID(t).bytes), ok(w.validate_json, f'"{t}"'), ok(w.validate_strings, t)]
            if any(r):
                print(version, digit, variant, r)


class Odd(uuid.UUID):
    version = property(lambda self: self.answer())


title('version of a subclass')
w = SchemaValidator(cs.uuid_schema(version=4))
for answer in 4, 5, None, -1, 'x', 2**70:
    Odd.answer = lambda self: answer
    say(show(answer), w.validate_python, Odd(u))


class Lies:
    __class__ = uuid.UUID
    __repr__ = lambda self: 'Lies()'


class Raises:
    __repr__ = lambda self: 'Raises()'

    @property
    def __class__(self):
        raise RuntimeError('from __class__')


say('lies', v.validate_python, Lies())
say('raises', lambda: v.isinstance_python(Raises()))
print(repr(v), repr(w))
x = v.validate_python(u)
print(x.fields, x.hex, x.urn, x.is_safe, {x: 1}[uuid.UUID(u)], sorted([x, uuid.UUID(int=0), uuid.UUID(int=2**128 - 1)]))
print(*(v.validate_python(str(uuid.UUID(int=n))).int == n for n in (0, 1, 2**63, 2**64, 2**127, 2**128 - 1)))
schemas('wrong versions', *({'type': 'uuid', 'version': x} for x in (-1, 256, 2**70, 1.0, True, '4')), classes=[SchemaValidator])
