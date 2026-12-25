package vm

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// handMade is a code object that the compiler does not make, for the checks of
// the verifier (marshalVerifier).
type handMade struct {
	args, nregs int // the temporary registers follow the arguments
	cells       int // how many of the arguments, the first ones, are in cells
	flags       int
	consts      []Value
	names       []string
	instrs      []bytecode.Instr
	handlers    []bytecode.Handler
}

// load makes the code object as marshal does, or returns the error.
func (h *handMade) load(ts *ThreadState) (Value, string) {
	var code []byte
	var positions []bytecode.Position
	for i, in := range h.instrs {
		code = append(code, byte(in.Op), in.Flags)
		code = binary.AppendVarint(code, int64(in.A))
		code = binary.AppendVarint(code, int64(in.B))
		code = binary.AppendVarint(code, int64(in.C))
		positions = append(positions, bytecode.Position{Line: int32(i + 1), EndLine: int32(i + 1)})
	}
	strs := func(names []string) Value {
		items := make([]Value, len(names))
		for i, name := range names {
			items[i] = PyUnicode_FromString(name)
		}
		return PyTuple_Pack(items...)
	}
	var locals []string
	for i := range h.args {
		locals = append(locals, fmt.Sprintf("a%d", i))
	}
	name := PyUnicode_FromString("hand")
	con := &marshalCodeConstructor{
		filename: PyUnicode_FromString("<hand>"), name: name, qualname: name,
		flags: h.flags | CO_OPTIMIZED | CO_NEWLOCALS, code: PyBytes_FromString(string(code)), firstlineno: 1,
		linetable: marshal_positions(positions, 1), consts: PyTuple_Pack(h.consts...), names: codeNamesOf(asTuple(strs(h.names)), asTuple(strs(locals))),
		localspluskinds: PyBytes_FromString(strings.Repeat("\x66", h.cells) + strings.Repeat("\x26", h.args-h.cells)),
		argcount:        h.args, stacksize: h.nregs, exceptiontable: marshal_handlers(h.handlers),
	}
	if r_code_validate(ts, con, false) != 0 {
		return NULL, marshalTestError(ts)
	}
	co := r_code_new(ts, con)
	if co.IsNULL() {
		return NULL, marshalTestError(ts)
	}
	return co, ""
}

