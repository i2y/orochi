package vm

import "testing"

// Differential tests of frame objects and the locals of frames
// (frameobject.go, frame.go): each script runs with orochi and with
// CPython 3.14 (checkSameAsCPython), which must print the same.
//
// f_lasti is left out: it counts orochi's instructions, which are not
// CPython's. So is the line of a generator's frame before it starts
// (CPython's frame is then at the prologue on the line of the def,
// orochi's at the first instruction of the body).

// runFrameScripts runs each script of cases as a subtest.
func runFrameScripts(t *testing.T, cases []struct{ name, src string }) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkSameAsCPython(t, c.src)
		})
	}
}

func TestFrameLocals(t *testing.T) {
	runFrameScripts(t, []struct{ name, src string }{
		{"function", `
def f(a, b=2, *args, c, **kw):
    d = a + b
    e = None
    del e
    return locals()
r = f(1, c=3, z=4)
print(list(r))
print(r)
`},
		{"snapshot", `
def f():
    x = 1
    l1 = locals()
    x = 2
    l2 = locals()
    l1['x'] = 10
    l1['new'] = 1
    return l1 is l2, l1, l2, x
print(f())
`},
		{"unbound", `
def f(a):
    if a:
        b = 1
    return sorted(locals())
print(f(0), f(1))
`},
		{"cells", `
def f(a):
    b = 2
    c = 3
    def g():
        return a + b
    return sorted(locals()), g()
print(f(1))
`},
		{"free_variables", `
def outer():
    x = 1
    y = 2
    def inner():
        z = x
        return sorted(locals().items())
    return inner()
print(outer())
`},
		{"empty_cell", `
def outer():
    def inner():
        return locals()
    r = inner()
    x = 1
    return r, x
print(outer())
`},
		{"method", `
class C:
    def m(self, a):
        b = a + 1
        return sorted(locals())
    def s(self):
        super()
        return sorted(locals())
print(C().m(1), C().s())
`},
		{"lambda", `
f = lambda a, b: sorted(locals().items())
print(f(1, 2))
`},
		{"class_body", `
class K:
    a = 1
    def m(self):
        pass
    print(list(locals()))
    print(locals() is locals())
`},
		{"module", `
import sys
x = 1
print(locals() is globals(), locals() is locals())
print(sys._getframe().f_locals is globals())
`},
		{"inlined_comprehension", `
def f():
    a = 1
    r = [sorted(locals()) for x in range(2)]
    return r, sorted(locals())
print(f())
print([sorted(locals()) for y in range(1)])
print({k: sorted(locals()) for k in 'a'})
class C:
    b = 2
    print([sorted(locals()) for z in range(1)])
`},
		{"inlined_comprehension_shadowing", `
def f():
    x = 'outer'
    r = [sorted(locals().items()) for x in range(1)]
    return r, x
print(f())
x = 'm'
print([w for v in range(1) for w in [locals().get('x', 'unbound')] for x in [1]])
def g():
    z = 'outer'
    return [w for v in range(1) for w in [locals().get('z', 'unbound')] for z in [1]]
print(g())
`},
		{"generator_expression", `
r = list(sorted(locals()) for x in range(1))
print(r)
`},
		{"generator", `
def gen(a):
    b = a + 1
    yield sorted(locals().items())
    c = 3
    yield sorted(locals().items())
print(list(gen(1)))
`},
		{"vars", `
def f(a):
    b = 2
    v = vars()
    return v, v is vars()
print(f(1))
print(vars() is globals())
class C:
    x = 1
    print(sorted(vars()))
`},
		{"dir", `
def f(a, b=2):
    c = 3
    def g():
        return c
    return dir()
print(f(1))
def outer():
    x = 1
    def inner():
        y = x
        return dir()
    return inner()
print(outer())
`},
		{"exec_with_proxy", `
import sys
def f():
    x = 1
    exec('x = 2; y = 3', globals(), sys._getframe().f_locals)
    return x, eval('x + y', globals(), sys._getframe().f_locals)
print(f())
`},
	})
}

