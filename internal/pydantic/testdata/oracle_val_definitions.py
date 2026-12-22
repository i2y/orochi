from oraclelib import *

i, s, f, ref = cs.int_schema(), cs.str_schema(), cs.model_field, cs.definition_reference_schema


class Branch(Model):
    pass


one('a definition', cs.definitions_schema(cs.list_schema(ref('n')), [cs.int_schema(ref='n')]), [[1, 'x']], ['[1, "x"]'])
one('two references', cs.definitions_schema(cs.tuple_positional_schema([ref('n'), ref('n')]), [cs.int_schema(ref='n', gt=3)]), [(1, 5)])
one('a ref that nobody uses', cs.int_schema(ref='n'), [1])
fields = cs.model_fields_schema({'name': f(s), 'sub': f(cs.with_default_schema(cs.nullable_schema(ref('Branch')), default=None))})
tree = cs.definitions_schema(ref('Branch'), [cs.model_schema(Branch, fields, ref='Branch')])
py = [{'name': 'a'}, {'name': 'a', 'sub': {'name': 'b', 'sub': None}}, {'name': 'a', 'sub': {'name': 1}}, {'name': 'a', 'sub': {'name': 'b', 'sub': {'sub': 5}}}]
check('a recursive model', tree, py, ['{"name": "a", "sub": {"name": "b"}}', '{"name": "a", "sub": {"sub": {}}}'], [{'name': 'a', 'sub': {'name': 'b'}}])
print(SchemaValidator(tree).title)
loop = {'name': 'root'}
loop['sub'] = loop
try:
    SchemaValidator(tree).validate_python(loop)
except ValidationError as e:
    print(e.errors(include_url=False, include_input=False))
shared = {'name': 'shared'}
one('an object that appears twice is no loop', cs.definitions_schema(cs.list_schema(ref('Branch')), [cs.model_schema(Branch, fields, ref='Branch')]), [[shared, shared]])

title('depth')
nested = SchemaValidator(cs.definitions_schema(ref('l'), [cs.list_schema(ref('l'), ref='l')]))
for depth in 10, 200, 253, 254, 255, 256, 257, 300:
    x = []
    for _ in range(depth):
        x = [x]
    for name, g in ('python', lambda: nested.validate_python(x)), ('json', lambda: nested.validate_json('[' * depth + ']' * depth)):
        try:
            g()
            print(' ', name, depth, 'valid')
        except ValidationError as e:
            for item in e.errors(include_url=False, include_input=False):
                print(' ', name, depth, item['type'], len(item['loc']), item['msg'], item.get('ctx'))

title('mutual recursion')
a = cs.typed_dict_schema({'b': cs.typed_dict_field(ref('b'), required=False)}, ref='a')
b = cs.typed_dict_schema({'a': cs.typed_dict_field(ref('a'), required=False), 'n': cs.typed_dict_field(i, required=False)}, ref='b')
one('two typed dicts', cs.definitions_schema(ref('a'), [a, b]), [{}, {'b': {'a': {'b': {'n': '5'}}}}, {'b': {'a': {'b': {'n': 'x'}}}}])
v = SchemaValidator(cs.definitions_schema(ref('a'), [a, b]))
print(v.title)
x = {'b': {}}
x['b']['a'] = x
try:
    v.validate_python(x)
except ValidationError as e:
    print(e.errors(include_url=False, include_input=False))


def again(v, handler):
    if v == 'call':
        return SchemaValidator(i).validate_python('3')
    return handler(v)


one('a validator within a function', cs.definitions_schema(ref('w'), [cs.no_info_wrap_validator_function(again, i, ref='w')]), ['call', '4'])
schemas(
    'wrong schemas',
    {'type': 'definitions'},
    {'type': 'definitions', 'schema': i},
    {'type': 'definitions', 'schema': i, 'definitions': [i]},
    {'type': 'definitions', 'schema': ref('x'), 'definitions': []},
    {'type': 'definitions', 'schema': i, 'definitions': [cs.int_schema(ref='a'), cs.str_schema(ref='a')]},
    {'type': 'definition-ref'},
    {'type': 'definition-ref', 'schema_ref': 'x'},
    {'type': 'definition-ref', 'schema_ref': 1},
    {'type': 'list', 'items_schema': ref('x')},
)
