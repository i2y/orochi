# A FOR_ITER over a generator whose events change between two of its steps. One that
# has lost its last event (by DISABLE, or since the tool has other events now) runs
# once as the general operation: a RAISE event for a StopIteration with a value then,
# and no STOP_ITERATION.
import sys
M = sys.monitoring; E = M.events
M.use_tool_id(1, 'a'); M.use_tool_id(2, 'b'); log = []; plan = {}; count = 0
def tick():
    global count
    count += 1
    if count in plan: plan[count]()
def genv(n):
    yield from range(n)
    return 5
def body(k):
    for w in range(k):
        for a in genv(2):
            tick()
def line(k):
    for w in range(k):
        for a in genv(2): tick()
def inner(k):
    for w in range(k):
        for a in genv(2):
            for b in genv(1):
                tick()
def comp(k):
    for w in range(k):
        x = [tick() for a in genv(2)]
ns = {'genv': genv, 'tick': tick}  # a loop so long that its FOR_ITER has an EXTENDED_ARG
exec('def long(k):\n for w in range(k):\n  for a in genv(2):\n   tick()\n   x = a\n   if a < 0:\n' + '    x = x + a * 2\n' * 60, ns)
long = ns['long']
funcs = [body, line, inner, comp, long]
codes = [f.__code__ for f in funcs]
def cb(tool, name, dis):
    def g(code, at, *a):
        if code in codes:
            log.append(f'{tool}{name}' + (str(at - code.co_firstlineno) if name == 'LINE' else ''))
            if dis: return M.DISABLE
    return g
N = 'BRANCH_LEFT BRANCH_RIGHT STOP_ITERATION RAISE JUMP LINE INSTRUCTION'.split()
for c in codes:  # the arrays of two tools, which a code object gets once
    for t in 1, 2: M.set_local_events(t, c, E.LINE | E.BRANCH_LEFT)
    for t in 1, 2: M.set_local_events(t, c, 0)
def mask(names): return sum(getattr(E, n) for n in names.split())
R = 'RAISE STOP_ITERATION'
changes = {
    'more': lambda c: M.set_events(1, mask(R + ' BRANCH_LEFT JUMP')),
    'less': lambda c: M.set_events(1, mask(R)),
    'line': lambda c: M.set_events(1, mask(R + ' LINE')),
    'other': lambda c: M.set_events(2, mask('PY_RETURN JUMP')),
    'other-left': lambda c: M.set_events(2, mask('BRANCH_LEFT')),
    'other-off': lambda c: M.set_events(2, 0),
    'local': lambda c: M.set_local_events(1, c, mask('BRANCH_LEFT')),
    'local-off': lambda c: M.set_local_events(1, c, 0),
    'restart': lambda c: M.restart_events(),
}
plans = [(a,) for a in changes] + [('less', 'more'), ('more', 'less'), ('line', 'less'), ('other-left', 'other-off'), ('local', 'local-off'), ('other', 'less')]
for f in funcs: f(4)
for first in 'BRANCH_LEFT', 'LINE', 'LINE BRANCH_LEFT', 'INSTRUCTION', '':
    for dis in '', 'BRANCH_LEFT', 'LINE', 'LINE BRANCH_LEFT', 'INSTRUCTION':
        if not set(dis.split()) <= set(first.split()): continue
        for p in plans:
            for at in 1, 2, 3:
                for f in funcs:
                    M.set_events(1, 0); M.set_events(2, 0); M.restart_events()
                    for n in N:
                        for t in 1, 2: M.register_callback(t, getattr(E, n), cb(t, n, t == 1 and n in dis.split()))
                    log.clear(); count = 0
                    plan = {at + i: (lambda c=changes[k]: c(f.__code__)) for i, k in enumerate(p)}
                    M.set_events(1, mask(first + ' ' + R)); f(4)
                    M.set_events(1, mask(R)); f(2)
                    M.set_events(1, 0); M.set_events(2, 0); M.set_local_events(1, f.__code__, 0); plan = {}; f(2)
                    print(first, '/', dis, '/', *p, at, f.__name__, *[n for n in log if n[1:] != 'INSTRUCTION'])
