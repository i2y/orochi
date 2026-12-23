# A loop that unpacks its items, whose iterator turns a tool on or off: the end of the
# loop is reported to the tools that have the events then.
import sys
M = sys.monitoring; E = M.events
M.use_tool_id(1, 'a'); log = []; when = 0
class It:
    def __init__(self, n, stop=StopIteration): self.n, self.stop = n, stop
    def __iter__(self): return self
    def __next__(self):
        global when
        when -= 1
        if when == 0: M.set_events(1, now)
        self.n -= 1
        if self.n < 0: raise self.stop
        return self.n
def pairs(n, *stop):
    r = 0
    for a, b in zip(It(n), It(n + 1, *stop)):
        r += a * b
    return r
def numbers(n, *stop):
    r = 0
    for a, b in enumerate(It(n, *stop)):
        r += a * b
    return r
def nested(n, *stop):
    r = []
    for a, b in zip(It(2), It(2)):
        for c, d in enumerate(It(n)): r.append((a, b, c, d))
    return len(r)
codes = [f.__code__ for f in (pairs, numbers, nested)]
def cb(name):
    def g(code, at, *args):
        if code in codes:
            log.append(f'{name}:{at}>{args[0]}' if name[:6] == 'BRANCH' else name)
    return g
for n in 'BRANCH_LEFT BRANCH_RIGHT RAISE STOP_ITERATION'.split(): M.register_callback(1, getattr(E, n), cb(n))
M.register_callback(1, E.LINE, lambda code, line: code in codes and log.append(f'LINE:{line}'))
B = E.BRANCH_LEFT | E.BRANCH_RIGHT
for before in 0, B, E.LINE, E.LINE | B:
    for now in B, E.LINE, B | E.RAISE, B | E.LINE | E.STOP_ITERATION, 0:
        for f in pairs, numbers, nested:
            for stop in (), (ValueError,):
                for k in range(1, 9):
                    log.clear(); when = k; M.set_events(1, before)
                    try: r = f(2, *stop)
                    except ValueError as e: r = 'ValueError'
                    M.set_events(1, 0); when = 0
                    print(before, now, f.__name__, *stop, k, r, *log)
