from datetimelib import *
from oraclelib import *

texts = ['2022-06-07', '0001-01-01', '0000-01-01', '9999-12-31', '2024-02-29', '2023-02-29', '2022-13-01', '2022-00-01', '2022-06-00', '2022-06-31', '2022/06/07', '2022-6-7', '20220607', '2022-06-07x', ' 2022-06-07', '2022-06-07 ']
texts += ['2022-06-07T00:00:00', '2022-06-07T00:00', '2022-06-07T00:00:00Z', '2022-06-07T00:00:00.000000+02:00', '2022-06-07T00:00:00.0000001', '2022-06-07T00:00:00.000001', '2022-06-07T00:00:01', '2022-06-07T12:00', '2022-06-07T24:00', '2022-06-07T', '2022-06-07Tx']
texts += ['0000-01-01T00:00:00', '1654560000', '1654560001', '1654560000000', '1654560000001', '1654560000.0', '1654560000.5', '-62167219200', '-62167219201', '-62135596800', '253402300800', '20000000000', '20044800000', str(2**63), '1' * 30]
py = [date(2022, 6, 7), MyDate(2022, 6, 7), datetime(2022, 6, 7), MyDateTime(2022, 6, 7), datetime(2022, 6, 7, 0, 0, 0, 1), datetime(2022, 6, 7, tzinfo=UTC), datetime(2022, 6, 7, 1, tzinfo=CET)]
py += [datetime(2022, 6, 7, tzinfo=z) for z in zones] + [MyDateTime(2022, 6, 7, tzinfo=z) for z in zones]
py += [time(1), timedelta(1), *ints, *floats, *others, *texts, *strs, *bad_text, b'2022-06-07', b'1654560000', b'2022-06-07T00:00', bytearray(b'2022-06-07'), memoryview(b'2022-06-07').tobytes(), MyStr('2022-06-07'), MyBytes(b'2022-06-07')]
js = jsons + [f'"{t}"' for t in texts]
st = texts + strs + bad_text[:2] + [None, 1, date(2022, 6, 7), {}, {'a': '1'}]

check('date', cs.date_schema(), py, js, st)
one('date, strict in the schema', cs.date_schema(strict=True), py[:4] + ['2022-06-07', 0], ['"2022-06-07"', '"2022-06-07T00:00"', '"1654560000"', '0'], ['2022-06-07', '2022-06-07T00:00'])
one('date, strict in the config', cs.date_schema(), py[:4] + ['2022-06-07'], ['"2022-06-07T00:00"'], config={'strict': True})

numbers = [0, 86400, 86400000, 86400.0, '86400', '86400000', '86400.0', '86400000.0', 30_000_000_000, '30067200000', '0.0', 1.5]
for unit in 'seconds', 'milliseconds', 'infer':
    one(f'val_temporal_unit={unit}', cs.date_schema(), numbers, ['0', '86400', '"86400"', '86400000', '"86400000"', '"30067200000"', '86400.0'], ['86400', '86400000', '30067200000'], config={'val_temporal_unit': unit})

base = date(2022, 6, 7)
inputs = [date(2022, 6, 6), date(2022, 6, 7), date(2022, 6, 8), date(2021, 12, 31), date(2023, 1, 1), MyDate(2022, 6, 6), datetime(2022, 6, 8), datetime(2022, 6, 8, tzinfo=CET), datetime(2022, 6, 8, 1), '2022-06-06', '2022-06-08', '2022-06-08T00:00', '0000-01-01', 'x', None, 0]
for name in 'gt', 'ge', 'lt', 'le':
    check(f'{name}=date', cs.date_schema(**{name: base}), inputs, ['"2022-06-06"', '"2022-06-07"', '"2022-06-08"', '"2022-06-08T00:00"', '0'], ['2022-06-06', '2022-06-07', '2022-06-08'])
    for bound in '2022-06-07', b'2022-06-07', 1654560000, '1654560000000', datetime(2022, 6, 7), MyDate(2022, 6, 7), '0000-02-01', '2022-06-07T00:00':
        one(f'{name}={bound!r}', {'type': 'date', name: bound}, ['2022-06-06', '2022-06-07', date(2022, 6, 8)])
