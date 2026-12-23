# The end of a generator in a for loop. A FOR_ITER that has no event of its own runs
# the generator's frame, and any other one calls the generator: it has a RAISE event
# then for a StopIteration with a value.
import sys
M = sys.monitoring; E = M.events
M.use_tool_id(1, 'a'); log = []
def h(v): return v
def genv(n):
    yield from range(n)
    return h(5)
def gen(n):
    for i in range(n): yield i
def one(k):
    w = k
    while w:
        w -= 1
        for a in genv(2): pass
def two(k):
    w = k
    while w:
        w -= 1
        for a in genv(2):
            b = a
def none(k):
    for w in range(k):
        for a in gen(2):
            b = a
def comp(k):
    for w in range(k):
        x = [a for a in genv(2)]
funcs = [one, two, none, comp]
codes = [f.__code__ for f in funcs]
def cb(name, dis):
    def g(code, at, *a):
        if code in codes:
            log.append(name + (str(at - code.co_firstlineno) if name == 'LINE' else ''))
            if dis: return M.DISABLE
    return g
N = 'BRANCH_LEFT BRANCH_RIGHT STOP_ITERATION RAISE JUMP LINE INSTRUCTION'.split()
for f in funcs: f(4)
for evs in ('BRANCH_LEFT', 'BRANCH_LEFT STOP_ITERATION', 'BRANCH_LEFT BRANCH_RIGHT', 'BRANCH_RIGHT STOP_ITERATION', 'LINE BRANCH_LEFT', 'LINE BRANCH_LEFT BRANCH_RIGHT STOP_ITERATION', 'BRANCH_LEFT INSTRUCTION'):
    for dis in ('', 'BRANCH_LEFT', 'BRANCH_LEFT BRANCH_RIGHT', 'BRANCH_LEFT STOP_ITERATION', 'BRANCH_RIGHT', 'LINE', 'LINE BRANCH_LEFT', 'BRANCH_LEFT INSTRUCTION'):
        for f in funcs:
            for raises in E.RAISE, 0:
                M.set_events(1, 0); M.restart_events()
                for n in N: M.register_callback(1, getattr(E, n), cb(n, n in dis.split()))
                log.clear(); M.set_events(1, sum(getattr(E, e) for e in evs.split()) | raises); f(6)
                M.set_events(1, 0); f(4)
                print(evs, '/', dis, f.__name__, raises, *[n for n in log if n != 'INSTRUCTION'])
