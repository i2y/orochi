package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// The values that a register, a local or an entry of the stack can have at a
// place are a set of the places that made them: the instruction pc of orochi's
// as pc<<8 plus the number of the result, or one of these.
const (
	valueArgument = -1 << 8  // minus the local
	valueHandler  = -1 << 24 // minus twice the instruction of the handler, plus 1 for lasti
	valueUnit     = 1 << 28  // plus the code unit, for what no instruction of orochi's makes
)

type valueSet []int32

func (s valueSet) join(o valueSet) valueSet {
	if len(o) == 0 || slices.Equal(s, o) {
		return s
	}
	r := slices.Concat(s, o)
	slices.Sort(r)
	return slices.Compact(r)
}

func joinStates(a, b []valueSet) ([]valueSet, bool) {
	changed := false
	r := slices.Clone(a)
	for i := range r {
		if r[i] = r[i].join(b[i]); len(r[i]) != len(a[i]) {
			changed = true
		}
	}
	return r, changed
}

// registerOperands returns the registers that in takes from the stack, the
// lowest entry first; -1 is an entry that is not a register of its own.
func registerOperands(in *bytecode.Instr) []int32 {
	run := func(first, n int32) (r []int32) {
		for i := range n {
			r = append(r, first+i)
		}
		return r
	}
	switch in.Op {
	case bytecode.OpStoreDeref, bytecode.OpStoreName, bytecode.OpStoreGlobal, bytecode.OpDeleteAttr, bytecode.OpReturn,
		bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone, bytecode.OpPopExcept,
		bytecode.OpReraise:
		return []int32{in.A}
	case bytecode.OpLoadAttr, bytecode.OpLoadMethod, bytecode.OpLoadSpecial, bytecode.OpNegative, bytecode.OpPositive,
		bytecode.OpInvert, bytecode.OpNot, bytecode.OpToBool, bytecode.OpIntrinsic1, bytecode.OpConvertValue,
		bytecode.OpFormatSimple, bytecode.OpGetIter, bytecode.OpGetAIter, bytecode.OpGetYieldFromIter,
		bytecode.OpGetAwaitable, bytecode.OpGetANext, bytecode.OpUnpackSequence, bytecode.OpUnpackEx, bytecode.OpYield,
		bytecode.OpListAppend, bytecode.OpSetAdd, bytecode.OpListExtend, bytecode.OpSetUpdate, bytecode.OpDictUpdate,
		bytecode.OpDictMerge, bytecode.OpImportFrom, bytecode.OpMatchMapping, bytecode.OpMatchSequence, bytecode.OpGetLen,
		bytecode.OpLoadFromDictOrDeref, bytecode.OpLoadFromDictOrGlobals:
		return []int32{in.B}
	case bytecode.OpStoreAttr:
		return []int32{in.C, in.A}
	case bytecode.OpStoreItem:
		return []int32{in.C, in.A, in.B}
	case bytecode.OpDeleteItem:
		return []int32{in.A, in.B}
	case bytecode.OpBinarySlice:
		return []int32{in.B, in.C, in.C + 1}
	case bytecode.OpStoreSlice:
		return []int32{in.C, in.A, in.B, in.B + 1}
	case bytecode.OpRaise:
		return slices.DeleteFunc([]int32{in.A, in.B}, func(r int32) bool { return r < 0 })
	case bytecode.OpMapAdd, bytecode.OpBuildTemplate, bytecode.OpFormatWithSpec, bytecode.OpCheckExcMatch,
		bytecode.OpCheckEgMatch, bytecode.OpMatchKeys:
		return []int32{in.B, in.C}
	case bytecode.OpCall:
		return run(in.B, in.C+2)
	case bytecode.OpCallKw:
		return run(in.B, in.C+3)
	case bytecode.OpCallEx:
		return run(in.B, 4)
	case bytecode.OpLoadSuperAttr, bytecode.OpMatchClass:
		return run(in.B, 3)
	case bytecode.OpIntrinsic2:
		return run(in.B, 2)
	case bytecode.OpImportName:
		return run(in.C, 2)
	case bytecode.OpBuildTuple, bytecode.OpBuildList, bytecode.OpBuildSet, bytecode.OpBuildString, bytecode.OpBuildSlice:
		return run(in.B, in.C)
	case bytecode.OpBuildMap:
		return run(in.B, 2*in.C)
	case bytecode.OpBuildInterpolation:
		return run(in.B, 2+int32(in.Flags&1))
	case bytecode.OpForIter:
		return []int32{in.B, -1}
	case bytecode.OpSend:
		return []int32{in.B, -1, in.A}
	case bytecode.OpEndAsyncFor:
		return []int32{in.B, in.A}
	case bytecode.OpWithExceptStart:
		return []int32{in.B, in.B + 1, -1, -1, in.C}
	case bytecode.OpCleanupThrow:
		return []int32{-1, -1, -1, in.B}
	}
	switch in.Op {
	case bytecode.OpGetItem, bytecode.OpLt, bytecode.OpLe, bytecode.OpEq, bytecode.OpNe, bytecode.OpGt, bytecode.OpGe,
		bytecode.OpIs, bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn:
		return []int32{in.B, in.C}
	}
	if in.Op >= bytecode.OpAdd && in.Op <= bytecode.OpInplaceMatrixMultiply {
		return []int32{in.B, in.C}
	}
	return nil
}

