import copy
import json
import pickle

from oraclelib import *

k = PydanticKnownError('greater_than', {'gt': 5})
c = PydanticCustomError('my_type', 'my {a} {b} {c} {missing}', {'a': 'x', 'b': 5, 'c': [1.5]})
for e in k, c, PydanticCustomError('t', 'no fields'), PydanticCustomError('t', '{x}', {'x': None}), PydanticOmit(), PydanticUseDefault(), PydanticSerializationError('msg'), PydanticSerializationUnexpectedValue('msg'), PydanticSerializationUnexpectedValue(), SchemaError('x'):
    title(type(e).__name__)
    print(str(e), '|', repr(e), '|', e.args, '|', type(e).__mro__[1].__name__)
    for name in 'type', 'message_template', 'context':
        if hasattr(e, name):
            print(' ', name, show(getattr(e, name)))
    if hasattr(e, 'message'):
        print('  message()', e.message())
    say('  copy', lambda: repr(copy.copy(e)))
    say('  pickle', lambda: repr(pickle.loads(pickle.dumps(e))))
say('custom: no template', PydanticCustomError, 'x')
say('custom: no type', PydanticCustomError)
say('custom: context 1', PydanticCustomError, 'x', 'y', 1)
say('custom: type 1', PydanticCustomError, 1, 'y')
say('custom: braces', lambda: PydanticCustomError('x', '{{a}} {a!r} {a} {a', {'a': 1}).message())
say('custom: keys that are no strings', lambda: PydanticCustomError('x', '{1}', {1: 2}).message())
say('omit with an argument', PydanticOmit, 1)
say('unexpected value with three', PydanticSerializationUnexpectedValue, 'a', 'b', 'c')
x = k.context
x['gt'] = 7
print(k.context, k.message())

title('ValidationError')
say('constructor', ValidationError)
say('constructor with a text', ValidationError, 'x')
e = ValidationError.from_exception_data('Title', [
    {'type': 'int_parsing', 'loc': ('a', 0, 'b.c'), 'input': 'x'},
    {'type': 'greater_than', 'loc': ('a',), 'input': 5, 'ctx': {'gt': 10}},
    {'type': PydanticCustomError('mine', 'own {n}', {'n': 1}), 'input': {'k': [1, 2]}},
    {'type': 'value_error', 'loc': (), 'input': None, 'ctx': {'error': ValueError('inner')}},
])
print(e)
print(repr(e))
print(e.title, e.error_count(), text(repr(e.args)), isinstance(e, ValueError))
for options in {}, {'include_url': False}, {'include_context': False}, {'include_input': False}, {'include_url': False, 'include_context': False, 'include_input': False}:
    say(f'errors({options})', e.errors, **options)
e = ValidationError.from_exception_data('Title', [{'type': 'less_than', 'loc': ('ä', 1), 'input': (1, b'x', 1.5, None), 'ctx': {'lt': 1.5}}, {'type': 'missing', 'loc': ['l'], 'input': 'é' * 60}])
for options in {}, {'indent': 2}, {'include_url': False, 'indent': 1}, {'include_context': False}, {'include_input': False}:
    say(f'json({options})', e.json, **options)
print(json.loads(e.json()) == [{**x, 'loc': list(x['loc']), 'input': [1, 'x', 1.5, None] if x['type'] == 'less_than' else x['input']} for x in e.errors()])
say('json of an unknown input', lambda: ValidationError.from_exception_data('T', [{'type': 'missing', 'input': object}]).json())
say('json of an unknown object', lambda: text(ValidationError.from_exception_data('T', [{'type': 'missing', 'input': object()}]).json()))
loop = []
loop.append(loop)
say('json of a cycle', lambda: ValidationError.from_exception_data('T', [{'type': 'missing', 'input': loop}]).json())
say('json of nan', lambda: ValidationError.from_exception_data('T', [{'type': 'missing', 'input': float('nan')}]).json())
for mode in 'python', 'json':
    print(ValidationError.from_exception_data('T', [{'type': 'list_type', 'input': 1}, {'type': 'none_required', 'input': 1}], mode).errors(include_url=False))
print(ValidationError.from_exception_data('T', [{'type': 'missing', 'input': 'secret'}], hide_input=True))
print(ValidationError.from_exception_data('T', []))
for wrong in [{}], [{'type': 'missing'}], [{'type': 'nope', 'input': 1}], [{'type': 'greater_than', 'input': 1}], [{'type': 1, 'input': 1}], [{'type': 'missing', 'input': 1, 'loc': 1}], [{'type': 'missing', 'input': 1, 'loc': (1.5,)}], [{'type': 'missing', 'input': 1, 'ctx': 1}], [1], 1:
    say(f'from_exception_data({wrong})', ValidationError.from_exception_data, 'T', wrong)
say('mode x', ValidationError.from_exception_data, 'T', [], 'x')
p = pickle.loads(pickle.dumps(e))
print(p.errors() == e.errors(), str(p) == str(e), type(p) is type(e))
say('setting an attribute', setattr, e, 'title', 'x')


def caught(f, *args, **kwargs):
    try:
        return f(*args, **kwargs)
    except Exception as e:
        return e


title('str() of inputs')


class Long:
    def __repr__(self):
        return 'L' * 100


class Bad:
    def __repr__(self):
        raise RuntimeError('from __repr__')


class BadStr:
    def __repr__(self):
        return 5


v = SchemaValidator(cs.dict_schema(cs.any_schema(), cs.int_schema()))
for x in 'x' * 49, 'x' * 50, 'x' * 51, 'ä' * 60, '😀' * 30, 'a\nb', b'\xff' * 40, Long(), Bad(), BadStr(), [1] * 40, {'a': 'b' * 60}, int, 10**60:
    say(type(x).__name__, lambda: '\n' + str(caught(v.validate_python, {'k': x})) if not isinstance(x, int) else '')


title('configuration of errors')
fail = cs.no_info_plain_validator_function(lambda v: 1 / 0 if v == 0 else (_ for _ in ()).throw(ValueError(f'no {v}')))
e = caught(SchemaValidator(cs.list_schema(fail), {'validation_error_cause': True}).validate_python, [1, 2])
print(e)
print(type(e.__cause__).__name__, e.__cause__, [(type(x).__name__, str(x), x.__notes__) for x in e.__cause__.exceptions])
e = caught(SchemaValidator(fail, {'validation_error_cause': True}).validate_python, 1)
print(type(e.__cause__).__name__, e.__cause__.exceptions[0].__notes__)
e = caught(SchemaValidator(cs.list_schema(fail)).validate_python, [1])
print(e.__cause__, type(e.errors()[0]['ctx']['error']).__name__, e.errors()[0]['ctx']['error'].__traceback__ is not None)
e = caught(SchemaValidator(cs.int_schema(), {'validation_error_cause': True}).validate_python, 'x')
print(e.__cause__)
for hide in True, False:
    v = SchemaValidator(cs.int_schema(gt=5), {'hide_input_in_errors': hide, 'title': 'T'})
    e = caught(v.validate_python, 1)
    print(e, repr(e), e.errors(include_url=False), e.json(), sep='\n')
say('omit at the top', SchemaValidator(cs.no_info_plain_validator_function(lambda v: (_ for _ in ()).throw(PydanticOmit()))).validate_python, 1)
v = SchemaValidator(cs.model_fields_schema({'a': cs.model_field(cs.int_schema())}))
print(str(caught(v.validate_python, {'a': 'x'})))
print(str(caught(v.validate_json, '{"a": "x"}')))
print(str(caught(v.validate_strings, {'a': 'x'})))
