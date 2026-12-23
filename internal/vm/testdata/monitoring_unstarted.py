# Generators, coroutines and functions whose first frame is made while a tool has events
# and which start when it has none, or the other way round: they run, and the loops in
# them have the events of a loop that has or has not run before.
import itertools, sys
M = sys.monitoring; E = M.events
M.use_tool_id(1, 'a'); log = []
NAMES = 'LINE RAISE STOP_ITERATION PY_START PY_RETURN'.split()
def cb(name):
    def g(code, *args):
        if code.co_filename == '<unstarted>': log.append(f'{name}:{code.co_name}' + (f':{args[0]}' if name == 'LINE' else ''))
    return g
for n in NAMES: M.register_callback(1, getattr(E, n), cb(n))
SOURCE = '''
def items(n):
    for i in range(n): yield i
    return n
class C:
    x = 1
def loop(c):
    n = 0
    for i in items(2):
        n += len([c.x, i])
    for i in items(1):
        n += c.x
    return n
def gen(c):
    for i in items(2):
        yield len([c.x, i])
    return c.x
async def coro(c):
    for i in items(2):
        c.x += len([i])
    return c.x
async def agen(c):
    for i in items(2):
        yield len([c.x, i])
'''
def new():
    d = {}; exec(compile(SOURCE, '<unstarted>', 'exec'), d); return d
def rest(g):
    r = []
    if hasattr(g, 'asend'):
        async def all_of(xs): return [x async for x in xs]
        g = all_of(g)
    try:
        while 1: r.append(g.send(None))
    except StopIteration as e: r.append(e.value)
    return r
def run(d, name, middle=lambda: None):
    f = d[name]; c = d['C']()
    if name == 'loop': middle(); return f(c)
    g = f(c); middle(); return rest(g)
def on(d, name, local):
    s = lines | E.STOP_ITERATION
    if local: M.set_events(1, E.RAISE); M.set_local_events(1, d[name].__code__, s)
    else: M.set_events(1, s | E.RAISE)
def off(d, name, local):
    if local: M.set_local_events(1, d[name].__code__, 0)
    M.set_events(1, 0)
for lines, local, name, way in itertools.product((E.LINE, 0), (0, 1), ('loop', 'gen', 'coro', 'agen'), range(6)):
    d = new(); log.clear()
    begin = lambda: on(d, name, local); end = lambda: off(d, name, local)
    if way == 0: begin(); r = run(d, name, end)
    elif way == 1: r = run(d, name, begin)
    elif way == 2: begin(); r = run(d, name, lambda: (end(), begin()))
    elif way == 3: begin(); end(); r = run(d, name, begin)
    elif way == 4: begin(); r = run(d, name, end), run(d, name, begin)
    else: r = run(d, name), run(d, name); begin(); r += run(d, name),
    log.append('|'); begin(); r = r, run(d, name); end()
    print(lines, local, name, way, r, *log)
