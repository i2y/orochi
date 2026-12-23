import dataclasses

from oraclelib import *

i, s = cs.int_schema(), cs.str_schema()
d = cs.with_default_schema


def f(name, schema, **k):
    return cs.dataclass_field(name=name, schema=schema, **k)


@dataclasses.dataclass
class A:
    a: int
    b: str = 'B'


@dataclasses.dataclass
class SubA(A):
    c: int = 0


class Other:
    a = 1
    b = 'x'

    def __repr__(self):
        return 'Other()'


@dataclasses.dataclass(slots=True)
class Slots:
    a: int
    b: str = 'B'


args = cs.dataclass_args_schema('A', [f('a', i, kw_only=False), f('b', d(s, default='B'))])
inputs = [{'a': 1}, {'a': '1', 'b': b'x'}, {}, {'a': 1, 'c': 2}, ArgsKwargs((1,)), ArgsKwargs((1, 'x')), ArgsKwargs((1,), {'a': 2}), ArgsKwargs((), {'a': 1, 'b': 'x'}), ArgsKwargs((1, 2, 3), {'z': 1}), {1: 2}, [1], 1, None]
js = ['{"a": 1}', '{"a": "x", "c": 1}', '[1]', '1']
check('dataclass-args', args, inputs, js, [{'a': '1'}, 'x'])
two = [f('a', i, kw_only=False), f('b', s, kw_only=False), f('c', d(i, default=3), kw_only=True)]
one('positional and keyword fields', cs.dataclass_args_schema('A', two), [ArgsKwargs((1, 'x')), ArgsKwargs((1,), {'b': 'x', 'c': 5}), ArgsKwargs((1, 'x', 3)), ArgsKwargs(()), ArgsKwargs(('u', 5), {'c': 'v', 'd': 1})])
one('init_only', cs.dataclass_args_schema('A', [f('a', i), f('b', s, init_only=True), f('c', d(i, default=7), init_only=True)], collect_init_only=True), [{'a': 1, 'b': 'x'}, {'a': 1, 'b': 'x', 'c': 2}, {'a': 1}])
one('init=False', cs.dataclass_args_schema('A', [f('a', i), f('b', d(s, default='B'), init=False)]), [{'a': 1}, {'a': 1, 'b': 'x'}, ArgsKwargs((), {'a': 1, 'b': 'x'})])
one('init=False with extra', cs.dataclass_args_schema('A', [f('a', i), f('b', s, init=False)], extra_behavior='allow'), [{'a': 1}, {'a': 1, 'b': 'x'}])
for extra in 'allow', 'forbid', 'ignore':
    one(f'extra {extra}', cs.dataclass_args_schema('A', [f('a', i)], extra_behavior=extra), [{'a': 1, 'c': 2}, ArgsKwargs((), {'a': 1, 'c': 2})], ['{"a": 1, "c": 2}'])
    one(f'extra {extra} in the config', cs.dataclass_args_schema('A', [f('a', i)]), [{'a': 1, 'c': 2}], config={'extra_fields_behavior': extra})
al = [f('a', i, validation_alias='A'), f('b', i, validation_alias=[['x', 0], ['y']])]
one('aliases', cs.dataclass_args_schema('A', al, extra_behavior='forbid'), [{'A': 1, 'x': [2]}, {'a': 1, 'b': 2}, {'A': 'u', 'y': 'v'}])
one('aliases, by_name', cs.dataclass_args_schema('A', al), [{'a': 1, 'b': 2}, {'A': 1, 'b': 'x'}], by_name=True)
one('defaults that take data', cs.dataclass_args_schema('A', [f('a', i), f('b', d(i, default_factory=lambda x: x['a'] * 2, default_factory_takes_data=True))]), [{'a': 4}, {'a': 'x'}])

schema = cs.dataclass_schema(A, args, ['a', 'b'])
a, sub, other = once('A(1)', lambda: A(1)), once('SubA(1)', lambda: SubA(1)), once('Other()', Other)
wrong = once("A('77')", lambda: A('77'))
check('dataclass', schema, inputs[:6] + [a, sub, wrong, other, 1, A], js, [{'a': '1'}])
for revalidate in 'always', 'never', 'subclass-instances':
    one(f'revalidate_instances={revalidate}', cs.dataclass_schema(A, args, ['a', 'b'], revalidate_instances=revalidate), [a, sub, wrong, once("SubA('5')", lambda: SubA('5'))])
