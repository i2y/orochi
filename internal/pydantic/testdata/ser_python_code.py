# Python code that runs in the middle of a serialization: it changes what is
# being written, uses a handler again, raises, or lies about its type.
import collections
import warnings

from pydantic_core import (
    MISSING,
    PydanticOmit,
    PydanticSerializationError,
    PydanticSerializationUnexpectedValue,
    SchemaSerializer,
    core_schema as cs,
    to_json,
    to_jsonable_python,
)

warnings.simplefilter('always')


def show(name, f, *args, **kwargs):
    with warnings.catch_warnings(record=True) as caught:
        warnings.simplefilter('always')
        try:
            result = repr(f(*args, **kwargs))
        except Exception as e:
            result = f'{type(e).__name__}: {e} cause={e.__cause__!r} context={e.__context__!r}'
    print(name, '->', result)
    for w in caught:
        print('    ~', w.category.__name__, str(w.message).replace('\n', '\n      '))


def both(name, schema, value, config=None, **kwargs):
    s = SchemaSerializer(schema, config)
    show(name + ' python', s.to_python, value() if callable(value) else value, **kwargs)
    show(name + ' json', s.to_json, value() if callable(value) else value, **kwargs)


any_ = cs.any_schema()


def plain(f, **kw):
    return cs.any_schema(serialization=cs.plain_serializer_function_ser_schema(f, **kw))


def wrap(f, **kw):
    return cs.any_schema(serialization=cs.wrap_serializer_function_ser_schema(f, **kw))


print('== a list that changes')
for change in ('append', 'clear', 'pop'):
    values = []

    def f(v, values=values, change=change):
        if v == 1 and len(values) < 8:
            {'append': lambda: values.append(9), 'clear': values.clear, 'pop': values.pop}[change]()
        return v

    def make(values=values):
        values[:] = [0, 1, 2, 3]
        return values

    both(change, cs.list_schema(plain(f)), make)

print('== the dict of a model that changes')


class Model:
    def __init__(self, **kw):
        self.__dict__.update(kw)

    def __repr__(self):
        return f'Model({", ".join(map(repr, self.__dict__))})'


def drop(self, v, info):
    self.__dict__.clear()
    return info.field_name


fields = {
    'a': cs.model_field(plain(drop, is_field_serializer=True, info_arg=True)),
    'b': cs.model_field(cs.int_schema()),
}
both('model', cs.model_schema(Model, cs.model_fields_schema(fields)), lambda: Model(a=1, b=2))


def grow(self, v):
    self.new = 1
    return v


fields['a'] = cs.model_field(plain(grow, is_field_serializer=True))
both('model grows', cs.model_schema(Model, cs.model_fields_schema(fields)), lambda: Model(a=1, b=2))

print('== a handler used again')


def twice(v, handler):
    return [handler(v), handler(v)]


both('twice', wrap(twice, schema=cs.int_schema()), 1)
kept = []


def keep(v, handler):
    kept.append(handler)
    return handler(v)


s = SchemaSerializer(wrap(keep, schema=cs.list_schema(cs.int_schema())))
show('kept', s.to_python, [1, 'x'])
show('after', kept[0], [1, 'x'])
show('after repr', repr, kept[0])
show('after index', kept[0], [1], 0)
s.to_python([1], include={0: {0}, 'a': True})
show('index in include', kept[-1], [1, 2], 0)
show('key in include', kept[-1], [1, 2], 'a')
show('index not in include', kept[-1], [1, 2], 5)
show('key not in include', kept[-1], [1, 2], 'b')
show('bad key', kept[-1], [1, 2], 1.5)
show('negative index', kept[-1], [1, 2], -1)
show('no value', kept[-1])
show('unknown argument', kept[-1], 1, x=2)


def inside(v, handler):
    kept.append(handler)
    return kept[0](v)


kept.clear()
both('nested', cs.list_schema(wrap(inside)), [1, [2]])

print('== what functions raise')


class Weird(Exception):
    def __str__(self):
        raise ValueError('no text')


for e in (ValueError('x'), KeyError('x'), Weird(), RecursionError('deep'), PydanticOmit(), PydanticSerializationError('own'),
          PydanticSerializationUnexpectedValue('unexpected'), PydanticSerializationUnexpectedValue('m', 'f', 't', [1])):

    def raises(*args, e=e):
        raise e

    both(repr(type(e).__name__), plain(raises), 1)
    both(repr(type(e).__name__) + ' key', cs.dict_schema(plain(raises), any_), {1: 2})
    both(repr(type(e).__name__) + ' in a union', cs.union_schema([plain(raises), cs.str_schema()]), 1)

print('== functions of fields outside of a model')
both('plain', plain(lambda self, v: v, is_field_serializer=True), 1)
both('wrap', wrap(lambda self, v, h: v, is_field_serializer=True), 1)

print('== info')


def info(v, i):
    return [repr(i), i.__dict__, i.mode, i.mode_is_json(), i.polymorphic_serialization, str(i) == repr(i)]


s = SchemaSerializer(plain(info, info_arg=True))
show('defaults', s.to_python, 1)
show('json', s.to_json, 1)
show('mode', s.to_python, 1, mode='a "mode"')
show('everything', s.to_python, 1, include={1}, exclude={'a': {2}}, context={'c': 1}, by_alias=True, exclude_unset=True, exclude_defaults=True,
     exclude_none=True, exclude_computed_fields=True, round_trip=True, serialize_as_any=False, polymorphic_serialization=True)
show('by_alias', s.to_python, 1, by_alias=False)
show('field_name', SchemaSerializer(plain(lambda v, i: i.field_name, info_arg=True)).to_python, 1)

