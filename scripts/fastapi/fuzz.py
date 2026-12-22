"""Compares FastAPI of orochi with the original pydantic-core on random applications and requests.

    python3.14 -I -B scripts/fastapi/fuzz.py --site DIR [--path DIR ...] --python BINARY [--seed N] [--cases N] [--requests N] [--show N]

The directories are those of compare.py; one of them must hold python-multipart, too. An application has 1 to 5 endpoints. Its requests are made from the
OpenAPI document of the original, and most are then broken. Status, headers, bodies, exceptions, warnings and the OpenAPI document must be
the same. The first differences of every kind are reduced and printed as a program that fuzz_child.py runs after its prelude. --seed S --cases 1
makes a case again. --record FILE writes the results of the original for the test in internal/pydantic/fastapi_test.go."""

import argparse
import ast
import base64
import collections
import importlib.util
import json
import os
import pathlib
import random
import re
import subprocess
import sys
import tempfile
import time
import urllib.parse

HERE = pathlib.Path(__file__).resolve().parent
_spec = importlib.util.spec_from_file_location('schema_fuzz', HERE.parent / 'pydantic/fuzz.py')
schema_fuzz = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(schema_fuzz)
_spec = importlib.util.spec_from_file_location('fuzz_child', HERE / 'fuzz_child.py')
fuzz_child = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(fuzz_child)
normal = fuzz_child.normal
Child, smaller = schema_fuzz.Child, schema_fuzz.smaller

# An expression for a type, the kind of its constraints (n number, s text, c collection) and expressions for values.
SCALARS = [
    ('int', 'n', ['1', '0', '-5', '42', '2**70']), ('int', 'n', ['3', '10']), ('str', 's', ["'abc'", "''", "'A b'", "'é日本'"]), ('str', 's', ["'x'", "'hello'"]),
    ('float', 'n', ['1.5', '0.0', '-2.25', '1e300', '3.0']), ('bool', '', ['True', 'False']), ('Decimal', 'n', ["Decimal('1.50')", "Decimal('-3')"]),
    ('date', '', ['date(2024, 2, 29)']), ('datetime', '', ['datetime(2024, 1, 2, 3, 4, 5, 678900)', 'datetime(2024, 1, 2, tzinfo=timezone.utc)']),
    ('time', '', ['time(1, 2, 3)', 'time(23, 59, tzinfo=timezone.utc)']), ('timedelta', '', ['timedelta(days=1, seconds=2.5)', 'timedelta(-1)']),
    ('UUID', '', ["UUID('12345678-1234-5678-1234-567812345678')"]), ('bytes', 's', ["b'abc'", "'é'.encode()"]), ('PositiveInt', '', ['1']), ('NonNegativeInt', '', ['0']),
    ('StrictInt', '', ['1']), ('StrictStr', '', ["'a'"]), ('StrictBool', '', ['True']), ('StrictFloat', '', ['1.5']), ('FiniteFloat', '', ['2.5']),
    ('PositiveFloat', '', ['0.5']), ('AnyUrl', '', ["AnyUrl('http://example.com/a?b=c')"]), ('HttpUrl', '', ["HttpUrl('https://example.com')"]),
    ('IPv4Address', '', ["IPv4Address('127.0.0.1')"]), ('IPv6Address', '', ["IPv6Address('::1')"]), ('IPv4Network', '', ["IPv4Network('10.0.0.0/30')"]),
    ('SecretStr', '', ["SecretStr('hidden')"]), ('AwareDatetime', '', ['datetime(2024, 1, 2, tzinfo=timezone.utc)']), ('NaiveDatetime', '', ['datetime(2024, 1, 2)']),
    ('Base64Bytes', '', ["b'YWJj'"]), ('Base64Str', '', ["'YWJj'"]), ('ByteSize', '', ['ByteSize(1024)']), ('Fraction', '', ['Fraction(1, 3)']), ('pathlib.PurePosixPath', '', ["pathlib.PurePosixPath('/a/b')"]),
    ('re.Pattern', '', ["re.compile('a+')"]), ('Any', '', ['1', "'any'", 'None', "{'a': [1]}"]), ('None', '', ['None']), ('object', '', ['1', "'o'"]), ('complex', '', ['1+2j']),
    ('pydantic.UUID4', '', ["UUID('12345678-1234-4678-9234-567812345678')"]), ('pydantic.IPvAnyAddress', '', ["IPv4Address('1.2.3.4')"]), ('pathlib.Path', '', ["pathlib.Path('a/b')"]), ('SecretBytes', '', ["SecretBytes(b'hidden')"]),
    ('Annotated[date, Field(ge=date(2020, 1, 1))]', '', ['date(2024, 2, 29)']), ('Annotated[timedelta, Field(lt=timedelta(days=2))]', '', ['timedelta(1)']), ('pydantic.RedisDsn', '', ["pydantic.RedisDsn('redis://h:1/0')"]),
    ('pydantic.Base64UrlStr', '', ["'YWJj'"]), ('pydantic.PastDate', '', ['date(2024, 1, 1)']), ('pydantic.FutureDatetime', '', ['datetime(2999, 1, 1)']), ('pydantic.Secret[int]', '', ['pydantic.Secret[int](5)']), ('pydantic.conlist(int, min_length=1)', '', ['[1]']),
]  # fmt: skip
PATTERNS = {'^[a-z]+$': ['abc', 'x'], r'^\\d{2,4}$': ['12', '1234'], '^(a|b)c*$': ['a', 'bccc'], r'[\\w.-]+@[\\w-]+$': ['a.b@c'], r'^\\p{L}+$': ['é', 'Ab'], '': ['', 'q']}
NAMES = ['a', 'b', 'c', 'd', 'item', 'user_id', 'size', 'x_token', 'q', 'name', 'when', 'kind_name', 'fooBar', 'schema_', 'values', 'type']
PLACES = ['pid', 'slug', 'num', 'key_id']  # names in paths
ALIASES = ['A', 'other-name', 'itemId', 'x y', 'é', 'a.b', 'class', '_u', 'X-Thing', 'a[]', 'a']
VALIDATORS = ['same', 'to_text', 'wrong', 'asserts', 'not_odd', 'split', 'strip', 'custom']
CODES = [200, 200, 201, 202, 203, 206, 400, 404, 418, 422, 299]


class Type:
    """A type: its expression, a function that makes the expression of a value, and the kind of constraints it takes."""

    def __init__(self, text, value, kind='', scalar=False):
        self.text, self.value, self.kind, self.scalar = text, value, kind, scalar


