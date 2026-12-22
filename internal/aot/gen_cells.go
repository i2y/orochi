package aot

import (
	"fmt"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file writes the operations on the variables that are in cells
// (infer_cells.go). The cells of the variables that the code reads or writes
// are in Go variables, which the start of the function sets: the register of a
// variable holds the same cell as long as the code runs.

// nfree is the number of the free variables of the code: those of the
// functions around it, whose cells its function object has. They are the last
// ones of its locals.
func (gf *genFunc) nfree() int {
	n := 0
	for _, k := range gf.fn.Code.LocalsPlusKinds {
		if k&coFastFree != 0 {
			n++
		}
	}
	return n
}

// takesFunc reports whether the frameless function has a parameter fn, the
// function object: when it reads its cells, and when many function objects can
// have its code, so that nothing else says which one runs.
func (gf *genFunc) takesFunc() bool {
	if strings.Contains(gf.fn.QualName, "<") {
		return true
	}
	for pc := range gf.fn.Instrs {
		if ti := &gf.fn.Instrs[pc]; ti.Reachable && ti.Result.Kind != KindSelf {
			switch gf.fn.Code.Instrs[pc].Op {
			case bytecode.OpLoadDeref, bytecode.OpStoreDeref, bytecode.OpDeleteDeref:
				return true
			}
		}
	}
	return false
}

// cell returns the Go variable of the cell in register r, a local.
func (fg *funcGen) cell(r int) string {
	name := fmt.Sprintf("c%d", r)
	if _, ok := fg.vars[name]; !ok {
		if fg.framed() {
			fmt.Fprintf(&fg.head, "%s = aotrt.CellAt(f, %d)\n", name, r)
		} else {
			fmt.Fprintf(&fg.head, "%s = aotrt.FreeCell(fn, %d)\n", name, r-fg.nloc+fg.gf.nfree())
		}
	}
	return fg.use(name, "*aotrt.Cell")
}

func emitLoadDeref(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if info.NoNext {
		fg.stopNow(StopCell, pc)
		return nil
	}
	t := info.Writes[0].Type
	x := "aotrt.CellGet(" + fg.cell(int(in.B)) + ")"
	if t.Kind.IsAny() {
		v := fg.temp("aotrt.Value")
		fg.line("%s = %s", v, x)
		fg.stopIf(StopCell, v+".IsNULL()", pc)
		x = v
	} else {
		x = fg.unbox(StopCell, pc, t, x)
	}
	fg.assign(int(in.A), t.Kind, x)
	return nil
}

func emitStoreDeref(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.line("aotrt.CellSet(%s, %s)", fg.cell(int(in.B)), fg.box(pc, int(in.A)))
	return nil
}

func emitDeleteDeref(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	c := fg.cell(int(in.A))
	fg.stopIf(StopCell, "aotrt.CellGet("+c+").IsNULL()", pc)
	fg.line("aotrt.CellSet(%s, aotrt.Value{})", c)
	return nil
}

// withFunc returns args, those of a call of the function callee, with its
// function object before them where it takes one.
func (fg *funcGen) withFunc(callee calledFunc, args []string) []string {
	if !callee.gf.fast || !callee.gf.takesFunc() {
		return args
	}
	fn := "fn"
	if callee.name != nil {
		fn = "aotrt.AsFunction(" + callee.name.value() + ")"
	} else if callee.fn != "fn" {
		fn = "aotrt.MethodFunc(ts, &" + callee.gf.funcVar() + ")"
	}
	return append([]string{fn}, args...)
}

// makeCells returns the code that makes the cells of the frame f, for a code
// object that has any.
func (fg *funcGen) makeCells() string {
	if !slices.ContainsFunc(fg.co.LocalsPlusKinds, func(k byte) bool { return k&(coFastCell|coFastFree) != 0 }) {
		return ""
	}
	return "aotrt.MakeCells(f)\n"
}
