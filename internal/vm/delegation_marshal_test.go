package vm

import (
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

const delegationReaders = `
def down(it):
    try: r = yield from it
    except KeyError: return 7
    return r
async def loop(it):
    async for x in it: pass
    return 1
async def values(a):
    try: yield a
    except KeyError: return
`

// TestDelegationFromMarshal reads and copies code that the compiler does not
// make: it reads registers that a chain of generators, an async for and the yield
// of an async generator leave without a value (bytecode.UnsetForHandler), or shows
// the awaitable that an async for does not make (anextInit).
func TestDelegationFromMarshal(t *testing.T) {
	ts := newInitializedThreadState(t)
	type instrs = []bytecode.Instr
	// rename puts the register to in place of from in the operands A and B of
	// the instructions at pcs.
	rename := func(c instrs, from, to int32, pcs ...int) {
		for _, pc := range pcs {
			if c[pc].A == from {
				c[pc].A = to
			}
			if c[pc].B == from {
				c[pc].B = to
			}
		}
	}
	for _, c := range []struct {
		name, function string
		// change changes the code c, whose first SEND, or
		// INTRINSIC_ASYNC_GEN_WRAP, is at pc. The register free is not used, and
		// has None from the start.
		change func(c instrs, pc int, free int32)
		want   string // the error, with %d for the register free, or ""
	}{
		{"unchanged", "down", func(c instrs, pc int, free int32) {}, ""},
		{"unchanged", "loop", func(c instrs, pc int, free int32) {}, ""},
		{"unchanged", "values", func(c instrs, pc int, free int32) {}, ""},
		{"another register for what is sent", "down", func(c instrs, pc int, free int32) {
			rename(c, c[pc].A, free, pc-1, pc, pc+1, pc+3, delegationFind(c, bytecode.OpCleanupThrow))
		}, ""},
		{"what is sent, in the handler of the SEND", "down", func(c instrs, pc int, free int32) {
			rename(c, c[pc].A, free, pc-1, pc, pc+1, pc+3, delegationFind(c, bytecode.OpCleanupThrow))
			c[delegationFind(c, bytecode.OpLoadInt)] = bytecode.Instr{Op: bytecode.OpReturn, A: free}
		}, "(Return): register r%d may be NULL"},
		{"what is passed on, in the handler of the YIELD", "down", func(c instrs, pc int, free int32) {
			rename(c, c[pc].A, free, pc-1, pc, pc+1, pc+3, delegationFind(c, bytecode.OpCleanupThrow))
			c[delegationFind(c, bytecode.OpCleanupThrow)] = bytecode.Instr{Op: bytecode.OpReturn, A: free}
		}, "(Return): register r%d may be NULL"},
		{"a SEND to what it sends", "down", func(c instrs, pc int, free int32) { c[pc].B = c[pc].A }, "(Send): bad operands"},
		{"another register for the next value", "down", func(c instrs, pc int, free int32) { c[pc+1].A = free }, "(Send): bad operands"},
		{"what is passed on as the iterator", "down", func(c instrs, pc int, free int32) { c[pc+1].C = c[pc].A }, "(Send): bad operands"},
		{"the awaitable of an async for in another register", "loop", func(c instrs, pc int, free int32) {
			c[pc-1] = bytecode.Instr{Op: bytecode.OpMove, A: c[pc].A, B: c[pc].B}
		}, "may hold the awaitable of an async for"},
		{"the awaitable of an async for in a variable", "loop", func(c instrs, pc int, free int32) {
			c[pc-2].A, c[pc].B, c[pc+1].C = 0, 0, 0
		}, "writes the awaitable of an async for to the variable r0"},
		{"the awaitable of an async for twice", "loop", func(c instrs, pc int, free int32) {
			c[pc+3] = bytecode.Instr{Op: bytecode.OpNop}
			c[delegationFind(c, bytecode.OpJumpBackward)].A = int32(pc - 1)
		}, "(Send): register r3 may be NULL"},
		{"a wrapped value that is not the one that the YIELD yields", "values", func(c instrs, pc int, free int32) { c[pc+1].B = 0 }, "(Intrinsic1): bad operands"},
		{"the wrapped value, in the handler of the YIELD", "values", func(c instrs, pc int, free int32) {
			rename(c, c[pc].A, free, pc-1, pc, pc+1)
			c[delegationFind(c, bytecode.OpPopExcept)+2].A = free
		}, "(Return): register r%d may be NULL"},
		{"the wrapped value after the YIELD", "values", func(c instrs, pc int, free int32) {
			c[pc+1].A = free
			c[pc+2] = bytecode.Instr{Op: bytecode.OpReturn, A: c[pc].A}
		}, "(Return): register r1 may be NULL"},
		{"the sent value after the YIELD", "values", func(c instrs, pc int, free int32) {
			c[pc+1].A = free
			c[pc+2] = bytecode.Instr{Op: bytecode.OpReturn, A: free}
		}, ""},
	} {
		t.Run(c.function+": "+c.name, func(t *testing.T) {
			module := marshalTestCompile(t, ts, delegationReaders, "<delegation>")
			var co *PyCodeObject
			walkTestCodeObjects(module, func(x *PyCodeObject) {
				if x.coQualname.goString() == c.function {
					co = x
				}
			})
			co.code = bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
			op := bytecode.Op(bytecode.OpSend)
			if c.function == "values" {
				op = bytecode.OpIntrinsic1
			}
			free := int32(co.coNlocalsplus + co.coStacksize)
			co.coStacksize++
			if co.code[1] != (bytecode.Instr{Op: bytecode.OpNop}) {
				t.Fatal("the compiler's code changed")
			}
			co.code[1] = bytecode.Instr{Op: bytecode.OpLoadNone, A: free}
			c.change(co.code, delegationFind(co.code, op), free)

			loaded, msg := marshalTestLoad(ts, marshalTestDump(t, ts, module.value(), Py_MARSHAL_VERSION))
			copied := PyObject_CallMethodNoArgs(ts, co.value(), PyUnicode_InternFromString(ts, "replace").value())
			copyMsg := ""
			if copied.IsNULL() {
				copyMsg = formatExceptionForPanic(ts)
				PyErr_Clear(ts)
			}
			want := strings.ReplaceAll(c.want, "%d", strconv.Itoa(int(free)))
			if loaded.IsNULL() != (want != "") || !strings.Contains(msg, want) {
				t.Errorf("marshal.loads: %q, want an error with %q", msg, want)
			}
			if copied.IsNULL() != (want != "") || !strings.Contains(copyMsg, want) {
				t.Errorf("code.replace: %q, want an error with %q", copyMsg, want)
			}
		})
	}
}

// delegationFind returns the first instruction with the operation op.
func delegationFind(c []bytecode.Instr, op bytecode.Op) int {
	for pc := range c {
		if c[pc].Op == op {
			return pc
		}
	}
	panic("no " + op.String())
}
