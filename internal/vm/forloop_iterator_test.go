package vm

import "testing"

// TestForLoopIteratorAliveInBodySameAsCPython checks that a for loop's
// iterator stays referenced for the whole body, as it does on CPython's
// evaluation stack, also when the body ends in a break, a return or a raise
// and cannot reach the next FOR_ITER: an object that only the iterator holds
// is alive in the body and freed after it, and a bytearray that the iterator
// of finditer() scans cannot be resized by the body (BufferError). The
// register of such an iterator was once reused by the body's temporaries.
func TestForLoopIteratorAliveInBodySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref, re

class Obj: pass

class It:
    def __init__(self, o):
        self.o = o
        self.n = 0
    def __iter__(self):
        return self
    def __next__(self):
        self.n += 1
        if self.n > 3:
            raise StopIteration
        return self.n

def mk():
    o = Obj()
    return It(o), weakref.ref(o)

log = []
def note(*a):
    log.append(a)

def brk():
    it, wr = mk()
    for x in it:
        del it
        gc.collect()
        note("brk inside", wr() is not None)
        break
    gc.collect()
    note("brk after", wr() is not None)

def ret():
    it, wr = mk()
    for x in it:
        del it
        gc.collect()
        note("ret inside", wr() is not None)
        return 1

def ret_after():
    it, wr = mk()
    for x in it:
        del it
        gc.collect()
        note("ret_after inside", wr() is not None)
        break
    else:
        note("else")
    gc.collect()
    note("ret_after after", wr() is not None)

def raiser():
    it, wr = mk()
    try:
        for x in it:
            del it
            gc.collect()
            note("raiser inside", wr() is not None)
            raise ValueError
    except ValueError:
        pass
    gc.collect()
    note("raiser after", wr() is not None)

def loop_continue():
    it, wr = mk()
    for x in it:
        it = None
        gc.collect()
        note("cont inside", x, wr() is not None)
        if x == 2:
            break
    gc.collect()
    note("cont after", wr() is not None)

def nested():
    it, wr = mk()
    it2, wr2 = mk()
    for x in it:
        for y in it2:
            del it, it2
            gc.collect()
            note("nested inside", wr() is not None, wr2() is not None)
            break
        gc.collect()
        note("nested mid", wr() is not None, wr2() is not None)
        break
    gc.collect()
    note("nested after", wr() is not None, wr2() is not None)

def comp():
    it, wr = mk()
    r = [(gc.collect(), wr() is not None)[1] for x in it if (x == 1 and not note("comp", wr() is not None))]
    del r
    gc.collect()
    note("comp after", wr() is not None)

def genloop():
    it, wr = mk()
    for x in it:
        del it
        yield wr
        gc.collect()
        note("gen inside", wr() is not None)
        break
    gc.collect()
    note("gen after", wr() is not None)

def with_loop():
    class CM:
        def __enter__(self): return self
        def __exit__(self, *a): return False
    it, wr = mk()
    for x in it:
        del it
        with CM():
            gc.collect()
            note("with inside", wr() is not None)
            break
    gc.collect()
    note("with after", wr() is not None)

def tryfinally():
    it, wr = mk()
    for x in it:
        del it
        try:
            gc.collect()
            note("tf inside", wr() is not None)
            return 5
        finally:
            gc.collect()
            note("tf finally", wr() is not None)

def ba_cases():
    p = re.compile(b"a")
    out = []
    def one(body):
        ba = bytearray(b"aaa")
        try:
            body(p, ba)
        except BufferError:
            return "BufferError"
        return "ok"
    def b1(p, ba):
        for m in p.finditer(ba):
            ba.extend(b"x")
            break
    def b2(p, ba):
        for m in p.finditer(ba):
            ba.extend(b"x")
            return
    def b3(p, ba):
        for m in p.finditer(ba):
            if m:
                ba.extend(b"x")
                break
    def b4(p, ba):
        for m in p.finditer(ba):
            ba.extend(b"x")
            break
        ba.extend(b"y")
    def b5(p, ba):
        for m in p.finditer(ba):
            m = None
            break
        ba.extend(b"y")
    def b6(p, ba):
        for m in p.finditer(ba):
            for k in range(1):
                ba.extend(b"x")
            break
    def b7(p, ba):
        for m in p.finditer(ba):
            try:
                ba.extend(b"x")
            except BufferError:
                raise
            break
    def b8(p, ba):
        for m in p.finditer(ba):
            pass
        ba.extend(b"y")
    def b9(p, ba):
        r = [ba.extend(b"x") for m in p.finditer(ba)]
    def b10(p, ba):
        for m in p.finditer(ba):
            with open("/dev/null") as f:
                ba.extend(b"x")
            break
    def b11(p, ba):
        while True:
            for m in p.finditer(ba):
                ba.extend(b"x")
                break
            break
    for i, b in enumerate([b1, b2, b3, b4, b5, b6, b7, b8, b9, b10, b11], 1):
        out.append((i, one(b)))
    return out

