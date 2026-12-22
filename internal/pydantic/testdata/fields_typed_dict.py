"""typed-dict: keys that are no str, extra items, partial validation, code that runs in the middle, and wrong schemas."""

from collections import UserDict
from collections.abc import Mapping

from oraclelib import *

f, a, i, s = cs.typed_dict_field, cs.any_schema(), cs.int_schema(), cs.str_schema()
d = cs.with_default_schema


def wrong(*items):
    """What SchemaValidator says to each schema."""
    title('wrong schemas')
    for schema in items:
        print(' ', show(schema))
        if make(SchemaValidator, schema):
            print('    built')


class S(str):
    pass


class IntSub(int):
    pass


keys = [{'a': 1, S('b'): 2}, {S('a'): 1}, {'a': 1, 5: 2}, {'a': 1, 2**70: 2}, {'a': 1, (1, 2): 3}, {'a': 1, None: 3}, {'a': 1, b'b': 3}, {'a': 1, 1.5: 3}, {'a': 1, IntSub(3): 3}]
for extra in 'allow', 'forbid', 'ignore':
    one(f'keys, extra {extra}', cs.typed_dict_schema({'a': f(i)}, extra_behavior=extra), keys, [], [{'a': '1', 'b': '2'}, {'a': '1', S('b'): '2'}, {'a': '1', 5: '2'}, {'a': '1', 'b': 2}, {'a': 1}, {'a': 1, 'b': '2'}])
title('the class of an extra key')
v = SchemaValidator(cs.typed_dict_schema({}, extra_behavior='allow'))
print([type(k).__name__ for k in v.validate_python({S('b'): 1})], [type(k).__name__ for k in v.validate_strings({S('b'): '1'})])
title('surrogates')
for extra in 'allow', 'forbid', 'ignore':
    v = SchemaValidator(cs.typed_dict_schema({'a': f(i)}, extra_behavior=extra))
    for x in {'a': 'x', '\ud800': 1}, {'a': 1, S('\ud800'): 1}, {'a': 1, 'b': '\ud800'}:
        for m in v.validate_python, v.validate_strings:
            r = outcome(m, x)
            print(extra, ascii(x), m.__name__, '->', ascii(r))

names = {'a': f(i, validation_alias='b'), 'c': f(i, required=False, validation_alias='d')}
for extra in 'allow', 'forbid', 'ignore':
    for by_name in None, True:
        one(f'extra keys that are names of fields, extra {extra}, by_name={by_name}', cs.typed_dict_schema(names, extra_behavior=extra), [{'b': 1, 'a': 2, 'c': 3, 'e': 4}], ['{"b": 1, "a": 2, "c": 3, "e": 4, "e": 5, "b": 6}'], by_name=by_name)

one('many fields', cs.typed_dict_schema({f'k{n}': f(i, validation_alias=f'K{n}') for n in range(70)}, extra_behavior='forbid'), [{f'K{n}': n for n in range(70)}, {f'K{n}': n for n in range(71)}])
one('extras_schema', cs.typed_dict_schema({'a': f(i)}, extra_behavior='allow', extras_schema=i), [{'a': 'x', 'b': 'y', 5: 6}, {'a': 1, 'b': '2'}], ['{"a": 1, "b": "x", "c": 3, "c": "z"}'], [{'a': '1', 'b': '2'}, {'a': '1', 'b': 'x'}])
one('extras_schema and extra in the call', cs.typed_dict_schema({'a': f(i)}, extra_behavior='allow', extras_schema=i), [{'a': 1, 'b': '2'}], extra='ignore')


def log(tag, result=None):
    def fn(value, info):
        print('     ', tag, show(value), show(info.data), info.field_name, info.mode)
        if result is not None:
            raise result
        return value

    return fn


def plain(tag, result=None):
    return cs.with_info_plain_validator_function(log(tag, result))


