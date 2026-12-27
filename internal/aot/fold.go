package aot

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the generator expressions that the code around them consumes
// at once:
//
//	sum(x * k for x in xs if x > 1)
//
// The interpreter makes a function of the generator expression and calls it,
// and the builtin resumes the generator for each item. Compiled code needs none
// of them: the instructions of the generator expression stand in place of the
// call, and do what the builtin does with an item where they yielded it.
//
// They are added to a copy of the code around them, after its instructions
// (foldedCode), so that the analysis and the generator see one code object. The
// interpreter has no such instructions. Where compiled code stops in one of
// them, it goes back to the call of the generator function, before which nothing
// has happened yet, and the interpreter does all of it again. So they may do
// nothing that other code can see (foldPure).

// foldUse is what consumes the items of a generator expression.
type foldUse uint8

const (
	foldSum foldUse = iota + 1
	foldMin
	foldMax
	foldAny
	foldAll
	foldList
	foldTuple
	foldSet
	foldSorted
	foldJoin
)

// foldCalls are the builtins that take the generator as their argument.
var foldCalls = map[string]foldUse{"sum": foldSum, "min": foldMin, "max": foldMax, "sorted": foldSorted}

// foldLoops are the builtins for which the compiler writes the loop over the
// items itself, by the number of the common constant that it tests the name
// against.
var foldLoops = map[int32]struct {
	use  foldUse
	name string
}{2: {foldTuple, "tuple"}, 3: {foldAll, "all"}, 4: {foldAny, "any"}, 5: {foldList, "list"}, 6: {foldSet, "set"}}

// fold is a place in a code object where a generator expression is made and
// consumed at once. What it says is found by the form that the compiler gives
// the code: the types of the registers have to confirm it (foldRules).
type fold struct {
	use  foldUse
	name string // of the builtin, or join
	// code is that of the generator expression, the constant konst of the code
	// around it, and last its Return after the last item.
	code  *bytecode.Code
	konst int32
	last  int
	// The instructions of the code around it: the first of those that make the
	// closure, the MakeFunction, and the call of the function.
	first, make, enter int
	// take is the call of the builtin, or -1 where the compiler has written the
	// loop itself. Then guard is the first instruction of its test of the name,
	// and the loop goes on at end after the last item, and at hit after one that
	// decides (any, all).
	take, guard, hit, end int
	// cells are the registers of the code around it with the cells of the free
	// variables of code.
	cells []int32
	// inner are the places in code.
	inner []*fold
	// refused says why the code stays the interpreter's, or is nil. banned says
	// that it does so whatever the types are.
	refused *rejection
	banned  bool
	// empty says of a sum that its type is that of the sum of no items, as long
	// as no item is seen to come (settleFolds).
	empty bool
	// calls are the functions of the program that it calls.
	calls []*candidate
}

// findFolds returns the places of co, and those in their code.
func findFolds(co *bytecode.Code) []*fold {
	var out []*fold
	for pc, in := range co.Instrs {
		if in.Op != bytecode.OpMakeFunction || in.Flags&^makeClosure != 0 {
			continue
		}
		if c := co.Consts[in.B]; c.Kind == bytecode.ConstCode && c.Code.Name == "<genexpr>" {
			f := &fold{code: c.Code, konst: in.B, make: pc, take: -1, guard: -1, hit: -1, end: -1}
			if f.findBody() && f.findClosure(co) && f.findCall(co) && (f.findTake(co) || f.findLoop(co)) {
				out = append(out, f)
			}
		}
	}
	return out
}

