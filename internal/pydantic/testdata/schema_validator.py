import copy
import pickle
import re
import types

import pydantic_core._pydantic_core as m
from pydantic_core import ArgsKwargs, SchemaError, SchemaValidator, ValidationError

V = SchemaValidator
v = V({'type': 'any'})


def text(r):
    return re.sub(r'0x[0-9a-f]+', '0x..', r)


def t(name, f):
    try:
        r = text(repr(f()))
    except BaseException as e:
        r = f'{type(e).__name__}: {text(str(e))}'
        if notes := getattr(e, '__notes__', None):
            r += f' {notes}'
        if e.__cause__ or e.__context__:
            r += f' cause {e.__cause__!r} context {e.__context__!r}'
    print(f'{name} -> {r}')


class True_:
    def __bool__(self):
        return True


class Str(str):
    pass


class Dict(dict):
    pass


class Bad:
    def __repr__(self):
        raise RuntimeError('no repr')


print('# the constructor')
t('nothing', lambda: V())
t('int', lambda: V(1))
t('None', lambda: V(None))
t('empty', lambda: V({}))
t('type 1', lambda: V({'type': 1}))
t('type None', lambda: V({'type': None}))
t('unknown', lambda: V({'type': 'zz'}))
t('unknown %', lambda: V({'type': '%s %d "x"'}))
t('invalid', lambda: V({'type': 'invalid'}))
t('surrogate', lambda: V({'type': '\ud800'}))
t('str subclass', lambda: V({'type': Str('any')}))
t('dict subclass', lambda: V(Dict(type='any')))
t('config 5', lambda: V({'type': 'any'}, 5))
t('config []', lambda: V({'type': 'any'}, []))
t('config None', lambda: V({'type': 'any'}, None))
t('keywords', lambda: V(schema={'type': 'any'}, config={}, _use_prebuilt=False))
t('4 arguments', lambda: V({'type': 'any'}, None, False, 1))
t('unknown keyword', lambda: V({'type': 'any'}, x=1))
t('_use_prebuilt 1', lambda: V({'type': 'any'}, None, 1))
t('hide_input_in_errors', lambda: V({'type': 'any'}, {'hide_input_in_errors': 1}))
t('validation_error_cause', lambda: V({'type': 'any'}, {'validation_error_cause': None}))
for mode in True, False, 'all', 'keys', 'none', 'x', 1, None:
    t(f'cache_strings {mode!r}', lambda: V({'type': 'any'}, {'cache_strings': mode}))
t('new', lambda: V.__new__(V))
t('new of int', lambda: V.__new__(int, {'type': 'any'}))
t('object.__new__', lambda: object.__new__(V))
t('__init__', lambda: v.__init__(1, 2, x=3))
t('subclass', lambda: type('X', (V,), {}))
t('set on the class', lambda: setattr(V, 'x', 1))
t('set title', lambda: setattr(v, 'title', 5))
t('set foo', lambda: setattr(v, 'foo', 5))

print('# errors inside')
t('bool strict 1', lambda: V({'type': 'bool', 'strict': 1}))
t('bool strict None', lambda: V({'type': 'bool', 'strict': None}))
t('bool config strict x', lambda: V({'type': 'bool'}, {'strict': 'x'}))
t('nullable', lambda: V({'type': 'nullable'}))
t('nullable 1', lambda: V({'type': 'nullable', 'schema': 1}))
t('nullable None', lambda: V({'type': 'nullable', 'schema': None}))
t('nested', lambda: V({'type': 'nullable', 'schema': {'type': 'nullable', 'schema': {'type': 'x'}}}))
t('nested invalid', lambda: V({'type': 'nullable', 'schema': {'type': 'invalid'}}))
t('definitions', lambda: V({'type': 'definitions'}))
t('definitions, no schema', lambda: V({'type': 'definitions', 'definitions': []}))
t('definitions, tuple', lambda: V({'type': 'definitions', 'definitions': (), 'schema': {'type': 'any'}}))
t('definitions, item 1', lambda: V({'type': 'definitions', 'definitions': [1], 'schema': {'type': 'any'}}))
t('definitions, no ref', lambda: V({'type': 'definitions', 'definitions': [{'type': 'any'}], 'schema': {'type': 'any'}}))
t('definitions, ref 1', lambda: V({'type': 'definitions', 'definitions': [{'type': 'any', 'ref': 1}], 'schema': {'type': 'any'}}))
t('definitions, twice', lambda: V({'type': 'definitions', 'definitions': [{'type': 'any', 'ref': 'a'}, {'type': 'bool', 'ref': 'a'}], 'schema': {'type': 'any'}}))
t('definition-ref, no ref', lambda: V({'type': 'definition-ref'}))
t('definition-ref, not filled', lambda: V({'type': 'definition-ref', 'schema_ref': 'x`y'}))


