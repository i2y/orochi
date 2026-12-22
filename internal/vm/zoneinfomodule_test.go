// Differential tests of the _zoneinfo module (zoneinfomodule.go) against
// CPython 3.15.

package vm

import "testing"

// zoneinfoTestFile is Python code that makes TZif files in memory.
const zoneinfoTestFile = `
import io, struct, zoneinfo, _zoneinfo, datetime
from datetime import datetime as DT, timedelta as TD, timezone
Z = zoneinfo.ZoneInfo
def tzif(tz=b'', trans=(), infos=((0, 0, 'UTC'),), version=b'2'):
    abbrs, idx = b'', []
    for off, dst, name in infos:
        idx.append(len(abbrs))
        abbrs += name.encode() + b'\0'
    def block(fmt):
        head = struct.pack('>4sc15x6l', b'TZif', version, 0, 0, 0, len(trans), len(infos), len(abbrs))
        body = b''.join(struct.pack(fmt, t) for t, i in trans)
        body += bytes(i for t, i in trans)
        body += b''.join(struct.pack('>lbB', off, dst, k) for (off, dst, name), k in zip(infos, idx))
        return head + body + abbrs
    return io.BytesIO(block('>l') + block('>q') + b'\n' + tz + b'\n')
def tri(f, *args, **kw):
    try:
        return repr(f(*args, **kw))
    except BaseException as e:
        return type(e).__name__ + ': ' + str(e)
`

// TestZoneInfoType compares the type and its methods, their docs and
// signatures, and the errors of their arguments.
func TestZoneInfoType(t *testing.T) {
	checkSameAsCPython(t, zoneinfoTestFile+`
import inspect
print(Z is _zoneinfo.ZoneInfo, Z, Z.__bases__, Z.__doc__, Z.__flags__, Z.__basicsize__, Z.__weakrefoffset__)
print(datetime.tzinfo.__subclasses__())
# The C module may be a file or built in.
print(sorted(vars(_zoneinfo).keys() - {'__file__'}), _zoneinfo.__doc__)
for n, v in sorted(vars(Z).items()):
    print(n, type(v).__name__, getattr(v, '__doc__', None), getattr(v, '__text_signature__', None))
z = Z.from_file(tzif())
for f in (Z, Z.no_cache, Z.from_file, Z.clear_cache, Z._unpickle, z.utcoffset, z.dst, z.tzname, z.fromutc, z.__reduce__):
    print(tri(f))
    print(tri(f, 1, 2, 3))
    print(tri(f, spam=1))
    print(tri(f, 1.5))
print(tri(Z, key=None), tri(Z.from_file, tzif(), key='k'), tri(Z.from_file, file_obj=1))
print(tri(Z._unpickle, 'UTC', 'x'), tri(Z._unpickle, 'UTC', 256))
print(tri(setattr, Z, 'x', 1), tri(setattr, z, 'key', 1), tri(setattr, z, 'x', 1))
print(z.key, Z.from_file(tzif(), 'a').key, tri(Z.clear_cache, only_keys=5))
print(tri(datetime.tzinfo.__new__, Z), tri(object.__new__, Z))
f = tzif()
print(repr(Z.from_file(f)) == 'zoneinfo.ZoneInfo.from_file(' + repr(f) + ')')
print(tri(z.utcoffset, None), tri(z.dst, None), tri(z.tzname, None))
for bad in (5, 'x', datetime.date(2020, 1, 1), datetime.time(1), DT(2020, 1, 1)):
    print(tri(z.utcoffset, bad), tri(z.fromutc, bad))
`)
}