func TestFrameLocalsProxy(t *testing.T) {
	runFrameScripts(t, []struct{ name, src string }{
		{"type", `
import sys
def f():
    x = 1
    return sys._getframe().f_locals
p = f()
print(type(p).__name__, type(p).__module__)
print(type(f.__code__))
print(isinstance(sys._getframe().f_locals, dict))
`},
		{"write_fast_local", `
import sys
def f():
    x = 1
    fl = sys._getframe().f_locals
    fl['x'] = 2
    y_before = fl.get('y', 'unbound')
    fl['y'] = 5
    z = y
    y = 6
    return x, y_before, z, y
print(f())
`},
		{"write_cell", `
import sys
def f():
    x = 1
    def g():
        return x
    fl = sys._getframe().f_locals
    fl['x'] = 42
    return x, g(), fl['x']
print(f())
`},
		{"write_free_variable", `
import sys
def outer():
    x = 1
    def inner():
        fl = sys._getframe().f_locals
        fl['x'] = 99
        return x
    r = inner()
    return r, x
print(outer())
`},
		{"write_caller", `
import sys
def setter():
    sys._getframe(1).f_locals['x'] = 'set'
def f():
    x = 1
    setter()
    return x
print(f())
`},
		{"extra_locals", `
import sys
def f():
    x = 1
    fl = sys._getframe().f_locals
    fl['extra'] = 2
    fl[3] = 'three'
    print(fl, len(fl), 'extra' in fl, 3 in fl, fl['extra'], fl[3])
    print(sorted(locals(), key=str))
    del fl['extra']
    print(fl, 'extra' in fl)
    try:
        del fl['extra']
    except KeyError as e:
        print('KeyError', e)
    try:
        del fl['nothing']
    except KeyError as e:
        print('KeyError', e)
f()
`},
		{"delete_fast_local", `
import sys
def f():
    x = 1
    fl = sys._getframe().f_locals
    try:
        del fl['x']
    except ValueError as e:
        print('ValueError', e)
    try:
        fl.pop('x')
    except ValueError as e:
        print('ValueError', e)
    try:
        del fl['y']
    except ValueError as e:
        print('ValueError', e)
    print(x)
    y = 2
f()
`},
		{"getitem_errors", `
import sys
def f():
    x = 1
    fl = sys._getframe().f_locals
    for key in ['nothing', 'later', 1, None]:
        try:
            fl[key]
        except KeyError as e:
            print('KeyError', e)
    try:
        fl[[]]
    except TypeError as e:
        print('TypeError', e)
    try:
        fl[[]] = 1
    except TypeError as e:
        print('TypeError', e)
    try:
        [] in fl
    except TypeError as e:
        print('TypeError', e)
    later = 2
f()
`},
		{"keys_order_and_repr", `
import sys
def show(fl):
    print(fl.keys())
    print(type(fl.keys()).__name__)
    print(list(fl), list(reversed(fl)), fl.__reversed__())
    print(fl.values())
    print(fl.items())
    print(len(fl))
    print(repr(fl))
    print(str(fl))
def f(b, a, *rest, z, **kw):
    m = 1
    c = 2
    def g():
        return c
    del g
    show(sys._getframe().f_locals)
    del m
    show(sys._getframe().f_locals)
f(1, 2, 3, z=4, w=5)
def empty():
    show(sys._getframe().f_locals)
empty()
`},
		{"repr_recursive", `
import sys
def f():
    x = 1
    fl = sys._getframe().f_locals
    fl['me'] = fl
    print(repr(fl))
f()
`},
		{"contains_get_setdefault", `
import sys
def f(a):
    b = None
    fl = sys._getframe().f_locals
    print('a' in fl, 'b' in fl, 'c' in fl, fl.__contains__('a'), fl.__contains__('c'))
    print(fl.get('a'), fl.get('c'), fl.get('c', 'default'), fl.__getitem__('a'))
    print(fl.setdefault('a', 9), fl.setdefault('c'), fl.setdefault('d', 4), c)
    print(fl)
    for name, args in [('get', ()), ('get', (1, 2, 3)), ('setdefault', ()), ('setdefault', (1, 2, 3)), ('pop', ()), ('pop', (1, 2, 3))]:
        try:
            getattr(fl, name)(*args)
        except TypeError as e:
            print('TypeError', e)
    c = 3
f(1)
`},
		{"pop", `
import sys
def f():
    x = 1
    fl = sys._getframe().f_locals
    print(fl.pop('nothing', 'default'))
    try:
        fl.pop('nothing')
    except KeyError as e:
        print('KeyError', e)
    fl['extra'] = 2
    print(fl.pop('extra'), fl.pop('extra', 'gone'), fl)
    try:
        fl.pop('extra')
    except KeyError as e:
        print('KeyError', e)
f()
`},
		{"update_and_or", `
import sys
def check(fl):
    fl.update({'x': 10, 'extra': 3})
    print(fl)
    fl.update(fl)
    print(fl)
    for other in [[('x', 1)], 5, None]:
        try:
            fl.update(other)
        except TypeError as e:
            print('TypeError', e)
    r = fl | {'z': 1}
    print(type(r).__name__, r)
    r = {'x': 0, 'q': 1} | fl
    print(type(r).__name__, r)
    r = fl | fl
    print(type(r).__name__, r)
    try:
        fl | 1
    except TypeError as e:
        print('TypeError', e)
    try:
        1 | fl
    except AttributeError as e:
        print('AttributeError', e)
    fl2 = fl
    fl2 |= {'y': 20}
    print(fl2 is fl)
    try:
        fl2 |= [1]
    except TypeError as e:
        print('TypeError', e)
    print(fl.copy(), type(fl.copy()).__name__, fl.copy() == fl)
def f():
    x = 1
    y = 2
    check(sys._getframe().f_locals)
    print(x, y)
f()
`},
		{"compare", `
import sys
def f():
    x = 1
    fl = sys._getframe().f_locals
    fl2 = sys._getframe().f_locals
    print(fl is fl2, fl == fl2, fl != fl2)
    print(fl == {'x': 1, 'fl': fl, 'fl2': fl2}, fl != {}, fl == {'x': 1})
    print(fl == 1, fl != 1)
    def g():
        return sys._getframe().f_locals
    print(fl == g(), fl != g())
    try:
        fl < fl2
    except TypeError as e:
        print('TypeError', e)
    try:
        fl < {}
    except TypeError as e:
        print('TypeError', e)
    try:
        hash(fl)
    except TypeError as e:
        print('TypeError', e)
f()
`},
		{"iter", `
import sys
def f(a, b):
    fl = sys._getframe().f_locals
    it = iter(fl)
    print(type(it).__name__, list(it))
    for k in fl:
        print(k)
    print(dict(fl).keys())
f(1, 2)
`},
		{"new", `
import sys
def f():
    x = 1
    FrameLocalsProxy = type(sys._getframe().f_locals)
    p = FrameLocalsProxy(sys._getframe())
    print(p['x'], p == sys._getframe().f_locals)
    for args, kw in [((), {}), ((1,), {}), ((sys._getframe(), 1), {}), ((sys._getframe(),), {'a': 1})]:
        try:
            FrameLocalsProxy(*args, **kw)
        except TypeError as e:
            print('TypeError', e)
    p2 = FrameLocalsProxy(sys._getframe(), **{})
    print(p2 == p)
    try:
        class Sub(FrameLocalsProxy):
            pass
    except TypeError as e:
        print('TypeError', e)
f()
`},
		{"methods_and_attributes", `
import sys
def f():
    fl = sys._getframe().f_locals
    print(sorted(type(fl).__dict__))
    print(type(fl).__doc__, type(fl).keys.__doc__)
    try:
        fl.attr = 1
    except AttributeError as e:
        print('AttributeError', e)
f()
`},
		{"module_and_class_frames", `
import sys
p = sys._getframe().f_locals
print(type(p).__name__, p is globals())
class C:
    a = 1
    p = sys._getframe().f_locals
    print(type(p).__name__, sorted(p))
    p['b'] = 2
print(C.b)
print([type(sys._getframe().f_locals).__name__ for x in range(1)])
L = {}
exec('import sys\nr = sys._getframe().f_locals\ns = locals()', {}, L)
print(L['r'] is L, L['s'] is L)
class Mapping:
    def __init__(self):
        self.d = {}
    def __getitem__(self, key):
        return self.d[key]
    def __setitem__(self, key, value):
        self.d[key] = value
m = Mapping()
exec('import sys\nr = sys._getframe().f_locals\ns = locals()\nt = vars()', {}, m)
print(m.d['r'] is m, m.d['s'] is m, m.d['t'] is m)
`},
		{"operand_across_call", `
import sys
def setx():
    sys._getframe(1).f_locals['x'] = 100
    return 0
def f():
    x = 1
    return x + setx(), x
def g():
    x = 1
    return [x, setx(), x]
print(f(), g())
`},
	})
}

