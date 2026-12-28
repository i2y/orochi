package aot

import (
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file chooses in which form a function is compiled.
//
// The frameless form (aotFast_<id>, gen_fast.go) is a Go function of the
// arguments: it pushes no frame of the interpreter and calls other frameless
// functions as Go calls functions. It can do what neither runs Python code nor
// raises, and stops where the interpreter would do either; the frames of the
// calls that are running are made then. The names that it and its callees
// read are checked before it is entered (closure.go).
//
// The other form, the framed one (aotBody_<id>), has a frame.

// chooseFrameless sets Function.Frameless of the functions of a program: of
// those whose code allows it (framelessCode) and that call only frameless
// ones. The functions of a recursion allow it to each other.
func chooseFrameless(fns []*Function) {
	for _, f := range fns {
		f.Frameless = f.framelessCode()
	}
	for changed := true; changed; {
		changed = false
		for _, f := range fns {
			if f.Frameless && f.callsFramed() {
				f.Frameless = false
				changed = true
			}
		}
	}
	for _, f := range fns {
		if p := f.plain; f.Frameless && p != nil {
			if p.Loops, p.Frameless = f.Loops, true; !p.framelessCode() || p.callsFramed() {
				f.plain = nil
			}
		}
	}
}

// framelessCode reports whether the code of f itself can do without a frame:
// all of it is typed, and each loop is compiled on its own as well. The eval
// breaker ends a frameless loop, whatever is left of it: at the first signal,
// collection or switch of threads the interpreter goes on with it, and would
// stay in it. The loops of a generator expression in place are none of these:
// the interpreter does all of it then, and goes on after it.
func (f *Function) framelessCode() bool {
	for pc := range f.Instrs {
		ti := f.Instrs[pc]
		if !ti.Reachable {
			continue
		}
		if in := f.Code.Instrs[pc]; ti.info.Class == opGeneric || in.Op == bytecode.OpJumpBackward && !f.folded.inPlace(pc) && !slices.Contains(f.Loops, int(in.A)) {
			return false
		}
	}
	_, err := f.statics(nil)
	return err == nil
}

// FramelessLoops takes every loop of the functions of a program to be compiled
// on its own as well (Function.Loops), so that a function with loops needs no
// frame, and chooses the forms of the functions again. For the tests of
// frameless code: where it stops in a loop, the interpreter runs the rest.
func FramelessLoops(reports ...*Report) {
	var fns []*Function
	for _, r := range reports {
		fns = append(fns, r.Accepted()...)
	}
	for _, f := range fns {
		f.Loops = f.headers()
	}
	chooseFrameless(fns)
}

// headers returns the headers of the loops of f, sorted.
func (f *Function) headers() []int {
	var out []int
	for pc, in := range f.Code.Instrs {
		if f.Instrs[pc].Reachable && in.Op == bytecode.OpJumpBackward && !f.folded.inPlace(pc) && !slices.Contains(out, int(in.A)) {
			out = append(out, int(in.A))
		}
	}
	slices.Sort(out)
	return out
}

// callsFramed reports whether f calls a function that has a frame.
func (f *Function) callsFramed() bool {
	return slices.ContainsFunc(f.Instrs, func(ti *Instr) bool {
		if !ti.Reachable || ti.Call == nil {
			return false
		}
		callees := ti.Call.Callees()
		return len(callees) == 0 && ti.Call.Kind == CallFunc || slices.ContainsFunc(callees, func(c *Function) bool { return !c.Frameless })
	})
}

// A static is an object that a register holds and that a name says: a global
// of the module, or the attribute attr of one that is a module or a class; or it
// is the constant konst-1 of the code. Code whose closure was checked needs no
// variable for it, as long as no Python code runs that could change what the
// name says.
type static struct {
	global *Global
	attr   string
	konst  int
	method *Function // the attribute attr of a class
}

// fn returns the function of the program that the static is, or nil.
func (s static) fn() *Function {
	switch {
	case s.global == nil:
		return nil
	case s.method != nil:
		return s.method
	case s.attr == "":
		return s.global.Func
	}
	if i := slices.Index(s.global.Attrs, s.attr); i >= 0 && i < len(s.global.AttrFuncs) {
		return s.global.AttrFuncs[i]
	}
	return nil
}

// statics returns the statics that the registers hold before each instruction
// that the code reaches. after, when it is not nil, changes those after the
// instruction pc. The error says which live register holds an object that has
// not one name on all paths.
func (f *Function) statics(after func(pc int, out map[int32]static)) ([]map[int32]static, error) {
	n := len(f.Code.Instrs)
	in := make([]map[int32]static, n)
	if n == 0 {
		return in, nil
	}
	start := 0
	if f.loop != nil {
		start = f.loop.Header
	}
	in[start] = map[int32]static{}
	for work := []int{start}; len(work) > 0; {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		out := f.staticsAfter(pc, in[pc])
		if after != nil {
			after(pc, out)
		}
		for _, s := range f.successors(pc) {
			if s < 0 || s >= n {
				return in, fmt.Errorf("instruction %d goes to %d, outside the code", pc, s)
			}
			if in[s] == nil {
				in[s] = make(map[int32]static, len(out))
				for r, x := range out {
					in[s][r] = x
				}
				work = append(work, s)
				continue
			}
			// The registers of which all paths say the same.
			changed := false
			for r, x := range in[s] {
				if y, ok := out[r]; !ok || y != x {
					delete(in[s], r)
					changed = true
				}
			}
			if changed {
				work = append(work, s)
			}
		}
	}
	for pc := range f.Instrs {
		if in[pc] == nil {
			continue
		}
		for r, s := range f.Instrs[pc].In {
			if _, ok := in[pc][int32(r)]; !ok && s.Type.Kind.isStatic() && containsReg(f.Instrs[pc].Live, int32(r)) {
				return in, fmt.Errorf("instruction %d: r%d holds %s by several names", pc, r, s.Type)
			}
		}
	}
	return in, nil
}

// isStatic reports whether a value of kind k is an object that a name says,
// and no data.
func (k Kind) isStatic() bool {
	switch k {
	case KindFunc, KindMathModule, KindModule, KindMathFunc, KindBuiltin, KindClass:
		return true
	}
	return false
}

// staticsAfter returns the statics after the instruction pc.
func (f *Function) staticsAfter(pc int, in map[int32]static) map[int32]static {
	ins, ti := f.Code.Instrs[pc], f.Instrs[pc]
	out := make(map[int32]static, len(in)+1)
	for r, x := range in {
		out[r] = x
	}
	for _, ws := range [][]regType{ti.info.Writes, ti.info.Next, ti.info.Taken} {
		for _, w := range ws {
			delete(out, w.Reg)
		}
	}
	if ins.Op == bytecode.OpLoadConst {
		if _, ok := kwNamesOf(f.Code, pc); ok {
			out[ins.A] = static{konst: int(ins.B) + 1}
		}
		return out
	}
	if !ti.Result.Kind.isStatic() {
		return out
	}
	switch ins.Op {
	case bytecode.OpLoadGlobal:
		if ti.Global != nil && !ti.Global.interpreted() {
			out[ins.A] = static{global: ti.Global}
		}
	case bytecode.OpLoadMethod:
		if owner, ok := in[ins.B]; ok && owner.attr == "" {
			x := static{global: owner.global, attr: ti.Attr}
			if m, ok := ti.info.Data.(*classFunc); ok {
				x.attr, x.method = m.name, m.ref.cand.fn
			}
			out[ins.A] = x
		}
	case bytecode.OpMove:
		if x, ok := in[ins.B]; ok {
			out[ins.A] = x
		}
	}
	return out
}

// successors returns the instructions that the instruction pc goes to in the
// compiled code: those of the control flow, without the ways that the types
// decide.
func (f *Function) successors(pc int) []int {
	info := &f.Instrs[pc].info
	var out []int
	target, fall := bytecode.ControlFlow(&f.Code.Instrs[pc])
	if fall && !info.NoNext {
		out = append(out, pc+1)
	}
	if target >= 0 && !info.NoJump {
		out = append(out, target)
	}
	return out
}

// What an instruction of compiled code saves or costs (negative) against the
// interpreter, in half nanoseconds, as measured. One in its generic form costs
// more than in the interpreter, since the registers are written to the frame and
// taken out of it again; cost.go has those that run Python code.
const (
	savedMove    = 0   // of a register, a constant or a name that is known
	savedTyped   = 4   // arithmetic, a comparison, an item, an attribute, a jump
	savedUnknown = 2   // one of these with a test of operands of which nothing is known
	savedIter    = -1  // a step of an iterator of which nothing is known
	savedCall    = 10  // of a compiled function
	savedQuick   = 1   // an instruction in its generic form that first tries the part without Python code
	savedGuess   = -1  // one with an operand of which nothing is known: it saves 5 to 10, or costs 8 where both parts run
	savedGeneric = -3  // any other instruction in its generic form
	savedAnyIter = -6  // a step of an iterator in its generic form
	savedAnyCall = -10 // a call in its generic form
	savedLeave   = -40 // the interpreter goes on, and enters the loop again
	leastSaved   = 6   // in a turn, below which the code is not worth its entry, 12 to 15, and its size
	loopTurns    = 10  // the turns that a loop is taken to have
)

// nameUses returns, for each variable of the module that the loop has in a
// register and never writes, before which instructions its value is needed:
// where the code can come to a read of it before an instruction in its generic
// form, after which it is looked up again. The others are nil.
func (l *Loop) nameUses() [][]bool {
	uses := make([][]bool, len(l.names))
	if !slices.ContainsFunc(l.names, func(n nameReg) bool { return n.index >= 0 }) {
		return uses
	}
	f := l.Func
	before := make([][]int, len(f.Instrs))
	reads, written := make([][]int, len(l.names)), make([]bool, len(l.names))
	for pc, ti := range f.Instrs {
		if !ti.Reachable || ti.info.Class == opLeave {
			continue
		}
		for _, s := range f.successors(pc) {
			before[s] = append(before[s], pc)
		}
		r, w := bytecode.RegEffects(f.Code, f.Code.Instrs[pc])
		for _, r := range r {
			if i := int(r) - l.firstName; i >= 0 {
				reads[i] = append(reads[i], pc)
			}
		}
		for _, r := range w {
			if i := int(r) - l.firstName; i >= 0 {
				written[i] = true
			}
		}
	}
	for i, name := range l.names {
		if name.index < 0 || written[i] {
			continue
		}
		uses[i] = make([]bool, len(f.Instrs))
		for work := reads[i]; len(work) > 0; {
			pc := work[len(work)-1]
			work = work[:len(work)-1]
			if uses[i][pc] {
				continue
			}
			uses[i][pc] = true
			for _, p := range before[pc] {
				if ti := f.Instrs[p]; ti.info.Class != opGeneric || ti.rule != nil || f.quick(p) {
					work = append(work, p)
				}
			}
		}
	}
	return uses
}

// usedAfter reports whether a variable is needed after the instruction pc, of
// which uses is what nameUses says.
func (l *Loop) usedAfter(uses []bool, pc int) bool {
	return uses == nil || slices.ContainsFunc(l.Func.successors(pc), func(s int) bool { return uses[s] })
}

// saves returns what a turn of the loop saves against the interpreter. Each
// loop inside it counts with loopTurns of its own turns.
func (l *Loop) saves() int {
	f, sum := l.Func, 0
	own, _ := loopBody(f.Code, l.Header, l.Back)
	inner := map[int][]int{} // the jumps back to each header
	for pc, in := range f.Code.Instrs {
		if h := int(in.A); in.Op == bytecode.OpJumpBackward && own[pc] && h != l.Header {
			inner[h] = append(inner[h], pc)
		}
	}
	times := make([]int, len(f.Instrs))
	for pc := range times {
		times[pc] = 1
	}
	for h, back := range inner {
		body, _ := loopBody(f.Code, h, back)
		for pc, ok := range body {
			if ok {
				times[pc] = min(times[pc]*loopTurns, loopTurns*loopTurns*loopTurns)
			}
		}
	}
	for pc := range f.Instrs {
		ti := f.Instrs[pc]
		if !ti.Reachable || !own[pc] {
			continue
		}
		saved := savedTyped
		switch op := f.Code.Instrs[pc].Op; {
		case ti.info.Class == opLeave:
			saved = savedLeave
		case ti.info.Class == opGeneric && ti.rule == nil && f.knownCost(pc) != 0:
			saved = f.knownCost(pc)
		case op == bytecode.OpForIter && f.quick(pc):
			saved = savedIter
		case f.quick(pc):
			saved = savedQuick
			if op != bytecode.OpLoadAttr && op != bytecode.OpLoadMethod && op != bytecode.OpJumpIfTrue && op != bytecode.OpJumpIfFalse && op != bytecode.OpNot {
				reads, _ := bytecode.RegEffects(f.Code, f.Code.Instrs[pc])
				if slices.ContainsFunc(reads, func(r int32) bool { return r >= 0 && ti.In[r].Type.Kind.IsAny() }) {
					saved = savedGuess
					if slices.ContainsFunc(reads, func(r int32) bool { return r >= 0 && ti.In[r].Type.long }) {
						saved = savedUnknown // they are ints
					}
				}
			}
		case ti.info.Class == opGeneric && ti.rule == nil:
			saved = savedGeneric
			switch op {
			case bytecode.OpCall, bytecode.OpCallKw, bytecode.OpCallEx:
				saved = savedAnyCall
			case bytecode.OpForIter:
				saved = savedAnyIter
			}
		case ti.info.Call != nil:
			saved = savedCall
		case slices.Contains(ti.info.Stops, StopOperand):
			saved = savedUnknown
		case op == bytecode.OpForIter && ti.In[f.Code.Instrs[pc].B].Type.Name == "object":
			saved = savedIter
		case op == bytecode.OpMove || op == bytecode.OpLoadConst || op == bytecode.OpLoadInt || op == bytecode.OpLoadGlobal || op == bytecode.OpLoadNull || op == bytecode.OpJump:
			saved = savedMove
		}
		sum += saved * times[pc]
	}
	return sum
}
