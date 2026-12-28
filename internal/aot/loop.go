package aot

import (
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file finds the loops that are compiled on their own, and gives them
// their typed form. gen_loop.go writes their Go.
//
// The interpreter enters the Go of a loop at a jump back to the loop's
// header, in the frame of the code object that has the loop, of whatever kind
// it is: a function that does not compile, a generator, a module. So a loop
// can be compiled where the code around it cannot. Its first turn runs in the
// interpreter.
//
// The analysis of a loop starts at the header, with the types that the
// analysis of the whole code object finds at the jumps back to it: a register
// that the first turn gives another type has that one. The Go tests these
// types when it is entered. It goes through the instructions of the loop as
// that of other code, but for those that the Go leaves for the interpreter:
// nothing follows them.
//
// The variables of a module are names in a dict. Code that reads and writes
// them has them in registers here, past those of the frame, as if they were
// locals (nameRegisters): the Go of the loop holds their values in Go
// variables, and writes them to the dict where it writes the locals to the
// frame.

// Loop is a loop of a code object that is compiled on its own.
type Loop struct {
	// Func is the typed form of the loop: of the instructions that its Go
	// has, Instrs is Reachable. The first ones outside the loop are among
	// them, before which the Go returns.
	Func *Function
	// Key names the code object.
	Key FuncKey
	// Header is the first instruction of the loop, Back are the jumps to it
	// (JumpBackward), and Line is the line of the header.
	Header int
	Back   []int
	Line   int
	// Worth says that the Go of the loop is expected to be faster than the
	// interpreter (worth). The others are for the tests.
	Worth bool
	// Wide is the loop with objects for the ints that outgrow an int64
	// (wide.go), or nil.
	Wide *Loop

	// hold are the registers whose values the Go takes at its entry.
	hold []loopReg
	// names are the variables of the module that the code has in registers,
	// from the register firstName on.
	names     []nameReg
	firstName int
	// module is set for a loop of the code of a module.
	module bool
}

// loopReg is a register at the entry of a loop, and the type that the Go
// tests.
type loopReg struct {
	reg int
	typ Type
}

// nameReg is a variable of a module that has a register in the analysis of a
// loop: its index in the names of the code, and an instruction of the loop that
// writes it or, where none does, that reads it (aotrt.NameRef).
type nameReg struct {
	index int32
	pc    int
}

// maxLoopInstrs is the number of instructions from which on a loop is not
// compiled: the Go compiler needs much time for a function of many.
const maxLoopInstrs = 3000

// makeLoops returns the compiled loops of the code object of c. The fixed
// point is reached and the functions that compile are known.
func makeLoops(c *candidate) []*Loop {
	co := c.code
	if !slices.ContainsFunc(co.Instrs, func(in bytecode.Instr) bool { return in.Op == bytecode.OpJumpBackward }) {
		return nil
	}
	mi := c.unit.mi
	code, names := nameRegisters(mi, c)
	// The types in the whole code object, with the names in registers.
	whole := newAnalysisOf(mi, c, nil)
	whole.setCode(code, len(names))
	whole.quiet, whole.ofLoops = true, true
	flow := whole.newCodeFlow()
	whole.start(flow)
	whole.names = make([]aval, len(names))
	for i := range names {
		name := co.Names[names[i].index]
		if co != mi.code || mi.otherWrites[name] {
			whole.names[i] = avalOf(dataType(mi.variable(name).typ))
		}
	}
	whole.solve()
	before := make(map[int][]aval)
	backs := map[int][]int{}
	var headers []int
	whole.each(func(pc int, in []aval, f *form) {
		if ins := code.Instrs[pc]; ins.Op == bytecode.OpJumpBackward {
			h := int(ins.A)
			if backs[h] == nil {
				headers = append(headers, h)
			}
			backs[h] = append(backs[h], pc)
			before[pc] = slices.Clone(in)
		}
	})
	whole.release()
	slices.Sort(headers)
	var loops []*Loop
	for _, h := range headers {
		// The jumps that no known path reaches are places to enter too.
		var back []int
		for pc, ins := range code.Instrs {
			if ins.Op == bytecode.OpJumpBackward && int(ins.A) == h {
				back = append(back, pc)
			}
		}
		state := make([]aval, whole.nregs)
		for _, pc := range backs[h] {
			for r, v := range before[pc] {
				state[r] = state[r].join(v)
			}
		}
		l := makeLoop(whole, flow, h, back, state, names)
		if l == nil {
			continue
		}
		loops = append(loops, l)
		if grown := l.growing(); l.Worth && len(grown) != 0 {
			for _, r := range grown {
				state[r] = avalOf(typeLong)
			}
			if w := makeLoop(whole, flow, h, back, state, names); w != nil && w.Worth {
				l.Wide = w
			}
		}
	}
	return loops
}

// setCode makes code the code object of the analysis, whose last n registers
// are those of names.
func (a *analysis) setCode(code *bytecode.Code, n int) {
	a.co = code
	a.nregs = a.nlocal + code.NRegs
	a.firstName = a.nregs - n
}

// nameRegisters returns the code of c with the names in registers: a load of
// a variable of the module is a Move from its register, which is past those
// of the frame, a store is a Move to it, and a load of another name in the
// code of the module is a LoadGlobal, as in a function. So is that of a
// variable that a function only reads and of whose value nothing is known: a Go
// variable would take it again after every call. The instructions keep their
// indexes.
func nameRegisters(mi *moduleInfo, c *candidate) (*bytecode.Code, []nameReg) {
	co := c.code
	module := co == mi.code
	code := *co
	code.Instrs = slices.Clone(co.Instrs)
	quiet := newAnalysisOf(mi, c, nil)
	quiet.quiet = true
	first := int32(len(co.LocalsPlusNames) + co.NRegs)
	var names []nameReg
	regs := map[int32]int32{}
	stored := map[int32]bool{}
	for _, in := range co.Instrs {
		if in.Op == bytecode.OpStoreName || in.Op == bytecode.OpStoreGlobal {
			stored[in.B] = true
		}
	}
	// register returns the register of the name, or false for one that is no
	// variable.
	register := func(pc int, index int32) (int32, bool) {
		if r, ok := regs[index]; ok {
			return r, r >= 0
		}
		name := co.Names[index]
		regs[index] = -1
		v := mi.variable(name)
		if v == nil || mi.scope != nil && mi.scope.classes[name] != nil || !module && !stored[index] && v.typ.Kind.IsAny() {
			return -1, false
		}
		if _, _, err := mi.resolve(quiet, pc, name); err == nil {
			return -1, false
		}
		r := first + int32(len(names))
		regs[index] = r
		names = append(names, nameReg{index, pc})
		return r, true
	}
	for pc := range code.Instrs {
		in := &code.Instrs[pc]
		switch in.Op {
		case bytecode.OpLoadName, bytecode.OpStoreName:
			if !module {
				continue
			}
		case bytecode.OpLoadGlobal, bytecode.OpStoreGlobal:
		default:
			continue
		}
		r, ok := register(pc, in.B)
		switch {
		case ok && (in.Op == bytecode.OpLoadName || in.Op == bytecode.OpLoadGlobal):
			*in = bytecode.Instr{Op: bytecode.OpMove, A: in.A, B: r}
		case ok:
			*in = bytecode.Instr{Op: bytecode.OpMove, A: r, B: in.A}
		case in.Op == bytecode.OpLoadName:
			in.Op = bytecode.OpLoadGlobal
		}
	}
	code.NRegs += len(names)
	return &code, names
}

// loopScope is what the analysis of a loop knows more than another one.
type loopScope struct {
	// inside are the instructions of the loop.
	inside []bool
}

// adapt changes the form f of the instruction pc in the Go of a loop: outside
// the loop the code leaves, and where there is no Go of its types for an
// instruction, it has its generic form, or the code leaves before it.
func (s *loopScope) adapt(a *analysis, pc int, in []aval, f *form) {
	ins := a.co.Instrs[pc]
	typed := f.rule != nil && f.rule.emit != nil
	if slices.Contains(f.Stops, StopOperand) {
		if _, ok := f.Data.(*expected); !ok && f.rule != nil && quickOp(ins.Op) {
			typed = false // the generic form goes on in the loop, whatever the operands are
		}
	}
	if !callsAll(f.needs(), func(c *candidate) bool { return c.fn != nil }) || in != nil && (ins.Op == bytecode.OpGetIter || ins.Op == bytecode.OpForIter) && overUnknown(ins, in[ins.B].typ) {
		typed = false
	}
	if ins.Op == bytecode.OpLoadSuperAttr || ins.Op == bytecode.OpLoadDeref && slices.ContainsFunc(f.Writes, func(w regType) bool { return w.Type.Kind == KindClass }) {
		typed = false // super() asks the function of the frame, which the loop has not
	}
	if ins.Op == bytecode.OpLoadAttr && in != nil && in[ins.B].typ.Kind == KindModule {
		// A module can import itself: the dict of its variables is written
		// before a generic instruction only.
		if ref := a.mod.moduleRefs[in[ins.B].typ.Name]; ref == nil || ref.file == nil || ref.file.unit == nil || ref.file.unit.mi == a.mod {
			typed = false
		}
	}
	if in != nil && !keepsItems(ins.Op) {
		reads, _ := bytecode.RegEffects(a.co, ins)
		for _, r := range reads {
			if r >= 0 && givesGlobals(in[r].typ.Kind) && valueVar(in[r].typ.Kind) == "" {
				typed = false // no variable can be tested for the dict of the globals (globalsIn)
			}
		}
	}
	if ins.Op == bytecode.OpMove && in != nil && in[ins.B].typ.Kind == KindCell {
		typed = false // no variable of the Go has the cell
	}
	if len(f.MayNull) > 0 && in != nil {
		typed = false // a loop has no register that can be NULL
	}
	if !s.inside[pc] || ins.Op == bytecode.OpReturn || in != nil && !typed {
		why := f.why
		*f = form{opInfo: opInfo{Class: opLeave, NoNext: true, NoJump: true}, why: why}
		if s.inside[pc] && in != nil {
			info := a.fallback(&state{a: a, pc: pc, in: in}, ins)
			if genericIn(ins, &info) {
				*f = form{opInfo: info, why: why}
			}
		}
		return
	}
	// What an instruction proves of a register is no reason to hold its value
	// in another variable.
	other := func(w regType) bool {
		return in == nil || !slices.Equal(layouts[in[w.Reg].typ.Kind].vars, layouts[w.Type.Kind].vars)
	}
	f.NextIs = slices.DeleteFunc(slices.Clone(f.NextIs), other)
	f.TakenIs = slices.DeleteFunc(slices.Clone(f.TakenIs), other)
}

// makeLoop returns the loop of the code of whole with the given header and
// jumps back to it, or nil when it is not worth its Go. state is what is known
// at these jumps.
func makeLoop(whole *analysis, flow *codeFlow, header int, back []int, state []aval, names []nameReg) *Loop {
	code := whole.co
	inside, size := loopBody(code, header, back)
	if size > maxLoopInstrs || size*whole.nregs > maxSlots {
		return nil
	}
	// The Go takes the cells of the variables at the entry, and never writes
	// their registers to the frame: a comprehension that puts something else
	// into one is left to the interpreter (cellWrite), as are the loops inside
	// it, below.
	if pc, _ := cellWrite(code, inside, func(int) bool { return false }); pc >= 0 {
		return nil
	}
	// The registers that the loop reads before it writes them have to hold
	// their types at the entry, and the Go does not know the others. A container
	// there is none that the loop makes (sites.go): with its site, the analysis
	// waited for ever for an item of one into which nothing is stored.
	reads := readFirst(code, header, whole.nregs, func(pc int) []int {
		if !inside[pc] {
			return nil
		}
		return flowOf(code, pc)
	}, func(int) bool { return false })
	entry := make([]aval, whole.nregs)
	var temps []int32
	for r := range entry {
		if t := state[r].typ; reads[r] {
			if r < whole.nlocal && whole.isCell(r) && t.Kind != KindCell {
				return nil
			}
			switch t.Kind {
			case KindNever:
				t = TypeObject
			case KindEnum: // the object is the interpreter's, which other code can have
				t = iterOf(KindIter, "enumerate", *t.Elem)
			case KindZip:
				t = iterOf(KindIter, "zip", *t.Elem)
			}
			entry[r] = avalOf(t.bare())
			if !whole.isLocal(int32(r)) {
				temps = append(temps, int32(r))
			}
		}
	}
	a := newAnalysisOf(whole.mod, whole.cand, nil)
	a.setCode(code, len(names))
	a.loop, a.ofLoops = &loopScope{inside: inside}, true
	a.quiet = true
	// Where the loop is left for good, nothing reads its iterator any more, but
	// the Go writes how far it has come into the object, which other code can
	// find: it has to know it there.
	a.start(flow.keeping(temps))
	a.solveFrom(header, entry)
	a.solved = true
	a.quiet = false
	res := a.check()
	a.release()

	c := whole.cand
	f := &Function{
		Name: c.def.name, QualName: c.code.QualName, Filename: c.unit.rep.Filename, FirstLineNo: c.code.FirstLineNo,
		Code: code, Locals: res.locals, Instrs: res.instrs, Globals: res.globals, Callees: res.callees, mod: whole.mod,
	}
	l := &Loop{Func: f, Key: FuncKey{c.code.QualName, c.code.FirstLineNo}, Header: header, Back: back, Line: a.line(header), firstName: a.firstName, module: c.code == whole.mod.code}
	f.loop = l
	if !slices.ContainsFunc(back, func(pc int) bool { return f.Instrs[pc].Reachable }) {
		return nil // the code leaves in every turn
	}
	// What the Go reads, without what only the code after a leave does.
	reads = readFirst(code, header, a.nregs, func(pc int) []int { return f.successors(pc) },
		func(pc int) bool { return f.Instrs[pc].info.Class == opGeneric && !f.quick(pc) })
	used, stored := make([]bool, len(names)), make([]bool, len(names))
	for pc := range f.Instrs {
		if ti := f.Instrs[pc]; ti.Reachable && ti.info.Class != opLeave {
			reads, writes := bytecode.RegEffects(code, code.Instrs[pc])
			for _, r := range reads {
				if i := int(r) - a.firstName; i >= 0 && !stored[i] {
					used[i], names[i].pc = true, pc
				}
			}
			for _, r := range writes {
				if i := int(r) - a.firstName; i >= 0 {
					used[i], stored[i], names[i].pc = true, true, pc
				}
			}
		}
	}
	l.names = slices.Clone(names)
	for i := range l.names {
		if !used[i] {
			l.names[i].index = -1
		}
	}
	for r, read := range reads {
		if !read {
			continue
		}
		t := f.Instrs[header].In[r].Type
		if t.Kind == KindCell {
			continue // the code takes the cells of its variables first
		}
		if !loopEntry(t) {
			return nil
		}
		l.hold = append(l.hold, loopReg{r, t})
	}
	if err := l.checkForms(); err != nil {
		return nil
	}
	l.Worth = l.saves() >= leastSaved
	return l
}

// loopEntry reports whether the Go of a loop can take a value of the type t
// out of a register at its entry.
func loopEntry(t Type) bool {
	return t.Kind == KindNone || t.Kind.isIter() || t.Kind.IsData() || t.Kind == KindIter && entryIters[t.Name] != ""
}

// entryIters are the constants of aotrt for the interpreter's iterators, by
// the name of the type (iterOf).
var entryIters = map[string]string{
	"dict": "IterKeys", "keys": "IterKeys", "values": "IterValues", "items": "IterItems", "set": "IterSet", "deque": "IterDeque",
	"enumerate": "IterEnumerate", "zip": "IterZip", "reversed": "IterReversed", "object": "IterAny",
}

// isIter reports whether k is an iterator whose fields the Go holds.
func (k Kind) isIter() bool {
	switch k {
	case KindRangeIter, KindListIter, KindTupleIter, KindStrIter, KindBytesIter:
		return true
	}
	return false
}

// checkForms returns an error where two paths that meet have values in one
// register that the Go cannot hold in one variable.
func (l *Loop) checkForms() error {
	f := l.Func
	for pc := range f.Instrs {
		if !f.Instrs[pc].Reachable {
			continue
		}
		for _, s := range f.successors(pc) {
			for r, to := range f.Instrs[s].In {
				from := f.slotAfter(pc, s, r)
				if _, ok := l.convert(s, r, from, *to); !ok {
					return fmt.Errorf("instruction %d: r%d is %s and becomes %s", pc, r, from.Type, to.Type)
				}
			}
		}
	}
	return nil
}

// convert reports whether register r, whose slot is from after an instruction
// and to before the next one, s, has to be moved to another variable, and
// whether that can be done.
func (l *Loop) convert(s, r int, from, to Slot) (move, ok bool) {
	k, into := from.Type.Kind, to.Type.Kind
	if from.Binding == Unset || to.Binding == Unset || k == into || l.temporary(r) && !containsReg(l.Func.Instrs[s].Live, int32(r)) {
		return false, true
	}
	x, y := &layouts[k], &layouts[into]
	if slices.Equal(x.vars, y.vars) {
		return false, true
	}
	return true, x.box != "" && len(y.vars) == 1 && y.vars[0].typ == "aotrt.Value"
}

// temporary reports whether r is a temporary of the frame, no local and no
// name.
func (l *Loop) temporary(r int) bool {
	return r >= len(l.Func.Code.LocalsPlusNames) && r < l.firstName
}

// slotAfter returns the slot of register r after the instruction pc on its
// way to s.
func (f *Function) slotAfter(pc, s, r int) Slot {
	info := &f.Instrs[pc].info
	slot := *f.Instrs[pc].In[r]
	lists := [][]regType{info.Writes}
	if s == pc+1 {
		lists = append(lists, info.Next, info.NextIs)
	}
	if target, _ := bytecode.ControlFlow(&f.Code.Instrs[pc]); s == target {
		lists = append(lists, info.Taken, info.TakenIs)
	}
	for _, ws := range lists {
		for _, w := range ws {
			if int(w.Reg) == r {
				slot = Slot{Type: w.Type, Binding: Set}
				if w.Type.Kind == KindNever {
					slot = Slot{}
				}
			}
		}
	}
	return slot
}

// flowOf returns the instructions that may follow pc, without those of the
// handlers.
func flowOf(code *bytecode.Code, pc int) []int {
	var out []int
	target, fall := bytecode.ControlFlow(&code.Instrs[pc])
	if fall && pc+1 < len(code.Instrs) {
		out = append(out, pc+1)
	}
	if target >= 0 {
		out = append(out, target)
	}
	return out
}

// loopBody returns the instructions of the loop: the header, and all from
// which one of the jumps back is reached without passing it.
func loopBody(code *bytecode.Code, header int, back []int) (inside []bool, size int) {
	before := make([][]int, len(code.Instrs))
	for pc := range code.Instrs {
		for _, s := range flowOf(code, pc) {
			before[s] = append(before[s], pc)
		}
	}
	inside = make([]bool, len(code.Instrs))
	inside[header], size = true, 1
	work := slices.Clone(back)
	for len(work) > 0 {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		if inside[pc] {
			continue
		}
		inside[pc] = true
		size++
		work = append(work, before[pc]...)
	}
	return inside, size
}

// readFirst returns the registers, of n, that the code from the instruction
// start on reads before it writes them, where next returns the instructions
// that follow one: none for one that does not count. The instructions of which
// inFrame is true read the registers of the frame, which does not count.
func readFirst(code *bytecode.Code, start, n int, next func(pc int) []int, inFrame func(pc int) bool) []bool {
	// The instructions, and what each reads and writes.
	type step struct {
		reads, writes []int32
		next          []int
		live          []bool
	}
	steps := map[int]*step{}
	var order []int
	for work := []int{start}; len(work) > 0; {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		if steps[pc] != nil {
			continue
		}
		s := &step{next: next(pc), live: make([]bool, n)}
		if len(s.next) != 0 {
			s.reads, s.writes = bytecode.RegEffects(code, code.Instrs[pc])
			if inFrame(pc) {
				s.reads = nil
			}
		}
		steps[pc] = s
		order = append(order, pc)
		work = append(work, s.next...)
	}
	slices.Sort(order)
	for changed := true; changed; {
		changed = false
		for i := len(order) - 1; i >= 0; i-- {
			s := steps[order[i]]
			for r := range n {
				if s.live[r] {
					continue
				}
				live, written := containsReg(s.reads, int32(r)), containsReg(s.writes, int32(r))
				in := &code.Instrs[order[i]]
				for _, t := range s.next {
					// The end of a loop leaves its variable as it is.
					end := in.Op == bytecode.OpForIter && t == int(in.C)
					live = live || (!written || end) && steps[t].live[r]
				}
				if live {
					s.live[r], changed = true, true
				}
			}
		}
	}
	return steps[start].live
}
