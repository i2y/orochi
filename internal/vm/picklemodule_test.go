package vm

import "testing"

// TestPickleDumpsSameAsCPython compares with CPython the bytes of
// pickle.dumps for every protocol over ints of every size, floats,
// strings, bytes, bytearray, tuples, lists, dicts, sets, frozensets,
// nested and recursive structures, and shared references.
func TestPickleDumpsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle

def emit(label, data):
    print(label, data.hex())

cases = []
for v in [None, True, False, 0, 1, -1, 255, 256, 65535, 65536, 2**31-1,
          -2**31, 2**63-1, 2**100, -2**100,
          0.0, -1.5, 1e308, float('inf'), float('-inf'), float('nan'),
          0.1, 1/3, 2**0.5, 1e-300, 5e-324,
          '', 'a', 'hello', 'héllo', '𝄞', '\x00\x01\x7f', 'x' * 300,
          b'', b'x', b'\x00\xff' * 100, bytearray(b'abc'), bytearray(),
          (), (1,), (1,2), (1,2,3),
          [], [1,2,3], {}, {1:2}, {'a': [1,2], 'b': {'c': None}},
          set(), frozenset(), {1,2,3}, frozenset([1,2,3]),
          [1, [2, [3, [4]]]], {'k': (1, {2: 3})}]:
    cases.append(('v%d' % len(cases), v))
shared = [1,2]
cases.append(('shared', [shared, shared]))
rec = []
rec.append(rec)
cases.append(('rec', rec))
drec = {}
drec['self'] = drec
cases.append(('drec', drec))
trec = ([],)
trec[0].append(trec)
cases.append(('trec', trec))
cases.append(('bigstr', 'x' * 1000))
cases.append(('bigbytes', b'y' * 70000))
cases.append(('bigstr2', 'z' * 70000))
cases.append(('bigdict', {i: i*2 for i in range(200)}))
cases.append(('biglist', list(range(250))))
cases.append(('bigtuple', tuple(range(100))))
cases.append(('bigset', set(range(100))))

for proto in range(6):
    for name, v in cases:
        try:
            emit('p%d:%s' % (proto, name), pickle.dumps(v, protocol=proto))
        except Exception as e:
            print('p%d:%s' % (proto, name), 'err', type(e).__name__, str(e).split(' at 0x')[0])

# recursive tuple identity after round trip
for proto in range(6):
    l = []
    tup = (l,)
    l.append(tup)
    rt = pickle.loads(pickle.dumps(tup, protocol=proto))
    print('rectuple%d' % proto, rt[0][0] is rt)
`)
}

// TestPickleRoundTripSameAsCPython compares round trips of the object
// graph, including the sharing structure.
func TestPickleRoundTripSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle

shared = [1, 2]
cases = [None, True, 0, -1, 2**100, 1.5, 'héllo', b'\x00\xff', bytearray(b'ab'),
         (1, (2, 3)), [shared, shared], {'a': [1, {'b': 2}]}, {1,2,3},
         frozenset([4,5]), []]
rec = []
rec.append(rec)
cases.append(rec)

for proto in range(6):
    for i, v in enumerate(cases):
        try:
            out = pickle.loads(pickle.dumps(v, protocol=proto))
            if isinstance(out, list) and len(out) == 2 and out[0] is out[1]:
                shape = 'shared-pair'
            elif isinstance(out, list) and len(out) == 1 and out[0] is out:
                shape = 'self-rec'
            else:
                shape = type(out).__name__
            print('rt%d:%d' % (proto, i), shape, len(out) if hasattr(out, '__len__') else '-')
        except Exception as e:
            print('rt%d:%d' % (proto, i), 'err', type(e).__name__, str(e).split(' at 0x')[0])
`)
}

// TestPickleClassesSameAsCPython compares the pickling of instances with
// __reduce__, __reduce_ex__, __getstate__/__setstate__, __getnewargs_ex__,
// slots, globals and nested qualnames.
func TestPickleClassesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle

class Point:
    def __init__(self, x=0, y=0):
        self.x = x
        self.y = y
Point.__module__ = '__main__'

class Reduced:
    def __init__(self, v):
        self.v = v
    def __reduce__(self):
        return (Reduced, (self.v,))
Reduced.__module__ = '__main__'

class ReducedEx:
    def __init__(self, v):
        self.v = v
    def __reduce_ex__(self, proto):
        return (ReducedEx, (self.v + 1,))
ReducedEx.__module__ = '__main__'

class Stateful:
    def __init__(self):
        self.a = 1
        self.b = 2
    def __getstate__(self):
        return {'a': self.a}
    def __setstate__(self, state):
        self.a = state['a'] * 10
        self.b = 99
Stateful.__module__ = '__main__'

class NewargsEx:
    def __init__(self, x, y=5):
        self.x = x
        self.y = y
    def __getnewargs_ex__(self):
        return ((self.x,), {'y': self.y})
NewargsEx.__module__ = '__main__'

class Slots:
    __slots__ = ('s1', 's2')
    def __init__(self):
        self.s1 = 1
        self.s2 = 2
Slots.__module__ = '__main__'

class Outer:
    class Inner:
        class Innermost:
            pass
Outer.__module__ = '__main__'
Outer.Inner.__module__ = '__main__'
Outer.Inner.Innermost.__module__ = '__main__'

testobjs = [
    ('point', Point(3, 4)),
    ('reduced', Reduced(7)),
    ('reducedex', ReducedEx(7)),
    ('stateful', Stateful()),
    ('newargsex', NewargsEx(1, 2)),
    ('slots', Slots()),
    ('type-int', int),
    ('len', len),
    ('nonetype', type(None)),
    ('nestedclass', Outer.Inner.Innermost),
]

for proto in range(6):
    for name, v in testobjs:
        try:
            print('p%d:%s' % (proto, name), pickle.dumps(v, protocol=proto).hex())
        except Exception as e:
            print('p%d:%s' % (proto, name), 'err', type(e).__name__, str(e).split(' at 0x')[0])

for proto in range(6):
    for name, v in testobjs[:6]:
        try:
            out = pickle.loads(pickle.dumps(v, protocol=proto))
            print('rt%d:%s' % (proto, name), sorted(out.__dict__.items()))
        except Exception as e:
            print('rt%d:%s' % (proto, name), 'err', type(e).__name__, str(e).split(' at 0x')[0])

