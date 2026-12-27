package aot

import (
	"fmt"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file holds the rules by which instructions are compiled: what a rule
// is, what it can ask, and the order in which the rules are tried. The
// comment at the top of gen.go says how to add one, and ord.go is an
// example.

// A rule compiles the instructions of some operations where the types of
// their operands suit it.
type rule struct {
	ops []bytecode.Op
	// infer judges the instruction in at pc from what st knows before it.
	// It returns false when the rule does not compile the instruction, after
	// st.refuse, which says why. infer depends on its arguments alone and
	// changes nothing: the analysis calls it again and again, with types
	// that only grow, until they no longer change.
	infer func(st *state, pc int, in bytecode.Instr) (opInfo, bool)
	// emit writes the Go of the instruction.
	emit emitter
}

// An emitter writes the Go of the instruction in at pc, of which its rule
// said info, with the primitives of fg.
type emitter func(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error

// opClass is how compiled code does an operation.
type opClass uint8

const (
	// opTyped: with Go of its own, or with functions of package aotrt that
	// neither run Python code nor raise. Where the interpreter would do
	// either, the code stops before the instruction.
	opTyped opClass = iota
	// opGeneric: with the function that the interpreter calls for the
	// instruction, which can run Python code and raise (funcGen.generic).
	// Only code with a frame does it; frameless code stops before it.
	opGeneric
	// opLeave: not at all. All code stops before the instruction.
	opLeave
)

func (c opClass) String() string {
	switch c {
	case opTyped:
		return "typed"
	case opGeneric:
		return "generic"
	case opLeave:
		return "leave"
	}
	return fmt.Sprintf("opClass(%d)", c)
}

// regType is a register and the type of the value in it.
type regType struct {
	Reg  int32
	Type Type
}

// opInfo is what a rule says of an instruction.
type opInfo struct {
	// Class is how the compiled code does it.
	Class opClass
	// Writes are the registers that it writes, with the types of the
	// values. The one of its register A comes first.
	Writes []regType
	// Next and Taken are those that it writes only where it goes on to the
	// next instruction, or only where it jumps (a ForIter writes its item
	// only where the loop goes on).
	Next, Taken []regType
	// NextIs and TakenIs are what the instruction proves, on the one way or
	// the other, of registers that it does not write: the value stays, and
	// has a type that is part of the one it had (a CheckFast proves a local
	// bound, a test of x is None that x is, or is not).
	NextIs, TakenIs []regType
	// MayNull are registers of Writes that can be NULL as well after the
	// instruction, an unbound local or a copy of one. One whose type there is
	// KindNever always is.
	MayNull []int32
	// Learns are the items that the instruction stores into containers, or
	// that another value has which goes on as the same object (sites.go).
	Learns []learned
	// Stops are the conditions that the code tests, in this order, those
	// before the instruction first (StopKind.After).
	Stops []StopKind
	// NoNext is set where the code never goes on to the next instruction (it
	// always stops, the callee never returns, the types say that it always
	// jumps), and NoJump where it never jumps.
	NoNext, NoJump bool
	// Flushes is set when the code always writes the locals to the frame
	// before the instruction, since Python code that runs in it can look at
	// them (generic, the call of a compiled function).
	Flushes bool
	// NewNames is set when the instruction can add a name to the module.
	NewNames bool

	// Call is the target of a call whose callee is known, and Global the
	// resolution of a global name.
	Call   *Call
	Global *Global
	// Data is the rule's own, for its emitter.
	Data any
}

// form is what compiled code does for an instruction.
type form struct {
	opInfo
	// rule is the rule that compiles the instruction, or nil for an
	// instruction in its generic form, or with none (Class).
	rule *rule
	// why is why the instruction is not typed code with one type in each
	// register that it reads, or nil when it is.
	why *rejection
}

// state is what the analysis knows before an instruction: what a rule can
// ask.
type state struct {
	a  *analysis
	pc int
	in []aval
	// refusal is why no rule compiles the instruction: the first reason
	// that was given. mixed is why the instruction is none of a function that
	// is typed code throughout although a rule compiles it: a register that
	// it reads has not one type, or what not says.
	refusal, mixed *rejection
	// expected is set where in has what is expected (rules_any.go).
	expected bool
}

// refuse returns what a rule returns that does not compile the instruction,
// and keeps the reason for the report.
func (st *state) refuse(reason Reason, format string, args ...any) (opInfo, bool) {
	if st.refusal == nil {
		st.refusal = st.a.reject(st.pc, reason, format, args...)
	}
	return opInfo{}, false
}

// refuseFor is refuse with a reason that another part of the picker made.
func (st *state) refuseFor(err *rejection) (opInfo, bool) {
	if st.refusal == nil {
		st.refusal = err
	}
	return opInfo{}, false
}

// refuseTypes is refuse for the types of the operands in the registers regs.
// Where one can be any object since it is a parameter that has no annotation,
// or one that says nothing, that is the reason.
func (st *state) refuseTypes(reason Reason, regs []int32, format string, args ...any) (opInfo, bool) {
	d := st.a.cand.def
	for _, r := range regs {
		if r < 0 || int(r) >= len(d.sig) || !st.typ(r).Kind.IsAny() {
			continue
		}
		var err *rejection
		switch p := &d.sig[r]; {
		case p.annotation == nil && (r > 0 || d.class == "") && p.kind != paramArgs && p.kind != paramKwargs:
			err = &rejection{reason: ReasonMissingAnnotation, msg: "the parameter " + p.name + " has no annotation", pc: st.pc, line: p.line}
		case p.annotation != nil && st.a.cand.params[r].Kind == KindObject:
			err = &rejection{reason: ReasonAnnotation, msg: "the annotation of " + p.name + " names no type that compiled code knows",
				pc: st.pc, line: p.annotation.GetLoc().Lineno}
		default:
			continue
		}
		return st.refuseFor(err)
	}
	return st.refuse(reason, format, args...)
}

// not says that the instruction, which a rule compiles, is none of a function
// that is typed code throughout.
func (st *state) not(reason Reason, format string, args ...any) {
	if st.mixed == nil {
		st.mixed = st.a.reject(st.pc, reason, format, args...)
	}
}

// typ returns the type of register r, which the instruction reads: any
// object (KindObject) for one that has different types on different paths.
func (st *state) typ(r int32) Type {
	if r < 0 || int(r) >= st.a.nregs {
		st.refuse(ReasonUnsupportedOp, "register r%d outside the frame", r)
		return TypeObject
	}
	v := st.in[r]
	t, ok := v.single()
	switch {
	case ok:
		return t
	case st.a.quiet:
		st.mixed = &someRejection
	default:
		switch name := st.a.regName(r); {
		case v.unbound:
			st.not(ReasonUnboundRead, "%s may be unbound where it is read without a check", name)
		case v.typ.Kind == KindNever:
			st.not(ReasonUnsupportedOp, "%s is read before it is written", name)
		case st.isLocal(r):
			st.not(ReasonMixedLocal, "%s holds %s where it is read", name, v.describe())
		default:
			st.not(ReasonMixedType, "%s holds %s where it is read", name, v.describe())
		}
	}
	if v.typ.Kind == KindNever {
		return TypeObject
	}
	return v.typ
}

// data is typ for an operand that must be data (Kind.IsData). It refuses
// another one and returns false.
func (st *state) data(r int32) (Type, bool) {
	t := st.typ(r)
	if !t.Kind.IsData() {
		st.refuse(ReasonOperandTypes, "%s holds %s, not a number, a bool, None, a list or a tuple", st.a.regName(r), t)
		return t, false
	}
	return t, true
}

// scalar is typ for an operand that must be an int, a float, a bool or None.
// It refuses another one and returns false.
func (st *state) scalar(r int32) (Type, bool) {
	t := st.typ(r)
	if !t.Kind.IsScalar() {
		st.refuseTypes(ReasonOperandTypes, []int32{r}, "%s holds %s, not a number, a bool or None", st.a.regName(r), t)
		return t, false
	}
	return t, true
}

// isLocal reports whether r is a local variable (a parameter included), not
// a temporary.
func (st *state) isLocal(r int32) bool { return st.a.isLocal(r) }

// name returns the name i of the code's names (co_names).
func (st *state) name(i int32) string { return st.a.co.Names[i] }

// constant returns the constant that register r holds, when the instruction
// before it that wrote r loaded one and no jump lands between the two.
func (st *state) constant(r int32) (bytecode.Const, bool) {
	co := st.a.co
	for pc := st.pc - 1; pc >= 0 && !st.a.target(pc+1); pc-- {
		in := co.Instrs[pc]
		if _, writes := bytecode.RegEffects(co, in); !containsReg(writes, r) {
			continue
		}
		return loadedConst(co, in)
	}
	return bytecode.Const{}, false
}

func containsReg(regs []int32, r int32) bool {
	for _, x := range regs {
		if x == r {
			return true
		}
	}
	return false
}

// call returns the types of the callee and the arguments of the Call in,
// when it has no self (register B+1 is NULL: a call f(...), and not one of a
// method that the interpreter's own lookup found) and its arguments are
// data; it refuses any other and returns false. The callee is in register B
// and the arguments are in B+2 and those after it.
func (st *state) call(in bytecode.Instr) (callee Type, args []Type, ok bool) {
	callee = st.typ(in.B)
	if self := st.typ(in.B + 1); self.Kind != KindNull {
		st.refuse(ReasonCallShape, "a call with self (%s)", self)
		return callee, nil, false
	}
	args = make([]Type, in.C)
	for i := range args {
		if args[i], ok = st.data(in.B + 2 + int32(i)); !ok {
			return callee, nil, false
		}
	}
	return callee, args, true
}

// rulesOf are the rules of each operation, in the order in which they are
// tried: the first that compiles the instruction does.
var rulesOf [bytecode.OpCount][]*rule

func init() {
	for _, set := range [][]rule{
		// The rules of the features come first, a line for each. A rule here
		// goes before the ones below it: it can compile an instruction that
		// they compile otherwise.
		foldRules,     // infer_fold.go
		ordRules,      // ord.go
		builtinRules,  // builtins.go
		callRules,     // infer_call.go
		getterRules,   // infer_getter.go
		attrRules,     // infer_attr.go
		objectRules,   // infer_object.go
		operatorRules, // infer_operator.go
		bytesRules,    // rules_bytes.go
		strRules,      // rules_str.go
		cellRules,     // infer_cells.go
		funcRules,     // infer_funcs.go
		// The operations and the methods of lists, tuples, dicts and sets.
		methodRules,    // methods.go
		iterRules,      // iter.go
		containerRules, // infer_cont.go
		// The operations on any object where a number is expected.
		anyRules, // rules_any.go
		// The operations on numbers, iteration, and calls.
		coreRules, // rules_core.go
		// The global variables, whose names the rules before do not know.
		globalRules, // globals.go
	} {
		for i := range set {
			for _, op := range set[i].ops {
				rulesOf[op] = append(rulesOf[op], &set[i])
			}
		}
	}
}

// apply returns the form of the instruction at pc, given the state in before
// it: what the first rule that compiles it says, or else its generic form.
func (a *analysis) apply(pc int, in []aval) form {
	f := a.applyRules(pc, in)
	switch {
	case a.loop != nil:
		a.loop.adapt(a, pc, in, &f)
	case a.mixed != nil:
		a.mixed.adapt(a, pc, in, &f)
	}
	return f
}

func (a *analysis) applyRules(pc int, in []aval) form {
	ins := a.co.Instrs[pc]
	st := &a.space.rule
	*st = state{a: a, pc: pc, in: in}
	var unsupported *rejection
	if a.graph.unsupported[pc] {
		unsupported = a.checkOp(pc)
	}
	if unsupported == nil {
		for _, r := range rulesOf[ins.Op] {
			info, ok := r.infer(st, pc, ins)
			if !ok {
				continue
			}
			ok, err := a.checkWrites(pc, &info)
			if ok {
				return form{info, r, firstRejection(st.mixed, err)}
			}
			st.refuseFor(err)
		}
	}
	return form{a.fallback(st, ins), nil,
		firstRejection(unsupported, st.mixed, st.refusal, a.reject(pc, ReasonUnsupportedOp, "%s", ins.Op))}
}

func firstRejection(list ...*rejection) *rejection {
	for _, r := range list {
		if r != nil {
			return r
		}
	}
	return nil
}

// checkWrites checks the registers that the rule of the instruction at pc
// says are written. A local holds only data: what else is one Value becomes
// any object there. It returns false for a rule that would put something else
// into a local, and in both cases why the instruction is no typed code.
func (a *analysis) checkWrites(pc int, info *opInfo) (ok bool, err *rejection) {
	for _, ws := range [][]regType{info.Writes, info.Next, info.Taken} {
		for i, w := range ws {
			if w.Reg < 0 || int(w.Reg) >= a.nregs {
				return false, a.reject(pc, ReasonUnsupportedOp, "register r%d outside the frame", w.Reg)
			}
			if !a.isLocal(w.Reg) || w.Type.Kind.IsData() || w.Type.Kind == KindNever && containsReg(info.MayNull, w.Reg) {
				continue
			}
			err = a.reject(pc, ReasonOperandTypes, "%s would hold %s; locals hold only int, float, bool or None", a.regName(w.Reg), w.Type)
			if l := &layouts[w.Type.Kind]; len(l.vars) != 1 || l.vars[0].typ != "aotrt.Value" {
				return false, err
			}
			ws[i].Type = TypeObject
		}
	}
	return true, err
}