class Maker:
    def __init__(self, seed):
        self.r = random.Random(seed)
        self.defs, self.count, self.classes = [], collections.Counter(), []

    def pick(self, *xs):
        return self.r.choice(xs)

    def some(self, p):
        return self.r.random() < p

    def new(self, prefix):
        self.count[prefix] += 1
        return f'{prefix}{self.count[prefix]}'

    # Types.
    def scalar(self, plain=False):
        n = self.r.randrange(9 if plain or self.some(0.5) else len(SCALARS))
        text, kind, values = SCALARS[n]
        return Type(text, lambda: self.r.choice(values), kind, True)

    def word(self):
        return self.pick('red', 'green', 'one two', 'é', '1', '', 'a', 'b')

    def special(self):
        """Enums, literals and constrained scalars."""
        n = self.r.randrange(6)
        if n == 0:
            name, base = self.new('E'), self.pick('str, enum.Enum', 'enum.Enum', 'enum.IntEnum', 'enum.StrEnum', 'int, enum.Enum')
            words = self.r.sample(['red', 'green', 'blue', 'x'], self.r.randint(1, 3))
            values = [str(i) if 'nt' in base else self.pick(repr(w), repr(w.title()), *(['3', '1.5', 'None', '(1, 2)'] if base == 'enum.Enum' else [])) for i, w in enumerate(words)]
            doc = ['    """Some words."""'] if self.some(0.3) else []
            self.defs.append('\n'.join([f'class {name}({base}):', *doc, *(f'    {w} = {v}' for w, v in zip(words, values))]))
            return Type(name, lambda: f'{name}.{self.r.choice(words)}', '', True)
        if n == 1:
            values = [self.pick(repr(self.word()), '1', '0', 'True', 'None') for _ in range(self.r.randint(1, 4))]
            return Type(f'Literal[{", ".join(dict.fromkeys(values))}]', lambda: self.r.choice(values), '', True)
        t = self.scalar(n < 5)
        c = self.constraints(t, 0.8)
        if not c:
            return t
        form = self.pick('Field({})', 'Field({})', 'x')
        if form == 'x' and t.text == 'str':
            return Type(f'Annotated[str, StringConstraints({", ".join(c + self.sample(["strip_whitespace=True", "to_upper=True", "to_lower=True"], 0.3))})]', t.value, 's', True)
        return Type(f'Annotated[{t.text}, Field({", ".join(c)})]', t.value, '', True)

    def sample(self, xs, p):
        return [x for x in xs if self.some(p)]

    def constraints(self, t, p=0.5):
        if not self.some(p):
            return []
        if t.kind == 'n':
            c = self.sample([f'ge={self.pick(0, 1, -5, 1.5)}', f'lt={self.pick(10, 100, 2.5)}', f'multiple_of={self.pick(2, 5, 0.5)}'], 0.4) or [f'{self.pick("gt", "le")}={self.pick(0, 3)}']
            if t.text == 'Decimal' and self.some(0.4):
                c += [f'max_digits={self.pick(3, 5)}', f'decimal_places={self.pick(0, 2)}']
            if t.text == 'float' and self.some(0.3):
                c.append('allow_inf_nan=False')
            if t.text == 'int':
                c = [re.sub(r'\.\d+', '', x).replace('multiple_of=0', 'multiple_of=3') for x in c]
            return c
        if t.kind == 's':
            c = self.sample([f'min_length={self.pick(0, 1, 3)}', f'max_length={self.pick(3, 5, 10)}'], 0.5)
            if t.text == 'str' and self.some(0.4):
                c.append(f"pattern='{self.r.choice(list(PATTERNS))}'")
            return c
        if t.kind == 'c':
            return self.sample([f'min_length={self.pick(0, 1, 2)}', f'max_length={self.pick(1, 2, 5)}'], 0.6)
        return ['strict=True'] if t.scalar and self.some(0.3) and not re.match('Literal|Union|Optional|Annotated|None|Any|object', t.text) else []

    def functional(self, t):
        """A type with validators and serializers around it."""
        parts = []
        for _ in range(self.pick(1, 1, 2)):
            parts.append(self.pick(
                f'AfterValidator({self.r.choice(VALIDATORS)})', f'BeforeValidator({self.r.choice(VALIDATORS)})', f'WrapValidator({self.pick("w_same", "w_catch", "w_text", "w_info")})',
                f'PlainSerializer({self.pick("as_repr", "to_text", "twice", "same")}{self.pick("", ", return_type=str", ", when_used=" + repr(self.pick("json", "unless-none")))})',
                f'WrapSerializer({self.pick("w_same", "w_text", "w_info")}{self.pick("", ", return_type=str", ", when_used=" + repr("json"))})',
                "WithJsonSchema({'type': 'string', 'x-own': 1})", f'PlainValidator({self.pick("same", "to_text")}{self.pick("", ", json_schema_input_type=int")})',
                "Field(json_schema_extra={'x-more': [1]})", f"Field(title='T', description='é', examples=[{t.value()}])",
            ))  # fmt: skip
        return Type(f'Annotated[{t.text}, {", ".join(parts)}]', t.value, '', t.scalar)

    def type(self, depth):
        n = self.r.random()
        if depth <= 0 or n < 0.3:
            return self.special() if self.some(0.3) else self.scalar()
        if n < 0.36:
            return self.functional(self.type(depth - 1))
        if n < 0.62:
            return self.model(depth - 1)
        if n < 0.7:
            return self.union(depth - 1)
        if n < 0.73:
            return self.named_type(depth)
        a = self.type(depth - 1)
        if n < 0.78:
            return Type(self.pick(f'Optional[{a.text}]', f'Union[{a.text}, None]'), lambda: 'None' if self.some(0.3) else a.value(), a.kind, a.scalar)
        return self.container(a, depth)

    def named_type(self, depth):
        n = self.r.randrange(4)
        if n == 0:
            name = self.new('J')
            self.defs.append(f'type {name} = Union[dict[str, {name}], list[{name}], int, str, None]')
            return Type(name, lambda: self.pick('1', "{'a': [1, 'b', None]}", '[[]]', 'None'))
        a, name = self.type(depth - 1), self.new('A')
        if n == 1:
            if a.text not in ('int', 'str', 'float', 'bool', 'list'):
                a = Type('int', lambda: '1')  # Pydantic calls A[Decimal] so on 3.15, and A[decimal.Decimal] on 3.14
            self.defs.append(f'type {name}[X] = {self.pick("list[X]", "Union[X, None]", "dict[str, X]")}')
            return Type(f'{name}[{a.text}]', lambda: 'None')
        if n == 2:
            self.defs.append(f"{name} = typing.NewType('{name}', {a.text})")
        else:
            self.defs.append(f'type {name} = {a.text}')
        return Type(name, a.value)

    def container(self, a, depth, plain=False):
        many = lambda left, right, n=2: lambda: left + ''.join(a.value() + ', ' for _ in range(self.r.randint(0 if left != 'set([' else 1, n))) + right
        n = self.r.randrange(4 if plain else 12)
        if n < 2:
            t = Type(f'list[{a.text}]', many('[', ']'), 'c')
        elif n == 2:
            t = Type(f'{self.pick("tuple", "Sequence")}[{a.text}, ...]'.replace('Sequence[' + a.text + ', ...]', f'Sequence[{a.text}]'), many('(', ')'), 'c')
        elif n == 3:
            t = Type(f'{self.pick("set", "frozenset")}[{self.pick("int", "str", "date")}]', lambda: 'set()', 'c')
        elif n in (4, 5):
            k = self.pick('str', 'str', 'int', 'date', 'UUID', "Annotated[str, Field(min_length=2)]")
            t = Type(f'{self.pick("dict", "dict", "Mapping", "collections.OrderedDict")}[{k}, {a.text}]', lambda: '{' + self.pick('', f"{ {'int': '1', 'date': 'date(2024, 1, 1)', 'UUID': 'UUID(int=1)'}.get(k, repr('key')) }: {a.value()}") + '}', 'c')
        elif n == 6:
            b = self.type(depth - 1)
            t = Type(f'tuple[{a.text}, {b.text}]', lambda: f'({a.value()}, {b.value()})')
        elif n == 7:
            t = Type(f'deque[{a.text}]', many('deque([', '])'), 'c')
        elif n == 9:
            t = Type(self.pick(f'typing.Iterable[{a.text}]', f'collections.defaultdict[str, {a.text}]', 'collections.Counter[str]', 'dict', 'tuple', f'SerializeAsAny[{a.text}]'), lambda: '{}')
        elif n == 8:
            t = Type(f'Json[{a.text}]', lambda: a.value())
        else:
            t = Type('list', many('[', ']'), 'c')
        c = self.constraints(t, 0.25) if t.kind == 'c' else []
        return Type(f'Annotated[{t.text}, Field({", ".join(c)})]', t.value) if c else t

    def union(self, depth):
        n = self.r.random()
        if n < 0.45:
            # A discriminated union.
            name = self.pick('kind', 'kind', 'type')
            alias = self.pick('', '', '', 'Kind')
            members = []
            for tag in self.r.sample(['cat', 'dog', 'bird', 'é'], self.r.randint(2, 3)):
                tags = f"Literal['{tag}'{self.pick('', '', f', {tag.upper()!r}')}]"
                field = f"{name}: {tags}" + (f" = Field({self.pick('', repr(tag) + ', ')}alias='{alias}')" if alias else self.pick('', f' = {tag!r}'))
                members.append(self.model(depth - 1, first=field, given=f"{alias or name}='{tag}'"))
            text = ', '.join(m.text for m in members)
            if self.some(0.25) and name == 'kind' and not alias:
                text = ', '.join(f"Annotated[{m.text}, Tag('{t}')]" for m, t in zip(members, ['cat', 'dog', 'bird']))
                t = f'Annotated[Union[{text}], {self.pick("Discriminator(kind_of)", "Field(discriminator=Discriminator(kind_of))")}]'
            else:
                t = f"Annotated[Union[{text}], {self.pick(f'Field(discriminator={name!r})', f'Discriminator({name!r})')}]"
            return Type(t, lambda: self.r.choice(members).value())
        members = [self.type(depth) for _ in range(self.r.randint(2, 3))]
        text = f'Union[{", ".join(m.text for m in members)}]'
        if self.some(0.2):
            text = f"Annotated[{text}, Field(union_mode='left_to_right')]"
        return Type(text, lambda: self.r.choice(members).value(), '', all(m.scalar for m in members))

    # Classes.
    def field_options(self, t, name, default, for_param=False):
        o = self.constraints(t, 0.25)
        if self.some(0.2):
            o.append(f"title='{self.pick('A title', 'é')}'")
        if self.some(0.2):
            o.append(f"description='{self.pick('What it is.', '**bold**')}'")
        if self.some(0.1):
            o.append(f'examples=[{t.value()}]')
        if self.some(0.07):
            o.append(f'deprecated={self.pick("True", repr("not this"))}')
        if self.some(0.08):
            o.append(f"json_schema_extra={{'x-extra': {self.pick('1', 'None', '[1.0]')}}}")
        if self.some(0.2):
            o.append(f'alias={self.r.choice(ALIASES)!r}')
        if self.some(0.1):
            o.append('validation_alias=' + (self.pick(repr(self.r.choice(ALIASES)), "AliasChoices('one', 'two')", "AliasPath('deep', 0)", "AliasChoices('one', AliasPath('deep', 'x'))") if not for_param else repr(self.r.choice(ALIASES))))
        if self.some(0.1):
            o.append(f"serialization_alias={self.pick('out', 'o-u-t')!r}")
        if not for_param:
            o += self.sample(['exclude=True', 'repr=False', 'frozen=True', 'validate_default=True', 'strict=True', 'exclude_if=lambda v: v is None'], 0.03)
        return o

    def field(self, depth, name=None):
        name = name or self.r.choice(NAMES)
        t = self.type(depth)
        default = t.value() if self.some(0.4) else None
        o = self.field_options(t, name, default) if self.some(0.5) else []
        return name, t, default, o

    def fields(self, depth, n=None):
        names = self.r.sample(NAMES, self.r.randint(0, 4) if n is None else n)
        return [self.field(depth, x) for x in names]

    @staticmethod
    def values(fields, given=''):
        """Keyword arguments for a class with these fields, by alias where there is one."""

        def make():
            out = [given] if given else []
            for name, t, default, o in fields:
                alias = next((m[1] for x in o if (m := re.match(r"(?:validation_)?alias='(.*)'", x))), name)
                out.append((alias, t.value()))
            return out

        return make

    def config(self):
        c = self.sample([
            f"extra={self.pick('allow', 'forbid', 'ignore')!r}", 'populate_by_name=True', 'str_strip_whitespace=True', 'str_to_upper=True', 'use_enum_values=True', 'from_attributes=True', 'frozen=True',
            'validate_default=True', f"ser_json_timedelta={self.pick('iso8601', 'float')!r}", f"ser_json_bytes={self.pick('utf8', 'base64', 'hex')!r}", "val_json_bytes='base64'",
            f"ser_json_inf_nan={self.pick('null', 'constants', 'strings')!r}", f'alias_generator={self.pick("to_camel", "to_pascal", "AliasGenerator(validation_alias=to_camel, serialization_alias=to_pascal)")}',
            "title='Own title'", "json_schema_extra={'examples': [{'a': 1}]}", 'strict=True', 'coerce_numbers_to_str=True', 'str_max_length=4', 'hide_input_in_errors=True',
            'use_attribute_docstrings=True', 'serialize_by_alias=True', 'validate_by_name=True', 'json_schema_serialization_defaults_required=True', 'protected_namespaces=()', "regex_engine='python-re'",
        ], 0.05)  # fmt: skip
        return c

    def model(self, depth, first=None, given=''):
        if first is None and self.classes and self.some(0.35):
            return self.r.choice(self.classes)
        n = 0 if first else self.r.random()
        if n < 0.6:
            t = self.base_model(depth, first, given)
        elif n < 0.72:
            t = self.dataclass(depth)
        elif n < 0.82:
            t = self.typed_dict(depth)
        elif n < 0.88:
            t = self.named_tuple(depth)
        elif n < 0.94:
            t = self.generic(depth)
        else:
            t = self.root_model(depth)
        if first is None:
            self.classes.append(t)
        return t

    def lines(self, fields, form='Field({})', plain=False):
        out = []
        for name, t, default, o in sorted(fields, key=lambda f: f[2] is not None) if plain else fields:
            if default is not None and form == 'Field({})' and self.some(0.3 if t.scalar else 0.8):
                out.append(f'    {name}: {t.text} = Field({", ".join([f"default_factory=lambda: {default}", *o])})')
            elif o and self.some(0.5):
                out.append(f'    {name}: Annotated[{t.text}, Field({", ".join(o)})]' + (f' = {default}' if default is not None else ''))
            elif o:
                out.append(f'    {name}: {t.text} = Field({", ".join(([default] if default is not None and form == "Field({})" else [f"default={default}"] if default is not None else []) + o)})')
            else:
                out.append(f'    {name}: {t.text}' + (f' = {default}' if default is not None else ''))
            if self.some(0.05):
                out.append(f'    """About {name}."""')
        return out

    def methods(self, fields, name):
        """Validators, serializers and computed fields."""
        out = []
        for field, t, default, o in fields:
            if self.some(0.12):
                mode = self.pick('before', 'after', 'wrap', 'plain')
                call = 'w_catch(v, handler)' if mode == 'wrap' else f'{self.r.choice(VALIDATORS)}(v)'
                out += [f"    @field_validator({field!r}, mode='{mode}')", '    @classmethod', f'    def v_{field}(cls, v{", handler" if mode == "wrap" else ""}{self.pick("", ", info")}):', f'        return {call}']
            if self.some(0.08):
                mode = self.pick('plain', 'wrap')
                out += [f"    @field_serializer({field!r}, mode='{mode}'{self.pick('', ', when_used=' + repr('json'))})", f'    def s_{field}(self, v{", handler" if mode == "wrap" else ""}{self.pick("", ", info")}){self.pick("", " -> str", " -> Any")}:', '        return ' + ('handler(v)' if mode == 'wrap' else self.pick('repr(v)', 'v', 'to_text(v)'))]
        if self.some(0.12):
            what = self.pick('repr(self)', '1', "{'x': self.__class__.__name__}", 'len(self.__dict__)', 'None')
            out += [f'    @computed_field{self.pick("", "(alias=" + repr("Total") + ")", "(description=" + repr("Sum") + ")", "(repr=False)")}', '    @property', f'    def total(self) -> {self.pick("str", "int", "Any", "dict[str, str]", "Optional[int]")}:', f'        return {what}']
        n = self.r.random()
        if n < 0.05:
            out += ["    @model_validator(mode='before')", '    @classmethod', '    def before(cls, data):', "        LOG.append(f'before {type(data).__name__}')", '        return ' + self.pick('data', "{**data, 'a': 1} if isinstance(data, dict) else data")]
        elif n < 0.1:
            out += ["    @model_validator(mode='after')", '    def after(self):', *self.pick(['        LOG.append(repr(self))'], ["        if len(self.model_fields_set) > 2:", "            raise ValueError('too many')"]), '        return self']
        elif n < 0.13:
            out += ["    @model_validator(mode='wrap')", '    @classmethod', '    def around(cls, data, handler):', '        return handler(data)']
        if self.some(0.05):
            out += self.pick(["    @model_serializer(mode='wrap')", '    def ser(self, handler):', "        return {'wrapped': handler(self)}"], ['    @model_serializer', '    def ser(self) -> dict[str, Any]:', "        return {'own': repr(self)}"])
        return out

    def base_model(self, depth, first=None, given=''):
        name, fields = self.new('M'), self.fields(depth)
        if first:
            fields = [f for f in fields if f[0] not in ('kind', 'type', 'kind_name')]
        lines = [f'class {name}(BaseModel):']
        parents = [c for c in self.classes if re.fullmatch(r'M\d+', c.text)]
        if parents and not first and self.some(0.15):
            lines = [f'class {name}({self.r.choice(parents).text}):']
        if self.some(0.2):
            lines.append(f'    """{self.pick("A model.", "One line." + chr(10) + chr(10) + "    More `text`.")}"""')
        if c := self.config():
            lines.append(f'    model_config = ConfigDict({", ".join(c)})')
        if first:
            lines.append('    ' + first)
        lines += self.lines(fields)
        if self.some(0.1) and not first:
            lines.append(f'    children: list[{name!r}] = []')
        if self.some(0.05):
            lines.append('    _private: int = PrivateAttr(default=3)')
        if self.some(0.05):
            lines.append('    shared: ClassVar[int] = 5')
        lines += self.methods(fields, name)
        self.defs.append('\n'.join(lines if len(lines) > 1 else lines + ['    pass']))
        make = self.values(fields, given)
        return Type(name, lambda: self.call(name, make()))

    @staticmethod
    def call(name, values):
        parts = [x if isinstance(x, str) else f'{x[0]}={x[1]}' if x[0].isidentifier() and x[0] not in ('class', 'None') else f'**{{{x[0]!r}: {x[1]}}}' for x in values]
        return f'{name}({", ".join(sorted(parts, key=lambda p: p.startswith("**")))})'

    def dataclass(self, depth):
        name, fields = self.new('D'), self.fields(depth)
        fields = [(n, t, d if t.scalar and re.match('int|str|float|bool|Optional|Decimal|date', t.text) else None, [] if self.some(0.7) else [x for x in o if 'exclude' not in x]) for n, t, d, o in fields]
        if own := self.some(0.4):
            c = self.config()
            head = f'@pydantic.dataclasses.dataclass({f"config=ConfigDict({', '.join(c)})" if c else self.pick("", "kw_only=True", "frozen=True")})'
        else:
            head = f'@dataclass{self.pick("", "(kw_only=True)", "(slots=True)", "(frozen=True)")}'
            fields = [(n, t, d, []) for n, t, d, o in fields]
        lines = [head, f'class {name}:'] + self.lines(fields, 'default', plain=True)
        self.defs.append('\n'.join(lines if len(lines) > 2 else lines + ['    pass']))
        make = self.values(fields) if own else self.values([(n, t, d, []) for n, t, d, o in fields])
        return Type(name, lambda: self.call(name, make()))

    def typed_dict(self, depth):
        name, fields = self.new('TD'), self.fields(depth)
        lines = [f'class {name}(TypedDict{self.pick("", "", ", total=False")}):']
        for n, t, d, o in fields:
            text = f'Annotated[{t.text}, Field({", ".join(o)})]' if o else t.text
            lines.append(f'    {n}: ' + self.pick('{}', '{}', 'NotRequired[{}]', 'Required[{}]').format(text))
        if self.some(0.2):
            lines.insert(1, f'    __pydantic_config__ = ConfigDict(extra={self.pick("allow", "forbid")!r})')
        self.defs.append('\n'.join(lines if len(lines) > 1 else lines + ['    pass']))
        make = self.values(fields)
        return Type(name, lambda: '{' + ', '.join(f'{k!r}: {v}' for k, v in make()) + '}')

    def named_tuple(self, depth):
        name, fields = self.new('NT'), [f for f in self.fields(depth, self.r.randint(1, 3)) if not f[0].startswith('_')]
        fields = sorted([(n, t, d, []) for n, t, d, o in fields], key=lambda f: f[2] is not None)
        self.defs.append('\n'.join([f'class {name}(NamedTuple):'] + self.lines(fields, 'default')))
        make = self.values(fields)
        return Type(name, lambda: self.call(name, make()))

    def generic(self, depth):
        name, a = self.new('G'), self.type(depth)
        fields = [f for f in self.fields(depth, self.r.randint(0, 2)) if f[0] not in ('data', 'more')]
        lines = [f'class {name}(BaseModel, Generic[T]):', '    data: T', f'    more: {self.pick("Optional[list[T]]", "Optional[T]", "Union[None, dict[str, T]]")} = None', *self.lines(fields)]
        self.defs.append('\n'.join(lines + self.methods(fields, name)))
        make = self.values(fields)
        return Type(f'{name}[{a.text}]', lambda: self.call(f'{name}[{a.text}]', [('data', a.value()), *make()]))

    def root_model(self, depth):
        name, a = self.new('R'), self.type(depth)
        self.defs.append(f'class {name}(RootModel[{a.text}]):\n    ' + self.pick('pass', 'def __len__(self):\n        return 3', 'model_config = ConfigDict(str_to_upper=True)'))
        return Type(name, lambda: f'{name}({a.value()})')

    # Parameters.
    def flat(self):
        """A type for parameters, which are texts."""
        n = self.r.random()
        t = self.special() if n < 0.35 else self.scalar()
        if self.some(0.08):
            t = self.functional(t)
        if self.some(0.08):
            u = self.scalar()
            v = t
            t = Type(f'Union[{v.text}, {u.text}]', lambda: self.r.choice([u, v]).value(), '', True)
        return t

    def param(self, name, where, need=False):
        """(name, annotation, default)"""
        t = self.flat()
        if where in ('Query', 'Header', 'Form') and self.some(0.25):
            t = self.container(t, 1, plain=True)
        optional = where != 'Path' and self.some(0.3)
        default = None
        if where != 'Path' and not need:
            default = 'None' if optional else t.value() if self.some(0.35) else None
        if optional:
            t = Type(self.pick(f'Optional[{t.text}]', f'Union[{t.text}, None]'), t.value, t.kind)
        o = self.field_options(t, name, default, True) if self.some(0.5) else []
        if where == 'Path':
            o = [x for x in o if 'alias' not in x]
        o += self.sample(['include_in_schema=False'], 0.03) + (['convert_underscores=False'] if where == 'Header' and self.some(0.1) else [])
        if self.some(0.05):
            o.append(f"openapi_examples={{'one': {{'summary': 'One', 'value': {t.value()}}}}}")
        call = f'{where}({", ".join(o)})'
        if where == 'Query' and not o and self.some(0.7) and (t.scalar or 'Annotated' in t.text):
            return name, t.text, default
        if self.some(0.25):
            return name, t.text, f'{where}({", ".join(([default] if default is not None else []) + o)})'
        return name, f'Annotated[{t.text}, {call}]', default

    def params_model(self, where):
        """A model for all query, header, cookie or form parameters."""
        name = self.new('P')
        lines, fields = [f'class {name}(BaseModel):'], []
        if self.some(0.3):
            lines.append(f"    model_config = ConfigDict(extra={self.pick('forbid', 'allow')!r})")
        for n in self.r.sample(NAMES, self.r.randint(1, 4)):
            t = self.flat()
            if self.some(0.2):
                t = self.container(t, 1, plain=True)
            fields.append((n, t, t.value() if self.some(0.4) else None, self.field_options(t, n, None) if self.some(0.3) else []))
        self.defs.append('\n'.join(lines + self.lines(fields)))
        return ('params', f'Annotated[{name}, {where}()]', None)

    def dependency(self, level=0):
        """Defines a dependency and gives its name."""
        params = [self.param(n, self.pick('Query', 'Query', 'Header', 'Cookie')) for n in self.r.sample(NAMES, self.r.randint(0, 2))]
        if level < 2 and self.some(0.3):
            params.append(('sub', *self.depends(level + 1)))
        if self.some(0.1):
            params.append(('response', 'Response', None))
        if self.some(0.1):
            params.append(('scopes', 'SecurityScopes', None))
        names = [p[0] for p in params]
        if self.some(0.15):
            name = self.new('C')
            head = f'def __init__(self{", " if params else ""}{self.signature(params)})'
            body = [f'        self.values = ({"".join(n + ", " for n in names if n != "response")})', '    def __repr__(self):', "        return f'" + name + "({self.values!r})'"]
            self.defs.append('\n'.join([f'class {name}:', f'    {head}:', *body]))
            return name
        name = self.new('dep')
        kind = self.pick('def', 'async def')
        shown = '{' + ', '.join(f'{n!r}: {n}' + '.scopes' * (n == 'scopes') for n in names if n != 'response') + '}'
        lines = [f'{kind} {name}({self.signature(params)}):']
        if 'response' in names:
            lines.append(self.pick("    response.headers['x-dep'] = 'yes'", '    response.status_code = 207', "    response.set_cookie('seen', '1', httponly=True)"))
        if self.some(0.08):
            lines += ['    if ' + (f'{self.r.choice(names)} is None' if names and names != ['response'] else 'True') + ':', '        raise ' + self.error()]
        if self.some(0.45):
            lines += [f"    LOG.append('{name} begins')", '    try:', f'        yield {shown}']
            if self.some(0.4):
                lines += [f'    except {self.pick("HTTPException", "Exception", "Oops")} as e:', f"        LOG.append(f'{name} sees {{type(e).__name__}}')", self.pick('        raise', '        raise', '        raise ' + self.error(), '        pass')]
            lines += ['    finally:', f"        LOG.append('{name} ends')"]
        else:
            lines.append(f'    return {self.pick(shown, shown, "None", "[1]")}')
        self.defs.append('\n'.join(lines))
        return name

    def error(self):
        return self.pick(
            f"HTTPException({self.pick(400, 401, 404, 418, 503)}, {self.pick(repr('no'), '{%r: [1, None]}' % 'why', 'None')})", "HTTPException(status_code=403, detail='closed', headers={'x-why': 'closed'})",
            "Oops('dep')", "ValueError('a bug')", "HTTPException(204)", "RequestValidationError([{'type': 'own', 'loc': ('body',), 'msg': 'own', 'input': 1}])",
        )  # fmt: skip

    def depends(self, level=0):
        """Annotation and default."""
        if self.some(0.15):
            what, kind = self.pick(
                ("HTTPBearer()", 'Any'), ("HTTPBearer(auto_error=False)", 'Any'), ("APIKeyHeader(name='x-key')", 'str'), ("APIKeyQuery(name='key', auto_error=False)", 'Optional[str]'), ("APIKeyCookie(name='ck')", 'str'),
                ("OAuth2PasswordBearer(tokenUrl='token', scopes={'read': 'Read'})", 'str'), ('HTTPBasic()', 'HTTPBasicCredentials'), ("HTTPBasic(realm='r', auto_error=False)", 'Any'),
                ('HTTPDigest()', 'Any'), ("OpenIdConnect(openIdConnectUrl='/oid', auto_error=False)", 'Optional[str]'), ("OAuth2AuthorizationCodeBearer('auth', 'token', 'refresh', scopes={'a': 'A'})", 'str'),
            )  # fmt: skip
            name = self.new('sec')
            self.defs.append(f'{name} = {what}')
            return f'Annotated[{kind}, {self.pick(f"Depends({name})", f"Security({name})", f"Security({name}, scopes=['read', 'x'])")}]', None
        deps = [m[1] for d in self.defs if (m := re.match(r'(?:async )?def (dep\d+)|class (C\d+)', d))]
        name = self.r.choice(deps) if deps and self.some(0.4) and deps[-1] else self.dependency(level)
        more = self.pick('', '', '', ', use_cache=False', ", scope='function'", ", scope='request'")
        if name and name.startswith('C') and self.some(0.4):
            return f'Annotated[{name}, Depends()]', None
        if self.some(0.2):
            return 'Any', f'Depends({name}{more})'
        if self.some(0.1):
            return f"Annotated[Any, Security({name}, scopes=['read', 'é'])]", None
        return f'Annotated[Any, Depends({name}{more})]', None

    @staticmethod
    def signature(params):
        return ('*, ' if params else '') + ', '.join(f'{n}: {a}' + (f' = {d}' if d is not None else '') for n, a, d in params)

    # Endpoints.
    def body(self):
        """The parameters of the body, and whether they are files."""
        n = self.r.random()
        if n < 0.6:
            t = self.model(2) if self.some(0.7) else self.type(2)
            default = 'None' if self.some(0.1) else None
            name = self.pick('body', 'item')
            if not re.fullmatch(r'(M|D)\d+', t.text) or self.some(0.3):
                o = self.sample(['embed=True', "title='Body'", "description='The body.'", f'examples=[{t.value()}]', "media_type='application/vnd.x+json'", f"alias='{self.r.choice(ALIASES)}'"], 0.15)
                return [(name, f'Annotated[{t.text}, Body({", ".join(o)})]', default)], []
            return [(name, t.text, default)], []
        if n < 0.7:
            out = []
            for name in self.r.sample(['one', 'two', 'three'], 2):
                t = self.type(1)
                out.append((name, f'Annotated[{t.text}, Body({", ".join(self.field_options(t, name, None, True) if self.some(0.3) else [])})]', self.pick(None, None, 'None')))
            return out, []
        if n < 0.78:
            if self.some(0.15):
                return [('form', 'Annotated[OAuth2PasswordRequestForm, Depends()]', None)], []
            return [self.params_model('Form')], []
        out, files = [], []
        if self.some(0.6):
            out += [self.param(name, 'Form') for name in self.r.sample(['a', 'b', 'item', 'user_id'], self.r.randint(1, 2))]
        if self.some(0.6) or not out:
            a, d = self.pick(('UploadFile', None), ('Optional[UploadFile]', 'None'), ('list[UploadFile]', None), ('Annotated[bytes, File()]', None), ('Annotated[UploadFile, File(description="A file")]', None), ('Annotated[list[bytes], File()]', None), ('Annotated[bytes, File(max_length=3)]', None))
            out.append(('upload', a, d))
            files.append('upload')
        return out, files

    def returned(self, params, files, sync):
        """(statements, expression, type or None)"""
        told = (lambda n: f'told_now({n})') if sync else (lambda n: f'await told({n})')
        names = [p[0] for p in params if p[0] not in ('response', 'tasks', 'request')]
        shown = '{' + ', '.join(f'{n!r}: ' + (told(n) if n in files else 'vars(form)' if n == 'form' else n) for n in names) + '}'
        n = self.r.random()
        if n < 0.3:
            return [], shown, None
        if n < 0.4:
            return [], f"{{'repr': repr([{', '.join(told(n) if n in files else n for n in names)}])}}", None
        if n < 0.5:
            bodies = [n for n in names if n in ('body', 'item', 'params')]
            if bodies:
                return [], bodies[0], None
        if n < 0.88:
            t = self.type(2) if self.some(0.4) else self.model(2)
            if self.some(0.25):
                t = self.container(t, 1)
            value = t.value()
            if (other := t.value()) != value:
                value = f'turn(lambda: {value}, lambda: {other}, lambda: {t.value()})'
            if self.some(0.2):
                value = self.pick('body' if 'body' in names else 'None', '{}', self.type(1).value(), f'jsonable_encoder({value})')
            return [], value, t
        if n < 0.95:
            return [], self.pick(
                "JSONResponse({'a': 'é'}, 203, {'x-own': '1'})", "PlainTextResponse('text é')", "HTMLResponse('<b>x</b>')", "RedirectResponse('/other?x=é y')", "Response(b'\\x00\\xff', media_type='application/x-bin')",
                "StreamingResponse(iter(['a', 'b', b'c']), media_type='text/plain')", 'Response(status_code=204)', "JSONResponse(jsonable_encoder(" + shown + "))",
            ), None  # fmt: skip
        return [f'    if {self.pick("True", *(f"{n} is not None" for n in names))}:', f'        raise {self.error()}'], shown, None

    def selection(self):
        o = self.sample(['response_model_exclude_unset=True', 'response_model_exclude_defaults=True', 'response_model_exclude_none=True', 'response_model_by_alias=False'], 0.1)
        for k in 'include', 'exclude':
            if self.some(0.08):
                o.append(f'response_model_{k}=' + self.pick(f'{{{self.r.choice(NAMES)!r}, {self.r.choice(NAMES)!r}}}', f'[{self.r.choice(NAMES)!r}]', f"{{{self.r.choice(NAMES)!r}: {{'a', 'b'}}, 'data': True}}", f"{{'__all__': {{{self.r.choice(NAMES)!r}}}}}"))
        return o

    def endpoint(self, on, routers):
        n = self.count['f'] + 1
        method = self.pick('get', 'get', 'post', 'post', 'post', 'put', 'patch', 'delete')
        names, places = self.r.sample(NAMES, len(NAMES)), self.r.sample(PLACES, len(PLACES))
        path, params, files = f'/{self.pick("p", "items", "é", "x-y")}{n}', [], []
        for _ in range(self.pick(0, 0, 1, 1, 2)):
            name = places.pop()
            params.append(self.param(name, 'Path'))
            path += self.pick('/{%s}', '/{%s}', '/{%s}', '/v{%s}-', '/{%s:path}', '/{%s:int}') % name
            if self.some(0.2):
                path += '/end'
        if self.some(0.12):
            params.append(self.params_model(self.pick('Query', 'Query', 'Header', 'Cookie')))
        else:
            for where in ['Query'] * self.pick(0, 1, 1, 2) + self.sample(['Header', 'Cookie'], 0.2):
                params.append(self.param(names.pop(), where))
        if method != 'get' or self.some(0.04):
            more, files = self.body()
            params = [p for p in params if p[0] not in [m[0] for m in more]] + more
        for k in range(self.pick(0, 0, 1, 1, 2)):
            params.append((f'dep_{k}', *self.depends()))
        for name, what, p in ('response', 'Response', 0.08), ('tasks', 'BackgroundTasks', 0.08), ('request', 'Request', 0.05):
            if self.some(p):
                params.append((name, what, None))
        params = list({p[0]: p for p in params}.values())
        sync = self.some(0.35)
        before, value, t = self.returned(params, files, sync)
        o = self.selection()
        note = ''
        if t is not None and self.some(0.6):
            o.append(f'response_model={t.text}')
        elif t is not None:
            note = f' -> {t.text}'
        if self.some(0.2):
            o.append(f'status_code={self.r.choice(CODES + [204])}')
        o += self.sample([
            "summary='S'", "description='D *é*'", "tags=['t', 'u']", 'deprecated=True', "operation_id='own_id'", 'include_in_schema=False', "response_description='R'", 'response_class=PlainTextResponse', 'response_class=HTMLResponse',
            "openapi_extra={'x-more': {'a': 1}}", f"responses={{404: {{'model': {self.model(1).text}}}, 'default': {{'description': 'Other'}}}}", "responses={'4XX': {'description': 'E', 'content': {'text/plain': {}}}}", "name='own name'", *(['callbacks=callbacks.routes'] * 4 if any(d.startswith('callbacks') for d in self.defs) else []),
            f'dependencies=[Depends({self.dependency()})]' if self.some(0.2) else 'deprecated=None',
        ], 0.05)  # fmt: skip
        o = list({x.split('=')[0]: x for x in o}.values())
        got = [p[0] for p in params]
        lines = [f'@{on}.{method}({", ".join([repr(path), *o])})' if self.some(0.95) else f'@{on}.api_route({", ".join([repr(path), *o])}, methods=[{method.upper()!r}, "PUT"])', f'{"def" if sync else "async def"} f{n}({self.signature(params)}){note}:']
        if self.some(0.15):
            lines.append('    """' + self.pick('What it does.', 'First.\n\n    Second *line*.\f\n    hidden') + '"""')
        if 'response' in got:
            lines.append(self.pick("    response.headers['X-More'] = 'a, b'", '    response.status_code = 202', "    response.set_cookie('c', 'é v', max_age=5)", "    response.delete_cookie('c')"))
        if 'tasks' in got:
            lines.append("    tasks.add_task(LOG.append, 'task ran')")
        if 'request' in got:
            lines.append('    LOG.append(f"{request.url} {request.method} {sorted(request.query_params.multi_items())} {request.path_params} {request.cookies}")')
        self.count['f'] += 1
        self.defs.append('\n'.join([*lines, *before, f'    return {value}']))

    def application(self):
        o = self.sample(["title='An é app'", "version='1.0'", "description='What.'", "root_path='/root'", 'separate_input_output_schemas=False', "openapi_tags=[{'name': 't', 'description': 'T'}]", "servers=[{'url': 'http://x'}]", 'default_response_class=PlainTextResponse', "summary='Short'", 'redirect_slashes=False', "responses={500: {'description': 'Broken'}}", "contact={'name': 'N', 'url': 'http://example.com'}", 'debug=False', 'generate_unique_id_function=lambda route: route.name'], 0.05)
        if self.some(0.1):
            o.append(f'dependencies=[Depends({self.dependency()})]')
        self.defs.append(f'app = FastAPI({", ".join(o)})')
        if self.some(0.4):
            self.defs.append(f"@app.exception_handler({self.pick('Oops', 'Oops', 'Exception')})\nasync def on_oops(request, e):\n    return JSONResponse({{'oops': repr(e)}}, 409)")
        if self.some(0.25):
            self.defs.append('@app.exception_handler(RequestValidationError)\n' + self.pick('async def', 'def') + " on_invalid(request, e):\n    return JSONResponse(jsonable_encoder({'errors': " + self.pick('e.errors()', 'str(e)', '[x["loc"] for x in e.errors()]') + ", 'body': e.body}, custom_encoder={bytes: repr}), 400)")
        if self.some(0.08):
            self.defs.append(f"@app.exception_handler({self.pick('404', 'StarletteHTTPException', 'ResponseValidationError')})\nasync def on_http(request, e):\n    return PlainTextResponse(str(e), 499)")
        if self.some(0.1):
            self.defs.append("@app.middleware('http')\nasync def around(request, call_next):\n    LOG.append(request.url.path)\n    response = await call_next(request)\n    response.headers['x-mid'] = str(response.status_code)\n    return response")
        if self.some(0.05):
            self.defs.append("app.add_middleware(CORSMiddleware, allow_origins=['http://o'], allow_methods=['GET', 'POST'], allow_credentials=True, expose_headers=['x-a'])")
        if self.some(0.15):
            t = self.model(1)
            self.defs.append(f"callbacks = APIRouter()\n\n\n@callbacks.post('{{$callback_url}}/{{$request.body.id}}', response_model={t.text})\ndef called(body: {t.text}):\n    pass")
        if self.some(0.05):
            self.defs.append(f"@app.webhooks.post('hook')\ndef hook(body: {self.model(1).text}):\n    pass")
        if self.some(0.05):
            self.defs.append("sub = FastAPI(title='Sub')\n\n\n@sub.get('/s/{x}')\ndef in_sub(x: int, request: Request):\n    return [x, request.scope['root_path'], str(request.url_for('in_sub', x=1))]\n\n\napp.mount('/sub', sub)")
        routers = []
        for _ in range(self.pick(0, 0, 1, 1, 2)):
            name = self.new('router')
            o = self.sample([f"prefix='/{name}'", f"prefix='/{name}/{{zone}}'", "tags=['r']", "responses={403: {'description': 'Closed'}}", 'deprecated=True', 'default_response_class=HTMLResponse'], 0.2)
            o = o[1:] if len(o) > 1 and o[1].startswith('prefix') else o
            if self.some(0.2):
                o.append(f'dependencies=[Depends({self.dependency()})]')
            self.defs.append(f'{name} = APIRouter({", ".join(o)})')
            routers.append(name)
        for _ in range(self.r.randint(1, 5)):
            self.endpoint(self.r.choice(['app', *routers * 2]), routers)
        for name in routers:
            for prefix in self.pick([''], [f'/in-{name}'], ['/one', '/two/{zone}']):
                o = [f'prefix={prefix!r}'] if prefix else []
                o += self.sample(["tags=['i']", 'include_in_schema=False', "responses={409: {'description': 'C'}}", 'deprecated=True'], 0.07)
                self.defs.append(f'app.include_router({", ".join([name, *o])})')
        head = ['from __future__ import annotations'] if self.some(0.1) else []
        return '\n\n\n'.join(head + self.defs) + '\n'


