from datetime import timedelta
from decimal import Decimal

from oraclelib import *


class T(timedelta):
    pass


nan = float('nan')
py = [timedelta(1, 2, 3), T(1), timedelta(-1, 5), 0, 1, -1, 1.5, -1.5, 0.0000015, 1e10, 1e20, 2**70, nan, float('inf'), True, Decimal('1.5')]
py += ['P1D', 'P1DT2H3M4.5S', '-P1D', '+P1D', 'PT1H', 'P1W', 'P1Y', 'P1M', 'P1Y2M3DT4H5M6S', 'p1d', 'P1.5D', 'PT1.5H', 'PT0.0000001S', 'P', 'PT', 'P1', '1D', 'P1DT', 'PT1M1H', '1 day', '2 days', '1 days 01:02:03', '1 day, 01:02:03', '1d 01:02:03', '-1 day 01:02', '01:02', '01:02:03', '1:02:03', '-01:02:03', '+01:02:03.5', '01:02:03.1234567', '25:00:00', '01:60:00', '100:00:00', 'P999999999D', 'P1000000000D', '1', '1.5', '-1', '', 'x', ' P1D', 'P1D ', b'P1D', b'\xff', None, [], '1 day 1 day']
js = ['"P1DT1S"', '"01:02:03"', '"x"', '1', '1.5', '-1.5', '1e20', '1e400', 'null', 'true', '[]', '"1.5"']
check('timedelta', cs.timedelta_schema(), py, js, ['P1D', 'x', '1'])
one('strict in the schema', cs.timedelta_schema(strict=True), [timedelta(1), 'P1D', 1], ['"P1D"', '1'], ['P1D'])
bound = timedelta(hours=1, microseconds=5)
for name in 'gt', 'ge', 'lt', 'le', 'multiple_of':
    one(f'{name}=1:00:00.000005', cs.timedelta_schema(**{name: bound}), [timedelta(hours=1), bound, 'PT2H', '02:00:00.00001', 3600, -1, 'x'], ['"PT1H1S"'])
for bound in timedelta(days=-1, hours=2), timedelta(days=3, seconds=4), timedelta(0), timedelta(days=400):
    one(f'gt={bound!r}: the message', cs.timedelta_schema(gt=bound), [timedelta(-500), timedelta(500)])
one('multiple_of=0.5 s', cs.timedelta_schema(multiple_of=timedelta(seconds=0.5)), [1, 1.5, 1.25, timedelta(-1), 0])
for precision in 'truncate', 'error':
    one(f'microseconds_precision={precision}', cs.timedelta_schema(microseconds_precision=precision), ['PT0.123456S', 'PT0.1234567S', '00:00:01.1234567', 1.1234567], ['"PT0.1234567S"'])
for mode in 'seconds', 'milliseconds', 'infer':
    one(f'val_temporal_unit={mode}', cs.timedelta_schema(), [1, 1500, 1.5, '1500'], ['1500'], config={'val_temporal_unit': mode})
schemas('wrong schemas', {'type': 'timedelta', 'gt': 'x'}, {'type': 'timedelta', 'gt': 1}, {'type': 'timedelta', 'multiple_of': timedelta(0)}, {'type': 'timedelta', 'microseconds_precision': 'x'}, {'type': 'timedelta', 'strict': 'x'})
