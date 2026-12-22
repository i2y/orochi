# The repr of a union whose custom error is one of the known types.
import re

from pydantic_core import SchemaValidator

for typ, context in [
    ('value_error', {'error': ValueError('x')}), ('assertion_error', {'error': AssertionError()}), ('int_type', None), ('int_type', {}),
    ('value_error', {'error': 2.5}), ('assertion_error', {'error': 'text'}), ('value_error', {'error': None}),
    ('greater_than', {'gt': 3}), ('less_than', {'lt': 2.5}), ('less_than', {'lt': 'text'}), ('less_than', {'lt': 2**70}), ('string_too_long', {'max_length': 2**64 - 1}), ('string_too_short', {'min_length': 3}), ('literal_error', {'expected': 'x"y'}),
    ('too_long', {'field_type': 'List', 'max_length': 5, 'actual_length': None}), ('too_long', {'field_type': 'List', 'max_length': 5, 'actual_length': 6}),
]:
    schema = {'type': 'union', 'choices': [{'type': 'int'}, {'type': 'str'}], 'custom_error_type': typ}
    if context is not None:
        schema['custom_error_context'] = context
    print(re.sub('0x[0-9a-f]+', '0x..', repr(SchemaValidator(schema))))
