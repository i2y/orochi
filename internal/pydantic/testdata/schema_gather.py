# gather_schemas_for_cleaning: which references can be inlined, in every type of
# schema, with schemas that several others share, cycles and wrong schemas.
from pydantic_core import _pydantic_core as m, core_schema as cs

gather = m._schema_gather.gather_schemas_for_cleaning
Missing = m._schema_gather.MissingDefinitionError
ref = cs.definition_reference_schema


def say(name, *args, **kwargs):
    try:
        references, deferred = gather(*args, **kwargs)
        r = f"{ {k: v if v is None else v['schema_ref'] for k, v in references.items()} } {[s['type'] for s in deferred]}"
    except BaseException as e:
        r = f'{type(e).__name__}: {e}'
    print(f'{name}: {r}')


names = 'abcdefgh'
defs = {n: cs.int_schema(ref=n) for n in names}
a, b, c, d = (ref(n) for n in 'abcd')
param = {'name': 'p', 'schema': a}
SCHEMAS = {
    'any': {'type': 'any'},
    'unknown type': {'type': 'whatever', 'schema': a},
    'definitions': {'type': 'definitions', 'schema': a, 'definitions': [b, c]},
    'list': {'type': 'list', 'items_schema': a},
    'list without items': {'type': 'list'},
    'deque': {'type': 'deque', 'items_schema': a},
    'set': {'type': 'set', 'items_schema': a},
    'frozenset': {'type': 'frozenset', 'items_schema': a},
    'generator': {'type': 'generator', 'items_schema': a},
    'tuple': {'type': 'tuple', 'items_schema': (a, b)},
    'tuple of an iterator': {'type': 'tuple', 'items_schema': iter([a, b])},
    'tuple of an int': {'type': 'tuple', 'items_schema': 5},
    'dict': {'type': 'dict', 'keys_schema': a, 'values_schema': b},
    'frozendict': {'type': 'frozendict', 'keys_schema': a, 'values_schema': b},
    'ordered-dict': {'type': 'ordered-dict', 'values_schema': b},
    'counter': {'type': 'counter', 'keys_schema': a},
    'union': {'type': 'union', 'choices': [a, (b, 'label'), c]},
    'union, empty tuple': {'type': 'union', 'choices': [()]},
    'union without choices': {'type': 'union'},
    'tagged-union': {'type': 'tagged-union', 'choices': {'x': a, 'y': b}},
    'tagged-union, a list': {'type': 'tagged-union', 'choices': [a]},
    'chain': {'type': 'chain', 'steps': [a, b, a]},
    'lax-or-strict': {'type': 'lax-or-strict', 'lax_schema': a, 'strict_schema': b},
    'json-or-python': {'type': 'json-or-python', 'json_schema': a, 'python_schema': b},
    'model-fields': {'type': 'model-fields', 'extras_schema': a, 'computed_fields': [{'type': 'computed-field', 'return_schema': b}], 'fields': {'x': {'type': 'model-field', 'schema': c}}},
    'typed-dict': {'type': 'typed-dict', 'fields': {'x': {'type': 'typed-dict-field', 'schema': c}, 'y': {'type': 'typed-dict-field', 'schema': a}}},
    'typed-dict without fields': {'type': 'typed-dict'},
    'dataclass-args': {'type': 'dataclass-args', 'computed_fields': [{'type': 'computed-field', 'return_schema': b}], 'fields': [{'type': 'dataclass-field', 'schema': a}]},
    'dataclass': {'type': 'dataclass', 'schema': a},
    'named-tuple': {'type': 'named-tuple', 'fields': [{'type': 'named-tuple-field', 'schema': a}]},
    'model': {'type': 'model', 'schema': a},
    'nullable': {'type': 'nullable', 'schema': a},
    'default': {'type': 'default', 'schema': a},
    'arguments': {'type': 'arguments', 'arguments_schema': [param, param], 'var_args_schema': b, 'var_kwargs_schema': c},
    'arguments-v3': {'type': 'arguments-v3', 'arguments_schema': [param], 'var_args_schema': b},
    'arguments, wrong': {'type': 'arguments', 'arguments_schema': [5]},
    'arguments without a schema': {'type': 'arguments', 'arguments_schema': [{}]},
    'call': {'type': 'call', 'arguments_schema': a, 'return_schema': b},
    'computed-field': {'type': 'computed-field', 'return_schema': a},
    'function-before': {'type': 'function-before', 'schema': a, 'json_schema_input_schema': b, 'return_schema': c},
    'function-after': {'type': 'function-after', 'schema': a, 'json_schema_input_schema': b},
    'function-plain': {'type': 'function-plain', 'schema': a, 'json_schema_input_schema': b, 'return_schema': c},
    'function-wrap': {'type': 'function-wrap', 'schema': a, 'json_schema_input_schema': b, 'return_schema': c},
    'serialization': {'type': 'int', 'serialization': {'type': 'function-plain', 'return_schema': a}},
    'serialization of a reference': {**a, 'serialization': {'type': 'function-plain', 'return_schema': b}},
    'a missing definition': ref('zz'),
    'a definition that is None': ref('none'),
    'no schema_ref': {'type': 'definition-ref'},
    'a reference that has no hash': {'type': 'definition-ref', 'schema_ref': []},
    'a reference that is no str': {'type': 'definition-ref', 'schema_ref': 1},
    'no type': {},
    'type is no str': {'type': 1},
    'no dict': 5,
    'metadata': {'type': 'int', 'metadata': {'pydantic_internal_union_discriminator': 'k'}},
    'metadata None': {'type': 'int', 'metadata': None},
    'metadata, a list': {'type': 'int', 'metadata': ['pydantic_internal_union_discriminator']},
    'metadata, an int': {'type': 'int', 'metadata': 5},
    'metadata of a reference': ref('a', metadata={'pydantic_internal_union_discriminator': 'k'}),
}
for name, schema in SCHEMAS.items():
    say(name, schema, {**defs, 'none': None})

