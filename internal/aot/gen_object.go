package aot

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the emitters of the calls of classes and of methods
// (infer_object.go).
//
// A method is found through the object, by a view of it (aotrt.Site), which
// says which of the functions that the analysis found the call calls. The
// closure of the code does not name these functions: a class can come from any
// module. aotrt/attr.go says how such a function is made ready for frameless
// code. The register that LoadMethod writes (KindBound) holds the function in
// code with a frame, which can run Python code before the call. Frameless code
// keeps the index of the function, or nothing when there is only one.

// callFuncs returns the functions of the program that m can be, in the order
// of the site's member.
func (g *generator) callFuncs(m *boundMethod) []*genFunc {
	var fns []*genFunc
	for _, ref := range m.refs {
		if gf := g.byFunc[ref.cand.fn]; gf != nil {
			fns = append(fns, gf)
		}
	}
	return fns
}

// funcList is the Go of the list of fns.
func funcList(fns []*genFunc) string {
	names := make([]string, len(fns))
	for i, gf := range fns {
		names[i] = "&" + gf.funcVar()
	}
	return "[]*aotrt.Func{" + strings.Join(names, ", ") + "}"
}

// methodIndex is the variable of the index of the function that register r,
// a KindBound, stands for, among fns; "" when there is one function only.
func (fg *funcGen) methodIndex(r int, fns []*genFunc) string {
	if len(fns) == 1 {
		return ""
	}
	return fg.use(tempName(r, KindBound, "m"), "uint16")
}

// methodValue is the Go of the function object of the call that register r, a
// KindBound, stands for, after a view has answered with it.
func (fg *funcGen) methodValue(r int, fns []*genFunc) string {
	f := "&" + fns[0].funcVar()
	if i := fg.methodIndex(r, fns); i != "" {
		f = funcList(fns) + "[" + i + "]"
	}
	return "aotrt.MethodValue(ts, " + f + ")"
}

// boundValue is the Go of what register r holds before the instruction pc, whose
// type t is a KindBound, in code that has no variable for it.
func (fg *funcGen) boundValue(pc, r int, t Type) string {
	m := fg.boundMethod(t)
	if m.exception {
		return fmt.Sprintf("aotrt.SuperInit(ts, &%s, %s)", fg.gf.funcVar(), fg.box(pc, r+1))
	}
	return fg.methodValue(r, fg.g.callFuncs(m))
}

// boundMethod returns what the KindBound type t of a register stands for.
func (fg *funcGen) boundMethod(t Type) *boundMethod {
	for pc := range fg.fn.Instrs {
		info := &fg.fn.Instrs[pc].info
		if m, ok := info.Data.(*boundMethod); ok && len(info.Writes) > 0 && info.Writes[0].Type.Name == t.Name {
			return m
		}
	}
	panic("aot: no load of the " + t.String())
}

func emitMethodLoad(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if info.NoNext {
		fg.stopNow(StopMethod, pc)
		return nil
	}
	if _, ok := info.Data.(*classFunc); ok {
		return fg.loadClassMethod(pc, in)
	}
	A, m := int(in.A), info.Data.(*boundMethod)
	fns := fg.g.callFuncs(m)
	kind := "MemberMethod"
	if m.static {
		kind = "MemberStatic"
	}
	v, k := fg.member(pc, int(in.B), fmt.Sprintf("{Kind: aotrt.%s, Name: %q, Funcs: %s}", kind, m.name, funcList(fns)))
	fg.gf.asks = true
	value := ""
	if fg.framed() {
		value = fg.temp("aotrt.Value")
		fg.line("%s = %s.Method(%d)", value, v.view(), k)
		fg.stopIf(StopMethod, value+".IsNULL()", pc)
	} else {
		fg.stopUnless(fg.methodIndex(A, fns), fmt.Sprintf("%s.Which(%d)", v.view(), k), len(fns), pc)
	}
	if !m.static {
		fg.assign(A+1, info.Writes[1].Type.Kind, fg.box(pc, int(in.B)))
	}
	if value != "" {
		fg.assign(A, KindBound, value)
	}
	return nil
}

