# LOAD_SUPER_ATTR calls super under CALL events, and is specialized again after they
# are disabled: the CALL that follows has another callable then.
import sys
M = sys.monitoring; E = M.events
M.use_tool_id(1, 'a')
log = []
class A:
    def m(self, x): return x
    @property
    def p(self): return 1
class C(A, dict):
    def m(self, x): return super().m(x)
    def g(self, k): return super().get(k)
    def n(self): return super().__len__()
    def q(self): return super().p + super(C, self).m(2)
    def __init__(self): super().__init__(a=1)
codes = {getattr(C, n).__code__ for n in 'mgnq'} | {C.__init__.__code__}
def cb(name, which):
    def f(code, at, *a):
        if code not in codes: return M.DISABLE
        log.append(f'{name}:{code.co_name}:' + ','.join(type(x).__name__ if not isinstance(x, int) else '#' for x in a))
        if which(name, sum(l[0] != 'I' for l in log)): return M.DISABLE
    return f
NAMES = 'CALL INSTRUCTION LINE PY_START'.split()
def run():
    c = C(); return c.m(1), c.g('a'), c.n(), c.q()
for evs in (['CALL'], ['CALL', 'LINE'], ['CALL', 'INSTRUCTION'], ['CALL', 'INSTRUCTION', 'LINE'], ['LINE'], ['PY_START', 'CALL']):
    for wn, which in {'never': lambda n, k: 0, 'always': lambda n, k: 1, 'call': lambda n, k: n == 'CALL', 'third': lambda n, k: k % 3 == 0 and n != 'INSTRUCTION', 'second': lambda n, k: k % 2 == 0 and n != 'INSTRUCTION', 'instr': lambda n, k: n == 'INSTRUCTION'}.items():
        for n in NAMES: M.register_callback(1, getattr(E, n), cb(n, which))
        M.restart_events(); s = 0
        for e in evs: s |= getattr(E, e)
        for warm in (0, 5):
            for _ in range(warm): run()
            M.set_events(1, s)
            for k in range(6):
                log.clear()
                r = run()
                print(evs, wn, warm, k, r, *[l for l in log if not l.startswith('INSTRUCTION')])
            M.set_events(1, 0)