shared = {'type': 'list', 'items_schema': a}
say('the same object twice', {'type': 'tuple', 'items_schema': [shared, shared]}, defs)
say('equal objects', {'type': 'tuple', 'items_schema': [shared, dict(shared)]}, defs)
say('two references', {'type': 'tuple', 'items_schema': [a, ref('a')]}, defs)
twice = ref('a', metadata={'pydantic_internal_union_discriminator': 'k'})
say('the second one has metadata', {'type': 'tuple', 'items_schema': [a, twice]}, defs)
say('the first one has metadata', {'type': 'tuple', 'items_schema': [twice, a]}, defs)
say('the same one twice', {'type': 'tuple', 'items_schema': [twice, twice]}, defs)
cycle = {'x': {'type': 'model', 'schema': {'type': 'nullable', 'schema': ref('x')}}}
say('a definition that refers to itself', ref('x'), cycle)
loop = ref('x')
say('and is the same object', loop, {'x': {'type': 'nullable', 'schema': loop}})
say('two that refer to each other', ref('x'), {'x': {'type': 'list', 'items_schema': ref('y')}, 'y': {'type': 'list', 'items_schema': ref('x')}})
knot = {'type': 'list'}
knot['items_schema'] = knot
say('a schema that holds itself', knot, {})
s = a
for _ in range(100000):
    s = {'type': 'nullable', 'schema': s}
say('a deep schema', s, defs)
while 'schema' in s:
    s = s.pop('schema')
s = {'type': 'nullable', 'schema': a}
for i in range(200):
    s = {'type': 'tuple', 'items_schema': [s, s]}
say('shared 2**200 times', s, defs)
order = {'type': 'tuple', 'items_schema': [{'type': 'list', 'items_schema': b}, a, {'type': 'dict', 'keys_schema': d, 'values_schema': c}]}
say('the order', order, {**defs, 'b': {'type': 'list', 'items_schema': ref('h')}})
say('definitions that are no dict', a, [])
say('no definitions', a)
say('by name', schema=a, definitions=defs)


class Items(list):
    def __iter__(self):
        yield a
        raise RuntimeError('from the iterator')


say('an iterator that raises', {'type': 'chain', 'steps': Items()}, defs)


class Meta:
    def __contains__(self, key):
        raise RuntimeError(f'contains {key}')


say('metadata that raises', {'type': 'int', 'metadata': Meta()}, defs)


class Choices(dict):
    def values(self):
        return [a, b]


say('a subclass of dict', {'type': 'tagged-union', 'choices': Choices()}, defs)

print(Missing.__mro__, Missing.__module__, Missing.__qualname__, Missing.__doc__, Missing.__text_signature__)
e = Missing('x')
print(repr(e), str(e), e.args, e.schema_reference)
for f in lambda: Missing(), lambda: Missing(1, 2), lambda: Missing(schema_reference=1), lambda: setattr(e, 'schema_reference', 1), lambda: type('Sub', (Missing,), {}):
    try:
        print(f())
    except Exception as x:
        print(type(x).__name__, x)
try:
    gather(ref('gone'), {})
except LookupError as x:
    print(repr(x), x.args, x.schema_reference)
print(gather.__name__, gather.__module__, gather.__doc__, gather.__text_signature__)
print(Missing.__basicsize__)
