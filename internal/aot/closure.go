package aot

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// This file writes the closures of the generated code: the names that code
// depends on (aotrt/closure.go). Each name is a package variable, aotG_<n>, and
// each function that is entered from the interpreter has a list of names,
// aotK_<id>: its own, and those of the frameless functions that it calls.
//
// The entry of a frameless function checks the closure, and nothing changes
// while such code runs. Code with a frame checks it where it reads a name
// (checkNames), if Python code can have run since the last check: closureHolds
// or else the variable checked says that none has. An object that a register
// got by a name needs no variable and no test after that, up to the next
// instruction that runs Python code (genFunc.statics): it is what the name
// holds. Behind such an instruction the register has a variable, which its use
// compares with what the name holds then. Two places where Python code runs
// are not on the way of the compiled code: pending work, and a frameless
// function that stopped. There the closure is checked again, and the registers
// are compared with their names (namesHold).

// closureHolds stands for a register in the statics of code with a frame: it is
// there where the code has checked its closure on every path, and no Python code
// has run since.
const closureHolds int32 = -1

// closureChecked reports whether the closure holds before the instruction pc,
// whatever the path to it.
func (fg *funcGen) closureChecked(pc int) bool {
	_, ok := fg.gf.statics[pc][closureHolds]
	return ok
}

// staticsOf returns the registers of the code of gf whose objects the closure has
// (genFunc.statics). Where a register has not one name, its use says so.
func (g *generator) staticsOf(gf *genFunc) []map[int32]static {
	in, _ := gf.fn.statics(func(pc int, out map[int32]static) {
		switch ti := gf.fn.Instrs[pc]; {
		case gf.fast:
		case g.runsPython(ti):
			clear(out)
		case g.asksNames(ti):
			out[closureHolds] = static{}
		}
	})
	return in
}

// keepNames finds the registers of code with a frame that need a variable for
// an object that they got by a name: those that hold it while Python code runs,
// or have it by several names, and the local variables.
func (fg *funcGen) keepNames() {
	fg.kept = make([]bool, fg.nreg)
	if !fg.framed() {
		return
	}
	for r := range fg.kept {
		fg.kept[r] = r < fg.nloc || fg.loop != nil
	}
	for pc := range fg.fn.Instrs {
		ti := fg.fn.Instrs[pc]
		if !ti.Reachable || fg.inPlace(pc) { // the way back does not need its registers
			continue
		}
		keep := func(r int32, held bool) {
			if !held && fg.kind(pc, int(r)).isStatic() {
				fg.kept[r] = true
			}
		}
		for _, r := range ti.Live {
			_, held := fg.gf.statics[pc][r]
			keep(r, held)
		}
		if fg.g.runsPython(ti) {
			for _, r := range slices.Concat(ti.LiveAfter, ti.LiveRaised) {
				keep(r, false)
			}
		}
	}
}

// loadName writes the load of a name into register A by the instruction pc:
// the closure gets the name, and code with a frame checks it (stop).
func (fg *funcGen) loadName(pc, A int, stop StopKind) error {
	x, ok := fg.fn.staticsAfter(pc, fg.gf.statics[pc])[int32(A)]
	if !ok {
		return fmt.Errorf("a name with no resolution")
	}
	v, err := fg.g.staticVar(fg.gf, x)
	if err != nil {
		return err
	}
	fg.gf.need(v)
	if fg.framed() {
		fg.checkNames(pc, stop)
		if fg.kept[A] {
			fg.assign(A, fg.fn.Instrs[pc].Result.Kind, v.value())
		}
	}
	return nil
}

// checkNames has code with a frame check its closure before the instruction
// pc, unless it has done so and no Python code has run since.
func (fg *funcGen) checkNames(pc int, stop StopKind) {
	fg.asked = true
	if fg.closureChecked(pc) {
		return
	}
	fg.line("if !%s {", fg.scratch("checked"))
	fg.checkRoom(pc, stop, fg.namesChanged())
}

// checkRoom writes the end of a block that makes the check of the closure
// (checkNames, ready), changed is the Go condition that it does not hold. It
// checks too that the frameless functions that the code calls have room, which
// the frame has for all of them: neither recursion goes on in the frame itself.
func (fg *funcGen) checkRoom(pc int, stop StopKind, changed string) {
	room, noRoom := fg.roomTest()
	fg.body.WriteString(room)
	fg.stopIf(stop, anyOf(noRoom, fg.namesAfter(changed)), pc)
	fg.line("checked = true\n}")
}

// namesChanged is the Go condition that the closure of code with a frame does
// not hold.
func (fg *funcGen) namesChanged() string {
	return fmt.Sprintf("!aotrt.CheckFrame(ts, f, &%s)", fg.gf.closure())
}

