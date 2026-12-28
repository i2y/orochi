package aot

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestRules checks the table of the rules: each accepted operation has a
// rule, each rule an emitter (but the last one of LoadAttr, which only says
// why it is not compiled, and the one of LoadName, which gives types to the
// code of a module, which is analyzed and not compiled). The rules of Yield are
// for the instructions that take the items of a generator expression in place.
func TestRules(t *testing.T) {
	noEmitter := map[bytecode.Op]bool{bytecode.OpLoadAttr: true, bytecode.OpLoadName: true}
	for i, rules := range rulesOf {
		op := bytecode.Op(i)
		if acceptedOp[op] && len(rules) == 0 {
			t.Errorf("no rule for the accepted operation %s", op)
		}
		if !acceptedOp[op] && len(rules) > 0 && !noEmitter[op] && op != bytecode.OpYield {
			t.Errorf("a rule for %s, which is not in AcceptedOps", op)
		}
		for _, r := range rules {
			if r.infer == nil || r.emit == nil && !noEmitter[op] {
				t.Errorf("a rule for %s without its half", op)
			}
		}
	}
}

// withRules runs f with rules before the others.
func withRules(rules []rule, f func()) {
	saved := rulesOf
	defer func() { rulesOf = saved }()
	for i := range rules {
		for _, op := range rules[i].ops {
			rulesOf[op] = append([]*rule{&rules[i]}, rulesOf[op]...)
		}
	}
	f()
}

// TestGenericOperation checks the Go of a generic operation (funcGen.generic)
// with a rule for the test alone, the subscript of a str: the locals that the
// frame has not are written before the call, and the instruction; the
// exception unwinds from the instruction; where the code may not go on, the
// live temporaries and the result are written, and not the locals. Whether the
// object that it gives is None is a test at run time.
func TestGenericOperation(t *testing.T) {
	rules := []rule{{
		ops: ops(bytecode.OpGetItem),
		infer: func(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
			if st.typ(in.B).Kind != KindStr {
				return opInfo{}, false
			}
			return opInfo{Class: opGeneric, Writes: []regType{{in.A, TypeObject}}, Flushes: true}, true
		},
		emit: func(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
			r := fg.temp("aotrt.Value")
			fg.generic(pc, genericOp{
				Call:    r + " = aotrt.GetItem(ts, f, " + strconv.Itoa(pc) + ", " + fg.box(pc, int(in.B)) + ", " + fg.box(pc, int(in.C)) + ")",
				Raised:  r + ".IsNULL()",
				Results: []regValue{{int(in.A), r}},
			})
			fg.assign(int(in.A), KindObject, r)
			return nil
		},
	}}
	withRules(rules, func() {
		m := genModule(t, "m", "m.py", "def f(s: str, i: int) -> int:\n    j = i + 1\n    if s[j] is not None:\n        i = 0\n    return j * (s[j] is None)\n")
		src, err := Generate([]GenModule{m}, GenOptions{Package: "gen", Framed: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, after, ok := bytes.Cut(src, []byte("func aotBody_m_Sf(")); ok {
			src = after
		}
		for _, want := range []string{
			"\taotrt.SetValue(f, 0, l0_s)\n\taotrt.SetInt(f, 1, l1_i)\n\taotrt.SetInt(f, 2, l2_j)\n\taotrt.SetPC(f, 3)\n" +
				"\tx0v = aotrt.GetItem(ts, f, 3, l0_s, aotrt.Int(l2_j))\n\tif x0v.IsNULL() {\n\t\treturn aotrt.ContinueError(ts, f, 3)\n\t}\n" +
				"\tif !aotrt.GoOn(ts, f) {\n\t\tgoto g3\n\t}\n",
			"g3:\n\taotrt.SetValue(f, 3, x0v)\n\treturn aotrt.Continue(ts, f, 4)\n",
			"\tif aotrt.IsNone(t3v) {\n",
			"\taotrt.SetInt(f, 1, l1_i)\n\taotrt.SetPC(f, 8)\n",
			"g8:\n\treturn aotStop_m_Sf_g8(ts, f, t3i, x0v)\n",
			"\taotrt.SetInt(f, 3, t3i)\n\taotrt.SetValue(f, 5, x0v)\n\treturn aotrt.Continue(ts, f, 9)\n",
			"\tt4b = aotrt.IsNone(t5v)\n",
		} {
			if !strings.Contains(string(src), want) {
				t.Errorf("the Go of the generic operation has no\n%s\n%s", want, src)
			}
		}
	})
}
