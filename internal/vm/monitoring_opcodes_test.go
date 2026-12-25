package vm

import "testing"

// TestOpcodeTraceEnds has frames with frame.f_trace_opcodes that go on after the trace
// function has gone: their next instruction ends the opcode events of the code, so the
// next trace function has them only where a frame gets f_trace_opcodes again, or is
// entered or resumed with it.
func TestOpcodeTraceEnds(t *testing.T) {
	t.Parallel()
	checkSameAsCPython(t, `
import sys, threading
out = []
NAMES = set()
def tracer(frame, event, arg):
    if frame.f_code.co_name in NAMES: out.append((frame.f_code.co_name, event, (frame.f_lineno or 0) - frame.f_code.co_firstlineno))
    return tracer
def on(): sys.settrace(tracer)
def off(): sys.settrace(None)
def off_on(): sys.settrace(None); sys.settrace(tracer)
def start():
    frame = sys._getframe(1); frame.f_trace = tracer
    sys.settrace(tracer); frame.f_trace_opcodes = True
def show(f, *names):
    out.clear(); NAMES.clear(); NAMES.update(names or (f.__name__,))
    try: r = f()
    except Exception as e: r = type(e).__name__
    sys.settrace(None)
    for name in sorted(NAMES):
        print(f.__name__, name, r, 'lines', [l for n, e, l in out if n == name and e == 'line'], 'opcodes', sorted({l for n, e, l in out if n == name and e == 'opcode'}),
              [e for n, e, l in out if n == name and e not in ('line', 'opcode')])

def callee():
    start()
    a = 1
    off()
    b = 2
    on()
    c = 3
    return c
show(callee)
def here():
    start()
    a = 1
    sys.settrace(None)
    b = 2
    sys.settrace(tracer)
    c = 3
    return c
show(here)
def at_once():
    start()
    a = 1
    off_on()
    b = 2
    return b
show(at_once)
def twice():
    f = sys._getframe(); start(); a = 1
    off(); b = 2
    on(); c = 3
    f.f_trace_opcodes = True
    d = 4
    off()
    e = 5
    on()
    return 6
show(twice)
def loop():
    r = 0
    for i in range(9):
        if i == 2: start()
        if i == 4: off()
        if i == 6: on()
        r += i
    return r
show(loop)
def loop_of_calls():
    steps = [on, len, start, len, off, len, on, len]
    for f in steps:
        f() if f is not len else f(steps)
    return len(steps)
show(loop_of_calls)
class Special:
    def __init__(self, f): self.f = f
    def __len__(self): self.f(); return 1
    def __bool__(self): self.f(); return True
    def __getitem__(self, i): self.f(); return i
    def __iter__(self): self.f(); yield 1; self.f()
    def __enter__(self): self.f(); return self
    def __exit__(self, *args): self.f()
    def __eq__(self, other): self.f(); return True
    def __call__(self, *args, **kw): self.f(); return args
    p = property(lambda self: self.f())
for what in ('len(o)', 'not o', 'o[1]', 'o == 1', 'o.p', 'o()', 'o(*[1], **{})', 'list(o)', '[x for x in o]', '1 if o else 2', 'o[1:2]', 'max([1], key=o)', 'f"{o[1]}{len(o)}"'):
    d = dict(on=on, off=off, start=start, Special=Special)
    exec(f'''def special():
    o = Special(off)
    start(); a = 1
    x = {what}
    y = 2
    on()
    z = 3
    with o: w = 4
    v = 5
    on()
    return a
''', d)
    print(what); show(d['special'])
def raising():
    start()
    try:
        off(); raise KeyError
    except KeyError:
        a = 1
        on()
    b = 2
    return b
show(raising)
def fails(): off(); raise ValueError
def catches():
    start()
    try: fails()
    except ValueError: on()
    b = 2
    return b
show(catches)

# Generators and coroutines, on the stack or not while nothing traces.
def gen():
    start()
    x = yield 1
    off()
    y = yield 2
    z = 3
    yield 4
def uses():
    g = gen(); next(g)
    on(); next(g)
    a = 1
    on(); next(g)
    off(); list(g)
    return a
show(uses, 'uses', 'gen')
def inner():
    start(); yield 1
    off(); on()
    x = yield 2
    off(); a = 1; on()
    x = yield 3
def outer(): yield from inner()
def delegates():
    on(); return list(outer())
show(delegates, 'delegates', 'outer', 'inner')
async def leaf():
    start(); a = 1
    off(); b = 2
    on(); return a
async def root(): return await leaf()
def coroutine():
    c = root()
    try: c.send(None)
    except StopIteration as e: return e.value
show(coroutine, 'coroutine', 'root', 'leaf')

# f_trace_opcodes of a frame that does not run, while nothing traces.
def sets(): sys._getframe(1).f_trace_opcodes = True
def set_and_on(): sets2(); on()
def sets2(): sys._getframe(2).f_trace_opcodes = True
def before():
    sys._getframe().f_trace = tracer
    sets()
    a = 1
    on()
    b = 2
    return b
show(before)
def before_at_once():
    sys._getframe().f_trace = tracer
    set_and_on()
    b = 2
    return b
show(before_at_once)

# One code object in two frames: the opcode events are those of the code.
def deep(n):
    if n == 2: start()
    if n == 0: off(); return 0
    r = deep(n - 1) + 1
    if n == 1: on()
    s = r
    return s
def recursion(): return deep(4)
show(recursion, 'deep')

# A trace function that ends itself.
count = 0
def ends():
    global count
    f = sys._getframe(); count = 0
    def tr(frame, event, arg):
        global count
        count += 1
        if frame is f: out.append(('ends', event, frame.f_lineno - frame.f_code.co_firstlineno))
        if count == 5: sys.settrace(None)
        return tr
    f.f_trace = tr; f.f_trace_opcodes = True
    sys.settrace(tr)
    a = 1
    b = 2
    c = 3
    sys.settrace(tr); f.f_trace = tr
    d = 4
    return d
show(ends)

# A call that a trace function makes without a trace function: the code runs, and keeps
# its opcode events.
def again(n):
    if n: return n
    f = sys._getframe(); once = []
    def tr(frame, event, arg):
        if frame is not f: return
        out.append(('again', event, frame.f_lineno - frame.f_code.co_firstlineno))
        if event == 'opcode' and not once:
            once.append(1); sys.settrace(None); again(1); sys.settrace(tr)
        return tr
    f.f_trace = tr; sys.settrace(tr); f.f_trace_opcodes = True
    a = 1
    b = 2
    return b
show(lambda: again(0), 'again')

# Another tool has events all the time, or begins and ends.
M = sys.monitoring; E = M.events
M.use_tool_id(3, 'other'); seen = []
M.register_callback(3, E.LINE, lambda code, line: seen.append(line - code.co_firstlineno) if code.co_name in NAMES else None)
M.register_callback(3, E.INSTRUCTION, lambda code, offset: None)
for f in callee, here, twice, loop, raising, before:
    M.set_events(3, E.LINE); show(f); M.set_events(3, 0); print(seen); seen.clear()
    M.set_local_events(3, f.__code__, E.INSTRUCTION); show(f); M.set_local_events(3, f.__code__, 0); show(f)
def tool():
    start()
    a = 1; off()
    M.set_events(3, E.LINE)
    b = 2
    M.set_events(3, 0)
    on()
    return b
show(tool); print(seen); M.free_tool_id(3)

# Another thread traces while this one has no trace function, or none does.
def threads(both):
    go, done = threading.Event(), threading.Event()
    def other(): sys.settrace(tracer); done.set(); go.wait(); sys.settrace(None)
    def run():
        t = threading.Thread(target=other)
        if both: t.start(); done.wait()
        start(); a = 1
        off()
        b = 2
        on()
        c = 3
        off(); go.set()
        if both: t.join()
        return c
    return run
show(threads(False)); show(threads(True))
print('end')
`)
}