// handMadeCases are code objects with a register that holds what an instruction
// expects on some of its paths only: on those of the instructions that raise by
// themselves, and not on the others, as a callback, a signal handler or throw()
// raises before or after any instruction. fix changes the code to one that is
// right on every path.
var handMadeCases = []struct {
	name string
	code func() *handMade
	fix  func(*handMade)
	want string
}{
	{"the handler of an instruction that cannot raise", func() *handMade {
		return &handMade{args: 1, nregs: 3, consts: []Value{MakeInt(7)}, instrs: []bytecode.Instr{
			{Op: bytecode.OpNop},
			{Op: bytecode.OpLoadConst, A: 1},
			{Op: bytecode.OpReturn, A: 1},
			{Op: bytecode.OpReraise, A: 0, B: -1},
		}, handlers: []bytecode.Handler{{Start: 1, End: 2, Target: 3, Reg: 2}}}
	}, func(h *handMade) { h.instrs[3].A = 2 }, "instruction 3 (Reraise): register r0 may hold another object"},

	{"the handler of the first instruction of a handler", func() *handMade {
		return &handMade{nregs: 5, names: []string{"x"}, instrs: []bytecode.Instr{
			{Op: bytecode.OpNop},
			{Op: bytecode.OpLoadGlobal, A: 0},
			{Op: bytecode.OpReturn, A: 0},
			{Op: bytecode.OpPushExcInfo, A: 1, B: 2},
			{Op: bytecode.OpLoadNone, A: 3},
			{Op: bytecode.OpPopExcept, A: 1},
			{Op: bytecode.OpReturn, A: 3},
			{Op: bytecode.OpPopExcept, A: 3},
			{Op: bytecode.OpReraise, A: 4, B: -1},
		}, handlers: []bytecode.Handler{{Start: 1, End: 2, Target: 3, Reg: 2}, {Start: 3, End: 5, Target: 7, Reg: 4}}}
	}, func(h *handMade) { h.instrs[7].A = 1 }, "instruction 7 (PopExcept): register r3 may be NULL"},

	{"the handler of a YIELD after it", func() *handMade {
		return &handMade{nregs: 4, flags: CO_GENERATOR, instrs: []bytecode.Instr{
			{Op: bytecode.OpNop, Flags: bytecode.InstrFlagReturnGenerator},
			{Op: bytecode.OpNop},
			{Op: bytecode.OpLoadNone, A: 0},
			{Op: bytecode.OpYield, A: 0, B: 0},
			{Op: bytecode.OpReturn, A: 0},
			{Op: bytecode.OpPopExcept, A: 0},
			{Op: bytecode.OpReraise, A: 2, B: -1},
		}, handlers: []bytecode.Handler{{Start: 3, End: 4, Target: 5, Reg: 2}}}
	}, func(h *handMade) { h.instrs[3].A, h.instrs[4].A = 1, 1 }, "instruction 5 (PopExcept): register r0 may hold another object"},

	{"the handler of a call after it", func() *handMade {
		return &handMade{args: 1, nregs: 6, instrs: []bytecode.Instr{
			{Op: bytecode.OpNop},
			{Op: bytecode.OpLoadNone, A: 1},
			{Op: bytecode.OpMove, A: 2, B: 0},
			{Op: bytecode.OpLoadNull, A: 3},
			{Op: bytecode.OpCall, A: 1, B: 2},
			{Op: bytecode.OpReturn, A: 1},
			{Op: bytecode.OpPopExcept, A: 1},
			{Op: bytecode.OpReraise, A: 5, B: -1},
		}, handlers: []bytecode.Handler{{Start: 4, End: 5, Target: 6, Reg: 5}}}
	}, func(h *handMade) { h.instrs[4].A, h.instrs[5].A = 4, 4 }, "instruction 6 (PopExcept): register r1 may hold another object"},

	{"the arguments of a call that the CALL event changes", func() *handMade {
		return &handMade{args: 1, nregs: 7, instrs: []bytecode.Instr{
			{Op: bytecode.OpNop},
			{Op: bytecode.OpMove, A: 1, B: 0},
			{Op: bytecode.OpLoadNull, A: 2},
			{Op: bytecode.OpLoadNone, A: 3},
			{Op: bytecode.OpLoadNull, A: 4},
			{Op: bytecode.OpCallEx, A: 5, B: 1},
			{Op: bytecode.OpReturn, A: 5},
			{Op: bytecode.OpPopExcept, A: 3},
			{Op: bytecode.OpReraise, A: 6, B: -1},
		}, handlers: []bytecode.Handler{{Start: 5, End: 6, Target: 7, Reg: 6}}}
	}, func(h *handMade) { h.instrs[7] = bytecode.Instr{Op: bytecode.OpNop} }, "instruction 7 (PopExcept): register r3 may hold another object"},

	{"a cell that comes back from another register", func() *handMade {
		return &handMade{args: 1, cells: 1, nregs: 5, instrs: []bytecode.Instr{
			{Op: bytecode.OpNop},
			{Op: bytecode.OpMove, A: 1, B: 0},
			{Op: bytecode.OpLoadNull, A: 0},
			{Op: bytecode.OpLoadNone, A: 3},
			{Op: bytecode.OpMove, A: 0, B: 3},
			{Op: bytecode.OpReturn, A: 3},
			{Op: bytecode.OpLoadDeref, A: 2, B: 0},
			{Op: bytecode.OpReturn, A: 2},
		}, handlers: []bytecode.Handler{{Start: 4, End: 5, Target: 6, Reg: 4}}}
	}, func(h *handMade) { h.instrs[4].B = 1 }, "instruction 6 (LoadDeref): register r0 may hold another object"},

	{"a cell that does not come back", func() *handMade {
		return &handMade{args: 1, cells: 1, nregs: 5, instrs: []bytecode.Instr{
			{Op: bytecode.OpNop},
			{Op: bytecode.OpMove, A: 1, B: 0},
			{Op: bytecode.OpLoadNull, A: 0},
			{Op: bytecode.OpLoadNone, A: 3},
			{Op: bytecode.OpMove, A: 0, B: 1},
			{Op: bytecode.OpReturn, A: 3},
			{Op: bytecode.OpLoadDeref, A: 2, B: 0},
			{Op: bytecode.OpReturn, A: 2},
		}, handlers: []bytecode.Handler{{Start: 3, End: 5, Target: 6, Reg: 4}}}
	}, func(h *handMade) { h.handlers[0].Start = 4 }, "instruction 6 (LoadDeref): register r0 may be NULL"},

	{"a cell that a jump goes to", func() *handMade {
		return &handMade{args: 1, cells: 1, nregs: 5, instrs: []bytecode.Instr{
			{Op: bytecode.OpNop},
			{Op: bytecode.OpMove, A: 1, B: 0},
			{Op: bytecode.OpLoadNull, A: 0},
			{Op: bytecode.OpLoadNone, A: 3},
			{Op: bytecode.OpJump, A: 7},
			{Op: bytecode.OpLoadDeref, A: 2, B: 0},
			{Op: bytecode.OpReturn, A: 2},
			{Op: bytecode.OpMove, A: 3, B: 1},
			{Op: bytecode.OpReturn, A: 3},
		}, handlers: []bytecode.Handler{{Start: 4, End: 5, Target: 5, Reg: 4}}}
	}, func(h *handMade) { h.instrs[7].A = 0 }, "instruction 5 (LoadDeref): register r0 may be NULL"},

	{"what the register of a for loop's item has when the iterator is exhausted", func() *handMade {
		return &handMade{args: 1, nregs: 5, consts: []Value{MakeInt(7), PyTuple_Pack()}, instrs: []bytecode.Instr{
			{Op: bytecode.OpGetIter, A: 1, B: 0},
			{Op: bytecode.OpLoadConst, A: 5, B: 0},
			{Op: bytecode.OpForIter, A: 5, B: 1, C: 4},
			{Op: bytecode.OpJumpBackward, A: 2},
			{Op: bytecode.OpNop},
			{Op: bytecode.OpMove, A: 2, B: 0},
			{Op: bytecode.OpLoadNull, A: 3},
			{Op: bytecode.OpLoadConst, A: 4, B: 1},
			{Op: bytecode.OpCallEx, A: 2, B: 2},
			{Op: bytecode.OpReturn, A: 2},
		}}
	}, func(h *handMade) { h.instrs[4] = bytecode.Instr{Op: bytecode.OpLoadNull, A: 5} }, "instruction 8 (CallEx): register r5 may hold another object than the instruction reads"},
}