func TestFrameObject(t *testing.T) {
	runFrameScripts(t, []struct{ name, src string }{
		{"getframe", `
import sys
def f():
    return sys._getframe()
fr = f()
print(type(fr).__name__, fr.f_code is f.__code__, fr.f_code.co_name)
print(fr.f_globals is globals(), fr.f_builtins is __builtins__.__dict__)
print(sys._getframe(0) is sys._getframe())
try:
    sys._getframe(1)
except ValueError as e:
    print('ValueError', e)
try:
    sys._getframe(100)
except ValueError as e:
    print('ValueError', e)
print(isinstance(fr.f_lasti, int), isinstance(sys._getframe().f_lasti, int))
`},
		{"f_back", `
import sys
def a():
    return b()
def b():
    return c()
def c():
    f = sys._getframe()
    names = []
    while f is not None:
        names.append(f.f_code.co_name)
        f = f.f_back
    return names
print(a())
print(sys._getframe().f_back)
def outer():
    def inner():
        return sys._getframe(1).f_code.co_name, sys._getframe().f_back is sys._getframe(1)
    return inner()
print(outer())
`},
		{"f_back_after_return", `
import sys
def f():
    x = 10
    return sys._getframe()
def g():
    return f()
fr = g()
print(fr.f_back.f_code.co_name, fr.f_back.f_back.f_code.co_name, fr.f_back.f_back.f_back)
print(fr.f_locals['x'], dict(fr.f_locals))
print(fr.f_back.f_lineno - g.__code__.co_firstlineno, fr.f_lineno - f.__code__.co_firstlineno)
`},
		{"f_lineno", `
import sys
def f():
    lines = []
    lines.append(sys._getframe().f_lineno)
    x = 1
    lines.append(sys._getframe().f_lineno)
    for i in range(2):
        lines.append(
            sys._getframe().f_lineno)
    if x:
        lines.append(sys._getframe().f_lineno)
    return [n - f.__code__.co_firstlineno for n in lines]
print(f())
def callee():
    return sys._getframe().f_back.f_lineno
def caller():
    a = callee()
    b = (
        1,
        callee()
    )
    return a - caller.__code__.co_firstlineno, b[1] - caller.__code__.co_firstlineno
print(caller())
print(sys._getframe().f_lineno)
`},
		{"f_lineno_setter", `
import sys
fr = sys._getframe()
for value in [5, 'a', True, 1.5, 10**100]:
    try:
        fr.f_lineno = value
    except ValueError as e:
        print('ValueError', e)
try:
    del fr.f_lineno
except AttributeError as e:
    print('AttributeError', e)
def f():
    return sys._getframe()
done = f()
try:
    done.f_lineno = 1
except ValueError as e:
    print('ValueError', e)
`},
		{"f_trace", `
import sys
fr = sys._getframe()
print(fr.f_trace, fr.f_trace_lines, fr.f_trace_opcodes)
def tracer(*args):
    return tracer
fr.f_trace = tracer
print(fr.f_trace is tracer)
fr.f_trace = None
print(fr.f_trace)
fr.f_trace = tracer
del fr.f_trace
print(fr.f_trace)
fr.f_trace_lines = False
fr.f_trace_opcodes = True
print(fr.f_trace_lines, fr.f_trace_opcodes)
fr.f_trace_opcodes = False
print(fr.f_trace_opcodes)
for name in ['f_trace_lines', 'f_trace_opcodes']:
    try:
        setattr(fr, name, 1)
    except TypeError as e:
        print('TypeError', e)
try:
    del fr.f_trace_lines
except TypeError as e:
    print('TypeError', e)
`},
		{"readonly_attributes", `
import sys
fr = sys._getframe()
for name in ['f_back', 'f_locals', 'f_lasti', 'f_globals', 'f_builtins', 'f_code', 'f_generator']:
    try:
        setattr(fr, name, None)
    except AttributeError as e:
        print('AttributeError', e)
try:
    fr.f_new = 1
except AttributeError as e:
    print('AttributeError', e)
try:
    type(fr)()
except TypeError as e:
    print('TypeError', e)
print(type(fr).__basicsize__, type(fr).__itemsize__)
print(fr.__sizeof__() > type(fr).__basicsize__, (fr.__sizeof__() - type(fr).__basicsize__) % 8)
print(type(fr).clear.__doc__)
print(type(fr).__sizeof__.__doc__)
print(type(fr).f_locals.__doc__)
print(type(fr).f_back.__doc__)
print(sorted(type(fr).__dict__))
`},
		{"repr", `
import sys
def mask(r):
    i = r.index(' at ') + 4
    return r[:i] + 'ADDR' + r[r.index(',', i):]
def func():
    return sys._getframe()
print(mask(repr(sys._getframe())))
fr = func()
print(mask(repr(fr)).replace(str(fr.f_lineno), 'N'))
print(repr(fr) == str(fr))
`},
		{"clear", `
import sys
def f():
    try:
        sys._getframe().clear()
    except RuntimeError as e:
        print('RuntimeError', e)
    try:
        sys._getframe(1).clear()
    except RuntimeError as e:
        print('RuntimeError', e)
    x = 1
    return sys._getframe()
fr = f()
print(dict(fr.f_locals))
fr.f_trace = print
fr.f_locals['extra'] = 1
print(fr.clear(), dict(fr.f_locals), fr.f_trace, fr.f_lineno - f.__code__.co_firstlineno)
fr.clear()
fr.f_locals['x'] = 5
print(dict(fr.f_locals))
try:
    sys._getframe().clear()
except RuntimeError as e:
    print('RuntimeError', e)
`},
		{"generator_frame", `
import sys
def gen():
    x = 1
    yield sys._getframe()
    y = 2
    yield sys._getframe().f_back.f_code.co_name
g = gen()
print(dict(g.gi_frame.f_locals), g.gi_frame.f_generator is g)
fr = next(g)
print(fr is g.gi_frame, fr.f_back, dict(fr.f_locals), fr.f_generator is g)
try:
    fr.clear()
except RuntimeError as e:
    print('RuntimeError', e)
fr.f_locals['x'] = 'changed'
def consume():
    return next(g)
print(consume(), dict(fr.f_locals))
for _ in g:
    pass
print(g.gi_frame, dict(fr.f_locals), fr.f_generator)
fr.clear()
print(dict(fr.f_locals))
`},
		{"generator_running", `
import sys
def gen():
    fr = sys._getframe()
    try:
        fr.clear()
    except RuntimeError as e:
        yield 'RuntimeError ' + str(e)
    yield fr.f_generator.gi_running
print(list(gen()))
`},
		{"clear_created_generator", `
def gen():
    x = 1
    yield x
g = gen()
fr = g.gi_frame
print(fr.clear(), g.gi_frame, list(g))
`},
		{"coroutine_frame", `
async def coro():
    return 1
c = coro()
print(c.cr_frame.f_generator is c, type(c.cr_frame).__name__)
c.close()
print(c.cr_frame)
`},
		{"traceback_frames", `
import sys
def f():
    x = 'local'
    raise ValueError('boom')
def g():
    f()
try:
    g()
except ValueError as e:
    tb = e.__traceback__
    while tb is not None:
        fr = tb.tb_frame
        print(fr.f_code.co_name, tb.tb_lineno, fr.f_lineno, sorted(fr.f_locals) if fr.f_code.co_name != '<module>' else None)
        tb = tb.tb_next
`},
	})
}