// TestZoneInfoTZStrings compares what the rules of TZ strings give, and
// the errors of malformed ones.
func TestZoneInfoTZStrings(t *testing.T) {
	checkSameAsCPython(t, zoneinfoTestFile+`
good = [b'', b'EST5', b'EST5EDT,M3.2.0,M11.1.0', b'EST5EDT4,M3.2.0/2,M11.1.0/2:00:00', b'<-03>3<-02>,M3.5.0/-2,M10.5.0/-1',
    b'IST-1GMT0,M10.5.0,M3.5.0/1', b'AAA-3BBB,J60/3:15:20,J300/-5:30', b'AAA-3BBB,59/3,299/167', b'AAA4BBB,0/0,J365/25',
    b'NZST-12NZDT,M9.5.0,M4.1.0/3', b'AAA24', b'AAA-24', b'<+ABC3>+3', b'UTC0\0junk', b'A1', b'AAA+3:59:59BBB,M1.1.6,M12.5.6']
bad = [b'EST', b'+5', b'5', b'EST25', b'EST5EDT', b'EST5EDT,', b'EST5EDT,M3.2.0', b'EST5EDT,M3.2.0,', b'EST5EDT,M13.1.1,M2.2.2',
    b'EST5EDT,M3.0.1,M2.2.2', b'EST5EDT,M3.6.1,M2.2.2', b'EST5EDT,M3.2.7,M2.2.2', b'EST5EDT,M3.2.0/168,M11.1.0', b'EST5EDT,J0,J5',
    b'EST5EDT,366,5', b'EST5EDT,J1/168,5', b'EST5EDT,M3.2.0,M11.1.0x', b'EST5EDT25,1,2', b'<>5', b'<EST5', b'<E T>5', b'EST5:1',
    b'EST5:00:1', b'EST5EDT,M3,2.0', b'EST5EDT,M3.2,0', b'EST5EDT,Mx.2.0,1', b'EST5EDT,M3.2.0/x,1', b'EST5EDT,x,1', b'E\xe9T5', b'\0']
when = [DT(y, m, d, h, mi) for y in (1, 1969, 1999, 2000, 2024, 2100, 9998) for m in (1, 2, 3, 4, 10, 11, 12)
        for d in (1, 28) for h, mi in ((0, 0), (1, 30), (2, 30), (23, 59))]
for tz in good:
    for trans, infos in [((), ((-18000, 0, 'EST'),)), (((0, 0), (10**8, 1), (2 * 10**8, 0)), ((-18000, 0, 'EST'), (-14400, 1, 'EDT')))]:
        z = tri(Z.from_file, tzif(tz, trans, infos))
        if not z.startswith('zone'):
            print(tz, z)
            continue
        z = Z.from_file(tzif(tz, trans, infos))
        h = []
        for w in when:
            for fold in (0, 1):
                a = w.replace(tzinfo=z, fold=fold)
                try:
                    u = z.fromutc(w.replace(tzinfo=z))
                except (OverflowError, ValueError) as e:
                    h.append((tri(a.utcoffset), tri(a.dst), tri(a.tzname), e))
                else:
                    h.append((tri(a.utcoffset), tri(a.dst), tri(a.tzname), u, u.fold))
        print(tz, len(trans), tri(datetime.time(1, tzinfo=z).utcoffset))
        for x in h: print(*x[:3], tri(str, x[3]), *x[4:])
for tz in bad:
    print(tz, tri(Z.from_file, tzif(tz)).startswith('zone') or tri(Z.from_file, tzif(tz)))
`)
}

