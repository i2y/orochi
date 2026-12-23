# Models and their fields in cases that are rare: JSON objects with keys that
# are there twice, many extra items, paths of aliases that share a part, wrong
# attributes of instances, functions around the validator of the fields, and
# inputs that change while they are validated.
import sys

sys.modules['pydantic'] = None
from pydantic_core import (
    PydanticCustomError, PydanticOmit, PydanticUndefined, PydanticUseDefault, SchemaError, SchemaValidator,
    ValidationError, core_schema as cs)

SLOTS = '__dict__', '__pydantic_fields_set__', '__pydantic_extra__', '__pydantic_private__'


class M:
    __slots__ = SLOTS

    def __repr__(self):
        out = [f'{k}={v!r}' for k, v in vars(self).items()]
        for name in SLOTS[1:]:
            v = getattr(self, name, 'unset')
            out.append(f'{name[11:]}={sorted(v, key=repr) if isinstance(v, set) else v!r}')
        return f'{type(self).__name__}({", ".join(out)})'


class Sub(M):
    pass


def show(e):
    if isinstance(e, ValidationError):
        return f'{e.title}: ' + '; '.join(
            f"{'.'.join(map(str, x['loc']))} {x['type']} {x['msg']!r} {x['input']!r}" for x in e.errors(include_url=False))
    return f'{type(e).__name__}: {e}'


def say(name, f, *args, **kwargs):
    try:
        r = repr(f(*args, **kwargs))
    except BaseException as e:
        r = '! ' + show(e)
    print(f'{name}: {r}')


def title(text):
    print(f'== {text}')


f, i, s = cs.model_field, cs.int_schema(), cs.str_schema()


def model(fields, cls=M, model_args={}, **kwargs):
    return SchemaValidator(cs.model_schema(cls, cs.model_fields_schema(fields, **kwargs), **model_args))


title('JSON objects with a key more than once')
for extra in 'ignore', 'forbid', 'allow':
    v = model({'a': f(i), 'b': f(i, validation_alias='x')}, extra_behavior=extra)
    for text in ('{"a": 1, "a": 2, "x": 3}', '{"a": "q", "a": 2, "x": 3}', '{"a": 2, "a": "q", "x": 3, "x": 4}',
                 '{"a": 1, "x": 1, "z": 1, "z": 2}', '{"z": 1, "a": 1, "y": 0, "x": 1, "z": [2]}', '{"a": 1, "x": 1, "\\u0061": 5}',
                 '{"a": 1, "x": 1, "": 5}', '{"a": 1, "x": 1, "\U0001f600": 5, "\\ud83d\\ude00": 6}'):
        say(f'{extra} {text}', v.validate_json, text)

title('many extra items')
for n in 3, 15, 16, 17, 40:
    v = model({'a': f(i)}, extra_behavior='allow')
    text = '{' + ', '.join(f'"k{j}": {j}' for j in range(n)) + ', "a": 1, ' + ', '.join(f'"k{j}": {-j}' for j in range(0, n, 3)) + '}'
    say(f'JSON {n}', v.validate_json, text)
    say(f'Python {n}', v.validate_python, {'a': 1, **{f'k{j}': j for j in range(n)}})
    say(f'forbidden {n}', model({'a': f(i)}, extra_behavior='forbid').validate_json, text)
v = model({'a': f(i)}, extra_behavior='allow', extras_schema=i, extras_keys_schema=cs.str_schema(max_length=3))
for x in {'a': 1, 'k': '2'}, {'a': 1, 'k': 'x', 'long key': 1}, {'a': 1, 5: 1}, {'a': 1, b'k': 1}, {'a': 1, '\ud800': 1}:
    say(f'schemas of extra items {x!r}', v.validate_python, x)
say('in JSON', v.validate_json, '{"a": 1, "k": "2", "long key": 1, "q": "x"}')

title('paths of aliases')
v = model({
    'a': f(i, validation_alias=['p', 'q', 0]), 'b': f(i, validation_alias=[['p', 'q', 1], ['p', 'r'], ['b2']]),
    'c': f(i, validation_alias=[['p', 'q', -1], ['c']]), 'd': f(i, validation_alias=['p', 's', 't'])}, extra_behavior='allow')
