"""dataclass and dataclass-args: arguments, extra ones, __post_init__, instances, slots, assignment, and wrong schemas."""

import dataclasses

from oraclelib import *

f, a, i, s = cs.dataclass_field, cs.any_schema(), cs.int_schema(), cs.str_schema()
d = cs.with_default_schema


def wrong(*items):
    """What SchemaValidator says to each schema."""
    title('wrong schemas')
    for schema in items:
        print(' ', show(schema))
        if make(SchemaValidator, schema):
            print('    built')


class S(str):
    pass


@dataclasses.dataclass
class A:
    a: int
    b: int = 0


def log(tag, result=None):
    def fn(value, info):
        print('     ', tag, show(value), show(info.data), info.field_name, info.mode)
        if result is not None:
            raise result
        return value

    return fn


def plain(tag, result=None):
    return cs.with_info_plain_validator_function(log(tag, result))


def args_(*fields, **k):
    # dataclass_args_schema() does not know extras_schema, the validator does.
    more = {'extras_schema': k.pop('extras_schema')} if 'extras_schema' in k else {}
    return {**cs.dataclass_args_schema('A', list(fields), **k), **more}


AK = ArgsKwargs
mixed = args_(f('p', i, kw_only=False), f('k', i), f('q', d(i, default=9), kw_only=False))
one('positions', mixed, [AK((1,), {'k': 2}), AK((1, 5), {'k': 2}), AK((1, 5, 3), {'k': 2}), AK((1, 5, 'x', 4, 5), {'k': 2}), AK((), {'p': 1, 'k': 2, 'q': 3}), AK((1,), {'p': 1, 'k': 2}), AK(('x',), {'k': 'y'}), AK(()), AK((1,)), AK((1,), {'k': 2, 'z': 3})])
one('inputs', args_(f('a', i)), [None, 1, 'x', [], (1,), A(1), {'a': 1}], ['[1]', '"x"', '{"a": 1, "a": 2}', '{"a": 1, "b": 2, "b": 3}'], ['x', {'a': '1'}, {'a': 1}, {'a': '1', 'b': 2}])

names = f('a', i, validation_alias='b'), f('c', d(i, default=0), validation_alias=['d', 0])
for extra in 'allow', 'forbid', 'ignore':
    one(f'extra {extra}', args_(*names, extra_behavior=extra), [{'b': 1, 'a': 2, 'c': 3, 'e': 4}, {'b': 1, 'd': ['x'], 5: 6}, {S('b'): 1, S('e'): 2}, {'b': 1, None: 2}], ['{"b": 1, "a": 2, "e": 4, "e": 5, "b": 6}'], [{'b': '1', 'e': 'f'}, {'b': '1', 5: 'f'}, {'b': '1', 'e': {'g': 'h'}}])
    one(f'extra {extra}, by name too', args_(*names, extra_behavior=extra), [{'b': 1, 'a': 2, 'c': 3, 'e': 4}, {'a': 'x', 'c': 'y'}], by_name=True)
    v = SchemaValidator(args_(f('a', i), extra_behavior=extra))
    for x in {'a': 'x', '\ud800': 1}, {'a': 1, S('\ud800'): 1}:
        for m in v.validate_python, v.validate_strings:
            print(ascii(x), '->', ascii(outcome(m, x)))
one('extras_schema', args_(f('a', i), extra_behavior='allow', extras_schema=i), [{'a': 1, 'b': '2'}, {'a': 1, 'b': 'x', 'c': 'y'}], ['{"a": 1, "b": "x"}'])
one('extras_schema sees', args_(f('a', i), extra_behavior='allow', extras_schema=plain('extra')), [{'a': 1, 'b': 2, 'c': 3}])
one('loc_by_alias', args_(*names), [{'b': 'x', 'd': ['y']}, {}], config={'loc_by_alias': False})
one('no lookup at all', args_(*names), [{'b': 1}], by_name=False, by_alias=False)

