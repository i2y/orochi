package vm

import "testing"

// TestVectorcallStackSameAsCPython calls C functions, types and other
// callables from C code: they get their arguments in a copy on the data
// stack of the thread, which is used again after each call.
func TestVectorcallStackSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import functools, itertools, operator, sys, types

# partial and the bound methods keep their arguments
ps = [f(1) for f in map(functools.partial(functools.partial, functools.partial), [max, min, print])]
print([(p.func.__name__, p.args) for p in ps])
print([p(5, 3) for p in ps[:2]])
print(list(map(types.SimpleNamespace, [{'a': 1}, {'b': [2]}])))
print(list(map(types.MethodType, [len, str], ['abc', 5]))[0]())

# containers and iterators made of the arguments
made = list(map(zip, ['ab', 'cd'], [(1, 2), (3, 4)]))
made += map(itertools.chain, ['ab', 'cd'], [(1, 2), (3, 4)])
made += map(itertools.product, ['ab', 'cd'], [(1, 2), (3, 4)])
made += map(map, [operator.add, operator.mul], [(1, 2), (3, 4)], [(5, 6), (7, 8)])
made += map(slice, 'ab', 'cd', 'ef')
made += map(range, [1, 2], [5, 6])
print([m if isinstance(m, slice) else list(m) for m in made])
print(list(map(ValueError, 'ab', 'cd')), [e.args for e in map(OSError, [1, 2], ['x', 'y'])])

# a call in a call in a call, with an exception on the way
class K:
    def __init__(self, n):
        self.n = n
    def __lt__(self, other):
        return min(self.n, other.n, key=int) == self.n and self.n != other.n
    def __call__(self, *args):
        if self.n == 0:
            raise KeyError(args)
        return tuple(map(K(self.n - 1), args, [self.n] * len(args)))
print([k.n for k in sorted(map(K, [3, 1, 2, 5, 4]))])
try:
    print(K(3)(1, 2))
except KeyError as e:
    print(repr(e), e.__traceback__.tb_next.tb_next.tb_frame.f_locals['args'])
@functools.lru_cache(maxsize=None)
def deep(n, *args):
    return n if n == 0 else functools.reduce(deep, [n - 1], *map(int, args)) if args else max(map(deep, [n - 1])) + 1
print(deep(100))

# generators that stop inside a call and go on in another
def gen(n):
    got = yield n
    while True:
        got = yield max(map(int, [got, n]))
gs = list(map(gen, range(5)))
print([next(g) for g in gs], list(map(operator.methodcaller('send', 3), gs)), [g.send(i * 2) for i, g in enumerate(gs)])

# more arguments than a small stack has room for
print(list(map(lambda *a: max(*a), *[[i, -i] for i in range(40)])), list(map(max, *[[i, -i] for i in range(40)])))
class D(dict):
    __setitem__ = dict.__setitem__
    __contains__ = dict.__contains__
d = D()
for i in range(50):
    d[i] = str(i)
print(len(d), 7 in d, 70 in d)
`)
}

// TestAuditEventsSameAsCPython checks that the events that are only made when
// there is a hook reach a hook of the program with their arguments.
func TestAuditEventsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def f():
    return id(x), sys._getframe(), sys._getframe().f_code, sys._getframemodulename(0)
x = object()
f()
events = []
on = True
def hook(event, args):
    if on and event in ('builtins.id', 'object.__getattr__', 'sys._getframe', 'sys._getframemodulename'):
        events.append((event, len(args), [type(a).__name__ for a in args], args[-1] if type(args[-1]) in (str, int) and event != 'builtins.id' else None))
sys.addaudithook(hook)
r = f()
on = False
print(events, r[0] == id(x), r[2] is f.__code__)

stop = None
def refuse(event, args):
    if event == stop:
        raise RuntimeError(event, len(args))
sys.addaudithook(refuse)
for stop, call in (('builtins.id', lambda: id(1.5)), ('sys._getframe', sys._getframe), ('sys._getframemodulename', sys._getframemodulename),
                   ('object.__getattr__', lambda fr=sys._getframe(): fr.f_code)):
    try:
        call()
        print('no error')
    except RuntimeError as e:
        print(e)
stop = None
`)
}

// TestTemporariesSameAsCPython checks the functions that take their arguments
// or make their results without a temporary object.
func TestTemporariesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import array, binascii, json, struct, zlib

