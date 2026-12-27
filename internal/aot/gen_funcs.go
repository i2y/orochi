package aot

import (
	"fmt"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file writes the code that makes functions (infer_funcs.go).

// callsDef reports whether the instruction pc calls the value of a variable
// that is expected to be a function of the program.
func (f *Function) callsDef(pc int) bool {
	ti, in := f.Instrs[pc], &f.Code.Instrs[pc]
	return ti.Reachable && ti.Call != nil && ti.Call.Kind == CallFunc && ti.In[in.B].Type.Kind == KindDef
}

// setTakesFunc finds the frameless functions that have their function object
// as a parameter (genFunc.takesFunc): those that read their cells or need
// their globals, to make functions or to call one by its value, those that are
// called by their values, and those in functions, of which each run of the
// function makes one, so that nothing else says which one runs. all has the
// loops too, which call functions as well.
func (g *generator) setTakesFunc(all []*genFunc) {
	for _, gf := range all {
		if strings.Contains(gf.fn.QualName, "<") {
			gf.takesFunc = true
		}
		for pc := range gf.fn.Instrs {
			ti := gf.fn.Instrs[pc]
			if !ti.Reachable {
				continue
			}
			switch gf.fn.Code.Instrs[pc].Op {
			case bytecode.OpMakeFunction, bytecode.OpStoreDeref, bytecode.OpDeleteDeref:
				gf.takesFunc = true // for a generator expression in place too (genexp)
			case bytecode.OpLoadDeref:
				if ti.Result.Kind != KindSelf { // of super()
					gf.takesFunc = true
				}
			}
			if gf.fn.callsDef(pc) {
				gf.takesFunc = true
				if callee := g.byFunc[ti.Call.Func]; callee != nil {
					callee.takesFunc = true
				}
			}
		}
	}
}

// cellObject returns the Go of the Value of the cell that register r holds
// before the instruction pc.
func (fg *funcGen) cellObject(pc, r int) string {
	if r < fg.nloc {
		return "aotrt.CellObject(" + fg.cell(r) + ")"
	}
	return fg.data(pc, r)
}

func emitMoveCell(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.assign(int(in.A), KindCell, fg.cellObject(pc, int(in.B)))
	return nil
}

func emitCellTuple(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	items := make([]string, in.C)
	for i := range items {
		items[i] = fg.cellObject(pc, int(in.B)+i)
	}
	fg.assign(int(in.A), KindTuple, "aotrt.BuildTuple("+strings.Join(items, ", ")+")")
	return nil
}

// emitMakeFunction writes the making of a function, which runs no Python code
// and raises nothing, unless the globals are a strange dict: then the code
// stops, before the function exists.
func emitMakeFunction(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	made := fg.use("made", "*aotrt.Function")
	fg.line("%s = aotrt.NewFunction(ts, %s, %s)", made, fg.runs(), fg.constant(int(in.B)))
	fg.stopIf(StopFunction, made+" == nil", pc)
	r := int(in.C)
	for _, x := range []struct {
		flag uint8
		set  string
	}{{makeDefaults, "SetDefaults"}, {makeKwDefaults, "SetKwDefaults"}, {makeAnnotations, "SetAnnotations"}, {makeClosure, "SetClosure"}, {makeAnnotate, "SetAnnotate"}} {
		if in.Flags&x.flag != 0 {
			fg.line("aotrt.%s(%s, %s)", x.set, made, fg.box(pc, r))
			r++
		}
	}
	fg.assign(int(in.A), info.Writes[0].Type.Kind, "aotrt.FunctionValue("+made+")")
	return nil
}

// runs returns the Go of the function object that runs: fn, which a loop takes
// from the frame.
func (fg *funcGen) runs() string {
	if _, ok := fg.vars["fn"]; fg.loop != nil && !ok {
		fg.head.WriteString("fn = aotrt.FrameFunction(f)\n")
		return fg.use("fn", "*aotrt.Function")
	}
	return "fn"
}

// calledValue writes the test that the callable of the call at pc, in register
// B, is a function of the def of callee, and returns callee with the Go of its
// function object, and the condition that it is not. Frameless code of the
// callee reads names of the module: they are checked in the globals of the
// code that runs, which the function has to have too.
func (fg *funcGen) calledValue(pc, B int, callee calledFunc) (calledFunc, string) {
	callee.fn, callee.value = fg.scratch("callee"), true
	if callee.gf.fast {
		fg.line("%s = aotrt.CalleeWith(%s, &%s, %s)", callee.fn, fg.data(pc, B), callee.gf.funcVar(), fg.runs())
	} else {
		fg.line("%s = aotrt.Callee(%s, &%s)", callee.fn, fg.data(pc, B), callee.gf.funcVar())
	}
	return callee, fmt.Sprintf("%s == nil", callee.fn)
}
