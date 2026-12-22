# Floats with thousands of digits, and with exponents that make up for them.
from pydantic_core import SchemaValidator, from_json


def show(name, f, *args):
    try:
        print(name, f(*args))
    except ValueError as e:
        print(name, type(e).__name__, str(e).split('\n')[1].split(',')[0] if '\n' in str(e) else e)


number = SchemaValidator({'type': 'float'})
stamp = SchemaValidator({'type': 'datetime'})
seconds = SchemaValidator({'type': 'timedelta'})
for digits in '9007199254740993', '17976931348623157', '1', '49':
    for zeros in 700, 790, 1000, 4000, 9999, 20000:
        for end in '', '.0', '.5':
            text = digits + '0' * zeros + end + f'e-{zeros}'
            name = f'{digits} {zeros} {end}:'
            show(name, number.validate_python, text)
            show(name, number.validate_python, '-' + text)
            show(name, number.validate_json, text)
            show(name, from_json, text.encode())
        text = '0.' + '0' * zeros + digits + f'e+{zeros + 5}'
        show(f'0.{digits} {zeros}:', number.validate_python, text)
        show(f'0.{digits} {zeros}:', from_json, text.encode())
for exponent in 2**63 - 1, 2**63, 10**30, 99999, 400:
    for text in f'1e{exponent}', f'1e-{exponent}', f'-1e{exponent}', f'-0.5e-{exponent}', f'0e{exponent}', f'0.0e-{exponent}', '.' + '0' * 900 + f'1e{exponent}':
        show(f'{text[:8]}{text[-24:]}', number.validate_python, text)
        show(f'{text[:8]}{text[-24:]}', number.validate_json, text)
for text in '1577836800' + '0' * 990 + '.5e-990', '1577836800.' + '0' * 990 + '5', '0' * 990 + '1577836800.5':
    show(f'{text[:5]}{text[-5:]}', stamp.validate_python, text)
    show(f'{text[:5]}{text[-5:]}', seconds.validate_python, text)
