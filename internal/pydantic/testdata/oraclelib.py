"""What the programs oracle_*.py share: they print what pydantic_core does, in a form that is the same in every run.

A program prints the same text with every hash seed, time zone, address and directory. So sets are printed sorted, addresses are cut out,
and instances are printed with their attributes.
"""

import collections
import dataclasses
import datetime
import decimal
import enum
import re
import types
import uuid
import warnings

from pydantic_core import (
    ArgsKwargs,
    PydanticCustomError,
    PydanticKnownError,
    PydanticOmit,
    PydanticSerializationError,
    PydanticSerializationUnexpectedValue,
    PydanticUndefined,
    PydanticUseDefault,
    SchemaError,
    SchemaSerializer,
    SchemaValidator,
    Some,
    ValidationError,
    core_schema as cs,
)

__all__ = '''
    ArgsKwargs PydanticCustomError PydanticKnownError PydanticOmit PydanticSerializationError PydanticSerializationUnexpectedValue
    PydanticUndefined PydanticUseDefault SchemaError SchemaSerializer SchemaValidator Some ValidationError cs
    Model both check error fresh make model named once one outcome say schemas ser show text title
'''.split()

ADDRESS = re.compile(r' at 0x[0-9a-fA-F]+')
PLAIN = (type(None), bool, int, float, complex, str, bytes, bytearray, decimal.Decimal, uuid.UUID, type(Ellipsis))
TIMES = (datetime.date, datetime.time, datetime.datetime, datetime.timedelta)


def text(s):
    """s without addresses."""
    return ADDRESS.sub(' at 0x..', s)


def show(v, depth=0):
    """A repr that names the type wherever repr() alone would hide it."""
    t = type(v)
    if depth > 12:
        return '<deep>'
    d = depth + 1
    if t in PLAIN or t in TIMES:
        return text(repr(v))
    if t is list:
        return '[' + ', '.join(show(x, d) for x in v) + ']'
    if t is tuple:
        return '(' + ', '.join(show(x, d) for x in v) + (',)' if len(v) == 1 else ')')
    if t is dict:
        return '{' + ', '.join(f'{show(k, d)}: {show(x, d)}' for k, x in v.items()) + '}'
    if t in (set, frozenset):
        return f'{t.__name__}{{' + ', '.join(sorted(show(x, d) for x in v)) + '}'
    if t is collections.deque:
        return f'deque({show(list(v), d)}, {v.maxlen})'
    if isinstance(v, enum.Enum):
        return f'{t.__name__}.{v.name}'
    if isinstance(v, type):
        return f'<class {v.__name__}>'
    if isinstance(v, types.FunctionType):
        return f'<function {v.__name__}>'
    if t is ArgsKwargs:
        return f'ArgsKwargs({show(v.args, d)}, {show(v.kwargs, d)})'
    if t is Some:
        return f'Some({show(v.value, d)})'
    if isinstance(v, BaseException):
        return f'{t.__name__}({text(str(v))!r})'
    if hasattr(t, '__pydantic_fields_set__'):
        return model(v, d)
    if dataclasses.is_dataclass(t):
        names = [f.name for f in dataclasses.fields(t)]
        more = [n for n in getattr(v, '__dict__', ()) if n not in names]
        return f'{t.__name__}(' + ', '.join(f'{n}={show(getattr(v, n, "<unset>"), d)}' for n in names + more) + ')'
    if isinstance(v, dict):
        return f'{t.__name__}{{' + ', '.join(f'{show(k, d)}: {show(x, d)}' for k, x in v.items()) + '}'
    if isinstance(v, (list, tuple)):
        return f'{t.__name__}[' + ', '.join(show(x, d) for x in v) + ']'
    if isinstance(v, (set, frozenset)):
        return f'{t.__name__}{{' + ', '.join(sorted(show(x, d) for x in v)) + '}'
    r = text(repr(v))
    if isinstance(v, PLAIN + TIMES):
        return f'{t.__name__}<{r}>'
    return r


def model(v, d=0):
    """An instance with the slots of a pydantic model: attributes, set fields, extra, private."""
    out = [f'{k}={show(x, d)}' for k, x in v.__dict__.items()]
    out.append('set=' + show(getattr(v, '__pydantic_fields_set__', '<unset>'), d))
    extra = getattr(v, '__pydantic_extra__', '<unset>')
    if extra is not None:
        out.append('extra=' + show(extra, d))
    private = getattr(v, '__pydantic_private__', '<unset>')
    if private is not None:
        out.append('private=' + show(private, d))
    return f'{type(v).__name__}<' + ' '.join(out) + '>'


