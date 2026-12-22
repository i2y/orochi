# Python code that runs while an error is made or shown, and changes what is
# being read.
from pydantic_core import ArgsKwargs, PydanticCustomError, PydanticKnownError, SchemaError, ValidationError, Some


def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, '!!', type(e).__name__, ascii(str(e)), *getattr(e, '__notes__', ()))
    else:
        print(label, '->', ascii(r) if isinstance(r, str) else r)


make = ValidationError.from_exception_data

print('--- the repr of an item of a location changes the location')


class Loc:
    def __repr__(self):
        loc[:] = []
        return 'changed'


loc = ['a', Loc(), 'b', 'c']
show('cleared', lambda: make('T', [{'type': 'missing', 'loc': loc}]).errors(include_url=False))


class Raises:
    def __repr__(self):
        raise KeyboardInterrupt('stop')

    __str__ = __repr__


show('raises', lambda: make('T', [{'type': 'missing', 'loc': (Raises(), 1)}]).errors(include_url=False))
show('raises', lambda: str(make('T', [{'type': 'missing', 'input': Raises()}])))

print('--- the dict of a line and the list of lines')


class Loc2:
    def __repr__(self):
        d.clear()
        return 'changed'


d = {'type': 'missing', 'loc': (Loc2(),), 'input': 5}
show('dict', lambda: make('T', [d]).errors(include_url=False))


class D(dict):
    def __getitem__(self, k):
        return 'other'

    get = __getitem__


show('subclass', lambda: make('T', [D(type='missing', input=1)]).errors(include_url=False))


class L(list):
    def __iter__(self):
        return iter(())


show('list', lambda: make('T', L([{'type': 'missing', 'input': 1}])).error_count())

print('--- contexts')
ctx = {'gt': 5}
e = make('T', [{'type': 'greater_than', 'ctx': ctx}])
ctx['gt'] = 6
ctx['new'] = 1
print(e.errors(include_url=False))
e.errors()[0]['ctx']['gt'] = 7
print(e.errors(include_url=False))
ctx['gt'] = object
print(e)


class Key(str):
    def __hash__(self):
        return hash('gt')

    def __eq__(self, other):
        return True


show('key', lambda: PydanticKnownError('greater_than', {Key('x'): 5}).context)


class BadHash:
    def __hash__(self):
        return hash('gt')

    def __eq__(self, other):
        raise ZeroDivisionError('eq')


show('bad eq', lambda: PydanticKnownError('greater_than', {BadHash(): 5}).context)
show('custom', lambda: PydanticCustomError('t', '{a}', {'a': 1, 'error_type': 2, 'message_template': 3, 'b': 4}).context)
show('custom', lambda: make('T', [{'type': PydanticCustomError('t', '{a}', {'a': 1, 'error_type': 2, 'message_template': 3})}]).errors())
show('custom', lambda: make('T', [{'type': PydanticCustomError('t', '{error_type}', {'error_type': 2})}]).errors())

print('--- a title that is not text')
e = make(5, [{'type': 'missing'}])
print(e.title, e.errors(include_url=False))
x = [1]
x.append(ArgsKwargs((x,), {'x': x}))
print(x, Some(x))
