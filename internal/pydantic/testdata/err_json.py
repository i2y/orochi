# ValidationError.json().
import datetime
import enum
from decimal import Decimal

from pydantic_core import PydanticCustomError, ValidationError


def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, '!!', type(e).__name__, ascii(str(e)), *getattr(e, '__notes__', ()))
    else:
        print(label, '->', r)


def make(*errors, title='Title', **kw):
    return ValidationError.from_exception_data(title, list(errors), **kw)


class Index:
    def __index__(self):
        return 3


class E(enum.Enum):
    a = 'A'


class Repr:
    def __repr__(self):
        return 'the repr'


e = make(
    {'type': 'missing', 'loc': ('a', 1, 'b', '\ud800', 'x.y'), 'input': {'x': 1, 2: [1.5, None, True]}},
    {'type': 'greater_than', 'loc': ['x.y', -5], 'input': 3, 'ctx': {'gt': 5, 'more': [1]}},
    {'type': PydanticCustomError('my_type', 'my {what} "\n\u20ac', {'what': 'message'}), 'input': None},
    {'type': PydanticCustomError('plain', 'no context'), 'loc': ()},
    {'type': PydanticCustomError('empty', 'empty context', {})},
    {'type': 'default_factory_not_called', 'loc': ('b',), 'input': (1, 2)},
)
for kw in [
    {}, {'indent': 0}, {'indent': 1}, {'indent': 2}, {'indent': True}, {'indent': Index()}, {'indent': None}, {'include_url': False},
    {'include_context': False}, {'include_input': False}, {'include_url': False, 'include_context': False, 'include_input': False, 'indent': 3},
]:
    show(kw if 'Index' not in repr(kw) else 'index', lambda: e.json(**kw))
show('none', lambda: make().json())
show('none', lambda: make().json(indent=2))
show('json', lambda: make({'type': 'dict_type', 'input': 1}, {'type': 'list_type'}, input_type='json').json())
show('string', lambda: make({'type': 'dict_type', 'input': 1}, {'type': 'list_type'}, input_type='string').json())
show('hidden', lambda: make({'type': 'dict_type', 'input': 1}, hide_input=True).json())

print('--- inputs')
for label, v in [
    ('str', 'a"\\\n\x00\u20ac\U0001f600'), ('surrogate', '\ud800'), ('bytes', b'ab'), ('bad bytes', b'\xff'), ('nan', float('nan')), ('inf', float('inf')),
    ('float', 1e100), ('int', 10**30), ('date', datetime.date(2024, 1, 2)), ('datetime', datetime.datetime(2024, 1, 2, 3, 4, 5)),
    ('timedelta', datetime.timedelta(days=1, seconds=1)), ('decimal', Decimal('1.50')), ('enum', E.a), ('set', {1}), ('tuple', (1,)), ('unknown', Repr()),
    ('class', int), ('list of unknown', [Repr()]), ('exception', ValueError('x')), ('ellipsis', ...), ('range', range(3)),
    ('keys', {1: 1, None: 2, True: 3, 1.5: 4}), ('bad key', {(1, 2): 1}), ('unknown key', {Repr(): 1}),
]:
    show(label, lambda: make({'type': 'missing', 'input': v}).json(include_url=False))
loop = []
loop.append(loop)
show('loop', lambda: make({'type': 'missing', 'input': loop}).json())

print('--- contexts')
show('value error', lambda: make({'type': 'value_error', 'ctx': {'error': ValueError('wrong')}}).json())
show('value error', lambda: make({'type': 'value_error', 'ctx': {'error': ValueError('wrong')}}).json(include_context=False))
show('unknown', lambda: make({'type': 'missing', 'ctx': {'x': Repr()}}).json())
show('unknown', lambda: make({'type': 'missing', 'ctx': {'x': 1, 'y': {'z': (1,)}}}).json(indent=1))
show('message', lambda: make({'type': PydanticCustomError('t', 'msg {a}', {'a': '\ud800'})}).json())
show('message', lambda: make({'type': PydanticCustomError('t', 'msg {a}', {1: 1})}).json())