# slots round trip: no dict, check slots
for proto in range(6):
    try:
        out = pickle.loads(pickle.dumps(Slots(), protocol=proto))
        print('slots-rt%d' % proto, out.s1, out.s2, type(out).__name__)
    except Exception as e:
        print('slots-rt%d' % proto, 'err', type(e).__name__, str(e).split(' at 0x')[0])

# nested class round trip
for proto in [0, 2, 4, 5]:
    try:
        out = pickle.loads(pickle.dumps(Outer.Inner.Innermost, protocol=proto))
        print('nested-rt%d' % proto, out is Outer.Inner.Innermost)
    except Exception as e:
        print('nested-rt%d' % proto, 'err', type(e).__name__, str(e).split(' at 0x')[0])
`)
}

// TestPicklePersistentAndBuffersSameAsCPython compares persistent ids,
// reducer_override, dispatch tables, fast mode, memo proxies and
// protocol-5 out-of-band buffers.
func TestPicklePersistentAndBuffersSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, io

class MyPickler(pickle.Pickler):
    def persistent_id(self, obj):
        if isinstance(obj, str) and obj.startswith('PERSIST'):
            return obj[7:]
        return None

class MyUnpickler(pickle.Unpickler):
    def persistent_load(self, pid):
        return 'LOADED:' + pid

for proto in range(6):
    try:
        f = io.BytesIO()
        MyPickler(f, protocol=proto).dump(['a', 'PERSISTx', 42])
        print('pers%d' % proto, f.getvalue().hex())
        u = MyUnpickler(io.BytesIO(f.getvalue()))
        print('persrt%d' % proto, u.load())
    except Exception as e:
        print('pers%d' % proto, 'err', type(e).__name__, str(e).split(' at 0x')[0])

# reducer_override
class OverridePickler(pickle.Pickler):
    def reducer_override(self, obj):
        if isinstance(obj, int) and obj == 424242:
            return (int, (1,))
        return NotImplemented

for proto in range(6):
    f = io.BytesIO()
    OverridePickler(f, protocol=proto).dump([424242, 42])
    print('ro%d' % proto, f.getvalue().hex())

# fast mode
for proto in range(3):
    f = io.BytesIO()
    p = pickle.Pickler(f, protocol=proto)
    p.fast = 1
    p.dump([1,2,3])
    print('fast%d' % proto, f.getvalue().hex())

# memo proxy behavior
f = io.BytesIO()
p = pickle.Pickler(f, protocol=2)
x = [1]
p.dump([x, x])
m = p.memo.copy()
print('memocopy', sorted((type(v[1]).__name__, v[0]) for v in m.values()))
p.memo.clear()
print('memocleared', p.memo.copy())
p2 = pickle.Pickler(io.BytesIO(), protocol=2)
p2.memo = p.memo
print('memoassign', 'ok')
try:
    del p.memo
except TypeError as e:
    print('memodel', str(e))
try:
    p.memo = 42
except TypeError as e:
    print('memobad', str(e))
try:
    p.memo = {1: 'x'}
except TypeError as e:
    print('memobadvalue', str(e))

# unpickler memo: dict assignment drops entries (CPython quirk)
u = pickle.Unpickler(io.BytesIO(b''))
u.memo = {0: 'hello'}
print('umemo-dict', dict(u.memo.copy()))
u2 = pickle.Unpickler(io.BytesIO(b''))
u.memo = u2.memo
print('umemo-proxy', dict(u.memo.copy()))

# protocol 5 buffers
print('inbandpb5', pickle.dumps(pickle.PickleBuffer(b'y' * 50), protocol=5).hex())
oob = []
def cb(buf):
    oob.append(bytes(buf))
    return None
d = pickle.dumps(pickle.PickleBuffer(b'bb'), protocol=5, buffer_callback=cb)
print('oob-data', d.hex())
print('oob-buffers', [bytes(b) for b in oob])
try:
    pickle.dumps(bytearray(b'aa'), protocol=4, buffer_callback=cb)
    print('oob-proto4', 'no error!')
except Exception as e:
    print('oob-proto4', type(e).__name__, str(e))
try:
    pickle.loads(d)
    print('oob-load-nobuf', 'no error!')
except Exception as e:
    print('oob-load-nobuf', type(e).__name__, str(e))
res = pickle.loads(d, buffers=[bytearray(b'zz')])
print('oob-load', type(res).__name__, bytes(res))

# PickleBuffer protocol
pb = pickle.PickleBuffer(b'hello')
print('pb-type', type(pb).__name__)
print('pb-raw', bytes(pb))
print('pb-contig', pb.raw().contiguous, memoryview(pb).readonly)
print('pb-mv', bytes(memoryview(pb)))
pb.release()
try:
    bytes(pb)
    print('pb-after-release', 'no error!')
except ValueError as e:
    print('pb-after-release', str(e))
`)
}

// TestPickleMalformedSameAsCPython compares the exceptions and their
// messages of malformed and truncated pickle input.
func TestPickleMalformedSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle

bad_inputs = [
    b'', b'\x80', b'\x80\x06', b'\x80\x05X', b'\x80\x05\x8c',
    b'\x80\x05\x8c\x05ab',
    b'X', b'\x01', b"'", b'\\\\',
    b'Iabc\n.', b'I1a\n.', b'Fxyz\n.',
    b'\x80\x05J\xff\xff\xff\xff\xff\xff\xff\xff.',
    b'q\x05.', b'h\x05.', b'j\x05\x00\x00\x00.',
    b'\x80\x05N\x85.', b'0', b'2', b'1',
    b'\x80\x05(N',
    b'L10L\n.', b'L10\n.',
    b"S'abc'\n.", b'S"abc"\n.', b'Sabc\n.',
    b'I01\n.', b'I00\n.',
    b'cbuiltins\nint\nNR.',
    b'Va\np-1\n.',
    b'N)R.',
    b'S\'\\\'\n.',
    b'\x80\x04\x95\x01\x00\x00\x00\x00\x00\x00\x00',  # frame of 1 byte, missing
    b'\x80\x04\x95\xff\xff\xff\xff\xff\xff\xff\xff',  # huge frame
]
for i, bad in enumerate(bad_inputs):
    try:
        r = pickle.loads(bad)
        print('bad%d' % i, 'noerr', type(r).__name__)
    except Exception as e:
        print('bad%d' % i, type(e).__module__ + '.' + type(e).__name__, str(e))

