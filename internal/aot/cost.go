package aot

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has what an instruction in its generic form costs against the
// interpreter, where that is more than the usual: a call of Python code, above
// all.
//
// The interpreter calls a Python function without leaving its own loop. From
// compiled code the same call starts an evaluation of its own, which costs more
// than the arithmetic around it saves: such a call is worth compiled code around
// it only where that does a lot. The numbers are in the unit of those of
// Loop.saves and Function.gain, in which an instruction with known types saves
// 4: half a nanosecond, as measured on an M4 Max.
const (
	costFunction  = -24 // the call of a function
	costMethod    = -32 // that of a method, or of what a class method or a bound method calls
	costInit      = -44 // that of a class with an __init__
	costProperty  = -16 // the attribute that a property gives
	costGenerator = -14 // a step of a generator
	costMember    = -14 // a comparison with a member of an enumeration
	costClassAttr = -6  // an attribute of a class
)

// knownCost returns what the generic instruction pc costs where it is known, or
// likely, to run a Python function or to be one of the others above, and 0 for
// any other.
func (f *Function) knownCost(pc int) int {
	in, ti := f.Code.Instrs[pc], f.Instrs[pc]
	switch in.Op {
	case bytecode.OpCall, bytecode.OpCallKw, bytecode.OpCallEx:
		return f.callCost(pc, in, ti.In[in.B].Type)
	case bytecode.OpLoadAttr:
		if f.mod.getter(ti.In[in.B].Type, f.Code.Names[in.C]) {
			return costProperty
		}
		if f.loadsClass(pc, in.B) != nil {
			return costClassAttr
		}
	case bytecode.OpEq, bytecode.OpNe:
		if f.loadsMember(pc, in.B) || f.loadsMember(pc, in.C) {
			return costMember
		}
	case bytecode.OpForIter:
		if f.generator(pc, in.B) {
			return costGenerator
		}
	}
	return 0
}

// callCost is knownCost for the call in at pc of an object of the type callee.
func (f *Function) callCost(pc int, in bytecode.Instr, callee Type) int {
	switch callee.Kind {
	case KindFunc, KindDef:
		return costFunction
	case KindBound:
		return costMethod
	case KindClass:
		return f.mod.classes.classes[callee.Name].callCost()
	}
	from := f.writer(pc, in.B)
	if from < 0 {
		return 0
	}
	switch in := f.Code.Instrs[from]; in.Op {
	case bytecode.OpLoadMethod:
		if len(f.mod.classes.withMethod(f.Code.Names[in.C])) > 0 {
			return costMethod
		}
	case bytecode.OpLoadGlobal:
		// Something keeps the analysis from a call of it (Global.interpreted).
		if name := f.Code.Names[in.B]; f.mod.namesFunction(name) {
			return costFunction
		} else if c := f.mod.classOfName(name); c != nil {
			return c.callCost()
		}
	}
	return 0
}

// small reports whether a call of f by the interpreter is expected to take longer
// than to interpret f: its code does less than the entry costs.
func (f *Function) small() bool {
	if len(f.loopsBack()) != 0 {
		return false
	}
	// The instructions from which the code comes to no return, but to an
	// exception, do not count.
	n := len(f.Instrs)
	raises := slices.Repeat([]bool{true}, n)
	for again := true; again; {
		again = false
		for pc := n - 1; pc >= 0; pc-- {
			if !raises[pc] || !f.Instrs[pc].Reachable {
				continue
			}
			if f.Code.Instrs[pc].Op == bytecode.OpReturn || slices.ContainsFunc(f.successors(pc), func(s int) bool { return !raises[s] }) {
				raises[pc], again = false, true
			}
		}
	}
	if raises[0] {
		return false
	}
	// The gains are those of a function that does more. Of one that does next to
	// nothing else, a call of a builtin function saves the whole entry, and the
	// load of an attribute nothing: the code has not looked at the object before.
	sum := f.gain(raises, nil)
	for pc, times := range f.times(raises, nil) {
		switch ti := f.Instrs[pc]; {
		case times == 0:
		case ti.Call != nil && ti.Call.ref == nil:
			sum += 8 * times
		case ti.rule != nil && f.Code.Instrs[pc].Op == bytecode.OpLoadAttr:
			sum -= gainTyped * times
		}
	}
	return sum < 0
}