for text in ('{"p": {"q": [1, 2, 3], "s": {"t": 4}}}', '{"p": {"q": [1], "r": 5, "s": {"t": 4}}}',
             '{"p": {"q": [], "s": {}}, "b2": 7, "c": 8}', '{"p": 1}', '{"p": {"q": {"0": 1}}, "c": 1}', '{"p": {"q": "xyz"}}',
             '{"p": {"q": [1, 2]}, "p": {"s": {"t": 1}}}', '{"p": {"s": {"t": 1}}, "p": {"q": [1, 2]}}',
             '{"p": {"q": [1, 2], "q": [3, 4], "s": {"t": 1, "t": 2}}}', '{"p": {"q": [[1], 2], "s": {"t": 1}}, "z": 1}'):
    say(text, v.validate_json, text)
    import json
    say('  the same in Python', v.validate_python, json.loads(text))
for by_alias, by_name in (None, None), (True, False), (True, True), (False, True), (False, False):
    v2 = model({'a': f(i, validation_alias='A'), 'b': f(i, validation_alias=['B', 'c'])}, extra_behavior='forbid')
    for x in {'A': 1, 'B': {'c': 2}}, {'a': 1, 'b': 2}, {'A': 1, 'a': 3, 'B': {'c': 2}, 'b': 4}:
        say(f'by_alias={by_alias} by_name={by_name} {x}', v2.validate_python, x, by_alias=by_alias, by_name=by_name)
        say('  JSON', v2.validate_json, json.dumps(x), by_alias=by_alias, by_name=by_name)

title('keys that are a subclass of str')


class Str(str):
    def __hash__(self):
        return hash(str(self)) if self != 'odd' else 1

    def __repr__(self):
        return f'Str({str(self)!r})'


v = model({'a': f(i)}, extra_behavior='allow')
for x in {Str('a'): 1}, {Str('a'): 1, Str('b'): 2}, {'a': 1, Str('odd'): 2}:
    r = v.validate_python(x)
    print(r, [type(k).__name__ for k in r.__pydantic_extra__], [type(k).__name__ for k in vars(r)])

title('instances with wrong attributes')
for revalidate in 'never', 'always', 'subclass-instances':
    v = model({'a': f(i)}, extra_behavior='allow', model_args={'revalidate_instances': revalidate})
    for cls in M, Sub:
        for extra in 'missing', None, {}, {'z': 1}, {'a': 9}, 5, [('q', 1)]:
            for fields_set in 'missing', set(), {'a'}, {'a', 'z', 'more'}, 5, None:
                m = cls()
                m.a = '1'
                if extra != 'missing':
                    m.__pydantic_extra__ = extra
                if fields_set != 'missing':
                    m.__pydantic_fields_set__ = fields_set
                say(f'{revalidate} {cls.__name__} extra={extra} set={sorted(fields_set) if type(fields_set) is set else fields_set}', v.validate_python, m)
v = SchemaValidator(cs.model_schema(M, cs.model_fields_schema({'a': f(i)}), revalidate_instances='always'))


class NoDict:
    __slots__ = SLOTS[1:]


class Lies(M):
    @property
    def __dict__(self):
        return 5


say('__dict__ is no dict', v.validate_python, Lies())
say('a class without __dict__', SchemaValidator(cs.model_schema(NoDict, cs.model_fields_schema({'a': f(i)}))).validate_python, {'a': 1})

title('functions around the validator of the fields')
RESULTS = {
    'as it is': lambda r: r, 'a list': lambda r: list(r), 'two': lambda r: r[:2], 'four': lambda r: r + (1,), 'a dict': lambda r: r[0],
    'None': lambda r: None, 'other types': lambda r: (1, 2, 3), 'a new dict': lambda r: ({'b': 2}, None, {'b'}),
}
for name, function in RESULTS.items():
    schema = cs.model_schema(M, cs.no_info_after_validator_function(function, cs.model_fields_schema({'a': f(i)})))
    say(f'after: {name}', SchemaValidator(schema).validate_python, {'a': '1'})
    m = M()
    m.a, m.__pydantic_fields_set__, m.__pydantic_extra__ = 1, {'a'}, None
    say('  assignment', SchemaValidator(schema).validate_assignment, m, 'a', '5')
    print('  ', m)
for kind in cs.no_info_wrap_validator_function(lambda x, h: h(x), cs.model_fields_schema({'a': f(i), 'b': f(i)})), \
        cs.no_info_before_validator_function(lambda x: x, cs.model_fields_schema({'a': f(i), 'b': f(i)})), \
        cs.definitions_schema(cs.definition_reference_schema('r'), [cs.model_fields_schema({'a': f(i), 'b': f(i)}, ref='r')]):
    v = SchemaValidator(cs.model_schema(M, kind))
    say(kind['type'], v.validate_python, {'a': 1, 'b': '2'})
    say('  errors', v.validate_python, {'a': 'x'})
    m = v.validate_python({'a': 1, 'b': 2})
    say('  assignment', v.validate_assignment, m, 'b', '7')
    say('  a wrong one', v.validate_assignment, m, 'b', 'x')
    say('  no such field', v.validate_assignment, m, 'c', 1)