// The code objects of handMadeCases are refused, and those that differ in the
// one register load.
func TestMarshalCodeRejectsPaths(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, c := range handMadeCases {
		h := c.code()
		if co, msg := h.load(ts); !co.IsNULL() {
			t.Errorf("%s: loaded", c.name)
		} else if !strings.HasPrefix(msg, "ValueError: bad marshal data (bytecode: "+c.want) {
			t.Errorf("%s: %s, want %q", c.name, msg, c.want)
		}
		h = c.code()
		c.fix(h)
		if co, msg := h.load(ts); co.IsNULL() {
			t.Errorf("%s, corrected: %s", c.name, msg)
		}
	}
}

// Registers that an exception reaches a handler with are not cleared by a
// collection before: that a callback runs for the RERAISE event, whose frame
// reports the instruction that raised first, and that of a suspended generator.
func TestCollectionKeepsRegistersOfHandlers(t *testing.T) {
	ts := newInitializedThreadState(t)
	reraise := &handMade{nregs: 5, consts: []Value{PyUnicode_FromString("kept")}, names: []string{"missing"}, instrs: []bytecode.Instr{
		{Op: bytecode.OpNop},
		{Op: bytecode.OpLoadGlobal, A: 0},
		{Op: bytecode.OpReturn, A: 0},
		{Op: bytecode.OpLoadConst, A: 1},
		{Op: bytecode.OpReraise, A: 2, B: 3},
		{Op: bytecode.OpReturn, A: 1},
	}, handlers: []bytecode.Handler{{Start: 1, End: 2, Target: 3, Reg: 2, Lasti: true}, {Start: 4, End: 5, Target: 5, Reg: 4}}}
	yield := &handMade{nregs: 3, flags: CO_GENERATOR, consts: []Value{PyUnicode_FromString("kept")}, instrs: []bytecode.Instr{
		{Op: bytecode.OpNop, Flags: bytecode.InstrFlagReturnGenerator},
		{Op: bytecode.OpNop},
		{Op: bytecode.OpLoadConst, A: 0},
		{Op: bytecode.OpLoadNone, A: 1},
		{Op: bytecode.OpYield, A: 0, B: 1},
		{Op: bytecode.OpReturn, A: 0},
		{Op: bytecode.OpReturn, A: 0},
	}, handlers: []bytecode.Handler{{Start: 4, End: 5, Target: 6, Reg: 2}}}
	ns := PyDict_New()
	for name, h := range map[string]*handMade{"reraise": reraise, "suspended": yield} {
		co, msg := h.load(ts)
		if co.IsNULL() {
			t.Fatalf("%s: %s", name, msg)
		}
		PyDict_SetItemString(ts, ns, name, co)
	}
	PyDict_SetItemString(ts, ns, "__builtins__", ts.interp.builtins.value())
	src := `
import gc, sys, types
def tool(*args):
    gc.collect()
E = sys.monitoring.events
sys.monitoring.use_tool_id(3, 'test')
sys.monitoring.register_callback(3, E.RERAISE, tool)
sys.monitoring.set_events(3, E.RERAISE)
try:
    out = [types.FunctionType(reraise, {'__builtins__': {}})()]
finally:
    sys.monitoring.free_tool_id(3)
g = types.FunctionType(suspended, {})()
g.send(None)
gc.collect()
try:
    g.throw(KeyError)
except StopIteration as e:
    out.append(e.value)
out = repr(out)
`
	res := PyRun_StringFlags(ts, []byte(src), Py_file_input, ns, ns, nil)
	if res.IsNULL() {
		t.Fatal(marshalTestError(ts))
	}
	if got := asStr(PyDict_GetItemString(ts, ns, "out")).goString(); got != "['kept', 'kept']" {
		t.Errorf("got %s", got)
	}
}