class Model:
    """The least that a class for a model schema needs."""

    __slots__ = '__dict__', '__pydantic_fields_set__', '__pydantic_extra__', '__pydantic_private__'


def error(e, given=None):
    """One item of ValidationError.errors(). The input is left out when it is the text given."""
    s = f'{e["type"]} {show(e["loc"])} {text(e["msg"])!r}'
    if (shown := show(e['input'])) != given:
        s += f' input={shown}'
    if 'ctx' in e:
        s += f' ctx={show(e["ctx"])}'
    return s


def outcome(f, *args, **kwargs):
    """What f(*args, **kwargs) returns or raises, and its warnings."""
    with warnings.catch_warnings(record=True) as caught:
        warnings.simplefilter('always')
        try:
            r = show(f(*args, **kwargs))
        except ValidationError as e:
            given = show(args[0]) if args else None
            r = '! ' + '\n      ! '.join(error(x, given) for x in e.errors(include_url=False))
        except SchemaError as e:
            r = 'SchemaError ' + text(str(e)).replace('\n', '\n      ')
        except Exception as e:
            r = f'raises {type(e).__name__}: ' + text(str(e)).replace('\n', '\n      ')
        except BaseException as e:
            # A Rust panic: no program keeps such a case, because no caller can want it (the script that writes the output refuses it).
            if type(e).__name__ != 'PanicException':
                raise
            r = f'PANIC {e}'
    for w in caught:
        r += f'\n      ~ {w.category.__name__}: ' + text(str(w.message)).replace('\n', '\n        ')
    return r


def title(s):
    print(f'\n== {s}')


def say(label, f, *args, **kwargs):
    print(f'{label} -> {outcome(f, *args, **kwargs)}')


def make(cls, schema, config=None):
    """The validator or serializer, or None after the error is printed."""
    try:
        return cls(schema, config)
    except Exception as e:
        print(f'  {cls.__name__} -> {type(e).__name__}: ' + text(str(e)).replace('\n', '\n    '))
        return None


def fresh(x):
    """An input that can be used once only is given as a function without arguments that makes it: see once()."""
    return x() if isinstance(x, once) else x


class once:
    def __init__(self, label, f):
        self.label, self.f = label, f

    def __call__(self):
        return self.f()


def named(x):
    return f'<{x.label}>' if isinstance(x, once) else show(x)


def both(label, f, x, options):
    """Lax and strict on one line when they agree."""
    lax = outcome(f, fresh(x), **options)
    strict = outcome(f, fresh(x), strict=True, **options)
    if lax == strict:
        print(f'  {label} {named(x)} -> {lax}')
    else:
        print(f'  {label} {named(x)} -> {lax}\n    strict -> {strict}')


def check(name, schema, py=(), js=(), st=(), config=None, **options):
    """Validates Python objects, JSON texts and strings, each lax and strict."""
    title(name)
    v = make(SchemaValidator, schema, config)
    if v is None:
        return
    for x in py:
        both('py', v.validate_python, x, options)
    for x in js:
        both('json', v.validate_json, x, options)
    for x in st:
        both('str', v.validate_strings, x, options)


def one(name, schema, py=(), js=(), st=(), config=None, **options):
    """As check, but only with the strictness that schema, config and options say."""
    title(name)
    v = make(SchemaValidator, schema, config)
    if v is None:
        return
    for label, f, xs in (('py', v.validate_python, py), ('json', v.validate_json, js), ('str', v.validate_strings, st)):
        for x in xs:
            print(f'  {label} {named(x)} -> {outcome(f, fresh(x), **options)}')


def ser(name, schema, values, config=None, **options):
    """Serializes to Python objects, to JSON-able Python objects and to JSON."""
    title(name)
    s = make(SchemaSerializer, schema, config)
    if s is None:
        return
    for x in values:
        print(f'  {named(x)}')
        print(f'    python -> {outcome(s.to_python, fresh(x), **options)}')
        print(f'    json   -> {outcome(s.to_python, fresh(x), mode="json", **options)}')
        print(f'    text   -> {outcome(s.to_json, fresh(x), **options)}')


def schemas(name, *list_of_schemas, config=None, classes=(SchemaValidator, SchemaSerializer)):
    """The errors of wrong schemas, for the validator and the serializer."""
    title(name)
    for schema in list_of_schemas:
        print(f'  {show(schema)}')
        for cls in classes:
            r = outcome(lambda: cls(schema, config) and 'built')
            print(f'    {cls.__name__} -> {r}')
