package vm

import "testing"

// TestGenexprCallSameAsCPython compares the calls that make a generator expression: with
// iterables that run Python code in __iter__, raise, change the program under the call or
// use the caller's frame, with cells, in the same place with other iterables, and with a
// trace function.
func TestGenexprCallSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
log = []
class It:
    def __init__(self, items, act=None): self.items, self.act = items, act
    def __iter__(self):
        f = sys._getframe(1)
        log.append((f.f_code.co_name, sorted(f.f_locals)))
        if self.act: self.act()
        return iter(self.items)
class NoIter:
    def __iter__(self): return 5
def boom(): raise ValueError("boom")
def deep():
    # Other generators get and give back frames meanwhile.
    return [list(x + y for y in range(3)) for x in range(20)]
def make(it, k):
    g = (x * k for x in it)
    return g
def nested(it):
    return list(list(x + y for y in (x, x + 1)) for x in it)
def show(f, *a):
    del log[:]
    try: r = f(*a)
    except Exception as e:
        tb, lines = e.__traceback__, []
        while tb: lines.append((tb.tb_frame.f_code.co_name, tb.tb_lineno)); tb = tb.tb_next
        r = type(e).__name__, str(e), lines
    else:
        if hasattr(r, "gi_frame"): r = r.__name__, r.__qualname__, r.gi_running, r.gi_frame.f_lineno, r.gi_frame.f_lasti > 0, list(r), r.gi_frame
    print(r, log)
for _ in range(3):
    for it in ([1, 2], (3,), {4: 5}, "ab", range(3), It([6, 7]), It([8], deep), It([], boom), NoIter(), None, 5, iter([9]), (z for z in (1, 2))):
        show(make, it, 2)
        show(nested, it if not isinstance(it, str) else [])
async def agen():
    for i in range(3): yield i
async def acoro():
    return [x async for x in (y * 2 async for y in agen())]
try: acoro().send(None)
except StopIteration as e: print(e.value)
def abad():
    return (y async for y in [1])
show(abad)
events = []
def tracer(frame, event, arg):
    if frame.f_code.co_name in ("make", "<genexpr>", "__iter__"): events.append((frame.f_code.co_name, event, frame.f_lineno))
    return tracer
for it in ([1], It([2]), It([], boom), None):
    sys.settrace(tracer)
    try: list(make(it, 1))
    except Exception as e: events.append(repr(e))
    finally: sys.settrace(None)
print(events)
m = sys.monitoring
m.use_tool_id(3, "t")
seen = []
E3 = m.events
for ev in (E3.RAISE, E3.PY_UNWIND): m.register_callback(3, ev, lambda code, off, exc: seen.append((code.co_name, type(exc).__name__)))
m.set_events(3, E3.RAISE | E3.PY_UNWIND)
for it in (It([], boom), None, NoIter(), [1]):
    try: make(it, 1)
    except Exception as e: seen.append("caught")
m.set_events(3, 0); m.free_tool_id(3)
print(seen)
`)
}
