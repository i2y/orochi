import copy
import pickle

from oraclelib import *


def use(schema, x, config=None):
    """Reads a validated generator to its end or to its first error."""
    try:
        g = SchemaValidator(schema, config).validate_python(x)
    except Exception as e:
        return outcome(lambda: (_ for _ in ()).throw(e))
    out = []
    while True:
        try:
            out.append(show(next(g)))
        except StopIteration:
            return ', '.join(out) + f' end, index {g.index}'
        except ValidationError as e:
            out.append('[' + '; '.join(error(i) for i in e.errors(include_url=False, include_input=True)) + ']')
        except Exception as e:
            out.append(f'{type(e).__name__}({e})')
        if len(out) > 12:
            return ', '.join(out) + ' ...'


def broken():
    yield 1
    raise RuntimeError('in the middle')


g = cs.generator_schema(cs.int_schema())
for label, x in ('list', [1, '2']), ('wrong item', [1, 'x', 3]), ('tuple', (1,)), ('set', {1}), ('dict', {1: 2}), ('str', '12'), ('bytes', b'12'), ('int', 1), ('None', None), ('generator', (i for i in '123')), ('broken', broken()), ('range', range(3)):
    print(label, '->', use(g, x))
for label, schema in ('min_length=2', cs.generator_schema(cs.int_schema(), min_length=2)), ('max_length=2', cs.generator_schema(cs.int_schema(), max_length=2)), ('min 3 max 1', cs.generator_schema(min_length=3, max_length=1)):
    for x in [], [1], [1, 2], [1, 2, 3], ['x', 'y', 'z']:
        print(label, x, '->', use(schema, x))
print('no items_schema ->', use(cs.generator_schema(), [1, 'x', None]))
print('nested ->', outcome(lambda: [list(i) for i in SchemaValidator(cs.list_schema(g)).validate_python([[1], ['2']])]))

title('strict, JSON and strings')
for label, f in ('strict', lambda: list(SchemaValidator(g).validate_python([1], strict=True))), ('strict str', lambda: list(SchemaValidator(g).validate_python(['1'], strict=True))), ('json', lambda: list(SchemaValidator(g).validate_json('[1, "2"]'))), ('json object', lambda: list(SchemaValidator(g).validate_json('{"1": 2}'))), ('json wrong', lambda: list(SchemaValidator(g).validate_json('[1, "x"]'))), ('strings', lambda: list(SchemaValidator(g).validate_strings(['1', '2']))):
    say(label, f)

title('the object')
v = SchemaValidator(cs.generator_schema(cs.int_schema()))
x = v.validate_python([1, 2, 3])
print(type(x).__name__, repr(x).partition(', schema')[0], iter(x) is x, x.index, next(x), x.index)
say('copy', copy.copy, x)
say('pickle', pickle.dumps, x)
say('len', len, x)
v = SchemaValidator(cs.generator_schema(cs.no_info_plain_validator_function(lambda i: i + 1)))
print(list(v.validate_python(range(3))))


def info(i, inf):
    return i, inf.mode, inf.context, inf.config, inf.data if inf.field_name else None


v = SchemaValidator(cs.generator_schema(cs.with_info_plain_validator_function(info)), {'title': 'T', 'strict': True})
print(list(v.validate_python([1], context={'c': 1})))
print(list(v.validate_json('[1]')))
schemas('wrong schemas', {'type': 'generator', 'items_schema': 1}, {'type': 'generator', 'min_length': 'x'})