WEIRD = [None, True, False, 0, 1, -1, 1.5, 1.0, 1e400, float('nan'), 2**63, 2**64, 10**30, '', 'abc', '1', '1.0', ' 1 ', 'true', 'null', 'é', '\ud800', '\x00', 'a' * 200, [], [1], [None], {}, {'a': 1}, [[]], {'': None}, '2024-01-01', '1e5', 'NaN', '0x10', '1_000', '٣']


class Asker:
    """Makes requests from an OpenAPI document."""

    def __init__(self, seed, doc, routes):
        self.r = random.Random(f'requests {seed}')
        try:
            self.doc = json.loads(doc)
        except ValueError:
            self.doc = {}
        self.routes = routes
        self.good = {}  # the operations of the requests that are meant to be right, by their index

    pick, some = Maker.pick, Maker.some

    def resolve(self, s):
        while isinstance(s, dict) and '$ref' in s:
            s = self.doc.get('components', {}).get('schemas', {}).get(s['$ref'].rsplit('/', 1)[-1], {})
        return s if isinstance(s, dict) else {}

    def value(self, s, depth=0):
        """A value that the schema allows, mostly."""
        s, r = self.resolve(s), self.r
        if depth > 6:
            return None
        if 'const' in s:
            return s['const']
        if 'enum' in s:
            return r.choice(s['enum'])
        for k in 'anyOf', 'oneOf', 'allOf':
            if s.get(k):
                return self.value(r.choice(s[k]), depth + 1)
        for k in 'default', 'examples', 'example':
            if k in s and self.some(0.15):
                return r.choice(s[k]) if k == 'examples' and isinstance(s[k], list) and s[k] else s[k]
        t = s.get('type')
        if t == 'object' or 'properties' in s:
            out = {}
            required = s.get('required', [])
            for k, x in s.get('properties', {}).items():
                if k in required or self.some(0.6):
                    out[k] = self.value(x, depth + 1)
            more = s.get('additionalProperties')
            if isinstance(more, dict):
                for _ in range(r.randint(0, 2)):
                    names = s.get('propertyNames')
                    out[str(self.value(names, depth + 1) if names else self.pick('k', '1', '2024-01-01', 'é'))] = self.value(more, depth + 1)
            elif more is not False and self.some(0.1):
                out['more'] = self.weird()
            return out
        if t == 'array':
            if 'prefixItems' in s:
                return [self.value(x, depth + 1) for x in s['prefixItems']]
            low = s.get('minItems', 0)
            return [self.value(s.get('items', {}), depth + 1) for _ in range(r.randint(low, min(max(low, s.get('maxItems', low + 2)), low + 2)))]
        if t in ('integer', 'number'):
            low = s.get('minimum', s.get('exclusiveMinimum', -3))
            high = s.get('maximum', s.get('exclusiveMaximum', low + 20))
            x = r.uniform(low, high) if t == 'number' else r.randint(int(low), max(int(low), int(high)))
            if m := s.get('multipleOf'):
                x = round(x / m) * m
            return self.pick(x, x, x, str(x)) if t == 'integer' else self.pick(round(x, 2), int(x), x)
        if t == 'boolean':
            return self.pick(True, False, True, False, 'yes', 0)
        if t == 'null':
            return None
        if t == 'string':
            return self.text(s)
        return self.weird()

    def text(self, s):
        p = s.get('pattern')
        for known, values in PATTERNS.items():
            if p is not None and known.replace('\\\\', '\\') == p:
                return self.r.choice(values)
        if p is not None:
            return self.pick('1.5', '-3', '0.25', '10')
        f = s.get('format')
        known = {
            'date': ['2024-02-29', '1999-12-31', '2024-02-30', '1700000000'], 'date-time': ['2024-01-02T03:04:05Z', '2024-01-02 03:04:05.123456+05:30', '2024-01-02', '1700000000.5', '2024-01-02T03:04'],
            'time': ['01:02:03', '23:59', '12:00:00.5Z', '25:00'], 'duration': ['P1DT2H', 'PT0.5S', '1 day, 02:03:04', '-P3D', '12:30'], 'uuid': ['12345678-1234-5678-1234-567812345678', '{12345678-1234-5678-1234-567812345678}', '1234567812345678123456781234567g'],
            'uri': ['http://example.com', 'https://é.example/a b?c=d#e', 'ftp://u:p@h:21/', 'http://', 'HTTP://EXAMPLE.com:80'], 'ipv4': ['1.2.3.4', '1.2.3.400'], 'ipv6': ['::1', 'fe80::1%x'], 'ipv4network': ['10.0.0.0/30', '10.0.0.1/30'],
            'base64': ['YWJj', 'YWJ', '!!!'], 'path': ['/a/../b', 'x'], 'regex': ['a+', '(', '[a-z]{2}'], 'password': ['secret'], 'binary': ['bytes'], 'json-string': ['1', '[1, "a"]', '{"a": 1}', '{'],
        }.get(f)  # fmt: skip
        if known:
            return known[0] if self.some(0.6) else self.r.choice(known)
        low, high = s.get('minLength', 0), s.get('maxLength', 8)
        return ''.join(self.r.choice('abcxyzABC 019-é日_') for _ in range(self.r.randint(low, max(low, min(high, low + 8)))))

    def weird(self):
        return self.r.choice(WEIRD)

    def broken(self, v, p=0.3):
        """The value with something wrong at a random place."""
        if isinstance(v, dict) and v and not self.some(p):
            k = self.r.choice(list(v))
            n = self.r.randrange(6)
            if n == 0:
                return {x: y for x, y in v.items() if x != k}
            if n == 1:
                return {**v, self.pick('zz', 'a', k.upper(), k.replace('_', '-'), ''): self.weird()}
            return {**v, k: self.broken(v[k])}
        if isinstance(v, list) and v and not self.some(p):
            i = self.r.randrange(len(v))
            return self.pick(v + v, v[:i], v[:i] + [self.broken(v[i])] + v[i + 1 :], v[:i] + [self.broken(v[i])] + v[i + 1 :])
        if isinstance(v, str) and v and self.some(0.5):
            i = self.r.randrange(len(v))
            return self.pick(v[:i], v[:i] + v[i + 1 :], v[:i] + self.pick(' ', '\x00', 'é', '9', '-', '\ud83d', '%') + v[i:], v.upper(), ' ' + v + ' ')
        return self.weird()

    def flat(self, v):
        """The texts of a parameter."""
        if isinstance(v, list):
            return [y for x in v for y in self.flat(x)]
        if isinstance(v, bool):
            return [str(v).lower()]
        return ['' if v is None and self.some(0.5) else json.dumps(v) if v is None or isinstance(v, dict) else str(v)]

    def quote(self, s, safe=''):
        raw = s.encode('utf-8', 'surrogatepass')
        if self.some(0.05):
            return self.pick('%zz', '%', '%ff%fe', '%C3', '%00', '+', '%2', '&&', ';', '=', '[]') + urllib.parse.quote(raw)
        return urllib.parse.quote_plus(raw, safe) if self.some(0.5) else urllib.parse.quote(raw, safe)

    def pairs(self, pairs):
        out = [self.quote(k) + ('=' + self.quote(v) if v or self.some(0.8) else '') for k, v in pairs]
        if self.some(0.08):
            out.append(self.pick('', '=', 'a', 'a=1&a=2', '&', 'é=ü', 'zz=1', '%', 'a==b', 'a;b'))
        if out and self.some(0.08):
            out.append(self.r.choice(out))
        if self.some(0.1):
            self.r.shuffle(out)
        return '&'.join(out)

    def json(self, v, bad):
        t = json.dumps(v, ensure_ascii=self.some(0.6), indent=self.pick(None, None, None, 2))
        if bad and self.some(0.5):
            i = self.r.randrange(len(t) + 1)
            t = self.pick(t[:i], t[:i] + self.pick(',', '"', '\\', '}', ']', '\x01', "'", ' ', '/', 'x', '-', '0', '\n', '\\ud800') + t[i:], t[:i] + t[i + 1 :], t + self.pick(' x', ',', '{}', '\x00'), t.replace('"', "'"), t.replace(': ', ':'), t.replace('}', ',}', 1), '\ufeff' + t, '[' * 60 + t)
            if re.search(r'\\u\w{4}$', t):
                t += ' '  # see KNOWN: a handler may show only the place of the error
            if self.some(0.15):
                return t.encode(self.pick('utf-16', 'utf-32', 'utf-16-le', 'utf-8-sig'), 'surrogatepass')
            if self.some(0.1):
                return t.encode('latin-1', 'replace')
        return t.encode('utf-8', 'surrogatepass')

    def multipart(self, pairs, files, bad):
        b = 'XyZ123'
        out = b''
        for k, v in pairs:
            out += f'--{b}\r\nContent-Disposition: form-data; name="{k}"\r\n\r\n'.encode() + v.encode('utf-8', 'surrogatepass') + b'\r\n'
        for k in files:
            name = self.pick('f.txt', 'é.bin', 'a"b', '', '../x', 'a;b.txt')
            kind = self.pick('Content-Type: text/plain\r\n', '', 'Content-Type: image/png\r\nX-Part: é\r\n', 'Content-Type: text/plain; charset=latin-1\r\n')
            data = self.pick(b'abc', b'', b'\x00\xff\r\n', 'é'.encode(), b'--XyZ', b'x' * 3000)
            out += f'--{b}\r\nContent-Disposition: form-data; name="{k}"; filename="{name}"\r\n{kind}\r\n'.encode() + data + b'\r\n'
        out += f'--{b}--\r\n'.encode()
        kind = f'multipart/form-data; boundary={b}'
        if bad and self.some(0.5):
            i = self.r.randrange(len(out) + 1)
            out = self.pick(out[:i], out[:i] + b'\r\n' + out[i:], out.replace(b'\r\n', b'\n'), out.replace(b'form-data', b'attachment', 1), out.replace(b'name=', b'nam=', 1), out[: -len(b) - 6], out[:i] + b'\xff' + out[i:], b'junk' + out, out.replace(b'Content-Disposition', b'Content-Thing', 1), out.replace(b': ', b' ', 1))
            kind = self.pick(kind, kind, 'multipart/form-data', 'multipart/form-data; boundary=', 'multipart/form-data; boundary="XyZ123"', 'multipart/form-data; boundary=other', 'MULTIPART/form-data; charset=latin-1; boundary=XyZ123')
        return out, kind

    def request(self, path, method, op, shared, bad):
        where = self.pick('params', 'body', 'body', 'both') if bad else ''
        query, headers, cookies = [], [['host', 'testserver']], []
        for p in shared + op.get('parameters', []):
            if not p.get('required') and self.some(0.4):
                continue
            v = self.value(p.get('schema', {}))
            if where in ('params', 'both') and self.some(0.4):
                if p['in'] != 'path' and self.some(0.3):
                    continue
                v = self.broken(v)
            texts = self.flat(v)
            name = p['name']
            if p['in'] == 'path':
                path = path.replace('{' + name + '}', self.quote(texts[0] if texts and (texts[0] or bad) else 'x', self.pick('', '/')))
            elif p['in'] == 'query':
                query += [(name, t) for t in texts]
            elif p['in'] == 'header':
                headers += [[name.encode().decode('latin-1'), t.encode(self.pick('utf-8', 'latin-1'), 'replace').decode('latin-1')] for t in texts]
            else:
                cookies += [f'{name}={self.quote(t) if self.some(0.5) else t}' for t in texts]
        for need in op.get('security', []):
            for name in need:
                s = self.doc.get('components', {}).get('securitySchemes', {}).get(name, {})
                if self.some(0.2):
                    continue
                if s.get('type') == 'apiKey':
                    {'header': headers, 'query': query}.get(s['in'], []).append([s['name'], 'k é'.encode().decode('latin-1')] if s['in'] == 'header' else (s['name'], 'k'))
                    if s['in'] == 'cookie':
                        cookies.append(f'{s["name"]}=k')
                elif s.get('scheme') == 'basic':
                    headers.append(['authorization', self.pick('Basic ', 'Basic ', 'Basic ', 'basic ', 'Basic', 'Bearer ') + self.pick(base64.b64encode(b'u:p').decode(), base64.b64encode(b'u:p:q').decode(), base64.b64encode('é:ü'.encode()).decode(), base64.b64encode(b'none').decode(), '!!', 'YQ')])
                else:
                    headers.append(['authorization', self.pick('Bearer tok', 'Bearer tok', 'Bearer t', 'bearer tok en', 'Bearer', 'Basic x', '', 'Bearer  two')])
        if cookies:
            headers.append(['cookie', self.pick('; ', '; ', ';', ', ').join(cookies).encode('utf-8', 'replace').decode('latin-1')])
        body = b''
        content = op.get('requestBody', {}).get('content', {})
        if content and not (bad and self.some(0.05)):
            kind, s = self.r.choice(list(content.items()))
            v = self.value(s.get('schema', {}))
            worse = where in ('body', 'both')
            if worse and self.some(0.7):
                v = self.broken(v)
            if kind.startswith(('multipart/', 'application/x-www')):
                s = self.resolve(s.get('schema', {}))
                v = v if isinstance(v, dict) else {}
                props = {k: self.resolve(x) for k, x in s.get('properties', {}).items()}
                files = [k for k, x in props.items() if '"binary"' in json.dumps(x)]
                pairs = [(k, t) for k, x in v.items() if k not in files or self.some(0.05) for t in self.flat(x)]
                if files or self.some(0.15):
                    body, kind = self.multipart(pairs, [k for k in files if k in v for _ in range(self.pick(1, 1, 1, 2, 0))], worse)
                else:
                    body = self.pairs(pairs).encode('utf-8', 'surrogatepass')
            else:
                body = self.json(v, worse)
            if worse and self.some(0.15):
                kind = self.pick('text/plain', '', 'application/json; charset=latin-1', 'application/geo+json', 'application/JSON', 'json', 'application/x-www-form-urlencoded', 'multipart/form-data', 'application/xml')
            if not (worse and self.some(0.05)):
                headers.append(['content-type', kind])
            if self.some(0.8):
                headers.append(['content-length', str(len(body))])
        elif self.some(0.04):
            body = b'{"a": 1}'
        if self.some(0.05):
            headers.append(['origin', self.pick('http://o', 'http://p')])
        if self.some(0.04):
            method = self.pick('get', 'head', 'options', 'post')
        if self.some(0.03):
            path += self.pick('/', '//', '/more', '%2F')
        path = re.sub(r'{\w+}', lambda m: self.pick('5', 'x', '2024-01-02'), path)  # parameters that are not in the document
        target = path if re.fullmatch(r'[\x21-\x7e]*', path) else urllib.parse.quote(path, "/%:@!$&'()*+,;={}~-._")
        q = self.pairs(query)
        if q or self.some(0.03):
            target += '?' + (q if self.some(0.5) else q.encode('utf-8', 'surrogatepass').decode('latin-1'))
        return {'method': method.upper(), 'target': target, 'headers': headers, 'body': body.decode('latin-1'), 'chunk': self.pick(0, 0, 0, 1, 7), 'turn': self.r.randrange(3)}

    def requests(self, count):
        ops = [(p, m, op, item.get('parameters', [])) for p, item in self.doc.get('paths', {}).items() for m, op in item.items() if isinstance(op, dict)]
        known = {(p, m) for p, m, *_ in ops}
        for path, methods in self.routes:
            path = re.sub(r':\w+}', '}', path)
            if not path.startswith(('/docs', '/redoc', '/openapi')) and methods and (path, methods[0].lower()) not in known:
                names = re.findall(r'{(\w+)}', path)
                ops.append((path, methods[0].lower(), {'parameters': [{'name': n, 'in': 'path', 'required': True, 'schema': {'type': 'integer'}} for n in names]}, []))
        out, seen = [], set()
        for op in ops:
            for _ in range(count):
                bad = self.some(0.5)
                q = self.request(*op, bad)
                # An endpoint without parameters gets few requests, which differ in nothing but the turn.
                if (key := json.dumps([q['method'], q['target'], q['headers'], q['body'], q['turn']])) not in seen:
                    seen.add(key)
                    out.append(q)
                    if not bad:
                        self.good[len(out) - 1] = op
        if self.some(0.05):
            out.append({'method': 'GET', 'target': self.pick('/docs', '/openapi.json', '/redoc', '/none', '/docs/oauth2-redirect', '/sub/s/1', '/sub/s/x', '/sub/openapi.json', '/sub'), 'headers': [['host', 'h']], 'body': ''})
        return out


