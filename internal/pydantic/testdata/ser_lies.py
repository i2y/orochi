# Values whose __class__ says another type than they have: the texts of the
# errors.
import collections

from pydantic_core import SchemaSerializer, to_json, to_jsonable_python


class Lie:
    def __init__(self, cls):
        self.cls = cls

    __class__ = property(lambda self: self.cls)

    def __repr__(self):
        return f'Lie({self.cls.__name__})'


def show(name, f, *args, **kwargs):
    try:
        print(name, f(*args, **kwargs))
    except Exception as e:
        print(name, type(e).__name__, e)


def three(name, schema, value):
    s = SchemaSerializer(schema)
    show(f'{name} python', s.to_python, value)
    show(f'{name} mode json', s.to_python, value, mode='json')
    show(f'{name} json', s.to_json, value)


def gen():
    yield 1


for cls in collections.OrderedDict, collections.Counter, collections.deque, type(gen()):
    for typ in 'any', 'ordered-dict', 'counter', 'deque', 'generator':
        three(f'{cls.__name__} {typ}', {'type': typ}, Lie(cls))
    show('key', to_json, {Lie(cls): 1})
    show('in a list', to_json, [1, Lie(cls)])
    show('unknown', to_json, Lie(cls), serialize_unknown=True)
    show('fallback', to_jsonable_python, Lie(cls), fallback=lambda x: 'fallback')
