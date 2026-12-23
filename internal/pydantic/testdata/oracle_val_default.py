from oraclelib import *

i, s, d, f = cs.int_schema(), cs.str_schema(), cs.with_default_schema, cs.model_field


def raises():
    raise ValueError('from the factory')


count = []


def counted():
    count.append(1)
    return len(count)


one('default', d(i, default=5), [1, 'x', PydanticUndefined, None], ['1', '"x"'], ['1'])
one('PydanticUndefined, validate_default', d(i, default='5', validate_default=True), [PydanticUndefined, 'x'])
one('PydanticUndefined, a wrong default', d(i, default='x', validate_default=True), [PydanticUndefined])
one('validate_default in the config', d(i, default='5'), [PydanticUndefined], config={'validate_default': True})
one('validate_default=False wins', d(i, default='5', validate_default=False), [PydanticUndefined], config={'validate_default': True})
one('default_factory', d(i, default_factory=counted), [PydanticUndefined, PydanticUndefined, 7])
one('default_factory that raises', d(i, default_factory=raises), [PydanticUndefined])
one('default_factory in a model', cs.model_fields_schema({'a': f(d(i, default_factory=raises))}), [{}])
one('default_factory that takes data, at the top', d(i, default_factory=lambda data: data, default_factory_takes_data=True), [PydanticUndefined])
one('on_error=default', d(i, default=5, on_error='default'), ['x', 1, []], ['"x"'], ['x'])
one('on_error=default, validate_default', d(i, default='x', on_error='default', validate_default=True), ['y'])
one('on_error=default with a factory', d(i, default_factory=lambda: 'made', on_error='default'), ['y'])
one('on_error=omit at the top', d(i, on_error='omit'), ['x', 1])
one('on_error=omit in a list', cs.list_schema(d(i, on_error='omit')), [['x', 1, 'y', 2]], ['["x", 1]'])
one('on_error=omit in a dict', cs.dict_schema(d(i, on_error='omit'), d(i, on_error='omit')), [{'x': 1, 2: 'y', 3: 4}])
one('nested defaults', d(d(i, default=1), default='2', validate_default=True), [PydanticUndefined, 'x'])
one('strict', d(i, default='5', validate_default=True, strict=True), [PydanticUndefined, '1', 1])

title('is the default copied?')
for default in [], {}, set(), [[1]], (1, [2]), 'x':
    v = SchemaValidator(d(cs.any_schema(), default=default))
    a, b = v.get_default_value().value, v.get_default_value().value
    print(f'  {show(default)}: the same object {a is b}, equal {a == b}', a[0] is default[0] if isinstance(default, list) and default else '')
v = SchemaValidator(d(cs.list_schema(), default=[1], validate_default=True))
print(' ', v.get_default_value(), v.get_default_value().value is v.get_default_value().value)
title('Some')
x = v.get_default_value()
print(repr(x), x == v.get_default_value(), x.value)
match x:
    case Some(y):
        print('matched', y)
say('Some(5)', Some, 5)
print(SchemaValidator(d(i, default=1)).title)


class Bad:
    def __copy__(self):
        raise RuntimeError('from __copy__')

    def __deepcopy__(self, memo):
        raise RuntimeError('from __deepcopy__')

    def __repr__(self):
        return 'Bad()'


one('a default that cannot be copied', d(cs.any_schema(), default=Bad()), [PydanticUndefined])
one('a list with it', d(cs.any_schema(), default=[Bad()]), [PydanticUndefined])
schemas(
    'wrong schemas',
    {'type': 'default'},
    {'type': 'default', 'schema': i},
    {'type': 'default', 'schema': i, 'default': 1, 'default_factory': counted},
    {'type': 'default', 'schema': i, 'on_error': 'default'},
    {'type': 'default', 'schema': i, 'default': 1, 'validate_default': 'x'},
    {'type': 'default', 'schema': i, 'default_factory': 5},
)
