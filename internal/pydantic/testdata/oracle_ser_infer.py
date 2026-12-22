import dataclasses
import ipaddress
import re
from collections import Counter, OrderedDict, defaultdict, deque, namedtuple
from datetime import date, datetime, time, timedelta, timezone
from decimal import Decimal
from enum import Enum, IntEnum, IntFlag
from fractions import Fraction
from pathlib import PurePosixPath, Path
from uuid import UUID

from oraclelib import *
from pydantic_core import MultiHostUrl, Url, from_json, to_json, to_jsonable_python


class E(Enum):
    a = 'A'
    t = (1, 2)


class N(IntEnum):
    one = 1


class Flag(IntFlag):
    x = 1
    y = 2


@dataclasses.dataclass
class D:
    a: int
    b: object = None
    _c: int = 5
    k: dataclasses.InitVar[int] = 0


@dataclasses.dataclass(slots=True)
class DS:
    a: int


class Foo:
    def __repr__(self):
        return 'Foo()'


class FooStr:
    def __str__(self):
        raise RuntimeError('from __str__')


class Subs:
    class L(list):
        pass

    class D(dict):
        pass

    class I(int):
        pass

    class F(float):
        pass

    class S(str):
        pass

    class B(bytes):
        pass


P = namedtuple('P', 'x y')
gen = once('generator', lambda: (i for i in (1, 'a')))
nan, inf = float('nan'), float('inf')
values = [
    None, True, 1, 10**30, 1.0, 1.5, nan, inf, -inf, 'é"', b'x', b'\xff', bytearray(b'y'), [1, [2]], (1, 'a'), {1}, frozenset(['a']), deque([1, 2], 3), gen, P(1, 2),
    {'a': 1, 'b': [None]}, OrderedDict(a=1), defaultdict(int, a=1), Counter('aab'), E.a, E.t, N.one, Flag.x | Flag.y, D(1, D(2)), DS(1),
    datetime(2020, 1, 2, 3, 4, 5, 6, tzinfo=timezone.utc), date(2020, 1, 2), time(1, 2), timedelta(1, 2), Decimal('1.50'), Fraction(1, 3), 1 + 2j, UUID(int=5), Url('http://x'), MultiHostUrl('foo://a,b'),
    PurePosixPath('/a/b'), re.compile('a+'), re.compile(b'a'), ipaddress.ip_address('127.0.0.1'), ipaddress.ip_address('::1'), ipaddress.ip_network('10.0.0.0/8'), ipaddress.ip_network('::/64'), ipaddress.ip_interface('10.0.0.1/8'),
    Subs.L([1]), Subs.D(a=1), Subs.I(5), Subs.F(1.5), Subs.S('x'), Subs.B(b'x'), once('dict_keys', lambda: {'a': 1}.keys()), once('map', lambda: map(int, '12')), range(2), memoryview(b'x'), ..., int, len, Foo(), FooStr(), object,
]
title('to_json and to_jsonable_python')
for x in values:
    print(f'  {named(x)}\n    json   -> {outcome(to_json, fresh(x))}\n    python -> {outcome(to_jsonable_python, fresh(x))}')
title('the serializer of any')
s = SchemaSerializer(cs.any_schema())
for x in values:
    print(f'  {named(x)}\n    python -> {outcome(s.to_python, fresh(x))}\n    json   -> {outcome(s.to_python, fresh(x), mode="json")}\n    text   -> {outcome(s.to_json, fresh(x))}')
title('keys')
for k in [None, True, 1, 10**30, 1.0, 1.5, nan, inf, 'é', b'x', b'\xff', (1, 'a', (2,)), frozenset([1]), E.a, E.t, N.one, date(2020, 1, 2), datetime(2020, 1, 2), time(1), timedelta(1), Decimal('1.5'), Fraction(1, 2), 1j, UUID(int=5), Url('http://x'), PurePosixPath('a'), ipaddress.ip_address('::1'), re.compile('x'), Foo(), int, ...]:
    print(f'  {show(k)} -> {outcome(to_json, {k: 0})} | {outcome(to_jsonable_python, {k: 0})} | {outcome(s.to_python, {k: 0})}')
say('  equal keys', to_json, {1: 'a', '1': 'b', True: 'c'})
say('  equal keys, python', to_jsonable_python, {1: 'a', '1': 'b'})

title('options')
data = {'a': 1, 'b': None, 'c': [1, 2, {'d': None}], 1: 'one'}
for options in (
    {'indent': 2}, {'indent': 0}, {'indent': 1, 'ensure_ascii': True}, {'exclude_none': True}, {'include': {'a', 'c'}}, {'exclude': {'a': True, 'c': {0: ..., 2: {'d'}}}}, {'include': {'c': {'__all__'}}}, {'exclude': {'c': {-1}}}, {'exclude': {1}},
    {'by_alias': False}, {'round_trip': True},
):
    say(f'  {show(options)}', to_json, data, **options)
    if not {'indent', 'ensure_ascii'} & set(options):
        say('    python', to_jsonable_python, data, **options)
