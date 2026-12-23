# The LINE events at every way to the start of a line: tools that begin, end and
# restart in the calls of a statement, in the callbacks of the other events and in
# suspended generators, and assignments to f_lineno.
import sys, warnings
warnings.simplefilter('ignore')
M = sys.monitoring; E = M.events; D = M.DISABLE
log = []
hooks = {}
def hook(name):
    f = hooks.get(name)
    if f: f()
class It:
    def __init__(self, xs): self.xs = list(xs)
    def __iter__(self): hook('iter'); return self
    def __next__(self):
        hook('next')
        if not self.xs: raise StopIteration
        return self.xs.pop(0)
class B:
    def __init__(self, v): self.v = v
    def __bool__(self): hook('bool'); return self.v
    def __lt__(self, o): hook('lt'); return self.v
def body(): hook('body')
def gen(xs):
    for x in xs: hook('gen'); yield x
def plain(n):
    for i in It(range(n)):
        body()
        x = i
    return n
def oneline(n):
    for i in It(range(n)): body()
    while n: n -= 1; body()
    for i in range(3): body(); body()
    return n
def nested(n):
    for i in It(range(n)):
        for j in It(range(2)):
            if B(i): continue
            body()
        if B(j): body()
        else: body(); continue
        body()
    return n
def overgen(n):
    for i in gen(range(n)): body()
    for i in gen(range(n)):
        body()
    for i in range(2):
        for j in gen(range(n)): pass
    return n
def whiles(n):
    while B(n > 0):
        n -= 1
        body()
        if B(n == 1): continue
        body()
    while (B(n < 3) and
           B(n != 7)):
        n += 1
    while B(n < 9) < 3 and n < 6: n += 1
    return n
def ternary(n):
    x = body() if B(n) else body()
    x = (body()
         if B(n) else
         body())
    y = B(n) and body() or body()
    if B(n) and B(0): body()
    elif B(n) or B(n): body(); body()
    z = [body() for i in range(n) if B(i)]
    z = [body()
         for i in It(range(n))
         if B(i)]
    return x
def tries(n):
    for i in It(range(n)):
        try: body(); 1 / (i - 1); body()
        except ZeroDivisionError: body()
        finally: body()
    for i in It(range(n)):
        try:
            body()
            if i == 1: raise KeyError
        except KeyError:
            body()
            continue
        body()
    with memoryview(b'x') as m: body()
    return n
def suspended(n):
    for i in (yield 1): body()
    for i in (yield 2):
        body()
    for i in It((yield 3)): x = yield i
    for i in It((yield from gen(range(2))) or ()):
        x = yield i
    while (yield 4): pass
    while (yield 5):
        body()
    for i in range(2): yield i
    for i in range(2):
        yield i
    try: yield 6
    except KeyError: body()
    for i in [(yield 7), (yield 8)]: body()
    return n
class Aw:
    def __init__(self, v): self.v = v
    def __await__(self):
        hook('gen')
        return (yield self.v)
async def acoro(n):
    for i in await Aw(1): body()
    for i in await Aw(2):
        body()
    while await Aw(4): pass
    async for x in ait(2): body()
    async for x in ait(2):
        body()
        if x: continue
        await Aw(5)
    return [i async for i in ait(await Aw(3) and 2)]
async def ait(n):
    for i in range(n): yield i
SEND = {1: (1, 2), 2: (1, 2), 3: (1, 2)}
def drive(g):
    r = []
    left = {4: 2, 5: 2}
    try:
        v = None
        while 1:
            x = g.send(v)
            r.append(x)
            hook('driver')
            if x == 6: v = None; r.append(g.throw(KeyError)); v = 1; continue
            if x in left: left[x] -= 1; v = left[x] >= 0; continue
            v = SEND.get(x)
    except StopIteration as e: r.append(e.value)
    except TypeError as e: r.append(str(e))
    return r
def susp(n): return drive(suspended(n))
def coro(n): return drive(acoro(n))
def recurse(n):
    if n:
        for i in recurse(n - 1): body()
        for i in recurse(n - 1):
            body()
    return range(n)
FS = {plain: plain, oneline: oneline, nested: nested, overgen: overgen, whiles: whiles, ternary: ternary, tries: tries, susp: suspended, coro: acoro, recurse: recurse}
codes = {f.__code__: f.__name__ for f in FS.values()} | {gen.__code__: 'gen', ait.__code__: 'ait'}
first = {c: c.co_firstlineno for c in codes}
rets = {'none': lambda line: None, 'disable': lambda line: D, 'some': lambda line: D if line % 2 else None}
def cb(name, ret):
    def f(code, *a):
        if code in codes:
            line = a[0] if name == 'LINE' else sys._getframe(1).f_lineno
            log.append((name[0] if name == 'LINE' else name, codes[code][:2], line and line - first[code]))
            return ret(line or 0) if name in ('LINE', 'BRANCH_LEFT', 'BRANCH_RIGHT', 'JUMP') else None
    return f
def register(tool, ret, names=('LINE', 'BRANCH_LEFT', 'BRANCH_RIGHT', 'PY_RESUME', 'PY_START', 'EXCEPTION_HANDLED', 'RAISE')):
    for n in names: M.register_callback(tool, getattr(E, n), cb(n, ret))
