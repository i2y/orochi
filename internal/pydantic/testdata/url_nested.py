"""The validators url and multi-host-url inside of dicts, lists and unions."""

from pydantic_core import MultiHostUrl, SchemaValidator, Url, ValidationError, core_schema as cs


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


print('# as keys, in lists and in unions')
v = SchemaValidator(cs.dict_schema(cs.url_schema(), cs.multi_host_url_schema()))
print(v.title, outcome(lambda: v.validate_python({'http://a': 'http://b', 'http://a/': 'foo://c,d'})), outcome(lambda: v.validate_json('{"http://a": "http://b", "x": "y"}')))
v = SchemaValidator(cs.list_schema(cs.url_schema(allowed_schemes=['https'])))
print(v.title, outcome(lambda: v.validate_python(['https://a', 'http://a', 1])))
for choices in ([cs.url_schema(), cs.str_schema()], [cs.str_schema(), cs.url_schema()], [cs.multi_host_url_schema(), cs.url_schema()], [cs.int_schema(), cs.url_schema(max_length=20)]):
    v = SchemaValidator(cs.union_schema(choices))
    for x in ('http://a', 'x', Url('http://a'), MultiHostUrl('http://a'), 5):
        print(v.title, repr(x), '->', outcome(lambda: v.validate_python(x)))
