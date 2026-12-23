from oraclelib import *

i, s = cs.int_schema(), cs.str_schema()
f = cs.model_field


class Info:
    def __init__(self, info):
        self.info = info

    def __repr__(self):
        x = self.info
        return f'info(mode={x.mode!r}, context={x.context!r}, config={x.config!r}, data={x.data if x.field_name else "-"}, field_name={x.field_name!r})'


def plain(v):
    return ['plain', v]


def with_info(v, info):
    return ['with info', v, Info(info)]


def wrap(v, handler):
    try:
        return ['wrap', handler(v)]
    except ValidationError as e:
        return ['caught', e.title, e.errors(include_url=False)]


def wrap_info(v, handler, info):
    return ['wrap info', handler(v), Info(info)]


def bad(v, *more):
    raise {
        'value': ValueError('a value error'),
        'empty': ValueError(),
        'two': ValueError('a', 1),
        'assert': AssertionError('an assertion'),
        'assert empty': AssertionError(),
        'type': TypeError('a type error'),
        'key': KeyError('a key'),
        'attribute': AttributeError('an attribute'),
        'custom': PydanticCustomError('my_type', 'my {what} message {n}', {'what': 'own', 'n': 5}),
        'custom no context': PydanticCustomError('my_type', 'my {what} message'),
        'known': PydanticKnownError('greater_than', {'gt': 42}),
        'known no context': PydanticKnownError('int_type'),
        'omit': PydanticOmit(),
        'default': PydanticUseDefault(),
        'unicode': UnicodeDecodeError('utf-8', b'x', 0, 1, 'reason'),
        'stop': StopIteration(5),
        'recursion': RecursionError('deep'),
        'exit': RuntimeError('a runtime error'),
        'validation': made_error,
    }[v]


try:
    SchemaValidator(cs.list_schema(i)).validate_python(['x', 1, 'y'])
except ValidationError as e:
    made_error = e
raises = ['value', 'empty', 'two', 'assert', 'assert empty', 'type', 'key', 'attribute', 'custom', 'custom no context', 'known', 'known no context', 'omit', 'default', 'unicode', 'stop', 'recursion', 'exit', 'validation']

one('before', cs.no_info_before_validator_function(plain, cs.any_schema()), [1], ['1'], ['1'])
one('before, then int', cs.no_info_before_validator_function(lambda v: v * 2, i), [1, '1', 'x', [1]], ['1', '"x"'], ['1'])
one('after', cs.no_info_after_validator_function(plain, i), [1, '1', 'x'], ['"1"'], ['1'])
one('plain', cs.no_info_plain_validator_function(plain), [1, 'x'], ['[1, {"a": null}]'], ['1', {'a': '1'}])
one('wrap', cs.no_info_wrap_validator_function(wrap, i), [1, '1', 'x'], ['"1"', '"x"'], ['1', 'x'])
config = {'title': 'T', 'strict': False}
kw = dict(config=config, context={'c': 1})
one('before with info', cs.with_info_before_validator_function(with_info, cs.any_schema()), [1], ['1'], ['1'], **kw)
one('after with info', cs.with_info_after_validator_function(with_info, i), [1], ['1'], ['1'], **kw)
one('plain with info', cs.with_info_plain_validator_function(with_info), [1], ['1'], ['1'], **kw)
one('wrap with info', cs.with_info_wrap_validator_function(wrap_info, i), [1, 'x'], ['1'], ['1'], **kw)
one('info without config and context', cs.with_info_plain_validator_function(with_info), [1])
one('field_name (deprecated)', {'type': 'function-plain', 'function': {'type': 'with-info', 'function': with_info, 'field_name': 'old'}}, [1])
say('field_name warns', lambda: cs.with_info_plain_validator_function(with_info, field_name='old')['function']['field_name'])

title('info in the fields of a model')
fields = cs.model_fields_schema({k: f(x) for k, x in {
    'a': cs.with_info_before_validator_function(with_info, cs.any_schema()),
    'b': cs.with_info_after_validator_function(with_info, i),
    'c': cs.with_info_plain_validator_function(with_info),
    'd': cs.with_info_wrap_validator_function(wrap_info, i),
    'e': cs.list_schema(cs.with_info_plain_validator_function(with_info)),
}.items()})
v = SchemaValidator(fields, config)
say('  python', v.validate_python, {'a': 1, 'b': 2, 'c': 3, 'd': 4, 'e': [5]})
say('  json', v.validate_json, '{"a": 1, "b": 2, "c": 3, "d": 4, "e": [5]}')
for name, value in ('b', 7), ('d', 8), ('e', [9]):
    say(f'  assign {name}', v.validate_assignment, {'a': 1, 'b': 2, 'c': 3, 'd': 4, 'e': []}, name, value, context='ctx')
