"""The validators url and multi-host-url: every setting, the kinds of input, Url objects as input, and the errors of wrong schemas."""

import enum
import itertools

from pydantic_core import MultiHostUrl, SchemaError, SchemaValidator, Url, ValidationError, core_schema as cs


def outcome(f):
    try:
        r = f()
    except ValidationError as e:
        return f'{e.title}: ' + '; '.join(f'{x["type"]} {x["loc"]} {x["msg"]} {x["input"]!r} {x.get("ctx")}' for x in e.errors(include_url=False))
    except Exception as e:
        return f'{type(e).__name__}: {e}'
    if isinstance(r, Url):
        return f'{r!r} {r.username} {r.password} {r.host} {r.port} {r.path} {r.query} {r.fragment}'
    if isinstance(r, MultiHostUrl):
        return f'{r!r} {r.hosts()} {r.path} {r.query} {r.fragment}'
    return repr(r)


URLS = ['http://a', 'http://a/', 'HTTP://u:p@a:80/x?q#f', 'http:a', 'foo:x', 'foo://', 'foo://a', 'foo:///x', 'foo://a:1/', 'file:///x', 'foo:/x', 'http://', '', 'x']
MULTI = URLS + ['foo://a,b', 'http://a,b:81', 'foo://u:p@a:1,b/x?q#f', 'http:\\\\a,b', 'foo://a,', 'foo://,a', ' foo://a,b ', 'foo://a,b:x', 'foo://a:x,b', 'http://a,b?c,d', 'foo://a\\x,b', 'http://a\\x,b', '9:a,b', ':a', 'f oo://a,b']
SETTINGS = [
    {},
    {'strict': True},
    {'max_length': 10},
    {'max_length': 0},
    {'allowed_schemes': ['foo']},
    {'allowed_schemes': ['HTTP', "a'b", 'é']},
    {'host_required': True},
    {'host_required': False},
    {'default_host': 'dh'},
    {'default_host': 'dh', 'host_required': True},
    {'default_host': 'münchen.de'},
    {'default_host': 'a b'},
    {'default_host': ''},
    {'default_host': 'dh:99'},
    {'default_host': '[::1]'},
    {'default_port': 80},
    {'default_port': 0},
    {'default_port': 5432},
    {'default_path': ''},
    {'default_path': '/'},
    {'default_path': 'x y?z#w'},
    {'default_path': '/../b'},
    {'default_host': 'dh', 'default_port': 1, 'default_path': '/db'},
    {'preserve_empty_path': True},
    {'preserve_empty_path': True, 'default_path': 'x'},
    {'preserve_empty_path': True, 'default_port': 81},
    {'preserve_empty_path': True, 'default_path': '/'},
    {'preserve_empty_path': False},
]
for schema, urls in ((cs.url_schema, URLS), (cs.multi_host_url_schema, MULTI)):
    for settings in SETTINGS:
        v = SchemaValidator(schema(**settings))
        print('#', v.title, settings)
        for u in urls:
            print('  ', repr(u), '->', outcome(lambda: v.validate_python(u)))


class Text(str):
    pass


class Color(str, enum.Enum):
    A = 'http://color'


class Plain(enum.Enum):
    A = 'http://plain'
    B = 1


class SubUrl(Url):
    pass


class SubMulti(MultiHostUrl):
    pass


print('# kinds of input')
INPUTS = [Text('http://a'), Color.A, Plain.A, Plain.B, b'http://a', bytearray(b'http://a'), b'\xff', 1.5, 1, None, ['http://a'], 'http://a/\udc80', '\udc80',
          Url('http://a'), Url('http://a', preserve_empty_path=True), SubUrl('http://a'), MultiHostUrl('http://a'), MultiHostUrl('http://a,b/x'), SubMulti('foo://a,b'), Url('foo:x'), MultiHostUrl('foo:///x')]
for schema in cs.url_schema, cs.multi_host_url_schema:
    for settings in ({}, {'strict': True}, {'default_host': 'dh', 'default_port': 9, 'default_path': 'p'}, {'max_length': 9}, {'preserve_empty_path': True}):
        v = SchemaValidator(schema(**settings))
        print('#', v.title, settings)
        for x in INPUTS:
            print('  ', repr(x), '->', outcome(lambda: v.validate_python(x)), '|', outcome(lambda: v.validate_python(x, strict=True)))
            try:
                print('      ', v.validate_python(x) is x, type(v.validate_python(x)).__name__)
            except ValidationError:
                pass
        for x in INPUTS:
            before = repr(x)
            outcome(lambda: v.validate_python(x))
            assert repr(x) == before
        for x in ('"http://a"', '"http:a"', '1', 'null', '[]', '{}', '"\\ud83d\\ude00"', 'x'):
            print('  json', x, '->', outcome(lambda: v.validate_json(x)), '|', outcome(lambda: v.validate_json(x, strict=True)))
        for x in ('http://a', 'http:a', ''):
            print('  strings', x, '->', outcome(lambda: v.validate_strings(x)), '|', outcome(lambda: v.validate_strings(x, strict=True)))
            print('  isinstance', x, '->', v.isinstance_python(x))

print('# the config')
for config in ({'strict': True}, {'url_preserve_empty_path': True}, {'url_preserve_empty_path': False}):
    for schema in cs.url_schema, cs.multi_host_url_schema:
        for settings in ({}, {'strict': False}, {'preserve_empty_path': False}, {'preserve_empty_path': True}):
            v = SchemaValidator(schema(**settings), config)
            print(config, v.title, settings, outcome(lambda: v.validate_python('http://a')), '|', outcome(lambda: v.validate_python('http:a')))

print('# wrong schemas')
WRONG = {
    'strict': [1, None], 'max_length': ['x', -1, None, 1 << 70], 'allowed_schemes': [[], ['a', 1], ('a',), None, 'a', ['\udc80']], 'host_required': [1, None],
    'default_host': [1, None, 'a,b', '\udc80'], 'default_port': ['x', None, -1, 65536, 1.5, 1 << 70], 'default_path': [1, None], 'preserve_empty_path': [1, None], 'other': [1],
}
for typ in 'url', 'multi-host-url':
    for key, values in WRONG.items():
        for value in values:
            try:
                SchemaValidator({'type': typ, key: value})
            except SchemaError as e:
                print(typ, key, ascii(value), '!', str(e))
            else:
                print(typ, key, ascii(value), 'is fine')
    # Which error comes first.
    for a, b in itertools.combinations([k for k in WRONG if k != 'other'], 2):
        value = {k: 5.5 for k in (a, b)}
        value = {k: ([], 5.5)[k != 'allowed_schemes'] for k in value} | {k: 'a,b' for k in value if k == 'default_host'}
        try:
            SchemaValidator({'type': typ, **value})
        except SchemaError as e:
            print(typ, a, b, '!', str(e))
        else:
            print(typ, a, b, 'is fine')