for s in ('0', '-0', '-0.0', '12', '-7', '1.5', '1e5', '1E-3', '-2.5e+10', '1e999', '-1e999', '1e-999', '123456789012345678901234567890',
          '0.1', '-1.0', '-1', '1.', '1e', '1e+', '01', '-', '-a', '9' * 30 + '.5', '2.2250738585072011e-308'):
    for text in (s, '[' + s + ', "\u3042"]', '["\U0001F600", ' + s + ']', '["\xe9", ' + s + ']'):
        try:
            print(json.loads(text))
        except ValueError as e:
            print(type(e).__name__, e)
try:
    json.loads('1' * 5000)
except ValueError as e:
    print(e)
print(json.loads('[1, 2.5]', parse_int=str, parse_float=lambda s: s + 'f'))
for args in ((), (1,), (None,) * 9, ({}, None, None, None, ':', ',', 1, 0, 1), ({}, None, None, None, 1, ',', False, False, True)):
    try:
        print(type(json.encoder.c_make_encoder(*args)).__name__)
    except TypeError as e:
        print(e)

class B:
    def __buffer__(self, flags):
        print('get', flags)
        return memoryview(b'YWJj')
    def __release_buffer__(self, view):
        print('release', bytes(view))
class C:
    def __buffer__(self, flags):
        raise ValueError(flags)
ba = bytearray(b'YWJj')
views = (b'YWJj', ba, memoryview(b'YWJj'), memoryview(ba), memoryview(b'Y-W-J-j-')[::2], array.array('b', b'YWJj'), B(), C(), 5, None, 'YWJj')
for f in (binascii.a2b_base64, binascii.b2a_base64, binascii.hexlify, zlib.crc32, lambda b: struct.unpack('4s', b), lambda b: b'YWJj'.startswith(bytes(b)), float):
    for v in views:
        try:
            print(f(v))
        except Exception as e:
            print(type(e).__name__, str(e).partition(' at 0x')[0])
ba.append(1)
del views
ba.extend(b'after the views are released')
print(ba)

a = array.array('B', [0] * 4)
class I:
    def __index__(self): return 7
for v in (0, 255, 256, -1, True, 1.5, 'a', I(), 1 << 70):
    try:
        a[1] = v
        print(a)
    except Exception as e:
        print(type(e).__name__, e)
for e in (AttributeError('x'), AttributeError('x', name='n'), AttributeError('x', name='n', obj=3), AttributeError()):
    print(repr(e), e.name, e.obj)
e = AttributeError('x', name='n', obj=3)
e.__init__('y')
print(repr(e), e.name, e.obj)
try:
    AttributeError('x', bad=1)
except TypeError as e:
    print(e)
`)
}

// TestTemporariesAreNotAllocated checks that Go keeps on the stack what is
// passed to the functions of slots.
func TestTemporariesAreNotAllocated(t *testing.T) {
	ts := newTestThreadState(t)
	b := PyBytes_FromStringAndSize("abcd")
	if n := testing.AllocsPerRun(100, func() {
		var view Py_buffer
		if getSimpleBuffer(ts, b, &view) != 0 || view.Len != 4 {
			t.Fatal("getSimpleBuffer")
		}
		releaseSimpleBuffer(ts, &view)
	}); n != 0 {
		t.Errorf("a view of a bytes object: %v allocations", n)
	}
	frame := _PyThreadState_PushFrame(ts, 1)
	defer _PyThreadState_PopFrame(ts, frame)
	top := ts.datastack.top
	list := valueOf(PyList_New(0))
	clearList := mustOK(t, ts, PyObject_GetAttrString(ts, list, "clear"))
	count := mustOK(t, ts, PyObject_GetAttrString(ts, list, "count"))
	if n := testing.AllocsPerRun(100, func() {
		args := [3]Value{b, b, b}
		if vectorcallStack(ts, clearList, args[:0], nil).IsNULL() || vectorcallStack(ts, count, args[:1], nil).IsNULL() {
			t.Fatal("vectorcallStack")
		}
	}); n != 0 {
		t.Errorf("calls with arguments on the stack: %v allocations", n)
	}
	if ts.datastack.top != top {
		t.Errorf("the data stack has %d values, not %d", ts.datastack.top, top)
	}
}
