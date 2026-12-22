"""Validator functions in models, lists and unions: the data of ValidationInfo, assignments, and errors that are raised twice."""
from oraclelib import *

i = cs.int_schema()
f = cs.model_field


title('data is the dict of the model at work')
datas = []


def data(v, info):
    datas.append(info.data)
    info.data['z'] = v
    return v


v = SchemaValidator(cs.model_fields_schema({'x': f(i), 'y': f(cs.with_info_plain_validator_function(data)), 'w': f(cs.with_info_after_validator_function(data, i))}))
say('  python', v.validate_python, {'x': 1, 'y': 2, 'w': '3'})
print(datas, datas[0] is datas[1])

title('the info of a field')
infos = []


def see(v, info):
    infos.append(info)
    return v


SchemaValidator(cs.model_fields_schema({'x': f(i), 'y': f(cs.with_info_plain_validator_function(see))})).validate_python({'x': 1, 'y': 2}, context=[])
say('  repr', lambda: repr(infos[0]))

title('the handler of an assignment')
handlers = []


def wrap(v, handler):
    handlers.append(handler)
    return handler(v)


fields = SchemaValidator(cs.no_info_wrap_validator_function(wrap, cs.model_fields_schema({'x': f(i), 'y': f(i)})))
fields.validate_python({'x': 1, 'y': 2})
fields.validate_assignment({'x': 1}, 'x', '2')


def describe(cls, skip=()):
    print(cls, cls.__name__, cls.__qualname__, cls.__module__, cls.__basicsize__, cls.__doc__, [c.__name__ for c in cls.__mro__])
    for name, x in sorted(vars(cls).items()):
        if name not in skip:
            print('  ', name, type(x).__name__, getattr(x, '__text_signature__', None))
    say('   new', cls)
    try:
        type('Sub', (cls,), {})
    except TypeError as e:
        print('   subclass', e)


describe(type(handlers[1]))
h = handlers[1]
say('  assign to another model', h, {'x': 5, 'y': 6})
say('  assign, wrong model', h, 5)
say('  assign, in a location', h, 5, 'loc')

title('an error of a handler that goes on')


def catch(v, handler):
    try:
        return handler(v, 'first')
    except ValidationError as e:
        errors.append(e)
        raise


errors = []
v = SchemaValidator(cs.list_schema(cs.no_info_wrap_validator_function(catch, cs.no_info_wrap_validator_function(catch, i))))
say('  python', v.validate_python, ['x', 1, 'y'])
print([e.errors(include_url=False)[0]['loc'] for e in errors])


def once_more(v):
    raise errors[0]


say('  raised again', SchemaValidator(cs.list_schema(cs.no_info_plain_validator_function(once_more))).validate_python, [1, 2])
print([e.errors(include_url=False)[0]['loc'] for e in errors])

title('handlers in unions')
narrow = cs.no_info_wrap_validator_function(lambda v, h: h(v), i)
say('  exactness', SchemaValidator(cs.union_schema([cs.float_schema(), narrow])).validate_python, 1)
say('  exactness', SchemaValidator(cs.union_schema([narrow, cs.str_schema()])).validate_python, '1')
say('  exactness', SchemaValidator(cs.union_schema([cs.no_info_wrap_validator_function(lambda v, h: v, i), cs.str_schema()])).validate_python, '1')
m = [cs.model_fields_schema({k: f(cs.with_default_schema(i, default=0)) for k in names}) for names in ('a', 'ab', 'abc')]
say('  fields set', SchemaValidator(cs.union_schema([cs.no_info_wrap_validator_function(lambda v, h: h(v), x) for x in m])).validate_python, {'a': 1, 'b': 2, 'c': 3})
