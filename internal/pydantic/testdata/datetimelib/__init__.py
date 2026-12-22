"""What the programs datetime_*.py share."""

from datetime import date, datetime, time, timedelta, timezone, tzinfo
from decimal import Decimal
from fractions import Fraction

UTC = timezone.utc
CET = timezone(timedelta(hours=1))


class MyDate(date):
    pass


class MyDateTime(datetime):
    pass


class MyTime(time):
    pass


class MyDelta(timedelta):
    pass


class MyStr(str):
    pass


class MyBytes(bytes):
    pass


class MyInt(int):
    pass


class MyFloat(float):
    pass


class Index:
    def __index__(self):
        return 86399


class Float:
    def __float__(self):
        return 1.25


class BadIndex:
    def __index__(self):
        raise ValueError('no index')


class BadFloat:
    def __float__(self):
        raise ValueError('no float')


class Zone(tzinfo):
    """A time zone whose utcoffset() returns or raises what it is given."""

    def __init__(self, offset):
        self.offset = offset

    def utcoffset(self, dt):
        if isinstance(self.offset, Exception):
            raise self.offset
        return self.offset

    def dst(self, dt):
        return None

    def tzname(self, dt):
        return 'zone'

    def __repr__(self):
        return f'Zone({self.offset!r})'


class Bare(tzinfo):
    """A time zone without methods."""

    def __repr__(self):
        return 'Bare()'


ints = [0, 1, -1, 86399, 86400, 1654560000, 1654560001, 20_000_000_000, 20_000_000_001, -20_000_000_000, -20_000_000_001, 253402300799, 253402300800, 253402300799000, 253402300800000]
ints += [-62167219200, -62167219201, -62135596800, -62135596801, -62167219200000, -62167219200001, 2**32 - 1, 2**32, 2**63 - 1, 2**63, -(2**63), -(2**63) - 1, 10**30, True, False]
floats = [0.0, -0.0, 0.5, -0.5, 1.5, 86399.999999, 86399.9999999, 86400.5, 1654560000.0, 1654560000.123456, 1654560000.1234567, 1654560000123.456, 20000000000.5, 253402300799.999999, 1e-7, 1e15, 1e19, -1e19, 1e300]
floats += [float('nan'), float('inf'), float('-inf')]
others = [Decimal('86399'), Decimal('1.5'), Decimal('1654560000.1234565'), Decimal('NaN'), Decimal('Infinity'), Decimal('1e400'), Fraction(1, 2), Index(), Float(), BadIndex(), BadFloat(), MyInt(5), MyFloat(5.5)]
others += [None, 1j, [], [1], {}, (1,), object, date, timedelta]
strs = ['', ' ', 'x', '-', '+', '.', '1.', '.5', '1e3', '1.5e3', 'nan', 'inf', '1_000', '٣', '\x00', '2020-01-01\x00', 'é2020-01-01']
bad_text = ['\ud800', '2020-01-01\udcff', b'\xff', b'']
zones = [None, UTC, CET, timezone(-timedelta(hours=5, minutes=30)), timezone(timedelta(seconds=90)), timezone(timedelta(microseconds=1)), Bare(), Zone(None), Zone(timedelta(0)), Zone(timedelta(seconds=1, microseconds=500000)), Zone(timedelta(1)), Zone(5), Zone('x'), Zone(ValueError('bad zone'))]
jsons = ['0', '1', '-1', '86399', '86400', '1654560000', '1654560001', '1654560000000', '1654560000.5', '1.5', '-0.5', '1e3', '1e400', str(2**63), str(10**30), 'NaN', 'Infinity', '-Infinity', 'true', 'false', 'null', '[]', '{}', '""', '"x"', '"\\ud800"', '"1654560000"']
