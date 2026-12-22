package aot

import (
	"fmt"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file binds the arguments of a call to the parameters of its callee at
// compile time, for the calls of functions of the program in compiled code.
// gen_call.go writes the arguments. The calls of the interpreter are bound by
// internal/vm/aot_callx.go.

// SourceKind says where a parameter of a call gets its value.
type SourceKind uint8

const (
	// SourceArg is the argument ArgSource.Arg of the call.
	SourceArg SourceKind = iota
	// SourceDefault is the default that the function object has at the call
	// for a parameter that can be given by position.
	SourceDefault
	// SourceKwDefault is that of a keyword-only parameter.
	SourceKwDefault
	// SourceRest is a new tuple of the arguments ArgSource.Rest (*args).
	SourceRest
	// SourceKwRest is a new dict of the arguments ArgSource.Rest by their
	// names (**kwargs).
	SourceKwRest
	// SourceNew is the new object, of the __init__ that a call of a class
	// calls.
	SourceNew
)

// ArgSource is where one parameter of a call gets its value.
type ArgSource struct {
	Kind SourceKind
	Arg  int
	Rest []int
}

// callRules are the rules of the calls with keywords.
var callRules = []rule{
	{ops(bytecode.OpLoadConst), inferKwNames, emitKwNames},
	{ops(bytecode.OpCallKw), inferCallKw, emitCallKw},
}

// bindArgs returns where each of the parameters sig gets its value in a call
// with npos positional arguments and then those of the names kwnames, as
// initialize_locals binds them (Python/ceval.c), or why the call is not
// compiled: it raises, unless code has given the function defaults that its
// def does not have.
// names are the names of the parameters in the callee's code, where those of a
// method that are private to its class are mangled.
func bindArgs(sig []param, names []string, npos int, kwnames []string) (sources []ArgSource, why string) {
	sources = make([]ArgSource, len(sig))
	given := make([]bool, len(sig))
	rest, kwrest := -1, -1
	pos := 0
	for i := range sig {
		switch sig[i].kind {
		case paramPosOnly, paramPlain:
			if pos < npos {
				sources[i], given[i] = ArgSource{Kind: SourceArg, Arg: pos}, true
				pos++
			}
		case paramArgs:
			rest = i
			sources[i], given[i] = ArgSource{Kind: SourceRest}, true
		case paramKwargs:
			kwrest = i
			sources[i], given[i] = ArgSource{Kind: SourceKwRest}, true
		}
	}
	if pos < npos {
		if rest < 0 {
			return nil, fmt.Sprintf("%d positional arguments for %d", npos, pos)
		}
		for ; pos < npos; pos++ {
			sources[rest].Rest = append(sources[rest].Rest, pos)
		}
	}
keywords:
	for k, name := range kwnames {
		for i := range sig {
			if p := &sig[i]; names[i] == name && (p.kind == paramPlain || p.kind == paramKwOnly) {
				if given[i] {
					return nil, "two values for " + name
				}
				sources[i], given[i] = ArgSource{Kind: SourceArg, Arg: npos + k}, true
				continue keywords
			}
		}
		if kwrest < 0 {
			return nil, "the keyword " + name + " that is no parameter"
		}
		sources[kwrest].Rest = append(sources[kwrest].Rest, npos+k)
	}
	for i := range sig {
		p := &sig[i]
		switch {
		case given[i]:
		case p.value == nil:
			return nil, "no value for " + names[i]
		case p.kind == paramKwOnly:
			sources[i].Kind = SourceKwDefault
		default:
			sources[i].Kind = SourceDefault
		}
	}
	return sources, ""
}

// callFunc is the call in of the function ref with arguments of the types
// args, the last of which have the names kwnames.
func (st *state) callFunc(in bytecode.Instr, name string, ref *funcRef, args []Type, kwnames []string) (opInfo, bool) {
	b := st.bind(name, ref, args, kwnames)
	switch {
	case b.later:
		return laterCall(in), true
	case !b.ok:
		return opInfo{}, false
	}
	call := &Call{Kind: CallFunc, Name: name, Args: args, Keywords: len(kwnames), Params: b.params, Result: ref.cand.ret, ref: ref}
	return b.info(st, in, call, StopCallee), true
}

// laterCall is what is known of the call in before the types of the
// parameters of its callee are known: nothing goes on after it.
func laterCall(in bytecode.Instr) opInfo {
	return opInfo{Class: opGeneric, Flushes: true, Writes: []regType{{in.A, Type{}}}, NoNext: true}
}

// argBinding is what bind finds.
type argBinding struct {
	// params is Call.Params, and defaults says that some of them are values
	// that only the function object at the call has.
	// tested says that the code tests the types of some arguments.
	params           []ArgSource
	defaults, tested bool
	// ok is false when compiled code does not make the call, for the reason
	// that the state has, or when later is set: the types of the parameters
	// are not known yet.
	ok, later bool
	// learns is what the callee can store into the arguments.
	learns []learned
}

// info is the opInfo of the call: the caller goes on with a container that the
// callee returns, and with arguments that the callee may have changed.
func (b *argBinding) info(st *state, in bytecode.Instr, call *Call, before ...StopKind) opInfo {
	info := callInfo(in, call, b.stops(before...))
	info.Learns = append(info.Learns, b.learns...)
	if len(info.Writes) > 0 {
		t, learns := st.remade(info.Writes[0].Type)
		info.Writes[0].Type, info.Learns = t, append(info.Learns, learns...)
	}
	return info
}

// stops returns the stops of a call: those before, which are its own, those of
// the defaults and of the arguments, and those after it.
func (b *argBinding) stops(before ...StopKind) []StopKind {
	if b.defaults {
		before = append(before, StopDefault)
	}
	if b.tested {
		before = append(before, StopArgument)
	}
	return append(before, StopCallError, StopCallResult, StopCallLocals, StopCallBreaker)
}

// bind binds the arguments of a call of the function ref, as in callFunc, to
// its parameters.
func (st *state) bind(name string, ref *funcRef, args []Type, kwnames []string) (b argBinding) {
	c := ref.cand
	st.a.uses(c)
	sources, why := bindArgs(c.def.sig, c.code.LocalsPlusNames, len(args)-len(kwnames), kwnames)
	if why != "" {
		st.refuse(ReasonCallArgs, "calls %s with %s", name, why)
		return b
	}
	types := make([]Type, len(sources))
	simple := len(args) == len(sources)
	for i, s := range sources {
		switch s.Kind {
		case SourceArg:
			types[i] = args[s.Arg]
			simple = simple && s.Arg == i
			continue
		case SourceDefault, SourceKwDefault:
			// Of a default that is no constant only the call knows the type.
			types[i] = c.params[i]
			if t, ok := c.def.sig[i].defaultType(); ok {
				types[i] = t
			}
			b.defaults = true
		default:
			types[i] = c.params[i]
		}
		simple = false
	}
	st.a.called(c, types)
	p := st.a.mod.picker
	growing := p != nil && p.running
	if growing && !c.ready() {
		b.later = true
		return b
	}
	for i, t := range types {
		if growing && c.learns(i, t) {
			continue // the parameter takes it when the types are known
		}
		if sources[i].Kind == SourceArg && tested(t, c.params[i]) {
			b.tested = true
			continue
		}
		if !passes(t, c.params[i]) {
			st.refuse(ReasonCallArgs, "calls %s with %s for the parameter %s: %s", name, t, c.def.sig[i].name, c.params[i])
			return b
		}
	}
	if !simple {
		b.params = sources
	}
	for i, p := range c.put {
		t := types[i]
		if t.Kind == KindOptional {
			t = *t.Elem
		}
		if sources[i].Kind == SourceArg && t.Kind == p.Kind && p.Elem != nil {
			b.learns = append(b.learns, learnedFrom(t, p))
		}
	}
	b.ok = true
	return b
}

// defaultType returns the type of the default of p, and false when it is no
// constant.
func (p *param) defaultType() (Type, bool) {
	c, ok := p.constant()
	if !ok {
		return Type{}, false
	}
	return constType(c), true
}

// inferCallKw is the rule of the call of a function of the program with
// keyword arguments. The compiler loads their names just before the call.
func inferCallKw(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	kwnames, ok := st.kwNames(pc, in)
	if !ok {
		return st.refuse(ReasonCallShape, "a call with keyword arguments whose names are not loaded before it")
	}
	if callee := st.typ(in.B); callee.Kind == KindClass || callee.Kind == KindBound {
		return st.callObject(in, callee, kwnames)
	} else if callee.Kind == KindMethod {
		return opInfo{}, false // methodRules
	} else if callee.Kind != KindFunc {
		return st.refuse(ReasonCallShape, "a call of %s with keyword arguments", callee)
	}
	callee, args, ok := st.call(in)
	if !ok {
		return opInfo{}, false
	}
	ref, ok := st.callee(callee)
	if !ok {
		return opInfo{}, false
	}
	return st.callFunc(in, callee.Name, ref, args, kwnames)
}

// callee returns the function of the program callee, whose calls compiled
// code can make, and refuses it otherwise.
func (st *state) callee(callee Type) (*funcRef, bool) {
	ref := st.a.mod.funcRefs[callee.Name]
	if ref == nil || ref.cand == nil {
		st.refuse(ReasonCalleeRejected, "calls %s, which is not accepted", callee.Name)
		return nil, false
	}
	if ref.cand.code.Flags&(coGenerator|coIterableCoroutine|coCoroutine|coAsyncGenerator) != 0 {
		st.refuse(ReasonGenerator, "calls %s, which returns a generator or a coroutine", callee.Name)
		return nil, false
	}
	return ref, true
}

// kwNames returns the names of the keyword arguments of the CallKw in at pc.
func (st *state) kwNames(pc int, in bytecode.Instr) ([]string, bool) {
	if pc == 0 || st.a.target(pc) {
		return nil, false
	}
	return kwNamesOf(st.a.co, pc-1)
}

// kwNamesOf returns the names that the LoadConst at pc loads for the CallKw
// after it, and false when it is no such instruction.
func kwNamesOf(co *bytecode.Code, pc int) ([]string, bool) {
	if pc+1 >= len(co.Instrs) {
		return nil, false
	}
	in, call := co.Instrs[pc], co.Instrs[pc+1]
	if in.Op != bytecode.OpLoadConst || call.Op != bytecode.OpCallKw || in.A != call.B+2+call.C {
		return nil, false
	}
	c := co.Consts[in.B]
	if c.Kind != bytecode.ConstTuple || len(c.Items) > int(call.C) {
		return nil, false
	}
	names := make([]string, len(c.Items))
	for i, x := range c.Items {
		if x.Kind != bytecode.ConstStr {
			return nil, false
		}
		names[i] = x.Str
	}
	return names, true
}

// inferKwNames is the rule of the LoadConst of the names of a CallKw.
func inferKwNames(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if _, ok := kwNamesOf(st.a.co, pc); !ok {
		return opInfo{}, false
	}
	return opInfo{Writes: []regType{{in.A, TupleOf(TypeStr)}}}, true
}
