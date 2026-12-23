# A tool that begins in the generator of a loop: the end of the generator is a RAISE for
# a loop that CPython had not specialized when it called the generator, or else a STOP_ITERATION.
import sys
M = sys.monitoring; E = M.events
M.use_tool_id(1, 'a'); M.use_tool_id(2, 'b'); log = []; off = 0
def items(n, value):
    for i in range(n): yield i
    M.set_events(2, second)
    return value
def one(n, value):
    s = 0
    for i in items(n, value): s += i
    return s
def two(n, value):
    s = 0
    for i in items(n, value):
        s += i
    return s
def genexp(n, value): return sum(i for i in items(n, value))
def nested(n, value): return [[j for j in items(n, value)] for i in range(2)]
def chain(n, value):
    def g(): return (yield from items(n, value))
    return [i for i in g()]
funcs = one, two, genexp, nested, chain
def cb(tool, name):
    def g(code, *args):
        if code.co_filename == cb.__code__.co_filename and code.co_name[0] != '<' and code is not items.__code__ and code.co_name not in ('run', 'g', 'cb'):
            log.append(f'{tool}{name}')
        if tool == 1 and off: return M.DISABLE
    return g
for t in 1, 2:
    for n in 'LINE INSTRUCTION BRANCH_LEFT BRANCH_RIGHT RAISE STOP_ITERATION'.split():
        if t == 1 and n == 'RAISE': continue
        if n == 'INSTRUCTION': M.register_callback(t, E.INSTRUCTION, lambda *a: M.DISABLE if off else None)
        else: M.register_callback(t, getattr(E, n), cb(t, n))
S = E.STOP_ITERATION; R = E.RAISE; B = E.BRANCH_LEFT | E.BRANCH_RIGHT
second = 0  # each loop has run before: a tool does not see how CPython runs one for the first time
for f in funcs:
    for i in range(3): f(3, None)
for off in 0, 1:
    for first in 0, E.LINE, E.INSTRUCTION, B, E.LINE | B, E.BRANCH_RIGHT:
        for second in S, S | R, R, S | R | B, S | R | E.LINE:
            for f in funcs:
                for value in None, 5:
                    log.clear(); M.restart_events(); M.set_events(1, first)
                    r = [f(n, value) for n in (0, 1, 2, 2)]
                    M.set_events(1, 0); M.set_events(2, 0)
                    print(off, first, second, f.__name__, value, r, *log)