// TestOpcodeTraceEndsInTheCode: a function that has returned when the trace function
// goes has no opcode events and no marks any more, one that is executing until its next
// instruction. Monitoring is off then.
func TestOpcodeTraceEndsInTheCode(t *testing.T) {
	ts := newInitializedThreadState(t)
	evalSpecializeTestModule(t, ts, `
import sys
def tracer(frame, event, arg):
    frame.f_trace_opcodes = True
    return tracer
def f(xs, look=None):
    r = 0
    for x in xs: r += x
    if look: sys.settrace(None); x = 1; look()
    return r
def left(): sys.settrace(tracer); f([1, 2]); sys.settrace(None)
def within(look): sys.settrace(tracer); f([1, 2], look)
f([1, 2])
`)
	globals := asDict(PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__")))
	code := asFunction(PyDict_GetItemString(ts, globals.value(), "f")).funcCode
	looked := 0
	look := func(when string) {
		looked++
		md, marks := code.coMonitoring, 0
		for _, wrap := range md.wrappers {
			if wrap&monWrapOpcodesEnd != 0 {
				marks++
			}
		}
		if events, made := md.localEvents[PY_MONITORING_SYS_TRACE_ID], md.made[PY_MONITORING_EVENT_INSTRUCTION]; ts.monitoringActive || marks != 0 || events != 0 || made != 0 {
			t.Errorf("%s: monitoring is on: %v, %d marks, local events %x, made %x", when, ts.monitoringActive, marks, events, made)
		}
	}
	builtin := PyCFunction_NewEx(&PyMethodDef{MlName: "look", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(*ThreadState, Value) Value {
		look("executing")
		return Py_None
	})}, NULL, NULL)
	if PyDict_SetItemString(ts, globals.value(), "look", builtin) < 0 {
		t.Fatal("the function look is not set")
	}
	for range 2 {
		evalSpecializeTestModule(t, ts, "left()")
		look("returned")
		evalSpecializeTestModule(t, ts, "within(look)")
	}
	if looked != 4 {
		t.Errorf("looked %d times", looked)
	}
}
