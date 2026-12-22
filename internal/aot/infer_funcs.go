package aot

import (
	"reflect"
	"slices"
	"strconv"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
)

// This file is about the functions that code makes while it runs, those of the
// defs and lambdas in functions, and the calls of them. Each run of the def
// makes a function object of the same code. A value that is expected to be one
// of them has the kind KindDef and the name of the def (candidate.key). Any
// variable, item or result can have it, and a call tests whether the callable
// has the def's code.

// funcRules are the rules of the functions that code makes, and of the cells
// that it gives them.
var funcRules = []rule{
	{ops(bytecode.OpMove), inferMoveCell, emitMoveCell},
	{ops(bytecode.OpBuildTuple), inferCellTuple, emitCellTuple},
	{ops(bytecode.OpMakeFunction), inferMakeFunction, emitMakeFunction},
	{ops(bytecode.OpCall), inferCallDef, emitCallFunc},
	{ops(bytecode.OpCallKw), inferCallKwDef, emitCallFunc},
}

// setKeys gives the candidates of the unit that are defs or lambdas their
// names in the types: the qualname, with the line where several have it. Those
// that share both have none.
func (unit *pickUnit) setKeys() {
	count := map[string]int{}
	name := func(c *candidate) string { return functionKey(unit.file, c.def.qualname) }
	withLine := func(c *candidate) string { return name(c) + "@" + strconv.Itoa(c.def.firstLine()) }
	for _, c := range unit.cands {
		if c.def.node != nil {
			count[name(c)]++
			count[withLine(c)]++
		}
	}
	unit.byKey = map[string]*candidate{}
	for _, c := range unit.cands {
		switch {
		case c.def.node == nil:
		case count[name(c)] == 1:
			c.key = name(c)
		case count[withLine(c)] == 1:
			c.key = withLine(c)
		}
		if c.key != "" {
			unit.byKey[c.key] = c
		}
	}
}

// lambdas returns the lambda expressions of m by their lines.
func lambdas(m *ast.Module) map[int][]*ast.Lambda {
	out := map[int][]*ast.Lambda{}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Pointer:
			if v.IsNil() {
				return
			}
			if l, ok := v.Interface().(*ast.Lambda); ok && v.Kind() == reflect.Pointer {
				out[l.Lineno] = append(out[l.Lineno], l)
			}
			if v.Elem().Kind() == reflect.Struct || v.Kind() == reflect.Interface {
				walk(v.Elem())
			}
		case reflect.Struct:
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i))
				}
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i))
			}
		}
	}
	walk(reflect.ValueOf(m))
	return out
}

// lambdaOf returns the lambda expression whose code object is co, or nil when
// the line has several that could be.
func (mi *moduleInfo) lambdaOf(co *bytecode.Code) *ast.Lambda {
	if co.Name != "<lambda>" {
		return nil
	}
	var found *ast.Lambda
	for _, l := range mi.lambdas[co.FirstLineNo] {
		sig := signature(l.Args)
		if len(sig) != len(codeSignature(co)) || !slices.EqualFunc(sig, co.LocalsPlusNames[:len(sig)], func(p param, name string) bool { return p.name == name }) {
			continue
		}
		if found != nil {
			return nil
		}
		found = l
	}
	return found
}

// checkMakeFunction is checkOp of the MakeFunction at pc: those of defs,
// lambdas and the functions that compute annotations are compiled.
func (a *analysis) checkMakeFunction(pc int) *rejection {
	c := a.co.Consts[a.co.Instrs[pc].B]
	if c.Kind != bytecode.ConstCode || c.Code == nil {
		return a.reject(pc, ReasonUnsupportedOp, "a MakeFunction of no code object")
	}
	switch co := c.Code; {
	case co.Flags&coOptimized == 0:
		return a.reject(pc, ReasonClass, "the class statement %s (the MakeFunction of its body)", co.Name)
	case co.Name == "<genexpr>":
		return a.reject(pc, ReasonComp, "a generator expression (MakeFunction)")
	case co.Name != "<lambda>" && co.Name[0] == '<':
		return a.reject(pc, ReasonNested, "a def or class with type parameters (MakeFunction)")
	}
	return nil
}

// The attributes of a function that a MakeFunction sets (its Flags), from
// registers that follow each other.
const (
	makeDefaults    = 0x01
	makeKwDefaults  = 0x02
	makeAnnotations = 0x04
	makeClosure     = 0x08
	makeAnnotate    = 0x10
)