// findBody finds the end of the code of the generator expression, and the
// places in it. It returns false for code of another form than
//
//	0 GetIter    rI = .0
//	1 Nop        (the generator is made here, and resumed after it)
//	  ...        with Yield
//	  LoadNone   r
//	  Return     r
//
// or with instructions that stand for no code around it.
func (f *fold) findBody() bool {
	co := f.code
	if co.Flags&coGenerator == 0 || co.Flags&(coCoroutine|coIterableCoroutine|coAsyncGenerator) != 0 || co.ArgCount != 1 || len(co.Instrs) < 4 ||
		co.Instrs[0].Op != bytecode.OpGetIter || co.Instrs[0].B != 0 ||
		co.Instrs[1].Op != bytecode.OpNop || co.Instrs[1].Flags != bytecode.InstrFlagReturnGenerator {
		return false
	}
	f.last = slices.IndexFunc(co.Instrs, func(in bytecode.Instr) bool { return in.Op == bytecode.OpReturn })
	if f.last < 3 || co.Instrs[f.last-1].Op != bytecode.OpLoadNone || co.Instrs[f.last-1].A != co.Instrs[f.last].A {
		return false
	}
	f.inner = findFolds(co)
	made := map[int]bool{}
	for _, in := range f.inner {
		made[in.make] = true
	}
	// The code in place never comes to the calls of the names that the compiler
	// tests to be the builtins, which the places in it have.
	reached := make([]bool, len(co.Instrs))
	if inner := foldCode(co, f.inner); inner != nil {
		copy(reached, reachable(inner.code))
	} else {
		copy(reached, reachable(co))
	}
	live := bytecode.LiveInRegisters(co, len(co.LocalsPlusNames))
	free := func(r int32) bool { return co.LocalsPlusKinds[r]&coFastFree != 0 }
	for pc := 2; pc < f.last-1; pc++ {
		in := &co.Instrs[pc]
		if target, _ := bytecode.ControlFlow(in); target >= f.last || target >= 0 && target < 2 {
			return false
		}
		if !reached[pc] {
			continue
		}
		switch in.Op {
		case bytecode.OpYield:
			if in.C >= 0 || live[pc+1][in.A/64]&(1<<(uint(in.A)%64)) != 0 {
				return false
			}
		case bytecode.OpMakeFunction:
			if !made[pc] {
				return false
			}
		case bytecode.OpStoreDeref:
			if free(in.B) {
				return false
			}
		case bytecode.OpDeleteDeref, bytecode.OpMakeCell, bytecode.OpLoadFromDictOrDeref, bytecode.OpLoadFromDictOrGlobals,
			bytecode.OpLoadSuperAttr, bytecode.OpLoadName, bytecode.OpLoadLocals, bytecode.OpLoadBuildClass, bytecode.OpImportName, bytecode.OpImportFrom,
			bytecode.OpStoreName, bytecode.OpStoreGlobal, bytecode.OpDeleteName, bytecode.OpDeleteGlobal, bytecode.OpCheckFast, bytecode.OpDeleteFast,
			bytecode.OpReturn, bytecode.OpSend, bytecode.OpGetYieldFromIter, bytecode.OpGetAwaitable, bytecode.OpGetAIter, bytecode.OpGetANext:
			return false
		}
	}
	return true
}

// findClosure finds the instructions that make the tuple of the cells for the
// MakeFunction. They are right before it: a Move for each cell, the
// BuildTuple, and Moves of the tuple.
func (f *fold) findClosure(co *bytecode.Code) bool {
	nfree := 0
	for _, k := range f.code.LocalsPlusKinds {
		if k&coFastFree != 0 {
			nfree++
		}
	}
	pc, in := f.make, co.Instrs[f.make]
	f.first = pc
	if in.Flags == 0 {
		return nfree == 0
	}
	tuple := in.C
	for pc--; pc >= 0 && co.Instrs[pc].Op == bytecode.OpMove && co.Instrs[pc].A == tuple && int(co.Instrs[pc].B) >= len(co.LocalsPlusNames); pc-- {
		tuple = co.Instrs[pc].B
	}
	if pc < nfree || co.Instrs[pc].Op != bytecode.OpBuildTuple || co.Instrs[pc].A != tuple || int(co.Instrs[pc].C) != nfree {
		return false
	}
	items := co.Instrs[pc].B
	f.first = pc - nfree
	for i := range nfree {
		load := co.Instrs[f.first+i]
		if load.Op != bytecode.OpMove || load.A != items+int32(i) || int(load.B) >= len(co.LocalsPlusNames) ||
			co.LocalsPlusKinds[load.B]&(coFastCell|coFastFree) == 0 {
			return false
		}
		f.cells = append(f.cells, load.B)
	}
	return true
}

// findCall finds the call of the function.
func (f *fold) findCall(co *bytecode.Code) bool {
	r := co.Instrs[f.make].A
	for pc := f.make + 1; pc+1 < len(co.Instrs); pc++ {
		in := co.Instrs[pc]
		switch {
		case in.Op == bytecode.OpMove && in.B == r:
			r = in.A
			continue
		case in.Op == bytecode.OpCall && in.B == r && in.C == 1 && in.Flags == 0:
			f.enter = pc
			return true
		}
		if _, writes := bytecode.RegEffects(co, in); containsReg(writes, r) {
			return false
		}
	}
	return false
}

