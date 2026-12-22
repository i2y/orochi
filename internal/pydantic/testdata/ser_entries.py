# The entries of dicts and models: keys of all kinds, dicts with holes, many
# keywords in any order.
import collections
import itertools

from pydantic_core import SchemaSerializer, core_schema as cs, to_json, to_jsonable_python


def show(f, *args, **kwargs):
    try:
        print(ascii(f(*args, **kwargs)))
    except Exception as e:
        print(type(e).__name__, ascii(str(e)))


class S(str):
    def __str__(self):
        return 'other'


class Model:
    __slots__ = '__dict__', '__pydantic_fields_set__', '__pydantic_extra__'

    def __init__(self, extra=None, **kw):
        self.__dict__.update(kw)
        self.__pydantic_fields_set__ = set(kw)
        self.__pydantic_extra__ = extra

    def __repr__(self):
        return f'Model({self.__dict__})'


KEYS = ['a', '', 'a"b', '\x00\n', '\xe9', '\u20ac', '\U0001f600', '\ud800', 'x\udfff', S('sub'), S('\ud800'), 1, 1.5, None, True, b'b', (1, 'a')]
any_ = cs.any_schema()
serializers = [SchemaSerializer(any_), SchemaSerializer(cs.dict_schema(cs.str_schema(), any_)), SchemaSerializer(cs.dict_schema(any_, cs.int_schema()))]
print('== keys')
for key in KEYS:
    for s in serializers:
        show(s.to_python, {key: 1}, warnings=False)
        show(s.to_python, {key: 1}, mode='json', warnings=False)
        show(s.to_json, {key: 1}, warnings=False)
        show(s.to_json, {key: 1}, warnings=False, ensure_ascii=True, indent=1)
    show(to_jsonable_python, {key: {key: [1]}})
    show(to_jsonable_python, collections.OrderedDict({key: 1}))
print([type(k).__name__ for k in to_jsonable_python({S('sub'): 1, 'a': 2})])
print('== the same text twice')
show(to_jsonable_python, {1: 'a', '1': 'b', 1.5: 'c', '1.5': 'd'})
show(to_json, {1: 'a', '1': 'b'})

print('== holes')
fields = {n: cs.model_field(any_) for n in 'abcdefghijklmnopqrstuvwxyz'}
m = SchemaSerializer(cs.model_schema(Model, cs.model_fields_schema(fields)))
for size in (3, 5, 16, 17, 26):
    names = 'abcdefghijklmnopqrstuvwxyz'[:size]
    for gone in ('', names[0], names[-1], names[1:3], names[:-1], names):
        v = Model(**{n: i for i, n in enumerate(names)})
        d = v.__dict__
        for n in gone:
            del d[n]
        show(m.to_json, v)
        show(m.to_python, v, exclude_unset=True)
        d['b'] = 'again'
        show(m.to_python, v)
        show(to_json, {k: x for k, x in d.items() if k in fields})
v = Model(a=1)
v.__dict__[1] = 2
show(m.to_python, v)
v.__dict__.pop(1)
show(m.to_python, v)

print('== field names of warnings after other fields')
int_ = cs.int_schema()
inner = cs.model_schema(Model, cs.model_fields_schema({'x': cs.model_field(int_), 'y': cs.model_field(int_)}))
both = cs.model_fields_schema({'one': cs.model_field(inner), 'two': cs.model_field(int_), 'three': cs.model_field(cs.union_schema([inner, int_]))}, extra_behavior='allow', extras_schema=int_)
s = SchemaSerializer(cs.model_schema(Model, both, config=cs.CoreConfig(extra_fields_behavior='allow')))
for value in (Model(one=Model(x='x', y=1), two='two', three=Model(x=1, y='y')), Model(one=Model(x=1), two=2, three='three'),
              Model({'more': 'more', 'z': 1}, one=Model(x=1, y=2), two=2, three=3)):
    for f in (s.to_python, s.to_json):
        show(f, value, warnings='error')
        show(f, value, warnings='error', include={'one': {'x'}, 'three': {'y'}})
        show(f, value, warnings=False, include={'one': {'x'}, 'two': True}, exclude={'one': {'x': True}})
        show(f, value, warnings=False, exclude={'one': {'x': True}, 'three': {'y'}})
td = SchemaSerializer(cs.typed_dict_schema({'a': cs.typed_dict_field(inner)}, extra_behavior='allow', extras_schema=int_))
show(td.to_python, {'a': Model(x=1, y=2), 'z': 'z'}, warnings='error', include={'a': {'x'}, 'z': True})
show(td.to_python, {'a': Model(x=1, y=2), 'z': 1}, include={'a': {'x'}, 'z': True})

print('== keywords in any order')
given = dict(indent=1, exclude={'b'}, by_alias=True, exclude_none=True, context=1)
print({SchemaSerializer(any_).to_json({'a': None, 'b': 1, 'c': 2}, **{k: given[k] for k in order}) for order in itertools.permutations(given)})
show(SchemaSerializer(any_).to_json, 1, indent=1, nothing=2)
show(SchemaSerializer(any_).to_json, 1, context=1, indent=1, Indent=2)
show(SchemaSerializer(any_).to_json, 1, value=1)
show(SchemaSerializer(any_).to_json, indent=None, value=1)
