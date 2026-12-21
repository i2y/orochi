package vm

// Tests of the UnicodeError section of exceptions.go (Objects/exceptions.c
// of CPython 3.14.6: UnicodeEncodeError, UnicodeDecodeError,
// UnicodeTranslateError and their C API) and of the error handlers of
// codecs.go that use it: Python programs run with orochi and with CPython
// 3.14, whose outputs must be the same. The programs reach the C API
// through _testcapi: CPython's, and for orochi a translation of the
// functions of CPython's _testcapi that test the UnicodeError C API.

import (
	"strings"
	"testing"
)

// newUnicodeErrorInterp starts an interpreter for the programs of these
// tests (newCodecsTestInterp) and puts two modules in its sys.modules, as
// the start-up does not install the import system yet (see
// checkCollectionsProgram): _codecs, made by the function of the table of
// built-in modules, and _testcapi, the functions of CPython's _testcapi
// that call the UnicodeError C API (unicodeErrorTestCAPIMethods).
func newUnicodeErrorInterp(t *testing.T) *codecsInterp {
	t.Helper()
	ci := newCodecsTestInterp(t)
	var mod Value
	if p := codecsCatchPanic(func() { mod = PyInit__codecs(ci.ts) }); p != "" {
		t.Fatalf("_codecs: %s", p)
	}
	if mod.IsNULL() || _PyImport_SetModuleString(ci.ts, "_codecs", mod) < 0 {
		t.Fatalf("_codecs: %s", formatExceptionForPanic(ci.ts))
	}
	mod = PyModule_FromDef(ci.ts, &unicodeErrorTestCAPIModule)
	if mod.IsNULL() || _PyImport_SetModuleString(ci.ts, "_testcapi", mod) < 0 {
		t.Fatalf("_testcapi: %s", formatExceptionForPanic(ci.ts))
	}
	return ci
}

