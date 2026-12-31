package vm

import (
	"fmt"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// callOutput is the register for the result of the call that frame is in.
type callOutput struct {
	frame *_PyInterpreterFrame
	reg   *Value
}

// callOutputs returns those of the frames of ts whose old value nothing reads, from
// the running frame on.
func callOutputs(ts *ThreadState) (outputs []callOutput) {
	for frame := ts.currentFrame; frame != nil; frame = frame.previous {
		if frame.fExecutable == nil || !PyCode_Check(objectValue(frame.fExecutable)) {
			continue
		}
		code, pc := _PyFrame_GetCode(frame), frame.instrPtr
		switch code.code[pc].Op.Base() {
		case bytecode.OpCall, bytecode.OpCallKw, bytecode.OpCallEx:
			if r := code.liveness().stale[pc]; r >= 0 {
				outputs = append(outputs, callOutput{frame, &frame.localsplus[r]})
			}
		}
	}
	return outputs
}

// TestSweepOutputs: while a call runs, a sweep of the frames leaves nothing in the
// register for its result (python_clear_output_register), in the frame that makes the
// call and in those below it. While the periodic check at the end of a call runs, the
// register holds the result, which must stay; those of the frames below are emptied.
func TestSweepOutputs(t *testing.T) {
	g := newGILTest(t)
	left := typeValue(&PyBaseObject_Type) // as if an earlier call had left it there
	planted, checked := 0, 0
	plant := func(ts *ThreadState, outputs []callOutput) {
		for _, o := range outputs {
			*o.reg = left
		}
		planted += len(outputs)
	}
	empty := func(what string, outputs []callOutput) {
		for _, o := range outputs {
			if o.reg.O == left.O {
				t.Errorf("%s: the register for the result of a call that runs holds what was there before", what)
			}
		}
	}
	g.def("sweep", func(ts *ThreadState) Value {
		outputs := callOutputs(ts)
		plant(ts, outputs)
		python_sweep_all_frames(ts)
		empty("sweep", outputs)
		return Py_None
	})
	g.def("collect", func(ts *ThreadState) Value {
		python_sweep_all_frames(ts)
		return Py_None
	})
	answers := 0
	next := func() Value {
		answers++
		return PyTuple_Pack(PyUnicode_FromString(fmt.Sprint("answer ", answers)))
	}
	g.def("answer", func(ts *ThreadState) Value {
		// The pending call runs at the end of the call of this function.
		if Py_AddPendingCall(ts.interp, func(ts *ThreadState, _ any) int {
			outputs := callOutputs(ts)
			if len(outputs) > 0 && outputs[0].frame == ts.currentFrame {
				outputs = outputs[1:]
				checked++
			}
			plant(ts, outputs)
			python_sweep_all_frames(ts)
			empty("pending call", outputs)
			if err := g.run(ts, "collect()"); err != "" {
				t.Error(err)
			}
			return 0
		}, nil) != 0 {
			t.Error("no pending call")
		}
		return next()
	})
	var below []callOutput
	g.def("cycle", func(ts *ThreadState) Value {
		// The thread sweeps its frames at the end of the call, as after a
		// collection of Go's.
		below = callOutputs(ts)
		if len(below) > 0 && below[0].frame == ts.currentFrame {
			below = below[1:]
		}
		plant(ts, below)
		_Py_set_eval_breaker_bit(ts, _PY_FRAME_SWEEP_BIT)
		return next()
	})
	g.def("look", func(ts *ThreadState) Value {
		empty("cycle", below)
		return Py_None
	})
	g.must(`
def ident(*args): return args[-1]
def first(*args): return args[0]
def f(x=0, *, y=0):
    sweep()
    return 'f', x, y
class A:
    def __init__(self, x):
        sweep()
        self.x = x
    def m(self, *args):
        sweep()
        return 'm', args
def gen():
    sweep()
    yield f(9)
got = []
for i in range(4): # the sites of the calls are specialized on the way
    got.append([
        ident(1, f()), ident(1, 2, f(2)), ident(1, f(2, y=3)), ident(1, f(*(4,), **{'y': 5})),
        ident(1, A(6)).x, ident(1, A(7).m()), ident(1, A(8).m(1, 2)), ident(1, 2, 3, list(map(f, [8]))),
        ident(1, list(gen())), ident(1, len([f()])), ident(1, sorted([2, 1], key=lambda x: (sweep(), x)[1])),
    ])
ok = all(x == got[0] for x in got) and got[0] == [
    ('f', 0, 0), ('f', 2, 0), ('f', 2, 3), ('f', 4, 5), 6, ('m', ()), ('m', (1, 2)), [('f', 8, 0)],
    [('f', 9, 0)], 1, [1, 2]]
values = got[0]
`)
	g.checkTrue("")
	// Most calls put the result where the callable was. That of first(), whose first
	// argument is the result, puts it in another register.
	for _, name := range []string{"answer", "cycle"} {
		before := planted
		answers = 0
		g.must(`
def inner(*args, **kw):
    a = ident(1, ` + name + `()[0])
    look()
    return a
got = []
for i in range(4):
    got += [` + name + `()[0], ident(1, ` + name + `()[0]), ident(1, 2, ` + name + `(*())[0]), ident(1, *` + name + `()),
            ident(1, list(map(lambda x: ` + name + `()[0], [1]))[0]), ident(1, inner()), ident(1, inner(2)),
            ident(1, inner(x=3)), ident(1, 2, inner(*(4,))), first(` + name + `(), ident(1, 2, 3))[0]]
values = got
ok = got == ['answer %d' % (i + 1) for i in range(40)]
`)
		g.checkTrue("")
		if planted == before {
			t.Errorf("%s: no register was looked at", name)
		}
	}
	if checked == 0 {
		t.Error("no periodic check of a frame whose register holds the result")
	}
}
