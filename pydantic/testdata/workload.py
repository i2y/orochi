"""A model with most schema types, and calls of its validator and serializer whose results are known."""
import datetime
import decimal
import enum
import json
import time
import uuid

from pydantic_core import (
    MISSING, PydanticCustomError, PydanticOmit, PydanticUseDefault, SchemaSerializer, SchemaValidator, TzInfo, Url,
    ValidationError, from_json, to_json, to_jsonable_python,
)
from pydantic_core import core_schema as cs


def pause(v=None):
    time.sleep(0)  # releases the GIL
    return v


def wrap(v, handler, info):
    pause()
    try:
        return handler(v)
    finally:
        pause()


def positive(v, info):
    pause()
    if v < 0:
        raise PydanticCustomError('negative', 'Negative: {v}', {'v': v})
    if v == 13:
        raise PydanticUseDefault
    if v == 14:
        raise PydanticOmit
    return v


class Color(enum.Enum):
    red = 'red'
    blue = 'blue'


class Base:
    __slots__ = '__dict__', '__pydantic_fields_set__', '__pydantic_extra__', '__pydantic_private__'

    def __eq__(self, other):
        return type(self) is type(other) and self.__dict__ == other.__dict__


class Model(Base):
    pass


class Node(Base):
    pass


def field(schema, **k):
    return cs.model_field(schema, **k)


def make_schema():
    i, s, ref = cs.int_schema(), cs.str_schema(), cs.definition_reference_schema
    ser = cs.plain_serializer_function_ser_schema
    tagged = cs.tagged_union_schema(
        {k: cs.typed_dict_schema({'kind': cs.typed_dict_field(cs.literal_schema([k])), k: cs.typed_dict_field(t)}) for k, t in {'a': i, 'b': s}.items()},
        'kind',
    )
    node = cs.model_schema(
        Node,
        cs.model_fields_schema({'n': field(i), 'next': field(cs.with_default_schema(cs.nullable_schema(ref('node')), default=None))}),
        ref='node',
    )
    fields = {
        'id': field(cs.with_info_after_validator_function(positive, i)),
        'name': field(cs.str_schema(pattern=r'(?i)^[a-zé]+\d*$', to_lower=True)),
        'items': field(cs.list_schema(cs.union_schema([i, cs.with_info_wrap_validator_function(wrap, s)]))),
        'numbers': field(cs.dict_schema(s, cs.set_schema(i))),
        'when': field(cs.datetime_schema()),
        'span': field(cs.timedelta_schema()),
        'price': field(cs.decimal_schema(max_digits=8)),
        'uid': field(cs.uuid_schema()),
        'color': field(cs.enum_schema(Color, list(Color.__members__.values()))),
        'url': field(cs.url_schema()),
        'tagged': field(cs.list_schema(tagged)),
        'node': field(ref('node')),
        'raw': field(cs.json_schema(cs.list_schema(i))),
        'factory': field(cs.with_default_schema(i, default_factory=lambda: pause(7))),
        'text': field(cs.no_info_plain_validator_function(pause, serialization=ser(lambda v: pause(str(v)), return_schema=s))),
        'alias': field(cs.with_default_schema(cs.tuple_positional_schema([i, s]), default=(1, 'x')), validation_alias=[['ali', 0], ['other']]),
    }
    return cs.definitions_schema(cs.model_schema(Model, cs.model_fields_schema(fields, extra_behavior='allow', extras_schema=cs.any_schema()), config=cs.CoreConfig(title='Model')), [node])


class Workload:
    def __init__(self):
        schema = make_schema()
        self.validator = SchemaValidator(schema)
        self.serializer = SchemaSerializer(schema)
        for cls in Model, Node:
            cls.__pydantic_validator__, cls.__pydantic_serializer__ = self.validator, self.serializer
        Node.__pydantic_serializer__ = SchemaSerializer(cs.definitions_schema(cs.definition_reference_schema('node'), schema['definitions']))
        self.url = Url('https://user:pw@éxample.com:8080/a/b?q=1&r=2#f')
        self.zone = TzInfo(19800)
        self.expected = {k: self.calls(k) for k in range(24)}
        # The data of most of them is valid.
        assert [k for k, v in self.expected.items() if type(v[0]) is not dict] == [5, 11, 13, 17, 23]

    @staticmethod
    def data(k):
        node = None
        for n in range(k % 5 + 1):
            node = {'n': n, 'next': node}
        d = {
            'id': k, 'name': f'Name{k}', 'items': [k, f's{k}', '5', k + 1] * (k % 3 + 1), 'numbers': {f'n{k}': [1, 2, k]},
            'when': f'2020-01-{k + 1:02}T03:04:05+0{k % 9}:30', 'span': f'P{k}DT1H', 'price': f'{k}.25', 'uid': str(uuid.UUID(int=k)),
            'color': ('red', 'blue')[k % 2], 'url': f'http://h{k}.com/é', 'tagged': [{'kind': 'a', 'a': k}, {'kind': 'b', 'b': str(k)}],
            'node': node, 'raw': json.dumps([k] * 3), 'text': f't{k}', 'ali': [[k, 'y']], f'extra{k}': [k, {'x': None}],
        }
        if k % 6 == 5:  # errors at several places
            d |= {'name': '!', 'items': [k, None], 'tagged': [{'kind': 'c'}, {'kind': 'a', 'a': 'x'}], 'when': 'x', 'raw': '[1', 'id': -k}
        return d

    @staticmethod
    def outcome(f, *args, **kwargs):
        try:
            return f(*args, **kwargs)
        except ValidationError as e:
            pause()
            return e.title, str(e), repr(e.errors(include_context=False)), e.json(include_context=False)

    def calls(self, k):
        d = self.data(k)
        m = self.outcome(self.validator.validate_python, d)
        text = json.dumps(d)
        out = [getattr(m, '__dict__', m), self.outcome(self.validator.validate_json, text), self.validator.isinstance_python(d), from_json(text, allow_partial=True) == d]
        if type(m) is Model:
            m.when.replace(tzinfo=self.zone).isoformat()
            out += [self.serializer.to_python(m), self.serializer.to_json(m, indent=k % 3), self.serializer.to_python(m, mode='json', include={'node': {'next'}, 'items': {0, -1}}),
                    to_json(m), to_jsonable_python({'m': [m]}), sorted(m.__pydantic_fields_set__), repr(m.when), hash(m.url), str(m.url)]
            self.outcome(self.validator.validate_assignment, m, 'items', [k, 'z'])
            out.append(m.items)
        out += [str(self.url), self.url.host, self.url.query_params(), hash(self.url), self.url == Url(str(self.url)), repr(self.zone), hash(self.zone),
                datetime.datetime(2020, 1, 1, tzinfo=self.zone).isoformat(), list(self.zone.__reduce__()[1])]
        return out

    def check(self, k):
        got = self.calls(k)
        assert got == self.expected[k], (k, got, self.expected[k])