# trailing garbage after STOP is ignored
print('trailing', pickle.loads(b'\x80\x05N.' + b'garbage'))

# unsupported protocol
for data in [b'\x80\x07N.', b'\x80\xffN.']:
    try:
        pickle.loads(data)
    except Exception as e:
        print('proto', type(e).__name__, str(e))
`)
}

// TestPickleEncodingSameAsCPython compares the decoding of Python-2
// strings under the encoding and errors arguments, and fix_imports.
func TestPickleEncodingSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle

for enc in ['ASCII', 'latin1', 'bytes']:
    for errs in ['strict', 'replace']:
        data = b'U\x03\xffxfe.'
        try:
            r = pickle.loads(data, encoding=enc, errors=errs)
            print('enc-%s-%s' % (enc, errs), type(r).__name__, r if isinstance(r, str) else r.hex())
        except Exception as e:
            print('enc-%s-%s' % (enc, errs), type(e).__module__ + '.' + type(e).__name__, str(e)[:60])

# STRING opcode with escapes
print('stringesc', pickle.loads(b"S'\\\\x41\\\\n'\n."))
print('stringesc2', pickle.loads(b"S'a\\\\nb'\n."))

# fix_imports on and off for a builtin global
for fi in [True, False]:
    print('fiximp%d' % fi, pickle.dumps(len, protocol=2, fix_imports=fi).hex())

# strings with quotes/backslashes/newlines in protocol 0
print('strquote0', pickle.dumps("it's \\\"", protocol=0).hex())
print('strnl0', pickle.dumps("line1\nline2", protocol=0).hex())
`)
}

// TestPickleCopyregSameAsCPython compares copyreg dispatch tables and
// extension registry behavior.
func TestPickleCopyregSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, copyreg

class Point:
    def __init__(self, x=0, y=0):
        self.x = x
        self.y = y
Point.__module__ = '__main__'

def reduce_point(p):
    return (Point, (p.x, p.y))
copyreg.pickle(Point, reduce_point)
for proto in range(6):
    print('copyreg%d' % proto, pickle.dumps(Point(1, 2), protocol=proto).hex())

# instance attribute dispatch_table
class TablePickler(pickle.Pickler):
    pass
import io
tp = TablePickler(io.BytesIO(), protocol=2)
tp.dispatch_table = {int: lambda i: (str, (str(i) + '!',))}
tp.dump(5)
print('dt-inst', tp.dispatch_table is not None)
import io as io2
f = io2.BytesIO()
tp2 = TablePickler(f, protocol=2)
tp2.dispatch_table = {int: lambda i: (str, (str(i) + '!',))}
tp2.dump(5)
print('dt2', f.getvalue().hex())

# extension registry round trip
class ExtTest:
    pass
ExtTest.__module__ = '__main__'
globals()['ExtTest'] = ExtTest
def reduce_ext(x):
    return (ExtTest, ())
copyreg.add_extension('__main__', 'ExtTest', 42)
try:
    copyreg.pickle(ExtTest, reduce_ext)
    for proto in [2, 3, 4, 5]:
        print('ext%d' % proto, pickle.dumps(ExtTest(), protocol=proto).hex())
    print('extrt', type(pickle.loads(pickle.dumps(ExtTest(), protocol=2))).__name__)
    # unregistered code lookup error
    try:
        pickle.loads(b'\x80\x02\x8a\x07.')
        print('ext-unregistered', 'no error!')
    except Exception as e:
        print('ext-unregistered', type(e).__name__, str(e))
finally:
    copyreg.remove_extension('__main__', 'ExtTest', 42)
`)
}

// TestPickleErrorsSameAsCPython compares the errors of unpicklable
// objects, bad constructors, bad reduce output and the reentrancy guard.
func TestPickleErrorsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, io

def err_of(f):
    try:
        f()
        return 'no error!'
    except Exception as e:
        return type(e).__module__ + '.' + type(e).__name__ + ': ' + str(e).split(' at 0x')[0]

print('lambda', err_of(lambda: pickle.dumps(lambda: 1)))
print('file', err_of(lambda: pickle.dumps(open('/dev/null', 'rb'))))
print('proto-neg-high', err_of(lambda: pickle.dumps(1, protocol=6)))
print('proto-str', err_of(lambda: pickle.dumps(1, protocol='x')))
print('pickler-nofile', err_of(lambda: pickle.Pickler(None)))
print('pickler-noargs', err_of(lambda: pickle.Pickler()))
print('pickler-not-init', err_of(lambda: pickle.Pickler.__new__(pickle.Pickler).dump(1)))
print('unpickler-not-init', err_of(lambda: pickle.Unpickler.__new__(pickle.Unpickler).load()))

# bad reduce returns
class BadReduce1:
    def __reduce__(self):
        return 42
class BadReduce2:
    def __reduce__(self):
        return (1,)
class BadReduce3:
    def __reduce__(self):
        return (len, 'notatuple')
class BadReduce4:
    def __reduce__(self):
        return (42, ())
for cls in [BadReduce1, BadReduce2, BadReduce3, BadReduce4]:
    cls.__module__ = '__main__'
    print(cls.__name__, err_of(lambda cls=cls: pickle.dumps(cls(), protocol=2)))

# persistent_id returning non-None garbage is fine; ascii requirement proto 0
class BadPers(pickle.Pickler):
    def persistent_id(self, obj):
        if isinstance(obj, int):
            return 'héllo'  # non-ascii
        return None
print('pers-nonascii0', err_of(lambda: BadPers(io.BytesIO(), protocol=0).dump(1)))
print('pers-nonascii2', err_of(lambda: BadPers(io.BytesIO(), protocol=2).dump(1)))

# persistent_load default error
try:
    pickle.loads(b'Vabc\n.')
except Exception as e:
    print('persload-default', type(e).__name__, str(e))

# attribute assignment interception
p = pickle.Pickler(io.BytesIO())
print('bin-read', p.bin)
p.bin = 5
print('bin-write5', p.bin)
try:
    del p.bin
except TypeError as e:
    print('bin-del', str(e))
print('fast-read', p.fast)
try:
    p.foo = 1
    print('attr-foo', 'no error!')
except AttributeError as e:
    print('attr-foo', str(e))
try:
    print(p.foo)
except AttributeError as e:
    print('attr-foo-read', str(e))

# persistent_id attribute round trip through instance
p.persistent_id = lambda obj: 'custom'
print('persid-attr', p.persistent_id(1))
del p.persistent_id
print('persid-del', p.persistent_id(1))

u = pickle.Unpickler(io.BytesIO(b''))
u.persistent_load = lambda pid: 'customload'
print('persload-attr', u.persistent_load(1))
del u.persistent_load
try:
    u.persistent_load(1)
except Exception as e:
    print('persload-del', type(e).__name__, str(e))

# memo proxy reduce
print('memoproxy-type', type(p.memo).__name__)
print('umemoproxy-type', type(u.memo).__name__)
r = p.memo.__reduce__()
print('memoproxy-reduce', type(r).__name__, len(r))
`)
}