title('info in the keys and values of a dict')
v = SchemaValidator(cs.dict_schema(cs.with_info_plain_validator_function(lambda v, info: f'{v} {info.field_name}'), cs.with_info_plain_validator_function(with_info)))
say('  python', v.validate_python, {'a': 1})

for kind, schema in ('before', cs.no_info_before_validator_function(bad, i)), ('after', cs.no_info_after_validator_function(bad, s)), ('plain', cs.no_info_plain_validator_function(bad)), ('wrap', cs.no_info_wrap_validator_function(bad, i)):
    one(f'{kind} that raises', schema, raises)
one('raised within a list', cs.list_schema(cs.no_info_plain_validator_function(bad)), [['value', 'custom', 'known', 'omit', 'validation']])
one('default from the function', cs.with_default_schema(cs.no_info_plain_validator_function(bad), default=5), ['default', 'value'])
one('omit and default in a model', cs.model_fields_schema({'a': f(cs.with_default_schema(cs.no_info_plain_validator_function(bad), default=5)), 'b': f(cs.no_info_plain_validator_function(bad))}), [{'a': 'default', 'b': 'omit'}, {'a': 'omit', 'b': 'default'}])


def handler_uses(v, handler):
    out = [text(repr(handler)).partition('(')[0], str(handler).partition('(')[0]]
    out.append(outcome(handler, v))
    out.append(outcome(handler, 'x', 'loc'))
    out.append(outcome(handler, 'x', 5))
    out.append(outcome(handler, 'x', None))
    out.append(outcome(handler, 'x', 1.5))
    out.append(outcome(handler))
    try:
        handler('x', 'outer')
    except ValidationError as e:
        raise e
    return out


def handler_result(v, handler):
    out = []
    for args in (v,), ('x', 'loc'), ('x', 5), ('x', None), ('x', 1.5), ():
        out.append(outcome(handler, *args))
    return out


one('the handler', cs.no_info_wrap_validator_function(handler_result, i), ['7'])
one('a location of the handler', cs.list_schema(cs.no_info_wrap_validator_function(handler_uses, i)), [['7']])
kept = []


def keep(v, handler):
    kept.append(handler)
    return handler(v)


one('a handler that is kept', cs.no_info_wrap_validator_function(keep, i), [1])
say('  used later', kept[0], '5')
say('  used later, wrong', kept[0], 'x')
one('wrap in wrap', cs.no_info_wrap_validator_function(wrap, cs.no_info_wrap_validator_function(wrap, i)), ['1', 'x'])
one('strict through functions', cs.no_info_wrap_validator_function(lambda v, h: h(v), cs.no_info_before_validator_function(lambda v: v, i)), ['1', 1], strict=True)
one('not callable with one argument', cs.no_info_plain_validator_function(lambda: 1), [1])
one('not a function', cs.no_info_plain_validator_function(5), [1])
one('a class as function', cs.no_info_plain_validator_function(int), ['5', 'x', None])

title('validate_assignment')
v = SchemaValidator(cs.no_info_before_validator_function(plain, cs.model_fields_schema({'a': f(i)})))
say('  before', v.validate_assignment, {'a': 1}, 'a', 2)
v = SchemaValidator(cs.no_info_after_validator_function(plain, cs.model_fields_schema({'a': f(i)})))
say('  after', v.validate_assignment, {'a': 1}, 'a', 2)
v = SchemaValidator(cs.no_info_wrap_validator_function(wrap, cs.model_fields_schema({'a': f(i)})))
say('  wrap', v.validate_assignment, {'a': 1}, 'a', 2)
say('  wrap, wrong', v.validate_assignment, {'a': 1}, 'a', 'x')
v = SchemaValidator(cs.no_info_plain_validator_function(plain))
say('  plain', v.validate_assignment, {'a': 1}, 'a', 2)
for schema in cs.no_info_before_validator_function(plain, i), cs.no_info_after_validator_function(plain, i), cs.no_info_plain_validator_function(plain), cs.no_info_wrap_validator_function(wrap, i):
    print(SchemaValidator(schema).title)
schemas(
    'wrong schemas',
    {'type': 'function-plain'},
    {'type': 'function-plain', 'function': 1},
    {'type': 'function-plain', 'function': {'type': 'no-info'}},
    {'type': 'function-before', 'function': {'type': 'no-info', 'function': plain}},
    {'type': 'function-wrap', 'function': {'type': 'no-info', 'function': plain}, 'schema': {'type': 'x'}},
    {'type': 'function-after', 'schema': i},
)
