# The first event of a function after a wait in which set_local_events has changed its
# events. CPython instruments the code at once, whether the function waits in a call or
# in a greenlet, so the output is that of a CPython without greenlet, where wait() is a
# call.
import sys
try:
    import greenlet
except ImportError:
    greenlet = None
M = sys.monitoring; E = M.events
M.use_tool_id(3, 'a'); events = []
def drop(wait):
    wait()
    x = 2
    return x
def keep(wait):
    x = wait(); y = 2
    return y
def both(wait):
    a = [wait(), 1]
    if a[1]: wait()
    return a
def cb(name):
    return lambda code, *args: events.append(name + (str(args[0] - code.co_firstlineno) if name == 'L' else str(args[0]) if name == 'I' else ''))
M.register_callback(3, E.LINE, cb('L')); M.register_callback(3, E.INSTRUCTION, cb('I')); M.register_callback(3, E.PY_RETURN, cb('R'))
def run(f, first, second):
    events.clear()
    def change(s): M.set_local_events(3, f.__code__, s)
    sets = [first, second, first, second]
    if greenlet:
        main = greenlet.getcurrent()
        g = greenlet.greenlet(f); g.switch(main.switch)
        while not g.dead:
            change(sets.pop(0)); events.append('|'); g.switch()
    else:
        def wait(): change(sets.pop(0)); events.append('|')
        f(wait)
    M.set_local_events(3, f.__code__, 0)
    print(f.__name__, other, first, second, *[(events[i + 1:] or ['end'])[0] for i, e in enumerate(events) if e == '|'])
L, I, R = E.LINE, E.INSTRUCTION, E.PY_RETURN
for other in 0, E.PY_UNWIND:  # a global event of the same tool, so that the version of the code is the current one
    M.set_events(3, other)
    for f in drop, keep, both:
        for first in L, I, L | I, I | R, 0:
            for second in 0, L, I: run(f, first, second)