for tag, e in ('omit', PydanticOmit()), ('use default', PydanticUseDefault()), ('value', ValueError('v')), ('runtime', RuntimeError('r')):
    one(f'{tag} in a field', args_(f('a', a), f('b', plain('b', e), kw_only=False), f('c', plain('c'))), [{'a': 1, 'b': 2, 'c': 3}, AK((0, 2), {'a': 1, 'c': 3})])

title('defaults and init')
takes = lambda fn, **k: d(i, default_factory=fn, default_factory_takes_data=True, **k)
one('init=False', args_(f('a', i), f('b', takes(lambda data: data['a'] + 1), init=False), f('c', i, init=False), f('e', d(i, default=5), init=False, init_only=True), collect_init_only=True), [{'a': 1}, {'a': 1, 'b': 5}, {'a': 'x'}])
one('init=False with a wrong default', args_(f('a', d(i, default='x', validate_default=True), init=False), f('b', takes(lambda data: len(data)))), [{}])
one('init_only without collect_init_only', args_(f('a', i, init_only=True), f('b', i)), [{'a': 1, 'b': 2}])
one('init_only', args_(f('a', i, init_only=True), f('b', takes(lambda data: len(data)), init_only=True), collect_init_only=True), [{'a': 1}, {'a': 1, 'b': '2'}, {'a': 'x'}])
one('no init_only fields', args_(f('a', i), collect_init_only=True), [{'a': 1}])
one('data', args_(f('a', plain('a')), f('b', plain('b'), init_only=True), f('c', plain('c'), kw_only=False)), [{'a': 1, 'b': 2, 'c': 3}])
one('many fields', args_(*(f(f'k{n}', i) for n in range(70)), extra_behavior='forbid'), [{f'k{n}': n for n in range(70)}, {f'k{n}': n for n in range(71)}])

title('what lies between the two validators')


def between(result, slots=False):
    schema = cs.dataclass_schema(A, cs.no_info_plain_validator_function(lambda v: result), ['a'], slots=slots)
    return SchemaValidator(schema)


class T(tuple):
    pass


for result in 1, None, (), (1,), (1, 2, 3), (1, None), ({}, None), ({'a': 5}, None), T(({'a': 6}, None)), [{}, None], ({'b': 2, 'z': 3}, None), ({'a': 1}, 5):
    for slots in False, True:
        say(f'{show(result)} slots={slots}', between(result, slots).validate_python, {'a': 1})
say('a key that is no str', between(({1: 2}, None), True).validate_python, {})
for result in 1, (), ({}, None), ({'a': 5}, None), (1, 2):
    for slots in False, True:
        inner = cs.with_info_wrap_validator_function(lambda v, h, info: result, args_(f('a', i)))
        v = SchemaValidator(cs.dataclass_schema(A, inner, ['a', 'b'], slots=slots))
        m = A(1, 2)
        say(f'assignment {show(result)} slots={slots}', v.validate_assignment, m, 'a', 5)
        print('   ', show(m))

title('__post_init__')


@dataclasses.dataclass
class P:
    a: int

    def __post_init__(self, *args):
        print('      post_init', show(self), show(args))
        if isinstance(self.a, BaseException):
            raise self.a


for collect in True, False, None:
    k = {} if collect is None else {'collect_init_only': collect}
    one(f'collect_init_only={collect}', cs.dataclass_schema(P, args_(f('a', a), f('b', a, init_only=True), **k), ['a'], post_init=True), [{'a': 1, 'b': 2}])
schema = cs.dataclass_schema(P, args_(f('a', a)), ['a'], post_init=True)
one('it raises', schema, [once(type(e).__name__, lambda e=e: {'a': e}) for e in (ValueError('v'), AssertionError('a'), TypeError('t'), PydanticOmit(), PydanticUseDefault(), PydanticCustomError('kind', 'text {x}', {'x': 1}), PydanticKnownError('missing'))])
one('it does not see tuples', cs.dataclass_schema(P, cs.no_info_plain_validator_function(lambda v: ({'a': 1}, 5)), ['a'], post_init=True), [{}])