brk(); ret(); ret_after(); raiser(); loop_continue(); nested(); comp()
g = genloop(); next(g)
try: next(g)
except StopIteration: pass
with_loop(); tryfinally()
for l in log: print(l)
for l in ba_cases(): print(l)
`)
}

// The iterator of a for loop stays while an except clause of the body runs,
// also when the clause only leaves the loop, for every loop around the clause,
// and goes when the clause leaves the loop.
func TestForLoopIteratorAliveInExceptClauseSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref, sys
class It:
    def __init__(s, n=3): s.n = n
    def __iter__(s): return s
    def __next__(s):
        s.n -= 1
        if s.n < 0: raise StopIteration
        return s.n
class CM:
    def __enter__(s): return s
    def __exit__(s, *a): return True
refs = []
def R(n=3):
    i = It(n); refs.append(weakref.ref(i)); return i
def fail(x=0): raise ZeroDivisionError
def a1():
    for x in R():
        try: 1/0
        except ZeroDivisionError:
            yield 1
            break
def a2():
    for x in R():
        try: 1/0
        except ZeroDivisionError:
            yield 1
            return
def a3():
    for x in R():
        for y in R():
            try: 1/0
            except ZeroDivisionError:
                yield 1
                break
        yield 2
        break
def a4():
    for x in R():
        for y in R():
            try: 1/0
            except ZeroDivisionError:
                yield 1
                return
def a5():
    for x in R():
        with CM():
            fail()
        yield 1
        break
def a6():
    with CM():
        for x in R():
            try: fail()
            except ZeroDivisionError as e:
                yield 1
                break
        yield 2
def a7():
    for x in R():
        with CM():
            for y in R():
                try: fail()
                except KeyError: yield 0
                except ZeroDivisionError as e:
                    with CM():
                        yield 1
                        return
def a8():
    for x in R():
        try: fail()
        except ZeroDivisionError:
            try: fail()
            except ZeroDivisionError:
                yield 1
                try:
                    yield 2
                finally:
                    yield 3
                break
def a9():
    for x in R():
        try: return fail()
        except ZeroDivisionError: pass
        yield 1
        break
def b1():
    try: fail()
    except ZeroDivisionError:
        for x in R():
            try: fail()
            except ZeroDivisionError:
                yield 1
                break
            else: yield 5
        yield 2
def b3():
    for x in R():
        try: fail()
        except* ZeroDivisionError:
            yield 1
        yield 2
        break
def b4():
    try:
        for x in R():
            try: fail()
            except KeyError: break
    except ZeroDivisionError:
        yield 1
    yield 2
def b5():
    for x in R():
        try: fail()
        except ZeroDivisionError:
            for y in R():
                yield 1
                break
            yield 2
            break
def b6():
    for x in R():
        while True:
            try: fail()
            except ZeroDivisionError:
                yield 1
                break
        yield 2
        return
def b7():
    for x in R():
        with CM():
            try: fail()
            except ZeroDivisionError:
                yield 1
                break
    yield 2
def b8():
    for x in R():
        for y in R():
            with CM(), CM():
                try: fail()
                except ZeroDivisionError:
                    yield 1
                    break
        else: yield 7
        try: fail()
        except ZeroDivisionError:
            yield 2
            return
def c1():
    for x in R():
        try: fail()
        except ZeroDivisionError:
            yield 1
            break
    else:
        return
    yield 'after'
def c2():
    for x in R():
        try: fail()
        except ZeroDivisionError:
            yield 1
            break
    else:
        return
    for y in R():
        try: fail()
        except ZeroDivisionError:
            yield 2
            break
    yield 'after'
def run(f, arg=None):
    refs.clear()
    g = f(); out = []
    for v in g:
        gc.collect(); gc.collect()
        out.append((v, [r() is not None for r in refs]))
    print('==', f.__name__, out)
for n in 'a1 a2 a3 a4 a5 a6 a7 a8 a9 b1 b3 b4 b5 b6 b7 b8 c1 c2'.split():
    run(globals()[n])

# What a program sees of it.
def gen():
    try: yield 1; yield 2
    finally: print('closed')
def early():
    for x in gen():
        try: fail()
        except ZeroDivisionError:
            gc.collect(); print('in the clause')
            break
    gc.collect(); print('after')
early()
# A jump of a debugger from the clause back into the loop.
def jump(f, source, target):
    first = f.__code__.co_firstlineno
    def trace(frame, event, arg):
        nonlocal source
        if frame.f_code is not f.__code__: return None
        if event == 'line' and source and frame.f_lineno == first + source:
            source = 0
            try: frame.f_lineno = first + target
            except ValueError as e: print(e)
        return trace
    refs.clear()
    sys.settrace(trace)
    try: r = f()
    except Exception as e: r = repr(e)
    finally: sys.settrace(None)
    print(f.__name__, source, target, r)
def j1():
    out = []
    for x in R(5):
        try:
            out.append(x)
            fail()
        except ZeroDivisionError:
            out.append('clause')
            break
        out.append('body')
    return out
def j2():
    out = []
    for x in R(4):
        for y in R(2):
            with CM():
                try: fail()
                except ZeroDivisionError:
                    out.append((x, y))
                    return out
            out.append('inner')
        out.append('outer')
    return out
for f, lines in (j1, 10), (j2, 11):
    for source in range(1, lines):
        for target in range(1, lines + 1):
            jump(f, source, target)
`)
}

