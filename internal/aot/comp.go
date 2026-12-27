package aot

import (
	"bytes"
	"fmt"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has what the inlined comprehensions need beside the rules of
// containers. The compiler saves the locals that a comprehension binds in
// temporaries and clears them (Move, LoadNull), and moves the saved values
// back after it, and in a handler where it raises. So a local and a temporary
// can be NULL.

// moveNull accepts the moves of what may be NULL: a local that a comprehension
// saves, and the saved one.
func (st *state) moveNull(in bytecode.Instr) (opInfo, bool) {
	v := st.in[in.B]
	if !v.unbound || st.isLocal(in.A) == st.isLocal(in.B) {
		return opInfo{}, false
	}
	if v.typ.Kind != KindNever {
		v.unbound = false
		if t, ok := v.single(); !ok || !t.Kind.IsData() {
			return opInfo{}, false
		}
	}
	return opInfo{Writes: []regType{{in.A, v.typ}}, MayNull: []int32{in.A}}, true
}

func emitMove(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B := int(in.A), int(in.B)
	switch fg.slot(pc, B).Binding {
	case Set:
		fg.move(pc, A, B)
	case MaybeSet:
		fg.move(pc, A, B)
		fg.line("%s = %s", fg.declare(fg.flagName(A), "bool"), fg.use(fg.flagName(B), "bool"))
	default:
		return emitLoadNull(fg, pc, in, info)
	}
	return nil
}

func emitLoadNull(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if A := int(in.A); A < fg.nloc && fg.flags[A] {
		fg.line("%s = false", fg.declare(fg.flagName(A), "bool"))
	}
	return nil
}

// setTemp writes the code that writes the temporary r, as it is before the
// instruction pc, to the frame.
func (fg *funcGen) setTemp(w *bytes.Buffer, pc, r int) {
	if !fg.framed() && fg.fn.folded.savedCell(pc, r) {
		fmt.Fprintf(w, "rec.Value(%d, aotrt.CellObject(%s))\n", r, fg.makeCell(pc, r))
		return
	}
	null := ""
	if fg.framed() { // a record has NULL where nothing is written
		null = fmt.Sprintf("aotrt.SetNull(f, %d)\n", r)
	}
	switch s := fg.slot(pc, r); s.Binding {
	case Set:
		fg.setReg(w, pc, r, s.Type)
	case MaybeSet:
		fmt.Fprintf(w, "if %s {\n", fg.use(fg.flagName(r), "bool"))
		fg.setReg(w, pc, r, s.Type)
		fmt.Fprintf(w, "} else {\n%s}\n", null)
	default:
		w.WriteString(null)
	}
}