title('PydanticOmit, PydanticUseDefault and errors in fields')


def raises(e):
    def function(x):
        raise e
    return cs.no_info_plain_validator_function(function)


ERRORS = (PydanticOmit(), PydanticUseDefault(), ValueError('v'), AssertionError('as'), AssertionError(), TypeError('t'),
          PydanticCustomError('cu', 'text {x}', {'x': 1}), KeyError('k'), RecursionError('deep'), StopIteration(1), KeyboardInterrupt('stop'))
for e in ERRORS:
    for name, schema in ('required', raises(e)), ('default', cs.with_default_schema(raises(e), default=5)), \
            ('omit', cs.with_default_schema(raises(e), default=5, on_error='omit')), ('use default', cs.with_default_schema(raises(e), default=5, on_error='default')):
        try:
            v = model({'a': f(schema), 'b': f(i)}, extra_behavior='allow')
        except SchemaError as x:
            print(x)
            continue
        say(f'{e!r} {name}', v.validate_python, {'a': 1, 'b': '2'})
        say('  JSON', v.validate_json, '{"a": 1, "b": "x"}')
    v = model({'b': f(i)}, extra_behavior='allow', extras_schema=raises(e))
    say(f'{e!r} in extra items', v.validate_python, {'b': 1, 'z': 1})

title('root models')
for name, schema in ('int', i), ('undefined', cs.any_schema()), ('default', cs.with_default_schema(i, default=3)), ('nullable', cs.nullable_schema(i)):
    v = SchemaValidator(cs.model_schema(M, schema, root_model=True, revalidate_instances='always'))
    for x in 5, '6', 'x', PydanticUndefined, None:
        say(f'{name} {x!r}', v.validate_python, x)
    say(f'{name} JSON', v.validate_json, '"7"')
    m = v.validate_python(5)
    say('  again', v.validate_python, m)
    say('  assignment', v.validate_assignment, m, 'root', '8')
    say('  of another name', v.validate_assignment, m, 'a', '8')
    m.root = 'x'
    say('  a wrong instance', v.validate_python, m)
    say('  one that was made without a value', v.validate_python, M())

title('__init__ of the class')


class Init(M):
    def __init__(self, **data):
        print('   __init__', data)
        if 'raise' in data:
            raise data['raise'] if isinstance(data['raise'], BaseException) else ValueError('from __init__')
        self.__validator__.validate_python(data, self_instance=self)


Init.__validator__ = v = model({'a': f(i)}, Init, {'custom_init': True})
say('Python', v.validate_python, {'a': 1})
say('JSON', v.validate_json, '{"a": 1}')
say('strings', v.validate_strings, {'a': '1'})
for x in {'a': 'x'}, {'raise': 1}, {'raise': PydanticOmit()}, {'raise': KeyError('k')}, 5, None, [], {1: 2}:
    say(f'{x!r}', v.validate_python, x)
say('JSON list', v.validate_json, '[1]')
say('JSON error', v.validate_json, '{"a": "x"}')
say('an instance', v.validate_python, Init(a=3))
say('self_instance', v.validate_python, {'a': 1}, self_instance=M())

title('post_init')


def post(self, context):
    print('   post_init', self, context)
    if self.a == 13:
        raise ValueError('13')
    if self.a == 14:
        raise KeyError('14')
    if self.a == 15:
        raise PydanticUseDefault()


M.post = post
v = model({'a': f(i)}, M, {'post_init': 'post'})
for x in 1, 13, 14, 15:
    say(f'{x}', v.validate_python, {'a': x}, context={'c': 1})
say('no such method', model({'a': f(i)}, M, {'post_init': 'nope'}).validate_python, {'a': 1})

title('assignment')
v = model({'a': f(i), 'b': f(s, frozen=True), 'c': f(cs.with_default_schema(i, default=1))}, extra_behavior='allow', extras_schema=i)
m = v.validate_python({'a': 1, 'b': 'x', 'z': 1})
for name, value in ('a', '2'), ('a', 'x'), ('b', 'y'), ('c', '3'), ('z', '4'), ('z', 'x'), ('new', '5'), ('', 1), ('\u00e9', 2):
    say(f'{name} = {value!r}', v.validate_assignment, m, name, value)
    print('  ', m)