// registerResults returns the registers that in writes, in the order in which
// the results are on the stack.
func registerResults(in *bytecode.Instr) []int32 {
	switch in.Op {
	case bytecode.OpLoadMethod, bytecode.OpLoadSpecial:
		return []int32{in.A, in.A + 1}
	case bytecode.OpLoadSuperAttr:
		if in.Flags&1 != 0 {
			return []int32{in.A, in.A + 1}
		}
	case bytecode.OpCheckEgMatch:
		return []int32{in.A + 1, in.A}
	case bytecode.OpUnpackSequence, bytecode.OpUnpackEx:
		n := in.C
		if in.Op == bytecode.OpUnpackEx {
			n = in.C&0xff + 1 + in.C>>8
		}
		var r []int32
		for i := range n {
			r = append(r, in.A+n-1-i)
		}
		return r
	}
	_, w := bytecode.RegEffects(nil, *in)
	return w
}

// registerValues returns the values of the registers before each instruction,
// nil for one that is not reached.
func registerValues(in *codeUnitsInput, p *cuProgram) [][]valueSet {
	states := make([][]valueSet, len(in.instrs))
	start := make([]valueSet, in.nregs)
	for i := range in.kinds {
		start[i] = valueSet{int32(valueArgument - i)}
	}
	states[0] = start
	todo := []int{0}
	flow := func(to int, s []valueSet) {
		if states[to] == nil {
			states[to] = slices.Clone(s)
		} else if joined, changed := joinStates(states[to], s); changed {
			states[to] = joined
		} else {
			return
		}
		if !slices.Contains(todo, to) {
			todo = append(todo, to)
		}
	}
	for len(todo) != 0 {
		pc := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		s, ins := slices.Clone(states[pc]), &in.instrs[pc]
		for i, h := range in.handlers {
			if int32(pc) >= h.Start && int32(pc) < h.End && !quiet[ins.Op] {
				e := slices.Clone(s)
				e[h.Reg] = valueSet{valueHandler - 2*h.Target}
				if h.Lasti {
					e[h.Reg+1] = valueSet{valueHandler - 2*h.Target + 1}
				}
				flow(int(in.handlers[i].Target), e)
				break
			}
		}
		if ins.Op == bytecode.OpMove || ins.Op == bytecode.OpToBool && (p.main[pc] == nil || p.main[pc].op != cpOpcode_TO_BOOL) {
			s[ins.A] = s[ins.B]
		} else {
			for i, r := range registerResults(ins) {
				s[r] = valueSet{int32(pc<<8 + i)}
			}
		}
		target, falls := bytecode.ControlFlow(ins)
		if target >= 0 {
			flow(target, s)
		}
		if falls {
			flow(pc+1, s)
		}
	}
	return states
}

// quiet are the register instructions of which that is true.
var quiet = map[bytecode.Op]bool{
	bytecode.OpPushExcInfo: true, bytecode.OpMove: true, bytecode.OpNop: true,
	bytecode.OpLoadConst: true, bytecode.OpLoadNone: true, bytecode.OpLoadNull: true,
	bytecode.OpLoadInt: true, bytecode.OpLoadCommonConstant: true,
}

