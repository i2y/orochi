package aot

import (
	"fmt"
	"maps"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file finds the objects that the code need not make: those that a small
// function in place (gen_inline.go) makes, and of which the code only loads and
// assigns attributes:
//
//	def distance(p, q):
//	    d = p.minus(q)  # return Point(self.x - o.x, self.y - o.y)
//	    return d.dot(d)
//
// The code has the values of the attributes in an array of its own, and with them
// the class and the shape that the object would have (aotrt.Plan). The views of
// such an object are those of an object that has them (aotrt.PlanView). Where the
// interpreter goes on, or a call is made after all, the code makes the object
// first. It then is one like any other: the plan is nil from there on, and the
// object is in a variable.
//
// The object may be in several registers, and each register has at an instruction
// the same object on every way there, or none. In a loop it is another one in
// each turn, so that no register may still have the last one when the next is
// made.

// unmade is an object that the code need not make.
type unmade struct {
	plan, values, obj string // the variables
	n                 int    // the attributes
}

// make returns the code that makes the object, if there is none yet.
func (u *unmade) make() string {
	return fmt.Sprintf("if %s != nil {\n%s, %s = aotrt.Make(%s, &%s), nil\n}\n", u.plan, u.obj, u.plan, u.plan, u.values)
}

// newUnmade returns the object of the call at pc, with n attributes.
func (fg *funcGen) newUnmade(pc, n int, more string) *unmade {
	depth := 0
	if fg.inlined != nil {
		depth = fg.inlined.depth
	}
	name := fmt.Sprintf("%d_%d%s", depth, pc, more)
	return &unmade{plan: "n" + name, values: "d" + name, obj: "o" + name, n: n}
}

// declareUnmade declares the variables of u.
func (fg *funcGen) declareUnmade(u *unmade) {
	fg.declare(u.plan, "*aotrt.Plan")
	fg.declare(u.values, fmt.Sprintf("[%d]aotrt.Value", u.n))
	fg.declare(u.obj, "aotrt.Value")
}

// The objects by the registers in the analysis: made by the call at an
// instruction pc (pc+1), the argument for the parameter p of a function in place
// (-1-p), or none, since the local is unbound (0). A register that is not there
// has something else.
type unmadeIn map[int]int

// newFields returns how many attributes the object has that the call at pc makes
// and nothing else has yet, or 0 for another call.
func (fg *funcGen) newFields(pc int) int {
	fns := fg.callsInPlace(pc)
	if len(fns) != 1 || fg.fn.Instrs[pc].Result.Kind != KindInstance {
		return 0
	}
	if n, ok := fg.fn.Instrs[pc].info.Data.(*newObject); ok {
		if slices.ContainsFunc(n.class.mro, func(c *class) bool { return c.defs["__del__"] != nil }) {
			return 0
		}
		return fns[0].fields
	}
	return fns[0].fresh
}

// findUnmade finds which objects the code need not make, and where they are.
func (fg *funcGen) findUnmade() {
	fg.unmadeAt, fg.unmades = nil, nil
	if fg.framed() || fg.fn.folded != nil || fg.makesObject() {
		return
	}
	some := fg.inlined != nil && len(fg.inlined.unmade) > 0
	for pc := range fg.co.Instrs {
		some = some || fg.reach[pc] && fg.newFields(pc) > 0
	}
	if !some {
		return
	}
	made := map[int]bool{}
	for {
		n := len(made)
		at := fg.flowUnmade(made)
		for pc, in := range at {
			if in == nil {
				continue
			}
			reads, _ := bytecode.RegEffects(fg.co, fg.co.Instrs[pc])
			for _, r := range reads {
				if id := in[int(r)]; id != 0 && !fg.leavesUnmade(pc, int(r), id) {
					made[id] = true
				}
			}
		}
		if len(made) == n {
			fg.unmadeAt = at
			break
		}
	}
	fg.unmades = map[int]*unmade{}
	for pc := range fg.co.Instrs {
		if n := 0; fg.reach[pc] && !made[pc+1] {
			if n = fg.newFields(pc); n > 0 {
				fg.unmades[pc+1] = fg.newUnmade(pc, n, "")
			}
		}
	}
	if fg.inlined == nil {
		return
	}
	for p, u := range fg.inlined.unmade {
		if !made[-1-p] {
			fg.unmades[-1-p] = u
		}
	}
	if fg.inlined.result != nil {
		// The caller has the variables of the object that the function returns.
		for pc, in := range fg.co.Instrs {
			if fg.reach[pc] && in.Op == bytecode.OpReturn {
				fg.unmades[fg.unmadeAt[pc][int(in.A)]] = fg.inlined.result
			}
		}
	}
}

// flowUnmade returns the objects before each instruction, without those in made,
// to which it adds what no register has on all ways.
func (fg *funcGen) flowUnmade(made map[int]bool) []unmadeIn {
	at := make([]unmadeIn, len(fg.co.Instrs))
	start := unmadeIn{}
	for r := len(fg.fn.Params); r < fg.nloc; r++ {
		if fg.slot(0, r).Binding == Unset {
			start[r] = 0
		}
	}
	if fg.inlined != nil {
		for p := range fg.inlined.unmade {
			if !made[-1-p] {
				start[p] = -1 - p
			}
		}
	}
	at[0] = start
	for work := []int{0}; len(work) > 0; {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		out := fg.unmadeAfter(pc, at[pc], made)
		for _, s := range fg.succs[pc] {
			both := out
			if at[s] != nil {
				both = fg.unmadeBoth(s, at[s], out, made)
				if maps.Equal(both, at[s]) {
					continue
				}
			}
			at[s] = maps.Clone(both)
			for r, id := range at[s] {
				if id != 0 && fg.slot(s, r).Type.Kind != KindInstance {
					if fg.matters(s, r) {
						made[id] = true
					}
					delete(at[s], r)
				}
			}
			work = append(work, s)
		}
	}
	return at
}

// matters reports whether something reads register r at the instruction pc or
// later: also a stop, which writes the locals.
func (fg *funcGen) matters(pc, r int) bool {
	return r < fg.nloc && fg.inlined == nil || containsReg(fg.fn.Instrs[pc].Live, int32(r))
}

// unmadeBoth returns what the registers have before the instruction s where they
// have a on one way and b on another.
func (fg *funcGen) unmadeBoth(s int, a, b unmadeIn, made map[int]bool) unmadeIn {
	out := unmadeIn{}
	for _, both := range [][2]unmadeIn{{a, b}, {b, a}} {
		for r, id := range both[0] {
			switch other, ok := both[1][r]; {
			case ok && (other == id || other == 0):
				out[r] = id // a flag says whether the local is bound
			case ok && id == 0:
			case id != 0 && fg.matters(s, r):
				made[id] = true
			}
		}
	}
	return out
}

// unmadeAfter returns what the registers have after the instruction pc.
func (fg *funcGen) unmadeAfter(pc int, in unmadeIn, made map[int]bool) unmadeIn {
	i, ti, out := fg.co.Instrs[pc], fg.fn.Instrs[pc], maps.Clone(in)
	_, writes := bytecode.RegEffects(fg.co, i)
	for _, w := range ti.info.Writes {
		writes = append(writes, w.Reg)
	}
	for _, r := range writes {
		delete(out, int(r))
	}
	switch i.Op {
	case bytecode.OpMove:
		if id, ok := in[int(i.B)]; ok {
			out[int(i.A)] = id
		}
		return out
	case bytecode.OpLoadNull:
		if int(i.A) < fg.nloc {
			out[int(i.A)] = 0
		}
		return out
	case bytecode.OpLoadMethod:
		if m, ok := ti.info.Data.(*boundMethod); ok && !m.static && in[int(i.B)] != 0 {
			out[int(i.A)+1] = in[int(i.B)]
		}
		return out
	}
	if id := pc + 1; !made[id] && fg.newFields(pc) > 0 {
		for r, old := range out {
			if old != id {
				continue
			}
			// The object of the turn before. A local can still have it when it gets
			// the new one next.
			if next := fg.co.Instrs[pc+1]; r < fg.nloc && next.Op == bytecode.OpMove && int(next.A) == r && next.B == i.A && !fg.labels[pc+1] {
				continue
			}
			if fg.matters(pc+1, r) {
				made[id] = true
			}
			delete(out, r)
		}
		if out[int(i.A)] = id; made[id] {
			delete(out, int(i.A))
		}
	}
	return out
}

// leavesUnmade reports whether the instruction pc, which reads register r with
// the object id, takes no more of it than its attributes.
func (fg *funcGen) leavesUnmade(pc, r, id int) bool {
	in, ti := fg.co.Instrs[pc], fg.fn.Instrs[pc]
	switch {
	case in.Op == bytecode.OpMove || in.Op == bytecode.OpCheckFast:
		return true
	case ti.info.Class != opTyped || ti.rule == nil || ti.info.NoNext || fg.kind(pc, r) != KindInstance:
		return false
	case fg.loadsObject(pc):
		return true
	case in.Op == bytecode.OpStoreAttr:
		return fg.storesObject(pc) && fg.fieldRuns[pc] == nil && int(in.C) != r
	case in.Op == bytecode.OpLoadMethod:
		m, ok := ti.info.Data.(*boundMethod)
		return ok && !m.super && !m.exception
	case in.Op == bytecode.OpReturn:
		return id > 0
	}
	if o, ok := ti.info.Data.(*operatorCall); ok && o.other >= 0 && fg.kind(pc, int(o.other)).IsAny() {
		return false // the code asks both operands for their classes
	}
	fns := fg.callsInPlace(pc)
	for i, s := range fns {
		found := false
		for p, arg := range fg.argRegs(pc, i) {
			if arg != r {
				continue
			}
			if found = true; !s.unmade[p] || !passes(fg.slot(pc, r).Type, ti.Call.Callees()[i].Params[p]) {
				return false
			}
		}
		if !found {
			return false
		}
	}
	return len(fns) > 0
}

// returnsNew returns how many attributes the object has that the function in
// place returns and that nothing else has, or 0.
func (fg *funcGen) returnsNew() int {
	var u *unmade
	for pc, in := range fg.co.Instrs {
		if !fg.reach[pc] || in.Op != bytecode.OpReturn {
			continue
		}
		x := fg.unmadeIn(pc, int(in.A))
		if x == nil || u != nil && x != u {
			return 0
		}
		u = x
	}
	if u == nil || fg.fn.Return.Kind != KindInstance {
		return 0
	}
	return u.n
}

// unmadeIn returns the object in register r before the instruction pc that the
// code need not have made, or nil.
func (fg *funcGen) unmadeIn(pc, r int) *unmade {
	if fg.unmadeAt == nil || pc >= len(fg.unmadeAt) {
		return nil
	}
	return fg.unmades[fg.unmadeAt[pc][r]]
}

// unmadeBy returns the object that the call at pc need not make, or nil.
func (fg *funcGen) unmadeBy(pc int) *unmade { return fg.unmades[pc+1] }

// unmadeObj returns the Go of the object u. It has a value where the object has
// been made.
func (fg *funcGen) unmadeObj(u *unmade) string {
	if fg.unmadeOf == nil {
		fg.unmadeOf = map[string]*unmade{}
	}
	fg.unmadeOf[u.obj] = u
	return u.obj
}

// bind sets the flag of register r, a local that is not bound everywhere.
func (fg *funcGen) bind(r int) {
	if r < fg.nloc && fg.flags[r] {
		fg.line("%s = true", fg.declare(fg.flagName(r), "bool"))
	}
}

// countUnmade returns how many objects that the code need not make the call at pc
// makes or reads.
func (fg *funcGen) countUnmade(pc int) int {
	n := 0
	if fg.unmadeBy(pc) != nil {
		n++
	}
	reads, _ := bytecode.RegEffects(fg.co, fg.co.Instrs[pc])
	for _, r := range reads {
		if fg.unmadeIn(pc, int(r)) != nil {
			n++
		}
	}
	return n
}

// makeArgs writes the code that makes the objects that the call at pc reads.
func (fg *funcGen) makeArgs(pc int) {
	reads, _ := bytecode.RegEffects(fg.co, fg.co.Instrs[pc])
	var made []*unmade
	for _, r := range reads {
		if u := fg.unmadeIn(pc, int(r)); u != nil && !slices.Contains(made, u) {
			made = append(made, u)
			fg.body.WriteString(u.make())
		}
	}
}