// The registers that an instruction leaves alone, or writes, have what the check
// of the code takes them to have when the interpreter runs the instruction in
// another form: a FOR_ITER that knows its iterator, whose item is read after the
// loop, and a call with ** that makes no dict.
func TestMarshalCodeRegistersOfFastForms(t *testing.T) {
	ts := newInitializedThreadState(t)
	ns := PyDict_New()
	load := func(name string, h *handMade) {
		co, msg := h.load(ts)
		if co.IsNULL() {
			t.Fatalf("%s: %s", name, msg)
		}
		PyDict_SetItemString(ts, ns, name, co)
	}
	load("after_loop", &handMade{args: 2, nregs: 5, consts: []Value{MakeInt(7)}, instrs: []bytecode.Instr{
		{Op: bytecode.OpNop},
		{Op: bytecode.OpLoadConst, A: 2, B: 0},
		{Op: bytecode.OpGetIter, A: 3, B: 0},
		{Op: bytecode.OpMove, A: 4, B: 1},
		{Op: bytecode.OpLoadNull, A: 5},
		{Op: bytecode.OpCall, A: 6, B: 4, C: 0},
		{Op: bytecode.OpForIter, A: 2, B: 3, C: 8},
		{Op: bytecode.OpJumpBackward, A: 6},
		{Op: bytecode.OpReturn, A: 2},
	}})
	for name, loaded := range map[string]int32{"star_before": 3, "star_after": 8} {
		load(name, &handMade{args: 3, nregs: 10, instrs: []bytecode.Instr{
			{Op: bytecode.OpNop},
			{Op: bytecode.OpMove, A: 4, B: 0},
			{Op: bytecode.OpLoadNull, A: 5},
			{Op: bytecode.OpMove, A: 6, B: 1},
			{Op: bytecode.OpLoadNone, A: 7},
			{Op: bytecode.OpLoadNone, A: loaded},
			{Op: bytecode.OpBuildMap, A: 7, B: 7},
			{Op: bytecode.OpMove, A: loaded, B: 2},
			{Op: bytecode.OpDictMerge, A: 7, B: loaded, C: 4},
			{Op: bytecode.OpCallEx, A: 9, B: 4},
			{Op: bytecode.OpMove, A: 10, B: 7},
			{Op: bytecode.OpMove, A: 11, B: loaded},
			{Op: bytecode.OpBuildTuple, A: 12, B: 9, C: 3},
			{Op: bytecode.OpReturn, A: 12},
			{Op: bytecode.OpMove, A: 10, B: 7},
			{Op: bytecode.OpMove, A: 11, B: loaded},
			{Op: bytecode.OpBuildTuple, A: 12, B: 10, C: 2},
			{Op: bytecode.OpReturn, A: 12},
		}, handlers: []bytecode.Handler{{Start: 6, End: 10, Target: 14, Reg: 9}}})
	}
	PyDict_SetItemString(ts, ns, "__builtins__", ts.interp.builtins.value())
	src := `
import gc, types
out = []
for make in tuple, list, lambda x: range(len(x)), enumerate, lambda x: zip(x, x):
    f = types.FunctionType(after_loop, {})
    for i in range(20):
        f(make((1, 2)), int)
    out.append(f(make(()), gc.collect))
def plain(a, k=0): return a, k
def collects(a, **kw): return a, sorted(kw)
def none(): return 'none'
def fails(*args, **kw): raise ValueError(kw)
for code in star_before, star_after:
    f = types.FunctionType(code, {})
    for g, args, kw in (plain, (1,), {'k': 2}), (collects, (1,), {'k': 2, 'l': 3}), (none, (), {}), (fails, (1,), {'k': 2}):
        r = [f(g, args, kw) for i in range(20)]
        assert r == r[:1] * 20, r
        out.append(r[0])
out = '\n'.join(map(str, out))
`
	res := PyRun_StringFlags(ts, []byte(src), Py_file_input, ns, ns, nil)
	if res.IsNULL() {
		t.Fatal(marshalTestError(ts))
	}
	star := `((1, 2), {'k': 2}, {'k': 2})
((1, ['k', 'l']), {'k': 2, 'l': 3}, {'k': 2, 'l': 3})
('none', {}, {})
({'k': 2}, {'k': 2})`
	if got, want := asStr(PyDict_GetItemString(ts, ns, "out")).goString(), "7\n7\n7\n7\n7\n"+star+"\n"+star; got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Every register that an instruction reads or writes is one of the frame,
// whatever its operands and flags are: the ones that it implies, as the arguments
// of a call after the function, too.
func TestMarshalCodeRejectsRegistersPastTheEnd(t *testing.T) {
	ts := newInitializedThreadState(t)
	const nregs, last = 5, 5
	accepted := 0
	for op := range bytecode.Op(bytecode.OpCount) {
		for _, flags := range []uint8{0, 1, 2, 3, 4, 31} {
			for i := range 2 * 2 * 7 {
				in := bytecode.Instr{Op: op, Flags: flags, A: int32(i%2) * last, B: int32(i/2%2) * last, C: int32(i/4) - 1}
				h := &handMade{args: 1, nregs: nregs, flags: CO_GENERATOR, consts: []Value{Py_None}, names: []string{"x"}}
				for r := int32(1); r <= nregs; r++ {
					h.instrs = append(h.instrs, bytecode.Instr{Op: bytecode.OpLoadNone, A: r})
				}
				h.instrs = append(h.instrs, in, bytecode.Instr{Op: bytecode.OpReturn, A: 0})
				if co, _ := h.load(ts); co.IsNULL() {
					continue
				}
				accepted++
				reads, writes := bytecode.RegEffects(nil, in)
				for _, r := range append(reads, writes...) {
					if r < 0 || r > last {
						t.Errorf("%s with the flags %d and the operands %d, %d, %d is loaded, and uses the register r%d of r0 to r%d",
							op, flags, in.A, in.B, in.C, r, last)
						break
					}
				}
			}
		}
	}
	if accepted < 200 {
		t.Errorf("only %d instructions are loaded", accepted)
	}

	// A class pattern has at most as many positional patterns as the frame has
	// registers.
	for count, ok := range map[int32]bool{0: true, nregs + 1: true, nregs + 2: false, math.MaxInt32: false} {
		h := &handMade{args: 1, nregs: nregs, consts: []Value{PyTuple_New(0).value()}, instrs: []bytecode.Instr{
			{Op: bytecode.OpMove, A: 1, B: 0}, {Op: bytecode.OpMove, A: 2, B: 0}, {Op: bytecode.OpLoadConst, A: 3, B: 0},
			{Op: bytecode.OpMatchClass, A: 4, B: 1, C: count}, {Op: bytecode.OpReturn, A: 4}}}
		if co, _ := h.load(ts); co.IsNULL() == ok {
			t.Errorf("a class pattern with %d positional patterns in a frame of %d registers: loaded is %v", count, nregs+1, !ok)
		}
	}

	// Both forms of super() that the compiler makes.
	stdout, stderr, status := runOrochi(`
import marshal
class A:
    def m(self): return 'A.m'
    p = property(lambda self: 'A.p')
class B(A):
    def bare(self): return super().m(), super().p
    def full(self): return super(B, self).m(), super(B, self).p
for f in B.bare, B.full:
    f.__code__ = marshal.loads(marshal.dumps(f.__code__))
    print(f(B()))
`)
	if want := "('A.m', 'A.p')\n('A.m', 'A.p')\n"; stdout != want || status != 0 {
		t.Errorf("status %d, stderr %s\ngot %s", status, stderr, stdout)
	}
}

// An unpacking that fails leaves the items that it has stored, and the other
// registers as they were, for a handler that reads them.
func TestFailedUnpackingKeepsRegisters(t *testing.T) {
	ts := newInitializedThreadState(t)
	ns := PyDict_New()
	for name, in := range map[string]bytecode.Instr{
		"sequence": {Op: bytecode.OpUnpackSequence, A: 2, B: 0, C: 3},
		"star":     {Op: bytecode.OpUnpackEx, A: 2, B: 0, C: 1 | 1<<8},
		// the iterable is in one of the registers that the items go to
		"inside": {Op: bytecode.OpUnpackSequence, A: 2, B: 3, C: 3},
	} {
		h := &handMade{args: 2, nregs: 5, instrs: []bytecode.Instr{
			{Op: bytecode.OpNop},
			{Op: bytecode.OpMove, A: 2, B: 1},
			{Op: bytecode.OpMove, A: 3, B: 1},
			{Op: bytecode.OpMove, A: 4, B: 1},
			in,
			{Op: bytecode.OpReturn, A: 1},
			{Op: bytecode.OpBuildTuple, A: 6, B: 2, C: 3},
			{Op: bytecode.OpReturn, A: 6},
		}, handlers: []bytecode.Handler{{Start: 4, End: 5, Target: 6, Reg: 5}}}
		if name == "inside" {
			h.instrs[2].B = 0
		}
		co, msg := h.load(ts)
		if co.IsNULL() {
			t.Fatalf("%s: %s", name, msg)
		}
		PyDict_SetItemString(ts, ns, name, co)
	}
	PyDict_SetItemString(ts, ns, "__builtins__", ts.interp.builtins.value())
	src := `
import types
def fails(n):
    yield from range(1, n + 1)
    raise KeyError
class NoIter:
    def __repr__(self): return 'NoIter'
def run(code, *makes):
    f = types.FunctionType(code, {})
    for make in makes:
        for i in range(3):
            r = f(make(), '-')
            assert len(r) == 3
            out.append(' '.join('it' if type(x) in (tuple, types.GeneratorType) else str(x) for x in r))
out = []
run(sequence, NoIter, lambda: fails(0), lambda: (1, 2), lambda: [1, 2], lambda: (1, 2, 3, 4), lambda: iter([1, 2, 3, 4]), lambda: fails(2), lambda: fails(3))
run(star, NoIter, lambda: fails(0), lambda: (), lambda: (1,), lambda: fails(1), lambda: fails(5))
run(inside, NoIter, lambda: (1,), lambda: (1, 2), lambda: fails(1), lambda: fails(3))
assert all(out[i] == out[i+1] == out[i+2] for i in range(0, len(out), 3))
out = '\n'.join(out[::3])
`
	res := PyRun_StringFlags(ts, []byte(src), Py_file_input, ns, ns, nil)
	if res.IsNULL() {
		t.Fatal(marshalTestError(ts))
	}
	want := `- - -
- - -
1 2 -
1 2 -
1 2 3
1 2 3
1 2 -
1 2 3
- - -
- - -
- - -
1 [] -
1 - -
1 - -
- NoIter -
1 it -
1 2 -
1 it -
1 2 3`
	if got := asStr(PyDict_GetItemString(ts, ns, "out")).goString(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