say('  indent of empty containers', to_json, {'a': [], 'b': {}, 'c': [[]], 'd': ()}, indent=2)
for options in {'timedelta_mode': 'float'}, {'temporal_mode': 'seconds'}, {'temporal_mode': 'milliseconds'}, {'bytes_mode': 'hex'}, {'bytes_mode': 'base64'}, {'inf_nan_mode': 'null'}, {'inf_nan_mode': 'strings'}, {'inf_nan_mode': 'constants'}:
    x = [timedelta(1, 2, 3), datetime(2020, 1, 1), b'\x01\xff' if 'bytes_mode' in options else b'x', nan, {inf: 1}]
    say(f'  {options}', to_json, x, **options)
    say('    python', to_jsonable_python, x, **options)
for options in {'timedelta_mode': 'x'}, {'temporal_mode': 'x'}, {'bytes_mode': 'x'}, {'inf_nan_mode': 'x'}, {'indent': -1}, {'include': 5}, {'fallback': 5}, {'nope': 1}:
    say(f'  {options}', to_json, [Foo(), {'a': 1}], **options)

title('unknown values')
say('  serialize_unknown', to_json, [Foo(), FooStr(), {Foo(): int}], serialize_unknown=True)
say('  serialize_unknown, python', to_jsonable_python, [Foo(), FooStr(), int], serialize_unknown=True)
say('  fallback', to_json, [Foo(), 1, {'a': Foo()}], fallback=lambda v: {'fallback': repr(v)})
say('  fallback, python', to_jsonable_python, [Foo(), {Foo(): Foo()}], fallback=lambda v: 'fb')
say('  fallback that gives the same', to_json, Foo(), fallback=lambda v: v)
say('  fallback that gives another unknown value', to_json, Foo(), fallback=lambda v: int)
say('  fallback that raises', to_json, Foo(), fallback=lambda v: 1 / 0)
say('  fallback in python mode', s.to_python, [Foo()], fallback=lambda v: 'fb')
say('  a generator that raises', to_json, (1 / i for i in (1, 0)))
say('  surrogates', to_json, 'a\ud800')
say('  surrogates, python', to_jsonable_python, 'a\ud800')

title('cycles and depth')
x = [1]
x.append(x)
d = {'a': x}
for label, f in ('to_json', to_json), ('to_jsonable_python', to_jsonable_python), ('to_python', s.to_python):
    say(f'  {label}, a cycle', f, x)
    say(f'  {label}, a cycle in a dict', f, d)
    say(f'  {label}, twice but no cycle', f, [data, data])
    for depth in 200, 253, 254, 255, 256, 300:
        y = []
        for _ in range(depth):
            y = [y]
        r = outcome(f, y)
        print(f'  {label} depth {depth} -> {len(r)} {r[:50] if r[0] in "!r" else ""}')


class M(Model):
    pass


title('models without and with a serializer')
m = M()
m.__dict__.update(a=1)
say('  without', to_json, m)
M.__pydantic_serializer__ = SchemaSerializer(cs.model_schema(M, cs.model_fields_schema({'a': cs.model_field(cs.int_schema(), serialization_alias='A')})))
m.__pydantic_fields_set__, m.__pydantic_extra__, m.__pydantic_private__ = {'a'}, None, None
say('  with', to_json, [m, {'k': m}])
say('  with, by_alias=False', to_json, [m], by_alias=False)
say('  python', to_jsonable_python, m)
say('  any serializer', s.to_python, [m])
say('  a class', to_json, M, serialize_unknown=True)
M.__pydantic_serializer__ = 5
say('  a wrong serializer', to_json, m)
title('from_json')
for x in '1', '[1, 2.5, "x", null, true, {"a": {}}]', b'"\xc3\xa9"', bytearray(b'[]'), '', '{', '[1,', '{"a" 1}', '"\\u12"', '01', 'NaN', '-Infinity', '1e999', '9' * 40, '{"a": 1, "a": 2}', '[1] 2', '\ufeff1', 1, None, '"' + '\\ud83d\\ude00' + '"', '"\\ud83d"', '"a\x01"', b'"\xff"', '[' * 199 + ']' * 199, '[' * 201 + ']' * 201:
    r = outcome(from_json, x)
    print(f'  {show(x)[:60]} -> {r[:120]}')
for options in {'allow_inf_nan': False}, {'cache_strings': 'keys'}, {'cache_strings': 'none'}, {'cache_strings': False}, {'cache_strings': 'x'}, {'allow_partial': True}, {'allow_partial': 'trailing-strings'}, {'allow_partial': 'off'}, {'allow_partial': 'x'}:
    for x in 'NaN', '{"a": "a", "b": ["x', '[1, 2', '[1, tru', '{"a": 1, "b', '"abc', '':
        print(f'  {x!r} {options} -> {outcome(from_json, x, **options)}')
