package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestEvalFastPendingBits runs each instruction of evalFast that is a step of the
// budget with every combination of the bits of the breaker word. With no bit it
// goes on. With that of the budget alone and room in the budget it takes one step
// and goes on. With anything else (a signal, a collection, a request for the GIL,
// a cancellation, monitoring, the last step) it leaves for the driver at the
// instruction, before any effect.
func TestEvalFastPendingBits(t *testing.T) {
	if framestressBuild {
		t.Skip("the caches of the call sites come and go")
	}
	g := newGILTest(t)
	ts := g.ts
	// No instruction of evalFast imports, so it stops in the frame that it
	// entered.
	if err := g.run(ts, `
def plain(a): import sys
def default(a, b=1): import sys
def make(x):
    def closure(a): import sys; return x
    return closure
closure = make(1)
class C:
    def __init__(self, a): import sys
    def meth(self, a): import sys
def items(n):
    for i in range(n):
        yield i
        import sys
def nested(n):
    yield from items(n)
async def coro(n): import sys
def next_of(gen):
    next(gen)
    return gen
def call(f): f(1)
def defaults(f): f(1)
def keyword(f): f(a=1)
def closures(f): f(1)
def method(o): o.meth(1)
def init(c): c(1)
def jump(n):
    while n: n -= 1
    import sys
def loop(gen):
    for x in gen: pass
async def wait(aw): await aw
def warm():
  for i in range(100):
    jump(3); call(plain); defaults(default); keyword(default); closures(closure); method(C(1)); init(C)
    loop(items(3)); loop(nested(3))
    try: wait(coro(1)).send(None)
    except StopIteration: pass
warm()
`); err != "" {
		t.Fatal(err)
	}
	names := []string{"GIL_DROP_REQUEST", "SIGNALS_PENDING", "CALLS_TO_DO", "ASYNC_EXCEPTION", "GC_SCHEDULED", "PLEASE_STOP",
		"EXPLICIT_MERGE", "JIT_INVALIDATE_COLD", "CANCEL", "FRAME_SWEEP", "MEMORY", "STEPS", "GIL_YIELD", "UNWIND", "MONITORING_ACTIVE"}
	bits := []uint64{_PY_GIL_DROP_REQUEST_BIT, _PY_SIGNALS_PENDING_BIT, _PY_CALLS_TO_DO_BIT, _PY_ASYNC_EXCEPTION_BIT, _PY_GC_SCHEDULED_BIT,
		_PY_EVAL_PLEASE_STOP_BIT, _PY_EVAL_EXPLICIT_MERGE_BIT, _PY_EVAL_JIT_INVALIDATE_COLD_BIT, _PY_CANCEL_BIT, _PY_FRAME_SWEEP_BIT,
		_PY_MEMORY_BIT, _PY_STEPS_BIT, _PY_GIL_YIELD_BIT, _PY_UNWIND_BIT, _PY_MONITORING_ACTIVE_BIT}
	saved, steps, limit, monitoring := ts.evalBreakerBits.Load(), ts.steps, ts.stepsLimit, ts.monitoringActive
	current, excInfo, remaining := ts.currentFrame, ts.excInfo, ts.pyRecursionRemaining
	defer func() {
		ts.evalBreakerBits.Store(saved)
		ts.steps, ts.stepsLimit, ts.monitoringActive = steps, limit, monitoring
	}()
	for _, test := range []struct {
		name, fn, arg string
		op            bytecode.Op
		free          bool // the resumption after a yield from is no step, that of the generator below it is
	}{
		{name: "function", fn: "call", arg: "plain", op: bytecode.OpCallPySimple},
		{name: "default", fn: "defaults", arg: "default", op: bytecode.OpCallPyGeneral},
		{name: "keyword", fn: "keyword", arg: "default", op: bytecode.OpCallKw},
		{name: "closure", fn: "closures", arg: "closure", op: bytecode.OpCallPyGeneral},
		{name: "method", fn: "method", arg: "C(1)", op: bytecode.OpCallPySimple},
		{name: "init", fn: "init", arg: "C", op: bytecode.OpCallNative},
		{name: "backward jump", fn: "jump", arg: "1", op: bytecode.OpJumpBackward},
		{name: "new generator", fn: "loop", arg: "items(9)", op: bytecode.OpForIter},
		{name: "generator", fn: "loop", arg: "next_of(items(9))", op: bytecode.OpForIter},
		{name: "yield from", fn: "loop", arg: "next_of(nested(9))", op: bytecode.OpForIter, free: true},
		{name: "await", fn: "wait", arg: "coro(1)", op: bytecode.OpSend},
	} {
		fn := asFunction(g.get(test.fn))
		site := -1
		for pc := range fn.funcCode.code {
			if fn.funcCode.code[pc].Op == test.op {
				site = pc
				break
			}
		}
		if site < 0 {
			t.Errorf("%s: no %v in %s", test.name, test.op, test.fn)
			continue
		}
		data, frames := ts.datastack, ts.framestack
		dataTop, framesTop := data.top, frames.top
		// drop ends the frames that evalFast left.
		drop := func() {
			ts.evalBreakerBits.Store(saved)
			ts.monitoringActive = monitoring
			ts.steps, ts.stepsLimit = steps, limit
			for f := ts.currentFrame; f != current; f = ts.currentFrame {
				previous := f.previous
				_PyEval_FrameClearAndPop(ts, f)
				ts.currentFrame = previous
			}
			if ts.excInfo != excInfo || ts.datastack != data || ts.framestack != frames || data.top != dataTop || frames.top != framesTop {
				t.Fatalf("%s: the frames did not go", test.name)
			}
			ts.pyRecursionRemaining = remaining
		}
		// frame returns a frame of fn that is at the site, which it reaches with a
		// budget that has run out and monitoring.
		frame := func() *_PyInterpreterFrame {
			drop()
			arg := PyRun_StringFlags(ts, []byte(test.arg), Py_eval_input, g.globals, g.globals, nil)
			if arg.IsNULL() {
				t.Fatal(formatExceptionForPanic(ts))
			}
			f := _PyEvalFramePushAndInit(ts, fn, NULL, []Value{arg}, 1, nil, current)
			ts.currentFrame = f
			ts.steps, ts.stepsLimit = 1000, 1000
			ts.monitoringActive = true
			ts.evalBreakerBits.Store(_PY_STEPS_BIT | _PY_MONITORING_ACTIVE_BIT)
			f2, pc, _ := evalFast(ts, f, skipInitialNop(&fn.funcCode.code[0], 0), f.localsplus)
			if in := &fn.funcCode.code[site]; test.op == bytecode.OpSend {
				f.localsplus[in.A], f.localsplus[in.B] = Py_None, arg // the driver makes the awaitable
			} else if f2 != f || pc != site+1 {
				t.Fatalf("%s: evalFast stopped at %d (%v), want %d", test.name, pc-1, cast[PyCodeObject](f2.fExecutable).code[pc-1].Op, site)
			}
			return f
		}
		failed, kind := 0, cacheAt(fn.funcCode, site).kind
		f := frame()
		for set := range 1 << len(bits) {
			var word uint64
			for i, bit := range bits {
				if set>>i&1 != 0 {
					word |= bit
				}
			}
			for room := range int64(2) {
				if cacheAt(fn.funcCode, site).kind != kind {
					// The sweep of a collection has emptied the cache.
					drop()
					if err := g.run(ts, "warm()"); err != "" {
						t.Fatal(err)
					}
					f = frame()
				}
				ts.monitoringActive = word&_PY_MONITORING_ACTIVE_BIT != 0
				ts.steps, ts.stepsLimit = 1000, 1000+room
				seen := word
				if test.op == bytecode.OpJumpBackward {
					// The jump of code that has events is another instruction.
					seen &^= _PY_MONITORING_ACTIVE_BIT
				}
				enters, step := seen == 0, int64(0)
				if seen == _PY_STEPS_BIT && room != 0 {
					enters, step = true, 1
				}
				if test.free {
					enters = !ts.monitoringActive
				}
				ts.evalBreakerBits.Store(word)
				f2, pc, _ := evalFast(ts, f, site, f.localsplus)
				if ts.evalBreakerBits.Load() != word {
					f = frame() // another goroutine asked for something
					continue
				}
				left := f2 == f && pc == site+1
				if left == enters || ts.steps != 1000+step ||
					left && (ts.currentFrame != f || ts.excInfo != excInfo || ts.pyRecursionRemaining != remaining) {
					if failed++; failed < 5 {
						on := ""
						for i := range bits {
							if set>>i&1 != 0 {
								on += " " + names[i]
							}
						}
						t.Errorf("%s with the bits%s and room for %d steps: entered %v after %d steps, want %v and %d", test.name, on, room, !left, ts.steps-1000, enters, step)
					}
				}
				if !left {
					f = frame()
				}
			}
		}
		if failed > 4 {
			t.Errorf("%s: %d combinations failed", test.name, failed)
		}
		drop()
	}
}
