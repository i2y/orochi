from decimal import Decimal
from enum import Enum, IntEnum
from fractions import Fraction
from uuid import UUID

from oraclelib import *
from pydantic_core import MISSING, MultiHostUrl, Url


class S(str):
    pass


class E(Enum):
    a = 'A'
    b = 2


class N(IntEnum):
    one = 1


nan, inf = float('nan'), float('inf')
ser('decimal', cs.decimal_schema(), [Decimal('1.50'), Decimal('1e30'), Decimal('NaN'), Decimal('-0'), 1, '1.5', 1.5])
ser('fraction', cs.fraction_schema(), [Fraction(1, 2), Fraction(3), 1, '1/2'])
ser('complex', cs.complex_schema(), [1 + 2j, 2j, -0.0 + 1j, complex(nan, inf), complex(1, -0.0), 1e20 + 1e-7j, 1, 'x'])
u = UUID('12345678-1234-4678-9234-567812345678')
ser('uuid', cs.uuid_schema(), [u, str(u), 1])
ser('url', cs.url_schema(), [Url('http://ä.de/x'), 'http://x', MultiHostUrl('foo://a,b')])
ser('multi-host-url', cs.multi_host_url_schema(), [MultiHostUrl('foo://a,b'), Url('http://x'), 1])
ser('enum', cs.enum_schema(E, list(E)), [E.a, E.b, 'A', 1])
ser('str enum', cs.enum_schema(E, list(E), sub_type='str'), [E.a, 'A'])
ser('int enum', cs.enum_schema(N, list(N), sub_type='int'), [N.one, 1])
ser('literal', cs.literal_schema(['a', 1, E.a, None, b'x']), ['a', 1, E.a, 'A', None, b'x', 'zz', 5, S('a')])
ser('callable', cs.callable_schema(), [len])
ser('is-instance', cs.is_instance_schema(int), [1, 'x', object])
ser('is-subclass', cs.is_subclass_schema(int), [int])
ser('ellipsis', cs.ellipsis_schema(), [..., 1])
ser('missing sentinel', cs.missing_sentinel_schema(), [MISSING, 1])
schemas(
    'wrong configurations',
    cs.any_schema(),
    config={'ser_json_bytes': 'x'},
)
for config in {'ser_json_timedelta': 'x'}, {'ser_json_temporal': 'x'}, {'ser_json_inf_nan': 'x'}, {'ser_json_bytes': 1}:
    schemas(f'{config}', cs.any_schema(), config=config)
