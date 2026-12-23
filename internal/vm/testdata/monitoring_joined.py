# Instructions that run the next ones with them (a comparison and its jump, a constant
# and its use, the unpacking of a loop's items, a method and its call), with events on
# some of them, which end one by one: each keeps its events as long as it has some.
import sys
M = sys.monitoring; E = M.events
M.use_tool_id(1, 'a'); M.use_tool_id(2, 'b'); log = []
class C:
    def m(self, a): return a
    def __lt__(self, o): return again and one_more()
c = C(); again = 0
def one_more():
    global again
    again -= 1
    ints(3, 4)
    return True
def ints(a, b):
    n = 0
    if a < b: n = 1
    if a <= b:
        n = n + 1
    if a == b:
        n = 2
    if a != b: n = 3
    if a > b: n = 4
    elif a >= b:
        n = 5
    return n
def constants(a, b):
    n = 0
    if a < 3: n = 1
    if a <= 3:
        n = n + 1
    if a == 3:
        n = n - 1
    if a != 3: n = 3
    if a > 3: n = 4
    elif a >= 3:
        n = 5
    if a is None: n = 6
    if a is not b: n = 7
    return n
def loops(a, b):
    n = 0
    while n < 4:
        n += 1
        if n == a: continue
        if n > b: break
    for i, x in enumerate((a, b)):
        n = n + x
    for x, y in zip((1, 2), (3, 4)): n = x
    return n
def values(a, b):
    x = a < b
    y = a < 3 < b
    z = (a if b > 2 else
         b)
    a = b; b = x; x = a
    c.m(a)
    n = c.m(b) if x == 3 else c.m(x)
    return x, y, z
def other(a, b):
    n = 0
    if c < a:
        n = 1
    if c < 3: n = 2
    if a < b: n = 3
    return n
funcs = [ints, constants, loops, values, other]
codes = [f.__code__ for f in funcs]
off = set()
def cb(tool, name):
    def g(code, at, *to):
        if code in codes:
            if name != 'INSTRUCTION': log.append(f'{tool}{name}:{at}' + (f'>{to[0]}' if name in ('JUMP', 'BRANCH_LEFT', 'BRANCH_RIGHT') and not shifted else ''))
            if name in off and tool == 1: return M.DISABLE
    return g
N = 'LINE BRANCH_LEFT BRANCH_RIGHT JUMP CALL INSTRUCTION'.split()
for t in 1, 2:
    for n in N: M.register_callback(t, getattr(E, n), cb(t, n))
for k in codes:  # the arrays of two tools, which a code object gets once
    for t in 1, 2: M.set_local_events(t, k, E.LINE | E.BRANCH_LEFT)
    for t in 1, 2: M.set_local_events(t, k, 0)
def mask(names): return sum(getattr(E, n) for n in names.split())
def all_of(f):
    global again
    for a, b in (3, 4), (4, 3), (3, 3), (2.0, 3), (1 << 70, 4): again = 1; f(a, b)
for f in funcs: all_of(f)
B = 'BRANCH_LEFT BRANCH_RIGHT'
for on in 'LINE', B, 'LINE ' + B, 'LINE BRANCH_LEFT', 'LINE BRANCH_RIGHT', 'JUMP', 'LINE JUMP ' + B, 'LINE CALL', 'LINE INSTRUCTION ' + B:
    shifted = 'INSTRUCTION' in on  # the source of a branch is another one then
    for dis in '', 'LINE', 'BRANCH_LEFT', 'BRANCH_RIGHT', B, 'LINE BRANCH_LEFT', 'LINE BRANCH_RIGHT', 'JUMP', 'CALL', 'INSTRUCTION', 'LINE INSTRUCTION', ' '.join(N):
        if dis and not set(dis.split()) & set(on.split()): continue
        for second in 0, E.LINE, E.BRANCH_RIGHT:
            off = set(dis.split())
            for f in funcs:
                log.clear(); M.restart_events()
                M.set_events(1, mask(on)); M.set_events(2, second)
                all_of(f); log.append('|'); all_of(f)
                M.set_events(2, 0); log.append('|'); all_of(f)
                M.set_events(1, 0); all_of(f)
                if shifted: print(on, '/', dis, second, f.__name__, *[n.split(':')[0] for n in log])
                else: print(on, '/', dis, second, f.__name__, *log)
