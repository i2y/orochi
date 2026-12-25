package vm

import "testing"

// monitoringEntryCalls are functions of each kind that evalFast and its helpers
// enter themselves, and calls() which calls all of them.
const monitoringEntryCalls = `
import sys, threading
mon = sys.monitoring
E = mon.events
T = 2
seen = []

def simple(a): return a
def two(a, b):
    c = a
    return c
def default(a, b=2, *, c=3): return b
def star(*args): return args
def both(*args, **kwargs):
    return kwargs
def cell(a):
    return lambda: a
def oneline(): pass
def loop(n):
    for i in range(n): simple(i)
class C:
    def __init__(self, x):
        self.x = x
    def method(self, y): return y
    @property
    def prop(self): return 7
    def __getitem__(self, i): return i
    def __eq__(self, other): return True
    def __hash__(self): return 1
def gen():
    yield 1
    yield 2
def raises():
    raise KeyError(1)
def recurse(n):
    if n: recurse(n - 1)

names = {f.__code__: f.__name__ for f in (simple, two, default, star, both, cell, oneline, loop, C.__init__, C.method,
    C.prop.fget, C.__getitem__, C.__eq__, C.__hash__, gen, raises, recurse)}

def calls():
    simple(1); two(1, 2); default(1); default(1, c=4); default(b=1, a=2)
    star(1, 2); both(1, k=2); both(**{'z': 1}); simple(*(1,)); two(**{'a': 1, 'b': 2})
    cell(3)(); oneline(); loop(2)
    c = C(1); c.method(2); c.prop; c[1]; c == c; {c: 1}
    m = c.method; m(5)
    list(gen()); list(map(simple, (1, 2))); sorted((2, 1), key=simple)
    try: raises()
    except KeyError: pass
    recurse(3)

def callback(name, result=None):
    def f(code, *args):
        if code in names:
            seen.append((name, names[code]) + tuple(a if type(a) is int else type(a).__name__ for a in args))
        return result
    return f

def show(title):
    print(title, len(seen))
    for s in seen: print('  ', *s)
    seen.clear()

def start():
    mon.use_tool_id(T, 'test')
    for name in ('PY_START', 'PY_RETURN', 'LINE', 'PY_RESUME', 'PY_YIELD', 'CALL', 'PY_UNWIND', 'RAISE'):
        mon.register_callback(T, getattr(E, name), callback(name))
def stop():
    mon.set_events(T, 0)
    mon.clear_tool_id(T); mon.free_tool_id(T)
`

