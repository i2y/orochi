# Serializers in places where they are seldom found: functions that want a
# field where there is none, named tuples as choices of a union, classes whose
# names cannot be read, conditions that fail, values that change meanwhile.
import collections
import re
import typing
import warnings

from pydantic_core import SchemaSerializer, SchemaValidator

INT = {'type': 'int'}
STR = {'type': 'str'}


class Boom(Exception):
    pass


def fail(*args):
    raise Boom('fail')


def outcome(f, *args, **kwargs):
    with warnings.catch_warnings(record=True) as caught:
        warnings.simplefilter('always')
        try:
            r = repr(f(*args, **kwargs))
        except Exception as e:
            r = f'{type(e).__name__}: {e}'
    r += ''.join(f' WARNING {w.category.__name__}: {w.message}' for w in caught)
    return ascii(re.sub(r' at 0x[0-9a-fA-F]+', ' at 0x..', r))


def show(name, serializer, value, **options):
    print(name, outcome(serializer.to_python, value, **options))
    print(name, 'json', outcome(serializer.to_python, value, mode='json', **options))
    print(name, 'to_json', outcome(serializer.to_json, value, **options))


class Model:
    __slots__ = '__dict__', '__pydantic_fields_set__', '__pydantic_extra__', '__pydantic_private__'


def model(cls, extra=None, **attributes):
    m = cls.__new__(cls)
    for name, value in ('__dict__', attributes), ('__pydantic_fields_set__', {*attributes}), ('__pydantic_extra__', extra), ('__pydantic_private__', None):
        object.__setattr__(m, name, value)
    return m


print('functions that want a field')
FLAGS = dict.fromkeys(('by_alias', 'exclude_unset', 'exclude_defaults', 'exclude_none', 'round_trip', 'serialize_as_any'), True)
for is_field in True, False:
    for info in True, False:
        for mode in 'plain', 'wrap':

            def function(*args):
                last = args[-1]
                r = [len(args), type(last).__name__]
                if info:
                    r += [repr(last), getattr(last, 'field_name', 'no field name'), last.include, last.exclude, last.context, last.mode, last.exclude_unset, last.mode_is_json(), sorted(last.__dict__)]
                return repr(r)

            ser = {'type': 'function-' + mode, 'function': function, 'is_field_serializer': is_field, 'info_arg': info}
            schema = {'type': 'any', 'serialization': ser}
            name = f'{mode} is_field={is_field} info={info}'
            show(name, SchemaSerializer(schema), 5)
            show(name + ' list', SchemaSerializer({'type': 'list', 'items_schema': schema}), [1])
            show(name + ' keys', SchemaSerializer({'type': 'dict', 'keys_schema': schema}), {1: 2})
            fields = {'a': {'type': 'typed-dict-field', 'schema': schema}, 'b': {'type': 'typed-dict-field', 'schema': {'type': 'list', 'items_schema': schema}}}
            show(name + ' typed dict', SchemaSerializer({'type': 'typed-dict', 'fields': fields}), {'a': 1, 'b': [2]}, context={'x': 1}, include={'a': ..., 'b': {0}}, exclude={'z'}, **FLAGS)
            fields = {'type': 'model-fields', 'fields': {'a': {'type': 'model-field', 'schema': schema}}, 'extra_behavior': 'allow', 'extras_schema': schema}
            show(name + ' model', SchemaSerializer({'type': 'model', 'cls': Model, 'schema': fields}), model(Model, {'z': 1}, a=1))
            show(name + ' of a model', SchemaSerializer({'type': 'model', 'cls': Model, 'schema': fields, 'serialization': ser}), model(Model, a=1))
            show(name + ' union', SchemaSerializer({'type': 'union', 'choices': [schema, INT]}), 5)

print('named tuples and tuples as choices')


class One(typing.NamedTuple):
    a: int


class Two(typing.NamedTuple):
    a: int
    b: str


def named(cls, *names):
    return {'type': 'named-tuple', 'cls': cls, 'fields': [{'type': 'named-tuple-field', 'name': n, 'schema': INT} for n in names]}