print('# the arguments of the methods')
t('nothing', lambda: v.validate_python())
t('two', lambda: v.validate_python(1, 2))
t('twice', lambda: v.validate_python(1, input=2))
t('keyword', lambda: v.validate_python(input=2))
t('unknown', lambda: v.validate_python(1, foo=2))
for name in 'strict', 'from_attributes', 'by_alias', 'by_name':
    for value in True, False, None, 2, 'x', True_():
        t(f'{name} {type(value).__name__}', lambda: v.validate_python(1, **{name: value}))
for value in 'allow', 'forbid', 'ignore', 'x', '', '\ud800', None, 1, Str('allow'):
    t(f'extra {value!r}', lambda: v.validate_python(1, extra=value))
for value in True, False, 'off', 'on', 'trailing-strings', 'x', 2, None, Str('on'), '\ud800':
    t(f'allow_partial {value!r}', lambda: v.validate_python(1, allow_partial=value))
t('order', lambda: v.validate_python(1, by_name=1, strict=1, extra='x'))
t('order', lambda: v.validate_python(1, by_name=1, extra='x'))
t('context', lambda: v.validate_python(1, context={}, self_instance=3))
t('isinstance', lambda: (v.isinstance_python(1), v.isinstance_python(1, strict=True), v.isinstance_python(1, by_name=True)))
t('isinstance, allow_partial', lambda: v.isinstance_python(1, allow_partial=True))
t('isinstance, extra', lambda: v.isinstance_python(1, extra='x'))
t('json', lambda: v.validate_json(1))
t('json None', lambda: v.validate_json(None))
t('json, from_attributes', lambda: v.validate_json('1', from_attributes=True))
t('json, extra', lambda: v.validate_json(1, extra='x'))
t('json', lambda: v.validate_json('[1, {"a": [true, null, 1.5, "x", 123456789012345678901234567890]}]', strict=True, context=1, self_instance=2, by_alias=True, by_name=False))
t('json, partial', lambda: (v.validate_json('[1, "ab', allow_partial=True), v.validate_json('[1, "ab', allow_partial='trailing-strings')))
t('json, partial off', lambda: v.validate_json('[1, "ab'))
t('strings', lambda: (v.validate_strings('x'), v.validate_strings({'a': 'b', 1: {}})))
t('strings 1', lambda: v.validate_strings(1))
t('strings 1, extra', lambda: v.validate_strings(1, extra='x'))
t('strings 1, extra 1', lambda: v.validate_strings(1, extra=1))
t('strings x, extra', lambda: v.validate_strings('1', extra='x'))
t('strings, from_attributes', lambda: v.validate_strings('x', from_attributes=True))
t('assignment, nothing', lambda: v.validate_assignment())
t('assignment, one', lambda: v.validate_assignment(1))
t('assignment, name 2', lambda: v.validate_assignment(1, 2, 3))
t('assignment, surrogate', lambda: v.validate_assignment(1, '\ud800', 3))
t('assignment', lambda: v.validate_assignment(1, 'a', 3))
t('assignment, keywords', lambda: v.validate_assignment(obj=1, field_name='a', field_value=3, strict=True, extra='allow', from_attributes=False, context=1, by_alias=None, by_name=True))
t('assignment, nullable', lambda: V({'type': 'nullable', 'schema': {'type': 'any'}}).validate_assignment(1, 'a', 3))
t('default', lambda: v.get_default_value(1))
t('default', lambda: (v.get_default_value(), v.get_default_value(strict=True, context=5)))
t('default, strict 1', lambda: v.get_default_value(strict=1))

print('# titles')
for config in None, {}, {'title': 'T'}, {'title': 5}, {'title': None}, {'title': 'a "b"\n\u200bé'}:
    t(f'{config}', lambda: V({'type': 'none'}, config).title)
    if config is None or type(config.get('title', '')) is str:
        t('repr', lambda: V({'type': 'none'}, config))
        t('error', lambda: V({'type': 'none'}, config).validate_python(1))
t('hidden input', lambda: V({'type': 'none'}, {'hide_input_in_errors': True}).validate_python(1))
t('no repr', lambda: V({'type': 'none'}).validate_python(Bad()))

