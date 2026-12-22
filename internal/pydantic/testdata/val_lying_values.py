# Values and modules that do not keep their promises: methods of numbers that
# raise or return something odd, time zones without an offset, a patched
# time.localtime, patched classes, and models whose prebuilt validator is not
# one.
import collections
import contextlib
import copy
import decimal
import fractions
import re
import sys
import time
import types
import uuid
from datetime import date, datetime, timedelta, timezone, tzinfo
from decimal import Decimal
from fractions import Fraction

from pydantic_core import SchemaSerializer, SchemaValidator, ValidationError


class Boom(Exception):
    pass


def fail(*args, **kwargs):
    raise Boom('fail')


def outcome(f, *args, **kwargs):
    try:
        r = repr(f(*args, **kwargs))
    except ValidationError as e:
        r = '; '.join(f"{x['type']} {x['msg']}" for x in e.errors(include_url=False))
    except Exception as e:
        r = f'{type(e).__name__}: {e}'
    return ascii(re.sub(r' at 0x[0-9a-fA-F]+', ' at 0x..', r))[:300]


@contextlib.contextmanager
def patched(place, name, value):
    old = getattr(place, name)
    setattr(place, name, value)
    try:
        yield
    finally:
        setattr(place, name, old)


sys.unraisablehook = lambda u: print('unraisable', u.exc_type.__name__, u.exc_value)

print('numbers')


def lying(base, value, **methods):
    """A value of a subclass of base with other methods."""
    return ' '.join(methods), type('Lying', (base,), methods)(value)


VALUES = [
    lying(Decimal, '1', is_finite=fail),
    lying(Decimal, '1', is_finite=lambda s: 5),
    lying(Decimal, '1', is_nan=fail),
    *[lying(Decimal, '1', as_tuple=lambda s, r=r: r) for r in (5, (), (0, 5, 0), (0, (1, 2), 'q'), (0, (1, 2), 'F'), (0, (1, 2), 1.5), (0, (1, 'a', 0, 0), -1), [0, (1, 2), 0], (0, (1, 2), 2**70), (0, (1, 2), -(2**63)), (0, (1, 2), 2**63 - 1))],
    lying(Decimal, '1', as_tuple=fail),
    lying(Decimal, '1', __mod__=fail),
    lying(Decimal, '1', __mod__=lambda s, o: 'x'),
    lying(Decimal, '1', __lt__=fail, __le__=fail, __gt__=fail, __ge__=fail),
    lying(Decimal, '1', __lt__=lambda s, o: 'x', __le__=lambda s, o: [], __gt__=lambda s, o: 1, __ge__=lambda s, o: None),
    lying(Decimal, '1.5', __str__=fail),
    *[lying(Decimal, '1', as_integer_ratio=lambda s, r=r: r) for r in (5, (1,), ('x', 1), (1, 3))],
    lying(Decimal, '1', as_integer_ratio=fail),
    *[lying(Fraction, 1, as_integer_ratio=lambda s, r=r: r) for r in (5, (1, 1, 1), (), ('x', 1))],
    lying(Fraction, 1, __lt__=fail, __gt__=fail, __le__=fail, __ge__=fail),
    lying(int, 1, __float__=fail),
    lying(int, 1, __index__=fail),
    lying(int, 1, __lt__=fail, __gt__=fail, __mod__=fail),
    lying(float, 1.0, __float__=fail),
    lying(float, 1.0, is_integer=fail, __int__=fail, __trunc__=fail),
    lying(bytearray, b'a', decode=fail),
    lying(str, '1', __str__=fail),
    lying(complex, 1, __complex__=fail),
]
SCHEMAS = [
    {'type': 'int', 'gt': 0, 'multiple_of': 1},
    {'type': 'float', 'lt': 9, 'multiple_of': 0.5},
    {'type': 'str'},
    {'type': 'decimal'},
    {'type': 'decimal', 'max_digits': 3},
    {'type': 'decimal', 'decimal_places': 1},
    {'type': 'decimal', 'multiple_of': Decimal(1)},
    {'type': 'decimal', 'allow_inf_nan': True, 'le': Decimal(9)},
    {'type': 'fraction', 'gt': Fraction(0)},
    {'type': 'complex'},
    {'type': 'bool'},
    {'type': 'date'},
    {'type': 'timedelta'},
    {'type': 'literal', 'expected': [1, 'a', 1.5]},
]
validators = [SchemaValidator(s, {'coerce_numbers_to_str': True}) for s in SCHEMAS]
for name, value in VALUES:
    kind = f'{type(value).__base__.__name__} {name}'
    for schema, v in zip(SCHEMAS, validators):
        print(kind, schema, outcome(v.validate_python, value), outcome(v.validate_python, value, strict=True))
    for ser in 'any', 'int', 'float', 'decimal', 'str':
        s = SchemaSerializer({'type': ser})
        print(kind, 'serialize as', ser, outcome(s.to_python, value, mode='json', warnings=False), outcome(s.to_json, value, warnings=False))
    for bound in 'gt', 'multiple_of', 'max_digits', 'decimal_places':
        print(kind, bound, outcome(lambda: SchemaValidator({'type': 'decimal', bound: value}).validate_python(5)))

