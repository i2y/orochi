"""Lookup keys: what is an alias, and what each kind of path finds in each kind of input."""

from collections import OrderedDict, UserDict, deque
from types import MappingProxyType

from oraclelib import *

f, a = cs.typed_dict_field, cs.any_schema()


class S(str):
    pass


class Index:
    def __index__(self):
        return 1


class BadIndex:
    def __index__(self):
        raise RuntimeError('index')


class L(list):
    pass


title('aliases')
for alias in (
    'x', S('x'), '', 'a.b', None, 1, ('x',), {}, b'x',
    [], ['x'], [S('x'), S('y')], ['x', 1], ['x', -1], ['x', True], ['x', Index()], ['x', 2**64 - 1, -(2**63)], L(['x', 0]),
    [1], ['x', 1.5], ['x', None], ['x', 2**64], ['x', -(2**63) - 1], ['x', ['y']], ['x', BadIndex()],
    [[]], [['x']], [['x'], ['y', 0]], [['x'], []], [['x'], 'y'], [['x'], [1]], [[['x']]], L([L(['x'])]), [('x',)],
    '\ud800', ['\ud800'], ['x', '\ud800'], [['x', '\ud800']],
):
    schema = {'type': 'typed-dict', 'fields': {'f': {'type': 'typed-dict-field', 'schema': a, 'validation_alias': alias}}}
    v = make(SchemaValidator, schema)
    if v:
        say(ascii(alias) if isinstance(alias, str) else show(alias), v.validate_python, {})


class GetItem:
    def __init__(self, items):
        self.items = items

    def __getitem__(self, key):
        return self.items[key]


class Raises:
    def __getitem__(self, key):
        raise RuntimeError('getitem')


class Upper(dict):
    """A dict whose own __getitem__ is only used below the first step."""

    def __getitem__(self, key):
        return f'<{key}>'


class Missing(dict):
    def __missing__(self, key):
        return f'missing {key}'


def paths(*path):
    return cs.typed_dict_schema({'f': f(a, validation_alias=list(path), required=False)})


inputs = [
    {}, {'x': 1}, {'x': None}, {'x': 'abc'}, {'x': b'abc'}, {'x': [1, 2]}, {'x': (1, 2)}, {'x': {}}, {'x': {0: 'zero', -1: 'minus', 'y': 'why'}},
    {'x': deque([5, 6])}, {'x': GetItem([7, 8])}, {'x': GetItem({'y': 9})}, {'x': Raises()}, {'x': Upper()}, {'x': Missing()}, {'x': {'y': [1, {'z': 3}]}},
    Upper(x=[1, 2]), Missing(), OrderedDict(x=[3]), once('mappingproxy', lambda: MappingProxyType({'x': [4, {'z': 5}]})), once('UserDict', lambda: UserDict(x={'y': 6})),
]
js = [
    '{}', '{"x": 1}', '{"x": null}', '{"x": "abc"}', '{"x": [1, 2]}', '{"x": []}', '{"x": {"0": 1, "y": 2}}', '{"x": {"y": 1, "y": 2}}',
    '{"x": {"y": 1}, "x": 5}', '{"x": 5, "x": {"y": [1, {"z": 3}]}}', '{"x": [1, 2], "x": [3]}',
]
st = [{}, {'x': 'abc'}, {'x': {'y': 'z', '0': 'n'}}, {'x': {'y': 1}}, {'x': {'y': {'z': 'q'}}}, {'x': 1}]
for path in ['x'], ['x', 0], ['x', 1], ['x', -1], ['x', -2], ['x', -3], ['x', 'y'], ['x', 'y', 1, 'z'], ['x', 'y', 'z'], ['x', 2**63]:
    one(f'path {path}', paths(*path), inputs, js, st)


title('a mapping whose get fails')


class BadGet(UserDict):
    def get(self, key, default=None):
        raise RuntimeError(f'get {key}')


class OwnGet(UserDict):
    def get(self, key, default=None):
        return default if key == 'x' else ('got', key, type(default).__name__)


v = SchemaValidator(cs.typed_dict_schema({'x': f(a, required=False), 'y': f(a)}))
say('BadGet', v.validate_python, BadGet(x=1))
say('OwnGet', v.validate_python, OwnGet(x=1))


title('several aliases')
choices = [['x', 'y'], ['z'], ['w', 0]]
for by_alias, by_name in (None, None), (True, False), (False, True), (True, True), (False, False), (None, True), (False, None):
    for loc_by_alias in True, False:
        v = SchemaValidator(cs.typed_dict_schema({'f': f(cs.int_schema(), validation_alias=choices)}, config={'loc_by_alias': loc_by_alias}))
        for x in {'x': {'y': 'a'}, 'z': 1}, {'x': 1, 'z': 'a'}, {'w': ['a']}, {'f': 'a'}, {'f': 1, 'z': 2}, {}:
            say(f'{by_alias} {by_name} {loc_by_alias} {x}', v.validate_python, x, by_alias=by_alias, by_name=by_name)
for key in 'validate_by_alias', 'validate_by_name':
    for value in True, False:
        one(f'{key}={value}', cs.typed_dict_schema({'f': f(cs.int_schema(), validation_alias='z'), 'g': f(a, required=False)}, config={key: value}), [{'z': 1}, {'f': 1}, {'g': 2}], ['{"z": 1, "f": 2}'])
