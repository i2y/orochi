from datetimelib import *
from oraclelib import *

texts = ['2022-06-07T12:13:14', '2022-06-07t12:13', '2022-06-07 12:13:14.5', '2022-06-07_12:13:14,5Z', '2022-06-07T12:13:14.123456+01:00', '2022-06-07T12:13:14-0530', '2022-06-07T12:13:14\u221205:30', '2022-06-07T12:13:14+00:00', '2022-06-07T12:13:14-00:00', '2022-06-07T12:13:14+23:59']
texts += ['2022-06-07T12:13:14.1234567', '2022-06-07T24:00:00', '2022-06-07T23:59:60', '2022-06-07T12:60', '2022-06-07T12:13:14.', '2022-06-07T12:1', '2022-06-07T', '2022-06-07X12:13', '2022-02-30T12:13', '2022-13-01T12:13', '0000-01-01T12:13', '0001-01-01T00:00', '9999-12-31T23:59:59.999999', '2022-06-07T12:13:14+24:00', '2022-06-07T12:13:14+01:60', '2022-06-07T12:13:14+1', '2022-06-07T12:13:14x', '2022-06-07T12:13:14Zx', ' 2022-06-07T12:13']
texts += ['2022-06-07', '0000-01-01', '2022-06-31', '2022-06-07x', '1654560000', '1654560000.5', '1654560000.1234567', '1654560000123', '1654560000123.456', '1654560000123.4567', '-1.5', '20000000000', '20000000001', '253402300800', '-62167219200', '-62167219201', '-62135596801', str(2**63), '1' * 30, '1.0e400']
py = [datetime(2022, 6, 7, 12, 13, 14, 15), MyDateTime(2022, 6, 7, 12), datetime(2022, 6, 7, 1, fold=1), *(datetime(2022, 6, 7, 12, tzinfo=z) for z in zones), date(2022, 6, 7), MyDate(2022, 6, 7), time(1), timedelta(1)]
py += [*ints, *floats, *others, *texts, *strs, *bad_text, b'2022-06-07T12:13', b'2022-06-07', b'1654560000', bytearray(b'2022-06-07T12:13'), MyStr('2022-06-07T12:13'), MyBytes(b'2022-06-07T12:13')]
check('datetime', cs.datetime_schema(), py, jsons + [f'"{t}"' for t in texts], texts + strs + bad_text[:2] + [None, 1, datetime(2022, 6, 7), {}, {'a': '1'}])
one('datetime, strict in the schema', cs.datetime_schema(strict=True), py[:2] + [date(2022, 6, 7), '2022-06-07T12:13', 0], ['"2022-06-07T12:13"', '"2022-06-07"', '0', '0.5'], ['2022-06-07T12:13', '2022-06-07'])
one('datetime, strict in the config', cs.datetime_schema(), py[:2] + ['2022-06-07T12:13'], ['"2022-06-07"'], config={'strict': True})

fractions = ['2022-06-07T12:13:14.1234567', '2022-06-07 12:13:14,123456789Z', '1654560000.1234567', '1654560000123.4567', '1654560000.123456', '1.23e1', '1.234567e1']
for p in 'truncate', 'error':
    one(f'microseconds_precision={p}', cs.datetime_schema(microseconds_precision=p), fractions + [1654560000.1234567], [f'"{t}"' for t in fractions] + ['1654560000.1234567'], fractions)
    one(f'microseconds_precision={p} in the config', cs.datetime_schema(), fractions[:1], config={'microseconds_precision': p})

numbers = [0, 1500, -1500, 1500.25, -1500.25, '1500', '1500.25', '1500.1234', '1500.1234567', 1654560000, 1654560000000, 30_000_000_000, 30_000_000_000_000.5, '20000000001.5', '20000000000.5', 20_000_000_000.5, 253402300800, float('nan'), float('inf'), 2**63, date(2022, 6, 7)]
for unit in 'seconds', 'milliseconds', 'infer':
    one(f'val_temporal_unit={unit}', cs.datetime_schema(), numbers, ['1500', '1500.25', '"1500"', '30000000000', '"1500.1234"', str(2**63)], ['1500', '1500.25'], config={'val_temporal_unit': unit})

noon = datetime(2022, 6, 7, 12)
inputs = [datetime(2022, 6, 7, 11, 59), noon, datetime(2022, 6, 7, 12, 0, 0, 1), MyDateTime(2022, 6, 7, 11), *(datetime(2022, 6, 7, 12, tzinfo=z) for z in zones), *(MyDateTime(2022, 6, 7, 12, tzinfo=z) for z in zones[-8:]), datetime(2022, 6, 7, 13, tzinfo=CET), date(2022, 6, 7), date(2022, 6, 8), '2022-06-07T12:00', '2022-06-07T12:00Z', '2022-06-07T13:00:00.000001+01:00', '2022-06-08', '0000-01-01T00:00', 1654603200, 1654603200.5, 'x', None]
for name in 'gt', 'ge', 'lt', 'le':
    check(f'{name}=naive', cs.datetime_schema(**{name: noon}), inputs, ['"2022-06-07T12:00"', '"2022-06-07T12:00:01Z"', '1654603200'], ['2022-06-07T12:00', '2022-06-07T11:59'])
    one(f'{name}=aware', cs.datetime_schema(**{name: noon.replace(tzinfo=UTC)}), inputs)
    for bound in '2022-06-07T12:00:00.5', '2022-06-07T12:00-05:30', '2022-06-07T12:00:00.1234567', b'2022-06-07T12:00', 1654603200, 1654603200.25, date(2022, 6, 7), MyDateTime(2022, 6, 7, 12, tzinfo=CET), datetime(2022, 6, 7, 12, tzinfo=Zone(None)), datetime(2022, 6, 7, 12, tzinfo=Zone(timedelta(seconds=90))), '0000-01-01T00:00':
        one(f'{name}={bound!r}', {'type': 'datetime', name: bound}, [datetime(2022, 6, 7, 11), datetime(2022, 6, 7, 14), '2022-06-07T12:00Z'])