// stopUnless writes the stop before the instruction q where the answer of a
// view is none of n functions, and otherwise keeps the answer in the variable
// index, if there is one.
func (fg *funcGen) stopUnless(index, answer string, n, q int) {
	if index == "" {
		fg.stopIf(StopMethod, answer+" != 0", q)
		return
	}
	fg.line("%s = %s", index, answer)
	fg.stopIf(StopMethod, fmt.Sprintf("%s >= %d", index, n), q)
}

// loadClassMethod writes the LoadMethod in of a class, whose method the
// closure names.
func (fg *funcGen) loadClassMethod(pc int, in bytecode.Instr) error {
	A, B := int(in.A), int(in.B)
	if fg.held(pc, B) != "" {
		return fg.loadName(pc, A, StopMethod)
	}
	class, err := fg.className(pc, B)
	if err != nil {
		return err
	}
	fg.checkNames(pc, StopMethod)
	fg.stopIf(StopMethod, fmt.Sprintf("!aotrt.Is(%s, %s)", fg.regVar(B, KindClass), class.value()), pc)
	x := fg.fn.staticsAfter(pc, map[int32]static{in.B: *fg.staticOf(pc, B, isClass(fg.slot(pc, B).Type.Name))})[in.A]
	v, err := fg.g.staticVar(fg.gf, x)
	if err != nil {
		return err
	}
	fg.assign(A, KindFunc, fg.gf.need(v).value())
	return nil
}

// isClass returns the test whether a static is the class with that key.
func isClass(key string) func(s static) bool {
	return func(s static) bool {
		return s.global != nil && s.attr == "" && s.global.Kind == GlobalClass && s.global.class == key
	}
}

// className returns the name of the class that register r holds, which the
// closure has. As with a function (nameOf), code with a frame has to test that
// the register holds what the name does.
func (fg *funcGen) className(pc, r int) (*globalVar, error) {
	t := fg.slot(pc, r).Type
	x := fg.staticOf(pc, r, isClass(t.Name))
	if t.Kind != KindClass || x == nil {
		return nil, fmt.Errorf("no name says which class r%d holds", r)
	}
	v, err := fg.g.staticVar(fg.gf, *x)
	if err != nil {
		return nil, err
	}
	return fg.gf.need(v), nil
}

// ready writes the test that frameless code can be called for the function
// object fn (Go) of the code of gf, or that super() can be asked for in it.
func (fg *funcGen) ready(stop StopKind, fn string, gf *genFunc, pc int) {
	fg.gf.asks, fg.asked = true, true
	unchecked := ""
	if !fg.closureChecked(pc) {
		unchecked = "!" + fg.scratch("checked")
	}
	fg.line("if %s {", anyOf(unchecked, fmt.Sprintf("!aotrt.Ready(ts, %s, &%s)", fn, gf.funcVar())))
	fg.checkRoom(pc, stop, fmt.Sprintf("!aotrt.MakeReady(ts, f, &%s, %s, &%s)", fg.gf.closure(), fn, gf.funcVar()))
}