print('== iterators')


class Counts:
    def __init__(self, n, fail=None):
        self.n, self.i, self.fail = n, 0, fail

    def __iter__(self):
        return self

    def __next__(self):
        self.i += 1
        if self.i == self.fail:
            raise ValueError('in the middle')
        if self.i > self.n:
            raise StopIteration
        return self.i


g = cs.generator_schema(cs.int_schema())
s = SchemaSerializer(g)
show('json', s.to_json, Counts(3))
show('json fails', s.to_json, Counts(3, 2))
show('python', lambda: list(s.to_python(Counts(3))))
it = s.to_python(Counts(3, 2))
show('repr', lambda: repr(it).split(' ')[0])
show('next', next, it)
show('next fails', next, it)
show('index', lambda: it.index)
show('jsonable', s.to_python, Counts(3), mode='json')
both('not an iterator', g, [1, 2])


class Items(collections.OrderedDict):
    def items(self):
        return self.pairs


for pairs in ([(1, 2)], [(1, 2, 3)], [1], [()], iter([(1, 2), (3, 4)])):
    d = Items(a=1)
    d.pairs = pairs
    both(f'items {str(pairs)[:9]}', {'type': 'ordered-dict'}, d)
    show(f'inferred items {str(pairs)[:9]}', to_json, d)

print('== attributes that raise')


class Bad:
    @property
    def __dict__(self):
        raise KeyError('dict')


class NoDict:
    __slots__ = ()


m = cs.model_schema(Model, cs.model_fields_schema({}))
for v in (Bad(), NoDict(), Model, 1, None):
    show(type(v).__name__, lambda: str(SchemaSerializer(m).to_python(v, warnings=False)).split(' at ')[0])

print('== exclude_if, exclude_defaults')


def field(schema, **kw):
    return cs.model_schema(Model, cs.model_fields_schema({'a': cs.model_field(schema, **kw)}))


for r in (True, False, 1, 'x', None):
    both(f'exclude_if {r!r}', field(any_, serialization_exclude_if=lambda v, r=r: r), lambda: Model(a=1))


class Eq:
    def __init__(self, r):
        self.r = r

    def __eq__(self, other):
        if isinstance(self.r, Exception):
            raise self.r
        return self.r

    __hash__ = None

    def __repr__(self):
        return 'Eq'


nan = float('nan')
for name, default, v in (('equal', 1, 1.0), ('nan', nan, nan), ('list', [1], [1]), ('eq true', 1, Eq(True)), ('eq odd', 1, Eq([])), ('eq raises', 1, Eq(ValueError('eq')))):
    show(name, SchemaSerializer(field(cs.with_default_schema(any_, default=default))).to_python, Model(a=v), exclude_defaults=True)
show('factory', SchemaSerializer(field(cs.with_default_schema(any_, default_factory=list))).to_python, Model(a=[]), exclude_defaults=True)
show('factory raises', SchemaSerializer(field(cs.with_default_schema(any_, default_factory=lambda: 1 / 0))).to_python, Model(a=[]), exclude_defaults=True)
show('factory of data', SchemaSerializer(field(cs.with_default_schema(any_, default_factory=lambda d: [], default_factory_takes_data=True))).to_python,
     Model(a=[]), exclude_defaults=True)
show('missing', SchemaSerializer(field(any_)).to_python, Model(a=MISSING))
show('extra', SchemaSerializer(field(any_)).to_python, Model(a=1, z=2))
show('key', SchemaSerializer(field(any_)).to_python, type('K', (), {'__dict__': {1: 2}})())
show('surrogate', SchemaSerializer(field(any_)).to_json, type('K', (), {'__dict__': {'\ud800': 2}})())

print('== exclude_unset')
s = SchemaSerializer(field(any_))
for name, v in (('none', Model(a=1)), ('set', Model(a=1, __pydantic_fields_set__={'a'})), ('empty', Model(a=1, __pydantic_fields_set__=set())),
                ('list', Model(a=1, __pydantic_fields_set__=['a']))):
    show(name, s.to_python, v, exclude_unset=True)

print('== round trips of json')
j = cs.json_schema(cs.list_schema(cs.int_schema()))
both('json', j, [1, 2], round_trip=True)
both('json wrong', j, ['é"', 2], round_trip=True)
both('json fails', cs.json_schema(any_), [object], round_trip=True)
both('json key', cs.dict_schema(cs.json_schema(cs.int_schema()), any_), {1: 2}, round_trip=True)

print('== recursion')
ref = cs.definition_reference_schema('n')
node = cs.definitions_schema(ref, [cs.list_schema(cs.nullable_schema(ref), ref='n')])
loop = []
loop.append(loop)
both('loop', node, loop)
deep = None
for _ in range(300):
    deep = [deep]
both('deep', node, [deep])
show('to_jsonable_python loop', to_jsonable_python, loop)


class Str:
    def __str__(self):
        raise ValueError('str')

    def __repr__(self):
        return 'Str'


print('== formats')
fmt = cs.format_ser_schema('>5', when_used='always')
both('format', cs.any_schema(serialization=fmt), 'x')
both('format fails', cs.any_schema(serialization=fmt), [1])
both('to string fails', cs.any_schema(serialization=cs.to_string_ser_schema()), Str())
both('format key', cs.dict_schema(cs.any_schema(serialization=fmt), any_), {'x': 1, None: 2})


class Formats:
    def __format__(self, spec):
        return '\ud800'


both('surrogate', cs.any_schema(serialization=fmt), Formats())
