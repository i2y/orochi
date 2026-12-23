package compiler

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/parser"
)

// legacyMarkFusionFlags is the compiler-time specialization of the commit
// before the loader pass. The corpus test keeps it here only to prove that
// the move did not change the instructions that execution sees.
func legacyMarkFusionFlags(instrs []bytecode.Instr, handlers []bytecode.Handler) {
	n := len(instrs)
	if n == 0 {
		return
	}
	entry := make([]bool, n)
	mark := func(pc int32) {
		if pc >= 0 && int(pc) < n {
			entry[pc] = true
		}
	}
	mark(0)
	for _, in := range instrs {
		kinds := bytecode.OperandKinds[in.Op]
		for field, kind := range kinds {
			if kind != bytecode.OperandJump {
				continue
			}
			switch field {
			case 0:
				mark(in.A)
			case 1:
				mark(in.B)
			case 2:
				mark(in.C)
			}
		}
	}
	for _, h := range handlers {
		mark(h.Start)
		mark(h.End)
		mark(h.Target)
	}
	nonentry := func(pc int) bool { return pc < n && !entry[pc] }
	branchOn := func(pc int, reg int32) bool {
		return nonentry(pc) && (instrs[pc].Op == bytecode.OpJumpIfTrue || instrs[pc].Op == bytecode.OpJumpIfFalse) && instrs[pc].A == reg
	}
	compare := func(op bytecode.Op) bool { return op >= bytecode.OpLt && op <= bytecode.OpGe }
	for pc := range instrs {
		in := &instrs[pc]
		if !nonentry(pc + 1) {
			continue
		}
		next := &instrs[pc+1]
		if in.Op == bytecode.OpMove && next.Op == bytecode.OpMove {
			in.Flags |= bytecode.InstrFlagMoveChain
		}
		switch in.Op {
		case bytecode.OpLoadConst:
			if (next.Op == bytecode.OpAdd || next.Op == bytecode.OpSubtract || compare(next.Op)) && (next.B == in.A || next.C == in.A) {
				branch := compare(next.Op) && branchOn(pc+2, next.A)
				if form, ok := bytecode.ConstFormOf(next.Op); ok && next.Op != bytecode.OpMultiply && next.C == in.A && next.B != in.A && in.A < 1<<15 && in.B < 1<<16 {
					*in = bytecode.Instr{Op: form, A: next.A, B: next.B, C: in.A<<16 | in.B}
				} else {
					in.Flags |= bytecode.InstrFlagFusedNext
				}
				if branch {
					in.Flags |= bytecode.InstrFlagFusedBranch
				}
			}
		case bytecode.OpLoadGlobal:
			if next.Op == bytecode.OpLoadNull {
				in.Flags |= bytecode.InstrFlagFusedNext
			}
		case bytecode.OpLoadMethod:
			if next.Op == bytecode.OpCall && next.B == in.A {
				in.Flags |= bytecode.InstrFlagFusedCall
			}
		case bytecode.OpLt, bytecode.OpLe, bytecode.OpEq, bytecode.OpNe, bytecode.OpGt, bytecode.OpGe,
			bytecode.OpIs, bytecode.OpIsNot:
			if branchOn(pc+1, in.A) {
				in.Flags |= bytecode.InstrFlagFusedBranch
			}
		}
	}
}

// loadsFor reports whether load, an instruction of specialized code, loads a
// constant and runs next, the comparison after it.
func loadsFor(load, next bytecode.Instr) bool {
	if _, ok := bytecode.ConstFormBase(load.Op.Base()); ok {
		return true
	}
	return load.Op == bytecode.OpLoadConst && load.Flags&bytecode.InstrFlagFusedNext != 0
}

