package vm

import (
	"runtime"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

// TestObjectSizes checks that the objects that programs have many of stay in
// their size class of Go's allocator: one more field can make each of them 16 to 64
// bytes larger.
func TestObjectSizes(t *testing.T) {
	for _, x := range []struct {
		name       string
		size, most uintptr
	}{
		{"PyFunctionObject", unsafe.Sizeof(PyFunctionObject{}), 112},
		{"functionRare", unsafe.Sizeof(functionRare{}), 32},
		{"StrObject", unsafe.Sizeof(StrObject{}), 48},
		{"str of 9 to 24 bytes", unsafe.Sizeof(strWith[[2]uint64]{}), 64},
		{"FutureObj", unsafe.Sizeof(FutureObj{}), 144},
		{"TaskObj", unsafe.Sizeof(TaskObj{}), 192},
		{"ElementObject", unsafe.Sizeof(ElementObject{}), 64},
		{"_PyInterpreterFrame", unsafe.Sizeof(_PyInterpreterFrame{}), 112},
		{"genFrame", unsafe.Sizeof(genFrame{}), 128},
		{"PyFrameObject", unsafe.Sizeof(PyFrameObject{}), 176},
		{"frameExtras", unsafe.Sizeof(frameExtras{}), 40},
		{"TupleObject", unsafe.Sizeof(TupleObject{}), 40},
		{"PyContext", unsafe.Sizeof(PyContext{}), 32},
		{"PyDictKeysObject", unsafe.Sizeof(PyDictKeysObject{}), 32},
		{"PyGenObject", unsafe.Sizeof(PyGenObject{}), 64},
		{"TypeObject", unsafe.Sizeof(TypeObject{}) - unsafe.Sizeof(typeTestcapi{}), 448},
		{"TypeSlots", unsafe.Sizeof(TypeSlots{}), 448},
	} {
		if x.size > x.most {
			t.Errorf("%s has %d bytes, more than the %d of its size class", x.name, x.size, x.most)
		}
	}
	// What an ordinary call reads of a function is in the first 64 bytes.
	if at := unsafe.Offsetof(PyFunctionObject{}.funcRare); at > 56 {
		t.Errorf("funcRare is at %d", at)
	}
	// What an attribute look-up and an operator read of a type is there too, and what
	// a call reads is in the first 128 bytes.
	if at := max(unsafe.Offsetof(TypeObject{}.TypeSlots), unsafe.Offsetof(TypeObject{}.methods)); at > 56 {
		t.Errorf("the suites or the methods of a type are at %d", at)
	}
	if at := unsafe.Offsetof(TypeObject{}.TpVectorcall); at > 120 {
		t.Errorf("TpVectorcall is at %d", at)
	}
}

// TestValueRef checks that a valueRef gives back the value, also an int and a
// float, which a Value holds itself.
func TestValueRef(t *testing.T) {
	if r := (valueRef{}); !r.isNULL() || !r.value().IsNULL() {
		t.Error("the zero valueRef is not NULL")
	}
	for _, v := range []Value{NULL, Py_None, MakeInt(0), MakeInt(-1), MakeInt(1 << 62), MakeFloat(0), MakeFloat(-1.5), PyUnicode_FromString("x")} {
		if r := valueRefOf(v); !Is(r.value(), v) || r.isNULL() != v.IsNULL() {
			t.Errorf("%v comes back as %v", v, r.value())
		}
	}
}

// TestFunctionFields compares the attributes of functions with CPython, also with
// values that are not objects of their own (ints and floats) and after a
// deletion.
func TestFunctionFields(t *testing.T) {
	checkSameAsCPython(t, `
import gc
def plain(): "the doc"
def ann(a: int, b: 'x' = 1) -> float: pass
def params[T](a: T) -> T: return a
def kw(*, k=1): return k
def show(f):
    print(f.__name__, f.__qualname__, repr(f.__doc__), repr(f.__module__), f.__annotations__, f.__annotate__ is None,
          f.__type_params__, f.__defaults__, f.__kwdefaults__, f.__dict__)
for f in plain, ann, params, kw, lambda: 0: show(f)
for value in 5, 1.5, -0.0, None, 'text', (1,), 1 << 80:
    for name in '__doc__', '__module__':
        setattr(plain, name, value)
        print(name, type(getattr(plain, name)).__name__, getattr(plain, name), getattr(plain, name) is getattr(plain, name))
        print(sorted(type(x).__name__ for x in gc.get_referents(plain) if not isinstance(x, dict)))
del plain.__doc__
print(plain.__doc__)
del plain.__module__
print(plain.__module__)
class S(str): pass
plain.__name__ = S('name'); plain.__qualname__ = S('qual')
print(type(plain.__name__).__name__, plain.__name__, type(plain.__qualname__).__name__, plain.__qualname__)
def attempt(f, name, value):
    try: setattr(f, name, value)
    except TypeError as e: print(name, e)
    else: print(name, getattr(f, name))
for name in '__name__', '__qualname__', '__annotations__', '__annotate__', '__type_params__':
    for value in 1, 1.5, None, (), {}:
        attempt(plain, name, value)
        attempt(ann, name, value)
def annotate(format): return {'n': format}
plain.__annotate__ = annotate
print(plain.__annotations__, plain.__annotate__ is annotate, annotate in gc.get_referents(plain))
plain.__annotations__ = {'z': 1}
print(plain.__annotations__, plain.__annotate__)
del plain.__annotations__
print(plain.__annotations__)
plain.__type_params__ = (1, 2)
print(plain.__type_params__)
def gen(): yield 1
gen.__name__ = S('g'); gen.__qualname__ = S('q')
g = gen()
print(g.__name__, g.__qualname__, type(g.__name__).__name__)
`)
}

// TestShortStrs checks that a short str is one object of the size that its
// characters need, with room for all of them, whatever makes it.
func TestShortStrs(t *testing.T) {
	ts := newTestThreadState(t)
	text := strings.Repeat("abcdefgh", 8)
	whole := newStrPiece(text, true)
	makers := map[string]func(n int) *StrObject{
		"newStrPiece": func(n int) *StrObject { return newStrPiece(text[:n], true) },
		"asciiPiece":  func(n int) *StrObject { return asciiPiece(whole, 0, n) },
		"newStrAlloc": func(n int) *StrObject {
			s := newStrAlloc(n, PyUnicode_1BYTE_KIND, true)
			copy(PyUnicode_DATA(s), text)
			return s
		},
		"PyUnicode_New": func(n int) *StrObject {
			s := PyUnicode_New(ts, n, 127)
			copy(PyUnicode_DATA(s), text)
			return s
		},
	}
	const count = 1000
	kept := make([]*StrObject, count)
	for name, f := range makers {
		for n := 2; n <= strInlineSize; n++ {
			want := uint64(48)
			if n > 8 {
				want = 64
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for i := range kept {
				kept[i] = f(n)
			}
			runtime.ReadMemStats(&after)
			// Another goroutine of the runtime can allocate a little.
			if got := (after.TotalAlloc - before.TotalAlloc) / count; got < want || got > want+8 {
				t.Errorf("%s of %d characters: %d bytes, want %d", name, n, got, want)
			}
			for _, s := range kept {
				if s.data != text[:n] || !s.dataInside() || !s.ascii {
					t.Fatalf("%s of %d characters: %q", name, n, s.data)
				}
			}
		}
	}
}

// TestShortStrOperations compares strs around the lengths at which the objects
// grow (8 and 24 bytes) with CPython, for characters of 1, 2 and 4 bytes.
func TestShortStrOperations(t *testing.T) {
	checkSameAsCPython(t, `
import json, marshal, pickle, sys
class S(str): pass
for c in 'aZ', '\xe9A', '\u0416b', '\U0001f600x':
    for n in 1, 2, 3, 4, 5, 6, 7, 8, 9, 11, 12, 13, 15, 16, 17, 23, 24, 25, 26, 31, 33:
        s = (c * n)[:n]
        size = sys.getsizeof(s)
        parts = [s + 'x', 'x' + s, s[1:], s[:-1], s.upper(), s.lower(), s.swapcase(), s.title(), s.center(n + 3, '*'), s.replace(c[0], 'yy'), '%s|' % s, f'{s}|{n}',
                 ''.join([s, s]), '-'.join(s), s.zfill(n + 2), str(S(s)), S(s)[1:], s.encode().decode(), pickle.loads(pickle.dumps(s)), marshal.loads(marshal.dumps(s)),
                 json.loads(json.dumps(s)), json.loads(json.dumps(s, ensure_ascii=False)), s.split(c[1])[0], s.strip(c[0]), s * 2, ascii(s), repr(s)]
        t = ''
        for x in s:
            t += x
        parts.append(t)
        print(n, [ascii(p) for p in parts], [hash(p) == hash(p[:1] + p[1:]) for p in parts], size, t == s)
`)
}

// TestFutureFields compares futures and tasks with CPython whose fields hold ints
// and floats, which are not objects of their own, and what refers to them.
func TestFutureFields(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, contextvars, gc
loop = asyncio.new_event_loop()
errors = []
loop.set_exception_handler(lambda loop, context: errors.append(type(context.get('exception')).__name__))
for value in 5, 1.5, -0.0, True, None, 'text', (1, 2), 1 << 80:
    f = loop.create_future()
    f.set_result(value)
    print(f.result(), type(f.result()).__name__, f.result() is f.result(), type(f._result).__name__,
          sorted(type(x).__name__ for x in gc.get_referents(f) if not isinstance(x, (type, type(loop)))))
for value in 5, 1.5, None, 'text':
    f = loop.create_future()
    f._cancel_message = value
    print(repr(f._cancel_message), f.cancel(value), repr(f._cancel_message))
    try: f.result()
    except asyncio.CancelledError as e: print(e.args)
for callback in 5, 1.5:
    f = loop.create_future()
    f.add_done_callback(callback)
    f.add_done_callback(callback)
    print([type(c[0]).__name__ for c in f._callbacks], f.remove_done_callback(callback), f._callbacks)
async def child(v): return v
async def waits(f): return await f
async def main():
    f = loop.create_future()
    t = loop.create_task(waits(f), name=7)
    print(t.get_name(), t.cancelling())
    await asyncio.sleep(0)
    print(t._fut_waiter is f, t._coro is t.get_coro(), f in gc.get_referents(t), type(t.get_context()).__name__)
    t.set_name(1.5)
    print(t.get_name())
    for i in range(3): t.cancel(i)
    print(t.cancelling(), t.uncancel(), t.cancelling())
    try: await t
    except asyncio.CancelledError as e: print(e.args, t.cancelled())
    print(await asyncio.gather(*[loop.create_task(child(v)) for v in (1, 2.5, None, 'x')]))
    e = loop.create_future()
    e.set_exception(ValueError(3))
    try: await e
    except ValueError as x: print(x, e.exception() is x)
loop.run_until_complete(main())
loop.close()
print(errors)
`)
}

// TestElementFields compares elements with CPython whose tag, text and tail are
// ints and floats, which are not objects of their own, and texts of several pieces.
func TestElementFields(t *testing.T) {
	checkSameAsCPython(t, `
import copy, gc, pickle, xml.etree.ElementTree as ET
def show(e): print(repr(e.tag), repr(e.text), repr(e.tail), type(e.tag).__name__, type(e.text).__name__, type(e.tail).__name__)
for value in 5, 1.5, -0.0, None, 'text', [1], ['a', 'b'], 1 << 80:
    e = ET.Element('a')
    e.tag = value; e.text = value; e.tail = value
    show(e); show(copy.copy(e)); show(copy.deepcopy(e)); show(pickle.loads(pickle.dumps(e)))
    print(e.text is e.text, sorted(type(x).__name__ for x in gc.get_referents(e) if type(x) is not type))
    p = ET.Element('p'); p.append(e)
    print(p.find('text') is e, [x is e for x in p.iter(value)])
for name in 'tag', 'text', 'tail':
    try: delattr(e, name)
    except AttributeError as x: print(x)
root = ET.fromstring('<r>one&amp;two\n three<b>x\ny</b>tail\n <!-- c -->more<b/>\n</r>')
for e in root.iter(): show(e)
for f in copy.copy, copy.deepcopy, lambda e: pickle.loads(pickle.dumps(e)):
    r = f(ET.fromstring('<r>one&amp;two\n three<b>x\ny</b>tail\n </r>'))
    for e in r.iter(): show(e)
    print(ET.tostring(r))
e = ET.Element('a'); e.__setstate__({'tag': 'z', '_children': [], 'attrib': {}, 'text': ['p', 'q'], 'tail': 3})
show(e)
e.clear(); show(e)
`)
}

// TestFrameFields compares with CPython the parts of a frame object that few
// frames have: a trace function of any type, variables that only f_locals has, and
// what refers to them.
func TestFrameFields(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys
def names(x): return sorted(type(y).__name__ for y in x)
def f(n):
    a, b = n, [n]
    frame = sys._getframe()
    for trace in 5, 1.5, None, len, 'text':
        frame.f_trace = trace
        print(repr(frame.f_trace), frame.f_trace is trace)
    del frame.f_trace
    print(frame.f_trace)
    view = frame.f_locals
    print(sorted(view), len(view), 'x' in view)
    view['x'] = 1; view['a'] = 'new'; view[2] = 'two'
    print(a, sorted(map(str, view)), len(view), view['x'], view[2], view.get('y'), sorted(map(str, frame.f_locals)))
    print(view.pop('x'), 'x' in view, view.pop('x', 'gone'), view.setdefault('z', 3), dict(view)['z'])
    for name in 'a', 'nothing':
        try: view.pop(name)
        except (ValueError, KeyError) as e: print(type(e).__name__, e)
    print(sorted(map(str, locals())), sorted(map(str, dict(view))), len(view))
    return frame
frame = f(1)
print(sorted(map(str, frame.f_locals)), frame.f_locals['z'], frame.f_locals['a'], frame.f_lineno)
frame.f_trace = 7
print(frame.f_trace, 7 in gc.get_referents(frame), any(isinstance(x, dict) and x.get('z') == 3 for x in gc.get_referents(frame)))
frame.clear()
print(sorted(map(str, frame.f_locals)), frame.f_trace)
def gen(n):
    x = n
    try: yield sys._getframe()
    except KeyError as e: x = e
    yield x, sys.exception()
    raise ValueError(x)
for n in range(3):
    g = gen(n); fr = next(g)
    fr.f_locals['extra'] = n
    print(sorted(fr.f_locals), fr.f_locals['extra'], fr.f_generator is g)
    try: raise OSError(n)
    except OSError: print(g.throw(KeyError(n)), repr(sys.exception()))
    try: next(g)
    except ValueError as e:
        tb = e.__traceback__.tb_next
        print(repr(e), repr(e.__context__), sorted(tb.tb_frame.f_locals), tb.tb_frame is fr, fr.f_generator)
def many(k):
    # functions of 0 to 12 variables, whose frames an exception keeps
    names = [f'v{i}' for i in range(k)]
    body = ''.join(f'    {v} = [{i}]\n' for i, v in enumerate(names))
    ns = {}
    exec('def h():\n' + body + '    1 / 0\n', ns)
    try: ns['h']()
    except ZeroDivisionError as e: return e.__traceback__.tb_next.tb_frame.f_locals
for k in range(13): print(k, dict(many(k)))
def level(n):
    try: raise KeyError(n)
    except KeyError:
        if n: level(n - 1)
        print(n, repr(sys.exception()), repr(sys.exception().__context__))
level(3)
print(sys.exception())
`)
}

// TestFrameSizes checks the frame object with room for its variables: each size of
// the room fills one of Go's size classes.
func TestFrameSizes(t *testing.T) {
	for _, c := range []struct {
		name string
		size uintptr
	}{
		{"0", unsafe.Sizeof(PyFrameObject{})},
		{"1", unsafe.Sizeof(frameObjectRoom[[1]Value]{})},
		{"3", unsafe.Sizeof(frameObjectRoom[[3]Value]{})},
		{"5", unsafe.Sizeof(frameObjectRoom[[5]Value]{})},
		{"9", unsafe.Sizeof(frameObjectRoom[[9]Value]{})},
	} {
		if class := cap(append([]byte(nil), make([]byte, c.size)...)); class != int(c.size) {
			t.Errorf("a frame object with room for %s variables: %d bytes in a class of %d", c.name, c.size, class)
		}
	}
	for n := range 12 {
		f := _PyFrame_New_NoTrack(&PyCodeObject{coNlocalsplus: n})
		if len(f.data.localsplus) != n || cap(f.data.localsplus) != n {
			t.Errorf("%d variables: %d of %d", n, len(f.data.localsplus), cap(f.data.localsplus))
		}
	}
}

// TestTupleSizes: a tuple of up to 16 items is one object with them, whatever makes
// it, and takes the size class that holds both.
func TestTupleSizes(t *testing.T) {
	ts := newTestThreadState(t)
	const count = 1000
	kept := make([]*TupleObject, count)
	for n := 1; n <= 18; n++ {
		items := make([]Value, n)
		for i := range items {
			items[i] = MakeInt(int64(i))
		}
		data := PyBytes_AS_STRING(PyMarshal_WriteObjectToString(ts, _PyTuple_FromArray(items).value(), 4))
		for name, f := range map[string]func() *TupleObject{
			"PyTuple_New": func() *TupleObject {
				p := PyTuple_New(n)
				copy(p.ObItem, items)
				return p
			},
			"_PyTuple_FromArray": func() *TupleObject { return _PyTuple_FromArray(items) },
			"marshal":            func() *TupleObject { return asTuple(PyMarshal_ReadObjectFromString(ts, data)) },
		} {
			for i := range kept {
				kept[i] = f()
			}
			for _, p := range kept {
				if len(p.ObItem) != n || cap(p.ObItem) != n || p.obHash != -1 || !slices.EqualFunc(p.ObItem, items, Is) {
					t.Fatalf("%s of %d items: %d of %d", name, n, len(p.ObItem), cap(p.ObItem))
				}
				inside := uintptr(unsafe.Pointer(&p.ObItem[0]))-uintptr(unsafe.Pointer(p)) == unsafe.Sizeof(TupleObject{})
				if inside != (n <= 16) {
					t.Fatalf("%s of %d items: in the object: %v", name, n, inside)
				}
			}
		}
	}
}

// TestTuples compares tuples around the lengths at which they are made
// differently with CPython: displays, slices, marshal data that is cut off or refers
// to the tuple itself, and subclasses, also with a __del__.
func TestTuples(t *testing.T) {
	checkSameAsCPython(t, `
import collections, copy, gc, marshal, pickle, sys
class T(tuple): pass
class S(tuple): __slots__ = ()
class D(tuple):
    def __del__(self): out.append(len(self))
class W(tuple):
    def __new__(cls, *a): return super().__new__(cls, a)
out = []
for n in 0, 1, 2, 3, 4, 15, 16, 17, 18, 40:
    t = tuple(range(n))
    N = collections.namedtuple('N', [f'f{i}' for i in range(n)])
    parts = [t + t, t * 2, t[1:], t[:-1], t[::2], (*t, 'x'), tuple(list(t)), tuple(iter(t)), marshal.loads(marshal.dumps(t)), pickle.loads(pickle.dumps(t)),
             copy.deepcopy((t, [])), T(t), S(t), W(*t), N(*t), T(t)[1:], eval(repr(t)), tuple(x for x in t)]
    print(n, parts, [type(p).__name__ for p in parts], [hash(tuple(p)) == hash(p) for p in parts if p and type(p[-1]) is not list], sys.getsizeof(t), sys.getsizeof(T(t)), sys.getsizeof(S(t)))
    print(t < t + (1,), t == tuple(range(n)), n in t, t.count(0), {t: 1}[tuple(range(n))])
    d = D(t); del d
    for i in range(3): gc.collect()
    print(out)
    data = marshal.dumps(tuple(map(str, t)))
    for cut in range(1, len(data), 5):
        try: marshal.loads(data[:cut]); print('loaded', cut)
        except (EOFError, ValueError, TypeError) as e: print(type(e).__name__, end=' ')
    print()
for data in b'\xa9\x01r\x00\x00\x00\x00', b'\xa8\x02\x00\x00\x00Nr\x00\x00\x00\x00', b')\xff', b'(\x03\x00\x00\x00NN', b'(\xff\xff\xff\xffN':
    try:
        t = marshal.loads(data)
        print(len(t), t[-1] is t)
    except (EOFError, ValueError, TypeError) as e: print(type(e).__name__, e)
def f(*a, **k): return a, k
for n in range(18): print(f(*range(n), k=n))
print(('%s ' * 3) % (1, 2, 3), divmod(7, 2), (1, 2) + (3,), max((3, 1), (2, 9)))
`)
}

// TestMarshalHugeTuple: marshal data that says that a tuple has 1<<31 - 1 items, and
// ends after one, makes no room for them. CPython is not asked: it takes 16 GB.
func TestMarshalHugeTuple(t *testing.T) {
	ts := newTestThreadState(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	v := PyMarshal_ReadObjectFromString(ts, "(\xff\xff\xff\x7fN")
	runtime.ReadMemStats(&after)
	if exc := PyErr_GetRaisedException(ts); !v.IsNULL() || exc.IsNULL() || Py_TYPE(exc) != PyExc_EOFError {
		t.Error("the data did not raise EOFError")
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 1<<20 {
		t.Errorf("%d bytes for a tuple of one item", got)
	}
}

// TestContextEntered compares with CPython which contexts are entered, and what
// refers to them: the outermost one has no context before it.
func TestContextEntered(t *testing.T) {
	checkSameAsCPython(t, `
import contextvars, gc, threading
v = contextvars.ContextVar('v', default=0)
def refs(c): return [x is c for x in gc.get_referents(c) if isinstance(x, contextvars.Context)]
def enter(c, f):
    try: return c.run(f)
    except RuntimeError as e: return type(e).__name__, str(e).split(':')[0]
def work(out):
    a, b = contextvars.Context(), contextvars.Context()
    def inner():
        v.set(2)
        return enter(a, int), enter(b, int), refs(a), refs(b), v.get()
    def outer():
        v.set(1)
        r = enter(b, inner)
        return r, v.get(), enter(a, int), enter(b, int), refs(a), refs(b)
    out.append((enter(a, outer), v.get(), enter(a, int), a[v], b[v], refs(a), refs(b)))
    def fails(): v.set(3); raise KeyError(1)
    try: a.run(fails)
    except KeyError as e: out.append((e.args, a[v], v.get(), enter(a, int), refs(a)))
    c = contextvars.copy_context()
    out.append((c.run(lambda: contextvars.copy_context() == c), len(c), refs(c)))
    # The thread's own context: that of the main thread is the current one without having
    # been entered.
    v.set(4)
    own, = c.run(lambda: [x for x in gc.get_referents(c) if isinstance(x, contextvars.Context)])
    def again(): v.set(5); return enter(own, int), refs(own)
    out.append((enter(own, again), v.get(), own[v], refs(own), enter(own, v.get), enter(c, lambda: enter(own, v.get)), v.get()))
    try: own.run(fails)
    except (KeyError, RuntimeError) as e: out.append((type(e).__name__, v.get(), own[v], refs(own)))
out = []
t = threading.Thread(target=work, args=(out,)); t.start(); t.join()
work(out)
for x in out: print(x)
`)
}

// TestDictIndexWidths compares with CPython dicts whose tables have indices of one,
// two and four bytes, on both sides of each border: what they hold after they grew,
// after keys were deleted and put back, and in a copy.
func TestDictIndexWidths(t *testing.T) {
	checkSameAsCPython(t, `
class Same:
    def __init__(self, n): self.n = n
    def __hash__(self): return self.n % 7
    def __eq__(self, other): return isinstance(other, Same) and self.n == other.n
def get(d, k):
    try: return d[k]
    except KeyError: return None
def check(kind, n):
    make = {'str': lambda i: 'k%d' % i, 'int': lambda i: i * 3, 'big': lambda i: (i << 64) + 1,
            'tuple': lambda i: (i, str(i)), 'same': Same}[kind]
    d = {}
    for i in range(n): d[make(i)] = i
    sums = [len(d), sum(d.values()), sum(get(d, make(i)) == i for i in range(n))]
    sums.append(sum(make(i) in d for i in range(n, n + 50)))
    for i in range(0, n, 3): del d[make(i)]
    c = d.copy()
    for i in range(0, n, 6): d[make(i)] = -i
    sums += [len(d), sum(d.values()), len(c), sum(c.values()), sum(make(i) in c for i in range(n))]
    sums += [d == c, list(d.values())[:4], list(d.values())[-4:], d.popitem()[1], len(d | c)]
    print(kind, n, sums)
for kind in ('str', 'int', 'big', 'tuple'):
    for n in (0, 1, 5, 6, 10, 11, 21, 22, 42, 43, 85, 86, 170, 171, 1000, 21845, 21846, 43690, 43691, 90000):
        check(kind, n)
for n in (5, 6, 85, 86, 200): check('same', n)
`)
}