say('a frozen model', model({'a': f(i)}, M, {'frozen': True}).validate_assignment, m, 'a', 1)
say('no instance', v.validate_assignment, {'a': 1, 'b': 'x'}, 'a', '2')
say('an int', v.validate_assignment, 5, 'a', '2')
say('without its attributes', v.validate_assignment, M(), 'a', '2')
say('the name is no str', v.validate_assignment, m, 5, '2')
for behavior in 'ignore', 'forbid':
    m = M()
    m.__dict__, m.__pydantic_fields_set__, m.__pydantic_extra__ = {'a': 1}, set(), None
    say(f'{behavior} a name that is no field', model({'a': f(i)}, extra_behavior=behavior).validate_assignment, m, 'z', 1)

title('from attributes')


class Obj:
    def __init__(self, **k):
        self.__dict__.update(k)

    def __repr__(self):
        return 'Obj()'


class Bad:
    a = 1

    @property
    def b(self):
        raise RuntimeError('from b')

    def __repr__(self):
        return 'Bad()'


v = model({'a': f(i), 'b': f(i, validation_alias=[['n', 'b'], ['b']])}, from_attributes=True, extra_behavior='allow')
for x in Obj(a='1', b=2), Obj(a=1, n=Obj(b='3'), z=1), Obj(a=1, n={'b': 4}), Obj(a=1), Bad(), M, 5, 'str', [1], (1, 2):
    say(f'{x!r}', v.validate_python, x)
say('forbid', model({'a': f(i)}, from_attributes=True, extra_behavior='forbid').validate_python, Obj(a='1', b=2))

title('an input that changes')
data = {'a': 1, 'b': 2, 'c': 3}


def clear(x):
    data.clear()
    return x


def grow(x):
    data.update({f'n{j}': j for j in range(50)})
    return x


for function in clear, grow:
    for extra in 'ignore', 'forbid':
        data = {'a': 1, 'b': 2}
        v = model({'a': f(cs.no_info_plain_validator_function(function)), 'b': f(i)}, extra_behavior=extra)
        try:
            v.validate_python(data)
            print(function.__name__, extra, 'valid')
        except ValidationError as e:
            print(function.__name__, extra, e.error_count(), e.errors(include_url=False)[0]['type'])


class Class(M):
    pass


def swap(x):
    Class.__slots__ = ()
    return x


m = Class()
m.a, m.__pydantic_fields_set__, m.__pydantic_extra__ = 1, {'a'}, None


def drop(x):
    m.__dict__.clear()
    del m.__pydantic_fields_set__
    return x


v = model({'a': f(cs.no_info_plain_validator_function(drop)), 'b': f(cs.with_default_schema(i, default=2))}, Class, {'revalidate_instances': 'always'})
say('an instance that is emptied', v.validate_python, m)

title('schemas')
for name, schema in {
    'no cls': {'type': 'model', 'schema': i}, 'cls is no class': cs.model_schema(5, i), 'no schema': {'type': 'model', 'cls': M},
    'fields is no dict': {'type': 'model-fields', 'fields': []}, 'a field without schema': cs.model_fields_schema({'a': {'type': 'model-field'}}),
    'a field with a wrong schema': cs.model_fields_schema({'a': f({'type': 'nope'})}), 'a key that is no str': cs.model_fields_schema({1: f(i)}),
    'extras_schema without allow': cs.model_fields_schema({}, extras_schema=i, extra_behavior='forbid'), 'extra_behavior': cs.model_fields_schema({}, extra_behavior='x'),
    'an empty alias': cs.model_fields_schema({'a': f(i, validation_alias=[])}), 'a path that starts with an int': cs.model_fields_schema({'a': f(i, validation_alias=[1])}),
    'an alias of a wrong type': cs.model_fields_schema({'a': f(i, validation_alias=5)}), 'revalidate': cs.model_schema(M, i, revalidate_instances='x'),
    'post_init': cs.model_schema(M, i, post_init=5), 'config': cs.model_schema(M, cs.model_fields_schema({'a': f(i)}), config={'title': 'T', 'strict': True}),
}.items():
    try:
        v = SchemaValidator(schema)
        print(name, v.title)
        say('  ', v.validate_python, {'a': '1'})
    except Exception as e:
        print(name, type(e).__name__, str(e))
v = SchemaValidator(cs.model_schema(M, cs.model_fields_schema({'a': f(i)}), generic_origin=Sub))
print(v.title)
say('generic_origin', v.validate_python, {'a': 'x'})
say('its instance', v.validate_python, Sub())