// TestSpecializeRoundTripLibCorpus compiles every valid Python module of
// CPython's Lib and checks both directions of the loader's specialization:
// the specific forms validate, and applying every inverse restores the
// compiler's generic instructions exactly.
func TestSpecializeRoundTripLibCorpus(t *testing.T) {
	root := filepath.Join("..", "..", "third_party", "cpython-src", "Lib")
	if _, err := os.Stat(root); err != nil {
		t.Skip("CPython source not present")
	}
	var files []string
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		intentionallyInvalid := strings.HasPrefix(filepath.Base(path), "bad") ||
			strings.Contains(filepath.ToSlash(path), "/badsyntax/")
		if !d.IsDir() && strings.HasSuffix(path, ".py") && !intentionallyInvalid {
			files = append(files, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	modules, codeObjects, rewritten := 0, 0, 0
	unpacked, beside, jumps := 0, 0, 0
	var checkCode func(co *bytecode.Code, owner string)
	checkCode = func(co *bytecode.Code, owner string) {
		codeObjects++
		specialized := slices.Clone(co.Instrs)
		pool := bytecode.Specialize(specialized, co.Handlers, len(co.LocalsPlusNames), len(co.Consts))
		legacy := slices.Clone(co.Instrs)
		legacyMarkFusionFlags(legacy, co.Handlers)
		// The forms the loader gained after the compiler's fusion moved
		// there have no legacy counterpart: the stage-2 constant forms and
		// the unpacking fusion of FOR_ITER.
		withoutStage2Forms := slices.Clone(specialized)
		for i := range withoutStage2Forms {
			// Nor has the form of a comparison of two ints that runs its jump.
			withoutStage2Forms[i].Op = withoutStage2Forms[i].Op.Base()
			if withoutStage2Forms[i].Op == bytecode.OpMultiplyConst || withoutStage2Forms[i].Op == bytecode.OpGetItemConst {
				in := withoutStage2Forms[i]
				withoutStage2Forms[i] = bytecode.Instr{Op: bytecode.OpLoadConst, A: in.C >> 16, B: in.C & 0xffff}
			}
			if withoutStage2Forms[i].Op == bytecode.OpBuildMap {
				withoutStage2Forms[i].Flags &^= bytecode.InstrFlagStarStarCall
			}
			if withoutStage2Forms[i].Op == bytecode.OpForIter {
				withoutStage2Forms[i].Flags &^= bytecode.InstrFlagForIterUnpack
			}
			// Nor have the loads of the small ints and of the common
			// constants that are values, which the loader makes loads of
			// constants after the code's constants, and the forms that
			// those then take.
			nconsts := int32(len(co.Consts))
			if in := withoutStage2Forms[i]; in.C&0xffff >= nconsts {
				if _, ok := bytecode.ConstFormBase(in.Op); ok {
					withoutStage2Forms[i] = bytecode.Instr{Op: bytecode.OpLoadConst, A: in.C >> 16, B: in.C & 0xffff}
				}
			}
			if in := withoutStage2Forms[i]; in.Op == bytecode.OpLoadConst && in.B >= nconsts {
				withoutStage2Forms[i] = bytecode.Instr{Op: bytecode.OpLoadInt, A: in.A, B: int32(pool[in.B-nconsts])}
				if b, ok := pool[in.B-nconsts].Common(); ok {
					withoutStage2Forms[i] = bytecode.Instr{Op: bytecode.OpLoadCommonConstant, A: in.A, B: b}
				}
			}
		}
		if !slices.Equal(withoutStage2Forms, legacy) {
			for i := range withoutStage2Forms {
				if withoutStage2Forms[i] != legacy[i] {
					t.Errorf("%s: %s instruction %d: specialize() without stage-2 forms = %v, compiler-time fusion was %v",
						owner, co.QualName, i, withoutStage2Forms[i], legacy[i])
					break
				}
			}
		}
		for i := range specialized {
			if specialized[i] != co.Instrs[i] {
				rewritten++
				break
			}
		}
		// Every comparison with its jump behind it has the form that runs both
		// for two ints, but for one that the load of its constant runs.
		for pc, in := range specialized {
			compares := in.Op.Base() >= bytecode.OpLt && in.Op.Base() <= bytecode.OpGe
			if _, ok := bytecode.ConstFormBase(in.Op.Base()); ok || compares && !(pc > 0 && loadsFor(specialized[pc-1], co.Instrs[pc])) {
				if in.Op.RunsNext() != (in.Flags&bytecode.InstrFlagFusedBranch != 0) {
					t.Errorf("%s: %s instruction %d: %s with the flags %d", owner, co.QualName, pc, in.Op, in.Flags)
				}
				if in.Op.RunsNext() {
					jumps++
				}
			} else if in.Op.RunsNext() {
				t.Errorf("%s: %s instruction %d: %s runs the instruction after it", owner, co.QualName, pc, in.Op)
			}
		}
		// Every loop that unpacks its items takes the step that makes no
		// tuple. Where the unpacking does not write over the register of the
		// item, that step leaves None in it, so nothing may read it.
		var live [][]uint64
		for pc := range co.Instrs[:max(len(co.Instrs)-1, 0)] {
			in, next := co.Instrs[pc], co.Instrs[pc+1]
			if in.Op != bytecode.OpForIter || next.Op != bytecode.OpUnpackSequence || next.B != in.A {
				continue
			}
			unpacked++
			if specialized[pc].Flags&bytecode.InstrFlagForIterUnpack == 0 {
				t.Errorf("%s: %s instruction %d: the loop makes a tuple for each item", owner, co.QualName, pc)
			}
			if next.A <= in.A && in.A < next.A+next.C {
				continue
			}
			beside++
			if live == nil {
				live = bytecode.LiveInRegisters(co, len(co.LocalsPlusNames))
			}
			if int(in.A) < len(co.LocalsPlusNames) {
				t.Errorf("%s: %s instruction %d: the item is in the register of a variable", owner, co.QualName, pc)
			} else if live[pc+2][in.A/64]&(1<<(in.A%64)) != 0 {
				t.Errorf("%s: %s instruction %d: the register of the item is read after the unpacking", owner, co.QualName, pc)
			}
		}
		sco := *co
		sco.Instrs = specialized
		if err := bytecode.ValidateSpecialized(&sco, pool); err != nil {
			t.Errorf("%s: specialized code of %s is invalid: %v", owner, co.QualName, err)
		}
		if generalized := bytecode.Generalize(specialized, len(co.Consts), pool); !slices.Equal(generalized, co.Instrs) {
			for i := range generalized {
				if generalized[i] != co.Instrs[i] {
					t.Errorf("%s: %s instruction %d: generalize(specialize()) = %v, want %v",
						owner, co.QualName, i, generalized[i], co.Instrs[i])
					break
				}
			}
		}
		var walkConst func(c *bytecode.Const)
		walkConst = func(c *bytecode.Const) {
			if c.Kind == bytecode.ConstCode && c.Code != nil {
				checkCode(c.Code, owner)
			}
			for i := range c.Items {
				walkConst(&c.Items[i])
			}
		}
		for i := range co.Consts {
			walkConst(&co.Consts[i])
		}
	}

	skipped := 0
	for _, file := range files {
		if filepath.Base(file) == "module_koi8_r.py" {
			// The parser does not implement the koi8-r codec yet;
			// the file cannot be compiled here at all.
			skipped++
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		mod, exc := parser.ParseString(src, file, parser.Py_file_input, nil, nil)
		if exc != nil {
			t.Errorf("%s: parse: %s: %s", file, exc.Type, exc.Msg)
			continue
		}
		co, ex := Compile(mod, file, "exec", nil, 0, src, nil)
		if ex != nil {
			t.Errorf("%s: compile: %s: %s", file, ex.Type, ex.Msg)
			continue
		}
		modules++
		checkCode(co, file)
	}
	if len(files) == 0 || modules+skipped != len(files) {
		t.Errorf("compiled %d of %d modules (%d skipped)", modules, len(files), skipped)
	}
	t.Logf("checked %d modules, %d code objects, %d with rewrites (%d known-encoding skip); %d loops unpack their items without a tuple, %d of them beside the item; %d comparisons run their jump", modules, codeObjects, rewritten, skipped, unpacked, beside, jumps)
	if jumps == 0 {
		t.Error("no comparison runs its jump")
	}
	if beside == 0 {
		t.Error("no loop has the item beside the registers of its unpacking, which this test is for")
	}
}