// What a loop iterates over goes away where CPython's reference count drops it:
// after the body, or the except clause, that a break or return leaves, before
// the clause that handles an exception that leaves the loop, and before the
// else clause. It is a weak reference's callback, the finally of a generator
// and __del__ that show it, in for and async for loops and comprehensions,
// nested and with with statements around and in them.
func TestForLoopIteratorEndSameAsCPython(t *testing.T) {
	checkFreeingRegisters(t, `import gc, weakref, sys, tempfile, os, warnings
warnings.simplefilter('ignore')
log = []
def note(x): gc.collect(); gc.collect(); log.append(x)
class It:
    def __init__(s, name, n=3):
        s.name = name; s.n = n
        s.wr = weakref.finalize(s, log.append, 'gone ' + name)
    def __iter__(s): return s
    def __next__(s):
        s.n -= 1
        if s.n < 0: raise StopIteration
        return s.n
class AIt(It):
    def __aiter__(s): return s
    async def __anext__(s):
        s.n -= 1
        if s.n < 0: raise StopAsyncIteration
        return s.n
def gen(name, n=3):
    try:
        for i in range(n): yield i
    finally: log.append('closed ' + name)
class F:
    def __init__(s, name): s.name = name
    def __del__(s): log.append('file ' + s.name)
class CM:
    def __init__(s, name='', swallow=False): s.name = name; s.swallow = swallow
    def __enter__(s): log.append('enter ' + s.name); return s
    def __exit__(s, *a): note('exit ' + s.name); return s.swallow
class ACM(CM):
    async def __aenter__(s): log.append('aenter ' + s.name); return s
    async def __aexit__(s, *a): note('aexit ' + s.name); return s.swallow
def fail(*a): raise ZeroDivisionError
KINDS = dict(it=It, gen=gen, file=None)
def leave_break(K):
    for x in K('a'):
        note('body'); break
    note('after')
def leave_break_clause(K):
    for x in K('a'):
        try: fail()
        except ZeroDivisionError: note('clause'); break
    note('after')
def leave_return_clause(K):
    for x in K('a'):
        try: fail()
        except ZeroDivisionError: note('clause'); return note('value')
def leave_exc(K):
    try:
        for x in K('a'):
            note('body'); fail()
    except ZeroDivisionError: note('handler')
    note('after')
def leave_exc_clause(K):
    try:
        for x in K('a'):
            try: fail()
            except ZeroDivisionError: note('clause'); fail()
    except ZeroDivisionError: note('handler')
    note('after')
def leave_end(K):
    for x in K('a'): note('body')
    note('after')
def leave_end_else(K):
    for x in K('a'):
        try: fail()
        except ZeroDivisionError: note('clause')
    else: note('else')
    note('after')
def nested_with_break(K):
    for x in K('a'):
        with CM('1'):
            for y in K('b'):
                with CM('2'):
                    try: fail()
                    except ZeroDivisionError: note('clause'); break
                note('no')
            note('after b')
        note('after 1')
        break
    note('after a')
def nested_with_return(K):
    for x in K('a'):
        with CM('1'):
            for y in K('b'):
                with CM('2'):
                    try: fail()
                    except ZeroDivisionError as e: note('clause'); return
def nested_with_exc(K):
    for x in K('a'):
        with CM('1', True):
            for y in K('b'):
                with CM('2'):
                    note('body'); fail()
        note('after 1')
        if x == 1: break
    note('after a')
def with_around(K):
    with CM('0', True):
        for x in K('a'):
            try: fail()
            except KeyError: note('no')
            finally: note('finally')
    note('after')
def with_around_break(K):
    with CM('0'):
        for x in K('a'):
            try: fail()
            except ZeroDivisionError: note('clause'); break
        note('in with')
    note('after')
def finally_return(K):
    try:
        for x in K('a'):
            try: fail()
            except ZeroDivisionError: note('clause'); return
    finally: note('finally')
def star(K):
    for x in K('a'):
        try: fail()
        except* ZeroDivisionError: note('clause')
        break
    note('after')
def cont(K):
    for x in K('a'):
        try: fail()
        except ZeroDivisionError:
            note('clause')
            if x: continue
            break
    note('after')
def only_break_in_clause(K):
    for x in K('a'):
        try: fail()
        except ZeroDivisionError: note('clause'); break
    else: return
    note('after')
    for x in K('b'):
        try: fail()
        except ZeroDivisionError: note('clause'); break
    else: return
    note('end')
def in_clause(K):
    try: fail()
    except ZeroDivisionError:
        for x in K('a'):
            try: fail()
            except ZeroDivisionError: note('clause'); break
        note('after')
    note('end')
def comp_end(K): [note('body') for x in K('a')]; note('after')
def comp_exc(K):
    try: [fail(note('body')) for x in K('a')]
    except ZeroDivisionError: note('handler')
    note('after')
def comp_in_loop(K):
    for z in K('z'):
        try: {x: fail(note('body')) for x in K('a')}
        except ZeroDivisionError: note('clause'); break
    note('after')
def genexp_break(K):
    for v in (x for x in K('a')):
        try: fail()
        except ZeroDivisionError: note('clause'); break
    note('after')
def any_(K):
    any(note('body') is None for x in K('a')); note('after')
def exc_any(K):
    try: any(fail() for x in K('a'))
    except ZeroDivisionError: note('handler')
    note('after')
def while_in(K):
    for x in K('a'):
        while True:
            try: fail()
            except ZeroDivisionError: note('clause'); break
        note('after while'); break
    note('after')
def gener(K):
    for x in K('a'):
        try: fail()
        except ZeroDivisionError: note('clause'); yield 1; break
    note('after'); yield 2
def drive_gener(K):
    for v in gener(K): note(('got', v))
def close_gener(K):
    g = gener(K); next(g); note('one'); g.close(); note('closed'); del g; note('del')
sync = [leave_break, leave_break_clause, leave_return_clause, leave_exc, leave_exc_clause, leave_end, leave_end_else, nested_with_break,
    nested_with_return, nested_with_exc, with_around, with_around_break, finally_return, star, cont, only_break_in_clause, in_clause, comp_end, comp_exc,
    comp_in_loop, genexp_break, any_, exc_any, while_in, drive_gener, close_gener]
async def a_break():
    async for x in AIt('a'): note('body'); break
    note('after')
async def a_break_clause():
    async for x in AIt('a'):
        try: fail()
        except ZeroDivisionError: note('clause'); break
    note('after')
async def a_return_clause():
    async for x in AIt('a'):
        try: fail()
        except ZeroDivisionError: note('clause'); return note('value')
async def a_exc():
    try:
        async for x in AIt('a'): note('body'); fail()
    except ZeroDivisionError: note('handler')
    note('after')
async def a_end():
    async for x in AIt('a'): note('body')
    else: note('else')
    note('after')
async def a_nested():
    async for x in AIt('a'):
        async with ACM('1'):
            for y in It('b'):
                async with ACM('2'):
                    try: fail()
                    except ZeroDivisionError: note('clause'); break
            note('after b')
        note('after 1'); break
    note('after a')
async def a_nested2():
    for x in It('a'):
        async with ACM('1', True):
            async for y in AIt('b'):
                try: fail()
                except ZeroDivisionError: note('clause'); break
            note('after b')
            async for y in AIt('c'):
                with CM('2'):
                    fail()
        note('after 1'); break
    note('after a')
async def a_nested_return():
    async for x in AIt('a'):
        async with ACM('1'):
            async for y in AIt('b'):
                try: fail()
                except ZeroDivisionError as e: note('clause'); return
async def a_comp():
    [note('body') async for x in AIt('a')]; note('after')
async def a_comp_exc():
    try: [fail(note('body')) async for x in AIt('a')]
    except ZeroDivisionError: note('handler')
    note('after')
async def a_only():
    async for x in AIt('a'):
        try: fail()
        except ZeroDivisionError: note('clause'); break
    else: return
    note('after')
asyncs = [a_break, a_break_clause, a_return_clause, a_exc, a_end, a_nested, a_nested2, a_nested_return, a_comp, a_comp_exc, a_only]
def show(name):
    note('END')
    print('==', name, log, flush=True); log.clear()
for f in sync:
    for k, K in KINDS.items():
        if k == 'file':
            def K(name): 
                f0 = F(name)
                class H:
                    def __init__(s): s.f = f0; s.n = 3
                    def __iter__(s): return s
                    def __next__(s):
                        s.n -= 1
                        if s.n < 0: raise StopIteration
                        return s.n
                return H()
        r = f(K); r = None
        show(f.__name__ + ' ' + k)
for f in asyncs:
    c = f()
    try: c.send(None)
    except StopIteration: pass
    c = None
    show(f.__name__)
`)
}