// roomTest returns the statement that asks for the room of the calls of
// frameless functions and the Go condition that they have none, both "" when
// the code makes no such calls.
func (fg *funcGen) roomTest() (room, none string) {
	if fg.compares {
		none = "!aotrt.StrRoom(ts)"
	}
	if !fg.callsFast {
		return "", none
	}
	return fg.scratch("room") + " = aotrt.Room(ts)\n", anyOf("room <= 0", none)
}

// held returns the Go of the object that register r holds before the
// instruction pc by a name, of whose value nothing has changed since: "" where
// it does not, and the register has a variable.
func (fg *funcGen) held(pc, r int) string {
	x, ok := fg.gf.statics[pc][int32(r)]
	if !ok || x.konst > 0 && fg.framed() {
		return ""
	}
	v, err := fg.g.staticVar(fg.gf, x)
	if err != nil {
		panic(fmt.Sprintf("aot: r%d at %d: %v", r, pc, err))
	}
	return fg.gf.need(v).value()
}

// object returns the Go of the object that register r, of the kind k of a name,
// holds before the instruction pc.
func (fg *funcGen) object(pc, r int, k Kind) string {
	if v := fg.held(pc, r); v != "" {
		return v
	}
	return fg.regVar(r, k)
}

// writeHeld writes to w the code that writes the registers that live across the
// instruction pc and hold what a name holds to the frame, before Python code
// runs outside the way of the compiled code, which could change that.
func (fg *funcGen) writeHeld(w *bytes.Buffer, pc int) {
	ti := fg.fn.Instrs[pc]
	for _, regs := range [][]int32{ti.LiveAfter, ti.LiveRaised} {
		for _, r := range regs {
			if fg.held(pc, int(r)) != "" {
				fg.setReg(w, pc, int(r), fg.slot(pc, int(r)).Type)
			}
		}
	}
}

// setRegAfter writes the code that writes register r, which lives across the
// instruction pc, to the frame, after Python code has run in or after the
// instruction: an object that the register got by a name is in the variable, or
// in the frame (writeHeld).
func (fg *funcGen) setRegAfter(w *bytes.Buffer, pc, r int) {
	t := fg.slot(pc, r).Type
	switch {
	case !t.Kind.isStatic():
		fg.setTemp(w, pc, r)
	case fg.held(pc, r) == "" || fg.g.runsPython(fg.fn.Instrs[pc]):
		fmt.Fprintf(w, "%s, %d, %s)\n", layouts[t.Kind].set, r, fg.regVar(r, t.Kind))
	}
}

// namesHold returns the code for where Python code has run outside the way of
// the compiled code, which has written the registers regs to the frame: those
// that hold what a name held have to hold what it holds now, as their use does
// not test it. holds says that the code that follows takes the closure to be
// checked, as it is where there are such registers. Where it no longer holds,
// the code goes on in the interpreter (stop, a jump).
func (fg *funcGen) namesHold(pc int, regs []int32, holds bool, stop string) string {
	switch {
	case !fg.names:
		return ""
	case !holds:
		return "checked = false\n"
	}
	var other []string
	for _, r := range regs {
		if v := fg.held(pc, int(r)); v != "" {
			other = append(other, fmt.Sprintf("!aotrt.Is(aotrt.Local(f, %d), %s)", r, v))
		}
	}
	room, none := fg.roomTest()
	return fmt.Sprintf("%sif %s {\n%s\n}\n", room, anyOf(append([]string{none, fg.namesChanged()}, other...)...), stop)
}

// globalVar is a name that frameless code depends on.
type globalVar struct {
	index int
	of    *globalVar // the module or class whose attribute it is, the function whose default it is, or nil
}

func (v *globalVar) name() string { return "aotG_" + strconv.Itoa(v.index) }

// value returns the Go of what v holds, for code whose closure has v.
func (v *globalVar) value() string { return "aotrt.GlobalValue(ts, &" + v.name() + ")" }

// global returns the variable of the aotrt.Global that has the given fields,
// and Of when of is not nil.
func (g *generator) global(of *globalVar, fields ...string) *globalVar {
	if of != nil {
		fields = append(slices.Clone(fields), "Of: &"+of.name())
	}
	key := strings.Join(fields, ", ")
	v := g.globals[key]
	if v == nil {
		v = &globalVar{index: len(g.globals), of: of}
		g.globals[key] = v
		fmt.Fprintf(&g.names, "\t%s = aotrt.Global{%s}\n", v.name(), key)
	}
	return v
}