print('# reprs')
for schema in (
    {'type': 'bool'},
    {'type': 'bool', 'strict': True},
    {'type': 'nullable', 'schema': {'type': 'nullable', 'schema': {'type': 'none'}}},
    {'type': 'definitions', 'definitions': [{'type': 'nullable', 'schema': {'type': 'bool'}, 'ref': 'a'}], 'schema': {'type': 'nullable', 'schema': {'type': 'definition-ref', 'schema_ref': 'a'}}},
    {'type': 'definitions', 'definitions': [{'type': 'nullable', 'schema': {'type': 'definition-ref', 'schema_ref': 'a'}, 'ref': 'a'}], 'schema': {'type': 'definition-ref', 'schema_ref': 'a'}},
):
    w = V(schema)
    print(w.title)
    print(w)

print('# pickle')
w = V({'type': 'nullable', 'schema': {'type': 'bool'}}, {'title': 'T'})
t('reduce', lambda: w.__reduce__())
t('reduce', lambda: v.__reduce__())
t('reduce', lambda: V({'type': 'any'}, {}).__reduce__())
t('pickle', lambda: (pickle.loads(pickle.dumps(w)).title, pickle.loads(pickle.dumps(w)).validate_python('yes'), copy.deepcopy(w).validate_python(None)))

print('# values')
nan = float('nan')
big = 10**30


class Index:
    def __init__(self, i):
        self.i = i

    def __index__(self):
        return self.i


class Float:
    def __float__(self):
        return 1.0


class BadFloat:
    def __float__(self):
        raise RuntimeError('float')


class Bytes(bytes):
    pass


python = [None, True, False, 0, 1, 2, -1, big, 0.0, -0.0, 1.0, 1.5, nan, float('inf'), 1e30, 'true', 'TRUE', 'oN', 'offf', '', ' 1', '\u0131', Str('no'), '\ud800', b'y', Bytes(b'N'), b'\xff',
    bytearray(b'1'), Index(1), Index(3), Index(big), Float(), BadFloat(), [], {}, 1j, ArgsKwargs(())]
json = ['true', 'false', 'null', '0', '1', '2', '-0', '1.0', '0.0', '1.5', '1e400', 'NaN', '"on"', '"\\u0131"', '""', '[]', '{}', '100000000000000000000']
for name, w in ('bool', V({'type': 'bool'})), ('strict', V({'type': 'bool', 'strict': True})), ('config', V({'type': 'bool'}, {'strict': True})), ('none', V({'type': 'none'})), ('nullable', V({'type': 'nullable', 'schema': {'type': 'bool'}})):
    def show(f, x, **kwargs):
        try:
            return repr(f(x, **kwargs))
        except ValidationError as e:
            e = e.errors(include_url=False, include_input=False)
            assert len(e) == 1 and e[0]['loc'] == ()
            return e[0]['type']

    print(name)
    for x in python:
        print('  py  ', type(x).__name__, text(ascii(x)), show(w.validate_python, x), show(w.validate_python, x, strict=False), show(w.validate_python, x, strict=True), w.isinstance_python(x))
    for x in json:
        print('  json', x, show(w.validate_json, x), show(w.validate_json, x, strict=True), show(w.validate_json, x, strict=False))
    for x in 'yes', 'off', '2', 'None', '\ud800', {}, {'a': 'b'}:
        print('  str ', ascii(x), show(w.validate_strings, x), show(w.validate_strings, x, strict=True))

print('# definitions')
loop = V({'type': 'definitions', 'definitions': [{'type': 'nullable', 'schema': {'type': 'definition-ref', 'schema_ref': 'a'}, 'ref': 'a'}], 'schema': {'type': 'definition-ref', 'schema_ref': 'a'}})
t('the same object again', lambda: loop.validate_python([]))
t('None', lambda: loop.validate_python(None))
t('strings', lambda: loop.validate_strings({}))
t('assignment', lambda: loop.validate_assignment([], 'a', 1))
t('default', lambda: loop.get_default_value())
t('unused', lambda: V({'type': 'definitions', 'definitions': [{'type': 'bool', 'ref': 'a'}], 'schema': {'type': 'any'}}).validate_python(5))

print('# prebuilt')


class Complete:
    __pydantic_complete__ = True
    __pydantic_validator__ = V({'type': 'bool'})


class Plug:
    __pydantic_complete__ = True
    __pydantic_validator__ = types.SimpleNamespace(__pydantic_schema_validator__=V({'type': 'none'}))


w = V({'type': 'nullable', 'schema': {'type': 'model', 'cls': Complete, 'schema': 5}})
t('repr', lambda: w)
t('used', lambda: (w.validate_python('yes'), w.title))
t('error', lambda: w.validate_python('x'))
w = V({'type': 'dataclass', 'cls': Plug, 'schema': 5})
t('plugin', lambda: (w.title, w.validate_python(None)))
t('assignment', lambda: w.validate_assignment(None, 'a', None))
t('default', lambda: w.get_default_value())
