package vm

// Tests of datetimemodule.go: Python programs that use the _datetime module
// (through Lib/datetime.py) run with orochi and with CPython 3.15, whose
// outputs must be the same.

import "testing"

func TestDatetimeIsTheCModule(t *testing.T) {
	checkSameAsCPython(t, `
import datetime, _datetime
print(datetime.datetime is _datetime.datetime)
print(datetime.date is _datetime.date, datetime.time is _datetime.time)
print(datetime.timedelta is _datetime.timedelta, datetime.timezone is _datetime.timezone)
print(datetime.tzinfo is _datetime.tzinfo, datetime.UTC is _datetime.UTC)
print(datetime.MINYEAR, datetime.MAXYEAR)
print(datetime.datetime.__module__, datetime.datetime.__name__)
print(type(datetime.date(2000, 1, 1).isocalendar()).__qualname__)
print(datetime.datetime_CAPI is _datetime.datetime_CAPI)
print(sorted(n for n in dir(_datetime) if not n.startswith('__')))
`)
}

func TestDatetimeTimedelta(t *testing.T) {
	checkSameAsCPython(t, `
from datetime import timedelta as td
import math
print(repr(td()), repr(td(1)), repr(td(0, 1)), repr(td(0, 0, 1)), repr(td(-1, 86399, 999999)))
print(td(days=1, seconds=2, microseconds=3, milliseconds=4, minutes=5, hours=6, weeks=7))
print(td(hours=-1.5), td(seconds=0.5), td(microseconds=0.5), td(microseconds=1.5), td(microseconds=2.5))
print(td(days=1.5, seconds=0.25), td(weeks=1e-3), td(milliseconds=-0.0005))
print(td.min, td.max, td.resolution)
print(td(1, 2, 3) + td(4, 5, 6), td(1, 2, 3) - td(4, 5, 6), -td(1, 2, 3), +td(1, 2, 3), abs(td(-1, 1)))
print(td(1, 2, 3) * 3, 3 * td(1, 2, 3), td(1, 2, 3) * 1.5, 0.25 * td(1, 2, 3), td(1) * -2)
print(td(1, 2, 3) // 7, td(1, 2, 3) / 7, td(1, 2, 3) / 0.5, td(10) // td(3), td(10) / td(4))
print(td(7, 5) % td(2), divmod(td(7, 5), td(2)), divmod(td(-7, 5), td(2, 1)))
print(td(1, 2, 3) < td(1, 2, 4), td(1) == td(0, 86400), td(1) != td(2), td(1) >= td(1), td(1) > td(0, 5))
print(td(1).total_seconds(), td(0, 0, 1).total_seconds(), td(-1, 0, -1).total_seconds())
print(td(1, 2, 3).days, td(1, 2, 3).seconds, td(1, 2, 3).microseconds)
print(bool(td()), bool(td(0, 0, 1)), hash(td(1, 2, 3)) == hash(td(1, 2, 3)), hash(td(1)) == hash(td(0, 86400)))
print(hash(td(1, 2, 3)), hash(td(-5)))
print(td(1) == 1, td(1) != "x")
for expr in ["td(1) < 1", "td(1) + 1", "1 - td(1)", "td(1) * td(1)", "td(1) / 'x'", "td(1) // 0", "td(1) / 0", "td(1) % 0",
             "td(1) // td()", "td(days=1e10)", "td(days=999999999) + td(1)", "td(days='1')", "td(1, 2, 3, 4, 5, 6, 7, 8)",
             "td(foo=1)", "td(days=float('nan'))", "td(days=float('inf'))", "td(days=1000000000)", "td(2**100)", "td(hours=2**40)",
             "td(1) * 1e300", "divmod(td(1), 1)", "td(1) % 1", "td(seconds=float('nan'))", "td(1).seconds = 3",
             "td(1) / 1e-300", "td(1) * (2**70)"]:
    try:
        print(ascii(expr), '->', eval(expr))
    except Exception as e:
        print(ascii(expr), '->', type(e).__name__, e)
class T(td):
    pass
x = T(days=2, hours=3)
print(type(x), repr(x), type(x + td(1)), type(x * 2), type(abs(x)), T() is T(), td() is td())
print(type(-x), type(+x), x == td(2, 3 * 3600), isinstance(x, td))
print(repr(T(0)), str(T(-1, 1, 1)))
import pickle, copy
for p in range(pickle.HIGHEST_PROTOCOL + 1):
    s = pickle.dumps(td(3, 4, 5), p)
    print(p, s, pickle.loads(s))
    s = pickle.dumps(x, p)
    print(p, s, repr(pickle.loads(s)))
print(td(3, 4, 5).__reduce__(), copy.copy(td(3)), copy.deepcopy(td(3, 4)))
print(td.__new__(td, 1, 2), td.__doc__)
print(td.__dict__['days'], td.days.__doc__)
print(td(1, 1, 1).__hash__() == hash(td(1, 1, 1)))
print(td(milliseconds=1e-300), td(microseconds=2**62), td(hours=2**34))
print(td(days=-999999999), td(seconds=-1), td(microseconds=-1), td(microseconds=-1000001))
print(str(td(days=1, microseconds=1)), str(td(days=-1)), str(td(days=2, hours=1)), str(td(hours=100)))
print(repr(td(days=0, microseconds=-1)), td(seconds=1e-7), td(seconds=-1e-7), td(seconds=1.9999995))
`)
}