for tag, e in ('omit', PydanticOmit()), ('use default', PydanticUseDefault()), ('value', ValueError('v')), ('assertion', AssertionError('a')), ('runtime', RuntimeError('r')), ('key', KeyError('k')):
    for required in True, False:
        one(f'{tag}, required={required}', cs.typed_dict_schema({'a': f(a), 'b': f(plain('b', e), required=required), 'c': f(plain('c'))}), [{'a': 1, 'b': 2, 'c': 3}], ['{"a": 1, "b": 2, "c": 3}'])
one('extras_schema that omits', cs.typed_dict_schema({'a': f(a)}, extra_behavior='allow', extras_schema=plain('extra', PydanticOmit())), [{'a': 1, 'b': 2}])
one('extras_schema sees', cs.typed_dict_schema({'a': f(a)}, extra_behavior='allow', extras_schema=plain('extra')), [{'a': 1, 'b': 2, 'c': 3}])
one('nested', cs.typed_dict_schema({'a': f(cs.typed_dict_schema({'x': f(plain('x')), 'y': f(plain('y'))})), 'b': f(plain('b'))}), [{'a': {'x': 1, 'y': 2}, 'b': 3}])

title('defaults')
takes = lambda fn, **k: d(i, default_factory=fn, default_factory_takes_data=True, **k)
fields = {'a': f(i), 'b': f(takes(lambda data: data['a'] + 1)), 'c': f(takes(lambda data: len(data), validate_default=True))}
one('factories that take data', cs.typed_dict_schema(fields), [{'a': 1}, {'a': 'x'}, {}, {'a': 1, 'b': 'x'}, {'a': 1, 'b': 5}])
one('a factory that raises', cs.typed_dict_schema({'a': f(takes(lambda data: 1 / 0))}), [{}])
one('a wrong default', cs.typed_dict_schema({'a': f(d(i, default='x', validate_default=True), validation_alias='A'), 'b': f(d(i, default='5', validate_default=True))}), [{}])
one('defaults and required', cs.typed_dict_schema({'a': f(d(i, default=1), required=False), 'b': f(d(i))}), [{}, {'b': 1}])
one('on_error', cs.typed_dict_schema({'a': f(d(i, on_error='omit'), required=False), 'b': f(d(i, default=7, on_error='default'))}), [{'a': 'x', 'b': 'y'}, {}])

title('partial')
parts = {'a': f(i), 'b': f(cs.list_schema(i)), 'c': f(i, required=False), 'd': f(s, required=False)}
for extra in None, 'allow':
    v = SchemaValidator(cs.typed_dict_schema(parts, extra_behavior=extra, extras_schema=i if extra else None) if extra else cs.typed_dict_schema(parts))
    for text_ in '{"a": 1, "b": [1, "x', '{"a": 1, "b": [1, 2], "c": "x"}', '{"a": 1, "b": [1], "c": "x", "d": 5}', '{"b": [1], "a": "x"}', '{"a": 1, "b": [1], "e": "x"}', '{"a": 1, "b": [1], "e": "x", "f": "y"}', '{"a": 1, "b": [1], "d": "tex', '{"a": 1', '{':
        for mode in 'off', 'on', 'trailing-strings':
            say(f'{extra} {mode} {text_}', v.validate_json, text_, allow_partial=mode)
    for x in {'a': 1, 'b': [1], 'c': 'x'}, {'a': 1, 'c': 'x', 'b': [1, 'y']}, {'a': 1, 'b': [1], 5: 'x'}, UserDict(a=1, b=[1], c='x'):
        say(f'{extra} python {show(x)}', v.validate_python, x, allow_partial=True)
    say(f'{extra} strings', v.validate_strings, {'a': '1', 'b': 'x'}, allow_partial=True)
one('partial with an alias', cs.typed_dict_schema({'a': f(i, required=False, validation_alias=['x', 0])}), [{'x': ['y']}, {'x': ['y'], 'z': 1}], allow_partial=True)


class Map(Mapping):
    def __init__(self, items, /, **over):
        self._items, self.over = items, over

    def __getitem__(self, key):
        return dict(self._items)[key]

    def __len__(self):
        return len(self._items)

    def __iter__(self):
        return iter(dict(self._items))

    def items(self):
        r = self.over.get('items', self._items)
        if isinstance(r, Exception):
            raise r
        return r

    def keys(self):
        r = self.over.get('keys', dict(self._items).keys())
        if isinstance(r, Exception):
            raise r
        return r

    def __repr__(self):
        return 'Map()'