# Lines that differ between Python 3.14, which runs the original, and 3.15: what the original's line has, what orochi's has.
KNOWN = [
    # json: a string that ends right after a \\uXXXX escape is unterminated for 3.15; for 3.14 the escape is wrong.
    ('Invalid .*uXXXX escape', 'Unterminated string starting at'),
    # 3.15 has frozendict, which Pydantic lists.
    ('Counter are supported, other types', 'Counter, frozendict are supported, other types'),
    # 3.15 names the type in this warning.
    (r'__int__ returned non-int \(type bool\)', r'__int__\(\) must return an int, not bool'),
]


def known(p, q):
    return any(re.search(a, p) and re.search(b, q) for a, b in KNOWN)


def first_difference(x, y):
    """(index of the result, line of the original, line of orochi), or None."""
    if len(x) != len(y):
        return -1, str(x)[:300], str(y)[:300]
    for i, (p, q) in enumerate(zip(x, y)):
        p, q = normal(p), normal(q)
        if p != q:
            a, b = p.split('\n'), q.split('\n')
            if i == 0:
                # The dataclass decorator of 3.15 evaluates annotations less often, so what they log is there less often.
                a, b = ([x for x, before in zip(lines, [None, *lines]) if x != before] for lines in (a, b))
            if '0x_' in p:
                a, b = ([x for x in lines if not x.startswith('header content-length')] for lines in (a, b))
            # The length of the body says less than the body.
            for one, two in sorted(zip(a, b), key=lambda pair: pair[0].startswith('header content-length')) if len(a) == len(b) else zip(a, b):
                if one != two and not (known(one, two) or one.startswith('header content-length') and any(map(known, a, b))):
                    return i, one, two
            if len(a) != len(b):
                return i, *(['(more lines)', b[len(a)]] if len(a) < len(b) else [a[len(b)], '(no line)'])
    return None