// findTake finds the call of the builtin, or of the method join, right after
// that of the function.
func (f *fold) findTake(co *bytecode.Code) bool {
	in := co.Instrs[f.enter+1]
	if in.Op != bytecode.OpCall || in.C != 1 || in.Flags != 0 || in.B+2 != co.Instrs[f.enter].A {
		return false
	}
	for pc := f.first - 1; pc >= 0; pc-- {
		load := co.Instrs[pc]
		if _, writes := bytecode.RegEffects(co, load); !containsReg(writes, in.B) {
			continue
		}
		switch load.Op {
		case bytecode.OpLoadGlobal, bytecode.OpLoadName:
			f.name = co.Names[load.B]
			f.use = foldCalls[f.name]
		case bytecode.OpLoadMethod:
			if f.name = co.Names[load.C]; f.name == "join" {
				f.use = foldJoin
			}
		}
		break
	}
	f.take = f.enter + 1
	return f.use != 0
}

// findLoop finds the loop over the items that the compiler has written, and
// the test before it that the name is the builtin:
//
//	guard  LoadCommonConstant  r = the builtin
//	       Is                  r = name is r
//	       JumpIfFalse         r -> the call of the name
//	      (BuildList           into)
//	first  ...
//	enter  Call                g = the generator
//	       ForIter             x = g -> end
//	       JumpIfTrue          x -> hit       (any; JumpIfFalse for all,
//	                                           ListAppend and SetAdd into)
//	       JumpBackward        -> ForIter
func (f *fold) findLoop(co *bytecode.Code) bool {
	n := f.enter
	if n+3 >= len(co.Instrs) {
		return false
	}
	loop, step, back := co.Instrs[n+1], co.Instrs[n+2], co.Instrs[n+3]
	if loop.Op != bytecode.OpForIter || loop.B != co.Instrs[n].A || back.Op != bytecode.OpJumpBackward || int(back.A) != n+1 {
		return false
	}
	display, at := bytecode.OpNop, f.first-1
	switch step.Op {
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
		if step.A != loop.A {
			return false
		}
		f.hit = int(step.B)
	case bytecode.OpListAppend, bytecode.OpSetAdd:
		display = bytecode.OpBuildList
		if step.Op == bytecode.OpSetAdd {
			display = bytecode.OpBuildSet
		}
		if at < 0 || co.Instrs[at].Op != display || co.Instrs[at].A != step.A || co.Instrs[at].C != 0 || step.B != loop.A {
			return false
		}
		at--
	default:
		return false
	}
	if at < 2 {
		return false
	}
	konst, is, jump := co.Instrs[at-2], co.Instrs[at-1], co.Instrs[at]
	if jump.Op != bytecode.OpJumpIfFalse || is.Op != bytecode.OpIs || is.A != jump.A || konst.Op != bytecode.OpLoadCommonConstant || is.C != konst.A {
		return false
	}
	what := foldLoops[konst.B]
	var op bytecode.Op
	switch what.use {
	case foldAny:
		op = bytecode.OpJumpIfTrue
	case foldAll:
		op = bytecode.OpJumpIfFalse
	case foldList, foldTuple:
		op = bytecode.OpListAppend
	case foldSet:
		op = bytecode.OpSetAdd
	}
	if what.use == 0 || step.Op != op {
		return false
	}
	f.use, f.name, f.guard, f.end = what.use, what.name, at-2, int(loop.C)
	return true
}

// foldRole is what an instruction of a foldedCode is to a place, beside what
// its operation says.
type foldRole uint8

const (
	foldNone foldRole = iota
	// foldGuard: the compiler's test that the name is the builtin.
	foldGuard
	// foldSkip: nothing, where the interpreter's code makes the tuple of the
	// cells for the MakeFunction.
	foldSkip
	// foldMake: the MakeFunction, whose function only the interpreter needs.
	foldMake
	// foldEnter: the call of the generator function, now the jump to the first
	// of the instructions that stand for it.
	foldEnter
	// foldReset: there are no items yet.
	foldReset
	// foldStep: takes the item in register B.
	foldStep
	// foldResult: gives register A the result.
	foldResult
)