// TestPickleMutationSameAsCPython compares the behavior of containers
// mutated while they are being pickled, through a hostile __reduce__.
func TestPickleMutationSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle

def emit(label, f):
    try:
        r = f()
        print(label, 'ok', r.hex() if isinstance(r, bytes) else r)
    except Exception as e:
        print(label, type(e).__module__ + '.' + type(e).__name__, str(e).split(' at 0x')[0])

class Evil1:
    def __init__(self, target):
        self.target = target
    def __reduce__(self):
        self.target.clear()
        return (int, (1,))
Evil1.__module__ = '__main__'

def mut1():
    lst = [1, 2, 3]
    lst.append(Evil1(lst))
    return pickle.dumps(lst, 4)
emit('mut-list-clear', mut1)

def mut1b():
    lst = [1, 2, 3]
    evil = Evil1(lst)
    lst.append(evil)
    return pickle.dumps(lst, 0)
emit('mut-list-clear-p0', mut1b)

class Evil2:
    def __init__(self, target):
        self.target = target
    def __reduce__(self):
        self.target.clear()
        self.target['z'] = 99
        return (int, (1,))
Evil2.__module__ = '__main__'

def mut2():
    d = dict((('k%d' % i, i) for i in range(10)))
    d['evil'] = Evil2(d)
    return pickle.dumps(d, 4)
emit('mut-dict', mut2)

class Evil3:
    def __init__(self, target):
        self.target = target
    def __reduce__(self):
        for i in range(100, 120):
            self.target['new%d' % i] = i
        return (int, (1,))
Evil3.__module__ = '__main__'

def mut3():
    d = {'a': 1}
    d['evil'] = Evil3(d)
    return pickle.dumps(d, 4)
emit('mut-dict-grow', mut3)

def mut4():
    d = {}
    d['self'] = d
    return pickle.dumps(d, 2)
emit('selfref-dict', mut4)

def mut5():
    x = [1, 2]
    return pickle.dumps((x, list(x), tuple(x)), 5)
emit('mixed-sharing', mut5)

class Evil4:
    def __reduce__(self):
        return (int, (42,))
Evil4.__module__ = '__main__'
def mut6():
    e = Evil4()
    return pickle.dumps([e, e], 2)
emit('shared-evil', mut6)

# mutation of a set during its pickling
class Evil5:
    def __init__(self, target):
        self.target = target
    def __reduce__(self):
        self.target.clear()
        return (int, (1,))
Evil5.__module__ = '__main__'
def mut7():
    st = {1, 2, 3}
    return pickle.dumps(st, 4)
emit('plain-set', mut7)
`)
}

// TestPickleProto5EdgesSameAsCPython compares the framing and 8-byte-length
// opcodes of protocols 4-5, and the validation of their malformed forms.
func TestPickleProto5EdgesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle

def emit(label, f):
    try:
        r = f()
        print(label, 'ok', type(r).__name__ if not isinstance(r, bytes) else 'bytes:%d' % len(r))
    except Exception as e:
        print(label, type(e).__module__ + '.' + type(e).__name__, str(e)[:70])

# BINBYTES8 with a large declared length but truncated data
emit('bb8-trunc', lambda: pickle.loads(b'\x8e' + (10**6).to_bytes(8, 'little') + b'ab'))
emit('bb8-ok', lambda: pickle.loads(b'\x8e\x03\x00\x00\x00\x00\x00\x00\x00abc.'))
emit('bu8-ok', lambda: pickle.loads(b'\x8d\x03\x00\x00\x00\x00\x00\x00\x00abc.'))
emit('bu8-trunc', lambda: pickle.loads(b'\x8d\x05\x00\x00\x00\x00\x00\x00\x00ab'))
emit('ba8-ok', lambda: pickle.loads(b'\x96\x03\x00\x00\x00\x00\x00\x00\x00abc.'))
emit('frame-huge', lambda: pickle.loads(b'\x80\x04\x95\xff\xff\xff\xff\xff\xff\xff\x7fN.'))
emit('frame-small', lambda: pickle.loads(b'\x80\x04\x95\x01\x00\x00\x00\x00\x00\x00\x00N.'))
emit('frame-nested', lambda: pickle.loads(b'\x80\x04\x95\x09\x00\x00\x00\x00\x00\x00\x00\x95\x01\x00\x00\x00\x00\x00\x00\x00N.'))
emit('emptyset', lambda: pickle.loads(b'\x80\x04\x8f.'))
emit('frozenset4', lambda: pickle.loads(b'\x80\x04(K\x01K\x02\x91.'))
emit('frozenset-nomark', lambda: pickle.loads(b'\x80\x04K\x01\x91.'))
emit('newobjex', lambda: pickle.loads(b'\x80\x02cbuiltins\nint\n)}K\x05\x92.'))
emit('newobjex-badkw', lambda: pickle.loads(b'\x80\x02cbuiltins\nint\n)NK\x05\x92.'))
emit('tuple1', lambda: pickle.loads(b'\x80\x02K\x01\x85.'))
emit('tuple3', lambda: pickle.loads(b'\x80\x02K\x01K\x02K\x03\x87.'))
emit('long1-neg', lambda: pickle.loads(b'\x80\x02\x8a\x01\xff.'))
emit('long1-zero', lambda: pickle.loads(b'\x80\x02\x8a\x00.'))
print('longbig', pickle.loads(b'\x80\x02\x8a\x08\xff\xff\xff\xff\xff\xff\xff\x7f.') == 2**63 - 1)
emit('long4', lambda: pickle.loads(b'\x80\x02\x8b\x01\x00\x00\x00\x10.'))
emit('sbb-255', lambda: pickle.loads(b'\x80\x03C\xfe' + b'x' * 254 + b'.'))
emit('binget-miss', lambda: pickle.loads(b'h\x05.'))
emit('longbinget-miss', lambda: pickle.loads(b'j\x01\x00\x00\x00.'))
emit('dup-underflow', lambda: pickle.loads(b'2.'))
emit('memoize-empty', lambda: pickle.loads(b'\x80\x04\x94.'))
emit('append-nolist', lambda: pickle.loads(b'\x80\x02K\x01a.'))
emit('build-empty', lambda: pickle.loads(b'\x80\x02Nb.'))
emit('reduce-empty', lambda: pickle.loads(b'\x80\x02R.'))

# out-of-band buffer edge cases
emit('oob-in-loads-nobuf', lambda: pickle.loads(b'\x80\x05\x95\x0e\x00\x00\x00\x00\x00\x00\x00\x82\x05\x00\x00\x00\x00\x00\x00\x00hello\x94.'))
`)
}