// raisesNothing are the instructions at which no exception leaves for a
// handler.
var raisesNothing = map[int]bool{
	cpOpcode_PUSH_EXC_INFO: true, cpOpcode_STORE_FAST: true, cpOpcode_STORE_FAST_STORE_FAST: true,
	cpOpcode_STORE_FAST_LOAD_FAST: true, cpOpcode_LOAD_FAST: true, cpOpcode_LOAD_FAST_BORROW: true,
	cpOpcode_LOAD_FAST_LOAD_FAST: true, cpOpcode_LOAD_FAST_BORROW_LOAD_FAST_BORROW: true, cpOpcode_POP_TOP: true,
	cpOpcode_SWAP: true, cpOpcode_COPY: true, cpOpcode_PUSH_NULL: true, cpOpcode_LOAD_CONST: true, cpOpcode_LOAD_SMALL_INT: true,
	cpOpcode_LOAD_COMMON_CONSTANT: true, cpOpcode_NOP: true, cpOpcode_NOT_TAKEN: true,
	cpOpcode_LOAD_FAST_AND_CLEAR: true,
}

// checkOperands runs the code units of a code object on sets of values, and
// compares the operands of each operation with the registers of orochi's
// instruction. It returns what is wrong.
func checkOperands(in *codeUnitsInput, p *cuProgram) (wrong []string) {
	u := assembleUnits(in, p)
	registers := registerValues(in, p)
	report := func(unit int, s string, args ...any) {
		if len(wrong) < 5 {
			wrong = append(wrong, sprintfUnit(unit, s, args...))
		}
	}
	makers := make(map[int][]int) // the instructions of a unit
	for pc := range in.instrs {
		if p.main[pc] == nil || in.instrs[pc].Op == bytecode.OpToBool && p.main[pc].op != cpOpcode_TO_BOOL {
			continue // a comparison that returns a bool does it
		}
		unit := int(u.main[pc])
		makers[unit] = append(makers[unit], pc)
		if in.instrs[pc].Op == bytecode.OpNot && u.opcode(unit) == cpOpcode_TO_BOOL {
			makers[u.next(unit)] = append(makers[u.next(unit)], pc)
		}
	}
	lines := linetable_positions(u.linetable, in.firstlineno, u.len())
	// The line of the unit of an instruction is that of the instruction, as
	// f_lineno and f_lasti of a frame there show both.
	for pc := range in.instrs {
		if line, unit := in.positions[pc].Line, int(u.main[pc]); line >= 0 && pc >= in.first && registers[pc] != nil && lines[unit].Line != line {
			report(unit, "line %d, and instruction %d (%s) has line %d", lines[unit].Line, pc, in.instrs[pc].Op, line)
		}
	}
	type state struct {
		locals, stack []valueSet
	}
	n := u.len()
	states := make([]*state, n)
	handlers := make([]*[3]int, n) // target, depth, lasti
	entries := []byte(u.exceptiontable)
	varint := func() int {
		v := 0
		for {
			b := entries[0]
			entries = entries[1:]
			if v = v<<6 | int(b&63); b&64 == 0 {
				return v
			}
		}
	}
	for len(entries) != 0 {
		start, size, target, dl := varint(), varint(), varint(), varint()
		for i := start; i < start+size; i++ {
			if handlers[i] == nil {
				handlers[i] = &[3]int{target, dl >> 1, dl & 1}
			}
		}
	}
	start := &state{}
	for i := range in.kinds {
		start.locals = append(start.locals, valueSet{int32(valueArgument - i)})
	}
	states[0] = start
	todo := []int{0}
	flow := func(from, to int, s *state) {
		if to >= n {
			report(from, "goes to the end")
			return
		}
		old := states[to]
		if old == nil {
			states[to] = &state{slices.Clone(s.locals), slices.Clone(s.stack)}
		} else {
			if len(old.stack) != len(s.stack) {
				report(from, "stack of %d entries where %d has %d", len(s.stack), to, len(old.stack))
				return
			}
			locals, changed1 := joinStates(old.locals, s.locals)
			stack, changed2 := joinStates(old.stack, s.stack)
			if !changed1 && !changed2 {
				return
			}
			states[to] = &state{locals, stack}
		}
		if !slices.Contains(todo, to) {
			todo = append(todo, to)
		}
	}
	// The operands are checked when the sets do not change any more.
	final := false
	for len(wrong) == 0 {
		if len(todo) == 0 {
			if final {
				break
			}
			final = true
			for unit, s := range states {
				if s != nil {
					todo = append(todo, unit)
				}
			}
		}
		unit := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		s := &state{slices.Clone(states[unit].locals), slices.Clone(states[unit].stack)}
		op, arg := int(u.code[2*unit]), u.oparg(unit)
		if h := handlers[unit]; h != nil && !raisesNothing[op] {
			stack := slices.Clone(s.stack[:min(h[1], len(s.stack))])
			for len(stack) < h[1] {
				if u.opcode(h[0]) != cpOpcode_CALL_INTRINSIC_1 { // which reads the exception only
					report(unit, "stack lower than that of the handler")
					return wrong
				}
				stack = append(stack, valueSet{})
			}
			target := int32(-1)
			for i := range in.handlers {
				if b := p.handlers[i]; b != nil && int(b.start) == h[0] {
					target = in.handlers[i].Target
				}
			}
			e := &state{s.locals, stack}
			if h[2] != 0 {
				e.stack = append(e.stack, valueSet{valueHandler - 2*target + 1})
			}
			e.stack = append(e.stack, valueSet{valueHandler - 2*target})
			flow(unit, h[0], e)
		}
		next := unit + 1 + int(_PyOpcode_Caches[op])
		if op == cpOpcode_EXTENDED_ARG {
			flow(unit, next, s)
			continue
		}
		pop := func() valueSet {
			if len(s.stack) == 0 {
				report(unit, "empty stack")
				return nil
			}
			v := s.stack[len(s.stack)-1]
			s.stack = s.stack[:len(s.stack)-1]
			return v
		}
		peek := func(i int) valueSet {
			if i > len(s.stack) {
				report(unit, "stack without entry %d", i)
				return nil
			}
			return s.stack[len(s.stack)-i]
		}
		push := func(v valueSet) { s.stack = append(s.stack, v) }

		// The operands.
		maker := -1
		equal := func(a, b valueSet) bool { return !final || slices.Equal(a, b) }
		for _, pc := range makers[unit] {
			ins := &in.instrs[pc]
			if registers[pc] == nil || ins.Op == bytecode.OpMove || ins.Op == bytecode.OpMakeFunction {
				continue
			}
			ops := registerOperands(ins)
			if op == cpOpcode_CALL && ins.C == 1 && arg == 0 {
				ops = []int32{ins.B, ins.B + 2} // the argument is in the place of self
			}
			if len(ops) == 0 && len(registerResults(ins)) == 0 && maker >= 0 {
				continue
			}
			maker = pc
			if ins.Op == bytecode.OpNot && op == cpOpcode_UNARY_NOT {
				break // of a bool that another instruction made
			}
			for i, r := range ops {
				if r < 0 {
					continue
				}
				if got := peek(len(ops) - i); !equal(got, registers[pc][r]) {
					report(unit, "%s of instruction %d: operand %d is %v, and register %d has %v", _PyOpcode_OpName[op], pc, i, got, r, registers[pc][r])
				}
			}
			switch ins.Op {
			case bytecode.OpListAppend, bytecode.OpSetAdd, bytecode.OpMapAdd, bytecode.OpListExtend, bytecode.OpSetUpdate,
				bytecode.OpDictUpdate, bytecode.OpDictMerge:
				if got := peek(len(ops) + arg); !equal(got, registers[pc][ins.A]) {
					report(unit, "container of %s is %v, and register %d has %v", _PyOpcode_OpName[op], got, ins.A, registers[pc][ins.A])
				}
			case bytecode.OpReraise:
				if ins.B >= 0 {
					if got := peek(1 + arg); arg == 0 || !equal(got, registers[pc][ins.B]) {
						report(unit, "RERAISE %d has %v, and register %d has %v", arg, got, ins.B, registers[pc][ins.B])
					}
				}
			}
			break
		}
		result := func(i int) valueSet {
			if maker >= 0 {
				return valueSet{int32(maker<<8 + i)}
			}
			return valueSet{int32(valueUnit + unit)}
		}
		popped, pushed := _PyOpcode_num_popped(op, arg), _PyOpcode_num_pushed(op, arg)
		load := func(i int) {
			push(s.locals[i])
		}
		stores := makers[unit] // the instructions of the unit whose stores are to come
		store := func(i int) {
			v := pop()
			for n, pc := range stores {
				ins := &in.instrs[pc]
				if ins.Op != bytecode.OpMove || int(ins.A) != i || registers[pc] == nil {
					continue
				}
				if !equal(v, registers[pc][ins.B]) {
					report(unit, "%s of instruction %d stores %v in local %d, and register %d has %v", _PyOpcode_OpName[op], pc, v, i, ins.B, registers[pc][ins.B])
				}
				stores = stores[n+1:]
				break
			}
			s.locals[i] = v
		}
		jump, falls := -1, true
		switch op {
		case cpOpcode_LOAD_FAST, cpOpcode_LOAD_FAST_BORROW, cpOpcode_LOAD_FAST_CHECK:
			load(arg)
		case cpOpcode_LOAD_FAST_AND_CLEAR:
			load(arg)
			s.locals[arg] = valueSet{int32(valueUnit + unit)}
			for _, pc := range makers[unit] {
				if in.instrs[pc].Op == bytecode.OpMove {
					s.locals[arg] = valueSet{int32((pc + 1) << 8)}
				}
			}
		case cpOpcode_LOAD_FAST_LOAD_FAST, cpOpcode_LOAD_FAST_BORROW_LOAD_FAST_BORROW:
			load(arg >> 4)
			load(arg & 15)
		case cpOpcode_STORE_FAST:
			store(arg)
		case cpOpcode_STORE_FAST_LOAD_FAST:
			store(arg >> 4)
			load(arg & 15)
		case cpOpcode_STORE_FAST_STORE_FAST:
			store(arg >> 4)
			store(arg & 15)
		case cpOpcode_DELETE_FAST:
			s.locals[arg] = result(0)
		case cpOpcode_MAKE_CELL:
			if maker >= 0 { // not one of the prologue
				s.locals[arg] = result(0)
			}
		case cpOpcode_COPY:
			push(peek(arg))
		case cpOpcode_SWAP:
			if arg < 2 || arg > len(s.stack) {
				report(unit, "SWAP %d of %d entries", arg, len(s.stack))
				return wrong
			}
			top := len(s.stack) - 1
			s.stack[top], s.stack[top+1-arg] = s.stack[top+1-arg], s.stack[top]
		case cpOpcode_LOAD_GLOBAL:
			push(result(0))
			if arg&1 != 0 {
				push(valueSet{int32((maker + 1) << 8)})
			}
		case cpOpcode_END_SEND:
			v := pop()
			pop()
			pop()
			push(v)
		case cpOpcode_SET_FUNCTION_ATTRIBUTE:
			f := pop()
			pop()
			push(f)
		case cpOpcode_MAKE_FUNCTION:
			pop()
			push(valueSet{int32(makers[unit][0] << 8)})
		case cpOpcode_PUSH_EXC_INFO:
			e := pop()
			push(result(0))
			push(e)
		case cpOpcode_RETURN_VALUE:
			pop()
		case cpOpcode_FOR_ITER:
			push(result(0))
		case cpOpcode_CHECK_EXC_MATCH:
			pop()
			push(result(0))
		case cpOpcode_LIST_APPEND, cpOpcode_SET_ADD, cpOpcode_LIST_EXTEND, cpOpcode_SET_UPDATE, cpOpcode_DICT_UPDATE,
			cpOpcode_DICT_MERGE, cpOpcode_MAP_ADD, cpOpcode_RERAISE:
			for range popped - pushed {
				pop()
			}
		case cpOpcode_GET_ANEXT, cpOpcode_GET_LEN, cpOpcode_IMPORT_FROM, cpOpcode_MATCH_KEYS, cpOpcode_MATCH_MAPPING,
			cpOpcode_MATCH_SEQUENCE, cpOpcode_WITH_EXCEPT_START:
			for i := range pushed - popped {
				push(result(i))
			}
		case cpOpcode_CLEANUP_THROW:
			pop()
			pop()
			push(result(0))
		case cpOpcode_SEND:
			pop()
			push(result(0))
		default:
			for range popped {
				pop()
			}
			for i := range pushed {
				push(result(i))
			}
		}
		switch op {
		case cpOpcode_JUMP_FORWARD:
			jump, falls = next+arg, false
		case cpOpcode_JUMP_BACKWARD, cpOpcode_JUMP_BACKWARD_NO_INTERRUPT:
			jump, falls = next-arg, false
		case cpOpcode_FOR_ITER, cpOpcode_SEND, cpOpcode_POP_JUMP_IF_FALSE, cpOpcode_POP_JUMP_IF_TRUE,
			cpOpcode_POP_JUMP_IF_NONE, cpOpcode_POP_JUMP_IF_NOT_NONE:
			jump = next + arg
		case cpOpcode_RETURN_VALUE:
			falls = false
			if len(s.stack) != 0 {
				report(unit, "return with %d entries", len(s.stack))
			}
		case cpOpcode_RAISE_VARARGS, cpOpcode_RERAISE:
			falls = false
		}
		if len(wrong) != 0 {
			break
		}
		if jump >= 0 {
			flow(unit, jump, s)
		}
		if falls {
			flow(unit, next, s)
		}
	}
	return wrong
}