def off():
    hooks.clear()
    sys.settrace(None)
    for t in 1, 2:
        M.set_events(t, 0)
        for c in codes: M.set_local_events(t, c, 0)
    M.restart_events()
def run(f, *a):
    try: return f(*a)
    except BaseException as e: return type(e).__name__
def out(*what):
    print(*what, *(' '.join(map(str, l)) for l in log), sep=' | ')
    log.clear()
M.use_tool_id(1, 'one'); M.use_tool_id(2, 'two')
def tracer(frame, event, arg):
    if frame.f_code in codes:
        log.append(('t' + event[0], codes[frame.f_code][:2], frame.f_lineno - first[frame.f_code]))
        return tracer
def trace_on():
    f = sys._getframe(1)
    while f:
        if f.f_code in codes: f.f_trace = tracer
        f = f.f_back
    sys.settrace(tracer)
actions = {
    'line': lambda: M.set_events(1, E.LINE),
    'local': lambda: [M.set_local_events(1, c, E.LINE) for c in codes],
    'branch': lambda: M.set_events(1, E.LINE | E.BRANCH_LEFT),
    'flip': lambda: M.set_events(1, E.LINE if not M.get_events(1) else 0),
    'restart': lambda: (M.set_events(1, E.LINE), M.restart_events()),
    'two': lambda: (M.set_events(1, E.LINE), M.set_events(2, E.LINE | E.RAISE if not M.get_events(2) else 0)),
    'trace': trace_on,
}
# a tool that comes on, goes off or starts again at one place of the running code
for f in FS:
    for place in 'iter', 'next', 'body', 'bool', 'lt', 'gen', 'driver':
        for name, act in actions.items():
            for ret in rets:
                if ret != 'none' and name not in ('restart', 'local'): continue
                for at in 1, 2, 4:
                    register(1, rets[ret]); register(2, rets['none'], ('LINE', 'RAISE'))
                    n = 0
                    def h():
                        global n
                        n += 1
                        if n == at or name in ('flip', 'restart') and n > at: act()
                    hooks[place] = h
                    r = run(f, 3)
                    off()
                    if n < at: log.clear(); break
                    out(f.__name__, place, name, ret, at, r)
# from the callback of another event
for f in FS:
    for ev in 'PY_START', 'PY_RESUME', 'EXCEPTION_HANDLED', 'RAISE', 'BRANCH_LEFT', 'BRANCH_RIGHT', 'JUMP', 'PY_YIELD', 'STOP_ITERATION', 'CALL', 'C_RETURN':
        for local in 0, 1:
            for at in 1, 3:
                register(1, rets['none']); n = 0
                def begin(code, *a):
                    global n
                    if code not in codes: return
                    n += 1
                    if n == at: M.set_local_events(1, code, E.LINE) if local else M.set_events(1, E.LINE)
                M.register_callback(2, getattr(E, ev), begin)
                M.set_events(2, getattr(E, ev) | (E.CALL | E.C_RAISE if ev == 'C_RETURN' else 0))
                r = run(f, 3)
                off(); M.register_callback(2, getattr(E, ev), None)
                if n < at: log.clear(); break
                out(f.__name__, 'from', ev, local, at, r)
# frame.f_lineno assigned in the callback of a line, for each line and target
def jumps(f, code, monitoring, at, target):
    n = 0
    done = None
    def jump(frame):
        nonlocal n, done
        n += 1
        if n == at:
            try: frame.f_lineno = first[code] + target; done = 'jumped'
            except ValueError: done = 'refused'
    if monitoring:
        def line(c, l):
            if c is code:
                log.append((l - first[code],))
                if done is None: jump(sys._getframe(1))
        M.register_callback(1, E.LINE, line); M.set_events(1, E.LINE)
    else:
        def tr(frame, event, arg):
            if frame.f_code is code:
                if event == 'line':
                    log.append((frame.f_lineno - first[code],))
                    if done is None: jump(frame)
                return tr
        sys.settrace(tr)
    try: r = run(f, 2)
    finally: off()
    return done, r
for f, lines in (plain, 4), (oneline, 4), (nested, 8), (whiles, 9), (tries, 12), (susp, 8):
    code = FS[f].__code__
    for mon in 0, 1:
        for at in 1, 2, 3, 4, 6, 9:
            for target in range(1, lines + 1):
                done, r = jumps(f, code, mon, at, target)
                if done is None: log.clear(); break
                if done == 'refused': log.clear(); continue
                out(f.__name__, 'jump', mon, at, target, len(r) if type(r) in (list, tuple, range) else r)
# DISABLE while an outer frame of the same code waits between the edge and the start, and events that start again there
for ret in rets:
    for again in 0, 1, 2, 3:
        for ev in E.LINE, E.LINE | E.BRANCH_LEFT | E.BRANCH_RIGHT:
            register(1, rets[ret]); n = 0
            def h():
                global n
                n += 1
                if again and n % again == 0: M.restart_events()
            hooks['body'] = h
            M.set_events(1, ev); r = run(recurse, 3); off()
            out('recurse', ret, again, ev == E.LINE, r)