func TestMonitoringEntryWithoutEvent(t *testing.T) {
	for _, test := range []struct{ name, src string }{
		{"each event in turn", `
for _ in range(20): calls()
start()
for events in (E.RAISE, E.PY_START, E.RAISE, E.LINE, E.RAISE, E.PY_RETURN, E.PY_START | E.LINE, E.CALL, E.PY_RESUME, E.PY_YIELD, 0, E.PY_START, E.RAISE):
    mon.set_events(T, events)
    calls(); calls(); calls()
    show(events)
stop()
calls()
show('none')
`},
		{"disable and restart", `
start()
for name in ('PY_START', 'PY_RETURN', 'LINE'):
    mon.register_callback(T, getattr(E, name), callback(name, mon.DISABLE))
for events in (E.PY_START, E.LINE, E.PY_START | E.LINE | E.PY_RETURN):
    mon.set_events(T, events)
    for i in range(4):
        calls()
        show(('disabled', events, i))
    mon.restart_events()
    for i in range(3):
        calls()
        show(('restarted', events, i))
stop()
`},
		{"local events", `
start()
mon.set_events(T, E.RAISE)
for i in range(3): calls()
show('raise')
for f in (simple, star, both, C.__init__, C.method, C.prop.fget, C.__getitem__, C.__eq__, gen, oneline, default):
    for events in (E.PY_START, 0, E.LINE, 0, E.PY_RETURN, 0):
        mon.set_local_events(T, f.__code__, events)
        calls(); calls()
        show((f.__name__, events))
mon.set_events(T, 0)
calls()
show('off')
mon.set_local_events(T, simple.__code__, E.PY_START)
calls(); calls()
show('local alone')
stop()
`},
		// The caller has events between the first instruction of such a call and
		// the call, in which the callee has none at its start.
		{"calls with the keywords of one variable", `
start()
def forward(f, *args, **kwargs):
    return f(*args, **kwargs)
def lines(f, *args, **kwargs):
    return f(*args,
             **kwargs)
class Forward:
    def method(self, f, *args, **kwargs):
        x = f(*args, **kwargs); return x
names[forward.__code__], names[lines.__code__], names[Forward.method.__code__] = 'forward', 'lines', 'method'
def use():
    for f in forward, lines, Forward().method:
        f(star, 1, 2); f(both, 1, k=2); f(two, 1, b=2); f(default, 1); f(C, 1); f(C(1).method, 1); f(len, 'a')
for i in range(20): use()
for events in (E.CALL, E.LINE, E.CALL | E.LINE, E.PY_RETURN, E.RAISE, 0, E.CALL):
    for f in forward, lines, Forward.method: mon.set_local_events(T, f.__code__, events)
    use(); use(); use()
    show(events)
mon.set_events(T, E.RAISE)
use(); use()
show('and all functions')
for f in forward, lines, Forward.method: mon.set_local_events(T, f.__code__, 0)
use(); use()
show('all functions')
stop()
`},
		{"changed in the callee and the caller", `
start()
def turn(events): mon.set_events(T, events)
names[turn.__code__] = 'turn'
def caller():
    for events in (E.RAISE, E.PY_START, E.RAISE, E.LINE, E.RAISE):
        for i in range(3):
            simple(i); star(i); C(i); default(i, c=1)
        turn(events)
        simple(1); star(1); C(1); default(1, c=1)
        mon.set_events(T, E.RAISE if events != E.RAISE else E.PY_START)
        simple(2); star(2); C(2); default(2, c=1)
        show(events)
caller(); caller()
stop()
`},
		{"changed in another thread", `
start()
go, done = threading.Semaphore(0), threading.Semaphore(0)
wanted = []
def other():
    while True:
        go.acquire()
        if not wanted: break
        mon.set_events(T, wanted.pop())
        done.release()
t = threading.Thread(target=other); t.start()
for events in (E.RAISE, E.PY_START, E.RAISE, E.LINE, 0, E.PY_START, E.RAISE):
    for i in range(5): simple(i); star(i); C(i); default(i, c=1)
    show('before')
    wanted.append(events); go.release(); done.acquire()
    simple(1); star(1); C(1); default(1, c=1); calls()
    show(events)
go.release(); t.join()
stop()
`},
		{"settrace and setprofile", `
start()
def tracer(frame, event, arg):
    if frame.f_code in names: seen.append((event, names[frame.f_code], frame.f_lineno))
    return tracer
def profiler(frame, event, arg):
    if frame.f_code in names: seen.append(('profile', event, names[frame.f_code]))
mon.set_events(T, E.RAISE)
for i in range(3): calls()
show('raise')
for i in range(2):
    sys.settrace(tracer); calls(); calls(); sys.settrace(None)
    show('trace')
    calls(); calls()
    show('no trace')
    sys.setprofile(profiler); calls(); calls(); sys.setprofile(None)
    show('profile')
    calls(); calls()
    show('no profile')
    sys.setprofile(profiler); sys.settrace(tracer); calls(); sys.setprofile(None); calls(); sys.settrace(None)
    show('both')
    calls()
stop()
sys.settrace(tracer); calls(); sys.settrace(None)
show('trace alone')
`},
		{"two tools", `
start()
mon.use_tool_id(3, 'second')
mon.register_callback(3, E.PY_START, callback('second PY_START', mon.DISABLE))
mon.register_callback(3, E.LINE, callback('second LINE', mon.DISABLE))
mon.set_events(T, E.RAISE)
for i in range(3): calls()
show('raise')
for events in (E.PY_START, E.LINE, E.PY_START | E.LINE):
    mon.set_events(3, events)
    calls(); calls(); calls()
    show(events)
    mon.set_events(T, E.PY_START)
    calls(); calls()
    show('and the first')
    mon.set_events(T, E.RAISE)
    calls(); calls()
    show('without the first')
mon.free_tool_id(3)
stop()
`},
		{"a frame ends in the middle of an event", `
start()
for name in ('JUMP', 'BRANCH_LEFT', 'BRANCH_RIGHT'):
    mon.register_callback(T, getattr(E, name), callback(name))
mon.register_callback(T, E.INSTRUCTION, lambda *args: None) # orochi has other instructions
class Bad:
    def __lt__(self, other): raise ValueError
    def __gt__(self, other): raise ValueError
def chain(a, b, c):
    if a < b < c: return 1
    return 2
def last(a, b, c):
    if a < b < c: return 1
    return 2
def drop(f):
    f()
def after(a):
    simple(a)
    simple(a)
    for i in range(2): b = a
    return a
for f in chain, last, drop, after: names[f.__code__] = f.__name__
def attempt(f, *args):
    try: f(*args)
    except (ValueError, KeyError): pass
for events in (E.JUMP, E.INSTRUCTION, E.JUMP | E.INSTRUCTION, E.JUMP | E.LINE, E.JUMP | E.BRANCH_LEFT | E.BRANCH_RIGHT):
    mon.set_events(T, events)
    for i in range(4):
        attempt(chain, Bad(), 1, 2); attempt(after, 1); after(2)
        attempt(chain, 1, Bad(), 2); attempt(last, 1, 2, 3); after(3)
        attempt(chain, 1, 2, Bad()); attempt(last, 1, 2, 3); after(3)
        attempt(drop, raises); attempt(after, 1); after(4)
        show((events, i))
stop()
`},
		{"recursion", `
start()
mon.set_events(T, E.RAISE)
import gc
gc.collect() # the callbacks of the import system's weak references run now
depths = []
def deep(n):
    depths.append(n)
    deep(n + 1)
def star_deep(*args):
    depths.append(args[0])
    star_deep(args[0] + 1)
sys.setrecursionlimit(300)
for f in (deep, star_deep, deep):
    depths.clear()
    try: f(0)
    except RecursionError as e: print(type(e).__name__, e)
    print(depths[-1])
stop()
`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			checkSameAsCPython(t, monitoringEntryCalls+test.src+"print('end')\n")
		})
	}
}