// TestPickleConstructorEdgesSameAsCPython compares the argument parsing of
// the Pickler, Unpickler, dump, dumps, load and loads.
func TestPickleConstructorEdgesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, io

def emit(label, f):
    try:
        r = f()
        print(label, 'ok', type(r).__name__ if not isinstance(r, bytes) else r.hex())
    except Exception as e:
        print(label, type(e).__module__ + '.' + type(e).__name__, str(e).split(' at 0x')[0])

emit('proto-neg1', lambda: pickle.dumps(1, -1))
emit('proto-neg2', lambda: pickle.dumps(1, -2))
emit('proto-6', lambda: pickle.dumps(1, 6))
emit('proto-float', lambda: pickle.dumps(1, 2.0))
emit('proto-str', lambda: pickle.dumps(1, '2'))
emit('proto-bool', lambda: pickle.dumps(1, True))
emit('proto-none-kw', lambda: pickle.dumps(1, protocol=None))

emit('pickler-proto-neg1', lambda: pickle.Pickler(io.BytesIO(), -1).bin)
emit('pickler-proto-str', lambda: pickle.Pickler(io.BytesIO(), '2'))
emit('pickler-badcb', lambda: pickle.Pickler(io.BytesIO(), 5, buffer_callback=42))
emit('pickler-cb-notneeded-proto4', lambda: pickle.Pickler(io.BytesIO(), 4, buffer_callback=42).bin)

emit('unpickler-str-file', lambda: pickle.Unpickler('notafile'))
emit('unpickler-none', lambda: pickle.Unpickler(None))
emit('unpickler-enc-kw', lambda: type(pickle.Unpickler(io.BytesIO(b''), encoding='latin1')).__name__)
emit('unpickler-badenc', lambda: pickle.Unpickler(io.BytesIO(b''), encoding=42))
emit('unpickler-nullenc', lambda: pickle.Unpickler(io.BytesIO(b''), encoding='a\x00b'))
emit('unpickler-errors', lambda: type(pickle.Unpickler(io.BytesIO(b''), errors='replace')).__name__)
emit('unpickler-baderrors', lambda: pickle.Unpickler(io.BytesIO(b''), errors=42))
emit('unpickler-buffers-notiter', lambda: pickle.Unpickler(io.BytesIO(b''), buffers=42))
emit('unpickler-emptyenc', lambda: pickle.loads(b'U\x03abc.', encoding=''))

emit('loads-str', lambda: pickle.loads('not bytes'))
emit('loads-bytearray', lambda: pickle.loads(bytearray(pickle.dumps(42, 2))))
emit('loads-memoryview', lambda: pickle.loads(memoryview(pickle.dumps(42, 2))))
emit('loads-enc-bad', lambda: pickle.loads(b'N.', encoding=42))
emit('loads-enc-null', lambda: pickle.loads(b'N.', encoding='a\x00b'))

class NoWrite:
    pass
emit('dump-nowrite', lambda: pickle.dump(1, NoWrite()))
class NoRead:
    pass
emit('load-noread', lambda: pickle.load(NoRead()))

class OddWriter:
    def __init__(self):
        self.data = b''
    def write(self, b):
        self.data += bytes(b)
        return len(b)
ow = OddWriter()
pickle.dump([1, 2], ow, 4)
print('oddwriter-ok', len(ow.data) > 0)

class BadWriter:
    def write(self, b):
        return 'notanint'
emit('badwriter-ret', lambda: pickle.dump([1] * 1000, BadWriter(), 4))
class ShortWriter:
    def write(self, b):
        return 1
emit('shortwriter', lambda: pickle.dump('x' * 100000, ShortWriter(), 4))
`)
}

// TestPickleMethodArgsSameAsCPython compares the argument-count errors of
// the Pickler and Unpickler methods and the memo proxies.
func TestPickleMethodArgsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, io

def emit(label, f):
    try:
        r = f()
        print(label, 'ok', type(r).__name__)
    except Exception as e:
        print(label, type(e).__module__ + '.' + type(e).__name__, str(e).split(' at 0x')[0])

p = pickle.Pickler(io.BytesIO(), 2)
emit('dump-noargs', lambda: p.dump())
emit('dump-twoargs', lambda: p.dump(1, 2))
emit('dump-kwarg', lambda: p.dump(obj=1))
u = pickle.Unpickler(io.BytesIO(b'N.'))
emit('load-arg', lambda: u.load(1))
emit('load-kwarg', lambda: u.load(x=1))
emit('persload-noargs', lambda: u.persistent_load())
emit('persload-twoargs', lambda: u.persistent_load(1, 2))
emit('persload-kwarg', lambda: u.persistent_load(pid=1))
emit('findclass-noargs', lambda: u.find_class())
emit('findclass-onearg', lambda: u.find_class('a'))
emit('findclass-threeargs', lambda: u.find_class('a', 'b', 'c'))
emit('findclass-kwarg', lambda: u.find_class(module='a', name='b'))
emit('findclass-nonascii-mod', lambda: u.find_class('héllo', 'x'))
emit('clear-memo-args', lambda: p.clear_memo(1))
emit('pickler-sizeof', lambda: p.__sizeof__())
m = p.memo
emit('memo-copy-args', lambda: m.copy(1))
emit('memo-clear-args', lambda: m.clear(1))
emit('memo-reduce-args', lambda: m.__reduce__(1))
emit('memoproxy-pickle', lambda: pickle.dumps(p.memo, 2))
`)
}

