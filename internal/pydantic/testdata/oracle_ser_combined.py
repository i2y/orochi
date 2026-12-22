from enum import Enum

from oraclelib import *

i, s, a, f, b = cs.int_schema(), cs.str_schema(), cs.any_schema(), cs.model_field, cs.bool_schema()
plain = cs.plain_serializer_function_ser_schema


class A(Model):
    pass


class B(Model):
    pass


class C(A):
    pass


def new(cls, **values):
    m = cls()
    m.__dict__.update(values)
    m.__pydantic_fields_set__, m.__pydantic_extra__, m.__pydantic_private__ = set(values), None, None
    return m


def model(cls, **fields):
    return cs.model_schema(cls, cs.model_fields_schema({k: f(x) for k, x in fields.items()}))


ser('nullable', cs.nullable_schema(i), [None, 1, 'x'])
ser('default', cs.with_default_schema(i, default=5), [5, 1, 'x'])
ser('union of int and str', cs.union_schema([i, s]), [1, 'x', True, 1.5, None, b'x'])
ser('union of marked types', cs.union_schema([cs.int_schema(serialization=plain(lambda v: f'int {v}')), cs.str_schema(serialization=plain(lambda v: f'str {v}'))]), [1, 'x', None])
ser('union of lists', cs.union_schema([cs.list_schema(i), cs.list_schema(s)]), [[1], ['x'], [1, 'x'], [None]])
ser('union of models', cs.union_schema([model(A, a=i), model(B, b=s)]), [new(A, a=1), new(B, b='x'), new(C, a=2), new(A, a='wrong'), {'a': 1}])
ser('union of models in a list', cs.list_schema(cs.union_schema([model(A, a=i), model(B, b=s)])), [[new(A, a=1), new(B, b='x'), 5]])
ser('union with keys', cs.dict_schema(cs.union_schema([i, s]), cs.union_schema([b, i])), [{1: True, 'x': 5}, {None: 1}])
ser('union of float and int', cs.union_schema([cs.float_schema(), i]), [1, 1.5, True])
ser('one choice', cs.union_schema([i]), [1, 'x'])

choices = {'a': model(A, kind=cs.literal_schema(['a']), x=i), 'b': model(B, kind=cs.literal_schema(['b']), x=s)}
tagged = cs.tagged_union_schema(choices, 'kind')
ser('tagged union', tagged, [new(A, kind='a', x=1), new(B, kind='b', x='q'), new(A, kind='zz', x=1), new(A, x=1), {'kind': 'a', 'x': 1}, 5])
td = cs.typed_dict_field
dicts = cs.tagged_union_schema({'a': cs.typed_dict_schema({'kind': td(s), 'x': td(i)}), 'b': cs.typed_dict_schema({'kind': td(s), 'y': td(i)})}, 'kind')
ser('tagged union of dicts', dicts, [{'kind': 'a', 'x': 1}, {'kind': 'b', 'y': 1}, {'kind': 'a', 'y': 1}, {'kind': 'z'}, {}])
ser('tagged union with a function', cs.tagged_union_schema({'int': cs.int_schema(serialization=plain(lambda v: 'I')), 'str': cs.str_schema(serialization=plain(lambda v: 'S'))}, lambda v: type(v).__name__), [1, 'x', 1.5])

ser('json', cs.json_schema(cs.list_schema(i)), [[1, 2], ['x'], 5])
z = SchemaSerializer(cs.json_schema(cs.list_schema(i)))
say('  round_trip', z.to_python, [1, 2], round_trip=True)
say('  round_trip, json', z.to_python, [1, 2], round_trip=True, mode='json')
say('  round_trip, text', z.to_json, [1, 2], round_trip=True)
ser('json without a schema', cs.json_schema(), [[1, b'x']])
ser('json as a key', cs.dict_schema(cs.json_schema(i), i), [{1: 2}])
ser('json-or-python', cs.json_or_python_schema(cs.int_schema(serialization=plain(lambda v: 'json')), cs.int_schema(serialization=plain(lambda v: 'python'))), [1])
ser('lax-or-strict', cs.lax_or_strict_schema(cs.int_schema(serialization=plain(lambda v: 'lax')), cs.int_schema(serialization=plain(lambda v: 'strict'))), [1])
ser('chain', cs.chain_schema([s, i]), [1, 'x'])
ser('custom-error', cs.custom_error_schema(i, 'e', custom_error_message='m'), [1, 'x'])
ser('call', cs.call_schema(cs.arguments_schema([]), lambda: 1, return_schema=i), [1, 'x'])
ser('call without a return_schema', cs.call_schema(cs.arguments_schema([]), lambda: 1), [b'x'])
ser('arguments', cs.arguments_schema([]), [ArgsKwargs((1,)), 1])

