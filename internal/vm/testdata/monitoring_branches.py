# Tool 1 has some events from the start. Tool 2 gets the events of the branches while
# an instruction that branches runs Python code, or tool 1 loses its own there.
import sys
M = sys.monitoring; E = M.events
M.use_tool_id(1, 'a'); M.use_tool_id(2, 'b')
log = []
when = 0
act = None
def hit():
    global when
    when -= 1
    if when == 0: act()
class It:
    def __init__(self, n): self.n = n
    def __iter__(self): return self
    def __next__(self):
        self.n -= 1
        hit()
        if self.n < 0: raise StopIteration
        return self.n
class B:
    def __init__(self, v): self.v = v
    def __bool__(self): hit(); return self.v
    def __lt__(self, o): hit(); return self.v < o
def g(n):
    for i in range(n):
        hit()
        yield i
    hit()
def gv(n):
    for i in range(n):
        hit()
        yield i
    hit()
    return n
def f_next():
    for x in It(3):
        y = x
def f_gen():
    for x in g(3):
        y = x
def f_genv():
    for x in gv(3):
        y = x
def f_from():
    def d(): yield from gv(3)
    for x in d(): y = x
def f_genexp():
    for x in (hit() for _ in range(3)):
        y = x
def f_all(): return all(not hit() for _ in range(3))
def f_comp(): return [x for x in It(3) if B(x)]
def f_one():
    for x in It(3): y = x
def f_two():
    for x in It(3): pass
def f_bool():
    if B(True): x = 1
    if B(False): x = 2
    if not B(True): x = 3
    if not B(False): x = 4
    return x
def f_while():
    n = 3
    while B(n > 0): n -= 1
def f_and(): return 1 if B(1) and B(0) or B(1) else 2
def f_lt():
    if B(1) < 2: x = 1
    if B(3) < 2: x = 2
def f_chain():
    if 0 < B(1) < 2: x = 1
def f_match():
    match [B(1)]:
        case [x] if x: return 1
    return 2
def f_assert(): assert B(1)
def f_break():
    for x in It(4):
        if B(x == 1): break
    else: y = 1
    while B(1):
        if B(1): break
funcs = [f_next, f_gen, f_genv, f_from, f_genexp, f_all, f_comp, f_one, f_two, f_bool, f_while, f_and, f_lt, f_chain, f_match, f_assert, f_break]
codes = {f.__code__: f.__name__ for f in funcs} | {g.__code__: 'g', gv.__code__: 'gv'}
names = 'BRANCH_LEFT BRANCH_RIGHT JUMP STOP_ITERATION LINE'.split()
def cb(tool, name, dis=False):
    def c(code, at, *a):
        n = codes.get(code)
        if n:
            if name == 'LINE': log.append(f'{tool}L{at - code.co_firstlineno}')
            else: log.append(f'{tool}{name}:{n}:{[p[0] for i, p in enumerate(code.co_positions()) if i == at // 2][0] - code.co_firstlineno}')
        if dis: return M.DISABLE
    return c
SETS = {'none': 0, 'line': E.LINE, 'instr': E.INSTRUCTION, 'both': E.LINE | E.INSTRUCTION, 'left': E.BRANCH_LEFT, 'right': E.BRANCH_RIGHT, 'stop': E.STOP_ITERATION, 'jump': E.JUMP, 'pystart': E.PY_START, 'all': E.LINE | E.INSTRUCTION | E.BRANCH_LEFT | E.BRANCH_RIGHT | E.STOP_ITERATION | E.JUMP}
M.register_callback(1, E.INSTRUCTION, lambda c, o: None)
M.register_callback(1, E.PY_START, lambda c, o: None)
ON2 = E.BRANCH_LEFT | E.BRANCH_RIGHT | E.STOP_ITERATION | E.JUMP | E.LINE
def on(): M.set_events(2, on2)
def off(): M.set_events(1, 0)
def on_off(): M.set_events(2, on2); M.set_events(1, 0)
def restart(): M.restart_events()
def on_local():
    for f in funcs: M.set_local_events(2, f.__code__, E.BRANCH_LEFT | E.BRANCH_RIGHT)
for dis in (False, True):
    for n in names:
        for t in (1, 2): M.register_callback(t, getattr(E, n), cb(t, n, dis))
    for sname, s in SETS.items():
        # orochi: a generator that a FOR_ITER with LINE or INSTRUCTION events runs has a
        # STOP_ITERATION for a tool that begins in there.
        on2 = ON2 & ~E.STOP_ITERATION if s & (E.LINE | E.INSTRUCTION) else ON2
        for a in (on, off, on_off, restart, on_local):
            for f in funcs:
                for k in range(1, 8):
                    M.restart_events()
                    log.clear(); when = k; act = a
                    M.set_events(1, s)
                    try: r = f()
                    except Exception as e: r = type(e).__name__
                    M.set_events(1, 0); M.set_events(2, 0)
                    if a is on_local:
                        for q in funcs: M.set_local_events(2, q.__code__, 0)
                    done = when > 0
                    when = 0
                    print(dis, sname, a.__name__, f.__name__, k, *log)
                    if done: break
