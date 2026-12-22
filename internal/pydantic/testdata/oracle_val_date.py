from datetime import date, datetime, time, timedelta, timezone
from decimal import Decimal

from oraclelib import *


class D(date):
    pass


utc = timezone.utc
nan = float('nan')
py = [date(2020, 1, 2), D(2020, 1, 2), datetime(2020, 1, 2), datetime(2020, 1, 2, 3), datetime(2020, 1, 2, tzinfo=utc), time(1), '2020-01-02', ' 2020-01-02', '2020-1-2', '20200102', '2020-13-01', '2020-02-30', '2020-00-10', '2020-01-02T00:00', '2020-01-02T00:00:00Z', '2020-01-02 00:00:00', '2020-01-02T01:00', '2020-01-02T00:00:00.000001', '2020-01-02x', '0000-01-01', '0001-01-01', '9999-12-31', '', 'x', '1577836800', '1577836800000', '1577836801', '-86400', '1577836800.0', '1.5', 0, 1577836800, 1577836800000, 1577836801, -86400, 86400.0, 0.5, 1e20, 2**70, nan, float('inf'), True, Decimal(86400), b'2020-01-02', b'\xff', None, [], (2020, 1, 2), '２０２０-01-02', '2020‐01‐02', -62135596800, 253402300799, 253402300800, 20000000000, 20000000001]
js = ['"2020-01-02"', '"x"', '"2020-01-02T00:00"', '"2020-01-02T01:00"', '1577836800', '1577836801', '0.0', 'null', 'true', '[]', '""']
st = ['2020-01-02', 'x', '1577836800', '']
check('date', cs.date_schema(), py, js, st)
one('strict in the schema', cs.date_schema(strict=True), [date(2020, 1, 2), datetime(2020, 1, 2), '2020-01-02', 0], ['"2020-01-02"', '0', '"2020-01-02T00:00"'], ['2020-01-02'])
bound = date(2020, 1, 2)
for name in 'gt', 'ge', 'lt', 'le':
    one(f'{name}=2020-01-02', cs.date_schema(**{name: bound}), [date(2020, 1, 1), bound, '2020-01-03', datetime(2020, 1, 2), 'x'], ['"2020-01-01"', '"2020-01-02"', '"2020-01-03"'])
one('all bounds', cs.date_schema(ge=date(2020, 1, 1), lt=date(2020, 2, 1)), ['2019-12-31', '2020-01-01', '2020-01-31', '2020-02-01'])
one('past', cs.date_schema(now_op='past'), ['2000-01-01', '3000-01-01', date(1, 1, 1)])
one('future', cs.date_schema(now_op='future'), ['2000-01-01', '3000-01-01', date(9999, 12, 31)])
one('past with an offset', cs.date_schema(now_op='past', now_utc_offset=3600), ['2000-01-01', '3000-01-01'])
for mode in 'seconds', 'milliseconds', 'infer':
    one(f'val_temporal_unit={mode}', cs.date_schema(), [86400, 86400000, '86400000', 1577836800, 1577836800000], ['86400000'], config={'val_temporal_unit': mode})
schemas(
    'wrong schemas',
    {'type': 'date', 'gt': 'x'},
    {'type': 'date', 'gt': '2020-01-01'},
    {'type': 'date', 'gt': 0},
    {'type': 'date', 'now_op': 'x'},
    {'type': 'date', 'now_op': 'past', 'now_utc_offset': 'x'},
    {'type': 'date', 'strict': 'x'},
)

title('time')
py = [time(1, 2, 3), time(1, 2, 3, 4, tzinfo=utc), datetime(2020, 1, 1, 1), date(2020, 1, 1), '01:02', '01:02:03', '1:2', '01:02:03.5', '01:02:03,5', '01:02:03.123456789', '010203', '24:00', '23:59:60', '01:60', '01:02Z', '01:02z', '01:02:03+01:30', '01:02:03-0130', '01:02:03+01', '01:02:03 +01:30', '01:02:03+24:00', '01:02+23:59', '', 'x', 'T01:02', '3661', '3661.5', 0, 3661, 3661.5, 3661.1234567, 86399, 86400, -1, -0.5, nan, float('inf'), True, 2**70, Decimal('3661.25'), b'01:02', None, [], timedelta(1)]
js = ['"01:02:03"', '"01:02:03.123456Z"', '"x"', '3661', '3661.5', '86400', '-1', 'null', 'true', '"3661"']
check('time', cs.time_schema(), py, js, ['01:02', 'x', '3661'])
bound = time(12)
for name in 'gt', 'ge', 'lt', 'le':
    one(f'time {name}=12:00', cs.time_schema(**{name: bound}), ['11:59', '12:00', '12:00:00.000001', '12:00Z', '13:00+02:00'], ['"12:01"'])
one('time gt=12:00Z', cs.time_schema(gt=time(12, tzinfo=utc)), ['12:01', '12:01Z', '13:01+02:00', '12:01-01:00'])
for tz in 'aware', 'naive', 0, 3600, -3600:
    one(f'time tz_constraint={tz}', cs.time_schema(tz_constraint=tz), ['12:00', '12:00Z', '12:00+01:00', '12:00-01:00', time(12), time(12, tzinfo=timezone(timedelta(hours=1)))])
for precision in 'truncate', 'error':
    one(f'time microseconds_precision={precision}', cs.time_schema(microseconds_precision=precision), ['01:02:03.123456', '01:02:03.1234567', '01:02:03.1234560', 3661.1234567], ['"01:02:03.1234567"'])
schemas('wrong time schemas', {'type': 'time', 'gt': 'x'}, {'type': 'time', 'tz_constraint': 'x'}, {'type': 'time', 'tz_constraint': 100000}, {'type': 'time', 'microseconds_precision': 'x'})