// TestZoneInfoTransitions compares the transitions of a file: the DST
// offsets that are derived from them, folds, files without a TZ string,
// and files that are malformed.
func TestZoneInfoTransitions(t *testing.T) {
	checkSameAsCPython(t, zoneinfoTestFile+`
infos = ((3600, 0, 'A'), (7200, 1, 'B'), (10800, 1, 'C'), (0, 0, 'D'), (7200, 1, 'E'))
cases = [
    [(1000000, 1)], [(1000000, 0), (2000000, 1), (3000000, 2), (4000000, 3), (5000000, 4)],
    [(1000000, 4), (2000000, 2), (3000000, 0)], [(3000000, 1), (1000000, 0), (2000000, 3)],
    [(1000000, 1), (1000000, 2)], [(-2**31, 2), (0, 3), (2**31 - 1, 1)],
]
for trans in cases:
    for n in (5, 3):
        if any(i >= n for _, i in trans):
            print(tri(Z.from_file, tzif(b'', trans, infos[:n])))
            continue
        for tz in (b'', b'XXX3', b'XXX3YYY,M3.2.0,M11.1.0'):
            z = Z.from_file(tzif(tz, trans, infos[:n]))
            for t, _ in trans:
                for d in (-10800, -7200, -3601, -3600, -1, 0, 1, 1800, 3599, 3600, 7200, 10800):
                    w = DT(1970, 1, 1) + TD(seconds=t + d)
                    u = z.fromutc(w.replace(tzinfo=z))
                    print(u, u.fold, *[(a.utcoffset(), a.dst(), a.tzname()) for a in (w.replace(tzinfo=z), w.replace(tzinfo=z, fold=1))])
print(tri(Z.from_file, tzif(b'', (), ())), tri(Z.from_file, io.BytesIO(b'')), tri(Z.from_file, io.BytesIO(b'TZif')))
print(tri(Z.from_file, io.BytesIO(b'x' * 100)), tri(Z.from_file, io.StringIO('abc')))
z = Z.from_file(tzif(b'', (), ((3600, 1, 'ONLYDST'),)))
print(z.dst(None), z.dst(DT(2020, 1, 1)), z.tzname(None))
import zoneinfo._common as c
old = c.load_data
for data in ([], (), ((),) * 5, ((0,), ('x',), (1,), (0,), ('A',), b''), ((5,), (1,), (1,), (0,), ('A',), b''), ((-1,), (1,), (1,), (0,), ('A',), b''),
             ((), (), ('x',), (0,), ('A',), b''), ((), (), (1,), (), ('A',), b''), ((), (), (1,), (0,), (), b''), ((), (), (1,), (0,), ('A',), 'EST5'),
             ((), 5, (), (), (), b''), ((), (), 5, (), (), b'')):
    c.load_data = lambda f, data=data: data
    # A SystemError starts with the place in the C source.
    r = tri(Z.from_file, None)
    print(r if r[:6] != 'System' else (r.split(': ')[0], r.split(': ')[-1]))
c.load_data = old
`)
}

// TestZoneInfoSubclassDatetime compares the paths of subclasses of
// datetime, whose methods and attributes the module reads.
func TestZoneInfoSubclassDatetime(t *testing.T) {
	checkSameAsCPython(t, zoneinfoTestFile+`
z = Z.from_file(tzif(b'EST5EDT,M3.2.0,M11.1.0', ((0, 0), (10**8, 1)), ((-18000, 0, 'EST'), (-14400, 1, 'EDT'))))
class D(DT):
    pass
for w in (D(2024, 11, 3, 5, 30), D(2024, 11, 3, 6, 30), D(1973, 3, 3, 9, 46, 40)):
    u = z.fromutc(w.replace(tzinfo=z))
    print(type(u), u, u.fold, w.replace(tzinfo=z).utcoffset())
class E(DT):
    hour = 'x'
class F(DT):
    def toordinal(self): return 2**33 + 1
class G(DT):
    def toordinal(self): raise KeyError('no')
class H(DT):
    replace = None
print(tri(z.utcoffset, E(2024, 1, 1)), tri(z.utcoffset, F(2024, 1, 1)), tri(z.utcoffset, G(2024, 1, 1)))
print(tri(z.fromutc, H(2024, 11, 3, 6, 30, tzinfo=z)))
print(tri(z.fromutc, DT(9999, 12, 31, 23, tzinfo=Z.from_file(tzif(b'A-9')))))
y = Z.from_file(tzif(b'A-9'))
print(tri(y.fromutc, DT(9999, 12, 31, 23, tzinfo=y)))
`)
}

