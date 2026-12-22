# The repr of a serializer of a tagged union shows the hash of each tag as an
# unsigned integer.
import re

from pydantic_core import SchemaSerializer

for tag in 5, -5, 2**61 - 2, -(2**61) + 3:
    schema = {'type': 'tagged-union', 'discriminator': 'kind', 'choices': {tag: {'type': 'int'}, 0: {'type': 'str'}}}
    entries = re.findall(r'PyHashTableEntry \{.*?hash: (\S+),.*?value: (\d+)', repr(SchemaSerializer(schema)), re.S)
    print(tag, sorted(entries, key=lambda e: e[1]))
