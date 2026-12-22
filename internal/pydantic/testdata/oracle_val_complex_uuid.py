from enum import Enum
from uuid import UUID, SafeUUID

from oraclelib import *


class C(complex):
    pass


class HasComplex:
    def __complex__(self):
        return 1 + 2j

    def __repr__(self):
        return 'HasComplex()'


class HasFloat:
    def __float__(self):
        return 1.5

    def __repr__(self):
        return 'HasFloat()'


py = [1j, 1 + 2j, C(1, 2), 1, 1.5, True, float('nan'), float('inf'), 10**400, '1', '1j', '1+2j', '(1+2j)', ' ( 1+2j ) ', '1 + 2j', '-1.5e3-2J', 'nan+infj', 'infinityj', '1_0j', 'j', '-j', '', 'x', '1+j2', '٣j', b'1j', None, [], [1, 2], HasComplex(), HasFloat(), complex(-0.0, -0.0)]
js = ['1', '1.5', '"1+2j"', '"x"', '"(1j)"', 'true', 'null', '[]', '[1, 2]', '{}', '1e400', 'NaN', '123456789012345678901234567890']
check('complex', cs.complex_schema(), py, js, ['1+2j', 'x', '1', ''])
one('strict in the schema', cs.complex_schema(strict=True), [1j, 1, '1j', C(1)], ['1', '"1j"'], ['1j'])
schemas('wrong schemas', {'type': 'complex', 'strict': 'x'})


class U(UUID):
    pass


u1 = 'a6cc5730-2261-11ee-9c43-2eb5a363657c'
u4 = '12345678-1234-4678-9234-567812345678'
u7 = '01890a5d-ac96-774b-bcce-b302099a8057'
py = [UUID(u4), U(u4), u4, u4.upper(), u4.replace('-', ''), '{' + u4 + '}', 'urn:uuid:' + u4, 'URN:UUID:' + u4, ' ' + u4, u4 + ' ', u4[:-1], u4 + '0', u4[:8] + u4[9:], 'g' + u4[1:], '', 'x', '1-2-3-4-5', u4.replace('-', '_'), '(' + u4 + ')', '{' + u4, u4[:-2] + 'é', UUID(u4).bytes, UUID(u4).bytes[:5], u4.encode(), u4.encode()[:5], b'', bytearray(UUID(u4).bytes), 1, None, [], {}, u7, u1, '00000000-0000-0000-0000-000000000000', 'ffffffff-ffff-ffff-ffff-ffffffffffff', u4[:-1] + '\x00', u4[:19] + '0' + u4[20:]]
js = [f'"{u4}"', f'"{u4.upper()}"', '"x"', '""', '1', 'null', '[]', f'"urn:uuid:{u4}"']
check('uuid', cs.uuid_schema(), py, js, [u4, 'x'])
one('strict in the schema', cs.uuid_schema(strict=True), [UUID(u4), u4, U(u4)], [f'"{u4}"'], [u4])
by_version = {1: u1, 3: 'a3bb189e-8bf9-3888-9912-ace4e6543002', 4: u4, 5: '886313e1-3b8a-5372-9b90-0c9aee199e5d', 6: '1ec9414c-232a-6b00-b3c8-9e6bdeced846', 7: u7, 8: '320c3d4d-cc00-875b-8ec9-32d5f69181c0'}
for version in by_version:
    one(f'version={version}', cs.uuid_schema(version=version), [*by_version.values(), UUID(u4), UUID(u1), 'x'], [f'"{u4}"'])
v = SchemaValidator(cs.uuid_schema())
x = v.validate_python(u4)
print(type(x), x == UUID(u4), hash(x) == hash(UUID(u4)), x.is_safe is SafeUUID.unknown, x.int == UUID(u4).int)
u = UUID(u4)
print(v.validate_python(u) is u)
schemas('wrong schemas', {'type': 'uuid', 'version': 'x'}, {'type': 'uuid', 'version': None}, {'type': 'uuid', 'strict': 'x'})
