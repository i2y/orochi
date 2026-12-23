# The validator "default": where the default comes from, when it is validated and copied, and the locations of its errors.
import collections

from oraclelib import *

i, s, d, f = cs.int_schema(), cs.str_schema(), cs.with_default_schema, cs.model_field


def td(**fields):
    return cs.typed_dict_schema({k: cs.typed_dict_field(x, required=False) for k, x in fields.items()})


title('locations of the errors of a default')
one('model fields', cs.model_fields_schema({'a': f(d(i, default='x', validate_default=True)), 'b': f(d(i, default=1))}), [{}, {'a': 'y'}, {'b': 'z'}])
one('typed dict', td(a=d(i, default='x', validate_default=True), b=d(i, default=2)), [{}, {'a': 1}, {'a': 'y'}])
one('nested', cs.model_fields_schema({'a': f(d(cs.list_schema(i), default=['x', 1, 'y'], validate_default=True))}), [{}])
one('tuple', cs.tuple_positional_schema([i, d(i, default='x', validate_default=True)]), [(1,), (1, 2), (1, 'y')])
one('arguments', cs.arguments_schema([cs.arguments_parameter('a', d(i, default='x', validate_default=True))]), [ArgsKwargs(()), ArgsKwargs((), {'a': 1})])
one('on_error of a wrong default', cs.model_fields_schema({'a': f(d(i, default='x', validate_default=True, on_error='default'))}), [{}, {'a': 'y'}, {'a': 1}])
one('omitted field', td(a=d(i, on_error='omit'), b=i), [{'a': 'x', 'b': 1}, {'b': 1}])

title('a factory that takes the data')
seen = []


def factory(data):
    seen.append(show(data))
    return len(data)


schema = cs.model_fields_schema({'a': f(i), 'b': f(d(i, default_factory=factory, default_factory_takes_data=True)), 'c': f(d(i, default_factory=factory, default_factory_takes_data=True))})
one('model fields', schema, [{'a': 1}, {'a': 'x'}, {'a': 1, 'b': 'x'}, {'a': 1, 'b': 5}, {'b': 5, 'c': 6}, {}])
print(seen)
one('a failure in an outer model does not count', cs.model_fields_schema({'z': f(i), 'inner': f(schema)}), [{'z': 'x', 'inner': {'a': 1}}, {'z': 1, 'inner': {'a': 'x'}}])
one('a missing key of the data', cs.model_fields_schema({'a': f(i), 'b': f(d(i, default_factory=lambda data: data['nope'], default_factory_takes_data=True))}), [{'a': 1}])
one('a factory with the wrong number of arguments', cs.model_fields_schema({'b': f(d(i, default_factory=lambda: 1, default_factory_takes_data=True))}), [{}])
one('without the data', cs.model_fields_schema({'b': f(d(i, default_factory=lambda x: 1))}), [{}])
one('takes_data for a default that is no factory', d(i, default=5, default_factory_takes_data=True), [PydanticUndefined])
one('wrong result, validated', cs.model_fields_schema({'b': f(d(i, default_factory=lambda: 'x', validate_default=True))}), [{}])
one('wrong result, not validated', cs.model_fields_schema({'b': f(d(i, default_factory=lambda: 'x'))}), [{}])


def omits():
    raise PydanticOmit


one('omit from a factory', cs.model_fields_schema({'b': f(d(i, default_factory=omits))}), [{}])

title('None is a default')
one('None', d(cs.nullable_schema(i), default=None), [PydanticUndefined, 'x', None])
print(SchemaValidator(d(i, default=None)).get_default_value(), SchemaValidator(d(i)).get_default_value(), SchemaValidator(i).get_default_value())
print(SchemaValidator(d(i, default=PydanticUndefined)).get_default_value())

title('defaults in defaults')
inner = d(i, default=1)
for name, schema in {
    'outer without': d(inner),
    'outer with': d(inner, default=2),
    'nullable': cs.nullable_schema(inner),
    'chain': cs.chain_schema([inner, i]),
    'function after': cs.no_info_after_validator_function(lambda v: v + 1, inner),
    'function wrap': cs.no_info_wrap_validator_function(lambda v, h: h(v), inner),
    'function before': cs.no_info_before_validator_function(lambda v: v, inner),
    'reference': cs.definitions_schema(cs.definition_reference_schema('x'), [d(i, default=1, ref='x')]),
    'model field': cs.model_fields_schema({'a': f(inner)}),
}.items():
    v = SchemaValidator(schema)
    print(f'  {name}: {outcome(v.get_default_value)}')
    if name != 'outer without':  # the original panics
        print(f'    PydanticUndefined -> {outcome(v.validate_python, PydanticUndefined)}')

title('copies')


class Hashable:
    def __init__(self):
        self.items = []

    def __repr__(self):
        return f'Hashable({self.items})'


class Unhashable(Hashable):
    __hash__ = None


class RaisesInHash(Hashable):
    def __hash__(self):
        raise RuntimeError('from __hash__')


class Counts:
    __hash__ = None
    copies = 0

    def __deepcopy__(self, memo):
        Counts.copies += 1
        return self


for default in Hashable(), Unhashable(), RaisesInHash(), (1, []), frozenset({1}), collections.OrderedDict(a=[1]), bytearray(b'x'), {1: [2]}:
    v = SchemaValidator(d(cs.any_schema(), default=default))
    a, b = v.validate_python(PydanticUndefined), v.validate_python(PydanticUndefined)
    print(f'  {show(default)} {type(default).__name__}: copied {a is not default}, twice {a is not b}, {type(a) is type(default)}')
v = SchemaValidator(d(cs.any_schema(), default=Counts()))
for _ in range(3):
    v.validate_python(PydanticUndefined)
v.validate_python(1)
print('  copies:', Counts.copies)
v = SchemaValidator(cs.list_schema(d(i, default=[1], on_error='default')))
r = v.validate_python(['x', 'y'])
print(' ', r, r[0] is r[1])
made = []
v = SchemaValidator(d(cs.any_schema(), default_factory=lambda: made))
print('  the result of a factory is not copied:', v.validate_python(PydanticUndefined) is made)

title('strict')
check('on_error=default', d(i, default='made', on_error='default'), ['1', 1, 'x'], ['"1"', '1'], ['1', 'x'])
check('validate_default', d(i, default='5', validate_default=True), [PydanticUndefined, '1'])
one('strict int with a wrong default', d(cs.int_schema(strict=True), default='5', validate_default=True), [PydanticUndefined], ['1'], ['1'])
schemas(
    'wrong schemas',
    {'type': 'default', 'schema': i, 'on_error': 1},
    {'type': 'default', 'schema': i, 'default_factory': len, 'default_factory_takes_data': 1},
    {'type': 'default', 'schema': {'type': 'x'}, 'default': 1},
    {'type': 'default', 'schema': i, 'default': None, 'default_factory': None},
    classes=[SchemaValidator],
)
say('validate_default in the config', SchemaValidator, d(i, default=1), {'validate_default': 'x'})
