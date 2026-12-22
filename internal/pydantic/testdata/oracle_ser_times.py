from datetime import date, datetime, time, timedelta, timezone

from oraclelib import *

tz = timezone(timedelta(hours=5, minutes=30))
moments = [datetime(2020, 1, 2, 3, 4, 5), datetime(2020, 1, 2, 3, 4, 5, 60, tzinfo=timezone.utc), datetime(1969, 12, 31, 23, 59, 59, 500000), datetime(2020, 1, 2, tzinfo=tz), datetime(1, 1, 1), datetime(9999, 12, 31, 23, 59, 59, 999999)]
ser('datetime', cs.datetime_schema(), [*moments, date(2020, 1, 2), 'x', 1])
ser('date', cs.date_schema(), [date(2020, 1, 2), date(1, 1, 1), moments[0], 'x'])
ser('time', cs.time_schema(), [time(1, 2, 3), time(1, 2, 3, 400), time(1, tzinfo=timezone.utc), time(1, tzinfo=tz), 'x'])
deltas = [timedelta(0), timedelta(1), timedelta(1, 2, 3), timedelta(-1), timedelta(seconds=-0.5), timedelta(400, 3661), timedelta(microseconds=1), timedelta(milliseconds=1500), timedelta(days=999999999, hours=23)]
ser('timedelta', cs.timedelta_schema(), [*deltas, 1, 'x'])
for config in {'ser_json_timedelta': 'float'}, {'ser_json_temporal': 'seconds'}, {'ser_json_temporal': 'milliseconds'}, {'ser_json_temporal': 'iso8601', 'ser_json_timedelta': 'float'}, {'ser_json_temporal': 'milliseconds', 'ser_json_timedelta': 'float'}:
    title(f'{config}')
    for name, schema, values in ('datetime', cs.datetime_schema(), moments), ('date', cs.date_schema(), [date(2020, 1, 2), date(1960, 1, 1)]), ('time', cs.time_schema(), [time(1, 2, 3, 500)]), ('timedelta', cs.timedelta_schema(), deltas), ('any', cs.any_schema(), [moments[0], date(2020, 1, 2), time(1), deltas[1], {deltas[1]: moments[1], date(1970, 1, 2): time(0, 1)}]):
        x = SchemaSerializer(schema, config)
        for value in values:
            print(f'  {name} {value!r} -> {outcome(x.to_python, value, mode="json")} | {outcome(x.to_json, value)}')
