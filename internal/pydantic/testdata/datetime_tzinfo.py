import copy
import pickle
from itertools import product

from datetimelib import *
from oraclelib import *

from pydantic_core import TzInfo

title('the class')
print(TzInfo, TzInfo.__name__, TzInfo.__qualname__, TzInfo.__module__, TzInfo.__mro__, repr(TzInfo.__doc__), TzInfo.__text_signature__)
print(sorted(n for n in vars(TzInfo)))
for n in 'utcoffset', 'tzname', 'dst', 'fromutc', '__deepcopy__', '__reduce__':
    print(n, repr(getattr(TzInfo, n).__doc__), getattr(TzInfo, n).__text_signature__)
say('subclass', lambda: type('Sub', (TzInfo,), {}))
say('attribute of the class', lambda: setattr(TzInfo, 'x', 1) or delattr(TzInfo, 'x'))
say('attribute of an instance', lambda: setattr(TzInfo(1), 'x', 1))
say('slot of an instance', lambda: TzInfo(1).seconds)

title('constructor')
for args in [(), (0,), (0.0,), (-0.0,), (1,), (1.9,), (-1.9,), (0.5,), (3600.0,), (86399,), (86399.9,), (86399.99,), (86399.999,), (86399.9999,), (86400,), (-86399,), (-86399.999,), (-86400,), (1e10,), (-1e10,), (1e39,), (1e400,), (float('nan'),), (float('inf'),), (True,), (16777217,), (None,), ('1',), (timedelta(1),), (1, 2), (10**400,), (Float(),), (Index(),), (BadFloat(),), (Decimal('5.5'),), (1j,)]:
    say(f'TzInfo{show(args)[:60]}', lambda: repr(TzInfo(*args)))
say('keyword', lambda: repr(TzInfo(seconds=60)))
say('wrong keyword', lambda: TzInfo(offset=60))
say('both', lambda: TzInfo(60, seconds=60))

title('one object for UTC')
utc = TzInfo(0)
print([x is utc for x in (TzInfo(), TzInfo(0.0), TzInfo(0.9), TzInfo(1), copy.copy(utc), copy.deepcopy(utc), pickle.loads(pickle.dumps(utc)))])
one_ = TzInfo(1)
print([x is one_ for x in (TzInfo(1), copy.copy(one_), copy.deepcopy(one_))])

title('methods')
seconds = [0, 1, -1, 59, 60, -60, -61, 3600, -3600, 19800, -19800, 4000, -4000, 86399, -86399]
for s in seconds:
    z = TzInfo(s)
    print(s, repr(z), str(z), z.tzname(None), show(z.utcoffset(None)), z.dst(None), hash(z), z.__reduce__()[1:], f'{z} {z!r}')
for m in 'utcoffset', 'tzname', 'dst':
    f = getattr(TzInfo(60), m)
    for args in (), (None,), (5,), (datetime(2022, 6, 7),), (1, 2):
        say(f'{m}{show(args)}', f, *args)
    say(f'{m}(dt=None)', f, dt=None)

title('fromutc')
for dt in datetime(2022, 6, 7), datetime(2022, 6, 7, tzinfo=TzInfo(3600)), MyDateTime(2022, 6, 7, tzinfo=UTC), datetime(9999, 12, 31, 23, 59), datetime(1, 1, 1), date(2022, 6, 7), None, 5:
    say(f'+1 h: {show(dt)}', TzInfo(3600).fromutc, dt)
    say(f'-1 h: {show(dt)}', TzInfo(-3600).fromutc, dt)
say('astimezone', lambda: datetime(2022, 6, 7, 12, tzinfo=UTC).astimezone(TzInfo(19800)))
say('fromtimestamp', lambda: datetime.fromtimestamp(0, TzInfo(-3600)))
say('isoformat', lambda: datetime(2022, 6, 7, tzinfo=TzInfo(4000)).isoformat())
say('isoformat, UTC', lambda: datetime(2022, 6, 7, tzinfo=TzInfo(0)).isoformat())
say('strftime', lambda: datetime(2022, 6, 7, tzinfo=TzInfo(4000)).strftime('%z %Z'))
say('equal datetimes', lambda: datetime(2022, 6, 7, 1, tzinfo=TzInfo(3600)) == datetime(2022, 6, 7, tzinfo=UTC))
say('time', lambda: time(1, tzinfo=TzInfo(3600)) < time(1, tzinfo=TzInfo(0)))

title('comparison')
ops = {'==': lambda a, b: a == b, '!=': lambda a, b: a != b, '<': lambda a, b: a < b, '<=': lambda a, b: a <= b, '>': lambda a, b: a > b, '>=': lambda a, b: a >= b}
right = [TzInfo(0), TzInfo(3600), TzInfo(-3600), UTC, CET, timezone(timedelta(microseconds=600000)), timezone(timedelta(microseconds=-500000)), Zone(None), Zone(timedelta(hours=1)), Zone(timedelta(2)), Zone(5), Zone(ValueError('bad zone')), Bare(), None, 0, 3600, 'UTC', timedelta(0)]
for a, b in product([TzInfo(0), TzInfo(3600)], right):
    print(f'{a!r} {show(b)} ->', *(f'{n} {outcome(f, a, b)};' for n, f in ops.items()))
    print(f'  reversed ->', *(f'{n} {outcome(f, b, a)};' for n, f in ops.items()))
say('in a set', lambda: len({TzInfo(0), TzInfo(0), TzInfo(1), TzInfo(1), TzInfo(2)}))

title('copy and pickle')
for s in 0, 1, -19800, 86399:
    z = TzInfo(s)
    print(repr(copy.copy(z)), repr(copy.deepcopy(z)), [repr(pickle.loads(pickle.dumps(z, p))) for p in range(pickle.HIGHEST_PROTOCOL + 1)], pickle.dumps(z, 4))
say('deepcopy without a memo', lambda: TzInfo(1).__deepcopy__())
say('deepcopy with None', lambda: TzInfo(1).__deepcopy__(None))
say('deepcopy with a dict', lambda: repr(TzInfo(1).__deepcopy__({})))
say('deepcopy of a datetime', lambda: copy.deepcopy(datetime(2022, 6, 7, tzinfo=TzInfo(60))))
say('pickle of a datetime', lambda: pickle.loads(pickle.dumps(datetime(2022, 6, 7, tzinfo=TzInfo(60)))))