one('revalidate in the config', schema, [wrong], config={'revalidate_instances': 'always'})
one('strict in the schema', cs.dataclass_schema(A, args, ['a', 'b'], strict=True), [a, sub, {'a': 1}, wrong], ['{"a": 1}', '{"a": "1"}'])
one('cls_name', cs.dataclass_schema(A, args, ['a', 'b'], cls_name='Name'), [1])
one('from_attributes', schema, [other, a], config={'from_attributes': True})
one('config of the dataclass', cs.dataclass_schema(A, args, ['a', 'b'], config={'extra_fields_behavior': 'forbid', 'title': 'T'}), [{'a': 1, 'c': 1}])
one('extra allow', cs.dataclass_schema(A, cs.dataclass_args_schema('A', [f('a', i)], extra_behavior='allow'), ['a']), [{'a': 1, 'c': 1}])
slots = cs.dataclass_args_schema('Slots', [f('a', i), f('b', d(s, default='B'))])
one('slots', cs.dataclass_schema(Slots, slots, ['a', 'b'], slots=True), [{'a': 1}, once('Slots(1)', lambda: Slots(1)), {}])


@dataclasses.dataclass
class Post:
    a: int
    b: dataclasses.InitVar[str]

    def __post_init__(self, *args):
        self.seen = args
        if self.a == 13:
            raise ValueError('thirteen')
        if self.a == 14:
            raise RuntimeError('fourteen')


post = cs.dataclass_args_schema('Post', [f('a', i), f('b', s, init_only=True)], collect_init_only=True)
one('post_init', cs.dataclass_schema(Post, post, ['a'], post_init=True), [{'a': 1, 'b': 'x'}, {'a': 13, 'b': 'x'}, {'a': 14, 'b': 'x'}, {'a': 1}], ['{"a": 1, "b": "x"}'])
one('no post_init', cs.dataclass_schema(A, args, ['a', 'b'], post_init=False), [{'a': 1}])

title('self_instance')
v = SchemaValidator(schema)
m = object.__new__(A)
print(v.validate_python(ArgsKwargs((1,), {'b': 'q'}), self_instance=m) is m, show(m))
say('wrong', v.validate_python, {'a': 'x'}, self_instance=object.__new__(A))

title('validate_assignment')
v = SchemaValidator(cs.dataclass_schema(A, cs.dataclass_args_schema('A', [f('a', i), f('b', s, frozen=True)]), ['a', 'b']))
for name, value in ('a', '5'), ('a', 'x'), ('b', 'y'), ('c', 1):
    m = A(1, 'x')
    say(f'  {name} = {value!r}', v.validate_assignment, m, name, value)
    print('   ', show(m))
v = SchemaValidator(cs.dataclass_schema(A, args, ['a', 'b'], frozen=True))
say('  frozen', v.validate_assignment, A(1), 'a', 2)
v = SchemaValidator(cs.dataclass_schema(Slots, slots, ['a', 'b'], slots=True))
say('  slots', v.validate_assignment, Slots(1), 'a', '2')
v = SchemaValidator(args)
say('  args', v.validate_assignment, {'a': 1, 'b': 'x'}, 'a', '2')
say('  args, not a dict', v.validate_assignment, 1, 'a', '2')
schemas(
    'wrong schemas',
    {'type': 'dataclass'},
    {'type': 'dataclass', 'cls': A},
    {'type': 'dataclass', 'cls': A, 'schema': args},
    {'type': 'dataclass', 'cls': 'A', 'schema': args, 'fields': ['a']},
    {'type': 'dataclass-args'},
    {'type': 'dataclass-args', 'dataclass_name': 'A'},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [{'type': 'dataclass-field'}]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [{'type': 'dataclass-field', 'name': 'a'}]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [f('a', {'type': 'x'})]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [f('a', d(i, default=1), kw_only=False), f('b', i, kw_only=False)]},
    {'type': 'dataclass-args', 'dataclass_name': 'A', 'fields': [], 'extra_behavior': 'x'},
)
