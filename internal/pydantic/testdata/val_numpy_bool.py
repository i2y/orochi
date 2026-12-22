# Where the module takes a bool it takes one of NumPy too, which it knows by
# the name and the module of the class: here with classes that have these names.
import warnings

from pydantic_core import SchemaSerializer, SchemaValidator, to_json

warnings.simplefilter('error')


def show(name, f, *args, **kwargs):
    try:
        print(name, f(*args, **kwargs))
    except Exception as e:
        print(name, type(e).__name__, e)


def fails(self):
    raise KeyError('bool')


def strict_int(strict):
    return SchemaValidator({'type': 'int', 'strict': strict}).isinstance_python('1')


for module in 'numpy', 'numpy.x', 'other':
    for name in 'bool', 'bool_', 'int64':
        for what, methods in {
            'no __bool__': {}, 'true': {'__bool__': lambda self: True}, 'false': {'__bool__': lambda self: False}, 'fails': {'__bool__': fails},
            'only __len__': {'__len__': lambda self: 3},
        }.items():
            x = type(name, (), {'__module__': module, '__repr__': lambda self: 'x', **methods})()
            n = f'{module}.{name} {what}:'
            show(n, strict_int, x)
            show(n, SchemaValidator({'type': 'bool'}).isinstance_python, x)
            show(n, SchemaValidator({'type': 'int'}).isinstance_python, '1', strict=x)
            show(n, SchemaSerializer({'type': 'bool'}).to_json, x, warnings=False)
            show(n, SchemaSerializer({'type': 'int'}).to_json, 'a', warnings=x)
            show(n, to_json, [None], by_alias=x)


class numpy_bool:
    __module__ = 'numpy'
    __bool__ = lambda self: True


numpy_bool.__name__ = 'bool'
show('renamed', strict_int, numpy_bool())
numpy_bool.__module__ = 5
show('no module', strict_int, numpy_bool())
