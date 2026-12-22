# The module pydantic_core._pydantic_core: its names, classes and constants.
import importlib.metadata
import importlib.resources
import sys

import pydantic_core
from pydantic_core import _pydantic_core as m
from pydantic_core import core_schema

print(m.__name__, repr(m.__doc__), m.__package__, m is sys.modules['pydantic_core._pydantic_core'])
print(m.__all__)
print(sorted(n for n in vars(m) if not n.startswith('__')))
print(m.__version__, m.build_profile, m.build_info, m._recursion_limit)
for name in m.__all__:
    v = getattr(m, name)
    if isinstance(v, type):
        print(name, v, v.__name__, v.__qualname__, v.__module__, [b.__name__ for b in v.__mro__], repr(v.__doc__))
        print(' ', v.__flags__ & (1 << 10) != 0, v.__flags__ & (1 << 9) != 0, v.__flags__ & (1 << 8) != 0, v.__dictoffset__ != 0)
        try:
            type('Sub', (v,), {})
        except TypeError as e:
            print('  TypeError:', e)
        else:
            print('  can be subclassed')
        v.some_name = 1
        del v.some_name
    elif callable(v):
        print(name, v, v.__name__, v.__module__, v.__self__ is m)
print(type(m.PydanticUndefined) is m.PydanticUndefinedType, pydantic_core.PydanticUndefined is m.PydanticUndefined)

g = m._schema_gather
print(g, g.__name__, repr(g.__doc__), g.__all__, g.__spec__, g.__loader__, sorted(n for n in vars(g) if not n.startswith('__')))
e = g.MissingDefinitionError
print(e, e.__name__, e.__module__, [b.__name__ for b in e.__mro__])
print('pydantic_core._pydantic_core._schema_gather' in sys.modules)

print(core_schema.any_schema(), pydantic_core.MISSING, len(pydantic_core.__all__))
print(importlib.metadata.version('pydantic_core'), importlib.metadata.version('Pydantic-Core'))
d = importlib.metadata.distribution('pydantic-core')
print(d.name, d.version, d.requires, d.metadata['License-Expression'], d.metadata['Requires-Python'])
print(sum(d.name == 'pydantic_core' for d in importlib.metadata.distributions()))
print(sum(d.name == 'pydantic_core' for d in importlib.metadata.distributions(path=[])))
print(importlib.resources.files('pydantic_core').joinpath('py.typed').is_file())
print(pydantic_core.__spec__.name, pydantic_core.__spec__.parent, len(pydantic_core.__path__), pydantic_core.__file__.endswith('__init__.py'))