// CPython has the iterator of an async for loop on its stack while the body
// runs, also when the body ends in a break and never comes back to the loop. The
// finally of an asynchronous generator, __del__ and the callbacks of weak
// references run after the body, not before it.
func TestAsyncForIteratorAliveInBodySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
log = []
def note(x):
    gc.collect(); gc.collect()
    log.append(x)
class AIt:
    def __init__(self, name, n=2):
        self.n = n
        weakref.finalize(self, log.append, 'gone ' + name)
    def __aiter__(self): return self
    async def __anext__(self):
        self.n -= 1
        if self.n < 0: raise StopAsyncIteration
        return self.n
async def agen(name):
    try:
        yield name
        yield name
    finally:
        log.append('closed ' + name)
class ACM:
    def __init__(self, name): self.name = name
    async def __aenter__(self): log.append('enter ' + self.name)
    async def __aexit__(self, *args): note('exit ' + self.name)
class Aw:
    def __await__(self): yield
def fail(): raise ZeroDivisionError
async def leave_break(A):
    async for x in A('a'):
        note('body')
        break
    note('after')
async def leave_break_await(A):
    async for x in A('a'):
        note('body')
        await Aw()
        note('still')
        break
    else:
        note('else')
    note('after')
async def leave_break_clause(A):
    async for x in A('a'):
        try: fail()
        except ZeroDivisionError:
            note('clause')
            break
    note('after')
async def leave_exception(A):
    try:
        async for x in A('a'):
            note('body')
            fail()
    except ZeroDivisionError:
        note('handler')
async def leave_with(A):
    async for x in A('a'):
        async with ACM('1'):
            note('body')
            break
    note('after')
async def nested(A):
    async for x in A('a'):
        async for y in A('b'):
            note('body')
            break
        note('outer body')
        break
    note('after')
async def nested_sync(A):
    for z in 1, 2:
        async for x in A('a'):
            for y in 1, 2:
                note('body')
                break
            note('outer body')
            break
        note('after')
async def goes_on(A):
    async for x in A('a'):
        note('body')
        if x == 5: break
    else:
        note('else')
    note('after')
def run(coro):
    try:
        while True: coro.send(None)
    except StopIteration: pass
for f in (leave_break, leave_break_await, leave_break_clause, leave_exception, leave_with, nested,
          nested_sync, goes_on):
    for A in AIt, agen:
        log.clear()
        run(f(A))
        gc.collect(); gc.collect()
        print(f.__name__, A.__name__, log)
`)
}
