# Every error type: name, templates, messages, context; and what
# PydanticKnownError makes of the contexts that Python gives it.
from decimal import Decimal

from pydantic_core import PydanticKnownError, ValidationError
from pydantic_core._pydantic_core import list_all_errors


def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, '!!', type(e).__name__, e)
    else:
        print(label, '->', r)


errors = list_all_errors()
print(len(errors), type(errors).__name__)
for e in errors:
    print(e)

# The example contexts are contexts that the constructor takes.
for e in errors:
    k = PydanticKnownError(e['type'], e['example_context'])
    assert k.type == e['type']
    assert k.message_template == e['message_template_python'], e
    if k.message() != e['example_message_python'] or k.context != e['example_context']:
        print('differs', e['type'], k.message(), k.context)

print('--- without a context')
for e in errors:
    show(e['type'], lambda: repr(PydanticKnownError(e['type'])))
print('--- an empty context')
for e in errors:
    show(e['type'], lambda: repr(PydanticKnownError(e['type'], {})))


class Index:
    def __init__(self, v):
        self.v = v

    def __index__(self):
        return self.v

    def __repr__(self):
        return f'Index({self.v})'


class Float:
    def __float__(self):
        return 2.5

    def __repr__(self):
        return 'Float()'


class Bad:
    def __index__(self):
        raise ZeroDivisionError('index')

    def __float__(self):
        raise ZeroDivisionError('float')

    def __str__(self):
        return 'Bad!'

    def __repr__(self):
        return 'Bad()'


class Str(str):
    def __str__(self):
        return 'other'


class Int(int):
    def __str__(self):
        return 'other int'

    __repr__ = __str__


values = [
    None, True, 0, 1, 2, -1, 2**31 - 1, 2**31, -(2**31) - 1, 2**63 - 1, 2**63, 2**64 - 1, 2**64, -(2**63), -(2**63) - 1,
    10**30, 10**400, 0.0, -0.0, 1.0, 1.5, 0.1, 1e16, 1e22, 1e300, 1e-7, 5e-324, float('inf'), float('-inf'), float('nan'),
    '', 'x', '1', 'a{ge}b', b'x', Decimal('1.50'), 1j, [], Index(7), Index(2**63), Float(), Bad(), Str('abc'), Int(5),
    '\ud800', 'é€😀',
]


def r(v):
    s = ascii(v)
    return s if len(s) < 60 else s[:20] + '...' + s[-20:]


def known(typ, ctx):
    try:
        k = PydanticKnownError(typ, ctx)
    except BaseException as e:
        return f'!! {type(e).__name__}: {ascii(str(e))}'
    m = ascii(k.message())
    if len(m) > 150:
        m = m[:60] + '...' + m[-60:] + f' ({len(m)})'
    c = k.context
    return f'{m} same={ {n: c[n] is ctx[n] for n in ctx} }'


def table(typ, base, name):
    # The values with the same error in one line.
    refused = {}
    for v in values:
        k = known(typ, {**base, name: v})
        if k.startswith('!!'):
            refused.setdefault(k, []).append(r(v))
        else:
            print(typ, r(v), k)
    for k, v in refused.items():
        print(typ, k, *v)


print('--- one value')
table('greater_than_equal', {}, 'ge')
table('string_too_short', {}, 'min_length')
table('decimal_max_digits', {}, 'max_digits')
table('no_such_attribute', {}, 'attribute')
table('mapping_type', {}, 'error')
table('value_error', {}, 'error')
table('assertion_error', {}, 'error')

print('--- several values')
table('too_long', {'field_type': 'List', 'max_length': 1}, 'actual_length')
table('timezone_offset', {'tz_expected': 3600}, 'tz_actual')
for ctx in [
    {'field_type': 'List', 'max_length': 1},
    {'field_type': 'List', 'actual_length': 1},
    {'field_type': 'List', 'max_length': 0, 'actual_length': 1},
    {'field_type': '{max_length}{actual_length}{expected_plural}', 'max_length': 3, 'actual_length': 4},
    {'field_type': '{field_type}', 'max_length': 2, 'actual_length': None},
    {'max_length': 2, 'actual_length': None, 'extra': 1, 'field_type': 'T'},
]:
    print('too_long', ctx, known('too_long', ctx))
print(known('union_tag_invalid', {'discriminator': '{tag}', 'tag': '{expected_tags}', 'expected_tags': '{discriminator}'}))
print(known('bytes_invalid_encoding', {'encoding': 'utf8 {encoding_error}', 'encoding_error': 'bad {encoding}'}))
print(known('uuid_version', {'expected_version': 7}))

print('--- additional items stay in the context, in order')
k = PydanticKnownError('greater_than', {'z': 1, 'gt': 3, 'a': [2]})
print(k.context, k)
ctx = {'z': 1, 'gt': 3}
k = PydanticKnownError('greater_than', ctx)
ctx['gt'] = 'changed'
ctx['n'] = None
print(k.context, k, repr(k))
k = PydanticKnownError('missing', {})
print(k.context, repr(k))
print(PydanticKnownError('missing', {'a': 1}).context)
print(PydanticKnownError('missing', None).context)

print('--- names')
for name in ['', 'Missing', 'missing ', 'custom_error', 'foobar', 'dict_type', "a'b", '\ud800', 'time_delta_type', 'timedelta_type']:
    show(ascii(name), lambda: PydanticKnownError(name, {'expected': 1}).type)

print('--- as line errors, for each input type')
for e in errors:
    for input_type in 'python', 'json', 'string':
        try:
            v = ValidationError.from_exception_data(
                'T', [{'type': e['type'], 'loc': ('a',), 'input': 1, 'ctx': e['example_context'] or {}}], input_type
            )
        except BaseException as x:
            print(e['type'], input_type, type(x).__name__, x)
        else:
            msg = v.errors(include_url=False)[0]['msg']
            if input_type == 'python' or msg != last:
                print(e['type'], input_type, msg)
            last = msg