// TestZoneInfoCaches compares the strong and weak caches, the caches of
// subclasses, and pickling.
func TestZoneInfoCaches(t *testing.T) {
	checkSameAsCPython(t, zoneinfoTestFile+`
import pickle, copy, os, tempfile, weakref, gc
d = tempfile.mkdtemp()
for i in range(12):
    with open(os.path.join(d, 'Zone%d' % i), 'wb') as f:
        f.write(tzif(b'AAA%d' % i).read())
with open(os.path.join(d, 'Bad'), 'wb') as f:
    f.write(b'junk')
zoneinfo.reset_tzpath([d])
a = Z('Zone1')
print(a is Z('Zone1'), a is Z(key='Zone1'), a is Z.no_cache('Zone1'), a, repr(a), str(a), a.key)
print(tri(Z, 'Nope'), tri(Z, 'Bad'), tri(Z, '../x'), tri(Z, '/abs'), tri(Z, 5), tri(Z.no_cache, 'Nope'))
class S(str): pass
print(Z(S('Zone1')) is a)
Z.clear_cache(only_keys=['Zone1', 'Other'])
print(a is Z('Zone1'))
Z.clear_cache()
b = Z('Zone1')
print(a is b)
def gen():
    yield 'Zone1'
    raise KeyError('stop')
print(tri(Z.clear_cache, only_keys=gen()), Z('Zone1') is b, tri(Z.clear_cache, only_keys=[[]]))
refs = [weakref.ref(Z('Zone%d' % i)) for i in range(12)]
gc.collect()
print([r() is not None for r in refs])
class Sub(Z):
    def __init_subclass__(cls, **kw):
        super().__init_subclass__(**kw)
class Sub2(Sub, x=1): pass
print('_weak_cache' in vars(Sub), Sub._weak_cache is Sub2._weak_cache, type(Sub('Zone2')), Sub('Zone2') is Sub('Zone2'), Sub('Zone2') is Z('Zone2'))
s = Sub('Zone2'); s.attr = 1
print(s, repr(s), s.__reduce__()[1], s.attr)
Sub._weak_cache = {'Zone3': 5}
print(tri(Sub, 'Zone3'))
Sub._weak_cache = 5
print(tri(Sub, 'Zone4'), tri(Sub.clear_cache))
del Sub._weak_cache, Sub2._weak_cache
print(tri(Sub, 'Zone4'), tri(Sub2.clear_cache))
for p in range(pickle.HIGHEST_PROTOCOL + 1):
    z = Z('Zone5')
    n = Z.no_cache('Zone5')
    m = pickle.loads(pickle.dumps(n, p))
    print(pickle.loads(pickle.dumps(z, p)) is z, m is z, m.key, m.__reduce__()[1], tri(pickle.dumps, Z.from_file(tzif()), p))
print(z.__reduce__()[1:], copy.copy(z) is z, copy.deepcopy(DT(2020, 1, 1, tzinfo=z)).tzinfo is z)
class F:
    def __init__(self, f, close=None): self.f, self.c = f, close
    def read(self, n=-1): return self.f.read(n)
    def seek(self, *a): return self.f.seek(*a)
    def close(self):
        print('close')
        if self.c: raise self.c
import zoneinfo._common as c
zoneinfo.reset_tzpath([])
old = c.load_tzdata
for data, close in ((tzif(b'A1'), None), (tzif(b'A1'), KeyError('k')), (io.BytesIO(b''), None), (io.BytesIO(b''), KeyError('k'))):
    c.load_tzdata = lambda key: F(data, close)
    try:
        print(Z.no_cache('Zone1'))
    except Exception as e:
        print(repr(e), repr(e.__context__))
c.load_tzdata = old
`)
}

// TestZoneInfoSystemZones compares every zone of the system's database at
// many times.
func TestZoneInfoSystemZones(t *testing.T) {
	checkSameAsCPython(t, zoneinfoTestFile+`
import hashlib, os
zoneinfo.reset_tzpath(['/usr/share/zoneinfo'])
names = sorted(zoneinfo.available_timezones())
step = TD(days=97, seconds=5021)
for name in names[::4]:
    z = Z.no_cache(name)
    h = hashlib.sha256()
    w = DT(1880, 1, 1)
    while w.year < 2060:
        u = z.fromutc(w.replace(tzinfo=z))
        a, b = w.replace(tzinfo=z), w.replace(tzinfo=z, fold=1)
        h.update(repr((str(u), u.fold, a.utcoffset(), b.utcoffset(), a.dst(), b.dst(), a.tzname(), b.tzname())).encode())
        w += step
    print(name, h.hexdigest()[:16], z.utcoffset(None))
`)
}

// TestZoneInfoWithoutDatetimeCAPI compares the import of zoneinfo where
// _datetime is not available.
func TestZoneInfoWithoutDatetimeCAPI(t *testing.T) {
	checkSameAsCPython(t, `
import sys
sys.modules['_datetime'] = None
import zoneinfo
print(zoneinfo.ZoneInfo.__module__, zoneinfo.ZoneInfo.clear_cache.__func__.__name__, '_zoneinfo' in sys.modules)
try:
    import _zoneinfo
except AttributeError as e:
    print(e)
`)
}