// foldSite is a place in a foldedCode.
type foldSite struct {
	*fold
	outer *foldSite // the one whose code it is in, or nil
	// The instructions of the generator expression are those from start on, up
	// to end. That of index i of the code around it is at+i. Before them, from
	// loads on, are those that load its free variables, once: nothing changes
	// these while it runs.
	at, loads, start, end int
	// callee is the register of the function that is called at enter, and taker
	// that of the builtin at take, or -1.
	callee, taker int32
	// base is where its registers begin, and item is the one that has the last
	// item (sum, min, max) or the list of all (sorted, join).
	base, item int32
	// vars are the registers of the variables of its code.
	vars []int32
	// consts is the index of its first constant.
	consts int32
	number int
}

// level is the number of the generators that run where the code of s does: that
// of s, and those around it.
func (s *foldSite) level() int {
	n := 1
	for s = s.outer; s != nil; s = s.outer {
		n++
	}
	return n
}

// foldedCode is a code object with the code of generator expressions in place.
type foldedCode struct {
	own  *bytecode.Code // that of the program
	code *bytecode.Code
	// sites are the places. role says what each instruction is to one, that of
	// site.
	sites []*foldSite
	role  []foldRole
	site  []*foldSite
	// paths are the constants that own has not: each is an item of the constants
	// of a code object that is a constant of the one before, from own on.
	paths [][]int32
	// plain are the variables of own that are in cells in the interpreter, but
	// in registers in code (withoutCells), nil for none. saved are the
	// instructions, with the register, before which the interpreter has the cell of
	// one of them in a temporary: a comprehension has put it away.
	plain []bool
	saved map[[2]int32]bool
}

// foldCode returns co with the code of folds in place, or nil for none.
func foldCode(co *bytecode.Code, folds []*fold) *foldedCode {
	fc := &foldedCode{own: co, code: &bytecode.Code{}}
	*fc.code = *co
	n, regs := len(co.Instrs), int32(len(co.LocalsPlusNames)+co.NRegs)
	fc.code.Instrs = slices.Clone(co.Instrs)
	fc.code.Consts, fc.code.Names = slices.Clip(co.Consts), slices.Clip(co.Names)
	fc.code.Positions = slices.Clip(co.Positions[:min(n, len(co.Positions))])
	for len(fc.code.Positions) < n {
		fc.code.Positions = append(fc.code.Positions, bytecode.Position{})
	}
	fc.role, fc.site = make([]foldRole, n), make([]*foldSite, n)
	for _, f := range folds {
		if f.refused == nil {
			fc.place(f, 0, nil, regs)
		}
	}
	if len(fc.sites) == 0 {
		return nil
	}
	return fc
}

// withoutCells returns fc with the variables in registers that are in cells only
// for the generator expressions in place, or nil where there are none. Code
// without a frame can do so: nobody has the cells before it stops.
func (fc *foldedCode) withoutCells() *foldedCode {
	of := *fc
	fc = &of
	kinds := fc.own.LocalsPlusKinds
	fc.plain = make([]bool, len(kinds))
	for r, k := range kinds {
		fc.plain[r] = k&coFastCell != 0
	}
	for pc, reached := range reachable(fc.code) {
		if !reached {
			continue // the calls of the names that the compiler tests
		}
		in := fc.code.Instrs[pc]
		if savesCell(fc.code, pc) || swapsCell(fc.code, pc) {
			continue
		}
		reads, writes := bytecode.RegEffects(fc.code, in)
		switch in.Op {
		case bytecode.OpLoadDeref, bytecode.OpStoreDeref:
			reads, writes = []int32{in.A}, nil
		}
		for _, r := range append(reads, writes...) {
			if r >= 0 && int(r) < len(kinds) {
				fc.plain[r] = false
			}
		}
	}
	if !slices.Contains(fc.plain, true) {
		return nil
	}
	code := *fc.code
	fc.code = &code
	code.Instrs = slices.Clone(code.Instrs)
	fc.saved = map[[2]int32]bool{}
	for pc := range code.Instrs {
		switch in := &code.Instrs[pc]; {
		case in.Op == bytecode.OpStoreDeref && fc.plain[in.B]:
			*in = bytecode.Instr{Op: bytecode.OpMove, A: in.B, B: in.A}
		case in.Op == bytecode.OpMakeCell && fc.plain[in.A]:
			*in = bytecode.Instr{Op: bytecode.OpNop}
		case savesCell(fc.own, pc) && fc.plain[in.B]:
			fc.save(pc+1, in.A)
		}
	}
	code.LocalsPlusKinds = slices.Clone(kinds)
	for r, plain := range fc.plain {
		if plain {
			code.LocalsPlusKinds[r] &^= coFastCell
		}
	}
	return fc
}