print('time zones')


class Zone(tzinfo):
    def __init__(self, f):
        self.f = f

    def utcoffset(self, when):
        return self.f(when)

    def __repr__(self):
        return 'Zone'


for name, f in ('raises', fail), ('none', lambda d: None), ('int', lambda d: 5), ('hour', lambda d: timedelta(hours=1)), ('days', lambda d: timedelta(days=2)), ('microseconds', lambda d: timedelta(microseconds=5)):
    aware = datetime(2020, 5, 5, tzinfo=Zone(f))
    for kind, value, other in ('datetime', aware, datetime(2020, 5, 5, 12, tzinfo=timezone.utc)), ('date', aware, date(2020, 5, 5)), ('time', aware.timetz(), datetime(2020, 5, 5, 12, tzinfo=timezone.utc).timetz()):
        print(name, kind, outcome(SchemaValidator({'type': kind}).validate_python, value), outcome(SchemaSerializer({'type': kind}).to_json, value, warnings=False))
        print(name, kind, outcome(lambda: SchemaValidator({'type': kind, 'gt': value}).validate_python(other)), outcome(SchemaValidator({'type': kind, 'gt': other}).validate_python, value))
        if kind != 'date':
            print(name, kind, [outcome(SchemaValidator({'type': kind, 'tz_constraint': c}).validate_python, value) for c in ('aware', 'naive', 0, 3600)])

print('time.localtime')
for name, f in ('raises', fail), ('none', lambda *a: None), ('no attribute', lambda *a: 5), *[(repr(x), lambda *a, x=x: types.SimpleNamespace(tm_gmtoff=x)) for x in ('x', 2**40, 1.5, None, 3600, 86400, -7 * 86400)]:
    for kind in 'date', 'datetime':
        for direction in 'past', 'future':
            schema = {'type': kind, 'now_op': direction}
            with patched(time, 'localtime', f):
                print(name, kind, direction, *[outcome(lambda: SchemaValidator(schema).validate_python(x)) for x in ((date(2000, 1, 1), date(2200, 1, 1)) if kind == 'date' else (datetime(2000, 1, 1), datetime(2200, 1, 1), datetime(2200, 1, 1, tzinfo=timezone.utc)))])

print('patched classes')
for module, name, uses in (decimal, 'Decimal', ('decimal', 'str')), (fractions, 'Fraction', ('fraction',)), (uuid, 'UUID', ('uuid',)), (copy, 'deepcopy', ('default',)), (collections, 'deque', ('deque',)):
    for wrong in None, 5:
        with patched(module, name, wrong):
            for kind in uses:
                schema = {'type': kind} if kind != 'default' else {'type': 'default', 'schema': {'type': 'int'}, 'default': [1], 'copy_default': True}
                print(name, wrong, kind, outcome(lambda: SchemaValidator(schema).validate_python(1)))

print('prebuilt validators and serializers')


class Holder:
    def __init__(self, validator):
        self.__pydantic_schema_validator__ = validator


class Fails:
    __pydantic_schema_validator__ = property(fail)


for validator in Holder(SchemaValidator({'type': 'int'})), Holder(5), Fails(), 5, SchemaValidator({'type': 'int'}), None:
    for serializer in SchemaSerializer({'type': 'int'}), 5, Fails():
        for complete in True, False, None, 5:
            cls = type('C', (), {'__slots__': ('__dict__', '__pydantic_fields_set__', '__pydantic_extra__', '__pydantic_private__'), '__pydantic_validator__': validator, '__pydantic_serializer__': serializer, '__pydantic_complete__': complete})
            schema = {'type': 'list', 'items_schema': {'type': 'model', 'cls': cls, 'schema': {'type': 'model-fields', 'fields': {'a': {'type': 'model-field', 'schema': {'type': 'int'}}}}}}
            print(type(validator).__name__, type(serializer).__name__, complete, outcome(lambda: SchemaValidator(schema).validate_python([5])), outcome(lambda: SchemaSerializer(schema).to_json([5], warnings=False)))
