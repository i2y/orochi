# bool, int, float and str from JSON values and from strings: the texts that
# are numbers, the errors, strict mode, and how closely a value matches, which
# a union shows.
import json

from pydantic_core import SchemaValidator, ValidationError, core_schema as cs


def show(f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
        return f'{type(r).__name__} {r!r}'
    except ValidationError as e:
        return ' | '.join(f"{x['type']} {x['loc']} {x['input']!r}"[:120] for x in e.errors(include_url=False))
    except Exception as e:
        return f'{type(e).__name__}: {e}'


def short(text):
    text = ascii(text)
    return text if len(text) < 200 else f'{text[:60]}...{text[-60:]} ({len(text)})'


SCHEMAS = {
    'bool': cs.bool_schema(),
    'int': cs.int_schema(),
    'float': cs.float_schema(),
    'str': cs.str_schema(),
    'str of numbers': cs.str_schema(coerce_numbers_to_str=True),
}
VALIDATORS = {name: SchemaValidator(schema) for name, schema in SCHEMAS.items()}

JSON = [
    'true', 'false', 'null', '[]', '{}', '[1]', '{"a": 1}', '0', '1', '2', '-0', '-1', '9223372036854775807', '-9223372036854775808',
    '9223372036854775808', '-9223372036854775809', '9007199254740993', '18014398509481985', '123456789012345678901234567890',
    '36893488147419107329', '1' + '0' * 308, '2' + '0' * 308, '1' + '0' * 309, '-1' + '0' * 400, '7' * 4300,
    '0.0', '-0.0', '1.0', '-1.0', '1.5', '2.0', '1e18', '1e19', '9223372036854775807.0', '-9223372036854775808.0', '9.3e18', '1e22', '1e300',
    '1e-7', '5e-324', '1.7976931348623157e308', '1e400', 'NaN', 'Infinity', '-Infinity', '0.1', '123456789.125', '100000000000000000000.5',
    # Half way between two shortest texts.
    '786611940535865.25', '-786611940535865.25', '3821040342435.65625', '91974838567405.125', '249309588090764.625', '786611940535865.75', '1125899906842624.125',
    '2251799813685248.25', '4503599627370497.5', '9007199254740993.0', '5e-324', '9007199254740992.0', '36028797018963972.0', '1152921504606847000.0', '2.0000000000000005e-300',
]
STRINGS = [
    '', ' ', '0', '1', '2', '-0', '+0', '+1', '-1', '+-1', '-+1', '--1', '++1', '- 1', '+', '-', '_', '__', '1_000', '1__000', '_1', '1_', '-_1', '-1_000',
    '+1_000', '0_1', '0_', '00', '000', '0_0', '0_00', '0__1', '007', '-007', '+007', '-0_07', '00_1.0', '0.0', '00.0', '0_.0', '1.', '1.0', '1.00', '1.50', '1_0.0',
    '1.0_0', '-1.0', '+1.0', '.0', '.5', '.', '-.', '-.5', '+.5', '5.', '-5.', '1..0', '1.0.0', '1.0.', ' 1 ', '\t1\n', '\xa01\u2003', '\u30001\x85', '\x1f1', '\u200b1',
    ' 1_000 ', '1 000', '0x10', '0b1', '1e5', '1E5', '1e+5', '1e-5', '1e', '1e+', 'e5', '.e5', '1.e5', '.1e5', '1e5.0', '1e_5', '1_0e1_0', '1e400', '-1e400', '1e-400',
    '1e99999', '1e100000', '-1e100000', '0e100000', '1e-100000', '1e00000000000000000001', '0.' + '0' * 200 + '1e201', '1' + '0' * 200 + 'e-200',
    'nan', 'NaN', 'NAN', '-nan', '+nan', 'inf', 'Inf', '-inf', '+inf', 'infinity', 'INFINITY', '-Infinity', 'infinit', 'nano', ' nan ', 'in_f', 'i', 'n',
    '0x1p4', '1p4', '1f', '1d', '1j', '\u0661', '\uff11', '1\u0660', '\xb2', '\xe9', '\u65e5\u672c', '1\x00', '\x001',
    '9223372036854775807', '9223372036854775808', '-9223372036854775808', '-9223372036854775809', '0009223372036854775808', '9223372036854775808.0',
    '1' * 4300, '1' * 4301, '0' + '1' * 4300, '0' + '1' * 4301, '-' + '1' * 4300, '-' + '1' * 4301, '+' + '1' * 4300, '1_' + '1' * 4299, '1_' + '1' * 4300, '1' * 4300 + '.0', '1' * 4301 + '.0', '0' * 5000, '0' * 5000 + '1',
    '9007199254740993', '0.1', '2.5e-324', '2.4703282292062328e-324', '1.7976931348623158e308', '1.7976931348623159e308', '9007199254740992.5', '9007199254740993.0000000000000000000001',
    'true', 'True', 'TRUE', 'tRuE', 't', 'T', 'y', 'Y', 'yes', 'YES', 'on', 'On', 'off', 'oFF', 'no', 'NO', 'n', 'f', 'F', 'false', 'False', ' true', 'true ', 'yess', 'o', 'of', '01', '\u0131', '\u212a', '\u017f', 'fal\u017fe',
]
for text in JSON + [json.dumps(s) for s in STRINGS]:
    print('json', short(text))
    for name, v in VALIDATORS.items():
        lax, strict = show(v.validate_json, text), show(v.validate_json, text, strict=True)
        print(f'  {name}:', short(lax), '=' if strict == lax else short(strict))
for text in STRINGS + ['\ud800', '1\udc00', {}, {'a': '1'}, 1, None, True, b'1', [1]]:
    print('strings', short(text))
    for name, v in VALIDATORS.items():
        lax, strict = show(v.validate_strings, text), show(v.validate_strings, text, strict=True)
        print(f'  {name}:', short(lax), '=' if strict == lax else short(strict))
