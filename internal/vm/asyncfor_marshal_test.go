package vm

import (
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// asyncForReaders has the functions that TestAsyncForEndFromMarshal changes.
const asyncForReaders = `async def loop(ag):
    async for x in ag: pass
    return 1
async def inside(ag):
    try:
        raise KeyError('outer')
    except KeyError:
        y = 2
        async for x in ag: pass
        return 1
async def count(n):
    for i in range(n): yield i
def run(co):
    try:
        co.send(None)
    except StopIteration as e:
        return 'returned ' + type(e.value).__name__
    except BaseException as e:
        return repr(e)
`

// TestAsyncForEndFromMarshal reads, copies and runs code that the compiler
// does not make: it reads the registers that the handler of an async for has
// for the exception after END_ASYNC_FOR, where the loop often ends without
// one. The register of the exception is NULL there, so nothing may read it.
func TestAsyncForEndFromMarshal(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, c := range []struct {
		name, function string
		// change changes co, whose END_ASYNC_FOR is at end, in the handler h.
		// The first LoadInt after the loop is at one.
		change func(co *PyCodeObject, h *bytecode.Handler, end, one int)
		want   string // the error of the check, or what run gives
	}{
		{"unchanged", "loop", func(co *PyCodeObject, h *bytecode.Handler, end, one int) {}, "returned int"},
		{"return of the exception", "loop", func(co *PyCodeObject, h *bytecode.Handler, end, one int) {
			co.code[one] = bytecode.Instr{Op: bytecode.OpReturn, A: h.Reg}
		}, "(Return): register r%d may be NULL"},
		{"raise of the exception", "loop", func(co *PyCodeObject, h *bytecode.Handler, end, one int) {
			co.code[one] = bytecode.Instr{Op: bytecode.OpReraise, A: h.Reg, B: -1}
		}, "(Reraise): register r%d may be NULL"},
		{"move of the exception", "loop", func(co *PyCodeObject, h *bytecode.Handler, end, one int) {
			co.code[one] = bytecode.Instr{Op: bytecode.OpMove, A: co.code[one].A, B: h.Reg}
		}, "(Return): register"},
		// The handler keeps the index of the instruction that raised, too.
		{"lasti", "loop", func(co *PyCodeObject, h *bytecode.Handler, end, one int) {
			for i := range co.coExceptiontable {
				if co.coExceptiontable[i].Target == h.Target {
					co.coExceptiontable[i].Lasti = true
				}
			}
			co.code[one] = bytecode.Instr{Op: bytecode.OpMove, A: co.code[one].A, B: h.Reg + 1}
		}, "returned int"},
		// END_ASYNC_FOR looks at another exception than that of its handler.
		{"other exception", "inside", func(co *PyCodeObject, h *bytecode.Handler, end, one int) {
			other := int32(co.coNlocalsplus + co.stacksize())
			co.coFramesize++
			exc := int32(-1)
			for i, in := range co.code[:end] {
				if in.Op == bytecode.OpPushExcInfo {
					exc = in.B
				} else if in.Op == bytecode.OpLoadInt && in.B == 2 {
					co.code[i] = bytecode.Instr{Op: bytecode.OpMove, A: other, B: exc}
				}
			}
			co.code[end].A = other
		}, "KeyError('outer')"},
	} {
		t.Run(c.name, func(t *testing.T) {
			module := marshalTestCompile(t, ts, asyncForReaders, "<async for>")
			var co *PyCodeObject
			walkTestCodeObjects(module, func(x *PyCodeObject) {
				if x.coQualname.goString() == c.function {
					co = x
				}
			})
			co.code = bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
			end := marshalTestFindOp(co, bytecode.OpEndAsyncFor)
			var h *bytecode.Handler
			for i := range co.coExceptiontable {
				if int(co.coExceptiontable[i].Target) == end {
					h = &co.coExceptiontable[i]
				}
			}
			one := end + 1
			for one < len(co.code) && co.code[one].Op != bytecode.OpLoadInt {
				one++
			}
			if end < 0 || h == nil || one == len(co.code) {
				t.Fatal("the compiler's code of the loop changed")
			}
			reg := h.Reg
			c.change(co, h, end, one)
			loaded, msg := marshalTestLoad(ts, marshalTestDump(t, ts, module.value(), Py_MARSHAL_VERSION))
			copied := PyObject_CallMethodNoArgs(ts, co.value(), PyUnicode_InternFromString(ts, "replace").value())
			copyMsg := ""
			if copied.IsNULL() {
				copyMsg = formatExceptionForPanic(ts)
				PyErr_Clear(ts)
			}
			if strings.HasPrefix(c.want, "(") {
				want := strings.ReplaceAll(c.want, "%d", strconv.Itoa(int(reg)))
				if !loaded.IsNULL() || !strings.Contains(msg, want) {
					t.Errorf("marshal.loads: %q, want an error with %q", msg, want)
				}
				if !copied.IsNULL() || !strings.Contains(copyMsg, want) {
					t.Errorf("code.replace: %q, want an error with %q", copyMsg, want)
				}
				return
			}
			if loaded.IsNULL() || copied.IsNULL() {
				t.Fatalf("marshal.loads: %q, code.replace: %q", msg, copyMsg)
			}
			globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
			if PyEval_EvalCode(ts, loaded, asDict(globals), globals).IsNULL() {
				t.Fatal(formatExceptionForPanic(ts))
			}
			for _, tracing := range []string{"None", "lambda *a: None"} {
				src := "import sys\nsys.settrace(" + tracing + ")\nr = run(" + c.function + "(count(3)))\nsys.settrace(None)\n"
				if PyEval_EvalCode(ts, marshalTestCompile(t, ts, src, "<run>").value(), asDict(globals), globals).IsNULL() {
					t.Fatal(formatExceptionForPanic(ts))
				}
				if got := asStr(PyDict_GetItemString(ts, globals, "r")).goString(); got != c.want {
					t.Errorf("with the trace function %s: %s, want %s", tracing, got, c.want)
				}
			}
		})
	}
}
