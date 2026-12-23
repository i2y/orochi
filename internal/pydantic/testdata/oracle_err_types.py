from decimal import Decimal

from oraclelib import *
from pydantic_core._pydantic_core import list_all_errors

title('list_all_errors')
for e in list_all_errors():
    print(show(e))

title('the message of each type from its context')
context = {
    'attribute': 'x', 'error': 'an error', 'method_name': 'm', 'class_name': 'C', 'gt': 1.5, 'ge': 1, 'lt': Decimal('2.50'), 'le': 10**30, 'multiple_of': 0.1,
    'field_type': 'List', 'min_length': 1, 'max_length': 2, 'actual_length': 3, 'pattern': 'a+', 'expected': "'a' or 'b'", 'encoding': 'hex',
    'encoding_error': 'odd', 'tz_expected': 5, 'tz_actual': 6, 'class': 'K', 'tag': 't', 'discriminator': "'d'", 'expected_tags': "'a', 'b'",
    'expected_schemes': "'http'", 'expected_version': 4, 'max_digits': 1, 'decimal_places': 1, 'whole_digits': 2,
}
for e in list_all_errors():
    t = e['type']
    wanted = e['example_context']
    given = {k: ValueError('inner') if t in ('value_error', 'assertion_error') and k == 'error' else context[k] for k in wanted or ()} or None
    say(t, lambda: (lambda k: (k.type, k.message(), k.message_template, k.context))(PydanticKnownError(t, given)))
    if wanted:
        say('  no context', PydanticKnownError, t)
        say('  an empty context', PydanticKnownError, t, {})
        say('  wrong values', PydanticKnownError, t, {k: [] for k in wanted})
        say('  more than wanted', lambda: PydanticKnownError(t, {**given, 'more': 1}).context)
    else:
        say('  a context', lambda: PydanticKnownError(t, {'more': 1}).context)
say('an unknown type', PydanticKnownError, 'nope')
say('no argument', PydanticKnownError)
say('type 1', PydanticKnownError, 1)
