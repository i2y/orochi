# What the exception classes and the markers look like from Python: names,
# documentation, signatures, the errors of wrong calls.
from pydantic_core import _pydantic_core as core

names = [
    'ValidationError', 'PydanticCustomError', 'PydanticKnownError', 'PydanticOmit', 'PydanticUseDefault', 'SchemaError',
    'PydanticUndefinedType', 'Some', 'ArgsKwargs',
]


def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, '!!', type(e).__name__, ascii(str(e)), *getattr(e, '__notes__', ()))
    else:
        print(label, '->', r)


for n in names:
    t = getattr(core, n)
    print('---', t, t.__name__, t.__qualname__, t.__module__, [b.__name__ for b in t.__mro__])
    print(repr(t.__doc__), repr(t.__text_signature__), t.__dictoffset__, t.__weakrefoffset__, bool(t.__flags__ & 1 << 10), bool(t.__flags__ & 1 << 8))
    for k in sorted(t.__dict__):
        if k in ('__doc__', '__module__', '__new__'):
            continue
        v = t.__dict__[k]
        if isinstance(v, staticmethod):
            v = v.__func__  # Python 3.15 copies the names of the function
        print(' ', k, type(v).__name__, repr(getattr(v, '__doc__', None)), repr(getattr(v, '__text_signature__', None)))
f = core.list_all_errors
print(f, f.__name__, f.__module__, f.__doc__, f.__text_signature__)
show('list_all_errors', lambda: f(1))
show('list_all_errors', lambda: f(a=1))

V = core.ValidationError
make = V.from_exception_data
print('--- calls')
show('none', lambda: make())
show('one', lambda: make('T'))
show('five', lambda: make('T', [], 'python', False, 1))
show('unknown', lambda: make('T', [], foo=1))
show('two unknown', lambda: make('T', [], foo=1, bar=2))
show('twice', lambda: make('T', [], title='x'))
show('only keywords', lambda: make(line_errors=[], title='x'))
show('missing first', lambda: make(line_errors=[]))
show('input_type', lambda: make('T', [], 1))
show('input_type', lambda: make('T', [], None))
show('hide_input', lambda: make('T', [], 'python', 1))
show('hide_input', lambda: make('T', [], 'python', None))
show('hide_input', lambda: make('T', [], hide_input='x'))
show('new none', lambda: V())
show('new one', lambda: V('T'))
show('new unknown', lambda: V('T', [], foo=1))
show('title', lambda: make(1, []).title)
show('title', lambda: make(None, []).title)
e = make('T', [{'type': 'missing'}])
show('error_count', lambda: e.error_count(1))
show('error_count', lambda: e.error_count(a=1))
show('errors', lambda: e.errors(True))
show('errors', lambda: e.errors(True, False))
show('errors', lambda: e.errors(foo=1))
show('errors', lambda: e.errors(include_url=1))
show('errors', lambda: e.errors(include_context=None))
show('errors', lambda: e.errors(include_input='x'))
show('json', lambda: e.json(1))
show('json', lambda: e.json(indent='x'))
show('json', lambda: e.json(indent=-1))
show('json', lambda: e.json(indent=2**64))
show('json', lambda: e.json(indent=1.0))
show('json', lambda: e.json(include_url=0))
show('set title', lambda: setattr(e, 'title', 1))
show('del title', lambda: delattr(e, 'title'))
show('reduce', lambda: e.__reduce__(1))
show('unbound', lambda: V.errors(1))
show('unbound', lambda: V.errors())
show('unbound', lambda: V.title.__get__(1))
show('unbound', lambda: core.PydanticCustomError.message(ValueError()))
show('custom reduce', lambda: core.PydanticCustomError('a', 'b').__reduce__(1))
show('message', lambda: core.PydanticCustomError('a', 'b').message(1))
show('class getitem', lambda: core.Some.__class_getitem__())
show('class getitem', lambda: core.Some.__class_getitem__(1, 2))
show('class getitem', lambda: core.Some.__class_getitem__(_item=1))
print(V.__new__ is ValueError.__new__, V.__init__ is ValueError.__init__)
x = V.__new__(V, 'T', [])
print(repr(x), x.args)
show('init', lambda: x.__init__(1, 2))
print(x.args)
show('init', lambda: x.__init__(a=2))
show('new without', lambda: ValueError.__new__(V))
