"""Numbers of many sizes through the conversions between floats, integers, dates and durations: the results must not depend on the
processor (a multiplication and an addition done as one operation, a float that does not fit an integer). Prints a digest for each
group of values, and the first values of it."""
import datetime as dt
import hashlib
import json
import random
import struct

from pydantic_core import SchemaSerializer, SchemaValidator, ValidationError, core_schema as cs, from_json, to_json

r = random.Random(20261223)


def floats(n):
    for _ in range(n):
        k = r.randrange(6)
        if k == 0:
            yield struct.unpack('<d', r.getrandbits(64).to_bytes(8, 'little'))[0]
        elif k == 1:
            yield r.uniform(-1e5, 1e5)
        elif k == 2:
            yield round(r.uniform(-4e9, 4e9), r.randrange(8))
        elif k == 3:
            yield r.uniform(-3e14, 3e14)
        elif k == 4:
            yield r.choice([1, -1]) * 2.0 ** r.choice([31, 32, 53, 62, 63, 64, 65]) * r.choice([1, 1 + 2**-52, 1 - 2**-53])
        else:
            yield r.randrange(-10**6, 10**6) / r.choice([2, 3, 7, 10, 100, 1000])


def texts(n):
    for _ in range(n):
        digits = str(r.getrandbits(r.randrange(1, 90)))
        point = r.randrange(len(digits) + 1)
        yield r.choice(['', '-']) + (digits[:point] or '0').lstrip('0').rjust(1, '0') + '.' + (digits[point:] or '0') + r.choice(['', '', f'e{r.randrange(-340, 320)}'])


def durations(n):
    for _ in range(n):
        unit = r.choice(['D', 'W', 'H', 'M', 'S'])
        number = f'{r.randrange(0, 5000)}.{r.randrange(10**r.randrange(1, 12))}'
        yield r.choice(['', '-', '+']) + ('P' if unit in 'DW' else 'PT') + number + unit


def group(name, function, values):
    h, first = hashlib.sha256(), []
    for v in values:
        try:
            out = function(v)
            line = f'{v!r} {out!r}'
        except ValidationError as e:
            line = f'{v!r} {[(x["type"], x["msg"], x.get("ctx", {}).get("error")) for x in e.errors(include_url=False, include_input=False)]}'
        except Exception as e:
            line = f'{v!r} {type(e).__name__} {e}'
        h.update(line.encode() + b'\n')
        if len(first) < 3:
            first.append(line)
    print(name, h.hexdigest())
    for line in first:
        print('   ', line[:200])


def validator(schema):
    v = SchemaValidator(schema)
    return v.validate_python


def validator_in(config, schema):
    return SchemaValidator(schema, config).validate_python


N = 3000
group('int of a float', validator(cs.int_schema()), floats(N))
group('int of an integral float', validator(cs.int_schema()), (float(int(f)) if abs(f) < 1e300 else f for f in floats(N)))
for m in (0.1, 0.01, 0.3, 1 / 3, 1e-7, 7.0):
    group(f'multiple of {m}', validator(cs.float_schema(multiple_of=m)), (r.choice([f, round(f / m) * m if abs(f / m) < 1e300 else f]) for f in floats(N)))
group('datetime of a float', validator(cs.datetime_schema()), floats(N))
group('datetime of a text', validator(cs.datetime_schema()), (repr(f) for f in floats(N)))
group('datetime in milliseconds', validator_in({'val_temporal_unit': 'milliseconds'}, cs.datetime_schema()), (f * 1000 for f in floats(N)))
group('date of a float', validator(cs.date_schema()), (float(int(f / 86400)) * 86400 if abs(f) < 1e18 else f for f in floats(N)))
group('time of a float', validator(cs.time_schema()), (abs(f) % 90000 if abs(f) < 1e300 else f for f in floats(N)))
group('timedelta of a float', validator(cs.timedelta_schema()), floats(N))
group('timedelta of a text', validator(cs.timedelta_schema()), durations(N))
group('timedelta in a bound', validator(cs.timedelta_schema(ge=dt.timedelta(seconds=-100.5), lt=dt.timedelta(days=30, microseconds=1))), floats(N))
group('float of a text', validator(cs.float_schema()), texts(N))
group('float of a JSON text', lambda t: from_json(t), texts(N))
group('int of a JSON text', SchemaValidator(cs.int_schema()).validate_json, texts(N))
group('text of a float', lambda f: to_json(f, inf_nan_mode='constants'), floats(N))
group('floats in a list', lambda f: json.loads(to_json([f, -f], inf_nan_mode='null')), floats(N))
for mode in ('iso8601', 'seconds', 'milliseconds'):
    s = SchemaSerializer(cs.any_schema(), {'ser_json_temporal': mode})
    group(f'timedelta as {mode}', s.to_json, (dt.timedelta(microseconds=r.randrange(-10**r.randrange(1, 18), 10**r.randrange(1, 18))) for _ in range(N)))
    group(f'datetime as {mode}', s.to_json, (dt.datetime(1970, 1, 1, tzinfo=dt.timezone.utc) + dt.timedelta(microseconds=r.randrange(-6 * 10**16, 10**17)) for _ in range(N)))
    group(f'time as {mode}', s.to_json, (dt.time(r.randrange(24), r.randrange(60), r.randrange(60), r.randrange(10**6)) for _ in range(N)))
