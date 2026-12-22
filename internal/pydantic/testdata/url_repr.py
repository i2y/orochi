# The repr of a validator of URLs shows its settings.
from pydantic_core import SchemaValidator

for typ in 'url', 'multi-host-url':
    for settings in {}, {'strict': True}, {'preserve_empty_path': True}, {'max_length': 5, 'host_required': True}, {
        'allowed_schemes': ['a'], 'default_host': 'h"\n', 'default_port': 5, 'default_path': '/p',
    }:
        print(repr(SchemaValidator({'type': typ, **settings})))
    print(repr(SchemaValidator({'type': 'nullable', 'schema': {'type': typ}})))
    print(repr(SchemaValidator({'type': typ}, {'url_preserve_empty_path': True})))
