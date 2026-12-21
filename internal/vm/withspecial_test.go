package vm

import "testing"

// TestWithStatementSameAsCPython checks with and async with against CPython:
// the lookup of __enter__, __exit__, __aenter__ and __aexit__ on the type
// (LOAD_SPECIAL), the errors for a type that lacks one, with the suggestion
// of the other kind of statement, the arguments of __exit__, a suppressed
// exception, and the names _opcode lists.
func TestWithStatementSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, contextlib, threading, io, _opcode

print(_opcode.get_special_method_names())

class CM:
    def __enter__(self): print("enter"); return 42
    def __exit__(self, *a): print("exit", a[0]); return False
with CM() as v:
    print(v)
try:
    with CM():
        raise ValueError("boom")
except ValueError as e:
    print("caught", e)

class Suppress:
    def __enter__(self): return self
    def __exit__(self, t, v, tb): print("suppress", t.__name__, v); return True
with Suppress():
    raise KeyError("k")
print("after suppress")

# the type is searched, not the instance
class Inst: pass
i = Inst()
i.__enter__ = lambda: 1
i.__exit__ = lambda *a: None
try:
    with i: pass
except TypeError as e:
    print(e)

# only one of them
class OnlyEnter:
    def __enter__(self): return 1
class OnlyExit:
    def __exit__(self, *a): pass
for o in (OnlyEnter(), OnlyExit(), object(), 1, None, "s", [1]):
    try:
        with o: pass
    except (TypeError, AttributeError) as e:
        print(type(e).__name__, e)

# the other protocol: the message suggests it
class Async:
    async def __aenter__(self): return 1
    async def __aexit__(self, *a): return False
class Sync:
    def __enter__(self): return 1
    def __exit__(self, *a): return False
try:
    with Async(): pass
except TypeError as e:
    print(e)
async def main():
    try:
        async with Sync(): pass
    except TypeError as e:
        print(e)
    for o in (object(), 1, OnlyEnter()):
        try:
            async with o: pass
        except TypeError as e:
            print(e)
    async with Async() as a:
        print("async", a)
    class AsyncSuppress:
        async def __aenter__(self): return self
        async def __aexit__(self, t, v, tb): print("aexit", t.__name__); return True
    async with AsyncSuppress():
        raise IndexError("x")
    print("after async suppress")
asyncio.run(main())

# descriptors, callables, inherited and class-level definitions
class Callable:
    def __call__(self, *a): print("call", len(a)); return 5
class Desc:
    def __get__(self, obj, tp): print("get"); return lambda *a: print("bound", len(a))
class Weird:
    __enter__ = Desc()
    __exit__ = Desc()
with Weird():
    pass
class Base:
    def __enter__(self): return "base"
    def __exit__(self, *a): pass
class Derived(Base): pass
with Derived() as d:
    print(d)
class Meta(type):
    def __enter__(cls): return "meta"
    def __exit__(cls, *a): pass
class WithMeta(metaclass=Meta): pass
with WithMeta as m:
    print(m)

# builtin context managers
with threading.Lock() as lk:
    print(type(lk).__name__)
with io.StringIO("abc") as f:
    print(f.read())
with contextlib.suppress(ValueError):
    raise ValueError
with contextlib.ExitStack() as st:
    st.callback(print, "callback")

# a type that changes __enter__ after it was used
class Mut:
    def __enter__(self): return 1
    def __exit__(self, *a): pass
for k in range(3):
    with Mut() as r:
        print(r)
    Mut.__enter__ = lambda self, k=k: k + 10
del Mut.__exit__
try:
    with Mut(): pass
except TypeError as e:
    print(e)

# nested and in a loop
for k in range(3):
    with CM() as a, CM() as b:
        print(k, a, b)
`)
}

// TestWithInterruptDuringEnter checks an interrupt that comes while
// __enter__, a C function, runs: it is raised in the body of the with
// statement, or by the first call of it, so that __exit__ is called
// (check_periodics_at_end), and not between the return of __enter__ and the
// body, as after any other call.
func TestWithInterruptDuringEnter(t *testing.T) {
	checkSameAsCPython(t, `
import _thread, signal
signal.signal(signal.SIGINT, signal.default_int_handler)

def body(): pass

class CM:
    __enter__ = staticmethod(_thread.interrupt_main)
    def __exit__(self, *args):
        print('exit', args[0] and args[0].__name__)

class Suppress(CM):
    def __exit__(self, *args):
        super().__exit__(*args)
        return True

def direct():
    with CM():
        body()
        print('not reached')

def loop():
    with CM():
        while True: pass

def target():
    with CM() as v:
        for i in range(10): len([])

def two():
    with CM(), CM():
        print('not reached')

def suppressed():
    with Suppress():
        body()
        print('not reached')
    print('after')

def plain():
    _thread.interrupt_main()
    print('not reached')

for f in (direct, loop, target, two, suppressed, plain):
    for i in range(20):  # the call of __enter__ is specialized
        try:
            f()
        except KeyboardInterrupt:
            print(f.__name__, 'interrupted')
`)
}