func sprintfUnit(unit int, s string, args ...any) string {
	return fmt.Sprintf("unit %d: ", unit) + fmt.Sprintf(s, args...)
}

// codeUnitsLibrary are modules of the standard library with all kinds of code.
var codeUnitsLibrary = []string{"_pydatetime", "_pydecimal", "_pyio", "argparse", "ast", "asyncio/base_events", "asyncio/taskgroups",
	"configparser", "contextlib", "dataclasses", "difflib", "enum", "functools", "http/client", "inspect", "ipaddress", "locale",
	"logging/__init__", "mailbox", "pdb", "pickle", "pydoc", "subprocess", "tarfile", "tempfile", "textwrap", "tokenize",
	"traceback", "typing", "unittest/mock", "urllib/request", "xml/etree/ElementTree", "zipfile/__init__"}

// TestCodeUnitsOperands checks that the code units are a program for CPython's
// stack that computes what orochi's instructions do: each operation finds the
// values in its registers on the stack, in CPython's order, and has the line of
// its instruction. OROCHI_CODEUNITS_ALL is 1 for the whole library, or a folder
// with other Python files.
func TestCodeUnitsOperands(t *testing.T) {
	ts := newInitializedThreadState(t)
	root := filepath.Join("..", "..", "stdlib", "lib")
	files := codeUnitsLibrary
	all := os.Getenv("OROCHI_CODEUNITS_ALL")
	if all != "" {
		files = nil
		if all != "1" {
			root = filepath.Clean(all)
		}
		if err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
			if name, ok := strings.CutSuffix(path, ".py"); ok && !strings.Contains(path, "bad") {
				files = append(files, strings.TrimPrefix(name, root+"/"))
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	objects, simple, wrong := 0, 0, 0
	why := make(map[string]int)
	for _, file := range files {
		src, err := os.ReadFile(filepath.Join(root, file+".py"))
		if err != nil {
			t.Fatal(err)
		}
		module := Py_CompileStringExFlags(ts, src, file, Py_file_input, nil, -1)
		if module.IsNULL() {
			if all == "" || all == "1" {
				t.Fatalf("%s: %s", file, marshalTestError(ts))
			}
			t.Logf("%s: left out: %s", file, marshalTestError(ts))
			continue
		}
		walkTestCodeObjects(asCode(module), func(co *PyCodeObject) {
			objects++
			in, _ := co.unitsInput().split()
			handlerAt := in.handlerAt()
			tr := newTranslator(in, handlerAt)
			p := (*cuProgram)(nil)
			if tr != nil {
				p = tr.translate()
			}
			if p == nil {
				simple++
				reason, pc := "too large", int32(0)
				if tr != nil {
					reason, pc = tr.why, tr.pc
				}
				if why[reason]++; why[reason] <= 3 {
					t.Logf("%s: %s, line %d: no program: %s at %d", file, co.coQualname.goString(), int(co.coFirstlineno), reason, pc)
				}
				return
			}
			for i, s := range checkOperands(in, p) {
				if wrong++; i < 2 && wrong < 40 {
					t.Errorf("%s: %s, line %d: %s", file, co.coQualname.goString(), int(co.coFirstlineno), s)
				}
			}
		})
	}
	t.Logf("%d code objects, %d without a program, %d wrong", objects, simple, wrong)
	t.Log(why)
	if simple != 0 {
		t.Errorf("%d of %d code objects have no program", simple, objects)
	}
}

// TestCodeUnitsProgramFound checks code whose handler or operand has a value of
// the stack under two registers, or under others that began before it.
func TestCodeUnitsProgramFound(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, src := range []string{
		"def f(x):\n try: x()\n except* A as e: x(e)\n except* D: x = 1\n else: x()\n return x\n",
		"def f(x):\n try: x()\n except* A as e: x(e)\n except* D: y = 1\n",
		"def f(x):\n match x:\n  case {'a': 1, **k}: return k\n",
		"def f(x):\n match x:\n  case {'a': [1, *r], **k} if r: return k\n",
	} {
		module := Py_CompileStringExFlags(ts, []byte(src), "f", Py_file_input, nil, -1)
		if module.IsNULL() {
			t.Fatal(marshalTestError(ts))
		}
		walkTestCodeObjects(asCode(module), func(co *PyCodeObject) {
			in, _ := co.unitsInput().split()
			p := stackProgram(in, in.handlerAt())
			if p == nil {
				t.Errorf("no program for\n%s", src)
				return
			}
			for _, wrong := range checkOperands(in, p) {
				t.Errorf("%s\n%s", wrong, src)
			}
		})
	}
}

// TestCodeUnitsIterableLine checks the line of the load of the iterable of a
// generator expression that is written over more than one line.
func TestCodeUnitsIterableLine(t *testing.T) {
	checkSameAsCPython(t, `
import dis
src = """def f(a):
    return sum(
        1 for c in g(
            a,
            a[1:]
        )
    )
"""
c = compile(src, "f", "exec").co_consts[0].co_consts
for c in c:
    if hasattr(c, "co_code"):
        dis.dis(c)
        print(list(c.co_lines()), list(dis.findlinestarts(c)), list(c.co_positions())[:8])
`)
}

// TestCodeUnitsManyTries checks that a function with thousands of try statements
// in which nothing raises gets its units in a short time.
func TestCodeUnitsManyTries(t *testing.T) {
	ts := newInitializedThreadState(t)
	src := "def f(x):\n for i in x:\n" + strings.Repeat("  try: pass\n  except E as e: x(e)\n  finally: x = 3\n", 1400)
	module := asCode(Py_CompileStringExFlags(ts, []byte(src), "f", Py_file_input, nil, -1))
	co := asCode(module.coConsts.ObItem[0])
	in := co.unitsInput()
	if newTranslator(in, in.handlerAt()) != nil {
		t.Error("the search for the stacks of the handlers has no bound")
	}
	if co.units().len() == 0 {
		t.Error("no units")
	}
}

// The listing of dis is that of CPython for the statements and expressions of
// most programs: the operands, the superinstructions, the lines and the jumps.
func TestCodeUnitsListing(t *testing.T) {
	checkSameAsCPython(t, `
import dis, types

src = '''
def operands(a, b, c):
    x = a + b
    y = a + f(b)
    a.b = c
    a[b] = c
    a.n += 1
    a[f(b)] += c
    x, y = y, x
    x = a or b
    return a[1:2], a[b:], {**a, 'x': 1}, {*a, 1}, a is None, not a, -b

def conditions(a, b, c):
    if a < b < c: return 1
    x = a < b < c
    z = a if b else c
    assert a, b
    while a: a = f(a)
    return a + (b and c)

def loops(a):
    for i in a:
        if i: break
        if i > 3: return i
        for j, _, _ in i: continue
    else: return 5
    if any(x for x in a): return tuple(x for x in a)
    f([lambda: i for i in a])
    return [x for x in a if x] + [y for y in a], {k: v for k, v in a}

def same(a, b):
    a = a
    try:
        b = 1
    finally:
        a = b
    return a

def exceptions(a):
    with a as b, c: return b
    try: a()
    except (X, Y) as e: g(e)
    except Z: raise
    except: a.b()
    else: h()
    finally: k()

async def coroutine(a):
    async with a as b: await b
    async for x in a:
        if x: break
        yield x

def generator(*a, k=1, **kw):
    x = yield a
    yield from x
    a, (b, *c) = x = y = kw
    def inner(z: int = 1) -> str: return k
    class C(a, m=b): k = k
    f(*a, 1, k=2, **kw); g(a, b=1); a.m(1); a.m(x=2)
    f'{a!r:>{k}}{b}'
    if (n := f(a)) and n: print(n)
    return lambda q=a, *, w=b: q + w + k

@decorator
@decorator(1)
class Class(Base):
    """doc"""
    @property
    def method(self): return __class__, super().method()
'''

def argument(i):
    v = i.argval
    if i.opcode in dis.hasjump: return 'to'
    return v.co_name if isinstance(v, types.CodeType) else v

def show(code):
    print(code.co_qualname)
    for i in dis.get_instructions(code):
        print('  ', i.offset, i.opname, argument(i), i.line_number)
    print('  ', *code.co_branches())
    for c in code.co_consts:
        if isinstance(c, types.CodeType): show(c)

show(compile(src, 'listing', 'exec'))
`)
}

// The INSTRUCTION event of the instruction that drops the result of a call is
// at the POP_TOP.
func TestCodeUnitsDroppedResult(t *testing.T) {
	checkSameAsCPython(t, `
import opcode, sys
M = sys.monitoring
def f(r, x):
    r.append(x)
    g(x)
    y = g(r)
    return y
def g(x): x.__repr__(); return x
log = []
def callback(code, offset):
    name = opcode.opname[code.co_code[offset]]
    if name in ('CALL', 'POP_TOP'): log.append((code.co_name, offset, name))
M.use_tool_id(3, 'test')
M.register_callback(3, M.events.INSTRUCTION, callback)
for code in f.__code__, g.__code__: M.set_local_events(3, code, M.events.INSTRUCTION)
f([], 5)
M.free_tool_id(3)
for l in log: print(*l)
`)
}

// TestCodeUnitsHandledOffset is of the offset of EXCEPTION_HANDLED, which is the
// first unit of the handler: the COPY of the one that leaves an except clause,
// and the SWAP of the one of a comprehension.
func TestCodeUnitsHandledOffset(t *testing.T) {
	checkSameAsCPython(t, `
import opcode, sys
M = sys.monitoring
def f(x):
    try: x()
    except ZeroDivisionError: x()
def g(x):
    with open('/dev/null'): x()
def h(x):
    try: [x() for i in (1, 2)]
    finally: x = 1
def gen(x):
    yield 1
    raise StopIteration
def x(): 1/0
log = []
def callback(code, offset, exc):
    log.append((code.co_name, opcode.opname[code.co_code[offset]], type(exc).__name__))
M.use_tool_id(3, 'test')
M.register_callback(3, M.events.EXCEPTION_HANDLED, callback)
M.set_events(3, M.events.EXCEPTION_HANDLED)
for fn in f, g, h, lambda x: list(gen(x)):
    try: fn(x)
    except Exception as e: pass
M.free_tool_id(3)
for l in log: print(*l)
`)
}

// TestCodeUnitsWithBranch is of the branch in the handler of a with statement,
// which co_branches() has once, and which the BRANCH event is called for.
func TestCodeUnitsWithBranch(t *testing.T) {
	checkSameAsCPython(t, `
import opcode, sys, warnings
warnings.simplefilter('ignore')
M = sys.monitoring
class C:
    def __init__(self, result): self.result = result
    def __enter__(self): return self
    def __exit__(self, *args): return self.result
class A(C):
    async def __aenter__(self): return self
    async def __aexit__(self, *args): return self.result
def f(result):
    with C(result): 1/0
async def h(result):
    async with A(result): 1/0
def g(a):
    if a: return not a
    while not a: a = 1
print(*[list(c.__code__.co_branches()) for c in (f, g, h)])
log = []
def callback(code, offset, to):
    log.append((code.co_name, opcode.opname[code.co_code[offset]], offset, to))
for event in 'BRANCH', 'BRANCH_LEFT', 'BRANCH_RIGHT':
    event = getattr(M.events, event)
    M.use_tool_id(3, 'test')
    M.register_callback(3, event, callback)
    for c in f, g, h: M.set_local_events(3, c.__code__, event)
    f(True)
    try: f(False)
    except ZeroDivisionError: log.append('raised')
    g(0), g(1)
    for result in True, False:
        try: h(result).send(None)
        except Exception as e: log.append(type(e).__name__)
    M.free_tool_id(3)
for l in log: print(l)
`)
}