// checkUnicodeErrorProgram runs src (after unicodeErrorPrelude) in a
// newUnicodeErrorInterp and with CPython, and reports the differences of
// their output and exit status. The programs catch the exceptions they
// provoke: one that ended a program would leave the rest of it untested,
// so CPython's run must end with status 0 and print nothing to the
// standard error.
func checkUnicodeErrorProgram(t *testing.T, src string) {
	t.Helper()
	ci := newUnicodeErrorInterp(t)
	src = unicodeErrorPrelude + src
	wantOut, wantErr, wantStatus := runCPythonFull(t, src)
	if wantStatus != 0 || wantErr != "" {
		t.Fatalf("CPython: exit status %d\n%s", wantStatus, wantErr)
	}
	gotOut, gotErr, gotStatus := ci.run(t, src)
	if gotStatus == wantStatus && gotOut == wantOut && gotErr == wantErr {
		return
	}
	// While the tree is ported to 3.15, output that matches the 3.15
	// reference exactly is as good as the 3.14 oracle's.
	if matches315Reference(t, src, gotOut, gotErr, gotStatus) {
		return
	}
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// unicodeErrorPrelude is the start of the programs of these tests: show
// prints what a call returns or the exception it raises, with the
// attributes of a UnicodeError; safe and sstr print values and str()
// results without addresses and without failing.
const unicodeErrorPrelude = `def safe(v):
    if isinstance(v, (str, bytes, int, float, type(None))):
        return ascii(v)
    if isinstance(v, tuple):
        return '(' + ', '.join(map(safe, v)) + ')'
    return '<' + type(v).__name__ + '>'

def sstr(x):
    try:
        return ascii(str(x))
    except Exception as e:
        return '<str: %s %s>' % (type(e).__name__, ascii(str(e)))

def attrs(e):
    out = []
    for n in ('encoding', 'object', 'start', 'end', 'reason'):
        try:
            out.append(safe(getattr(e, n)))
        except Exception as x:
            out.append('<%s %s>' % (type(x).__name__, ascii(str(x))))
    return ' '.join(out)

def show(f, *a, **k):
    try:
        r = f(*a, **k)
    except Exception as e:
        print('  ', type(e).__name__, sstr(e))
        if isinstance(e, UnicodeError):
            print('    ', safe(e.args), attrs(e))
    else:
        if isinstance(r, BaseException):
            print('  ', type(r).__name__, safe(r.args), sstr(r))
            print('    ', attrs(r))
        else:
            print('  ', safe(r))

class S(str):
    pass

class S2(str):
    def __str__(self):
        return 'S2.__str__'

class B(bytes):
    pass

class I:
    def __index__(self):
        return 2

class BadIndex:
    def __index__(self):
        raise KeyError('index')

class Other:
    pass
`

// TestUnicodeErrorConstructors compares the construction of the three
// types (and UnicodeError) with every argument shape: counts, types,
// subclasses of str and bytes, buffers, integers out of range,
// __index__, keywords, and calling __init__ again.
func TestUnicodeErrorConstructors(t *testing.T) {
	checkUnicodeErrorProgram(t, `
ARGS = [
    (),
    ('utf-8',),
    ('utf-8', 'abc'),
    ('utf-8', 'abc', 1),
    ('utf-8', 'abc', 1, 2),
    ('utf-8', 'abc', 1, 2, 'reason'),
    ('utf-8', b'abc', 1, 2, 'reason'),
    ('utf-8', 'abc', 1, 2, 'reason', 'extra'),
    ('abc', 1, 2, 'reason'),
    (b'abc', 1, 2, 'reason'),
    ('abc', 1, 2, 'reason', 'extra'),
    (5, 'abc', 1, 2, 'reason'),
    (b'utf-8', 'abc', 1, 2, 'reason'),
    (None, b'abc', 1, 2, 'reason'),
    (S('utf-8'), S('abc'), 1, 2, S('reason')),
    (S2('utf-8'), S2('abc'), 1, 2, S2('reason')),
    ('utf-8', B(b'abc'), 1, 2, 'reason'),
    ('utf-8', memoryview(b'abc'), 1, 2, 'reason'),
    ('utf-8', memoryview(b'abcdef')[1:4], 1, 2, 'reason'),
    ('utf-8', memoryview(b'abcdef')[::2], 1, 2, 'reason'),
    ('utf-8', memoryview(b'abcd').cast('B', (2, 2)), 1, 2, 'reason'),
    ('utf-8', memoryview(b'\x00\x01\x02\x03').cast('H'), 1, 2, 'reason'),
    ('utf-8', None, 1, 2, 'reason'),
    ('utf-8', 5, 1, 2, 'reason'),
    ('utf-8', ['a'], 1, 2, 'reason'),
    ('utf-8', 'abc', 1.5, 2, 'reason'),
    ('utf-8', 'abc', '1', 2, 'reason'),
    ('utf-8', 'abc', True, False, 'reason'),
    ('utf-8', 'abc', I(), I(), 'reason'),
    ('utf-8', 'abc', BadIndex(), 2, 'reason'),
    ('utf-8', 'abc', 1, BadIndex(), 'reason'),
    ('utf-8', 'abc', 2**63, 2, 'reason'),
    ('utf-8', 'abc', -2**63 - 1, 2, 'reason'),
    ('utf-8', 'abc', 1, 2**100, 'reason'),
    ('utf-8', 'abc', 2**63 - 1, -2**63, 'reason'),
    ('utf-8', 'abc', 1, None, 'reason'),
    ('utf-8', 'abc', 1, 2, 5),
    ('utf-8', 'abc', 1, 2, b'reason'),
    ('utf-8', 'abc', 1, 2, None),
    ('abc', 1, 2, 5),
    (5, 1, 2, 'reason'),
    ('abc', 1, 'x', 'reason'),
    ('abc', 1.0, 2, 'reason'),
    (S('abc'), -1, -2, S2('reason')),
    ('', 0, 0, ''),
    ('utf-8', '', 0, 0, ''),
    ('utf-8', b'', 0, 0, ''),
    ('\udc80', '\ud800', 0, 1, '\udfff'),
    ('\udc80', b'\xff', 0, 1, '\udfff'),
]
for t in (UnicodeEncodeError, UnicodeDecodeError, UnicodeTranslateError):
    for i, a in enumerate(ARGS):
        print(t.__name__, i, safe(a))
        show(t, *a)
for i, a in enumerate([(), ('x',), ('x', 'y'), (1, 2, 3, 4, 5), ('utf-8', 'abc', 1, 2, 'reason')]):
    print('UnicodeError', i)
    show(UnicodeError, *a)
    show(lambda: attrs(UnicodeError(*a)))

print('keywords')
show(UnicodeEncodeError, 'utf-8', 'abc', 1, 2, reason='r')
show(UnicodeEncodeError, encoding='utf-8', object='abc', start=1, end=2, reason='r')
show(UnicodeEncodeError, 'utf-8', 'abc', 1, 2, 'r', **{})
show(UnicodeDecodeError, 'utf-8', b'abc', 1, 2, 'r', x=1)
show(UnicodeDecodeError, x=1)
show(UnicodeTranslateError, 'abc', 1, 2, 'r', x=1)
show(UnicodeTranslateError, x=1)
show(UnicodeError, x=1)
show(UnicodeError, 'a', x=1)

print('__init__ again')
e = UnicodeEncodeError('utf-8', 'abc', 1, 2, 'r')
show(e.__init__, 'latin-1', 'xyz', 0, 1, 'w')
print(safe(e.args), attrs(e), sstr(e))
show(e.__init__, 1)
print(safe(e.args), attrs(e), sstr(e))
show(e.__init__, 'a', 'b', 0, 1, 'c', k=1)
print(safe(e.args), attrs(e), sstr(e))
show(e.__init__)
print(safe(e.args), attrs(e), sstr(e))
d = UnicodeDecodeError('utf-8', b'abc', 1, 2, 'r')
show(d.__init__, 'x', memoryview(b'\xff\xfe'), 0, 2, 'y')
print(safe(d.args), attrs(d), sstr(d))
show(d.__init__, 'x', 'not bytes', 0, 2, 'y')
print(safe(d.args), attrs(d), sstr(d))
tr = UnicodeTranslateError('abc', 1, 2, 'r')
show(tr.__init__, 'zz', 0, 1, 'q')
print(safe(tr.args), attrs(tr), sstr(tr))
show(UnicodeEncodeError.__init__, d, 'utf-8', 'abc', 1, 2, 'r')
show(UnicodeDecodeError.__init__, e, 'utf-8', b'abc', 1, 2, 'r')
show(UnicodeTranslateError.__init__, ValueError(), 'abc', 1, 2, 'r')
show(UnicodeEncodeError.__new__, ValueError)
show(UnicodeEncodeError.__new__, int)
show(lambda: type(UnicodeEncodeError.__new__(UnicodeDecodeError, 1)).__name__)
`)
}

// TestUnicodeErrorStr compares str() of the three types with start and end
// in and out of range (negative, past the end, end before start, the
// limits of Py_ssize_t), with empty objects and one-character objects of
// every width, and with reason, encoding and object that are not what the
// constructor makes: other types, deleted, a __str__ that fails or that
// changes the object.
func TestUnicodeErrorStr(t *testing.T) {
	checkUnicodeErrorProgram(t, `
STRS = ['', 'a', '\x00', '\x7f', '\x80', '\xe9', '\xff', '\U00000100', '\U000020ac', '\U0000d800', '\U0000dc80', '\U0000ffff',
        '\U00010000', '\U0001f600', '\U0010ffff', 'abc', 'a\xe9\U000020ac\U0001f600', S('\U000020ac')]
BYTES = [b'', b'a', b'\x00', b'\x7f', b'\x80', b'\xff', b'abc', b'a\xff\x80c', B(b'\xfe')]
RANGES = [(0, 0), (0, 1), (1, 2), (2, 3), (0, 2), (1, 1), (2, 1), (-1, 0), (-1, 1), (0, -1), (-2, -1),
          (3, 4), (4, 5), (5, 6), (100, 101), (-100, -99), (0, 100), (2**63 - 1, 2**63 - 1),
          (-2**63, -2**63), (0, -2**63), (2**63 - 2, 2**63 - 1), (-2**63, 2**63 - 1)]
for o in STRS:
    for s, e in RANGES:
        print(ascii(o), s, e)
        show(lambda: str(UnicodeEncodeError('enc', o, s, e, 'why')))
        show(lambda: str(UnicodeTranslateError(o, s, e, 'why')))
for o in BYTES:
    for s, e in RANGES:
        print(ascii(o), s, e)
        show(lambda: str(UnicodeDecodeError('enc', o, s, e, 'why')))

class Evil:
    def __init__(self, exc, value):
        self.exc = exc
        self.value = value
    def __str__(self):
        self.exc.object = self.value
        return 'evil'

class Raises:
    def __str__(self):
        raise KeyError('no str')

class NotStr:
    def __str__(self):
        return 5

MAKERS = [lambda: UnicodeEncodeError('enc', 'a\xe9c', 1, 2, 'why'),
          lambda: UnicodeDecodeError('enc', b'a\xffc', 1, 2, 'why'),
          lambda: UnicodeTranslateError('a\xe9c', 1, 2, 'why'),
          lambda: UnicodeEncodeError('enc', 'a\xe9c', 0, 3, 'why'),
          lambda: UnicodeDecodeError('enc', b'a\xffc', 0, 3, 'why'),
          lambda: UnicodeTranslateError('a\xe9c', 0, 3, 'why')]
for make in MAKERS:
    e = make()
    print(type(e).__name__, sstr(e), ascii(repr(e)))
    for name in ('reason', 'encoding'):
        for v in (5, None, b'x', S2('s2'), S('s'), '\udc80', Raises(), NotStr()):
            e = make()
            setattr(e, name, v)
            print(' ', name, type(v).__name__, sstr(e))
        e = make()
        delattr(e, name)
        print(' ', name, 'deleted', sstr(e))
    for v in (5, None, b'xyz', 'xyz', S('xyz'), B(b'xyz'), memoryview(b'xyz'), ['x', 'y', 'z']):
        e = make()
        e.object = v
        print('  object', type(v).__name__, sstr(e))
    e = make()
    del e.object
    print('  object deleted', sstr(e))
    for v in (5, b'xy', 'xy'):
        e = make()
        e.reason = Evil(e, v)
        print('  reason mutates object to', type(v).__name__, sstr(e))
        e = make()
        e.encoding = Evil(e, v)
        print('  encoding mutates object to', type(v).__name__, sstr(e))
    e = make()
    e.start = e.end = 2**63 - 1
    print('  huge', sstr(e))
    e.start, e.end = 1, 1
    print('  empty range', sstr(e))
`)
}

// TestUnicodeErrorAttributes compares setting and deleting the attributes
// of the three types (start and end take indexes and cannot be deleted;
// encoding, object and reason take anything and read as None once
// deleted), instances made by __new__ alone, whose attributes are not set,
// __reduce__ and __setstate__, and the types themselves: their dicts, the
// descriptors of the members (UnicodeError_members) and their layout.
func TestUnicodeErrorAttributes(t *testing.T) {
	checkUnicodeErrorProgram(t, `
MAKERS = [lambda: UnicodeEncodeError('enc', 'abc', 1, 2, 'why'),
          lambda: UnicodeDecodeError('enc', b'abc', 1, 2, 'why'),
          lambda: UnicodeTranslateError('abc', 1, 2, 'why')]
for make in MAKERS:
    e = make()
    print(type(e).__name__, attrs(e))
    for name in ('start', 'end'):
        for v in (5, -5, 0, True, 2**63 - 1, -2**63, 2**63, -2**63 - 1, 2**100, 1.5, '3', None, I(), BadIndex()):
            e = make()
            def setit():
                setattr(e, name, v)
                return getattr(e, name)
            print(' ', name, safe(v))
            show(setit)
            print('    ', attrs(e), sstr(e))
        e = make()
        print(' ', 'del', name)
        show(delattr, e, name)
        print('    ', attrs(e))
    for name in ('encoding', 'object', 'reason'):
        for v in (5, None, 'x', b'x', S('s'), B(b'b'), Other):
            e = make()
            def setit():
                setattr(e, name, v)
                return getattr(e, name)
            print(' ', name, safe(v))
            show(setit)
            print('    ', sstr(e))
        e = make()
        print(' ', 'del', name)
        show(delattr, e, name)
        show(delattr, e, name)
        print('    ', attrs(e), sstr(e))
    e = make()
    e.x = 1
    show(e.__reduce__)
    show(e.__setstate__, {'start': 7, 'end': 8, 'reason': 'set', 'y': 2})
    print('    ', attrs(e), e.x, e.y, sstr(e))
    show(e.__setstate__, {'start': 'x'})
    show(e.__setstate__, 5)
    print('    ', attrs(e), ascii(sorted(e.__dict__)))
    show(e.with_traceback, None)
    e.add_note('note')
    print('    ', e.__notes__)

for t in (UnicodeEncodeError, UnicodeDecodeError, UnicodeTranslateError):
    print(t.__name__, 'new only')
    e = t.__new__(t)
    print('  ', attrs(e), safe(e.args), sstr(e), ascii(repr(e)))
    e = t.__new__(t, 'a', 'b', 1, 2, 'c')
    print('  ', attrs(e), safe(e.args), sstr(e), ascii(repr(e)))
    e = t.__new__(t, 1, x=3)
    print('  ', attrs(e), safe(e.args), sstr(e), ascii(repr(e)))
    for o in ('abc', b'abc', 5):
        e = t.__new__(t)
        e.object = o
        print('   object', safe(o), attrs(e), sstr(e))
        e.start, e.end = 1, 2
        print('   object', safe(o), attrs(e), sstr(e))
    e = t.__new__(t)
    e.reason = 'r'
    e.encoding = 'enc'
    print('  ', attrs(e), sstr(e))
    show(e.__reduce__)

print('UnicodeError')
e = UnicodeError('x', 1)
show(getattr, e, 'start')
show(setattr, e, 'start', 1)
print(e.start, sstr(e), ascii(repr(e)))
print(UnicodeError.__mro__)
for t in (UnicodeError, UnicodeEncodeError, UnicodeDecodeError, UnicodeTranslateError):
    print(t.__name__, t.__base__.__name__, ascii(t.__doc__), t.__module__)
    print('  ', sorted(t.__dict__))
    print('  ', t.__basicsize__, t.__dictoffset__, t.__weakrefoffset__, bool(t.__flags__ & (1 << 10)))
    for k in ('encoding', 'object', 'start', 'end', 'reason'):
        d = t.__dict__.get(k)
        if d is not None:
            print('  ', k, type(d).__name__, ascii(d.__doc__), d.__objclass__.__name__)
`)
}

// TestUnicodeErrorSubclasses compares subclasses of the three types: with
// __init__ that does not call the base's (whose attributes are not set),
// that calls it with other arguments, with __str__ that calls the base's,
// __slots__, and subclasses of UnicodeError itself.
func TestUnicodeErrorSubclasses(t *testing.T) {
	checkUnicodeErrorProgram(t, `
class MyEnc(UnicodeEncodeError):
    pass

class MyEnc2(UnicodeEncodeError):
    def __init__(self, *a):
        pass

class MyEnc3(UnicodeEncodeError):
    def __init__(self, obj):
        super().__init__('enc', obj, 0, 1, 'why')
    def __str__(self):
        return 'My:' + super().__str__()

class MyDec(UnicodeDecodeError):
    __slots__ = ('extra',)

class MyDec2(UnicodeDecodeError):
    def __new__(cls, *args):
        self = super().__new__(cls, *args)
        self.extra = 'new'
        return self

class MyTr(UnicodeTranslateError):
    def __init__(self, encoding, *args, **kwargs):
        super().__init__(*args, **kwargs)

class MyU(UnicodeError):
    pass

class Both(MyEnc, UnicodeEncodeError):
    pass

for make in [lambda: MyEnc('enc', 'a\xe9c', 1, 2, 'why'),
             lambda: MyEnc('enc', 'a\xe9c', 1, 2),
             lambda: MyEnc2('enc', 'a\xe9c', 1, 2, 'why'),
             lambda: MyEnc2(),
             lambda: MyEnc3('\U000020ac'),
             lambda: MyEnc3(5),
             lambda: MyDec('enc', b'a\xffc', 1, 2, 'why'),
             lambda: MyDec('enc', memoryview(b'a\xffc'), 0, 2, 'why'),
             lambda: MyDec2('enc', b'a\xffc', 1, 2, 'why'),
             lambda: MyTr('enc', 'a\xe9c', 1, 2, 'why'),
             lambda: MyTr('enc', 'a\xe9c', 1, 2),
             lambda: MyU('enc', 'a\xe9c', 1, 2, 'why'),
             lambda: Both('enc', 'a\U0001f600c', 1, 2, 'why')]:
    try:
        e = make()
    except Exception as x:
        print('  ', type(x).__name__, sstr(x))
        continue
    r = repr(e)
    if '<memory at ' in r:
        r = '<a repr with an address>'
    print(type(e).__name__, safe(e.args), sstr(e), ascii(r))
    print('  ', attrs(e))
    if isinstance(e, (UnicodeEncodeError, UnicodeDecodeError, UnicodeTranslateError)):
        e.start, e.end = 0, 1
        print('  ', sstr(e))
        show(setattr, e, 'extra', 1)
        show(getattr, e, 'extra')
        show(setattr, e, 'other', 1)
`)
}

// TestUnicodeErrorCAPI compares the C API functions of the start and end
// of the three types (PyUnicode{Encode,Decode,Translate}Error_{Get,Set}
// {Start,End}) through CPython's _testcapi, whose functions that call
// them unicodeErrorTestCAPIMethods translates: the clipping of the
// getters (the cases of Lib/test/test_capi/test_exceptions.py and more),
// the setters, the type checks of self and of the object.
func TestUnicodeErrorCAPI(t *testing.T) {
	if strings.TrimSpace(runCPython(t, "try:\n import _testcapi\n print(1)\nexcept ImportError:\n print(0)")) != "1" {
		t.Skip("CPython has no _testcapi")
	}
	checkUnicodeErrorProgram(t, `
import _testcapi

class TestUnicodeTranslateError(UnicodeTranslateError):
    # UnicodeTranslateError takes 4 arguments instead of 5,
    # so we just make a UnicodeTranslateError class that is
    # compatible with the UnicodeError.__init__.
    def __init__(self, encoding, *args, **kwargs):
        super().__init__(*args, **kwargs)

KINDS = [('encode', 'x', UnicodeEncodeError), ('decode', b'x', UnicodeDecodeError),
         ('translate', 'x', TestUnicodeTranslateError)]
for kind, literal, exc_type in KINDS:
    get_start = getattr(_testcapi, 'unicode_%s_get_start' % kind)
    set_start = getattr(_testcapi, 'unicode_%s_set_start' % kind)
    get_end = getattr(_testcapi, 'unicode_%s_get_end' % kind)
    set_end = getattr(_testcapi, 'unicode_%s_set_end' % kind)
    print(kind)
    for obj_len, start in [(5, 0), (5, 1), (5, 2), (0, 0), (0, 1), (0, 10), (5, 5), (5, 10), (0, -1), (1, -1),
                           (2, -1), (2, -2), (1, 0), (1, 1), (3, 2**63 - 1), (3, -2**63)]:
        exc = exc_type('utf-8', literal * obj_len, start, obj_len, 'reason')
        print('  get_start', obj_len, start)
        show(get_start, exc)
    for obj_len, end in [(5, 0), (5, 1), (5, 2), (0, 0), (0, 1), (0, 10), (1, 1), (1, 2), (5, 5), (5, 10),
                         (0, -1), (1, -1), (2, -1), (2, -2), (1, 0), (3, 2**63 - 1), (3, -2**63)]:
        exc = exc_type('utf-8', literal * obj_len, 0, end, 'reason')
        print('  get_end', obj_len, end)
        show(get_end, exc)
    for new in list(range(-10, 10)) + [2**63 - 1, -2**63]:
        exc = exc_type('utf-8', literal * 5, 0, 5, 'reason')
        print('  set_start', new)
        show(set_start, exc, new)
        print('    ', exc.start, sstr(exc))
        show(get_start, exc)
        exc = exc_type('utf-8', literal * 5, 0, 5, 'reason')
        print('  set_end', new)
        show(set_end, exc, new)
        print('    ', exc.end, sstr(exc))
        show(get_end, exc)
    for bad in (5, 'x', b'x', None, ValueError('v'), Other(), UnicodeWarning('w')):
        print('  bad', type(bad).__name__)
        show(get_start, bad)
        show(get_end, bad)
        show(set_start, bad, 1)
        show(set_end, bad, 1)
    for other in (UnicodeEncodeError('utf-8', 'abc', 1, 2, 'r'), UnicodeDecodeError('utf-8', b'abc', 1, 2, 'r'),
                  UnicodeTranslateError('abc', 1, 2, 'r')):
        print('  other', type(other).__name__)
        show(get_start, other)
        show(get_end, other)
        show(set_start, other, 7)
        show(set_end, other, 8)
        print('    ', attrs(other))
    for obj in (5, None, 'abc', b'abc', S('abc'), B(b'abc'), memoryview(b'abc')):
        exc = exc_type('utf-8', literal * 3, 1, 2, 'reason')
        exc.object = obj
        print('  object', type(obj).__name__)
        show(get_start, exc)
        show(get_end, exc)
        show(set_start, exc, 0)
        show(set_end, exc, 3)
        print('    ', exc.start, exc.end)
    exc = exc_type('utf-8', literal * 3, 1, 2, 'reason')
    del exc.object
    print('  object deleted')
    show(get_start, exc)
    show(get_end, exc)
    exc = exc_type.__new__(exc_type)
    print('  new only')
    show(get_start, exc)
    show(get_end, exc)
    show(set_start, exc, 1)
    show(set_end, exc, 2)
    print('    ', attrs(exc))
`)
}

// TestUnicodeErrorHandlers compares the built-in error handlers called
// directly on crafted exceptions: start and end in and out of range,
// empty objects, objects of the wrong type or deleted, the encodings that
// surrogatepass recognizes and wrong ones, subclasses, and exceptions that
// the handlers do not handle.
func TestUnicodeErrorHandlers(t *testing.T) {
	checkUnicodeErrorProgram(t, `
import _codecs

NAMES = ['strict', 'ignore', 'replace', 'backslashreplace', 'namereplace', 'xmlcharrefreplace',
         'surrogateescape', 'surrogatepass']
HANDLERS = [(n, _codecs.lookup_error(n)) for n in NAMES]
RANGES = [(0, 0), (0, 1), (1, 3), (-5, 2), (3, 1), (2, 100), (100, 200), (-100, -50), (0, 100),
          (-2**63, 2**63 - 1), (2**63 - 1, 2**63 - 1)]
EXCS = []
for o in ['', 'a', 'a\xe9\U000020ac\U0001f600\U0000d800\U0000dc80b', '\udc80\udcff\udc00\udc7f', '\U0000d800\U0000dfff',
          'ab\x00\U000e0001\U00000300', S('\udc80\udc81')]:
    for s, e in RANGES:
        EXCS.append(UnicodeEncodeError('utf-8', o, s, e, 'why'))
        EXCS.append(UnicodeTranslateError(o, s, e, 'why'))
for o in [b'', b'a', b'a\xff\xed\xa0\x80\x80b', b'\x80\x81\x82\x83\x84\x85', b'\xed\xb2\x80x',
          b'\x00\xd8\x00\xdc', b'\x00\x00\xd8\x00', b'\x7f\x80', B(b'\xff\xfe')]:
    for s, e in RANGES:
        EXCS.append(UnicodeDecodeError('utf-8', o, s, e, 'why'))
ENCODINGS = ['utf-8', 'UTF8', 'utf_8', 'Utf-8', 'utf-16', 'utf-16-le', 'UTF-16BE', 'utf_16_le', 'utf16le',
             'utf-32', 'utf-32le', 'UTF32_BE', 'utf-32-be', 'utf-8\x00x', 'utf-16\x00', 'utf-16-be\x00x',
             'cp65001', 'CP65001', 'cp65001\x00x', 'utf', 'utf-', 'utf-7', 'utf-16-xx', 'utf-16-b', 'latin-1',
             '', '\udc80', 'utf-8\udc80', S('utf-16-le')]
for enc in ENCODINGS:
    EXCS.append(UnicodeEncodeError(enc, 'a\U0000d800\U0000dfffb\udc80', 1, 3, 'why'))
    EXCS.append(UnicodeEncodeError(enc, 'a\U0000d800\U0000dfffb\udc80', 4, 5, 'why'))
    EXCS.append(UnicodeEncodeError(enc, 'ab', 0, 2, 'why'))
    for o in (b'a\xed\xa0\x80b', b'\x00\xd8a', b'\xd8\x00a', b'\x00\xd8\x00\x00a', b'\x00\x00\xd8\x00a',
              b'\xed\xa0', b'\xed', b'a'):
        EXCS.append(UnicodeDecodeError(enc, o, 0, 3, 'why'))
        EXCS.append(UnicodeDecodeError(enc, o, 1, 2, 'why'))

def wrong(make, attr, value):
    e = make()
    if value is DELETE:
        delattr(e, attr)
    else:
        setattr(e, attr, value)
    return e
DELETE = object()
for v in (b'abc', 5, None, S('a\udc80c'), DELETE):
    EXCS.append(wrong(lambda: UnicodeEncodeError('utf-8', 'a\udc80c', 1, 2, 'why'), 'object', v))
    EXCS.append(wrong(lambda: UnicodeTranslateError('a\udc80c', 1, 2, 'why'), 'object', v))
for v in ('abc', 5, None, B(b'a\x80c'), memoryview(b'a\x80c'), DELETE):
    EXCS.append(wrong(lambda: UnicodeDecodeError('utf-8', b'a\x80c', 1, 2, 'why'), 'object', v))
for v in (5, None, b'utf-8', DELETE):
    EXCS.append(wrong(lambda: UnicodeEncodeError('utf-8', 'a\udc80c', 1, 2, 'why'), 'encoding', v))
    EXCS.append(wrong(lambda: UnicodeDecodeError('utf-8', b'a\xed\xa0\x80c', 1, 4, 'why'), 'encoding', v))
for v in (5, None, DELETE):
    EXCS.append(wrong(lambda: UnicodeEncodeError('utf-8', 'a\udc80c', 1, 2, 'why'), 'reason', v))
    EXCS.append(wrong(lambda: UnicodeDecodeError('utf-8', b'a\x80c', 1, 2, 'why'), 'reason', v))
    EXCS.append(wrong(lambda: UnicodeTranslateError('a\udc80c', 1, 2, 'why'), 'reason', v))

class MyEnc(UnicodeEncodeError):
    pass
class MyDec(UnicodeDecodeError):
    pass
class MyTr(UnicodeTranslateError):
    pass
class MyU(UnicodeError):
    pass
EXCS += [MyEnc('utf-8', 'a\udc80c', 1, 2, 'why'), MyDec('utf-8', b'a\x80c', 1, 2, 'why'),
         MyTr('a\udc80c', 1, 2, 'why'), MyU('x'), UnicodeError('utf-8', 'a', 0, 1, 'why'), ValueError('v'),
         KeyError('k'), 'not an exception', 5, None, UnicodeWarning('w'), UnicodeEncodeError.__new__(UnicodeEncodeError),
         UnicodeDecodeError.__new__(UnicodeDecodeError), UnicodeTranslateError.__new__(UnicodeTranslateError)]

for n, h in HANDLERS:
    print(n)
    for i, e in enumerate(EXCS):
        if isinstance(e, UnicodeError):
            print(' ', i, type(e).__name__, attrs(e))
        else:
            print(' ', i, safe(e))
        show(h, e)
    show(h)
    show(h, EXCS[0], EXCS[0])
`)
}

// TestUnicodeErrorCodecReuse compares what codecs do with the exception
// that they pass to an error handler and reuse for the next error of the
// same call (make_encode_exception and make_decode_exception set its
// start, end and reason through the C API): a handler that changes the
// exception's attributes, deletes or replaces its object.
func TestUnicodeErrorCodecReuse(t *testing.T) {
	checkUnicodeErrorProgram(t, `
import _codecs

seen = []
def rec(exc):
    seen.append(exc)
    print('   handler', type(exc).__name__, attrs(exc), len(seen), seen[0] is exc)
    exc.reason = 5
    exc.start = -7
    return ('?', exc.end)
_codecs.register_error('test.rec', rec)
for f, a in [(_codecs.ascii_encode, ('a\xe9b\U000020acc\U0001f600', 'test.rec')),
             (_codecs.latin_1_encode, ('a\xe9b\U000020acc\U0001f600', 'test.rec')),
             (_codecs.utf_8_encode, ('a\ud800b\udc80c', 'test.rec')),
             (_codecs.utf_16_le_encode, ('a\ud800b\udc80c', 'test.rec')),
             (_codecs.charmap_encode, ('a\xe9b\U000020acc', 'test.rec', None)),
             (_codecs.utf_8_decode, (b'a\xffb\xfec\xed\xa0\x80', 'test.rec', True)),
             (_codecs.ascii_decode, (b'a\xffb\xfec', 'test.rec')),
             (_codecs.utf_16_le_decode, (b'a\x00\x00\xdcb\x00\x00\xdc', 'test.rec', True)),
             (_codecs.unicode_escape_decode, (b'a\\xzb\\x1', 'test.rec', True)),
             (_codecs.charmap_decode, (b'a\xffb', 'test.rec', 'ab'))]:
    seen.clear()
    print(f.__name__)
    show(f, *a)
show(lambda: 'a\xe9b\xe9'.encode('ascii', 'test.rec'))
show(lambda: b'a\xffb\xff'.decode('utf-8', 'test.rec'))

def delobj(exc):
    del exc.object
    return ('!', exc.end)
_codecs.register_error('test.delobj', delobj)
def strobj(exc):
    exc.object = 'not bytes'
    return ('!', exc.end)
_codecs.register_error('test.strobj', strobj)
def subobj(exc):
    exc.object = B(b'0123\xff56789')
    return ('!', exc.end)
_codecs.register_error('test.subobj', subobj)
def delreason(exc):
    print('   handler', attrs(exc))
    del exc.reason
    del exc.encoding
    return ('!', exc.end)
_codecs.register_error('test.delreason', delreason)
for h in ('test.delobj', 'test.strobj', 'test.subobj', 'test.delreason'):
    print(h)
    show(_codecs.utf_8_decode, b'ab\xffc\xffd', h, True)
    show(_codecs.ascii_decode, b'ab\xffc\xffd', h)
    show(_codecs.ascii_encode, 'ab\xffc\xffd', h)
    show(_codecs.unicode_escape_decode, b'ab\\xzc\\xzd', h, True)
`)
}

// unicodeErrorTestCAPIModule is the _testcapi module of the orochi runs
// of these tests: the functions of CPython's _testcapi that test the
// UnicodeError C API.
var unicodeErrorTestCAPIModule = PyModuleDef{
	MName:    "_testcapi",
	MMethods: unicodeErrorTestCAPIMethods,
}

// unicodeErrorTestCAPIMethods translate the functions of
// Modules/_testcapi/exceptions.c that test the UnicodeError C API:
// unicode_{encode,decode,translate}_{get,set}_{start,end}.
var unicodeErrorTestCAPIMethods = []PyMethodDef{
	unicodeErrorTestGet("unicode_encode_get_start", PyUnicodeEncodeError_GetStart),
	unicodeErrorTestGet("unicode_decode_get_start", PyUnicodeDecodeError_GetStart),
	unicodeErrorTestGet("unicode_translate_get_start", PyUnicodeTranslateError_GetStart),
	unicodeErrorTestSet("unicode_encode_set_start", PyUnicodeEncodeError_SetStart),
	unicodeErrorTestSet("unicode_decode_set_start", PyUnicodeDecodeError_SetStart),
	unicodeErrorTestSet("unicode_translate_set_start", PyUnicodeTranslateError_SetStart),
	unicodeErrorTestGet("unicode_encode_get_end", PyUnicodeEncodeError_GetEnd),
	unicodeErrorTestGet("unicode_decode_get_end", PyUnicodeDecodeError_GetEnd),
	unicodeErrorTestGet("unicode_translate_get_end", PyUnicodeTranslateError_GetEnd),
	unicodeErrorTestSet("unicode_encode_set_end", PyUnicodeEncodeError_SetEnd),
	unicodeErrorTestSet("unicode_decode_set_end", PyUnicodeDecodeError_SetEnd),
	unicodeErrorTestSet("unicode_translate_set_end", PyUnicodeTranslateError_SetEnd),
}

// unicodeErrorTestGet is a METH_O function of _testcapi that calls the
// getter get and returns what it stores (RETURN_SIZE).
func unicodeErrorTestGet(name string, get func(*ThreadState, Value, *int) int) PyMethodDef {
	return PyMethodDef{MlName: name, MlFlags: METH_O,
		MlMeth: func(ts *ThreadState, module, arg Value) Value {
			var value int
			if get(ts, arg, &value) < 0 {
				return NULL
			}
			// RETURN_SIZE(value)
			if value == -1 {
				return NULL
			}
			return PyLong_FromSsize_t(value)
		}}
}

// unicodeErrorTestSet is a METH_VARARGS function of _testcapi that parses
// an exception and a Py_ssize_t ("On") and calls the setter set with them.
// C tests PyArg_ParseTuple(...) < 0, which never holds, so that arguments
// that do not parse go on unparsed: the programs pass only arguments that
// parse.
func unicodeErrorTestSet(name string, set func(*ThreadState, Value, int) int) PyMethodDef {
	return PyMethodDef{MlName: name, MlFlags: METH_VARARGS,
		MlMeth: func(ts *ThreadState, module Value, args *TupleObject) Value {
			var exc Value
			var value int
			if !PyArg_ParseTuple(ts, args, "On", &exc, &value) {
				return NULL
			}
			if set(ts, exc, value) < 0 {
				return NULL
			}
			return Py_None
		}}
}
