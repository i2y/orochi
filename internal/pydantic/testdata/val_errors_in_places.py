# Exceptions of functions, of defaults and of the keys of a dict, at every
# place where a validator can meet one: fields that are left out, items, keys,
# arguments, choices of a union and assignments.
import dataclasses
import re
import types
import typing

from pydantic_core import ArgsKwargs, PydanticCustomError, PydanticOmit, PydanticUseDefault, SchemaError, SchemaValidator, ValidationError, to_json

INT = {'type': 'int'}
STR = {'type': 'str'}
ANY = {'type': 'any'}


class Boom(Exception):
    pass


class Model:
    __slots__ = '__dict__', '__pydantic_fields_set__', '__pydantic_extra__', '__pydantic_private__'

    def __repr__(self):
        return f'Model({self.__dict__}, {sorted(self.__pydantic_fields_set__)}, {self.__pydantic_extra__})'


@dataclasses.dataclass
class DC:
    a: int = 1


class NT(typing.NamedTuple):
    a: int = 0


def outcome(f, *args):
    try:
        r = f(*args)
        if type(r) is tuple and type(r[-1]) is set:
            r = *r[:-1], sorted(r[-1])
        r = repr(r)
    except ValidationError as e:
        r = '! ' + e.title + ' ' + '; '.join(f"{x['loc']} {x['type']} {x['msg']}" for x in e.errors(include_url=False))
    except BaseException as e:
        r = f'! {type(e).__name__}: {e}'
    return ascii(re.sub(r' at 0x[0-9a-fA-F]+', ' at 0x..', r))


def field(kind, schema, **k):
    return {'type': kind, 'schema': schema, **k}


def fields_of(a, b=INT, **k):
    return {'type': 'model-fields', 'fields': {'a': field('model-field', a), 'b': field('model-field', b)}, **k}


def arguments(a, kind='arguments', mode=None):
    last = {'name': 'a', 'schema': a}
    if mode:
        last['mode'] = mode
    return {'type': kind, 'arguments_schema': [{'name': 'b', 'schema': INT}, last]}


print('keys that raise')


class Key(str):
    """A key whose hash or comparison raises after some uses."""

    hashes = eqs = 10**9

    def __hash__(self):
        Key.hashes -= 1
        if Key.hashes < 0:
            raise Boom('hash')
        return str.__hash__(self)

    def __eq__(self, other):
        Key.eqs -= 1
        if Key.eqs < 0:
            raise Boom('eq')
        return str.__eq__(self, other)


for extra in 'ignore', 'forbid', 'allow':
    model_fields = {'type': 'model-fields', 'fields': {'a': field('model-field', INT)}, 'extra_behavior': extra}
    data_class = {'type': 'dataclass-args', 'dataclass_name': 'DC', 'fields': [{'type': 'dataclass-field', 'name': 'a', 'schema': INT}], 'extra_behavior': extra}
    schemas = {
        'typed dict': {'type': 'typed-dict', 'fields': {'a': field('typed-dict-field', INT)}, 'extra_behavior': extra},
        'model fields': model_fields,
        'model': {'type': 'model', 'cls': Model, 'schema': model_fields},
        'dataclass arguments': data_class,
        'dataclass': {'type': 'dataclass', 'cls': DC, 'fields': ['a'], 'schema': data_class},
        'dict': {'type': 'dict', 'keys_schema': STR},
        'literal keys': {'type': 'dict', 'keys_schema': {'type': 'literal', 'expected': ['a', 'b']}},
    }
    for name, schema in schemas.items():
        v = SchemaValidator(schema)
        for value in {Key('a'): 1, Key('b'): 2}, {Key('b'): 2, 'a': 1}, types.MappingProxyType({Key('a'): 1, Key('c'): 2}):
            for counter in 'hashes', 'eqs':
                seen = []
                for uses in range(8):
                    setattr(Key, counter, uses)
                    r = outcome(v.validate_python, value)
                    setattr(Key, counter, 10**9)
                    if r not in seen:
                        seen.append(r)
                print(extra, name, counter, *seen)

print('places')
RAISED = [Boom('x'), ValueError('v'), PydanticOmit(), PydanticUseDefault(), PydanticCustomError('t', 'm')]