// save notes that the register r, in which a comprehension saves the cell of a
// variable that the code of fc has in a register, holds the cell where the
// interpreter goes on at pc or at an instruction after it.
func (fc *foldedCode) save(pc int, r int32) {
	work := []int{pc}
	for len(work) > 0 {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		at := [2]int32{int32(pc), r}
		if fc.saved[at] {
			continue
		}
		fc.saved[at] = true
		for _, h := range fc.own.Handlers {
			if int(h.Start) <= pc && pc < int(h.End) {
				work = append(work, int(h.Target))
			}
		}
		if _, writes := bytecode.RegEffects(fc.own, fc.own.Instrs[pc]); !slices.Contains(writes, r) {
			work = append(work, flowOf(fc.own, pc)...)
		}
	}
}

// savedCell reports whether the interpreter has a cell in the temporary r before
// the instruction pc where the code of fc has what is in it.
func (fc *foldedCode) savedCell(pc, r int) bool {
	return fc != nil && fc.saved[[2]int32{int32(pc), int32(r)}]
}

// order returns the first n instructions of the code of fc as control comes to
// them: those of a generator expression where its function is called.
func (fc *foldedCode) order(n int) []int {
	out := make([]int, 0, n)
	var add func(start, end int)
	add = func(start, end int) {
		for pc := start; pc < end; pc++ {
			out = append(out, pc)
			if role, s := fc.roleOf(pc); role == foldEnter {
				add(s.loads, s.end)
			}
		}
	}
	if fc != nil {
		n = len(fc.own.Instrs)
	}
	add(0, n)
	return out
}

// reachable returns the instructions of co to which control can come, whatever
// the values.
func reachable(co *bytecode.Code) []bool {
	seen, work := make([]bool, len(co.Instrs)), []int{0}
	for _, h := range co.Handlers {
		work = append(work, int(h.Target))
	}
	for len(work) > 0 {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		if pc >= len(seen) || seen[pc] {
			continue
		}
		seen[pc] = true
		work = append(work, flowOf(co, pc)...)
	}
	return seen
}

