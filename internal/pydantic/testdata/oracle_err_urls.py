import sys
import types

pydantic = types.ModuleType('pydantic')
pydantic.__version__ = '2.14.4'
sys.modules['pydantic'] = pydantic

from oraclelib import *

try:
    SchemaValidator(cs.list_schema(cs.no_info_before_validator_function(lambda v: [][0] if v == 0 else v, cs.int_schema(gt=5)))).validate_python(['x', 1, None])
except ValidationError as e:
    print(e)
    print(repr(e))
    print(e.errors())
    print(e.errors(include_url=False))
    print(e.json())
    print(e.json(include_url=False))
e = ValidationError.from_exception_data('T', [{'type': PydanticCustomError('mine', 'own'), 'input': 1}, {'type': 'missing', 'input': 1}])
print(e)
print(e.errors())