title('definitions')
ref = cs.definition_reference_schema
tree = cs.definitions_schema(ref('A'), [cs.model_schema(A, cs.model_fields_schema({'n': f(s), 'sub': f(cs.nullable_schema(ref('A')))}), ref='A')])
leaf = new(A, n='leaf', sub=None)
ser('a recursive model', tree, [new(A, n='x', sub=new(A, n='y', sub=leaf)), new(A, n='x', sub=5)])
loop = new(A, n='loop')
loop.sub = loop
z = SchemaSerializer(tree)
say('  a cycle, python', z.to_python, loop)
say('  a cycle, json', z.to_python, loop, mode='json')
say('  a cycle, text', z.to_json, loop)
say('  exclude at depth', z.to_python, new(A, n='x', sub=leaf), exclude={'sub': {'n'}})
ser('a definition with serialization', cs.definitions_schema(cs.list_schema(ref('i')), [cs.int_schema(ref='i', serialization=plain(lambda v: v * 10))]), [[1, 2]])
ser('a reference with serialization', cs.definitions_schema(cs.list_schema({**ref('i'), 'serialization': plain(lambda v: v * 100)}), [cs.int_schema(ref='i')]), [[1]])

title('warnings')
z = SchemaSerializer(cs.model_schema(A, cs.model_fields_schema({'a': f(i), 'b': f(cs.list_schema(i)), 'c': f(cs.dict_schema(s, i))})))
m = new(A, a='x', b=[1, 'y'], c={'k': 'v', 5: 1})
for mode in True, False, 'none', 'warn', 'error', 'x', 1:
    say(f'  warnings={mode!r}', z.to_python, m, warnings=mode)
    say('    text', z.to_json, m, warnings=mode)
say('  long values', z.to_python, new(A, a='x' * 200, b=[object], c=[1] * 100))
say('  serialize_as_any', z.to_python, m, serialize_as_any=True)
say('  no warning for a right value', z.to_python, new(A, a=1, b=[1], c={'k': 1}))
say('  a missing attribute', z.to_python, new(A, a=1))


class E(Enum):
    a = 1


say('  enum', SchemaSerializer(cs.list_schema(cs.enum_schema(E, [E.a]))).to_python, [E.a, 1, 'x'])
say('  many', SchemaSerializer(cs.list_schema(i)).to_python, ['x'] * 5)

title('the classes')
for cls in SchemaValidator, SchemaSerializer:
    say(f'  {cls.__name__}()', cls)
    say(f'  {cls.__name__} with a config that is no dict', cls, i, 5)
    say(f'  {cls.__name__} with more', cls, i, None, True, 5)
v, z = SchemaValidator(i, {'title': 'T'}), SchemaSerializer(i)
import copy
import pickle

for x in v, z:
    for name, g in ('pickle', lambda x: pickle.loads(pickle.dumps(x))), ('copy', copy.copy), ('deepcopy', copy.deepcopy):
        say(f'  {type(x).__name__} {name}', lambda: type(g(x)).__name__)
print(pickle.loads(pickle.dumps(v)).title, v.__reduce__(), z.__reduce__())
say('  unknown keyword', v.validate_python, 1, nope=1)
say('  no input', v.validate_python)
say('  strict=5', v.validate_python, 1, strict=5)
say('  extra=x', v.validate_python, 1, extra='x')
say('  allow_partial=x', v.validate_python, 1, allow_partial='x')
say('  validate_json of 5', v.validate_json, 5)
say('  setting an attribute', setattr, v, 'title', 1)