one('all bounds', cs.date_schema(gt=date(2020, 1, 1), ge=date(2020, 2, 1), lt=date(2020, 6, 1), le=date(2020, 5, 1)), [date(2020, m, 1) for m in range(1, 7)])

far = [date(1, 1, 1), date(1990, 1, 1), date(9999, 12, 31), '1990-01-01', '9998-01-01', '0000-01-01', 0, datetime(1990, 1, 1), 'x']
for op in 'past', 'future':
    for offset in {}, {'now_utc_offset': 0}, {'now_utc_offset': 3600}, {'now_utc_offset': -86399}:
        one(f'now_op={op} {offset}', cs.date_schema(now_op=op, **offset), far, ['"1990-01-01"', '"9998-01-01"'], ['1990-01-01', '9998-01-01'])
    for offset in 86400, -86400, 2**31 - 1, -(2**31):
        one(f'now_op={op} {offset}', cs.date_schema(now_op=op, now_utc_offset=offset), far[:2])

schemas('wrong schemas', *({'type': 'date', k: v} for k in ('le', 'lt', 'ge', 'gt') for v in ('x', None, 1.5, [], '2022-02-30', BadIndex(), '\ud800')))
schemas('wrong options', {'type': 'date', 'strict': 1}, {'type': 'date', 'now_op': 'x'}, {'type': 'date', 'now_op': 1}, {'type': 'date', 'now_op': None}, {'type': 'date', 'now_utc_offset': 2**40}, {'type': 'date', 'now_utc_offset': 'x'},
        {'type': 'date', 'now_op': 'past', 'now_utc_offset': 2**40}, {'type': 'date', 'now_op': 'past', 'now_utc_offset': 'x'}, {'type': 'date', 'now_op': 'past', 'now_utc_offset': 1.5}, {'type': 'date', 'now_op': 'past', 'now_utc_offset': None}, {'type': 'date', 'now_op': '\ud800'})
for unit in 'x', 1, None, 'Seconds', '\ud800':
    schemas(f'val_temporal_unit={unit!r}', {'type': 'date'}, config={'val_temporal_unit': unit})


class LyingDate(date):
    """A subclass whose attributes are not the ones of the date."""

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
for lies in {'year': 1999}, {'year': -1}, {'year': 65536}, {'year': 'x'}, {'year': 1.5}, {'month': 13}, {'month': 256}, {'day': 0}, {'day': 99}, {'day': AttributeError('no day')}, {'day': ValueError('odd')}, {'year': Index()}, {'year': True}:
    d = LyingDate(2022, 6, 7)
    d.lies = lies
    print(f'  {lies!r}'.replace(repr(lies.get('year')), show(lies.get('year'))))
    for schema in cs.date_schema(), cs.date_schema(gt=date(2000, 1, 1)), cs.date_schema(le=date(2030, 1, 1)):
        print(f'    -> {text(outcome(lambda: type(SchemaValidator(schema).validate_python(d)).__name__))}')
    r = outcome(lambda: SchemaValidator({'type': 'date', 'gt': d}) and 'built')
    print(f'    as a bound -> {r}')

title('the same object')
d, m = date(2022, 6, 7), MyDate(2022, 6, 7)
v = SchemaValidator(cs.date_schema())
print(v.validate_python(d) is d, v.validate_python(m) is m)
print([type(v.validate_python(x)) for x in (datetime(2022, 6, 7), MyDateTime(2022, 6, 7), '2022-06-07')])

title('exactness in a union')
v = SchemaValidator(cs.union_schema([cs.datetime_schema(), cs.date_schema()]))
w = SchemaValidator(cs.union_schema([cs.date_schema(), cs.datetime_schema()]))
for x in [date(2022, 6, 7), MyDate(2022, 6, 7), datetime(2022, 6, 7), MyDateTime(2022, 6, 7), '2022-06-07', '2022-06-07T00:00', '2022-06-07T01:00', 1654560000, 0, 'x']:
    print(f'  {show(x)} -> {outcome(v.validate_python, x)} | {outcome(w.validate_python, x)}')