// TestPickleEdgeCasesSameAsCPython covers edge cases of the
// translation: a file whose peek() returns more than the unpickler
// asked for, the order of the read and the stack check of BINPUT and
// LONG_BINPUT, text opcodes whose line holds a NUL, memo keys that
// orochi holds unboxed, the messages with %p and %ld, and the one-byte
// bytes object of a bytearray's reduction.
func TestPickleEdgeCasesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import copyreg, io, pickle, re

class SP:
    def __init__(self, data, k):
        self.f = io.BytesIO(data)
        self.k = k
        self.log = []
    def read(self, n=-1):
        self.log.append(('read', n))
        return self.f.read(n)
    def readline(self):
        self.log.append(('readline',))
        return self.f.readline()
    def peek(self, n):
        p = self.f.tell()
        d = self.f.read(min(n, self.k))
        self.f.seek(p)
        self.log.append(('peek', len(d)))
        return d

data = ['x%d' % i * 100 for i in range(30)] + ['é' * 150, b'b' * 300, bytearray(b'c' * 260)]
for proto in (0, 1, 2, 3, 4, 5):
    b = pickle.dumps(data, proto)
    for k in (50, 200, 400, 700, 1000, 100000):
        f = SP(b, k)
        try:
            print('peek', proto, k, pickle.load(f) == data, f.log[:12], len(f.log))
        except Exception as e:
            print('peek', proto, k, type(e).__name__, str(e)[:80])

for d in (b'q', b'q\x00', b'r', b'r\x00', b'r\x00\x00\x00', b'r\x00\x00\x00\x00', b'N q\x00'.replace(b' ', b''),
          b'p0\n', b'p', b'N\x94.', b'\x94', b'N\x94.', b'Nr\x00\x00\x00\x00.', b'Nq\x00.'):
    try:
        print('put', d, pickle.loads(d))
    except Exception as e:
        print('put', d, type(e).__name__, str(e))

for d in (b'I7\x00zz\n.', b'L7\x00zz\n.', b'F2.5\x00zz\n.', b'I5\np0\n0g0\x00zz\n.', b'I5\np0\x00zz\n.', b'L7L\x00\n.',
          b'I12\x00\n.', b'L12L\n.', b'F-80974\x00\xe5\x00\x00\x106.35303\n.'):
    try:
        print('nul', d, pickle.loads(d))
    except Exception as e:
        print('nul', d, type(e).__name__, str(e))

import struct
for idx in (7, 255, 2 ** 31 - 1, 2 ** 31, 2151880198, 2 ** 32 - 1):
    try:
        print('get', idx, pickle.loads(b'j' + struct.pack('<I', idx) + b'.'))
    except Exception as e:
        print('get', idx, type(e).__name__, e)
for d in (b'h\xfe.', b'g12345678901\n.', b'\x82\x05.', b'\x83\x00\x01.', b'\x84\xff\xff\xff\x7f.', b'\x84\x00\x00\x00\x80.'):
    try:
        print('get', d, pickle.loads(d))
    except Exception as e:
        print('get', d, type(e).__name__, e)
copyreg._inverted_registry[2 ** 31 + 5] = 5
copyreg._inverted_registry[77] = ('a', 'b', 'c')
for d in (b'\x84\x05\x00\x00\x80.', b'\x82M.'):
    try:
        print('inv', d, pickle.loads(d))
    except Exception as e:
        print('inv', d, type(e).__name__, e)
copyreg._inverted_registry.pop(2 ** 31 + 5)
copyreg._inverted_registry.pop(77)

import io
p = pickle.Pickler(io.BytesIO())
a, b2, c = 1.5, 2.5, 123456
p.memo = {id(a): (0, a), id(b2): (1, b2), 3: (2, c), 4: (3, c + 1)}
print('memo', sorted((v[0], v[1]) for v in p.memo.copy().values()))

p = pickle.Pickler(io.BytesIO(), 2)
p.fast = 1
lst = []
lst.append(lst)
try:
    p.dump(lst)
except Exception as e:
    msg = str(e)
    head, _, tail = msg.partition(' at ')
    print('fast', type(e).__name__, head, bool(re.fullmatch(r'0x[0-9a-f]+', tail)))

class Top:
    pass
copyreg._extension_registry[(__name__, 'Top')] = 2 ** 40
try:
    pickle.dumps(Top, 2)
except Exception as e:
    print('ext', type(e).__name__, e)
finally:
    del copyreg._extension_registry[(__name__, 'Top')]

for proto in (0, 1, 2, 3, 4, 5):
    print('ba', proto, pickle.dumps([bytearray(b'a'), bytearray(b'a'), bytearray(b'ab'), bytearray(b'ab')], proto).hex())
