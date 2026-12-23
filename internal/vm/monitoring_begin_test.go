package vm

import "testing"

// TestToolBeginsInsideOperator sets a trace function or the events of a tool,
// or takes them away, inside a method that an instruction calls. That replaces
// the instructions of the code while one of them runs: its result, or the
// branch that it takes, must stay the one of the operation that was started.
func TestToolBeginsInsideOperator(t *testing.T) {
	checkSameAsCPython(t, `
import sys
M = sys.monitoring
E = M.events
ALL = E.LINE | E.PY_START | E.PY_RETURN | E.INSTRUCTION | E.JUMP | E.BRANCH_LEFT | E.BRANCH_RIGHT | E.CALL
M.use_tool_id(3, "test")
for event in E.LINE, E.PY_START, E.PY_RETURN, E.INSTRUCTION, E.JUMP, E.BRANCH_LEFT, E.BRANCH_RIGHT, E.CALL:
    M.register_callback(3, event, lambda *args: None)

def nothing():
    pass
def tracer(frame, event, arg):
    return tracer
def begin_trace():
    frame = sys._getframe(1)
    while frame is not None:
        frame.f_trace = tracer
        frame.f_trace_opcodes = True
        frame = frame.f_back
    sys.settrace(tracer)
def end_trace():
    sys.settrace(None)
def begin_events():
    M.set_events(3, ALL)
def end_events():
    M.set_events(3, 0)

class V:
    def __init__(self, hook, value):
        self.hook, self.value = hook, value
    def result(self, *what):
        self.hook()
        return (*what, self.value)
    def __contains__(self, key):
        self.hook()
        return self.value
    def __bool__(self):
        self.hook()
        return self.value
    def __eq__(self, other):
        self.hook()
        return self.value
    __ne__ = __lt__ = __eq__
    def __hash__(self):
        self.hook()
        return 7
    def __iter__(self):
        self.hook()
        return iter((1, 2, 3))
    def __format__(self, spec):
        self.hook()
        return "formatted " + spec
    def __exit__(self, *args):
        self.hook()
        return self.value
    def __enter__(self): return self.result("enter")
    def __add__(self, other): return self.result("add", other)
    def __iadd__(self, other): return self.result("iadd", other)
    def __sub__(self, other): return self.result("sub", other)
    def __neg__(self): return self.result("neg")
    def __getitem__(self, key): return self.result("item", key)
    def __getattr__(self, name): return self.result("attr", name)
    def __call__(self, *args, **kwargs): return self.result("call", args, kwargs)

def f_in(v): return 3 in v
def f_not_in(v): return 3 not in v
def f_if_in(v): return "yes" if 3 in v else "no"
def f_if_not_in(v): return "yes" if 3 not in v else "no"
def f_not(v): return not v
def f_if(v): return "yes" if v else "no"
def f_if_not(v): return "yes" if not v else "no"
def f_and(v): return (v and 5) == 5
def f_or(v): return (v or 5) == 5
def f_while(v):
    n = 0
    while v:
        n += 1
        if n == 3: break
    return n
def f_while_not(v):
    n = 0
    while not v:
        n += 1
        if n == 3: break
    return n
def f_assert(v):
    try:
        assert v
    except AssertionError:
        return "raised"
def f_eq(v): return v == 1
def f_ne(v): return v != 1
def f_if_eq(v): return "yes" if v == 1 else "no"
def f_if_ne(v): return "yes" if v != 1 else "no"
def f_if_lt(v): return "yes" if v < 1 else "no"
def f_chain(v): return 0 < 1 != v
def f_add(v): return v + 1
def f_iadd(v):
    v += 1
    return v
def f_sub(v): return v - 1
def f_neg(v): return -v
def f_item(v): return v[2]
def f_attr(v): return v.name
def f_is_none(v): return "yes" if v.name is None else "no"
def f_call(v): return v(1, 2)
def f_call_kw(v): return v(1, k=2)
def f_call_ex(v): return v(*(1, 2), **{"k": 3})
def f_iter(v): return [x for x in v]
def f_unpack(v):
    a, b, c = v
    return a, b, c
def f_unpack_star(v):
    a, *b = v
    return a, b
def f_with(v):
    with v as x: pass
    return x
def f_format(v): return f"{v:>3}"
def f_dict(v): return len({v: 1})
def f_set(v): return len({v})

wrong = 0
functions = [f for name, f in sorted(globals().items()) if name.startswith("f_")]
for f in functions:
    for value in True, False:
        want = repr(f(V(nothing, value)))
        for name, before, inside in (
                ("trace begins", nothing, begin_trace), ("trace ends", begin_trace, end_trace),
                ("events begin", nothing, begin_events), ("events end", begin_events, end_events)):
            for warm in 0, 40:
                for _ in range(warm):
                    f(V(nothing, value))
                before()
                try:
                    got = repr(f(V(inside, value)))
                finally:
                    end_trace()
                    end_events()
                if got != want:
                    wrong += 1
                    print(f.__name__, value, name, warm, "gives", got, "and not", want)
print(len(functions), "functions,", wrong, "wrong results")
`)
}

// TestToolBeginsInsideBranch gives a tool other events while an instruction that
// branches runs Python code. CPython reports a branch from the instruction after
// that one (the jump behind a TO_BOOL, or POP_ITER), where the tool has begun, and
// BRANCH_LEFT of a FOR_ITER from the FOR_ITER itself, where it has not.
func TestToolBeginsInsideBranch(t *testing.T) {
	checkSameAsCPython(t, `
import sys
M = sys.monitoring
E = M.events
M.use_tool_id(3, "test")
log = []
for name in "BRANCH_LEFT", "BRANCH_RIGHT", "STOP_ITERATION":
    M.register_callback(3, getattr(E, name), lambda code, at, *to, name=name: log.append((name, code.co_name)))
M.register_callback(3, E.LINE, lambda code, line: None)
def begin():
    M.set_events(3, now)
class B:
    def __init__(self, value):
        self.value = value
    def __bool__(self):
        begin()
        return self.value
class I:
    def __init__(self, n):
        self.n = n
    def __iter__(self):
        return self
    def __next__(self):
        self.n -= 1
        if self.n == at:
            begin()
        if self.n < 0:
            raise StopIteration
        return self.n
def yes():
    if B(True):
        return 1
def no():
    if B(False):
        return 1
def loop():
    for x in I(2):
        pass
BRANCHES = E.BRANCH_LEFT | E.BRANCH_RIGHT
for before in 0, E.LINE, E.LINE | E.INSTRUCTION, E.BRANCH_LEFT, E.BRANCH_RIGHT:
    for now in BRANCHES, E.BRANCH_RIGHT, 0:
        for f, at in (yes, 0), (no, 0), (loop, 1), (loop, 0), (loop, -1):
            log.clear()
            M.set_events(3, before)
            f()
            M.set_events(3, 0)
            print(before, now, f.__name__, at, [name for name, where in log if where == f.__name__])
`)
}
