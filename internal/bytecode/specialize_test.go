package bytecode

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// TestHasSpecialForm compares Specialize, which passes over the instructions
// that no rule can match, with a pass that tries every rule at every
// instruction, on random instructions whose registers and jumps often meet.
// It compares the entries that fusionEntries finds with those that the
// operands of every instruction give, too.
func TestHasSpecialForm(t *testing.T) {
	everyOperand := func(instrs []Instr) []bool {
		entry := make([]bool, len(instrs))
		entry[0] = true
		for _, in := range instrs {
			for field, value := range [...]int32{in.A, in.B, in.C} {
				if OperandKinds[in.Op][field] == OperandJump {
					entry[value] = true
				}
			}
		}
		return entry
	}
	everyRule := func(instrs []Instr, nlocals, nconsts int) (pool []PoolConst) {
		s := &specializationState{instrs: instrs, entry: everyOperand(instrs), nlocals: nlocals}
		for pc := range instrs {
			in := &instrs[pc]
			p, pooled := poolConstOf(in)
			index := 0
			if pooled {
				if index = slices.Index(pool, p); index < 0 {
					index = len(pool)
				}
				in.Op, in.B = OpLoadConst, int32(nconsts+index)
			}
			for i := range specializationRules {
				if specializationRules[i].match(s, pc) {
					specializationRules[i].rewrite(s, pc)
				}
			}
			if pooled {
				if in.Op == OpLoadConst && in.Flags == 0 {
					*in = p.load(in.A)
				} else if index == len(pool) {
					pool = append(pool, p)
				}
			}
		}
		return pool
	}
	// The operations that rules look at come often.
	often := []Op{OpLoadConst, OpLoadInt, OpLoadCommonConstant, OpAdd, OpMultiply, OpGetItem, OpLt, OpGe, OpEq, OpIs, OpIsNot,
		OpJumpIfTrue, OpJumpIfFalse, OpLoadGlobal, OpLoadNull, OpLoadMethod, OpCall, OpMove, OpForIter, OpUnpackSequence, OpBuildMap, OpDictMerge, OpCallEx}
	rng := rand.New(rand.NewPCG(1, 2))
	rewritten := make(map[Op]int)
	for range 20000 {
		instrs := make([]Instr, 12)
		for i := range instrs {
			op := Op(rng.IntN(int(opCount)))
			if rng.IntN(4) != 0 {
				op = often[rng.IntN(len(often))]
			}
			instrs[i] = Instr{Op: op, A: int32(rng.IntN(4)), B: int32(rng.IntN(4)), C: int32(rng.IntN(4))}
			if op == OpLoadCommonConstant {
				instrs[i].B += CommonConstantNone
			}
			for field, kind := range OperandKinds[op] {
				if kind == OperandJump {
					*[]*int32{&instrs[i].A, &instrs[i].B, &instrs[i].C}[field] = int32(rng.IntN(len(instrs)))
				}
			}
			// f(**name): the four instructions seldom come by chance.
			if i >= 3 && rng.IntN(20) == 0 {
				copy(instrs[i-3:], []Instr{{Op: OpBuildMap, A: 5}, {Op: OpMove, A: 6, B: 1}, {Op: OpDictMerge, A: 5, B: 6, C: 2}, {Op: OpCallEx, A: 2, B: 2}})
			}
		}
		if entry := fusionEntries(instrs, nil); !slices.Equal(entry, everyOperand(instrs)) {
			t.Fatalf("the entries of\n%v\nare %v, want %v", instrs, entry, everyOperand(instrs))
		}
		want := slices.Clone(instrs)
		wantPool := everyRule(want, 2, 3)
		got := slices.Clone(instrs)
		if pool := Specialize(got, nil, 2, 3); !slices.Equal(got, want) || !slices.Equal(pool, wantPool) {
			t.Fatalf("Specialize of\n%v\ngives\n%v %v, want\n%v %v", instrs, got, pool, want, wantPool)
		}
		for i := range got {
			if got[i] != instrs[i] {
				rewritten[instrs[i].Op]++
			}
		}
	}
	for _, op := range []Op{OpLoadConst, OpLoadInt, OpLoadCommonConstant, OpLt, OpEq, OpIs, OpIsNot, OpLoadGlobal, OpLoadMethod, OpMove, OpForIter, OpBuildMap} {
		if rewritten[op] == 0 {
			t.Errorf("no %s has got a special form", op)
		}
	}
}