def around(p, q):
    """The places where two lines differ, short."""
    i = next((i for i, (a, b) in enumerate(zip(p, q)) if a != b), min(len(p), len(q)))
    start = max(0, i - 60)
    return p[start : i + 200], q[start : i + 200], i


def kind(d):
    """What kind of difference it is, to see the same one only a few times."""
    n, p, q = d
    a, b, _ = around(p, q)
    where = {-1: 'process', 0: 'loading', 1: 'openapi', 2: 'routes'}.get(n, 'answer')
    word = re.sub(r"\d+|'[^']*'|\"[^\"]*\"", '_', a[-200:][:70] + ' | ' + b[-200:][:70]) if where != 'answer' else ''
    return where, p.split(' ')[0], q.split(' ')[0], re.sub(r'\d+', '_', a[40:90] + ' | ' + b[40:90]) if where == 'answer' else word


def family(d):
    """A coarser kind, which must stay while a case is reduced."""
    n, p, q = d
    return min(n, 3), p.split(' ')[0], q.split(' ')[0], re.findall(r'\b[A-Z]\w*(?:Error|Exception|Warning)\b', p)[:1], re.findall(r'\b[A-Z]\w*(?:Error|Exception|Warning)\b', q)[:1]


def edits(tree):
    """Makes the tree smaller in one place after the other. It takes an edit back unless it is told (by send) to keep it."""
    nodes = [n for n in ast.walk(tree)]
    for node in nodes:
        for name, value in ast.iter_fields(node):
            if isinstance(node, ast.Dict) and name == 'keys' or isinstance(node, ast.arguments) and name == 'kwonlyargs':
                other = node.values if name == 'keys' else node.kw_defaults
                for i in reversed(range(len(value))):
                    old = value[i], other[i]
                    del value[i], other[i]
                    if not (yield):
                        value.insert(i, old[0])
                        other.insert(i, old[1])
            elif isinstance(node, (ast.Dict, ast.arguments)):
                continue
            elif isinstance(value, list) and not (isinstance(node, ast.Compare) or name in ('targets', 'names', 'generators')):
                for i in reversed(range(len(value))):
                    old = value[i]
                    if isinstance(old, ast.Pass):
                        continue
                    del value[i]
                    if empty := name == 'body' and not value and not isinstance(node, ast.Module):
                        value.append(ast.Pass())
                    if not (yield):
                        if empty:
                            value.pop()
                        value.insert(i, old)
        # An expression becomes one of its parts.
        for name, value in ast.iter_fields(node):
            places = [(value, i) for i in range(len(value))] if isinstance(value, list) else [(None, name)]
            for where, i in places:
                old = where[i] if where is not None else value
                if not isinstance(old, (ast.Subscript, ast.BinOp, ast.Call, ast.Dict, ast.List, ast.IfExp)) or name in ('decorator_list', 'func'):
                    continue
                parts = [x for x in ast.iter_child_nodes(old) if isinstance(x, ast.expr)]
                parts = [y for x in parts for y in (x.elts if isinstance(x, ast.Tuple) else [x])]
                if isinstance(old, ast.Subscript):
                    parts = parts[1:] + [ast.Name('int')]
                for x in parts + ([ast.Constant(None)] if name == 'value' or isinstance(node, ast.arguments) else []):
                    if where is not None:
                        where[i] = x
                    else:
                        setattr(node, name, x)
                    if (yield):
                        break
                    if where is not None:
                        where[i] = old
                    else:
                        setattr(node, name, old)
        if isinstance(node, (ast.AnnAssign, ast.FunctionDef, ast.AsyncFunctionDef)):
            name = 'value' if isinstance(node, ast.AnnAssign) else 'returns'
            if old := getattr(node, name):
                setattr(node, name, None)
                if not (yield):
                    setattr(node, name, old)