func TestDatetimeDate(t *testing.T) {
	checkSameAsCPython(t, `
from datetime import date, timedelta as td, datetime
import pickle, copy, time, os
d = date(2026, 12, 17)
print(d, repr(d), d.year, d.month, d.day, d.weekday(), d.isoweekday(), d.toordinal(), d.isocalendar())
print(date.min, date.max, date.resolution, repr(date.max))
print(d + td(20), td(20) + d, d - td(20), d - date(2000, 2, 29), date(2000, 2, 29) - d)
print(d.isoformat(), str(d), d.ctime(), d.timetuple(), d.strftime('%Y/%m/%d %A %j %U %%'), format(d), format(d, '%d.%m.%y'))
print(d.replace(year=2000), d.replace(2001, 2, 3), d.replace(day=1), d.__replace__(month=1))
print(date.fromordinal(1), date.fromordinal(738000), date.fromordinal(3652059))
print(date.fromisoformat('2026-12-17'), date.fromisoformat('20261217'), date.fromisoformat('2026-W51-4'), date.fromisoformat('2026W514'), date.fromisoformat('2026-W51'), date.fromisoformat('2026W51'))
print(date.fromisocalendar(2026, 51, 4), date.fromisocalendar(2020, 53, 7), date.fromisocalendar(year=1, week=1, day=1))
print(d < date(2027, 1, 1), d == date(2026, 12, 17), d != date(2026, 12, 18), d >= date(2026, 12, 17), d > date(1, 1, 1))
print(d == datetime(2026, 12, 17), d != datetime(2026, 12, 17), d == 5)
print(hash(d) == hash(date(2026, 12, 17)), hash(d) == hash(date(2026, 12, 18)))
iso = d.isocalendar()
print(iso, tuple(iso), iso.year, iso.week, iso.weekday, iso == (2026, 51, 4), len(iso), type(iso).__name__, type(iso).__module__)
print(date(2021, 1, 3).isocalendar(), date(2020, 12, 31).isocalendar(), date(2024, 12, 30).isocalendar(), date(1, 1, 1).isocalendar(), date(9999, 12, 31).isocalendar())
print(iso.__reduce__(), type(iso)(2000, 1, 2))
for expr in ["date(0, 1, 1)", "date(10000, 1, 1)", "date(2000, 13, 1)", "date(2000, 0, 1)", "date(2000, 2, 30)", "date(2001, 2, 29)",
             "date(2000, 2)", "date('x', 1, 1)", "date(1, 2, 3, 4)", "date(year=2000, month=1)", "date(2000.5, 1, 1)", "date(2**40, 1, 1)",
             "date.fromordinal(0)", "date.fromordinal(3652060)", "date.fromordinal('x')", "date.fromordinal(2**40)",
             "date.fromisoformat('2026-1-1')", "date.fromisoformat(5)", "date.fromisoformat('2026-12-17x')", "date.fromisoformat('2026-W54-1')",
             "date.fromisoformat('2026-W01-8')", "date.fromisoformat('2026-W01-0')", "date.fromisoformat('0000-01-01')", "date.fromisoformat('2026-12-1')",
             "date.fromisoformat('2026\ud800')", "date.fromisoformat('')", "date.fromisoformat('2026W01-1')",
             "date.fromisocalendar(2026, 54, 1)", "date.fromisocalendar(2026, 1, 8)", "date.fromisocalendar(10000, 1, 1)", "date.fromisocalendar(2**40, 1, 1)", "date.fromisocalendar(2026, 1)",
             "d + 1", "d - 1", "d + d", "d * 2", "d < 1", "d < datetime(2026, 12, 17)", "d + td(10**9)", "date.max + td(1)", "date.min - td(1)", "td(1) - d",
             "d.replace(year=0)", "d.replace(foo=1)", "d.replace(2000, 1, 1, 1)", "d.strftime()", "d.strftime(1)", "d.strftime('%Y', 1)",
             "d.__format__(1)", "d.year = 3", "date.fromtimestamp('x')", "date.fromtimestamp(1e100)", "date.fromtimestamp(float('nan'))",
             "date.today().year > 2000", "date(2000, 1, 1).isoweekday(1)"]:
    try:
        print(ascii(expr), '->', eval(expr))
    except Exception as e:
        print(ascii(expr), '->', type(e).__name__, e)
os.environ['TZ'] = 'UTC'
time.tzset()
print(date.fromtimestamp(0), date.fromtimestamp(86400 * 365.25 * 40), date.fromtimestamp(-1), date.fromtimestamp(1e10))
class D(date):
    extra = 1
    def __new__(cls, *a, **k):
        print('new', a, k)
        return super().__new__(cls, *a, **k)
x = D(2000, 1, 31)
print(type(x), repr(x), type(x + td(1)), type(x.replace(day=1)), type(D.fromordinal(5)), type(D.fromisoformat('2000-01-01')), type(D.fromtimestamp(0)), type(D.today()))
print(type(D.fromisocalendar(2000, 1, 1)), x == date(2000, 1, 31), hash(x) == hash(date(2000, 1, 31)), type(x - td(1)), type(x - x))
for p in range(pickle.HIGHEST_PROTOCOL + 1):
    s = pickle.dumps(d, p)
    print(p, s, pickle.loads(s))
    s = pickle.dumps(x, p)
    print(p, s, repr(pickle.loads(s)))
    s = pickle.dumps(iso, p)
    print(p, s, repr(pickle.loads(s)))
print(d.__reduce__(), d.__reduce_ex__(4), copy.copy(d), copy.deepcopy(x), repr(copy.copy(iso)))
print(date.__new__(date, b'\x07\xea\x0c\x11'), date(b'\x07\xea\x0c\x11'), date('\x07\xea\x0c\x11'))
for bad in [b'\x07\xea\x0d\x11', b'\x07\xea\x0c', 'ĀĀ\x0c\x11', b'\x07\xea\x0c\x20', b'\x00\x00\x01\x01', b'\x00\x00\x01\xff']:
    try:
        print(repr(date(bad)))
    except Exception as e:
        print(type(e).__name__, e)
print(date.__doc__, date.fromordinal.__doc__, date.replace.__doc__, date.__replace__.__doc__)
print(date.__dict__['year'].__doc__, date.min.__class__)
`)
}

