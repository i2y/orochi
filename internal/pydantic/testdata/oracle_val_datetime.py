import copy
import pickle
from datetime import date, datetime, time, timedelta, timezone, tzinfo
from decimal import Decimal

from oraclelib import *
from pydantic_core import TzInfo


class DT(datetime):
    pass


class TZ(tzinfo):
    def utcoffset(self, dt):
        return timedelta(hours=2)

    def __repr__(self):
        return 'TZ()'


class BadTZ(tzinfo):
    def utcoffset(self, dt):
        raise RuntimeError('from utcoffset')

    def __repr__(self):
        return 'BadTZ()'


utc = timezone.utc
nan = float('nan')
py = [datetime(2020, 1, 2, 3, 4, 5, 6), DT(2020, 1, 2), datetime(2020, 1, 2, tzinfo=utc), datetime(2020, 1, 2, tzinfo=TZ()), datetime(2020, 1, 2, fold=1), date(2020, 1, 2), time(1)]
py += ['2020-01-02T03:04:05', '2020-01-02 03:04:05', '2020-01-02t03:04:05z', '2020-01-02_03:04', '2020-01-02T03:04', '2020-01-02T03', '2020-01-02', '2020-01-02T', '20200102T030405', '2020-01-02T03:04:05.1', '2020-01-02T03:04:05,123456', '2020-01-02T03:04:05.123456789', '2020-01-02T03:04:05.', '2020-01-02T03:04:05Z', '2020-01-02T03:04:05+01:00', '2020-01-02T03:04:05-01:30', '2020-01-02T03:04:05+0100', '2020-01-02T03:04:05+01', '2020-01-02T03:04:05 +01:00', '2020-01-02T03:04:05+25:00', '2020-01-02T03:04:05-00:00', '2020-01-02T03:04:05\u221201:00', '2020-02-30T00:00', '2020-01-02T24:00', '2020-01-02T03:04:60', '2020-01-02T03:04x', ' 2020-01-02T03:04', '', 'x']
py += ['0', '1577836800', '1577836800.123', '1577836800123', '-1', '1e3', 0, 1577836800, 1577836800.5, 1577836800.123456, 1577836800123, 1577836800123.5, 20000000000, 20000000001, -20000000001, -1, -0.5, 1e20, -1e20, 2**70, nan, float('inf'), True, Decimal('1.5'), b'2020-01-02T03:04', b'\xff', None, [], -62135596800, -62135596801, 253402300799, 253402300800]
js = ['"2020-01-02T03:04:05"', '"2020-01-02T03:04:05.123456Z"', '"2020-01-02"', '"x"', '0', '1577836800.5', '1577836800123', '1e400', 'null', 'true', '[]', '"1577836800"']
check('datetime', cs.datetime_schema(), py, js, ['2020-01-02T03:04', 'x', '0'])
one('strict in the schema', cs.datetime_schema(strict=True), [datetime(2020, 1, 2), date(2020, 1, 2), '2020-01-02T03:04', 0], ['"2020-01-02T03:04"', '0', '"2020-01-02"'], ['2020-01-02T03:04'])
bound = datetime(2020, 1, 2)
for name in 'gt', 'ge', 'lt', 'le':
    one(f'{name}=2020-01-02', cs.datetime_schema(**{name: bound}), ['2020-01-01T23:59:59.999999', bound, '2020-01-02T00:00:00.000001', '2020-01-02', 'x', '2020-01-02T00:00Z', '2020-01-02T00:00+01:00'], ['"2020-01-03T00:00"'])
aware = datetime(2020, 1, 2, tzinfo=utc)
one('gt with a time zone', cs.datetime_schema(gt=aware), ['2020-01-02T00:30+01:00', '2020-01-02T00:30Z', '2020-01-02T00:30', aware.astimezone(timezone(timedelta(hours=5)))])
one('past', cs.datetime_schema(now_op='past'), ['2000-01-01T00:00', '3000-01-01T00:00', '2000-01-01T00:00Z', '3000-01-01T00:00+01:00', datetime(2000, 1, 1, tzinfo=TZ())])
one('future', cs.datetime_schema(now_op='future', now_utc_offset=-3600), ['2000-01-01T00:00', '3000-01-01T00:00', '2000-01-01T00:00Z'])
one('time zones that raise', cs.datetime_schema(gt=aware), [datetime(2020, 1, 3, tzinfo=BadTZ())])
for tz in 'aware', 'naive', 0, 3600, -5400:
    one(f'tz_constraint={tz}', cs.datetime_schema(tz_constraint=tz), ['2020-01-01T00:00', '2020-01-01T00:00Z', '2020-01-01T00:00+01:00', '2020-01-01T00:00-01:30', datetime(2020, 1, 1), datetime(2020, 1, 1, tzinfo=timezone(timedelta(hours=1))), datetime(2020, 1, 1, tzinfo=TZ())])
for precision in 'truncate', 'error':
    one(f'microseconds_precision={precision}', cs.datetime_schema(microseconds_precision=precision), ['2020-01-01T00:00:00.123456', '2020-01-01T00:00:00.1234567', 1.1234567], ['"2020-01-01T00:00:00.1234567"'])
for mode in 'seconds', 'milliseconds', 'infer':
    one(f'val_temporal_unit={mode}', cs.datetime_schema(), [1, 1577836800, 1577836800123, 1.5, '1577836800123'], ['1577836800123'], config={'val_temporal_unit': mode})
schemas('wrong schemas', {'type': 'datetime', 'gt': 'x'}, {'type': 'datetime', 'tz_constraint': 'x'}, {'type': 'datetime', 'tz_constraint': 1.5}, {'type': 'datetime', 'now_op': 'x'}, {'type': 'datetime', 'microseconds_precision': 'x'}, {'type': 'datetime', 'now_op': 'past', 'now_utc_offset': 1000000})

title('TzInfo')
v = SchemaValidator(cs.datetime_schema())
for x in 'Z', '+00:00', '+01:30', '-05:00':
    t = v.validate_python('2020-01-02T03:04:05' + x)
    z = t.tzinfo
    print(x, type(z).__name__, str(z), repr(z), z.utcoffset(t), z.tzname(t), z.dst(t), t.isoformat(), t.tzname(), hash(z) == hash(copy.copy(z)), copy.deepcopy(z) == z, pickle.loads(pickle.dumps(z)) == z, t == pickle.loads(pickle.dumps(t)))
    print('  ', t.astimezone(utc), z.fromutc(datetime(2020, 1, 1, tzinfo=z)))
for x in 0, 3600, -3600, 3600.5, 86399, 86400, -86400, 'x', None, 1e10, nan:
    say(f'TzInfo({x})', TzInfo, x)
say('TzInfo()', TzInfo)
z = TzInfo(3600)
print(z == TzInfo(3600), z == TzInfo(0), z == timezone(timedelta(hours=1)), timezone(timedelta(hours=1)) == z, z == 1, z < TzInfo(7200) if hasattr(TzInfo, '__lt__') and False else '')
say('order', lambda: TzInfo(0) < TzInfo(1))
say('fromutc of a naive datetime', z.fromutc, datetime(2020, 1, 1))
say('utcoffset(None)', z.utcoffset, None)
