# How closely JSON values and strings match bool, int, float and str: a union
# in smart mode takes the closest.
from itertools import permutations

from pydantic_core import SchemaValidator, ValidationError, core_schema as cs

SCHEMAS = [cs.bool_schema(), cs.int_schema(), cs.float_schema(), cs.str_schema()]
VALUES = ['true', '0', '1', '2', '1.0', '1.5', '123456789012345678901234567890', 'NaN', '"1"', '"true"', '"1.0"', '"1.5"', '"x"', 'null']
for schemas in [*permutations(SCHEMAS, 2), *permutations(SCHEMAS, 3)]:
    v = SchemaValidator(cs.union_schema(list(schemas)))
    print(v.title)
    for method, values in (v.validate_json, VALUES), (v.validate_strings, [x.strip('"') for x in VALUES]):
        for x in values:
            try:
                r = method(x)
                print(' ', x, type(r).__name__, r)
            except ValidationError as e:
                print(' ', x, [(y['type'], y['loc']) for y in e.errors()])