func TestDatetimeTimeAndTimezone(t *testing.T) {
	checkSameAsCPython(t, `
from datetime import time, timedelta as td, timezone, tzinfo, datetime, date
import pickle, copy
class Tz(tzinfo):
    def __init__(self, off, name=None, dst=None):
        self.off, self.name, self.d = off, name, dst
    def utcoffset(self, dt): return self.off
    def dst(self, dt): return self.d
    def tzname(self, dt): return self.name
    def __repr__(self): return 'Tz(%r)' % (self.off,)
    def __getinitargs__(self): return (self.off, self.name, self.d)
utc = timezone.utc
t = time(13, 5, 7, 123456)
print(t, repr(t), t.hour, t.minute, t.second, t.microsecond, t.tzinfo, t.fold, time(), repr(time(1)), repr(time(1, 2)), repr(time(1, 2, 3)))
print(time.min, time.max, time.resolution, repr(time.max))
print(t.isoformat(), t.isoformat('auto'), t.isoformat('hours'), t.isoformat('minutes'), t.isoformat('seconds'), t.isoformat('milliseconds'), t.isoformat('microseconds'), time(1).isoformat('milliseconds'))
print(t.strftime('%H:%M:%S.%f %p %I'), format(t, '%H-%M'), format(t), t.strftime('%z|%Z|%:z|%%|%y|%Y|%G|%F|%C'), t.strftime(''))
print(t.replace(hour=1), t.replace(tzinfo=utc), t.replace(fold=1), t.replace(microsecond=0, tzinfo=timezone(td(hours=-5), 'EST')), t.__replace__(minute=0))
at = t.replace(tzinfo=timezone(td(hours=5, minutes=30)))
print(at, repr(at), at.utcoffset(), at.dst(), at.tzname(), at.isoformat(), at.strftime('%H:%M %z %Z %:z'))
print(time.fromisoformat('13:05:07.123456'), time.fromisoformat('T13:05'), time.fromisoformat('130507'), time.fromisoformat('13:05:07,5'), time.fromisoformat('13:05:07.1234567890'),
      time.fromisoformat('13:05:07+05:30'), time.fromisoformat('13:05:07Z'), time.fromisoformat('13:05:07-0530'), time.fromisoformat('13'), time.fromisoformat('24:00'),
      time.fromisoformat('13:05:07.123+01:00:30.5'), time.fromisoformat('T130507.5-01'))
print(t < time(14), t == time(13, 5, 7, 123456), t != time(1), t >= time(13, 5, 7, 123456), time(1, tzinfo=utc) == time(1, tzinfo=timezone(td(0))))
print(time(1, tzinfo=utc) < time(2, tzinfo=timezone(td(hours=-1))), time(1, tzinfo=utc) == time(2, tzinfo=timezone(td(hours=1))), time(1) == time(1, tzinfo=utc), time(1) != time(1, tzinfo=utc))
print(hash(time(1, 2)) == hash(time(1, 2)), hash(time(1, 2)) == hash(time(1, 2, fold=1)), hash(time(1, tzinfo=utc)) == hash(time(2, tzinfo=timezone(td(hours=1)))))
print(hash(time(1, tzinfo=utc)), hash(time(1, tzinfo=timezone(td(hours=1)))))
print(t == 5, t != 5)
for expr in ["time(24)", "time(-1)", "time(0, 60)", "time(0, 0, 60)", "time(0, 0, 0, 1000000)", "time(0, 0, 0, 0, fold=2)", "time(0, 0, 0, 0, 5)", "time(0, 0, 0, 0, tzinfo=3)",
             "time('x')", "time(1, 2, 3, 4, utc, 6)", "time(foo=1)", "time(fold=1, hour=1)", "time(0, 0, 0, 0, utc, 1)", "time(1.5)",
             "time.fromisoformat('25:00')", "time.fromisoformat('24:01')", "time.fromisoformat('1:00')", "time.fromisoformat('13:05:07.')", "time.fromisoformat('13:05:07+')", "time.fromisoformat('13:05:07Zx')",
             "time.fromisoformat(5)", "time.fromisoformat('')", "time.fromisoformat('13.5')", "time.fromisoformat('13:05:07+25:00')", "time.fromisoformat('13:0507')", "time.fromisoformat('13:05:07:1')",
             "time.fromisoformat('13:05:07\ud800')", "time.fromisoformat('T')", "time.fromisoformat('13:05:07+05:30:30.123456789')", "time.fromisoformat('1305071')",
             "t.isoformat('x')", "t.isoformat(1)", "t.isoformat(timespec='x')", "t.isoformat('a', 'b')", "t.strftime()", "t.strftime(1)", "t < 1", "t < datetime(2000, 1, 1)",
             "time(1) < time(1, tzinfo=utc)", "time(tzinfo=Tz(5)).utcoffset()", "time(tzinfo=Tz(td(hours=25))).utcoffset()", "time(tzinfo=Tz(td(hours=-24))).utcoffset()", "time(tzinfo=Tz(td(hours=-23))).utcoffset()",
             "time(tzinfo=Tz(None, 5)).tzname()", "time(tzinfo=Tz(None, 'x', 5)).dst()", "time(tzinfo=Tz(None, 'x', td(1))).dst()", "t.replace(hour=24)", "t.replace(1, 2, 3, 4, None, 5)",
             "t.replace(foo=1)", "t.hour.real", "time(tzinfo=tzinfo()).utcoffset()", "time(tzinfo=tzinfo()).tzname()", "time(tzinfo=tzinfo()).dst()",
             "time(tzinfo=Tz(None)).isoformat()", "time(tzinfo=Tz(td(seconds=5, microseconds=5))).isoformat()", "time(tzinfo=Tz(td(seconds=-5))).isoformat()", "time(tzinfo=Tz(td(hours=-3, microseconds=-5))).isoformat('hours')"]:
    try:
        print(ascii(expr), '->', eval(expr))
    except Exception as e:
        print(ascii(expr), '->', type(e).__name__, e)
tt = time(1, 2, 3, 4, tzinfo=Tz(td(hours=3), 'a%b'))
print(tt.strftime('%Z %z %:z %f %%Z'), tt.isoformat(), repr(tt))
print(utc, repr(utc), timezone(td(hours=1)), repr(timezone(td(hours=1))), timezone(td(hours=-1, minutes=-30), 'X'), repr(timezone(td(hours=-1, minutes=-30), 'X')), timezone(td(seconds=1, microseconds=2)),
      repr(timezone(td(0), 'n')), timezone(td(0)) is utc, timezone(td(0), 'UTC') is utc, timezone.min, timezone.max, timezone(td(seconds=-1)), timezone(td(hours=-23, minutes=-59, seconds=-59, microseconds=-999999)))
print(utc.utcoffset(None), utc.tzname(None), utc.dst(None), utc.tzname(datetime(2000, 1, 1)), timezone(td(hours=3)).tzname(None), timezone(td(hours=3), 'name').tzname(None))
print(utc == timezone(td(0)), utc == timezone(td(0), 'x'), timezone(td(1, 0) - td(0, 1)) != utc, utc == 5, hash(utc) == hash(timezone(td(0), 'x')), utc < utc if False else 'skip')
print(utc.fromutc(datetime(2000, 1, 1, tzinfo=utc)), (z := timezone(td(hours=5))).fromutc(datetime(2000, 1, 1, tzinfo=z)), z.__getinitargs__(), utc.__getinitargs__())
for expr in ["timezone()", "timezone(1)", "timezone(td(1))", "timezone(td(hours=-24))", "timezone(td(hours=24))", "timezone(td(hours=1), 5)", "timezone(td(hours=1), name=5)", "timezone(td(hours=1), 'a', 'b')", "timezone(offset=td(hours=1), name='x')",
             "utc.fromutc(5)", "utc.fromutc(datetime(2000, 1, 1))", "utc.fromutc(datetime(2000, 1, 1, tzinfo=timezone(td(hours=1))))", "utc.utcoffset(5)", "utc.tzname(5)", "utc.dst(5)", "utc.x", "timezone.x = 1", "class X(timezone): pass",
             "tzinfo().utcoffset(None)", "tzinfo().tzname(None)", "tzinfo().dst(None)", "tzinfo().fromutc(5)", "tzinfo().fromutc(datetime(2000, 1, 1))", "tzinfo().fromutc(datetime(2000, 1, 1, tzinfo=Tz(None)))",
             "Tz(td(hours=1), None, td(0)).fromutc(datetime(2000, 1, 1, tzinfo=Tz(td(hours=1), None, td(0))))"]:
    try:
        print(ascii(expr), '->', eval(expr))
    except Exception as e:
        print(ascii(expr), '->', type(e).__name__, e)
for p in range(pickle.HIGHEST_PROTOCOL + 1):
    for o in [t, at, time(1, fold=1), time(2, tzinfo=timezone(td(hours=2), 'x')), utc, timezone(td(hours=-2)), tzinfo()]:
        s = pickle.dumps(o, p)
        r = pickle.loads(s)
        print(p, s, repr(r).split(' at 0x')[0], getattr(r, 'fold', None))
print(t.__reduce__(), t.__reduce_ex__(4), time(1, fold=1).__reduce_ex__(3), time(1, fold=1).__reduce_ex__(4), at.__reduce__())
print(copy.copy(t), copy.deepcopy(at), copy.copy(utc) is utc, repr(copy.deepcopy(time(1, fold=1))))
print(time(b'\x0d\x05\x07\x01\xe2\x40'), time(b'\x8d\x05\x07\x01\xe2\x40'), time('\x0d\x05\x07\x01\xe2\x40'), time(b'\x0d\x05\x07\x01\xe2\x40', utc))
for bad in [b'\x18\x05\x07\x01\xe2\x40', b'\x0d\x05\x07\x01\xe2', 'Ā\x05\x07\x01\xe2\x40']:
    try:
        print(repr(time(bad)))
    except Exception as e:
        print(type(e).__name__, e)
try:
    time(b'\x0d\x05\x07\x01\xe2\x40', 5)
except Exception as e:
    print(type(e).__name__, e)
class T(time):
    pass
x = T(1, 2, 3, tzinfo=utc)
print(repr(x), type(x.replace(hour=2)), type(T.fromisoformat('01:02')), x == time(1, 2, 3, tzinfo=utc), repr(pickle.loads(pickle.dumps(x))))
print(time.__doc__, time.strptime.__doc__, time.isoformat.__doc__, timezone.__doc__, tzinfo.__doc__, time.fromisoformat.__doc__, time.replace.__doc__)
print(time.strptime('10:20', '%H:%M'), time.strptime('10:20:30.5 +0100', '%H:%M:%S.%f %z'))
`)
}

