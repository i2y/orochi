"""Validators and inputs that change what is being validated, and data that contains itself."""

from collections import namedtuple
from dataclasses import dataclass

from oraclelib import *

a, i = cs.any_schema(), cs.int_schema()
tf, df, nf = cs.typed_dict_field, cs.dataclass_field, cs.named_tuple_field


def calls(fn):
    return cs.with_info_plain_validator_function(fn)


@dataclass
class A:
    a: object
    b: object = 0


P = namedtuple('P', 'a b')


def kinds(first, second):
    yield 'typed-dict', cs.typed_dict_schema({'a': tf(first), 'b': tf(second)}, extra_behavior='allow')
    yield 'dataclass', cs.dataclass_schema(A, cs.dataclass_args_schema('A', [df('a', first), df('b', second)]), ['a', 'b'])
    yield 'dataclass-args', cs.dataclass_args_schema('A', [df('a', first), df('b', second)], extra_behavior='allow')
    yield 'named-tuple', cs.named_tuple_schema(P, [nf('a', first), nf('b', second)])


title('a validator that changes info.data')


def clears(v, info):
    if info.data is not None:
        info.data.clear()
    return v


def adds(v, info):
    if info.data is not None:
        info.data['z'] = info.data['a'] = 'added'
    return v


kept = []


def keeps(v, info):
    kept.append(info.data)
    return v


for fn in clears, adds, keeps:
    for kind, schema in kinds(a, calls(fn)):
        r = outcome(SchemaValidator(schema).validate_python, {'a': 1, 'b': 2})
        print(kind, fn.__name__, r, show(kept.pop()) if kept else '')

title('a validator that changes the input')
for change in (lambda d: d.pop('b'), lambda d: d.update(b='new'), lambda d: d.update(b=7, a='again'), lambda d: d.clear()):
    given = {}

    def fn(v, info):
        change(given)
        return v

    for kind, schema in kinds(calls(fn), i):
        given.clear()
        given.update(a=1, b=2)
        say(kind, SchemaValidator(schema).validate_python, given)

title('a validator that changes the list of the input')
for change in (lambda x: x.pop(), lambda x: x.append(3), lambda x: x.clear()):
    given = []

    def fn(v, info):
        change(given)
        return v

    given[:] = [1, 2]
    say('named-tuple', SchemaValidator(cs.named_tuple_schema(P, [nf('a', calls(fn)), nf('b', i)])).validate_python, given)

title('a validator that uses the same validator')
for kind, schema in kinds(a, calls(lambda v, info: outcome(again.validate_python, {'a': v, 'b': v - 1}) if v else 'end')):
    again = SchemaValidator(schema)
    say(kind, again.validate_python, {'a': 0, 'b': 2})

title('data that contains itself')


def recursive(kind):
    ref = cs.nullable_schema(cs.definition_reference_schema('r'))
    schema = dict(kinds(ref, a))[kind]
    return SchemaValidator(cs.definitions_schema(cs.definition_reference_schema('r'), [{**schema, 'ref': 'r'}]))


for kind in 'typed-dict', 'dataclass', 'dataclass-args', 'named-tuple':
    v = recursive(kind)
    x = {'b': 1}
    x['a'] = x
    try:
        v.validate_python(x)
    except ValidationError as e:
        print(kind, [(m['type'], m['loc'], m['msg']) for m in e.errors(include_url=False, include_input=False)])
    x = {'a': None, 'b': 0}
    for n in range(50):
        x = {'a': x, 'b': n}
    r, n = v.validate_python(x), 0
    while r is not None:
        r, n = r[0]['a'] if kind == 'dataclass-args' else r['a'] if kind == 'typed-dict' else r.a, n + 1
    print(kind, n)
    text_ = '{"b":1,"a":' * 100 + 'null' + '}' * 100
    say(f'{kind} json', lambda t: len(repr(v.validate_json(t))) > 1000, text_)
x = [None, 1]
x[0] = x
try:
    recursive('named-tuple').validate_python(x)
except ValidationError as e:
    print([(m['type'], m['loc'], m['msg']) for m in e.errors(include_url=False, include_input=False)])