`)
}

// TestPickleUnpicklerEdgeCasesSameAsCPython compares edge cases of the
// Unpickler: a memo index too large to allocate, the empty memo
// of "u.memo = {}", the keyword-only parameters of Unpickler(), the argument
// count messages of the positional-only methods and the order in which a
// truncated BINBYTES or BYTEARRAY8 fails. Every declared length is either
// rejected before C allocates or at most 16 MiB.
func TestPickleUnpicklerEdgeCasesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import io, pickle, struct, sys

def t(label, f, *a, **k):
    try:
        print(label, repr(f(*a, **k)))
    except BaseException as e:
        print(label, type(e).__name__, e)

# a memo index whose array cannot exist: MemoryError, OverflowError past the ssize range
for e in (59, 60, 62):
    t('bigput%d' % e, pickle.loads, b'Np%d\n.' % (2 ** e))
t('bigput-max', pickle.loads, b'Np%d\n.' % (2 ** 63 - 1))
t('bigput-over', pickle.loads, b'Np%d\n.' % (2 ** 63))
t('bigput-neg', pickle.loads, b'Np-1\n.')

# u.memo = {} leaves a memo array of size 0 that the next PUT writes past.
# A PUT of index 0 first reads the word it replaces, past the array: macOS's
# malloc has it zeroed, glibc's holds a free-list pointer, which CPython
# decrefs and crashes on.
def emptymemo(data):
    u = pickle.Unpickler(io.BytesIO(data))
    u.memo = {}
    return (u.load(), sorted(u.memo.copy().items()))
cases = [b'Nq\x01.']
if sys.platform == 'darwin':
    cases[:0] = [b'N\x94.', b'Nq\x00.', b'Np0\n.', b'N\x94N\x94.', b'N\x94h\x00.', b'Np0\ng0\n.']
for d in cases:
    t('emptymemo %r' % d, emptymemo, d)

# Unpickler(file, *, fix_imports, encoding, errors, buffers)
f = io.BytesIO(b'N.')
t('ctor-pos1', pickle.Unpickler, f, True)
t('ctor-pos2', pickle.Unpickler, f, True, 'ASCII', 'strict')
t('ctor-pos3', pickle.Unpickler, f, 'latin1')
t('ctor-kw', lambda: type(pickle.Unpickler(f, fix_imports=False, encoding='latin1', errors='strict', buffers=None)).__name__)
t('ctor-nofile', pickle.Unpickler)
t('ctor-file-kw', lambda: type(pickle.Unpickler(file=f)).__name__)

# positional-only methods with keyword arguments
u = pickle.Unpickler(io.BytesIO(b'N.'))
p = pickle.Pickler(io.BytesIO())
t('fc-kw1', u.find_class, 'builtins', 'int', x=1)
t('fc-kw2', u.find_class, 'b', x=1, y=2)
t('fc-kw3', u.find_class, 'b', x=1)
t('fc-kw4', u.find_class, x=1)
t('pl-kw1', u.persistent_load, 1, x=1)
t('pl-kw2', u.persistent_load, x=1)
t('dump-kw1', p.dump, 1, x=1)
t('dump-kw2', p.dump, x=1)
t('fc-0', u.find_class)
t('fc-3', u.find_class, 'a', 'b', 'c')

# truncated BINBYTES, BINBYTES8, BYTEARRAY8 (bytes input, then a file, then a prefix of the data)
n = 2 ** 24
for label, op in (('binbytes', b'B' + struct.pack('<I', n)), ('binbytes8', b'\x8e' + struct.pack('<Q', n)),
                  ('bytearray8', b'\x96' + struct.pack('<Q', n))):
    for tail in (b'', b'abc'):
        d = op + tail
        t('%s-%d' % (label, len(tail)), pickle.loads, d)
        def viafile():
            fl = io.BytesIO(d)
            try:
                return pickle.Unpickler(fl).load()
            except Exception as e:
                return (type(e).__name__, str(e), fl.tell())
        t('%s-file-%d' % (label, len(tail)), viafile)
        def viamem():
            u2 = pickle.Unpickler(io.BytesIO(b''))
            u2.memo = {}
            return pickle.loads(b'N\x94' + d)
        t('%s-memo-%d' % (label, len(tail)), viamem)
`)
}

// checkRaisesHere runs src with orochi only, whose output must be want: a
// program that ends CPython with a segmentation fault, or that never ends
// there.
func checkRaisesHere(t *testing.T, src, want string) {
	t.Helper()
	got, gotErr, status := runOrochi(src)
	if status != 0 || gotErr != "" {
		t.Errorf("exit status %d, stderr:\n%s", status, gotErr)
	}
	if got != want {
		t.Errorf("stdout differs from the expected output:\n%s\nsource:\n%s", lineDiff(got, want), src)
	}
}

// TestPickleInitFails checks a Pickler and an Unpickler whose __init__
// fails, or runs Python code that looks at them. CPython has no memo then
// and crashes.
func TestPickleInitFails(t *testing.T) {
	checkRaisesHere(t, `
import _pickle, io
def t(f, *args, **kwargs):
    try: print(f(*args, **kwargs))
    except Exception as e: print(type(e).__name__, e)
data = _pickle.dumps([1, [2]])
def set_memo(p, memo): p.memo = memo

p = _pickle.Pickler(io.BytesIO())
p.dump([])
t(p.__init__, object())
t(p.memo.copy)
t(p.memo.__reduce__)
q = _pickle.Pickler(io.BytesIO())
t(set_memo, q, p.memo)
t(q.dump, [[]])
t(p.dump, [[]])

p = _pickle.Pickler.__new__(_pickle.Pickler)
t(p.memo.copy)
t(p.memo.clear)
t(set_memo, q, p.memo)
t(q.dump, [[]])
f = io.BytesIO()
t(p.__init__, f, 4, buffer_callback=print)
t(p.dump, [1, [2]])
print(_pickle.loads(f.getvalue()))

class File:
    @property
    def write(self):
        q.memo = p.memo
        print(p.memo.copy())
        return io.BytesIO().write
p.__init__(File())
t(p.dump, [1])
t(q.dump, [2])

u = _pickle.Unpickler.__new__(_pickle.Unpickler)
t(u.memo.copy)
t(u.__init__, io.BytesIO(data), buffers=5)
t(u.load)
u = _pickle.Unpickler(io.BytesIO(data))
t(u.__init__, object())
t(u.memo.copy)
t(u.memo.__reduce__)
t(u.load)
u = _pickle.Unpickler(io.BytesIO(data))
t(u.__init__, io.BytesIO(data), buffers=5)
t(u.load)
print(sorted(u.memo.copy().items()))
`, `TypeError file must have a 'write' attribute
{}
(<class 'dict'>, ({},))
None
None
PicklingError Pickler.__init__() was not called by _pickle.Pickler.__init__()
{}
None
None
None
ValueError buffer_callback needs protocol >= 5
None
[1, [2]]
{}
None
None
{}
TypeError 'int' object is not iterable
[1, [2]]
TypeError file must have 'read' and 'readline' attributes
{}
(<class 'dict'>, ({},))
UnpicklingError Unpickler.__init__() was not called by _pickle.Unpickler.__init__()
TypeError 'int' object is not iterable
[1, [2]]
[(0, [1, [2]]), (1, [2])]
`)
}