// emitClassCell writes nothing: only super() reads the cell, and asks a view.
func emitClassCell(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error { return nil }

// emitSuperLoad writes the load of a method of super(). The view knows the
// class of the method that the code is of. Its stops are before the first of
// the four instructions of super().name (state.superCall).
func emitSuperLoad(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, m, first := int(in.A), info.Data.(*boundMethod), pc-3
	fns, self := fg.g.callFuncs(m), "&"+fg.gf.funcVar()
	if in.Flags == 3 {
		return fg.superOf(pc, in, info, m, fns)
	}
	if fg.framed() {
		if fg.held(pc, int(in.B)) == "" {
			fg.stopIf(StopMethod, fmt.Sprintf("!aotrt.IsBuiltin(%s, aotrt.BuiltinSuper)", fg.regVar(int(in.B), KindBuiltin)), first)
		}
		fg.ready(StopMethod, "aotrt.FuncValue(fn)", fg.gf, first)
		// What an earlier view found can be older than the check.
		fg.dropViews()
	} else {
		fg.gf.asks, fg.gf.self = true, true
	}
	if m.exception {
		x := fg.temp("aotrt.Value")
		fg.line("%s = aotrt.SuperInit(ts, %s, %s)", x, self, fg.box(pc, int(in.B)+2))
		fg.stopIf(StopMethod, x+".IsNULL()", first)
		fg.assign(A+1, info.Writes[1].Type.Kind, fg.box(pc, int(in.B)+2))
		if fg.framed() {
			fg.assign(A, KindBound, x)
		}
		return nil
	}
	v, k := fg.member(pc, int(in.B)+2, fmt.Sprintf("{Kind: aotrt.MemberSuper, Name: %q, In: %s, Funcs: %s}", m.name, self, funcList(fns)))
	fg.stopUnless(fg.methodIndex(A, fns), fmt.Sprintf("%s.Super(%d)", v.view(), k), len(fns), first)
	fg.assign(A+1, info.Writes[1].Type.Kind, fg.box(pc, int(in.B)+2))
	if fg.framed() {
		fg.assign(A, KindBound, fg.methodValue(A, fns))
	}
	return nil
}

// superOf is emitSuperLoad for super(C, self).name, whose stops are before the
// instruction itself.
func (fg *funcGen) superOf(pc int, in bytecode.Instr, info opInfo, m *boundMethod, fns []*genFunc) error {
	A, B := int(in.A), int(in.B)
	class, err := fg.className(pc, B+1)
	if err != nil {
		return err
	}
	if fg.framed() {
		if fg.held(pc, B) == "" {
			fg.stopIf(StopMethod, fmt.Sprintf("!aotrt.IsBuiltin(%s, aotrt.BuiltinSuper)", fg.regVar(B, KindBuiltin)), pc)
		}
		if fg.held(pc, B+1) == "" {
			fg.checkNames(pc, StopMethod)
			fg.stopIf(StopMethod, fmt.Sprintf("!aotrt.Is(%s, %s)", fg.regVar(B+1, KindClass), class.value()), pc)
		}
		// What an earlier view found can be older than the check.
		fg.dropViews()
	}
	fg.gf.asks = true
	v, k := fg.member(pc, B+2, fmt.Sprintf("{Kind: aotrt.MemberSuperOf, Name: %q, Class: &%s, Funcs: %s}", m.name, class.name(), funcList(fns)))
	fg.stopUnless(fg.methodIndex(A, fns), fmt.Sprintf("%s.Which(%d)", v.view(), k), len(fns), pc)
	fg.assign(A+1, info.Writes[1].Type.Kind, fg.box(pc, B+2))
	if fg.framed() {
		fg.assign(A, KindBound, fg.methodValue(A, fns))
	}
	return nil
}

// emitIsInstance writes isinstance(x, C) of a class of the program.
func emitIsInstance(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	x := int(in.B) + 2
	class, err := fg.className(pc, x+1)
	if err != nil {
		return err
	}
	fg.isBuiltin(pc, int(in.B), "Isinstance")
	if fg.framed() {
		if fg.held(pc, x+1) == "" {
			fg.checkNames(pc, StopMethod)
			fg.stopIf(StopMethod, fmt.Sprintf("!aotrt.Is(%s, %s)", fg.regVar(x+1, KindClass), class.value()), pc)
		}
		fg.dropViews()
	}
	if len(layouts[fg.kind(pc, x)].vars) == 0 || goType(fg.kind(pc, x)) != "aotrt.Value" {
		// None, or an int, a float or a bool: the class is none of theirs.
		fg.assign(int(in.A), KindBool, "false")
		return nil
	}
	v, k := fg.member(pc, x, fmt.Sprintf("{Kind: aotrt.MemberIsInstance, Class: &%s}", class.name()))
	fg.stopIf(StopMethod, fmt.Sprintf("%s.Which(%d) > 1", v.view(), k), pc)
	fg.assign(int(in.A), KindBool, fmt.Sprintf("%s.Which(%d) == 1", v.view(), k))
	return nil
}

// emitObjectCall writes the call of a class or of a method.
func emitObjectCall(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	call, _, err := fg.callOf(pc, in)
	if err != nil {
		return err
	}
	if call.Kind == CallNew {
		return fg.callNew(pc, in, call, info.Data.(*newObject))
	}
	return fg.callMethod(pc, in, call)
}

// emitCallKw writes the call of a function, a class or a method with keywords.
func emitCallKw(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if call := fg.fn.Instrs[pc].Call; call != nil && call.Kind != CallFunc {
		return emitObjectCall(fg, pc, in, info)
	}
	return emitCallFunc(fg, pc, in, info)
}

// hasDefaults reports whether the call takes defaults of the function.
func (call *Call) hasDefaults() bool {
	return slices.ContainsFunc(call.Params, func(s ArgSource) bool { return s.Kind == SourceDefault || s.Kind == SourceKwDefault })
}

// callMethod writes the call at pc of a method that a LoadMethod has loaded.
func (fg *funcGen) callMethod(pc int, in bytecode.Instr, call *Call) error {
	B := int(in.B)
	bound := fg.boundMethod(fg.slot(pc, B).Type)
	if bound.exception {
		fg.stopIf(StopCRecursion, "!aotrt.CallRoom(ts)", pc)
		args := ""
		for i := range call.explicit() {
			args += ", " + fg.box(pc, B+2+i)
		}
		fg.line("aotrt.InitException(%s%s)", fg.box(pc, B+1), args)
		fg.assign(int(in.A), KindNone, "")
		return nil
	}
	m := methodChoice{fns: fg.g.callFuncs(bound)}
	if fg.framed() {
		m.value = fg.regVar(B, KindBound)
	} else {
		m.index = fg.methodIndex(B, m.fns)
	}
	return fg.callChoice(pc, in, call, m)
}

// methodChoice is a method that a view has found: one of the functions fns.
type methodChoice struct {
	fns []*genFunc
	// value is the Go of its function object, in code with a frame, and index the
	// variable of its index in fns, in frameless code, or "" for one function.
	value, index string
	// op is the operator whose method it is, or nil, and regs are then the
	// registers of the arguments.
	op   *operator
	regs []int
}

// callChoice writes the call at pc of the method m: of each function that it can
// be, one after the other, and the choice between them.
func (fg *funcGen) callChoice(pc int, in bytecode.Instr, call *Call, m methodChoice) error {
	fns := m.fns
	calls := []*Call{call}
	for _, o := range call.Others {
		c := *call
		c.Name, c.Func, c.Params, c.ref = o.Name, o.Func, o.Params, o.ref
		calls = append(calls, &c)
	}
	callees := make([]calledFunc, len(calls))
	for i, c := range calls {
		callee := &callees[i]
		if *callee = (calledFunc{gf: fg.g.byFunc[c.Func], fn: "callee"}); callee.gf == nil {
			return fmt.Errorf("the method %s is not a function of the program", c.Name)
		}
		callee.method, callee.op, callee.regs = m.value, m.op, m.regs
	}
	// The choice. The interpreter calls what the code was not compiled for.
	if len(callees) > 1 || len(fns) > 1 {
		index := m.index
		for i := range callees {
			callee := &callees[i]
			callee.label = string(rune('a' + i))
			which := fmt.Sprintf("aotrt.Callee(%s, &%s) != nil", callee.method, callee.gf.funcVar())
			if index != "" {
				which = fmt.Sprintf("%s == %d", index, slices.Index(fns, callee.gf))
			}
			if index != "" && i == len(fns)-1 {
				fg.line("goto i%d%s", pc, callee.label) // the LoadMethod has tested the index
			} else {
				fg.line("if %s {\ngoto i%d%s\n}", which, pc, callee.label)
			}
		}
		switch {
		case len(callees) < len(fns):
			fg.stopNow(StopMethod, pc)
		case fg.framed():
			fg.stopNow(StopCallee, pc)
		}
	}
	end := false
	for i, callee := range callees {
		if callee.label != "" {
			fg.line("i%d%s:", pc, callee.label)
			clear(fg.ntemps)
		}
		other := ""
		if fg.framed() && !callee.gf.fast {
			fg.line("%s = aotrt.Callee(%s, &%s)", fg.scratch("callee"), callee.method, callee.gf.funcVar())
			other = "callee == nil"
		}
		fg.beforeCall(pc, callee, other)
		if callee.gf.fast && calls[i].hasDefaults() {
			fg.line("%s = aotrt.MethodFunc(ts, &%s)", fg.scratch("callee"), callee.gf.funcVar())
		}
		args, err := fg.callArgs(pc, in, calls[i], callee)
		if err != nil {
			return err
		}
		if err := fg.callCompiled(pc, int(in.A), callee, args); err != nil {
			return err
		}
		if i < len(callees)-1 && callee.gf.fn.Return.Kind != KindNever {
			fg.line("goto e%d", pc)
			end = true
		}
	}
	if end {
		fg.line("e%d:", pc)
	}
	return nil
}

// classSite returns the Go fields of the aotrt.NewSite of the calls of the class that the
// name class holds, with the compiled __init__ init, or nil.
func classSite(class *globalVar, init *genFunc, values int) string {
	fields := "Class: &" + class.name()
	if init != nil {
		fields += ", Init: &" + init.funcVar()
	}
	return fields + ", Values: " + strconv.Itoa(values)
}

// newObjects returns the variable of the aotrt.NewSite with the Go fields.
func (g *generator) newObjects(fields string) string {
	i := slices.Index(g.news, fields)
	if i < 0 {
		i = len(g.news)
		g.news = append(g.news, fields)
	}
	return "aotN_" + strconv.Itoa(i)
}

// callNew writes the call at pc of a class: the new object, once nothing can
// stop the call any more, and the call of its __init__.
func (fg *funcGen) callNew(pc int, in bytecode.Instr, call *Call, n *newObject) error {
	B := int(in.B)
	class, err := fg.className(pc, B)
	if err != nil {
		return err
	}
	if fg.held(pc, B) == "" {
		fg.checkNames(pc, StopCallee)
		fg.stopIf(StopCallee, fmt.Sprintf("!aotrt.Is(%s, %s)", fg.regVar(B, KindClass), class.value()), pc)
	}
	obj := fg.temp("aotrt.Value")
	if call.ref == nil {
		if n.fields != nil {
			fg.newData(pc, in, call, n, class, obj)
		} else {
			fg.line("%s = aotrt.New(ts, &%s)", obj, fg.g.newObjects(classSite(class, nil, n.values)))
		}
		fg.stopIf(StopNew, obj+".IsNULL()", pc)
		fg.assign(int(in.A), call.Result.Kind, obj)
		return nil
	}
	callee := calledFunc{gf: fg.g.byFunc[call.Func], fn: "callee", held: true, obj: obj}
	if callee.gf == nil {
		return fmt.Errorf("the __init__ %s is not a function of the program", call.ref.key)
	}
	fg.gf.asks = true
	site := fg.g.newObjects(classSite(class, callee.gf, n.values))
	if !callee.gf.fast || call.hasDefaults() {
		fg.line("%s = aotrt.NewInit(ts, &%s)", fg.scratch("callee"), site)
		fg.stopIf(StopNew, "callee == nil", pc)
	}
	fg.beforeCall(pc, callee, "")
	args, err := fg.callArgs(pc, in, call, callee)
	if err != nil {
		return err
	}
	fg.line("%s = aotrt.New(ts, &%s)", obj, site)
	fg.stopIf(StopNew, obj+".IsNULL()", pc)
	return fg.callCompiled(pc, int(in.A), callee, args)
}

// writeNews writes the declarations of the calls of classes and their
// registration.
func (g *generator) writeNews() {
	if len(g.news) == 0 {
		return
	}
	g.decls.WriteString("// The classes that compiled code calls.\nvar (\n")
	for i, fields := range g.news {
		fmt.Fprintf(&g.decls, "aotN_%d = aotrt.NewSite{%s}\n", i, fields)
		fmt.Fprintf(&g.inits, "aotrt.RegisterNew(&aotN_%d)\n", i)
	}
	g.decls.WriteString(")\n\n")
}