func TestDatetimeDatetime(t *testing.T) {
	// orochi: compares with CPython 3.15: the messages of the argument
	// errors of fromisoformat and of its timezone field range checks are
	// its clinic's.
	checkSameAsCPython(t, `
from datetime import datetime, date, time, timedelta as td, timezone, tzinfo
import pickle, copy, os, time as _time
os.environ['TZ'] = 'UTC'
_time.tzset()
utc = timezone.utc
class Tz(tzinfo):
    def __init__(self, off, name=None, dst=None):
        self.off, self.name, self.d = off, name, dst
    def utcoffset(self, dt): return self.off
    def dst(self, dt): return self.d
    def tzname(self, dt): return self.name
    def __repr__(self): return 'Tz(%r)' % (self.off,)
    def __getinitargs__(self): return (self.off, self.name, self.d)
d = datetime(2026, 12, 17, 18, 30, 15, 123456)
print(d, repr(d), d.year, d.month, d.day, d.hour, d.minute, d.second, d.microsecond, d.tzinfo, d.fold)
print(datetime.min, datetime.max, datetime.resolution, repr(datetime.max), repr(datetime(2000, 1, 1, fold=1)))
print(d.date(), d.time(), d.timetz(), d.timetuple(), d.utctimetuple(), d.toordinal(), d.weekday(), d.isocalendar(), d.ctime())
print(d.isoformat(), d.isoformat(' '), d.isoformat('T', 'minutes'), d.isoformat(sep='x', timespec='milliseconds'), str(d), format(d, '%Y|%H'), d.strftime('%c|%x|%X|%a %b %d|%f'))
ad = d.replace(tzinfo=timezone(td(hours=9), 'JST'))
print(ad, repr(ad), ad.utcoffset(), ad.tzname(), ad.timestamp(), ad.astimezone(utc), ad.astimezone(timezone(td(hours=-3))), ad.utctimetuple(), ad.isoformat(), ad.strftime('%z %Z %:z'))
print(d.replace(year=2000, fold=1), d.replace(tzinfo=None), d.__replace__(hour=0), ad.astimezone(None), d.astimezone(utc), d.timestamp())
print(d + td(days=20, hours=7), d - td(microseconds=1), d - datetime(2000, 1, 1), ad - d.replace(tzinfo=utc), td(1) + d)
print(datetime.fromtimestamp(0, utc), datetime.fromtimestamp(1e9), datetime.fromtimestamp(1.5, timezone(td(hours=1))), datetime.fromtimestamp(-1.5), datetime.utcfromtimestamp(0) if False else 'x')
print(datetime.fromtimestamp(0.9999995, utc), datetime.fromtimestamp(1e-7, utc), datetime.fromtimestamp(253402300799, utc), datetime.fromtimestamp(-62135596800, utc))
print(datetime.combine(date(2000, 1, 2), time(3, 4, 5)), datetime.combine(date(2000, 1, 2), time(3, 4, tzinfo=utc)), datetime.combine(date(2000, 1, 2), time(3), tzinfo=utc), datetime.combine(datetime(2000, 1, 2, 5), time(3, fold=1)))
print(datetime.fromordinal(738000), datetime.fromisoformat('2026-12-17T18:30:15.123456+09:00'), datetime.fromisoformat('20261217T183015'), datetime.fromisoformat('2026-12-17'), datetime.fromisoformat('2026-12-17 18'),
      datetime.fromisoformat('2026-W51-4T18:30'), datetime.fromisoformat('2026-12-17T24:00'), datetime.fromisoformat('2026-12-17T18:30:15.5Z'), datetime.fromisoformat('2026-12-17é' if False else '2026-12-17x18:30'))
print(datetime.strptime('2026-12-17 18:30', '%Y-%m-%d %H:%M'), datetime.strptime('2026 +0900', '%Y %z'))
print(d < d + td(1), d == datetime(2026, 12, 17, 18, 30, 15, 123456), d != d, d >= d, d > d - td(1), ad == d.replace(tzinfo=timezone(td(hours=9))), ad == d.replace(tzinfo=utc), ad < d.replace(tzinfo=utc))
print(d == date(2026, 12, 17), d != date(2026, 12, 17), d == 5, ad != d)
print(hash(d) == hash(datetime(2026, 12, 17, 18, 30, 15, 123456)), hash(ad) == hash(d.replace(tzinfo=utc) - td(hours=9)), hash(d) == hash(d.replace(fold=1)))
print(hash(d), hash(ad), hash(datetime(2000, 1, 1, tzinfo=Tz(td(hours=1)))))
print(hash(datetime(2000, 1, 1, 0, 30, tzinfo=Tz(td(hours=1)))))
for expr in ["datetime(2000, 1)", "datetime(0, 1, 1)", "datetime(2000, 1, 1, 24)", "datetime(2000, 1, 1, 0, 60)", "datetime(2000, 1, 1, 0, 0, 60)", "datetime(2000, 1, 1, 0, 0, 0, 1000000)",
             "datetime(2000, 1, 1, tzinfo=5)", "datetime(2000, 1, 1, fold=2)", "datetime(2000, 1, 1, 0, 0, 0, 0, None, 1, 5)", "datetime(2000, 1, 1, foo=1)", "datetime('x')",
             "d < date(2000, 1, 1)", "d < 5", "d + d", "d - 1", "d - date(2000, 1, 1)", "d + 1", "d * 2", "datetime.max + td(1)", "datetime.min - td(1)", "ad - d", "d - ad", "d < ad", "d == ad",
             "datetime.fromtimestamp('x')", "datetime.fromtimestamp(1e100)", "datetime.fromtimestamp(float('nan'))", "datetime.fromtimestamp(0, 5)", "datetime.fromtimestamp(253402300800, utc)", "datetime.fromtimestamp(-62135596801, utc)",
             "datetime.utcfromtimestamp(0)", "datetime.utcnow().year > 2000", "datetime.now(5)", "datetime.now(utc).tzinfo", "datetime.now(tz=utc).tzinfo is utc", "datetime.now(1, 2)",
             "datetime.combine(1, 2)", "datetime.combine(date(2000, 1, 1), 5)", "datetime.combine(date(2000, 1, 1))", "datetime.combine(date(2000, 1, 1), time(), 5)", "datetime.combine(date(2000, 1, 1), time(), tzinfo=5)",
             "datetime.fromisoformat('2026-12-17T25:00')", "datetime.fromisoformat('2026-12-17T')", "datetime.fromisoformat('2026-12-17T18:30:')", "datetime.fromisoformat('x')", "datetime.fromisoformat(5)", "datetime.fromisoformat('2026-12-17T24:01')",
             "datetime.fromisoformat('2026-12-17T18:30+25:00')", "datetime.fromisoformat('2026-12-17T18:30\ud800')", "datetime.fromisoformat('2026-1-17')", "datetime.fromisoformat('2026-12-17 18:30:15.12345678901')", "datetime.fromisoformat('9999-12-31T24:00')",
             "datetime.fromordinal(0)", "datetime.fromordinal(3652060)", "datetime.strptime('x', '%Y')", "datetime.strptime(1, 2)",
             "d.astimezone(5)", "datetime.min.astimezone(utc)", "datetime.max.replace(tzinfo=timezone(td(hours=-1))).astimezone(utc)", "d.replace(hour=24)", "d.replace(foo=1)", "d.isoformat('xy')", "d.isoformat(timespec='z')", "d.isoformat(1)",
             "d.strftime()", "d.strftime(5)", "d.year = 1", "d.timestamp()", "ad.timestamp()", "d.utcoffset()", "datetime(2000, 1, 1, tzinfo=Tz(td(hours=25))).utcoffset()", "datetime(2000, 1, 1, tzinfo=Tz(5)).utcoffset()",
             "datetime(2000, 1, 1, tzinfo=Tz(None, 5)).tzname()", "datetime(2000, 1, 1, tzinfo=Tz(None, 'x', 5)).dst()", "datetime(2000, 1, 1, tzinfo=Tz(td(0), 'x', td(hours=1))).dst()", "datetime(2000, 1, 1, tzinfo=Tz(td(hours=-1), 'EST')).astimezone(utc)",
             "datetime(2000, 1, 1, tzinfo=Tz(td(hours=-1), 'EST')).utctimetuple()", "datetime(1, 1, 1, tzinfo=Tz(td(hours=1))).utctimetuple()", "datetime(1, 1, 1, tzinfo=Tz(td(hours=1))).astimezone(utc)",
             "datetime(2000, 1, 1, 12, tzinfo=Tz(td(hours=-1), 'E', td(0))).timetuple()", "datetime(2000, 1, 1, 12, tzinfo=Tz(td(hours=-1), 'E', td(hours=1))).timetuple()", "datetime(2000, 1, 1, 12, tzinfo=Tz(td(hours=-1), 'E', td(hours=1))).timetuple().tm_isdst",
             "datetime(2000, 1, 1, 12, tzinfo=Tz(td(hours=-1))).strftime('%Z|%z')", "datetime(2000, 1, 1, 12, tzinfo=Tz(td(hours=-1, minutes=-30, seconds=-15, microseconds=-5))).strftime('%z %:z')",
             "datetime(2000, 1, 1, tzinfo=tzinfo()).utcoffset()", "datetime(2000, 1, 1).dst()", "datetime(2000, 1, 1).tzname()"]:
    try:
        print(ascii(expr), '->', eval(expr))
    except Exception as e:
        print(ascii(expr), '->', type(e).__name__, e)
x = datetime(2000, 1, 1, 12, tzinfo=Tz(td(hours=-1), 'E', td(hours=1)))
print(x.timetuple(), x.utctimetuple(), x.astimezone(utc), x.astimezone(Tz(td(hours=2), 'Z', td(0))), x.timestamp(), x.dst(), x.tzname())
print(datetime(2000, 1, 1, fold=1).timestamp(), datetime(2000, 1, 1).astimezone().tzinfo, datetime(2000, 1, 1, tzinfo=utc).astimezone().tzinfo)
class Dt(datetime):
    def __new__(cls, *a, **k):
        r = super().__new__(cls, *a, **k)
        r.tag = 1
        return r
y = Dt(2000, 1, 31, 5, tzinfo=utc)
print(repr(y), type(y + td(1)), type(y.replace(day=1)), type(y.astimezone(utc)), type(y - td(1)), type(Dt.fromisoformat('2000-01-01')), type(Dt.fromtimestamp(0)), type(Dt.combine(date(2000, 1, 1), time())),
      type(Dt.fromordinal(5)), type(Dt.now()), type(Dt.strptime('2000', '%Y')), type(y.date()), type(y.time()), y == datetime(2000, 1, 31, 5, tzinfo=utc), type(Dt.utcfromtimestamp(0)))
for p in range(pickle.HIGHEST_PROTOCOL + 1):
    for o in [d, ad, datetime(2000, 1, 1, fold=1), datetime(2000, 1, 1, tzinfo=Tz(td(hours=2), 'x')), y]:
        s = pickle.dumps(o, p)
        r = pickle.loads(s)
        print(p, s, repr(r), r.fold)
print(d.__reduce__(), d.__reduce_ex__(4), datetime(2000, 1, 1, fold=1).__reduce_ex__(3), datetime(2000, 1, 1, fold=1).__reduce_ex__(4), ad.__reduce__())
print(copy.copy(d), copy.deepcopy(ad), repr(copy.copy(y)))
s = d.__reduce__()[1][0]
print(datetime(s), datetime(s, utc), datetime(s.decode('latin1')), datetime(bytes([s[0] | 128]) + s[1:]))
for bad in [s[:-1], s + b'x', bytes([s[0], s[1], 13]) + s[3:], bytes(s[:4]) + bytes([24]) + s[5:], 5, 'x' * 10 + 'Ā']:
    try:
        print(repr(datetime(bad)))
    except Exception as e:
        print(type(e).__name__, e)
print(datetime.__doc__, datetime.now.__doc__, datetime.fromisoformat.__doc__, datetime.replace.__doc__, datetime.astimezone.__doc__, datetime.combine.__doc__)
print(datetime.today().tzinfo, datetime.now().tzinfo, datetime.min.year, datetime(1, 1, 1).timestamp() if False else '')
`)
}

