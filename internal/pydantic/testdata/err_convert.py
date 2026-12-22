# The exceptions of the user's functions as errors of a validation: which ones
# are errors of the input, their locations, the cause.
from pydantic_core import (
    PydanticCustomError, PydanticKnownError, PydanticOmit, PydanticUndefined, PydanticUseDefault, SchemaError, ValidationError,
)

try:
    from _pydantic_err_testing import validate_list
except ImportError:
    from pydantic_core import SchemaValidator

    def validate_list(function, values, title, hide_input=False, cause=False):
        items = {'type': 'function-plain', 'function': {'type': 'no-info', 'function': function}}
        config = {'title': title, 'hide_input_in_errors': hide_input, 'validation_error_cause': cause}
        return SchemaValidator({'type': 'list', 'items_schema': items}, config).validate_python(values)


def show(label, function, *values, title='T', **kw):
    try:
        r = validate_list(function, list(values), title, **kw)
    except BaseException as e:
        print(label, '!!', type(e).__name__, ascii(str(e)))
        print('   ', e.args, repr(e.__cause__), repr(e.__context__), getattr(e, '__notes__', None))
        if isinstance(e, ValidationError):
            print('   ', e.title, e.errors(include_url=False))
        return e
    print(label, '->', r)


def raises(*excs):
    def function(v):
        if isinstance(v, BaseException):
            raise v
        if isinstance(v, type) and issubclass(v, BaseException):
            raise v
        return v

    return function


class BadStr(ValueError):
    def __str__(self):
        raise ZeroDivisionError('no text')


class MyAssertion(AssertionError):
    pass


f = raises()
show('fine', f, 1, 2)
show('ValueError', f, 1, ValueError('a', 1), ValueError(), ValueError('b'))
show('AssertionError', f, AssertionError('a'), AssertionError(), MyAssertion('x'))
show('UnicodeError', f, UnicodeDecodeError('utf-8', b'\xff', 0, 1, 'bad'))
show('TypeError', f, 1, TypeError('t'))
show('KeyError', f, ValueError('lost'), KeyError('k'))
show('no text', f, BadStr())
show('surrogate', f, ValueError('\ud800'))
show('custom', f, PydanticCustomError('my', 'text {a}', {'a': 1}), PydanticCustomError('my', 'text'))
show('known', f, PydanticKnownError('greater_than', {'gt': 5}), PydanticKnownError('missing'))
show('omit', f, 1, PydanticOmit(), PydanticOmit, 2)
show('use default', f, 1, PydanticUseDefault(), 2)
show('schema error', f, SchemaError('s'))
show('exit', f, SystemExit(3))
show('group', f, ExceptionGroup('g', [ValueError(1)]))
inner = ValidationError.from_exception_data('inner', [{'type': 'missing', 'loc': ('a', 2)}, {'type': 'value_error', 'ctx': {'error': ValueError('i')}}])
show('ValidationError', f, 1, inner, inner)
print(inner.errors(include_url=False))
show('empty ValidationError', f, 1, ValidationError('none', []))
show('hidden', f, ValueError('a'), hide_input=True)
show('title', f, ValueError('a'), title='A title')

print('--- the cause')
e = show('cause', f, 1, ValueError('a'), AssertionError('b'), PydanticKnownError('missing'), cause=True)
print([x.__notes__ for x in e.__cause__.exceptions], type(e.__cause__))
v = ValueError('twice')
e = show('twice', f, v, v, cause=True)
print(v.__notes__, len(e.__cause__.exceptions))
show('none', f, PydanticCustomError('my', 'text'), cause=True)


class NoNotes(ValueError):
    add_note = None


show('no notes', f, NoNotes('n'), cause=True)
show('one without notes', f, NoNotes('n'), ValueError('n'), cause=True)
show('no exception', f, PydanticKnownError('value_error', {'error': 'text'}), cause=True)


class Noted:
    def add_note(self, note):
        print('note', ascii(note))

    def __repr__(self):
        return 'Noted()'


show('no exception', f, PydanticKnownError('value_error', {'error': Noted()}), cause=True)

print('--- inside an except block')
try:
    1 / 0
except ZeroDivisionError:
    show('value', f, ValueError('a'))
    show('default', f, PydanticUseDefault())
