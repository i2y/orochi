from datetimelib import *
from oraclelib import *

texts = ['12:13:14', '12:13', '00:00:00', '23:59:59.999999', '12:13:14.1', '12:13:14,123', '12:13:14.123456', '12:13:14.1234567', '12:13:14.', '12:13:', '12:1', '1:13', '24:00', '24:00:00', '12:60', '23:59:60', '12-13', '121314', 'T12:13', '12:13Z', '12:13:14z', '12:13:14+01:00', '12:13:14-0530']
texts += ['12:13:14\u221201:00', '12:13:14\u225201:00', '12:13:14+1', '12:13:14+01', '12:13:14+01:', '12:13:14+01:0', '12:13:14+01:60', '12:13:14+23:59', '12:13:14+24:00', '12:13:14-24:00', '12:13:14+01:00x', '12:13:14Zx', '12:13:14 ', ' 12:13:14', '12:13:14 +01:00', '86399', '0']
py = [time(12, 13, 14, 15), MyTime(12, 13, 14, 15), *(time(12, tzinfo=z) for z in zones), date(2022, 6, 7), datetime(2022, 6, 7, 12), timedelta(1)]
py += [*ints, *floats, *others, *texts, *strs, *bad_text, b'12:13:14', b'12:13:14Z', bytearray(b'12:13'), MyStr('12:13'), MyBytes(b'12:13')]
check('time', cs.time_schema(), py, jsons + [f'"{t}"' for t in texts], texts + strs + bad_text[:2] + [None, 1, time(1), {}, {'a': '1'}])
one('time, strict in the schema', cs.time_schema(strict=True), [time(1), MyTime(1), '01:00', 1, 1.5], ['"01:00"', '1', '1.5', str(2**63)], ['01:00'])
one('time, strict in the config', cs.time_schema(), [time(1), '01:00'], ['"01:00"', '1'], config={'strict': True})
one('val_temporal_unit does nothing', cs.time_schema(), [1000, 1000.5], ['1000'], config={'val_temporal_unit': 'milliseconds'})

fractions = ['12:13:14.123456', '12:13:14.1234567', '12:13:14.12345678901234567890', '12:13:14,1234567Z']
for p in 'truncate', 'error', 'TRUNCATE', 'Error':
    one(f'microseconds_precision={p} in the schema', cs.time_schema(microseconds_precision=p), fractions + [1.1234567], [f'"{t}"' for t in fractions], fractions)
    one(f'microseconds_precision={p} in the config', cs.time_schema(), fractions[1:2], config={'microseconds_precision': p})
one('microseconds_precision: the schema wins', cs.time_schema(microseconds_precision='truncate'), fractions[1:2], config={'microseconds_precision': 'error'})

inputs = [time(12), time(12, 13, 14), time(12, 13, 14, 1), time(13), MyTime(11), time(12, 13, 14, tzinfo=UTC), time(12, 13, 14, tzinfo=CET), time(13, 13, 14, tzinfo=CET), time(12, 13, 14, tzinfo=timezone(-timedelta(hours=1))), '12:13', '12:13:14.000001', '12:13:14Z', '13:13:14+01:00', 43994, 43995.5, 'x', None]
for name in 'gt', 'ge', 'lt', 'le':
    check(f'{name}=naive', cs.time_schema(**{name: time(12, 13, 14)}), inputs, ['"12:13"', '"12:13:14"', '"12:13:15"', '43994'], ['12:13', '12:13:14Z', '12:13:15'])
    one(f'{name}=aware', cs.time_schema(**{name: time(12, 13, 14, tzinfo=UTC)}), inputs)
    for bound in '12:13:14.5', '12:13:14.5-05:30', b'12:13:14', 43994, 43994.25, MyTime(12, 13, 14, tzinfo=CET), time(12, 13, 14, tzinfo=Zone(None)):
        one(f'{name}={bound!r}', {'type': 'time', name: bound}, [time(12), time(14), '12:13:14Z'])

for tz in 'naive', 'aware', 0, 3600, -19800, 90, 10**6, True:
    one(f'tz_constraint={tz!r}', {'type': 'time', 'tz_constraint': tz}, [time(12, tzinfo=z) for z in zones] + ['12:13', '12:13Z', '12:13+01:00', '12:13-05:30', 5], ['"12:13"', '"12:13Z"', '5'], ['12:13', '12:13Z'])
one('bound and tz_constraint', cs.time_schema(gt=time(12), tz_constraint='aware'), ['11:00', '13:00', '11:00Z', '13:00Z'])

schemas('wrong schemas', *({'type': 'time', k: v} for k in ('le', 'lt', 'ge', 'gt') for v in ('x', None, [], 86400, '24:00', '12:13:14.1234567', time(1, tzinfo=Bare()), time(1, tzinfo=Zone(5)))))
schemas('wrong options', {'type': 'time', 'strict': 1}, {'type': 'time', 'microseconds_precision': 'x'}, {'type': 'time', 'microseconds_precision': 1}, {'type': 'time', 'microseconds_precision': None}, {'type': 'time', 'tz_constraint': 'x'},
        {'type': 'time', 'tz_constraint': 1.5}, {'type': 'time', 'tz_constraint': None}, {'type': 'time', 'tz_constraint': 2**40}, {'type': 'time', 'tz_constraint': 'wrong "quotes" \n'}, {'type': 'time', 'tz_constraint': []})
schemas('wrong microseconds_precision in the config', {'type': 'time'}, config={'microseconds_precision': 'x'})


class LyingTime(time):
    lies = {}

    def __getattribute__(self, name):
        lies = object.__getattribute__(self, 'lies')
        if name in lies:
            v = lies[name]
            if isinstance(v, Exception):
                raise v
            return v
        return super().__getattribute__(name)


title('subclasses with other attributes')
for name, value in [('hour', 1), ('hour', -1), ('hour', 256), ('hour', 99), ('hour', 'x'), ('minute', 1.5), ('second', 300), ('microsecond', 2**32), ('microsecond', -1), ('microsecond', 5_000_000), ('tzinfo', None), ('tzinfo', 5), ('tzinfo', CET), ('tzinfo', Zone('x')), ('tzinfo', ValueError('odd')), ('second', AttributeError('none'))]:
    t = LyingTime(12, 13, 14, 15, tzinfo=UTC)
    t.lies = {name: value}
    print(f'  {name}={show(value)}')
    for schema in cs.time_schema(), cs.time_schema(gt=time(2)), cs.time_schema(tz_constraint='aware'):
        print(f'    -> {outcome(lambda: type(SchemaValidator(schema).validate_python(t)).__name__)}')

title('the same object')
t, m = time(1, tzinfo=CET), MyTime(1)
v = SchemaValidator(cs.time_schema(ge=time(0)))
print(v.validate_python(t) is t, v.validate_python(m) is m)
print(show(v.validate_python('12:13Z').tzinfo), show(v.validate_python('12:13+05:30').tzinfo), type(v.validate_python('12:13Z').tzinfo))
