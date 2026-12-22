import pydantic_core
from pydantic_core import _pydantic_core as m

from oraclelib import *

title('names')
print(sorted(pydantic_core.__all__))
print(pydantic_core.__version__, m.__version__, m._recursion_limit)
print(sorted(n for n in dir(m) if not n.startswith('_')))
title('classes')
for n in sorted(dir(m)):
    c = getattr(m, n)
    if isinstance(c, type):
        print(n, c.__module__, c.__qualname__, c.__mro__[1:-1], 'final' if not c.__flags__ & (1 << 10) else 'can be a base')
        print('  ', sorted(k for k in vars(c) if not k.startswith('__')))
    elif callable(c):
        print(n, c.__module__, getattr(c, '__text_signature__', None))
title('text signatures')
for c in SchemaValidator, SchemaSerializer, m.Url, m.MultiHostUrl, ArgsKwargs, Some, PydanticCustomError, PydanticKnownError, ValidationError, m.TzInfo:
    print(c.__name__, c.__text_signature__)
    for k in sorted(vars(c)):
        x = vars(c)[k]
        if not k.startswith('_') and getattr(x, '__text_signature__', None):
            print('  ', k, x.__text_signature__)
title('undefined')
u = PydanticUndefined
import copy
import pickle

print(repr(u), str(u), type(u).__name__, copy.copy(u) is u, copy.deepcopy(u) is u, pickle.loads(pickle.dumps(u)) is u, bool(u), u == u)
say('PydanticUndefinedType()', type(u))
title('Some')
x = SchemaValidator(cs.with_default_schema(cs.int_schema(), default=5)).get_default_value()
print(x, repr(x), x.value, Some.__match_args__, x == x)
say('hash', lambda: isinstance(hash(x), int))
title('subclassing')
for c in SchemaValidator, SchemaSerializer, m.Url, m.MultiHostUrl, ArgsKwargs, Some, PydanticCustomError, PydanticKnownError, ValidationError, SchemaError, PydanticOmit, PydanticUseDefault, PydanticSerializationError, PydanticSerializationUnexpectedValue, type(u), m.TzInfo:
    say(c.__name__, lambda: type('Sub', (c,), {}))

title('gather_schemas_for_cleaning')
gather = m._schema_gather.gather_schemas_for_cleaning
i, ref = cs.int_schema(), cs.definition_reference_schema
print(show(gather(i, {})))
print(show(gather(cs.list_schema(ref('a')), {'a': cs.int_schema(ref='a')})))
print(show(gather(cs.tuple_positional_schema([ref('a'), ref('a'), ref('b')]), {'a': cs.int_schema(ref='a'), 'b': cs.list_schema(ref('a'), ref='b')})))
print(show(gather(ref('r'), {'r': cs.nullable_schema(ref('r'), ref='r')})))
print(show(gather(cs.str_schema(metadata={'pydantic_internal_union_discriminator': 'k'}), {})))
say('a missing definition', gather, ref('x'), {})
say('its attribute', lambda: next(e.schema_reference for e in [m._schema_gather.MissingDefinitionError('q')]))
say('no schema', gather, 1, {})
say('no type', gather, {}, {})
