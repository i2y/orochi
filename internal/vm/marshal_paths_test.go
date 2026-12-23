package vm

import (
	"encoding/binary"
	"fmt"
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
	tables := &PyCodeObject{coFirstlineno: 1, coExceptiontable: h.handlers}
	tables.coPositions.Store(&positions)
	con := &marshalCodeConstructor{
		filename: PyUnicode_FromString("<hand>"), name: name, qualname: name,
		flags: h.flags | CO_OPTIMIZED | CO_NEWLOCALS, code: PyBytes_FromString(string(code)), firstlineno: 1,
		linetable: marshal_linetable(tables), consts: PyTuple_Pack(h.consts...), names: strs(h.names),
		localsplusnames: strs(locals), localspluskinds: PyBytes_FromString(strings.Repeat("\x66", h.cells) + strings.Repeat("\x26", h.args-h.cells)),
		argcount: h.args, stacksize: h.nregs, exceptiontable: marshal_exceptiontable(tables),
	}
	if r_code_validate(ts, con) != 0 {
		return NULL, marshalTestError(ts)
	}
	co := r_code_new(ts, con)
	if co.IsNULL() {
		return NULL, marshalTestError(ts)
	}
	return co, ""
}

// handMadeCases are code objects with a register that holds what an instruction
// expects on some of its paths only. fix changes the code to one that is right on
// every path.
var handMadeCases = []struct {
	name string
	code func() *handMade
	fix  func(*handMade)
	want string
}{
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
