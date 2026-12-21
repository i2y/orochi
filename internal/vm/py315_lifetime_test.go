package vm

import "testing"

// TestSuspendedYieldTemporaries checks that a suspended generator keeps no
// object that CPython's evaluation stack has dropped: the arguments of the
// call whose result it yields, below handlers of every kind. The iterator
// of concurrent.futures.Executor.map is such a generator.
func TestSuspendedYieldTemporaries(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
class O:
    pass
class Box:
    def __init__(self, v):
        self.v = v
    def get(self):
        return self.v
def ident(x):
    return x
def get(box):
    try:
        return box.get()
    finally:
        del box
def boxes():
    return [Box(O()) for i in range(3)]
def plain():
    fs = boxes()
    while fs:
        yield get(fs.pop())
def try_finally():
    fs = boxes()
    try:
        while fs:
            yield get(fs.pop())
    finally:
        fs.clear()
def try_except():
    fs = boxes()
    while fs:
        try:
            yield get(fs.pop())
        except ValueError as e:
            print('ValueError', e)
def nested():
    fs = boxes()
    try:
        try:
            while fs:
                yield get(fs.pop())
        except KeyError:
            pass
        finally:
            x = 1
    finally:
        fs.clear()
class CM:
    def __enter__(self):
        return self
    def __exit__(self, *a):
        return False
def with_():
    fs = boxes()
    with CM():
        while fs:
            yield get(fs.pop())
def expression():
    fs = boxes()
    try:
        while fs:
            yield ident(get(fs.pop())), len(fs), [len(fs)]
    finally:
        fs.clear()
def from_():
    try:
        yield from try_finally()
    finally:
        pass
def handler():
    fs = boxes()
    while fs:
        try:
            raise KeyError
        except KeyError:
            try:
                yield get(fs.pop())
            finally:
                pass
for f in plain, try_finally, try_except, nested, with_, expression, from_, handler:
    alive = []
    for obj in f():
        if type(obj) is tuple:
            obj = obj[0]
        r = weakref.ref(obj)
        del obj
        gc.collect()
        alive.append(r() is not None)
    print(f.__name__, alive)
# throw() and close() still find what the handlers read.
g = try_except()
r = weakref.ref(next(g))
print(type(g.throw(ValueError('thrown'))).__name__)
g.close()
g = nested()
next(g)
try:
    g.throw(OSError('out'))
except OSError as e:
    print(e)
print(list(g))
import concurrent.futures
with concurrent.futures.ThreadPoolExecutor(2) as ex:
    alive = []
    for obj in ex.map(lambda i: O(), range(5)):
        r = weakref.ref(obj)
        del obj
        gc.collect()
        alive.append(r() is not None)
    print(alive)
`)
}