@dataclasses.dataclass
class NoPost:
    a: int


one('there is none', cs.dataclass_schema(NoPost, args_(f('a', i)), ['a'], post_init=True), [{'a': 1}])

title('instances')


@dataclasses.dataclass
class Sub(A):
    c: int = 5


class Lies:
    __class__ = A
    a, b = 3, 4


class Meta(type):
    def __instancecheck__(cls, obj):
        raise RuntimeError('instancecheck')


@dataclasses.dataclass
class Checked(metaclass=Meta):
    a: int


@dataclasses.dataclass
class Origin:
    a: int
    b: int = 0


both_ = args_(f('a', i), f('b', d(i, default=7)))
for revalidate in 'always', 'never', 'subclass-instances':
    schema = cs.dataclass_schema(A, both_, ['a', 'b'], revalidate_instances=revalidate, generic_origin=Origin)
    check(f'revalidate_instances={revalidate}', schema, [A('1'), A('x'), Sub('1'), Sub('x'), once('Lies()', Lies), Origin('2'), Origin('x'), {'a': 1}], ['{"a": 1}', '1'], [{'a': '1'}, 'x'])
one('__instancecheck__ raises', cs.dataclass_schema(Checked, args_(f('a', i)), ['a']), [Checked(1), {'a': 1}])
m = A(1)
del m.a
say('an attribute is missing', SchemaValidator(cs.dataclass_schema(A, both_, ['a', 'b'], revalidate_instances='always')).validate_python, m)
v = SchemaValidator(cs.dataclass_schema(A, both_, ['a', 'b']))
m = A(1)
print(v.validate_python(m) is m)
one('strict in the schema', cs.dataclass_schema(A, both_, ['a', 'b'], strict=True), [A(1), {'a': 1}, Sub(1)], ['{"a": 1}'], [{'a': '1'}])
one('strict in its config', cs.dataclass_schema(A, both_, ['a', 'b'], config={'strict': True}), [A(1), {'a': 1}, Sub(1)], ['{"a": "1"}'])
one('strict in the outer config', cs.dataclass_schema(A, both_, ['a', 'b']), [{'a': '1'}], config={'strict': True})

title('self_instance')
for x in {'a': '1'}, AK((), {'a': 1, 'b': 2}), {'a': 'x'}, A(5), 1:
    m = object.__new__(A)
    say(show(x), v.validate_python, x, self_instance=m)
    print('   ', m.__dict__)
nested = SchemaValidator(cs.dataclass_schema(A, args_(f('a', cs.dataclass_schema(A, both_, ['a', 'b'])), f('b', i)), ['a', 'b']))
m = object.__new__(A)
say('nested', nested.validate_python, {'a': {'a': 1}, 'b': 2}, self_instance=m)

title('__slots__')


@dataclasses.dataclass(slots=True)
class Sl:
    a: int
    b: int = 0


sl = cs.dataclass_schema(Sl, both_, ['a', 'b'], slots=True)
check('slots', sl, [{'a': 1}, {'a': 'x'}, Sl(1)], ['{"a": 1, "b": 2}'])
one('slots, extra', cs.dataclass_schema(Sl, args_(f('a', i), extra_behavior='allow'), ['a'], slots=True), [{'a': 1, 'z': 2}])
one('slots that the schema does not say', cs.dataclass_schema(Sl, both_, ['a', 'b']), [{'a': 1}])


@dataclasses.dataclass(frozen=True)
class Fr:
    a: int


one('a frozen class', cs.dataclass_schema(Fr, args_(f('a', i)), ['a'], frozen=True), [{'a': 1}])


one('classes that cannot be made', cs.dataclass_schema(type(iter([])), args_(f('a', i)), ['a']), [{'a': 1}])


class NewRaises:
    def __new__(cls, *args):
        raise ValueError('new')


one('__new__ raises', cs.dataclass_schema(NewRaises, args_(f('a', i)), ['a']), [{'a': 1}])
one('__new__ gives something else', cs.dataclass_schema(int, args_(f('a', i)), ['a']), [{'a': 1}])

