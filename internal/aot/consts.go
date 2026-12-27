package aot

import (
	"math"
	"slices"
	"strconv"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file finds the constants of a program: the variables of its modules that
// get a number once, at the module level, and that no other code of the program
// writes.
//
// Frameless code has the number itself, and its closure says that the variable
// holds it (aotrt.GlobalInt). So where a program gives such a variable another
// value all the same, through globals() for example, the interpreter runs the
// functions that read it from then on.

// constant returns the number that the code of the module gives its variable
// name, or nil where that is none, or none that is known here.
func (mi *moduleInfo) constant(name string) *bytecode.Const {
	if c, ok := mi.constants[name]; ok {
		return c
	}
	if mi.constants == nil {
		mi.constants = map[string]*bytecode.Const{}
	}
	mi.constants[name] = nil // its own value can depend on it
	if ws := mi.writes[name]; len(ws) == 1 && !mi.otherWrites[name] && !mi.starImport && !mi.prog.writesAttr(name) && !mi.repeats(ws[0]) {
		if in := mi.code.Instrs[ws[0]]; in.Op == bytecode.OpStoreName || in.Op == bytecode.OpStoreGlobal {
			mi.constants[name] = mi.number(ws[0], in.A)
		}
	}
	return mi.constants[name]
}

// number returns the number that register r of the module's code has before the
// instruction pc, if the code just before it computes it out of constants.
func (mi *moduleInfo) number(pc int, r int32) *bytecode.Const {
	for targets := mi.jumpTargets(); pc > 0 && !targets[pc]; {
		pc--
		in := mi.code.Instrs[pc]
		if _, w := bytecode.RegEffects(mi.code, in); !slices.Contains(w, r) {
			continue
		}
		if c, ok := loadedConst(mi.code, in); ok {
			if c.Kind == bytecode.ConstInt && c.Big == nil || c.Kind == bytecode.ConstFloat || c.Kind == bytecode.ConstBool {
				return &c
			}
			return nil
		}
		switch op := binaryBase(in.Op); op {
		case bytecode.OpMove:
			return mi.number(pc, in.B)
		case bytecode.OpLoadName, bytecode.OpLoadGlobal:
			return mi.constant(mi.code.Names[in.B])
		case bytecode.OpNegative:
			return foldConsts(bytecode.OpSubtract, &bytecode.Const{Kind: bytecode.ConstInt}, mi.number(pc, in.B))
		case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpTrueDivide, bytecode.OpFloorDivide, bytecode.OpRemainder, bytecode.OpLshift, bytecode.OpRshift:
			return foldConsts(op, mi.number(pc, in.B), mi.number(pc, in.C))
		}
		return nil
	}
	return nil
}

// foldConsts returns the result of the operation op on a and b, or nil when it
// is not known here. A wrong one would only make a check of a closure fail.
func foldConsts(op bytecode.Op, a, b *bytecode.Const) *bytecode.Const {
	if a == nil || b == nil || a.Kind == bytecode.ConstBool || b.Kind == bytecode.ConstBool {
		return nil
	}
	if a.Kind == bytecode.ConstInt && b.Kind == bytecode.ConstInt && op != bytecode.OpTrueDivide {
		if (op == bytecode.OpLshift || op == bytecode.OpRshift) && b.Int < 0 {
			return nil
		}
		if x, wide := exactly(a.Int).binary(op, exactly(b.Int)); x.constant() && !wide.any() {
			return &bytecode.Const{Kind: bytecode.ConstInt, Int: x.lo}
		}
		return nil
	}
	float := func(c *bytecode.Const) (float64, bool) {
		if c.Kind == bytecode.ConstFloat {
			return c.Float, true
		}
		return float64(c.Int), exactly(c.Int).within(exactInts)
	}
	x, okA := float(a)
	y, okB := float(b)
	if !okA || !okB {
		return nil
	}
	switch op {
	case bytecode.OpAdd:
		x += y
	case bytecode.OpSubtract:
		x -= y
	case bytecode.OpMultiply:
		x *= y
	case bytecode.OpTrueDivide:
		if y == 0 {
			return nil
		}
		x /= y
	default:
		return nil
	}
	return &bytecode.Const{Kind: bytecode.ConstFloat, Float: x}
}

// jumpTargets says which instructions of the module's code a jump or an
// exception leads to.
func (mi *moduleInfo) jumpTargets() map[int]bool {
	if mi.targets == nil {
		mi.targets = map[int]bool{}
		for pc := range mi.code.Instrs {
			if target, _ := bytecode.ControlFlow(&mi.code.Instrs[pc]); target >= 0 {
				mi.targets[target] = true
			}
		}
		for _, h := range mi.code.Handlers {
			mi.targets[int(h.Target)] = true
		}
	}
	return mi.targets
}

// repeats reports whether the instruction pc of the module's code is in a loop.
func (mi *moduleInfo) repeats(pc int) bool {
	for at := pc; at < len(mi.code.Instrs); at++ {
		if target, _ := bytecode.ControlFlow(&mi.code.Instrs[at]); target >= 0 && target <= pc {
			return true
		}
	}
	return false
}

// writesAttr reports whether code of the program writes the attribute name of
// what it has got by an import, which can be a module.
func (p *programPick) writesAttr(name string) bool {
	if p == nil {
		return false
	}
	if p.attrWrites == nil {
		p.attrWrites = map[string]bool{}
		for _, unit := range p.units {
			unit.mi.findAttrWrites(unit.mi.code, p.attrWrites)
			for _, codes := range unit.mi.codes {
				for _, co := range codes {
					unit.mi.findAttrWrites(co, p.attrWrites)
				}
			}
		}
	}
	return p.attrWrites[name]
}

// findAttrWrites adds the names of the attributes that co writes of what it, or
// the module, has got by an import to found.
func (mi *moduleInfo) findAttrWrites(co *bytecode.Code, found map[string]bool) {
	imported := map[int32]bool{} // the registers
	for _, in := range co.Instrs {
		from := false
		switch in.Op {
		case bytecode.OpImportName, bytecode.OpImportFrom:
			from = true
		case bytecode.OpLoadGlobal, bytecode.OpLoadName:
			from = len(mi.imports[co.Names[in.B]]) > 0
		case bytecode.OpMove, bytecode.OpLoadAttr:
			from = imported[in.B]
		case bytecode.OpStoreAttr, bytecode.OpDeleteAttr:
			if name, obj, _ := ofAttr(in); imported[obj] {
				found[co.Names[name]] = true
			}
		}
		_, w := bytecode.RegEffects(co, in)
		for _, r := range w {
			imported[r] = from
		}
	}
}

// constantOfMath returns the constant name of the module math that is a finite
// number.
func constantOfMath(name string) *bytecode.Const {
	x := map[string]float64{"pi": math.Pi, "e": math.E, "tau": 2 * math.Pi}[name]
	if x == 0 {
		return nil
	}
	return &bytecode.Const{Kind: bytecode.ConstFloat, Float: x}
}

// knownVariable returns the number that the load of a variable at pc gives, if
// the code has it itself: frameless code of a constant.
func (fg *funcGen) knownVariable(pc int) *bytecode.Const {
	ti := fg.fn.Instrs[pc]
	c, ok := ti.info.Data.(*bytecode.Const)
	if !ok || fg.framed() || ti.Result.Kind != map[bytecode.ConstKind]Kind{bytecode.ConstInt: KindInt, bytecode.ConstFloat: KindFloat, bytecode.ConstBool: KindBool}[c.Kind] {
		return nil
	}
	return c
}

// loadKnown writes the load of the variable name, which holds the number c, into
// register A, and adds that to the closure. of is the module that has it, or nil
// for the code's own.
func (fg *funcGen) loadKnown(A int, of *globalVar, name string, c *bytecode.Const) error {
	kind, value := "GlobalInt", "Int: "+strconv.FormatInt(c.Int, 10)
	switch c.Kind {
	case bytecode.ConstFloat:
		kind, value = "GlobalFloat", "Float: "+fg.floatLit(c.Float)
	case bytecode.ConstBool:
		kind, value = "GlobalBool", "Int: 0"
		if c.Bool {
			value = "Int: 1"
		}
	}
	fields := []string{"Kind: aotrt." + kind}
	if of == nil {
		fields = append(fields, "Path: "+strconv.Quote(fg.gf.mod.Path))
	}
	fg.gf.need(fg.g.global(of, append(fields, "Name: "+strconv.Quote(name), value)...))
	return fg.loadConst(A, *c)
}
