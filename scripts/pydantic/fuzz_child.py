"""Runs the cases of fuzz.py inside the Python under test: one line of JSON for each case, before and after it.

A case is a Python expression for the schema, one for the config, and calls: [method, input, options], all as text."""

import dataclasses
import enum
import json
import sys
from collections import Counter, OrderedDict, deque, namedtuple
from datetime import date, datetime, time, timedelta, timezone
from decimal import Decimal
from fractions import Fraction
from uuid import UUID

sys.path[:0] = json.loads(sys.argv[1])
sys.modules['pydantic'] = None

import oraclelib
from oraclelib import *
from pydantic_core import MultiHostUrl, Url


plain_show = oraclelib.show


def show(v, depth=0):
    # The iterators are used up, because their repr is Rust's.
    if type(v).__name__ not in ('ValidatorIterator', 'SerializationIterator'):
        return plain_show(v, depth)
    out = []
    while len(out) < 10:
        try:
            out.append(show(next(v), depth + 1))
        except StopIteration:
            break
        except Exception as e:
            out.append(outcome(raise_it, e))
            break
    return f'{type(v).__name__}[{", ".join(out)}]'


def raise_it(e):
    raise e


oraclelib.show = show


# No object here has its address in its repr: the messages cut long reprs in the middle.
class A(Model):
    def __repr__(self):
        return show(self)

    def __hash__(self):  # the order in a set must not depend on addresses
        return 7

    @property
    def total(self):
        return show(self.__dict__)

    nothing = property(lambda self: None)

    @property
    def broken(self):
        raise ValueError('broken property')


class B(Model):
    __repr__, __hash__ = A.__repr__, A.__hash__
    total, nothing, broken = A.total, A.nothing, A.broken


class SubA(A):
    @property
    def total(self):
        return 'of SubA'


class Once:
    """An iterator."""

    def __init__(self, items):
        self.items = iter(items)

    def __iter__(self):
        return self

    def __next__(self):
        return next(self.items)

    def __repr__(self):
        return 'Once()'


class Attributes:
    def __init__(self, **values):
        self.__dict__.update(values)

    def __repr__(self):
        return f'Attributes({show(self.__dict__)})'


@dataclasses.dataclass
class D:
    a: object = None
    b: object = None
    c: object = None
    total, nothing, broken = A.total, A.nothing, A.broken


@dataclasses.dataclass
class SubD(D):
    d: object = None


class Color(enum.Enum):
    red = 'red'
    one = 1
    half = 0.5


class Number(enum.IntEnum):
    one = 1
    two = 2


class Word(str, enum.Enum):
    a = 'a'
    b = 'b'


N = namedtuple('N', 'a b c', defaults=[7])


def new(cls, fields_set=None, extra=None, **values):
    m = cls()
    if not hasattr(m, '__dict__'):
        return m
    m.__dict__.update(values)
    m.__pydantic_fields_set__ = set(values) if fields_set is None else fields_set
    m.__pydantic_extra__, m.__pydantic_private__ = extra, None
    return m


# The functions of the schemas. Their names say what they do.
def same(v, *info):
    return v


def to_text(v, *info):
    return f'<{show(v)}>'


def twice(v, *info):
    return [v, v]


def value_error(v, *info):
    raise ValueError('wrong value')


def assertion(v, *info):
    assert False, 'asserted'


def custom(v, *info):
    raise PydanticCustomError('own', 'own {x}', {'x': 1})


def known(v, *info):
    raise PydanticKnownError('less_than', {'lt': 5})


def omit(v, *info):
    raise PydanticOmit


def use_default(v, *info):
    raise PydanticUseDefault


def type_error(v, *info):
    raise TypeError('a bug')


def odd(v, *info):
    if isinstance(v, int) and v % 2 == 0:
        raise ValueError('even')
    return v


def tell(v, info):
    return [v, info.mode, info.field_name, show(info.data) if info.field_name else None, info.context, show(info.config)]


def w_call(v, handler, *info):
    return handler(v)


def w_catch(v, handler, *info):
    try:
        return handler(v)
    except ValidationError as e:
        return f'{e.error_count()} caught'


def w_twice(v, handler, *info):
    return [handler(v), handler(v)]


def w_loc(v, handler, *info):
    return handler(v, 'loc')


def w_never(v, handler, *info):
    return 'never'


def s_unexpected(v, *more):
    raise PydanticSerializationUnexpectedValue('not expected')


def s_mode(v, info):
    return [show(v), info.mode, show(info.include), show(info.exclude), info.round_trip, info.by_alias]


def make_list():
    return [1]


def from_data(data):
    return sorted(map(str, data))


def is_none(v):
    return v is None


def kind_of(v):
    return v.get('kind') if isinstance(v, dict) else getattr(v, 'kind', None)


def called(*args, **kwargs):
    return [args, kwargs]


def attempt(f, *args, **options):
    try:
        return outcome(f, *args, **options)
    except RecursionError:
        return 'RecursionError'


def run(case):
    schema, config = (eval(x, globals()) for x in (case['schema'], case['config']))
    out = []
    classes = {}
    for cls in SchemaValidator, SchemaSerializer:
        made = []
        if case['only'] and (cls is SchemaValidator) != (case['only'] == 'validate'):
            out.append('None')
            classes[cls] = None
            continue
        out.append(attempt(lambda: made.append(cls(schema, config))))
        classes[cls] = made[0] if made else None
    v, s = classes.values()
    for method, value, options in case['calls']:
        x, o = eval(value, globals()), eval(options, globals())
        if method == 'serialize':
            # What the validator makes is serialized, and the input itself when the validator refuses it.
            if v is not None:
                try:
                    x = v.validate_python(x)
                except Exception:
                    pass
            if s is not None:
                out.append(attempt(s.to_python, x, **o))
                o.pop('mode', None)
                out.append(attempt(s.to_json, x, **o))
        elif method == 'validate_assignment':
            # A dict or an object that the validator has changed shows, too.
            if v is not None:
                out.append(attempt(v.validate_assignment, *x, **o))
                out.append(show(x[0]))
        elif v is not None:
            out.append(attempt(getattr(v, method), x, **o))
    return out


for line in sys.stdin:
    case = json.loads(line)
    print(json.dumps({'start': case['id']}), flush=True)
    print(json.dumps({'id': case['id'], 'out': run(case)}), flush=True)