far = [datetime(1, 1, 1), datetime(1990, 1, 1, tzinfo=CET), datetime(9999, 12, 31), '1990-01-01T00:00', '9998-01-01T00:00Z', '0000-01-01T00:00', 0, date(1990, 1, 1), datetime(1990, 1, 1, tzinfo=Bare()), 'x']
for op in 'past', 'future':
    for offset in {}, {'now_utc_offset': 0}, {'now_utc_offset': 3600}, {'now_utc_offset': -86399}:
        one(f'now_op={op} {offset}', cs.datetime_schema(now_op=op, **offset), far, ['"1990-01-01T00:00"', '"9998-01-01T00:00Z"'], ['1990-01-01', '9998-01-01T00:00'])
    for offset in 86400, -86400, 2**31 - 1, -(2**31):
        one(f'now_op={op} {offset}', cs.datetime_schema(now_op=op, now_utc_offset=offset), far[:2])

for tz in 'naive', 'aware', 0, 3600, -19800, 90, 10**6, True:
    one(f'tz_constraint={tz!r}', {'type': 'datetime', 'tz_constraint': tz}, [datetime(2022, 6, 7, 12, tzinfo=z) for z in zones] + ['2022-06-07T12:13', '2022-06-07T12:13Z', '2022-06-07T12:13+01:00', '2022-06-07T12:13-05:30', '2022-06-07', 5], ['"2022-06-07T12:13"', '"2022-06-07T12:13Z"', '5'], ['2022-06-07T12:13', '2022-06-07T12:13Z'])
one('all of them', cs.datetime_schema(gt=datetime(1980, 1, 1), lt=datetime(2020, 1, 1), now_op='future', tz_constraint='aware'), ['1970-01-01T00:00', '1990-01-01T00:00', '1990-01-01T00:00Z', '2021-01-01T00:00'])

schemas('wrong schemas', *({'type': 'datetime', k: v} for k in ('le', 'lt', 'ge', 'gt') for v in ('x', None, [], '2022-06-07T24:00', '2022-06-07', datetime(2022, 6, 7, tzinfo=Bare()), datetime(2022, 6, 7, tzinfo=Zone(5)))))
schemas('wrong options', {'type': 'datetime', 'strict': 1}, {'type': 'datetime', 'microseconds_precision': 'x'}, {'type': 'datetime', 'tz_constraint': 'x'}, {'type': 'datetime', 'tz_constraint': 1.5}, {'type': 'datetime', 'now_op': 'x'}, {'type': 'datetime', 'now_op': 'past', 'now_utc_offset': 'x'})
for unit in 'x', 1:
    schemas(f'val_temporal_unit={unit!r}', {'type': 'datetime'}, config={'val_temporal_unit': unit})


class LyingDateTime(datetime):
    lies = {}

    def __getattribute__(self, name):
        lies = object.__getattribute__(self, 'lies')
        if name in lies:
            v = lies[name]
            if isinstance(v, Exception):
                raise v
            return v
        return super().__getattribute__(name)


class LyingDate(date):
    year = 5
    month = 6
    day = 77


title('subclasses with other attributes')
for name, value in [('year', 1), ('year', 0), ('year', 70000), ('month', 0), ('hour', 1), ('hour', 256), ('minute', 1.5), ('microsecond', 2**32), ('tzinfo', None), ('tzinfo', 5), ('tzinfo', CET), ('tzinfo', Zone('x')), ('tzinfo', ValueError('odd')), ('second', AttributeError('none'))]:
    t = LyingDateTime(2022, 6, 7, 12, 13, 14, 15, tzinfo=UTC)
    t.lies = {name: value}
    print(f'  {name}={show(value)}')
    for schema in cs.datetime_schema(), cs.datetime_schema(gt=noon), cs.datetime_schema(tz_constraint='aware'), cs.date_schema():
        print(f'    -> {outcome(lambda: type(SchemaValidator(schema).validate_python(t)).__name__)}')
print('  a date ->', outcome(SchemaValidator(cs.datetime_schema()).validate_python, LyingDate(2022, 6, 7)))

title('the same object')
t, m = datetime(2022, 6, 7, 1, tzinfo=CET, fold=1), MyDateTime(2022, 6, 7, 1)
v = SchemaValidator(cs.datetime_schema(ge=datetime(2000, 1, 1)))
print(v.validate_python(t) is t, v.validate_python(m) is m)
print(show(v.validate_python('2022-06-07T12:13Z').tzinfo), show(v.validate_python('2022-06-07T12:13+05:30').tzinfo), show(v.validate_python(1654560000).tzinfo))

title('str() of errors')
v = SchemaValidator(cs.datetime_schema(gt=noon, tz_constraint=3600))
for x in 'x', '2022-06-07', datetime(2022, 6, 7), '2022-06-07T13:00', '2022-06-07T13:00Z', datetime(2022, 6, 7, 13, tzinfo=Zone(ValueError('bad'))), None:
    try:
        v.validate_python(x)
    except ValidationError as e:
        print(text(str(e)))