func TestFrameImportStar(t *testing.T) {
	runFrameScripts(t, []struct{ name, src string }{
		{"non_dict_locals", `
import sys
mod = type(sys)('frametest_mod')
mod.a = 1
mod.b = 2
mod._c = 3
sys.modules['frametest_mod'] = mod

class Mapping:
    def __init__(self):
        self.d = {}
    def __getitem__(self, key):
        return self.d[key]
    def __setitem__(self, key, value):
        self.d[key] = value

m = Mapping()
exec('from frametest_mod import *', {}, m)
print(sorted(m.d.items()))
mod.__all__ = ['b', '_c']
m = Mapping()
exec('from frametest_mod import *', {}, m)
print(sorted(m.d.items()))
g = {}
exec('from frametest_mod import *', g)
print(sorted([k for k in g if k != '__builtins__']))
`},
		{"function_scope", `
import sys
try:
    exec('def f():\n    from sys import *\n')
except SyntaxError as e:
    print('SyntaxError', e.msg)
`},
		{"class_body", `
import sys
mod = type(sys)('frametest_mod')
mod.a = 1
sys.modules['frametest_mod'] = mod
class C:
    exec('from frametest_mod import *')
    print(sorted([k for k in locals() if not k.startswith('__')]))
`},
	})
}