func inferMakeFunction(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	r := in.C
	for _, x := range []struct {
		flag uint8
		kind Kind
	}{{makeDefaults, KindTuple}, {makeKwDefaults, KindDict}, {makeAnnotations, KindObject}, {makeClosure, KindTuple}, {makeAnnotate, KindObject}} {
		if in.Flags&x.flag == 0 {
			continue
		}
		t, ok := st.data(r)
		if !ok {
			return opInfo{}, false
		}
		if x.kind != KindObject && t.Kind != x.kind {
			return st.refuse(ReasonOperandTypes, "makes a function with %s for a %s", t, x.kind)
		}
		if x.flag == makeDefaults {
			st.a.givesDefaults(st.a.mod.byCode[st.a.co.Consts[in.B].Code], t.Items)
		}
		r++
	}
	return opInfo{Writes: []regType{{in.A, st.a.madeType(in)}}, Stops: []StopKind{StopFunction}}, true
}

// givesDefaults says that code makes the function of c with defaults of the
// types items, which the last positional parameters have in calls without them.
func (a *analysis) givesDefaults(c *candidate, items []Type) {
	p := a.mod.picker
	if c == nil || p == nil || !p.running || !a.solved || a.quiet {
		return
	}
	n := c.code.ArgCount
	if len(items) > n || n > len(c.params) {
		return
	}
	args := make([]Type, len(c.params))
	for i, t := range items {
		args[n-len(items)+i] = dataType(t).seen().bare()
	}
	if p.learnTypes(c, args) {
		p.push(c)
		p.changed(c)
	}
}

// madeType returns the type of the function that the MakeFunction in makes.
func (a *analysis) madeType(in bytecode.Instr) Type {
	if c := a.mod.byCode[a.co.Consts[in.B].Code]; c != nil && c.key != "" {
		return Type{Kind: KindDef, Name: c.key}
	}
	return TypeObject
}

// inferMoveCell is the rule of the copy of a cell, for the closure of a
// function that the code makes.
func inferMoveCell(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.in[in.B].typ.Kind != KindCell || st.isLocal(in.A) {
		return opInfo{}, false
	}
	return opInfo{Writes: []regType{{in.A, Type{Kind: KindCell}}}}, true
}

// inferCellTuple is the rule of the tuple of the cells of a closure.
func inferCellTuple(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	for i := range in.C {
		if st.in[in.B+i].typ.Kind != KindCell {
			return opInfo{}, false
		}
	}
	if in.C == 0 {
		return opInfo{}, false
	}
	return opInfo{Writes: []regType{{in.A, TupleOf(TypeObject)}}}, true
}

// calledDef returns the def whose function the call in calls, when the
// callable is expected to be one.
func (st *state) calledDef(in bytecode.Instr) (*funcRef, bool) {
	t, ok := st.in[in.B].single()
	if !ok || t.Kind != KindDef {
		return nil, false
	}
	unit := st.a.mod.unit
	c := unit.byKey[t.Name]
	if c == nil {
		st.refuse(ReasonCalleeRejected, "calls %s, a function of another module, by its value", t.Name)
		return nil, false
	}
	if c.code.Flags&(coGenerator|coIterableCoroutine|coCoroutine|coAsyncGenerator) != 0 {
		st.refuse(ReasonGenerator, "calls %s, which returns a generator or a coroutine", t.Name)
		return nil, false
	}
	return &funcRef{key: t.Name, unit: unit, def: c.def, cand: c}, true
}

// inferCallDef is the rule of the call of a function that code has made.
func inferCallDef(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	return st.callDef(in, nil)
}

// inferCallKwDef is inferCallDef for a call with keyword arguments.
func inferCallKwDef(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	kwnames, ok := st.kwNames(pc, in)
	if !ok {
		return opInfo{}, false
	}
	return st.callDef(in, kwnames)
}

func (st *state) callDef(in bytecode.Instr, kwnames []string) (opInfo, bool) {
	ref, ok := st.calledDef(in)
	if !ok {
		return opInfo{}, false
	}
	_, args, ok := st.call(in)
	if !ok {
		return opInfo{}, false
	}
	return st.callFunc(in, ref.key, ref, args, kwnames)
}