def places(s):
    """Schemas that use s, each with values."""
    named = [{'b': 1}, {'b': 1, 'a': 2}, {'a': 2}]
    both = [*named, ArgsKwargs((1, 2)), ArgsKwargs((1,))]
    yield 'typed dict', {'type': 'typed-dict', 'fields': {'a': field('typed-dict-field', s, required=False), 'b': field('typed-dict-field', INT)}}, named
    yield 'model fields', fields_of(s), named
    yield 'dataclass', {'type': 'dataclass-args', 'dataclass_name': 'DC', 'fields': [{'type': 'dataclass-field', 'name': n, 'schema': x} for n, x in (('a', s), ('b', INT))]}, both
    yield 'arguments', arguments(s), both
    yield 'arguments v3', arguments(s, 'arguments-v3'), both
    yield 'v3 args', arguments(s, 'arguments-v3', 'var_args'), [{'b': 1, 'a': [5]}, {'b': 1}, ArgsKwargs((1, 2))]
    yield 'v3 kwargs', arguments(s, 'arguments-v3', 'var_kwargs_uniform'), [{'b': 1, 'a': {'q': 1}}, {'b': 1}, ArgsKwargs((1,), {'q': 2})]
    yield 'named tuple', {'type': 'named-tuple', 'cls': NT, 'fields': [{'type': 'named-tuple-field', 'name': n, 'schema': x} for n, x in (('b', INT), ('a', s))]}, both
    yield 'list', {'type': 'list', 'items_schema': s}, [[1, 2]]
    yield 'tuple', {'type': 'tuple', 'items_schema': [INT, s]}, [(1, 2), (1,)]
    yield 'variadic tuple', {'type': 'tuple', 'items_schema': [s, INT], 'variadic_item_index': 0}, [(1, 2), (1,)]
    yield 'dict', {'type': 'dict', 'values_schema': s}, [{'a': 1}]
    yield 'keys', {'type': 'dict', 'keys_schema': s}, [{'a': 1}]
    yield 'set', {'type': 'set', 'items_schema': s}, [[1]]
    yield 'union', {'type': 'union', 'choices': [s, STR]}, [1, 'a']
    yield 'nullable', {'type': 'nullable', 'schema': s}, [1, None]
    yield 'json', {'type': 'json', 'schema': s}, ['1']
    yield 'custom error', {'type': 'custom-error', 'schema': s, 'custom_error_type': 'x', 'custom_error_message': 'y'}, [1]
    yield 'chain', {'type': 'chain', 'steps': [s, INT]}, [1]
    yield 'returned', {'type': 'call', 'function': lambda: 1, 'return_schema': s, 'arguments_schema': {'type': 'arguments', 'arguments_schema': []}}, [ArgsKwargs(())]


def failing(e):
    def f(*args):
        raise e

    return f


for e in RAISED:
    plain = {'type': 'function-plain', 'function': {'type': 'no-info', 'function': failing(e)}}
    for where, inner in ('default', {'schema': INT, 'default_factory': failing(e)}), ('validator', {'schema': plain, 'default': 1}), ('validated default', {'schema': plain, 'default': 1, 'validate_default': True}):
        for on_error in 'raise', 'omit', 'default':
            for name, schema, values in places({'type': 'default', 'on_error': on_error, **inner}):
                start = f'{type(e).__name__} {where} {on_error} {name}'
                try:
                    v = SchemaValidator(schema)
                except SchemaError as error:
                    print(start, ascii(str(error)))
                    continue
                for value in values:
                    print(start, value, outcome(v.validate_python, value), '' if isinstance(value, ArgsKwargs) else outcome(v.validate_json, to_json(value)))

print('assignment')


def pass_on(kind, schema):
    f = (lambda x, handler, info: handler(x)) if kind == 'wrap' else (lambda x, info: x)
    return {'type': 'function-' + kind, 'function': {'type': 'with-info', 'function': f}, 'schema': schema}


for e in RAISED:
    for on_error in 'raise', 'omit', 'default':
        s = {'type': 'default', 'schema': {'type': 'function-plain', 'function': {'type': 'no-info', 'function': failing(e)}}, 'default': 1, 'on_error': on_error}
        model = {'type': 'model', 'cls': Model, 'schema': fields_of(s, extra_behavior='allow', extras_schema=s)}
        data_class = {'type': 'dataclass', 'cls': DC, 'fields': ['a'], 'schema': {'type': 'dataclass-args', 'dataclass_name': 'DC', 'fields': [{'type': 'dataclass-field', 'name': 'a', 'schema': s}], 'extra_behavior': 'allow'}}
        schemas = {'model': model, 'dataclass': data_class, 'nullable': {'type': 'nullable', 'schema': model}, 'default': {'type': 'default', 'schema': model, 'default': 1}, 'definition': {'type': 'definitions', 'schema': {'type': 'definition-ref', 'schema_ref': 'r'}, 'definitions': [{**model, 'ref': 'r'}]}}
        schemas |= {f'{kind} {name}': pass_on(kind, schemas[name]) for kind in ('wrap', 'before', 'after') for name in ('model', 'dataclass')}
        for name, schema in schemas.items():
            try:
                v = SchemaValidator(schema)
            except SchemaError as error:
                print(on_error, name, ascii(str(error)))
                continue
            for attribute in 'a', 'b', 'z':
                if name.endswith('dataclass'):
                    target = DC(1)
                else:
                    target = Model()
                    target.__dict__.update(a=1, b=1)
                    for n, x in ('fields_set', {'b'}), ('extra', {}), ('private', None):
                        object.__setattr__(target, f'__pydantic_{n}__', x)
                print(type(e).__name__, on_error, name, attribute, outcome(v.validate_assignment, target, attribute, 5), target)