title('validate_assignment')
info = args_(f('a', plain('a')), f('b', plain('b', PydanticOmit())), f('c', plain('c', ValueError('v')), validation_alias='C'), f('e', i, frozen=True))
for extra in None, 'allow', 'forbid', 'ignore':
    v = SchemaValidator(cs.dataclass_schema(A, info, ['a', 'b']))
    for name in 'a', 'b', 'c', 'C', 'e', 'z':
        m = A(1, 2)
        say(f'extra {extra}: {name}', v.validate_assignment, m, name, 5, extra=extra)
        print('   ', show(m))
v = SchemaValidator(cs.dataclass_schema(A, info, ['a', 'b'], frozen=True))
for name in 'a', 'z':
    say(f'frozen: {name}', v.validate_assignment, A(1), name, 5)
v = SchemaValidator(sl)
for name in 'a', 'b', 'z':
    say(f'slots: {name}', v.validate_assignment, Sl(1), name, '5')
say('not a dataclass', v.validate_assignment, 5, 'a', 1)
v = SchemaValidator(args_(f('a', i), f('b', i), extra_behavior='allow'))
for x in {}, {'a': 1}, {'z': 1}:
    say(f'args {x} a', v.validate_assignment, dict(x), 'a', '3')
    say(f'args {x} z', v.validate_assignment, dict(x), 'z', '3')

title('partial validation is off')
one('partial', cs.dataclass_schema(A, args_(f('a', i), f('b', cs.list_schema(i))), ['a', 'b']), [{'a': 1, 'b': [1, 'x']}], ['{"a": 1, "b": [1, "x"]}'], allow_partial=True)

title('exactness')
x = cs.dataclass_schema(A, both_, ['a', 'b'])
y = cs.dataclass_schema(Origin, args_(f('a', i), f('b', i), f('c', d(i, default=1))), ['a', 'b'])
one('union', cs.union_schema([x, y]), [{'a': 1}, {'a': 1, 'b': 2}, Origin(1), A(1), {'a': 1, 'b': 2, 'c': 3}], ['{"a": 1, "b": 2, "c": 3}'])


class SeqOf:
    def __init__(self, *items):
        self.items = items

    def __len__(self):
        raise RuntimeError('len')

    def __getitem__(self, n):
        return self.items[n]


class IterRaises(list):
    def __iter__(self):
        yield 'a'
        raise RuntimeError('next')


print(SchemaValidator(x).title, SchemaValidator(args_()).title)
dc = {'type': 'dataclass', 'cls': A, 'schema': both_, 'fields': ['a']}
field = {'type': 'dataclass-field', 'name': 'a', 'schema': i}
for fields in ('a',), SeqOf('a'), SeqOf('a', 1), 1, None, 'a', b'a', ['a', 1], {'a'}, {'a': 1}, IterRaises():
    r = make(SchemaValidator, {**dc, 'fields': fields})
    print(type(fields).__name__, r is not None)
wrong(
    {**dc, 'cls': A(1)},
    {**dc, 'generic_origin': 1},
    {**dc, 'generic_origin': None},
    {**dc, 'schema': {}},
    {**dc, 'post_init': 1},
    {**dc, 'strict': 'x'},
    {**dc, 'frozen': 1},
    {**dc, 'slots': 1},
    {**dc, 'config': 1},
    {**dc, 'revalidate_instances': 'x'},
    {**dc, 'revalidate_instances': 1},
    {**dc, 'config': {'revalidate_instances': 'x'}},
    {**dc, 'cls_name': 1},
    {'type': 'dataclass-args', 'dataclass_name': 1, 'fields': []},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': ()},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [1]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [{**field, 'name': 1}]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [{**field, 'kw_only': 1}]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [{**field, 'init': 1}]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [{**field, 'init_only': 1}]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [{**field, 'frozen': 1}]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [{**field, 'validation_alias': 1}]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [f('a', d(i, on_error='omit'))]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [], 'collect_init_only': 1},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [], 'extras_schema': i},
)