// place adds the code of f, whose code around it is at the index at, that of
// outer. Its registers begin at base.
func (fc *foldedCode) place(f *fold, at int, outer *foldSite, base int32) {
	s := &foldSite{fold: f, outer: outer, at: at, loads: len(fc.code.Instrs), base: base, number: len(fc.sites)}
	fc.sites = append(fc.sites, s)
	add := func(in bytecode.Instr, role foldRole, pos bytecode.Position) {
		fc.code.Instrs = append(fc.code.Instrs, in)
		fc.role, fc.site = append(fc.role, role), append(fc.site, s)
		fc.code.Positions = append(fc.code.Positions, pos)
	}
	co, nlocal := f.code, len(f.code.LocalsPlusNames)
	s.item = base + int32(nlocal+co.NRegs)
	next := s.item + 1
	fc.code.NRegs = max(fc.code.NRegs, int(next)-len(fc.own.LocalsPlusNames))
	free := 0
	for r, k := range co.LocalsPlusKinds {
		v := base + int32(r)
		if k&coFastFree != 0 {
			cell := f.cells[free]
			if free++; outer != nil {
				v = outer.vars[cell]
			} else {
				add(bytecode.Instr{Op: bytecode.OpLoadDeref, A: v, B: cell}, foldNone, fc.code.Positions[at+f.enter])
			}
		}
		s.vars = append(s.vars, v)
	}
	s.start = len(fc.code.Instrs)
	// The constants, and how the interpreter's code objects have them.
	path := []int32{f.konst}
	for o := outer; o != nil; o = o.outer {
		path = append(path, o.konst)
	}
	slices.Reverse(path)
	s.consts = int32(len(fc.code.Consts))
	fc.code.Consts = append(fc.code.Consts, co.Consts...)
	for i := range co.Consts {
		fc.paths = append(fc.paths, append(slices.Clip(path), int32(i)))
	}

	around := fc.code.Instrs[at:]
	enter := around[f.enter]
	s.callee, s.taker = enter.B, -1
	if f.take >= 0 {
		s.taker = around[f.take].B
	}
	for pc := range f.last + 1 {
		in, role := fc.mapped(s, co.Instrs[pc], enter.B+2), foldNone
		switch {
		case pc == 1:
			in, role = fc.begin(s)
		case co.Instrs[pc].Op == bytecode.OpYield:
			in, role = fc.step(s, around, in.B)
		case pc == f.last-1:
			in, role = fc.result(s, around)
		case pc == f.last:
			to := f.end
			switch f.use {
			case foldSum, foldMin, foldMax, foldSorted:
				to = f.take + 1
			case foldJoin:
				to = f.take
			}
			in = bytecode.Instr{Op: bytecode.OpJump, A: int32(at + to)}
		}
		var pos bytecode.Position
		if pc < len(co.Positions) {
			pos = co.Positions[pc]
		}
		add(in, role, pos)
	}
	s.end = len(fc.code.Instrs)

	// The code around it.
	set := func(pc int, role foldRole, in bytecode.Instr) {
		fc.code.Instrs[at+pc] = in
		if role != foldNone {
			fc.role[at+pc], fc.site[at+pc] = role, s
		}
	}
	if f.guard >= 0 {
		set(f.guard, foldGuard, bytecode.Instr{Op: bytecode.OpMove, A: fc.code.Instrs[at+f.guard].A, B: fc.code.Instrs[at+f.guard+1].B})
		set(f.guard+1, foldNone, bytecode.Instr{})
		set(f.guard+2, foldNone, bytecode.Instr{})
	}
	for pc := f.first; pc < f.make; pc++ {
		set(pc, foldSkip, bytecode.Instr{})
	}
	mk := fc.code.Instrs[at+f.make]
	mk.Flags, mk.C = 0, -1
	set(f.make, foldMake, mk)
	set(f.enter, foldEnter, bytecode.Instr{Op: bytecode.OpJump, A: int32(s.loads)})
	for _, in := range f.inner {
		fc.place(in, s.start, s, next)
	}
}

// mapped returns the instruction in of the code of s as it stands in the code
// of fc. The register iterable has the iterable of the generator expression.
func (fc *foldedCode) mapped(s *foldSite, in bytecode.Instr, iterable int32) bytecode.Instr {
	reg := func(r int32) int32 {
		if r == 0 {
			return iterable
		}
		return s.base + r
	}
	switch in.Op {
	case bytecode.OpLoadDeref:
		return bytecode.Instr{Op: bytecode.OpMove, A: reg(in.A), B: s.vars[in.B]}
	case bytecode.OpStoreDeref:
		return bytecode.Instr{Op: bytecode.OpMove, A: s.vars[in.B], B: reg(in.A)}
	}
	for i, kind := range bytecode.OperandKinds[in.Op] {
		v := [3]*int32{&in.A, &in.B, &in.C}[i]
		switch kind {
		case bytecode.OperandReg:
			*v = reg(*v)
		case bytecode.OperandRegOpt:
			if *v >= 0 {
				*v = reg(*v)
			}
		case bytecode.OperandConst:
			*v += s.consts
		case bytecode.OperandName:
			*v = fc.name(s.code.Names[*v])
		case bytecode.OperandJump:
			*v += int32(s.start)
		}
	}
	return in
}

// name returns the index of name in the names of fc.
func (fc *foldedCode) name(name string) int32 {
	i := slices.Index(fc.code.Names, name)
	if i < 0 {
		i = len(fc.code.Names)
		fc.code.Names = append(fc.code.Names, name)
	}
	return int32(i)
}

// begin returns the instruction before the first item.
func (fc *foldedCode) begin(s *foldSite) (bytecode.Instr, foldRole) {
	switch s.use {
	case foldSum, foldMin, foldMax:
		return bytecode.Instr{Op: bytecode.OpLoadNull, A: s.item}, foldReset
	case foldSorted, foldJoin:
		return bytecode.Instr{Op: bytecode.OpBuildList, A: s.item, B: s.item}, foldNone
	}
	return bytecode.Instr{}, foldNone
}