title('mappings')
pairs = [('a', 1), ('b', 2)]
v = SchemaValidator(cs.typed_dict_schema({'a': f(i), 'b': f(i, required=False)}, extra_behavior='forbid'))
for x in Map(pairs), Map(pairs, items=pairs + [('c', 3)]), Map(pairs, items=[1]), Map(pairs, items=[(1, 2, 3)]), Map(pairs, items=[['a', 1]]), Map(pairs, items=ValueError('items')), Map(pairs, items=iter([('z', 1)])):
    say('extra', v.validate_python, x)
    say('strict', v.validate_python, x, strict=True)
v = SchemaValidator(cs.typed_dict_schema({'a': f(i), 'b': f(i)}))
for x in Map([('a', 1), ('b', 'x')]), Map([('a', 1), ('b', 'x')], keys=ValueError('keys')), Map([('a', 1), ('b', 'x')], keys=['b', 'a']), Map([('a', 1), ('b', 'x')], keys=5), Map([], keys=[]):
    say('partial', v.validate_python, x, allow_partial=True)

title('a union counts the fields')
one('smart', cs.union_schema([cs.typed_dict_schema({'a': f(i, required=False)}), cs.typed_dict_schema({'a': f(i, required=False), 'b': f(i, required=False)})]), [{'a': 1}, {'a': 1, 'b': 2}, {}])

title('names')
class T: pass
for more in {}, {'cls_name': 'Name'}, {'cls': T}, {'cls_name': 1}, {'cls_name': 1, 'cls': T}, {'cls': 1}, {'cls_name': 'N', 'cls': T}, {'cls_name': '\ud800'}:
    v = make(SchemaValidator, {'type': 'typed-dict', 'fields': {}, **more})
    if v:
        print(ascii(more) if 'cls' not in more else list(more), v.title)

field = {'type': 'typed-dict-field', 'schema': i}
wrong(
    {'type': 'typed-dict', 'fields': []},
    {'type': 'typed-dict', 'fields': {'a': 1}},
    {'type': 'typed-dict', 'fields': {1: field}},
    {'type': 'typed-dict', 'fields': {'a': {**field, 'required': 1}}},
    {'type': 'typed-dict', 'fields': {'a': {**field, 'schema': None}}},
    {'type': 'typed-dict', 'fields': {'a': {**field, 'schema': {}}}},
    {'type': 'typed-dict', 'fields': {}, 'total': 1},
    {'type': 'typed-dict', 'fields': {}, 'strict': 1},
    {'type': 'typed-dict', 'fields': {}, 'config': 1},
    {'type': 'typed-dict', 'fields': {}, 'config': None},
    {'type': 'typed-dict', 'fields': {}, 'extra_behavior': None},
    {'type': 'typed-dict', 'fields': {}, 'extra_behavior': 1},
    {'type': 'typed-dict', 'fields': {}, 'extra_behavior': None, 'config': {'extra_fields_behavior': 'x'}},
    {'type': 'typed-dict', 'fields': {}, 'config': {'extra_fields_behavior': 'x'}},
    {'type': 'typed-dict', 'fields': {}, 'extra_behavior': 'allow', 'extras_schema': None},
    {'type': 'typed-dict', 'fields': {}, 'extra_behavior': 'allow', 'extras_schema': {'type': 'x'}},
    {'type': 'typed-dict', 'fields': {}, 'extra_behavior': 'forbid', 'extras_schema': i},
    {'type': 'typed-dict', 'fields': {}, 'config': {'loc_by_alias': 1}},
    {'type': 'typed-dict', 'fields': {}, 'config': {'validate_by_alias': 1}},
    {'type': 'typed-dict', 'fields': {}, 'config': {'validate_by_name': 1}},
    {'type': 'typed-dict', 'fields': {}, 'config': {'validate_by_name': None}},
    {'type': 'typed-dict', 'fields': {'a': f(cs.typed_dict_schema({'b': f({'type': 'y'})}))}},
)
