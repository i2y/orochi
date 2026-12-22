"""The validator generator and the ValidatorIterator that it returns."""

from oraclelib import *

b = cs.bool_schema()


class Loud:
    """An iterator that prints when it is asked."""

    def __init__(self, *items):
        self.items = list(items)

    def __iter__(self):
        print('      iter')
        return self

    def __next__(self):
        if not self.items:
            print('      end')
            raise StopIteration
        x = self.items.pop(0)
        print('      next', show(x))
        if isinstance(x, Exception):
            raise x
        return x


class BadIter:
    def __iter__(self):
        raise ValueError('no iter')


class NotIter:
    def __iter__(self):
        return 5


def errors(e):
    for i in e.errors(include_url=False):
        print('     ', i['type'], i['loc'], repr(i['msg']), show(i.get('input')), show(i.get('ctx')))


def steps(it, most=12):
    """Takes what the iterator gives, also after an error and after the end."""
    ends = 0
    for _ in range(most):
        try:
            print('    ->', show(next(it)), it.index)
        except StopIteration:
            print('    end', it.index)
            ends += 1
            if ends == 2:
                break
        except ValidationError as e:
            print('    ValidationError', e.title, it.index)
            errors(e)
        except Exception as e:
            print('    raises', type(e).__name__, e, it.index)


def run(v, f, x, **options):
    try:
        it = f(x, **options)
    except ValidationError as e:
        print('    refused:', e.title)
        errors(e)
        return
    except Exception as e:
        print('    raises', type(e).__name__, e)
        return
    print('   ', type(it).__name__, it.index, iter(it) is it, repr(it) == str(it))
    steps(it)


def inputs():
    yield 'list', [True, 'x', 0, None]
    yield 'empty', []
    yield 'tuple', (1, 0, 1)
    yield 'str', 'ab'
    yield 'bytes', b'ab'
    yield 'int', 5
    yield 'None', None
    yield 'dict', {True: 1, 'x': 2}
    yield 'loud', Loud(True, 'x', False)
    yield 'loud raises', Loud(True, ValueError('v'), False)
    yield 'no iter', BadIter()
    yield 'bad iter', NotIter()
    yield 'generator', (i for i in (1, 'y', 0))
    yield 'range', range(3)


for title_, schema in {
    'any': cs.generator_schema(),
    'any_schema': cs.generator_schema(cs.any_schema()),
    'bool': cs.generator_schema(b),
    'min 2': cs.generator_schema(b, min_length=2),
    'max 2': cs.generator_schema(b, max_length=2),
    'any max 0': cs.generator_schema(max_length=0),
    'any min 9 max 1': cs.generator_schema(min_length=9, max_length=1),
    'list of bool': cs.generator_schema(cs.list_schema(b)),
}.items():
    title(title_)
    v = SchemaValidator(schema)
    print(v.title)
    print(repr(v))
    for name, x in inputs():
        print('  py', name)
        run(v, v.validate_python, x)
        print('  strict', name)
        run(v, v.validate_python, dict(inputs())[name], strict=True)
    for x in '[true, "x", 1, null]', '[]', '"ab"', '{"a": 1}', '1', '[[true], ["x", 1]]':
        print('  json', x)
        run(v, v.validate_json, x)
    print('  json partial')
    run(v, v.validate_json, '[true, "x', allow_partial=True)
    for x in ['true', 'x'], 'x', ('true',), {'a': 'b'}:
        print('  strings', show(x))
        run(v, v.validate_strings, x)

title('config')
for config in {'hide_input_in_errors': True}, {'validation_error_cause': True}, {'strict': True}, {'title': 'T'}:
    v = SchemaValidator(cs.generator_schema(b, max_length=1), config=config)
    it = v.validate_python(['x', 1])
    for _ in range(2):
        try:
            print(next(it))
        except ValidationError as e:
            print(config, str(e).split('    For')[0])

title('the options of the call')
v = SchemaValidator(cs.generator_schema(b))
steps(v.validate_python([1, True], strict=True))
steps(v.validate_json('[1, true]', strict=True))

title('an iterator in a list')
v = SchemaValidator(cs.list_schema(cs.generator_schema(b, min_length=1)))
for it in v.validate_python([[1, 'x'], []]):
    print(repr(it))
    steps(it)

title('the iterator is asked while it works')
box = []


class Again:
    def __iter__(self):
        return self

    def __next__(self):
        for f in (lambda: next(box[0]), lambda: iter(box[0]), lambda: box[0].index, lambda: repr(box[0])):
            try:
                print('   ', f())
            except RuntimeError as e:
                print('   ', type(e).__name__, e)
        return 1


box.append(SchemaValidator(cs.generator_schema(b)).validate_python(Again()))
print(next(box[0]), next(box[0]), box[0].index)

title('the list changes')
x = [1, 0]
it = SchemaValidator(cs.generator_schema(b)).validate_python(x)
print(next(it))
x.append(1)
steps(it)
x = [1, 0, 1]
it = SchemaValidator(cs.generator_schema()).validate_python(x)
print(next(it))
x.clear()
steps(it)