// step returns what stands for the Yield of the item in the register v. The
// code around it is around.
func (fc *foldedCode) step(s *foldSite, around []bytecode.Instr, v int32) (bytecode.Instr, foldRole) {
	switch s.use {
	case foldAny:
		return bytecode.Instr{Op: bytecode.OpJumpIfTrue, A: v, B: int32(s.at + s.hit)}, foldNone
	case foldAll:
		return bytecode.Instr{Op: bytecode.OpJumpIfFalse, A: v, B: int32(s.at + s.hit)}, foldNone
	case foldList, foldTuple, foldSet:
		take := around[s.enter+2]
		return bytecode.Instr{Op: take.Op, A: take.A, B: v}, foldNone
	case foldSorted, foldJoin:
		return bytecode.Instr{Op: bytecode.OpListAppend, A: s.item, B: v}, foldNone
	}
	return bytecode.Instr{Op: bytecode.OpYield, A: s.item, B: v, C: -1}, foldStep
}

// result returns the instruction after the last item.
func (fc *foldedCode) result(s *foldSite, around []bytecode.Instr) (bytecode.Instr, foldRole) {
	switch s.use {
	case foldSum, foldMin, foldMax, foldSorted:
		return bytecode.Instr{Op: bytecode.OpYield, A: around[s.take].A, B: s.item, C: -1}, foldResult
	case foldJoin:
		return bytecode.Instr{Op: bytecode.OpMove, A: around[s.take].B + 2, B: s.item}, foldNone
	}
	return bytecode.Instr{}, foldNone
}

// inPlace reports whether the instruction pc is one of a generator expression:
// the interpreter's code has none for it.
func (fc *foldedCode) inPlace(pc int) bool { return fc != nil && pc >= len(fc.own.Instrs) }

// skips reports whether code never stops before the instruction pc, one of those
// that make the function of a generator expression: the registers do not hold
// what the interpreter's code has there.
func (fc *foldedCode) skips(pc int) bool {
	role, _ := fc.roleOf(pc)
	return role == foldSkip || role == foldMake
}

// home returns the instruction of the interpreter's code before which compiled
// code stops for a stop before the instruction pc.
func (fc *foldedCode) home(pc int) int {
	if !fc.inPlace(pc) {
		return pc
	}
	return fc.outermost(pc).enter
}

// fills reports whether the generator expression that is called at the
// instruction pc gives its items to the display in register r.
func (fc *foldedCode) fills(pc, r int) bool {
	role, s := fc.roleOf(pc)
	if role != foldEnter || s.outer != nil || s.use != foldList && s.use != foldTuple && s.use != foldSet {
		return false
	}
	return int(fc.own.Instrs[s.enter+2].A) == r
}

// inCell reports whether the local r, which is none in a cell in the code of
// fc, is in one in the interpreter.
func (fc *foldedCode) inCell(r int) bool { return fc != nil && r < len(fc.plain) && fc.plain[r] }

// liveInFrame is bytecode.LiveInFrame of co, the code of fc or one with the same
// instructions. The registers of the interpreter's code are those that it reads
// before its instructions, not what is left of them in co: it goes on there.
func (fc *foldedCode) liveInFrame(co *bytecode.Code, nlocal int) [][]uint64 {
	live := bytecode.LiveInFrame(co, nlocal)
	if fc == nil {
		return live
	}
	for pc, own := range bytecode.LiveInFrame(fc.own, nlocal) {
		words := slices.Clone(live[pc])
		for r := nlocal; r < nlocal+fc.code.NRegs; r++ {
			bit := uint64(1) << (uint(r) % 64)
			if words[r/64] &^= bit; r < nlocal+fc.own.NRegs {
				words[r/64] |= own[r/64] & bit
			}
		}
		live[pc] = words
	}
	return live
}

// outermost returns the place whose code the instruction pc is in, or that it
// belongs to, in own: nil for none.
func (fc *foldedCode) outermost(pc int) *foldSite {
	s := fc.site[pc]
	for s != nil && s.outer != nil {
		s = s.outer
	}
	return s
}

// roleOf returns what the instruction pc is to a place, and the place.
func (fc *foldedCode) roleOf(pc int) (foldRole, *foldSite) {
	if fc == nil || pc < 0 || pc >= len(fc.role) || fc.role[pc] == foldNone {
		return foldNone, nil
	}
	return fc.role[pc], fc.site[pc]
}
