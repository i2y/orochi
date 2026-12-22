import json

from datetimelib import *
from oraclelib import *

schemas_of = {
    'date': cs.date_schema(),
    'time': cs.time_schema(),
    'datetime': cs.datetime_schema(),
    'timedelta': cs.timedelta_schema(),
}
texts = ['2022-06-07', '2022-06-07T00:00', '2022-06-07T12:13:14Z', '12:13:14', '12:13+01:00', 'P1DT1S', '1 day', '86399', '1654560000', '1.5', '', 'x', '0000-01-01']
values = [date(2022, 6, 7), MyDate(2022, 6, 7), datetime(2022, 6, 7), MyDateTime(2022, 6, 7, 1, tzinfo=CET), time(12), MyTime(12, tzinfo=UTC), timedelta(1), MyDelta(1, 1), 0, 86399, 1.5, True, None, 'x', '2022-06-07', '12:13', b'P1D', '\ud800']

for name, schema in schemas_of.items():
    for strict in None, True:
        inner = {**schema, 'strict': strict} if strict else schema
        note = ', strict' if strict else ''
        check(f'keys of a dict: {name}{note}', cs.dict_schema(keys_schema=inner), [{x: 1} for x in values], [json.dumps({t: 1}) for t in texts], [{t: '1'} for t in texts])
    check(f'values of a dict: {name}', cs.dict_schema(values_schema=schema), [{'a': x} for x in values], [json.dumps({'a': t}) for t in texts + [0, 1.5, None, 2**63]], [{'a': t} for t in texts])
    check(f'list: {name}', cs.list_schema(schema), [values], [json.dumps(texts), '[0, 1.5, null, true, 1e30, 9223372036854775808]'])
    check(f'set: {name}', cs.set_schema(schema), [set(values[:1]), values[:4], ['2022-06-07', '2022-06-07T00:00']], [json.dumps(texts[:1] * 2)])
    one(f'nullable: {name}', cs.nullable_schema(schema), [None, *values[:3], 'x'], ['null', '"x"'])
one('several keys in JSON', cs.dict_schema(keys_schema=cs.date_schema()), js=['{"x": 1, "2022-06-07": 2, "y": 3, "2022-06-07T00:00": 4, "2022-06-08T01:00": 5}'])
one('key with a bound', cs.dict_schema(keys_schema=cs.date_schema(gt=date(2022, 1, 1))), js=['{"2021-06-07": 1, "2022-06-07": 2, "0000-06-07": 3}'])

pairs = [('date', 'datetime'), ('datetime', 'date'), ('time', 'datetime'), ('timedelta', 'time'), ('date', 'timedelta')]
for a, b in pairs:
    for mode in 'smart', 'left_to_right':
        check(f'union, {mode}: {a} or {b}', cs.union_schema([schemas_of[a], schemas_of[b]], mode=mode), values, [json.dumps(t) for t in texts + [0, 86399, 1.5]], texts)
    check(f'keys of a dict: {a} or {b}', cs.dict_schema(keys_schema=cs.union_schema([schemas_of[a], schemas_of[b]])), [{x: 1} for x in values], [json.dumps({t: 1}) for t in texts], [{t: '1'} for t in texts])
for other in cs.str_schema(), cs.int_schema(), cs.float_schema():
    for name, schema in schemas_of.items():
        check(f'union: {name} or {other["type"]}', cs.union_schema([schema, other]), values, [json.dumps(t) for t in texts + [0, 86399, 1.5]], texts)

title('repr')
bounds = {
    'date': [date(2022, 6, 7), '2022-06-08'],
    'time': [time(1, 2, 3, 4), time(1, tzinfo=CET), '12:13Z'],
    'datetime': [datetime(2022, 6, 7, 1, 2, 3, 4), datetime(2022, 6, 7, tzinfo=timezone(-timedelta(hours=1)))],
    'timedelta': [timedelta(1, 2, 3), timedelta(-1, 5), MyDelta(0)],
}
more = {
    'date': [{'now_op': 'past'}, {'now_op': 'future', 'now_utc_offset': -5}],
    'time': [{'tz_constraint': t} for t in ('naive', 'aware', 3600)] + [{'microseconds_precision': 'error'}],
    'datetime': [{'now_op': 'past', 'now_utc_offset': 0}, {'tz_constraint': 'naive'}, {'tz_constraint': -60, 'now_op': 'future'}, {'microseconds_precision': 'error'}],
    'timedelta': [{'multiple_of': timedelta(0, 1)}, {'microseconds_precision': 'error'}],
}
for name in schemas_of:
    options = [{}, {'strict': True}] + [{k: b} for k in ('le', 'lt', 'ge', 'gt') for b in bounds[name]] + more[name]
    for o in options:
        print(repr(SchemaValidator({'type': name, **o})))
    for unit in 'seconds', 'milliseconds', 'infer':
        print(repr(SchemaValidator({'type': name}, {'val_temporal_unit': unit})))
