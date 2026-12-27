package aot

import (
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file writes the operations on the variables that are in cells
// (infer_cells.go). The cells of the variables that the code reads or writes
// are in Go variables, which the start of the function sets, and a
// comprehension that has another cell for one of them (emitSwapCell).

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

// cell returns the Go variable of the cell in register r, a local.
func (fg *funcGen) cell(r int) string {
	name := fmt.Sprintf("c%d", r)
	if _, ok := fg.vars[name]; !ok {
		if !fg.gf.fast {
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

// emitSwapCell writes a new cell of a comprehension's variable in place of the
// function's own, and that one back (swapsCell).
func emitSwapCell(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	r := int(in.A)
	x := "aotrt.NewCell(aotrt.Value{})"
	switch in.Op {
	case bytecode.OpLoadNull:
		return nil // the next instruction makes the cell
	case bytecode.OpMove:
		x = "aotrt.CellOf(" + fg.data(pc, int(in.B)) + ")"
	}
	c := fg.cell(r)
	fg.line("%s = %s", c, x)
	if fg.framed() {
		fg.line("aotrt.PutCell(f, %d, %s)", r, c)
	}
	return nil
}

// withFunc returns args, those of a call of the function callee, with its
// function object before them where it takes one.
func (fg *funcGen) withFunc(callee calledFunc, args []string) []string {
	if !callee.gf.fast || !callee.gf.takesFunc {
		return args
	}
	fn := callee.fn
	if callee.name != nil {
		fn = "aotrt.AsFunction(" + callee.name.value() + ")"
	} else if !callee.value && callee.fn != "fn" {
		fn = "aotrt.MethodFunc(ts, &" + callee.gf.funcVar() + ")"
	}
	return append([]string{fn}, args...)
}

// makeCells writes the making of the cells of the code, before its first
// instruction. Those of the parameters get the arguments. Frameless code has
// cells of its own, which a function that it makes can keep, and which the
// frame gets where the interpreter goes on (Rec.Cell).
func (fg *funcGen) makeCells() {
	kinds := fg.co.LocalsPlusKinds
	if !slices.ContainsFunc(kinds, func(k byte) bool { return k&(coFastCell|coFastFree) != 0 }) {
		return
	}
	for r, k := range kinds {
		if k&coFastCell == 0 {
			continue
		}
		v := "aotrt.Value{}"
		if r < len(fg.fn.Params) {
			if fg.framed() {
				fg.setReg(&fg.head, 0, r, fg.fn.Params[r])
			}
			v = fmt.Sprintf(layouts[fg.fn.Params[r].Kind].box, fg.localName(r))
		}
		if !fg.framed() {
			fmt.Fprintf(&fg.head, "%s = aotrt.NewCell(%s)\n", fg.use(fmt.Sprintf("c%d", r), "*aotrt.Cell"), v)
		}
	}
	if fg.framed() {
		fg.head.WriteString("aotrt.MakeCells(f)\n")
	}
}