// staticVar returns the variable of the name that s says in the function gf.
func (g *generator) staticVar(gf *genFunc, s static) (*globalVar, error) {
	if s.konst > 0 {
		return g.constantVar(gf, s.konst-1), nil
	}
	x := s.global
	name, path := "Name: "+strconv.Quote(x.Name), "Path: "+strconv.Quote(gf.mod.Path)
	var of *globalVar
	if s.attr != "" {
		var err error
		if of, err = g.staticVar(gf, static{global: x}); err != nil {
			return nil, err
		}
		name, path = "Name: "+strconv.Quote(s.attr), ""
	}
	global := func(kind string, more ...string) (*globalVar, error) {
		fields := []string{"Kind: aotrt." + kind}
		if path != "" {
			fields = append(fields, path)
		}
		return g.global(of, append(append(fields, name), more...)...), nil
	}
	switch fn := s.fn(); {
	case s.attr != "" && x.Kind == GlobalMath:
		if mathFuncs[s.attr] == nil {
			return nil, fmt.Errorf("the attribute math.%s", s.attr)
		}
		return global("GlobalMath", "Math: "+mathConst(s.attr))
	case s.attr != "" || x.Kind == GlobalFunc:
		callee := g.byFunc[fn]
		if callee == nil {
			return nil, fmt.Errorf("%s is not a function of the program", strings.TrimSuffix(x.Name+"."+s.attr, "."))
		}
		return global("GlobalFunc", "Func: &"+callee.funcVar())
	case x.Kind == GlobalMathFunc:
		return global("GlobalMath", "Math: "+mathConst(x.Attrs[0]))
	case x.Kind == GlobalMath || x.Kind == GlobalModule:
		return global("GlobalModule")
	case x.Kind == GlobalClass:
		return global("GlobalClass")
	case x.Kind == GlobalBuiltin:
		return global("GlobalBuiltin", "Builtin: "+builtinConst(x.Attrs[0]))
	}
	return nil, fmt.Errorf("the global %s of kind %s", x.Name, x.Kind)
}

// builtinConst is the aotrt constant of the builtin name.
func builtinConst(name string) string {
	return "aotrt.Builtin" + strings.ToUpper(name[:1]) + name[1:]
}

// constantVar returns the variable of the constant i of the code of gf.
func (g *generator) constantVar(gf *genFunc, i int) *globalVar {
	return g.global(nil, "Kind: aotrt.GlobalConst", "Func: &"+gf.funcVar(), "Index: "+strconv.Itoa(i))
}

// need adds v to the names that the code of gf depends on.
func (gf *genFunc) need(v *globalVar) *globalVar {
	if !slices.Contains(gf.needs, v) {
		gf.needs = append(gf.needs, v)
	}
	return v
}

// closure returns the names of the closure of gf: those that its code depends
// on, and the ones of the frameless functions that it calls. A name stands
// after the module or class that has it, and the names of a file after a
// function of that file.
func (g *generator) closure(gf *genFunc) []*globalVar {
	var list []*globalVar
	seen := map[*globalVar]bool{}
	var add func(v *globalVar)
	add = func(v *globalVar) {
		if seen[v] {
			return
		}
		if v.of != nil {
			add(v.of)
		}
		seen[v] = true
		list = append(list, v)
	}
	visited := map[*genFunc]bool{}
	var visit func(gf *genFunc)
	visit = func(gf *genFunc) {
		if visited[gf] {
			return
		}
		visited[gf] = true
		for _, v := range gf.needs {
			add(v)
		}
		for _, callee := range gf.calls {
			visit(callee)
		}
	}
	visit(gf)
	return list
}

// asksObjects reports whether the code of gf, or of a frameless function that it
// calls by name, asks objects for functions. A check of a closure makes these
// ready (aotrt/attr.go).
func (g *generator) asksObjects(gf *genFunc) bool {
	seen := map[*genFunc]bool{}
	var asks func(gf *genFunc) bool
	asks = func(gf *genFunc) bool {
		if seen[gf] {
			return false
		}
		seen[gf] = true
		return gf.asks || slices.ContainsFunc(gf.calls, asks)
	}
	return asks(gf)
}

// addClosure declares and registers the closure of gf, and reports whether it
// needs one. That of code with a frame, which checks it, can have no names: the
// code calls frameless functions by their values, and they need none.
// All the functions are generated.
func (g *generator) addClosure(gf *genFunc) bool {
	list := g.closure(gf)
	if len(list) == 0 && gf.fast && !g.asksObjects(gf) {
		return false
	}
	gf.checked = true
	names := make([]string, len(list))
	for i, v := range list {
		names[i] = "&" + v.name()
	}
	fmt.Fprintf(&g.closures, "\t%s = aotrt.Closure{Path: %s, Globals: []*aotrt.Global{%s}}\n", gf.closure(), strconv.Quote(gf.mod.Path), strings.Join(names, ", "))
	fmt.Fprintf(&g.inits, "\taotrt.RegisterClosure(&%s)\n", gf.closure())
	return true
}

// writeClosures writes the variables of the names and of the closures.
func (g *generator) writeClosures(b *bytes.Buffer) {
	if g.closures.Len() == 0 {
		return
	}
	b.WriteString("// The names that frameless code depends on, and for each function that enters\n// such code the names that it needs.\nvar (\n")
	b.Write(g.names.Bytes())
	b.WriteString("\n")
	b.Write(g.closures.Bytes())
	b.WriteString(")\n\n")
}