// TestPickleRefilled checks a dict and a set that __reduce__ empties and
// fills again to their size. CPython never comes to the end of them.
func TestPickleRefilled(t *testing.T) {
	checkRaisesHere(t, `
import _pickle
class File:
    n = 0
    def write(self, data):
        self.n += 1
        if self.n > 50: raise OSError('the pickle does not end')
class K:
    def __init__(self, hash, f): self.hash = hash; self.f = f
    def __hash__(self): return self.hash
    def __reduce__(self):
        self.f()
        return int, ()
def t(o):
    try: print(_pickle.Pickler(File()).dump(o))
    except Exception as e: print(type(e).__name__, e)

def refill():
    d.clear()
    d.update({1: 1, 2: 2, 3: 3})
d = {i: i for i in range(8)}
for i in range(5): del d[i]
d[5] = K(5, refill)
t(d)

def refill():
    d.clear()
    d.update((i, i) for i in range(1001))
d = {i: i for i in range(3000)}
for i in range(1999): del d[i]
d[2997] = K(5, refill)
t(d)

def refill():
    s.clear()
    s.update({0, 1, 2})
s = {K(5, refill), K(6, refill), K(7, refill)}
t(s)
`, `RuntimeError dictionary changed size during iteration
RuntimeError dictionary changed size during iteration
RuntimeError set changed size during iteration
`)
}

// TestPickleReleasesInput checks that load() and loads() release the buffer
// of the pickle, whether they succeed or fail.
func TestPickleReleasesInput(t *testing.T) {
	checkSameAsCPython(t, `
import _pickle, io
class File:
    def __init__(self, data): self.data = bytearray(data)
    def read(self, n): return self.data
    def readline(self): return self.data
def t(f, *args):
    try: print(f(*args))
    except Exception as e: print(type(e).__name__, e)
for proto in range(6):
    data = _pickle.dumps([1, 'abc'], proto)
    for d in data, data[:-1], b'\xff', b'':
        b = bytearray(d)
        t(_pickle.loads, b)
        b.append(1)
        print(len(b))
data = b'\x80\x05]\x94.'
for d in b'.', b'\xff', b'':
    f = File(d)
    t(_pickle.load, f)
    f.data.append(1)
    f = File(d)
    t(lambda: _pickle.Unpickler(f).load())
    f.data.append(1)
class Buffer:
    def __buffer__(self, flags): print('buffer'); return memoryview(data)
    def __release_buffer__(self, view): print('release')
t(_pickle.loads, Buffer())
data = b'\xff'
t(_pickle.loads, Buffer())
`)
}

// TestPickleInputAfterError checks an Unpickler that is used again after its
// file returned something that is no buffer, when nothing of the released
// buffer may be read, and after an error at the end of the bytes of peek(),
// which the next read has to skip in the file.
func TestPickleInputAfterError(t *testing.T) {
	// CPython reads the memory of the released buffer.
	checkRaisesHere(t, `
import _pickle
def t(f, *args):
    try: print(f(*args))
    except Exception as e: print(type(e).__name__, e)
class File:
    data = [bytearray(b'\x80\x04(K\x01J\x01\x01'), 5, bytearray(b'\x80\x04K\x07.')]
    def read(self, n): return self.data.pop(0)
    readline = None
u = _pickle.Unpickler(File())
t(u.load)
t(u.load)
`, `TypeError a bytes-like object is required, not 'int'
7
`)
	checkSameAsCPython(t, `
import _pickle
class File:
    def __init__(self, data, convert): self.data = data; self.pos = 0; self.convert = convert
    def peek(self, n): return self.convert(self.data[self.pos:self.pos + 9])
    def read(self, n):
        data = self.data[self.pos:self.pos + n]
        self.pos += n
        return self.convert(data)
    readline = None
bad = b'\x80\x02]K\x01K\x02)R'
for convert in bytes, bytearray, memoryview:
    u = _pickle.Unpickler(File(bad + b'\x80\x02K\x07.' + b'\x80\x02K\x08.', convert))
    for i in range(4):
        try: print(u.load())
        except Exception as e: print(type(e).__name__, e)
`)
}

// A memo proxy that a call of its type made has no Pickler and no Unpickler,
// which ends CPython; here its memo is empty.
func TestPickleMemoProxyWithoutPickler(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 0, `
import io, pickle, _pickle
for o in _pickle.Pickler(io.BytesIO()), _pickle.Unpickler(io.BytesIO()):
    t = type(o.memo)
    p = t()
    print(t.__name__, p.copy(), p.__reduce__(), p.clear(), p.copy())
    o.memo = p
    print(o.memo.copy())
f = io.BytesIO()
p = _pickle.Pickler(f)
p.memo = type(p.memo)()
p.dump([1, [2]] * 2)
u = _pickle.Unpickler(io.BytesIO(f.getvalue()))
u.memo = type(u.memo)()
print(u.load())
`)
	want := `PicklerMemoProxy {} (<class 'dict'>, ({},)) None {}
{}
UnpicklerMemoProxy {} (<class 'dict'>, ({},)) None {}
{}
[1, [2], 1, [2]]
`
	if stdout != want || stderr != "" {
		t.Errorf("got:\n%s%s", stdout, stderr)
	}
}

// TestPickleArgumentsOfTheWrongType compares the messages for an encoding and
// errors that are no str with CPython's.
func TestPickleArgumentsOfTheWrongType(t *testing.T) {
	checkSameAsCPython(t, `
import io, pickle
for f in (lambda **k: pickle.loads(b'N.', **k), lambda **k: pickle.load(io.BytesIO(b'N.'), **k), lambda **k: pickle.Unpickler(io.BytesIO(b'N.'), **k)):
    for name in 'encoding', 'errors':
        for v in None, 5, b'x':
            try: f(**{name: v})
            except TypeError as e: print(e)
`)
}
