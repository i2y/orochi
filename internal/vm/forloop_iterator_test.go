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