// TestFrameOfInitReleases: the frame object of an __init__ that has ended holds
// the new object by its locals only, and releases it when it is cleared.
func TestFrameOfInitReleases(t *testing.T) {
	checkSameAsCPython(t, `
import gc
import sys
import traceback
import weakref


class Kept:
    def __init__(self):
        Kept.frame = sys._getframe()
        Kept.ref = weakref.ref(self)


class Deletes:
    def __init__(self):
        Deletes.frame = sys._getframe()
        Deletes.ref = weakref.ref(self)
        del self


class Raises:
    ended = 0

    def __init__(self):
        Raises.ref = weakref.ref(self)
        raise KeyError

    def __del__(self):
        Raises.ended += 1


def make(cls):
    try:
        cls()
    except KeyError as e:
        return e


def alive(cls):
    # Other calls take the registers of the one that made the object.
    x = [object() for _ in range(50)]
    y = [None] * 50
    del x, y
    gc.collect()
    gc.collect()
    return cls.ref() is not None


make(Kept)
print("a frame of __init__:", alive(Kept))
Kept.frame.clear()
print("cleared:", alive(Kept), Kept.frame.f_locals)
make(Deletes)
print("without self:", alive(Deletes), Deletes.frame.f_locals)
e = make(Raises)
print("a traceback:", alive(Raises), Raises.ended)
traceback.clear_frames(e.__traceback__)
print("clear_frames:", alive(Raises), Raises.ended)
del e
print("without the exception:", alive(Raises), Raises.ended)
`)
}
