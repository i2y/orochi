# The validator "union": which choice wins, the locations of the errors and what the state of an outer union keeps.
import itertools

from oraclelib import *

i, s, b, fl, n = cs.int_schema(), cs.str_schema(), cs.bool_schema(), cs.float_schema(), cs.none_schema()
f, u = cs.model_field, cs.union_schema
plain, after, wrap = cs.no_info_plain_validator_function, cs.no_info_after_validator_function, cs.no_info_wrap_validator_function


def tag(name, schema):
    return after(lambda v: (name, v), schema)


title('every order of three')
values = [1, 1.0, 1.5, '1', '1.5', 'true', True, None, b'1']
js = ['1', '1.0', '1.5', '"1"', 'true', 'null']
kinds = {'int': i, 'float': fl, 'str': s, 'bool': b}
for names in itertools.permutations(kinds, 3):
    v = SchemaValidator(u([tag(x, kinds[x]) for x in names]))
    print(' '.join(names))
    print('  python', [outcome(v.validate_python, x)[:60] for x in values])
    print('  strict', [outcome(v.validate_python, x, strict=True)[:60] for x in values])
    print('  json  ', [outcome(v.validate_json, x)[:60] for x in js])
    print('  string', [outcome(v.validate_strings, x)[:60] for x in ('1', '1.5', 'true', 'x')])

title('unions in unions')
one('the exactness of the inner one counts', u([tag('A', u([fl, b])), tag('B', u([s, i]))]), [1, 1.0, '1', 'true', True])
one('lists of unions', u([tag('A', cs.list_schema(u([fl, s]))), tag('B', cs.list_schema(u([i, s])))]), [[1], [1.0], [1, 'x'], [1.5, 1], []])
one('dicts', u([tag('A', cs.dict_schema(s, i)), tag('B', cs.dict_schema(s, fl)), tag('C', cs.dict_schema(i, i))]), [{'1': 1}, {'1': 1.5}, {1: 1}, {}, {'x': 'y'}])
one('nullable', u([tag('A', cs.nullable_schema(s)), tag('B', cs.nullable_schema(i))]), [None, 1, '1'])
one('any is the last resort', u([tag('any', cs.any_schema()), tag('int', i)]), [1, '1', 'x', None, 1.0])
one('custom errors inside', u([cs.custom_error_schema(i, 'e', custom_error_message='m'), u([b, n], custom_error_type='missing')]), ['x'])


def fields(**k):
    return cs.model_fields_schema({name: f(cs.with_default_schema(x, default=None)) for name, x in k.items()})


title('fields set')
one('models in fields', u([tag('A', fields(x=fields(a=i))), tag('B', fields(x=fields(a=i, b=i))), tag('C', fields(x=fields(a=i), y=i))]), [{}, {'x': {}}, {'x': {'a': 1}}, {'x': {'a': 1, 'b': 2}}, {'x': {'a': 1}, 'y': 1}, {'x': {'a': '1', 'b': '2'}, 'y': 1}])
one('a union in a field', u([tag('A', fields(x=u([fields(a=i), fields(b=i, c=i)]))), tag('B', fields(x=fields(a=i)))]), [{'x': {'a': 1}}, {'x': {'b': 1, 'c': 2}}, {'x': {'a': 1, 'b': 1, 'c': 2}}])
one('fields against none', u([tag('dict', cs.dict_schema(s, cs.any_schema())), tag('model', fields(a=i))]), [{'a': 1}, {'a': '1'}, {}])
one('more fields but less exact', u([tag('A', fields(a=i)), tag('B', fields(a=i, b=i))]), [{'a': 1, 'b': '2'}, {'a': '1'}])
one('the outer count', u([tag('A', cs.tuple_positional_schema([fields(a=i), fields(a=i, b=i)])), tag('B', cs.tuple_positional_schema([fields(a=i, b=i), fields(a=i, b=i)]))]), [({'a': 1}, {'a': 1}), ({'a': 1, 'b': 2}, {'b': 2})])

title('what stays in the state')
los = cs.lax_or_strict_schema(tag('lax', i), tag('strict', cs.int_schema(strict=True)))


def leave(v):
    if v == 'leave':
        raise PydanticUseDefault
    raise ValueError('no')


left = u([plain(leave), i])
one('a default after a union, then lax-or-strict', cs.tuple_positional_schema([cs.with_default_schema(left, default=0), los]), [('leave', '1'), (5, '1'), ('leave', 1), (5, 1)])
one('the same with validate_default', cs.tuple_positional_schema([cs.with_default_schema(left, default='7', validate_default=True), los]), [(5, '1')])
one('omit, then lax-or-strict', cs.list_schema(u([cs.with_default_schema(i, on_error='omit'), los])), [['x', '1', 1, 'y']])
one('a function that calls the union again', u([wrap(lambda v, h: h(h(v)), u([i, fl])), s]), ['1', 1, 1.0, 'x'])

title('locations')
labels = [(i, 'a.b'), (s, 5), (cs.list_schema(i), ''), (cs.list_schema(b), None)]
one('labels that are not str', u(labels), [[1, 'x'], {}, 1.5])
print(SchemaValidator(u(labels)).title)
one('the same name twice', u([cs.int_schema(gt=5), cs.int_schema(lt=3)]), [4, 'x', 1])
one('deep', cs.dict_schema(s, cs.list_schema(u([cs.list_schema(i), cs.dict_schema(i, b)]))), [{'k': [[1, 'x'], {'y': 5}, 3]}])
one('more than four choices', u([i, b, fl, n, cs.date_schema(), cs.list_schema(i)]), [{}, [1, 'x']])
one('left_to_right with more than four', u([i, b, fl, n, cs.date_schema(), cs.list_schema(i)], mode='left_to_right'), [{}, [1, 'x'], None])
ref = cs.definition_reference_schema
tree = cs.definitions_schema(ref('t'), [u([i, cs.list_schema(ref('t'))], ref='t')])
check('a recursive union', tree, [1, [1, [2, ['3']]], ['x'], [[1, 'x'], 'y']], ['[1, [2]]', '["x"]'], ['1'])
print(SchemaValidator(tree).title)
loop = [1]
loop.append(loop)
try:
    SchemaValidator(tree).validate_python(loop)
except ValidationError as e:
    print(e.errors(include_url=False, include_input=False))

title('one choice')
for collapse in True, False, 1, None, 'x':
    v = SchemaValidator({'type': 'union', 'choices': [i], 'auto_collapse': collapse, 'custom_error_type': 'e', 'custom_error_message': 'm'})
    print(' ', collapse, v.title, outcome(v.validate_python, 'x'))
v = SchemaValidator({'type': 'union', 'choices': [(i, 'label')]})
print(' ', v.title, outcome(v.validate_python, 'x'))


class T(tuple):
    pass


schemas(
    'wrong schemas',
    {'type': 'union', 'choices': (i, s)},
    {'type': 'union', 'choices': [(i,), s]},
    {'type': 'union', 'choices': [(), s]},
    {'type': 'union', 'choices': [T((i, 'x')), s]},
    {'type': 'union', 'choices': [(i, 'x', 'more'), s]},
    {'type': 'union', 'choices': [i, s], 'mode': 1},
    {'type': 'union', 'choices': [], 'mode': 'x'},
    {'type': 'union', 'choices': [i, s], 'custom_error_type': 1},
    classes=[SchemaValidator],
)