// callCost is what a call of the class c costs.
func (c *class) callCost() int {
	if c == nil || !c.dataclass && c.method("__init__") == nil && c.method("__new__") == nil {
		return 0
	}
	return costInit
}

// namesFunction reports whether the global name of the module is one of its
// functions, or one that it imports from another module of the program.
func (mi *moduleInfo) namesFunction(name string) bool {
	if len(mi.writes[name]) != 1 || mi.otherWrites[name] {
		return false
	}
	if defs := mi.topDefs[name]; len(defs) > 0 {
		return len(defs[0].decorators()) == 0
	}
	if bs := mi.imports[name]; len(bs) == 1 && bs[0].kind == bindAttr && mi.prog != nil {
		if file := mi.prog.byName[bs[0].module]; file != nil && file.unit != nil {
			ref, state := mi.prog.functionExport(file, bs[0].attr, map[string]bool{})
			return state == exportFunc && len(ref.def.decorators()) == 0
		}
	}
	return false
}

// getter reports whether the attribute name of an object of the type t is one
// that its class computes by a function of the program: a property.
func (mi *moduleInfo) getter(t Type, name string) bool {
	if mi.classes == nil {
		return false
	}
	if t.Kind == KindOptional {
		t = *t.Elem
	}
	is := func(c *class) bool {
		d := c.method(name)
		x := c.attrs[name]
		return d != nil && len(d.decorators()) > 0 || d == nil && x != nil && x.property
	}
	if t.Kind == KindInstance {
		c := mi.classes.classes[t.Name]
		return c != nil && is(c)
	}
	return t.Kind.IsAny() && slices.ContainsFunc(mi.classes.order, is) && len(mi.classes.withAttr(name)) == 0
}

// writer returns the last instruction before pc, in the order of the code, that
// writes the register r, or -1. That is not the one on every path, but a good
// guess.
func (f *Function) writer(pc int, r int32) int {
	for pc--; pc >= 0; pc-- {
		if _, w := bytecode.RegEffects(f.Code, f.Code.Instrs[pc]); slices.Contains(w, r) {
			return pc
		}
	}
	return -1
}

// loadsClass returns the class of the module whose name the register r was loaded
// from, before the instruction pc, or nil.
func (f *Function) loadsClass(pc int, r int32) *class {
	if from := f.writer(pc, r); from >= 0 && f.Code.Instrs[from].Op == bytecode.OpLoadGlobal {
		return f.mod.classOfName(f.Code.Names[f.Code.Instrs[from].B])
	}
	return nil
}

// loadsMember is loadsClass for an attribute of an enumeration.
func (f *Function) loadsMember(pc int, r int32) bool {
	from := f.writer(pc, r)
	if from < 0 || f.Code.Instrs[from].Op != bytecode.OpLoadAttr {
		return false
	}
	c := f.loadsClass(from, f.Code.Instrs[from].B)
	return c != nil && slices.ContainsFunc(c.mro, func(k *class) bool { return k.enum })
}

// generator reports whether the register r holds, before the instruction pc, a
// generator that the code has made: by a generator expression, or by the call of
// a function of the module with a yield.
func (f *Function) generator(pc int, r int32) bool {
	for range 8 {
		if pc = f.writer(pc, r); pc < 0 {
			return false
		}
		switch in := f.Code.Instrs[pc]; in.Op {
		case bytecode.OpMove, bytecode.OpGetIter:
			r = in.B
		case bytecode.OpCall, bytecode.OpCallKw:
			// A loop does not reach what is before it, which has no types then.
			if ti := f.Instrs[pc]; ti.Reachable {
				if ref := f.mod.funcRefs[ti.In[in.B].Type.Name]; ref != nil && ref.cand != nil {
					return ref.cand.code.Flags&coGenerator != 0
				}
			}
			from := f.writer(pc, in.B)
			for from >= 0 && f.Code.Instrs[from].Op == bytecode.OpMove {
				from = f.writer(from, f.Code.Instrs[from].B)
			}
			if from < 0 {
				return false
			}
			switch in := f.Code.Instrs[from]; in.Op {
			case bytecode.OpMakeFunction:
				return f.Code.Consts[in.B].Code.Flags&coGenerator != 0
			case bytecode.OpLoadGlobal:
				defs := f.mod.topDefs[f.Code.Names[in.B]]
				return len(defs) == 1 && defs[0].cand != nil && defs[0].cand.code.Flags&coGenerator != 0
			}
			return false
		default:
			return false
		}
	}
	return false
}
