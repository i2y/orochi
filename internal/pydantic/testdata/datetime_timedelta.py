from datetimelib import *
from oraclelib import *

texts = ['P1Y2M3W4DT5H6M7.8S', 'P1.5Y', 'P1,5M', 'P1.123W', 'PT0.0000001S', 'PT1.9999999S', '-P1D', '+P1D', 'P', 'PT', 'P1', 'PD', 'P1X', 'PT1X', 'P1DT1MT1S', 'P1.1DT1S', 'p1d', 'P1D ', 'P999999999D', 'P1000000000D', '-P999999999DT1S', 'P999999999DT86399.999999S', 'P999999999DT86400S', 'P4294967296D', 'PT4294967295S', 'PT4294967296S', 'PT1000000000H']
texts += ['12:13:14', '1:13', '-1:13:14.5', '12:13:14.1234567', '12:13:14.123x', '24:00', '9999999999:00', '2400000000:00', '2400000001:00', '10000000000:00', '12:60', '12:13:60', '1x:13', '12:13:14Z', '3 days', '3day', '3d', '3 D, 12:13:14', '3 days 12:13', '3 days, 24:00', '-3 days 01:00', '3 weeks', '3', '86400', '1.5', '-3 dayx', '4294967296 days', ' 1 day']
exact = [timedelta(0), timedelta(1), timedelta(-1), timedelta(-1, 1, 1), timedelta(-1, 86399, 999999), timedelta(5, 6, 7), timedelta.max, timedelta.min, timedelta.resolution, -timedelta.resolution]
subs = [MyDelta(5, 6, 7), MyDelta(-1, 1, 1), MyDelta(0), MyDelta.max, MyDelta.min]
py = [*exact, *subs, date(2022, 6, 7), time(1), *ints, *floats, *others, 999999999 * 86400, 10**9 * 86400, -(10**9) * 86400, 86399999913600.5, 3.7e14, *texts, *strs, *bad_text, b'P1D', b'1 day', bytearray(b'P1D'), MyStr('P1D'), MyBytes(b'P1D')]
check('timedelta', cs.timedelta_schema(), py, jsons + [f'"{t}"' for t in texts], texts + strs + bad_text[:2] + [None, 1, timedelta(1), {}, {'a': '1'}])
one('timedelta, strict in the schema', cs.timedelta_schema(strict=True), [timedelta(1), MyDelta(1), 'P1D', 1, 1.5], ['"P1D"', '1', '1.5'], ['P1D'])
one('timedelta, strict in the config', cs.timedelta_schema(), [timedelta(1), 'P1D'], ['"P1D"', '1'], config={'strict': True})

fractions = ['00:00:00.123456', '00:00:00.1234567', '1 day, 00:00:00.123456789', 'PT0.1234567S', '123:00:00.1234567', '00:00:00.123456x']
for p in 'truncate', 'error':
    one(f'microseconds_precision={p}', cs.timedelta_schema(microseconds_precision=p), fractions + [0.1234567], [f'"{t}"' for t in fractions], fractions)
    one(f'microseconds_precision={p} in the config', cs.timedelta_schema(), fractions[1:2], config={'microseconds_precision': p})

inputs = [timedelta(1), timedelta(1, 1), timedelta(0, 86399, 999999), timedelta(-1), timedelta(-2), MyDelta(1), MyDelta(2), MyDelta(-1, 5), 'P1D', 'PT0S', '-PT0S', '-P1DT1S', 86400, 86399.5, -86400, 'x', None]
for name in 'gt', 'ge', 'lt', 'le':
    for bound in timedelta(1), timedelta(-1), timedelta(0):
        check(f'{name}={bound!r}', cs.timedelta_schema(**{name: bound}), inputs, ['"P1D"', '"P2D"', '"-P1D"', '86400', '0'], ['P1D', '-P2D'])
    for bound in 'P1DT1H1M1.000001S', b'2 days, 02:02:02.000002', 5, 5.5, MyDelta(1, 1), MyDelta(-1, 1, 1), timedelta(-1, 1, 1), timedelta.max, timedelta.min, '-P1.5D', '-PT0S', 'P1Y':
        one(f'{name}={bound!r}', {'type': 'timedelta', name: bound}, [timedelta(1), 'P400D', '-P400D'])
one('all bounds', cs.timedelta_schema(gt=timedelta(1), ge=timedelta(2), lt=timedelta(6), le=timedelta(5)), [timedelta(n) for n in range(1, 7)])

for m in timedelta(seconds=10), timedelta(microseconds=3), 'PT1.5S', 2, 0.5, timedelta(1), timedelta.max, MyDelta(0, 7):
    one(f'multiple_of={m!r}', {'type': 'timedelta', 'multiple_of': m}, [timedelta(0), timedelta(seconds=10), timedelta(seconds=-20), timedelta(seconds=3), timedelta(1), timedelta(1, 0, 1), MyDelta(0, 14), 'PT3S', 'PT1.5S', 6, timedelta.max, timedelta.min], ['"PT10S"', '3'])
one('multiple_of and a bound', cs.timedelta_schema(multiple_of=timedelta(seconds=5), gt=timedelta(seconds=10)), [timedelta(seconds=7), timedelta(seconds=10), timedelta(seconds=15)])

schemas('wrong schemas', *({'type': 'timedelta', k: v} for k in ('le', 'lt', 'ge', 'gt', 'multiple_of') for v in ('x', None, [], 10**20, 'P1000000000D', '\ud800')))
schemas('wrong multiple_of', *({'type': 'timedelta', 'multiple_of': v} for v in (timedelta(0), timedelta(-1), 0, '-PT1S')))
schemas('wrong options', {'type': 'timedelta', 'strict': 1}, {'type': 'timedelta', 'microseconds_precision': 'x'}, {'type': 'timedelta', 'microseconds_precision': 5})


class LyingDelta(timedelta):
    total = 5.5

    def total_seconds(self):
        if isinstance(self.total, Exception):
            raise self.total
        return self.total


title('subclasses with another total_seconds()')
for total in 5.5, 5, -5.5, 0.0, -0.0, 1e14, 1e300, float('inf'), float('nan'), 'x', None, True, ValueError('odd'), 86399.9999999, Float(), 10**400:
    d = LyingDelta(3)
    d.total = total
    print(f'  {show(total)[:40]}')
    for schema in cs.timedelta_schema(), cs.timedelta_schema(gt=timedelta(seconds=5)), cs.timedelta_schema(multiple_of=timedelta(seconds=5)):
        print(f'    -> {outcome(lambda: type(SchemaValidator(schema).validate_python(d)).__name__)}')
    r = outcome(lambda: SchemaValidator({'type': 'timedelta', 'gt': d}) and 'built')
    print(f'    as a bound -> {r}')

title('the same object')
d, m = timedelta(5, 6), MyDelta(5, 6)
v = SchemaValidator(cs.timedelta_schema(gt=timedelta(1)))
print(v.validate_python(d) is d, v.validate_python(m) is m)

title('str() of errors')
v = SchemaValidator(cs.timedelta_schema(gt=timedelta(1)))
for x in 'x', 'P1D', timedelta(1), MyDelta(1), 5, None:
    for f in v.validate_python, v.validate_strings:
        try:
            f(x)
        except ValidationError as e:
            print(text(str(e)))
