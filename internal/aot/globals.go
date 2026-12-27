package aot

import (
	"fmt"
	"strconv"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file compiles the reads and the writes of the global variables of the
// program's modules: names that are neither functions, classes nor modules.
//
// The type of a variable is the join of what the code of the module stores in
// it (variable.typ). Any code can store something else, through another
// module, globals() or exec, so each read tests the value, and the code stops
// where it is of another type. Of the variables that get a number once frameless
// code has the number itself (consts.go).

// globalRules are the rules of the variables. They come after those of the
// functions, the modules and the builtins.
var globalRules = []rule{
	{ops(bytecode.OpLoadGlobal, bytecode.OpLoadName), inferLoadVariable, emitLoadVariable},
	{ops(bytecode.OpStoreGlobal), inferStoreGlobal, emitStoreGlobal},
	{ops(bytecode.OpLoadAttr), inferLoadModuleVariable, emitLoadModuleVariable},
}

// mathConstants are the floats of the module math.
var mathConstants = map[string]bool{"pi": true, "e": true, "tau": true, "inf": true, "nan": true}

// globalVariable returns the variable name of the module and its type, no
// variable for a constant of math, and false when the name is none: a function, a class, a module, a builtin or a
// name of a module outside the program. The analysis a reads it.
func (mi *moduleInfo) globalVariable(a *analysis, name string, depth int) (*variable, Type, bool) {
	if len(mi.topDefs[name]) > 0 && !mi.decorated(name) || mi.scope != nil && mi.scope.classes[name] != nil || depth > maxReexports {
		return nil, Type{}, false
	}
	if bindings := mi.imports[name]; len(bindings) > 0 {
		b := bindings[0]
		if len(bindings) != 1 || len(mi.writes[name]) != 1 || mi.otherWrites[name] || b.kind != bindAttr {
			return nil, Type{}, false
		}
		var base *programFile
		if mi.prog != nil {
			base = mi.prog.byName[b.module]
		}
		switch {
		case base == nil && b.module == "math" && mathConstants[b.attr]:
			return nil, TypeFloat, true
		case base == nil || base.unit == nil:
			return nil, Type{}, false
		case mi.prog.byName[b.module+"."+b.attr] != nil:
			return nil, Type{}, false
		}
		return base.unit.mi.globalVariable(a, b.attr, depth+1)
	}
	v := mi.variable(name)
	if v == nil {
		return nil, Type{}, false
	}
	a.uses(v)
	return v, v.typ, true
}

// decorated reports whether the name is that of a def with decorators, and no
// other: it is a variable, which has what the decorators return.
func (mi *moduleInfo) decorated(name string) bool {
	defs := mi.topDefs[name]
	return len(defs) == 1 && len(defs[0].decorators()) > 0 && (defs[0].cand == nil || defs[0].cand.storePC < 0)
}

// loadVariable is the form of an instruction that loads the variable v of the
// type t into register A.
func (st *state) loadVariable(in bytecode.Instr, v *variable, t Type) opInfo {
	if t.Kind == KindNever {
		// Before the analysis has seen what the variable is given, nothing
		// goes on after the load.
		return opInfo{Writes: []regType{{in.A, t}}, NoNext: true, Stops: []StopKind{StopGlobal}}
	}
	if t.Kind == KindNone || !t.Kind.IsAny() && layouts[t.Kind].as == "" {
		// A variable that only gets None in the code that is analyzed gets its
		// value elsewhere.
		t = TypeObject
	}
	info := opInfo{Stops: []StopKind{StopGlobal}}
	if !t.Kind.IsAny() {
		info.Stops = append(info.Stops, StopGlobalType)
	}
	if v != nil {
		t, info.Learns = st.a.items.shared(st.pc, v, t)
	}
	info.Writes = []regType{{in.A, t}}
	if v != nil && v.constant != nil {
		info.Data = v.constant
	}
	return info
}

func inferLoadVariable(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	name := st.name(in.B)
	if in.Op == bytecode.OpLoadName && (st.a.co != st.a.mod.code || len(st.a.mod.imports[name]) == 0) {
		// fallback knows the module's own variables.
		return opInfo{}, false
	}
	v, t, ok := st.a.mod.globalVariable(st.a, name, 0)
	if !ok || builtinNames[name] && (t.Kind.IsAny() || t.Kind == KindNone) {
		return opInfo{}, false
	}
	info := st.loadVariable(in, v, t)
	info.Global = &Global{Name: name, Kind: GlobalVar}
	return info, true
}

func emitLoadVariable(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if c := fg.knownVariable(pc); c != nil {
		return fg.loadKnown(int(in.A), nil, fg.co.Names[in.B], c)
	}
	if !fg.framed() {
		fg.line("%s = %s", fg.scratch("v"), fg.variable(nil, fg.co.Names[in.B]).value())
		return fg.assignVariable(pc, int(in.A), info)
	}
	fg.line("%s, %s = aotrt.LoadGlobal(ts, f, %d, %d)", fg.scratch("v"), fg.scratch("ok"), pc, in.B)
	fg.stopIf(StopGlobal, "!ok", pc)
	return fg.assignVariable(pc, int(in.A), info)
}

// variable returns the variable name of the module that of says, or of the
// code's own with nil, for frameless code, which reads and writes it through
// the closure. A module that has not the variable yet does not pass the
// closure's check.
func (fg *funcGen) variable(of *globalVar, name string) *globalVar {
	fields := []string{"Kind: aotrt.GlobalVar"}
	if of == nil {
		fields = append(fields, "Path: "+strconv.Quote(fg.gf.mod.Path))
	}
	return fg.gf.need(fg.g.global(of, append(fields, "Name: "+strconv.Quote(name))...))
}

// assignVariable writes the variable's value, which is in v, to register A.
func (fg *funcGen) assignVariable(pc, A int, info opInfo) error {
	t := info.Writes[0].Type
	if t.Kind == KindNever {
		return fmt.Errorf("a variable without a type")
	}
	fg.assign(A, t.Kind, fg.unbox(StopGlobalType, pc, t, "v"))
	return nil
}

// inferStoreGlobal is the rule of the assignment of a global in a function.
func inferStoreGlobal(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t, ok := st.data(in.A)
	if !ok {
		return opInfo{}, false
	}
	if layouts[t.Kind].box == "" && t.Kind != KindNone {
		return st.refuse(ReasonGlobalWrite, "writes %s to the global %s", t, st.name(in.B))
	}
	return opInfo{Stops: []StopKind{StopGlobal}, NewNames: true}, true
}

func emitStoreGlobal(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if !fg.framed() {
		// The closure's check found the variable, and nothing deletes it while
		// the code runs: the store changes the value of a key of the dict.
		fg.line("aotrt.SetGlobalValue(ts, &%s, %s)", fg.variable(nil, fg.co.Names[in.B]).name(), fg.box(pc, int(in.A)))
		return nil
	}
	fg.stopIf(StopGlobal, fmt.Sprintf("!aotrt.SetGlobal(ts, f, %d, %d, %s)", pc, in.B, fg.box(pc, int(in.A))), pc)
	fg.body.WriteString(fg.ranPython())
	return nil
}

// inferLoadModuleVariable is the rule of m.x for a variable x of a module of
// the program, and for the constants of math.
func inferLoadModuleVariable(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	owner, ok := st.in[in.B].single()
	if !ok {
		return opInfo{}, false
	}
	attr := st.name(in.C)
	switch owner.Kind {
	case KindMathModule:
		if !mathConstants[attr] {
			return st.refuse(ReasonMathAttr, "math.%s, which is not called", attr)
		}
		info := st.loadVariable(in, nil, TypeFloat)
		if c := constantOfMath(attr); c != nil {
			info.Data = c
		}
		return info, true
	case KindModule:
		mref := st.a.mod.moduleRefs[owner.Name]
		if mref == nil || mref.file == nil || mref.file.unit == nil || st.a.mod.prog.byName[mref.key+"."+attr] != nil {
			return opInfo{}, false
		}
		v, t, ok := mref.file.unit.mi.globalVariable(st.a, attr, 0)
		if !ok {
			return opInfo{}, false
		}
		return st.loadVariable(in, v, t), true
	}
	return opInfo{}, false
}

func emitLoadModuleVariable(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	B := int(in.B)
	if !fg.framed() {
		owner, ok := fg.gf.statics[pc][in.B]
		if !ok {
			return fmt.Errorf("no name says which module r%d holds", B)
		}
		of, err := fg.g.staticVar(fg.gf, owner)
		if err != nil {
			return err
		}
		if c := fg.knownVariable(pc); c != nil {
			return fg.loadKnown(int(in.A), fg.gf.need(of), fg.co.Names[in.C], c)
		}
		fg.line("%s = %s", fg.scratch("v"), fg.variable(fg.gf.need(of), fg.co.Names[in.C]).value())
		return fg.assignVariable(pc, int(in.A), info)
	}
	fg.line("%s, %s = aotrt.LoadModuleAttr(ts, f, %d, %d, %s)", fg.scratch("v"), fg.scratch("ok"), pc, in.C, fg.data(pc, B))
	fg.stopIf(StopGlobal, "!ok", pc)
	return fg.assignVariable(pc, int(in.A), info)
}
