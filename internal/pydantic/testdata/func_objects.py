"""The objects that validator functions get: ValidationInfo and the handler of a wrap function."""
from oraclelib import *

i = cs.bool_schema()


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


title('ValidationInfo')
infos = []


def see(v, info):
    infos.append(info)
    return v


class Bad:
    def __repr__(self):
        raise ValueError('no repr')


v = SchemaValidator(cs.with_info_plain_validator_function(see), {'title': 'T'})
context = {'a': 1}
v.validate_python(1, context=context)
v.validate_python(1)
v.validate_python(1, context=Bad())
v.validate_python(1, context=None)
v.validate_json('1', context=5)
v.validate_strings('1', context='\ud800')
SchemaValidator(cs.with_info_plain_validator_function(see), {'title': Bad()}).validate_python(1)
SchemaValidator({'type': 'function-plain', 'function': {'type': 'with-info', 'function': see, 'field_name': 'a\ud800b'}}).validate_python(1)
for info in infos:
    say('  repr', lambda: ascii(repr(info)))
    for name in 'context', 'data', 'field_name', 'mode':
        x = getattr(info, name)
        print('   ', name, type(x).__name__, ascii(x) if type(x) is not Bad else 'Bad')
print(infos[0].context is context, infos[0].config, infos[0] == infos[0], infos[0] == infos[1], hash(infos[0]) == hash(infos[0]))
describe(type(infos[0]), ('__repr__',))
for name in 'mode', 'data', 'other':
    for change in lambda: setattr(infos[0], name, 1), lambda: delattr(infos[0], name):
        say(f'  {name}', change)

title('handlers')
handlers = []


def wrap(v, handler):
    handlers.append(handler)
    return handler(v)


v = SchemaValidator(cs.no_info_wrap_validator_function(wrap, i))
v.validate_python(1)
for h in handlers:
    describe(type(h))
    say('  no arguments', h)
    say('  three', h, 1, 2, 3)
    say('  unknown keyword', h, 1, x=1)
    say('  twice', h, 1, input_value=2)
    say('  only the location', h, outer_location='a')
    say('  keywords', h, input_value=5, outer_location='a')
    print(h == h, repr(h) == str(h))
for location in 'a', 'a.b', 1, -1, True, 1.5, None, ('a', 1), 2**63 - 1, 2**63, -2**63, '\ud800', Bad(), []:
    try:
        handlers[0]('x', location)
    except ValidationError as e:
        print(e.title, ascii(e.errors(include_url=False)[0]['loc']), e.error_count())

title('a handler within its own call')


def again(v):
    out = []
    for g in lambda: handlers[-1](v), lambda: repr(handlers[-1]), lambda: str(handlers[-1]):
        try:
            g()
            out.append('fine')
        except RuntimeError as e:
            out.append(str(e))
    return out


v = SchemaValidator(cs.no_info_wrap_validator_function(wrap, cs.no_info_plain_validator_function(again)))
say('  python', v.validate_python, 1)
say('  after it', lambda: handlers[-1](2))

title('titles and options of the config')


def raises(v, handler):
    return handler('secret')


def cause(v):
    raise ValueError('the cause')


for config in {}, {'hide_input_in_errors': True}, {'hide_input_in_errors': False, 'validation_error_cause': True}, {'title': 'T', 'validation_error_cause': True}:
    v = SchemaValidator(cs.no_info_wrap_validator_function(raises, cs.no_info_before_validator_function(cause, i)), config)
    try:
        v.validate_python(1)
    except ValidationError as e:
        print(e.title, str(e).replace('\n', ' | ').partition(' For further')[0], repr(e.__cause__))

title('text of exceptions')


class NoText(ValueError):
    def __str__(self):
        raise KeyError('no text')


class NotText(AssertionError):
    def __str__(self):
        return 5


class Surrogate(ValueError):
    def __str__(self):
        return '\ud800'


class Custom(PydanticCustomError):
    pass


for exc in NoText(), NotText(), Surrogate(), Custom('t', 'm {a}', {'a': 'b'}), KeyboardInterrupt('k'), ExceptionGroup('g', [ValueError(1)]):
    def raiser(v):
        raise exc
    v = SchemaValidator(cs.no_info_plain_validator_function(raiser))
    try:
        v.validate_python(1)
    except ValidationError as e:
        e = e.errors(include_url=False)[0]
        say(f'  {type(exc).__name__}', lambda: ascii([e['type'], e['msg'], e['loc']]))
    except BaseException as e:
        # The text about a __str__ that returns no str is another one in Python 3.15.
        print(f'  {type(exc).__name__} -> {type(e).__name__}: {ascii(str(e)) if type(exc) is not NotText else "..."}')

title('all four functions')


def call(v, *more):
    """What a function of any kind returns: its input, and the types of the rest."""
    return [v, [type(x).__name__ for x in more]]


for kind in 'before', 'after', 'wrap', 'plain':
    for info in 'no_info', 'with_info':
        inner = () if kind == 'plain' else (i,) if kind != 'before' else (cs.any_schema(),)
        one(f'{kind} {info}', getattr(cs, f'{info}_{kind}_validator_function')(call, *inner), [True, 'x', None], ['true', '[1]'], ['true'])

title('wrong schemas')
for kind in 'before', 'after', 'wrap', 'plain':
    say(f'  {kind} without all', SchemaValidator, {'type': f'function-{kind}'})
    say(f'  {kind} with a wrong schema', lambda: type(SchemaValidator({'type': f'function-{kind}', 'function': {'type': 'no-info', 'function': len}, 'schema': {'type': 'x'}})).__name__)
    for function in 5, {}, {'type': 'no-info'}, {'type': 5, 'function': len}, {'type': 'no-info', 'function': 5}, {'type': 'no-info', 'function': len, 'field_name': 5}, {'type': 'with-info', 'function': len, 'field_name': 5}, {'type': 'with-info', 'function': len, 'field_name': None}:
        say(f'  {kind} {ascii(function)}', lambda: type(SchemaValidator({'type': f'function-{kind}', 'schema': i, 'function': function})).__name__)
