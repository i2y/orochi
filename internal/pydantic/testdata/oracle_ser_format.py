import re
from datetime import datetime
from decimal import Decimal

from oraclelib import *

i, f = cs.int_schema(), cs.model_field

for when in 'always', 'unless-none', 'json', 'json-unless-none':
    ser(f'format, when_used={when}', cs.any_schema(serialization=cs.format_ser_schema('0.2f', when_used=when)), [1.234, None, 'x', Decimal('1.555')])
    ser(f'to-string, when_used={when}', cs.any_schema(serialization=cs.to_string_ser_schema(when_used=when)), [1.5, None, re.compile('x')])
ser('format of a date', cs.any_schema(serialization=cs.format_ser_schema('%Y')), [datetime(2020, 1, 2)])
ser('an empty format', cs.any_schema(serialization=cs.format_ser_schema('')), [5])
ser('keys with format', cs.dict_schema(cs.any_schema(serialization=cs.format_ser_schema('04d')), cs.any_schema(serialization=cs.to_string_ser_schema())), [{5: 1.5}])
for t in 'int', 'str', 'float', 'bool', 'none', 'bytes', 'bytearray', 'list', 'dict', 'datetime', 'url', 'uuid', 'json', 'any':
    ser(f'simple_ser_schema {t}', cs.any_schema(serialization=cs.simple_ser_schema(t)), [1, 'x'])


class N(Model):
    pass


n = N()
n.__dict__.update(a=5)
n.__pydantic_fields_set__, n.__pydantic_extra__, n.__pydantic_private__ = {'a'}, None, None
ser('model_ser_schema', cs.any_schema(serialization=cs.model_ser_schema(N, cs.model_fields_schema({'a': f(i)}))), [n, 1])
schemas(
    'wrong schemas',
    *(cs.any_schema(serialization=x) for x in ({'type': 'nope'}, {}, {'type': 'function-plain'}, {'type': 'function-plain', 'function': str, 'when_used': 'x'}, {'type': 'function-wrap'}, {'type': 'format'}, {'type': 'format', 'formatting_string': 1}, {'type': 'format', 'formatting_string': '', 'when_used': 'x'}, {'type': 'model'}, 5)),
    classes=[SchemaSerializer],
)
