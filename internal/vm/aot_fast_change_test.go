package vm_test

import "testing"

// TestAOTFastCallers stops the calls in other callers and circumstances:
// another function object of the same code, a replaced function, generators,
// map and sort keys, and an exception that is being handled. The recursion
// count is the same after each.
func TestAOTFastCallers(t *testing.T) {
	fastCompare(t, fastShow+`
import types
# recursion count is balanced after stops, exceptions included
def depth():
    n = 0
    def g():
        nonlocal n
        n += 1
        g()
    try: g()
    except RecursionError: pass
    return n
d0 = depth()
for f, args in ((fib, (6,)), (guarded, (5, 3, 0)), (guarded, (5, 9, 0)), (chain, ([0]*6, 5, 0)), (far, (3,)), (total, (5,))):
    for n in range(1, 40):
        _aotfast.force(n); show(f, *args); _aotfast.force(0)
    print(f.__name__, depth() - d0)
# another function object of the same code
g = types.FunctionType(bump.__code__, bump.__globals__, 'g', (40,))
for n in range(4):
    _aotfast.force(n); print(g(1), g(1, 5), bump2(1)); _aotfast.force(0)
fb = types.FunctionType(fib.__code__, fib.__globals__, 'fb')
for n in range(12):
    _aotfast.force(n); print(fb(5)); _aotfast.force(0)
# changes between calls
aotfast.bump = g
for n in range(4):
    _aotfast.force(n); print(bump2(1)); _aotfast.force(0)
del aotfast.bump
print(show(bump2, 1))
def bump(n, by=9): return -n
aotfast.bump = bump
print(show(bump2, 1))
# the exception context
for n in range(30):
    _aotfast.force(n)
    try:
        try: [][1]
        except IndexError: guarded(4, 9, 0)
    except ZeroDivisionError as e: print(repr(e.__context__), e.__context__.__traceback__.tb_lineno)
    try:
        try: raise KeyError(1)
        except KeyError: print(guarded(4, 3, 0), sys.exception())
    except ZeroDivisionError as e: print('?')
    _aotfast.force(0)
# generators, map, comprehension, threads as callers
def gen(k):
    for i in range(k): yield fib(i); yield even(i) + total(i)
for n in range(12):
    _aotfast.force(n)
    print([x for x in gen(5)], list(map(fib, range(5))), sorted(range(5), key=fib), [total(i) for i in range(4)])
    _aotfast.force(0)
# a constant that changes between calls
for n in range(1, 12):
    aotfast.STEP = 3
    _aotfast.force(n)
    print(total(3))
    aotfast.STEP = 4
    print(total(3))
    _aotfast.force(0)
`)
}

// TestAOTFastPendingChange: pending work changes what the code depends on: the frames that go on are
// the interpreter's and see it, and so do the callers.
func TestAOTFastPendingChange(t *testing.T) {
	fastCompare(t, fastStates+`
import types
changes = {
  'STEP': (lambda: setattr(aotfast, 'STEP', 100), lambda: setattr(aotfast, 'STEP', 3), total, (6,)),
  'step': (lambda: setattr(aotfast, 'step', abs), lambda st=aotfast.step: setattr(aotfast, 'step', st), total, (6,)),
  'fib': (lambda: setattr(aotfast, 'fib', lambda n: 1000), lambda st=aotfast.fib: setattr(aotfast, 'fib', st), fib, (6,)),
  'fibcode': (lambda: setattr(fib, '__code__', step.__code__), lambda st=fib.__code__: setattr(fib, '__code__', st), fib, (6,)),
  'guarded': (lambda: setattr(aotfast, 'guarded', lambda n, k, d: 1000), lambda st=aotfast.guarded: setattr(aotfast, 'guarded', st), guarded, (6, 3, 2)),
  'FACTOR': (lambda: setattr(aotfast2, 'FACTOR', 100), lambda: setattr(aotfast2, 'FACTOR', 7), far, (5,)),
  'by': (lambda: setattr(aotfast.bump, '__defaults__', (50,)), lambda: setattr(aotfast.bump, '__defaults__', (2,)), bump2, (5,)),
}
for name, (do, undo, f, args) in changes.items():
    bad = 0
    for n in range(1, 60):
        st = []
        def work():
            st.append(snap(sys._getframe(1))); do()
        _aotfast.pend(n, work)
        r = show(f, *args)
        _aotfast.force(0)
        undo()
        if not st or not st[0]: continue
        _aotfast.count(1)
        hit = []
        def tracer(frame, event, arg):
            frame.f_trace_opcodes = True
            if not hit and event in ('opcode', 'call', 'line') and snap(frame) == st[0]:
                hit.append(1); do()
            return tracer
        sys.settrace(tracer)
        r2 = show(f, *args)
        sys.settrace(None)
        undo()
        if r != r2 or not hit:
            bad += 1
            if bad < 3: print(name, n, st[0], r, r2, hit)
    print(name, bad)
`)
	if n := fastCount.Load(); n < 20 {
		t.Errorf("%d changes in the middle of compiled calls", n)
	}
}