// The types are readied at start-up, so Python code reaches them before any
// import of datetime; CPython's _PyDateTime_InitTypes has put min, max and
// resolution in their dicts by then.
func TestDatetimeValuesOfTypesBeforeImport(t *testing.T) {
	checkSameAsCPython(t, `
import sys
assert 'datetime' not in sys.modules and '_datetime' not in sys.modules
def sub(name, base=object):
    return [c for c in base.__subclasses__() if c.__name__ == name and c.__module__ == 'datetime'][0]
date, time, td, tz = sub('date'), sub('time'), sub('timedelta'), sub('timezone', sub('tzinfo'))
print(repr(date.min), repr(date.max), repr(date.resolution))
print(repr(time.min), repr(time.max), repr(time.resolution))
print(repr(td.min), repr(td.max), repr(td.resolution))
print(repr(tz.utc), repr(tz.min), repr(tz.max))
dt = sub('datetime', date)
print(repr(dt.min), repr(dt.max), repr(dt.resolution))
import datetime
print(datetime.timezone.utc is datetime.UTC, datetime.date is date, datetime.date.min is date.min)
`)
}

// timedelta objects reached before the import work as CPython's do.
func TestDatetimeTimedeltaBeforeImport(t *testing.T) {
	checkSameAsCPython(t, `
import sys
td = [c for c in object.__subclasses__() if c.__name__ == 'timedelta' and c.__module__ == 'datetime'][0]
print(td(1, 2, 3).total_seconds(), td(hours=1.5, milliseconds=7), td.max.total_seconds(), td.min / td.resolution)
print('datetime' in sys.modules)
`)
}

// The fractional parts of the arguments of timedelta are added without a
// fused multiply-add, which arm64 has and which changed the half that is
// rounded to even.
func TestDatetimeTimedeltaFractions(t *testing.T) {
	checkSameAsCPython(t, `
from datetime import timedelta
for days in 0.1, 0.3, -0.7, 1e-6, 123.456:
    for us in 0, 0.5, 1.5, 2.5, -0.5:
        print(days, us, repr(timedelta(days=days, microseconds=us)), repr(timedelta(hours=days, seconds=days, microseconds=us)))
`)
}

// TestDatetimeYearZero checks ctime() of the year 0, which only the state
// of a pickle can hold. CPython reads before the start of an array.
func TestDatetimeYearZero(t *testing.T) {
	checkRaisesHere(t, `
from datetime import date, datetime
def t(f, *args):
    try: print(f(*args))
    except Exception as e: print(type(e).__name__, e)
t(date(b'\0\0\2\1').ctime)
t(datetime(b'\0\0\2\1\0\0\0\0\0\0').ctime)
t(date(b'\0\1\2\1').ctime)
`, `ValueError year must be in 1..9999, not 0
ValueError year must be in 1..9999, not 0
Thu Feb  1 00:00:00 0001
`)
}