class Fuzzer:
    def __init__(self, first, second, tries):
        self.first, self.second, self.tries = first, second, tries

    def both(self, case):
        return self.first.run(case), self.second.run(case)

    def varies(self, case, n):
        """Whether the original gives different results itself when it loads the application again. Pydantic orders some names by id()."""
        seen = set()
        for k in range(20 if n == 1 else 6):
            x = self.first.run({**case, 'source': case['source'] + '#' * k + '\n'})
            seen.add(normal(x[n]) if 0 <= n < len(x) else '')
        return len(seen) > 1

    def differ(self, case):
        x, y = self.both(case)
        d = first_difference(x, y)
        return d and (d, x, y)

    def reduce(self, case):
        if not (found := self.differ(case)):
            return case
        d, x, y = found
        want, left = family(d), self.tries
        wrong = set(re.findall(r'raises [\w.]+', x[0]))

        def good(new):
            nonlocal left
            left -= 1
            found = self.differ(new)
            return found and family(found[0]) == want and set(re.findall(r'raises [\w.]+', found[1][0])) <= wrong and (d[0] < 3 or found[1][-1].split('\n')[0] == x[d[0]].split('\n')[0])

        if d[0] == len(case['requests']) + 3:
            return case  # the requests at the same time
        if d[0] >= 3:
            one = {**case, 'requests': [case['requests'][d[0] - 3]]}
            if not good(one):
                return case
            case = one
        elif d[0] >= 0:
            case = {**case, 'requests': []}
        for _ in range(3):
            tree = ast.parse(case['source'])
            text, moved = ast.unparse(tree), False
            steps = edits(tree)
            keep = None
            while left > 0:
                try:
                    steps.send(keep)
                except StopIteration:
                    break
                keep = False
                try:
                    new = ast.unparse(tree)
                    ast.parse(new)
                except Exception:
                    continue
                if new != text and good({**case, 'source': new}):
                    keep, text, moved = True, new, True
            if moved:
                case = {**case, 'source': text}
            else:
                break
        left = max(left, self.tries // 4)
        if case['requests']:
            q = case['requests'][0]
            moved = True
            while moved and left > 0:
                moved = False
                for new in self.requests_below(q):
                    if left <= 0:
                        break
                    if good({**case, 'requests': [new]}):
                        q, moved = new, True
                        break
            case = {**case, 'requests': [q]}
        return case

    @staticmethod
    def requests_below(q):
        for k in 'chunk', 'turn':
            if q.get(k):
                yield {**q, k: 0}
        for i in range(len(q['headers'])):
            yield {**q, 'headers': q['headers'][:i] + q['headers'][i + 1 :]}
        path, _, query = q['target'].partition('?')
        parts = query.split('&')
        for i in range(len(parts) if query else 0):
            rest = '&'.join(parts[:i] + parts[i + 1 :])
            yield {**q, 'target': path + ('?' + rest if rest else '')}
        try:
            v = json.loads(q['body'].encode('latin-1'))
            for x in smaller(v):
                yield {**q, 'body': json.dumps(x)}
        except ValueError:
            n = len(q['body'])
            size = n // 2
            while size:
                for i in range(0, n, size):
                    yield {**q, 'body': q['body'][:i] + q['body'][i + size :]}
                size //= 2


class Traced(Child):
    """A Python whose cases are written to a file: before each the seed, the side and the number of requests, after it the resident memory."""

    def __init__(self, command, seconds, temp, side, file):
        super().__init__(command, seconds, temp)
        self.side, self.file = side, file

    def run(self, case):
        if self.file is None:
            return super().run(case)
        self.file.write(f'{case["id"]} {self.side} {len(case["requests"])} requests ')
        self.file.flush()
        out = super().run(case)
        size = subprocess.run(['ps', '-o', 'rss=', '-p', str(self.process.pid)], capture_output=True, text=True).stdout.strip() if self.process else ''
        self.file.write(f'{int(size or 0) // 1024} MB\n')
        self.file.flush()
        return out


def make(seed, first, count):
    """The case of a seed. The requests come from the document of the original."""
    case = {'id': seed, 'source': Maker(seed).application(), 'requests': []}
    x = first.run(case)
    if len(x) == 3:
        asker = Asker(seed, x[1], json.loads(x[2]))
        case['requests'] = asker.requests(count)
        # The document does not say everything: a request that is not right after all is made anew, up to five times.
        for _ in range(5):
            x = first.run(case)
            for i, op in list(asker.good.items()):
                if len(x) > i + 3 and re.match(r'status \[4(22|00|99)', x[i + 3]):
                    case['requests'][i] = asker.request(*op, False)
                else:
                    del asker.good[i]
    return case


def main():
    a = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    a.add_argument('--site', required=True)
    a.add_argument('--path', action='append', default=[])
    a.add_argument('--python', help='the binary of orochi; without it the original is compared with itself')
    a.add_argument('--seed', type=int, default=1)
    a.add_argument('--cases', type=int, default=200)
    a.add_argument('--requests', type=int, default=6, help='requests for each endpoint (default 6)')
    a.add_argument('--show', type=int, default=10, help='differences to reduce and print (default 10)')
    a.add_argument('--each', type=int, default=1, help='differences of the same kind to print (default 1)')
    a.add_argument('--seconds', type=float, default=20, help='seconds for a case (default 20)')
    a.add_argument('--tries', type=int, default=300, help='steps for reducing one difference (default 300)')
    a.add_argument('--source', action='store_true', help='print the application and the results of the original, too')
    a.add_argument('--record', help='write the cases with the results of the original to this file for fuzz_child.py and compare nothing; long cases and those that do not load are left out')
    a.add_argument('--trace', help='write the seed, the side and the memory of each case to this file')
    a.add_argument('--minutes', type=float, help='start no case after this time')
    o = a.parse_args()
    end = time.monotonic() + 60 * (o.minutes or 0)
    site, more = os.path.abspath(o.site), [os.path.abspath(p) for p in o.path]
    with tempfile.TemporaryDirectory() as temp:
        # orochi has its own pydantic_core.
        ours = os.path.join(temp, 'site')
        os.mkdir(ours)
        for name in os.listdir(site):
            if not name.startswith('pydantic_core'):
                os.symlink(os.path.join(site, name), os.path.join(ours, name))
        child = str(HERE / 'fuzz_child.py')
        trace = open(o.trace, 'w') if o.trace else None
        first = Traced([sys.executable, '-B', child, json.dumps([site, *more])], o.seconds, temp, 'original', trace)
        second = Traced([os.path.abspath(o.python), child, json.dumps([ours, *more])] if o.python else first.command, o.seconds, temp, 'orochi', trace)
        f = Fuzzer(first, second, o.tries)
        bad, shown, flaky, order, clean, asked, statuses, recorded = 0, collections.Counter(), [], 0, 0, 0, collections.Counter(), []
        kinds = collections.defaultdict(list)
        try:
            for n, seed in enumerate(range(o.seed, o.seed + o.cases)):
                if o.minutes and time.monotonic() > end:
                    o.cases = seed - o.seed
                    break
                if n % 200 == 199:
                    first.stop()  # the classes of the applications before
                    second.stop()
                case = make(seed, first, o.requests)
                x = first.run(case)
                clean += ' raises ' not in x[0]
                asked += len(case['requests'])
                statuses.update(re.findall(r'^status \[(\d*)', '\n'.join(x[3 : 3 + len(case['requests'])]), re.M))
                if o.source:
                    print(case['source'], *(json.dumps(q) + '\n' + r for q, r in zip(case['requests'], x[3:])), x[0], x[1], sep='\n')
                if o.record:
                    one = {**case, 'out': x}
                    if x[0] == '' and case['requests'] and len(json.dumps(one)) < 20000 and not f.varies(case, 1):
                        recorded.append(one)
                    continue
                y = second.run(case)
                d = first_difference(x, y)
                if d is None:
                    continue
                again = f.differ(case)
                if again is None or f.varies(case, d[0]):
                    flaky.append((seed, *around(d[1], d[2])[:2]))
                    continue
                if re.search(r'\b(frozen)?set\[|\{\'', case['source']) and sorted(d[1]) == sorted(d[2]) and 'set' in case['source']:
                    order += 1
                    continue
                bad += 1
                kinds[kind(d)].append(seed)
                if shown[kind(d)] >= o.each or sum(shown.values()) >= o.show:
                    continue
                shown[kind(d)] += 1
                small = f.reduce(case)
                d, x, y = f.differ(small) or again or (d, x, y)
                p, q, i = around(d[1], d[2])
                print(f'\n== seed {seed}\n{small["source"]}')
                if len(small['requests']) == 1:
                    print('#', json.dumps(small['requests'][0]))
                elif d[0] == len(small['requests']) + 3:
                    print('# all requests at the same time')
                elif d[0] >= 3:
                    print(f'# it differs only with the requests before it: {json.dumps(small["requests"][d[0] - 3])}')
                print(f'  result {d[0]}, column {i}\n  original: {p!r}\n  orochi:   {q!r}', flush=True)
        finally:
            first.stop()
            second.stop()
    if o.record:
        pathlib.Path(o.record).write_text('[\n' + ',\n'.join(json.dumps(r) for r in recorded) + '\n]\n')
    for k, seeds in kinds.items():
        print(f'{len(seeds)} x {k}: seeds {seeds[:8]}')
    if flaky:
        print('\nnot the same in a second run of orochi or of the original:', *(f'{s} {p!r} | {q!r}' for s, p, q in flaky[:20]), sep='\n  ')
    if order:
        print(f'\n{order} cases differ in the order of a set only')
    print(f'\n{bad} of {o.cases} applications differ (seeds {o.seed} to {o.seed + o.cases - 1}; {clean} load without an error; {asked} requests, answers of the original: {dict(statuses.most_common(12))})')
    return 1 if bad else 0


if __name__ == '__main__':
    sys.exit(main())