for choices in [named(One, 'a'), named(Two, 'a')], [named(tuple, 'a', 'b'), {'type': 'tuple', 'items_schema': [INT]}], [{'type': 'tuple', 'items_schema': [INT, STR], 'variadic_item_index': 1}, {'type': 'tuple', 'items_schema': [STR, INT], 'variadic_item_index': 0}]:
    for mode in 'smart', 'left_to_right':
        serializer = SchemaSerializer({'type': 'union', 'choices': choices, 'mode': mode})
        for value in One(1), One('x'), Two(1, 'a'), Two('a', 1), (1,), (1, 'a'), ('a', 1), ('a', 'b', 1), (), [1]:
            show(f'{mode} {value}', serializer, value)

print('definitions with a function')
for ref in 'r', None:
    wrapped = {'type': 'list', 'ref': ref, 'items_schema': {'type': 'definition-ref', 'schema_ref': 'r'}, 'serialization': {'type': 'function-wrap', 'function': lambda x, handler: [handler(x)]}}
    schema = {'type': 'definitions', 'schema': {'type': 'definition-ref', 'schema_ref': 'r'}, 'definitions': [wrapped]}
    print(ref, outcome(lambda: SchemaSerializer(schema).to_python([[], [[]]])), outcome(lambda: SchemaSerializer(schema).to_json([[], [[]]])))

print('classes whose names cannot be read')


def meta(name, f):
    class Meta(type):
        def __getattribute__(cls, attribute):
            return f() if attribute == name else type.__getattribute__(cls, attribute)

    return Meta


for name, f in ('__qualname__', fail), ('__name__', fail), ('__qualname__', lambda: 5), ('__name__', lambda: 5), ('__module__', fail):
    cls = meta(name, f)('C', (Model,), {'__slots__': ()})
    args = {'type': 'dataclass-args', 'dataclass_name': 'D', 'fields': [{'type': 'dataclass-field', 'name': 'a', 'schema': STR}]}
    for schema in {'type': 'model', 'cls': cls, 'schema': {'type': 'model-fields', 'fields': {'a': {'type': 'model-field', 'schema': STR}}}}, {'type': 'dataclass', 'cls': cls, 'fields': ['a'], 'schema': args}, {'type': 'is-instance', 'cls': cls}, {'type': 'is-subclass', 'cls': cls}, {'type': 'enum', 'cls': cls, 'members': [1]}, {'type': 'named-tuple', 'cls': cls, 'fields': []}:
        print(name, schema['type'], outcome(lambda: SchemaSerializer(schema).to_python(model(cls, a=1))), outcome(lambda: SchemaSerializer(schema).to_json(5)), outcome(lambda: SchemaValidator(schema).title))

print('conditions and defaults')


class EqFails:
    __eq__ = fail
    __hash__ = None


class BoolFails:
    __bool__ = fail


class EqOdd:
    def __eq__(self, other):
        return BoolFails()

    __hash__ = None


for condition in fail, lambda x: x == 1, lambda x: 'x', lambda x: 1, lambda x: None:
    for kind in 'typed-dict', 'model-fields':
        a = {'type': kind.removesuffix('s') + '-field' * (kind == 'typed-dict'), 'schema': {'type': 'default', 'schema': INT, 'default': 2}, 'serialization_exclude_if': condition}
        serializer = SchemaSerializer({'type': kind, 'fields': {'a': a}})
        show(kind, serializer, {'a': 1})
        show(kind, serializer, {'a': 2}, exclude_defaults=True)
for default in EqFails(), EqOdd(), 5:
    serializer = SchemaSerializer({'type': 'typed-dict', 'fields': {'a': {'type': 'typed-dict-field', 'schema': {'type': 'default', 'schema': {'type': 'any'}, 'default': default}}}})
    for value in EqFails(), EqOdd(), 5:
        show(f'{type(default).__name__} {type(value).__name__}', serializer, {'a': value}, exclude_defaults=True)
        print(outcome(serializer.to_python, {'a': 1}, exclude={'a': value}), outcome(serializer.to_python, {'a': 1}, include=value))

print('containers that change')
for cls, kind in (list, 'list'), (collections.deque, 'deque'):
    for call in 'to_python', 'to_json':
        value = cls([1, 2, 3])

        def clear(x):
            value.clear()
            return x

        serializer = SchemaSerializer({'type': kind, 'items_schema': {'type': 'any', 'serialization': {'type': 'function-plain', 'function': clear}}})
        print(kind, outcome(getattr(serializer, call), value))
